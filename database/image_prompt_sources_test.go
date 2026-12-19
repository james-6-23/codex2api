package database

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestImagePromptSourcesLifecycle(t *testing.T) {
	driver, dsn := "sqlite", filepath.Join(t.TempDir(), "codex2api.db")
	if pg := os.Getenv("CODEX2API_TEST_POSTGRES_DSN"); pg != "" {
		driver, dsn = "postgres", pg
	}
	db, err := New(driver, dsn)
	if err != nil {
		t.Fatalf("New(%s) 返回错误: %v", driver, err)
	}
	defer db.Close()
	ctx := context.Background()
	if driver == "postgres" {
		// The PG test database is shared between runs.
		_, _ = db.conn.ExecContext(ctx, `DELETE FROM image_prompt_source_items`)
		_, _ = db.conn.ExecContext(ctx, `DELETE FROM image_prompt_sources`)
	}

	id, err := db.InsertImagePromptSource(ctx, ImagePromptSourceInput{Owner: "Acme", Repo: "Prompts", Name: "acme", Enabled: true})
	if err != nil {
		t.Fatalf("InsertImagePromptSource: %v", err)
	}
	// owner/repo match case-insensitively; a different path is a new source.
	if _, err := db.InsertImagePromptSource(ctx, ImagePromptSourceInput{Owner: "acme", Repo: "prompts", Enabled: true}); !errors.Is(err, ErrImagePromptSourceExists) {
		t.Fatalf("duplicate insert err = %v, want ErrImagePromptSourceExists", err)
	}
	otherID, err := db.InsertImagePromptSource(ctx, ImagePromptSourceInput{Owner: "acme", Repo: "prompts", Path: "zh", Enabled: true})
	if err != nil {
		t.Fatalf("insert with path: %v", err)
	}

	items := make([]ImagePromptSourceItemInput, 0, 450)
	for i := 0; i < 450; i++ {
		items = append(items, ImagePromptSourceItemInput{
			Title:     fmt.Sprintf("Case %d", i),
			Prompt:    fmt.Sprintf("a tiny rocket sticker number %d, 100%% flat_style", i),
			Tags:      []string{"sticker"},
			FilePath:  "README.md",
			Line:      i + 1,
			SourceURL: "https://github.com/acme/prompts/blob/sha/README.md",
		})
	}
	state := ImagePromptSourceSyncState{Status: ImagePromptSourceStatusOK, CommitSHA: "abc", ParserVersion: 1, FilesScanned: 3, FilesMatched: 1, Warnings: []string{"w"}}
	if err := db.ReplaceImagePromptSourceItems(ctx, id, items, state); err != nil {
		t.Fatalf("ReplaceImagePromptSourceItems: %v", err)
	}
	src, err := db.GetImagePromptSource(ctx, id)
	if err != nil {
		t.Fatalf("GetImagePromptSource: %v", err)
	}
	if src.ItemCount != 450 || src.LastCommitSHA != "abc" || src.LastStatus != "ok" || src.LastSyncedAt == nil || len(src.LastWarnings) != 1 || src.FilesScanned != 3 {
		t.Fatalf("source after sync = %#v", src)
	}

	page, total, err := db.ListImagePromptSourceItems(ctx, ImagePromptSourceItemQuery{Page: 2, PageSize: 100})
	if err != nil {
		t.Fatalf("ListImagePromptSourceItems: %v", err)
	}
	if total != 450 || len(page) != 100 || page[0].Title != "Case 100" || page[0].Tags[0] != "sticker" {
		t.Fatalf("page 2 = total %d len %d first %#v", total, len(page), page[0])
	}
	// LIKE wildcards in the search term are literal.
	_, total, err = db.ListImagePromptSourceItems(ctx, ImagePromptSourceItemQuery{Search: "number 42,"})
	if err != nil || total != 1 {
		t.Fatalf("search total = %d err %v", total, err)
	}
	_, total, _ = db.ListImagePromptSourceItems(ctx, ImagePromptSourceItemQuery{Search: "100%"})
	if total != 450 {
		t.Fatalf("literal %% search total = %d", total)
	}
	_, total, _ = db.ListImagePromptSourceItems(ctx, ImagePromptSourceItemQuery{Search: "flat%style"})
	if total != 0 {
		t.Fatalf("%% must not act as a wildcard, total = %d", total)
	}
	_, total, _ = db.ListImagePromptSourceItems(ctx, ImagePromptSourceItemQuery{SourceID: otherID})
	if total != 0 {
		t.Fatalf("other source total = %d", total)
	}

	// A failed sync keeps items and the last good commit.
	if err := db.RecordImagePromptSourceSync(ctx, id, ImagePromptSourceSyncState{Status: ImagePromptSourceStatusError, Error: "boom"}); err != nil {
		t.Fatalf("RecordImagePromptSourceSync: %v", err)
	}
	src, _ = db.GetImagePromptSource(ctx, id)
	if src.LastStatus != "error" || src.LastError != "boom" || src.LastCommitSHA != "abc" || src.ItemCount != 450 {
		t.Fatalf("source after failed sync = %#v", src)
	}

	// Disabling hides items; changing the ref clears the commit.
	if err := db.UpdateImagePromptSource(ctx, id, ImagePromptSourceInput{Ref: "dev", Name: "acme", Enabled: false}); err != nil {
		t.Fatalf("UpdateImagePromptSource: %v", err)
	}
	src, _ = db.GetImagePromptSource(ctx, id)
	if src.Enabled || src.Ref != "dev" || src.LastCommitSHA != "" {
		t.Fatalf("source after update = %#v", src)
	}
	_, total, _ = db.ListImagePromptSourceItems(ctx, ImagePromptSourceItemQuery{})
	if total != 0 {
		t.Fatalf("disabled source items visible, total = %d", total)
	}
	if err := db.UpdateImagePromptSource(ctx, otherID, ImagePromptSourceInput{Ref: "dev", Path: "", Enabled: true}); !errors.Is(err, ErrImagePromptSourceExists) {
		t.Fatalf("update into duplicate err = %v", err)
	}

	item, err := db.GetImagePromptSourceItem(ctx, page[0].ID)
	if err != nil || item.Title != "Case 100" {
		t.Fatalf("GetImagePromptSourceItem = %#v err %v", item, err)
	}

	if err := db.DeleteImagePromptSource(ctx, id); err != nil {
		t.Fatalf("DeleteImagePromptSource: %v", err)
	}
	if _, err := db.GetImagePromptSourceItem(ctx, page[0].ID); err == nil {
		t.Fatalf("items should be deleted with their source")
	}
	n, _ := db.CountImagePromptSources(ctx)
	if n != 1 {
		t.Fatalf("source count = %d", n)
	}
}
