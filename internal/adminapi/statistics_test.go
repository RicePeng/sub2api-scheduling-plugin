package adminapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var statisticsNow = time.Date(2026, 12, 28, 16, 30, 0, 0, time.UTC)

// The host is already on Dec 29. The three monetary columns deliberately
// differ, and the host's summary.days includes its exclusive upper bound.
func statisticsFixture() map[string]any {
	return map[string]any{
		"summary": map[string]any{
			"days": 8, "total_requests": 2, "total_tokens": 100,
			"total_standard_cost": 3, "total_user_cost": 2, "total_cost": 1,
			"total_upstream_errors": 1, "avg_duration_ms": 230, "today": map[string]string{"date": "2026-12-29"},
		},
		"history": []map[string]any{{
			"date": "2026-12-29", "requests": 2, "tokens": 100, "cost": 3, "user_cost": 2, "actual_cost": 1, "upstream_errors": 1,
		}},
		"models": []map[string]any{{
			"model": "alpha", "requests": 2, "total_tokens": 100, "input_tokens": 20, "output_tokens": 30,
			"cache_creation_tokens": 10, "cache_read_tokens": 40, "cost": 3, "actual_cost": 2, "account_cost": 1,
		}},
	}
}

func TestStatisticsScopedDailyCostsAndSamples(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("x-api-key") != "local-admin-only" {
			t.Errorf("unexpected management request %s %s", r.Method, r.URL)
		}
		calls.Add(1)
		switch r.URL.Path {
		case "/admin/accounts/7", "/admin/accounts/8":
			id := r.URL.Path[len(r.URL.Path)-1] - '0'
			reply(w, map[string]any{"id": id, "name": "test", "platform": "openai", "credentials": map[string]any{"base_url": "https://private-host.invalid"}})
		case "/admin/accounts/7/stats", "/admin/accounts/8/stats":
			if r.URL.RawQuery != "days=7" {
				t.Errorf("unexpected account stats query %s", r.URL)
			}
			data := statisticsFixture()
			if r.URL.Path == "/admin/accounts/8/stats" {
				m := data["models"].([]map[string]any)[0]
				m["model"], m["input_tokens"], m["output_tokens"], m["cache_read_tokens"] = "beta", 60, 20, 10
			}
			reply(w, data)
		case "/admin/usage":
			q := r.URL.Query()
			id := q.Get("account_id")
			if (id != "7" && id != "8") || q.Get("page") != "1" || q.Get("page_size") != "50" ||
				q.Get("sort_by") != "created_at" || q.Get("sort_order") != "desc" || q.Get("timezone") != "" ||
				q.Get("start_date") != "2026-12-29" || q.Get("end_date") != "2026-12-29" {
				t.Errorf("unscoped or unbounded sample %s", r.URL)
			}
			accountID := int64(id[0] - '0')
			reply(w, map[string]any{"page": 1, "pages": 300, "items": []Usage{
				{ID: 3, AccountID: accountID, CreatedAt: statisticsNow.Add(time.Second), FirstTokenMs: tokenValue(9000)},
				{ID: 2, AccountID: accountID, CreatedAt: statisticsNow.Add(-time.Minute), FirstTokenMs: tokenValue(120)},
				{ID: 1, AccountID: accountID, CreatedAt: statisticsNow.Add(-time.Hour)},
			}})
		default:
			t.Errorf("unexpected request %s", r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	client := New(server.URL, "local-admin-only", time.Second)
	defer client.Close()
	report, err := client.Statistics(t.Context(), []int64{7, 8, 7}, 7, statisticsNow)
	if err != nil || !report.Complete || report.CoveredAccounts != 2 || report.TotalAccounts != 2 || calls.Load() != 6 {
		t.Fatalf("report=%+v err=%v calls=%d", report, err, calls.Load())
	}
	if report.StartDate != "2026-12-23" || report.EndDate != "2026-12-29" || len(report.Daily) != 7 ||
		*report.Daily[0].Requests != 0 || *report.Daily[6].Requests != 4 || *report.Daily[6].UpstreamErrors != 2 ||
		report.Daily[6].CacheRatio != nil || len(report.Platforms) != 1 || len(report.Models) != 2 {
		t.Fatalf("wrong host calendar or groupings: %+v", report)
	}
	for _, total := range []StatisticsTotals{report.Summary, report.Daily[6].StatisticsTotals, report.Platforms[0].StatisticsTotals} {
		if *total.TotalCost != 6 || *total.ActualCost != 4 || *total.AccountCost != 2 || *total.TotalTokens != 200 {
			t.Fatalf("incorrect cost mapping: %+v", total)
		}
	}
	if *report.Summary.CacheRatio != 50.0/150 || *report.Models[0].CacheRatio != 40.0/70 ||
		*report.Models[0].ActualCost != 2 || *report.Models[0].AccountCost != 1 || *report.Models[0].TotalCost != 3 {
		t.Fatalf("cache ratio must use combined input context: %+v", report.Summary)
	}
	if a := report.Accounts[0]; a.FirstTokenSamples != 1 || *a.AvgFirstTokenMs != 120 || *a.AvgDurationMs != 230 || *a.UpstreamErrors != 1 {
		t.Fatalf("invalid stability metrics: %+v", a)
	}
	raw, err := json.Marshal(report)
	if err != nil || strings.Contains(string(raw), "private-host") || strings.Contains(string(raw), "local-admin-only") {
		t.Fatalf("unexpected report data: %s %v", raw, err)
	}
}

func TestStatisticsPartialCoverageDoesNotFabricateMetrics(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/admin/accounts/1", "/admin/accounts/2", "/admin/accounts/3", "/admin/accounts/4":
			reply(w, map[string]any{"id": r.URL.Path[len(r.URL.Path)-1] - '0', "platform": "openai"})
		case "/admin/accounts/1/stats":
			http.Error(w, "do-not-export-error-body", http.StatusForbidden)
		case "/admin/accounts/2/stats":
			data := statisticsFixture()
			// Older host without ops monitoring. The models query failed silently.
			delete(data["summary"].(map[string]any), "total_upstream_errors")
			delete(data["history"].([]map[string]any)[0], "upstream_errors")
			data["models"] = []any{}
			reply(w, data)
		case "/admin/accounts/3/stats":
			data := statisticsFixture()
			delete(data["history"].([]map[string]any)[0], "user_cost")
			reply(w, data)
		case "/admin/accounts/4/stats":
			reply(w, statisticsFixture())
		case "/admin/usage":
			if r.URL.Query().Get("account_id") == "2" {
				http.Error(w, "do-not-export-error-body", http.StatusForbidden)
				return
			}
			reply(w, map[string]any{"items": []Usage{{ID: 1, AccountID: 999, CreatedAt: statisticsNow, FirstTokenMs: tokenValue(100)}}})
		default:
			t.Errorf("unexpected request %s", r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	client := New(server.URL, "test", time.Second)
	defer client.Close()
	r, err := client.Statistics(t.Context(), []int64{1, 2, 3, 4}, 30, statisticsNow)
	if err != nil || r.Complete || r.CoveredAccounts != 2 || r.TotalAccounts != 4 || len(r.Warnings) == 0 {
		t.Fatalf("coverage: %+v %v", r, err)
	}
	if !strings.Contains(r.Accounts[0].Error, "权限不足") || r.Accounts[0].Requests != nil ||
		r.Accounts[2].Error == "" || r.Accounts[2].TotalCost != nil {
		t.Fatalf("unknown values reported as valid: %+v", r.Accounts)
	}
	if a := r.Accounts[1]; a.Complete || a.DetailError == "" || a.SampleError == "" || a.UpstreamErrors != nil || a.CacheReadTokens != nil {
		t.Fatalf("missing details misrepresented: %+v", a)
	}
	if r.Accounts[3].SampleError == "" || r.Accounts[3].AvgFirstTokenMs != nil || r.Summary.CacheRatio != nil ||
		r.Summary.UpstreamErrors != nil || r.Daily[29].UpstreamErrors != nil || *r.Summary.TotalCost != 6 || len(r.Models) != 1 {
		t.Fatalf("invalid aggregate or cross-account sample: %+v", r)
	}
	raw, _ := json.Marshal(r)
	if strings.Contains(string(raw), "do-not-export") {
		t.Fatal("raw host error escaped")
	}
}

func TestStatisticsEmptyAndInvalidScopes(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case "/admin/accounts/2":
			reply(w, map[string]any{"id": 2, "platform": "openai"})
		case "/admin/accounts/2/stats":
			reply(w, map[string]any{"summary": map[string]any{"total_requests": 0, "total_tokens": 0, "total_standard_cost": 0,
				"total_user_cost": 0, "total_cost": 0}, "history": []any{}, "models": nil})
		default:
			t.Errorf("no sample should be loaded: %s", r.URL)
		}
	}))
	defer server.Close()
	client := New(server.URL, "test", time.Second)
	defer client.Close()
	for _, test := range []struct {
		ids  []int64
		days int
	}{{nil, 1}, {[]int64{2, 0}, 7}, {make([]int64, 101), 7}, {[]int64{2}, 31}} {
		if _, err := client.Statistics(t.Context(), test.ids, test.days, statisticsNow); err == nil {
			t.Fatalf("invalid scope accepted %+v", test)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if r, _ := client.Statistics(ctx, []int64{2}, 1, statisticsNow); r.Complete || r.Summary.Requests != nil || r.Accounts[0].Error == "" {
		t.Fatalf("canceled report: %+v", r)
	}
	if calls.Load() != 0 {
		t.Fatal("request sent for invalid or canceled scope")
	}
	r, err := client.Statistics(t.Context(), []int64{2}, 1, statisticsNow)
	if err != nil || !r.Complete || *r.Summary.Requests != 0 || *r.Summary.CacheReadTokens != 0 || r.Summary.CacheRatio != nil || calls.Load() != 2 {
		t.Fatalf("empty report %+v %v", r, err)
	}
}

func TestStatisticsNoTodayAcrossMidnight(t *testing.T) {
	now := time.Date(2026, 12, 29, 15, 59, 59, 0, time.UTC)
	account := func(id int64, date string, errorsOnly bool) accountStatistics {
		t.Helper()
		var data hostAccountStatistics
		raw, _ := json.Marshal(statisticsFixture())
		if err := json.Unmarshal(raw, &data); err != nil {
			t.Fatal(err)
		}
		data.Summary.Today = nil
		h := &data.History[0]
		h.Date = date
		if errorsOnly {
			*data.Summary.Requests, *data.Summary.Tokens, *h.Requests, *h.Tokens = 0, 0, 0, 0
			*data.Summary.StandardCost, *data.Summary.UserCost, *data.Summary.AccountCost = 0, 0, 0
			*h.Cost, *h.UserCost, *h.ActualCost = 0, 0, 0
			data.Models = nil
		}
		result := accountStatistics{row: StatisticsAccount{AccountID: id, Complete: true}}
		if !result.readHistory(data, 7, now) || !result.readModels(data) || result.today != "" {
			t.Fatalf("invalid individual account fixture for %s", date)
		}
		return result
	}
	nextDay := account(2, "2026-12-30", true)
	r := buildStatisticsReport([]accountStatistics{account(1, "2026-12-23", false), nextDay}, 7, now)
	if r.Complete || r.CoveredAccounts != 0 || r.Summary.Requests != nil || len(r.Daily)+len(r.Platforms)+len(r.Models) != 0 ||
		len(r.Warnings) == 0 || !strings.Contains(r.Warnings[0], "重新查询") || r.Accounts[0].Requests != nil || r.Accounts[1].UpstreamErrors != nil {
		t.Fatalf("incompatible dates were merged: %+v", r)
	}
	r = buildStatisticsReport([]accountStatistics{nextDay, account(1, "2026-12-24", false)}, 7, now)
	if !r.Complete || r.CoveredAccounts != 2 || len(r.Daily) != 2 || *r.Summary.Requests != 2 || *r.Summary.UpstreamErrors != 2 {
		t.Fatalf("exact seven-day span was rejected: %+v", r)
	}
}

func TestStatisticsMidnightAndModelTail(t *testing.T) {
	var results []accountStatistics
	for i := 0; i < 100; i++ {
		var data hostAccountStatistics
		raw, _ := json.Marshal(statisticsFixture())
		if err := json.Unmarshal(raw, &data); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			data.History[0].Date, data.Summary.Today.Date = "2026-12-28", "2026-12-28"
		}
		// Split the same measured totals over two one-request models.
		m := data.Models[0]
		for _, v := range []*int64{m.Requests, m.TotalTokens, m.InputTokens, m.OutputTokens, m.CacheCreationTokens, m.CacheReadTokens} {
			*v /= 2
		}
		for _, v := range []*float64{m.Cost, m.ActualCost, m.AccountCost} {
			*v /= 2
		}
		data.Models = append(data.Models, m)
		data.Models[0].Model = fmt.Sprintf("a-%d-%s", i, strings.Repeat("甲", 80))
		data.Models[1].Model = fmt.Sprintf("b-%d-%s", i, strings.Repeat("乙", 80))
		result := accountStatistics{row: StatisticsAccount{AccountID: int64(i + 1), Name: strings.Repeat("测", 80),
			Platform: fmt.Sprintf("platform-%d", i), Complete: true}}
		if !result.readHistory(data, 30, statisticsNow) || !result.readModels(data) {
			t.Fatal("fixture rejected")
		}
		results = append(results, result)
	}
	report := buildStatisticsReport(results, 30, statisticsNow)
	if report.Complete || report.CoveredAccounts != 99 || report.Accounts[0].Error == "" || report.Accounts[0].Requests != nil ||
		report.ModelCount != 198 || len(report.Models) != 101 || *report.Models[100].Requests != 98 ||
		*report.Summary.Requests != 198 || len(report.Daily) != 30 || len(report.Warnings) == 0 {
		t.Fatalf("invalid coverage or model tail: %d accounts, %d models", report.CoveredAccounts, report.ModelCount)
	}
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("100 accounts, 99 platforms, 198 models, 30 days: %d JSON bytes", len(raw))
}
