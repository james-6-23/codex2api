package database

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestModelCapabilitiesPersistenceAndGeneration(t *testing.T) {
	db, err := New("sqlite", filepath.Join(t.TempDir(), "capabilities.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	id, err := db.InsertAccount(ctx, "caps", "test-refresh", "")
	if err != nil {
		t.Fatal(err)
	}
	row, err := db.GetAccountByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := ModelCapabilitySnapshot{AccountID: id, CredentialGeneration: row.CredentialGeneration, ObservedAt: 10, Models: map[string]map[string]json.RawMessage{"gpt-5.6-sol": {"context_window": json.RawMessage("1000"), "use_responses_lite": json.RawMessage("true")}, "gpt-5.4": {"context_window": json.RawMessage("500")}}}
	if err := db.SaveModelCapabilities(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	snapshot.ObservedAt = 20
	snapshot.Models = map[string]map[string]json.RawMessage{"gpt-5.6-sol": {"context_window": json.RawMessage("800")}}
	if err := db.SaveModelCapabilities(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	snapshot.ObservedAt = 15
	snapshot.Models = map[string]map[string]json.RawMessage{"gpt-5.6-sol": {
		"context_window":    json.RawMessage("900"),
		"prefer_websockets": json.RawMessage("true"),
	}}
	if err := db.SaveModelCapabilities(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	stored, err := db.ListModelCapabilities(ctx, []int64{id})
	if err != nil {
		t.Fatal(err)
	}
	got := stored[id]
	if len(got.Models) != 2 || string(got.Models["gpt-5.6-sol"]["context_window"]) != "800" || string(got.Models["gpt-5.6-sol"]["use_responses_lite"]) != "true" || string(got.Models["gpt-5.6-sol"]["prefer_websockets"]) != "true" {
		t.Fatalf("partial/stale sync lost capabilities: %+v", got)
	}
	if _, err := db.conn.ExecContext(ctx, `UPDATE accounts SET credential_generation=credential_generation+1 WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	snapshot.ObservedAt = 30
	if err := db.SaveModelCapabilities(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	stored, err = db.ListModelCapabilities(ctx, []int64{id})
	if err != nil {
		t.Fatal(err)
	}
	if len(stored) != 0 {
		t.Fatal("old credential generation remained visible")
	}
	snapshot.CredentialGeneration++
	snapshot.Models = map[string]map[string]json.RawMessage{"gpt-5.6-sol": {"context_window": json.RawMessage("600")}}
	if err := db.SaveModelCapabilities(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	stored, err = db.ListModelCapabilities(ctx, []int64{id})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := stored[id].Models["gpt-5.6-sol"]["use_responses_lite"]; ok {
		t.Fatal("new credentials inherited old capabilities")
	}
}

func TestReasoningDeclarationTracksOneObservationPerModel(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			if driver == "postgres" && os.Getenv("CODEX2API_TEST_POSTGRES_DSN") == "" {
				t.Skip("requires isolated CODEX2API_TEST_POSTGRES_DSN")
			}
			testReasoningDeclaration(t, pendingAccountDB(t, driver))
		})
	}
}

func testReasoningDeclaration(t *testing.T, db *DB) {
	t.Helper()
	ctx := context.Background()
	id, err := db.InsertAccount(ctx, "caps", "test-refresh", "")
	if err != nil {
		t.Fatal(err)
	}
	row, err := db.GetAccountByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	const model = "gpt-6.2-sol"
	save := func(at int64, slug string, fields map[string]json.RawMessage) {
		t.Helper()
		err := db.SaveModelCapabilities(ctx, ModelCapabilitySnapshot{
			AccountID: id, CredentialGeneration: row.CredentialGeneration, ObservedAt: at,
			Models: map[string]map[string]json.RawMessage{slug: fields},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	check := func(wantLevels, wantDefault string) {
		t.Helper()
		snapshots, err := db.ListModelCapabilities(ctx, []int64{id})
		if err != nil {
			t.Fatal(err)
		}
		snapshot := snapshots[id]
		levels, defaultLevel := snapshot.ReasoningDeclaration(model)
		if string(levels) != wantLevels || string(defaultLevel) != wantDefault {
			t.Fatalf("got levels %q and default %q, want %q and %q", levels, defaultLevel, wantLevels, wantDefault)
		}
		if _, ok := snapshot.Models[model][reasoningDeclarationKey]; ok {
			t.Fatal("internal observation leaked into model capabilities")
		}
	}

	both := map[string]json.RawMessage{
		"supported_reasoning_levels": json.RawMessage(`["low","high"]`),
		"default_reasoning_level":    json.RawMessage(`"high"`),
	}
	// Existing rows may have acquired these fields from different manifests.
	legacy := `{"gpt-6.2-sol":{"supported_reasoning_levels":["low","high"],"default_reasoning_level":"high"}}`
	_, err = db.conn.ExecContext(ctx, `INSERT INTO model_capability_snapshots(account_id,credential_generation,observed_at,models_json) VALUES($1,$2,$3,$4)`, id, row.CredentialGeneration, 10, legacy)
	if err != nil {
		t.Fatal(err)
	}
	check("", "")
	save(9, model, both)
	check("", "")
	save(20, model, both)
	check(`["low","high"]`, `"high"`)
	save(50, "gpt-6-astra", map[string]json.RawMessage{})
	check(`["low","high"]`, `"high"`)
	// Finishing persistence after the newer Astra observation must not discard
	// this Sol observation. A missing default must invalidate the old default.
	save(30, model, map[string]json.RawMessage{"supported_reasoning_levels": json.RawMessage(`["low"]`)})
	check(`["low"]`, "")
	save(40, model, map[string]json.RawMessage{"context_window": json.RawMessage("1000")})
	check("", "")
	save(35, model, both)
	check("", "")
	save(60, model, both)
	check(`["low","high"]`, `"high"`)
	if _, err := db.conn.ExecContext(ctx, `UPDATE accounts SET credential_generation=credential_generation+1 WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	save(70, model, both)
	check("", "")
}

func TestReasoningEvidencePreservesCapabilitySnapshotSizeLimit(t *testing.T) {
	db := pendingAccountDB(t, "sqlite")
	ctx := context.Background()
	id, err := db.InsertAccount(ctx, "caps", "test-refresh", "")
	if err != nil {
		t.Fatal(err)
	}
	row, err := db.GetAccountByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	levels := make([]map[string]string, 0)
	for _, effort := range []string{"none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra"} {
		levels = append(levels, map[string]string{"effort": effort, "description": strings.Repeat("x", 500)})
	}
	raw, err := json.Marshal(levels)
	if err != nil {
		t.Fatal(err)
	}
	models := make(map[string]map[string]json.RawMessage)
	for index := range 300 {
		models[fmt.Sprintf("gpt-%d", index)] = map[string]json.RawMessage{"supported_reasoning_levels": raw}
	}
	if err := db.SaveModelCapabilities(ctx, ModelCapabilitySnapshot{
		AccountID: id, CredentialGeneration: row.CredentialGeneration, ObservedAt: 1, Models: models,
	}); err != nil {
		t.Fatal(err)
	}
	snapshots, err := db.ListModelCapabilities(ctx, []int64{id})
	if err != nil {
		t.Fatal(err)
	}
	snapshot := snapshots[id]
	if len(snapshot.Models) != len(models) || string(snapshot.Models["gpt-1"]["supported_reasoning_levels"]) != string(raw) {
		t.Fatal("ordinary discovery prevented a valid Codex capability snapshot from being saved")
	}
	if levels, _ := snapshot.ReasoningDeclaration("gpt-1"); levels != nil {
		t.Fatal("expected public evidence to be omitted under size pressure")
	}
}
