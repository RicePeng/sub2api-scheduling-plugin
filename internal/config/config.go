package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"regexp"
	"strings"
)

type Rule struct {
	MaxRateMultiplier float64 `json:"max_rate_multiplier"`
	// Legacy limits are accepted so existing configurations still load.
	MinCacheRatio                   float64       `json:"min_cache_ratio"`
	MaxAverageFirstTokenMs          float64       `json:"max_average_first_token_ms"`
	QualityGrades                   QualityGrades `json:"quality_grades,omitzero"`
	InstantEvictionEnabled          bool          `json:"instant_eviction_enabled"`
	InstantEvictionSamples          int           `json:"instant_eviction_samples"`
	InstantEvictionTTFTMs           int           `json:"instant_eviction_ttft_ms"`
	InstantEvictionCacheRatio       float64       `json:"instant_eviction_cache_ratio"`
	InstantEvictionHits             int           `json:"instant_eviction_hits"`
	QualityWindowSeconds            int           `json:"quality_window_seconds"`
	ExclusiveRateBelow              float64       `json:"exclusive_rate_below"`
	ExclusiveMinCacheRatio          float64       `json:"exclusive_min_cache_ratio"`
	ExclusiveMaxAverageFirstTokenMs float64       `json:"exclusive_max_average_first_token_ms"`
	MinRequests                     int           `json:"min_requests"`
	MinInputTokens                  int64         `json:"min_input_tokens"`
	TriggerSamples                  int           `json:"trigger_samples"`
	RecoverySamples                 int           `json:"recovery_samples"`
	ConfirmationSeconds             int           `json:"confirmation_seconds,omitempty"`
	RecoverySeconds                 int           `json:"recovery_seconds"`
	CooldownSeconds                 int           `json:"cooldown_seconds"`
	Action                          string        `json:"action"`
	PriorityPenalty                 int           `json:"priority_penalty"`
	RateSource                      string        `json:"rate_source,omitempty"`
}

// UnmarshalJSON accepts the removed first_token_periods field from older
// configs, but deliberately drops it so it cannot be emitted or affect rules.
func (r *Rule) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	delete(fields, "first_token_periods")
	clean, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	type ruleAlias Rule
	decoder := json.NewDecoder(bytes.NewReader(clean))
	decoder.DisallowUnknownFields()
	return decoder.Decode((*ruleAlias)(r))
}

type QualityThreshold struct {
	MinCacheRatio   float64 `json:"min_cache_ratio"`
	MaxFirstTokenMs int     `json:"max_first_token_ms"`
}

type QualityGrades struct {
	Healthy QualityThreshold `json:"healthy"`
	Good    QualityThreshold `json:"good"`
	Fair    QualityThreshold `json:"fair"`
}

func DefaultQualityGrades() QualityGrades {
	return QualityGrades{
		Healthy: QualityThreshold{MinCacheRatio: .9, MaxFirstTokenMs: 8000},
		Good:    QualityThreshold{MinCacheRatio: .85, MaxFirstTokenMs: 12000},
		Fair:    QualityThreshold{MinCacheRatio: .8, MaxFirstTokenMs: 20000},
	}
}

// QualityWindowRequests is the fixed sample size for recent usage and quality rules.
const QualityWindowRequests = 20
const DefaultQualityWindowSeconds = 1800

const DefaultMinInputTokens int64 = 40000
const MaxMinInputTokens int64 = 1000000000

// AccountSetting contains plugin-owned scheduling metadata for one monitored
// account. The host account itself is never mutated by configuration writes.
type AccountSetting struct {
	MaintenanceUntil   int64    `json:"maintenance_until,omitempty"`
	AccountID          int64    `json:"account_id"`
	Group              string   `json:"group"`
	Fallback           bool     `json:"fallback,omitempty"`
	RateMode           string   `json:"rate_mode"`
	FixedRate          *float64 `json:"fixed_rate,omitempty"`
	Platform           string   `json:"platform,omitempty"`
	DesiredSchedulable *bool    `json:"desired_schedulable,omitempty"`
}

const RequestModeDubias = "dubias"
const RequestModeModels = "models"

type StatisticsRequest struct {
	Token string `json:"token"`
	Days  int    `json:"days"`
}

type SchedulingPolicy struct {
	Strategy         string `json:"strategy"`
	MinimumAvailable int    `json:"minimum_available"`
	SwitchRounds     int    `json:"switch_rounds"`
	RecoveryWindows  int    `json:"recovery_windows"`
}

