package proxy

import (
	"container/list"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/database"
	"github.com/gorilla/websocket"
)

// Keep only hashed routing identities. An idle session eventually leaves the
// process-local cache even when its upstream permanently refused the upgrade.
const (
	wsTransportCapacity = 8192
	wsTransportIdle     = 45 * time.Minute
)

type wsTransportKey [sha256.Size]byte

type wsTransportEntry struct {
	key        wsTransportKey
	until      time.Time
	lastUse    time.Time
	permanent  bool
	generation uint64
	recovering bool
}

type wsTransportCache struct {
	mu         sync.Mutex
	entries    map[wsTransportKey]*list.Element
	lru        list.List
	generation uint64
}

func (c *wsTransportCache) touch(key wsTransportKey, now time.Time, create bool) *wsTransportEntry {
	if elem := c.entries[key]; elem != nil {
		entry := elem.Value.(*wsTransportEntry)
		if now.Sub(entry.lastUse) < wsTransportIdle || !entry.until.IsZero() {
			entry.lastUse = now
			c.lru.MoveToFront(elem)
			return entry
		}
		delete(c.entries, key)
		c.lru.Remove(elem)
	}
	if !create {
		return nil
	}
	if c.entries == nil {
		c.entries = make(map[wsTransportKey]*list.Element)
	}
	if c.lru.Len() >= wsTransportCapacity {
		last := c.lru.Back()
		delete(c.entries, last.Value.(*wsTransportEntry).key)
		c.lru.Remove(last)
	}
	entry := &wsTransportEntry{key: key, lastUse: now}
	c.entries[key] = c.lru.PushFront(entry)
	return entry
}

// A turn is one downstream request, including all retries. Never change back
// to WS during that turn, even if a long HTTP retry crosses the deadline.
type wsTransportTurn struct {
	cache                             *wsTransportCache
	policy                            database.CodexWSFallbackSettings
	identity                          string
	key                               wsTransportKey
	started                           time.Time
	generation                        uint64
	active, httpOnly, retrying        bool
	maxRetries, retriesUsed, failures int
	retryPolicy                       database.ContinuousRetryPolicy
	retryAfter                        time.Time
}

func (h *Handler) newWSTransportTurn(session requestSessionIdentity, apiKeyID int64, authorization, socketID string, maxRetries int, retryPolicy database.ContinuousRetryPolicy) *wsTransportTurn {
	policy := CurrentRuntimeSettings().WSFallback
	if !policy.Enabled || WebsocketExecuteFunc == nil {
		return nil
	}
	// The affinity fallback can be derived from a shared bearer key alone.
	// Without a real conversation identifier, scope only to the live socket.
	id := socketID
	if session.hasDownstreamAffinity || session.explicitUpstreamID != "" {
		id = fmt.Sprintf("%q/%q", session.affinityID, session.explicitUpstreamID)
	}
	turn := &wsTransportTurn{policy: policy, started: time.Now(), maxRetries: maxRetries, retryPolicy: retryPolicy}
	if id != "" {
		turn.cache = &h.wsTransports
		turn.identity = fmt.Sprintf("%d/%x/%s", apiKeyID, sha256.Sum256([]byte(authorization)), id)
	}
	return turn
}

func (t *wsTransportTurn) choose(ws bool, account *auth.Account, route string, retriesUsed int, now time.Time) bool {
	if t == nil {
		return ws
	}
	t.retriesUsed = retriesUsed
	t.active = false
	t.retrying = false
	if !ws || account.IsRelayStyle() || account.IsCodexAgentIdentity() {
		return ws
	}
	if t.httpOnly {
		return false
	}
	t.active = true
	if t.cache == nil {
		return true
	}
	if resin := GetResinConfig(); resin != nil {
		route = resin.BaseURL + "\x00" + resin.PlatformName
	}
	key := wsTransportKey(sha256.Sum256([]byte(fmt.Sprintf("%d/%d/%x/%s", account.ID(), account.GetCredentialGeneration(), sha256.Sum256([]byte(route)), t.identity))))
	if t.key != key {
		t.key = key
		t.retryAfter = time.Time{}
	}
	t.generation = 0
	c := t.cache
	c.mu.Lock()
	e := c.touch(key, now, false)
	if e == nil {
		c.mu.Unlock()
		return true
	}
	if e.permanent && !t.policy.SessionOn426 {
		e.permanent = false
		e.until = t.started
	}
	if e.permanent || (!e.until.IsZero() && t.started.Before(e.until)) {
		t.httpOnly = true
		t.active = false
		permanent := e.permanent
		c.mu.Unlock()
		log.Printf("[WS] source=session_cooldown account=%d session_only=%t", account.ID(), permanent)
		return false
	}
	if !e.until.IsZero() {
		c.generation++
		e.generation = c.generation
		e.until = time.Time{}
		e.recovering = true
	}
	t.generation = e.generation
	c.mu.Unlock()
	return true
}

// Separate recovered traffic from connections that predate the cooldown.
type wsPoolGenerationKey struct{}

func (t *wsTransportTurn) withGeneration(ctx context.Context) context.Context {
	if t == nil || !t.active || t.generation == 0 {
		return ctx
	}
	return context.WithValue(ctx, wsPoolGenerationKey{}, fmt.Sprintf("|recovered:%d", t.generation))
}

// ScopeRecoveredWSPoolKey isolates new dials and continuation lookups from pre-failure sockets.
func ScopeRecoveredWSPoolKey(ctx context.Context, key string) string {
	if suffix, _ := ctx.Value(wsPoolGenerationKey{}).(string); suffix != "" && key != "" {
		return key + suffix
	}
	return key
}

