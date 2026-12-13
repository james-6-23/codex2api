package proxy

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/codex2api/auth"
	"github.com/codex2api/config"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const googleInteractionsOK = `{"status":"completed","steps":[{"type":"model_output","content":[{"type":"text","text":"answer"}]}],"usage":{"total_input_tokens":20,"total_output_tokens":3,"total_thought_tokens":2,"total_cached_tokens":4}}`

const googleInteractionsSSE = `data: {"event_type":"interaction.created","interaction":{"status":"in_progress"}}

data: {"event_type":"step.start","index":0,"step":{"type":"model_output"}}

data: {"event_type":"step.delta","index":0,"delta":{"type":"text","text":"answer"}}

data: {"event_type":"step.stop","index":0}

data: {"event_type":"interaction.completed","interaction":{"status":"completed","usage":{"total_input_tokens":20,"total_output_tokens":3,"total_thought_tokens":2,"total_cached_tokens":4}}}

`

func serveGoogleInteractions(t *testing.T, fn http.HandlerFunc) {
	t.Helper()
	server := httptest.NewServer(fn)
	previous := antigravityInteractionsEndpoint
	antigravityInteractionsEndpoint = server.URL + googleInteractionsPath
	t.Cleanup(func() {
		server.Close()
		antigravityInteractionsEndpoint = previous
	})
}

func googleInteractionsHTTPAccount() *auth.Account {
	return &auth.Account{DBID: 284, UpstreamType: auth.UpstreamAntigravity, APIKey: "google-test-key",
		Models: []string{"gemini-3.8-flash"}, Status: auth.StatusReady, HealthTier: auth.HealthTierHealthy}
}

func TestGoogleInteractionsPublicHandlers(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv(auth.AntigravityExperimentalInteractionsEnv, "true")
	var sent atomic.Int32
	serveGoogleInteractions(t, func(w http.ResponseWriter, r *http.Request) {
		sent.Add(1)
		req := gjson.ParseBytes(readUpstreamRequestBody(r))
		if r.URL.RequestURI() != googleInteractionsPath || r.Method != http.MethodPost || r.Header.Get("x-goog-api-key") != "google-test-key" ||
			r.Header.Get("Authorization") != "" || r.Header.Get("x-goog-user-project") != "" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("incorrect Gemini request route or credentials")
		}
		if req.Get("model").String() != "gemini-3.8-flash" || req.Get("store").Type != gjson.False ||
			req.Get("input.0.type").String() != "user_input" || req.Get("input.0.content.0.text").String() != "hi" ||
			req.Get("generation_config.thinking_level").String() != "low" || req.Get("generation_config.max_output_tokens").Int() != 100 ||
			req.Get("generation_config.temperature").Float() != 0.4 || req.Get("tools").Exists() || strings.Contains(req.Raw, "private") {
			t.Errorf("unexpected Google payload %s", req.Raw)
		}
		w.Header().Set("X-Goog-Api-Key", "google-test-key")
		if req.Get("stream").Bool() {
			if r.Header.Get("Accept") != "text/event-stream" {
				t.Error("expected SSE Accept header")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, googleInteractionsSSE)
		} else {
			if r.Header.Get("Accept") != "application/json" {
				t.Error("expected JSON Accept header")
			}
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, googleInteractionsOK)
		}
	})
	store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 4})
	t.Cleanup(store.Stop)
	store.AddAccount(googleInteractionsHTTPAccount())
	h := NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil)
	for _, tc := range []struct {
		path, fields, text, usage, terminal string
		handle                              gin.HandlerFunc
	}{
		{"responses", `"input":"hi","max_output_tokens":100,"reasoning":{"effort":"low"},"metadata":{"note":"private"},"continuation_token":"private"`, "output.0.content.0.text", "usage.output_tokens", "response.completed", h.Responses},
		{"chat/completions", `"messages":[{"role":"user","content":"hi"}],"max_completion_tokens":100,"reasoning_effort":"low"`, "choices.0.message.content", "usage.completion_tokens", "[DONE]", h.ChatCompletions},
		{"messages", `"messages":[{"role":"user","content":"hi"}],"max_tokens":100,"output_config":{"effort":"low"}`, "content.0.text", "usage.output_tokens", "message_stop", h.Messages},
	} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%t", tc.path, stream), func(t *testing.T) {
				before := sent.Load()
				body := fmt.Sprintf(`{"model":"gemini-3.8-flash","temperature":0.4,"stream":%t,%s}`, stream, tc.fields)
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/"+tc.path, strings.NewReader(body))
				c.Request.Header.Set("Content-Type", "application/json")
				c.Request.Header.Set("Authorization", "Bearer private-downstream-key")
				row := &database.APIKeyRow{ID: 284, Limits: database.APIKeyLimits{UpstreamChannel: database.UpstreamChannelAntigravity}}
				c.Set(contextAPIKeyRow, row)
				c.Set(contextAPIKeyID, row.ID)
				tc.handle(c)
				out := rec.Body.String()
				if rec.Code != 200 || sent.Load() != before+1 || strings.Contains(out, "event_type") || strings.Contains(out, "google-test-key") || rec.Header().Get("X-Goog-Api-Key") != "" {
					t.Fatalf("bad response HTTP %d calls=%d: %s", rec.Code, sent.Load()-before, out)
				}
				if stream {
					if !strings.Contains(out, tc.terminal) || !strings.Contains(out, "answer") || strings.Contains(out, "response.failed") {
						t.Fatalf("invalid downstream stream: %s", out)
					}
				} else if gjson.Get(out, tc.text).String() != "answer" || gjson.Get(out, tc.usage).Int() != 5 {
					t.Fatalf("wrong response text or usage: %s", out)
				}
			})
		}
	}
}

