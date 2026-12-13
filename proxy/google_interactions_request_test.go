package proxy

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

func googleRequestFixture(t *testing.T, body, level string, stream bool, replay *antigravityToolReplay) gjson.Result {
	t.Helper()
	prepared, _ := prepareAntigravityResponsesTools([]byte(body))
	request, err := buildGoogleInteractionsRequest(prepared, "gemini-4-hydrogen", level, stream, replay)
	if err != nil {
		t.Fatal(err)
	}
	bytes, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	return gjson.ParseBytes(bytes)
}

func TestGoogleInteractionsRequestControls(t *testing.T) {
	request := googleRequestFixture(t, `{
        "model":"gemini-4-hydrogen-xhigh","agent":"private","stream":false,"store":true,
        "instructions":"You are Codex, an agent based on GPT-5. Keep OpenCode unchanged.",
        "input":"OpenCode","reasoning":{"effort":"high","summary":"auto"},
        "temperature":0,"top_p":0.4,"seed":0,"stop":"STOP","max_output_tokens":128,
        "service_tier":"flex","text":{"format":{"type":"json_schema","name":"result","strict":true,"schema":{"type":"object","properties":{"x":{"type":"integer"}}}}},
        "clientInfo":{"name":"private"},"metadata":{"api_key":"private"},"project":"private","user":"private","previous_response_id":"private",
        "continuation_token":"private","previous_interaction_id":"private","webhook_config":{"uris":["private"]},"generation_config":{"other":"private"}
    }`, "xhigh", true, nil)
	if request.Get("model").String() != "gemini-4-hydrogen" || !request.Get("stream").Bool() || request.Get("store").Type != gjson.False || request.Get("service_tier").String() != "flex" || strings.Contains(request.Raw, "private") {
		t.Fatalf("unexpected transport fields: %s", request.Raw)
	}
	if request.Get("input.0.type").String() != "user_input" || request.Get("input.0.content.0.text").String() != "OpenCode" || request.Get("system_instruction").String() != "You are Codex, an agent based on GPT-5. Keep OpenCode unchanged." {
		t.Fatalf("instructions or input were rewritten: %s", request.Raw)
	}
	cfg := request.Get("generation_config")
	if cfg.Get("thinking_level").String() != "xhigh" || cfg.Get("thinking_summaries").String() != "auto" || cfg.Get("max_output_tokens").Int() != 128 ||
		cfg.Get("temperature").Raw != "0" || cfg.Get("seed").Raw != "0" || cfg.Get("top_p").Float() != 0.4 || cfg.Get("stop_sequences.0").String() != "STOP" {
		t.Fatalf("generation config = %s", cfg.Raw)
	}
	if format := request.Get("response_format"); format.Get("mime_type").String() != "application/json" || format.Get("type").String() != "text" || format.Get("schema.properties.x.type").String() != "integer" || format.Get("strict").Exists() {
		t.Fatalf("response format = %s", format.Raw)
	}
	simple := googleRequestFixture(t, `{"input":"hi","reasoning":{"summary":"none"},"text":{"format":{"type":"json_object"}}}`, "", false, nil)
	if simple.Get("stream").Type != gjson.False || simple.Get("generation_config.thinking_level").Exists() || simple.Get("generation_config.thinking_summaries").String() != "none" || simple.Get("response_format.mime_type").String() != "application/json" || simple.Get("response_format.schema").Exists() {
		t.Fatalf("unexpected defaults: %s", simple.Raw)
	}
}

