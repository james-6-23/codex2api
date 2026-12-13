package wsrelay

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/proxy"
	"github.com/gorilla/websocket"
)

func TestWebsocketUpstreamHeaderOverrides(t *testing.T) {
	t.Setenv("CODEX_DISABLE_GENERATED_ATTESTATION", "true")
	t.Setenv("CODEX_WS_STATELESS_ONESHOT", "false")
	oldSettings, oldResin := proxy.CurrentRuntimeSettings(), proxy.GetResinConfig()
	t.Cleanup(func() {
		proxy.ApplyRuntimeSettings(oldSettings)
		proxy.SetResinConfig(oldResin)
	})

	// Observe the actual handshake used by each turn, including reused sockets.
	observed := make(chan http.Header, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
			observed <- r.Header
			// Omit the response ID so a continuation binding does not reserve the slot.
			if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed","response":{"status":"completed","output":[]}}`)); err != nil {
				return
			}
		}
	}))
	t.Cleanup(server.Close)
	proxy.SetResinConfig(&proxy.ResinConfig{BaseURL: server.URL, PlatformName: "test"})

	for _, sessionID := range []string{"explicit-session", "stateless-test"} {
		t.Run(sessionID, func(t *testing.T) {
			manager := NewManager()
			t.Cleanup(manager.Stop)
			manager.probeFunc = func(*WsConnection) bool { return true }
			exec := NewExecutorWithManager(manager)
			account := &auth.Account{DBID: 979, AccessToken: "fixture", AccountID: "workspace", CustomHeaders: map[string]string{"X-Test": "account"}}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var previous *WsConnection
			first := map[string]string{"x-test": "first", "X-Added": "added", "OpenAI-Beta": "http-only"}
			changed := map[string]string{"X-Test": "changed", "X-Added": "added", "OpenAI-Beta": "http-only"}
			for i, step := range []struct {
				raw                 map[string]string
				wantTest, wantAdded string
				reuse               bool
			}{
				{first, "first", "added", false},
				{first, "first", "added", true},
				{changed, "changed", "added", false},
				{nil, "account", "", false},
			} {
				overrides, err := proxy.NewUpstreamHeaderOverrides(step.raw)
				if err != nil {
					t.Fatal(err)
				}
				settings := oldSettings
				settings.UpstreamHeaderOverrides = overrides
				proxy.ApplyRuntimeSettings(settings)
				resp, err := exec.ExecuteRequestViaWebsocket(ctx, account, []byte(`{"model":"gpt-5.4","input":"hi"}`), sessionID, "", "key", nil, nil, "route")
				if err != nil {
					t.Fatal(err)
				}
				stream := websocketResponseToHTTP(ctx, resp, http.StatusOK, nil)
				_, err = io.Copy(io.Discard, stream.Body)
				stream.Body.Close()
				if err != nil {
					t.Fatal(err)
				}
				var headers http.Header
				select {
				case headers = <-observed:
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				if headers.Get("Authorization") != "Bearer fixture" || headers.Get("Chatgpt-Account-Id") != "workspace" || headers.Get("OpenAI-Beta") != responsesWebsocketBetaHeader {
					t.Fatal("lost upstream credentials, workspace or WebSocket negotiation header")
				}
				if got := headers.Values("X-Test"); len(got) != 1 || got[0] != step.wantTest {
					t.Fatalf("turn %d: X-Test = %q", i, got)
				}
				if headers.Get("X-Added") != step.wantAdded || (step.wantAdded == "" && headers.Values("X-Added") != nil) {
					t.Fatalf("turn %d: X-Added = %q", i, headers.Values("X-Added"))
				}
				if (previous == resp.conn) != step.reuse {
					t.Fatalf("turn %d: expected reuse only for unchanged overrides", i)
				}
				previous = resp.conn
			}
		})
	}
}
