package proxy

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/codex2api/auth"
	"github.com/tidwall/gjson"
)

func chatBridgeEvents(t *testing.T, chunks ...string) []gjson.Result {
	t.Helper()
	source := "data: " + strings.Join(chunks, "\n\ndata: ") + "\n\n"
	reader := newChatToResponsesReader(io.NopCloser(strings.NewReader(source)), "test")
	defer reader.Close()
	body, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	return grokResponseSSEEvents(body)
}

func TestChatBridgeStreamsDeclaredNamesAfterFragments(t *testing.T) {
	upstream := &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(""))}
	adaptGrokProtocolResponse(upstream, GrokProtocolResponses, GrokProtocolChatCompletions, "test", true, []byte(
		`{"tools":[{"function":{"name":"read"}},{"function":{"name":"read_file"}},{"function":{"name":"write"}}]}`,
	))
	defer upstream.Body.Close()
	reader := upstream.Body.(*chatToResponsesReader)
	readChunk := func(raw string) []gjson.Result {
		t.Helper()
		reader.translate([]byte(raw))
		return grokResponseSSEEvents(reader.queue.Next(reader.queue.Len()))
	}
	events := readChunk(`{"choices":[{"delta":{"tool_calls":[{"id":"a","function":{"name":"read","arguments":"{\"x\":"}}]}}]}`)
	for _, event := range events {
		if event.Get("type").String() != "response.created" {
			t.Fatalf("published ambiguous name too early: %s", event.Raw)
		}
	}
	events = readChunk(`{"choices":[{"delta":{"tool_calls":[{"id":"a","function":{"name":"_file"}}]}}]}`)
	if len(events) != 2 || events[0].Get("item.name").String() != "read_file" || events[1].Get("delta").String() != `{"x":` {
		t.Fatalf("expected complete name and pending arguments before the finish chunk, got %v", events)
	}
	events = readChunk(`{"choices":[{"delta":{"tool_calls":[{"id":"b","function":{"name":"write"}}]}}]}`)
	if len(events) != 1 || events[0].Get("item.name").String() != "write" {
		t.Fatalf("expected immediate announcement of unambiguous name, got %v", events)
	}
}

func TestChatBridgeIncompleteTerminal(t *testing.T) {
	events := chatBridgeEvents(t,
		`{"choices":[{"delta":{"tool_calls":[{"id":"a","function":{"name":"read","arguments":"{"}}]},"finish_reason":"length"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":7,"completion_tokens":2}}`,
		`[DONE]`,
	)
	for _, event := range events {
		switch event.Get("type").String() {
		case "response.completed", "response.output_item.done", "response.function_call_arguments.done":
			t.Fatalf("premature completion: %s", event.Raw)
		}
	}
	if len(events) == 0 {
		t.Fatal("missing terminal")
	}
	last := events[len(events)-1]
	if last.Get("type").String() != "response.incomplete" || last.Get("response.status").String() != "incomplete" ||
		last.Get("response.incomplete_details.reason").String() != "max_output_tokens" || last.Get("response.usage.output_tokens").Int() != 2 ||
		last.Get("response.output.0.status").String() != "incomplete" || last.Get("response.output.0.arguments").String() != "{" {
		t.Fatalf("unexpected terminal: %s", last.Raw)
	}
}

