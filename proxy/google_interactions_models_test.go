package proxy

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/codex2api/auth"
	"github.com/codex2api/cache"
	"github.com/codex2api/config"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func googleInteractionsCatalogTestAccount(models ...string) *auth.Account {
	return &auth.Account{DBID: 7662, UpstreamType: auth.UpstreamAntigravity, APIKey: "test", Models: models, Status: auth.StatusReady, HealthTier: auth.HealthTierHealthy}
}

func TestGoogleInteractionsCatalogAndGate(t *testing.T) {
	t.Setenv(auth.AntigravityExperimentalInteractionsEnv, "")
	account := googleInteractionsCatalogTestAccount()
	store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 2})
	t.Cleanup(store.Stop)
	store.AddAccount(account)
	h := NewHandler(store, nil, nil, nil)
	row := &database.APIKeyRow{ID: 76, Limits: database.APIKeyLimits{UpstreamChannel: database.UpstreamChannelAntigravity}}
	if got := listScopedModelsForTest(t, h, row); len(got) > 0 || h.modelSupportedByAccountMapping("gemini-4-hydrogen") || antigravityChannelAccountFilter("gemini-4-hydrogen-high")(account) {
		t.Fatalf("disabled API-key account entered catalog or scheduling: %+v", got)
	}
	t.Setenv(auth.AntigravityExperimentalInteractionsEnv, "true")
	if native := h.scopedGeminiEntries(t.Context(), row); len(native) != 0 {
		t.Fatalf("API-key models leaked into the OAuth-only native Gemini catalog: %v", native)
	}
	var names []string
	for _, m := range listScopedModelsForTest(t, h, row) {
		names = append(names, m.ID)
	}
	if len(names) != len(auth.AntigravityAPIKeyDefaultModelIDs()) {
		t.Fatalf("default catalog=%v", names)
	}
	for _, id := range auth.AntigravityAPIKeyDefaultModelIDs() {
		if !slices.Contains(names, id) || !antigravityChannelAccountFilter(id)(account) {
			t.Fatalf("default public model %q unavailable: %v", id, names)
		}
	}
	if _, _, err := googleInteractionsModel(account, "gemini-2.5-flash", nil); err == nil {
		t.Fatal("executor bypassed the default account catalog")
	}
	if antigravityChannelAccountFilter("gemini-2.5-flash")(account) || antigravityChannelAccountFilter("gpt-oss-120b-medium")(account) {
		t.Fatal("missing declarations expanded the default catalog")
	}
	row.Limits.ModelAllow = []string{"gemini-4-hydrogen-low"}
	models := h.scopedModelChoices(nil, t.Context(), row)
	if len(models) != 1 || models[0].ID != "gemini-4-hydrogen" || len(models[0].SupportedReasoningLevels) != 1 || models[0].SupportedReasoningLevels[0].Effort != "low" {
		t.Fatalf("key-scoped tier leaked: %+v", models)
	}
}

func TestGoogleInteractionsLegacyCatalog(t *testing.T) {
	items := []string{"gemini-3.8-flash-tiered", "gemini-pro-agent", "gemini-4-hydrogen-low", "models/gemini-2.5-pro", "gemini-2.5-pro", "gpt-oss-120b-medium", "claude-opus-5-5-high", "gemini-4-hydrogen-tiered-high", "gemini-4-hydrogen-sonar", "gemini-4-disabled", "gemini-4-carbon-xhigh", "gemini-3.8-flash-tts", "gemini-4-image", "gemini-embedding-001", "gemini-internal", "gemini-3.8-live"}
	want := []string{"gemini-2.5-pro", "gemini-3.1-pro-high", "gemini-3.8-flash", "gemini-4-hydrogen-low"}
	if got := GoogleInteractionsModelIDs(items); !slices.Equal(got, want) {
		t.Fatalf("normalized catalog=%v want=%v", got, want)
	}
	want = []string{"gemini-2.5-pro", "gemini-3.1-pro-high", "gemini-3.8-flash-low", "gemini-3.8-flash-medium", "gemini-3.8-flash-high", "gemini-4-hydrogen-low"}
	if got := GoogleInteractionsPublicModelIDs(items); !slices.Equal(got, want) {
		t.Fatalf("published catalog=%v want=%v", got, want)
	}
	if len(GoogleInteractionsPublicModelIDs(nil)) != 0 || len(antigravityPublicModelsForAccount(googleInteractionsCatalogTestAccount("claude-3-haiku"))) != 0 {
		t.Fatal("invalid/empty declarations fell back to defaults")
	}
	account := googleInteractionsCatalogTestAccount(items...)
	for _, id := range want {
		if _, ok := antigravityResolvePublicModelForAccount(account, id); !ok {
			t.Errorf("published %q is not available", id)
		}
	}
	for _, id := range []string{"gemini-3.8-flash-tiered", "gemini-pro-agent", "gemini-4-hydrogen-high", "gemini-3.1-pro-low", "claude-opus-5-5-high", "gpt-oss-120b-medium"} {
		if _, ok := antigravityResolvePublicModelForAccount(account, id); ok {
			t.Errorf("undeclared or private model %q admitted", id)
		}
	}
}

