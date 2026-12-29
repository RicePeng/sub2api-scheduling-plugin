package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"sub2api.local/cache-manager/internal/adminapi"
	"sub2api.local/cache-manager/internal/config"
)

const accountQualityScope = "account-cache-all-v3"
const qualityHistoryLimit = 3

type legacyQualityTrack struct {
	LastSample   string `json:"last_sample,omitempty"`
	LegacyAnchor string `json:"legacy_anchor,omitempty"`
}

func qualityWindowMaxAge(rule config.Rule) time.Duration {
	seconds := rule.QualityWindowSeconds
	if seconds < 1 {
		seconds = config.DefaultQualityWindowSeconds
	}
	return time.Duration(seconds) * time.Second
}

func policyDiffersForHealth(previous, current config.Rule) bool {
	if previous.QualityWindowSeconds == 0 {
		previous.QualityWindowSeconds = current.QualityWindowSeconds
	}
	// The pre-0.1.4 ledger has none of the realtime fields. Do not treat the
	// newly supplied defaults as an operator policy change.
	if previous.InstantEvictionSamples == 0 && previous.InstantEvictionHits == 0 &&
		previous.InstantEvictionTTFTMs == 0 && previous.InstantEvictionCacheRatio == 0 {
		previous.InstantEvictionEnabled = current.InstantEvictionEnabled
		previous.InstantEvictionSamples, previous.InstantEvictionHits = current.InstantEvictionSamples, current.InstantEvictionHits
		previous.InstantEvictionTTFTMs, previous.InstantEvictionCacheRatio = current.InstantEvictionTTFTMs, current.InstantEvictionCacheRatio
	}
	if previous.QualityGrades == (config.QualityGrades{}) {
		previous.QualityGrades = config.DefaultQualityGrades()
	}
	if current.QualityGrades == (config.QualityGrades{}) {
		current.QualityGrades = config.DefaultQualityGrades()
	}
	// Legacy standalone thresholds no longer affect quality decisions.
	previous.MinCacheRatio, previous.MaxAverageFirstTokenMs = 0, 0
	current.MinCacheRatio, current.MaxAverageFirstTokenMs = 0, 0
	return config.NormalizeRule(previous) != config.NormalizeRule(current)
}

// Compare timestamps and numeric IDs, not their variable-width encodings.
func sampleAfter(a, b string) bool {
	ta, ia, okA := adminapi.ParseSampleKey(a)
	tb, ib, okB := adminapi.ParseSampleKey(b)
	return okA && okB && (ta.After(tb) || (ta.Equal(tb) && ia > ib))
}

func latestSample(current, candidate string) string {
	if _, _, ok := adminapi.ParseSampleKey(candidate); ok && (current == "" || sampleAfter(candidate, current)) {
		return candidate
	}
	return current
}

func legacyQualityAnchor(r *ActionRecord) string {
	if r == nil {
		return ""
	}
	if r.QualityScope == accountQualityScope {
		return r.QualityLegacyAnchor
	}
	// A single cutoff after all consumed legacy windows avoids reusing calls
	// from either per-model windows or the previous account window.
	last := latestSample("", r.QualityLegacyAnchor)
	last = latestSample(last, r.LastQualityWindow)
	if r.QualityHistoryRetry != nil {
		last = latestSample(last, r.QualityHistoryRetry.Through)
	}
	for _, track := range r.QualityTracks {
		last = latestSample(last, track.LastSample)
		last = latestSample(last, track.LegacyAnchor)
	}
	if kind, key, ok := strings.Cut(r.LastBadSample, ":"); ok && (kind == "cache" || kind == "ttft") {
		last = latestSample(last, key)
	}
	return last
}

func resetQualityProgress(r *ActionRecord) {
	r.BadWindows, r.GoodWindows = 0, 0
	r.LastQualifiedRequests = 0
	r.LastQualityWindow, r.QualityReason = "", ""
	r.QualityEvaluatedAt = nil
}

func migrateQualityWindow(r *ActionRecord) {
	if r.QualityScope == accountQualityScope {
		return
	}
	r.QualityLegacyAnchor = legacyQualityAnchor(r)
	r.QualityScope, r.QualityTracks = accountQualityScope, nil
	r.QualityHistoryRetry = nil
	if r.FailureKind == "" && r.HoldUntil != nil &&
		(strings.HasPrefix(r.LastBadSample, "cache:") || strings.HasPrefix(r.LastBadSample, "ttft:")) {
		r.FailureKind = "quality"
	}
	r.LastBadSample = ""
	resetQualityProgress(r)
}

