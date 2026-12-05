package proxy

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
)

func apiIdentityTestAccount(baseURL string) *auth.Account {
	return &auth.Account{
		DBID:                    980001,
		UpstreamType:            auth.UpstreamOpenAIResponses,
		BaseURL:                 baseURL,
		APIKey:                  "upstream-test-key",
		Models:                  []string{"gpt-4.1-direct"},
		PlanType:                "api",
		ResponsesIdentityMode:   auth.ResponsesIdentityModeAPI,
		CodexClientMetadataMode: auth.CodexClientMetadataModeAlways,
		CodexPassthroughMode:    auth.CodexPassthroughModeAlways,
	}
}

func assertNoGeneratedCodexIdentity(t *testing.T, headers http.Header) {
	t.Helper()
	for name := range headers {
		lower := strings.ToLower(name)
		switch {
		case strings.HasPrefix(lower, "x-codex-"):
			t.Errorf("unexpected Codex header exists: %s=%q", name, headers[name])
		case lower == "originator", lower == "version", lower == "session_id",
			lower == "conversation_id", lower == "session-id", lower == "thread-id",
			lower == strings.ToLower(codexResponsesLiteHeader):
			t.Errorf("unexpected identity header exists: %s=%q", name, headers[name])
		}
	}
}

func TestOpenAIResponsesAPIIdentitySharedHTTPPaths(t *testing.T) {
	type executeFunc func(context.Context, *auth.Account, []byte, string, http.Header) (*http.Response, error)
	tests := []struct {
		name    string
		path    string
		execute executeFunc
	}{
		{"responses", "/v1/responses", ExecuteOpenAIResponsesRequest},
		{"compact", "/v1/responses/compact", ExecuteOpenAIResponsesCompactRequest},
		{"native-probe", "/v1/responses", ExecuteRelayStyleRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			type observation struct {
				path    string
				headers http.Header
				body    []byte
			}
			seen := make(chan observation, 1)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				seen <- observation{r.URL.Path, r.Header.Clone(), body}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_api\",\"output\":[]}}\n\n")
			}))
			defer upstream.Close()
			account := apiIdentityTestAccount(upstream.URL)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			resp, err := tt.execute(ctx, account, []byte(`{"model":"gpt-4.1-direct","input":"hello"}`), "", nil)
			if err != nil {
				t.Fatal(err)
			}
			payload, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil || !strings.Contains(string(payload), "response.completed") {
				t.Fatalf("SSE response=%s, err=%v", payload, err)
			}
			got := <-seen
			if got.path != tt.path || got.headers.Get("Authorization") != "Bearer upstream-test-key" {
				t.Fatalf("path/auth=%s/%q", got.path, got.headers.Get("Authorization"))
			}
			if got.headers.Get("User-Agent") != openAIResponsesAPIUserAgent {
				t.Errorf("User-Agent=%q", got.headers.Get("User-Agent"))
			}
			assertNoGeneratedCodexIdentity(t, got.headers)
			if gjson.GetBytes(got.body, "client_metadata").Exists() {
				t.Fatalf("gateway injected metadata despite API mode: %s", got.body)
			}
		})
	}
}

