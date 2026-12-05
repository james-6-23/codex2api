package i18n

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The coverage test walks the module's Go sources and collects every Chinese
// string literal that can end up in a log line or an API response. Each one
// must have an English translation (ja / zh-TW fall back to English / the
// source when missing, so those are reported but not enforced).
//
// By default missing English translations are only reported, so adding a
// Chinese log line or error does not break the build. Set I18N_STRICT=1 to
// turn them into failures (e.g. before a release).
//
// Set I18N_DUMP=<dir> to write, per language, <lang>.missing.json — a
// catalog-shaped object (key -> "") ready to fill in and merge — and
// <lang>.missing.locations.json with the source location of each key.

var skipDirs = map[string]bool{
	".git": true, "frontend": true, "node_modules": true, "third_party": true,
	"grok-build-main": true, "docs": true, "deploy": true, "scripts": true, "assets": true,
}

// Packages whose CJK literals are detection data (keyword lists, prompt
// patterns), not user-facing messages.
var dataPackages = []string{
	"security/promptfilter",
}

// matcherFuncs are calls whose string arguments are compared against text,
// so translating them would change behaviour.
var matcherFuncs = map[string]bool{
	"strings.Contains": true, "strings.ContainsAny": true, "strings.HasPrefix": true, "strings.HasSuffix": true,
	"strings.Index": true, "strings.LastIndex": true, "strings.EqualFold": true, "strings.Count": true,
	"strings.Split": true, "strings.SplitN": true, "strings.TrimPrefix": true, "strings.TrimSuffix": true,
	"strings.Trim": true, "strings.TrimLeft": true, "strings.TrimRight": true, "strings.Cut": true,
	"strings.CutPrefix": true, "strings.CutSuffix": true, "strings.Replace": true, "strings.ReplaceAll": true,
	"strings.NewReplacer": true, "bytes.Contains": true, "bytes.HasPrefix": true, "bytes.Index": true,
	"regexp.MustCompile": true, "regexp.Compile": true, "regexp.MatchString": true, "slices.Contains": true,
}

var sqlRe = regexp.MustCompile(`(?i)^\s*(SELECT|INSERT|UPDATE|DELETE|CREATE|ALTER|WITH|DROP)\s|\s(FROM|WHERE|JOIN)\s`)

type sourceString struct {
	Key  string
	File string
	Line int
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}

func extractSourceStrings(t *testing.T, root string) []sourceString {
	t.Helper()
	var out []sourceString
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if path != root && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			// Nested modules (vendored reference projects) are not part of
			// this binary.
			if path != root {
				if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
					return filepath.SkipDir
				}
			}
			for _, p := range dataPackages {
				if rel == p {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.HasPrefix(rel, "internal/i18n/") {
			return nil
		}
		f, perr := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if perr != nil {
			return perr
		}
		out = append(out, extractFile(fset, f, rel)...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func extractFile(fset *token.FileSet, f *ast.File, rel string) []sourceString {
	var out []sourceString
	skip := map[*ast.BasicLit]bool{}
	markSkip := func(e ast.Expr) {
		ast.Inspect(e, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok {
				skip[lit] = true
			}
			return true
		})
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			if sel, ok := n.Fun.(*ast.SelectorExpr); ok {
				if pkg, ok := sel.X.(*ast.Ident); ok && matcherFuncs[pkg.Name+"."+sel.Sel.Name] {
					for _, a := range n.Args {
						markSkip(a)
					}
				}
			}
		case *ast.BinaryExpr:
			if n.Op == token.EQL || n.Op == token.NEQ {
				markSkip(n.X)
				markSkip(n.Y)
			}
		case *ast.CaseClause:
			for _, e := range n.List {
				markSkip(e)
			}
		case *ast.KeyValueExpr:
			if lit, ok := n.Key.(*ast.BasicLit); ok {
				skip[lit] = true
			}
		case *ast.ImportSpec:
			skip[n.Path] = true
		case *ast.CompositeLit:
			// []string{"关键词", ...} literals are keyword/detection lists.
			if arr, ok := n.Type.(*ast.ArrayType); ok {
				if id, ok := arr.Elt.(*ast.Ident); ok && id.Name == "string" {
					for _, e := range n.Elts {
						markSkip(e)
					}
				}
			}
		}
		return true
	})
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING || skip[lit] {
			return true
		}
		if strings.HasPrefix(lit.Value, "`") && strings.Contains(lit.Value, "\n") {
			return true // multi-line raw strings are SQL, templates or prompts
		}
		val, err := strconv.Unquote(lit.Value)
		if err != nil || !hasCJK(val) || sqlRe.MatchString(val) {
			return true
		}
		key := strings.TrimRight(val, "\n")
		if strings.TrimSpace(key) == "" {
			return true
		}
		out = append(out, sourceString{Key: key, File: rel, Line: fset.Position(lit.Pos()).Line})
		return true
	})
	return out
}

