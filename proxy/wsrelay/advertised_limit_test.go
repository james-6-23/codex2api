package wsrelay

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/config"
	"github.com/codex2api/database"
	"github.com/codex2api/proxy"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

func TestAdvertisedMessageLimit(t *testing.T) {
	if advertisedMessageLimit(nil) != 0 {
		t.Fatal("missing handshake has a limit")
	}
	for _, tc := range []struct {
		values []string
		want   int
	}{
		{nil, 0}, {[]string{""}, 0}, {[]string{"1"}, 1}, {[]string{" 1048576 "}, 1048576},
		{[]string{"0"}, 0}, {[]string{"-1"}, 0}, {[]string{"1.5"}, 0}, {[]string{"4MB"}, 0},
		{[]string{"1", "2"}, 0}, {[]string{"1,2"}, 0}, {[]string{"9223372036854775808"}, 0},
	} {
		resp := &http.Response{Header: http.Header{"X-Codex-Websocket-Max-Message-Bytes": tc.values}}
		if got := advertisedMessageLimit(resp); got != tc.want {
			t.Errorf("header %q: got %d, want %d", tc.values, got, tc.want)
		}
	}
}

type advertisedLimitFixture struct {
	exec                       *Executor
	account                    *auth.Account
	handshakes, uploads, posts atomic.Int32
	limit                      atomic.Int64
}

