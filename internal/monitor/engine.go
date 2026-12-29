package monitor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"sync"
	"time"

	"sub2api.local/cache-manager/internal/adminapi"
	"sub2api.local/cache-manager/internal/config"
)

type Store interface {
	Get(context.Context, string) ([]byte, error)
	Set(context.Context, string, []byte) error
}

type API interface {
	Account(context.Context, int64) (adminapi.Account, error)
	RecentUsageSince(context.Context, int64, time.Time, time.Time, int64, ...string) (adminapi.Window, error)
	Rates(context.Context) (map[int64]*adminapi.RateSnapshot, error)
	ClearError(context.Context, int64) error
	SetSchedulable(context.Context, int64, bool) error
	SetPriority(context.Context, int64, int) error
	Close()
}

type AccountStatus struct {
	MaintenanceUntil         int64    `json:"maintenance_until,omitempty"`
	SchedulingScore          *float64 `json:"scheduling_score,omitempty"`
	callable                 bool
	ID                       int64                   `json:"id"`
	Name                     string                  `json:"name"`
	Platform                 string                  `json:"platform"`
	Type                     string                  `json:"type"`
	BaseURL                  string                  `json:"base_url,omitempty"`
	Group                    string                  `json:"group"`
	Fallback                 bool                    `json:"fallback"`
	FallbackState            string                  `json:"fallback_state,omitempty"`
	FallbackAttempt          int                     `json:"fallback_attempt"`
	FallbackLimit            int                     `json:"fallback_limit"`
	RateMode                 string                  `json:"rate_mode"`
	FixedRate                *float64                `json:"fixed_rate"`
	Status                   string                  `json:"status"`
	Schedulable              bool                    `json:"schedulable"`
	DesiredSchedulable       *bool                   `json:"desired_schedulable"`
	Priority                 int                     `json:"priority"`
	AccountRate              *float64                `json:"account_rate"`
	UpstreamRate             *float64                `json:"upstream_rate"`
	EffectiveRate            *float64                `json:"effective_rate"`
	Requests                 int                     `json:"requests"`
	MinInputTokens           int64                   `json:"min_input_tokens"`
	ExcludedSmallRequests    int                     `json:"excluded_small_requests"`
	ExcludedUnknownRequests  int                     `json:"excluded_unknown_requests"`
	InputTokens              int64                   `json:"input_tokens"`
	CacheCreationTokens      int64                   `json:"cache_creation_tokens"`
	CacheReadTokens          int64                   `json:"cache_read_tokens"`
	OutputTokens             int64                   `json:"output_tokens"`
	TotalTokens              int64                   `json:"total_tokens"`
	TotalCost                float64                 `json:"total_cost"`
	ActualCost               float64                 `json:"actual_cost"`
	AverageDurationMs        *float64                `json:"average_duration_ms,omitempty"`
	CacheRatio               *float64                `json:"cache_ratio"`
	Complete                 bool                    `json:"complete"`
	AverageFirstTokenMs      *float64                `json:"average_first_token_ms"`
	FirstTokenSamples        int                     `json:"first_token_samples"`
	QualityGrade             string                  `json:"quality_grade,omitempty"`
	QualityGradeCacheRatio   *float64                `json:"quality_grade_cache_ratio,omitempty"`
	QualityExcellentRequests int                     `json:"quality_excellent_requests"`
	QualityGoodRequests      int                     `json:"quality_good_requests"`
	QualityFairRequests      int                     `json:"quality_fair_requests"`
	QualityAbnormalRequests  int                     `json:"quality_abnormal_requests"`
	QualityUnknownRequests   int                     `json:"quality_unknown_requests"`
	QualityQualifiedRequests int                     `json:"quality_qualified_requests"`
	FirstTokenLimitReached   bool                    `json:"first_token_limit_reached,omitempty"`
	RecoveryAt               *time.Time              `json:"recovery_at,omitempty"`
	SampleKey                string                  `json:"-"`
	SampleEndKey             string                  `json:"-"`
	FirstTokenSampleKey      string                  `json:"-"`
	State                    string                  `json:"state"`
	StatusSince              *time.Time              `json:"status_since,omitempty"`
	QualityBadWindows        int                     `json:"quality_bad_windows"`
	QualityGoodWindows       int                     `json:"quality_good_windows"`
	InstantEvictionWindow    int                     `json:"instant_eviction_window"`
	InstantEvictionHits      int                     `json:"instant_eviction_hits"`
	InstantEvictionCache     *float64                `json:"instant_eviction_cache_ratio,omitempty"`
	InstantEvictionTTFTMs    int                     `json:"instant_eviction_ttft_ms,omitempty"`
	InstantEvictionTrigger   string                  `json:"instant_eviction_trigger,omitempty"`
	InstantEvictionSamples   []QualitySampleSnapshot `json:"instant_eviction_samples,omitempty"`
	QualitySampling          *QualityStatus          `json:"quality_sampling,omitempty"`
	QualityScanLimitReached  bool                    `json:"quality_scan_limit_reached"`
	FailureKind              string                  `json:"failure_kind,omitempty"`
	FailureCount             int                     `json:"failure_count"`
	TemporaryFailures        int                     `json:"temporary_failures"`
	RecoveryAttempts         int                     `json:"recovery_attempts"`
	RecoveryFailures         int                     `json:"recovery_failures"`
	RecoveryFailureKind      string                  `json:"recovery_failure_kind,omitempty"`
	RecoveryFailureAt        *time.Time              `json:"recovery_failure_at,omitempty"`
	LastFailureAt            *time.Time              `json:"last_failure_at,omitempty"`
	LastRecoveryAttemptAt    *time.Time              `json:"last_recovery_attempt_at,omitempty"`
	NextRetryAt              *time.Time              `json:"next_retry_at,omitempty"`
	DegradationLevel         int                     `json:"degradation_level"`
	DegradedTo               string                  `json:"degraded_to,omitempty"`
	RecoveryTrial            bool                    `json:"recovery_trial"`
	RecoveryStartedAt        *time.Time              `json:"recovery_started_at,omitempty"`
	RecoveryDeadline         *time.Time              `json:"recovery_deadline,omitempty"`
	SampleState              string                  `json:"sample_state,omitempty"`
	ReadOK                   bool                    `json:"read_ok"`
	Availability             string                  `json:"availability_reason,omitempty"`
	Reason                   string                  `json:"reason"`
	Error                    string                  `json:"error"`
	UpdatedAt                time.Time               `json:"updated_at"`

	UsageErrors *adminapi.UsageErrorMetrics `json:"usage_errors,omitempty"`
	quality     *adminapi.QualityWindow
}

type QualitySampleSnapshot struct {
	CacheRatio   float64 `json:"cache_ratio"`
	FirstTokenMs *int64  `json:"first_token_ms,omitempty"`
}

type QualityStatus struct {
	Requests                int                          `json:"requests"`
	FirstTokenSamples       int                          `json:"first_token_samples"`
	InputTokens             int64                        `json:"input_tokens"`
	OutputTokens            int64                        `json:"output_tokens"`
	CacheCreationTokens     int64                        `json:"cache_creation_tokens"`
	CacheReadTokens         int64                        `json:"cache_read_tokens"`
	TotalCost               float64                      `json:"total_cost"`
	ActualCost              float64                      `json:"actual_cost"`
	DurationMs              int64                        `json:"duration_ms"`
	DurationSamples         int                          `json:"duration_samples"`
	CacheRatio              *float64                     `json:"cache_ratio"`
	AverageFirstTokenMs     *float64                     `json:"average_first_token_ms"`
	QualityGrade            string                       `json:"quality_grade,omitempty"`
	ExcellentRequests       int                          `json:"excellent_requests"`
	GoodRequests            int                          `json:"good_requests"`
	FairRequests            int                          `json:"fair_requests"`
	AbnormalRequests        int                          `json:"abnormal_requests"`
	UnknownRequests         int                          `json:"unknown_requests"`
	QualifiedRequests       int                          `json:"qualified_requests"`
	BadWindows              int                          `json:"bad_windows"`
	GoodWindows             int                          `json:"good_windows"`
	InstantWindow           int                          `json:"instant_window"`
	InstantHits             int                          `json:"instant_hits"`
	InstantCacheRatio       *float64                     `json:"instant_cache_ratio,omitempty"`
	InstantTTFTMs           int                          `json:"instant_ttft_ms,omitempty"`
	InstantTrigger          string                       `json:"instant_trigger,omitempty"`
	InstantSamples          []QualitySampleSnapshot      `json:"instant_samples,omitempty"`
	LastEvaluatedAt         *time.Time                   `json:"last_evaluated_at,omitempty"`
	Reason                  string                       `json:"reason"`
	MinInputTokens          int64                        `json:"min_input_tokens"`
	ExcludedSmallRequests   int                          `json:"excluded_small_requests"`
	ExcludedUnknownRequests int                          `json:"excluded_unknown_requests"`
	History                 []QualityWindowHistory       `json:"history"`
	Models                  []adminapi.QualityModelUsage `json:"models"`
	WindowKnown             bool                         `json:"window_known"`
}

