package proxy

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/config"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	videoClientRequest = `{"model":"gpt-6.3-astra","store":false,"include":["reasoning.encrypted_content"],"parallel_tool_calls":false,"tools":[{"type":"video_read","execution":"client"}],"input":[{"role":"user","content":[{"type":"input_text","text":"Describe the clip."},{"type":"input_video_reference","execution":"client","video_id":"clip"}]}]}`
	videoMetaResult    = `{"type":"video_metadata_call_output","execution":"client","call_id":"call_m","output":{"duration_seconds":12,"width":640,"height":480,"source_fps":30,"has_audio":true}}`
	videoFrameResult   = `{"type":"video_read_call_output","execution":"client","call_id":"call_r","status":"completed","output":{"frames":[{"timestamp_seconds":1,"image_url":"data:image/jpeg;base64,YQ=="},{"timestamp_seconds":1.5,"image_url":"data:image/png;base64,Yg=="}]}}`
	videoMetaCall      = `{"type":"video_metadata_call","id":"vmc_call_m","call_id":"call_m","execution":"client","video_id":"clip"}`
	videoFrameCall     = `{"type":"video_read_call","id":"vrc_call_r","call_id":"call_r","execution":"client","video_id":"clip","status":"completed","modalities":["frames"],"start_seconds":1,"end_seconds":2,"frames":{"fps":2}}`
)

func appendVideoHistory(t *testing.T, body string, items ...string) string {
	t.Helper()
	for _, item := range items {
		var err error
		body, err = sjson.SetRaw(body, "input.-1", item)
		if err != nil {
			t.Fatal(err)
		}
	}
	return body
}

func videoTestSSE(body []byte) string {
	choice := gjson.GetBytes(body, "tool_choice.name").String()
	var out string
	var s strings.Builder
	switch choice {
	case videoMetadataFunction:
		out = `{"type":"function_call","name":"codex2api_video_metadata","id":"fc_m","call_id":"call_m","arguments":"{}","status":"completed"}`
	case videoReadFunction:
		out = `{"type":"function_call","name":"codex2api_video_read","id":"fc_r","call_id":"call_r","arguments":"{\"start_seconds\":1,\"end_seconds\":2,\"fps\":2}","status":"completed"}`
	default:
		out = `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"A moving ball."}]}`
	}
	if choice != "" {
		added, _ := sjson.Set(out, "arguments", "")
		added, _ = sjson.Set(added, "status", "in_progress")
		fmt.Fprintf(&s, "data: {\"type\":\"response.output_item.added\",\"output_index\":0,\"item\":%s}\n\n", added)
		s.WriteString("data: {\"type\":\"response.function_call_arguments.delta\",\"delta\":\"{}\"}\n\ndata: {\"type\":\"response.function_call_arguments.done\",\"arguments\":\"{}\"}\n\n")
	}
	fmt.Fprintf(&s, "data: {\"type\":\"response.output_item.done\",\"output_index\":0,\"item\":%s}\n\n", out)
	fmt.Fprintf(&s, `data: {"type":"response.completed","response":{"id":"resp_video_%s","status":"completed","tools":%s,"tool_choice":%q,"output":[%s],"usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5}}}`+"\n\n", gjson.Get(out, "call_id"), gjson.GetBytes(body, "tools").Raw, choice, out)
	// Some Codex transports return a sparse terminal after output_item.done.
	if choice == videoMetadataFunction {
		return strings.Replace(s.String(), `"output":[`+out+`]`, `"output":[]`, 1)
	}
	return s.String()
}

