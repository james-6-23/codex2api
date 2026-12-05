// Package i18n translates server-generated text (log lines and API
// error/message strings) at the output boundary.
//
// Source strings in the codebase stay in Simplified Chinese and act as the
// catalog keys (gettext style). Translation happens only when text leaves the
// process — when a log line is written or an error/message is serialized into
// a response — so internal comparisons such as strings.Contains(err, "已存在")
// keep working regardless of the configured language.
//
// Because most messages are produced with fmt.Sprintf / fmt.Errorf before they
// reach an output, the catalog keys are the *format strings*. Translate matches
// a fully formatted message against those formats, extracts the arguments,
// translates the arguments recursively (wrapped errors are frequently Chinese
// too) and re-renders them into the translated format.
package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"
)

// Supported languages. Source is the language the codebase is written in.
const (
	LangZH   = "zh"
	LangZHTW = "zh-TW"
	LangEN   = "en"
	LangJA   = "ja"

	Source = LangZH

	// EnvVar selects the server language for logs and for API responses
	// when the request does not ask for a language.
	EnvVar = "CODEX_LANG"

	// RequestHeader lets clients (the admin UI) ask for a response language.
	RequestHeader = "X-Codex-Lang"

	maxArgDepth = 4
)

// Supported lists every language with a catalog, source first.
var Supported = []string{LangZH, LangZHTW, LangEN, LangJA}

// fallbacks lists, per language, which catalogs to consult in order.
var fallbacks = map[string][]string{
	LangEN:   {LangEN},
	LangJA:   {LangJA, LangEN},
	LangZHTW: {LangZHTW},
}

//go:embed locales/*.json
var localeFS embed.FS

var defaultLang atomic.Value // string

func init() {
	defaultLang.Store(Normalize(os.Getenv(EnvVar)))
}

// Normalize maps a language tag (zh-CN, zh_Hant, en-US, ja-JP, ...) to one of
// the supported languages. Unknown or empty input yields the source language.
func Normalize(raw string) string {
	lang, ok := match(raw)
	if !ok {
		return Source
	}
	return lang
}

func match(raw string) (string, bool) {
	tag := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(raw, "_", "-")))
	if i := strings.IndexAny(tag, ".@"); i >= 0 { // POSIX forms like en_US.UTF-8
		tag = tag[:i]
	}
	switch {
	case tag == "":
		return "", false
	case tag == "zh-tw" || tag == "zh-hk" || tag == "zh-mo" || strings.HasPrefix(tag, "zh-hant"):
		return LangZHTW, true
	case tag == "zh" || strings.HasPrefix(tag, "zh-"):
		return LangZH, true
	case tag == "en" || strings.HasPrefix(tag, "en-"):
		return LangEN, true
	case tag == "ja" || strings.HasPrefix(tag, "ja-"):
		return LangJA, true
	}
	return "", false
}

// Default returns the server language (CODEX_LANG, default zh).
func Default() string { return defaultLang.Load().(string) }

// SetDefault overrides the server language and returns the normalized value.
func SetDefault(lang string) string {
	n := Normalize(lang)
	defaultLang.Store(n)
	return n
}

// T translates text into the server language.
func T(text string) string { return Translate(Default(), text) }

// Tf formats with the given (Chinese) format and translates the result into
// the server language.
func Tf(format string, args ...any) string { return T(fmt.Sprintf(format, args...)) }

// Translate renders text in lang. Text without CJK characters, the source
// language, and unknown messages are returned unchanged.
func Translate(lang, text string) string {
	lang = Normalize(lang)
	if lang == Source || !hasCJK(text) {
		return text
	}
	return catalogFor(lang).translate(text, 0)
}

// Has reports whether the catalog for lang (including fallbacks) contains the
// exact source key.
func Has(lang, key string) bool {
	_, ok := catalogFor(Normalize(lang)).exact[key]
	return ok
}

func hasCJK(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) || unicode.In(r, unicode.Hiragana, unicode.Katakana) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Catalog

type pattern struct {
	re     *regexp.Regexp
	target []segment // translated format, parsed
	nArgs  int
	litLen int // amount of literal text in the source format; longer wins
	anchor string
}

type segment struct {
	lit   string
	arg   int // index into captures when lit == "" and isArg
	isArg bool
}

type catalog struct {
	exact    map[string]string
	patterns []*pattern
	byBigram map[string][]*pattern // first two runes of anchor -> patterns
	slow     []*pattern            // anchors shorter than two runes
}

var (
	catalogsMu sync.Mutex
	catalogs   = map[string]*catalog{}
)