func TestGoogleInteractionsRequestHistoryAndTools(t *testing.T) {
	replay := &antigravityToolReplay{cache: &antigravitySignatureCache{}}
	replay.remember([]antigravityFunctionCall{{CallID: "a", Name: "lookup", Arguments: `{"a":1,"b":2}`, signature: "cached"}})
	request := googleRequestFixture(t, `{
        "instructions":"first","input":[
            {"role":"system","content":[{"type":"input_text","text":"second"}]},
            {"role":"developer","content":"third"},
            {"role":"user","content":"hi"},
            {"type":"reasoning","encrypted_content":"private","summary":[{"type":"summary_text","text":"looking"}]},
            {"role":"assistant","content":[{"type":"output_text","text":"wait"}]},
            {"type":"function_call","call_id":"a","name":"lookup","arguments":"{\"b\":2,\"a\":1}","signature":"private"},
            {"type":"function_call","call_id":"b","name":"lookup","arguments":{},"thoughtSignature":"private"},
            {"type":"function_call_output","call_id":"b","output":{"ok":true}},
            {"type":"function_call_output","call_id":"a","output":[{"type":"input_text","text":"OpenCode"},{"type":"input_image","image_url":"data:image/png;base64,YQ=="}]},
            {"role":"assistant","content":"done"},
            {"role":"developer","content":"mid-turn update"},
            {"role":"user","content":"continue"}
        ],"tools":[{"type":"function","name":"lookup","description":"OpenCode","parameters":{"type":"object","properties":{"key":{"type":"string"}}},"strict":true,"extra":"private"}],
        "tool_choice":{"type":"function","name":"lookup"}
    }`, "high", true, replay)
	if request.Get("system_instruction").String() != "first\n\nsecond\n\nthird" || strings.Contains(request.Raw, "private") || strings.Contains(request.Raw, antigravityGeminiSkipThoughtSignature) {
		t.Fatalf("unexpected system or replay metadata: %s", request.Raw)
	}
	steps := request.Get("input")
	if got := steps.Get("#.type").Raw; got != `["user_input","thought","model_output","function_call","function_call","function_result","function_result","model_output","system_input","user_input"]` {
		t.Fatalf("step order = %s", got)
	}
	if steps.Get("1.summary.0.text").String() != "looking" || steps.Get("3.signature").String() != "cached" || steps.Get("3.arguments.b").Int() != 2 || steps.Get("4.signature").Exists() || steps.Get("5.call_id").String() != "b" || !steps.Get("5.result.ok").Bool() || steps.Get("6.name").String() != "lookup" || steps.Get("6.result.1.type").String() != "image" || steps.Get("8.content.0.text").String() != "mid-turn update" {
		t.Fatalf("steps = %s", steps.Raw)
	}
	if request.Get("tools.0.description").String() != "OpenCode" || request.Get("tools.0.parameters.properties.key.type").String() != "string" || request.Get("tools.0.strict").Exists() || request.Get("generation_config.tool_choice.allowed_tools.tools.0").String() != "lookup" || request.Get("generation_config.tool_choice.allowed_tools.mode").String() != "any" {
		t.Fatalf("tools = %s", request.Raw)
	}
}

func TestGoogleInteractionsRequestInlineMedia(t *testing.T) {
	request := googleRequestFixture(t, `{"input":[{"role":"user","content":[
        {"type":"input_text","text":"media"},
        {"type":"input_image","image_url":{"url":"data:image/jpeg;base64,YQ=="}},
        {"type":"input_audio","audio_url":"data:audio/wav;base64,Yg=="},
        {"type":"input_file","file_data":"data:application/pdf;base64,Yw=="},
        {"type":"input_video","video_url":"data:video/mp4;base64,ZA=="},
        {"type":"input_audio","input_audio":{"format":"mp3","data":"ZQ=="}}
    ]}]}`, "", false, nil)
	content := request.Get("input.0.content")
	if content.Get("#.type").Raw != `["text","image","audio","document","video","audio"]` || content.Get("1.data").String() != "YQ==" || content.Get("2.mime_type").String() != "audio/wav" || content.Get("3.mime_type").String() != "application/pdf" || content.Get("4.data").String() != "ZA==" || content.Get("5.mime_type").String() != "audio/mpeg" || content.Get("5.data").String() != "ZQ==" {
		t.Fatalf("input parts = %s", content.Raw)
	}
}

func TestGoogleInteractionsRequestToolChoice(t *testing.T) {
	const prefix = `{"input":"hi","tools":[{"type":"function","name":"do_it","parameters":{"type":"object"}}],"tool_choice":`
	for choice, want := range map[string]string{
		`"auto"`: `"auto"`, `"none"`: `"none"`, `"required"`: `"any"`,
		`{"type":"allowed_tools","mode":"auto","tools":[{"type":"function","name":"do_it"}]}`: `{"allowed_tools":{"mode":"auto","tools":["do_it"]}}`,
	} {
		request := googleRequestFixture(t, prefix+choice+"}", "", false, nil)
		if got := request.Get("generation_config.tool_choice").Raw; got != want {
			t.Fatalf("choice %s = %s, want %s", choice, got, want)
		}
	}
}

