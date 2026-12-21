package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/security"
	"github.com/tidwall/gjson"
)

// Cloud Code returns google.rpc.Status envelopes on 429/503. The interesting
// parts live in error.details[]: an ErrorInfo carrying reason + metadata.model
// and a RetryInfo carrying retryDelay. Reading them lets the gateway tell a
// per-account model quota (switch account, cool down for exactly retryDelay)
// apart from a shared-pool capacity shortage (never switch, never penalise)
// and from a sub-second rate limit (wait in place instead of burning an
// account switch).
type antigravityQuotaKind string

const (
	antigravityQuotaKindNone           antigravityQuotaKind = ""
	antigravityQuotaKindRateLimit      antigravityQuotaKind = "rate_limit"
	antigravityQuotaKindQuotaExhausted antigravityQuotaKind = "quota_exhausted"
	antigravityQuotaKindModelCapacity  antigravityQuotaKind = "model_capacity"
)

const (
	antigravityReasonRateLimitExceeded      = "RATE_LIMIT_EXCEEDED"
	antigravityReasonQuotaExhausted         = "QUOTA_EXHAUSTED"
	antigravityReasonModelCapacityExhausted = "MODEL_CAPACITY_EXHAUSTED"

	// antigravityInstantRetryThreshold: a RATE_LIMIT_EXCEEDED whose retryDelay
	// is below this is cheaper to wait out on the same account than to hand
	// the request to another account (which would also lose prompt cache).
	antigravityInstantRetryThreshold = 3 * time.Second
	antigravityInstantRetryAttempts  = 2
	// antigravityQuotaExhaustedThreshold: a RATE_LIMIT_EXCEEDED with a retry
	// delay this long is really a quota window, not a burst limit.
	antigravityQuotaExhaustedThreshold = 5 * time.Minute

	// MODEL_CAPACITY_EXHAUSTED is a model-wide shortage shared by every
	// account, so switching accounts cannot help. Retry in place for a bounded
	// number of one-second waits, then let the request fail over normally.
	antigravityModelCapacityRetryAttempts = 8
	antigravityModelCapacityRetryWait     = time.Second
	antigravityModelCapacityCooldown      = 10 * time.Second

	antigravityDefaultRateLimitCooldown = 30 * time.Second
	// antigravityUnclassifiedRateLimitCooldown backs off a 429 that carries no
	// google.rpc detail at all. Cloud Code answers with a bare
	// {"code":429,"status":"RESOURCE_EXHAUSTED"} when it sheds load, and that
	// body names neither a reason nor a retry delay, so nothing in it points at
	// the credential that received it. Charging it the full default bench is
	// what turns a shared upstream saturation into a self-inflicted outage:
	// every account handed the same bare 429 leaves the rotation, and a 30s
	// absence per account empties the pool. Stay above
	// antigravityInstantRetryThreshold so the request is not spun in place, but
	// short enough that the rotation refills.
	antigravityUnclassifiedRateLimitCooldown = 5 * time.Second
	antigravityDefaultQuotaCooldown          = 5 * time.Minute
	antigravityMaxQuotaCooldown              = 30 * time.Minute
	// antigravityMaxExplicitCooldown bounds a wait that Google named itself.
	// The longest quota window is a week, so allow that plus some slack.
	// Retrying sooner only collects more 429s. Store drops the cooldown early
	// when a newer quota snapshot shows the window has recovered.
	antigravityMaxExplicitCooldown = 8 * 24 * time.Hour
)

// antigravitySleep is the wait used for same-endpoint retries. Injectable so
// tests do not spend real seconds.
var antigravitySleep = func(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

type antigravityQuotaError struct {
	Kind          antigravityQuotaKind
	RPCStatus     string
	Reason        string
	Violation     string
	Model         string
	Message       string
	RetryDelay    time.Duration
	HasRetryDelay bool
}

// Google streaming endpoints sometimes wrap HTTP errors in a singleton array.
// Only unwrap a single complete error document: picking one item out of a batch
// could use a different request's retry hint.
func antigravityGoogleErrorBody(body []byte) []byte {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) < 2 || trimmed[0] != '[' || trimmed[len(trimmed)-1] != ']' {
		return body
	}
	item := bytes.TrimSpace(trimmed[1 : len(trimmed)-1])
	if json.Valid(item) && gjson.GetBytes(item, "error").IsObject() {
		return item
	}
	return body
}

const (
	antigravityQuotaViolation = "QUOTA_FAILURE"
	antigravityZeroQuota      = "ZERO_QUOTA"
)

// A violation may contain private project, dimension and consumer details.
// Retain just its presence and whether any limit is zero. A quota ID alone
// does not establish that other models share the same exhausted window.
func antigravityQuotaFailure(violations any) string {
	items, _ := violations.([]any)
	signal := ""
	for _, item := range items {
		violation, ok := item.(map[string]any)
		if !ok {
			continue
		}
		for _, key := range []string{"quotaId", "quotaMetric", "subject", "description"} {
			if value, _ := violation[key].(string); strings.TrimSpace(value) != "" {
				signal = antigravityQuotaViolation
				break
			}
		}
		switch value := violation["quotaValue"].(type) {
		case string:
			n, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
			if err != nil {
				continue
			}
			if n == 0 {
				return antigravityZeroQuota
			}
			signal = antigravityQuotaViolation
		case float64:
			if value == 0 {
				return antigravityZeroQuota
			}
			if value > 0 {
				signal = antigravityQuotaViolation
			}
		}
	}
	return signal
}

