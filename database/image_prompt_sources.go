package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
)

// ImagePromptSource is a public GitHub repository the image studio pulls
// prompts from. Items pulled from it live in image_prompt_source_items and
// are replaced wholesale on every successful sync; they are read-only copies,
// separate from the admin's own image_prompt_templates.
type ImagePromptSource struct {
	ID            int64      `json:"id"`
	Owner         string     `json:"owner"`
	Repo          string     `json:"repo"`
	Ref           string     `json:"ref"`
	Path          string     `json:"path"`
	Name          string     `json:"name"`
	Enabled       bool       `json:"enabled"`
	LastCommitSHA string     `json:"last_commit_sha"`
	ParserVersion int        `json:"parser_version"`
	LastStatus    string     `json:"last_status"`
	LastError     string     `json:"last_error"`
	LastWarnings  []string   `json:"last_warnings"`
	LastSyncedAt  *time.Time `json:"last_synced_at,omitempty"`
	ItemCount     int        `json:"item_count"`
	FilesScanned  int        `json:"files_scanned"`
	FilesMatched  int        `json:"files_matched"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

// ImagePromptSourceInput holds the admin-editable fields.
type ImagePromptSourceInput struct {
	Owner   string
	Repo    string
	Ref     string
	Path    string
	Name    string
	Enabled bool
}

// ImagePromptSourceItem is one prompt pulled from a source.
type ImagePromptSourceItem struct {
	ID        int64     `json:"id"`
	SourceID  int64     `json:"source_id"`
	Title     string    `json:"title"`
	Prompt    string    `json:"prompt"`
	Tags      []string  `json:"tags"`
	Model     string    `json:"model"`
	FilePath  string    `json:"file_path"`
	Line      int       `json:"line"`
	SourceURL string    `json:"source_url"`
	OriginURL string    `json:"origin_url"`
	ImageURL  string    `json:"image_url"`
	CreatedAt time.Time `json:"created_at"`
}

// ImagePromptSourceItemInput is one item written by a sync.
type ImagePromptSourceItemInput struct {
	Title     string
	Prompt    string
	Tags      []string
	Model     string
	FilePath  string
	Line      int
	SourceURL string
	OriginURL string
	ImageURL  string
}

// ImagePromptSourceSyncState is recorded after every sync attempt.
type ImagePromptSourceSyncState struct {
	Status        string
	Error         string
	Warnings      []string
	CommitSHA     string
	ParserVersion int
	FilesScanned  int
	FilesMatched  int
	// ScopeRef / ScopePath are the ref and path the sync actually read. The
	// outcome is only written while the source still has that scope: an
	// edit or delete during the sync makes the result stale.
	ScopeRef  string
	ScopePath string
}

// ImagePromptSourcePatch updates only the non-nil fields, so one admin's
// rename cannot write back a stale enabled flag another admin just changed.
type ImagePromptSourcePatch struct {
	Ref     *string
	Path    *string
	Name    *string
	Enabled *bool
}

const (
	ImagePromptSourceStatusOK        = "ok"
	ImagePromptSourceStatusUnchanged = "unchanged"
	ImagePromptSourceStatusError     = "error"
)

// ErrImagePromptSourceExists is returned when the same repo/ref/path is
// already configured.
var ErrImagePromptSourceExists = errors.New("image prompt source already exists")

// ErrImagePromptSourceChanged is returned when a sync result is discarded
// because the source was edited or deleted while the sync ran.
var ErrImagePromptSourceChanged = errors.New("image prompt source changed during sync")

const imagePromptSourceColumns = `id, owner, repo, ref, path, name, enabled, last_commit_sha, parser_version,
	last_status, last_error, last_warnings, last_synced_at, item_count, files_scanned, files_matched, created_at, updated_at`

func (db *DB) InsertImagePromptSource(ctx context.Context, input ImagePromptSourceInput) (int64, error) {
	id, err := db.insertRowID(ctx,
		`INSERT INTO image_prompt_sources (owner, repo, ref, path, name, enabled) VALUES ($1,$2,$3,$4,$5,$6) RETURNING id`,
		`INSERT INTO image_prompt_sources (owner, repo, ref, path, name, enabled) VALUES ($1,$2,$3,$4,$5,$6)`,
		input.Owner, input.Repo, input.Ref, input.Path, input.Name, input.Enabled,
	)
	if err != nil && isUniqueViolation(err) {
		return 0, ErrImagePromptSourceExists
	}
	return id, err
}

// UpdateImagePromptSource applies a partial update. Changing the ref or
// path clears the recorded commit so the next sync re-reads the repo.
func (db *DB) UpdateImagePromptSource(ctx context.Context, id int64, patch ImagePromptSourcePatch) error {
	_, err := db.conn.ExecContext(ctx, `
		UPDATE image_prompt_sources
		SET last_commit_sha = CASE WHEN ref = COALESCE($1, ref) AND path = COALESCE($2, path) THEN last_commit_sha ELSE '' END,
			ref = COALESCE($1, ref), path = COALESCE($2, path), name = COALESCE($3, name),
			enabled = COALESCE($4, enabled), updated_at = CURRENT_TIMESTAMP
		WHERE id=$5
	`, patch.Ref, patch.Path, patch.Name, patch.Enabled, id)
	if err != nil && isUniqueViolation(err) {
		return ErrImagePromptSourceExists
	}
	return err
}

func (db *DB) DeleteImagePromptSource(ctx context.Context, id int64) error {
	return db.withSQLiteWriteLock(ctx, func() error {
		tx, err := db.conn.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// Source row first: on PostgreSQL this takes the row lock that a
		// concurrent sync's scope-checked UPDATE waits on, so the sync then
		// matches zero rows and rolls back instead of leaving orphan items.
		if _, err := tx.ExecContext(ctx, `DELETE FROM image_prompt_sources WHERE id=$1`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM image_prompt_source_items WHERE source_id=$1`, id); err != nil {
			return err
		}
		return tx.Commit()
	})
}

