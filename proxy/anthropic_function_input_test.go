package proxy

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func TestAnthropicFunctionInputDoneRecoversArguments(t *testing.T) {
	arguments := `{"query":"select:WebSearch","max_results":1}`
	added := []byte(`{"type":"response.output_item.added","item":{"id":"fc_search","type":"function_call","call_id":"fc_toolu_search","name":"ToolSearch"}}`)
	done := customToolTestEvent("response.function_call_arguments.done", map[string]any{"item_id": "fc_search", "arguments": arguments})
	itemDone := customToolTestEvent("response.output_item.done", map[string]any{"item": map[string]any{"id": "fc_search", "type": "function_call", "call_id": "fc_toolu_search", "name": "ToolSearch", "arguments": arguments}})
	completed := customToolTestEvent("response.completed", map[string]any{"response": map[string]any{"status": "completed", "output": []any{map[string]any{"id": "fc_search", "type": "function_call", "call_id": "fc_toolu_search", "name": "ToolSearch", "arguments": arguments}}}})
	for name, events := range map[string][][]byte{
		"arguments done only": {added, done, itemDone, completed},
		"item done only":      {added, itemDone, completed},
		"completed only":      {added, completed},
		"partial delta":       {added, customToolTestEvent("response.function_call_arguments.delta", map[string]any{"item_id": "fc_search", "delta": `{"query":"`}), done, itemDone, completed},
		"complete deltas":     {added, customToolTestEvent("response.function_call_arguments.delta", map[string]any{"item_id": "fc_search", "delta": arguments}), done, done, itemDone, completed},
	} {
		t.Run(name, func(t *testing.T) {
			translator := newAnthropicStreamTranslator("claude-sonnet-4-6")
			accumulator := newAnthropicResponseAccumulator("claude-sonnet-4-6")
			var streamed strings.Builder
			for _, event := range events {
				translated := translator.translateEvent(event)
				for _, item := range translated {
					if item.Delta != nil && item.Delta.Type == "input_json_delta" {
						streamed.WriteString(item.Delta.PartialJSON)
					}
				}
				accumulator.apply(translated)
			}
			if translator.toolInputError != nil {
				t.Fatal(translator.toolInputError)
			}
			if streamed.String() != arguments {
				t.Fatalf("streamed arguments = %q, want %q", streamed.String(), arguments)
			}
			response := accumulator.build(completed)
			if len(response.Content) != 1 || string(response.Content[0].Input) != arguments || response.Content[0].ID != "toolu_search" {
				t.Fatalf("tool input or call identity was lost: %+v", response.Content)
			}
		})
	}
}

func TestAnthropicFunctionInputDoneRejectsInvalidArguments(t *testing.T) {
	for name, final := range map[string]any{
		"divergent":  `{"other":1}`,
		"malformed":  `{"query":`,
		"array":      `[1,2]`,
		"non-string": map[string]any{"query": "read"},
	} {
		t.Run(name, func(t *testing.T) {
			translator := newAnthropicStreamTranslator("claude-sonnet-4-6")
			translator.translateEvent([]byte(`{"type":"response.output_item.added","item":{"type":"function_call","id":"fc_search","call_id":"fc_toolu_search","name":"ToolSearch"}}`))
			translator.translateEvent(customToolTestEvent("response.function_call_arguments.delta", map[string]any{"delta": `{"query":"`}))
			translator.translateEvent(customToolTestEvent("response.function_call_arguments.done", map[string]any{"item_id": "fc_search", "arguments": final}))
			if translator.toolInputError == nil {
				t.Fatal("invalid canonical arguments were accepted")
			}
			if events := translator.translateEvent([]byte(`{"type":"response.completed","response":{"output":[]}}`)); len(events) != 0 {
				t.Fatal("invalid arguments produced a successful terminal event")
			}
		})
	}
	t.Run("delta after done", func(t *testing.T) {
		translator := newAnthropicStreamTranslator("claude-sonnet-4-6")
		translator.translateEvent([]byte(`{"type":"response.output_item.added","item":{"type":"function_call","id":"fc_search","name":"ToolSearch"}}`))
		translator.translateEvent([]byte(`{"type":"response.function_call_arguments.done","item_id":"fc_search","arguments":"{}"}`))
		translator.translateEvent([]byte(`{"type":"response.function_call_arguments.delta","item_id":"fc_search","delta":"{}"}`))
		if translator.toolInputError == nil {
			t.Fatal("arguments continued after the done event")
		}
	})
	t.Run("different item", func(t *testing.T) {
		translator := newAnthropicStreamTranslator("claude-sonnet-4-6")
		translator.translateEvent([]byte(`{"type":"response.output_item.added","item":{"type":"function_call","id":"fc_search","name":"ToolSearch"}}`))
		translator.translateEvent([]byte(`{"type":"response.function_call_arguments.done","item_id":"fc_other","arguments":"{}"}`))
		if translator.toolInputError == nil {
			t.Fatal("arguments from another item were attributed to the current call")
		}
	})
	t.Run("oversized final", func(t *testing.T) {
		translator := newAnthropicStreamTranslator("claude-sonnet-4-6")
		translator.finishFunctionToolInput(gjson.Result{Type: gjson.String, Str: strings.Repeat("x", responseCacheMaxEntry+1)}, false)
		if translator.toolInputError == nil {
			t.Fatal("oversized completed arguments were accepted")
		}
	})
	t.Run("oversized delta", func(t *testing.T) {
		translator := newAnthropicStreamTranslator("claude-sonnet-4-6")
		translator.translateEvent([]byte(`{"type":"response.output_item.added","item":{"type":"function_call","name":"ToolSearch"}}`))
		translator.currentToolInputBuffer.WriteString(strings.Repeat("x", responseCacheMaxEntry))
		translator.translateEvent([]byte(`{"type":"response.function_call_arguments.delta","delta":"x"}`))
		if translator.toolInputError == nil {
			t.Fatal("oversized streamed arguments were accepted")
		}
	})
}

