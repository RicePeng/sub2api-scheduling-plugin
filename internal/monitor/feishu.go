package monitor

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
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
	enabled            bool
	webhook, secret    string
	adminURL, executor string
	cooldown           int
}

func notificationSettings(c config.Config) feishuSettings {
	return feishuSettings{c.FeishuNotifyEnabled && c.AutomationEnabled && !c.PreviewMode,
		c.FeishuWebhook, c.FeishuSecret, c.AdminURL, c.ExecutorHostname, c.FeishuCooldownSeconds}
}

type feishuAlert struct {
	key, text string
	once      bool
}

type feishuNotifier struct {
	mu        sync.Mutex
	settings  feishuSettings
	client    *http.Client // Optional test transport.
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
	if !settings.enabled || settings.webhook == "" {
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
	revision, client := n.revision, n.client
	go func() {
		defer cancel()
		state, message := deliverFeishu(deliverCtx, client, settings, strings.Join(lines, "\n"), now)
		n.mu.Lock()
		defer n.mu.Unlock()
		if revision != n.revision {
			return
		}
		n.inFlight, n.cancel = false, nil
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

func deliverFeishu(ctx context.Context, client *http.Client, settings feishuSettings, text string, now time.Time) (string, string) {
	payload := struct {
		MsgType   string            `json:"msg_type"`
		Content   map[string]string `json:"content"`
		Timestamp string            `json:"timestamp,omitempty"`
		Sign      string            `json:"sign,omitempty"`
	}{MsgType: "text", Content: map[string]string{"text": text}}
	if settings.secret != "" {
		payload.Timestamp = strconv.FormatInt(now.Unix(), 10)
		mac := hmac.New(sha256.New, []byte(payload.Timestamp+"\n"+settings.secret))
		payload.Sign = base64.StdEncoding.EncodeToString(mac.Sum(nil))
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "failed", "飞书消息编码失败"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, settings.webhook, bytes.NewReader(body))
	if err != nil {
		return "failed", "飞书机器人地址无效"
	}
	req.Header.Set("Content-Type", "application/json")
	httpClient := http.Client{}
	if client != nil {
		httpClient.Transport = client.Transport
	}
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := httpClient.Do(req)
	if err != nil {
		return "failed", "飞书机器人连接失败"
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "failed", fmt.Sprintf("飞书机器人返回 HTTP %d", resp.StatusCode)
	}
	var result struct {
		Code       *int `json:"code"`
		StatusCode *int `json:"StatusCode"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&result) != nil ||
		(result.Code == nil && result.StatusCode == nil) ||
		(result.Code != nil && *result.Code != 0) || (result.StatusCode != nil && *result.StatusCode != 0) {
		return "failed", "飞书机器人拒绝消息或返回无效结果"
	}
	return "sent", "飞书通知已送达"
}
