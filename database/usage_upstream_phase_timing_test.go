package database

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// issue #969：上游 HTTP 分段计时要能落库并原样读回，SQLite 与 PG 两条插入路径都要覆盖。
func TestUsageLogUpstreamPhaseTimingPersistence(t *testing.T) {
	testUsageLogUpstreamPhaseTimingPersistence(t, "sqlite", filepath.Join(t.TempDir(), "phase-timing.db"))
}

func TestUsageLogUpstreamPhaseTimingPersistencePostgres(t *testing.T) {
	dsn := os.Getenv("CODEX2API_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires an isolated CODEX2API_TEST_POSTGRES_DSN database")
	}
	testUsageLogUpstreamPhaseTimingPersistence(t, "postgres", dsn)
}

func testUsageLogUpstreamPhaseTimingPersistence(t *testing.T, driver, dsn string) {
	t.Helper()
	db, err := New(driver, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	log := &UsageLogInput{
		AccountID: 1, Endpoint: "/v1/responses", Model: "gpt-5.5", StatusCode: 200,
		FirstTokenMs: 98000, WsAcquireMs: 0,
		UpstreamConnectMs: 120, UpstreamSentMs: 91000, UpstreamHeaderMs: 93500,
	}
	if err := db.InsertUsageLog(ctx, log); err != nil {
		t.Fatal(err)
	}
	db.FlushUsageLogs()
	start, end := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
	logs, err := db.ListUsageLogsByTimeRange(ctx, start, end)
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 1 {
		t.Fatalf("logs = %d", len(logs))
	}
	got := logs[0]
	if got.FirstTokenMs != 98000 || got.UpstreamConnectMs != 120 || got.UpstreamSentMs != 91000 || got.UpstreamHeaderMs != 93500 {
		t.Fatalf("persisted phases = first:%d connect:%d sent:%d header:%d",
			got.FirstTokenMs, got.UpstreamConnectMs, got.UpstreamSentMs, got.UpstreamHeaderMs)
	}
	page, err := db.ListUsageLogsByTimeRangePaged(ctx, UsageLogFilter{Start: start, End: end, Page: 1, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Logs) != 1 || page.Logs[0].UpstreamHeaderMs != 93500 || page.Logs[0].UpstreamSentMs != 91000 {
		t.Fatalf("paged phases = %+v", page.Logs)
	}
}