type QualityWindowHistory struct {
	WindowStart             time.Time                    `json:"window_start"`
	WindowEnd               time.Time                    `json:"window_end"`
	RecordedAt              time.Time                    `json:"recorded_at"`
	Requests                int                          `json:"requests"`
	MinInputTokens          int64                        `json:"min_input_tokens"`
	ExcludedSmallRequests   int                          `json:"excluded_small_requests"`
	ExcludedUnknownRequests int                          `json:"excluded_unknown_requests"`
	CacheRatio              *float64                     `json:"cache_ratio"`
	AverageFirstTokenMs     *float64                     `json:"average_first_token_ms"`
	FirstTokenSamples       int                          `json:"first_token_samples"`
	InputTokens             int64                        `json:"input_tokens"`
	OutputTokens            int64                        `json:"output_tokens"`
	CacheCreationTokens     int64                        `json:"cache_creation_tokens"`
	CacheReadTokens         int64                        `json:"cache_read_tokens"`
	TotalCost               float64                      `json:"total_cost"`
	ActualCost              float64                      `json:"actual_cost"`
	DurationMs              int64                        `json:"duration_ms"`
	DurationSamples         int                          `json:"duration_samples"`
	QualityGrade            string                       `json:"quality_grade,omitempty"`
	ExcellentRequests       int                          `json:"excellent_requests"`
	GoodRequests            int                          `json:"good_requests"`
	FairRequests            int                          `json:"fair_requests"`
	AbnormalRequests        int                          `json:"abnormal_requests"`
	UnknownRequests         int                          `json:"unknown_requests"`
	QualifiedRequests       int                          `json:"qualified_requests"`
	Result                  string                       `json:"result"`
	Reason                  string                       `json:"reason"`
	Models                  []adminapi.QualityModelUsage `json:"models"`
}

func (row *AccountStatus) clearUsage() {
	row.SchedulingScore = nil
	row.Requests, row.InputTokens, row.CacheCreationTokens, row.CacheReadTokens = 0, 0, 0, 0
	row.OutputTokens, row.TotalTokens, row.TotalCost, row.ActualCost, row.AverageDurationMs = 0, 0, 0, 0, nil
	row.MinInputTokens, row.ExcludedSmallRequests, row.ExcludedUnknownRequests = 0, 0, 0
	row.CacheRatio, row.AverageFirstTokenMs = nil, nil
	row.QualityGrade = ""
	row.QualityGradeCacheRatio = nil
	row.QualityExcellentRequests, row.QualityGoodRequests, row.QualityFairRequests = 0, 0, 0
	row.QualityAbnormalRequests, row.QualityUnknownRequests, row.QualityQualifiedRequests = 0, 0, 0
	row.Complete, row.FirstTokenSamples, row.FirstTokenLimitReached = false, 0, false
	row.SampleKey, row.SampleEndKey, row.FirstTokenSampleKey = "", "", ""
	row.quality, row.QualitySampling = nil, nil
	row.InstantEvictionTrigger = ""
	row.QualityScanLimitReached = false
	row.UsageErrors, row.SampleState = nil, ""
}

type Event struct {
	Time        time.Time         `json:"time"`
	AccountID   int64             `json:"account_id"`
	AccountName string            `json:"account_name,omitempty"`
	Action      string            `json:"action"`
	Message     string            `json:"message"`
	Category    string            `json:"category,omitempty"`
	Details     map[string]string `json:"details,omitempty"`
}

type Status struct {
	Version           string                `json:"version"`
	Hostname          string                `json:"hostname"`
	Mode              string                `json:"mode"`
	StorageReady      bool                  `json:"storage_ready"`
	SamplingActive    bool                  `json:"sampling_active"`
	SamplingSince     *time.Time            `json:"sampling_since,omitempty"`
	Polling           bool                  `json:"polling"`
	LastPoll          *time.Time            `json:"last_poll"`
	NextPoll          *time.Time            `json:"next_poll"`
	OverallState      string                `json:"overall_state"`
	OverallReason     string                `json:"overall_reason"`
	SwitchCount       int                   `json:"switch_count"`
	Metrics           MonitoringMetrics     `json:"metrics"`
	SwitchTimeline    []SwitchDecision      `json:"switch_timeline"`
	FallbackTriggered bool                  `json:"fallback_triggered"`
	FallbackAt        *time.Time            `json:"fallback_at,omitempty"`
	Error             string                `json:"error"`
	Accounts          []AccountStatus       `json:"accounts"`
	Events            []Event               `json:"events"`
	ConfigAudit       []ConfigAuditEntry    `json:"config_audit"`
	Collection        *CollectionStatus     `json:"collection,omitempty"`
	PreviewActions    []PreviewAction       `json:"preview_actions,omitempty"`
	FeishuDelivery    *FeishuDelivery       `json:"feishu_delivery,omitempty"`
	SnapshotError     string                `json:"snapshot_error,omitempty"`
	AccountRequest    *AccountRequestStatus `json:"account_request,omitempty"`
}

type AccountRequestStatus struct {
	AccountID           int64                   `json:"account_id"`
	Token               string                  `json:"token"`
	State               string                  `json:"state"`
	Model               string                  `json:"model,omitempty"`
	Mode                string                  `json:"mode,omitempty"`
	Samples             int                     `json:"samples,omitempty"`
	Completed           int                     `json:"completed,omitempty"`
	Fingerprint         *FingerprintResult      `json:"fingerprint,omitempty"`
	PreviousFingerprint *FingerprintResult      `json:"previous_fingerprint,omitempty"`
	Models              []adminapi.AccountModel `json:"models,omitempty"`
	Text                string                  `json:"text,omitempty"`
	Format              string                  `json:"format,omitempty"`
	Notice              string                  `json:"notice,omitempty"`
	DurationMs          int64                   `json:"duration_ms,omitempty"`
	Usage               *adminapi.RequestUsage  `json:"usage,omitempty"`
	HTML                string                  `json:"html,omitempty"`
	Error               string                  `json:"error,omitempty"`
	StartedAt           time.Time               `json:"started_at"`
	EndedAt             *time.Time              `json:"ended_at,omitempty"`
}

// FingerprintResult contains only the ranking. The challenge and reply never
// enter the status snapshot, monitoring history or persistent configuration.
type FingerprintResult struct {
	Model       string             `json:"model,omitempty"`
	Samples     int                `json:"samples,omitempty"`
	CheckedAt   time.Time          `json:"checked_at,omitempty"`
	Matches     []FingerprintMatch `json:"matches"`
	Confidence  *float64           `json:"confidence,omitempty"`
	BankVersion string             `json:"bank_version"`
}

type FingerprintMatch struct {
	Model string  `json:"model"`
	Score float64 `json:"score"`
}

type CollectionStatus struct {
	DurationMs        int64 `json:"duration_ms"`
	UsagePages        int   `json:"usage_pages"`
	SlowestAccountID  int64 `json:"slowest_account_id,omitempty"`
	SlowestDurationMs int64 `json:"slowest_duration_ms"`
	TimeoutAccounts   int   `json:"timeout_accounts"`
	SkippedAccounts   int   `json:"skipped_accounts"`
}