func TestOpenAIResponsesAPIIdentityPreservesCallerHeaders(t *testing.T) {
	seen := make(chan http.Header, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		seen <- r.Header.Clone()
		_, _ = io.WriteString(w, `{"id":"resp_api","output":[]}`)
	}))
	defer upstream.Close()
	account := apiIdentityTestAccount(upstream.URL)
	account.CustomHeaders = map[string]string{
		"User-Agent":              "account-override",
		"Originator":              "",
		"Version":                 "",
		"X-Codex-Installation-Id": "",
		"Chatgpt-Account-Id":      "account-override",
		"X-Codex-Beta-Features":   "account-feature",
		"OpenAI-Organization":     "org-account",
		"X-Account-Control":       "retained",
	}
	caller := http.Header{
		"User-Agent":              {"codex-tui/0.160.0"},
		"Originator":              {"codex-tui"},
		"Version":                 {"0.160.0"},
		"X-Codex-App-Version":     {"0.160.0"},
		"X-Codex-Installation-Id": {"actual-installation"},
		"X-Codex-Beta-Features":   {"feature-one", "feature-two"},
		"X-Codex-Turn-Metadata":   {`{"session_id":"actual-session"}`},
		"Session_id":              {"actual-session"},
		"Thread-Id":               {"actual-thread"},
		"Chatgpt-Account-Id":      {"caller-account"},
		"Openai-Organization":     {"org-caller"},
		"Openai-Project":          {"project-caller"},
		"Idempotency-Key":         {"request-one"},
		"Authorization":           {"Bearer private-downstream-key"},
		"Cookie":                  {"private=cookie"},
		"X-Forwarded-For":         {"192.0.2.10"},
		downstreamAffinityHeader:  {"local-only"},
	}
	before := caller.Clone()
	resp, err := ExecuteOpenAIResponsesRequest(context.Background(), account, []byte(`{"model":"gpt-4.1-direct","input":"hello"}`), "", caller)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	got := <-seen
	for name, values := range caller {
		if openAIResponsesCallerIdentityHeader(name) && !reflect.DeepEqual(got.Values(name), values) {
			t.Errorf("caller identity %s=%q, want %q", name, got.Values(name), values)
		}
	}
	for name, want := range map[string]string{
		"Chatgpt-Account-Id": "caller-account",
		"Authorization":      "Bearer upstream-test-key", "OpenAI-Organization": "org-account",
		"OpenAI-Project": "project-caller", "Idempotency-Key": "request-one", "X-Account-Control": "retained",
	} {
		if got.Get(name) != want {
			t.Errorf("%s=%q, want %q", name, got.Get(name), want)
		}
	}
	for _, name := range []string{"Cookie", "X-Forwarded-For", downstreamAffinityHeader} {
		if _, exists := got[http.CanonicalHeaderKey(name)]; exists {
			t.Errorf("downstream-only header leaked: %s", name)
		}
	}
	if !reflect.DeepEqual(caller, before) {
		t.Fatal("mutated downstream headers")
	}
}

func TestOpenAIResponsesAPIIdentityDoesNotLearnOrRetryCodexRestriction(t *testing.T) {
	for _, mode := range []string{auth.CodexClientMetadataModeAuto, auth.CodexClientMetadataModeAlways, auth.CodexClientMetadataModeOff} {
		for _, cached := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/cached=%v", mode, cached), func(t *testing.T) {
				var calls atomic.Int32
				const original = `{"model":"gpt-4.1-direct","input":"hello"}`
				const failure = `{"error":{"code":"codex_access_restricted","message":"official client required"}}`
				upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					body, _ := io.ReadAll(r.Body)
					if string(body) != original {
						t.Errorf("request body changed: %s", body)
					}
					assertNoGeneratedCodexIdentity(t, r.Header)
					w.WriteHeader(http.StatusForbidden)
					_, _ = io.WriteString(w, failure)
				}))
				defer upstream.Close()
				account := apiIdentityTestAccount(upstream.URL)
				account.CodexClientMetadataMode = mode
				account.CodexPassthroughMode = auth.CodexPassthroughModeOff
				key := openAIResponsesCodexMetadataCapabilityKey(account, upstream.URL)
				if cached {
					openAIResponsesCodexMetadataRequired.Store(key, struct{}{})
				}
				t.Cleanup(func() { openAIResponsesCodexMetadataRequired.Delete(key) })
				resp, err := ExecuteOpenAIResponsesRequest(context.Background(), account, []byte(original), "", nil)
				if err != nil {
					t.Fatal(err)
				}
				body, err := io.ReadAll(resp.Body)
				resp.Body.Close()
				if err != nil || string(body) != failure || resp.StatusCode != http.StatusForbidden {
					t.Fatalf("upstream restriction was changed: status=%d body=%s err=%v", resp.StatusCode, body, err)
				}
				if calls.Load() != 1 {
					t.Fatalf("API request retried %d times", calls.Load())
				}
				if _, learned := openAIResponsesCodexMetadataRequired.Load(key); learned != cached {
					t.Fatal("API mode changed the learned Codex metadata capability")
				}
			})
		}
	}
}

