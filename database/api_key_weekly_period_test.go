package database

import (
	"context"
	"testing"
	"time"
)

func setWeeklyKeyCreatedAt(t *testing.T, db *DB, id int64, at time.Time) {
	t.Helper()
	if _, err := db.conn.Exec(`UPDATE api_keys SET created_at = $1 WHERE id = $2`, db.timeArg(at), id); err != nil {
		t.Fatal(err)
	}
}

func weeklyWindowAt(t *testing.T, db *DB, id int64, now time.Time) *APIKeyWindowUsage {
	t.Helper()
	usage, err := db.getAPIKeyUsageSince(context.Background(), id, now.Add(-apiKeyWeeklyPeriodLength), apiKeyWeeklyPeriodLength)
	if err != nil {
		t.Fatal(err)
	}
	return usage
}

func assertWeeklyReport(t *testing.T, db *DB, id int64, now, resetAt time.Time, cost float64) {
	t.Helper()
	var report APIKeySelfUsageReport
	if err := db.fillAPIKeySelfAggregates(context.Background(), &report, id, now.Add(-30*24*time.Hour), now, now); err != nil {
		t.Fatal(err)
	}
	weekly := report.Windows.Last7d
	assertWeeklyCost(t, "self report fixed-period cost", weekly.UserBilled, cost)
	if weekly.WindowKind != usageWindowKindFixed || weekly.DecayAt != nil || weekly.ResetAt == nil || !weekly.ResetAt.Equal(resetAt) {
		t.Fatalf("weekly report = %+v, want fixed / no decay / reset at %v", weekly, resetAt)
	}
}

func TestAPIKeyWeeklyPeriodBounds(t *testing.T) {
	anchor := time.Date(2026, time.November, 1, 10, 17, 23, 456789000, time.UTC)
	for _, test := range []struct {
		name     string
		elapsed  time.Duration
		reset    time.Time
		wantFrom time.Time
	}{
		{"creation", 0, time.Time{}, anchor},
		{"unused_until_day_six", 5 * 24 * time.Hour, time.Time{}, anchor},
		{"last_instant", apiKeyWeeklyPeriodLength - time.Nanosecond, time.Time{}, anchor},
		{"exact_boundary", apiKeyWeeklyPeriodLength, time.Time{}, anchor.Add(apiKeyWeeklyPeriodLength)},
		{"many_idle_weeks", 10*apiKeyWeeklyPeriodLength + 3*time.Hour, time.Time{}, anchor.Add(10 * apiKeyWeeklyPeriodLength)},
		{"manual_reset", 8 * 24 * time.Hour, anchor.Add(2 * 24 * time.Hour), anchor.Add(2 * 24 * time.Hour)},
		{"manual_reset_boundary", 9 * 24 * time.Hour, anchor.Add(2 * 24 * time.Hour), anchor.Add(9 * 24 * time.Hour)},
		{"future_anchor", -time.Hour, time.Time{}, anchor},
	} {
		t.Run(test.name, func(t *testing.T) {
			start, end := apiKeyWeeklyPeriodBounds(anchor, test.reset, anchor.Add(test.elapsed))
			if !start.Equal(test.wantFrom) || !end.Equal(test.wantFrom.Add(apiKeyWeeklyPeriodLength)) {
				t.Fatalf("period = [%v, %v), want [%v, %v)", start, end, test.wantFrom, test.wantFrom.Add(apiKeyWeeklyPeriodLength))
			}
		})
	}
}

