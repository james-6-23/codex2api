package admin

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/codex2api/database"
	"github.com/codex2api/internal/promptsource"
	"github.com/codex2api/proxy"
	"github.com/gin-gonic/gin"
)

// GitHub prompt sources for the image studio (issue #991): an admin pastes
// public repository URLs, and "update" pulls the prompts those repositories
// publish in Markdown / JSON / CSV into a read-only list next to the admin's
// own templates.

const (
	maxImagePromptSources       = 30
	maxImagePromptSourceURLs    = 20
	imagePromptSourceSyncBudget = 3 * time.Minute
)

// imagePromptSourceSyncing guards a source while it is being synced or
// deleted (double click, two admin tabs). Holders release it exactly once,
// via defer, so a release can never free a slot another request now owns.
var imagePromptSourceSyncing sync.Map

// imagePromptSourceCreateMu serializes the count-then-insert in create so two
// concurrent requests cannot both pass the source limit.
var imagePromptSourceCreateMu sync.Mutex

// newImagePromptFetcher builds the fetcher; tests replace it to point at a
// fake GitHub.
var newImagePromptFetcher = func(h *Handler) (*promptsource.Fetcher, func()) {
	defaultProxy := ""
	if h.store != nil {
		defaultProxy = h.store.GetProxyURL()
	}
	client, closeClient := proxy.NewGithubContentClient(defaultProxy, 2*time.Minute)
	return &promptsource.Fetcher{Client: client, PrepareRequest: proxy.ApplyGithubAuth}, closeClient
}

type imagePromptSourceView struct {
	database.ImagePromptSource
	URL     string `json:"url"`
	Syncing bool   `json:"syncing"`
}

func imagePromptSourceToView(src database.ImagePromptSource) imagePromptSourceView {
	spec := promptsource.RepoSpec{Owner: src.Owner, Repo: src.Repo, Ref: src.Ref, Path: src.Path}
	_, syncing := imagePromptSourceSyncing.Load(src.ID)
	return imagePromptSourceView{ImagePromptSource: src, URL: spec.DisplayURL(), Syncing: syncing}
}

func (h *Handler) requireImagePromptSourceDB(c *gin.Context) bool {
	if h.db == nil {
		writeError(c, http.StatusServiceUnavailable, "数据库不可用")
		return false
	}
	return true
}

// ListImagePromptSources GET /api/admin/image-prompt-sources
func (h *Handler) ListImagePromptSources(c *gin.Context) {
	if !h.requireImagePromptSourceDB(c) {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	sources, err := h.db.ListImagePromptSources(ctx)
	if err != nil {
		writeInternalError(c, err)
		return
	}
	views := make([]imagePromptSourceView, 0, len(sources))
	for _, src := range sources {
		views = append(views, imagePromptSourceToView(src))
	}
	c.JSON(http.StatusOK, gin.H{"sources": views})
}

type createImagePromptSourcesRequest struct {
	// URLs holds one repository URL per line (commas and spaces also split).
	URLs string `json:"urls"`
}

type imagePromptSourceCreateError struct {
	URL   string `json:"url"`
	Error string `json:"error"`
}

// CreateImagePromptSources POST /api/admin/image-prompt-sources
func (h *Handler) CreateImagePromptSources(c *gin.Context) {
	if !h.requireImagePromptSourceDB(c) {
		return
	}
	var req createImagePromptSourcesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, "请求体无效")
		return
	}
	lines := splitImagePromptSourceURLs(req.URLs)
	if len(lines) == 0 {
		writeError(c, http.StatusBadRequest, "请至少填写一个 GitHub 仓库地址")
		return
	}
	if len(lines) > maxImagePromptSourceURLs {
		writeError(c, http.StatusBadRequest, "一次最多添加 20 个仓库")
		return
	}

	imagePromptSourceCreateMu.Lock()
	defer imagePromptSourceCreateMu.Unlock()
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	existing, err := h.db.CountImagePromptSources(ctx)
	if err != nil {
		writeInternalError(c, err)
		return
	}

	created := make([]imagePromptSourceView, 0, len(lines))
	failures := make([]imagePromptSourceCreateError, 0)
	for _, line := range lines {
		spec, err := promptsource.ParseRepoURL(line)
		if err != nil {
			failures = append(failures, imagePromptSourceCreateError{URL: line, Error: err.Error()})
			continue
		}
		if existing+len(created) >= maxImagePromptSources {
			failures = append(failures, imagePromptSourceCreateError{URL: line, Error: "来源数量已达上限 30 个"})
			continue
		}
		id, err := h.db.InsertImagePromptSource(ctx, database.ImagePromptSourceInput{
			Owner: spec.Owner, Repo: spec.Repo, Ref: spec.Ref, Path: spec.Path,
			Name: spec.FullName(), Enabled: true,
		})
		if errors.Is(err, database.ErrImagePromptSourceExists) {
			failures = append(failures, imagePromptSourceCreateError{URL: line, Error: "该仓库已添加"})
			continue
		}
		if err != nil {
			writeInternalError(c, err)
			return
		}
		src, err := h.db.GetImagePromptSource(ctx, id)
		if err != nil {
			writeInternalError(c, err)
			return
		}
		created = append(created, imagePromptSourceToView(*src))
	}
	c.JSON(http.StatusOK, gin.H{"created": created, "errors": failures})
}