func TestOpenAIResponsesAPIIdentityHandlersPreserveMetadata(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const clientMetadata = `{"x-codex-installation-id":"caller-installation","x-codex-turn-metadata":"{\"session_id\":\"caller-session\"}","counter":9007199254740993,"ws_request_header_x_openai_internal_codex_responses_lite":"true"}`
	const metadata = `{"purpose":"caller-metadata"}`
	tests := []struct {
		name string
		path string
		body string
		run  func(*Handler, *gin.Context)
	}{
		{"responses", "/v1/responses", `{"model":"gpt-4.1-direct","input":"hello","stream":true`, (*Handler).Responses},
		{"chat", "/v1/chat/completions", `{"model":"gpt-4.1-direct","messages":[{"role":"user","content":"hello"}],"stream":true`, (*Handler).ChatCompletions},
		{"compact", "/v1/responses/compact", `{"model":"gpt-4.1-direct","input":"hello"`, (*Handler).ResponsesCompact},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			seen := make(chan []byte, 1)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				seen <- body
				if got := r.Header.Get("User-Agent"); got != "codex-tui/0.160.0" {
					t.Errorf("caller User-Agent=%q", got)
				}
				if tt.name == "compact" {
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `{"id":"resp_compact","object":"response","model":"gpt-4.1-direct","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`)
				} else {
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_api\",\"object\":\"response\",\"model\":\"gpt-4.1-direct\",\"output\":[],\"usage\":{\"input_tokens\":1,\"output_tokens\":1,\"total_tokens\":2}}}\n\n")
				}
			}))
			defer upstream.Close()
			account := apiIdentityTestAccount(upstream.URL)
			store := auth.NewStore(nil, nil, &database.SystemSettings{
				MaxConcurrency: 2, MaxRetries: 0, MaxRateLimitRetries: 0,
			})
			store.AddAccount(account)
			handler := NewHandler(store, nil, nil, nil)
			body := tt.body + `,"client_metadata":` + clientMetadata + `,"metadata":` + metadata + "}"
			req := httptest.NewRequest(http.MethodPost, tt.path, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("User-Agent", "codex-tui/0.160.0")
			req.Header.Set("Originator", "codex-tui")
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = req
			tt.run(handler, ctx)
			if recorder.Code != http.StatusOK {
				t.Fatalf("status=%d, response=%s", recorder.Code, recorder.Body.String())
			}
			select {
			case got := <-seen:
				if gjson.GetBytes(got, "client_metadata").Raw != clientMetadata {
					t.Fatalf("caller client_metadata changed: %s", got)
				}
				if gjson.GetBytes(got, "metadata").Raw != metadata {
					t.Fatalf("caller metadata changed: %s", got)
				}
				if tt.name == "compact" && gjson.GetBytes(got, "stream").Exists() {
					t.Fatalf("compact schema preparation regressed: %s", got)
				}
			case <-time.After(time.Second):
				t.Fatal("no local upstream request")
			}
		})
	}
}

func TestOpenAIResponsesAPIIdentityMetadataPreservesJSONTypes(t *testing.T) {
	account := apiIdentityTestAccount("https://api.example.test")
	for _, raw := range []string{"null", `"opaque"`, `["caller",9007199254740993]`, `{"counter":9007199254740993}`} {
		original := []byte(`{"client_metadata":` + raw + `,"metadata":` + raw + `}`)
		got := preserveOpenAIResponsesAPIMetadata(account.OpenAIResponsesIdentityMode(), original, []byte(`{"model":"test"}`))
		for _, name := range []string{"client_metadata", "metadata"} {
			if value := gjson.GetBytes(got, name).Raw; value != raw {
				t.Errorf("%s type/value changed: got %s, want %s", name, value, raw)
			}
		}
	}
	prepared := []byte(`{"model":"test"}`)
	if got := preserveOpenAIResponsesAPIMetadata(account.OpenAIResponsesIdentityMode(), []byte(`{"input":"hi"}`), prepared); !bytes.Equal(got, prepared) {
		t.Errorf("metadata synthesized: %s", got)
	}
	account.ResponsesIdentityMode = auth.ResponsesIdentityModeCodex
	if got := preserveOpenAIResponsesAPIMetadata(account.OpenAIResponsesIdentityMode(), []byte(`{"client_metadata":{"id":"caller"}}`), prepared); !bytes.Equal(got, prepared) {
		t.Errorf("legacy preparation changed: %s", got)
	}
}

