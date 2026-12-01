package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/config"
	"github.com/codex2api/database"
	"github.com/codex2api/proxy"
	"github.com/codex2api/security"
	"github.com/gin-gonic/gin"
)

func TestPromptRequestRecordingSettingsApplyWithoutRestart(t *testing.T) {
	handler, db, dbPath := newTestAdminHandlerFixtureWithPath(t)
	execAdminOutputGuardTestSQLite(t, dbPath, `UPDATE system_settings SET prompt_filter_enabled = TRUE, prompt_filter_mode = 'monitor', prompt_filter_advanced_config = '{"request_recording_enabled":true}' WHERE id = 1`)
	previousRuntime := proxy.CurrentRuntimeSettings()
	t.Cleanup(func() { proxy.ApplyRuntimeSettings(previousRuntime) })
	t.Setenv("CODEX_PROMPT_REQUEST_RECORDING", "true")
	t.Setenv("DATABASE_DRIVER", "sqlite")
	t.Setenv("DATABASE_PATH", dbPath)
	t.Setenv("CACHE_DRIVER", "memory")
	t.Setenv("TZ", "")
	cfg, err := config.Load(filepath.Join(t.TempDir(), "missing.env"))
	if err != nil {
		t.Fatal(err)
	}
	// Exercise trace enrollment without starting the exporter or making network calls.
	cfg.PromptTraceExport = config.PromptTraceExportConfig{BaseURL: "https://trace.invalid", PublicKey: "fixture-public", SecretKey: "fixture-secret"}
	model := proxy.NewHandler(handler.store, db, cfg, nil)
	t.Cleanup(model.CloseAPIKeyAuthCache)
	router := gin.New()
	handler.RegisterRoutes(router)

	const settingsPath = "/api/admin/settings"
	const requestPath = "/v1/responses"
	const recordsPath = "/api/admin/prompt-filter/requests"
	const conversationsPath = "/api/admin/prompt-filter/request-conversations"
	const requestBody = `{"model":"fixture","input":"original prompt"}`
	const replyBody = `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"actual reply"}]}]}`
	call := func(method, path, body string, status int, adminKey bool) []byte {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if adminKey {
			req.Header.Set("X-Admin-Key", "admin-secret")
		}
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("%s %s: status=%d want=%d body=%s", method, path, res.Code, status, res.Body)
		}
		return res.Body.Bytes()
	}
	assertFields := func(raw []byte, want map[string]any) {
		t.Helper()
		var got map[string]any
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		for key, value := range want {
			if got[key] != value {
				t.Fatalf("%s=%v, want %v", key, got[key], value)
			}
		}
	}
	patch := func(fields map[string]any, status int, adminKey bool) []byte {
		t.Helper()
		body, _ := json.Marshal(fields)
		return call(http.MethodPut, settingsPath, string(body), status, adminKey)
	}
	assertSettings := func(raw []byte, inspection bool, scope string, recording bool) {
		t.Helper()
		assertFields(raw, map[string]any{
			"prompt_filter_enabled": inspection, "prompt_filter_mode": "monitor",
			"prompt_filter_record_scope": scope, "prompt_request_recording_enabled": recording,
		})
	}
	assertStatus := func(inspection bool, scope string, recording bool) {
		t.Helper()
		assertSettings(call(http.MethodGet, settingsPath, "", http.StatusOK, true), inspection, scope, recording)
		for _, path := range []string{recordsPath, conversationsPath} {
			assertFields(call(http.MethodGet, path, "", http.StatusOK, true), map[string]any{
				"enabled": recording, "inspection_enabled": inspection, "record_scope": scope,
			})
		}
	}
	ctx := context.Background()
	rows := func(count int) []database.PromptRequestRecord {
		t.Helper()
		result, err := db.ListPromptRequests(ctx, 0, 10)
		if err != nil || len(result) != count {
			t.Fatalf("request records=%+v, want %d, err=%v", result, count, err)
		}
		return result
	}
	assertReloaded := func(inspection bool, scope string, recording bool) {
		t.Helper()
		settings, err := db.GetSystemSettings(ctx)
		if err != nil || settings == nil {
			t.Fatalf("reload settings: %v", err)
		}
		reloaded := auth.NewStore(db, handler.cache, settings)
		defer reloaded.Stop()
		got := reloaded.GetPromptFilterConfigSnapshot()
		if got.Enabled != inspection || got.Mode != "monitor" || got.RecordScope() != scope || got.RecordsRequests() != recording {
			t.Fatalf("reloaded inspection=%t mode=%q scope=%q recording=%t", got.Enabled, got.Mode, got.RecordScope(), got.RecordsRequests())
		}
	}
	setScope := func(inspection bool, scope string) []byte {
		t.Helper()
		return patch(map[string]any{
			"prompt_filter_enabled": inspection, "prompt_filter_advanced_config": fmt.Sprintf(`{"record_scope":%q}`, scope),
		}, http.StatusOK, true)
	}
	router.POST(requestPath, security.RequestSizeLimiter(1<<20), model.RecordModelRequest, func(c *gin.Context) {
		// Change settings synchronously after ingress, before completing the reply.
		switch c.Query("switch_before_reply") {
		case "off":
			assertSettings(patch(map[string]any{"prompt_filter_enabled": false}, http.StatusOK, true), false, "full", false)
		case "snippets":
			assertSettings(setScope(true, "snippets"), true, "snippets", false)
		}
		c.Data(http.StatusOK, "application/json", []byte(replyBody))
	})

	assertReloaded(true, "events", false)
	assertSettings(patch(map[string]any{
		"prompt_filter_enabled": true, "prompt_filter_mode": "monitor", "prompt_request_recording_enabled": true,
		"prompt_filter_record_scope":    "full", // The convenience field is read-only.
		"prompt_filter_advanced_config": `{"request_recording_enabled":true}`,
	}, http.StatusOK, true), true, "events", false)
	patch(map[string]any{"prompt_filter_advanced_config": `{"record_scope":"full"}`}, http.StatusUnauthorized, false)
	for _, invalid := range []string{`true`, `"unknown"`, `"FULL"`} {
		patch(map[string]any{"prompt_filter_advanced_config": `{"record_scope":` + invalid + `}`}, http.StatusBadRequest, true)
	}
	assertStatus(true, "events", false)
	call(http.MethodPost, requestPath, requestBody, http.StatusOK, false)
	rows(0)

	for _, state := range []struct {
		inspection bool
		scope      string
		recording  bool
	}{
		{false, "full", false}, {true, "events", false}, {true, "snippets", false}, {true, "full", true},
	} {
		assertSettings(setScope(state.inspection, state.scope), state.inspection, state.scope, state.recording)
		assertStatus(state.inspection, state.scope, state.recording)
		assertReloaded(state.inspection, state.scope, state.recording)
		call(http.MethodPost, requestPath, requestBody, http.StatusOK, false)
		if !state.recording {
			rows(0)
		}
	}
	id := rows(1)[0].ID
	record, err := db.GetPromptRequest(ctx, id)
	if err != nil || string(record.Body) != requestBody {
		t.Fatalf("stored request=%q err=%v", record.Body, err)
	}
	assertReply := func() {
		t.Helper()
		reply, err := db.GetPromptRequestResponse(ctx, id)
		if err != nil || reply == nil || reply.Text != "actual reply" {
			t.Fatalf("stored reply=%+v err=%v", reply, err)
		}
	}
	assertReply()
	assertSettings(patch(map[string]any{
		"prompt_filter_log_matches": false, "prompt_filter_advanced_config": `{"normalization":{"enabled":true},"request_recording_enabled":false}`,
	}, http.StatusOK, true), true, "full", true)

	for i, state := range []string{"off", "snippets"} {
		// For the first turn full is already enabled; the second turn restores it
		// by toggling only the master switch, without writing the scope again.
		assertSettings(patch(map[string]any{"prompt_filter_enabled": true}, http.StatusOK, true), true, "full", true)
		call(http.MethodPost, requestPath+"?switch_before_reply="+state, requestBody, http.StatusOK, false)
		pending := rows(i + 2)[0]
		if reply, err := db.GetPromptRequestResponse(ctx, pending.ID); err != nil || reply != nil || pending.Status != http.StatusOK {
			t.Fatalf("in-flight %s: record=%+v reply=%+v err=%v", state, pending, reply, err)
		}
		if state == "off" {
			assertStatus(false, "full", false)
		} else {
			assertStatus(true, "snippets", false)
		}
		call(http.MethodPost, requestPath, requestBody, http.StatusOK, false)
		rows(i + 2)
	}
	now := time.Now().UTC()
	job, err := db.ClaimPromptRequestTrace(ctx, cfg.PromptTraceExport.Destination(), now, now.Add(time.Minute))
	if err != nil || job == nil || job.RequestID != id {
		t.Fatalf("full trace job=%+v err=%v", job, err)
	}
	if job, err := db.ClaimPromptRequestTrace(ctx, cfg.PromptTraceExport.Destination(), now, now.Add(time.Minute)); err != nil || job != nil {
		t.Fatalf("unexpected trace for a downgraded request: job=%+v err=%v", job, err)
	}
	assertReply()
	detail := fmt.Sprintf("%s/%d", recordsPath, id)
	call(http.MethodGet, detail, "", http.StatusUnauthorized, false)
	if raw := call(http.MethodGet, detail, "", http.StatusOK, true); !strings.Contains(string(raw), "original prompt") {
		t.Fatalf("downgrading hid historical request: %s", raw)
	}
}
