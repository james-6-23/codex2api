export type ToastType = 'success' | 'error' | 'warning' | 'info'
export type ISODateString = string
export type UpstreamChannel = 'codex' | 'grok' | 'antigravity' | 'claude' | 'kiro' | 'opencode'

export type ChannelMonitorStatus = 'unknown' | 'operational' | 'degraded' | 'failed'
export type ChannelMonitorBillingStatus = 'unknown' | 'ok' | 'unsupported' | 'failed'

export interface ChannelMonitorConfig {
  account_id: number
  enabled: boolean
  interval_minutes: number
  model: string
  available_models: string[]
  last_checked_at?: ISODateString
  next_check_at?: ISODateString
}

export interface ChannelMonitorBillingData {
  object?: string
  schema_version?: number
  billing_scope?: string
  group_rate_multiplier?: number
  user_rate_multiplier?: number
  resolved_rate_multiplier?: number
  peak_rate_enabled?: boolean
  peak_start?: string
  peak_end?: string
  peak_rate_multiplier?: number
  applied_peak_multiplier?: number
  effective_rate_multiplier?: number
  timezone?: string
  observed_at?: ISODateString
}

export interface ChannelMonitorBillingSnapshot {
  status: ChannelMonitorBillingStatus
  data?: ChannelMonitorBillingData
  message?: string
  http_status?: number
  checked_at?: ISODateString
  success_at?: ISODateString
  next_check_at?: ISODateString
  failure_count?: number
}

export interface ChannelMonitorCheck {
  status: ChannelMonitorStatus
  http_status?: number
  latency_ms: number
  first_token_ms: number
  checked_at: ISODateString
}

export interface ChannelMonitorCard {
  account_id: number
  name: string
  base_url: string
  model: string
  interval_minutes: number
  status: ChannelMonitorStatus
  http_status?: number
  latency_ms: number
  first_token_ms: number
  message?: string
  last_checked_at?: ISODateString
  next_check_at?: ISODateString
  availability_7d?: number
  checks_7d: number
  billing: ChannelMonitorBillingSnapshot
  recent_checks: ChannelMonitorCheck[]
}

export interface ChannelMonitorListResponse {
  items: ChannelMonitorCard[]
  generated_at: ISODateString
}

export interface ChannelMonitorBillingRateItem {
  account_id: number
  billing: ChannelMonitorBillingSnapshot
}

export interface ChannelMonitorBillingRatesResponse {
  items: ChannelMonitorBillingRateItem[]
  generated_at: ISODateString
}

export interface UpdateChannelMonitorConfigRequest {
  enabled: boolean
  interval_minutes: number
  model: string
}

// 管理台可见渠道设置（GET/PUT /settings/visible-channels）
export interface ChannelTestSettings {
  test_model: string
  test_content: string
  // 0 = 沿用全局 test_concurrency
  test_concurrency: number
}

export interface ChannelTestSettingsResponse {
  antigravity: ChannelTestSettings
  claude: ChannelTestSettings
  kiro: ChannelTestSettings
  opencode: ChannelTestSettings
  default_test_content: string
  default_test_concurrency: number
  model_choices?: Partial<Record<'antigravity' | 'claude' | 'kiro' | 'opencode', string[]>>
}

export type OpenCodeMode = 'go' | 'zen'
export type OpenCodeModelPreviewRequest =
  | { account_id: number }
  | { api_key: string; mode: OpenCodeMode; base_url?: string; proxy_url?: string; custom_headers?: Record<string, string> }
export type OpenCodeNativeProtocol = 'chat_completions' | 'anthropic' | 'responses'

export interface OpenCodeProtocolRule {
  pattern: string
  protocol: OpenCodeNativeProtocol
  protocols?: OpenCodeNativeProtocol[]
}

export interface OpenCodeUsageWindow {
  status?: string
  percent: number
  resets_at?: string
}

export interface OpenCodeUsageSnapshot {
  status: 'ok' | 'unauthorized' | 'failed' | string
  rolling?: OpenCodeUsageWindow
  weekly?: OpenCodeUsageWindow
  monthly?: OpenCodeUsageWindow
  fetched_at?: string
  last_attempt_at?: string
  http_status?: number
  last_error?: string
}

export interface OpenCodeImportResponse {
  total: number
  imported: number
  duplicates: number
  failed: number
  results: Array<{
    index: number
    id?: number
    name?: string
    mode?: string
    status: 'imported' | 'duplicate' | 'failed'
    error?: string
    warnings?: string[]
  }>
}

export interface KiroSettings {
  api_domain: 'amazonaws' | 'kiro'
  cache_simulation: boolean
}

/** Kiro 额度快照：基础额度 + 免费试用 + 赠送额度。 */
export interface KiroUsageSnapshot {
  subscription_title?: string
  subscription_type?: string
  used: number
  limit: number
  base_used: number
  base_limit: number
  bonus_used: number
  bonus_limit: number
  trial_used: number
  trial_limit: number
  next_reset_at?: string
  credits_expire_at?: string
  overage_status?: string
  fetched_at: string
}

export interface KiroImportResponse {
  imported: number
  failed: number
  results: Array<{ index: number; id?: number; email?: string; warnings?: string[]; error?: string }>
}

export interface KiroDeviceLoginStart {
  session: string
  user_code: string
  verification_uri_complete: string
  interval: number
  expires_at: string
}

export interface AntigravityRedirectChoice {
  model: string
  default_level: string
  tiers: string[]
}

export interface AntigravitySettingsResponse {
  model_redirects: Record<string, string>
  redirect_overrides_effort: boolean
  expose_thoughts: boolean
  /** 配额自动刷新开关（GET 返回后端生效值；PUT 缺失 = 保留现值，null = 重置默认）。 */
  quota_refresh_enabled?: boolean
  /** 配额刷新间隔（分钟），允许范围 3–60。 */
  quota_refresh_interval_minutes?: number
  /** 配额硬门禁开关：开启后配额耗尽账号直接 429，不进入排队。 */
  quota_gate_enabled?: boolean
  /** 临期优先调度开关：周配额临近重置且仍有存量的账号优先承接新会话（仅 round_robin）。 */
  expiry_priority_enabled?: boolean
  /** 临期时间窗（小时），允许范围 1–168。 */
  expiry_priority_horizon_hours?: number
  /** 渠道配置 CAS 版本号（只读，后端下发）。 */
  config_revision?: number
  choices: AntigravityRedirectChoice[]
}

/** POST /accounts/antigravity/quota/clear 的逐项结果（运维止血）。 */
export interface AntigravityQuotaClearItem {
  id: number
  ok: boolean
  quota_epoch: number
  error?: string
}

export interface AntigravityQuotaClearResponse {
  cleared: number
  failed: number
  items: AntigravityQuotaClearItem[]
}

export interface VisibleChannelsSettings {
  channels: UpstreamChannel[]
  all: UpstreamChannel[]
  fallback: UpstreamChannel
}

/** Claude 凭据形态:oauth=可刷新 OAuth;setup_token=长效 Setup Token(仅推理,1 年,无 RT)。 */
export type ClaudeAuthKind = 'oauth' | 'setup_token' | 'api_key'

/** Claude Code OAuth：第一步返回授权 URL 与 state。 */
export interface ClaudeAuthURLResponse {
  auth_url: string
  state: string
  mode?: ClaudeAuthKind
  redirect_uri?: string
}

/** Claude sessionKey(cookie)一键换号请求。 */
export interface ClaudeSessionKeyExchangeRequest {
  session_key: string
  mode?: ClaudeAuthKind
  name?: string
  proxy_url?: string
  use_proxy_pool?: boolean
  timezone?: string
}

/** Claude Setup Token 批量粘贴导入请求。 */
export interface ClaudeSetupTokenImportRequest {
  text?: string
  tokens?: string[]
  name?: string
  proxy_url?: string
  use_proxy_pool?: boolean
  timezone?: string
  group_refs?: Array<{ name: string; channel: 'claude' }>
}

/** Claude Code OAuth：第二步用 state+code 换取 token 并入库。 */
export interface ClaudeExchangeCodeRequest {
  state: string
  code: string
  name?: string
  proxy_url?: string
  use_proxy_pool?: boolean
  timezone?: string
}

/** Claude Code：直接导入 cmd/claude_login 产出的 token JSON。 */
export interface ClaudeImportTokenRequest {
  access_token?: string
  api_key?: string
  auth_kind?: ClaudeAuthKind
  base_url?: string
  /** OAuth 凭据必填;Setup Token(auth_kind=setup_token)没有 RT。 */
  refresh_token?: string
  email?: string
  account_id?: string
  expires_at?: string
  name?: string
  proxy_url?: string
  use_proxy_pool?: boolean
  timezone?: string
  /** API Key 账号:账号级自定义出站请求头,最后套用;网关保留头(鉴权/Content-Type/Accept 等)会被拒绝。 */
  custom_headers?: Record<string, string> | null
  /** API Key 账号:可选的 Claude Code 客户端身份仿真;空=透传(默认)。OAuth 账号沿用指纹替换语义。 */
  claude_fingerprint_mode?: 'preserve' | 'force' | ''
}

/** Versioned, provider-scoped Claude OAuth export. Secret-bearing fields are
 * only returned by the administrator-only Claude export endpoint. */
export interface ClaudeCredentialExportEntry extends ClaudeImportTokenRequest {
  access_token: string
  type: 'claude'
  version: number
  auth_kind: ClaudeAuthKind
  plan_type?: string
  models?: string[]
  claude_fingerprint_mode?: 'preserve' | 'force' | ''
  claude_user_agent?: string
  fingerprint_headers?: Record<string, string>
  tags?: string[]
  group_refs?: Array<{ name: string; channel: 'claude' }>
  enabled?: boolean
}

export interface ClaudeImportBundleItem {
  id?: number
  email?: string
  ok: boolean
  error?: string
  warnings?: string[]
}

export interface ClaudeImportBundleResponse {
  total: number
  imported: number
  failed: number
  items: ClaudeImportBundleItem[]
}

export interface ClaudeAddAccountResponse {
  message: string
  id: number
  email?: string
}

export interface ToastState {
  msg: string
  type: ToastType
}

export type AccountStatus = 'active' | 'ready' | 'cooldown' | 'error' | 'refreshing' | 'paused' | 'quota_paused' | string
/** OpenAI Responses 中转账号的请求身份，默认 codex；api 不生成 Codex 身份。 */
export type ResponsesIdentityMode = 'codex' | 'api'
export type CodexClientMetadataMode = 'auto' | 'always' | 'off'
/** OpenAI Responses 中转账号的 Codex 身份透传档位，默认 off（不透传）。 */
export type CodexPassthroughMode = 'off' | 'auto' | 'always'
/** OpenAI Responses 中转账号的上游传输，默认 http。 */
export type ResponsesUpstreamTransport = 'http' | 'websocket'
/** Codex 官方出站请求的设备指纹收敛档位，默认 off（不收敛）。 */
export type CodexFingerprintMode = 'off' | 'device' | 'session' | 'single_machine_multi_window' | 'full'
export type ModelCooldownMode = 'off' | 'fixed' | 'adaptive'

export type ResponseCacheWritePolicy = 'always' | 'on_demand'

export interface StatsChannelCounts {
  total: number
  available: number
  rate_limited: number
  error: number
  today_requests: number
}

export interface StatsResponse {
  total: number
  available: number
  rate_limited: number
  error: number
  today_requests: number
  // 按上游渠道(codex/grok)拆分的账号与今日请求计数
  channels?: Record<string, StatsChannelCounts>
}

export interface AccountUsageWindow {
  requests: number
  tokens: number
  account_billed?: number
  user_billed?: number
  model_counts?: Record<string, number>
  model_success_counts?: Record<string, number>
  model_avg_first_token_ms?: Record<string, number>
}

/** Claude OAuth zero-spend quota bucket; model-scoped buckets include Fable. */
export interface ClaudeUsageWindow {
  name: string
  label?: string
  utilization: number
  reset_at?: ISODateString
  model_scoped?: boolean
  model_family?: string
}

export interface GrokProductUsage {
  product: string
  usage_percent?: number | null
}

// Grok billing 完整额度视图（后端 grok_billing_detail 凭据透出）。
export interface GrokBillingDetail {
  plan?: string
  weekly_percent?: number | null
  weekly_period_start?: string
  weekly_period_end?: string
  product_usage?: GrokProductUsage[]
  on_demand_cap_cents?: number | null
  on_demand_used_cents?: number | null
  monthly_limit_cents?: number | null
  monthly_used_cents?: number | null
  monthly_percent?: number | null
  monthly_period_start?: string
  monthly_period_end?: string
  updated_at?: string
}

export interface GrokRateLimitSnapshot {
  limit_tokens?: number
  remaining_tokens?: number
  limit_requests?: number
  remaining_requests?: number
  updated_at?: string
}

// 免费额度耗尽时从上游 429 错误体解析的权威用量(滚动 24h 窗口)。
export interface GrokFreeQuotaSnapshot {
  used_tokens: number
  limit_tokens: number
  model?: string
  exhausted_at: string
}

export interface GrokPlanInfo {
  key: string
  display: string
  paid: boolean
  billing: boolean
}

export type SubscriptionBusinessStatus = 'active' | 'expiring_today' | 'expired' | 'grace_period' | 'unknown'
export type SubscriptionSyncState = 'confirmed' | 'pending' | 'failed' | 'unknown' | 'unsupported'
export type SubscriptionAutoRenew = 'enabled' | 'disabled' | 'unsupported' | 'unknown'

/** 订阅状态对象:业务状态(到期判定)与同步状态(数据新鲜度)分开表达。 */
export interface SubscriptionStatus {
  business_status: SubscriptionBusinessStatus
  plan?: string
  expires_at?: ISODateString
  days_remaining: number
  days_overdue: number
  last_known_status?: SubscriptionBusinessStatus
  auto_renew: SubscriptionAutoRenew
  grace_until?: ISODateString
  last_checked_at?: ISODateString
  source?: 'jwt' | 'plan_header' | 'provider_api' | string
  sync_state: SubscriptionSyncState
  renewal_detected_at?: ISODateString
  error?: string
  timezone: string
}

export type SubscriptionRefreshOutcome = 'updated' | 'unchanged' | 'no_subscription' | 'unsupported' | 'failed'

export interface SubscriptionRefreshResponse {
  outcome: SubscriptionRefreshOutcome
  error?: string
  subscription?: SubscriptionStatus
  subscription_expires_at?: ISODateString
}

