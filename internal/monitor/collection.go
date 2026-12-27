package monitor

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"

	"sub2api.local/cache-manager/internal/adminapi"
	"sub2api.local/cache-manager/internal/config"
)

const maxConcurrentReads = 4

// Each job owns one result slot. Expired jobs still mark their slot as skipped.
func parallelReads(n int, read func(int)) {
	if n == 1 {
		read(0)
		return
	}
	jobs := make(chan int)
	var workers sync.WaitGroup
	for range min(n, maxConcurrentReads) {
		workers.Go(func() {
			for i := range jobs {
				read(i)
			}
		})
	}
	for i := range n {
		jobs <- i
	}
	close(jobs)
	workers.Wait()
}

// A worker can finish on its own timer before the round's timer callback
// runs, even when their deadlines coincide. Never dispatch past that cutoff.
func readBudgetError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	return nil
}

type accountRead struct {
	account adminapi.Account
	elapsed time.Duration
	err     error
	skipped bool
}

func readAccounts(ctx context.Context, source API, ids []int64, budget time.Duration) []accountRead {
	reads := make([]accountRead, len(ids))
	parallelReads(len(ids), func(i int) {
		out := &reads[i]
		if err := readBudgetError(ctx); err != nil {
			out.err, out.skipped = err, true
			return
		}
		started := time.Now()
		accountCtx, cancel := context.WithTimeout(ctx, budget)
		defer cancel()
		out.account, out.err = source.Account(accountCtx, ids[i])
		out.elapsed = time.Since(started)
		if err := readBudgetError(accountCtx); err != nil {
			out.err = err
		}
	})
	return reads
}

func collectUsage(readCtx context.Context, api API, store Store, ledger *Ledger, ledgerOK bool,
	c config.Config, item *managedAccount, now time.Time, accountBudget time.Duration) {
	accountStarted := time.Now()
	row := &item.row
	if readBudgetError(readCtx) != nil {
		row.SampleState, row.Error = "skipped", joinError(row.Error, "整轮采集时间已用完")
		return
	}
	accountCtx, stopAccount := context.WithTimeout(readCtx, accountBudget-item.collectionElapsed)
	since := ledger.SamplingSince
	record := ledger.Records[strconv.FormatInt(item.account.ID, 10)]
	rule := config.NormalizeRule(c.GroupRule(item.account.Platform, item.setting.Group))
	if record != nil && record.SampleSince != nil {
		if since.IsZero() || record.SampleSince.After(since) {
			since = *record.SampleSince
		}
	}
	policyChanged := record != nil && (record.Group != item.setting.Group || record.Platform != item.account.Platform ||
		policyDiffersForHealth(record.Policy, rule))
	if policyChanged {
		since = now // A changed policy starts a fresh window; retain session history.
	}
	if ledgerOK {
		item.history = readQualityHistory(accountCtx, store, c, row, ledger.SamplingSince)
		if record != nil && policyChanged && record.Group != item.setting.Group && item.history != nil {
			item.history.History = nil
			item.history.LastSample = ""
			item.recordResetHistory = true
		}
		if record != nil && record.QualityScope == accountQualityScope && !policyChanged && item.history != nil {
			var pages int
			item.priorQualityWindows, item.priorQualityPending, pages = retryPriorQualityHistory(accountCtx, api, row, record, rule, item.history)
			item.usagePages += pages
		}
	}
	// Avoid stopping at a dispatch-only cursor: missing diagnostic history
	// still needs the older pages. A saved history cursor is safe for both.
	anchor := legacyQualityAnchor(record)
	if item.history != nil {
		anchor = latestSample(anchor, item.history.LastSample)
	}
	if record != nil && record.QualityHistoryRetry != nil {
		anchor = latestSample(anchor, record.QualityHistoryRetry.Through)
	}
	var w adminapi.Window
	readErr := readBudgetError(accountCtx)
	if readErr == nil {
		w, readErr = api.RecentUsageSince(accountCtx, item.account.ID, since, now, rule.MinInputTokens, anchor)
	}
	timedOut := errors.Is(readBudgetError(accountCtx), context.DeadlineExceeded) || errors.Is(readErr, context.DeadlineExceeded)
	if timedOut {
		item.priorQualityWindows = nil
		w = adminapi.Window{PagesRead: w.PagesRead}
		readErr = context.DeadlineExceeded
	}
	stopAccount()
	item.usagePages += w.PagesRead
	item.collectionElapsed += time.Since(accountStarted)
	row.Requests, row.InputTokens, row.CacheCreationTokens, row.CacheReadTokens =
		w.Requests, w.InputTokens, w.CacheCreationTokens, w.CacheReadTokens
	if row.AccountRate == nil && w.AccountRate != nil {
		row.AccountRate = w.AccountRate
	}
	row.Complete, row.CacheRatio = readErr == nil && w.Complete, w.CacheRatio
	row.AverageFirstTokenMs, row.FirstTokenSamples = w.AverageFirstTokenMs, w.FirstTokenSamples
	row.MinInputTokens, row.ExcludedSmallRequests, row.ExcludedUnknownRequests =
		w.MinInputTokens, w.ExcludedSmallRequests, w.ExcludedUnknownRequests
	row.FirstTokenLimitReached = w.FirstTokenLimitReached
	row.SampleKey, row.SampleEndKey, row.FirstTokenSampleKey = w.SampleKey, w.SampleEndKey, w.FirstTokenSampleKey
	if readErr == nil && item.history != nil {
		w.SealQuality(since, anchor, qualityWindowMaxAge(rule))
		if w.QualityCurrent != nil && !w.QualityCurrent.WindowKnown && record != nil &&
			record.QualityScope == accountQualityScope && record.LastQualityWindow != "" {
			// A failed history write can leave its cursor behind the scan cap.
			// The actions ledger still identifies a safe window boundary.
			w.SealQuality(since, record.LastQualityWindow, qualityWindowMaxAge(rule))
			if w.QualityCurrent.WindowKnown {
				needed := qualityHistoryLimit - len(w.QualityWindows)
				predecessors := w.QualityPredecessors(since, record.LastQualityWindow, needed, qualityWindowMaxAge(rule))
				item.priorQualityWindows = append(item.priorQualityWindows, predecessors...)
				if len(predecessors) < needed {
					row.Error = joinError(row.Error, "采集上限内无法补齐先前质量窗口历史")
				}
			}
		}
		row.quality, item.qualityWindows = w.QualityCurrent, w.QualityWindows
	}
	row.QualityScanLimitReached = w.QualityScanLimitReached
	row.UsageErrors = w.UsageErrors
	if current := row.quality; current != nil && current.WindowKnown {
		row.OutputTokens, row.TotalCost, row.ActualCost = current.OutputTokens, current.TotalCost, current.ActualCost
		row.TotalTokens = current.InputTokens + current.OutputTokens + current.CacheCreationTokens + current.CacheReadTokens
		if current.DurationSamples > 0 {
			average := float64(current.DurationMs) / float64(current.DurationSamples)
			row.AverageDurationMs = &average
		}
	}
	if readErr != nil {
		row.SampleState = "failed"
		if timedOut {
			row.SampleState, readErr = "timeout", errors.New("账号用量采集超时")
		}
		row.Error = joinError(row.Error, readErr.Error())
	} else if row.quality == nil || !row.quality.WindowKnown {
		row.SampleState = "unconfirmed"
	} else if row.quality.Requests == 0 {
		row.SampleState = "no_samples"
	} else {
		row.SampleState = "collecting"
	}
}
