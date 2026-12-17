package proxy

import (
	"context"
	"net/http"
	"strings"
	"sync"

	"github.com/codex2api/auth"
	"github.com/codex2api/database"
	"github.com/codex2api/security"
	"github.com/gin-gonic/gin"
)

type upstreamTraceContextKey struct{}
type upstreamTraceAttempt struct {
	codexSubscription bool
	reasoningEffort   string
	effortResolved    bool
	accountID         int64
	requestID         string
	imagegenRequestID string
	proxy             auth.ProxyAuditLabel
	// upstreamTurnState 是上游响应回带的 X-Codex-Turn-State，空串表示没有。
	upstreamTurnState string
	// HTTP 分段计时（issue #969），均为相对 client.Do 起点的累计毫秒，0=未观测到。
	phases upstreamPhaseTiming
}

type upstreamTraceSnapshot struct {
	codexSubscription bool
	reasoningEffort   string
	effortResolved    bool
	RequestID         string
	accountID         int64
	UpstreamRequestID string
	ImagegenRequestID string
	Proxy             auth.ProxyAuditLabel
	InjectedTurnState string
	UpstreamTurnState string
	Phases            upstreamPhaseTiming
}

func snapshotUpstreamTrace(ctx context.Context) upstreamTraceSnapshot {
	a := upstreamTraceFromContext(ctx)
	if a == nil {
		return upstreamTraceSnapshot{}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	result := upstreamTraceSnapshot{RequestID: a.requestID}
	if a.current != nil {
		result.accountID = a.current.accountID
		result.codexSubscription = a.current.codexSubscription
		result.UpstreamRequestID = a.current.requestID
		result.ImagegenRequestID = a.current.imagegenRequestID
		result.Proxy = a.current.proxy
		result.UpstreamTurnState = a.current.upstreamTurnState
		result.Phases = a.current.phases
		result.reasoningEffort = a.current.reasoningEffort
		result.effortResolved = a.current.effortResolved
	}
	return result
}

func (s upstreamTraceSnapshot) apply(input *database.UsageLogInput) {
	input.RequestID = s.RequestID
	if s.accountID == input.AccountID {
		input.CodexSubscription = s.codexSubscription
		input.UpstreamRequestID = s.UpstreamRequestID
		input.ImagegenRequestID = s.ImagegenRequestID
		input.UpstreamProxyID = s.Proxy.ID
		input.UpstreamProxyName = s.Proxy.Name
		input.InjectedTurnState = s.InjectedTurnState
		input.UpstreamTurnState = s.UpstreamTurnState
		s.Phases.apply(input)
		if s.effortResolved || s.reasoningEffort != "" {
			if input.RequestedReasoningEffort == "" {
				input.RequestedReasoningEffort = input.ReasoningEffort
			}
			input.ReasoningEffort = s.reasoningEffort
		}
	}
}

type upstreamTraceAudit struct {
	mu        sync.Mutex
	requestID string
	store     *auth.Store
	current   *upstreamTraceAttempt
}

func upstreamTraceFromContext(ctx context.Context) *upstreamTraceAudit {
	if ctx == nil {
		return nil
	}
	a, _ := ctx.Value(upstreamTraceContextKey{}).(*upstreamTraceAudit)
	return a
}

func attachUpstreamTrace(c *gin.Context, store *auth.Store) {
	if c == nil || c.Request == nil {
		return
	}
	a := &upstreamTraceAudit{requestID: NewUpstreamSessionUUID(), store: store}
	c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), upstreamTraceContextKey{}, a))
	c.Header("X-Codex2API-Request-ID", a.requestID)
}

func resetUpstreamRequestTrace(c *gin.Context) {
	if c == nil || c.Request == nil {
		return
	}
	if a := upstreamTraceFromContext(c.Request.Context()); a != nil {
		a.mu.Lock()
		a.requestID = NewUpstreamSessionUUID()
		a.current = nil
		a.mu.Unlock()
	}
}

func resetUpstreamAttemptTrace(ctx context.Context) {
	if a := upstreamTraceFromContext(ctx); a != nil {
		a.mu.Lock()
		a.current = nil
		a.mu.Unlock()
	}
}