type accountQualityHistory struct {
	AdminURL      string                        `json:"admin_url"`
	Executor      string                        `json:"executor"`
	SamplingSince time.Time                     `json:"sampling_since"`
	Scope         string                        `json:"scope"`
	LastSample    string                        `json:"last_sample"`
	History       []QualityWindowHistory        `json:"history"`
	LegacyBuckets map[string]legacyQualityTrack `json:"buckets,omitempty"`
}

type qualityHistoryRetry struct {
	Since   time.Time `json:"since"`
	Through string    `json:"through"`
}

// Keep just the boundary of the last segment when a trial advances SampleSince.
// Its diagnostic windows can be reconstructed without storing them in actions.
func rememberPriorQualityHistory(r *ActionRecord, item *managedAccount, since time.Time) {
	if r.SampleSince != nil && r.SampleSince.After(since) {
		since = *r.SampleSince
	}
	through := r.LastQualityWindow
	if n := len(item.qualityWindows); n != 0 {
		through = latestSample(through, item.qualityWindows[n-1].LastSample)
	}
	at, _, ok := adminapi.ParseSampleKey(through)
	if !ok || at.Before(since) {
		return
	}
	if item.history != nil && item.history.LastSample != "" && !sampleAfter(through, item.history.LastSample) {
		return
	}
	r.QualityHistoryRetry = &qualityHistoryRetry{Since: since, Through: through}
}

func retryPriorQualityHistory(ctx context.Context, api API, row *AccountStatus, record *ActionRecord, rule config.Rule, history *accountQualityHistory) ([]adminapi.QualityWindow, bool, int) {
	retry := record.QualityHistoryRetry
	if retry == nil || (history.LastSample != "" && !sampleAfter(retry.Through, history.LastSample)) {
		return nil, false, 0
	}
	until, _, ok := adminapi.ParseSampleKey(retry.Through)
	if !ok {
		return nil, false, 0
	}
	w, err := api.RecentUsageSince(ctx, row.ID, retry.Since, until, rule.MinInputTokens)
	w.SealQuality(retry.Since, latestSample(history.LastSample, record.QualityLegacyAnchor), qualityWindowMaxAge(rule))
	windows := w.QualityWindows
	if w.QualityScanLimitReached && w.QualityCurrent != nil && !w.QualityCurrent.WindowKnown {
		windows = w.QualityPredecessors(retry.Since, retry.Through, qualityHistoryLimit, qualityWindowMaxAge(rule))
	}
	windows = slices.DeleteFunc(windows, func(window adminapi.QualityWindow) bool {
		return sampleAfter(window.LastSample, retry.Through)
	})
	if err != nil || len(windows) == 0 || windows[len(windows)-1].LastSample != retry.Through {
		row.Error = joinError(row.Error, "无法补齐恢复试运行前的质量窗口历史")
		return nil, true, w.PagesRead
	}
	return windows, false, w.PagesRead
}

// Keep bounded diagnostic histories separate from authoritative scheduling
// decisions and restoration data.
func historyKey(id int64) string { return "quality-history." + strconv.FormatInt(id, 10) }

func clearQualityHistory(ctx context.Context, store Store, id int64, c config.Config, session time.Time) error {
	history := accountQualityHistory{AdminURL: c.AdminURL, Executor: c.ExecutorHostname,
		SamplingSince: session, Scope: accountQualityScope}
	raw, err := json.Marshal(history)
	if err != nil {
		return err
	}
	return store.Set(ctx, historyKey(id), raw)
}

func readQualityHistory(ctx context.Context, store Store, c config.Config, row *AccountStatus, session time.Time) *accountQualityHistory {
	raw, err := store.Get(ctx, historyKey(row.ID))
	var saved accountQualityHistory
	if err != nil || (len(raw) != 0 && json.Unmarshal(raw, &saved) != nil) {
		row.Error = joinError(row.Error, "无法读取质量窗口历史，当前窗口未确认")
		return nil
	}
	if saved.AdminURL != c.AdminURL || saved.Executor != c.ExecutorHostname || !saved.SamplingSince.Equal(session) {
		saved = accountQualityHistory{AdminURL: c.AdminURL, Executor: c.ExecutorHostname, SamplingSince: session}
	}
	if saved.Scope != accountQualityScope {
		saved.Scope, saved.History = accountQualityScope, nil
		saved.LastSample = latestSample("", saved.LastSample)
		for _, track := range saved.LegacyBuckets {
			saved.LastSample = latestSample(saved.LastSample, track.LastSample)
			saved.LastSample = latestSample(saved.LastSample, track.LegacyAnchor)
		}
	}
	saved.LegacyBuckets = nil
	return &saved
}