func parseAntigravityRPCError(body []byte) antigravityQuotaError {
	result := antigravityQuotaError{
		Message: strings.TrimSpace(gjson.GetBytes(body, "error.message").String()),
	}
	if status := gjson.GetBytes(body, "error.status"); status.Type == gjson.String {
		result.RPCStatus = strings.ToUpper(strings.TrimSpace(status.String()))
	}
	for _, detail := range gjson.GetBytes(body, "error.details").Array() {
		typeName := detail.Get("@type").String()
		switch {
		case strings.HasSuffix(typeName, "google.rpc.ErrorInfo"):
			if reason := strings.ToUpper(strings.TrimSpace(detail.Get("reason").String())); reason != "" && result.Reason == "" {
				result.Reason = reason
			}
			if model := strings.TrimSpace(detail.Get("metadata.model").String()); model != "" && result.Model == "" {
				result.Model = antigravityNormalizeQuotaModel(model)
			}
			if !result.HasRetryDelay {
				if delay, ok := parseAntigravityRetryDelay(detail.Get("metadata.quotaResetDelay")); ok {
					result.RetryDelay, result.HasRetryDelay = delay, true
				}
			}
		case strings.HasSuffix(typeName, "google.rpc.RetryInfo"):
			if delay, ok := parseAntigravityRetryDelay(detail.Get("retryDelay")); ok {
				result.RetryDelay, result.HasRetryDelay = delay, true
			}
		case strings.HasSuffix(typeName, "google.rpc.QuotaFailure"):
			if v := antigravityQuotaFailure(detail.Get("violations").Value()); v != "" && result.Violation != antigravityZeroQuota {
				result.Violation = v
			}
		}
	}
	if result.Reason == "" {
		result.Reason = result.Violation
	}
	return result
}

// parseAntigravityQuotaError classifies a 429/503 error body. ok is false
// when the body carries no recognisable quota signal, in which case callers
// keep their generic handling.
func parseAntigravityQuotaError(statusCode int, body []byte) (antigravityQuotaError, bool) {
	if statusCode != http.StatusTooManyRequests && statusCode != http.StatusServiceUnavailable {
		return antigravityQuotaError{}, false
	}
	body = bytes.TrimSpace(antigravityGoogleErrorBody(body))
	if len(body) == 0 || body[0] == '[' {
		return antigravityQuotaError{}, false
	}
	result := parseAntigravityRPCError(body)
	switch result.Reason {
	case antigravityReasonModelCapacityExhausted:
		result.Kind = antigravityQuotaKindModelCapacity
	case antigravityReasonQuotaExhausted:
		result.Kind = antigravityQuotaKindQuotaExhausted
	case antigravityReasonRateLimitExceeded:
		if result.HasRetryDelay && result.RetryDelay >= antigravityQuotaExhaustedThreshold {
			result.Kind = antigravityQuotaKindQuotaExhausted
		} else {
			result.Kind = antigravityQuotaKindRateLimit
		}
	default:
		lowerBody := strings.ToLower(string(body))
		switch {
		case statusCode == http.StatusTooManyRequests && result.Violation != "":
			// Text inside a violation can itself say "quota exhausted" for a
			// specific metric. It must not cool down unrelated Gemini models.
			result.Kind = antigravityQuotaKindRateLimit
		case strings.Contains(lowerBody, "model_capacity_exhausted"):
			result.Kind = antigravityQuotaKindModelCapacity
		case strings.Contains(lowerBody, "quota_exhausted") || strings.Contains(lowerBody, "quota exhausted") ||
			strings.Contains(lowerBody, "exhausted your capacity on this model"):
			result.Kind = antigravityQuotaKindQuotaExhausted
		case statusCode == http.StatusTooManyRequests && (result.RPCStatus == "RESOURCE_EXHAUSTED" || result.HasRetryDelay):
			result.Kind = antigravityQuotaKindRateLimit
		default:
			return antigravityQuotaError{RPCStatus: result.RPCStatus}, false
		}
	}
	return result, true
}

// Account quota failures span endpoints. Preserve the bounded same-endpoint
// wait for short bursts, except when the model's limit is explicitly zero.
func (q antigravityQuotaError) isEndpointIndependent() bool {
	return q.Reason == antigravityReasonQuotaExhausted ||
		(q.Violation != "" && q.Kind != antigravityQuotaKindModelCapacity && !q.isInstantRateLimit())
}

func (q antigravityQuotaError) isInstantRateLimit() bool {
	return q.Kind == antigravityQuotaKindRateLimit && q.Violation != antigravityZeroQuota &&
		q.HasRetryDelay && q.RetryDelay > 0 && q.RetryDelay < antigravityInstantRetryThreshold
}

