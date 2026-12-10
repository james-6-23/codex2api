package admin

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
	"github.com/lionsoul2014/ip2region/binding/golang/xdb"
)

// buildTestGeoXDB 生成一份最小的 ip2region IPv4 XDB（结构 3.0、向量索引）：
// 每个 /16 网段对应一条覆盖整段的记录。测试不依赖真实的 11 MB 数据。
func buildTestGeoXDB(t *testing.T, regions map[[2]byte]string) []byte {
	t.Helper()
	const segSize = 14
	buf := make([]byte, xdb.HeaderInfoLength+xdb.VectorIndexBytes)
	binary.LittleEndian.PutUint16(buf[0:], xdb.Structure30)
	binary.LittleEndian.PutUint16(buf[2:], uint16(xdb.VectorIndexPolicy))
	binary.LittleEndian.PutUint32(buf[4:], 1765000000)
	binary.LittleEndian.PutUint16(buf[16:], xdb.IPv4VersionNo)
	binary.LittleEndian.PutUint16(buf[18:], 4)

	dataPtrs := make(map[[2]byte]uint32, len(regions))
	for prefix, region := range regions {
		dataPtrs[prefix] = uint32(len(buf))
		buf = append(buf, region...)
	}
	var firstSeg, lastSeg uint32
	for prefix, region := range regions {
		segPtr := uint32(len(buf))
		if firstSeg == 0 {
			firstSeg = segPtr
		}
		lastSeg = segPtr
		seg := make([]byte, segSize)
		binary.LittleEndian.PutUint32(seg[0:], uint32(prefix[0])<<24|uint32(prefix[1])<<16)
		binary.LittleEndian.PutUint32(seg[4:], uint32(prefix[0])<<24|uint32(prefix[1])<<16|0xffff)
		binary.LittleEndian.PutUint16(seg[8:], uint16(len(region)))
		binary.LittleEndian.PutUint32(seg[10:], dataPtrs[prefix])
		buf = append(buf, seg...)
		idx := xdb.HeaderInfoLength + int(prefix[0])*xdb.VectorIndexCols*xdb.VectorIndexSize + int(prefix[1])*xdb.VectorIndexSize
		binary.LittleEndian.PutUint32(buf[idx:], segPtr)
		binary.LittleEndian.PutUint32(buf[idx+4:], segPtr)
	}
	binary.LittleEndian.PutUint32(buf[8:], firstSeg)
	binary.LittleEndian.PutUint32(buf[12:], lastSeg)
	return buf
}

func testGeoXDB(t *testing.T) []byte {
	return buildTestGeoXDB(t, map[[2]byte]string{
		{114, 247}: "中国|北京|北京市|联通|CN",
		{8, 8}:     "United States|0|0|0|US",
		{100, 64}:  "Reserved|Reserved|Reserved|0|0",
	})
}

func TestUsageGeoResolver(t *testing.T) {
	resolver, err := newUsageGeoResolver(testGeoXDB(t))
	if err != nil {
		t.Fatal(err)
	}
	if resolver.createdAt != 1765000000 {
		t.Fatalf("createdAt = %d", resolver.createdAt)
	}
	tests := []struct {
		ip   string
		want string
	}{
		{"114.247.88.29", "中国·北京市"},
		{"8.8.8.8", "United States"},
		{"100.64.0.1", ""},
		{"1.2.3.4", ""},
		{"", ""},
		{"invalid", ""},
		{"127.0.0.1", ""},
		{"10.0.0.1", ""},
		{"172.16.0.1", ""},
		{"192.168.1.1", ""},
		{"169.254.1.1", ""},
		{"0.0.0.0", ""},
		{"224.0.0.1", ""},
		{"255.255.255.255", ""},
		{"::1", ""},
		{"2001:4860:4860::8888", ""},
		{"::ffff:114.247.88.29", ""},
	}
	for _, tt := range tests {
		t.Run(tt.ip, func(t *testing.T) {
			got, err := resolver.resolve(tt.ip)
			if err != nil || got != tt.want {
				t.Fatalf("resolve(%q) = %q, %v; want %q", tt.ip, got, err, tt.want)
			}
		})
	}
}

