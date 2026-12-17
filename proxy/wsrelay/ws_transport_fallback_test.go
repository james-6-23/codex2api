package wsrelay

import (
	"fmt"
	"net/http"
	"net/http/httptest"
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
	"github.com/tidwall/gjson"
)

func TestWSTransportHandshakeFallback(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("CODEX_DISABLE_GENERATED_ATTESTATION", "true")
	old, settings, orig := proxy.GetResinConfig(), proxy.CurrentRuntimeSettings(), proxy.WebsocketExecuteFunc
	t.Cleanup(func() {
		proxy.SetResinConfig(old)
		proxy.ApplyRuntimeSettings(settings)
		proxy.WebsocketExecuteFunc = orig
	})
	cfg := settings
	cfg.CodexForceWebsocket = true
	cfg.ContinuousRetryPolicy = database.ContinuousRetryPolicy{}
	cfg.WSFallback = database.DefaultCodexWSFallbackSettings()
	proxy.ApplyRuntimeSettings(cfg)
	proxy.WebsocketExecuteFunc = ExecuteRequestWebsocket
	const responses = `{"model":"gpt-5.5","input":"hello"}`
	for _, tc := range []struct {
		name, path, body   string
		status, handshakes int
	}{
		{"responses", "/v1/responses", responses, 503, 2},
		{"early close", "/v1/responses", responses, 101, 2},
		{"upgrade", "/v1/responses", responses, 426, 1},
		{"rate limit", "/v1/responses", responses, 429, 1},
		{"chat", "/v1/chat/completions", `{"model":"gpt-5.5","messages":[{"role":"user","content":"hello"}]}`, 426, 1},
		{"messages", "/v1/messages", `{"model":"claude-opus-4-6","max_tokens":128,"messages":[{"role":"user","content":"hello"}]}`, 426, 1},
		{"native", "/v1/responses", `{"type":"response.create","model":"gpt-5.5","input":"hello"}`, 426, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var handshakes, posts atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if websocket.IsWebSocketUpgrade(r) {
					handshakes.Add(1)
					if tc.status == 101 {
						upgrader := websocket.Upgrader{}
						conn, err := upgrader.Upgrade(w, r, nil)
						if err != nil {
							t.Error(err)
							return
						}
						defer conn.Close()
						_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
						if _, _, err := conn.ReadMessage(); err != nil {
							t.Error(err)
						}
						// Close the underlying connection before sending the first event.
						return
					}
					w.Header().Set("Retry-After", "600")
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(tc.status)
					fmt.Fprint(w, `{"error":{"message":"fixture"}}`)
					return
				}
				if r.Method != "POST" || r.Header.Get("X-Resin-Account") != "990" {
					t.Error("wrong fallback route")
				}
				n := posts.Add(1)
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprintf(w, "data: "+`{"type":"response.created","response":{"id":"resp_990_%d"}}`+"\n\n", n)
				fmt.Fprint(w, "data: "+`{"type":"response.output_item.added","item":{"type":"message"}}`+"\n\n")
				fmt.Fprint(w, "data: "+`{"type":"response.output_text.delta","delta":"http-success"}`+"\n\n")
				fmt.Fprintf(w, "data: "+`{"type":"response.completed","response":{"id":"resp_990_%d","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"http-success"}]}],"usage":{"input_tokens":1,"output_tokens":1}}}`+"\n\n", n)
			}))
			defer srv.Close()
			proxy.SetResinConfig(&proxy.ResinConfig{BaseURL: srv.URL, PlatformName: "test"})
			st := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 1, MaxRetries: 1, MaxRateLimitRetries: 0})
			defer st.Stop()
			a := &auth.Account{DBID: 990, AccessToken: "fixture", PlanType: "pro", AccountID: "acct-local"}
			st.AddAccount(a)
			h := proxy.NewHandler(st, nil, &config.Config{AllowAnonymousV1: true}, nil)
			router := gin.New()
			h.RegisterRoutes(router)
			if tc.name == "native" {
				server := httptest.NewServer(router)
				defer server.Close()
				conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+tc.path, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				_ = conn.SetReadDeadline(time.Now().Add(6 * time.Second))
			turns:
				for range 2 {
					if err := conn.WriteMessage(websocket.TextMessage, []byte(tc.body)); err != nil {
						t.Fatal(err)
					}
					for {
						_, event, err := conn.ReadMessage()
						if err != nil {
							t.Fatal(err)
						}
						switch gjson.GetBytes(event, "type").String() {
						case "error", "response.failed":
							t.Fatalf("unexpected failure %s", event)
						case "response.completed":
							continue turns
						}
					}
				}
			} else {
				for range 2 {
					req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
					req.Header.Set("Content-Type", "application/json")
					req.Header.Set("Session-Id", "test-session-990")
					rec := httptest.NewRecorder()
					router.ServeHTTP(rec, req)
					if tc.status == 429 {
						if rec.Code != 429 || posts.Load() != 0 {
							t.Fatalf("rate limit status=%d posts=%d", rec.Code, posts.Load())
						}
						break
					}
					if rec.Code != 200 || !strings.Contains(rec.Body.String(), "http-success") {
						t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
					}
				}
			}
			if int(handshakes.Load()) != tc.handshakes || (tc.status != 429 && posts.Load() != 2) {
				t.Fatalf("handshakes=%d posts=%d", handshakes.Load(), posts.Load())
			}
			if tc.name != "native" && a.ActiveRequests.Load() != 0 {
				t.Error("leaked lease")
			}
		})
	}
}
