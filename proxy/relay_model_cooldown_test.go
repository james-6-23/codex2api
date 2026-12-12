package proxy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/cache"
	"github.com/codex2api/config"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
)

// The writer and reader share only runtime cache. The reader has not yet
// received a scheduler-outbox update for the upstream's 429.
func newCooledRelayReplica(t *testing.T, baseURL, mapping string) (*Handler, *auth.Account) {
	t.Helper()
	tc := cache.NewMemory(8)
	t.Cleanup(func() { _ = tc.Close() })
	settings := &database.SystemSettings{MaxConcurrency: 2, RelayModelCooldownMode: database.ModelCooldownModeFixed, RelayModelCooldownSeconds: 60}
	writer, reader := auth.NewStore(nil, tc, settings), auth.NewStore(nil, tc, settings)
	t.Cleanup(writer.Stop)
	t.Cleanup(reader.Stop)
	newRelay := func() *auth.Account {
		return &auth.Account{
			DBID: 41, UpstreamType: auth.UpstreamOpenAIResponses, PlanType: "api",
			APIKey: "synthetic-hot", BaseURL: baseURL, Models: []string{"hot-target", "other-target"},
			ModelMapping: mapping, ResponsesUpstreamTransport: auth.OpenAIResponsesTransportWebsocket,
		}
	}
	local, remote := newRelay(), newRelay()
	writer.AddAccount(local)
	reader.AddAccount(remote)
	Apply429Cooldown(writer, local, nil, nil, "hot-target")
	if !local.IsModelRateLimited("hot-target") || remote.IsModelRateLimited("hot-target") {
		t.Fatal("expected a cooldown on the writing instance only")
	}
	return NewHandler(reader, nil, &config.Config{AllowAnonymousV1: true}, nil), remote
}

