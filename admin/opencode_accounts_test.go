package admin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/codex2api/auth"
	"github.com/gin-gonic/gin"
)

func TestParseOpenCodeImportEntries(t *testing.T) {
	// 1. Plain text lines (key & name,key)
	lines := "# comment\nsk-plain-1\nmy-zen,sk-plain-2\n"
	entries, err := parseOpenCodeImportEntries(lines, "go", "", "", "")
	if err != nil {
		t.Fatalf("plain text parse failed: %v", err)
	}
	if len(entries) != 2 || entries[0].APIKey != "sk-plain-1" || entries[1].Name != "my-zen" || entries[1].APIKey != "sk-plain-2" {
		t.Fatalf("unexpected plain entries: %+v", entries)
	}

	// 2. Sub2API export JSON (mixed platforms: filters to opencode_go only)
	sub2apiJSON := `{
		"accounts": [
			{"name": "codex-1", "platform": "openai", "credentials": {"api_key": "sk-ignore"}},
			{
				"name": "oc-go-1",
				"platform": "opencode_go",
				"credentials": {
					"api_key": "sk-oc-go",
					"account_mode": "go",
					"base_url": "https://opencode.ai/zen/go/v1",
					"api_base_urls": {"anthropic": "https://opencode.ai/zen/go"},
					"protocol_rules": [{"pattern": "grok-*", "protocol": "responses"}]
				}
			},
			{
				"name": "oc-zen-1",
				"platform": "opencode_go",
				"credentials": {
					"api_key": "sk-oc-zen",
					"account_mode": "zen",
					"base_url": "https://opencode.ai/zen/v1"
				}
			}
		]
	}`
	entries, err = parseOpenCodeImportEntries(sub2apiJSON, "go", "", "", "")
	if err != nil {
		t.Fatalf("sub2api parse failed: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 opencode accounts, got %d", len(entries))
	}
	if entries[0].Name != "oc-go-1" || entries[0].Mode != "go" || entries[0].AnthropicBaseURL != "https://opencode.ai/zen/go" || entries[0].ProtocolRules == nil || len(*entries[0].ProtocolRules) != 1 {
		t.Fatalf("unexpected first entry: %+v", entries[0])
	}
	if entries[1].Name != "oc-zen-1" || entries[1].Mode != "zen" || entries[1].APIKey != "sk-oc-zen" {
		t.Fatalf("unexpected second entry: %+v", entries[1])
	}
}

func TestSanitizeOpenCodeCustomHeaders(t *testing.T) {
	if _, err := sanitizeOpenCodeCustomHeaders(map[string]string{"Authorization": "Bearer x"}); err == nil {
		t.Fatal("expected reserved Authorization header to be rejected")
	}
	if _, err := sanitizeOpenCodeCustomHeaders(map[string]string{"x-api-key": "secret"}); err == nil {
		t.Fatal("expected reserved x-api-key header to be rejected")
	}
	cleaned, err := sanitizeOpenCodeCustomHeaders(map[string]string{"User-Agent": "opencode/1.20.0", "X-Custom": "val"})
	if err != nil {
		t.Fatalf("expected valid custom headers to pass, got %v", err)
	}
	if cleaned["User-Agent"] != "opencode/1.20.0" || cleaned["X-Custom"] != "val" {
		t.Fatalf("unexpected cleaned headers: %+v", cleaned)
	}
}

func TestOpenCodeConnectionTestModel(t *testing.T) {
	acc := &auth.Account{
		UpstreamType: auth.UpstreamOpenCode,
		APIKey:       "sk-test",
		OpenCode:     auth.OpenCodeCredential{Mode: auth.OpenCodeModeGo},
	}
	m, err := openCodeConnectionTestModel(acc, "", "")
	if err != nil || m != auth.DefaultOpenCodeTestModel {
		t.Fatalf("default test model = (%q, %v), want %q", m, err, auth.DefaultOpenCodeTestModel)
	}
	if _, err := openCodeConnectionTestModel(acc, "gemini-3.8-flash", ""); err == nil {
		t.Fatal("expected unsupported gemini model to fail connection test validation")
	}
	acc.Models = []string{"Glm-5.3"}
	acc.OpenCode.CatalogModels = []string{"Glm-5.3", "grok-4.7"}
	if _, err := openCodeConnectionTestModel(acc, "grok-4.7", ""); err == nil {
		t.Fatal("explicit connection test bypassed allowlist")
	}
	for _, requested := range []string{"opencode/glm-5.3", ""} {
		m, err := openCodeConnectionTestModel(acc, requested, "grok-4.7")
		if err != nil || m != "Glm-5.3" {
			t.Fatalf("requested %q: got (%q, %v), want Glm-5.3", requested, m, err)
		}
	}
}

