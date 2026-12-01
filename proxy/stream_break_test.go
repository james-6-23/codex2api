package proxy

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/codex2api/config"
	"github.com/codex2api/security/promptfilter"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// issue #473：首包后断流必须给下游一个可编程识别的失败终态，
// 而不是静默 EOF 的"假 200"。

func TestWriteResponsesStreamBreakEvent(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)

	writer := newStreamFlushWriter(c.Writer, nil)
	if err := writeResponsesStreamBreakEvent(writer); err != nil {
		t.Fatalf("writeResponsesStreamBreakEvent: %v", err)
	}

	body := recorder.Body.String()
	if !strings.HasPrefix(body, "data: ") || !strings.HasSuffix(body, "\n\n") {
		t.Fatalf("unexpected SSE frame: %q", body)
	}
	data := strings.TrimSuffix(strings.TrimPrefix(body, "data: "), "\n\n")
	if !gjson.Valid(data) {
		t.Fatalf("stream break event is not valid JSON: %q", data)
	}
	if got := gjson.Get(data, "type").String(); got != "response.failed" {
		t.Fatalf("type = %q, want response.failed", got)
	}
	if got := gjson.Get(data, "response.status").String(); got != "failed" {
		t.Fatalf("response.status = %q, want failed", got)
	}
	if got := gjson.Get(data, "response.created_at").Int(); got <= 0 {
		t.Fatalf("response.created_at = %d, want a positive Unix timestamp", got)
	}
	if got := gjson.Get(data, "response.error.code").String(); got != ErrorCodeUpstreamStreamBreak {
		t.Fatalf("response.error.code = %q, want %q", got, ErrorCodeUpstreamStreamBreak)
	}
}

type relayStreamBreakTransport func(*http.Request) (*http.Response, error)

