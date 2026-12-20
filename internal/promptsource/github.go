package promptsource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultAPIBase = "https://api.github.com"
	DefaultRawBase = "https://raw.githubusercontent.com"
)

// Limits bound the work done for one source. Prompt repositories often
// carry hundreds of megabytes of example images; only text files are read,
// and these caps keep a single oversized repository from exhausting memory.
type Limits struct {
	MaxFiles      int
	MaxFileBytes  int64
	MaxTotalBytes int64
	MaxItems      int
	Concurrency   int
}

// DefaultLimits are sized for the largest public prompt libraries seen in
// practice (single JSON files above 20 MB, 10k+ prompts per repository).
var DefaultLimits = Limits{
	MaxFiles:      300,
	MaxFileBytes:  32 << 20,
	MaxTotalBytes: 128 << 20,
	MaxItems:      20000,
	Concurrency:   4,
}

// Fetcher pulls and parses one repository snapshot.
type Fetcher struct {
	Client  *http.Client
	APIBase string
	RawBase string
	// PrepareRequest may add credentials (for example a GitHub token for
	// api.github.com) before each request.
	PrepareRequest func(*http.Request)
	Limits         Limits
}

// Result describes one sync.
type Result struct {
	CommitSHA string
	// Unchanged is set when the commit equals the previous one; Items is
	// empty and the stored items stay as they are.
	Unchanged     bool
	Items         []SourcedItem
	FilesScanned  int
	FilesMatched  int
	FilesSkipped  int
	DuplicateHits int
	Truncated     bool
	// Incomplete is set when some selected files failed to download. The
	// items are still usable, but the commit must not be recorded as fully
	// imported, or the unchanged shortcut would never retry those files.
	Incomplete bool
	Warnings   []string
}

// SourcedItem is an extracted prompt plus a permalink to where it came from.
type SourcedItem struct {
	Item
	SourceURL string
}

// Error is a sync failure with a message suitable for the admin UI.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return e.Message }

var commitSHARe = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// Sync resolves the snapshot for spec and, unless its commit equals
// previousSHA, downloads and parses it. Pass an empty previousSHA to force.
func (f *Fetcher) Sync(ctx context.Context, spec RepoSpec, previousSHA string) (*Result, error) {
	limits := f.limits()
	if err := f.ensurePublic(ctx, spec); err != nil {
		return nil, err
	}
	sha, err := f.resolveCommit(ctx, spec)
	if err != nil {
		return nil, err
	}
	res := &Result{CommitSHA: sha}
	if previousSHA != "" && strings.EqualFold(previousSHA, sha) {
		res.Unchanged = true
		return res, nil
	}

	entries, truncated, err := f.listTree(ctx, spec, sha)
	if err != nil {
		return nil, err
	}
	if truncated {
		res.Truncated = true
		res.Warnings = append(res.Warnings, "仓库文件过多，GitHub 只返回了部分文件列表；可填写子目录缩小范围")
	}
	files, skipped, warn := selectFiles(entries, spec.Path, limits)
	res.FilesSkipped = skipped
	if warn != "" {
		res.Truncated = true
		res.Warnings = append(res.Warnings, warn)
	}
	if len(files) == 0 {
		if spec.Path != "" {
			return nil, &Error{Status: http.StatusUnprocessableEntity, Message: "指定路径下没有可解析的 Markdown / JSON / CSV 文件"}
		}
		return nil, &Error{Status: http.StatusUnprocessableEntity, Message: "仓库里没有可解析的 Markdown / JSON / CSV 文件"}
	}

	rawRoot := strings.TrimRight(f.rawBase(), "/") + "/" + url.PathEscape(spec.Owner) + "/" + url.PathEscape(spec.Repo) + "/" + sha + "/"
	blobRoot := "https://github.com/" + spec.Owner + "/" + spec.Repo + "/blob/" + sha + "/"

	bodies := make([][]byte, len(files))
	errs := make([]error, len(files))
	sem := make(chan struct{}, max(1, limits.Concurrency))
	var wg sync.WaitGroup
	for i, file := range files {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				errs[i] = ctx.Err()
				return
			}
			defer func() { <-sem }()
			body, _, err := f.get(ctx, rawRoot+escapePath(file.Path), "", limits.MaxFileBytes)
			bodies[i], errs[i] = body, err
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, &Error{Status: http.StatusGatewayTimeout, Message: "拉取超时，可填写子目录缩小范围后重试"}
	}

	seen := make(map[string]bool)
	failed := 0
	limitSkipped := 0
	var firstErr error
	for i, file := range files {
		if errs[i] != nil {
			failed++
			if firstErr == nil {
				firstErr = errs[i]
			}
			continue
		}
		res.FilesScanned++
		items := ParseFile(FileContext{Path: file.Path, RawBase: rawRoot}, bodies[i])
		bodies[i] = nil
		if len(items) > 0 {
			res.FilesMatched++
		}
		for _, item := range items {
			h := PromptHash(item.Prompt)
			if seen[h] {
				res.DuplicateHits++
				continue
			}
			seen[h] = true
			if len(res.Items) >= limits.MaxItems {
				limitSkipped++
				continue
			}
			res.Items = append(res.Items, SourcedItem{Item: item, SourceURL: permalink(blobRoot, item)})
		}
	}
	if limitSkipped > 0 {
		res.Truncated = true
		res.Warnings = append(res.Warnings, fmt.Sprintf("条目超过上限 %d，另有 %d 条已忽略", limits.MaxItems, limitSkipped))
	}
	if failed > 0 {
		if res.FilesScanned == 0 {
			return nil, &Error{Status: http.StatusBadGateway, Message: "文件下载全部失败: " + firstErr.Error()}
		}
		res.Incomplete = true
		res.Warnings = append(res.Warnings, fmt.Sprintf("%d 个文件下载失败，下次同步会重试", failed))
	}
	return res, nil
}