func TestOpenCodeModelPreviewAndSelection(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/models" || r.Header.Get("X-Test") != "custom" {
			t.Errorf("unexpected upstream request: %s %s, X-Test=%q", r.Method, r.URL.Path, r.Header.Get("X-Test"))
		}
		switch r.Header.Get("Authorization") {
		case "Bearer saved-key", "Bearer draft-key":
			fmt.Fprint(w, `{"data":[{"id":"opencode/alpha"},{"id":"ALPHA"},{"id":"beta"},{"id":"gemini-unsupported"}]}`)
		default:
			http.Error(w, r.Header.Get("Authorization"), http.StatusUnauthorized)
		}
	}))
	defer upstream.Close()
	db := newTestAdminDB(t)
	store := auth.NewStore(db, nil, nil)
	t.Cleanup(store.Stop)
	h := &Handler{db: db, store: store}
	router := gin.New()
	h.registerOpenCodeRoutes(router.Group("/api/admin"))
	request := func(method, path, body string, wantStatus int) string {
		t.Helper()
		res := httptest.NewRecorder()
		router.ServeHTTP(res, httptest.NewRequest(method, "/api/admin/accounts/"+path, strings.NewReader(body)))
		if res.Code != wantStatus {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, res.Code, wantStatus, res.Body.String())
		}
		return res.Body.String()
	}

	creds := map[string]any{
		"upstream_type": auth.UpstreamOpenCode, "api_key": "saved-key", "base_url": upstream.URL,
		"custom_headers": map[string]string{"X-Test": "custom"}, "models": []string{"old"},
		auth.OpenCodeModeCredentialKey: "zen", auth.OpenCodeCatalogModelsCredentialKey: `["beta","old"]`,
	}
	id, err := db.InsertAccountWithCredentials(t.Context(), "preview", creds, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.LoadAccountByID(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	accountID := fmt.Sprintf(`{"account_id":%d}`, id)
	draft := fmt.Sprintf(`{"mode":"go","base_url":%q,"api_key":"draft-key","custom_headers":{"X-Test":"custom"}}`, upstream.URL)
	for _, body := range []string{draft, accountID} {
		var result struct{ Models []string }
		response := request(http.MethodPost, "opencode/models", body, http.StatusOK)
		if err := json.Unmarshal([]byte(response), &result); err != nil || !slices.Equal(result.Models, []string{"alpha", "beta"}) {
			t.Fatalf("preview = %q, err=%v", response, err)
		}
	}
	requireState := func(selected, catalog []string) {
		t.Helper()
		row, err := db.GetAccountByID(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		config := store.FindByID(id).OpenCodeConfig()
		if !slices.Equal(row.GetCredentialStringSlice("models"), selected) || !slices.Equal(config.Models, selected) ||
			!slices.Equal(openCodeCatalogModelsForRow(row, true), catalog) || !slices.Equal(config.CatalogModels, catalog) {
			t.Fatalf("selection DB/runtime = %v/%v, want %v; catalog DB/runtime = %v/%v, want %v",
				row.GetCredentialStringSlice("models"), config.Models, selected, openCodeCatalogModelsForRow(row, true), config.CatalogModels, catalog)
		}
	}
	requireState([]string{"old"}, []string{"beta", "old"})
	request(http.MethodPost, "opencode/models", fmt.Sprintf(`{"account_id":%d,"base_url":%q}`, id, upstream.URL), http.StatusBadRequest)
	request(http.MethodPost, "opencode/models", `{"account_id":-1}`, http.StatusBadRequest)
	request(http.MethodPost, "opencode/models", fmt.Sprintf(`{"account_id":%d}`, id+1), http.StatusNotFound)
	response := request(http.MethodPost, "opencode/models", strings.Replace(draft, "draft-key", "echoed-secret", 1), http.StatusBadGateway)
	if strings.Contains(response, "echoed-secret") {
		t.Fatal("upstream credential echoed into preview failure")
	}
	store.SetProxyPoolEnabled(true)
	request(http.MethodPost, "opencode/models", accountID, http.StatusServiceUnavailable)
	store.SetProxyPoolEnabled(false)

	accountPath := fmt.Sprintf("%d/opencode", id)
	request(http.MethodPut, accountPath, `{"models":["gemini-unsupported"]}`, http.StatusBadRequest)
	requireState([]string{"old"}, []string{"beta", "old"})
	request(http.MethodPut, accountPath, `{"models":["opencode/beta"]}`, http.StatusOK)
	request(http.MethodPost, accountPath+"/sync", "{}", http.StatusOK)
	requireState([]string{"beta"}, []string{"alpha", "beta"})
	request(http.MethodPut, accountPath, `{"models":[]}`, http.StatusOK)
	requireState(nil, []string{"alpha", "beta"})
}