func TestUsageGeoResolverConcurrent(t *testing.T) {
	resolver, err := newUsageGeoResolver(testGeoXDB(t))
	if err != nil {
		t.Fatal(err)
	}
	for i := range 16 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			for range 50 {
				got, err := resolver.resolve("114.247.88.29")
				if err != nil || got != "中国·北京市" {
					t.Fatalf("concurrent lookup = %q, %v", got, err)
				}
			}
		})
	}
}

func TestUsageGeoResolverRejectsInvalidData(t *testing.T) {
	valid := testGeoXDB(t)
	for _, data := range [][]byte{nil, make([]byte, 256), valid[:256], []byte("<html>not found</html>")} {
		if _, err := newUsageGeoResolver(data); err == nil {
			t.Fatalf("accepted invalid database of %d bytes", len(data))
		}
	}
}

func TestFormatUsageIPLocation(t *testing.T) {
	tests := []struct {
		raw  string
		want string
	}{
		{"中国|北京|北京市|联通|CN", "中国·北京市"},
		{"中国|北京|0|联通|CN", "中国"},
		{"中国|北京||联通|CN", "中国"},
		{"0|北京|北京市|联通|CN", ""},
		{"|北京|北京市|联通|CN", ""},
		{"Reserved|Reserved|Reserved|0|0", ""},
		{"", ""},
		{"invalid", ""},
	}
	for _, tt := range tests {
		if got := formatUsageIPLocation(tt.raw); got != tt.want {
			t.Errorf("format(%q) = %q, want %q", tt.raw, got, tt.want)
		}
	}
}

func TestEnrichUsageLogLocationsWithoutDatabase(t *testing.T) {
	setUsageGeoCache("", nil)
	handler := &Handler{db: newTestAdminDB(t)}
	logs := []*database.UsageLog{{ClientIP: "114.247.88.29"}}
	handler.enrichUsageLogLocations(context.Background(), logs)
	if logs[0].ClientIPLocation != "" {
		t.Fatalf("location without installed data = %q", logs[0].ClientIPLocation)
	}
	(&Handler{}).enrichUsageLogLocations(context.Background(), logs)
}

func TestEnrichUsageLogLocationsWith(t *testing.T) {
	resolver, err := newUsageGeoResolver(testGeoXDB(t))
	if err != nil {
		t.Fatal(err)
	}
	logs := []*database.UsageLog{
		{ClientIP: "114.247.88.29"},
		{ClientIP: "114.247.88.29"},
		{ClientIP: "192.168.1.1"},
		{ClientIP: ""},
	}
	enrichUsageLogLocationsWith(resolver, logs)
	for i, row := range logs {
		want := ""
		if i < 2 {
			want = "中国·北京市"
		}
		if row.ClientIPLocation != want {
			t.Errorf("log %d location = %q, want %q", i, row.ClientIPLocation, want)
		}
	}
}

