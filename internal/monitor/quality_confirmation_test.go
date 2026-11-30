package monitor

import (
	"context"
	"testing"
	"time"

	"sub2api.local/cache-manager/internal/config"
)

func TestHTTPRegularQualityConfirmsDistinctConsecutiveWindowsWithoutDwell(t *testing.T) {
	for _, tc := range []struct {
		name, intervening string
		trailingHealthy   bool
		wantFault         bool
	}{
		{name: "two windows in first poll", wantFault: true},
		{name: "confirmed pair precedes a healthy window in same poll", trailingHealthy: true, wantFault: true},
		{name: "healthy resets streak", intervening: "high-cache"},
		{name: "pending resets streak", intervening: "unknown-ttft"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, _, store, now, add, _ := setupHTTPQuality(t, .8, 1000)
			at := now.Add(time.Second)
			add(20, at, "bad", "a", "sync")
			if tc.intervening != "" {
				add(20, at, tc.intervening, "b", "stream")
			}
			add(20, at, "bad", "c", "sync")
			if tc.trailingHealthy {
				add(20, at, "high-cache", "d", "stream")
			}
			e.Cycle(context.Background(), at)
			row, r := snapshotAccount(t, e, 7), ledgerOf(t, store).Records["7"]
			if tc.wantFault {
				if r.FailureCount != 1 || r.FailureKind != "quality" || row.Schedulable || r.HoldUntil == nil {
					t.Fatalf("second distinct abnormal window did not trigger an immediate hold: row=%+v record=%+v", row, r)
				}
				if r.RecoveryFailureKind != "quality_window" {
					t.Fatalf("quality failure was not classified for recovery diagnostics: %+v", r)
				}
			} else if r.BadWindows != 1 || r.FailureCount != 0 || !row.Schedulable {
				t.Fatalf("intervening window did not break the abnormal streak: row=%+v record=%+v", row, r)
			}
		})
	}
}

func TestHTTPRegularQualityAndSingleWindowRecoveryFollowConfiguredFairGrade(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		fairTTFT                 int
		wantFault, wantRecovered bool
	}{
		{name: "default 50s cap accepts slow sample", fairTTFT: 50000},
		{name: "configured 18s cap pauses and accepts fair trial", fairTTFT: 18000, wantFault: true, wantRecovered: true},
		{name: "configured 16s cap pauses and rejects trial", fairTTFT: 16000, wantFault: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, c, store, now, add, _ := setupHTTPQuality(t, 0, 0)
			grades := config.DefaultQualityGrades()
			if tc.wantFault {
				grades.Good.MaxFirstTokenMs = 15000
			}
			grades.Fair.MaxFirstTokenMs = tc.fairTTFT
			c.Rule.QualityGrades = grades
			rule := c.GroupRules["general"]
			c.GroupRules["general"] = rule
			if err := e.Apply(c); err != nil {
				t.Fatal(err)
			}
			at := now.Add(time.Second)
			add(config.QualityWindowRequests, at, "boundary-top-slow", "m", "sync")
			e.Cycle(context.Background(), at)
			r := ledgerOf(t, store).Records["7"]
			wantBad := 0
			if tc.wantFault {
				wantBad = 1
			}
			if !snapshotAccount(t, e, 7).Schedulable || r.FailureCount != 0 || r.BadWindows != wantBad {
				t.Fatalf("one complete window was not evaluated independently: %+v", r)
			}
			at = at.Add(time.Second)
			add(20, at, "boundary-top-slow", "m", "stream")
			e.Cycle(context.Background(), at)
			r = ledgerOf(t, store).Records["7"]
			if !tc.wantFault {
				if r.FailureCount != 0 || !snapshotAccount(t, e, 7).Schedulable {
					t.Fatalf("a higher configured cap did not accept the same samples: %+v", r)
				}
				return
			}
			if r.FailureCount != 1 || r.HoldUntil == nil || snapshotAccount(t, e, 7).Schedulable {
				t.Fatalf("two consecutive abnormal windows did not trigger a hold: %+v", r)
			}
			trial := *r.HoldUntil
			e.Cycle(context.Background(), trial)
			at = trial.Add(time.Second)
			add(19, at, "configured-fair", "trial", "ws_v2")
			e.Cycle(context.Background(), at)
			row := snapshotAccount(t, e, 7)
			if !row.RecoveryTrial || row.State != "recovering" {
				t.Fatalf("a partial trial window triggered recovery: %+v", row)
			}
			at = at.Add(time.Second)
			add(1, at, "configured-fair", "trial", "ws_v2")
			e.Cycle(context.Background(), at)
			row = snapshotAccount(t, e, 7)
			if !tc.wantRecovered {
				if !row.RecoveryTrial || row.State != "recovering" || row.FailureCount != 1 || row.QualityBadWindows != 1 {
					t.Fatalf("window below configured fair grade recovered or immediately failed the trial: %+v", row)
				}
				return
			}
			if row.RecoveryTrial || row.State != "ready" || !row.Schedulable || row.FailureCount != 1 {
				t.Fatalf("one complete fair-grade window did not finish recovery independently of rolling TTFT: %+v", row)
			}
		})
	}
}
