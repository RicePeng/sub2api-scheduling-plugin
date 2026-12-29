package adminapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"
)

const AccountRequestMaxHTML = 256 * 1024

type AccountModel struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

type AccountRequest struct {
	Model       string
	Prompt      string
	Fingerprint bool
}

type AccountRequestResult struct {
	Model  string
	HTML   string
	Text   string
	Format string
	Notice string
	Usage  *RequestUsage
}

// Unreported values, including a missing total, must not look like zero usage.
type RequestUsage struct {
	InputTokens  *int64 `json:"input_tokens,omitempty"`
	OutputTokens *int64 `json:"output_tokens,omitempty"`
	TotalTokens  *int64 `json:"total_tokens,omitempty"`
}

type AccountTextResult struct {
	RequestedModel string // The original model_id, before any mapping by the host.
	Model          string
	Text           string `json:"-"` // Only custom replies may be promoted to the UI, never fingerprint samples.
	Usage          *RequestUsage
}

// AccountModels reads the host account model list. Optional entries in the
// host's envelope are tolerated because some versions return strings while
// newer ones return objects.
func (c *Client) AccountModels(ctx context.Context, id int64) ([]AccountModel, error) {
	var raw json.RawMessage
	if err := c.request(ctx, http.MethodGet, fmt.Sprintf("/admin/accounts/%d/models", id), nil, nil, &raw); err != nil {
		return nil, err
	}
	return decodeAccountModels(raw)
}

func decodeAccountModels(raw json.RawMessage) ([]AccountModel, error) {
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		var envelope struct {
			Models []json.RawMessage `json:"models"`
			Items  []json.RawMessage `json:"items"`
		}
		if json.Unmarshal(raw, &envelope) != nil {
			return nil, errors.New("管理 API 账号模型列表格式不兼容")
		}
		list = envelope.Models
		if list == nil {
			list = envelope.Items
		}
	}
	seen := map[string]bool{}
	models := []AccountModel{}
	for _, item := range list {
		var value string
		var object struct {
			ID          string `json:"id"`
			Model       string `json:"model"`
			Name        string `json:"name"`
			DisplayName string `json:"display_name"`
		}
		if json.Unmarshal(item, &value) == nil {
			object.ID = value
		} else if json.Unmarshal(item, &object) != nil {
			continue
		}
		id := strings.TrimSpace(object.ID)
		if id == "" {
			id = strings.TrimSpace(object.Model)
		}
		if id == "" || len(id) > 200 || strings.ContainsAny(id, "\r\n") || seen[id] {
			continue
		}
		if strings.TrimSpace(object.Name) == "" {
			object.Name = object.DisplayName
		}
		if len(object.Name) > 200 {
			object.Name = ""
		}
		seen[id] = true
		models = append(models, AccountModel{ID: id, Name: strings.TrimSpace(object.Name)})
	}
	return models, nil
}

type promptRoute struct {
	platform string
	mapping  map[string]string
}