func (c Config) Scheduling(platform string) SchedulingPolicy {
	p := c.PlatformScheduling[platform]
	if p.Strategy == "" {
		p.Strategy = "group"
	}
	if p.MinimumAvailable == 0 {
		p.MinimumAvailable = 1
	}
	if p.SwitchRounds == 0 {
		p.SwitchRounds = 1
	}
	if p.RecoveryWindows == 0 {
		p.RecoveryWindows = 1
	}
	return p
}

// AccountRequest is submitted through the config bridge. The normalized
// configuration retains only a receipt token, never a replayable command.
type AccountRequest struct {
	AccountID int64  `json:"account_id,omitempty"`
	Model     string `json:"model,omitempty"`
	Prompt    string `json:"prompt,omitempty"`
	Mode      string `json:"mode,omitempty"`
	Samples   int    `json:"samples,omitempty"`
	Token     string `json:"token,omitempty"`
}

// IsCommand distinguishes request payloads from an empty request or a token-only receipt.
func (r AccountRequest) IsCommand() bool {
	return r.AccountID != 0 || r.Prompt != "" || r.Model != "" || r.Mode != "" || r.Samples != 0
}

type Config struct {
	AdminURL                 string                      `json:"admin_url"`
	AdminAPIKey              string                      `json:"admin_api_key"`
	AccountIDs               []int64                     `json:"account_ids"`
	PollSeconds              int                         `json:"poll_seconds"`
	WindowMinutes            int                         `json:"window_minutes"`
	TimeoutSeconds           int                         `json:"timeout_seconds"`
	AccountCollectionSeconds int                         `json:"account_collection_seconds"`
	CycleCollectionSeconds   int                         `json:"cycle_collection_seconds"`
	FeishuNotifyEnabled      bool                        `json:"feishu_notify_enabled"`
	FeishuNotifyRecovery     bool                        `json:"feishu_notify_recovery,omitempty"`
	FeishuNotifySwitch       bool                        `json:"feishu_notify_switch,omitempty"`
	FeishuNotifyUnavailable  bool                        `json:"feishu_notify_unavailable,omitempty"`
	FeishuDailySummary       bool                        `json:"feishu_daily_summary,omitempty"`
	FeishuSummaryHour        int                         `json:"feishu_summary_hour"`
	FeishuAppID              string                      `json:"feishu_app_id,omitempty"`
	FeishuAppSecret          string                      `json:"feishu_app_secret,omitempty"`
	FeishuReceiveIDType      string                      `json:"feishu_receive_id_type"`
	FeishuReceiveID          string                      `json:"feishu_receive_id,omitempty"`
	FeishuCooldownSeconds    int                         `json:"feishu_cooldown_seconds"`
	FeishuWebhook            string                      `json:"feishu_webhook,omitempty"`
	FeishuWebhookSecret      string                      `json:"feishu_webhook_secret,omitempty"`
	FeishuSecret             string                      `json:"feishu_secret,omitempty"`
	UpstreamRatesEnabled     bool                        `json:"upstream_rates_enabled"`
	AutomationEnabled        bool                        `json:"automation_enabled"`
	PreviewMode              bool                        `json:"preview_mode"`
	ExecutorHostname         string                      `json:"executor_hostname"`
	AccountSettings          []AccountSetting            `json:"account_settings"`
	GroupPriorities          map[string]int              `json:"group_priorities"`
	GroupRules               map[string]Rule             `json:"group_rules"`
	PlatformGroupPriorities  map[string]map[string]int   `json:"platform_group_priorities"`
	PlatformGroupRules       map[string]map[string]Rule  `json:"platform_group_rules"`
	PlatformQualityGrades    map[string]QualityGrades    `json:"platform_quality_grades,omitempty"`
	PlatformFallbackLimit    map[string]int              `json:"platform_fallback_limit,omitempty"`
	PlatformScheduling       map[string]SchedulingPolicy `json:"platform_scheduling,omitempty"`
	Rule                     Rule                        `json:"rule"`
	AccountRequest           AccountRequest              `json:"account_request,omitzero"`
	UpdateCheck              string                      `json:"update_check,omitempty"`
	FeishuTest               string                      `json:"feishu_test,omitempty"`
	StatisticsRequest        StatisticsRequest           `json:"statistics_request,omitzero"`
	PanelReceipt             string                      `json:"panel_receipt,omitempty"`
}

var groupIDs = []string{"always_on", "excellent", "good", "general", "reserve", "temporary"}
var updateToken = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

func DefaultGroupPriorities() map[string]int {
	return map[string]int{"always_on": 5, "excellent": 6, "good": 7, "general": 8, "reserve": 9, "temporary": 99}
}

