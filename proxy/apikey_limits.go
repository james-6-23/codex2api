// Package proxy: API Key 级别的细粒度限流与配额校验。
//
// 入口:enforceAPIKeyLimits()。在请求鉴权后、转发上游前调用。失败返回 (httpStatus, message),
// handler 直接以该响应短路;成功则返回 (0, "")。
//
// 7 类限制:
//   - ModelAllow / ModelDeny: O(1) string set,本机内存即可,无副作用。
//   - RPM:  滑动 60s 内请求数，DB 聚合 + Redis/Memory 60s 缓存。
//   - RPD:  滑动 24h 内请求数，同上。
//   - CostLimit5h / CostLimit7d:    滑动 5h / 固定 7d 周期内 user_billed 累计。缓存 + DB 聚合兜底。
//   - TokenLimit5h / TokenLimit7d:  同 cost,聚合 total_tokens。
//     7d 缓存到周期边界失效,不会把上个周期的用量带入新周期。
//   - CostLimitDaily / TokenLimitDaily: 自然日(本地时区)累计,零点清零。缓存 key 带日期戳,
//     午夜自动失效,不会把前一天的用量泄漏进新的一天。
//
// Redis 失效或不存在时一律退到 DB 聚合 + 1 分钟缓存,保证可用性优先。
package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/codex2api/api"
	"github.com/codex2api/auth"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
)

const (
	apiKeyLimitsCacheNamespace = "api-key-limits"
	apiKeyLimitsCacheTTL       = 60 * time.Second
	apiKeyRPMWindow            = time.Minute
	apiKeyRPDWindow            = 24 * time.Hour
	apiKey5hWindow             = 5 * time.Hour
	apiKey7dWindow             = 7 * 24 * time.Hour
	apiKey30dWindow            = 30 * 24 * time.Hour
)

// apiKeyRowFromContext 从 gin context 中取出鉴权时已存的 APIKeyRow。
// 若不存在(例如内部调用未经鉴权路径),返回 nil。
func apiKeyRowFromContext(c *gin.Context) *database.APIKeyRow {
	if c == nil {
		return nil
	}
	v, ok := c.Get(contextAPIKeyRow)
	if !ok || v == nil {
		return nil
	}
	row, _ := v.(*database.APIKeyRow)
	return row
}

// APIKeyRowFromContext returns the API key metadata stored by the /v1 auth middleware.
func APIKeyRowFromContext(c *gin.Context) *database.APIKeyRow {
	return apiKeyRowFromContext(c)
}

// payloadRuleIdentity 从鉴权 context 构造 payload 规则身份（供 api_key_*/group_* 匹配门与
// service_tier 记账重算共用）。无鉴权身份时返回 nil（带身份门的规则将 fail-closed 不命中）。
func (h *Handler) payloadRuleIdentity(c *gin.Context) *PayloadRuleIdentity {
	row := apiKeyRowFromContext(c)
	if row == nil {
		return nil
	}
	id := &PayloadRuleIdentity{APIKeyID: row.ID, APIKeyName: strings.TrimSpace(row.Name)}
	if h != nil && h.store != nil {
		// 用 store 侧的允许组（组删除后会刷新，是权威源），再解析组名。
		id.GroupIDs = h.store.GetAPIKeyAllowedGroups(row.ID)
		id.GroupNames = h.store.ResolveGroupNames(id.GroupIDs)
	}
	return id
}

// EnforceAPIKeyLimits checks API key scoped model and rate/cost limits.
func (h *Handler) EnforceAPIKeyLimits(c *gin.Context, model string) (int, string) {
	return h.enforceAPIKeyLimitsChecks(c, model, true)
}

