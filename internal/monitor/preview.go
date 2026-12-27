package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"sub2api.local/cache-manager/internal/adminapi"
	"sub2api.local/cache-manager/internal/config"
)

type PreviewAction struct {
	AccountID int64  `json:"account_id"`
	Name      string `json:"name"`
	Platform  string `json:"platform"`
	Action    string `json:"action"`
	Value     string `json:"value,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

func previewLedger(ctx context.Context, store Store, c config.Config) (*Ledger, error) {
	if store == nil {
		return nil, errors.New("宿主 KV 未就绪，无法核对宿主设置是否已恢复")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	raw, err := store.Get(ctx, "actions")
	var ledger Ledger
	if err != nil || (len(raw) != 0 && json.Unmarshal(raw, &ledger) != nil) ||
		!validLedger(&ledger, c.AdminURL, c.ExecutorHostname) {
		return nil, errors.New("无法核对管理记录，暂不能启用调度预演")
	}
	for _, record := range ledger.Records {
		if record.Phase != "manual_change" {
			return nil, errors.New("仍有宿主设置待恢复，请等待恢复完成后再启动预演")
		}
	}
	return &ledger, nil
}

type previewSession struct {
	since     time.Time
	store     previewStore
	actual    map[int64]adminapi.Account
	projected map[int64]adminapi.Account
}

// Reads come from the host. Previously simulated changes still apply to the
// scheduler's copy while the corresponding real host fields remain unchanged.
type previewAPI struct {
	API
	session            *previewSession
	accounts, original map[int64]adminapi.Account
	actions            []PreviewAction
}

func (p *previewAPI) Account(ctx context.Context, id int64) (adminapi.Account, error) {
	if err := ctx.Err(); err != nil {
		return adminapi.Account{}, err
	}
	if a, ok := p.accounts[id]; ok {
		return a, nil
	}
	a, err := p.API.Account(ctx, id)
	if err != nil {
		return a, err
	}
	return p.project(a), nil
}

// Projection is applied serially, after parallel host reads have completed.
func (p *previewAPI) project(a adminapi.Account) adminapi.Account {
	id := a.ID
	p.original[id] = a
	previous, known := p.session.actual[id]
	projected := p.session.projected[id]
	if known && a.Platform == previous.Platform && a.Type == previous.Type {
		if a.Priority == previous.Priority {
			a.Priority = projected.Priority
		}
		if a.Schedulable == previous.Schedulable && a.Status == previous.Status {
			a.Schedulable = projected.Schedulable
		}
		if sameExpiry(a.RateLimitResetAt, previous.RateLimitResetAt) {
			a.RateLimitResetAt = projected.RateLimitResetAt
		}
		if sameExpiry(a.OverloadUntil, previous.OverloadUntil) {
			a.OverloadUntil = projected.OverloadUntil
		}
		if sameExpiry(a.TempUnschedulableUntil, previous.TempUnschedulableUntil) {
			a.TempUnschedulableUntil = projected.TempUnschedulableUntil
		}
	}
	p.accounts[id] = a
	return a
}

func (p *previewAPI) change(ctx context.Context, id int64, action, value string, apply func(*adminapi.Account)) error {
	a, err := p.Account(ctx, id)
	if err != nil {
		return err
	}
	p.actions = append(p.actions, PreviewAction{AccountID: id, Name: a.Name, Platform: a.Platform, Action: action, Value: value})
	apply(&a)
	p.accounts[id] = a
	return nil
}

func (p *previewAPI) ClearError(ctx context.Context, id int64) error {
	return p.change(ctx, id, "clear", "", func(a *adminapi.Account) {
		a.RateLimitResetAt, a.OverloadUntil, a.TempUnschedulableUntil = nil, nil, nil
	})
}

func (p *previewAPI) SetSchedulable(ctx context.Context, id int64, value bool) error {
	action := "close"
	if value {
		action = "open"
	}
	return p.change(ctx, id, action, "", func(a *adminapi.Account) { a.Schedulable = value })
}

func (p *previewAPI) SetPriority(ctx context.Context, id int64, value int) error {
	return p.change(ctx, id, "priority", strconv.Itoa(value), func(a *adminapi.Account) { a.Priority = value })
}

func sameExpiry(next, previous *time.Time) bool {
	return next == nil && previous == nil || next != nil && previous != nil && next.Equal(*previous)
}

type previewStore map[string][]byte

func (p previewStore) Get(_ context.Context, key string) ([]byte, error) { return p[key], nil }
func (p previewStore) Set(_ context.Context, key string, value []byte) error {
	p[key] = value
	return nil
}