func TestGoogleInteractionsModelResolution(t *testing.T) {
	account := googleInteractionsCatalogTestAccount("gemini-3.8-flash-tiered", "gemini-3.1-pro-high", "gemini-4-hydrogen", "gemini-4-carbon-low", "gemini-2.5-pro", "gemini-3.5-flash-lite", "gemini-public")
	account.ModelMapping = `{"fast":"gemini-4-hydrogen-low","broken":"gemini-4-carbon-high","gemini-testing-*":"gemini-3.8-flash","cloud":"gemini-pro-agent","gpt-oss-120b-medium":"gemini-4-hydrogen","claude-4":"gemini-4-hydrogen"}`
	for _, tc := range []struct{ model, effort, wire, level string }{
		{"gemini-3.8-flash", "high", "gemini-3.8-flash", "high"},
		{"gemini-3.1-pro-high", "low", "gemini-3.1-pro-preview", "high"},
		{"gemini-4-hydrogen", "xhigh", "gemini-4-hydrogen", "xhigh"},
		{"gemini-4-carbon-low", "high", "gemini-4-carbon", "low"},
		{"gemini-2.5-pro", "", "gemini-2.5-pro", ""},
		{"gemini-3.5-flash-lite", "minimal", "gemini-3.5-flash-lite", "minimal"},
		{"gemini-public", "", "gemini-public", ""},
		{"fast", "high", "gemini-4-hydrogen", "low"},
		{"gemini-testing-x", "low", "gemini-3.8-flash", "low"},
	} {
		wire, level, err := googleInteractionsModel(account, tc.model, []byte(`{"reasoning":{"effort":"`+tc.effort+`"}}`))
		if err != nil || wire != tc.wire || level != tc.level {
			t.Errorf("%s/%s = %s/%s err=%v want %s/%s", tc.model, tc.effort, wire, level, err, tc.wire, tc.level)
		}
	}
	models := antigravityPublicModelsForAccount(account)
	if !slices.Contains(models, "fast") || slices.Contains(models, "gemini-testing-*") {
		t.Fatalf("mapping aliases=%v", models)
	}
	for _, model := range []string{"gemini-4-carbon-high", "gemini-4-neon", "gemini-pro-agent", "broken", "cloud", "gpt-oss-120b-medium", "claude-4"} {
		_, _, err := googleInteractionsModel(account, model, nil)
		var invalid *Error
		if !errors.As(err, &invalid) || invalid.HTTPStatus != 400 || slices.Contains(models, model) {
			t.Errorf("restricted %q leaked: %v, %v", model, err, models)
		}
	}
}

func TestGoogleInteractionsCooldownUsesMappedPublicID(t *testing.T) {
	t.Setenv(auth.AntigravityExperimentalInteractionsEnv, "true")
	memory := cache.NewMemory(8)
	t.Cleanup(func() { memory.Close() })
	writer := auth.NewStore(nil, memory, &database.SystemSettings{MaxConcurrency: 1})
	reader := auth.NewStore(nil, memory, &database.SystemSettings{MaxConcurrency: 1})
	t.Cleanup(writer.Stop)
	t.Cleanup(reader.Stop)
	h := NewHandler(reader, nil, nil, nil)
	local := googleInteractionsCatalogTestAccount("gemini-3.8-flash", "gemini-4-carbon")
	local.ModelMapping = `{"fast":"gemini-3.8-flash"}`
	writer.AddAccount(local)
	applyAntigravityCooldown(writer, local, 429, []byte(antigravityReasonOnlyRateLimitBody), nil, "fast")
	if !local.IsModelRateLimited("gemini-3.8-flash") || local.IsModelRateLimited("gemini-3.8-flash-tiered") {
		t.Fatal("cooldown written against Cloud Code backing")
	}
	for _, channel := range []string{database.UpstreamChannelAuto, database.UpstreamChannelAntigravity} {
		remote := googleInteractionsCatalogTestAccount("gemini-3.8-flash", "gemini-4-carbon")
		remote.ModelMapping = local.ModelMapping
		check := func(model string) bool {
			return h.withRequestModelCooldownFilter(newChannelTestGin(channel), t.Context(), model, nil)(remote)
		}
		if check("gemini-3.8-flash-high") || !remote.IsModelRateLimited("gemini-3.8-flash") || !check("gemini-4-carbon-low") {
			t.Fatalf("channel %q ignored shared upstream cooldown or blocked unrelated model", channel)
		}
	}
}

