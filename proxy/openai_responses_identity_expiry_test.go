package proxy

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/codex2api/auth"
	"github.com/gorilla/websocket"
)

func TestOpenAIResponsesAPIIdentityExpiredBusyParentFinishesBeforeRetirement(t *testing.T) {
	for _, tc := range []struct {
		name         string
		mode         string
		changedID    bool
		cancelWaiter bool
	}{
		{"api-same-request-id", auth.ResponsesIdentityModeAPI, false, true},
		{"api-new-request-id", auth.ResponsesIdentityModeAPI, true, true},
		{"default-codex", "", false, true},
		{"api-wake-after-retirement", auth.ResponsesIdentityModeAPI, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pool := newOpenAIResponsesWSPool()
			release := make(chan struct{})
			var releaseOnce sync.Once
			unblock := func() { releaseOnce.Do(func() { close(release) }) }
			parentClosed := make(chan error, 1)
			var firstConnection sync.Once
			upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := upgrader.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer conn.Close()
				isParent := false
				firstConnection.Do(func() { isParent = true })
				if _, _, err = conn.ReadMessage(); err != nil {
					return
				}
				if err = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.created","response":{"id":"resp_expired_busy"}}`)); err != nil {
					return
				}
				<-release
				_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed","response":{"id":"resp_expired_busy","output":[]}}`))
				_, _, err = conn.ReadMessage()
				if isParent {
					parentClosed <- err
				}
			}))
			t.Cleanup(upstream.Close)
			t.Cleanup(func() {
				unblock()
				pool.mu.Lock()
				conns := append([]*openAIResponsesWSConn(nil), pool.conns...)
				pool.mu.Unlock()
				for _, conn := range conns {
					pool.retire(conn)
				}
			})
			spec := openAIResponsesWSSpec{
				accountID: 42, identityMode: tc.mode, baseURL: upstream.URL,
				wsURL:   "ws" + strings.TrimPrefix(upstream.URL, "http"),
				headers: http.Header{"User-Agent": {"caller"}, "X-Client-Request-Id": {"parent"}},
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			resp, err := pool.roundTrip(ctx, spec, []byte(`{"type":"response.create","model":"test","input":"parent","store":false}`))
			if err != nil {
				t.Fatal(err)
			}
			type streamResult struct {
				body []byte
				err  error
			}
			streamDone := make(chan streamResult, 1)
			go func() {
				body, err := io.ReadAll(resp.Body)
				resp.Body.Close()
				streamDone <- streamResult{body, err}
			}()
			tick := time.NewTicker(time.Millisecond)
			defer tick.Stop()
			var parent *openAIResponsesWSConn
			var originalSocket *websocket.Conn
			var originalHeaders http.Header
			for parent == nil {
				pool.mu.Lock()
				parent = pool.bindings[openAIResponsesWSBindingKey(spec.accountID, "resp_expired_busy")]
				if parent != nil {
					// Simulate a long-running response crossing the max connection age.
					parent.created = time.Now().Add(-2 * openAIResponsesWSMaxAge)
					originalSocket = parent.conn
					originalHeaders = parent.spec.headers.Clone()
				}
				pool.mu.Unlock()
				if parent == nil {
					select {
					case <-ctx.Done():
						t.Fatal("parent response was not bound")
					case <-tick.C:
					}
				}
			}
			child := spec
			child.headers = spec.headers.Clone()
			if tc.changedID {
				child.headers.Set("X-Client-Request-Id", "child")
			}
			waitCtx, cancelWait := context.WithCancel(ctx)
			defer cancelWait()
			type acquireResult struct {
				conn      *openAIResponsesWSConn
				handshake *http.Response
				err       error
			}
			waitDone := make(chan acquireResult, 1)
			go func() {
				conn, handshake, err := pool.acquire(waitCtx, child, "resp_expired_busy")
				waitDone <- acquireResult{conn, handshake, err}
			}()
			for {
				pool.mu.Lock()
				waiting := len(parent.waiters) > 0
				retired := parent.dead || parent.conn != originalSocket
				pool.mu.Unlock()
				if retired {
					t.Fatal("continuation retired its expired but active parent")
				}
				if waiting {
					break
				}
				select {
				case result := <-waitDone:
					t.Fatalf("continuation replaced its busy parent instead of waiting: %v", result.err)
				case <-ctx.Done():
					t.Fatal("continuation did not register a waiter")
				case <-tick.C:
				}
			}
			if tc.cancelWaiter {
				cancelWait()
				result := <-waitDone
				if !errors.Is(result.err, context.Canceled) || result.conn != nil || result.handshake != nil {
					t.Fatalf("waiter cancellation result: %v", result.err)
				}
			}
			pool.mu.Lock()
			unchanged := parent.busy && !parent.dead && parent.conn == originalSocket &&
				pool.bindings[openAIResponsesWSBindingKey(spec.accountID, "resp_expired_busy")] == parent &&
				reflect.DeepEqual(parent.spec.headers, originalHeaders)
			pool.mu.Unlock()
			if !unchanged {
				t.Fatal("waiting continuation changed or retired the active parent")
			}
			select {
			case result := <-streamDone:
				t.Fatalf("active parent ended before completion was allowed: %v, %s", result.err, result.body)
			default:
			}
			unblock()
			select {
			case result := <-streamDone:
				if result.err != nil || !bytes.Contains(result.body, []byte("response.completed")) {
					t.Fatalf("active parent stream was interrupted: %v, %s", result.err, result.body)
				}
			case <-ctx.Done():
				t.Fatal("parent did not complete")
			}
			if !tc.cancelWaiter {
				select {
				case result := <-waitDone:
					if result.err != nil || result.handshake != nil || result.conn == nil || result.conn == parent {
						t.Fatalf("waiter did not acquire a replacement after retirement: %v", result.err)
					}
				case <-ctx.Done():
					t.Fatal("parent retirement did not wake its waiter")
				}
			}
			pool.mu.Lock()
			retired := parent.dead && parent.conn == nil && !parent.busy &&
				pool.bindings[openAIResponsesWSBindingKey(spec.accountID, "resp_expired_busy")] == nil
			pool.mu.Unlock()
			if !retired {
				t.Fatal("completed expired parent was not retired")
			}
			select {
			case err := <-parentClosed:
				if err == nil {
					t.Fatal("original parent socket received another message instead of closing")
				}
			case <-ctx.Done():
				t.Fatal("original parent socket remained open after retirement")
			}
		})
	}
}