func (db *DB) GetImagePromptSource(ctx context.Context, id int64) (*ImagePromptSource, error) {
	row := db.conn.QueryRowContext(ctx, `SELECT `+imagePromptSourceColumns+` FROM image_prompt_sources WHERE id=$1`, id)
	return scanImagePromptSource(row)
}

func (db *DB) ListImagePromptSources(ctx context.Context) ([]ImagePromptSource, error) {
	rows, err := db.conn.QueryContext(ctx, `SELECT `+imagePromptSourceColumns+` FROM image_prompt_sources ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]ImagePromptSource, 0)
	for rows.Next() {
		src, err := scanImagePromptSource(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, *src)
	}
	return result, rows.Err()
}

func (db *DB) CountImagePromptSources(ctx context.Context) (int, error) {
	var n int
	err := db.conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM image_prompt_sources`).Scan(&n)
	return n, err
}

func scanImagePromptSource(scanner interface {
	Scan(dest ...interface{}) error
}) (*ImagePromptSource, error) {
	var src ImagePromptSource
	var warningsRaw string
	var syncedRaw, createdRaw, updatedRaw interface{}
	if err := scanner.Scan(
		&src.ID, &src.Owner, &src.Repo, &src.Ref, &src.Path, &src.Name, &src.Enabled, &src.LastCommitSHA, &src.ParserVersion,
		&src.LastStatus, &src.LastError, &warningsRaw, &syncedRaw, &src.ItemCount, &src.FilesScanned, &src.FilesMatched,
		&createdRaw, &updatedRaw,
	); err != nil {
		return nil, err
	}
	synced, err := parseDBNullTimeValue(syncedRaw)
	if err != nil {
		return nil, err
	}
	if synced.Valid {
		t := synced.Time
		src.LastSyncedAt = &t
	}
	if src.CreatedAt, err = parseDBTimeValue(createdRaw); err != nil {
		return nil, err
	}
	if src.UpdatedAt, err = parseDBTimeValue(updatedRaw); err != nil {
		return nil, err
	}
	src.LastWarnings = []string{}
	_ = json.Unmarshal([]byte(warningsRaw), &src.LastWarnings)
	if src.LastWarnings == nil {
		src.LastWarnings = []string{}
	}
	return &src, nil
}

