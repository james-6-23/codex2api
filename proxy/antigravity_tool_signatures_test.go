package proxy

import (
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/codex2api/auth"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func TestAntigravityNativeParallelToolSignatures(t *testing.T) {
	const input = `{"contents":[
      {"role":"model","parts":[
        {"functionCall":{"name":"one","args":{}},"thoughtSignature":"sig1"},
        {"functionCall":{"name":"two","args":{}}},
        {"function_call":{"name":"three","args":{}},"thought_signature":"sig3"}]},
      {"role":"user","parts":[{"functionResponse":{"name":"one","response":{"result":"ok"}},"thoughtSignature":"wrong"}]},
      {"role":"model","parts":[
        {"functionCall":{"name":"four","args":{}},"thoughtSignature":"skip_thought_signature_validator"},
        {"functionCall":{"name":"five","args":{}}}]}
    ]}`
	var req map[string]any
	if err := json.Unmarshal([]byte(input), &req); err != nil {
		t.Fatal(err)
	}
	antigravitySanitizeNativeGeminiThoughtSignatures(req, "gemini-4-hydrogen")
	got, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	if gjson.GetBytes(got, "contents.0.parts.0.thoughtSignature").String() != "sig1" ||
		gjson.GetBytes(got, "contents.0.parts.2.thought_signature").String() != "sig3" ||
		gjson.GetBytes(got, "contents.0.parts.1.thoughtSignature").Exists() ||
		gjson.GetBytes(got, "contents.0.parts.1.thought_signature").Exists() ||
		gjson.GetBytes(got, "contents.1.parts.0.thoughtSignature").Exists() ||
		gjson.GetBytes(got, "contents.2.parts.1.thoughtSignature").String() != antigravityGeminiSkipThoughtSignature {
		t.Fatalf("unexpected signature handling: %s", got)
	}
}

func TestAntigravityReplayToolSignaturesBySession(t *testing.T) {
	handler, upstream := newAntigravityTransportTestHandler(t,
		`{"candidates":[{"content":{"parts":[{"functionCall":{"name":"lookup","id":"call_1","args":{"a":1,"b":2}},"thoughtSignature":"private-sig"},{"functionCall":{"name":"lookup","id":"call_2","args":{}}}]},"finishReason":"STOP"}]}`)
	invoke := func(owner int64, session, affinity, body string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
		ctx.Request.Header.Set("Content-Type", "application/json")
		ctx.Request.Header.Set("Session-Id", session)
		ctx.Request.Header.Set(downstreamAffinityHeader, affinity)
		ctx.Set(contextAPIKeyID, owner)
		handler.ChatCompletions(ctx)
		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "private-sig") {
			t.Fatalf("unexpected response: %d %s", rec.Code, rec.Body.String())
		}
		got, err := json.Marshal(upstream.request())
		if err != nil {
			t.Fatal(err)
		}
		return string(got)
	}
	const initial = `{"model":"` + antigravityTransportTestModel + `","messages":[{"role":"user","content":"look up"}]}`
	const replay = `{"model":"` + antigravityTransportTestModel + `","messages":[
      {"role":"user","content":"look up"},
      {"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{\"b\":2,\"a\":1}"}},{"id":"call_2","type":"function","function":{"name":"lookup","arguments":"{}"}}]},
      {"role":"tool","tool_call_id":"call_1","content":"a"},
      {"role":"tool","tool_call_id":"call_2","content":"b"}]}`
	session := t.Name() + antigravityRandomHex(4)
	invoke(311, session, "local", initial)
	got := invoke(311, session, "local", replay)
	if gjson.Get(got, "contents.1.parts.0.thoughtSignature").String() != "private-sig" ||
		gjson.Get(got, "contents.1.parts.1.thoughtSignature").Exists() || gjson.Get(got, "contents.1.parts.1.thought_signature").Exists() {
		t.Fatalf("parallel replay signatures incorrect: %s", got)
	}
	for _, req := range []string{
		invoke(312, session, "local", replay),
		invoke(311, session+"x", "local", replay),
		invoke(311, session, "other", replay),
		invoke(311, session, "local", strings.Replace(replay, "look up", "unrelated conversation", 1)),
		invoke(311, session, "local", strings.Replace(replay, ":2,", ":3,", 1)),
	} {
		if strings.Contains(req, "private-sig") || !strings.Contains(req, antigravityGeminiSkipThoughtSignature) {
			t.Fatalf("replay must be isolated: %s", req)
		}
	}
}