export interface AccountRow {
  codex_last_refresh_at?: string
  codex_refresh_error?: string
  claude_last_refresh_at?: string
  claude_refresh_error?: string
  claude_refresh_next_retry_at?: string
  upstream_request_id_header?: string | null
  detail_loaded?: boolean
  id: number
  name: string
  email: string
  email_domain?: string
  chatgpt_account_id?: string
  token_workspace_id?: string
  workspace_id_override?: string
  effective_workspace_id?: string
  plan_type: string
  subscription_expires_at?: string
  /** 服务端按业务时区计算的订阅状态对象;不跟踪订阅的套餐(api/无到期时间的 free)缺省。 */
  subscription?: SubscriptionStatus
  /** Auto-pause window resolved by the scheduler, including inherited thresholds. */
  quota_pause_window?: '5h' | '7d' | ''
  status: AccountStatus
  error_message?: string
  at_only?: boolean
  access_token_type?: string
  account_type?: string
  openai_responses_api?: boolean
  grok_api?: boolean
  antigravity_api?: boolean
  claude_api?: boolean
  kiro_api?: boolean
  /** Kiro 凭据形态：social / idc / external_idp / api_key。 */
  kiro_auth_kind?: string
  /** Kiro 登录来源：Google / Github / BuilderId / Enterprise 等。 */
  kiro_login_source?: string
  kiro_usage?: KiroUsageSnapshot
  opencode_api?: boolean
  /** OpenCode 接入模式：go（订阅）或 zen（按量）。 */
  opencode_mode?: OpenCodeMode
  opencode_anthropic_base_url?: string
  opencode_protocol_rules?: OpenCodeProtocolRule[]
  opencode_catalog_models?: string[]
  opencode_usage?: OpenCodeUsageSnapshot
  /** Kiro 套餐标识（按订阅标题归一）：kiro free / pro / pro+ / max / power / student。 */
  kiro_plan?: string
  /** Claude 凭据形态(仅 Claude 账号有值)。 */
  claude_auth_kind?: ClaudeAuthKind | string
  claude_base_url?: string
  antigravity_auth_kind?: 'oauth' | 'api_key' | string
  antigravity_declared_models?: string[]
  agent_identity?: boolean
  grok_auth_kind?: string
  /** Safe, allowlisted User-Agent observed/generated for Claude upstream calls. */
  claude_user_agent?: string
  grok_plan?: GrokPlanInfo
  grok_plan_display?: { plan: string; source: string; status: "fresh" | "stale" | "unknown"; observed_at?: string; expires_at?: string }
  /** Upstream directory, separate from the editable models whitelist. */
  grok_models?: { models: string[]; status: "fresh" | "stale" | "unknown"; updated_at?: string }
  grok_billing?: GrokBillingDetail
  // 上游逐请求返回的配额余量(x-ratelimit-* 头),运行时快照
  grok_rate_limit?: GrokRateLimitSnapshot
  grok_free_quota?: GrokFreeQuotaSnapshot
  antigravity_project_id?: string
  antigravity_user_project_id?: string
  antigravity_avatar_url?: string
  antigravity_verified_email?: boolean
  project_id?: string
  avatar_url?: string
  verified_email?: boolean
  antigravity_quota?: AntigravityQuotaSnapshot
  antigravity_permissions?: AntigravityPermissionsSnapshot
  antigravity_sync_warning?: string
  base_url?: string
  balance_query_url?: string
  models?: string[]
  models_source?: 'manual' | 'upstream'
  model_mapping?: string
  ignore_default_tier_downgrade?: boolean
  responses_identity_mode?: ResponsesIdentityMode
  codex_client_metadata_mode?: CodexClientMetadataMode
  codex_passthrough_mode?: CodexPassthroughMode
  responses_upstream_transport?: ResponsesUpstreamTransport
  codex_fingerprint_mode?: CodexFingerprintMode
  claude_fingerprint_mode?: 'preserve' | 'force' | ''
  claude_client_platform?: 'any' | 'claude_code_cli_only'
  claude_version_policy?: 'passthrough' | 'fixed' | 'minimum'
  claude_client_version?: string
  claude_client_platform_override?: 'any' | 'claude_code_cli_only' | ''
  claude_version_policy_override?: 'passthrough' | 'fixed' | 'minimum' | ''
  claude_client_version_override?: string
  claude_usage_probe_at?: ISODateString
  claude_usage_probe_error?: string
  claude_usage_windows?: ClaudeUsageWindow[]
  /** True once the OAuth usage probe has run for this row (even with no windows). */
  claude_usage_windows_probed?: boolean
  timezone?: string
  /** 账号页跳转地址;空值回退打开 base_url(api-base)。 */
  account_href?: string
  custom_headers?: Record<string, string> | null
  health_tier?: string
  scheduler_score?: number
  dispatch_score?: number
  score_bias_override?: number | null
  score_bias_effective?: number
  base_concurrency_override?: number | null
  base_concurrency_effective?: number
  skip_warm_tier?: boolean
  keep_concurrency_on_degrade?: boolean
  dynamic_concurrency_limit?: number
  allowed_api_key_ids?: number[]
  tags?: string[]
  // 通用备注;自助提交的账号会带上「自助提交联系人: ...」这类说明。
  note?: string
  group_ids?: number[]
  scheduler_breakdown?: {
    unauthorized_penalty: number
    rate_limit_penalty: number
    timeout_penalty: number
    server_penalty: number
    failure_penalty: number
    success_bonus: number
    usage_penalty_7d: number
    usage_urgency_bonus_5h?: number
    usage_urgency_bonus_7d?: number
    latency_penalty: number
    success_rate_penalty?: number
  }
  last_unauthorized_at?: ISODateString
  last_rate_limited_at?: ISODateString
  last_timeout_at?: ISODateString
  last_server_error_at?: ISODateString
  proxy_url: string
  created_at: ISODateString
  updated_at: ISODateString
  codex_usage_updated_at?: ISODateString
  active_requests?: number
  occupied_requests?: number
  session_slot_buffer_enabled?: boolean
  total_requests?: number
  last_used_at?: ISODateString
  success_requests?: number
  error_requests?: number
  retry_error_requests?: number
  rate_limit_attempts?: number
  error_status_counts?: Record<string, number>
  success_model_counts?: Record<string, number>
  usage_percent_7d?: number | null
  usage_percent_5h?: number | null
  usage_percent_spark?: number | null
  rate_limit_reset_credits?: number | null
  daybreak_supported?: boolean
  daybreak_models?: Record<string, string[]>
  daybreak_checked_at?: number
  applicable_reset_credits?: number | null
  credits_valid?: boolean
  credits_balance?: string | null
  credits_has_credits?: boolean | null
  credits_unlimited?: boolean | null
  credits_overage_limit_reached?: boolean | null
  credits_spend_control_reached?: boolean | null
  credits_rate_limit_reached_type?: string | null
  auto_pause_5h_threshold?: number | null
  auto_pause_7d_threshold?: number | null
  auto_pause_5h_disabled?: boolean
  auto_pause_7d_disabled?: boolean
  ignore_usage_limit_status_override?: boolean | null
  ignore_usage_limit_status_effective?: boolean
  dispatch_count_limit?: number | null
  scheduler_priority?: number | null
  dispatch_count_used?: number
  dispatch_count_reset_at?: ISODateString
  dispatch_count_limited?: boolean
  usage_5h_detail?: AccountUsageWindow
  usage_7d_detail?: AccountUsageWindow
  // 今日(服务器时区当天 0 点起)网关侧聚合,由 page-stats 补齐。
  usage_today_detail?: AccountUsageWindow
  reset_5h_at?: ISODateString
  reset_7d_at?: ISODateString
  reset_spark_at?: ISODateString
  // 长窗口(7d 槽)真实类型: "monthly"(free/team 月窗)/"weekly"/未知。
  // free/team plan 的长窗口实为约 30 天,标签应显示 30d 而非 7d (issue #324)。
  usage_window_7d_kind?: 'monthly' | 'weekly' | ''
  usage_window_7d_seconds?: number
  billed_5h?: number
  billed_7d?: number
  // 官方结算口径的累计成本(美元)。来自 account_daily_usage 快照全窗口,
  // 与 billed_7d(本地日志算的网关成本)是两套账,列表里并排展示。
  official_usd?: number
  // 兼容旧 page-stats 字段；值与 official_usd 相同,不再表示「只含 7 天」。
  official_usd_7d?: number
  // 官方快照已成功同步过但上游窗口内没有数据(官方统计有滞后)。
  // 有这个标记时不再重拉 page-stats,胶囊显示静态"暂无数据"而非转圈。
  official_usage_synced?: boolean
  cooldown_until?: ISODateString
  cooldown_reason?: string
  model_cooldowns?: Array<{
    model: string
    reason: string
    reset_at: ISODateString
    remaining_seconds: number
  }>
  model_cooldown_mode_override?: ModelCooldownMode | null
  model_cooldown_seconds_override?: number | null
  model_cooldown_backoff_override?: boolean | null
  model_cooldown_mode_effective?: ModelCooldownMode
  model_cooldown_seconds_effective?: number
  model_cooldown_backoff_effective?: boolean
  enabled?: boolean
  locked?: boolean
  credit_enabled?: boolean
  credit_skip_usage_window?: boolean
  // using_credits 与 status 并列：用量窗口已打满但积分顶着，status 仍是 active
  // （确实可调度），这个标记只用于在状态徽章旁并列一个「使用积分」徽章。
  using_credits?: boolean
  // 图片配额信息
  image_quota_remaining?: number
  image_quota_total?: number
  today_used_count?: number
  image_quota_reset_at?: ISODateString
}

export type AccountsResponse = ApiListResponse<'accounts', AccountRow>

export interface AccountListSummary {
  total: number
  normal: number
  active: number
  overload_paused: number
  rate_limited: number
  rate_limited_5h: number
  rate_limited_7d: number
  abnormal: number
  banned: number
  error: number
  unsampled: number
  disabled: number
  locked: number
  healthy: number
  warm: number
  risky: number
  oauth: number
  api_key: number
  /** Claude 渠道:长效 Setup Token 账号数。 */
  setup_token?: number
  /** Kiro 渠道:按 social / idc / external_idp / api_key 计数。 */
  kiro_auth_kinds?: Record<string, number>
  /** OpenCode 渠道:按 go / zen 模式计数。 */
  opencode_modes?: Record<string, number>
  /** 健康档为 banned 的账号数（与 health_tier=banned 筛选同口径）。 */
  health_banned?: number
  subscription_unlocked: number
  unauthorized_24h: number
  rate_limited_1h: number
  timeout_15m: number
  self_service_pending?: number
}

export interface AccountEmailDomainFacet {
  domain: string
  total: number
  banned: number
}

export interface AccountsPageResponse extends AccountsResponse {
  page: number
  page_size: number
  total: number
  summary: AccountListSummary
  facets: {
    tags: string[]
    email_domains: AccountEmailDomainFacet[]
  }
  snapshot_at: ISODateString
  stats_state: 'ready' | 'stale' | 'warming'
  disabled_sorts?: string[]
}

export interface AccountPageStatsItem {
  usage_5h_detail?: AccountUsageWindow
  usage_7d_detail?: AccountUsageWindow
  usage_today_detail?: AccountUsageWindow
  billed_5h?: number
  billed_7d?: number
  official_usd?: number
  official_usd_7d?: number
  official_usage_synced?: boolean
}

export interface AccountPageStatsResponse {
  stats: Record<string, AccountPageStatsItem>
}

export interface AccountLiveStateResponse {
  accounts: Record<string, {
    active_requests: number
    occupied_requests: number
    // 调度器当前实际执行的并发上限与配置值；旧后端不返回时保留列表里的值。
    dynamic_concurrency_limit?: number
    base_concurrency_effective?: number
    // 运行时用量投影：旧后端缺 key 时保留列表值；显式 null 表示窗口已失效。
    quota_pause_window?: '5h' | '7d' | ''
    status?: AccountStatus
    using_credits?: boolean
    plan_type?: string
    credits_valid?: boolean
    credits_balance?: string | null
    credits_has_credits?: boolean | null
    credits_unlimited?: boolean | null
    credits_overage_limit_reached?: boolean | null
    credits_spend_control_reached?: boolean | null
    credits_rate_limit_reached_type?: string | null
    usage_percent_5h?: number | null
    reset_5h_at?: ISODateString | null
    codex_5h_usage_updated_at?: ISODateString | null
    usage_percent_7d?: number | null
    reset_7d_at?: ISODateString | null
    codex_usage_updated_at?: ISODateString | null
    // 最近一次被应用的 WS 配额帧；旧后端不返回，仅用于观测帧摄入。
    codex_usage_frame_at?: ISODateString
    codex_usage_frame_kind?: string
  }>
  session_slot_buffer_enabled: boolean
}

export type SubscriptionFilter =
  | 'all'
  | 'active'
  | 'expiring_9d'
  | 'expiring_3d'
  | 'expiring_today'
  | 'expired'
  | 'grace_period'
  | 'pending'
  | 'failed'
  | 'unknown'

export const SUBSCRIPTION_FILTER_OPTIONS: SubscriptionFilter[] = [
  'all',
  'expiring_9d',
  'expiring_3d',
  'expiring_today',
  'expired',
  'grace_period',
  'active',
  'pending',
  'failed',
  'unknown',
]

export interface AccountsPageParams {
  channel?: UpstreamChannel
  page: number
  pageSize: number
  search?: string
  status?: string
  plan?: string
  authKind?: string
  tag?: string
  emailDomain?: string
  groupInclude?: number[]
  groupExclude?: number[]
  ungrouped?: boolean
  healthTier?: 'healthy' | 'warm' | 'risky' | 'banned' | 'attention'
  proxyUrl?: string
  proxyFilter?: 'all' | 'unbound' | 'this' | 'other'
  /** 订阅状态筛选(Codex 渠道),值见 SUBSCRIPTION_FILTER_OPTIONS。 */
  subscription?: SubscriptionFilter
  sort?: 'requests' | 'today' | 'usage' | 'created_at' | 'updated_at' | 'scheduler_priority' | 'group' | 'risk' | 'dispatch_score' | 'latency_penalty' | 'unauthorized' | 'id'
  order?: 'asc' | 'desc'
}

export interface AccountQuotaAnalysisBucket {
  min: number
  max: number
  count: number
}

export interface AccountQuotaAnalysis {
  total: number
  sampled: number
  unsampled: number
  high_usage: number
  exhausted: number
  average_used: number | null
  buckets: AccountQuotaAnalysisBucket[]
}

export interface AccountAnalysisTimeBucket {
  start_at: number
  end_at: number
  count: number
  cooldown_count?: number
}

export interface AccountRecoveryAnalysis {
  total: number
  recoverable: number
  unknown: number
  next_at: number | null
  buckets: AccountAnalysisTimeBucket[]
}

export interface AccountResetAnalysis {
  total: number
  known: number
  unknown: number
  next_at: number | null
  buckets: AccountAnalysisTimeBucket[]
}

export interface AccountPressureForecastAnalysis {
  sampled: number
  threshold: number
  predicted_at: number | null
  predicted_count: number
  unknown: number
  rpm: number
  effective_rpm_limit: number
  rpm_pressure: number | null
  active_pressure: number
  rate_limit_pressure: number
  dispatchable_accounts: number
  avg_concurrency: number
  high_pressure_at: number | null
  supply_shortage_at: number | null
  risk_level: 'low' | 'medium' | 'high'
  confidence: number
}

export interface AccountAnalysisResponse {
  channel: UpstreamChannel
  quota: Record<'5h' | '7d', AccountQuotaAnalysis>
  recovery: Record<'5h' | '7d', AccountRecoveryAnalysis>
  reset: AccountResetAnalysis
  forecasts: Record<'5h' | '7d', AccountPressureForecastAnalysis>
  snapshot_at: ISODateString
  stats_state: 'ready' | 'stale' | 'warming'
}

export interface AccountOperationSelector {
  channel: UpstreamChannel
  search?: string
  status?: string
  plan?: string
  auth_kind?: string
  tag?: string
  email_domain?: string
  group_include?: number[]
  group_exclude?: number[]
  ungrouped?: boolean
  refreshable_only?: boolean
  subscription_unlocked?: boolean
  subscription?: SubscriptionFilter
}

// 单张「主动重置次数」券的有效期明细（issue #322）。
export interface ResetCreditItem {
  id: string
  granted_at?: ISODateString
  expires_at: ISODateString
}

export interface ResetCreditsDetailResponse {
  available_count: number
  credits: ResetCreditItem[]
}

// AccountHealthBucket 是「健康状态」条单个时间窗口内的请求成败计数。
export interface AccountHealthBucket {
  success: number
  failed: number
}

// AccountHealthBarsResponse 是 GET /api/accounts/health-bars 的响应。
// buckets 按账号 ID（字符串）映射到由旧到新的 block_count 个时间桶。
export interface AccountHealthBarsResponse {
  buckets: Record<string, AccountHealthBucket[]>
  block_count: number
  block_minutes: number
}

export interface InviteItem {
  referral_id?: string
  email?: string
  invite_url?: string
}

export interface InviteResult {
  ok: boolean
  status_code: number
  request_id?: string
  program_id: string
  entrypoint: string
  emails: string[]
  invites?: InviteItem[]
  // upstream_message 是上游 detail 里的原因（如「此人已收到推荐邀请」），
  // failed_emails 是被拒的收件人。收件人级被拒与账号资格无关，别报成「账号无资格」。
  upstream_message?: string
  failed_emails?: string[]
  // challenged 为真表示被 Cloudflare 挑战拦下，不是上游的业务结论。
  // 此时 status_code（通常 403）不能解读成「无资格」，应提示重试。
  challenged?: boolean
  upstream?: unknown
  upstream_raw?: string
}

export interface InviteResponse {
  ok: boolean
  result: InviteResult
  // recorded_emails 是本次成功写入邀请记录的邮箱；失败响应中可能缺失。
  recorded_emails?: string[]
}

// InviteRecipientRecord 是一个已被邀请的收件人。后端按 trim + lower(email)
// 做唯一约束；前端保留原始 email 仅用于展示，其余字段用于辅助辨认来源与时间。
export interface InviteRecipientRecord {
  email: string
  state: string
  sender_account_id?: number
  invited_at?: ISODateString
}

export interface InviteRecipientsCheckResponse {
  recipients: InviteRecipientRecord[]
}

// InviteGrant 是一条奖励条目（邀请人 / 受邀人各一条）。
export interface InviteGrant {
  recipient?: string
  grant_type?: string
  amount?: number
  reward_id?: string
}

// InviteTimeFrameRule 是一条配额规则。capacity_type 区分两种独立上限：
// send 是发送次数、reward 是能拿到奖励的次数（后者通常远小于前者）。
export interface InviteTimeFrameRule {
  invites_sent: number
  invites_total: number
  time_frame?: string
  type?: string
  capacity_type?: string
}

// InviteEligibility 是 GET /api/accounts/:id/invite/eligibility 的 result。
// remaining_* 缺失表示上游没给这个字段，与「明确为 0」不同，不要当成配额用尽。
export interface InviteEligibility {
  ok: boolean
  status_code: number
  request_id?: string
  should_show: boolean
  ineligible_reason?: string
  ineligible_reason_code?: string
  program_id?: string
  entrypoint?: string
  offer_id?: string
  grants?: InviteGrant[]
  remaining_send_capacity?: number
  remaining_reward_capacity?: number
  title?: string
  description?: string
  rules?: string[]
  time_frame_rules?: InviteTimeFrameRule[]
  requires_explicit_confirmation?: boolean
  upstream_message?: string
  challenged?: boolean
  upstream?: unknown
  upstream_raw?: string
}

// InviteCacheMeta 说明这份结果是现拉的还是缓存的，以及取回的时刻。
// source=upstream 表示刚打过上游；runtime/snapshot 分别来自运行态缓存与数据库快照。
export interface InviteCacheMeta {
  source: 'upstream' | 'runtime' | 'snapshot'
  observed_at?: string
  expires_at?: string
}

export interface InviteEligibilityResponse {
  ok: boolean
  result: InviteEligibility
  cache?: InviteCacheMeta
}

// InviteTrackingItem 是一条已发邀请记录。
export interface InviteTrackingItem {
  referral_id?: string
  email?: string
  status?: string
  can_resend?: boolean
  invite_url?: string
  resend_available_at?: string
  grants?: InviteGrant[]
  created_at?: string
  expires_at?: string
}

export interface InviteTracking {
  ok: boolean
  status_code: number
  request_id?: string
  items: InviteTrackingItem[]
  cursor?: string
  upstream_message?: string
  challenged?: boolean
  upstream?: unknown
  upstream_raw?: string
}

export interface InviteTrackingResponse {
  ok: boolean
  result: InviteTracking
  cache?: InviteCacheMeta
}

