package proxy

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tidwall/gjson"
)

func googleResponseFixture(body io.ReadCloser) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Body: body, Header: http.Header{"Content-Length": {"1"}}}
}

func googleConvertedJSON(t *testing.T, raw string, expose bool, replay *antigravityToolReplay, resume func(string) (*http.Response, error)) gjson.Result {
	t.Helper()
	resp, err := convertGoogleInteractionResponse(googleResponseFixture(io.NopCloser(strings.NewReader(raw))), false,
		"model", map[string]bool{"write": true}, expose, replay, resume)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || !gjson.ValidBytes(body) || resp.ContentLength != int64(len(body)) ||
		resp.Header.Get("Content-Length") != strconv.Itoa(len(body)) || resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("invalid response: %v %v %s", err, resp.Header, body)
	}
	if strings.Contains(string(body), "private") {
		t.Fatalf("private upstream metadata escaped: %s", body)
	}
	return gjson.ParseBytes(body)
}

func googleConvertedEvents(t *testing.T, body io.ReadCloser, replay *antigravityToolReplay, resume func(string) (*http.Response, error)) []gjson.Result {
	t.Helper()
	resp, err := convertGoogleInteractionResponse(googleResponseFixture(body), true, "model", map[string]bool{"write": true}, true, replay, resume)
	if err != nil {
		t.Fatal(err)
	}
	if resp.ContentLength != -1 || resp.Header.Get("Content-Length") != "" || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("wrong SSE headers: %v", resp.Header)
	}
	events := readAntigravityTestEvents(t, resp.Body)
	if len(events) < 3 || events[0].Get("type").Str != "response.created" || events[1].Get("type").Str != "response.in_progress" {
		t.Fatalf("missing response lifecycle: %v", events)
	}
	for n, event := range events {
		if strings.Contains(event.Raw, "private") || event.Get("sequence_number").Int() != int64(n) {
			t.Fatalf("invalid event: %v", event)
		}
		if n > 1 && event.Get("response").Exists() && (n != len(events)-1 || event.Get("response.id").Str != events[0].Get("response.id").Str) {
			t.Fatalf("unexpected terminal event: %v", event)
		}
	}
	return events
}

func TestGoogleInteractionResponseJSON(t *testing.T) {
	const raw = `{"status":"requires_action","steps":[
		{"type":"thought","summary":[{"type":"text","text":"summary"}],"signature":"private-thought"},
		{"type":"model_output","content":[{"type":"text","text":"foo"},{"type":"text","text":"bar"}]},
		{"type":"function_call","id":"call_1","name":"weather","arguments":{"city":"Paris"},"signature":"private-tool"},
		{"type":"function_call","id":"call_2","name":"write","arguments":{"input":"echo hi"}}],
		"usage":{"total_input_tokens":7,"total_cached_tokens":2,"total_thought_tokens":4,"total_output_tokens":3,"total_tokens":14}}`
	replay := &antigravityToolReplay{cache: &antigravitySignatureCache{}}
	got := googleConvertedJSON(t, raw, true, replay, nil)
	if got.Get("status").Str != "completed" || got.Get("model").Str != "model" ||
		got.Get("output.0.summary.0.text").Str != "summary" || got.Get("output_text").Str != "foobar" ||
		got.Get("output.2.arguments").Str != `{"city":"Paris"}` || got.Get("output.3.input").Str != "echo hi" ||
		got.Get("usage.output_tokens").Int() != 7 || got.Get("usage.total_tokens").Int() != 14 ||
		got.Get("usage.input_tokens_details.cached_tokens").Int() != 2 || got.Get("usage.output_tokens_details.reasoning_tokens").Int() != 4 {
		t.Fatal(got)
	}
	if replay.lookup(map[string]any{"id": "call_1", "name": "weather", "args": map[string]any{"city": "Paris"}}) != "private-tool" {
		t.Fatal("missing tool signature")
	}
	got = googleConvertedJSON(t, raw, false, nil, nil)
	if strings.Contains(got.Raw, "summary") || got.Get("output.0.type").Str != "message" {
		t.Fatal(got)
	}
}

