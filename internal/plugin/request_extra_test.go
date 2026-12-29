package plugin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"sub2api.local/cache-manager/internal/adminapi"
	"sub2api.local/cache-manager/internal/config"
	pluginv1 "sub2api.local/cache-manager/internal/hostapi"
	"sub2api.local/cache-manager/internal/monitor"
)

func TestAccountModelSelectionAndConfirmedText(t *testing.T) {
	var tests, lists atomic.Int32
	admin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/admin/accounts/7":
			fmt.Fprint(w, `{"code":0,"data":{"id":7,"type":"apikey","platform":"openai","extra":{"openai_responses_supported":false},"credentials":{"model_mapping":{"art-*":"gpt-image-2"}}}}`)
		case "/api/v1/admin/accounts/7/models":
			lists.Add(1)
			fmt.Fprint(w, `{"code":0,"data":["art-a","gpt-image-1",{"id":"chat","display_name":"Chat model"}]}`)
		case "/api/v1/admin/accounts/7/test":
			tests.Add(1)
			var body map[string]string
			if json.NewDecoder(r.Body).Decode(&body) != nil || body["model_id"] != "chat" || body["prompt"] != "hello" {
				t.Error("unexpected model or prompt")
			}
			fmt.Fprint(w, "data: {\"type\":\"content\",\"text\":\"OK\"}\n\ndata: {\"type\":\"test_complete\",\"success\":true}\n\n")
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
		}
	}))
	defer admin.Close()
	// Run the request bridge alone, without the background account collector.
	s := &Server{ctx: t.Context(), engine: monitor.New("test", "fixture")}
	ctx := t.Context()
	c := config.Defaults()
	c.AdminURL, c.AdminAPIKey, c.AccountIDs = admin.URL+"/api/v1", "fixture-key", []int64{7}
	apply := func(raw []byte) {
		t.Helper()
		result, err := s.ApplyConfig(ctx, &pluginv1.ApplyConfigRequest{ConfigJson: raw})
		if err != nil || !result.GetApplied() {
			t.Fatalf("apply failed: %v %s", err, result.GetMessage())
		}
	}
	apply(c.JSON())
	run := func(cmd config.AccountRequest) monitor.AccountRequestStatus {
		t.Helper()
		c.AccountRequest = cmd
		validation, err := s.ValidateConfig(ctx, &pluginv1.ValidateConfigRequest{ConfigJson: c.JSON()})
		if err != nil || !validation.GetValid() {
			t.Fatalf("validation failed: %v %s", err, validation.GetMessage())
		}
		apply(validation.NormalizedConfigJson)
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			h, err := s.Health(ctx, &pluginv1.HealthRequest{})
			var status monitor.Status
			if err != nil || json.Unmarshal([]byte(h.GetStatusJson()), &status) != nil || status.AccountRequest == nil {
				t.Fatal("missing account request status")
			}
			result := status.AccountRequest
			if result.State == "running" {
				time.Sleep(5 * time.Millisecond)
				continue
			}
			if result.State != "done" || result.Token != cmd.Token || result.EndedAt == nil ||
				result.DurationMs != result.EndedAt.Sub(result.StartedAt).Milliseconds() {
				t.Fatalf("unexpected status: %+v", result)
			}
			return *result
		}
		t.Fatal("account request did not finish")
		return monitor.AccountRequestStatus{}
	}
	list := run(config.AccountRequest{AccountID: 7, Mode: config.RequestModeModels, Token: "list"})
	if len(list.Models) != 1 || list.Models[0].ID != "chat" || list.Models[0].Name != "Chat model" || tests.Load() != 0 {
		t.Fatalf("model lookup should list only text models and never bill: %+v", list)
	}
	reply := run(config.AccountRequest{AccountID: 7, Model: list.Models[0].ID, Prompt: "hello", Token: "custom"})
	if reply.Text != "OK" || reply.Format != "text" || reply.HTML != "" || reply.Usage != nil || lists.Load() != 1 || tests.Load() != 1 {
		t.Fatalf("unexpected text status: %+v", reply)
	}
}

func TestRecentFingerprintIsScopedToAccountAndConnection(t *testing.T) {
	s := &Server{ctx: t.Context(), engine: monitor.New("test", "fixture")}
	c := config.Defaults()
	c.AdminURL, c.AdminAPIKey, c.AccountIDs = "https://example.invalid/api/v1", "fixture-key", []int64{7, 8}
	apply := func() {
		t.Helper()
		if a, err := s.ApplyConfig(t.Context(), &pluginv1.ApplyConfigRequest{ConfigJson: c.JSON()}); err != nil || !a.GetApplied() {
			t.Fatalf("apply failed: %v %s", err, a.GetMessage())
		}
	}
	apply()
	record := func(id int64, model string) *monitor.AccountRequestStatus {
		s.requestMu.Lock()
		defer s.requestMu.Unlock()
		state := &monitor.AccountRequestStatus{AccountID: id, Model: model, Samples: 1}
		s.recordFingerprint(state, &monitor.FingerprintResult{BankVersion: "bank"}, time.Now().UTC())
		return state
	}
	first := record(7, "first")
	other := record(8, "other")
	next := record(7, "second")
	if first.PreviousFingerprint != nil || other.PreviousFingerprint != nil || next.PreviousFingerprint != first.Fingerprint ||
		next.PreviousFingerprint.Model != "first" || next.PreviousFingerprint.CheckedAt.IsZero() || next.PreviousFingerprint.Samples != 1 {
		t.Fatal("wrong prior report or missing comparison metadata")
	}
	c.AccountIDs = []int64{8}
	apply()
	if s.fingerprintHistory[7] != nil || s.fingerprintHistory[8] != other.Fingerprint {
		t.Fatal("account removal did not retire just that account's comparison")
	}
	c.AdminAPIKey = "new-connection"
	apply()
	if len(s.fingerprintHistory) != 0 {
		t.Fatal("previous connection's fingerprint remained available")
	}
}

func TestFingerprintUsageOnlyIncludesCompleteCounters(t *testing.T) {
	one, two := int64(1), int64(2)
	first := &adminapi.RequestUsage{InputTokens: &one, TotalTokens: &two}
	second := &adminapi.RequestUsage{OutputTokens: &one, TotalTokens: &two}
	combined := combinedUsage(first, second)
	if combined == nil || combined.InputTokens != nil || combined.OutputTokens != nil ||
		combined.TotalTokens == nil || *combined.TotalTokens != 4 || combinedUsage(combined, nil) != nil {
		t.Fatalf("partial usage presented as a complete probe: %+v", combined)
	}
}