// parseAntigravityRetryDelay accepts the proto-JSON duration string form
// ("4m50s", "0.201506475s") and the object form ({"seconds": 4, "nanos": 5}).
func parseAntigravityRetryDelay(value gjson.Result) (time.Duration, bool) {
	if !value.Exists() {
		return 0, false
	}
	switch value.Type {
	case gjson.String:
		text := strings.TrimSpace(value.String())
		if text == "" {
			return 0, false
		}
		if d, err := time.ParseDuration(text); err == nil && d >= 0 {
			return d, true
		}
		return 0, false
	case gjson.Number:
		if seconds := value.Float(); seconds >= 0 {
			return time.Duration(seconds * float64(time.Second)), true
		}
		return 0, false
	case gjson.JSON:
		seconds := value.Get("seconds")
		nanos := value.Get("nanos")
		if !seconds.Exists() && !nanos.Exists() {
			return 0, false
		}
		d := time.Duration(seconds.Float()*float64(time.Second)) + time.Duration(nanos.Int())
		if d < 0 {
			return 0, false
		}
		return d, true
	default:
		return 0, false
	}
}

// antigravityRetryAfterDuration parses an HTTP Retry-After header given either
// as delta-seconds or as an HTTP date.
func antigravityRetryAfterDuration(value string) (time.Duration, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	if seconds, err := strconv.Atoi(value); err == nil {
		if seconds <= 0 {
			return 0, false
		}
		return time.Duration(seconds) * time.Second, true
	}
	if at, err := http.ParseTime(value); err == nil {
		if d := time.Until(at); d > 0 {
			return d, true
		}
	}
	return 0, false
}

// antigravityNormalizeQuotaModel strips Vertex-style resource prefixes so the
// model in ErrorInfo.metadata compares equal to the wire model we sent.
func antigravityNormalizeQuotaModel(model string) string {
	normalized := strings.ToLower(strings.TrimSpace(model))
	if idx := strings.LastIndex(normalized, "/models/"); idx >= 0 {
		normalized = normalized[idx+len("/models/"):]
	}
	return strings.TrimPrefix(normalized, "models/")
}

// antigravitySameEndpointRetryBudget bounds the in-place retries performed
// inside ExecuteAntigravityResponsesRequest before the response is handed back
// to the handler for account-level handling.
type antigravitySameEndpointRetryBudget struct {
	capacityAttempts int
	instantAttempts  int
}

// retryDelay reports whether a retryable Cloud Code failure should be waited
// out on the same endpoint and account, and for how long.
func (b *antigravitySameEndpointRetryBudget) retryDelay(quota antigravityQuotaError) (time.Duration, bool) {
	if b == nil {
		return 0, false
	}
	switch quota.Kind {
	case antigravityQuotaKindModelCapacity:
		if b.capacityAttempts >= antigravityModelCapacityRetryAttempts {
			return 0, false
		}
		b.capacityAttempts++
		wait := antigravityModelCapacityRetryWait
		if quota.HasRetryDelay && quota.RetryDelay > 0 && quota.RetryDelay < antigravityInstantRetryThreshold {
			wait = quota.RetryDelay
		}
		return wait, true
	case antigravityQuotaKindRateLimit:
		if !quota.isInstantRateLimit() {
			return 0, false
		}
		if b.instantAttempts >= antigravityInstantRetryAttempts {
			return 0, false
		}
		b.instantAttempts++
		return quota.RetryDelay, true
	default:
		return 0, false
	}
}

// antigravityIsGeminiModel reports whether a public or wire model id is Gemini.
func antigravityIsGeminiModel(model string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(model)), "gemini")
}

// antigravityGeminiQuotaCooldownKey separates Argon's independent quota pool
// from ordinary Gemini, whose models still share a family-wide quota fence.
// Use a new namespace: the legacy antigravity:gemini key could have been written
// by either pool and cannot safely be attributed to one during a rolling upgrade.
func antigravityGeminiQuotaCooldownKey(model, wireModel string) string {
	if !antigravityIsGeminiModel(model) && !antigravityIsGeminiModel(wireModel) {
		return ""
	}
	if strings.Contains(strings.ToLower(model), "argon") || strings.Contains(strings.ToLower(wireModel), "argon") {
		return "antigravity:quota-family:argon"
	}
	return "antigravity:quota-family:gemini"
}

// antigravityAccountModelRateLimited is the single admission check for an
// Antigravity account: the public id, the resolved wire id, and (for Gemini)
// the appropriate quota-family key must all be clear.
func antigravityAccountModelRateLimited(account *auth.Account, model, wireModel string) bool {
	if account == nil {
		return false
	}
	if account.IsModelRateLimited(model) || account.IsModelRateLimited(wireModel) {
		return true
	}
	if familyKey := antigravityGeminiQuotaCooldownKey(model, wireModel); familyKey != "" {
		return account.IsModelRateLimited(familyKey)
	}
	return false
}

// antigravitySharedWireCooldownKey 报告「把冷却写到公开档位名 model 上」这一动作是否
// 兼任共享 wire 冷却键的写入。命中时这次写入必须遵守 deadline 单调性（AtLeast 变体），
// 不能被最后写入者胜出地改短。
//
// 两种情形：
//  1. 账号解析出的 wire 与请求的公开档位同名（wireModel == model）。典型就是 Argon：
//     gemini-4-argon-low/medium/high 三个公开档位的 backing 都是 gemini-4-argon-high，
//     而 high 这一档的公开名与 wire 名完全相同，于是「写 public 冷却」与「写共享 wire
//     冷却」是同一次写入——public 键在这里就是共享键本身。
//  2. 目录里另有别的公开档位 / 逻辑档位把 model 解析成自己的上游 backing（请求直接
//     带原始 backing id，或原始 id 与某个公开档位同名）。
//
// 两种情形下，一个 5s 的裸 RESOURCE_EXHAUSTED 都可能把兄弟档位刚写入的 290s 共享冷却
// 改短：短 deadline 一过，同 backing 的兄弟档位又会选中刚被限流的凭据，继续收集 429。
func antigravitySharedWireCooldownKey(model, wireModel string) bool {
	trimmed := strings.ToLower(strings.TrimSpace(model))
	if trimmed == "" {
		return false
	}
	if wireModel != "" && strings.EqualFold(strings.TrimSpace(wireModel), trimmed) {
		return true
	}
	return antigravityModelSharedBySiblings(trimmed)
}