func serveIPGeo(t *testing.T, handler gin.HandlerFunc, method, body string) (int, map[string]any) {
	t.Helper()
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(method, "/api/admin/ip-geo", strings.NewReader(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	handler(ctx)
	var payload map[string]any
	_ = json.Unmarshal(recorder.Body.Bytes(), &payload)
	return recorder.Code, payload
}

func TestIPGeoDatabaseLifecycle(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setUsageGeoCache("", nil)
	t.Cleanup(func() { setUsageGeoCache("", nil) })

	data := testGeoXDB(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad" {
			_, _ = w.Write([]byte("<html>rate limited</html>"))
			return
		}
		_, _ = w.Write(data)
	}))
	defer upstream.Close()

	db := newTestAdminDB(t)
	handler := &Handler{db: db}

	code, status := serveIPGeo(t, handler.GetIPGeoDatabase, http.MethodGet, "")
	if code != http.StatusOK || status["installed"] != false || status["default_url"] == "" {
		t.Fatalf("initial status = %d %+v", code, status)
	}

	code, payload := serveIPGeo(t, handler.UpdateIPGeoDatabase, http.MethodPost, `{"url":"`+upstream.URL+`/bad"}`)
	if code != http.StatusBadGateway {
		t.Fatalf("invalid data install = %d %+v", code, payload)
	}

	code, payload = serveIPGeo(t, handler.UpdateIPGeoDatabase, http.MethodPost, `{"url":"`+upstream.URL+`/v4.xdb"}`)
	if code != http.StatusOK || payload["updated"] != true || payload["installed"] != true ||
		payload["size_bytes"] != float64(len(data)) || payload["created_at"] != float64(1765000000) {
		t.Fatalf("install = %d %+v", code, payload)
	}
	code, payload = serveIPGeo(t, handler.UpdateIPGeoDatabase, http.MethodPost, `{"url":"`+upstream.URL+`/v4.xdb"}`)
	if code != http.StatusOK || payload["updated"] != false {
		t.Fatalf("reinstall same data = %d %+v", code, payload)
	}

	// 其他副本安装了新数据：缓存按 revision 失效并重新加载。
	setUsageGeoCache("", nil)
	newer := buildTestGeoXDB(t, map[[2]byte]string{{114, 247}: "中国|上海|上海市|电信|CN"})
	if err := db.SaveIPGeoDatabase(context.Background(), database.IPGeoDatabase{
		Revision: "other-replica", InstalledAt: time.Now(), Data: newer,
	}); err != nil {
		t.Fatal(err)
	}
	logs := []*database.UsageLog{{ClientIP: "114.247.88.29"}}
	handler.enrichUsageLogLocations(context.Background(), logs)
	if logs[0].ClientIPLocation != "中国·上海市" {
		t.Fatalf("location after replica update = %q", logs[0].ClientIPLocation)
	}

	code, status = serveIPGeo(t, handler.DeleteIPGeoDatabase, http.MethodDelete, "")
	if code != http.StatusOK || status["installed"] != false {
		t.Fatalf("delete = %d %+v", code, status)
	}
	logs[0].ClientIPLocation = ""
	handler.enrichUsageLogLocations(context.Background(), logs)
	if logs[0].ClientIPLocation != "" {
		t.Fatalf("location after delete = %q", logs[0].ClientIPLocation)
	}
}

func TestGetUsageLogsIPLocation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setUsageGeoCache("", nil)
	t.Cleanup(func() { setUsageGeoCache("", nil) })
	db := newTestAdminDB(t)
	if err := db.SaveIPGeoDatabase(context.Background(), database.IPGeoDatabase{
		Revision: "test", InstalledAt: time.Now(), Data: testGeoXDB(t),
	}); err != nil {
		t.Fatal(err)
	}
	accountID := insertTestAccount(t, db)
	for _, ip := range []string{"114.247.88.29", "192.168.1.1"} {
		err := db.InsertUsageLog(context.Background(), &database.UsageLogInput{
			AccountID: accountID, ClientIP: ip, Endpoint: "/v1/responses",
			Model: "geo-test", StatusCode: http.StatusOK,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	db.FlushUsageLogs()
	handler := &Handler{db: db}
	start := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	end := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	timeRange := "?start=" + start + "&end=" + end
	for _, tt := range []struct {
		name  string
		query string
		geo   bool
	}{
		{"paged", timeRange + "&page=1&page_size=20", true},
		{"recent", "?limit=20", true},
		{"aggregate", timeRange, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodGet, "/api/admin/usage/logs"+tt.query, nil)
			handler.GetUsageLogs(ctx)
			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
			}
			var payload struct {
				Logs []map[string]any `json:"logs"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			if len(payload.Logs) != 2 {
				t.Fatalf("got %d logs, want 2", len(payload.Logs))
			}
			for _, row := range payload.Logs {
				location, exists := row["client_ip_location"]
				wantGeo := tt.geo && row["client_ip"] == "114.247.88.29"
				if exists != wantGeo || (wantGeo && location != "中国·北京市") {
					t.Errorf("unexpected location in log: %+v", row)
				}
			}
		})
	}
	logs, err := db.ListRecentUsageLogs(context.Background(), 20)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range logs {
		if row.ClientIPLocation != "" {
			t.Fatal("location must not be persisted")
		}
	}
}