func defaultRule() Rule {
	return Rule{MaxRateMultiplier: .2, MinCacheRatio: .8, MaxAverageFirstTokenMs: 10000,
		InstantEvictionEnabled: true, InstantEvictionSamples: 5, InstantEvictionTTFTMs: 60000,
		InstantEvictionCacheRatio: .5, InstantEvictionHits: 3,
		QualityWindowSeconds: DefaultQualityWindowSeconds, ExclusiveRateBelow: .05,
		ExclusiveMinCacheRatio: .8, ExclusiveMaxAverageFirstTokenMs: 10000,
		MinRequests: QualityWindowRequests, MinInputTokens: DefaultMinInputTokens,
		TriggerSamples: 2, RecoverySamples: 1, RecoverySeconds: 0,
		CooldownSeconds: 300, Action: "pause", PriorityPenalty: 10, RateSource: "account"}
}

func NormalizeInstantEviction(r Rule) Rule {
	d := defaultRule()
	if r.InstantEvictionSamples == 0 {
		r.InstantEvictionSamples = d.InstantEvictionSamples
	}
	if r.InstantEvictionHits == 0 {
		r.InstantEvictionHits = d.InstantEvictionHits
	}
	if r.InstantEvictionCacheRatio == 0 {
		r.InstantEvictionCacheRatio = d.InstantEvictionCacheRatio
	}
	if r.InstantEvictionTTFTMs == 0 {
		r.InstantEvictionTTFTMs = d.InstantEvictionTTFTMs
	}
	if r.RecoverySamples == 0 {
		r.RecoverySamples = 1
	}
	r.RecoverySeconds = 0
	return r
}

func Defaults() Config {
	rule := defaultRule()
	groupRules := make(map[string]Rule, len(groupIDs))
	for _, id := range groupIDs {
		groupRules[id] = rule
	}
	rule.QualityGrades = DefaultQualityGrades()
	return Config{
		AccountIDs: []int64{}, AccountSettings: []AccountSetting{}, GroupPriorities: DefaultGroupPriorities(),
		GroupRules:  groupRules,
		PollSeconds: 60, WindowMinutes: 15, TimeoutSeconds: 15, UpstreamRatesEnabled: true,
		Rule: rule, FeishuReceiveIDType: "chat_id", FeishuCooldownSeconds: 300, FeishuSummaryHour: 9,
		AccountCollectionSeconds: 20, CycleCollectionSeconds: 90,
	}
}

func (c Config) validateCommands(fields map[string]json.RawMessage) error {
	commands := 0
	if c.PanelReceipt != "" {
		if !updateToken.MatchString(c.PanelReceipt) {
			return errors.New("操作回执无效")
		}
		commands++
	}
	if c.AccountRequest != (AccountRequest{}) {
		commands++
	}
	if _, present := fields["update_check"]; present || c.UpdateCheck != "" {
		if !updateToken.MatchString(c.UpdateCheck) {
			return errors.New("检查更新需要有效的请求标识")
		}
		commands++
	}
	if _, present := fields["feishu_test"]; present || c.FeishuTest != "" {
		if !updateToken.MatchString(c.FeishuTest) {
			return errors.New("飞书测试需要有效的请求标识")
		}
		commands++
	}
	r := c.StatisticsRequest
	if _, present := fields["statistics_request"]; present || r != (StatisticsRequest{}) {
		if !updateToken.MatchString(r.Token) || (r.Days != 1 && r.Days != 7 && r.Days != 30) {
			return errors.New("用量统计需要有效的请求标识和 1、7 或 30 天的周期")
		}
		commands++
	}
	if commands > 1 {
		return errors.New("检查更新、飞书测试、用量统计和账号请求需要独立提交")
	}
	return nil
}