// InviteGuideAccountPlan 是导入引导里单个账号的邀请收益评估。
// state 语义：pending=还没探测出结果，eligible=有资格且还有奖励次数，
// exhausted=有资格但本月奖励次数已用尽（发了也拿不到积分），ineligible=上游判定无资格。
export type InviteGuideState = 'pending' | 'eligible' | 'exhausted' | 'ineligible'

export interface InviteGuideAccountPlan {
  id: number
  email?: string
  plan_type?: string
  state: InviteGuideState
  // remaining_* 缺失表示上游没给这个字段，与「明确为 0」不同。
  remaining_send_capacity?: number
  remaining_reward_capacity?: number
  // grant_amount 是邀请人单次能拿到的额度，不含受邀人那一份。
  grant_amount?: number
  // 本月发送用量，来自资格接口的 time_frame_rules。与下面的 invites_* 不是同一个
  // 窗口：这是「月」，那是邀请记录的 90 天。
  monthly_sent?: number
  monthly_send_total?: number
  // 近 90 天的实际邀请记录。字段缺失表示「没有跟踪数据」，与「确实是 0」不同——
  // 导入探测只抓资格不抓记录，多数账号本来就没有这部分数据。
  invites_sent?: number
  invites_accepted?: number
  invites_pending?: number
  potential_credits: number
  offer_id?: string
  title?: string
  ineligible_reason?: string
  suggested_invites: number
  observed_at?: string
}

export interface InviteGuidePlan {
  enabled: boolean
  total: number
  probed: number
  pending: number
  unprobed: number
  eligible: number
  probe_cap: number
  total_reward_slots: number
  total_potential_credits: number
  email_budget: number
  accounts: InviteGuideAccountPlan[]
}

export interface RecycleBinAccountRow {
  id: number
  name: string
  email: string
  plan_type: string
  at_only?: boolean
  access_token_type?: string
  openai_responses_api?: boolean
  claude_api?: boolean
  base_url?: string
  models?: string[]
  created_at: ISODateString
  deleted_at?: ISODateString
  last_test_status?: string
  last_test_at?: ISODateString
}

export type RecycleBinAccountsResponse = ApiListResponse<'accounts', RecycleBinAccountRow>

export interface AddAccountRequest {
  name?: string
  refresh_token?: string
  session_token?: string
  proxy_url: string
  timezone?: string
  allow_duplicate?: boolean
  custom_headers?: Record<string, string> | null
  /** 添加/导入时直接绑定的账号分组；命中已存在账号时不改其分组。 */
  group_ids?: number[]
}

export interface AddATAccountRequest {
  name?: string
  access_token: string
  proxy_url: string
  timezone?: string
  allow_duplicate?: boolean
  custom_headers?: Record<string, string> | null
  /** 添加/导入时直接绑定的账号分组；命中已存在账号时不改其分组。 */
  group_ids?: number[]
}

// Codex Agent Identity auth.json 导入（auth_mode=agentIdentity，动态签名，不存 AT/RT）。
export interface ImportAgentIdentityRequest {
  name?: string
  auth_json: string
  proxy_url?: string
  timezone?: string
}

export interface ImportAgentIdentityResponse {
  message: string
  id: number
  email?: string
}

// Agent Identity auth.json 文件批量导入(每项一个文件的原始 JSON 内容)。
export interface AgentIdentityBatchImportRequest {
  files: string[]
  proxy_url?: string
  timezone?: string
}

export interface AgentIdentityImportItem {
  email?: string
  id?: number
  ok: boolean
  error?: string
}

export interface AgentIdentityBatchImportResponse {
  total: number
  imported: number
  failed: number
  items: AgentIdentityImportItem[]
}

export interface AddOpenAIResponsesAccountRequest {
  name?: string
  base_url: string
  api_key: string
  balance_query_url?: string
  models: string[]
  model_mapping?: string
  ignore_default_tier_downgrade?: boolean
  responses_identity_mode?: ResponsesIdentityMode
  codex_client_metadata_mode?: CodexClientMetadataMode
  codex_passthrough_mode?: CodexPassthroughMode
  responses_upstream_transport?: ResponsesUpstreamTransport
  proxy_url: string
  custom_headers?: Record<string, string> | null
}

export interface UpdateOpenAIResponsesAccountRequest {
  name?: string
  base_url: string
  api_key?: string
  balance_query_url?: string
  models: string[]
  model_mapping?: string
  ignore_default_tier_downgrade?: boolean
  responses_identity_mode?: ResponsesIdentityMode
  codex_client_metadata_mode?: CodexClientMetadataMode
  codex_passthrough_mode?: CodexPassthroughMode
  responses_upstream_transport?: ResponsesUpstreamTransport
  proxy_url: string
  custom_headers?: Record<string, string> | null
}

export interface FetchOpenAIResponsesModelsRequest {
  responses_identity_mode?: ResponsesIdentityMode
  account_id?: number
  base_url: string
  api_key: string
  proxy_url?: string
}

export interface FetchOpenAIResponsesModelsResponse {
  base_url: string
  models: string[]
}

export interface OpenAIResponsesBalanceResponse {
  balance: number
  unit: string
  source: string
  unlimited?: boolean
  queried_at: ISODateString
}

export type GrokAuthKind = 'oauth' | 'api_key'

export interface AddGrokAccountRequest {
  name?: string
  auth_kind: GrokAuthKind
  auth_json?: string
  api_key?: string
  base_url?: string
  models?: string[]
  model_mapping?: string
  proxy_url?: string
  /** 添加/导入时直接绑定的账号分组；命中已存在账号时不改其分组。 */
  group_ids?: number[]
}

export type UpdateGrokAccountRequest = AddGrokAccountRequest

export interface AntigravityCatalogModel {
  model_id: string
  display_name?: string
  supports_images?: boolean
  supports_thinking?: boolean
  thinking_level?: string
  thinking_budget?: number
  recommended?: boolean
  max_tokens?: number
  max_output_tokens?: number
  supported_mime_types?: Record<string, boolean>
}

export interface AntigravityModelQuota extends Partial<AntigravityCatalogModel> {
  model?: string
  name?: string
  /** V2 契约：null 表示无事实；配合 fraction_present 区分"未观测"与"观测到耗尽"。 */
  remaining_fraction?: number | null
  /** 上游是否观测到该配额的 remaining_fraction（true 时 0 是可信的耗尽事实）。 */
  fraction_present?: boolean
  remaining_percent?: number
  reset_time?: string
}

export interface AntigravityQuotaBucket {
  bucket_id: string
  window: string
  /** V2 契约：null 表示无事实；配合 fraction_present 区分"未观测"与"观测到耗尽"。 */
  remaining_fraction: number | null
  /** 上游是否观测到该配额的 remaining_fraction（true 时 0 是可信的耗尽事实）。 */
  fraction_present?: boolean
  reset_time?: string
  display_name?: string
  description?: string
}

export interface AntigravityQuotaGroup {
  display_name: string
  description?: string
  buckets: AntigravityQuotaBucket[]
}

export interface AntigravityQuotaSnapshot {
  models: Record<string, AntigravityModelQuota> | AntigravityModelQuota[]
  catalog_model_ids?: string[]
  catalog_models?: AntigravityCatalogModel[]
  quota_groups?: AntigravityQuotaGroup[]
  groups?: AntigravityQuotaGroup[]
  subscription_tier?: string
  model_forwarding_rules?: Record<string, string>
  ai_credits?: {
    credits: number
    expiry_date?: string
  }
  forbidden?: boolean
  updated_at: ISODateString
}

export interface AntigravityPermissionsSnapshot {
  allowed: boolean
  reason?: string
  project_id?: string
  effective_tier?: string
  restricted?: boolean
  allowed_tiers?: unknown[]
  ineligible_tiers?: unknown[]
  current_tier?: unknown
  paid_tier?: unknown
  updated_at: ISODateString
}

export type AntigravityAuthKind = 'oauth' | 'api_key'

export interface AntigravityCapabilityObservation {
  credential_generation: number
  protocol: 'interactions' | 'cloud_code_v1internal' | string
  model_id: string
  status: string
  verified: boolean
  http_status?: number
  source: string
  observed_at: ISODateString
  content_type?: string
}

export interface AntigravityAccountState {
  account_id: number
  credential_generation: number
  credential_kind: AntigravityAuthKind
  catalog: {
    models: string[]
    source: 'declared' | 'default' | 'google_control_plane' | string
    verified: boolean
    synchronized: boolean
    observed_at?: ISODateString
  }
  identity: {
    status: string
    email_verified: boolean
    subject_known: boolean
    project_status: string
    project_id?: string
  }
  permissions?: AntigravityPermissionsSnapshot
  quota?: AntigravityQuotaSnapshot
  capabilities: AntigravityCapabilityObservation[]
  last_synced_at?: ISODateString
  last_sync_attempt_at?: ISODateString
  last_capability_probe_at?: ISODateString
  warnings: string[]
}

export interface AntigravityStateSyncResponse {
  message: string
  state: AntigravityAccountState
  remote: boolean
  catalog_source: string
  verified: boolean
}

export interface AntigravityCapabilityProbeResponse {
  message: string
  state: AntigravityAccountState
  result: AntigravityCapabilityObservation
  warning?: string
}

export interface AddAntigravityAccountRequest {
  name?: string
  auth_kind?: AntigravityAuthKind
  auth_json?: string
  api_key?: string
  models?: string[]
  model_mapping?: string
  proxy_url?: string
  group_ids?: number[]
}

export interface UpdateAntigravityAccountRequest {
  name?: string
  auth_json?: string
  api_key?: string
  models?: string[]
  model_mapping?: string
  proxy_url?: string
  group_ids?: number[]
  /** Caller-owned GCP project for Workspace / enterprise OAuth accounts; "" clears it. */
  user_project_id?: string
}

export interface AntigravityImportRequest {
  files: string[]
  /** 每项一个 Google refresh token;与 files 一起交给后端解析器。 */
  refresh_tokens?: string[]
  proxy_url?: string
  /** 把文件内携带的代理注册进代理池（该渠道一直会采用文件内代理，开关只控制是否入表）。 */
  import_proxy?: boolean
  group_ids?: number[]
}

export interface AntigravityImportItem {
  index: number
  sub_index?: number
  id?: number
  email?: string
  ok: boolean
  synced?: boolean
  warning?: string
  error?: string
}

export interface AntigravityImportResponse {
  total: number
  imported: number
  synced?: number
  degraded?: number
  failed: number
  group_ids?: number[]
  warning?: string
  items: AntigravityImportItem[]
  /** 以下三项仅在 import_proxy=true 时返回。 */
  proxies_imported?: number
  proxies_skipped?: number
  proxy_warning?: string
}

export interface AntigravityCreateResponse extends MessageResponse {
  id: number
  email?: string
  synced: boolean
  warning?: string
  group_ids?: number[]
}

export interface AntigravityOAuthStartRequest {
  name?: string
  proxy_url?: string
  oauth_client_key?: string
  group_ids?: number[]
}

export interface AntigravityOAuthStartResponse {
  session_id: string
  auth_url: string
  redirect_uri: string
  expires_at: ISODateString
}

export type AntigravityOAuthStatus =
  | 'waiting'
  | 'processing'
  | 'completed'
  | 'failed'
  | 'cancelled'
  | string

export interface AntigravityOAuthStatusResponse {
  session_id: string
  status: AntigravityOAuthStatus
  account_id?: number
  email?: string
  warning?: string
  error?: string
  expires_at: ISODateString
}

export interface AntigravityOAuthCompleteRequest {
  session_id: string
  callback_url: string
}

export interface AntigravityOAuthCompleteResponse {
  message: string
  session_id: string
}

export interface BatchUpdateGrokModelsRequest {
  ids: number[]
  models: string[]
}

export interface BatchUpdateGrokModelsResponse {
  message: string
  success: number
  failed: number
  models: string[]
}

export interface FetchGrokModelsResponse {
  models: string[]
}

export type GrokFactKind = 'user' | 'settings' | 'billing' | 'auto_topup'
export type GrokProtocol = 'responses' | 'chat_completions' | 'messages'

/** A sanitized control-plane observation. Token material is never included. */
export interface GrokAccountFact {
  account_id: number
  kind: GrokFactKind | string
  status: string
  http_status?: number
  payload?: Record<string, unknown> | null
  field_presence?: Record<string, string>
  credential_generation: number
  source?: string
  observed_at?: ISODateString
  expires_at?: ISODateString
  updated_at?: ISODateString
}

export interface GrokAccountIdentitySummary {
  credential_family_id: string
  archive_plan?: string
  archive_plan_source?: string
  jwt_tier?: string
  jwt_tier_trust?: string
}

export interface GrokModelCatalogSnapshot {
  account_id: number
  origin: string
  credential_generation: number
  auth_kind?: string
  status: string
  http_etag?: string
  etag_hint?: string
  etag_hint_observed_at?: ISODateString
  observed_at?: ISODateString
  expires_at?: ISODateString
  updated_at?: ISODateString
}

export interface GrokModelCatalogItem {
  account_id: number
  origin: string
  model_id: string
  display_name?: string
  description?: string
  base_url?: string
  api_base_url?: string
  api_backend?: GrokProtocol | string
  context_window?: number
  max_output_tokens?: number
  reasoning?: boolean | null
  backend_search?: boolean | null
  stream_tool_calls?: boolean | null
  supported_in_api?: boolean | null
  hidden?: boolean | null
  first_seen_at?: ISODateString
  observed_at?: ISODateString
}

export interface GrokModelCatalog {
  snapshot: GrokModelCatalogSnapshot
  items: GrokModelCatalogItem[]
}

export interface GrokModelCapability {
  account_id: number
  model_id: string
  origin: string
  protocol: GrokProtocol | string
  credential_generation: number
  status: string
  http_status?: number
  provider_code?: string
  source?: string
  retry_after_seconds?: number | null
  observed_at?: ISODateString
  expires_at?: ISODateString
  updated_at?: ISODateString
}

export interface GrokAccountState {
  account_id: number
  credential_generation: number
  identity?: GrokAccountIdentitySummary | null
  facts: Record<string, GrokAccountFact>
  catalogs: GrokModelCatalog[]
  capabilities: GrokModelCapability[]
}

export interface GrokStateSyncResponse {
  message: string
  state: GrokAccountState
  models: string[]
  synced_facts?: string[]
  errors?: Record<string, string>
}

export interface GrokCapabilityProbeResult {
  model_id: string
  protocol: GrokProtocol | string
  status: string
  http_status?: number
  provider_code?: string
  retry_after_seconds?: number | null
  observed_at?: ISODateString
}

export interface GrokCapabilityProbeResponse {
  message: string
  state: GrokAccountState
  results: GrokCapabilityProbeResult[]
}

// Grok Device Code OAuth（与 CLIProxyAPI / Grok CLI 一致）。
export interface GrokDeviceStartRequest {
  proxy_url?: string
  name?: string
  base_url?: string
  models?: string[]
}

export interface GrokDeviceStartResponse {
  session_id: string
  user_code: string
  verification_uri?: string
  verification_uri_complete?: string
  verification_url: string
  expires_in: number
  interval: number
}

export interface GrokDevicePollRequest {
  session_id: string
  proxy_url?: string
  name?: string
}

export interface GrokDevicePollResponse {
  status: 'pending' | 'authorized' | string
  slow_down?: boolean
  interval?: number
  user_code?: string
  expires_at?: string
  message?: string
  id?: number
  email?: string
}

// Grok Web SSO 批量导入：用 sso token 自动换成 Build(OAuth) 账号。
export interface GrokSSOImportRequest {
  tokens: string
  base_url?: string
  models?: string[]
  proxy_url?: string
  /** 添加/导入时直接绑定的账号分组；命中已存在账号时不改其分组。 */
  group_ids?: number[]
}

export interface GrokSSOImportItem {
  name?: string
  email?: string
  id?: number
  ok: boolean
  error?: string
  // 命中既有凭据身份时后端合并凭据而非新建：updated=已更新，revived=回收站账号已复活。
  updated?: boolean
  revived?: boolean
}

export interface GrokSSOImportResponse {
  total: number
  imported: number
  failed: number
  items: GrokSSOImportItem[]
}

// Grok 凭据文件批量导入（CPA.json / auth.json）：每项是一个文件的原始 JSON 内容。
export interface GrokBatchImportRequest {
  files: string[]
  base_url?: string
  models?: string[]
  proxy_url?: string
  /** 采用文件内携带的代理，并把它们注册进代理池。 */
  import_proxy?: boolean
  /** 添加/导入时直接绑定的账号分组；命中已存在账号时不改其分组。 */
  group_ids?: number[]
}

// 结果结构与 SSO 导入一致，复用 GrokSSOImportItem。
export interface GrokBatchImportResponse {
  total: number
  imported: number
  failed: number
  items: GrokSSOImportItem[]
  /** 以下三项仅在 import_proxy=true 时返回。 */
  proxies_imported?: number
  proxies_skipped?: number
  proxy_warning?: string
}

export interface UpdateAccountSchedulerRequest {
  upstream_request_id_header?: string | null
  score_bias_override?: number | null
  base_concurrency_override?: number | null
  skip_warm_tier?: boolean
  keep_concurrency_on_degrade?: boolean
  allowed_api_key_ids?: number[] | null
  proxy_url?: string | null
  tags?: string[] | null
  group_ids?: number[] | null
  auto_pause_5h_threshold?: number | null
  auto_pause_7d_threshold?: number | null
  auto_pause_5h_disabled?: boolean
  auto_pause_7d_disabled?: boolean
  ignore_usage_limit_status_override?: boolean | null
  dispatch_count_limit?: number | null
  scheduler_priority?: number | null
  custom_headers?: Record<string, string> | null
  codex_fingerprint_mode?: CodexFingerprintMode | null
  claude_fingerprint_mode?: 'preserve' | 'force' | '' | null
  claude_client_platform?: 'any' | 'claude_code_cli_only' | null
  claude_version_policy?: 'passthrough' | 'fixed' | 'minimum' | null
  claude_client_version?: string | null
  timezone?: string | null
  account_href?: string | null
}