// ensurePublic rejects private repositories when requests carry the
// deployment's GitHub credential. Without a credential GitHub itself hides
// private repositories, so the extra API call is only made when needed.
func (f *Fetcher) ensurePublic(ctx context.Context, spec RepoSpec) error {
	if !f.authenticated() {
		return nil
	}
	body, _, err := f.get(ctx, f.repoAPI(spec), "application/vnd.github+json", 1<<20)
	if err != nil {
		var e *Error
		if errors.As(err, &e) && e.Status == http.StatusNotFound {
			return &Error{Status: http.StatusNotFound, Message: "仓库不存在或不是公开仓库"}
		}
		return err
	}
	var meta struct {
		Private    bool   `json:"private"`
		Visibility string `json:"visibility"`
	}
	if err := json.Unmarshal(body, &meta); err != nil {
		return &Error{Status: http.StatusBadGateway, Message: "GitHub 仓库信息无法解析"}
	}
	if meta.Private || (meta.Visibility != "" && meta.Visibility != "public") {
		return &Error{Status: http.StatusForbidden, Message: "只支持公开仓库"}
	}
	return nil
}

// authenticated reports whether PrepareRequest attaches credentials to
// GitHub API requests.
func (f *Fetcher) authenticated() bool {
	if f.PrepareRequest == nil {
		return false
	}
	probe, err := http.NewRequest(http.MethodGet, f.apiBase()+"/repos", nil)
	if err != nil {
		return false
	}
	f.PrepareRequest(probe)
	return probe.Header.Get("Authorization") != ""
}

func permalink(blobRoot string, item Item) string {
	u := blobRoot + escapePath(item.FilePath)
	if item.Line <= 0 {
		return u
	}
	if KindForPath(item.FilePath) == KindMarkdown {
		// Rendered Markdown has no line anchors; the plain view does.
		return u + "?plain=1#L" + strconv.Itoa(item.Line)
	}
	return u + "#L" + strconv.Itoa(item.Line)
}

func (f *Fetcher) limits() Limits {
	l := f.Limits
	d := DefaultLimits
	if l.MaxFiles <= 0 {
		l.MaxFiles = d.MaxFiles
	}
	if l.MaxFileBytes <= 0 {
		l.MaxFileBytes = d.MaxFileBytes
	}
	if l.MaxTotalBytes <= 0 {
		l.MaxTotalBytes = d.MaxTotalBytes
	}
	if l.MaxItems <= 0 {
		l.MaxItems = d.MaxItems
	}
	if l.Concurrency <= 0 {
		l.Concurrency = d.Concurrency
	}
	return l
}

