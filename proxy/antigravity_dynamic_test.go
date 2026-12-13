package proxy

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/codex2api/auth"
	"github.com/codex2api/config"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const dynamicGemini = "gemini-5-future"

func dynamicAntigravityTestAccount(id int64, levels ...string) *auth.Account {
	a := &auth.Account{DBID: id, UpstreamType: auth.UpstreamAntigravity, AccessToken: "test", AntigravityProjectID: "test-project", Status: auth.StatusReady, HealthTier: auth.HealthTierHealthy}
	for _, level := range levels {
		model := dynamicGemini + "-" + level
		a.Models = append(a.Models, model)
		a.AntigravityQuota.CatalogModels = append(a.AntigravityQuota.CatalogModels, auth.AntigravityCatalogModel{ModelID: model, GroupDeclared: true, ThinkingLevel: level})
	}
	return a
}

func TestAntigravityDynamicSelection(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv(antigravityOAuthEndpointModeEnv, "")
	requests := make(chan string, 12)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		requests <- string(body)
		answer := `{"response":{"candidates":[{"content":{"parts":[{"text":"hello"}]},"finishReason":"STOP"}]}}`
		if strings.Contains(r.URL.Path, "streamGenerateContent") {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: "+answer+"\n\n")
		} else {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, answer)
		}
	}))
	defer server.Close()
	prev := antigravityOAuthEndpointBases
	antigravityOAuthEndpointBases = []string{server.URL}
	t.Cleanup(func() { antigravityOAuthEndpointBases = prev })
	store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 4})
	t.Cleanup(store.Stop)
	store.AddAccount(dynamicAntigravityTestAccount(121, "low", "high", "xhigh"))
	store.SetCodexModelMapping(`{"test-alias":"gemini-5-future-high"}`)
	h := NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil)
	const messages = `"messages":[{"role":"user","content":"hi"}]`
	for _, channel := range []string{database.UpstreamChannelAuto, database.UpstreamChannelAntigravity} {
		for _, tc := range []struct {
			name, path, model, fields, level string
			allow, deny                      []string
			status                           int
		}{
			{"responses_default", "responses", dynamicGemini, `"input":"hi"`, "high", nil, nil, 200},
			{"responses_menu_default", "responses", dynamicGemini, `"input":"hi"`, "low", []string{dynamicGemini + "-low"}, nil, 200},
			{"responses_effort", "responses", dynamicGemini, `"input":"hi","stream":true,"reasoning":{"effort":"xhigh"}`, "xhigh", []string{dynamicGemini}, nil, 200},
			{"fixed", "responses", dynamicGemini + "-low", `"input":"hi","reasoning":{"effort":"high"}`, "low", []string{dynamicGemini}, nil, 200},
			{"invalid", "responses", dynamicGemini, `"input":"hi","reasoning":{"effort":"medium"}`, "", nil, nil, 400},
			{"denied", "responses", dynamicGemini, `"input":"hi","reasoning":{"effort":"high"}`, "", nil, []string{dynamicGemini + "-high"}, 403},
			{"deny_base", "responses", dynamicGemini + "-high", `"input":"hi"`, "", nil, []string{dynamicGemini}, 403},
			{"chat", "chat/completions", dynamicGemini, messages + `,"reasoning_effort":"low"`, "low", nil, nil, 200},
			{"chat_bad", "chat/completions", dynamicGemini, messages + `,"reasoning_effort":"max"`, "", nil, nil, 400},
			{"messages", "messages", dynamicGemini, messages + `,"max_tokens":100,"output_config":{"effort":"xhigh"}`, "xhigh", nil, nil, 200},
			{"messages_denied", "messages", dynamicGemini, messages + `,"max_tokens":100,"output_config":{"effort":"high"}`, "", []string{dynamicGemini + "-low"}, nil, 403},
			{"native", "native", dynamicGemini, `"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"thinkingConfig":{"thinkingLevel":"LOW"}}`, "low", nil, nil, 200},
			{"native_fixed", "native", dynamicGemini + "-high", `"contents":[{"role":"user","parts":[{"text":"hi"}]}]`, "high", []string{dynamicGemini}, nil, 200},
			{"native_mixed_denied", "native", dynamicGemini, `"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"thinking_config":{"thinking_level":"HIGH"}}`, "", []string{dynamicGemini + "-low"}, nil, 403},
			{"mapped_denied", "responses", "test-alias", `"input":"hi"`, "", nil, []string{dynamicGemini}, 403},
			{"mapped_allowed", "responses", "test-alias", `"input":"hi"`, "high", []string{dynamicGemini}, nil, 200},
		} {
			if tc.model == "test-alias" && channel != database.UpstreamChannelAuto {
				continue // AG-only Responses deliberately ignores global aliases.
			}
			t.Run(channel+"/"+tc.name, func(t *testing.T) {
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				path := "/v1/" + tc.path
				raw := `{"model":"` + tc.model + `",` + tc.fields + `}`
				if tc.path == "native" {
					path = "/v1beta/models/" + tc.model + ":generateContent"
					c.Params = gin.Params{{Key: "action", Value: "/" + tc.model + ":generateContent"}}
					raw = "{" + tc.fields + "}"
				}
				c.Request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(raw))
				c.Request.Header.Set("Content-Type", "application/json")
				row := &database.APIKeyRow{ID: 121, Limits: database.APIKeyLimits{UpstreamChannel: channel, ModelAllow: tc.allow, ModelDeny: tc.deny}}
				c.Set(contextAPIKeyRow, row)
				c.Set(contextAPIKeyID, row.ID)
				switch tc.path {
				case "responses":
					h.Responses(c)
				case "chat/completions":
					h.ChatCompletions(c)
				case "messages":
					h.Messages(c)
				case "native":
					h.GeminiModelsAction(c)
				}
				var sent string
				select {
				case sent = <-requests:
				default:
				}
				if rec.Code != tc.status {
					t.Fatalf("HTTP %d want %d: %s", rec.Code, tc.status, rec.Body)
				}
				if tc.status != 200 {
					if sent != "" {
						t.Fatalf("blocked request reached upstream")
					}
					return
				}
				req := gjson.Parse(sent)
				if req.Get("model").String() != dynamicGemini+"-"+tc.level || req.Get("request.generationConfig.thinkingConfig.thinkingLevel").String() != strings.ToUpper(tc.level) {
					t.Fatalf("wrong model or thinking level: %s", sent)
				}
			})
		}
	}
}