func catalogFor(lang string) *catalog {
	catalogsMu.Lock()
	defer catalogsMu.Unlock()
	if c, ok := catalogs[lang]; ok {
		return c
	}
	merged := map[string]string{}
	chain := fallbacks[lang]
	for i := len(chain) - 1; i >= 0; i-- { // later entries in the chain are lower priority
		for k, v := range loadLocale(chain[i]) {
			merged[k] = v
		}
	}
	c := buildCatalog(merged)
	catalogs[lang] = c
	return c
}

func loadLocale(lang string) map[string]string {
	data, err := localeFS.ReadFile("locales/" + lang + ".json")
	if err != nil {
		return nil
	}
	out := map[string]string{}
	if err := json.Unmarshal(data, &out); err != nil {
		// A broken catalog must never take the server down; fall back to source text.
		fmt.Fprintf(os.Stderr, "i18n: invalid catalog %s: %v\n", lang, err)
		return nil
	}
	return out
}

// LoadCatalog parses a catalog file's contents. Exposed for tests and tools.
func LoadCatalog(lang string) map[string]string { return loadLocale(lang) }

func buildCatalog(entries map[string]string) *catalog {
	c := &catalog{exact: map[string]string{}, byBigram: map[string][]*pattern{}}
	keys := make([]string, 0, len(entries))
	for k := range entries {
		keys = append(keys, k)
	}
	sort.Strings(keys) // deterministic tie-breaking
	for _, src := range keys {
		dst := entries[src]
		if strings.TrimSpace(dst) == "" {
			continue
		}
		srcSegs, nSrc := parseFormat(src)
		if nSrc == 0 {
			c.exact[unescapePercent(src)] = unescapePercent(dst)
			// "保存失败: " style keys are prefixes the code concatenates a
			// detail onto (prefix + err.Error()); treat them as "prefix%s".
			if isPrefixKey(src) {
				c.addPattern(escapePercent(unescapePercent(src))+"%s", escapePercent(unescapePercent(dst))+"%s")
			}
			continue
		}
		c.exact[src] = dst
		c.addCompiled(compilePattern(srcSegs, nSrc, dst))
	}
	return c
}

func (c *catalog) addPattern(src, dst string) {
	segs, n := parseFormat(src)
	c.addCompiled(compilePattern(segs, n, dst))
}

func (c *catalog) addCompiled(p *pattern) {
	if p == nil {
		return
	}
	c.patterns = append(c.patterns, p)
	runes := []rune(p.anchor)
	if len(runes) >= 2 {
		k := string(runes[:2])
		c.byBigram[k] = append(c.byBigram[k], p)
	} else {
		c.slow = append(c.slow, p)
	}
}

// isPrefixKey reports whether a verb-less key ends in a colon, i.e. is a
// message prefix that callers complete by appending a detail.
func isPrefixKey(src string) bool {
	trimmed := strings.TrimRight(src, " ")
	return hasCJK(src) && (strings.HasSuffix(trimmed, ":") || strings.HasSuffix(trimmed, "："))
}

func escapePercent(s string) string { return strings.ReplaceAll(s, "%", "%%") }

// verbRe matches a fmt verb, including explicit argument indexes, flags,
// width and precision. %% is handled separately.
var verbRe = regexp.MustCompile(`%(\[(\d+)\])?[-+# 0]*(\d+|\*)?(\.(\d+|\*)?)?[vTtbcdoOqxXUeEfFgGspw]`)

type fmtSeg struct {
	lit   string
	verb  byte
	index int // explicit 1-based index, 0 if implicit
	isArg bool
}

func parseFormat(f string) ([]fmtSeg, int) {
	var segs []fmtSeg
	var lit strings.Builder
	n := 0
	for i := 0; i < len(f); {
		if f[i] != '%' {
			lit.WriteByte(f[i])
			i++
			continue
		}
		if i+1 < len(f) && f[i+1] == '%' {
			lit.WriteByte('%')
			i += 2
			continue
		}
		loc := verbRe.FindStringSubmatchIndex(f[i:])
		if loc == nil || loc[0] != 0 {
			lit.WriteByte(f[i])
			i++
			continue
		}
		if lit.Len() > 0 {
			segs = append(segs, fmtSeg{lit: lit.String()})
			lit.Reset()
		}
		idx := 0
		if loc[4] >= 0 {
			idx, _ = strconv.Atoi(f[i+loc[4] : i+loc[5]])
		}
		segs = append(segs, fmtSeg{verb: f[i+loc[1]-1], index: idx, isArg: true})
		n++
		i += loc[1]
	}
	if lit.Len() > 0 {
		segs = append(segs, fmtSeg{lit: lit.String()})
	}
	return segs, n
}