func (f *Fetcher) apiBase() string {
	if f.APIBase != "" {
		return strings.TrimRight(f.APIBase, "/")
	}
	return DefaultAPIBase
}

func (f *Fetcher) rawBase() string {
	if f.RawBase != "" {
		return strings.TrimRight(f.RawBase, "/")
	}
	return DefaultRawBase
}

func (f *Fetcher) repoAPI(spec RepoSpec) string {
	return f.apiBase() + "/repos/" + url.PathEscape(spec.Owner) + "/" + url.PathEscape(spec.Repo)
}

func (f *Fetcher) resolveCommit(ctx context.Context, spec RepoSpec) (string, error) {
	ref := spec.Ref
	if ref == "" {
		ref = "HEAD"
	}
	body, _, err := f.get(ctx, f.repoAPI(spec)+"/commits/"+url.PathEscape(ref), "application/vnd.github.sha", 4096)
	if err != nil {
		var e *Error
		if errors.As(err, &e) && (e.Status == http.StatusNotFound || e.Status == http.StatusUnprocessableEntity) {
			if spec.Ref != "" {
				return "", &Error{Status: http.StatusNotFound, Message: "仓库或分支 " + spec.Ref + " 不存在，或不是公开仓库"}
			}
			return "", &Error{Status: http.StatusNotFound, Message: "仓库不存在或不是公开仓库"}
		}
		return "", err
	}
	sha := strings.ToLower(strings.TrimSpace(string(body)))
	if !commitSHARe.MatchString(sha) {
		return "", &Error{Status: http.StatusBadGateway, Message: "GitHub 返回的提交号无法识别"}
	}
	return sha, nil
}

type treeEntry struct {
	Path string `json:"path"`
	Type string `json:"type"`
	Size int64  `json:"size"`
}