// antigravityModelSharedBySiblings 报告固定档位目录或逻辑档位目录中是否存在「其它」公开
// 档位，把 model 解析成自己的上游 backing。model 自身的定义不算：公开档位解析到自己的
// backing 是常态，只有别的档位也骑上来才构成共享键（公开名与自己同名的情形由调用方的
// wireModel == model 分支单独覆盖）。
func antigravityModelSharedBySiblings(model string) bool {
	for _, catalog := range [][]antigravityPublicModelDefinition{
		antigravityPublicModelCatalog,
		antigravityLogicalCompatibilityCatalog,
	} {
		for _, definition := range catalog {
			if strings.EqualFold(definition.id, model) {
				continue
			}
			for _, wire := range AntigravityWireModelIDs(definition.id) {
				if strings.EqualFold(wire, model) {
					return true
				}
			}
		}
	}
	return false
}

// antigravityNonPenalizingUpstreamFailure reports failures that say nothing
// about the account's health: a model-wide capacity shortage is Google's
// problem, not this credential's, so ReportRequestFailure must not count it.
func antigravityNonPenalizingUpstreamFailure(account *auth.Account, statusCode int, body []byte) bool {
	if account == nil || !account.IsAntigravityAPI() {
		return false
	}
	quota, ok := parseAntigravityQuotaError(statusCode, body)
	return ok && quota.Kind == antigravityQuotaKindModelCapacity
}

// antigravityBareRefusalAccountThreshold is how many distinct accounts must
// answer one request with a bare RESOURCE_EXHAUSTED before the gateway treats
// it as a request-level refusal instead of per-account throttling.
const antigravityBareRefusalAccountThreshold = 2

// isAntigravityBareResourceExhausted reports a 429 RESOURCE_EXHAUSTED that
// carries nothing pointing at the credential: no ErrorInfo reason, no
// QuotaFailure violations, RetryInfo or quotaResetDelay, no Retry-After header.
func isAntigravityBareResourceExhausted(account *auth.Account, statusCode int, body []byte, resp *http.Response) bool {
	if account == nil || !account.IsAntigravityAPI() || statusCode != http.StatusTooManyRequests {
		return false
	}
	quota, ok := parseAntigravityQuotaError(statusCode, body)
	if !ok || quota.Kind != antigravityQuotaKindRateLimit || quota.Reason != "" || quota.HasRetryDelay {
		return false
	}
	// Any well-formed Retry-After is a throttling signal, including "0" and an
	// HTTP date already in the past: only its absence makes the 429 bare.
	if resp != nil && normalizedRetryAfter(resp.Header.Get("Retry-After")) != "" {
		return false
	}
	return true
}

// antigravityBareRefusalTracker counts, within one downstream request, the
// distinct Antigravity accounts that answered with a bare RESOURCE_EXHAUSTED.
//
// Cloud Code answers some request content (issue #972: one sentence in the
// system prompt) with exactly that bare 429, while the same account still
// serves other requests and still has quota. Every account answers that
// content the same way, so rotating only spreads cooldowns and health
// penalties across the pool until unrelated sessions time out selecting an
// account. Once a second account repeats the bare 429 for the same request,
// the request is refused as a whole: no further rotation, no cooldown or
// penalty on that account, and a downstream error that says why.
type antigravityBareRefusalTracker struct {
	accounts map[int64]struct{}
}

func newAntigravityBareRefusalTracker() *antigravityBareRefusalTracker {
	return &antigravityBareRefusalTracker{}
}

// Observe records one upstream failure and reports whether the request has now
// been refused as a whole.
func (t *antigravityBareRefusalTracker) Observe(account *auth.Account, statusCode int, body []byte, resp *http.Response) bool {
	if t == nil || !isAntigravityBareResourceExhausted(account, statusCode, body, resp) {
		return false
	}
	if t.accounts == nil {
		t.accounts = make(map[int64]struct{}, antigravityBareRefusalAccountThreshold)
	}
	t.accounts[account.ID()] = struct{}{}
	return len(t.accounts) >= antigravityBareRefusalAccountThreshold
}

// Accounts reports how many distinct accounts returned the bare 429.
func (t *antigravityBareRefusalTracker) Accounts() int {
	if t == nil {
		return 0
	}
	return len(t.accounts)
}

// antigravityRequestRefusedMessage is the downstream message once a request is
// refused as a whole. It says plainly that no quota signal was present, so
// clients and operators do not read the 429 as exhausted quota.
func antigravityRequestRefusedMessage(accounts int) string {
	return fmt.Sprintf("Antigravity upstream answered this request with a bare RESOURCE_EXHAUSTED on %d accounts, "+
		"without a QUOTA_EXHAUSTED reason or retry delay. This is usually not exhausted quota: the request content "+
		"(often a system prompt sentence) was likely refused upstream, so switching accounts will not help.", accounts)
}

