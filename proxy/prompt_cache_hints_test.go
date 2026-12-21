package proxy

import (
	"bytes"
	"testing"

	"github.com/tidwall/gjson"
)

func TestPrepareResponsesBodyStripsPromptCacheHints(t *testing.T) {
	raw := []byte(`{"model":"gpt-5.6-sol","prompt_cache_key":"keep","prompt_cache_options":{"mode":"explicit"},"prompt_cache_breakpoint":{"mode":"explicit"},"input":[
		{"type":"message","role":"user","prompt_cache_breakpoint":{"mode":"explicit"},"content":[{"type":"input_text","text":"say prompt_cache_breakpoint","prompt_cache_breakpoint":{"mode":"explicit"}}]},
		{"type":"function_call","call_id":"c1","name":"run","arguments":"{\"prompt_cache_breakpoint\":1}"},
		{"type":"function_call_output","call_id":"c1","output":[{"type":"input_text","text":"ok","prompt_cache_breakpoint":{"mode":"explicit"}}]}
	]}`)
	ws, _ := PrepareResponsesWebSocketBody(raw)
	http, _ := PrepareResponsesBody(raw)
	compact, _ := PrepareCompactResponsesBody(raw)
	for name, body := range map[string][]byte{"http": http, "ws": ws, "compact": compact} {
		if bytes.Contains(body, []byte(`"prompt_cache_breakpoint":{`)) || gjson.GetBytes(body, "prompt_cache_options").Exists() {
			t.Fatalf("%s body kept a cache hint: %s", name, body)
		}
		if gjson.GetBytes(body, "prompt_cache_key").String() != "keep" ||
			gjson.GetBytes(body, "input.0.content.0.text").String() != "say prompt_cache_breakpoint" ||
			gjson.GetBytes(body, "input.1.arguments").String() != `{"prompt_cache_breakpoint":1}` {
			t.Fatalf("%s body lost caller content: %s", name, body)
		}
	}
	// 中转上游可能真的支持显式断点，必须原样保留。
	if relay := PrepareOpenAIResponsesBody(raw); !gjson.GetBytes(relay, "input.0.content.0.prompt_cache_breakpoint").Exists() || !gjson.GetBytes(relay, "prompt_cache_options").Exists() {
		t.Fatalf("relay body lost cache hints: %s", relay)
	}
}
