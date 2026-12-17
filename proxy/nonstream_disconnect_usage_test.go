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

func TestNonStreamDisconnectSettlesUsageOnce(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("CODEX_DISABLE_GENERATED_ATTESTATION", "true")
	prev, oldResin, oldDrain := CurrentRuntimeSettings(), GetResinConfig(), nonStreamDrain
	defer func() { ApplyRuntimeSettings(prev); SetResinConfig(oldResin); nonStreamDrain = oldDrain }()
	cfg := prev
	cfg.CodexForceWebsocket = false
	cfg.ContinuousRetryPolicy = database.ContinuousRetryPolicy{}
	ApplyRuntimeSettings(cfg)
	nonStreamDrain = time.Second
	started, release := make(chan struct{}, 2), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		started <- struct{}{}
		select {
		case <-r.Context().Done():
			return
		case <-release:
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: "+`{"type":"response.completed","response":{"id":"resp_disconnect","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":7,"output_tokens":4,"total_tokens":11}}}`+"\n\n")
	}))
	defer srv.Close()
	SetResinConfig(&ResinConfig{BaseURL: srv.URL, PlatformName: "fixture"})
	db := newTestModelRegistryDB(t)
	st := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 1})
	defer st.Stop()
	account := &auth.Account{DBID: 230, AccessToken: "fixture", PlanType: "pro", AccountID: "local"}
	st.AddAccount(account)
	h := NewHandler(st, db, &config.Config{AllowAnonymousV1: true}, nil)
	r := gin.New()
	h.RegisterRoutes(r)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(`{"model":"claude-opus-4-6","stream":false,"max_tokens":64,"messages":[{"role":"user","content":"hello"}]}`)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { defer close(done); r.ServeHTTP(rec, req) }()
	select {
	case <-started:
	case <-done:
		t.Fatal("ended before upstream", rec.Code)
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("upstream not reached")
	}
	cancel()
	select {
	case <-done:
		t.Error("returned before settlement")
	case <-time.After(25 * time.Millisecond):
	}
	if account.ActiveRequests.Load() != 1 {
		t.Error("lease released before usage")
	}
	close(release)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("drain did not finish")
	}
	db.FlushUsageLogs()
	rows, err := db.ListUsageLogsByFilter(t.Context(), database.UsageLogFilter{Start: time.Now().Add(-time.Hour), End: time.Now().Add(time.Minute), IncludeCanceled: true})
	if err != nil || len(rows) != 1 || rows[0].TotalTokens != 11 || account.ActiveRequests.Load() != 0 {
		if len(rows) > 0 {
			t.Log(rows[0].StatusCode, rows[0].TotalTokens)
		}
		t.Fatal("usage was not settled exactly once", len(rows), err)
	}
}