// antigravityRequestRefusedErrorBody wraps the refusal message in a
// google.rpc-shaped 429 body for the OpenAI/Anthropic-facing error writers.
func antigravityRequestRefusedErrorBody(accounts int) []byte {
	body, err := json.Marshal(map[string]any{
		"error": map[string]any{
			"code":    http.StatusTooManyRequests,
			"status":  "RESOURCE_EXHAUSTED",
			"message": antigravityRequestRefusedMessage(accounts),
		},
	})
	if err != nil {
		return []byte(`{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"Antigravity upstream refused this request"}}`)
	}
	return body
}

// logAntigravityRequestRefused records that rotation stopped on a request-level
// refusal.
func logAntigravityRequestRefused(endpoint string, account *auth.Account, tracker *antigravityBareRefusalTracker) {
	accountID := int64(0)
	if account != nil {
		accountID = account.ID()
	}
	log.Printf("[antigravity] request refused upstream: bare RESOURCE_EXHAUSTED on %d accounts (endpoint=%s last_account=%d); stopped rotation without cooldown on the last account",
		tracker.Accounts(), endpoint, accountID)
}

// antigravityRefusedRequestFinalBody logs the refusal and returns the body sent
// downstream in place of the raw upstream 429.
func antigravityRefusedRequestFinalBody(endpoint string, account *auth.Account, tracker *antigravityBareRefusalTracker) []byte {
	logAntigravityRequestRefused(endpoint, account, tracker)
	return antigravityRequestRefusedErrorBody(tracker.Accounts())
}

// antigravityRefusedRequestFinalMessage logs the refusal and returns the bare
// message, for writers that build their own native error envelope.
func antigravityRefusedRequestFinalMessage(endpoint string, account *auth.Account, tracker *antigravityBareRefusalTracker) string {
	logAntigravityRequestRefused(endpoint, account, tracker)
	return antigravityRequestRefusedMessage(tracker.Accounts())
}

// applyAntigravityCooldown turns a Cloud Code 429/503 into a per-(account,
// model) cooldown sized from the upstream retry hint. Unrecognised 429 bodies
// fall back to the generic relay-style cooldown policy, and a recognised body
// that carries no hint at all is backed off briefly instead of being charged
// the full default bench.
//
// Live dispatch also feeds the scheduling penalty accumulator through here (see
// auth.RecordAntigravityRateLimitEvent); admin connectivity probes reuse the
// same cooldown mapping without that accounting via ApplyAntigravityCooldown.
func applyAntigravityCooldown(store *auth.Store, account *auth.Account, statusCode int, body []byte, resp *http.Response, model string) codex429Decision {
	return applyAntigravityCooldownWithPenalty(store, account, statusCode, body, resp, model, true)
}

// antigravityRateLimitEvent normalises one 429/503 observation into the event
// shape the fresh-selection penalty understands. parsed is false when the body
// carried no recognisable google.rpc signal at all.
func antigravityRateLimitEvent(statusCode int, model, wireModel string, quota antigravityQuotaError, parsed bool, resetAt time.Time) auth.AntigravityRateLimitEvent {
	event := auth.AntigravityRateLimitEvent{
		StatusCode:  statusCode,
		PublicModel: strings.TrimSpace(model),
		WireModel:   strings.TrimSpace(wireModel),
		ResetAt:     resetAt,
		ObservedAt:  time.Now(),
	}
	if antigravityIsGeminiModel(event.PublicModel) || antigravityIsGeminiModel(event.WireModel) {
		event.Family = antigravityGeminiQuotaCooldownKey(model, wireModel)
	}
	if !parsed {
		// A 429 with no google.rpc detail says nothing about this credential,
		// so it is charged half a penalty instead of a full one.
		event.Kind = "unstructured_rate_limit"
		event.Scope = auth.AGScopeUnknown
		event.Weight = auth.AntigravityPenaltyWeightUnclassifiedRateLimit
		return event
	}
	event.Kind = string(quota.Kind)
	switch quota.Kind {
	case antigravityQuotaKindModelCapacity:
		// A model-wide shortage is Google's problem; switching accounts cannot
		// help, so the scheduler must not steer away from this credential.
		event.Scope = auth.AGScopeSharedCapacity
		event.Weight = auth.AntigravityPenaltyWeightNone
	case antigravityQuotaKindQuotaExhausted:
		// Already covered by the long per-model cooldown plus its quota
		// family cooldown; a short-term penalty would only double-count it.
		event.Scope = auth.AGScopeAccountQuota
		event.Weight = auth.AntigravityPenaltyWeightNone
	default:
		event.Scope = auth.AGScopeModelRateLimit
		if quota.Reason != "" || quota.HasRetryDelay {
			event.Weight = auth.AntigravityPenaltyWeightExplicitRateLimit
		} else {
			event.Weight = auth.AntigravityPenaltyWeightUnclassifiedRateLimit
		}
	}
	return event
}

