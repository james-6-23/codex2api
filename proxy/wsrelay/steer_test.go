package wsrelay

import (
	"slices"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
)

// The pump may already have read the successor before ReadStream processes
// the first terminal. Both layers must retain the same committed lease.
func TestSteerKeepsNativeReadLease(t *testing.T) {
	const request = `{"type":"response.steer","previous_response_id":"resp_parent","input":"update"}`
	for _, tc := range []struct {
		name       string
		tail, want []string
	}{
		{"successor", []string{
			`{"type":"response.created","response":{"id":"resp_child","previous_response_id":"resp_parent"}}`,
			`{"type":"response.done","response":{"id":"resp_child"}}`,
		}, []string{"response.steer.accepted", "response.completed", "response.created", "response.completed"}},
		{"late failure", []string{
			`{"type":"response.steer.failed","steer":{"id":"steer_1","previous_response_id":"resp_parent"},"error":{"code":"invalid_input"}}`,
		}, []string{"response.steer.accepted", "response.completed", "response.steer.failed"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager, wc := newReadPumpTestConnection(t, func(conn *websocket.Conn) {
				_, got, err := conn.ReadMessage()
				if err != nil || string(got) != request {
					t.Errorf("unexpected steering payload %s, err=%v", got, err)
					return
				}
				frames := []string{
					`{"type":"response.steer.accepted","steer":{"id":"steer_1","previous_response_id":"resp_parent"}}`,
					`{"type":"response.completed","response":{"id":"resp_parent"}}`,
				}
				for _, frame := range append(frames, tc.tail...) {
					if err := conn.WriteMessage(websocket.TextMessage, []byte(frame)); err != nil {
						t.Error(err)
						return
					}
				}
				_, _, _ = conn.ReadMessage()
			})
			const lease = "lease-1"
			commitReadPumpTestLease(t, wc, lease)
			resp := &WsResponse{conn: wc, manager: manager, pendingReq: &PendingRequest{RequestID: lease}, apiKey: "key_one"}
			if err := resp.interrupt([]byte(request)); err != nil {
				t.Fatal(err)
			}
			if err := resp.interrupt([]byte(request)); err == nil {
				t.Fatal("concurrent steer was accepted")
			}
			var events []string
			done := make(chan error, 1)
			go func() {
				done <- resp.ReadStream(func(frame []byte) bool {
					events = append(events, gjson.GetBytes(frame, "type").String())
					return true
				})
			}()
			select {
			case err := <-done:
				if err != nil || !slices.Equal(events, tc.want) || !resp.streamCompleted || resp.connBroken {
					t.Fatalf("got %v, err=%v, complete=%t broken=%t", events, err, resp.streamCompleted, resp.connBroken)
				}
			case <-time.After(readPumpTestTimeout):
				t.Fatal("timed out waiting for steering boundary")
			}
			if err := resp.interrupt([]byte(request)); err == nil {
				t.Fatal("completed lease accepted control")
			}
			if err := wc.BeginReadLease("lease-2"); err != nil {
				t.Fatalf("connection not reusable: %v", err)
			}
		})
	}
}
