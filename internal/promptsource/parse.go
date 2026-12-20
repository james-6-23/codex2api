package promptsource

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ParserVersion changes whenever extraction rules change, so a source whose
// commit did not move is still re-parsed after an upgrade.
const ParserVersion = 1

const (
	// MinPromptRunes drops fragments such as "TBD" or a lone placeholder.
	MinPromptRunes = 12
	// MaxPromptRunes matches the image studio's prompt limit (generation,
	// edit and template APIs all reject longer prompts), so every imported
	// prompt can be used and saved unchanged. Longer prompts are skipped,
	// never cut.
	MaxPromptRunes = 8000
	maxTitleRunes  = 200
	maxTags        = 8
	maxTagRunes    = 40
)

// Item is one extracted prompt.
type Item struct {
	Title     string
	Prompt    string
	Tags      []string
	FilePath  string
	Line      int
	OriginURL string
	ImageURL  string
	Model     string
}

// FileKind is the parser selected for a file.
type FileKind string

const (
	KindMarkdown FileKind = "markdown"
	KindJSON     FileKind = "json"
	KindJSONL    FileKind = "jsonl"
	KindCSV      FileKind = "csv"
)

// KindForPath returns the parser for a repository path, or "" if the file is
// not something we read.
func KindForPath(p string) FileKind {
	switch strings.ToLower(path.Ext(p)) {
	case ".md", ".markdown", ".mdx":
		return KindMarkdown
	case ".json":
		return KindJSON
	case ".jsonl", ".ndjson":
		return KindJSONL
	case ".csv":
		return KindCSV
	}
	return ""
}

// FileContext carries what a parser needs to build links.
type FileContext struct {
	Path string
	// RawBase is the raw-content URL of the snapshot root, ending with "/".
	// Relative image paths inside a file are resolved against it.
	RawBase string
}

// ParseFile extracts prompts from one file. Unsupported or malformed content
// yields no items rather than an error: one odd file must not fail a sync.
func ParseFile(fc FileContext, data []byte) []Item {
	if !utf8.Valid(data) {
		data = []byte(strings.ToValidUTF8(string(data), ""))
	}
	data = trimBOM(data)
	var items []Item
	switch KindForPath(fc.Path) {
	case KindMarkdown:
		items = parseMarkdown(fc, string(data))
	case KindJSON:
		items = parseJSON(fc, data)
	case KindJSONL:
		items = parseJSONL(fc, data)
	case KindCSV:
		items = parseCSV(fc, data)
	}
	out := items[:0]
	for _, item := range items {
		if finalized, ok := finalizeItem(fc, item); ok {
			out = append(out, finalized)
		}
	}
	return out
}

func trimBOM(data []byte) []byte {
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		return data[3:]
	}
	return data
}

func finalizeItem(fc FileContext, item Item) (Item, bool) {
	item.Prompt = normalizePromptText(item.Prompt)
	n := utf8.RuneCountInString(item.Prompt)
	if n < MinPromptRunes || n > MaxPromptRunes {
		return Item{}, false
	}
	item.Title = truncateRunes(collapseSpaces(item.Title), maxTitleRunes)
	if item.Title == "" {
		item.Title = truncateRunes(collapseSpaces(fallbackTitle(item.Prompt)), 60)
	}
	item.FilePath = fc.Path
	item.Tags = normalizeTags(item.Tags)
	item.Model = truncateRunes(collapseSpaces(item.Model), 64)
	item.OriginURL = safeHTTPURL(item.OriginURL)
	item.ImageURL = resolveImageURL(fc, item.ImageURL)
	return item, true
}

// PromptHash identifies a prompt for de-duplication. Whitespace and case
// differences do not make two prompts distinct.
func PromptHash(prompt string) string {
	var b strings.Builder
	space := false
	for _, r := range strings.ToLower(prompt) {
		if unicode.IsSpace(r) {
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	sum := sha1.Sum([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

func normalizePromptText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRightFunc(line, unicode.IsSpace)
	}
	s = strings.Join(lines, "\n")
	for strings.Contains(s, "\n\n\n") {
		s = strings.ReplaceAll(s, "\n\n\n", "\n\n")
	}
	return strings.TrimSpace(s)
}

func collapseSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// fallbackTitle derives a title from the prompt. For a structured (JSON)
// prompt the first line is just "{", so the first descriptive string value
// is used instead.
func fallbackTitle(prompt string) string {
	trimmed := strings.TrimSpace(prompt)
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		var v any
		if err := json.Unmarshal([]byte(trimmed), &v); err == nil {
			if s := firstDescriptiveString(v, 0); s != "" {
				return s
			}
		}
		// Not valid JSON (comments, placeholders): first "key": "value"
		// line with a descriptive value.
		for _, m := range jsonValueLineRe.FindAllStringSubmatch(trimmed, 50) {
			if utf8.RuneCountInString(m[1]) >= 8 {
				return m[1]
			}
		}
	}
	return firstLine(trimmed)
}

func firstDescriptiveString(v any, depth int) string {
	if depth > 6 {
		return ""
	}
	switch t := v.(type) {
	case string:
		if utf8.RuneCountInString(strings.TrimSpace(t)) >= 8 {
			return t
		}
	case []any:
		for _, el := range t {
			if s := firstDescriptiveString(el, depth+1); s != "" {
				return s
			}
		}
	case map[string]any:
		for _, key := range []string{"title", "name", "subject", "scene", "description", "prompt", "concept", "theme"} {
			if child, ok := lookupFold(t, key); ok {
				if s := firstDescriptiveString(child, depth+1); s != "" {
					return s
				}
			}
		}
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if s := firstDescriptiveString(t[k], depth+1); s != "" {
				return s
			}
		}
	}
	return ""
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:max])) + "…"
}

func normalizeTags(tags []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(tags))
	for _, tag := range tags {
		tag = truncateRunes(collapseSpaces(strings.Trim(tag, "#,，;；")), maxTagRunes)
		key := strings.ToLower(tag)
		if tag == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, tag)
		if len(out) >= maxTags {
			break
		}
	}
	return out
}

func safeHTTPURL(raw string) string {
	raw = strings.TrimSpace(raw)
	lower := strings.ToLower(raw)
	if (strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://")) && len(raw) <= 2048 && !strings.ContainsAny(raw, " \t\r\n\"'<>") {
		return raw
	}
	return ""
}

// resolveImageURL keeps absolute http(s) image links and turns repository-
// relative paths into raw-content links of the same snapshot.
func resolveImageURL(fc FileContext, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if u := safeHTTPURL(raw); u != "" {
		return u
	}
	if fc.RawBase == "" || strings.Contains(raw, "://") || strings.HasPrefix(raw, "data:") || strings.HasPrefix(raw, "//") {
		return ""
	}
	var rel string
	if strings.HasPrefix(raw, "/") {
		rel = path.Clean(strings.TrimPrefix(raw, "/"))
	} else {
		rel = path.Clean(path.Join(path.Dir(fc.Path), raw))
	}
	if rel == "." || strings.HasPrefix(rel, "../") || rel == ".." {
		return ""
	}
	return safeHTTPURL(fc.RawBase + escapePath(rel))
}

// escapePath percent-encodes each segment of a repository path.
func escapePath(p string) string {
	segs := strings.Split(p, "/")
	for i, seg := range segs {
		segs[i] = url.PathEscape(seg)
	}
	return strings.Join(segs, "/")
}

var jsonValueLineRe = regexp.MustCompile(`(?m)^\s*"[^"\n]*"\s*:\s*"([^"\n]+)"`)