func TestOpenAIResponsesAPIIdentityModelDiscovery(t *testing.T) {
	seen := make(chan http.Header, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.Header.Clone()
		_, _ = io.WriteString(w, `{"data":[]}`)
	}))
	defer upstream.Close()
	account := apiIdentityTestAccount(upstream.URL)
	req, err := http.NewRequest(http.MethodGet, upstream.URL+"/v1/models", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer upstream-test-key")
	if err := ApplyCodexModelDiscoveryHeaders(req.Header, account, upstream.URL, account.APIKey); err != nil {
		t.Fatal(err)
	}
	resp, err := upstream.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	got := <-seen
	assertNoGeneratedCodexIdentity(t, got)
	if got.Get("User-Agent") != openAIResponsesAPIUserAgent || got.Get("Authorization") != "Bearer upstream-test-key" {
		t.Fatalf("models headers=%v", got)
	}
}

func TestOpenAIResponsesAPIIdentityWebsocketHandshakeAndPoolIsolation(t *testing.T) {
	resetOpenAIResponsesWebsocketPool()
	t.Cleanup(resetOpenAIResponsesWebsocketPool)
	type observation struct {
		connection int32
		headers    http.Header
		body       []byte
	}
	seen := make(chan observation, 12)
	heldResponse := make(chan struct{})
	heldArrived := make(chan struct{})
	var releaseOnce sync.Once
	releaseHeld := func() { releaseOnce.Do(func() { close(heldResponse) }) }
	t.Cleanup(releaseHeld)
	var upgrades atomic.Int32
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade: %v", err)
			return
		}
		defer conn.Close()
		id := upgrades.Add(1)
		headers := r.Header.Clone()
		for {
			_, body, err := conn.ReadMessage()
			if err != nil {
				return
			}
			seen <- observation{id, headers, body}
			if gjson.GetBytes(body, "input").String() == "hold" {
				close(heldArrived)
				<-heldResponse
			}
			if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed","response":{"id":"resp_ws","output":[]}}`)); err != nil {
				return
			}
		}
	}))
	defer upstream.Close()
	account := apiIdentityTestAccount(upstream.URL)
	account.ResponsesUpstreamTransport = auth.OpenAIResponsesTransportWebsocket
	realCaller := http.Header{
		"User-Agent": {"codex-tui/0.160.0"}, "Originator": {"codex-tui"}, "Version": {"0.160.0"},
		"X-Codex-Installation-Id": {"caller-installation"}, "X-Codex-Beta-Features": {"one", "two"},
		"Chatgpt-Account-Id": {"caller-account"},
	}
	const metadata = `{"x-codex-installation-id":"caller-installation","ws_request_header_x_openai_internal_codex_responses_lite":"true"}`
	plainBody := []byte(`{"model":"gpt-4.1-direct","input":"hello"}`)
	realBody := []byte(`{"model":"gpt-4.1-direct","input":"hello","client_metadata":` + metadata + `}`)
	call := func(headers http.Header, body []byte) observation {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		resp, err := ExecuteOpenAIResponsesRequest(ctx, account, body, "", headers)
		if err != nil {
			t.Fatal(err)
		}
		payload, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || !bytes.Contains(payload, []byte("response.completed")) {
			t.Fatalf("WS stream=%s, err=%v", payload, err)
		}
		return <-seen
	}

	plain := call(nil, plainBody)
	plainAgain := call(nil, plainBody)
	if plain.connection != plainAgain.connection {
		t.Fatal("identical API calls did not reuse their socket")
	}
	assertNoGeneratedCodexIdentity(t, plain.headers)
	if plain.headers.Get("User-Agent") != openAIResponsesAPIUserAgent ||
		plain.headers.Get("Authorization") != "Bearer upstream-test-key" ||
		plain.headers.Get("OpenAI-Beta") != openAIResponsesWebsocketBetaHeader {
		t.Fatalf("plain handshake=%v", plain.headers)
	}
	if gjson.GetBytes(plain.body, "client_metadata").Exists() {
		t.Fatalf("API WS injected metadata: %s", plain.body)
	}
	real := call(realCaller, realBody)
	if real.connection == plain.connection {
		t.Fatal("genuine Codex caller reused a plain API handshake")
	}
	for name, values := range realCaller {
		if !reflect.DeepEqual(real.headers.Values(name), values) {
			t.Errorf("WS caller %s=%q, want %q", name, real.headers.Values(name), values)
		}
	}
	if gjson.GetBytes(real.body, "client_metadata").Raw != metadata {
		t.Fatalf("WS caller metadata changed: %s", real.body)
	}
	plainThird := call(nil, plainBody)
	if plainThird.connection != plain.connection {
		t.Fatal("plain API caller did not return to its own socket")
	}

	changed := realCaller.Clone()
	changed.Set("X-Codex-Installation-Id", "another-installation")
	other := call(changed, realBody)
	if other.connection == real.connection {
		t.Fatal("different actual caller identity reused another handshake")
	}
	changed = realCaller.Clone()
	changed.Set(CodexExcludeStreamFieldsHeader, "delta.sequence_number")
	excluded := call(changed, realBody)
	if excluded.connection == real.connection {
		t.Fatal("exclude-stream-fields scope was lost")
	}

	// Mode itself remains part of the pool key, even if custom headers make
	// the emitted UA match. Returning to API must not reuse the Codex socket.
	account.Mu().Lock()
	account.ResponsesIdentityMode = auth.ResponsesIdentityModeCodex
	account.CustomHeaders = map[string]string{"User-Agent": openAIResponsesAPIUserAgent}
	account.Mu().Unlock()
	legacy := call(nil, plainBody)
	if legacy.connection == plain.connection {
		t.Fatal("mode switch reused an API connection")
	}
	account.Mu().Lock()
	account.ResponsesIdentityMode = auth.ResponsesIdentityModeAPI
	account.CustomHeaders = nil
	account.Mu().Unlock()
	back := call(nil, plainBody)
	if back.connection == legacy.connection {
		t.Fatal("API mode reused a legacy Codex handshake")
	}
	assertNoGeneratedCodexIdentity(t, back.headers)

	// Per-request IDs must not accumulate unbounded idle scopes. Keep one
	// genuine response active while rotating many other caller identities.
	heldCtx, cancelHeld := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancelHeld()
	held, err := ExecuteOpenAIResponsesRequest(heldCtx, account,
		[]byte(`{"model":"gpt-4.1-direct","input":"hold"}`), "",
		http.Header{"X-Client-Request-Id": {"held-request"}})
	if err != nil {
		t.Fatal(err)
	}
	defer held.Body.Close()
	<-seen
	select {
	case <-heldArrived:
	case <-heldCtx.Done():
		t.Fatal("held response did not reach upstream")
	}
	for i := 0; i < openAIResponsesWSMaxConns*3; i++ {
		call(http.Header{"X-Client-Request-Id": {fmt.Sprintf("request-%d", i)}}, plainBody)
		openAIResponsesWebsocketPool.mu.Lock()
		idle, busy := 0, 0
		for _, conn := range openAIResponsesWebsocketPool.conns {
			if conn.busy {
				busy++
			} else {
				idle++
			}
		}
		dialScopes := len(openAIResponsesWebsocketPool.dialing)
		openAIResponsesWebsocketPool.mu.Unlock()
		if idle > openAIResponsesWSMaxConns || busy != 1 || dialScopes != 0 {
			t.Fatalf("unbounded API pool or lost busy response: idle=%d busy=%d dialing=%d", idle, busy, dialScopes)
		}
	}

	// Expired idle connections in a different scope are collected on the next
	// request. Even an old busy connection must survive until its response ends.
	openAIResponsesWebsocketPool.mu.Lock()
	var stale, active *openAIResponsesWSConn
	for _, conn := range openAIResponsesWebsocketPool.conns {
		if conn.busy {
			active = conn
			conn.created = time.Now().Add(-2 * openAIResponsesWSMaxAge)
		} else if stale == nil {
			stale = conn
			conn.created = time.Now().Add(-2 * openAIResponsesWSMaxAge)
		}
	}
	openAIResponsesWebsocketPool.mu.Unlock()
	if stale == nil || active == nil {
		t.Fatal("missing idle or active test connection")
	}
	call(http.Header{"X-Client-Request-Id": {"after-expiry"}}, plainBody)
	openAIResponsesWebsocketPool.mu.Lock()
	staleDead, activeDead := stale.dead, active.dead
	openAIResponsesWebsocketPool.mu.Unlock()
	if !staleDead || activeDead {
		t.Fatalf("cross-scope expiry: stale.dead=%v active.dead=%v", staleDead, activeDead)
	}
	releaseHeld()
	heldBody, err := io.ReadAll(held.Body)
	if err != nil || !bytes.Contains(heldBody, []byte("response.completed")) {
		t.Fatalf("busy response was interrupted: %s, err=%v", heldBody, err)
	}
}

