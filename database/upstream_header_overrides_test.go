package database

import (
	"maps"
	"os"
	"path/filepath"
	"testing"
)

func TestUpstreamHeaderOverridesPersistence(t *testing.T) {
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
			headers := map[string]string{"User-Agent": "example/1", "X-Source": "proxy"}
			for _, tc := range []struct{ update, want map[string]string }{
				{headers, headers},
				{nil, headers},
				{map[string]string{"X-Source": "changed"}, map[string]string{"X-Source": "changed"}},
				{map[string]string{}, map[string]string{}},
			} {
				if err := db.UpdateSystemSettings(ctx, &SystemSettings{UpstreamHeaderOverrides: tc.update}); err != nil {
					t.Fatal(err)
				}
				got, err := db.GetSystemSettings(ctx)
				if err != nil || got == nil {
					t.Fatal("cannot load system settings", err)
				}
				if got.UpstreamHeaderOverrides == nil || !maps.Equal(got.UpstreamHeaderOverrides, tc.want) {
					t.Fatalf("after update %v got %v, want %v", tc.update, got.UpstreamHeaderOverrides, tc.want)
				}
			}
		})
	}
}

func TestUpstreamHeaderOverridesUpgradeSQLite(t *testing.T) {
	ctx := t.Context()
	dsn := filepath.Join(t.TempDir(), "legacy.db")
	db, err := New("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.UpdateSystemSettings(ctx, &SystemSettings{MaxConcurrency: 17}); err == nil {
		_, err = db.conn.ExecContext(ctx, "ALTER TABLE system_settings DROP COLUMN upstream_header_overrides")
	}
	if closeErr := db.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	db, err = New("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	check := func() {
		t.Helper()
		got, err := db.GetSystemSettings(ctx)
		if err != nil || got == nil || got.MaxConcurrency != 17 || got.UpstreamHeaderOverrides == nil || len(got.UpstreamHeaderOverrides) != 0 {
			t.Fatalf("expected empty overrides and intact settings: %v", err)
		}
	}
	check()
	// Bad JSON must not partially apply overrides or break loading the other settings.
	if _, err := db.conn.ExecContext(ctx, `UPDATE system_settings SET upstream_header_overrides = '{"X-Source":"proxy","X-Bad":1}' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	check()
}