func (f relayStreamBreakTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestOpenAIResponsesRelaySSEUnexpectedEOF(t *testing.T) {
	previous := CurrentRuntimeSettings()
	t.Cleanup(func() { ApplyRuntimeSettings(previous) })
	settings := previous
	settings.ContinuousRetryPolicy.Enabled = false
	settings.StreamFlushIntervalMS = maxStreamFlushIntervalMS

	const created = `data: {"type":"response.created","response":{"id":"resp_relay","object":"response"}}` + "\n\n"
	const started = `data: {"type":"response.in_progress","response":{"model":"gpt-upstream-version"}}` + "\n\n"
	const delta = `data: {"type":"response.output_text.delta","delta":"visible"}` + "\n\n"
	const queued = `data: {"type":"response.queued"}` + "\n\n"
	const discarded = `data: {"type":"response.created","response":{"id":"resp_discarded","model":"discarded-model"}}` + "\n\n"
	const id, model = "resp_relay", "gpt-upstream-version"
	for _, tc := range []struct {
		name, frames, id, model string
		firstAttempt            string
		badJSON                 int
		filter, coalesce        bool
	}{
		{name: "delivered", frames: created + started + delta, id: id, model: model},
		{name: "id_only", frames: `data: {"type":"response.created","response":{"id":"resp_relay","model":12}}` + "\n\n" + delta, id: id},
		{name: "model_only", frames: `data: {"type":"response.created","response":{"id":"  ","model":"gpt-upstream-version"}}` + "\n\n" + delta, model: model},
		{name: "non_lifecycle", frames: `event: error` + "\n" +
			`data: {"type":"error","error":{"code":"invalid_request_error"},"response":{"id":"err_fake","model":"err_model"}}` + "\n\n" +
			`data: {"type":"response.output_item.added","item":{"id":"item_id"},"response":{"id":"item_fake","model":"item_model"}}` + "\n\n" + delta},
		{name: "invalid_json", frames: strings.TrimSuffix(created, "}\n\n") + "\n\n" + delta, badJSON: 1},
		{name: "multiline_unframed", frames: `data: {"type":"response.created",` + "\n" +
			`data: "response":{"id":"resp_relay","model":"gpt-upstream-version"}}` + "\n\n" + delta, badJSON: 1},
		{name: "missing_wire_type", frames: `event: response.created` + "\n" +
			`data: {"response":{"id":"resp_relay","model":"gpt-upstream-version"}}` + "\n\n" + delta},
		{name: "wrong_response_object", frames: strings.Replace(created, `"object":"response"`, `"object":"message"`, 1) + delta},
		{name: "deferred", frames: queued + discarded},
		{name: "filtered_tail", frames: created + delta +
			`data: {"type":"response.metadata","padding":"` + strings.Repeat("x", 1024) + `"}` + "\n\n" + started, id: id, filter: true},
		{name: "coalesced", frames: created + delta + started, id: id, model: model, coalesce: true},
		{name: "prior_attempt", firstAttempt: discarded, frames: started + delta, model: model},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings.StreamFlushPolicy = StreamFlushPolicyImmediate
			if tc.coalesce {
				settings.StreamFlushPolicy = StreamFlushPolicyCoalesce
			}
			ApplyRuntimeSettings(settings)
			const upstreamURL = "https://relay.invalid"
			store := newOpenAIResponsesRelayStore(upstreamURL)
			store.SetMaxRetries(1)
			store.SetRetryIntervalMS(0)
			t.Cleanup(store.Stop)
			if tc.filter {
				cfg := promptfilter.DefaultConfig()
				cfg.Enabled = true
				cfg.Review.Enabled = false
				cfg.Advanced.Output = promptfilter.OutputConfig{Enabled: true, BufferBytes: 512, OverlapBytes: 64, StrictOnly: true}
				store.SetPromptFilterConfig(cfg)
			}

			calls, wantCalls := 0, 1
			if tc.firstAttempt != "" {
				wantCalls++
			}
			transport := relayStreamBreakTransport(func(r *http.Request) (*http.Response, error) {
				_ = r.Body.Close()
				calls++
				if r.Method != http.MethodPost || r.URL.String() != upstreamURL+"/v1/responses" || r.Header.Get("Authorization") != "Bearer sk-direct" {
					t.Errorf("unexpected relay request: %s %s", r.Method, r.URL)
				}
				frames := tc.frames
				if calls == 1 && tc.firstAttempt != "" {
					frames = tc.firstAttempt
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": {"text/event-stream"}},
					Body:       io.NopCloser(io.MultiReader(strings.NewReader(frames), iotest.ErrReader(io.ErrUnexpectedEOF))),
				}, nil
			})
			// Use the account-bound pool entry so the ordinary retry's transport recycle
			// does not replace this in-memory transport with a real one.
			key := "account-bound|" + clientPoolKey(store.Accounts()[0], "", codexTransportModeFromEnv())
			old, existed := clientPool.Swap(key, &poolEntry{client: &http.Client{Transport: transport}})
			t.Cleanup(func() {
				if existed {
					clientPool.Store(key, old)
				} else {
					clientPool.Delete(key)
				}
			})
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(WithAccountBoundEgress(t.Context(), ""), http.MethodPost, "/v1/responses",
				strings.NewReader(`{"model":"gpt-4.1-direct","stream":true,"input":"hello"}`))
			c.Request.Header.Set("Content-Type", "application/json")
			NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil).Responses(c)

			wire := recorder.Body.String()
			if calls != wantCalls || recorder.Code != http.StatusOK || !strings.HasPrefix(recorder.Header().Get("Content-Type"), "text/event-stream") {
				t.Fatalf("calls=%d (want %d), status=%d, content type=%q; stream=%q", calls, wantCalls, recorder.Code, recorder.Header().Get("Content-Type"), wire)
			}
			if strings.Contains(wire, "resp_discarded") || strings.Contains(wire, "discarded-model") || strings.Contains(wire, "data: [DONE]") {
				t.Fatalf("discarded identity or success marker leaked: %q", wire)
			}
			var failed gjson.Result
			var failures, badJSON int
			var lastType string
			var visible, queuedSeen, startedSeen bool
			if err := ReadSSEStream(strings.NewReader(wire), func(data []byte) bool {
				if !gjson.ValidBytes(data) {
					badJSON++
					return true
				}
				frame := gjson.ParseBytes(data)
				lastType = frame.Get("type").String()
				switch lastType {
				case "response.output_text.delta":
					visible = frame.Get("delta").String() == "visible"
				case "response.queued":
					queuedSeen = true
				case "response.in_progress":
					startedSeen = true
				case "response.completed", "response.incomplete":
					t.Errorf("unexpected success terminal: %s", data)
				case "response.failed":
					failures++
					failed = frame.Get("response")
				}
				return true
			}); err != nil {
				t.Fatal(err)
			}
			if failures != 1 || lastType != "response.failed" || badJSON != tc.badJSON || visible != strings.Contains(tc.frames, delta) || queuedSeen != strings.Contains(tc.frames, queued) {
				t.Fatalf("unexpected frames (failures=%d, last=%q, malformed=%d, visible=%t, queued=%t): %q", failures, lastType, badJSON, visible, queuedSeen, wire)
			}
			// The synthetic terminal releases the scanner tail. A model written
			// alongside it was not delivered when the failure was synthesized.
			if tc.filter && !startedSeen {
				t.Fatalf("fixture did not release its retained model frame: %q", wire)
			}
			for _, field := range []struct{ key, want string }{
				{"status", "failed"}, {"error.code", ErrorCodeUpstreamStreamBreak}, {"id", tc.id}, {"model", tc.model},
			} {
				if got := failed.Get(field.key); got.Exists() != (field.want != "") || got.String() != field.want {
					t.Errorf("response.failed response.%s = %q (present=%t), want %q (present=%t)", field.key, got.String(), got.Exists(), field.want, field.want != "")
				}
			}
		})
	}
}