func TestMessagesFunctionInputDoneRecoversArguments(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(map[bool]string{false: "nonstream", true: "stream"}[stream], func(t *testing.T) {
			handler, _ := newAnthropicStreamFailureTestHandler(t, func(_ int32, w http.ResponseWriter) {
				writeCodexSSE(w,
					`{"type":"response.output_item.added","item":{"id":"fc_search","type":"function_call","call_id":"fc_toolu_search","name":"ToolSearch"}}`,
					`{"type":"response.function_call_arguments.done","item_id":"fc_search","arguments":"{\"query\":\"select:WebSearch\"}"}`,
					`{"type":"response.output_item.done","item":{"id":"fc_search","type":"function_call","call_id":"fc_toolu_search","name":"ToolSearch","arguments":"{\"query\":\"select:WebSearch\"}"}}`,
					`{"type":"response.completed","response":{"status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1}}}`,
				)
			})
			previous := CurrentRuntimeSettings()
			runtime := previous
			runtime.CodexForceWebsocket = false
			ApplyRuntimeSettings(runtime)
			t.Cleanup(func() { ApplyRuntimeSettings(previous) })
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(fmt.Sprintf(`{"model":"claude-sonnet-4-6","stream":%t,"messages":[{"role":"user","content":"Find WebSearch."}]}`, stream)))
			handler.Messages(ctx)
			if recorder.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
			}
			if stream {
				if !strings.Contains(recorder.Body.String(), `\"query\":\"select:WebSearch\"`) || !strings.Contains(recorder.Body.String(), "event: message_stop") {
					t.Fatalf("stream lost completed tool arguments: %s", recorder.Body.String())
				}
			} else if gjson.GetBytes(recorder.Body.Bytes(), "content.0.input.query").String() != "select:WebSearch" {
				t.Fatalf("nonstream response lost completed tool arguments: %s", recorder.Body.String())
			}
		})
	}
}

func TestAnthropicMessagesTruncatedFunctionInput(t *testing.T) {
	const partial = `{"query":"unfin`
	added := []byte(`{"type":"response.output_item.added","item":{"type":"function_call","id":"fc_search","call_id":"fc_toolu_search","name":"search"}}`)
	delta := customToolTestEvent("response.function_call_arguments.delta", map[string]any{"item_id": "fc_search", "delta": partial})
	for _, tc := range []struct {
		name, itemStatus, arguments string
		emitTool, wantError         bool
	}{
		{"streamed partial", "incomplete", partial + "ished", true, false},
		{"terminal only", "incomplete", partial, false, false},
		{"no arguments yet", "incomplete", "", false, false},
		{"complete item still validates", "completed", partial, true, true},
		{"complete malformed snapshot still validates", "completed", partial, false, true},
		{"contradictory partial", "incomplete", `{"other":`, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := map[string]any{"type": "function_call", "id": "fc_search", "call_id": "fc_toolu_search", "name": "search", "status": tc.itemStatus, "arguments": tc.arguments}
			terminal := customToolTestEvent("response.incomplete", map[string]any{"response": map[string]any{
				"status": "incomplete", "incomplete_details": map[string]any{"reason": "max_output_tokens"},
				"output": []any{item}, "usage": map[string]any{"output_tokens": 11},
			}})
			translator := newAnthropicStreamTranslator("test")
			accumulator := newAnthropicResponseAccumulator("test")
			var fragments strings.Builder
			var stopReason string
			frames := [][]byte{terminal}
			if tc.emitTool {
				frames = [][]byte{added, delta, terminal}
			}
			for _, frame := range frames {
				events := translator.translateEvent(frame)
				accumulator.apply(events)
				for _, event := range events {
					if event.Delta != nil {
						fragments.WriteString(event.Delta.PartialJSON)
						if event.Delta.StopReason != nil {
							stopReason = *event.Delta.StopReason
						}
					}
				}
			}
			if tc.wantError {
				if translator.toolInputError == nil || stopReason != "" {
					t.Fatalf("expected invalid arguments, got error=%v stop=%q", translator.toolInputError, stopReason)
				}
				return
			}
			if translator.toolInputError != nil || stopReason != "max_tokens" || tc.emitTool && fragments.String() != tc.arguments {
				t.Fatalf("error=%v stop=%q arguments=%q", translator.toolInputError, stopReason, fragments.String())
			}
			response := accumulator.build(terminal)
			if anthropicStopReasonValue(response.StopReason) != "max_tokens" || len(response.Content) != 0 || response.Usage.OutputTokens != 11 {
				t.Fatalf("buffered response unexpectedly returned tool input or lost the terminal: %+v", response)
			}
		})
	}
}

