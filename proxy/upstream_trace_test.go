package proxy

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
)

func TestUpstreamTraceAttemptIsolation(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	attachUpstreamTrace(c, nil)
	account := &auth.Account{DBID: 1, UpstreamRequestIDHeader: "Vendor-Trace"}
	first := beginUpstreamTrace(c.Request.Context(), account, "http://user:password@proxy.invalid:1080", false)
	second := beginUpstreamTrace(c.Request.Context(), account, "", false)
	second(&http.Response{Header: http.Header{"Vendor-Trace": {"second"}, "X-Request-Id": {"not-selected"}, "X-Codex-Imagegen-Request-Id": {"nested-second"}}})
	first(&http.Response{Header: http.Header{"Vendor-Trace": {"late-first"}, "X-Codex-Imagegen-Request-Id": {"nested-first"}}})
	input := &database.UsageLogInput{AccountID: 1}
	populateUpstreamTrace(c, input)
	if input.RequestID == "" || input.UpstreamRequestID != "second" || input.ImagegenRequestID != "nested-second" || input.UpstreamProxyName != "direct/no_proxy" {
		t.Fatalf("trace = %+v", input)
	}
	before := input.RequestID
	resetUpstreamRequestTrace(c)
	ws := beginUpstreamTrace(c.Request.Context(), account, "", true)
	ws(&http.Response{Header: http.Header{"Vendor-Trace": {"handshake-not-turn"}}})
	input = &database.UsageLogInput{AccountID: 1}
	populateUpstreamTrace(c, input)
	if input.RequestID == before || input.UpstreamRequestID != "" || input.UpstreamProxyName != "unknown" {
		t.Fatalf("WS trace = %+v", input)
	}
}

func TestUpstreamTraceHTTPFailureAndReset(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Request-Id", strings.Repeat("界", 150))
		w.WriteHeader(429)
	}))
	defer server.Close()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	attachUpstreamTrace(c, nil)
	req, _ := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, server.URL, nil)
	resp, err := doTracedUpstreamRequest(server.Client(), req, &auth.Account{DBID: 2}, "http://secret:pass@proxy.invalid")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	input := &database.UsageLogInput{AccountID: 2}
	populateUpstreamTrace(c, input)
	if input.UpstreamRequestID == "" || len([]rune(input.UpstreamRequestID)) > 128 || input.UpstreamProxyName != "unmanaged" {
		t.Fatalf("failure trace = %+v", input)
	}
	resetUpstreamAttemptTrace(c.Request.Context())
	input = &database.UsageLogInput{AccountID: 2}
	populateUpstreamTrace(c, input)
	if input.UpstreamRequestID != "" || input.UpstreamProxyName != "" {
		t.Fatal("local failure inherited prior attempt")
	}
	beginUpstreamTrace(context.Background(), &auth.Account{}, "", false)(resp)
}

func TestUpstreamTraceAccountBoundRouteSnapshot(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	attachUpstreamTrace(c, nil)
	c.Request = c.Request.WithContext(WithAccountBoundEgress(c.Request.Context(), ""))
	beginUpstreamTrace(c.Request.Context(), &auth.Account{DBID: 3}, "http://changed.invalid:1080", true)
	input := &database.UsageLogInput{AccountID: 3}
	populateUpstreamTrace(c, input)
	if input.UpstreamProxyName != "direct/no_proxy" {
		t.Fatalf("direct snapshot mislabeled: %s", input.UpstreamProxyName)
	}
}

// issue #969：HTTP 分段计时按"连接 ≤ 写完请求体 ≤ 响应头"顺序落到当前 attempt，
// 上游迟迟不回响应头的时间要体现在 header 段。
func TestUpstreamPhaseTimingRecordsHTTPPhases(t *testing.T) {
	const headerDelay = 80 * time.Millisecond
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		time.Sleep(headerDelay)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	attachUpstreamTrace(c, nil)
	req, _ := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, server.URL, strings.NewReader(strings.Repeat("x", 256*1024)))
	resp, err := doTracedUpstreamRequest(server.Client(), req, &auth.Account{DBID: 7}, "")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	time.Sleep(30 * time.Millisecond)
	noteUpstreamFirstToken(c)
	firstMark := upstreamTraceFromContext(c.Request.Context()).current.phases.firstTokenMs
	time.Sleep(10 * time.Millisecond)
	noteUpstreamFirstToken(c) // 只记第一次

	input := &database.UsageLogInput{AccountID: 7}
	populateUpstreamTrace(c, input)
	if input.UpstreamConnectMs <= 0 || input.UpstreamSentMs < input.UpstreamConnectMs || input.UpstreamHeaderMs < input.UpstreamSentMs {
		t.Fatalf("phases out of order: connect=%d sent=%d header=%d", input.UpstreamConnectMs, input.UpstreamSentMs, input.UpstreamHeaderMs)
	}
	if input.UpstreamHeaderMs-input.UpstreamSentMs < int(headerDelay.Milliseconds())-5 {
		t.Fatalf("header wait not attributed: sent=%d header=%d", input.UpstreamSentMs, input.UpstreamHeaderMs)
	}
	if input.UpstreamFirstTokenMs != firstMark || input.UpstreamFirstTokenMs-input.UpstreamHeaderMs < 25 {
		t.Fatalf("first token mark = %d (first note %d), header = %d", input.UpstreamFirstTokenMs, firstMark, input.UpstreamHeaderMs)
	}
	snapshot := &database.UsageLogInput{AccountID: 7}
	snapshotUpstreamTrace(c.Request.Context()).apply(snapshot)
	if snapshot.UpstreamHeaderMs != input.UpstreamHeaderMs || snapshot.UpstreamSentMs != input.UpstreamSentMs || snapshot.UpstreamFirstTokenMs != input.UpstreamFirstTokenMs {
		t.Fatalf("snapshot phases = %+v, want %+v", snapshot, input)
	}

	// 下一个 attempt（如续想的后续轮）开始后，上一轮的计时不能串到新记录上；
	// 新记录没有 HTTP 起点时，首字也不记，免得和别的起点相减。
	beginUpstreamTrace(c.Request.Context(), &auth.Account{DBID: 7}, "", false)
	noteUpstreamFirstToken(c)
	fresh := &database.UsageLogInput{AccountID: 7}
	populateUpstreamTrace(c, fresh)
	if fresh.UpstreamConnectMs != 0 || fresh.UpstreamSentMs != 0 || fresh.UpstreamHeaderMs != 0 || fresh.UpstreamFirstTokenMs != 0 {
		t.Fatalf("new attempt inherited phases: %+v", fresh)
	}

	// 续想的后续轮次走新的 HTTP 请求，要有自己的首字点，与本轮响应头同一起点。
	req2, _ := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, server.URL, strings.NewReader("next round"))
	resp2, err := doTracedUpstreamRequest(server.Client(), req2, &auth.Account{DBID: 7}, "")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp2.Body.Close()
	time.Sleep(20 * time.Millisecond)
	noteUpstreamFirstToken(c)
	next := &database.UsageLogInput{AccountID: 7}
	populateUpstreamTrace(c, next)
	if next.UpstreamHeaderMs <= 0 || next.UpstreamFirstTokenMs-next.UpstreamHeaderMs < 15 {
		t.Fatalf("continuation round phases: header=%d first=%d", next.UpstreamHeaderMs, next.UpstreamFirstTokenMs)
	}
}