func testWeeklyFixedOfficialPeriod(t *testing.T, db *DB) {
	id := newWeeklyResetKey(t, db)
	anchor := time.Now().UTC().Truncate(time.Second).Add(-14 * 24 * time.Hour)
	setWeeklyKeyCreatedAt(t, db, id, anchor)
	boundary := anchor.Add(apiKeyWeeklyPeriodLength)
	// Five idle days do not shift the schedule. All consumption on day six
	// becomes available together at the scheduled boundary, not seven days
	// after each individual request.
	insertWeeklyResetLog(t, db, id, anchor.Add(5*24*time.Hour), 80, 800, 200)
	insertWeeklyResetLog(t, db, id, anchor.Add(6*24*time.Hour), 40, 400, 200)
	before := weeklyWindowAt(t, db, id, boundary.Add(-time.Second))
	if before.UserBilled != 120 || before.Tokens != 1200 || before.Requests != 2 || before.WindowEnd == nil || !before.WindowEnd.Equal(boundary) {
		t.Fatalf("before fixed boundary: %+v", before)
	}
	assertWeeklyReport(t, db, id, boundary.Add(-time.Second), boundary, 120)
	after := weeklyWindowAt(t, db, id, boundary)
	if after.UserBilled != 0 || after.Tokens != 0 || after.Requests != 0 {
		t.Fatalf("weekly bucket was not cleared at its boundary: %+v", after)
	}
	assertWeeklyReport(t, db, id, boundary, boundary.Add(apiKeyWeeklyPeriodLength), 0)
	// The half-open boundary belongs to the next bucket.
	insertWeeklyResetLog(t, db, id, boundary, 25, 250, 200)
	assertWeeklyCost(t, "exact boundary request", weeklyWindowAt(t, db, id, boundary).UserBilled, 25)
	assertWeeklyReport(t, db, id, boundary.Add(time.Hour), boundary.Add(apiKeyWeeklyPeriodLength), 25)
	// Compare the rollup path with the exact query as well as the raw report.
	if err := db.RebuildUsageHourlyRollup(context.Background()); err != nil {
		t.Fatal(err)
	}
	assertWeeklyReport(t, db, id, boundary.Add(time.Hour), boundary.Add(apiKeyWeeklyPeriodLength), 25)
	longAfter := anchor.Add(6*apiKeyWeeklyPeriodLength + 3*time.Hour)
	idle := weeklyWindowAt(t, db, id, longAfter)
	if idle.UserBilled != 0 || idle.WindowEnd == nil || !idle.WindowEnd.Equal(anchor.Add(7*apiKeyWeeklyPeriodLength)) {
		t.Fatalf("idle weeks moved the schedule to the next request: %+v", idle)
	}
	assertWeeklyCost(t, "official reset preserves raw monthly bills", weeklyWindow(t, db, id, 30*24*time.Hour).UserBilled, 145)
}

