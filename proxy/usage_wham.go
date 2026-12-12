package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/codex2api/auth"
	"github.com/google/uuid"
)

// WhamUsageURL 是 ChatGPT 后端用量查询端点。
// 该端点返回结构化 JSON（不消耗任何额度），可用于零成本获取账号 5h/7d 用量。
const WhamUsageURL = "https://chatgpt.com/backend-api/wham/usage"

// WhamResetCreditsConsumeURL 是「消耗 1 次主动重置次数、立即重置额度」的端点。
const WhamResetCreditsConsumeURL = "https://chatgpt.com/backend-api/wham/rate-limit-reset-credits/consume"

// WhamResetCreditsURL 列出账号所有「主动重置次数」凭据（含各自的发放/过期时间）。
// 与 wham/usage 一样不消耗任何额度（issue #322：展示每张重置券的有效期明细）。
const WhamResetCreditsURL = "https://chatgpt.com/backend-api/wham/rate-limit-reset-credits"

// whamURLForTest 允许测试替换默认 URL。生产代码不要赋值。
var whamURLForTest = ""

// SetWhamUsageURLForTest 供其他包的测试替换 wham 用量端点 URL，返回恢复函数。
// 生产代码不要调用。
func SetWhamUsageURLForTest(url string) (restore func()) {
	old := whamURLForTest
	whamURLForTest = url
	return func() { whamURLForTest = old }
}

// whamConsumeURLForTest 允许测试替换重置端点 URL。生产代码不要赋值。
var whamConsumeURLForTest = ""

// whamResetCreditsURLForTest 允许测试替换重置券列表端点 URL。生产代码不要赋值。
var whamResetCreditsURLForTest = ""

// WhamUsage 是 /backend-api/wham/usage 的响应结构。
type WhamUsage struct {
	UserID    string `json:"user_id"`
	AccountID string `json:"account_id"`
	Email     string `json:"email"`
	PlanType  string `json:"plan_type"`

	// OpenAI 续费后 JWT 里的 chatgpt_subscription_active_until 不一定会立即随授权刷新，
	// wham/usage 返回的服务端当前订阅到期时间用于同步管理端展示与调度权重。
	SubscriptionExpiresAtRaw          whamTimeRaw `json:"subscription_expires_at,omitempty"`
	SubscriptionActiveUntilRaw        whamTimeRaw `json:"subscription_active_until,omitempty"`
	ChatGPTSubscriptionActiveUntilRaw whamTimeRaw `json:"chatgpt_subscription_active_until,omitempty"`

	RateLimit struct {
		Allowed         bool             `json:"allowed"`
		LimitReached    bool             `json:"limit_reached"`
		PrimaryWindow   *WhamUsageWindow `json:"primary_window"`
		SecondaryWindow *WhamUsageWindow `json:"secondary_window"`
	} `json:"rate_limit"`

	// AdditionalRateLimits 是独立于主 5h/7d 的额外窗口（例如 spark）。
	AdditionalRateLimits    []WhamAdditionalRateLimit `json:"additional_rate_limits,omitempty"`
	AdditionalRateLimitsAlt []WhamAdditionalRateLimit `json:"additionalRateLimits,omitempty"`

	Credits              *WhamCredits              `json:"credits,omitempty"`
	SpendControl         *WhamSpendControl         `json:"spend_control,omitempty"`
	RateLimitReachedType *WhamRateLimitReachedType `json:"rate_limit_reached_type,omitempty"`

	// RateLimitResetCredits 是账号在 OpenAI 官方那边剩余的「主动重置次数」。
	// available_count > 0 时可调用 wham/rate-limit-reset-credits/consume 立即重置额度。
	// applicable_available_count 是当下「可应用」的张数：未触限时上游返回 0
	// （券在有效期内但此刻不生效），触限后才 > 0。
	RateLimitResetCredits *struct {
		AvailableCount           int `json:"available_count"`
		ApplicableAvailableCount int `json:"applicable_available_count"`
	} `json:"rate_limit_reset_credits,omitempty"`
}

type WhamCredits struct {
	HasCredits          bool    `json:"has_credits"`
	Unlimited           bool    `json:"unlimited"`
	OverageLimitReached bool    `json:"overage_limit_reached"`
	Balance             *string `json:"balance"`
	ApproxLocalMessages []int   `json:"approx_local_messages"`
	ApproxCloudMessages []int   `json:"approx_cloud_messages"`
}