func TestMappedRelayCooldownAcrossStores(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := readUpstreamRequestBody(r)
		if r.Header.Get("Authorization") != "Bearer synthetic-backup" || gjson.GetBytes(body, "model").String() != "backup-target" {
			t.Errorf("wrong upstream account or target, body=%s", body)
		}
		if strings.HasSuffix(r.URL.Path, "/compact") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"resp_mapped_compact","object":"response.compaction","output":[{"type":"compaction_summary","summary":"ok"}]}`))
			return
		}
		writePinnedSuccessSSE(w)
	}))
	t.Cleanup(upstream.Close)
	for _, tc := range []struct {
		path, body string
	}{
		{"/v1/responses", `{"model":"client-one","input":"hello","stream":true}`},
		{"/v1/chat/completions", `{"model":"client-one","messages":[{"role":"user","content":"hello"}]}`},
		{"/v1/messages", `{"model":"client-two","max_tokens":20,"messages":[{"role":"user","content":"hello"}]}`},
		{"/v1/responses", `{"model":"gpt-5.5","input":[{"type":"compaction_trigger"}],"stream":true}`},
		{"/v1/responses/compact", `{"model":"gpt-5.5-openai-compact","input":"hello"}`},
	} {
		t.Run(tc.path, func(t *testing.T) {
			// The original alias and compact rule must both beat the ordinary global target.
			h, hot := newCooledRelayReplica(t, upstream.URL, `{"client-*":"hot-target","client-two":"hot-target","gpt-5.5":"other-target","gpt-5.5-openai-compact":"hot-target-openai-compact"}`)
			h.store.SetCodexModelMapping(`{"client-one":"gpt-5.5"}`)
			h.store.AddAccount(&auth.Account{
				DBID: 42, UpstreamType: auth.UpstreamOpenAIResponses, PlanType: "api", BaseURL: upstream.URL,
				APIKey: "synthetic-backup", Models: []string{"backup-target"},
				ModelMapping: `{"client-*":"backup-target","client-two":"backup-target","gpt-5.5-openai-compact":"backup-target"}`,
			})
			const session = "mapped-http-cooldown"
			h.store.BindSessionAffinity(session, hot, "")
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Request.Header.Set("Session-Id", session)
			switch tc.path {
			case "/v1/responses":
				h.Responses(c)
			case "/v1/chat/completions":
				h.ChatCompletions(c)
			case "/v1/messages":
				h.Messages(c)
			case "/v1/responses/compact":
				h.ResponsesCompact(c)
			}
			if recorder.Code != http.StatusOK || !hot.IsModelRateLimited("hot-target") {
				t.Fatalf("expected backup and cached target on the sticky account, status=%d body=%s", recorder.Code, recorder.Body.String())
			}
		})
	}
}

func TestMappedRelayCooldownPinnedAndCanceled(t *testing.T) {
	h, remote := newCooledRelayReplica(t, "https://relay.example", `{"client":"hot-target","other":"other-target"}`)
	c := newChannelTestGin(database.UpstreamChannelCodex)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/responses", nil)
	filter := func(pin *pinnedAccountDispatch) auth.AccountFilter {
		return accountFilterForResponsesModelWithGate("client", "client", false, h.requestModelRateLimitGate(c, "client", pin))
	}
	if !filter(&pinnedAccountDispatch{})(remote) {
		t.Fatal("pinned dispatch must bypass shared cooldowns")
	}
	normal := filter(nil)
	cancel()
	if normal(remote) {
		t.Fatal("canceled request admitted a candidate")
	}
	if reads := h.store.GetSchedulerMetrics().ModelCooldownCacheReads; reads != 0 {
		t.Fatalf("pinned or canceled request read cache %d times", reads)
	}
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	if filter(nil)(remote) || !remote.IsModelRateLimited("hot-target") {
		t.Fatal("ordinary dispatch missed the mapped cooldown")
	}
	if reads := h.store.GetSchedulerMetrics().ModelCooldownCacheReads; reads != 1 {
		t.Fatalf("shared reads = %d, want one for the resolved target", reads)
	}
	if !filter(&pinnedAccountDispatch{})(remote) {
		t.Fatal("pinned dispatch must also bypass the local cooldown")
	}
	if !accountFilterForResponsesModelWithGate("other", "other", false, h.requestModelRateLimitGate(c, "other", nil))(remote) {
		t.Fatal("cooldown leaked to a different model on the same relay")
	}
}

func TestResponsesWSMappedRelayCooldownFailover(t *testing.T) {
	gin.SetMode(gin.TestMode)
	resetOpenAIResponsesWebsocketPool()
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		_, body, err := conn.ReadMessage()
		if err != nil {
			t.Error(err)
			return
		}
		if r.Header.Get("Authorization") != "Bearer synthetic-backup" || gjson.GetBytes(body, "model").String() != "backup-target" {
			t.Errorf("wrong upstream account or target, body=%s", body)
		}
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed","response":{"id":"resp_mapped","status":"completed","output":[]}}`))
	}))
	t.Cleanup(upstream.Close)
	t.Cleanup(resetOpenAIResponsesWebsocketPool)
	h, hot := newCooledRelayReplica(t, upstream.URL, `{"client-*":"hot-target"}`)
	h.store.SetCodexModelMapping(`{"client-one":"gpt-5.5"}`)
	h.store.AddAccount(&auth.Account{
		DBID: 42, UpstreamType: auth.UpstreamOpenAIResponses, PlanType: "api", BaseURL: upstream.URL,
		APIKey: "synthetic-backup", Models: []string{"backup-target"}, ModelMapping: `{"client-*":"backup-target"}`,
		ResponsesUpstreamTransport: auth.OpenAIResponsesTransportWebsocket,
	})
	const session = "mapped-ws-cooldown"
	h.store.BindSessionAffinity(session, hot, "")
	router := gin.New()
	handled := make(chan struct{})
	router.Use(func(c *gin.Context) {
		defer close(handled)
		c.Next()
	})
	h.RegisterRoutes(router)
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/v1/responses", http.Header{"Session-Id": {session}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = client.Close()
		select {
		case <-handled:
		case <-time.After(5 * time.Second):
			t.Error("WebSocket handler did not stop")
		}
	})
	if err := client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","stream_id":"main","model":"client-one","input":"hello"}`)); err != nil {
		t.Fatal(err)
	}
	responsesWSMultiplexReadTerminal(t, client, "main", "resp_mapped")
	if !hot.IsModelRateLimited("hot-target") {
		t.Fatal("sticky account did not observe the mapped cooldown")
	}
}