func (f *Fetcher) listTree(ctx context.Context, spec RepoSpec, sha string) ([]treeEntry, bool, error) {
	body, _, err := f.get(ctx, f.repoAPI(spec)+"/git/trees/"+sha+"?recursive=1", "application/vnd.github+json", 64<<20)
	if err != nil {
		return nil, false, err
	}
	var payload struct {
		Tree      []treeEntry `json:"tree"`
		Truncated bool        `json:"truncated"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, false, &Error{Status: http.StatusBadGateway, Message: "GitHub 文件列表无法解析"}
	}
	return payload.Tree, payload.Truncated, nil
}

var skippedDirs = map[string]bool{
	"node_modules": true, ".github": true, ".git": true, "vendor": true, "dist": true, "build": true,
	".vscode": true, ".idea": true, "__pycache__": true, ".next": true, ".husky": true, ".changeset": true,
	"coverage": true, "site-packages": true, "bower_components": true,
}

var skippedFiles = map[string]bool{
	"package.json": true, "package-lock.json": true, "tsconfig.json": true, "jsconfig.json": true,
	"composer.json": true, "deno.json": true, "vercel.json": true, "renovate.json": true, "lerna.json": true,
	"turbo.json": true, "nx.json": true, "biome.json": true, "components.json": true, "app.json": true,
	"plugin.json": true, "marketplace.json": true, "_meta.json": true, "manifest.json": true,
	"changelog.md": true, "contributing.md": true, "code_of_conduct.md": true, "security.md": true,
	"license.md": true, "pull_request_template.md": true, "issue_template.md": true, "agents.md": true,
	"claude.md": true, "funding.md": true, "support.md": true, "governance.md": true,
}

// selectFiles picks the files to download: readable extensions, not
// tooling/meta files, within the size budget. Structured files come first
// so that, when a repository ships both a JSON dataset and Markdown
// renderings of it, de-duplication keeps the richer JSON records.
func selectFiles(entries []treeEntry, scope string, limits Limits) ([]treeEntry, int, string) {
	candidates := make([]treeEntry, 0, 64)
	skipped := 0
	oversize := 0
	for _, e := range entries {
		if e.Type != "blob" || KindForPath(e.Path) == "" {
			continue
		}
		if scope != "" && e.Path != scope && !strings.HasPrefix(e.Path, scope+"/") {
			continue
		}
		if !isContentPath(e.Path) {
			continue
		}
		if e.Size <= 0 {
			continue
		}
		if e.Size > limits.MaxFileBytes {
			oversize++
			skipped++
			continue
		}
		candidates = append(candidates, e)
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		ri, rj := kindRank(candidates[i].Path), kindRank(candidates[j].Path)
		if ri != rj {
			return ri < rj
		}
		return candidates[i].Path < candidates[j].Path
	})
	var picked []treeEntry
	var total int64
	limited := false
	for _, e := range candidates {
		if len(picked) >= limits.MaxFiles || total+e.Size > limits.MaxTotalBytes {
			limited = true
			skipped++
			continue
		}
		total += e.Size
		picked = append(picked, e)
	}
	var warn string
	switch {
	case limited && oversize > 0:
		warn = fmt.Sprintf("文件数量或体积超过上限，已跳过 %d 个文件（其中 %d 个单文件过大）；可填写子目录缩小范围", skipped, oversize)
	case limited:
		warn = fmt.Sprintf("文件数量或体积超过上限，已跳过 %d 个文件；可填写子目录缩小范围", skipped)
	case oversize > 0:
		warn = fmt.Sprintf("%d 个文件超过单文件 %d MB 上限，已跳过", oversize, limits.MaxFileBytes>>20)
	}
	return picked, skipped, warn
}

func isContentPath(p string) bool {
	segs := strings.Split(p, "/")
	for _, seg := range segs[:len(segs)-1] {
		if skippedDirs[strings.ToLower(seg)] {
			return false
		}
	}
	base := strings.ToLower(path.Base(p))
	if strings.HasPrefix(base, ".") || skippedFiles[base] {
		return false
	}
	if strings.HasSuffix(base, ".schema.json") || strings.HasSuffix(base, "-lock.json") ||
		(strings.HasPrefix(base, "tsconfig.") && strings.HasSuffix(base, ".json")) {
		return false
	}
	return true
}

func kindRank(p string) int {
	switch KindForPath(p) {
	case KindJSON, KindJSONL, KindCSV:
		return 0
	}
	return 1
}

// get performs a GET and maps GitHub failures to readable errors.
func (f *Fetcher) get(ctx context.Context, rawURL, accept string, maxBytes int64) ([]byte, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, nil, &Error{Status: http.StatusBadRequest, Message: "请求地址无效"}
	}
	req.Header.Set("User-Agent", "codex2api-prompt-sources")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if f.PrepareRequest != nil {
		f.PrepareRequest(req)
	}
	client := f.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, &Error{Status: http.StatusGatewayTimeout, Message: "拉取超时，可填写子目录缩小范围后重试"}
		}
		return nil, nil, &Error{Status: http.StatusBadGateway, Message: "无法连接 GitHub: " + err.Error()}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, resp.Header, githubStatusError(resp, strings.TrimSpace(string(snippet)))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, resp.Header, &Error{Status: http.StatusBadGateway, Message: "读取 GitHub 响应失败: " + err.Error()}
	}
	if int64(len(body)) > maxBytes {
		return nil, resp.Header, &Error{Status: http.StatusBadGateway, Message: "文件超过大小上限"}
	}
	return body, resp.Header, nil
}

func githubStatusError(resp *http.Response, snippet string) error {
	status := resp.StatusCode
	if (status == http.StatusForbidden || status == http.StatusTooManyRequests) &&
		(resp.Header.Get("X-RateLimit-Remaining") == "0" || strings.Contains(strings.ToLower(snippet), "rate limit")) {
		msg := "GitHub API 已限流，请在系统设置里配置 GitHub Token 或稍后再试"
		if reset, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil && reset > 0 {
			msg += fmt.Sprintf("（约 %s 后恢复）", time.Until(time.Unix(reset, 0)).Round(time.Minute))
		}
		return &Error{Status: http.StatusTooManyRequests, Message: msg}
	}
	var payload struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal([]byte(snippet), &payload)
	detail := strings.TrimSpace(payload.Message)
	if detail == "" {
		detail = http.StatusText(status)
	}
	return &Error{Status: status, Message: fmt.Sprintf("GitHub 返回 %d: %s", status, detail)}
}
