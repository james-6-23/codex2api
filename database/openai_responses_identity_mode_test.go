package database

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestResponsesIdentityModePersistsWithoutRotatingCredentials(t *testing.T) {
	ctx := context.Background()
	db, err := New("sqlite", filepath.Join(t.TempDir(), "responses-policy.db"))
	if err != nil {
		t.Fatalf("New(sqlite): %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	id, err := db.InsertOpenAIResponsesAccount(ctx, "api", map[string]interface{}{
		"upstream_type":           "openai_responses",
		"base_url":                "https://relay.example",
		"api_key":                 "test-key",
		"responses_identity_mode": "api",
	}, "")
	if err != nil {
		t.Fatalf("insert account: %v", err)
	}
	if err := db.SetCooldownWithError(ctx, id, "rate_limited", time.Now().Add(time.Hour), "existing cooldown"); err != nil {
		t.Fatalf("set cooldown: %v", err)
	}
	before, err := db.GetAccountByID(ctx, id)
	if err != nil {
		t.Fatalf("read account: %v", err)
	}
	if got := before.GetCredential("responses_identity_mode"); got != "api" {
		t.Fatalf("inserted mode = %q, want api", got)
	}
	for _, updates := range []map[string]interface{}{
		{"responses_identity_mode": "codex"},
		{"models": []string{"gpt-5.6"}},
	} {
		if err := db.UpdateOpenAIResponsesAccount(ctx, id, "api", updates, ""); err != nil {
			t.Fatalf("update account: %v", err)
		}
		after, err := db.GetAccountByID(ctx, id)
		if err != nil {
			t.Fatalf("read updated account: %v", err)
		}
		if got := after.GetCredential("responses_identity_mode"); got != "codex" {
			t.Fatalf("mode after merge = %q, want codex", got)
		}
		if after.CredentialGeneration != before.CredentialGeneration ||
			after.CooldownReason != before.CooldownReason ||
			!after.CooldownUntil.Valid {
			t.Fatal("mode-only update changed credential generation or cleared cooldown")
		}
		if got := after.GetCredential("api_key"); got != "test-key" {
			t.Fatalf("mode update changed API key to %q", got)
		}
	}
}
