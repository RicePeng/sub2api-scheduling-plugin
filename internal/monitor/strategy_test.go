package monitor

import (
	"context"
	"strings"
	"testing"
	"time"

	"sub2api.local/cache-manager/internal/adminapi"
	"sub2api.local/cache-manager/internal/config"
)

func strategyUsage(at time.Time, ratio float64, ms int64) adminapi.Window {
	window := qualityWindow(at, 1, "m", "stream", ratio)
	setWindowTTFT(&window, ms, config.QualityWindowRequests)
	return adminapi.Window{Complete: true, Requests: window.Requests, CacheRatio: window.CacheRatio,
		AverageFirstTokenMs: window.AverageFirstTokenMs, FirstTokenSamples: window.FirstTokenSamples,
		QualityWindows: []adminapi.QualityWindow{window}, QualityCurrent: &adminapi.QualityWindow{WindowKnown: true}}
}

func TestStrategyScoreRequiresMetricsAndUsesLastEvaluatedWindow(t *testing.T) {
	e, c, api, store, now := setup(t, account(7, "openai", "apikey", 5, true), account(8, "openai", "apikey", 5, true))
	c.AccountSettings[0].Group, c.AccountSettings[1].Group = "excellent", "excellent"
	c.AccountSettings[0].FixedRate = ptr(.01)
	c.PlatformScheduling = map[string]config.SchedulingPolicy{"openai": {Strategy: "score"}}
	if err := e.Apply(c); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	e.Cycle(ctx, now)
	if !api.accounts[7].Schedulable || !api.accounts[8].Schedulable || snapshotAccount(t, e, 7).SchedulingScore != nil {
		t.Fatal("incomplete samples should fall back to ordinary group routing without a score")
	}
	at := now.Add(time.Minute)
	api.usage[7], api.usage[8] = strategyUsage(at, .85, 3000), strategyUsage(at, .95, 500)
	e.Cycle(ctx, at)
	first, second := snapshotAccount(t, e, 7), snapshotAccount(t, e, 8)
	if first.State != "score_wait" || first.Schedulable || !second.Schedulable ||
		first.SchedulingScore == nil || second.SchedulingScore == nil || *second.SchedulingScore != 88.10 {
		t.Fatalf("scoring ignored quality, price or latency: first=%+v second=%+v", first, second)
	}
	// Nothing new was sealed. Rolling metrics alone must not invent stability,
	// but a previous confirmed window must still be usable after a restart.
	for _, id := range []int64{7, 8} {
		w := api.usage[id]
		w.QualityWindows = nil
		api.usage[id] = w
	}
	e = restartMonitor(t, e, c, store, at)
	e.Cycle(ctx, at.Add(time.Minute))
	score := snapshotAccount(t, e, 8).SchedulingScore
	if score == nil || *score != *second.SchedulingScore || ledgerOf(t, store).Records["8"].GoodWindows != 1 {
		t.Fatal("a poll without a fresh complete window changed stability")
	}
	ledger := ledgerOf(t, store)
	ledger.Records["8"].LastQualifiedRequests = 0
	if err := save(ctx, store, &ledger); err != nil {
		t.Fatal(err)
	}
	e.Cycle(ctx, at.Add(2*time.Minute))
	if snapshotAccount(t, e, 8).SchedulingScore != nil || !api.accounts[7].Schedulable {
		t.Fatal("a legacy record without a stability count received a score")
	}
}

func TestStrategySwitchRequiresConsecutiveLeadsAndReleasesFailedWinner(t *testing.T) {
	e, c, api, store, now := setup(t, account(7, "openai", "apikey", 5, true), account(8, "openai", "apikey", 5, true))
	c.AccountSettings[0].Group, c.AccountSettings[1].Group = "excellent", "excellent"
	c.AccountSettings[0].FixedRate, c.AccountSettings[1].FixedRate = ptr(.02), ptr(.03)
	c.PlatformScheduling = map[string]config.SchedulingPolicy{"openai": {SwitchRounds: 2}}
	api.usage[7], api.usage[8] = strategyUsage(now, .95, 500), strategyUsage(now, .95, 500)
	poll := func(round int, rate float64, winner int64) {
		t.Helper()
		c.AccountSettings[1].FixedRate = ptr(rate)
		if err := e.Apply(c); err != nil {
			t.Fatal(err)
		}
		e.Cycle(context.Background(), now.Add(time.Duration(round)*time.Minute))
		if api.accounts[7].Schedulable != (winner == 7) || api.accounts[8].Schedulable != (winner == 8) {
			t.Fatalf("round %d wanted #%d, got %+v", round, winner, e.Snapshot().Accounts)
		}
	}
	poll(0, .03, 7)
	poll(1, .01, 7)
	if !strings.Contains(snapshotAccount(t, e, 8).Reason, "1/2") {
		t.Fatal("waiting challenger does not explain the switch delay")
	}
	api.accountErrors = map[int64]error{8: context.DeadlineExceeded}
	e.Cycle(context.Background(), now.Add(2*time.Minute))
	if ledgerOf(t, store).Records["8"].LeadRounds != 0 || !api.accounts[7].Schedulable || api.accounts[8].Schedulable {
		t.Fatal("a missing identity did not interrupt the streak and preserve host settings")
	}
	delete(api.accountErrors, 8)
	poll(3, .01, 7)
	poll(4, .03, 7)
	poll(5, .01, 7)
	e = restartMonitor(t, e, c, store, now.Add(5*time.Minute))
	poll(6, .01, 8)
	api.usage[8] = strategyUsage(now.Add(7*time.Minute), .72, 500)
	poll(7, .01, 7)
}