func TestGoogleInteractionResponseJSONContinuation(t *testing.T) {
	const first = `{"status":"requires_continuation","continuation_token":"private-1","steps":[{"type":"model_output","content":[{"type":"text","text":"a"}]}],"usage":{"total_input_tokens":7,"total_output_tokens":3,"total_thought_tokens":1,"total_tokens":11}}`
	var calls int
	got := googleConvertedJSON(t, first, false, nil, func(token string) (*http.Response, error) {
		calls++
		if token != "private-1" {
			t.Fatal("wrong checkpoint")
		}
		return googleResponseFixture(io.NopCloser(strings.NewReader(`{"status":"incomplete","steps":[{"type":"model_output","content":[{"type":"text","text":"b"}]}],"usage":{"total_input_tokens":16,"total_output_tokens":2,"total_tokens":18}}`))), nil
	})
	if calls != 1 || got.Get("status").Str != "incomplete" || got.Get("incomplete_details.reason").Str != "max_output_tokens" ||
		got.Get("output_text").Str != "ab" || got.Get("usage.total_tokens").Int() != 13 || got.Get("usage.output_tokens").Int() != 6 {
		t.Fatal(got)
	}
	for _, test := range []struct {
		resume func(string) (*http.Response, error)
		status int64
	}{
		{nil, 502},
		{func(string) (*http.Response, error) {
			return googleResponseFixture(io.NopCloser(strings.NewReader(first))), nil
		}, 502},
		{func(string) (*http.Response, error) { return nil, errors.New("private-transport") }, 502},
		{func(string) (*http.Response, error) {
			return &http.Response{StatusCode: 429, Body: io.NopCloser(strings.NewReader(`{"error":{"status":"RESOURCE_EXHAUSTED","message":"quota"}}`))}, nil
		}, 429},
	} {
		got = googleConvertedJSON(t, first, false, nil, test.resume)
		if got.Get("status").Str != "failed" || got.Get("error.status_code").Int() != test.status || got.Get("output.#").Int() != 0 {
			t.Fatal(got)
		}
	}
}

func TestGoogleInteractionResponseSSE(t *testing.T) {
	replay := &antigravityToolReplay{cache: &antigravitySignatureCache{}}
	events := googleConvertedEvents(t, usageTestSSE(
		`{"event_type":"interaction.created","interaction":{"id":"private-interaction"}}`,
		`{"event_type":"step.start","index":0,"step":{"type":"thought"}}`,
		`{"event_type":"step.delta","index":0,"delta":{"type":"thought_summary","content":{"type":"text","text":"summary"}}}`,
		`{"event_type":"step.delta","index":0,"delta":{"type":"thought_signature","signature":"private-thought"}}`,
		`{"event_type":"step.stop","index":0,"usage":{"total_input_tokens":7,"total_thought_tokens":1}}`,
		`{"event_type":"step.start","index":1,"step":{"type":"function_call","id":"a","name":"weather","arguments":{},"signature":"private-early"}}`,
		`{"event_type":"step.delta","index":1,"delta":{"type":"arguments_delta","arguments":"{\"city\":"}}`,
		`{"event_type":"step.delta","index":1,"delta":{"type":"arguments_delta","arguments":"\"Paris\"}"}}`,
		`{"event_type":"step.delta","index":1,"delta":{"type":"thought_signature","signature":"private-final"}}`,
		`{"event_type":"step.stop","index":1}`,
		`{"event_type":"step.start","index":2,"step":{"type":"function_call","id":"b","name":"write","arguments":{"input":"echo hi"}}}`,
		`{"event_type":"step.stop","index":2,"usage":{"total_output_tokens":5},"step_usage":{"total_output_tokens":2}}`,
		`{"event_type":"interaction.completed","interaction":{"status":"requires_action","usage":{"total_output_tokens":5}}}`,
	), replay, nil)
	var args []string
	var custom, summary string
	for _, event := range events {
		switch event.Get("type").Str {
		case "response.function_call_arguments.delta":
			args = append(args, event.Get("delta").Str)
		case "response.custom_tool_call_input.delta":
			custom += event.Get("delta").Str
		case "response.reasoning_summary_text.delta":
			summary += event.Get("delta").Str
		}
	}
	final := events[len(events)-1].Get("response")
	if len(args) != 2 || strings.Join(args, "") != `{"city":"Paris"}` || custom != "echo hi" || summary != "summary" ||
		final.Get("status").Str != "completed" || final.Get("output.1.arguments").Str != `{"city":"Paris"}` ||
		final.Get("output.2.input").Str != custom || final.Get("usage.total_tokens").Int() != 13 ||
		replay.lookup(map[string]any{"id": "a", "name": "weather", "args": map[string]any{"city": "Paris"}}) != "private-final" {
		t.Fatal(events)
	}
}

