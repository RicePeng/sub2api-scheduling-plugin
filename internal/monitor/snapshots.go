package monitor

import (
	"context"
	"encoding/json"
	"time"

	"sub2api.local/cache-manager/internal/config"
)

const monitoringHistoryKey = "monitoring-snapshots"
const monitoringHistoryLimit = 288
const monitoringHistoryInterval = 5 * time.Minute

type monitoringHistory struct {
	AdminURL string                   `json:"admin_url"`
	Executor string                   `json:"executor"`
	Points   []MonitoringMetricsPoint `json:"points"`
}

func loadMonitoringHistory(ctx context.Context, store Store, c config.Config, metrics MonitoringMetrics, capture bool, now time.Time) ([]MonitoringMetricsPoint, string) {
	raw, err := store.Get(ctx, monitoringHistoryKey)
	var history monitoringHistory
	if err != nil || (len(raw) > 0 && json.Unmarshal(raw, &history) != nil) {
		return nil, "无法读取监控快照"
	}
	if history.AdminURL != c.AdminURL || history.Executor != c.ExecutorHostname {
		history = monitoringHistory{AdminURL: c.AdminURL, Executor: c.ExecutorHostname}
	}
	points := history.Points
	if len(points) > monitoringHistoryLimit {
		points = points[len(points)-monitoringHistoryLimit:]
	}
	if !capture || len(points) > 0 && now.Sub(points[len(points)-1].Time) < monitoringHistoryInterval {
		return points, ""
	}
	callableRatio := 0.0
	if metrics.ManagedAccounts > 0 {
		callableRatio = float64(metrics.CallableAccounts) / float64(metrics.ManagedAccounts)
	}
	point := MonitoringMetricsPoint{Time: now.UTC(), SwitchCount: metrics.SwitchCount,
		RecoveryFailures: metrics.RecoveryFailures, TemporaryFailures: metrics.TemporaryFailures,
		AbnormalAccounts: metrics.AbnormalAccounts, CallableAccounts: metrics.CallableAccounts,
		ManagedAccounts: metrics.ManagedAccounts, CallableRatio: callableRatio, AbnormalRatio: metrics.AbnormalRatio}
	history.Points = append(append([]MonitoringMetricsPoint{}, points[max(0, len(points)-monitoringHistoryLimit+1):]...), point)
	raw, err = json.Marshal(history)
	if err != nil || store.Set(ctx, monitoringHistoryKey, raw) != nil {
		return points, "无法保存监控快照"
	}
	return history.Points, ""
}