export interface BatchUpdateAccountsRequest extends UpdateAccountSchedulerRequest {
  ids?: number[]
  selector?: AccountOperationSelector
  enabled?: boolean
  locked?: boolean
}

export interface AccountGroup {
  id: number
  name: string
  description: string
  color: string
  sort_order: number
  member_count: number
  base_concurrency_override: number | null
  auto_pause_5h_threshold: number
  auto_pause_7d_threshold: number
  proxy_urls: string[]
  channel: UpstreamChannel
  created_at: ISODateString
  updated_at: ISODateString
}

export interface AccountGroupsResponse {
  groups: AccountGroup[]
}

export interface CreateAccountGroupRequest {
  name: string
  description?: string
  color?: string
  sort_order?: number
  base_concurrency_override?: number | null
  auto_pause_5h_threshold?: number
  auto_pause_7d_threshold?: number
  proxy_urls?: string[]
  channel?: UpstreamChannel
}

export interface UpdateAccountGroupRequest {
  name?: string
  description?: string
  color?: string
  sort_order?: number
  base_concurrency_override?: number | null
  auto_pause_5h_threshold?: number
  auto_pause_7d_threshold?: number
  proxy_urls?: string[]
  channel?: UpstreamChannel
}

export interface AccountModelStat {
  model: string
  requests: number
  tokens: number
  input_tokens: number
  output_tokens: number
  reasoning_tokens: number
  cached_tokens: number
  account_billed: number
  user_billed: number
}

// 官方结算用量（wham daily-workspace-usage-counts 落库后的快照）。
// 与本地 usage_logs 聚合是两套口径：这份是 OpenAI 侧的权威账单数据。
export interface WhamDailyUsageSplit {
  client_id?: string
  model?: string
  users: number
  threads: number
  turns: number
  credits: number
  uncached_text_input_tokens?: number
  cached_text_input_tokens?: number
  text_output_tokens?: number
  text_total_tokens?: number
}

// 单个 (model, speed) 在某一天的份额（wham daily-token-usage-breakdown 落库后按天换算）。
// share 是当天内部的占比（0~1），只对这一天有意义，不能跨天相加；
// credits/usd 是后端已按 share 分摊好的当天官方成本，跨天累加用这两个。
// free 套餐 credits 恒为 0，但 share 仍然有效。speed 为 fast 即 priority 档。
export interface WhamDailyUsageBreakdownEntry {
  model: string
  speed: 'standard' | 'fast' | string
  share: number
  credits: number
  usd: number
}

// 按产品入口（cli / desktop_app / vscode / exec / web …）的当天份额，语义同上。
export interface WhamDailyUsageSurfaceEntry {
  surface: string
  share: number
  credits: number
  usd: number
}

export interface WhamDailyUsageItem {
  day: string
  credits: number
  usd: number
  users: number
  threads: number
  turns: number
  uncached_input_tokens: number
  cached_input_tokens: number
  output_tokens: number
  total_tokens: number
  // settled=false 表示这天还在结算（当天 UTC 的行恒为未结算）：token 与 credits 可能
  // 已经有值，但全天都在变，隔天回补后才稳定。
  settled: boolean
  clients: WhamDailyUsageSplit[]
  models: WhamDailyUsageSplit[]
  // 模型×速度拆分是否已同步到这一天；旧快照没有这三个字段。
  breakdown_available?: boolean
  breakdown?: WhamDailyUsageBreakdownEntry[]
  surfaces?: WhamDailyUsageSurfaceEntry[]
}

// 当前重置周期的官方成本与额度估算。估算 = 本周期已用官方成本 ÷ 实时已用百分比；
// 百分比是整数，区间按 ±0.5% 推算，低于 10% 时不可靠。
export interface WhamDailyUsageCycle {
  // 窗口信息与实时百分比都拿到了；false 时看 reason。
  available: boolean
  reason?: 'no_window' | 'window_stale' | 'no_percent' | 'no_credits' | 'percent_too_low' | string
  start_at?: string
  reset_at?: string
  window_seconds?: number
  window_kind?: 'weekly' | 'monthly' | ''
  used_percent?: number
  used_percent_updated_at?: string
  used_credits: number
  used_usd: number
  // 本周期内有官方结算数据的天数。
  days: number
  estimate?: {
    usd: number
    usd_low: number
    usd_high: number
    reliable: boolean
  }
}

export interface WhamDailyUsageResponse {
  days: number
  items: WhamDailyUsageItem[]
  totals: {
    credits: number
    usd: number
    total_tokens: number
    turns: number
  }
  credits_per_usd: number
  // 上游可回溯的天数（首次同步的深回补窗口），更早的历史只存在于本地快照。
  retention_days: number
  last_synced_at?: string
  // counts 端点刷新失败的原因（此时展示的是已存快照）。
  refresh_error?: string
  // 仅模型拆分端点刷新失败：counts 已刷新成功，只是按模型的成本可能落后一轮。
  breakdown_refresh_error?: string
  // 当前重置周期（7d 或月窗）的已用官方成本与额度估算；只有拿到窗口信息的 Codex OAuth 账号才有。
  cycle?: WhamDailyUsageCycle
}

export interface AccountUsageDayStat {
  date: string
  label: string
  requests: number
  tokens: number
  account_billed: number
  user_billed: number
}

export interface AccountKeyStat {
  api_key_id: number
  api_key_name: string
  api_key_masked: string
  requests: number
  tokens: number
  account_billed: number
  user_billed: number
}

export interface AccountUsageDetail {
  period_days: number
  active_days: number
  total_requests: number
  total_tokens: number
  input_tokens: number
  output_tokens: number
  reasoning_tokens: number
  cached_tokens: number
  cache_hit_rate: number
  total_account_billed: number
  total_user_billed: number
  avg_daily_account_billed: number
  avg_daily_user_billed: number
  avg_daily_requests: number
  avg_daily_tokens: number
  avg_duration_ms: number
  avg_first_token_ms: number
  p95_duration_ms: number
  error_requests: number
  error_rate: number
  retry_requests: number
  first_token_samples: number
  stream_requests: number
  stream_rate: number
  compact_requests: number
  compact_rate: number
  today: AccountUsageDayStat
  highest_cost_day?: AccountUsageDayStat
  highest_request_day?: AccountUsageDayStat
  history: AccountUsageDayStat[]
  models: AccountModelStat[]
  by_api_key: AccountKeyStat[]
}

export interface MessageResponse {
  message: string
  warning?: string
}

export interface SystemUpdateInfo {
  current_version: string
  latest_version: string
  has_update: boolean
  supported: boolean
  unsupported_reason?: string
  runtime_os: string
  runtime_arch: string
  mode: string
  build_type?: 'release' | 'dev' | 'custom' | string
  deployment_mode?: 'docker' | 'binary' | string
  release_name?: string
  release_notes?: string
  release_url?: string
  asset_name?: string
  published_at?: string
  warning?: string
}

export interface SystemUpdateResult extends MessageResponse {
  current_version: string
  latest_version: string
  need_restart: boolean
  restarting: boolean
  mode: string
  backup_path?: string
}

export interface CreateAccountResponse extends MessageResponse {
  id: number
}

export interface AdminErrorResponse {
  error: string
}

export interface HealthResponse {
  status: 'ok' | string
  build_version?: string
  available: number
  total: number
}

export interface SiteBranding {
  site_name: string
  site_logo: string
  background_image: string
  background_opacity: number
  background_blur: number
  background_glass_opacity: number
  background_glass_blur: number
}

export interface BackgroundUploadResponse {
  url: string
  filename: string
  mime_type: string
  bytes: number
}

export interface AccountEventTrendPoint {
  bucket: string
  added: number
  deleted: number
}

export interface OpsOverviewResponse {
  updated_at: ISODateString
  uptime_seconds: number
  database_driver: string
  database_label: string
  cache_driver: string
  cache_label: string
  cpu: {
    percent: number
    cores: number
  }
  memory: {
    percent: number
    used_bytes: number
    total_bytes: number
    process_bytes: number
    container_used_bytes?: number
    container_limit_bytes?: number
    container_percent?: number
    container_source?: 'cgroup' | 'process'
    heap_alloc_bytes?: number
    heap_inuse_bytes?: number
    heap_released_bytes?: number
    num_gc?: number
  }
  response_cache?: {
    backend_write_failures?: number
    effective_config: {
      generation: number
      local_max_bytes: number
      local_max_entry_bytes: number
      reconstruct_max_bytes: number
      write_policy?: ResponseCacheWritePolicy
    }
    applied_config: {
      generation: number
      local_max_bytes: number
      local_max_entry_bytes: number
      reconstruct_max_bytes: number
      write_policy?: ResponseCacheWritePolicy
    }
    entries: number
    max_entries: number
    current_bytes: number
    max_bytes: number
    high_water_bytes: number
    largest_entry_bytes: number
    shared_payload_bytes?: number
    local_hits: number
    local_misses: number
    remote_hits: number
    remote_misses: number
    expirations: number
    count_evictions: number
    byte_evictions: number
    oversize_bypasses: number
    oversize_rejections: number
    known_unavailable_errors: number
    skipped_writes?: number
    chain_owners?: number
    last_config_sync_at: ISODateString | ''
    last_config_sync_error: string
  }
  response_cache_writer?: {
    active_writes: number
    waiting_writes: number
    inflight_logical_bytes: number
    waiting_logical_bytes: number
    max_active_writes: number
    max_waiting_writes: number
    max_logical_bytes: number
    high_water_active_writes: number
    high_water_logical_bytes: number
    queue_rejections: number
    wait_timeouts: number
    oversize_active: boolean
  }
  request_memory?: {
    limit_bytes: number
    used_bytes: number
    high_water_bytes: number
    active_reservations: number
    rejections: number
  }
  api_key_auth_cache?: {
    enabled: boolean
    shared: boolean
    entries: number
    bytes: number
    max_entries: number
    max_bytes: number
    generation: number
    revision_max_age_ms: number
    local_hits: number
    remote_hits: number
    misses: number
    negative_hits: number
    db_loads: number
    quota_reads: number
    revision_checks: number
    invalidations: number
    errors: number
    evictions: number
    oversize_bypasses: number
  }
  runtime: {
    goroutines: number
    available_accounts: number
    total_accounts: number
  }
  requests: {
    active: number
    total: number
  }
  scheduler?: {
    engine: 'legacy' | 'shadow' | 'indexed' | string
    selection_total: number
    selection_fast_hit: number
    selection_slow_hit: number
    selection_miss: number
    selection_duration_ns: number
    slow_scanned_accounts: number
    wait_started: number
    wait_wakeups: number
    wait_timeouts: number
    wait_canceled: number
    waiters: number
    availability_signals: number
    snapshot_generation: number
    snapshot_account_count: number
    last_snapshot_at: ISODateString | ''
    outbox_watermark: number
    outbox_high_watermark: number
    outbox_backlog: number
    outbox_events: number
    outbox_batches: number
    outbox_errors: number
    outbox_lag_ms: number
    outbox_last_applied_at: ISODateString | ''
    routing_cache_hits: number
    routing_cache_misses: number
    routing_cache_builds: number
    routing_cache_fallbacks: number
    routing_cache_invalidations: number
    routing_cache_evictions: number
    routing_cache_entries: number
    routing_cache_accounts: number
    shadow_checks: number
    shadow_agreements: number
    shadow_mismatches: number
  }
  postgres: {
    healthy: boolean
    open: number
    in_use: number
    idle: number
    max_open: number
    wait_count: number
    usage_percent: number
  }
  redis: {
    healthy: boolean
    total_conns: number
    idle_conns: number
    stale_conns: number
    pool_size: number
    usage_percent: number
    wait_count?: number
    wait_duration_ns?: number
    timeouts?: number
    pending_requests?: number
  }
  traffic: {
    qps: number
    qps_peak: number
    tps: number
    tps_peak: number
    rpm: number
    tpm: number
    error_rate: number
    today_requests: number
    today_tokens: number
    rpm_limit: number
    avg_duration_ms: number
  }
}

export type RuntimeHealthStatus = 'ok' | 'degraded' | 'error' | string

export interface RuntimeCheck {
  component: string
  status: RuntimeHealthStatus
  code: string
  message: string
}

export interface RuntimeStatusResponse {
  updated_at: ISODateString
  status: RuntimeHealthStatus
  service: {
    status: RuntimeHealthStatus
    service_url: string
    admin_url: string
    api_base_url: string
    uptime_seconds: number
    goroutines: number
    go_version: string
    os: string
    arch: string
    pid: number
  }
  database: {
    status: RuntimeHealthStatus
    driver: string
    label: string
    location: string
    healthy: boolean
    error?: string
    open: number
    in_use: number
    idle: number
    max_open: number
    wait_count: number
    usage_percent: number
  }
  cache: {
    status: RuntimeHealthStatus
    driver: string
    label: string
    healthy: boolean
    error?: string
    total_conns: number
    idle_conns: number
    stale_conns: number
    pool_size: number
    usage_percent: number
  }
  usage_log: {
    status: RuntimeHealthStatus
    mode: string
    enabled: boolean
    batch_size: number
    flush_interval_seconds: number
    buffer_length: number
    buffer_capacity: number
    buffer_limit?: number
    dropped_total?: number
  }
  probes: {
    status: RuntimeHealthStatus
    lazy_mode: boolean
    codex_oauth_keepalive_enabled?: boolean
    claude_oauth_keepalive_enabled?: boolean
    background_refresh_interval_minutes: number
	    usage_probe_max_age_minutes: number
	    usage_probe_concurrency: number
	    usage_probe_responses_fallback_enabled: boolean
	    recovery_probe_interval_minutes: number
    usage_probe_running: boolean
    recovery_probe_running: boolean
    auto_cleanup_running: boolean
  }
  accounts: {
    status: RuntimeHealthStatus
    total: number
    available: number
    active_requests: number
    total_requests: number
    status_counts: Record<string, number>
  }
  image_storage: {
    status: RuntimeHealthStatus
    backend: string
    local_dir?: string
    bucket?: string
    prefix?: string
    healthy: boolean
    error?: string
  }
  admin_auth: {
    status: RuntimeHealthStatus
    source: string
    configured: boolean
  }
  checks: RuntimeCheck[]
}

export interface PromptFilterPatternQuarantine {
  index: number
  name: string
  code: string
  message: string
}

/** Antigravity OAuth client 条目：GET 视图带 has_secret 不含 client_secret；PUT 提交带 client_secret（留空 = 沿用已保存值）。 */
export interface AntigravityOAuthClientSetting {
  key: string
  client_id: string
  has_secret?: boolean
  client_secret?: string
}

/** Codex 渠道当前由谁承担出站:resin 为整层覆盖,proxy_chain 表示按 账号 > 分组 > 代理池 > 全局 > 直连 解析。 */
export interface CodexEgressSummary {
  mode: 'resin' | 'proxy_chain' | string
  resin_enabled: boolean
  /** 打码后的 Resin 地址(不含 token),仅用于展示。 */
  resin_endpoint?: string
  resin_platform_name?: string
}