func TestMessagesChatLengthPreservesTextAndUsage(t *testing.T) {
	previous := CurrentRuntimeSettings()
	runtime := previous
	runtime.CodexForceWebsocket = false
	ApplyRuntimeSettings(runtime)
	t.Cleanup(func() { ApplyRuntimeSettings(previous) })
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%t", stream), func(t *testing.T) {
			handler, calls := newAnthropicStreamFailureTestHandler(t, func(_ int32, w http.ResponseWriter) {
				chat := "data: " + `{"choices":[{"delta":{"content":"before cutoff"}}]}` + "\n\n" +
					"data: " + `{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_search","function":{"name":"search","arguments":"{\"query\":"}}]},"finish_reason":"length"}]}` + "\n\n" +
					"data: " + `{"choices":[],"usage":{"prompt_tokens":9,"completion_tokens":12}}` + "\n\ndata: [DONE]\n\n"
				responses := newChatToResponsesReader(io.NopCloser(strings.NewReader(chat)), "test")
				defer responses.Close()
				_, _ = io.Copy(w, responses)
			})
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(fmt.Sprintf(`{"model":"claude-sonnet-4-6","stream":%t,"messages":[{"role":"user","content":"Search."}]}`, stream)))
			handler.Messages(c)
			body := recorder.Body.String()
			if calls.Load() != 1 || recorder.Code != http.StatusOK || !strings.Contains(body, "before cutoff") || !strings.Contains(body, `"stop_reason":"max_tokens"`) || !strings.Contains(body, `"output_tokens":12`) {
				t.Fatalf("calls=%d status=%d body=%s", calls.Load(), recorder.Code, body)
			}
			if stream {
				if !strings.Contains(body, "event: message_stop") || strings.Contains(body, "event: error") {
					t.Fatalf("invalid stream terminal: %s", body)
				}
			} else if !gjson.Valid(body) || len(gjson.Get(body, "content").Array()) != 1 || gjson.Get(body, "content.0.type").String() != "text" {
				t.Fatalf("incomplete tool survived in buffered message: %s", body)
			}
		})
	}
}

func TestAnthropicTruncatedCustomInputDoesNotBecomeBufferedToolUse(t *testing.T) {
	for _, emitTool := range []bool{false, true} {
		translator := newAnthropicStreamTranslator("test")
		accumulator := newAnthropicResponseAccumulator("test")
		if emitTool {
			accumulator.apply(translator.translateEvent([]byte(`{"type":"response.output_item.added","item":{"type":"custom_tool_call","id":"ct_tool","call_id":"call_tool","name":"patch"}}`)))
			accumulator.apply(translator.translateEvent([]byte(`{"type":"response.custom_tool_call_input.delta","item_id":"ct_tool","delta":"half"}`)))
		}
		terminal := []byte(`{"type":"response.incomplete","response":{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[{"type":"custom_tool_call","id":"ct_tool","call_id":"call_tool","name":"patch","input":"half fragment","status":"incomplete"}]}}`)
		accumulator.apply(translator.translateEvent(terminal))
		response := accumulator.build(terminal)
		if translator.toolInputError != nil || anthropicStopReasonValue(response.StopReason) != "max_tokens" || len(response.Content) != 0 {
			t.Fatalf("emitTool=%v error=%v response=%+v", emitTool, translator.toolInputError, response)
		}
	}
}
