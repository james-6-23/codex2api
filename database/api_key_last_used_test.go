package database

import (
	"path/filepath"
	"testing"
	"time"
)

func TestListAPIKeyLastUsedAtIncludesRetainedAndCleanupUsage(t *testing.T) {
	db, err := New("sqlite", filepath.Join(t.TempDir(), "last-used.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	ctx := t.Context()
	retainedID, err := db.InsertAPIKey(ctx, "retained", "sk-retained")
	if err != nil {
		t.Fatal(err)
	}
	cleanupID, err := db.InsertAPIKey(ctx, "cleanup", "sk-cleanup")
	if err != nil {
		t.Fatal(err)
	}
	unusedID, err := db.InsertAPIKey(ctx, "unused", "sk-unused")
	if err != nil {
		t.Fatal(err)
	}

	base := time.Now().UTC().Truncate(time.Second)
	retainedAt := base.Add(-2 * time.Hour)
	if err := db.InsertUsageLog(ctx, &UsageLogInput{
		APIKeyID: retainedID, AccountID: 1, StatusCode: 200, TotalTokens: 10, CreatedAt: retainedAt,
	}); err != nil {
		t.Fatal(err)
	}
	// A cancelled request must not make a key look used.
	if err := db.InsertUsageLog(ctx, &UsageLogInput{
		APIKeyID: unusedID, AccountID: 1, StatusCode: 499, TotalTokens: 10, CreatedAt: base.Add(-time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	db.FlushUsageLogs()

	cleanupAt := base.Add(-30 * time.Minute)
	if _, err := db.conn.ExecContext(ctx, `INSERT INTO usage_cleanup_quota
		(id, api_key_id, account_id, created_at, total_tokens, user_billed, status_code)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		int64(999), cleanupID, int64(1), db.timeArg(cleanupAt), int64(10), float64(0), 200); err != nil {
		t.Fatal(err)
	}

	got, err := db.ListAPIKeyLastUsedAt(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got[retainedID] != retainedAt {
		t.Fatalf("retained usage time = %v, want %v", got[retainedID], retainedAt)
	}
	if got[cleanupID] != cleanupAt {
		t.Fatalf("cleanup usage time = %v, want %v", got[cleanupID], cleanupAt)
	}
	if _, ok := got[unusedID]; ok {
		t.Fatalf("499-only key should not have a last-used time: %v", got[unusedID])
	}
}
