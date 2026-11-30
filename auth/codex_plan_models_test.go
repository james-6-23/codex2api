package auth

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/codex2api/database"
)

func TestCodexPlanModelInheritance(t *testing.T) {
	rules := map[string][]string{" Free ": {"model-a"}, "pro": {"model-b"}}
	store := NewStore(nil, nil, &database.SystemSettings{CodexPlanModelAllowlists: rules})
	t.Cleanup(store.Stop)
	account := &Account{DBID: 1, PlanType: "FREE"}
	store.AddAccount(account)
	rules[" Free "][0] = "altered-input"
	store.GetCodexPlanModelAllowlists()["free"][0] = "altered-output"
	if !account.HasCodexModelAllowlist() || !account.SupportsCodexModel(" MODEL-A ") || account.SupportsCodexModel("model-b") || len(account.CodexModels()) != 0 {
		t.Fatal("account should inherit the configured free plan without modifying its override")
	}
	store.ApplyAccountModels(1, []string{"model-b"})
	if account.SupportsCodexModel("model-a") || !account.SupportsCodexModel("model-b") {
		t.Fatal("manual override should replace the plan allowlist")
	}
	store.SetCodexPlanModelAllowlists(map[string][]string{"free": {"model-c"}, "pro": {"model-b"}})
	if account.SupportsCodexModel("model-c") {
		t.Fatal("changing plan defaults should preserve a manual override")
	}
	store.ApplyAccountModels(1, nil)
	if !account.SupportsCodexModel("model-c") || account.SupportsCodexModel("model-b") {
		t.Fatal("clearing the override should immediately restore the current plan")
	}
	for _, plan := range []string{"", "team", "prolite"} {
		account.mu.Lock()
		account.PlanType = plan
		account.mu.Unlock()
		if account.HasCodexModelAllowlist() || !account.SupportsCodexModel("model-c") {
			t.Fatalf("plan %q should remain unrestricted", plan)
		}
	}
	account.mu.Lock()
	account.PlanType = "pro"
	account.mu.Unlock()
	if account.SupportsCodexModel("model-c") {
		t.Fatal("reclassification should pick up the current pro rule")
	}
	relay := &Account{DBID: 2, UpstreamType: UpstreamOpenAIResponses, BaseURL: "https://example.org", APIKey: "test", PlanType: "pro"}
	store.AddAccount(relay)
	if relay.HasCodexModelAllowlist() || !relay.SupportsCodexModel("other") {
		t.Fatal("relay accounts must not inherit Codex rules")
	}
	store.SetCodexPlanModelAllowlists(nil)
	if store.HasCodexPlanModelRules() || account.HasCodexModelAllowlist() || !account.SupportsCodexModel("other") {
		t.Fatal("clearing the rules should restore unrestricted matching")
	}
}

func TestCodexPlanModelsReloadOnSettingsEvent(t *testing.T) {
	t.Setenv("CODEX_SCHEDULER_ENGINE", "legacy")
	ctx := context.Background()
	db, err := database.New("sqlite", filepath.Join(t.TempDir(), "plan-models.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	id, err := db.InsertAccountWithCredentials(ctx, "free", map[string]interface{}{"access_token": "test", "plan_type": "free"}, "")
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(db, nil, nil)
	t.Cleanup(store.Stop)
	settings := &database.SystemSettings{CodexPlanModelAllowlists: map[string][]string{"free": {"model-a"}}, CodexModelAutoSyncMode: CodexModelAutoSyncFree}
	if err := db.UpdateSystemSettings(ctx, settings); err != nil {
		t.Fatal(err)
	}
	if err := store.Init(ctx); err != nil {
		t.Fatal(err)
	}
	account := store.FindByID(id)
	if account == nil || !account.SupportsCodexModel("model-a") || account.SupportsCodexModel("model-b") {
		t.Fatal("startup should load the latest rules even when its initial settings were stale")
	}
	if !store.ShouldAutoSyncCodexModels(" Free ") || store.ShouldAutoSyncCodexModels("plus") || store.ShouldAutoSyncCodexModels("") {
		t.Fatal("free-only synchronization should require a known free plan")
	}
	settings.CodexPlanModelAllowlists = map[string][]string{"free": {"model-b"}}
	settings.CodexModelAutoSyncMode = CodexModelAutoSyncAll
	if err := db.UpdateSystemSettings(ctx, settings); err != nil {
		t.Fatal(err)
	}
	waitForSchedulerProjection(t, func() bool {
		return account.SupportsCodexModel("model-b") && !account.SupportsCodexModel("model-a") && store.ShouldAutoSyncCodexModels("plus")
	})
}