func TestAntigravityToolSignatureRequiresCompletedResponse(t *testing.T) {
	const tool = `{"functionCall":{"name":"inspect","id":"call_1","args":{}},"thought_signature":"opaque"}`
	const result = `{"candidates":[{"content":{"parts":[` + tool + `]},"finishReason":"STOP"}]}`
	const partial = `{"candidates":[{"content":{"parts":[` + tool + `]}}]}`
	for _, tc := range []struct {
		name     string
		stream   bool
		body     string
		remember bool
	}{
		{"json_complete", false, result, true},
		{"json_incomplete", false, strings.Replace(result, "STOP", "MAX_TOKENS", 1), false},
		{"json_blocked", false, strings.Replace(result, "STOP", "SAFETY", 1), false},
		{"stream_complete", true, "data: " + result + "\n\n", true},
		{"stream_broken", true, "data: " + partial + "\n\n", false},
		{"stream_error", true, "data: " + partial + "\n\ndata: " + `{"error":{"code":503,"message":"unavailable"}}` + "\n\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			replay := &antigravityToolReplay{cache: &antigravitySignatureCache{}}
			body := io.NopCloser(strings.NewReader(tc.body))
			if tc.stream {
				sse := newAntigravitySSEResponseBodyWithThoughts(body, nil, false, "gemini-4-hydrogen")
				sse.replay = replay
				body = sse
			} else {
				var err error
				body, err = newAntigravityJSONResponseBodyAtWithThoughts(body, "gemini-4-hydrogen", 1, nil, false, replay)
				if err != nil {
					t.Fatal(err)
				}
			}
			defer body.Close()
			out, err := io.ReadAll(body)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(out), "opaque") || strings.Contains(string(out), "thought_signature") {
				t.Fatal("signature must not be exposed downstream")
			}
			got := replay.lookup(map[string]any{"id": "call_1", "name": "inspect", "args": map[string]any{}})
			if (got == "opaque") != tc.remember {
				t.Fatalf("signature retained = %t, want %t", got != "", tc.remember)
			}
		})
	}
}

func TestAntigravityToolSignatureScope(t *testing.T) {
	identity := requestSessionIdentity{explicitUpstreamID: "sess", affinityID: "sess"}
	ctx := withAntigravityToolSession(t.Context(), 101, identity)
	account := &auth.Account{DBID: 44, CredentialGeneration: 3}
	const model = "gemini-4-hydrogen-high"
	scope := newAntigravityToolReplay(ctx, account, 3, "project", model, model, "cloud")
	if scope == nil {
		t.Fatal("authenticated explicit session missing replay scope")
	}
	var cache antigravitySignatureCache
	scope.cache = &cache
	scope.remember([]antigravityFunctionCall{{CallID: "tool", Name: "lookup", Arguments: "{}", signature: "opaque"}})
	call := map[string]any{"id": "tool", "name": "lookup", "args": map[string]any{}}
	if scope.lookup(call) != "opaque" {
		t.Fatal("missing signature for the same account and generation")
	}
	other := &auth.Account{DBID: 45, CredentialGeneration: 3}
	rotated := &auth.Account{DBID: 44, CredentialGeneration: 4}
	for _, r := range []*antigravityToolReplay{
		newAntigravityToolReplay(ctx, other, 3, "project", model, model, "cloud"),
		newAntigravityToolReplay(ctx, rotated, 4, "project", model, model, "cloud"),
		newAntigravityToolReplay(ctx, account, 3, "other", model, model, "cloud"),
		newAntigravityToolReplay(ctx, account, 3, "project", model, "gemini-4-hydrogen-low", "cloud"),
	} {
		r.cache = &cache
		if r.lookup(call) != "" {
			t.Fatal("matched an unrelated account, generation, project or model")
		}
	}
	implicit := withAntigravityToolSession(t.Context(), 101, requestSessionIdentity{affinityID: "derived"})
	anonymous := withAntigravityToolSession(t.Context(), 0, identity)
	if newAntigravityToolReplay(ctx, rotated, 3, "project", model, model, "cloud") != nil ||
		newAntigravityToolReplay(ctx, account, 3, "project", model, "claude-sonnet-5-5-high", "cloud") != nil ||
		newAntigravityToolReplay(anonymous, account, 3, "project", model, model, "cloud") != nil ||
		newAntigravityToolReplay(implicit, account, 3, "project", model, model, "cloud") != nil {
		t.Fatal("unsafe signature replay scope")
	}
}

