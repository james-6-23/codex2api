package proxy

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/codex2api/auth"
	"github.com/codex2api/config"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func TestNativeImagesPublicRoutes(t *testing.T) {
	oldRuntime, oldResin := CurrentRuntimeSettings(), resinCfg.Load()
	t.Cleanup(func() {
		ApplyRuntimeSettings(oldRuntime)
		resinCfg.Store(oldResin)
	})
	settings := DefaultRuntimeSettings()
	settings.CodexImagesNativeEnabled = true
	settings.CodexForceWebsocket = true
	ApplyRuntimeSettings(settings)
	const imageJSON = `{"created":10,"data":[{"b64_json":"` + tinyPNGBase64 + `","generation_id":"gen-1"}],"future_field":true}`
	const errorJSON = `{"error":{"code":"quality_unavailable","message":"quality unavailable"},"detail":42}`
	const source = "data:image/png;base64," + tinyPNGBase64
	type observation struct {
		path string
		body []byte
	}
	observed := make(chan observation, 8)
	var attempts atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		if r.Header.Get("Authorization") != "Bearer test-remote" || r.Header.Get("Chatgpt-Account-Id") != "remote-account" {
			t.Error("outbound request did not use selected account credentials")
		}
		if r.Header.Get("X-Codex-Image-Turn-Id") == "" || r.Header.Get("Accept") != "application/json" {
			t.Error("missing native Images headers")
		}
		body := readUpstreamRequestBody(r)
		observed <- observation{r.URL.Path, body}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Request-Id", "outer-id")
		w.Header().Set("X-Codex-Imagegen-Request-Id", "inner-id")
		if gjson.GetBytes(body, "prompt").String() == "reject" {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = io.WriteString(w, errorJSON)
			return
		}
		_, _ = io.WriteString(w, imageJSON)
	}))
	t.Cleanup(upstream.Close)
	SetResinConfig(&ResinConfig{BaseURL: upstream.URL, PlatformName: "native-images-test"})
	store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 1})
	t.Cleanup(store.Stop)
	store.SetCodexModelMapping(`{"client-image-alias":"gpt-image-2"}`)
	account := &auth.Account{DBID: 901, AccessToken: "test-remote", PlanType: "plus", AccountID: "remote-account"}
	store.AddAccount(account)
	handler := NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil)
	router := gin.New()
	handler.RegisterRoutes(router)

	call := func(path, contentType string, input io.Reader, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, input)
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("Authorization", "Bearer downstream")
		req.Header.Set("Chatgpt-Account-Id", "downstream-account")
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		if recorder.Code != status {
			t.Fatalf("%s: status %d, want %d: %s", path, recorder.Code, status, recorder.Body.String())
		}
		if n := account.GetActiveRequests(); n != 0 {
			t.Fatalf("account still has %d active requests", n)
		}
		return recorder
	}
	received := func(endpoint string) []byte {
		t.Helper()
		select {
		case got := <-observed:
			if !strings.HasSuffix(got.path, "/backend-api/codex/images/"+endpoint) {
				t.Fatalf("unexpected upstream URL path %q", got.path)
			}
			return got.body
		default:
			t.Fatal("no request reached native endpoint")
			return nil
		}
	}
	checkResponse := func(rec *httptest.ResponseRecorder, body string) {
		t.Helper()
		if rec.Body.String() != body || rec.Header().Get("X-Codex-Imagegen-Request-Id") != "inner-id" || rec.Header().Get("X-Request-Id") != "outer-id" {
			t.Fatalf("response lost upstream body or IDs: %s, %v", rec.Body, rec.Header())
		}
	}
	genPath, editPath := "/v1/images/generations", "/v1/images/edits"
	gen := `{"model":"gpt-image-2","prompt":"  A blue square  ","n":1,"size":"1024x1024","quality":"low","style":"vivid","output_format":"png","response_format":"b64_json","stream":false}`
	checkResponse(call(genPath, "application/json", strings.NewReader(gen), 200), imageJSON)
	wire := gjson.ParseBytes(received("generations"))
	if wire.Get("prompt").String() != "  A blue square  " || wire.Get("model").String() != "gpt-image-2" || wire.Get("style").String() != "vivid" || wire.Get("n").Int() != 1 || wire.Get("size").String() != "1024x1024" || wire.Get("quality").String() != "low" || wire.Get("output_format").String() != "png" {
		t.Fatalf("native generation changed fields: %s", wire.Raw)
	}
	for _, field := range []string{"tools", "tool_choice", "input", "instructions", "stream", "response_format"} {
		if wire.Get(field).Exists() {
			t.Fatalf("unexpected outgoing field %s", field)
		}
	}
	edit := `{"model":"client-image-alias","images":[{"image_url":"` + source + `"}],"prompt":"edit","extra":true}`
	checkResponse(call(editPath, "application/json", strings.NewReader(edit), 200), imageJSON)
	wire = gjson.ParseBytes(received("edits"))
	if wire.Get("model").String() != "gpt-image-2" || wire.Get("images.0.image_url").String() != source || !wire.Get("extra").Bool() || wire.Get("size").Exists() {
		t.Fatalf("invalid native edit: %s", wire.Raw)
	}

	var upload bytes.Buffer
	writer := multipart.NewWriter(&upload)
	for k, v := range map[string]string{"prompt": "  edit in order  ", "quality": "high", "n": "2"} {
		if err := writer.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	png, _ := decodeImageBase64(tinyPNGBase64)
	for _, data := range [][]byte{png, []byte("GIF89a")} {
		part, err := writer.CreateFormFile("image[]", "upload")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = part.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	checkResponse(call(editPath, writer.FormDataContentType(), &upload, 200), imageJSON)
	wire = gjson.ParseBytes(received("edits"))
	if wire.Get("images.0.image_url").String() != source || wire.Get("images.1.image_url").String() != "data:image/gif;base64,R0lGODlh" || wire.Get("prompt").String() != "  edit in order  " || wire.Get("n").Type != gjson.Number || wire.Get("quality").String() != "high" {
		t.Fatalf("invalid multipart conversion: %s", wire.Raw)
	}
	checkResponse(call(genPath, "application/json", strings.NewReader(`{"prompt":"reject"}`), 422), errorJSON)
	if got := gjson.GetBytes(received("generations"), "model").String(); got != "gpt-image-2" {
		t.Fatalf("missing model did not use default: %q", got)
	}
	for _, tc := range []struct{ path, input, param string }{
		{genPath, `{"prompt":"x","stream":true}`, "stream"},
		{editPath, `{"prompt":"x","images":[{"image_url":"test"}],"mask":{"image_url":"mask"}}`, "mask"},
		{genPath, `{"prompt":"x","response_format":"url"}`, "response_format"},
		{genPath, `{"prompt":"x","model":"gpt-image-2-4k"}`, "-4k"},
		{genPath, `{"prompt":"x","prompt":"second"}`, "unique"},
	} {
		rec := call(tc.path, "application/json", strings.NewReader(tc.input), 400)
		if !strings.Contains(rec.Body.String(), tc.param) {
			t.Errorf("expected error for %s: %s", tc.param, rec.Body)
		}
	}
	upload.Reset()
	writer = multipart.NewWriter(&upload)
	if err := writer.WriteField("prompt", "edit with a mask"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"image", "mask"} {
		part, err := writer.CreateFormFile(name, "upload.png")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(png); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if rec := call(editPath, writer.FormDataContentType(), &upload, 400); !strings.Contains(rec.Body.String(), "mask") {
		t.Fatalf("expected explicit unsupported mask error: %s", rec.Body)
	}
	if got := attempts.Load(); got != 4 {
		t.Fatalf("made %d upstream requests, want 4", got)
	}
}