// Only allow host test paths known to forward the prompt once. Adaptive
// providers can probe several endpoints, or choose a fixed-message test.
func (c *Client) checkPromptRoute(ctx context.Context, id int64, fingerprint bool) (*promptRoute, error) {
	var profile struct {
		ID          int64  `json:"id"`
		Type        string `json:"type"`
		Platform    string `json:"platform"`
		Credentials struct {
			ModelMapping json.RawMessage `json:"model_mapping"`
			Protocol     string          `json:"api_protocol"`
		} `json:"credentials"`
		Extra struct {
			Mode      string `json:"openai_responses_mode"`
			Responses *bool  `json:"openai_responses_supported"`
			Synthetic bool   `json:"synthetic_ui_test"`
		} `json:"extra"`
	}
	if err := c.request(ctx, http.MethodGet, fmt.Sprintf("/admin/accounts/%d", id), nil, nil, &profile); err != nil {
		return nil, err
	}
	if profile.ID != id || profile.Type != "apikey" || profile.Platform == "" {
		return nil, errors.New("未发送：无法确认该账号是受支持的 API Key 账号")
	}
	if profile.Extra.Synthetic {
		return nil, errors.New("未发送：宿主模拟账号不会向模型转发提示词")
	}
	if fingerprint && profile.Platform != "openai" {
		return nil, errors.New("未发送：Dubias 指纹仅支持 OpenAI Chat Completions 的 API Key 账号")
	}
	protocol := strings.TrimSpace(profile.Credentials.Protocol)
	switch profile.Platform {
	case "openai":
		extra := profile.Extra
		if extra.Mode == "force_responses" || (extra.Mode != "force_chat_completions" &&
			(extra.Responses == nil || *extra.Responses)) {
			return nil, errors.New("未发送：宿主的 OpenAI Responses 测试固定发送 hi。请使用支持自定义内容的 Chat Completions 账号")
		}
	case "gemini", "antigravity":
		// Antigravity's API Key test also depends on the original model ID.
	case "kimi", "zhipu", "deepseek", "minimax", "cline":
		// These providers default to Chat Completions in the host.
		if protocol != "" && protocol != "chat_completions" {
			return nil, errors.New("未发送：请在宿主中选择 Chat Completions 单一协议后再测试")
		}
	case "opencode_go", "command_code", "ollama_cloud":
		if protocol != "chat_completions" {
			return nil, errors.New("未发送：该账号需在宿主中明确指定 Chat Completions，自动路由可能忽略提示词或触发多次测试")
		}
	default:
		return nil, errors.New("未发送：无法确认该平台的宿主文本测试会转发自定义提示词")
	}
	route := &promptRoute{platform: profile.Platform}
	if raw := profile.Credentials.ModelMapping; len(raw) > 0 && json.Unmarshal(raw, &route.mapping) != nil {
		return nil, errors.New("未发送：无法确认该账号的模型映射")
	}
	for _, target := range route.mapping {
		if strings.TrimSpace(target) == "" {
			return nil, errors.New("未发送：无法确认该账号的模型映射")
		}
	}
	return route, nil
}

func imageModel(model string) bool {
	id := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(model)), "models/")
	if strings.HasPrefix(id, "gpt-image-") {
		return true
	}
	for _, family := range []string{"gemini-2.5-flash-image", "gemini-3-pro-image", "gemini-3.1-flash-image", "gemini-3.1-flash-lite-image", "gemini-nano-banana-3"} {
		if id == family || strings.HasPrefix(id, family+"-") {
			return true
		}
	}
	return false
}

func (r *promptRoute) mappedModel(model string) string {
	if target, ok := r.mapping[model]; ok {
		return target
	}
	// The Gemini account test only applies an exact mapping.
	if r.platform == "gemini" || r.platform == "antigravity" {
		return model
	}
	longest, target := "", model
	for pattern, mapped := range r.mapping {
		if prefix, ok := strings.CutSuffix(pattern, "*"); ok && len(pattern) > len(longest) && strings.HasPrefix(model, prefix) {
			longest, target = pattern, mapped
		}
	}
	return target
}

func (r *promptRoute) checkModel(model string) error {
	mapped := r.mappedModel(model)
	image := imageModel(model) || imageModel(mapped)
	switch r.platform {
	case "antigravity":
		if !strings.HasPrefix(model, "gemini-") {
			return errors.New("未发送：Antigravity API Key 仅在模型 ID 以 gemini- 开头时转发提示词")
		}
		// The host injects legacy aliases for the Gemini 3.1 Pro agent.
		switch model {
		case "gemini-3.1-pro", "gemini-3.1-pro-high", "gemini-3.1-pro-preview":
			image = image || imageModel(r.mapping["gemini-pro-agent"])
		}
	case "opencode_go", "command_code":
		// The model router maps once and the selected chat test maps again.
		image = image || imageModel(r.mappedModel(mapped))
		if r.platform == "opencode_go" {
			id := strings.ToLower(strings.TrimSpace(mapped))
			for _, prefix := range []string{"opencode-go/", "opencode_go/", "opencode/"} {
				id = strings.TrimPrefix(id, prefix)
			}
			if strings.HasPrefix(id, "gemini-") || strings.HasPrefix(id, "jev-") {
				return errors.New("未发送：OpenCode 的该模型不支持宿主 Chat Completions 测试")
			}
		}
	}
	if image {
		return errors.New("未发送：此请求需要文本模型，不能使用图片模型或其映射别名")
	}
	return nil
}