func TestOpenAIResponsesAPIIdentitySnapshot(t *testing.T) {
	account := apiIdentityTestAccount("https://api.example.test")
	account.ResponsesIdentityMode = auth.ResponsesIdentityModeCodex
	headers, err := openAIResponsesWebsocketHeadersChecked(openAIResponsesWSHeaderInput{
		account: account, apiKey: account.APIKey, endpoint: account.BaseURL + "/v1/responses",
		identityMode: auth.ResponsesIdentityModeAPI,
	})
	if err != nil {
		t.Fatal(err)
	}
	assertNoGeneratedCodexIdentity(t, headers)
	if headers.Get("User-Agent") != openAIResponsesAPIUserAgent {
		t.Fatalf("API snapshot changed with the live account: %v", headers)
	}

	account.ResponsesIdentityMode = auth.ResponsesIdentityModeAPI
	headers, err = openAIResponsesWebsocketHeadersChecked(openAIResponsesWSHeaderInput{
		account: account, apiKey: account.APIKey, endpoint: account.BaseURL + "/v1/responses",
		identityMode: auth.ResponsesIdentityModeCodex,
	})
	if err != nil {
		t.Fatal(err)
	}
	if headers.Get("Originator") == "" || !strings.HasPrefix(headers.Get("User-Agent"), "codex-tui/") {
		t.Fatalf("legacy snapshot changed with the live account: %v", headers)
	}
}