func TestChatBridgeMessagesDoesNotPublishTruncatedTool(t *testing.T) {
	frames := []string{
		`{"choices":[{"delta":{"content":"partial text"}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"id":"a","function":{"name":"read","arguments":"{"}}]},"finish_reason":"length"}]}`,
	}
	source := "data: " + strings.Join(frames, "\n\ndata: ") + "\n\n"
	resp := &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(source))}
	adaptGrokProtocolResponse(resp, GrokProtocolMessages, GrokProtocolChatCompletions, "test", true, nil)
	defer resp.Body.Close()
	stream, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	translator := newAnthropicStreamTranslator("test")
	acc := newAnthropicResponseAccumulator("test")
	var terminal gjson.Result
	for _, event := range grokResponseSSEEvents(stream) {
		if event.Get("item.type").String() == "function_call" {
			t.Fatalf("published unfinished tool: %s", event.Raw)
		}
		acc.apply(translator.translateEvent([]byte(event.Raw)))
		terminal = event
	}
	if terminal.Get("type").String() != "response.incomplete" || terminal.Get("response.output.1.arguments").String() != "{" {
		t.Fatalf("partial tool missing from canonical terminal: %s", terminal.Raw)
	}
	message := acc.build([]byte(terminal.Raw))
	if translator.toolInputError != nil || anthropicStopReasonValue(message.StopReason) != "max_tokens" ||
		len(message.Content) != 1 || message.Content[0].Text != "partial text" {
		t.Fatalf("truncated Messages output: %+v, err=%v", message, translator.toolInputError)
	}
}

func TestChatBridgeParallelToolIdentity(t *testing.T) {
	const finish = `{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`
	tests := []struct {
		name   string
		chunks []string
	}{
		{"indexless fragments by ID across chunks", []string{
			`{"choices":[{"delta":{"tool_calls":[{"id":"a","function":{"name":"read","arguments":"{\"x\":"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":null,"id":"b","function":{"name":"write","arguments":"{\"y\":"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"function":{"arguments":"2}"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"id":"a","function":{"arguments":"1}"}}]}}]}`,
		}},
		{"indexless parallel arrays and reordered IDs", []string{
			`{"choices":[{"delta":{"tool_calls":[{"id":"a","function":{"name":"re"}},{"id":"b","index":null,"function":{"name":"wr"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"id":"b","function":{"name":"ite"}},{"id":"a","function":{"name":"ad"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"function":{"arguments":"{\"y\":2}"}},{"function":{"arguments":"{\"x\":1}"}}]}}]}`,
		}},
		{"sparse explicit index together with unindexed call", []string{
			`{"choices":[{"delta":{"tool_calls":[{"id":"a","function":{"name":"read"}},{"index":0,"id":"b","function":{"name":"write"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":7,"id":"a","function":{"arguments":"{\"x\":1}"}},{"index":0,"function":{"arguments":"{\"y\":2}"}}]}}]}`,
		}},
		{"late IDs for parallel anonymous slots", []string{
			`{"choices":[{"delta":{"tool_calls":[{"function":{"name":"re"}},{"function":{"name":"wr"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"id":"a","function":{"name":"ad","arguments":"{\"x\":1}"}},{"id":"b","function":{"name":"ite","arguments":"{\"y\":2}"}}]}}]}`,
		}},
		{"individual announcements then anonymous array", []string{
			`{"choices":[{"delta":{"tool_calls":[{"id":"a","function":{"name":"read"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"id":"b","function":{"name":"write"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"function":{"arguments":"{\"x\":1}"}},{"function":{"arguments":"{\"y\":2}"}}]}}]}`,
		}},
		{"provider repeats identification when sending arguments", []string{
			`{"choices":[{"delta":{"tool_calls":[{"id":"a","function":{"name":"read"}},{"id":"b","function":{"name":"write"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"id":"a","function":{"name":"read","arguments":"{\"x\":1}"}},{"id":"b","function":{"name":"write","arguments":"{\"y\":2}"}}]}}]}`,
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			events := chatBridgeEvents(t, append(test.chunks, finish)...)
			translator := NewStreamTranslator("chat", "test", 1)
			added := make(map[string]string)
			args := make(map[string]string)
			for _, event := range events {
				switch event.Get("type").String() {
				case "response.output_item.added":
					id := event.Get("item.call_id").String()
					if _, duplicate := added[id]; duplicate {
						t.Fatalf("duplicate announcement for %q", id)
					}
					added[id] = event.Get("item.name").String()
				case "response.function_call_arguments.delta":
					id := event.Get("item_id").String()
					if added[id] == "" {
						t.Fatalf("arguments before tool announcement: %s", event.Raw)
					}
					args[id] += event.Get("delta").String()
				}
				translator.TranslateParsed(event)
			}
			if len(events) == 0 {
				t.Fatal("empty stream")
			}
			last := events[len(events)-1]
			if err := translator.ToolArgumentsError(); err != nil {
				t.Fatalf("Responses to Chat round trip: %v", err)
			}
			output := last.Get("response.output").Array()
			if last.Get("type").String() != "response.completed" || len(output) != 2 || len(added) != 2 {
				t.Fatalf("expected two completed calls, got %s", last.Raw)
			}
			for i, want := range []struct{ id, name, args string }{{"a", "read", `{"x":1}`}, {"b", "write", `{"y":2}`}} {
				item := output[i]
				if item.Get("call_id").String() != want.id || item.Get("name").String() != want.name || item.Get("arguments").String() != want.args ||
					added[want.id] != want.name || args[want.id] != want.args {
					t.Fatalf("call %s: added=%q deltas=%q terminal=%s", want.id, added[want.id], args[want.id], item.Raw)
				}
			}
		})
	}
}

