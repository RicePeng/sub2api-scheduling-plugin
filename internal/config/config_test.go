package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestOperationalRulesSurviveNormalization(t *testing.T) {
	c, err := Decode([]byte(`{
		"rule":{"instant_eviction_hits":4},
		"group_rules":{"good":{"instant_eviction_hits":2}},
		"platform_fallback_limit":{"openai":0},
		"platform_quality_grades":{"openai":{
			"healthy":{"min_cache_ratio":0.92,"max_first_token_ms":7000},
			"good":{"min_cache_ratio":0.85,"max_first_token_ms":12000},
			"fair":{"min_cache_ratio":0.8,"max_first_token_ms":20000}
		}},
		"feishu_notify_enabled":true,
		"feishu_app_id":"cli_fixture",
		"feishu_app_secret":"fixture-secret",
		"feishu_receive_id":"oc_group"
	}`))
	if err != nil {
		t.Fatal(err)
	}
	c, err = Decode(c.JSON())
	if err != nil {
		t.Fatal(err)
	}
	openAI := c.GroupRule("openai", "good")
	anthropic := c.GroupRule("anthropic", "good")
	if openAI.InstantEvictionHits != 4 || anthropic.InstantEvictionHits != 4 ||
		openAI.QualityGrades.Healthy.MinCacheRatio != .92 || anthropic.QualityGrades != DefaultQualityGrades() ||
		c.FallbackLimit("openai") != 0 || c.FallbackLimit("anthropic") != 2 || !c.FeishuNotifyEnabled ||
		c.FeishuAppID != "cli_fixture" || c.FeishuAppSecret != "fixture-secret" ||
		c.FeishuReceiveIDType != "chat_id" || c.FeishuReceiveID != "oc_group" || c.FeishuCooldownSeconds != 300 {
		t.Fatal("platform overrides or common settings changed during normalization")
	}
}

func TestFeishuWebhookMigration(t *testing.T) {
	const webhook = "https://open.feishu.cn/open-apis/bot/v2/hook/fixture"
	c, err := Decode([]byte(`{"feishu_notify_enabled":true,"feishu_cooldown_seconds":120,
		"feishu_webhook":"https://open.feishu.cn/open-apis/bot/v2/hook/fixture","feishu_secret":"legacy",
		"admin_url":"https://admin.example.test","admin_api_key":"fixture-key","account_ids":[7],
		"account_request":{"account_id":7,"token":"t1","prompt":"example"}}`))
	if err != nil || c.FeishuNotifyEnabled || c.FeishuWebhook != "" || c.FeishuWebhookSecret != webhook || c.FeishuSecret != "legacy" ||
		c.FeishuAppSecret != "" || c.FeishuCooldownSeconds != 120 || !c.AccountRequest.IsCommand() {
		t.Fatalf("legacy config did not migrate safely: %v", err)
	}
	raw := string(c.JSON())
	roundTrip, err := Decode([]byte(raw))
	if err != nil || strings.Contains(raw, `"feishu_webhook"`) || !strings.Contains(raw, `"feishu_webhook_secret"`) ||
		string(roundTrip.JSON()) != raw {
		t.Fatalf("legacy webhook was not preserved under a stable masked key: %v", err)
	}
	conflict := c
	conflict.FeishuWebhook = "https://open.feishu.cn/open-apis/bot/v2/hook/other"
	if _, err := Decode(conflict.JSON()); err == nil || strings.Contains(err.Error(), "https://") {
		t.Fatal("conflicting webhooks must be rejected without exposing either one")
	}
	c.FeishuAppID = "cli_fixture"
	c, err = Decode(c.JSON())
	if err != nil || c.FeishuNotifyEnabled || c.FeishuWebhook != "" || c.FeishuWebhookSecret != webhook || c.FeishuSecret != "legacy" {
		t.Fatalf("disabled partial settings lost the legacy fields: %v", err)
	}
	c.FeishuAppSecret, c.FeishuReceiveIDType, c.FeishuReceiveID = "new-secret", "open_id", "ou_person"
	c.FeishuNotifyEnabled = true
	c, err = Decode(c.JSON())
	if err != nil || !c.FeishuNotifyEnabled || c.FeishuReceiveID != "ou_person" ||
		c.FeishuReceiveIDType != "open_id" || c.FeishuWebhook != "" || c.FeishuWebhookSecret != "" || c.FeishuSecret != "" {
		t.Fatalf("application delivery did not replace the old settings: %v", err)
	}
}