export interface SystemSettings {
  site_name: string
  site_logo: string
  background_image: string
  background_opacity: number
  background_blur: number
  background_glass_opacity: number
  background_glass_blur: number
  max_concurrency: number
  global_rpm: number
  test_model: string
  test_content: string
  test_concurrency: number
  background_quiet_hours: { start: string; end: string }[]
  background_refresh_interval_minutes: number
	  usage_probe_max_age_minutes: number
	  usage_probe_concurrency: number
	  usage_probe_responses_fallback_enabled: boolean
	  recovery_probe_interval_minutes: number
  lazy_mode: boolean
  codex_oauth_keepalive_enabled: boolean
  claude_oauth_keepalive_enabled: boolean
  proxy_url?: string
  pg_max_conns: number
  redis_pool_size: number
  auto_clean_unauthorized: boolean
  auto_clean_rate_limited: boolean
  admin_secret: string
  admin_secret_configured?: boolean
  admin_auth_source: 'env' | 'database' | 'disabled' | string
  auto_clean_full_usage: boolean
  auto_clean_error: boolean
  auto_clean_expired: boolean
  auto_reset_credits_on_exhaustion_enabled: boolean
  auto_reset_credits_on_5h_exhaustion_enabled: boolean
  auto_reset_credits_enabled: boolean
  auto_reset_credits_before_expiry_min: number
  auto_activate_5h_window_enabled: boolean
  proxy_pool_enabled: boolean
  fast_scheduler_enabled: boolean
  scheduler_engine: 'legacy' | 'shadow' | 'indexed'
  codex_force_websocket: boolean
  codex_plan_model_allowlists: Record<string, string[]>
  codex_model_auto_sync_mode: 'off' | 'free' | 'all'
  codex_telemetry_enabled: boolean
  codex_telemetry_timing_debug: boolean
  codex_request_compression: boolean
  codex_ws_weak_network_mode: boolean
  codex_ws_keepalive_enabled: boolean
  codex_ws_keepalive_interval_sec: number
  codex_ws_hide_upstream_errors: boolean
  codex_ws_silent_retry_enabled: boolean
  codex_ws_silent_max_retries: number
  codex_ws_fallback_enabled: boolean
  codex_ws_fallback_respect_retry_after: boolean
  codex_ws_fallback_session_on_426: boolean
  codex_ws_fallback_cooldown_seconds: number
  codex_ws_size_router_enabled: boolean
  codex_ws_busy_acquire_max_wait_sec: number
  codex_ws_busy_overflow_enabled: boolean
  codex_ws_busy_patience_sec: number
  codex_ws_stateless_slots: number
  codex_ws_downstream_keepalive_slots: number
  // GitHub 访问（issue #522）：token 只写不读，响应仅回 configured
  github_token?: string
  github_token_configured?: boolean
  github_proxy_url: string
  // Codex 过载熔断：窗口内 server_is_overloaded 占比达阈值自动暂停调度
  codex_overload_pause_enabled: boolean
  codex_overload_threshold_percent: number
  codex_overload_pause_minutes: number
  codex_overload_window_minutes: number
  codex_continue_thinking_enabled: boolean
  overflow_auto_compact_enabled: boolean
  disable_chat_completions: boolean
  compact_via_responses_enabled: boolean
  codex_preflight_sse_passthrough_enabled: boolean
  codex_continue_max_rounds: number
  utls_shutdown_timeout_minutes: number
  scheduler_mode: string
  affinity_mode?: string
  session_affinity_spread?: boolean
  session_slot_buffer_enabled: boolean
  session_slot_buffer_seconds: number
  grok_affinity_mode?: string
  grok_probe_enabled?: boolean
  grok_probe_interval_minutes?: number
  grok_max_rate_limit_retries?: number
  grok_follow_up_effort_enabled?: boolean
  grok_follow_up_tool_effort?: string
  grok_follow_up_small_effort?: string
  grok_quality_guard_enabled?: boolean
  grok_quality_guard_max_attempts?: number
  grok_quality_guard_hold_timeout_sec?: number
  grok_quality_guard_on_exhausted?: string
  grok_quality_guard_account_cooldown_hours?: number
  grok_oauth_client_id?: string
  /** 环境变量 GROK_OAUTH_CLIENT_ID 是否正压着上面的设置（只读，后端下发）。 */
  grok_oauth_client_id_env_override?: boolean
  /** 实际生效的 client_id（只读，后端下发）。 */
  grok_oauth_client_id_effective?: string
  /** 系统设置里的 Antigravity OAuth client 列表；GET 不回显 client_secret（has_secret 标记），PUT 时 client_secret 留空表示沿用已保存值。 */
  antigravity_oauth_clients?: AntigravityOAuthClientSetting[]
  /** 系统设置里指定的活跃 client key（空 = 用第一个）。 */
  antigravity_oauth_client_key?: string
  /** 环境变量 ANTIGRAVITY_OAUTH_CLIENTS 注入的条目（只读，同 key 冲突时以环境变量为准）。 */
  antigravity_oauth_env_clients?: AntigravityOAuthClientSetting[]
  /** 环境变量 ANTIGRAVITY_OAUTH_CLIENT_KEY 是否正压着活跃 key 设置（只读）。 */
  antigravity_oauth_client_key_env_override?: boolean
  /** 实际生效的活跃 client key（只读，后端下发）。 */
  antigravity_oauth_active_key_effective?: string
  /** 未配置环境变量/系统设置时，当前使用内置官方 Desktop client。 */
  antigravity_oauth_using_builtin?: boolean
  /** 内置官方 client 的公开视图（不含 secret）。 */
  antigravity_oauth_builtin_client?: AntigravityOAuthClientSetting
  max_retries: number
  max_rate_limit_retries: number
  retry_interval_ms: number
  transport_retry_policy: string
  continuous_retry_enabled: boolean
  continuous_retry_catch_all: boolean
  continuous_retry_categories: string[]
  continuous_retry_status_codes: number[]
  continuous_retry_error_codes: string[]
  continuous_retry_max_duration_seconds: number
  /** 新导入/新建 Codex 账号默认盖上的设备指纹收敛档位（off/device/session/full）。 */
  codex_fingerprint_default_mode: string
  allow_remote_migration: boolean
  database_driver: string
  database_label: string
  cache_driver: string
  cache_label: string
  response_cache_local_max_bytes: number
  response_cache_local_max_entry_bytes: number
  response_cache_reconstruct_max_bytes: number
  response_cache_write_policy: ResponseCacheWritePolicy
  readonly response_cache_config_generation: number
  output_guard_enabled: boolean
  output_guard_max_tool_argument_bytes: number
  output_guard_max_tool_argument_deltas: number
  output_guard_max_channel_bytes: number
  output_guard_max_request_bytes: number
  readonly output_guard_config_generation: number
  relay_model_cooldown_mode: ModelCooldownMode
  relay_model_cooldown_seconds: number
  relay_model_cooldown_backoff_enabled: boolean
  oauth_model_cooldown_mode: ModelCooldownMode
  oauth_model_cooldown_seconds: number
  oauth_model_cooldown_backoff_enabled: boolean
  oauth_unsupported_model_cooldown_seconds: number
  expired_cleaned?: number
  model_mapping: string
  codex_model_mapping: string
  payload_rules: string
  upstream_header_overrides: Record<string, string>
  reasoning_effort_models: string
  resin_url: string
  resin_platform_name: string
  /** 后端权威的 Codex 出口摘要(只读):Resin 启用时代理池/分组/账号/全局代理对 Codex 渠道均不参与出站。 */
  codex_egress?: CodexEgressSummary
  prompt_filter_enabled: boolean
  prompt_filter_mode: 'monitor' | 'warn' | 'block' | string
  prompt_filter_threshold: number
  prompt_filter_strict_threshold: number
  prompt_filter_strict_terminal_enabled: boolean
  prompt_filter_advanced_config: string
  /** Configured scope, even when Prompt inspection is off. Write via the advanced-config record_scope field. */
  prompt_filter_record_scope?: PromptRecordScope
  prompt_request_recording_enabled?: boolean
  prompt_filter_log_matches: boolean
  prompt_filter_max_text_length: number
  prompt_filter_sensitive_words: string
  prompt_filter_custom_patterns: string
  prompt_filter_custom_patterns_expected?: string
  prompt_filter_pattern_quarantines?: PromptFilterPatternQuarantine[]
  prompt_filter_disabled_patterns: string
  prompt_filter_review_enabled: boolean
  prompt_filter_review_api_key?: string
  prompt_filter_review_api_key_configured?: boolean
  prompt_filter_review_api_key_count?: number
  prompt_filter_review_base_url: string
  prompt_filter_review_model: string
  prompt_filter_review_timeout_seconds: number
  prompt_filter_review_fail_closed: boolean
  client_compat_mode: 'preserve' | 'auto' | 'force' | string
  codex_min_cli_version: string
  codex_images_native_enabled: boolean
  codex_images_main_model: string
  codex_images_default_main_model?: string
  codex_cli_version_sync_enabled: boolean
  codex_cli_version_sync_interval_hours: number
  codex_synced_cli_version?: string
  codex_synced_desktop_mac_build?: string
  codex_synced_desktop_windows_build?: string
  codex_synced_vscode_build?: string
  /** 已验证的应用与内置 CLI 配对；只读，不随设置保存。 */
  codex_client_versions?: CodexClientVersionTarget[]
  codex_effective_cli_version?: string
  codex_user_agent_config: string
  usage_log_mode: 'full' | 'errors' | 'off' | string
  usage_log_batch_size: number
  usage_log_flush_interval_seconds: number
  stream_flush_policy: 'immediate' | 'coalesce' | string
  stream_flush_interval_ms: number
  first_token_mode: 'strict' | 'loose' | string
  first_token_timeout_seconds: number
  persistent_first_token_timeout_seconds: number
  persistent_silence_exempt: boolean
  background_responses_enabled: boolean
  response_binding_ttl_hours: number
  first_token_excludes_ws_acquire: boolean
  billing_tier_policy: 'actual' | 'requested' | string
  models_list_read_max_bytes: number
  show_full_usage_numbers: boolean
  show_upstream_model_mismatch: boolean
  public_key_usage_page_enabled: boolean
  public_image_studio_page_enabled: boolean
  public_account_portal_page_enabled: boolean
  image_storage_backend: 'local' | 's3' | string
  image_s3_endpoint: string
  image_s3_region: string
  image_s3_bucket: string
  image_s3_access_key: string
  image_s3_secret_key: string
  image_s3_secret_key_configured?: boolean
  image_s3_prefix: string
  image_s3_force_path_style: boolean
  auto_pause_5h_threshold: number
  auto_pause_7d_threshold: number
  auto_pause_5h_guard_band_percent: number
  auto_pause_5h_guard_concurrency: number
  smart_pacing_enabled: boolean
  smart_pacing_min_concurrency: number
  smart_pacing_windows: string
  ignore_usage_limit_status: boolean
}

export interface SetupHintsResponse {
  service_url?: string
  admin_url?: string
  api_base_url?: string
  database?: {
    driver?: string
    label?: string
    location?: string
  }
  cache?: {
    driver?: string
    label?: string
  }
  data?: {
    image_local_dir?: string
    image_storage_backend?: string
  }
  usage?: {
    log_mode?: string
    batch_size?: number
    flush_interval_seconds?: number
  }
}

export interface PromptFilterMatch {
  name: string
  weight: number
  category?: string
  strict?: boolean
  signal_only?: boolean
}

export interface PromptFilterVerdict {
  enabled: boolean
  mode: string
  action: 'allow' | 'warn' | 'block' | string
  score: number
  raw_score: number
  threshold: number
  strict_hit: boolean
  matched: PromptFilterMatch[]
  text_preview?: string
  reason?: string
  extracted_chars: number
  reviewed?: boolean
  review_flagged?: boolean
  review_error?: string
  review_model?: string
}

export interface PromptFilterLog {
  id: number
  created_at: ISODateString
  source: string
  endpoint: string
  protocol?: string
  provider?: string
  model: string
  action: string
  mode: string
  score: number
  audit_score?: number
  threshold: number
  policy_profile?: string
  reason_code?: string
  primary_origin?: string
  strike_eligible?: boolean
  matched_patterns: string
  match_context?: string
  text_preview: string
  full_text: string
  api_key_id: number
  api_key_name: string
  api_key_masked: string
  client_ip: string
  error_code: string
  review_model: string
  review_flagged: boolean
	review_error: string
	reviewed: boolean
	review_confidence: number | null
	review_threshold: number | null
	review_reason: string
	review_endpoint: string
	review_request_mode: string
	review_latency_ms: number | null
	request_correlation_id?: string
	newapi_policy_status?: string
	newapi_platform?: string
  newapi_user_id?: string
  newapi_request_id?: string
  newapi_decision_id?: string
  session_hash?: string
  client_ip_hash?: string
}

export interface PromptFilterLogsResponse {
  logs: PromptFilterLog[]
  total: number
  page: number
  page_size: number
}

export type PromptPolicyEvaluationState = 'completed' | 'not_run' | 'unavailable' | 'legacy_unknown'
export type PromptPolicyLocalOutcome = 'no_hit' | 'audit_hit' | 'warn' | 'block'
export type PromptPolicyLocalComparison = 'confirmed_miss' | 'upstream_only' | 'evidence_unavailable' | 'local_detected' | 'not_comparable' | 'legacy_unknown'

export interface PromptPolicyIncident {
	id: number
	incident_id: string
	request_correlation_id?: string
	created_at: ISODateString
	attempt_index: number
	transport: string
	endpoint: string
	protocol: string
	provider: string
	model: string
	status_code: number
	account_id: number
	account_name: string
	account_platform: string
	account_group_ids: number[]
	account_group_names: string[]
	api_key_id: number
	api_key_name: string
	api_key_masked: string
	api_key_allowed_group_ids: number[]
	api_key_allowed_group_names: string[]
	routing_snapshot_state: 'event_snapshot' | 'current_inferred' | 'unavailable'
	platform: string
	newapi_policy_status?: string
	newapi_platform?: string
	newapi_user_id?: string
	newapi_request_id?: string
	session_hash?: string
	client_ip_hash?: string
	source_ref?: string
	upstream_error_code: string
	upstream_error: string
	local_evaluation_state: PromptPolicyEvaluationState
	local_outcome: PromptPolicyLocalOutcome
	local_action: string
	local_score: number | null
	local_raw_score: number | null
	local_audit_score: number | null
	local_audit_raw_score: number | null
	local_threshold: number
	local_mode: string
	local_policy_profile: string
	local_reason_code: string
	local_reason: string
	local_primary_origin: string
	local_strike_eligible: boolean
	local_review_model: string
	local_review_flagged: boolean
	local_review_error: string
	local_matched_patterns: string
	prompt_fingerprint: string
	prompt_preview: string
	prompt_text: string
	prompt_available: boolean
	local_comparison: PromptPolicyLocalComparison
	candidate_id?: number
	candidate_evidence_id?: number
	local_miss: boolean
}

export interface PromptPolicyIncidentsResponse {
	incidents: PromptPolicyIncident[]
	total: number
	page: number
	page_size: number
}

export interface PromptPolicyAuditHealth {
	ok: boolean
	status: 'healthy' | 'degraded' | string
	storage_ready: boolean
	prompt_filter_enabled: boolean
	review_enabled: boolean
	review_fail_closed: boolean
	review_pool: {
		configured: number
		available: number
		cooling_down: number
		probing: number
		next_retry_at?: ISODateString
	}
	conversation_lock_enabled: boolean
	incident_count: number
	latest_incident_id?: string
	latest_incident_at?: ISODateString
	queue: {
		enqueued: number
		completed: number
		dropped_high: number
		dropped_low: number
		failed: number
		pending_high: number
		pending_low: number
		retained_bytes: number
	}
}

export interface PromptPolicyIncidentDetailResponse {
	incident: PromptPolicyIncident
	matches: PromptFilterMatch[]
	risk_subjects?: PromptRiskIncidentSubject[]
	candidate?: {
		id: number
		status: string
		kind: string
		name: string
		category: string
		evidence_count: number
		sample_preview?: string
	}
	evidence?: {
		id: number
		source_kind: string
		source_ref?: string
		prompt_policy_incident_id?: string
		observed_at: ISODateString
	}
}

export type PromptRiskSubjectType = 'newapi_user' | 'session' | 'api_key' | 'client_ip' | 'upstream_account'
export type PromptRiskLevel = 'low' | 'observed' | 'elevated' | 'high' | 'critical'

export interface PromptRiskScoreBreakdown {
  local_signal: number
  upstream_signal: number
  recurrence: number
  identity_confidence: number
}

export type PromptRiskTrustStatus = 'active' | 'suspended' | 'revoked' | 'expired'

export interface PromptRiskTrustPolicy {
  id: number
  subject_type: PromptRiskSubjectType
  subject_key: string
  status: PromptRiskTrustStatus | string
  source: 'manual' | 'automatic' | string
  reason?: string
  risk_threshold: number
  valid_until: ISODateString
  last_evaluated_at?: ISODateString
  last_risk_score: number
  last_risk_level?: PromptRiskLevel | string
  bypass_count: number
  last_bypass_at?: ISODateString
  model_review_count: number
  last_model_review_at?: ISODateString
  created_at: ISODateString
  updated_at: ISODateString
}

export interface PromptRiskTrustEvent {
  id: number
  policy_id: number
  subject_type: PromptRiskSubjectType
  subject_key: string
  event_type: string
  reason?: string
  risk_score: number
  risk_level?: PromptRiskLevel | string
  request_id_hash?: string
  created_at: ISODateString
}

export interface PromptRiskAdaptiveReviewBasis {
  enabled: boolean
  review_enabled: boolean
  eligible: boolean
  decision: 'disabled' | 'not_person' | 'adaptive_active' | 'suspended' | 'eligible' | 'building_history' | 'unavailable' | string
  clean_review_count: number
  positive_evidence_count: number
  min_clean_reviews: number
  min_observation_hours: number
  observation_hours: number
  sample_percent: number
  force_review_interval_minutes: number
  trust_duration_hours: number
  risk_threshold: number
  first_clean_at?: ISODateString
  last_clean_at?: ISODateString
  next_forced_review_at?: ISODateString
  force_review_due: boolean
}

export interface PromptRiskProfile {
  subject_type: PromptRiskSubjectType
  subject_key: string
  subject_display: string
  platform?: string
  newapi_user_id?: string
  newapi_user_name?: string
  newapi_user_email?: string
  newapi_user_group?: string
  is_person: boolean
  identity_confidence: number
  risk_score: number
  risk_level: PromptRiskLevel
  recommended_actions: string[]
  score_breakdown: PromptRiskScoreBreakdown
  has_activity: boolean
  identity_source?: string
  identity_updated_at?: ISODateString
  latest_at: ISODateString
  event_count: number
  events_10m: number
  events_24h: number
  events_7d: number
  events_30d: number
  upstream_cy_count: number
  confirmed_miss_count: number
  local_block_count: number
  local_warn_count: number
  distinct_fingerprints: number
  repeated_fingerprints: number
  api_key_id?: number
  api_key_name?: string
  api_key_masked?: string
  account_id?: number
  account_name?: string
  trust_policy?: PromptRiskTrustPolicy
  conversation_lock?: PromptConversationLock
}

export interface PromptConversationLock {
  id: number
  lock_key: string
  status: 'active' | 'unlocked'
  identity_kind: 'newapi' | 'codex_session' | 'fingerprint_replay' | string
  platform: string
  newapi_user_id: string
  session_fingerprint: string
  session_hash: string
  incident_id?: string
  decision_id: string
  request_id?: string
  reason_code: string
  endpoint?: string
  model?: string
  trigger_count: number
  unlock_count: number
  locked_at: ISODateString
  unlocked_at?: ISODateString
  unlock_reason?: string
	restriction_scope?: 'conversation' | 'user_cooldown' | 'fingerprint_replay'
  expires_at?: ISODateString
  remaining_seconds?: number
  created_at: ISODateString
  updated_at: ISODateString
}

