package monitor

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"sub2api.local/cache-manager/internal/config"
)

func TestAccountAndStrategyAudit(t *testing.T) {
	before, after := config.Defaults(), config.Defaults()
	before.AccountIDs, after.AccountIDs = []int64{1, 2, 3}, []int64{2, 3, 4}
	after.AccountSettings = []config.AccountSetting{{AccountID: 2, Group: "good", MaintenanceUntil: 2000000000}}
	after.PlatformScheduling = map[string]config.SchedulingPolicy{"openai": {Strategy: "score", SwitchRounds: 2}}
	after.FeishuNotifyRecovery, after.FeishuAppSecret, after.AdminAPIKey = true, "app-private", "admin-private"
	entry := configAuditChanges(before, after, "executor", time.Now())
	raw, _ := json.Marshal(entry)
	result := string(raw)
	for _, part := range []string{"账号 #1", "移出监控", "账号 #2", "维护至", "账号 #4", "加入监控", "平台 openai", "综合评分", "切换 2 轮", "恢复通知"} {
		if !strings.Contains(result, part) {
			t.Errorf("missing audit information %s", part)
		}
	}
	if strings.Contains(result, "账号 #3") || strings.Contains(result, "private") {
		t.Error("unchanged account or credentials leaked into audit")
	}
}

func TestLargeBatchAuditRetainsRecoveryRecords(t *testing.T) {
	now := time.Now().UTC()
	ledger := &Ledger{Records: map[string]*ActionRecord{}}
	from, to := config.Defaults(), config.Defaults()
	for id := int64(1); id <= 100; id++ {
		ledger.Records[fmt.Sprint(id)] = &ActionRecord{AccountID: id, OriginalPriority: int(id), OriginalSchedulable: true, Policy: from.Rule}
		from.AccountIDs = append(from.AccountIDs, id)
		to.AccountIDs = append(to.AccountIDs, id)
		to.AccountSettings = append(to.AccountSettings, config.AccountSetting{AccountID: id, Group: "good", MaintenanceUntil: 2000000000})
	}
	for i := 0; i < 20; i++ {
		at := now.Add(time.Duration(i) * time.Second)
		appendConfigAudit(ledger, configAuditChanges(from, to, "executor", at), at)
		from, to = to, from
	}
	store := &memoryStore{maxValueSize: 256 * 1024}
	if raw, _ := json.Marshal(ledger); len(raw) <= store.maxValueSize {
		t.Fatal("fixture must exceed the host limit")
	}
	if err := save(t.Context(), store, ledger); err != nil {
		t.Fatal(err)
	}
	var restored Ledger
	if err := json.Unmarshal(store.raw, &restored); err != nil {
		t.Fatal(err)
	}
	if len(restored.Records) != 100 || len(restored.ConfigAudit) == 0 || !restored.ConfigAudit[0].Time.Equal(now.Add(19*time.Second)) ||
		len(restored.ConfigAudit[0].Changes) != 100 || len(restored.ConfigAudit) != len(ledger.ConfigAudit) {
		t.Fatal("recovery state or latest complete batch was lost")
	}
	for _, r := range restored.Records {
		if !r.OriginalSchedulable || r.OriginalPriority != int(r.AccountID) {
			t.Fatal("recovery record modified")
		}
	}
}
