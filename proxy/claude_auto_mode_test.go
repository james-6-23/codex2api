package proxy

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/codex2api/auth"
	"github.com/codex2api/config"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func TestClaudeOAuthMessagesPreservesAutoModeClassifier(t *testing.T) {
	t.Setenv("CODEX_TRANSPORT_MODE", "standard")
	const beta = "dangerous-tool-use-2026-09-03"
	const safeguards = `[{"type":"dangerous_tool_use","classifier_context":{"v":1,"permission_mode":"auto"}}]`
	const results = `[{"type":"dangerous_tool_use","status":{"type":"available","tool_uses":{"toolu_lookup":{"type":"evaluated","outcome":"not_flagged"}}}}]`
	const jsonResponse = `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-6","content":[{"type":"tool_use","id":"toolu_lookup","name":"lookup","input":{}}],"stop_reason":"tool_use","safeguard_results":` + results + `,"usage":{"input_tokens":2,"output_tokens":1}}`
	const streamResponse = `event: message_start
data: {"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-6","content":[],"usage":{"input_tokens":2,"output_tokens":0}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_lookup","name":"lookup","input":{}}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"tool_use","safeguard_results":` + results + `},"usage":{"output_tokens":1}}

event: message_stop
data: {"type":"message_stop"}

`
	for _, tc := range []struct {
		name        string
		stream      bool
		contentType string
		response    string
	}{
		{"json", false, "application/json", jsonResponse},
		{"sse", true, "text/event-stream", streamResponse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 1})
			t.Cleanup(store.Stop)
			account := &auth.Account{
				DBID: 811001, UpstreamType: auth.UpstreamClaude, AccessToken: "test-token",
				Status: auth.StatusReady, Models: []string{"claude-sonnet-4-6"},
			}
			store.AddAccount(account)
			handler := NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil)

			var sentBetas, sentSafeguards string
			installClaudeBoundaryTransport(t, account, func(req *http.Request) (*http.Response, error) {
				sent, err := io.ReadAll(req.Body)
				if err != nil {
					return nil, err
				}
				sentBetas = req.Header.Get("anthropic-beta")
				sentSafeguards = gjson.GetBytes(sent, "safeguards").Raw
				return &http.Response{
					StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {tc.contentType}},
					Body: io.NopCloser(strings.NewReader(tc.response)),
				}, nil
			})

			body := fmt.Sprintf(`{"model":"claude-sonnet-4-6","max_tokens":64,"messages":[{"role":"user","content":"Check the weather."}],"tools":[{"name":"lookup","input_schema":{"type":"object","properties":{}}}],"safeguards":%s,"stream":%t}`, safeguards, tc.stream)
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(body))
			c.Request.Header.Set("anthropic-beta", beta)
			handler.Messages(c)

			if !slices.Contains(strings.Split(sentBetas, ","), beta) || sentSafeguards != safeguards {
				t.Errorf("outbound classifier pair: anthropic-beta=%q safeguards=%s", sentBetas, sentSafeguards)
			}
			if recorder.Code != http.StatusOK || recorder.Body.String() != tc.response {
				t.Errorf("native classifier response changed: status=%d body=%s", recorder.Code, recorder.Body.String())
			}
		})
	}
}
