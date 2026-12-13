package proxy

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tidwall/gjson"
)

func TestAntigravitySSEPendingFinish(t *testing.T) {
	const pending = `{"candidates":[{"finishReason":"FINISH_REASON_UNSPECIFIED","content":{"parts":[{"text":"first "}]}}]}`
	const noBlock = `{"promptFeedback":{"blockReason":"BLOCK_REASON_UNSPECIFIED"},"candidates":[{"finish_reason":"NONE"}]}`
	for _, tc := range []struct {
		name                         string
		frames                       []string
		wantType, wantText, wantCode string
	}{
		{"unspecified", []string{pending, noBlock, geminiUsageTestStopOnly, geminiUsageTestTail}, "response.completed", "first answer", ""},
		{"unspecified_eof", []string{pending}, "response.failed", "", ErrorCodeUpstreamStreamBreak},
		{"unspecified_done", []string{noBlock, "[DONE]"}, "response.failed", "", ErrorCodeUpstreamStreamBreak},
		{"extra_candidate", []string{geminiUsageTestStopOnly, geminiUsageTestTerminal}, "response.completed", "answer", ""},
		{"late_safety", []string{geminiUsageTestStopOnly, `{"candidates":[{"finishReason":"SAFETY"}]}`}, "response.failed", "", "content_filter"},
		{"late_error", []string{geminiUsageTestStopOnly, `{"error":{"code":503,"message":"no capacity"}}`}, "response.failed", "", ErrorCodeUpstreamError},
		{"invalid_tail", []string{geminiUsageTestStopOnly, "{bad json}"}, "response.failed", "", ErrorCodeUpstreamError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := readAntigravityTestEvents(t, newAntigravitySSEResponseBody(usageTestSSE(tc.frames...)))
			last := events[len(events)-1]
			if last.Get("type").String() != tc.wantType || last.Get("response.output_text").String() != tc.wantText || last.Get("response.error.code").String() != tc.wantCode {
				t.Fatalf("unexpected terminal event: %s", last.Raw)
			}
			for _, event := range events[:len(events)-1] {
				switch event.Get("type").String() {
				case "response.completed", "response.failed", "response.incomplete":
					t.Fatalf("duplicate terminal: %s", event.Raw)
				}
			}
		})
	}
}

func TestAntigravitySSETailTransportFailure(t *testing.T) {
	for _, err := range []error{io.ErrUnexpectedEOF, context.Canceled, context.DeadlineExceeded} {
		source := &antigravityNativeGeminiFinalErrorReader{data: []byte("data: " + geminiUsageTestStopOnly + "\n\n"), err: err}
		events := readAntigravityTestEvents(t, newAntigravitySSEResponseBody(io.NopCloser(source)))
		if last := events[len(events)-1]; last.Get("response.error.code").String() != ErrorCodeUpstreamStreamBreak {
			t.Errorf("transport %v: unexpected terminal event: %s", err, last.Raw)
		}
	}
}

// Deliver the accounting tail only after the user-visible delta has been read.
// This catches both buffered-only peeking and delaying output until EOF.
func TestAntigravitySSEWaitsForDelayedUsageAfterDelta(t *testing.T) {
	reader, writer := io.Pipe()
	defer writer.Close()
	body := newAntigravitySSEResponseBody(reader)
	defer body.Close()
	release := make(chan struct{})
	defer close(release)
	go func() {
		defer writer.Close()
		_, _ = io.WriteString(writer, "data: "+geminiUsageTestStopOnly+"\n\n")
		<-release
		_, _ = io.WriteString(writer, "data: "+geminiUsageTestTail)
	}()
	var last gjson.Result
	released := false
	if err := ReadSSEStream(body, func(data []byte) bool {
		last = gjson.ParseBytes(data)
		if last.Get("type").String() == "response.output_text.delta" && !released {
			released = true
			release <- struct{}{}
		}
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if !released || last.Get("response.usage.total_tokens").Int() != 125 {
		t.Fatalf("missing delta or delayed usage: %s", last.Raw)
	}
}

func TestAntigravitySSETailWaitIsBounded(t *testing.T) {
	for _, tc := range []struct {
		name, trailing, terminal string
		tokens                   int64
	}{
		{"partial", `{"usageMetadata":`, "response.completed", 0},
		{"complete_without_separator", geminiUsageTestTail + "\n", "response.completed", 125},
		{"error_without_separator", `{"error":{"code":503,"message":"no capacity"}}`, "response.failed", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: "+geminiUsageTestStopOnly+"\n\ndata: "+tc.trailing)
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			}))
			defer upstream.Close()
			client := upstream.Client()
			client.Timeout = 3 * time.Second
			resp, err := client.Get(upstream.URL)
			if err != nil {
				t.Fatal(err)
			}
			body := newAntigravitySSEResponseBody(resp.Body)
			start := time.Now()
			events := readAntigravityTestEvents(t, body)
			last := events[len(events)-1]
			if last.Get("type").String() != tc.terminal || last.Get("response.usage.total_tokens").Int() != tc.tokens || time.Since(start) > 2*time.Second {
				t.Fatalf("tail wait %v, terminal: %s", time.Since(start), last.Raw)
			}
			if err := body.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAntigravitySSETailReachesChatAndMessages(t *testing.T) {
	withAntigravityExposeThoughts(t, false)
	handler, _ := newAntigravityTransportTestHandler(t, geminiUsageTestStopOnly+"\n\ndata: "+geminiUsageTestTail)
	const request = `{"model":"` + antigravityTransportTestModel + `","messages":[{"role":"user","content":"hi"}],"max_tokens":128}`
	chat := invokeAntigravityTransport(t, handler, "/v1/chat/completions", request, (*Handler).ChatCompletions)
	if chat.Code != http.StatusOK || gjson.Get(chat.Body.String(), "usage.total_tokens").Int() != 125 {
		t.Fatalf("Chat status=%d body=%s", chat.Code, chat.Body)
	}
	messages := invokeAntigravityTransport(t, handler, "/v1/messages", request, (*Handler).Messages)
	if messages.Code != http.StatusOK || gjson.Get(messages.Body.String(), "usage.output_tokens").Int() != 25 {
		t.Fatalf("Messages status=%d body=%s", messages.Code, messages.Body)
	}
	responses := invokeAntigravityTransport(t, handler, "/v1/responses", `{"model":"`+antigravityTransportTestModel+`","input":"hi","stream":true}`, (*Handler).Responses)
	if responses.Code != http.StatusOK || !strings.Contains(responses.Body.String(), `"total_tokens":125`) {
		t.Fatalf("Responses status=%d body=%s", responses.Code, responses.Body)
	}
}
