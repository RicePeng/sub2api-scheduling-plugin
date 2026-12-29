package adminapi

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// StatisticsReport is an on-demand view of saved accounts. The host owns the
// calendar boundary. A report with no confirmed host date leaves both dates blank.
type StatisticsReport struct {
	Days            int                 `json:"days"`
	GeneratedAt     time.Time           `json:"generated_at"`
	Timezone        string              `json:"timezone"`
	StartDate       string              `json:"start_date"`
	EndDate         string              `json:"end_date"`
	Complete        bool                `json:"complete"`
	TotalAccounts   int                 `json:"total_accounts"`
	CoveredAccounts int                 `json:"covered_accounts"`
	Summary         StatisticsTotals    `json:"summary"`
	Accounts        []StatisticsAccount `json:"accounts"`
	Platforms       []StatisticsGroup   `json:"platforms"`
	Models          []StatisticsGroup   `json:"models"`
	ModelCount      int                 `json:"model_count"`
	Daily           []StatisticsGroup   `json:"daily"`
	Warnings        []string            `json:"warnings"`
}

// Missing measures must remain distinguishable from measured zeros. The host
// names the three cost columns differently in summary, history and models.
type StatisticsTotals struct {
	Requests            *int64   `json:"requests"`
	TotalTokens         *int64   `json:"total_tokens"`
	InputTokens         *int64   `json:"input_tokens"`
	OutputTokens        *int64   `json:"output_tokens"`
	CacheCreationTokens *int64   `json:"cache_creation_tokens"`
	CacheReadTokens     *int64   `json:"cache_read_tokens"`
	CacheRatio          *float64 `json:"cache_ratio"`
	TotalCost           *float64 `json:"total_cost"`   // standard reference cost
	ActualCost          *float64 `json:"actual_cost"`  // user charge
	AccountCost         *float64 `json:"account_cost"` // account-side cost
	UpstreamErrors      *int64   `json:"upstream_errors"`
}

type StatisticsAccount struct {
	StatisticsTotals
	AccountID         int64    `json:"account_id"`
	Name              string   `json:"name"`
	Platform          string   `json:"platform"`
	Complete          bool     `json:"complete"`
	Error             string   `json:"error,omitempty"`
	DetailError       string   `json:"detail_error,omitempty"`
	SampleError       string   `json:"sample_error,omitempty"`
	AvgDurationMs     *float64 `json:"avg_duration_ms"`
	AvgFirstTokenMs   *float64 `json:"avg_first_token_ms"`
	FirstTokenSamples int      `json:"first_token_samples"`
}

type StatisticsGroup struct {
	StatisticsTotals
	Platform string `json:"platform,omitempty"`
	Model    string `json:"model,omitempty"`
	Date     string `json:"date,omitempty"`
}

type hostAccountStatistics struct {
	Summary struct {
		Requests       *int64   `json:"total_requests"`
		Tokens         *int64   `json:"total_tokens"`
		StandardCost   *float64 `json:"total_standard_cost"`
		UserCost       *float64 `json:"total_user_cost"`
		AccountCost    *float64 `json:"total_cost"`
		UpstreamErrors *int64   `json:"total_upstream_errors"`
		AvgDurationMs  *float64 `json:"avg_duration_ms"`
		Today          *struct {
			Date string `json:"date"`
		} `json:"today"`
	} `json:"summary"`
	History []struct {
		Date           string   `json:"date"`
		Requests       *int64   `json:"requests"`
		Tokens         *int64   `json:"tokens"`
		Cost           *float64 `json:"cost"`
		ActualCost     *float64 `json:"actual_cost"`
		UserCost       *float64 `json:"user_cost"`
		UpstreamErrors *int64   `json:"upstream_errors"`
	} `json:"history"`
	Models []struct {
		StatisticsTotals
		Model string   `json:"model"`
		Cost  *float64 `json:"cost"`
	} `json:"models"`
}

type accountStatistics struct {
	row    StatisticsAccount
	today  string
	daily  map[string]StatisticsTotals
	models map[string]StatisticsTotals
}

const maxStatisticsAccounts = 100 // same bound as config.AccountIDs