func TestGoogleInteractionResponseSSEContinuation(t *testing.T) {
	const start = `{"event_type":"step.start","index":0,"step":{"type":"model_output"}}`
	const stop = `{"event_type":"step.stop","index":0}`
	resumed := 0
	events := googleConvertedEvents(t, usageTestSSE(
		start, `{"event_type":"step.delta","index":0,"delta":{"type":"text","text":"a"}}`, stop,
		`{"event_type":"interaction.status_update","status":"in_progress","continuation_token":"private-1","usage":{"total_input_tokens":6,"total_cached_tokens":2,"total_output_tokens":2}}`,
	), nil, func(token string) (*http.Response, error) {
		resumed++
		switch token {
		case "private-1":
			return googleResponseFixture(usageTestSSE(
				start, `{"event_type":"step.delta","index":0,"delta":{"type":"text","text":"b"}}`, stop,
				`{"event_type":"interaction.completed","interaction":{"status":"requires_continuation","continuation_token":"private-2","usage":{"total_input_tokens":8,"total_cached_tokens":6,"total_output_tokens":1,"total_thought_tokens":1}}}`,
			)), nil
		case "private-2":
			return googleResponseFixture(usageTestSSE(
				start, `{"event_type":"step.delta","index":0,"delta":{"type":"text","text":"c"}}`, stop,
				`{"event_type":"interaction.completed","interaction":{"status":"completed","usage":{"total_input_tokens":10,"total_output_tokens":1,"total_tokens":11}}}`,
			)), nil
		default:
			return nil, errors.New("unexpected token")
		}
	})
	final := events[len(events)-1].Get("response")
	if resumed != 2 || final.Get("status").Str != "completed" || final.Get("output_text").Str != "abc" ||
		final.Get("usage.total_tokens").Int() != 11 || final.Get("usage.input_tokens_details.cached_tokens").Int() != 2 ||
		final.Get("usage.output_tokens_details.reasoning_tokens").Int() != 1 || final.Get("output.2.content.0.text").Str != "c" {
		t.Fatal(events)
	}
}