func encodeStringList(values []string) string {
	if len(values) == 0 {
		return "[]"
	}
	data, err := json.Marshal(values)
	if err != nil {
		return "[]"
	}
	return string(data)
}

// RecordImagePromptSourceSync stores the outcome of a sync attempt without
// touching the items (failed or unchanged syncs keep the previous items).
func (db *DB) RecordImagePromptSourceSync(ctx context.Context, id int64, state ImagePromptSourceSyncState) error {
	var res sql.Result
	var err error
	if state.Status == ImagePromptSourceStatusError {
		res, err = db.conn.ExecContext(ctx, `
			UPDATE image_prompt_sources
			SET last_status=$1, last_error=$2, last_warnings='[]', last_synced_at=CURRENT_TIMESTAMP
			WHERE id=$3 AND ref=$4 AND path=$5
		`, state.Status, state.Error, id, state.ScopeRef, state.ScopePath)
	} else {
		res, err = db.conn.ExecContext(ctx, `
			UPDATE image_prompt_sources
			SET last_status=$1, last_error='', last_commit_sha=$2, parser_version=$3, last_synced_at=CURRENT_TIMESTAMP
			WHERE id=$4 AND ref=$5 AND path=$6
		`, state.Status, state.CommitSHA, state.ParserVersion, id, state.ScopeRef, state.ScopePath)
	}
	if err != nil {
		return err
	}
	return requireOneRow(res)
}

func requireOneRow(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrImagePromptSourceChanged
	}
	return nil
}

