package proxy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
