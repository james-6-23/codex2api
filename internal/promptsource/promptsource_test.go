package promptsource

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseRepoURL(t *testing.T) {
	cases := []struct {
		in   string
		want RepoSpec
		err  bool
	}{
		{in: "https://github.com/acme/prompts", want: RepoSpec{Owner: "acme", Repo: "prompts"}},
		{in: "https://github.com/acme/prompts.git", want: RepoSpec{Owner: "acme", Repo: "prompts"}},
		{in: "github.com/acme/prompts/", want: RepoSpec{Owner: "acme", Repo: "prompts"}},
		{in: "acme/prompts", want: RepoSpec{Owner: "acme", Repo: "prompts"}},
		{in: "https://github.com/acme/prompts/tree/main/zh/posters", want: RepoSpec{Owner: "acme", Repo: "prompts", Ref: "main", Path: "zh/posters"}},
		{in: "https://github.com/acme/prompts/blob/v2/README.zh-CN.md", want: RepoSpec{Owner: "acme", Repo: "prompts", Ref: "v2", Path: "README.zh-CN.md"}},
		{in: "https://github.com/acme/prompts/tree/main/%E6%B5%B7%E6%8A%A5", want: RepoSpec{Owner: "acme", Repo: "prompts", Ref: "main", Path: "海报"}},
		{in: "https://gitlab.com/acme/prompts", err: true},
		{in: "https://github.com.evil.io/acme/prompts", err: true},
		{in: "https://user@github.com/acme/prompts", err: true},
		{in: "https://github.com/acme", err: true},
		{in: "https://github.com/acme/prompts/issues/1", err: true},
		{in: "https://github.com/acme/prompts/tree/main/../x", err: true},
		{in: "ftp://github.com/acme/prompts", err: true},
		{in: "", err: true},
	}
	for _, tc := range cases {
		got, err := ParseRepoURL(tc.in)
		if tc.err {
			if err == nil {
				t.Errorf("ParseRepoURL(%q) = %+v, want error", tc.in, got)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("ParseRepoURL(%q) = %+v, %v; want %+v", tc.in, got, err, tc.want)
		}
	}
	if u := (RepoSpec{Owner: "a", Repo: "b", Path: "x"}).DisplayURL(); u != "https://github.com/a/b/tree/HEAD/x" {
		t.Errorf("DisplayURL = %s", u)
	}
}

func parseMD(t *testing.T, path, text string) []Item {
	t.Helper()
	return ParseFile(FileContext{Path: path, RawBase: "https://raw.example/o/r/sha/"}, []byte(text))
}

func TestMarkdownLabelledPrompts(t *testing.T) {
	doc := strings.Join([]string{
		"# Gallery",
		"",
		"## Characters",
		"",
		"### Case 1: Paper fox (Source [@maker](https://x.com/maker/status/1))",
		"",
		`<img src="./images/fox.png" width="300">`,
		"",
		"**提示词：**",
		"```",
		"A paper-craft fox standing in a misty bamboo forest, soft morning light",
		"```",
		"",
		"### Glass teapot",
		"",
		"A short description that is not the prompt.",
		"",
		"- **Model:** some-model",
		"- **Prompt Text:** `Macro photo of a glass teapot with blooming tea flowers inside`",
		"- **Author:** [someone](https://x.com/someone/status/2)",
		"",
		"### Twin prompts",
		"",
		"**Prompt (EN):**",
		"> Isometric diorama of a tiny ramen shop at night,",
		"> neon sign glowing",
		"",
		"提示词：一家深夜小拉面店的等距微缩场景，霓虹招牌发光",
		"",
		"## Plain section",
		"",
		"```text",
		"Watercolor painting of a lighthouse on a cliff during a storm, dramatic waves",
		"```",
		"",
		"```bash",
		"npm install --save some-package-with-a-long-name and more words here",
		"```",
	}, "\n")
	items := parseMD(t, "docs/gallery.md", doc)
	if len(items) != 5 {
		for _, it := range items {
			t.Logf("%q -> %q", it.Title, it.Prompt)
		}
		t.Fatalf("got %d items, want 5", len(items))
	}
	fox := items[0]
	if fox.Title != "Case 1: Paper fox" || fox.Line != 5 || fox.Tags[0] != "Characters" ||
		fox.ImageURL != "https://raw.example/o/r/sha/docs/images/fox.png" || fox.OriginURL != "https://x.com/maker/status/1" {
		t.Fatalf("fox = %+v", fox)
	}
	if items[1].Title != "Glass teapot" || items[1].Prompt != "Macro photo of a glass teapot with blooming tea flowers inside" || items[1].OriginURL != "https://x.com/someone/status/2" {
		t.Fatalf("teapot = %+v", items[1])
	}
	if items[2].Title != "Twin prompts (1)" || items[2].Prompt != "Isometric diorama of a tiny ramen shop at night,\nneon sign glowing" {
		t.Fatalf("twin 1 = %+v", items[2])
	}
	if items[3].Title != "Twin prompts (2)" || !strings.HasPrefix(items[3].Prompt, "一家深夜") {
		t.Fatalf("twin 2 = %+v", items[3])
	}
	if items[4].Title != "Plain section" || !strings.HasPrefix(items[4].Prompt, "Watercolor") {
		t.Fatalf("plain = %+v", items[4])
	}
}

func TestMarkdownIgnoresNonPrompts(t *testing.T) {
	doc := strings.Join([]string{
		"# Awesome list",
		"",
		"Prompt text: CC BY 4.0 with per-record attribution. Images keep their own licence.",
		"",
		"## Resources",
		"",
		"1. [Some gallery](https://example.com/gallery): a curated gallery of prompts and images",
		"2. [Another list](https://github.com/x/y): more prompts for image models",
		"",
		"## Stats",
		"",
		"| Route | Model | Requests |",
		"|---|---|---:|",
		"| A | B | 5 |",
		"",
		"## Install",
		"",
		"```",
		"git clone https://github.com/x/y && cd y && make install all the things",
		"```",
		"",
		"```json",
		`{"mcpServers": {"x": {"command": "npx", "args": ["-y", "some-server"]}}}`,
		"```",
	}, "\n")
	if items := parseMD(t, "README.md", doc); len(items) != 0 {
		t.Fatalf("expected no items, got %+v", items)
	}
}

func TestMarkdownTablePrompts(t *testing.T) {
	doc := strings.Join([]string{
		"| 名称 | 提示词 | 效果 |",
		"| --- | --- | --- |",
		"| 星空鲸鱼 | 一头巨大的鲸鱼在星空中游动，<br>梦幻紫色调 | ![](imgs/whale.webp) |",
		"| Pipe \\| test | `A lighthouse made of stacked books, pipe | inside code` | |",
		"| 短 | 太短 | |",
	}, "\n")
	items := parseMD(t, "zh/table.md", doc)
	if len(items) != 2 {
		t.Fatalf("got %+v", items)
	}
	if items[0].Title != "星空鲸鱼" || items[0].Prompt != "一头巨大的鲸鱼在星空中游动，\n梦幻紫色调" || items[0].ImageURL != "https://raw.example/o/r/sha/zh/imgs/whale.webp" || items[0].Line != 3 {
		t.Fatalf("row 1 = %+v", items[0])
	}
	if items[1].Title != "Pipe | test" || items[1].Prompt != "A lighthouse made of stacked books, pipe | inside code" {
		t.Fatalf("row 2 = %+v", items[1])
	}
}

func TestJSONFormats(t *testing.T) {
	// Object wrapping an items list, several prompt variants per record,
	// nested source object, relative image path.
	nested := `{"total": 2, "items": [
		{"title": "Clay robot", "prompts": ["A clay robot waving hello, studio lighting", "一个挥手打招呼的黏土机器人，摄影棚灯光"],
		 "images": ["images/1.jpeg"], "source": {"name": "@a", "url": "https://x.com/a/status/1"}, "model": "m1", "tags": "3d, clay"},
		{"title": "No prompt here", "description": "only metadata"}
	]}`
	items := ParseFile(FileContext{Path: "data/prompts.json", RawBase: "https://raw.example/o/r/sha/"}, []byte(nested))
	if len(items) != 2 || items[0].Title != "Clay robot (1)" || items[1].Title != "Clay robot (2)" {
		t.Fatalf("nested = %+v", items)
	}
	if items[0].ImageURL != "https://raw.example/o/r/sha/data/images/1.jpeg" || items[0].OriginURL != "https://x.com/a/status/1" ||
		items[0].Model != "m1" || len(items[0].Tags) != 2 {
		t.Fatalf("nested metadata = %+v", items[0])
	}

	// Top-level list using content/title, absolute media list.
	list := `[{"id": 1, "title": "Spotlight dancer", "content": "Dramatic high-angle shot of a dancer under a single spotlight", "sourceMedia": ["https://cdn.example/1.jpg"]}]`
	items = ParseFile(FileContext{Path: "refs/a.json"}, []byte(list))
	if len(items) != 1 || items[0].ImageURL != "https://cdn.example/1.jpg" {
		t.Fatalf("list = %+v", items)
	}

	// Structured prompt object without a title; language map.
	structured := `[{"prompt": {"scene": {"description": "Retro diner at midnight"}, "camera": "35mm"}},
		{"prompt": {"en": "A koi pond seen from above, ink style", "zh": "从高处俯瞰锦鲤池塘，传统水墨画风格"}, "name": "Koi"}]`
	items = ParseFile(FileContext{Path: "s.json"}, []byte(structured))
	if len(items) != 3 {
		t.Fatalf("structured = %+v", items)
	}
	if !strings.HasPrefix(items[0].Prompt, "{") || items[0].Title != "Retro diner at midnight" {
		t.Fatalf("structured prompt = %+v", items[0])
	}
	if items[1].Title != "Koi (1)" || !strings.HasPrefix(items[1].Prompt, "从高处俯瞰") {
		t.Fatalf("language map = %+v", items[1])
	}

	// Config files and malformed JSON produce nothing.
	for _, raw := range []string{`{"name": "pkg", "version": "1.0.0", "dependencies": {}}`, `[{"examples": 1}]`, `{broken`} {
		if got := ParseFile(FileContext{Path: "x.json"}, []byte(raw)); len(got) != 0 {
			t.Fatalf("ParseFile(%s) = %+v", raw, got)
		}
	}
}

func TestJSONLAndCSV(t *testing.T) {
	jsonl := "{\"prompt\": \"A foggy harbor at dawn with fishing boats\", \"title\": \"Harbor\"}\nnot json\n{\"text\": \"Low-poly mountain landscape at sunset\"}\n"
	items := ParseFile(FileContext{Path: "p.jsonl"}, []byte(jsonl))
	if len(items) != 2 || items[0].Line != 1 || items[1].Line != 3 || items[1].Title != "Low-poly mountain landscape at sunset" {
		t.Fatalf("jsonl = %+v", items)
	}
	csvText := "\ufeffact,prompt\nPoster artist,\"Design a retro travel poster for a seaside town, bold flat colors\"\nEmpty,\n"
	items = ParseFile(FileContext{Path: "prompts.csv"}, []byte(csvText))
	if len(items) != 1 || items[0].Title != "Poster artist" || items[0].Line != 2 {
		t.Fatalf("csv = %+v", items)
	}
}

func TestPromptHashIgnoresWhitespaceAndCase(t *testing.T) {
	if PromptHash("A  cat\n on a mat") != PromptHash("a cat on a MAT") {
		t.Fatal("hash should ignore whitespace and case")
	}
	if PromptHash("a cat") == PromptHash("a dog") {
		t.Fatal("different prompts must differ")
	}
}

func TestSelectFiles(t *testing.T) {
	entries := []treeEntry{
		{Path: "README.md", Type: "blob", Size: 100},
		{Path: "data/prompts.json", Type: "blob", Size: 100},
		{Path: "package.json", Type: "blob", Size: 10},
		{Path: "node_modules/x/README.md", Type: "blob", Size: 10},
		{Path: ".github/ISSUE.md", Type: "blob", Size: 10},
		{Path: "CHANGELOG.md", Type: "blob", Size: 10},
		{Path: "huge.json", Type: "blob", Size: 1000},
		{Path: "images/a.png", Type: "blob", Size: 10},
		{Path: "zh/a.md", Type: "blob", Size: 50},
		{Path: "zh", Type: "tree"},
	}
	limits := Limits{MaxFiles: 10, MaxFileBytes: 500, MaxTotalBytes: 10000}
	files, skipped, warn := selectFiles(entries, "", limits)
	var paths []string
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	if strings.Join(paths, ",") != "data/prompts.json,README.md,zh/a.md" || skipped != 1 || !strings.Contains(warn, "单文件") {
		t.Fatalf("files = %v skipped %d warn %q", paths, skipped, warn)
	}
	files, _, _ = selectFiles(entries, "zh", limits)
	if len(files) != 1 || files[0].Path != "zh/a.md" {
		t.Fatalf("scoped = %+v", files)
	}
	files, skipped, warn = selectFiles(entries, "", Limits{MaxFiles: 1, MaxFileBytes: 500, MaxTotalBytes: 10000})
	if len(files) != 1 || skipped != 3 || !strings.Contains(warn, "跳过 3") {
		t.Fatalf("limited = %+v %d %q", files, skipped, warn)
	}
}

func TestFetcherSync(t *testing.T) {
	const sha = "abcdefabcdefabcdefabcdefabcdefabcdefabcd"
	readme := "## A\n\n**Prompt:**\n```\nA red kite above wheat fields in late summer\n```\n"
	data := `[{"title": "Dup", "prompt": "a red kite above wheat fields in   late summer"}, {"title": "B", "prompt": "Blue whale drawn with a single continuous line"}]`
	var authSeen string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/repos/o/r":
			_, _ = w.Write([]byte(`{"private": false, "visibility": "public"}`))
		case "/api/repos/o/secret":
			_, _ = w.Write([]byte(`{"private": true, "visibility": "private"}`))
		case "/api/repos/o/r/commits/dev":
			authSeen = r.Header.Get("Authorization")
			if r.Header.Get("Accept") != "application/vnd.github.sha" {
				http.Error(w, "bad accept", 400)
				return
			}
			_, _ = w.Write([]byte(sha))
		case "/api/repos/o/r/commits/missing":
			http.Error(w, `{"message":"No commit found for SHA: missing"}`, http.StatusUnprocessableEntity)
		case "/api/repos/o/r/git/trees/" + sha:
			_ = json.NewEncoder(w).Encode(map[string]any{"truncated": true, "tree": []map[string]any{
				{"path": "docs/README.md", "type": "blob", "size": len(readme)},
				{"path": "docs/data.json", "type": "blob", "size": len(data)},
				{"path": "docs/broken.md", "type": "blob", "size": 5},
				{"path": "other/skip.md", "type": "blob", "size": 5},
			}})
		case "/raw/o/r/" + sha + "/docs/README.md":
			_, _ = w.Write([]byte(readme))
		case "/raw/o/r/" + sha + "/docs/data.json":
			_, _ = w.Write([]byte(data))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	f := &Fetcher{
		Client: srv.Client(), APIBase: srv.URL + "/api", RawBase: srv.URL + "/raw",
		PrepareRequest: func(r *http.Request) {
			if strings.Contains(r.URL.Path, "/api/") {
				r.Header.Set("Authorization", "Bearer t")
			}
		},
	}
	res, err := f.Sync(context.Background(), RepoSpec{Owner: "o", Repo: "r", Ref: "dev", Path: "docs"}, "")
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if authSeen != "Bearer t" || res.CommitSHA != sha || !res.Truncated {
		t.Fatalf("res = %+v auth %q", res, authSeen)
	}
	// JSON first, so the JSON record wins the duplicate; broken.md fails to
	// download and is reported, not fatal.
	if len(res.Items) != 2 || res.Items[0].Title != "Dup" || res.DuplicateHits != 1 || res.FilesScanned != 2 || res.FilesMatched != 2 {
		t.Fatalf("items = %+v res %+v", res.Items, res)
	}
	if res.Items[0].SourceURL != "https://github.com/o/r/blob/"+sha+"/docs/data.json" {
		t.Fatalf("source url = %s", res.Items[0].SourceURL)
	}
	if len(res.Warnings) != 2 || !res.Incomplete {
		t.Fatalf("warnings = %v incomplete %v", res.Warnings, res.Incomplete)
	}

	// Item limit: the warning counts exactly the unique items left out.
	limited := *f
	limited.Limits = Limits{MaxItems: 1}
	res, err = limited.Sync(context.Background(), RepoSpec{Owner: "o", Repo: "r", Ref: "dev", Path: "docs"}, "")
	if err != nil || len(res.Items) != 1 || !strings.Contains(strings.Join(res.Warnings, "|"), "另有 1 条已忽略") {
		t.Fatalf("limited = %+v err %v", res, err)
	}

	// With a token the fetcher could read private repositories; it refuses.
	_, err = f.Sync(context.Background(), RepoSpec{Owner: "o", Repo: "secret"}, "")
	var privErr *Error
	if !errors.As(err, &privErr) || privErr.Status != http.StatusForbidden {
		t.Fatalf("private repo err = %v", err)
	}

	again, err := f.Sync(context.Background(), RepoSpec{Owner: "o", Repo: "r", Ref: "dev", Path: "docs"}, strings.ToUpper(sha))
	if err != nil || !again.Unchanged || len(again.Items) != 0 {
		t.Fatalf("unchanged = %+v %v", again, err)
	}

	_, err = f.Sync(context.Background(), RepoSpec{Owner: "o", Repo: "r", Ref: "missing"}, "")
	var perr *Error
	if !errors.As(err, &perr) || perr.Status != http.StatusNotFound || !strings.Contains(perr.Message, "missing") {
		t.Fatalf("missing ref err = %v", err)
	}
	_, err = f.Sync(context.Background(), RepoSpec{Owner: "o", Repo: "r", Ref: "dev", Path: "nothing"}, "")
	if !errors.As(err, &perr) || perr.Status != http.StatusUnprocessableEntity {
		t.Fatalf("empty scope err = %v", err)
	}
}

func TestParserReviewFixes(t *testing.T) {
	// A blockquote prompt stops at the next label instead of swallowing it.
	md := "## Two\n\n> **Prompt:** A lighthouse on a cliff during a violent storm\n> **Negative prompt:** blurry, low quality, watermark text\n"
	items := parseMD(t, "README.md", md)
	if len(items) == 0 || strings.Contains(items[0].Prompt, "Negative") {
		t.Fatalf("blockquote = %+v", items)
	}

	// Inline code keeps literal angle brackets.
	md = "## Tag\n\n**Prompt:** `A neon sign reading <OPEN> in a rainy alley at night`\n"
	items = parseMD(t, "README.md", md)
	if len(items) != 1 || !strings.Contains(items[0].Prompt, "<OPEN>") {
		t.Fatalf("code span = %+v", items)
	}

	// Trailing content after a JSON document makes it invalid.
	if got := ParseFile(FileContext{Path: "x.json"}, []byte(`[{"prompt": "A paper boat drifting down a rainy street"}] trailing`)); len(got) != 0 {
		t.Fatalf("trailing json = %+v", got)
	}

	// An object that is itself a prompt record, alongside a list-like field.
	outer := `{"title": "Fox", "prompt": "A red fox curled up asleep in fresh snow", "examples": [{"note": "x"}]}`
	if got := ParseFile(FileContext{Path: "fox.json"}, []byte(outer)); len(got) != 1 || got[0].Title != "Fox" {
		t.Fatalf("outer record = %+v", got)
	}

	// JSONL lines are not capped by a scanner buffer.
	long := strings.Repeat("glowing jellyfish ", 300)
	jsonl := "{\"prompt\": \"" + long + "\"}\n{\"prompt\": \"A quiet library lit by candles\"}\n"
	if got := ParseFile(FileContext{Path: "big.jsonl"}, []byte(jsonl)); len(got) != 2 || got[1].Line != 2 {
		t.Fatalf("long jsonl = %d items", len(got))
	}

	// CSV line numbers point at the prompt field even after multi-line rows.
	csvText := "title,prompt\nA,\"first line\nsecond line of a long prompt\"\nB,A tiny cabin under the northern lights\n"
	got := ParseFile(FileContext{Path: "p.csv"}, []byte(csvText))
	if len(got) != 2 || got[0].Line != 2 || got[1].Line != 4 {
		t.Fatalf("csv lines = %+v", got)
	}

	// Paths are decoded once: a literal %25 in a file name survives.
	spec, err := ParseRepoURL("https://github.com/a/b/blob/main/100%2525.md")
	if err != nil || spec.Path != "100%25.md" {
		t.Fatalf("percent path = %+v %v", spec, err)
	}
	if u := spec.DisplayURL(); u != "https://github.com/a/b/tree/main/100%2525.md" {
		t.Fatalf("percent display url = %s", u)
	}
	if _, err := NormalizeSpec(RepoSpec{Owner: "a", Repo: "b", Path: "x/../y"}); err == nil {
		t.Fatalf("dot segments must be rejected")
	}
}
