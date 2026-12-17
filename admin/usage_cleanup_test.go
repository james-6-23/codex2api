package admin

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
)

func TestUsageCleanupRequiresMatchingPreview(t *testing.T) {
	db := newTestAdminDB(t)
	h := &Handler{db: db}
	for _, model := range []string{"small", "large"} {
		if err := db.InsertUsageLog(t.Context(), &database.UsageLogInput{AccountID: 1, Model: model, StatusCode: 200, Endpoint: "/v1/responses"}); err != nil {
			t.Fatal(err)
		}
	}
	db.FlushUsageLogs()
	run := func(q, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest("POST", "/api/admin/usage/logs/cleanup?"+q, strings.NewReader(body))
		if body == "" {
			h.PreviewUsageCleanup(c)
		} else {
			h.CleanupUsageLogs(c)
		}
		return rec
	}
	q := url.Values{"start": {time.Now().Add(-time.Hour).Format(time.RFC3339)}, "end": {time.Now().Add(time.Hour).Format(time.RFC3339)}}.Encode()
	for _, bad := range []string{"", q + "&unknown=1", q + "&channel=typo", q + "&fast=yes", q + "&model=small&model=large"} {
		if run(bad, "").Code != 400 {
			t.Errorf("accepted %s", bad)
		}
	}
	p := run(q+"&model=small", "")
	var preview database.UsageCleanupPreview
	if json.Unmarshal(p.Body.Bytes(), &preview) != nil || p.Code != 200 || preview.Count != 1 {
		t.Fatal(p.Body.String())
	}
	if got := run(q, p.Body.String()); got.Code != 409 {
		t.Fatal(got.Code, got.Body.String())
	}
	if got := run(q+"&model=small", p.Body.String()); got.Code != 200 {
		t.Fatal(got.Code, got.Body.String())
	}
	if got := run(q, ""); json.Unmarshal(got.Body.Bytes(), &preview) != nil || preview.Count != 1 {
		t.Fatal("remaining logs", got.Body.String())
	}
}
