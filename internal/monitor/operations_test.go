package monitor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"sub2api.local/cache-manager/internal/adminapi"
	"sub2api.local/cache-manager/internal/config"
)

func TestPreviewPreservesHostAndProjectsRetryAcrossRounds(t *testing.T) {
	e, c, api, store, now := setup(t, account(7, "openai", "apikey", 6, true),
		account(8, "openai", "apikey", 7, false), account(9, "anthropic", "apikey", 30, false))
	c.AccountSettings[0].Group, c.AccountSettings[1].Group = "excellent", "good"
	c.AutomationEnabled = false
	if err := e.Apply(c); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	ledger := ledgerOf(t, store)
	ledger.Records["9"] = &ActionRecord{AccountID: 9, AdminURL: c.AdminURL, Executor: c.ExecutorHostname,
		Platform: "anthropic", Action: "schedule", Phase: "manual_change"}
	if err := save(ctx, store, &ledger); err != nil {
		t.Fatal(err)
	}
	before := bytes.Clone(store.raw)
	c.PreviewMode = true
	if err := e.Apply(c); err != nil {
		t.Fatal(err)
	}
	host := api.accounts[7]
	expires := now.Add(time.Hour)
	host.RateLimitResetAt = &expires
	api.accounts[7] = host
	e.Cycle(ctx, now)
	first := e.Snapshot()
	has := func(status Status, id int64, action string) bool {
		for _, entry := range status.PreviewActions {
			if entry.AccountID == id && entry.Action == action {
				return true
			}
		}
		return false
	}
	if first.Mode != "preview" || !has(first, 7, "close") || !has(first, 8, "open") ||
		!snapshotAccount(t, e, 7).Schedulable || snapshotAccount(t, e, 8).Schedulable ||
		snapshotAccount(t, e, 9).State != "manual_change" || has(first, 9, "open") || has(first, 9, "priority") {
		t.Fatalf("incorrect initial preview: %+v", first.PreviewActions)
	}
	retry := snapshotAccount(t, e, 7).NextRetryAt
	if retry == nil {
		t.Fatal("preview did not record a retry")
	}
	e.Cycle(ctx, retry.Add(time.Second))
	second := e.Snapshot()
	if !has(second, 7, "clear") || !has(second, 7, "open") || !has(second, 7, "recovery") || has(second, 8, "close") {
		t.Fatalf("preview did not start an original-priority trial and retain the lower group: %+v", second.PreviewActions)
	}
	if api.writes != 0 || api.clearCalls != 0 || !bytes.Equal(store.raw, before) || len(store.extra) != 0 {
		t.Fatal("preview modified real host settings or KV")
	}
}

type limitedUsageAPI struct {
	*fakeAPI
	waitID    int64
	rateDelay time.Duration
}

func (a *limitedUsageAPI) Rates(ctx context.Context) (map[int64]*adminapi.RateSnapshot, error) {
	time.Sleep(a.rateDelay)
	return a.fakeAPI.Rates(ctx)
}

func (a *limitedUsageAPI) RecentUsageSince(ctx context.Context, id int64, since, until time.Time, minInputTokens int64, anchors ...string) (adminapi.Window, error) {
	window, err := a.fakeAPI.RecentUsageSince(ctx, id, since, until, minInputTokens, anchors...)
	if id == a.waitID || a.waitID == 0 {
		<-ctx.Done()
		return window, ctx.Err()
	}
	return window, err
}