func (t *wsTransportTurn) recovered(now time.Time) {
	if t == nil || !t.active || t.cache == nil || t.generation == 0 {
		return
	}
	c := t.cache
	c.mu.Lock()
	e := c.touch(t.key, now, false)
	recovered := e != nil && e.generation == t.generation && e.recovering && !e.permanent && e.until.IsZero()
	if recovered {
		e.recovering = false
	}
	c.mu.Unlock()
	if recovered {
		log.Printf("[WS] source=websocket_recovered")
	}
}

func (t *wsTransportTurn) remember(now time.Time, permanent bool) {
	if t.cache == nil {
		return
	}
	c := t.cache
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.touch(t.key, now, true)
	// A late failure from a previous socket must not extend a cooldown,
	// overwrite a session-wide 426 or undo recovery.
	if e.generation != t.generation || e.permanent || (!permanent && !e.until.IsZero()) {
		return
	}
	e.permanent = permanent
	e.recovering = false
	e.until = time.Time{}
	if !permanent {
		e.until = now.Add(time.Duration(t.policy.CooldownSeconds) * time.Second)
		if t.retryAfter.After(e.until) {
			e.until = t.retryAfter
		}
	}
}

// wsrelay imports proxy. Keep the handshake details behind a narrow interface.
type wsHandshakeFailure interface {
	continuousRetryHTTPError
	WebsocketRetryAfter() string
}

func wsNetworkFailure(err error) bool {
	var capacity *UpstreamWSConnectionCapacityError
	var lost *ResponsesContinuationLostError
	var busy *ResponsesContinuationBusyError
	var structured *Error
	if errors.Is(err, context.Canceled) || errors.As(err, &capacity) || errors.As(err, &lost) || errors.As(err, &busy) || errors.As(err, &structured) || isWsBusyAcquireTimeoutError(err) || isWebsocketMessageTooBigError(err) || isContinuousRetryLocalFailure(err) {
		return false
	}
	var closeErr *websocket.CloseError
	if errors.As(err, &closeErr) {
		switch closeErr.Code {
		case 1000, 1001, 1005, 1006, 1011, 1012, 1013, 1014:
			return true
		}
		return false
	}
	var netErr net.Error
	return errors.As(err, &netErr) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) || errors.Is(err, io.ErrClosedPipe) || errors.Is(err, websocket.ErrBadHandshake)
}

func (t *wsTransportTurn) requestFailure(ctx context.Context, err error, now time.Time) string {
	if t == nil || !t.active {
		return ""
	}
	limit := continuousRetryLimitForRequestError(err, t.maxRetries, t.retryPolicy)
	return t.failure(ctx, err, false, limit, now)
}

// Return a reason only when this attempt can be replayed over HTTP. Already
// visible streams may affect the next turn, never their own transport.
func (t *wsTransportTurn) failure(ctx context.Context, err error, visible bool, limit int, now time.Time) string {
	if t == nil || !t.active || ctx.Err() != nil || err == nil {
		return ""
	}
	permanent := false
	var hs wsHandshakeFailure
	if errors.As(err, &hs) {
		if isExplicitUpstreamSafetyPolicy(hs.UpstreamErrorBody()) || isExplicitUpstreamCyberPolicy(hs.UpstreamErrorBody()) {
			return ""
		}
		switch hs.UpstreamStatusCode() {
		case http.StatusUpgradeRequired:
			if !t.policy.SessionOn426 {
				return ""
			}
			permanent = true
		case 500, 502, 503, 504:
			if t.policy.RespectRetryAfter {
				if d := parseRetryAfterHeaderAt(hs.WebsocketRetryAfter(), now); d > 0 && now.Add(d).After(t.retryAfter) {
					t.retryAfter = now.Add(d)
				}
			}
		default:
			return ""
		}
	} else if !wsNetworkFailure(err) {
		return ""
	}
	t.failures++
	// A continuous policy may retry forever, but only a finite number of
	// transport failures should go to WS. HTTP keeps the original policy.
	retry := retryBudgetAvailable(t.retriesUsed, limit)
	if limit < 0 {
		budget := t.maxRetries
		if budget <= 0 {
			budget = 2
		}
		retry = t.failures <= budget
	}
	if !visible && !permanent && retry {
		t.retrying = true
		return ""
	}
	t.remember(now, permanent)
	if visible {
		return ""
	}
	t.httpOnly = true
	if permanent {
		return "upgrade_required"
	}
	return "transport_exhausted"
}

func (t *wsTransportTurn) stream(ctx context.Context, outcome streamOutcome, terminal bool, payload []byte, readErr, writeErr error, visible bool) string {
	if t == nil || !t.active || ctx.Err() != nil || writeErr != nil || outcome.terminalLocal || len(payload) != 0 {
		return ""
	}
	if terminal {
		if outcome.logStatusCode == http.StatusOK {
			t.recovered(time.Now())
		}
		return ""
	}
	if outcome.logStatusCode != logStatusUpstreamStreamBreak || outcome.failureKind != "transport" {
		return ""
	}
	if readErr == nil {
		readErr = io.ErrUnexpectedEOF
	}
	limit := retryLimitForStreamOutcome(outcome, t.maxRetries, t.maxRetries, t.retryPolicy)
	return t.failure(ctx, readErr, visible, limit, time.Now())
}

func (t *wsTransportTurn) isRetrying() bool { return t != nil && t.retrying }
