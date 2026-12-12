package proxy

import (
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/codex2api/auth"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// Exercise the actual relay transport and persisted costs. The upstream tier
// remains observable even when the account bills a different outbound tier.
func TestRelayBillingTierUsageIntegration(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previous := CurrentRuntimeSettings()
	t.Cleanup(func() { ApplyRuntimeSettings(previous) })
	settings := DefaultRuntimeSettings()
	settings.BillingTierPolicy = BillingTierPolicyActual
	ApplyRuntimeSettings(settings)

	for _, tc := range []struct {
		name, endpoint, request             string
		enabled                             bool
		requested, outbound, actual, billed string
	}{
		{"disabled", "/v1/responses", `"input":"hi","service_tier":"fast"`, false, "fast", "fast", "default", "default"},
		{"enabled", "/v1/responses", `"input":"hi","service_tier":"fast"`, true, "fast", "fast", "default", "priority"},
		{"flex", "/v1/responses", `"input":"hi","service_tier":"fast"`, true, "fast", "fast", "flex", "flex"},
		{"stream", "/v1/responses", `"input":"hi","service_tier":"ultrafast","stream":true`, true, "ultrafast", "ultrafast", "default", "ultrafast"},
		{"chat", "/v1/chat/completions", `"messages":[{"role":"user","content":"hi"}],"service_tier":"fast"`, true, "fast", "priority", "default", "priority"},
		{"messages", "/v1/messages", `"messages":[{"role":"user","content":"hi"}],"max_tokens":256,"speed":"fast"`, true, "priority", "priority", "default", "priority"},
		{"compact", "/v1/responses/compact", `"input":"hi","service_tier":"priority"`, true, "priority", "priority", "default", "priority"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body := readUpstreamRequestBody(r)
				if got := gjson.GetBytes(body, "service_tier").String(); got != tc.outbound {
					t.Errorf("sent service_tier = %q, want %q", got, tc.outbound)
				}
				response := fmt.Sprintf(`{"id":"resp_billing","status":"completed","model":"gpt-5.5","service_tier":%q,"output":[],"usage":{"input_tokens":1000,"output_tokens":100,"total_tokens":1100}}`, tc.actual)
				if gjson.GetBytes(body, "stream").Bool() {
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = io.WriteString(w, "data: "+`{"type":"response.output_text.delta","delta":"ok"}`+"\n\n")
					_, _ = fmt.Fprintf(w, "data: "+`{"type":"response.completed","response":%s}`+"\n\n", response)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, response)
			}))
			t.Cleanup(upstream.Close)
			db := newTestModelRegistryDB(t)
			id, err := db.InsertOpenAIResponsesAccount(t.Context(), "relay", map[string]any{
				"upstream_type": auth.UpstreamOpenAIResponses, "api_key": "synthetic-key", "base_url": upstream.URL,
				"models": []string{"gpt-5.5"}, "plan_type": "api", auth.IgnoreDefaultTierKey: tc.enabled,
			}, "")
			if err != nil {
				t.Fatal(err)
			}
			store := auth.NewStore(db, nil, &database.SystemSettings{MaxConcurrency: 2})
			t.Cleanup(store.Stop)
			if err := store.LoadAccountByID(t.Context(), id); err != nil {
				t.Fatal(err)
			}
			h := NewHandler(store, db, nil, nil)
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, tc.endpoint, strings.NewReader(`{"model":"gpt-5.5",`+tc.request+`}`))
			c.Request.Header.Set("Content-Type", "application/json")
			switch tc.endpoint {
			case "/v1/responses":
				h.Responses(c)
			case "/v1/chat/completions":
				h.ChatCompletions(c)
			case "/v1/messages":
				h.Messages(c)
			case "/v1/responses/compact":
				h.ResponsesCompact(c)
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			db.FlushUsageLogs()
			logs, err := db.ListRecentUsageLogs(t.Context(), 2)
			if err != nil || len(logs) != 1 {
				t.Fatalf("usage rows=%d, err=%v", len(logs), err)
			}
			row := logs[0]
			if row.AccountID != id || row.StatusCode != 200 || row.CodexSubscription {
				t.Fatalf("unexpected usage account=%d status=%d subscription=%t", row.AccountID, row.StatusCode, row.CodexSubscription)
			}
			if row.RequestedServiceTier != tc.requested || row.ActualServiceTier != tc.actual || row.ServiceTier != tc.actual || row.BillingServiceTier != tc.billed {
				t.Fatalf("requested=%q actual=%q displayed=%q billed=%q", row.RequestedServiceTier, row.ActualServiceTier, row.ServiceTier, row.BillingServiceTier)
			}
			want := database.CalculateCost(1000, 100, 0, "gpt-5.5", tc.billed)
			if want <= 0 || math.Abs(row.AccountBilled-want) > 1e-10 || math.Abs(row.UserBilled-want) > 1e-10 {
				t.Fatalf("costs: account=%v user=%v, want %v", row.AccountBilled, row.UserBilled, want)
			}
		})
	}
}