func Decode(raw []byte) (Config, error) {
	c := Defaults()
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = []byte("{}")
	}
	if len(raw) > 65536 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return c, errors.New("配置必须是小于 64 KiB 的 JSON 对象")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&c); err != nil {
		return c, errors.New("配置 JSON 无效或包含不支持的字段")
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return c, errors.New("配置只能包含一个 JSON 对象")
	}
	// The global switch was removed. Retain the field to read existing configs
	// while each account's rate mode continues to select upstream or fixed.
	c.UpstreamRatesEnabled = true
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	if err := c.validateCommands(fields); err != nil {
		return c, err
	}
	for platform := range c.PlatformScheduling {
		p := c.Scheduling(platform)
		if !validPlatform(platform) || (p.Strategy != "group" && p.Strategy != "score") ||
			p.MinimumAvailable < 1 || p.MinimumAvailable > 10 || p.SwitchRounds < 1 || p.SwitchRounds > 5 ||
			p.RecoveryWindows < 1 || p.RecoveryWindows > 3 {
			return c, errors.New("平台调度策略无效，最低可用数应为 1–10，切换确认轮数应为 1–5，恢复窗口数应为 1–3")
		}
		c.PlatformScheduling[platform] = p
	}
	if _, present := fields["group_rules"]; !present {
		c.GroupRules = nil // Migrate the previously global rule into each group.
	}
	c.AdminURL, c.AdminAPIKey = strings.TrimSpace(c.AdminURL), strings.TrimSpace(c.AdminAPIKey)
	c.ExecutorHostname = strings.TrimSpace(c.ExecutorHostname)
	if c.AdminURL != "" {
		u, err := url.Parse(c.AdminURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
			u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return c, errors.New("管理地址必须是无凭证、查询参数和片段的 HTTP(S) 地址")
		}
		c.AdminURL = strings.TrimRight(c.AdminURL, "/")
		if !strings.HasSuffix(c.AdminURL, "/api/v1") {
			c.AdminURL += "/api/v1"
		}
	}
	if (c.AdminURL == "") != (c.AdminAPIKey == "") {
		return c, errors.New("管理地址与管理密钥需要同时填写")
	}
	if strings.ContainsAny(c.AdminAPIKey, "\r\n") {
		return c, errors.New("管理密钥不能包含换行")
	}
	if c.PollSeconds < 15 || c.PollSeconds > 3600 || c.WindowMinutes < 1 || c.WindowMinutes > 1440 ||
		c.TimeoutSeconds < 3 || c.TimeoutSeconds > 120 {
		return c, errors.New("采集间隔须为 15–3600 秒，窗口为 1–1440 分钟，超时为 3–120 秒")
	}
	if c.AccountCollectionSeconds < 1 || c.AccountCollectionSeconds > 120 ||
		c.CycleCollectionSeconds < c.AccountCollectionSeconds || c.CycleCollectionSeconds > 600 {
		return c, errors.New("单账号采集超时须为 1–120 秒，整轮采集超时须在单账号超时与 600 秒之间")
	}
	if err := c.normalizeFeishu(); err != nil {
		return c, err
	}
	if len(c.AccountIDs) > 100 {
		return c, errors.New("单个插件最多监控 100 个账号")
	}
	seen := map[int64]bool{}
	ids := make([]int64, 0, len(c.AccountIDs))
	for _, id := range c.AccountIDs {
		if id <= 0 || seen[id] {
			return c, errors.New("账号 ID 必须为不重复的正整数")
		}
		seen[id] = true
		ids = append(ids, id)
	}
	c.AccountIDs = ids
	c.Rule = NormalizeRule(c.Rule)
	if err := validateQualityGrades(c.Rule.QualityGrades); err != nil {
		return c, err
	}
	if err := validateRule(c.Rule); err != nil {
		return c, err
	}
	instantEviction := c.Rule
	if c.GroupRules == nil {
		c.GroupRules = make(map[string]Rule, len(groupIDs))
		for _, id := range groupIDs {
			c.GroupRules[id] = c.Rule
		}
	}
	for id, rule := range c.GroupRules {
		if !containsGroup(id) {
			return c, errors.New("异常条件包含无效分组")
		}
		rule = NormalizeRule(rule)
		rule.QualityGrades = QualityGrades{}
		rule.InstantEvictionEnabled = instantEviction.InstantEvictionEnabled
		rule.InstantEvictionSamples = instantEviction.InstantEvictionSamples
		rule.InstantEvictionTTFTMs = instantEviction.InstantEvictionTTFTMs
		rule.InstantEvictionCacheRatio = instantEviction.InstantEvictionCacheRatio
		rule.InstantEvictionHits = instantEviction.InstantEvictionHits
		rule.RecoverySamples, rule.RecoverySeconds = 1, 0
		if err := validateRule(rule); err != nil {
			return c, err
		}
		c.GroupRules[id] = rule
	}
	for _, id := range groupIDs {
		if _, ok := c.GroupRules[id]; !ok {
			rule := instantEviction
			rule.QualityGrades = QualityGrades{}
			c.GroupRules[id] = rule
		}
	}
	if c.AccountSettings == nil {
		c.AccountSettings = []AccountSetting{}
	}
	selected := map[int64]bool{}
	for _, id := range c.AccountIDs {
		selected[id] = true
	}
	seenSettings := map[int64]bool{}
	fallbackByPlatform := map[string]int{}
	for i := range c.AccountSettings {
		setting := &c.AccountSettings[i]
		if setting.MaintenanceUntil < 0 || setting.MaintenanceUntil > 253402300799 {
			return c, errors.New("账号维护截止时间无效")
		}
		if setting.AccountID <= 0 || !selected[setting.AccountID] || seenSettings[setting.AccountID] {
			return c, errors.New("账号设置必须对应不重复的监控账号 ID")
		}
		seenSettings[setting.AccountID] = true
		if setting.Group == "" {
			setting.Group = "temporary"
		}
		if !containsGroup(setting.Group) {
			return c, errors.New("账号分组无效")
		}
		if setting.Platform != "" && !validPlatform(setting.Platform) {
			return c, errors.New("账号平台标识无效")
		}
		if setting.RateMode == "" || setting.RateMode == "account" {
			setting.RateMode = "upstream"
		}
		if setting.RateMode != "account" && setting.RateMode != "upstream" && setting.RateMode != "fixed" {
			return c, errors.New("账号倍率方案必须为 account、upstream 或 fixed")
		}
		if setting.FixedRate != nil && (!validNumber(*setting.FixedRate) || *setting.FixedRate > 1000000) {
			return c, errors.New("账号固定倍率必须为非负有限数")
		}
		if setting.Group != "temporary" && setting.RateMode == "fixed" && setting.FixedRate == nil {
			return c, errors.New("固定倍率方案必须填写倍率")
		}
		if setting.Fallback {
			if setting.Group == "temporary" {
				return c, errors.New("临时组账号不能设置托底资格")
			}
			platform := setting.Platform
			if platform == "unknown" {
				platform = ""
			}
			fallbackByPlatform[platform]++
			if fallbackByPlatform[platform] > 2 {
				if platform == "" {
					platform = "未知"
				}
				return c, fmt.Errorf("平台 %s 最多设置 2 个托底账号", platform)
			}
		}
	}
	unknownFallbacks := fallbackByPlatform[""]
	for platform, count := range fallbackByPlatform {
		if platform == "" {
			continue
		}
		if count+unknownFallbacks > 2 {
			return c, fmt.Errorf("平台 %s 的托底账号与未知平台账号合计不能超过 2 个", platform)
		}
	}
	if c.GroupPriorities == nil {
		c.GroupPriorities = DefaultGroupPriorities()
	}
	for _, id := range groupIDs {
		priority, ok := c.GroupPriorities[id]
		if !ok {
			c.GroupPriorities[id] = DefaultGroupPriorities()[id]
			continue
		}
		if priority < 0 || priority > 10000 {
			return c, errors.New("调用组优先级必须在 0 与 10000 之间")
		}
	}
	for id := range c.GroupPriorities {
		if !containsGroup(id) {
			return c, errors.New("调用组优先级包含无效分组")
		}
	}
	c.GroupPriorities["temporary"] = 99
	for platform, priorities := range c.PlatformGroupPriorities {
		if !validPlatform(platform) {
			return c, errors.New("平台标识无效")
		}
		if priorities == nil {
			priorities = map[string]int{}
		}
		for group, priority := range priorities {
			if !containsGroup(group) || priority < 0 || priority > 10000 {
				return c, errors.New("平台调用组优先级无效")
			}
		}
		for _, group := range groupIDs {
			if _, ok := priorities[group]; !ok {
				priorities[group] = c.GroupPriorities[group]
			}
		}
		priorities["temporary"] = 99
		c.PlatformGroupPriorities[platform] = priorities
	}
	for platform, rules := range c.PlatformGroupRules {
		if !validPlatform(platform) {
			return c, errors.New("平台标识无效")
		}
		if rules == nil {
			rules = map[string]Rule{}
		}
		for group, rule := range rules {
			if !containsGroup(group) {
				return c, errors.New("平台异常条件包含无效分组")
			}
			rule = NormalizeRule(rule)
			rule.QualityGrades = QualityGrades{}
			rule.InstantEvictionEnabled = instantEviction.InstantEvictionEnabled
			rule.InstantEvictionSamples = instantEviction.InstantEvictionSamples
			rule.InstantEvictionTTFTMs = instantEviction.InstantEvictionTTFTMs
			rule.InstantEvictionCacheRatio = instantEviction.InstantEvictionCacheRatio
			rule.InstantEvictionHits = instantEviction.InstantEvictionHits
			rule.RecoverySamples, rule.RecoverySeconds = 1, 0
			if err := validateRule(rule); err != nil {
				return c, err
			}
			rules[group] = rule
		}
		for _, group := range groupIDs {
			if _, ok := rules[group]; !ok {
				rule := c.GroupRules[group]
				rule.InstantEvictionEnabled = instantEviction.InstantEvictionEnabled
				rule.InstantEvictionSamples = instantEviction.InstantEvictionSamples
				rule.InstantEvictionTTFTMs = instantEviction.InstantEvictionTTFTMs
				rule.InstantEvictionCacheRatio = instantEviction.InstantEvictionCacheRatio
				rule.InstantEvictionHits = instantEviction.InstantEvictionHits
				rules[group] = rule
			}
		}
		c.PlatformGroupRules[platform] = rules
	}
	for platform, grades := range c.PlatformQualityGrades {
		if !validPlatform(platform) {
			return c, errors.New("平台质量规则的平台标识无效")
		}
		if err := validateQualityGrades(grades); err != nil {
			return c, err
		}
	}
	for platform, limit := range c.PlatformFallbackLimit {
		if !validPlatform(platform) || limit < 0 || limit > 2 {
			return c, errors.New("平台托底次数须为 0–2")
		}
	}
	if c.AutomationEnabled && c.PreviewMode {
		return c, errors.New("调度预演与自动管理不能同时启用")
	}
	c.AccountRequest.Model = strings.TrimSpace(c.AccountRequest.Model)
	c.AccountRequest.Prompt = strings.TrimSpace(c.AccountRequest.Prompt)
	c.AccountRequest.Token = strings.TrimSpace(c.AccountRequest.Token)
	if len(c.AccountRequest.Prompt) > 30000 || len(c.AccountRequest.Model) > 200 ||
		len(c.AccountRequest.Token) > 128 || strings.ContainsAny(c.AccountRequest.Token, "\r\n") {
		return c, errors.New("账号请求参数无效或过长")
	}
	if r := c.AccountRequest; r.IsCommand() {
		if r.Token == "" || r.AccountID <= 0 || c.AdminURL == "" {
			return c, errors.New("账号请求需要有效账号、请求标识和已保存的管理连接")
		}
		if !seen[r.AccountID] {
			return c, errors.New("账号请求只能使用已监控的账号")
		}
		switch r.Mode {
		case "":
			if r.Prompt == "" || r.Samples != 0 {
				return c, errors.New("普通账号请求需要填写提示词，不能指定指纹采样次数")
			}
		case RequestModeModels:
			if r.Prompt != "" || r.Model != "" || r.Samples != 0 {
				return c, errors.New("读取模型列表不能附带模型、提示词或采样次数")
			}
		case RequestModeDubias:
			if r.Prompt != "" || (r.Samples != 1 && r.Samples != 3) {
				return c, errors.New("Dubias 指纹检测只支持采样 1 次或 3 次，不能指定自定义提示词")
			}
		default:
			return c, errors.New("不支持的账号请求模式")
		}
	}
	if c.AutomationEnabled || c.PreviewMode {
		if c.AdminURL == "" || len(c.AccountIDs) == 0 || c.ExecutorHostname == "" {
			return c, errors.New("自动管理需要管理连接、账号列表和唯一执行节点主机名")
		}
	}
	return c, nil
}

