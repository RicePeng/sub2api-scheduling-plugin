package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"sub2api.local/cache-manager/internal/config"
	pluginv1 "sub2api.local/cache-manager/internal/hostapi"
	"sub2api.local/cache-manager/internal/monitor"
)

func TestPanelActionsUseSavedSettingsOnce(t *testing.T) {
	ctx := t.Context()
	var sends, reads atomic.Int32
	admin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("x-api-key") != "admin-fixture" {
			t.Error("unexpected request or missing saved management credential")
		}
		switch r.URL.Path {
		case "/api/v1/admin/accounts/7":
			fmt.Fprint(w, `{"code":0,"data":{"id":7,"platform":"openai","type":"apikey"}}`)
		case "/api/v1/admin/accounts/7/stats":
			reads.Add(1)
			if r.URL.Query().Get("days") != "7" {
				t.Errorf("unexpected report range %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"code":0,"data":{"summary":{"total_requests":0,"total_tokens":0,"total_standard_cost":0,"total_user_cost":0,"total_cost":0},"history":[],"models":[]}}`)
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
		}
	}))
	defer admin.Close()
	c := config.Defaults()
	c.AdminURL, c.AdminAPIKey, c.AccountIDs = admin.URL+"/api/v1", "admin-fixture", []int64{7}
	c.FeishuAppID, c.FeishuAppSecret, c.FeishuReceiveID = "cli_mock", "app-fixture", "oc_saved"
	s := &Server{ctx: ctx, engine: monitor.New("test", "executor")}
	s.sendTest = func(_ context.Context, saved config.Config) (string, error) {
		sends.Add(1)
		if saved.FeishuReceiveID != "oc_saved" || saved.FeishuAppSecret != "app-fixture" || saved.FeishuTest != "" {
			t.Error("test must use the saved destination only")
		}
		return "已接受", nil
	}
	apply := func(raw []byte, want bool) {
		t.Helper()
		a, err := s.ApplyConfig(ctx, &pluginv1.ApplyConfigRequest{ConfigJson: raw})
		if err != nil || a.GetApplied() != want {
			t.Fatalf("unexpected apply status %v %s", err, a.GetMessage())
		}
	}
	validate := func(cmd config.Config, want bool) []byte {
		t.Helper()
		v, err := s.ValidateConfig(ctx, &pluginv1.ValidateConfigRequest{ConfigJson: cmd.JSON()})
		if err != nil || v.GetValid() != want {
			t.Fatalf("unexpected validation status %v %s", err, v.GetMessage())
		}
		raw := v.GetNormalizedConfigJson()
		if bytes.Contains(raw, []byte("feishu_test")) || bytes.Contains(raw, []byte("statistics_request")) {
			t.Fatal("replayable operation persisted")
		}
		return raw
	}
	status := func(key, state string) *panelStatus {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for {
			h, err := s.Health(ctx, &pluginv1.HealthRequest{})
			var data map[string]json.RawMessage
			raw := []byte(h.GetStatusJson())
			if err != nil || json.Unmarshal(raw, &data) != nil || bytes.Contains(raw, []byte("-fixture")) {
				t.Fatal("invalid health response or credential in snapshot")
			}
			if state == "" {
				if data[key] != nil {
					t.Fatalf("unexpected %s state", key)
				}
				return nil
			}
			var result panelStatus
			if json.Unmarshal(data[key], &result) == nil && result.State == state {
				return &result
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s did not reach %s, got %s", key, state, data[key])
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	test := c
	test.FeishuTest = "send-1"
	validate(test, false)
	apply(c.JSON(), true)
	apply(test.JSON(), false)
	draft := test
	draft.FeishuReceiveID = "oc_unsaved"
	validate(draft, false)
	receipt := validate(test, true)
	apply(c.JSON(), true) // unrelated Apply consumes no action
	apply(receipt, true)
	status("feishu_test", "")
	apply(validate(test, true), true)
	if status("feishu_test", "done").Token != "send-1" {
		t.Fatal("wrong delivery token")
	}
	validate(test, false)
	apply(receipt, true)
	report := c
	report.StatisticsRequest = config.StatisticsRequest{Days: 7, Token: "report-1"}
	apply(report.JSON(), false)
	receipt = validate(report, true)
	apply(receipt, true)
	stats := status("statistics", "success")
	if stats.Report == nil || stats.Report.CoveredAccounts != 1 || stats.Report.Days != 7 || stats.Token != "report-1" {
		t.Fatalf("unexpected report %+v", stats.Report)
	}
	apply(receipt, true)
	c.AccountIDs = nil
	apply(c.JSON(), true)
	status("statistics", "")
	if sends.Load() != 1 || reads.Load() != 1 {
		t.Fatalf("expected exactly one message and one read, got %d and %d", sends.Load(), reads.Load())
	}
}
