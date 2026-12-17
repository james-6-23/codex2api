package proxy

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/codex2api/api"
	"github.com/codex2api/cache"
	"github.com/codex2api/config"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
)

func TestAPIKeyIPAllowIngress(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := newTestModelRegistryDB(t)
	const key = "sk-ip-policy-local-fixture"
	_, err := db.InsertAPIKeyWithOptions(t.Context(), database.APIKeyInput{
		Name: "restricted", Key: key,
		Limits: database.APIKeyLimits{IPAllow: []string{"192.0.2.4", "2001:db8:1::/48"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	const otherKey = "sk-unrestricted-local-fixture"
	if _, err := db.InsertAPIKey(t.Context(), "unrestricted", otherKey); err != nil {
		t.Fatal(err)
	}

	for _, mode := range []string{"layered", "legacy"} {
		t.Run(mode, func(t *testing.T) {
			h := NewHandler(nil, db, &config.Config{APIKeyAuthCacheEnabled: mode == "layered"}, nil)
			tc := cache.NewMemory(1)
			defer tc.Close()
			h.SetRuntimeCache(tc)
			defer h.CloseAPIKeyAuthCache()
			r := gin.New()
			if err := r.SetTrustedProxies([]string{"10.0.0.1"}); err != nil {
				t.Fatal(err)
			}
			h.RegisterRoutes(r)
			r.GET("/ok", h.APIKeyAuthMiddleware(), func(c *gin.Context) { c.Status(http.StatusNoContent) })

			check := func(req *http.Request, want int) {
				t.Helper()
				w := httptest.NewRecorder()
				r.ServeHTTP(w, req)
				if w.Code != want {
					t.Fatalf("%s %s status %d, want %d", req.Method, req.URL.Path, w.Code, want)
				}
				if want == http.StatusForbidden {
					body := w.Body.String()
					if gjson.Get(body, "error.code").String() != string(api.ErrCodeIPNotAllowed) ||
						gjson.Get(body, "error.type").String() != string(api.ErrorTypePermission) ||
						strings.Contains(body, key) || strings.Contains(body, "192.0.2.4") {
						t.Fatal("unexpected IP denial response or exposed policy")
					}
				}
			}
			for _, tc := range []struct {
				client, forwarded, token string
				want                     int
			}{
				{"192.0.2.4:9831", "", key, 204},
				{"192.0.2.5:9831", "192.0.2.4", key, 403},
				{"192.0.2.5:9831", "", otherKey, 204},
				{"[2001:db8:1::4]:9831", "", key, 204},
				{"10.0.0.1:9831", "192.0.2.4", key, 204},
				{"10.0.0.1:9831", "192.0.2.4, 198.51.100.2", key, 403},
				{"invalid", "", key, 403},
				{"192.0.2.4:9831", "", "sk-unknown", 401},
			} {
				req := httptest.NewRequest(http.MethodGet, "/ok", nil)
				req.RemoteAddr = tc.client
				req.Header.Set("Authorization", "Bearer "+tc.token)
				if tc.forwarded != "" {
					req.Header.Set("X-Forwarded-For", tc.forwarded)
				}
				check(req, tc.want)
			}
			for _, path := range []string{"/v1/models", "/models", "/backend-api/codex/models", "/v1/responses/resp_test", "/v1beta/models", "/v1/realtime", "/v1/responses"} {
				req := httptest.NewRequest(http.MethodGet, path, nil)
				req.RemoteAddr = "198.51.100.7:1234"
				req.Header.Set("Authorization", "Bearer "+key)
				check(req, http.StatusForbidden)
			}
			for _, path := range []string{"/v1/messages", "/v1/chat/completions", "/responses", "/v1/images/generations", "/v1/responses/resp_test/cancel"} {
				req := httptest.NewRequest(http.MethodPost, path, nil)
				req.RemoteAddr = "198.51.100.7:1234"
				req.Header.Set("X-Api-Key", key)
				check(req, http.StatusForbidden)
			}
			if _, found, err := tc.GetRuntime(t.Context(), apiKeyCacheNamespace, key); err != nil || found {
				t.Fatal("restricted key entered the legacy unrestricted cache")
			}
		})
	}
}

func TestAPIKeyIPAllowResponsesWebSocket(t *testing.T) {
	h, row, r := newModelQuotaTestHandler(t, 1, "", true)
	if err := r.SetTrustedProxies(nil); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(r)
	defer server.Close()
	addr := "ws" + strings.TrimPrefix(server.URL, "http") + "/v1/responses"
	header := http.Header{"Authorization": {"Bearer " + row.Key}}
	conn, _, err := websocket.DefaultDialer.Dial(addr, header)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	// Restrict an already connected client. No upstream or quota charge is needed.
	row.Limits.IPAllow = []string{"192.0.2.4"}
	if err := h.db.UpdateAPIKeyLimits(t.Context(), row.ID, row.Limits); err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"gpt-6-astra","input":"hi"}`)); err != nil {
		t.Fatal(err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	_, data, err := conn.ReadMessage()
	if err != nil || gjson.GetBytes(data, "status").Int() != 403 || gjson.GetBytes(data, "error.code").String() != string(api.ErrCodeIPNotAllowed) {
		t.Fatalf("expected permission error on next turn, got %s (%v)", data, err)
	}
	if second, resp, err := websocket.DefaultDialer.Dial(addr, header); err == nil {
		second.Close()
		t.Fatal("restricted key upgraded a new WebSocket")
	} else if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("unexpected upgrade rejection: %v", err)
	} else {
		resp.Body.Close()
	}
}
