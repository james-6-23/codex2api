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
	"sync/atomic"
	"testing"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/config"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
)

func TestOpenAIResponsesAPIIdentityReconnectKeepsLiveContinuationWithoutReplay(t *testing.T) {
	for _, history := range []string{"missing", "over-replay-limit"} {
		t.Run(history, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			oldRuntime := CurrentRuntimeSettings()
			settings := oldRuntime
			settings.CodexWSSilentRetry = false
			settings.ContinuousRetryPolicy = database.ContinuousRetryPolicy{}
			ApplyRuntimeSettings(settings)
			resetResponseCacheForTest()
			resetOpenAIResponsesWebsocketPool()
			t.Cleanup(func() {
				ApplyRuntimeSettings(oldRuntime)
				resetResponseCacheForTest()
			})
			type observation struct {
				connection int32
				headers    http.Header
				body       []byte
			}
			seen := make(chan observation, 8)
			var upgrades atomic.Int32
			upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := upgrader.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer conn.Close()
				id := upgrades.Add(1)
				headers := r.Header.Clone()
				hasParent := false
				for {
					_, body, err := conn.ReadMessage()
					if err != nil {
						return
					}
					seen <- observation{id, headers, body}
					responseID := "resp_identity_parent"
					if prev := gjson.GetBytes(body, "previous_response_id").String(); prev != "" {
						if !hasParent || prev != "resp_identity_parent" {
							_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.failed","response":{"status":"failed","error":{"code":"previous_response_not_found","message":"Previous response not found on this socket."}}}`))
							continue
						}
						responseID = "resp_identity_child"
					}
					hasParent = true
					_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed","response":{"id":"`+responseID+`","status":"completed","output":[]}}`))
				}
			}))
			t.Cleanup(upstream.Close)
			t.Cleanup(resetOpenAIResponsesWebsocketPool)
			store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 2})
			t.Cleanup(store.Stop)
			account := apiIdentityTestAccount(upstream.URL)
			account.Models = []string{"gpt-5.5"}
			account.ResponsesUpstreamTransport = auth.OpenAIResponsesTransportWebsocket
			store.AddAccount(account)
			handler := NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil)
			router := gin.New()
			handler.RegisterRoutes(router)
			server := httptest.NewServer(router)
			t.Cleanup(server.Close)
			connect := func(requestID string) *websocket.Conn {
				t.Helper()
				client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/v1/responses",
					http.Header{strictResponsesCompatibilityHeader: {"true"}, "Session-Id": {"identity-continuation"},
						"User-Agent": {"ordinary-api-client/1.0"}, "Chatgpt-Account-Id": {"caller-account"}, "X-Client-Request-Id": {requestID}})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = client.Close() })
				return client
			}
			if history == "over-replay-limit" {
				cacheConfig := defaultResponseCacheConfig()
				cacheConfig.reconstructMaxBytes = 1
				configureResponseCacheForTest(cacheConfig)
			}
			first := connect("root-request")
			assertNativeWSSuccess(t, nativeWSTurn(t, first, `{"input":[{"role":"user","content":"parent context exceeds one byte"}]}`))
			deadline := time.After(3 * time.Second)
			tick := time.NewTicker(time.Millisecond)
			defer tick.Stop()
			for account.GetActiveRequests() != 0 {
				select {
				case <-deadline:
					t.Fatal("parent request did not release")
				case <-tick.C:
				}
			}
			first.Close()
			if history == "missing" {
				// Evict replay history only; the producing upstream socket stays live.
				resetResponseCacheForTest()
			}
			respCache.mu.RLock()
			cached := len(respCache.store)
			respCache.mu.RUnlock()
			if cached != 0 {
				t.Fatalf("test requires unavailable replay history, got %d entries", cached)
			}
			second := connect("child-request")
			assertNativeWSSuccess(t, nativeWSTurn(t, second, `{"previous_response_id":"resp_identity_parent","input":[{"role":"user","content":"child"}]}`))
			parent, child := <-seen, <-seen
			if upgrades.Load() != 1 || parent.connection != child.connection {
				t.Fatal("continuation replaced its live upstream socket")
			}
			if child.headers.Get("X-Client-Request-Id") != "root-request" || child.headers.Get("Chatgpt-Account-Id") != "caller-account" {
				t.Fatalf("immutable parent handshake changed: %v", child.headers)
			}
			if gjson.GetBytes(child.body, "previous_response_id").String() != "resp_identity_parent" ||
				gjson.GetBytes(child.body, "input.#").Int() != 1 || bytes.Contains(child.body, []byte("parent context")) {
				t.Fatalf("healthy continuation was replayed or rewritten: %s", child.body)
			}
			select {
			case extra := <-seen:
				t.Fatalf("unexpected replay request: %s", extra.body)
			default:
			}
			// An unrelated root request must still use its own handshake ID.
			third := connect("unrelated-request")
			assertNativeWSSuccess(t, nativeWSTurn(t, third, `{"input":[{"role":"user","content":"new root"}]}`))
			unrelated := <-seen
			if unrelated.connection == parent.connection || unrelated.headers.Get("X-Client-Request-Id") != "unrelated-request" {
				t.Fatal("standalone request reused a different handshake ID")
			}
		})
	}
}

