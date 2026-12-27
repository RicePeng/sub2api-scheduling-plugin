package monitor

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestFeishuAppPersonalDelivery(t *testing.T) {
	now := time.Now()
	settings := feishuSettings{appID: "cli_test", appSecret: "app-secret", receiveIDType: "open_id", receiveID: "ou_test"}
	longToken := "header." + strings.Repeat("x", 5000) + ".signature"
	type exchange struct {
		bearer string // Empty for the OAuth request.
		status int
		body   string
	}
	refresh := exchange{"", 200, fmt.Sprintf(`{"code":0,"access_token":%q,"expires_in":7200,"token_type":"Bearer"}`, longToken)}
	sent := exchange{longToken, 200, `{"code":0,"data":{"message_id":"om_test"}}`}
	for _, tc := range []struct {
		name      string
		remaining time.Duration
		steps     []exchange
		wantState string
	}{
		{"refresh before expiry", 30 * time.Second, []exchange{refresh, sent}, "sent"},
		{"refresh rejected cached token", time.Hour, []exchange{
			{"cached-token", 401, `{"code":99991663}`}, refresh, sent,
		}, "sent"},
		{"stop after one refresh", time.Hour, []exchange{
			{"cached-token", 400, `{"code":99991665}`}, refresh, {longToken, 400, `{"code":99991665}`},
		}, "failed"},
		{"permission denied", time.Hour, []exchange{
			{"cached-token", 400, `{"code":99991672,"msg":"app-secret cached-token"}`},
		}, "failed"},
		{"missing message ID", time.Hour, []exchange{
			{"cached-token", 200, `{"code":0,"msg":"app-secret cached-token","data":{}}`},
		}, "failed"},
		{"reject OAuth redirect", 0, []exchange{{"", 307, refresh.body}}, "failed"},
		{"reject message redirect", time.Hour, []exchange{{"cached-token", 307, sent.body}}, "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			token := feishuToken{value: "cached-token", expiresAt: now.Add(tc.remaining)}
			calls := 0
			client := &http.Client{Transport: feishuAlertTransport(func(r *http.Request) (*http.Response, error) {
				defer r.Body.Close()
				if calls >= len(tc.steps) {
					t.Fatal("unexpected retry or redirect")
				}
				step := tc.steps[calls]
				calls++
				if step.bearer == "" {
					if r.URL.String() != feishuTokenURL || r.Header.Get("Authorization") != "" {
						t.Fatal("expected token refresh without a bearer credential")
					}
				} else {
					var body map[string]string
					if r.URL.String() != feishuMessageURL+"?receive_id_type=open_id" ||
						r.Header.Get("Authorization") != "Bearer "+step.bearer ||
						json.NewDecoder(r.Body).Decode(&body) != nil || body["receive_id"] != settings.receiveID {
						t.Fatal("wrong personal destination or bearer credential")
					}
				}
				resp := &http.Response{StatusCode: step.status, Body: io.NopCloser(strings.NewReader(step.body))}
				if step.status == http.StatusTemporaryRedirect {
					resp.Header = http.Header{"Location": {"https://redirect.invalid/"}}
				}
				return resp, nil
			})}
			state, message := deliverFeishu(t.Context(), client, settings, "告警", now, &token)
			if calls != len(tc.steps) || state != tc.wantState || message == "" {
				t.Fatalf("got %d calls and state %q, want %d and %q", calls, state, len(tc.steps), tc.wantState)
			}
			if strings.Contains(message, settings.appSecret) || strings.Contains(message, "cached-token") || strings.Contains(message, longToken) {
				t.Fatal("credential leaked in delivery status")
			}
		})
	}
}