func TestFeishuAppValidation(t *testing.T) {
	base := Defaults()
	base.FeishuNotifyEnabled, base.FeishuAppID = true, "cli_fixture"
	base.FeishuAppSecret, base.FeishuReceiveID = "SECRET", "oc_group"
	for _, tc := range []struct {
		field string
		value string
	}{
		{"app_id", ""}, {"app_secret", ""}, {"receive_id", ""},
		{"app_id", "app_invalid"}, {"app_id", "cli_\ninvalid"}, {"app_id", "cli_" + strings.Repeat("x", 125)},
		{"app_secret", "SECRET with space"}, {"app_secret", "SECRET\x00"}, {"app_secret", strings.Repeat("x", 257)},
		{"receive_id_type", "email"}, {"receive_id_type", "open_id"}, {"receive_id", "ou_person"},
		{"receive_id", "oc_"}, {"receive_id", "oc_group\t"}, {"receive_id", "oc_" + strings.Repeat("x", 126)},
	} {
		var values map[string]any
		if err := json.Unmarshal(base.JSON(), &values); err != nil {
			t.Fatal(err)
		}
		values["feishu_"+tc.field] = tc.value
		raw, _ := json.Marshal(values)
		if _, err := Decode(raw); err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Fatalf("%s failed validation or redaction", tc.field)
		}
	}
}

func TestDecodeDefaultsAndStrictInput(t *testing.T) {
	c, err := Decode([]byte("{}"))
	if err != nil || c.AutomationEnabled || !c.UpstreamRatesEnabled || c.PollSeconds != 60 || c.AccountIDs == nil ||
		c.Rule.MinCacheRatio != .8 || c.Rule.MaxAverageFirstTokenMs != 10000 ||
		c.Rule.MinRequests != 20 || c.Rule.TriggerSamples != 2 || c.Rule.RecoverySamples != 1 || c.Rule.QualityWindowSeconds != DefaultQualityWindowSeconds ||
		c.Rule.QualityGrades != DefaultQualityGrades() || c.Rule.ConfirmationSeconds != 0 || c.Rule.RecoverySeconds != 0 ||
		!c.Rule.InstantEvictionEnabled || c.Rule.InstantEvictionSamples != 5 || c.Rule.InstantEvictionHits != 3 ||
		c.Rule.InstantEvictionCacheRatio != .5 || c.Rule.InstantEvictionTTFTMs != 60000 ||
		c.Rule.MaxRateMultiplier != .2 || c.GroupRules["excellent"].ExclusiveRateBelow != .05 ||
		c.GroupRules["excellent"].ExclusiveMinCacheRatio != .8 || c.GroupRules["excellent"].ExclusiveMaxAverageFirstTokenMs != 10000 {
		t.Fatalf("unsafe defaults: %+v %v", c, err)
	}
	for _, raw := range []string{`null`, `{"unknown":1}`, `{} {}`, `{"admin_api_key":"SECRET"}`,
		`{"poll_seconds":1}`, `{"account_ids":[1,1]}`, `{"rule":{"action":"delete"}}`,
		`{"automation_enabled":true}`, `{"rule":{"quality_window_seconds":59}}`,
		`{"rule":{"quality_window_seconds":86401}}`, `{"admin_url":"https://user:SECRET@example.test","admin_api_key":"x"}`} {
		_, err := Decode([]byte(raw))
		if err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Fatalf("invalid or leaky result for %s: %v", raw, err)
		}
	}
}