// Statistics only accepts IDs supplied by the saved configuration, never an
// unrestricted host query. There is no background refresh or raw log export.
func (c *Client) Statistics(ctx context.Context, ids []int64, days int, now time.Time) (StatisticsReport, error) {
	if days != 1 && days != 7 && days != 30 {
		return StatisticsReport{}, errors.New("统计范围仅支持今日、近 7 天或近 30 天")
	}
	if len(ids) == 0 || len(ids) > maxStatisticsAccounts {
		return StatisticsReport{}, errors.New("统计需要 1 至 100 个已保存的监控账号")
	}
	var results []accountStatistics
	seen := make(map[int64]bool)
	for _, id := range ids {
		if id <= 0 {
			return StatisticsReport{}, errors.New("监控账号 ID 必须为正整数")
		}
		if !seen[id] {
			seen[id] = true
			results = append(results, accountStatistics{row: StatisticsAccount{AccountID: id}})
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	collect := func(read func(*accountStatistics)) {
		jobs := make(chan *accountStatistics, len(results))
		for i := range results {
			jobs <- &results[i]
		}
		close(jobs)
		var wg sync.WaitGroup
		for range min(4, len(results)) {
			wg.Go(func() {
				for result := range jobs {
					read(result)
				}
			})
		}
		wg.Wait()
	}
	// Optional log sampling must not consume the budget for other accounts'
	// summaries. Both passes share the same deadline and concurrency limit.
	collect(func(result *accountStatistics) {
		if ctx.Err() != nil {
			result.row.Error = "统计超时或已取消，未查询此账号"
		} else if err := c.readAccountStatistics(ctx, result, days, now); err != nil {
			result.row.Error = err.Error()
		}
	})
	collect(func(result *accountStatistics) {
		if result.row.Requests == nil || *result.row.Requests == 0 {
			return
		}
		if ctx.Err() != nil {
			result.row.SampleError = "统计超时或已取消，未采集首字样本"
		} else if err := c.sampleFirstTokens(ctx, result, now); err != nil {
			result.row.SampleError = err.Error()
		}
	})
	return buildStatisticsReport(results, days, now), nil
}

func (c *Client) readAccountStatistics(ctx context.Context, result *accountStatistics, days int, now time.Time) error {
	id := result.row.AccountID
	account, err := c.Account(ctx, id)
	if err != nil {
		return err
	}
	result.row.Name, result.row.Platform = account.Name, strings.TrimSpace(account.Platform)
	if len(result.row.Name) > 256 {
		result.row.Name = fmt.Sprintf("%.80s…", result.row.Name)
	}
	if result.row.Platform == "" || len(result.row.Platform) > 64 {
		result.row.Platform = "未知平台"
	}
	var data hostAccountStatistics
	query := url.Values{"days": {strconv.Itoa(days)}}
	if err := c.request(ctx, http.MethodGet, fmt.Sprintf("/admin/accounts/%d/stats", id), query, nil, &data); err != nil {
		return err
	}
	if !result.readHistory(data, days, now) {
		return errors.New("宿主账号汇总与每日明细缺失或不一致")
	}
	if !result.readModels(data) {
		result.row.DetailError = "宿主模型明细缺失、超限或与汇总不一致，已略过此账号的模型和缓存明细"
	}
	result.row.Complete = result.row.DetailError == ""
	return nil
}

type statisticsDates struct{ first, last string }

func (span *statisticsDates) include(date string) {
	if span.first == "" || date < span.first {
		span.first = date
	}
	span.last = max(span.last, date)
}

func (span statisticsDates) exceeds(days int) bool {
	if span.first == "" {
		return false
	}
	start, _ := time.Parse(time.DateOnly, span.first)
	return span.last >= start.AddDate(0, 0, days).Format(time.DateOnly)
}

func (r *accountStatistics) readHistory(data hostAccountStatistics, days int, now time.Time) bool {
	s := data.Summary
	total := StatisticsTotals{Requests: s.Requests, TotalTokens: s.Tokens, TotalCost: s.StandardCost,
		ActualCost: s.UserCost, AccountCost: s.AccountCost, UpstreamErrors: s.UpstreamErrors}
	if !total.valid() || data.History == nil || len(data.History) > days {
		return false
	}
	// A host can be up to one calendar date ahead of or behind UTC. Its
	// summary.today is absent when there was no usage today.
	utcDay := now.UTC().Truncate(24 * time.Hour)
	earliest, latest := utcDay.AddDate(0, 0, -days), utcDay.AddDate(0, 0, 1)
	if s.Today != nil {
		today, err := time.Parse(time.DateOnly, s.Today.Date)
		if err != nil || today.Before(utcDay.AddDate(0, 0, -1)) || today.After(latest) {
			return false
		}
		earliest, latest = today.AddDate(0, 0, 1-days), today
		r.today = s.Today.Date
	}
	r.daily = make(map[string]StatisticsTotals)
	var combined StatisticsTotals
	var dates statisticsDates
	for _, h := range data.History {
		date, err := time.Parse(time.DateOnly, h.Date)
		if err != nil || date.Before(earliest) || date.After(latest) || r.daily[h.Date].Requests != nil {
			return false
		}
		day := StatisticsTotals{Requests: h.Requests, TotalTokens: h.Tokens, TotalCost: h.Cost,
			ActualCost: h.UserCost, AccountCost: h.ActualCost, UpstreamErrors: h.UpstreamErrors}
		if !day.valid() || (s.UpstreamErrors == nil) != (day.UpstreamErrors == nil) {
			return false
		}
		r.daily[h.Date] = day
		combined = combined.plus(day)
		dates.include(h.Date)
	}
	if dates.exceeds(days) {
		return false
	}
	if days == 1 && dates.first != "" {
		r.today = dates.first
	}
	if s.Today != nil && r.daily[r.today].Requests == nil {
		return false
	}
	if !total.matches(combined) || (s.UpstreamErrors != nil && *s.UpstreamErrors != valueOrZero(combined.UpstreamErrors)) {
		return false
	}
	r.row.StatisticsTotals = total
	if *total.Requests > 0 && s.AvgDurationMs != nil && *s.AvgDurationMs > 0 {
		r.row.AvgDurationMs = s.AvgDurationMs
	}
	return true
}

func (r *accountStatistics) readModels(data hostAccountStatistics) bool {
	if len(data.Models) > 1000 {
		return false
	}
	models := make(map[string]StatisticsTotals)
	var combined StatisticsTotals
	for _, m := range data.Models {
		item := m.StatisticsTotals
		item.TotalCost, item.UpstreamErrors = m.Cost, nil
		if !item.valid() || !item.validTokens() || len(m.Model) > 256 {
			return false
		}
		item.setCacheRatio()
		model := strings.TrimSpace(m.Model)
		if model == "" {
			model = "未标明模型"
		}
		models[model] = models[model].plus(item)
		combined = combined.plus(item)
		if !combined.valid() {
			return false
		}
	}
	// The host may return an empty model list on a failed secondary SQL
	// query, or new requests may arrive between its two aggregations.
	if !r.row.matches(combined) {
		return false
	}
	r.models = models
	if combined.Requests == nil {
		combined.InputTokens, combined.OutputTokens = new(int64), new(int64)
		combined.CacheCreationTokens, combined.CacheReadTokens = new(int64), new(int64)
	}
	r.row.InputTokens, r.row.OutputTokens = combined.InputTokens, combined.OutputTokens
	r.row.CacheCreationTokens, r.row.CacheReadTokens = combined.CacheCreationTokens, combined.CacheReadTokens
	r.row.setCacheRatio()
	return true
}

func (t StatisticsTotals) valid() bool {
	for _, v := range []*int64{t.Requests, t.TotalTokens} {
		if v == nil || *v < 0 || *v > math.MaxInt64/maxStatisticsAccounts {
			return false
		}
	}
	for _, v := range []*float64{t.TotalCost, t.ActualCost, t.AccountCost} {
		if v == nil || !validNumber(*v) || *v > math.MaxFloat64/maxStatisticsAccounts {
			return false
		}
	}
	return t.UpstreamErrors == nil || (*t.UpstreamErrors >= 0 && *t.UpstreamErrors <= math.MaxInt64/maxStatisticsAccounts)
}

func (t StatisticsTotals) validTokens() bool {
	remaining := *t.TotalTokens
	for _, v := range []*int64{t.InputTokens, t.OutputTokens, t.CacheCreationTokens, t.CacheReadTokens} {
		if v == nil || *v < 0 || *v > remaining {
			return false
		}
		remaining -= *v
	}
	return remaining == 0
}

func valueOrZero[T int64 | float64](v *T) T {
	if v == nil {
		return 0
	}
	return *v
}

func (t StatisticsTotals) matches(sum StatisticsTotals) bool {
	closeCost := func(a, b *float64) bool {
		return math.Abs(*a-valueOrZero(b)) <= 1e-9*math.Max(1, *a)
	}
	return *t.Requests == valueOrZero(sum.Requests) && *t.TotalTokens == valueOrZero(sum.TotalTokens) &&
		closeCost(t.TotalCost, sum.TotalCost) && closeCost(t.ActualCost, sum.ActualCost) && closeCost(t.AccountCost, sum.AccountCost)
}

func statisticsSum[T int64 | float64](a, b *T) *T {
	if a == nil || b == nil {
		return nil
	}
	n := *a + *b
	return &n
}

func (t StatisticsTotals) plus(b StatisticsTotals) StatisticsTotals {
	if t.Requests == nil {
		return b
	}
	t.Requests, t.TotalTokens = statisticsSum(t.Requests, b.Requests), statisticsSum(t.TotalTokens, b.TotalTokens)
	t.InputTokens, t.OutputTokens = statisticsSum(t.InputTokens, b.InputTokens), statisticsSum(t.OutputTokens, b.OutputTokens)
	t.CacheCreationTokens = statisticsSum(t.CacheCreationTokens, b.CacheCreationTokens)
	t.CacheReadTokens = statisticsSum(t.CacheReadTokens, b.CacheReadTokens)
	t.TotalCost, t.ActualCost = statisticsSum(t.TotalCost, b.TotalCost), statisticsSum(t.ActualCost, b.ActualCost)
	t.AccountCost, t.UpstreamErrors = statisticsSum(t.AccountCost, b.AccountCost), statisticsSum(t.UpstreamErrors, b.UpstreamErrors)
	t.setCacheRatio()
	return t
}

func (t *StatisticsTotals) setCacheRatio() {
	t.CacheRatio = nil
	if t.InputTokens != nil && t.CacheCreationTokens != nil && t.CacheReadTokens != nil {
		if input := *t.InputTokens + *t.CacheCreationTokens + *t.CacheReadTokens; input > 0 {
			ratio := float64(*t.CacheReadTokens) / float64(input)
			t.CacheRatio = &ratio
		}
	}
}

// Sample at most one account-filtered page. Do not use these rows for cost,
// token or failure totals. Omitting timezone asks the host to use its own zone.
func (c *Client) sampleFirstTokens(ctx context.Context, result *accountStatistics, now time.Time) error {
	var first, last string
	for date, day := range result.daily {
		if *day.Requests > 0 {
			if first == "" || date < first {
				first = date
			}
			last = max(last, date)
		}
	}
	const pageSize = 50
	id := result.row.AccountID
	query := url.Values{"account_id": {strconv.FormatInt(id, 10)}, "page": {"1"}, "page_size": {strconv.Itoa(pageSize)},
		"start_date": {first}, "end_date": {last}, "sort_by": {"created_at"}, "sort_order": {"desc"}}
	var data struct {
		Items []Usage `json:"items"`
		Page  *int    `json:"page"`
	}
	if err := c.request(ctx, http.MethodGet, "/admin/usage", query, nil, &data); err != nil {
		return err
	}
	if data.Items == nil || len(data.Items) > pageSize || (data.Page != nil && *data.Page != 1) {
		return errors.New("首字样本分页不兼容")
	}
	start, _ := time.Parse(time.DateOnly, first)
	end, _ := time.Parse(time.DateOnly, last)
	// The API timestamps may be serialized in UTC. Reject even the widest
	// possible server-zone interpretation of out-of-period rows.
	start = start.Add(-14 * time.Hour)
	end = end.Add(36 * time.Hour)
	seen := make(map[int64]bool)
	var sum float64
	count := 0
	for _, u := range data.Items {
		if u.AccountID != id || u.ID <= 0 || seen[u.ID] || u.CreatedAt.Before(start) || !u.CreatedAt.Before(end) {
			return errors.New("首字样本账号或日期不符、重复或缺失")
		}
		seen[u.ID] = true
		if u.CreatedAt.After(now) || u.FirstTokenMs == nil || *u.FirstTokenMs < 0 {
			continue
		}
		sum += float64(*u.FirstTokenMs)
		count++
	}
	if count > 0 {
		avg := sum / float64(count)
		result.row.AvgFirstTokenMs, result.row.FirstTokenSamples = &avg, count
	}
	return nil
}

func buildStatisticsReport(results []accountStatistics, days int, now time.Time) StatisticsReport {
	report := StatisticsReport{Days: days, GeneratedAt: now, Timezone: "宿主时区", Complete: true,
		TotalAccounts: len(results), Platforms: []StatisticsGroup{}, Models: []StatisticsGroup{}, Daily: []StatisticsGroup{}, Warnings: []string{}}
	// Calls can straddle midnight. Never merge two different host days into
	// a single window or quietly add a day to the selected date range.
	var dates statisticsDates
	for _, result := range results {
		if result.row.Error == "" {
			report.EndDate = max(report.EndDate, result.today)
			for date := range result.daily {
				dates.include(date)
			}
		}
	}
	// Error-only days appear in history without setting summary.today.
	// Without an anchor, neither side of a split window can be trusted.
	mixedWindows := report.EndDate == "" && dates.exceeds(days)
	end, _ := time.Parse(time.DateOnly, report.EndDate)
	if report.EndDate != "" {
		report.StartDate = end.AddDate(0, 0, 1-days).Format(time.DateOnly)
	}
	platforms, models, daily := map[string]StatisticsTotals{}, map[string]StatisticsTotals{}, map[string]StatisticsTotals{}
	var missingDetails, missingSamples, missingErrors bool
	for _, result := range results {
		row := result.row
		outsideWindow := mixedWindows
		if row.Error == "" && report.EndDate != "" {
			for date := range result.daily {
				if date < report.StartDate || date > report.EndDate || (result.today != "" && result.today != report.EndDate) {
					outsideWindow = true
					break
				}
			}
		}
		if row.Error == "" && outsideWindow {
			row = StatisticsAccount{AccountID: row.AccountID, Name: row.Name, Platform: row.Platform, Error: "宿主统计日期不一致，请重新查询"}
		}
		report.Accounts = append(report.Accounts, row)
		if !row.Complete {
			report.Complete = false
		}
		if row.Error != "" {
			continue
		}
		report.CoveredAccounts++
		missingDetails = missingDetails || row.DetailError != ""
		missingSamples = missingSamples || row.SampleError != ""
		missingErrors = missingErrors || row.UpstreamErrors == nil
		report.Summary = report.Summary.plus(row.StatisticsTotals)
		platforms[row.Platform] = platforms[row.Platform].plus(row.StatisticsTotals)
		for name, v := range result.models {
			models[name] = models[name].plus(v)
		}
		for date, v := range result.daily {
			daily[date] = daily[date].plus(v)
		}
	}
	if report.EndDate != "" {
		for i := 0; i < days; i++ {
			date := end.AddDate(0, 0, -i).Format(time.DateOnly)
			if _, ok := daily[date]; !ok {
				daily[date] = StatisticsTotals{Requests: new(int64), TotalTokens: new(int64), TotalCost: new(float64),
					ActualCost: new(float64), AccountCost: new(float64), UpstreamErrors: new(int64)}
			}
		}
	}
	for platform, v := range platforms {
		report.Platforms = append(report.Platforms, StatisticsGroup{Platform: platform, StatisticsTotals: v})
	}
	report.setModels(models)
	for date, v := range daily {
		if missingErrors {
			v.UpstreamErrors = nil
		}
		report.Daily = append(report.Daily, StatisticsGroup{Date: date, StatisticsTotals: v})
	}
	sort.Slice(report.Platforms, func(i, j int) bool { return report.Platforms[i].Platform < report.Platforms[j].Platform })
	sort.Slice(report.Daily, func(i, j int) bool { return report.Daily[i].Date < report.Daily[j].Date })
	if mixedWindows {
		report.Warnings = append(report.Warnings, "宿主返回的跨账号日期跨度超过所选天数，已停止汇总，请重新查询。")
	} else if report.CoveredAccounts < report.TotalAccounts {
		report.Warnings = append(report.Warnings, "部分账号未取得有效汇总，仅统计已覆盖账号，详情见账号列表。")
	}
	if missingDetails {
		report.Warnings = append(report.Warnings, "部分账号的模型明细不完整，已省略相应明细和受影响的缓存汇总。")
	}
	if missingSamples {
		report.Warnings = append(report.Warnings, "部分账号无法读取首字样本，费用及请求汇总不受影响。")
	}
	if missingErrors {
		report.Warnings = append(report.Warnings, "部分账号缺少宿主上游错误数据，未将缺失值计为零。")
	}
	return report
}

// Keep the host's Health response bounded without discarding the long tail.
func (report *StatisticsReport) setModels(models map[string]StatisticsTotals) {
	const keep = 100
	report.ModelCount = len(models)
	names := make([]string, 0, len(models))
	for name := range models {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		a, b := *models[names[i]].Requests, *models[names[j]].Requests
		if a != b {
			return a > b
		}
		return names[i] < names[j]
	})
	var other StatisticsTotals
	for i, name := range names {
		if i < keep {
			report.Models = append(report.Models, StatisticsGroup{Model: name, StatisticsTotals: models[name]})
		} else {
			other = other.plus(models[name])
		}
	}
	if len(names) > keep {
		report.Models = append(report.Models, StatisticsGroup{Model: fmt.Sprintf("其他 %d 个模型合计", len(names)-keep), StatisticsTotals: other})
		report.Warnings = append(report.Warnings, "模型按请求量展示前 100 个，其余合并为一行，汇总包含所有已核对的模型。")
	}
}
