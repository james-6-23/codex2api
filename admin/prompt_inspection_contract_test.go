package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/codex2api/config"
	"github.com/codex2api/proxy"
	"github.com/codex2api/security"
	"github.com/gin-gonic/gin"
)

// Exercise the split users see in the console: the same monitored request
// may produce a match event without creating an archived conversation.
func TestPromptInspectionMonitorAndArchiveContract(t *testing.T) {
	h, db := newTestAdminHandlerFixture(t)
	previous := proxy.CurrentRuntimeSettings()
	t.Cleanup(func() { proxy.ApplyRuntimeSettings(previous) })
	model := proxy.NewHandler(h.store, db, &config.Config{}, nil)
	t.Cleanup(model.CloseAPIKeyAuthCache)
	r := gin.New()
	h.RegisterRoutes(r)
	const route = "/v1/responses"
	const marker = "orchid-marker"
	const secret = "unrelated-private-sentence"
	body, err := json.Marshal(map[string]string{"model": "fixture", "input": secret + strings.Repeat(" harmless", 500) + " violet " + marker})
	if err != nil {
		t.Fatal(err)
	}
	r.POST(route, security.RequestSizeLimiter(1<<20), model.RecordModelRequest, func(c *gin.Context) {
		if model.InspectPromptFilterOpenAI(c, body, route, "fixture", nil) {
			t.Error("monitoring blocked the request")
			return
		}
		c.Data(http.StatusOK, "application/json", []byte(`{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"synthetic reply"}]}]}`))
	})
	call := func(method, path string, data []byte) {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		if method == http.MethodPut {
			req.Header.Set("X-Admin-Key", "admin-secret")
		}
		res := httptest.NewRecorder()
		r.ServeHTTP(res, req)
		if res.Code != http.StatusOK {
			t.Fatalf("%s %s returned %d: %s", method, path, res.Code, res.Body.String())
		}
	}
	for _, tc := range []struct {
		on              bool
		scope           string
		events, records int
	}{
		{false, "full", 0, 0}, {true, "events", 1, 0},
		{true, "snippets", 2, 0}, {true, "full", 3, 1},
		{false, "full", 3, 1}, // stopping affects new writes, not history
	} {
		settings, err := json.Marshal(map[string]any{
			"prompt_filter_enabled": tc.on, "prompt_filter_mode": "monitor", "prompt_filter_log_matches": true,
			"prompt_filter_sensitive_words": marker, "prompt_filter_review_enabled": false,
			"prompt_filter_advanced_config": `{"record_scope":"` + tc.scope + `"}`,
		})
		if err != nil {
			t.Fatal(err)
		}
		call(http.MethodPut, "/api/admin/settings", settings)
		call(http.MethodPost, route, body)
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		idle := db.WaitPromptFilterAuditIdle(ctx)
		cancel()
		if !idle {
			t.Fatal("audit queue did not drain")
		}
		logs, err := db.ListPromptFilterLogs(t.Context(), 10)
		if err != nil || len(logs) != tc.events {
			t.Fatalf("on=%t scope=%s events=%d want=%d err=%v", tc.on, tc.scope, len(logs), tc.events, err)
		}
		rows, err := db.ListPromptRequests(t.Context(), 0, 10)
		if err != nil || len(rows) != tc.records {
			t.Fatalf("on=%t scope=%s archives=%d want=%d err=%v", tc.on, tc.scope, len(rows), tc.records, err)
		}
		if tc.on && tc.scope != "full" {
			event := logs[0]
			if event.FullText != "" || strings.Contains(event.TextPreview+event.MatchContext, secret) {
				t.Fatalf("scope %s saved unrelated prompt text", tc.scope)
			}
			if tc.scope == "events" && (event.TextPreview != "" || event.MatchContext != "") {
				t.Fatal("metadata-only event contains prompt text")
			}
		}
	}
}