func TestOpenAIResponsesAPIIdentityContinuationDoesNotCrossIdentity(t *testing.T) {
	for _, header := range []string{
		"Chatgpt-Account-Id", "OpenAI-Organization", "OpenAI-Project", "User-Agent",
		"X-Codex-Installation-Id", "Session-Id", "Idempotency-Key", CodexExcludeStreamFieldsHeader,
	} {
		t.Run(header, func(t *testing.T) {
			resetOpenAIResponsesWebsocketPool()
			var upgrades atomic.Int32
			seen := make(chan http.Header, 2)
			upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := upgrader.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer conn.Close()
				upgrades.Add(1)
				seen <- r.Header.Clone()
				for {
					if _, _, err := conn.ReadMessage(); err != nil {
						return
					}
					_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed","response":{"id":"resp_scope_parent","output":[]}}`))
				}
			}))
			t.Cleanup(upstream.Close)
			t.Cleanup(resetOpenAIResponsesWebsocketPool)
			account := apiIdentityTestAccount(upstream.URL)
			account.ResponsesUpstreamTransport = auth.OpenAIResponsesTransportWebsocket
			headers := http.Header{}
			headers.Set("X-Client-Request-Id", "parent")
			headers.Set(header, "first")
			call := func(body string) {
				t.Helper()
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				resp, err := ExecuteOpenAIResponsesRequest(ctx, account, []byte(body), "", headers)
				if err != nil {
					t.Fatal(err)
				}
				_, err = io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				if err != nil {
					t.Fatal(err)
				}
			}
			call(`{"model":"gpt-4.1-direct","store":false,"input":"parent"}`)
			headers.Set("X-Client-Request-Id", "child")
			headers.Set(header, "second")
			call(`{"model":"gpt-4.1-direct","store":false,"previous_response_id":"resp_scope_parent","input":"child"}`)
			if upgrades.Load() != 2 {
				t.Fatalf("changed %s reused parent's handshake", header)
			}
			<-seen
			child := <-seen
			if child.Get(header) != "second" || child.Get("X-Client-Request-Id") != "child" {
				t.Fatalf("changed identity not present in new handshake: %v", child)
			}
		})
	}
}

func TestOpenAIResponsesAPIIdentityContinuationWaitsForBusyParent(t *testing.T) {
	pool := newOpenAIResponsesWSPool()
	original := openAIResponsesWSSpec{accountID: 42, identityMode: auth.ResponsesIdentityModeAPI,
		headers: http.Header{"User-Agent": {"caller"}, "X-Client-Request-Id": {"parent"}}}
	parent := &openAIResponsesWSConn{spec: original, created: time.Now(), busy: true}
	pool.conns = append(pool.conns, parent)
	pool.bind(parent, "resp_busy")
	child := original
	child.headers = original.headers.Clone()
	child.headers.Set("X-Client-Request-Id", "child")
	before := original.headers.Clone()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		got, handshake, err := pool.acquire(ctx, child, "resp_busy")
		if err == nil && (got != parent || handshake != nil) {
			err = fmt.Errorf("continuation did not acquire its original parent")
		}
		done <- err
	}()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		pool.mu.Lock()
		waiting := len(parent.waiters) > 0
		pool.mu.Unlock()
		if waiting {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("continuation did not wait for busy parent: %v", err)
		case <-ctx.Done():
			t.Fatal("continuation did not register a parent waiter")
		case <-tick.C:
		}
	}
	pool.release(parent)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(parent.spec.headers, before) {
		t.Fatal("continuation relabeled the live parent's handshake")
	}
	if child.headers.Get("X-Client-Request-Id") != "child" {
		t.Fatal("continuation changed caller-owned headers")
	}
}