func testWeeklyGiftPreservesOfficialBoundary(t *testing.T, db *DB) {
	id := newWeeklyResetKey(t, db)
	now := time.Now().UTC().Truncate(time.Second)
	anchor := now.Add(-2 * 24 * time.Hour)
	boundary := anchor.Add(apiKeyWeeklyPeriodLength)
	setWeeklyKeyCreatedAt(t, db, id, anchor)
	insertWeeklyResetLog(t, db, id, anchor.Add(-time.Hour), 10, 100, 200)
	insertWeeklyResetLog(t, db, id, now.Add(-time.Hour), 80, 800, 200)
	grant := weeklyReset(t, db, id, "fixed-period-gift")
	assertWeeklyCost(t, "gift covers only the current official period", grant.ExemptedCost, 80)
	reset := weeklyWindow(t, db, id, apiKeyWeeklyPeriodLength)
	if reset.UserBilled != 0 || reset.WindowEnd == nil || !reset.WindowEnd.Equal(boundary) {
		t.Fatalf("gift moved the scheduled boundary: %+v", reset)
	}
	// Full new consumption after the gift stays in the same official bucket.
	insertWeeklyResetLog(t, db, id, grant.ResetAt.Add(time.Second), 120, 1200, 200)
	assertWeeklyCost(t, "gifted consumption before official boundary", weeklyWindowAt(t, db, id, boundary.Add(-time.Second)).UserBilled, 120)
	assertWeeklyReport(t, db, id, boundary.Add(-time.Second), boundary, 120)
	assertWeeklyCost(t, "gifted consumption resets together", weeklyWindowAt(t, db, id, boundary).UserBilled, 0)
	assertWeeklyReport(t, db, id, boundary, boundary.Add(apiKeyWeeklyPeriodLength), 0)
	month := weeklyWindow(t, db, id, 30*24*time.Hour)
	assertWeeklyCost(t, "gift keeps original bills", month.UserBilled, 210)
	assertWeeklyCost(t, "gift keeps bounded monthly exemption", month.CostExempted, 80)
	row, err := db.GetAPIKeyByID(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if row.LastResetAt.Valid || !row.CreatedAt.Equal(anchor) || row.QuotaUsed != 400 {
		t.Fatalf("gift changed ordinary-reset state: %+v", row)
	}
}

func testWeeklyOrdinaryResetReanchorsPeriod(t *testing.T, db *DB) {
	ctx := context.Background()
	for _, kind := range []string{"single", "all", "update"} {
		t.Run(kind, func(t *testing.T) {
			id := newWeeklyResetKey(t, db)
			insertWeeklyResetLog(t, db, id, time.Now().Add(-time.Hour), 80, 800, 200)
			var err error
			switch kind {
			case "single":
				_, err = db.ResetAPIKeyQuota(ctx, id)
			case "all":
				_, err = db.ResetAllAPIKeyQuotas(ctx)
			case "update":
				err = db.UpdateAPIKey(ctx, id, APIKeyUpdate{ResetQuota: true})
			}
			if err != nil {
				t.Fatal(err)
			}
			row, err := db.GetAPIKeyByID(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			usage := weeklyWindow(t, db, id, apiKeyWeeklyPeriodLength)
			if !row.LastResetAt.Valid || usage.WindowEnd == nil || !usage.WindowEnd.Equal(row.LastResetAt.Time.Add(apiKeyWeeklyPeriodLength)) || usage.UserBilled != 0 {
				t.Fatalf("ordinary reset did not anchor a new period: row=%+v usage=%+v", row, usage)
			}
			assertWeeklyCost(t, "ordinary reset keeps monthly bills", weeklyWindow(t, db, id, 30*24*time.Hour).UserBilled, 80)
		})
	}
}

func testWeeklyBatchPeriodParity(t *testing.T, db *DB) {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	if !db.isSQLite() {
		now = now.Add(456789 * time.Microsecond)
	}
	var ids []int64
	for _, age := range []time.Duration{apiKeyWeeklyPeriodLength, 9*24*time.Hour + time.Second, -time.Hour} {
		id := newWeeklyResetKey(t, db)
		ids = append(ids, id)
		setWeeklyKeyCreatedAt(t, db, id, now.Add(-age))
		insertWeeklyResetLog(t, db, id, now.Add(-3*24*time.Hour), 80, 800, 200)
		insertWeeklyResetLog(t, db, id, now, 20, 200, 200)
	}
	// Each key has its own anchor, including an ordinary reset and a legacy
	// NULL timestamp. Both backends must agree with the individual query.
	if _, err := db.conn.Exec(`UPDATE api_keys SET last_reset_at = $1 WHERE id = $2`, db.timeArg(now.Add(-apiKeyWeeklyPeriodLength)), ids[1]); err != nil {
		t.Fatal(err)
	}
	id := newWeeklyResetKey(t, db)
	ids = append(ids, id)
	if _, err := db.conn.Exec(`UPDATE api_keys SET created_at = NULL WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	insertWeeklyResetLog(t, db, id, now.Add(-24*time.Hour), 35, 350, 200)
	for _, asOf := range []time.Time{now.Add(-time.Microsecond), now, now.Add(time.Microsecond), now.Add(4 * apiKeyWeeklyPeriodLength)} {
		batch, err := db.getAllAPIKeysCostSince(ctx, asOf.Add(-apiKeyWeeklyPeriodLength), apiKeyWeeklyPeriodLength)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range ids {
			assertWeeklyCost(t, "batch and individual fixed periods", batch[id], weeklyWindowAt(t, db, id, asOf).UserBilled)
		}
	}
}

func testWeeklyPostgresTimeZoneParity(t *testing.T, db *DB) {
	if db.isSQLite() {
		t.Skip("PostgreSQL session timezone regression")
	}
	ctx := context.Background()
	tx, err := db.conn.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SET LOCAL TIME ZONE 'America/New_York'`); err != nil {
		t.Fatal(err)
	}
	startSQL, endSQL := db.apiKeyWeeklyPeriodSQL("k", "$1")
	for _, anchor := range []time.Time{time.Time{}, time.Date(2026, time.October, 30, 6, 0, 0, 123456000, time.UTC)} {
		// The NULL fallback and a normal period crossing DST must both use
		// elapsed 168-hour weeks, independently of the SQL session timezone.
		now := time.Date(2026, time.November, 26, 1, 0, 0, 0, time.UTC)
		var anchorArg interface{}
		if !anchor.IsZero() {
			anchorArg = anchor
		}
		var start, end time.Time
		err := tx.QueryRowContext(ctx, `SELECT `+startSQL+`, `+endSQL+`
			FROM (SELECT CAST($2 AS TIMESTAMPTZ) AS created_at,
				CAST(NULL AS TIMESTAMPTZ) AS last_reset_at) k`, now, anchorArg).Scan(&start, &end)
		if err != nil {
			t.Fatal(err)
		}
		wantStart, wantEnd := apiKeyWeeklyPeriodBounds(anchor, time.Time{}, now)
		if !start.Equal(wantStart) || !end.Equal(wantEnd) {
			t.Fatalf("session timezone changed the fixed period: [%v, %v), want [%v, %v)", start, end, wantStart, wantEnd)
		}
	}
}