var (
	feishuAppID      = regexp.MustCompile(`^cli_[A-Za-z0-9_-]{1,124}$`)
	feishuAppSecret  = regexp.MustCompile(`^[!-~]{1,256}$`)
	feishuReceiveIDs = map[string]*regexp.Regexp{
		"chat_id": regexp.MustCompile(`^oc_[A-Za-z0-9_-]{1,125}$`),
		"open_id": regexp.MustCompile(`^ou_[A-Za-z0-9_-]{1,125}$`),
	}
)

func (c *Config) normalizeFeishu() error {
	if c.FeishuSummaryHour < 0 || c.FeishuSummaryHour > 23 {
		return errors.New("飞书日报时间应为北京时间 0–23 点")
	}
	if c.FeishuCooldownSeconds == 0 {
		c.FeishuCooldownSeconds = 300
	}
	if c.FeishuCooldownSeconds < 30 || c.FeishuCooldownSeconds > 86400 {
		return errors.New("飞书通知冷却时间须为 30–86400 秒")
	}
	if c.FeishuReceiveIDType == "" {
		c.FeishuReceiveIDType = "chat_id"
	}
	idPattern := feishuReceiveIDs[c.FeishuReceiveIDType]
	if idPattern == nil {
		return errors.New("飞书接收类型须为群聊 chat_id 或个人 open_id")
	}
	// The host masks secret fields in its audit log. Keep the old webhook
	// only under a masked key until application delivery is enabled.
	if c.FeishuWebhook != "" {
		if c.FeishuWebhookSecret != "" && c.FeishuWebhookSecret != c.FeishuWebhook {
			return errors.New("飞书旧版 Webhook 配置冲突，请核对迁移设置")
		}
		c.FeishuWebhookSecret, c.FeishuWebhook = c.FeishuWebhook, ""
	}
	if c.FeishuWebhookSecret != "" && c.FeishuAppID == "" && c.FeishuAppSecret == "" && c.FeishuReceiveID == "" {
		c.FeishuNotifyEnabled = false
	}
	if c.FeishuNotifyEnabled && (c.FeishuAppID == "" || c.FeishuAppSecret == "" || c.FeishuReceiveID == "") {
		return errors.New("启用飞书通知时须填写 App ID、App Secret 和接收 ID")
	}
	if c.FeishuAppID != "" && !feishuAppID.MatchString(c.FeishuAppID) {
		return errors.New("飞书 App ID 格式无效，应以 cli_ 开头")
	}
	if c.FeishuAppSecret != "" && !feishuAppSecret.MatchString(c.FeishuAppSecret) {
		return errors.New("飞书 App Secret 格式无效，请检查长度和空白字符")
	}
	if c.FeishuReceiveID != "" && !idPattern.MatchString(c.FeishuReceiveID) {
		return errors.New("飞书接收 ID 格式无效，群聊应以 oc_ 开头，个人应以 ou_ 开头")
	}
	if c.FeishuNotifyEnabled {
		c.FeishuWebhookSecret, c.FeishuSecret = "", ""
	}
	return nil
}

