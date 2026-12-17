package database

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFilteredUsageCleanup(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			dsn := filepath.Join(t.TempDir(), "logs.db")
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
			t.Cleanup(func() { db.Close() })
			ctx := t.Context()
			id := newWeeklyResetKey(t, db)
			accountID := int64(77)
			f := UsageLogFilter{Start: time.Now().Add(-time.Hour), End: time.Now().Add(time.Minute), APIKeyID: &id, AccountID: &accountID, Model: "target"}
			add := func(model string) {
				if err := db.InsertUsageLog(ctx, &UsageLogInput{APIKeyID: id, AccountID: accountID, StatusCode: 200, Model: model, Endpoint: "/v1/responses", TotalTokens: 10, InputTokens: 7, OutputTokens: 3, FirstTokenMs: 10, RequestedReasoningEffort: "medium", ReasoningEffort: "high"}); err != nil {
					t.Fatal(err)
				}
				db.FlushUsageLogs()
			}
			add("keep")
			add("target")
			preview, err := db.PreviewUsageCleanup(ctx, f)
			if err != nil || preview.Count != 1 {
				t.Fatal(preview, err)
			}
			add("target")
			if _, err = db.CleanupUsageLogs(ctx, f, preview.Fingerprint); !errors.Is(err, ErrUsageCleanupChanged) {
				t.Fatalf("stale selection: %v", err)
			}
			before, err := db.loadUsageStatsRollup(ctx, "")
			if err != nil {
				t.Fatal(err)
			}
			preview, err = db.PreviewUsageCleanup(ctx, f)
			if err != nil || preview.Count != 2 {
				t.Fatal(preview, err)
			}
			if n, err := db.CleanupUsageLogs(ctx, f, preview.Fingerprint); err != nil || n != 2 {
				t.Fatal(n, err)
			}
			after, err := db.loadUsageStatsRollup(ctx, "")
			if err != nil || before.TotalRequests != after.TotalRequests || before.TotalTokens != after.TotalTokens || before.FirstTokenMsSum != after.FirstTokenMsSum {
				t.Fatalf("lifetime stats changed %+v %+v %v", before, after, err)
			}
			f.Model = ""
			page, err := db.ListUsageLogsByTimeRangePaged(ctx, f)
			if err != nil || len(page.Logs) != 1 || page.Logs[0].Model != "keep" || page.Logs[0].RequestedReasoningEffort != "medium" || page.Logs[0].ReasoningEffort != "high" {
				t.Fatal("log roundtrip", page, err)
			}
			for _, window := range []time.Duration{time.Hour, 7 * 24 * time.Hour, 30 * 24 * time.Hour} {
				usage, err := db.GetAPIKeyWindowUsage(ctx, id, window)
				if err != nil || usage.Requests != 3 || usage.Tokens != 30 {
					t.Fatal(window, usage, err)
				}
			}
			report, err := db.GetAPIKeySelfUsageReport(ctx, id, f.Start, f.End, 1, 10)
			if err != nil {
				t.Fatal(err)
			}
			if report.Windows.Last5h.Requests != 3 || report.Windows.Last7d.Requests != 3 || report.Windows.Last30d.Requests != 3 || report.Summary.Requests != 1 {
				t.Fatal("self-service quota and logs diverged", report.Windows, report.Summary)
			}
			usage, err := db.GetAPIKeyAccountWindowUsage(ctx, id, time.Hour)
			if err != nil || usage[accountID].Requests != 3 {
				t.Fatal(usage, err)
			}
		})
	}
}
