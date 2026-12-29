package monitor

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"sub2api.local/cache-manager/internal/config"
)

// Do not forward account names, API errors, or other free-form host text.
var alertPlatform = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func (n *feishuNotifier) appendSwitches(alerts []feishuAlert, s Status) []feishuAlert {
	if s.LastPoll == nil {
		return alerts
	}
	if n.switchSince.IsZero() {
		n.switchSince = *s.LastPoll
	}
	for _, change := range s.SwitchTimeline {
		if change.Time.Before(n.switchSince) || !alertPlatform.MatchString(change.Platform) {
			continue
		}
		alerts = append(alerts, feishuAlert{
			key:  fmt.Sprintf("switch:%s:%d:%d", change.Platform, change.Time.UnixNano(), change.SelectedAccountID),
			text: fmt.Sprintf("%s 主调度账号从 #%d 切换至 #%d", change.Platform, change.PreviousAccountID, change.SelectedAccountID),
			once: true,
		})
	}
	return alerts
}

func (n *feishuNotifier) appendRecovery(alerts []feishuAlert, active map[string]bool, key, text string) []feishuAlert {
	if !n.settings.recovery || !n.delivered[key] {
		return alerts
	}
	// Keep the acknowledged fault until we can confirm its recovery notice.
	active[key] = true
	return append(alerts, feishuAlert{key: "recovery:" + key, text: text, resolves: key})
}

func (n *feishuNotifier) appendPlatformAlerts(alerts []feishuAlert, c config.Config, s Status, ledger *Ledger, active map[string]bool) []feishuAlert {
	type availability struct{ unknown, callable bool }
	platforms := map[string]availability{}
	configured := map[int64]string{}
	for _, id := range c.AccountIDs {
		configured[id] = ""
	}
	for _, setting := range c.AccountSettings {
		if _, ok := configured[setting.AccountID]; ok {
			configured[setting.AccountID] = setting.Platform
		}
	}
	for _, row := range s.Accounts {
		platform, ok := configured[row.ID]
		if !ok || row.Group == "temporary" || (row.ReadOK && row.Type != "apikey") {
			continue
		}
		if row.ReadOK {
			platform = row.Platform
		}
		if !alertPlatform.MatchString(platform) {
			// Without its platform we cannot rule out this account being the only
			// callable one on any platform. Keep all existing outage cooldowns.
			for key := range n.lastTry {
				if strings.HasPrefix(key, "platform:") {
					active[key] = true
				}
			}
			return alerts
		}
		state := platforms[platform]
		record := ledger.Records[strconv.FormatInt(row.ID, 10)]
		pending := record != nil && (record.PendingField != "" || record.Phase == "pending_apply" || record.FallbackPending)
		state.unknown = state.unknown || !row.ReadOK || row.Error != "" || pending
		state.callable = state.callable || row.callable
		platforms[platform] = state
	}
	for platform, state := range platforms {
		key := "platform:" + platform
		switch {
		case state.unknown:
			active[key] = true // Missing confirmation must neither alert nor end the cooldown.
		case state.callable:
			alerts = n.appendRecovery(alerts, active, key, platform+" 平台已有可用账号")
		default:
			alerts = append(alerts, feishuAlert{key: key, text: platform + " 平台无可用账号"})
		}
	}
	return alerts
}

var beijing = time.FixedZone("北京时间", 8*60*60)

func dailySummary(s Status, now time.Time, hour int, previousDay string) (string, string) {
	local := now.In(beijing)
	day := local.Format("2006-01-02")
	m := s.Metrics
	if local.Hour() < hour || day <= previousDay || m.ManagedAccounts == 0 {
		return "", ""
	}
	for _, a := range s.Accounts {
		if !a.ReadOK || a.Error != "" {
			return "", ""
		}
	}
	var count, minCallable, maxAbnormal int
	cutoff := now.Add(-24 * time.Hour)
	for _, p := range m.History {
		if p.Time.Before(cutoff) || p.Time.After(now) {
			continue
		}
		if count == 0 || p.CallableAccounts < minCallable {
			minCallable = p.CallableAccounts
		}
		maxAbnormal = max(maxAbnormal, p.AbnormalAccounts)
		count++
	}
	if count == 0 {
		return "", ""
	}
	return day, fmt.Sprintf("Sub2API 每日运行汇总（北京时间 %s）\n本轮监控 %d 个账号，可调用 %d，异常 %d\n近 %d 分钟主调度切换 %d 次，本次监控会话托底 %d 次\n近 24 小时已保存的 %d 个快照中，可调用最少 %d，异常最多 %d",
		local.Format("2006-01-02 15:04"), m.ManagedAccounts, m.CallableAccounts, m.AbnormalAccounts,
		m.WindowMinutes, m.SwitchCount, m.FallbackCount, count, minCallable, maxAbnormal)
}

// Reserve before sending. A crash after Feishu acknowledges a message must not
// cause a second daily delivery on the next run. Only the executor writes this key.
func reserveSummary(ctx context.Context, store Store, day string) (bool, error) {
	const key = "feishu-summary-day"
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	raw, err := store.Get(ctx, key)
	if err != nil {
		return false, err
	}
	if len(raw) != 0 {
		if _, err := time.Parse(time.DateOnly, string(raw)); err != nil || string(raw) >= day {
			return false, err
		}
	}
	if err := store.Set(ctx, key, []byte(day)); err != nil {
		return false, err
	}
	return true, nil
}