// NormalizeRule applies the current defaults to configuration and stored policy.
func NormalizeRule(r Rule) Rule {
	d := defaultRule()
	if r.ExclusiveMinCacheRatio == 0 {
		r.ExclusiveMinCacheRatio = d.ExclusiveMinCacheRatio
	}
	if r.ExclusiveMaxAverageFirstTokenMs == 0 {
		r.ExclusiveMaxAverageFirstTokenMs = d.ExclusiveMaxAverageFirstTokenMs
	}
	// Accept previously valid settings without changing the fixed window size.
	if r.MinRequests >= 0 && r.MinRequests <= 20 {
		r.MinRequests = QualityWindowRequests
	}
	if r.MinInputTokens == 0 {
		r.MinInputTokens = d.MinInputTokens
	}
	if r.QualityWindowSeconds == 0 {
		r.QualityWindowSeconds = d.QualityWindowSeconds
	}
	if r.InstantEvictionSamples == 0 {
		r.InstantEvictionSamples = d.InstantEvictionSamples
	}
	if r.InstantEvictionTTFTMs == 0 {
		r.InstantEvictionTTFTMs = d.InstantEvictionTTFTMs
	}
	if r.InstantEvictionCacheRatio == 0 {
		r.InstantEvictionCacheRatio = d.InstantEvictionCacheRatio
	}
	if r.InstantEvictionHits == 0 {
		r.InstantEvictionHits = d.InstantEvictionHits
	}
	if r.TriggerSamples == 0 {
		r.TriggerSamples = d.TriggerSamples
	}
	// Recovery is decided by one complete healthy account window. Retain the
	// legacy fields for configuration compatibility but no longer use them.
	r.RecoverySamples, r.RecoverySeconds = 1, 0
	// Old one-poll rules must not bypass independent-window confirmation.
	if r.TriggerSamples == 1 {
		r.TriggerSamples = 2
	}
	r.ConfirmationSeconds = 0
	if r.CooldownSeconds == 0 {
		r.CooldownSeconds = d.CooldownSeconds
	}
	if r.PriorityPenalty == 0 {
		r.PriorityPenalty = d.PriorityPenalty
	}
	if r.Action == "" {
		r.Action = d.Action
	}
	return r
}

