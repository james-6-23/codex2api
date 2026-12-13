package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/codex2api/cache"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
)

func TestGetChartDataIsolatesDimensionCaches(t *testing.T) {
	db := newTestAdminDB(t)
	start := time.Now().UTC().Truncate(time.Hour)
	for _, row := range []database.UsageLogInput{
		{AccountID: 1, Channel: "codex", Model: "gpt-5.5", Stream: true, InputTokens: 10000, CachedTokens: 9600},
		{AccountID: 2, Channel: "codex", Model: "gpt-5.5", InputTokens: 100},
	} {
		row.CreatedAt = start
		row.StatusCode = http.StatusOK
		if err := db.InsertUsageLog(t.Context(), &row); err != nil {
			t.Fatal(err)
		}
	}
	db.FlushUsageLogs()
	tc := cache.NewMemory(1)
	t.Cleanup(func() { tc.Close() })
	h := &Handler{db: db, cache: tc, chartCacheData: make(map[string]*chartCacheEntry)}
	base := url.Values{
		"start":   {start.Format(time.RFC3339)},
		"end":     {start.Add(5 * time.Minute).Format(time.RFC3339)},
		"channel": {"codex"},
	}
	get := func(query string) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/usage/chart-data?"+base.Encode()+"&"+query, nil)
		h.GetChartData(c)
		return rec
	}
	check := func(query string, input, cached int64) {
		t.Helper()
		rec := get(query)
		var chart database.ChartAggregation
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &chart) != nil || len(chart.Timeline) != 1 ||
			chart.Timeline[0].InputTokens != input || chart.Timeline[0].CachedTokens != cached {
			t.Fatalf("GET %q = %d %s, want input=%d cached=%d", query, rec.Code, rec.Body.String(), input, cached)
		}
	}
	check("", 10100, 9600)
	check("account_id=1", 10000, 9600)
	check("account_id=2", 100, 0)
	check("account_id=1&status=500", 10000, 9600)
	if len(h.chartCacheData) != 3 {
		t.Fatalf("expected three distinct dimension keys, got %d", len(h.chartCacheData))
	}
	// 两个开始时间落在同一个 5 分钟图表桶内，后一段不包含整点的请求。
	base.Set("start", start.Add(time.Minute).Format(time.RFC3339))
	rec := get("account_id=1")
	var empty database.ChartAggregation
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &empty) != nil || len(empty.Timeline) != 0 {
		t.Fatalf("wrong chart for narrowed range: %d %s", rec.Code, rec.Body.String())
	}
	base.Set("start", start.Format(time.RFC3339))
	// 清空进程内缓存，验证共享运行态缓存也按维度区分。
	h.chartCacheData = make(map[string]*chartCacheEntry)
	check("account_id=2", 100, 0)
	check("account_id=1", 10000, 9600)
	check("stream=false", 100, 0)
	if rec := get("account_id=invalid"); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid account filter returned %d, want 400", rec.Code)
	}
}
