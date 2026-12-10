package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
)

func TestUsageGeoResolver(t *testing.T) {
	resolver, err := newUsageGeoResolver(usageGeoData)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		ip   string
		want string
	}{
		{"114.247.88.29", "中国·北京市"},
		{"222.35.11.141", "中国·北京市"},
		{"8.8.8.8", "United States"},
		{"100.64.0.1", ""},
		{"100.127.255.254", ""},
		{"198.18.0.1", ""},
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
	for i := range 16 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			resolver := getUsageGeoResolver()
			if resolver == nil {
				t.Fatal("resolver unavailable")
			}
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
	for _, data := range [][]byte{nil, make([]byte, 256), usageGeoData[:256]} {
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

func TestEnrichUsageLogLocations(t *testing.T) {
	logs := []*database.UsageLog{
		{ClientIP: "114.247.88.29"},
		{ClientIP: "114.247.88.29"},
		{ClientIP: "192.168.1.1"},
		{ClientIP: ""},
	}
	enrichUsageLogLocations(nil)
	enrichUsageLogLocations(logs)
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

func TestGetUsageLogsIPLocation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := newTestAdminDB(t)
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
