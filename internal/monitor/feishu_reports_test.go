package monitor

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"sub2api.local/cache-manager/internal/config"
)

func notificationFixture() config.Config {
	c := config.Defaults()
	c.AccountIDs = []int64{7}
	c.AccountSettings = []config.AccountSetting{{AccountID: 7, Platform: "openai", Group: "good"}}
	c.FeishuAppID, c.FeishuAppSecret, c.FeishuReceiveID = "cli_demo", "fake-secret", "oc_demo"
	c.FeishuNotifyEnabled, c.AutomationEnabled = true, true
	return c
}

type notificationSink struct {
	messages []string
	reject   bool
}

func (sink *notificationSink) client(t *testing.T) *http.Client {
	return &http.Client{Transport: feishuAlertTransport(func(req *http.Request) (*http.Response, error) {
		defer req.Body.Close()
		reply := `{"code":0,"access_token":"token","token_type":"Bearer","expires_in":7200}`
		if req.URL.String() != feishuTokenURL {
			var body map[string]string
			var text struct{ Text string }
			if req.URL.String() != feishuMessageURL+"?receive_id_type=chat_id" ||
				json.NewDecoder(req.Body).Decode(&body) != nil || body["receive_id"] != "oc_demo" ||
				json.Unmarshal([]byte(body["content"]), &text) != nil || strings.Contains(text.Text, "fake-secret") {
				t.Error("wrong Feishu request or sensitive message")
			}
			sink.messages = append(sink.messages, text.Text)
			reply = `{"code":0,"data":{"message_id":"om_demo"}}`
			if sink.reject {
				reply = `{"code":99991663,"msg":"fake-secret"}`
			}
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(reply))}, nil
	})}
}

func observeAndWait(t *testing.T, n *feishuNotifier, c config.Config, s Status, ready bool, now time.Time, store Store) {
	t.Helper()
	n.observe(t.Context(), c, s, &Ledger{}, ready, now, store)
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		n.mu.Lock()
		pending := n.inFlight
		n.mu.Unlock()
		if !pending {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("Feishu delivery did not finish")
}

func TestFeishuFaultCooldownAndRecovery(t *testing.T) {
	c := notificationFixture()
	c.FeishuNotifyRecovery, c.FeishuNotifyUnavailable = true, true
	sink := &notificationSink{}
	n := &feishuNotifier{client: sink.client(t)}
	now := time.Now()
	broken := AccountStatus{ID: 7, Type: "apikey", Platform: "openai", Group: "good", Status: "error", ReadOK: true}
	s := Status{SamplingActive: true, Accounts: []AccountStatus{broken}}
	observeAndWait(t, n, c, s, true, now, nil)
	s.Accounts[0] = AccountStatus{ID: 7, Group: "good", SampleState: "timeout"}
	observeAndWait(t, n, c, s, true, now.Add(time.Minute), nil)
	s.Accounts[0] = broken
	observeAndWait(t, n, c, s, true, now.Add(2*time.Minute), nil)
	if len(sink.messages) != 1 || !strings.Contains(sink.messages[0], "账号 #7 异常") || !strings.Contains(sink.messages[0], "openai 平台无可用账号") {
		t.Fatalf("unknown status broke cooldown: %v", sink.messages)
	}
	s.Accounts[0].Status, s.Accounts[0].callable = "active", true
	observeAndWait(t, n, c, s, true, now.Add(3*time.Minute), nil)
	observeAndWait(t, n, c, s, true, now.Add(4*time.Minute), nil)
	if len(sink.messages) != 2 || !strings.Contains(sink.messages[1], "状态已恢复") || !strings.Contains(sink.messages[1], "平台已有可用账号") {
		t.Fatalf("wrong recovery delivery: %v", sink.messages)
	}
}

func TestFeishuSwitchesAndDailySummary(t *testing.T) {
	c := notificationFixture()
	c.FeishuDailySummary, c.FeishuNotifySwitch, c.FeishuSummaryHour = true, true, 9
	now := time.Date(2026, 12, 29, 1, 0, 0, 0, time.UTC) // 09:00 in Beijing.
	earlier := now.Add(-time.Minute)
	s := Status{SamplingActive: true, LastPoll: &earlier, Metrics: MonitoringMetrics{
		ManagedAccounts: 2, CallableAccounts: 1, AbnormalAccounts: 1, WindowMinutes: 15, SwitchCount: 2,
		History: []MonitoringMetricsPoint{{Time: now.Add(-25 * time.Hour), AbnormalAccounts: 99}, {Time: earlier, CallableAccounts: 1, AbnormalAccounts: 1}},
	}}
	sink := &notificationSink{}
	store := &memoryStore{}
	n := &feishuNotifier{client: sink.client(t)}
	observeAndWait(t, n, c, s, true, earlier, store)
	if len(sink.messages) != 0 {
		t.Fatal("daily report sent before the scheduled hour")
	}
	s.LastPoll = &now
	s.SwitchTimeline = []SwitchDecision{{Time: now, Platform: "openai", PreviousAccountID: 7, SelectedAccountID: 8, Reason: "fake-secret"},
		{Time: earlier.Add(-time.Hour), Platform: "openai", PreviousAccountID: 5, SelectedAccountID: 7}}
	observeAndWait(t, n, c, s, true, now, store)
	observeAndWait(t, n, c, s, true, now.Add(time.Hour), store)
	s.SwitchTimeline = nil
	observeAndWait(t, &feishuNotifier{client: sink.client(t)}, c, s, true, now.Add(2*time.Hour), store)
	if len(sink.messages) != 1 || !strings.Contains(sink.messages[0], "#7 切换至 #8") ||
		strings.Contains(sink.messages[0], "#5") || !strings.Contains(sink.messages[0], "近 24 小时已保存的 1 个快照") {
		t.Fatalf("unexpected reports after restart: %v", sink.messages)
	}
	s.Metrics.History[1].Time = now.Add(24 * time.Hour)
	observeAndWait(t, n, c, s, true, now.Add(24*time.Hour), store)
	if len(sink.messages) != 2 || !strings.Contains(sink.messages[1], "每日运行汇总") {
		t.Fatalf("next day's report missing: %v", sink.messages)
	}
}

func TestFeishuManualMessageUsesSavedDestinationOnlyOnce(t *testing.T) {
	c := notificationFixture()
	c.FeishuNotifyEnabled, c.AutomationEnabled = false, false
	sink := &notificationSink{reject: true}
	client := sink.client(t)
	c.PreviewMode = true
	if _, err := testFeishu(t.Context(), c, client); err == nil || len(sink.messages) != 0 {
		t.Fatal("preview must not send test notifications")
	}
	c.PreviewMode = false
	if _, err := testFeishu(t.Context(), c, client); err == nil || strings.Contains(err.Error(), "fake-secret") || len(sink.messages) != 1 {
		t.Fatalf("rejected manual message retried or leaked details: %v", err)
	}
	sink.reject = false
	if _, err := testFeishu(t.Context(), c, client); err != nil || len(sink.messages) != 2 || !strings.Contains(sink.messages[1], "测试消息") {
		t.Fatalf("manual test failed: %v", err)
	}
}