func validateRule(r Rule) error {
	if !validNumber(r.MaxRateMultiplier) || r.MaxRateMultiplier > 1000000 ||
		!validNumber(r.MinCacheRatio) || r.MinCacheRatio > 1 || !validNumber(r.MaxAverageFirstTokenMs) || r.MaxAverageFirstTokenMs > 3600000 ||
		!validNumber(r.ExclusiveRateBelow) || r.ExclusiveRateBelow > 1000000 {
		return errors.New("倍率上限须为非负有限数，缓存下限须为 0–1，首字时间上限须为 0–3600000 毫秒，倍率下限须为非负有限数")
	}
	if !validNumber(r.ExclusiveMinCacheRatio) || r.ExclusiveMinCacheRatio > 1 ||
		!validNumber(r.ExclusiveMaxAverageFirstTokenMs) || r.ExclusiveMaxAverageFirstTokenMs > 3600000 {
		return errors.New("独占缓存下限须为 0–1，独占首字时间上限须为 0–3600000 毫秒；0 使用默认值")
	}
	if r.MinRequests != QualityWindowRequests {
		return fmt.Errorf("调用窗口固定为 %d 次；旧版调用样本数配置须为 1–20", QualityWindowRequests)
	}
	if r.QualityWindowSeconds < 60 || r.QualityWindowSeconds > 86400 {
		return errors.New("采样窗口最长时长须为 60–86400 秒")
	}
	if r.InstantEvictionSamples < 1 || r.InstantEvictionSamples > QualityWindowRequests ||
		r.InstantEvictionHits < 1 || r.InstantEvictionHits > r.InstantEvictionSamples ||
		!validNumber(r.InstantEvictionCacheRatio) || r.InstantEvictionCacheRatio > 1 ||
		r.InstantEvictionTTFTMs < 1000 || r.InstantEvictionTTFTMs > 3600000 {
		return fmt.Errorf("实时切除窗口须为 1–%d 次，命中数须为 1–窗口大小，缓存门限须为 0–1，首字时间门限须为 1000–3600000 毫秒", QualityWindowRequests)
	}
	if r.MinInputTokens < 1 || r.MinInputTokens > MaxMinInputTokens {
		return fmt.Errorf("最小输入上下文须为 1–%d token", MaxMinInputTokens)
	}
	if r.TriggerSamples < 1 || r.TriggerSamples > 100 || r.CooldownSeconds < 30 || r.CooldownSeconds > 86400 {
		return errors.New("连续次数须为 1–100，重试基准须为 30–86400 秒")
	}
	if r.Action != "pause" && r.Action != "deprioritize" {
		return errors.New("动作必须为 pause 或 deprioritize")
	}
	return nil
}