// EnforceAPIKeyLimitsForRequests performs the normal API-key checks and also
// verifies that a batched request cannot cross the RPM/RPD boundary by issuing
// multiple upstream calls after a single admission check.
//
// It deliberately does not reserve the batch here: every generated image is an
// upstream request that re-enters the standard Images handler and reserves one
// RPM/RPD slot there. Reserving the batch here as well would charge 2N.
func (h *Handler) EnforceAPIKeyLimitsForRequests(c *gin.Context, model string, requests int) (int, string) {
	if requests < 1 {
		requests = 1
	}
	row := apiKeyRowFromContext(c)
	if row != nil && row.ID > 0 && requests > 1 {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		if row.Limits.RPM > 0 {
			count, err := h.apiKeyWindowRequests(ctx, row.ID, "rpm", apiKeyRPMWindow)
			if err == nil && apiKeyBatchWouldExceed(count, row.Limits.RPM, requests) {
				return http.StatusTooManyRequests,
					fmt.Sprintf("API key rate limit exceeded: batch of %d would exceed %d requests per minute", requests, row.Limits.RPM)
			}
		}
		if row.Limits.RPD > 0 {
			count, err := h.apiKeyWindowRequests(ctx, row.ID, "rpd", apiKeyRPDWindow)
			if err == nil && apiKeyBatchWouldExceed(count, row.Limits.RPD, requests) {
				return http.StatusTooManyRequests,
					fmt.Sprintf("API key rate limit exceeded: batch of %d would exceed %d requests per day", requests, row.Limits.RPD)
			}
		}
	}
	return h.enforceAPIKeyLimitsChecks(c, model, false)
}

func apiKeyBatchWouldExceed(current int64, limit, requests int) bool {
	return limit > 0 && requests > 0 && current+int64(requests) > int64(limit)
}

// enforceAPIKeyLimits 检查 API Key 的所有限制条件。
// 命中限制时返回 (status, errorMessage),handler 应立即以该响应短路;
// 全部通过返回 (0, "")。
//
// model 参数用于模型白/黑名单判定,传空字符串表示跳过模型校验。
//
// 返回 status:
//   - http.StatusForbidden (403): 模型不在白名单 / 在黑名单
//   - http.StatusTooManyRequests (429): rpm/rpd/cost/token 任一窗口超额
func (h *Handler) enforceAPIKeyLimits(c *gin.Context, model string) (int, string) {
	return h.enforceAPIKeyLimitsChecks(c, model, true)
}

