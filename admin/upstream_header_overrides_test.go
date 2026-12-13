package admin

import (
	"database/sql"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/codex2api/proxy"
)

func TestUpstreamHeaderOverridesSettings(t *testing.T) {
	h, db, path := newImagesSettingsHandler(t)
	want := map[string]string{"X-Source": "pool", "User-Agent": "custom/1"}
	check := func(want map[string]string) {
		t.Helper()
		get := invokeResponseCacheSettingsAdmin(t, h, http.MethodGet, nil)
		got := decodeResponseCacheSettingsResponse(t, get).UpstreamHeaderOverrides
		persisted, err := db.GetSystemSettings(t.Context())
		if err != nil || persisted == nil || !maps.Equal(persisted.UpstreamHeaderOverrides, want) {
			t.Fatalf("unexpected stored overrides: %v", err)
		}
		if get.Code != 200 || got == nil || !maps.Equal(got, want) || !maps.Equal(proxy.CurrentUpstreamHeaderOverrides().Values(), want) {
			t.Fatalf("GET %d, headers %v, want %v", get.Code, got, want)
		}
		proxy.ApplyRuntimeSettings(proxy.DefaultRuntimeSettings())
		proxy.ApplyRuntimeSettingsFromSystem(persisted)
		if !maps.Equal(proxy.CurrentUpstreamHeaderOverrides().Values(), want) {
			t.Fatal("reload lost headers")
		}
	}
	check(map[string]string{})
	for _, patch := range []map[string]any{
		{"upstream_header_overrides": map[string]string{" x-SOURCE ": " pool ", "user-agent": "custom/1"}},
		{"site_name": "unrelated"},
	} {
		put := invokeResponseCacheSettingsAdmin(t, h, http.MethodPut, patch)
		if put.Code != 200 || !maps.Equal(decodeResponseCacheSettingsResponse(t, put).UpstreamHeaderOverrides, want) {
			t.Fatalf("PUT %d did not return effective headers", put.Code)
		}
		check(want)
	}

	for _, invalid := range []string{
		`null`, `[]`, `{"X-A":1}`, `{"X-A":null}`, `{"X-A":"a","X-A":"b"}`,
		`{"X-A":"a","x-a":"b"}`, `{"Authorization":"private-marker"}`, `{"X-Name":"private-marker\r\nBad: a"}`,
	} {
		raw := []byte(`{"test_model":"bad-update","upstream_header_overrides":` + invalid + `}`)
		put := invokeRawResponseCacheSettingsAdmin(t, h, http.MethodPut, raw)
		if put.Code != http.StatusBadRequest || strings.Contains(put.Body.String(), "private-marker") || h.store.GetTestModel() == "bad-update" {
			t.Fatalf("unsafe rejection for %s (status %d)", invalid, put.Code)
		}
	}
	check(want)
	clear := map[string]any{"upstream_header_overrides": map[string]string{}}
	if put := invokeResponseCacheSettingsAdmin(t, h, http.MethodPut, clear); put.Code != http.StatusOK {
		t.Fatalf("clear: %d", put.Code)
	}
	check(map[string]string{})

	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec(`CREATE TRIGGER reject_override BEFORE INSERT ON system_settings BEGIN SELECT RAISE(ABORT, 'forced failure'); END`); err != nil {
		t.Fatal(err)
	}
	put := invokeResponseCacheSettingsAdmin(t, h, http.MethodPut, map[string]any{"upstream_header_overrides": want})
	if put.Code != http.StatusInternalServerError {
		t.Fatalf("failed persistence: %d", put.Code)
	}
	check(map[string]string{})
}