type MonitoringMetrics struct {
	WindowMinutes     int                      `json:"window_minutes"`
	SwitchCount       int                      `json:"switch_count"`
	RecoveryFailures  int                      `json:"recovery_failures"`
	TemporaryFailures int                      `json:"temporary_failures"`
	FallbackTriggered bool                     `json:"fallback_triggered"`
	FallbackCount     int                      `json:"fallback_count"`
	AbnormalAccounts  int                      `json:"abnormal_accounts"`
	CallableAccounts  int                      `json:"callable_accounts"`
	ManagedAccounts   int                      `json:"managed_accounts"`
	AbnormalRatio     float64                  `json:"abnormal_ratio"`
	Trend             string                   `json:"trend"`
	History           []MonitoringMetricsPoint `json:"history"`
}

type MonitoringMetricsPoint struct {
	Time              time.Time `json:"time"`
	SwitchCount       int       `json:"switch_count"`
	RecoveryFailures  int       `json:"recovery_failures"`
	TemporaryFailures int       `json:"temporary_failures"`
	AbnormalAccounts  int       `json:"abnormal_accounts"`
	CallableAccounts  int       `json:"callable_accounts"`
	ManagedAccounts   int       `json:"managed_accounts"`
	CallableRatio     float64   `json:"callable_ratio"`
	AbnormalRatio     float64   `json:"abnormal_ratio"`
}

type SwitchDecision struct {
	Time              time.Time `json:"time"`
	Platform          string    `json:"platform"`
	PreviousAccountID int64     `json:"previous_account_id,omitempty"`
	PreviousName      string    `json:"previous_name,omitempty"`
	SelectedAccountID int64     `json:"selected_account_id"`
	SelectedName      string    `json:"selected_name"`
	Reason            string    `json:"reason"`
	DurationMs        int64     `json:"duration_ms"`
}

type ActionRecord struct {
	LastQualifiedRequests int                           `json:"last_qualified_requests,omitempty"`
	Preferred             bool                          `json:"preferred,omitempty"`
	LeadRounds            int                           `json:"lead_rounds,omitempty"`
	AccountID             int64                         `json:"account_id"`
	AdminURL              string                        `json:"admin_url"`
	Executor              string                        `json:"executor"`
	Action                string                        `json:"action"`
	Phase                 string                        `json:"phase"`
	OriginalPriority      int                           `json:"original_priority"`
	TargetPriority        int                           `json:"target_priority"`
	OriginalSchedulable   bool                          `json:"original_schedulable"`
	OriginalStatus        string                        `json:"original_status"`
	AppliedAt             time.Time                     `json:"applied_at"`
	Policy                config.Rule                   `json:"policy"`
	WindowMinutes         int                           `json:"window_minutes,omitempty"`
	TargetSchedulable     bool                          `json:"target_schedulable"`
	Platform              string                        `json:"platform,omitempty"`
	Group                 string                        `json:"group,omitempty"`
	PendingField          string                        `json:"pending_field,omitempty"`
	PendingPriority       int                           `json:"pending_priority,omitempty"`
	PendingSchedulable    bool                          `json:"pending_schedulable,omitempty"`
	HoldUntil             *time.Time                    `json:"hold_until,omitempty"`
	LastBadSample         string                        `json:"last_bad_sample,omitempty"`
	LastQualityWindow     string                        `json:"last_quality_window,omitempty"`
	QualityTracks         map[string]legacyQualityTrack `json:"quality_tracks,omitempty"`
	QualityScope          string                        `json:"quality_scope,omitempty"`
	QualityLegacyAnchor   string                        `json:"quality_legacy_anchor,omitempty"`
	QualityHistoryRetry   *qualityHistoryRetry          `json:"quality_history_retry,omitempty"`
	QualityEvaluatedAt    *time.Time                    `json:"quality_evaluated_at,omitempty"`
	QualityReason         string                        `json:"quality_reason,omitempty"`
	FailureKind           string                        `json:"failure_kind,omitempty"`
	FailureCount          int                           `json:"failure_count,omitempty"`
	RecoveryFailures      int                           `json:"recovery_failures,omitempty"`
	LastFailureAt         *time.Time                    `json:"last_failure_at,omitempty"`
	AccountFault          bool                          `json:"account_fault,omitempty"`
	LastTemporaryState    string                        `json:"last_temporary_state,omitempty"`
	RecoveryStartedAt     *time.Time                    `json:"recovery_started_at,omitempty"`
	RecoveryDeadline      *time.Time                    `json:"recovery_deadline,omitempty"`
	BadWindows            int                           `json:"bad_windows,omitempty"`
	GoodWindows           int                           `json:"good_windows,omitempty"`
	DegradationLevel      int                           `json:"degradation_level,omitempty"`
	RecoveryTrial         bool                          `json:"recovery_trial,omitempty"`
	FallbackPending       bool                          `json:"fallback_pending,omitempty"`
	TemporaryFailures     int                           `json:"temporary_failures,omitempty"`
	RecoveryAttempts      int                           `json:"recovery_attempts,omitempty"`
	LastRecoveryAttempt   time.Time                     `json:"last_recovery_attempt,omitzero"`
	NextRetryAt           *time.Time                    `json:"next_retry_at,omitempty"`
	StatusSince           time.Time                     `json:"status_since,omitzero"`
	SampleSince           *time.Time                    `json:"sample_since,omitempty"`
	Reason                string                        `json:"reason,omitempty"`
	LastState             string                        `json:"last_state,omitempty"`
	RecoveryFailureKind   string                        `json:"recovery_failure_kind,omitempty"`
	RecoveryFailureAt     *time.Time                    `json:"recovery_failure_at,omitempty"`
}

type Ledger struct {
	Records           map[string]*ActionRecord `json:"records"`
	Events            []Event                  `json:"events"`
	SamplingSince     time.Time                `json:"sampling_since,omitempty"`
	FallbackTriggered bool                     `json:"fallback_triggered,omitempty"`
	FallbackAt        *time.Time               `json:"fallback_at,omitempty"`
	FallbackReason    string                   `json:"fallback_reason,omitempty"`
	FallbackAttempts  map[string]int           `json:"fallback_attempts,omitempty"`
	FallbackAttempted map[string][]int64       `json:"fallback_attempted,omitempty"`
	ConfigAudit       []ConfigAuditEntry       `json:"config_audit,omitempty"`
}

type ConfigAuditEntry struct {
	Time     time.Time         `json:"time"`
	Changes  []ConfigAuditDiff `json:"changes"`
	Executor string            `json:"executor,omitempty"`
}

type ConfigAuditDiff struct {
	Scope  string `json:"scope"`
	Field  string `json:"field"`
	Before string `json:"before"`
	After  string `json:"after"`
}

type Engine struct {
	mu                          sync.RWMutex
	cycleMu                     sync.Mutex
	nextIdentityID, nextUsageID int64 // Session-local read cursors, guarded by cycleMu.
	cfg                         config.Config
	seq                         uint64
	store                       Store
	cycleCancel                 context.CancelFunc
	wake                        chan struct{}
	status                      Status
	pendingCount                int
	newAPI                      func(config.Config) API
	clock                       func() time.Time
	clearEvents                 bool
	switches                    switchTracker   // Accessed only while cycleMu is held.
	preview                     *previewSession // Accessed only while cycleMu is held.
	feishu                      feishuNotifier
	pendingConfigAudit          []ConfigAuditEntry
}

func New(version, hostname string) *Engine {
	return &Engine{
		cfg: config.Defaults(), wake: make(chan struct{}, 1),
		status: Status{Version: version, Hostname: hostname, Mode: "unconfigured",
			Accounts: []AccountStatus{}, Events: []Event{}, SwitchTimeline: []SwitchDecision{}, ConfigAudit: []ConfigAuditEntry{}},
		clock: time.Now,
		newAPI: func(c config.Config) API {
			return adminapi.New(c.AdminURL, c.AdminAPIKey, time.Duration(c.TimeoutSeconds)*time.Second)
		},
	}
}

// MatchesConfig allows one-shot operations only against the active settings.
func (e *Engine) MatchesConfig(c config.Config) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return bytes.Equal(c.JSON(), e.cfg.JSON())
}

func (e *Engine) MatchesConnection(c config.Config) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return sameConnection(e.cfg, c)
}

func sameConnection(a, b config.Config) bool {
	return a.AdminURL == b.AdminURL && a.AdminAPIKey == b.AdminAPIKey && a.ExecutorHostname == b.ExecutorHostname
}