// AccountTextModels never calls the billable account test endpoint.
func (c *Client) AccountTextModels(ctx context.Context, id int64) ([]AccountModel, error) {
	route, err := c.checkPromptRoute(ctx, id, false)
	if err != nil {
		return nil, err
	}
	return c.textModels(ctx, id, route)
}

func (c *Client) textModels(ctx context.Context, id int64, route *promptRoute) ([]AccountModel, error) {
	models, err := c.AccountModels(ctx, id)
	if err != nil {
		return nil, err
	}
	text := models[:0]
	for _, model := range models {
		if route.checkModel(model.ID) == nil {
			text = append(text, model)
		}
	}
	if len(text) == 0 {
		return nil, errors.New("未发送：该账号没有可用的文本模型")
	}
	return text, nil
}

// A confirmed text response is useful even when it cannot be previewed as HTML.
func (c *Client) RunAccountRequest(ctx context.Context, id int64, request AccountRequest) (AccountRequestResult, error) {
	reply, err := c.RunAccountText(ctx, id, request)
	if err != nil {
		return AccountRequestResult{}, err
	}
	result := AccountRequestResult{Model: reply.Model, Usage: reply.Usage, Format: "text"}
	if len(reply.Text) > AccountRequestMaxHTML {
		end := AccountRequestMaxHTML
		for !utf8.RuneStart(reply.Text[end]) {
			end--
		}
		result.Text = strings.Clone(reply.Text[:end])
		result.Notice = "已收到回复，内容过长，仅显示前 256 KiB 文本。"
	} else if json.Valid([]byte(reply.Text)) {
		result.Format, result.Text = "json", reply.Text
	} else if document, err := ExtractHTMLDocument(reply.Text, AccountRequestMaxHTML); err == nil {
		result.Format, result.HTML = "html", document
	} else {
		result.Text = reply.Text
		if htmlStart.MatchString(reply.Text) || htmlEnd.MatchString(reply.Text) {
			result.Notice = "已收到回复，HTML 文档不完整，已按文本显示。"
		}
	}
	return result, nil
}

