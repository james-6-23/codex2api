package database

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestImagesSettingsMigrateExistingSQLite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.db")
	db, err := New("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	// Recreate an existing deployment's settings row and pre-native schema.
	err = db.UpdateSystemSettings(ctx, &SystemSettings{CodexImagesMainModel: "gpt-5.6-sol"})
	if err == nil {
		_, err = db.conn.ExecContext(ctx, "ALTER TABLE system_settings DROP COLUMN codex_images_native_enabled")
	}
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	db, err = New("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err := db.GetSystemSettings(ctx)
	if err != nil || got == nil || got.CodexImagesMainModel != "gpt-5.6-sol" || got.CodexImagesNativeEnabled {
		t.Fatalf("failed to retain bridge settings after upgrade: %v", err)
	}
}

func TestImagesSettingsPersistencePostgres(t *testing.T) {
	dsn := os.Getenv("CODEX2API_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires an isolated CODEX2API_TEST_POSTGRES_DSN database")
	}
	db, err := New("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	for _, tc := range []struct {
		model  string
		native bool
	}{
		{"gpt-5.6-sol", false},
		{"gpt-5.6-terra", true},
		{"", false},
	} {
		settings, err := db.GetSystemSettings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if settings == nil {
			settings = &SystemSettings{}
		}
		settings.CodexImagesMainModel = tc.model
		settings.CodexImagesNativeEnabled = tc.native
		if err := db.UpdateSystemSettings(ctx, settings); err != nil {
			t.Fatal(err)
		}
		got, err := db.GetSystemSettings(ctx)
		if err != nil || got == nil || got.CodexImagesMainModel != tc.model || got.CodexImagesNativeEnabled != tc.native {
			t.Fatalf("image settings did not persist model %q and native mode %t: %v", tc.model, tc.native, err)
		}
	}
}