func (e *Engine) Apply(c config.Config) error {
	if c.PreviewMode && c.AutomationEnabled {
		return errors.New("请先停止自动管理")
	}
	e.mu.Lock()
	if bytes.Equal(c.JSON(), e.cfg.JSON()) {
		e.mu.Unlock()
		return nil
	}
	if e.cycleCancel != nil {
		e.cycleCancel()
	}
	e.mu.Unlock()
	// Stop the current cycle before consulting durable ownership. This also
	// handles first startup and writes whose result was not yet published.
	e.cycleMu.Lock()
	defer e.cycleMu.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	wasAutomationEnabled := e.cfg.AutomationEnabled
	if c.PreviewMode && !e.cfg.PreviewMode {
		if wasAutomationEnabled {
			return errors.New("请先停止自动管理并等待宿主设置恢复")
		}
		if c.ExecutorHostname == e.status.Hostname {
			if _, err := previewLedger(context.Background(), e.store, c); err != nil {
				return err
			}
		}
	}
	if c.AdminURL != e.cfg.AdminURL || c.ExecutorHostname != e.cfg.ExecutorHostname {
		if e.store != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			raw, err := e.store.Get(ctx, "actions")
			var ledger Ledger
			if err != nil || (len(raw) != 0 && json.Unmarshal(raw, &ledger) != nil) {
				return errors.New("无法核对持久化管理记录，暂不能更改连接或执行节点")
			}
			for _, record := range ledger.Records {
				if record == nil || record.AdminURL != c.AdminURL || record.Executor != c.ExecutorHostname {
					return errors.New("存在未恢复动作：请先保留原连接与执行节点，关闭自动管理并等待恢复")
				}
			}
		} else if e.pendingCount > 0 {
			return errors.New("管理存储不可用且存在未恢复动作，暂不能更改连接或执行节点")
		}
	}
	if !wasAutomationEnabled && c.AutomationEnabled && c.ExecutorHostname == e.status.Hostname {
		if e.store == nil {
			return errors.New("宿主 KV 未就绪，无法重置监控采样")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		ledger := &Ledger{Records: map[string]*ActionRecord{}, Events: []Event{}}
		raw, err := e.store.Get(ctx, "actions")
		if err != nil || (len(raw) != 0 && json.Unmarshal(raw, ledger) != nil) || !validLedger(ledger, c.AdminURL, c.ExecutorHostname) {
			return errors.New("无法核对持久化管理记录，暂不能启用自动管理")
		}
		if ledger.Records == nil {
			ledger.Records = map[string]*ActionRecord{}
		}
		if ledger.FallbackAttempts == nil {
			ledger.FallbackAttempts = map[string]int{}
		}
		if ledger.FallbackAttempted == nil {
			ledger.FallbackAttempted = map[string][]int64{}
		}
		// An explicit off/on starts a new monitoring session. Keep unresolved
		// owned settings recoverable, but release last session's manual accounts
		// so their current host values become the next session's baseline.
		// A process restart loads the durable session; only an explicit off/on
		// in this process starts a new one.
		resumeSession := e.cfg.AdminURL == "" && !ledger.SamplingSince.IsZero()
		if !resumeSession {
			for key, record := range ledger.Records {
				if record.Phase == "manual_change" {
					if e.cfg.AdminURL == c.AdminURL && e.cfg.ExecutorHostname == c.ExecutorHostname {
						delete(ledger.Records, key)
					}
					continue
				}
				record.HoldUntil, record.SampleSince = nil, nil
				record.LastBadSample, record.Reason, record.LastState = "", "", ""
				resetHealth(record)
			}
			ledger.SamplingSince = e.clock().UTC()
			ledger.FallbackTriggered, ledger.FallbackAt, ledger.FallbackReason = false, nil, ""
			ledger.FallbackAttempts, ledger.FallbackAttempted = map[string]int{}, map[string][]int64{}
		}
		if err := save(ctx, e.store, ledger); err != nil {
			return fmt.Errorf("无法重置监控采样：%w", err)
		}
		e.status.SamplingSince = &ledger.SamplingSince
	}
	// Do not repopulate the request picker with names from the old host
	// while the new connection's first account lookup is still in progress.
	if !sameConnection(e.cfg, c) {
		e.status.Accounts = nil
	}
	if wasAutomationEnabled != c.AutomationEnabled || e.cfg.PreviewMode != c.PreviewMode {
		e.status.SamplingActive = false
		e.status.Polling, e.status.NextPoll = false, nil
		e.status.PreviewActions = nil
		for i := range e.status.Accounts {
			row := &e.status.Accounts[i]
			row.clearUsage()
			clearHealthDetails(row)
			row.State, row.Reason, row.RecoveryAt, row.Availability, row.Error = "observing", "", nil, "", ""
		}
	}
	if !sameConnection(e.cfg, c) ||
		e.cfg.AutomationEnabled != c.AutomationEnabled || e.cfg.PreviewMode != c.PreviewMode ||
		!slices.Equal(e.cfg.AccountIDs, c.AccountIDs) {
		e.nextIdentityID, e.nextUsageID = 0, 0
	}
	// Do not report a process restart as a bulk import, or carry pending
	// entries over to another management server.
	if e.cfg.AdminURL != c.AdminURL || e.cfg.ExecutorHostname != c.ExecutorHostname {
		e.pendingConfigAudit = nil
	} else if entry := configAuditChanges(e.cfg, c, e.status.Hostname, e.clock().UTC()); entry != nil {
		e.pendingConfigAudit = append(e.pendingConfigAudit, *entry)
		if len(e.pendingConfigAudit) > 50 {
			e.pendingConfigAudit = e.pendingConfigAudit[len(e.pendingConfigAudit)-50:]
		}
	}
	if !c.PreviewMode {
		e.preview = nil
	} else if !e.cfg.PreviewMode || c.AdminURL != e.cfg.AdminURL || c.ExecutorHostname != e.cfg.ExecutorHostname {
		e.preview = &previewSession{since: e.clock().UTC(), store: make(previewStore),
			actual: map[int64]adminapi.Account{}, projected: map[int64]adminapi.Account{}}
	}
	e.feishu.configure(notificationSettings(c))
	e.cfg, e.seq = c, e.seq+1
	select {
	case e.wake <- struct{}{}:
	default:
	}
	return nil
}

// RequestPoll queues a regular cycle without changing configuration, sampling
// boundaries or counters. Health remains a strictly read-only snapshot.
func (e *Engine) RequestPoll() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.cfg.AutomationEnabled && !e.cfg.PreviewMode {
		return errors.New("请先启用监控功能")
	}
	if e.cfg.ExecutorHostname != e.status.Hostname {
		return errors.New("当前节点不是执行节点，不能手动采集")
	}
	if e.status.Polling {
		return nil
	}
	e.status.Polling, e.status.NextPoll = true, nil
	select {
	case e.wake <- struct{}{}:
	default:
	}
	return nil
}

func (e *Engine) SetStore(store Store) {
	e.mu.Lock()
	e.store = store
	e.mu.Unlock()
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

func (e *Engine) ClearEvents() {
	e.mu.Lock()
	e.clearEvents = true
	e.mu.Unlock()
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

func (e *Engine) Snapshot() Status {
	e.mu.RLock()
	defer e.mu.RUnlock()
	s := e.status
	s.Accounts = append([]AccountStatus{}, e.status.Accounts...)
	s.Events = append([]Event{}, e.status.Events...)
	s.SwitchTimeline = append([]SwitchDecision{}, e.status.SwitchTimeline...)
	s.ConfigAudit = append([]ConfigAuditEntry{}, e.status.ConfigAudit...)
	s.FeishuDelivery = e.feishu.status()
	return s
}

func (e *Engine) Run(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-e.wake:
		case <-timer.C:
		}
		e.Cycle(ctx, time.Now().UTC())
		e.mu.RLock()
		interval := time.Duration(e.cfg.PollSeconds) * time.Second
		e.mu.RUnlock()
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(interval)
	}
}