// applyAntigravityCooldownWithPenalty 是 Antigravity 429/503 冷却落地的共同实现：解析
// 结构化 google.rpc 信号定出冷却时长（优先尊重 RetryInfo 与 Retry-After 头，无明确提示
// 时按 Kind 分类默认值处理，裸限流退到短回退；完全解析失败的非结构化 429 走通用 429 策略），
// 写入公开模型键。对于共享的 wire 键统一只延长、不改短；Gemini family 冷却键仅在
// QUOTA_EXHAUSTED 且归属 Gemini 模型时写入且同样只延长不改短。recordPenalty 为 false
// 时只落冷却、不进进程内避险惩罚累加器（admin 连接性探测走这一档）。
func applyAntigravityCooldownWithPenalty(store *auth.Store, account *auth.Account, statusCode int, body []byte, resp *http.Response, model string, recordPenalty bool) codex429Decision {
	quota, ok := parseAntigravityQuotaError(statusCode, body)
	if !ok {
		if statusCode == http.StatusTooManyRequests {
			// wire 解析要在通用 429 策略之前完成：它既决定下面的共享键判定，也决定
			// 兄弟档位的 wire 补写。
			wireModel := ""
			if account != nil {
				if wire, resolved := antigravityResolvePublicModelForAccount(account, model); resolved {
					wireModel = strings.TrimSpace(wire)
				}
			}
			// 公开档位名本身就是共享 wire 键时（gemini-4-argon-high），先记住既有 deadline：
			// 通用 429 策略按「最后写入者胜出」覆盖 public 冷却，会把同账号兄弟档位刚写入的
			// 长冷却改短。
			sharedWireKey := store != nil && account != nil && antigravitySharedWireCooldownKey(model, wireModel)
			var previous auth.ModelCooldown
			if sharedWireKey {
				previous, _ = account.ModelCooldownFor(model)
			}
			decision := Apply429Cooldown(store, account, body, resp, model)
			// 非结构化 429（Cloud Code 负载抑制时只回 {"code":429,"status":
			// "RESOURCE_EXHAUSTED"}）走通用 429 策略，而通用策略只按 public id 落冷却。
			// 多个公开档位共用一个 wire 模型时，同 wire 的兄弟档位仍会被选中，账号带着
			// 刚被限流的凭据再次上游。这里补写 wire 冷却；解析不到 wire（非目录模型 /
			// 账号不具备该 wire）时跳过。wire 是共享冷却键，用 AtLeast 变体写入，避免本次
			// 更短的 deadline 把同账号上更长的 wire 冷却改短。
			//
			// public 兼任共享 wire 键时（wireModel == decision.Model）没有单独的 wire 键可
			// 补写：通用策略那次覆盖写就是共享键写入，因此这里把被改短的长冷却写回。
			// 只处理 model 作用域且本次确实写了冷却的情况，账号作用域由账号冷却负责，
			// 不应在这里被模型冷却复活。
			if !previous.ResetAt.IsZero() && decision.Scope == rateLimitScopeModel && !decision.ResetAt.IsZero() &&
				previous.ResetAt.After(decision.ResetAt) && strings.EqualFold(strings.TrimSpace(decision.Model), strings.TrimSpace(model)) {
				if restored := store.MarkModelCooldownUntilAtLeast(account, decision.Model, previous.Reason, previous.ResetAt); !restored.ResetAt.IsZero() {
					decision.ResetAt = restored.ResetAt
					decision.Cooldown = time.Until(restored.ResetAt)
				}
			}
			if store != nil && account != nil && decision.Model != "" && !decision.ResetAt.IsZero() {
				if wireModel != "" && !strings.EqualFold(wireModel, decision.Model) {
					store.MarkModelCooldownUntilAtLeast(account, wireModel, decision.Reason, decision.ResetAt)
				}
			}
			if recordPenalty {
				auth.RecordAntigravityRateLimitEvent(account, antigravityRateLimitEvent(statusCode, decision.Model, wireModel, antigravityQuotaError{}, false, decision.ResetAt))
			}
			return decision
		}
		return codex429Decision{}
	}
	decision := codex429Decision{Scope: rateLimitScopeModel, Model: strings.TrimSpace(model)}
	var cooldown time.Duration
	switch quota.Kind {
	case antigravityQuotaKindModelCapacity:
		decision.Reason = "model_capacity"
		cooldown = antigravityModelCapacityCooldown
	case antigravityQuotaKindQuotaExhausted:
		decision.Reason = "quota_exhausted"
		cooldown = antigravityDefaultQuotaCooldown
		if quota.HasRetryDelay && quota.RetryDelay > 0 {
			cooldown = quota.RetryDelay
		}
	default:
		decision.Reason = "rate_limited_model"
		switch {
		case quota.HasRetryDelay && quota.RetryDelay > 0:
			// Google told us exactly how long to wait.
			cooldown = quota.RetryDelay
		case quota.Reason != "":
			// A named rate limit (RATE_LIMIT_EXCEEDED) without a delay is still
			// an account-level signal, so keep the conservative default.
			cooldown = antigravityDefaultRateLimitCooldown
		default:
			// A bare RESOURCE_EXHAUSTED: no ErrorInfo, no RetryInfo. Nothing in
			// it says this credential is the reason, so back off briefly rather
			// than taking the account out of rotation for the full bench.
			cooldown = antigravityUnclassifiedRateLimitCooldown
		}
	}
	explicit := quota.HasRetryDelay && quota.RetryDelay > 0
	if resp != nil && !quota.HasRetryDelay {
		if retryAfter, ok := antigravityRetryAfterDuration(resp.Header.Get("Retry-After")); ok {
			cooldown, explicit = retryAfter, true
		}
	}
	if cooldown < time.Second {
		cooldown = time.Second
	}
	limit := antigravityMaxQuotaCooldown
	if explicit && quota.Kind != antigravityQuotaKindModelCapacity {
		limit = antigravityMaxExplicitCooldown
	}
	cooldown = min(cooldown, limit)
	resetAt := time.Now().Add(cooldown)
	decision.ResetAt = resetAt
	decision.Cooldown = cooldown
	if store == nil || account == nil || decision.Model == "" {
		return decision
	}
	// wire 解析必须在 public 冷却写入之前完成：公开档位名与 wire 同名时，下面这次
	// public 写入就是共享 wire 键的唯一一次写入，写入变体要据此选择。
	wireModel := ""
	if wire, resolved := antigravityResolvePublicModelForAccount(account, decision.Model); resolved {
		wireModel = strings.TrimSpace(wire)
	}
	// public 冷却默认保持「最后写入者胜出」的既有覆盖语义。唯一例外是 public 名本身
	// 兼任共享 wire 冷却键（gemini-4-argon-high 既是公开档位，也是 low/medium 的上游
	// backing）：此时覆盖写会把兄弟档位刚写入的 290s 共享冷却改成 5s，短窗口一过
	// low/medium 又选中刚被限流的凭据。这类键与 wire、family 一样属于同账号上的共享
	// 冷却键，必须用 AtLeast 变体，只延长、不改短。
	sharedWireKey := antigravitySharedWireCooldownKey(decision.Model, wireModel)
	var marked auth.ModelCooldown
	if sharedWireKey {
		marked = store.MarkModelCooldownUntilAtLeast(account, decision.Model, decision.Reason, resetAt)
	} else {
		marked = store.MarkModelCooldownUntil(account, decision.Model, decision.Reason, resetAt)
	}
	if !marked.ResetAt.IsZero() {
		decision.ResetAt = marked.ResetAt
		decision.Cooldown = time.Until(marked.ResetAt)
	}
	// Public tiers may share one upstream backing (gemini-3.8-flash-low/medium/
	// high all ride gemini-3.8-flash-tiered). Cooling only the public id leaves
	// the sibling tiers selectable on the very account the upstream just
	// throttled, so the wire id is cooled with the same deadline.
	//
	// wire 与 family 都是同账号上的共享冷却键，会被多个公开档位的事件并发写入，因此
	// 用 AtLeast 变体：high 的 290s RATE_LIMIT_EXCEEDED 之后，同账号 low 的 5s 裸
	// RESOURCE_EXHAUSTED 只能延长、不能把共享 deadline 改短，否则短窗口一过兄弟档位
	// 又会选中刚被限流的凭据。public 与 wire 同名时没有第二个键可写，单调性由上面的
	// sharedWireKey 分支保证。
	if wireModel != "" && !strings.EqualFold(wireModel, decision.Model) {
		store.MarkModelCooldownUntilAtLeast(account, wireModel, decision.Reason, decision.ResetAt)
	}
	if quota.Kind == antigravityQuotaKindQuotaExhausted {
		familyKey := antigravityGeminiQuotaCooldownKey(decision.Model, wireModel)
		// Upstream metadata can identify the Gemini pool behind a non-Gemini
		// request. Use it only when the request has no known Gemini family.
		if familyKey == "" {
			familyKey = antigravityGeminiQuotaCooldownKey(quota.Model, "")
		}
		if familyKey != "" {
			store.MarkModelCooldownUntilAtLeast(account, familyKey, decision.Reason, decision.ResetAt)
		}
	}
	if recordPenalty {
		auth.RecordAntigravityRateLimitEvent(account, antigravityRateLimitEvent(statusCode, decision.Model, wireModel, quota, true, decision.ResetAt))
	}
	return decision
}

