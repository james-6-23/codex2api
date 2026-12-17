package proxy

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

func timeoutSeconds(name string, fallback int) time.Duration {
	seconds, err := strconv.Atoi(strings.TrimSpace(os.Getenv(name)))
	if err != nil || seconds < 0 || seconds > 3600 {
		seconds = fallback
	}
	return time.Duration(seconds) * time.Second
}

var (
	textStreamIdle        = timeoutSeconds("SSE_IDLE_TIMEOUT_SECONDS", 180)
	imageStreamIdle       = timeoutSeconds("IMAGE_SSE_IDLE_TIMEOUT_SECONDS", 900)
	nonStreamDrain        = timeoutSeconds("NON_STREAM_DISCONNECT_TIMEOUT_SECONDS", 30)
	errUpstreamStreamIdle = errors.New("upstream SSE data interval timeout")
)

type imageStreamKey struct{}

// Only the in-flight attempt is allowed to drain. Retry decisions still use
// the original downstream context, and the handler still owns the lease.
func requestUpstreamContext(client context.Context, stream bool) (context.Context, context.CancelFunc) {
	if stream {
		return newDrainableUpstreamContext(client, upstreamDrainTimeout)
	}
	if nonStreamDrain == 0 {
		return context.WithCancel(client)
	}
	return newDrainableUpstreamContext(client, nonStreamDrain)
}

// Arm the timer only while blocked reading upstream bytes. A slow downstream
// write, local processing, and time waiting for headers are separate budgets.
type idleStreamBody struct {
	io.ReadCloser
	timeout time.Duration
	timer   *time.Timer
	ctx     context.Context
	cancel  context.CancelCauseFunc
}

func (b *idleStreamBody) Read(p []byte) (int, error) {
	if b.timeout > 0 {
		if b.timer == nil {
			b.timer = time.AfterFunc(b.timeout, func() { b.cancel(errUpstreamStreamIdle) })
		} else {
			b.timer.Reset(b.timeout)
		}
	}
	n, err := b.ReadCloser.Read(p)
	if b.timer != nil && !b.timer.Stop() {
		// The callback has been scheduled. Resolve the cause before returning
		// so an inherited cancellation is not mistaken for a stream timeout.
		<-b.ctx.Done()
		if context.Cause(b.ctx) == errUpstreamStreamIdle {
			return n, errUpstreamStreamIdle
		}
	}
	return n, err
}
func (b *idleStreamBody) Close() error {
	b.cancel(nil)
	return b.ReadCloser.Close()
}

func doWithStreamIdleTimeout(client *http.Client, req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	timeout := textStreamIdle
	if image, _ := ctx.Value(imageStreamKey{}).(bool); image {
		timeout = imageStreamIdle
	}
	if timeout <= 0 || ResponsesTurnSilenceExempt(ctx) {
		return client.Do(req)
	}
	ctx, cancel := context.WithCancelCause(ctx)
	resp, err := client.Do(req.WithContext(ctx))
	if err != nil {
		cancel(nil)
		return resp, err
	}
	if resp.StatusCode != http.StatusOK || !strings.EqualFold(strings.TrimSpace(strings.SplitN(resp.Header.Get("Content-Type"), ";", 2)[0]), "text/event-stream") {
		timeout = 0
	}
	resp.Body = &idleStreamBody{ReadCloser: resp.Body, timeout: timeout, ctx: ctx, cancel: cancel}
	return resp, nil
}