const qualityGradeMinimumRequests = config.QualityWindowRequests * 4 / 5

type qualityGradeSummary struct {
	Key, Reason                              string
	Excellent, Good, Fair, Abnormal, Unknown int
	Qualified                                int
}

func qualityGradeLabel(key string) string {
	return map[string]string{"healthy": "优秀", "good": "良好", "fair": "一般", "abnormal": "异常", "pending": "待评估"}[key]
}

// qualityGrade classifies every request in a complete account window. The
// averages do not determine the ordinary group quality grade.
func qualityGrade(grades config.QualityGrades, window adminapi.QualityWindow) qualityGradeSummary {
	if grades == (config.QualityGrades{}) {
		grades = config.DefaultQualityGrades()
	}
	summary := qualityGradeSummary{Key: "pending"}
	if len(window.Recent) != config.QualityWindowRequests {
		summary.Reason = fmt.Sprintf("待评估 · 窗口样本 %d/%d", len(window.Recent), config.QualityWindowRequests)
		return summary
	}
	for _, sample := range window.Recent {
		if sample.FirstTokenMs == nil || *sample.FirstTokenMs < 0 || math.IsNaN(sample.CacheRatio) || math.IsInf(sample.CacheRatio, 0) || sample.CacheRatio < 0 || sample.CacheRatio > 1 {
			summary.Unknown++
			continue
		}
		cache, ttft := sample.CacheRatio, float64(*sample.FirstTokenMs)
		switch {
		case cache >= grades.Healthy.MinCacheRatio && ttft <= float64(grades.Healthy.MaxFirstTokenMs):
			summary.Excellent++
		case cache >= grades.Good.MinCacheRatio && ttft <= float64(grades.Good.MaxFirstTokenMs):
			summary.Good++
		case cache >= grades.Fair.MinCacheRatio && ttft <= float64(grades.Fair.MaxFirstTokenMs):
			summary.Fair++
		default:
			summary.Abnormal++
		}
	}
	summary.Qualified = summary.Excellent + summary.Good + summary.Fair
	if summary.Unknown > 0 {
		summary.Reason = fmt.Sprintf("待评估 · 首字样本缺失 %d 次", summary.Unknown)
		return summary
	}
	switch {
	case summary.Excellent >= qualityGradeMinimumRequests:
		summary.Key, summary.Qualified = "healthy", summary.Excellent
	case summary.Excellent+summary.Good >= qualityGradeMinimumRequests:
		summary.Key, summary.Qualified = "good", summary.Excellent+summary.Good
	case summary.Qualified >= qualityGradeMinimumRequests:
		summary.Key = "fair"
	default:
		summary.Key = "abnormal"
	}
	summary.Reason = fmt.Sprintf("%s · %d/%d 达标 · 异常 %d（优秀 %d，良好 %d，一般 %d）", qualityGradeLabel(summary.Key), summary.Qualified, config.QualityWindowRequests, summary.Abnormal, summary.Excellent, summary.Good, summary.Fair)
	return summary
}

func qualityMeasurement(rule config.Rule, window adminapi.QualityWindow) (bad, known bool, reason string, summary qualityGradeSummary) {
	summary = qualityGrade(rule.QualityGrades, window)
	return summary.Key == "abnormal", summary.Key != "pending", summary.Reason, summary
}

func freshQualityWindow(window adminapi.QualityWindow, after string) bool {
	return window.WindowKnown && window.Requests == config.QualityWindowRequests &&
		sampleAfter(window.LastSample, window.FirstSample) &&
		(after == "" || sampleAfter(window.FirstSample, after))
}