func TestOpenAIResponsesAPIIdentityIdleLimitDoesNotChangeLegacyScopes(t *testing.T) {
	pool := newOpenAIResponsesWSPool()
	legacy := openAIResponsesWSSpec{accountID: 980002, identityMode: auth.ResponsesIdentityModeCodex}
	for i := 0; i < openAIResponsesWSMaxConns*2; i++ {
		spec := legacy
		spec.headers = http.Header{CodexExcludeStreamFieldsHeader: {fmt.Sprintf("field-%d", i)}}
		pool.conns = append(pool.conns, &openAIResponsesWSConn{spec: spec, created: time.Now()})
	}
	pool.mu.Lock()
	retired := pool.trimAPIIdleLocked(legacy)
	count := len(pool.conns)
	pool.mu.Unlock()
	if len(retired) != 0 || count != openAIResponsesWSMaxConns*2 {
		t.Fatalf("API idle limit affected legacy scopes: retired=%d live=%d", len(retired), count)
	}
}

func TestOpenAIResponsesAPIIdentitySnapshotCoversMetadataAndAccountSwitch(t *testing.T) {
	type observation struct {
		headers http.Header
		body    []byte
	}
	seen := make(chan observation, 2)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		seen <- observation{r.Header.Clone(), body}
		_, _ = io.WriteString(w, `{"id":"resp_snapshot","output":[]}`)
	}))
	defer upstream.Close()
	account := apiIdentityTestAccount(upstream.URL)
	ctx, mode := withOpenAIResponsesIdentitySnapshot(context.Background(), account)
	if mode != auth.ResponsesIdentityModeAPI {
		t.Fatalf("initial snapshot=%q", mode)
	}
	account.Mu().Lock()
	account.ResponsesIdentityMode = auth.ResponsesIdentityModeCodex
	account.Mu().Unlock()
	original := []byte(`{"model":"gpt-4.1-direct","messages":[{"role":"user","content":"hello"}],"client_metadata":{"x-codex-installation-id":"caller"}}`)
	prepared := []byte(`{"model":"gpt-4.1-direct","input":"hello"}`)
	send := func(selected *auth.Account) observation {
		t.Helper()
		resp, err := ExecuteRelayStyleProtocolRequest(ctx, selected, GrokProtocolChatCompletions, original, prepared, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return <-seen
	}
	got := send(account)
	assertNoGeneratedCodexIdentity(t, got.headers)
	if got.headers.Get("User-Agent") != openAIResponsesAPIUserAgent ||
		gjson.GetBytes(got.body, "client_metadata.x-codex-installation-id").String() != "caller" {
		t.Fatalf("mode changed between metadata and headers: headers=%v body=%s", got.headers, got.body)
	}

	// Even an equal database ID must not let another selected Account inherit
	// the previous attempt's policy snapshot.
	other := apiIdentityTestAccount(upstream.URL)
	other.ResponsesIdentityMode = auth.ResponsesIdentityModeCodex
	got = send(other)
	if got.headers.Get("Originator") == "" || gjson.GetBytes(got.body, "client_metadata").Exists() {
		t.Fatalf("another account inherited API snapshot: headers=%v body=%s", got.headers, got.body)
	}
}