func TestWriteGrokNativeResponsesStreamBreakCarriesCreatedAt(t *testing.T) {
	var out bytes.Buffer
	before := time.Now().Unix()
	if err := writeGrokNativeStreamBreakTo(&out, GrokProtocolResponses, 0); err != nil {
		t.Fatalf("writeGrokNativeStreamBreakTo: %v", err)
	}
	after := time.Now().Unix()
	payload := strings.TrimSpace(strings.TrimPrefix(out.String(), "data: "))
	if got := gjson.Get(payload, "type").String(); got != "response.failed" {
		t.Fatalf("type = %q, want response.failed; payload=%s", got, payload)
	}
	if got := gjson.Get(payload, "response.created_at").Int(); got < before || got > after {
		t.Fatalf("response.created_at = %d, want helper fallback in [%d, %d]", got, before, after)
	}
}

func TestForwardGrokNativeResponsesStreamBreakReusesCreatedAt(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	const createdAt int64 = 1712345678
	upstream := strings.Join([]string{
		`event: response.created`,
		`data: {"type":"response.created","response":{"id":"resp_fixed","object":"response","created_at":1712345678,"status":"in_progress","model":"grok"}}`,
		``,
		`event: response.output_text.delta`,
		`data: {"type":"response.output_text.delta","delta":"visible"}`,
		``,
		``,
	}, "\n")
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(upstream)),
	}

	_, outcome, wrote, _ := forwardGrokNativeResponse(ctx, resp, GrokProtocolResponses, true, time.Now(), nil)

	if !wrote || outcome.logStatusCode != logStatusUpstreamStreamBreak {
		t.Fatalf("outcome/wrote = %#v %v, want visible stream break", outcome, wrote)
	}
	if !strings.Contains(recorder.Body.String(), `"delta":"visible"`) {
		t.Fatalf("visible frame was not forwarded: %s", recorder.Body.String())
	}
	var createdEventAt, failedEventAt int64
	if err := ReadSSEStream(strings.NewReader(recorder.Body.String()), func(data []byte) bool {
		switch gjson.GetBytes(data, "type").String() {
		case "response.created":
			createdEventAt = gjson.GetBytes(data, "response.created_at").Int()
		case "response.failed":
			failedEventAt = gjson.GetBytes(data, "response.created_at").Int()
		}
		return true
	}); err != nil {
		t.Fatalf("ReadSSEStream: %v", err)
	}
	if createdEventAt != createdAt || failedEventAt != createdAt {
		t.Fatalf("created_at = created:%d failed:%d, want both %d; stream=%s", createdEventAt, failedEventAt, createdAt, recorder.Body.String())
	}
}

func TestWriteChatCompletionsStreamBreakEvent(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)

	writer := newStreamFlushWriter(c.Writer, nil)
	if err := writeChatCompletionsStreamBreakEvent(writer); err != nil {
		t.Fatalf("writeChatCompletionsStreamBreakEvent: %v", err)
	}

	body := recorder.Body.String()
	if strings.Contains(body, "[DONE]") {
		t.Fatalf("stream break must not append [DONE]: %q", body)
	}
	data := strings.TrimSuffix(strings.TrimPrefix(body, "data: "), "\n\n")
	if !gjson.Valid(data) {
		t.Fatalf("stream break chunk is not valid JSON: %q", data)
	}
	if got := gjson.Get(data, "error.code").String(); got != ErrorCodeUpstreamStreamBreak {
		t.Fatalf("error.code = %q, want %q", got, ErrorCodeUpstreamStreamBreak)
	}
	if got := gjson.Get(data, "error.type").String(); got != ErrorTypeUpstreamError {
		t.Fatalf("error.type = %q, want %q", got, ErrorTypeUpstreamError)
	}
}

func TestShouldWriteStreamBreakEvent(t *testing.T) {
	errBoom := errors.New("boom")
	cases := []struct {
		name         string
		gotTerminal  bool
		wroteAnyBody bool
		ctxErr       error
		writeErr     error
		want         bool
	}{
		{"首包后断流", false, true, nil, nil, true},
		{"正常终态不触发", true, true, nil, nil, false},
		{"零写入交给透明重试/502 出口", false, false, nil, nil, false},
		{"客户端已断开不写", false, true, errBoom, nil, false},
		{"下游写失败不写", false, true, nil, errBoom, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldWriteStreamBreakEvent(tc.gotTerminal, tc.wroteAnyBody, tc.ctxErr, tc.writeErr); got != tc.want {
				t.Fatalf("shouldWriteStreamBreakEvent(%v,%v,%v,%v) = %v, want %v",
					tc.gotTerminal, tc.wroteAnyBody, tc.ctxErr, tc.writeErr, got, tc.want)
			}
		})
	}
}
