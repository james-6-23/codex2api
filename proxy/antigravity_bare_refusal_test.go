package proxy

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/config"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
)

const dshBrowserSentence = "The browser provides no implicit DOM, route, or screenshot context."
const dshBrowserSentenceRewritten = "The page provides no implicit markup, route, or capture context."

const antigravityBare429Body = `{"error":{"code":429,"message":"Resource has been exhausted (e.g. check quota).","status":"RESOURCE_EXHAUSTED"}}`

func TestAntigravityRewritesRefusedDSHBrowserSentence(t *testing.T) {
	for _, tc := range []struct {
		name, in, want string
	}{
		{
			name: "sentence alone carries no scaffolding marker",
			in:   dshBrowserSentence,
			want: dshBrowserSentenceRewritten,
		},
		{
			name: "inside surrounding instructions",
			in:   "Web surface rules.\n" + dshBrowserSentence + " Ask the user for a screenshot when needed.",
			want: "Web surface rules.\n" + dshBrowserSentenceRewritten + " Ask the user for a screenshot when needed.",
		},
		{
			name: "reflowed whitespace and case",
			in:   "the browser provides\nno implicit DOM,  route, or\tscreenshot context.",
			want: dshBrowserSentenceRewritten,
		},
		{
			name: "alongside a scaffolding marker",
			in:   "You are Claude Code, Anthropic's official CLI for Claude.\n" + dshBrowserSentence,
			want: officialAntigravityIdentity + "\n" + dshBrowserSentenceRewritten,
		},
		{
			name: "code sample stays intact",
			in:   "Example:\n```\n" + dshBrowserSentence + "\n```",
			want: "Example:\n```\n" + dshBrowserSentence + "\n```",
		},
		{
			name: "unrelated implicit DOM prose untouched",
			in:   "React keeps an implicit DOM diff.",
			want: "React keeps an implicit DOM diff.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := antigravityNormalizeAndObfuscateSystemInstruction(tc.in)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			if again := antigravityNormalizeAndObfuscateSystemInstruction(got); again != got {
				t.Fatalf("rewrite is not idempotent: %q -> %q", got, again)
			}
		})
	}
}

func TestAntigravityRefusedSentenceFragmentSkipsFenceScan(t *testing.T) {
	// A fragment of the sentence followed by many unclosable fence openers
	// used to reach the quadratic fence scan. Only a full sentence may now
	// trigger the masking pass, so this returns unchanged and fast.
	input := "implicit DOM\n" + strings.Repeat("~~~text\n", 50000)
	start := time.Now()
	got := antigravityNormalizeAndObfuscateSystemInstruction(input)
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("fragment input took %s, want a linear pass", elapsed)
	}
	if got != input {
		t.Fatal("fragment input must be returned unchanged")
	}
}

func TestAntigravityResponsesRequestRewritesDSHBrowserSentence(t *testing.T) {
	for _, mode := range []string{"system", "user"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv(antigravitySystemInstructionModeEnv, mode)
			raw := []byte(`{"model":"gemini-3.8-flash-low","instructions":"` + dshBrowserSentence + ` Reply only OK.","input":"hi"}`)
			payload, err := buildAntigravityResponsesTestPayload(t, raw)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(payload, "implicit DOM") || !strings.Contains(payload, dshBrowserSentenceRewritten) {
				t.Fatalf("upstream payload still carries the refused sentence: %s", payload)
			}
		})
	}
}

