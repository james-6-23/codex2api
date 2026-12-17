package database

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

type UsageCleanupPreview struct {
	Count       int64  `json:"count"`
	Fingerprint string `json:"fingerprint"`
}

var ErrUsageCleanupChanged = errors.New("usage cleanup selection changed")

type cleanupQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// Bind confirmation to the exact selected rows, including timestamps because
// the legacy full-clear action can reset the log ID sequence.
func usageCleanupSelection(ctx context.Context, q cleanupQueryer, f UsageLogFilter, query string, args ...any) (UsageCleanupPreview, error) {
	var result UsageCleanupPreview
	digest := sha256.New()
	if err := json.NewEncoder(digest).Encode(f); err != nil {
		return result, err
	}
	rows, err := q.QueryContext(ctx, query+" ORDER BY id", args...)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var stamp string
		if err := rows.Scan(&id, &stamp); err != nil {
			return result, err
		}
		fmt.Fprintf(digest, "%d/%s\n", id, stamp)
		result.Count++
	}
	result.Fingerprint = fmt.Sprintf("%x", digest.Sum(nil))
	return result, rows.Err()
}

func (db *DB) cleanupQuery(f UsageLogFilter) (string, []any, error) {
	if f.Start.IsZero() || f.End.IsZero() || !f.End.After(f.Start) {
		return "", nil, errors.New("invalid usage cleanup range")
	}
	where, args := db.buildUsageLogWhere(f)
	return "SELECT u.id,CAST(u.created_at AS TEXT) AS stamp FROM usage_logs u WHERE " + where, args, nil
}

func (db *DB) PreviewUsageCleanup(ctx context.Context, f UsageLogFilter) (UsageCleanupPreview, error) {
	query, args, err := db.cleanupQuery(f)
	if err != nil {
		return UsageCleanupPreview{}, err
	}
	return usageCleanupSelection(ctx, db.conn, f, query, args...)
}

func (db *DB) CleanupUsageLogs(ctx context.Context, f UsageLogFilter, expected string) (int64, error) {
	query, args, err := db.cleanupQuery(f)
	if err != nil {
		return 0, err
	}
	var count int64
	var rebuild bool
	err = db.withWriteTx(ctx, func(tx *sql.Tx) error {
		if !db.isSQLite() {
			if _, err := tx.ExecContext(ctx, "LOCK TABLE usage_logs IN SHARE ROW EXCLUSIVE MODE"); err != nil {
				return err
			}
		}
		if err := db.lockUsageHourlyForRebuildTx(ctx, tx); err != nil {
			return err
		}
		// Materialize once: account names in a text filter can change concurrently.
		if _, err := tx.ExecContext(ctx, "CREATE TEMP TABLE selected_usage_cleanup AS "+query, args...); err != nil {
			return err
		}
		actual, err := usageCleanupSelection(ctx, tx, f, "SELECT id,stamp FROM selected_usage_cleanup")
		if err != nil {
			return err
		}
		if actual.Fingerprint != expected || actual.Count == 0 {
			return ErrUsageCleanupChanged
		}
		const selected = "SELECT id FROM selected_usage_cleanup"
		// Preserve lifetime totals while rebuilding per-channel and time series
		// statistics from the remaining rows. Internal and canceled rows never count.
		if _, err = tx.ExecContext(ctx, `UPDATE usage_stats_baseline SET
   (total_requests,total_tokens,prompt_tokens,completion_tokens,cached_tokens,cache_hit_requests,
    first_token_ms_sum,first_token_samples,account_billed,user_billed) =
   (SELECT usage_stats_baseline.total_requests+COUNT(*),
    usage_stats_baseline.total_tokens+COALESCE(SUM(u.total_tokens),0),
    usage_stats_baseline.prompt_tokens+COALESCE(SUM(u.prompt_tokens),0),
    usage_stats_baseline.completion_tokens+COALESCE(SUM(u.completion_tokens),0),
    usage_stats_baseline.cached_tokens+COALESCE(SUM(u.cached_tokens),0),
    usage_stats_baseline.cache_hit_requests+COUNT(CASE WHEN u.cached_tokens>0 THEN 1 END),
    usage_stats_baseline.first_token_ms_sum+COALESCE(SUM(CASE WHEN u.first_token_ms>0 THEN u.first_token_ms END),0),
    usage_stats_baseline.first_token_samples+COUNT(CASE WHEN u.first_token_ms>0 THEN 1 END),
    usage_stats_baseline.account_billed+COALESCE(SUM(u.account_billed),0),
    usage_stats_baseline.user_billed+COALESCE(SUM(u.user_billed),0)
    FROM usage_logs u WHERE u.id IN (`+selected+`) AND u.status_code<>499 AND TRIM(COALESCE(u.internal_reason,''))='') WHERE id=1`); err != nil {
			return err
		}
		cutoff := db.timeArg(time.Now().Add(-30 * 24 * time.Hour))
		if _, err = tx.ExecContext(ctx, `DELETE FROM usage_cleanup_quota WHERE created_at<$1`, cutoff); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO usage_cleanup_quota(id,api_key_id,account_id,created_at,total_tokens,user_billed,status_code)
   SELECT id,api_key_id,account_id,created_at,total_tokens,user_billed,status_code FROM usage_logs
   WHERE id IN (`+selected+`) AND api_key_id>0 AND status_code<>499 AND created_at>=$1`, cutoff); err != nil {
			return err
		}
		deleted, err := tx.ExecContext(ctx, "DELETE FROM usage_logs WHERE id IN ("+selected+")")
		if err != nil {
			return err
		}
		count, err = deleted.RowsAffected()
		if err != nil {
			return err
		}
		if count != actual.Count {
			return ErrUsageCleanupChanged
		}
		if _, err = tx.ExecContext(ctx, "DROP TABLE selected_usage_cleanup"); err != nil {
			return err
		}
		if err = rebuildUsageStatsRollupTx(ctx, tx); err != nil {
			return err
		}
		rebuild, err = db.resetUsageHourlyRollupTx(ctx, tx)
		return err
	})
	if err != nil {
		return 0, err
	}
	if rebuild {
		db.requestUsageHourlyRepair()
	}
	return count, nil
}