func (e *Engine) Cycle(parent context.Context, now time.Time) {
	e.cycleMu.Lock()
	defer e.cycleMu.Unlock()
	started := time.Now()
	collection := CollectionStatus{}
	e.switches.startCycle(e.clock().UTC())
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	e.mu.Lock()
	c, seq, store := e.cfg, e.seq, e.store
	previewMode := c.PreviewMode
	executor := c.ExecutorHostname != "" && c.ExecutorHostname == e.status.Hostname
	var simulation *previewAPI
	e.cycleCancel = cancel
	previous := e.status
	s := Status{Version: e.status.Version, Hostname: e.status.Hostname, Mode: "monitoring", OverallState: "unknown",
		StorageReady: store != nil, LastPoll: &now, Polling: true, Accounts: []AccountStatus{}, Events: []Event{},
		SwitchTimeline: []SwitchDecision{}, ConfigAudit: []ConfigAuditEntry{}}
	e.status.Polling, e.status.NextPoll = true, nil
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		if seq == e.seq {
			e.status.Polling = false
		}
	}()
	finish := func(ledger *Ledger) {
		e.mu.Lock()
		defer e.mu.Unlock()
		if seq != e.seq {
			return
		}
		if ledger != nil {
			s.Events = append([]Event{}, ledger.Events...)
			s.ConfigAudit = append([]ConfigAuditEntry{}, ledger.ConfigAudit...)
			if !previewMode {
				e.pendingCount = len(ledger.Records)
			}
		}
		if s.SamplingActive {
			collection.DurationMs = time.Since(started).Milliseconds()
			s.Collection = &collection
		}
		next := e.clock().UTC().Add(time.Duration(c.PollSeconds) * time.Second)
		s.Polling, s.NextPoll = false, &next
		e.status = s
	}
	if c.AdminURL == "" {
		s.Mode = "unconfigured"
		s.OverallState, s.OverallReason = "idle", "未配置管理连接"
		if store != nil {
			if raw, err := store.Get(ctx, "actions"); err == nil {
				var ledger Ledger
				if len(raw) == 0 || json.Unmarshal(raw, &ledger) == nil {
					s.ConfigAudit = append([]ConfigAuditEntry{}, ledger.ConfigAudit...)
				}
			}
		}
		finish(nil)
		return
	}
	hostStore := store
	source := e.newAPI(c)
	defer source.Close()
	api := source
	ledger := &Ledger{Records: map[string]*ActionRecord{}, Events: []Event{}}
	var realLedger *Ledger
	if previewMode && executor {
		var err error
		realLedger, err = previewLedger(ctx, store, c)
		if err != nil {
			s.Mode, s.OverallState, s.Error = "error", "error", err.Error()
			finish(nil)
			return
		}
		simulation = &previewAPI{API: api, session: e.preview, accounts: map[int64]adminapi.Account{}, original: map[int64]adminapi.Account{}}
		api, store, c.AutomationEnabled = simulation, e.preview.store, true
		ledger.SamplingSince = e.preview.since
	}
	ledgerOK := store != nil
	if store != nil {
		raw, err := store.Get(ctx, "actions")
		if err != nil || (len(raw) != 0 && json.Unmarshal(raw, ledger) != nil) ||
			!validLedger(ledger, c.AdminURL, c.ExecutorHostname) {
			s.Error, ledgerOK = "管理记录存储不可用：自动动作已停止", false
			ledger = &Ledger{Records: map[string]*ActionRecord{}, Events: []Event{}}
		}
		if ledger.Records == nil {
			ledger.Records = map[string]*ActionRecord{}
		}
		if ledger.FallbackAttempts == nil {
			ledger.FallbackAttempts = map[string]int{}
		}
		if ledger.FallbackAttempted == nil {
			ledger.FallbackAttempted = map[string][]int64{}
		}
	}
	if simulation != nil {
		maps.Copy(ledger.Records, realLedger.Records)
		s.Events, s.ConfigAudit = realLedger.Events, realLedger.ConfigAudit
	}
	if ledgerOK && !previewMode && executor && len(e.pendingConfigAudit) != 0 {
		for i := range e.pendingConfigAudit {
			entry := &e.pendingConfigAudit[i]
			appendConfigAudit(ledger, entry, entry.Time)
		}
		if err := save(ctx, store, ledger); err != nil {
			s.Error = joinError(s.Error, err.Error())
			ledgerOK = false
		} else {
			e.pendingConfigAudit = nil
			s.ConfigAudit = append([]ConfigAuditEntry{}, ledger.ConfigAudit...)
		}
	}
	if ledgerOK && executor && c.AutomationEnabled && ledger.SamplingSince.IsZero() {
		ledger.SamplingSince = now.UTC()
		if err := save(ctx, store, ledger); err != nil {
			s.Error, ledgerOK = joinError(s.Error, "无法初始化监控采样起点："+err.Error()), false
		}
	}
	if c.AutomationEnabled && !ledger.SamplingSince.IsZero() {
		s.SamplingSince = &ledger.SamplingSince
	}
	e.mu.Lock()
	if e.clearEvents && ledgerOK && !previewMode {
		ledger.Events = []Event{}
		if err := save(ctx, store, ledger); err != nil {
			s.Error = joinError(s.Error, err.Error())
		} else {
			e.clearEvents = false
		}
	}
	e.mu.Unlock()
	if c.AutomationEnabled || previewMode {
		switch {
		case !executor:
			s.Mode = "standby"
			s.OverallState, s.OverallReason = "standby", "当前节点不是执行节点"
		case !ledgerOK:
			s.Mode, s.Error = "error", "宿主 KV 未就绪，自动管理已暂停"
			s.OverallState, s.OverallReason = "error", "管理记录存储不可用"
		default:
			s.Mode = "automatic"
			if previewMode {
				s.Mode = "preview"
			}
			s.SamplingActive = true
		}
	} else {
		s.OverallState, s.OverallReason = "idle", "监控未启动"
	}
	cycleBudget := time.Duration(c.CycleCollectionSeconds) * time.Second
	readCtx, stopReading := context.WithTimeout(ctx, cycleBudget)
	defer stopReading()
	selected := map[int64]bool{}
	ids := append([]int64{}, c.AccountIDs...)
	for _, id := range ids {
		selected[id] = true
	}
	for _, record := range ledger.Records {
		if !selected[record.AccountID] {
			ids = append(ids, record.AccountID)
		}
	}
	settings := make(map[int64]config.AccountSetting, len(c.AccountSettings))
	for _, setting := range c.AccountSettings {
		settings[setting.AccountID] = setting
	}
	accountBudget := time.Duration(c.AccountCollectionSeconds) * time.Second
	var rateBudget time.Duration
	if c.UpstreamRatesEnabled {
		rateBudget = min(time.Duration(c.TimeoutSeconds)*time.Second, cycleBudget/2)
	}
	identityOrder := readOrder(ids, e.nextIdentityID)
	identityCtx := readCtx
	if s.SamplingActive && previous.Collection != nil && previous.Collection.SkippedAccounts > 0 &&
		(e.nextIdentityID != 0 || e.nextUsageID != 0) {
		// On a catch-up round, leave time to sample the accounts that do
		// respond even if other identity lookups are still blocked.
		var stopIdentity context.CancelFunc
		identityCtx, stopIdentity = context.WithTimeout(readCtx, cycleBudget*3/4)
		defer stopIdentity()
	}
	reads, rates, rateErr := readAccounts(identityCtx, source, ids, identityOrder, accountBudget, rateBudget)
	if ctx.Err() != nil {
		return
	}
	e.nextIdentityID = nextReadID(ids, identityOrder, func(i int) bool { return reads[i].skipped })
	items := make([]*managedAccount, 0, len(ids))
	unknownPlatforms := map[string]bool{}
	identityComplete := true
	for i, id := range ids {
		read := reads[i]
		a, err := read.account, read.err
		if simulation != nil && err == nil {
			a = simulation.project(a)
		}
		setting := accountSetting(settings, id)
		item := &managedAccount{setting: setting, selected: selected[id], snapshot: rates[id], collectionElapsed: read.elapsed, row: AccountStatus{ID: id, Group: setting.Group, Fallback: setting.Fallback, RateMode: setting.RateMode, FixedRate: setting.FixedRate, DesiredSchedulable: setting.DesiredSchedulable,
			State: "unknown", UpdatedAt: now}}
		item.row.MaintenanceUntil = setting.MaintenanceUntil
		row := &item.row
		items = append(items, item)
		if err != nil {
			if selected[id] {
				identityComplete = false
			}
			row.Error = err.Error()
			if s.SamplingActive && selected[id] {
				row.SampleState = "failed"
				if read.skipped {
					row.SampleState, row.Error = "skipped", "整轮采集时间已用完"
					collection.SkippedAccounts++
				} else if errors.Is(err, context.DeadlineExceeded) {
					row.SampleState, row.Error = "timeout", "账号信息读取超时"
					collection.TimeoutAccounts++
				}
			}
			if selected[id] && groupRank(setting.Group) < len(callGroups) {
				platform := setting.Platform
				if record := ledger.Records[strconv.FormatInt(id, 10)]; record != nil {
					platform = record.Platform
				}
				if platform == "" {
					platform = "*"
				}
				unknownPlatforms[platform] = true
			}
			continue
		}
		item.account, item.readOK = a, true
		row.ReadOK = true
		row.Name, row.Status, row.Schedulable, row.Priority = a.Name, a.Status, a.Schedulable, a.Priority
		row.Platform, row.Type, row.BaseURL = a.Platform, a.Type, a.BaseURL()
		availabilityAccount := a
		// Schedulable is an owned setting, not a host health condition. Capture
		// its initial value for restoration; later changes are reconciled against
		// the durable target in schedule, after monitoring has taken ownership.
		availabilityAccount.Schedulable = true
		row.Availability = availabilityAccount.AvailabilityReason(e.clock().UTC())
		if a.Type != "apikey" {
			row.State, row.Reason = "unsupported", "仅支持 API Key 账号，不采集用量或修改此账号"
			continue
		}
		row.AccountRate, row.State = a.RateMultiplier, "observing"
		if row.Availability != "" {
			row.State, row.Reason = "unavailable", row.Availability
		}
		if rateErr != nil && setting.RateMode != "fixed" {
			row.Error = rateErr.Error()
			if errors.Is(rateErr, context.DeadlineExceeded) && groupRank(setting.Group) < len(callGroups) {
				unknownPlatforms[a.Platform] = true
			}
		}
		rateNow := e.clock().UTC()
		row.UpstreamRate = item.snapshot.CurrentRate(rateNow)
		applyRateChoice(row, setting, item.snapshot, c.UpstreamRatesEnabled, rateNow)
	}
	// Publish account identity and settings before reading usage. Usage scans can
	// span multiple pages; they must not delay a newly added account showing up.
	preview := s
	preview.Accounts = []AccountStatus{}
	for _, item := range items {
		preview.Accounts = append(preview.Accounts, item.row)
	}
	e.mu.Lock()
	if seq == e.seq {
		preview.Events = append([]Event{}, e.status.Events...)
		// Once a cycle has collected samples, keep the last complete status
		// visible while the next usage request is in flight.
		if !preview.SamplingActive || !e.status.SamplingActive {
			e.status = preview
		}
	}
	e.mu.Unlock()
	// Clear always-on temporary host state before potentially long usage scans.
	if executor && ledgerOK && c.AutomationEnabled && ctx.Err() == nil {
		always := []*managedAccount{}
		for _, item := range items {
			if item.setting.Group == "always_on" {
				always = append(always, item)
			}
		}
		if len(always) > 0 {
			if err := e.schedule(ctx, api, store, ledger, c, always, unknownPlatforms, now); err != nil {
				s.Error = joinError(s.Error, err.Error())
				ledgerOK = false
			}
			for _, item := range always {
				item.eligible, item.candidate, item.schedulable, item.restoring, item.managed = false, false, false, false, false
			}
		}
	}
	if s.SamplingActive {
		// Only reads run concurrently. Reconcile results in configured order before any writes.
		usageOrder := readOrder(ids, e.nextUsageID)
		parallelReads(len(items), func(job int) {
			attempt := &usageOrder[job]
			item := items[attempt.index]
			if item.readOK && item.selected && item.account.Type == "apikey" {
				attempt.cutShort = collectUsage(readCtx, api, store, ledger, ledgerOK, c, item, now, accountBudget)
			}
		})
		if ctx.Err() != nil {
			return
		}
		e.nextUsageID = nextReadID(ids, usageOrder, func(i int) bool {
			return items[i].readOK && items[i].row.SampleState == "skipped"
		})
		for _, item := range items {
			if !item.selected {
				continue
			}
			collection.UsagePages += item.usagePages
			if elapsed := item.collectionElapsed.Milliseconds(); item.row.SampleState != "skipped" &&
				(collection.SlowestAccountID == 0 || elapsed > collection.SlowestDurationMs) {
				collection.SlowestAccountID, collection.SlowestDurationMs = item.row.ID, elapsed
			}
			if !item.readOK {
				continue // Identity failures were counted before the usage scan.
			}
			switch item.row.SampleState {
			case "timeout":
				collection.TimeoutAccounts++
			case "skipped":
				collection.SkippedAccounts++
			default:
				continue
			}
			if groupRank(item.setting.Group) < len(callGroups) {
				unknownPlatforms[item.account.Platform] = true
			}
		}
	}
	if executor && ledgerOK && ctx.Err() == nil {
		if err := e.schedule(ctx, api, store, ledger, c, items, unknownPlatforms, now); err != nil {
			s.Error = joinError(s.Error, err.Error())
			ledgerOK = false // Never advance diagnostic cursors past undurable decisions.
		}
	}
	if c.AutomationEnabled && executor && ledgerOK && !previewMode {
		timeline, switchCount := e.switches.observe(ledger.SamplingSince, items, unknownPlatforms, c.WindowMinutes, now)
		s.SwitchCount, s.SwitchTimeline = switchCount, timeline
		s.OverallState, s.OverallReason = monitoringSummary(ledger, c, items, s.SwitchCount, now)
		s.FallbackTriggered, s.FallbackAt = ledger.FallbackTriggered, ledger.FallbackAt
		s.Metrics = monitoringMetrics(ledger, c, items, s.SwitchCount, now)
	} else if c.AutomationEnabled && executor {
		if !ledgerOK {
			s.Mode, s.SamplingActive = "error", false
			s.OverallState, s.OverallReason = "error", "调度状态未能持久化，当前轮自动管理已暂停"
		}
	}
	previousRows := map[int64]AccountStatus{}
	if previous.SamplingSince != nil && previous.SamplingSince.Equal(ledger.SamplingSince) {
		for _, row := range previous.Accounts {
			previousRows[row.ID] = row
		}
	}
	for _, item := range items {
		if s.SamplingActive && executor && ledgerOK && item.readOK && item.selected && item.account.Type == "apikey" {
			if item.row.SampleState == "" {
				item.row.SampleState = "no_samples"
			}
			rule := config.NormalizeRule(c.GroupRule(item.account.Platform, item.setting.Group))
			writeQualityHistory(ctx, store, item, rule, now)
			fillQualityStatus(&item.row, ledger.Records[strconv.FormatInt(item.row.ID, 10)], item.history, rule)
			var summary qualityGradeSummary
			var cache *float64
			if n := len(item.qualityWindows); n > 0 {
				window := item.qualityWindows[n-1]
				summary, cache = qualityGrade(rule.QualityGrades, window), window.CacheRatio
			} else if item.history != nil && len(item.history.History) > 0 {
				entry := item.history.History[0]
				summary = qualityGradeSummary{Key: entry.QualityGrade, Reason: entry.Reason, Excellent: entry.ExcellentRequests,
					Good: entry.GoodRequests, Fair: entry.FairRequests, Abnormal: entry.AbnormalRequests,
					Unknown: entry.UnknownRequests, Qualified: entry.QualifiedRequests}
				if summary.Key == "" {
					summary.Key = entry.Result
				}
				cache = entry.CacheRatio
			}
			item.row.QualityGrade, item.row.QualityGradeCacheRatio = summary.Key, cache
			item.row.QualityExcellentRequests, item.row.QualityGoodRequests, item.row.QualityFairRequests = summary.Excellent, summary.Good, summary.Fair
			item.row.QualityAbnormalRequests, item.row.QualityUnknownRequests, item.row.QualityQualifiedRequests = summary.Abnormal, summary.Unknown, summary.Qualified
		}
		if s.SamplingActive && item.selected && item.row.QualitySampling == nil &&
			(item.row.SampleState == "skipped" || item.row.SampleState == "failed" || item.row.SampleState == "timeout") {
			old := previousRows[item.row.ID]
			if old.Group == item.setting.Group && old.QualitySampling != nil {
				// Preserve verified windows without starting more KV reads after the budget expires.
				item.row.QualitySampling = &QualityStatus{History: old.QualitySampling.History}
			}
			record := ledger.Records[strconv.FormatInt(item.row.ID, 10)]
			if record != nil && record.Group == item.setting.Group {
				fillRecordDetails(&item.row, record)
			}
		}
		if item.setting.Fallback {
			platform := item.row.Platform
			if platform == "" {
				platform = item.setting.Platform
			}
			item.row.FallbackLimit = c.FallbackLimit(platform)
			item.row.FallbackAttempt = ledger.FallbackAttempts[platform]
			item.row.FallbackState = "待命"
			if item.row.FallbackLimit == 0 {
				item.row.FallbackState = "已停用"
			}
			if item.record != nil && item.record.FallbackPending {
				item.row.FallbackState = "待确认"
			} else if fallbackAttempted(ledger, platform, item.row.ID) {
				item.row.FallbackState = "已尝试"
				if item.record != nil && item.record.RecoveryStartedAt != nil {
					item.row.FallbackState = "恢复中"
				} else if item.record != nil && item.record.HoldUntil != nil && now.Before(*item.record.HoldUntil) {
					item.row.FallbackState = "退避"
				} else if item.row.FallbackAttempt >= item.row.FallbackLimit {
					item.row.FallbackState = "已停止"
				}
			}
		}
		item.row.callable = item.readOK && item.account.Type == "apikey" && item.setting.Group != "temporary" &&
			item.setting.MaintenanceUntil <= now.Unix() && item.account.Active(now) && item.row.Schedulable
		s.Accounts = append(s.Accounts, item.row)
	}
	if simulation != nil {
		maps.Copy(e.preview.actual, simulation.original)
		maps.Copy(e.preview.projected, simulation.accounts)
		s.PreviewActions = simulation.actions
		for _, item := range items {
			for i := range s.PreviewActions {
				if s.PreviewActions[i].AccountID == item.row.ID {
					s.PreviewActions[i].Reason = item.row.Reason
				}
			}
			if item.row.RecoveryStartedAt != nil && item.row.RecoveryStartedAt.Equal(now) {
				s.PreviewActions = append(s.PreviewActions, PreviewAction{AccountID: item.row.ID,
					Name: item.row.Name, Platform: item.row.Platform, Action: "recovery", Reason: item.row.Reason})
			}
		}
		for i := range s.Accounts {
			row := &s.Accounts[i]
			if a, ok := simulation.original[row.ID]; ok {
				row.Priority, row.Schedulable, row.Status = a.Priority, a.Schedulable, a.Status
				a.Schedulable = true
				row.Availability = a.AvailabilityReason(now)
			}
		}
		if ledgerOK {
			s.OverallState, s.OverallReason = "preview", "当前为调度预演"
		}
	}
	if executor && ctx.Err() == nil {
		if ledgerOK {
			capture := !previewMode && s.SamplingActive && identityComplete && len(unknownPlatforms) == 0
			s.Metrics.History, s.SnapshotError = loadMonitoringHistory(ctx, hostStore, c, s.Metrics, capture, now)
		}
		if !previewMode && ctx.Err() == nil {
			e.feishu.observe(parent, c, s, ledger, ledgerOK, e.clock().UTC(), hostStore)
		}
	}
	if len(c.AccountIDs) == 0 && len(ledger.Records) == 0 {
		s.Error = joinError(s.Error, "请在配置中填写需要监控的账号 ID")
	}
	if simulation != nil {
		finish(realLedger)
	} else {
		finish(ledger)
	}
}