func TestSharedQualityGradesAndRetiredConfirmation(t *testing.T) {
	c, err := Decode([]byte(`{"rule":{"confirmation_seconds":30,"quality_grades":{"good":{"min_cache_ratio":0.85,"max_first_token_ms":18000}}},"group_rules":{"general":{"confirmation_seconds":180}}}`))
	if err != nil {
		t.Fatal(err)
	}
	want := DefaultQualityGrades()
	want.Good = QualityThreshold{MinCacheRatio: .85, MaxFirstTokenMs: 18000}
	parsed, err := Decode(c.JSON())
	if err != nil || parsed.GroupRule("openai", "general").QualityGrades != want ||
		parsed.GroupRule("anthropic", "excellent").QualityGrades != want ||
		strings.Contains(string(c.JSON()), "confirmation_seconds") {
		t.Fatalf("shared grades or legacy time migration did not survive save: grades=%+v error=%v", parsed.Rule.QualityGrades, err)
	}
	for _, tiers := range []string{
		`{"healthy":{"min_cache_ratio":0.79}}`,
		`{"good":{"max_first_token_ms":7000}}`,
		`{"fair":{"min_cache_ratio":-0.1}}`,
		`{"fair":{"max_first_token_ms":3600001}}`,
	} {
		if _, err := Decode([]byte(`{"rule":{"quality_grades":` + tiers + `}}`)); err == nil {
			t.Fatalf("invalid quality grades accepted: %s", tiers)
		}
	}
}

func TestLegacyMinRequestsNormalizesToFixedQualityWindow(t *testing.T) {
	c, err := Decode([]byte(`{"rule":{"min_requests":15},"group_rules":{"general":{"min_requests":14}},
		"platform_group_rules":{"openai":{"general":{"min_requests":15}}}}`))
	if err != nil || c.Rule.MinRequests != 20 || c.GroupRules["general"].MinRequests != 20 ||
		c.GroupRule("openai", "general").MinRequests != 20 {
		t.Fatalf("legacy sample sizes must load with a fixed 20-request window: %+v %v", c, err)
	}
}

func TestInputThresholdDefaultsAndPlatformOverrides(t *testing.T) {
	c, err := Decode([]byte(`{"rule":{"min_input_tokens":0},"group_rules":{"general":{"min_input_tokens":45000}},
		"platform_group_rules":{"openai":{"general":{"min_input_tokens":60000}}}}`))
	if err != nil || c.Rule.MinInputTokens != 40000 || c.GroupRule("openai", "general").MinInputTokens != 60000 ||
		c.GroupRule("anthropic", "general").MinInputTokens != 45000 ||
		c.GroupRule("openai", "always_on").MinInputTokens != 40000 {
		t.Fatalf("threshold fallback or override not applied: %+v %v", c, err)
	}
	for _, raw := range []string{`{"rule":{"min_input_tokens":-1}}`, `{"rule":{"min_input_tokens":1000000001}}`} {
		if _, err := Decode([]byte(raw)); err == nil {
			t.Fatalf("invalid capacity accepted: %s", raw)
		}
	}
}

func TestRemovedUpstreamSwitchPreservesAccountRateChoices(t *testing.T) {
	c, err := Decode([]byte(`{"upstream_rates_enabled":false,"account_ids":[7,8],"account_settings":[{"account_id":7,"rate_mode":"upstream"},{"account_id":8,"rate_mode":"fixed","fixed_rate":0.07}]}`))
	if err != nil || !c.UpstreamRatesEnabled || c.AccountSettings[0].RateMode != "upstream" ||
		c.AccountSettings[1].RateMode != "fixed" || c.AccountSettings[1].FixedRate == nil || *c.AccountSettings[1].FixedRate != .07 {
		t.Fatalf("retired switch changed account choices or blocked snapshots: %+v %v", c, err)
	}
	parsed, err := Decode(c.JSON())
	if err != nil || !parsed.UpstreamRatesEnabled {
		t.Fatalf("snapshot default did not survive a save round trip: %+v %v", parsed, err)
	}
}

