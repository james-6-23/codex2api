package proxy

import (
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

func TestMessagesBridgeSparseStreamUsage(t *testing.T) {
	const start = `{"type":"message_start","message":{"usage":{"input_tokens":10,"cache_read_input_tokens":2,"output_tokens":5,"output_tokens_details":{"thinking_tokens":3}}}}`
	const stop = `{"type":"message_delta","delta":{"stop_reason":"end_turn"}}`
	const end = `{"type":"message_stop"}`
	for _, tc := range []struct {
		name, terminal                   string
		events                           []string
		input, cached, output, reasoning int64
	}{
		{"start_only_usage", "response.completed", []string{start, stop, end}, 10, 2, 5, 3},
		{"partial_updates", "response.completed", []string{start, `{"type":"message_delta","usage":{"output_tokens":12,"cache_read_input_tokens":4}}`, `{"type":"message_delta","usage":{"input_tokens":11,"output_tokens_details":{"thinking_tokens":7}}}`, stop, end}, 11, 4, 12, 7},
		{"explicit_zero", "response.completed", []string{start, `{"type":"message_delta","usage":{"output_tokens":0,"output_tokens_details":{"thinking_tokens":0}}}`, stop, end}, 10, 2, 0, 0},
		{"reasoning_is_subset", "response.completed", []string{start, `{"type":"message_delta","usage":{"output_tokens":1}}`, stop, end}, 10, 2, 1, 1},
		{"interrupted", "response.failed", []string{start}, 10, 2, 5, 3},
		{"error", "response.failed", []string{start, `{"type":"error","error":{"type":"api_error","message":"lost stream"}}`}, 10, 2, 5, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := newMessagesToResponsesReader(usageTestSSE(tc.events...), "model")
			assertBridgeTerminalUsage(t, body, tc.terminal, tc.input, tc.cached, tc.output, tc.reasoning, tc.input+tc.output)
		})
	}
}

func TestGeminiBridgeSparseStreamUsage(t *testing.T) {
	const input = `{"response":{"usageMetadata":{"promptTokenCount":100,"cachedContentTokenCount":30}}}`
	const output = `{"response":{"candidates":[{"content":{"parts":[{"text":"ok"}]}}],"usageMetadata":{"candidatesTokenCount":20,"thoughtsTokenCount":5,"totalTokenCount":130}}}`
	const emptyStop = `{"response":{"candidates":[{"finishReason":"STOP"}],"usageMetadata":{}}}`
	for _, tc := range []struct {
		name, terminal                   string
		events                           []string
		cached, output, reasoning, total int64
	}{
		{"empty_stop", "response.completed", []string{input, output, emptyStop}, 30, 25, 5, 130},
		{"accounting_alias", "response.completed", []string{strings.Replace(input, "usageMetadata", "cpaUsageMetadata", 1), output, emptyStop}, 30, 25, 5, 130},
		{"sparse_stop", "response.incomplete", []string{input, output, `{"response":{"candidates":[{"finishReason":"MAX_TOKENS"}],"usageMetadata":{"candidatesTokenCount":40,"cachedContentTokenCount":0}}}`}, 0, 45, 5, 145},
		{"zero_reasoning", "response.completed", []string{input, output, `{"response":{"usageMetadata":{"thoughtsTokenCount":0,"totalTokenCount":120}}}`, emptyStop}, 30, 20, 0, 120},
		{"after_stop", "response.completed", []string{geminiUsageTestStopOnly, geminiUsageTestTail, "[DONE]"}, 30, 25, 5, 125},
		{"sparse_tail", "response.completed", []string{input, emptyStop, `{"cpaUsageMetadata":{"candidatesTokenCount":20,"thoughtsTokenCount":5}}`, `{"usageMetadata":{"totalTokenCount":130}}`}, 30, 25, 5, 130},
		{"incomplete_tail", "response.incomplete", []string{input, `{"candidates":[{"finish_reason":"MAX_OUTPUT_TOKENS"}]}`, geminiUsageTestTail}, 30, 25, 5, 125},
		{"repeated_tail", "response.completed", []string{geminiUsageTestTerminal, geminiUsageTestTail, `{"usageMetadata":{"thoughtsTokenCount":0,"totalTokenCount":120}}`}, 30, 20, 0, 120},
		{"interrupted", "response.failed", []string{input, output}, 30, 25, 5, 130},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := newAntigravitySSEResponseBody(usageTestSSE(tc.events...))
			assertBridgeTerminalUsage(t, body, tc.terminal, 100, tc.cached, tc.output, tc.reasoning, tc.total)
		})
	}
}