func TestChatBridgeMessagesRoutesSerializeParallelTools(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !strings.HasSuffix(req.URL.Path, "/chat/completions") {
			t.Errorf("unexpected upstream route %q", req.URL.Path)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, chunk := range []string{
			`{"choices":[{"delta":{"content":"working"}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"id":"a","function":{"name":"read","arguments":"{\"x\":"}},{"id":"b","function":{"name":"write","arguments":"{\"y\":"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"id":"b","function":{"arguments":"2}"}},{"id":"a","function":{"arguments":"1}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		} {
			fmt.Fprintf(w, "data: %s\n\n", chunk)
		}
	}))
	defer upstream.Close()
	grok := &auth.Account{UpstreamType: auth.UpstreamGrok, APIKey: "test", BaseURL: upstream.URL + "/v1"}
	grok.SetGrokRoutingState(auth.GrokRoutingState{Models: []auth.GrokModelRoute{{ModelID: "grok-4.5", BaseURL: grok.BaseURL, APIBackend: auth.GrokProtocolChatCompletions}}})
	openCode := &auth.Account{UpstreamType: auth.UpstreamOpenCode, APIKey: "test", BaseURL: upstream.URL + "/v1", OpenCode: auth.OpenCodeCredential{Mode: auth.OpenCodeModeGo}}
	for _, tc := range []struct {
		model   string
		account *auth.Account
		execute func(context.Context, *auth.Account, GrokProtocol, []byte, []byte, string, http.Header) (*http.Response, error)
	}{
		{"grok-4.5", grok, ExecuteGrokProtocolRequest},
		{"opencode-go/glm-5.3", openCode, ExecuteOpenCodeProtocolRequest},
	} {
		t.Run(tc.model, func(t *testing.T) {
			body := []byte(fmt.Sprintf(`{"model":%q,"stream":true,"messages":[{"role":"user","content":"go"}],"tools":[{"name":"read","input_schema":{"type":"object"}},{"name":"write","input_schema":{"type":"object"}}]}`, tc.model))
			resp, err := tc.execute(context.Background(), tc.account, GrokProtocolMessages, body, nil, "", nil)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			stream, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			translator := newAnthropicStreamTranslator(tc.model)
			acc := newAnthropicResponseAccumulator(tc.model)
			for _, event := range grokResponseSSEEvents(stream) {
				acc.apply(translator.translateEvent([]byte(event.Raw)))
			}
			if err := translator.toolInputError; err != nil {
				t.Fatal(err)
			}
			if len(acc.content) != 3 || acc.content[0].Text != "working" ||
				acc.content[1].Name != "read" || string(acc.content[1].Input) != `{"x":1}` ||
				acc.content[2].Name != "write" || string(acc.content[2].Input) != `{"y":2}` ||
				anthropicStopReasonValue(acc.response.StopReason) != "tool_use" {
				t.Fatalf("unexpected Messages output: %#v stop=%v", acc.content, acc.response.StopReason)
			}
		})
	}
}
