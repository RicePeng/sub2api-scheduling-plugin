package adminapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAccountChecksTextRouteBeforeBilling(t *testing.T) {
	const chat = `"platform":"openai","extra":{"openai_responses_mode":"force_chat_completions"}`
	const aliases = `,"credentials":{"model_mapping":{"art":"gpt-image-2","bot-*":"GPT-IMAGE-1","bot-text-*":"text-model","bot-exact":"text-model"}}`
	const gemini = `"platform":"gemini","credentials":{"model_mapping":{"art":"models/GEMINI-3.1-FLASH-LITE-IMAGE-preview","words":"gemini-2.5-flash"}}`
	const pinned = `,"credentials":{"api_protocol":"chat_completions"}`
	for _, tc := range []struct {
		name, profile, model, models, wantModel string
	}{
		{"explicit image", chat, "GPT-IMAGE-2", "", ""},
		{"image alias", chat + aliases, "art", "", ""},
		{"image wildcard", chat + aliases, "bot-art", "", ""},
		{"null alias falls through to wildcard", chat + `,"credentials":{"model_mapping":{"art":null,"*":"gpt-image-2"}}`, "art", "", ""},
		{"text alias wins", chat + aliases, "bot-exact", "", "bot-exact"},
		{"first text model", chat + aliases, "", `["gpt-image-2","art","bot-art","bot-text-1","another"]`, "bot-text-1"},
		{"only images", chat + aliases, "", `["gpt-image-1","art"]`, ""},
		{"unreadable mapping", chat + `,"credentials":{"model_mapping":"unknown"}`, "text", "", ""},
		{"responses override", `"platform":"openai","extra":{"openai_responses_mode":"force_responses","openai_responses_supported":false}`, "text", "", ""},
		{"unconfirmed route", `"platform":"openai"`, "text", "", ""},
		{"Gemini first text", gemini, "", `["gemini-2.5-flash-image","art","words"]`, "words"},
		{"Gemini image alias", gemini, "art", "", ""},
		{"Gemini banana with prefix", gemini, "models/GEMINI-nano-banana-3-preview", "", ""},
		{"Gemini only images", gemini, "", `["gemini-3-pro-image","gemini-3.1-flash-image-preview","art"]`, ""},
		{"Gemini malformed mapping", `"platform":"gemini","credentials":{"model_mapping":{"art":false}}`, "art", "", ""},
		{"Gemini null mapping target", `"platform":"gemini","credentials":{"model_mapping":{"art":null}}`, "art", "", ""},
		{"Antigravity fixed probe", `"platform":"antigravity"`, "claude", "", ""},
		{"Antigravity Gemini text", `"platform":"antigravity"`, "", `["claude","gemini-3-pro-image","gemini-3-flash"]`, "gemini-3-flash"},
		{"Antigravity injected image alias", `"platform":"antigravity","credentials":{"model_mapping":{"gemini-pro-agent":"gemini-3-pro-image"}}`, "gemini-3.1-pro", "", ""},
		{"unknown platform", `"platform":"unknown"` + pinned, "text", "", ""},
		{"synthetic fixed probe", `"platform":"gemini","extra":{"synthetic_ui_test":true}`, "text", "", ""},
		{"OpenCode automatic", `"platform":"opencode_go"`, "gpt-5", "", ""},
		{"OpenCode pinned Chat", `"platform":"opencode_go"` + pinned, "text", "", "text"},
		{"OpenCode unsupported model", `"platform":"opencode_go"` + pinned, "opencode/jev-1", "", ""},
		{"Command Code mapped twice", `"platform":"command_code","credentials":{"api_protocol":"chat_completions","model_mapping":{"a":"b","b":"gpt-image-2"}}`, "a", "", ""},
		{"Ollama adaptive", `"platform":"ollama_cloud","credentials":{"api_protocol":"adaptive"}`, "text", "", ""},
		{"DeepSeek pinned Responses", `"platform":"deepseek","credentials":{"api_protocol":"responses"}`, "text", "", ""},
		{"DeepSeek default Chat", `"platform":"deepseek"`, "text", "", "text"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/admin/accounts/7":
					fmt.Fprintf(w, `{"code":0,"data":{"id":7,"type":"apikey",%s}}`, tc.profile)
				case "/admin/accounts/7/models":
					if tc.models == "" {
						t.Error("unexpected model lookup")
					}
					fmt.Fprintf(w, `{"code":0,"data":%s}`, tc.models)
				case "/admin/accounts/7/test":
					var body map[string]string
					if tc.wantModel == "" || r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&body) != nil ||
						len(body) != 2 || body["model_id"] != tc.wantModel || body["prompt"] != "numbers" {
						t.Error("unexpected billable request")
					}
					fmt.Fprint(w, "data: {\"type\":\"content\",\"text\":\"1,2,3\"}\n\ndata: {\"type\":\"test_complete\",\"success\":true}\n\n")
				default:
					t.Errorf("unexpected endpoint %s", r.URL.Path)
				}
			}))
			defer server.Close()
			client := New(server.URL, "key", 5*time.Second)
			defer client.Close()
			for _, fingerprint := range []bool{true, false} {
				reply, err := client.RunAccountText(context.Background(), 7, AccountRequest{Model: tc.model, Prompt: "numbers", Fingerprint: fingerprint})
				if tc.wantModel == "" || (fingerprint && !strings.Contains(tc.profile, `"platform":"openai"`)) {
					if err == nil || !strings.Contains(err.Error(), "未发送") {
						t.Fatalf("expected preflight rejection, fingerprint=%t: %v", fingerprint, err)
					}
				} else if err != nil || reply.RequestedModel != tc.wantModel || reply.Text != "1,2,3" {
					t.Fatalf("unexpected reply, fingerprint=%t: %+v, %v", fingerprint, reply, err)
				}
			}
		})
	}
}
