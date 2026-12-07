package database

import (
	"context"
	"fmt"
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
	// 唯一 request_id 隔离夹具：同一个 PG 库重复跑（或 -count=2）不会读到上一次的行。
	requestID := fmt.Sprintf("phase-timing-%d", time.Now().UnixNano())
	// defer 晚于 db.Close 注册，先于它执行；t.Cleanup 要等 helper 返回后才跑，那时连接已关。
	defer func() {
		if _, err := db.conn.ExecContext(context.Background(), `DELETE FROM usage_logs WHERE request_id = $1`, requestID); err != nil {
			t.Errorf("cleanup fixture %s: %v", requestID, err)
		}
	}()
	log := &UsageLogInput{
		AccountID: 1, Endpoint: "/v1/responses", Model: "gpt-5.5", StatusCode: 200, RequestID: requestID,
		FirstTokenMs: 98000, WsAcquireMs: 0,
		UpstreamConnectMs: 120, UpstreamSentMs: 91000, UpstreamHeaderMs: 93500, UpstreamFirstTokenMs: 97900,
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
	var got *UsageLog
	for _, l := range logs {
		if l.RequestID == requestID {
			got = l
		}
	}
	if got == nil {
		t.Fatalf("fixture row %s not found among %d logs", requestID, len(logs))
	}
	if got.FirstTokenMs != 98000 || got.UpstreamConnectMs != 120 || got.UpstreamSentMs != 91000 || got.UpstreamHeaderMs != 93500 || got.UpstreamFirstTokenMs != 97900 {
		t.Fatalf("persisted phases = first:%d connect:%d sent:%d header:%d upstream_first:%d",
			got.FirstTokenMs, got.UpstreamConnectMs, got.UpstreamSentMs, got.UpstreamHeaderMs, got.UpstreamFirstTokenMs)
	}
	page, err := db.ListUsageLogsByTimeRangePaged(ctx, UsageLogFilter{RequestID: requestID, Start: start, End: end, Page: 1, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Logs) != 1 || page.Logs[0].UpstreamHeaderMs != 93500 || page.Logs[0].UpstreamFirstTokenMs != 97900 {
		t.Fatalf("paged phases = %+v", page.Logs)
	}
}
