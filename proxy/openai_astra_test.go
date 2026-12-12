package proxy

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/config"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
)

func TestAstraModelControls(t *testing.T) {
	for _, name := range []string{"gpt-6.3-astra", " GPT-6.3-ASTRA-2026-12-11 ", "gpt-6.3-astra-openai-compact"} {
		if !isGPT63AstraModel(name) {
			t.Errorf("unrecognized Astra model %q", name)
		}
	}
	for _, name := range []string{"gpt-6-astra", "gpt-6.3", "gpt-6.3-astra-preview", "gpt-6.3-astra-2026-02-30", "custom-astra"} {
		raw := []byte(`{"model":"` + name + `","temperature":0.7,"service_tier":"ultrafast","reasoning":{"effort":"none"}}`)
		if _, got, err := prepareOpenAIModelControls(context.Background(), raw); err != nil || !bytes.Equal(got, raw) {
			t.Errorf("non-Astra model %s changed: %s %v", name, got, err)
		}
	}
	for _, fields := range []string{
		`"reasoning":{"effort":"NONE"}`, `"reasoning_effort":"minimal"`, `"output_config":{"effort":"minimal"}`,
		`"reasoning":{"effort":"ultra"}`, `"reasoning":{"effort":"persistent"}`, `"service_tier":"ultrafast"`,
		`"reasoning":{"effort":"max","experimental":{"persistent":{"deadline":"24h"}}}`,
		`"input":[{"type":"configuration_update","reasoning":{"effort":"none"}},{"type":"configuration_update","reasoning":{}}]`,
	} {
		raw := []byte(`{"model":"gpt-6.3-astra-2026-12-11",` + fields + `}`)
		_, _, err := prepareOpenAIModelControls(context.Background(), raw)
		if err == nil || StatusCodeFromError(err) != 400 || isRetryableRequestError(err) {
			t.Errorf("expected non-retryable bad request for %s, got %v", fields, err)
		}
	}
	raw := []byte(`{"model":"gpt-6.3-astra","reasoning":{"effort":"disabled"},"input":"go"}`)
	if err := validateCodexRelayResponsesCompatibility(raw); err != nil {
		t.Fatalf("strict mode rejected CLI persistent: %v", err)
	}
	if err := validateCodexRelayResponsesCompatibility([]byte(`{"model":"gpt-6.3-astra","include":["message.output_text.logprobs"]}`)); err == nil {
		t.Fatal("strict mode silently removed a logprobs include")
	}
	for _, prepare := range []func([]byte) ([]byte, string){PrepareResponsesBody, PrepareResponsesWebSocketBody} {
		got, _ := prepare(raw)
		if gjson.GetBytes(got, "reasoning.effort").String() != "disabled" {
			t.Fatalf("lost CLI marker: %s", got)
		}
	}
	for model, want := range map[string]string{
		"gpt-5.5-2026-08-01": "xhigh", "gpt-5.4-mini-openai-compact": "xhigh", "gpt-5.6": "max",
		"gpt-5.5-custom": "max", "vendor-v4": "max", "gpt-6.3-astra": "max", "grok-4.7": "xhigh",
	} {
		if got := normalizeReasoningEffortForModel("max", model); got != want {
			t.Errorf("model %q max normalized to %q, want %q", model, got, want)
		}
	}
}

func TestAstraActiveReasoningModeAndTrace(t *testing.T) {
	for _, tc := range []struct{ fields, want string }{
		{`"reasoning":{"effort":"disabled"}`, "persistent"},
		{`"reasoning":{"experimental":{"persistent":{"deadline":"24h"},"other":true}}`, "persistent"},
		{`"reasoning":{"effort":"high"},"input":[{"type":"configuration_update","reasoning":{"effort":"disabled"}},{"type":"configuration_update","reasoning":{"effort":"unknown"}}]`, "persistent"},
		{`"input":[{"type":"configuration_update","reasoning":{"effort":"minimal"}},{"type":"configuration_update","reasoning":{"effort":"low"}}]`, "low"},
		{`"input":[{"type":"configuration_update","reasoning":{"effort":"disabled"}},{"type":"configuration_update","reasoning":{"effort":"max"}}]`, "max"},
		{`"reasoning":{"effort":"high"},"input":[{"type":"message","reasoning":{"effort":"disabled"}}]`, "high"},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		attachUpstreamTrace(c, nil)
		body := []byte(`{"model":"gpt-6.3-astra",` + tc.fields + `}`)
		ctx, got, err := prepareOpenAIModelControls(c.Request.Context(), body)
		if err != nil || !bytes.Equal(body, got) {
			t.Fatalf("history changed: %s %v", got, err)
		}
		beginUpstreamTrace(ctx, &auth.Account{DBID: 42}, "", true)
		input := &database.UsageLogInput{AccountID: 42}
		populateUpstreamTrace(c, input)
		if input.ReasoningEffort != tc.want {
			t.Errorf("%s usage=%q want %q", tc.fields, input.ReasoningEffort, tc.want)
		}
	}
}