func TestExclusiveThresholdsValidateAndRemainIndependent(t *testing.T) {
	c := Defaults()
	rule := c.GroupRules["excellent"]
	rule.MinCacheRatio, rule.MaxAverageFirstTokenMs = .4, 20000
	rule.ExclusiveMinCacheRatio, rule.ExclusiveMaxAverageFirstTokenMs = .9, 1500
	c.PlatformGroupRules = map[string]map[string]Rule{"openai": {"excellent": rule}}
	parsed, err := Decode(c.JSON())
	if err != nil {
		t.Fatal(err)
	}
	r := parsed.GroupRule("openai", "excellent")
	if r.MinCacheRatio != .4 || r.ExclusiveMinCacheRatio != .9 || r.MaxAverageFirstTokenMs != 20000 || r.ExclusiveMaxAverageFirstTokenMs != 1500 || parsed.GroupRule("anthropic", "excellent").ExclusiveMinCacheRatio != .8 {
		t.Fatalf("exclusive thresholds leaked into ordinary or other platform rules: %+v", r)
	}
	for _, raw := range []string{
		`{"rule":{"exclusive_min_cache_ratio":1.01}}`,
		`{"rule":{"exclusive_min_cache_ratio":-0.1}}`,
		`{"group_rules":{"excellent":{"exclusive_max_average_first_token_ms":3600001}}}`,
		`{"platform_group_rules":{"openai":{"excellent":{"exclusive_max_average_first_token_ms":-1}}}}`,
	} {
		if _, err := Decode([]byte(raw)); err == nil {
			t.Fatalf("invalid exclusive threshold was accepted: %s", raw)
		}
	}
	legacy, err := Decode([]byte(`{"group_rules":{"excellent":{"exclusive_rate_below":0.05}}}`))
	if err != nil || legacy.GroupRules["excellent"].ExclusiveMinCacheRatio != .8 || legacy.GroupRules["excellent"].ExclusiveMaxAverageFirstTokenMs != 10000 {
		t.Fatalf("old configuration lost new defaults: %+v %v", legacy.GroupRules["excellent"], err)
	}
}

func TestAutomationAndCacheActionValidation(t *testing.T) {
	c := Defaults()
	c.AdminURL, c.AdminAPIKey, c.AccountIDs, c.ExecutorHostname = "https://example.test", "key", []int64{1}, "node"
	c.AutomationEnabled, c.Rule.MaxRateMultiplier = true, .2
	parsed, err := Decode(c.JSON())
	if err != nil || parsed.AdminURL != "https://example.test/api/v1" || parsed.Rule.MaxRateMultiplier != .2 {
		t.Fatalf("%+v %v", parsed, err)
	}
	c.GroupRules["general"] = c.Rule
	rule := c.GroupRules["general"]
	rule.MinCacheRatio = .2
	c.GroupRules["general"] = rule
	if _, err := Decode(c.JSON()); err != nil {
		t.Fatalf("cache pause should be allowed: %v", err)
	}
	var normalized map[string]any
	if json.Unmarshal(parsed.JSON(), &normalized) != nil {
		t.Fatal("cannot encode normalized config")
	}
}

func TestGroupRulesAndPlatformSettingsNormalizeIndependently(t *testing.T) {
	base := Defaults().Rule
	base.MinCacheRatio, base.RecoverySamples, base.CooldownSeconds = .25, 3, 300
	c := Defaults()
	c.GroupRules = map[string]Rule{"good": base}
	c.PlatformGroupPriorities = map[string]map[string]int{"openai": {"good": 7}, "anthropic": {"good": 70}}
	c.PlatformGroupRules = map[string]map[string]Rule{"openai": {"good": {MinCacheRatio: .4}}, "anthropic": {"good": {MaxAverageFirstTokenMs: 800}}}
	parsed, err := Decode(c.JSON())
	if err != nil {
		t.Fatal(err)
	}
	if parsed.GroupPriority("openai", "good") != 7 || parsed.GroupPriority("anthropic", "good") != 70 || parsed.GroupPriority("anthropic", "temporary") != 99 {
		t.Fatalf("priority leaked between platforms: %+v", parsed.PlatformGroupPriorities)
	}
	if parsed.GroupRule("openai", "good").MinCacheRatio != .4 || parsed.GroupRule("anthropic", "good").MaxAverageFirstTokenMs != 800 {
		t.Fatalf("rules leaked between platforms: %+v", parsed.PlatformGroupRules)
	}
	if parsed.GroupPriorities["temporary"] != 99 {
		t.Fatal("temporary priority must be fixed at 99")
	}
}