type WhamSpendControl struct {
	Reached         bool        `json:"reached"`
	IndividualLimit interface{} `json:"individual_limit"`
}

type WhamRateLimitReachedType struct {
	Type string `json:"type"`
}

type whamTimeRaw string

func (w *whamTimeRaw) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*w = ""
		return nil
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err == nil {
		*w = whamTimeRaw(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(trimmed, &n); err == nil {
		*w = whamTimeRaw(n.String())
		return nil
	}
	return nil
}

func (w *WhamUsage) SubscriptionExpiresAt() time.Time {
	if w == nil {
		return time.Time{}
	}
	for _, raw := range []whamTimeRaw{
		w.SubscriptionExpiresAtRaw,
		w.SubscriptionActiveUntilRaw,
		w.ChatGPTSubscriptionActiveUntilRaw,
	} {
		if t := parseWhamTime(string(raw)); !t.IsZero() {
			return t
		}
	}
	return time.Time{}
}

func parseWhamTime(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t
	}
	if unix, err := strconv.ParseInt(s, 10, 64); err == nil && unix > 0 {
		// 兼容秒级与毫秒级 unix 时间戳。
		if unix > 1_000_000_000_000 {
			return time.UnixMilli(unix)
		}
		return time.Unix(unix, 0)
	}
	return time.Time{}
}

// WhamUsageWindow 是单个限流窗口（primary=5h，secondary=7d）。
type WhamUsageWindow struct {
	UsedPercent        float64 `json:"used_percent"`
	LimitWindowSeconds int64   `json:"limit_window_seconds"`
	ResetAfterSeconds  int64   `json:"reset_after_seconds"`
	ResetAt            int64   `json:"reset_at"`
}

func (w *WhamUsageWindow) UnmarshalJSON(data []byte) error {
	type windowAlias struct {
		UsedPercent           flexibleFloat `json:"used_percent"`
		UsedPercentAlt        flexibleFloat `json:"usedPercent"`
		LimitWindowSeconds    flexibleInt64 `json:"limit_window_seconds"`
		LimitWindowSecondsAlt flexibleInt64 `json:"limitWindowSeconds"`
		ResetAfterSeconds     flexibleInt64 `json:"reset_after_seconds"`
		ResetAfterSecondsAlt  flexibleInt64 `json:"resetAfterSeconds"`
		ResetAt               flexibleInt64 `json:"reset_at"`
		ResetAtAlt            flexibleInt64 `json:"resetAt"`
	}
	var raw windowAlias
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	w.UsedPercent = raw.UsedPercent.or(raw.UsedPercentAlt)
	w.LimitWindowSeconds = raw.LimitWindowSeconds.or(raw.LimitWindowSecondsAlt)
	w.ResetAfterSeconds = raw.ResetAfterSeconds.or(raw.ResetAfterSecondsAlt)
	w.ResetAt = raw.ResetAt.or(raw.ResetAtAlt)
	return nil
}

type flexibleFloat float64

func (f *flexibleFloat) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte(`""`)) {
		*f = 0
		return nil
	}
	var n float64
	if err := json.Unmarshal(trimmed, &n); err == nil {
		*f = flexibleFloat(n)
		return nil
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return err
	}
	parsed, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return err
	}
	*f = flexibleFloat(parsed)
	return nil
}

func (f flexibleFloat) or(alt flexibleFloat) float64 {
	if f != 0 {
		return float64(f)
	}
	return float64(alt)
}

type flexibleInt64 int64

func (n *flexibleInt64) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte(`""`)) {
		*n = 0
		return nil
	}
	var v int64
	if err := json.Unmarshal(trimmed, &v); err == nil {
		*n = flexibleInt64(v)
		return nil
	}
	var f float64
	if err := json.Unmarshal(trimmed, &f); err == nil {
		*n = flexibleInt64(int64(f))
		return nil
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return err
	}
	parsed, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return err
	}
	*n = flexibleInt64(parsed)
	return nil
}

func (n flexibleInt64) or(alt flexibleInt64) int64 {
	if n != 0 {
		return int64(n)
	}
	return int64(alt)
}

// WhamRateLimitInfo 是 WHAM 里一段 primary/secondary 窗口。
type WhamRateLimitInfo struct {
	Allowed            bool             `json:"allowed"`
	LimitReached       bool             `json:"limit_reached"`
	LimitReachedAlt    bool             `json:"limitReached"`
	PrimaryWindow      *WhamUsageWindow `json:"primary_window"`
	PrimaryWindowAlt   *WhamUsageWindow `json:"primaryWindow"`
	SecondaryWindow    *WhamUsageWindow `json:"secondary_window"`
	SecondaryWindowAlt *WhamUsageWindow `json:"secondaryWindow"`
}