export interface PromptRiskEvent {
  id: number
  created_at: ISODateString
  source_type: string
  source_id: string
  incident_id?: string
  prompt_filter_log_id?: number
  request_correlation_id?: string
  subject_type: PromptRiskSubjectType
  subject_key: string
  subject_display: string
  platform?: string
  newapi_user_id?: string
  newapi_user_name?: string
  newapi_user_email?: string
  newapi_user_group?: string
  is_person: boolean
  identity_confidence: number
  event_kind: string
  request_risk_score: number
  evidence_confidence: number
  reason_code?: string
  action?: string
  local_outcome?: string
  local_comparison?: string
  endpoint?: string
  model?: string
  prompt_fingerprint?: string
  prompt_preview?: string
  api_key_id?: number
  api_key_name?: string
  api_key_masked?: string
  account_id?: number
  account_name?: string
}

export interface PromptRiskProfilesResponse {
  profiles: PromptRiskProfile[]
  total: number
  page: number
  page_size: number
  scoring_version: string
  guardrail: string
}

export interface PromptRiskProfileDetailResponse {
  profile: PromptRiskProfile
  events: PromptRiskEvent[]
  trust_events: PromptRiskTrustEvent[]
  adaptive_review_basis: PromptRiskAdaptiveReviewBasis
  event_total: number
  event_page: number
  event_page_size: number
  trust_event_total: number
  trust_event_page: number
  trust_event_page_size: number
  scoring_version: string
  guardrail: string
}

export interface PromptFilterTestResponse {
  verdict: PromptFilterVerdict
  decision?: PromptGuardDecision
  protocol?: string
  provider?: string
  endpoint?: string
  model?: string
}

export interface PromptReviewTestRequest {
  text: string
  api_key?: string
  base_url: string
  model: string
  request_mode: 'moderations' | 'chat_completions' | string
  system_prompt: string
  user_prompt_template: string
  payload_template: string
  confidence_threshold: number
  moderation_thresholds: Record<string, number>
  timeout_seconds: number
  max_concurrent: number
  max_text_length: number
  test_all_keys?: boolean
}

export interface PromptReviewKeyTestResult {
  key_index: number
  key_id?: string
  key_masked?: string
  ok: boolean
  endpoint?: string
  model?: string
  flagged: boolean
  confidence: number
  reason?: string
  highest_category?: string
  decision_category?: string
  decision_score?: number
  decision_threshold?: number
  category_scores?: Record<string, number>
  moderation_thresholds?: Record<string, number>
  latency_ms: number
  error?: string
}

export interface PromptReviewAPIKeyDescriptor {
  id: string
  index: number
  masked: string
}

export interface PromptReviewAPIKeysResponse {
  items: PromptReviewAPIKeyDescriptor[]
  count: number
}

export interface PromptReviewProfile {
  id: string
  name: string
  base_url: string
  model: string
  request_mode: string
  timeout_seconds: number
  key_count: number
  active: boolean
  created_at: ISODateString
  updated_at: ISODateString
}

export interface PromptReviewProfilesResponse {
  profiles: PromptReviewProfile[]
}

export interface PromptReviewTestResponse {
  ok: boolean
  endpoint: string
  model: string
  flagged: boolean
  confidence: number
  confidence_threshold: number
  reason?: string
  highest_category?: string
  decision_category?: string
  decision_score?: number
  decision_threshold?: number
  category_scores?: Record<string, number>
  moderation_thresholds?: Record<string, number>
  latency_ms: number
  key_count?: number
  results?: PromptReviewKeyTestResult[]
}

export interface PromptFilterRulePatternTestResponse {
  matched: boolean
  error?: string
}

export type PromptGuardMode = 'inherit' | 'off' | 'shadow' | 'warn' | 'enforce'

export type PromptGuardProfile = 'balanced' | 'strict' | 'research'

export type PromptGuardProvider = 'openai' | 'anthropic' | 'xai' | 'unknown'

export interface PromptGuardDecision {
  enabled: boolean
  mode: string
  profile: string
  application_prompt_kind?: string
  action: string
  would_action: string
  score: number
  raw_score: number
  audit_score?: number
  audit_raw_score?: number
  reason_code?: string
  reason?: string
  terminal?: boolean
  strike_eligible?: boolean
  truncated?: boolean
  current_user_truncated?: boolean
  auxiliary_truncated?: boolean
  primary_origin?: string
  primary_detector?: string
  signals?: PromptGuardSignal[]
  errors?: string[]
}

export interface PromptGuardSignal {
  detector: string
  family: string
  category?: string
  correlation_key?: string
  origin: string
  layer_mode: string
  score: number
  raw_score: number
  confidence: number
  suggested_action: string
  terminal_candidate?: boolean
  strike_eligible?: boolean
  reason?: string
  matches?: PromptFilterMatch[]
}

export interface PromptGuardPerformanceConfig {
  async_shadow_auxiliary_enabled: boolean
  exact_segment_cache_enabled: boolean
  exact_segment_cache_entries: number
  exact_segment_cache_ttl_seconds: number
  max_segments: number
  max_current_user_bytes: number
  max_auxiliary_bytes: number
  scan_chunk_bytes: number
  scan_overlap_bytes: number
  shadow_workers: number
  shadow_queue_size: number
  shadow_overflow_mode: 'drop'
}

export type PromptGuardLayer =
  | 'current_user'
  | 'history'
  | 'system'
  | 'developer'
  | 'instructions'
  | 'tool_output'
  | 'tool_arguments'
  | 'attachment_refs'
  | 'session_context'
  | 'attachment_content'

export interface PromptGuardConfig {
  mode: PromptGuardMode
  default_profile: PromptGuardProfile
  allow_trusted_overrides: boolean
  provider_profiles: Partial<Record<PromptGuardProvider, PromptGuardProfile>>
  layers: Record<PromptGuardLayer, { mode: PromptGuardMode }>
  performance: PromptGuardPerformanceConfig
}

export type AdvancedConfigObject = Record<string, unknown>

export interface AdvancedConfigDocument {
  ok: boolean
  value: AdvancedConfigObject | null
  error: 'invalid_json' | 'root_not_object' | null
}

export interface AdvancedConfigPatch {
  path: readonly string[]
  value?: unknown
  remove?: boolean
}

export interface AdvancedConfigPatchResult extends AdvancedConfigDocument {
  serialized: string
}