func newAdvertisedLimitFixture(t *testing.T) *advertisedLimitFixture {
	t.Helper()
	t.Setenv("CODEX_WS_SIZE_ROUTER", "on")
	t.Setenv("CODEX_DISABLE_GENERATED_ATTESTATION", "true")
	oldResin, oldSettings := proxy.GetResinConfig(), proxy.CurrentRuntimeSettings()
	t.Cleanup(func() { proxy.SetResinConfig(oldResin); proxy.ApplyRuntimeSettings(oldSettings) })
	settings := oldSettings
	settings.CodexForceWebsocket = true
	settings.CodexWSSizeRouter = true
	proxy.ApplyRuntimeSettings(settings)
	f := &advertisedLimitFixture{account: &auth.Account{DBID: 989, AccessToken: "fixture", PlanType: "pro", AccountID: "acct-989"}}
	const done = `{"type":"response.completed","response":{"id":"resp_989","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":1,"output_tokens":1}}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !websocket.IsWebSocketUpgrade(r) {
			if r.Method != http.MethodPost || r.Header.Get("X-Resin-Account") != "989" {
				t.Error("unexpected HTTP fallback route")
			}
			f.posts.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: "+done+"\n\n")
			return
		}
		f.handshakes.Add(1)
		h := http.Header{"X-Codex-Websocket-Max-Message-Bytes": {strconv.FormatInt(f.limit.Load(), 10)}}
		ws, err := (&websocket.Upgrader{EnableCompression: true}).Upgrade(w, r, h)
		if err != nil {
			t.Error(err)
			return
		}
		defer ws.Close()
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
			f.uploads.Add(1)
			if err := ws.WriteMessage(websocket.TextMessage, []byte(done)); err != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	proxy.SetResinConfig(&proxy.ResinConfig{BaseURL: srv.URL, PlatformName: "test"})
	manager := NewManager()
	manager.probeFunc = func(*WsConnection) bool { return true }
	t.Cleanup(manager.Stop)
	f.exec = NewExecutorWithManager(manager)
	return f
}

func (f *advertisedLimitFixture) send(t *testing.T, body string) (*WsConnection, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	response, err := f.exec.ExecuteRequestViaWebsocket(ctx, f.account, []byte(body), "session-989", "", "key", nil, http.Header{}, "")
	if err != nil {
		return nil, err
	}
	httpResponse := websocketResponseToHTTP(ctx, response, http.StatusOK, nil)
	_, err = io.Copy(io.Discard, httpResponse.Body)
	httpResponse.Body.Close()
	return response.conn, err
}

func TestAdvertisedLimitFinalBytesReuseAndRedial(t *testing.T) {
	f := newAdvertisedLimitFixture(t)
	body := `{"model":"gpt-5.5","input":"` + strings.Repeat("测", 500) + `"}`
	size := len(f.exec.prepareWebsocketBody([]byte(body), "session-989"))
	f.limit.Store(int64(size))
	first, err := f.send(t, body)
	if err != nil {
		t.Fatal(err)
	}
	// Changing the declaration on the server only affects future handshakes.
	f.limit.Store(int64(size + 3))
	larger := strings.Replace(body, "测", "测测", 1)
	if len(larger) >= size {
		t.Fatal("fixture needs an input smaller than the envelope limit")
	}
	_, err = f.send(t, larger)
	var tooLarge *proxy.WebsocketMessageTooLargeError
	if !errors.As(err, &tooLarge) || tooLarge.ActualBytes != size+3 || tooLarge.LimitBytes != size {
		t.Fatalf("wrong preflight result: %v", err)
	}
	if !canReuseConnection(first) || first.session.PendingCount() != 0 {
		t.Fatal("unsent lease left the socket busy")
	}
	// A continuation must preserve its original binding even on rejection.
	continuation := strings.Replace(larger, `"model"`, `"previous_response_id":"resp_989","model"`, 1)
	if _, err = f.send(t, continuation); !errors.As(err, &tooLarge) {
		t.Fatalf("continuation: %v", err)
	}
	if bound, _ := f.exec.manager.lookupResponseConn("resp_989", 989, "key"); bound != first {
		t.Fatal("lost continuation binding")
	}
	second, err := f.send(t, body)
	if err != nil || second != first || f.handshakes.Load() != 1 || f.uploads.Load() != 2 {
		t.Fatalf("socket not reused: %v handshakes=%d uploads=%d", err, f.handshakes.Load(), f.uploads.Load())
	}
	f.exec.manager.DiscardConnection(first)
	third, err := f.send(t, larger)
	if err != nil || third == first || f.handshakes.Load() != 2 || f.uploads.Load() != 3 {
		t.Fatalf("new limit not applied: %v", err)
	}
}

func TestAdvertisedLimitSkipsWebsocketUpload(t *testing.T) {
	f := newAdvertisedLimitFixture(t)
	f.limit.Store(1)
	previous := proxy.WebsocketExecuteFunc
	t.Cleanup(func() { proxy.WebsocketExecuteFunc = previous })
	proxy.WebsocketExecuteFunc = func(ctx context.Context, a *auth.Account, body []byte, session, route, key string, cfg *proxy.DeviceProfileConfig, headers http.Header, pool string) (*http.Response, error) {
		response, err := f.exec.ExecuteRequestViaWebsocket(ctx, a, body, session, route, key, cfg, headers, pool)
		if err != nil {
			return nil, err
		}
		return websocketResponseToHTTP(ctx, response, http.StatusOK, nil), nil
	}
	store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 1, MaxRetries: 0})
	t.Cleanup(store.Stop)
	store.AddAccount(f.account)
	h := proxy.NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil)
	body := `{"model":"gpt-5.5","input":"` + strings.Repeat("测", 25000) + `"}`
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	h.Responses(c)
	if rec.Code != http.StatusOK || f.handshakes.Load() != 1 || f.uploads.Load() != 0 || f.posts.Load() != 1 || f.account.ActiveRequests.Load() != 0 {
		t.Fatalf("status=%d handshakes=%d uploads=%d posts=%d active=%d", rec.Code, f.handshakes.Load(), f.uploads.Load(), f.posts.Load(), f.account.ActiveRequests.Load())
	}
}

// An actual write failure is retryable. A smaller limit negotiated on the
// replacement socket must stop that retry before the next write.
func TestAdvertisedLimitCheckedOnSendRetry(t *testing.T) {
	f := newAdvertisedLimitFixture(t)
	f.limit.Store(4096)
	const body = `{"model":"gpt-5.5","input":"hello"}`
	first, err := f.send(t, body)
	if err != nil {
		t.Fatal(err)
	}
	m := f.exec.manager
	m.DiscardConnection(first)
	session := NewSession(f.account.ID(), m)
	session.ID = first.session.ID
	session.SetConnected(true)
	stale := NewWsConnection(newClosedTestWebsocketConn(t), session, first.URL)
	stale.PoolKey = first.PoolKey
	stale.maxMessageBytes = 4096
	m.connections.Store(stale.PoolKey, stale)
	m.sessions.Store(stale.PoolKey, session)
	f.limit.Store(1)
	_, err = f.send(t, body)
	var limitErr *proxy.WebsocketMessageTooLargeError
	if !errors.As(err, &limitErr) || limitErr.LimitBytes != 1 || f.handshakes.Load() != 2 || f.uploads.Load() != 1 || stale.IsConnected() {
		t.Fatalf("retry err=%v handshakes=%d uploads=%d", err, f.handshakes.Load(), f.uploads.Load())
	}
	got, ok := m.connections.Load(stale.PoolKey)
	if !ok || !canReuseConnection(got.(*WsConnection)) {
		t.Fatal("replacement socket was discarded or still busy")
	}
}

func TestAdvertisedLimitIsolatedByConnection(t *testing.T) {
	f := newAdvertisedLimitFixture(t)
	const body = `{"model":"gpt-5.5","input":"hello"}`
	f.limit.Store(1)
	original := f.account
	var limitErr *proxy.WebsocketMessageTooLargeError
	if _, err := f.send(t, body); !errors.As(err, &limitErr) {
		t.Fatalf("first account: %v", err)
	}
	f.account = &auth.Account{DBID: 990, AccessToken: "second-fixture", PlanType: "pro", AccountID: "acct-990"}
	f.limit.Store(4096)
	if _, err := f.send(t, body); err != nil {
		t.Fatalf("second account inherited the first limit: %v", err)
	}
	f.account = original
	if _, err := f.send(t, body); !errors.As(err, &limitErr) || limitErr.LimitBytes != 1 {
		t.Fatalf("first socket lost its own limit: %v", err)
	}
	t.Setenv("CODEX_WS_SIZE_ROUTER", "off")
	if _, err := f.send(t, body); err != nil {
		t.Fatalf("escape hatch on pooled connection: %v", err)
	}
	if f.handshakes.Load() != 2 || f.uploads.Load() != 2 {
		t.Fatalf("handshakes=%d uploads=%d", f.handshakes.Load(), f.uploads.Load())
	}
}
