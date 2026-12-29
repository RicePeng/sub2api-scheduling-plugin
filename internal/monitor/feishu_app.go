package monitor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"sub2api.local/cache-manager/internal/config"
)

const (
	feishuTokenURL   = "https://accounts.feishu.cn/oauth/v3/token"
	feishuMessageURL = "https://open.feishu.cn/open-apis/im/v1/messages"
)

// Only the current notifier owns the tenant token. It is never serialized.
type feishuToken struct {
	value     string
	expiresAt time.Time
}

type feishuResponse struct {
	Code        *int   `json:"code"`
	AccessToken string `json:"access_token"`
	ExpiresIn   int    `json:"expires_in"`
	TokenType   string `json:"token_type"`
	Data        struct {
		MessageID string `json:"message_id"`
	} `json:"data"`
}

// TestFeishu uses only the saved destination supplied by the plugin. It neither
// reads nor changes the automatic notifier's tenant token or alert cooldowns.
func TestFeishu(ctx context.Context, c config.Config) (string, error) {
	return testFeishu(ctx, c, nil)
}

func testFeishu(ctx context.Context, c config.Config, client *http.Client) (string, error) {
	if c.PreviewMode {
		return "", errors.New("调度预演期间暂停发送飞书消息")
	}
	settings := notificationSettings(c)
	if settings.appID == "" || settings.appSecret == "" || settings.receiveID == "" {
		return "", errors.New("请先保存飞书应用凭据和接收 ID")
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	// A fresh token means that even a rejected message is never retried.
	state, message := deliverFeishu(ctx, client, settings, "Sub2API 调度插件测试消息\n应用机器人发送测试，无需处理。", time.Now().UTC(), &feishuToken{})
	if state != "sent" {
		return "", errors.New(message)
	}
	return "飞书已接受测试消息，请在目标会话中确认", nil
}

func deliverFeishu(ctx context.Context, client *http.Client, settings feishuSettings, text string, now time.Time, token *feishuToken) (string, string) {
	httpClient := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if client != nil {
		httpClient.Transport = client.Transport
	}
	// The IM API expects a JSON-encoded string inside the message envelope.
	content, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		return "failed", "飞书消息编码失败"
	}
	body := map[string]string{"receive_id": settings.receiveID, "msg_type": "text", "content": string(content)}
	endpoint := feishuMessageURL + "?receive_id_type=" + url.QueryEscape(settings.receiveIDType)
	cached := token.value != "" && now.Add(time.Minute).Before(token.expiresAt)
	for {
		if !cached {
			*token = feishuToken{}
			auth, err := feishuPost(ctx, httpClient, feishuTokenURL, "", map[string]string{
				"grant_type": "client_credentials", "client_id": settings.appID,
				"client_secret": settings.appSecret, "scope": "im:message:send_as_bot",
			})
			if err != nil {
				return "failed", "飞书应用认证失败，" + err.Error()
			}
			if *auth.Code != 0 {
				return "failed", feishuFailure(*auth.Code)
			}
			if auth.AccessToken == "" || auth.ExpiresIn <= 0 || !strings.EqualFold(auth.TokenType, "Bearer") ||
				strings.ContainsAny(auth.AccessToken, " \t\r\n") {
				return "failed", "飞书应用未返回有效的访问令牌"
			}
			*token = feishuToken{value: auth.AccessToken, expiresAt: now.Add(time.Duration(auth.ExpiresIn) * time.Second)}
		}
		result, err := feishuPost(ctx, httpClient, endpoint, token.value, body)
		if err != nil {
			return "failed", "飞书消息未确认，" + err.Error()
		}
		// Only retry after an explicit rejection of a cached token. A timeout
		// or an ambiguous response could mean the message was already sent.
		if *result.Code == 99991663 || *result.Code == 99991665 {
			*token = feishuToken{}
			if cached {
				cached = false
				continue
			}
		}
		if *result.Code != 0 {
			return "failed", feishuFailure(*result.Code)
		}
		if strings.TrimSpace(result.Data.MessageID) == "" {
			return "failed", "飞书未返回消息 ID，无法确认发送结果"
		}
		return "sent", "飞书应用消息已发送"
	}
}

// Never include a response body, request payload, token or raw transport error
// in the delivery status. Feishu also returns structured errors on HTTP 4xx.
func feishuPost(ctx context.Context, client *http.Client, endpoint, token string, payload map[string]string) (feishuResponse, error) {
	var result feishuResponse
	body, err := json.Marshal(payload)
	if err != nil {
		return result, errors.New("请求编码失败")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return result, errors.New("无法创建请求")
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return result, errors.New("请检查网络连接或超时设置")
	}
	defer resp.Body.Close()
	// OAuth v3 tokens are JWTs and can exceed 4 KiB.
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&result)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if resp.StatusCode < 400 || resp.StatusCode >= 500 || decodeErr != nil || result.Code == nil || *result.Code == 0 {
			return result, fmt.Errorf("接口返回 HTTP %d", resp.StatusCode)
		}
	}
	if decodeErr != nil || result.Code == nil {
		return result, errors.New("接口响应格式无效")
	}
	return result, nil
}

func feishuFailure(code int) string {
	switch code {
	case 20002, 20048:
		return "飞书应用凭据无效，请检查 App ID 和 App Secret"
	case 20009, 20069, 99991662:
		return "请检查飞书应用是否已发布、安装并启用"
	case 20068, 230027, 99991672, 99991676:
		return "请为应用开通 im:message:send_as_bot 权限，并发布生效"
	case 99991663, 99991665:
		return "飞书应用访问令牌无效，请检查应用状态"
	case 230006:
		return "请在飞书自建应用中启用机器人能力"
	case 230002:
		return "请先将应用机器人加入目标群聊"
	case 230013:
		return "接收人不在飞书应用可用范围内"
	case 230018, 230035:
		return "请检查目标会话的发言权限和通信限制"
	case 230034, 99992351:
		return "请检查飞书接收对象类型和接收 ID"
	case 230020:
		return "飞书消息发送过于频繁，请稍后重试"
	default:
		return fmt.Sprintf("飞书应用接口返回错误码 %d", code)
	}
}