func TestBridgeMissingUsageDetailStaysAbsent(t *testing.T) {
	for _, tc := range []struct {
		name string
		body io.ReadCloser
		path string
	}{
		{"gemini_empty_metadata", newAntigravitySSEResponseBody(usageTestSSE(`{"candidates":[{"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":null}}`)), "response.usage"},
		{"messages_unreported_thinking", newMessagesToResponsesReader(usageTestSSE(`{"type":"message_start","message":{"usage":{"output_tokens":5}}}`, `{"type":"message_delta","delta":{"stop_reason":"end_turn"}}`, `{"type":"message_stop"}`), "model"), "response.usage.output_tokens_details"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := readAntigravityTestEvents(t, tc.body)
			last := events[len(events)-1]
			if last.Get("type").String() != "response.completed" || last.Get(tc.path).Exists() {
				t.Fatalf("unexpected terminal event: %s", last.Raw)
			}
		})
	}
}

func TestBridgeChatReportsReasoningDetails(t *testing.T) {
	for _, tc := range []struct {
		name, details string
		want          int64
		reported      bool
	}{
		{"reported", `,"output_tokens_details":{"reasoning_tokens":4}`, 4, true},
		{"zero", `,"output_tokens_details":{"reasoning_tokens":0}`, 0, true},
		{"absent", "", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			event := gjson.Parse(`{"type":"response.completed","response":{"usage":{"input_tokens":3,"output_tokens":5,"total_tokens":8` + tc.details + `}}}`)
			stream := NewStreamTranslator("id", "model", 1).TranslateParsedResult(event).Chunk
			buffered := BuildCompactChatResponse("id", "model", 1, "", "", nil, extractUsageFromResult(event.Get("response.usage")), "", "")
			for _, output := range [][]byte{stream, buffered} {
				usage := gjson.GetBytes(output, "usage")
				got := usage.Get("completion_tokens_details.reasoning_tokens")
				if got.Exists() != tc.reported || got.Int() != tc.want || usage.Get("reasoning_tokens").Int() != tc.want || usage.Get("total_tokens").Int() != 8 {
					t.Errorf("unexpected Chat usage: %s", output)
				}
			}
		})
	}
}

func TestAntigravityUsageAcceptsDecodedNumbers(t *testing.T) {
	for _, value := range []any{int(7), int64(7), float32(7), float64(7), json.Number("7")} {
		usage := antigravityUsage(map[string]any{"promptTokenCount": value})
		if got := usage["input_tokens"]; got != int64(7) {
			t.Errorf("%T: got %v, want 7", value, got)
		}
	}
}

func TestGeminiBridgeChatRetainsTotalOnlyUsage(t *testing.T) {
	body := newAntigravitySSEResponseBody(usageTestSSE(
		`{"usageMetadata":{"totalTokenCount":17}}`,
		`{"candidates":[{"finishReason":"STOP"}]}`,
	))
	events := readAntigravityTestEvents(t, body)
	last := events[len(events)-1]
	chunk := NewStreamTranslator("id", "model", 1).TranslateParsedResult(last).Chunk
	if got := gjson.GetBytes(chunk, "usage.total_tokens").Int(); got != 17 {
		t.Fatalf("total-only snapshot was lost in Chat: %s", chunk)
	}
}

func usageTestSSE(events ...string) io.ReadCloser {
	return io.NopCloser(strings.NewReader("data: " + strings.Join(events, "\n\ndata: ") + "\n\n"))
}

func assertBridgeTerminalUsage(t *testing.T, body io.ReadCloser, terminal string, input, cached, output, reasoning, total int64) {
	t.Helper()
	events := readAntigravityTestEvents(t, body)
	for _, event := range events {
		if event.Get("type").String() != terminal {
			continue
		}
		usage := event.Get("response.usage")
		for path, want := range map[string]int64{
			"input_tokens": input, "input_tokens_details.cached_tokens": cached,
			"output_tokens": output, "output_tokens_details.reasoning_tokens": reasoning, "total_tokens": total,
		} {
			if got := usage.Get(path); !got.Exists() || got.Int() != want {
				t.Errorf("%s: got %s, want %d (usage=%s)", path, got.Raw, want, usage.Raw)
			}
		}
		return
	}
	t.Fatalf("missing %s among %v", terminal, events)
}