func (r *WhamRateLimitInfo) primaryWindow() *WhamUsageWindow {
	if r == nil {
		return nil
	}
	if r.PrimaryWindow != nil {
		return r.PrimaryWindow
	}
	return r.PrimaryWindowAlt
}

// WhamAdditionalRateLimit 是 WHAM additional_rate_limits 里的一条独立额度。
type WhamAdditionalRateLimit struct {
	LimitName      string             `json:"limit_name,omitempty"`
	LimitNameAlt   string             `json:"limitName,omitempty"`
	MeteredFeature string             `json:"metered_feature,omitempty"`
	MeteredAlt     string             `json:"meteredFeature,omitempty"`
	RateLimit      *WhamRateLimitInfo `json:"rate_limit,omitempty"`
	RateLimitAlt   *WhamRateLimitInfo `json:"rateLimit,omitempty"`
}

func (u *WhamUsage) additionalRateLimits() []WhamAdditionalRateLimit {
	if u == nil {
		return nil
	}
	if len(u.AdditionalRateLimits) > 0 {
		return u.AdditionalRateLimits
	}
	return u.AdditionalRateLimitsAlt
}

func (l WhamAdditionalRateLimit) name() string {
	for _, raw := range []string{l.LimitName, l.LimitNameAlt, l.MeteredFeature, l.MeteredAlt} {
		if name := strings.TrimSpace(raw); name != "" {
			return name
		}
	}
	return ""
}

func (l WhamAdditionalRateLimit) primaryWindow() *WhamUsageWindow {
	if window := l.RateLimit.primaryWindow(); window != nil {
		return window
	}
	return l.RateLimitAlt.primaryWindow()
}

func isSparkWhamLimitName(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "" {
		return false
	}
	n = strings.NewReplacer("_", "-", " ", "-").Replace(n)
	return n == "spark" || strings.HasPrefix(n, "spark-") || strings.HasSuffix(n, "-spark") || strings.Contains(n, "-spark-")
}

func pickSparkWhamWindow(limits []WhamAdditionalRateLimit) *WhamUsageWindow {
	for i := range limits {
		if !isSparkWhamLimitName(limits[i].name()) {
			continue
		}
		window := limits[i].primaryWindow()
		if !usableWhamWindow(window) {
			continue
		}
		// 这次只认 spark 的 5h 条；周窗/月窗留给后续，避免误写入独立 5h 快照。
		if window.LimitWindowSeconds == whamWindow7dSeconds || auth.IsMonthlyWindowSeconds(window.LimitWindowSeconds) {
			continue
		}
		return window
	}
	return nil
}

// QueryWhamUsage 调用 /backend-api/wham/usage 获取账号当前用量。
// 该调用不消耗任何 token 额度——比发送最小 /responses 请求更便宜。
func QueryWhamUsage(ctx context.Context, account *auth.Account, proxyURL string) (*WhamUsage, *http.Response, error) {
	url := WhamUsageURL
	if whamURLForTest != "" {
		url = whamURLForTest
	}
	return queryWhamUsageWithURL(ctx, account, proxyURL, url)
}

// whamHTTPClient 是 wham 三个端点共用的 Resin/直连选择：viaResin 时设置
// X-Resin-Account 并复用按账号隔离的 Resin 连接池；否则回退网关同款
// transport（支持 uTLS Chrome 指纹），让 wham 请求与 /responses 走一致的
// TLS 指纹，降低被 Cloudflare 拦截的概率。
//
// 直连分支必须用池化 Client：wham 探针是后台周期任务，每次新建一次性
// uTLS transport 会持续泄漏 HTTP/2 连接与 goroutine（issue #446）。
func whamHTTPClient(req *http.Request, account *auth.Account, resinClient *http.Client, viaResin bool, proxyURL string) *http.Client {
	if viaResin {
		req.Header.Set("X-Resin-Account", ResinAccountID(account))
		return resinClient
	}
	return getCodexMaintenanceClient(account, proxyURL)
}

