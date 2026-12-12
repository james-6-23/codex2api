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

	"github.com/codex2api/auth"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
)

const persistentControls = `"model":"gpt-6.3-astra","store":false,"reasoning":{"experimental":{"persistent":{"deadline":"24h"}}},"tools":[{"type":"clock"}]`

var persistentOutput = []string{
	`{"type":"reasoning_deadline","id":"rd_1","deadline":"2026-12-08T14:00:00Z","reason":"activated"}`,
	`{"type":"current_time_reminder","id":"ctr_1","current_time":"2026-12-07T14:00:00Z"}`,
	`{"type":"reasoning","id":"rs_1","encrypted_content":"gAAAAfixture","summary":[]}`,
	`{"type":"clock_call","id":"cc_1","call_id":"call_1"}`,
	`{"type":"clock_call_output","id":"cco_1","call_id":"call_1","output":"2026-12-07T14:20:00Z"}`,
	`{"type":"message","id":"msg_1","role":"assistant","phase":"commentary","content":[{"type":"output_text","text":"Working"}]}`,
	`{"type":"function_call","call_id":"call_2","name":"check","arguments":"{}"}`,
}

const persistentTail = `{"type":"function_call_output","call_id":"call_2","output":"ok"},{"type":"configuration_update","reasoning":{"experimental":{"persistent":{"deadline":"24h"}}}}`

type persistentCommitWriter struct {
	gin.ResponseWriter
	owner   string
	pending bool
}

func (w *persistentCommitWriter) Write(p []byte) (int, error) {
	if strings.Contains(string(p), "resp_persistent") {
		nativeWSCommits.Lock()
		w.pending = nativeWSCommits.pending[responseCacheStoreKey(w.owner, "resp_persistent")] != nil
		nativeWSCommits.Unlock()
	}
	return w.ResponseWriter.Write(p)
}

func assertPersistentReplay(t *testing.T, body []byte) {
	t.Helper()
	root := gjson.ParseBytes(body)
	items := root.Get("input").Array()
	if root.Get("previous_response_id").Exists() || root.Get("reasoning.effort").Exists() || root.Get("reasoning.experimental.persistent.deadline").String() != "24h" || root.Get("tools.0.type").String() != "clock" {
		t.Fatalf("lost controls in %s", body)
	}
	if len(items) != len(persistentOutput)+3 || items[0].Get("content").String() != "root" {
		t.Fatalf("unexpected replay: %s", body)
	}
	for i, raw := range persistentOutput {
		want, ok := canonicalResponsesHTTPReplayItem([]byte(raw))
		got, valid := canonicalResponsesHTTPReplayItem([]byte(items[i+1].Raw))
		if !ok || !valid || string(got) != string(want) {
			t.Fatalf("item %d = %s, want %s", i+1, got, want)
		}
	}
	if items[len(items)-2].Get("call_id").String() != "call_2" || items[len(items)-1].Get("reasoning.experimental.persistent.deadline").String() != "24h" {
		t.Fatalf("tool output/update out of order: %s", body)
	}
}