// ReplaceImagePromptSourceItems swaps a source's items for a fresh set and
// records the sync, atomically: readers see either the old or the new set.
func (db *DB) ReplaceImagePromptSourceItems(ctx context.Context, id int64, items []ImagePromptSourceItemInput, state ImagePromptSourceSyncState) error {
	return db.withSQLiteWriteLock(ctx, func() error {
		tx, err := db.conn.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// Scope-checked source update first: if the source was edited or
		// deleted while the sync ran, nothing is published.
		res, err := tx.ExecContext(ctx, `
			UPDATE image_prompt_sources
			SET last_status=$1, last_error='', last_warnings=$2, last_commit_sha=$3, parser_version=$4,
				last_synced_at=CURRENT_TIMESTAMP, item_count=$5, files_scanned=$6, files_matched=$7
			WHERE id=$8 AND ref=$9 AND path=$10
		`, state.Status, encodeStringList(state.Warnings), state.CommitSHA, state.ParserVersion, len(items),
			state.FilesScanned, state.FilesMatched, id, state.ScopeRef, state.ScopePath)
		if err != nil {
			return err
		}
		if err := requireOneRow(res); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM image_prompt_source_items WHERE source_id=$1`, id); err != nil {
			return err
		}
		const cols = 10
		const batch = 200
		for start := 0; start < len(items); start += batch {
			end := min(start+batch, len(items))
			var b strings.Builder
			b.WriteString(`INSERT INTO image_prompt_source_items (source_id, title, prompt, tags, model, file_path, line, source_url, origin_url, image_url) VALUES `)
			args := make([]interface{}, 0, (end-start)*cols)
			for i, item := range items[start:end] {
				if i > 0 {
					b.WriteByte(',')
				}
				b.WriteByte('(')
				for c := 0; c < cols; c++ {
					if c > 0 {
						b.WriteByte(',')
					}
					b.WriteByte('$')
					b.WriteString(strconv.Itoa(i*cols + c + 1))
				}
				b.WriteByte(')')
				args = append(args, id, item.Title, item.Prompt, encodeStringList(item.Tags), item.Model,
					item.FilePath, item.Line, item.SourceURL, item.OriginURL, item.ImageURL)
			}
			if _, err := tx.ExecContext(ctx, b.String(), args...); err != nil {
				return err
			}
		}
		return tx.Commit()
	})
}

// ImagePromptSourceItemQuery filters the item list.
type ImagePromptSourceItemQuery struct {
	SourceID int64
	Search   string
	Page     int
	PageSize int
}

// ListImagePromptSourceItems pages through items of enabled sources.
func (db *DB) ListImagePromptSourceItems(ctx context.Context, q ImagePromptSourceItemQuery) ([]ImagePromptSourceItem, int, error) {
	where := []string{"s.enabled = $1"}
	args := []interface{}{true}
	if q.SourceID > 0 {
		args = append(args, q.SourceID)
		where = append(where, "i.source_id = $"+strconv.Itoa(len(args)))
	}
	if search := strings.TrimSpace(q.Search); search != "" {
		args = append(args, "%"+escapeLikePattern(strings.ToLower(search))+"%")
		n := strconv.Itoa(len(args))
		where = append(where, `(LOWER(i.title) LIKE $`+n+` ESCAPE '\' OR LOWER(i.prompt) LIKE $`+n+` ESCAPE '\' OR LOWER(i.tags) LIKE $`+n+` ESCAPE '\')`)
	}
	from := ` FROM image_prompt_source_items i JOIN image_prompt_sources s ON s.id = i.source_id WHERE ` + strings.Join(where, " AND ")

	var total int
	if err := db.conn.QueryRowContext(ctx, `SELECT COUNT(*)`+from, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	pageSize := q.PageSize
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 60
	}
	page := max(q.Page, 1)
	args = append(args, pageSize, (page-1)*pageSize)
	rows, err := db.conn.QueryContext(ctx, `
		SELECT i.id, i.source_id, i.title, i.prompt, i.tags, i.model, i.file_path, i.line, i.source_url, i.origin_url, i.image_url, i.created_at`+
		from+` ORDER BY i.source_id ASC, i.id ASC LIMIT $`+strconv.Itoa(len(args)-1)+` OFFSET $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := make([]ImagePromptSourceItem, 0)
	for rows.Next() {
		var item ImagePromptSourceItem
		var tagsRaw string
		var createdRaw interface{}
		if err := rows.Scan(&item.ID, &item.SourceID, &item.Title, &item.Prompt, &tagsRaw, &item.Model, &item.FilePath,
			&item.Line, &item.SourceURL, &item.OriginURL, &item.ImageURL, &createdRaw); err != nil {
			return nil, 0, err
		}
		item.Tags = []string{}
		_ = json.Unmarshal([]byte(tagsRaw), &item.Tags)
		if item.Tags == nil {
			item.Tags = []string{}
		}
		if item.CreatedAt, err = parseDBTimeValue(createdRaw); err != nil {
			return nil, 0, err
		}
		items = append(items, item)
	}
	return items, total, rows.Err()
}

func (db *DB) GetImagePromptSourceItem(ctx context.Context, id int64) (*ImagePromptSourceItem, error) {
	var item ImagePromptSourceItem
	var tagsRaw string
	var createdRaw interface{}
	err := db.conn.QueryRowContext(ctx, `
		SELECT id, source_id, title, prompt, tags, model, file_path, line, source_url, origin_url, image_url, created_at
		FROM image_prompt_source_items WHERE id=$1
	`, id).Scan(&item.ID, &item.SourceID, &item.Title, &item.Prompt, &tagsRaw, &item.Model, &item.FilePath,
		&item.Line, &item.SourceURL, &item.OriginURL, &item.ImageURL, &createdRaw)
	if err != nil {
		return nil, err
	}
	item.Tags = []string{}
	_ = json.Unmarshal([]byte(tagsRaw), &item.Tags)
	if item.CreatedAt, err = parseDBTimeValue(createdRaw); err != nil {
		return nil, err
	}
	return &item, nil
}

func escapeLikePattern(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}
