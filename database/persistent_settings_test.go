package database

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestPersistentSettingsDefaultsAndLegacyValues(t *testing.T) {
	want := PersistentSettings{PersistentFirstTokenTimeoutSec: 600, PersistentSilenceExempt: true, BackgroundResponsesEnabled: false, ResponseBindingTTLHours: 25}
	if got := DefaultPersistentSettings(); got != want {
		t.Fatalf("defaults=%+v, want %+v", got, want)
	}
	for _, raw := range []string{"", "{}", "not json", "null", `{"persistent_first_token_timeout_seconds":0,"response_binding_ttl_hours":24}`} {
		if got := ParsePersistentSettings(raw); got != want {
			t.Fatalf("fallback for %q=%+v", raw, got)
		}
	}
	want.PersistentFirstTokenTimeoutSec = 0
	want.PersistentSilenceExempt = false
	if got := ParsePersistentSettings(`{"persistent_first_token_timeout_seconds":0,"persistent_silence_exempt":false}`); got != want {
		t.Fatalf("lost zero values or missing field defaults: %+v", got)
	}
}

func TestPersistentSettingsSystemSettingsRoundTrip(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			dsn := filepath.Join(t.TempDir(), "settings.db")
			if driver == "postgres" {
				dsn = os.Getenv("CODEX2API_TEST_POSTGRES_DSN")
				if dsn == "" {
					t.Skip("requires isolated CODEX2API_TEST_POSTGRES_DSN")
				}
			}
			db, err := New(driver, dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			ctx := t.Context()
			settings := &SystemSettings{SiteName: "persistent roundtrip", PersistentSettingsJSON: "{}", AutoResetCredits5hExhaustionEnabled: true, DisableChatCompletions: true}
			check := func(want PersistentSettings) {
				t.Helper()
				got, err := db.GetSystemSettings(ctx)
				if err != nil || got == nil {
					t.Fatal("cannot load system settings", err)
				}
				if got.SiteName != "persistent roundtrip" || !got.AutoResetCredits5hExhaustionEnabled || !got.DisableChatCompletions {
					t.Fatal("unrelated settings changed")
				}
				if got.PersistentSettingsJSON != settings.PersistentSettingsJSON || ParsePersistentSettings(got.PersistentSettingsJSON) != want {
					t.Fatalf("persistent_settings=%q, want %+v", got.PersistentSettingsJSON, want)
				}
			}
			if err := db.UpdateSystemSettings(ctx, settings); err != nil {
				t.Fatal(err)
			}
			check(DefaultPersistentSettings())
			want := PersistentSettings{PersistentFirstTokenTimeoutSec: 0, PersistentSilenceExempt: false, BackgroundResponsesEnabled: true, ResponseBindingTTLHours: 168}
			raw, err := json.Marshal(want)
			if err != nil {
				t.Fatal(err)
			}
			settings.PersistentSettingsJSON = string(raw)
			if err := db.UpdateSystemSettings(ctx, settings); err != nil {
				t.Fatal(err)
			}
			check(want)
			// Older callers that know nothing about this field must not reset it.
			other := *settings
			other.PersistentSettingsJSON = ""
			if err := db.UpdateSystemSettings(ctx, &other); err != nil {
				t.Fatal(err)
			}
			check(want)
			other.SiteName = "invalid write"
			for _, bad := range []string{"{", "null", "[]", `{"background_responses_enabled":"yes"}`, `{"persistent_silence_exempt":1}`, `{"persistent_first_token_timeout_seconds":-1}`, `{"persistent_first_token_timeout_seconds":86401}`, `{"response_binding_ttl_hours":24}`, `{"response_binding_ttl_hours":169}`} {
				other.PersistentSettingsJSON = bad
				if err := db.UpdateSystemSettings(ctx, &other); err == nil {
					t.Fatalf("accepted invalid settings %q", bad)
				}
				check(want)
			}
		})
	}
}

func TestPersistentSettingsUpgradeExistingSQLite(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "legacy.db")
	db, err := New("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err = db.UpdateSystemSettings(ctx, &SystemSettings{FirstTokenTimeoutSeconds: 17}); err == nil {
		_, err = db.conn.ExecContext(ctx, "ALTER TABLE system_settings DROP COLUMN persistent_settings")
	}
	_ = db.Close()
	if err != nil {
		t.Fatal(err)
	}
	db, err = New("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err := db.GetSystemSettings(ctx)
	if err != nil || got == nil || got.FirstTokenTimeoutSeconds != 17 || got.PersistentSettingsJSON != "{}" || ParsePersistentSettings(got.PersistentSettingsJSON) != DefaultPersistentSettings() {
		t.Fatalf("migration lost ordinary timeout or default settings: %v", err)
	}
}