func writeQualityHistory(ctx context.Context, store Store, item *managedAccount, rule config.Rule, now time.Time) {
	saved := item.history
	if saved == nil || item.deferHistory {
		return
	}
	if item.recordResetHistory {
		saved.History = nil
		saved.LastSample = ""
		raw, err := json.Marshal(saved)
		if err != nil || store.Set(ctx, historyKey(item.row.ID), raw) != nil {
			item.row.Error = joinError(item.row.Error, "无法清空质量窗口历史")
		} else {
			item.recordResetHistory = false
		}
		return
	}
	// Preserve the older cursor until its missing history is recovered or is
	// displaced by a complete set of three new windows.
	if item.priorQualityPending && len(item.priorQualityWindows)+len(item.qualityWindows) < qualityHistoryLimit {
		return
	}
	next := *saved
	for _, window := range slices.Concat(item.priorQualityWindows, item.qualityWindows) {
		if !freshQualityWindow(window, next.LastSample) {
			continue
		}
		start, _, _ := adminapi.ParseSampleKey(window.FirstSample)
		end, _, _ := adminapi.ParseSampleKey(window.LastSample)
		summary := qualityGrade(rule.QualityGrades, window)
		result := summary.Key
		entry := QualityWindowHistory{WindowStart: start.UTC(), WindowEnd: end.UTC(), RecordedAt: now.UTC(),
			Requests: window.Requests, MinInputTokens: window.MinInputTokens,
			ExcludedSmallRequests: window.ExcludedSmallRequests, ExcludedUnknownRequests: window.ExcludedUnknownRequests,
			CacheRatio: window.CacheRatio, AverageFirstTokenMs: window.AverageFirstTokenMs, FirstTokenSamples: window.FirstTokenSamples,
			InputTokens: window.InputTokens, OutputTokens: window.OutputTokens,
			CacheCreationTokens: window.CacheCreationTokens, CacheReadTokens: window.CacheReadTokens,
			TotalCost: window.TotalCost, ActualCost: window.ActualCost, DurationMs: window.DurationMs,
			DurationSamples: window.DurationSamples,
			QualityGrade:    result, ExcellentRequests: summary.Excellent, GoodRequests: summary.Good, FairRequests: summary.Fair,
			AbnormalRequests: summary.Abnormal, UnknownRequests: summary.Unknown, QualifiedRequests: summary.Qualified,
			Models: modelDetails(window.Models), Result: result, Reason: summary.Reason}
		next.History = append([]QualityWindowHistory{entry}, next.History[:min(qualityHistoryLimit-1, len(next.History))]...)
		next.LastSample = window.LastSample
	}
	if next.LastSample == saved.LastSample {
		return
	}
	raw, err := json.Marshal(next)
	if err != nil || store.Set(ctx, historyKey(item.row.ID), raw) != nil {
		item.row.Error = joinError(item.row.Error, "无法保存质量窗口历史")
		return
	}
	*saved = next
}

func evaluateQuality(r *ActionRecord, item *managedAccount, rule config.Rule, now time.Time, recovering bool) (failed, healthy bool) {
	row := &item.row
	if row.quality == nil || !row.quality.WindowKnown {
		return false, false
	}
	after := latestSample(r.QualityLegacyAnchor, r.LastQualityWindow)
	for _, window := range item.qualityWindows {
		if !freshQualityWindow(window, after) {
			continue
		}
		after, r.LastQualityWindow, r.QualityEvaluatedAt = window.LastSample, window.LastSample, &now
		// A complete account window is the unit of quality and fault
		// confirmation. Cache and TTFT are evaluated together for this window.
		bad, known, reason, summary := qualityMeasurement(rule, window)
		r.QualityReason = reason
		r.LastQualifiedRequests = 0
		switch {
		case !known:
			// An unknown completed window cannot continue either streak.
			r.BadWindows, r.GoodWindows = 0, 0
		case bad:
			r.BadWindows, r.GoodWindows = r.BadWindows+1, 0
			if r.BadWindows >= triggerWindows(rule) {
				row.Reason = fmt.Sprintf("%s，账号连续 %d 个不重叠窗口异常", r.QualityReason, r.BadWindows)
				return true, false
			}
		default:
			r.BadWindows, r.GoodWindows = 0, r.GoodWindows+1
			r.LastQualifiedRequests = summary.Excellent + summary.Good + summary.Fair
		}
	}
	return false, recovering && r.GoodWindows >= max(1, item.recoveryWindows)
}

func freshInstantEviction(item *managedAccount, rule config.Rule) (sample, reason string, snapshots []QualitySampleSnapshot) {
	r, current := item.record, item.row.quality
	if !rule.InstantEvictionEnabled || current == nil || !current.WindowKnown ||
		(r.FailureKind != "" && r.RecoveryStartedAt == nil) {
		return "", "", nil
	}
	after := latestSample(r.LastQualityWindow, r.LastBadSample)
	for _, window := range item.qualityWindows {
		if freshQualityWindow(window, r.LastQualityWindow) && (after == "" || sampleAfter(window.LastSample, after)) {
			if failed, reason, samples := instantEvictionWithSamples(&window, rule); failed {
				return window.LastSample, reason, qualitySampleSnapshots(samples)
			}
		}
	}
	if current.LastSample != "" && (after == "" || sampleAfter(current.LastSample, after)) {
		if failed, reason, samples := instantEvictionWithSamples(current, rule); failed {
			return current.LastSample, reason, qualitySampleSnapshots(samples)
		}
	}
	return "", "", nil
}

func instantEviction(window *adminapi.QualityWindow, rule config.Rule) (bool, string) {
	failed, message, _ := instantEvictionWithSamples(window, rule)
	return failed, message
}

