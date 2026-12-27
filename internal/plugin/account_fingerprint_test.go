package plugin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"sub2api.local/cache-manager/internal/config"
	pluginv1 "sub2api.local/cache-manager/internal/hostapi"
	"sub2api.local/cache-manager/internal/monitor"
)

func TestAccountFingerprint(t *testing.T) {
	// Three public replies from Dubias' scored-claude-haiku-4.5 conformance case.
	// https://github.com/Ikaleio/dubias/blob/103600fbfaab6fc03487810d52a11ab918a3ee0b/sdk/conformance/analyze.json
	// MIT © 2026 xqy2006. See ui/THIRD_PARTY_NOTICES.txt.
	data, err := os.ReadFile("testdata/dubias-replies.json")
	var replies []string
	if err != nil || json.Unmarshal(data, &replies) != nil || len(replies) != 3 {
		t.Fatalf("cannot load Dubias test replies: %v", err)
	}
	for _, tc := range []struct {
		name               string
		samples, wantCalls int
		short, responses   bool
	}{
		{name: "single", samples: 1, wantCalls: 1},
		{name: "full", samples: 3, wantCalls: 3},
		{name: "short reply stops further charges", samples: 3, wantCalls: 1, short: true},
		{name: "Responses blocked before POST", samples: 3, responses: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls, lists atomic.Int32
			admin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("x-api-key") != "fixture-key" {
					t.Error("missing saved management key")
				}
				switch r.URL.Path {
				case "/api/v1/admin/accounts/upstream-billing-rates":
					fmt.Fprint(w, `{"code":0,"data":{"items":[]}}`)
				case "/api/v1/admin/accounts/7":
					fmt.Fprintf(w, `{"code":0,"data":{"id":7,"type":"apikey","platform":"openai","extra":{"openai_responses_supported":%t}}}`, tc.responses)
				case "/api/v1/admin/accounts/7/models":
					if lists.Add(1) > 1 {
						t.Error("subsequent samples must reuse the original model_id")
					}
					fmt.Fprint(w, `{"code":0,"data":["original-id"]}`)
				case "/api/v1/admin/accounts/7/test":
					n := int(calls.Add(1))
					var body map[string]string
					if n > tc.wantCalls || r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&body) != nil ||
						body["model_id"] != "original-id" || !strings.Contains(body["prompt"], "355") {
						t.Errorf("unexpected model request #%d or wrong model/prompt", n)
						http.Error(w, "invalid test request", http.StatusBadRequest)
						return
					}
					reply := replies[n-1]
					if tc.short {
						reply = "<html>private-sample</html> 1, 2, 3"
					}
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, "data: {\"type\":\"test_start\",\"model\":\"upstream-alias\"}\n\n")
					event, _ := json.Marshal(map[string]string{"type": "content", "text": reply})
					fmt.Fprintf(w, "data: %s\n\ndata: {\"type\":\"test_complete\",\"success\":true}\n\n", event)
				default:
					t.Errorf("unexpected endpoint %s", r.URL.Path)
				}
			}))
			defer admin.Close()
			s := New("test", "fixture")
			defer s.Close()
			ctx := t.Context()
			apply := func(raw []byte) {
				t.Helper()
				result, err := s.ApplyConfig(ctx, &pluginv1.ApplyConfigRequest{ConfigJson: raw})
				if err != nil || !result.Applied {
					t.Fatalf("apply failed: %v %s", err, result.GetMessage())
				}
			}
			c := config.Defaults()
			c.AdminURL, c.AdminAPIKey, c.AccountIDs = admin.URL+"/api/v1", "fixture-key", []int64{7}
			apply(c.JSON())
			c.AccountRequest = config.AccountRequest{Token: "probe", AccountID: 7, Mode: config.RequestModeDubias, Samples: tc.samples}
			v, err := s.ValidateConfig(ctx, &pluginv1.ValidateConfigRequest{ConfigJson: c.JSON()})
			if err != nil || !v.Valid {
				t.Fatalf("validation failed: %v %s", err, v.GetMessage())
			}
			receipt, err := config.Decode(v.NormalizedConfigJson)
			if err != nil || receipt.AccountRequest != (config.AccountRequest{Token: "probe"}) {
				t.Fatal("normalized config must only retain a non-replayable receipt")
			}
			for range 2 {
				apply(v.NormalizedConfigJson)
				r := waitFingerprint(t, s, tc.samples)
				if tc.wantCalls < tc.samples {
					if r.State != "failed" || r.Error == "" || r.Fingerprint != nil {
						t.Fatal("rejected probe must report failure without a ranking")
					}
					continue
				}
				f := r.Fingerprint
				if r.State != "done" || r.Completed != tc.samples || r.Model != "original-id" ||
					f == nil || f.BankVersion == "" || len(f.Matches) == 0 || f.Matches[0].Model == "" {
					t.Fatalf("expected a completed ranking, got state %q, samples %d, error %q", r.State, r.Completed, r.Error)
				}
				if (f.Confidence != nil) != (tc.samples == 3) {
					t.Fatal("confidence requires three valid replies")
				}
			}
			if int(calls.Load()) != tc.wantCalls {
				t.Fatalf("expected %d total model calls including replay, got %d", tc.wantCalls, calls.Load())
			}
		})
	}
}

func waitFingerprint(t *testing.T, s *Server, samples int) monitor.AccountRequestStatus {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		h, err := s.Health(t.Context(), &pluginv1.HealthRequest{})
		var status struct {
			Request monitor.AccountRequestStatus `json:"account_request"`
		}
		if err != nil || json.Unmarshal([]byte(h.StatusJson), &status) != nil {
			t.Fatal("malformed health response")
		}
		r := status.Request
		if r.Token != "probe" || r.Mode != config.RequestModeDubias || r.AccountID != 7 || r.Samples != samples {
			t.Fatal("lost fingerprint command status")
		}
		if r.HTML != "" || strings.Contains(h.StatusJson, "private-sample") || strings.Contains(h.StatusJson, "[47, ") {
			t.Fatal("raw sample leaked in status")
		}
		if r.State != "running" {
			return r
		}
		if time.Now().After(deadline) {
			t.Fatal("fingerprint request did not complete")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