func TestCatalogCoverage(t *testing.T) {
	root := moduleRoot(t)
	strs := extractSourceStrings(t, root)
	if len(strs) == 0 {
		t.Fatal("extractor found no source strings; walker is broken")
	}
	unique := map[string]sourceString{}
	for _, s := range strs {
		if _, ok := unique[s.Key]; !ok {
			unique[s.Key] = s
		}
	}
	for _, k := range loadIgnoreList(t) {
		delete(unique, k)
	}
	dump := os.Getenv("I18N_DUMP")
	for _, lang := range []string{LangEN, LangJA, LangZHTW} {
		cat := LoadCatalog(lang)
		var missing []string
		for k := range unique {
			if v, ok := cat[k]; !ok || strings.TrimSpace(v) == "" {
				missing = append(missing, k)
			}
		}
		sort.Strings(missing)
		if dump != "" {
			writeMissing(t, dump, lang, missing, unique)
		}
		if len(missing) == 0 {
			continue
		}
		if lang == LangEN {
			sample := missing
			if len(sample) > 20 {
				sample = sample[:20]
			}
			lines := make([]string, 0, len(sample))
			for _, k := range sample {
				s := unique[k]
				lines = append(lines, s.File+":"+strconv.Itoa(s.Line)+": "+strconv.Quote(k))
			}
			report := t.Logf
			if os.Getenv("I18N_STRICT") == "1" {
				report = t.Errorf
			}
			report("%d backend strings have no English translation in internal/i18n/locales/en.json (showing %d):\n%s",
				len(missing), len(sample), strings.Join(lines, "\n"))
		} else {
			t.Logf("%s: %d strings fall back (to English or the source)", lang, len(missing))
		}
	}
}

func writeMissing(t *testing.T, dir, lang string, keys []string, where map[string]sourceString) {
	t.Helper()
	template := make(map[string]string, len(keys))
	type location struct {
		Key  string `json:"key"`
		File string `json:"file"`
		Line int    `json:"line"`
	}
	locations := make([]location, 0, len(keys))
	for _, k := range keys {
		template[k] = ""
		locations = append(locations, location{k, where[k].File, where[k].Line})
	}
	for name, v := range map[string]any{
		lang + ".missing.json":           template,
		lang + ".missing.locations.json": locations,
	} {
		data, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestCatalogsAreValid checks every shipped translation keeps the source's
// format verbs usable and contains no stray keys with broken JSON.
func TestCatalogsAreValid(t *testing.T) {
	for _, lang := range []string{LangEN, LangJA, LangZHTW} {
		for src, dst := range LoadCatalog(lang) {
			if strings.TrimSpace(dst) == "" {
				continue
			}
			srcSegs, nSrc := parseFormat(src)
			if nSrc == 0 {
				continue
			}
			if p := compilePattern(srcSegs, nSrc, dst); p == nil {
				t.Errorf("%s: translation of %q has mismatched format verbs: %q", lang, src, dst)
			}
		}
	}
}

// loadIgnoreList reads locales/ignore.json: source strings that are not
// user-facing output (LLM prompts, detection data, protocol values) and
// therefore intentionally have no translation.
func loadIgnoreList(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("locales", "ignore.json"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	if err := json.Unmarshal(data, &keys); err != nil {
		t.Fatalf("locales/ignore.json: %v", err)
	}
	return keys
}
