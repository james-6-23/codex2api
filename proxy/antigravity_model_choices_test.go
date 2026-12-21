package proxy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/codex2api/api"
	"github.com/codex2api/auth"
	"github.com/codex2api/config"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
)

func TestAntigravityBothModelListFormatsExposeOneChoice(t *testing.T) {
	store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 4})
	store.AddAccount(&auth.Account{DBID: 3800, UpstreamType: auth.UpstreamAntigravity, AccessToken: "test-token", AntigravityProjectID: "test-project", Models: []string{"gemini-4-carbon-low", "gemini-4-carbon-medium", "gemini-4-carbon-high"}, HealthTier: auth.HealthTierHealthy, Status: auth.StatusReady})
	handler := NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil)
	for _, channel := range []string{database.UpstreamChannelAntigravity, database.UpstreamChannelAuto} {
		for _, scope := range []struct {
			allow []string
			want  []string
		}{
			{nil, []string{"low", "medium", "high"}},
			{[]string{"gemini-4-carbon-low"}, []string{"low"}},
			{[]string{"gemini-4-carbon-high"}, []string{"high"}},
		} {
			row := &database.APIKeyRow{ID: 3800, Limits: database.APIKeyLimits{UpstreamChannel: channel, ModelAllow: scope.allow}}
			for _, url := range []string{"/v1/models", "/v1/models?client_version=0.153.0"} {
				recorder := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(recorder)
				c.Request = httptest.NewRequest(http.MethodGet, url, nil)
				c.Set(contextAPIKeyRow, row)
				handler.listModelsOrManifest(c)
				if recorder.Code != 200 {
					t.Fatalf("%s: %d %s", url, recorder.Code, recorder.Body.String())
				}
				var payload struct {
					Data   []api.Model               `json:"data"`
					Models []scopedCodexManifestItem `json:"models"`
				}
				if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
					t.Fatal(err)
				}
				var id, defaultLevel string
				var levels []api.ModelReasoningLevel
				if url == "/v1/models" {
					if len(payload.Data) != 1 {
						t.Fatalf("duplicate ordinary choices: %s", recorder.Body.String())
					}
					id, defaultLevel, levels = payload.Data[0].ID, payload.Data[0].DefaultReasoningLevel, payload.Data[0].SupportedReasoningLevels
				} else {
					if len(payload.Models) != 1 {
						t.Fatalf("duplicate native choices: %s", recorder.Body.String())
					}
					id, defaultLevel, levels = payload.Models[0].Slug, payload.Models[0].DefaultReasoningLevel, payload.Models[0].SupportedReasoningLevels
				}
				var actual []string
				for _, level := range levels {
					actual = append(actual, level.Effort)
				}
				if id != "gemini-4-carbon" || defaultLevel != scope.want[len(scope.want)-1] || !reflect.DeepEqual(actual, scope.want) {
					t.Fatalf("%s: id=%s default=%s efforts=%v", url, id, defaultLevel, actual)
				}
			}
		}
	}
}

func TestAntigravityModelChoicesKeepUnrelatedModels(t *testing.T) {
	models := []api.Model{{ID: "gemini-3.8-flash-high"}, {ID: "gemini-3.8-flash-low"}, {ID: "gemini-3.8-flash-medium"}, {ID: "gemini-3.8-flash-lite"}, {ID: "gemini-Future-high"}, {ID: "gpt-oss-120b-medium"}}
	choices := collapseAntigravityModelChoices(models)
	var ids []string
	for _, choice := range choices {
		ids = append(ids, choice.ID)
	}
	if !reflect.DeepEqual(ids, []string{"gemini-3.8-flash", "gemini-3.8-flash-lite", "gemini-Future-high", "gpt-oss-120b-medium"}) {
		t.Fatalf("incorrect grouping: %v", ids)
	}
	if models[0].ID != "gemini-3.8-flash-high" {
		t.Fatal("advertising changed routing catalog")
	}
}

func TestScopedAntigravityChoicesRequireAnAntigravitySource(t *testing.T) {
	const base = "gemini-3.8-flash"
	const fixed = base + "-high"
	for _, tc := range []struct {
		name    string
		records map[string]*scopedModelRecord
		wantID  string
	}{
		{"relay fixed ID alone", map[string]*scopedModelRecord{fixed: {backing: modelBackingRelay}}, fixed},
		{"shared tier", map[string]*scopedModelRecord{fixed: {backing: modelBackingAntigravity | modelBackingRelay}}, base},
		{"shared logical ID", map[string]*scopedModelRecord{fixed: {backing: modelBackingAntigravity}, base: {backing: modelBackingRelay}}, base},
		{"wildcard relay", map[string]*scopedModelRecord{fixed: {backing: modelBackingAntigravity, mixedReasoningRoutes: true}}, base},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var models []api.Model
			for id := range tc.records {
				models = append(models, api.Model{ID: id})
			}
			got := collapseScopedAntigravityModelChoices(models, tc.records)
			if len(got) != 1 || got[0].ID != tc.wantID || len(got[0].SupportedReasoningLevels) > 0 || got[0].DefaultReasoningLevel != "" {
				t.Fatalf("unexpected public model capabilities: %+v", got)
			}
		})
	}
	// Only one suffix belongs to Antigravity. The relay's separate public
	// model must stay listed after the shorter synthesized base.
	records := map[string]*scopedModelRecord{
		fixed:         {backing: modelBackingRelay},
		base + "-low": {backing: modelBackingAntigravity},
	}
	choices := collapseScopedAntigravityModelChoices([]api.Model{{ID: fixed}, {ID: base + "-low"}}, records)
	if len(choices) != 2 || choices[0].ID != base || choices[1].ID != fixed {
		t.Fatalf("unexpected model IDs or order: %+v", choices)
	}
}