function isAdvancedConfigObject(value: unknown): value is AdvancedConfigObject {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

/**
 * Parse the persisted advanced configuration without normalizing or rebuilding
 * it. Callers can derive a typed view separately while retaining this original
 * tree as the source of truth for compatible field-level updates.
 */
export function parseAdvancedConfigDocument(raw: string): AdvancedConfigDocument {
  try {
    const value = JSON.parse(raw || '{}') as unknown
    if (!isAdvancedConfigObject(value)) {
      return { ok: false, value: null, error: 'root_not_object' }
    }
    return { ok: true, value, error: null }
  } catch {
    return { ok: false, value: null, error: 'invalid_json' }
  }
}

export function readAdvancedConfigPath(
  value: AdvancedConfigObject | null,
  path: readonly string[],
): unknown {
  let current: unknown = value
  for (const key of path) {
    if (!isAdvancedConfigObject(current)) return undefined
    current = current[key]
  }
  return current
}

/** Smallest JSON merge patch from the saved document to the edited draft. */
export function diffAdvancedConfigObjects(saved: AdvancedConfigObject, draft: AdvancedConfigObject): AdvancedConfigObject {
  const patch: AdvancedConfigObject = Object.create(null)
  for (const key of new Set([...Object.keys(saved), ...Object.keys(draft)])) {
    const before = Object.prototype.hasOwnProperty.call(saved, key) ? saved[key] : undefined
    const after = Object.prototype.hasOwnProperty.call(draft, key) ? draft[key] : undefined
    if (isAdvancedConfigObject(before) && isAdvancedConfigObject(after)) {
      const changes = diffAdvancedConfigObjects(before, after)
      if (Object.keys(changes).length) patch[key] = changes
    } else if (JSON.stringify(before) !== JSON.stringify(after)) {
      patch[key] = after ?? null
    }
  }
  return patch
}

/**
 * Apply only explicitly edited JSON paths to a freshly parsed document. This
 * preserves unknown top-level and nested fields, including future enum values.
 * Invalid JSON is returned untouched so the UI can block saving instead of
 * silently replacing it with defaults.
 */
export function patchAdvancedConfigDocument(
  raw: string,
  patches: readonly AdvancedConfigPatch[],
): AdvancedConfigPatchResult {
  const parsed = parseAdvancedConfigDocument(raw)
  if (!parsed.ok || !parsed.value) {
    return { ...parsed, serialized: raw }
  }

  const root = parsed.value
  for (const patch of patches) {
    if (patch.path.length === 0) continue
    let current = root
    for (const key of patch.path.slice(0, -1)) {
      const child = current[key]
      if (isAdvancedConfigObject(child)) {
        current = child
      } else {
        const next: AdvancedConfigObject = {}
        current[key] = next
        current = next
      }
    }
    const leaf = patch.path[patch.path.length - 1]
    if (patch.remove) delete current[leaf]
    else current[leaf] = patch.value
  }

  return {
    ok: true,
    value: root,
    error: null,
    serialized: JSON.stringify(root),
  }
}

export interface PromptFilterRule {
  name: string
  pattern: string
  weight: number
  category?: string
  strict?: boolean
  enabled?: boolean
  builtin?: boolean
}

export interface PromptFilterRulesResponse {
  builtin_patterns: PromptFilterRule[]
  custom_patterns: PromptFilterRule[]
  disabled_patterns: string[]
}

export interface PromptIntelligenceRuleDraft {
  name: string
  pattern: string
  weight: number
  category: string
  strict: boolean
  rationale?: string
  source_url?: string
  change_type?: 'new' | 'update' | string
}

export interface PromptIntelligenceCandidate extends PromptIntelligenceRuleDraft {
  id: number
  fingerprint: string
  kind: 'pattern' | 'evidence' | string
  lifecycle_status: 'pending' | 'published' | 'dismissed' | 'superseded' | string
  source?: string
  evidence_count: number
  sample_preview?: string
  protocol?: string
  provider?: string
  model?: string
  api_key_id?: number
  api_key_name?: string
  ai_analyzed?: boolean
  ai_analysis_count?: number
  ai_analyzed_at?: string
  latest_ai_analysis?: PromptIntelligenceAIAnalysisResponse
  created_at?: string
  updated_at?: string
  last_seen_at?: string
}

export interface PromptIntelligenceRunCandidate extends PromptIntelligenceRuleDraft {
  id?: number
  fingerprint?: string
  kind?: 'pattern' | 'evidence' | string
  lifecycle_status?: string
  status?: 'new' | 'update' | string
  source?: string
  evidence_count?: number
  sample_preview?: string
}

export interface PromptIntelligenceCandidatesResponse {
  candidates: PromptIntelligenceCandidate[]
  total: number
}

export interface PromptIntelligenceEvidence {
  id: number
  source_kind: string
  source_ref?: string
  sample_preview?: string
  metadata: Record<string, unknown>
  protocol?: string
  provider?: string
  model?: string
  api_key_id?: number
  api_key_name?: string
  observed_at: string
  incident_id?: string
  risk_subjects?: PromptRiskIncidentSubject[]
}

export interface PromptIntelligenceEvidenceResponse {
  candidate: PromptIntelligenceCandidate
  evidence: PromptIntelligenceEvidence[]
}

export type PromptIntelligenceAIProvider = 'review' | 'account_pool'
export type PromptIdentityUpdateMode = 'suggest' | 'guarded_auto'

export interface PromptIntelligenceAIAnalysisRequest {
  provider: PromptIntelligenceAIProvider
  model?: string
  api_key_id?: number
  identity_update_mode: PromptIdentityUpdateMode
}

export interface PromptIntelligenceGatewayKey {
  id: number
  name: string
  masked: string
  status: 'active' | 'expired' | 'quota_exhausted' | string
}

export interface PromptIntelligenceAIProvidersResponse {
  review: { configured: boolean; model: string; key_count: number }
  gateway_keys: PromptIntelligenceGatewayKey[]
}

export interface PromptIntelligenceAIIdentityPatch {
  clauses: string[]
  rationale?: string
}

export interface PromptIntelligenceAIDecision {
  decision: 'no_change' | 'rule' | 'identity' | 'both'
  confidence: number
  reason: string
  rule?: PromptIntelligenceRuleDraft
  identity_patch?: PromptIntelligenceAIIdentityPatch
}

export interface PromptIdentityUpdateResult {
  mode: 'suggest' | 'guarded_auto' | 'manual' | 'rollback' | string
  suggested: boolean
  eligible: boolean
  applied: boolean
  rolled_back?: boolean
  analysis_evidence_id: number
  revision_evidence_id?: number
  clauses?: string[]
  block_reason?: string
}

export interface PromptIntelligenceAIAnalysisResponse {
  analysis_evidence_id: number
  provider: PromptIntelligenceAIProvider
  model: string
  evidence_basis?: 'prompt' | 'context_only'
  decision: PromptIntelligenceAIDecision
  rule_candidate?: PromptIntelligenceCandidate
  rule_error?: string
  identity_update: PromptIdentityUpdateResult
}

export interface PromptRiskIncidentSubject {
	subject_type: PromptRiskSubjectType
	subject_key: string
	subject_display: string
	platform?: string
	is_person: boolean
	identity_confidence: number
	newapi_user_id?: string
	newapi_user_name?: string
	newapi_user_email?: string
	newapi_user_group?: string
	event_count: number
}

export interface PromptIntelligenceDraftSuggestion {
  provider: PromptIntelligenceAIProvider
  model: string
  evidence_basis: 'prompt' | 'context_only'
  confidence: number
  reason: string
  rule: { name: string; pattern: string; weight: number; category: string; strict: boolean; rationale: string }
  validation_error?: string
  evidence_matched: number
  evidence_total: number
}

export interface ProxyRiskScoreSnapshot {
  id: number
  proxy_id: number
  profile_id: number
  provider: string
  resolved_ip: string
  score: number | null
  risk_level: string
  recommendation: string
  proxy_type?: string
  is_vpn: boolean
  is_tor: boolean
  is_datacenter: boolean
  is_blacklisted: boolean
  blacklist_sources?: string[]
  isp?: string
  country?: string
  latency_ms: number
  status: string
  error?: string
  features_json?: string
  raw_response_json?: string
  checked_at: ISODateString
  expires_at?: ISODateString | null
}

export interface ProxyRiskScoringProfile {
  id: number
  name: string
  provider: string
  engine?: string
  enabled: boolean
  priority: number
  scamalytics_host: string
  scamalytics_user: string
  scamalytics_key_configured?: boolean
  scamalytics_key_masked?: string
  timeout_seconds: number
  concurrency: number
  request_delay_ms: number
  cache_ttl_seconds: number
  max_checks_per_job: number
  daily_check_limit: number
  credit_reserve: number
  allow_force_refresh: boolean
  resolve_hostnames: boolean
  allow_private_targets: boolean
  docs_url: string
  tutorial_url: string
  daily_used_date?: string
  daily_used_count?: number
  credits_remaining?: number | null
  credits_used?: number | null
  credit_reset_at?: ISODateString | null
  last_quota_checked_at?: ISODateString | null
  last_error?: string
  created_at: ISODateString
  updated_at: ISODateString
}

export interface PromptLogRetention {
  retention_days: number
  running: boolean
  last_run_at?: string
  last_deleted_logs: number
  last_deleted_events: number
  last_deleted_sources: number
  last_duration_ms: number
  last_error?: string
}

export interface ProxyRiskScoringJobItem {
  seq: number
  proxy_id: number
  label: string
  status: 'success' | 'error' | 'skipped' | 'cached' | string
  error?: string
  snapshot?: ProxyRiskScoreSnapshot | null
  checked_at: ISODateString
}

export interface ProxyRiskScoringJob {
  job_id: string
  current?: string
  items: ProxyRiskScoringJobItem[]
  last_seq: number
  profile_id: number
  status: string
  total: number
  done: number
  success: number
  failed: number
  skipped: number
  cache_hits: number
  error?: string
  created_at: ISODateString
  updated_at: ISODateString
}

export interface PromptIntelligenceHistoryResponse {
  runs: PromptIntelligenceRun[]
  total: number
}

export interface PromptIntelligenceRun {
  started_at: string
  finished_at: string
  queries: string[]
  sources: Array<{ provider: string; title: string; url: string; description: string; updated_at: string }>
  candidates: PromptIntelligenceRunCandidate[]
  model_calls: number
  staged?: number
  added?: number
  errors: string[]
}

export interface ModelInfo {
  id: string
  enabled: boolean
  category: string
  source: string
  pro_only: boolean
  api_key_auth_available: boolean
  last_seen_at?: string
  updated_at?: string
}

export interface ModelsResponse {
  models: string[]
  // Antigravity 渠道账号模型并集/默认集
  antigravity_models?: string[]
  // Grok 渠道账号声明模型的并集;渠道选 grok 时模型下拉用这份
  grok_models?: string[]
  // Claude 渠道账号声明模型的并集;渠道选 claude 时模型下拉用这份
  claude_models?: string[]
  // Kiro 渠道账号模型目录的并集;渠道选 kiro 时模型下拉用这份
  kiro_models?: string[]
  // OpenCode 渠道账号模型目录的并集;渠道选 opencode 时模型下拉用这份
  opencode_models?: string[]
  items?: ModelInfo[]
  last_synced_at?: string
  source_url: string
  warning?: string
}

export interface ChannelModelRefreshResult {
  channel: 'codex' | 'claude' | 'grok' | 'antigravity' | 'kiro' | string
  groups?: number
  refreshed: number
  failed: number
  added: string[]
  error?: string
}

export interface RefreshAllModelsResponse {
  type: 'complete'
  message: string
  channels: ChannelModelRefreshResult[]
  added: string[]
  model_count: number
  duration_ms: number
}

export interface ModelSyncResponse {
  added: number
  updated: number
  unchanged: number
  skipped: string[]
  removed?: string[]
  models: string[]
  items: ModelInfo[]
  last_synced_at: string
  source_url: string
}

export interface CPAExportEntry {
  type: string
  email: string
  expired: string
  id_token: string
  account_id: string
  access_token: string
  last_refresh: string
  refresh_token: string
  /**
   * 代理三件套只在导出时勾选「包含代理配置」才出现。proxy_enabled 用可选布尔
   * 区分「文件没带这个字段」（老文件，按启用处理）与「源端显式禁用」。
   */
  proxy_url?: string
  proxy_label?: string
  proxy_enabled?: boolean
}

export interface UsageStats {
  total_requests: number
  total_tokens: number
  total_prompt_tokens: number
  total_completion_tokens: number
  total_input_tokens?: number
  total_cached_tokens: number
  total_cache_rate?: number
  total_account_billed: number
  total_user_billed: number
  avg_account_billed_per_request: number
  avg_user_billed_per_request: number
  today_requests: number
  today_tokens: number
  today_input_tokens?: number
  today_prompt_tokens?: number
  today_completion_tokens?: number
  today_cached_tokens?: number
  today_cache_rate?: number
  today_account_billed: number
  today_user_billed: number
  rpm: number
  tpm: number
  avg_duration_ms: number
  avg_first_token_ms?: number
  error_rate: number
  feature_stats: UsageFeatureStats
  model_stats: UsageModelStat[]
  endpoint_stats: UsageEndpointStat[]
  api_key_stats: UsageAPIKeyStat[]
}

export interface UsageModelStat {
  model: string
  requests: number
  tokens: number
  input_tokens: number
  output_tokens: number
  cached_tokens: number
  account_billed: number
  user_billed: number
  error_count: number
}

export interface UsageFeatureStats {
  stream_requests: number
  sync_requests: number
  fast_requests: number
  cache_hit_requests: number
  reasoning_requests: number
  image_requests: number
  retry_requests: number
  error_requests: number
}

export interface UsageEndpointStat {
  endpoint: string
  requests: number
  tokens: number
  error_count: number
  user_billed: number
}

export interface UsageAPIKeyStat {
  api_key_id: number
  label: string
  requests: number
  tokens: number
  error_count: number
  user_billed: number
}

// APIKeyTokenStat 是 /usage/api-keys 端点返回项，比 UsageAPIKeyStat 字段更细
// （分列 input/output/cached token），且不限条数。
export interface APIKeyTokenStat {
  api_key_id: number
  api_key_name: string
  api_key_masked: string
  label: string
  requests: number
  input_tokens: number
  output_tokens: number
  cached_tokens: number
  total_tokens: number
  error_count: number
  user_billed: number
}

// APIKeyAccountGroup 是上游账号分组的精简展示项（Token 用量明细用）。
export interface APIKeyAccountGroup {
  id: number
  name: string
  color: string
}

// APIKeyAccountStat 是 /usage/api-keys/:id/accounts 端点返回项：
// 某个下游 Key 在时间区间内按上游账号拆分的用量（账号"按 Key 分解"的转置）。
export interface APIKeyAccountStat {
  account_id: number
  account_name: string
  account_email: string
  account_deleted?: boolean
  groups?: APIKeyAccountGroup[]
  requests: number
  input_tokens: number
  output_tokens: number
  cached_tokens: number
  total_tokens: number
  error_count: number
  account_billed: number
  user_billed: number
}

export interface APIKeyAccountGroupUsage {
  id: number
  name: string
  color: string
  accounts: number
  requests: number
  total_tokens: number
  account_billed: number
  user_billed: number
}

export interface APIKeyAccountUsageSummary {
  accounts: number
  requests: number
  total_tokens: number
  account_billed: number
  user_billed: number
}

export interface APIKeyAccountUsageReconciliation {
  grouped_total: APIKeyAccountUsageSummary
  ungrouped: APIKeyAccountUsageSummary
  duplicate: APIKeyAccountUsageSummary
  unique_grouped_accounts: number
  multi_group_accounts: number
}

export interface APIKeyAccountStatsResponse {
  items: APIKeyAccountStat[]
  groups: APIKeyAccountGroupUsage[]
  summary: APIKeyAccountUsageSummary
  reconciliation?: APIKeyAccountUsageReconciliation
  /** Active accounts use current memberships; deleted accounts use their last retained membership. */
  membership_basis: 'current_and_deleted_last_membership'
}

export type UserBillingMode = 'token' | 'per_image' | 'per_video' | 'per_second'

export interface UsageLog {
  /** Generated video duration (seconds) on Grok video settlement rows. */
  video_seconds?: number
  user_billing_mode?: '' | UserBillingMode
  /** Unit price for unit billing modes (per image / video / second). */
  image_unit_price?: number
  /** Billed units: images, videos or seconds depending on user_billing_mode. */
  billed_image_count?: number
  request_id?: string
  upstream_request_id?: string
  upstream_proxy_id?: number
  upstream_proxy_name?: string
  /** X-Codex-Turn-State value the gateway injected on this attempt ("" = none). */
  injected_turn_state?: string
  /** X-Codex-Turn-State value observed from the upstream response ("" = none). */
  upstream_turn_state?: string
  id: number
  account_id: number
  // 上游渠道(codex/grok),写入时固化;历史行回填,可能为空
  channel?: string
  client_ip: string
  client_ip_location?: string
  client_user_agent: string
  upstream_user_agent: string
  user_agent_overridden: boolean
  turn_state_overridden?: boolean
  turn_state_rewrite_note?: string
  internal_reason: string
  parent_request_id: string
  endpoint: string
  model: string
  effective_model: string
  daybreak_program?: string
  /** 上游响应自报的模型名（未自报/历史行为空）。 */
  image_sent_model?: string
  image_reported_model?: string
  image_driver_model?: string
  imagegen_request_id?: string
  upstream_response_model?: string
  /** 三态：undefined/null=上游未自报无法比对；true/false=自报与实发是否一致。 */
  upstream_model_mismatch?: boolean | null
  prompt_tokens: number
  completion_tokens: number
  total_tokens: number
  status_code: number
  duration_ms: number
  input_tokens: number
  output_tokens: number
  reasoning_tokens: number
  first_token_ms: number
  ws_acquire_ms?: number
  upstream_connect_ms?: number
  upstream_sent_ms?: number
  upstream_header_ms?: number
  upstream_first_token_ms?: number
  requested_reasoning_effort?: string
  reasoning_effort: string
  inbound_endpoint: string
  upstream_endpoint: string
  stream: boolean
  compact: boolean
  has_compaction_history: boolean
  ultra?: boolean
  via_websocket?: boolean
  cached_tokens: number
  image_input_tokens?: number
  image_output_tokens?: number
  cached_image_input_tokens?: number
  image_input_cost?: number
  image_cache_read_cost?: number
  image_input_price_per_mtoken?: number
  cached_image_input_price_per_mtoken?: number
  cache_write_5m_tokens: number
  cache_write_1h_tokens: number
  service_tier: string
  requested_service_tier: string
  actual_service_tier: string
  billing_service_tier: string
  api_key_id: number
  api_key_name: string
  api_key_masked: string
  image_count: number
  image_width: number
  image_height: number
  image_bytes: number
  image_format: string
  image_size: string
  account_name: string
  account_email: string
  created_at: ISODateString
  account_billed: number
  user_billed: number
  input_cost: number
  output_cost: number
  cache_read_cost: number
  cache_write_5m_cost: number
  cache_write_1h_cost: number
  total_cost: number
  input_price_per_mtoken: number
  output_price_per_mtoken: number
  cache_read_price_per_mtoken: number
  cache_write_5m_price_per_mtoken: number
  cache_write_1h_price_per_mtoken: number
  rate_multiplier: number
  long_context?: boolean
  long_context_threshold?: number
  is_retry_attempt: boolean
  attempt_index: number
  upstream_error_kind: string
	error_message: string
	prompt_policy_incident_id?: string
}

export type UsageLogsResponse = ApiListResponse<'logs', UsageLog>

export interface UsageLogsPagedResponse {
  logs: UsageLog[]
  total: number
}

export interface OpsErrorSummary {
  total_errors: number
  status_4xx: number
  status_5xx: number
  unauthorized: number
  rate_limited: number
  canceled: number
  timeouts: number
  retry_attempts: number
  avg_duration_ms: number
}

export interface ChartTimelinePoint {
  bucket: string
  requests: number
  avg_latency: number
  avg_first_token_ms?: number
  input_tokens: number
  output_tokens: number
  reasoning_tokens: number
  cached_tokens: number
  errors_4xx: number
  errors_5xx: number
  user_billed?: number
  account_billed?: number
}

export interface ChartModelPoint {
  model: string
  requests: number
  tokens?: number
  error_count?: number
  user_billed?: number
  avg_first_token_ms?: number
}

export interface ChartAggregation {
  timeline: ChartTimelinePoint[]
  models: ChartModelPoint[]
}

export interface ModelPricingOverride {
  user_billing_mode?: UserBillingMode
  image_unit_price?: number
  /** Upstream cost per media unit (USD / image or USD / second) for Grok Imagine models. */
  media_unit_cost?: number
  image_input?: number
  cached_image_input?: number
  source?: string
  input?: number
  cached_input?: number
  cache_write_5m?: number
  cache_write_1h?: number
  output?: number
  input_priority?: number
  cached_input_priority?: number
  output_priority?: number
  input_long?: number
  cached_input_long?: number
  output_long?: number
  input_long_priority?: number
  cached_input_long_priority?: number
  output_long_priority?: number
  long_context_threshold_tokens?: number
}

export interface OfficialPricingSyncConfig {
	enabled: boolean
	interval_minutes: number
	include_openai: boolean
	include_grok: boolean
	include_claude: boolean
	last_attempt_at?: string
	last_success_at?: string
	last_error?: string
	last_warning?: string
}

export interface OfficialPricingSyncResult {
	fetched: number
	applied: number
	skipped: number
	missing?: string[]
	sources: string[]
	warnings?: string[]
	synced_at: string
	fallbacks?: Record<string, string>
	notices?: string[]
}

/**
 * 单条「该 Key × 某账号分组 / 某账号」的用量上限（issue #439）。
 * 0 或缺省表示该维度不限；超额后默认把该 scope 的账号从调度候选中剔除。
 */
export interface APIKeyScopeLimit {
  scope_type: 'group' | 'account'
  scope_id: number
  /** skip: 剔除该 scope 后继续用其它账号（默认）；reject: 直接 429。 */
  on_exhausted?: 'skip' | 'reject'
  cost_5h?: number
  cost_1d?: number
  cost_7d?: number
  cost_30d?: number
  token_5h?: number
  token_1d?: number
  token_7d?: number
  token_30d?: number
  requests_1d?: number
  /** 该 Key 在这条 scope 上的最大在途请求数（进程内软上限）。 */
  max_concurrency?: number
  /** 累计额度：不随时间回落，用完需手动重置。 */
  quota_cost?: number
  quota_tokens?: number
  quota_requests?: number
}

/** 某条 scope 限额在某窗口的当前用量（GET /api/admin/keys/:id/scope-usage）。 */
export interface APIKeyScopeUsageWindow {
  window: string
  requests: number
  tokens: number
  user_billed: number
  cost_limit?: number
  token_limit?: number
  request_limit?: number
  exhausted: boolean
}

export interface APIKeyScopeCumulativeUsage {
  used_cost: number
  used_tokens: number
  used_requests: number
  quota_cost?: number
  quota_tokens?: number
  quota_requests?: number
  reset_count: number
  last_reset_at?: string
  exhausted: boolean
}

/** 一条 scope 预算被判定耗尽的运行态统计（网关进程内，重启清零）。 */
export interface APIKeyScopeSkipStat {
  requests: number
  first_at: string
  last_at: string
  last_message: string
}

export interface APIKeyScopeUsageItem {
  scope_type: 'group' | 'account'
  scope_id: number
  scope_name: string
  scope_exists: boolean
  on_exhausted: 'skip' | 'reject'
  windows: APIKeyScopeUsageWindow[]
  cumulative?: APIKeyScopeCumulativeUsage
  skips?: APIKeyScopeSkipStat
}

/** 列表页用的 scope 预算概览（只给最紧的那个窗口）。 */
export interface APIKeyScopeSummaryItem {
  scope_type: 'group' | 'account'
  scope_id: number
  scope_name: string
  on_exhausted: 'skip' | 'reject'
  window: string
  metric: string
  ratio: number
  exhausted: boolean
  skip_requests?: number
}

export interface APIKeyModelRequestLimit {
  /** Stable backend-generated identity; omit when adding a rule. */
  id?: string
  model: string
  window: 'week'
  max_requests: number
  timezone: string
  /** ISO weekday: Monday = 1, Sunday = 7. */
  reset_weekday: number
  reset_time: string
}

export interface APIKeyModelRequestUsage {
  rule_id: string
  model: string
  window: 'week'
  limit: number
  used: number
  remaining: number
  window_start: ISODateString
  reset_at: ISODateString
  timezone: string
}

export interface APIKeyLimits {
  /** Allowed client IPs and CIDRs. Omit to preserve on PATCH, send [] to clear. */
  ip_allow?: string[]
  model_allow?: string[]
  model_deny?: string[]
  plan_allow?: string[]
  no_affinity_group_ids?: number[]
  rpm?: number
  rpd?: number
  max_concurrency?: number
  cost_limit_5h?: number
  cost_limit_7d?: number
  cost_limit_30d?: number
  /** 自然日(服务器本地时区)金额上限,零点清零;与滑动窗口语义不同(issue #460)。 */
  cost_limit_daily?: number
  token_limit_5h?: number
  token_limit_7d?: number
  token_limit_30d?: number
  token_limit_daily?: number
  disable_image_generation?: boolean
  /** 图片工具策略：""/"allow" 放行、"strip" 剥离后继续文本请求、"block" 命中即 403。 */
  image_generation_policy?: "allow" | "strip" | "block"
  /** /v1/chat/completions 端点策略："" 跟随全局设置、"allow" 显式允许、"block" 禁止（403）。 */
  chat_completions_policy?: "allow" | "block"
  upstream_channel?: UpstreamChannel
  /** 允许该 Key 使用 ChatGPT Live（/v1/live）。新建自动/Codex 渠道 Key 默认开启。 */
  allow_live?: boolean
  /** 外部调度模式（issue #831）：请求用 X-Codex2API-Account-ID 指定账号，网关不选号、不换号、不重试。 */
  external_scheduler?: boolean
  /** 分组 / 账号维度的用量预算（issue #439）。 */
  scope_limits?: APIKeyScopeLimit[]
  /** Fixed weekly request budgets shared by models matching each rule. */
  model_request_limits?: APIKeyModelRequestLimit[]
}

export interface APIKeyWindowUsage {
  requests?: number
  tokens?: number
  user_billed?: number
  cost_5h: number
  cost_7d: number
  cost_30d: number
  cost_today?: number
}

export interface APIKeyRow {
  id: number
  name: string
  key: string
  raw_key: string
  quota_limit: number
  quota_used: number
  total_used: number
  reset_count: number
  last_reset_at?: ISODateString | null
  expires_at?: ISODateString | null
  status?: 'active' | 'expired' | 'quota_exhausted' | 'disabled'
  enabled?: boolean
  allowed_group_ids?: number[]
  limits?: APIKeyLimits
  window_usage?: APIKeyWindowUsage
  last_used_at?: ISODateString | null
  created_at: ISODateString
}

export type APIKeysResponse = ApiListResponse<'keys', APIKeyRow>

export type PromptFilterScope = 'inherit' | 'local_only' | 'off'

export interface PromptFilterNewAPIBinding {
  api_key_id: number
  platform_code: string
  platform_name: string
  enabled: boolean
  require_signed_identity: boolean
  prompt_filter_scope: PromptFilterScope
  secret_configured: boolean
  secret_masked: string
  previous_secret_active: boolean
  previous_secret_expires_at?: ISODateString | null
  updated_at: ISODateString
  /** 仅在创建或轮换成功的响应中出现，列表和详情接口不会回显明文。 */
  secret?: string
}

export interface PromptFilterNewAPIBindingsResponse {
  bindings: PromptFilterNewAPIBinding[]
}

export interface CreatePromptFilterNewAPIBindingRequest {
  api_key_id: number
  platform_code: string
  platform_name: string
  enabled?: boolean
  require_signed_identity?: boolean
  prompt_filter_scope?: PromptFilterScope
}

export type UpdatePromptFilterNewAPIBindingRequest = Partial<
  Omit<CreatePromptFilterNewAPIBindingRequest, 'api_key_id'>
>

export interface CreateAPIKeyRequest {
  name: string
  key?: string
  quota_limit?: number
  quota?: number
  expires_at?: string
  expires_in_days?: number
  allowed_group_ids?: number[]
  limits?: APIKeyLimits
}

export interface UpdateAPIKeyRequest {
  name?: string
  quota_limit?: number | null
  quota?: number | null
  reset_quota?: boolean
  expires_at?: string | null
  expires_in_days?: number
  allowed_group_ids?: number[]
  limits?: APIKeyLimits
  enabled?: boolean
}

export interface ImageStudioQuota {
  image_pricing?: Record<string, { user_billing_mode: 'token' | 'per_image'; image_unit_price?: number }>
  quota_limit: number
  quota_used: number
  quota_remaining: number | null
  expires_at: ISODateString | null
  status: 'active' | 'expired' | 'quota_exhausted'
  refresh_after_seconds: number
}

export interface PublicAPIKeyUsageKey {
  name: string
  key: string
  quota_limit: number
  quota_used: number
  total_used: number
  reset_count: number
  last_reset_at?: ISODateString | null
  expires_at?: ISODateString | null
  limits: Omit<APIKeyLimits, 'ip_allow'>
  status: 'active' | 'expired' | 'quota_exhausted'
  created_at: ISODateString
}

export interface PublicAPIKeyUsageRange {
  name: 'today' | '7d' | '30d' | 'all' | string
  start?: ISODateString | null
  end: ISODateString
}

export interface PublicAPIKeyWindowUsage {
  requests: number
  tokens: number
  user_billed: number
  /** Actual cost exempted from the 30-day cost quota by an administrator. */
  cost_exempted?: number
  /** 窗口内最早一笔用量时间(无用量时缺省)。 */
  oldest_at?: ISODateString
  /** fixed=自然日或7天固定周期(reset_at 清零);sliding=滑动窗口(decay_at 开始回落)。 */
  window_kind: 'fixed' | 'sliding'
  reset_at?: ISODateString
  decay_at?: ISODateString
}

export interface PublicAPIKeyUsageWindows {
  today: PublicAPIKeyWindowUsage
  last_5h: PublicAPIKeyWindowUsage
  last_7d: PublicAPIKeyWindowUsage
  last_30d: PublicAPIKeyWindowUsage
}

export interface PublicAPIKeyUsageSummary {
  requests: number
  tokens: number
  input_tokens: number
  output_tokens: number
  cached_tokens: number
  error_count: number
  user_billed: number
  avg_duration_ms: number
  avg_first_token_ms: number
  rpm: number
  tpm: number
}

export interface PublicAPIKeyUsageBreakdown {
  name: string
  requests: number
  tokens: number
  input_tokens: number
  output_tokens: number
  cached_tokens: number
  error_count: number
  user_billed: number
}

export interface PublicAPIKeyUsageLog {
  user_billing_mode?: '' | UserBillingMode
  /** Unit price for unit billing modes (per image / video / second). */
  image_unit_price?: number
  /** Billed units: images, videos or seconds depending on user_billing_mode. */
  billed_image_count?: number
  id: number
  channel?: UpstreamChannel | ''
  client_ip: string
  client_user_agent: string
  endpoint: string
  model: string
  effective_model: string
  daybreak_program?: string
  status_code: number
  duration_ms: number
  first_token_ms: number
  input_tokens: number
  output_tokens: number
  reasoning_tokens: number
  reasoning_effort: string
  cached_tokens: number
  cache_write_5m_tokens?: number
  cache_write_1h_tokens?: number
  total_tokens: number
  user_billed: number
  input_cost: number
  output_cost: number
  cache_read_cost: number
  total_cost: number
  input_price_per_mtoken: number
  output_price_per_mtoken: number
  cache_read_price_per_mtoken: number
  rate_multiplier: number
  long_context: boolean
  service_tier: string
  stream: boolean
  compact: boolean
  has_compaction_history: boolean
  ultra?: boolean
  via_websocket: boolean
  upstream_error_kind: string
  created_at: ISODateString
}

/** Request-log filters for the public key usage page; they only narrow recent_logs. */
export interface PublicAPIKeyUsageLogFilter {
  model?: string
  endpoint?: string
  status?: '' | 'success' | 'error' | '4xx' | '5xx' | '429'
  stream?: '' | 'stream' | 'sync'
  channel?: '' | UpstreamChannel
}

export interface PublicAPIKeyUsageReport {
  summary: PublicAPIKeyUsageSummary
  windows: PublicAPIKeyUsageWindows
  models: PublicAPIKeyUsageBreakdown[]
  endpoints: PublicAPIKeyUsageBreakdown[]
  /** Requested models / inbound endpoints seen in the range (unaffected by log filters). */
  log_models?: string[]
  log_endpoints?: string[]
  recent_logs: PublicAPIKeyUsageLog[]
  recent_logs_total: number
  recent_logs_page: number
  recent_logs_page_size: number
}

export interface PublicAPIKeyUsageResponse {
  key: PublicAPIKeyUsageKey
  range: PublicAPIKeyUsageRange
  usage: PublicAPIKeyUsageReport
  model_request_usage?: APIKeyModelRequestUsage[]
}

export interface CreateAPIKeyResponse {
  id: number
  key: string
  name: string
  quota_limit: number
  quota_used: number
  expires_at?: ISODateString | null
  allowed_group_ids?: number[]
  limits?: APIKeyLimits
}

export interface ImagePromptTemplate {
  id: number
  name: string
  prompt: string
  model: string
  size: string
  quality: string
  output_format: string
  background: string
  style: string
  tags: string[]
  favorite: boolean
  usage_count: number
  last_used_at?: ISODateString
  created_at: ISODateString
  updated_at: ISODateString
}

export interface ImageAsset {
  id: number
  job_id: number
  template_id: number
  filename: string
  proxy_url?: string
  thumbnail_url?: string
  mime_type: string
  bytes: number
  width: number
  height: number
  model: string
  requested_size: string
  actual_size: string
  quality: string
  output_format: string
  revised_prompt: string
  created_at: ISODateString
  cache_b64_json?: string
}

export interface ImageGenerationJob {
  id: number
  status: 'queued' | 'running' | 'succeeded' | 'failed' | string
  prompt: string
  params_json: string
  api_key_id: number
  api_key_name: string
  api_key_masked: string
  error_message: string
  warning?: string
  duration_ms: number
  created_at: ISODateString
  started_at?: ISODateString
  completed_at?: ISODateString
  assets?: ImageAsset[]
}

export interface ImagePromptTemplatesResponse {
  templates: ImagePromptTemplate[]
}

/** A public GitHub repository the image studio pulls prompts from (issue #991). */
export interface ImagePromptSource {
  id: number
  owner: string
  repo: string
  ref: string
  path: string
  name: string
  url: string
  enabled: boolean
  syncing: boolean
  last_commit_sha: string
  last_status: '' | 'ok' | 'unchanged' | 'error'
  last_error: string
  last_warnings: string[]
  last_synced_at?: ISODateString
  item_count: number
  files_scanned: number
  files_matched: number
  created_at: ISODateString
  updated_at: ISODateString
}

export interface ImagePromptSourceItem {
  id: number
  source_id: number
  title: string
  prompt: string
  tags: string[]
  model: string
  file_path: string
  line: number
  source_url: string
  origin_url: string
  image_url: string
  created_at: ISODateString
}

export interface ImagePromptSourceSyncResult {
  status: 'ok' | 'unchanged'
  item_count: number
  duplicates: number
  warnings: string[]
}

export interface ImagePromptSourceItemsResponse {
  items: ImagePromptSourceItem[]
  total: number
  page: number
  page_size: number
}

export interface ImageJobResponse {
  job: ImageGenerationJob
}

export interface ImageJobsResponse {
  jobs: ImageGenerationJob[]
  total: number
}

export interface ImageAssetsResponse {
  assets: ImageAsset[]
  total: number
}

export interface ImagePromptTemplatePayload {
  name?: string
  prompt?: string
  model?: string
  size?: string
  quality?: string
  output_format?: string
  background?: string
  style?: string
  tags?: string[]
  favorite?: boolean
}

export interface CreateImageJobPayload {
  prompt: string
  model?: string
  size?: string
  quality?: string
  output_format?: string
  background?: string
  style?: string
  upscale?: string
  strict_size?: boolean
  upscale_fit?: 'pad' | 'cover'
  api_key_id?: number
  template_id?: number
  input_images?: string[]
}

export type ApiListResponse<K extends string, T> = {
  [P in K]: T[]
}

export interface OAuthURLResponse {
  auth_url: string
  session_id: string
}

// 公开账号自助门户:生成授权链接的响应。
export interface AccountPortalAuthURLResponse {
  auth_url: string
  session_id: string
}

// 公开账号自助门户:提交授权码的响应。
export interface AccountPortalSubmitResponse {
  message: string
}

export interface UpdateOAuthAccountRequest {
  session_id: string
  code: string
  state: string
  proxy_url?: string
}

export interface OAuthExchangeResponse {
  message: string
  id: number
  email: string
  plan_type: string
}

export interface ObservedInstructionsSample {
  model: string
  originator: string
  instructions: string
  length: number
  truncated: boolean
  observed_at: string
}

// Codex User-Agent 形态目录(设置页搭配选择)与出站身份预览。
export interface CodexUserAgentCatalogOption {
  value: string
  weight: number
}

export interface CodexUserAgentCatalogPlatform {
  os_name: string
  os_version: string
  arch: string
  weight: number
}

export interface CodexUserAgentCatalogVersionPair {
  cli_version: string
  app_version: string
  weight: number
}

export interface CodexUserAgentCatalogKind {
  kind: string
  client_name: string
  app_follows_cli: boolean
  default_app_name: string
  default_platform: CodexUserAgentCatalogPlatform
  default_terminal: string
  app_names: CodexUserAgentCatalogOption[] | null
  terminals: CodexUserAgentCatalogOption[] | null
  reference_terminals?: string[] | null
  platforms: CodexUserAgentCatalogPlatform[] | null
  reference_platforms?: CodexUserAgentCatalogPlatform[] | null
  version_pairs: CodexUserAgentCatalogVersionPair[] | null
}

export interface CodexUserAgentCatalog {
  kinds: CodexUserAgentCatalogKind[]
  default_pool_mix: Record<string, number>
}

export interface CodexUserAgentPersona {
  label?: string
  account_id?: number
  user_agent: string
  originator: string
  version: string
  app_version?: string
  target_platform?: string
  source?: string
  status?: string
}

export interface CodexClientVersionPair {
  app_version: string
  cli_version: string
  package_version?: string
  source: string
  artifact_url?: string
  artifact_id?: string
  verified_at?: number
}

export interface CodexClientVersionTarget {
  client_kind: string
  target_platform: string
  status: string
  error?: string
  checked_at: number
  pairs: CodexClientVersionPair[]
}

export interface CodexClientVersionSyncResult {
  fetched_version?: string
  synced_version?: string
  effective_version: string
  cli_version?: string
  source?: string
  status: string
  targets?: CodexClientVersionTarget[]
  updated: boolean
  error?: string
}

export interface CodexUserAgentPreview {
  mode: string
  kind?: string
  persona?: CodexUserAgentPersona
  samples?: CodexUserAgentPersona[]
  warnings?: string[]
  normalized: string
}

export interface ObservedInstructionsResponse {
  samples: ObservedInstructionsSample[]
}

// ClaudeGlobalConfig 是系统设置里的 ClaudeCode 全局配置(全体 Claude 账号默认遵守)。
export interface ClaudeGlobalConfig {
  fingerprint_mode: 'preserve' | 'force' | ''
  client_platform: 'any' | 'claude_code_cli_only'
  version_policy: 'passthrough' | 'fixed' | 'minimum'
  client_version: string
  default_timezone: string
  session_window_limit: number
  cli_version_sync_enabled: boolean
  cli_version_sync_interval_hours: number
  first_token_timeout_seconds: number
  stream_keepalive_enabled: boolean
  synced_cli_version?: string
  builtin_cli_version?: string
  effective_cli_version?: string
  allow_service_tier: boolean
  allow_inference_geo: boolean
  allow_speed: boolean
  allow_safety_identifier: boolean
  allowed_beta_headers: string[]
  max_output_tokens: number
  max_tool_count: number
  max_tool_schema_bytes: number
}


export interface ScheduledConnectionTestConfig {
  enabled: boolean
  model: string
  content: string
  weekday_times: string[]
  weekend_times: string[]
}
export interface ScheduledConnectionTestRecord {
  scheduled_at: string
  attempted_at?: string
  account_id: number
  model?: string
  status: 'success' | 'failed' | 'skipped' | 'unknown'
  success: boolean
  error?: string
  next_reset_5h_at?: string
}
export interface ScheduledConnectionTestResponse {
  config: ScheduledConnectionTestConfig
  timezone: string
  records: ScheduledConnectionTestRecord[]
}

export interface PromptRequestRecord {
  id: number
  created_at: string
  endpoint: string
  transport: 'http' | 'websocket'
  model: string
  api_key_name: string
  action: string
  status: number
}

export interface PromptRequestPage {
  records: PromptRequestRecord[]
  next_before: number
  inspection_enabled: boolean
  record_scope: PromptRecordScope
  /** Legacy status: true only when full recording is currently effective. */
  enabled: boolean
  retention_days: number
}

export interface PromptRequestConversation extends PromptRequestRecord {
  rounds: number
}

export interface PromptRequestKeyRecording {
  id: number
  name: string
  excluded: boolean
}

export const PROMPT_RECORD_SCOPES = ['events', 'snippets', 'full'] as const
export type PromptRecordScope = typeof PROMPT_RECORD_SCOPES[number]

export function normalizePromptRecordScope(value: unknown): PromptRecordScope {
  return value === 'snippets' || value === 'full' ? value : 'events'
}

export interface PromptRequestConversationPage {
  groups: PromptRequestConversation[]
  next_before: number
  inspection_enabled: boolean
  record_scope: PromptRecordScope
  /** Legacy status: true only when full recording is currently effective. */
  enabled: boolean
  retention_days: number
}

export interface PromptRequestRoundPage {
  rounds: PromptRequestRecord[]
  total: number
  next_before: number
}

export interface PromptRequestImage {
  index: number
  label: string
  source: 'embedded' | 'reference' | 'url'
  reference?: string
}

export interface PromptRequestChanges {
  previous_id: number
  repeated_items: number
  new_items: number
  historical_images: number
  entries: {
    kind: 'text' | 'context' | 'tool_result' | 'tool_call'
    label?: string
    text: string
    call_id?: string
    result_request_id?: number
  }[]
  image_indices: number[]
}

export interface PromptRequestResponse {
  status: 'completed' | 'interrupted' | 'failed'
  text: string
  tool_calls?: { call_id: string; name: string; arguments?: string }[]
  error?: string
  truncated?: boolean
}

export interface PromptRequestToolResult {
  call_id: string
  name?: string
  text: string
  from_request_id: number
  arguments?: string
  images?: PromptRequestImage[]
}

export interface PromptRequestResult {
  response?: PromptRequestResponse
  tool_results?: PromptRequestToolResult[]
}

export interface PromptRequestContextSection {
  kind: 'system_prompt' | 'developer_prompt' | 'agents_md' | 'available_skills' | 'loaded_skill' | 'attempted_skill'
  state: 'new' | 'inherited' | 'received'
  text?: string
  name?: string
  path?: string
  source?: string
  evidence?: string
  skills?: { name: string; path?: string }[]
  source_request_id?: number
}

export interface PromptRequestDetail extends PromptRequestRecord {
  text: string
  images: PromptRequestImage[]
  changes?: PromptRequestChanges
  result?: PromptRequestResult
  prompt_context?: { sections: PromptRequestContextSection[] }
  langfuse_trace_url?: string
}

export type PromptRequestTaskStatus = 'pending' | 'completed' | 'interrupted' | 'failed' | 'unobserved'
export type PromptRequestTaskSource = 'client' | 'gateway'

export interface PromptRequestTask {
  id: number
  started_at: string
  request_ids: number[]
  request_count?: number
  kind?: 'context_compaction' | 'context_resume'
  user_preview?: string
  user_text?: string
  user_text_truncated?: boolean
  user_request_id?: number
  user_images?: PromptRequestImage[]
  final_preview?: string
  final_preview_truncated?: boolean
  final_redacted?: boolean
  final_source?: PromptRequestTaskSource
  final_status?: PromptRequestTaskStatus
  duration_ms?: number
  timing_source?: 'client' | 'gateway_observed'
  status?: PromptRequestTaskStatus
}

export interface PromptRequestTaskInternalEvent extends PromptRequestTask {
  kind: 'context_compaction'
}

export interface PromptRequestTaskPage {
  tasks: PromptRequestTask[]
  internal_events?: PromptRequestTaskInternalEvent[]
  next_before: number
  total_requests: number
}

export interface PromptRequestTaskTool {
  name?: string
  call_id?: string
  arguments?: string
  result?: string
  status?: string
  from_request_id?: number
  images?: PromptRequestImage[]
}

export interface PromptRequestTaskSkillUsage {
  name: string
  path: string
  source: 'skill_helper_execution'
  source_request_id: number
  command: string
  evidence: string
}

export interface PromptRequestTaskStep {
  request_id: number
  created_at: string
  model: string
  endpoint: string
  kind?: 'context_compaction' | 'context_resume'
  action: string
  status: number
  commentary?: string
  response?: { status: string; text?: string; error?: string; truncated?: boolean; tool_only?: boolean }
  tools: PromptRequestTaskTool[]
  delegations?: { text: string; source_thread_id: string }[]
  skills?: { name: string; path?: string; source: string; source_request_id: number }[]
  skill_usage?: PromptRequestTaskSkillUsage[]
}

export interface PromptRequestTaskDetail extends PromptRequestTask {
  user?: { text: string; request_id?: number; images?: PromptRequestImage[]; source?: PromptRequestTaskSource }
  steps: PromptRequestTaskStep[]
  steps_truncated?: boolean
  client_steps?: { name: string; kind: string; status: string; at?: string }[]
  client_steps_truncated?: boolean
  skills: PromptRequestContextSection[]
  final?: { text: string; status: PromptRequestTaskStatus; source: PromptRequestTaskSource; truncated?: boolean; redacted?: boolean }
}