func TestGoogleInteractionsCheckpointAndProbe(t *testing.T) {
	var sent atomic.Int32
	serveGoogleInteractions(t, func(w http.ResponseWriter, r *http.Request) {
		sent.Add(1)
		req := gjson.ParseBytes(readUpstreamRequestBody(r))
		if req.Get("store").Type != gjson.False || strings.Contains(req.Raw, "untrusted") || req.Get("input.0.content.0.text").String() != "hi" {
			t.Errorf("bad stateless payload %s", req.Raw)
		}
		w.Header().Set("Content-Type", "application/json")
		if token := req.Get("continuation_token"); token.Exists() {
			if token.String() != "only-from-google" {
				t.Error("unrecognized checkpoint")
			}
			io.WriteString(w, googleInteractionsOK)
			return
		}
		io.WriteString(w, `{"status":"requires_continuation","continuation_token":"only-from-google","steps":[{"type":"model_output","content":[{"type":"text","text":"part " }]}],"usage":{"total_input_tokens":20,"total_output_tokens":1}}`)
	})
	for _, probe := range []bool{false, true} {
		exec := ExecuteAntigravityResponsesRequest
		want, count := "completed", int32(2)
		if probe {
			exec = ExecuteAntigravityProbe
			want, count = "failed", 1
		}
		before := sent.Load()
		resp, err := exec(t.Context(), googleInteractionsHTTPAccount(), "gemini-3.8-flash-low", []byte(`{"input":"hi","previous_interaction_id":"untrusted","continuation_token":"untrusted"}`), false, "")
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || sent.Load()-before != count || strings.Contains(string(raw), "only-from-google") || gjson.GetBytes(raw, "status").String() != want {
			t.Fatalf("probe=%t calls=%d err=%v body=%s", probe, sent.Load()-before, err, raw)
		}
		if !probe && (gjson.GetBytes(raw, "output_text").String() != "part answer" || gjson.GetBytes(raw, "usage.output_tokens").Int() != 6 || gjson.GetBytes(raw, "usage.input_tokens").Int() != 20) {
			t.Fatalf("wrong resumed text or usage: %s", raw)
		}
	}
}

