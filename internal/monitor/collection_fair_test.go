package monitor

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"sub2api.local/cache-manager/internal/adminapi"
	"sub2api.local/cache-manager/internal/config"
)

type stalledCollectionAPI struct {
	*fakeAPI
	stage   string
	delayed bool
}

func (a *stalledCollectionAPI) wait(ctx context.Context, id int64) error {
	if !a.delayed {
		if id > maxConcurrentReads {
			return nil
		}
		<-ctx.Done()
		return ctx.Err()
	}
	wait := 850 * time.Millisecond
	if id > maxConcurrentReads {
		wait = 250 * time.Millisecond
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(wait):
		return nil
	}
}

func (a *stalledCollectionAPI) Account(ctx context.Context, id int64) (adminapi.Account, error) {
	if a.stage == "identity" {
		if err := a.wait(ctx, id); err != nil {
			return adminapi.Account{}, err
		}
	}
	return a.fakeAPI.Account(ctx, id)
}

func (a *stalledCollectionAPI) RecentUsageSince(ctx context.Context, id int64, since, until time.Time, minimum int64, anchors ...string) (adminapi.Window, error) {
	if a.stage == "usage" {
		if err := a.wait(ctx, id); err != nil {
			return adminapi.Window{}, err
		}
	}
	return a.fakeAPI.RecentUsageSince(ctx, id, since, until, minimum, anchors...)
}

func (a *stalledCollectionAPI) Rates(ctx context.Context) (map[int64]*adminapi.RateSnapshot, error) {
	if a.stage == "rates" {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return a.fakeAPI.Rates(ctx)
}

func TestCollectionResumesQueuedAccountsWithoutReorderingResults(t *testing.T) {
	for _, tc := range []struct {
		name, stage string
		stalled     int
		firstState  string
	}{
		{"identity", "identity", maxConcurrentReads, "skipped"},
		{"usage", "usage", maxConcurrentReads, "skipped"},
		{"usage after one slow identity", "identity", 1, "skipped"},
		{"late identity", "identity", maxConcurrentReads, "timeout"},
		{"late usage", "usage", maxConcurrentReads, "timeout"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var accounts []adminapi.Account
				for i := range tc.stalled {
					accounts = append(accounts, account(int64(i+1), "openai", "apikey", 6, true))
				}
				const last = maxConcurrentReads + 1
				accounts = append(accounts, account(last, "openai", "apikey", 6, true))
				e, c, api, _, now := setup(t, accounts...)
				c.AccountCollectionSeconds, c.CycleCollectionSeconds = 1, 1
				if err := e.Apply(c); err != nil {
					t.Fatal(err)
				}
				e.newAPI = func(config.Config) API {
					return &stalledCollectionAPI{fakeAPI: api, stage: tc.stage, delayed: tc.firstState == "timeout"}
				}
				e.Cycle(context.Background(), now)
				if row := snapshotAccount(t, e, last); row.SampleState != tc.firstState {
					t.Fatalf("expected %s at the first deadline, got %+v", tc.firstState, row)
				}
				e.Cycle(context.Background(), now.Add(time.Minute))
				if row := snapshotAccount(t, e, last); !row.ReadOK || !row.Complete || row.Requests == 0 {
					t.Fatalf("the queued account did not get a turn to sample: %+v", row)
				}
				for i, row := range e.Snapshot().Accounts {
					if row.ID != accounts[i].ID {
						t.Fatalf("dispatch order leaked into results: row %d is #%d", i, row.ID)
					}
				}
			})
		})
	}
}

func TestCollectionRateTimeoutLeavesFixedAccountsIndependent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, c, api, _, now := setup(t, account(7, "openai", "apikey", 6, false), account(8, "anthropic", "apikey", 6, false))
		c.AccountCollectionSeconds, c.CycleCollectionSeconds = 1, 1
		c.AccountSettings[0].RateMode, c.AccountSettings[0].FixedRate = "upstream", nil
		if err := e.Apply(c); err != nil {
			t.Fatal(err)
		}
		e.newAPI = func(config.Config) API { return &stalledCollectionAPI{fakeAPI: api, stage: "rates"} }
		e.Cycle(context.Background(), now)
		upstream, fixed := snapshotAccount(t, e, 7), snapshotAccount(t, e, 8)
		if !upstream.Complete || upstream.State != "collection_wait" || api.accounts[7].Schedulable {
			t.Fatalf("timed-out upstream price was used to schedule: %+v", upstream)
		}
		if !fixed.Complete || fixed.Error != "" || fixed.RateMode != "fixed" || !api.accounts[8].Schedulable {
			t.Fatalf("slow upstream price blocked a fixed-price account: %+v", fixed)
		}
	})
}