func TestCollectionDeadlineKeepsVerifiedHistoryAndLimitsPlatformImpact(t *testing.T) {
	for _, cycleBudget := range []int{1, 4} {
		t.Run(fmt.Sprint(cycleBudget), func(t *testing.T) {
			e, c, api, store, now := setup(t, account(7, "openai", "apikey", 6, true),
				account(8, "openai", "apikey", 7, false), account(9, "anthropic", "apikey", 6, true), account(10, "anthropic", "apikey", 7, false))
			c.AccountSettings[0].Group, c.AccountSettings[1].Group = "excellent", "good"
			c.AccountSettings[2].Group, c.AccountSettings[3].Group = "excellent", "good"
			c.AccountCollectionSeconds, c.CycleCollectionSeconds = 1, cycleBudget
			c.UpstreamRatesEnabled = cycleBudget == 1
			if err := e.Apply(c); err != nil {
				t.Fatal(err)
			}
			first := now.Add(time.Minute)
			qualityCycle(e, api, first, 7, qualityWindow(first, 1, "m", "stream", .96))
			second := now.Add(2 * time.Minute)
			api.usage[7] = adminapi.Window{PagesRead: 1, QualityWindows: []adminapi.QualityWindow{
				qualityWindow(second, 21, "m", "stream", .1), qualityWindow(second, 41, "m", "stream", .1)}}
			account := api.accounts[9]
			account.Status = "error"
			api.accounts[9] = account
			e.newAPI = func(_ config.Config) API {
				return &limitedUsageAPI{fakeAPI: api, waitID: 7, rateDelay: 50 * time.Millisecond}
			}
			e.Cycle(context.Background(), second)
			s, row := e.Snapshot(), snapshotAccount(t, e, 7)
			if s.Collection == nil || s.Collection.TimeoutAccounts != 1 || s.Collection.UsagePages != 1 ||
				row.SampleState != "timeout" || row.State != "collection_wait" || row.QualitySampling == nil || len(row.QualitySampling.History) != 1 ||
				row.QualityGrade != "healthy" || ledgerOf(t, store).Records["7"].BadWindows != 0 || !api.accounts[7].Schedulable || api.accounts[8].Schedulable {
				t.Fatalf("timeout discarded verified health or used partial data: %+v, %+v", s.Collection, row)
			}
			if s.Collection.SkippedAccounts != 0 || snapshotAccount(t, e, 10).SampleState == "skipped" || !api.accounts[10].Schedulable {
				t.Fatal("one slow account blocked unaffected platform failover")
			}
		})
	}
}

func TestCollectionSkipsQueuedAccountsAfterRoundExpires(t *testing.T) {
	var accounts []adminapi.Account
	for i := range maxConcurrentReads + 1 {
		accounts = append(accounts, account(int64(i+1), "openai", "apikey", 6, true))
	}
	e, c, api, _, now := setup(t, accounts...)
	c.AccountCollectionSeconds, c.CycleCollectionSeconds = 1, 1
	if err := e.Apply(c); err != nil {
		t.Fatal(err)
	}
	e.newAPI = func(config.Config) API { return &limitedUsageAPI{fakeAPI: api} }
	e.Cycle(context.Background(), now)
	status := e.Snapshot()
	if status.Collection == nil || status.Collection.TimeoutAccounts != maxConcurrentReads ||
		status.Collection.SkippedAccounts != 1 || api.usageReads != maxConcurrentReads {
		t.Fatalf("unexpected work after collection deadline: %+v, reads=%d", status.Collection, api.usageReads)
	}
	for i, row := range status.Accounts {
		if row.ID != accounts[i].ID || (row.SampleState == "skipped") != (i == maxConcurrentReads) {
			t.Fatalf("results out of order or wrong budget accounting: %+v", row)
		}
	}
}

func TestMonitoringSnapshotsSurviveRestartAndRespectScope(t *testing.T) {
	e, c, _, store, now := setup(t, account(7, "openai", "apikey", 8, true))
	ctx := context.Background()
	e.Cycle(ctx, now)
	e.Cycle(ctx, now.Add(time.Minute))
	if history := e.Snapshot().Metrics.History; len(history) != 1 || history[0].ManagedAccounts != 1 || history[0].CallableRatio != 1 {
		t.Fatalf("snapshot interval or counts incorrect: %+v", history)
	}
	at := now.Add(monitoringHistoryInterval)
	restarted := restartMonitor(t, e, c, store, at)
	restarted.Cycle(ctx, at)
	if history := restarted.Snapshot().Metrics.History; len(history) != 2 || !history[0].Time.Equal(now) || !history[1].Time.Equal(at) {
		t.Fatalf("restart did not retain the previous monitoring point: %+v", history)
	}
	c.ExecutorHostname = "other-node"
	if history, err := loadMonitoringHistory(ctx, store, c, MonitoringMetrics{}, false, at); len(history) != 0 || err != "" {
		t.Fatalf("monitoring points leaked across node scopes: %+v, %q", history, err)
	}
}

type feishuAlertTransport func(*http.Request) (*http.Response, error)

