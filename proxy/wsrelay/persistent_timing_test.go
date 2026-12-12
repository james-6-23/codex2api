package wsrelay

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gorilla/websocket"
)

// Exercise production read intervals with a virtual clock. Simulate an
// otherwise healthy transport by feeding only the permanent reader's heartbeat
// observations and one delayed terminal frame.
func TestPersistentSilenceExemptionIsPerResponse(t *testing.T) {
	t.Setenv("CODEX_WS_MAX_TURN_SILENCE", "15m")
	synctest.Test(t, func(t *testing.T) {
		wc := NewWsConnection(nil, nil, "")
		wc.readPumpOnce.Do(func() {}) // the test supplies the permanent reader's events
		state := wc.ensureReadState()
		done := make(chan struct{})
		defer close(done)
		go func() {
			ticker := time.NewTicker(HeartbeatPingInterval)
			defer ticker.Stop()
			for {
				select {
				case <-ticker.C:
					wc.touchInbound()
				case <-done:
					return
				}
			}
		}()
		time.AfterFunc(17*time.Minute, func() {
			state.mu.Lock()
			defer state.mu.Unlock()
			state.appendQueueItemLocked(readPumpItem{messageType: websocket.TextMessage, payload: []byte(`{"type":"response.completed","response":{"id":"resp_persistent"}}`)})
			state.notifyReaderLocked()
		})
		persistent := &WsResponse{conn: wc, silenceExempt: true}
		received := false
		if err := persistent.ReadStream(func(data []byte) bool { received = true; return true }); err != nil || !received {
			t.Fatalf("persistent turn ended before its terminal frame: %v", err)
		}
		normal := &WsResponse{conn: wc}
		if err := normal.ReadStream(func([]byte) bool { return true }); err == nil || !strings.Contains(err.Error(), "no business frame") {
			t.Fatalf("a later ordinary turn lost the silence cap: %v", err)
		}
	})
}

func TestPersistentSilenceExemptionKeepsTransportProbe(t *testing.T) {
	t.Setenv("CODEX_WS_MAX_TURN_SILENCE", "1s")
	synctest.Test(t, func(t *testing.T) {
		// A dead peer cannot answer a correlated Ping. Complete silence must
		// still terminate at the first liveness checkpoint.
		wc := NewWsConnection(nil, nil, "")
		wc.readPumpOnce.Do(func() {})
		response := &WsResponse{conn: wc, silenceExempt: true}
		start := time.Now()
		err := response.ReadStream(func([]byte) bool { return true })
		if err == nil || !strings.Contains(err.Error(), "liveness check timed out") || time.Since(start) != ReadLivenessCheckInterval {
			t.Fatalf("dead upstream wasn't detected: elapsed=%v err=%v", time.Since(start), err)
		}
	})
}
