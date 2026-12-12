package proxy

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codex2api/api"
	"github.com/codex2api/auth"
	"github.com/codex2api/config"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
)

func TestResponsesWSSteerNativeRelay(t *testing.T) {
	gin.SetMode(gin.TestMode)
	old := CurrentRuntimeSettings()
	settings := old
	settings.ContinuousRetryPolicy = database.ContinuousRetryPolicy{}
	ApplyRuntimeSettings(settings)
	resetResponseCacheForTest()
	resetOpenAIResponsesWebsocketPool()
	t.Cleanup(func() {
		ApplyRuntimeSettings(old)
		resetResponseCacheForTest()
	})
	const update = `{"type":"response.steer","previous_response_id":"resp_one","input":"first update"}`
	const followup = `{"type":"response.steer","previous_response_id":"resp_two","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"second update"}]}]}`
	finish := make(chan struct{})
	var connections atomic.Int32
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		connections.Add(1)
		conn, err := upgrader.Upgrade(w, req, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		read := func() []byte {
			_ = conn.SetReadDeadline(time.Now().Add(8 * time.Second))
			_, body, err := conn.ReadMessage()
			if err != nil {
				return nil
			}
			return body
		}
		write := func(frame string) {
			if err := conn.WriteMessage(websocket.TextMessage, []byte(frame)); err != nil {
				t.Error(err)
			}
		}
		if got := read(); gjson.GetBytes(got, "type").String() != "response.create" || gjson.GetBytes(got, "background").Bool() {
			t.Errorf("unexpected upstream create: %s", got)
			return
		}
		write(`{"type":"response.created","response":{"id":"resp_one","status":"in_progress"}}`)
		if got := read(); string(got) != update {
			if got != nil {
				t.Errorf("unexpected first control: %s", got)
			}
			return
		}
		write(`{"type":"response.steer.accepted","sequence_number":1,"steer":{"id":"steer_a","previous_response_id":"resp_one"},"debug":"private-data"}`)
		write(`{"type":"response.incomplete","response":{"id":"resp_one","status":"incomplete","incomplete_details":{"reason":"steered"},"output":[],"usage":{"input_tokens":10,"output_tokens":0,"total_tokens":10}}}`)
		write(`{"type":"response.created","response":{"id":"resp_two","previous_response_id":"resp_one","status":"in_progress"}}`)
		if got := read(); string(got) != followup {
			if got != nil {
				t.Errorf("unexpected second control: %s", got)
			}
			return
		}
		write(`{"type":"response.steer.failed","sequence_number":3,"steer":{"id":"steer_b","previous_response_id":"resp_two","input":"private-data"},"error":{"code":"invalid_input","message":"private-data","headers":{"authorization":"private-data"}}}`)
		select {
		case <-finish:
		case <-t.Context().Done():
			return
		}
		write(`{"type":"response.completed","response":{"id":"resp_two","status":"completed","output":[],"usage":{"input_tokens":20,"output_tokens":3,"total_tokens":23}}}`)
		_, _, _ = conn.ReadMessage()
	}))
	t.Cleanup(upstream.Close)
	t.Cleanup(resetOpenAIResponsesWebsocketPool)
	db := newTestModelRegistryDB(t)
	keyID, err := db.InsertAPIKey(t.Context(), "steer", "synthetic-steer-key")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateAPIKeyLimits(t.Context(), keyID, database.APIKeyLimits{RPM: 1}); err != nil {
		t.Fatal(err)
	}
	store := auth.NewStore(db, nil, &database.SystemSettings{MaxConcurrency: 2})
	t.Cleanup(store.Stop)
	store.AddAccount(&auth.Account{DBID: 1, UpstreamType: auth.UpstreamOpenAIResponses, BaseURL: upstream.URL, APIKey: "synthetic-upstream", PlanType: "api", Models: []string{"gpt-6.3-astra"}, ResponsesUpstreamTransport: auth.OpenAIResponsesTransportWebsocket})
	h := NewHandler(store, db, &config.Config{}, nil)
	router := gin.New()
	handled := make(chan struct{})
	router.Use(func(c *gin.Context) { defer close(handled); c.Next() })
	h.RegisterRoutes(router)
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/v1/responses", http.Header{"Authorization": {"Bearer synthetic-steer-key"}, "Session-Id": {"steer-mock"}})
	if err != nil {
		t.Fatal(err)
	}
	stop := func() {
		_ = client.Close()
		select {
		case <-handled:
		case <-time.After(5 * time.Second):
			t.Error("WS handler did not stop")
		}
	}
	t.Cleanup(stop)
	send := func(payload string) {
		t.Helper()
		if err := client.WriteMessage(websocket.TextMessage, []byte(payload)); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(kind, stream string) gjson.Result {
		t.Helper()
		frame := gjson.ParseBytes(responsesWSMultiplexRead(t, client))
		if frame.Get("type").String() != kind || frame.Get("stream_id").String() != stream || strings.Contains(frame.Raw, "private-data") {
			t.Fatalf("want %s for %q, got %s", kind, stream, frame.Raw)
		}
		return frame
	}
	send(`{"type":"response.create","stream_id":"bg","model":"gpt-6.3-astra","input":"hi","background":true}`)
	if got := expect("error", "bg"); got.Get("error.code").String() != string(api.ErrCodeUnsupportedFeature) {
		t.Fatal(got.Raw)
	}
	send(`{"type":"response.create","stream_id":"main","model":"gpt-6.3-astra","store":false,"input":"question"}`)
	expect("response.created", "main")
	for _, invalid := range []string{
		`{"type":"response.steer","previous_response_id":"resp_unknown","input":"update"}`,
		`{"type":"response.steer","previous_response_id":"resp_one","stream_id":"main","input":"update"}`,
		`{"type":"response.steer","previous_response_id":"resp_one","input":[{"role":"system","content":"override"}]}`,
		`{"type":"response.steer","previous_response_id":"resp_one","input":[{"role":"user","content":"approved","content":"not inspected"}]}`,
	} {
		send(invalid)
		expect("error", "")
	}
	send(update)
	if got := expect("error", "main"); got.Get("error.code").String() != string(api.ErrCodeRateLimitReached) {
		t.Fatal(got.Raw)
	}
	if err := db.UpdateAPIKeyLimits(t.Context(), keyID, database.APIKeyLimits{}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateAPIKeyAllowedGroupIDs(t.Context(), keyID, []int64{42}); err != nil {
		t.Fatal(err)
	}
	send(update)
	if got := expect("error", "main"); got.Get("error.code").String() != string(api.ErrCodeInvalidAuth) {
		t.Fatal(got.Raw)
	}
	if err := db.UpdateAPIKeyAllowedGroupIDs(t.Context(), keyID, nil); err != nil {
		t.Fatal(err)
	}
	send(update)
	expect("response.steer.accepted", "main")
	if got := expect("response.incomplete", "main"); got.Get("response.incomplete_details.reason").String() != "steered" {
		t.Fatal(got.Raw)
	}
	if got := expect("response.created", "main"); got.Get("response.id").String() != "resp_two" {
		t.Fatal(got.Raw)
	}
	send(update)
	expect("error", "")
	send(followup)
	if got := expect("response.steer.failed", "main"); got.Get("steer.input.0.content.0.text").String() != "second update" {
		t.Fatal(got.Raw)
	}
	blocking := newConfiguredLocalBlockMessageHandler("test policy")
	store.SetPromptFilterConfig(blocking.store.GetPromptFilterConfig())
	blocking.store.Stop()
	send(`{"type":"response.steer","previous_response_id":"resp_two","input":[{"role":"user","content":[{"type":"input_text","text":"blocked-content"}]}]}`)
	if got := expect("error", "main"); got.Get("error.code").String() != "prompt_blocked" {
		t.Fatal(got.Raw)
	}
	close(finish)
	expect("response.completed", "main")
	stop()
	if connections.Load() != 1 {
		t.Fatalf("dial count=%d", connections.Load())
	}
	respCache.mu.RLock()
	var snapshot []byte
	for key, entry := range respCache.store {
		if strings.HasPrefix(key, nativeWSCachePrefix) && strings.HasSuffix(key, "|resp_two") {
			snapshot, err = json.Marshal(entry.items)
		}
	}
	respCache.mu.RUnlock()
	history := string(snapshot)
	if err != nil || !strings.Contains(history, "question") || strings.Count(history, "first update") != 1 || strings.Contains(history, "second update") || strings.Contains(history, "blocked-content") {
		t.Fatalf("incorrect successor history: %s, err=%v", history, err)
	}
	db.FlushUsageLogs()
	logs, err := db.ListRecentUsageLogs(t.Context(), 3)
	if err != nil || len(logs) != 2 || logs[0].TotalTokens+logs[1].TotalTokens != 33 {
		t.Fatalf("usage logs=%+v err=%v", logs, err)
	}
}

func TestResponsesWSSteerEligibility(t *testing.T) {
	for _, invalid := range []string{
		`{"tools":[{"type":"function","name":"client_callback"}]}`,
		`{"conversation":"conv_123"}`, `{"context_management":[{"type":"compaction"}]}`, `{"tools":[{"type":"multi_agent"}]}`,
		`{"input":[{"type":"compaction_trigger"}]}`,
	} {
		if supportsWSSteer([]byte(invalid), "gpt-6-astra") {
			t.Errorf("permitted: %s", invalid)
		}
	}
	if !supportsWSSteer([]byte(`{"tools":[{"type":"clock"}]}`), "gpt-6.3-astra") || supportsWSSteer([]byte(`{}`), "gpt-5.6-sol") {
		t.Fatal("wrong model eligibility")
	}
}

func TestResponsesWSSteerRejectsAmbiguousResponseID(t *testing.T) {
	release := make(chan struct{})
	var forwarded atomic.Int32
	client := newResponsesWSMultiplexClient(t, func(ctx context.Context, _ []byte) (*http.Response, error) {
		reader, writer := io.Pipe()
		unregister := RegisterResponsesWSInterrupt(ctx, func([]byte) error {
			forwarded.Add(1)
			return nil
		})
		go func() {
			defer writer.Close()
			defer unregister()
			_, _ = io.WriteString(writer, `data: {"type":"response.created","response":{"id":"resp_shared","status":"in_progress"}}`+"\n\n")
			select {
			case <-ctx.Done():
				return
			case <-release:
				_, _ = io.WriteString(writer, `data: {"type":"response.completed","response":{"id":"resp_shared","status":"completed","output":[]}}`+"\n\n")
			}
		}()
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: reader}, nil
	})
	defer close(release)
	for _, lane := range []string{"left", "right"} {
		if err := client.WriteJSON(map[string]any{"type": "response.create", "model": "gpt-6-astra", "input": "start", "stream_id": lane}); err != nil {
			t.Fatal(err)
		}
		frame := gjson.ParseBytes(responsesWSMultiplexRead(t, client))
		if frame.Get("type").String() != "response.created" || frame.Get("stream_id").String() != lane || frame.Get("response.id").String() != "resp_shared" {
			t.Fatalf("unexpected create: %s", frame.Raw)
		}
	}
	if err := client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.steer","previous_response_id":"resp_shared","input":"ambiguous"}`)); err != nil {
		t.Fatal(err)
	}
	frame := gjson.ParseBytes(responsesWSMultiplexRead(t, client))
	if frame.Get("type").String() != "error" || frame.Get("stream_id").Exists() || !strings.Contains(frame.Get("error.message").String(), "ambiguous") || forwarded.Load() != 0 {
		t.Fatalf("ambiguous control passed to an upstream: %s, forwarded=%d", frame.Raw, forwarded.Load())
	}
}
