package proxy

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/config"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
)

func TestUsageEffortAfterPayloadRules(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("CODEX_DISABLE_GENERATED_ATTESTATION", "true")
	old, run := WebsocketExecuteFunc, CurrentRuntimeSettings()
	defer func() { WebsocketExecuteFunc = old; ApplyRuntimeSettings(run) }()
	cfg := run
	cfg.CodexForceWebsocket = true
	ApplyRuntimeSettings(cfg)
	db := newTestModelRegistryDB(t)
	st := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 1})
	defer st.Stop()
	st.AddAccount(&auth.Account{DBID: 230, AccessToken: "fixture", PlanType: "pro", AccountID: "acct-local"})
	h := NewHandler(st, db, &config.Config{AllowAnonymousV1: true}, nil)
	router := gin.New()
	h.RegisterRoutes(router)
	withPayloadRules(t, `{"override":[{"models":["gpt-*"],"match":{"reasoning.effort":"medium"},"params":{"reasoning.effort":"high"}}]}`)
	WebsocketExecuteFunc = func(ctx context.Context, a *auth.Account, b []byte, session, route, key string, dc *DeviceProfileConfig, headers http.Header, pool string) (*http.Response, error) {
		if got := extractReasoningEffort(b); got != "high" {
			t.Errorf("outbound effort %q", got)
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("data: " + `{"type":"response.completed","response":{"id":"resp_local","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":10,"output_tokens":3,"total_tokens":13}}}` + "\n\n"))}, nil
	}
	for _, model := range []string{"gpt-6.2-sol", "gpt-6.3-astra"} {
		req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"`+model+`","input":"hello","reasoning":{"effort":"medium"},"stream":false}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatal(rec.Code)
		}
	}
	db.FlushUsageLogs()
	logs, err := db.ListUsageLogsByFilter(t.Context(), database.UsageLogFilter{Start: time.Now().Add(-time.Minute), End: time.Now().Add(time.Minute), IncludeCanceled: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 2 {
		t.Fatal(len(logs))
	}
	for _, r := range logs {
		if r.ReasoningEffort != "high" || r.RequestedReasoningEffort != "medium" {
			t.Fatalf("%s: actual=%s requested=%s", r.Model, r.ReasoningEffort, r.RequestedReasoningEffort)
		}
	}
}
