package database

import (
	"context"
	"path/filepath"
	"testing"
)

func TestDisableChatCompletionsMigrateExistingSQLite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat-settings.db")
	db, err := New("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := db.UpdateSystemSettings(ctx, &SystemSettings{SiteName: "existing"}); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.conn.ExecContext(ctx, "ALTER TABLE system_settings DROP COLUMN disable_chat_completions"); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()

	db, err = New("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	got, err := db.GetSystemSettings(ctx)
	if err != nil || got == nil || got.DisableChatCompletions {
		t.Fatalf("expected migrated disable_chat_completions=false, got=%+v err=%v", got, err)
	}
	got.DisableChatCompletions = true
	if err := db.UpdateSystemSettings(ctx, got); err != nil {
		t.Fatal(err)
	}
	updated, err := db.GetSystemSettings(ctx)
	if err != nil || updated == nil || !updated.DisableChatCompletions {
		t.Fatalf("expected persisted disable_chat_completions=true, got=%+v err=%v", updated, err)
	}
}