func TestInstantEvictionSettingsAreSharedAcrossGroups(t *testing.T) {
	c := Defaults()
	c.Rule.InstantEvictionSamples, c.Rule.InstantEvictionHits = 6, 4
	c.Rule.InstantEvictionCacheRatio, c.Rule.InstantEvictionTTFTMs = .45, 55000
	c.GroupRules["good"] = Rule{InstantEvictionSamples: 2, InstantEvictionHits: 1, InstantEvictionCacheRatio: .1}
	c.PlatformGroupRules = map[string]map[string]Rule{"openai": {"general": {InstantEvictionSamples: 3, InstantEvictionHits: 2}}}
	parsed, err := Decode(c.JSON())
	if err != nil {
		t.Fatal(err)
	}
	for _, group := range []string{"excellent", "good", "general", "reserve"} {
		rule := parsed.GroupRule("openai", group)
		if rule.InstantEvictionSamples != 6 || rule.InstantEvictionHits != 4 ||
			rule.InstantEvictionCacheRatio != .45 || rule.InstantEvictionTTFTMs != 55000 {
			t.Fatalf("shared instant settings diverged for %s: %+v", group, rule)
		}
	}
}

func TestAccountSettingsAndGroupPriorities(t *testing.T) {
	c := Defaults()
	c.AccountIDs = []int64{7}
	c.AccountSettings = []AccountSetting{{AccountID: 7, Group: "general", RateMode: "account"}}
	if _, err := Decode(c.JSON()); err != nil {
		t.Fatal(err)
	}
	c.AccountSettings[0].RateMode = "fixed"
	if _, err := Decode(c.JSON()); err == nil {
		t.Fatal("fixed mode without a value must be rejected")
	}
	rate := 1.25
	c.AccountSettings[0].FixedRate = &rate
	if _, err := Decode(c.JSON()); err != nil {
		t.Fatal(err)
	}
	c.GroupPriorities["unknown"] = 1
	if _, err := Decode(c.JSON()); err == nil {
		t.Fatal("unknown group priority must be rejected")
	}
}

func TestFallbackAccountsAreLimitedPerPlatformAndLegacyPeriodsAreIgnored(t *testing.T) {
	raw := `{"account_ids":[1,2,3],"account_settings":[{"account_id":1,"platform":"openai","group":"general","fallback":true},{"account_id":2,"platform":"openai","group":"good","fallback":true},{"account_id":3,"platform":"openai","group":"reserve","fallback":true}],"rule":{"first_token_periods":5}}`
	if _, err := Decode([]byte(raw)); err == nil {
		t.Fatal("more than two fallback accounts for a platform were accepted")
	}
	raw = `{"account_ids":[1,2,3],"account_settings":[{"account_id":1,"group":"general","fallback":true},{"account_id":2,"group":"good","fallback":true},{"account_id":3,"group":"reserve","fallback":true}]}`
	if _, err := Decode([]byte(raw)); err == nil {
		t.Fatal("more than two fallback accounts with unknown platform were accepted")
	}
	raw = `{"account_ids":[1,2,3],"account_settings":[{"account_id":1,"platform":"openai","group":"general","fallback":true},{"account_id":2,"platform":"openai","group":"good","fallback":true},{"account_id":3,"group":"reserve","fallback":true}]}`
	if _, err := Decode([]byte(raw)); err == nil {
		t.Fatal("unknown-platform fallback was allowed to exceed a named platform's limit")
	}
	raw = strings.Replace(raw, `"account_id":3`, `"account_id":3,"platform":"unknown"`, 1)
	if _, err := Decode([]byte(raw)); err == nil {
		t.Fatal("literal unknown platform bypassed the fallback limit")
	}
	raw = `{"account_ids":[1],"account_settings":[{"account_id":1,"platform":"openai","group":"general","fallback":true}],"rule":{"first_token_periods":5}}`
	c, err := Decode([]byte(raw))
	if err != nil || !c.AccountSettings[0].Fallback || strings.Contains(string(c.JSON()), "first_token_periods") {
		t.Fatalf("legacy first-token period was not ignored or fallback was lost: %+v %v", c, err)
	}
}

func TestLegacyRulesMigrateAndAccountRateIsNotImplicitFixedRate(t *testing.T) {
	c, err := Decode([]byte(`{"account_ids":[7],"account_settings":[{"account_id":7,"rate_mode":"account"}],"rule":{"min_cache_ratio":0.4,"max_rate_multiplier":2}}`))
	if err != nil || c.GroupRule("openai", "general").MinCacheRatio != .4 ||
		c.AccountSettings[0].Group != "temporary" || c.AccountSettings[0].RateMode != "upstream" || c.AccountSettings[0].FixedRate != nil {
		t.Fatalf("incorrect migration: %+v %v", c, err)
	}
}
