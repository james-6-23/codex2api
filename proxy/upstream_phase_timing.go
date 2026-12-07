package proxy

import (
	"net/http"
	"net/http/httptrace"
	"time"

	"github.com/codex2api/database"
)

// upstreamPhaseTiming 把一次上游 HTTP 请求在首字之前的耗时拆成几个时间点
// （issue #969）。单一的 first_token_ms 分不清时间花在代理链路还是上游：
// 大上下文请求体动辄几 MB，代理降速时光上传就要上百秒，也会算进首字。
//
// 三个字段都是相对 client.Do 起点的累计毫秒，0 表示没观测到：
//   - connectMs：拿到连接（新建时含拨号 + 代理 CONNECT + TLS；复用连接接近 0）。
//     uTLS 传输直接调用 http2.ClientConn，不触发 GotConn，此时恒为 0；
//   - sentMs：请求体全部写进连接。经本地代理时字节可能先落进代理缓冲，
//     这时真正的上传耗时会体现在下一段而不是这一段；
//   - headerMs：收到上游第一个响应字节（响应头），即上游已受理。
//
// first_token_ms − headerMs ≈ 上游受理后到首个实质事件的耗时（排队 + 预填充）。
type upstreamPhaseTiming struct {
	connectMs int
	sentMs    int
	headerMs  int
}

func (p upstreamPhaseTiming) apply(input *database.UsageLogInput) {
	input.UpstreamConnectMs = p.connectMs
	input.UpstreamSentMs = p.sentMs
	input.UpstreamHeaderMs = p.headerMs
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
