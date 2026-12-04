package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/codex2api/api"
	"github.com/codex2api/auth"
	"github.com/codex2api/config"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
)

func TestChatCompletionsPolicyMatrix(t *testing.T) {
	previous := CurrentRuntimeSettings()
	t.Cleanup(func() { ApplyRuntimeSettings(previous) })

	cases := []struct {
		name           string
		globalDisabled bool
		row            *database.APIKeyRow
		wantAllowed    bool
	}{
		{
			name:           "global off + anonymous",
			globalDisabled: false,
			row:            nil,
			wantAllowed:    true,
		},
		{
			name:           "global on + anonymous",
			globalDisabled: true,
			row:            nil,
			wantAllowed:    false,
		},
		{
			name:           "global off + key inherit",
			globalDisabled: false,
			row:            &database.APIKeyRow{ID: 1},
			wantAllowed:    true,
		},
		{
			name:           "global off + key allow",
			globalDisabled: false,
			row:            &database.APIKeyRow{ID: 1, Limits: database.APIKeyLimits{ChatCompletionsPolicy: database.ChatCompletionsPolicyAllow}},
			wantAllowed:    true,
		},
		{
			name:           "global off + key block",
			globalDisabled: false,
			row:            &database.APIKeyRow{ID: 1, Limits: database.APIKeyLimits{ChatCompletionsPolicy: database.ChatCompletionsPolicyBlock}},
			wantAllowed:    false,
		},
		{
			name:           "global on + key inherit",
			globalDisabled: true,
			row:            &database.APIKeyRow{ID: 1},
			wantAllowed:    false,
		},
		{
			name:           "global on + key allow overrides global",
			globalDisabled: true,
			row:            &database.APIKeyRow{ID: 1, Limits: database.APIKeyLimits{ChatCompletionsPolicy: database.ChatCompletionsPolicyAllow}},
			wantAllowed:    true,
		},
		{
			name:           "global on + key block",
			globalDisabled: true,
			row:            &database.APIKeyRow{ID: 1, Limits: database.APIKeyLimits{ChatCompletionsPolicy: database.ChatCompletionsPolicyBlock}},
			wantAllowed:    false,
		},
	}

	h := &Handler{}
	gin.SetMode(gin.TestMode)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			next := DefaultRuntimeSettings()
			next.DisableChatCompletions = tc.globalDisabled
			ApplyRuntimeSettings(next)

			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader([]byte(`{}`)))
			if tc.row != nil {
				c.Set(contextAPIKeyRow, tc.row)
			}

			allowed, msg := h.chatCompletionsAllowed(c)
			if allowed != tc.wantAllowed {
				t.Fatalf("chatCompletionsAllowed() = (%v, %q), want allowed=%v", allowed, msg, tc.wantAllowed)
			}
			if !tc.wantAllowed {
				if !strings.Contains(msg, "/v1/responses") {
					t.Fatalf("blocked message %q should guide client to /v1/responses", msg)
				}
				h.ChatCompletions(c)
				if rec.Code != http.StatusForbidden {
					t.Fatalf("ChatCompletions() status = %d, want 403", rec.Code)
				}
				var body struct {
					Error struct {
						Code    string `json:"code"`
						Type    string `json:"type"`
						Message string `json:"message"`
					} `json:"error"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					t.Fatalf("decode error body: %v (%s)", err, rec.Body.String())
				}
				if body.Error.Code != string(api.ErrCodeInsufficientScope) || body.Error.Type != string(api.ErrorTypePermission) {
					t.Fatalf("unexpected error payload: %+v", body.Error)
				}
			}
		})
	}
}

func TestRegisterRoutesChatCompletionsPolicyGate(t *testing.T) {
	previous := CurrentRuntimeSettings()
	t.Cleanup(func() { ApplyRuntimeSettings(previous) })

	dbPath := filepath.Join(t.TempDir(), "chat-policy.sqlite")
	db, err := database.New("sqlite", dbPath)
	if err != nil {
		t.Fatalf("database.New() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	ctx := context.Background()
	for _, key := range []database.APIKeyInput{
		{Name: "inherit-key", Key: "sk-inherit"},
		{Name: "allow-key", Key: "sk-allow", Limits: database.APIKeyLimits{ChatCompletionsPolicy: database.ChatCompletionsPolicyAllow}},
		{Name: "block-key", Key: "sk-block", Limits: database.APIKeyLimits{ChatCompletionsPolicy: database.ChatCompletionsPolicyBlock}},
	} {
		if _, err := db.InsertAPIKeyWithOptions(ctx, key); err != nil {
			t.Fatalf("InsertAPIKeyWithOptions(%s) error = %v", key.Name, err)
		}
	}

	store := auth.NewStore(db, nil, nil)
	t.Cleanup(store.Stop)
	handler := NewHandler(store, db, &config.Config{}, nil)
	t.Cleanup(handler.CloseAPIKeyAuthCache)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	handler.RegisterRoutes(router)

	doReq := func(path, bearer, payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(payload))
		req.Header.Set("Authorization", "Bearer "+bearer)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// 1. Global OFF: block-key is rejected on both /v1/chat/completions and /chat/completions;
	// inherit-key passes the gate (and fails downstream JSON validation with 400, not 403).
	next := DefaultRuntimeSettings()
	next.DisableChatCompletions = false
	ApplyRuntimeSettings(next)

	for _, path := range []string{"/v1/chat/completions", "/chat/completions"} {
		if rec := doReq(path, "sk-block", `{}`); rec.Code != http.StatusForbidden {
			t.Fatalf("global off + block-key %s status = %d, want 403 (%s)", path, rec.Code, rec.Body.String())
		}
		if rec := doReq(path, "sk-inherit", `{}`); rec.Code == http.StatusForbidden {
			t.Fatalf("global off + inherit-key %s unexpectedly returned 403: %s", path, rec.Body.String())
		}
	}

	// 2. Global ON: inherit-key is blocked on both chat routes, allow-key overrides and passes gate,
	// and /v1/responses is unaffected.
	next.DisableChatCompletions = true
	ApplyRuntimeSettings(next)

	for _, path := range []string{"/v1/chat/completions", "/chat/completions"} {
		if rec := doReq(path, "sk-inherit", `{}`); rec.Code != http.StatusForbidden {
			t.Fatalf("global on + inherit-key %s status = %d, want 403 (%s)", path, rec.Code, rec.Body.String())
		}
		if rec := doReq(path, "sk-allow", `{}`); rec.Code == http.StatusForbidden {
			t.Fatalf("global on + allow-key %s unexpectedly returned 403: %s", path, rec.Body.String())
		}
	}
	if rec := doReq("/v1/responses", "sk-inherit", `{}`); rec.Code == http.StatusForbidden {
		t.Fatalf("global on + inherit-key /v1/responses unexpectedly returned 403: %s", rec.Body.String())
	}
}
