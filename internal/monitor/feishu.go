package monitor

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"sub2api.local/cache-manager/internal/config"
)

const collectionAlertThreshold = 3

type FeishuDelivery struct {
	State   string    `json:"state"`
	Message string    `json:"message"`
	Time    time.Time `json:"time"`
}

type feishuSettings struct {
	enabled                  bool
	appID, appSecret         string
	receiveIDType, receiveID string
	adminURL, executor       string
	cooldown                 int
}

func notificationSettings(c config.Config) feishuSettings {
	return feishuSettings{
		enabled: c.FeishuNotifyEnabled && c.AutomationEnabled && !c.PreviewMode,
		appID:   c.FeishuAppID, appSecret: c.FeishuAppSecret,
		receiveIDType: c.FeishuReceiveIDType, receiveID: c.FeishuReceiveID,
		adminURL: c.AdminURL, executor: c.ExecutorHostname, cooldown: c.FeishuCooldownSeconds,
	}
}

type feishuAlert struct {
	key, text string
	once      bool
}

type feishuNotifier struct {
	mu        sync.Mutex
	settings  feishuSettings
	client    *http.Client // Optional test transport.
	token     feishuToken
	inFlight  bool
	cancel    context.CancelFunc
	revision  uint64
	delivery  *FeishuDelivery
	failures  map[int64]int
	lastTry   map[string]time.Time
	delivered map[string]bool
}

func (n *feishuNotifier) status() *FeishuDelivery {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.delivery
}

func (n *feishuNotifier) configure(settings feishuSettings) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.configureLocked(settings)
}

func (n *feishuNotifier) configureLocked(settings feishuSettings) {
	if n.settings == settings {
		return
	}
	if n.cancel != nil {
		n.cancel()
	}
	n.settings, n.cancel, n.delivery, n.inFlight = settings, nil, nil, false
	n.token = feishuToken{}
	n.revision++
	n.failures, n.lastTry, n.delivered = map[int64]int{}, map[string]time.Time{}, map[string]bool{}
}

// One bounded delivery can be in flight. Subsequent polling rounds re-evaluate
// active faults and confirmed fallback events, so host reads never wait for it.
func (n *feishuNotifier) observe(ctx context.Context, c config.Config, s Status, ledger *Ledger, kvReady bool, now time.Time) {
	n.mu.Lock()
	defer n.mu.Unlock()
	settings := notificationSettings(c)
	n.configureLocked(settings)
	if !settings.enabled || settings.appID == "" || settings.appSecret == "" || settings.receiveID == "" {
		return
	}
	configured := make(map[int64]bool, len(c.AccountIDs))
	for _, id := range c.AccountIDs {
		configured[id] = true
	}
	failures := map[int64]int{}
	var alerts []feishuAlert
	if !kvReady {
		alerts = append(alerts, feishuAlert{key: "kv", text: "宿主 KV 不可用，自动管理已暂停"})
	}
	for _, a := range s.Accounts {
		if !configured[a.ID] {
			continue
		}
		id := strconv.FormatInt(a.ID, 10)
		if a.Status == "error" && a.ReadOK && a.Type == "apikey" {
			alerts = append(alerts, feishuAlert{key: "account:" + id, text: "账号 #" + id + " 异常，需人工处理"})
		}
		if !s.SamplingActive {
			failures[a.ID] = n.failures[a.ID]
			continue
		}
		switch a.SampleState {
		case "failed", "timeout":
			failures[a.ID] = min(collectionAlertThreshold, n.failures[a.ID]+1)
			if failures[a.ID] >= collectionAlertThreshold {
				alerts = append(alerts, feishuAlert{key: "collection:" + id, text: "账号 #" + id + " 连续 3 轮采集失败或超时"})
			}
		case "skipped":
			failures[a.ID] = n.failures[a.ID] // No observation for this account.
		}
	}
	n.failures = failures
	// Only confirmed attempts enter this ledger. Keep one alert per account
	// and monitoring session even when the matching operation log is cleared.
	if kvReady {
		for _, ids := range ledger.FallbackAttempted {
			for _, id := range ids {
				key := fmt.Sprintf("fallback:%d:%d", ledger.SamplingSince.UnixNano(), id)
				alerts = append(alerts, feishuAlert{key: key,
					text: fmt.Sprintf("账号 #%d 已触发托底", id), once: true})
			}
		}
	}
	active := make(map[string]bool, len(alerts))
	for _, a := range alerts {
		active[a.key] = true
	}
	// A skipped collection has no new observation. It cannot clear a known
	// failure's cooldown, and must not by itself trigger another alert.
	for id, count := range failures {
		if count >= collectionAlertThreshold {
			active["collection:"+strconv.FormatInt(id, 10)] = true
		}
	}
	for key := range n.lastTry {
		if !active[key] && (kvReady || !strings.HasPrefix(key, "fallback:")) {
			delete(n.lastTry, key)
			delete(n.delivered, key)
		}
	}
	if n.inFlight {
		return
	}
	var selected []feishuAlert
	lines := []string{"Sub2API 调度告警"}
	cooldown := time.Duration(settings.cooldown) * time.Second
	for _, a := range alerts {
		if n.delivered[a.key] || now.Sub(n.lastTry[a.key]) < cooldown {
			continue
		}
		n.lastTry[a.key] = now
		lines = append(lines, a.text)
		selected = append(selected, a)
	}
	if len(selected) == 0 {
		return
	}
	deliverCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	n.inFlight, n.cancel = true, cancel
	// Work on a private copy. A late result from a previous configuration
	// must not restore its token or delivery state after a change.
	revision, client, token := n.revision, n.client, n.token
	go func() {
		defer cancel()
		state, message := deliverFeishu(deliverCtx, client, settings, strings.Join(lines, "\n"), now, &token)
		n.mu.Lock()
		defer n.mu.Unlock()
		if revision != n.revision {
			return
		}
		n.inFlight, n.cancel = false, nil
		n.token = token
		n.delivery = &FeishuDelivery{State: state, Message: message, Time: time.Now().UTC()}
		if state == "sent" {
			for _, a := range selected {
				if a.once {
					n.delivered[a.key] = true
				}
			}
		}
	}()
}