func TestAstraPayloadRuleUltrafast(t *testing.T) {
	withPayloadRules(t, `{"override":[{"params":{"service_tier":"ultrafast","reasoning.effort":"high"}}]}`)
	for _, tier := range []string{"", "priority", "ultrafast"} {
		body := []byte(`{"model":"gpt-6.3-astra"}`)
		if tier != "" {
			body = []byte(`{"model":"gpt-6.3-astra","service_tier":"` + tier + `"}`)
		}
		got := ApplyPayloadRulesToBody(body, "gpt-6.3-astra", nil, nil)
		if extractServiceTier(got) != tier || EffectiveRequestedServiceTier(body, "gpt-6.3-astra", nil, nil) != tier || gjson.GetBytes(got, "reasoning.effort").String() != "high" {
			t.Fatalf("wrong outbound/billing tier for %q: %s", tier, got)
		}
	}
}

func TestAstraMappedRelayHTTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	seen := make(chan []byte, 8)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- readUpstreamRequestBody(r)
		if strings.HasSuffix(r.URL.Path, "/compact") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"resp_astra","object":"response.compaction","output":[{"type":"compaction_summary","summary":"ok"}]}`))
			return
		}
		writePinnedSuccessSSE(w)
	}))
	defer upstream.Close()
	store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 2, MaxRetries: 2})
	defer store.Stop()
	account := &auth.Account{DBID: 92, UpstreamType: auth.UpstreamOpenAIResponses, PlanType: "api", APIKey: "synthetic", BaseURL: upstream.URL, Models: []string{"gpt-6.3-astra"}, ModelMapping: `{"gpt-5.5":"gpt-6.3-astra"}`}
	store.AddAccount(account)
	h := NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil)
	for _, tc := range []struct {
		path                 string
		handler              func(*gin.Context)
		fields, effort, want string
	}{
		{"/v1/responses", h.Responses, `"input":"go","stream":true,"top_logprobs":3,"logprobs":true,"include":["message.output_text.logprobs","reasoning.encrypted_content"],"reasoning_effort":"%s"`, "disabled", "disabled"},
		{"/v1/responses/compact", h.ResponsesCompact, `"input":"go","reasoning_effort":"%s"`, "max", "max"},
		{"/v1/chat/completions", h.ChatCompletions, `"messages":[{"role":"user","content":"go"}],"reasoning_effort":"%s"`, "max", "max"},
		{"/v1/messages", h.Messages, `"max_tokens":60,"messages":[{"role":"user","content":"go"}],"output_config":{"effort":"%s"}`, "max", "max"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			for _, effort := range []string{"minimal", tc.effort} {
				body := `{"model":"gpt-5.5","temperature":0.7,"top_p":0.8,` + strings.Replace(tc.fields, "%s", effort, 1) + `}`
				recorder := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(recorder)
				c.Request = httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(body))
				c.Request.Header.Set("Content-Type", "application/json")
				tc.handler(c)
				if account.ActiveRequests.Load() != 0 {
					t.Fatal("account lease leaked")
				}
				if effort == "minimal" {
					if recorder.Code != 400 || len(seen) != 0 || !strings.Contains(recorder.Body.String(), "minimal") {
						t.Fatalf("invalid effort reached upstream or wrong error: %d %s calls=%d", recorder.Code, recorder.Body.String(), len(seen))
					}
					continue
				}
				if recorder.Code != 200 || len(seen) != 1 {
					t.Fatalf("mapped status=%d %s calls=%d", recorder.Code, recorder.Body.String(), len(seen))
				}
				got := <-seen
				if gjson.GetBytes(got, "model").String() != "gpt-6.3-astra" || gjson.GetBytes(got, "reasoning.effort").String() != tc.want {
					t.Fatalf("wrong model or effort: %s", got)
				}
				for _, key := range []string{"temperature", "top_p", "logprobs", "top_logprobs"} {
					if gjson.GetBytes(got, key).Exists() {
						t.Fatalf("sampling field %q survived: %s", key, got)
					}
				}
				if tc.path == "/v1/responses" && gjson.GetBytes(got, "include").Raw != `["reasoning.encrypted_content"]` {
					t.Fatalf("include=%s", got)
				}
			}
		})
	}
}

func TestAstraMappedRelayWebSocketBadRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 2})
	defer store.Stop()
	account := &auth.Account{DBID: 91, UpstreamType: auth.UpstreamOpenAIResponses, PlanType: "api", APIKey: "synthetic", BaseURL: "http://127.0.0.1:1", Models: []string{"gpt-6.3-astra"}, ModelMapping: `{"gpt-5.5":"gpt-6.3-astra"}`, ResponsesUpstreamTransport: auth.OpenAIResponsesTransportWebsocket}
	store.AddAccount(account)
	h := NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil)
	router := gin.New()
	h.RegisterRoutes(router)
	server := httptest.NewServer(router)
	defer server.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/v1/responses", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	for _, effort := range []string{"none", "minimal"} {
		if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"gpt-5.5","input":"go","reasoning":{"effort":"`+effort+`"}}`)); err != nil {
			t.Fatal(err)
		}
		_, frame, err := conn.ReadMessage()
		if err != nil || gjson.GetBytes(frame, "status").Int() != 400 || !strings.Contains(string(frame), effort) || account.ActiveRequests.Load() != 0 {
			t.Fatalf("websocket response=%s err=%v", frame, err)
		}
	}
}