func validLedger(ledger *Ledger, adminURL, executor string) bool {
	if ledger == nil {
		return false
	}
	for key, record := range ledger.Records {
		if record == nil || key != strconv.FormatInt(record.AccountID, 10) || record.AccountID <= 0 ||
			record.AdminURL != adminURL || record.Executor != executor ||
			(record.Action != "pause" && record.Action != "deprioritize" && record.Action != "schedule") ||
			(record.Phase != "pending_apply" && record.Phase != "active" &&
				record.Phase != "pending_restore" && record.Phase != "manual_change") ||
			record.TargetPriority < 0 || record.OriginalPriority < 0 ||
			(record.PendingField != "" && record.PendingField != "priority" && record.PendingField != "schedulable") {
			return false
		}
	}
	return true
}

func joinError(a, b string) string {
	if a == "" {
		return b
	}
	return a + "；" + b
}

func accountSetting(settings map[int64]config.AccountSetting, id int64) config.AccountSetting {
	setting := settings[id]
	setting.AccountID = id
	if setting.Group == "" {
		setting.Group = "temporary"
	}
	if setting.RateMode == "" || setting.RateMode == "account" {
		setting.RateMode = "upstream"
	}
	return setting
}

func applyRateChoice(row *AccountStatus, setting config.AccountSetting, snapshot *adminapi.RateSnapshot, upstreamRatesEnabled bool, now time.Time) {
	if setting.Group == "" {
		setting.Group = "temporary"
	}
	if setting.RateMode == "" {
		setting.RateMode = "upstream"
	}
	row.Group, row.RateMode, row.FixedRate = setting.Group, setting.RateMode, setting.FixedRate
	switch setting.RateMode {
	case "fixed":
		row.EffectiveRate = setting.FixedRate
	default:
		if !upstreamRatesEnabled {
			row.RateMode, row.EffectiveRate = "waiting", nil
			return
		}
		row.EffectiveRate = snapshot.CurrentRate(now)
		if row.EffectiveRate == nil {
			row.RateMode = "default"
			fallback := 1.0
			row.EffectiveRate = &fallback
		}
	}
}