func TestGoogleInteractionsRequestToolHistoryPrecision(t *testing.T) {
	request := googleRequestFixture(t, `{
        "input":[
            {"role":"user","content":"read"},
            {"type":"function_call","name":"lookup","call_id":"a","arguments":"{\"id\":9007199254740993}"},
            {"type":"function_call_output","call_id":"a","output":{"id":9007199254740993}}
        ],
        "tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object","properties":{"id":{"type":"integer","maximum":9007199254740993}}}}}],
        "tool_choice":{"type":"function","function":{"name":"lookup"}},
        "response_format":{"type":"json_schema","json_schema":{"name":"result","schema":{"type":"integer","minimum":9007199254740993}}}
    }`, "", false, nil)
	for _, path := range []string{"input.1.arguments.id", "input.2.result.id", "tools.0.parameters.properties.id.maximum", "response_format.schema.minimum"} {
		if value := request.Get(path).Raw; value != "9007199254740993" {
			t.Errorf("%s = %s", path, value)
		}
	}
}

func TestGoogleInteractionsRequestCustomAndDynamicTools(t *testing.T) {
	request := googleRequestFixture(t, `{
        "input":[
            {"role":"user","content":"read"},
            {"type":"additional_tools","tools":[{"type":"namespace","name":"fs","tools":[{"type":"custom","name":"view"}]}]},
            {"type":"custom_tool_call","namespace":"fs","name":"view","call_id":"a","input":"hello"},
            {"type":"custom_tool_call_output","call_id":"a","output":"ok"}
        ],
        "tool_choice":{"type":"custom","namespace":"fs","name":"view"}
    }`, "", false, nil)
	name := request.Get("tools.0.name").String()
	if name == "" || request.Get("generation_config.tool_choice.allowed_tools.tools.0").String() != name || request.Get("input.1.name").String() != name || request.Get("input.2.name").String() != name || request.Get("input.1.arguments.input").String() != "hello" || request.Get("input.2.result").String() != "ok" {
		t.Fatalf("unexpected tool aliases or history: %s", request.Raw)
	}
}

func TestGoogleInteractionsRequestInvalid(t *testing.T) {
	for _, body := range []string{
		`{`, `{}`, `{"input":[]}`, `{"input":[{"role":"developer","content":"system only"}]}`,
		`{"input":[{"role":"user","content":[{"type":"input_image","image_url":"https://private.invalid/image"}]}]}`,
		`{"input":[{"role":"user","content":[{"type":"input_file","file_id":"private"}]}]}`,
		`{"input":[{"role":"user","content":[{"type":"input_image","image_url":"data:text/html;base64,YQ=="}]}]}`,
		`{"input":[{"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,invalid!"}]}]}`,
		`{"input":[{"role":"user","content":[{"type":"input_audio","input_audio":{"format":"wav","data":"invalid!"}}]}]}`,
		`{"input":[{"type":"function_call_output","call_id":"orphan","output":"private"}]}`,
		`{"input":[{"type":"function_call","call_id":"a","name":"bad","arguments":"[1]"}]}`,
		`{"input":[{"type":"function_call","call_id":"a","name":"bad","arguments":"{}"}]}`,
		`{"input":[{"type":"function_call","call_id":"a","name":"bad"},{"type":"function_call_output","call_id":"a","output":"ok"},{"type":"function_call_output","call_id":"a","output":"bad"}]}`,
		`{"input":[{"role":"user","content":"hi"},{"role":"developer","content":"bad"}]}`,
		`{"input":[{"role":"user","content":"hi"},{"role":"assistant","content":"a"},{"role":"developer","content":"bad"}]}`,
		`{"input":"hi","tools":[{"type":"web_search"}]}`, `{"input":"hi","tool_choice":{"type":"function","name":"private"}}`,
		`{"input":"hi","text":{"format":{"type":"json_schema"}}}`, `{"input":"hi","max_output_tokens":-1}`, `{"input":"hi","stop":[1]}`,
	} {
		_, err := buildGoogleInteractionsRequest([]byte(body), "gemini-4-hydrogen", "", true, nil)
		var apiErr *Error
		if !errors.As(err, &apiErr) || apiErr.HTTPStatus != http.StatusBadRequest || apiErr.Retryable || strings.Contains(err.Error(), "private") {
			t.Fatalf("invalid input %q returned %v", body, err)
		}
	}
}
