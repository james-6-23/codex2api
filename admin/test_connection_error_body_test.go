package admin

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/codex2api/auth"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func connectionTestErrorEvent(t *testing.T, body string) string {
	t.Helper()
	for _, event := range decodeCodexTestEvents(t, body) {
		if event.Type == "error" {
			return event.Error
		}
	}
	t.Fatalf("no error event in %s", body)
	return ""
}

// 申诉/验证链接在 Google 错误体的尾部,远超 500 字节;弹窗必须拿到完整 JSON。
func TestConnectionTestKeepsActionLinkInUpstreamError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	link := "https://example.com/appeal?token=" + strings.Repeat("a", 600) + "&continue=done"
	account := newAntigravityConnectionTestAccount()
	account.AccessToken = "ya29.account-access-token"
	account.Models = []string{"claude-opus-5-5-low"}
	raw, err := json.Marshal(map[string]any{"error": map[string]any{
		"code": 403, "message": "disabled " + account.AccessToken, "status": "PERMISSION_DENIED",
		"details": []any{map[string]any{"reason": "TOS_VIOLATION", "metadata": map[string]any{"appeal_url": link}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	store := auth.NewStore(nil, nil, nil)
	t.Cleanup(store.Stop)
	store.AddAccount(account)
	handler := &Handler{store: store}
	handler.antigravityCapabilityProbe = func(context.Context, *auth.Account, string, []byte, bool, string) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusForbidden, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
	}
	loggedError := ""
	router := gin.New()
	router.GET("/api/admin/accounts/:id/test", func(c *gin.Context) {
		handler.TestConnection(c)
		loggedError = connectionTestLastError(c)
	})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/admin/accounts/7/test?model=claude-opus-5-5-low", nil))

	shown := connectionTestErrorEvent(t, rec.Body.String())
	start := strings.Index(shown, "{")
	if start < 0 || !gjson.Valid(shown[start:]) {
		t.Fatalf("shown error is not complete JSON: %s", shown)
	}
	if got := gjson.Get(shown[start:], "error.details.0.metadata.appeal_url").String(); got != link {
		t.Fatalf("appeal link = %q, want it intact", got)
	}
	if strings.Contains(shown, account.AccessToken) {
		t.Fatal("shown error leaks the account token")
	}
	if loggedError == "" || len(loggedError) > connectionTestStoredErrorLimit+64 {
		t.Fatalf("usage log error length = %d, want the short form", len(loggedError))
	}
}

func TestClaudeConnectionTestShowsFullUpstreamError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	body := `{"type":"error","error":{"type":"permission_error","message":"` + strings.Repeat("x", 900) + ` END"}}`
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/admin/accounts/1/test", nil)
	account := &auth.Account{DBID: 1, UpstreamType: auth.UpstreamClaude, AccessToken: "oauth-token"}
	resp := &http.Response{StatusCode: http.StatusForbidden, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
	outcome := ""
	(&Handler{store: auth.NewStore(nil, nil, nil)}).handleClaudeConnectionTest(c, account, resp, "claude-haiku-4-5", time.Now(), "force", true, false, &outcome, 1, false, internalReasonConnectionTest, "")

	if shown := connectionTestErrorEvent(t, rec.Body.String()); !strings.HasSuffix(shown, body) {
		t.Fatalf("shown error is truncated: %s", shown)
	}
	if logged := connectionTestLastError(c); len(logged) > connectionTestStoredErrorLimit+64 {
		t.Fatalf("usage log error length = %d, want the short form", len(logged))
	}
}

func TestConnectionTestDisplayBodyBoundsHugeResponses(t *testing.T) {
	got := connectionTestDisplayBody([]byte(strings.Repeat("错", connectionTestDisplayErrorLimit)), nil)
	if len(got) > connectionTestDisplayErrorLimit+3 || strings.ContainsRune(got, '\uFFFD') || !strings.HasSuffix(got, "...") {
		t.Fatalf("display body length = %d", len(got))
	}
}