func validateQualityGrades(grades QualityGrades) error {
	for _, threshold := range [...]QualityThreshold{grades.Healthy, grades.Good, grades.Fair} {
		if !validNumber(threshold.MinCacheRatio) || threshold.MinCacheRatio > 1 ||
			threshold.MaxFirstTokenMs < 1 || threshold.MaxFirstTokenMs > 3600000 {
			return errors.New("质量等级的缓存下限须为 0–100%，首字上限须为 1–3600000 ms")
		}
	}
	if grades.Healthy.MinCacheRatio < grades.Good.MinCacheRatio || grades.Good.MinCacheRatio < grades.Fair.MinCacheRatio ||
		grades.Healthy.MaxFirstTokenMs > grades.Good.MaxFirstTokenMs || grades.Good.MaxFirstTokenMs > grades.Fair.MaxFirstTokenMs {
		return errors.New("质量等级从优秀到一般，缓存下限不得升高，首字上限不得降低")
	}
	return nil
}

var platformPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func validPlatform(s string) bool { return platformPattern.MatchString(s) }

func (c Config) GroupRule(platform, group string) Rule {
	rule := c.Rule
	if scoped, ok := c.PlatformGroupRules[platform][group]; ok {
		rule = scoped
	} else if scoped, ok := c.GroupRules[group]; ok {
		rule = scoped
	}
	rule.QualityGrades = c.Rule.QualityGrades
	if grades, ok := c.PlatformQualityGrades[platform]; ok {
		rule.QualityGrades = grades
	}
	if rule.QualityGrades == (QualityGrades{}) {
		rule.QualityGrades = DefaultQualityGrades()
	}
	return rule
}
func (c Config) FallbackLimit(platform string) int {
	if limit, ok := c.PlatformFallbackLimit[platform]; ok {
		return limit
	}
	return 2
}
func (c Config) GroupPriority(platform, group string) int {
	if group == "temporary" {
		return 99
	}
	if p, ok := c.PlatformGroupPriorities[platform][group]; ok {
		return p
	}
	if p, ok := c.GroupPriorities[group]; ok {
		return p
	}
	return DefaultGroupPriorities()[group]
}

func containsGroup(id string) bool {
	for _, known := range groupIDs {
		if id == known {
			return true
		}
	}
	return false
}

func validNumber(value float64) bool {
	return value >= 0 && !math.IsNaN(value) && !math.IsInf(value, 0)
}

func (c Config) JSON() []byte {
	raw, _ := json.Marshal(c)
	return raw
}