// ApplyAntigravityCooldown lets admin connection tests reuse the Cloud Code
// 429/503 quota mapping used by live dispatch: a per-(account, model) cooldown
// sized from Google's structured retry hint, with the generic 429 policy as
// fallback. It reports whether a cooldown was actually recorded so callers can
// classify the failure as rate limiting instead of a broken account.
//
// A connectivity probe is not user traffic: it keeps the cooldown write but
// stays out of the live scheduling penalty accumulator, otherwise one manual
// test button would bias fresh selection away from an otherwise healthy
// account.
func ApplyAntigravityCooldown(store *auth.Store, account *auth.Account, statusCode int, body []byte, resp *http.Response, model string) bool {
	if statusCode != http.StatusTooManyRequests && statusCode != http.StatusServiceUnavailable {
		return false
	}
	decision := applyAntigravityCooldownWithPenalty(store, account, statusCode, body, resp, model, false)
	return !decision.ResetAt.IsZero()
}

// Google quota violations can include private project and consumer identifiers.
// Use the same summary for file and console logs without changing the payload
// the scheduler inspects or returning a truncated fragment of a violation.
func googleQuotaErrorLogBody(body []byte) []byte {
	document := antigravityGoogleErrorBody(body)
	for _, detail := range gjson.GetBytes(document, "error.details").Array() {
		if strings.HasSuffix(detail.Get("@type").String(), "google.rpc.QuotaFailure") {
			status, summary := formatGoogleRPCErrorSummary(int(gjson.GetBytes(document, "error.code").Int()), document)
			return []byte(strings.TrimSpace("google.rpc.QuotaFailure " + status + " " + summary))
		}
	}
	return body
}

