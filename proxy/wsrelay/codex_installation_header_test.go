package wsrelay

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/proxy"
	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
)

// Handshake headers freeze per socket, so every response.create frame must
// report the same installation ID as its socket's handshake, and clients with
// different installation IDs must not share a pooled socket.
func TestWebsocketInstallationIDHeaderMatchesFrameAndIsolatesPool(t *testing.T) {
	t.Setenv("CODEX_WS_STATELESS_ONESHOT", "false")
	t.Setenv("CODEX_DISABLE_GENERATED_ATTESTATION", "true")
	t.Setenv("CODEX_SESSION_HEADER_MODE", "native")
	previous := proxy.GetResinConfig()
	t.Cleanup(func() { proxy.SetResinConfig(previous) })
	type observation struct {
		headers http.Header
		body    []byte
	}
	frames := make(chan observation, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		for {
			_, frame, err := conn.ReadMessage()
			if err != nil {
				return
			}
			frames <- observation{r.Header.Clone(), frame}
			if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed","response":{"status":"completed","output":[]}}`)); err != nil {
				return
			}
		}
	}))
	t.Cleanup(server.Close)
	proxy.SetResinConfig(&proxy.ResinConfig{BaseURL: server.URL, PlatformName: "test"})
	manager := NewManager()
	t.Cleanup(manager.Stop)
	manager.probeFunc = func(*WsConnection) bool { return true }
	executor := NewExecutorWithManager(manager)
	account := &auth.Account{DBID: 77, AccessToken: "fixture-token"}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	const userAgent = "codex-tui/0.176.0 (Mac OS 15.5.0; arm64) iTerm.app/3.5.10 (codex-tui; 0.176.0)"
	// installation "" models an older client that sends neither the header nor
	// a value the gateway should project into one.
	requests := []struct {
		installation string
		sendHeader   bool
	}{
		{"device-a", true},
		{"device-b", true},
		{"device-a", true},
		{"device-a", false},
	}
	var sockets []*WsConnection
	for i, request := range requests {
		body := fmt.Appendf(nil, `{"model":"gpt-5.4","input":"test","prompt_cache_key":"private-cache","client_metadata":{"x-codex-installation-id":%q}}`, request.installation)
		headers := http.Header{"User-Agent": {userAgent}, "Originator": {"codex-tui"}}
		if request.sendHeader {
			headers.Set("X-Codex-Installation-Id", request.installation)
		}
		response, err := executor.ExecuteRequestViaWebsocket(ctx, account, body, fmt.Sprintf("stateless-install-%d", i), "", "fixture-key", nil, headers, "fixture-key-pool")
		if err != nil {
			t.Fatal(err)
		}
		sockets = append(sockets, response.conn)
		httpResponse := websocketResponseToHTTP(ctx, response, http.StatusOK, nil)
		_, readErr := io.Copy(io.Discard, httpResponse.Body)
		httpResponse.Body.Close()
		if readErr != nil {
			t.Fatal(readErr)
		}
		select {
		case frame := <-frames:
			got := frame.headers.Get("X-Codex-Installation-Id")
			want := ""
			if request.sendHeader {
				want = request.installation
			}
			if got != want {
				t.Fatalf("request %d handshake installation = %q, want %q", i, got, want)
			}
			if want != "" && gjson.GetBytes(frame.body, "client_metadata.x-codex-installation-id").String() != want {
				t.Fatalf("request %d frame differs from its frozen handshake: %s", i, frame.body)
			}
		case <-ctx.Done():
			t.Fatal("no local WebSocket frame")
		}
	}
	if sockets[0] == sockets[1] {
		t.Fatal("different installation IDs shared one frozen handshake")
	}
	if sockets[0] != sockets[2] {
		t.Fatal("same installation ID lost connection reuse")
	}
	if sockets[3] == sockets[0] {
		t.Fatal("a client without the header reused a handshake that carries it")
	}
}
