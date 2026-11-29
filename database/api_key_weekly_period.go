package database

import (
	"context"
	"time"
)

const apiKeyWeeklyPeriodLength = 7 * 24 * time.Hour

// apiKeyWeeklyPeriodBounds returns the active fixed, half-open seven-day
// period. Ordinary resets deliberately restart the schedule; gifted resets
// only snapshot usage and never change either of these anchor timestamps.
// Empty periods still elapse, so returning after several idle weeks does not
// start a new seven-day waiting period at the first request.
func apiKeyWeeklyPeriodBounds(createdAt, lastResetAt, now time.Time) (start, end time.Time) {
	start = createdAt
	if !lastResetAt.IsZero() {
		start = lastResetAt
	}
	if start.IsZero() {
		// Legacy NULL timestamps use a stable fallback, not a moving "now".
		start = time.Unix(0, 0).UTC()
	}
	if now.After(start) {
		start = start.Add((now.Sub(start) / apiKeyWeeklyPeriodLength) * apiKeyWeeklyPeriodLength)
	}
	return start, start.Add(apiKeyWeeklyPeriodLength)
}

func (db *DB) getAPIKeyWeeklyPeriod(ctx context.Context, apiKeyID int64, now time.Time) (time.Time, time.Time, error) {
	var createdRaw, resetRaw interface{}
	err := db.conn.QueryRowContext(ctx, `SELECT created_at, last_reset_at FROM api_keys WHERE id = $1`, apiKeyID).Scan(&createdRaw, &resetRaw)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	createdAt, err := parseDBTimeValue(createdRaw)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	lastResetAt, err := parseDBTimeValue(resetRaw)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	start, end := apiKeyWeeklyPeriodBounds(createdAt, lastResetAt, now)
	return start, end, nil
}

// apiKeyWeeklyPeriodSQL is the batch-query equivalent of the Go calculation.
// It keeps a single indexed usage scan for the admin key list, without writes
// on quota reads, a scheduler, or one query per key. nowParam is a SQL bind
// placeholder and keyAlias is an internal alias, never user-supplied SQL.
func (db *DB) apiKeyWeeklyPeriodSQL(keyAlias, nowParam string) (start, end string) {
	anchor := "COALESCE(" + keyAlias + ".last_reset_at, " + keyAlias + ".created_at, '1970-01-01T00:00:00Z')"
	if db.isSQLite() {
		// Key creation/reset timestamps have second precision on SQLite.
		start = "datetime(" + anchor + ", '+' || (MAX(0, (unixepoch(" + nowParam + ") - unixepoch(" + anchor + ")) / 604800) * 604800) || ' seconds')"
		return start, "datetime(" + start + ", '+604800 seconds')"
	}
	start = "(" + anchor + " + GREATEST(0, FLOOR(EXTRACT(EPOCH FROM (CAST(" + nowParam + " AS TIMESTAMPTZ) - " + anchor + ")) / 604800)) * INTERVAL '168 hours')"
	return start, "(" + start + " + INTERVAL '168 hours')"
}
