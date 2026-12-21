package auth

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"math"
	"math/rand"
	"net/url"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/codex2api/cache"
	"github.com/codex2api/database"
	"github.com/codex2api/internal/openaiidentity"
	"github.com/codex2api/security/promptfilter"
)

// AccountStatus 账号状态
type AccountStatus int

const (
	StatusReady    AccountStatus = iota // 可用
	StatusCooldown                      // 冷却中（被限速）
	StatusError                         // 不可用（RT 失效等）
)

// AccountHealthTier 账号健康层级（仅用于调度优先级，不直接暴露给外部 API）
type AccountHealthTier string

const (
	HealthTierHealthy AccountHealthTier = "healthy"
	HealthTierWarm    AccountHealthTier = "warm"
	HealthTierRisky   AccountHealthTier = "risky"
	HealthTierBanned  AccountHealthTier = "banned"
)

const UpstreamOpenAIResponses = "openai_responses"

const (
	CodexClientMetadataModeAuto   = "auto"
	CodexClientMetadataModeAlways = "always"
	CodexClientMetadataModeOff    = "off"
)

func NormalizeCodexClientMetadataMode(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case CodexClientMetadataModeAlways:
		return CodexClientMetadataModeAlways
	case CodexClientMetadataModeOff:
		return CodexClientMetadataModeOff
	default:
		return CodexClientMetadataModeAuto
	}
}

func IsValidCodexClientMetadataMode(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case CodexClientMetadataModeAuto, CodexClientMetadataModeAlways, CodexClientMetadataModeOff:
		return true
	default:
		return false
	}
}

// Codex 身份透传档位，仅对 OpenAI Responses 中转账号生效。
// off    = 保持默认出站身份（生成/兜底 Codex 身份头，丢弃下游 x-codex-* 头）。
// auto   = 仅当下游请求本身携带官方 Codex 客户端身份（UA/Originator）时，
//
//	把该身份原样透传给中转；其余请求维持 off 行为。
//
// always = 完全透传：无论下游是谁，原样转发其身份头（与 sub2api 透传模式对齐）。
const (
	CodexPassthroughModeOff    = "off"
	CodexPassthroughModeAuto   = "auto"
	CodexPassthroughModeAlways = "always"
)

func NormalizeCodexPassthroughMode(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case CodexPassthroughModeAuto:
		return CodexPassthroughModeAuto
	case CodexPassthroughModeAlways:
		return CodexPassthroughModeAlways
	default:
		return CodexPassthroughModeOff
	}
}

func IsValidCodexPassthroughMode(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case CodexPassthroughModeOff, CodexPassthroughModeAuto, CodexPassthroughModeAlways:
		return true
	default:
		return false
	}
}

const (
	OpenAIResponsesTransportHTTP      = "http"
	OpenAIResponsesTransportWebsocket = "websocket"
	// OpenAIResponsesUpstreamTransportCredentialKey 存在 OpenAI Responses 中转账号凭据里。
	// 缺省和 http 保持原有 HTTP POST；websocket 才拨该账号自己的 Responses WebSocket。
	OpenAIResponsesUpstreamTransportCredentialKey = "responses_upstream_transport"
)

// NormalizeOpenAIResponsesUpstreamTransport 把传输档位归一成 http 或 websocket。
// 空值和无法识别的存量值都回落到 http，升级后行为不变。
func NormalizeOpenAIResponsesUpstreamTransport(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case OpenAIResponsesTransportWebsocket:
		return OpenAIResponsesTransportWebsocket
	default:
		return OpenAIResponsesTransportHTTP
	}
}

// IsValidOpenAIResponsesUpstreamTransport 校验管理接口写入的传输档位。
// 空串按 http 接受，由调用方归一。
func IsValidOpenAIResponsesUpstreamTransport(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", OpenAIResponsesTransportHTTP, OpenAIResponsesTransportWebsocket:
		return true
	default:
		return false
	}
}

const (
	DefaultTestContent = "hi"
	// DefaultTestModel 是连通性测试的出厂默认模型;须是当前上游仍在线、free/plus/pro
	// 三档都可用的模型(gpt-5.4 已于 2026-09 下线)。
	DefaultTestModel    = "gpt-5.5"
	MaxTestContentRunes = 8192
)

// NormalizeTestContent returns the prompt text used by connection tests.
// Empty content keeps the historical minimal probe behavior.
func NormalizeTestContent(content string) string {
	content = strings.TrimSpace(content)
	if content == "" {
		return DefaultTestContent
	}
	return content
}

// Account 运行时账号状态
type Account struct {
	daybreak                  database.DaybreakSnapshot
	codexPlanModels           *codexPlanModelPolicy
	codexLiteSupport          map[string]bool
	codexCapabilityGeneration int64
	codexCapabilityObservedAt int64
	UpstreamRequestIDHeader   string
	mu                        sync.RWMutex
	usageSyncMu               sync.Mutex
	// Snapshot writes serialize per account without blocking other accounts or frame ingestion.
	usageSnapshotPersistMu sync.Mutex
	modelCatalogMu         sync.Mutex
	// grokRuntimeFactsMu serializes inference-response observations for this
	// account. The sink performs generation-fenced database writes before it
	// publishes any hard gate or routing invalidation back to memory.
	grokRuntimeFactsMu   sync.Mutex
	usageObservedAt      time.Time
	DBID                 int64 // 数据库 ID
	RefreshToken         string
	SessionToken         string
	AccessToken          string
	ExpiresAt            time.Time
	AccountID            string
	Email                string
	PlanType             string
	ProxyURL             string
	CustomHeaders        map[string]string
	UpstreamType         string
	AntigravityProjectID string
	// AntigravityPlanKey is the plan_allow key derived from the persisted
	// entitlement tier ids (free/pro/ultra/standard, "api" for API keys).
	// PlanType keeps Google's display name ("Google AI Pro") for the UI.
	AntigravityPlanKey string
	// AntigravityHardBlocked is a durable runtime fence restored from Google's
	// authoritative permission/quota snapshots or a permanent OAuth refresh
	// failure. It is kept separate from administrative DispatchPaused so a
	// successful, generation-fenced sync can safely clear the provider fence.
	AntigravityHardBlocked     bool
	AntigravityHardBlockReason string
	// antigravityQuota* 是 antigravity_quota 凭据投影出的调度排序键（已用百分比），
	// 见 scheduling_usage_key.go；随控制面同步快照更新。antigravityCatalog
	// 是同一快照的只读模型索引，随目录发布整体替换。
	antigravityQuotaUsedPercent float64
	antigravityQuotaObservedAt  time.Time
	antigravityQuotaValid       bool
	antigravityCatalog          *antigravityCatalogIndex
	// AntigravityQuota 是 credentials JSON 中 antigravity_quota 的内存 V2 投影，
	// 受 a.mu 保护；由账号装载、client.Sync 落库后与 outbox consumer 投影共同更新。
	AntigravityQuota AntigravityQuotaSnapshot
	// antigravityQuotaEpoch 是上述内存配额事实所属的失效纪元基线（credentials JSON 的
	// antigravity_quota_epoch 键）。跨实例投影按它做单调判定：纪元递增即序号空间重新
	// 初始化，更旧纪元的一切观测一律丢弃（Spec §4.3）。受 a.mu 保护。
	antigravityQuotaEpoch int64
	// antigravityPenalty 是 Antigravity 首绑/Fresh 选号避险使用的近期限流惩罚：
	// 进程内、指数衰减、不落库（见 antigravity_ratelimit.go）。它只影响「下一个
	// 新会话优先选谁」，不参与冷却判定，也不改变任何既有绑定语义。
	// antigravityPenaltyAt 是最近一次记录惩罚的时刻。两者均受 a.mu 保护。
	antigravityPenalty      float64
	antigravityPenaltyAt    time.Time
	BaseURL                 string
	APIKey                  string
	codexModelsSource       string
	codexModelsRevision     int64
	Models                  []string
	ModelMapping            string
	CodexClientMetadataMode string
	// ResponsesIdentityMode controls gateway-generated identity for OpenAI Responses API accounts.
	ResponsesIdentityMode string
	IgnoreDefaultTier     bool
	// CodexPassthroughMode 是 OpenAI Responses 中转账号的 Codex 身份透传档位
	// （off / auto / always），见 codex passthrough 常量定义。
	CodexPassthroughMode string
	// ResponsesUpstreamTransport 是 OpenAI Responses 中转账号的上游传输
	// （http / websocket）。空值和 http 都走 HTTP；websocket 只在该账号上拨
	// Responses WebSocket，与全局 codex_force_websocket 无关。
	ResponsesUpstreamTransport string
	// CodexFingerprintMode 见 codex_fingerprint_mode.go：Codex 官方出站请求的
	// 设备指纹收敛档位（off / device / session / full），默认 off。
	CodexFingerprintMode string
	// Timezone 是账号绑定的 IANA 时区（credentials.timezone）。Codex 官方出站路径据此
	// 改写请求体 environment_context 里的时区与日期（见 proxy/codex_environment_context.go）；
	// 空 = 不绑定、透传下游值。Claude 账号沿用同一凭据键做身份标签。
	Timezone string
	// ClaudeFingerprintMode 见 claude_fingerprint_mode.go:Claude Code 出站身份头
	// 收敛模式(preserve/force;空=跟随全局默认)。
	ClaudeFingerprintMode string
	// ClaudeAuthKind 见 claude_auth_kind.go:Claude 凭据形态(oauth / setup_token / api_key)。
	ClaudeAuthKind string
	ClaudeBaseURL  string
	// Claude Code platform/version policy overrides. Empty values inherit the
	// corresponding global policy from Store.
	ClaudeClientPlatformOverride string
	ClaudeVersionPolicyOverride  string
	ClaudeClientVersionOverride  string
	// Kiro 是 upstream_type=kiro 账号的专有凭据投影（见 kiro_account.go）。
	Kiro KiroCredential
	// OpenCode 是 upstream_type=opencode 账号的专有凭据投影（见 opencode_account.go）。
	OpenCode OpenCodeCredential
	// claudeSessionWindow 是 Claude 账号的全局默认并发会话窗口数(装载时从系统设置
	// 快照,>0 时作为无账号级/分组覆盖时的基础并发回退)。
	claudeSessionWindow int64
	// Codex Agent Identity（auth_mode=agentIdentity）：不存 AT/RT，每次上游请求用
	// agent_private_key(Ed25519, PKCS#8 base64) 动态签名。AgentTaskID 由 task 注册获得，
	// 运行时缓存并落库(credentials.task_id)。
	CodexAuthMode   string
	AgentRuntimeID  string
	AgentPrivateKey string
	AgentTaskID     string
	// Grok OAuth 刷新元数据（upstream_type=grok 且 OAuth 凭据时有效）
	GrokClientID      string
	GrokTokenEndpoint string
	GrokOIDCIssuer    string
	GrokPrincipalType string
	GrokPrincipalID   string
	// CredentialGeneration fences every asynchronous Grok observation and OAuth
	// refresh result. CredentialFamilyID is stable across AT/RT rotation and is
	// safe to use as a cross-instance lease key (it contains no credential).
	CredentialGeneration int64
	CredentialFamilyID   string
	// Grok live account facts are deliberately separate from PlanType. PlanType
	// remains a legacy/JWT/archive display hint; only a fresh live plan may pass
	// an API key plan_allow gate for Grok OAuth.
	GrokLivePlan           string
	GrokLivePlanObservedAt time.Time
	GrokLivePlanExpiresAt  time.Time
	GrokLivePlanKnown      bool
	// GrokDisplayPlan is settings.subscription_tier_display. Like the display
	// column it is a hint only; it never passes an authorization gate.
	GrokDisplayPlan          string
	GrokDisplayPlanExpiresAt time.Time
	GrokAccessAllowed        *bool
	GrokAccessExpiresAt      time.Time
	GrokBillingExhausted     bool
	GrokBillingExpiresAt     time.Time
	GrokFactsGeneration      int64
	// grokRouting 是按账号、凭据 generation 隔离的模型目录与协议能力快照。
	// 目录本身由控制面同步并持久化；执行路径只读取这份不可变副本，不现场访问上游。
	grokRouting     *GrokRoutingState
	grokRuntimeSink grokRuntimeFactSink
	// Last successfully persisted inference hint. It suppresses a database write
	// on every token request while preserving DB-first semantics on changes.
	grokRuntimeModelsHint           string
	grokRuntimeModelsHintOrigin     string
	grokRuntimeModelsHintGeneration int64
	// grokRateLimit 是上游逐请求返回的配额余量快照（x-ratelimit-* 头）。
	// 内存实时更新;dirty 位驱动 store 后台循环按分钟批量落库(grok_rate_limit 凭据)。
	grokRateLimit        *GrokRateLimitSnapshot
	grokRateLimitDirty   bool
	grokRateLimitVersion uint64
	// grokContextWindow 是上游 x-grok-context-window 响应头的观测值，用于推导
	// 客户端压缩阈值。仅内存保留：值只能在收到响应后才知道，落库也救不了首个请求。
	grokContextWindow int64
	// grokFreeQuota 是免费额度耗尽 429 解析出的权威用量快照，随 credentials 落库。
	grokFreeQuota                  *GrokFreeQuotaSnapshot
	Status                         AccountStatus
	CooldownUtil                   time.Time
	CooldownReason                 string // rate_limited / rate_limited_5h / responses_rate_limited / unauthorized / 空
	usageCooldownPersistMu         sync.Mutex
	usageCooldownPersistPending    bool
	usageCooldownClearErrorPending bool
	ErrorMsg                       string

	// 用量进度（从 Codex 响应头被动解析）
	UsagePercent7d      float64 // 7d 窗口使用率 0-100+
	UsagePercent7dValid bool
	Reset7dAt           time.Time // 7d 窗口重置时间
	// Window7dSeconds 是「长窗口」(即 7d 槽)的真实周期秒数：plus/pro 通常为 7d(604800)，
	// team plan 实为 monthly(约 2592000)。0 = 未知(按 7d 默认处理)。智能配速的自然速率
	// 需按真实周期计算，否则 team 的月窗被当成 7 天 → natural 速率偏大 → 过度限流。
	Window7dSeconds     int64
	UsagePercent5h      float64 // 5h 窗口使用率 0-100+
	UsagePercent5hValid bool
	Reset5hAt           time.Time // 5h 窗口重置时间
	UsageUpdatedAt      time.Time // 7d 用量快照刷新时间
	UsageUpdatedAt5h    time.Time // 5h 用量快照刷新时间
	// usageFramePersisted* 记录 WS 逐帧观测最近一次落库的时间与百分比。
	// 内存快照每帧都实时更新；落库只为重启恢复，大号池下按时间/变化幅度节流，
	// 避免把每个上游响应都变成一次数据库写入。
	usageFramePersistedAt         time.Time
	usageFramePersisted5h         float64
	usageFramePersisted7d         float64
	usageFramePersistPending      bool
	usageFramePlanPending         bool
	usageFrameObservationMu       sync.Mutex
	usageFramePending             []usageFrameObservation
	usageFrameObservationRunning  bool
	usageFrameObservationOverflow bool
	// usageFrameLastAt/Kind 记录最近一次被应用的 WS 配额帧，仅供管理端
	// 验证帧摄入是否工作，不参与调度。
	usageFrameLastAt   time.Time
	usageFrameLastKind string
	// activated5hResetAt 是已经为其发送过「开窗」最小 /responses 的那个 Reset5hAt。
	// 每个观测到的 5h 窗口最多激活一次（issue #581）。
	activated5hResetAt time.Time
	// Spark 是 Pro/Prolite 账号上独立于主 5h/7d 的用量窗口。
	UsagePercentSpark      float64
	UsagePercentSparkValid bool
	ResetSparkAt           time.Time
	UsageUpdatedAtSpark    time.Time

	// RateLimitResetCredits 是 OpenAI 官方账号剩余的「主动重置次数」，来自
	// /backend-api/wham/usage 响应的 rate_limit_reset_credits.available_count。
	// -1 表示尚未探测过（未知）；>=0 为已知次数。
	RateLimitResetCredits      int
	RateLimitResetCreditsValid bool
	// ApplicableResetCredits 是当下「可应用」的重置券张数，来自 wham/usage 的
	// rate_limit_reset_credits.applicable_available_count。未触限时上游返回 0
	// （券在有效期内但此刻不生效）。
	ApplicableResetCredits      int
	ApplicableResetCreditsValid bool
	// Credits* 是 wham/usage 返回的 credits 积分余额快照（零额度成本）。
	// Balance 原样保留上游字符串（单位未知，不做换算）；Valid 表示已探测过。
	CreditsBalance              string
	CreditsBalanceKnown         bool
	CreditsHasCredits           bool
	CreditsUnlimited            bool
	CreditsOverageLimitReached  bool
	CreditsSpendControlReached  bool
	CreditsSpendControlValid    bool
	CreditsRateLimitReachedType string
	CreditsValid                bool
	// creditsPersistedKey 是最近一次成功落库的积分快照指纹，用于跳过无变化的写库。
	// 只比对业务字段，不含时间戳——否则每次探针都会写一次库。
	// creditsPersistedFlagsKey 是同一快照去掉余额后的指纹：普通响应头路径只在
	// 业务标志变化时落库，余额逐请求递减不能每次都写。
	creditsPersistedKey      string
	creditsPersistedFlagsKey string
	creditsPersistMu         sync.Mutex
	// resetCreditsProbedAt 记录最近一次成功 wham 用量探针的时间。
	// 「主动重置次数」只能通过 wham 探针刷新（普通 /responses 流量不携带该字段），
	// 因此用它独立判断重置次数是否过期，避免活跃账号因用量快照一直被流量刷新而长期不探针。
	resetCreditsProbedAt time.Time
	// subscriptionMeta 订阅同步元数据（最近查询时间/同步状态/来源/宽限期等），
	// 持久化在 credentials；CheckedAt 兼作网页端 /subscriptions 探针节流。(issue #360)
	subscriptionMeta SubscriptionMeta
	// subscriptionSyncInFlight 标记异步权威订阅同步在途，避免同一账号并发发起。
	subscriptionSyncInFlight bool

	usageProbeInFlight          bool
	recoveryProbeInFlight       bool
	lastAuthVerifyAt            time.Time // WS 上游异常关闭后触发的鉴权验证探针节流时间戳
	AutoPause5hThreshold        float64   // 0..1, 0 = disabled
	AutoPause7dThreshold        float64   // 0..1, 0 = disabled
	AutoPause5hDisabled         bool
	AutoPause7dDisabled         bool
	effectiveAutoPause5h        float64 // resolved: account > group > global
	effectiveAutoPause7d        float64
	autoPause5hGuardBandPercent float64 // percentage points, 0 = disabled
	autoPause5hGuardConcurrency int     // 0 = disabled; otherwise guard-band concurrency cap
	// 智能配速（issue #312）：按剩余配额/剩余时间把用量匀速摊到窗口重置，
	// 燃烧过快时按可持续速率缩放并发。参数由 Store 全局设置快照而来。
	smartPacingEnabled        bool
	smartPacingMinConcurrency int
	smartPacingWindows5h      bool
	smartPacingWindows7d      bool
	DispatchCountLimit        int64 // 0 = disabled; per-reset-window dispatch cap
	dispatchCountMu           sync.Mutex
	dispatchWindowUsed        int64
	dispatchWindowResetAt     time.Time
	// SchedulerPriority 账号调度优先级（issue #358）：数值大者严格先调度，
	// 同优先级内才按健康档位与调度分竞争。0 为默认；负值可把账号压为兜底渠道。
	SchedulerPriority int64

	// 调度健康信号
	HealthTier               AccountHealthTier
	SchedulerScore           float64
	DispatchScore            float64
	ScoreBiasEffective       int64
	BaseConcurrencyEffective int64
	groupBaseConcurrency     int64 // resolved from memberships; 0 means no group override
	DynamicConcurrencyLimit  int64
	LatencyEWMA              float64
	SuccessStreak            int
	FailureStreak            int
	// PermanentRefreshFailures 是连续不可恢复刷新失败(isNonRetryable)的次数,
	// 仅内存态。刷新成功或人工清理(ClearCooldown)清零;达到
	// permanentRefreshFailureTerminalLimit 后转 error 终态并退出恢复探测轮换。
	PermanentRefreshFailures int
	// claudeRefreshFailures / claudeRefreshNextRetryAt 记录 Claude OAuth
	// 后台续期的瞬时错误退避状态（受 a.mu 保护）。刷新成功、凭据变更或人工清理后清零。
	claudeRefreshFailures    int
	claudeRefreshNextRetryAt time.Time
	// LastFailureKind 记录最近一次失败的归因（与 ReportRequestFailure 的 kind
	// 同义），仅内存态。用于把"传输层抖动"与"账号自身有问题"区分开，见
	// recomputeSchedulerLocked 里对孤立断流的豁免。
	LastFailureKind     string
	LastSuccessAt       time.Time
	LastFailureAt       time.Time
	LastUnauthorizedAt  time.Time
	LastRateLimitedAt   time.Time
	LastTimeoutAt       time.Time
	LastServerErrorAt   time.Time
	LastRecoveryProbeAt time.Time
	// transientRateLimitBackoff is the in-memory progressive cooldown
	// exponent for account-wide Codex throttle (bare 429 / rate_limit*).
	// It is not persisted: a restart simply starts again at 15s.
	transientRateLimitBackoff int
	// transientRateLimitUntil mirrors CooldownUtil while the active cooldown
	// was created by MarkTransientRateLimited. A later quota cooldown moves
	// CooldownUtil away from it, which is how the two are told apart.
	transientRateLimitUntil time.Time
	transientRateLimitTimer *time.Timer // at most one recovery timer per throttled account

	// 滑动窗口成功率（最近 N 次请求）
	RecentResults    [20]uint8 // 1=成功, 0=失败
	RecentResultsIdx int       // 环形缓冲区写入位置
	RecentResultsCnt int       // 已记录数量（最大 20）

	// 高并发调度指标（原子操作，无需锁）。用 atomic.Int64 而非裸 int64:
	// 32 位平台(arm/386)只有类型化原子保证 8 字节对齐,裸字段在结构体中段会 panic。
	ActiveRequests atomic.Int64 // 当前正在执行的请求数
	// OccupiedRequests 包含当前请求和成功结束后为原会话保留的缓冲槽。
	// 调度准入读取它；管理端仍分别展示真实在途与含缓冲占用。
	OccupiedRequests   atomic.Int64
	TotalRequests      atomic.Int64 // 累计总请求数
	LastUsedAt         atomic.Int64 // 最后使用时间（UnixNano）
	Disabled           int32        // 原子标志，1 = 立即不可调度（401 时瞬间置位，无需等锁）
	AddedAt            atomic.Int64 // 加入号池的时间（UnixNano），用于过期清理
	Locked             int32        // 原子标志，1 = 锁定，自动清理跳过此账号
	IntelligencePaused int32        // 独立的持久化降智检测暂停；不修改人工 enabled
	DispatchPaused     int32        // 原子标志，1 = 禁用调度选择，不影响刷新/探针/清理

	// per-account 调度配置（nil = 跟随默认）
	ScoreBiasOverride       *int64
	BaseConcurrencyOverride *int64
	CreditEnabled           bool // 信用账号标记
	CreditSkipUsageWindow   bool // 跳过用量窗口惩罚和本地限流标记
	// IgnoreUsageLimitStatusOverride 为 nil 时跟随全局设置；effective 值由 Store 解析。
	IgnoreUsageLimitStatusOverride *bool
	ignoreUsageLimitStatus         bool
	SkipWarmTier                   bool // 跳过 warm 层级降级
	KeepConcurrencyOnDegrade       bool // warm/risky 不降并发,层级照算 (issue #772)
	AllowedAPIKeyIDs               []int64
	allowedAPIKeySet               map[int64]struct{}
	Tags                           []string
	GroupIDs                       []int64
	ModelCooldowns                 map[string]ModelCooldown
	ModelCooldownModeOverride      *string
	ModelCooldownSecondsOverride   *int
	ModelCooldownBackoffOverride   *bool

	SubscriptionExpiresAt time.Time
}

type ModelCooldown struct {
	Model        string
	Reason       string
	ResetAt      time.Time
	UpdatedAt    time.Time
	BackoffLevel int
}

// AccountFilter 用于请求级调度约束，例如按模型限制账号套餐。
type AccountFilter func(*Account) bool

const (
	defaultBackgroundRefreshInterval = 2 * time.Minute
	defaultUsageProbeMaxAge          = 10 * time.Minute
	defaultUsageProbeConcurrency     = 16
	defaultRecoveryProbeInterval     = 30 * time.Minute
	// probeBoundaryLag 是「到点即探」定时器相对边界时刻的滞后量：稍晚于重置/冷却
	// 结束再探，确保 NeedsUsageProbe 里 `!ResetAt.After(now)` 已成立，并给上游与
	// 本地之间的时钟偏差留出余量，避免探早了仍拿到重置前的旧数据。
	probeBoundaryLag                 = 2 * time.Second
	premium5hUrgencyWindow           = 4 * time.Hour
	premium5hUrgencyMaxBonus         = 25.0
	premium5hUrgencyMinRemainingPct  = 5.0
	premium5hUrgencyFullRemainingPct = 50.0
	premium7dUrgencyWindow           = 72 * time.Hour
	premium7dUrgencyMaxBonus         = 80.0
	premium7dUrgencyMinRemainingPct  = 5.0
	premium7dUrgencyFullRemainingPct = 70.0
	expiryUrgencyUrgentDays          = 3
	expiryUrgencyWarnDays            = 7
	expiryUrgencyUrgentBonus         = 60.0
	expiryUrgencyWarnBonus           = 25.0
)

// SchedulerBreakdown 调度评分拆解
type SchedulerBreakdown struct {
	UnauthorizedPenalty float64
	RateLimitPenalty    float64
	TimeoutPenalty      float64
	ServerPenalty       float64
	FailurePenalty      float64
	SuccessBonus        float64
	ProvenBonus         float64 // 经过验证的账号（TotalRequests > 10）加分
	UsagePenalty7d      float64
	UsageUrgencyBonus5h float64
	UsageUrgencyBonus7d float64
	ExpiryUrgencyBonus  float64
	LatencyPenalty      float64
	SuccessRatePenalty  float64 // 滑动窗口成功率惩罚
}

// SchedulerDebugSnapshot 调度调试快照
type SchedulerDebugSnapshot struct {
	HealthTier               string
	SchedulerScore           float64
	DispatchScore            float64
	ScoreBiasOverride        *int64
	ScoreBiasEffective       int64
	BaseConcurrencyOverride  *int64
	BaseConcurrencyEffective int64
	DynamicConcurrencyLimit  int64
	Breakdown                SchedulerBreakdown
	LastUnauthorizedAt       time.Time
	LastRateLimitedAt        time.Time
	LastTimeoutAt            time.Time
	LastServerErrorAt        time.Time
}

// AccountListRuntimeSnapshot is the inexpensive runtime projection used by
// the admin account list. Unlike SchedulerDebugSnapshot it never recomputes
// scheduler state; the scheduler already keeps these fields current on every
// state transition. Reading them under one lock keeps large-pool list rebuilds
// bounded without weakening the status shown to operators.
type AccountListRuntimeSnapshot struct {
	Status                  string
	UsingCredits            bool
	GroupIDs                []int64
	PlanType                string
	UsagePercent5h          float64
	UsagePercent5hValid     bool
	UsagePercent7d          float64
	UsagePercent7dValid     bool
	UsagePercentSpark       float64
	UsagePercentSparkValid  bool
	ResetSparkAt            time.Time
	HealthTier              string
	DispatchScore           float64
	LatencyPenalty          float64
	LastUnauthorizedAt      time.Time
	LastRateLimitedAt       time.Time
	LastTimeoutAt           time.Time
	ActiveRequests          int64
	OccupiedRequests        int64
	DynamicConcurrencyLimit int64
	Reset5hAt               time.Time
	Reset7dAt               time.Time
	Window7dSeconds         int64
	CooldownReason          string
	CooldownUntil           time.Time
}

// ID 返回数据库 ID
func (a *Account) ID() int64 {
	return a.DBID
}

// Mu 返回读写锁（供外部包安全读取字段）
func (a *Account) Mu() *sync.RWMutex {
	return &a.mu
}

func (a *Account) isOpenAIResponsesAPILocked() bool {
	if a == nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(a.UpstreamType), UpstreamOpenAIResponses) &&
		strings.TrimSpace(a.BaseURL) != "" &&
		strings.TrimSpace(a.APIKey) != ""
}

func (a *Account) hasDispatchCredentialLocked() bool {
	if a == nil {
		return false
	}
	if a.isOpenAIResponsesAPILocked() {
		return true
	}
	if a.isAntigravityAPILocked() {
		if a.AntigravityHardBlocked {
			return false
		}
		if strings.TrimSpace(a.APIKey) != "" {
			return true
		}
		return strings.TrimSpace(a.AccessToken) != "" && strings.TrimSpace(a.AntigravityProjectID) != ""
	}
	if a.isGrokAPILocked() {
		// API Key 直接可调度；OAuth 需等 AT 刷出（RT-only 由后台/lazy 刷新补齐）
		return strings.TrimSpace(a.APIKey) != "" || strings.TrimSpace(a.AccessToken) != ""
	}
	if a.isOpenCodeLocked() {
		return strings.TrimSpace(a.APIKey) != ""
	}
	if a.isCodexAgentIdentityLocked() {
		// Agent Identity 无 AT：私钥即凭据，可直接调度（task_id 于请求前惰性注册）。
		return true
	}
	return strings.TrimSpace(a.AccessToken) != ""
}

func (a *Account) IsOpenAIResponsesAPI() bool {
	if a == nil {
		return false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.isOpenAIResponsesAPILocked()
}

func (a *Account) SupportsOpenAIResponsesModel(model string) bool {
	if a == nil {
		return false
	}
	model = strings.TrimSpace(model)
	if model == "" {
		return false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if !a.isRelayStyleLocked() || len(a.Models) == 0 {
		return false
	}
	for _, candidate := range a.Models {
		if strings.EqualFold(strings.TrimSpace(candidate), model) {
			return true
		}
	}
	return false
}

// SupportsCodexModel matches the effective text-model allowlist for a Codex account.
func (a *Account) SupportsCodexModel(model string) bool {
	if a == nil {
		return false
	}
	model = strings.TrimSpace(model)
	if model == "" {
		return true
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	models := a.effectiveCodexModelsLocked()
	if len(models) == 0 {
		return true
	}
	for _, candidate := range models {
		if strings.EqualFold(strings.TrimSpace(candidate), model) {
			return true
		}
	}
	return false
}

// CodexModels returns only the account override so editing it preserves inheritance.
func (a *Account) CodexModels() []string {
	if a == nil {
		return []string{}
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return cloneStringSlice(a.Models)
}

func (a *Account) OpenAIResponsesModels() []string {
	if a == nil {
		return []string{}
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if !a.isRelayStyleLocked() {
		return []string{}
	}
	return cloneStringSlice(a.Models)
}

func (a *Account) OpenAIResponsesModelMapping() string {
	if a == nil {
		return ""
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if !a.isRelayStyleLocked() {
		return ""
	}
	return strings.TrimSpace(a.ModelMapping)
}

func (a *Account) OpenAIResponsesCodexClientMetadataMode() string {
	if a == nil {
		return CodexClientMetadataModeAuto
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return NormalizeCodexClientMetadataMode(a.CodexClientMetadataMode)
}

// OpenAIResponsesCodexPassthroughMode 返回 OpenAI Responses 中转账号生效的
// Codex 身份透传档位；空值与非法的存量数据都回落到 off，升级后行为不变。
func (a *Account) OpenAIResponsesCodexPassthroughMode() string {
	if a == nil {
		return CodexPassthroughModeOff
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return NormalizeCodexPassthroughMode(a.CodexPassthroughMode)
}

// OpenAIResponsesUpstreamTransport 返回中转账号的上游传输档位。非此类账号返回空串。
func (a *Account) OpenAIResponsesUpstreamTransport() string {
	if a == nil || !a.IsOpenAIResponsesAPI() {
		return ""
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return NormalizeOpenAIResponsesUpstreamTransport(a.ResponsesUpstreamTransport)
}

// OpenAIResponsesUsesUpstreamWebsocket 判断该中转账号是否要拨 Responses WebSocket。
// 只对 OpenAI Responses 中转账号为真，Grok / Antigravity / Claude 恒为假。
func (a *Account) OpenAIResponsesUsesUpstreamWebsocket() bool {
	return a.OpenAIResponsesUpstreamTransport() == OpenAIResponsesTransportWebsocket
}

func (a *Account) OpenAIResponsesCredentials() (baseURL, apiKey string) {
	if a == nil {
		return "", ""
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if !a.isOpenAIResponsesAPILocked() {
		return "", ""
	}
	return strings.TrimRight(strings.TrimSpace(a.BaseURL), "/"), strings.TrimSpace(a.APIKey)
}

func (a *Account) GetProxyURL() string {
	if a == nil {
		return ""
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return strings.TrimSpace(a.ProxyURL)
}

func (a *Account) GetAccessToken() string {
	if a == nil {
		return ""
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return strings.TrimSpace(a.AccessToken)
}

func (a *Account) GetCustomHeaders() map[string]string {
	if a == nil {
		return nil
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return cloneStringMap(a.CustomHeaders)
}

// EffectiveAccountID 返回实际用于上游路由的工作区 ID:自定义请求头覆盖了
// Chatgpt-Account-Id 时以覆盖值为准(与 proxy/wsrelay 转发行为一致),
// 额度探测等旁路请求必须用它,否则统计的是与流量不同的空间。
func (a *Account) EffectiveAccountID() string {
	if a == nil {
		return ""
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.effectiveAccountIDLocked()
}

func (a *Account) effectiveAccountIDLocked() string {
	if v := openaiidentity.WorkspaceOverrideFromHeaders(a.CustomHeaders); v != "" {
		return v
	}
	return strings.TrimSpace(a.AccountID)
}

// CodexOAuthCredentials snapshots the bearer token and workspace for official
// Codex accounts. Legacy records have no upstream_type. Relay or agent identity
// records must not supply their credentials to an official OAuth-only endpoint.
func (a *Account) CodexOAuthCredentials() (token, workspace string) {
	if a == nil {
		return "", ""
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	upstream := strings.TrimSpace(a.UpstreamType)
	if (upstream != "" && !strings.EqualFold(upstream, "codex")) || strings.EqualFold(strings.TrimSpace(a.CodexAuthMode), CodexAuthModeAgentIdentity) {
		return "", ""
	}
	return strings.TrimSpace(a.AccessToken), a.effectiveAccountIDLocked()
}

// AccountIDOverridden 判断自定义请求头是否把流量导向了与 OAuth 身份不同的空间。
func (a *Account) AccountIDOverridden() bool {
	if a == nil {
		return false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	v := openaiidentity.WorkspaceOverrideFromHeaders(a.CustomHeaders)
	return v != "" && v != strings.TrimSpace(a.AccountID)
}

func clampInt(value, minValue, maxValue int) int {
	if value < minValue {
		return minValue
	}
	if value > maxValue {
		return maxValue
	}
	return value
}

func cloneInt64Ptr(v *int64) *int64 {
	if v == nil {
		return nil
	}
	cloned := *v
	return &cloned
}

func cloneInt64Slice(values []int64) []int64 {
	if len(values) == 0 {
		return []int64{}
	}
	cloned := make([]int64, len(values))
	copy(cloned, values)
	return cloned
}

func cloneStringSlice(values []string) []string {
	if len(values) == 0 {
		return []string{}
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

func cloneStringMap(values map[string]string) map[string]string {
	if len(values) == 0 {
		return nil
	}
	cloned := make(map[string]string, len(values))
	for key, value := range values {
		cloned[key] = value
	}
	return cloned
}

func stringMapEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for key, value := range a {
		if other, ok := b[key]; !ok || other != value {
			return false
		}
	}
	return true
}

func normalizeModelList(values []string) []string {
	if len(values) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		key := strings.ToLower(value)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, value)
	}
	if len(result) == 0 {
		return []string{}
	}
	sort.Slice(result, func(i, j int) bool {
		return strings.ToLower(result[i]) < strings.ToLower(result[j])
	})
	return result
}

func NormalizeOpenAIResponsesModels(values []string) []string {
	return normalizeModelList(values)
}

func NormalizeOpenAIResponsesBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = "https://api.openai.com"
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", fmt.Errorf("base_url 必须是完整的 http/https URL")
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https":
	default:
		return "", fmt.Errorf("base_url 仅支持 http/https")
	}
	parsed.RawQuery = ""
	parsed.Fragment = ""
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	return parsed.String(), nil
}

func OpenAIResponsesEndpoint(baseURL, suffix string) string {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	suffix = strings.TrimSpace(suffix)
	if suffix == "" {
		return baseURL
	}
	if !strings.HasPrefix(suffix, "/") {
		suffix = "/" + suffix
	}
	if strings.HasSuffix(strings.ToLower(baseURL), "/v1") && strings.HasPrefix(strings.ToLower(suffix), "/v1/") {
		return baseURL + strings.TrimPrefix(suffix, "/v1")
	}
	return baseURL + suffix
}

func normalizeAllowedAPIKeyIDs(values []int64) []int64 {
	if len(values) == 0 {
		return []int64{}
	}
	unique := make(map[int64]struct{}, len(values))
	result := make([]int64, 0, len(values))
	for _, value := range values {
		if value <= 0 {
			continue
		}
		if _, exists := unique[value]; exists {
			continue
		}
		unique[value] = struct{}{}
		result = append(result, value)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i] < result[j]
	})
	if len(result) == 0 {
		return []int64{}
	}
	return result
}

func reflectOptionalInt64Field(src any, fieldName string) *int64 {
	if src == nil || fieldName == "" {
		return nil
	}

	v := reflect.ValueOf(src)
	if !v.IsValid() {
		return nil
	}
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil
		}
		v = v.Elem()
	}
	if !v.IsValid() || v.Kind() != reflect.Struct {
		return nil
	}

	field := v.FieldByName(fieldName)
	if !field.IsValid() {
		return nil
	}

	if field.Kind() == reflect.Pointer {
		if field.IsNil() {
			return nil
		}
		field = field.Elem()
	}

	switch field.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		value := field.Int()
		return &value
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		value := int64(field.Uint())
		return &value
	case reflect.Float32, reflect.Float64:
		value := int64(field.Float())
		return &value
	case reflect.Struct:
		validField := field.FieldByName("Valid")
		if validField.IsValid() && validField.Kind() == reflect.Bool && !validField.Bool() {
			return nil
		}
		int64Field := field.FieldByName("Int64")
		if int64Field.IsValid() && int64Field.Kind() == reflect.Int64 {
			value := int64Field.Int()
			return &value
		}
	}

	return nil
}

// fastRandN 轻量级随机数（用于调度公平性，无需加密安全）
func fastRandN(n int) int {
	if n <= 0 {
		return 0
	}
	return rand.Intn(n)
}

func concurrencyLimitForTier(baseLimit int64, tier AccountHealthTier) int64 {
	if baseLimit <= 0 {
		baseLimit = 1
	}

	switch tier {
	case HealthTierHealthy:
		return baseLimit
	case HealthTierWarm:
		half := baseLimit / 2
		if half < 1 {
			return 1
		}
		return half
	case HealthTierRisky:
		return 1
	case HealthTierBanned:
		return 0
	default:
		if baseLimit >= 2 {
			return 2
		}
		return 1
	}
}

// KeepConcurrencyOnDegradeCredentialKey 是「降级不降并发」开关在凭据 JSON 中的键 (issue #772)。
const KeepConcurrencyOnDegradeCredentialKey = "keep_concurrency_on_degrade"

// tierConcurrencyLimitLocked 按健康层级折算并发上限;账号开启
// KeepConcurrencyOnDegrade 时 warm/risky 沿用基础并发,只有 banned 归零。
func (a *Account) tierConcurrencyLimitLocked(baseLimit int64, tier AccountHealthTier) int64 {
	if a.KeepConcurrencyOnDegrade && (tier == HealthTierWarm || tier == HealthTierRisky) {
		tier = HealthTierHealthy
	}
	return concurrencyLimitForTier(baseLimit, tier)
}

func defaultScoreBiasForPlan(planType string) int64 {
	switch NormalizePlanType(planType) {
	// k12 是教育版 team 工作区，行为与 team 一致 (issue #282)
	case "pro", "plus", "team", "k12":
		return 50
	default:
		return 0
	}
}

func tierPriority(tier AccountHealthTier) int {
	switch tier {
	case HealthTierHealthy:
		return 3
	case HealthTierWarm:
		return 2
	case HealthTierRisky:
		return 1
	default:
		return 0
	}
}

func (a *Account) healthTierLocked() AccountHealthTier {
	if a.HealthTier != "" {
		return a.HealthTier
	}
	if a.hasDispatchCredentialLocked() {
		return HealthTierHealthy
	}
	return HealthTierWarm
}

func (a *Account) recordLatencyLocked(latency time.Duration) {
	if latency <= 0 {
		return
	}

	latencyMs := float64(latency.Milliseconds())
	if latencyMs <= 0 {
		return
	}
	if a.LatencyEWMA == 0 {
		a.LatencyEWMA = latencyMs
		return
	}
	a.LatencyEWMA = a.LatencyEWMA*0.8 + latencyMs*0.2
}

// recordResultLocked 记录一次请求结果到滑动窗口（必须持有锁）
func (a *Account) recordResultLocked(success bool) {
	if success {
		a.RecentResults[a.RecentResultsIdx] = 1
	} else {
		a.RecentResults[a.RecentResultsIdx] = 0
	}
	a.RecentResultsIdx = (a.RecentResultsIdx + 1) % len(a.RecentResults)
	if a.RecentResultsCnt < len(a.RecentResults) {
		a.RecentResultsCnt++
	}
}

// recentSuccessRateLocked 计算滑动窗口成功率 (0.0 ~ 1.0)
func (a *Account) recentSuccessRateLocked() float64 {
	if a.RecentResultsCnt == 0 {
		return 1.0 // 无数据时返回 100%
	}
	var sum int
	for i := 0; i < a.RecentResultsCnt; i++ {
		sum += int(a.RecentResults[i])
	}
	return float64(sum) / float64(a.RecentResultsCnt)
}

// linearDecay 线性衰减：返回 base × max(0, 1 - elapsed/window)
func linearDecay(base float64, elapsed, window time.Duration) float64 {
	if elapsed >= window || window <= 0 {
		return 0
	}
	return base * (1.0 - float64(elapsed)/float64(window))
}

func (a *Account) schedulerBreakdownLocked(now time.Time) SchedulerBreakdown {
	breakdown := SchedulerBreakdown{}
	premium5hLimited := a.premium5hRateLimitedLocked(now)

	// 线性衰减惩罚：随时间平滑更无突变
	if !a.LastUnauthorizedAt.IsZero() {
		elapsed := now.Sub(a.LastUnauthorizedAt)
		breakdown.UnauthorizedPenalty = linearDecay(50, elapsed, 24*time.Hour)
	}
	if !a.LastRateLimitedAt.IsZero() {
		elapsed := now.Sub(a.LastRateLimitedAt)
		breakdown.RateLimitPenalty = linearDecay(22, elapsed, time.Hour)
	}
	if !a.LastTimeoutAt.IsZero() {
		elapsed := now.Sub(a.LastTimeoutAt)
		breakdown.TimeoutPenalty = linearDecay(18, elapsed, 15*time.Minute)
	}
	if !a.LastServerErrorAt.IsZero() {
		elapsed := now.Sub(a.LastServerErrorAt)
		breakdown.ServerPenalty = linearDecay(12, elapsed, 15*time.Minute)
	}

	breakdown.FailurePenalty = float64(clampInt(a.FailureStreak*6, 0, 24))
	if !premium5hLimited {
		breakdown.SuccessBonus = float64(clampInt(a.SuccessStreak*2, 0, 12))
	}

	// 经过验证的账号（累计请求 > 10 次）优先调度
	if !premium5hLimited && a.TotalRequests.Load() > 10 {
		breakdown.ProvenBonus = 20
	}

	// 滑动窗口成功率惩罚
	if a.RecentResultsCnt >= 5 { // 至少 5 次请求才统计
		rate := a.recentSuccessRateLocked()
		switch {
		case rate < 0.5:
			breakdown.SuccessRatePenalty = 15
		case rate < 0.75:
			breakdown.SuccessRatePenalty = 8
		}
	}

	if !a.skipsUsageWindowLimitsLocked() && a.UsagePercent7dValid && strings.EqualFold(a.PlanType, "free") {
		switch {
		case a.UsagePercent7d >= 100:
			breakdown.UsagePenalty7d = 40
		case a.UsagePercent7d >= 95:
			breakdown.UsagePenalty7d = 30
		case a.UsagePercent7d >= 85:
			breakdown.UsagePenalty7d = 18
		case a.UsagePercent7d >= 70:
			breakdown.UsagePenalty7d = 8
		}
	}

	switch {
	case a.LatencyEWMA >= 20000:
		breakdown.LatencyPenalty = 15
	case a.LatencyEWMA >= 10000:
		breakdown.LatencyPenalty = 8
	case a.LatencyEWMA >= 5000:
		breakdown.LatencyPenalty = 4
	}

	return breakdown
}

func (a *Account) premium5hUsageUrgencyBonusLocked(now time.Time) float64 {
	if !isPremium5hPlan(a.PlanType) {
		return 0
	}
	if !a.UsagePercent5hValid || a.Reset5hAt.IsZero() {
		return 0
	}
	if a.UsagePercent5h >= 100 || a.premium5hRateLimitedLocked(now) {
		return 0
	}
	if a.AccessToken == "" || a.Status == StatusError || a.HealthTier == HealthTierBanned {
		return 0
	}
	if atomic.LoadInt32(&a.DispatchPaused) != 0 || atomic.LoadInt32(&a.IntelligencePaused) != 0 {
		return 0
	}
	if a.Status == StatusCooldown && now.Before(a.CooldownUtil) {
		return 0
	}
	if a.usageExhaustedLocked() {
		return 0
	}

	timeRemaining := a.Reset5hAt.Sub(now)
	if timeRemaining <= 0 || timeRemaining > premium5hUrgencyWindow {
		return 0
	}

	quotaRemaining := 100 - a.UsagePercent5h
	if quotaRemaining <= premium5hUrgencyMinRemainingPct {
		return 0
	}

	timeFactor := 1 - float64(timeRemaining)/float64(premium5hUrgencyWindow)
	quotaFactor := quotaRemaining / premium5hUrgencyFullRemainingPct
	if quotaFactor > 1 {
		quotaFactor = 1
	}
	if quotaFactor < 0 {
		quotaFactor = 0
	}

	return premium5hUrgencyMaxBonus * timeFactor * quotaFactor
}

func (a *Account) premium7dUsageUrgencyBonusLocked(now time.Time) float64 {
	if !IsPlusOrHigherPlan(a.PlanType) {
		return 0
	}
	if !a.UsagePercent7dValid || a.Reset7dAt.IsZero() {
		return 0
	}
	if a.UsagePercent7d >= 100 {
		return 0
	}
	if a.AccessToken == "" || a.Status == StatusError || a.HealthTier == HealthTierBanned {
		return 0
	}
	if atomic.LoadInt32(&a.DispatchPaused) != 0 || atomic.LoadInt32(&a.IntelligencePaused) != 0 {
		return 0
	}
	if a.Status == StatusCooldown && now.Before(a.CooldownUtil) {
		return 0
	}

	timeRemaining := a.Reset7dAt.Sub(now)
	if timeRemaining <= 0 || timeRemaining > premium7dUrgencyWindow {
		return 0
	}

	quotaRemaining := 100 - a.UsagePercent7d
	if quotaRemaining <= premium7dUrgencyMinRemainingPct {
		return 0
	}

	timeFactor := 1 - float64(timeRemaining)/float64(premium7dUrgencyWindow)
	quotaFactor := quotaRemaining / premium7dUrgencyFullRemainingPct
	if quotaFactor > 1 {
		quotaFactor = 1
	}
	if quotaFactor < 0 {
		quotaFactor = 0
	}
	weightedQuotaFactor := 0.6 + 0.4*quotaFactor

	return premium7dUrgencyMaxBonus * timeFactor * weightedQuotaFactor
}

func (a *Account) effectiveBaseConcurrencyLocked(storeBaseLimit int64) int64 {
	if a.BaseConcurrencyOverride != nil && *a.BaseConcurrencyOverride > 0 {
		return *a.BaseConcurrencyOverride
	}
	if a.groupBaseConcurrency > 0 {
		return a.groupBaseConcurrency
	}
	// Claude 账号:无账号级/分组覆盖时回退到全局「并发会话窗口数」默认。
	if a.claudeSessionWindow > 0 {
		return a.claudeSessionWindow
	}
	if storeBaseLimit <= 0 {
		return 1
	}
	return storeBaseLimit
}

func (a *Account) dispatchBonusEligibleLocked(now time.Time, tier AccountHealthTier) bool {
	if tier != HealthTierHealthy && tier != HealthTierWarm {
		return false
	}
	if a.Status == StatusError {
		return false
	}
	if a.Status == StatusCooldown && now.Before(a.CooldownUtil) {
		return false
	}
	if a.healthTierLocked() == HealthTierBanned {
		return false
	}
	if a.usageExhaustedLocked() {
		return false
	}
	if a.quotaAutoPausedLocked(now) {
		return false
	}
	if !a.hasDispatchCredentialLocked() {
		return false
	}
	return true
}

func (a *Account) effectiveScoreBiasLocked(now time.Time, tier AccountHealthTier) int64 {
	if !a.dispatchBonusEligibleLocked(now, tier) {
		return 0
	}
	if a.ScoreBiasOverride != nil {
		return *a.ScoreBiasOverride
	}
	return defaultScoreBiasForPlan(a.PlanType)
}

// expiryUrgencyBonusLocked 在订阅快到期时给账号加分,促使调度器优先消耗它。
// <= 3d 紧急(+60) / <= 7d 警告(+25) / 其它(0)。已过期/free/api 不加分。
func (a *Account) expiryUrgencyBonusLocked(now time.Time) float64 {
	if a.SubscriptionExpiresAt.IsZero() {
		return 0
	}
	plan := strings.ToLower(strings.TrimSpace(a.PlanType))
	if plan == "" || plan == "free" || plan == "api" {
		return 0
	}
	remaining := a.SubscriptionExpiresAt.Sub(now)
	if remaining <= 0 {
		return 0
	}
	days := remaining.Hours() / 24
	switch {
	case days <= expiryUrgencyUrgentDays:
		return expiryUrgencyUrgentBonus
	case days <= expiryUrgencyWarnDays:
		return expiryUrgencyWarnBonus
	}
	return 0
}

func (a *Account) recomputeSchedulerLocked(baseLimit int64) {
	now := time.Now()
	breakdown := a.schedulerBreakdownLocked(now)
	score := 100.0 -
		breakdown.UnauthorizedPenalty -
		breakdown.RateLimitPenalty -
		breakdown.TimeoutPenalty -
		breakdown.ServerPenalty -
		breakdown.FailurePenalty -
		breakdown.UsagePenalty7d -
		breakdown.LatencyPenalty -
		breakdown.SuccessRatePenalty +
		breakdown.SuccessBonus +
		breakdown.ProvenBonus

	tier := HealthTierHealthy
	switch {
	case score < 60:
		tier = HealthTierRisky
	case score < 85:
		tier = HealthTierWarm
	}

	if a.LastFailureAt.After(a.LastSuccessAt) && !a.LastFailureAt.IsZero() && tier == HealthTierHealthy &&
		!a.isolatedTransportFailureLocked() {
		tier = HealthTierWarm
	}
	if !a.LastUnauthorizedAt.IsZero() && now.Sub(a.LastUnauthorizedAt) < 24*time.Hour && tier == HealthTierHealthy {
		tier = HealthTierWarm
	}
	if !a.skipsUsageWindowLimitsLocked() && a.UsagePercent7dValid && strings.EqualFold(a.PlanType, "free") {
		switch {
		case a.UsagePercent7d >= 95:
			tier = HealthTierRisky
		case a.UsagePercent7d >= 85 && tier == HealthTierHealthy:
			tier = HealthTierWarm
		}
	}
	if a.HealthTier == HealthTierBanned {
		tier = HealthTierBanned
	}
	if a.premium5hRateLimitedLocked(now) && tier != HealthTierBanned {
		tier = HealthTierRisky
	}
	if a.Status == StatusCooldown && a.CooldownReason == premium5hCooldownReason && tier != HealthTierBanned {
		tier = HealthTierRisky
	}
	if a.SkipWarmTier && tier == HealthTierWarm {
		tier = HealthTierHealthy
	}

	baseConcurrencyEffective := a.effectiveBaseConcurrencyLocked(baseLimit)
	scoreBiasEffective := a.effectiveScoreBiasLocked(now, tier)
	if a.dispatchBonusEligibleLocked(now, tier) {
		breakdown.UsageUrgencyBonus5h = a.premium5hUsageUrgencyBonusLocked(now)
		breakdown.UsageUrgencyBonus7d = a.premium7dUsageUrgencyBonusLocked(now)
		breakdown.ExpiryUrgencyBonus = a.expiryUrgencyBonusLocked(now)
	}
	dispatchScore := score + float64(scoreBiasEffective) + breakdown.UsageUrgencyBonus5h + breakdown.UsageUrgencyBonus7d + breakdown.ExpiryUrgencyBonus - a.quotaAutoPause5hGuardDispatchPenaltyLocked(now)

	a.HealthTier = tier
	a.SchedulerScore = score
	a.DispatchScore = dispatchScore
	a.ScoreBiasEffective = scoreBiasEffective
	a.BaseConcurrencyEffective = baseConcurrencyEffective
	a.DynamicConcurrencyLimit = a.quotaAutoPause5hGuardConcurrencyLimitLocked(a.tierConcurrencyLimitLocked(baseConcurrencyEffective, tier), now)
	a.DynamicConcurrencyLimit = a.smartPacingConcurrencyLimitLocked(a.DynamicConcurrencyLimit, now)
	if a.premium5hRateLimitedLocked(now) && a.DynamicConcurrencyLimit > 1 {
		a.DynamicConcurrencyLimit = 1
	}
	if a.isAntigravityAPILocked() && a.hasDispatchCredentialLocked() && a.DynamicConcurrencyLimit <= 0 {
		a.DynamicConcurrencyLimit = concurrencyLimitForTier(baseConcurrencyEffective, HealthTierHealthy)
		if a.DynamicConcurrencyLimit <= 0 {
			a.DynamicConcurrencyLimit = 1
		}
	}
}

func (a *Account) schedulerSnapshot(baseLimit int64) (AccountHealthTier, float64, float64, int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recomputeSchedulerLocked(baseLimit)
	return a.HealthTier, a.SchedulerScore, a.DispatchScore, a.DynamicConcurrencyLimit
}

// IsAvailable 检查账号是否可用
func (a *Account) IsAvailable() bool {
	// 原子标志优先：401 时瞬间置位，无需等锁即可拦截并发请求
	if atomic.LoadInt32(&a.Disabled) != 0 {
		return false
	}
	if atomic.LoadInt32(&a.DispatchPaused) != 0 || atomic.LoadInt32(&a.IntelligencePaused) != 0 {
		return false
	}

	a.mu.RLock()
	defer a.mu.RUnlock()

	return a.isAvailableLocked(time.Now())
}

// antigravityQuotaBlockReasonQuotaExhausted 是配额硬门禁对外暴露的类型化阻断原因
// （Spec §6.2 #2）。上层（proxy 边缘层）据此把「候选全被门禁阻断」映射为 429 +
// reason，而不是与容量满、鉴权失败混为一谈的 503。
const antigravityQuotaBlockReasonQuotaExhausted = "quota_exhausted"

// ErrQuotaExhausted 是「候选账号全因 Antigravity 配额硬门禁被阻断」的哨兵错误：
// 调用方用 errors.Is 识别后返回 429，而不是排队等待或 503。
var ErrQuotaExhausted = errors.New("antigravity account quota exhausted")

// antigravityQuotaBlockReasonLocked 返回账号级的类型化阻断原因，未阻断时为空串。
//
// Locked 语义：调用方必须已持有 a.mu（读锁或写锁）。谓词本身纯内存只读，不做 I/O、
// 不起 goroutine（Spec §3.3）。阻断判定与选号决策落在同一次账号临界区内，两者之间
// 没有可插入其他决策的时间窗（原子线性化）。
func (a *Account) antigravityQuotaBlockReasonLocked(now time.Time) string {
	exhausted, _, _ := a.IsAntigravityQuotaExhaustedLocked(now)
	if exhausted {
		return antigravityQuotaBlockReasonQuotaExhausted
	}
	return ""
}

// antigravityAccountQuotaBlocked 是自锁封装的阻断查询，供锁外的选号入口复检使用。
// nil 账号与未命中的账号都返回 false。
func antigravityAccountQuotaBlocked(acc *Account) bool {
	if acc == nil {
		return false
	}
	acc.mu.RLock()
	defer acc.mu.RUnlock()
	return acc.antigravityQuotaBlockReasonLocked(time.Now()) != ""
}

func (a *Account) isAvailableLocked(now time.Time) bool {
	// 配额硬门禁先于 Antigravity 的鉴权豁免分支求值：401 窄恢复（unauthorized
	// cooldown）只豁免鉴权类围栏，绝不豁免配额事实（Spec §3.3 优先级）。
	if a.antigravityQuotaBlockReasonLocked(now) != "" {
		return false
	}
	if a.Status == StatusError {
		return false
	}
	if a.isAntigravityAPILocked() {
		now := time.Now()
		if a.Status == StatusCooldown && now.Before(a.CooldownUtil) {
			return a.antigravityUnauthorizedRecoveryLocked(now)
		}
		if a.healthTierLocked() == HealthTierBanned && !a.antigravityUnauthorizedRecoveryLocked(now) {
			return false
		}
		return a.hasDispatchCredentialLocked()
	}
	if a.healthTierLocked() == HealthTierBanned {
		return false
	}
	if a.Status == StatusCooldown && now.Before(a.CooldownUtil) {
		return false
	}
	// IgnoreUsageLimitStatus only protects an already active continuation;
	// fresh sessions remain fenced by the latest local usage observation.
	if a.usageWindowBlocksFreshDispatchLocked(now) {
		return false
	}
	if a.quotaAutoPausedLocked(now) {
		return false
	}
	// 冷却期过了自动恢复
	if a.Status == StatusCooldown && !now.Before(a.CooldownUtil) {
		return a.hasDispatchCredentialLocked()
	}
	return a.hasDispatchCredentialLocked()
}

func normalizeQuotaAutoPauseThreshold(value float64) float64 {
	switch {
	case value <= 0:
		return 0
	case value > 1:
		return 1
	default:
		return value
	}
}

const (
	defaultAutoPause5hGuardBandPercent = 5.0
	defaultAutoPause5hGuardConcurrency = 1
	maxAutoPause5hGuardDispatchPenalty = 50.0

	defaultSmartPacingMinConcurrency = 1
	smartPacingWindow5h              = 5 * time.Hour
	smartPacingWindow7d              = 7 * 24 * time.Hour
)

func normalizeSmartPacingMinConcurrency(value int) int {
	if value < 1 {
		return 1
	}
	if value > 1000 {
		return 1000
	}
	return value
}

// parseSmartPacingWindows 解析 "5h,7d" 形式，返回是否对 5h / 7d 窗口配速。
// 空或非法一律回退为两个窗口都启用。
func parseSmartPacingWindows(raw string) (bool, bool) {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return true, true
	}
	var w5h, w7d bool
	for _, part := range strings.Split(raw, ",") {
		switch strings.TrimSpace(part) {
		case "5h":
			w5h = true
		case "7d":
			w7d = true
		}
	}
	if !w5h && !w7d {
		return true, true
	}
	return w5h, w7d
}

// 长窗口(7d 槽)周期识别：free/team plan 的限流长窗口实为月窗(约 30 天 = 2592000s)，
// 而非 plus/pro 的周窗(7 天 = 604800s)。用 28–31 天容差兼容服务端的轻微抖动。
const (
	monthlyWindowMinSeconds int64 = 28 * 24 * 60 * 60
	monthlyWindowMaxSeconds int64 = 31 * 24 * 60 * 60
)

func isMonthlyWindowSeconds(sec int64) bool {
	return sec >= monthlyWindowMinSeconds && sec <= monthlyWindowMaxSeconds
}

// IsMonthlyWindowSeconds 判断窗口周期是否属月窗(28–31 天，含 2592000 精确值)。
// 导出供 proxy 层的 wham/header 窗口分类复用，保证判据单一真源。
func IsMonthlyWindowSeconds(sec int64) bool {
	return isMonthlyWindowSeconds(sec)
}

// normalizeSmartPacingWindows 归一化为规范字符串（用于持久化与展示）。
func normalizeSmartPacingWindows(raw string) string {
	w5h, w7d := parseSmartPacingWindows(raw)
	switch {
	case w5h && w7d:
		return "5h,7d"
	case w5h:
		return "5h"
	default:
		return "7d"
	}
}

// smartPacingRatio 计算某窗口的"配速比" = 可持续速率 / 自然速率。
//
//	可持续速率 = 剩余配额% / 剩余时间
//	自然速率   = 100% / 窗口长度（把整窗配额均匀铺满整段窗口的速率）
//	ratio      = 剩余配额% × 窗口长度 / (100 × 剩余时间)
//
// ratio >= 1 表示未超前燃烧（无需限速）；ratio < 1 表示烧太快，需按比例压并发。
// ok=false 表示用量/重置信号无效或窗口已翻新，此时不介入。
func smartPacingRatio(usage float64, valid bool, resetAt time.Time, window time.Duration, now time.Time) (float64, bool) {
	if !valid || resetAt.IsZero() || window <= 0 {
		return 0, false
	}
	remainingTime := resetAt.Sub(now)
	if remainingTime <= 0 {
		return 0, false
	}
	remainingPct := 100 - usage
	if remainingPct <= 0 {
		// 已耗尽，交给限流/自动暂停逻辑处理，配速不越权。
		return 0, false
	}
	sustainable := remainingPct / remainingTime.Seconds()
	natural := 100.0 / window.Seconds()
	if natural <= 0 {
		return 0, false
	}
	return sustainable / natural, true
}

// window7dDurationLocked 返回长窗口(7d 槽)用于配速的周期时长：已知真实长度(team 月窗)时
// 用真实值，否则回退到默认 7 天。调用方须持有 a.mu。
func (a *Account) window7dDurationLocked() time.Duration {
	if a.Window7dSeconds > 0 {
		return time.Duration(a.Window7dSeconds) * time.Second
	}
	return smartPacingWindow7d
}

func normalizeAutoPause5hGuardBandPercent(value float64) float64 {
	if value < 0 {
		return 0
	}
	if value > 100 {
		return 100
	}
	return value
}

func normalizeAutoPause5hGuardConcurrency(value int) int {
	if value < 0 {
		return 0
	}
	if value > 1000 {
		return 1000
	}
	return value
}

func quotaAutoPausedByWindow(usage float64, valid bool, resetAt time.Time, threshold float64, disabled bool, now time.Time) bool {
	if disabled || threshold <= 0 || !valid {
		return false
	}
	if !resetAt.IsZero() && !now.Before(resetAt) {
		return false
	}
	return usage/100 >= threshold
}

func (a *Account) quotaAutoPause5hGuardConcurrencyLimitLocked(limit int64, now time.Time) int64 {
	if limit <= 1 || a.AutoPause5hDisabled || a.effectiveAutoPause5h <= 0 || !a.UsagePercent5hValid || a.autoPause5hGuardBandPercent <= 0 || a.autoPause5hGuardConcurrency <= 0 {
		return limit
	}
	// 积分顶替时自动暂停不生效（见 quotaAutoPausedLocked），护栏带也随之让位。
	if a.creditSkipsUsageWindowLocked() {
		return limit
	}
	if !a.Reset5hAt.IsZero() && !now.Before(a.Reset5hAt) {
		return limit
	}

	remainingPercent := a.effectiveAutoPause5h*100 - a.UsagePercent5h
	if remainingPercent <= 0 {
		return 0
	}
	if remainingPercent <= a.autoPause5hGuardBandPercent && limit > int64(a.autoPause5hGuardConcurrency) {
		return int64(a.autoPause5hGuardConcurrency)
	}
	return limit
}

// smartPacingConcurrencyLimitLocked 智能配速（issue #312）：当账号在某个用量窗口内
// "燃烧过快"（已用比例超过按时间匀速的应用比例）时，按可持续速率与自然速率之比缩放
// 并发上限，让剩余配额平滑用到窗口重置那一刻，而不是提前撞到 5h/7d 限流。
// 只在有有效用量信号 + 重置时间时介入；5h/7d 两个窗口取更严格（更小）的比值。
func (a *Account) smartPacingConcurrencyLimitLocked(limit int64, now time.Time) int64 {
	if !a.smartPacingEnabled || limit <= 1 {
		return limit
	}
	floor := int64(a.smartPacingMinConcurrency)
	if floor < 1 {
		floor = 1
	}
	if floor >= limit {
		return limit
	}

	ratio := 1.0
	if a.smartPacingWindows5h {
		if r, ok := smartPacingRatio(a.UsagePercent5h, a.UsagePercent5hValid, a.Reset5hAt, smartPacingWindow5h, now); ok && r < ratio {
			ratio = r
		}
	}
	if a.smartPacingWindows7d {
		// 用长窗口的真实周期(team 为月窗)算自然速率，避免月窗被当 7 天导致过度限流。
		if r, ok := smartPacingRatio(a.UsagePercent7d, a.UsagePercent7dValid, a.Reset7dAt, a.window7dDurationLocked(), now); ok && r < ratio {
			ratio = r
		}
	}
	if ratio >= 1 {
		return limit
	}

	scaled := int64(math.Ceil(float64(limit) * ratio))
	if scaled < floor {
		scaled = floor
	}
	if scaled > limit {
		scaled = limit
	}
	return scaled
}

func (a *Account) quotaAutoPause5hGuardDispatchPenaltyLocked(now time.Time) float64 {
	if a.AutoPause5hDisabled || a.effectiveAutoPause5h <= 0 || !a.UsagePercent5hValid || a.autoPause5hGuardBandPercent <= 0 || a.autoPause5hGuardConcurrency <= 0 {
		return 0
	}
	if a.creditSkipsUsageWindowLocked() {
		return 0
	}
	if !a.Reset5hAt.IsZero() && !now.Before(a.Reset5hAt) {
		return 0
	}

	remainingPercent := a.effectiveAutoPause5h*100 - a.UsagePercent5h
	if remainingPercent <= 0 || remainingPercent > a.autoPause5hGuardBandPercent {
		return 0
	}
	progress := (a.autoPause5hGuardBandPercent - remainingPercent) / a.autoPause5hGuardBandPercent
	return progress * maxAutoPause5hGuardDispatchPenalty
}

func (a *Account) quotaAutoPausedLocked(now time.Time) bool {
	return a.quotaAutoPauseWindowLocked(now) != ""
}

// quotaAutoPauseWindowLocked uses the scheduler's effective thresholds, including
// inherited group/global settings. Prefer the weekly window when both pause.
func (a *Account) quotaAutoPauseWindowLocked(now time.Time) string {
	// 积分顶替限流开着且当下确有积分时，自动暂停让位：阈值最高只到 100%，照常按阈值
	// 停调度的话，窗口永远走不到「打满后改扣积分」那一步，账号级开关形同虚设（issue #791）。
	// 积分归零或工作区 hard-stop 后 creditSkipsUsageWindowLocked 转 false，阈值恢复生效。
	if a.creditSkipsUsageWindowLocked() {
		return ""
	}
	if quotaAutoPausedByWindow(a.UsagePercent7d, a.UsagePercent7dValid, a.Reset7dAt, a.effectiveAutoPause7d, a.AutoPause7dDisabled, now) {
		return "7d"
	}
	if quotaAutoPausedByWindow(a.UsagePercent5h, a.UsagePercent5hValid, a.Reset5hAt, a.effectiveAutoPause5h, a.AutoPause5hDisabled, now) {
		return "5h"
	}
	return ""
}

// GetQuotaAutoPauseWindow returns the window responsible for an automatic pause.
func (a *Account) GetQuotaAutoPauseWindow() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.quotaAutoPauseWindowLocked(time.Now())
}

func (a *Account) recomputeEffectiveAutoPause(s *Store) {
	a.effectiveAutoPause5h = resolveEffectiveThreshold(a.AutoPause5hThreshold, a.GroupIDs, s, true)
	a.effectiveAutoPause7d = resolveEffectiveThreshold(a.AutoPause7dThreshold, a.GroupIDs, s, false)
	if s != nil {
		a.autoPause5hGuardBandPercent = s.GetAutoPause5hGuardBandPercent()
		a.autoPause5hGuardConcurrency = s.GetAutoPause5hGuardConcurrency()
		a.smartPacingEnabled = s.GetSmartPacingEnabled()
		a.smartPacingMinConcurrency = s.GetSmartPacingMinConcurrency()
		a.smartPacingWindows5h, a.smartPacingWindows7d = parseSmartPacingWindows(s.GetSmartPacingWindows())
	} else {
		a.autoPause5hGuardBandPercent = defaultAutoPause5hGuardBandPercent
		a.autoPause5hGuardConcurrency = defaultAutoPause5hGuardConcurrency
		a.smartPacingEnabled = false
		a.smartPacingMinConcurrency = defaultSmartPacingMinConcurrency
		a.smartPacingWindows5h = true
		a.smartPacingWindows7d = true
	}
}

func resolveEffectiveThreshold(accountThreshold float64, groupIDs []int64, s *Store, is5h bool) float64 {
	if accountThreshold > 0 {
		return accountThreshold
	}
	if s == nil {
		return 0
	}
	var best float64
	for _, gid := range groupIDs {
		t5h, t7d := s.getGroupAutoPauseThresholds(gid)
		var t float64
		if is5h {
			t = t5h
		} else {
			t = t7d
		}
		if t > 0 && (best == 0 || t < best) {
			best = t
		}
	}
	if best > 0 {
		return best
	}
	if is5h {
		return s.GetGlobalAutoPause5hThreshold()
	}
	return s.GetGlobalAutoPause7dThreshold()
}

func (a *Account) recomputeEffectiveGroupBaseConcurrency(s *Store) {
	a.groupBaseConcurrency = resolveGroupBaseConcurrency(a.GroupIDs, s)
}

func resolveGroupBaseConcurrency(groupIDs []int64, s *Store) int64 {
	if s == nil {
		return 0
	}
	var best int64
	for _, groupID := range groupIDs {
		value, ok := s.getGroupBaseConcurrencyOverride(groupID)
		if ok && value > 0 && (best == 0 || value < best) {
			best = value
		}
	}
	return best
}

// creditsBalanceValue 解析 wham/usage 返回的积分余额字符串（形如 "1000.0000000000"）。
// 解析不出来按 0 处理——余额读不懂就当没有，不拿它去放行调度。
func creditsBalanceValue(raw string) float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil {
		return 0
	}
	return v
}

// isWorkspaceCreditHardStop 判断 rate_limit_reached_type 是否为 workspace 级别的强制停止信号。
// 官方 Codex 客户端中：
// - workspace_owner_credits_depleted
// - workspace_member_credits_depleted
// - workspace_owner_usage_limit_reached
// - workspace_member_usage_limit_reached
// 这些均属于工作区级配额耗尽或达到上限的权威 hard-stop，不能用积分顶替。
func isWorkspaceCreditHardStop(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "workspace_owner_credits_depleted",
		"workspace_member_credits_depleted",
		"workspace_owner_usage_limit_reached",
		"workspace_member_usage_limit_reached":
		return true
	default:
		return false
	}
}

// creditsAvailableLocked 判断账号当前是否还有可花的积分（需持有 mu 读锁）。
//
// CreditsValid=false 表示 wham 探针还没跑过、余额未知，这里按「没有积分」处理：
// 宁可白等一个用量窗口，也不要把请求送进注定 429 的账号。
//
// 判定顺序：
// 1. 未探测或标记无效 -> false
// 2. workspace hard-stop (spend_control.reached=true 或 rate_limit_reached_type 耗尽/超限) -> false
// 3. 上游 overage_limit_reached (兼容旧上游) -> false
// 4. unlimited=false 且余额已知为 0 -> false（刚花掉最后一分积分的那次响应）
// 5. unlimited=true 或 has_credits=true -> true (官方 Codex 明确允许 has_credits=true 且 balance 隐藏)
func (a *Account) creditsAvailableLocked() bool {
	if !a.CreditsValid {
		return false
	}
	if a.CreditsSpendControlValid && a.CreditsSpendControlReached {
		return false
	}
	if isWorkspaceCreditHardStop(a.CreditsRateLimitReachedType) {
		return false
	}
	if a.CreditsOverageLimitReached {
		return false
	}
	if a.CreditsUnlimited {
		return true
	}
	if a.CreditsBalanceKnown && creditsBalanceValue(a.CreditsBalance) <= 0 {
		return false
	}
	return a.CreditsHasCredits
}

// creditSkipsUsageWindowLocked 判断是否用积分顶替用量窗口限流。
//
// 两个开关只是「授权用积分顶」，真正放行还要求当下确实有积分可花：Codex 的行为是
// 套餐额度用尽后转为消耗积分，积分归零就该恢复成真实限流，否则调度会一直把请求
// 送给一个必然 429 的账号。
func (a *Account) creditSkipsUsageWindowLocked() bool {
	if !(a.CreditEnabled && a.CreditSkipUsageWindow) {
		return false
	}
	return a.creditsAvailableLocked()
}

// UsingCredits 报告账号是否正在用积分顶替用量窗口限流。
//
// 这是与 RuntimeStatus 并列的独立信号，不是一种状态值：账号此刻的状态仍是 active
// （确实可调度），这个标记只是解释「为什么窗口打满了还可用」。前端据此在状态徽章
// 旁边并列一个「使用积分」徽章。
func (a *Account) UsingCredits() bool {
	if a == nil {
		return false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.usingCreditsLocked(time.Now())
}

// usingCreditsLocked 判断账号是否正处于「用积分顶替限流」状态：用量窗口本身已打满
// （没有积分的话此刻就是 rate_limited / usage_exhausted），但积分可用所以仍在调度中。
//
// 上游驱动的 cooldown（真实 429）与 error 优先：真的被拒说明积分没顶住，
// 此时状态已是限流/错误，不该再声称在用积分顶。
func (a *Account) usingCreditsLocked(now time.Time) bool {
	if !(a.CreditEnabled && a.CreditSkipUsageWindow) || !a.creditsAvailableLocked() {
		return false
	}
	if a.Status == StatusError {
		return false
	}
	// 上游驱动的 cooldown（真实 429）优先：真被拒说明积分没顶住。但本地用量窗口判罚
	// 产生的 cooldown 不算——那正是积分要顶替的东西，一刀切会让徽章在最常见的场景
	// （发现账号限流了才去开开关）永远不出现。
	if a.Status == StatusCooldown && now.Before(a.CooldownUtil) && !a.usageWindowCooldownLocked() {
		return false
	}
	// 三条用量窗口限流路径都算：Free 7d 耗尽、premium 5h 打满、以及全套餐通用的
	// 7d 打满（MarkUsage7dRateLimited 那条）。少算哪条，那条就会显示成普通 active。
	return a.rawUsageExhaustedLocked() ||
		a.rawPremium5hRateLimitedLocked(now) ||
		a.rawUsageWindow7dExhaustedLocked(now)
}

// rawUsageExhaustedLocked 是不考虑任何跳过开关的 Free 7d 用量耗尽判定。
func (a *Account) rawUsageExhaustedLocked() bool {
	return a.UsagePercent7dValid && strings.EqualFold(a.PlanType, "free") && a.UsagePercent7d >= 100
}

// usageWindowCooldownLocked 判断当前 cooldown 是否由本地用量窗口判罚产生，而非上游 429。
//
// 两者共用 "rate_limited" 这个 reason，光看 reason 分不开。可靠的区分点是判罚时长：
// MarkUsage7dRateLimited 直接把 CooldownUtil 设成 Reset7dAt，而上游 429 的冷却时长
// 来自 Retry-After / 限流决策，不会正好落在 7d 重置时刻上。留 2s 容差吸收计算抖动。
//
// premium 5h 判罚（rate_limited_5h）只由响应头 / WHAM 观测落下——/responses 真 429 的
// 5h 冷却记的是 ResponsesRateLimitedCooldownReason——所以按 reason 即可认定为本地判罚。
// 漏掉它时，Plus/Pro 先撞 5h 再开积分开关，就得干等到 5h 重置（issue #791）。
func (a *Account) usageWindowCooldownLocked() bool {
	if a.Status != StatusCooldown {
		return false
	}
	switch a.CooldownReason {
	case premium5hCooldownReason:
		return true
	case "rate_limited", "rate_limited_7d", "usage_limited", "usage_limit":
	default:
		return false
	}
	if a.Reset7dAt.IsZero() {
		return false
	}
	drift := a.CooldownUtil.Sub(a.Reset7dAt)
	return drift > -2*time.Second && drift < 2*time.Second
}

// UsageWindowCooldown 报告当前 cooldown 是否由本地用量窗口判罚产生。
func (a *Account) UsageWindowCooldown() bool {
	if a == nil {
		return false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.usageWindowCooldownLocked()
}

// rawUsageWindow7dExhaustedLocked 判断 7d 窗口是否打满到会被 MarkUsage7dRateLimited
// 判罚的程度（与那里的条件对齐：重置时间已过就不再判罚）。
func (a *Account) rawUsageWindow7dExhaustedLocked(now time.Time) bool {
	if !a.UsagePercent7dValid || a.UsagePercent7d < 100 {
		return false
	}
	return a.Reset7dAt.IsZero() || a.Reset7dAt.After(now)
}

// usageWindowBlocksFreshDispatchLocked keeps WHAM-reported usage limits out
// of the fresh-request pool. IgnoreUsageLimitStatus is intentionally not
// applied here: it is a continuation escape hatch, not permission to start a
// new turn on an account whose usage window is already full.
func (a *Account) usageWindowBlocksFreshDispatchLocked(now time.Time) bool {
	if a.creditSkipsUsageWindowLocked() {
		return false
	}
	return a.rawUsageExhaustedLocked() ||
		a.rawPremium5hRateLimitedLocked(now) ||
		a.rawUsageWindow7dExhaustedLocked(now)
}

func (a *Account) usageLimitContinuationEligibleLocked(now time.Time) bool {
	if !a.ignoreUsageLimitStatus {
		return false
	}
	if atomic.LoadInt32(&a.Disabled) != 0 || (atomic.LoadInt32(&a.DispatchPaused) != 0 || atomic.LoadInt32(&a.IntelligencePaused) != 0) {
		return false
	}
	if a.Status == StatusError || a.healthTierLocked() == HealthTierBanned ||
		!a.usageWindowBlocksFreshDispatchLocked(now) {
		return false
	}

	// A local WHAM/window observation may be stale relative to an in-flight
	// Responses turn. A real upstream 429 is authoritative evidence that a new
	// request is rejected, so it must not be bypassed.
	if a.Status == StatusCooldown && now.Before(a.CooldownUtil) {
		if a.usageWindowCooldownLocked() {
			return true
		}
		return false
	}
	return true
}

// UsageLimitContinuationEligible reports whether a caller that has already
// established an authoritative Codex turn may retain this account despite a
// WHAM-reported usage window limit. Callers must separately prove turn
// continuity; this method deliberately rejects actual upstream cooldowns.
func (a *Account) UsageLimitContinuationEligible() bool {
	if a == nil {
		return false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.usageLimitContinuationEligibleLocked(time.Now())
}

// FreshDispatchUsageLimited reports whether this otherwise dispatchable
// account is blocked specifically by a usage-limit observation. It lets API
// handlers return 429 instead of misreporting an exhausted pool as 503.
func (a *Account) FreshDispatchUsageLimited() bool {
	if a == nil || atomic.LoadInt32(&a.Disabled) != 0 || (atomic.LoadInt32(&a.DispatchPaused) != 0 || atomic.LoadInt32(&a.IntelligencePaused) != 0) {
		return false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	now := time.Now()
	if a.Status == StatusError || a.healthTierLocked() == HealthTierBanned || !a.hasDispatchCredentialLocked() {
		return false
	}
	if a.usageWindowBlocksFreshDispatchLocked(now) {
		return true
	}
	return a.Status == StatusCooldown && now.Before(a.CooldownUtil) && isUsageLimitCooldownReason(a.CooldownReason)
}

// QuotaAutoPaused reports whether this otherwise dispatchable account is
// fenced only by its configured 5h/7d auto-pause threshold. The decision uses
// valid usage windows, thresholds and reset times alone. Manually disabled or
// paused accounts, accounts without credentials, errors, bans and plain
// concurrency saturation are not quota pauses. Unlike a local 100% WHAM
// observation, the threshold fence has no continuation exception: every
// scheduler path rejects the account until its window resets.
func (a *Account) QuotaAutoPaused() bool {
	if a == nil || atomic.LoadInt32(&a.Disabled) != 0 || atomic.LoadInt32(&a.DispatchPaused) != 0 {
		return false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.Status == StatusError || a.healthTierLocked() == HealthTierBanned || !a.hasDispatchCredentialLocked() {
		return false
	}
	return a.quotaAutoPausedLocked(time.Now())
}

func (a *Account) recomputeEffectiveIgnoreUsageLimitStatus(global bool) {
	if a.IgnoreUsageLimitStatusOverride != nil {
		a.ignoreUsageLimitStatus = *a.IgnoreUsageLimitStatusOverride
		return
	}
	a.ignoreUsageLimitStatus = global
}

func (a *Account) skipsUsageWindowLimitsLocked() bool {
	return a.creditSkipsUsageWindowLocked() || a.ignoreUsageLimitStatus
}

// IgnoresUsageLimitStatus reports whether usage-window percentages are
// informational for this account and Responses outcomes decide availability.
func (a *Account) IgnoresUsageLimitStatus() bool {
	if a == nil {
		return false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.ignoreUsageLimitStatus
}

// GetIgnoreUsageLimitStatusOverride returns the account override. nil means
// the account follows the global setting.
func (a *Account) GetIgnoreUsageLimitStatusOverride() *bool {
	if a == nil {
		return nil
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.IgnoreUsageLimitStatusOverride == nil {
		return nil
	}
	value := *a.IgnoreUsageLimitStatusOverride
	return &value
}

// SkipsUsageWindowLimits 判断账号是否应跳过 5h/7d 用量窗口触发的本地限流。
func (a *Account) SkipsUsageWindowLimits() bool {
	if a == nil {
		return false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.skipsUsageWindowLimitsLocked()
}

// usageExhaustedLocked 判断 Free 账号 7d 用量是否已耗尽（需持有 mu 读锁）
func (a *Account) usageExhaustedLocked() bool {
	if a.skipsUsageWindowLimitsLocked() {
		return false
	}
	return a.rawUsageExhaustedLocked()
}

// NeedsRefresh 检查 AT 是否需要刷新（过期前 5 分钟刷新）
func (a *Account) NeedsRefresh() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return time.Until(a.ExpiresAt) < 5*time.Minute
}

// SetCooldown 设置冷却时间
func (a *Account) SetCooldown(duration time.Duration) {
	a.SetCooldownUntil(time.Now().Add(duration), "")
}

// SetCooldownWithReason 设置冷却时间（带原因）
func (a *Account) SetCooldownWithReason(duration time.Duration, reason string) {
	a.SetCooldownUntil(time.Now().Add(duration), reason)
}

// SetCooldownUntil 设置冷却结束时间（带原因）
func (a *Account) SetCooldownUntil(until time.Time, reason string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.setCooldownUntilLocked(until, reason)
}

func (a *Account) setCooldownUntilLocked(until time.Time, reason string) {
	a.transientRateLimitUntil = time.Time{}
	if a.transientRateLimitTimer != nil {
		a.transientRateLimitTimer.Stop()
		a.transientRateLimitTimer = nil
	}
	a.Status = StatusCooldown
	a.CooldownUtil = until
	a.CooldownReason = reason
	switch reason {
	case "unauthorized":
		a.HealthTier = HealthTierBanned
	case "rate_limited_5h", ResponsesRateLimitedCooldownReason:
		if a.HealthTier != HealthTierBanned {
			a.HealthTier = HealthTierRisky
		}
	case "rate_limited", "rate_limited_7d", "usage_limited", "usage_limit":
		if a.healthTierLocked() == HealthTierHealthy {
			a.HealthTier = HealthTierWarm
		} else {
			a.HealthTier = HealthTierRisky
		}
	default:
		if a.HealthTier == "" {
			a.HealthTier = HealthTierWarm
		}
	}
}

// GetCooldownReason 获取冷却原因
func (a *Account) GetCooldownReason() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.CooldownReason
}

func (a *Account) GetCooldownSnapshot() (string, time.Time) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.CooldownReason, a.CooldownUtil
}

// HasActiveCooldown 检查账号是否仍处于冷却期
func (a *Account) HasActiveCooldown() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.Status == StatusCooldown && time.Now().Before(a.CooldownUtil)
}

// IsBanned 检查账号是否处于强隔离状态
func (a *Account) IsBanned() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.healthTierLocked() == HealthTierBanned
}

// ModelCatalogEligible reports only durable account gates used by /v1/models.
// It intentionally ignores active request count, short cooldowns and transient
// rate limits so a client model menu does not flicker under load.
func (a *Account) ModelCatalogEligible() bool {
	if a == nil || atomic.LoadInt32(&a.Disabled) != 0 {
		return false
	}
	if a.IsAntigravityAPI() {
		if atomic.LoadInt32(&a.DispatchPaused) != 0 || atomic.LoadInt32(&a.IntelligencePaused) != 0 {
			return false
		}
		a.mu.RLock()
		defer a.mu.RUnlock()
		if a.Status == StatusError || a.AntigravityHardBlocked ||
			(a.healthTierLocked() == HealthTierBanned && !a.antigravityUnauthorizedRecoveryLocked(time.Now())) {
			return false
		}
		return a.hasDispatchCredentialLocked()
	}
	if atomic.LoadInt32(&a.DispatchPaused) != 0 || atomic.LoadInt32(&a.IntelligencePaused) != 0 {
		return false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.Status == StatusError || a.healthTierLocked() == HealthTierBanned {
		return false
	}
	// Legacy Codex Free windows are an account availability gate. Grok billing
	// is represented separately by an explicit, fresh exhausted fact; a lone
	// 100% percentage must not override PAYG/prepaid semantics.
	if !a.isGrokAPILocked() && a.usageExhaustedLocked() {
		return false
	}
	return a.hasDispatchCredentialLocked()
}

// RuntimeStatus 返回运行时状态字符串（供 admin API 使用）
func (a *Account) RuntimeStatus() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.runtimeStatusLocked(time.Now())
}

// runtimeStatusLocked returns the public runtime status while the caller
// holds a.mu for reading or writing.
func (a *Account) runtimeStatusLocked(now time.Time) string {
	if a.healthTierLocked() == HealthTierBanned {
		return "unauthorized"
	}
	// 工作区停用等硬错误必须压过用量窗口限流。Team/K12 座位经常先处于
	// 5h/7d 100%，再被 deactivated_workspace 联动标错；若限流徽章优先，
	// 列表会继续显示「限流」，看起来像还会恢复。
	if a.Status == StatusError {
		return "error"
	}
	// 用积分顶替限流时，显示仍是限流：用量窗口客观上确实打满了，谎称 active 会让人
	// 以为额度没用完。真正的差别由并列的 UsingCredits 标记表达——前端在限流徽章后面
	// 挂一个积分徽章，而调度侧（IsAvailable / 冷却）走的是被抑制后的判定，账号照常参与调度。
	if a.usingCreditsLocked(now) {
		if a.rawUsageExhaustedLocked() {
			return "usage_exhausted"
		}
		return "rate_limited"
	}
	// 后台状态必须与新请求调度语义一致。ignore_usage_limit_status 仅允许
	// 已绑定且携带 turn-state 的活跃轮次续传，不会让新轮次绕过 WHAM 100%；
	// 因此这里使用同一份 fresh-dispatch 判定，避免账号显示 active 却无法调度。
	if a.usageWindowBlocksFreshDispatchLocked(now) && a.rawUsageExhaustedLocked() {
		return "usage_exhausted"
	}
	if a.usageWindowBlocksFreshDispatchLocked(now) {
		return "rate_limited"
	}
	switch a.Status {
	case StatusError:
		return "error"
	case StatusCooldown:
		if now.Before(a.CooldownUtil) {
			if a.CooldownReason != "" {
				return a.CooldownReason
			}
			return "cooldown"
		}
		if a.hasDispatchCredentialLocked() {
			if a.quotaAutoPausedLocked(now) {
				return "quota_paused"
			}
			return "active" // 冷却过期，已恢复
		}
		if a.RefreshToken != "" {
			return "refreshing"
		}
		return "error"
	default:
		if a.hasDispatchCredentialLocked() && a.quotaAutoPausedLocked(now) {
			return "quota_paused"
		}
		if a.hasDispatchCredentialLocked() {
			return "active"
		}
		if a.RefreshToken != "" && a.ErrorMsg == "" {
			return "refreshing"
		}
		return "error"
	}
}

// GetAccountListRuntimeSnapshot returns every runtime field needed by the
// cached admin list under a single read lock. It intentionally consumes the
// scheduler's maintained values rather than invoking recomputeSchedulerLocked
// for every account during a list-cache rebuild.
func (a *Account) GetAccountListRuntimeSnapshot() AccountListRuntimeSnapshot {
	if a == nil {
		return AccountListRuntimeSnapshot{}
	}
	a.mu.RLock()
	defer a.mu.RUnlock()

	now := time.Now()
	return AccountListRuntimeSnapshot{
		Status:                  a.runtimeStatusLocked(now),
		UsingCredits:            a.usingCreditsLocked(now),
		GroupIDs:                cloneInt64Slice(a.GroupIDs),
		PlanType:                a.PlanType,
		UsagePercent5h:          a.UsagePercent5h,
		UsagePercent5hValid:     a.UsagePercent5hValid,
		UsagePercent7d:          a.UsagePercent7d,
		UsagePercent7dValid:     a.UsagePercent7dValid,
		UsagePercentSpark:       a.UsagePercentSpark,
		UsagePercentSparkValid:  a.UsagePercentSparkValid,
		ResetSparkAt:            a.ResetSparkAt,
		HealthTier:              string(a.HealthTier),
		DispatchScore:           a.DispatchScore,
		LatencyPenalty:          a.schedulerBreakdownLocked(now).LatencyPenalty,
		LastUnauthorizedAt:      a.LastUnauthorizedAt,
		LastRateLimitedAt:       a.LastRateLimitedAt,
		LastTimeoutAt:           a.LastTimeoutAt,
		ActiveRequests:          a.ActiveRequests.Load(),
		OccupiedRequests:        accountOccupiedRequests(a),
		DynamicConcurrencyLimit: a.DynamicConcurrencyLimit,
		Reset5hAt:               a.Reset5hAt,
		Reset7dAt:               a.Reset7dAt,
		Window7dSeconds:         a.Window7dSeconds,
		CooldownReason:          a.CooldownReason,
		CooldownUntil:           a.CooldownUtil,
	}
}

// SetUsagePercent7d 更新 7d 用量百分比
func (a *Account) SetUsagePercent7d(pct float64) {
	a.SetUsageSnapshot(pct, time.Now())
}

// SetUsageSnapshot 更新用量快照及时间
func (a *Account) SetUsageSnapshot(pct float64, updatedAt time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.UsagePercent7d = pct
	a.UsagePercent7dValid = true
	a.UsageUpdatedAt = updatedAt
}

// MarkClaudeUsageObservation records a native Claude response (or a bounded
// probe attempt) even when Anthropic omits unified quota headers. The timestamp
// participates only in Claude probe freshness; it never fabricates a 5h/7d
// percentage and therefore cannot make an unmeasured account look quota-safe.
func (a *Account) MarkClaudeUsageObservation(observedAt time.Time) bool {
	if a == nil || !a.IsClaudeOAuth() {
		return false
	}
	return a.ApplyUsageObservation(observedAt, func() {})
}

// GetUsagePercent7d 获取 7d 用量百分比
func (a *Account) GetUsagePercent7d() (float64, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.UsagePercent7d, a.UsagePercent7dValid
}

// cooldownMatchesReset reports whether an existing cooldown already ends at
// the observed window reset. Repeated observations of the same exhausted
// window (several in-flight turns, or a WHAM probe while the cooldown is
// active) must not issue another DB write or inflate FailureStreak.
func cooldownMatchesReset(cooldownUntil, resetAt time.Time) bool {
	if resetAt.IsZero() {
		return true
	}
	diff := cooldownUntil.Sub(resetAt)
	if diff < 0 {
		diff = -diff
	}
	return diff <= time.Minute
}

// usageCooldownTargetLocked keeps passive quota observations from weakening an
// active cooldown. Preserve every existing reason rather than maintaining an
// incomplete list of authoritative errors. A real Responses 429 also upgrades a
// local usage cooldown so IgnoreUsageLimitStatus cannot bypass that rejection.
// Authentication failures retain the higher priority used by the runtime cache.
// The caller must hold a.mu.
func (a *Account) usageCooldownTargetLocked(now, resetAt time.Time, reason string) (time.Time, string, bool) {
	// An expired 401 is eligible for verification, not for replacement by a
	// quota cooldown. While it is active, the normal max-deadline rule below
	// can extend it without changing the authorization reason.
	if a.hasCodexAuthorizationCooldownLocked() && !now.Before(a.CooldownUtil) {
		return a.CooldownUtil, a.CooldownReason, false
	}
	if a.Status == StatusCooldown && now.Before(a.CooldownUtil) {
		if reason == ResponsesRateLimitedCooldownReason && a.usageWindowCooldownLocked() {
			if resetAt.Before(a.CooldownUtil) {
				resetAt = a.CooldownUtil
			}
			return resetAt, reason, true
		}
		if !resetAt.After(a.CooldownUtil) ||
			(a.CooldownReason == reason && cooldownMatchesReset(a.CooldownUtil, resetAt)) {
			return a.CooldownUtil, a.CooldownReason, false
		}
		if reason != ResponsesRateLimitedCooldownReason || a.CooldownReason == "unauthorized" {
			reason = a.CooldownReason
		}
	}
	return resetAt, reason, true
}

// MarkUsage7dRateLimited marks an account as rate-limited when its active 7d
// usage window is exhausted. A future reset time is preferred; missing reset
// metadata falls back to a full 7d cooldown, while stale reset times are ignored.
func (s *Store) MarkUsage7dRateLimited(acc *Account) bool {
	return s.markUsage7dRateLimited(acc, true)
}

func (s *Store) markUsage7dRateLimited(acc *Account, persist bool) bool {
	if s == nil || acc == nil {
		return false
	}
	acc.mu.Lock()
	if acc.healthTierLocked() == HealthTierBanned || acc.skipsUsageWindowLimitsLocked() {
		acc.mu.Unlock()
		return false
	}

	if !acc.UsagePercent7dValid || acc.UsagePercent7d < 100 {
		acc.mu.Unlock()
		return false
	}

	now := time.Now()
	resetAt := acc.Reset7dAt
	if resetAt.IsZero() {
		resetAt = now.Add(7 * 24 * time.Hour)
	} else if !resetAt.After(now) {
		acc.mu.Unlock()
		return false
	}

	activeCooldown := acc.Status == StatusCooldown && now.Before(acc.CooldownUtil)
	// With no reset metadata, an active cooldown already fences this account.
	// Do not slide the fallback window forward on every observation.
	if activeCooldown && acc.Reset7dAt.IsZero() {
		acc.mu.Unlock()
		if persist {
			s.persistUsageCooldown(acc)
		}
		return true
	}
	until, reason, changed := acc.usageCooldownTargetLocked(now, resetAt, "rate_limited")
	if !changed {
		acc.mu.Unlock()
		if persist {
			s.persistUsageCooldown(acc)
		}
		return true
	}

	if activeCooldown {
		acc.CooldownUtil = until
	} else {
		acc.LastRateLimitedAt = now
		acc.LastFailureAt = now
		acc.FailureStreak++
		acc.SuccessStreak = 0
		acc.setCooldownUntilLocked(until, reason)
	}
	acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
	acc.usageCooldownPersistPending = true
	acc.mu.Unlock()

	s.fastSchedulerUpdate(acc)
	if persist {
		s.persistUsageCooldown(acc)
	}
	return true
}

// SetUsageSnapshot5h 更新 5h 用量快照
func (a *Account) SetUsageSnapshot5h(pct float64, resetAt time.Time) {
	a.SetUsageSnapshot5hAt(pct, resetAt, time.Now())
}

// SetUsageSnapshot5hAt 更新 5h 用量快照及刷新时间
func (a *Account) SetUsageSnapshot5hAt(pct float64, resetAt time.Time, updatedAt time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if updatedAt.After(a.usageObservedAt) {
		a.usageObservedAt = updatedAt
	}
	a.UsagePercent5h = pct
	a.UsagePercent5hValid = true
	a.Reset5hAt = resetAt
	a.UsageUpdatedAt5h = updatedAt
}

// ApplyUsageObservation serializes one authoritative upstream usage observation,
// including its database writes. The timestamp check prevents an older observer
// that waited on the lock from overwriting a newer 5h presence/absence decision.
func (a *Account) ApplyUsageObservation(observedAt time.Time, apply func()) bool {
	if a == nil || apply == nil {
		return false
	}
	if observedAt.IsZero() {
		observedAt = time.Now()
	}

	a.usageSyncMu.Lock()
	defer a.usageSyncMu.Unlock()

	a.mu.Lock()
	if observedAt.Before(a.usageObservedAt) {
		a.mu.Unlock()
		return false
	}
	a.usageObservedAt = observedAt
	a.mu.Unlock()

	apply()
	return true
}

// TryApplyUsageObservation is the non-blocking variant used by connection-level
// WS frame ingress. A false result lets ApplyUsageFrameObservation queue the
// observation instead of blocking the WebSocket read pump.
func (a *Account) TryApplyUsageObservation(observedAt time.Time, apply func()) bool {
	if a == nil || apply == nil {
		return false
	}
	if !a.usageSyncMu.TryLock() {
		return false
	}
	defer a.usageSyncMu.Unlock()
	if observedAt.IsZero() {
		observedAt = time.Now()
	}

	a.mu.Lock()
	if observedAt.Before(a.usageObservedAt) {
		a.mu.Unlock()
		return false
	}
	a.usageObservedAt = observedAt
	a.mu.Unlock()

	apply()
	return true
}

// GetUsagePercent5h 获取 5h 用量百分比
func (a *Account) GetUsagePercent5h() (float64, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.UsagePercent5h, a.UsagePercent5hValid
}

// UsageFramePersistInterval is the default maximum cadence for persisting WS
// frame observations. In-memory usage is updated on every frame; persistence
// exists only so a restart does not begin from a badly stale snapshot.
const UsageFramePersistInterval = 30 * time.Second

// usageFramePersistMinDelta forces a write when the reported percentage has
// moved this much since the last persisted observation, so a burst cannot hide
// behind the interval. Threshold crossings and 100% always force a write.
const usageFramePersistMinDelta = 5.0

// ShouldPersistUsageFrame decides whether a WS usage-frame observation needs a
// database write. The caller always applies the in-memory snapshot first; this
// only throttles persistence for large pools. The throttle state advances only
// via MarkUsageFramePersisted after a successful write, so a failed write is
// retried on the next frame instead of being suppressed for the interval.
func (a *Account) ShouldPersistUsageFrame(now time.Time, pct5h float64, has5h bool, pct7d float64, has7d bool, interval time.Duration) bool {
	if a == nil {
		return false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()

	if interval <= 0 {
		interval = UsageFramePersistInterval
	}
	force := false
	if has5h {
		if pct5h >= 100 && a.usageFramePersisted5h < 100 {
			force = true
		}
		if a.effectiveAutoPause5h > 0 {
			threshold := a.effectiveAutoPause5h * 100
			if pct5h >= threshold && a.usageFramePersisted5h < threshold {
				force = true
			}
		}
		if math.Abs(pct5h-a.usageFramePersisted5h) >= usageFramePersistMinDelta {
			force = true
		}
	}
	if has7d {
		if pct7d >= 100 && a.usageFramePersisted7d < 100 {
			force = true
		}
		if a.effectiveAutoPause7d > 0 {
			threshold := a.effectiveAutoPause7d * 100
			if pct7d >= threshold && a.usageFramePersisted7d < threshold {
				force = true
			}
		}
		if math.Abs(pct7d-a.usageFramePersisted7d) >= usageFramePersistMinDelta {
			force = true
		}
	}
	if !force && !a.usageFramePersistedAt.IsZero() && now.Sub(a.usageFramePersistedAt) < interval {
		return false
	}
	return true
}

// MarkUsageFramePersisted records a successful frame snapshot write.
func (a *Account) MarkUsageFramePersisted(now time.Time, pct5h float64, has5h bool, pct7d float64, has7d bool) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.usageFramePersistedAt = now
	if has5h {
		a.usageFramePersisted5h = pct5h
	}
	if has7d {
		a.usageFramePersisted7d = pct7d
	}
}

// MarkUsageFrameObserved records the last WS quota frame ingested for the
// account. The admin live projection exposes it so operators can tell
// frame-driven updates apart from WHAM probes; it does not affect scheduling.
func (a *Account) MarkUsageFrameObserved(kind string, at time.Time) {
	if a == nil {
		return
	}
	if at.IsZero() {
		at = time.Now()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if at.Before(a.usageFrameLastAt) {
		return
	}
	a.usageFrameLastAt = at
	a.usageFrameLastKind = strings.TrimSpace(kind)
}

// AccountLiveUsageSnapshot is a single-lock projection for the admin live poll.
// It intentionally avoids GetSchedulerDebugSnapshot and other recomputing
// getters, which are too expensive for a one-second cadence over a large page.
type AccountLiveUsageSnapshot struct {
	CooldownUntil          time.Time
	Window7dSeconds        int64
	UsagePercentSpark      float64
	UsagePercentSparkValid bool
	ResetSparkAt           time.Time
	UsageUpdatedAtSpark    time.Time
	QuotaPauseWindow       string
	Status                 string
	UsingCredits           bool
	PlanType               string
	CreditsValid           bool
	Credits                CreditBalanceSnapshot
	UsagePercent5h         float64
	UsagePercent5hValid    bool
	Reset5hAt              time.Time
	UsageUpdatedAt5h       time.Time
	UsagePercent7d         float64
	UsagePercent7dValid    bool
	Reset7dAt              time.Time
	UsageUpdatedAt         time.Time
	// UsageFrameLastAt/Kind record the last WS quota frame ingested for this
	// account, as opposed to snapshots that only advance on WHAM probes.
	UsageFrameLastAt   time.Time
	UsageFrameLastKind string
}

// GetAccountLiveUsageSnapshot returns the runtime usage/status projection used
// by the account list's live poll.
func (a *Account) GetAccountLiveUsageSnapshot() AccountLiveUsageSnapshot {
	if a == nil {
		return AccountLiveUsageSnapshot{}
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	now := time.Now()
	return AccountLiveUsageSnapshot{
		CooldownUntil:          a.CooldownUtil,
		Window7dSeconds:        a.Window7dSeconds,
		UsagePercentSpark:      a.UsagePercentSpark,
		UsagePercentSparkValid: a.UsagePercentSparkValid,
		ResetSparkAt:           a.ResetSparkAt,
		UsageUpdatedAtSpark:    a.UsageUpdatedAtSpark,
		QuotaPauseWindow:       a.quotaAutoPauseWindowLocked(now),
		Status:                 a.runtimeStatusLocked(now),
		UsingCredits:           a.usingCreditsLocked(now),
		PlanType:               a.PlanType,
		CreditsValid:           a.CreditsValid,
		Credits:                a.creditSnapshotLocked(),
		UsagePercent5h:         a.UsagePercent5h,
		UsagePercent5hValid:    a.UsagePercent5hValid,
		Reset5hAt:              a.Reset5hAt,
		UsageUpdatedAt5h:       a.UsageUpdatedAt5h,
		UsagePercent7d:         a.UsagePercent7d,
		UsagePercent7dValid:    a.UsagePercent7dValid,
		Reset7dAt:              a.Reset7dAt,
		UsageUpdatedAt:         a.UsageUpdatedAt,
		UsageFrameLastAt:       a.usageFrameLastAt,
		UsageFrameLastKind:     a.usageFrameLastKind,
	}
}

// Mark5hWindowActivated 记录已经为哪个 Reset5hAt 发送过开窗请求。
func (a *Account) Mark5hWindowActivated(resetAt time.Time) {
	if a == nil || resetAt.IsZero() {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.activated5hResetAt = resetAt
}

// GetActivated5hResetAt 返回最近一次 5h 开窗请求对应的 Reset5hAt。
func (a *Account) GetActivated5hResetAt() time.Time {
	if a == nil {
		return time.Time{}
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.activated5hResetAt
}

// ShouldActivate5hWindow 判断账号是否需要发送一次真实最小 /responses 来启动下一轮 5h 窗口。
// 只认上游观测到的 5h + reset 时间，不按套餐写死；每个 Reset5hAt 最多一次。
func (a *Account) ShouldActivate5hWindow(now time.Time) bool {
	if a == nil {
		return false
	}
	if atomic.LoadInt32(&a.Disabled) != 0 || (atomic.LoadInt32(&a.DispatchPaused) != 0 || atomic.LoadInt32(&a.IntelligencePaused) != 0) {
		return false
	}
	if now.IsZero() {
		now = time.Now()
	}

	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.AccessToken == "" && !a.isCodexAgentIdentityLocked() {
		return false
	}
	if a.isRelayStyleLocked() {
		return false
	}
	if a.Status == StatusError {
		return false
	}
	if a.healthTierLocked() == HealthTierBanned {
		return false
	}
	if a.Status == StatusCooldown && now.Before(a.CooldownUtil) {
		return false
	}
	if a.quotaAutoPausedLocked(now) {
		return false
	}
	if a.rawUsageExhaustedLocked() || a.rawUsageWindow7dExhaustedLocked(now) {
		return false
	}
	if !a.UsagePercent5hValid || a.Reset5hAt.IsZero() || a.Reset5hAt.After(now) {
		return false
	}
	if !a.activated5hResetAt.IsZero() && a.activated5hResetAt.Unix() == a.Reset5hAt.Unix() {
		return false
	}
	return true
}

// SetRateLimitResetCredits 记录账号剩余的「主动重置次数」。
func (a *Account) SetRateLimitResetCredits(count int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if count < 0 {
		count = 0
	}
	a.RateLimitResetCredits = count
	a.RateLimitResetCreditsValid = true
}

// GetRateLimitResetCredits 返回账号剩余的「主动重置次数」及其是否已探测过。
func (a *Account) GetRateLimitResetCredits() (int, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.RateLimitResetCredits, a.RateLimitResetCreditsValid
}

// SetApplicableResetCredits 记录当下「可应用」的重置券张数（未触限时为 0）。
func (a *Account) SetApplicableResetCredits(count int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if count < 0 {
		count = 0
	}
	a.ApplicableResetCredits = count
	a.ApplicableResetCreditsValid = true
}

// GetApplicableResetCredits 返回当下可应用的重置券张数及其是否已探测过。
func (a *Account) GetApplicableResetCredits() (int, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.ApplicableResetCredits, a.ApplicableResetCreditsValid
}

// SetCreditBalanceDetails 记录 wham/usage 返回的完整 credits 积分与配额状态。
// wham 是权威全量快照：spend_control / rate_limit_reached_type 缺席即视为未触达，
// 一并清掉旧值，否则工作区充值后 hard-stop 标记会一直粘着。
func (a *Account) SetCreditBalanceDetails(balance *string, hasCredits, unlimited, overageReached bool,
	spendControlReached *bool, rateLimitReachedType string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.setCreditBalanceLocked(balance)
	a.CreditsHasCredits = hasCredits
	a.CreditsUnlimited = unlimited
	a.CreditsOverageLimitReached = overageReached
	a.CreditsSpendControlValid = spendControlReached != nil
	a.CreditsSpendControlReached = spendControlReached != nil && *spendControlReached
	a.CreditsRateLimitReachedType = strings.TrimSpace(rateLimitReachedType)
	a.CreditsValid = true
}

// setCreditBalanceLocked 写入余额；nil 或空串都表示上游隐藏了余额（Team 成员），
// 记为「未知」而不是「0」，否则会被当成已耗尽。
func (a *Account) setCreditBalanceLocked(balance *string) {
	if balance != nil {
		if trimmed := strings.TrimSpace(*balance); trimmed != "" {
			a.CreditsBalance = trimmed
			a.CreditsBalanceKnown = true
			return
		}
	}
	a.CreditsBalance = ""
	a.CreditsBalanceKnown = false
}

// SetCreditBalance 记录 wham/usage 返回的 credits 积分余额快照（向后兼容接口）。
func (a *Account) SetCreditBalance(balance string, hasCredits, unlimited, overageReached bool) {
	a.SetCreditBalanceDetails(&balance, hasCredits, unlimited, overageReached, nil, "")
}

// SetRateLimitReachedType 更新账号的 rate_limit_reached_type。
// 这是逐响应字段：空串表示本次响应未触达，要清掉旧值。
func (a *Account) SetRateLimitReachedType(kind string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.CreditsRateLimitReachedType = strings.TrimSpace(kind)
}

// GetRateLimitReachedType returns the last workspace hard-stop marker. WS
// frames do not carry the per-response field, so the frame path preserves this
// value until WHAM or an explicit header observation clears it.
func (a *Account) GetRateLimitReachedType() string {
	if a == nil {
		return ""
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.CreditsRateLimitReachedType
}

// ApplySparseCreditsHeaders 应用普通 Codex 响应头携带的 sparse credits 观测信息。
// 余额 / 超额头缺席时保留旧值；rate_limit_reached_type 缺席即「未触达」，必须覆盖。
func (a *Account) ApplySparseCreditsHeaders(hasCredits, unlimited bool, balance *string, overageReached *bool, rateLimitReachedType string) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.CreditsValid = true
	a.CreditsHasCredits = hasCredits
	a.CreditsUnlimited = unlimited
	if balance != nil {
		a.setCreditBalanceLocked(balance)
	}
	if overageReached != nil {
		a.CreditsOverageLimitReached = *overageReached
	}
	a.CreditsRateLimitReachedType = strings.TrimSpace(rateLimitReachedType)
}

// GetCreditBalance 返回 credits 积分快照及其是否已探测过。
// 快照的 Balance 为 nil 表示上游隐藏了余额，SpendControlReached 为 nil 表示未观测到。
func (a *Account) GetCreditBalance() (CreditBalanceSnapshot, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.creditSnapshotLocked(), a.CreditsValid
}

// creditSnapshotLocked 把内存字段投影成快照（需持有 mu），落库与对外展示共用。
func (a *Account) creditSnapshotLocked() CreditBalanceSnapshot {
	snap := CreditBalanceSnapshot{
		HasCredits:           a.CreditsHasCredits,
		Unlimited:            a.CreditsUnlimited,
		OverageLimitReached:  a.CreditsOverageLimitReached,
		RateLimitReachedType: a.CreditsRateLimitReachedType,
	}
	if a.CreditsBalanceKnown {
		balance := a.CreditsBalance
		snap.Balance = &balance
	}
	if a.CreditsSpendControlValid {
		reached := a.CreditsSpendControlReached
		snap.SpendControlReached = &reached
	}
	return snap
}

// CreditBalanceSnapshot 是落库到 credentials["codex_credits"] 的积分快照。
// 没有它的话重启后 CreditsValid 归零 → 账号被当成「没积分」→ 积分顶替限流失效、
// 且会被「清理限流账号」误删，直到下一轮 wham 探针落地才恢复。
type CreditBalanceSnapshot struct {
	Balance              *string   `json:"balance"`
	HasCredits           bool      `json:"has_credits"`
	Unlimited            bool      `json:"unlimited"`
	OverageLimitReached  bool      `json:"overage_limit_reached"`
	SpendControlReached  *bool     `json:"spend_control_reached,omitempty"`
	RateLimitReachedType string    `json:"rate_limit_reached_type,omitempty"`
	UpdatedAt            time.Time `json:"updated_at"`
}

// creditBalanceKey 是快照的比对指纹（不含时间戳）。
func creditBalanceKey(snap CreditBalanceSnapshot) string {
	balStr := "<nil>"
	if snap.Balance != nil {
		balStr = *snap.Balance
	}
	return balStr + "|" + creditFlagsKey(snap)
}

// creditFlagsKey 是去掉余额的指纹。普通响应头路径只按它判断是否落库：
// 余额每个请求都在递减，逐次写库会把行锁事务加到首字延迟上；余额本身由 wham 探针定期刷新。
func creditFlagsKey(snap CreditBalanceSnapshot) string {
	scStr := "<nil>"
	if snap.SpendControlReached != nil {
		scStr = strconv.FormatBool(*snap.SpendControlReached)
	}
	return fmt.Sprintf("%t|%t|%t|%s|%s", snap.HasCredits, snap.Unlimited, snap.OverageLimitReached, scStr, snap.RateLimitReachedType)
}

// MarshalCreditBalanceSnapshot 序列化积分快照，供落库使用。
func MarshalCreditBalanceSnapshot(snap CreditBalanceSnapshot) (string, error) {
	raw, err := json.Marshal(snap)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// RestoreCreditBalanceFromJSON 用库里的积分快照回填账号（重启后恢复）。
// 空串/解析失败/未探测过（全空且无任何有效标记）都视为无快照，返回 false，
// 保持 CreditsValid=false 的「未知」语义，不会凭空造出一个可用余额。
func (a *Account) RestoreCreditBalanceFromJSON(raw string) bool {
	if a == nil {
		return false
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	var snap CreditBalanceSnapshot
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		return false
	}
	// 旧版快照余额是纯字符串，隐藏余额写成 ""，与 null 同义。
	if snap.Balance != nil && strings.TrimSpace(*snap.Balance) == "" {
		snap.Balance = nil
	}
	if snap.Balance == nil && !snap.HasCredits && !snap.Unlimited && !snap.OverageLimitReached && snap.SpendControlReached == nil && snap.RateLimitReachedType == "" {
		return false
	}
	a.mu.Lock()
	a.setCreditBalanceLocked(snap.Balance)
	a.CreditsHasCredits = snap.HasCredits
	a.CreditsUnlimited = snap.Unlimited
	a.CreditsOverageLimitReached = snap.OverageLimitReached
	a.CreditsSpendControlValid = snap.SpendControlReached != nil
	a.CreditsSpendControlReached = snap.SpendControlReached != nil && *snap.SpendControlReached
	a.CreditsRateLimitReachedType = strings.TrimSpace(snap.RateLimitReachedType)
	a.CreditsValid = true
	// 恢复值本来自库里，指纹一并对齐，避免启动后第一次探针又写一遍同样的内容。
	restored := a.creditSnapshotLocked()
	a.creditsPersistedKey = creditBalanceKey(restored)
	a.creditsPersistedFlagsKey = creditFlagsKey(restored)
	a.mu.Unlock()
	return true
}

// PersistCreditBalance 写入 wham 积分快照并落库（值无变化时跳过写库）。
// store 为 nil（单测/无库场景）时只更新内存，行为与 SetCreditBalanceDetails 一致。
func (s *Store) PersistCreditBalance(acc *Account, balance *string, hasCredits, unlimited, overageReached bool,
	spendControlReached *bool, rateLimitReachedType string) {
	if acc == nil {
		return
	}
	acc.SetCreditBalanceDetails(balance, hasCredits, unlimited, overageReached, spendControlReached, rateLimitReachedType)
	s.persistCreditSnapshot(acc, false)
}

// PersistSparseCreditObservation 写入来自响应头的 sparse credits 观测；只有业务标志
// 变化时才落库，余额变化留给 wham 探针刷新。
func (s *Store) PersistSparseCreditObservation(acc *Account, hasCredits, unlimited bool, balance *string, overageReached *bool, rateLimitReachedType string) {
	if acc == nil {
		return
	}
	acc.ApplySparseCreditsHeaders(hasCredits, unlimited, balance, overageReached, rateLimitReachedType)
	s.persistCreditSnapshot(acc, true)
}

// PersistRateLimitReachedType 记录响应头里的 rate_limit_reached_type（含清空）并在
// 已有积分快照时落库，避免重启后从库里恢复出一个早已解除的 hard-stop。
func (s *Store) PersistRateLimitReachedType(acc *Account, kind string) {
	if acc == nil {
		return
	}
	acc.SetRateLimitReachedType(kind)
	acc.mu.RLock()
	valid := acc.CreditsValid
	acc.mu.RUnlock()
	if !valid {
		return
	}
	s.persistCreditSnapshot(acc, true)
}

// persistCreditSnapshot 把账号当前积分快照落库，指纹无变化时跳过。
// flagsOnly=true 只比对去掉余额的指纹（普通响应头路径）。
func (s *Store) persistCreditSnapshot(acc *Account, flagsOnly bool) {
	if s == nil || s.db == nil || acc == nil {
		return
	}
	acc.creditsPersistMu.Lock()
	defer acc.creditsPersistMu.Unlock()
	acc.mu.Lock()
	snap := acc.creditSnapshotLocked()
	fullKey := creditBalanceKey(snap)
	flagsKey := creditFlagsKey(snap)
	unchanged := acc.creditsPersistedKey == fullKey
	if flagsOnly {
		unchanged = acc.creditsPersistedFlagsKey == flagsKey
	}
	if unchanged {
		acc.mu.Unlock()
		return
	}
	acc.creditsPersistedKey = fullKey
	acc.creditsPersistedFlagsKey = flagsKey
	acc.mu.Unlock()

	snap.UpdatedAt = time.Now()
	raw, err := MarshalCreditBalanceSnapshot(snap)
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		err = s.db.UpdateCredentials(ctx, acc.DBID, map[string]interface{}{"codex_credits": raw})
	}
	if err != nil {
		// 落库失败就清掉指纹，让下一次观测重试，而不是把「已持久化」错记下来。
		acc.mu.Lock()
		acc.creditsPersistedKey = ""
		acc.creditsPersistedFlagsKey = ""
		acc.mu.Unlock()
		log.Printf("[账号 %d] 持久化积分快照失败: %v", acc.DBID, err)
	}
}

// MarkResetCreditsProbed 记录最近一次成功 wham 用量探针的时间。
// 调用方应在 wham 探针成功（拿到 usage）后调用，无论本次响应是否带 reset_credits 字段，
// 因为「能成功拉到 wham」本身就代表重置次数已是最新。
func (a *Account) MarkResetCreditsProbed(t time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.resetCreditsProbedAt = t
}

// NeedsSubscriptionExpiryProbe 判断是否需要从网页端 /subscriptions 同步权威订阅
// 到期时间：仅付费套餐、且到期时间未知或临近/已过（续费窗口附近才可能变化）时需要；
// 距上次尝试不足 minInterval 时节流。(issue #360)
func (a *Account) NeedsSubscriptionExpiryProbe(now time.Time, minInterval time.Duration) bool {
	if a == nil {
		return false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	plan := strings.ToLower(strings.TrimSpace(a.PlanType))
	if plan == "" || plan == "free" || plan == "api" {
		return false
	}
	if !a.subscriptionMeta.CheckedAt.IsZero() && now.Sub(a.subscriptionMeta.CheckedAt) < minInterval {
		return false
	}
	if a.SubscriptionExpiresAt.IsZero() {
		return true
	}
	return a.SubscriptionExpiresAt.Sub(now) <= expiryUrgencyWarnDays*24*time.Hour
}

// MarkSubscriptionExpiryProbed 记录订阅到期探针的尝试时间（无论成败），用于节流。
// 只改内存；同步流程结束后会连同结果一起持久化。
func (a *Account) MarkSubscriptionExpiryProbed(t time.Time) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.subscriptionMeta.CheckedAt = t
}

// ClearUsageCache 清除内存中的用量缓存，下次请求时从上游重新获取
func (a *Account) ClearUsageCache() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.UsagePercent7d = 0
	a.UsagePercent7dValid = false
	a.Reset7dAt = time.Time{}
	a.UsagePercent5h = 0
	a.UsagePercent5hValid = false
	a.Reset5hAt = time.Time{}
	a.UsageUpdatedAt = time.Time{}
	a.UsageUpdatedAt5h = time.Time{}
	a.UsagePercentSpark = 0
	a.UsagePercentSparkValid = false
	a.ResetSparkAt = time.Time{}
	a.UsageUpdatedAtSpark = time.Time{}
}

// SetReset7dAt 设置 7d 窗口重置时间
func (a *Account) SetReset7dAt(t time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.Reset7dAt = t
}

// SetWindow7dSeconds 记录长窗口(7d 槽)的真实周期秒数。仅在拿到有效长度(>0)时写入，
// 避免不知道长度的路径(载入/种子)用 0 覆盖已探测到的真实值。
func (a *Account) SetWindow7dSeconds(sec int64) {
	if sec <= 0 {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.Window7dSeconds = sec
}

// GetWindow7dSeconds 返回长窗口(7d 槽)的真实周期秒数(0=未知)。
func (a *Account) GetWindow7dSeconds() int64 {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.Window7dSeconds
}

// Window7dKind 返回长窗口(7d 槽)的类型标签："monthly"(free/team 月窗)/"weekly"/""(未知)，
// 供管理端把进度条标成「30天」而非误标「7天」(issue #324)。判据与 wham 分类的月窗容差一致。
func (a *Account) Window7dKind() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	switch {
	case a.Window7dSeconds <= 0:
		return ""
	case isMonthlyWindowSeconds(a.Window7dSeconds):
		return "monthly"
	default:
		return "weekly"
	}
}

// GetReset5hAt 获取 5h 窗口重置时间
func (a *Account) GetReset5hAt() time.Time {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.Reset5hAt
}

// GetReset7dAt 获取 7d 窗口重置时间
func (a *Account) GetReset7dAt() time.Time {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.Reset7dAt
}

// GetUsageUpdatedAt 获取 7d 用量快照刷新时间
func (a *Account) GetUsageUpdatedAt() time.Time {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.UsageUpdatedAt
}

// GetUsageUpdatedAt5h 获取 5h 用量快照刷新时间
func (a *Account) GetUsageUpdatedAt5h() time.Time {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.UsageUpdatedAt5h
}

// GetPlanType 获取账号套餐类型
func (a *Account) GetPlanType() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.PlanType
}

// GetCredentialFamilyID returns the stable, irreversible refresh family key.
func (a *Account) GetCredentialFamilyID() string {
	if a == nil {
		return ""
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.CredentialFamilyID
}

// GetCredentialGeneration returns the current identity generation.
func (a *Account) GetCredentialGeneration() int64 {
	if a == nil {
		return 0
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.CredentialGeneration
}

// GetFreshGrokLivePlan returns API-key accounts as plan "api" and OAuth live
// subscriptionTier only while the matching fact is fresh. JWT/archive hints
// never enter this method.
func (a *Account) GetFreshGrokLivePlan(now time.Time) (string, bool) {
	if a == nil {
		return "", false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if !a.isGrokAPILocked() {
		return "", false
	}
	if strings.TrimSpace(a.APIKey) != "" {
		return "api", true
	}
	if !a.GrokLivePlanKnown || a.GrokFactsGeneration != a.CredentialGeneration ||
		a.GrokLivePlanExpiresAt.IsZero() || !now.Before(a.GrokLivePlanExpiresAt) {
		return "", false
	}
	plan := CanonicalGrokLivePlanFilter(a.GrokLivePlan)
	return plan, plan != ""
}

// GrokModelCatalogHardAllowed applies only durable control-plane gates. It
// intentionally ignores concurrency, local cooldowns, and transient 429s so
// /v1/models does not flicker under load. Missing allow_access is fail-open.
func (a *Account) GrokModelCatalogHardAllowed(now time.Time) bool {
	return a.GrokDispatchHardAllowed(now)
}

// GroupIDSnapshot 返回账号当前所属组 ID 的副本。GroupIDs 写入受 a.mu 保护
// （ApplyAccountGroups / ApplyAccountGroupMemberships），跨 goroutine 读取须走此快照。
func (a *Account) GroupIDSnapshot() []int64 {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return cloneInt64Slice(a.GroupIDs)
}

// InAnyGroup 判断账号是否属于给定分组集合中的任意一个。用于调度热路径上的分组匹配:
// 与 GroupIDSnapshot 不同,它不复制切片,避免每个候选账号一次分配。
func (a *Account) InAnyGroup(groups map[int64]struct{}) bool {
	if a == nil || len(groups) == 0 {
		return false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, id := range a.GroupIDs {
		if _, ok := groups[id]; ok {
			return true
		}
	}
	return false
}

// applyRefreshedPlanTypeLocked applies a plan parsed from refreshed tokens.
// Caller must hold a.mu.
func (a *Account) applyRefreshedPlanTypeLocked(planType string, now time.Time) (string, bool) {
	plan := strings.ToLower(strings.TrimSpace(planType))
	if plan == "" {
		return "", false
	}
	if plan != "free" &&
		strings.EqualFold(a.PlanType, "free") &&
		a.UsagePercent7dValid &&
		a.Reset7dAt.After(now) {
		return plan, false
	}
	a.PlanType = plan
	return plan, true
}

// GetHealthTier 获取当前健康层级
func (a *Account) GetHealthTier() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return string(a.HealthTier)
}

// GetSchedulerScore 获取当前调度分
func (a *Account) GetSchedulerScore() float64 {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.SchedulerScore
}

// GetDispatchScore 获取当前用于排序的调度分
func (a *Account) GetDispatchScore() float64 {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.DispatchScore
}

// GetScoreBiasOverride 获取账号级分数 override
func (a *Account) GetScoreBiasOverride() (int64, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.ScoreBiasOverride == nil {
		return 0, false
	}
	return *a.ScoreBiasOverride, true
}

// GetScoreBiasEffective 获取当前实际生效的 bonus
func (a *Account) GetScoreBiasEffective() int64 {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.ScoreBiasEffective
}

// GetBaseConcurrencyOverride 获取账号级并发 override
func (a *Account) GetBaseConcurrencyOverride() (int64, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.BaseConcurrencyOverride == nil {
		return 0, false
	}
	return *a.BaseConcurrencyOverride, true
}

// GetBaseConcurrencyEffective 获取当前实际基础并发
func (a *Account) GetBaseConcurrencyEffective() int64 {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.BaseConcurrencyEffective
}

func (a *Account) setAllowedAPIKeyIDsLocked(values []int64) {
	normalized := normalizeAllowedAPIKeyIDs(values)
	a.AllowedAPIKeyIDs = cloneInt64Slice(normalized)
	if len(normalized) == 0 {
		a.allowedAPIKeySet = nil
		return
	}
	a.allowedAPIKeySet = make(map[int64]struct{}, len(normalized))
	for _, value := range normalized {
		a.allowedAPIKeySet[value] = struct{}{}
	}
}

func (a *Account) SetAllowedAPIKeyIDs(values []int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.setAllowedAPIKeyIDsLocked(values)
}

func (a *Account) GetAllowedAPIKeyIDs() []int64 {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return cloneInt64Slice(a.AllowedAPIKeyIDs)
}

func (a *Account) AllowsAPIKey(apiKeyID int64) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()

	if len(a.AllowedAPIKeyIDs) == 0 {
		return true
	}
	if apiKeyID <= 0 {
		return false
	}
	_, ok := a.allowedAPIKeySet[apiKeyID]
	return ok
}

// normalizeModelCooldownKey 归一化模型冷却键：去除首尾空白并转为小写。
// 返回空串表示没有可用的模型标识，调用方据此跳过冷却写入与查询。
func normalizeModelCooldownKey(model string) string {
	return strings.ToLower(strings.TrimSpace(model))
}

// normalizeModelCooldownArgs 归一化冷却键与原因。key 为空或 resetAt 为零值时返回
// ok=false，调用方保持既有「什么都不写」的语义。
func normalizeModelCooldownArgs(model, reason string, resetAt time.Time) (string, string, bool) {
	key := normalizeModelCooldownKey(model)
	if key == "" || resetAt.IsZero() {
		return "", "", false
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "rate_limited"
	}
	return key, reason, true
}

// setModelCooldownUntilLocked 写入冷却并返回写入结果；调用方必须持有 a.mu 写锁。
func (a *Account) setModelCooldownUntilLocked(key, reason string, resetAt, now time.Time) ModelCooldown {
	if a.ModelCooldowns == nil {
		a.ModelCooldowns = make(map[string]ModelCooldown)
	}
	current := a.ModelCooldowns[key]
	level := current.BackoffLevel
	if current.ResetAt.After(now) {
		level++
	}
	if level < 0 {
		level = 0
	}
	cooldown := ModelCooldown{
		Model:        key,
		Reason:       reason,
		ResetAt:      resetAt,
		UpdatedAt:    now,
		BackoffLevel: level,
	}
	a.ModelCooldowns[key] = cooldown
	return cooldown
}

// SetModelCooldownUntil 在账号内存中为指定模型写入「冷却直至 resetAt」并返回写入
// 的条目（本方法仅更新内存 map，不负责持久化）；模型键为空或 resetAt 为零值时返回
// 零值且不写入。wire、family 这类被多个公开档位共享的冷却键应改用
// SetModelCooldownUntilAtLeast，避免更短的 deadline 把既有长冷却改短。
func (a *Account) SetModelCooldownUntil(model, reason string, resetAt time.Time) ModelCooldown {
	key, reason, ok := normalizeModelCooldownArgs(model, reason, resetAt)
	if !ok {
		return ModelCooldown{}
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	return a.setModelCooldownUntilLocked(key, reason, resetAt, time.Now())
}

// SetModelCooldownUntilAtLeast 与 SetModelCooldownUntil 相同，但保证不缩短仍然
// 有效的既有冷却：该 model 现有 ResetAt 仍在生效且晚于传入 resetAt 时保留既有冷却，
// 第二个返回值为 false 表示本次未写入。
//
// 「读现有 ResetAt → 比较 → 写入」在同一次 a.mu 写锁临界区内完成：否则两个并发
// 写入都会读到同一个旧值，后落盘的短 deadline 会把先写入的长 deadline 覆盖掉。
func (a *Account) SetModelCooldownUntilAtLeast(model, reason string, resetAt time.Time) (ModelCooldown, bool) {
	key, reason, ok := normalizeModelCooldownArgs(model, reason, resetAt)
	if !ok {
		return ModelCooldown{}, false
	}
	now := time.Now()

	a.mu.Lock()
	defer a.mu.Unlock()
	if existing, exists := a.ModelCooldowns[key]; exists && existing.ResetAt.After(now) && existing.ResetAt.After(resetAt) {
		return existing, false
	}
	return a.setModelCooldownUntilLocked(key, reason, resetAt, now), true
}

func (a *Account) RestoreModelCooldown(model, reason string, resetAt, updatedAt time.Time) {
	key := normalizeModelCooldownKey(model)
	if key == "" || resetAt.IsZero() || !resetAt.After(time.Now()) {
		return
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "rate_limited"
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ModelCooldowns == nil {
		a.ModelCooldowns = make(map[string]ModelCooldown)
	}
	a.ModelCooldowns[key] = ModelCooldown{
		Model:     key,
		Reason:    reason,
		ResetAt:   resetAt,
		UpdatedAt: updatedAt,
	}
}

func (a *Account) IsModelRateLimited(model string) bool {
	key := normalizeModelCooldownKey(model)
	if key == "" {
		return false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	cooldown, ok := a.ModelCooldowns[key]
	return ok && cooldown.ResetAt.After(time.Now())
}

// ModelCooldownRemaining 返回指定模型冷却距 ResetAt 的剩余时长；模型键为空、
// 没有冷却条目或冷却已过期均返回 0。
func (a *Account) ModelCooldownRemaining(model string) time.Duration {
	key := normalizeModelCooldownKey(model)
	if key == "" {
		return 0
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	cooldown, ok := a.ModelCooldowns[key]
	if !ok {
		return 0
	}
	remaining := time.Until(cooldown.ResetAt)
	if remaining <= 0 {
		return 0
	}
	return remaining
}

// ModelCooldownFor 返回账号上某个 model 当前仍在生效的冷却条目（含 ResetAt 与
// Reason）；不存在或已过期时第二个返回值为 false。
//
// 与 ModelCooldownRemaining 相比，它把 ResetAt 一起交出，调用方无需自己用
// 「now + remaining」反推 deadline，因此可以在改写共享冷却键前拿到既有的精确
// deadline（例如判断本次较短的冷却是否会把更长的共享冷却改短）。
func (a *Account) ModelCooldownFor(model string) (ModelCooldown, bool) {
	key := normalizeModelCooldownKey(model)
	if key == "" {
		return ModelCooldown{}, false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	cooldown, ok := a.ModelCooldowns[key]
	if !ok || !cooldown.ResetAt.After(time.Now()) {
		return ModelCooldown{}, false
	}
	return cooldown, true
}

func (a *Account) ActiveModelCooldowns() []ModelCooldown {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if len(a.ModelCooldowns) == 0 {
		return nil
	}
	now := time.Now()
	result := make([]ModelCooldown, 0, len(a.ModelCooldowns))
	for _, cooldown := range a.ModelCooldowns {
		if cooldown.ResetAt.After(now) {
			result = append(result, cooldown)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].Model < result[j].Model
	})
	return result
}

func (a *Account) ClearModelCooldown(model string) bool {
	key := normalizeModelCooldownKey(model)
	if key == "" {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.ModelCooldowns) == 0 {
		return false
	}
	if _, ok := a.ModelCooldowns[key]; !ok {
		return false
	}
	delete(a.ModelCooldowns, key)
	return true
}

func (a *Account) ClearAllModelCooldowns() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.ModelCooldowns) == 0 {
		return nil
	}
	models := make([]string, 0, len(a.ModelCooldowns))
	for model := range a.ModelCooldowns {
		models = append(models, model)
	}
	clear(a.ModelCooldowns)
	sort.Strings(models)
	return models
}

func (a *Account) SetModelCooldownPolicyOverride(mode *string, seconds *int, backoff *bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ModelCooldownModeOverride = mode
	a.ModelCooldownSecondsOverride = seconds
	a.ModelCooldownBackoffOverride = backoff
}

func (a *Account) GetModelCooldownPolicyOverride() (*string, *int, *bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	var mode *string
	var seconds *int
	var backoff *bool
	if a.ModelCooldownModeOverride != nil {
		value := *a.ModelCooldownModeOverride
		mode = &value
	}
	if a.ModelCooldownSecondsOverride != nil {
		value := *a.ModelCooldownSecondsOverride
		seconds = &value
	}
	if a.ModelCooldownBackoffOverride != nil {
		value := *a.ModelCooldownBackoffOverride
		backoff = &value
	}
	return mode, seconds, backoff
}

// GetDynamicConcurrencyLimit 获取当前动态并发上限
func (a *Account) GetDynamicConcurrencyLimit() int64 {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.DynamicConcurrencyLimit
}

// GetSchedulerDebugSnapshot 获取调度调试快照
func (a *Account) GetSchedulerDebugSnapshot(baseLimit int64) SchedulerDebugSnapshot {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.recomputeSchedulerLocked(baseLimit)
	now := time.Now()
	breakdown := a.schedulerBreakdownLocked(now)
	if a.dispatchBonusEligibleLocked(now, a.HealthTier) {
		breakdown.UsageUrgencyBonus5h = a.premium5hUsageUrgencyBonusLocked(now)
		breakdown.UsageUrgencyBonus7d = a.premium7dUsageUrgencyBonusLocked(now)
		breakdown.ExpiryUrgencyBonus = a.expiryUrgencyBonusLocked(now)
	}
	return SchedulerDebugSnapshot{
		HealthTier:               string(a.HealthTier),
		SchedulerScore:           a.SchedulerScore,
		DispatchScore:            a.DispatchScore,
		ScoreBiasOverride:        cloneInt64Ptr(a.ScoreBiasOverride),
		ScoreBiasEffective:       a.ScoreBiasEffective,
		BaseConcurrencyOverride:  cloneInt64Ptr(a.BaseConcurrencyOverride),
		BaseConcurrencyEffective: a.BaseConcurrencyEffective,
		DynamicConcurrencyLimit:  a.DynamicConcurrencyLimit,
		Breakdown:                breakdown,
		LastUnauthorizedAt:       a.LastUnauthorizedAt,
		LastRateLimitedAt:        a.LastRateLimitedAt,
		LastTimeoutAt:            a.LastTimeoutAt,
		LastServerErrorAt:        a.LastServerErrorAt,
	}
}

// NeedsUsageProbe 判断是否需要主动探针刷新用量
func (a *Account) NeedsUsageProbe(maxAge time.Duration) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	now := time.Now()

	if a.usageProbeInFlight || a.AccessToken == "" || a.Status == StatusError || a.isClaudeAPIKeyLocked() {
		return false
	}
	if a.isRelayStyleLocked() && !a.isClaudeOAuthLocked() {
		return false // wham 探针是 ChatGPT 专属；中转/Grok 账号没有该端点
	}
	if a.hasCodexAuthorizationCooldownLocked() || (a.Status == StatusCooldown && a.CooldownReason == "unauthorized" && (a.CooldownUtil.IsZero() || now.Before(a.CooldownUtil))) {
		return false // A native Codex 401 is verified by the dedicated recovery probe.
	}
	// Claude uses the native Messages endpoint rather than WHAM and may legally
	// omit both unified quota windows. In that case the shared 7d validity bits
	// remain false by design; use the provider observation timestamp to avoid
	// sending a paid probe on every background sweep. A cooldown that has just
	// expired is still worth one confirmation probe.
	if a.isClaudeOAuthLocked() {
		if a.Status == StatusCooldown && !a.CooldownUtil.IsZero() && !now.Before(a.CooldownUtil) {
			return true
		}
		if a.UsagePercent5hValid && !a.Reset5hAt.IsZero() && !a.Reset5hAt.After(now) && a.UsageUpdatedAt5h.Before(a.Reset5hAt) {
			return true
		}
		if a.UsagePercent7dValid && !a.Reset7dAt.IsZero() && !a.Reset7dAt.After(now) && a.UsageUpdatedAt.Before(a.Reset7dAt) {
			return true
		}
		return a.usageObservedAt.IsZero() || now.Sub(a.usageObservedAt) > maxAge
	}

	// 「主动重置次数」只能由 wham 探针刷新（普通 /responses 流量不携带该字段），
	// 因此用独立的 resetCreditsProbedAt 判断它是否过期。否则活跃账号的用量快照被
	// 业务流量持续刷新，会让用量看起来一直"新鲜"，从而长期不触发 wham 探针、
	// 重置次数迟迟探测不出来。
	resetCreditsStale := !a.isClaudeOAuthLocked() && (a.resetCreditsProbedAt.IsZero() || now.Sub(a.resetCreditsProbedAt) > maxAge)

	if a.premium5hRateLimitedLocked(now) {
		// premium 5h 限流期间仍允许 wham 刷新重置次数；是否补 Responses
		// 恢复探针由 ProbeUsageSnapshot 按权威判定与 fallback 设置决定。
		return resetCreditsStale
	}
	if a.Status == StatusCooldown && isUsageLimitCooldownReason(a.CooldownReason) && (a.CooldownUtil.IsZero() || now.Before(a.CooldownUtil)) {
		// 429 冷却期间仍允许 wham 刷新重置次数；Responses 权威模式可在同一轮
		// 补一次真实恢复探针，其他模式保持 wham-only。
		return resetCreditsStale
	}
	if resetCreditsStale {
		return true
	}
	if !a.UsagePercent7dValid || a.UsageUpdatedAt.IsZero() || now.Sub(a.UsageUpdatedAt) > maxAge {
		return true
	}
	// 5h / 7d 窗口重置时刻一到就立即探测一次（issue：倒计时归零后账号看似恢复"可用"，
	// 但上游可能已被封禁）。判据：用量快照的采集时间早于重置时刻 => 展示的是重置前的
	// 过期数据 => 需要一次 wham 探测确认真实状态，而不是盲目放行。探测成功后
	// UsageUpdatedAt* 会晚于（旧）重置时刻，条件自然不再成立——每个重置边界只探一次，
	// 不受 maxAge 延迟影响（比下面 maxAge 限速的兜底更及时）。
	if a.UsagePercent5hValid && !a.Reset5hAt.IsZero() && !a.Reset5hAt.After(now) && a.UsageUpdatedAt5h.Before(a.Reset5hAt) {
		return true
	}
	if a.UsagePercent7dValid && !a.Reset7dAt.IsZero() && !a.Reset7dAt.After(now) && a.UsageUpdatedAt.Before(a.Reset7dAt) {
		return true
	}
	// 5h 是上游可选窗口：仅当本地仍持有有效 5h 快照时才按 maxAge 刷新。
	// 上游已取消 5h（issue #382）时，缺失快照不应因 auto-pause 5h 配置而永久探测。
	if a.effectiveAutoPause5h > 0 && !a.AutoPause5hDisabled &&
		a.UsagePercent5hValid && !a.UsageUpdatedAt5h.IsZero() {
		if a.Reset5hAt.IsZero() || a.Reset5hAt.After(now) {
			return now.Sub(a.UsageUpdatedAt5h) > maxAge
		}
	}
	// 5h 用量窗口的重置时间已过、但快照仍停留在重置前采集的高用量（展示的是过期数据）→
	// 触发一次 wham 刷新，让 5h 进度条与 premium 5h 限流冷却跟随官方窗口重置而恢复。
	// （7d 窗口的过期数据已被上面的 7d 新鲜度检查覆盖；5h 检查此前仅在 Reset5hAt 未过期时生效，
	// 重置后会一直停在旧值，这里补上。）
	// now.Sub(UsageUpdatedAt5h) > maxAge 既能在窗口重置后尽快触发，也能在上游偶尔不返回该窗口时
	// 限制探测频率，避免反复探针。
	if a.UsagePercent5hValid && a.UsagePercent5h > 0 && !a.Reset5hAt.IsZero() &&
		!a.Reset5hAt.After(now) && now.Sub(a.UsageUpdatedAt5h) > maxAge {
		return true
	}
	return false
}

// nextProbeBoundary 返回该账号「到点即应触发 wham 探针」的最近未来时刻：
//   - 5h / 7d 窗口重置：快照仍停在重置前采集的数据，窗口一翻新就该刷新进度条；
//   - 限流冷却结束（非 unauthorized——那类探针会 401 无意义）：恢复可用的瞬间确认真实用量/状态。
//
// 只返回严格晚于 now 的时刻；这些时刻正是 NeedsUsageProbe 的重置/冷却判据会翻转为
// true 的边界，因此 Store 在此刻精确探针一次即可命中，无需等巡检周期。
func (a *Account) nextProbeBoundary(now time.Time) (time.Time, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.AccessToken == "" || a.Status == StatusError {
		return time.Time{}, false
	}
	var next time.Time
	consider := func(t time.Time) {
		if t.IsZero() || !t.After(now) {
			return
		}
		if next.IsZero() || t.Before(next) {
			next = t
		}
	}
	if a.UsagePercent5hValid && a.UsageUpdatedAt5h.Before(a.Reset5hAt) {
		consider(a.Reset5hAt)
	}
	if a.UsagePercent7dValid && a.UsageUpdatedAt.Before(a.Reset7dAt) {
		consider(a.Reset7dAt)
	}
	if a.Status == StatusCooldown && a.CooldownReason != "unauthorized" && !a.isTransientRateLimitCooldownLocked() {
		consider(a.CooldownUtil)
	}
	if next.IsZero() {
		return time.Time{}, false
	}
	return next, true
}

// InLimitedState 报告账号是否处于用量限流/冷却状态（429 冷却或 premium 5h
// 限流）。普通模式据此只走 wham；Responses 权威模式据此识别需要真实恢复
// 探针的账号。
// 注意：unauthorized 冷却不在此列——那类账号 NeedsUsageProbe 已直接跳过。
func (a *Account) InLimitedState() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	now := time.Now()
	if a.premium5hRateLimitedLocked(now) {
		return true
	}
	if a.Status == StatusCooldown && isUsageLimitCooldownReason(a.CooldownReason) && (a.CooldownUtil.IsZero() || now.Before(a.CooldownUtil)) {
		return true
	}
	return false
}

// TryBeginUsageProbe 尝试开始一次用量探针
func (a *Account) TryBeginUsageProbe() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.usageProbeInFlight {
		return false
	}
	a.usageProbeInFlight = true
	return true
}

// FinishUsageProbe 结束一次用量探针
func (a *Account) FinishUsageProbe() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.usageProbeInFlight = false
}

// NeedsRecoveryProbe 判断是否需要对被封禁账号做低频恢复探测
func (a *Account) NeedsRecoveryProbe(minInterval time.Duration) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()

	if a.recoveryProbeInFlight || a.healthTierLocked() != HealthTierBanned {
		return false
	}
	if a.isRelayStyleLocked() {
		return false // 恢复探测走 ChatGPT 探针；中转/Grok 账号不适用
	}
	if a.isNativeCodexBearerLocked() && a.Status == StatusError {
		return false
	}
	if a.hasCodexAuthorizationCooldownLocked() {
		if !a.hasUsableCodexProbeTokenLocked(time.Now()) && strings.TrimSpace(a.RefreshToken) == "" {
			return false
		}
	} else if a.RefreshToken == "" {
		return false
	}
	if a.PermanentRefreshFailures >= permanentRefreshFailureTerminalLimit {
		// RT 已连续判死并转 error 终态,探测的前置刷新用的还是同一个死 RT,
		// 不可能成功。终态时健康层已降出 banned,这里是兜底:其它路径(如
		// 请求侧 401)可能把账号重新压回 banned 层,计数不清零就不该再探测。
		// 刷新成功或 ClearCooldown 清零后自动恢复资格。
		return false
	}
	if a.Status == StatusCooldown && time.Now().Before(a.CooldownUtil) {
		return false
	}
	if !a.LastRecoveryProbeAt.IsZero() && time.Since(a.LastRecoveryProbeAt) < minInterval {
		return false
	}
	return true
}

// TryBeginRecoveryProbe 尝试开始一次恢复探测
func (a *Account) TryBeginRecoveryProbe() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.recoveryProbeInFlight {
		return false
	}
	a.recoveryProbeInFlight = true
	a.LastRecoveryProbeAt = time.Now()
	return true
}

// FinishRecoveryProbe 结束一次恢复探测
func (a *Account) FinishRecoveryProbe() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recoveryProbeInFlight = false
}

// GetActiveRequests 获取当前并发数
func (a *Account) GetActiveRequests() int64 {
	return a.ActiveRequests.Load()
}

// GetOccupiedRequests returns admission pressure including buffered session
// reservations. It never mutates counters and is safe for frequent UI polls.
func (a *Account) GetOccupiedRequests() int64 {
	return accountOccupiedRequests(a)
}

// GetTotalRequests 获取累计请求数
func (a *Account) GetTotalRequests() int64 {
	return a.TotalRequests.Load()
}

// GetLastUsedAt 获取最后使用时间
func (a *Account) GetLastUsedAt() time.Time {
	nano := a.LastUsedAt.Load()
	if nano == 0 {
		return time.Time{}
	}
	return time.Unix(0, nano)
}

// Store 多账号管理器（数据库 + Token 缓存）
type Store struct {
	proxyAuditLabels                   map[string]ProxyAuditLabel
	mu                                 sync.RWMutex
	accountMutationMu                  sync.Mutex // serializes account-set and scheduler mutations without nesting their locks
	accounts                           []*Account
	accountsByID                       map[int64]*Account // DBID -> Account 索引，与 accounts 同步维护，供 O(1) 查找
	accountSnapshot                    atomic.Pointer[accountListSnapshot]
	globalProxy                        string
	maxConcurrency                     atomic.Int64 // 每账号最大并发数
	testConcurrency                    atomic.Int64 // 批量测试并发数
	testModel                          atomic.Value // 测试连接使用的模型（string）
	testContent                        atomic.Value // 测试连接使用的输入内容（string）
	db                                 *database.DB
	tokenCache                         cache.TokenCache
	oauthRefreshLocksMu                sync.Mutex
	oauthRefreshLocks                  map[string]*oauthRefreshLocalLock
	workspaceLinkedMu                  sync.Mutex                     // 工作区联动熔断进程内去重
	workspaceLinkedRecent              map[string]workspaceLinkedMark // workspaceID → 去重窗口
	apiKeyGroupsMu                     sync.RWMutex
	apiKeyAllowedGroups                map[int64][]int64
	apiKeyAllowedGroupSets             map[int64]map[int64]struct{}
	apiKeyNoAffinityGroups             map[int64][]int64
	apiKeyNoAffinityGroupSets          map[int64]map[int64]struct{}
	apiKeyAllowedPlans                 map[int64][]string
	apiKeyAllowedPlanSets              map[int64]map[string]struct{}
	apiKeyUpstreamChannels             map[int64]string
	promptFilterNewAPIBindingsMu       sync.RWMutex
	promptFilterNewAPIBindings         map[int64]database.PromptFilterNewAPIBinding
	promptRiskTrustMu                  sync.RWMutex
	promptRiskTrustPolicies            map[string]database.PromptRiskTrustPolicy
	usageProbeMu                       sync.RWMutex
	usageProbe                         func(context.Context, *Account) error
	claudeTokenRefresh                 func(context.Context, string, string) (*ClaudeTokenData, error)
	usageProbeCompletion               func()
	codexModelRefreshHook              func(*Account)
	usageProbeBatch                    atomic.Bool
	antigravityCatalogBatch            atomic.Bool
	recoveryProbeBatch                 atomic.Bool
	autoCleanUnauthorized              atomic.Bool
	autoCleanRateLimited               atomic.Bool
	autoCleanFullUsage                 atomic.Bool
	autoCleanError                     atomic.Bool
	autoCleanExpired                   atomic.Bool
	lazyMode                           atomic.Bool
	codexOAuthKeepalive                atomic.Bool
	claudeOAuthKeepalive               atomic.Bool
	autoCleanupBatch                   atomic.Bool
	maxRetries                         atomic.Int64 // 请求失败最大重试次数（换号重试）
	maxRateLimitRetries                atomic.Int64 // 429 最大换号重试次数
	backgroundQuietHours               atomic.Pointer[backgroundQuietSchedule]
	backgroundRefreshInterval          atomic.Int64 // 后台刷新/探针巡检间隔（ns）
	usageProbeMaxAge                   atomic.Int64 // 用量探针快照最大缓存时长（ns）
	usageProbeConcurrency              atomic.Int64 // 用量探针并行度
	usageProbeResponsesFallbackEnabled atomic.Bool
	recoveryProbeInterval              atomic.Int64 // 恢复探测最小间隔（ns）
	backgroundRefreshWakeCh            chan struct{}
	// 到点即探：限流冷却 / 5h·7d 窗口重置的倒计时归零那一刻，精确唤醒一次 wham 探针，
	// 让用量进度条随官方窗口翻新立即刷新，而不是干等下一个巡检周期。
	// boundaryProbeWakeCh 由 wakeBoundaryProbe 非阻塞写入（任何锁下都安全），
	// 后台 goroutine 收到后全量扫描各账号最近边界并重排单个定时器。
	// armedBoundaryAt 记录当前已武装的最近边界（UnixNano，0=未武装），
	// 供 wakeBoundaryProbe 判断「新边界是否更早、值不值得打扰」。
	boundaryProbeWakeCh chan struct{}
	armedBoundaryAt     atomic.Int64
	lazyRefreshInFlight sync.Map
	// antigravityCoordinator 是 Antigravity 控制面协调器（Spec §4.2）：每账号
	// flight 单飞互斥 + 后台共享许可。NewStore 装配；经 antigravityFlightCoordinator
	// 惰性兜底，保证任何构造路径下手动同步都落入单账号 flight，不允许空转绕过。
	antigravityCoordinatorMu sync.Once
	antigravityCoordinator   *AntigravityCoordinator
	// antigravityQuotaScheduler 是 Antigravity groups summary 的周期调度器
	// （Spec §5.3）。由 StartAntigravityQuotaScheduler 幂等装配；Store.Stop 在
	// close(stopCh) 之前先停它，保证停机不再派发新的 summary 请求。
	antigravityQuotaSchedulerMu sync.Mutex
	antigravityQuotaScheduler   *antigravityQuotaScheduler
	stopCh                      chan struct{}
	usageFramePersist           *usageFramePersistQueue
	stopOnce                    sync.Once
	backgroundCtx               context.Context
	backgroundCancel            context.CancelFunc
	wg                          sync.WaitGroup

	// 代理池
	proxyPoolReloadMu    sync.Mutex
	proxyPoolLoader      func(context.Context) ([]*database.ProxyRow, error)
	proxyInventoryLoader func(context.Context) ([]*database.ProxyRow, error)
	proxyPool            []string // 已启用且测试未失败的代理 URL 列表
	proxyPoolSet         map[string]struct{}
	managedProxySet      map[string]struct{} // proxies 表中的全部 URL（含禁用/测挂）
	proxyPoolEnabled     bool                // 代理池是否开启
	proxyRoundRobin      atomic.Uint64       // 轮询计数器

	// Fast scheduler POC（默认关闭，通过环境变量启用）
	fastScheduler            atomic.Pointer[FastScheduler]
	fastSchedulerEnabled     atomic.Bool
	routingSchedulersMu      sync.RWMutex
	routingSchedulers        map[int64]*routingSchedulerEntry
	routingSchedulerAccounts int
	routingSchedulerAliases  int
	routingGeneration        atomic.Uint64
	indexedMissFallbackNS    atomic.Int64
	schedulerEngine          atomic.Value // string: legacy / shadow / indexed
	schedulerMetrics         *schedulerRuntimeMetrics
	availability             atomic.Pointer[availabilityHub]
	schedulerOutboxStarted   atomic.Bool
	dispatchReconcileStateMu sync.Mutex
	dispatchReconcileDone    chan struct{}
	dispatchReconciledAt     atomic.Int64

	// Codex 上游 WebSocket 相关（默认全部关闭，不影响现有 HTTP 路径）
	codexForceWebsocket atomic.Bool // 强制 Codex 上游走 WebSocket（复用连接池）
	// codexRequestCompression HTTP /responses 请求体 zstd 压缩，默认开启（对齐真实客户端）。
	// 与上面几项 WS 设置正交：WS 走 permessage-deflate，本项只作用于 HTTP 路径。
	codexRequestCompression         atomic.Bool
	codexWSKeepaliveEnabled         atomic.Bool  // 启用上游 WS 空闲连接保活（仅 Ping）
	codexWSKeepaliveIntervalSec     atomic.Int64 // WS 保活 Ping 间隔（秒），默认 60
	codexWSHideUpstreamErrors       atomic.Bool  // 隐藏上游 WS 原始错误，默认开启
	codexWSSilentRetryEnabled       atomic.Bool  // 首包前上游 WS 错误静默换号重试，默认开启
	codexWSSilentMaxRetries         atomic.Int64 // WS 静默换号最大重试次数，默认 2
	codexWSSizeRouterEnabled        atomic.Bool  // 1009 自学习体积路由，默认开启
	codexWSBusyMaxWaitSec           atomic.Int64 // busy session 等待上限（秒），默认 30（issue #413）
	codexWSBusyOverflowEnabled      atomic.Bool  // busy session 溢出到同账号兄弟连接，默认关闭
	codexWSBusyPatienceSec          atomic.Int64 // 触发溢出前的短等待（秒），默认 2
	codexWSStatelessSlots           atomic.Int64 // 每账号空白上游 WS 槽位预算，默认 8
	codexWSDownstreamKeepaliveSlots atomic.Int64
	overflowAutoCompactEnabled      atomic.Bool // 上下文超窗自动摘要重试（实验性，默认关闭，issue #415）
	disableChatCompletions          atomic.Bool // 全局禁用 /v1/chat/completions 端点（默认关闭，issue #807）
	compactViaResponsesEnabled      atomic.Bool // /v1/responses/compact 改写为 /responses body-signal 压缩，默认关闭
	firstTokenExcludesWsAcquire     atomic.Bool // 落库 first_token_ms 扣除 WS 取连耗时，默认关闭

	// 前置元数据 SSE 事件立即透传下游（旧版兼容，默认关闭，issue #425）
	codexPreflightSSEPassthroughEnabled atomic.Bool

	// Codex 思考截断自动续想（默认关闭，不影响现有路径）
	codexContinueThinkingEnabled atomic.Bool  // 检测到上游截断思考时自动续想并折叠成单响应
	codexContinueMaxRounds       atomic.Int64 // 单次请求最大续想轮数（含首轮），默认 8
	codexCLIVersionSyncEnabled   atomic.Bool  // 后台定时同步 Codex CLI 模拟版本，默认 true
	codexCLIVersionSyncInterval  atomic.Int64 // 定时同步间隔（小时），默认 12
	ignoreUsageLimitStatus       atomic.Bool  // 用量窗口只记录，不作为账号不可用证据

	// 重试间隔与传输错误重试策略（issue #331）
	retryIntervalMS       atomic.Int64 // 重试间隔毫秒，0 = 立即重试（旧行为）
	transportRetryPolicy  atomic.Value // 传输错误重试策略: rotate / sticky
	continuousRetryPolicy atomic.Value // database.ContinuousRetryPolicy（默认关闭）
	githubToken           atomic.Value // GitHub API token，仅发给 api.github.com（issue #522）
	githubProxyURL        atomic.Value // GitHub 域名专用出站代理，空回落全局/环境代理（issue #522）

	// 新导入/新建 Codex 账号默认盖上的指纹收敛档位: off / device / session / full
	codexFingerprintDefaultMode atomic.Value

	// 智能刷新调度器
	refreshScheduler atomic.Pointer[RefreshSchedulerIntegration]

	allowRemoteMigration          atomic.Bool  // 是否允许远程迁移拉取账号
	modelMapping                  atomic.Value // 模型映射 JSON 字符串
	codexModelMapping             atomic.Value // Codex 模型映射 JSON 字符串
	codexPlanModels               codexPlanModelPolicy
	codexModelAutoSyncMode        atomic.Value // string, off/free/all
	payloadRules                  atomic.Value // Payload 请求体重写规则 JSON 字符串
	reasoningEffortModels         atomic.Value // 带思考强度的模型别名 JSON 数组
	schedulerMode                 atomic.Value // string: "round_robin" / "remaining_quota" / "fill_first" / "reset_5h_first"
	affinityMode                  atomic.Value // string: "bounded" / "off" / "strict"
	affinitySpreadEnabled         atomic.Bool  // 新亲和键按 HRW 哈希散列选号(issue #484)
	claudeFingerprintDefault      atomic.Value // string: Claude 指纹模式全局默认（preserve/force;空=preserve）
	claudeDefaultTimezone         atomic.Value // string: 导入 Claude 账号时的默认 IANA 时区
	claudeSecurityConfig          atomic.Value // ClaudeSecurityConfig: ClaudeCode 出站安全策略
	claudeClientPolicy            atomic.Value // ClaudeClientPolicy: 全局 Claude Code 平台/版本策略快照
	claudeSessionWindowLimit      atomic.Int64 // Claude 账号默认并发会话窗口数（0=用全局 maxConcurrency）
	claudeCLIVersionSyncDisabled  atomic.Bool  // Claude CLI 版本自动同步是否关闭（零值=开启）
	claudeCLIVersionSyncIntervalH atomic.Int64 // Claude CLI 版本同步间隔小时（0=默认 12）
	claudeFirstTokenTimeoutSec    atomic.Int64 // Claude 路径首字超时秒（0=跟随全局）
	claudeFirstTokenTimeoutSet    atomic.Bool  // 首字超时是否被显式设置过（否则取默认 120）
	claudeStreamKeepaliveDisabled atomic.Bool  // Claude 流式首字前 SSE 保活是否关闭（零值=开启）
	grokAffinityMode              atomic.Value // string: "follow" / "bounded" / "off" / "strict"（"follow"=跟随全局）
	grokProbeEnabled              atomic.Bool  // 定期探测 Grok 账号状态是否开启（默认关）
	grokProbeIntervalMin          atomic.Int64 // 定期探测间隔（分钟，默认 30，下限 grokProbeMinIntervalMinutes）
	grokMaxRateLimitRetry         atomic.Int64 // Grok 请求限流(429)专属换号重试上限（0=跟随全局）
	grokFollowUpEffort            atomic.Value // GrokFollowUpEffortConfig
	grokQualityGuard              atomic.Value // GrokQualityGuardConfig（降智检测,issue #587）
	modelCooldownSettings         atomic.Value // database.ModelCooldownSettings
	promptFilterConfig            atomic.Value // promptFilterConfigState
	sessionMu                     sync.RWMutex
	sessionBindings               map[string]sessionAffinity
	sessionSlotBufferEnabled      atomic.Bool
	sessionSlotBufferNS           atomic.Int64
	sessionSlotSequence           uint64
	sessionSlotReservations       map[int64]map[string][]uint64

	globalAutoPause5hThreshold    float64  // protected by mu
	globalAutoPause7dThreshold    float64  // protected by mu
	autoPause5hGuardBandPercent   float64  // protected by mu, percentage points
	autoPause5hGuardConcurrency   int      // protected by mu, 0 = disabled
	smartPacingEnabled            bool     // protected by mu; issue #312 智能配速总开关
	smartPacingMinConcurrency     int      // protected by mu, 配速并发下限
	smartPacingWindows            string   // protected by mu, "5h,7d" / "5h" / "7d"
	groupAutoPauseThresholds      sync.Map // int64 -> [2]float64 {5h, 7d}
	groupBaseConcurrencyOverrides sync.Map // int64 -> int64; missing means inherit global
	groupNames                    sync.Map // int64 -> string; 组 ID→名，供 payload 规则按组名匹配
	groupProxyURLs                sync.Map // int64 -> []string; 组级代理列表(issue #479),missing = 未设置
}

// sessionAffinity 记录某个 sessionKey 当前粘附到哪个账号/代理。
//
// lastUsedAt 用于 bounded affinity 的逃逸条件(issue #584):
//   - 绑定空闲超过 sessionAffinityIdleEscape 后解绑,下次走完整挑号。活跃会话
//     永不因此换号——上游 prompt cache 按账号生效,中途轮换等于整段上下文按
//     未命中价重新计费;空闲超阈值后上游缓存本来已经过期,此时轮换才零代价。
//   - 上层在选号时还会检查"绑定账号当前是否还健康",非 healthy 直接换号
//
// boundAt / requestCount 仅作观测记录,不再参与逃逸判定。strict 模式不读逃逸
// 字段(行为退化为旧实现);off 模式根本不进入这条路径。
type sessionAffinity struct {
	accountID    int64
	proxyURL     string
	boundAt      time.Time
	requestCount int64
	lastUsedAt   time.Time
	expiresAt    time.Time
}

// SessionAffinityGuard carries the one-request decision made while selecting
// an account for an existing sticky session. A non-zero guard means the bound
// account was otherwise eligible but temporarily had no concurrency capacity,
// so the selected fallback must not replace the durable binding.
//
// The preserved account ID is intentionally private: callers may only pass the
// opaque decision back to Store when binding the selected account.
type SessionAffinityGuard struct {
	preserveAccountID int64
}

// PreservesExisting reports whether this selection is a temporary capacity
// spillover whose durable affinity must remain unchanged.
func (g SessionAffinityGuard) PreservesExisting() bool {
	return g.preserveAccountID != 0
}

const defaultSessionAffinityTTL = time.Hour

const maxSessionSlotBuffer = 60 * time.Second

// maxSessionBindings 会话粘性表的软上限。超限时在 bind 路径全量清一轮过期项。
const maxSessionBindings = 65536

// Bounded affinity 空闲逃逸默认阈值。上游 prompt cache 空闲约 5-10 分钟即被清理,
// 取 10 分钟保证轮换只发生在缓存已死的边界上。
const defaultAffinityIdleEscape = 10 * time.Minute

// Affinity 模式常量。affinity_mode 系统设置使用以下值。
const (
	AffinityModeBounded = "bounded" // 默认。粘性但有逃逸条件
	AffinityModeOff     = "off"     // 关闭粘性。每次都按调度策略重新挑号
	AffinityModeStrict  = "strict"  // 旧行为。粘到底,直到 TTL 过期或账号失败
)

const (
	accountCooldownCacheNamespace = "account-cooldown"
	modelCooldownCacheNamespace   = "model-cooldown"
	runtimeCooldownCacheTimeout   = 300 * time.Millisecond
)

type runtimeCooldownRecord = cache.RuntimeCooldown

func sessionAffinityTTL() time.Duration {
	raw := strings.TrimSpace(os.Getenv("CODEX_SESSION_AFFINITY_TTL"))
	if raw == "" {
		return defaultSessionAffinityTTL
	}
	if d, err := time.ParseDuration(raw); err == nil && d > 0 {
		return d
	}
	if seconds, err := strconv.Atoi(raw); err == nil && seconds > 0 {
		return time.Duration(seconds) * time.Second
	}
	return defaultSessionAffinityTTL
}

// sessionAffinityIdleEscape 返回 bounded 模式的空闲逃逸阈值,可用
// CODEX_SESSION_AFFINITY_IDLE_ESCAPE 覆盖(Duration 或纯秒数)。
func sessionAffinityIdleEscape() time.Duration {
	raw := strings.TrimSpace(os.Getenv("CODEX_SESSION_AFFINITY_IDLE_ESCAPE"))
	if raw == "" {
		return defaultAffinityIdleEscape
	}
	if d, err := time.ParseDuration(raw); err == nil && d > 0 {
		return d
	}
	if seconds, err := strconv.Atoi(raw); err == nil && seconds > 0 {
		return time.Duration(seconds) * time.Second
	}
	return defaultAffinityIdleEscape
}

func cooldownRuntimeContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), runtimeCooldownCacheTimeout)
}

func accountCooldownRuntimeKey(accountID int64) string {
	return strconv.FormatInt(accountID, 10)
}

func modelCooldownRuntimeKey(accountID int64, model string) string {
	return fmt.Sprintf("%d:%s", accountID, normalizeModelCooldownKey(model))
}

func normalizeCooldownReason(reason string) string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return "rate_limited"
	}
	return reason
}

func cooldownTTL(resetAt time.Time) (time.Duration, bool) {
	if resetAt.IsZero() {
		return 0, false
	}
	ttl := time.Until(resetAt)
	if ttl <= 0 {
		return 0, false
	}
	return ttl, true
}

func (s *Store) setCachedAccountCooldown(accountID int64, reason string, resetAt time.Time) {
	// 所有冷却设置（429 / premium 5h / usage_limit）都经此漏斗——在这里挂「到点即探」唤醒：
	// 冷却倒计时归零那一刻精确探针一次，刷新用量进度条。unauthorized 除外（探针必 401，无意义）。
	if normalizeCooldownReason(reason) != "unauthorized" {
		s.WakeBoundaryProbe(resetAt)
	}
	s.cacheAccountCooldownRecord(accountID, runtimeCooldownRecord{
		Reason: normalizeCooldownReason(reason), ResetAt: resetAt, UpdatedAt: time.Now(),
	})
}

// Publication is outside Account.mu and FastScheduler.mu. Native cache drivers
// merge atomically; older/custom TokenCache implementations retain SetRuntime.
func (s *Store) cacheAccountCooldownRecord(accountID int64, record runtimeCooldownRecord) runtimeCooldownRecord {
	if s == nil || s.tokenCache == nil || accountID == 0 {
		return record
	}
	ttl, ok := cooldownTTL(record.ResetAt)
	if !ok {
		return record
	}
	ctx, cancel := cooldownRuntimeContext()
	defer cancel()
	if merger, ok := s.tokenCache.(cache.RuntimeCooldownMerger); ok {
		merged, err := merger.MergeRuntimeCooldown(ctx, accountCooldownCacheNamespace, accountCooldownRuntimeKey(accountID), record)
		if err != nil {
			log.Printf("[账号 %d] 合并账号冷却缓存失败: %v", accountID, err)
			return record
		}
		return merged
	}
	payload, err := json.Marshal(record)
	if err != nil {
		log.Printf("[账号 %d] 序列化账号冷却缓存失败: %v", accountID, err)
		return record
	}
	if err := s.tokenCache.SetRuntime(ctx, accountCooldownCacheNamespace, accountCooldownRuntimeKey(accountID), payload, ttl); err != nil {
		log.Printf("[账号 %d] 写入账号冷却缓存失败: %v", accountID, err)
	}
	return record
}

func (s *Store) getCachedAccountCooldown(accountID int64) (runtimeCooldownRecord, bool) {
	if s == nil || s.tokenCache == nil || accountID == 0 {
		return runtimeCooldownRecord{}, false
	}
	ctx, cancel := cooldownRuntimeContext()
	defer cancel()
	payload, ok, err := s.tokenCache.GetRuntime(ctx, accountCooldownCacheNamespace, accountCooldownRuntimeKey(accountID))
	if err != nil {
		log.Printf("[账号 %d] 读取账号冷却缓存失败: %v", accountID, err)
		return runtimeCooldownRecord{}, false
	}
	if !ok || len(payload) == 0 {
		return runtimeCooldownRecord{}, false
	}
	var record runtimeCooldownRecord
	if err := json.Unmarshal(payload, &record); err != nil {
		log.Printf("[账号 %d] 解析账号冷却缓存失败: %v", accountID, err)
		s.deleteCachedAccountCooldown(accountID)
		return runtimeCooldownRecord{}, false
	}
	if !record.ResetAt.After(time.Now()) {
		s.deleteCachedAccountCooldown(accountID)
		return runtimeCooldownRecord{}, false
	}
	record.Reason = normalizeCooldownReason(record.Reason)
	return record, true
}

func (s *Store) deleteCachedAccountCooldown(accountID int64) {
	if s == nil || s.tokenCache == nil || accountID == 0 {
		return
	}
	ctx, cancel := cooldownRuntimeContext()
	defer cancel()
	if err := s.tokenCache.DeleteRuntime(ctx, accountCooldownCacheNamespace, accountCooldownRuntimeKey(accountID)); err != nil {
		log.Printf("[账号 %d] 删除账号冷却缓存失败: %v", accountID, err)
	}
}

// ForgetCachedAccountCooldown 清除账号在跨实例冷却缓存里的记录。
//
// 管理端在数据库层直接清掉 error / unauthorized 状态（重新导入、重新授权、
// 合并凭证）并重载运行时账号时必须一并调用：调度器每次挑号都会回读该缓存
// 并把冷却重新盖回内存账号，只清库不清缓存会让刚复活的账号继续被挡到
// 缓存 TTL（unauthorized 可达 24h）到期。
func (s *Store) ForgetCachedAccountCooldown(accountID int64) {
	s.deleteCachedAccountCooldown(accountID)
}

func (s *Store) applyCachedAccountCooldown(acc *Account, record runtimeCooldownRecord) {
	if s == nil || acc == nil || !record.ResetAt.After(time.Now()) {
		return
	}
	reason := normalizeCooldownReason(record.Reason)
	baseLimit := s.maxConcurrency.Load()
	acc.mu.Lock()
	current := runtimeCooldownRecord{Reason: acc.CooldownReason, ResetAt: acc.CooldownUtil}
	if acc.isTransientRateLimitCooldownLocked() {
		current.Kind = cache.CooldownKindTransient
	}
	if record.Kind == cache.CooldownKindTransient && (acc.Status == StatusError || accountDispatchBlocked(acc) || acc.healthTierLocked() == HealthTierBanned) {
		acc.mu.Unlock()
		return
	}
	if acc.Status == StatusCooldown && current.ResetAt.After(time.Now()) &&
		(current.Strength() > record.Strength() || current.Strength() == record.Strength() && current.ResetAt.After(record.ResetAt)) {
		acc.mu.Unlock()
		return
	}
	acc.Status = StatusCooldown
	acc.CooldownUtil = record.ResetAt
	acc.CooldownReason = reason
	acc.transientRateLimitUntil = time.Time{}
	if record.Kind == cache.CooldownKindTransient && reason == ResponsesRateLimitedCooldownReason {
		acc.transientRateLimitUntil = record.ResetAt
		acc.transientRateLimitBackoff = max(acc.transientRateLimitBackoff, record.BackoffLevel)
		acc.armTransientRateLimitRecoveryLocked(s)
	} else if acc.transientRateLimitTimer != nil {
		acc.transientRateLimitTimer.Stop()
		acc.transientRateLimitTimer = nil
	}
	now := time.Now()
	if !record.UpdatedAt.IsZero() {
		now = record.UpdatedAt
	}
	switch reason {
	case "unauthorized":
		acc.LastUnauthorizedAt = now
		acc.LastFailureAt = now
		acc.HealthTier = HealthTierBanned
	case "rate_limited_5h", ResponsesRateLimitedCooldownReason:
		acc.LastRateLimitedAt = now
		acc.LastFailureAt = now
		if acc.HealthTier != HealthTierBanned {
			acc.HealthTier = HealthTierRisky
		}
	case "rate_limited", "rate_limited_7d", "usage_limited", "usage_limit":
		acc.LastRateLimitedAt = now
		acc.LastFailureAt = now
		if acc.healthTierLocked() == HealthTierHealthy {
			acc.HealthTier = HealthTierWarm
		} else if acc.HealthTier != HealthTierBanned {
			acc.HealthTier = HealthTierRisky
		}
	}
	acc.recomputeSchedulerLocked(baseLimit)
	acc.mu.Unlock()
	s.fastSchedulerUpdate(acc)
}

func (s *Store) accountHasCachedCooldown(acc *Account) bool {
	if acc == nil {
		return false
	}
	record, ok := s.getCachedAccountCooldown(acc.DBID)
	if !ok {
		return false
	}
	s.applyCachedAccountCooldown(acc, record)
	if acc.IsAntigravityAPI() {
		acc.mu.RLock()
		recoverable := acc.antigravityUnauthorizedRecoveryLocked(time.Now())
		acc.mu.RUnlock()
		// Only the narrow OAuth-401 recovery exception may bypass an account
		// cooldown. Rate-limit, admin, and terminal cooldowns remain hard gates.
		return !recoverable
	}
	return true
}

func (s *Store) setCachedModelCooldown(accountID int64, cooldown ModelCooldown) {
	if s == nil || s.tokenCache == nil || accountID == 0 {
		return
	}
	key := normalizeModelCooldownKey(cooldown.Model)
	if key == "" {
		return
	}
	ttl, ok := cooldownTTL(cooldown.ResetAt)
	if !ok {
		return
	}
	payload, err := json.Marshal(runtimeCooldownRecord{
		Model:        key,
		Reason:       normalizeCooldownReason(cooldown.Reason),
		ResetAt:      cooldown.ResetAt,
		UpdatedAt:    cooldown.UpdatedAt,
		BackoffLevel: cooldown.BackoffLevel,
	})
	if err != nil {
		log.Printf("[账号 %d] 序列化模型冷却缓存失败 model=%s: %v", accountID, key, err)
		return
	}
	ctx, cancel := cooldownRuntimeContext()
	defer cancel()
	if err := s.tokenCache.SetRuntime(ctx, modelCooldownCacheNamespace, modelCooldownRuntimeKey(accountID, key), payload, ttl); err != nil {
		log.Printf("[账号 %d] 写入模型冷却缓存失败 model=%s: %v", accountID, key, err)
	}
}

func (s *Store) getCachedModelCooldown(accountID int64, model string) (runtimeCooldownRecord, bool) {
	return s.getCachedModelCooldownContext(context.Background(), accountID, model)
}

func (s *Store) getCachedModelCooldownContext(parent context.Context, accountID int64, model string) (runtimeCooldownRecord, bool) {
	if s == nil || s.tokenCache == nil || accountID == 0 || parent.Err() != nil {
		return runtimeCooldownRecord{}, false
	}
	key := normalizeModelCooldownKey(model)
	if key == "" {
		return runtimeCooldownRecord{}, false
	}
	ctx, cancel := context.WithTimeout(parent, runtimeCooldownCacheTimeout)
	defer cancel()
	if s.schedulerMetrics != nil {
		s.schedulerMetrics.modelCooldownCacheReads.Add(1)
	}
	payload, ok, err := s.tokenCache.GetRuntime(ctx, modelCooldownCacheNamespace, modelCooldownRuntimeKey(accountID, key))
	if err != nil {
		if parent.Err() == nil {
			log.Printf("[账号 %d] 读取模型冷却缓存失败 model=%s: %v", accountID, key, err)
		}
		return runtimeCooldownRecord{}, false
	}
	if !ok || len(payload) == 0 {
		return runtimeCooldownRecord{}, false
	}
	var record runtimeCooldownRecord
	if err := json.Unmarshal(payload, &record); err != nil {
		log.Printf("[账号 %d] 解析模型冷却缓存失败 model=%s: %v", accountID, key, err)
		s.deleteCachedModelCooldownContext(parent, accountID, key)
		return runtimeCooldownRecord{}, false
	}
	if !record.ResetAt.After(time.Now()) {
		s.deleteCachedModelCooldownContext(parent, accountID, key)
		return runtimeCooldownRecord{}, false
	}
	record.Model = key
	record.Reason = normalizeCooldownReason(record.Reason)
	return record, true
}

func (s *Store) deleteCachedModelCooldown(accountID int64, model string) {
	s.deleteCachedModelCooldownContext(context.Background(), accountID, model)
}

func (s *Store) deleteCachedModelCooldownContext(parent context.Context, accountID int64, model string) {
	if s == nil || s.tokenCache == nil || accountID == 0 || parent.Err() != nil {
		return
	}
	key := normalizeModelCooldownKey(model)
	if key == "" {
		return
	}
	ctx, cancel := context.WithTimeout(parent, runtimeCooldownCacheTimeout)
	defer cancel()
	if err := s.tokenCache.DeleteRuntime(ctx, modelCooldownCacheNamespace, modelCooldownRuntimeKey(accountID, key)); err != nil {
		if parent.Err() == nil {
			log.Printf("[账号 %d] 删除模型冷却缓存失败 model=%s: %v", accountID, key, err)
		}
	}
}

func (s *Store) applyCachedModelCooldown(acc *Account, model string, record runtimeCooldownRecord) {
	if acc == nil || !record.ResetAt.After(time.Now()) {
		return
	}
	updatedAt := record.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = time.Now()
	}
	key := normalizeModelCooldownKey(model)
	if key == "" {
		key = normalizeModelCooldownKey(record.Model)
	}
	if key == "" {
		return
	}
	acc.mu.Lock()
	if acc.ModelCooldowns == nil {
		acc.ModelCooldowns = make(map[string]ModelCooldown)
	}
	acc.ModelCooldowns[key] = ModelCooldown{
		Model:        key,
		Reason:       normalizeCooldownReason(record.Reason),
		ResetAt:      record.ResetAt,
		UpdatedAt:    updatedAt,
		BackoffLevel: record.BackoffLevel,
	}
	acc.mu.Unlock()
}

func (s *Store) accountHasCachedModelCooldown(acc *Account, model string) bool {
	return s.accountHasCachedModelCooldownContext(context.Background(), acc, model)
}

func (s *Store) accountHasCachedModelCooldownContext(ctx context.Context, acc *Account, model string) bool {
	if acc == nil {
		return false
	}
	key := normalizeModelCooldownKey(model)
	if key == "" {
		return false
	}
	if acc.IsModelRateLimited(key) {
		return true
	}
	record, ok := s.getCachedModelCooldownContext(ctx, acc.DBID, key)
	if !ok {
		return false
	}
	s.applyCachedModelCooldown(acc, key, record)
	return true
}

// WithModelCooldownFilter wraps a request model filter with Redis-backed model cooldown checks.
func (s *Store) WithModelCooldownFilter(model string, filter AccountFilter) AccountFilter {
	if s == nil || normalizeModelCooldownKey(model) == "" {
		return filter
	}
	return s.WithModelCooldownFilterContext(context.Background(), model, filter)
}

// WithModelCooldownFilterContext stops Redis reads when the downstream request
// is canceled. A canceled read must reject the candidate, not fail open into a
// fresh upstream request after the client has already disconnected.
func (s *Store) WithModelCooldownFilterContext(ctx context.Context, model string, filter AccountFilter) AccountFilter {
	if ctx == nil {
		ctx = context.Background()
	}
	return func(acc *Account) bool {
		if acc == nil || ctx.Err() != nil {
			return false
		}
		if filter != nil && !filter(acc) {
			return false
		}
		return s.ModelCooldownAllowsContext(ctx, acc, model)
	}
}

// ModelCooldownAllowsContext checks the actual upstream model when its name
// becomes known only after resolving a candidate account's mapping.
func (s *Store) ModelCooldownAllowsContext(ctx context.Context, acc *Account, model string) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	if acc == nil || ctx.Err() != nil {
		return false
	}
	blocked := s != nil && s.accountHasCachedModelCooldownContext(ctx, acc, model)
	return ctx.Err() == nil && !blocked
}

// WithAntigravityCooldownFilterContext 是 Antigravity 渠道的跨实例模型冷却过滤。
//
// Antigravity 的一个公开档位（gemini-3.8-flash-high）可能与另一个档位
// （gemini-3.8-flash-low）共用同一个上游 wire 模型（gemini-3.8-flash-tiered），
// 而 Gemini 配额又按整个 family 计量。多实例部署时，另一实例写入的 wireModel 或
// family 冷却在本实例的内存里不可见，只按 publicModel 过滤就会把已被上游限流的
// 账号再次选中。这里对候选账号依次检查 publicModel、wireModel 与 familyKey 三个
// 键的共享缓存冷却，命中即过滤，并把读到的远端冷却同步进本地账号。
//
// familyKey 由调用方决定：非 Gemini 模型传空串即可。ctx 取消时按「拒绝候选」处理，
// 与 WithModelCooldownFilterContext 保持同一 fail-closed 语义。
func (s *Store) WithAntigravityCooldownFilterContext(ctx context.Context, publicModel, wireModel, familyKey string, filter AccountFilter) AccountFilter {
	if ctx == nil {
		ctx = context.Background()
	}
	keys := antigravityCooldownFilterKeys(publicModel, wireModel, familyKey)
	return func(acc *Account) bool {
		if acc == nil || ctx.Err() != nil {
			return false
		}
		if filter != nil && !filter(acc) {
			return false
		}
		if ctx.Err() != nil {
			return false
		}
		if s == nil || len(keys) == 0 {
			return true
		}
		for _, key := range keys {
			if s.accountHasCachedModelCooldownContext(ctx, acc, key) {
				return false
			}
			if ctx.Err() != nil {
				return false
			}
		}
		return true
	}
}

// antigravityCooldownFilterKeys 把 publicModel / wireModel / familyKey 归一化成去重后
// 的冷却键列表（保持该顺序），空键与重复键被丢弃。
func antigravityCooldownFilterKeys(publicModel, wireModel, familyKey string) []string {
	keys := make([]string, 0, 3)
	seen := make(map[string]struct{}, 3)
	for _, model := range []string{publicModel, wireModel, familyKey} {
		key := normalizeModelCooldownKey(model)
		if key == "" {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		keys = append(keys, key)
	}
	return keys
}

// WithAntigravityAwareCooldownFilterContext 是「渠道未限定（auto Key）」请求的冷却过滤。
//
// 下游 Key 没有指定上游渠道时，候选池里既可能有 Antigravity 账号（native Gemini
// generateContent/countTokens 被 antigravityOAuthChannelAccountFilter 硬限定为
// Antigravity OAuth，Responses / Chat / Messages 也允许 Antigravity 账号），也可能有
// 其它渠道的账号，而请求侧无法预先知道最终会落到哪一类。这里按候选账号自身的类型选择
// 检查范围：
//   - IsAntigravityAPI() 的候选：与 WithAntigravityCooldownFilterContext 完全一致的
//     publicModel / wireModel / familyKey 三键检查（去重），闭合「另一实例写入的 wire
//     或 family 冷却在本实例选号时看不见」的缺口；
//   - 其它候选：与 WithModelCooldownFilterContext 完全一致的单一 publicModel 检查，
//     行为不变。
//
// 下游 filter 对每个候选只调用一次（两个分支共用同一次求值）；ctx 取消时按「拒绝候选」
// 处理，与上面两个过滤器保持同一 fail-closed 语义。
func (s *Store) WithAntigravityAwareCooldownFilterContext(ctx context.Context, publicModel, wireModel, familyKey string, filter AccountFilter) AccountFilter {
	if ctx == nil {
		ctx = context.Background()
	}
	antigravityKeys := antigravityCooldownFilterKeys(publicModel, wireModel, familyKey)
	publicKey := normalizeModelCooldownKey(publicModel)
	return func(acc *Account) bool {
		if acc == nil || ctx.Err() != nil {
			return false
		}
		if filter != nil && !filter(acc) {
			return false
		}
		if ctx.Err() != nil {
			return false
		}
		if s == nil {
			return true
		}
		keys := antigravityKeys
		if !acc.IsAntigravityAPI() {
			// 非 Antigravity 候选只看 publicModel，与既有单键语义完全一致。
			if publicKey == "" {
				return true
			}
			keys = []string{publicKey}
		}
		for _, key := range keys {
			if s.accountHasCachedModelCooldownContext(ctx, acc, key) {
				return false
			}
			if ctx.Err() != nil {
				return false
			}
		}
		return true
	}
}

func fastSchedulerEnabledFromEnv() bool {
	for _, key := range []string{"FAST_SCHEDULER_ENABLED", "CODEX_FAST_SCHEDULER"} {
		if truthyEnv(os.Getenv(key)) {
			return true
		}
	}
	return false
}

func truthyEnv(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on", "enable", "enabled":
		return true
	default:
		return false
	}
}

// NewStore 创建账号管理器
func NewStore(db *database.DB, tc cache.TokenCache, settings *database.SystemSettings) *Store {
	if settings == nil {
		settings = &database.SystemSettings{
			MaxConcurrency:                     2,
			TestConcurrency:                    50,
			TestModel:                          "gpt-5.4",
			TestContent:                        DefaultTestContent,
			BackgroundRefreshIntervalMinutes:   2,
			UsageProbeMaxAgeMinutes:            10,
			UsageProbeConcurrency:              defaultUsageProbeConcurrency,
			UsageProbeResponsesFallbackEnabled: true,
			RecoveryProbeIntervalMinutes:       30,
			LazyMode:                           false,
			ProxyURL:                           "",
			MaxRateLimitRetries:                1,
			SchedulerMode:                      "round_robin",
			CodexRequestCompression:            true,
			CodexWSHideUpstreamErrors:          true,
			CodexWSSilentRetryEnabled:          true,
			CodexWSSilentMaxRetries:            2,
			CodexWSSizeRouterEnabled:           true,
			CodexWSBusyAcquireMaxWaitSec:       30,
			CodexWSBusyPatienceSec:             2,
			CodexWSStatelessSlots:              8,
			CodexWSDownstreamKeepaliveSlots:    database.DefaultCodexWSDownstreamKeepaliveSlots,
			CodexContinueMaxRounds:             8,
			AutoPause5hGuardBandPercent:        defaultAutoPause5hGuardBandPercent,
			AutoPause5hGuardConcurrency:        defaultAutoPause5hGuardConcurrency,
			SmartPacingMinConcurrency:          defaultSmartPacingMinConcurrency,
			SmartPacingWindows:                 "5h,7d",
		}
	}
	backgroundCtx, backgroundCancel := context.WithCancel(context.Background())
	s := &Store{
		globalProxy:                settings.ProxyURL,
		db:                         db,
		tokenCache:                 tc,
		backgroundRefreshWakeCh:    make(chan struct{}, 1),
		boundaryProbeWakeCh:        make(chan struct{}, 1),
		stopCh:                     make(chan struct{}),
		usageFramePersist:          newUsageFramePersistQueue(),
		backgroundCtx:              backgroundCtx,
		backgroundCancel:           backgroundCancel,
		schedulerMetrics:           newSchedulerRuntimeMetrics(),
		routingSchedulers:          make(map[int64]*routingSchedulerEntry),
		proxyPoolEnabled:           settings.ProxyPoolEnabled,
		sessionBindings:            make(map[string]sessionAffinity),
		sessionSlotReservations:    make(map[int64]map[string][]uint64),
		promptFilterNewAPIBindings: make(map[int64]database.PromptFilterNewAPIBinding),
		oauthRefreshLocks:          make(map[string]*oauthRefreshLocalLock),
		antigravityCoordinator:     NewAntigravityCoordinator(4),
	}
	s.maxConcurrency.Store(int64(settings.MaxConcurrency))
	s.usageFramePersist.start(s)
	s.testConcurrency.Store(int64(settings.TestConcurrency))
	s.codexRequestCompression.Store(settings.CodexRequestCompression)
	s.availability.Store(newAvailabilityHub())
	s.publishAccountSnapshot(nil)
	s.sessionSlotBufferEnabled.Store(settings.SessionSlotBufferEnabled)
	s.SetSessionSlotBuffer(time.Duration(database.NormalizeSessionSlotBufferSeconds(settings.SessionSlotBufferSeconds)) * time.Second)
	if db != nil {
		s.proxyPoolLoader = db.ListEnabledProxies
		s.proxyInventoryLoader = db.ListProxies
	}
	s.testModel.Store(settings.TestModel)
	s.testContent.Store(NormalizeTestContent(settings.TestContent))
	if err := s.SetBackgroundQuietHours(settings.BackgroundQuietHours); err != nil {
		log.Printf("忽略无效的巡检暂停时段: %v", err)
	}
	s.SetBackgroundRefreshInterval(time.Duration(settings.BackgroundRefreshIntervalMinutes) * time.Minute)
	s.SetUsageProbeMaxAge(time.Duration(settings.UsageProbeMaxAgeMinutes) * time.Minute)
	s.SetUsageProbeConcurrency(settings.UsageProbeConcurrency)
	s.SetUsageProbeResponsesFallbackEnabled(settings.UsageProbeResponsesFallbackEnabled)
	s.SetRecoveryProbeInterval(time.Duration(settings.RecoveryProbeIntervalMinutes) * time.Minute)
	s.autoCleanUnauthorized.Store(settings.AutoCleanUnauthorized)
	s.autoCleanRateLimited.Store(settings.AutoCleanRateLimited)
	s.autoCleanFullUsage.Store(settings.AutoCleanFullUsage)
	s.autoCleanError.Store(settings.AutoCleanError)
	s.autoCleanExpired.Store(settings.AutoCleanExpired)
	s.lazyMode.Store(settings.LazyMode)
	s.codexOAuthKeepalive.Store(settings.CodexOAuthKeepaliveEnabled)
	s.claudeOAuthKeepalive.Store(settings.ClaudeOAuthKeepaliveEnabled)
	retries := int64(settings.MaxRetries)
	if retries <= 0 {
		retries = 2 // 默认重试 2 次
	}
	s.maxRetries.Store(retries)
	rateLimitRetries := int64(settings.MaxRateLimitRetries)
	if rateLimitRetries < 0 {
		rateLimitRetries = 0
	}
	s.maxRateLimitRetries.Store(rateLimitRetries)
	s.allowRemoteMigration.Store(settings.AllowRemoteMigration)
	s.schedulerMode.Store(settings.SchedulerMode)
	s.SetAffinityMode(settings.AffinityMode)
	s.SetSessionAffinitySpread(settings.SessionAffinitySpread)
	s.SetGrokAffinityMode(grokAffinityModeFromConfig(settings.GrokConfig))
	applyClaudeConfigToStore(s, settings.ClaudeConfig)
	s.SetGrokProbeConfig(grokProbeConfigFromConfig(settings.GrokConfig))
	s.SetGrokMaxRateLimitRetries(grokMaxRateLimitRetriesFromConfig(settings.GrokConfig))
	s.SetGrokFollowUpEffortConfig(GrokFollowUpEffortConfigFromJSON(settings.GrokConfig))
	s.SetGrokQualityGuardConfig(GrokQualityGuardConfigFromJSON(settings.GrokConfig))
	SetConfiguredGrokOAuthClientID(grokOAuthClientIDFromConfig(settings.GrokConfig))
	if settings.ModelMapping != "" {
		s.modelMapping.Store(settings.ModelMapping)
	}
	if settings.CodexModelMapping != "" {
		s.codexModelMapping.Store(settings.CodexModelMapping)
	}
	s.SetCodexPlanModelAllowlists(settings.CodexPlanModelAllowlists)
	s.SetCodexModelAutoSyncMode(settings.CodexModelAutoSyncMode)
	if settings.PayloadRules != "" {
		s.payloadRules.Store(settings.PayloadRules)
	}
	if settings.ReasoningEffortModels != "" {
		s.reasoningEffortModels.Store(settings.ReasoningEffortModels)
	}
	promptFilterCfg, promptFilterAdvancedRaw := promptFilterConfigFromSettings(settings)
	if err := s.SetPromptFilterConfigWithAdvancedRaw(promptFilterCfg, promptFilterAdvancedRaw); err != nil {
		// promptFilterAdvancedRaw is already validated by
		// promptFilterConfigFromSettings. Keep a defensive fallback so a corrupt
		// persisted value can never prevent Store initialization.
		s.SetPromptFilterConfig(promptFilterCfg)
	}
	// 新调度引擎环境变量优先；未配置时兼容旧 fast_scheduler_enabled。
	legacyFastEnabled := fastSchedulerEnabledFromEnv() || settings.FastSchedulerEnabled
	engineSetting := strings.TrimSpace(os.Getenv("CODEX_SCHEDULER_ENGINE"))
	if engineSetting == "" {
		engineSetting = settings.SchedulerEngine
	}
	engine := normalizeSchedulerEngine(engineSetting, legacyFastEnabled)
	s.schedulerEngine.Store(engine)
	fastEnabled := engine != "legacy"
	s.fastSchedulerEnabled.Store(fastEnabled)
	if fastEnabled {
		scheduler := NewFastScheduler(int64(settings.MaxConcurrency), s.GetSchedulerMode())
		s.configureFastScheduler(scheduler)
		s.fastScheduler.Store(scheduler)
		log.Printf("调度引擎已启用: engine=%s", engine)
	}

	// Codex 上游 WebSocket 相关设置（默认关闭，不影响现有路径）
	s.codexForceWebsocket.Store(settings.CodexForceWebsocket)
	s.codexRequestCompression.Store(settings.CodexRequestCompression)
	s.codexWSKeepaliveEnabled.Store(settings.CodexWSKeepaliveEnabled)
	s.codexWSKeepaliveIntervalSec.Store(normalizeWSKeepaliveInterval(settings.CodexWSKeepaliveIntervalSec))
	s.codexWSHideUpstreamErrors.Store(settings.CodexWSHideUpstreamErrors)
	s.codexWSSilentRetryEnabled.Store(settings.CodexWSSilentRetryEnabled)
	s.codexWSSilentMaxRetries.Store(normalizeWSSilentMaxRetries(settings.CodexWSSilentMaxRetries))
	s.codexWSSizeRouterEnabled.Store(settings.CodexWSSizeRouterEnabled)
	s.codexWSBusyMaxWaitSec.Store(int64(database.NormalizeCodexWSBusyAcquireMaxWaitSec(settings.CodexWSBusyAcquireMaxWaitSec)))
	s.codexWSBusyOverflowEnabled.Store(settings.CodexWSBusyOverflowEnabled)
	s.codexWSBusyPatienceSec.Store(int64(database.NormalizeCodexWSBusyPatienceSec(settings.CodexWSBusyPatienceSec)))
	s.codexWSStatelessSlots.Store(int64(database.NormalizeCodexWSStatelessSlots(settings.CodexWSStatelessSlots)))
	s.SetCodexWSDownstreamKeepaliveSlots(settings.CodexWSDownstreamKeepaliveSlots)
	s.overflowAutoCompactEnabled.Store(settings.OverflowAutoCompactEnabled)
	s.disableChatCompletions.Store(settings.DisableChatCompletions)
	s.compactViaResponsesEnabled.Store(settings.CompactViaResponsesEnabled)
	s.codexPreflightSSEPassthroughEnabled.Store(settings.CodexPreflightSSEPassthroughEnabled)
	s.firstTokenExcludesWsAcquire.Store(settings.FirstTokenExcludesWsAcquire)
	s.codexContinueThinkingEnabled.Store(settings.CodexContinueThinkingEnabled)
	s.codexContinueMaxRounds.Store(int64(database.NormalizeCodexContinueMaxRounds(settings.CodexContinueMaxRounds)))
	s.codexCLIVersionSyncEnabled.Store(settings.CodexCLIVersionSyncEnabled)
	s.codexCLIVersionSyncInterval.Store(int64(database.NormalizeCodexCLIVersionSyncIntervalHours(settings.CodexCLIVersionSyncIntervalHours)))
	s.ignoreUsageLimitStatus.Store(settings.IgnoreUsageLimitStatus)
	s.retryIntervalMS.Store(int64(normalizeRetryIntervalMS(settings.RetryIntervalMS)))
	s.transportRetryPolicy.Store(database.NormalizeTransportRetryPolicy(settings.TransportRetryPolicy))
	continuousPolicy := database.ParseContinuousRetryPolicy(settings.ContinuousRetryPolicy)
	if strings.TrimSpace(settings.ContinuousRetryPolicy) == "" {
		continuousPolicy = database.DefaultContinuousRetryPolicy()
	}
	s.continuousRetryPolicy.Store(continuousPolicy)
	s.codexFingerprintDefaultMode.Store(NormalizeCodexFingerprintMode(settings.CodexFingerprintDefaultMode))
	s.githubToken.Store(strings.TrimSpace(settings.GithubToken))
	s.githubProxyURL.Store(strings.TrimSpace(settings.GithubProxyURL))
	s.SetModelCooldownSettings(database.ModelCooldownSettings{
		RelayMode:           settings.RelayModelCooldownMode,
		RelaySeconds:        settings.RelayModelCooldownSeconds,
		RelayBackoffEnabled: settings.RelayModelCooldownBackoffEnabled,
		OAuthMode:           settings.OAuthModelCooldownMode,
		OAuthSeconds:        settings.OAuthModelCooldownSeconds,
		OAuthBackoffEnabled: settings.OAuthModelCooldownBackoffEnabled,

		OAuthUnsupportedDisabled: settings.OAuthUnsupportedModelCooldownDisabled,
		OAuthUnsupportedSeconds:  settings.OAuthUnsupportedModelCooldownSeconds,
	})

	s.globalAutoPause5hThreshold = normalizeQuotaAutoPauseThreshold(settings.AutoPause5hThreshold)
	s.globalAutoPause7dThreshold = normalizeQuotaAutoPauseThreshold(settings.AutoPause7dThreshold)
	s.autoPause5hGuardBandPercent = normalizeAutoPause5hGuardBandPercent(settings.AutoPause5hGuardBandPercent)
	s.autoPause5hGuardConcurrency = normalizeAutoPause5hGuardConcurrency(settings.AutoPause5hGuardConcurrency)
	s.smartPacingEnabled = settings.SmartPacingEnabled
	s.smartPacingMinConcurrency = normalizeSmartPacingMinConcurrency(settings.SmartPacingMinConcurrency)
	s.smartPacingWindows = normalizeSmartPacingWindows(settings.SmartPacingWindows)

	// 加载代理池（含全部托管 URL，供禁用后 fail-closed 识别）
	if s.proxyPoolLoader != nil {
		if err := s.ReloadProxyPool(); err != nil {
			log.Printf("代理池加载失败: %v", err)
		}
	}

	return s
}

func (s *Store) getFastScheduler() *FastScheduler {
	if s == nil || !s.fastSchedulerEnabled.Load() {
		return nil
	}
	return s.fastScheduler.Load()
}

func (s *Store) configureFastScheduler(scheduler *FastScheduler) {
	if s == nil || scheduler == nil {
		return
	}
	scheduler.mu.Lock()
	scheduler.metrics = s.schedulerMetrics
	scheduler.mu.Unlock()
	scheduler.SetGroupCheck(s.APIKeyAllowsAccount)
	scheduler.SetAcquireFunc(func(acc *Account, concurrencyLimit int64) bool {
		return s.tryAcquireAccount(acc, concurrencyLimit, false)
	})
}

func (s *Store) rebuildFastScheduler() {
	if s == nil {
		return
	}
	s.invalidateRoutingSchedulers()
	if !s.fastSchedulerEnabled.Load() {
		return
	}
	scheduler := s.BuildFastScheduler()
	s.configureFastScheduler(scheduler)
	s.fastScheduler.Store(scheduler)
}

func (s *Store) recomputeAllAccountSchedulerState() {
	if s == nil {
		return
	}
	baseLimit := s.maxConcurrency.Load()
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, acc := range s.accounts {
		if acc == nil {
			continue
		}
		acc.mu.Lock()
		acc.recomputeSchedulerLocked(baseLimit)
		acc.mu.Unlock()
	}
}

func (s *Store) fastSchedulerUpdate(acc *Account) {
	if s == nil || acc == nil {
		return
	}
	scheduler := s.getFastScheduler()
	if scheduler != nil {
		scheduler.Update(acc)
	}
	if s.GetSchedulerMode() == SchedulerModeReset5hFirst {
		s.refreshRoutingReset5hAccount(acc)
	}
	s.notifySchedulerAccountAvailability(acc, true)
}

// RefreshUsageFrameScheduler applies an in-memory usage snapshot to the fast
// scheduler and wakes queued dispatchers without touching the database. The
// connection-level WS frame path updates the snapshot on the read pump, so the
// scheduler is refreshed separately from the persistence-throttled path.
func (s *Store) RefreshUsageFrameScheduler(acc *Account) {
	s.fastSchedulerUpdate(acc)
}

func (s *Store) fastSchedulerRemove(dbID int64) {
	if s == nil || dbID == 0 {
		return
	}
	scheduler := s.getFastScheduler()
	if scheduler != nil {
		scheduler.Remove(dbID)
	}
	s.notifySchedulerAvailability()
}

func (s *Store) SetFastSchedulerEnabled(enabled bool) {
	if s == nil {
		return
	}
	if enabled {
		s.schedulerEngine.Store("indexed")
	} else {
		s.schedulerEngine.Store("legacy")
	}
	s.fastSchedulerEnabled.Store(enabled)
	if enabled {
		s.recomputeAllAccountSchedulerState()
		s.rebuildFastScheduler()
		s.notifySchedulerAvailability()
		return
	}
	s.fastScheduler.Store(nil)
	s.invalidateRoutingSchedulers()
	s.notifySchedulerAvailability()
}

func (s *Store) FastSchedulerEnabled() bool {
	if s == nil {
		return false
	}
	return s.fastSchedulerEnabled.Load()
}

// normalizeWSKeepaliveInterval 把 WS 保活间隔(秒)归一,非正值 → 默认 60。
func normalizeWSKeepaliveInterval(sec int) int64 {
	if sec <= 0 {
		return 60
	}
	return int64(sec)
}

// normalizeWSSilentMaxRetries 把 WS 静默重试次数限制在 0-10。
func normalizeWSSilentMaxRetries(retries int) int64 {
	if retries < 0 {
		return 0
	}
	if retries > 10 {
		return 10
	}
	return int64(retries)
}

// SetCodexForceWebsocket 设置"强制 Codex 上游走 WebSocket"开关（运行时热更新）。
func (s *Store) SetCodexForceWebsocket(enabled bool) {
	if s == nil {
		return
	}
	s.codexForceWebsocket.Store(enabled)
}

// CodexForceWebsocket 返回是否强制 Codex 上游走 WebSocket。
func (s *Store) CodexForceWebsocket() bool {
	if s == nil {
		return false
	}
	return s.codexForceWebsocket.Load()
}

// SetCodexRequestCompression 设置 HTTP 请求体 zstd 压缩开关（运行时热更新）。
func (s *Store) SetCodexRequestCompression(enabled bool) {
	if s == nil {
		return
	}
	s.codexRequestCompression.Store(enabled)
}

// CodexRequestCompression 返回是否对 HTTP /responses 请求体做 zstd 压缩。
// nil store 回落到 true：该项默认开启，取不到配置时应保持与真实客户端一致的行为。
func (s *Store) CodexRequestCompression() bool {
	if s == nil {
		return true
	}
	return s.codexRequestCompression.Load()
}

// SetCodexWSKeepaliveEnabled 设置上游 WS 空闲连接保活开关（运行时热更新）。
func (s *Store) SetCodexWSKeepaliveEnabled(enabled bool) {
	if s == nil {
		return
	}
	s.codexWSKeepaliveEnabled.Store(enabled)
}

// CodexWSKeepaliveEnabled 返回是否启用上游 WS 连接保活。
func (s *Store) CodexWSKeepaliveEnabled() bool {
	if s == nil {
		return false
	}
	return s.codexWSKeepaliveEnabled.Load()
}

// SetCodexWSKeepaliveIntervalSec 设置 WS 保活 Ping 间隔（秒）。
func (s *Store) SetCodexWSKeepaliveIntervalSec(sec int) {
	if s == nil {
		return
	}
	s.codexWSKeepaliveIntervalSec.Store(normalizeWSKeepaliveInterval(sec))
}

// CodexWSKeepaliveIntervalSec 返回 WS 保活 Ping 间隔（秒），最小 60。
func (s *Store) CodexWSKeepaliveIntervalSec() int {
	if s == nil {
		return 60
	}
	v := s.codexWSKeepaliveIntervalSec.Load()
	if v <= 0 {
		return 60
	}
	return int(v)
}

// SetCodexWSHideUpstreamErrors 设置是否向客户端隐藏上游 WS 原始错误。
func (s *Store) SetCodexWSHideUpstreamErrors(enabled bool) {
	if s == nil {
		return
	}
	s.codexWSHideUpstreamErrors.Store(enabled)
}

// CodexWSHideUpstreamErrors 返回是否向客户端隐藏上游 WS 原始错误。
func (s *Store) CodexWSHideUpstreamErrors() bool {
	if s == nil {
		return true
	}
	return s.codexWSHideUpstreamErrors.Load()
}

// SetCodexWSSilentRetryEnabled 设置首包前 WS 上游错误是否静默换号重试。
func (s *Store) SetCodexWSSilentRetryEnabled(enabled bool) {
	if s == nil {
		return
	}
	s.codexWSSilentRetryEnabled.Store(enabled)
}

// CodexWSSilentRetryEnabled 返回首包前 WS 上游错误是否静默换号重试。
func (s *Store) CodexWSSilentRetryEnabled() bool {
	if s == nil {
		return true
	}
	return s.codexWSSilentRetryEnabled.Load()
}

// SetCodexWSSizeRouterEnabled 设置是否启用 1009 自学习体积路由。
func (s *Store) SetCodexWSSizeRouterEnabled(enabled bool) {
	if s == nil {
		return
	}
	s.codexWSSizeRouterEnabled.Store(enabled)
}

// CodexWSSizeRouterEnabled 返回是否启用 1009 自学习体积路由。
func (s *Store) CodexWSSizeRouterEnabled() bool {
	if s == nil {
		return true
	}
	return s.codexWSSizeRouterEnabled.Load()
}

// SetCodexWSSilentMaxRetries 设置 WS 静默换号最大重试次数。
func (s *Store) SetCodexWSSilentMaxRetries(retries int) {
	if s == nil {
		return
	}
	s.codexWSSilentMaxRetries.Store(normalizeWSSilentMaxRetries(retries))
}

// CodexWSSilentMaxRetries 返回 WS 静默换号最大重试次数。
func (s *Store) CodexWSSilentMaxRetries() int {
	if s == nil {
		return 2
	}
	return int(s.codexWSSilentMaxRetries.Load())
}

// SetCodexWSBusyAcquireMaxWaitSec 设置 busy session 等待上限（秒）。
func (s *Store) SetCodexWSBusyAcquireMaxWaitSec(seconds int) {
	if s == nil {
		return
	}
	s.codexWSBusyMaxWaitSec.Store(int64(database.NormalizeCodexWSBusyAcquireMaxWaitSec(seconds)))
}

// CodexWSBusyAcquireMaxWaitSec 返回 busy session 等待上限（秒）。
func (s *Store) CodexWSBusyAcquireMaxWaitSec() int {
	if s == nil {
		return 30
	}
	return int(s.codexWSBusyMaxWaitSec.Load())
}

// SetCodexWSBusyOverflowEnabled 设置是否允许 busy session 溢出到同账号兄弟连接。
func (s *Store) SetCodexWSBusyOverflowEnabled(enabled bool) {
	if s == nil {
		return
	}
	s.codexWSBusyOverflowEnabled.Store(enabled)
}

// CodexWSBusyOverflowEnabled 返回是否允许 busy session 溢出到同账号兄弟连接。
func (s *Store) CodexWSBusyOverflowEnabled() bool {
	if s == nil {
		return false
	}
	return s.codexWSBusyOverflowEnabled.Load()
}

// SetOverflowAutoCompactEnabled 设置是否开启上下文超窗自动摘要重试（实验性）。
func (s *Store) SetOverflowAutoCompactEnabled(enabled bool) {
	if s == nil {
		return
	}
	s.overflowAutoCompactEnabled.Store(enabled)
}

// OverflowAutoCompactEnabled 返回是否开启上下文超窗自动摘要重试（实验性）。
func (s *Store) OverflowAutoCompactEnabled() bool {
	if s == nil {
		return false
	}
	return s.overflowAutoCompactEnabled.Load()
}

// SetDisableChatCompletions 设置是否全局禁用 /v1/chat/completions 端点。
func (s *Store) SetDisableChatCompletions(disabled bool) {
	if s == nil {
		return
	}
	s.disableChatCompletions.Store(disabled)
}

// DisableChatCompletions 返回是否全局禁用 /v1/chat/completions 端点。
func (s *Store) DisableChatCompletions() bool {
	if s == nil {
		return false
	}
	return s.disableChatCompletions.Load()
}

// SetCompactViaResponsesEnabled 设置是否把 /v1/responses/compact 改写为 /responses body-signal 压缩。
func (s *Store) SetCompactViaResponsesEnabled(enabled bool) {
	if s == nil {
		return
	}
	s.compactViaResponsesEnabled.Store(enabled)
}

// CompactViaResponsesEnabled 返回是否把 /v1/responses/compact 改写为 /responses body-signal 压缩。
func (s *Store) CompactViaResponsesEnabled() bool {
	if s == nil {
		return false
	}
	return s.compactViaResponsesEnabled.Load()
}

// SetCodexPreflightSSEPassthroughEnabled 设置是否将前置元数据 SSE 事件立即透传下游（旧版兼容）。
func (s *Store) SetCodexPreflightSSEPassthroughEnabled(enabled bool) {
	if s == nil {
		return
	}
	s.codexPreflightSSEPassthroughEnabled.Store(enabled)
}

// CodexPreflightSSEPassthroughEnabled 返回是否将前置元数据 SSE 事件立即透传下游（旧版兼容）。
func (s *Store) CodexPreflightSSEPassthroughEnabled() bool {
	if s == nil {
		return false
	}
	return s.codexPreflightSSEPassthroughEnabled.Load()
}

// SetFirstTokenExcludesWsAcquire 设置落库 first_token_ms 是否扣除 WS 取连耗时。
func (s *Store) SetFirstTokenExcludesWsAcquire(enabled bool) {
	if s == nil {
		return
	}
	s.firstTokenExcludesWsAcquire.Store(enabled)
}

// FirstTokenExcludesWsAcquire 返回落库 first_token_ms 是否扣除 WS 取连耗时。
func (s *Store) FirstTokenExcludesWsAcquire() bool {
	if s == nil {
		return false
	}
	return s.firstTokenExcludesWsAcquire.Load()
}

// SetCodexWSBusyPatienceSec 设置触发溢出前的短等待（秒）。
func (s *Store) SetCodexWSBusyPatienceSec(seconds int) {
	if s == nil {
		return
	}
	s.codexWSBusyPatienceSec.Store(int64(database.NormalizeCodexWSBusyPatienceSec(seconds)))
}

// CodexWSBusyPatienceSec 返回触发溢出前的短等待（秒）。
func (s *Store) CodexWSBusyPatienceSec() int {
	if s == nil {
		return 2
	}
	return int(s.codexWSBusyPatienceSec.Load())
}

// SetGithubToken 设置 GitHub API token（仅发给 api.github.com）。
func (s *Store) SetGithubToken(token string) {
	if s == nil {
		return
	}
	s.githubToken.Store(strings.TrimSpace(token))
}

// GithubToken 返回配置的 GitHub API token，空表示未配置。
func (s *Store) GithubToken() string {
	if s == nil {
		return ""
	}
	if v, ok := s.githubToken.Load().(string); ok {
		return v
	}
	return ""
}

// SetGithubProxyURL 设置 GitHub 域名专用出站代理。
func (s *Store) SetGithubProxyURL(proxyURL string) {
	if s == nil {
		return
	}
	s.githubProxyURL.Store(strings.TrimSpace(proxyURL))
}

// GithubProxyURL 返回 GitHub 域名专用出站代理，空表示回落全局/环境代理。
func (s *Store) GithubProxyURL() string {
	if s == nil {
		return ""
	}
	if v, ok := s.githubProxyURL.Load().(string); ok {
		return v
	}
	return ""
}

// SetCodexWSStatelessSlots 设置每个账号的空白上游 WS 连接槽位预算。
func (s *Store) SetCodexWSStatelessSlots(slots int) {
	if s == nil {
		return
	}
	s.codexWSStatelessSlots.Store(int64(database.NormalizeCodexWSStatelessSlots(slots)))
}

// CodexWSStatelessSlots 返回每个账号的空白上游 WS 连接槽位预算。
func (s *Store) CodexWSStatelessSlots() int {
	if s == nil {
		return 8
	}
	return int(s.codexWSStatelessSlots.Load())
}

// SetCodexContinueThinkingEnabled 设置是否在上游截断思考时自动续想。
func (s *Store) SetCodexContinueThinkingEnabled(enabled bool) {
	if s == nil {
		return
	}
	s.codexContinueThinkingEnabled.Store(enabled)
}

// CodexContinueThinkingEnabled 返回是否在上游截断思考时自动续想。
func (s *Store) CodexContinueThinkingEnabled() bool {
	if s == nil {
		return false
	}
	return s.codexContinueThinkingEnabled.Load()
}

// SetCodexContinueMaxRounds 设置单次请求最大续想轮数（含首轮）。
func (s *Store) SetCodexContinueMaxRounds(rounds int) {
	if s == nil {
		return
	}
	s.codexContinueMaxRounds.Store(int64(database.NormalizeCodexContinueMaxRounds(rounds)))
}

// CodexContinueMaxRounds 返回单次请求最大续想轮数（含首轮）。
func (s *Store) CodexContinueMaxRounds() int {
	if s == nil {
		return 8
	}
	return int(s.codexContinueMaxRounds.Load())
}

// SetCodexCLIVersionSyncEnabled 设置是否后台定时同步 Codex CLI 模拟版本。
func (s *Store) SetCodexCLIVersionSyncEnabled(enabled bool) {
	if s == nil {
		return
	}
	s.codexCLIVersionSyncEnabled.Store(enabled)
}

// CodexCLIVersionSyncEnabled 返回是否后台定时同步 Codex CLI 模拟版本。
func (s *Store) CodexCLIVersionSyncEnabled() bool {
	if s == nil {
		return true
	}
	return s.codexCLIVersionSyncEnabled.Load()
}

// SetCodexCLIVersionSyncIntervalHours 设置定时同步间隔（小时，钳到 1-720）。
func (s *Store) SetCodexCLIVersionSyncIntervalHours(hours int) {
	if s == nil {
		return
	}
	s.codexCLIVersionSyncInterval.Store(int64(database.NormalizeCodexCLIVersionSyncIntervalHours(hours)))
}

// CodexCLIVersionSyncIntervalHours 返回定时同步间隔（小时）。
func (s *Store) CodexCLIVersionSyncIntervalHours() int {
	if s == nil {
		return 12
	}
	return int(s.codexCLIVersionSyncInterval.Load())
}

// GetProxyURL 获取全局代理地址
func (s *Store) GetProxyURL() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.globalProxy
}

// SetProxyURL 更新全局代理地址
func (s *Store) SetProxyURL(url string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.globalProxy = url
}

// NextProxy 轮询获取下一个代理 URL
func (s *Store) NextProxy() string {
	s.mu.RLock()
	enabled := s.proxyPoolEnabled
	pool := s.proxyPool
	s.mu.RUnlock()

	if !enabled || len(pool) == 0 {
		return s.GetProxyURL() // fallback 全局单代理
	}
	idx := s.proxyRoundRobin.Add(1)
	return pool[idx%uint64(len(pool))]
}

// ResolveProxyForAccount returns the effective proxy for account-bound internal calls.
// Priority: account proxy > group proxy > sticky proxy pool > global proxy > direct.
// A pin to a managed proxy that is disabled, test-failed, or deleted does not
// fall through and does not go direct while the proxy pool is enabled (issue #517).
func (s *Store) ResolveProxyForAccount(acc *Account) string {
	proxyURL, _ := s.resolveProxyForAccountSnapshot(acc)
	return proxyURL
}

// resolveProxyForAccountSnapshot returns both the selected proxy and whether
// direct egress is permitted from one proxy-policy snapshot. Holding the store
// read lock across selection prevents an account pin from being rejected under
// one pool configuration and then authorized as direct under another.
func (s *Store) resolveProxyForAccountSnapshot(acc *Account) (string, bool) {
	if s == nil {
		return "", false
	}

	var accountID int64
	var accountProxy string
	var groupIDs []int64
	// Resin 承担 Codex 出站时,代理池 fail-closed 对 Codex 账号不再成立:出口 IP 由
	// Resin 提供,池空或绑定的托管代理已禁用都不会让它脏 IP 直连。选出的代理照常返回
	// (Resin 模式下执行器只拿它做审计),只有 usable 判定放行。中继型账号不经 Resin,
	// 仍按原规则(issue #679)。
	resinCarriesEgress := false
	if acc != nil {
		acc.mu.RLock()
		accountID = acc.DBID
		accountProxy = strings.TrimSpace(acc.ProxyURL)
		groupIDs = cloneInt64Slice(acc.GroupIDs)
		resinCarriesEgress = ResinEgressEnabled() && !acc.isRelayStyleLocked()
		acc.mu.RUnlock()
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	managedProxyUnavailable := func(proxy string) bool {
		if !s.proxyPoolEnabled {
			return false
		}
		if _, managed := s.managedProxySet[proxy]; !managed {
			return false
		}
		_, enabled := s.proxyPoolSet[proxy]
		return !enabled
	}
	if accountProxy != "" {
		if managedProxyUnavailable(accountProxy) {
			return "", resinCarriesEgress
		}
		return accountProxy, true
	}

	for _, groupID := range groupIDs {
		urls := s.getGroupProxyURLs(groupID)
		if len(urls) == 0 {
			continue
		}
		start := stickyProxyIndex(accountID, len(urls))
		for i := 0; i < len(urls); i++ {
			proxy := strings.TrimSpace(urls[(start+i)%len(urls)])
			if proxy == "" || managedProxyUnavailable(proxy) {
				continue
			}
			return proxy, true
		}
	}

	if s.proxyPoolEnabled && len(s.proxyPool) > 0 {
		start := stickyProxyIndex(accountID, len(s.proxyPool))
		for i := 0; i < len(s.proxyPool); i++ {
			if proxy := strings.TrimSpace(s.proxyPool[(start+i)%len(s.proxyPool)]); proxy != "" {
				return proxy, true
			}
		}
	}

	proxyURL := strings.TrimSpace(s.globalProxy)
	return proxyURL, proxyURL != "" || !s.proxyPoolEnabled || resinCarriesEgress
}

// resolveGroupProxyForAccount 返回账号按组继承的代理(issue #479):按 GroupIDs
// 顺序取第一个配置了代理的组,组内按账号 ID 粘性选一条——free 号池最怕账号↔
// 出口 IP 漂移互相牵连,粘性保证同账号稳定走同一条代理。未命中返回空串。
func (s *Store) resolveGroupProxyForAccount(acc *Account) string {
	if s == nil || acc == nil {
		return ""
	}
	acc.mu.RLock()
	accountID := acc.DBID
	groupIDs := cloneInt64Slice(acc.GroupIDs)
	acc.mu.RUnlock()
	for _, groupID := range groupIDs {
		urls := s.getGroupProxyURLs(groupID)
		if len(urls) == 0 {
			continue
		}
		start := stickyProxyIndex(accountID, len(urls))
		for i := 0; i < len(urls); i++ {
			proxy := strings.TrimSpace(urls[(start+i)%len(urls)])
			if proxy == "" || s.managedProxyUnavailable(proxy) {
				continue
			}
			return proxy
		}
	}
	return ""
}

func (s *Store) resolveFallbackProxyForAccount(accountID int64) string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if s.proxyPoolEnabled && len(s.proxyPool) > 0 {
		start := stickyProxyIndex(accountID, len(s.proxyPool))
		for i := 0; i < len(s.proxyPool); i++ {
			if proxy := strings.TrimSpace(s.proxyPool[(start+i)%len(s.proxyPool)]); proxy != "" {
				return proxy
			}
		}
	}

	return strings.TrimSpace(s.globalProxy)
}

func stickyProxyIndex(accountID int64, poolSize int) int {
	if poolSize <= 1 {
		return 0
	}
	if accountID <= 0 {
		return 0
	}
	return int((accountID - 1) % int64(poolSize))
}

func proxyRowURL(p *database.ProxyRow) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(p.URL)
}

func collectProxyURLs(rows []*database.ProxyRow) []string {
	urls := make([]string, 0, len(rows))
	for _, p := range rows {
		if url := proxyRowURL(p); url != "" {
			urls = append(urls, url)
		}
	}
	return urls
}

// managedProxyUnavailable reports that url is a proxies-table member that is
// not currently in the enabled pool. Custom account/group proxy URLs that were
// never added to the pool are not managed and stay usable.
func (s *Store) managedProxyUnavailable(proxyURL string) bool {
	if s == nil {
		return false
	}
	proxyURL = strings.TrimSpace(proxyURL)
	if proxyURL == "" {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.proxyPoolEnabled {
		return false
	}
	if _, managed := s.managedProxySet[proxyURL]; !managed {
		return false
	}
	if _, enabled := s.proxyPoolSet[proxyURL]; enabled {
		return false
	}
	return true
}

// ManagedProxyUnavailable is the exported form of managedProxyUnavailable.
func (s *Store) ManagedProxyUnavailable(proxyURL string) bool {
	return s.managedProxyUnavailable(proxyURL)
}

// AccountHasUsableEgress reports whether this account can reach upstream without
// violating proxy-pool fail-closed: when the pool is on, an empty resolved
// proxy would have meant direct/dirty-IP, so the account is skipped instead.
func (s *Store) AccountHasUsableEgress(acc *Account) bool {
	_, usable := s.ResolveUsableProxyForAccount(acc)
	return usable
}

func (s *Store) accountHasUsableEgress(acc *Account) bool {
	_, usable := s.ResolveUsableProxyForAccount(acc)
	return usable
}

// ResolveUsableProxyForAccount returns the exact proxy decision a caller must
// use together with its fail-closed usability result. Proxy selection and the
// direct-egress decision come from one policy snapshot, so a concurrent pool
// reconfiguration cannot turn a rejected managed proxy into an empty direct
// request.
func (s *Store) ResolveUsableProxyForAccount(acc *Account) (string, bool) {
	if s == nil || acc == nil {
		return "", false
	}
	return s.resolveProxyForAccountSnapshot(acc)
}

func (s *Store) withUsableEgressFilter(filter AccountFilter) AccountFilter {
	return func(acc *Account) bool {
		if !s.accountHasUsableEgress(acc) {
			return false
		}
		if filter != nil && !filter(acc) {
			return false
		}
		return true
	}
}

// GetProxyPoolEnabled 获取代理池开关状态
func (s *Store) GetProxyPoolEnabled() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.proxyPoolEnabled
}

// SetProxyPoolEnabled 设置代理池开关
func (s *Store) SetProxyPoolEnabled(enabled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.proxyPoolEnabled = enabled
}

// ReloadProxyPool 从数据库重新加载代理池
func (s *Store) ReloadProxyPool() error {
	s.proxyPoolReloadMu.Lock()
	defer s.proxyPoolReloadMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	loader := s.proxyPoolLoader
	if loader == nil {
		return errors.New("proxy pool loader is not configured")
	}
	proxies, err := loader(ctx)
	if err != nil {
		return err
	}
	enabledURLs := collectProxyURLs(proxies)
	managedURLs := enabledURLs
	auditRows := proxies
	if inventory := s.proxyInventoryLoader; inventory != nil {
		allProxies, invErr := inventory(ctx)
		if invErr != nil {
			return invErr
		}
		managedURLs = collectProxyURLs(allProxies)
		auditRows = allProxies
	}
	s.mu.Lock()
	s.proxyPool = enabledURLs
	s.proxyPoolSet = buildProxyPoolSet(enabledURLs)
	s.managedProxySet = buildProxyPoolSet(managedURLs)
	s.proxyAuditLabels = make(map[string]ProxyAuditLabel, len(auditRows))
	for _, row := range auditRows {
		if row != nil {
			name := strings.TrimSpace(row.Label)
			if name == "" {
				name = "proxy"
			}
			s.proxyAuditLabels[row.URL] = ProxyAuditLabel{ID: row.ID, Name: name}
		}
	}
	s.mu.Unlock()
	log.Printf("代理池已重新加载: %d 个活跃代理", len(enabledURLs))
	return nil
}

// UnusableManagedProxies returns the subset of proxyURLs that are known to the
// proxy table but absent from the enabled set — disabled, test-failed, or
// deleted. It mirrors the fail-closed rule in resolveProxyForAccountSnapshot:
// while the pool is enabled, an account pinned to one of these has no usable
// egress and will not be scheduled. Callers use it to warn instead of silently
// importing accounts that cannot serve traffic.
func (s *Store) UnusableManagedProxies(proxyURLs []string) []string {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.proxyPoolEnabled {
		return nil
	}
	var unusable []string
	for _, raw := range proxyURLs {
		proxyURL := strings.TrimSpace(raw)
		if proxyURL == "" {
			continue
		}
		if _, managed := s.managedProxySet[proxyURL]; !managed {
			continue
		}
		if _, enabled := s.proxyPoolSet[proxyURL]; !enabled {
			unusable = append(unusable, proxyURL)
		}
	}
	return unusable
}

// RemoveProxyURLs immediately removes proxies from the in-memory pool. It uses
// the same serialization lock as ReloadProxyPool so an older reload snapshot
// cannot publish the removed URLs afterward.
func (s *Store) RemoveProxyURLs(proxyURLs []string) {
	if s == nil {
		return
	}
	removeSet := buildProxyPoolSet(proxyURLs)
	if len(removeSet) == 0 {
		return
	}

	s.proxyPoolReloadMu.Lock()
	s.mu.Lock()
	filtered := make([]string, 0, len(s.proxyPool))
	for _, proxyURL := range s.proxyPool {
		if _, remove := removeSet[strings.TrimSpace(proxyURL)]; !remove {
			filtered = append(filtered, proxyURL)
		}
	}
	s.proxyPool = filtered
	s.proxyPoolSet = buildProxyPoolSet(filtered)
	s.mu.Unlock()
	s.proxyPoolReloadMu.Unlock()

	s.sessionMu.Lock()
	for key, binding := range s.sessionBindings {
		if _, remove := removeSet[strings.TrimSpace(binding.proxyURL)]; remove {
			delete(s.sessionBindings, key)
		}
	}
	s.sessionMu.Unlock()
}

// GetAutoCleanUnauthorized 获取是否自动清理 401 账号
func (s *Store) GetAutoCleanUnauthorized() bool {
	return s.autoCleanUnauthorized.Load()
}

// SetAutoCleanUnauthorized 设置是否自动清理 401 账号
func (s *Store) SetAutoCleanUnauthorized(enabled bool) {
	s.autoCleanUnauthorized.Store(enabled)
}

// GetAutoCleanRateLimited 获取是否自动清理 429 账号
func (s *Store) GetAutoCleanRateLimited() bool {
	return s.autoCleanRateLimited.Load()
}

// SetAutoCleanRateLimited 设置是否自动清理 429 账号
func (s *Store) SetAutoCleanRateLimited(enabled bool) {
	s.autoCleanRateLimited.Store(enabled)
}

// GetAutoCleanFullUsage 获取是否自动清理用量满的账号
func (s *Store) GetAutoCleanFullUsage() bool {
	return s.autoCleanFullUsage.Load()
}

// SetAutoCleanFullUsage 设置是否自动清理用量满的账号
func (s *Store) SetAutoCleanFullUsage(enabled bool) {
	s.autoCleanFullUsage.Store(enabled)
}

// GetAutoCleanError 获取是否自动清理 error 账号
func (s *Store) GetAutoCleanError() bool {
	return s.autoCleanError.Load()
}

// SetAutoCleanError 设置是否自动清理 error 账号
func (s *Store) SetAutoCleanError(enabled bool) {
	s.autoCleanError.Store(enabled)
}

// GetAutoCleanExpired 获取是否自动清理过期账号
func (s *Store) GetAutoCleanExpired() bool {
	return s.autoCleanExpired.Load()
}

// SetAutoCleanExpired 设置是否自动清理过期账号
func (s *Store) SetAutoCleanExpired(enabled bool) {
	s.autoCleanExpired.Store(enabled)
}

// GetLazyMode 获取是否启用惰性模式。
func (s *Store) GetLazyMode() bool {
	return s.lazyMode.Load()
}

// SetLazyMode 设置惰性模式。启用后不主动刷新/探测账号，只在调度命中时刷新 AT。
func (s *Store) SetLazyMode(enabled bool) {
	s.lazyMode.Store(enabled)
	s.rebuildFastScheduler()
}

// SetBackgroundRefreshInterval 设置后台刷新/探针巡检间隔。
func (s *Store) SetBackgroundRefreshInterval(d time.Duration) {
	if d <= 0 {
		d = defaultBackgroundRefreshInterval
	}
	s.backgroundRefreshInterval.Store(int64(d))
	select {
	case s.backgroundRefreshWakeCh <- struct{}{}:
	default:
	}
}

// GetBackgroundRefreshInterval 获取后台刷新/探针巡检间隔。
func (s *Store) GetBackgroundRefreshInterval() time.Duration {
	d := time.Duration(s.backgroundRefreshInterval.Load())
	if d <= 0 {
		return defaultBackgroundRefreshInterval
	}
	return d
}

// SetUsageProbeMaxAge 设置用量探针最大缓存时长。
func (s *Store) SetUsageProbeMaxAge(d time.Duration) {
	if d <= 0 {
		d = defaultUsageProbeMaxAge
	}
	s.usageProbeMaxAge.Store(int64(d))
}

// GetUsageProbeMaxAge 获取用量探针最大缓存时长。
func (s *Store) GetUsageProbeMaxAge() time.Duration {
	d := time.Duration(s.usageProbeMaxAge.Load())
	if d <= 0 {
		return defaultUsageProbeMaxAge
	}
	return d
}

// SetUsageProbeConcurrency 设置用量探针并行度。
func (s *Store) SetUsageProbeConcurrency(n int) {
	if n <= 0 {
		n = defaultUsageProbeConcurrency
	}
	if n > 128 {
		n = 128
	}
	s.usageProbeConcurrency.Store(int64(n))
}

// GetUsageProbeConcurrency 获取用量探针并行度。
func (s *Store) GetUsageProbeConcurrency() int {
	n := int(s.usageProbeConcurrency.Load())
	if n <= 0 {
		return defaultUsageProbeConcurrency
	}
	return n
}

// SetUsageProbeResponsesFallbackEnabled 设置 wham 失败后是否允许发送真实 /responses 探针。
func (s *Store) SetUsageProbeResponsesFallbackEnabled(enabled bool) {
	s.usageProbeResponsesFallbackEnabled.Store(enabled)
}

// UsageProbeResponsesFallbackEnabled 获取 wham 失败后是否允许发送真实 /responses 探针。
func (s *Store) UsageProbeResponsesFallbackEnabled() bool {
	if s == nil {
		return true
	}
	return s.usageProbeResponsesFallbackEnabled.Load()
}

// UsageProbeRunning reports whether a batch usage probe is currently active.
func (s *Store) UsageProbeRunning() bool {
	if s == nil {
		return false
	}
	return s.usageProbeBatch.Load()
}

// SetRecoveryProbeInterval 设置恢复探测最小间隔。
func (s *Store) SetRecoveryProbeInterval(d time.Duration) {
	if d <= 0 {
		d = defaultRecoveryProbeInterval
	}
	s.recoveryProbeInterval.Store(int64(d))
}

// GetRecoveryProbeInterval 获取恢复探测最小间隔。
func (s *Store) GetRecoveryProbeInterval() time.Duration {
	d := time.Duration(s.recoveryProbeInterval.Load())
	if d <= 0 {
		return defaultRecoveryProbeInterval
	}
	return d
}

// RecoveryProbeRunning reports whether a batch recovery probe is currently active.
func (s *Store) RecoveryProbeRunning() bool {
	if s == nil {
		return false
	}
	return s.recoveryProbeBatch.Load()
}

// AutoCleanupRunning reports whether an automatic cleanup pass is currently active.
func (s *Store) AutoCleanupRunning() bool {
	if s == nil {
		return false
	}
	return s.autoCleanupBatch.Load()
}

// CleanExpiredNow 立即执行一次过期清理，返回清理数量
func (s *Store) CleanExpiredNow() int {
	return s.CleanExpiredAccounts(context.Background(), 30*time.Minute)
}

// Init 初始化：从数据库加载账号
func (s *Store) Init(ctx context.Context) error {
	// Capture the durable change-log position before the full snapshot. Events
	// committed while loadFromDB is running are replayed after publication.
	outboxWatermark := int64(0)
	if s.db != nil {
		var err error
		outboxWatermark, err = s.db.SchedulerOutboxHighWatermark(ctx)
		if err != nil {
			return fmt.Errorf("读取调度 outbox 水位失败: %w", err)
		}
		// Other replicas may have changed the rules after NewStore received
		// its settings and before this watermark. Later updates arrive via outbox.
		settings, err := s.db.GetSchedulerRuntimeSettings(ctx)
		if err != nil {
			return fmt.Errorf("读取 Codex 套餐模型设置失败: %w", err)
		}
		if settings != nil {
			s.SetCodexPlanModelAllowlists(settings.CodexPlanModelAllowlists)
			s.SetCodexModelAutoSyncMode(settings.CodexModelAutoSyncMode)
		}
	}
	// 1. 从数据库加载账号到内存
	if err := s.loadFromDB(ctx); err != nil {
		return err
	}
	if err := s.LoadPromptFilterNewAPIBindings(ctx); err != nil {
		return fmt.Errorf("加载 NewAPI 平台绑定失败: %w", err)
	}
	s.startSchedulerOutboxConsumer(outboxWatermark)

	if len(s.accounts) == 0 {
		log.Println("⚠ 数据库中暂无账号，请通过管理后台添加")
		return nil
	}

	s.rebuildFastScheduler()

	// 2. 统计可用账号，RT 账号的刷新交给 StartBackgroundRefresh 处理
	available := 0
	for _, acc := range s.accounts {
		if acc.IsAvailable() {
			available++
		}
	}
	log.Printf("账号初始化完成: %d/%d 可用", available, len(s.accounts))
	return nil
}

// loadFromDB 从数据库加载账号
func (s *Store) loadFromDB(ctx context.Context) error {
	var pauseErr error
	ctx, pauseErr = s.withIntelligencePauses(ctx)
	if pauseErr != nil {
		return pauseErr
	}
	rows, err := s.db.ListActive(ctx)
	if err != nil {
		return fmt.Errorf("从数据库加载账号失败: %w", err)
	}
	modelCooldowns := make(map[int64][]*database.AccountModelCooldownRow)
	if cooldownRows, err := s.db.ListActiveModelCooldowns(ctx); err == nil {
		for _, row := range cooldownRows {
			modelCooldowns[row.AccountID] = append(modelCooldowns[row.AccountID], row)
		}
	} else {
		log.Printf("加载模型冷却状态失败: %v", err)
	}
	if err := s.db.ClearExpiredModelCooldowns(ctx); err != nil {
		log.Printf("清理过期模型冷却状态失败: %v", err)
	}

	for _, row := range rows {
		account := s.buildAccountFromRow(ctx, row, modelCooldowns)
		if account == nil {
			continue
		}
		account.grokRuntimeSink = s
		s.accounts = append(s.accounts, account)
	}

	s.rebuildAccountIndex()
	s.publishAccountSnapshot(s.accounts)
	log.Printf("从数据库加载了 %d 个账号", len(s.accounts))
	if groups, err := s.db.ListAccountGroups(ctx); err == nil {
		for _, g := range groups {
			if g.AutoPause5hThreshold > 0 || g.AutoPause7dThreshold > 0 {
				s.groupAutoPauseThresholds.Store(g.ID, [2]float64{g.AutoPause5hThreshold, g.AutoPause7dThreshold})
			}
			if g.BaseConcurrencyOverride.Valid {
				s.groupBaseConcurrencyOverrides.Store(g.ID, g.BaseConcurrencyOverride.Int64)
			}
			s.SetGroupProxyURLs(g.ID, g.ProxyURLs)
			s.groupNames.Store(g.ID, strings.TrimSpace(g.Name))
		}
	}
	if memberships, err := s.db.ListAccountGroupMemberships(ctx); err == nil {
		s.ApplyAccountGroupMemberships(memberships)
	} else {
		log.Printf("加载账号分组失败: %v", err)
	}
	if err := s.LoadAPIKeyAllowedGroups(ctx); err != nil {
		log.Printf("加载 API Key 分组限制失败: %v", err)
	}
	return nil
}

// antigravityAccessFenceReasonFromRow 报告持久化事实是否仍呈访问拒绝类硬围栏
// （quota forbidden 或 entitlements 明确 Allowed=false），否则返回空串。
// 与 antigravityPersistedHardFence 前两个分支同构，供手动同步的行级状态投影
// 与管理端结果映射复用。
func antigravityAccessFenceReasonFromRow(row *database.AccountRow) string {
	if row == nil || !strings.EqualFold(strings.TrimSpace(row.GetCredential("upstream_type")), UpstreamAntigravity) {
		return ""
	}
	if raw := strings.TrimSpace(row.GetCredential("antigravity_quota")); raw != "" {
		var quota AntigravityQuotaSnapshot
		if json.Unmarshal([]byte(raw), &quota) == nil && quota.Forbidden {
			return "Google quota API denied access"
		}
	}
	permissionsRaw := strings.TrimSpace(row.GetCredential("antigravity_permissions"))
	if permissionsRaw == "" {
		permissionsRaw = strings.TrimSpace(row.GetCredential("antigravity_entitlements"))
	}
	if permissionsRaw != "" {
		var permissions AntigravityEntitlements
		if json.Unmarshal([]byte(permissionsRaw), &permissions) == nil && !permissions.Allowed &&
			(strings.TrimSpace(permissions.Reason) != "" || !permissions.UpdatedAt.IsZero()) {
			reason := strings.TrimSpace(permissions.Reason)
			if reason == "" {
				reason = "Google account is not allowed to use Antigravity"
			}
			return reason
		}
	}
	return ""
}

// antigravityPersistedHardFence projects only authoritative, durable provider
// facts into runtime availability. Missing or malformed snapshots remain
// fail-open; an explicit forbidden quota, observed Allowed=false permission,
// or permanent OAuth failure is a hard fence until a later successful sync
// replaces the persisted fact.
func antigravityPersistedHardFence(row *database.AccountRow) (reason string, permanentRefresh bool) {
	if row == nil || !strings.EqualFold(strings.TrimSpace(row.GetCredential("upstream_type")), UpstreamAntigravity) {
		return "", false
	}
	if accessReason := antigravityAccessFenceReasonFromRow(row); accessReason != "" {
		return accessReason, false
	}
	if syncErr := strings.TrimSpace(row.GetCredential("antigravity_sync_error")); syncErr != "" {
		if permanentErr := strings.TrimSpace(row.GetCredential(antigravityPermanentRefreshErrorCredentialKey)); permanentErr != "" && permanentErr == syncErr {
			return syncErr, true
		}
		if strings.Contains(strings.ToLower(syncErr), "changed google principal") {
			return syncErr, false
		}
		if strings.HasPrefix(syncErr, antigravityIdentityRevalidationErrorPrefix) {
			return syncErr, false
		}
	}
	return "", false
}

// antigravityQuotaEpochFromRow 读取 credentials JSON 的 antigravity_quota_epoch 失效
// 纪元基线，缺失或非法一律 0（Spec §4.1 失效纪元）。
func antigravityQuotaEpochFromRow(row *database.AccountRow) int64 {
	if row == nil {
		return 0
	}
	epoch, ok := row.GetCredentialInt64("antigravity_quota_epoch")
	if !ok || epoch < 0 {
		return 0
	}
	return epoch
}

// buildAccountFromRow 将数据库账号行转换为运行时账号；凭据缺失或不可用时返回 nil。
func (s *Store) buildAccountFromRow(ctx context.Context, row *database.AccountRow, modelCooldowns map[int64][]*database.AccountModelCooldownRow) *Account {
	rt := row.GetCredential("refresh_token")
	st := row.GetCredential("session_token")
	at := row.GetCredential("access_token")
	upstreamType := row.GetCredential("upstream_type")
	baseURL := row.GetCredential("base_url")
	apiKey := row.GetCredential("api_key")
	modelState := row.CodexModelState()
	models := normalizeModelList(modelState.Models)
	modelMapping := strings.TrimSpace(row.GetCredential("model_mapping"))
	responsesIdentityMode := NormalizeResponsesIdentityMode(row.GetCredential(ResponsesIdentityModeCredentialKey))
	codexClientMetadataMode := NormalizeCodexClientMetadataMode(row.GetCredential("codex_client_metadata_mode"))
	codexPassthroughMode := NormalizeCodexPassthroughMode(row.GetCredential("codex_passthrough_mode"))
	codexFingerprintMode := NormalizeCodexFingerprintMode(row.GetCredential(CodexFingerprintModeCredentialKey))
	claudeFingerprintMode := NormalizeClaudeFingerprintMode(row.GetCredential(ClaudeFingerprintModeCredentialKey))
	accountTimezone := NormalizeAccountTimezone(row.GetCredential(AccountTimezoneCredentialKey))
	var claudeClientPlatformOverride, claudeVersionPolicyOverride, claudeClientVersionOverride, claudeAuthKind string
	if strings.EqualFold(strings.TrimSpace(upstreamType), UpstreamClaude) {
		claudeClientPlatformOverride = strings.ToLower(strings.TrimSpace(row.GetCredential(ClaudeClientPlatformCredentialKey)))
		claudeVersionPolicyOverride = strings.ToLower(strings.TrimSpace(row.GetCredential(ClaudeVersionPolicyCredentialKey)))
		claudeClientVersionOverride = strings.TrimSpace(row.GetCredential(ClaudeClientVersionCredentialKey))
		claudeAuthKind = InferClaudeAuthKind(row.GetCredential(ClaudeAuthKindCredentialKey), at, rt)
	}
	isOpenAIResponsesAccount := strings.EqualFold(strings.TrimSpace(upstreamType), UpstreamOpenAIResponses) && strings.TrimSpace(baseURL) != "" && strings.TrimSpace(apiKey) != ""
	responsesUpstreamTransport := ""
	if isOpenAIResponsesAccount {
		responsesUpstreamTransport = NormalizeOpenAIResponsesUpstreamTransport(row.GetCredential(OpenAIResponsesUpstreamTransportCredentialKey))
	}
	isGrokAccount := strings.EqualFold(strings.TrimSpace(upstreamType), UpstreamGrok) && (strings.TrimSpace(apiKey) != "" || rt != "" || at != "")
	isAntigravityAccount := strings.EqualFold(strings.TrimSpace(upstreamType), UpstreamAntigravity) && (strings.TrimSpace(apiKey) != "" || rt != "" || at != "")
	isKiroAccount := strings.EqualFold(strings.TrimSpace(upstreamType), UpstreamKiro) && (strings.TrimSpace(apiKey) != "" || rt != "" || at != "")
	isOpenCodeAccount := strings.EqualFold(strings.TrimSpace(upstreamType), UpstreamOpenCode) && strings.TrimSpace(apiKey) != ""
	// Agent Identity：无 AT/RT，凭 agent_private_key 动态签名，不能被下面的空凭据 guard 拒绝。
	isAgentIdentityAccount := strings.EqualFold(strings.TrimSpace(row.GetCredential("auth_mode")), CodexAuthModeAgentIdentity) &&
		strings.TrimSpace(row.GetCredential("agent_runtime_id")) != "" &&
		strings.TrimSpace(row.GetCredential("agent_private_key")) != ""
	if rt == "" && st == "" && at == "" && !isOpenAIResponsesAccount && !isGrokAccount && !isAntigravityAccount && !isKiroAccount && !isOpenCodeAccount && !isAgentIdentityAccount {
		log.Printf("[账号 %d] 缺少 refresh_token、session_token 和 access_token，跳过", row.ID)
		return nil
	}

	account := &Account{
		DBID:                         row.ID,
		codexPlanModels:              &s.codexPlanModels,
		CredentialGeneration:         row.CredentialGeneration,
		CredentialFamilyID:           row.CredentialFamilyID,
		RefreshToken:                 rt,
		SessionToken:                 st,
		ProxyURL:                     strings.TrimSpace(row.ProxyURL),
		CustomHeaders:                row.GetCredentialStringMap("custom_headers"),
		UpstreamRequestIDHeader:      row.GetCredential(UpstreamRequestIDHeaderCredentialKey),
		HealthTier:                   HealthTierWarm,
		UpstreamType:                 upstreamType,
		AntigravityProjectID:         strings.TrimSpace(row.GetCredential("project_id")),
		BaseURL:                      strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		APIKey:                       strings.TrimSpace(apiKey),
		Models:                       models,
		codexModelsSource:            modelState.Source,
		codexModelsRevision:          modelState.Revision,
		ModelMapping:                 modelMapping,
		ResponsesIdentityMode:        responsesIdentityMode,
		IgnoreDefaultTier:            row.GetCredentialBool(IgnoreDefaultTierKey),
		CodexClientMetadataMode:      codexClientMetadataMode,
		CodexPassthroughMode:         codexPassthroughMode,
		ResponsesUpstreamTransport:   responsesUpstreamTransport,
		CodexFingerprintMode:         codexFingerprintMode,
		Timezone:                     accountTimezone,
		ClaudeFingerprintMode:        claudeFingerprintMode,
		ClaudeAuthKind:               claudeAuthKind,
		ClaudeBaseURL:                row.GetCredential(ClaudeBaseURLCredentialKey),
		ClaudeClientPlatformOverride: claudeClientPlatformOverride,
		ClaudeVersionPolicyOverride:  claudeVersionPolicyOverride,
		ClaudeClientVersionOverride:  claudeClientVersionOverride,
		claudeSessionWindow:          claudeSessionWindowForRow(upstreamType, s.ClaudeSessionWindowLimit()),
	}
	account.AddedAt.Store(row.CreatedAt.UnixNano())
	if strings.EqualFold(strings.TrimSpace(upstreamType), UpstreamClaude) {
		if observedRaw := strings.TrimSpace(row.GetCredential(ClaudeUsageProbeAtCredentialKey)); observedRaw != "" {
			if observedAt, parseErr := time.Parse(time.RFC3339, observedRaw); parseErr == nil {
				// This is only a freshness hint; quota validity remains false until
				// an actual Anthropic response supplies a window header.
				account.MarkClaudeUsageObservation(observedAt)
			} else {
				log.Printf("[账号 %d] 解析 claude_usage_probe_at 失败: %v", row.ID, parseErr)
			}
		}
		if nextRetryRaw := strings.TrimSpace(row.GetCredential(ClaudeRefreshNextRetryAtCredentialKey)); nextRetryRaw != "" {
			if nextRetryAt := parseOAuthCredentialExpiry(nextRetryRaw); !nextRetryAt.IsZero() {
				account.claudeRefreshNextRetryAt = nextRetryAt
			}
		}
	}
	if account.CredentialGeneration <= 0 {
		account.CredentialGeneration = 1
	}
	if isOpenAIResponsesAccount {
		account.HealthTier = HealthTierHealthy
		if account.PlanType == "" {
			account.PlanType = "api"
		}
	}
	if isAntigravityAccount {
		account.AccountID = row.GetCredential("account_id")
		account.Email = row.GetCredential("email")
		account.PlanType = row.GetCredential("plan_type")
		account.AntigravityPlanKey = antigravityPlanKeyFromRow(row)
		if strings.TrimSpace(apiKey) != "" {
			account.HealthTier = HealthTierHealthy
			account.PlanType = "api"
		}
	}
	if isGrokAccount {
		account.GrokClientID = row.GetCredential("grok_client_id")
		account.GrokTokenEndpoint = row.GetCredential("grok_token_endpoint")
		account.GrokOIDCIssuer = row.GetCredential("grok_oidc_issuer")
		account.GrokPrincipalType = row.GetCredential("grok_principal_type")
		account.GrokPrincipalID = row.GetCredential("grok_principal_id")
		// API Key 凭据没有 AT，下方 at!="" 的恢复分支不会执行，这里补齐身份信息
		account.AccountID = row.GetCredential("account_id")
		account.Email = row.GetCredential("email")
		if strings.TrimSpace(apiKey) != "" {
			account.PlanType = "api"
		} else {
			account.PlanType = GrokPlanTypeFromAccessToken(at)
			if account.PlanType == "" {
				if storedPlan, ok := ResolveGrokPlan(row.GetCredential("plan_type")); ok {
					account.PlanType = storedPlan.Key
				}
			}
		}
		if strings.TrimSpace(apiKey) != "" || at != "" {
			account.HealthTier = HealthTierHealthy
		}
		// Control-plane facts and catalog entries are generation-fenced. Loading
		// stale rows into memory would otherwise revive an old credential's plan,
		// access gate, or protocol capability after rotation.
		if state, stateErr := s.db.GetGrokAccountState(ctx, row.ID); stateErr == nil &&
			state.CredentialGeneration == account.CredentialGeneration {
			applyGrokPersistentState(account, state)
		} else if stateErr != nil && !errors.Is(stateErr, sql.ErrNoRows) {
			log.Printf("[账号 %d] 加载 Grok 富状态失败: %v", row.ID, stateErr)
		}
		// Legacy grok_weekly/monthly credentials remain readable by old versions,
		// but are not projected into Codex-style 5h/7d scheduler windows. Grok
		// billing describes its real current period; rolling 7d/30d statistics
		// come from terminal gateway usage events.
		// 免费额度耗尽快照（429 错误体解析的权威用量）重启后恢复
		if raw := strings.TrimSpace(row.GetCredential("grok_free_quota")); raw != "" {
			var snap GrokFreeQuotaSnapshot
			if err := json.Unmarshal([]byte(raw), &snap); err == nil && snap.LimitTokens > 0 {
				account.SetGrokFreeQuotaSnapshot(snap)
			}
		}
		// 配额余量快照（x-ratelimit-* 头）重启后恢复,用量进度条不清零。
		// markDirty=false:恢复值本来自库里,不需要再触发落库。
		if raw := strings.TrimSpace(row.GetCredential("grok_rate_limit")); raw != "" {
			var snap GrokRateLimitSnapshot
			if err := json.Unmarshal([]byte(raw), &snap); err == nil && !snap.UpdatedAt.IsZero() {
				account.setGrokRateLimitSnapshot(snap, false)
			}
		}
	}
	account.ScoreBiasOverride = reflectOptionalInt64Field(row, "ScoreBiasOverride")
	account.BaseConcurrencyOverride = reflectOptionalInt64Field(row, "BaseConcurrencyOverride")
	account.setAllowedAPIKeyIDsLocked(row.GetCredentialInt64Slice("allowed_api_key_ids"))
	account.Tags = cloneStringSlice(row.Tags)
	if row.Locked {
		atomic.StoreInt32(&account.Locked, 1)
	}
	if !row.Enabled {
		atomic.StoreInt32(&account.DispatchPaused, 1)
	}
	if s.intelligencePaused(ctx, row.ID) {
		atomic.StoreInt32(&account.IntelligencePaused, 1)
	}
	account.CreditEnabled = row.CreditEnabled
	account.CreditSkipUsageWindow = row.CreditSkipUsageWindow
	account.IgnoreUsageLimitStatusOverride = row.GetCredentialOptionalBool("ignore_usage_limit_status_override")
	if rawMode := strings.TrimSpace(row.GetCredential("model_cooldown_mode_override")); rawMode != "" {
		if database.IsValidModelCooldownMode(rawMode) {
			mode := database.NormalizeModelCooldownMode(rawMode, database.ModelCooldownModeAdaptive)
			account.ModelCooldownModeOverride = &mode
		}
	}
	if seconds, ok := row.GetCredentialInt64("model_cooldown_seconds_override"); ok {
		if seconds >= 1 && seconds <= database.MaxModelCooldownSeconds {
			value := int(seconds)
			account.ModelCooldownSecondsOverride = &value
		}
	}
	account.ModelCooldownBackoffOverride = row.GetCredentialOptionalBool("model_cooldown_backoff_override")
	account.recomputeEffectiveIgnoreUsageLimitStatus(s.IgnoreUsageLimitStatus())
	account.SkipWarmTier = row.SkipWarmTier
	if row.Status == "error" {
		account.Status = StatusError
		account.ErrorMsg = row.ErrorMessage
		account.HealthTier = HealthTierRisky
	}
	if isAntigravityAccount {
		account.applyAntigravityQuotaSchedulingLocked(row.GetCredential("antigravity_quota"))
		account.antigravityQuotaEpoch = antigravityQuotaEpochFromRow(row)
		if reason, permanentRefresh := antigravityPersistedHardFence(row); reason != "" {
			account.AntigravityHardBlocked = true
			account.AntigravityHardBlockReason = reason
			account.Status = StatusError
			account.ErrorMsg = reason
			account.HealthTier = HealthTierRisky
			if permanentRefresh {
				account.PermanentRefreshFailures = permanentRefreshFailureTerminalLimit
			}
		}
	}

	// A native Codex account may already have a known plan while waiting for its first access token.
	if !isGrokAccount && (at != "" || row.IsNativeCodexModelRow()) {
		account.PlanType = row.GetCredential("plan_type")
	}

	// Agent Identity：填充签名凭据与身份信息（无 AT/RT，健康档直接置为 healthy）
	if isAgentIdentityAccount {
		account.CodexAuthMode = CodexAuthModeAgentIdentity
		account.AgentRuntimeID = strings.TrimSpace(row.GetCredential("agent_runtime_id"))
		account.AgentPrivateKey = strings.TrimSpace(row.GetCredential("agent_private_key"))
		account.AgentTaskID = strings.TrimSpace(row.GetCredential("task_id"))
		account.AccountID = row.GetCredential("account_id")
		account.Email = row.GetCredential("email")
		if account.PlanType == "" {
			account.PlanType = "free"
		}
		if account.Status != StatusError {
			account.HealthTier = HealthTierHealthy
		}
	}

	// 尝试从 credentials 恢复已有的 AT
	if at != "" {
		account.AccessToken = at
		account.AccountID = row.GetCredential("account_id")
		account.Email = row.GetCredential("email")
		if account.Status != StatusError {
			account.HealthTier = HealthTierHealthy
		}
		if expiresAt := row.GetCredential("expires_at"); expiresAt != "" {
			if parsed, err := time.Parse(time.RFC3339, expiresAt); err == nil {
				account.ExpiresAt = parsed
			} else {
				log.Printf("[账号 %d] 解析 expires_at 失败: %v", row.ID, err)
			}
		}
	}
	if account.isClaudeAPIKeyLocked() {
		account.RefreshToken = ""
		account.SessionToken = ""
		account.ExpiresAt = time.Time{}
	}
	if isKiroAccount {
		account.applyKiroRowLocked(row)
	}
	if isOpenCodeAccount {
		account.applyOpenCodeRowLocked(row)
	}
	if subExp := row.GetCredential("subscription_expires_at"); subExp != "" {
		if parsed, err := time.Parse(time.RFC3339, subExp); err == nil {
			account.SubscriptionExpiresAt = parsed
		}
	}
	account.subscriptionMeta = SubscriptionMetaFromCredentials(row.GetCredential)
	nativeCodex := account.isNativeCodexBearerLocked()
	if row.CooldownUntil.Valid && (!nativeCodex || account.Status != StatusError) {
		// An expired native Codex 401 permits verification, not dispatch.
		keepUnauthorized := nativeCodex && row.CooldownReason == "unauthorized"
		if keepUnauthorized || time.Now().Before(row.CooldownUntil.Time) {
			account.SetCooldownUntil(row.CooldownUntil.Time, row.CooldownReason)
			if keepUnauthorized {
				account.ErrorMsg = row.ErrorMessage
			}
		} else if row.CooldownReason != "" {
			if _, err := s.db.ClearCooldownIfReasonAndUntil(ctx, row.ID, row.CooldownReason, row.CooldownUntil.Time); err != nil {
				log.Printf("[账号 %d] 清理过期冷却状态失败: %v", row.ID, err)
			}
		}
	}
	if usagePct := row.GetCredential("codex_7d_used_percent"); usagePct != "" {
		if parsed, err := strconv.ParseFloat(usagePct, 64); err == nil {
			updatedAt := time.Time{}
			if usageUpdatedAt := row.GetCredential("codex_usage_updated_at"); usageUpdatedAt != "" {
				if parsedTime, err := time.Parse(time.RFC3339, usageUpdatedAt); err == nil {
					updatedAt = parsedTime
				} else {
					log.Printf("[账号 %d] 解析 codex_usage_updated_at 失败: %v", row.ID, err)
				}
			}
			account.SetUsageSnapshot(parsed, updatedAt)
			// 恢复 7d 重置时间
			if resetAt := row.GetCredential("codex_7d_reset_at"); resetAt != "" {
				if t, err := time.Parse(time.RFC3339, resetAt); err == nil {
					account.SetReset7dAt(t)
				}
			}
		} else {
			log.Printf("[账号 %d] 解析 codex_7d_used_percent 失败: %v", row.ID, err)
		}
	}
	// 恢复 5h 用量快照
	if usagePct5h := row.GetCredential("codex_5h_used_percent"); usagePct5h != "" {
		if parsed, err := strconv.ParseFloat(usagePct5h, 64); err == nil {
			resetAt := time.Time{}
			if r := row.GetCredential("codex_5h_reset_at"); r != "" {
				if t, err := time.Parse(time.RFC3339, r); err == nil {
					resetAt = t
				}
			}
			updatedAt := time.Time{}
			if usageUpdatedAt5h := row.GetCredential("codex_5h_usage_updated_at"); usageUpdatedAt5h != "" {
				if parsedTime, err := time.Parse(time.RFC3339, usageUpdatedAt5h); err == nil {
					updatedAt = parsedTime
				} else {
					log.Printf("[账号 %d] 解析 codex_5h_usage_updated_at 失败: %v", row.ID, err)
				}
			}
			account.SetUsageSnapshot5hAt(parsed, resetAt, updatedAt)
		}
	}
	if activatedResetAt := row.GetCredential("codex_5h_window_activated_reset_at"); activatedResetAt != "" {
		if t, err := time.Parse(time.RFC3339, activatedResetAt); err == nil {
			account.Mark5hWindowActivated(t)
		} else {
			log.Printf("[账号 %d] 解析 codex_5h_window_activated_reset_at 失败: %v", row.ID, err)
		}
	}
	if usagePctSpark := row.GetCredential("codex_spark_used_percent"); usagePctSpark != "" {
		if parsed, err := strconv.ParseFloat(usagePctSpark, 64); err == nil {
			resetAt := time.Time{}
			if r := row.GetCredential("codex_spark_reset_at"); r != "" {
				if t, err := time.Parse(time.RFC3339, r); err == nil {
					resetAt = t
				}
			}
			updatedAt := time.Time{}
			if usageUpdatedAtSpark := row.GetCredential("codex_spark_usage_updated_at"); usageUpdatedAtSpark != "" {
				if parsedTime, err := time.Parse(time.RFC3339, usageUpdatedAtSpark); err == nil {
					updatedAt = parsedTime
				} else {
					log.Printf("[账号 %d] 解析 codex_spark_usage_updated_at 失败: %v", row.ID, err)
				}
			}
			account.SetUsageSnapshotSparkAt(parsed, resetAt, updatedAt)
		}
	}
	// 恢复积分余额快照：积分只有 wham 探针能刷，不恢复的话重启后账号会被判成
	// 「没积分」——积分顶替限流失效，还会被「清理限流账号」当成真限流删掉。
	account.RestoreCreditBalanceFromJSON(row.GetCredential("codex_credits"))
	if threshold, ok := row.GetCredentialFloat64("auto_pause_5h_threshold"); ok {
		account.AutoPause5hThreshold = normalizeQuotaAutoPauseThreshold(threshold)
	}
	if threshold, ok := row.GetCredentialFloat64("auto_pause_7d_threshold"); ok {
		account.AutoPause7dThreshold = normalizeQuotaAutoPauseThreshold(threshold)
	}
	account.AutoPause5hDisabled = row.GetCredentialBool("auto_pause_5h_disabled")
	account.AutoPause7dDisabled = row.GetCredentialBool("auto_pause_7d_disabled")
	account.KeepConcurrencyOnDegrade = row.GetCredentialBool(KeepConcurrencyOnDegradeCredentialKey)
	if limit, ok := row.GetCredentialInt64("dispatch_count_limit"); ok {
		account.SetDispatchCountLimit(limit)
	}
	if priority, ok := row.GetCredentialInt64("scheduler_priority"); ok {
		account.SetSchedulerPriority(priority)
	}
	account.recomputeEffectiveAutoPause(s)
	for _, cooldown := range modelCooldowns[row.ID] {
		account.RestoreModelCooldown(cooldown.Model, cooldown.Reason, cooldown.ResetAt, cooldown.UpdatedAt)
	}
	account.mu.Lock()
	account.recomputeSchedulerLocked(s.maxConcurrency.Load())
	account.mu.Unlock()
	if s.db != nil {
		if snapshot, err := s.db.LoadDaybreakSnapshot(ctx, row.ID); err == nil {
			account.ApplyDaybreakSnapshot(snapshot)
		}
	}
	return account
}

// BuildTransientAccountByID 从数据库构建一个临时账号（包含回收站中的已删除账号），
// 不加入运行时池、不参与调度，用于回收站的连通性测试。
func (s *Store) BuildTransientAccountByID(ctx context.Context, dbID int64) (*Account, error) {
	row, err := s.db.GetAccountByIDIncludingDeleted(ctx, dbID)
	if err != nil {
		return nil, err
	}
	account := s.buildAccountFromRow(ctx, row, nil)
	if account == nil {
		return nil, fmt.Errorf("账号 %d 缺少可用凭据", dbID)
	}
	return account, nil
}

// LoadAccountByID 从数据库加载单个账号并加入运行时池（用于回收站恢复等场景）。
func (s *Store) LoadAccountByID(ctx context.Context, dbID int64) error {
	if s.FindByID(dbID) != nil {
		return nil
	}
	row, err := s.db.GetAccountByID(ctx, dbID)
	if err != nil {
		return err
	}
	account := s.buildAccountFromRow(ctx, row, nil)
	if account == nil {
		return fmt.Errorf("账号 %d 缺少可用凭据", dbID)
	}
	// Full startup applies group memberships after loading all accounts.
	// Single-account reloads need the same state before entering the runtime pool.
	groupIDs, err := s.db.GetAccountGroupIDs(ctx, dbID)
	if err != nil {
		return fmt.Errorf("加载账号 %d 分组失败: %w", dbID, err)
	}
	account.mu.Lock()
	account.GroupIDs = cloneInt64Slice(groupIDs)
	account.recomputeEffectiveAutoPause(s)
	account.mu.Unlock()
	s.AddAccount(account)
	return nil
}

const (
	dispatchStateReconcileInterval = time.Second
	// dispatchStateReconcileTimeout bounds the detached background scan. This
	// is the only runtime path that reloads cross-process account changes, so
	// the bound must comfortably exceed a full-pool scan on a slow database —
	// a scan that always times out would starve cross-process pickup forever.
	dispatchStateReconcileTimeout = 30 * time.Second
)

func openAIResponsesRuntimeConfigDiffers(acc *Account, row *database.AccountRow) bool {
	if acc == nil || row == nil ||
		!strings.EqualFold(strings.TrimSpace(row.GetCredential("upstream_type")), UpstreamOpenAIResponses) {
		return false
	}
	acc.mu.RLock()
	defer acc.mu.RUnlock()
	return acc.CredentialGeneration != row.CredentialGeneration ||
		!strings.EqualFold(strings.TrimSpace(acc.UpstreamType), UpstreamOpenAIResponses) ||
		strings.TrimRight(strings.TrimSpace(acc.BaseURL), "/") != strings.TrimRight(strings.TrimSpace(row.GetCredential("base_url")), "/") ||
		strings.TrimSpace(acc.APIKey) != strings.TrimSpace(row.GetCredential("api_key")) ||
		!stringSliceEqual(acc.Models, normalizeModelList(row.GetCredentialStringSlice("models"))) ||
		strings.TrimSpace(acc.ModelMapping) != strings.TrimSpace(row.GetCredential("model_mapping")) ||
		acc.IgnoreDefaultTier != row.GetCredentialBool(IgnoreDefaultTierKey) ||
		NormalizeResponsesIdentityMode(acc.ResponsesIdentityMode) != NormalizeResponsesIdentityMode(row.GetCredential(ResponsesIdentityModeCredentialKey)) ||
		NormalizeCodexClientMetadataMode(acc.CodexClientMetadataMode) != NormalizeCodexClientMetadataMode(row.GetCredential("codex_client_metadata_mode")) ||
		NormalizeOpenAIResponsesUpstreamTransport(acc.ResponsesUpstreamTransport) != NormalizeOpenAIResponsesUpstreamTransport(row.GetCredential(OpenAIResponsesUpstreamTransportCredentialKey)) ||
		strings.TrimSpace(acc.ProxyURL) != strings.TrimSpace(row.ProxyURL) ||
		!stringMapEqual(acc.CustomHeaders, row.GetCredentialStringMap("custom_headers"))
}

// ReconcileDispatchState repairs the small runtime projection that can become
// stale when another process updates the shared database. It is intentionally
// called only after account selection misses and is throttled to keep normal
// request traffic database-free.
func (s *Store) ReconcileDispatchState(ctx context.Context) (bool, error) {
	if s == nil || s.db == nil {
		return false, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	done, owner := s.beginDispatchStateReconcile()
	if !owner {
		return false, nil
	}
	defer s.finishDispatchStateReconcile(done)
	return s.reconcileDispatchState(ctx)
}

func (s *Store) reconcileDispatchState(ctx context.Context) (bool, error) {
	now := time.Now()
	if last := s.dispatchReconciledAt.Load(); last > 0 && now.Sub(time.Unix(0, last)) < dispatchStateReconcileInterval {
		return false, nil
	}
	s.dispatchReconciledAt.Store(now.UnixNano())

	var pauseErr error
	ctx, pauseErr = s.withIntelligencePauses(ctx)
	if pauseErr != nil {
		return false, pauseErr
	}
	rows, err := s.db.ListActive(ctx)
	if err != nil {
		return false, fmt.Errorf("reconcile dispatch accounts: %w", err)
	}
	memberships, err := s.db.ListAccountGroupMemberships(ctx)
	if err != nil {
		return false, fmt.Errorf("reconcile account groups: %w", err)
	}
	cooldownRows, cooldownErr := s.db.ListActiveModelCooldowns(ctx)
	if cooldownErr != nil {
		// Proceeding with an empty map would let newly discovered accounts
		// enter dispatch without their persisted model cooldowns.
		return false, fmt.Errorf("reconcile model cooldowns: %w", cooldownErr)
	}
	modelCooldowns := make(map[int64][]*database.AccountModelCooldownRow, len(cooldownRows))
	for _, cooldown := range cooldownRows {
		modelCooldowns[cooldown.AccountID] = append(modelCooldowns[cooldown.AccountID], cooldown)
	}

	changed := false
	activeIDs := make(map[int64]struct{}, len(rows))
	for _, row := range rows {
		if row == nil || row.ID == 0 {
			continue
		}
		activeIDs[row.ID] = struct{}{}
		if acc := s.FindByID(row.ID); acc != nil {
			if openAIResponsesRuntimeConfigDiffers(acc, row) {
				s.applyOpenAIResponsesConfig(
					ctx,
					row,
					row.ID,
					row.GetCredential("base_url"),
					row.GetCredential("api_key"),
					row.GetCredentialStringSlice("models"),
					row.GetCredential("model_mapping"),
					row.GetCredential("codex_client_metadata_mode"),
					row.GetCredential("codex_passthrough_mode"),
					row.ProxyURL,
				)
				s.ApplyAccountCustomHeaders(row.ID, row.GetCredentialStringMap("custom_headers"))
				changed = true
			}

			groupIDs := normalizeAllowedGroupIDs(memberships[row.ID])
			allowedAPIKeyIDs := normalizeAllowedAPIKeyIDs(row.GetCredentialInt64Slice("allowed_api_key_ids"))
			acc.mu.Lock()
			acc.UpstreamRequestIDHeader = row.GetCredential(UpstreamRequestIDHeaderCredentialKey)
			accountMetadataChanged := !int64SliceEqual(normalizeAllowedGroupIDs(acc.GroupIDs), groupIDs) ||
				!int64SliceEqual(normalizeAllowedAPIKeyIDs(acc.AllowedAPIKeyIDs), allowedAPIKeyIDs)
			if accountMetadataChanged {
				acc.GroupIDs = cloneInt64Slice(groupIDs)
				acc.setAllowedAPIKeyIDsLocked(allowedAPIKeyIDs)
				acc.recomputeEffectiveAutoPause(s)
				acc.recomputeEffectiveGroupBaseConcurrency(s)
				acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
			}
			acc.mu.Unlock()
			if accountMetadataChanged {
				changed = true
				s.fastSchedulerUpdate(acc)
			}

			paused := int32(0)
			if !row.Enabled {
				paused = 1
			}
			qualityPaused := int32(0)
			if s.intelligencePaused(ctx, row.ID) {
				qualityPaused = 1
			}
			if atomic.SwapInt32(&acc.IntelligencePaused, qualityPaused) != qualityPaused {
				s.fastSchedulerUpdate(acc)
				changed = true
			}
			if atomic.SwapInt32(&acc.DispatchPaused, paused) != paused {
				changed = true
				s.fastSchedulerUpdate(acc)
			}
			continue
		}

		account := s.buildAccountFromRow(ctx, row, modelCooldowns)
		if account == nil {
			continue
		}
		account.mu.Lock()
		account.GroupIDs = cloneInt64Slice(memberships[row.ID])
		account.recomputeEffectiveAutoPause(s)
		account.mu.Unlock()
		s.AddAccount(account)
		changed = true
	}

	for _, acc := range s.accountSnapshotAccounts() {
		if acc == nil {
			continue
		}
		if _, ok := activeIDs[acc.DBID]; ok {
			continue
		}
		if atomic.SwapInt32(&acc.DispatchPaused, 1) == 0 {
			changed = true
			s.fastSchedulerUpdate(acc)
		}
	}
	return changed, nil
}

func (s *Store) beginDispatchStateReconcile() (chan struct{}, bool) {
	s.dispatchReconcileStateMu.Lock()
	defer s.dispatchReconcileStateMu.Unlock()
	if s.dispatchReconcileDone != nil {
		return s.dispatchReconcileDone, false
	}
	done := make(chan struct{})
	s.dispatchReconcileDone = done
	return done, true
}

func (s *Store) finishDispatchStateReconcile(done chan struct{}) {
	s.dispatchReconcileStateMu.Lock()
	defer s.dispatchReconcileStateMu.Unlock()
	if s.dispatchReconcileDone != done {
		return
	}
	s.dispatchReconcileDone = nil
	close(done)
}

// TriggerDispatchStateReconcileAsync refreshes the in-memory dispatch
// projection without putting the request path on the database scan. A miss
// can fan out across many requests during an upstream outage, so this is
// deliberately single-flight and bounded by a short timeout.
func (s *Store) TriggerDispatchStateReconcileAsync() <-chan struct{} {
	if s == nil || s.db == nil {
		return nil
	}

	done, owner := s.beginDispatchStateReconcile()
	if !owner {
		return done
	}
	// Inside the throttle window a fresh run would be a guaranteed no-op:
	// return nil so callers skip their grace wait instead of receiving an
	// instantly-closed channel, and no throwaway goroutine is spawned. The
	// check sits after ownership acquisition so callers racing an in-flight
	// run still coalesce onto its completion channel above.
	if last := s.dispatchReconciledAt.Load(); last > 0 && time.Since(time.Unix(0, last)) < dispatchStateReconcileInterval {
		s.finishDispatchStateReconcile(done)
		return nil
	}
	if !s.startDBBackgroundTask(func(parent context.Context) {
		defer s.finishDispatchStateReconcile(done)
		ctx, cancel := context.WithTimeout(parent, dispatchStateReconcileTimeout)
		defer cancel()
		if changed, err := s.reconcileDispatchState(ctx); err != nil {
			if !errors.Is(err, context.Canceled) {
				log.Printf("异步调度状态重建失败: %v", err)
			}
		} else if changed {
			log.Printf("异步调度状态重建完成")
		}
	}) {
		s.finishDispatchStateReconcile(done)
	}
	return done
}

// StartBackgroundRefresh 启动后台定期刷新
func (s *Store) StartBackgroundRefresh() {
	backgroundCtx := s.backgroundCtx
	if backgroundCtx == nil {
		backgroundCtx = context.Background()
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		refreshTimer := time.NewTimer(s.backgroundRefreshDelay(time.Now()))
		catalogTimer := time.NewTimer(10 * time.Second)
		defer catalogTimer.Stop()
		autoCleanupTicker := time.NewTicker(30 * time.Second)
		fullUsageCleanupTicker := time.NewTicker(5 * time.Minute)
		expiredCleanupTicker := time.NewTicker(15 * time.Minute)
		// 添加定时重建 FastScheduler 以优化性能
		rebuildSchedulerTicker := time.NewTicker(10 * time.Minute)
		// Grok 配额余量快照按分钟批量落库(逐请求都在变,不逐请求写库)。
		grokRateLimitPersistTicker := time.NewTicker(time.Minute)
		// 到点即探定时器：始终武装到「最近的限流冷却/窗口重置边界」，倒计时归零即探针刷新。
		boundaryProbeTimer := time.NewTimer(time.Hour)
		if !boundaryProbeTimer.Stop() {
			<-boundaryProbeTimer.C
		}
		defer refreshTimer.Stop()
		defer autoCleanupTicker.Stop()
		defer fullUsageCleanupTicker.Stop()
		defer expiredCleanupTicker.Stop()
		defer rebuildSchedulerTicker.Stop()
		defer grokRateLimitPersistTicker.Stop()
		defer boundaryProbeTimer.Stop()

		resetRefreshTimer := func() {
			if !refreshTimer.Stop() {
				select {
				case <-refreshTimer.C:
				default:
				}
			}
			refreshTimer.Reset(s.backgroundRefreshDelay(time.Now()))
		}

		// 启动时先武装一次；此后每次巡检/唤醒/到点后都会重排，保证始终盯住最近边界。
		s.armNextBoundaryProbe(boundaryProbeTimer)

		for {
			select {
			case <-catalogTimer.C:
				s.triggerAntigravityCatalogRefresh()
				catalogTimer.Reset(antigravityCatalogRefreshInterval)
			case <-refreshTimer.C:
				if s.GetLazyMode() {
					if s.GetCodexOAuthKeepalive() || s.GetClaudeOAuthKeepalive() {
						s.parallelRefreshAll(backgroundCtx)
					}
					s.TriggerUsageProbeAsync()
				} else {
					s.parallelRefreshAll(backgroundCtx)
					s.TriggerUsageProbeAsync()
					s.TriggerRecoveryProbeAsync()
				}
				refreshTimer.Reset(s.backgroundRefreshDelay(time.Now()))
				// 巡检可能刷新了各账号的重置时间，顺带重排「到点即探」定时器，
				// 兜底那些两次唤醒之间未显式 WakeBoundaryProbe 的边界变化。
				s.armNextBoundaryProbe(boundaryProbeTimer)
			case <-boundaryProbeTimer.C:
				// 某账号的限流冷却/窗口重置刚归零：立即探针刷新真实用量，再武装下一个边界。
				s.TriggerUsageProbeAsync()
				s.armNextBoundaryProbe(boundaryProbeTimer)
			case <-s.boundaryProbeWakeCh:
				// 有更早的新边界出现（如刚吃到 429 冷却），重排到该时刻。
				s.armNextBoundaryProbe(boundaryProbeTimer)
			case <-s.backgroundRefreshWakeCh:
				resetRefreshTimer()
			case <-autoCleanupTicker.C:
				s.TriggerAutoCleanupAsync()
			case <-fullUsageCleanupTicker.C:
				if s.GetAutoCleanFullUsage() && !s.GetLazyMode() {
					s.startDBBackgroundTask(func(ctx context.Context) {
						s.CleanFullUsageAccounts(ctx)
					})
				}
			case <-expiredCleanupTicker.C:
				// 每 15 分钟清理加入超过 30 分钟的账号（需开启开关）
				if s.GetAutoCleanExpired() {
					s.startDBBackgroundTask(func(ctx context.Context) {
						s.CleanExpiredAccounts(ctx, 30*time.Minute)
					})
				}
			case <-rebuildSchedulerTicker.C:
				// 定期重建调度器以优化内存和性能
				if s.FastSchedulerEnabled() {
					s.rebuildFastScheduler()
				}
			case <-grokRateLimitPersistTicker.C:
				s.flushGrokRateLimitSnapshots()
			case <-s.stopCh:
				// 退出前把未落库的余量快照写掉,容器重启后进度条不清零。
				s.flushGrokRateLimitSnapshots()
				return
			case <-backgroundCtx.Done():
				s.flushGrokRateLimitSnapshots()
				return
			}
		}
	}()
}

// flushGrokRateLimitSnapshots 把自上次落库后有更新的 Grok 配额余量快照批量写进
// credentials(grok_rate_limit)。逐请求的 x-ratelimit 观测只更新内存并置脏位,
// 由该函数按分钟节流落库;重启时在账号加载处恢复。
func (s *Store) flushGrokRateLimitSnapshots() {
	if s == nil || s.db == nil {
		return
	}
	accounts := s.accountSnapshotAccounts()

	for _, acc := range accounts {
		if !acc.IsGrokAPI() {
			continue
		}
		snap, version, dirty := acc.PeekGrokRateLimitSnapshotIfDirty()
		if !dirty {
			continue
		}
		raw, err := json.Marshal(snap)
		if err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		if err := s.db.UpdateCredentials(ctx, acc.DBID, map[string]interface{}{"grok_rate_limit": string(raw)}); err != nil {
			log.Printf("[账号 %d] 持久化 grok_rate_limit 失败: %v", acc.DBID, err)
		} else {
			acc.ConfirmGrokRateLimitSnapshotPersisted(version)
		}
		cancel()
	}
}

// Stop 停止后台刷新
func (s *Store) Stop() {
	s.stopOnce.Do(func() {
		if hub := s.availability.Load(); hub != nil {
			hub.stop()
		}
		if s.backgroundCancel != nil {
			s.backgroundCancel()
		}
		for _, acc := range s.accountSnapshotAccounts() {
			if acc == nil {
				continue
			}
			acc.mu.Lock()
			if acc.transientRateLimitTimer != nil {
				acc.transientRateLimitTimer.Stop()
				acc.transientRateLimitTimer = nil
			}
			acc.mu.Unlock()
		}
		// 先停 Antigravity 配额调度器：字段未装配（未启动）时安全跳过。
		if scheduler := s.antigravityQuotaSchedulerRef(); scheduler != nil {
			scheduler.Stop()
		}
		if s.stopCh != nil {
			close(s.stopCh)
		}
		s.DisableRefreshScheduler()
	})
	s.wg.Wait()
}

func (s *Store) startDBBackgroundTask(task func(context.Context)) bool {
	if s == nil || task == nil {
		return false
	}
	if s.db != nil {
		return s.db.RunBackgroundTask(task)
	}
	go task(context.Background())
	return true
}

// CleanByRuntimeStatus 按运行时状态清理账号（用于自动清理流程）
// premium 5h 限流账号会被跳过，因为它们会在 5h 内自然恢复，无需删除。
// 手动一键清理请改用 CleanRateLimitedManual——它会清掉所有限流账号。
func (s *Store) CleanByRuntimeStatus(ctx context.Context, targetStatus string) int {
	return s.cleanByRuntimeStatusMatch(ctx, targetStatus, nil)
}

// CleanGrokByRuntimeStatus 按运行时状态清理 Grok 上游账号（Grok 账号页专用，不触碰其它平台账号）。
func (s *Store) CleanGrokByRuntimeStatus(ctx context.Context, targetStatus string) int {
	return s.cleanByRuntimeStatusMatch(ctx, targetStatus, (*Account).IsGrokAPI)
}

// CollectCleanTargets 收集按运行时状态可清理的账号，不执行删除。
// 管理端流式清理先拿这份名单再逐个 SoftDeleteForClean，才能推进度。
func (s *Store) CollectCleanTargets(targetStatus string, match func(*Account) bool) []*Account {
	accounts := s.accountSnapshotAccounts()
	targets := make([]*Account, 0)
	for _, acc := range accounts {
		if acc == nil {
			continue
		}
		status := acc.RuntimeStatus()
		if status != targetStatus && !(targetStatus == "rate_limited" && status == ResponsesRateLimitedCooldownReason) {
			continue
		}
		// 正在用积分顶替限流的账号显示为限流，但实际仍在正常调度——清理会误删好账号。
		if acc.UsingCredits() {
			continue
		}
		if match != nil && !match(acc) {
			continue
		}
		if targetStatus == "rate_limited" && acc.IsPremium5hRateLimited() {
			continue
		}
		if atomic.LoadInt32(&acc.Locked) == 1 {
			continue
		}
		targets = append(targets, acc)
	}
	return targets
}

// CollectRateLimitedManualTargets 收集手动一键清理限流时要删的账号。
func (s *Store) CollectRateLimitedManualTargets() []*Account {
	accounts := s.accountSnapshotAccounts()
	targets := make([]*Account, 0)
	for _, acc := range accounts {
		if acc == nil {
			continue
		}
		status := acc.RuntimeStatus()
		if status != "rate_limited" && status != ResponsesRateLimitedCooldownReason && status != "rate_limited_5h" && status != "rate_limited_7d" && status != "usage_exhausted" {
			continue
		}
		if acc.UsingCredits() {
			continue
		}
		if atomic.LoadInt32(&acc.Locked) == 1 {
			continue
		}
		targets = append(targets, acc)
	}
	return targets
}

// SoftDeleteForClean 把单个账号移出号池并记清理事件。db 为空时只更新内存。
func (s *Store) SoftDeleteForClean(ctx context.Context, acc *Account, eventReason string) error {
	if acc == nil {
		return nil
	}
	if s.db != nil {
		if err := s.db.SoftDeleteAccount(ctx, acc.DBID); err != nil {
			return err
		}
	}
	s.RemoveAccount(acc.DBID)
	if s.db != nil {
		if err := s.db.InsertAccountEvent(ctx, acc.DBID, "deleted", eventReason); err != nil {
			log.Printf("[账号 %d] 记录清理事件失败: %v", acc.DBID, err)
		}
	}
	return nil
}

// cleanByRuntimeStatusMatch 按运行时状态清理账号，match 非 nil 时仅清理命中的账号。
func (s *Store) cleanByRuntimeStatusMatch(ctx context.Context, targetStatus string, match func(*Account) bool) int {
	cleaned := 0
	for _, acc := range s.CollectCleanTargets(targetStatus, match) {
		if err := s.SoftDeleteForClean(ctx, acc, "auto_clean"); err != nil {
			log.Printf("[账号 %d] 清理 %s 状态失败: %v", acc.DBID, targetStatus, err)
			continue
		}
		cleaned++
	}
	return cleaned
}

// CleanRateLimitedManual 清理所有"限流"含义下的账号（用于手动一键清理）。
// 与 CleanByRuntimeStatus("rate_limited") 的区别：
//   - 涵盖 RuntimeStatus 的全部限流相关值，包括 Responses 权威 429
//   - 不跳过 premium 5h 限流：手动触发即代表用户明确意图删除
//   - 锁定账号依然跳过（与所有清理流程一致）
func (s *Store) CleanRateLimitedManual(ctx context.Context) int {
	cleaned := 0
	for _, acc := range s.CollectRateLimitedManualTargets() {
		if err := s.SoftDeleteForClean(ctx, acc, "manual_clean"); err != nil {
			log.Printf("[账号 %d] 手动清理限流账号失败: %v", acc.DBID, err)
			continue
		}
		cleaned++
	}
	return cleaned
}

// ==================== 最少连接调度 ====================

// Next 获取下一个可用账号（健康优先 + 低负载择优 + warm 公平调度）
func (s *Store) Next() *Account {
	return s.NextExcluding(0, nil)
}

// NextExcluding 获取下一个可用账号，排除指定的账号 ID 集合
// 用于重试时避免再次选到已失败（如 401）的账号
func (s *Store) NextExcluding(apiKeyID int64, exclude map[int64]bool) *Account {
	return s.NextExcludingWithFilter(apiKeyID, exclude, nil)
}

type accountAcquireFailure uint8

const (
	accountAcquireFailureNone accountAcquireFailure = iota
	accountAcquireFailureCapacity
	accountAcquireFailureDispatchLimit
	accountAcquireFailureUnavailable
)

func (s *Store) tryAcquireAccountWithFailure(acc *Account, limit int64, updateSchedulerOnLimit bool) (bool, accountAcquireFailure) {
	if acc == nil || limit <= 0 {
		return false, accountAcquireFailureDispatchLimit
	}
	if accountDispatchBlocked(acc) {
		return false, accountAcquireFailureUnavailable
	}
	if !reserveOccupiedAccountSlot(acc, limit) {
		if accountDispatchBlocked(acc) {
			return false, accountAcquireFailureUnavailable
		}
		return false, accountAcquireFailureCapacity
	}
	now := time.Now()
	reservation := acc.reserveDispatchCount(now)
	if !reservation.Allowed {
		releaseOccupiedAccountSlot(acc)
		s.markDispatchCountLimitCooldown(acc, reservation.ResetAt, updateSchedulerOnLimit)
		return false, accountAcquireFailureDispatchLimit
	}
	acc.TotalRequests.Add(1)
	acc.LastUsedAt.Store(now.UnixNano())
	if reservation.HitLimit {
		s.markDispatchCountLimitCooldown(acc, reservation.ResetAt, updateSchedulerOnLimit)
	}
	return true, accountAcquireFailureNone
}

func (s *Store) tryAcquireAccount(acc *Account, limit int64, updateSchedulerOnLimit bool) bool {
	acquired, _ := s.tryAcquireAccountWithFailure(acc, limit, updateSchedulerOnLimit)
	return acquired
}

// accountOccupiedRequests is a pure snapshot. All production admission paths
// update OccupiedRequests together with ActiveRequests, so reads must never
// "repair" the counter: a stale ActiveRequests sample written back here can
// resurrect an already released slot. max is only a defensive display/read
// fallback for tests or rolling upgrades that may momentarily expose old state.
func accountOccupiedRequests(acc *Account) int64 {
	if acc == nil {
		return 0
	}
	active := acc.ActiveRequests.Load()
	occupied := acc.OccupiedRequests.Load()
	if active > occupied {
		return active
	}
	return occupied
}

func accountDispatchBlocked(acc *Account) bool {
	return acc == nil || atomic.LoadInt32(&acc.Disabled) != 0 || (atomic.LoadInt32(&acc.DispatchPaused) != 0 || atomic.LoadInt32(&acc.IntelligencePaused) != 0)
}

func reserveOccupiedAccountSlot(acc *Account, limit int64) bool {
	if limit <= 0 || accountDispatchBlocked(acc) {
		return false
	}
	for {
		occupied := acc.OccupiedRequests.Load()
		if occupied >= limit || acc.ActiveRequests.Load() >= limit {
			return false
		}
		if acc.OccupiedRequests.CompareAndSwap(occupied, occupied+1) {
			acc.ActiveRequests.Add(1)
			if accountDispatchBlocked(acc) {
				releaseOccupiedAccountSlot(acc)
				return false
			}
			return true
		}
	}
}

func releaseOccupiedAccountSlot(acc *Account) bool {
	if acc == nil {
		return false
	}
	activeReleased := atomicDecrementIfPositive(&acc.ActiveRequests)
	occupiedReleased := atomicDecrementIfPositive(&acc.OccupiedRequests)
	return activeReleased || occupiedReleased
}

func atomicDecrementIfPositive(counter *atomic.Int64) bool {
	if counter == nil {
		return false
	}
	for {
		current := counter.Load()
		if current <= 0 {
			return false
		}
		if counter.CompareAndSwap(current, current-1) {
			return true
		}
	}
}

func atomicSubtractFloorZero(counter *atomic.Int64, delta int64) {
	if counter == nil || delta <= 0 {
		return
	}
	for {
		current := counter.Load()
		if current <= 0 {
			return
		}
		next := current - delta
		if next < 0 {
			next = 0
		}
		if counter.CompareAndSwap(current, next) {
			return
		}
	}
}

// NextExcludingWithFilter 获取下一个可用账号，并应用请求级账号过滤器。
func (s *Store) NextExcludingWithFilter(apiKeyID int64, exclude map[int64]bool, filter AccountFilter) *Account {
	return s.NextExcludingWithDispatch(apiKeyID, exclude, filter, DispatchPolicyStandard)
}

// indexedMissFallbackInterval 限速索引 miss 后的全量扫描兜底:全局至多每
// 500ms 放行一次,既兜住时间性恢复(冷却到期不产生事件),又不会让 miss
// 风暴退化回每请求 O(号池) 扫描。
const indexedMissFallbackInterval = 500 * time.Millisecond

func (s *Store) tryIndexedMissFallback() bool {
	now := time.Now().UnixNano()
	last := s.indexedMissFallbackNS.Load()
	if now-last < int64(indexedMissFallbackInterval) {
		return false
	}
	return s.indexedMissFallbackNS.CompareAndSwap(last, now)
}

// NextExcludingWithDispatch 按用量策略选号。spark 请求忽略账号级 5h/7d。
func (s *Store) NextExcludingWithDispatch(apiKeyID int64, exclude map[int64]bool, filter AccountFilter, policy DispatchPolicy) *Account {
	started := time.Now()
	filter = s.withUsableEgressFilter(filter)
	lazyMode := s.GetLazyMode()
	shadowChecked := false
	shadowIndexedHit := false
	if !lazyMode && s.SchedulerEngine() == "shadow" && s.shouldSampleSchedulerShadow() {
		if scheduler := s.getFastScheduler(); scheduler != nil {
			shadowChecked = true
			shadowIndexedHit = scheduler.HasAvailableWithDispatch(apiKeyID, exclude, filter, policy)
		}
	}
	if scheduler := s.routingFastScheduler(apiKeyID); scheduler != nil && s.SchedulerEngine() != "shadow" {
		for attempts := 0; attempts < 16; attempts++ {
			acc := scheduler.AcquireExcludingWithDispatch(apiKeyID, exclude, filter, policy)
			if acc == nil {
				break
			}
			if s.accountHasBlockingCachedCooldown(acc, policy) {
				s.Release(acc)
				continue
			}
			s.recordSchedulerSelection(started, true, false, true, 0)
			return acc
		}
		// 索引未命中时偶发放行一次全量扫描兜底:冷却/限流纯靠时间到期恢复的
		// 账号不产生任何事件,索引不会自动回插,全靠这里限速捡回并修复索引。
		if s.SchedulerEngine() == "indexed" && !lazyMode && !s.tryIndexedMissFallback() {
			s.recordSchedulerSelection(started, true, false, false, 0)
			return nil
		}
	}
	// Lazy mode still needs its metadata/refresh fallback when no ready indexed
	// account exists. In steady state, however, ready accounts now stay on the
	// O(1) indexed path instead of scanning the whole pool for every request.
	if lazyMode {
		acc := s.nextExcludingWithFilterLazy(apiKeyID, exclude, filter, policy)
		s.recordSchedulerSelection(started, false, true, acc != nil, len(s.accountSnapshotAccounts()))
		return acc
	}

	scanned := 0
	for attempts := 0; attempts < 16; attempts++ {
		var best *Account
		bestSchedulerPriority := minSchedulerPriority - 1
		bestPriority := -1
		bestDispatchScore := -math.MaxFloat64
		var bestReset5h time.Time
		var bestLoad int64 = math.MaxInt64
		var bestLimit int64
		maxConcurrency := s.maxConcurrency.Load()

		accounts := s.accountSnapshotAccounts()
		scanned += len(accounts)
		for _, acc := range accounts {
			if exclude != nil && exclude[acc.DBID] {
				continue
			}
			if !acc.dispatchableForPolicy(policy) {
				continue
			}
			if !s.accountAllowedForAPIKey(acc, apiKeyID) {
				continue
			}
			if filter != nil && !filter(acc) {
				continue
			}

			load := accountOccupiedRequests(acc)
			tier, _, dispatchScore, limit := acc.schedulerSnapshotForPolicy(maxConcurrency, policy)
			if limit <= 0 || load >= limit {
				continue
			}

			// 账号调度优先级严格先于健康档位与调度分（issue #358）
			schedulerPriority := acc.schedulerPriority()
			priority := tierPriority(tier)
			var reset5h time.Time
			resetOrder := 0
			if s.GetSchedulerMode() == SchedulerModeReset5hFirst && policy != DispatchPolicySpark {
				reset5h = acc.reset5hSchedulingDeadline(time.Now())
				resetOrder = compareReset5hDeadlines(reset5h, bestReset5h)
			}
			if schedulerPriority > bestSchedulerPriority ||
				(schedulerPriority == bestSchedulerPriority && (priority > bestPriority ||
					(priority == bestPriority && (resetOrder < 0 || resetOrder == 0 && (dispatchScore > bestDispatchScore ||
						(dispatchScore == bestDispatchScore && load < bestLoad) ||
						(dispatchScore == bestDispatchScore && load == bestLoad && fastRandN(2) == 0)))))) {
				bestSchedulerPriority = schedulerPriority
				bestPriority = priority
				bestDispatchScore = dispatchScore
				bestReset5h = reset5h
				bestLoad = load
				bestLimit = limit
				best = acc
			}
		}
		if best == nil {
			s.recordSchedulerSelection(started, false, true, false, scanned)
			if shadowChecked {
				s.recordSchedulerShadow(shadowIndexedHit, false)
			}
			return nil
		}
		if s.accountHasBlockingCachedCooldown(best, policy) {
			continue
		}
		if s.tryAcquireAccount(best, bestLimit, true) {
			s.recordSchedulerSelection(started, false, true, true, scanned)
			if shadowChecked {
				s.recordSchedulerShadow(shadowIndexedHit, true)
			}
			if s.SchedulerEngine() == "indexed" {
				// 慢路径兜底命中说明索引漏号(纯时间恢复),回插修复索引。
				s.fastSchedulerUpdate(best)
			}
			return best
		}
	}
	s.recordSchedulerSelection(started, false, true, false, scanned)
	if shadowChecked {
		s.recordSchedulerShadow(shadowIndexedHit, false)
	}
	return nil
}

func (s *Store) accountLazySelectable(acc *Account) bool {
	if acc == nil {
		return false
	}
	if atomic.LoadInt32(&acc.Disabled) != 0 {
		return false
	}
	if atomic.LoadInt32(&acc.DispatchPaused) != 0 || atomic.LoadInt32(&acc.IntelligencePaused) != 0 {
		return false
	}

	acc.mu.RLock()
	defer acc.mu.RUnlock()
	return acc.lazySelectableLocked(time.Now())
}

func (a *Account) lazySelectableLocked(now time.Time) bool {
	// 与 isAvailableLocked 同一处硬门禁：lazy 模式是选号入口的另一条腿，漏掉它会让
	// 被阻断账号在 lazy 部署下照常入选（含 401 窄恢复豁免路径）。
	if a.antigravityQuotaBlockReasonLocked(now) != "" {
		return false
	}
	if a.Status == StatusError {
		return false
	}
	if a.isAntigravityAPILocked() {
		unauthorizedRecovery := a.antigravityUnauthorizedRecoveryLocked(now)
		if a.Status == StatusCooldown && now.Before(a.CooldownUtil) && !unauthorizedRecovery {
			return false
		}
		if a.healthTierLocked() == HealthTierBanned && !unauthorizedRecovery {
			return false
		}
		return a.hasDispatchCredentialLocked()
	}
	if a.healthTierLocked() == HealthTierBanned {
		return false
	}
	if a.usageWindowBlocksFreshDispatchLocked(now) {
		return false
	}
	if a.Status == StatusCooldown && now.Before(a.CooldownUtil) {
		return false
	}
	if a.quotaAutoPausedLocked(now) {
		return false
	}
	if a.isRelayStyleLocked() {
		return true
	}
	return strings.TrimSpace(a.AccessToken) != "" ||
		strings.TrimSpace(a.RefreshToken) != "" ||
		strings.TrimSpace(a.SessionToken) != ""
}

func (s *Store) ensureLazyDispatchReady(acc *Account) bool {
	if acc == nil {
		return false
	}
	if s.lazyNeedsDispatchRefresh(acc) {
		s.triggerLazyRefreshAsync(acc)
		return false
	}
	return acc.IsAvailable()
}

func (s *Store) lazyNeedsDispatchRefresh(acc *Account) bool {
	if acc == nil {
		return false
	}
	acc.mu.RLock()
	openAIResponses := acc.isOpenAIResponsesAPILocked()
	hasRefreshCredential := strings.TrimSpace(acc.RefreshToken) != "" || strings.TrimSpace(acc.SessionToken) != ""
	acc.mu.RUnlock()
	return !openAIResponses && hasRefreshCredential && acc.NeedsRefresh()
}

func (s *Store) triggerLazyRefreshAsync(acc *Account) {
	if acc == nil || acc.DBID == 0 {
		return
	}
	dbID := acc.DBID
	if _, loaded := s.lazyRefreshInFlight.LoadOrStore(dbID, struct{}{}); loaded {
		return
	}
	if !s.startDBBackgroundTask(func(parent context.Context) {
		defer s.lazyRefreshInFlight.Delete(dbID)
		ctx, cancel := context.WithTimeout(parent, 30*time.Second)
		defer cancel()
		if err := s.refreshAccount(ctx, acc); err != nil {
			log.Printf("[账号 %d] lazy mode 预热刷新失败: %v", dbID, err)
		}
	}) {
		s.lazyRefreshInFlight.Delete(dbID)
	}
}

func (s *Store) lazyCanRefreshForMetadata(acc *Account) bool {
	if acc == nil {
		return false
	}
	acc.mu.RLock()
	defer acc.mu.RUnlock()
	if acc.isOpenAIResponsesAPILocked() {
		return false
	}
	return acc.AccessToken == "" &&
		(strings.TrimSpace(acc.RefreshToken) != "" || strings.TrimSpace(acc.SessionToken) != "") &&
		acc.Status != StatusError &&
		acc.healthTierLocked() != HealthTierBanned
}

func (s *Store) acquireLazyCandidate(acc *Account, maxConcurrency int64) bool {
	if !s.ensureLazyDispatchReady(acc) {
		return false
	}
	_, _, _, limit := acc.schedulerSnapshot(maxConcurrency)
	if limit <= 0 {
		return false
	}
	return s.tryAcquireAccount(acc, limit, true)
}

func (s *Store) nextExcludingWithFilterLazy(apiKeyID int64, exclude map[int64]bool, filter AccountFilter, policy DispatchPolicy) *Account {
	for attempts := 0; attempts < 16; attempts++ {
		var best *Account
		var metadataRefreshCandidate *Account
		bestSchedulerPriority := minSchedulerPriority - 1
		bestPriority := -1
		bestDispatchScore := -math.MaxFloat64
		var bestReset5h time.Time
		var bestLoad int64 = math.MaxInt64
		maxConcurrency := s.maxConcurrency.Load()

		for _, acc := range s.accountSnapshotAccounts() {
			if exclude != nil && exclude[acc.DBID] {
				continue
			}
			if !acc.dispatchableForPolicy(policy) {
				continue
			}
			if policy == DispatchPolicyStandard && !s.accountLazySelectable(acc) {
				continue
			}
			if !s.accountAllowedForAPIKey(acc, apiKeyID) {
				continue
			}
			if filter != nil && !filter(acc) {
				if metadataRefreshCandidate == nil && s.lazyCanRefreshForMetadata(acc) {
					metadataRefreshCandidate = acc
				}
				continue
			}
			if s.lazyNeedsDispatchRefresh(acc) {
				s.triggerLazyRefreshAsync(acc)
				continue
			}

			load := accountOccupiedRequests(acc)
			tier, _, dispatchScore, limit := acc.schedulerSnapshotForPolicy(maxConcurrency, policy)
			if limit <= 0 || load >= limit {
				continue
			}

			// 账号调度优先级严格先于健康档位与调度分（issue #358）
			schedulerPriority := acc.schedulerPriority()
			priority := tierPriority(tier)
			var reset5h time.Time
			resetOrder := 0
			if s.GetSchedulerMode() == SchedulerModeReset5hFirst && policy != DispatchPolicySpark {
				reset5h = acc.reset5hSchedulingDeadline(time.Now())
				resetOrder = compareReset5hDeadlines(reset5h, bestReset5h)
			}
			if schedulerPriority > bestSchedulerPriority ||
				(schedulerPriority == bestSchedulerPriority && (priority > bestPriority ||
					(priority == bestPriority && (resetOrder < 0 || resetOrder == 0 && (dispatchScore > bestDispatchScore ||
						(dispatchScore == bestDispatchScore && load < bestLoad) ||
						(dispatchScore == bestDispatchScore && load == bestLoad && fastRandN(2) == 0)))))) {
				bestSchedulerPriority = schedulerPriority
				bestPriority = priority
				bestDispatchScore = dispatchScore
				bestReset5h = reset5h
				bestLoad = load
				best = acc
			}
		}
		if best == nil {
			if metadataRefreshCandidate != nil && s.ensureLazyDispatchReady(metadataRefreshCandidate) {
				continue
			}
			return nil
		}
		if s.accountHasBlockingCachedCooldown(best, policy) {
			continue
		}
		if s.acquireLazyCandidate(best, maxConcurrency) {
			return best
		}
	}
	return nil
}

// BindSessionAffinity 记录会话与账号/代理的亲和关系。
func (s *Store) BindSessionAffinity(key string, account *Account, proxyURL string) {
	s.bindSessionAffinity(key, account, proxyURL)
}

// BindSessionAffinityWithGuard records the selected account unless selection
// identified it as a one-request capacity spillover. In that case the existing
// healthy binding remains authoritative and the fallback stays request-local.
func (s *Store) BindSessionAffinityWithGuard(key string, account *Account, proxyURL string, guard SessionAffinityGuard) {
	if guard.PreservesExisting() {
		return
	}
	s.bindSessionAffinity(key, account, proxyURL)
}

func (s *Store) bindSessionAffinity(key string, account *Account, proxyURL string) {
	if s == nil || account == nil {
		return
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return
	}
	proxyURL = strings.TrimSpace(proxyURL)
	if !s.affinityProxyStillValid(account.DBID, proxyURL) {
		return
	}
	ttl := sessionAffinityTTL()
	now := time.Now()
	binding := sessionAffinity{
		accountID:    account.DBID,
		proxyURL:     proxyURL,
		boundAt:      now,
		requestCount: 0,
		lastUsedAt:   now,
		expiresAt:    now.Add(ttl),
	}

	s.sessionMu.Lock()
	if s.sessionBindings == nil {
		s.sessionBindings = make(map[string]sessionAffinity)
	}
	// 有界保护：过期绑定只在同 key 再次命中时才被动删除，对话结束后的绑定
	// 永远不会再被查询、会静默泄漏。粘性键按内容种子派生（每段对话一个）后
	// 键数量随对话数增长，超限时全量清一轮过期项。
	if len(s.sessionBindings) >= maxSessionBindings {
		for k, b := range s.sessionBindings {
			if !b.expiresAt.After(now) {
				delete(s.sessionBindings, k)
			}
		}
	}
	// 同账号的连续 Bind 视为复用,沿用 boundAt 与 requestCount 保持观测连续性;
	// 换账号时则按新绑定从 0 开始计。lastUsedAt 恒取当前时间(正在被使用)。
	if existing, ok := s.sessionBindings[key]; ok && existing.accountID == account.DBID {
		binding.boundAt = existing.boundAt
		binding.requestCount = existing.requestCount
	}
	s.sessionBindings[key] = binding
	s.sessionMu.Unlock()

	if s.tokenCache != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		if err := s.tokenCache.SetSessionAffinity(ctx, key, cache.SessionAffinityBinding{
			AccountID: binding.accountID,
			ProxyURL:  binding.proxyURL,
		}, ttl); err != nil {
			log.Printf("写入缓存会话粘性失败: account=%d err=%v", binding.accountID, err)
		}
	}
}

// SessionAffinityAccountID 返回该亲和键当前绑定的账号 ID（含跨进程缓存里的绑定）。
// 续链请求用它判断"绑定账号是不是已经被本次请求排除掉了"——是的话再等它空出来
// 没有意义，调用方可以直接降级换号，省掉一轮 30s 空等。
func (s *Store) SessionAffinityAccountID(key string) (int64, bool) {
	if s == nil {
		return 0, false
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return 0, false
	}
	s.sessionMu.RLock()
	binding, ok := s.sessionBindings[key]
	s.sessionMu.RUnlock()
	if ok {
		return binding.accountID, true
	}
	if cached, cachedOK := s.getCachedSessionAffinity(key); cachedOK {
		return cached.accountID, true
	}
	return 0, false
}

// UnbindSessionAffinity removes a session binding when it still points to the failed account.
func (s *Store) UnbindSessionAffinity(key string, accountID int64) {
	if s == nil || accountID == 0 {
		return
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return
	}

	s.sessionMu.Lock()
	if binding, ok := s.sessionBindings[key]; ok && binding.accountID == accountID {
		delete(s.sessionBindings, key)
	}
	s.sessionMu.Unlock()

	if s.tokenCache != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		if err := s.tokenCache.DeleteSessionAffinity(ctx, key, accountID); err != nil {
			log.Printf("删除缓存会话粘性失败: account=%d err=%v", accountID, err)
		}
	}
}

// NextForSession 优先复用已绑定的账号和代理，失败时回退到普通选号。
func (s *Store) NextForSession(key string, apiKeyID int64, exclude map[int64]bool) (*Account, string) {
	return s.NextForSessionWithFilter(key, apiKeyID, exclude, nil)
}

// NextForSessionWithFilter 优先复用已绑定的账号和代理，并应用请求级账号过滤器。
//
// affinity_mode 决定粘性强度:
//   - off:     永不读绑定,每次都走完整挑号策略
//   - bounded (默认): 绑定有效但被以下任一条件解除
//   - 绑定账号当前已不属于 healthy 桶 (warm/risky/banned)
//   - 绑定空闲超过 sessionAffinityIdleEscape (默认 10min,上游缓存已过期)
//   - strict:  完全沿用旧行为,只在 TTL 过期或显式 Unbind 时换号
//
// 解除发生时绕过 binding 走完整挑号策略(NextExcludingWithFilter),后续 BindSessionAffinity
// 会重新建立绑定。
func (s *Store) NextForSessionWithFilter(key string, apiKeyID int64, exclude map[int64]bool, filter AccountFilter) (*Account, string) {
	account, proxyURL, _ := s.nextForSessionWithFilter(key, apiKeyID, exclude, filter, false, SelectionOptions{Policy: DispatchPolicyStandard})
	return account, proxyURL
}

// NextForSessionWithDispatch 优先复用绑定账号，并按用量策略选号。
func (s *Store) NextForSessionWithDispatch(key string, apiKeyID int64, exclude map[int64]bool, filter AccountFilter, policy DispatchPolicy) (*Account, string) {
	account, proxyURL, _ := s.nextForSessionWithFilter(key, apiKeyID, exclude, filter, false, SelectionOptions{Policy: policy})
	return account, proxyURL
}

// NextForSessionWithDispatchGuard is the binding-aware variant used by proxy
// request paths. The returned guard must be passed to BindSessionAffinityWithGuard
// after the attempt is selected or committed.
func (s *Store) NextForSessionWithDispatchGuard(key string, apiKeyID int64, exclude map[int64]bool, filter AccountFilter, policy DispatchPolicy) (*Account, string, SessionAffinityGuard) {
	return s.nextForSessionWithFilter(key, apiKeyID, exclude, filter, false, SelectionOptions{Policy: policy})
}

// NextForContinuationWithFilter preserves an existing account binding for a
// stateful upstream continuation. Turn state and previous_response_id belong
// to the account that created them, so bounded-affinity escape must not rotate
// accounts.
func (s *Store) NextForContinuationWithFilter(key string, apiKeyID int64, exclude map[int64]bool, filter AccountFilter) (*Account, string) {
	account, proxyURL, _ := s.nextForSessionWithFilter(key, apiKeyID, exclude, filter, true, SelectionOptions{Policy: DispatchPolicyStandard})
	return account, proxyURL
}

// NextForContinuationWithDispatch preserves a bound turn and applies a usage policy.
func (s *Store) NextForContinuationWithDispatch(key string, apiKeyID int64, exclude map[int64]bool, filter AccountFilter, policy DispatchPolicy) (*Account, string) {
	account, proxyURL, _ := s.nextForSessionWithFilter(key, apiKeyID, exclude, filter, true, SelectionOptions{Policy: policy})
	return account, proxyURL
}

// nextForSessionWithFilter 是会话选号的统一实现。preserveBinding=true(续链请求)时
// 语义收紧为"只认绑定账号"：
//   - 忽略 affinity_mode=off 与 bounded 的全部逃逸条件（空闲/健康档位）——
//     续链 id 只在创建它的账号上有效，换号必然 previous_response_not_found，
//     所以这里刻意覆盖运营者的粘性配置；
//   - 绑定账号当前取不到（超并发/冷却/被本次请求排除）时返回 nil 而不是回退到
//     别的账号。调用方据此决定是等它空出来，还是剥离续链 id 降级换号。
//
// 绑定本身不存在时仍走完整挑号，与普通请求一致；TTL 过期只影响普通请求，
// preserveBinding=true 的续链请求仍保留原账号。
func (s *Store) nextForSessionWithFilter(key string, apiKeyID int64, exclude map[int64]bool, filter AccountFilter, preserveBinding bool, opts SelectionOptions) (*Account, string, SessionAffinityGuard) {
	if s == nil {
		return nil, "", SessionAffinityGuard{}
	}
	policy := opts.Policy
	// 模型级配额门禁：整号门禁只在所有配额族都耗尽时才移出账号，这里按本次请求模型所在
	// 族补一道过滤，绑定复用、续链、借用与 Fresh 选号共用同一个包装后的 filter。
	filter = withAntigravityModelQuotaFilter(filter, opts.Model)
	key = strings.TrimSpace(key)
	if key == "" {
		return s.NextExcludingWithDispatch(apiKeyID, exclude, filter, policy), "", SessionAffinityGuard{}
	}

	now := time.Now()
	s.sessionMu.RLock()
	binding, ok := s.sessionBindings[key]
	s.sessionMu.RUnlock()

	// 绑定账号是 Grok 时，用 Grok 专属粘性模式覆盖全局（默认 strict，减少中途换号致缓存失效）。
	mode := s.GetAffinityMode()
	if ok {
		if override := s.resolveGrokAffinityOverride(binding.accountID); override != "" {
			mode = override
		}
	}
	if mode == AffinityModeOff && !preserveBinding {
		return s.NextExcludingWithDispatch(apiKeyID, exclude, filter, policy), "", SessionAffinityGuard{}
	}

	if ok {
		if !s.affinityProxyStillValid(binding.accountID, binding.proxyURL) {
			if preserveBinding {
				return s.takeByIDForContinuation(binding.accountID, apiKeyID, exclude, filter, key, policy), "", SessionAffinityGuard{}
			}
			s.UnbindSessionAffinity(key, binding.accountID)
			ok = false
		}
	}
	if ok {
		expired := !binding.expiresAt.After(now)
		// bounded 模式下追加逃逸条件检查:账号不健康,或绑定已空闲到上游
		// prompt cache 必然过期。活跃会话不轮换(issue #584)。
		escape := false
		if mode == AffinityModeBounded && !preserveBinding {
			if !s.affinityAccountStillHealthy(binding.accountID) {
				escape = true
			} else if !binding.lastUsedAt.IsZero() && now.Sub(binding.lastUsedAt) >= sessionAffinityIdleEscape() {
				escape = true
			}
		}

		if expired || escape {
			s.UnbindSessionAffinity(key, binding.accountID)
		} else {
			acc, capacityFull := s.takeByIDModeWithCapacity(binding.accountID, apiKeyID, exclude, filter, preserveBinding, key, policy)
			if acc != nil {
				// 命中粘性,记一次复用并刷新空闲时钟
				s.sessionMu.Lock()
				if current, exists := s.sessionBindings[key]; exists && current.accountID == binding.accountID {
					current.requestCount++
					current.lastUsedAt = now
					s.sessionBindings[key] = current
				}
				s.sessionMu.Unlock()
				return acc, binding.proxyURL, SessionAffinityGuard{}
			}
			if preserveBinding {
				return nil, "", SessionAffinityGuard{}
			}
			if capacityFull {
				fallback := s.nextAccountForFreshAffinityWithDispatch(key, apiKeyID, exclude, filter, opts)
				if fallback == nil {
					return nil, "", SessionAffinityGuard{}
				}
				log.Printf("会话粘性容量溢出: 绑定账号=%d 并发满,本请求借用账号=%d(该请求预期上游缓存未命中)", binding.accountID, fallback.DBID)
				return fallback, "", SessionAffinityGuard{preserveAccountID: binding.accountID}
			}
		}
	}
	if binding, ok := s.getCachedSessionAffinity(key); ok {
		if !s.affinityProxyStillValid(binding.accountID, binding.proxyURL) {
			if preserveBinding {
				return s.takeByIDForContinuation(binding.accountID, apiKeyID, exclude, filter, key, policy), "", SessionAffinityGuard{}
			}
			s.UnbindSessionAffinity(key, binding.accountID)
			return s.nextAccountForFreshAffinityWithDispatch(key, apiKeyID, exclude, filter, opts), "", SessionAffinityGuard{}
		}
		// 跨进程缓存的 binding 也按 bounded 逻辑校验账号健康；Grok 账号套用 Grok 专属模式。
		cacheMode := mode
		if override := s.resolveGrokAffinityOverride(binding.accountID); override != "" {
			cacheMode = override
		}
		if cacheMode == AffinityModeBounded && !preserveBinding && !s.affinityAccountStillHealthy(binding.accountID) {
			// 不复用,落到完整挑号
		} else {
			acc, capacityFull := s.takeByIDModeWithCapacity(binding.accountID, apiKeyID, exclude, filter, preserveBinding, key, policy)
			if acc != nil {
				s.sessionMu.Lock()
				if s.sessionBindings == nil {
					s.sessionBindings = make(map[string]sessionAffinity)
				}
				s.sessionBindings[key] = binding
				s.sessionMu.Unlock()
				return acc, binding.proxyURL, SessionAffinityGuard{}
			}
			if preserveBinding {
				return nil, "", SessionAffinityGuard{}
			}
			if capacityFull {
				fallback := s.nextAccountForFreshAffinityWithDispatch(key, apiKeyID, exclude, filter, opts)
				if fallback == nil {
					return nil, "", SessionAffinityGuard{}
				}
				log.Printf("会话粘性容量溢出: 绑定账号=%d 并发满,本请求借用账号=%d(该请求预期上游缓存未命中)", binding.accountID, fallback.DBID)
				return fallback, "", SessionAffinityGuard{preserveAccountID: binding.accountID}
			}
		}
	}

	return s.nextAccountForFreshAffinityWithDispatch(key, apiKeyID, exclude, filter, opts), "", SessionAffinityGuard{}
}

// nextAccountForFreshAffinity 为"新亲和键首次绑定"选号(issue #484)。
//
// 关闭散列开关时沿用调度器"最高分优先"语义——但那正是聚集根因:新键到来时
// 号池大多空闲,dispatchScore 的细微差异让每个新键都独立选中同一个第一名。
// 开启后改为 rendezvous(HRW)哈希:在最高调度优先级+健康档位的候选层内,对
// 每个账号计算 hash(亲和键, 账号ID) 取最大——同一亲和键在号池不变时恒命中
// 同一账号(幂等一一绑定),不同键均匀摊开,首选不可用时确定性顺延到哈希序
// 下一名,账号增删只迁移受影响的键。层间仍严格尊重运营者设置的调度优先级
// 与健康档位,层内才忽略分数差异。
func (s *Store) nextAccountForFreshAffinity(key string, apiKeyID int64, exclude map[int64]bool, filter AccountFilter) *Account {
	return s.nextAccountForFreshAffinityWithDispatch(key, apiKeyID, exclude, filter, SelectionOptions{Policy: DispatchPolicyStandard})
}

// nextAccountForFreshAffinityWithDispatch 是 nextAccountForFreshAffinity 的带
// DispatchPolicy 变体：Antigravity 加权避险接管时直接返回其结果（含号池无可用
// 容量返回 nil 的情况），避免再次回退重扫并重复求值 filter；未接管时才按散列开关
// 回退到 HRW / 调度器 / round-robin 重扫。
func (s *Store) nextAccountForFreshAffinityWithDispatch(key string, apiKeyID int64, exclude map[int64]bool, filter AccountFilter, opts SelectionOptions) *Account {
	if s == nil {
		return nil
	}
	policy := opts.Policy
	// Antigravity 首绑 / Fresh 加权避险：handled=true 表示加权路径已接管本次选号（含号池
	// 无可用容量返回 nil 的情况），此处必须直接返回，不能再走下面的 spread / HRW /
	// round-robin 重扫——那会对同一批账号二次求值 filter，破坏「单次选号每个账号 filter
	// 至多一次」的约束。handled=false（未开启 / 非 Antigravity / 非 round_robin）时才
	// 平滑回退到既有散列逻辑。
	if acc, handled := s.selectAntigravityBalancedAccount(key, apiKeyID, exclude, filter, opts); handled {
		return acc
	}
	// Deadline priority governs fresh selection; an existing binding is handled
	// before reaching this method and remains intact.
	if !s.GetSessionAffinitySpread() || strings.TrimSpace(key) == "" ||
		(s.GetSchedulerMode() == SchedulerModeReset5hFirst && policy != DispatchPolicySpark) {
		return s.NextExcludingWithDispatch(apiKeyID, exclude, filter, policy)
	}
	filter = s.withUsableEgressFilter(filter)
	if s.SchedulerEngine() == "indexed" {
		if scheduler := s.routingFastScheduler(apiKeyID); scheduler != nil {
			started := time.Now()
			acc := scheduler.AcquireForAffinityWithDispatch(affinityKeyHash(key), apiKeyID, exclude, filter, policy)
			if acc != nil && s.accountHasBlockingCachedCooldown(acc, policy) {
				s.Release(acc)
				acc = nil
			}
			s.recordSchedulerSelection(started, true, false, acc != nil, 0)
			if acc != nil {
				return acc
			}
			// 亲和起点不可用时退化为普通选号(含冷却重试与慢路兜底),
			// 而不是直接放弃让请求掉进 30 秒等待。
			return s.NextExcludingWithDispatch(apiKeyID, exclude, filter, policy)
		}
	}

	type affinityCandidate struct {
		acc               *Account
		schedulerPriority int64
		tierPriority      int
		limit             int64
		weight            uint64
	}
	maxConcurrency := s.maxConcurrency.Load()

	accounts := s.accountSnapshotAccounts()
	candidates := make([]affinityCandidate, 0, len(accounts))
	for _, acc := range accounts {
		if exclude != nil && exclude[acc.DBID] {
			continue
		}
		if !acc.dispatchableForPolicy(policy) {
			continue
		}
		if !s.accountAllowedForAPIKey(acc, apiKeyID) {
			continue
		}
		if filter != nil && !filter(acc) {
			continue
		}
		load := accountOccupiedRequests(acc)
		tier, _, _, limit := acc.schedulerSnapshotForPolicy(maxConcurrency, policy)
		if limit <= 0 || load >= limit {
			continue
		}
		hasher := fnv.New64a()
		_, _ = hasher.Write([]byte(key))
		_, _ = hasher.Write([]byte{':'})
		_, _ = hasher.Write([]byte(strconv.FormatInt(acc.DBID, 10)))
		candidates = append(candidates, affinityCandidate{
			acc:               acc,
			schedulerPriority: acc.schedulerPriority(),
			tierPriority:      tierPriority(tier),
			limit:             limit,
			weight:            hasher.Sum64(),
		})
	}
	if len(candidates) == 0 {
		return nil
	}

	// 只保留最高的 (调度优先级, 健康档位) 层。
	bestSchedPrio, bestTier := candidates[0].schedulerPriority, candidates[0].tierPriority
	for _, c := range candidates[1:] {
		if c.schedulerPriority > bestSchedPrio ||
			(c.schedulerPriority == bestSchedPrio && c.tierPriority > bestTier) {
			bestSchedPrio, bestTier = c.schedulerPriority, c.tierPriority
		}
	}
	layer := candidates[:0]
	for _, c := range candidates {
		if c.schedulerPriority == bestSchedPrio && c.tierPriority == bestTier {
			layer = append(layer, c)
		}
	}
	sort.Slice(layer, func(i, j int) bool { return layer[i].weight > layer[j].weight })

	for _, c := range layer {
		if s.accountHasBlockingCachedCooldown(c.acc, policy) {
			continue
		}
		if s.tryAcquireAccount(c.acc, c.limit, true) {
			return c.acc
		}
	}
	// 整层都拿不下(并发/冷却)时回退到常规调度,宁可暂时聚集也不拒绝请求。
	return s.NextExcludingWithDispatch(apiKeyID, exclude, filter, policy)
}

// affinityKeyHash is a stable, allocation-free FNV-1a hash. The indexed
// scheduler maps it to a bucket offset; a session binding preserves the chosen
// account after this one-time selection.
func affinityKeyHash(key string) uint64 {
	const (
		offset64 = uint64(14695981039346656037)
		prime64  = uint64(1099511628211)
	)
	hash := offset64
	for i := 0; i < len(key); i++ {
		hash ^= uint64(key[i])
		hash *= prime64
	}
	return hash
}

// affinityProxyStillValid verifies that a sticky proxy still matches the
// account's current explicit proxy or the current fallback proxy configuration.
// This check applies to strict affinity too: affinity may keep an account sticky,
// but it must never resurrect a proxy that has been removed or disabled.
func (s *Store) affinityProxyStillValid(accountID int64, proxyURL string) bool {
	if s == nil || accountID == 0 {
		return false
	}
	proxyURL = strings.TrimSpace(proxyURL)

	s.mu.RLock()
	account := s.lookupByIDLocked(accountID)
	poolEnabled := s.proxyPoolEnabled
	poolHasEntries := len(s.proxyPool) > 0
	poolContainsProxy := false
	if poolHasEntries {
		if s.proxyPoolSet != nil {
			_, poolContainsProxy = s.proxyPoolSet[proxyURL]
		} else {
			// Backward-compatible fallback for tests or manually assembled stores.
			for _, candidate := range s.proxyPool {
				if proxyURL == strings.TrimSpace(candidate) {
					poolContainsProxy = true
					break
				}
			}
		}
	}
	globalProxy := strings.TrimSpace(s.globalProxy)
	s.mu.RUnlock()
	if account == nil {
		return false
	}

	if accountProxy := account.GetProxyURL(); accountProxy != "" {
		if s.managedProxyUnavailable(accountProxy) {
			return false
		}
		return proxyURL == accountProxy
	}
	// 组代理变更(改列表/移组/删组)时,粘住旧代理的会话在此判失效并重绑。
	if groupProxy := s.resolveGroupProxyForAccount(account); groupProxy != "" {
		return proxyURL == groupProxy
	}
	if poolEnabled && poolHasEntries {
		return poolContainsProxy
	}
	if poolEnabled {
		return false
	}
	return proxyURL == globalProxy
}

func buildProxyPoolSet(urls []string) map[string]struct{} {
	set := make(map[string]struct{}, len(urls))
	for _, proxyURL := range urls {
		if proxyURL = strings.TrimSpace(proxyURL); proxyURL != "" {
			set[proxyURL] = struct{}{}
		}
	}
	return set
}

// affinityAccountStillHealthy 检查一个粘性绑定的账号是否仍处于 healthy 桶。
// 若已掉到 warm/risky/banned 或不可调度,则 bounded 模式会逃逸并重新挑号。
func (s *Store) affinityAccountStillHealthy(accountID int64) bool {
	if s == nil || accountID == 0 {
		return false
	}
	s.mu.RLock()
	target := s.lookupByIDLocked(accountID)
	s.mu.RUnlock()
	if target == nil {
		return false
	}
	if atomic.LoadInt32(&target.Disabled) != 0 || (atomic.LoadInt32(&target.DispatchPaused) != 0 || atomic.LoadInt32(&target.IntelligencePaused) != 0) {
		return false
	}
	target.mu.RLock()
	defer target.mu.RUnlock()
	if target.Status == StatusError || target.Status == StatusCooldown {
		return false
	}
	tier := target.healthTierLocked()
	return tier == HealthTierHealthy
}

func (s *Store) getCachedSessionAffinity(key string) (sessionAffinity, bool) {
	if s == nil || s.tokenCache == nil {
		return sessionAffinity{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	binding, ok, err := s.tokenCache.GetSessionAffinity(ctx, key)
	if err != nil {
		log.Printf("读取缓存会话粘性失败: %v", err)
		return sessionAffinity{}, false
	}
	if !ok || binding.AccountID == 0 {
		return sessionAffinity{}, false
	}
	now := time.Now()
	return sessionAffinity{
		accountID:  binding.AccountID,
		proxyURL:   strings.TrimSpace(binding.ProxyURL),
		boundAt:    now,
		lastUsedAt: now,
		expiresAt:  now.Add(sessionAffinityTTL()),
	}, true
}

func (s *Store) takeByIDExcluding(id int64, apiKeyID int64, exclude map[int64]bool, filter AccountFilter) *Account {
	return s.takeByIDMode(id, apiKeyID, exclude, filter, false, "", DispatchPolicyStandard)
}

// TakePreferredAccountWithFilter attempts to acquire one specific account
// while applying the same availability, API-key, egress, filter, cooldown, and
// concurrency gates as normal scheduling. It intentionally bypasses session
// affinity policy so callers can preserve opaque upstream-owned state.
func (s *Store) TakePreferredAccountWithFilter(id int64, apiKeyID int64, exclude map[int64]bool, filter AccountFilter) *Account {
	return s.TakePreferredAccountWithDispatch(id, apiKeyID, exclude, filter, DispatchPolicyStandard)
}

func (s *Store) TakePreferredAccountWithDispatch(id int64, apiKeyID int64, exclude map[int64]bool, filter AccountFilter, policy DispatchPolicy) *Account {
	return s.takeByIDMode(id, apiKeyID, exclude, filter, false, "", policy)
}

func (s *Store) takeByIDForContinuation(id int64, apiKeyID int64, exclude map[int64]bool, filter AccountFilter, sessionKey string, policy DispatchPolicy) *Account {
	return s.takeByIDMode(id, apiKeyID, exclude, filter, true, sessionKey, policy)
}

func (s *Store) takeByIDMode(id int64, apiKeyID int64, exclude map[int64]bool, filter AccountFilter, continuation bool, sessionKey string, policy DispatchPolicy) *Account {
	account, _ := s.takeByIDModeWithCapacity(id, apiKeyID, exclude, filter, continuation, sessionKey, policy)
	return account
}

// takeByIDModeWithCapacity distinguishes a pure concurrency miss from every
// other reason a bound account cannot be selected. Only the former is safe to
// treat as a one-request spillover without migrating the durable binding.
func (s *Store) takeByIDModeWithCapacity(id int64, apiKeyID int64, exclude map[int64]bool, filter AccountFilter, continuation bool, sessionKey string, policy DispatchPolicy) (*Account, bool) {
	if s == nil || id == 0 {
		return nil, false
	}
	if exclude != nil && exclude[id] {
		return nil, false
	}

	s.mu.RLock()
	target := s.lookupByIDLocked(id)
	s.mu.RUnlock()
	if target == nil {
		return nil, false
	}
	// 配额硬门禁在这里复检（且先于 continuation/spark 豁免）：被阻断是「不可选」，
	// 不是「并发满」，因此第二个返回值必须保持 false——续链据此保留绑定并返回 nil，
	// 新请求据此 fallthrough 借用其他账号，两者都不得进入 WaitForDispatchAvailable。
	if antigravityAccountQuotaBlocked(target) {
		return nil, false
	}
	continuationEligible := continuation && target.UsageLimitContinuationEligible()
	sparkEligible := policy == DispatchPolicySpark && target.SparkDispatchEligible()
	if s.GetLazyMode() {
		if !s.accountLazySelectable(target) && !continuationEligible && !sparkEligible {
			return nil, false
		}
	} else if !target.IsAvailable() && !continuationEligible && !sparkEligible {
		return nil, false
	}
	if s.accountHasCachedCooldown(target) {
		continuationEligible = continuation && target.UsageLimitContinuationEligible()
		sparkEligible = policy == DispatchPolicySpark && target.SparkDispatchEligible()
		if !continuationEligible && !sparkEligible {
			return nil, false
		}
	}
	if !s.accountAllowedForAPIKey(target, apiKeyID) {
		return nil, false
	}
	filter = s.withUsableEgressFilter(filter)
	if filter != nil && !filter(target) {
		return nil, false
	}

	maxConcurrency := s.maxConcurrency.Load()
	now := time.Now()
	if s.GetLazyMode() && !continuationEligible {
		if s.tryReclaimSessionSlot(target, sessionKey, true) {
			return target, false
		}
		if !s.ensureLazyDispatchReady(target) {
			return nil, false
		}
		_, _, _, limit := target.schedulerSnapshot(maxConcurrency)
		if limit <= 0 {
			return nil, false
		}
		acquired, failure := s.tryAcquireAccountWithFailure(target, limit, true)
		if !acquired {
			return nil, failure == accountAcquireFailureCapacity
		}
		return target, false
	}

	var limit int64
	var available bool
	if continuationEligible {
		_, _, limit, _, available = target.fastSchedulerSnapshotForContinuation(maxConcurrency, now)
	} else {
		_, _, limit, _, available = target.fastSchedulerSnapshotForPolicy(maxConcurrency, now, policy)
	}
	if !available || limit <= 0 {
		return nil, false
	}
	if s.tryReclaimSessionSlot(target, sessionKey, true) {
		return target, false
	}
	acquired, failure := s.tryAcquireAccountWithFailure(target, limit, true)
	if !acquired {
		return nil, failure == accountAcquireFailureCapacity
	}
	return target, false
}

// WaitForAvailable 等待可用账号（带超时的请求排队）
func (s *Store) WaitForAvailable(ctx context.Context, timeout time.Duration, apiKeyID int64) *Account {
	acc, _ := s.WaitForSessionAvailable(ctx, "", timeout, apiKeyID, nil)
	return acc
}

// WaitForSessionAvailable waits for a session-preferred account and proxy pair.
func (s *Store) WaitForSessionAvailable(ctx context.Context, key string, timeout time.Duration, apiKeyID int64, exclude map[int64]bool) (*Account, string) {
	return s.WaitForSessionAvailableWithFilter(ctx, key, timeout, apiKeyID, exclude, nil)
}

// HasDispatchCandidate reports whether any locally known account could serve
// the request once a concurrency slot frees up. Saturation is ignored, so a
// false result means a queue wait with this exclude set can only succeed if an
// account is added or recovers; retry loops use it to recognize that their own
// request-local exclusions are what is blocking selection.
func (s *Store) HasDispatchCandidate(key string, apiKeyID int64, exclude map[int64]bool, filter AccountFilter, preserveBinding bool, policy DispatchPolicy) bool {
	if preserveBinding {
		return s.hasContinuationCandidateWithDispatch(key, apiKeyID, exclude, filter, policy)
	}
	return s.hasDispatchCandidateWithDispatch(apiKeyID, exclude, filter, policy)
}

func (s *Store) hasDispatchCandidateWithFilter(apiKeyID int64, exclude map[int64]bool, filter AccountFilter) bool {
	return s.hasDispatchCandidateWithDispatch(apiKeyID, exclude, filter, DispatchPolicyStandard)
}

func (s *Store) hasDispatchCandidateWithDispatch(apiKeyID int64, exclude map[int64]bool, filter AccountFilter, policy DispatchPolicy) bool {
	if s == nil {
		return false
	}
	filter = s.withUsableEgressFilter(filter)

	maxConcurrency := s.maxConcurrency.Load()
	for _, acc := range s.accountSnapshotAccounts() {
		if acc == nil {
			continue
		}
		if exclude != nil && exclude[acc.DBID] {
			continue
		}
		if !acc.dispatchableForPolicy(policy) {
			continue
		}
		if policy == DispatchPolicyStandard && s.GetLazyMode() && !s.accountLazySelectable(acc) {
			continue
		}
		if s.accountHasBlockingCachedCooldown(acc, policy) {
			continue
		}
		if !s.accountAllowedForAPIKey(acc, apiKeyID) {
			continue
		}
		if filter != nil && !filter(acc) {
			continue
		}

		_, _, _, limit := acc.schedulerSnapshotForPolicy(maxConcurrency, policy)
		if limit > 0 {
			return true
		}
	}
	return false
}

// HasUsageLimitedCandidateWithFilter distinguishes an exhausted account pool
// from a genuinely empty or unhealthy pool. Matching account, API-key, model,
// group, and egress constraints are still applied before reporting 429.
func (s *Store) HasUsageLimitedCandidateWithFilter(apiKeyID int64, exclude map[int64]bool, filter AccountFilter) bool {
	return s.HasUsageLimitedCandidateWithDispatch(apiKeyID, exclude, filter, DispatchPolicyStandard)
}

func (s *Store) HasUsageLimitedCandidateWithDispatch(apiKeyID int64, exclude map[int64]bool, filter AccountFilter, policy DispatchPolicy) bool {
	return s.UsageLimitedCandidateSummary(apiKeyID, exclude, filter, policy).Found
}

// UsageLimitedCandidateSummary describes why an otherwise matching pool is
// blocked by rate limits. Callers use it to tell a genuinely exhausted usage
// window (downstream should fail over) from a short account-wide throttle
// (downstream should just wait RetryAfter and try the same upstream again).
type UsageLimitedCandidateSummary struct {
	// Found is true when at least one matching account is usage-limited.
	Found bool
	// TransientOnly is true when every usage-limited candidate is blocked only
	// by a MarkTransientRateLimited freeze, not by a quota window.
	TransientOnly bool
	// RetryAfter is the shortest remaining transient freeze. Zero unless
	// TransientOnly.
	RetryAfter time.Duration
}

func (s *Store) UsageLimitedCandidateSummary(apiKeyID int64, exclude map[int64]bool, filter AccountFilter, policy DispatchPolicy) UsageLimitedCandidateSummary {
	var summary UsageLimitedCandidateSummary
	if s == nil {
		return summary
	}
	filter = s.withUsableEgressFilter(filter)
	now := time.Now()
	quotaLimited := false
	for _, acc := range s.accountSnapshotAccounts() {
		if acc == nil || (exclude != nil && exclude[acc.DBID]) {
			continue
		}
		if !s.accountAllowedForAPIKey(acc, apiKeyID) {
			continue
		}
		if filter != nil && !filter(acc) {
			continue
		}
		cachedCooldown := s.accountHasCachedCooldown(acc)
		usageLimited := acc.FreshDispatchUsageLimited() || acc.QuotaAutoPaused()
		if policy == DispatchPolicySpark {
			usageLimited = acc.SparkDispatchUsageLimited()
		}
		if cachedCooldown && !usageLimited {
			if policy == DispatchPolicySpark && acc.SparkDispatchEligible() {
				continue
			}
			if policy != DispatchPolicySpark {
				continue
			}
		}
		if !usageLimited {
			continue
		}
		summary.Found = true
		if remaining, ok := acc.transientRateLimitRemainingForPolicy(now, policy); ok {
			if summary.RetryAfter == 0 || remaining < summary.RetryAfter {
				summary.RetryAfter = remaining
			}
			continue
		}
		quotaLimited = true
	}
	if summary.Found && !quotaLimited {
		summary.TransientOnly = true
	} else {
		summary.RetryAfter = 0
	}
	return summary
}

// CapacitySaturatedCandidateSummary reports a pool that still has matching
// accounts, but every one of them is already at its concurrency limit.
// Disabled, cooling, filtered-out and zero-limit accounts are ignored, so a
// genuinely empty pool stays a no-available-account failure.
type CapacitySaturatedCandidateSummary struct {
	Found bool
}

func (s *Store) CapacitySaturatedCandidateSummary(apiKeyID int64, exclude map[int64]bool, filter AccountFilter, policy DispatchPolicy) CapacitySaturatedCandidateSummary {
	var summary CapacitySaturatedCandidateSummary
	if s == nil {
		return summary
	}
	filter = s.withUsableEgressFilter(filter)
	maxConcurrency := s.maxConcurrency.Load()
	saturated := 0
	for _, acc := range s.accountSnapshotAccounts() {
		if acc == nil || (exclude != nil && exclude[acc.DBID]) {
			continue
		}
		if !acc.dispatchableForPolicy(policy) {
			continue
		}
		if policy == DispatchPolicyStandard && s.GetLazyMode() && !s.accountLazySelectable(acc) {
			continue
		}
		if s.accountHasBlockingCachedCooldown(acc, policy) {
			continue
		}
		if !s.accountAllowedForAPIKey(acc, apiKeyID) {
			continue
		}
		if filter != nil && !filter(acc) {
			continue
		}
		_, _, _, limit := acc.schedulerSnapshotForPolicy(maxConcurrency, policy)
		if limit <= 0 {
			continue
		}
		// A free slot means selection failed for some other reason.
		if accountOccupiedRequests(acc) < limit {
			return summary
		}
		saturated++
	}
	summary.Found = saturated > 0
	return summary
}

func (s *Store) hasContinuationCandidateWithFilter(key string, apiKeyID int64, exclude map[int64]bool, filter AccountFilter) bool {
	return s.hasContinuationCandidateWithDispatch(key, apiKeyID, exclude, filter, DispatchPolicyStandard)
}

func (s *Store) hasContinuationCandidateWithDispatch(key string, apiKeyID int64, exclude map[int64]bool, filter AccountFilter, policy DispatchPolicy) bool {
	accountID, ok := s.SessionAffinityAccountID(key)
	if !ok || accountID == 0 || (exclude != nil && exclude[accountID]) {
		return false
	}

	s.mu.RLock()
	acc := s.lookupByIDLocked(accountID)
	s.mu.RUnlock()
	if acc == nil || !s.accountAllowedForAPIKey(acc, apiKeyID) {
		return false
	}
	filter = s.withUsableEgressFilter(filter)
	if filter != nil && !filter(acc) {
		return false
	}

	continuationEligible := acc.UsageLimitContinuationEligible()
	sparkEligible := policy == DispatchPolicySpark && acc.SparkDispatchEligible()
	if !acc.IsAvailable() && !continuationEligible && !sparkEligible {
		return false
	}
	if s.accountHasCachedCooldown(acc) {
		continuationEligible = acc.UsageLimitContinuationEligible()
		sparkEligible = policy == DispatchPolicySpark && acc.SparkDispatchEligible()
		if !continuationEligible && !sparkEligible {
			return false
		}
	}

	maxConcurrency := s.maxConcurrency.Load()
	if continuationEligible {
		_, _, limit, _, available := acc.fastSchedulerSnapshotForContinuation(maxConcurrency, time.Now())
		return available && limit > 0
	}
	if sparkEligible {
		_, _, limit, _, available := acc.fastSchedulerSnapshotForSpark(maxConcurrency, time.Now())
		return available && limit > 0
	}
	_, _, limit, _, available := acc.fastSchedulerSnapshot(maxConcurrency, time.Now())
	return available && limit > 0
}

// WaitForSessionAvailableWithFilter waits for an account that satisfies the request-level filter.
func (s *Store) WaitForSessionAvailableWithFilter(ctx context.Context, key string, timeout time.Duration, apiKeyID int64, exclude map[int64]bool, filter AccountFilter) (*Account, string) {
	account, proxyURL, _, _ := s.waitForSessionAvailableWithFilter(ctx, key, timeout, apiKeyID, exclude, filter, false, SelectionOptions{Policy: DispatchPolicyStandard})
	return account, proxyURL
}

// WaitForSessionAvailableWithDispatch 按指定 DispatchPolicy 排队等待满足过滤条件
// 的会话账号，只返回账号与代理地址；需要保留容量溢出借用判定时改用
// WaitForSessionAvailableWithDispatchGuard。
func (s *Store) WaitForSessionAvailableWithDispatch(ctx context.Context, key string, timeout time.Duration, apiKeyID int64, exclude map[int64]bool, filter AccountFilter, policy DispatchPolicy) (*Account, string) {
	account, proxyURL, _, _ := s.waitForSessionAvailableWithFilter(ctx, key, timeout, apiKeyID, exclude, filter, false, SelectionOptions{Policy: policy})
	return account, proxyURL
}

// WaitForSessionAvailableWithDispatchGuard is the binding-aware waiting path.
// It preserves the capacity-spillover decision made by the successful retry.
func (s *Store) WaitForSessionAvailableWithDispatchGuard(ctx context.Context, key string, timeout time.Duration, apiKeyID int64, exclude map[int64]bool, filter AccountFilter, policy DispatchPolicy) (*Account, string, SessionAffinityGuard) {
	account, proxyURL, guard, _ := s.waitForSessionAvailableWithFilter(ctx, key, timeout, apiKeyID, exclude, filter, false, SelectionOptions{Policy: policy})
	return account, proxyURL, guard
}

// WaitForContinuationAvailableWithFilter waits for the account already bound
// to a stateful continuation instead of falling through to another account.
func (s *Store) WaitForContinuationAvailableWithFilter(ctx context.Context, key string, timeout time.Duration, apiKeyID int64, exclude map[int64]bool, filter AccountFilter) (*Account, string) {
	account, proxyURL, _, _ := s.waitForSessionAvailableWithFilter(ctx, key, timeout, apiKeyID, exclude, filter, true, SelectionOptions{Policy: DispatchPolicyStandard})
	return account, proxyURL
}

// WaitForContinuationAvailableWithDispatch 按指定 DispatchPolicy 排队等待续链亲和键
// 绑定的账号可用（preserveBinding=true）：存在绑定时锁定该账号不顺延其他账号，无绑定时
// 沿用底层 Fresh 选号语义。
func (s *Store) WaitForContinuationAvailableWithDispatch(ctx context.Context, key string, timeout time.Duration, apiKeyID int64, exclude map[int64]bool, filter AccountFilter, policy DispatchPolicy) (*Account, string) {
	account, proxyURL, _, _ := s.waitForSessionAvailableWithFilter(ctx, key, timeout, apiKeyID, exclude, filter, true, SelectionOptions{Policy: policy})
	return account, proxyURL
}

// WaitForDispatchAvailable exposes queue admission failures to protocol handlers.
// preserveBinding retains the same account-only semantics as continuation waits.
func (s *Store) WaitForDispatchAvailable(ctx context.Context, key string, timeout time.Duration, apiKeyID int64, exclude map[int64]bool, filter AccountFilter, preserveBinding bool, policy DispatchPolicy, heartbeat ...SchedulerWaitHeartbeat) (*Account, string, SessionAffinityGuard, error) {
	return s.waitForSessionAvailableWithFilter(ctx, key, timeout, apiKeyID, exclude, filter, preserveBinding, SelectionOptions{Policy: policy}, heartbeat...)
}

// waitForSessionAvailableWithFilter 是各会话等待入口的共同底层实现：按 opts 在超时
// 窗口内反复尝试选号并挂到可用性 hub 上等待唤醒，preserveBinding 为 true 时若存在绑定
// 则锁定该账号不顺延其他账号（无绑定时走 Fresh 选号），heartbeat 非空时在等待期间按回调
// 返回的间隔写出心跳。队列准入被拒（如队列已满）时把错误原样上抛，供协议处理器区分过载与无候选。
func (s *Store) waitForSessionAvailableWithFilter(ctx context.Context, key string, timeout time.Duration, apiKeyID int64, exclude map[int64]bool, filter AccountFilter, preserveBinding bool, opts SelectionOptions, heartbeat ...SchedulerWaitHeartbeat) (*Account, string, SessionAffinityGuard, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	policy := opts.Policy
	if timeout <= 0 || ctx.Err() != nil {
		return nil, "", SessionAffinityGuard{}, ctx.Err()
	}
	// 候选探测与选号同口径地看模型级配额门禁；选号本身由 nextForSessionWithFilter 自行
	// 包装，这里传给它的仍是原始 filter，避免同一门禁叠两层。
	candidateFilter := withAntigravityModelQuotaFilter(filter, opts.Model)
	hasCandidate := func() bool {
		return s.HasDispatchCandidate(key, apiKeyID, exclude, candidateFilter, preserveBinding, policy)
	}
	// Indexed/shadow also wait on an empty snapshot: another replica may add
	// an account and notify this process through the durable outbox.
	if s.SchedulerEngine() == "legacy" && !hasCandidate() {
		return nil, "", SessionAffinityGuard{}, nil
	}
	bindingKey := strings.TrimSpace(key)
	boundAccountID := func() int64 {
		if !preserveBinding || bindingKey == "" {
			return 0
		}
		// This is only a wakeup hint. Do not add Redis reads to a blocked
		// continuation: selection still enforces cached owners when no local
		// binding is known, and an unknown hint accepts any notification.
		s.sessionMu.RLock()
		binding, ok := s.sessionBindings[bindingKey]
		s.sessionMu.RUnlock()
		if ok && binding.expiresAt.After(time.Now()) {
			return binding.accountID
		}
		return 0
	}
	hub := s.schedulerAvailabilityHub()
	waiter, err := hub.join(apiKeyID, boundAccountID(), exclude)
	metrics := s.schedulerMetrics
	if err != nil {
		if metrics != nil && errors.Is(err, ErrSchedulerQueueFull) {
			metrics.waitRejected.Add(1)
			if errors.Is(err, ErrSchedulerKeyQueueFull) {
				metrics.waitRejectedPerKey.Add(1)
			}
		}
		return nil, "", SessionAffinityGuard{}, err
	}
	defer hub.finish(waiter, false, true, 0)
	if metrics != nil {
		metrics.waitStarted.Add(1)
		metrics.waiters.Add(1)
		started := time.Now()
		defer func() {
			metrics.waiters.Add(-1)
			metrics.recordWaitDuration(time.Since(started))
		}()
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	expires := time.Now().Add(timeout)
	var heartbeatTimer *time.Timer
	var heartbeatC <-chan time.Time
	defer func() {
		if heartbeatTimer != nil {
			heartbeatTimer.Stop()
		}
	}()
	resetHeartbeat := func() error {
		if len(heartbeat) == 0 || heartbeat[0] == nil {
			return nil
		}
		delay, err := heartbeat[0]()
		if err != nil {
			return err
		}
		if delay <= 0 {
			delay = time.Millisecond
		}
		if heartbeatTimer == nil {
			heartbeatTimer = time.NewTimer(delay)
			heartbeatC = heartbeatTimer.C
		} else {
			heartbeatTimer.Reset(delay)
		}
		return nil
	}
	for {
		// Check both before and after admission. Cancellation must never leak
		// an acquired slot, including when ready and Done fire together.
		if ctx.Err() != nil {
			if metrics != nil {
				metrics.waitCanceled.Add(1)
			}
			return nil, "", SessionAffinityGuard{}, ctx.Err()
		}
		if !time.Now().Before(expires) {
			if metrics != nil {
				metrics.waitTimeouts.Add(1)
			}
			return nil, "", SessionAffinityGuard{}, nil
		}
		var acc *Account
		var proxyURL string
		var guard SessionAffinityGuard
		acc, proxyURL, guard = s.nextForSessionWithFilter(key, apiKeyID, exclude, filter, preserveBinding, opts)
		if acc != nil {
			if ctx.Err() != nil || !time.Now().Before(expires) {
				s.Release(acc)
				if metrics != nil {
					if ctx.Err() != nil {
						metrics.waitCanceled.Add(1)
					} else {
						metrics.waitTimeouts.Add(1)
					}
				}
				return nil, "", SessionAffinityGuard{}, ctx.Err()
			}
			hub.finish(waiter, true, true, 0)
			if metrics != nil {
				metrics.waitGranted.Add(1)
			}
			return acc, proxyURL, guard, nil
		}
		if s.SchedulerEngine() == "legacy" && !hasCandidate() {
			return nil, "", SessionAffinityGuard{}, nil
		}
		hub.finish(waiter, false, false, boundAccountID())
		if heartbeatTimer == nil {
			if err := resetHeartbeat(); err != nil {
				return nil, "", SessionAffinityGuard{}, err
			}
		}
	waitLoop:
		for {
			select {
			case <-heartbeatC:
				if err := resetHeartbeat(); err != nil {
					return nil, "", SessionAffinityGuard{}, err
				}
			case <-waiter.ready:
				if metrics != nil {
					metrics.waitWakeups.Add(1)
				}
				break waitLoop
			case <-ctx.Done():
				if metrics != nil {
					metrics.waitCanceled.Add(1)
				}
				return nil, "", SessionAffinityGuard{}, ctx.Err()
			case <-deadline.C:
				if metrics != nil {
					metrics.waitTimeouts.Add(1)
				}
				return nil, "", SessionAffinityGuard{}, nil
			case <-hub.done:
				return nil, "", SessionAffinityGuard{}, context.Canceled
			}
		}
	}
}

// SetSessionSlotBuffer updates the grace period during which a successfully
// completed request keeps its account slot reserved for the same session.
func (s *Store) SetSessionSlotBuffer(duration time.Duration) {
	if s == nil {
		return
	}
	if duration < 0 {
		duration = 0
	}
	if duration > maxSessionSlotBuffer {
		duration = maxSessionSlotBuffer
	}
	s.sessionSlotBufferNS.Store(int64(duration))
}

func (s *Store) GetSessionSlotBuffer() time.Duration {
	if s == nil {
		return 0
	}
	return time.Duration(s.sessionSlotBufferNS.Load())
}

func (s *Store) SessionSlotBufferEnabled() bool {
	return s != nil && s.sessionSlotBufferEnabled.Load()
}

// SetSessionSlotBufferEnabled hot-updates buffering. Disabling releases all
// reservations immediately without touching live requests.
func (s *Store) SetSessionSlotBufferEnabled(enabled bool) {
	if s == nil {
		return
	}
	s.sessionSlotBufferEnabled.Store(enabled)
	if enabled {
		return
	}

	s.sessionMu.Lock()
	releasedByAccount := make(map[int64]int64, len(s.sessionSlotReservations))
	for accountID, bySession := range s.sessionSlotReservations {
		for _, reservations := range bySession {
			releasedByAccount[accountID] += int64(len(reservations))
		}
	}
	s.sessionSlotReservations = make(map[int64]map[string][]uint64)
	s.sessionMu.Unlock()

	for _, acc := range s.accountSnapshotAccounts() {
		if acc == nil {
			continue
		}
		if count := releasedByAccount[acc.DBID]; count > 0 {
			atomicSubtractFloorZero(&acc.OccupiedRequests, count)
		}
	}
	if len(releasedByAccount) > 0 {
		s.notifySchedulerAvailability()
	}
}

// ReleaseForSession converts one live slot into a short reservation owned by
// sessionKey. ActiveRequests drops immediately while OccupiedRequests stays
// unchanged until the owner reclaims the slot or the reservation expires.
func (s *Store) ReleaseForSession(acc *Account, sessionKey string) {
	if s == nil || acc == nil {
		return
	}
	sessionKey = strings.TrimSpace(sessionKey)
	buffer := s.GetSessionSlotBuffer()
	if sessionKey == "" || !s.SessionSlotBufferEnabled() || buffer <= 0 || s.GetAffinityMode() == AffinityModeOff {
		s.Release(acc)
		return
	}

	s.sessionMu.Lock()
	if !s.SessionSlotBufferEnabled() {
		s.sessionMu.Unlock()
		s.Release(acc)
		return
	}
	if s.sessionSlotReservations == nil {
		s.sessionSlotReservations = make(map[int64]map[string][]uint64)
	}
	s.sessionSlotSequence++
	reservationID := s.sessionSlotSequence
	bySession := s.sessionSlotReservations[acc.DBID]
	if bySession == nil {
		bySession = make(map[string][]uint64)
		s.sessionSlotReservations[acc.DBID] = bySession
	}
	bySession[sessionKey] = append(bySession[sessionKey], reservationID)
	atomicDecrementIfPositive(&acc.ActiveRequests)
	s.sessionMu.Unlock()

	time.AfterFunc(buffer, func() {
		s.expireSessionSlot(acc, sessionKey, reservationID)
	})
}

// ReleaseForSessionWithGuard avoids reserving capacity on a temporary fallback.
// The durable owner remains a different account, so a fallback reservation
// cannot be reclaimed through the normal bound-account path and would only
// suppress usable capacity until the buffer expires.
func (s *Store) ReleaseForSessionWithGuard(acc *Account, sessionKey string, guard SessionAffinityGuard) {
	if guard.PreservesExisting() {
		s.Release(acc)
		return
	}
	s.ReleaseForSession(acc, sessionKey)
}

func (s *Store) expireSessionSlot(acc *Account, sessionKey string, reservationID uint64) {
	if s == nil || acc == nil {
		return
	}
	released := false
	s.sessionMu.Lock()
	if bySession := s.sessionSlotReservations[acc.DBID]; bySession != nil {
		reservations := bySession[sessionKey]
		for i, id := range reservations {
			if id != reservationID {
				continue
			}
			reservations = append(reservations[:i], reservations[i+1:]...)
			released = true
			break
		}
		if len(reservations) == 0 {
			delete(bySession, sessionKey)
		} else {
			bySession[sessionKey] = reservations
		}
		if len(bySession) == 0 {
			delete(s.sessionSlotReservations, acc.DBID)
		}
	}
	s.sessionMu.Unlock()
	if released {
		atomicDecrementIfPositive(&acc.OccupiedRequests)
		s.notifySchedulerAccountAvailability(acc, false)
	}
}

func (s *Store) tryReclaimSessionSlot(acc *Account, sessionKey string, updateSchedulerOnLimit bool) bool {
	if s == nil || accountDispatchBlocked(acc) || strings.TrimSpace(sessionKey) == "" || !s.SessionSlotBufferEnabled() || s.GetSessionSlotBuffer() <= 0 {
		return false
	}
	sessionKey = strings.TrimSpace(sessionKey)

	reclaimed := false
	s.sessionMu.Lock()
	if bySession := s.sessionSlotReservations[acc.DBID]; bySession != nil {
		reservations := bySession[sessionKey]
		if len(reservations) > 0 {
			reservations = reservations[1:]
			if len(reservations) == 0 {
				delete(bySession, sessionKey)
			} else {
				bySession[sessionKey] = reservations
			}
			if len(bySession) == 0 {
				delete(s.sessionSlotReservations, acc.DBID)
			}
			acc.ActiveRequests.Add(1)
			reclaimed = true
		}
	}
	s.sessionMu.Unlock()
	if !reclaimed {
		return false
	}
	if accountDispatchBlocked(acc) {
		if releaseOccupiedAccountSlot(acc) {
			s.notifySchedulerAccountAvailability(acc, false)
		}
		return false
	}
	// 成功返回前复检配额硬门禁：预留槽的判定发生在选号入口，门禁可能在此期间被新的
	// 观测置位。宁可回滚这次回收，也不得把请求交付给已耗尽的账号。唤醒等待者由置位
	// 门禁的那次投影刷新负责，这里不再全局广播，避免每次回收都触发一轮空转重扫。
	if antigravityAccountQuotaBlocked(acc) {
		if releaseOccupiedAccountSlot(acc) {
			s.notifySchedulerAccountAvailability(acc, false)
		}
		return false
	}

	now := time.Now()
	dispatchReservation := acc.reserveDispatchCount(now)
	if !dispatchReservation.Allowed {
		if releaseOccupiedAccountSlot(acc) {
			s.notifySchedulerAccountAvailability(acc, false)
		}
		s.markDispatchCountLimitCooldown(acc, dispatchReservation.ResetAt, updateSchedulerOnLimit)
		return false
	}
	acc.TotalRequests.Add(1)
	acc.LastUsedAt.Store(now.UnixNano())
	if dispatchReservation.HitLimit {
		s.markDispatchCountLimitCooldown(acc, dispatchReservation.ResetAt, updateSchedulerOnLimit)
	}
	return true
}

// Release immediately frees a live slot. Failures, retries and requests
// without a usable affinity key always use this path.
func (s *Store) Release(acc *Account) {
	if acc == nil {
		return
	}
	if releaseOccupiedAccountSlot(acc) {
		s.notifySchedulerAccountAvailability(acc, false)
	}
}

// SetMaxConcurrency 动态更新每账号并发上限
func (s *Store) SetMaxConcurrency(n int) {
	s.maxConcurrency.Store(int64(n))
	// Update existing scheduler's base limit in-place before full rebuild.
	if scheduler := s.getFastScheduler(); scheduler != nil {
		scheduler.SetBaseLimit(int64(n))
	}
	s.recomputeAllAccountSchedulerState()
	s.rebuildFastScheduler()
}

// GetMaxConcurrency 获取当前每账号并发上限
func (s *Store) GetMaxConcurrency() int {
	return int(s.maxConcurrency.Load())
}

// SetMaxRetries 动态更新最大重试次数
func (s *Store) SetMaxRetries(n int) {
	if n < 0 {
		n = 0
	}
	s.maxRetries.Store(int64(n))
}

// GetMaxRetries 获取当前最大重试次数
func (s *Store) GetMaxRetries() int {
	return int(s.maxRetries.Load())
}

func (s *Store) SetMaxRateLimitRetries(n int) {
	if n < 0 {
		n = 0
	}
	s.maxRateLimitRetries.Store(int64(n))
}

func (s *Store) GetMaxRateLimitRetries() int {
	return int(s.maxRateLimitRetries.Load())
}

// normalizeRetryIntervalMS 把重试间隔限制在 0-30000ms(0 = 立即重试)。
func normalizeRetryIntervalMS(ms int) int {
	if ms < 0 {
		return 0
	}
	if ms > 30000 {
		return 30000
	}
	return ms
}

// SetRetryIntervalMS 动态更新重试间隔（毫秒）。
func (s *Store) SetRetryIntervalMS(ms int) {
	if s == nil {
		return
	}
	s.retryIntervalMS.Store(int64(normalizeRetryIntervalMS(ms)))
}

// GetRetryIntervalMS 获取当前重试间隔（毫秒），0 = 立即重试。
func (s *Store) GetRetryIntervalMS() int {
	if s == nil {
		return 0
	}
	return int(s.retryIntervalMS.Load())
}

// SetTransportRetryPolicy 动态更新传输错误重试策略（rotate / sticky）。
func (s *Store) SetTransportRetryPolicy(policy string) {
	if s == nil {
		return
	}
	s.transportRetryPolicy.Store(database.NormalizeTransportRetryPolicy(policy))
}

// GetTransportRetryPolicy 获取传输错误重试策略，缺省 rotate（换号，旧行为）。
func (s *Store) GetTransportRetryPolicy() string {
	if s == nil {
		return "rotate"
	}
	if v, ok := s.transportRetryPolicy.Load().(string); ok && v != "" {
		return v
	}
	return "rotate"
}

// SetContinuousRetryPolicy 热更新上游错误持续重试策略。
func (s *Store) SetContinuousRetryPolicy(policy database.ContinuousRetryPolicy) {
	if s == nil {
		return
	}
	s.continuousRetryPolicy.Store(database.NormalizeContinuousRetryPolicy(policy))
}

// GetContinuousRetryPolicy 返回当前上游错误持续重试策略的值快照。
func (s *Store) GetContinuousRetryPolicy() database.ContinuousRetryPolicy {
	if s == nil {
		return database.DefaultContinuousRetryPolicy()
	}
	if value, ok := s.continuousRetryPolicy.Load().(database.ContinuousRetryPolicy); ok {
		return database.NormalizeContinuousRetryPolicy(value)
	}
	return database.DefaultContinuousRetryPolicy()
}

// SetCodexFingerprintDefaultMode 动态更新新导入账号的默认指纹收敛档位。
func (s *Store) SetCodexFingerprintDefaultMode(mode string) {
	if s == nil {
		return
	}
	s.codexFingerprintDefaultMode.Store(NormalizeCodexFingerprintMode(mode))
}

// GetCodexFingerprintDefaultMode 获取新导入账号的默认指纹收敛档位，缺省 off。
func (s *Store) GetCodexFingerprintDefaultMode() string {
	if s == nil {
		return CodexFingerprintModeOff
	}
	if v, ok := s.codexFingerprintDefaultMode.Load().(string); ok && v != "" {
		return v
	}
	return CodexFingerprintModeOff
}

// GetAllowRemoteMigration 获取是否允许远程迁移
func (s *Store) GetAllowRemoteMigration() bool {
	return s.allowRemoteMigration.Load()
}

// SetAllowRemoteMigration 设置是否允许远程迁移
func (s *Store) SetAllowRemoteMigration(enabled bool) {
	s.allowRemoteMigration.Store(enabled)
}

// SetTestModel 动态更新测试连接模型
func (s *Store) SetTestModel(m string) {
	s.testModel.Store(m)
}

// GetTestModel 获取当前测试连接模型
func (s *Store) GetTestModel() string {
	if v, ok := s.testModel.Load().(string); ok && v != "" {
		return v
	}
	return DefaultTestModel
}

// SetTestContent dynamically updates connection test input text.
func (s *Store) SetTestContent(content string) {
	s.testContent.Store(NormalizeTestContent(content))
}

// GetTestContent returns the input text used by connection tests.
func (s *Store) GetTestContent() string {
	if v, ok := s.testContent.Load().(string); ok && strings.TrimSpace(v) != "" {
		return v
	}
	return DefaultTestContent
}

// SetTestConcurrency 动态更新批量测试并发数
func (s *Store) SetTestConcurrency(n int) {
	s.testConcurrency.Store(int64(n))
}

// GetTestConcurrency 获取当前批量测试并发数
func (s *Store) GetTestConcurrency() int {
	return int(s.testConcurrency.Load())
}

// GetBackgroundRefreshIntervalMinutes 获取后台巡检间隔（分钟）。
func (s *Store) GetBackgroundRefreshIntervalMinutes() int {
	return int(s.GetBackgroundRefreshInterval() / time.Minute)
}

// GetUsageProbeMaxAgeMinutes 获取用量探针最大缓存时长（分钟）。
func (s *Store) GetUsageProbeMaxAgeMinutes() int {
	return int(s.GetUsageProbeMaxAge() / time.Minute)
}

// GetRecoveryProbeIntervalMinutes 获取恢复探测最小间隔（分钟）。
func (s *Store) GetRecoveryProbeIntervalMinutes() int {
	return int(s.GetRecoveryProbeInterval() / time.Minute)
}

// SetModelMapping 动态更新模型映射 JSON
func (s *Store) SetModelMapping(mapping string) {
	s.modelMapping.Store(mapping)
}

// GetModelMapping 获取当前模型映射 JSON
func (s *Store) GetModelMapping() string {
	if v, ok := s.modelMapping.Load().(string); ok && v != "" {
		return v
	}
	return "{}"
}

// SetCodexModelMapping 动态更新 Codex 模型映射 JSON
func (s *Store) SetCodexModelMapping(mapping string) {
	s.codexModelMapping.Store(mapping)
}

// GetCodexModelMapping 获取当前 Codex 模型映射 JSON
func (s *Store) GetCodexModelMapping() string {
	if v, ok := s.codexModelMapping.Load().(string); ok && v != "" {
		return v
	}
	return "{}"
}

// SetPayloadRules 动态更新 Payload 请求体重写规则 JSON
func (s *Store) SetPayloadRules(rules string) {
	s.payloadRules.Store(rules)
}

// GetPayloadRules 获取当前 Payload 请求体重写规则 JSON
func (s *Store) GetPayloadRules() string {
	if v, ok := s.payloadRules.Load().(string); ok && v != "" {
		return v
	}
	return "{}"
}

// SetReasoningEffortModels 动态更新带思考强度的模型别名 JSON 数组。
func (s *Store) SetReasoningEffortModels(value string) {
	s.reasoningEffortModels.Store(value)
}

// GetReasoningEffortModels 获取当前带思考强度的模型别名 JSON 数组。
func (s *Store) GetReasoningEffortModels() string {
	if v, ok := s.reasoningEffortModels.Load().(string); ok && v != "" {
		return v
	}
	return "[]"
}

// GetSchedulerMode 获取当前调度模式
func (s *Store) GetSchedulerMode() string {
	if v, ok := s.schedulerMode.Load().(string); ok && v != "" {
		return v
	}
	return "round_robin"
}

// SetSchedulerMode 设置调度模式并传播到 FastScheduler
func (s *Store) SetSchedulerMode(mode string) {
	switch mode {
	case "round_robin", "remaining_quota", "fill_first", SchedulerModeReset5hFirst:
		// ok
	default:
		mode = "round_robin"
	}
	s.schedulerMode.Store(mode)
	if scheduler := s.getFastScheduler(); scheduler != nil {
		scheduler.SetSchedulerMode(mode)
	}
	s.invalidateRoutingSchedulers()
}

// GetAffinityMode 获取当前 session affinity 模式 (bounded / off / strict)
func (s *Store) GetAffinityMode() string {
	if v, ok := s.affinityMode.Load().(string); ok && v != "" {
		return v
	}
	return AffinityModeBounded
}

// SetAffinityMode 设置 session affinity 模式
func (s *Store) SetAffinityMode(mode string) {
	switch mode {
	case AffinityModeBounded, AffinityModeOff, AffinityModeStrict:
		// ok
	default:
		mode = AffinityModeBounded
	}
	s.affinityMode.Store(mode)
}

// GetSessionAffinitySpread 报告新亲和键是否按 HRW 哈希散列选号(issue #484)。
func (s *Store) GetSessionAffinitySpread() bool {
	if s == nil {
		return false
	}
	return s.affinitySpreadEnabled.Load()
}

// SetSessionAffinitySpread 热更新散列绑定开关。
func (s *Store) SetSessionAffinitySpread(enabled bool) {
	if s == nil {
		return
	}
	s.affinitySpreadEnabled.Store(enabled)
}

// AffinityModeFollow 表示 Grok 会话粘性跟随全局 affinity_mode（不做 Grok 专属覆盖）。
const AffinityModeFollow = "follow"

// GetGrokAffinityMode 返回 Grok 专属会话粘性模式（follow/bounded/off/strict）。
// Grok 的 prompt cache 按账号+前缀,粘性越强缓存复用越好；默认 strict 以减少中途换号导致的缓存失效。
func (s *Store) GetGrokAffinityMode() string {
	if v, ok := s.grokAffinityMode.Load().(string); ok && v != "" {
		return v
	}
	return AffinityModeStrict
}

// grokAffinityModeFromConfig 从 grok_config JSON 解析出 affinity_mode，空/非法回落到 strict。
func grokAffinityModeFromConfig(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return AffinityModeStrict
	}
	var cfg struct {
		AffinityMode string `json:"affinity_mode"`
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return AffinityModeStrict
	}
	mode := strings.TrimSpace(cfg.AffinityMode)
	if mode == "" {
		return AffinityModeStrict
	}
	return mode
}

// 定期探测 Grok 账号状态的默认/边界。间隔太短会持续消耗 free 额度并压上游，故设下限。
const (
	GrokProbeDefaultIntervalMinutes = 30
	GrokProbeMinIntervalMinutes     = 5
)

// grokProbeConfigFromConfig 从 grok_config JSON 解析出定期探测开关与间隔（分钟）。
// 缺省/非法回落到 关闭 + 30 分钟。
func grokProbeConfigFromConfig(raw string) (enabled bool, intervalMin int) {
	intervalMin = GrokProbeDefaultIntervalMinutes
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false, intervalMin
	}
	var cfg struct {
		ProbeEnabled         bool `json:"probe_enabled"`
		ProbeIntervalMinutes int  `json:"probe_interval_minutes"`
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return false, intervalMin
	}
	if cfg.ProbeIntervalMinutes > 0 {
		intervalMin = cfg.ProbeIntervalMinutes
	}
	if intervalMin < GrokProbeMinIntervalMinutes {
		intervalMin = GrokProbeMinIntervalMinutes
	}
	return cfg.ProbeEnabled, intervalMin
}

// GrokMaxRateLimitRetriesUnset 表示 Grok 未配置专属限流重试次数，跟随全局。
const GrokMaxRateLimitRetriesUnset = 0

// grokMaxRateLimitRetriesFromConfig 从 grok_config JSON 解析 Grok 专属限流重试上限。
// 缺省/非法/<0 回落到 0（=跟随全局 max_rate_limit_retries）。
func grokMaxRateLimitRetriesFromConfig(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return GrokMaxRateLimitRetriesUnset
	}
	var cfg struct {
		MaxRateLimitRetries int `json:"max_rate_limit_retries"`
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil || cfg.MaxRateLimitRetries < 0 {
		return GrokMaxRateLimitRetriesUnset
	}
	return cfg.MaxRateLimitRetries
}

// GrokOAuthClientIDUnset 表示系统设置未配 client_id（回落到环境变量/内置默认）。
const GrokOAuthClientIDUnset = ""

// grokOAuthClientIDFromConfig 从 grok_config JSON 解析出 OAuth client_id。
// 缺省/非法/含空白一律视为未配置，由 EffectiveGrokOAuthClientID 继续回落。
func grokOAuthClientIDFromConfig(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return GrokOAuthClientIDUnset
	}
	var cfg struct {
		OAuthClientID string `json:"oauth_client_id"`
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return GrokOAuthClientIDUnset
	}
	return NormalizeGrokOAuthClientID(cfg.OAuthClientID)
}

func (s *Store) SetGrokFollowUpEffortConfig(cfg GrokFollowUpEffortConfig) {
	s.grokFollowUpEffort.Store(NormalizeGrokFollowUpEffortConfig(cfg))
}

func (s *Store) GrokFollowUpEffortConfig() GrokFollowUpEffortConfig {
	if v, ok := s.grokFollowUpEffort.Load().(GrokFollowUpEffortConfig); ok {
		return v
	}
	return DefaultGrokFollowUpEffortConfig()
}

// SetGrokQualityGuardConfig 热更新 Grok 降智检测配置（归一化后存储）。
func (s *Store) SetGrokQualityGuardConfig(cfg GrokQualityGuardConfig) {
	s.grokQualityGuard.Store(NormalizeGrokQualityGuardConfig(cfg))
}

// GrokQualityGuardConfig 返回 Grok 降智检测配置（默认关闭）。
func (s *Store) GrokQualityGuardConfig() GrokQualityGuardConfig {
	if v, ok := s.grokQualityGuard.Load().(GrokQualityGuardConfig); ok {
		return v
	}
	return DefaultGrokQualityGuardConfig()
}

// SetGrokMaxRateLimitRetries 热更新 Grok 专属限流重试上限（<0 视为 0=跟随全局）。
func (s *Store) SetGrokMaxRateLimitRetries(n int) {
	if n < 0 {
		n = GrokMaxRateLimitRetriesUnset
	}
	s.grokMaxRateLimitRetry.Store(int64(n))
}

// GrokMaxRateLimitRetries 返回 Grok 专属限流重试上限（0=跟随全局）。
func (s *Store) GrokMaxRateLimitRetries() int {
	return int(s.grokMaxRateLimitRetry.Load())
}

// SetGrokProbeConfig 热更新定期探测开关与间隔（分钟，钳到下限）。
func (s *Store) SetGrokProbeConfig(enabled bool, intervalMin int) {
	if intervalMin <= 0 {
		intervalMin = GrokProbeDefaultIntervalMinutes
	}
	if intervalMin < GrokProbeMinIntervalMinutes {
		intervalMin = GrokProbeMinIntervalMinutes
	}
	s.grokProbeEnabled.Store(enabled)
	s.grokProbeIntervalMin.Store(int64(intervalMin))
}

// GrokProbeEnabled 返回定期探测是否开启。
func (s *Store) GrokProbeEnabled() bool {
	return s.grokProbeEnabled.Load()
}

// GrokProbeIntervalMinutes 返回定期探测间隔（分钟，最少 GrokProbeMinIntervalMinutes）。
func (s *Store) GrokProbeIntervalMinutes() int {
	v := int(s.grokProbeIntervalMin.Load())
	if v < GrokProbeMinIntervalMinutes {
		return GrokProbeDefaultIntervalMinutes
	}
	return v
}

// EnabledGrokAccounts 返回参与调度（未被手动停用）的 Grok 账号，供定期探测遍历。
func (s *Store) EnabledGrokAccounts() []*Account {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*Account, 0, len(s.accounts))
	for _, a := range s.accounts {
		if a == nil || !a.IsGrokAPI() {
			continue
		}
		if atomic.LoadInt32(&a.DispatchPaused) != 0 || atomic.LoadInt32(&a.IntelligencePaused) != 0 {
			continue
		}
		out = append(out, a)
	}
	return out
}

// SetGrokAffinityMode 设置 Grok 专属会话粘性模式。
func (s *Store) SetGrokAffinityMode(mode string) {
	switch mode {
	case AffinityModeFollow, AffinityModeBounded, AffinityModeOff, AffinityModeStrict:
		// ok
	default:
		mode = AffinityModeStrict
	}
	s.grokAffinityMode.Store(mode)
}

// resolveGrokAffinityOverride 若绑定账号是 Grok 且配置了非 follow 的 Grok 粘性模式，
// 返回该模式；否则返回空字符串（表示不覆盖、沿用全局）。
func (s *Store) resolveGrokAffinityOverride(accountID int64) string {
	mode := s.GetGrokAffinityMode()
	if mode == "" || mode == AffinityModeFollow {
		return ""
	}
	if acc := s.FindByID(accountID); acc != nil && acc.IsGrokAPI() {
		return mode
	}
	return ""
}

type promptFilterConfigState struct {
	Config      promptfilter.Config
	AdvancedRaw string
}

func promptFilterConfigFromSettings(settings *database.SystemSettings) (promptfilter.Config, string) {
	cfg := promptfilter.DefaultConfig()
	advancedRaw := promptfilter.MarshalAdvancedConfig(cfg.Advanced)
	if settings == nil {
		return cfg, advancedRaw
	}
	cfg.Enabled = settings.PromptFilterEnabled
	cfg.Mode = settings.PromptFilterMode
	cfg.Threshold = settings.PromptFilterThreshold
	cfg.StrictThreshold = settings.PromptFilterStrictThreshold
	cfg.StrictTerminalEnabled = settings.PromptFilterStrictTerminalEnabled
	if document, err := promptfilter.ParseAdvancedConfigDocument(settings.PromptFilterAdvancedConfig); err == nil {
		cfg.Advanced = document.Effective
		advancedRaw = document.Raw
	}
	cfg.LogMatches = settings.PromptFilterLogMatches
	cfg.MaxTextLength = settings.PromptFilterMaxTextLength
	cfg.SensitiveWords = settings.PromptFilterSensitiveWords
	if patterns, err := promptfilter.ParseCustomPatterns(settings.PromptFilterCustomPatterns); err == nil {
		cfg.CustomPatterns = patterns
	}
	if disabled, err := promptfilter.ParseDisabledPatterns(settings.PromptFilterDisabledPatterns); err == nil {
		cfg.DisabledPatterns = disabled
	}
	cfg.Review = promptfilter.ReviewConfig{
		Enabled:        settings.PromptFilterReviewEnabled,
		APIKey:         settings.PromptFilterReviewAPIKey,
		BaseURL:        settings.PromptFilterReviewBaseURL,
		Model:          settings.PromptFilterReviewModel,
		TimeoutSeconds: settings.PromptFilterReviewTimeoutSeconds,
		FailClosed:     settings.PromptFilterReviewFailClosed,
		Adapter:        cfg.Advanced.ReviewAdapter,
	}
	return promptfilter.NormalizeConfig(cfg), advancedRaw
}

func (s *Store) SetPromptFilterConfig(cfg promptfilter.Config) {
	normalized := promptfilter.NormalizeConfig(cfg)
	// Persisted custom rules are administrator-controlled input and may come
	// from an older build that accepted invalid or over-broad regexes. Sanitize
	// only when publishing a Store snapshot so request-time NormalizeConfig does
	// not repeatedly compile/audit every rule.
	var quarantined []promptfilter.PatternQuarantine
	normalized.CustomPatterns, quarantined = promptfilter.SanitizeCustomPatterns(normalized.CustomPatterns)
	logPromptFilterPatternQuarantines(quarantined)
	advancedRaw := promptfilter.MarshalAdvancedConfig(normalized.Advanced)
	if current, ok := s.promptFilterConfig.Load().(promptFilterConfigState); ok {
		if merged, err := promptfilter.MarshalAdvancedConfigDocument(current.AdvancedRaw, normalized.Advanced); err == nil {
			advancedRaw = merged
		}
	}
	s.promptFilterConfig.Store(promptFilterConfigState{Config: normalized, AdvancedRaw: advancedRaw})
}

// SetPromptFilterConfigWithAdvancedRaw atomically publishes the normalized
// runtime configuration together with its forward-compatible persisted JSON.
// The caller must persist successfully before invoking this method.
func (s *Store) SetPromptFilterConfigWithAdvancedRaw(cfg promptfilter.Config, raw string) error {
	normalized := promptfilter.NormalizeConfig(cfg)
	var quarantined []promptfilter.PatternQuarantine
	normalized.CustomPatterns, quarantined = promptfilter.SanitizeCustomPatterns(normalized.CustomPatterns)
	logPromptFilterPatternQuarantines(quarantined)
	advancedRaw, err := promptfilter.MarshalAdvancedConfigDocument(raw, normalized.Advanced)
	if err != nil {
		return err
	}
	s.promptFilterConfig.Store(promptFilterConfigState{Config: normalized, AdvancedRaw: advancedRaw})
	return nil
}

func logPromptFilterPatternQuarantines(items []promptfilter.PatternQuarantine) {
	for _, item := range items {
		log.Printf("prompt filter: custom rule quarantined index=%d name=%q code=%s message=%s", item.Index, item.Name, item.Code, item.Message)
	}
}

func (s *Store) GetPromptFilterConfig() promptfilter.Config {
	if state, ok := s.promptFilterConfig.Load().(promptFilterConfigState); ok {
		return promptfilter.NormalizeConfig(state.Config)
	}
	return promptfilter.DefaultConfig()
}

// GetPromptFilterConfigSnapshot returns the immutable, already-normalized
// runtime snapshot published by SetPromptFilterConfig. Request hot paths may
// read it without rebuilding maps and slices, but callers must never mutate
// nested maps or slices on the returned value. Administrative edit paths must
// continue to use GetPromptFilterConfig, which returns an independent copy.
func (s *Store) GetPromptFilterConfigSnapshot() promptfilter.Config {
	if state, ok := s.promptFilterConfig.Load().(promptFilterConfigState); ok {
		return state.Config
	}
	return promptfilter.DefaultConfig()
}

// GetPromptFilterAdvancedConfig returns the JSON document exposed through the
// settings API. It contains normalized known fields and retains unknown fields
// loaded from or accepted into persistent settings.
func (s *Store) GetPromptFilterAdvancedConfig() string {
	if state, ok := s.promptFilterConfig.Load().(promptFilterConfigState); ok && strings.TrimSpace(state.AdvancedRaw) != "" {
		return state.AdvancedRaw
	}
	return promptfilter.MarshalAdvancedConfig(s.GetPromptFilterConfig().Advanced)
}

// SetIgnoreUsageLimitStatus updates the global default and immediately
// recomputes accounts that inherit it. Existing explicit cooldowns are kept
// until a real Responses success confirms recovery.
func (s *Store) SetIgnoreUsageLimitStatus(enabled bool) {
	if s == nil {
		return
	}
	s.ignoreUsageLimitStatus.Store(enabled)
	for _, acc := range s.accountSnapshotAccounts() {
		acc.mu.Lock()
		acc.recomputeEffectiveIgnoreUsageLimitStatus(enabled)
		acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
		acc.mu.Unlock()
		s.fastSchedulerUpdate(acc)
	}
}

func (s *Store) IgnoreUsageLimitStatus() bool {
	return s != nil && s.ignoreUsageLimitStatus.Load()
}

func (s *Store) SetGlobalAutoPauseThresholds(t5h, t7d float64) {
	s.mu.Lock()
	s.globalAutoPause5hThreshold = normalizeQuotaAutoPauseThreshold(t5h)
	s.globalAutoPause7dThreshold = normalizeQuotaAutoPauseThreshold(t7d)
	s.mu.Unlock()
	s.recomputeAllEffectiveAutoPause()
}

func (s *Store) GetGlobalAutoPause5hThreshold() float64 {
	s.mu.RLock()
	v := s.globalAutoPause5hThreshold
	s.mu.RUnlock()
	return v
}

func (s *Store) GetGlobalAutoPause7dThreshold() float64 {
	s.mu.RLock()
	v := s.globalAutoPause7dThreshold
	s.mu.RUnlock()
	return v
}

func (s *Store) SetAutoPause5hGuardBandPercent(value float64) {
	s.mu.Lock()
	s.autoPause5hGuardBandPercent = normalizeAutoPause5hGuardBandPercent(value)
	s.mu.Unlock()
	s.recomputeAllEffectiveAutoPause()
}

func (s *Store) GetAutoPause5hGuardBandPercent() float64 {
	s.mu.RLock()
	v := s.autoPause5hGuardBandPercent
	s.mu.RUnlock()
	return v
}

func (s *Store) SetAutoPause5hGuardConcurrency(value int) {
	s.mu.Lock()
	s.autoPause5hGuardConcurrency = normalizeAutoPause5hGuardConcurrency(value)
	s.mu.Unlock()
	s.recomputeAllEffectiveAutoPause()
}

func (s *Store) GetAutoPause5hGuardConcurrency() int {
	s.mu.RLock()
	v := s.autoPause5hGuardConcurrency
	s.mu.RUnlock()
	return v
}

func (s *Store) SetSmartPacingEnabled(value bool) {
	s.mu.Lock()
	s.smartPacingEnabled = value
	s.mu.Unlock()
	s.recomputeAllEffectiveAutoPause()
}

func (s *Store) GetSmartPacingEnabled() bool {
	s.mu.RLock()
	v := s.smartPacingEnabled
	s.mu.RUnlock()
	return v
}

func (s *Store) SetSmartPacingMinConcurrency(value int) {
	s.mu.Lock()
	s.smartPacingMinConcurrency = normalizeSmartPacingMinConcurrency(value)
	s.mu.Unlock()
	s.recomputeAllEffectiveAutoPause()
}

func (s *Store) GetSmartPacingMinConcurrency() int {
	s.mu.RLock()
	v := s.smartPacingMinConcurrency
	s.mu.RUnlock()
	if v < 1 {
		v = defaultSmartPacingMinConcurrency
	}
	return v
}

func (s *Store) SetSmartPacingWindows(value string) {
	s.mu.Lock()
	s.smartPacingWindows = normalizeSmartPacingWindows(value)
	s.mu.Unlock()
	s.recomputeAllEffectiveAutoPause()
}

func (s *Store) GetSmartPacingWindows() string {
	s.mu.RLock()
	v := s.smartPacingWindows
	s.mu.RUnlock()
	if v == "" {
		return "5h,7d"
	}
	return v
}

func (s *Store) SetGroupAutoPauseThresholds(groupID int64, t5h, t7d float64) {
	s.groupAutoPauseThresholds.Store(groupID, [2]float64{
		normalizeQuotaAutoPauseThreshold(t5h),
		normalizeQuotaAutoPauseThreshold(t7d),
	})
	s.recomputeAllEffectiveAutoPause()
}

func (s *Store) DeleteGroupAutoPauseThresholds(groupID int64) {
	s.groupAutoPauseThresholds.Delete(groupID)
}

// SetGroupName 记录/更新组 ID→名映射（组创建或改名时调用）。
func (s *Store) SetGroupName(groupID int64, name string) {
	if s == nil || groupID <= 0 {
		return
	}
	s.groupNames.Store(groupID, strings.TrimSpace(name))
}

// DeleteGroupName 移除组 ID→名映射（组删除时调用）。
func (s *Store) DeleteGroupName(groupID int64) {
	if s == nil {
		return
	}
	s.groupNames.Delete(groupID)
}

// ResolveGroupNames 把组 ID 列表解析为组名列表；缺失（未加载/已删除）的项跳过。
func (s *Store) ResolveGroupNames(groupIDs []int64) []string {
	if s == nil || len(groupIDs) == 0 {
		return nil
	}
	names := make([]string, 0, len(groupIDs))
	for _, id := range groupIDs {
		if v, ok := s.groupNames.Load(id); ok {
			if name, _ := v.(string); name != "" {
				names = append(names, name)
			}
		}
	}
	return names
}

func (s *Store) GetGroupAutoPauseThresholds(groupID int64) (float64, float64) {
	return s.getGroupAutoPauseThresholds(groupID)
}

func (s *Store) getGroupAutoPauseThresholds(groupID int64) (float64, float64) {
	if v, ok := s.groupAutoPauseThresholds.Load(groupID); ok {
		t := v.([2]float64)
		return t[0], t[1]
	}
	return 0, 0
}

// SetGroupBaseConcurrencyOverride updates a group's inherited per-account base
// concurrency. A nil value clears the group override and falls back to other
// memberships or the global setting.
func (s *Store) SetGroupBaseConcurrencyOverride(groupID int64, value *int64) {
	if s == nil || groupID <= 0 {
		return
	}
	if value == nil {
		s.groupBaseConcurrencyOverrides.Delete(groupID)
	} else {
		s.groupBaseConcurrencyOverrides.Store(groupID, *value)
	}
	s.recomputeAllGroupBaseConcurrency()
}

func (s *Store) DeleteGroupBaseConcurrencyOverride(groupID int64) {
	s.SetGroupBaseConcurrencyOverride(groupID, nil)
}

// SetGroupProxyURLs 热更新组级代理列表;空列表(或全为空串)清除该组设置。
// 改动即时生效:代理解析按请求进行,存量粘性会话由 affinityProxyStillValid
// 在下次复用时判失效并重绑(issue #479)。
func (s *Store) SetGroupProxyURLs(groupID int64, urls []string) {
	if s == nil || groupID <= 0 {
		return
	}
	cleaned := make([]string, 0, len(urls))
	for _, u := range urls {
		if u = strings.TrimSpace(u); u != "" {
			cleaned = append(cleaned, u)
		}
	}
	if len(cleaned) == 0 {
		s.groupProxyURLs.Delete(groupID)
		return
	}
	s.groupProxyURLs.Store(groupID, cleaned)
}

func (s *Store) DeleteGroupProxyURLs(groupID int64) {
	if s == nil || groupID <= 0 {
		return
	}
	s.groupProxyURLs.Delete(groupID)
}

func (s *Store) getGroupProxyURLs(groupID int64) []string {
	if s == nil || groupID <= 0 {
		return nil
	}
	value, ok := s.groupProxyURLs.Load(groupID)
	if !ok {
		return nil
	}
	urls, _ := value.([]string)
	return urls
}

func (s *Store) GetGroupBaseConcurrencyOverride(groupID int64) (int64, bool) {
	return s.getGroupBaseConcurrencyOverride(groupID)
}

func (s *Store) getGroupBaseConcurrencyOverride(groupID int64) (int64, bool) {
	if s == nil || groupID <= 0 {
		return 0, false
	}
	value, ok := s.groupBaseConcurrencyOverrides.Load(groupID)
	if !ok {
		return 0, false
	}
	return value.(int64), true
}

func (s *Store) recomputeAllGroupBaseConcurrency() {
	if s == nil {
		return
	}
	baseLimit := s.maxConcurrency.Load()
	for _, acc := range s.accountSnapshotAccounts() {
		if acc == nil {
			continue
		}
		acc.mu.Lock()
		acc.recomputeEffectiveGroupBaseConcurrency(s)
		acc.recomputeSchedulerLocked(baseLimit)
		acc.mu.Unlock()
		s.fastSchedulerUpdate(acc)
	}
}

func (s *Store) recomputeAllEffectiveAutoPause() {
	for _, acc := range s.accountSnapshotAccounts() {
		acc.mu.Lock()
		acc.recomputeEffectiveAutoPause(s)
		acc.mu.Unlock()
	}
}

// AddAccount 热加载新账号到内存池（前端添加后即刻生效）
func (s *Store) AddAccount(acc *Account) {
	s.AddAccounts([]*Account{acc})
}

// AddAccounts 批量把账号加入内存池。全局写锁只取一次，DBID 索引增量插入，
// 调度器桶也只在最后合并处理一次——批量导入几千个账号时，逐条 AddAccount
// 会让每一条都付出 O(号池大小) 的索引重建 + 整桶重排，把这把所有请求都要用
// 的全局锁占满，表现为导入期间整个网关卡住。
func (s *Store) AddAccounts(accounts []*Account) {
	if s == nil || len(accounts) == 0 {
		return
	}

	s.accountMutationMu.Lock()
	defer s.accountMutationMu.Unlock()

	now := time.Now().UnixNano()
	added := make([]*Account, 0, len(accounts))
	ignoreUsageLimit := s.IgnoreUsageLimitStatus()
	maxConcurrency := s.maxConcurrency.Load()
	for _, acc := range accounts {
		if acc == nil {
			continue
		}
		// 记录加入时间（用于过期清理）
		if acc.AddedAt.Load() == 0 {
			acc.AddedAt.Store(now)
		}
		acc.mu.Lock()
		acc.grokRuntimeSink = s
		acc.codexPlanModels = &s.codexPlanModels
		acc.recomputeEffectiveIgnoreUsageLimitStatus(ignoreUsageLimit)
		acc.recomputeEffectiveGroupBaseConcurrency(s)
		acc.recomputeSchedulerLocked(maxConcurrency)
		acc.mu.Unlock()
		added = append(added, acc)
	}
	if len(added) == 0 {
		return
	}

	s.mu.Lock()
	s.accounts = append(s.accounts, added...)
	if s.accountsByID == nil {
		s.rebuildAccountIndex()
	} else {
		for _, acc := range added {
			s.accountsByID[acc.DBID] = acc
		}
	}
	s.publishAccountSnapshot(s.accounts)
	s.mu.Unlock()

	if scheduler := s.getFastScheduler(); scheduler != nil {
		scheduler.UpdateMany(added)
	}
	s.invalidateRoutingSchedulers()
	s.notifySchedulerAvailability()
}

// RemoveAccount 从内存池移除账号
func (s *Store) RemoveAccount(dbID int64) {
	s.accountMutationMu.Lock()
	defer s.accountMutationMu.Unlock()

	removed := false
	s.mu.Lock()
	for i, acc := range s.accounts {
		if acc.DBID == dbID {
			s.accounts = append(s.accounts[:i], s.accounts[i+1:]...)
			s.rebuildAccountIndex()
			s.publishAccountSnapshot(s.accounts)
			removed = true
			break
		}
	}
	s.mu.Unlock()
	if !removed {
		return
	}

	s.fastSchedulerRemove(dbID)
	s.invalidateRoutingSchedulers()
	// 清理 RefreshScheduler 中可能残留的任务
	if scheduler := s.GetRefreshScheduler(); scheduler != nil {
		scheduler.CancelTask(dbID)
	}
}

// FindByID 通过数据库 ID 查找运行时账号
func (s *Store) FindByID(dbID int64) *Account {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lookupByIDLocked(dbID)
}

// lookupByIDLocked 通过索引 O(1) 查找账号；索引缺失时回退到线性扫描。
// 调用方必须持有 s.mu(读或写锁)。
func (s *Store) lookupByIDLocked(dbID int64) *Account {
	if s.accountsByID != nil {
		return s.accountsByID[dbID]
	}
	for _, acc := range s.accounts {
		if acc.DBID == dbID {
			return acc
		}
	}
	return nil
}

// rebuildAccountIndex 根据当前 s.accounts 重建 DBID 索引。
// 调用方必须持有 s.mu 写锁；在任何修改 s.accounts 的地方调用以保持同步。
func (s *Store) rebuildAccountIndex() {
	idx := make(map[int64]*Account, len(s.accounts))
	for _, acc := range s.accounts {
		if acc != nil {
			idx[acc.DBID] = acc
		}
	}
	s.accountsByID = idx
}

// ApplyAccountSchedulerOverrides 更新运行时账号的调度 override 并立即重算。
func (s *Store) ApplyAccountSchedulerOverrides(dbID int64, scoreBiasOverride, baseConcurrencyOverride *int64, skipWarmTier *bool) bool {
	acc := s.FindByID(dbID)
	if acc == nil {
		return false
	}

	acc.mu.Lock()
	acc.ScoreBiasOverride = cloneInt64Ptr(scoreBiasOverride)
	acc.BaseConcurrencyOverride = cloneInt64Ptr(baseConcurrencyOverride)
	if skipWarmTier != nil {
		acc.SkipWarmTier = *skipWarmTier
	}
	acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
	acc.mu.Unlock()
	s.invalidateRoutingSchedulers()
	s.fastSchedulerUpdate(acc)
	return true
}

func (s *Store) ApplyAccountSchedulerOverridePatch(dbID int64, scoreBiasSet bool, scoreBiasOverride *int64, baseConcurrencySet bool, baseConcurrencyOverride *int64, skipWarmTier *bool) bool {
	acc := s.FindByID(dbID)
	if acc == nil {
		return false
	}

	acc.mu.Lock()
	if scoreBiasSet {
		acc.ScoreBiasOverride = cloneInt64Ptr(scoreBiasOverride)
	}
	if baseConcurrencySet {
		acc.BaseConcurrencyOverride = cloneInt64Ptr(baseConcurrencyOverride)
	}
	if skipWarmTier != nil {
		acc.SkipWarmTier = *skipWarmTier
	}
	acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
	acc.mu.Unlock()
	s.invalidateRoutingSchedulers()
	s.fastSchedulerUpdate(acc)
	return true
}

func (s *Store) ApplyAccountAllowedAPIKeys(dbID int64, allowedAPIKeyIDs []int64) bool {
	acc := s.FindByID(dbID)
	if acc == nil {
		return false
	}

	acc.mu.Lock()
	acc.setAllowedAPIKeyIDsLocked(allowedAPIKeyIDs)
	acc.mu.Unlock()
	s.invalidateRoutingSchedulers()
	s.fastSchedulerUpdate(acc)
	return true
}

// ApplyAccountIgnoreUsageLimitStatus updates a nullable account override.
// override=nil means follow the global setting.
func (s *Store) ApplyAccountIgnoreUsageLimitStatus(dbID int64, override *bool) bool {
	acc := s.FindByID(dbID)
	if acc == nil {
		return false
	}

	acc.mu.Lock()
	if override == nil {
		acc.IgnoreUsageLimitStatusOverride = nil
	} else {
		value := *override
		acc.IgnoreUsageLimitStatusOverride = &value
	}
	acc.recomputeEffectiveIgnoreUsageLimitStatus(s.IgnoreUsageLimitStatus())
	acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
	acc.mu.Unlock()
	s.fastSchedulerUpdate(acc)
	return true
}

func (s *Store) ApplyAccountQuotaAutoPauseConfig(dbID int64, threshold5h, threshold7d *float64, disabled5h, disabled7d *bool) bool {
	acc := s.FindByID(dbID)
	if acc == nil {
		return false
	}

	acc.mu.Lock()
	if threshold5h != nil {
		acc.AutoPause5hThreshold = normalizeQuotaAutoPauseThreshold(*threshold5h)
	}
	if threshold7d != nil {
		acc.AutoPause7dThreshold = normalizeQuotaAutoPauseThreshold(*threshold7d)
	}
	if disabled5h != nil {
		acc.AutoPause5hDisabled = *disabled5h
	}
	if disabled7d != nil {
		acc.AutoPause7dDisabled = *disabled7d
	}
	acc.recomputeEffectiveAutoPause(s)
	acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
	acc.mu.Unlock()
	s.fastSchedulerUpdate(acc)
	return true
}

// ApplyAccountKeepConcurrencyOnDegrade 切换账号「降级不降并发」并立即重算上限。
func (s *Store) ApplyAccountKeepConcurrencyOnDegrade(dbID int64, enabled bool) bool {
	acc := s.FindByID(dbID)
	if acc == nil {
		return false
	}

	acc.mu.Lock()
	acc.KeepConcurrencyOnDegrade = enabled
	acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
	acc.mu.Unlock()
	s.fastSchedulerUpdate(acc)
	return true
}

func (s *Store) ApplyAccountDispatchCountLimit(dbID int64, limit *int64) bool {
	acc := s.FindByID(dbID)
	if acc == nil {
		return false
	}
	if limit == nil {
		acc.SetDispatchCountLimit(0)
	} else {
		acc.SetDispatchCountLimit(*limit)
	}
	s.fastSchedulerUpdate(acc)
	return true
}

func (s *Store) ApplyAccountTags(dbID int64, tags []string) bool {
	acc := s.FindByID(dbID)
	if acc == nil {
		return false
	}
	acc.mu.Lock()
	acc.Tags = cloneStringSlice(tags)
	acc.mu.Unlock()
	return true
}

func (s *Store) ApplyAccountGroups(dbID int64, groupIDs []int64) bool {
	acc := s.FindByID(dbID)
	if acc == nil {
		return false
	}
	acc.mu.Lock()
	acc.GroupIDs = cloneInt64Slice(groupIDs)
	acc.recomputeEffectiveGroupBaseConcurrency(s)
	acc.recomputeEffectiveAutoPause(s)
	acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
	acc.mu.Unlock()
	s.invalidateRoutingSchedulers()
	s.fastSchedulerUpdate(acc)
	return true
}

// UpdateAccountCredit 更新账号信用设置
// 传入 nil 表示不修改该字段。
func (s *Store) UpdateAccountCredit(dbID int64, creditEnabled, creditSkipUsageWindow *bool) error {
	acc := s.FindByID(dbID)
	if acc == nil {
		return fmt.Errorf("账号 %d 不存在", dbID)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.db.UpdateAccountCredit(ctx, dbID, creditEnabled, creditSkipUsageWindow); err != nil {
		return err
	}
	acc.mu.Lock()
	if creditEnabled != nil {
		acc.CreditEnabled = *creditEnabled
	}
	if creditSkipUsageWindow != nil {
		acc.CreditSkipUsageWindow = *creditSkipUsageWindow
	}
	acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
	acc.mu.Unlock()
	s.fastSchedulerUpdate(acc)
	return nil
}

func (s *Store) ApplyAccountGroupMemberships(memberships map[int64][]int64) {
	for _, acc := range s.accountSnapshotAccounts() {
		acc.mu.Lock()
		acc.GroupIDs = cloneInt64Slice(memberships[acc.DBID])
		acc.recomputeEffectiveGroupBaseConcurrency(s)
		acc.recomputeEffectiveAutoPause(s)
		acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
		acc.mu.Unlock()
		s.fastSchedulerUpdate(acc)
	}
	s.invalidateRoutingSchedulers()
}

func (s *Store) SetAPIKeyAllowedGroups(apiKeyID int64, groupIDs []int64) {
	if apiKeyID <= 0 {
		return
	}
	normalized := normalizeAllowedGroupIDs(groupIDs)
	s.apiKeyGroupsMu.Lock()
	if s.apiKeyAllowedGroups == nil {
		s.apiKeyAllowedGroups = make(map[int64][]int64)
	}
	if s.apiKeyAllowedGroupSets == nil {
		s.apiKeyAllowedGroupSets = make(map[int64]map[int64]struct{})
	}
	if int64SliceEqual(s.apiKeyAllowedGroups[apiKeyID], normalized) {
		s.apiKeyGroupsMu.Unlock()
		return
	}
	if len(normalized) == 0 {
		delete(s.apiKeyAllowedGroups, apiKeyID)
		delete(s.apiKeyAllowedGroupSets, apiKeyID)
	} else {
		s.apiKeyAllowedGroups[apiKeyID] = cloneInt64Slice(normalized)
		s.apiKeyAllowedGroupSets[apiKeyID] = int64Set(normalized)
	}
	s.apiKeyGroupsMu.Unlock()
	s.rebuildFastScheduler()
}

// SetAPIKeyNoAffinityGroups 设置未携带下游亲和头时可使用的分流组。
// 这些组会加入 API Key 的账号授权并集；具体请求仍由 proxy 层按亲和头是否存在精确选池。
func (s *Store) SetAPIKeyNoAffinityGroups(apiKeyID int64, groupIDs []int64) {
	if apiKeyID <= 0 {
		return
	}
	normalized := normalizeAllowedGroupIDs(groupIDs)
	s.apiKeyGroupsMu.Lock()
	if s.apiKeyNoAffinityGroups == nil {
		s.apiKeyNoAffinityGroups = make(map[int64][]int64)
	}
	if s.apiKeyNoAffinityGroupSets == nil {
		s.apiKeyNoAffinityGroupSets = make(map[int64]map[int64]struct{})
	}
	if int64SliceEqual(s.apiKeyNoAffinityGroups[apiKeyID], normalized) {
		s.apiKeyGroupsMu.Unlock()
		return
	}
	if len(normalized) == 0 {
		delete(s.apiKeyNoAffinityGroups, apiKeyID)
		delete(s.apiKeyNoAffinityGroupSets, apiKeyID)
	} else {
		s.apiKeyNoAffinityGroups[apiKeyID] = cloneInt64Slice(normalized)
		s.apiKeyNoAffinityGroupSets[apiKeyID] = int64Set(normalized)
	}
	s.apiKeyGroupsMu.Unlock()
	s.rebuildFastScheduler()
}

// SetAPIKeyAllowedPlans 设置某 API Key 的账号套餐白名单。plans 归一(小写、去空白、去重)
// 后落入内存集合;为空表示不限套餐。仅当集合真正变化时才重建调度器,以免鉴权热路径
// 每次请求都触发重建。
func (s *Store) SetAPIKeyAllowedPlans(apiKeyID int64, plans []string) {
	if apiKeyID <= 0 {
		return
	}
	normalized := normalizeAllowedPlans(plans)
	s.apiKeyGroupsMu.Lock()
	if s.apiKeyAllowedPlans == nil {
		s.apiKeyAllowedPlans = make(map[int64][]string)
	}
	if s.apiKeyAllowedPlanSets == nil {
		s.apiKeyAllowedPlanSets = make(map[int64]map[string]struct{})
	}
	if stringSliceEqual(s.apiKeyAllowedPlans[apiKeyID], normalized) {
		s.apiKeyGroupsMu.Unlock()
		return
	}
	if len(normalized) == 0 {
		delete(s.apiKeyAllowedPlans, apiKeyID)
		delete(s.apiKeyAllowedPlanSets, apiKeyID)
	} else {
		s.apiKeyAllowedPlans[apiKeyID] = append([]string(nil), normalized...)
		s.apiKeyAllowedPlanSets[apiKeyID] = stringSet(normalized)
	}
	s.apiKeyGroupsMu.Unlock()
	s.rebuildFastScheduler()
}

func (s *Store) GetAPIKeyAllowedGroups(apiKeyID int64) []int64 {
	if apiKeyID <= 0 {
		return nil
	}
	s.apiKeyGroupsMu.RLock()
	defer s.apiKeyGroupsMu.RUnlock()
	return cloneInt64Slice(s.apiKeyAllowedGroups[apiKeyID])
}

// SetAPIKeyUpstreamChannel 设置某 API Key 的上游渠道限定（codex/grok/antigravity/claude/kiro/opencode，空=不限）。
// 仅在取值真正变化时重建调度器。
func (s *Store) SetAPIKeyUpstreamChannel(apiKeyID int64, channel string) {
	if apiKeyID <= 0 {
		return
	}
	channel = strings.ToLower(strings.TrimSpace(channel))
	if !database.IsValidUpstreamChannel(channel) {
		channel = ""
	}
	s.apiKeyGroupsMu.Lock()
	if s.apiKeyUpstreamChannels == nil {
		s.apiKeyUpstreamChannels = make(map[int64]string)
	}
	if s.apiKeyUpstreamChannels[apiKeyID] == channel {
		s.apiKeyGroupsMu.Unlock()
		return
	}
	if channel == "" {
		delete(s.apiKeyUpstreamChannels, apiKeyID)
	} else {
		s.apiKeyUpstreamChannels[apiKeyID] = channel
	}
	s.apiKeyGroupsMu.Unlock()
	s.rebuildFastScheduler()
}

// APIKeyUpstreamChannel 返回某 API Key 的上游渠道限定（空=不限）。
func (s *Store) APIKeyUpstreamChannel(apiKeyID int64) string {
	if s == nil || apiKeyID <= 0 {
		return ""
	}
	s.apiKeyGroupsMu.RLock()
	defer s.apiKeyGroupsMu.RUnlock()
	return s.apiKeyUpstreamChannels[apiKeyID]
}

func (s *Store) LoadAPIKeyAllowedGroups(ctx context.Context) error {
	if s == nil || s.db == nil {
		return nil
	}
	keys, err := s.db.ListAPIKeys(ctx)
	if err != nil {
		return err
	}
	s.apiKeyGroupsMu.Lock()
	s.apiKeyAllowedGroups = make(map[int64][]int64, len(keys))
	s.apiKeyAllowedGroupSets = make(map[int64]map[int64]struct{}, len(keys))
	s.apiKeyNoAffinityGroups = make(map[int64][]int64, len(keys))
	s.apiKeyNoAffinityGroupSets = make(map[int64]map[int64]struct{}, len(keys))
	s.apiKeyAllowedPlans = make(map[int64][]string, len(keys))
	s.apiKeyAllowedPlanSets = make(map[int64]map[string]struct{}, len(keys))
	s.apiKeyUpstreamChannels = make(map[int64]string, len(keys))
	for _, key := range keys {
		normalized := normalizeAllowedGroupIDs(key.AllowedGroupIDs)
		if len(normalized) > 0 {
			s.apiKeyAllowedGroups[key.ID] = cloneInt64Slice(normalized)
			s.apiKeyAllowedGroupSets[key.ID] = int64Set(normalized)
		}
		noAffinityGroups := normalizeAllowedGroupIDs(key.Limits.NoAffinityGroupIDs)
		if len(noAffinityGroups) > 0 {
			s.apiKeyNoAffinityGroups[key.ID] = cloneInt64Slice(noAffinityGroups)
			s.apiKeyNoAffinityGroupSets[key.ID] = int64Set(noAffinityGroups)
		}
		plans := normalizeAllowedPlans(key.Limits.PlanAllow)
		if len(plans) > 0 {
			s.apiKeyAllowedPlans[key.ID] = append([]string(nil), plans...)
			s.apiKeyAllowedPlanSets[key.ID] = stringSet(plans)
		}
		if channel := key.Limits.ResolveUpstreamChannel(); channel != "" {
			s.apiKeyUpstreamChannels[key.ID] = channel
		}
	}
	s.apiKeyGroupsMu.Unlock()
	s.rebuildFastScheduler()
	return nil
}

// APIKeyAllowsAccount 判断某 API Key 是否允许调度到该账号。分组白名单与套餐白名单
// 各自非空时都必须命中(AND 语义);任一为空表示该维度不限。
func (s *Store) APIKeyAllowsAccount(apiKeyID int64, acc *Account) bool {
	if s == nil || apiKeyID <= 0 || acc == nil {
		return true
	}
	s.apiKeyGroupsMu.RLock()
	allowedGroups := s.apiKeyAllowedGroupSets[apiKeyID]
	noAffinityGroups := s.apiKeyNoAffinityGroupSets[apiKeyID]
	allowedPlans := s.apiKeyAllowedPlanSets[apiKeyID]
	channel := s.apiKeyUpstreamChannels[apiKeyID]
	s.apiKeyGroupsMu.RUnlock()
	return apiKeyAllowsAccountConstraints(acc, allowedGroups, noAffinityGroups, allowedPlans, channel)
}

// APIKeyRowAllowsAccount evaluates the current database row without relying on
// asynchronously refreshed scheduler caches.
func APIKeyRowAllowsAccount(row *database.APIKeyRow, acc *Account) bool {
	if row == nil || acc == nil || row.ID <= 0 || !acc.AllowsAPIKey(row.ID) {
		return false
	}
	groups := int64Set(normalizeAllowedGroupIDs(row.AllowedGroupIDs))
	noAffinity := int64Set(normalizeAllowedGroupIDs(row.Limits.NoAffinityGroupIDs))
	plans := make(map[string]struct{})
	for _, plan := range normalizeAllowedPlans(row.Limits.PlanAllow) {
		plans[plan] = struct{}{}
	}
	return apiKeyAllowsAccountConstraints(acc, groups, noAffinity, plans, row.Limits.ResolveUpstreamChannel())
}

func apiKeyAllowsAccountConstraints(acc *Account, allowedGroups, noAffinityGroups map[int64]struct{}, allowedPlans map[string]struct{}, channel string) bool {
	// 渠道限定是硬门：grok 渠道只允许 Grok 账号，codex 渠道排除 Grok 账号。
	switch channel {
	case database.UpstreamChannelGrok:
		if !acc.IsGrokAPI() {
			return false
		}
	case database.UpstreamChannelCodex:
		if acc.IsGrokAPI() || acc.IsAntigravityAPI() || acc.IsClaudeOAuth() || acc.IsKiro() || acc.IsOpenCode() {
			return false
		}
	case database.UpstreamChannelAntigravity:
		if !acc.IsAntigravityAPI() {
			return false
		}
	case database.UpstreamChannelClaude:
		if !acc.IsClaudeOAuth() {
			return false
		}
	case database.UpstreamChannelKiro:
		if !acc.IsKiro() {
			return false
		}
	case database.UpstreamChannelOpenCode:
		if !acc.IsOpenCode() {
			return false
		}
	}
	if len(allowedGroups) == 0 && len(allowedPlans) == 0 {
		return true
	}
	acc.mu.RLock()
	defer acc.mu.RUnlock()
	if len(allowedPlans) > 0 {
		plan := lowerTrimPlan(acc.PlanType)
		// Grok OAuth archive/JWT labels are not authorization facts. A plan
		// whitelist is fail-closed unless /user returned an explicit fresh tier.
		if acc.isGrokAPILocked() {
			if strings.TrimSpace(acc.APIKey) != "" {
				plan = "api"
			} else if acc.GrokLivePlanKnown && acc.GrokFactsGeneration == acc.CredentialGeneration &&
				!acc.GrokLivePlanExpiresAt.IsZero() && time.Now().Before(acc.GrokLivePlanExpiresAt) {
				plan = CanonicalGrokLivePlanFilter(acc.GrokLivePlan)
			} else {
				return false
			}
		}
		// Antigravity plan_type is Google's display name ("Google AI Pro");
		// match the key derived from the entitlement tier id instead.
		if acc.isAntigravityAPILocked() {
			plan = acc.AntigravityPlanKey
		}
		// Kiro plan_type 是上游订阅标题原文，按关键词归一后再匹配。
		if acc.isKiroLocked() {
			plan = KiroPlanKey(acc.PlanType)
		}
		if _, ok := allowedPlans[plan]; !ok {
			return false
		}
	}
	if len(allowedGroups) == 0 {
		return true
	}
	for _, id := range acc.GroupIDs {
		if _, ok := allowedGroups[id]; ok {
			return true
		}
		if _, ok := noAffinityGroups[id]; ok {
			return true
		}
	}
	return false
}

func normalizeAllowedGroupIDs(groupIDs []int64) []int64 {
	out := make([]int64, 0, len(groupIDs))
	seen := make(map[int64]struct{}, len(groupIDs))
	for _, id := range groupIDs {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func int64Set(values []int64) map[int64]struct{} {
	out := make(map[int64]struct{}, len(values))
	for _, value := range values {
		out[value] = struct{}{}
	}
	return out
}

func stringSet(values []string) map[string]struct{} {
	out := make(map[string]struct{}, len(values))
	for _, value := range values {
		out[value] = struct{}{}
	}
	return out
}

func int64SliceEqual(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func stringSliceEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// lowerTrimPlan 归一单个套餐名用于匹配:小写去空白。刻意不折叠 prolite/promax→pro,
// 使 API Key 的套餐过滤与账号列表(Accounts 页)按原始 plan_type 精确匹配的语义一致。
func lowerTrimPlan(plan string) string {
	return strings.ToLower(strings.TrimSpace(plan))
}

// normalizeAllowedPlans 归一账号套餐白名单:小写去空白、去重并排序,保证
// SetAPIKeyAllowedPlans 的变化检测稳定。匹配时账号侧同样走 lowerTrimPlan。
func normalizeAllowedPlans(plans []string) []string {
	out := make([]string, 0, len(plans))
	seen := make(map[string]struct{}, len(plans))
	for _, plan := range plans {
		normalized := lowerTrimPlan(plan)
		if normalized == "" {
			continue
		}
		if _, ok := seen[normalized]; ok {
			continue
		}
		seen[normalized] = struct{}{}
		out = append(out, normalized)
	}
	sort.Strings(out)
	return out
}

func (s *Store) accountAllowedForAPIKey(acc *Account, apiKeyID int64) bool {
	if acc == nil {
		return false
	}
	return acc.AllowsAPIKey(apiKeyID) && s.APIKeyAllowsAccount(apiKeyID, acc)
}

func (s *Store) ApplyOpenAIResponsesConfig(dbID int64, baseURL, apiKey string, models []string, modelMapping, codexClientMetadataMode, codexPassthroughMode, proxyURL string) bool {
	if s != nil && s.db != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if row, err := s.db.GetAccountByID(ctx, dbID); err == nil &&
			strings.EqualFold(strings.TrimSpace(row.GetCredential("upstream_type")), UpstreamOpenAIResponses) {
			return s.applyOpenAIResponsesConfig(ctx, row, dbID, baseURL, apiKey, models, modelMapping, codexClientMetadataMode, codexPassthroughMode, proxyURL)
		}
	}
	return s.applyOpenAIResponsesConfig(context.Background(), nil, dbID, baseURL, apiKey, models, modelMapping, codexClientMetadataMode, codexPassthroughMode, proxyURL)
}

func (s *Store) applyOpenAIResponsesConfig(ctx context.Context, row *database.AccountRow, dbID int64, baseURL, apiKey string, models []string, modelMapping, codexClientMetadataMode, codexPassthroughMode, proxyURL string) bool {
	acc := s.FindByID(dbID)
	if acc == nil {
		return false
	}

	normalizedBaseURL := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	effectiveAPIKey := strings.TrimSpace(apiKey)
	credentialGeneration := int64(0)
	loadedPersistedConfig := row != nil &&
		strings.EqualFold(strings.TrimSpace(row.GetCredential("upstream_type")), UpstreamOpenAIResponses)
	if loadedPersistedConfig {
		normalizedBaseURL = strings.TrimRight(strings.TrimSpace(row.GetCredential("base_url")), "/")
		effectiveAPIKey = strings.TrimSpace(row.GetCredential("api_key"))
		models = row.GetCredentialStringSlice("models")
		modelMapping = row.GetCredential("model_mapping")
		codexClientMetadataMode = row.GetCredential("codex_client_metadata_mode")
		codexPassthroughMode = row.GetCredential("codex_passthrough_mode")
		proxyURL = row.ProxyURL
		credentialGeneration = row.CredentialGeneration
	}

	acc.mu.Lock()
	identityChanged := normalizedBaseURL != strings.TrimRight(strings.TrimSpace(acc.BaseURL), "/") ||
		((loadedPersistedConfig || effectiveAPIKey != "") && effectiveAPIKey != strings.TrimSpace(acc.APIKey)) ||
		(credentialGeneration > 0 && credentialGeneration != acc.CredentialGeneration)
	acc.UpstreamType = UpstreamOpenAIResponses
	if normalizedBaseURL != strings.TrimRight(strings.TrimSpace(acc.BaseURL), "/") {
		acc.IgnoreDefaultTier = false
	}
	acc.BaseURL = normalizedBaseURL
	if loadedPersistedConfig || effectiveAPIKey != "" {
		acc.APIKey = effectiveAPIKey
	}
	if credentialGeneration > 0 {
		acc.CredentialGeneration = credentialGeneration
	} else if identityChanged {
		acc.CredentialGeneration++
	}
	acc.Models = normalizeModelList(models)
	acc.ModelMapping = strings.TrimSpace(modelMapping)
	acc.CodexClientMetadataMode = NormalizeCodexClientMetadataMode(codexClientMetadataMode)
	acc.CodexPassthroughMode = NormalizeCodexPassthroughMode(codexPassthroughMode)
	if loadedPersistedConfig {
		acc.ResponsesIdentityMode = NormalizeResponsesIdentityMode(row.GetCredential(ResponsesIdentityModeCredentialKey))
		acc.IgnoreDefaultTier = row.GetCredentialBool(IgnoreDefaultTierKey)
		acc.ResponsesUpstreamTransport = NormalizeOpenAIResponsesUpstreamTransport(row.GetCredential(OpenAIResponsesUpstreamTransportCredentialKey))
	}
	acc.ProxyURL = strings.TrimSpace(proxyURL)
	acc.Email = acc.BaseURL
	acc.PlanType = "api"
	if identityChanged {
		acc.Status = StatusReady
		acc.ErrorMsg = ""
		acc.CooldownUtil = time.Time{}
		acc.CooldownReason = ""
		acc.HealthTier = HealthTierHealthy
		acc.LatencyEWMA = 0
		acc.SuccessStreak = 0
		acc.FailureStreak = 0
		acc.LastFailureKind = ""
		acc.LastSuccessAt = time.Time{}
		acc.LastFailureAt = time.Time{}
		acc.LastUnauthorizedAt = time.Time{}
		acc.LastRateLimitedAt = time.Time{}
		acc.LastTimeoutAt = time.Time{}
		acc.LastServerErrorAt = time.Time{}
		acc.RecentResults = [20]uint8{}
		acc.RecentResultsIdx = 0
		acc.RecentResultsCnt = 0
	} else if acc.Status != StatusError {
		acc.HealthTier = HealthTierHealthy
	}
	acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
	acc.mu.Unlock()
	if identityChanged {
		atomic.StoreInt32(&acc.Disabled, 0)
		s.deleteCachedAccountCooldown(acc.DBID)
		s.ClearAllModelCooldowns(acc)
		if s.db != nil {
			clearCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			if err := s.db.ClearError(clearCtx, acc.DBID); err != nil {
				log.Printf("[账号 %d] Responses API 身份变更后清理账号状态失败: %v", acc.DBID, err)
			}
			cancel()
		}
	}
	s.invalidateRoutingSchedulers()
	s.fastSchedulerUpdate(acc)
	return true
}

// NormalizeAccountModels 归一化账号支持模型列表（去重、去空白、按字典序排序）。
func NormalizeAccountModels(values []string) []string {
	return normalizeModelList(values)
}

// ApplyAccountModels updates the account override. An empty list restores the Codex plan default.
func (s *Store) ApplyAccountModels(dbID int64, models []string) bool {
	acc := s.FindByID(dbID)
	if acc == nil {
		return false
	}
	acc.mu.Lock()
	acc.Models = normalizeModelList(models)
	acc.mu.Unlock()
	s.notifySchedulerAvailability()
	return true
}

func (s *Store) ApplyAccountProxyURL(dbID int64, proxyURL string) bool {
	acc := s.FindByID(dbID)
	if acc == nil {
		return false
	}
	acc.mu.Lock()
	acc.ProxyURL = strings.TrimSpace(proxyURL)
	acc.mu.Unlock()
	return true
}

// ClearAccountProxyURLIfMatches clears an account proxy only when its current
// runtime value still points to one of the removed URLs.
func (s *Store) ClearAccountProxyURLIfMatches(dbID int64, proxyURLs []string) bool {
	expected := buildProxyPoolSet(proxyURLs)
	if len(expected) == 0 {
		return false
	}
	acc := s.FindByID(dbID)
	if acc == nil {
		return false
	}
	acc.mu.Lock()
	defer acc.mu.Unlock()
	if _, ok := expected[strings.TrimSpace(acc.ProxyURL)]; !ok {
		return false
	}
	acc.ProxyURL = ""
	return true
}

func (s *Store) ApplyAccountCustomHeaders(dbID int64, headers map[string]string) bool {
	acc := s.FindByID(dbID)
	if acc == nil {
		return false
	}
	acc.mu.Lock()
	acc.CustomHeaders = cloneStringMap(headers)
	acc.mu.Unlock()
	return true
}

// ApplyAccountCodexFingerprintMode 把管理端改动的指纹收敛档位同步到运行时账号，
// 避免等到下一次全量重载才生效。
func (s *Store) ApplyAccountCodexFingerprintMode(dbID int64, mode string) bool {
	acc := s.FindByID(dbID)
	if acc == nil {
		return false
	}
	acc.mu.Lock()
	acc.CodexFingerprintMode = NormalizeCodexFingerprintMode(mode)
	acc.mu.Unlock()
	return true
}

func (s *Store) ApplyAccountEnabled(dbID int64, enabled bool) bool {
	acc := s.FindByID(dbID)
	if acc == nil {
		return false
	}
	atomic.StoreInt32(&acc.IntelligencePaused, 0) // DB manual write revoked detection ownership.
	if enabled {
		atomic.StoreInt32(&acc.DispatchPaused, 0)
	} else {
		atomic.StoreInt32(&acc.DispatchPaused, 1)
	}
	s.fastSchedulerUpdate(acc)
	return true
}

func normalizeAccountErrorMessage(errorMsg string, fallback string) string {
	errorMsg = strings.TrimSpace(errorMsg)
	if errorMsg == "" {
		errorMsg = strings.TrimSpace(fallback)
	}
	if len(errorMsg) > 500 {
		errorMsg = errorMsg[:500]
	}
	return errorMsg
}

// MarkCooldown 标记账号进入冷却，并持久化到数据库
func (s *Store) MarkCooldown(acc *Account, duration time.Duration, reason string) {
	s.markCooldown(acc, duration, reason, "", false)
}

// MarkResponsesRateLimited records an authoritative account-scoped Responses
// rejection and immediately refreshes its WHAM usage snapshot. The first
// transition is probed once; repeated 429s while the cooldown is active do not
// create a probe storm.
func (s *Store) MarkResponsesRateLimited(acc *Account, duration time.Duration) {
	if s == nil || acc == nil {
		return
	}
	now := time.Now()
	acc.mu.RLock()
	alreadyLimited := acc.Status == StatusCooldown &&
		acc.CooldownReason == ResponsesRateLimitedCooldownReason &&
		(acc.CooldownUtil.IsZero() || now.Before(acc.CooldownUtil))
	acc.mu.RUnlock()

	s.MarkCooldown(acc, duration, ResponsesRateLimitedCooldownReason)
	if !alreadyLimited {
		s.TriggerUsageProbeForAccountAsync(acc)
	}
}

// MarkCooldownWithError 标记账号进入冷却，并同时记录本次上游错误详情。
func (s *Store) MarkCooldownWithError(acc *Account, duration time.Duration, reason string, errorMsg string) {
	s.markCooldown(acc, duration, reason, errorMsg, false)
}

// MarkCooldownWithErrorExactDuration 标记账号进入指定时长的冷却，并记录上游错误详情。
// 与 MarkCooldownWithError 不同，该方法不会应用 unauthorized 的自适应 6/24 小时策略。
func (s *Store) MarkCooldownWithErrorExactDuration(acc *Account, duration time.Duration, reason string, errorMsg string) {
	s.markCooldown(acc, duration, reason, errorMsg, true)
}

func (s *Store) markDispatchCountLimitCooldown(acc *Account, resetAt time.Time, updateScheduler bool) {
	if s == nil || acc == nil {
		return
	}
	now := time.Now()
	if resetAt.IsZero() || !resetAt.After(now) {
		resetAt = now.Add(dispatchCountFallbackWindow)
	}
	s.markCooldownUntil(acc, resetAt, "rate_limited", updateScheduler)
}

func (s *Store) markCooldownUntil(acc *Account, until time.Time, reason string, updateScheduler bool) {
	if acc == nil {
		return
	}
	now := time.Now()
	if until.IsZero() || !until.After(now) {
		until = now.Add(dispatchCountFallbackWindow)
	}
	reason = normalizeCooldownReason(reason)

	acc.mu.Lock()
	acc.Status = StatusCooldown
	acc.CooldownUtil = until
	acc.CooldownReason = reason
	acc.transientRateLimitUntil = time.Time{}
	if acc.transientRateLimitTimer != nil {
		acc.transientRateLimitTimer.Stop()
		acc.transientRateLimitTimer = nil
	}
	switch reason {
	case "unauthorized":
		acc.LastUnauthorizedAt = now
		acc.LastFailureAt = now
		acc.HealthTier = HealthTierBanned
	case "rate_limited_5h", ResponsesRateLimitedCooldownReason:
		acc.LastRateLimitedAt = now
		if acc.HealthTier != HealthTierBanned {
			acc.HealthTier = HealthTierRisky
		}
	case "rate_limited", "rate_limited_7d", "usage_limited", "usage_limit":
		acc.LastRateLimitedAt = now
		if acc.healthTierLocked() == HealthTierHealthy {
			acc.HealthTier = HealthTierWarm
		} else if acc.HealthTier != HealthTierBanned {
			acc.HealthTier = HealthTierRisky
		}
	}
	acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
	acc.mu.Unlock()

	if updateScheduler {
		s.fastSchedulerUpdate(acc)
	}
	s.persistAccountCooldownState(acc, true, false)
}

// markCooldown 根据 exactDuration 选择自适应或精确时长并应用账号冷却。
func (s *Store) markCooldown(acc *Account, duration time.Duration, reason string, errorMsg string, exactDuration bool) {
	if acc == nil {
		return
	}

	errorMsg = normalizeAccountErrorMessage(errorMsg, "")
	now := time.Now()
	acc.mu.Lock()
	switch reason {
	case "unauthorized":
		if !exactDuration {
			if !acc.LastUnauthorizedAt.IsZero() && now.Sub(acc.LastUnauthorizedAt) < 24*time.Hour {
				duration = 24 * time.Hour
			} else {
				duration = 6 * time.Hour
			}
		}
		acc.LastUnauthorizedAt = now
		acc.LastFailureAt = now
		acc.FailureStreak++
		acc.SuccessStreak = 0
		acc.HealthTier = HealthTierBanned
	case "rate_limited_5h", ResponsesRateLimitedCooldownReason:
		acc.LastRateLimitedAt = now
		acc.LastFailureAt = now
		acc.FailureStreak++
		acc.SuccessStreak = 0
		if acc.HealthTier != HealthTierBanned {
			acc.HealthTier = HealthTierRisky
		}
	case "rate_limited", "rate_limited_7d", "usage_limited", "usage_limit":
		acc.LastRateLimitedAt = now
		acc.LastFailureAt = now
		acc.FailureStreak++
		acc.SuccessStreak = 0
		if acc.healthTierLocked() == HealthTierHealthy {
			acc.HealthTier = HealthTierWarm
		} else {
			acc.HealthTier = HealthTierRisky
		}
	}
	if errorMsg != "" {
		acc.ErrorMsg = errorMsg
	}
	acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
	until := now.Add(duration)
	acc.setCooldownUntilLocked(until, reason)
	acc.mu.Unlock()
	s.fastSchedulerUpdate(acc)
	s.persistAccountCooldownState(acc, true, false)
}

func (s *Store) MarkModelCooldown(acc *Account, model string, duration time.Duration, reason string) ModelCooldown {
	return s.MarkModelCooldownWithBackoff(acc, model, duration, reason, true)
}

// modelCooldownStreakTTL 是模型冷却退避的连击有效期，取值远大于 30 分钟的冷却上限。
//
// 退避档位原先只在「冷却还没到期时又失败」才升级，可低流量部署两次失败的间隔通常
// 比冷却本身还长：冷却早已过期，档位于是永远停在第一级，退避形同虚设。改按最近一次
// 失败的时间判定——TTL 内再失败就继续升级，成功（ClearModelCooldown 会删掉表项）
// 或超过 TTL 才回到第一级。
const modelCooldownStreakTTL = time.Hour

// modelCooldownStreakActive 报告该模型的失败连击是否仍在有效期内。
func modelCooldownStreakActive(current ModelCooldown, now time.Time) bool {
	if current.ResetAt.After(now) {
		return true
	}
	if current.UpdatedAt.IsZero() {
		return false
	}
	// 时钟回拨时 elapsed 为负，按「刚刚失败过」处理：宁可多退避一档，
	// 也不要因为系统时间跳动把上游再撞一遍。
	return now.Sub(current.UpdatedAt) < modelCooldownStreakTTL
}

func (s *Store) MarkModelCooldownWithBackoff(acc *Account, model string, duration time.Duration, reason string, backoffEnabled bool) ModelCooldown {
	if acc == nil {
		return ModelCooldown{}
	}
	key := normalizeModelCooldownKey(model)
	if key == "" {
		return ModelCooldown{}
	}
	if duration <= 0 {
		duration = 5 * time.Minute
	}
	if duration > 30*time.Minute {
		duration = 30 * time.Minute
	}

	now := time.Now()
	acc.mu.Lock()
	if acc.ModelCooldowns == nil {
		acc.ModelCooldowns = make(map[string]ModelCooldown)
	}
	current := acc.ModelCooldowns[key]
	level := current.BackoffLevel
	switch {
	case !backoffEnabled:
		level = 0
	case modelCooldownStreakActive(current, now):
		level++
		duration *= 2
		for i := 0; i < level-1; i++ {
			duration *= 2
		}
		if duration > 30*time.Minute {
			duration = 30 * time.Minute
		}
	default:
		// 连击已断：回到第一级，别让旧档位无限期挂在账号上。
		level = 0
	}
	resetAt := now.Add(duration)
	if reason == "" {
		reason = "rate_limited"
	}
	// 已有更长且仍在生效的冷却（如 credits_required 的 30 分钟）不得被后续更短的
	// 通用限流冷却覆盖缩短，否则账号会在几秒后被重新选中并再次撞上同一错误。
	if current.ResetAt.After(now) && current.ResetAt.After(resetAt) {
		resetAt = current.ResetAt
		if current.Reason != "" {
			reason = current.Reason
		}
		level = current.BackoffLevel
	}
	cooldown := ModelCooldown{
		Model:        key,
		Reason:       reason,
		ResetAt:      resetAt,
		UpdatedAt:    now,
		BackoffLevel: level,
	}
	acc.ModelCooldowns[key] = cooldown
	acc.LastRateLimitedAt = now
	acc.LastFailureAt = now
	acc.FailureStreak = clampInt(acc.FailureStreak+1, 0, 20)
	acc.SuccessStreak = 0
	if acc.healthTierLocked() == HealthTierHealthy {
		acc.HealthTier = HealthTierWarm
	} else if acc.HealthTier != HealthTierBanned {
		acc.HealthTier = HealthTierRisky
	}
	acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
	acc.mu.Unlock()
	s.fastSchedulerUpdate(acc)
	s.setCachedModelCooldown(acc.DBID, cooldown)

	if s.db != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := s.db.SetModelCooldown(ctx, acc.DBID, key, reason, resetAt); err != nil {
			log.Printf("[账号 %d] 持久化模型冷却失败 model=%s: %v", acc.DBID, key, err)
		}
	}
	return cooldown
}

// MarkModelCooldownUntil 按显式重置时间设置模型冷却（不做 30 分钟上限钳制），
// 用于上游明确告知恢复窗口的场景（如免费额度耗尽的滚动 24h 窗口）。
func (s *Store) MarkModelCooldownUntil(acc *Account, model, reason string, resetAt time.Time) ModelCooldown {
	if acc == nil || resetAt.IsZero() || !resetAt.After(time.Now()) {
		return ModelCooldown{}
	}
	cooldown := acc.SetModelCooldownUntil(model, reason, resetAt)
	if cooldown.Model == "" {
		return cooldown
	}
	s.afterModelCooldownMarked(acc, cooldown)
	return cooldown
}

// MarkModelCooldownUntilAtLeast 与 MarkModelCooldownUntil 相同，但不会缩短仍然
// 有效的既有冷却：该 model 现有 ResetAt 晚于传入 resetAt 时保留既有冷却并直接返回，
// 不写内存、不刷健康度、不落库。
//
// 用于多个公开档位共享同一上游 backing（wire 模型）或同一配额家族（Gemini family）
// 的冷却键：这类键会被同账号上的多个事件写入，若按最后写入者胜出，一个 5s 的裸
// RESOURCE_EXHAUSTED 就能把同账号刚写入的 290s 共享冷却改短，短 deadline 之后兄弟
// 档位又能选中刚被限流的凭据。比较与写入在 Account 侧同一次写锁内完成。
func (s *Store) MarkModelCooldownUntilAtLeast(acc *Account, model, reason string, resetAt time.Time) ModelCooldown {
	if acc == nil || resetAt.IsZero() || !resetAt.After(time.Now()) {
		return ModelCooldown{}
	}
	cooldown, wrote := acc.SetModelCooldownUntilAtLeast(model, reason, resetAt)
	if cooldown.Model == "" || !wrote {
		return cooldown
	}
	s.afterModelCooldownMarked(acc, cooldown)
	return cooldown
}

// afterModelCooldownMarked 在冷却写入后统一刷新健康度、调度快照、跨实例冷却缓存
// 与持久化。
func (s *Store) afterModelCooldownMarked(acc *Account, cooldown ModelCooldown) {
	acc.mu.Lock()
	now := time.Now()
	acc.LastRateLimitedAt = now
	acc.LastFailureAt = now
	if acc.healthTierLocked() == HealthTierHealthy {
		acc.HealthTier = HealthTierWarm
	}
	acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
	acc.mu.Unlock()
	s.fastSchedulerUpdate(acc)
	s.setCachedModelCooldown(acc.DBID, cooldown)

	if s.db != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := s.db.SetModelCooldown(ctx, acc.DBID, cooldown.Model, cooldown.Reason, cooldown.ResetAt); err != nil {
			log.Printf("[账号 %d] 持久化模型冷却失败 model=%s: %v", acc.DBID, cooldown.Model, err)
		}
	}
}

func (s *Store) ClearModelCooldown(acc *Account, model string) {
	if acc == nil {
		return
	}
	key := normalizeModelCooldownKey(model)
	if key == "" {
		return
	}
	if !acc.ClearModelCooldown(key) {
		return
	}
	s.deleteCachedModelCooldown(acc.DBID, key)
	s.fastSchedulerUpdate(acc)
	if s.db == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.db.ClearModelCooldown(ctx, acc.DBID, key); err != nil {
		log.Printf("[账号 %d] 清理模型冷却失败 model=%s: %v", acc.DBID, key, err)
	}
}

func (s *Store) ClearAllModelCooldowns(acc *Account) int {
	if acc == nil {
		return 0
	}
	models := acc.ClearAllModelCooldowns()
	for _, model := range models {
		s.deleteCachedModelCooldown(acc.DBID, model)
	}
	s.fastSchedulerUpdate(acc)
	if s.db != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := s.db.ClearAllModelCooldowns(ctx, acc.DBID); err != nil {
			log.Printf("[账号 %d] 清理全部模型冷却失败: %v", acc.DBID, err)
		}
	}
	return len(models)
}

// ModelCooldownReasonUnsupported marks the plan-gated Codex 400 "model is not
// supported when using Codex with a ChatGPT account".
const ModelCooldownReasonUnsupported = "model_not_supported"

// UnsupportedModelCooldown returns the configured cooldown for the plan-gated
// unsupported-model 400; zero when disabled.
func (s *Store) UnsupportedModelCooldown() time.Duration {
	settings := s.GetModelCooldownSettings()
	return time.Duration(settings.UnsupportedCooldownSeconds()) * time.Second
}

// MarkModelUnsupported cools (account, model) down without touching account
// health: a plan that cannot serve one model says nothing about the others.
func (s *Store) MarkModelUnsupported(acc *Account, model string, duration time.Duration) ModelCooldown {
	if s == nil || acc == nil || duration <= 0 {
		return ModelCooldown{}
	}
	if duration > 30*time.Minute {
		duration = 30 * time.Minute
	}
	resetAt := time.Now().Add(duration)
	if remaining := acc.ModelCooldownRemaining(model); remaining > duration {
		resetAt = time.Now().Add(remaining)
	}
	cooldown := acc.SetModelCooldownUntil(model, ModelCooldownReasonUnsupported, resetAt)
	if cooldown.Model == "" {
		return cooldown
	}
	s.fastSchedulerUpdate(acc)
	s.setCachedModelCooldown(acc.DBID, cooldown)
	if s.db != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := s.db.SetModelCooldown(ctx, acc.DBID, cooldown.Model, cooldown.Reason, cooldown.ResetAt); err != nil {
			log.Printf("[账号 %d] 持久化模型冷却失败 model=%s: %v", acc.DBID, cooldown.Model, err)
		}
	}
	return cooldown
}

// ClearModelCooldownsByReason clears active model cooldowns with the given
// reason whose remaining time exceeds keepWithin (0 clears all of them).
func (s *Store) ClearModelCooldownsByReason(reason string, keepWithin time.Duration) int {
	if s == nil {
		return 0
	}
	cleared := 0
	now := time.Now()
	for _, acc := range s.accountSnapshotAccounts() {
		if acc == nil {
			continue
		}
		for _, cooldown := range acc.ActiveModelCooldowns() {
			if cooldown.Reason != reason || (keepWithin > 0 && cooldown.ResetAt.Sub(now) <= keepWithin) {
				continue
			}
			s.ClearModelCooldown(acc, cooldown.Model)
			cleared++
		}
	}
	return cleared
}

// UnsupportedModelPoolSummary reports whether dispatchable accounts are being
// skipped for model because each recently answered the unsupported-model 400,
// so callers can surface that instead of a bare "no available account".
type UnsupportedModelPoolSummary struct {
	Found   bool
	ResetAt time.Time // earliest recovery among those accounts
}

func (s *Store) UnsupportedModelCandidateSummary(apiKeyID int64, exclude map[int64]bool, model string, policy DispatchPolicy) UnsupportedModelPoolSummary {
	var summary UnsupportedModelPoolSummary
	key := normalizeModelCooldownKey(model)
	if s == nil || key == "" {
		return summary
	}
	now := time.Now()
	for _, acc := range s.accountSnapshotAccounts() {
		if acc == nil || (exclude != nil && exclude[acc.DBID]) || acc.IsRelayStyle() {
			continue
		}
		if !acc.dispatchableForPolicy(policy) || !s.accountAllowedForAPIKey(acc, apiKeyID) {
			continue
		}
		acc.mu.RLock()
		cooldown, ok := acc.ModelCooldowns[key]
		acc.mu.RUnlock()
		if !ok || cooldown.Reason != ModelCooldownReasonUnsupported || !cooldown.ResetAt.After(now) {
			continue
		}
		summary.Found = true
		if summary.ResetAt.IsZero() || cooldown.ResetAt.Before(summary.ResetAt) {
			summary.ResetAt = cooldown.ResetAt
		}
	}
	return summary
}

type ModelCooldownPolicy struct {
	Mode           string
	Seconds        int
	BackoffEnabled bool
	Source         string
}

func (s *Store) SetModelCooldownSettings(settings database.ModelCooldownSettings) {
	if s == nil {
		return
	}
	s.modelCooldownSettings.Store(database.NormalizeModelCooldownSettings(settings))
}

func (s *Store) GetModelCooldownSettings() database.ModelCooldownSettings {
	if s == nil {
		return database.DefaultModelCooldownSettings()
	}
	if value := s.modelCooldownSettings.Load(); value != nil {
		if settings, ok := value.(database.ModelCooldownSettings); ok {
			return database.NormalizeModelCooldownSettings(settings)
		}
	}
	return database.DefaultModelCooldownSettings()
}

func (s *Store) ResolveModelCooldownPolicy(acc *Account) ModelCooldownPolicy {
	settings := s.GetModelCooldownSettings()
	policy := ModelCooldownPolicy{
		Mode:           settings.OAuthMode,
		Seconds:        settings.OAuthSeconds,
		BackoffEnabled: settings.OAuthBackoffEnabled,
		Source:         "oauth",
	}
	if acc != nil && acc.IsRelayStyle() && !acc.IsGrokAPI() {
		policy.Mode = settings.RelayMode
		policy.Seconds = settings.RelaySeconds
		policy.BackoffEnabled = settings.RelayBackoffEnabled
		policy.Source = "relay"
	}
	if acc != nil {
		mode, seconds, backoff := acc.GetModelCooldownPolicyOverride()
		if mode != nil {
			policy.Mode = database.NormalizeModelCooldownMode(*mode, policy.Mode)
			policy.Source = "account"
		}
		if seconds != nil {
			policy.Seconds = database.NormalizeModelCooldownSeconds(*seconds, policy.Seconds)
			policy.Source = "account"
		}
		if backoff != nil {
			policy.BackoffEnabled = *backoff
			policy.Source = "account"
		}
	}
	return policy
}

func (s *Store) ApplyAccountModelCooldownPolicyOverride(dbID int64, mode *string, seconds *int, backoff *bool) bool {
	acc := s.FindByID(dbID)
	if acc == nil {
		return false
	}
	acc.SetModelCooldownPolicyOverride(mode, seconds, backoff)
	return true
}

// MarkError 标记账号为错误状态，并持久化到数据库。
// permanentRefreshFailureTerminalLimit 是同一账号连续不可恢复刷新失败的上限。
// 上限内走 unauthorized 自适应冷却,给并发轮换换出新 RT、用户重新授权这类场景
// 留自愈窗口;连续到限说明 RT 确已死透,转 error 终态并退出恢复探测轮换——
// 否则死号会被恢复探测每个冷却周期捞起来重试一次,永无终态。
const permanentRefreshFailureTerminalLimit = 3

// markPermanentRefreshFailure 记录一次不可恢复的刷新失败并落对应状态。
// 计数在刷新成功与 ClearCooldown(人工清理/重新授权)时清零。
func (s *Store) markPermanentRefreshFailure(acc *Account, err error) {
	if acc == nil || err == nil {
		return
	}
	acc.mu.Lock()
	acc.PermanentRefreshFailures++
	failures := acc.PermanentRefreshFailures
	if failures >= permanentRefreshFailureTerminalLimit && acc.HealthTier == HealthTierBanned {
		// 前几轮 unauthorized 冷却已把健康层压到 banned,而 banned 层在
		// runtimeStatusLocked 里无条件显示 unauthorized、且是恢复探测的
		// 准入层。不先降层,终态账号会永远显示未授权、进不了 error 筛选。
		acc.HealthTier = HealthTierRisky
	}
	acc.mu.Unlock()
	if failures >= permanentRefreshFailureTerminalLimit {
		s.MarkError(acc, err.Error())
		return
	}
	// 时长入参会被 unauthorized 自适应策略覆盖：首犯 6h，24h 内再犯 24h。
	s.MarkCooldownWithError(acc, 24*time.Hour, "unauthorized", err.Error())
}

func (s *Store) MarkError(acc *Account, errorMsg string) {
	if acc == nil {
		return
	}

	errorMsg = normalizeAccountErrorMessage(errorMsg, "账号测试失败")

	now := time.Now()
	acc.mu.Lock()
	acc.Status = StatusError
	acc.ErrorMsg = errorMsg
	acc.CooldownUtil = time.Time{}
	acc.CooldownReason = ""
	acc.LastFailureAt = now
	acc.FailureStreak++
	acc.SuccessStreak = 0
	if acc.HealthTier != HealthTierBanned {
		acc.HealthTier = HealthTierRisky
	}
	acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
	acc.mu.Unlock()
	s.fastSchedulerUpdate(acc)
	s.persistAccountCooldownState(acc, true, false)
}

// ClearCooldown 清除账号冷却状态，并同步清理数据库
func (s *Store) ClearCooldown(acc *Account) {
	if acc == nil {
		return
	}

	atomic.StoreInt32(&acc.Disabled, 0) // 清除原子禁用标志
	acc.mu.Lock()
	wasCooling := acc.Status == StatusCooldown
	wasError := acc.Status == StatusError
	premium5hLimited := acc.premium5hRateLimitedLocked(time.Now())
	if acc.Status == StatusCooldown || acc.Status == StatusError {
		acc.Status = StatusReady
	}
	acc.ErrorMsg = ""
	acc.CooldownUtil = time.Time{}
	acc.CooldownReason = ""
	// 人工清理即重新给自愈机会:重置死 RT 判定,恢复探测资格随之恢复。
	acc.PermanentRefreshFailures = 0
	acc.claudeRefreshFailures = 0
	acc.claudeRefreshNextRetryAt = time.Time{}
	acc.transientRateLimitBackoff = 0
	acc.transientRateLimitUntil = time.Time{}
	if acc.transientRateLimitTimer != nil {
		acc.transientRateLimitTimer.Stop()
		acc.transientRateLimitTimer = nil
	}
	if wasCooling && !premium5hLimited {
		acc.HealthTier = HealthTierWarm
	} else if wasError && acc.HealthTier != HealthTierBanned {
		acc.HealthTier = HealthTierWarm
	}
	acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
	acc.mu.Unlock()
	s.fastSchedulerUpdate(acc)
	s.persistAccountCooldownState(acc, true, true)
}

// ReleaseUsageWindowCooldownForCredits 在积分门打开后释放由本地用量窗口判罚产生的 cooldown。
//
// 为什么需要：信用开关此前只阻止「进入」用量窗口 cooldown（MarkUsage7dRateLimited 早退），
// 对已经在 cooldown 里的账号无效。而用户最自然的用法恰恰是「发现账号限流了才去开开关」，
// 那时判罚已经落下，不主动释放就得干等到窗口重置——开关看起来完全没用。
//
// 只释放本地用量判罚（usageWindowCooldownLocked：7d 按判罚时长对齐 Reset7dAt 识别，
// premium 5h 按 rate_limited_5h reason 识别），
// 上游 429 的冷却不动。万一识别错放行了，上游会再拒一次并重新进入冷却，代价是一个请求。
// 返回是否真的释放了。
func (s *Store) ReleaseUsageWindowCooldownForCredits(acc *Account) bool {
	if s == nil || acc == nil {
		return false
	}
	acc.mu.RLock()
	release := acc.creditSkipsUsageWindowLocked() && acc.usageWindowCooldownLocked()
	acc.mu.RUnlock()
	if !release {
		return false
	}
	s.ClearCooldown(acc)
	log.Printf("[账号 %d] 积分可用，已释放用量窗口限流冷却", acc.DBID)
	return true
}

// ClearUsageLimitCooldownSince clears only a usage/rate-limit cooldown that
// was already present when observedAt was captured. Authentication failures,
// generic errors, disabled states, and newer cooldowns are left untouched.
func (s *Store) ClearUsageLimitCooldownSince(acc *Account, observedAt time.Time) bool {
	if s == nil || acc == nil {
		return false
	}
	if observedAt.IsZero() {
		observedAt = time.Now()
	}

	acc.mu.Lock()
	if acc.Status != StatusCooldown || !isUsageLimitCooldownReason(acc.CooldownReason) ||
		(!acc.LastRateLimitedAt.IsZero() && acc.LastRateLimitedAt.After(observedAt)) {
		acc.mu.Unlock()
		return false
	}
	acc.Status = StatusReady
	acc.CooldownUtil = time.Time{}
	acc.CooldownReason = ""
	acc.ErrorMsg = ""
	acc.LastRateLimitedAt = time.Time{}
	if acc.HealthTier != HealthTierBanned {
		acc.HealthTier = HealthTierWarm
	}
	acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
	acc.mu.Unlock()

	s.fastSchedulerUpdate(acc)
	s.persistAccountCooldownState(acc, true, false)
	return true
}

func isUsageLimitCooldownReason(reason string) bool {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "rate_limited", "rate_limited_5h", ResponsesRateLimitedCooldownReason, "rate_limited_7d", "usage_limited", "usage_limit":
		return true
	default:
		return false
	}
}

// ConfirmResponsesAvailable preserves the original API for callers whose
// success evidence is current at call time.
func (s *Store) ConfirmResponsesAvailable(acc *Account) bool {
	return s.confirmResponsesAvailable(acc, time.Time{}, false)
}

// ConfirmResponsesAvailableSince clears only a usage/rate-limit cooldown when
// a completed Responses request started after the latest rate-limit evidence.
// A stale in-flight success must not undo a newer usage_limit_reached result.
// Authentication and unrelated error states are intentionally untouched.
func (s *Store) ConfirmResponsesAvailableSince(acc *Account, requestStartedAt time.Time) bool {
	return s.confirmResponsesAvailable(acc, requestStartedAt, true)
}

func (s *Store) confirmResponsesAvailable(acc *Account, requestStartedAt time.Time, fenceNewerRateLimit bool) bool {
	if s == nil || acc == nil {
		return false
	}

	acc.mu.Lock()
	if !acc.ignoreUsageLimitStatus ||
		acc.Status != StatusCooldown ||
		!isUsageLimitCooldownReason(acc.CooldownReason) ||
		(fenceNewerRateLimit && !acc.LastRateLimitedAt.IsZero() && !requestStartedAt.After(acc.LastRateLimitedAt)) {
		acc.mu.Unlock()
		return false
	}
	acc.Status = StatusReady
	acc.CooldownUtil = time.Time{}
	acc.CooldownReason = ""
	acc.ErrorMsg = ""
	acc.LastRateLimitedAt = time.Time{}
	if acc.HealthTier != HealthTierBanned {
		acc.HealthTier = HealthTierWarm
	}
	acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
	acc.mu.Unlock()

	s.fastSchedulerUpdate(acc)
	s.persistAccountCooldownState(acc, true, false)
	return true
}

// RecordManualTestSuccess clears failure/cooldown state after an explicit admin
// connection test succeeds.
func (s *Store) RecordManualTestSuccess(acc *Account, latency time.Duration) {
	if acc == nil {
		return
	}

	now := time.Now()
	atomic.StoreInt32(&acc.Disabled, 0)
	acc.mu.Lock()
	wasCooling := acc.Status == StatusCooldown
	wasError := acc.Status == StatusError
	wasBanned := acc.HealthTier == HealthTierBanned
	wasUsageLimitCooldown := acc.ignoreUsageLimitStatus && wasCooling && isUsageLimitCooldownReason(acc.CooldownReason)
	premium5hLimited := acc.premium5hRateLimitedLocked(now)
	acc.recordLatencyLocked(latency)
	acc.recordResultLocked(true)
	if wasCooling || wasError {
		acc.Status = StatusReady
	}
	acc.ErrorMsg = ""
	acc.CooldownUtil = time.Time{}
	acc.CooldownReason = ""
	acc.LastSuccessAt = now
	acc.SuccessStreak = clampInt(acc.SuccessStreak+1, 0, 20)
	acc.FailureStreak = 0
	if wasUsageLimitCooldown {
		acc.LastRateLimitedAt = time.Time{}
	}
	if premium5hLimited {
		acc.HealthTier = HealthTierRisky
	} else if wasUsageLimitCooldown {
		acc.HealthTier = HealthTierHealthy
	} else if wasBanned || wasCooling || wasError {
		acc.HealthTier = HealthTierWarm
	} else if acc.HealthTier == "" {
		acc.HealthTier = HealthTierHealthy
	}
	acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
	acc.mu.Unlock()
	s.fastSchedulerUpdate(acc)
	s.persistAccountCooldownState(acc, true, true)
}

// ReportRequestSuccess 记录一次成功请求，用于动态调度评分
func (s *Store) ReportRequestSuccess(acc *Account, latency time.Duration) {
	if acc == nil {
		return
	}

	acc.mu.Lock()
	acc.recordLatencyLocked(latency)
	acc.recordResultLocked(true)
	now := time.Now()
	acc.LastSuccessAt = now
	acc.observeTransientRateLimitSuccessLocked(now)
	acc.SuccessStreak = clampInt(acc.SuccessStreak+1, 0, 20)
	acc.FailureStreak = 0
	if acc.HealthTier == "" {
		acc.HealthTier = HealthTierHealthy
	}
	acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
	acc.mu.Unlock()
	s.fastSchedulerUpdate(acc)
}

// transportFailureTierDropStreak 是传输层失败开始降档所需的连续失败次数。
// 成功一次即清零 FailureStreak，因此偶发断流不会累积到这个阈值。
const transportFailureTierDropStreak = 3

// isolatedTransportFailureLocked 判断"最近一次失败是孤立的传输层断流"。
//
// 传输层断流多来自上游边缘重置或链路抖动（对端 RST_STREAM、连接中途被重置），
// 与账号自身健康无关：一天几次这样的背景噪声本不该让正常账号被削掉一半并发
// （issue #491）。连续失败达到阈值才认定账号/出口真有问题——那时按分数也已经
// 掉出 Healthy（每次连击扣 6 分），两条判据自然一致。
func (a *Account) isolatedTransportFailureLocked() bool {
	return a.LastFailureKind == transportFailureKind && a.FailureStreak < transportFailureTierDropStreak
}

const transportFailureKind = "transport"

// ReportRequestFailure 记录一次失败请求，用于动态调度评分
func (s *Store) ReportRequestFailure(acc *Account, kind string, latency time.Duration) {
	if acc == nil {
		return
	}

	now := time.Now()
	acc.mu.Lock()
	acc.recordLatencyLocked(latency)
	acc.recordResultLocked(false)
	acc.LastFailureAt = now
	acc.LastFailureKind = kind
	acc.FailureStreak = clampInt(acc.FailureStreak+1, 0, 20)
	acc.SuccessStreak = 0

	switch kind {
	case "unauthorized":
		// The account cooldown path owns LastUnauthorizedAt so it can
		// distinguish a first 401 from a repeated one. HTTP handlers record
		// failure metrics before applying that cooldown; updating the timestamp
		// here would make the current failure look like a prior failure and
		// incorrectly select the 24-hour backoff.
		acc.HealthTier = HealthTierBanned
	case "timeout":
		acc.LastTimeoutAt = now
		if acc.HealthTier == HealthTierHealthy {
			acc.HealthTier = HealthTierWarm
		} else {
			acc.HealthTier = HealthTierRisky
		}
	case "server":
		acc.LastServerErrorAt = now
		if acc.HealthTier == HealthTierHealthy {
			acc.HealthTier = HealthTierWarm
		} else {
			acc.HealthTier = HealthTierRisky
		}
	case transportFailureKind:
		// 这里刻意不动 HealthTier：本函数结尾的 recomputeSchedulerLocked 会按
		// 分数重算并覆盖档位，此处赋值是无效的（其它分支的赋值同样如此，只有
		// unauthorized 的 Banned 会被重算逻辑显式保留）。传输层失败的档位由
		// 连击扣分 + isolatedTransportFailureLocked 的豁免共同决定。
	case "client":
		if acc.HealthTier == HealthTierHealthy {
			acc.HealthTier = HealthTierWarm
		}
	}

	acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
	acc.mu.Unlock()
	s.fastSchedulerUpdate(acc)
}

// PersistUsageSnapshot 持久化账号用量快照（7d + 5h）
func (s *Store) PersistUsageSnapshot(acc *Account, pct7d float64) {
	s.PublishUsageSnapshot(acc, pct7d, time.Now(), true)
}

// PublishUsageSnapshot updates the in-memory usage snapshot and the scheduler.
// persist=false skips the database write, used by the WS frame path where the
// in-memory value must change immediately but persistence is throttled.
func (s *Store) PublishUsageSnapshot(acc *Account, pct7d float64, observedAt time.Time, persist bool) bool {
	if acc == nil || s == nil {
		return false
	}
	if observedAt.IsZero() {
		observedAt = time.Now()
	}

	acc.SetUsageSnapshot(pct7d, observedAt)
	s.fastSchedulerUpdate(acc)

	if !persist || s.db == nil {
		return false
	}

	// 如果有 5h 数据，使用完整存储
	if pct5h, ok := acc.GetUsagePercent5h(); ok {
		reset5hAt := acc.GetReset5hAt()
		reset7dAt := acc.GetReset7dAt()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		err := s.withUsageSnapshotWrite(acc, func() error {
			return s.db.UpdateUsageSnapshotFull(ctx, acc.DBID, pct7d, reset7dAt, pct5h, reset5hAt, observedAt, acc.GetUsageUpdatedAt5h())
		})
		if err != nil {
			log.Printf("[账号 %d] 持久化用量快照失败: %v", acc.DBID, err)
			return false
		}
		return true
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := s.withUsageSnapshotWrite(acc, func() error {
		return s.db.UpdateUsageSnapshot(ctx, acc.DBID, pct7d, observedAt)
	})
	if err != nil {
		log.Printf("[账号 %d] 持久化用量快照失败: %v", acc.DBID, err)
		return false
	}
	return true
}

// withUsageSnapshotWrite serializes credential snapshot writes with the async
// frame-persist worker.
func (s *Store) withUsageSnapshotWrite(acc *Account, fn func() error) error {
	acc.usageSnapshotPersistMu.Lock()
	defer acc.usageSnapshotPersistMu.Unlock()
	return fn()
}

// UpdateAccountSubscriptionExpiresAt persists the latest subscription expiration observed from upstream.
func (s *Store) UpdateAccountSubscriptionExpiresAt(acc *Account, expiresAt time.Time) bool {
	if s == nil || acc == nil || expiresAt.IsZero() {
		return false
	}

	acc.mu.Lock()
	changed := acc.SubscriptionExpiresAt.IsZero() || !acc.SubscriptionExpiresAt.Equal(expiresAt)
	if changed {
		acc.SubscriptionExpiresAt = expiresAt
		acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
	}
	acc.mu.Unlock()
	if changed {
		s.fastSchedulerUpdate(acc)
	}

	if s.db == nil {
		return changed
	}

	formatted := expiresAt.Format(time.RFC3339)
	if !changed {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		row, err := s.db.GetAccountByID(ctx, acc.DBID)
		if err != nil {
			log.Printf("[账号 %d] 读取 subscription_expires_at 失败: %v", acc.DBID, err)
			return changed
		}
		if row.GetCredential("subscription_expires_at") == formatted {
			return changed
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.db.UpdateCredentials(ctx, acc.DBID, map[string]interface{}{"subscription_expires_at": formatted}); err != nil {
		log.Printf("[账号 %d] 持久化 subscription_expires_at 失败: %v", acc.DBID, err)
	}
	return changed
}

// StaleSubscriptionExpiry 判断「付费套餐 + 到期时间已过去」的陈旧组合。
// 订阅到期时间唯一来源是 JWT 的 chatgpt_subscription_active_until，续费后该 claim
// 不随 token 刷新更新，上游也没有能查到新到期时间的端点（wham/usage 实测不含订阅
// 字段）；而套餐真到期后上游权威 plan_type 会降回 free。因此付费套餐下已过去的
// 到期时间必为续费前的旧值，不应再当作「已过期」展示或持久化。(issue #360)
func StaleSubscriptionExpiry(planType string, expiresAt time.Time, now time.Time) bool {
	if expiresAt.IsZero() || expiresAt.After(now) {
		return false
	}
	plan := strings.ToLower(strings.TrimSpace(planType))
	return plan != "" && plan != "free" && plan != "api"
}

// OnStaleSubscriptionCleared 在陈旧到期时间被清理（推断已续费）后触发，供上层
// 立即发起一次权威订阅同步以把「待确认」尽快落成「已确认」。由 proxy 包注入。
var OnStaleSubscriptionCleared func(store *Store, acc *Account)

// ClearStaleSubscriptionExpiresAt 在观测到上游权威付费 plan_type 后清理陈旧的
// 订阅到期时间，避免账号已续费仍长期显示「已过期」。返回是否发生清理。(issue #360)
//
// 清理不再是静默抹掉：同步状态切到 pending、来源记为 plan_header、记录
// renewal_detected_at 与清理前的 last_known_status，前端据此显示「已续费 · 待确认」
// 而不是空白；随后触发一次权威同步。宽限期内（订阅提供方明确给了 grace 结束时间）
// 的已过去到期时间不算陈旧。
func (s *Store) ClearStaleSubscriptionExpiresAt(acc *Account) bool {
	if s == nil || acc == nil {
		return false
	}
	now := time.Now()
	acc.mu.Lock()
	stale := StaleSubscriptionExpiry(acc.PlanType, acc.SubscriptionExpiresAt, now)
	if stale && !acc.subscriptionMeta.GraceUntil.IsZero() && acc.subscriptionMeta.GraceUntil.After(now) {
		stale = false
	}
	var meta SubscriptionMeta
	if stale {
		lastKnown, _, _ := ComputeSubscriptionBusinessStatus(acc.SubscriptionExpiresAt, time.Time{}, now, time.Local)
		acc.SubscriptionExpiresAt = time.Time{}
		acc.subscriptionMeta.SyncState = SubscriptionSyncPending
		acc.subscriptionMeta.Source = SubscriptionSourcePlanHeader
		acc.subscriptionMeta.LastKnownStatus = lastKnown
		acc.subscriptionMeta.RenewalDetectedAt = now
		acc.subscriptionMeta.Error = ""
		acc.subscriptionMeta.GraceUntil = time.Time{}
		meta = acc.subscriptionMeta
		acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
	}
	acc.mu.Unlock()
	if !stale {
		return false
	}
	s.fastSchedulerUpdate(acc)
	log.Printf("[账号 %d] 套餐仍为付费但订阅到期时间已过去（应已续费），清理陈旧到期时间并等待权威确认", acc.DBID)
	s.persistSubscriptionMeta(acc.DBID, meta, map[string]interface{}{"subscription_expires_at": ""})
	if hook := OnStaleSubscriptionCleared; hook != nil {
		hook(s, acc)
	}
	return true
}

// UpdateAccountPlanType persists the latest Codex plan type observed from upstream headers.
func (s *Store) UpdateAccountPlanType(acc *Account, planType string) bool {
	return s.updateAccountPlanType(acc, planType, true)
}

// ObserveUsageFramePlan updates runtime routing without writing on a WS reader.
func (s *Store) ObserveUsageFramePlan(acc *Account, planType string) bool {
	return s.updateAccountPlanType(acc, planType, false)
}

func (s *Store) updateAccountPlanType(acc *Account, planType string, persist bool) bool {
	if s == nil || acc == nil {
		return false
	}
	plan := strings.ToLower(strings.TrimSpace(planType))
	if plan == "" {
		return false
	}

	acc.mu.Lock()
	changed := acc.PlanType != plan
	if changed {
		acc.PlanType = plan
		acc.usageFramePlanPending = true
		acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
	}
	acc.mu.Unlock()
	if changed {
		s.invalidateRoutingSchedulers()
		s.fastSchedulerUpdate(acc)
	}

	if s.db == nil || !persist {
		return changed
	}

	if err := s.withUsageSnapshotWrite(acc, func() error { return s.persistUsageFramePlan(acc) }); err != nil {
		log.Printf("[账号 %d] 持久化 plan_type 失败: %v", acc.DBID, err)
	}
	return changed
}

// SaveGrokFreeQuotaSnapshot 写入免费额度耗尽快照并落库（grok_free_quota 凭据），
// 429 错误体里的 tokens (actual/limit) 是该窗口的权威用量观测。
func (s *Store) SaveGrokFreeQuotaSnapshot(acc *Account, snap GrokFreeQuotaSnapshot) {
	if s == nil || acc == nil || snap.LimitTokens <= 0 {
		return
	}
	acc.SetGrokFreeQuotaSnapshot(snap)
	// 权威用量变了，调度模式的排序键随之变化。
	s.fastSchedulerUpdate(acc)
	if s.db == nil {
		return
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.db.UpdateCredentials(ctx, acc.DBID, map[string]interface{}{"grok_free_quota": string(raw)}); err != nil {
		log.Printf("[账号 %d] 持久化 grok_free_quota 失败: %v", acc.DBID, err)
	}
}

// UpdateAccountIdentity persists account identity observed from upstream usage APIs.
func (s *Store) UpdateAccountIdentity(acc *Account, email, accountID string) bool {
	if s == nil || acc == nil {
		return false
	}
	email = strings.TrimSpace(email)
	accountID = strings.TrimSpace(accountID)
	if email == "" && accountID == "" {
		return false
	}

	fields := make(map[string]interface{}, 2)
	acc.mu.Lock()
	changed := false
	if email != "" && acc.Email != email {
		acc.Email = email
		fields["email"] = email
		changed = true
	}
	if accountID != "" && acc.AccountID != accountID {
		acc.AccountID = accountID
		fields["account_id"] = accountID
		changed = true
	}
	acc.mu.Unlock()

	if s.db == nil || len(fields) == 0 {
		return changed
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.db.UpdateCredentials(ctx, acc.DBID, fields); err != nil {
		log.Printf("[账号 %d] 持久化账号身份失败: %v", acc.DBID, err)
	}
	return changed
}

// ApplyUsageLimitMetadata applies metadata returned by Codex usage_limit_reached errors.
func (s *Store) ApplyUsageLimitMetadata(acc *Account, planType string, resetAt time.Time) {
	if acc == nil {
		return
	}

	plan := strings.ToLower(strings.TrimSpace(planType))
	now := time.Now()
	fields := make(map[string]interface{})

	acc.mu.Lock()
	planChanged := plan != "" && acc.PlanType != plan
	if plan != "" {
		acc.PlanType = plan
		fields["plan_type"] = plan
	}
	if plan == "free" && !resetAt.IsZero() && resetAt.After(now) {
		acc.UsagePercent7d = 100
		acc.UsagePercent7dValid = true
		acc.Reset7dAt = resetAt
		acc.UsageUpdatedAt = now
		fields["codex_7d_used_percent"] = float64(100)
		fields["codex_7d_reset_at"] = resetAt.Format(time.RFC3339)
		fields["codex_usage_updated_at"] = now.Format(time.RFC3339)
	}
	acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
	acc.mu.Unlock()
	if planChanged {
		s.invalidateRoutingSchedulers()
	}
	s.fastSchedulerUpdate(acc)

	// free plan 的 7d 窗口重置时刻武装「到点即探」，重置一到即刷新进度条。
	if plan == "free" {
		s.WakeBoundaryProbe(resetAt)
	}

	if s.db == nil || len(fields) == 0 {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.db.UpdateCredentials(ctx, acc.DBID, fields); err != nil {
		log.Printf("[账号 %d] 持久化 usage_limit 元数据失败: %v", acc.DBID, err)
	}
}

// SetUsageProbeFunc 注册主动探针回调
func (s *Store) SetUsageProbeFunc(fn func(context.Context, *Account) error) {
	s.usageProbeMu.Lock()
	defer s.usageProbeMu.Unlock()
	s.usageProbe = fn
}

// SetUsageProbeCompletionFunc registers a callback invoked after a batch usage
// probe has fully completed. It lets read-model caches refresh only after all
// per-account state and persistence writes are visible.
func (s *Store) SetUsageProbeCompletionFunc(fn func()) {
	s.usageProbeMu.Lock()
	defer s.usageProbeMu.Unlock()
	s.usageProbeCompletion = fn
}

func (s *Store) finishUsageProbeBatch() {
	s.usageProbeBatch.Store(false)
	s.usageProbeMu.RLock()
	onComplete := s.usageProbeCompletion
	s.usageProbeMu.RUnlock()
	if onComplete != nil {
		onComplete()
	}
}

// TriggerUsageProbeForAccountAsync immediately probes one account without
// waiting for the periodic max-age sweep. ProbeUsageSnapshot sees the account
// in a limited state and starts with WHAM as the zero-cost source of truth.
func (s *Store) TriggerUsageProbeForAccountAsync(account *Account) {
	if s == nil || account == nil {
		return
	}
	s.usageProbeMu.RLock()
	probeFn := s.usageProbe
	s.usageProbeMu.RUnlock()
	if probeFn == nil || !account.TryBeginUsageProbe() {
		return
	}

	if !s.startDBBackgroundTask(func(parent context.Context) {
		defer account.FinishUsageProbe()
		ctx, cancel := context.WithTimeout(parent, 25*time.Second)
		defer cancel()
		if err := probeFn(ctx, account); err != nil {
			log.Printf("[账号 %d] Responses 限流后立即刷新 WHAM 用量失败: %v", account.DBID, err)
		}
	}) {
		account.FinishUsageProbe()
	}
}

// wsAuthVerifyMinInterval 限制同一账号 WS 鉴权验证探针的最小触发间隔，
// 避免高频 WS 上游异常关闭下反复探针。
const wsAuthVerifyMinInterval = 30 * time.Second

// VerifyAccountAuthAsync 在 WS 上游异常关闭（如 close 1008 policy violation）后，
// 异步对单个账号跑一次用量探针（wham 优先、零额度成本）。
//
// 背景：token 失效在 HTTP 通道会返回 401 → 走 applyCooldown 标记 unauthorized 冷却；
// 但在 WS 通道上游是用 close 1008 踢连接，被归类为普通 transport 失败，账号不会被封、
// 仍留在号池反复失败。这里用一次探针把"看不见的 401"补成与 HTTP 一致的处理：
// wham 探针 401 时由 /responses 回退探针裁决，回退命中 401 才 MarkCooldownWithError
// （wham 单方面 401 不定罪，避免误封 wham 恒 401 但流量可用的 codex_at 账号，issue #328）；
// 若只是内容策略/网络抖动触发的 1008，探针返回正常，不会误封。带最小间隔节流。
func (s *Store) VerifyAccountAuthAsync(account *Account) {
	if s == nil || account == nil {
		return
	}
	s.usageProbeMu.RLock()
	probeFn := s.usageProbe
	s.usageProbeMu.RUnlock()
	if probeFn == nil {
		return
	}

	now := time.Now()
	account.mu.Lock()
	if !account.lastAuthVerifyAt.IsZero() && now.Sub(account.lastAuthVerifyAt) < wsAuthVerifyMinInterval {
		account.mu.Unlock()
		return
	}
	account.lastAuthVerifyAt = now
	account.mu.Unlock()

	if !account.TryBeginUsageProbe() {
		return
	}
	if !s.startDBBackgroundTask(func(parent context.Context) {
		defer account.FinishUsageProbe()
		ctx, cancel := context.WithTimeout(parent, 25*time.Second)
		defer cancel()
		if err := probeFn(ctx, account); err != nil {
			log.Printf("[账号 %d] WS 上游异常关闭后鉴权验证探针失败: %v", account.DBID, err)
		}
	}) {
		account.FinishUsageProbe()
	}
}

// TriggerUsageProbeAsync 异步触发一次批量用量探针
func (s *Store) TriggerUsageProbeAsync() {
	if s.BackgroundInspectionPaused(time.Now()) {
		return
	}
	if !s.usageProbeBatch.CompareAndSwap(false, true) {
		return
	}

	if !s.startDBBackgroundTask(func(ctx context.Context) {
		defer s.finishUsageProbeBatch()
		s.parallelProbeUsage(ctx)
	}) {
		s.usageProbeBatch.Store(false)
	}
}

// WakeBoundaryProbe 提示「到点即探」调度器：某账号的限流冷却 / 窗口重置边界发生了变化，
// 可能出现了比当前武装更早的边界，需要重排定时器。at 为该边界时刻（IsZero 表示未知，
// 强制重排）。仅当 at 严格早于当前武装边界（或未武装）时才打扰后台 goroutine，避免
// 高频 429/流量刷新导致的无谓重排。本方法只做一次非阻塞 channel 写入，任何锁下调用都安全。
func (s *Store) WakeBoundaryProbe(at time.Time) {
	if s == nil || s.boundaryProbeWakeCh == nil {
		return
	}
	if !at.IsZero() {
		if !at.After(time.Now()) {
			return // 边界已过，交给常规巡检/探针即可
		}
		armed := s.armedBoundaryAt.Load()
		if armed != 0 && at.UnixNano() >= armed {
			return // 已有更早或同刻的唤醒计划，定时器到点后会重新扫描接管更晚的边界
		}
	}
	select {
	case s.boundaryProbeWakeCh <- struct{}{}:
	default:
	}
}

// armNextBoundaryProbe 扫描所有账号，找出最近的「到点即探」边界并把 timer 重排到该时刻
// （加 probeBoundaryLag 滞后）。无待处理边界时停表。只在后台刷新 goroutine 内调用
// （该 goroutine 不持有任何账号锁，故此处逐账号取 RLock 不会死锁）。
func (s *Store) armNextBoundaryProbe(timer *time.Timer) {
	now := time.Now()
	accounts := s.accountSnapshotAccounts()

	var next time.Time
	for _, acc := range accounts {
		if t, ok := acc.nextProbeBoundary(now); ok {
			if next.IsZero() || t.Before(next) {
				next = t
			}
		}
	}

	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
	if next.IsZero() {
		s.armedBoundaryAt.Store(0)
		return
	}
	s.armedBoundaryAt.Store(next.UnixNano())
	d := time.Until(next) + probeBoundaryLag
	if d < 0 {
		d = probeBoundaryLag
	}
	timer.Reset(d)
}

// TriggerRecoveryProbeAsync 异步触发一次封禁账号恢复探测
func (s *Store) TriggerRecoveryProbeAsync() {
	if s.BackgroundInspectionPaused(time.Now()) {
		return
	}
	if s.GetLazyMode() {
		return
	}
	if !s.recoveryProbeBatch.CompareAndSwap(false, true) {
		return
	}

	if !s.startDBBackgroundTask(func(ctx context.Context) {
		defer s.recoveryProbeBatch.Store(false)
		s.parallelRecoveryProbe(ctx)
	}) {
		s.recoveryProbeBatch.Store(false)
	}
}

// TriggerAutoCleanupAsync 异步触发一次自动清理巡检
func (s *Store) TriggerAutoCleanupAsync() {
	if !s.autoCleanupBatch.CompareAndSwap(false, true) {
		return
	}

	if !s.startDBBackgroundTask(func(ctx context.Context) {
		defer s.autoCleanupBatch.Store(false)
		s.runAutoCleanupSweep(ctx)
	}) {
		s.autoCleanupBatch.Store(false)
	}
}

func (s *Store) runAutoCleanupSweep(ctx context.Context) {
	if !s.GetAutoCleanUnauthorized() && !s.GetAutoCleanRateLimited() && !s.GetAutoCleanError() {
		return
	}

	cleanupCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	cleanedUnauthorized := 0
	cleanedRateLimited := 0
	cleanedError := 0

	if s.GetAutoCleanUnauthorized() {
		cleanedUnauthorized = s.CleanByRuntimeStatus(cleanupCtx, "unauthorized")
	}
	if s.GetAutoCleanRateLimited() {
		cleanedRateLimited = s.CleanByRuntimeStatus(cleanupCtx, "rate_limited")
	}
	if s.GetAutoCleanError() {
		cleanedError = s.CleanByRuntimeStatus(cleanupCtx, "error")
	}

	if cleanedUnauthorized > 0 || cleanedRateLimited > 0 || cleanedError > 0 {
		log.Printf("自动清理完成: unauthorized=%d, rate_limited=%d, error=%d", cleanedUnauthorized, cleanedRateLimited, cleanedError)
	}
}

// CleanFullUsageAccounts 清理用量达到 100% 的账号（跳过正在处理请求的账号）
func (s *Store) CleanFullUsageAccounts(ctx context.Context) int {
	accounts := s.accountSnapshotAccounts()
	cleaned := 0

	for _, acc := range accounts {
		if acc == nil {
			continue
		}

		// 锁定账号跳过自动清理
		if atomic.LoadInt32(&acc.Locked) == 1 {
			continue
		}

		// 跳过正在处理请求的账号
		if acc.ActiveRequests.Load() > 0 {
			continue
		}

		// 用量窗口对该账号仅作展示参考时（忽略用量限制/重置券跳过窗口），
		// 快照不构成"账号已耗尽"的依据，不做自动清理。
		if acc.SkipsUsageWindowLimits() {
			continue
		}

		// 检查用量是否 >= 100%
		pct, valid := acc.GetUsagePercent7d()
		if !valid || pct < 100.0 {
			continue
		}

		if s.db != nil {
			if err := s.db.SoftDeleteAccount(ctx, acc.DBID); err != nil {
				log.Printf("[账号 %d] 清理用量满账号失败: %v", acc.DBID, err)
				continue
			}
		}

		s.RemoveAccount(acc.DBID)
		log.Printf("[账号 %d] 用量 %.1f%% 已满，已自动清理 (email=%s)", acc.DBID, pct, acc.Email)
		if s.db != nil {
			if err := s.db.InsertAccountEvent(ctx, acc.DBID, "deleted", "clean_full_usage"); err != nil {
				log.Printf("[账号 %d] 记录满用量清理事件失败: %v", acc.DBID, err)
			}
		}
		cleaned++
	}

	if cleaned > 0 {
		log.Printf("用量清理完成: 共清理 %d 个满用量账号", cleaned)
	}
	return cleaned
}

// CleanExpiredAccounts 清理加入号池超过指定时长的账号（不管是否被调用过）
// 批量操作优化：先收集所有过期 ID，再一次性完成数据库更新和内存移除
func (s *Store) CleanExpiredAccounts(ctx context.Context, maxAge time.Duration) int {
	accounts := s.accountSnapshotAccounts()
	now := time.Now()
	cutoff := now.Add(-maxAge).UnixNano()

	// 1. 收集所有需要清理的账号 ID
	var expiredIDs []int64
	var skipNoAddedAt, skipNotExpired, skipActive, skipProven int
	for _, acc := range accounts {
		if acc == nil {
			continue
		}
		// 锁定账号跳过自动清理
		if atomic.LoadInt32(&acc.Locked) == 1 {
			continue
		}
		addedAt := acc.AddedAt.Load()
		if addedAt == 0 {
			skipNoAddedAt++
			continue
		}
		if addedAt > cutoff {
			skipNotExpired++
			continue
		}
		if acc.ActiveRequests.Load() > 0 {
			skipActive++
			continue
		}
		// 成功请求超过 10 次的账号保留，不做过期清理
		if acc.TotalRequests.Load() > 10 {
			skipProven++
			continue
		}
		expiredIDs = append(expiredIDs, acc.DBID)
	}

	log.Printf("过期清理扫描: 总数=%d, 待清理=%d, 跳过(无时间=%d, 未过期=%d, 处理中=%d, 已验证=%d)",
		len(accounts), len(expiredIDs), skipNoAddedAt, skipNotExpired, skipActive, skipProven)

	if len(expiredIDs) == 0 {
		return 0
	}

	log.Printf("过期清理: 发现 %d 个超时账号，开始批量处理", len(expiredIDs))

	// 2. 批量更新数据库状态
	if s.db != nil {
		if err := s.db.BatchSoftDeleteAccounts(ctx, expiredIDs); err != nil {
			log.Printf("过期清理: 批量更新数据库失败: %v，回退逐条处理", err)
			return s.cleanExpiredFallback(ctx, expiredIDs)
		}
	}

	// 3. 批量从内存池移除
	s.RemoveAccounts(expiredIDs)

	// 4. 批量写入事件日志；清理本身已在后台任务中运行，保持同一生命周期。
	if s.db != nil {
		if err := s.db.BatchInsertAccountEvents(ctx, expiredIDs, "deleted", "clean_expired"); err != nil {
			log.Printf("过期清理: 记录批量事件失败: %v", err)
		}
	}

	log.Printf("过期清理完成: 共清理 %d 个超时账号", len(expiredIDs))
	return len(expiredIDs)
}

// cleanExpiredFallback 批量操作失败时逐条回退处理
func (s *Store) cleanExpiredFallback(ctx context.Context, ids []int64) int {
	cleaned := 0
	for _, id := range ids {
		if err := s.db.SoftDeleteAccount(ctx, id); err != nil {
			log.Printf("[账号 %d] 过期清理失败: %v", id, err)
			continue
		}
		s.RemoveAccount(id)
		if err := s.db.InsertAccountEvent(ctx, id, "deleted", "clean_expired"); err != nil {
			log.Printf("[账号 %d] 记录过期清理事件失败: %v", id, err)
		}
		cleaned++
	}
	if cleaned > 0 {
		log.Printf("过期清理(回退): 共清理 %d 个超时账号", cleaned)
	}
	return cleaned
}

// RemoveAccounts 批量从内存池移除账号（一次加锁、一次遍历，避免 O(n²)）
func (s *Store) RemoveAccounts(dbIDs []int64) {
	if len(dbIDs) == 0 {
		return
	}

	s.accountMutationMu.Lock()
	defer s.accountMutationMu.Unlock()

	removeSet := make(map[int64]struct{}, len(dbIDs))
	for _, id := range dbIDs {
		removeSet[id] = struct{}{}
	}

	removedIDs := make([]int64, 0, len(removeSet))
	s.mu.Lock()
	kept := s.accounts[:0]
	for _, acc := range s.accounts {
		if _, remove := removeSet[acc.DBID]; remove {
			removedIDs = append(removedIDs, acc.DBID)
		} else {
			kept = append(kept, acc)
		}
	}
	s.accounts = kept
	s.rebuildAccountIndex()
	s.publishAccountSnapshot(s.accounts)
	s.mu.Unlock()

	refreshScheduler := s.GetRefreshScheduler()
	for _, dbID := range removedIDs {
		s.fastSchedulerRemove(dbID)
		if refreshScheduler != nil {
			refreshScheduler.CancelTask(dbID)
		}
	}
	s.invalidateRoutingSchedulers()
}

func (s *Store) parallelProbeUsage(ctx context.Context) {
	s.parallelProbeUsageWith(ctx, s.GetUsageProbeMaxAge())
}

// parallelProbeUsageWith 以指定 maxAge 阈值执行一次批量用量探针。
// maxAge<=0 时视为"立即探针"——只要账号能跑就刷一次。
func (s *Store) parallelProbeUsageWith(ctx context.Context, maxAge time.Duration) {
	if maxAge > 0 && s.BackgroundInspectionPaused(time.Now()) {
		return
	}
	s.usageProbeMu.RLock()
	probeFn := s.usageProbe
	s.usageProbeMu.RUnlock()
	if probeFn == nil {
		return
	}

	accounts := s.accountSnapshotAccounts()

	sem := make(chan struct{}, s.GetUsageProbeConcurrency())
	var wg sync.WaitGroup

	for _, acc := range accounts {
		if !acc.NeedsUsageProbe(maxAge) {
			continue
		}
		if !acc.TryBeginUsageProbe() {
			continue
		}

		wg.Add(1)
		sem <- struct{}{}
		go func(account *Account) {
			defer wg.Done()
			defer func() { <-sem }()
			defer account.FinishUsageProbe()
			if maxAge > 0 && s.BackgroundInspectionPaused(time.Now()) {
				return
			}

			probeCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
			defer cancel()
			if err := probeFn(probeCtx, account); err != nil {
				log.Printf("[账号 %d] 用量探针失败: %v", account.DBID, err)
			}
		}(acc)
	}

	wg.Wait()
}

// TriggerUsageProbeForceAsync 异步触发一次"无视缓存阈值"的批量用量探针。
// 用于管理端手动刷新场景。
func (s *Store) TriggerUsageProbeForceAsync() {
	if !s.usageProbeBatch.CompareAndSwap(false, true) {
		return
	}

	if !s.startDBBackgroundTask(func(ctx context.Context) {
		defer s.finishUsageProbeBatch()
		s.parallelProbeUsageWith(ctx, 0)
	}) {
		s.usageProbeBatch.Store(false)
	}
}

func (s *Store) parallelRecoveryProbe(ctx context.Context) {
	if s.BackgroundInspectionPaused(time.Now()) {
		return
	}
	s.usageProbeMu.RLock()
	probeFn := s.usageProbe
	s.usageProbeMu.RUnlock()
	if probeFn == nil {
		return
	}

	accounts := s.accountSnapshotAccounts()

	sem := make(chan struct{}, 2)
	var wg sync.WaitGroup

	for _, acc := range accounts {
		if !acc.NeedsRecoveryProbe(s.GetRecoveryProbeInterval()) {
			continue
		}
		if !acc.TryBeginRecoveryProbe() {
			continue
		}

		wg.Add(1)
		sem <- struct{}{}
		go func(account *Account) {
			defer wg.Done()
			defer func() { <-sem }()
			defer account.FinishRecoveryProbe()
			if s.BackgroundInspectionPaused(time.Now()) {
				return
			}

			probeCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			account.mu.RLock()
			codex401 := account.hasCodexAuthorizationCooldownLocked()
			account.mu.RUnlock()
			if codex401 {
				s.probeCodexAuthorization(probeCtx, account, probeFn)
				return
			}

			if account.NeedsRefresh() {
				if err := s.refreshAccount(probeCtx, account); err != nil {
					log.Printf("[账号 %d] 恢复探测前刷新失败: %v", account.DBID, err)
				}
			}

			if err := probeFn(probeCtx, account); err != nil {
				log.Printf("[账号 %d] 恢复探测失败: %v", account.DBID, err)
			} else {
				account.mu.Lock()
				// A 401 observed during a legacy probe still needs dedicated evidence.
				if account.hasCodexAuthorizationCooldownLocked() {
					account.mu.Unlock()
					return
				}
				// 用量已耗尽的账号不重置状态
				if account.usageExhaustedLocked() {
					account.mu.Unlock()
					log.Printf("[账号 %d] 恢复探测成功但用量已耗尽，保持当前状态", account.DBID)
				} else {
					// 探测成功：将账号从 banned 升级到 warm，给予重新调度的机会
					atomic.StoreInt32(&account.Disabled, 0) // 清除原子禁用标志
					if account.HealthTier == HealthTierBanned {
						account.HealthTier = HealthTierWarm
						account.SchedulerScore = 80
						account.FailureStreak = 0
						account.SuccessStreak = 1
						account.LastSuccessAt = time.Now()
						if account.Status == StatusCooldown {
							account.Status = StatusReady
							account.CooldownUtil = time.Time{}
							account.CooldownReason = ""
						}
						account.recomputeSchedulerLocked(s.maxConcurrency.Load())
						log.Printf("[账号 %d] 恢复探测成功！已从 banned 升级到 warm", account.DBID)
					}
					account.mu.Unlock()
					// 清理数据库冷却状态
					s.persistAccountCooldownState(account, true, false)
				}
			}
		}(acc)
	}

	wg.Wait()
}

// RefreshSingle 刷新单个账号（供 admin handler 调用）
func (s *Store) RefreshSingle(ctx context.Context, dbID int64) error {
	s.mu.RLock()
	var target *Account
	for _, acc := range s.accounts {
		if acc.DBID == dbID {
			target = acc
			break
		}
	}
	s.mu.RUnlock()

	if target == nil {
		return fmt.Errorf("账号 %d 不存在", dbID)
	}
	if target.IsAntigravityAPI() {
		return fmt.Errorf("Antigravity 账号请使用专用配额刷新")
	}
	return s.refreshAccountForced(ctx, target)
}

// RefreshGrokAccountByID refreshes an explicitly addressed Grok account even
// when it is dispatch-paused. Administrative synchronization and isolated
// acceptance need this path so an archived disabled account can rotate an
// expired refresh token without first entering the scheduler pool.
func (s *Store) RefreshGrokAccountByID(ctx context.Context, dbID int64) error {
	if s == nil || s.db == nil || dbID <= 0 {
		return fmt.Errorf("账号 %d 不存在", dbID)
	}
	if account := s.FindByID(dbID); account != nil {
		if !account.IsGrokAPI() {
			return fmt.Errorf("账号 %d 不是 Grok 账号", dbID)
		}
		return s.refreshGrokAccount(ctx, account, true)
	}
	account, err := s.BuildTransientAccountByID(ctx, dbID)
	if err != nil {
		return err
	}
	if !account.IsGrokAPI() {
		return fmt.Errorf("账号 %d 不是 Grok 账号", dbID)
	}
	account.mu.Lock()
	account.grokRuntimeSink = s
	account.mu.Unlock()
	return s.refreshGrokAccount(ctx, account, true)
}

// BuildGrokAdministrativeAccountByID returns a database-backed, non-scheduled
// account view. It is used when a disabled archive entry must be synchronized
// or capability-probed explicitly. Runtime observations still use the normal
// generation-fenced Store sink, but the account is never added to dispatch.
func (s *Store) BuildGrokAdministrativeAccountByID(ctx context.Context, dbID int64) (*Account, error) {
	if s == nil || s.db == nil || dbID <= 0 {
		return nil, fmt.Errorf("账号 %d 不存在", dbID)
	}
	account, err := s.BuildTransientAccountByID(ctx, dbID)
	if err != nil {
		return nil, err
	}
	if !account.IsGrokAPI() {
		return nil, fmt.Errorf("账号 %d 不是 Grok 账号", dbID)
	}
	account.mu.Lock()
	account.grokRuntimeSink = s
	account.mu.Unlock()
	return account, nil
}

// RefreshSingleAsync performs a forced refresh under the database lifecycle.
// It is intended for detached recovery paths such as an upstream 401 handler.
func (s *Store) RefreshSingleAsync(dbID int64) {
	if s == nil || dbID <= 0 {
		return
	}
	s.startDBBackgroundTask(func(parent context.Context) {
		ctx, cancel := context.WithTimeout(parent, 30*time.Second)
		defer cancel()
		if err := s.RefreshSingle(ctx, dbID); err != nil {
			log.Printf("[账号 %d] 异步强制刷新失败: %v", dbID, err)
		}
	})
}

// AccountCount 返回账号数量
func (s *Store) AccountCount() int {
	return len(s.accountSnapshotAccounts())
}

// AvailableCount 返回可用账号数量
func (s *Store) AvailableCount() int {
	count := 0
	lazy := s.GetLazyMode()
	for _, acc := range s.accountSnapshotAccounts() {
		if (lazy && s.accountLazySelectable(acc)) || (!lazy && acc.IsAvailable()) {
			count++
		}
	}
	return count
}

// HealthCountsNonBlocking returns best-effort account counts without waiting on
// hot request-path locks. It is intended for liveness endpoints.
func (s *Store) HealthCountsNonBlocking() (available int, total int, complete bool) {
	if s == nil {
		return 0, 0, true
	}
	if !s.mu.TryRLock() {
		return -1, -1, false
	}
	s.mu.RUnlock()
	accounts := s.accountSnapshotAccounts()

	complete = true
	total = len(accounts)
	now := time.Now()
	lazy := s.GetLazyMode()
	for _, acc := range accounts {
		if acc == nil {
			continue
		}
		if atomic.LoadInt32(&acc.Disabled) != 0 || (atomic.LoadInt32(&acc.DispatchPaused) != 0 || atomic.LoadInt32(&acc.IntelligencePaused) != 0) {
			continue
		}
		if !acc.mu.TryRLock() {
			complete = false
			continue
		}
		// Mirror AvailableCount: lazy mode accepts refresh/session-token-only
		// accounts that hydrate on demand, otherwise a healthy lazy pool would
		// report zero available.
		if (lazy && acc.lazySelectableLocked(now)) || (!lazy && acc.isAvailableLocked(now)) {
			available++
		}
		acc.mu.RUnlock()
	}
	return available, total, complete
}

// Accounts 返回所有账号（用于统计）
func (s *Store) Accounts() []*Account {
	accounts := s.accountSnapshotAccounts()
	result := make([]*Account, len(accounts))
	copy(result, accounts)
	return result
}

// ==================== 并行刷新 ====================

// parallelRefreshAll 并行刷新所有需要刷新的账号（Worker Pool，并发度 10）
func (s *Store) parallelRefreshAll(ctx context.Context) {
	if s.BackgroundInspectionPaused(time.Now()) {
		return
	}
	accounts := s.accountSnapshotAccounts()

	sem := make(chan struct{}, 10)
	var wg sync.WaitGroup

	lazyMode := s.GetLazyMode()
	codexKeepalive := !lazyMode || s.GetCodexOAuthKeepalive()
	claudeKeepalive := !lazyMode || s.GetClaudeOAuthKeepalive()
	for i, acc := range accounts {
		if !s.shouldBackgroundRefreshForPolicy(acc, lazyMode, codexKeepalive, claudeKeepalive) {
			continue
		}

		wg.Add(1)
		sem <- struct{}{}
		go func(idx int, account *Account) {
			defer wg.Done()
			defer func() { <-sem }()
			if s.BackgroundInspectionPaused(time.Now()) {
				return
			}

			if err := s.refreshAccount(ctx, account); err != nil {
				log.Printf("[账号 %d] 刷新失败: %v", idx+1, err)
			} else {
				log.Printf("[账号 %d] 刷新成功: email=%s", idx+1, account.Email)
			}
		}(i, acc)
	}
	wg.Wait()
}

func (s *Store) refreshAccount(ctx context.Context, acc *Account) error {
	return s.refreshAccountWithOptions(ctx, acc, false)
}

func (s *Store) refreshAccountForced(ctx context.Context, acc *Account) error {
	return s.refreshAccountWithOptions(ctx, acc, true)
}

// refreshAccountWithOptions 刷新单个账号的 AT（带缓存锁与 token 缓存）
func (s *Store) refreshAccountWithOptions(ctx context.Context, acc *Account, forceRefresh bool) error {
	if acc.IsAntigravityAPI() {
		acc.mu.RLock()
		apiKey := strings.TrimSpace(acc.APIKey)
		acc.mu.RUnlock()
		if apiKey != "" {
			return nil
		}
		return s.RefreshAntigravityAccount(ctx, acc)
	}
	// Grok 账号走 auth.x.ai 的 OAuth 刷新流程，与 ChatGPT 的 RT 刷新完全不同。
	if acc.IsGrokAPI() {
		return s.refreshGrokAccount(ctx, acc, forceRefresh)
	}
	// Claude Code OAuth 账号走 platform.claude.com 的 RT 刷新，请求体与端点均与
	// ChatGPT 不同，单独处理。对所有非 claude 账号此分支恒不进入。
	if acc.IsClaudeOAuth() {
		return s.refreshClaudeAccount(ctx, acc, forceRefresh)
	}
	if acc.IsKiro() {
		return s.refreshKiroAccount(ctx, acc, forceRefresh)
	}
	if acc.IsOpenCode() {
		return nil
	}
	return s.refreshCodexAccount(ctx, acc, forceRefresh)
}

func antigravityCredentialFromStoreRow(row *database.AccountRow) AntigravityCredential {
	if row == nil {
		return AntigravityCredential{}
	}
	credential := AntigravityCredential{
		AccessToken: row.GetCredential("access_token"), RefreshToken: row.GetCredential("refresh_token"),
		IDToken: row.GetCredential("id_token"), Email: row.GetCredential("email"),
		Name: row.GetCredential("name"), AvatarURL: row.GetCredential("avatar_url"),
		ProjectID: row.GetCredential("project_id"), OAuthClientKey: row.GetCredential("oauth_client_key"),
		ClientID: row.GetCredential("antigravity_client_id"), ClientSecret: row.GetCredential("antigravity_client_secret"),
		Scope: row.GetCredential("oauth_scope"), UserProjectID: row.GetCredential(AntigravityUserProjectIDCredentialKey),
	}
	credential.ExpiresAt = parseOAuthCredentialExpiry(row.GetCredential("expires_at"))
	return credential
}

func antigravityRefreshModels(result AntigravitySyncResult) []string {
	return AntigravityDiscoveredModels(result.Quota)
}

// Keep the complete raw catalog in the quota snapshot, but never publish IDs
// explicitly marked internal by the provider into the dispatch model list.
func AntigravityDiscoveredModels(quota AntigravityQuotaSnapshot) []string {
	internal := make(map[string]bool)
	for _, id := range quota.InternalModelIDs {
		internal[strings.ToLower(strings.TrimSpace(id))] = true
	}
	models := append([]string(nil), quota.CatalogModelIDs...)
	for _, model := range quota.CatalogModels {
		models = append(models, model.ModelID)
	}
	for _, model := range quota.Models {
		if id := strings.TrimSpace(model.ModelID); id != "" {
			models = append(models, id)
		}
	}
	visible := models[:0]
	for _, id := range models {
		if !internal[strings.ToLower(strings.TrimSpace(id))] {
			visible = append(visible, id)
		}
	}
	return normalizeModelList(visible)
}

func antigravityCredentialRotated(row *database.AccountRow, credential AntigravityCredential) bool {
	if row == nil || strings.TrimSpace(credential.AccessToken) == "" {
		return false
	}
	return strings.TrimSpace(credential.AccessToken) != strings.TrimSpace(row.GetCredential("access_token")) ||
		(strings.TrimSpace(credential.RefreshToken) != "" && strings.TrimSpace(credential.RefreshToken) != strings.TrimSpace(row.GetCredential("refresh_token"))) ||
		strings.TrimSpace(credential.IDToken) != strings.TrimSpace(row.GetCredential("id_token"))
}

const (
	antigravityIdentityRevalidationErrorPrefix         = "Antigravity credential rotated before Google identity could be reverified"
	antigravityPermanentRefreshErrorCredentialKey      = "antigravity_permanent_refresh_error"
	antigravityPendingRevalidationAccountCredentialKey = "antigravity_pending_revalidation_account_id"
)

// antigravityRowNeedsIdentityRevalidation 判断持久化账号行是否因换票后 /userinfo 未能
// 完成身份复验而处于待复验隔离状态（且非永久刷新失败）。
func antigravityRowNeedsIdentityRevalidation(row *database.AccountRow) bool {
	if row == nil {
		return false
	}
	syncErr := strings.TrimSpace(row.GetCredential("antigravity_sync_error"))
	if !strings.HasPrefix(syncErr, antigravityIdentityRevalidationErrorPrefix) {
		return false
	}
	if permanentErr := strings.TrimSpace(row.GetCredential(antigravityPermanentRefreshErrorCredentialKey)); permanentErr != "" && permanentErr == syncErr {
		return false
	}
	return true
}

// antigravityRowHasPrincipalTransitionFence 判断持久化账号行是否正处于跨 Google 主体
// 变更隔离状态（需管理端执行身份替换同步）。
func antigravityRowHasPrincipalTransitionFence(row *database.AccountRow) bool {
	if row == nil {
		return false
	}
	syncErr := strings.ToLower(strings.TrimSpace(row.GetCredential("antigravity_sync_error")))
	return strings.Contains(syncErr, "changed google principal")
}

// antigravityPriorSubjectID 提取账号在进入待复验或跨主体隔离前已确认的原始 Google 主体 ID。
// 当账号处于待复验或跨主体隔离状态时，优先读取 antigravity_pending_revalidation_account_id
// （含 "unknown" 哨兵），避免隔离期间写入的临时 account_id 在再次刷新时自证通过。
func antigravityPriorSubjectID(row *database.AccountRow) string {
	if row == nil {
		return ""
	}
	if antigravityRowNeedsIdentityRevalidation(row) || antigravityRowHasPrincipalTransitionFence(row) {
		if pending := strings.TrimSpace(row.GetCredential(antigravityPendingRevalidationAccountCredentialKey)); pending != "" {
			return pending
		}
	}
	return firstNonEmpty(
		row.GetCredential("account_id"),
		row.GetCredential(antigravityPendingRevalidationAccountCredentialKey),
	)
}

// antigravitySubjectCredentialFamilyID 按 Google 主体 ID (sub) 计算标准凭据家族哈希。
func antigravitySubjectCredentialFamilyID(profileID string) string {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("antigravity-credential-v1\x00google-sub\x00" + profileID))
	return "ag_" + hex.EncodeToString(sum[:])
}

// antigravityRowMatchesSubjectFamily 判断账号持久化的 credential_family_id 是否已经
// 绑定到指定的 Google 主体 profileID。
func antigravityRowMatchesSubjectFamily(row *database.AccountRow, profileID string) bool {
	if row == nil {
		return false
	}
	expected := antigravitySubjectCredentialFamilyID(profileID)
	if expected == "" {
		return false
	}
	familyID := firstNonEmpty(row.CredentialFamilyID, row.GetCredential("credential_family_id"))
	return strings.EqualFold(familyID, expected)
}

// antigravityIdentityTransitionTarget 判定当前同步结果是否发生了跨主体迁移或无法确认
// 先前主体，返回需要记录的原主体描述与是否需要转入管理端身份同步隔离。
func antigravityIdentityTransitionTarget(row *database.AccountRow, nextID string) (string, bool) {
	nextID = strings.TrimSpace(nextID)
	if nextID == "" {
		return "", false
	}
	previousID := antigravityPriorSubjectID(row)
	if (previousID == "" || previousID == "unknown") && antigravityRowMatchesSubjectFamily(row, nextID) {
		previousID = nextID
	}
	if previousID == "unknown" {
		return "unknown", true
	}
	if previousID != "" && previousID != nextID {
		return previousID, true
	}
	if previousID == "" && (antigravityRowNeedsIdentityRevalidation(row) || antigravityRowHasPrincipalTransitionFence(row)) {
		return "unknown", true
	}
	return previousID, false
}

func antigravityRefreshCredentialUpdates(row *database.AccountRow, result AntigravitySyncResult, syncErr error) (map[string]any, error) {
	credential := result.Credential
	updates := map[string]any{
		"upstream_type": UpstreamAntigravity,
		"access_token":  strings.TrimSpace(credential.AccessToken), "refresh_token": strings.TrimSpace(credential.RefreshToken),
		"id_token": strings.TrimSpace(credential.IDToken), "oauth_client_key": strings.TrimSpace(credential.OAuthClientKey),
		"antigravity_client_id": strings.TrimSpace(credential.ClientID), "antigravity_client_secret": strings.TrimSpace(credential.ClientSecret),
		"oauth_scope": strings.TrimSpace(credential.Scope),
		antigravityPermanentRefreshErrorCredentialKey: "",
		"antigravity_last_sync_attempt_at":            time.Now().UTC().Format(time.RFC3339),
	}
	if credential.ExpiresAt.IsZero() {
		updates["expires_at"] = ""
	} else {
		updates["expires_at"] = credential.ExpiresAt.UTC().Format(time.RFC3339)
	}
	previousID := antigravityPriorSubjectID(row)
	nextID := strings.TrimSpace(result.Profile.ID)
	if priorLabel, transitioned := antigravityIdentityTransitionTarget(row, nextID); transitioned {
		// A rotated RT must not be lost, but it is equally unsafe to publish the
		// new principal under the old project/catalog. Persist the new token
		// generation in a quarantined shape; the administrative identity sync can
		// then establish the replacement family and authoritative snapshots.
		transitionErr := fmt.Sprintf("Antigravity refresh changed Google principal from %s to %s; administrative identity sync required", priorLabel, nextID)
		updates["account_id"] = nextID
		updates[antigravityPendingRevalidationAccountCredentialKey] = priorLabel
		updates["email"] = strings.TrimSpace(result.Profile.Email)
		updates["name"] = strings.TrimSpace(result.Profile.Name)
		updates["avatar_url"] = strings.TrimSpace(result.Profile.Picture)
		updates["verified_email"] = result.Profile.VerifiedEmail
		updates["project_id"] = ""
		updates["plan_type"] = ""
		updates["models"] = []string{}
		updates["antigravity_quota"] = ""
		updates["antigravity_permissions"] = ""
		updates["antigravity_entitlements"] = ""
		updates["antigravity_last_synced_at"] = ""
		updates["antigravity_sync_error"] = transitionErr
		updates["antigravity_sync_warning"] = result.Warning
		return updates, nil
	}
	if syncErr != nil {
		if antigravityRowHasPrincipalTransitionFence(row) {
			existingFence := strings.TrimSpace(row.GetCredential("antigravity_sync_error"))
			updates[antigravityPendingRevalidationAccountCredentialKey] = firstNonEmpty(previousID, "unknown")
			updates["project_id"] = ""
			updates["plan_type"] = ""
			updates["models"] = []string{}
			updates["antigravity_quota"] = ""
			updates["antigravity_permissions"] = ""
			updates["antigravity_entitlements"] = ""
			updates["antigravity_capabilities"] = ""
			updates["antigravity_capability_last_probe_at"] = ""
			updates["antigravity_catalog_source"] = ""
			updates["antigravity_catalog_verified"] = false
			updates["antigravity_last_synced_at"] = ""
			updates["antigravity_sync_error"] = existingFence
			updates["antigravity_sync_warning"] = result.Warning
			return updates, nil
		}
		profileVerified := result.Profile.VerifiedEmail && strings.TrimSpace(result.Profile.ID) != "" && strings.TrimSpace(result.Profile.Email) != ""
		if (antigravityCredentialRotated(row, credential) && !profileVerified) || antigravityRowNeedsIdentityRevalidation(row) {
			// A rotating refresh token may belong to a different Google principal.
			// Keep the newly issued token durable, but never publish it with the
			// prior subject's project, catalog, quota, or capability proof.
			quarantineErr := antigravityIdentityRevalidationErrorPrefix + ": " + syncErr.Error()
			updates["account_id"] = ""
			updates[antigravityPendingRevalidationAccountCredentialKey] = firstNonEmpty(previousID, "unknown")
			updates["email"] = ""
			updates["name"] = ""
			updates["avatar_url"] = ""
			updates["verified_email"] = false
			updates["project_id"] = ""
			updates["plan_type"] = ""
			updates["models"] = []string{}
			updates["antigravity_quota"] = ""
			updates["antigravity_permissions"] = ""
			updates["antigravity_entitlements"] = ""
			updates["antigravity_capabilities"] = ""
			updates["antigravity_capability_last_probe_at"] = ""
			updates["antigravity_catalog_source"] = ""
			updates["antigravity_catalog_verified"] = false
			updates["antigravity_last_synced_at"] = ""
			updates["antigravity_sync_error"] = quarantineErr
			updates["antigravity_sync_warning"] = result.Warning
			return updates, nil
		}
		updates["antigravity_sync_error"] = syncErr.Error()
		updates["antigravity_sync_warning"] = result.Warning
		return updates, nil
	}
	if strings.TrimSpace(credential.AccessToken) == "" {
		return nil, fmt.Errorf("Antigravity refresh returned no access token")
	}
	quota, err := json.Marshal(result.Quota)
	if err != nil {
		return nil, err
	}
	updates["account_id"] = strings.TrimSpace(result.Profile.ID)
	updates[antigravityPendingRevalidationAccountCredentialKey] = ""
	updates["email"] = strings.TrimSpace(result.Profile.Email)
	updates["name"] = strings.TrimSpace(result.Profile.Name)
	updates["avatar_url"] = strings.TrimSpace(result.Profile.Picture)
	updates["verified_email"] = result.Profile.VerifiedEmail
	updates["models"] = antigravityRefreshModels(result)
	updates["antigravity_quota"] = string(quota)
	updates["antigravity_sync_error"] = ""
	updates["antigravity_sync_warning"] = result.Warning
	lastSyncedAt := result.Quota.UpdatedAt
	if lastSyncedAt.IsZero() {
		lastSyncedAt = time.Now().UTC()
	}
	updates["antigravity_last_synced_at"] = lastSyncedAt.UTC().Format(time.RFC3339)
	if result.EntitlementsObserved {
		permissions, marshalErr := json.Marshal(result.Entitlements)
		if marshalErr != nil {
			return nil, marshalErr
		}
		updates["project_id"] = strings.TrimSpace(result.Entitlements.ProjectID)
		updates["plan_type"] = strings.TrimSpace(result.Entitlements.EffectiveTier)
		updates["antigravity_permissions"] = string(permissions)
		updates["antigravity_entitlements"] = string(permissions)
	}
	return updates, nil
}

func antigravityRowHasFreshAccess(row *database.AccountRow, previousAccessToken string) bool {
	if row == nil {
		return false
	}
	accessToken := strings.TrimSpace(row.GetCredential("access_token"))
	if accessToken == "" || accessToken == strings.TrimSpace(previousAccessToken) || strings.TrimSpace(row.GetCredential("project_id")) == "" {
		return false
	}
	expiresAt := parseOAuthCredentialExpiry(row.GetCredential("expires_at"))
	return expiresAt.IsZero() || expiresAt.After(time.Now().Add(30*time.Second))
}

func (s *Store) publishAntigravityRuntimeRow(acc *Account, row *database.AccountRow) {
	if s == nil || acc == nil || row == nil {
		return
	}
	credential := antigravityCredentialFromStoreRow(row)
	models := normalizeModelList(row.GetCredentialStringSlice("models"))
	hardReason, permanentRefresh := antigravityPersistedHardFence(row)
	now := time.Now()

	acc.mu.Lock()
	acc.CredentialGeneration = row.CredentialGeneration
	acc.CredentialFamilyID = strings.TrimSpace(row.CredentialFamilyID)
	acc.UpstreamType = strings.TrimSpace(row.GetCredential("upstream_type"))
	acc.APIKey = strings.TrimSpace(row.GetCredential("api_key"))
	acc.AccessToken = strings.TrimSpace(credential.AccessToken)
	acc.RefreshToken = strings.TrimSpace(credential.RefreshToken)
	acc.SessionToken = strings.TrimSpace(credential.IDToken)
	acc.ExpiresAt = credential.ExpiresAt
	acc.AccountID = strings.TrimSpace(row.GetCredential("account_id"))
	acc.Email = strings.TrimSpace(row.GetCredential("email"))
	acc.PlanType = strings.TrimSpace(row.GetCredential("plan_type"))
	planKey := antigravityPlanKeyFromRow(row)
	planKeyChanged := acc.AntigravityPlanKey != planKey
	acc.AntigravityPlanKey = planKey
	acc.AntigravityProjectID = strings.TrimSpace(row.GetCredential("project_id"))
	acc.Models = models
	acc.ProxyURL = strings.TrimSpace(row.ProxyURL)
	acc.AntigravityHardBlocked = hardReason != ""
	acc.AntigravityHardBlockReason = hardReason
	acc.applyAntigravityQuotaSchedulingLocked(row.GetCredential("antigravity_quota"))
	acc.antigravityQuotaEpoch = antigravityQuotaEpochFromRow(row)
	if permanentRefresh {
		acc.PermanentRefreshFailures = permanentRefreshFailureTerminalLimit
	} else if hardReason == "" {
		acc.PermanentRefreshFailures = 0
	}
	switch {
	case hardReason != "":
		acc.Status = StatusError
		acc.ErrorMsg = hardReason
		acc.CooldownUtil = time.Time{}
		acc.CooldownReason = ""
		acc.HealthTier = HealthTierRisky
	case strings.EqualFold(strings.TrimSpace(row.Status), "error"):
		acc.Status = StatusError
		acc.ErrorMsg = strings.TrimSpace(row.ErrorMessage)
		acc.CooldownUtil = time.Time{}
		acc.CooldownReason = ""
		if acc.HealthTier == HealthTierBanned {
			acc.HealthTier = HealthTierRisky
		}
	case row.CooldownUntil.Valid && now.Before(row.CooldownUntil.Time):
		acc.Status = StatusCooldown
		acc.CooldownUtil = row.CooldownUntil.Time
		acc.CooldownReason = strings.TrimSpace(row.CooldownReason)
		acc.ErrorMsg = strings.TrimSpace(row.ErrorMessage)
	default:
		acc.Status = StatusReady
		acc.ErrorMsg = ""
		acc.CooldownUtil = time.Time{}
		acc.CooldownReason = ""
		if acc.HealthTier == HealthTierBanned {
			acc.HealthTier = HealthTierWarm
		}
	}
	acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
	acc.mu.Unlock()
	atomic.StoreInt32(&acc.Disabled, 0)
	if row.Enabled {
		atomic.StoreInt32(&acc.DispatchPaused, 0)
	} else {
		atomic.StoreInt32(&acc.DispatchPaused, 1)
	}
	s.releaseRecoveredAntigravityCooldowns(acc)
	s.fastSchedulerUpdate(acc)
	if planKeyChanged {
		// plan_allow 受限 Key 的路由子池按成员缓存,套餐变化须重建。
		s.invalidateRoutingSchedulers()
	}
	// 配额快照与硬围栏随本行一起刷新：门禁可能刚刚转为阻断或解除阻断（reset 到期、
	// clear 动作、止血开关翻转），必须唤醒排队中的等待者立即重新求值，否则它们会
	// 空等到超时（Spec §6.2 #2）。
	s.notifySchedulerAvailability()
}

// reloadAntigravityRuntimeOrRemove reconciles a runtime account with the
// durable row after a credential mutation. If the authoritative row cannot be
// read, keeping the older in-memory credential dispatchable would be unsafe, so
// the account is removed from the runtime pool until a later reload succeeds.
func (s *Store) reloadAntigravityRuntimeOrRemove(ctx context.Context, acc *Account, accountID int64) (*database.AccountRow, error) {
	current, err := s.db.GetAccountByID(ctx, accountID)
	if err != nil {
		s.RemoveAccount(accountID)
		return nil, err
	}
	s.publishAntigravityRuntimeRow(acc, current)
	return current, nil
}

func (s *Store) persistAntigravityPermanentRefreshFailure(ctx context.Context, acc *Account, row *database.AccountRow, refreshErr error) error {
	if s == nil || s.db == nil || row == nil || refreshErr == nil {
		return refreshErr
	}
	applied, err := s.db.MergeAccountCredentialsForGeneration(ctx, row.ID, row.CredentialGeneration, map[string]any{
		"antigravity_sync_error":                      refreshErr.Error(),
		antigravityPermanentRefreshErrorCredentialKey: refreshErr.Error(),
		"antigravity_last_sync_attempt_at":            time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		s.RemoveAccount(row.ID)
		return fmt.Errorf("persist permanent Antigravity refresh failure: %w", err)
	}
	_, reloadErr := s.reloadAntigravityRuntimeOrRemove(ctx, acc, row.ID)
	if reloadErr != nil {
		return fmt.Errorf("reload Antigravity account after refresh failure: %w", reloadErr)
	}
	if !applied {
		return fmt.Errorf("Antigravity credential generation changed while recording permanent refresh failure")
	}
	return refreshErr
}

// antigravityFlightCoordinator 返回 Store 挂载的 Antigravity 控制面协调器
// （Spec §4.2）。NewStore 已装配默认实例；对绕过 NewStore 的构造路径经
// sync.Once 惰性兜底为 NewAntigravityCoordinator(4)，保证手动同步始终落入
// 单账号 flight 单飞，不允许空转绕过协调器。
func (s *Store) antigravityFlightCoordinator() *AntigravityCoordinator {
	if s == nil {
		return nil
	}
	s.antigravityCoordinatorMu.Do(func() {
		if s.antigravityCoordinator == nil {
			s.antigravityCoordinator = NewAntigravityCoordinator(4)
		}
	})
	return s.antigravityCoordinator
}

// SyncAntigravityAccountForAdmin 是管理端手动同步的 Store 侧统一入口（Spec §9）：
//   - 先取单账号 flight 互斥（opType manual_refresh，交互通道，不占后台许可）；
//     同账号已有在途 flight 时在传入 ctx 范围内有界等待，ctx 取消即返回 ctx.Err()；
//   - 再复用既有安全换票链路：稳定 credential family lease + DB-first
//     generation CAS + 运行时投影（publishAntigravityRuntimeRow 内部随
//     notifySchedulerAvailability 唤醒调度等待者）。
//
// 管理端因此不再直接 client.Sync，也不再绕过单飞与 family lease；账号不在运行时
// 池时按持久化行先载入（与管理端 reload 的 LoadAccountByID 语义一致）。
func (s *Store) SyncAntigravityAccountForAdmin(ctx context.Context, accountID int64) error {
	if s == nil {
		return fmt.Errorf("store is not initialized")
	}
	if s.db == nil {
		return fmt.Errorf("Antigravity manual sync requires a database-backed store")
	}
	if accountID <= 0 {
		return fmt.Errorf("invalid Antigravity account ID")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	coordinator := s.antigravityFlightCoordinator()
	lease, err := coordinator.AcquireFlight(ctx, accountID, "manual_refresh")
	if err != nil {
		return fmt.Errorf("acquire Antigravity manual sync flight: %w", err)
	}
	defer lease.Release()

	acc := s.FindByID(accountID)
	if acc == nil {
		if err := s.LoadAccountByID(ctx, accountID); err != nil {
			return fmt.Errorf("load Antigravity account %d into runtime: %w", accountID, err)
		}
		acc = s.FindByID(accountID)
	}
	if acc == nil {
		return fmt.Errorf("Antigravity account %d is unavailable in runtime", accountID)
	}
	return s.refreshAntigravityAccountDurable(ctx, acc, false)
}

// ErrAntigravityNoUsableProxy 表示代理池已启用但没有可用出口，控制面调用必须
// fail-closed。哨兵错误供管理端 errors.Is 映射为对外统一文案。
var ErrAntigravityNoUsableProxy = errors.New("Antigravity proxy pool is enabled but no usable proxy is available")

// AntigravityAccessDeniedTag 是访问拒绝类硬围栏写入 accounts.error_message 的
// 归属前缀；SetOwned/ClearOwned 只作用于带该前缀的行状态。
const AntigravityAccessDeniedTag = "Antigravity access denied by Google"

// ErrAntigravityAccessDenied 表示同步已把访问拒绝事实落库并投影为硬围栏。
// 它是"已持久化的 Provider 拒绝"而非操作故障：管理端据此回显为成功+警告，
// 与旧直连路径的 applyAntigravityAccessFence 契约保持一致。
var ErrAntigravityAccessDenied = errors.New(AntigravityAccessDeniedTag)

// ErrAntigravityCredentialGenerationChanged 表示本次同步结果因凭据代际被并发
// 推进而作废（结果已丢弃，运行时已对齐 durable winner）。管理端映射为中文
// 冲突文案，保持手动刷新的对外错误契约不变。
var ErrAntigravityCredentialGenerationChanged = errors.New("Antigravity credential generation changed during refresh")

// projectAntigravityManualAccessFence 把手动同步后的访问拒绝硬围栏投影到账号行
// status/error_message（与管理端直连路径 SetOwnedAccountError 契约一致）；持久化
// 事实恢复正常时按归属前缀回收行状态。401 恢复通道不改行状态，行为保持原样。
func (s *Store) projectAntigravityManualAccessFence(ctx context.Context, row *database.AccountRow) {
	if s == nil || s.db == nil || row == nil {
		return
	}
	if reason := antigravityAccessFenceReasonFromRow(row); reason != "" {
		_, _ = s.db.SetOwnedAccountError(ctx, row.ID, AntigravityAccessDeniedTag, AntigravityAccessDeniedTag+": "+reason)
		return
	}
	_, _ = s.db.ClearOwnedAccountError(ctx, row.ID, AntigravityAccessDeniedTag)
}

// RefreshAntigravityAccount refreshes a Google OAuth credential after a
// v1internal 401. Refreshes are serialized by the stable credential family,
// re-read from the database after acquiring the lease, and published to
// runtime only after a generation-fenced durable write succeeds.
func (s *Store) RefreshAntigravityAccount(ctx context.Context, acc *Account) error {
	return s.refreshAntigravityAccountDurable(ctx, acc, true)
}

// refreshAntigravityAccountDurable 是 401 恢复与手动同步共用的安全换票/同步链路：
// 稳定 family lease + 租约内重读 + DB-first generation CAS + 运行时投影。
// forceRotate=true（401 恢复通道）：调用方已被上游 401，即便存量 AT 名义未过期
// 也强制换票；forceRotate=false（手动同步通道）：保留存量 AT，交给 client.Sync
// 仅在临近过期/被拒时换票——手动刷新的价值在刷新 quota/项目事实，不应无条件
// 消耗 RT 轮换。
func (s *Store) refreshAntigravityAccountDurable(ctx context.Context, acc *Account, forceRotate bool) error {
	if s == nil || acc == nil || !acc.IsAntigravityAPI() {
		return fmt.Errorf("account is not an Antigravity account")
	}
	if s.db == nil || acc.DBID <= 0 {
		return fmt.Errorf("Antigravity refresh requires a database-backed account")
	}
	acc.mu.RLock()
	initialAccessToken := strings.TrimSpace(acc.AccessToken)
	acc.mu.RUnlock()

	for familyAttempt := 0; familyAttempt < 3; familyAttempt++ {
		before, err := s.db.GetAccountByID(ctx, acc.DBID)
		if err != nil {
			return err
		}
		if !strings.EqualFold(strings.TrimSpace(before.GetCredential("upstream_type")), UpstreamAntigravity) ||
			strings.TrimSpace(before.GetCredential("api_key")) != "" {
			return fmt.Errorf("account is not an Antigravity OAuth account")
		}
		familyID := strings.TrimSpace(before.CredentialFamilyID)
		if familyID == "" {
			familyID, err = s.db.EnsureAccountCredentialFamilyID(ctx, before.ID, "")
			if err != nil {
				return fmt.Errorf("ensure Antigravity credential family: %w", err)
			}
		}
		lease, err := s.acquireOAuthRefreshFamilyLease(ctx, familyID)
		if err != nil {
			return fmt.Errorf("acquire Antigravity OAuth refresh lease: %w", err)
		}

		familyChanged := false
		refreshErr := func() error {
			defer lease.Release()
			lockedRow, reloadErr := s.db.GetAccountByID(lease.Context(), before.ID)
			if reloadErr != nil {
				return reloadErr
			}
			if strings.TrimSpace(lockedRow.CredentialFamilyID) != familyID {
				familyChanged = true
				return nil
			}
			if antigravityRowHasFreshAccess(lockedRow, initialAccessToken) {
				criticalCtx := lease.CriticalContext()
				cleared, clearErr := s.db.ClearCooldownIfReason(criticalCtx, lockedRow.ID, "unauthorized")
				if cleared {
					s.deleteCachedAccountCooldown(lockedRow.ID)
				}
				_, currentErr := s.reloadAntigravityRuntimeOrRemove(criticalCtx, acc, lockedRow.ID)
				if currentErr != nil {
					if clearErr != nil {
						return fmt.Errorf("clear Antigravity unauthorized cooldown: %v; reload durable credential: %w", clearErr, currentErr)
					}
					return currentErr
				}
				if clearErr != nil {
					return clearErr
				}
				return nil
			}

			credential := antigravityCredentialFromStoreRow(lockedRow)
			if strings.TrimSpace(credential.RefreshToken) == "" {
				return fmt.Errorf("Antigravity account has no refresh token")
			}
			groupIDs, groupErr := s.db.GetAccountGroupIDs(lease.Context(), lockedRow.ID)
			if groupErr != nil {
				return fmt.Errorf("load Antigravity account groups for proxy resolution: %w", groupErr)
			}
			routeAccount := &Account{DBID: lockedRow.ID, ProxyURL: strings.TrimSpace(lockedRow.ProxyURL), GroupIDs: groupIDs}
			proxyURL, usableEgress := s.ResolveUsableProxyForAccount(routeAccount)
			if !usableEgress {
				return ErrAntigravityNoUsableProxy
			}
			client, clientErr := NewAntigravityClient(proxyURL)
			if clientErr != nil {
				return clientErr
			}
			if err := lease.Context().Err(); err != nil {
				return err
			}
			// The caller reached this path after an upstream 401. Force the token
			// exchange even when the stored expiry still claims the bearer is fresh.
			// 手动同步不强制：保留存量 AT，由 client.Sync 在临近过期时才换票。
			if forceRotate {
				credential.AccessToken = ""
			}
			criticalCtx := lease.CriticalContext()
			result, syncErr := client.Sync(criticalCtx, credential)
			_, principalChanged := antigravityIdentityTransitionTarget(lockedRow, result.Profile.ID)
			if syncErr != nil && !antigravityCredentialRotated(lockedRow, result.Credential) && !principalChanged {
				if isNonRetryable(syncErr) {
					return s.persistAntigravityPermanentRefreshFailure(criticalCtx, acc, lockedRow, syncErr)
				}
				return syncErr
			}
			updates, updateErr := antigravityRefreshCredentialUpdates(lockedRow, result, syncErr)
			if updateErr != nil {
				if antigravityCredentialRotated(lockedRow, result.Credential) {
					s.RemoveAccount(lockedRow.ID)
				}
				return updateErr
			}
			_, applied, casErr := s.db.UpdateAccountCredentialsCAS(criticalCtx, lockedRow.ID, lockedRow.CredentialGeneration, updates)
			if casErr != nil {
				// The provider may already have consumed and rotated the refresh
				// token. A failed/ambiguous durable write cannot safely leave the
				// old credential dispatchable in memory.
				s.RemoveAccount(lockedRow.ID)
				return fmt.Errorf("persist Antigravity refreshed credential: %w", casErr)
			}
			if !applied {
				current, currentErr := s.reloadAntigravityRuntimeOrRemove(criticalCtx, acc, lockedRow.ID)
				if currentErr != nil {
					return currentErr
				}
				if antigravityRowHasFreshAccess(current, lockedRow.GetCredential("access_token")) {
					return nil
				}
				return fmt.Errorf("%w; discarded stale provider result", ErrAntigravityCredentialGenerationChanged)
			}
			cleared, clearErr := s.db.ClearCooldownIfReason(criticalCtx, lockedRow.ID, "unauthorized")
			if cleared {
				s.deleteCachedAccountCooldown(lockedRow.ID)
			}
			current, currentErr := s.reloadAntigravityRuntimeOrRemove(criticalCtx, acc, lockedRow.ID)
			if currentErr != nil {
				if clearErr != nil {
					return fmt.Errorf("clear Antigravity unauthorized cooldown: %v; reload durable credential: %w", clearErr, currentErr)
				}
				return currentErr
			}
			if clearErr != nil {
				return clearErr
			}
			if !forceRotate {
				s.projectAntigravityManualAccessFence(criticalCtx, current)
			}
			if syncErr != nil {
				if principalChanged || antigravityRowHasPrincipalTransitionFence(current) {
					if reason, _ := antigravityPersistedHardFence(current); reason != "" {
						return fmt.Errorf("%s: %w", reason, syncErr)
					}
				}
				return syncErr
			}
			if reason, _ := antigravityPersistedHardFence(current); reason != "" {
				if accessReason := antigravityAccessFenceReasonFromRow(current); accessReason != "" {
					return fmt.Errorf("%w: %s", ErrAntigravityAccessDenied, accessReason)
				}
				return errors.New(reason)
			}
			return nil
		}()
		if familyChanged {
			continue
		}
		return refreshErr
	}
	return fmt.Errorf("Antigravity credential family changed repeatedly during refresh")
}

// propagateSharedOAuthCredentials 将一次成功刷新得到的新凭据同步给使用同一旧 RT
// 的兄弟工作区路由。只同步认证材料和 Token 原生身份；每条路由自己的
// Chatgpt-Account-Id、代理、分组、用量、冷却和调度配置保持不变。
func (s *Store) propagateSharedOAuthCredentials(
	ctx context.Context,
	source *Account,
	previousRefreshToken string,
	td *TokenData,
	credentials map[string]interface{},
	ttl time.Duration,
) {
	if s == nil || source == nil || td == nil || strings.TrimSpace(previousRefreshToken) == "" {
		return
	}
	source.mu.RLock()
	sourceID := source.DBID
	sourceAccountID := source.AccountID
	sourceEmail := source.Email
	sourcePlanType := source.PlanType
	sourceSubscriptionExpiresAt := source.SubscriptionExpiresAt
	sourceSubscriptionMeta := source.subscriptionMeta
	source.mu.RUnlock()

	for _, sibling := range s.accountSnapshotAccounts() {
		if sibling == nil || sibling.DBID == sourceID || sibling.IsGrokAPI() || sibling.IsOpenAIResponsesAPI() {
			continue
		}

		sibling.mu.Lock()
		if strings.TrimSpace(sibling.RefreshToken) != strings.TrimSpace(previousRefreshToken) {
			sibling.mu.Unlock()
			continue
		}
		sibling.AccessToken = td.AccessToken
		if td.RefreshToken != "" {
			sibling.RefreshToken = td.RefreshToken
		}
		if sessionToken, ok := credentials["session_token"].(string); ok {
			sibling.SessionToken = sessionToken
		}
		sibling.ExpiresAt = td.ExpiresAt
		sibling.ErrorMsg = ""
		if sourceAccountID != "" {
			sibling.AccountID = sourceAccountID
		}
		if sourceEmail != "" {
			sibling.Email = sourceEmail
		}
		if sourcePlanType != "" {
			sibling.PlanType = sourcePlanType
		}
		sibling.SubscriptionExpiresAt = sourceSubscriptionExpiresAt
		sibling.subscriptionMeta = sourceSubscriptionMeta
		sibling.recomputeSchedulerLocked(s.maxConcurrency.Load())
		sibling.mu.Unlock()
		s.fastSchedulerUpdate(sibling)

		if s.db != nil {
			if err := s.db.UpdateCredentials(ctx, sibling.DBID, credentials); err != nil {
				log.Printf("[账号 %d] 同步共享 OAuth 凭据失败: %v", sibling.DBID, err)
			}
		}
		if s.tokenCache != nil && ttl > 0 {
			_ = s.tokenCache.SetAccessToken(ctx, sibling.DBID, td.AccessToken, ttl)
		}
		log.Printf("[账号 %d] 已同步账号 %d 刷新的共享 OAuth 凭据，工作区路由保持独立", sibling.DBID, sourceID)
	}
	if sourcePlanType != "" {
		s.invalidateRoutingSchedulers()
	}
}