func TestOpenAIResponsesAPIIdentityExpiredIdleParentIsRetired(t *testing.T) {
	pool := newOpenAIResponsesWSPool()
	parentClosed := make(chan error, 1)
	var firstConnection sync.Once
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		isParent := false
		firstConnection.Do(func() { isParent = true })
		for {
			if _, _, err = conn.ReadMessage(); err != nil {
				if isParent {
					parentClosed <- err
				}
				return
			}
			_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed","response":{"id":"resp_expired_idle","output":[]}}`))
		}
	}))
	t.Cleanup(upstream.Close)
	t.Cleanup(func() {
		pool.mu.Lock()
		conns := append([]*openAIResponsesWSConn(nil), pool.conns...)
		pool.mu.Unlock()
		for _, conn := range conns {
			pool.retire(conn)
		}
	})
	spec := openAIResponsesWSSpec{
		accountID: 42, identityMode: auth.ResponsesIdentityModeAPI, baseURL: upstream.URL,
		wsURL:   "ws" + strings.TrimPrefix(upstream.URL, "http"),
		headers: http.Header{"User-Agent": {"caller"}, "X-Client-Request-Id": {"parent"}},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := pool.roundTrip(ctx, spec, []byte(`{"type":"response.create","model":"test","input":"parent"}`))
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	pool.mu.Lock()
	parent := pool.bindings[openAIResponsesWSBindingKey(spec.accountID, "resp_expired_idle")]
	if parent != nil {
		parent.created = time.Now().Add(-2 * openAIResponsesWSMaxAge)
	}
	pool.mu.Unlock()
	if parent == nil {
		t.Fatal("idle parent binding missing")
	}
	next, handshake, err := pool.acquire(ctx, spec, "resp_expired_idle")
	if err != nil || handshake != nil || next == nil || next == parent {
		t.Fatalf("expired idle parent was reused: %v", err)
	}
	pool.mu.Lock()
	retired := parent.dead && parent.conn == nil && !parent.busy &&
		pool.bindings[openAIResponsesWSBindingKey(spec.accountID, "resp_expired_idle")] == nil
	pool.mu.Unlock()
	if !retired {
		t.Fatal("expired idle parent's socket or response binding survived")
	}
	select {
	case err := <-parentClosed:
		if err == nil {
			t.Fatal("original idle parent socket received another message instead of closing")
		}
	case <-ctx.Done():
		t.Fatal("original idle parent socket remained open after retirement")
	}
}
