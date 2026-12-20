// Package promptsource pulls image-generation prompts out of public GitHub
// repositories. It resolves a repository snapshot through the GitHub API,
// downloads the Markdown / JSON / CSV files it can read and extracts prompt
// entries with a small set of format-specific heuristics.
package promptsource

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// RepoSpec identifies what to pull from one repository.
type RepoSpec struct {
	Owner string `json:"owner"`
	Repo  string `json:"repo"`
	// Ref is a branch, tag or commit. Empty means the default branch.
	Ref string `json:"ref"`
	// Path limits the scan to one directory or one file. Empty scans the
	// whole repository.
	Path string `json:"path"`
}

var githubNamePattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9._-]{0,99})$`)

// ParseRepoURL accepts the forms people paste from a browser:
//
//	https://github.com/owner/repo
//	https://github.com/owner/repo.git
//	https://github.com/owner/repo/tree/<ref>/<dir>
//	https://github.com/owner/repo/blob/<ref>/<file>
//	github.com/owner/repo
//	owner/repo
//
// A ref containing "/" cannot be told apart from a path in tree/blob URLs;
// the first segment is taken as the ref, and the ref can be edited later.
func ParseRepoURL(raw string) (RepoSpec, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return RepoSpec{}, fmt.Errorf("地址为空")
	}
	if !strings.Contains(raw, "://") {
		if strings.HasPrefix(strings.ToLower(raw), "github.com/") || strings.HasPrefix(strings.ToLower(raw), "www.github.com/") {
			raw = "https://" + raw
		} else {
			raw = "https://github.com/" + strings.TrimPrefix(raw, "/")
		}
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return RepoSpec{}, fmt.Errorf("地址无法解析")
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return RepoSpec{}, fmt.Errorf("只支持 https://github.com 地址")
	}
	host := strings.ToLower(parsed.Hostname())
	if host != "github.com" && host != "www.github.com" {
		return RepoSpec{}, fmt.Errorf("只支持 github.com 上的公开仓库")
	}
	if parsed.User != nil || (parsed.Port() != "" && parsed.Port() != "443") {
		return RepoSpec{}, fmt.Errorf("地址格式不正确")
	}
	segments := make([]string, 0, 8)
	for _, seg := range strings.Split(strings.Trim(parsed.Path, "/"), "/") {
		if seg = strings.TrimSpace(seg); seg != "" {
			segments = append(segments, seg)
		}
	}
	if len(segments) < 2 {
		return RepoSpec{}, fmt.Errorf("地址需要包含 owner/repo")
	}
	spec := RepoSpec{
		Owner: segments[0],
		Repo:  strings.TrimSuffix(segments[1], ".git"),
	}
	if !githubNamePattern.MatchString(spec.Owner) || !githubNamePattern.MatchString(spec.Repo) {
		return RepoSpec{}, fmt.Errorf("owner/repo 名称不合法")
	}
	if len(segments) > 2 {
		kind := segments[2]
		if (kind != "tree" && kind != "blob") || len(segments) < 4 {
			return RepoSpec{}, fmt.Errorf("只支持仓库首页、tree 或 blob 地址")
		}
		spec.Ref = segments[3]
		if len(segments) > 4 {
			spec.Path = strings.Join(segments[4:], "/")
		}
	}
	return NormalizeSpec(spec)
}

// NormalizeSpec validates ref/path values entered or edited by an admin.
func NormalizeSpec(spec RepoSpec) (RepoSpec, error) {
	spec.Owner = strings.TrimSpace(spec.Owner)
	spec.Repo = strings.TrimSuffix(strings.TrimSpace(spec.Repo), ".git")
	if !githubNamePattern.MatchString(spec.Owner) || !githubNamePattern.MatchString(spec.Repo) {
		return RepoSpec{}, fmt.Errorf("owner/repo 名称不合法")
	}
	spec.Ref = strings.Trim(strings.TrimSpace(spec.Ref), "/")
	if len(spec.Ref) > 200 || strings.Contains(spec.Ref, "..") || strings.ContainsAny(spec.Ref, " \t\r\n~^:?*[\\") {
		return RepoSpec{}, fmt.Errorf("分支名不合法")
	}
	// Path is a decoded Git path: url.Parse already decoded it at the URL
	// boundary, and admin edits are taken literally. Unescaping again would
	// corrupt names containing "%" (e.g. "100%.md").
	path := strings.Trim(strings.TrimSpace(spec.Path), "/")
	if len(path) > 500 || strings.ContainsAny(path, "\r\n\\\x00") {
		return RepoSpec{}, fmt.Errorf("路径不合法")
	}
	for _, seg := range strings.Split(path, "/") {
		if seg == ".." || seg == "." {
			return RepoSpec{}, fmt.Errorf("路径不合法")
		}
	}
	spec.Path = path
	return spec, nil
}

// DisplayURL is the canonical browser URL for the spec.
func (s RepoSpec) DisplayURL() string {
	base := "https://github.com/" + s.Owner + "/" + s.Repo
	if s.Ref == "" && s.Path == "" {
		return base
	}
	ref := s.Ref
	if ref == "" {
		ref = "HEAD"
	}
	if s.Path == "" {
		return base + "/tree/" + escapePath(ref)
	}
	return base + "/tree/" + escapePath(ref) + "/" + escapePath(s.Path)
}

// FullName returns owner/repo.
func (s RepoSpec) FullName() string { return s.Owner + "/" + s.Repo }
