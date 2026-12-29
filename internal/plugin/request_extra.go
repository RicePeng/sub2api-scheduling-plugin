package plugin

import (
	"math"
	"time"

	"sub2api.local/cache-manager/internal/adminapi"
	"sub2api.local/cache-manager/internal/monitor"
)

// Only completed rankings can replace the last successful comparison point.
// Caller holds requestMu. Neither the prompts nor raw samples are retained.
func (s *Server) recordFingerprint(state *monitor.AccountRequestStatus, report *monitor.FingerprintResult, now time.Time) {
	if s.fingerprintHistory == nil {
		s.fingerprintHistory = make(map[int64]*monitor.FingerprintResult)
	}
	report.Model, report.Samples, report.CheckedAt = state.Model, state.Samples, now
	state.PreviousFingerprint = s.fingerprintHistory[state.AccountID]
	state.Fingerprint = report
	s.fingerprintHistory[state.AccountID] = report
}

// Only report counters present in every sample. A partial sum is misleading.
func combinedUsage(a, b *adminapi.RequestUsage) *adminapi.RequestUsage {
	if a == nil || b == nil {
		return nil
	}
	add := func(x, y *int64) *int64 {
		if x == nil || y == nil || *x > math.MaxInt64-*y {
			return nil
		}
		sum := *x + *y
		return &sum
	}
	u := adminapi.RequestUsage{
		InputTokens: add(a.InputTokens, b.InputTokens), OutputTokens: add(a.OutputTokens, b.OutputTokens),
		TotalTokens: add(a.TotalTokens, b.TotalTokens),
	}
	if u == (adminapi.RequestUsage{}) {
		return nil
	}
	return &u
}
