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
	"unicode/utf8"
)

func TestAccountModelsAcceptStringAndObjectEntries(t *testing.T) {
	for _, raw := range []string{
		`["gpt-5", {"id":"gpt-5","name":"GPT-5"}, "claude-sonnet"]`,
		`{"models":["gpt-5", {"model":"claude-sonnet","name":"Claude"}]}`,
	} {
		models, err := decodeAccountModels(json.RawMessage(raw))
		if err != nil || len(models) != 2 || models[0].ID != "gpt-5" || models[1].ID != "claude-sonnet" {
			t.Fatalf("decode %s => %+v, %v", raw, models, err)
		}
	}
}

func TestRunAccountRequestSendsPromptAndReturnsHTML(t *testing.T) {
	payload := "<!doctype html><html><body><svg id=\"pelican\"></svg></body></html>"
	var gotModel, gotPrompt string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/admin/accounts/7" {
			_, _ = w.Write([]byte(`{"code":0,"data":{"id":7,"type":"apikey","platform":"openai","extra":{"openai_responses_supported":false}}}`))
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != "/admin/accounts/7/test" || r.Header.Get("x-api-key") != "key" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var body struct {
			ModelID string `json:"model_id"`
			Prompt  string `json:"prompt"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("cannot decode request body")
		}
		gotModel, gotPrompt = body.ModelID, body.Prompt
		w.Header().Set("Content-Type", "text/event-stream")
		events := []string{
			`{"type":"test_start","model":"gpt-5"}`,
			`{"type":"content","text":"<!doctype html><html><body><svg id=\"pelican\"></svg></body></html>"}`,
			`{"type":"test_complete","success":true}`,
		}
		for _, event := range events {
			_, _ = w.Write([]byte("data: " + event + "\n\n"))
		}
	}))
	defer server.Close()
	client := New(server.URL, "key", 5*time.Second)
	defer client.Close()
	result, err := client.RunAccountRequest(context.Background(), 7, AccountRequest{Model: "gpt-5", Prompt: "draw a pelican"})
	if err != nil || gotModel != "gpt-5" || gotPrompt != "draw a pelican" || result.Model != "gpt-5" || result.HTML != payload ||
		result.Format != "html" || result.Text != "" || result.Usage != nil {
		t.Fatalf("request=%+v result=%+v error=%v", gotModel, result, err)
	}
}

func TestCustomReplyKeepsConfirmedTextAndExplicitUsage(t *testing.T) {
	for _, tc := range []struct {
		name, text, format string
		notice             bool
	}{
		{"plain", "OK", "text", false},
		{"json with embedded HTML", `{"answer":"<html>not a preview</html>"}`, "json", false},
		{"partial HTML", "<!doctype html><html><body>unfinished", "text", true},
		{"bounded multibyte text", strings.Repeat("词", AccountRequestMaxHTML/3+1), "text", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/admin/accounts/7" {
					fmt.Fprint(w, `{"code":0,"data":{"id":7,"type":"apikey","platform":"openai","extra":{"openai_responses_supported":false}}}`)
					return
				}
				if r.URL.Path != "/admin/accounts/7/test" || r.Method != http.MethodPost {
					t.Errorf("unexpected endpoint %s", r.URL.Path)
				}
				event, _ := json.Marshal(map[string]string{"type": "content", "text": tc.text})
				fmt.Fprintf(w, "data: %s\n\ndata: %s\n\n", event, `{"type":"test_complete","success":true,"usage":{"prompt_tokens":10,"completion_tokens":0}}`)
			}))
			defer server.Close()
			c := New(server.URL, "test", 5*time.Second)
			defer c.Close()
			result, err := c.RunAccountRequest(t.Context(), 7, AccountRequest{Model: "text", Prompt: "hello"})
			if err != nil || result.Format != tc.format || result.HTML != "" || (result.Notice != "") != tc.notice ||
				!utf8.ValidString(result.Text) || len(result.Text) > AccountRequestMaxHTML ||
				!strings.HasPrefix(tc.text, result.Text) || len(result.Text) < min(len(tc.text), AccountRequestMaxHTML-3) {
				t.Fatalf("unexpected reply: err=%v, format=%q, bytes=%d, notice=%q", err, result.Format, len(result.Text), result.Notice)
			}
			if result.Usage == nil || result.Usage.InputTokens == nil || *result.Usage.InputTokens != 10 ||
				result.Usage.OutputTokens == nil || *result.Usage.OutputTokens != 0 || result.Usage.TotalTokens != nil {
				t.Fatalf("wrong usage: %+v", result.Usage)
			}
		})
	}
}

func TestRunAccountTextReturnsOnlyConfirmedContent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/admin/accounts/7":
			_, _ = w.Write([]byte(`{"code":0,"data":{"id":7,"type":"apikey","platform":"openai","extra":{"openai_responses_mode":"force_chat_completions"}}}`))
		case "/admin/accounts/7/models":
			_, _ = w.Write([]byte(`{"code":0,"data":["model-a","model-b"]}`))
		case "/admin/accounts/7/test":
			var body map[string]string
			if r.Method != http.MethodPost || r.Header.Get("x-api-key") != "key" ||
				json.NewDecoder(r.Body).Decode(&body) != nil || body["model_id"] != "model-a" || body["prompt"] != "list numbers" {
				t.Error("expected a host test with the first available model and the supplied prompt")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte(`data: {"type":"test_start","model":"mapped-model","text":"ignored"}

data: {"type":"content","text":"11, 2"}

data: {"type":"content","text":"2, 33"}

data: {"type":"test_complete","success":true}

`))
		default:
			t.Errorf("unexpected request to %s", r.URL.Path)
		}
	}))
	defer server.Close()
	client := New(server.URL, "key", 5*time.Second)
	defer client.Close()
	result, err := client.RunAccountText(context.Background(), 7, AccountRequest{Prompt: "list numbers"})
	if err != nil || result.RequestedModel != "model-a" || result.Model != "mapped-model" || result.Text != "11, 22, 33" {
		t.Fatalf("unexpected text result: %v", err)
	}
	if data, err := json.Marshal(result); err != nil || strings.Contains(string(data), result.Text) {
		t.Fatal("raw account replies must not be included in JSON")
	}
}

func TestRunAccountRequestReportsSSEError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"code":0,"data":{"id":7,"type":"apikey","platform":"gemini"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"type\":\"error\",\"error\":\"upstream secret\"}\n\n"))
	}))
	defer server.Close()
	client := New(server.URL, "key", time.Second)
	defer client.Close()
	_, err := client.RunAccountRequest(context.Background(), 7, AccountRequest{Model: "gpt-5", Prompt: "test"})
	if err == nil || strings.Contains(err.Error(), "upstream secret") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExtractHTMLDocumentKeepsOnlyDocumentAndRejectsIncomplete(t *testing.T) {
	text := "İ 这是结果 Here is the file:\n```html\n<!doctype html><html><body>ok</body></html>\n```\nDone"
	document, err := ExtractHTMLDocument(text, 1024)
	if err != nil || document != "<!doctype html><html><body>ok</body></html>" {
		t.Fatalf("document=%q err=%v", document, err)
	}
	for _, invalid := range []string{"<html><body>missing close</body>", "<div>not a document</div>"} {
		if _, err := ExtractHTMLDocument(invalid, 1024); err == nil {
			t.Fatalf("accepted invalid HTML: %q", invalid)
		}
	}
	if _, err := ExtractHTMLDocument("<html>"+strings.Repeat("a", 100)+"</html>", 32); err == nil {
		t.Fatal("accepted oversized HTML")
	}
}

func TestUnsupportedPromptRouteNeverCallsModel(t *testing.T) {
	for _, extra := range []string{`{}`, `{"openai_responses_supported":true}`,
		`{"openai_responses_mode":"force_responses","openai_responses_supported":false}`} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/admin/accounts/7" {
				t.Errorf("unexpected request to %s", r.URL.Path)
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"id":7,"type":"apikey","platform":"openai","extra":` + extra + `}}`))
		}))
		client := New(server.URL, "key", time.Second)
		_, err := client.RunAccountRequest(context.Background(), 7, AccountRequest{Prompt: "test"})
		client.Close()
		server.Close()
		if err == nil || !strings.Contains(err.Error(), "未发送") {
			t.Fatalf("unsupported route %s: %v", extra, err)
		}
	}
}

func TestInterruptedResponseCannotBeReportedAsSuccessful(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"code":0,"data":{"id":7,"type":"apikey","platform":"gemini"}}`))
			return
		}
		_, _ = w.Write([]byte(`data: {"type":"content","text":"<html>partial</html>"}

`))
	}))
	defer server.Close()
	client := New(server.URL, "key", time.Second)
	defer client.Close()
	result, err := client.RunAccountRequest(context.Background(), 7, AccountRequest{Model: "test", Prompt: "test"})
	if err == nil || result.HTML != "" || result.Text != "" {
		t.Fatal("incomplete stream produced a successful preview")
	}
}