// enforceAPIKeyLimitsChecks 执行全部限额检查；reserve 为 false 时跳过进程内
// RPM/RPD 计数，供批量入队复用（实际执行时由每个上游调用另行预留）。
func (h *Handler) enforceAPIKeyLimitsChecks(c *gin.Context, model string, reserve bool) (int, string) {
	var daybreakStatus int
	var daybreakMessage string
	model, daybreakStatus, daybreakMessage = h.checkDaybreakRequest(c, model)
	if daybreakStatus != 0 {
		return daybreakStatus, daybreakMessage
	}
	h.attachAPIKeyModelRequestQuota(c, false)
	row := apiKeyRowFromContext(c)
	if row == nil {
		return 0, ""
	}
	limits := row.Limits
	if limits.IsZero() {
		return 0, ""
	}

	// 1. 模型白/黑名单 (O(1) 本机校验,无 I/O)
	if model != "" {
		if msg := checkAPIKeyModelWithBase(model, antigravityDynamicRequestBase(c, model), limits); msg != "" {
			return http.StatusForbidden, msg
		}
	}

	// 1b. 生图 block 策略 (本机校验:模型/端点/请求体意图,无 I/O)。
	// strip 策略不在此短路——它在转发前改写请求体（见 stripResponsesImageGenerationCapabilities）。
	if limits.ResolveImageGenerationPolicy() == database.ImageGenerationPolicyBlock {
		if msg := checkAPIKeyImageGeneration(c, model); msg != "" {
			return http.StatusForbidden, msg
		}
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()

	var dayStart time.Time
	if limits.CostLimitDaily > 0 || limits.TokenLimitDaily > 0 {
		dayStart = database.StartOfDay(time.Now())
	}
	ctx = h.withAPIKeyLimitBatch(ctx, row, dayStart)
	// 2. RPM
	if limits.RPM > 0 {
		count, err := h.apiKeyWindowRequests(ctx, row.ID, "rpm", apiKeyRPMWindow)
		if err == nil && count >= int64(limits.RPM) {
			return http.StatusTooManyRequests,
				fmt.Sprintf("API key rate limit exceeded: %d requests per minute", limits.RPM)
		}
	}

	// 3. RPD
	if limits.RPD > 0 {
		count, err := h.apiKeyWindowRequests(ctx, row.ID, "rpd", apiKeyRPDWindow)
		if err == nil && count >= int64(limits.RPD) {
			return http.StatusTooManyRequests,
				fmt.Sprintf("API key rate limit exceeded: %d requests per day", limits.RPD)
		}
	}

	// 4. 自然日 cost / token (issue #460)。固定窗口:服务器本地时区零点清零,
	// 到点全额恢复,报错文案带重置时刻。
	if limits.CostLimitDaily > 0 || limits.TokenLimitDaily > 0 {
		usage, err := h.apiKeyDailyUsage(ctx, row.ID, dayStart)
		if err == nil && usage != nil {
			resetAt := dayStart.AddDate(0, 0, 1).Format(time.RFC3339)
			if limits.CostLimitDaily > 0 && usage.UserBilled >= limits.CostLimitDaily {
				return http.StatusTooManyRequests,
					fmt.Sprintf("API key daily cost limit exceeded: $%.2f / $%.2f today (resets at %s)",
						usage.UserBilled, limits.CostLimitDaily, resetAt)
			}
			if limits.TokenLimitDaily > 0 && usage.Tokens >= limits.TokenLimitDaily {
				return http.StatusTooManyRequests,
					fmt.Sprintf("API key daily token limit exceeded: %d / %d today (resets at %s)",
						usage.Tokens, limits.TokenLimitDaily, resetAt)
			}
		}
	}

	// 5. cost / token 5h & 7d
	if limits.CostLimit5h > 0 || limits.TokenLimit5h > 0 {
		usage, err := h.apiKeyWindowUsage(ctx, row.ID, "5h", apiKey5hWindow)
		if err == nil && usage != nil {
			if limits.CostLimit5h > 0 && usage.UserBilled >= limits.CostLimit5h {
				return http.StatusTooManyRequests,
					fmt.Sprintf("API key cost limit exceeded: $%.2f / $%.2f in last 5h",
						usage.UserBilled, limits.CostLimit5h)
			}
			if limits.TokenLimit5h > 0 && usage.Tokens >= limits.TokenLimit5h {
				return http.StatusTooManyRequests,
					fmt.Sprintf("API key token limit exceeded: %d / %d in last 5h",
						usage.Tokens, limits.TokenLimit5h)
			}
		}
	}
	if limits.CostLimit7d > 0 || limits.TokenLimit7d > 0 {
		usage, err := h.apiKeyWindowUsage(ctx, row.ID, "7d", apiKey7dWindow)
		if err == nil && usage != nil {
			resetHint := ""
			if usage.WindowEnd != nil {
				resetHint = " (resets at " + usage.WindowEnd.Format(time.RFC3339) + ")"
			}
			if limits.CostLimit7d > 0 && usage.UserBilled >= limits.CostLimit7d {
				return http.StatusTooManyRequests,
					fmt.Sprintf("API key cost limit exceeded: $%.2f / $%.2f in current 7d period%s",
						usage.UserBilled, limits.CostLimit7d, resetHint)
			}
			if limits.TokenLimit7d > 0 && usage.Tokens >= limits.TokenLimit7d {
				return http.StatusTooManyRequests,
					fmt.Sprintf("API key token limit exceeded: %d / %d in current 7d period%s",
						usage.Tokens, limits.TokenLimit7d, resetHint)
			}
		}
	}
	if limits.CostLimit30d > 0 || limits.TokenLimit30d > 0 {
		usage, err := h.apiKeyWindowUsage(ctx, row.ID, "30d", apiKey30dWindow)
		if err == nil && usage != nil {
			cost := usage.QuotaCost()
			if limits.CostLimit30d > 0 && cost >= limits.CostLimit30d {
				return http.StatusTooManyRequests,
					fmt.Sprintf("API key cost limit exceeded: $%.2f / $%.2f in last 30d",
						cost, limits.CostLimit30d)
			}
			if limits.TokenLimit30d > 0 && usage.Tokens >= limits.TokenLimit30d {
				return http.StatusTooManyRequests,
					fmt.Sprintf("API key token limit exceeded: %d / %d in last 30d",
						usage.Tokens, limits.TokenLimit30d)
			}
		}
	}

	// 6. 分组 / 账号维度预算 (issue #439)。reject 类超额在此短路;skip 类挂到
	// gin context 上，由各 handler 的账号过滤链剔除对应候选。
	if len(limits.ScopeLimits) > 0 {
		gate, rejectMsg := h.evaluateAPIKeyScopeBudgets(ctx, row)
		if rejectMsg != "" {
			return http.StatusTooManyRequests, rejectMsg
		}
		if gate != nil {
			c.Set(contextScopeBudgetGate, gate)
		}
	}

	// 7. 进程内准入计数。数据库聚合 + 60s 缓存读到的是同一份旧值，无法约束
	// 缓存窗口内的并发突发；这里按实际请求数原子递增后再放行。
	if reserve {
		if allowed, reason := h.admissionLimiter().allow(row.ID, limits.RPM, limits.RPD, 1, time.Now()); !allowed {
			if reason == "capacity" {
				return http.StatusServiceUnavailable, "API key admission capacity exhausted; retry later"
			}
			if reason == "rpd" {
				return http.StatusTooManyRequests,
					fmt.Sprintf("API key rate limit exceeded: %d requests per day", limits.RPD)
			}
			return http.StatusTooManyRequests,
				fmt.Sprintf("API key rate limit exceeded: %d requests per minute", limits.RPM)
		}
	}

	return 0, ""
}

// apiKeyImageGenerationPolicy 返回当前请求所属 API Key 的图片工具策略。
// 无鉴权身份（内部路径）时返回 allow，不改写请求。
func apiKeyImageGenerationPolicy(c *gin.Context) string {
	row := apiKeyRowFromContext(c)
	if row == nil {
		return database.ImageGenerationPolicyAllow
	}
	return row.Limits.ResolveImageGenerationPolicy()
}

// applyImageGenerationStripPolicy 在 strip 策略下剥离请求体里的图片工具能力声明，
// 把请求当作普通文本请求继续转发（issue #411）。应在请求体准备完成（含网关自动注入
// 图片工具/桥接 instructions）之后调用，从而一并清理网关注入的能力声明。非 strip 策略
// 原样返回。
func applyImageGenerationStripPolicy(c *gin.Context, body []byte) []byte {
	if apiKeyImageGenerationPolicy(c) != database.ImageGenerationPolicyStrip {
		return body
	}
	return stripResponsesImageGenerationCapabilities(body)
}

// SendAPIKeyLimitError writes a standard /v1 API key limit error response.
// usageLimitedPoolMessage is the downstream-facing text for a pool that has
// candidates but all of them are rate-limited.
type usageLimitedPoolMessage struct {
	Chinese string
	English string
	// RetryAfterSeconds is non-zero only for a transient throttle; quota
	// exhaustion deliberately carries no hint so downstream fails over.
	RetryAfterSeconds int
}

const (
	usageWindowExhaustedMessageZH = "Codex 账号用量窗口已达上限"
	usageWindowExhaustedMessageEN = "Codex account usage window limit reached"
)

// usageLimitedPoolMessages distinguishes a short account-wide throttle from an
// exhausted usage window so downstream gateways do not fail over or flag the
// upstream on a freeze that clears in seconds.
func usageLimitedPoolMessages(summary auth.UsageLimitedCandidateSummary) usageLimitedPoolMessage {
	if !summary.TransientOnly {
		return usageLimitedPoolMessage{Chinese: usageWindowExhaustedMessageZH, English: usageWindowExhaustedMessageEN}
	}
	seconds := int(math.Ceil(summary.RetryAfter.Seconds()))
	if seconds < 1 {
		seconds = 1
	}
	return usageLimitedPoolMessage{
		Chinese:           fmt.Sprintf("Codex 账号瞬时限流中，请 %d 秒后重试", seconds),
		English:           fmt.Sprintf("Codex accounts are temporarily throttled, retry after %d seconds", seconds),
		RetryAfterSeconds: seconds,
	}
}

func SendAPIKeyLimitError(c *gin.Context, status int, msg string) {
	errType := api.ErrorTypeRateLimit
	errCode := api.ErrCodeRateLimitReached
	if status == http.StatusForbidden {
		errType = api.ErrorTypePermission
		errCode = api.ErrCodeInvalidRequest
	}
	if status == http.StatusBadRequest {
		errType, errCode = api.ErrorTypeInvalidRequest, api.ErrCodeInvalidParameter
	}
	if status == http.StatusServiceUnavailable {
		errType, errCode = api.ErrorTypeServer, api.ErrCodeServiceUnavailable
	}
	api.SendErrorWithStatus(c, api.NewAPIError(errCode, msg, errType), status)
}

// enforceAPIKeyLimitsAndReply 在请求转发前调用,命中限制时已向客户端写入响应并返回 true。
// handler 应在 true 时立即 return,无需再处理。
func (h *Handler) enforceAPIKeyLimitsAndReply(c *gin.Context, model string) bool {
	status, msg := h.enforceAPIKeyLimits(c, model)
	if status == 0 {
		return false
	}
	SendAPIKeyLimitError(c, status, msg)
	return true
}

// checkAPIKeyModel 校验模型是否被允许。
// 白名单非空 → 必须在白名单内;否则黑名单生效,模型不能在黑名单内。
// 大小写不敏感比较。
func checkAPIKeyModel(model string, limits database.APIKeyLimits) string {
	return checkAPIKeyModelWithBase(model, "", limits)
}

func checkAPIKeyModelWithBase(model, base string, limits database.APIKeyLimits) string {
	model = strings.ToLower(strings.TrimSpace(model))
	for _, logical := range antigravityLogicalCompatibilityCatalog {
		for _, variant := range logical.variants {
			if model == logical.id+"-"+variant.level {
				base = logical.id
			}
		}
	}
	if len(limits.ModelAllow) > 0 {
		for _, m := range limits.ModelAllow {
			allowed := strings.ToLower(strings.TrimSpace(m))
			if allowed == model || (base != "" && allowed == base) {
				return ""
			}
		}
		return fmt.Sprintf("Model %q is not allowed for this API key", model)
	}
	for _, m := range limits.ModelDeny {
		denied := strings.ToLower(strings.TrimSpace(m))
		if denied == model || (base != "" && denied == base) {
			return fmt.Sprintf("Model %q is denied for this API key", model)
		}
	}
	return ""
}

// checkAPIKeyImageGeneration 在该 Key 禁用生图时，判断本次请求是否触及生图能力。
// 命中(生图模型 / /v1/images 端点 / 请求体带 image_generation 工具或生图意图)返回错误文案，
// 否则返回 ""。纯本机校验：模型名 + 端点路径 + 客户端原始请求体（自动注入的图片工具在此之后才发生，
// 不会误伤普通文本请求）。
func checkAPIKeyImageGeneration(c *gin.Context, model string) string {
	const msg = "Image generation is disabled for this API key (gpt-image models and the image_generation tool are not permitted)."

	if isImageOnlyModel(strings.TrimSpace(model)) {
		return msg
	}

	if c != nil && c.Request != nil && c.Request.URL != nil {
		path := c.Request.URL.Path
		if strings.Contains(path, "/images/generations") || strings.Contains(path, "/images/edits") {
			return msg
		}
	}

	if body, ok := rawRequestBodyFromContext(c); ok && len(body) > 0 {
		if responsesBodyHasImageGenerationTool(body) || responsesBodyRequestsImageGeneration(body) {
			return msg
		}
	}
	return ""
}

// apiKeyWindowRequests 返回某 API Key 在指定窗口内的请求数。
// 优先读 Redis 缓存,失败回退 DB 聚合并缓存 60s。
func (h *Handler) apiKeyWindowRequests(ctx context.Context, apiKeyID int64, label string, window time.Duration) (int64, error) {
	cacheKey := apiKeyLimitsCacheKey(apiKeyID, "req", label)
	if v, ok := h.readAPIKeyLimitCache(ctx, cacheKey); ok {
		return v.Requests, nil
	}
	usage, err := h.db.GetAPIKeyWindowUsage(ctx, apiKeyID, window)
	if err != nil {
		return 0, err
	}
	h.writeAPIKeyLimitCache(ctx, cacheKey, usage)
	return usage.Requests, nil
}

// apiKeyDailyUsage 返回某 API Key 当天(自 dayStart 起)的累计用量。
// 缓存 key 编入日期戳,跨过午夜后旧缓存自然失效,新的一天从零开始。
func (h *Handler) apiKeyDailyUsage(ctx context.Context, apiKeyID int64, dayStart time.Time) (*database.APIKeyWindowUsage, error) {
	cacheKey := apiKeyLimitsCacheKey(apiKeyID, "usage", "daily:"+dayStart.Format("2006-01-02"))
	if v, ok := h.readAPIKeyLimitCache(ctx, cacheKey); ok {
		return v, nil
	}
	usage, err := h.db.GetAPIKeyUsageSince(ctx, apiKeyID, dayStart)
	if err != nil {
		return nil, err
	}
	h.writeAPIKeyLimitCache(ctx, cacheKey, usage)
	return usage, nil
}

func (h *Handler) apiKeyWindowUsage(ctx context.Context, apiKeyID int64, label string, window time.Duration) (*database.APIKeyWindowUsage, error) {
	cacheKey := apiKeyLimitsCacheKey(apiKeyID, "usage", label)
	if v, ok := h.readAPIKeyLimitCache(ctx, cacheKey); ok {
		// Validate after reading so a request-local batch snapshot cannot retain
		// an exhausted bucket across its boundary. Pre-upgrade 7d cache entries
		// have no WindowEnd and must be refreshed using the fixed-cycle query.
		if window != apiKey7dWindow || (v.WindowEnd != nil && time.Now().Before(*v.WindowEnd)) {
			return v, nil
		}
	}
	usage, err := h.db.GetAPIKeyWindowUsage(ctx, apiKeyID, window)
	if err != nil {
		return nil, err
	}
	h.writeAPIKeyLimitCache(ctx, cacheKey, usage)
	return usage, nil
}

func apiKeyLimitsCacheKey(apiKeyID int64, kind, label string) string {
	return fmt.Sprintf("%d:%s:%s", apiKeyID, kind, label)
}

func (h *Handler) readAPIKeyLimitCache(ctx context.Context, key string) (*database.APIKeyWindowUsage, bool) {
	if h == nil || h.cache == nil {
		return nil, false
	}
	raw := h.apiKeyLimitPayload(ctx, key)
	if len(raw) == 0 {
		return nil, false
	}
	var usage database.APIKeyWindowUsage
	if err := json.Unmarshal(raw, &usage); err != nil {
		return nil, false
	}
	return &usage, true
}

func (h *Handler) writeAPIKeyLimitCache(ctx context.Context, key string, usage *database.APIKeyWindowUsage) {
	if h == nil || h.cache == nil || usage == nil {
		return
	}
	raw, err := json.Marshal(usage)
	if err != nil {
		return
	}
	ttl := apiKeyLimitsCacheTTL
	if usage.WindowEnd != nil {
		ttl = min(ttl, time.Until(*usage.WindowEnd))
		if ttl <= 0 {
			return
		}
	}
	_ = h.cache.SetRuntime(ctx, apiKeyLimitsCacheNamespace, key, raw, ttl)
}