func splitImagePromptSourceURLs(raw string) []string {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == '\n' || r == '\r' || r == ',' || r == '，' || r == ' ' || r == '\t'
	})
	seen := map[string]bool{}
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if f = strings.TrimSpace(f); f != "" && !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out
}

type updateImagePromptSourceRequest struct {
	Ref     *string `json:"ref"`
	Path    *string `json:"path"`
	Name    *string `json:"name"`
	Enabled *bool   `json:"enabled"`
}

// UpdateImagePromptSource PATCH /api/admin/image-prompt-sources/:id
func (h *Handler) UpdateImagePromptSource(c *gin.Context) {
	if !h.requireImagePromptSourceDB(c) {
		return
	}
	id, err := parsePositiveIDParam(c, "id")
	if err != nil {
		writeError(c, http.StatusBadRequest, "无效 ID")
		return
	}
	var req updateImagePromptSourceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, "请求体无效")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	src, err := h.db.GetImagePromptSource(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(c, http.StatusNotFound, "来源不存在")
		return
	}
	if err != nil {
		writeInternalError(c, err)
		return
	}
	spec := promptsource.RepoSpec{Owner: src.Owner, Repo: src.Repo, Ref: src.Ref, Path: src.Path}
	if req.Ref != nil {
		spec.Ref = *req.Ref
	}
	if req.Path != nil {
		spec.Path = *req.Path
	}
	spec, err = promptsource.NormalizeSpec(spec)
	if err != nil {
		writeError(c, http.StatusBadRequest, err.Error())
		return
	}
	// Only the fields the request sent are written, so a concurrent edit of
	// another field is not overwritten with the value read above.
	patch := database.ImagePromptSourcePatch{Enabled: req.Enabled}
	if req.Ref != nil {
		patch.Ref = &spec.Ref
	}
	if req.Path != nil {
		patch.Path = &spec.Path
	}
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			name = spec.FullName()
		}
		if len([]rune(name)) > 100 {
			writeError(c, http.StatusBadRequest, "名称最多 100 个字符")
			return
		}
		patch.Name = &name
	}
	if err := h.db.UpdateImagePromptSource(ctx, id, patch); err != nil {
		if errors.Is(err, database.ErrImagePromptSourceExists) {
			writeError(c, http.StatusConflict, "已存在相同仓库、分支和路径的来源")
			return
		}
		writeInternalError(c, err)
		return
	}
	updated, err := h.db.GetImagePromptSource(ctx, id)
	if err != nil {
		writeInternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"source": imagePromptSourceToView(*updated)})
}

// DeleteImagePromptSource DELETE /api/admin/image-prompt-sources/:id
func (h *Handler) DeleteImagePromptSource(c *gin.Context) {
	if !h.requireImagePromptSourceDB(c) {
		return
	}
	id, err := parsePositiveIDParam(c, "id")
	if err != nil {
		writeError(c, http.StatusBadRequest, "无效 ID")
		return
	}
	// Hold the same guard as sync for the whole delete so a sync cannot
	// start between the check and the delete.
	if _, busy := imagePromptSourceSyncing.LoadOrStore(id, struct{}{}); busy {
		writeError(c, http.StatusConflict, "该来源正在同步，请稍后再删除")
		return
	}
	defer imagePromptSourceSyncing.Delete(id)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	if err := h.db.DeleteImagePromptSource(ctx, id); err != nil {
		writeInternalError(c, err)
		return
	}
	writeMessage(c, http.StatusOK, "已删除")
}

type imagePromptSourceSyncResult struct {
	Status     string   `json:"status"`
	ItemCount  int      `json:"item_count"`
	Duplicates int      `json:"duplicates"`
	Warnings   []string `json:"warnings"`
}