func TestAntigravityDynamicCatalogIsolation(t *testing.T) {
	const low, high = dynamicGemini + "-low", dynamicGemini + "-high"
	for _, tc := range []struct {
		name        string
		allow, deny []string
		want, def   string
	}{
		{"all", nil, nil, `["low","high","xhigh"]`, "high"},
		{"allow base", []string{dynamicGemini}, nil, `["low","high","xhigh"]`, "high"},
		{"one tier", []string{low}, nil, `["low"]`, "low"},
		{"deny high", nil, []string{high}, `["low","xhigh"]`, "low"},
		{"deny base", nil, []string{dynamicGemini}, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := auth.NewStore(nil, nil, nil)
			t.Cleanup(store.Stop)
			a := dynamicAntigravityTestAccount(301, "low", "medium", "high")
			a.Models = []string{low, high} // the operator excluded medium
			store.AddAccount(a)
			store.AddAccount(dynamicAntigravityTestAccount(302, "high", "xhigh"))
			other := dynamicAntigravityTestAccount(303, "low", "medium")
			other.SetAllowedAPIKeyIDs([]int64{999})
			store.AddAccount(other)
			h := NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil)
			row := &database.APIKeyRow{ID: 301, Limits: database.APIKeyLimits{ModelAllow: tc.allow, ModelDeny: tc.deny}}
			for _, path := range []string{"/v1/models", "/v1/models?client_version=1.0"} {
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodGet, path, nil)
				c.Set(contextAPIKeyRow, row)
				h.listModelsOrManifest(c)
				if tc.want == "" {
					if strings.Contains(rec.Body.String(), dynamicGemini) {
						t.Fatalf("denied base leaked: %s", rec.Body)
					}
					continue
				}
				list, id := "data", "id"
				if path != "/v1/models" {
					list, id = "models", "slug"
				}
				models := gjson.GetBytes(rec.Body.Bytes(), list).Array()
				if len(models) != 1 || models[0].Get(id).String() != dynamicGemini || models[0].Get("supported_reasoning_levels.#.effort").Raw != tc.want || models[0].Get("default_reasoning_level").String() != tc.def {
					t.Fatalf("%s: %s", path, rec.Body)
				}
			}
		})
	}
}

func TestAntigravityDynamicConflictsKeepFixedIDs(t *testing.T) {
	for _, scenario := range []string{"two unproven singles", "real bare model", "relay exact model", "relay wildcard", "global wildcard", "internal tier", "unrelated key"} {
		t.Run(scenario, func(t *testing.T) {
			store := auth.NewStore(nil, nil, nil)
			t.Cleanup(store.Stop)
			a := dynamicAntigravityTestAccount(306, "low", "high")
			relay := &auth.Account{DBID: 307, UpstreamType: auth.UpstreamOpenAIResponses, BaseURL: "https://relay.example", APIKey: "test", Models: []string{"other"}}
			switch scenario {
			case "two unproven singles":
				a = dynamicAntigravityTestAccount(306, "low")
				store.AddAccount(dynamicAntigravityTestAccount(307, "high"))
			case "real bare model":
				store.AddAccount(&auth.Account{DBID: 307, UpstreamType: auth.UpstreamAntigravity, AccessToken: "test", AntigravityProjectID: "p", Models: []string{dynamicGemini}})
			case "relay exact model":
				relay.Models = []string{dynamicGemini}
				store.AddAccount(relay)
			case "relay wildcard":
				relay.ModelMapping = `{"gemini-5-*":"other"}`
				store.AddAccount(relay)
			case "global wildcard":
				store.SetCodexModelMapping(`{"gemini-5-*":"gpt-5.5"}`)
			case "internal tier":
				a.AntigravityQuota.InternalModelIDs = []string{dynamicGemini + "-high"}
			case "unrelated key":
				a.SetAllowedAPIKeyIDs([]int64{808})
				store.AddAccount(dynamicAntigravityTestAccount(307, "low"))
			}
			store.AddAccount(a)
			h := NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil)
			row := &database.APIKeyRow{ID: 306}
			list := listScopedModelsForTest(t, h, row)
			if _, _, ok := scopedModelByID(list, dynamicGemini+"-low"); !ok {
				t.Fatalf("lost fixed model: %+v", list)
			}
			if _, _, ok := scopedModelByID(list, dynamicGemini); ok != (scenario == "real bare model" || scenario == "relay exact model") {
				t.Fatalf("unexpected base: %+v", list)
			}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			c.Set(contextAPIKeyRow, row)
			if route, err := h.resolveAntigravityDynamicTier(c, dynamicGemini, "high", nil); route.base != "" || err != nil {
				t.Fatalf("unproven base was routed: %+v %v", route, err)
			}
		})
	}
}