func TestStrategyPreviewProjectsScoreAndCapacityWithoutWriting(t *testing.T) {
	e, c, api, _, now := setup(t, account(7, "openai", "apikey", 6, true),
		account(8, "openai", "apikey", 6, true), account(9, "openai", "apikey", 6, true))
	for i := range c.AccountSettings {
		c.AccountSettings[i].Group = "excellent"
	}
	c.PlatformScheduling = map[string]config.SchedulingPolicy{"openai": {Strategy: "score", MinimumAvailable: 2}}
	c.AutomationEnabled = false
	if err := e.Apply(c); err != nil {
		t.Fatal(err)
	}
	c.PreviewMode = true
	api.usage[7], api.usage[8], api.usage[9] = strategyUsage(now, .9, 700), strategyUsage(now, .95, 500), strategyUsage(now, .85, 900)
	if err := e.Apply(c); err != nil {
		t.Fatal(err)
	}
	e.Cycle(context.Background(), now)
	actions := e.Snapshot().PreviewActions
	if len(actions) != 1 || actions[0].AccountID != 9 || actions[0].Action != "close" ||
		snapshotAccount(t, e, 7).State != "capacity_fill" || snapshotAccount(t, e, 8).SchedulingScore == nil ||
		api.writes != 0 || !api.accounts[9].Schedulable {
		t.Fatalf("incorrect score and capacity preview: %+v", e.Snapshot())
	}
	c.AutomationEnabled, c.PreviewMode = true, false
	if err := e.Apply(c); err != nil {
		t.Fatal(err)
	}
	e.Cycle(context.Background(), now)
	if api.accounts[9].Schedulable || !api.accounts[7].Schedulable || !api.accounts[8].Schedulable || e.switches.winners["openai"] != 8 {
		t.Fatal("applied strategy differed from preview or identified a capacity peer as the winner")
	}
}

func TestStrategyMinimumFillsByGroupWithoutOverridingSafety(t *testing.T) {
	var accounts []adminapi.Account
	for id := int64(1); id <= 10; id++ {
		accounts = append(accounts, account(id, "openai", "apikey", 5, false))
	}
	e, c, api, _, now := setup(t, accounts...)
	groups := []string{"excellent", "reserve", "general", "good", "always_on", "temporary", "good", "good", "good", "good"}
	for i, group := range groups {
		c.AccountSettings[i].Group = group
		api.usage[int64(i+1)] = strategyUsage(now, .95, 500)
	}
	c.AccountSettings[6].MaintenanceUntil = now.Add(time.Hour).Unix()
	disabled := false
	c.AccountSettings[7].DesiredSchedulable = &disabled
	c.AccountSettings[8].FixedRate = ptr(2)
	rule := c.GroupRules["good"]
	rule.MaxRateMultiplier = 1
	c.GroupRules["good"] = rule
	fault := api.accounts[10]
	fault.Status = "error"
	api.accounts[10] = fault
	c.PlatformScheduling = map[string]config.SchedulingPolicy{"openai": {MinimumAvailable: 3}}
	if err := e.Apply(c); err != nil {
		t.Fatal(err)
	}
	e.Cycle(context.Background(), now)
	for id, a := range api.accounts {
		want := id == 1 || id == 3 || id == 4 || id == 5
		if a.Schedulable != want {
			t.Fatalf("wrong initial fill for #%d: %+v", id, snapshotAccount(t, e, id))
		}
	}
	if snapshotAccount(t, e, 4).State != "capacity_fill" || snapshotAccount(t, e, 7).State != "maintenance" {
		t.Fatal("missing capacity or maintenance decision")
	}
	c.PlatformScheduling["openai"] = config.SchedulingPolicy{MinimumAvailable: 10}
	if err := e.Apply(c); err != nil {
		t.Fatal(err)
	}
	e.Cycle(context.Background(), now.Add(time.Minute))
	for id, a := range api.accounts {
		if a.Schedulable != (id <= 5) {
			t.Fatalf("minimum overrode eligibility for #%d: %+v", id, snapshotAccount(t, e, id))
		}
	}
	e.Cycle(context.Background(), now.Add(time.Hour))
	if !api.accounts[7].Schedulable || snapshotAccount(t, e, 7).State != "capacity_fill" {
		t.Fatal("expired maintenance did not restore eligibility")
	}
}