func TestGoogleInteractionResponseSSEFailures(t *testing.T) {
	const checkpoint = `{"event_type":"interaction.status_update","status":"in_progress","continuation_token":"private-cp"}`
	const tool = `{"event_type":"step.start","index":0,"step":{"type":"function_call","name":"a","id":"a","signature":"private-tool"}}`
	const stop = `{"event_type":"step.stop","index":0}`
	for name, frames := range map[string][]string{
		"no terminal":               {tool, stop, "[DONE]"},
		"interrupted tool":          {tool, checkpoint},
		"open tool at continuation": {tool, `{"event_type":"interaction.completed","interaction":{"status":"requires_continuation","continuation_token":"private"}}`},
		"oversize checkpoint":       {strings.Replace(checkpoint, "private-cp", strings.Repeat("x", 65537), 1)},
		"stale checkpoint":          {checkpoint, tool, stop, checkpoint},
		"changed data":              {checkpoint, `{"event_type":"step.start","index":0,"step":{"type":"model_output","content":[{"type":"text","text":"a"}]}}`},
		"bad arguments":             {tool, `{"event_type":"step.delta","index":0,"delta":{"type":"arguments_delta","arguments":"{"}}`, stop},
		"bad order":                 {stop},
		"unknown modality":          {`{"event_type":"step.start","index":0,"step":{"type":"model_output","content":[{"type":"video"}]}}`},
		"invalid JSON":              {"{"},
		"late failure":              {tool, stop, `{"event_type":"interaction.completed","interaction":{"status":"failed","errors":[{"code":"SAFETY","message":"blocked","signature":"private"}]}}`},
		"cancelled":                 {`{"event_type":"interaction.completed","interaction":{"status":"cancelled"}}`},
		"missing action":            {`{"event_type":"interaction.completed","interaction":{"status":"requires_action"}}`},
		"error":                     {`{"event_type":"error","error":{"code":"gateway_timeout","message":"private timeout","signature":"private"}}`},
	} {
		t.Run(name, func(t *testing.T) {
			replay := &antigravityToolReplay{cache: &antigravitySignatureCache{}}
			events := googleConvertedEvents(t, usageTestSSE(frames...), replay, func(string) (*http.Response, error) {
				t.Fatal("unexpected resume")
				return nil, nil
			})
			final := events[len(events)-1]
			if final.Get("type").Str != "response.failed" || replay.cache.bytes != 0 || (name == "error" && final.Get("response.error.status_code").Int() != 504) {
				t.Fatal(events)
			}
		})
	}
}

type googleInteractionCloseTracker struct {
	io.ReadCloser
	closed atomic.Int32
}

func (r *googleInteractionCloseTracker) Close() error {
	r.closed.Add(1)
	return r.ReadCloser.Close()
}

func TestGoogleInteractionResponseSSECloseDuringResume(t *testing.T) {
	first := &googleInteractionCloseTracker{ReadCloser: usageTestSSE(`{"event_type":"interaction.completed","interaction":{"status":"requires_continuation","continuation_token":"t"}}`)}
	second := &googleInteractionCloseTracker{ReadCloser: usageTestSSE("[DONE]")}
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	resp, err := convertGoogleInteractionResponse(googleResponseFixture(first), true, "model", nil, false, nil, func(string) (*http.Response, error) {
		close(started)
		<-release
		return googleResponseFixture(second), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		defer close(done)
		_, _ = io.Copy(io.Discard, resp.Body)
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("resume not attempted")
	}
	_ = resp.Body.Close()
	close(release)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("blocked Read")
	}
	_ = resp.Body.Close()
	if first.closed.Load() != 1 || second.closed.Load() != 1 {
		t.Fatal("unexpected body closes")
	}
}

func TestGoogleInteractionResponseParallelTools(t *testing.T) {
	events := googleConvertedEvents(t, usageTestSSE(
		`{"event_type":"step.start","index":0,"step":{"type":"function_call","name":"a","id":"call_a"}}`,
		`{"event_type":"step.start","index":1,"step":{"type":"function_call","name":"b","id":"call_b"}}`,
		`{"event_type":"step.delta","index":1,"delta":{"type":"arguments_delta","arguments":"{\"n\":2}"}}`,
		`{"event_type":"step.stop","index":1}`,
		`{"event_type":"step.delta","index":0,"delta":{"type":"arguments_delta","arguments":"{\"n\":1}"}}`,
		`{"event_type":"step.stop","index":0}`,
		`{"event_type":"interaction.completed","interaction":{"status":"requires_action"}}`,
	), nil, nil)
	var ids []string
	for _, event := range events {
		switch event.Get("type").Str {
		case "response.output_item.added", "response.output_item.done":
			ids = append(ids, event.Get("item.call_id").Str)
		case "response.function_call_arguments.delta":
			ids = append(ids, event.Get("delta").Str)
		}
	}
	if strings.Join(ids, " ") != `call_a {"n":1} call_a call_b {"n":2} call_b` {
		t.Fatal(events)
	}
}