func TestAstraNativeWebSocketStrictControls(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previous := WebsocketExecuteFunc
	t.Cleanup(func() { WebsocketExecuteFunc = previous })
	seen := make(chan []byte, 2)
	WebsocketExecuteFunc = func(_ context.Context, _ *auth.Account, body []byte, _, _, _ string, _ *DeviceProfileConfig, _ http.Header, _ string) (*http.Response, error) {
		seen <- bytes.Clone(body)
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(strictCompatibilitySSE))}, nil
	}
	store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 2})
	defer store.Stop()
	store.AddAccount(&auth.Account{DBID: 93, AccessToken: "synthetic", PlanType: "pro", Models: []string{astra63Model}})
	h := NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil)
	router := gin.New()
	h.RegisterRoutes(router)
	server := httptest.NewServer(router)
	defer server.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/v1/responses", http.Header{strictResponsesCompatibilityHeader: {"true"}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for _, effort := range []string{"none", "disabled"} {
		raw := `{"type":"response.create","model":"gpt-6.3-astra","input":"hello","reasoning":{"effort":"` + effort + `"}}`
		if err := conn.WriteMessage(websocket.TextMessage, []byte(raw)); err != nil {
			t.Fatal(err)
		}
		for {
			_, event, err := conn.ReadMessage()
			if err != nil {
				t.Fatal(err)
			}
			if effort == "none" {
				if gjson.GetBytes(event, "status").Int() != 400 || len(seen) != 0 {
					t.Fatalf("native WS validation failed: %s", event)
				}
				break
			}
			switch gjson.GetBytes(event, "type").String() {
			case "error", "response.failed":
				t.Fatalf("unexpected native WS validation error: %s", event)
			case "response.completed":
				if len(seen) != 1 || gjson.GetBytes(<-seen, "reasoning.effort").String() != "disabled" {
					t.Fatal("CLI persistent marker lost before WS transport")
				}
			default:
				continue
			}
			break
		}
	}
}

func TestAstraMessagesEffortAfterGlobalMapping(t *testing.T) {
	store := auth.NewStore(nil, nil, nil)
	defer store.Stop()
	store.SetCodexModelMapping(`{"gpt-5.5":"gpt-6.3-astra"}`)
	store.SetReasoningEffortModels(`[{"model":"gpt-5.5","effort":"low"}]`)
	h := NewHandler(store, nil, nil, nil)
	supported := []string{"gpt-5.5", "gpt-5.5(low)", astra63Model}
	for model, want := range map[string]string{"gpt-5.5": "max", "gpt-5.5(low)": "low"} {
		source := []byte(`{"model":"` + model + `","messages":[{"role":"user","content":"go"}],"output_config":{"effort":"max"}}`)
		var state anthropicCodexTranslation
		got, err := h.translateAnthropicMessagesToCodexOnce(nil, &state, source, supported)
		if err != nil || gjson.GetBytes(got, "reasoning.effort").String() != want || state.fixedEffort != (want == "low") {
			t.Fatalf("source model %s, wanted %s, got %s, err=%v", model, want, got, err)
		}
	}
}
