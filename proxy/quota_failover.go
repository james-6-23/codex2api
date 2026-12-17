package proxy

import (
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/codex2api/api"
	"github.com/codex2api/auth"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// transientContinuationHoldThreshold 是粘性续聊账号处于极短瞬时限流时原地等待的阈值：
// 剩余冻结时间不超过该值且账号未被本次请求硬排除时，不主动解除亲和换号，交由调度器
// 等待短时恢复以保留 prompt cache；超过该阈值则按可迁移性进入切号或返回 429 + Retry-After。
const transientContinuationHoldThreshold = 5 * time.Second

// quotaFailoverTransientHoldThreshold 允许测试在短时间尺度内验证原地等待与切号分界。
var quotaFailoverTransientHoldThreshold = transientContinuationHoldThreshold

// continuationAccountBlock 描述粘性续聊账号的限额/限流阻塞状态，区分短时瞬时限流与长周期额度耗尽。
type continuationAccountBlock struct {
	account       *auth.Account
	transientOnly bool
	retryAfter    time.Duration
}

// shouldHoldForTransientRecovery 判定是否应原地等待当前瞬时限流账号恢复而不是立即解除亲和。
func (b continuationAccountBlock) shouldHoldForTransientRecovery(excluded map[int64]bool) bool {
	if b.account == nil || !b.transientOnly {
		return false
	}
	if excluded != nil && excluded[b.account.ID()] {
		return false
	}
	threshold := quotaFailoverTransientHoldThreshold
	return threshold > 0 && b.retryAfter > 0 && b.retryAfter <= threshold
}

// quotaFailoverReplayOptions 控制限额切号重放校验的可移植边界。
type quotaFailoverReplayOptions struct {
	// allowEncryptedCompaction 允许在已验证同兼容域约束的前提下迁移加密 compaction 状态。
	allowEncryptedCompaction bool
}

// compactionDomainPortableAcrossAccounts 判定加密 compaction 兼容域是否支持同域跨账号切换。
// 原生 Codex OAuth（codex:openai）和同上游 URL 的 Responses 中转（responses:<url>）允许同域切换；
// Grok（grok:account:<id>）为单账号隔离域，不可跨账号迁移。
func compactionDomainPortableAcrossAccounts(domain string) bool {
	domain = strings.TrimSpace(domain)
	return domain != "" && !strings.HasPrefix(domain, "grok:account:")
}

// quotaFailoverCompactionDomain 计算限额切号时加密 compaction 的有效兼容域与可移植性。
// 优先采用 provenance 解析结果；若缓存过期未命中则回退到原绑定账号自身兼容域，防止切号后跨域。
func quotaFailoverCompactionDomain(limited *auth.Account, affinity compactionAffinityResolution) (string, bool) {
	accountDomain := accountCompactionDomain(limited)
	domain := accountDomain
	if affinity.Known {
		domain = strings.TrimSpace(affinity.CompatibilityDomain)
		if accountDomain != "" && domain != "" && domain != accountDomain {
			return "", false
		}
	}
	return domain, compactionDomainPortableAcrossAccounts(domain)
}

// quotaFailoverShouldReturnRateLimit 决定拒绝切号时应返回 429 限流语义而非 409 previous_response_not_found：
// 1) 客户端本身未传 previous_response_id（全量输入）时，绝不伪造 previous_response_not_found；
// 2) 原账号仅处于短时瞬时限流（transientOnly）时，原上下文并未失效，应返回 429 + Retry-After；
// 仅当客户端显式传了 previous_response_id、原账号为真实长周期限额耗尽且非 503 后端故障时，才返回 409。
func quotaFailoverShouldReturnRateLimit(rawBody []byte, block continuationAccountBlock, contextErr *api.APIError) bool {
	if block.account == nil {
		return false
	}
	if contextErr != nil && contextErr.Code == api.ErrCodeServiceUnavailable {
		return false
	}
	hasPrevious := strings.TrimSpace(gjson.GetBytes(rawBody, "previous_response_id").String()) != ""
	return !hasPrevious || block.transientOnly
}

func quotaFailoverRateLimitError(block continuationAccountBlock) (usageLimitedPoolMessage, *api.APIError) {
	summary := auth.UsageLimitedCandidateSummary{
		Found:         true,
		TransientOnly: block.transientOnly,
		RetryAfter:    block.retryAfter,
	}
	msg := usageLimitedPoolMessages(summary)
	return msg, api.NewAPIError(api.ErrCodeRateLimitReached, msg.Chinese, api.ErrorTypeRateLimit)
}

func sendQuotaFailoverHTTPRejection(c *gin.Context, isStream bool, rawBody []byte, block continuationAccountBlock, contextErr *api.APIError) {
	if !claimContinuousRetryTerminal(c, continuousRetryProtocolResponses) {
		return
	}
	if quotaFailoverShouldReturnRateLimit(rawBody, block, contextErr) {
		msg, _ := quotaFailoverRateLimitError(block)
		if isStream && writeCommittedResponsesRetryError(c, msg.English) {
			return
		}
		if msg.RetryAfterSeconds > 0 {
			c.Header("Retry-After", strconv.Itoa(msg.RetryAfterSeconds))
		}
		SendAPIKeyLimitError(c, http.StatusTooManyRequests, msg.Chinese)
		return
	}
	if isStream && writeCommittedResponsesRetryError(c, contextErr.Message) {
		return
	}
	api.SendError(c, contextErr)
}

func writeQuotaFailoverWSRejection(c *gin.Context, conn *websocket.Conn, rawBody []byte, block continuationAccountBlock, contextErr *api.APIError) error {
	if quotaFailoverShouldReturnRateLimit(rawBody, block, contextErr) {
		_, rateLimitErr := quotaFailoverRateLimitError(block)
		if !claimContinuousRetrySuccessContext(c.Request.Context()) {
			return errResponsesWSClientGone
		}
		return writeResponsesWSErrorForContext(c, conn, rateLimitErr)
	}
	return writeResponsesWSRecoveryErrorForContext(c, conn, nativeResponsesWSContextError(contextErr))
}

// logQuotaFailoverRejected records why an exhausted or throttled account's continuation
// could not move to another account, together with the response code actually emitted
// to the caller (429 rate_limit_reached vs 409 previous_response_not_found).
func logQuotaFailoverRejected(c *gin.Context, transport string, block continuationAccountBlock, attempt int, rawBody []byte, apiErr *api.APIError) {
	if apiErr == nil || block.account == nil {
		return
	}
	reason := ""
	if detail, ok := apiErr.Details.(api.ErrorDetail); ok {
		reason = detail.Message
	}
	responseCode := apiErr.Code
	if quotaFailoverShouldReturnRateLimit(rawBody, block, apiErr) {
		responseCode = api.ErrCodeRateLimitReached
	}
	input := gjson.GetBytes(rawBody, "input")
	inputKind := "array"
	switch {
	case !input.Exists():
		inputKind = "missing"
	case input.Type == gjson.String:
		inputKind = "string"
	case !input.IsArray():
		inputKind = "other"
	}
	var items, reasoningEncrypted, compactionEncrypted, otherEncrypted, references, calls, outputs int
	if input.IsArray() {
		input.ForEach(func(_, item gjson.Result) bool {
			items++
			itemType := item.Get("type").String()
			switch {
			case itemType == "item_reference":
				references++
			case item.Get("encrypted_content").String() != "":
				switch {
				case itemType == "reasoning":
					reasoningEncrypted++
				case isEncryptedCompactionItemType(itemType):
					compactionEncrypted++
				default:
					otherEncrypted++
				}
			}
			if _, call, output := responseContextPairType(itemType); call {
				calls++
			} else if output {
				outputs++
			}
			return true
		})
	}
	log.Printf("[quota-failover] rejected transport=%s code=%s response_code=%s reason=%s transient=%t account=%d attempt=%d api_key_id=%d previous_response_id=%t input=%s items=%d reasoning_encrypted=%d compaction_encrypted=%d other_encrypted=%d item_references=%d tool_calls=%d tool_outputs=%d",
		transport, apiErr.Code, responseCode, reason, block.transientOnly, block.account.ID(), attempt, requestAPIKeyID(c),
		strings.TrimSpace(gjson.GetBytes(rawBody, "previous_response_id").String()) != "",
		inputKind, items, reasoningEncrypted, compactionEncrypted, otherEncrypted, references, calls, outputs)
}

// A turn token is an affinity hint when its context can be replayed. It must
// not pin a complete request to an account that can no longer serve it. Keep
// the existing WHAM continuation exception: a local 100% observation alone
// does not prove that the upstream will reject an already active turn. A
// configured auto-pause threshold has no such exception: the scheduler never
// selects that account, so a pinned continuation would only wait it out.
func (h *Handler) quotaBlockedContinuationAccount(accountID int64) *auth.Account {
	if h == nil || h.store == nil || accountID == 0 {
		return nil
	}
	account := h.store.FindByID(accountID)
	if account == nil {
		return nil
	}
	if account.QuotaAutoPaused() {
		return account
	}
	if !account.FreshDispatchUsageLimited() || account.UsageLimitContinuationEligible() {
		return nil
	}
	return account
}

// quotaBlockedContinuationAccountState 识别被限额或瞬时限流阻塞的粘性续聊账号，
// 并在其仅处于 MarkTransientRateLimited 短时冻结时附带 transientOnly 与剩余等待时长。
func (h *Handler) quotaBlockedContinuationAccountState(accountID int64) continuationAccountBlock {
	account := h.quotaBlockedContinuationAccount(accountID)
	if account == nil {
		return continuationAccountBlock{}
	}
	if account.QuotaAutoPaused() {
		return continuationAccountBlock{account: account}
	}
	if remaining, ok := account.TransientRateLimitRemaining(time.Now()); ok {
		return continuationAccountBlock{
			account:       account,
			transientOnly: true,
			retryAfter:    remaining,
		}
	}
	return continuationAccountBlock{account: account}
}

// quotaFailoverHasCandidate reports whether a just-released quota continuation
// can still be served by the ordinary pool. Without one, callers report quota
// exhaustion at once instead of waiting out the account selection budget.
// Saturated accounts still count as candidates, so a full pool keeps waiting.
func (h *Handler) quotaFailoverHasCandidate(affinityKey string, apiKeyID int64, exclude map[int64]bool, filter auth.AccountFilter, policy auth.DispatchPolicy) bool {
	return h.store.HasDispatchCandidate(affinityKey, apiKeyID, exclude, filter, false, policy)
}

// quotaFailoverOpaqueItem reports input state that cannot move to another
// account under strict defaults. See quotaFailoverOpaqueItemWithOptions for
// same-domain encrypted compaction admission.
func quotaFailoverOpaqueItem(item gjson.Result) bool {
	return quotaFailoverOpaqueItemWithOptions(item, quotaFailoverReplayOptions{})
}

// quotaFailoverOpaqueItemWithOptions reports input state that cannot move to
// another account. Encrypted reasoning is always portable (the replacement
// account's invalid_encrypted_content rejection strips it and retries once).
// Encrypted compaction is portable only when opts.allowEncryptedCompaction is
// enabled for a shared compatibility domain enforced by compactionDomainFilter.
// Item references and unknown encrypted items always fail.
func quotaFailoverOpaqueItemWithOptions(item gjson.Result, opts quotaFailoverReplayOptions) bool {
	itemType := item.Get("type").String()
	if itemType == "item_reference" {
		return true
	}
	if item.Get("encrypted_content").String() == "" {
		return false
	}
	if itemType == "reasoning" {
		return false
	}
	if opts.allowEncryptedCompaction && isEncryptedCompactionItemType(itemType) {
		return false
	}
	return true
}

// quotaFailoverEncryptedReasoning counts the reasoning items a failover
// carries to the replacement account, which may strip them on rejection.
func quotaFailoverEncryptedReasoning(body []byte) int {
	count := 0
	gjson.GetBytes(body, "input").ForEach(func(_, item gjson.Result) bool {
		if item.Get("type").String() == "reasoning" && item.Get("encrypted_content").String() != "" {
			count++
		}
		return true
	})
	return count
}

// quotaFailoverEncryptedCompaction counts encrypted compaction items carried
// across a same-domain failover.
func quotaFailoverEncryptedCompaction(body []byte) int {
	count := 0
	gjson.GetBytes(body, "input").ForEach(func(_, item gjson.Result) bool {
		if isEncryptedCompactionItemType(item.Get("type").String()) && item.Get("encrypted_content").String() != "" {
			count++
		}
		return true
	})
	return count
}

// Validate without filtering, truncating or decoding opaque state. In
// particular, a tool output alone is not a complete conversation, and neither
// an item reference nor non-portable encrypted history may silently disappear on failover.
func responsesQuotaOpaqueInput(body []byte) bool {
	return responsesQuotaOpaqueInputWithOptions(body, quotaFailoverReplayOptions{})
}

func responsesQuotaOpaqueInputWithOptions(body []byte, opts quotaFailoverReplayOptions) bool {
	opaque := false
	gjson.GetBytes(body, "input").ForEach(func(_, item gjson.Result) bool {
		opaque = quotaFailoverOpaqueItemWithOptions(item, opts)
		return !opaque
	})
	return opaque
}

func responsesQuotaReplayError(body []byte) *api.APIError {
	return responsesQuotaReplayErrorWithOptions(body, quotaFailoverReplayOptions{})
}

func responsesQuotaReplayErrorWithOptions(body []byte, opts quotaFailoverReplayOptions) *api.APIError {
	if strings.TrimSpace(gjson.GetBytes(body, "previous_response_id").String()) != "" {
		return responsesWSContextUnavailable(http.StatusConflict, "quota_failover_context_missing")
	}
	input := gjson.GetBytes(body, "input")
	if input.Type == gjson.String {
		return nil
	}
	if !input.IsArray() {
		return responsesWSContextUnavailable(http.StatusConflict, "quota_failover_context_missing")
	}
	calls := make(map[string]bool)
	var reason string
	input.ForEach(func(_, item gjson.Result) bool {
		if !item.IsObject() || quotaFailoverOpaqueItemWithOptions(item, opts) {
			reason = "quota_failover_nonportable_context"
			return false
		}
		kind, call, output := responseContextPairType(item.Get("type").String())
		if call || output {
			id := item.Get("call_id").String()
			key := kind + ":" + id
			if id == "" || (output && !calls[key]) {
				reason = "quota_failover_incomplete_tool_context"
				return false
			}
			if call {
				calls[key] = true
			}
		}
		return true
	})
	if reason != "" {
		return responsesWSContextUnavailable(http.StatusConflict, reason)
	}
	return nil
}

// Keep provider-native fields from rawBody, replacing only reconstructed
// lineage and account-bound continuation metadata. The request's ordinary
// model/group/scope filters still govern selection of the replacement account.
func responsesQuotaReplayBody(rawBody, replayBody []byte) ([]byte, *api.APIError) {
	return responsesQuotaReplayBodyWithOptions(rawBody, replayBody, quotaFailoverReplayOptions{})
}

func responsesQuotaReplayBodyWithOptions(rawBody, replayBody []byte, opts quotaFailoverReplayOptions) ([]byte, *api.APIError) {
	// Compatibility preparation can repair orphan tool outputs or omit opaque
	// reasoning. Check the client's complete input before those rewrites too.
	if responsesQuotaOpaqueInputWithOptions(rawBody, opts) {
		return nil, responsesWSContextUnavailable(http.StatusConflict, "quota_failover_nonportable_context")
	}
	hasPrevious := strings.TrimSpace(gjson.GetBytes(rawBody, "previous_response_id").String()) != ""
	if !hasPrevious {
		if err := responsesQuotaReplayErrorWithOptions(rawBody, opts); err != nil {
			return nil, err
		}
	}
	if err := responsesQuotaReplayErrorWithOptions(replayBody, opts); err != nil {
		return nil, err
	}
	// Complete requests already contain their input. Preserve native provider
	// fields and avoid an extra full-body copy for a large Desktop request.
	body := rawBody
	var err error
	if hasPrevious {
		body, err = sjson.SetRawBytes(body, "input", []byte(gjson.GetBytes(replayBody, "input").Raw))
	}
	if err == nil {
		body, err = sjson.DeleteBytes(body, "previous_response_id")
	}
	if err == nil {
		body, err = sjson.DeleteBytes(body, "client_metadata.x-codex-turn-state")
	}
	if err != nil {
		return nil, responsesWSContextUnavailable(http.StatusConflict, "invalid_context")
	}
	return body, nil
}

func responsesWSQuotaReplayBody(rawBody, body []byte, source *responsesWSReplaySource) ([]byte, []byte, *api.APIError) {
	return responsesWSQuotaReplayBodyWithOptions(rawBody, body, source, quotaFailoverReplayOptions{})
}

func responsesWSQuotaReplayBodyWithOptions(rawBody, body []byte, source *responsesWSReplaySource, opts quotaFailoverReplayOptions) ([]byte, []byte, *api.APIError) {
	// The existing replay normalizer may omit unsupported input items. Inspect
	// opaque client items before reconstruction so none can disappear first.
	if responsesQuotaOpaqueInputWithOptions(rawBody, opts) {
		return nil, nil, responsesWSContextUnavailable(http.StatusConflict, "quota_failover_nonportable_context")
	}
	replayBody := body
	if strings.TrimSpace(gjson.GetBytes(body, "previous_response_id").String()) != "" {
		// Quota failover never uses CODEX_WS_CONTINUATION_FAIL_OPEN. Recover the
		// whole lineage before unbinding, including owner and size checks.
		input := source.Input()
		if source.err != nil {
			return nil, nil, source.err
		}
		var err error
		replayBody, err = sjson.SetRawBytes(body, "input", []byte(input))
		if err == nil {
			replayBody, err = sjson.DeleteBytes(replayBody, "previous_response_id")
		}
		if err != nil {
			return nil, nil, responsesWSContextUnavailable(http.StatusConflict, "invalid_context")
		}
	}
	raw, apiErr := responsesQuotaReplayBodyWithOptions(rawBody, replayBody, opts)
	if apiErr != nil {
		return nil, nil, apiErr
	}
	prepared, apiErr := responsesQuotaReplayBodyWithOptions(replayBody, replayBody, opts)
	return raw, prepared, apiErr
}
