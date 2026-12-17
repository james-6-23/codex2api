package proxy

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSSEReadTimeoutAndExemptions(t *testing.T) {
	originalText, originalImage := textStreamIdle, imageStreamIdle
	t.Cleanup(func() { textStreamIdle, imageStreamIdle = originalText, originalImage })
	textStreamIdle, imageStreamIdle = 40*time.Millisecond, 500*time.Millisecond
	for _, kind := range []string{"text", "image", "persistent", "disabled", "slow-consumer"} {
		t.Run(kind, func(t *testing.T) {
			release := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
				_, _ = io.WriteString(w, "a")
				w.(http.Flusher).Flush()
				select {
				case <-r.Context().Done():
					return
				case <-release:
					_, _ = io.WriteString(w, "b")
				}
			}))
			defer srv.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			textStreamIdle = 40 * time.Millisecond
			switch kind {
			case "image":
				ctx = context.WithValue(ctx, imageStreamKey{}, true)
			case "persistent":
				ctx = context.WithValue(ctx, responsesTurnModeKey{}, responsesTurnMode{silenceExempt: true})
			case "disabled":
				textStreamIdle = 0
			}
			req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL, nil)
			res, err := doWithStreamIdleTimeout(srv.Client(), req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			var one [1]byte
			if _, err := io.ReadFull(res.Body, one[:]); err != nil {
				t.Fatal(err)
			}
			if kind == "slow-consumer" {
				time.Sleep(75 * time.Millisecond)
				close(release)
			} else if kind != "text" {
				time.AfterFunc(85*time.Millisecond, func() { close(release) })
			}
			rest, err := io.ReadAll(res.Body)
			if kind == "text" {
				if !errors.Is(err, errUpstreamStreamIdle) {
					t.Fatal(err)
				}
				return
			}
			if string(rest) != "b" || err != nil {
				t.Fatalf("unexpected %q %v", rest, err)
			}
		})
	}
}
func TestNonStreamDisconnectDrainPolicy(t *testing.T) {
	old := nonStreamDrain
	t.Cleanup(func() { nonStreamDrain = old })
	for _, duration := range []time.Duration{0, 65 * time.Millisecond} {
		nonStreamDrain = duration
		client, stop := context.WithCancel(t.Context())
		ctx, cancel := requestUpstreamContext(client, false)
		stop()
		if duration > 0 {
			select {
			case <-ctx.Done():
				t.Error("usage drain skipped")
			case <-time.After(15 * time.Millisecond):
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
			t.Error("lease not bounded")
		}
		cancel()
	}
	client, stop := context.WithCancel(t.Context())
	ctx, cancel := requestUpstreamContext(client, false)
	stop()
	cancel()
	select {
	case <-ctx.Done():
	case <-time.After(40 * time.Millisecond):
		t.Fatal("drained explicit cancellation")
	}
}
