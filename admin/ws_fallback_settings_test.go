package admin

import (
	"net/http"
	"testing"

	"github.com/codex2api/database"
	"github.com/codex2api/proxy"
)

func TestWSFallbackSettings(t *testing.T) {
	h, db, _ := newImagesSettingsHandler(t)
	want := database.DefaultCodexWSFallbackSettings()
	check := func(method string, patch map[string]any) {
		t.Helper()
		resp := invokeResponseCacheSettingsAdmin(t, h, method, patch)
		if resp.Code != 200 {
			t.Fatalf("status %d: %s", resp.Code, resp.Body.String())
		}
		if got := decodeResponseCacheSettingsResponse(t, resp).CodexWSFallbackSettings; got != want {
			t.Fatalf("response=%+v, want %+v", got, want)
		}
		if got := proxy.CurrentRuntimeSettings().WSFallback; got != want {
			t.Fatalf("runtime=%+v", got)
		}
		stored, err := db.GetSystemSettings(t.Context())
		if err != nil || stored == nil || database.ParseCodexWSFallbackSettings(stored.CodexWSFallbackJSON) != want {
			t.Fatal("wrong stored settings", err)
		}
		proxy.ApplyRuntimeSettingsFromSystem(stored)
	}
	check(http.MethodGet, nil)
	want.RespectRetryAfter = false
	want.SessionOn426 = false
	check(http.MethodPut, map[string]any{"codex_ws_fallback_respect_retry_after": false, "codex_ws_fallback_session_on_426": false})
	want.CooldownSeconds = 900
	check(http.MethodPut, map[string]any{"codex_ws_fallback_cooldown_seconds": 900})
	want.Enabled = false
	check(http.MethodPut, map[string]any{"codex_ws_fallback_enabled": false})
	check(http.MethodPut, map[string]any{"site_name": "partial update"})
	for _, seconds := range []int{0, 86401} {
		if resp := invokeResponseCacheSettingsAdmin(t, h, http.MethodPut, map[string]any{"codex_ws_fallback_cooldown_seconds": seconds}); resp.Code != 400 {
			t.Fatalf("invalid cooldown %d: %d", seconds, resp.Code)
		}
	}
	check(http.MethodGet, nil)
}
