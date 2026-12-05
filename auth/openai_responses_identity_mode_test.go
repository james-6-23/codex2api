package auth

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/codex2api/database"
)

func TestNormalizeResponsesIdentityMode(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  string
		valid bool
	}{
		{"", ResponsesIdentityModeCodex, false},
		{"codex", ResponsesIdentityModeCodex, true},
		{" CODEX ", ResponsesIdentityModeCodex, true},
		{"api", ResponsesIdentityModeAPI, true},
		{" API ", ResponsesIdentityModeAPI, true},
		{"unknown", ResponsesIdentityModeCodex, false},
	} {
		t.Run(tc.input, func(t *testing.T) {
			if got := NormalizeResponsesIdentityMode(tc.input); got != tc.want {
				t.Fatalf("normalized mode = %q, want %q", got, tc.want)
			}
			if got := IsValidResponsesIdentityMode(tc.input); got != tc.valid {
				t.Fatalf("valid = %v, want %v", got, tc.valid)
			}
		})
	}
}

func TestOpenAIResponsesIdentityModeIsScopedToAPIAccounts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		account *Account
		want    string
	}{
		{"nil", nil, ResponsesIdentityModeCodex},
		{"legacy", &Account{UpstreamType: UpstreamOpenAIResponses, BaseURL: "https://relay.example", APIKey: "test-key"}, ResponsesIdentityModeCodex},
		{"api", &Account{UpstreamType: UpstreamOpenAIResponses, BaseURL: "https://relay.example", APIKey: "test-key", ResponsesIdentityMode: ResponsesIdentityModeAPI}, ResponsesIdentityModeAPI},
		{"oauth ignores api policy", &Account{AccessToken: "test-token", ResponsesIdentityMode: ResponsesIdentityModeAPI}, ResponsesIdentityModeCodex},
		{"other upstream ignores api policy", &Account{UpstreamType: UpstreamGrok, BaseURL: "https://relay.example", APIKey: "test-key", ResponsesIdentityMode: ResponsesIdentityModeAPI}, ResponsesIdentityModeCodex},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.account.OpenAIResponsesIdentityMode(); got != tc.want {
				t.Fatalf("effective mode = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestResponsesIdentityModeLoadsAndAppliesPersistedChanges(t *testing.T) {
	ctx := context.Background()
	db, err := database.New("sqlite", filepath.Join(t.TempDir(), "responses-mode.db"))
	if err != nil {
		t.Fatalf("database.New: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	id, err := db.InsertOpenAIResponsesAccount(ctx, "legacy-api", map[string]interface{}{
		"upstream_type": UpstreamOpenAIResponses,
		"base_url":      "https://relay.example",
		"api_key":       "test-key",
		"models":        []string{"gpt-5.6"},
	}, "")
	if err != nil {
		t.Fatalf("insert account: %v", err)
	}
	store := NewStore(db, nil, nil)
	row, err := db.GetAccountByID(ctx, id)
	if err != nil {
		t.Fatalf("load account: %v", err)
	}
	account := store.buildAccountFromRow(ctx, row, nil)
	if account == nil {
		t.Fatal("legacy account did not load")
	}
	store.AddAccount(account)
	if got := account.OpenAIResponsesIdentityMode(); got != ResponsesIdentityModeCodex {
		t.Fatalf("legacy mode = %q, want codex", got)
	}
	if openAIResponsesRuntimeConfigDiffers(account, row) {
		t.Fatal("missing stored mode must match legacy codex default")
	}

	if err := db.UpdateOpenAIResponsesAccount(ctx, id, "legacy-api", map[string]interface{}{
		ResponsesIdentityModeCredentialKey: ResponsesIdentityModeAPI,
	}, ""); err != nil {
		t.Fatalf("update mode: %v", err)
	}
	row, err = db.GetAccountByID(ctx, id)
	if err != nil {
		t.Fatalf("load updated account: %v", err)
	}
	if !openAIResponsesRuntimeConfigDiffers(account, row) {
		t.Fatal("reconciliation did not detect a mode-only change")
	}
	// The normal immediate-apply path reloads persisted policy without changing
	// its existing public signature or treating policy as credential rotation.
	if !store.ApplyOpenAIResponsesConfig(id, account.BaseURL, "", account.Models, "", "auto", "", "") {
		t.Fatal("apply config failed")
	}
	if got := account.OpenAIResponsesIdentityMode(); got != ResponsesIdentityModeAPI {
		t.Fatalf("live mode = %q, want api", got)
	}
	if openAIResponsesRuntimeConfigDiffers(account, row) {
		t.Fatal("runtime policy still differs after applying persisted config")
	}
	reloaded := store.buildAccountFromRow(ctx, row, nil)
	if reloaded == nil || reloaded.OpenAIResponsesIdentityMode() != ResponsesIdentityModeAPI {
		t.Fatal("persisted api mode was not restored on reload")
	}

	// A caller with no database cannot accidentally reset an existing policy.
	memoryStore := NewStore(nil, nil, nil)
	memoryStore.AddAccount(reloaded)
	if !memoryStore.ApplyOpenAIResponsesConfig(id, reloaded.BaseURL, "", reloaded.Models, "", "auto", "", "") {
		t.Fatal("in-memory config update failed")
	}
	if got := reloaded.OpenAIResponsesIdentityMode(); got != ResponsesIdentityModeAPI {
		t.Fatalf("in-memory config update reset policy to %q", got)
	}
}

func TestResponsesIdentityModeOutboxProjection(t *testing.T) {
	store := NewStore(nil, nil, nil)
	dst := &Account{
		DBID: 1, UpstreamType: UpstreamOpenAIResponses,
		BaseURL: "https://relay.example", APIKey: "test-key",
		ResponsesIdentityMode: ResponsesIdentityModeCodex,
	}
	src := &Account{
		DBID: 1, UpstreamType: UpstreamOpenAIResponses,
		BaseURL: "https://relay.example", APIKey: "test-key",
		ResponsesIdentityMode: ResponsesIdentityModeAPI,
	}
	store.applyPersistentAccountSnapshot(dst, src, true)
	if got := dst.OpenAIResponsesIdentityMode(); got != ResponsesIdentityModeAPI {
		t.Fatalf("outbox projection mode = %q, want api", got)
	}
}
