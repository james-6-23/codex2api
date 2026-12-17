package proxy

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/config"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

type transportHandshake struct {
	status int
	after  string
}

func (e transportHandshake) Error() string               { return fmt.Sprintf("handshake %d", e.status) }
func (e transportHandshake) UpstreamStatusCode() int     { return e.status }
func (e transportHandshake) UpstreamErrorBody() []byte   { return nil }
func (e transportHandshake) WebsocketRetryAfter() string { return e.after }

func enableTransportFixture(t *testing.T) {
	t.Helper()
	old := WebsocketExecuteFunc
	t.Cleanup(func() { WebsocketExecuteFunc = old })
	WebsocketExecuteFunc = func(context.Context, *auth.Account, []byte, string, string, string, *DeviceProfileConfig, http.Header, string) (*http.Response, error) {
		return nil, io.ErrUnexpectedEOF
	}
}

func testTransportTurn(h *Handler, now time.Time) *wsTransportTurn {
	turn := h.newWSTransportTurn(requestSessionIdentity{affinityID: "a", explicitUpstreamID: "a"}, 5, "test", "", 0, database.ContinuousRetryPolicy{})
	turn.started = now
	return turn
}

func TestWSTransportCooldown(t *testing.T) {
	enableTransportFixture(t)
	now := time.Now().UTC().Truncate(time.Second)
	account := &auth.Account{DBID: 1}
	for _, tc := range []struct {
		header   string
		ignore   bool
		duration time.Duration
	}{
		{"", false, 5 * time.Minute}, {"10", false, 5 * time.Minute}, {"invalid", false, 5 * time.Minute}, {"600", false, 10 * time.Minute},
		{now.Add(2 * time.Hour).Format(http.TimeFormat), false, 2 * time.Hour}, {"600", true, 5 * time.Minute},
	} {
		t.Run(fmt.Sprintf("%s/ignore=%t", tc.header, tc.ignore), func(t *testing.T) {
			h := &Handler{}
			first := testTransportTurn(h, now)
			first.policy.RespectRetryAfter = !tc.ignore
			late := testTransportTurn(h, now)
			if !first.choose(true, account, "", 0, now) || !late.choose(true, account, "", 0, now) {
				t.Fatal("initial WS disabled")
			}
			if got := first.requestFailure(t.Context(), transportHandshake{503, tc.header}, now); got != "transport_exhausted" {
				t.Fatal(got)
			}
			end := now.Add(tc.duration)
			mid := testTransportTurn(h, end.Add(-time.Second))
			if mid.choose(true, account, "", 0, mid.started) || mid.choose(true, account, "", 1, end) {
				t.Fatal("HTTP turn re-upgraded")
			}
			fresh := testTransportTurn(h, end)
			if !fresh.choose(true, account, "", 0, end) || fresh.generation == 0 {
				t.Fatal("did not recover on a fresh socket at deadline")
			}
			key := ScopeRecoveredWSPoolKey(fresh.withGeneration(t.Context()), "pool")
			if key == "pool" {
				t.Fatal("used pre-failure pool")
			}
			fresh.recovered(end)
			late.requestFailure(t.Context(), io.ErrUnexpectedEOF, end)
			next := testTransportTurn(h, end)
			if !next.choose(true, account, "", 0, end) || ScopeRecoveredWSPoolKey(next.withGeneration(t.Context()), "pool") != key {
				t.Fatal("late failure undid recovery")
			}
		})
	}
}

func TestWSTransportSessionIsolationAnd426(t *testing.T) {
	enableTransportFixture(t)
	h := &Handler{}
	now := time.Now()
	a := &auth.Account{DBID: 1}
	tr := testTransportTurn(h, now)
	tr.maxRetries = 5
	if !tr.choose(true, a, "one", 0, now) || tr.requestFailure(t.Context(), transportHandshake{426, ""}, now) != "upgrade_required" {
		t.Fatal("426 did not immediately fallback")
	}
	now = now.Add(10 * time.Minute)
	if testTransportTurn(h, now).choose(true, a, "one", 0, now) {
		t.Fatal("426 expired early")
	}
	if !testTransportTurn(h, now).choose(true, a, "two", 0, now) || !testTransportTurn(h, now).choose(true, &auth.Account{DBID: 2}, "one", 0, now) {
		t.Fatal("another route or account affected")
	}
	for _, tc := range []struct {
		id              int64
		secret, session string
	}{{5, "other", "a"}, {6, "test", "a"}, {5, "test", "b"}, {5, "test", ""}} {
		turn := h.newWSTransportTurn(requestSessionIdentity{affinityID: "a", explicitUpstreamID: tc.session}, tc.id, tc.secret, "", 0, database.ContinuousRetryPolicy{})
		if !turn.choose(true, a, "one", 0, now) {
			t.Error("session leaked")
		}
		if tc.session == "" && turn.cache != nil {
			t.Fatal("request without session used shared cache")
		}
	}
	now = now.Add(wsTransportIdle)
	if !testTransportTurn(h, now).choose(true, a, "one", 0, now) {
		t.Fatal("idle session not evicted")
	}
}