// RunAccountText executes the host's account test endpoint. That endpoint
// uses the account credentials and returns SSE events; only explicit content
// events are collected. The request can consume the account's quota.
func (c *Client) RunAccountText(ctx context.Context, id int64, request AccountRequest) (AccountTextResult, error) {
	route, err := c.checkPromptRoute(ctx, id, request.Fingerprint)
	if err != nil {
		return AccountTextResult{}, err
	}
	request.Model = strings.TrimSpace(request.Model)
	if request.Model == "" {
		models, err := c.textModels(ctx, id, route)
		if err != nil {
			return AccountTextResult{}, err
		}
		request.Model = models[0].ID
	} else if err := route.checkModel(request.Model); err != nil {
		return AccountTextResult{}, err
	}
	body, err := json.Marshal(map[string]string{"model_id": request.Model, "prompt": request.Prompt})
	if err != nil {
		return AccountTextResult{}, errors.New("账号请求参数无法编码")
	}
	endpoint := c.base + fmt.Sprintf("/admin/accounts/%d/test", id)
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return AccountTextResult{}, errors.New("管理地址无效")
	}
	httpRequest.Header.Set("x-api-key", c.key)
	httpRequest.Header.Set("Accept", "text/event-stream")
	httpRequest.Header.Set("Content-Type", "application/json")
	response, err := c.http.Do(httpRequest)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return AccountTextResult{}, fmt.Errorf("账号请求超时，请先核对用量再重试：%w", context.DeadlineExceeded)
		}
		return AccountTextResult{}, errors.New("账号请求连接失败或超时，请先核对用量再重试")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		switch response.StatusCode {
		case http.StatusUnauthorized:
			return AccountTextResult{}, errors.New("管理 API 未授权：请检查管理密钥")
		case http.StatusForbidden:
			return AccountTextResult{}, errors.New("管理 API 权限不足：当前密钥未开放账号测试")
		case http.StatusNotFound:
			return AccountTextResult{}, errors.New("管理 API、账号或账号测试接口不存在")
		default:
			return AccountTextResult{}, fmt.Errorf("账号请求返回 HTTP %d", response.StatusCode)
		}
	}
	result := AccountTextResult{RequestedModel: request.Model, Model: request.Model}
	var content strings.Builder
	complete := false
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 32*1024), 2*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var event struct {
			Type    string          `json:"type"`
			Text    string          `json:"text"`
			Model   string          `json:"model"`
			Success bool            `json:"success"`
			Usage   json.RawMessage `json:"usage"`
		}
		if json.Unmarshal([]byte(payload), &event) != nil {
			return AccountTextResult{}, errors.New("宿主响应格式不完整，请先核对用量再重试")
		}
		if event.Model != "" {
			result.Model = event.Model
		}
		switch event.Type {
		case "content":
			// Keep reading for the host's completion flag, even when only a
			// bounded prefix of a custom reply can be shown.
			remaining := AccountRequestMaxHTML + 1 - content.Len()
			if request.Fingerprint {
				remaining = 2*AccountRequestMaxHTML - content.Len()
				if len(event.Text) > remaining {
					return AccountTextResult{}, errors.New("指纹回复过长，已停止接收，请核对用量")
				}
			}
			content.WriteString(event.Text[:min(len(event.Text), remaining)])
		case "error":
			return AccountTextResult{}, errors.New("宿主账号测试失败，请在宿主中检查账号状态和模型权限")
		case "test_complete":
			if !event.Success {
				return AccountTextResult{}, errors.New("宿主账号请求未成功")
			}
			result.Usage = decodeRequestUsage(event.Usage)
			complete = true
		}
		if complete {
			break
		}
	}
	if !complete {
		return AccountTextResult{}, errors.New("账号响应中断，未收到宿主完成确认。请先核对用量再重试")
	}
	if content.Len() == 0 {
		return AccountTextResult{}, errors.New("宿主未返回可识别的账号响应内容")
	}
	result.Text = content.String()
	return result, nil
}

// Only use the terminal event's explicit per-request counters. The stock host
// may omit usage entirely. Nearby entries in the usage log can be unrelated.
func decodeRequestUsage(raw json.RawMessage) *RequestUsage {
	var u struct {
		RequestUsage
		PromptTokens     *int64 `json:"prompt_tokens"`
		CompletionTokens *int64 `json:"completion_tokens"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &u) != nil {
		return nil
	}
	if u.InputTokens == nil {
		u.InputTokens = u.PromptTokens
	}
	if u.OutputTokens == nil {
		u.OutputTokens = u.CompletionTokens
	}
	if u.RequestUsage == (RequestUsage{}) {
		return nil
	}
	for _, count := range []*int64{u.InputTokens, u.OutputTokens, u.TotalTokens} {
		if count != nil && *count < 0 {
			return nil
		}
	}
	return &u.RequestUsage
}

// Match byte offsets in the original text even when the model adds a
// Unicode preamble, Markdown fences or prose around the HTML document.
var htmlStart = regexp.MustCompile(`(?i)(?:<!doctype\s+html\s*>\s*)?<html(?:\s|>)`)
var htmlEnd = regexp.MustCompile(`(?i)</html\s*>`)

func ExtractHTMLDocument(text string, maxBytes int) (string, error) {
	start := htmlStart.FindStringIndex(text)
	if start == nil {
		return "", errors.New("账号响应中没有完整 HTML 文档")
	}
	end := htmlEnd.FindStringIndex(text[start[1]:])
	if end == nil {
		return "", errors.New("账号响应中的 HTML 文档不完整")
	}
	document := text[start[0] : start[1]+end[1]]
	if len(document) > maxBytes {
		return "", errors.New("账号响应 HTML 超过预览上限")
	}
	return document, nil
}