func TestStrategyRecoveryRequiresFreshConsecutiveWindows(t *testing.T) {
	e, c, api, store, now := setup(t, account(7, "openai", "apikey", 5, true), account(8, "openai", "apikey", 6, false))
	c.AccountSettings[0].Group, c.AccountSettings[1].Group = "excellent", "good"
	c.PlatformScheduling = map[string]config.SchedulingPolicy{"openai": {RecoveryWindows: 3}}
	configureQuality(&c, "excellent", .8, 0)
	if err := e.Apply(c); err != nil {
		t.Fatal(err)
	}
	e.Cycle(context.Background(), now)
	for i := 1; i <= 2; i++ {
		at := now.Add(time.Duration(i) * time.Minute)
		qualityCycle(e, api, at, 7, qualityWindow(at, 20*i, "m", "stream", .2))
	}
	record := ledgerOf(t, store).Records["7"]
	if record.HoldUntil == nil || !api.accounts[8].Schedulable {
		t.Fatal("quality degradation did not activate the next group")
	}
	trialAt := record.HoldUntil.Add(time.Minute)
	c.AccountSettings[0].MaintenanceUntil, c.AccountSettings[0].Fallback = trialAt.Unix(), true
	if err := e.Apply(c); err != nil {
		t.Fatal(err)
	}
	e.Cycle(context.Background(), *record.HoldUntil)
	paused := ledgerOf(t, store).Records["7"]
	if api.accounts[7].Schedulable || paused.FailureCount != record.FailureCount || paused.FailureKind != "quality" {
		t.Fatal("maintenance cleared the failure or started recovery early")
	}
	api.usage[7] = adminapi.Window{}
	e.Cycle(context.Background(), trialAt)
	if !api.accounts[7].Schedulable || !api.accounts[8].Schedulable {
		t.Fatal("expiry did not start a trial alongside stable capacity")
	}
	for i, want := range []int{1, 0, 1, 2, 3} {
		at := trialAt.Add(time.Duration(i+1) * time.Minute)
		w := qualityWindow(at, 100+20*i, "m", "stream", .95)
		if i == 1 {
			setWindowTTFT(&w, 500, 19)
		}
		qualityCycle(e, api, at, 7, w)
		row := snapshotAccount(t, e, 7)
		if row.QualityGoodWindows != want || row.RecoveryTrial != (want < 3) || api.accounts[8].Schedulable != (want < 3) {
			t.Fatalf("recovery did not respect window %d (want %d/3): %+v", i, want, row)
		}
	}
}

func TestStrategyFrozenPlatformReplaysUnevaluatedRecoveryWindow(t *testing.T) {
	e, c, store, now, add, _ := setupHTTPQuality(t, .8, 0)
	c.PlatformScheduling = map[string]config.SchedulingPolicy{"openai": {RecoveryWindows: 2}}
	if err := e.Apply(c); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	ledger := ledgerOf(t, store)
	r := ledger.Records["7"]
	r.RecoveryTrial, r.FailureKind, r.RecoveryStartedAt, r.SampleSince = true, "quality", &now, &now
	if err := save(ctx, store, &ledger); err != nil {
		t.Fatal(err)
	}
	first := now.Add(time.Minute)
	add(20, first, "healthy", "m", "stream")
	e.Cycle(ctx, first)
	confirmed := ledgerOf(t, store).Records["7"]
	if confirmed.GoodWindows != 1 || !confirmed.RecoveryTrial {
		t.Fatal("first confirmed window did not keep the trial open")
	}
	// The local host fixture only serves #7. Reading #8 freezes this platform
	// while #7's new window is available to the real usage scanner.
	frozen := c
	frozen.AccountIDs = append(frozen.AccountIDs, 8)
	frozen.AccountSettings = append(frozen.AccountSettings, config.AccountSetting{
		AccountID: 8, Platform: "openai", Group: "good", RateMode: "fixed", FixedRate: ptr(.1)})
	if err := e.Apply(frozen); err != nil {
		t.Fatal(err)
	}
	second := first.Add(time.Minute)
	add(20, second, "unknown-ttft", "m", "stream")
	e.Cycle(ctx, second)
	row := snapshotAccount(t, e, 7)
	history := readQualityHistory(ctx, store, c, &row, now)
	if snapshotAccount(t, e, 8).ReadOK || row.State != "recovering" || history == nil || history.LastSample != confirmed.LastQualityWindow {
		t.Fatal("frozen platform advanced past an unevaluated recovery window")
	}
	e = restartMonitor(t, e, c, store, second)
	for i := 1; i <= 2; i++ {
		at := second.Add(time.Duration(i) * time.Minute)
		add(20, at, "healthy", "m", "stream")
		e.Cycle(ctx, at)
		row = snapshotAccount(t, e, 7)
		if row.QualityGoodWindows != i || row.RecoveryTrial != (i < 2) {
			t.Fatalf("missing first-token window was skipped after restart: %+v", row)
		}
	}
}