func TestCodexClientVideoRoundTrip(t *testing.T) {
	gin.SetMode(gin.TestMode)
	resetResponseCacheForTest()
	t.Cleanup(resetResponseCacheForTest)
	oldExec, oldResin, oldSettings := WebsocketExecuteFunc, GetResinConfig(), CurrentRuntimeSettings()
	t.Cleanup(func() { WebsocketExecuteFunc = oldExec; SetResinConfig(oldResin); ApplyRuntimeSettings(oldSettings) })
	settings := oldSettings
	settings.CodexForceWebsocket = false
	ApplyRuntimeSettings(settings)
	bodies := make(chan []byte, 10)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := readUpstreamRequestBody(r)
		bodies <- body
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, videoTestSSE(body))
	}))
	defer upstream.Close()
	SetResinConfig(&ResinConfig{BaseURL: upstream.URL, PlatformName: "test"})
	WebsocketExecuteFunc = func(ctx context.Context, account *auth.Account, body []byte, sessionID, proxyOverride, apiKey string, cfg *DeviceProfileConfig, headers http.Header, poolKey string) (*http.Response, error) {
		bodies <- body
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(videoTestSSE(body)))}, nil
	}
	store := newContinuationCodexStore()
	defer store.Stop()
	router := gin.New()
	NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil).RegisterRoutes(router)
	server := httptest.NewServer(router)
	defer server.Close()
	for _, transport := range []string{"json", "sse", "ws"} {
		t.Run(transport, func(t *testing.T) {
			body := videoClientRequest
			var conn *websocket.Conn
			if transport == "ws" {
				var err error
				conn, _, err = websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/v1/responses", nil)
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				body, _ = sjson.Set(body, "type", "response.create")
			} else if transport == "sse" {
				body, _ = sjson.Set(body, "stream", true)
			}
			for round, want := range []string{"video_metadata_call", "video_read_call", "message"} {
				var raw, resp string
				if conn != nil {
					if err := conn.WriteMessage(websocket.TextMessage, []byte(body)); err != nil {
						t.Fatal(err)
					}
					conn.SetReadDeadline(time.Now().Add(5 * time.Second))
					for {
						_, msg, err := conn.ReadMessage()
						if err != nil {
							t.Fatalf("%v: %s", err, raw)
						}
						raw += string(msg)
						typ := gjson.GetBytes(msg, "type").String()
						if typ == "response.completed" {
							resp = gjson.GetBytes(msg, "response").Raw
							break
						}
						if typ == "response.failed" || typ == "error" {
							t.Fatal(raw)
						}
					}
				} else {
					req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body))
					req.Header.Set("Content-Type", "application/json")
					rec := httptest.NewRecorder()
					router.ServeHTTP(rec, req)
					raw = rec.Body.String()
					if rec.Code != 200 {
						t.Fatalf("status=%d %s", rec.Code, raw)
					}
					if transport == "json" {
						resp = raw
					} else {
						for _, line := range strings.Split(raw, "\n") {
							event := strings.TrimPrefix(line, "data: ")
							if gjson.Get(event, "type").String() == "response.completed" {
								resp = gjson.Get(event, "response").Raw
							}
						}
					}
				}
				if strings.Contains(raw, "codex2api_video_") || strings.Contains(raw, "function_call") || gjson.Get(resp, "tools.0.type").String() != "video_read" || gjson.Get(resp, "usage.total_tokens").Int() != 5 {
					t.Fatalf("bad downstream response: %s", raw)
				}
				item := gjson.Get(resp, "output.0")
				if item.Get("type").String() != want {
					t.Fatalf("want %s: %s", want, raw)
				}
				var sent []byte
				select {
				case sent = <-bodies:
				default:
					t.Fatal("no upstream request")
				}
				if strings.Contains(string(sent), "input_video_reference") || strings.Contains(string(sent), `"type":"video_`) || gjson.GetBytes(sent, "tools.#").Int() != 2 || gjson.GetBytes(sent, "tools.0.type").String() != "function" {
					t.Fatalf("unexpected upstream body %s", sent)
				}
				if round < 2 && (item.Get("video_id").String() != "clip" || item.Get("execution").String() != "client" || item.Get("id").String() == "") {
					t.Fatal(item.Raw)
				}
				switch round {
				case 0:
					body = appendVideoHistory(t, body, item.Raw, videoMetaResult)
				case 1:
					if item.Get("frames.fps").Int() != 2 || item.Get("modalities.0").String() != "frames" || gjson.GetBytes(sent, "input.2.call_id").String() != "call_m" || !strings.Contains(gjson.GetBytes(sent, "input.2.output").String(), "source_fps") {
						t.Fatalf("bad metadata replay %s / %s", sent, raw)
					}
					body = appendVideoHistory(t, body, item.Raw, videoFrameResult)
				case 2:
					if gjson.GetBytes(sent, "input.4.call_id").String() != "call_r" || gjson.GetBytes(sent, "input.5.content.1.type").String() != "input_image" || !strings.Contains(gjson.GetBytes(sent, "input.5.content.2.text").String(), "1.5") || !strings.HasSuffix(gjson.GetBytes(sent, "input.5.content.3.image_url").String(), "Yg==") {
						t.Fatalf("bad frame replay: %s", sent)
					}
				}
			}
		})
	}
}

