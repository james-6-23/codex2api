package proxy

import (
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/database"
	"github.com/gorilla/websocket"
)

func setTestUpstreamHeaders(t *testing.T, values map[string]string) {
	t.Helper()
	old := CurrentRuntimeSettings()
	t.Cleanup(func() { ApplyRuntimeSettings(old) })
	overrides, err := NewUpstreamHeaderOverrides(values)
	if err != nil {
		t.Fatal(err)
	}
	UpdateRuntimeSettings(func(s RuntimeSettings) RuntimeSettings {
		s.UpstreamHeaderOverrides = overrides
		return s
	})
}

func TestUpstreamHeaderOverridesValidation(t *testing.T) {
	for _, name := range []string{
		"", "Invalid Name", "X:Bad", "X\r", strings.Repeat("a", 129),
		"AUTHORIZATION", "Proxy-Authorization", " Cookie ", "x-api-key", "X_Goog_Api_Key",
		"accept-encoding", "Content-Encoding", "Connection", "Upgrade", "Host", "Content-Length",
		"Transfer-Encoding", "sec-websocket-key", "X-Resin-Account", "chatgpt-account-id",
		"x-oai-attestation", "x-codex-routing-hint", "Session_id", "X-Codex-Turn-State",
		"x-claude-code-session-id", "x-grok-conv-id", "X-OpenCode-Session", "X-Forwarded-For",
	} {
		if _, err := NewUpstreamHeaderOverrides(map[string]string{name: "v"}); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
	for _, value := range []string{"", " ", "\r\nx", "x\n", "\tx", "a\x00b", "a\x7f", strings.Repeat("界", 2731)} {
		if _, err := NewUpstreamHeaderOverrides(map[string]string{"X-A": value}); err == nil {
			t.Errorf("accepted invalid value (%d bytes)", len(value))
		}
	}
	many := map[string]string{strings.Repeat("X", 128): strings.Repeat("v", 8192)}
	for i := 0; i < 63; i++ {
		many[fmt.Sprintf("X-Header-%d", i)] = "v"
	}
	if _, err := NewUpstreamHeaderOverrides(many); err != nil {
		t.Fatal(err)
	}
	many["X-Extra"] = "v"
	if _, err := NewUpstreamHeaderOverrides(many); err == nil {
		t.Fatal("accepted 65 entries")
	}
}

func TestUpstreamHeaderOverridesSnapshot(t *testing.T) {
	raw := map[string]string{" x-test ": " global ", "X-Add": "new"}
	overrides, err := NewUpstreamHeaderOverrides(raw)
	if err != nil {
		t.Fatal(err)
	}
	raw["X-Add"] = "changed"
	overrides.Values()["X-Test"] = "changed"
	headers := http.Header{"X-Test": {"first", "second"}, "x-test": {"third"}, "X-Keep": {"preserved"}}
	overrides.Apply(headers)
	if len(headers) != 3 || len(headers.Values("X-Test")) != 1 || headers.Get("X-Test") != "global" || headers.Get("X-Add") != "new" || headers.Get("X-Keep") != "preserved" {
		t.Fatal("failed to replace all variants with one value", headers)
	}

	old := CurrentRuntimeSettings()
	t.Cleanup(func() { ApplyRuntimeSettings(old) })
	ApplyRuntimeSettingsFromSystem(&database.SystemSettings{UpstreamHeaderOverrides: map[string]string{"X-Test": "v", "Authorization": "bad"}})
	if len(CurrentUpstreamHeaderOverrides().Values()) != 0 {
		t.Fatal("invalid persisted headers partially applied")
	}
}

func TestUpstreamHeaderOverridesProviderBuilders(t *testing.T) {
	t.Setenv("CODEX_DISABLE_GENERATED_ATTESTATION", "true")
	setTestUpstreamHeaders(t, map[string]string{
		"X-Added": "global", "user-agent": "global/1", "X-Codex-Beta-Features": "custom", "Anthropic-Beta": "unknown-beta",
	})
	caller := http.Header{"User-Agent": {"caller/1"}, "X-Codex-Beta-Features": {"client"}}
	account := &auth.Account{DBID: 9791, AccountID: "workspace", CustomHeaders: map[string]string{"User-Agent": "account/1"}}
	req := httptest.NewRequestWithContext(withUserAgentAudit(t.Context()), http.MethodPost, "/", nil)
	if err := applyCodexRequestHeaders(req, account, "token", "session", "", nil, caller); err != nil {
		t.Fatal(err)
	}
	if req.Header.Get("X-Codex-Beta-Features") != "custom" || req.Header.Get("Chatgpt-Account-Id") != "workspace" || req.Header.Get("Authorization") != "Bearer token" {
		t.Fatal("Codex override damaged account headers or lost precedence")
	}
	check := func(r *http.Request) {
		t.Helper()
		ua, known := upstreamUserAgentAudit(r.Context())
		if !known || ua != "global/1" || r.UserAgent() != ua || r.Header.Get("X-Added") != "global" {
			t.Fatal("upstream UA audit or global headers do not match")
		}
	}
	check(req)
	req = httptest.NewRequestWithContext(withUserAgentAudit(t.Context()), http.MethodPost, "/", nil)
	applyClaudeAPIKeyHeaders(req, "key", caller, true, account.CustomHeaders, "")
	check(req)
	if req.Header.Get("X-Api-Key") != "key" || req.Header.Get("Accept") != "text/event-stream" {
		t.Fatal("Claude API Key auth or streaming negotiation changed")
	}
	req = httptest.NewRequestWithContext(withUserAgentAudit(t.Context()), http.MethodPost, "/", nil)
	applyClaudeMessagesHeaders(req, "token", caller, true, nil, account.CustomHeaders, "force")
	check(req)
	if beta := req.Header.Get("Anthropic-Beta"); !strings.Contains(beta, auth.ClaudeOAuthBeta) || strings.Contains(beta, "unknown-beta") {
		t.Fatalf("Claude OAuth beta policy bypassed: %q", beta)
	}
	if caller.Get("User-Agent") != "caller/1" || caller.Get("X-Added") != "" || account.CustomHeaders["User-Agent"] != "account/1" {
		t.Fatal("overrides mutated caller or account")
	}
}

func TestUpstreamHeaderOverridesRelayHTTP(t *testing.T) {
	seen := make(chan http.Header, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"output":[]}`)
	}))
	defer server.Close()
	account := &auth.Account{DBID: 9792, UpstreamType: auth.UpstreamOpenAIResponses, BaseURL: server.URL, APIKey: "relay-key",
		CustomHeaders: map[string]string{"X-Source": "account", "User-Agent": "account/1"}}
	body := []byte(`{"model":"gpt-5.5","input":"hi"}`)
	run := func(operation string, want map[string]string) {
		t.Helper()
		ctx := withUserAgentAudit(t.Context())
		var resp *http.Response
		var err error
		switch operation {
		case "responses":
			resp, err = ExecuteOpenAIResponsesRequest(ctx, account, body, "", nil)
		case "compact":
			resp, err = ExecuteOpenAIResponsesCompactRequest(ctx, account, body, "", nil)
		case "billing":
			resp, err = ExecuteOpenAIResponsesBillingRequest(ctx, account, "")
		}
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		headers := <-seen
		got := map[string]string{"source": headers.Get("X-Source"), "added": headers.Get("X-Added"), "ua": headers.Get("User-Agent")}
		if !maps.Equal(got, want) || headers.Get("Authorization") != "Bearer relay-key" {
			t.Fatalf("%s headers %v, want %v", operation, got, want)
		}
		if ua, known := upstreamUserAgentAudit(ctx); !known || ua != got["ua"] {
			t.Fatalf("%s audit %q", operation, ua)
		}
	}
	setTestUpstreamHeaders(t, map[string]string{"X-Source": "global", "X-Added": "new", "User-Agent": "global/1"})
	global := map[string]string{"source": "global", "added": "new", "ua": "global/1"}
	local := map[string]string{"source": "account", "added": "", "ua": "account/1"}
	run("responses", global)
	run("compact", global)
	run("billing", local)
	setTestUpstreamHeaders(t, nil)
	run("responses", local)
}

func TestUpstreamHeaderOverridesRelayWebsocket(t *testing.T) {
	resetOpenAIResponsesWebsocketPool()
	t.Cleanup(resetOpenAIResponsesWebsocketPool)
	seen := make(chan string, 4)
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer relay-key" || r.Header.Get("OpenAI-Beta") != openAIResponsesWebsocketBetaHeader {
			t.Error("WS protocol or authentication changed")
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
			seen <- r.Header.Get("X-Source")
			if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed","response":{"id":"resp_one","output":[]}}`)); err != nil {
				return
			}
		}
	}))
	defer server.Close()
	account := &auth.Account{DBID: 9793, UpstreamType: auth.UpstreamOpenAIResponses, BaseURL: server.URL, APIKey: "relay-key",
		ResponsesUpstreamTransport: auth.OpenAIResponsesTransportWebsocket, CustomHeaders: map[string]string{"X-Source": "account"}}
	for _, step := range []struct{ value, prevID, want string }{
		{"first", "", "first"}, {"second", "resp_one", "first"}, {"second", "", "second"}, {"", "", "account"},
	} {
		var values map[string]string
		if step.value != "" {
			values = map[string]string{"X-Source": step.value, "OpenAI-Beta": "http-only"}
		}
		setTestUpstreamHeaders(t, values)
		body := []byte(fmt.Sprintf(`{"model":"gpt-5.5","input":"hi","previous_response_id":%q}`, step.prevID))
		resp, err := ExecuteOpenAIResponsesRequest(t.Context(), account, body, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		_, err = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if got := <-seen; got != step.want {
			t.Fatalf("handshake header %q, want %q", got, step.want)
		}
	}
}

func TestUpstreamHeaderOverridesExpireUnusedWSScopes(t *testing.T) {
	pool := newOpenAIResponsesWSPool()
	spec := openAIResponsesWSSpec{accountID: 979, headerScope: "old"}
	expired := &openAIResponsesWSConn{spec: spec, created: time.Now().Add(-2 * openAIResponsesWSMaxAge)}
	current := &openAIResponsesWSConn{spec: spec, created: time.Now()}
	pool.conns = []*openAIResponsesWSConn{expired, current}
	spec.headerScope = "new"
	pool.retireStale(spec)
	if !expired.dead || current.dead {
		t.Fatal("only expired, idle connections should retire on a header change")
	}
}
