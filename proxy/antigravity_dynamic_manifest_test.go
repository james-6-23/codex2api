package proxy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/codex2api/auth"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func TestAntigravityDynamicManifestRespectsKeyAndContext(t *testing.T) {
	const base = "gemini-4-future"
	store := auth.NewStore(nil, nil, nil)
	t.Cleanup(store.Stop)
	low, high := 700000, 600000
	store.AddAccount(&auth.Account{
		DBID: 10001, UpstreamType: auth.UpstreamAntigravity, AccessToken: "test-token", AntigravityProjectID: "test-project",
		Models: []string{base + "-low", base + "-high"},
		AntigravityQuota: auth.AntigravityQuotaSnapshot{CatalogModels: []auth.AntigravityCatalogModel{
			{ModelID: base + "-low", DisplayName: "Gemini 4 Future (Low)", MaxTokens: &low},
			{ModelID: base + "-high", DisplayName: "Gemini 4 Future (High)", MaxTokens: &high},
		}},
	})
	handler := NewHandler(store, nil, nil, nil)
	get := func(path, channel string, allow []string, etag string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, path, nil)
		c.Request.Header.Set("If-None-Match", etag)
		c.Set(contextAPIKeyRow, &database.APIKeyRow{ID: 10001, Limits: database.APIKeyLimits{UpstreamChannel: channel, ModelAllow: allow}})
		if path == "/backend-api/codex/models" {
			handler.CodexModelsManifestHandler(c)
		} else {
			handler.listModelsOrManifest(c)
		}
		return rec
	}
	full := get("/v1/models?client_version=0.153.0", database.UpstreamChannelAntigravity, nil, "")
	model := gjson.GetBytes(full.Body.Bytes(), "models.0")
	if full.Code != http.StatusOK || full.Header().Get("ETag") == "" || model.Get("slug").String() != base ||
		model.Get("supported_reasoning_levels.#.effort").Raw != `["low","high"]` || model.Get("context_window").Int() != int64(high) {
		t.Fatalf("unexpected full manifest: %d %s", full.Code, full.Body)
	}
	scoped := get("/models?client_version=0.153.0", database.UpstreamChannelAntigravity, []string{base + "-low"}, full.Header().Get("ETag"))
	model = gjson.GetBytes(scoped.Body.Bytes(), "models.0")
	if scoped.Code != http.StatusOK || scoped.Header().Get("ETag") == full.Header().Get("ETag") ||
		model.Get("slug").String() != base || model.Get("supported_reasoning_levels.#.effort").Raw != `["low"]` ||
		model.Get("default_reasoning_level").String() != "low" || model.Get("context_window").Int() != int64(low) {
		t.Fatalf("stale or unauthorized manifest: %d %s", scoped.Code, scoped.Body)
	}

	// The direct Codex endpoint can merge with a live official descriptor,
	// both with and without key-level filtering.
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("ETag", `"source"`)
		_, _ = w.Write([]byte(`{"models":[{"slug":"gpt-5.5","original":true},{"slug":"gemini-4-future-high"}]}`))
	}))
	t.Cleanup(upstream.Close)
	previous := codexModelsManifestURLForTest
	codexModelsManifestURLForTest = upstream.URL
	t.Cleanup(func() { codexModelsManifestURLForTest = previous })
	store.AddAccount(&auth.Account{DBID: 10002, AccessToken: "test-token", PlanType: "plus"})
	for _, tc := range []struct {
		allow []string
		want  string
	}{
		{nil, `["low","high"]`},
		{[]string{"gpt-5.5", base + "-low"}, `["low"]`},
	} {
		merged := get("/backend-api/codex/models", database.UpstreamChannelAuto, tc.allow, `"source"`)
		items := gjson.GetBytes(merged.Body.Bytes(), "models").Array()
		if merged.Code != http.StatusOK || len(items) != 2 || !items[0].Get("original").Bool() ||
			items[1].Get("slug").String() != base || items[1].Get("supported_reasoning_levels.#.effort").Raw != tc.want {
			t.Fatalf("wrong merged manifest: %d %s", merged.Code, merged.Body)
		}
	}
}

