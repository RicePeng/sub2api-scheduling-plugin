package monitor

import (
	"fmt"
	"math"
	"sort"
	"time"

	"sub2api.local/cache-manager/internal/config"
)

func completeMetrics(row *AccountStatus) bool {
	return row.Complete && row.Error == "" && row.SampleState != "unconfirmed" &&
		row.Requests == config.QualityWindowRequests && row.FirstTokenSamples == config.QualityWindowRequests &&
		row.CacheRatio != nil && row.AverageFirstTokenMs != nil
}

// Use the last evaluated, non-overlapping window for stability. A poll with
// no new calls must not lose its score or advance the quality streak.
func schedulingScore(item *managedAccount) *float64 {
	row, r := &item.row, item.record
	if !completeMetrics(row) || row.EffectiveRate == nil || r.GoodWindows == 0 ||
		r.LastQualifiedRequests < qualityGradeMinimumRequests || r.LastQualifiedRequests > config.QualityWindowRequests {
		return nil
	}
	stability := float64(r.LastQualifiedRequests) / config.QualityWindowRequests
	score := *row.CacheRatio*35 + 25/(1+*row.AverageFirstTokenMs/1000) + 20/(1+*row.EffectiveRate) + 20*stability
	score = math.Round(score*100) / 100
	return &score
}

func betterPreferred(a, b *managedAccount) bool {
	if a.row.SchedulingScore != nil {
		if *a.row.SchedulingScore != *b.row.SchedulingScore {
			return *a.row.SchedulingScore > *b.row.SchedulingScore
		}
	} else if *a.row.EffectiveRate != *b.row.EffectiveRate {
		return *a.row.EffectiveRate < *b.row.EffectiveRate
	}
	return a.account.ID < b.account.ID
}

// A still-desired open can be retried by syncSchedule. Do not convert a
// pending close, priority change or a one-off fallback into a regular open.
func mayPlanOpen(r *ActionRecord) bool {
	return r.PendingField == "" || (r.PendingField == "schedulable" && r.PendingSchedulable && !r.FallbackPending)
}

// Debounce replacement only. Losing eligibility immediately releases the
// incumbent, even when a challenger has not yet won enough polls.
func preferredAccounts(c config.Config, items []*managedAccount, unknown map[string]bool) map[string]*managedAccount {
	byPlatform := map[string][]*managedAccount{}
	for _, item := range items {
		p, r := item.account.Platform, item.record
		if r == nil || item.setting.Group != "excellent" {
			continue
		}
		if unknown[p] || unknown["*"] || !item.readOK {
			r.LeadRounds = 0
			continue
		}
		qualified := item.eligible && !item.candidate && item.row.EffectiveRate != nil && mayPlanOpen(r)
		if qualified && c.Scheduling(p).Strategy == "score" {
			item.row.SchedulingScore = schedulingScore(item)
			qualified = item.row.SchedulingScore != nil
			if !qualified {
				item.row.Reason = joinError(item.row.Reason, "缺少完整合格窗口或有效指标，暂不评分")
			}
		} else if qualified {
			qualified = r.Policy.ExclusiveRateBelow > 0 && *item.row.EffectiveRate < r.Policy.ExclusiveRateBelow
			if qualified {
				if reason := exclusiveExitReason(r.Policy, item); reason != "" {
					item.row.Reason = joinError(item.row.Reason, reason)
					qualified = false
				}
			}
		}
		if qualified {
			byPlatform[p] = append(byPlatform[p], item)
		} else {
			r.Preferred, r.LeadRounds = false, 0
		}
	}
	winners := map[string]*managedAccount{}
	for p, group := range byPlatform {
		best := group[0]
		var incumbent *managedAccount
		for _, item := range group {
			if betterPreferred(item, best) {
				best = item
			}
			if item.record.Preferred && item.account.Schedulable {
				incumbent = item
			}
		}
		rounds := c.Scheduling(p).SwitchRounds
		winner := best
		if incumbent != nil && incumbent != best && best.record.LeadRounds+1 < rounds {
			winner = incumbent
			best.record.LeadRounds++
			best.row.Reason = joinError(best.row.Reason, fmt.Sprintf("连续领先 %d/%d 轮，暂时保留账号 #%d",
				best.record.LeadRounds, rounds, incumbent.account.ID))
		}
		for _, item := range group {
			item.record.Preferred = item == winner
			if item != best || winner == best {
				item.record.LeadRounds = 0
			}
		}
		if score := winner.row.SchedulingScore; score != nil {
			winner.row.Reason = joinError(winner.row.Reason, fmt.Sprintf("优先组按综合评分选中，当前 %.2f 分", *score))
		} else if c.Scheduling(p).MinimumAvailable > 1 {
			winner.row.Reason = joinError(winner.row.Reason, fmt.Sprintf("优先组低倍率主选，采用倍率 %.4g×", *winner.row.EffectiveRate))
		} else {
			winner.row.Reason = joinError(winner.row.Reason, fmt.Sprintf("优先组低倍率独占，采用倍率 %.4g×", *winner.row.EffectiveRate))
		}
		winners[p] = winner
	}
	return winners
}

// A floor can only add ordinary accounts which passed the same safety gates
// as a normal winner. A recovery trial is never counted as stable capacity.
func fillMinimumAvailable(c config.Config, items []*managedAccount, unknown map[string]bool, now time.Time) {
	// This counts intended slots only. The write phase confirms every open
	// before it can close an existing service account on the same platform.
	planned := map[string]int{}
	waiting := map[string][]*managedAccount{}
	for _, item := range items {
		p := item.account.Platform
		if c.Scheduling(p).MinimumAvailable <= 1 || unknown[p] || unknown["*"] || !item.eligible || item.candidate ||
			!selectedCallAccount(item) || !item.account.Active(now) || !mayPlanOpen(item.record) ||
			item.record.BadWindows > 0 || item.row.Error != "" || item.row.SampleState == "unconfirmed" {
			continue
		}
		if item.schedulable {
			planned[p]++
		} else {
			waiting[p] = append(waiting[p], item)
		}
	}
	for p, group := range waiting {
		minimum := c.Scheduling(p).MinimumAvailable
		if planned[p] >= minimum {
			continue
		}
		sort.Slice(group, func(i, j int) bool {
			a, b := group[i], group[j]
			if a.setting.Group != b.setting.Group {
				return groupRank(a.setting.Group) < groupRank(b.setting.Group)
			}
			if a.row.SchedulingScore != nil && b.row.SchedulingScore != nil && *a.row.SchedulingScore != *b.row.SchedulingScore {
				return *a.row.SchedulingScore > *b.row.SchedulingScore
			}
			if (a.row.SchedulingScore != nil) != (b.row.SchedulingScore != nil) {
				return a.row.SchedulingScore != nil
			}
			if a.account.Schedulable != b.account.Schedulable {
				return a.account.Schedulable
			}
			return a.account.ID < b.account.ID
		})
		for _, item := range group {
			if planned[p] >= minimum {
				break
			}
			planned[p]++
			item.schedulable = true
			item.row.State = "capacity_fill"
			item.row.Reason = fmt.Sprintf("按组序补足平台最低可用账号数，计划 %d/%d", planned[p], minimum)
		}
	}
}