func TestPersistentCodexHTTPHistory(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, stream := range []bool{false, true} {
		t.Run("stream="+boolString(stream), func(t *testing.T) {
			resetResponseCacheForTest()
			t.Cleanup(resetResponseCacheForTest)
			oldRuntime, oldResin := CurrentRuntimeSettings(), resinCfg.Load()
			settings := DefaultRuntimeSettings()
			settings.CodexForceWebsocket = false
			ApplyRuntimeSettings(settings)
			t.Cleanup(func() {
				ApplyRuntimeSettings(oldRuntime)
				resinCfg.Store(oldResin)
			})
			var calls atomic.Int32
			seen := make(chan []byte, 6)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				seen <- readUpstreamRequestBody(r)
				w.Header().Set("Content-Type", "text/event-stream")
				if calls.Add(1) == 1 {
					_, _ = io.WriteString(w, wsContextTestSSE("resp_persistent", persistentOutput...))
				} else {
					_, _ = io.WriteString(w, wsContextTestSSE("resp_result"))
				}
			}))
			defer upstream.Close()
			SetResinConfig(&ResinConfig{BaseURL: upstream.URL, PlatformName: "test"})
			store := newContinuationCodexStore()
			defer store.Stop()
			h := NewHandler(store, nil, nil, nil)
			var firstWriter *persistentCommitWriter
			send := func(key, fields string) *httptest.ResponseRecorder {
				return invokeResponsesHandlerWithContext(t, func(c *gin.Context) {
					c.Request.Header.Set("Authorization", "Bearer "+key)
					if firstWriter == nil {
						owner := persistentHTTPPrefix + responsesWSLineageScope(c, requestSessionIdentity{}, h.db.RuntimeCacheScope())
						firstWriter = &persistentCommitWriter{ResponseWriter: c.Writer, owner: owner}
						c.Writer = firstWriter
					}
				}, h.Responses, []byte("{"+persistentControls+`,"stream":`+boolString(stream)+","+fields+"}"))
			}
			first := send("alpha", `"input":"root"`)
			if first.Code != http.StatusOK || calls.Load() != 1 {
				t.Fatalf("first: %d %s", first.Code, first.Body.String())
			}
			if !firstWriter.pending {
				t.Fatal("terminal response was visible before its commit barrier")
			}
			<-seen
			const tail = `"previous_response_id":"resp_persistent","input":[` + persistentTail + `]`
			if other := send("other", tail); other.Code != http.StatusConflict || calls.Load() != 1 {
				t.Fatalf("cross-key replay: %d %s", other.Code, other.Body.String())
			}
			if second := send("alpha", tail); second.Code != http.StatusOK || calls.Load() != 2 {
				t.Fatalf("second: %d %s", second.Code, second.Body.String())
			}
			assertPersistentReplay(t, <-seen)
			account := store.FindByID(1)
			account.Mu().Lock()
			account.CredentialGeneration++
			account.Mu().Unlock()
			if rotated := send("alpha", tail); rotated.Code != http.StatusConflict || calls.Load() != 2 {
				t.Fatalf("rotated credential replay: %d %s", rotated.Code, rotated.Body.String())
			}
			// Stateless clients can replay the entire ordered output directly.
			clientInput := `"input":[{"role":"user","content":"root"},` + strings.Join(persistentOutput, ",") + "," + persistentTail + "]"
			if direct := send("other", clientInput); direct.Code != 200 || calls.Load() != 3 {
				t.Fatalf("client replay: %d %s", direct.Code, direct.Body.String())
			}
			assertPersistentReplay(t, <-seen)
		})
	}
}

