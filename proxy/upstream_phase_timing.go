package proxy

import (
	"net/http"
	"net/http/httptrace"
	"time"

	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
)

// upstreamPhaseTiming 把一次上游 HTTP 请求在首字之前的耗时拆成几个时间点
// （issue #969）。单一的 first_token_ms 分不清时间花在代理链路还是上游：
// 大上下文请求体动辄几 MB，代理降速时光上传就要上百秒，也会算进首字。
//
// 四个字段都是相对 client.Do 起点的累计毫秒，0 表示没观测到：
//   - connectMs：拿到连接（新建时含拨号 + 代理 CONNECT + TLS；复用连接接近 0）。
//     uTLS 传输直接调用 http2.ClientConn，不触发 GotConn，此时恒为 0；
//   - sentMs：请求体全部写进连接。经本地代理时字节可能先落进代理缓冲，
//     这时真正的上传耗时会体现在下一段而不是这一段；
//   - headerMs：收到上游第一个响应字节（响应头），即上游已受理。
//   - firstTokenMs：网关记下首字的时刻（noteUpstreamFirstToken），与上面三个同一起点、
//     同一轮请求。不能拿下游的 first_token_ms 去减 headerMs：它从 handler 开始本次
//     attempt 时计时，中间隔着网关准备请求体的时间；续想的后续轮次也会替换当前记录，
//     而 first_token_ms 仍是第一轮的值。
//
// firstTokenMs − headerMs = 上游受理后到首个实质事件的耗时（排队 + 预填充）。
type upstreamPhaseTiming struct {
	started      time.Time
	connectMs    int
	sentMs       int
	headerMs     int
	firstTokenMs int
}

func (p upstreamPhaseTiming) apply(input *database.UsageLogInput) {
	input.UpstreamConnectMs = p.connectMs
	input.UpstreamSentMs = p.sentMs
	input.UpstreamHeaderMs = p.headerMs
	input.UpstreamFirstTokenMs = p.firstTokenMs
}

// phaseMs 把已观测到的时间点钳到至少 1ms，避免与"未观测"的 0 混淆。
func phaseMs(started time.Time) int {
	return max(int(time.Since(started).Milliseconds()), 1)
}

// withUpstreamPhaseTrace 给请求挂上 httptrace，把分段时间点写到当前 attempt 的
// trace 记录上。必须在 beginUpstreamTrace 之后调用。回调可能在 client.Do 返回后
// 才触发（HTTP/1 下 WroteRequest 可晚于响应头），因此只写仍是当前 attempt 的记录。
func withUpstreamPhaseTrace(req *http.Request) *http.Request {
	if req == nil {
		return req
	}
	a := upstreamTraceFromContext(req.Context())
	if a == nil {
		return req
	}
	a.mu.Lock()
	attempt := a.current
	a.mu.Unlock()
	if attempt == nil {
		return req
	}
	started := time.Now()
	a.mu.Lock()
	if a.current == attempt {
		attempt.phases.started = started
	}
	a.mu.Unlock()
	update := func(fn func(*upstreamPhaseTiming)) {
		a.mu.Lock()
		if a.current == attempt {
			fn(&attempt.phases)
		}
		a.mu.Unlock()
	}
	trace := &httptrace.ClientTrace{
		// 连接失效重试会再次触发 GotConn / WroteRequest，取最后一次（真正承载请求的连接）。
		GotConn: func(httptrace.GotConnInfo) {
			ms := phaseMs(started)
			update(func(p *upstreamPhaseTiming) { p.connectMs = ms })
		},
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err != nil {
				return
			}
			ms := phaseMs(started)
			update(func(p *upstreamPhaseTiming) { p.sentMs = ms })
		},
		GotFirstResponseByte: func() {
			ms := phaseMs(started)
			update(func(p *upstreamPhaseTiming) {
				if p.headerMs == 0 {
					p.headerMs = ms
				}
			})
		},
	}
	return req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
}

// noteUpstreamFirstToken 在每个首字事件上调用，把首字时刻按 client.Do 起点记到
// 当前这轮请求上，每轮只记第一次。它不跟下游的 ttftRecorded 走：续想的后续轮次
// 也要有自己的首字点，最终行的分段（取自最后一轮）才能自洽。没有 HTTP 分段起点
// （WS、未走 doTracedUpstreamRequest）时不记，前端也就不显示"上游受理到首字"。
func noteUpstreamFirstToken(c *gin.Context) {
	if c == nil || c.Request == nil {
		return
	}
	a := upstreamTraceFromContext(c.Request.Context())
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if current := a.current; current != nil && !current.phases.started.IsZero() && current.phases.firstTokenMs == 0 {
		current.phases.firstTokenMs = phaseMs(current.phases.started)
	}
}