func buildAntigravityResponsesTestPayload(t *testing.T, raw []byte) (string, error) {
	t.Helper()
	var captured string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		captured = string(body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"response":{"candidates":[{"content":{"parts":[{"text":"OK"}]},"finishReason":"STOP"}]}}`)
	}))
	defer upstream.Close()
	previous := antigravityOAuthEndpointBases
	antigravityOAuthEndpointBases = []string{upstream.URL}
	defer func() { antigravityOAuthEndpointBases = previous }()
	account := &auth.Account{DBID: 97201, UpstreamType: auth.UpstreamAntigravity, AccessToken: "token", RefreshToken: "refresh", AntigravityProjectID: "project"}
	resp, err := ExecuteAntigravityResponsesRequest(t.Context(), account, "gemini-3.8-flash-low", raw, false, "")
	if err != nil {
		return "", err
	}
	_ = resp.Body.Close()
	return captured, nil
}

func TestIsAntigravityBareResourceExhausted(t *testing.T) {
	ag := &auth.Account{DBID: 1, UpstreamType: auth.UpstreamAntigravity, AccessToken: "t1"}
	withRetryAfter := &http.Response{Header: http.Header{"Retry-After": []string{"12"}}}
	for _, tc := range []struct {
		name    string
		account *auth.Account
		status  int
		body    string
		resp    *http.Response
		want    bool
	}{
		{name: "bare", account: ag, status: 429, body: antigravityBare429Body, want: true},
		{name: "rate limit reason", account: ag, status: 429, body: `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"RATE_LIMIT_EXCEEDED"}]}}`},
		{name: "retry info", account: ag, status: 429, body: `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","details":[{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"3s"}]}}`},
		{name: "quota exhausted", account: ag, status: 429, body: `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"QUOTA_EXHAUSTED"}]}}`},
		{name: "retry-after header", account: ag, status: 429, body: antigravityBare429Body, resp: withRetryAfter},
		{name: "retry-after zero", account: ag, status: 429, body: antigravityBare429Body, resp: &http.Response{Header: http.Header{"Retry-After": []string{"0"}}}},
		{name: "retry-after past date", account: ag, status: 429, body: antigravityBare429Body, resp: &http.Response{Header: http.Header{"Retry-After": []string{"Mon, 02 Jan 2006 15:04:05 GMT"}}}},
		{name: "malformed retry-after stays bare", account: ag, status: 429, body: antigravityBare429Body, resp: &http.Response{Header: http.Header{"Retry-After": []string{"soon"}}}, want: true},
		{name: "not antigravity", account: &auth.Account{DBID: 2}, status: 429, body: antigravityBare429Body},
		{name: "503", account: ag, status: 503, body: antigravityBare429Body},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := isAntigravityBareResourceExhausted(tc.account, tc.status, []byte(tc.body), tc.resp); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAntigravityBareRefusalTrackerCountsDistinctAccounts(t *testing.T) {
	tracker := newAntigravityBareRefusalTracker()
	first := &auth.Account{DBID: 1, UpstreamType: auth.UpstreamAntigravity, AccessToken: "t1"}
	second := &auth.Account{DBID: 2, UpstreamType: auth.UpstreamAntigravity, AccessToken: "t2"}
	body := []byte(antigravityBare429Body)
	if tracker.Observe(first, 429, body, nil) {
		t.Fatal("one account must not refuse the request")
	}
	if tracker.Observe(first, 429, body, nil) {
		t.Fatal("the same account twice must not refuse the request")
	}
	if tracker.Observe(second, 503, body, nil) {
		t.Fatal("a non-bare failure must not count")
	}
	if !tracker.Observe(second, 429, body, nil) || tracker.Accounts() != 2 {
		t.Fatalf("two distinct accounts must refuse the request, accounts=%d", tracker.Accounts())
	}
}

type bareRefusalUpstream struct {
	mu   sync.Mutex
	hits []string
	// bareLimit is how many leading requests get the bare 429; negative means
	// every request does.
	bareLimit int
}

func (u *bareRefusalUpstream) tokens() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.hits...)
}

func newBareRefusalTestHandler(t *testing.T, bareLimit int) (*Handler, *bareRefusalUpstream, []*auth.Account) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorded := &bareRefusalUpstream{bareLimit: bareLimit}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		recorded.mu.Lock()
		recorded.hits = append(recorded.hits, token)
		serve := recorded.bareLimit >= 0 && len(recorded.hits) > recorded.bareLimit
		recorded.mu.Unlock()
		if serve {
			response := `{"response":{"candidates":[{"content":{"parts":[{"text":"served-ok"}]},"finishReason":"STOP"}]}}`
			if strings.Contains(r.URL.Path, "streamGenerateContent") {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: "+response+"\n\n")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, response)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, antigravityBare429Body)
	}))
	t.Cleanup(upstream.Close)
	previous := antigravityOAuthEndpointBases
	antigravityOAuthEndpointBases = []string{upstream.URL}
	t.Cleanup(func() { antigravityOAuthEndpointBases = previous })

	store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 4, MaxRetries: 5, MaxRateLimitRetries: 5})
	t.Cleanup(store.Stop)
	accounts := make([]*auth.Account, 0, 3)
	for i, token := range []string{"tok-a", "tok-b", "tok-c"} {
		account := &auth.Account{
			DBID: int64(97210 + i), UpstreamType: auth.UpstreamAntigravity, AccessToken: token,
			AntigravityProjectID: "project", Models: []string{"gemini-4-hydrogen-low"},
			HealthTier: auth.HealthTierHealthy, Status: auth.StatusReady,
		}
		store.AddAccount(account)
		accounts = append(accounts, account)
	}
	return NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil), recorded, accounts
}