func queryWhamUsageWithURL(ctx context.Context, account *auth.Account, proxyURL, url string) (*WhamUsage, *http.Response, error) {
	if account == nil {
		return nil, nil, fmt.Errorf("account is nil")
	}
	accessToken := account.GetAccessToken()
	if accessToken == "" {
		return nil, nil, fmt.Errorf("account has no access token")
	}

	finalURL, resinClient, viaResin := resinMaintenanceTarget(account, url)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, finalURL, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("build wham request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	if err := applyCodexMaintenanceHeaders(req, account); err != nil {
		return nil, nil, err
	}
	// 用 EffectiveAccountID:自定义头覆盖了工作区 ID 时,额度必须查覆盖后的空间,
	// 否则进度条/自动暂停/智能配速统计的是与实际流量不同的空间。
	if accountID := account.EffectiveAccountID(); accountID != "" {
		req.Header.Set("chatgpt-account-id", accountID)
	}
	client := whamHTTPClient(req, account, resinClient, viaResin, proxyURL)

	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("wham request: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		// 调用方需要根据状态码触发刷新 / 冷却；返回 resp 让上层处理 body。
		return nil, resp, fmt.Errorf("wham returned status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
	if err != nil {
		return nil, resp, fmt.Errorf("read wham response: %w", err)
	}

	var usage WhamUsage
	if err := json.Unmarshal(body, &usage); err != nil {
		return nil, resp, fmt.Errorf("parse wham response: %w", err)
	}
	return &usage, resp, nil
}

// WhamResetCredit 是 consume 响应里被兑换的重置凭据元数据。
type WhamResetCredit struct {
	ID         string `json:"id,omitempty"`
	ResetType  string `json:"reset_type,omitempty"`
	Status     string `json:"status,omitempty"`
	RedeemedAt string `json:"redeemed_at,omitempty"`
}

// WhamResetCreditItem 是 /wham/rate-limit-reset-credits 列表里的单张重置券。
// reset_type=codex_rate_limits 且 status=available 的即「当前可用」的券。
type WhamResetCreditItem struct {
	ID              string `json:"id"`
	ResetType       string `json:"reset_type"`
	Status          string `json:"status"`
	GrantedAt       string `json:"granted_at"`
	ExpiresAt       string `json:"expires_at"`
	ConsumableUntil string `json:"consumable_until"`
}

// EffectiveConsumableUntil 返回上游声明的实际可消费截止时间。
// 新版接口使用 consumable_until；旧版/兼容响应仍可能只带 expires_at。
func (c WhamResetCreditItem) EffectiveConsumableUntil() string {
	if value := strings.TrimSpace(c.ConsumableUntil); value != "" {
		return value
	}
	return strings.TrimSpace(c.ExpiresAt)
}

// WhamResetCreditsList 是 /wham/rate-limit-reset-credits 的响应结构。
type WhamResetCreditsList struct {
	AvailableCount int                   `json:"available_count"`
	Credits        []WhamResetCreditItem `json:"credits"`
}

// AvailableCodexCredits 返回列表中可用的 codex 限流重置券（reset_type=codex_rate_limits
// 且 status=available 且带过期时间），其余状态（已消耗/已过期/非 codex 类型）一律过滤。
func (l *WhamResetCreditsList) AvailableCodexCredits() []WhamResetCreditItem {
	if l == nil {
		return nil
	}
	out := make([]WhamResetCreditItem, 0, len(l.Credits))
	for _, c := range l.Credits {
		if c.ResetType != "codex_rate_limits" {
			continue
		}
		if c.Status != "available" {
			continue
		}
		if c.EffectiveConsumableUntil() == "" {
			continue
		}
		out = append(out, c)
	}
	return out
}

// QueryWhamResetCredits 调用 /backend-api/wham/rate-limit-reset-credits 获取账号
// 重置券明细（每张的发放/过期时间）。零额度成本，与 QueryWhamUsage 同款请求形态。
// 非 200 时返回 resp（body 未读）供调用方处理。
func QueryWhamResetCredits(ctx context.Context, account *auth.Account, proxyURL string) (*WhamResetCreditsList, *http.Response, error) {
	url := WhamResetCreditsURL
	if whamResetCreditsURLForTest != "" {
		url = whamResetCreditsURLForTest
	}
	return queryWhamResetCreditsWithURL(ctx, account, proxyURL, url)
}

func queryWhamResetCreditsWithURL(ctx context.Context, account *auth.Account, proxyURL, url string) (*WhamResetCreditsList, *http.Response, error) {
	if account == nil {
		return nil, nil, fmt.Errorf("account is nil")
	}
	accessToken := account.GetAccessToken()
	if accessToken == "" {
		return nil, nil, fmt.Errorf("account has no access token")
	}

	finalURL, resinClient, viaResin := resinMaintenanceTarget(account, url)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, finalURL, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("build reset-credits list request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	if err := applyCodexMaintenanceHeaders(req, account); err != nil {
		return nil, nil, err
	}
	// 与 wham 查询一致,重置券按自定义头覆盖后的空间查询。
	if accountID := account.EffectiveAccountID(); accountID != "" {
		req.Header.Set("chatgpt-account-id", accountID)
	}
	client := whamHTTPClient(req, account, resinClient, viaResin, proxyURL)

	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("reset-credits list request: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, resp, fmt.Errorf("reset-credits list returned status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
	if err != nil {
		return nil, resp, fmt.Errorf("read reset-credits list response: %w", err)
	}

	var list WhamResetCreditsList
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, resp, fmt.Errorf("parse reset-credits list response: %w", err)
	}
	return &list, resp, nil
}

// WhamResetResult 是 /wham/rate-limit-reset-credits/consume 成功响应的投影。
// windows_reset 表示本次重置了几个限流窗口，可用于即时反馈，省去重置后再查一次 usage。
type WhamResetResult struct {
	Code         string           `json:"code"`
	WindowsReset int              `json:"windows_reset"`
	Credit       *WhamResetCredit `json:"credit,omitempty"`
}

// ConsumeResetCredit 消耗账号 1 次「主动重置次数」以立即重置额度。
// 向 /backend-api/wham/rate-limit-reset-credits/consume 发送 POST，body 携带一个
// 随机幂等键 redeem_request_id。成功（2xx）返回 nil；非 2xx 返回带状态码的 resp，
// 由调用方据此触发刷新 / 冷却 / 错误提示。
func ConsumeResetCredit(ctx context.Context, account *auth.Account, proxyURL string) (*http.Response, error) {
	_, resp, err := ConsumeResetCreditParsed(ctx, account, proxyURL, uuid.New().String())
	return resp, err
}

// ConsumeResetCreditWithID 与 ConsumeResetCredit 相同，但由调用方提供 redeem_request_id。
// 重试同一次重置时务必复用同一个 ID——上游以它作幂等键，沿用可避免网络抖动重试时
// 重复消耗一次宝贵的重置次数。
func ConsumeResetCreditWithID(ctx context.Context, account *auth.Account, proxyURL, redeemRequestID string) (*http.Response, error) {
	_, resp, err := ConsumeResetCreditParsed(ctx, account, proxyURL, redeemRequestID)
	return resp, err
}

// ConsumeResetCreditParsed 在消耗重置次数的同时解析成功响应（windows_reset / credit），
// 让调用方可即时反馈并优化掉重置后那次额外的 usage 查询往返。
// 2xx 时返回解析结果且 resp.Body 已关闭；非 2xx 时 result 为 nil 且保留 resp.Body 供调用方读取错误。
func ConsumeResetCreditParsed(ctx context.Context, account *auth.Account, proxyURL, redeemRequestID string) (*WhamResetResult, *http.Response, error) {
	url := WhamResetCreditsConsumeURL
	if whamConsumeURLForTest != "" {
		url = whamConsumeURLForTest
	}
	return consumeResetCreditWithURL(ctx, account, proxyURL, url, redeemRequestID)
}

func consumeResetCreditWithURL(ctx context.Context, account *auth.Account, proxyURL, url, redeemRequestID string) (*WhamResetResult, *http.Response, error) {
	if account == nil {
		return nil, nil, fmt.Errorf("account is nil")
	}
	accessToken := account.GetAccessToken()
	if accessToken == "" {
		return nil, nil, fmt.Errorf("account has no access token")
	}

	if strings.TrimSpace(redeemRequestID) == "" {
		redeemRequestID = uuid.New().String()
	}
	payload, _ := json.Marshal(map[string]string{"redeem_request_id": redeemRequestID})

	finalURL, resinClient, viaResin := resinMaintenanceTarget(account, url)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, finalURL, bytes.NewReader(payload))
	if err != nil {
		return nil, nil, fmt.Errorf("build reset-credit request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if err := applyCodexMaintenanceHeaders(req, account); err != nil {
		return nil, nil, err
	}
	// 与 wham 查询一致,重置额度也作用于自定义头覆盖后的空间。
	if accountID := account.EffectiveAccountID(); accountID != "" {
		req.Header.Set("chatgpt-account-id", accountID)
	}
	client := whamHTTPClient(req, account, resinClient, viaResin, proxyURL)

	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("reset-credit request: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// 保留 resp 让调用方读取 body 并据状态码处理（401 刷新、429 等）。
		return nil, resp, fmt.Errorf("reset-credit returned status %d", resp.StatusCode)
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
	_ = resp.Body.Close()
	// 解析为尽力而为：重置已成功，解析失败不应让整次操作失败。
	result := &WhamResetResult{}
	if len(bytes.TrimSpace(body)) > 0 {
		_ = json.Unmarshal(body, result)
	}
	return result, resp, nil
}

// ApplyWhamUsage 将 /wham/usage 返回的数据写入账号 state + 持久化。
// 行为与 SyncCodexUsageState（处理 /responses 响应头时）保持一致：
//   - plan_type 同步到内存 + DB
//   - 窗口按 limit_window_seconds 精确分类（18000s→5h，604800s→7d）；
//     未精确匹配时优先按 free plan / 长 reset 识别 7d，再按字段位置兜底。
//   - 5h 窗口写入 SetUsageSnapshot5h
//   - 7d 窗口走 PersistUsageSnapshot
//   - premium 5h 用尽时走 MarkPremium5hRateLimited
func ApplyWhamUsage(store *auth.Store, account *auth.Account, usage *WhamUsage) CodexUsageSyncResult {
	result := CodexUsageSyncResult{}
	if account == nil || usage == nil {
		return result
	}
	observedAt := time.Now()
	result.UsageWindowLimitsIgnored = account.SkipsUsageWindowLimits()

	if store != nil && usage.PlanType != "" {
		store.UpdateAccountPlanType(account, usage.PlanType)
	}
	if store != nil {
		// 只回填真正的工作区 ID。此前 account_id 缺失时用 user_id 兜底写入
		// account_id 字段，会污染 OAuth 身份去重键（JWT 解出的工作区 ID 与
		// 库里存的 user-... 永远对不上），导致同一账号重复导入(串号池)。
		// 自定义头覆盖了工作区 ID 时,wham 返回的是覆盖后空间的 ID,
		// 不能回写进 OAuth 身份字段(会覆盖真实身份并与覆盖值反复打架)。
		identityAccountID := strings.TrimSpace(usage.AccountID)
		if account.AccountIDOverridden() {
			identityAccountID = ""
		}
		store.UpdateAccountIdentity(account, usage.Email, identityAccountID)
		store.UpdateAccountSubscriptionExpiresAt(account, usage.SubscriptionExpiresAt())
		// wham 响应实测不含订阅到期字段（上面的同步基本拿不到值），续费后的新日期
		// 无处可查；但服务端权威返回付费 plan_type 即证明订阅有效，把已过去的旧
		// 到期时间清掉，避免长期误报「已过期」。(issue #360)
		if usage.PlanType != "" {
			store.ClearStaleSubscriptionExpiresAt(account)
		}
	}

	// 记录「主动重置次数」（OpenAI 官方剩余的手动重置额度次数）。
	if usage.RateLimitResetCredits != nil {
		account.SetRateLimitResetCredits(usage.RateLimitResetCredits.AvailableCount)
		account.SetApplicableResetCredits(usage.RateLimitResetCredits.ApplicableAvailableCount)
	}

	// 记录 credits 积分余额快照（wham 的 credits 对象，零额度成本）。
	if usage.Credits != nil {
		var spendControlReached *bool
		if usage.SpendControl != nil {
			spendControlReached = &usage.SpendControl.Reached
		}
		var rateLimitReachedType string
		if usage.RateLimitReachedType != nil {
			rateLimitReachedType = usage.RateLimitReachedType.Type
		}
		// 走 store 落库版本：积分只有 wham 能刷，只留在内存的话重启后就归零。
		store.PersistCreditBalance(
			account,
			usage.Credits.Balance,
			usage.Credits.HasCredits,
			usage.Credits.Unlimited,
			usage.Credits.OverageLimitReached,
			spendControlReached,
			rateLimitReachedType,
		)
		// 余额刚被充上（此前为 0 而账号已背着用量窗口判罚）时立刻放回调度，
		// 不必等窗口重置。非本地用量判罚的冷却不受影响。
		store.ReleaseUsageWindowCooldownForCredits(account)
	}

	w5h, w7d := pickClassifiedWhamWindows(usage.RateLimit.PrimaryWindow, usage.RateLimit.SecondaryWindow, usage.PlanType, observedAt)
	// A present-but-empty window object is not evidence that the upstream
	// removed a window. Normalize those placeholders away so malformed/partial
	// payloads preserve the last known 5h snapshot.
	if !usableWhamWindow(w5h) {
		w5h = nil
	}
	if !usableWhamWindow(w7d) {
		w7d = nil
	}
	hasAuthoritativeWindow := w5h != nil || w7d != nil
	if hasAuthoritativeWindow {
		// Only a structurally valid window response is a successful usage probe;
		// malformed/empty payloads must not suppress the next retry.
		account.MarkResetCreditsProbed(observedAt)
	}
	usageApplied := false
	if hasAuthoritativeWindow {
		usageApplied = account.ApplyUsageObservation(observedAt, func() {
			if w5h != nil {
				resetAt := whamWindowResetAt(w5h, observedAt)
				account.SetUsageSnapshot5hAt(w5h.UsedPercent, resetAt, observedAt)
				result.UsagePct5h = w5h.UsedPercent
				result.Reset5hAt = resetAt
				result.HasUsage5h = true
				result.Used5hHeaders = true
				if store != nil {
					// 5h 窗口重置时刻武装「到点即探」，窗口翻新即刷新进度条。
					store.WakeBoundaryProbe(resetAt)
				}
			} else if hasAuthoritativeWindow {
				// WHAM 是完整权威探测：payload 无 5h 窗口则清除本地陈旧 5h 快照（issue #382）。
				result.Cleared5h = store.ClearAbsentUsageSnapshot5hAt(account, observedAt)
			}

			if w7d != nil {
				resetAt := whamWindowResetAt(w7d, observedAt)
				account.SetReset7dAt(resetAt)
				account.SetWindow7dSeconds(w7d.LimitWindowSeconds)
				result.UsagePct7d = w7d.UsedPercent
				result.HasUsage7d = true
				if store != nil {
					store.WakeBoundaryProbe(resetAt)
					store.PersistUsageSnapshot(account, w7d.UsedPercent)
					if result.UsagePct7d >= 100 {
						result.Usage7dRateLimited = store.MarkUsage7dRateLimited(account)
					}
				}
			} else if result.Used5hHeaders && store != nil {
				// 只有 5h 数据时，单独持久化 5h 快照
				store.PersistUsageSnapshot5hOnly(account)
				result.Persisted5hOnly = true
			}
		})
	}

	// premium 5h 限流标记
	if usageApplied && result.Used5hHeaders && account.IsPremium5hPlan() && result.HasUsage5h && result.UsagePct5h >= 100 && !account.SkipsUsageWindowLimits() {
		// 重置时刻已知且已经过去：这条 100% 快照属于上一个已翻新的窗口，
		// 不能据此重新武装 5h 冷却（否则会把已恢复的账号再压满 5 小时）。
		// reset 时刻缺失时保留原 fallback 行为（markPremium5hRateLimited
		// 内部按 now+5h 兜底武装）。
		if !result.Reset5hAt.IsZero() && !result.Reset5hAt.After(observedAt) {
			// 已过期重置：跳过冷却标记，不做任何判罚。
		} else if store != nil {
			result.Premium5hRateLimited = store.MarkPremium5hRateLimitedAt(account, result.Reset5hAt, observedAt)
		} else {
			result.Premium5hRateLimited = true
		}
	}

	// spark 是独立窗口：写入独立快照，绝不驱动账号级 5h 限流。
	sparkWindow := pickSparkWhamWindow(usage.additionalRateLimits())
	sparkFresh := usageApplied
	if !hasAuthoritativeWindow && sparkWindow != nil {
		sparkFresh = account.ApplyUsageObservation(observedAt, func() {})
	}
	if sparkWindow != nil && sparkFresh {
		resetAt := whamWindowResetAt(sparkWindow, observedAt)
		account.SetUsageSnapshotSparkAt(sparkWindow.UsedPercent, resetAt, observedAt)
		if store != nil {
			store.PersistUsageSnapshotSpark(account)
			store.WakeBoundaryProbe(resetAt)
		}
	} else if hasAuthoritativeWindow && usageApplied {
		store.ClearAbsentUsageSnapshotSparkAt(account, observedAt)
	}

	return result
}

// 已知窗口长度（秒），与上游 wham 返回的 limit_window_seconds 取值对应。
const (
	whamWindow5hSeconds int64 = 18_000
	whamWindow7dSeconds int64 = 604_800
)

func IsWham5hWindowSeconds(sec int64) bool { return sec == whamWindow5hSeconds }

// IsWhamLongWindowSeconds 判断窗口是否归入 7d 槽：plus/pro 的周窗，或 team 等 plan 的月窗。
func IsWhamLongWindowSeconds(sec int64) bool {
	return sec == whamWindow7dSeconds || auth.IsMonthlyWindowSeconds(sec)
}

// pickClassifiedWhamWindows 把 primary/secondary 两个窗口归类到 5h/7d 槽位。
//
// 分类策略：
//  1. 第一遍：按 limit_window_seconds 精确匹配（18000→5h，604800→7d）
//  2. 第二遍：把 free plan 或 reset 明显超过 5h 的未知窗口归到 7d
//  3. 最后按字段位置兜底（primary→5h、secondary→7d），只填补空槽位
//
// 这样可同时正确处理：
//   - plus：primary=18000(5h) + secondary=604800(7d)
//   - free：primary=604800(7d) + secondary=null（issue #168 报告的场景）
//   - 字段位置颠倒
//   - 未来出现的未知窗口长度（先防止 free/长周期误进 5h，再避免数据完全丢失）
func pickClassifiedWhamWindows(primary, secondary *WhamUsageWindow, planType string, now time.Time) (w5h, w7d *WhamUsageWindow) {
	for _, w := range []*WhamUsageWindow{primary, secondary} {
		if w == nil {
			continue
		}
		switch {
		case w.LimitWindowSeconds == whamWindow5hSeconds:
			if w5h == nil {
				w5h = w
			}
		// 长窗口槽(7d)：plus/pro 为周窗(604800)，team plan 为月窗(约 2592000，28–31 天容差)。
		case w.LimitWindowSeconds == whamWindow7dSeconds || auth.IsMonthlyWindowSeconds(w.LimitWindowSeconds):
			if w7d == nil {
				w7d = w
			}
		}
	}

	if w5h == nil && primary != nil && primary != w7d {
		if shouldTreatUnknownWhamWindowAs7d(primary, planType, now) && w7d == nil {
			w7d = primary
		} else {
			w5h = primary
		}
	}
	if w7d == nil && secondary != nil && secondary != w5h {
		if shouldTreatUnknownWhamWindowAs7d(secondary, planType, now) {
			w7d = secondary
		} else if w5h == nil {
			w5h = secondary
		} else {
			w7d = secondary
		}
	}
	return w5h, w7d
}

// usableWhamWindow reports whether a decoded window contains enough positive
// information to be authoritative. JSON may contain an empty placeholder for
// an omitted optional window; treating that as a real 5h window would erase a
// valid snapshot on the next probe.
func usableWhamWindow(w *WhamUsageWindow) bool {
	if w == nil || math.IsNaN(w.UsedPercent) || math.IsInf(w.UsedPercent, 0) || w.UsedPercent < 0 || w.UsedPercent > 100 {
		return false
	}
	if w.LimitWindowSeconds > 0 || w.ResetAfterSeconds > 0 || w.ResetAt > 0 {
		return true
	}
	// used_percent without a window duration/reset is a partial payload, not
	// authoritative evidence about which optional window is present.
	return false
}

func shouldTreatUnknownWhamWindowAs7d(w *WhamUsageWindow, planType string, now time.Time) bool {
	if w == nil {
		return false
	}
	if auth.NormalizePlanType(planType) == "free" {
		return true
	}
	if w.ResetAfterSeconds > whamWindow5hSeconds {
		return true
	}
	if w.ResetAt > 0 && !now.IsZero() && time.Unix(w.ResetAt, 0).After(now.Add(time.Duration(whamWindow5hSeconds)*time.Second)) {
		return true
	}
	return false
}

func whamWindowResetAt(w *WhamUsageWindow, now time.Time) time.Time {
	if w == nil {
		return time.Time{}
	}
	// reset_at 是 unix 时间戳（秒），优先使用；缺失时 fallback 到 reset_after_seconds
	if w.ResetAt > 0 {
		return time.Unix(w.ResetAt, 0)
	}
	if w.ResetAfterSeconds > 0 {
		return now.Add(time.Duration(w.ResetAfterSeconds) * time.Second)
	}
	return time.Time{}
}
