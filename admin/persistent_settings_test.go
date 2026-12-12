package admin

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/codex2api/database"
	"github.com/codex2api/proxy"
	"github.com/tidwall/gjson"
)

func assertPersistentSettingsResponse(t *testing.T, resp *httptest.ResponseRecorder, want database.PersistentSettings) {
	t.Helper()
	if resp.Code != http.StatusOK {
		t.Fatalf("status %d, want 200: %s", resp.Code, resp.Body.String())
	}
	for _, field := range []string{"persistent_first_token_timeout_seconds", "persistent_silence_exempt", "background_responses_enabled", "response_binding_ttl_hours"} {
		if !gjson.GetBytes(resp.Body.Bytes(), field).Exists() {
			t.Fatalf("missing setting %s", field)
		}
	}
	if got := decodeResponseCacheSettingsResponse(t, resp).PersistentSettings; got != want {
		t.Fatalf("settings response = %+v, want %+v", got, want)
	}
	if got := proxy.CurrentRuntimeSettings().PersistentSettings; got != want {
		t.Fatalf("runtime = %+v, want %+v", got, want)
	}
}

func TestPersistentSettingsAdminPartialUpdates(t *testing.T) {
	h, db, _ := newImagesSettingsHandler(t)
	want := database.DefaultPersistentSettings()
	assertPersistentSettingsResponse(t, invokeResponseCacheSettingsAdmin(t, h, http.MethodGet, nil), want)
	for _, tc := range []struct {
		patch map[string]any
		apply func(*database.PersistentSettings)
	}{
		{map[string]any{"persistent_first_token_timeout_seconds": 86400}, func(s *database.PersistentSettings) { s.PersistentFirstTokenTimeoutSec = 86400 }},
		{map[string]any{"persistent_silence_exempt": false}, func(s *database.PersistentSettings) { s.PersistentSilenceExempt = false }},
		{map[string]any{"background_responses_enabled": true}, func(s *database.PersistentSettings) { s.BackgroundResponsesEnabled = true }},
		{map[string]any{"response_binding_ttl_hours": 168}, func(s *database.PersistentSettings) { s.ResponseBindingTTLHours = 168 }},
		{map[string]any{"site_name": "persistent settings test"}, func(*database.PersistentSettings) {}},
		{map[string]any{"persistent_first_token_timeout_seconds": 0, "response_binding_ttl_hours": 25}, func(s *database.PersistentSettings) {
			s.PersistentFirstTokenTimeoutSec = 0
			s.ResponseBindingTTLHours = 25
		}},
		{map[string]any{"background_responses_enabled": false, "persistent_silence_exempt": true}, func(s *database.PersistentSettings) {
			s.BackgroundResponsesEnabled = false
			s.PersistentSilenceExempt = true
		}},
	} {
		tc.apply(&want)
		resp := invokeResponseCacheSettingsAdmin(t, h, http.MethodPut, tc.patch)
		assertPersistentSettingsResponse(t, resp, want)
		saved, err := db.GetSystemSettings(t.Context())
		if err != nil || saved == nil || database.ParsePersistentSettings(saved.PersistentSettingsJSON) != want {
			t.Fatalf("failed to persist partial update %v: %v", tc.patch, err)
		}
		proxy.ApplyRuntimeSettings(proxy.DefaultRuntimeSettings())
		proxy.ApplyRuntimeSettingsFromSystem(saved)
		assertPersistentSettingsResponse(t, invokeResponseCacheSettingsAdmin(t, h, http.MethodGet, nil), want)
	}
}

func TestPersistentSettingsAdminRejectsInvalidAndFailedWrites(t *testing.T) {
	h, db, path := newImagesSettingsHandler(t)
	want := database.DefaultPersistentSettings()
	want.ResponseBindingTTLHours = 72
	assertPersistentSettingsResponse(t, invokeResponseCacheSettingsAdmin(t, h, http.MethodPut, map[string]any{"response_binding_ttl_hours": 72}), want)
	before, err := db.GetSystemSettings(t.Context())
	if err != nil || before == nil {
		t.Fatal("cannot read initial settings", err)
	}
	assertUnchanged := func() {
		t.Helper()
		after, err := db.GetSystemSettings(t.Context())
		if err != nil || after == nil || before.PersistentSettingsJSON != after.PersistentSettingsJSON || before.SiteName != after.SiteName {
			t.Fatalf("rejected update changed storage: %v", err)
		}
		assertPersistentSettingsResponse(t, invokeResponseCacheSettingsAdmin(t, h, http.MethodGet, nil), want)
	}
	for _, patch := range []map[string]any{
		{"persistent_first_token_timeout_seconds": -1}, {"persistent_first_token_timeout_seconds": 86401},
		{"response_binding_ttl_hours": 24}, {"response_binding_ttl_hours": 169},
		{"persistent_silence_exempt": "off"}, {"background_responses_enabled": 1},
	} {
		patch["site_name"] = "must not be applied"
		resp := invokeResponseCacheSettingsAdmin(t, h, http.MethodPut, patch)
		if resp.Code != http.StatusBadRequest {
			t.Fatalf("patch %v returned %d, want 400", patch, resp.Code)
		}
		assertUnchanged()
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec(`CREATE TRIGGER reject_persistent_settings BEFORE INSERT ON system_settings BEGIN SELECT RAISE(ABORT, 'forced settings write failure'); END`); err != nil {
		t.Fatal(err)
	}
	resp := invokeResponseCacheSettingsAdmin(t, h, http.MethodPut, map[string]any{"background_responses_enabled": true, "persistent_silence_exempt": false})
	if resp.Code != http.StatusInternalServerError {
		t.Fatalf("persistence failure returned %d", resp.Code)
	}
	assertUnchanged()
}
