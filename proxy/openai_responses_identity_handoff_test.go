package proxy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codex2api/auth"
	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
)

func waitForOpenAIResponsesHandoffState(t *testing.T, pool *openAIResponsesWSPool, predicate func() bool) {
	t.Helper()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		pool.mu.Lock()
		done := predicate()
		pool.mu.Unlock()
		if done {
			return
		}
		select {
		case <-deadline.C:
			t.Fatal("WebSocket pool did not reach the expected state")
		case <-tick.C:
		}
	}
}

func TestOpenAIResponsesAPIIdentityContinuationSurvivesIdleLimitHandoff(t *testing.T) {
	pool := newOpenAIResponsesWSPool()
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	type observation struct {
		connection int32
		headers    http.Header
		body       []byte
	}
	seen := make(chan observation, 32)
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
			responseID := fmt.Sprintf("resp_peer_%d", id)
			switch {
			case gjson.GetBytes(body, "input").String() == "hold-parent":
				hasParent = true
				responseID = "resp_handoff_parent"
				if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.created","response":{"id":"resp_handoff_parent"}}`)); err != nil {
					return
				}
				<-release
			case gjson.GetBytes(body, "previous_response_id").String() == "resp_handoff_parent":
				if !hasParent {
					_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.failed","response":{"error":{"code":"previous_response_not_found","message":"No parent on this socket"}}}`))
					continue
				}
				responseID = "resp_handoff_child"
			}
			if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed","response":{"id":"`+responseID+`","output":[]}}`)); err != nil {
				return
			}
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
		accountID: 42, identityMode: auth.ResponsesIdentityModeAPI, baseURL: upstream.URL,
		wsURL:   "ws" + strings.TrimPrefix(upstream.URL, "http"),
		headers: http.Header{"User-Agent": {"caller"}, "X-Client-Request-Id": {"parent"}},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	type result struct {
		body []byte
		err  error
	}
	drain := func(resp *http.Response, err error) result {
		if err != nil {
			return result{err: err}
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		return result{body, err}
	}
	parentResp, err := pool.roundTrip(ctx, spec, []byte(`{"type":"response.create","store":false,"input":"hold-parent"}`))
	if err != nil {
		t.Fatal(err)
	}
	parentDone := make(chan result, 1)
	go func() { parentDone <- drain(parentResp, nil) }()
	var parent *openAIResponsesWSConn
	waitForOpenAIResponsesHandoffState(t, pool, func() bool {
		parent = pool.bindings[openAIResponsesWSBindingKey(spec.accountID, "resp_handoff_parent")]
		return parent != nil && parent.busy
	})
	// Create eight newer idle scopes while the oldest parent is still streaming.
	for i := 0; i < openAIResponsesWSMaxConns; i++ {
		peer := spec
		peer.headers = spec.headers.Clone()
		peer.headers.Set("X-Client-Request-Id", fmt.Sprintf("peer-%d", i))
		got := drain(pool.roundTrip(ctx, peer, []byte(`{"type":"response.create","input":"peer"}`)))
		if got.err != nil || !bytes.Contains(got.body, []byte("response.completed")) {
			t.Fatalf("peer request failed: %v %s", got.err, got.body)
		}
	}
	child := spec
	child.headers = spec.headers.Clone()
	child.headers.Set("X-Client-Request-Id", "child")
	childDone := make(chan result, 1)
	go func() {
		// This pool has no history cache/replay layer: success requires the live
		// producing socket, including its immutable original handshake.
		childDone <- drain(pool.roundTrip(ctx, child, []byte(`{"type":"response.create","store":false,"previous_response_id":"resp_handoff_parent","input":"continuation"}`)))
	}()
	waitForOpenAIResponsesHandoffState(t, pool, func() bool { return len(parent.waiters) == 1 })
	unblock()
	for name, done := range map[string]<-chan result{"parent": parentDone, "child": childDone} {
		select {
		case got := <-done:
			if got.err != nil || !bytes.Contains(got.body, []byte("response.completed")) {
				t.Fatalf("%s failed across idle-limit handoff: %v %s", name, got.err, got.body)
			}
		case <-ctx.Done():
			t.Fatalf("%s did not complete", name)
		}
	}
	if got := upgrades.Load(); got != 1+openAIResponsesWSMaxConns {
		t.Fatalf("continuation opened another handshake: %d", got)
	}
	var parentSeen, childSeen observation
	for i := 0; i < 2+openAIResponsesWSMaxConns; i++ {
		got := <-seen
		switch gjson.GetBytes(got.body, "input").String() {
		case "hold-parent":
			parentSeen = got
		case "continuation":
			childSeen = got
		}
	}
	if childSeen.connection != parentSeen.connection || childSeen.headers.Get("X-Client-Request-Id") != "parent" {
		t.Fatal("continuation lost its original upstream handshake")
	}
	pool.mu.Lock()
	idle, busy := 0, 0
	for _, conn := range pool.conns {
		if conn.busy {
			busy++
		} else if !conn.dead {
			idle++
		}
	}
	pool.mu.Unlock()
	if busy != 0 || idle > openAIResponsesWSMaxConns {
		t.Fatalf("handoff left unbounded idle or stuck leases: idle=%d busy=%d", idle, busy)
	}
}