func TestScopedAntigravityChoicesRespectRedirectsAndKeyLimits(t *testing.T) {
	const base = "gemini-3.8-flash"
	for _, tc := range []struct {
		name        string
		override    bool
		visible     []string
		wantLevels  []string
		wantDefault string
	}{
		{"optional redirect", false, []string{"low", "high"}, []string{"low", "high"}, "high"},
		{"forced redirect", true, []string{"low", "high"}, []string{"high"}, "high"},
		{"optional redirect denied by key", false, []string{"low"}, []string{"low"}, ""},
		{"forced redirect denied by key", true, []string{"low"}, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withAntigravityRedirects(t, auth.AntigravitySettings{
				ModelRedirects:          map[string]string{base: base + "-high"},
				RedirectOverridesEffort: tc.override,
			})
			records := make(map[string]*scopedModelRecord)
			var models []api.Model
			for _, level := range tc.visible {
				id := base + "-" + level
				records[id] = &scopedModelRecord{backing: modelBackingAntigravity}
				models = append(models, api.Model{ID: id})
			}
			got := collapseScopedAntigravityModelChoices(models, records)
			if len(got) != 1 || got[0].ID != base {
				t.Fatalf("unexpected model list: %+v", got)
			}
			var levels []string
			for _, level := range got[0].SupportedReasoningLevels {
				levels = append(levels, level.Effort)
			}
			if !reflect.DeepEqual(levels, tc.wantLevels) || got[0].DefaultReasoningLevel != tc.wantDefault {
				t.Fatalf("efforts = %v, default = %q", levels, got[0].DefaultReasoningLevel)
			}
		})
	}
}

func TestAntigravityOrdinaryListAggregatesTiersWithinTheKeyScope(t *testing.T) {
	const base = "gemini-4-carbon"
	store := auth.NewStore(nil, nil, nil)
	t.Cleanup(store.Stop)
	for i, tier := range []string{"low", "high"} {
		store.AddAccount(&auth.Account{DBID: int64(i + 1), UpstreamType: auth.UpstreamAntigravity, AccessToken: "test-token",
			AntigravityProjectID: "test-project", Models: []string{base + "-" + tier}, GroupIDs: []int64{10}})
	}
	store.AddAccount(&auth.Account{DBID: 3, UpstreamType: auth.UpstreamOpenAIResponses, BaseURL: "https://relay.example/v1", APIKey: "test-key",
		Models: []string{base + "-high"}, GroupIDs: []int64{20}})
	handler := NewHandler(store, nil, nil, nil)
	for i, tc := range []struct {
		name    string
		groups  []int64
		wantID  string
		wantOpt []string
	}{
		{"different accounts serve different tiers", []int64{10}, base, []string{"low", "high"}},
		{"same tier can go to unobserved relay", []int64{10, 20}, base, nil},
		{"relay alone has fixed model", []int64{20}, base + "-high", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := &database.APIKeyRow{ID: int64(i + 1), AllowedGroupIDs: tc.groups}
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
			c.Set(contextAPIKeyRow, row)
			handler.listModelsOrManifest(c)
			var response api.ModelList
			if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if recorder.Code != http.StatusOK || len(response.Data) != 1 || response.Data[0].ID != tc.wantID {
				t.Fatalf("unexpected list: %s", recorder.Body.String())
			}
			var got []string
			for _, item := range response.Data[0].SupportedReasoningLevels {
				got = append(got, item.Effort)
			}
			if !reflect.DeepEqual(got, tc.wantOpt) {
				t.Fatalf("efforts = %v, want %v", got, tc.wantOpt)
			}
		})
	}
}

func TestAntigravityPublishedChoicesExcludeInternalAndDuplicateBackings(t *testing.T) {
	raw := []string{"chat_20706", "chat_23310", "tab_flash_lite_preview", "tab_jump_flash_lite_preview", "gemini-3.6-flash-tiered", "gemini-3.6-flash-low", "gemini-3.6-flash-medium", "gemini-3.6-flash-high", "gemini-3.8-flash-tiered", "gemini-4-carbon-low", "gemini-4-carbon-medium", "gemini-3.1-flash-lite", "gemini-2.5-flash", "gemini-2.5-flash-lite", "gemini-2.5-flash-thinking", "gemini-Future-V4", "gemini-2.5-pro"}
	var records []api.Model
	for _, id := range AntigravityPublishedModelIDs(raw) {
		records = append(records, api.Model{ID: id})
	}
	got := map[string]bool{}
	for _, model := range collapseAntigravityModelChoices(records) {
		got[model.ID] = true
	}
	want := map[string]bool{"gemini-4-carbon": true, "gemini-Future-V4": true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("chat catalog = %v, want %v", got, want)
	}
}