func (f feishuAlertTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestFeishuAppDeliveryReusesTokenAndRetriesAfterCooldown(t *testing.T) {
	c := config.Defaults()
	c.AutomationEnabled, c.FeishuNotifyEnabled = true, true
	c.AccountIDs = []int64{7}
	c.FeishuAppID, c.FeishuAppSecret = "cli_fixture", "fixture-app-secret"
	c.FeishuReceiveIDType, c.FeishuReceiveID = "chat_id", "oc_fixture"
	var tokens, requests atomic.Int32
	transport := feishuAlertTransport(func(r *http.Request) (*http.Response, error) {
		defer r.Body.Close()
		if r.Method != http.MethodPost || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			t.Error("Feishu API requires a JSON POST")
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		var reply string
		switch r.URL.String() {
		case "https://accounts.feishu.cn/oauth/v3/token":
			tokens.Add(1)
			if body["grant_type"] != "client_credentials" || body["client_id"] != c.FeishuAppID ||
				body["client_secret"] != c.FeishuAppSecret || body["scope"] != "im:message:send_as_bot" || r.Header.Get("Authorization") != "" {
				t.Error("invalid app token request")
			}
			reply = `{"code":0,"access_token":"fixture-tenant-token","expires_in":7200,"token_type":"Bearer","scope":"im:message:send_as_bot"}`
		case "https://open.feishu.cn/open-apis/im/v1/messages?receive_id_type=chat_id":
			var content struct{ Text string }
			if r.Header.Get("Authorization") != "Bearer fixture-tenant-token" || body["receive_id"] != c.FeishuReceiveID ||
				body["msg_type"] != "text" || json.Unmarshal([]byte(body["content"]), &content) != nil ||
				!strings.Contains(content.Text, "#7") || !strings.Contains(content.Text, "\n") {
				t.Error("invalid app identity, recipient or encoded text alert")
			}
			for _, value := range body {
				if strings.Contains(value, c.FeishuAppSecret) || strings.Contains(value, "fixture-tenant-token") {
					t.Error("credentials leaked into message request")
				}
			}
			reply = `{"code":0,"data":{"message_id":"om_fixture"}}`
			if requests.Add(1) == 1 {
				reply = `{"code":230002,"msg":"fixture-app-secret fixture-tenant-token"}`
			}
		default:
			t.Error("unexpected Feishu endpoint")
			return nil, fmt.Errorf("unexpected endpoint")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(reply))}, nil
	})
	status := Status{SamplingActive: true, Accounts: []AccountStatus{{ID: 7, SampleState: "timeout"}}}
	n := feishuNotifier{client: &http.Client{Transport: transport}}
	ctx := t.Context()
	now := time.Now()
	ledger := &Ledger{}
	for i := 0; i < 3; i++ {
		n.observe(ctx, c, status, ledger, true, now.Add(time.Duration(i)*time.Second), nil)
		n.mu.Lock()
		inFlight := n.inFlight
		n.mu.Unlock()
		if i < 2 && (inFlight || tokens.Load() != 0) {
			t.Fatal("collection alert triggered before the third failure")
		}
	}
	waitDelivery := func(state string) {
		t.Helper()
		for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
			if delivered := n.status(); delivered != nil && delivered.State == state {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("did not receive delivery state %q: %+v", state, n.status())
	}
	waitDelivery("failed")
	if message := n.status().Message; strings.Contains(message, c.FeishuAppSecret) || strings.Contains(message, "fixture-tenant-token") {
		t.Fatal("Feishu error leaked credentials into delivery status")
	}
	status.Accounts[0].SampleState = "skipped"
	n.observe(ctx, c, status, ledger, true, now.Add(30*time.Second), nil)
	status.Accounts[0].SampleState = "timeout"
	n.observe(ctx, c, status, ledger, true, now.Add(time.Minute), nil)
	n.mu.Lock()
	inFlight := n.inFlight
	n.mu.Unlock()
	if inFlight || requests.Load() != 1 {
		t.Fatal("failed delivery retried inside the cooldown")
	}
	n.observe(ctx, c, status, ledger, true, now.Add(6*time.Minute), nil)
	waitDelivery("sent")
	if tokens.Load() != 1 || requests.Load() != 2 {
		t.Fatal("cooldown retry should send once with the cached tenant token")
	}
	c.AutomationEnabled, c.PreviewMode = false, true
	n.observe(ctx, c, status, ledger, false, now.Add(12*time.Minute), nil)
	if n.status() != nil || requests.Load() != 2 || tokens.Load() != 1 {
		t.Fatal("preview did not suspend notifications")
	}
}
