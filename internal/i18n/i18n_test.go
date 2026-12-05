package i18n

import (
	"bytes"
	"fmt"
	"net/http/httptest"
	"testing"
)

func withCatalog(t *testing.T, lang string, entries map[string]string) {
	t.Helper()
	catalogsMu.Lock()
	prev, had := catalogs[lang]
	catalogs[lang] = buildCatalog(entries)
	catalogsMu.Unlock()
	t.Cleanup(func() {
		catalogsMu.Lock()
		if had {
			catalogs[lang] = prev
		} else {
			delete(catalogs, lang)
		}
		catalogsMu.Unlock()
	})
}

func TestNormalize(t *testing.T) {
	cases := map[string]string{
		"": "zh", "zh": "zh", "zh-CN": "zh", "zh_Hans": "zh", "zh-TW": "zh-TW", "zh-Hant-HK": "zh-TW",
		"zh-hk": "zh-TW", "en": "en", "en_US.UTF-8": "en", "EN-gb": "en", "ja-JP": "ja", "fr": "zh",
	}
	for in, want := range cases {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTranslateExactAndFormatted(t *testing.T) {
	withCatalog(t, LangEN, map[string]string{
		"账号不存在":                 "account not found",
		"刷新失败: %v":              "refresh failed: %v",
		"%s 连接成功: %s:%d/%s":     "%s connected: %s:%d/%s",
		"成功添加 %d 个账号":           "added %d accounts",
		"账号 %[1]d 的代理 %[2]s 失效": "proxy %[2]s of account %[1]d is down",
		"进度 100%%":              "progress 100%",
		"保存成功":                  "",
	})
	cases := map[string]string{
		"账号不存在":                "account not found",
		"刷新失败: 账号不存在":          "refresh failed: account not found", // nested arg translated
		"刷新失败: upstream error": "refresh failed: upstream error",
		fmt.Sprintf("%s 连接成功: %s:%d/%s", "PostgreSQL", "db", 5432, "codex"): "PostgreSQL connected: db:5432/codex",
		"成功添加 3 个账号":             "added 3 accounts",
		"账号 7 的代理 http://p:1 失效": "proxy http://p:1 of account 7 is down",
		"进度 100%":                "progress 100%",
		"保存成功":                   "保存成功", // empty translation = untranslated
		"未收录的消息":                 "未收录的消息",
		"plain ascii":            "plain ascii",
	}
	for in, want := range cases {
		if got := Translate(LangEN, in); got != want {
			t.Errorf("Translate(en, %q) = %q, want %q", in, got, want)
		}
	}
	if got := Translate(LangZH, "账号不存在"); got != "账号不存在" {
		t.Errorf("source language must pass through, got %q", got)
	}
}

func TestTranslatePrefersLongestFormat(t *testing.T) {
	withCatalog(t, LangEN, map[string]string{
		"失败: %v":     "failed: %v",
		"刷新失败: %v":   "refresh failed: %v",
		"刷新用量失败: %v": "usage refresh failed: %v",
	})
	if got := Translate(LangEN, "刷新用量失败: timeout"); got != "usage refresh failed: timeout" {
		t.Fatalf("got %q", got)
	}
}

func TestTranslateRejectsBadTranslationArgs(t *testing.T) {
	withCatalog(t, LangEN, map[string]string{"失败: %v": "failed: %v %v"})
	if got := Translate(LangEN, "失败: x"); got != "失败: x" {
		t.Fatalf("translation with extra verbs must be ignored, got %q", got)
	}
}

func TestLogWriterTranslatesMessageOnly(t *testing.T) {
	withCatalog(t, LangEN, map[string]string{"数据库初始化失败: %v": "database init failed: %v"})
	prev := Default()
	SetDefault(LangEN)
	t.Cleanup(func() { SetDefault(prev) })

	var buf bytes.Buffer
	w := NewLogWriter(&buf)
	in := "2026/12/05 21:00:00 main.go:72: 数据库初始化失败: dial tcp\n"
	n, err := w.Write([]byte(in))
	if err != nil || n != len(in) {
		t.Fatalf("Write = %d, %v", n, err)
	}
	if want := "2026/12/05 21:00:00 main.go:72: database init failed: dial tcp\n"; buf.String() != want {
		t.Fatalf("got %q want %q", buf.String(), want)
	}
}

func TestFromRequest(t *testing.T) {
	prev := Default()
	SetDefault(LangZH)
	t.Cleanup(func() { SetDefault(prev) })

	r := httptest.NewRequest("GET", "/", nil)
	if got := FromRequest(r); got != LangZH {
		t.Errorf("no headers: %q", got)
	}
	r.Header.Set("Accept-Language", "fr-FR, ja;q=0.8, en;q=0.9")
	if got := FromRequest(r); got != LangEN {
		t.Errorf("accept-language: %q", got)
	}
	r.Header.Set(RequestHeader, "zh-TW")
	if got := FromRequest(r); got != LangZHTW {
		t.Errorf("explicit header: %q", got)
	}
	r.Header.Set(RequestHeader, "klingon")
	if got := FromRequest(r); got != LangEN {
		t.Errorf("invalid explicit header should fall through: %q", got)
	}
}

func TestJapaneseFallsBackToEnglish(t *testing.T) {
	catalogsMu.Lock()
	delete(catalogs, LangJA)
	catalogsMu.Unlock()
	t.Cleanup(func() {
		catalogsMu.Lock()
		delete(catalogs, LangJA)
		catalogsMu.Unlock()
	})
	// Shipped catalogs: whatever en has, ja must at least match.
	for k, v := range LoadCatalog(LangEN) {
		if _, own := LoadCatalog(LangJA)[k]; own || v == "" {
			continue
		}
		if got := Translate(LangJA, k); got != unescapePercent(v) && got != v {
			t.Fatalf("ja fallback for %q = %q, want en %q", k, got, v)
		}
		break
	}
}

func TestTranslatePrefixKeyAppendsDetail(t *testing.T) {
	withCatalog(t, LangEN, map[string]string{
		"保存失败: ":   "Failed to save: ",
		"部分分组未找到：": "Some groups not found:",
		"账号不存在":    "account not found",
	})
	cases := map[string]string{
		"保存失败: disk full": "Failed to save: disk full",
		"保存失败: 账号不存在":     "Failed to save: account not found",
		"保存失败: ":          "Failed to save: ",
		"部分分组未找到：a, b":    "Some groups not found:a, b",
	}
	for in, want := range cases {
		if got := Translate(LangEN, in); got != want {
			t.Errorf("Translate(en, %q) = %q, want %q", in, got, want)
		}
	}
}

func TestTranslateComposedClauses(t *testing.T) {
	withCatalog(t, LangEN, map[string]string{
		"成功添加 %d 个账号":  "successfully added %d accounts",
		"，%d 个重复跳过":    ", %d duplicates skipped",
		"，%d 个失败":      ", %d failed",
		"，但分组绑定失败: ":   ", but group binding failed: ",
		"成功添加 Grok 账号": "Grok account added successfully",
		"分组不存在":        "group not found",
	})
	cases := map[string]string{
		"成功添加 1 个账号，1 个重复跳过":                  "successfully added 1 accounts, 1 duplicates skipped",
		"成功添加 2 个账号，1 个重复跳过，3 个失败":            "successfully added 2 accounts, 1 duplicates skipped, 3 failed",
		"成功添加 Grok 账号，但分组绑定失败: database down": "Grok account added successfully, but group binding failed: database down",
		"成功添加 Grok 账号，但分组绑定失败: 分组不存在":         "Grok account added successfully, but group binding failed: group not found",
		"成功添加 1 个账号，未知子句":                     "successfully added 1 accounts，未知子句",
		"完全未知，也不认识":                           "完全未知，也不认识",
	}
	for in, want := range cases {
		if got := Translate(LangEN, in); got != want {
			t.Errorf("Translate(en, %q) = %q, want %q", in, got, want)
		}
	}
}

func TestFromAPIRequestIgnoresAcceptLanguage(t *testing.T) {
	prev := Default()
	SetDefault(LangZH)
	t.Cleanup(func() { SetDefault(prev) })

	r := httptest.NewRequest("POST", "/v1/responses", nil)
	r.Header.Set("Accept-Language", "en-US,en;q=0.9")
	if got := FromAPIRequest(r); got != LangZH {
		t.Errorf("Accept-Language must not switch API language, got %q", got)
	}
	r.Header.Set(RequestHeader, "en")
	if got := FromAPIRequest(r); got != LangEN {
		t.Errorf("explicit X-Codex-Lang: %q", got)
	}
	r.Header.Set(RequestHeader, "klingon")
	if got := FromAPIRequest(r); got != LangZH {
		t.Errorf("invalid header falls back to default: %q", got)
	}
	SetDefault(LangEN)
	if got := FromAPIRequest(httptest.NewRequest("GET", "/", nil)); got != LangEN {
		t.Errorf("CODEX_LANG default: %q", got)
	}
}