func configAuditChanges(previous, current config.Config, executor string, now time.Time) *ConfigAuditEntry {
	var changes []ConfigAuditDiff
	add := func(scope, field, before, after string) {
		if before != after {
			changes = append(changes, ConfigAuditDiff{Scope: scope, Field: field, Before: before, After: after})
		}
	}
	add("系统", "采集间隔", strconv.Itoa(previous.PollSeconds), strconv.Itoa(current.PollSeconds))
	add("系统", "单账号采集上限", strconv.Itoa(previous.AccountCollectionSeconds), strconv.Itoa(current.AccountCollectionSeconds))
	add("系统", "整轮采集上限", strconv.Itoa(previous.CycleCollectionSeconds), strconv.Itoa(current.CycleCollectionSeconds))
	add("系统", "自动管理", strconv.FormatBool(previous.AutomationEnabled), strconv.FormatBool(current.AutomationEnabled))
	add("系统", "调度预演", strconv.FormatBool(previous.PreviewMode), strconv.FormatBool(current.PreviewMode))
	add("系统", "飞书通知", strconv.FormatBool(previous.FeishuNotifyEnabled), strconv.FormatBool(current.FeishuNotifyEnabled))
	add("飞书", "恢复通知", strconv.FormatBool(previous.FeishuNotifyRecovery), strconv.FormatBool(current.FeishuNotifyRecovery))
	add("飞书", "调度切换", strconv.FormatBool(previous.FeishuNotifySwitch), strconv.FormatBool(current.FeishuNotifySwitch))
	add("飞书", "平台无可用账号", strconv.FormatBool(previous.FeishuNotifyUnavailable), strconv.FormatBool(current.FeishuNotifyUnavailable))
	add("飞书", "每日汇总", strconv.FormatBool(previous.FeishuDailySummary), strconv.FormatBool(current.FeishuDailySummary))
	add("飞书", "汇总整点（北京时间）", strconv.Itoa(previous.FeishuSummaryHour), strconv.Itoa(current.FeishuSummaryHour))
	beforeAccounts, afterAccounts := accountAuditSettings(previous), accountAuditSettings(current)
	for _, id := range slices.Sorted(maps.Keys(beforeAccounts)) {
		after, ok := afterAccounts[id]
		if !ok {
			after = "移出监控"
		}
		add(fmt.Sprintf("账号 #%d", id), "调度设置", beforeAccounts[id], after)
		delete(afterAccounts, id)
	}
	for _, id := range slices.Sorted(maps.Keys(afterAccounts)) {
		add(fmt.Sprintf("账号 #%d", id), "加入监控", "未监控", afterAccounts[id])
	}
	add("质量等级", "优秀", qualityThresholdText(previous.Rule.QualityGrades.Healthy), qualityThresholdText(current.Rule.QualityGrades.Healthy))
	add("质量等级", "良好", qualityThresholdText(previous.Rule.QualityGrades.Good), qualityThresholdText(current.Rule.QualityGrades.Good))
	add("质量等级", "一般", qualityThresholdText(previous.Rule.QualityGrades.Fair), qualityThresholdText(current.Rule.QualityGrades.Fair))
	add("实时切除", "参数", instantEvictionText(previous.Rule), instantEvictionText(current.Rule))
	for _, group := range append(append([]string{}, callGroups...), "always_on") {
		add("调度组 "+group, "优先级", strconv.Itoa(previous.GroupPriority("", group)), strconv.Itoa(current.GroupPriority("", group)))
		before, after := config.NormalizeRule(previous.GroupRule("", group)), config.NormalizeRule(current.GroupRule("", group))
		add("调度组 "+group, "规则", ruleAuditText(before), ruleAuditText(after))
	}
	platforms := map[string]bool{}
	for _, c := range []config.Config{previous, current} {
		for platform := range c.PlatformScheduling {
			platforms[platform] = true
		}
		for platform := range c.PlatformQualityGrades {
			platforms[platform] = true
		}
		for platform := range c.PlatformFallbackLimit {
			platforms[platform] = true
		}
		for platform := range c.PlatformGroupRules {
			platforms[platform] = true
		}
		for platform := range c.PlatformGroupPriorities {
			platforms[platform] = true
		}
	}
	for _, platform := range slices.Sorted(maps.Keys(platforms)) {
		scope := "平台 " + platform
		add(scope, "调度策略", schedulingAuditText(previous.Scheduling(platform)), schedulingAuditText(current.Scheduling(platform)))
		add(scope, "托底次数", strconv.Itoa(previous.FallbackLimit(platform)), strconv.Itoa(current.FallbackLimit(platform)))
		before, after := previous.GroupRule(platform, "general").QualityGrades, current.GroupRule(platform, "general").QualityGrades
		add(scope, "优秀", qualityThresholdText(before.Healthy), qualityThresholdText(after.Healthy))
		add(scope, "良好", qualityThresholdText(before.Good), qualityThresholdText(after.Good))
		add(scope, "一般", qualityThresholdText(before.Fair), qualityThresholdText(after.Fair))
		for _, group := range append(append([]string{}, callGroups...), "always_on") {
			add(scope+" / "+group, "优先级", strconv.Itoa(previous.GroupPriority(platform, group)), strconv.Itoa(current.GroupPriority(platform, group)))
			add(scope+" / "+group, "规则", ruleAuditText(previous.GroupRule(platform, group)), ruleAuditText(current.GroupRule(platform, group)))
		}
	}
	if len(changes) == 0 {
		return nil
	}
	return &ConfigAuditEntry{Time: now.UTC(), Changes: changes, Executor: executor}
}