func TestScopedCodexManifestDynamicAntigravity(t *testing.T) {
	const base = "gemini-4-future"
	for _, tc := range []struct {
		name         string
		tiers        map[string]int
		want         []string
		defaultLevel string
		window       int
	}{
		{"smallest context", map[string]int{"high": 700000, "low": 800000, "xhigh": 900000}, []string{"low", "high", "xhigh"}, "high", 700000},
		{"unknown context", map[string]int{"low": 700000, "medium": 0}, []string{"low", "medium"}, "low", 0},
		{"restricted key", map[string]int{"medium": 650000}, []string{"medium"}, "medium", 650000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			records := map[string]*scopedModelRecord{}
			for effort, limit := range tc.tiers {
				id := base + "-" + effort
				records[id] = &scopedModelRecord{
					id: id, backing: modelBackingAntigravity, dynamicBase: base, dynamicLevel: effort,
					dynamicName: "Gemini 4 Future", dynamicContext: limit,
				}
			}
			body, err := buildScopedCodexManifestWithRecords(scopedModelsFromRecords(records), records)
			if err != nil {
				t.Fatal(err)
			}
			var root struct {
				Models []scopedCodexManifestItem `json:"models"`
			}
			if err := json.Unmarshal(body, &root); err != nil {
				t.Fatal(err)
			}
			if len(root.Models) != 1 {
				t.Fatalf("duplicate or missing model: %s", body)
			}
			model := root.Models[0]
			var got []string
			for _, level := range model.SupportedReasoningLevels {
				got = append(got, level.Effort)
			}
			if model.Slug != base || model.DisplayName != "Gemini 4 Future" || !reflect.DeepEqual(got, tc.want) ||
				model.DefaultReasoningLevel != tc.defaultLevel || model.ContextWindow != tc.window ||
				gjson.GetBytes(body, "models.0.context_window").Exists() != (tc.window != 0) {
				t.Fatalf("wrong dynamic model descriptor: %s", body)
			}
		})
	}
}

func TestMergedCodexManifestScopedDynamicAntigravity(t *testing.T) {
	const base = "gemini-4-future"
	records := map[string]*scopedModelRecord{
		base + "-low":    {id: base + "-low", backing: modelBackingAntigravity, dynamicBase: base, dynamicLevel: "low"},
		base + "-medium": {id: base + "-medium", backing: modelBackingRelay},
	}
	source := []byte(`{"future":true,"models":[
		{"slug":"gemini-4-future","default_reasoning_level":"high","context_window":9999},
		{"slug":"GEMINI-4-FUTURE-HIGH"},{"slug":"gemini-4-future-xhigh"},{"slug":"gemini-4-future-low"},
		{"slug":"gemini-4-future-lite","untouched":true},{"slug":"gemini-4-future-medium","untouched":true}
	]}`)
	body, err := mergeCodexManifestModelsWithRecords(source, extraManifestModels(records, nil), records)
	if err != nil {
		t.Fatal(err)
	}
	root := gjson.ParseBytes(body)
	models := root.Get("models").Array()
	if !root.Get("future").Bool() || len(models) != 3 ||
		!models[0].Get("untouched").Bool() || !models[1].Get("untouched").Bool() ||
		models[2].Get("slug").String() != base || models[2].Get("context_window").Exists() ||
		models[2].Get("default_reasoning_level").String() != "low" ||
		models[2].Get("supported_reasoning_levels.#.effort").Raw != `["low"]` {
		t.Fatalf("stale capabilities or lost unrelated provider metadata: %s", body)
	}
	if scopedCodexManifestETag(body) == scopedCodexManifestETag(source) {
		t.Fatal("stale upstream ETag")
	}
}
