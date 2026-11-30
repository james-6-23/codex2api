package admin

import (
	"context"
	"database/sql"
	"net/http"
	"reflect"
	"testing"
)

func TestCodexPlanModelAllowlistsSettings(t *testing.T) {
	h, db, _ := newImagesSettingsHandler(t)
	free := []string{"gpt-a", "gpt-b"}
	onePlan := map[string][]string{"free": free}
	twoPlans := map[string][]string{"free": free, "prolite": {"gpt-prolite"}}
	for _, tc := range []struct {
		patch map[string]any
		want  map[string][]string
	}{
		{map[string]any{"codex_plan_model_allowlists": map[string][]string{" FREE ": {" gpt-b ", "gpt-a", "GPT-A"}, "prolite": {"gpt-prolite"}}}, twoPlans},
		{map[string]any{"site_name": "keep model rules"}, twoPlans},
		{map[string]any{"codex_plan_model_allowlists": map[string][]string{"free": free, "prolite": {}}}, onePlan},
		{map[string]any{"codex_plan_model_allowlists": map[string][]string{}}, map[string][]string{}},
	} {
		put := invokeResponseCacheSettingsAdmin(t, h, http.MethodPut, tc.patch)
		if put.Code != http.StatusOK || !reflect.DeepEqual(decodeResponseCacheSettingsResponse(t, put).CodexPlanModelAllowlists, tc.want) {
			t.Fatalf("PUT status=%d, body=%s", put.Code, put.Body.String())
		}
		stored, err := db.GetSystemSettings(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if stored == nil || !reflect.DeepEqual(stored.CodexPlanModelAllowlists, tc.want) {
			t.Fatalf("persisted settings did not match %v", tc.want)
		}
		get := invokeResponseCacheSettingsAdmin(t, h, http.MethodGet, nil)
		if get.Code != http.StatusOK || !reflect.DeepEqual(decodeResponseCacheSettingsResponse(t, get).CodexPlanModelAllowlists, tc.want) {
			t.Fatalf("GET status=%d, body=%s", get.Code, get.Body.String())
		}
	}
}

func TestCodexPlanModelAllowlistsRejectedUpdatePreservesRules(t *testing.T) {
	h, db, path := newImagesSettingsHandler(t)
	initial := map[string][]string{"free": {"gpt-safe"}}
	response := invokeResponseCacheSettingsAdmin(t, h, http.MethodPut, map[string]any{"codex_plan_model_allowlists": initial})
	if response.Code != http.StatusOK {
		t.Fatalf("initial PUT status=%d", response.Code)
	}
	for _, raw := range []string{`null`, `["free"]`, `{"free":null}`, `{"free":["*-sol"]}`, `{"free":[]," Free ":["gpt-a"]}`} {
		res := invokeRawResponseCacheSettingsAdmin(t, h, http.MethodPut, []byte(`{"codex_plan_model_allowlists":`+raw+`}`))
		if res.Code != http.StatusBadRequest {
			t.Fatalf("PUT %s returned %d, want 400", raw, res.Code)
		}
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec(`CREATE TRIGGER reject_plan_rules BEFORE INSERT ON system_settings BEGIN SELECT RAISE(ABORT, 'write failure'); END`); err != nil {
		t.Fatal(err)
	}
	res := invokeResponseCacheSettingsAdmin(t, h, http.MethodPut, map[string]any{"codex_plan_model_allowlists": map[string][]string{}})
	if res.Code != http.StatusInternalServerError {
		t.Fatalf("failed write status=%d, want 500", res.Code)
	}
	stored, err := db.GetSystemSettings(context.Background())
	if err != nil || stored == nil || !reflect.DeepEqual(initial, stored.CodexPlanModelAllowlists) || !reflect.DeepEqual(initial, h.store.GetCodexPlanModelAllowlists()) {
		t.Fatal("rejected update changed model rules")
	}
}

func TestCodexModelAutoSyncSettings(t *testing.T) {
	h, db, _ := newImagesSettingsHandler(t)
	get := invokeResponseCacheSettingsAdmin(t, h, http.MethodGet, nil)
	if got := decodeResponseCacheSettingsResponse(t, get).CodexModelAutoSyncMode; got != "off" {
		t.Fatalf("default mode = %q", got)
	}
	for _, tc := range []struct {
		patch map[string]any
		code  int
		want  string
	}{
		{map[string]any{"codex_model_auto_sync_mode": "free"}, 200, "free"},
		{map[string]any{"site_name": "test"}, 200, "free"},
		{map[string]any{"codex_model_auto_sync_mode": "something-else"}, 400, "free"},
		{map[string]any{"codex_model_auto_sync_mode": "all"}, 200, "all"},
		{map[string]any{"codex_model_auto_sync_mode": "off"}, 200, "off"},
	} {
		put := invokeResponseCacheSettingsAdmin(t, h, http.MethodPut, tc.patch)
		if put.Code != tc.code {
			t.Fatalf("PUT %v = %d", tc.patch, put.Code)
		}
		stored, err := db.GetSystemSettings(context.Background())
		if err != nil || stored == nil || stored.CodexModelAutoSyncMode != tc.want || h.store.GetCodexModelAutoSyncMode() != tc.want {
			t.Fatalf("after PUT %v, expected persisted and applied mode %q (err=%v)", tc.patch, tc.want, err)
		}
	}
}
