package database

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWSFallbackPersistence(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			dsn := filepath.Join(t.TempDir(), "fallback.db")
			if driver == "postgres" {
				dsn = os.Getenv("CODEX2API_TEST_POSTGRES_DSN")
				if dsn == "" {
					t.Skip("requires isolated PostgreSQL")
				}
			}
			db, err := New(driver, dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			s := &SystemSettings{SiteName: "fallback"}
			check := func(want CodexWSFallbackSettings) {
				t.Helper()
				if err := db.UpdateSystemSettings(t.Context(), s); err != nil {
					t.Fatal(err)
				}
				got, err := db.GetSystemSettings(t.Context())
				if err != nil || got == nil || ParseCodexWSFallbackSettings(got.CodexWSFallbackJSON) != want {
					t.Fatal("round trip failed", err)
				}
			}
			check(DefaultCodexWSFallbackSettings())
			s.CodexWSFallbackJSON = `{"codex_ws_fallback_enabled":false,"codex_ws_fallback_cooldown_seconds":724}`
			want := DefaultCodexWSFallbackSettings()
			want.Enabled = false
			want.CooldownSeconds = 724
			check(want)
			s.CodexWSFallbackJSON = ""
			check(want)
		})
	}
}