func TestPersistentNativeWSReconnect(t *testing.T) {
	var calls atomic.Int32
	recovered := make(chan []byte, 2)
	fixture := newNativeWSFixture(t, func(ctx context.Context, body []byte) (*http.Response, error) {
		switch calls.Add(1) {
		case 1:
			return nativeWSResponse("resp_persistent", persistentOutput...), nil
		case 2:
			return nil, nativeWSContinuationError("binding_lost")
		default:
			recovered <- body
			return nativeWSResponse("resp_resumed"), nil
		}
	})
	send := func(conn *websocket.Conn, fields string) {
		t.Helper()
		raw := `{"type":"response.create",` + persistentControls + "," + fields + "}"
		if err := conn.WriteMessage(websocket.TextMessage, []byte(raw)); err != nil {
			t.Fatal(err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		assertNativeWSSuccess(t, readResponsesWSTerminalEvent(t, conn))
	}
	conn := fixture.connect(t)
	send(conn, `"input":"root"`)
	_ = conn.Close()
	send(fixture.connect(t), `"previous_response_id":"resp_persistent","input":[`+persistentTail+`]`)
	if calls.Load() != 3 {
		t.Fatalf("unexpected attempts %d", calls.Load())
	}
	assertPersistentReplay(t, <-recovered)
}

func TestPersistentHistoryWritePolicyAndBudget(t *testing.T) {
	resetResponseCacheForTest()
	t.Cleanup(resetResponseCacheForTest)
	cfg := defaultResponseCacheConfig()
	cfg.writePolicy = database.ResponseCacheWritePolicyOnDemand
	configureResponseCacheForTest(cfg)
	const key = "key:1"
	history := nativeWSCompletedContext{owner: persistentHTTPPrefix + "test", input: `[{"role":"user","content":"root"}]`, completed: []byte(`{"response":{"id":"resp_test","output":[` + strings.Join(persistentOutput, ",") + `]}}`), provenance: nativeWSAccountProvenance(&auth.Account{DBID: 11, CredentialGeneration: 1})}
	cacheCodexHTTPHistory(key, history, false)
	if lookupCodexHTTPHistory(key, history.owner, "resp_test").Kind != responseCacheLookupMiss {
		t.Fatal("unqualified owner populated history")
	}
	cacheCodexHTTPHistory(key, history, false)
	if got := lookupCodexHTTPHistory(key, history.owner, "resp_test"); got.Kind != responseCacheLookupHit || len(got.Items) != 8 {
		t.Fatalf("incomplete cache hit: %v", got.Kind)
	}
	const next = `{"previous_response_id":"resp_test","input":"next"}`
	cfg.maxItems = 8
	configureResponseCacheForTest(cfg)
	if got := prepareResponsesBodyWithHistory([]byte(next), key, history.owner); got.CacheLookup.Kind != responseCacheLookupReconstructionTooLarge || got.CacheLookup.nativeProvenance == nil {
		t.Fatal("persistent reconstruction exceeded the item budget or lost provenance")
	}
	items := lookupCodexHTTPHistory(key, history.owner, "resp_test").Items
	cfg.maxItems = 9
	cfg.reconstructMaxBytes = responseContextLogicalBytes(items) + int64(len(`{"role":"user","content":"next"}`))
	configureResponseCacheForTest(cfg)
	if got := prepareResponsesBodyWithHistory([]byte(next), key, history.owner); got.CacheLookup.Kind != responseCacheLookupHit {
		t.Fatal("rejected reconstruction at the exact byte limit")
	}
	cfg.reconstructMaxBytes--
	configureResponseCacheForTest(cfg)
	if got := prepareResponsesBodyWithHistory([]byte(next), key, history.owner); got.CacheLookup.Kind != responseCacheLookupReconstructionTooLarge {
		t.Fatal("persistent reconstruction exceeded the byte budget")
	}
	cfg.maxItems = 2
	configureResponseCacheForTest(cfg)
	cacheCodexHTTPHistory(key, history, false)
	if got := lookupCodexHTTPHistory(key, history.owner, "resp_test"); got.Kind == responseCacheLookupHit {
		t.Fatal("tail-trimmed persistent history was published")
	}
}

func TestPersistentHistoryKeepsPendingCalls(t *testing.T) {
	input := `"input":[` + persistentOutput[3] + "," + persistentOutput[6] + `]`
	for _, model := range []string{"gpt-6.3-astra", "gpt-6.3-astra-2026-12-07", "gpt-5.5"} {
		body := []byte("{" + strings.Replace(persistentControls, "gpt-6.3-astra", model, 1) + "," + input + "}")
		got, _ := PrepareResponsesBody(body)
		if model == "gpt-5.5" {
			if !strings.Contains(string(got), "[tool output was not recorded]") {
				t.Fatal("ordinary function-call repair changed on another model")
			}
		} else if gjson.GetBytes(got, "input.#").Int() != 2 || strings.Contains(string(got), "_call_output") {
			t.Fatalf("invented output during persistent replay: %s", got)
		}
	}
}

func TestPersistentDeadlineValidationAndExpiration(t *testing.T) {
	for _, deadline := range []string{`"2h"`, "false", "5", "null"} {
		body := []byte("{" + strings.Replace(persistentControls, `"24h"`, deadline, 1) + "}")
		if _, _, err := prepareOpenAIModelControls(context.Background(), body); err == nil || StatusCodeFromError(err) != 400 {
			t.Fatalf("accepted invalid deadline %s", deadline)
		}
	}
	expired := strings.Replace(emptyIncompleteTerminalEvent, "max_output_tokens", "reasoning_deadline_exceeded", 1)
	if isEmptyIncompleteResponseBody([]byte(gjson.Get(expired, "response").Raw)) {
		t.Fatal("expired background response would be retried")
	}
	for _, stream := range []bool{true, false} {
		h, calls := newChatStreamTerminalTestHandler(t, []string{expired})
		response := invokeResponsesWithBody(t, h, "{"+persistentControls+`,"input":"run","stream":`+boolString(stream)+"}")
		if response.Code != 200 || !strings.Contains(response.Body.String(), "reasoning_deadline_exceeded") || calls.Load() != 1 {
			t.Fatalf("expiry was retried or changed: %d %s calls=%d", response.Code, response.Body.String(), calls.Load())
		}
	}
}

func TestPersistentWSHistoryRequiresOriginalCredentials(t *testing.T) {
	origin := &auth.Account{DBID: 1, CredentialGeneration: 1}
	previous := &responseCacheLookupResult{nativeProvenance: nativeWSAccountProvenance(origin), Items: []json.RawMessage{json.RawMessage(persistentOutput[0])}}
	source := &responsesWSReplaySource{owner: nativeWSCachePrefix + "test", previous: previous, precomputed: true, input: "[" + persistentOutput[0] + "]"}
	source.setAccount(origin)
	if source.Input() == "" {
		t.Fatal("same-credential timing history unavailable")
	}
	recovered := newResponsesWSReplaySourceFromRecovery(source.Input(), source)
	recovered.setAccount(origin)
	again := newResponsesWSReplaySourceFromRecovery(recovered.Input(), recovered)
	for _, acc := range []*auth.Account{{DBID: 2, CredentialGeneration: 1}, {DBID: 1, CredentialGeneration: 2}} {
		if persistentWSHistoryError(previous, acc) == nil {
			t.Fatal("timing replay accepted credentials from a different origin")
		}
		for _, replay := range []*responsesWSReplaySource{source, recovered, again} {
			replay.setAccount(acc)
			if replay.Input() != "" || replay.err == nil {
				t.Fatal("timing replay lost its original credentials during recovery")
			}
		}
	}
}
