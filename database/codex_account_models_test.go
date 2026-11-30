package database

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestCodexAccountModelWrites(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			dsn := filepath.Join(t.TempDir(), "models.db")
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
			ctx := context.Background()
			id, err := db.InsertAccountWithCredentials(ctx, "codex-model-sync", map[string]any{"access_token": "test-model-token", "models": []string{"kept-manual"}, "plan_type": "free"}, "")
			if err != nil {
				t.Fatal(err)
			}
			row, err := db.GetAccountByID(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			legacy := row.CodexModelState()
			if legacy.Source != CodexModelsManual {
				t.Fatal("legacy manual override lost")
			}
			got, saved, err := db.SaveCodexAccountModels(ctx, id, []string{"new"}, &legacy, false, true)
			if err != nil || saved || !slices.Equal(legacy.Models, got.Models) {
				t.Fatalf("automatic overwrite of manual models: %v %v", saved, err)
			}
			current, saved, err := db.SaveCodexAccountModels(ctx, id, []string{"a", "b"}, &legacy, true, false)
			if err != nil || !saved || current.Source != CodexModelsUpstream {
				t.Fatalf("explicit sync: %+v %v", current, err)
			}
			projection, err := db.ListAccountListProjection(ctx, UpstreamChannelCodex)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, r := range projection {
				if r.ID == id {
					found = r.CodexModelState().Source == CodexModelsUpstream
					break
				}
			}
			if !found {
				t.Fatal("published account projection lost the new source")
			}
			if err := db.UpdateCredentials(ctx, id, map[string]any{"unrelated_fact": "retained"}); err != nil {
				t.Fatal(err)
			}
			updated, saved, err := db.SaveCodexAccountModels(ctx, id, []string{"b"}, &current, false, true)
			if err != nil || !saved || !slices.Equal(updated.Models, []string{"b"}) {
				t.Fatalf("replace models: %+v %v", updated, err)
			}
			if _, _, err := db.SaveCodexAccountModels(ctx, id, []string{"late"}, &current, true, false); !errors.Is(err, ErrCodexModelsChanged) {
				t.Fatalf("stale sync: %v", err)
			}
			wrongGeneration := updated
			wrongGeneration.Generation++
			if _, _, err := db.SaveCodexAccountModels(ctx, id, []string{"wrong"}, &wrongGeneration, true, false); !errors.Is(err, ErrCodexModelsChanged) {
				t.Fatalf("old credential: %v", err)
			}
			if _, _, err := db.SaveCodexAccountModels(ctx, id, nil, &updated, false, false); err == nil {
				t.Fatal("accepted empty upstream list")
			}
			cleared, _, err := db.SaveCodexAccountModels(ctx, id, []string{}, nil, false, false)
			if err != nil || cleared.Source != "" || len(cleared.Models) != 0 {
				t.Fatalf("manual clear: %+v %v", cleared, err)
			}
			if _, _, err := db.SaveCodexAccountModels(ctx, id, []string{"stale"}, &updated, false, false); !errors.Is(err, ErrCodexModelsChanged) {
				t.Fatalf("late write after manual clear: %v", err)
			}
			if err := db.UpdateCredentials(ctx, id, map[string]any{"plan_type": "plus"}); err != nil {
				t.Fatal(err)
			}
			if _, saved, err := db.SaveCodexAccountModels(ctx, id, []string{"restricted"}, &cleared, false, true); err != nil || saved {
				t.Fatalf("free-only after upgrade saved=%v err=%v", saved, err)
			}
			before, err := db.SchedulerOutboxHighWatermark(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := db.SaveCodexAccountModels(ctx, id, []string{}, nil, false, false); err != nil {
				t.Fatal(err)
			}
			events, err := db.ListSchedulerOutboxEventsAfter(ctx, before, 16)
			if err != nil {
				t.Fatal(err)
			}
			if len(events) == 0 {
				t.Fatal("changing revision with identical model list must notify other replicas")
			}
			row, err = db.GetAccountByID(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if row.CredentialGeneration != legacy.Generation || row.GetCredential("unrelated_fact") != "retained" || row.GetCredential("access_token") != "test-model-token" {
				t.Fatal("model writes changed unrelated credentials")
			}
		})
	}
}
