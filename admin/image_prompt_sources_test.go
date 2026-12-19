package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/codex2api/auth"
	"github.com/codex2api/cache"
	"github.com/codex2api/internal/promptsource"
	"github.com/gin-gonic/gin"
)

const fakePromptSHA1 = "1111111111111111111111111111111111111111"
const fakePromptSHA2 = "2222222222222222222222222222222222222222"

func TestImagePromptSourcesEndToEnd(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var sha atomic.Value
	sha.Store(fakePromptSHA1)
	var rateLimited atomic.Bool
	var treeCalls atomic.Int32
	var brokenFile atomic.Bool
	var duringTree atomic.Value // func(), run once while the tree is listed
	readme := map[string]string{
		fakePromptSHA1: "# Prompts\n\n## Rocket sticker\n\n**Prompt:**\n```\nA tiny rocket sticker with a glossy finish, flat vector style\n```\n\n## Cozy cabin\n\n- **Prompt Text:** `A cozy cabin in a snowy forest at dusk, warm window light`\n",
		fakePromptSHA2: "# Prompts\n\n## Neon city\n\n**提示词：**\n```\n霓虹灯下的未来城市街道，雨夜反光，电影感构图\n```\n",
	}
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		current := sha.Load().(string)
		if rateLimited.Load() && strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("X-RateLimit-Remaining", "0")
			http.Error(w, `{"message":"API rate limit exceeded"}`, http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/api/repos/acme/prompts/commits/HEAD":
			_, _ = w.Write([]byte(current))
		case "/api/repos/acme/prompts/git/trees/" + current:
			treeCalls.Add(1)
			if fn, ok := duringTree.Swap(func() {}).(func()); ok {
				fn()
			}
			tree := []map[string]any{
				{"path": "README.md", "type": "blob", "size": len(readme[current])},
				{"path": "package.json", "type": "blob", "size": 10},
				{"path": "images/a.png", "type": "blob", "size": 99},
			}
			if brokenFile.Load() {
				tree = append(tree, map[string]any{"path": "broken.md", "type": "blob", "size": 10})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"tree": tree})
		case "/raw/acme/prompts/" + current + "/README.md":
			_, _ = w.Write([]byte(readme[current]))
		default:
			http.NotFound(w, r)
		}
	}))
	defer github.Close()
	prev := newImagePromptFetcher
	newImagePromptFetcher = func(*Handler) (*promptsource.Fetcher, func()) {
		return &promptsource.Fetcher{Client: github.Client(), APIBase: github.URL + "/api", RawBase: github.URL + "/raw"}, func() {}
	}
	t.Cleanup(func() { newImagePromptFetcher = prev })

	db := newTestAdminDB(t)
	tc := cache.NewMemory(1)
	defer tc.Close()
	h := NewHandler(auth.NewStore(db, tc, nil), db, tc, nil, "admin-secret")
	router := gin.New()
	h.RegisterRoutes(router)
	call := func(method, path, body string) (int, map[string]any) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("X-Admin-Key", "admin-secret")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	code, out := call(http.MethodPost, "/api/admin/image-prompt-sources", `{"urls":"https://github.com/acme/prompts\nhttps://github.com/ACME/Prompts.git\nhttps://gitlab.com/x/y"}`)
	if code != http.StatusOK {
		t.Fatalf("create status = %d body %v", code, out)
	}
	created := out["created"].([]any)
	failures := out["errors"].([]any)
	if len(created) != 1 || len(failures) != 2 {
		t.Fatalf("create result = %v", out)
	}
	src := created[0].(map[string]any)
	id := int(src["id"].(float64))
	if src["url"] != "https://github.com/acme/prompts" || src["name"] != "acme/prompts" {
		t.Fatalf("created source = %v", src)
	}
	path := "/api/admin/image-prompt-sources/" + itoaTest(id)

	code, out = call(http.MethodPost, path+"/sync", ``)
	if code != http.StatusOK {
		t.Fatalf("sync status = %d body %v", code, out)
	}
	result := out["result"].(map[string]any)
	if result["status"] != "ok" || result["item_count"].(float64) != 2 {
		t.Fatalf("first sync result = %v", out)
	}
	code, out = call(http.MethodGet, "/api/admin/image-prompt-source-items?q=cabin", ``)
	if code != http.StatusOK || out["total"].(float64) != 1 {
		t.Fatalf("items search = %d %v", code, out)
	}
	item := out["items"].([]any)[0].(map[string]any)
	if item["title"] != "Cozy cabin" || !strings.Contains(item["source_url"].(string), "/blob/"+fakePromptSHA1+"/README.md?plain=1#L") {
		t.Fatalf("item = %v", item)
	}

	// Same commit: no tree listing, items kept.
	code, out = call(http.MethodPost, path+"/sync", ``)
	if code != http.StatusOK || out["result"].(map[string]any)["status"] != "unchanged" || treeCalls.Load() != 1 {
		t.Fatalf("unchanged sync = %d %v treeCalls %d", code, out, treeCalls.Load())
	}
	// force=1 re-reads the same commit.
	if code, out = call(http.MethodPost, path+"/sync?force=1", ``); code != http.StatusOK || treeCalls.Load() != 2 {
		t.Fatalf("forced sync = %d %v treeCalls %d", code, out, treeCalls.Load())
	}

	// New commit replaces the items.
	sha.Store(fakePromptSHA2)
	code, out = call(http.MethodPost, path+"/sync", ``)
	if code != http.StatusOK || out["result"].(map[string]any)["item_count"].(float64) != 1 {
		t.Fatalf("second sync = %d %v", code, out)
	}
	_, out = call(http.MethodGet, "/api/admin/image-prompt-source-items", ``)
	if out["total"].(float64) != 1 || out["items"].([]any)[0].(map[string]any)["title"] != "Neon city" {
		t.Fatalf("items after new commit = %v", out)
	}

	// Rate limit: readable 429, error recorded, items kept.
	rateLimited.Store(true)
	code, out = call(http.MethodPost, path+"/sync?force=1", ``)
	if code != http.StatusTooManyRequests || !strings.Contains(out["error"].(string), "GitHub Token") {
		t.Fatalf("rate limited sync = %d %v", code, out)
	}
	_, out = call(http.MethodGet, "/api/admin/image-prompt-sources", ``)
	listed := out["sources"].([]any)[0].(map[string]any)
	if listed["last_status"] != "error" || listed["item_count"].(float64) != 1 {
		t.Fatalf("source after failure = %v", listed)
	}
	rateLimited.Store(false)

	// A partial download keeps the items but not the commit, so the next
	// sync re-reads instead of reporting "unchanged".
	brokenFile.Store(true)
	code, out = call(http.MethodPost, path+"/sync?force=1", ``)
	if code != http.StatusOK || out["result"].(map[string]any)["item_count"].(float64) != 1 ||
		!strings.Contains(strings.Join(anyStrings(out["result"].(map[string]any)["warnings"]), "|"), "下载失败") {
		t.Fatalf("partial sync = %d %v", code, out)
	}
	if got, _ := db.GetImagePromptSource(context.Background(), int64(id)); got.LastCommitSHA != "" {
		t.Fatalf("partial sync recorded commit %q", got.LastCommitSHA)
	}
	brokenFile.Store(false)
	if code, out = call(http.MethodPost, path+"/sync", ``); code != http.StatusOK || out["result"].(map[string]any)["status"] != "ok" {
		t.Fatalf("sync after partial = %d %v", code, out)
	}

	// Edited mid-sync: delete is refused while the sync holds the source,
	// and the stale result is discarded instead of published.
	var deleteCode, patchCode int
	duringTree.Store(func() {
		deleteCode, _ = call(http.MethodDelete, path, ``)
		patchCode, _ = call(http.MethodPatch, path, `{"path":"docs"}`)
	})
	code, out = call(http.MethodPost, path+"/sync?force=1", ``)
	if code != http.StatusConflict || deleteCode != http.StatusConflict || patchCode != http.StatusOK {
		t.Fatalf("mid-sync edit: sync %d %v delete %d patch %d", code, out, deleteCode, patchCode)
	}
	if got, _ := db.GetImagePromptSource(context.Background(), int64(id)); got.Path != "docs" || got.LastCommitSHA != "" || got.ItemCount != 1 {
		t.Fatalf("source after discarded sync = %#v", got)
	}
	if code, out = call(http.MethodPatch, path, `{"path":""}`); code != http.StatusOK {
		t.Fatalf("restore path = %d %v", code, out)
	}

	// Editing the path validates input; disabling hides items.
	if code, out = call(http.MethodPatch, path, `{"path":"../etc"}`); code != http.StatusBadRequest {
		t.Fatalf("bad path status = %d %v", code, out)
	}
	if code, out = call(http.MethodPatch, path, `{"enabled":false,"name":"  "}`); code != http.StatusOK || out["source"].(map[string]any)["name"] != "acme/prompts" {
		t.Fatalf("disable = %d %v", code, out)
	}
	if _, out = call(http.MethodGet, "/api/admin/image-prompt-source-items", ``); out["total"].(float64) != 0 {
		t.Fatalf("disabled items visible: %v", out)
	}

	if code, _ = call(http.MethodDelete, path, ``); code != http.StatusOK {
		t.Fatalf("delete status = %d", code)
	}
	if code, _ = call(http.MethodPost, path+"/sync", ``); code != http.StatusNotFound {
		t.Fatalf("sync deleted source status = %d", code)
	}
	if n, _ := db.CountImagePromptSources(context.Background()); n != 0 {
		t.Fatalf("sources left = %d", n)
	}
}

func itoaTest(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func anyStrings(v any) []string {
	list, _ := v.([]any)
	out := make([]string, 0, len(list))
	for _, x := range list {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}