func appendConfigAudit(ledger *Ledger, entry *ConfigAuditEntry, now time.Time) {
	if ledger == nil || entry == nil {
		return
	}
	ledger.ConfigAudit = append([]ConfigAuditEntry{*entry}, ledger.ConfigAudit...)
	if len(ledger.ConfigAudit) > 50 {
		ledger.ConfigAudit = ledger.ConfigAudit[:50]
	}
	logEvent(ledger, 0, "", "config_change", fmt.Sprintf("配置已变更：%d 项", len(entry.Changes)), now)
}

func qualityThresholdText(value config.QualityThreshold) string {
	return fmt.Sprintf("缓存≥%.1f%%/首字≤%dms", value.MinCacheRatio*100, value.MaxFirstTokenMs)
}

func instantEvictionText(rule config.Rule) string {
	return fmt.Sprintf("启用=%t/%d次/%d命中/缓存<%.1f%%/首字>%dms", rule.InstantEvictionEnabled,
		rule.InstantEvictionSamples, rule.InstantEvictionHits, rule.InstantEvictionCacheRatio*100, rule.InstantEvictionTTFTMs)
}

func ruleAuditText(rule config.Rule) string {
	return fmt.Sprintf("门槛=%d/异常窗口=%d/重试=%ds/窗口=%ds/倍率上限=%g/独占倍率<%g/独占缓存≥%g%%/独占首字≤%gms",
		rule.MinInputTokens, rule.TriggerSamples, rule.CooldownSeconds, rule.QualityWindowSeconds, rule.MaxRateMultiplier,
		rule.ExclusiveRateBelow, rule.ExclusiveMinCacheRatio*100, rule.ExclusiveMaxAverageFirstTokenMs)
}

func schedulingAuditText(p config.SchedulingPolicy) string {
	strategy := "分组"
	if p.Strategy == "score" {
		strategy = "综合评分"
	}
	return fmt.Sprintf("%s，最低 %d 个，切换 %d 轮，恢复 %d 窗", strategy, p.MinimumAvailable, p.SwitchRounds, p.RecoveryWindows)
}

func accountAuditSettings(c config.Config) map[int64]string {
	settings := make(map[int64]config.AccountSetting, len(c.AccountSettings))
	for _, setting := range c.AccountSettings {
		settings[setting.AccountID] = setting
	}
	rows := make(map[int64]string, len(c.AccountIDs))
	for _, id := range c.AccountIDs {
		setting := accountSetting(settings, id)
		value := setting.Group + " · 上游倍率"
		if setting.RateMode == "fixed" && setting.FixedRate != nil {
			value = fmt.Sprintf("%s · 固定 %g", setting.Group, *setting.FixedRate)
		}
		if setting.Fallback {
			value += " · 托底"
		}
		if setting.DesiredSchedulable != nil {
			if *setting.DesiredSchedulable {
				value += " · 允许调度"
			} else {
				value += " · 人工停用"
			}
		}
		if setting.MaintenanceUntil > 0 {
			value += " · 维护至 " + time.Unix(setting.MaintenanceUntil, 0).UTC().Format(time.RFC3339)
		}
		rows[id] = value
	}
	return rows
}

var errManagementPersistence = errors.New("无法保存管理记录，已停止后续写操作")

// The host caps each KV value at 256 KiB. Events are oldest first, audits
// newest first. Retire only whole history entries, never recovery records.
const maxLedgerBytes = 256 * 1024

func save(ctx context.Context, store Store, ledger *Ledger) error {
	raw, err := json.Marshal(ledger)
	snapshot := *ledger
	if len(raw) > maxLedgerBytes {
		for excess := len(raw) - maxLedgerBytes; excess > 0; {
			last := len(snapshot.ConfigAudit) - 1
			var oldest any
			switch {
			case last >= 0 && (len(snapshot.Events) == 0 || snapshot.ConfigAudit[last].Time.Before(snapshot.Events[0].Time)):
				oldest = snapshot.ConfigAudit[last]
				snapshot.ConfigAudit = snapshot.ConfigAudit[:last]
			case len(snapshot.Events) > 0:
				oldest = snapshot.Events[0]
				snapshot.Events = snapshot.Events[1:]
			default:
				return errManagementPersistence
			}
			entry, _ := json.Marshal(oldest)
			excess -= len(entry)
		}
		raw, err = json.Marshal(&snapshot)
	}
	if err != nil || len(raw) > maxLedgerBytes || store.Set(ctx, "actions", raw) != nil {
		return errManagementPersistence
	}
	ledger.Events, ledger.ConfigAudit = snapshot.Events, snapshot.ConfigAudit
	return nil
}

func logEvent(ledger *Ledger, id int64, name, action, message string, now time.Time) {
	ledger.Events = append(ledger.Events, Event{Time: now, AccountID: id, AccountName: name, Action: action,
		Message: message, Category: eventCategory(action)})
	if len(ledger.Events) > 300 {
		ledger.Events = ledger.Events[len(ledger.Events)-300:]
	}
}

func eventCategory(action string) string {
	switch action {
	case "manual_change", "account_error", "account_repaired":
		return "manual"
	case "pause", "paused", "temporary_retry", "unavailable", "recovery_wait", "recovery_trial", "recovering",
		"recovered", "fallback", "restored", "policy_wait", "manually_disabled":
		return "recovery"
	case "priority", "ready", "group_wait", "exclusive_wait", "deprioritize":
		return "scheduling"
	case "config_change":
		return "configuration"
	default:
		return "state"
	}
}