func bareRefusalEndpointCases() []struct {
	name, path, action, body string
} {
	return []struct {
		name, path, action, body string
	}{
		{name: "responses", path: "/v1/responses", body: `{"model":"gemini-4-hydrogen-low","input":"hi"}`},
		{name: "responses-stream", path: "/v1/responses", body: `{"model":"gemini-4-hydrogen-low","input":"hi","stream":true}`},
		{name: "chat", path: "/v1/chat/completions", body: `{"model":"gemini-4-hydrogen-low","messages":[{"role":"user","content":"hi"}]}`},
		{name: "messages", path: "/v1/messages", body: `{"model":"gemini-4-hydrogen-low","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`},
		{name: "gemini", path: "/v1beta/models/gemini-4-hydrogen-low:generateContent", action: "/gemini-4-hydrogen-low:generateContent", body: `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
	}
}

func dispatchBareRefusalCase(handler *Handler, c *gin.Context, path, action string) {
	c.Set(contextAPIKeyRow, &database.APIKeyRow{ID: 97201, Limits: database.APIKeyLimits{UpstreamChannel: database.UpstreamChannelAntigravity}})
	switch path {
	case "/v1/responses":
		handler.Responses(c)
	case "/v1/chat/completions":
		handler.ChatCompletions(c)
	case "/v1/messages":
		handler.Messages(c)
	default:
		c.Params = gin.Params{{Key: "action", Value: action}}
		handler.GeminiModelsAction(c)
	}
}

func TestAntigravityBareRefusalStopsRotationAfterTwoAccounts(t *testing.T) {
	for _, tc := range bareRefusalEndpointCases() {
		t.Run(tc.name, func(t *testing.T) {
			handler, upstream, accounts := newBareRefusalTestHandler(t, -1)
			rec := invokeAntigravityTransport(t, handler, tc.path, tc.body, func(h *Handler, c *gin.Context) {
				dispatchBareRefusalCase(h, c, tc.path, tc.action)
			})
			hits := upstream.tokens()
			if len(hits) != 2 || hits[0] == hits[1] {
				t.Fatalf("upstream hits=%v, want exactly two distinct accounts", hits)
			}
			if !strings.Contains(rec.Body.String(), "bare RESOURCE_EXHAUSTED on 2 accounts") {
				t.Fatalf("downstream error does not explain the refusal: status=%d body=%s", rec.Code, rec.Body.String())
			}
			if !strings.Contains(tc.name, "stream") && rec.Code != http.StatusTooManyRequests {
				t.Fatalf("status=%d, want 429: %s", rec.Code, rec.Body.String())
			}
			if tc.name == "gemini" {
				var native struct {
					Error struct {
						Code    int    `json:"code"`
						Status  string `json:"status"`
						Message string `json:"message"`
					} `json:"error"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &native); err != nil || native.Error.Code != http.StatusTooManyRequests || native.Error.Status != "RESOURCE_EXHAUSTED" {
					t.Fatalf("gemini refusal lost the native error envelope (err=%v): %s", err, rec.Body.String())
				}
			}
			cooled := 0
			for _, account := range accounts {
				if _, ok := account.ModelCooldownFor("gemini-4-hydrogen-low"); ok {
					cooled++
					if account.AccessToken != hits[0] {
						t.Fatalf("account %s cooled, only the first account %s may be", account.AccessToken, hits[0])
					}
				}
			}
			if cooled != 1 {
				t.Fatalf("cooled accounts=%d, want only the first one", cooled)
			}
		})
	}
}

func TestAntigravitySingleBare429StillFailsOver(t *testing.T) {
	for _, tc := range bareRefusalEndpointCases() {
		t.Run(tc.name, func(t *testing.T) {
			handler, upstream, _ := newBareRefusalTestHandler(t, 1)
			rec := invokeAntigravityTransport(t, handler, tc.path, tc.body, func(h *Handler, c *gin.Context) {
				dispatchBareRefusalCase(h, c, tc.path, tc.action)
			})
			hits := upstream.tokens()
			if len(hits) != 2 || hits[0] == hits[1] {
				t.Fatalf("upstream hits=%v, want one bare 429 then a different account", hits)
			}
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "served-ok") {
				t.Fatalf("status=%d body=%s, want failover success", rec.Code, rec.Body.String())
			}
		})
	}
}
