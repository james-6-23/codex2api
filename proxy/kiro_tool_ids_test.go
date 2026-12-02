package proxy

import (
	"net/http"
	"strings"
	"testing"
)

func TestKiroToolUseIDKeepsValidAndMapsInvalid(t *testing.T) {
	for _, id := range []string{"toolu_01AbC-x_9", "call_" + strings.Repeat("a", 59)} {
		if got := kiroToolUseID(id); got != id {
			t.Fatalf("valid id %q changed to %q", id, got)
		}
	}
	for _, id := range []string{"call.search:1", "functions/read 0", "调用1", "call_" + strings.Repeat("a", 60)} {
		got := kiroToolUseID(id)
		if got == id || len(got) != kiroToolUseIDMaxLen || !strings.HasPrefix(got, "toolu_") || kiroToolUseID(id) != got {
			t.Fatalf("invalid id %q mapped to %q", id, got)
		}
		if kiroToolUseID(got) != got {
			t.Fatalf("mapped id %q is not stable", got)
		}
	}
}

func TestConvertKiroRequestMapsToolIDsAndToolReferences(t *testing.T) {
	longName := "mcp__plugin_very_long_server_name__extremely_long_tool_name_exceeds_63"
	body := `{
	  "model":"claude-sonnet-4-6","max_tokens":1024,
	  "tools":[
	    {"name":"ToolSearch","description":"Find tools","input_schema":{"type":"object","properties":{}}},
	    {"name":"Read","description":"Read files","defer_loading":true,"input_schema":{"type":"object","properties":{}}},
	    {"name":"` + longName + `","description":"Long","defer_loading":true,"input_schema":{"type":"object","properties":{}}}
	  ],
	  "messages":[
	    {"role":"user","content":"load tools"},
	    {"role":"assistant","content":[{"type":"tool_use","id":"call.search:1","name":"ToolSearch","input":{"query":"select:Read"}}]},
	    {"role":"user","content":[{"type":"tool_result","tool_use_id":"call.search:1","content":[
	      {"type":"text","text":"Found 2 tools:"},
	      {"type":"tool_reference","tool_name":"Read"},
	      {"type":"tool_reference","tool_name":"` + longName + `"},
	      {"type":"tool_reference"}
	    ]}]}
	  ]}`
	req, err := parseKiroInboundRequest([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	conversion, err := convertKiroRequest(req, kiroPurposeGenerate)
	if err != nil {
		t.Fatal(err)
	}
	mapped := kiroToolUseID("call.search:1")
	var historyID string
	for _, entry := range conversion.Request.ConversationState.History {
		if entry.Assistant != nil && len(entry.Assistant.ToolUses) > 0 {
			historyID = entry.Assistant.ToolUses[0].ToolUseID
		}
	}
	results := conversion.Request.ConversationState.CurrentMessage.UserInputMessage.UserInputMessageContext.ToolResults
	if historyID != mapped || len(results) != 1 || results[0].ToolUseID != mapped {
		t.Fatalf("tool ids: history=%q results=%+v want %q", historyID, results, mapped)
	}
	short := kiroShortenToolName(longName)
	want := "Found 2 tools:\nLoaded tool: Read\nLoaded tool: " + short + "\n[tool_reference content omitted: not supported by this gateway]"
	if got := results[0].text(); got != want {
		t.Fatalf("tool_reference content = %q want %q", got, want)
	}
	if conversion.ToolNameMap[short] != longName {
		t.Fatalf("long tool name not mapped back: %v", conversion.ToolNameMap)
	}
}

func TestKiroCompactionFallbackUsesMappedToolIDs(t *testing.T) {
	messages, err := kiroPrepareCompactionMessages([]byte(`{"model":"m","input":[{"role":"user","content":"hi"},{"type":"function_call","call_id":"call.x:1","name":"shell","arguments":"{}"}]}`), http.Header{}, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(messages), `{\"`+kiroToolUseID("call.x:1")+`\":\"shell\"}`) {
		t.Fatalf("fallback mapping does not use the Kiro tool id: %s", messages)
	}
}
