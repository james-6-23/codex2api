package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/codex2api/internal/i18n"
	"github.com/gin-gonic/gin"
)

func TestAdminResponsesKeepSourceLanguageForZh(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const msg = "账号不在运行时池中"
	payload := gin.H{"items": []gin.H{{"ok": false, "error": msg}}, "message": msg}

	for name, header := range map[string]string{"no header": "", "x-codex-lang zh": "zh"} {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/admin/test", nil)
			if header != "" {
				c.Request.Header.Set(i18n.RequestHeader, header)
			}
			writeError(c, http.StatusNotFound, msg)
			var got errorResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Error != msg || rec.Code != http.StatusNotFound {
				t.Fatalf("writeError = %d %q (%v), want %q", rec.Code, rec.Body.String(), err, msg)
			}

			rec = httptest.NewRecorder()
			c, _ = gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/admin/test", nil)
			if header != "" {
				c.Request.Header.Set(i18n.RequestHeader, header)
			}
			writeLocalizedJSON(c, http.StatusOK, payload)
			want, _ := json.Marshal(payload)
			if rec.Body.String() != string(want) {
				t.Fatalf("writeLocalizedJSON = %s, want %s", rec.Body.String(), want)
			}
			if got := localizeJSON(c.Request, want); string(got) != string(want) {
				t.Fatalf("localizeJSON = %s, want unchanged", got)
			}
		})
	}
}

// TestAdminResponsesTranslateForRequestedLanguage exercises the shipped
// catalog end to end: the admin UI's X-Codex-Lang header selects English,
// including for nested per-item errors and formatted messages.
func TestAdminResponsesTranslateForRequestedLanguage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const msg = "账号不在运行时池中"
	want := i18n.Translate(i18n.LangEN, msg)
	if want == msg {
		t.Fatalf("catalog has no English entry for %q", msg)
	}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/admin/test", nil)
	c.Request.Header.Set(i18n.RequestHeader, "en")
	writeError(c, http.StatusNotFound, msg)
	var got errorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Error != want {
		t.Fatalf("writeError(en) = %q (%v), want %q", rec.Body.String(), err, want)
	}

	rec = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/admin/test", nil)
	c.Request.Header.Set("Accept-Language", "en-US,en;q=0.9")
	writeLocalizedJSON(c, http.StatusOK, gin.H{"items": []gin.H{{"ok": false, "error": msg}}, "count": 1})
	var body struct {
		Items []struct {
			Error string `json:"error"`
		} `json:"items"`
		Count int `json:"count"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body.Items) != 1 || body.Items[0].Error != want || body.Count != 1 {
		t.Fatalf("writeLocalizedJSON(en) = %q (%v)", rec.Body.String(), err)
	}
}