func beginUpstreamTrace(ctx context.Context, account *auth.Account, proxyURL string, ws bool) func(*http.Response) {
	recordUpstreamAttempt(ctx)
	a := upstreamTraceFromContext(ctx)
	if a == nil || account == nil {
		return func(*http.Response) {}
	}
	boundProxy, accountBound := AccountBoundEgress(ctx)
	if accountBound {
		proxyURL = boundProxy
	}
	label := a.store.ProxyAuditForURL(proxyURL)
	if !accountBound && ws && proxyURL == "" {
		label = auth.ProxyAuditLabel{Name: "unknown"}
	}
	if !accountBound && resinCarriesEgress(account) {
		label = auth.ProxyAuditLabel{Name: "resin"}
	}
	label.Name = security.MaskSensitiveData(label.Name)
	attempt := &upstreamTraceAttempt{accountID: account.ID(), proxy: label, codexSubscription: !account.IsRelayStyle() && !account.IsCodexAgentIdentity()}
	turn := responsesTurnFromContext(ctx)
	attempt.reasoningEffort = turn.effort
	attempt.effortResolved = turn.resolved
	a.mu.Lock()
	a.current = attempt
	a.mu.Unlock()
	header := account.GetUpstreamRequestIDHeader()
	return func(resp *http.Response) {
		if resp == nil || ws {
			return
		} // A WS handshake ID is not a per-turn ID; WS turn state arrives per frame, see ObserveCodexTurnStateFrame.
		turnState := observedCodexTurnState(resp.Header.Get(codexTurnStateHeader))
		id := ""
		if header != "" && auth.ValidateUpstreamRequestIDHeader(header) == nil {
			id = resp.Header.Get(header)
		} else if header == "" {
			for _, name := range []string{"X-Request-Id", "Request-Id", "X-Goog-Request-Id"} {
				if id = resp.Header.Get(name); strings.TrimSpace(id) != "" {
					break
				}
			}
		}
		id = security.SafeTruncate(strings.TrimSpace(id), 128)
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.current == attempt {
			attempt.requestID = id
			attempt.imagegenRequestID = security.SafeTruncate(strings.TrimSpace(resp.Header.Get("X-Codex-Imagegen-Request-Id")), 128)
			if turnState != "" {
				attempt.upstreamTurnState = turnState
			}
		}
	}
}

// noteUpstreamTurnState 把上游回带的 turn state 记到当前尝试上；WS 路径逐帧调用，
// 后到的值覆盖先到的。
func noteUpstreamTurnState(ctx context.Context, state string) {
	a := upstreamTraceFromContext(ctx)
	if a == nil || state == "" {
		return
	}
	a.mu.Lock()
	if a.current != nil {
		a.current.upstreamTurnState = state
	}
	a.mu.Unlock()
}

func doTracedUpstreamRequest(client *http.Client, req *http.Request, account *auth.Account, proxyURL string) (*http.Response, error) {
	record := beginUpstreamTrace(req.Context(), account, proxyURL, false)
	req = withUpstreamPhaseTrace(req)
	resp, err := doWithStreamIdleTimeout(client, req)
	record(resp)
	return resp, err
}

func populateUpstreamTrace(c *gin.Context, input *database.UsageLogInput) {
	if c == nil || c.Request == nil || input == nil {
		return
	}
	if input.RequestID != "" {
		return
	} // Hidden continuation rounds carry their own snapshot.
	a := upstreamTraceFromContext(c.Request.Context())
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	input.RequestID = a.requestID
	if current := a.current; current != nil && current.accountID == input.AccountID {
		input.CodexSubscription = current.codexSubscription
		input.UpstreamRequestID = current.requestID
		input.ImagegenRequestID = current.imagegenRequestID
		input.UpstreamProxyID = current.proxy.ID
		input.UpstreamProxyName = current.proxy.Name
		input.UpstreamTurnState = current.upstreamTurnState
		current.phases.apply(input)
		if current.effortResolved || current.reasoningEffort != "" {
			if input.RequestedReasoningEffort == "" {
				input.RequestedReasoningEffort = input.ReasoningEffort
			}
			input.ReasoningEffort = current.reasoningEffort
		}
	}
}