func newOpenAIResponsesHandoffTestPool() (*openAIResponsesWSPool, *openAIResponsesWSConn) {
	pool := newOpenAIResponsesWSPool()
	spec := openAIResponsesWSSpec{
		accountID: 42, identityMode: auth.ResponsesIdentityModeAPI,
		headers: http.Header{"User-Agent": {"caller"}, "X-Client-Request-Id": {"parent"}},
	}
	parent := &openAIResponsesWSConn{spec: spec, created: time.Now(), busy: true}
	pool.conns = append(pool.conns, parent)
	pool.bind(parent, "resp_reserved")
	for i := 0; i < openAIResponsesWSMaxConns; i++ {
		peer := spec
		peer.headers = spec.headers.Clone()
		peer.headers.Set("X-Client-Request-Id", fmt.Sprintf("idle-%d", i))
		pool.conns = append(pool.conns, &openAIResponsesWSConn{spec: peer, created: time.Now()})
	}
	return pool, parent
}

func TestOpenAIResponsesAPIIdentityHandoffGuardsReservationAndTransfersCancellation(t *testing.T) {
	pool, parent := newOpenAIResponsesHandoffTestPool()
	skippedCtx, cancelSkipped := context.WithCancel(context.Background())
	cancelSkipped()
	assignedCtx, cancelAssigned := context.WithCancel(context.Background())
	defer cancelAssigned()
	skipped := &openAIResponsesWSWaiter{ctx: skippedCtx, ready: make(chan struct{}, 1)}
	assigned := &openAIResponsesWSWaiter{ctx: assignedCtx, ready: make(chan struct{}, 1)}
	second := &openAIResponsesWSWaiter{ctx: context.Background(), ready: make(chan struct{}, 1)}
	third := &openAIResponsesWSWaiter{ctx: context.Background(), ready: make(chan struct{}, 1)}
	parent.waiters = []*openAIResponsesWSWaiter{skipped, assigned, second, third}
	pool.release(parent)

	// Deliberately delay the notified waiter: its lease must remain protected
	// through other pool operations, not merely until ready is signalled.
	pool.mu.Lock()
	reserved := parent.busy && !parent.dead && parent.handoff == assigned && len(parent.waiters) == 2
	stolen := pool.popIdleLocked(parent.spec)
	pool.trimAPIIdleLocked(parent.spec)
	protected := !parent.dead && parent.handoff == assigned
	pool.mu.Unlock()
	if !reserved || stolen != nil || !protected {
		t.Fatal("notified continuation lost its reserved parent before claiming")
	}
	changedConfig := parent.spec
	changedConfig.keyHash = "changed-key"
	pool.retireStale(changedConfig)
	pool.mu.Lock()
	protected = parent.busy && !parent.dead && parent.handoff == assigned
	pool.mu.Unlock()
	if !protected {
		t.Fatal("stale-config cleanup stole a reserved active lease")
	}
	if got, err := pool.awaitContinuation(parent, skipped); got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled queued waiter: conn=%p err=%v", got, err)
	}

	// Both ready and Done are now readable. Either select outcome must return
	// the assigned lease and transfer it to the next live waiter under the lock.
	cancelAssigned()
	if got, err := pool.awaitContinuation(parent, assigned); got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled assigned waiter: conn=%p err=%v", got, err)
	}
	for _, waiter := range []*openAIResponsesWSWaiter{second, third} {
		pool.mu.Lock()
		reserved = parent.handoff == waiter && parent.busy
		pool.mu.Unlock()
		if !reserved {
			t.Fatal("continuation handoff did not preserve live-waiter order")
		}
		got, err := pool.awaitContinuation(parent, waiter)
		if err != nil || got != parent {
			t.Fatalf("claiming the transferred parent: conn=%p err=%v", got, err)
		}
		pool.mu.Lock()
		claimed := parent.handoff == nil && parent.busy && parent.reused
		pool.mu.Unlock()
		if !claimed {
			t.Fatal("claimed continuation did not own the reused busy lease")
		}
		pool.release(parent)
	}
	pool.mu.Lock()
	idle := !parent.busy && !parent.dead && parent.handoff == nil && len(parent.waiters) == 0
	pool.mu.Unlock()
	if !idle {
		t.Fatal("last completed continuation leaked its lease or waiter references")
	}
}