func unescapePercent(s string) string { return strings.ReplaceAll(s, "%%", "%") }

func compilePattern(src []fmtSeg, nSrc int, dst string) *pattern {
	var b strings.Builder
	b.WriteString(`(?s)^`)
	litLen := 0
	anchor := ""
	for _, s := range src {
		if !s.isArg {
			b.WriteString(regexp.QuoteMeta(s.lit))
			litLen += len(s.lit)
			if hasCJK(s.lit) && len(s.lit) > len(anchor) {
				anchor = s.lit
			}
			continue
		}
		switch s.verb {
		case 'd':
			b.WriteString(`(-?\d+)`)
		default:
			b.WriteString(`(.*?)`)
		}
	}
	b.WriteString(`$`)
	if anchor == "" {
		// A format without any CJK literal ("%s: %v") would match everything.
		return nil
	}
	re, err := regexp.Compile(b.String())
	if err != nil {
		return nil
	}
	dstSegs, _ := parseFormat(dst)
	target := make([]segment, 0, len(dstSegs))
	next := 0
	for _, s := range dstSegs {
		if !s.isArg {
			target = append(target, segment{lit: s.lit})
			continue
		}
		i := next
		if s.index > 0 {
			i = s.index - 1
		}
		next = i + 1
		if i >= nSrc {
			return nil // translation references an argument the source doesn't have
		}
		target = append(target, segment{arg: i, isArg: true})
	}
	return &pattern{re: re, target: target, nArgs: nSrc, litLen: litLen, anchor: anchor}
}

func (c *catalog) translate(text string, depth int) string {
	if v, ok := c.exact[text]; ok {
		return v
	}
	if depth > maxArgDepth || len(c.patterns) == 0 {
		return text
	}
	var best *pattern
	var bestCaps []string
	try := func(p *pattern) {
		if best != nil && p.litLen <= best.litLen {
			return
		}
		if p.anchor != "" && !strings.Contains(text, p.anchor) {
			return
		}
		m := p.re.FindStringSubmatch(text)
		if m == nil {
			return
		}
		best, bestCaps = p, m[1:]
	}
	seen := map[string]bool{}
	runes := []rune(text)
	for i := 0; i+1 < len(runes); i++ {
		k := string(runes[i : i+2])
		if seen[k] {
			continue
		}
		seen[k] = true
		for _, p := range c.byBigram[k] {
			try(p)
		}
	}
	for _, p := range c.slow {
		try(p)
	}
	if best == nil {
		return c.translateClauses(text, depth)
	}
	var out strings.Builder
	for _, s := range best.target {
		if !s.isArg {
			out.WriteString(s.lit)
			continue
		}
		arg := bestCaps[s.arg]
		if hasCJK(arg) {
			arg = c.translate(arg, depth+1)
		}
		out.WriteString(arg)
	}
	return out.String()
}

// clauseSeparators are the full-width separators the codebase uses to append
// clauses to a message ("成功添加 1 个账号，1 个重复跳过，但分组绑定失败: x").
var clauseSeparators = map[rune]string{'，': ", ", '；': "; "}

// translateClauses is the fallback for composed messages that match no
// catalog entry as a whole: it splits text before each full-width separator
// and translates every clause on its own. A clause is tried with its leading
// separator first (catalog keys such as "，%d 个失败" carry it), then without.
// Untranslatable clauses keep their original text and separator.
func (c *catalog) translateClauses(text string, depth int) string {
	if depth > maxArgDepth {
		return text
	}
	var clauses []string
	start := 0
	for i, r := range text {
		if _, ok := clauseSeparators[r]; ok && i > start {
			clauses = append(clauses, text[start:i])
			start = i
		}
	}
	if len(clauses) == 0 {
		return text
	}
	clauses = append(clauses, text[start:])
	changed := false
	var out strings.Builder
	for i, clause := range clauses {
		translated := c.translateClause(clause, i > 0, depth+1)
		if translated != clause {
			changed = true
		}
		out.WriteString(translated)
	}
	if !changed {
		return text
	}
	return out.String()
}

func (c *catalog) translateClause(clause string, leadingSep bool, depth int) string {
	if !hasCJK(clause) {
		return clause
	}
	// A single clause contains no further separator past its first rune, so
	// translate cannot re-enter translateClauses for it; depth still bounds it.
	if out := c.translate(clause, depth); out != clause {
		return out
	}
	if !leadingSep {
		return clause
	}
	sep, size := utf8.DecodeRuneInString(clause)
	rest := strings.TrimLeft(clause[size:], " ")
	if out := c.translate(rest, depth); out != rest {
		return clauseSeparators[sep] + out
	}
	return clause
}