func TestGoogleInteractionsChatRejectsDeniedTierBeforeDispatch(t *testing.T) {
	t.Setenv(auth.AntigravityExperimentalInteractionsEnv, "true")
	store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 1})
	t.Cleanup(store.Stop)
	store.AddAccount(googleInteractionsCatalogTestAccount("gemini-4-hydrogen"))
	h := NewHandler(store, nil, nil, nil)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("denied model reached the upstream")
		w.WriteHeader(400)
	}))
	t.Cleanup(upstream.Close)
	previous := antigravityInteractionsEndpoint
	antigravityInteractionsEndpoint = upstream.URL
	t.Cleanup(func() { antigravityInteractionsEndpoint = previous })
	for _, channel := range []string{database.UpstreamChannelAuto, database.UpstreamChannelAntigravity} {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Set(contextAPIKeyRow, &database.APIKeyRow{ID: 123, Limits: database.APIKeyLimits{UpstreamChannel: channel, ModelDeny: []string{"gemini-4-hydrogen-xhigh"}}})
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"gemini-4-hydrogen","reasoning_effort":"xhigh","messages":[{"role":"user","content":"hello"}]}`))
		h.ChatCompletions(c)
		if recorder.Code != http.StatusForbidden {
			t.Fatalf("channel=%q status=%d body=%s", channel, recorder.Code, recorder.Body)
		}
	}
}

func TestGoogleInteractionsChatMixedPoolPreservesBareRelay(t *testing.T) {
	t.Setenv(auth.AntigravityExperimentalInteractionsEnv, "true")
	const base = "gemini-4-hydrogen"
	serveGoogleInteractions(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("denied Gemini tier reached Interactions through a bare relay name")
		w.WriteHeader(http.StatusBadRequest)
	})
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := readUpstreamRequestBody(r)
		if model := gjson.GetBytes(raw, "model").String(); model != base {
			t.Errorf("relay model=%q want bare %q", model, base)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: response.output_text.delta\ndata: "+`{"type":"response.output_text.delta","delta":"relay-ok","output_index":0,"content_index":0}`+"\n\n")
		_, _ = io.WriteString(w, "event: response.completed\ndata: "+`{"type":"response.completed","response":{"id":"resp_relay","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"relay-ok"}]}],"usage":{"input_tokens":2,"output_tokens":1,"total_tokens":3}}}`+"\n\n")
	}))
	t.Cleanup(relay.Close)
	store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 1})
	t.Cleanup(store.Stop)
	google := googleInteractionsCatalogTestAccount(base)
	google.SchedulerPriority = 100
	store.AddAccount(google)
	ordinary := &auth.Account{DBID: 7663, UpstreamType: auth.UpstreamOpenAIResponses, BaseURL: relay.URL + "/v1", APIKey: "relay-test", Models: []string{base}, Status: auth.StatusReady, HealthTier: auth.HealthTierHealthy}
	store.AddAccount(ordinary)
	h := NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	row := &database.APIKeyRow{ID: 7664, Limits: database.APIKeyLimits{ModelDeny: []string{base + "-xhigh"}}}
	c.Set(contextAPIKeyRow, row)
	c.Set(contextAPIKeyID, row.ID)
	body := `{"model":"` + base + `","reasoning_effort":"xhigh","messages":[{"role":"user","content":"hi"}]}`
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	filter := googleInteractionsChatTierFilter(c, base, []byte(body), accountFilterForResponsesModel(base, false))
	if filter(google) || !filter(ordinary) {
		t.Fatal("mixed auto channel permissions were applied to the wrong provider")
	}
	h.ChatCompletions(c)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "relay-ok") {
		t.Fatalf("bare relay failed: HTTP %d %s", rec.Code, rec.Body)
	}
}