func TestOpenAIResponsesAPIIdentityScopeStableAndPrivate(t *testing.T) {
	headers := http.Header{
		"User-Agent": {"caller/1.0"}, "X-Client-Request-Id": {"request-123"},
		"X-Codex-Beta-Features": {"first", "second"},
	}
	before := headers.Clone()
	scope := openAIResponsesWSAPIIdentityScope(headers)
	if len(scope) != 64 || strings.Contains(scope, "request-123") {
		t.Fatalf("scope must contain only a fixed-size MAC")
	}

	// A shared process key is required for concurrent calls to find the same
	// live socket. Generating a new key per request would break this property.
	const workers = 32
	scopes := make(chan string, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			scopes <- openAIResponsesWSAPIIdentityScope(headers.Clone())
		}()
	}
	wg.Wait()
	close(scopes)
	for got := range scopes {
		if got != scope {
			t.Fatal("same identity did not retain a stable process scope")
		}
	}
	if !reflect.DeepEqual(headers, before) {
		t.Fatal("scope computation changed caller headers")
	}

	// Credentials and cookies must not become inputs even though they share
	// the http.Header container with allowed identity fields.
	withCredentials := headers.Clone()
	withCredentials.Set("Authorization", "Bearer excluded-test-credential")
	withCredentials.Set("Cookie", "session=excluded-test-cookie")
	if got := openAIResponsesWSAPIIdentityScope(withCredentials); got != scope {
		t.Fatal("downstream credentials entered the scope MAC")
	}
	changed := headers.Clone()
	changed.Set("X-Client-Request-Id", "request-456")
	if got := openAIResponsesWSAPIIdentityScope(changed); got == scope {
		t.Fatal("different caller identities shared a scope")
	}
	changed = headers.Clone()
	changed["X-Codex-Beta-Features"] = []string{"second", "first"}
	if got := openAIResponsesWSAPIIdentityScope(changed); got == scope {
		t.Fatal("distinct repeated header values shared a scope")
	}
}

func TestOpenAIResponsesAPIIdentityKeyRequiresFullEntropy(t *testing.T) {
	for _, size := range []int{0, 1, 31} {
		t.Run(fmt.Sprintf("available=%d", size), func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("insufficient entropy returned a key instead of failing closed")
				}
			}()
			_ = newOpenAIResponsesWSIdentityKey(bytes.NewReader(make([]byte, size)))
		})
	}
}
