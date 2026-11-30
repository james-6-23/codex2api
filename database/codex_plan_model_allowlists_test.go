package database

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestCodexPlanModelAllowlistsPersistence(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			dsn := filepath.Join(t.TempDir(), "settings.db")
			if driver == "postgres" {
				dsn = os.Getenv("CODEX2API_TEST_POSTGRES_DSN")
				if dsn == "" {
					t.Skip("requires an isolated CODEX2API_TEST_POSTGRES_DSN database")
				}
			}
			db, err := New(driver, dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			want := map[string][]string{"free": {"gpt-a"}}
			for _, change := range []map[string][]string{want, nil, {}} {
				if change != nil {
					want = change
				}
				if err := db.UpdateSystemSettings(context.Background(), &SystemSettings{CodexPlanModelAllowlists: change}); err != nil {
					t.Fatal(err)
				}
				stored, err := db.GetSystemSettings(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				if stored == nil || !reflect.DeepEqual(stored.CodexPlanModelAllowlists, want) {
					t.Fatalf("persisting %v did not retain expected model rules %v", change, want)
				}
			}
			for _, tc := range []struct{ update, want string }{
				{"free", "free"}, {"", "free"}, {"all", "all"}, {"off", "off"},
			} {
				if err := db.UpdateSystemSettings(t.Context(), &SystemSettings{CodexModelAutoSyncMode: tc.update}); err != nil {
					t.Fatal(err)
				}
				stored, err := db.GetSchedulerRuntimeSettings(t.Context())
				if err != nil || stored == nil || stored.CodexModelAutoSyncMode != tc.want {
					t.Fatalf("after mode update %q expected %q, err = %v", tc.update, tc.want, err)
				}
			}
		})
	}
}