func TestAntigravityToolSignatureSuperseded(t *testing.T) {
	replay := &antigravityToolReplay{cache: &antigravitySignatureCache{}}
	call := map[string]any{"id": "call_1", "name": "lookup", "args": map[string]any{}}
	record := func(signature string) {
		replay.remember([]antigravityFunctionCall{{CallID: "call_1", Name: "lookup", Arguments: "{}", signature: signature}})
	}
	for _, replacement := range []string{"", antigravityGeminiSkipThoughtSignature, strings.Repeat("x", antigravitySignatureLimit+1)} {
		record("old")
		if replay.lookup(call) != "old" {
			t.Fatal("initial signature missing")
		}
		record(replacement)
		if replay.lookup(call) != "" || replay.cache.bytes != 0 {
			t.Fatal("stale signature remained after unsigned or oversized replacement")
		}
	}
}

func TestAntigravityToolSignatureCacheLimits(t *testing.T) {
	var cache antigravitySignatureCache
	now := time.Now()
	first := sha256.Sum256([]byte("0"))
	cache.put(first, "signature", now)
	if cache.get(first, now.Add(antigravitySignatureTTL)) != "" || cache.bytes != 0 {
		t.Fatal("expired entry not removed")
	}
	cache.put(first, strings.Repeat("x", antigravitySignatureLimit+1), now)
	cache.put(first, antigravityGeminiSkipThoughtSignature, now)
	if cache.get(first, now) != "" {
		t.Fatal("oversized signature or fallback must not be cached")
	}
	for i := 0; i <= antigravitySignatureCacheEntries; i++ {
		cache.put(sha256.Sum256([]byte(strconv.Itoa(i))), "s", now)
	}
	if len(cache.entries) != antigravitySignatureCacheEntries || cache.get(first, now) != "" {
		t.Fatal("entry limit not enforced")
	}
	long := strings.Repeat("x", antigravitySignatureLimit)
	for i := 0; i <= antigravitySignatureCacheBytes/len(long); i++ {
		cache.put(sha256.Sum256([]byte(strconv.Itoa(i))), long, now)
	}
	if cache.bytes > antigravitySignatureCacheBytes || cache.get(first, now) != "" {
		t.Fatal("byte limit not enforced")
	}
}

func TestAntigravityNativeLegacyParallelToolSignatures(t *testing.T) {
	const input = `{"contents":[
        {"role":"user","parts":[{"text":"lookup"}]},
        {"role":"model","parts":[
            {"function_call":{"name":"one","args":{}},"thought_signature":"signed"},
            {"function_call":{"name":"two","args":{}}}]},
        {"role":"user","parts":[
            {"function_response":{"name":"one","response":{"result":"value1"}}},
            {"function_response":{"name":"two","response":{"result":"value2"}},"thought_signature":"stale"}]}]}`
	payload, _, _, err := geminiNativeToAntigravityEnvelope([]byte(input), "project", "gemini-4-hydrogen-high")
	if err != nil {
		t.Fatal(err)
	}
	got := gjson.GetBytes(payload, "request.contents")
	if got.Get("1.parts.0.thought_signature").String() != "signed" || got.Get("1.parts.1.thoughtSignature").Exists() ||
		got.Get("2.parts.0.functionResponse.response.result").String() != "value1" ||
		got.Get("2.parts.1.functionResponse.response.result").String() != "value2" ||
		got.Get("2.parts.1.thought_signature").Exists() {
		t.Fatalf("legacy parallel tool history not preserved: %s", got.Raw)
	}
}
