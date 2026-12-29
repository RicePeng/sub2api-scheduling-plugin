package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"sub2api.local/cache-manager/internal/config"
	pluginv1 "sub2api.local/cache-manager/internal/hostapi"
	"sub2api.local/cache-manager/internal/updates"
)

func TestUpdateCheckThroughConfigBridge(t *testing.T) {
	s := New("0.1.8-dev", "fixture")
	defer s.Close()
	ctx := t.Context()
	var calls atomic.Int32
	finish := make(chan struct{})
	s.checkLatest = func(ctx context.Context, current string) (updates.Release, error) {
		if current != "0.1.8-dev" {
			t.Errorf("unexpected current version %q", current)
		}
		if calls.Add(1) == 1 {
			select {
			case <-finish:
				return updates.Release{LatestVersion: "0.1.8", Available: true}, nil
			case <-ctx.Done():
				return updates.Release{}, ctx.Err()
			}
		}
		return updates.Release{}, errors.New("检查更新超时，请稍后重试")
	}
	validate := func(raw string, valid bool) []byte {
		t.Helper()
		v, err := s.ValidateConfig(ctx, &pluginv1.ValidateConfigRequest{ConfigJson: []byte(raw)})
		if err != nil || v.GetValid() != valid {
			t.Fatalf("unexpected validation result: %v %s", err, v.GetMessage())
		}
		return v.GetNormalizedConfigJson()
	}
	apply := func(raw []byte) {
		t.Helper()
		a, err := s.ApplyConfig(ctx, &pluginv1.ApplyConfigRequest{ConfigJson: raw})
		if err != nil || !a.GetApplied() {
			t.Fatalf("apply failed: %v %s", err, a.GetMessage())
		}
	}
	waitStatus := func(state string) *updateStatus {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for {
			h, err := s.Health(ctx, &pluginv1.HealthRequest{})
			var status struct {
				Check *updateStatus `json:"update_check"`
			}
			if err != nil || !h.GetHealthy() || json.Unmarshal([]byte(h.GetStatusJson()), &status) != nil {
				t.Fatal("update check made plugin status unavailable")
			}
			if status.Check != nil && status.Check.State == state {
				return status.Check
			}
			if time.Now().After(deadline) {
				t.Fatalf("expected %s, got %+v", state, status.Check)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	// A temporary validation process has never received a normal ApplyConfig.
	validate(`{"update_check":"disabled"}`, false)
	// An enabled installation needs neither a management key nor an account.
	original := validate("{}", true)
	apply(original)
	validate(`{"update_check":"bad","poll_seconds":120}`, false)
	validate(`{"update_check":"bad","account_request":{"token":"other"}}`, false)
	validate(`{"update_check":""}`, false)
	normalized := validate(`{"update_check":"check-1"}`, true)
	if !bytes.Equal(normalized, original) || calls.Load() != 0 {
		t.Fatal("validation changed the saved config or performed network I/O")
	}
	apply(normalized)
	if v := waitStatus("running"); v.Token != "check-1" {
		t.Fatal("wrong check in progress")
	}
	validate(`{"update_check":"check-2"}`, false)
	close(finish)
	got := waitStatus("done")
	if !got.Available || got.LatestVersion != "0.1.8" || got.CheckedAt == nil || got.Token != "check-1" {
		t.Fatalf("wrong release in status: %+v", got)
	}
	apply(normalized)
	validate(`{"update_check":"check-1"}`, false)
	apply(validate(`{"update_check":"retry"}`, true))
	if failed := waitStatus("failed"); failed.Token != "retry" || failed.Error == "" || failed.LatestVersion != "" || calls.Load() != 2 {
		t.Fatalf("unexpected retry result: %+v, calls=%d", failed, calls.Load())
	}
}

func TestUpdateCheckCannotReplayAfterValidationIsSuperseded(t *testing.T) {
	s := New("0.1.8-dev", "fixture")
	defer s.Close()
	s.checkLatest = func(context.Context, string) (updates.Release, error) {
		return updates.Release{}, errors.New("unexpected check")
	}
	ctx := t.Context()
	c := config.Defaults()
	c.AdminURL, c.AdminAPIKey = "https://example.invalid/api/v1", "fixture-key"
	saved := c.JSON()
	if a, _ := s.ApplyConfig(ctx, &pluginv1.ApplyConfigRequest{ConfigJson: saved}); !a.GetApplied() {
		t.Fatal(a.GetMessage())
	}
	c.UpdateCheck = "one"
	if a, _ := s.ApplyConfig(ctx, &pluginv1.ApplyConfigRequest{ConfigJson: c.JSON()}); a.GetApplied() {
		t.Fatal("accepted an unvalidated command")
	}
	for _, raw := range [][]byte{c.JSON(), saved} {
		if v, _ := s.ValidateConfig(ctx, &pluginv1.ValidateConfigRequest{ConfigJson: raw}); !v.GetValid() {
			t.Fatal(v.GetMessage())
		}
	}
	a, _ := s.ApplyConfig(ctx, &pluginv1.ApplyConfigRequest{ConfigJson: saved})
	h, _ := s.Health(ctx, &pluginv1.HealthRequest{})
	if !a.GetApplied() || bytes.Contains([]byte(h.GetStatusJson()), []byte("update_check")) {
		t.Fatal("ordinary configuration restored an abandoned check")
	}
}
