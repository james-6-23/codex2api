package proxy

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"

	"github.com/codex2api/auth"
	"github.com/codex2api/config"
	"github.com/codex2api/database"
)

// End to end through the translating handlers: a Chat Completions or Messages
// request with an explicit client session, relayed to an OpenAI Responses
// account, must reach the relay with the same per-key isolated prompt_cache_key
// the OAuth path derives. Without a session no key is synthesized.
func TestTranslatedRelayRequestsCarryIsolatedPromptCacheKey(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousSettings := CurrentRuntimeSettings()
	t.Cleanup(func() { ApplyRuntimeSettings(previousSettings) })
	settings := previousSettings
	settings.CodexForceWebsocket = false
	ApplyRuntimeSettings(settings)

	const apiKeyID int64 = 9750
	cacheKeys := make(chan string, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		cacheKeys <- gjson.GetBytes(body, "prompt_cache_key").String()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w,
			"data: {\"type\":\"response.output_text.delta\",\"delta\":\"relay-ok\"}\n\n"+
				"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_relay_cache\",\"status\":\"completed\",\"output\":[],\"usage\":{\"input_tokens\":1,\"output_tokens\":1,\"total_tokens\":2}}}\n\n",
		)
	}))
	t.Cleanup(upstream.Close)

	cases := []struct {
		name    string
		path    string
		body    string
		headers map[string]string
		want    string
		invoke  func(*Handler, *gin.Context)
	}{
		{
			name:    "chat with Session-Id",
			path:    "/v1/chat/completions",
			body:    `{"model":"gpt-4.1-direct","stream":true,"messages":[{"role":"user","content":"hi"}]}`,
			headers: map[string]string{"Session-Id": "chat-thread-1"},
			want:    IsolateCodexSessionID(apiKeyID, "chat-thread-1"),
			invoke:  func(h *Handler, c *gin.Context) { h.ChatCompletions(c) },
		},
		{
			name:    "messages with Claude Code session",
			path:    "/v1/messages",
			body:    `{"model":"gpt-4.1-direct","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"hi"}]}`,
			headers: map[string]string{"X-Claude-Code-Session-Id": "claude-thread-1"},
			want:    IsolateCodexSessionID(apiKeyID, "claude-thread-1"),
			invoke:  func(h *Handler, c *gin.Context) { h.Messages(c) },
		},
		{
			name:   "messages without session",
			path:   "/v1/messages",
			body:   `{"model":"gpt-4.1-direct","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"hi"}]}`,
			want:   "",
			invoke: func(h *Handler, c *gin.Context) { h.Messages(c) },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 2, MaxRetries: 0, MaxRateLimitRetries: 0})
			t.Cleanup(store.Stop)
			store.AddAccount(&auth.Account{
				DBID: 1, UpstreamType: auth.UpstreamOpenAIResponses, BaseURL: upstream.URL,
				APIKey: "test-relay-key", Models: []string{"gpt-4.1-direct"}, PlanType: "api",
			})
			h := NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil)

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
			c.Request.Header.Set("Content-Type", "application/json")
			for name, value := range tc.headers {
				c.Request.Header.Set(name, value)
			}
			c.Set(contextAPIKeyID, apiKeyID)
			tc.invoke(h, c)

			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
			}
			select {
			case got := <-cacheKeys:
				if got != tc.want {
					t.Fatalf("relay prompt_cache_key = %q, want %q", got, tc.want)
				}
			default:
				t.Fatal("relay upstream was not called")
			}
		})
	}
}