func TestGoogleInteractionResponseLiveDeltas(t *testing.T) {
	r, w := io.Pipe()
	defer w.Close()
	resp, err := convertGoogleInteractionResponse(googleResponseFixture(r), true, "model", nil, false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	events := make(chan gjson.Result, 32)
	go func() {
		defer close(events)
		_ = ReadSSEStream(resp.Body, func(data []byte) bool {
			events <- gjson.ParseBytes(data)
			return true
		})
	}()
	send := func(raw string) {
		t.Helper()
		if _, err := io.WriteString(w, "data: "+raw+"\n\n"); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(kind string) gjson.Result {
		t.Helper()
		timeout := time.After(2 * time.Second)
		for {
			select {
			case e, ok := <-events:
				if !ok {
					t.Fatal("unexpected EOF")
				}
				if e.Get("type").Str == kind {
					return e
				}
				if e.Get("response.status").Str == "completed" || e.Get("response.status").Str == "failed" {
					t.Fatalf("terminal before %s: %s", kind, e.Raw)
				}
			case <-timeout:
				t.Fatalf("blocked waiting for %s", kind)
			}
		}
	}
	send(`{"event_type":"step.start","index":0,"step":{"type":"model_output"}}`)
	send(`{"event_type":"step.delta","index":0,"delta":{"type":"text","text":"partial"}}`)
	if wait("response.output_text.delta").Get("delta").Str != "partial" {
		t.Fatal("missing partial text")
	}
	send(`{"event_type":"step.stop","index":0}`)
	send(`{"event_type":"step.start","index":1,"step":{"type":"function_call","id":"x","name":"lookup"}}`)
	send(`{"event_type":"step.delta","index":1,"delta":{"type":"arguments_delta","arguments":"{"}}`)
	if wait("response.function_call_arguments.delta").Get("delta").Str != "{" {
		t.Fatal("missing argument fragment")
	}
	send(`{"event_type":"step.delta","index":1,"delta":{"type":"arguments_delta","arguments":"}"}}`)
	send(`{"event_type":"step.stop","index":1}`)
	send(`{"event_type":"interaction.completed","interaction":{"status":"incomplete","usage":{"total_output_tokens":4}}}`)
	final := wait("response.incomplete")
	if final.Get("response.incomplete_details.reason").Str != "max_output_tokens" || final.Get("response.usage.output_tokens").Int() != 4 {
		t.Fatal(final)
	}
}

func TestGoogleInteractionResponseToolReplayPrecision(t *testing.T) {
	replay := &antigravityToolReplay{cache: &antigravitySignatureCache{}}
	got := googleConvertedJSON(t, `{"status":"requires_action","steps":[{"type":"function_call","id":"a","name":"lookup","arguments":{"id":9007199254740993},"signature":"private-precise"}]}`, false, replay, nil)
	lookup := func(id string) string {
		args := googleInteractionsObject([]byte(`{"id":` + id + `}`))
		return replay.lookup(map[string]any{"id": "a", "name": "lookup", "args": args})
	}
	if got.Get("output.0.arguments").Str != `{"id":9007199254740993}` || lookup("9007199254740993") != "private-precise" || lookup("9007199254740992") != "" {
		t.Fatal("large numeric argument changed during signature replay")
	}
}

func TestGoogleInteractionResponseQuotaDetails(t *testing.T) {
	events := googleConvertedEvents(t, usageTestSSE(
		`{"event_type":"error","error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"private-token","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"RATE_LIMIT_EXCEEDED","metadata":{"consumer":"private-project","model":"gemini-test"}},{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"3s"},{"@type":"type.googleapis.com/google.rpc.QuotaFailure","violations":[{"subject":"private-project","quotaValue":"0"}]}]}}`,
	), nil, nil)
	got := events[len(events)-1].Get("response.error")
	if got.Get("status_code").Int() != 429 || got.Get("status").Str != "RESOURCE_EXHAUSTED" ||
		got.Get("details.0.metadata.model").Str != "gemini-test" || got.Get("details.1.retryDelay").Str != "3s" ||
		got.Get("details.2.violations.0.quotaValue").Str != "0" {
		t.Fatal(got)
	}
}