func TestWSTransportFailureFilters(t *testing.T) {
	enableTransportFixture(t)
	h := &Handler{}
	now := time.Now()
	a := &auth.Account{DBID: 1}
	for _, err := range []error{
		transportHandshake{401, ""}, transportHandshake{402, ""}, transportHandshake{403, ""}, transportHandshake{429, ""}, transportHandshake{400, ""},
		&websocket.CloseError{Code: 1008}, &websocket.CloseError{Code: 1009}, &UpstreamWSConnectionCapacityError{}, &ResponsesContinuationBusyError{}, &ResponsesContinuationLostError{}, context.Canceled, firstTokenTimeoutError(time.Second),
	} {
		tr := testTransportTurn(h, now)
		if !tr.choose(true, a, "", 0, now) || tr.requestFailure(t.Context(), err, now) != "" || tr.isRetrying() {
			t.Fatalf("unexpected fallback for %T", err)
		}
	}
	tr := testTransportTurn(h, now)
	tr.policy.SessionOn426 = false
	tr.choose(true, a, "", 0, now)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if tr.requestFailure(t.Context(), transportHandshake{426, ""}, now) != "" || tr.requestFailure(ctx, io.EOF, now) != "" {
		t.Fatal("ignored opt-out or cancellation")
	}
	outcome := streamOutcome{logStatusCode: logStatusUpstreamStreamBreak, failureKind: "transport"}
	if tr.stream(t.Context(), outcome, false, nil, io.EOF, io.ErrClosedPipe, false) != "" || tr.stream(t.Context(), firstTokenTimeoutOutcome(time.Second), false, nil, nil, nil, false) != "" || tr.stream(t.Context(), outcome, false, []byte("error"), io.EOF, nil, false) != "" || h.wsTransports.lru.Len() != 0 {
		t.Fatal("downstream, TTFT or business failure created cooldown")
	}
}

func TestWSTransportConcurrentRecovery(t *testing.T) {
	enableTransportFixture(t)
	h := &Handler{}
	now := time.Now()
	a := &auth.Account{DBID: 1}
	tr := testTransportTurn(h, now)
	tr.choose(true, a, "", 0, now)
	tr.requestFailure(t.Context(), io.EOF, now)
	now = now.Add(5 * time.Minute)
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Go(func() {
			turn := testTransportTurn(h, now)
			if !turn.choose(true, a, "", 0, now) || turn.generation != 1 {
				t.Error("inconsistent recovery")
			}
			turn.recovered(now)
		})
	}
	wg.Wait()
}

func TestWSTransportDisconnectAfterVisibleOutput(t *testing.T) {
	old, settings, resin := WebsocketExecuteFunc, CurrentRuntimeSettings(), GetResinConfig()
	t.Cleanup(func() { WebsocketExecuteFunc = old; ApplyRuntimeSettings(settings); SetResinConfig(resin) })
	cfg := settings
	cfg.CodexForceWebsocket = true
	cfg.ContinuousRetryPolicy = database.ContinuousRetryPolicy{}
	ApplyRuntimeSettings(cfg)
	var ws, posts atomic.Int32
	WebsocketExecuteFunc = func(context.Context, *auth.Account, []byte, string, string, string, *DeviceProfileConfig, http.Header, string) (*http.Response, error) {
		ws.Add(1)
		body := io.MultiReader(strings.NewReader("data: "+`{"type":"response.output_text.delta","delta":"partial-test"}`+"\n\n"), errReadCloser{err: &websocket.CloseError{Code: 1006}})
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(body)}, nil
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintln(w, `data: {"type":"response.completed","response":{"id":"resp_fresh","status":"completed","output":[]}}`)
		fmt.Fprintln(w)
	}))
	defer srv.Close()
	SetResinConfig(&ResinConfig{BaseURL: srv.URL, PlatformName: "test"})
	store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 1})
	defer store.Stop()
	store.SetMaxRetries(0)
	store.AddAccount(&auth.Account{DBID: 1, AccessToken: "fixture", PlanType: "pro", AccountID: "acct-local"})
	h := NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil)
	call := func() string {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"gpt-5.5","input":"hello","stream":true}`))
		c.Request.Header.Set("Session-Id", "visible-990")
		c.Request.Header.Set("Content-Type", "application/json")
		h.Responses(c)
		return rec.Body.String()
	}
	if got := call(); !strings.Contains(got, "partial-test") || posts.Load() != 0 || ws.Load() != 1 {
		t.Fatalf("replayed visible response: %s", got)
	}
	if got := call(); !strings.Contains(got, "resp_fresh") || posts.Load() != 1 || ws.Load() != 1 {
		t.Fatalf("next turn: %s", got)
	}
}
