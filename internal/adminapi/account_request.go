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
	Model string
	HTML  string
}

type AccountTextResult struct {
	RequestedModel string // The original model_id, before any mapping by the host.
	Model          string
	Text           string `json:"-"` // For local processing only. Never include raw replies in status.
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
			ID    string `json:"id"`
			Model string `json:"model"`
			Name  string `json:"name"`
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
		if id == "" || len(id) > 200 || seen[id] {
			continue
		}
		seen[id] = true
		models = append(models, AccountModel{ID: id, Name: strings.TrimSpace(object.Name)})
	}
	return models, nil
}

// Check the host's actual test route before issuing a billable request.
// OpenAI accounts default to Responses unless overridden or probed otherwise.
func (c *Client) checkPromptRoute(ctx context.Context, id int64, fingerprint bool) (map[string]any, error) {
	var profile struct {
		ID          int64  `json:"id"`
		Type        string `json:"type"`
		Platform    string `json:"platform"`
		Credentials struct {
			ModelMapping json.RawMessage `json:"model_mapping"`
		} `json:"credentials"`
		Extra struct {
			Mode      string `json:"openai_responses_mode"`
			Responses *bool  `json:"openai_responses_supported"`
		} `json:"extra"`
	}
	if err := c.request(ctx, http.MethodGet, fmt.Sprintf("/admin/accounts/%d", id), nil, nil, &profile); err != nil {
		return nil, err
	}
	if profile.ID != id || profile.Type != "apikey" || profile.Platform == "" {
		return nil, errors.New("未发送：无法确认该账号是受支持的 API Key 账号")
	}
	switch profile.Platform {
	case "openai":
		extra := profile.Extra
		if extra.Mode == "force_responses" || (extra.Mode != "force_chat_completions" &&
			(extra.Responses == nil || *extra.Responses)) {
			return nil, errors.New("未发送：宿主的 OpenAI Responses 测试固定发送 hi。请使用支持自定义内容的 Chat Completions 账号")
		}
	case "anthropic", "grok":
		return nil, errors.New("未发送：该平台的宿主文本测试不支持自定义请求内容")
	}
	if !fingerprint {
		return nil, nil
	}
	if profile.Platform != "openai" {
		return nil, errors.New("未发送：Dubias 指纹仅支持 OpenAI Chat Completions 的 API Key 账号")
	}
	var mapping map[string]any
	if raw := profile.Credentials.ModelMapping; len(raw) > 0 && json.Unmarshal(raw, &mapping) != nil {
		return nil, errors.New("未发送：无法确认该账号的模型映射")
	}
	return mapping, nil
}

// Sub2API checks for image generation before choosing the chat endpoint.
// Its account mapping uses an exact match, then the longest trailing-* prefix.
func fingerprintImageModel(model string, mapping map[string]any) bool {
	isImage := func(id string) bool {
		return strings.HasPrefix(strings.ToLower(strings.TrimSpace(id)), "gpt-image-")
	}
	if isImage(model) {
		return true
	}
	if mapped, ok := mapping[model].(string); ok {
		return isImage(mapped)
	}
	var longest, target string
	for pattern, value := range mapping {
		mapped, ok := value.(string)
		if !ok {
			continue
		}
		if prefix, ok := strings.CutSuffix(pattern, "*"); ok && len(pattern) > len(longest) && strings.HasPrefix(model, prefix) {
			longest, target = pattern, mapped
		}
	}
	return isImage(target)
}

// RunAccountRequest returns a complete HTML document for the preview.
func (c *Client) RunAccountRequest(ctx context.Context, id int64, request AccountRequest) (AccountRequestResult, error) {
	reply, err := c.RunAccountText(ctx, id, request)
	if err != nil {
		return AccountRequestResult{}, err
	}
	document, err := ExtractHTMLDocument(reply.Text, AccountRequestMaxHTML)
	if err != nil {
		return AccountRequestResult{}, err
	}
	return AccountRequestResult{Model: reply.Model, HTML: document}, nil
}

// RunAccountText executes the host's account test endpoint. That endpoint
// uses the account credentials and returns SSE events; only explicit content
// events are collected. The request can consume the account's quota.
func (c *Client) RunAccountText(ctx context.Context, id int64, request AccountRequest) (AccountTextResult, error) {
	mapping, err := c.checkPromptRoute(ctx, id, request.Fingerprint)
	if err != nil {
		return AccountTextResult{}, err
	}
	if request.Fingerprint {
		request.Model = strings.TrimSpace(request.Model)
		if request.Model != "" && fingerprintImageModel(request.Model, mapping) {
			return AccountTextResult{}, errors.New("未发送：Dubias 指纹需要文本模型，不能使用图片模型")
		}
	}
	if request.Model == "" {
		models, err := c.AccountModels(ctx, id)
		if err != nil {
			return AccountTextResult{}, err
		}
		for _, model := range models {
			if !request.Fingerprint || !fingerprintImageModel(model.ID, mapping) {
				request.Model = model.ID
				break
			}
		}
		if request.Model == "" {
			if request.Fingerprint {
				return AccountTextResult{}, errors.New("未发送：该账号没有可用于 Dubias 指纹的文本模型")
			}
			return AccountTextResult{}, errors.New("该账号没有可用模型")
		}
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
			return AccountTextResult{}, fmt.Errorf("账号请求超时：%w", context.DeadlineExceeded)
		}
		return AccountTextResult{}, errors.New("账号请求连接失败或超时")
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
			Type    string `json:"type"`
			Text    string `json:"text"`
			Model   string `json:"model"`
			Success bool   `json:"success"`
		}
		if json.Unmarshal([]byte(payload), &event) != nil {
			return AccountTextResult{}, errors.New("宿主响应格式不完整，已停止预览")
		}
		if event.Model != "" {
			result.Model = event.Model
		}
		switch event.Type {
		case "content":
			if content.Len()+len(event.Text) > 2*AccountRequestMaxHTML {
				return AccountTextResult{}, errors.New("账号响应内容过长，已停止接收")
			}
			content.WriteString(event.Text)
		case "error":
			return AccountTextResult{}, errors.New("宿主账号测试失败，请在宿主中检查账号状态和模型权限")
		case "test_complete":
			if !event.Success {
				return AccountTextResult{}, errors.New("宿主账号请求未成功")
			}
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