// SyncImagePromptSource POST /api/admin/image-prompt-sources/:id/sync[?force=1]
//
// Runs synchronously; the admin UI drives "update all" by calling this for
// each source with bounded concurrency, which shows per-source progress and
// avoids one long request that a reverse proxy might cut.
func (h *Handler) SyncImagePromptSource(c *gin.Context) {
	if !h.requireImagePromptSourceDB(c) {
		return
	}
	id, err := parsePositiveIDParam(c, "id")
	if err != nil {
		writeError(c, http.StatusBadRequest, "无效 ID")
		return
	}
	if _, busy := imagePromptSourceSyncing.LoadOrStore(id, struct{}{}); busy {
		writeError(c, http.StatusConflict, "该来源正在同步")
		return
	}
	defer imagePromptSourceSyncing.Delete(id)

	// Detached from the request: an admin leaving the page must not abort a
	// sync halfway and record it as a failure. The budget still bounds it.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), imagePromptSourceSyncBudget)
	defer cancel()
	src, err := h.db.GetImagePromptSource(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(c, http.StatusNotFound, "来源不存在")
		return
	}
	if err != nil {
		writeInternalError(c, err)
		return
	}

	previous := src.LastCommitSHA
	force := c.Query("force") == "1" || c.Query("force") == "true"
	if force || src.ParserVersion != promptsource.ParserVersion {
		previous = ""
	}
	fetcher, closeFetcher := newImagePromptFetcher(h)
	defer closeFetcher()
	spec := promptsource.RepoSpec{Owner: src.Owner, Repo: src.Repo, Ref: src.Ref, Path: src.Path}
	res, syncErr := fetcher.Sync(ctx, spec, previous)
	scope := database.ImagePromptSourceSyncState{ScopeRef: src.Ref, ScopePath: src.Path}

	// Writing up to 20k items can outlast what is left of the sync budget.
	recordCtx, recordCancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer recordCancel()
	if syncErr != nil {
		message := syncErr.Error()
		status := http.StatusBadGateway
		var perr *promptsource.Error
		if errors.As(syncErr, &perr) {
			switch perr.Status {
			case http.StatusTooManyRequests, http.StatusUnprocessableEntity, http.StatusGatewayTimeout:
				status = perr.Status
			case http.StatusNotFound, http.StatusForbidden:
				// Missing / private repository: a problem with the source's
				// configuration, not with this API route.
				status = http.StatusUnprocessableEntity
			}
		}
		state := scope
		state.Status, state.Error = database.ImagePromptSourceStatusError, message
		if err := h.db.RecordImagePromptSourceSync(recordCtx, id, state); err != nil {
			if errors.Is(err, database.ErrImagePromptSourceChanged) {
				writeImagePromptSourceChanged(c)
				return
			}
			writeInternalError(c, err)
			return
		}
		writeError(c, status, message)
		return
	}

	result := imagePromptSourceSyncResult{Warnings: res.Warnings, Duplicates: res.DuplicateHits}
	if result.Warnings == nil {
		result.Warnings = []string{}
	}
	if res.Unchanged {
		result.Status = database.ImagePromptSourceStatusUnchanged
		result.ItemCount = src.ItemCount
		state := scope
		state.Status, state.CommitSHA, state.ParserVersion = database.ImagePromptSourceStatusUnchanged, res.CommitSHA, promptsource.ParserVersion
		err = h.db.RecordImagePromptSourceSync(recordCtx, id, state)
	} else {
		result.Status = database.ImagePromptSourceStatusOK
		result.ItemCount = len(res.Items)
		items := make([]database.ImagePromptSourceItemInput, 0, len(res.Items))
		for _, item := range res.Items {
			items = append(items, database.ImagePromptSourceItemInput{
				Title: item.Title, Prompt: item.Prompt, Tags: item.Tags, Model: item.Model,
				FilePath: item.FilePath, Line: item.Line, SourceURL: item.SourceURL,
				OriginURL: item.OriginURL, ImageURL: item.ImageURL,
			})
		}
		state := scope
		state.Status, state.CommitSHA, state.ParserVersion = database.ImagePromptSourceStatusOK, res.CommitSHA, promptsource.ParserVersion
		state.Warnings, state.FilesScanned, state.FilesMatched = res.Warnings, res.FilesScanned, res.FilesMatched
		if res.Incomplete {
			// Some files failed to download: keep what was parsed, but do not
			// record the commit, so the next sync re-reads instead of
			// short-circuiting as "unchanged".
			state.CommitSHA = ""
		}
		err = h.db.ReplaceImagePromptSourceItems(recordCtx, id, items, state)
	}
	if errors.Is(err, database.ErrImagePromptSourceChanged) {
		writeImagePromptSourceChanged(c)
		return
	}
	if err != nil {
		writeInternalError(c, err)
		return
	}
	updated, err := h.db.GetImagePromptSource(recordCtx, id)
	if err != nil {
		writeInternalError(c, err)
		return
	}
	view := imagePromptSourceToView(*updated)
	view.Syncing = false // this request still holds the guard until it returns
	c.JSON(http.StatusOK, gin.H{"source": view, "result": result})
}

func writeImagePromptSourceChanged(c *gin.Context) {
	writeError(c, http.StatusConflict, "来源在同步期间被修改或删除，本次结果已丢弃")
}

// ListImagePromptSourceItems GET /api/admin/image-prompt-source-items
func (h *Handler) ListImagePromptSourceItems(c *gin.Context) {
	if !h.requireImagePromptSourceDB(c) {
		return
	}
	page, pageSize := paginationParams(c, 60)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	items, total, err := h.db.ListImagePromptSourceItems(ctx, database.ImagePromptSourceItemQuery{
		SourceID: int64(queryInt(c, "source_id")),
		Search:   c.Query("q"),
		Page:     page,
		PageSize: pageSize,
	})
	if err != nil {
		writeInternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": total, "page": page, "page_size": pageSize})
}