func TestOpenAIResponsesAPIIdentityHandoffCancellationKeepsIdleCacheBounded(t *testing.T) {
	for _, assigned := range []bool{false, true} {
		t.Run(fmt.Sprintf("assigned=%v", assigned), func(t *testing.T) {
			pool, parent := newOpenAIResponsesHandoffTestPool()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			waiter := &openAIResponsesWSWaiter{ctx: ctx, ready: make(chan struct{}, 1)}
			parent.waiters = []*openAIResponsesWSWaiter{waiter}
			if assigned {
				pool.release(parent)
			}
			cancel()
			if got, err := pool.awaitContinuation(parent, waiter); got != nil || !errors.Is(err, context.Canceled) {
				t.Fatalf("cancelled waiter retained a lease: conn=%p err=%v", got, err)
			}
			if !assigned {
				pool.mu.Lock()
				active := parent.busy && !parent.dead && parent.handoff == nil && len(parent.waiters) == 0
				pool.mu.Unlock()
				if !active {
					t.Fatal("cancelling a queued waiter changed the active parent")
				}
				pool.release(parent)
			}
			pool.mu.Lock()
			retired := parent.dead && !parent.busy && parent.handoff == nil && len(parent.waiters) == 0 &&
				pool.bindings[openAIResponsesWSBindingKey(parent.spec.accountID, "resp_reserved")] == nil
			idle, busy := 0, 0
			for _, conn := range pool.conns {
				if conn.busy {
					busy++
				} else if !conn.dead {
					idle++
				}
			}
			pool.mu.Unlock()
			if !retired || busy != 0 || idle != openAIResponsesWSMaxConns {
				t.Fatalf("cancelled handoff escaped idle eviction: retired=%v idle=%d busy=%d", retired, idle, busy)
			}
		})
	}
}

func TestOpenAIResponsesAPIIdentityHandoffExpiresBeforeClaim(t *testing.T) {
	pool, parent := newOpenAIResponsesHandoffTestPool()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	first := &openAIResponsesWSWaiter{ctx: ctx, ready: make(chan struct{}, 1)}
	second := &openAIResponsesWSWaiter{ctx: ctx, ready: make(chan struct{}, 1)}
	parent.waiters = []*openAIResponsesWSWaiter{first, second}
	pool.release(parent)
	pool.mu.Lock()
	parent.created = time.Now().Add(-2 * openAIResponsesWSMaxAge)
	pool.mu.Unlock()
	for _, waiter := range []*openAIResponsesWSWaiter{first, second} {
		got, err := pool.awaitContinuation(parent, waiter)
		if got != nil || err != nil {
			t.Fatalf("expired reservation was leased or its waiter not woken: conn=%p err=%v", got, err)
		}
	}
	pool.mu.Lock()
	retired := parent.dead && !parent.busy && parent.handoff == nil && len(parent.waiters) == 0 &&
		pool.bindings[openAIResponsesWSBindingKey(parent.spec.accountID, "resp_reserved")] == nil
	pool.mu.Unlock()
	if !retired {
		t.Fatal("expired reservation retained a lease, waiter, or response binding")
	}
}