func TestGoogleInteractionsTransportFailures(t *testing.T) {
	var sent atomic.Int32
	serveGoogleInteractions(t, func(w http.ResponseWriter, r *http.Request) {
		sent.Add(1)
		w.Header().Set("X-Private", "google-test-key")
		switch gjson.GetBytes(readUpstreamRequestBody(r), "input.0.content.0.text").String() {
		case "redirect":
			http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
		case "quota":
			w.Header().Set("Retry-After", "6")
			w.WriteHeader(429)
			io.WriteString(w, `[{"error":{"code":429,"message":"bad google-test-key","status":"RESOURCE_EXHAUSTED","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"RATE_LIMIT_EXCEEDED","metadata":{"consumer":"private"}},{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"4s"}]}}]`)
		case "html":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, googleInteractionsOK)
		default:
			t.Error("unexpected upstream request")
		}
	})
	for _, tc := range []struct {
		input  string
		status int
	}{
		{"redirect", 502}, {"quota", 429}, {"html", 502},
	} {
		resp, err := ExecuteAntigravityResponsesRequest(t.Context(), googleInteractionsHTTPAccount(), "gemini-3.8-flash-low", []byte(`{"input":"`+tc.input+`"}`), false, "")
		if err != nil {
			if tc.input != "html" || StatusCodeFromError(err) != tc.status {
				t.Fatal(err)
			}
			continue
		}
		raw, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != tc.status || resp.Header.Get("Location") != "" || resp.Header.Get("X-Private") != "" || strings.Contains(string(raw), "private") || strings.Contains(string(raw), "google-test-key") {
			t.Fatalf("HTTP %d, invalid sanitized response: %s", resp.StatusCode, raw)
		}
		if tc.status == 429 {
			quota, ok := parseAntigravityQuotaError(resp.StatusCode, raw)
			if resp.Header.Get("Retry-After") != "6" || !ok || !quota.HasRetryDelay || quota.Reason != "RATE_LIMIT_EXCEEDED" {
				t.Fatalf("lost quota details %s", raw)
			}
		}
	}
	_, err := ExecuteAntigravityResponsesRequest(t.Context(), googleInteractionsHTTPAccount(), "gemini-3.8-flash-low", []byte(`{"input":"hi","tools":[{"type":"image_generation"}]}`), false, "")
	if err == nil || StatusCodeFromError(err) != 400 || sent.Load() != 3 {
		t.Fatalf("invalid tool, redirect or unexpected network request: err=%v calls=%d", err, sent.Load())
	}
}

func TestGoogleInteractionsToolRoundTrip(t *testing.T) {
	t.Setenv(auth.AntigravityExperimentalInteractionsEnv, "true")
	resetResponseCacheForTest()
	t.Cleanup(resetResponseCacheForTest)
	var sent atomic.Int32
	serveGoogleInteractions(t, func(w http.ResponseWriter, r *http.Request) {
		req := gjson.ParseBytes(readUpstreamRequestBody(r))
		sent.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if req.Get("input.#").Int() == 1 {
			io.WriteString(w, `{"status":"requires_action","steps":[{"type":"function_call","id":"call_city","name":"lookup","arguments":{"city":"Paris"},"signature":"opaque-signature"}]}`)
			return
		}
		if req.Get("input.#.type").Raw != `["user_input","function_call","function_result"]` ||
			req.Get("input.1.signature").String() != "opaque-signature" ||
			req.Get("input.2.call_id").String() != "call_city" || req.Get("input.2.name").String() != "lookup" || req.Get("previous_response_id").Exists() {
			t.Errorf("incorrect replay %s", req.Raw)
		}
		io.WriteString(w, googleInteractionsOK)
	})
	store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 4})
	t.Cleanup(store.Stop)
	store.AddAccount(googleInteractionsHTTPAccount())
	h := NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil)
	session := t.Name() + antigravityRandomHex(6)
	invoke := func(owner int64, fields string, status int) gjson.Result {
		t.Helper()
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		raw := `{"model":"gemini-3.8-flash-low","tools":[{"type":"function","name":"lookup","parameters":{"type":"object"}}],` + fields + `}`
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(raw))
		c.Request.Header.Set("Session-Id", session)
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set(contextAPIKeyID, owner)
		c.Set(contextAPIKeyRow, &database.APIKeyRow{ID: owner, Limits: database.APIKeyLimits{UpstreamChannel: database.UpstreamChannelAntigravity}})
		h.Responses(c)
		if rec.Code != status || strings.Contains(rec.Body.String(), "opaque-signature") {
			t.Fatalf("unexpected HTTP %d: %s", rec.Code, rec.Body)
		}
		return gjson.Parse(rec.Body.String())
	}
	initial := invoke(284, `"input":"find a city"`, 200)
	if initial.Get("output.0.call_id").String() != "call_city" {
		t.Fatal(initial.Raw)
	}
	next := `"previous_response_id":"` + initial.Get("id").String() + `","input":[{"type":"function_call_output","call_id":"call_city","output":"Paris"}]`
	if got := invoke(284, next, 200); got.Get("output_text").String() != "answer" {
		t.Fatal(got.Raw)
	}
	invoke(285, next, 409)
	private := invoke(284, `"store":false,"input":"find a city"`, 200)
	if len(getResponseCache(responseCacheOwner(284), private.Get("id").String())) != 0 || sent.Load() != 3 {
		t.Fatal("context escaped its owner or storage policy")
	}
}