func TestStrategyRetriesOnlyStillEligiblePendingOpens(t *testing.T) {
	for _, mode := range []string{"capacity", "score"} {
		t.Run(mode, func(t *testing.T) {
			e, c, api, store, now := setup(t, account(7, "openai", "apikey", 6, true),
				account(8, "openai", "apikey", 7, false), account(9, "openai", "apikey", 8, true))
			c.AccountSettings[0].Group, c.AccountSettings[1].Group = "excellent", "good"
			c.PlatformScheduling = map[string]config.SchedulingPolicy{"openai": {MinimumAvailable: 2}}
			if mode == "score" {
				c.AccountSettings[1].Group = "excellent"
				c.PlatformScheduling["openai"] = config.SchedulingPolicy{Strategy: "score"}
			}
			api.usage[7], api.usage[8], api.usage[9] = strategyUsage(now, .85, 500), strategyUsage(now, .95, 500), strategyUsage(now, .9, 500)
			if err := e.Apply(c); err != nil {
				t.Fatal(err)
			}
			api.scheduleWriteError = map[int64]error{8: context.DeadlineExceeded}
			for i := 0; i < 2; i++ {
				e.Cycle(context.Background(), now.Add(time.Duration(i)*time.Minute))
				pending := ledgerOf(t, store).Records["8"]
				if pending.PendingField != "schedulable" || !pending.PendingSchedulable ||
					api.accounts[8].Schedulable || !api.accounts[7].Schedulable || !api.accounts[9].Schedulable {
					t.Fatal("an unconfirmed open displaced a working account")
				}
			}
			delete(api.scheduleWriteError, 8)
			e.Cycle(context.Background(), now.Add(2*time.Minute))
			if ledgerOf(t, store).Records["8"].PendingField != "" || !api.accounts[8].Schedulable ||
				api.accounts[9].Schedulable || api.accounts[7].Schedulable != (mode == "capacity") {
				t.Fatalf("same-direction open was never confirmed: %+v", e.Snapshot().Accounts)
			}
		})
	}
}

func TestStrategyPendingRetryCompletesBothFieldsBeforeReleasingOwnership(t *testing.T) {
	e, c, api, store, now := setup(t, account(7, "openai", "apikey", 5, false), account(8, "openai", "apikey", 9, true))
	c.AccountSettings[1].Group = "reserve"
	if err := e.Apply(c); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	api.ignoreWrite = true
	e.Cycle(ctx, now)
	if ledgerOf(t, store).Records["7"].PendingField != "priority" || !api.accounts[8].Schedulable {
		t.Fatal("a pending priority write closed the backup")
	}
	api.ignoreWrite = false
	e.Cycle(ctx, now.Add(time.Minute))
	if got := api.accounts[7]; !got.Schedulable || got.Priority != 8 || api.accounts[8].Schedulable {
		t.Fatal("priority retry released the backup before confirming the open")
	}
	c.AutomationEnabled = false
	if err := e.Apply(c); err != nil {
		t.Fatal(err)
	}
	api.ignoreWrite = true
	e.Cycle(ctx, now.Add(2*time.Minute))
	if ledgerOf(t, store).Records["7"].PendingField != "schedulable" {
		t.Fatal("restore lost its pending close")
	}
	api.ignoreWrite = false
	e.Cycle(ctx, now.Add(3*time.Minute))
	if got := api.accounts[7]; got.Schedulable || got.Priority != 5 || !api.accounts[8].Schedulable || len(ledgerOf(t, store).Records) != 0 {
		t.Fatalf("restore did not confirm both original fields: %+v", api.accounts)
	}
}