// formatGoogleRPCErrorSummary extracts sanitized Google RPC status, ErrorInfo
// reason, RetryInfo delay, and upstream model metadata for usage-log error
// summaries. Non-Google error bodies return empty strings so existing error
// formatting stays unchanged.
func formatGoogleRPCErrorSummary(statusCode int, body []byte) (string, string) {
	if len(body) == 0 {
		return "", ""
	}
	quota := parseAntigravityRPCError(antigravityGoogleErrorBody(body))
	rpcStatus := quota.RPCStatus
	meta := make([]string, 0, 2)
	if quota.HasRetryDelay {
		meta = append(meta, "retry_delay="+quota.RetryDelay.Round(time.Millisecond).String())
	}
	if quota.Model != "" {
		meta = append(meta, "upstream_model="+quota.Model)
	}
	label := quota.Reason
	if label == "" && statusCode == http.StatusTooManyRequests && rpcStatus == "RESOURCE_EXHAUSTED" {
		label = "no_error_info"
	}
	if label == "" && len(meta) == 0 {
		return rpcStatus, ""
	}
	if label == "" {
		return rpcStatus, strings.Join(meta, ", ")
	}
	if len(meta) == 0 {
		return rpcStatus, label
	}
	return rpcStatus, fmt.Sprintf("%s (%s)", label, strings.Join(meta, ", "))
}

func antigravitySystemInstructionModeLabel() string {
	if antigravitySystemInstructionAsUserTurn() {
		return "user"
	}
	return "system"
}

func formatAntigravityRateLimitDiagnostics(endpoint string, attempt int, account *auth.Account, requestedModel, effectiveModel string, statusCode int, body []byte, resp *http.Response, decision codex429Decision) string {
	if account == nil || !account.IsAntigravityAPI() || (statusCode != http.StatusTooManyRequests && statusCode != http.StatusServiceUnavailable) {
		return ""
	}
	quota, parsed := parseAntigravityQuotaError(statusCode, body)
	rpcStatus := quota.RPCStatus
	if rpcStatus == "" {
		rpcStatus = "-"
	}
	reason := strings.TrimSpace(quota.Reason)
	if reason == "" {
		reason = "none"
	}
	kind := string(quota.Kind)
	if !parsed || kind == "" {
		kind = "unstructured"
	}
	retryDelay := "-"
	if quota.HasRetryDelay {
		retryDelay = quota.RetryDelay.Round(time.Millisecond).String()
	}
	retryAfter := "-"
	if resp != nil {
		if header := strings.TrimSpace(resp.Header.Get("Retry-After")); header != "" {
			retryAfter = header
		}
	}
	upstreamModel := strings.TrimSpace(quota.Model)
	if upstreamModel == "" {
		upstreamModel = "-"
	}
	wireModel := ""
	if wire, resolved := antigravityResolvePublicModelForAccount(account, effectiveModel); resolved {
		wireModel = strings.TrimSpace(wire)
	}
	if wireModel == "" {
		wireModel = strings.TrimSpace(antigravityGeminiResolvedModel(effectiveModel, nil))
	}
	if wireModel == "" {
		wireModel = "-"
	}
	cooldownScope := string(decision.Scope)
	if cooldownScope == "" {
		cooldownScope = "none"
	}
	cooldownReason := strings.TrimSpace(decision.Reason)
	if cooldownReason == "" {
		cooldownReason = "-"
	}
	cooldownText := "-"
	if decision.Cooldown > 0 {
		if decision.Cooldown < time.Second {
			cooldownText = decision.Cooldown.Round(time.Millisecond).String()
		} else {
			cooldownText = decision.Cooldown.Round(time.Second).String()
		}
	}
	line := fmt.Sprintf(
		"[antigravity] upstream %d (attempt=%d endpoint=%s account=%d model=%s effective_model=%s wire_model=%s rpc_status=%s reason=%s kind=%s retry_delay=%s retry_after=%s upstream_model=%s cooldown_scope=%s cooldown_reason=%s cooldown=%s sys_mode=%s)",
		statusCode,
		attempt,
		firstNonEmptyString(strings.TrimSpace(endpoint), "-"),
		account.ID(),
		firstNonEmptyString(strings.TrimSpace(requestedModel), "-"),
		firstNonEmptyString(strings.TrimSpace(effectiveModel), "-"),
		wireModel,
		rpcStatus,
		reason,
		kind,
		retryDelay,
		retryAfter,
		upstreamModel,
		cooldownScope,
		cooldownReason,
		cooldownText,
		antigravitySystemInstructionModeLabel(),
	)
	return security.SanitizeLog(line)
}

func logAntigravityRateLimitDiagnostics(endpoint string, attempt int, account *auth.Account, requestedModel, effectiveModel string, statusCode int, body []byte, resp *http.Response, decision codex429Decision) {
	if line := formatAntigravityRateLimitDiagnostics(endpoint, attempt, account, requestedModel, effectiveModel, statusCode, body, resp, decision); line != "" {
		log.Print(line)
	}
}