func instantEvictionWithSamples(window *adminapi.QualityWindow, rule config.Rule) (bool, string, []adminapi.QualitySample) {
	if !rule.InstantEvictionEnabled || window == nil {
		return false, "", nil
	}
	failed, matchReason, samples := window.RecentQualityEvictionWithSamples(rule.InstantEvictionSamples, rule.InstantEvictionHits,
		rule.InstantEvictionCacheRatio, int64(rule.InstantEvictionTTFTMs))
	if !failed {
		return false, "", nil
	}
	message := fmt.Sprintf("实时切除：%d 次滚动窗口内命中 %d 次", rule.InstantEvictionSamples, rule.InstantEvictionHits)
	if matchReason == "mixed" {
		message += fmt.Sprintf("（单次缓存 < %.1f%% 或首字 > %g 秒）", rule.InstantEvictionCacheRatio*100, float64(rule.InstantEvictionTTFTMs)/1000)
	} else if strings.Contains(matchReason, "cache") {
		message += fmt.Sprintf("（单次缓存 < %.1f%%）", rule.InstantEvictionCacheRatio*100)
	} else {
		message += fmt.Sprintf("（单次首字 > %d ms）", rule.InstantEvictionTTFTMs)
	}
	return true, message, samples
}

func qualitySampleSnapshots(samples []adminapi.QualitySample) []QualitySampleSnapshot {
	if len(samples) == 0 {
		return nil
	}
	snapshots := make([]QualitySampleSnapshot, 0, len(samples))
	for _, sample := range samples {
		item := QualitySampleSnapshot{CacheRatio: sample.CacheRatio}
		if sample.FirstTokenMs != nil {
			value := *sample.FirstTokenMs
			item.FirstTokenMs = &value
		}
		snapshots = append(snapshots, item)
	}
	return snapshots
}

func modelDetails(models []adminapi.QualityModelUsage) []adminapi.QualityModelUsage {
	if models == nil {
		return []adminapi.QualityModelUsage{}
	}
	return models
}

func fillQualityStatus(row *AccountStatus, r *ActionRecord, saved *accountQualityHistory, rule config.Rule) {
	if row.quality == nil && (saved == nil || len(saved.History) == 0) {
		return
	}
	status := &QualityStatus{MinInputTokens: row.MinInputTokens,
		History: []QualityWindowHistory{}, Models: []adminapi.QualityModelUsage{},
		InstantSamples: row.InstantEvictionSamples,
		Reason:         "未到达已知窗口边界，当前窗口不可确认"}
	if saved != nil && len(saved.History) != 0 {
		status.History = saved.History
	}
	if w := row.quality; w != nil {
		status.Requests, status.FirstTokenSamples, status.CacheRatio, status.AverageFirstTokenMs =
			w.Requests, w.FirstTokenSamples, w.CacheRatio, w.AverageFirstTokenMs
		status.MinInputTokens, status.ExcludedSmallRequests, status.ExcludedUnknownRequests =
			w.MinInputTokens, w.ExcludedSmallRequests, w.ExcludedUnknownRequests
		status.InputTokens, status.OutputTokens = w.InputTokens, w.OutputTokens
		status.CacheCreationTokens, status.CacheReadTokens = w.CacheCreationTokens, w.CacheReadTokens
		status.TotalCost, status.ActualCost = w.TotalCost, w.ActualCost
		status.DurationMs, status.DurationSamples = w.DurationMs, w.DurationSamples
		status.WindowKnown, status.Models = w.WindowKnown, modelDetails(w.Models)
		summary := qualityGrade(rule.QualityGrades, *w)
		status.QualityGrade, status.ExcellentRequests, status.GoodRequests, status.FairRequests = summary.Key, summary.Excellent, summary.Good, summary.Fair
		status.AbnormalRequests, status.UnknownRequests, status.QualifiedRequests = summary.Abnormal, summary.Unknown, summary.Qualified
		status.InstantWindow, status.InstantHits = row.InstantEvictionWindow, row.InstantEvictionHits
		status.InstantCacheRatio, status.InstantTTFTMs = row.InstantEvictionCache, row.InstantEvictionTTFTMs
		status.InstantTrigger = row.InstantEvictionTrigger
		if w.WindowKnown {
			status.Reason = "等待账号完整质量窗口"
		}
	}
	if r != nil {
		status.BadWindows, status.GoodWindows, status.LastEvaluatedAt = r.BadWindows, r.GoodWindows, r.QualityEvaluatedAt
		if r.QualityReason != "" {
			status.Reason = r.QualityReason
		}
	}
	row.QualitySampling = status
}