func TestCodexClientVideoNativeRelay(t *testing.T) {
	seen := make(chan []byte, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- readUpstreamRequestBody(r)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"resp_native_video","status":"completed","output":[`+videoFrameCall+`]}`)
	}))
	defer server.Close()
	store := newContinuationRelayStore(server.URL)
	defer store.Stop()
	account := store.FindByID(1)
	account.Mu().Lock()
	account.Models = []string{"gpt-6.3-astra"}
	account.Mu().Unlock()
	handler := NewHandler(store, nil, nil, nil)
	read, _ := sjson.Set(videoFrameCall, "compression", 0.05)
	result, _ := sjson.Set(videoFrameResult, "output.audio.audio_url", "data:audio/wav;base64,Yw==")
	read, _ = sjson.Set(read, "modalities.-1", "audio")
	body := appendVideoHistory(t, videoClientRequest, videoMetaCall, videoMetaResult, read, result)
	serverBody := strings.NewReplacer("client", "server", "video_id", "file_id", "clip", "file-abc").Replace(videoClientRequest)
	for _, req := range []string{body, serverBody} {
		rec := invokeResponsesHandler(t, handler.Responses, []byte(req))
		if rec.Code != 200 || gjson.Get(rec.Body.String(), "output.0.id").String() != "vrc_call_r" {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		select {
		case sent := <-seen:
			for _, path := range []string{"tools.0.type", "tools.0.execution", "input.0.content.1.file_id", "input.0.content.1.video_id", "input.0.content.1.execution", "input.1.type", "input.2.type", "input.3.id", "input.3.call_id", "input.3.compression", "input.3.modalities.1", "input.4.output.frames.1.image_url", "input.4.output.audio.audio_url"} {
				if gjson.GetBytes(sent, path).Raw != gjson.Get(req, path).Raw {
					t.Errorf("changed %s: %s", path, sent)
				}
			}
		default:
			t.Fatal("no native request")
		}
	}
}

func TestCodexClientVideoInvalidHistory(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("invalid video request reached upstream")
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer upstream.Close()
	defer SetResinConfig(GetResinConfig())
	SetResinConfig(&ResinConfig{BaseURL: upstream.URL, PlatformName: "test"})
	store := newContinuationCodexStore()
	defer store.Stop()
	h := NewHandler(store, nil, nil, nil)
	valid := appendVideoHistory(t, videoClientRequest, videoFrameCall, videoFrameResult)
	for name, req := range map[string]string{
		"server":            strings.ReplaceAll(videoClientRequest, "client", "server"),
		"missing reference": strings.Replace(videoClientRequest, "input_video_reference", "input_text", 1),
		"wrong video":       strings.Replace(valid, `"video_id":"clip"`, `"video_id":"other"`, 1),
		"mismatched id":     strings.Replace(valid, "call_r\",\"execution", "wrong\",\"execution", 1),
		"no result":         appendVideoHistory(t, videoClientRequest, videoMetaCall),
		"orphan":            appendVideoHistory(t, videoClientRequest, videoFrameResult),
		"metadata":          appendVideoHistory(t, videoClientRequest, videoMetaCall, strings.Replace(videoMetaResult, "duration_seconds", "missing", 1)),
		"audio":             strings.Replace(valid, `["frames"]`, `["frames","audio"]`, 1),
		"excess frames":     strings.Replace(valid, `"fps":2`, `"fps":13`, 1),
		"out of range":      strings.Replace(valid, `"timestamp_seconds":1.5`, `"timestamp_seconds":2`, 1),
		"not inline":        strings.Replace(valid, "data:image/jpeg;base64,", "https://example.invalid/", 1),
		"mixed tools":       strings.Replace(valid, `"tools":[`, `"tools":[{"type":"web_search"},`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			rec := invokeResponsesHandler(t, h.Responses, []byte(req))
			if rec.Code != 400 || !strings.Contains(rec.Body.String(), "Codex video_read") {
				t.Fatalf("%d %s", rec.Code, rec.Body.String())
			}
			if store.FindByID(1).ActiveRequests.Load() != 0 {
				t.Fatal("account not released")
			}
		})
	}
}

func TestCodexClientVideoOutputGuardrails(t *testing.T) {
	v := &codexClientVideo{id: "clip"}
	bad := []byte(`{"type":"response.completed","response":{"output":[{"type":"function_call","call_id":"call_1","name":"codex2api_video_read","arguments":"{\"start_seconds\":0,\"end_seconds\":100,\"fps\":2}"}]}}`)
	if got := v.project("", bad); gjson.GetBytes(got, "type").String() != "response.failed" || gjson.GetBytes(got, "response.output.#").Int() != 0 {
		t.Fatal(string(got))
	}
	const normal = `{"model":"gpt-6.3-astra","tools":[{"type":"function","name":"video_read","parameters":{"type":"object"}}],"input":"hello"}`
	prepared, _ := PrepareResponsesBody([]byte(normal))
	if b, bridge, err := prepareCodexClientVideo(&auth.Account{}, []byte(normal), prepared); bridge != nil || err != nil || string(b) != string(prepared) {
		t.Fatal("changed a user-defined function")
	}
}
