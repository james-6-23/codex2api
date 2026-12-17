package proxy

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

func TestToolReferenceTransport(t *testing.T) {
	t.Setenv("CODEX_PRESERVE_OFFICIAL_REQUEST_FIELDS", "")
	const id = "at_01a27eae-8199-71c3-b9ca-174bb9204d26"
	body := []byte(`{"model":"gpt-6.3-astra","previous_response_id":"resp_warm","input":[{"type":"additional_tools","id":"` + id + `","tools":[{"name":"lookup","type":"function"}]},{"type":"item_reference","id":"` + id + `"},{"id":"msg_old","role":"user","content":"hi"}]}`)
	ws, _ := prepareResponsesWebSocketTurnBody(body)
	httpBody := compactHTTPToolIDs(ws)
	for _, path := range []string{"input.0.id", "input.1.id"} {
		if gjson.GetBytes(ws, path).String() != id || gjson.GetBytes(httpBody, path).String() != strings.ReplaceAll(id, "-", "") {
			t.Fatal(path)
		}
	}
	if gjson.GetBytes(ws, "input.2.id").Exists() {
		t.Fatal("leaked ordinary history id")
	}
}

func TestAnthropicServerToolPolicy(t *testing.T) {
	req := `{"model":"claude-opus-4-6","max_tokens":32,"messages":[{"role":"user","content":"hi"}],"tools":[{"type":"web_fetch_20250910","name":"fetch"},{"type":"code_execution_20250522","name":"code"},{"type":"advisor_20260301","name":"adv"},{"type":"tool_search_tool_bm25_20251119","name":"searchtool"},{"name":"web_fetch","input_schema":{"type":"object"}}]}`
	for _, preserve := range []bool{false, true} {
		b, _, err := translateAnthropicToResponses([]byte(req), "", nil, preserve, nil)
		if err != nil || gjson.GetBytes(b, "tools.#").Int() != 1 || gjson.GetBytes(b, "tools.0.name").String() != "web_fetch" {
			t.Fatalf("conversion: %s %v", b, err)
		}
		if preserve {
			chat, err := convertResponsesToChatRequest(b)
			if err != nil || gjson.GetBytes(chat, "tools.0.function.name").String() != "web_fetch" {
				t.Fatal("chat", err)
			}
		}
		forced := strings.Replace(req, `"tools":`, `"tool_choice":{"type":"tool","name":"fetch"},"tools":`, 1)
		if _, _, err := translateAnthropicToResponses([]byte(forced), "", nil, preserve, nil); err == nil {
			t.Fatal("forced unsupported tool accepted")
		}
	}
}

func TestChatBridgeRefusalAndUsage(t *testing.T) {
	for _, finish := range []string{"stop", "content_filter"} {
		src := "data: " + `{"choices":[{"delta":{"refusal":"not "}}]}` + "\n\ndata: " + `{"choices":[{"delta":{"refusal":"allowed"},"finish_reason":"` + finish + `"}]}` + "\n\ndata: " + `{"choices":[],"usage":{"prompt_tokens":31,"completion_tokens":6,"total_tokens":37}}` + "\n\ndata: [DONE]\n\n"
		reader := newChatToResponsesReader(io.NopCloser(strings.NewReader(src)), "test")
		b, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		var events []string
		var terminal gjson.Result
		for _, line := range strings.Split(string(b), "\n") {
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			e := gjson.Parse(line[6:])
			events = append(events, e.Get("type").String())
			terminal = e.Get("response")
		}
		end := "completed"
		if finish == "content_filter" {
			end = "incomplete"
			if terminal.Get("incomplete_details.reason").String() != finish {
				t.Fatal(terminal)
			}
		}
		want := "response.created response.output_item.added response.content_part.added response.refusal.delta response.refusal.delta response.refusal.done response.content_part.done response.output_item.done response." + end
		if strings.Join(events, " ") != want || terminal.Get("output.0.content.0.refusal").String() != "not allowed" || terminal.Get("usage.total_tokens").Int() != 37 {
			t.Fatal(string(b))
		}
	}
}

func TestChatBridgeJSONRefusal(t *testing.T) {
	resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json; charset=utf-8"}}, Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"role":"assistant","refusal":"declined"},"finish_reason":"content_filter"}],"usage":{"prompt_tokens":12,"completion_tokens":3,"total_tokens":15}}`))}
	adaptGrokProtocolResponse(resp, GrokProtocolResponses, GrokProtocolChatCompletions, "test", true, nil)
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil || !strings.Contains(string(b), `"refusal":"declined"`) || !strings.Contains(string(b), `"reason":"content_filter"`) || !strings.Contains(string(b), `"total_tokens":15`) {
		t.Fatalf("refusal not preserved: %s %v", b, err)
	}
}
