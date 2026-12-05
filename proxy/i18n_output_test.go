package proxy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/codex2api/internal/i18n"
	"github.com/gin-gonic/gin"
)

func errorToGinResponseMessage(t *testing.T, lang string, err error) string {
	t.Helper()
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	if lang != "" {
		c.Request.Header.Set(i18n.RequestHeader, lang)
	}
	ErrorToGinResponse(c, err)
	var body struct {
		Error struct {
			Message string `json:"message"`
			Code    string `json:"code"`
		} `json:"error"`
	}
	if decodeErr := json.Unmarshal(rec.Body.Bytes(), &body); decodeErr != nil {
		t.Fatalf("decode response %q: %v", rec.Body.String(), decodeErr)
	}
	if body.Error.Code != ErrorCodeBadRequest {
		t.Fatalf("code = %q, want %q", body.Error.Code, ErrorCodeBadRequest)
	}
	return body.Error.Message
}

func TestErrorToGinResponseLocalizesOnlyKnownMessages(t *testing.T) {
	const unknown = "这是一条不在翻译目录中的测试错误消息 #7f3a"
	if i18n.Has(i18n.LangEN, unknown) {
		t.Fatalf("test message unexpectedly present in catalog")
	}
	shared := ErrBadRequest(unknown)

	if got := errorToGinResponseMessage(t, "en", shared); got != unknown {
		t.Fatalf("en with unknown message = %q, want unchanged %q", got, unknown)
	}
	if got := errorToGinResponseMessage(t, "", shared); got != unknown {
		t.Fatalf("default zh message = %q, want %q", got, unknown)
	}
	if got := errorToGinResponseMessage(t, "zh-CN", shared); got != unknown {
		t.Fatalf("zh message = %q, want %q", got, unknown)
	}
	if shared.Message != unknown {
		t.Fatalf("shared error mutated: %q", shared.Message)
	}
}

func TestErrorToGinResponseIgnoresAcceptLanguage(t *testing.T) {
	const msg = "请求体过大"
	if !i18n.Has(i18n.LangEN, msg) {
		t.Skipf("%q not in catalog", msg)
	}
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Request.Header.Set("Accept-Language", "en-US,en;q=0.9")
	ErrorToGinResponse(c, ErrBadRequest(msg))
	if !strings.Contains(rec.Body.String(), msg) {
		t.Fatalf("Accept-Language must not localize gateway errors, got %s", rec.Body.String())
	}
}

func TestLocalizeGatewayErrorBody(t *testing.T) {
	const msg = "请求体过大"
	if !i18n.Has(i18n.LangEN, msg) {
		t.Skipf("%q not in catalog", msg)
	}
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Request.Header.Set(i18n.RequestHeader, "en")

	stored := []byte(`{"error":{"message":"请求体过大","type":"upstream_error","code":"upstream_502"}}`)
	original := string(stored)
	out := localizeGatewayErrorBody(c, stored)
	if string(stored) != original {
		t.Fatalf("stored body mutated: %s", stored)
	}
	var body struct {
		Error struct {
			Message string `json:"message"`
			Code    string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(out, &body); err != nil {
		t.Fatalf("decode %s: %v", out, err)
	}
	if body.Error.Message != i18n.Translate(i18n.LangEN, msg) || body.Error.Code != "upstream_502" {
		t.Fatalf("got %+v", body.Error)
	}

	upstream := []byte(`{"error":{"message":"Rate limit reached","type":"rate_limit"}}`)
	if got := localizeGatewayErrorBody(c, upstream); string(got) != string(upstream) {
		t.Fatalf("provider body must pass through, got %s", got)
	}
	c.Request.Header.Del(i18n.RequestHeader)
	if got := localizeGatewayErrorBody(c, stored); string(got) != original && i18n.Default() == i18n.Source {
		t.Fatalf("source-language request must pass through, got %s", got)
	}
}
