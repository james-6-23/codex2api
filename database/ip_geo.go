package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"
)

// IPGeoDatabase 是管理员下载安装的 IP 归属地 XDB 数据。单独建表，避免约 11 MB
// 的数据随 system_settings 一起读取；也让多副本共享同一份数据。
type IPGeoDatabase struct {
	Revision    string // 数据的 SHA-256
	SourceURL   string
	SizeBytes   int64
	CreatedAt   int64 // XDB 头部记录的生成时间（Unix 秒）
	InstalledAt time.Time
	Data        []byte
}

var (
	ipGeoInitMu sync.Mutex
	ipGeoReady  = make(map[*DB]bool)
)

func (db *DB) ensureIPGeoSchema(ctx context.Context) error {
	if db == nil || db.conn == nil {
		return fmt.Errorf("数据库不可用")
	}
	ipGeoInitMu.Lock()
	defer ipGeoInitMu.Unlock()
	if ipGeoReady[db] {
		return nil
	}
	blob, timestamp := "BYTEA", "TIMESTAMPTZ"
	if db.isSQLite() {
		blob, timestamp = "BLOB", "DATETIME"
	}
	if _, err := db.conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS ip_geo_database (
		singleton_id INTEGER PRIMARY KEY CHECK (singleton_id = 1),
		revision VARCHAR(64) NOT NULL,
		source_url TEXT NOT NULL DEFAULT '',
		size_bytes BIGINT NOT NULL DEFAULT 0,
		created_at BIGINT NOT NULL DEFAULT 0,
		installed_at `+timestamp+` NOT NULL,
		data `+blob+` NOT NULL
	)`); err != nil {
		return err
	}
	ipGeoReady[db] = true
	return nil
}

// GetIPGeoRevision 只读取已安装数据的版本号；空字符串表示未安装。
func (db *DB) GetIPGeoRevision(ctx context.Context) (string, error) {
	if err := db.ensureIPGeoSchema(ctx); err != nil {
		return "", err
	}
	var revision string
	err := db.conn.QueryRowContext(ctx, `SELECT revision FROM ip_geo_database WHERE singleton_id = 1`).Scan(&revision)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return revision, err
}

// GetIPGeoDatabase 返回已安装的数据；withData=false 时不加载数据本体。未安装返回 nil。
func (db *DB) GetIPGeoDatabase(ctx context.Context, withData bool) (*IPGeoDatabase, error) {
	if err := db.ensureIPGeoSchema(ctx); err != nil {
		return nil, err
	}
	columns := `revision, source_url, size_bytes, created_at, installed_at`
	if withData {
		columns += `, data`
	}
	var row IPGeoDatabase
	dest := []any{&row.Revision, &row.SourceURL, &row.SizeBytes, &row.CreatedAt, &row.InstalledAt}
	if withData {
		dest = append(dest, &row.Data)
	}
	err := db.conn.QueryRowContext(ctx, `SELECT `+columns+` FROM ip_geo_database WHERE singleton_id = 1`).Scan(dest...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// SaveIPGeoDatabase 安装或替换数据。
func (db *DB) SaveIPGeoDatabase(ctx context.Context, row IPGeoDatabase) error {
	if err := db.ensureIPGeoSchema(ctx); err != nil {
		return err
	}
	_, err := db.conn.ExecContext(ctx, `INSERT INTO ip_geo_database
		(singleton_id, revision, source_url, size_bytes, created_at, installed_at, data)
		VALUES (1, $1, $2, $3, $4, $5, $6)
		ON CONFLICT (singleton_id) DO UPDATE SET
			revision = excluded.revision, source_url = excluded.source_url,
			size_bytes = excluded.size_bytes, created_at = excluded.created_at,
			installed_at = excluded.installed_at, data = excluded.data`,
		row.Revision, row.SourceURL, int64(len(row.Data)), row.CreatedAt, row.InstalledAt.UTC(), row.Data)
	return err
}

// DeleteIPGeoDatabase 删除已安装的数据。
func (db *DB) DeleteIPGeoDatabase(ctx context.Context) error {
	if err := db.ensureIPGeoSchema(ctx); err != nil {
		return err
	}
	_, err := db.conn.ExecContext(ctx, `DELETE FROM ip_geo_database WHERE singleton_id = 1`)
	return err
}
