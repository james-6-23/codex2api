package proxy

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

const midTurnHistory = `{"type":"message","role":"developer","content":"lead rules"},
	{"type":"message","role":"user","content":"first question"},
	{"type":"message","role":"assistant","content":[{"type":"output_text","text":"first answer"}]}`

func midTurnBody(items ...string) []byte {
	return []byte(`{"model":"gemini-3.8-flash","instructions":"base","input":[` + strings.Join(append([]string{midTurnHistory}, items...), ",") + `]}`)
}

func geminiMidTurnRequest(t *testing.T, body []byte) gjson.Result {
	t.Helper()
	payload, err := responsesToGeminiInternal(body, "project", "gemini-3.8-flash")
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(payload["request"])
	if err != nil {
		t.Fatal(err)
	}
	return gjson.ParseBytes(encoded)
}

func messagesMidTurnRequest(t *testing.T, body []byte) gjson.Result {
	t.Helper()
	out, err := convertResponsesToMessagesRequest(body)
	if err != nil {
		t.Fatal(err)
	}
	return gjson.ParseBytes(out)
}

// 新一轮追加的 system 消息不能改动上一轮已经发出的前缀，否则上游前缀缓存全部失效。
func TestMidTurnSystemKeepsCachedPrefix(t *testing.T) {
	const reminder = "<system-reminder>\nplan mode is on\n</system-reminder>"
	before := midTurnBody()
	after := midTurnBody(
		`{"type":"message","role":"developer","content":[{"type":"input_text","text":"plan mode is on"}]}`,
		`{"type":"message","role":"user","content":"second question"}`,
	)

	t.Run("gemini", func(t *testing.T) {
		first, second := geminiMidTurnRequest(t, before), geminiMidTurnRequest(t, after)
		if a, b := first.Get("systemInstruction").Raw, second.Get("systemInstruction").Raw; a != b || !strings.Contains(a, "lead rules") {
			t.Fatalf("systemInstruction changed: %s -> %s", a, b)
		}
		for i, content := range first.Get("contents").Array() {
			if got := second.Get("contents").Array()[i].Raw; got != content.Raw {
				t.Fatalf("contents[%d] changed: %s -> %s", i, content.Raw, got)
			}
		}
		if got := second.Get("contents.2.parts.0.text").String(); got != reminder {
			t.Fatalf("reminder = %q", got)
		}
		if got := second.Get("contents.2.parts.1.text").String(); got != "second question" {
			t.Fatalf("text after reminder = %q", got)
		}
	})
	t.Run("messages", func(t *testing.T) {
		first, second := messagesMidTurnRequest(t, before), messagesMidTurnRequest(t, after)
		if a, b := first.Get("system").Raw, second.Get("system").Raw; a != b || !strings.Contains(a, "lead rules") {
			t.Fatalf("system changed: %s -> %s", a, b)
		}
		for i, message := range first.Get("messages").Array() {
			if got := second.Get("messages").Array()[i].Raw; got != message.Raw {
				t.Fatalf("messages[%d] changed: %s -> %s", i, message.Raw, got)
			}
		}
		if role, got := second.Get("messages.2.role").String(), second.Get("messages.2.content.0.text").String(); role != "user" || got != reminder {
			t.Fatalf("reminder = %s %q", role, got)
		}
		if got := second.Get("messages.3.content.0.text").String(); got != "second question" {
			t.Fatalf("text after reminder = %q", got)
		}
	})
}

// 并行工具调用的结果收齐之前插入提醒，会拆散 tool_use/tool_result。
func TestMidTurnSystemWaitsForToolResults(t *testing.T) {
	body := midTurnBody(
		`{"type":"function_call","call_id":"c1","name":"run","arguments":"{}"}`,
		`{"type":"function_call","call_id":"c2","name":"run","arguments":"{}"}`,
		`{"type":"function_call_output","call_id":"c1","output":"one"}`,
		`{"type":"message","role":"system","content":"note"}`,
		`{"type":"function_call_output","call_id":"c2","output":"two"}`,
	)
	const reminder = "<system-reminder>\nnote\n</system-reminder>"

	contents := geminiMidTurnRequest(t, body).Get("contents").Array()
	parts := contents[len(contents)-1].Get("parts").Array()
	if len(parts) != 3 || !parts[0].Get("functionResponse").Exists() || !parts[1].Get("functionResponse").Exists() || parts[2].Get("text").String() != reminder {
		t.Fatalf("gemini tool turn = %s", contents[len(contents)-1].Raw)
	}

	messages := messagesMidTurnRequest(t, body).Get("messages").Array()
	tail := messages[len(messages)-3:]
	if tail[0].Get("content.0.tool_use_id").String() != "c1" || tail[1].Get("content.0.tool_use_id").String() != "c2" || tail[2].Get("content.0.text").String() != reminder {
		t.Fatalf("messages tail = %v", tail)
	}
}

// 工具调用没有等到结果时提醒也不能丢，而且后续对话消息仍排在它之后。
func TestMidTurnSystemFlushesWhenToolResultNeverArrives(t *testing.T) {
	var got []string
	tracker := midTurnSystemTracker{emit: func(text string) { got = append(got, text) }}
	tracker.before("function_call", "", "c1")
	if !tracker.place("a") || len(got) != 0 {
		t.Fatalf("reminder must wait for the tool result, got %v", got)
	}
	tracker.before("message", "user", "")
	if len(got) != 1 {
		t.Fatalf("reminder not flushed before the next user message: %v", got)
	}
	tracker.place("b")
	tracker.flush()
	tracker.flush()
	if len(got) != 2 || !strings.Contains(got[1], "b") {
		t.Fatalf("reminders = %v", got)
	}
}

// 原位保留的提醒仍要经过 systemInstruction 的那套改写。
func TestMidTurnSystemKeepsAntigravityRewrites(t *testing.T) {
	t.Setenv(antigravitySensitivePhrasesEnv, "Custom Agent")
	request := geminiMidTurnRequest(t, midTurnBody(`{"type":"message","role":"developer","content":"Custom Agent update"}`))
	if got := request.Get("contents.2.parts.0.text").String(); !strings.Contains(got, "C\u200Bustom Agent update") {
		t.Fatalf("reminder skipped the system rewrite: %q", got)
	}
}
