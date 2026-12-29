package config

import "testing"

func TestPlatformSchedulingAndMaintenanceCompatibility(t *testing.T) {
	c, err := Decode([]byte(`{"account_ids":[7],"account_settings":[{"account_id":7,"maintenance_until":2000000000}],
        "platform_scheduling":{"openai":{"strategy":"score","minimum_available":3,"switch_rounds":4,"recovery_windows":2}},
        "feishu_summary_hour":0,"feishu_notify_recovery":true}`))
	if err != nil {
		t.Fatal(err)
	}
	c, err = Decode(c.JSON())
	if err != nil || c.Scheduling("openai") != (SchedulingPolicy{"score", 3, 4, 2}) ||
		c.Scheduling("other") != (SchedulingPolicy{"group", 1, 1, 1}) || c.AccountSettings[0].MaintenanceUntil != 2000000000 ||
		c.FeishuSummaryHour != 0 || !c.FeishuNotifyRecovery {
		t.Fatal("settings were lost during save and reload", err)
	}
	legacy, err := Decode([]byte(`{}`))
	if err != nil || legacy.FeishuSummaryHour != 9 || legacy.FeishuDailySummary || legacy.FeishuNotifySwitch ||
		legacy.FeishuNotifyRecovery || legacy.FeishuNotifyUnavailable || legacy.Scheduling("openai") != (SchedulingPolicy{"group", 1, 1, 1}) {
		t.Fatal("legacy defaults changed", err)
	}
	for _, raw := range []string{
		`{"platform_scheduling":{"openai":{"strategy":"random"}}}`,
		`{"platform_scheduling":{"openai":{"minimum_available":11}}}`,
		`{"platform_scheduling":{"openai":{"switch_rounds":6}}}`,
		`{"platform_scheduling":{"openai":{"recovery_windows":4}}}`,
		`{"account_ids":[7],"account_settings":[{"account_id":7,"maintenance_until":-1}]}`,
		`{"feishu_summary_hour":24}`,
		`{"statistics_request":{"days":8,"token":"bad"}}`,
		`{"statistics_request":{"days":7,"token":"stats"},"feishu_test":"test"}`,
		`{"feishu_test":"test","update_check":"also"}`,
		`{"feishu_test":"test","account_request":{"token":"also"}}`,
		`{"feishu_test":"test","panel_receipt":"also"}`,
	} {
		if _, err := Decode([]byte(raw)); err == nil {
			t.Errorf("accepted invalid config %s", raw)
		}
	}
}
