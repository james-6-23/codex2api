package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// ResponseBinding holds routing and billing metadata only. All response content
// (including encrypted reasoning and tool outputs) stays at the relay.
type ResponseBinding struct {
	ID                                        string
	APIKeyID, AccountID, CredentialGeneration int64
	Status                                    string
	CreatedAt, ExpiresAt                      int64
	Background, Stream, Settled               bool
	ResponseMetadata
}

type ResponseMetadata struct {
	Domain, Model, RouteModel, EffectiveModel string
	Effort, RequestedTier, RelayTier          string
	APIKeyName, APIKeyMasked, RequestID       string
}

func (db *DB) ensureResponseBindings(ctx context.Context) error {
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS response_bindings (
 response_id TEXT PRIMARY KEY, api_key_id BIGINT NOT NULL, account_id BIGINT NOT NULL,
 credential_generation BIGINT NOT NULL, status TEXT NOT NULL, created_at BIGINT NOT NULL,
 expires_at BIGINT NOT NULL, background BOOLEAN NOT NULL, stream BOOLEAN NOT NULL,
 settled BOOLEAN NOT NULL, next_poll BIGINT NOT NULL, metadata TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS response_bindings_active ON response_bindings (api_key_id,expires_at) WHERE background AND NOT settled`,
		`CREATE INDEX IF NOT EXISTS response_bindings_poll ON response_bindings (next_poll) WHERE background AND NOT settled`,
		`CREATE INDEX IF NOT EXISTS response_bindings_expiry ON response_bindings (expires_at)`,
	} {
		if _, err := db.conn.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

var (
	ErrResponseConcurrency     = errors.New("background response concurrency exhausted")
	ErrResponseBindingConflict = errors.New("response already bound or reservation expired")
)

// ReserveBackgroundResponse counts submissions as well as accepted jobs. The
// provisional ID cannot be used through the public API. A crash before acceptance
// releases the slot on expiry without replaying an ambiguous POST.
func (db *DB) ReserveBackgroundResponse(ctx context.Context, b ResponseBinding, limit int) error {
	return db.withWriteTx(ctx, func(tx *sql.Tx) error {
		if limit > 0 {
			if !db.isSQLite() {
				var key int64
				if err := tx.QueryRowContext(ctx, `SELECT id FROM api_keys WHERE id=$1 FOR UPDATE`, b.APIKeyID).Scan(&key); err != nil {
					return err
				}
			}
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM response_bindings WHERE api_key_id=$1 AND background AND NOT settled AND expires_at>$2`, b.APIKeyID, time.Now().Unix()).Scan(&n); err != nil {
				return err
			}
			if n >= limit {
				return ErrResponseConcurrency
			}
		}
		b.Status = "submitting"
		b.ExpiresAt = time.Now().Add(10 * time.Minute).Unix()
		return insertResponseBinding(ctx, tx, b)
	})
}

func insertResponseBinding(ctx context.Context, tx *sql.Tx, b ResponseBinding) error {
	meta, err := json.Marshal(b.ResponseMetadata)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO response_bindings(response_id,api_key_id,account_id,credential_generation,status,created_at,expires_at,background,stream,settled,next_poll,metadata)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, b.ID, b.APIKeyID, b.AccountID, b.CredentialGeneration, b.Status, b.CreatedAt, b.ExpiresAt, b.Background, b.Stream, b.Settled, b.ExpiresAt, string(meta))
	return err
}

func (db *DB) ReleaseResponseReservation(ctx context.Context, id string) error {
	_, err := db.conn.ExecContext(ctx, `DELETE FROM response_bindings WHERE response_id=$1 AND status='submitting'`, id)
	return err
}

// BindResponse promotes an accepted submission or records an ordinary
// persistent relay turn. A reused ID must never overwrite a different owner.
func (db *DB) BindResponse(ctx context.Context, b ResponseBinding, reservation string) error {
	return db.withWriteTx(ctx, func(tx *sql.Tx) error {
		if !b.Background {
			b.Settled = true
			return insertResponseBinding(ctx, tx, b)
		}
		res, err := tx.ExecContext(ctx, `UPDATE response_bindings SET response_id=$1,status=$2,expires_at=$3,next_poll=$4
 WHERE response_id=$5 AND api_key_id=$6 AND account_id=$7 AND credential_generation=$8 AND expires_at>$9 AND status='submitting'`, b.ID, b.Status, b.ExpiresAt, time.Now().Unix()+15, reservation, b.APIKeyID, b.AccountID, b.CredentialGeneration, time.Now().Unix())
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return ErrResponseBindingConflict
		}
		return nil
	})
}

func (db *DB) ResponseBinding(ctx context.Context, id string) (*ResponseBinding, error) {
	var b ResponseBinding
	var meta string
	err := db.conn.QueryRowContext(ctx, `SELECT response_id,api_key_id,account_id,credential_generation,status,created_at,expires_at,background,stream,settled,metadata FROM response_bindings WHERE response_id=$1`, id).Scan(
		&b.ID, &b.APIKeyID, &b.AccountID, &b.CredentialGeneration, &b.Status, &b.CreatedAt, &b.ExpiresAt, &b.Background, &b.Stream, &b.Settled, &meta)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(meta), &b.ResponseMetadata); err != nil {
		return nil, err
	}
	return &b, nil
}

// SettleBackgroundResponse commits the terminal transition, usage, scope
// counters, rollups and quota debit together. A failed transaction can be
// retried by the worker or by a subsequent GET without double billing.
func (db *DB) SettleBackgroundResponse(ctx context.Context, b ResponseBinding, usage *UsageLogInput) (bool, error) {
	entry, record := db.makeUsageLogEntry(usage)
	won := false
	err := db.withWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE response_bindings SET settled=TRUE,status=$1 WHERE response_id=$2 AND api_key_id=$3 AND account_id=$4 AND credential_generation=$5 AND background AND NOT settled`, b.Status, b.ID, b.APIKeyID, b.AccountID, b.CredentialGeneration)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n == 0 {
			return err
		}
		won = true
		if record {
			return db.insertUsageBatchTx(ctx, tx, []usageLogEntry{entry})
		}
		return nil
	})
	return won && err == nil, err
}

// LeaseDueResponses avoids duplicate upstream polls across gateway instances.
func (db *DB) LeaseDueResponses(ctx context.Context, now int64, limit int) ([]string, error) {
	rows, err := db.conn.QueryContext(ctx, `SELECT response_id FROM response_bindings WHERE background AND NOT settled AND next_poll<=$1 AND expires_at>$1 ORDER BY next_poll LIMIT $2`, now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	leased := ids[:0]
	for _, id := range ids {
		res, err := db.conn.ExecContext(ctx, `UPDATE response_bindings SET next_poll=$1 WHERE response_id=$2 AND next_poll<=$3 AND NOT settled`, now+60, id, now)
		if err != nil {
			return leased, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return leased, err
		}
		if n == 1 {
			leased = append(leased, id)
		}
	}
	return leased, nil
}

func (db *DB) DeleteExpiredResponseBindings(ctx context.Context, now int64) error {
	_, err := db.conn.ExecContext(ctx, `DELETE FROM response_bindings WHERE expires_at<=$1`, now)
	return err
}
