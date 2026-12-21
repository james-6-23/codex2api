import { astraFixedEfforts, isAstra63 } from '../lib/astra'
import type { ChangeEvent, FocusEvent, KeyboardEvent as ReactKeyboardEvent, ReactNode } from 'react'
import { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { api, resetAdminAuthState, setAdminKey } from '../api'
import { formatBeijingTime } from '../utils/time'
import DisplayTimezoneSelect from '../components/DisplayTimezoneSelect'
import PageHeader from '../components/PageHeader'
import CodexClientVersionsPanel from '../components/CodexClientVersionsPanel'
import CodexPlanModelAllowlists from '../components/CodexPlanModelAllowlists'
import BackgroundQuietHoursEditor from '../components/BackgroundQuietHoursEditor'
import UpstreamHeadersEditor from '../components/UpstreamHeadersEditor'
import { prepareUpstreamHeaders, type HeaderRow } from '../lib/upstreamHeaders'
import IPGeoDatabasePanel from '../components/IPGeoDatabasePanel'
import SettingsQuickSearch, { type SettingsQuickJumpEntry } from '../components/SettingsQuickSearch'
import StateShell from '../components/StateShell'
import { useDataLoader } from '../hooks/useDataLoader'
import { useToast } from '../hooks/useToast'
import type { AntigravityOAuthClientSetting, AntigravitySettingsResponse, ChannelTestSettings, CodexClientVersionSyncResult, CodexClientVersionTarget, CodexUserAgentCatalog, CodexUserAgentPreview, HealthResponse, KiroSettings, ModelInfo, SiteBranding, SystemSettings, UpstreamChannel } from '../types'
import { ANTIGRAVITY_DEFAULT_MODELS, isAntigravityDisabledModel } from '../lib/antigravityModels'
import { countPayloadRules, PAYLOAD_RULE_GROUPS } from './PayloadRules'
import { getErrorMessage } from '../utils/error'
import { DEFAULT_CLAUDE_MODEL_MAP } from '../lib/modelMapping'
import {
  CLAUDE_TIMEZONE_CUSTOM,
  CLAUDE_TIMEZONE_OPTIONS,
  claudeTimezoneLabel,
  findClaudeTimezoneOption,
} from '../lib/claudeAccountOptions'
import { buildWritableSettingsPayload } from '../lib/settingsPayload'
import { resolveByteLimitCommit } from '../lib/byteLimitCommit'
import {
  mergeConfirmedSettingsValues,
  mergeConfirmedSettingsWithVersions,
  resolveAutoSaveRollbackValues,
} from '../lib/settingsAutoSave'
import {
  buildContinuousRetryCatchAllPatch,
  buildContinuousRetryEnabledPatch,
  createContinuousRetrySaveQueue,
  parseContinuousRetryErrorCodes,
  parseContinuousRetryMaxDurationSeconds,
  parseContinuousRetryStatusCodes,
} from '../lib/continuousRetrySettings'
import {
  MIB,
  buildResponseCacheBudgetPatch,
  bytesToMiB,
  mergeResponseCacheGeneration,
  mibToBytes,
  validateResponseCacheBudget,
  type ResponseCacheBudgetMiB,
  type ResponseCacheBudgetValidationError,
} from '../lib/responseCacheMetrics'
import {
  DEFAULT_OUTPUT_GUARD_SETTINGS,
  KIB,
  OUTPUT_GUARD_KEYS,
  bytesToKiB,
  kibToBytes,
  omitOutputGuardFields,
  preserveConfirmedGuardFields,
  preserveOutputGuardFields,
  validateOutputGuardHierarchy,
  validateOutputGuardRanges,
} from '../lib/outputGuardSettings'
import { isBrandingVideo, sanitizeBrandingImage, sanitizeBrandingLogo, useBranding } from '../branding'
import { Card, CardContent } from '@/components/ui/card'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DraftNumberInput } from '@/components/ui/draft-number-input'
import { Input } from '@/components/ui/input'
import { Select } from '@/components/ui/select'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { cn } from '@/lib/utils'

import { Switch } from '@/components/ui/switch'
import {
  Sheet,
  SheetBody,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import {
  Activity,
  ArrowRight,
  ArrowUp,
  ArrowUpRight,
  Braces,
  Brain,
  Check,
  ChevronDown,
  ChevronRight,
  CircleAlert,
  CircleHelp,
  Cloud,
  Copy,
  Database,
  ExternalLink,
  Eye,
  Fingerprint,
  Gauge,
  Globe,
  Image as ImageIcon,
  Layers,
  Link2,
  Loader2,
  Lock,
  Palette,
  Plus,
  RefreshCw,
  RotateCcw,
  Save,
  Search,
  Server,
  Shield,
  ShieldAlert,
  SlidersHorizontal,
  Terminal,
  Trash2,
  Timer,
  Upload,
  Users,
  Shuffle,
  Wifi,
  Wrench,
  X,
} from 'lucide-react'
import { AnimatePresence, motion, useReducedMotion } from 'framer-motion'
import { Link, useLocation, useNavigate, useSearchParams } from 'react-router-dom'
import ChannelLogo from '../components/ChannelLogo'
import ChannelScopeBadges, { ALL_UPSTREAM_CHANNELS } from '../components/ChannelScopeBadges'
import { useVisibleChannels } from '../visibleChannels'
import { ALL_VISIBLE_CHANNEL_OPTIONS, FALLBACK_VISIBLE_CHANNEL, toggleVisibleChannel } from '../lib/visibleChannels'

type ModelPanelKey = 'registry' | 'anthropic' | 'codex' | 'reasoning'
const MODEL_PANEL_FIELDS = {
  anthropic: 'model_mapping',
  codex: 'codex_model_mapping',
  reasoning: 'reasoning_effort_models',
} as const satisfies Partial<Record<ModelPanelKey, keyof SystemSettings>>
const MODEL_REGISTRY_PREVIEW_LIMIT = 6
const MODEL_RULE_PREVIEW_LIMIT = 3

type ModelMappingEntry = [string, string]
const EMPTY_MODEL_MAPPING_ENTRIES: ModelMappingEntry[] = []
type ReasoningEffortModelEntry = {
  model: string
  effort: string
}
type AutoSaveStatus = 'idle' | 'saving' | 'saved' | 'error'
type CodexUserAgentConfig = {
  raw_user_agent?: string
  client_name?: string
  client_version?: string
  os_name?: string
  os_version?: string
  arch?: string
  terminal?: string
  client_kind?: string
  app_name?: string
  app_version?: string
  mode?: string
  pool_mix?: Record<string, number>
}
type CodexUAKind = 'codex-tui' | 'codex-desktop' | 'codex-vscode' | 'codex-exec' | 'custom'
const CODEX_UA_KINDS: CodexUAKind[] = ['codex-tui', 'codex-desktop', 'codex-vscode', 'codex-exec', 'custom']
const CODEX_UA_POOL_KINDS: CodexUAKind[] = ['codex-desktop', 'codex-vscode', 'codex-tui', 'codex-exec']
const CODEX_CLIENT_SYNC_SOURCES = [
  { key: 'cli', label: 'Codex CLI' },
  { key: 'desktop_mac', label: 'Desktop macOS' },
  { key: 'desktop_windows', label: 'Desktop Windows' },
  { key: 'vscode', label: 'VS Code' },
] as const
type CodexClientSyncSource = (typeof CODEX_CLIENT_SYNC_SOURCES)[number]['key']

// 设置接口只返回最后一次成功的配对；本次同步失败的目标把状态与错误叠加上去，面板才能显示失败原因。
function overlayCodexClientSyncFailures(targets: CodexClientVersionTarget[], result: Record<CodexClientSyncSource, CodexClientVersionSyncResult>): CodexClientVersionTarget[] {
  const failures = new Map<string, CodexClientVersionTarget>()
  for (const source of CODEX_CLIENT_SYNC_SOURCES) {
    for (const target of result[source.key].targets ?? []) {
      if (target.error) failures.set(`${target.client_kind}/${target.target_platform}`, target)
    }
  }
  return targets.map((target) => {
    const failure = failures.get(`${target.client_kind}/${target.target_platform}`)
    return failure ? { ...target, status: failure.status, error: failure.error } : target
  })
}
const CODEX_UA_FALLBACK_POOL_MIX: Record<string, number> = { 'codex-desktop': 50, 'codex-vscode': 30, 'codex-tui': 20 }
const CODEX_UA_STRING_KEYS = ['raw_user_agent', 'client_name', 'client_version', 'os_name', 'os_version', 'arch', 'terminal', 'client_kind', 'app_name', 'app_version', 'mode'] as const
// 与后端 inferCodexClientKind 同规则:未指定形态的旧配置按客户端名推断。
const inferCodexUAKind = (clientName?: string): CodexUAKind => {
  const name = (clientName ?? '').trim().toLowerCase()
  if (!name || name === 'codex-tui') return 'codex-tui'
  if (name === 'codex desktop') return 'codex-desktop'
  if (name === 'codex_vscode') return 'codex-vscode'
  if (name === 'codex_exec') return 'codex-exec'
  return 'custom'
}

const EMPTY_REASONING_EFFORT_MODEL_ENTRIES: ReasoningEffortModelEntry[] = []
const REASONING_EFFORT_OPTIONS = ['none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'ultra', 'max'].map((effort) => ({
  label: effort,
  value: effort,
}))
const reasoningOptionsForModel = (model: string) => isAstra63(model)
  ? REASONING_EFFORT_OPTIONS.filter(({ value }) => astraFixedEfforts.includes(value))
  : REASONING_EFFORT_OPTIONS
const AUTO_SAVE_STATUS_RESET_MS = 1800
const AUTO_SAVE_TOAST_MS = 2000
const DEFAULT_RESPONSE_CACHE_TOTAL_BYTES = 64 * MIB
const DEFAULT_RESPONSE_CACHE_ENTRY_BYTES = 8 * MIB
const DEFAULT_RESPONSE_CACHE_RECONSTRUCT_BYTES = 64 * MIB
const DEFAULT_MODELS_LIST_READ_MAX_BYTES = 8 * MIB
const RESPONSE_CACHE_BUDGET_KEYS = [
  'response_cache_local_max_bytes',
  'response_cache_local_max_entry_bytes',
  'response_cache_reconstruct_max_bytes',
  'response_cache_write_policy',
] as const satisfies ReadonlyArray<keyof SystemSettings>
const DEFAULT_CODEX_UA_CONFIG: Required<CodexUserAgentConfig> = {
  raw_user_agent: '',
  client_name: 'codex-tui',
  client_version: '0.160.0',
  os_name: 'Mac OS',
  os_version: '15.5.0',
  arch: 'arm64',
  terminal: 'xterm-256color',
  client_kind: '',
  app_name: '',
  app_version: '',
  mode: '',
  pool_mix: {},
}

type SettingsTabKey = 'codex' | 'claude' | 'antigravity' | 'grok' | 'kiro' | 'opencode' | 'appearance' | 'general'
// 设置项适用渠道（按后端消费点核对）：
//   CODEX_ONLY   仅 Codex（Responses/WS、生图存储、Tier 计费、模型清单）
//   CODEX_CLAUDE 依赖 5h/7d 用量窗口的逻辑，Codex 与 Claude 都会写该窗口
//   STREAMING    经 handleStreamResponse 的 Chat 流式路径（Claude 原生 Messages 不经过）
//   RELAY        中转/API Key 型账号（Grok 强制走 OAuth 策略，不在其中）
const CHANNELS_CODEX_ONLY: readonly UpstreamChannel[] = ['codex']
const CHANNELS_CODEX_CLAUDE: readonly UpstreamChannel[] = ['codex', 'claude']
const CHANNELS_STREAMING: readonly UpstreamChannel[] = ['codex', 'grok', 'antigravity']
const CHANNELS_RELAY: readonly UpstreamChannel[] = ['codex', 'antigravity']
const SETTINGS_TAB_KEYS: readonly SettingsTabKey[] = ['codex', 'claude', 'antigravity', 'grok', 'kiro', 'opencode', 'appearance', 'general']
const DEFAULT_SETTINGS_TAB: SettingsTabKey = 'codex'
const HIDDEN_IMAGE_DRIVER_MODELS = new Set(['gpt-5.3-codex-spark', 'codex-auto-review', 'gpt-reserve'])
const isSettingsTabKey = (value: string | null): value is SettingsTabKey =>
  value !== null && (SETTINGS_TAB_KEYS as readonly string[]).includes(value)
// 旧版单页锚点 → Tab 映射，保证外部深链不失效。
const LEGACY_SECTION_TABS: Record<string, SettingsTabKey> = {
  'settings-overview': 'general',
  'settings-traffic': 'general',
  'settings-headers': 'general',
  'settings-runtime': 'general',
  'settings-storage': 'general',
  'settings-security': 'general',
  'settings-reference': 'general',
  'settings-models': 'codex',
  'settings-codex-quota': 'codex',
  'settings-codex-transport': 'codex',
  'settings-codex-client': 'codex',
  'settings-codex-images': 'codex',
  'settings-grok': 'grok',
  'settings-claude': 'claude',
  'settings-antigravity': 'antigravity',
  'settings-kiro': 'kiro',
  'settings-opencode': 'opencode',
  'settings-appearance': 'appearance',
}
// 每个 Tab 内的分区目录：多于一个分区的 Tab 渲染侧边目录并按滚动位置高亮。
// icon 与对应 SettingsSection 的图标保持一致，目录项和分区标题才能互相对上。
const SETTINGS_TAB_SECTION_INDEX: Record<SettingsTabKey, ReadonlyArray<{ id: string; labelKey: string; icon: ReactNode }>> = {
  codex: [
    { id: 'settings-codex-quota', labelKey: 'settings.nav.codexQuota', icon: <Gauge /> },
    { id: 'settings-codex-transport', labelKey: 'settings.nav.codexTransport', icon: <Wifi /> },
    { id: 'settings-codex-client', labelKey: 'settings.nav.codexClient', icon: <Terminal /> },
    { id: 'settings-codex-images', labelKey: 'settings.nav.codexImages', icon: <ImageIcon /> },
    { id: 'settings-models', labelKey: 'settings.nav.models', icon: <Layers /> },
  ],
  claude: [{ id: 'settings-claude', labelKey: 'settings.nav.claude', icon: <ChannelLogo channel="claude" size={16} /> }],
  antigravity: [{ id: 'settings-antigravity', labelKey: 'settings.nav.antigravity', icon: <ChannelLogo channel="antigravity" size={16} /> }],
  grok: [{ id: 'settings-grok', labelKey: 'settings.nav.grok', icon: <ChannelLogo channel="grok" size={16} /> }],
  kiro: [{ id: 'settings-kiro', labelKey: 'settings.nav.kiro', icon: <ChannelLogo channel="kiro" size={16} /> }],
  opencode: [{ id: 'settings-opencode', labelKey: 'settings.nav.opencode', icon: <ChannelLogo channel="opencode" size={16} /> }],
  appearance: [{ id: 'settings-appearance', labelKey: 'settings.nav.appearance', icon: <Palette /> }],
  general: [
    { id: 'settings-overview', labelKey: 'settings.nav.overview', icon: <Activity /> },
    { id: 'settings-traffic', labelKey: 'settings.nav.traffic', icon: <Gauge /> },
    { id: 'settings-headers', labelKey: 'settings.headers.title', icon: <ArrowUpRight /> },
    { id: 'settings-runtime', labelKey: 'settings.nav.runtime', icon: <Wrench /> },
    { id: 'settings-storage', labelKey: 'settings.nav.storage', icon: <ImageIcon /> },
    { id: 'settings-security', labelKey: 'settings.nav.security', icon: <Shield /> },
    { id: 'settings-reference', labelKey: 'settings.nav.reference', icon: <Link2 /> },
  ],
}
// 分区滚动高亮的判定线：分区顶部越过视口该高度即视为当前分区（要盖过粘性 Tab 栏）。
const SETTINGS_SECTION_SPY_OFFSET_PX = 140
// 手动保存字段的脏检查里跳过的键：生成号是服务端只读，自定义 Prompt 规则由规则页单独保存。
const SETTINGS_DIRTY_IGNORED_KEYS: ReadonlySet<string> = new Set(['response_cache_config_generation', 'output_guard_config_generation', 'prompt_filter_custom_patterns', 'codex_images_default_main_model', 'codex_egress'])

const APPEARANCE_DIRTY_KEYS: ReadonlySet<string> = new Set([
  'site_name',
  'site_logo',
  'background_image',
  'background_opacity',
  'background_blur',
  'background_glass_opacity',
  'background_glass_blur',
])

function resolveDirtyTab(key: string): SettingsTabKey {
  if (APPEARANCE_DIRTY_KEYS.has(key)) return 'appearance'
  if (key.startsWith('grok_')) return 'grok'
  if (
    key.startsWith('codex_') ||
    key.startsWith('background_refresh_') ||
    key.startsWith('background_quiet_') ||
    key.startsWith('usage_probe_') ||
    key.startsWith('recovery_probe_') ||
    key.startsWith('test_') ||
    key.startsWith('auto_reset_credits_') ||
    key.startsWith('auto_activate_5h_') ||
    key.startsWith('global_auto_pause_') ||
    key.startsWith('response_cache_') ||
    key.startsWith('persistent_') ||
    key === 'background_responses_enabled' ||
    key === 'response_binding_ttl_hours' ||
    key.startsWith('overflow_auto_compact_') ||
    key.startsWith('compact_via_responses_') ||
    key.startsWith('utls_shutdown_') ||
    key === 'lazy_mode' ||
    key === 'model_mapping' ||
    key === 'reasoning_effort_models'
  ) {
    return 'codex'
  }
  return 'general'
}

// 以 KiB/MiB 展示、blur 自动保存的字节上限字段：展示值是四舍五入后的整数，
// blur 提交必须回到持久化的原始字节值判断，否则未编辑的字段也会被舍入改写。
type ByteLimitField =
  | 'output_guard_max_tool_argument_bytes'
  | 'output_guard_max_channel_bytes'
  | 'output_guard_max_request_bytes'
  | 'models_list_read_max_bytes'

const getDefaultModelMappingEntries = (): ModelMappingEntry[] =>
  Object.entries(DEFAULT_CLAUDE_MODEL_MAP) as ModelMappingEntry[]

const parseModelMappingEntries = (value: string, fallbackEntries: ModelMappingEntry[] = []): ModelMappingEntry[] => {
  try {
    const parsed = JSON.parse(value || '{}')
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      return fallbackEntries
    }

    const entries = Object.entries(parsed).map(([key, model]) => [
      key,
      typeof model === 'string' ? model : String(model ?? ''),
    ]) as ModelMappingEntry[]

    // 如果数据库中为空，按调用方提供的默认值填充
    return entries.length > 0 ? entries : fallbackEntries
  } catch {
    return fallbackEntries
  }
}

const serializeModelMappingEntries = (entries: ModelMappingEntry[]) => {
  const obj: Record<string, string> = {}
  for (const [key, model] of entries) {
    const trimmedKey = key.trim()
    const trimmedModel = model.trim()
    if (trimmedKey && trimmedModel) obj[trimmedKey] = trimmedModel
  }
  return JSON.stringify(obj)
}

const normalizeReasoningEffortValue = (effort: string) => {
  const value = effort.trim().toLowerCase()
  // max 仅 gpt-5.6+ 上游支持,后端会按模型钳位,前端保留原值让用户可配
  return ['none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'ultra', 'max'].includes(value) ? value : 'xhigh'
}

const normalizeBillingTierPolicyValue = (value?: string | null): 'actual' | 'requested' =>
  value === 'requested' ? 'requested' : 'actual'

const getSettingsPatchValues = (settings: SystemSettings, keys: Array<keyof SystemSettings>): Partial<SystemSettings> => {
  const patch: Record<string, unknown> = {}
  for (const key of keys) {
    patch[key] = settings[key]
  }
  return patch as Partial<SystemSettings>
}

// 脏检查用的宽松相等：null/undefined 同义，数组与对象按 JSON 结构比较。
const settingsValueEquals = (a: unknown, b: unknown) => {
  if (a === b) return true
  if (a == null && b == null) return true
  if (a == null || b == null) return false
  if (typeof a === 'object' || typeof b === 'object') return JSON.stringify(a) === JSON.stringify(b)
  return false
}
const normalizeResponseCacheSettings = (settings: SystemSettings): SystemSettings => ({
  ...settings,
  response_cache_local_max_bytes: Number.isFinite(settings.response_cache_local_max_bytes)
    ? settings.response_cache_local_max_bytes
    : DEFAULT_RESPONSE_CACHE_TOTAL_BYTES,
  response_cache_local_max_entry_bytes: Number.isFinite(settings.response_cache_local_max_entry_bytes)
    ? settings.response_cache_local_max_entry_bytes
    : DEFAULT_RESPONSE_CACHE_ENTRY_BYTES,
  response_cache_reconstruct_max_bytes: Number.isFinite(settings.response_cache_reconstruct_max_bytes)
    ? settings.response_cache_reconstruct_max_bytes
    : DEFAULT_RESPONSE_CACHE_RECONSTRUCT_BYTES,
  response_cache_write_policy: settings.response_cache_write_policy === 'on_demand' ? 'on_demand' : 'always',
  response_cache_config_generation: Number.isFinite(settings.response_cache_config_generation)
    ? settings.response_cache_config_generation
    : 0,
})

const responseCacheBudgetFromSettings = (settings: SystemSettings): ResponseCacheBudgetMiB => ({
  totalMiB: bytesToMiB(settings.response_cache_local_max_bytes),
  entryMiB: bytesToMiB(settings.response_cache_local_max_entry_bytes),
  reconstructMiB: bytesToMiB(settings.response_cache_reconstruct_max_bytes),
})

const isResponseCacheBudgetKey = (key: keyof SystemSettings) =>
  RESPONSE_CACHE_BUDGET_KEYS.some((candidate) => candidate === key)

const responseCacheBudgetFieldPatch = (
  field: keyof ResponseCacheBudgetMiB,
  value: number,
): Partial<SystemSettings> => {
  switch (field) {
    case 'totalMiB':
      return { response_cache_local_max_bytes: mibToBytes(value) }
    case 'entryMiB':
      return { response_cache_local_max_entry_bytes: mibToBytes(value) }
    case 'reconstructMiB':
      return { response_cache_reconstruct_max_bytes: mibToBytes(value) }
  }
}

const parseReasoningEffortModelEntries = (value: string): ReasoningEffortModelEntry[] => {
  try {
    const parsed = JSON.parse(value || '[]')
    if (!Array.isArray(parsed)) return EMPTY_REASONING_EFFORT_MODEL_ENTRIES
    return parsed
      .map((entry) => ({
        model: typeof entry?.model === 'string' ? entry.model : '',
        effort: normalizeReasoningEffortValue(typeof entry?.effort === 'string' ? entry.effort : 'xhigh'),
      }))
      .filter((entry) => entry.model.trim())
  } catch {
    return EMPTY_REASONING_EFFORT_MODEL_ENTRIES
  }
}

const serializeReasoningEffortModelEntries = (entries: ReasoningEffortModelEntry[]) => {
  const seen = new Set<string>()
  const normalized: ReasoningEffortModelEntry[] = []
  for (const entry of entries) {
    const model = entry.model.trim()
    const effort = normalizeReasoningEffortValue(entry.effort)
    if (!model) continue
    const key = `${model.toLowerCase()}(${effort})`
    if (seen.has(key)) continue
    seen.add(key)
    normalized.push({ model, effort })
  }
  return JSON.stringify(normalized)
}

const reasoningEffortAlias = (entry: ReasoningEffortModelEntry) => {
  const model = entry.model.trim()
  const effort = normalizeReasoningEffortValue(entry.effort)
  return model ? `${model}(${effort})` : ''
}

const parseCodexUserAgentConfig = (value?: string): CodexUserAgentConfig => {
  try {
    const parsed = JSON.parse(value || '{}')
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {}
    const poolMix: Record<string, number> = {}
    if (parsed.pool_mix && typeof parsed.pool_mix === 'object' && !Array.isArray(parsed.pool_mix)) {
      for (const [kind, weight] of Object.entries(parsed.pool_mix as Record<string, unknown>)) {
        if (typeof weight === 'number' && Number.isFinite(weight)) poolMix[kind] = weight
      }
    }
    return {
      raw_user_agent: typeof parsed.raw_user_agent === 'string' ? parsed.raw_user_agent : '',
      client_name: typeof parsed.client_name === 'string' ? parsed.client_name : '',
      client_version: typeof parsed.client_version === 'string' ? parsed.client_version : '',
      os_name: typeof parsed.os_name === 'string' ? parsed.os_name : '',
      os_version: typeof parsed.os_version === 'string' ? parsed.os_version : '',
      arch: typeof parsed.arch === 'string' ? parsed.arch : '',
      terminal: typeof parsed.terminal === 'string' ? parsed.terminal : '',
      client_kind: typeof parsed.client_kind === 'string' ? parsed.client_kind : '',
      app_name: typeof parsed.app_name === 'string' ? parsed.app_name : '',
      app_version: typeof parsed.app_version === 'string' ? parsed.app_version : '',
      mode: typeof parsed.mode === 'string' ? parsed.mode : '',
      pool_mix: poolMix,
    }
  } catch {
    return {}
  }
}

const serializeCodexUserAgentConfig = (config: CodexUserAgentConfig) => {
  const normalized: CodexUserAgentConfig = {}
  for (const key of CODEX_UA_STRING_KEYS) {
    const value = (config[key] ?? '').trim()
    if (value) normalized[key] = key === 'client_version' ? normalizeVersionText(value) : value
  }
  const poolMix: Record<string, number> = {}
  for (const [kind, weight] of Object.entries(config.pool_mix ?? {})) {
    if (Number.isFinite(weight) && weight >= 0) poolMix[kind] = Math.floor(weight)
  }
  if (Object.keys(poolMix).length > 0) normalized.pool_mix = poolMix
  return JSON.stringify(normalized)
}

const normalizeVersionText = (version?: string) => (version ?? '').trim().replace(/^v/i, '')

// 模型映射编辑器组件
function ModelMappingEditor({
  value,
  onChange,
  fallbackEntries = EMPTY_MODEL_MAPPING_ENTRIES,
  sourceOptions,
  targetOptions,
  sourceLabel,
  targetLabel,
  sourcePlaceholder,
  targetPlaceholder,
}: {
  value: string
  onChange: (v: string) => void
  fallbackEntries?: ModelMappingEntry[]
  sourceOptions?: Array<{ label: string; value: string }>
  targetOptions?: Array<{ label: string; value: string }>
  sourceLabel: string
  targetLabel: string
  sourcePlaceholder: string
  targetPlaceholder: string
}) {
  const { t } = useTranslation()
  const [mappings, setMappings] = useState<ModelMappingEntry[]>(() => parseModelMappingEntries(value, fallbackEntries))
  const lastEmittedValueRef = useRef<string | null>(null)
  const sourceListId = useId()
  const targetListId = useId()
  const sourceSuggestions = useMemo(() => {
    if (!sourceOptions) return []
    const byValue = new Map(sourceOptions.map((option) => [option.value, option]))
    for (const [source] of mappings) {
      const value = source.trim()
      if (value && !byValue.has(value)) {
        byValue.set(value, { label: value, value })
      }
    }
    return [...byValue.values()]
  }, [mappings, sourceOptions])
  const targetSuggestions = useMemo(() => {
    if (!targetOptions) return []
    const byValue = new Map(targetOptions.map((option) => [option.value, option]))
    for (const [, target] of mappings) {
      const value = target.trim()
      if (value && !byValue.has(value)) {
        byValue.set(value, { label: value, value })
      }
    }
    return [...byValue.values()]
  }, [mappings, targetOptions])

  useEffect(() => {
    if (value === lastEmittedValueRef.current) return
    setMappings(parseModelMappingEntries(value, fallbackEntries))
  }, [fallbackEntries, value])

  const updateMappings = (entries: ModelMappingEntry[]) => {
    setMappings(entries)
    const serialized = serializeModelMappingEntries(entries)
    lastEmittedValueRef.current = serialized
    onChange(serialized)
  }

  const handleChange = (index: number, field: 0 | 1, val: string) => {
    const next = [...mappings]
    next[index] = [...next[index]] as ModelMappingEntry
    next[index][field] = val
    updateMappings(next)
  }

  const handleRemove = (index: number) => {
    const next = mappings.filter((_, i) => i !== index)
    updateMappings(next)
  }

  const listRef = useRef<HTMLDivElement>(null)
  const focusLastRowRef = useRef(false)
  const handleAdd = () => {
    const defaultSource = sourceOptions && targetOptions
      ? sourceOptions[1]?.value ?? sourceOptions[0]?.value ?? ''
      : sourceOptions?.[0]?.value ?? ''
    focusLastRowRef.current = true
    updateMappings([...mappings, [defaultSource, targetOptions?.[0]?.value ?? '']])
  }

  useEffect(() => {
    if (!focusLastRowRef.current) return
    focusLastRowRef.current = false
    const input = listRef.current?.querySelector<HTMLInputElement>('[data-mapping-row]:last-child input')
    input?.focus()
    input?.select()
    input?.scrollIntoView({ block: 'nearest' })
  }, [mappings.length])

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3">
      {mappings.length > 0 ? (
        <div className="hidden shrink-0 grid-cols-[minmax(0,1fr)_1rem_minmax(0,1fr)_2rem] gap-1.5 px-1 text-xs font-semibold text-muted-foreground sm:grid">
          <span>{sourceLabel}</span>
          <span />
          <span>{targetLabel}</span>
          <span />
        </div>
      ) : (
        <div className="rounded-lg border border-dashed border-border/70 py-8 text-center text-xs text-muted-foreground">
          {t('settings2.mappingEmpty')}
        </div>
      )}
      <div ref={listRef} className="space-y-2 sm:space-y-1.5">
        {mappings.map(([k, v], i) => (
          <div
            key={i}
            data-mapping-row
            className="grid grid-cols-1 gap-2 rounded-xl border border-border bg-background/70 p-3 sm:grid-cols-[minmax(0,1fr)_1rem_minmax(0,1fr)_2rem] sm:items-center sm:gap-1.5 sm:rounded-none sm:border-0 sm:bg-transparent sm:p-0"
          >
            <div className="min-w-0 space-y-1 sm:space-y-0">
              <span className="text-[11px] font-semibold text-muted-foreground sm:hidden">
                {sourceLabel}
              </span>
              <Input
                className="h-8 px-2 font-mono text-xs"
                list={sourceOptions ? sourceListId : undefined}
                placeholder={sourcePlaceholder}
                value={k}
                onChange={(e: ChangeEvent<HTMLInputElement>) => handleChange(i, 0, e.target.value)}
              />
            </div>
            <ArrowRight className="hidden size-3.5 justify-self-center text-muted-foreground/60 sm:block" aria-hidden="true" />
            <div className="min-w-0 space-y-1 sm:space-y-0">
              <span className="text-[11px] font-semibold text-muted-foreground sm:hidden">
                {targetLabel}
              </span>
              <Input
                className="h-8 px-2 font-mono text-xs"
                list={targetOptions ? targetListId : undefined}
                placeholder={targetPlaceholder}
                value={v}
                onChange={(e: ChangeEvent<HTMLInputElement>) => handleChange(i, 1, e.target.value)}
              />
            </div>
            <button
              type="button"
              onClick={() => handleRemove(i)}
              aria-label={t('common.delete')}
              className="flex size-8 items-center justify-center justify-self-end rounded-md text-muted-foreground transition-colors hover:bg-red-50 hover:text-red-500 dark:hover:bg-red-500/10 sm:justify-self-auto"
            >
              <Trash2 className="size-3.5" />
            </button>
          </div>
        ))}
      </div>
      {sourceOptions ? (
        <datalist id={sourceListId}>
          {sourceSuggestions.map((option) => (
            <option key={option.value} value={option.value} label={option.label} />
          ))}
        </datalist>
      ) : null}
      {targetOptions ? (
        <datalist id={targetListId}>
          {targetSuggestions.map((option) => (
            <option key={option.value} value={option.value} label={option.label} />
          ))}
        </datalist>
      ) : null}
      <Button type="button" variant="outline" size="sm" className="w-full border-dashed text-muted-foreground hover:text-foreground" onClick={handleAdd}>
        <Plus className="size-3.5" />
        {t('settings2.addMapping')}
      </Button>
    </div>
  )
}

function ReasoningEffortModelsEditor({
  value,
  onChange,
  baseModelOptions,
}: {
  value: string
  onChange: (v: string) => void
  baseModelOptions: Array<{ label: string; value: string }>
}) {
  const { t } = useTranslation()
  const [entries, setEntries] = useState<ReasoningEffortModelEntry[]>(() => parseReasoningEffortModelEntries(value))
  const lastEmittedValueRef = useRef<string | null>(null)
  const modelOptions = useMemo(() => {
    const byValue = new Map(baseModelOptions.map((option) => [option.value, option]))
    for (const entry of entries) {
      const model = entry.model.trim()
      if (model && !byValue.has(model)) {
        byValue.set(model, { label: model, value: model })
      }
    }
    return [...byValue.values()]
  }, [baseModelOptions, entries])

  useEffect(() => {
    if (value === lastEmittedValueRef.current) return
    setEntries(parseReasoningEffortModelEntries(value))
  }, [value])

  const updateEntries = (nextEntries: ReasoningEffortModelEntry[]) => {
    setEntries(nextEntries)
    const serialized = serializeReasoningEffortModelEntries(nextEntries)
    lastEmittedValueRef.current = serialized
    onChange(serialized)
  }

  const handleChange = (index: number, patch: Partial<ReasoningEffortModelEntry>) => {
    const next = entries.map((entry, i) => {
      if (i !== index) return entry
      const updated = { ...entry, ...patch }
      if (isAstra63(updated.model) && !astraFixedEfforts.includes(updated.effort)) updated.effort = 'xhigh'
      return updated
    })
    updateEntries(next)
  }

  const handleRemove = (index: number) => {
    updateEntries(entries.filter((_, i) => i !== index))
  }

  const handleAdd = () => {
    updateEntries([...entries, { model: baseModelOptions[0]?.value ?? 'gpt-5.5', effort: 'xhigh' }])
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3">
      {entries.length === 0 ? (
        <div className="rounded-lg border border-dashed border-border/70 py-8 text-center text-xs text-muted-foreground">
          {t('settings2.reasoningEmpty')}
        </div>
      ) : null}
      {/* Mobile: stacked cards */}
      <div className="space-y-2 sm:hidden">
        {entries.map((entry, i) => (
          <div
            key={i}
            className="rounded-xl border border-border bg-background/70 p-3 space-y-2"
          >
            <div className="flex items-center justify-between gap-2">
              <span className="text-[11px] font-semibold text-muted-foreground">
                {t('settings2.baseModel')}
              </span>
              <button
                type="button"
                onClick={() => handleRemove(i)}
                aria-label={t('common.delete')}
                className="flex size-8 items-center justify-center rounded-lg text-muted-foreground transition-colors hover:bg-red-50 hover:text-red-500 dark:hover:bg-red-500/10"
              >
                <Trash2 className="size-3.5" />
              </button>
            </div>
            <Select
              compact
              value={entry.model.trim()}
              options={modelOptions}
              placeholder={t('settings2.selectBaseModel')}
              disabled={modelOptions.length === 0}
              onValueChange={(model) => handleChange(i, { model })}
            />
            <div className="grid grid-cols-2 gap-2">
              <div className="min-w-0 space-y-1">
                <span className="text-[11px] font-semibold text-muted-foreground">
                  {t('settings2.reasoningEffort')}
                </span>
                <Select
                  compact
                  value={normalizeReasoningEffortValue(entry.effort)}
                  options={reasoningOptionsForModel(entry.model)}
                  onValueChange={(effort) => handleChange(i, { effort })}
                />
              </div>
              <div className="min-w-0 space-y-1">
                <span className="text-[11px] font-semibold text-muted-foreground">
                  {t('settings2.generatedModel')}
                </span>
                <Badge variant="secondary" className="max-w-full px-2 py-1.5 font-mono text-[11px]">
                  <span className="truncate">{reasoningEffortAlias(entry) || '-'}</span>
                </Badge>
              </div>
            </div>
          </div>
        ))}
      </div>

      {/* Desktop: compact grid */}
      <div className={cn('hidden min-h-0 flex-1 flex-col gap-2', entries.length > 0 && 'sm:flex')}>
        <div className="grid shrink-0 grid-cols-[minmax(0,1.2fr)_minmax(0,0.8fr)_minmax(0,1fr)_2rem] gap-2 px-1 text-xs font-semibold text-muted-foreground">
          <span>{t('settings2.baseModel')}</span>
          <span>{t('settings2.reasoningEffort')}</span>
          <span>{t('settings2.generatedModel')}</span>
          <span />
        </div>
        <div className="space-y-1.5">
          {entries.map((entry, i) => (
            <div
              key={i}
              className="grid grid-cols-[minmax(0,1.2fr)_minmax(0,0.8fr)_minmax(0,1fr)_2rem] items-center gap-2"
            >
              <Select
                compact
                value={entry.model.trim()}
                options={modelOptions}
                placeholder={t('settings2.selectBaseModel')}
                disabled={modelOptions.length === 0}
                onValueChange={(model) => handleChange(i, { model })}
              />
              <Select
                compact
                value={normalizeReasoningEffortValue(entry.effort)}
                options={reasoningOptionsForModel(entry.model)}
                onValueChange={(effort) => handleChange(i, { effort })}
              />
              <div className="flex min-w-0">
                <Badge variant="secondary" className="max-w-full px-2 py-1 font-mono text-[11px]">
                  <span className="truncate">{reasoningEffortAlias(entry) || '-'}</span>
                </Badge>
              </div>
              <button
                type="button"
                onClick={() => handleRemove(i)}
                aria-label={t('common.delete')}
                className="flex size-8 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-red-50 hover:text-red-500 dark:hover:bg-red-500/10"
              >
                <Trash2 className="size-3.5" />
              </button>
            </div>
          ))}
        </div>
      </div>
      <Button type="button" variant="outline" size="sm" className="w-full border-dashed text-muted-foreground hover:text-foreground" onClick={handleAdd}>
        <Plus className="size-3.5" />
        {t('settings2.addReasoningModel')}
      </Button>
    </div>
  )
}

/** Shared form grids — explicit columns so col-span / alignment stay predictable. */
const SETTINGS_FIELD_GRID = 'grid grid-cols-1 gap-x-4 gap-y-4 sm:grid-cols-2'
const SETTINGS_FIELD_GRID_3 = 'grid grid-cols-1 gap-x-4 gap-y-4 sm:grid-cols-2 xl:grid-cols-3'
const SETTINGS_SWITCH_GRID = 'grid grid-cols-1 gap-3 sm:grid-cols-2'
// 卡片里只有一个开关时用整行，放进双列栅格会挤成半宽、标签折行。
const SETTINGS_SWITCH_ROW = 'grid grid-cols-1 gap-3'
// 一组只含开关的相关设置合并成一张卡，用 SettingField layout="row" 逐行排列，说明文字直接外显。
const SETTINGS_ROW_LIST = 'divide-y divide-border/60'
// 卡片级双列栅格：卡片高度不一，必须顶对齐，否则矮卡被拉高留下大片空白。
const SETTINGS_CARD_GRID_2 = 'grid gap-4 lg:grid-cols-2 lg:items-stretch'

// ClaudeCodeSettingsCard 是 ClaudeCode 全局配置卡片(独立读写 /settings/claude-config)。
// 全体 Claude 账号默认遵守;个体账号可在「账号管理 → 编辑账号」里覆盖。
// Claude / Antigravity 渠道的连通性测试卡片:独立于全局 test_model/test_content(那是
// Codex 语义),按渠道保存默认探测模型与测活内容;留空模型 = 按账号目录自动选。
const CLAUDE_TEST_MODEL_CHOICES = ['claude-opus-4-6', 'claude-sonnet-4-6', 'claude-haiku-4-5', 'claude-opus-4-5', 'claude-sonnet-4-5']
const KIRO_TEST_MODEL_CHOICES = ['claude-haiku-4.5', 'claude-sonnet-4.6', 'claude-sonnet-4.5', 'claude-opus-4.6']
const OPENCODE_TEST_MODEL_CHOICES = ['glm-5.3', 'glm-5.3-flash', 'gpt-5.6-luna', 'grok-4.7', 'minimax-m2.7', 'qwen3.8-max']

function ChannelConnectivityTestCard({ channel }: { channel: 'antigravity' | 'claude' | 'kiro' | 'opencode' }) {
  const { t } = useTranslation()
  const { showToast } = useToast()
  const [settings, setSettings] = useState<ChannelTestSettings | null>(null)
  const [defaultContent, setDefaultContent] = useState('')
  const [defaultConcurrency, setDefaultConcurrency] = useState(0)
  const [contentDraft, setContentDraft] = useState('')
  const [catalogChoices, setCatalogChoices] = useState<string[]>([])
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    let active = true
    void api.getChannelTestSettings().then((response) => {
      if (!active) return
      setSettings(response[channel])
      setContentDraft(response[channel].test_content)
      setDefaultContent(response.default_test_content)
      setDefaultConcurrency(response.default_test_concurrency)
      setCatalogChoices(response.model_choices?.[channel] ?? [])
    }).catch((error) => {
      if (!active) return
      showToast(getErrorMessage(error), 'error')
    })
    return () => {
      active = false
    }
  }, [channel, showToast])

  const save = useCallback(async (patch: Partial<ChannelTestSettings>) => {
    setSaving(true)
    try {
      const response = await api.updateChannelTestSettings({ [channel]: patch })
      setSettings(response[channel])
      setContentDraft(response[channel].test_content)
      setDefaultContent(response.default_test_content)
      setDefaultConcurrency(response.default_test_concurrency)
      setCatalogChoices(response.model_choices?.[channel] ?? [])
      showToast(t('settings.channelTest.saved'), 'success')
    } catch (error) {
      showToast(getErrorMessage(error), 'error')
    } finally {
      setSaving(false)
    }
  }, [channel, showToast, t])

  // 候选优先取后端汇总的号池目录并集(Claude 多为带日期的具体 ID),读不到再回落常量。
  const modelChoices = useMemo(() => {
    const base = catalogChoices.length > 0
      ? catalogChoices
      : channel === 'antigravity' ? [...ANTIGRAVITY_DEFAULT_MODELS] : channel === 'kiro' ? KIRO_TEST_MODEL_CHOICES : channel === 'opencode' ? OPENCODE_TEST_MODEL_CHOICES : CLAUDE_TEST_MODEL_CHOICES
    const current = settings?.test_model?.trim() ?? ''
    const list = current && !base.includes(current) ? [current, ...base] : base
    return [
      { value: '', label: t('settings.channelTest.autoModel') },
      ...list
        .filter((model) => channel !== 'antigravity' || !isAntigravityDisabledModel(model))
        .map((model) => ({ value: model, label: model })),
    ]
  }, [catalogChoices, channel, settings?.test_model, t])

  return (
    <SettingsCard
      title={t('settings.connectivityTest')}
      description={t(channel === 'antigravity' ? 'settings.channelTest.antigravityDesc' : channel === 'kiro' ? 'settings.channelTest.kiroDesc' : channel === 'opencode' ? 'settings.channelTest.opencodeDesc' : 'settings.channelTest.claudeDesc')}
      icon={<Wifi className="size-4" />}
    >
      <div className="space-y-4">
        <div className={SETTINGS_FIELD_GRID}>
          <SettingField label={t('settings.testModelLabel')} description={t('settings.channelTest.modelHint')}>
            <Select
              value={channel === 'antigravity' && isAntigravityDisabledModel(settings?.test_model ?? '') ? '' : settings?.test_model ?? ''}
              onValueChange={(value) => void save({ test_model: value })}
              options={modelChoices}
              disabled={settings === null || saving}
            />
          </SettingField>
          <SettingField
            label={t('settings.testConcurrency')}
            description={t('settings.channelTest.concurrencyHint', { value: defaultConcurrency || 1 })}
          >
            <DraftNumberInput
              min={0}
              max={200}
              value={settings?.test_concurrency ?? 0}
              placeholder={String(defaultConcurrency || 1)}
              disabled={settings === null || saving}
              onValueChange={(value) => {
                if (value !== (settings?.test_concurrency ?? 0)) void save({ test_concurrency: value })
              }}
            />
          </SettingField>
        </div>
        <SettingField label={t('settings.testContent')} description={t('settings.channelTest.contentHint')}>
          <textarea
            rows={3}
            value={contentDraft}
            placeholder={defaultContent || t('settings.testContentPlaceholder')}
            disabled={settings === null || saving}
            onChange={(e: ChangeEvent<HTMLTextAreaElement>) => setContentDraft(e.target.value)}
            onBlur={(e) => {
              const next = e.currentTarget.value.trim()
              if (next !== (settings?.test_content ?? '')) void save({ test_content: next })
            }}
            className={cn(
              'flex min-h-[88px] w-full resize-y rounded-md border border-input bg-background px-3 py-2 text-sm text-foreground shadow-xs transition-colors placeholder:text-muted-foreground focus-visible:border-ring focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-50',
            )}
          />
        </SettingField>
      </div>
    </SettingsCard>
  )
}

// Kiro 渠道设置:上游域名(AWS 默认 / kiro.dev)与本地 prompt cache 模拟(默认关,
// 只在上游没给精确用量时按 cache_control 断点估算 cache 读写拆分)。改动即时生效。
function KiroSettingsCard() {
  const { t } = useTranslation()
  const { showToast } = useToast()
  const [settings, setSettings] = useState<KiroSettings | null>(null)
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    let active = true
    void api.getKiroSettings().then((response) => {
      if (active) setSettings(response)
    }).catch((error) => {
      if (active) showToast(getErrorMessage(error), 'error')
    })
    return () => {
      active = false
    }
  }, [showToast])

  const save = useCallback(async (patch: Partial<KiroSettings>) => {
    setSaving(true)
    try {
      setSettings(await api.updateKiroSettings(patch))
      showToast(t('settings.kiro.saved'), 'success')
    } catch (error) {
      showToast(getErrorMessage(error), 'error')
    } finally {
      setSaving(false)
    }
  }, [showToast, t])

  return (
    <SettingsCard title={t('settings.kiro.title')} description={t('settings.kiro.description')} icon={<SlidersHorizontal className="size-4" />}>
      <div className={SETTINGS_ROW_LIST}>
        <SettingField label={t('settings.kiro.apiDomain')} description={t('settings.kiro.apiDomainDesc')} layout="row">
          <SegmentedPillGroup
            value={settings?.api_domain ?? 'amazonaws'}
            onChange={(value) => void save({ api_domain: value })}
            disabled={settings === null || saving}
            options={[
              { value: 'amazonaws', label: t('settings.kiro.apiDomainAws') },
              { value: 'kiro', label: t('settings.kiro.apiDomainKiro') },
            ]}
          />
        </SettingField>
        <SettingField label={t('settings.kiro.cacheSimulation')} description={t('settings.kiro.cacheSimulationDesc')} layout="row">
          <Switch
            aria-label={t('settings.kiro.cacheSimulation')}
            checked={settings?.cache_simulation ?? false}
            disabled={settings === null || saving}
            onCheckedChange={(checked) => void save({ cache_simulation: checked })}
          />
        </SettingField>
      </div>
    </SettingsCard>
  )
}

// Antigravity 模型重定向:下游请求不带思考强度后缀的逻辑模型(gemini-4-hydrogen)时,
// 自动落到配置的固定档位(gemini-4-hydrogen-high)。候选档位由后端按模型目录给出。
function AntigravityModelRedirectCard() {
  const { t } = useTranslation()
  const { showToast } = useToast()
  const [settings, setSettings] = useState<AntigravitySettingsResponse | null>(null)
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    let active = true
    void api.getAntigravitySettings().then((response) => {
      if (active) setSettings(response)
    }).catch((error) => {
      if (active) showToast(getErrorMessage(error), 'error')
    })
    return () => {
      active = false
    }
  }, [showToast])

  const save = useCallback(async (patch: { model_redirects?: Record<string, string>; redirect_overrides_effort?: boolean }) => {
    setSaving(true)
    try {
      setSettings(await api.updateAntigravitySettings(patch))
      showToast(t('settings.antigravityRedirect.saved'), 'success')
    } catch (error) {
      showToast(getErrorMessage(error), 'error')
    } finally {
      setSaving(false)
    }
  }, [showToast, t])

  const setRedirect = (model: string, target: string) => {
    if (!settings) return
    const next = { ...settings.model_redirects }
    if (target) next[model] = target
    else delete next[model]
    void save({ model_redirects: next })
  }

  return (
    <SettingsCard
      title={t('settings.antigravityRedirect.title')}
      description={t('settings.antigravityRedirect.description')}
      icon={<Shuffle className="size-4" />}
    >
      <div className="space-y-4">
        <div className={SETTINGS_FIELD_GRID}>
          {(settings?.choices ?? []).map((choice) => (
            <SettingField
              key={choice.model}
              label={choice.model}
              description={t('settings.antigravityRedirect.rowHint', { level: choice.default_level })}
            >
              <Select
                value={settings?.model_redirects[choice.model] ?? ''}
                onValueChange={(value) => setRedirect(choice.model, value)}
                disabled={settings === null || saving}
                options={[
                  { value: '', label: t('settings.antigravityRedirect.noRedirect', { level: choice.default_level }) },
                  ...choice.tiers.map((tier) => ({ value: tier, label: tier })),
                ]}
              />
            </SettingField>
          ))}
        </div>
        <div className="flex items-center justify-between gap-3 rounded-lg border border-border/60 px-3 py-2.5">
          <div className="min-w-0">
            <div className="text-sm font-medium">{t('settings.antigravityRedirect.overrideLabel')}</div>
            <p className="mt-0.5 text-xs text-muted-foreground">{t('settings.antigravityRedirect.overrideHint')}</p>
          </div>
          <Switch
            checked={settings?.redirect_overrides_effort ?? false}
            disabled={settings === null || saving}
            onCheckedChange={(checked) => void save({ redirect_overrides_effort: checked })}
          />
        </div>
      </div>
    </SettingsCard>
  )
}

// Antigravity 思考内容下发:开启后 OAuth 账号的 Gemini thought 片段作为 reasoning 输出下发。
function AntigravityThinkingCard() {
  const { t } = useTranslation()
  const { showToast } = useToast()
  const [exposeThoughts, setExposeThoughts] = useState<boolean | null>(null)
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    let active = true
    void api.getAntigravitySettings().then((response) => {
      if (active) setExposeThoughts(response.expose_thoughts)
    }).catch((error) => {
      if (active) showToast(getErrorMessage(error), 'error')
    })
    return () => {
      active = false
    }
  }, [showToast])

  const save = useCallback(async (checked: boolean) => {
    setSaving(true)
    try {
      const response = await api.updateAntigravitySettings({ expose_thoughts: checked })
      setExposeThoughts(response.expose_thoughts)
      showToast(t('settings.antigravityThinking.saved'), 'success')
    } catch (error) {
      showToast(getErrorMessage(error), 'error')
    } finally {
      setSaving(false)
    }
  }, [showToast, t])

  return (
    <SettingsCard
      title={t('settings.antigravityThinking.title')}
      description={t('settings.antigravityThinking.description')}
      icon={<Brain className="size-4" />}
    >
      <div className="flex items-center justify-between gap-3 rounded-lg border border-border/60 px-3 py-2.5">
        <div className="min-w-0">
          <div className="text-sm font-medium">{t('settings.antigravityThinking.label')}</div>
          <p className="mt-0.5 text-xs text-muted-foreground">{t('settings.antigravityThinking.hint')}</p>
        </div>
        <Switch
          checked={exposeThoughts ?? false}
          disabled={exposeThoughts === null || saving}
          onCheckedChange={(checked) => void save(checked)}
        />
      </div>
    </SettingsCard>
  )
}

// Antigravity 配额自动刷新与硬门禁(Spec §8):保存走后端整 JSON CAS,
// GET 返回生效值,PUT 缺失字段 = 保留现值,因此这里只提交本次修改的字段。
function AntigravityQuotaSettingsCard() {
  const { t } = useTranslation()
  const { showToast } = useToast()
  const [settings, setSettings] = useState<AntigravitySettingsResponse | null>(null)
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    let active = true
    void api.getAntigravitySettings().then((response) => {
      if (active) setSettings(response)
    }).catch((error) => {
      if (active) showToast(getErrorMessage(error), 'error')
    })
    return () => {
      active = false
    }
  }, [showToast])

  const save = useCallback(async (patch: Parameters<typeof api.updateAntigravitySettings>[0]) => {
    setSaving(true)
    try {
      setSettings(await api.updateAntigravitySettings(patch))
      showToast(t('antigravityQuota.saved'), 'success')
    } catch (error) {
      showToast(getErrorMessage(error), 'error')
    } finally {
      setSaving(false)
    }
  }, [showToast, t])

  const intervalMinutes = settings?.quota_refresh_interval_minutes ?? 10
  const expiryHorizonHours = settings?.expiry_priority_horizon_hours ?? 24

  return (
    <SettingsCard
      title={t('antigravityQuota.cardTitle')}
      description={t('antigravityQuota.cardDescription')}
      icon={<Gauge className="size-4" />}
    >
      <div className="space-y-4">
        <div className={SETTINGS_FIELD_GRID}>
          <div className="flex items-center justify-between gap-3 rounded-lg border border-border/60 px-3 py-2.5">
            <div className="min-w-0">
              <div className="text-sm font-medium">{t('antigravityQuota.refreshEnabled')}</div>
              <p className="mt-0.5 text-xs text-muted-foreground">{t('antigravityQuota.refreshEnabledHint')}</p>
            </div>
            <Switch
              aria-label={t('antigravityQuota.refreshEnabled')}
              checked={settings?.quota_refresh_enabled ?? false}
              disabled={settings === null || saving}
              onCheckedChange={(checked) => void save({ quota_refresh_enabled: checked })}
            />
          </div>
          <div className="flex items-center justify-between gap-3 rounded-lg border border-border/60 px-3 py-2.5">
            <div className="min-w-0">
              <div className="text-sm font-medium">{t('antigravityQuota.gateEnabled')}</div>
              <p className="mt-0.5 text-xs text-muted-foreground">{t('antigravityQuota.gateEnabledHint')}</p>
            </div>
            <Switch
              aria-label={t('antigravityQuota.gateEnabled')}
              checked={settings?.quota_gate_enabled ?? false}
              disabled={settings === null || saving}
              onCheckedChange={(checked) => void save({ quota_gate_enabled: checked })}
            />
          </div>
          <div className="flex items-center justify-between gap-3 rounded-lg border border-border/60 px-3 py-2.5">
            <div className="min-w-0">
              <div className="text-sm font-medium">{t('antigravityQuota.expiryPriority')}</div>
              <p className="mt-0.5 text-xs text-muted-foreground">{t('antigravityQuota.expiryPriorityHint')}</p>
            </div>
            <Switch
              aria-label={t('antigravityQuota.expiryPriority')}
              checked={settings?.expiry_priority_enabled ?? false}
              disabled={settings === null || saving}
              onCheckedChange={(checked) => void save({ expiry_priority_enabled: checked })}
            />
          </div>
        </div>
        <SettingField
          label={t('antigravityQuota.expiryHorizon')}
          description={t('antigravityQuota.expiryHorizonHint')}
        >
          <DraftNumberInput
            aria-label={t('antigravityQuota.expiryHorizon')}
            value={expiryHorizonHours}
            min={1}
            max={168}
            integer
            disabled={settings === null || saving || !settings?.expiry_priority_enabled}
            className="max-w-32"
            onValueCommit={(value) => {
              if (value !== expiryHorizonHours) void save({ expiry_priority_horizon_hours: value })
            }}
            onValueChange={() => {}}
          />
        </SettingField>
        <SettingField
          label={t('antigravityQuota.refreshInterval')}
          description={t('antigravityQuota.refreshIntervalHint')}
        >
          <DraftNumberInput
            aria-label={t('antigravityQuota.refreshInterval')}
            value={intervalMinutes}
            min={3}
            max={60}
            integer
            disabled={settings === null || saving}
            className="max-w-32"
            onValueCommit={(value) => {
              if (value !== intervalMinutes) void save({ quota_refresh_interval_minutes: value })
            }}
            onValueChange={() => {}}
          />
        </SettingField>
        <p className="text-xs text-muted-foreground">{t('antigravityQuota.hint')}</p>
      </div>
    </SettingsCard>
  )
}

function ClaudeCodeSettingsCard() {
  const { t } = useTranslation()
  const { showToast } = useToast()
  const [fingerprintMode, setFingerprintMode] = useState<'preserve' | 'force' | ''>('')
  const [clientPlatform, setClientPlatform] = useState<'any' | 'claude_code_cli_only'>('any')
  const [versionPolicy, setVersionPolicy] = useState<'passthrough' | 'fixed' | 'minimum'>('passthrough')
  const [clientVersion, setClientVersion] = useState('')
  const [timezone, setTimezone] = useState('')
  const [timezoneCustom, setTimezoneCustom] = useState(false)
  const [sessionWindow, setSessionWindow] = useState('')
  const [allowServiceTier, setAllowServiceTier] = useState(false)
  const [allowInferenceGeo, setAllowInferenceGeo] = useState(false)
  const [allowSpeed, setAllowSpeed] = useState(false)
  const [allowSafetyIdentifier, setAllowSafetyIdentifier] = useState(false)
  const [allowedBetaHeaders, setAllowedBetaHeaders] = useState('')
  const [maxOutputTokens, setMaxOutputTokens] = useState('0')
  const [maxToolCount, setMaxToolCount] = useState('0')
  const [maxToolSchemaBytes, setMaxToolSchemaBytes] = useState('0')
  const [cliVersionSyncEnabled, setCliVersionSyncEnabled] = useState(true)
  const [cliVersionSyncIntervalHours, setCliVersionSyncIntervalHours] = useState(12)
  const [firstTokenTimeoutSeconds, setFirstTokenTimeoutSeconds] = useState(120)
  const [streamKeepaliveEnabled, setStreamKeepaliveEnabled] = useState(true)
  const [syncedCliVersion, setSyncedCliVersion] = useState('')
  const [effectiveCliVersion, setEffectiveCliVersion] = useState('')
  const [syncingCliVersion, setSyncingCliVersion] = useState(false)
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    let cancelled = false
    void api
      .getClaudeConfig()
      .then((cfg) => {
        if (cancelled) return
        setFingerprintMode((cfg.fingerprint_mode as 'preserve' | 'force' | '') ?? '')
        setClientPlatform(cfg.client_platform ?? 'any')
        setVersionPolicy(cfg.version_policy ?? 'passthrough')
        setClientVersion(cfg.client_version ?? '')
        setTimezone(cfg.default_timezone ?? '')
        setTimezoneCustom(Boolean(cfg.default_timezone && !findClaudeTimezoneOption(cfg.default_timezone)))
        setSessionWindow(cfg.session_window_limit ? String(cfg.session_window_limit) : '')
        setAllowServiceTier(Boolean(cfg.allow_service_tier))
        setAllowInferenceGeo(Boolean(cfg.allow_inference_geo))
        setAllowSpeed(Boolean(cfg.allow_speed))
        setAllowSafetyIdentifier(Boolean(cfg.allow_safety_identifier))
        setAllowedBetaHeaders((cfg.allowed_beta_headers ?? []).join(', '))
        setMaxOutputTokens(String(cfg.max_output_tokens ?? 0))
        setMaxToolCount(String(cfg.max_tool_count ?? 0))
        setMaxToolSchemaBytes(String(cfg.max_tool_schema_bytes ?? 0))
        setCliVersionSyncEnabled(cfg.cli_version_sync_enabled ?? true)
        setCliVersionSyncIntervalHours(cfg.cli_version_sync_interval_hours || 12)
        setFirstTokenTimeoutSeconds(cfg.first_token_timeout_seconds ?? 120)
        setStreamKeepaliveEnabled(cfg.stream_keepalive_enabled ?? true)
        setSyncedCliVersion(cfg.synced_cli_version ?? '')
        setEffectiveCliVersion(cfg.effective_cli_version ?? cfg.builtin_cli_version ?? '')
      })
      .catch(() => {
        /* 读取失败保持默认空 */
      })
      .finally(() => {
        if (!cancelled) setLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [])

  const save = useCallback(async () => {
    setSaving(true)
    try {
      const n = Number(sessionWindow.trim())
      const maxOutputValue = Number(maxOutputTokens.trim())
      const maxToolValue = Number(maxToolCount.trim())
      const maxToolSchemaValue = Number(maxToolSchemaBytes.trim())
      await api.updateClaudeConfig({
        fingerprint_mode: fingerprintMode,
        client_platform: clientPlatform,
        version_policy: versionPolicy,
        client_version: versionPolicy === 'passthrough' ? '' : clientVersion.trim(),
        default_timezone: timezone.trim(),
        session_window_limit: Number.isFinite(n) && n > 0 ? Math.floor(n) : 0,
        allow_service_tier: allowServiceTier,
        allow_inference_geo: allowInferenceGeo,
        allow_speed: allowSpeed,
        allow_safety_identifier: allowSafetyIdentifier,
        allowed_beta_headers: allowedBetaHeaders.split(',').map((item) => item.trim()).filter(Boolean),
        max_output_tokens: Number.isFinite(maxOutputValue) && maxOutputValue >= 0 ? Math.floor(maxOutputValue) : 0,
        max_tool_count: Number.isFinite(maxToolValue) && maxToolValue >= 0 ? Math.floor(maxToolValue) : 0,
        max_tool_schema_bytes: Number.isFinite(maxToolSchemaValue) && maxToolSchemaValue >= 0 ? Math.floor(maxToolSchemaValue) : 0,
        cli_version_sync_enabled: cliVersionSyncEnabled,
        cli_version_sync_interval_hours: cliVersionSyncIntervalHours,
        first_token_timeout_seconds: firstTokenTimeoutSeconds,
        stream_keepalive_enabled: streamKeepaliveEnabled,
      })
      showToast(t('settings.claudeSaved'), 'success')
    } catch (error) {
      showToast(getErrorMessage(error), 'error')
    } finally {
      setSaving(false)
    }
  }, [allowInferenceGeo, allowSafetyIdentifier, allowServiceTier, allowSpeed, allowedBetaHeaders, cliVersionSyncEnabled, cliVersionSyncIntervalHours, clientPlatform, clientVersion, fingerprintMode, firstTokenTimeoutSeconds, maxOutputTokens, maxToolCount, maxToolSchemaBytes, sessionWindow, showToast, streamKeepaliveEnabled, t, timezone, versionPolicy])

  const handleSyncClaudeCliVersion = useCallback(async () => {
    setSyncingCliVersion(true)
    try {
      const result = await api.syncClaudeCLIVersion()
      if (result.updated) setSyncedCliVersion(result.fetched_version)
      setEffectiveCliVersion(result.effective_version)
      showToast(t('settings.claudeCliVersionSyncSuccess', { version: result.effective_version, accounts: result.accounts_refreshed }), 'success')
      if (result.warning) {
        showToast(t('settings.claudeCliVersionSyncWarning', { version: result.effective_version, message: result.warning }), 'warning')
      }
    } catch (error) {
      showToast(`${t('settings.claudeCliVersionSyncFailed')}: ${getErrorMessage(error)}`, 'error')
    } finally {
      setSyncingCliVersion(false)
    }
  }, [showToast, t])

  return (
    <SettingsCard
      title={t('settings.claudeSettingsTitle')}
      description={t('settings.claudeSettingsDesc')}
      icon={<ChannelLogo channel="claude" size={16} />}
      footer={
        <div className="flex justify-end">
          <Button onClick={() => void save()} disabled={loading || saving}>
            {t('common.save')}
          </Button>
        </div>
      }
    >
      <div className={SETTINGS_FIELD_GRID_3}>
        <SettingField label={t('settings.claudeSessionWindow')} description={t('settings.claudeSessionWindowDesc')}>
          <Input
            value={sessionWindow}
            onChange={(e) => setSessionWindow(e.target.value)}
            placeholder={t('settings.claudeFollowGlobal')}
            inputMode="numeric"
          />
        </SettingField>
        <SettingField label={t('settings.claudeFingerprintMode')} description={t('settings.claudeFingerprintModeDesc')}>
          <Select
            value={fingerprintMode}
            onValueChange={(value) => setFingerprintMode(value as 'preserve' | 'force' | '')}
            options={[
              { value: '', label: t('settings.claudeFpPreserve') },
              { value: 'preserve', label: t('settings.claudeFpPreserveExplicit') },
              { value: 'force', label: t('settings.claudeFpForce') },
            ]}
          />
        </SettingField>
        <SettingField label={t('settings.claudeClientPlatform')} description={t('settings.claudeClientPlatformDesc')}>
          <Select
            value={clientPlatform}
            onValueChange={(value) => setClientPlatform(value as 'any' | 'claude_code_cli_only')}
            options={[
              { value: 'any', label: t('settings.claudeClientPlatformAny') },
              { value: 'claude_code_cli_only', label: t('settings.claudeClientPlatformCLIOnly') },
            ]}
          />
        </SettingField>
        <SettingField label={t('settings.claudeVersionPolicy')} description={t('settings.claudeVersionPolicyDesc')}>
          <div className="space-y-1.5">
            <Select
              value={versionPolicy}
              onValueChange={(value) => setVersionPolicy(value as 'passthrough' | 'fixed' | 'minimum')}
              options={[
                { value: 'passthrough', label: t('settings.claudeVersionPolicyPassthrough') },
                { value: 'fixed', label: t('settings.claudeVersionPolicyFixed') },
                { value: 'minimum', label: t('settings.claudeVersionPolicyMinimum') },
              ]}
            />
            {versionPolicy !== 'passthrough' ? <Input value={clientVersion} onChange={(e) => setClientVersion(e.target.value)} placeholder="2.1.251" /> : null}
          </div>
        </SettingField>
        <SettingField label={t('settings.claudeDefaultTimezone')} description={t('settings.claudeDefaultTimezoneDesc')}>
          <div className="space-y-1.5">
            <Select
              value={timezoneCustom ? CLAUDE_TIMEZONE_CUSTOM : (findClaudeTimezoneOption(timezone)?.value ?? (timezone ? CLAUDE_TIMEZONE_CUSTOM : ''))}
              onValueChange={(value) => {
                if (value === CLAUDE_TIMEZONE_CUSTOM) {
                  setTimezoneCustom(true)
                  if (findClaudeTimezoneOption(timezone)) setTimezone('')
                  return
                }
                setTimezoneCustom(false)
                setTimezone(value)
              }}
              options={[
                { value: '', label: t('settings.claudeTimezoneUnset') },
                ...CLAUDE_TIMEZONE_OPTIONS,
                { value: CLAUDE_TIMEZONE_CUSTOM, label: t('settings.claudeTimezoneCustom') },
              ]}
            />
            {timezoneCustom ? <Input value={timezone} onChange={(e) => setTimezone(e.target.value)} placeholder="Asia/Shanghai" /> : null}
            {timezone ? <p className="text-[10px] text-muted-foreground">{claudeTimezoneLabel(timezone)}</p> : null}
          </div>
        </SettingField>
        <SettingField label={t('settings.claudeCliVersionSync')} description={t('settings.claudeCliVersionSyncDesc')}>
          <div className="flex items-center gap-2">
            <Button size="sm" variant="outline" onClick={() => void handleSyncClaudeCliVersion()} disabled={syncingCliVersion}>
              <RefreshCw className={cn('size-3.5', syncingCliVersion && 'animate-spin')} />
              {syncingCliVersion ? t('settings.claudeCliVersionSyncing') : t('settings.claudeCliVersionSyncNow')}
            </Button>
            {effectiveCliVersion ? (
              <span className="font-mono text-xs text-muted-foreground">
                {effectiveCliVersion}
                {!syncedCliVersion ? ` · ${t('settings.claudeCliVersionBuiltin')}` : ''}
              </span>
            ) : null}
          </div>
        </SettingField>
        {/* 自动同步开关 + 间隔成对横排，与 Codex 运行时优化保持同一布局 */}
        <div className="sm:col-span-2 grid gap-0 overflow-hidden rounded-lg border border-border/60 bg-muted/15 sm:grid-cols-2 sm:divide-x sm:divide-border/60">
          <div className="flex min-h-[48px] items-center justify-between gap-3 px-3 py-2.5">
            <div className="flex min-w-0 items-center gap-1.5">
              <span className="text-[13px] font-medium leading-snug text-foreground sm:text-sm">{t('settings.claudeCliVersionAutoSync')}</span>
              <SettingHelp text={t('settings.claudeCliVersionAutoSyncDesc')} />
            </div>
            <Switch checked={cliVersionSyncEnabled} onCheckedChange={setCliVersionSyncEnabled} />
          </div>
          <div className={cn('flex min-h-[48px] items-center justify-between gap-3 border-t border-border/60 px-3 py-2.5 sm:border-t-0', !cliVersionSyncEnabled && 'opacity-60')}>
            <div className="flex min-w-0 items-center gap-1.5">
              <span className="text-[13px] font-medium leading-snug text-foreground sm:text-sm">{t('settings.claudeCliVersionSyncInterval')}</span>
              <SettingHelp text={t('settings.claudeCliVersionSyncIntervalDesc')} />
            </div>
            <div className="relative w-[7.25rem] shrink-0">
              <DraftNumberInput
                min={1}
                max={720}
                className="h-9 pr-10 tabular-nums"
                disabled={!cliVersionSyncEnabled}
                value={cliVersionSyncIntervalHours}
                onValueChange={setCliVersionSyncIntervalHours}
              />
              <span className="pointer-events-none absolute inset-y-0 right-3 flex items-center text-xs text-muted-foreground">h</span>
            </div>
          </div>
        </div>
        {/* 首字超时 + 首字前保活成对横排：两者都只作用于 Claude OAuth 路径 */}
        <div className="sm:col-span-2 grid gap-0 overflow-hidden rounded-lg border border-border/60 bg-muted/15 sm:grid-cols-2 sm:divide-x sm:divide-border/60">
          <div className="flex min-h-[48px] items-center justify-between gap-3 px-3 py-2.5">
            <div className="flex min-w-0 items-center gap-1.5">
              <span className="text-[13px] font-medium leading-snug text-foreground sm:text-sm">{t('settings.claudeFirstTokenTimeout')}</span>
              <SettingHelp text={t('settings.claudeFirstTokenTimeoutDesc')} />
            </div>
            <div className="relative w-[7.25rem] shrink-0">
              <DraftNumberInput
                min={0}
                max={600}
                className="h-9 pr-10 tabular-nums"
                value={firstTokenTimeoutSeconds}
                onValueChange={setFirstTokenTimeoutSeconds}
              />
              <span className="pointer-events-none absolute inset-y-0 right-3 flex items-center text-xs text-muted-foreground">s</span>
            </div>
          </div>
          <div className="flex min-h-[48px] items-center justify-between gap-3 border-t border-border/60 px-3 py-2.5 sm:border-t-0">
            <div className="flex min-w-0 items-center gap-1.5">
              <span className="text-[13px] font-medium leading-snug text-foreground sm:text-sm">{t('settings.claudeStreamKeepalive')}</span>
              <SettingHelp text={t('settings.claudeStreamKeepaliveDesc')} />
            </div>
            <Switch checked={streamKeepaliveEnabled} onCheckedChange={setStreamKeepaliveEnabled} />
          </div>
        </div>
      </div>
      <details className="mt-4 rounded-lg border border-primary/20 bg-primary/5">
        <summary className="cursor-pointer px-3 py-2.5 text-sm font-semibold text-foreground">
          {t('settings.claudeSecurityTitle')}
        </summary>
        <div className="space-y-4 border-t border-primary/10 px-3 pb-3 pt-3">
          <p className="text-xs leading-relaxed text-muted-foreground">{t('settings.claudeSecurityDesc')}</p>
          <div className={SETTINGS_SWITCH_GRID}>
            <SettingField label={t('settings.claudeAllowServiceTier')} description={t('settings.claudeAllowServiceTierDesc')} layout="switch">
              <Switch checked={allowServiceTier} onCheckedChange={setAllowServiceTier} />
            </SettingField>
            <SettingField label={t('settings.claudeAllowInferenceGeo')} description={t('settings.claudeAllowInferenceGeoDesc')} layout="switch">
              <Switch checked={allowInferenceGeo} onCheckedChange={setAllowInferenceGeo} />
            </SettingField>
            <SettingField label={t('settings.claudeAllowSpeed')} description={t('settings.claudeAllowSpeedDesc')} layout="switch">
              <Switch checked={allowSpeed} onCheckedChange={setAllowSpeed} />
            </SettingField>
            <SettingField label={t('settings.claudeAllowSafetyIdentifier')} description={t('settings.claudeAllowSafetyIdentifierDesc')} layout="switch">
              <Switch checked={allowSafetyIdentifier} onCheckedChange={setAllowSafetyIdentifier} />
            </SettingField>
          </div>
          <div className={SETTINGS_FIELD_GRID}>
            <SettingField label={t('settings.claudeAllowedBetaHeaders')} description={t('settings.claudeAllowedBetaHeadersDesc')}>
              <Input value={allowedBetaHeaders} onChange={(event) => setAllowedBetaHeaders(event.target.value)} placeholder="token-efficient-tools-2025-02-19" />
            </SettingField>
            <SettingField label={t('settings.claudeMaxOutputTokens')} description={t('settings.claudeMaxOutputTokensDesc')}>
              <Input value={maxOutputTokens} onChange={(event) => setMaxOutputTokens(event.target.value)} inputMode="numeric" min={0} type="number" placeholder={t('settings.claudeUnlimitedPlaceholder')} />
            </SettingField>
            <SettingField label={t('settings.claudeMaxToolCount')} description={t('settings.claudeMaxToolCountDesc')}>
              <Input value={maxToolCount} onChange={(event) => setMaxToolCount(event.target.value)} inputMode="numeric" min={0} type="number" />
            </SettingField>
            <SettingField label={t('settings.claudeMaxToolSchemaBytes')} description={t('settings.claudeMaxToolSchemaBytesDesc')}>
              <Input value={maxToolSchemaBytes} onChange={(event) => setMaxToolSchemaBytes(event.target.value)} inputMode="numeric" min={0} type="number" />
            </SettingField>
          </div>
        </div>
      </details>
    </SettingsCard>
  )
}

function SettingsCard({
  title,
  description,
  children,
  className,
  contentClassName,
  footer,
  icon,
  badge,
  channels,
  tone = 'default',
}: {
  title: string
  description?: string
  children: ReactNode
  className?: string
  contentClassName?: string
  footer?: ReactNode
  icon?: ReactNode
  badge?: ReactNode
  channels?: readonly UpstreamChannel[]
  tone?: 'default' | 'danger'
}) {
  return (
    <Card
      className={cn(
        'gap-0 overflow-hidden rounded-2xl border-border/75 bg-card py-0 shadow-2xs transition-colors hover:border-border',
        tone === 'danger' && 'border-destructive/30 bg-destructive/[0.025] hover:border-destructive/45',
        className,
      )}
    >
      <div
        className={cn(
          'flex shrink-0 items-start gap-3 border-b px-5 py-3.5',
          tone === 'danger'
            ? 'border-destructive/20 bg-destructive/[0.05]'
            : 'border-border/50 bg-muted/22',
        )}
      >
        {icon ? (
          <div
            className={cn(
              'flex size-8 shrink-0 items-center justify-center rounded-xl ring-1 ring-inset',
              tone === 'danger'
                ? 'bg-destructive/12 text-destructive ring-destructive/25'
                : 'bg-background text-primary shadow-2xs ring-border/70',
            )}
            aria-hidden="true"
          >
            <span className="[&_svg]:size-4">{icon}</span>
          </div>
        ) : null}
        <div className="min-w-0 flex-1 pt-0.5">
          <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1">
            <h3 className="text-[14.5px] font-semibold leading-snug tracking-tight text-foreground">
              {title}
            </h3>
            {badge}
            {channels && channels.length > 0 ? <ChannelScopeBadges channels={channels} /> : null}
          </div>
          {description ? (
            <p className="mt-0.5 text-xs leading-relaxed text-muted-foreground">{description}</p>
          ) : null}
        </div>
      </div>
      <CardContent className={cn('p-5', contentClassName)}>
        {children}
        {footer ? <div className="mt-4.5 border-t border-border/55 pt-4 sm:mt-5">{footer}</div> : null}
      </CardContent>
    </Card>
  )
}

function SettingsCollapsibleNote({
  title,
  children,
}: {
  title: string
  children: ReactNode
}) {
  return (
    <details
      role="note"
      className="group overflow-hidden rounded-xl border border-primary/20 bg-primary/[0.04]"
    >
      <summary className="flex cursor-pointer list-none items-center gap-2.5 px-3.5 py-2.5 marker:content-none transition-colors hover:bg-primary/[0.07] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 [&::-webkit-details-marker]:hidden">
        <CircleHelp className="size-4 shrink-0 text-primary" aria-hidden="true" />
        <span className="min-w-0 flex-1 text-xs font-medium text-foreground">
          {title}
        </span>
        <ChevronDown
          className="size-3.5 shrink-0 text-muted-foreground transition-transform group-open:rotate-180"
          aria-hidden="true"
        />
      </summary>
      <div className="border-t border-primary/10 px-3.5 pb-3 pt-2">
        <p className="text-[11.5px] leading-relaxed text-muted-foreground sm:text-xs">
          {children}
        </p>
      </div>
    </details>
  )
}

function SettingHelp({ text }: { text: string }) {
  return (
    <TooltipProvider delayDuration={200}>
      <Tooltip>
        <TooltipTrigger asChild>
          <button
            type="button"
            className="inline-flex size-4 shrink-0 items-center justify-center rounded-full text-muted-foreground/70 transition-colors hover:bg-muted hover:text-foreground"
            aria-label={text}
          >
            <CircleHelp className="size-3.5" />
          </button>
        </TooltipTrigger>
        <TooltipContent
          side="top"
          sideOffset={6}
          className="max-w-[280px] rounded-xl bg-popover px-3 py-2 text-left text-xs leading-relaxed text-popover-foreground shadow-lg"
        >
          {text}
        </TooltipContent>
      </Tooltip>
    </TooltipProvider>
  )
}

function SettingField({
  label,
  description,
  help,
  warning,
  children,
  className,
  layout = 'stack',
  suffix,
  channels,
  stretch = false,
}: {
  label: string
  description?: string
  // row 布局下 description 直接外显，help 才进问号 tooltip；其他布局 help 与 description 合并进 tooltip。
  help?: string
  warning?: string
  // stretch:stack 布局下让控件撑满剩余高度(等高卡片里的 textarea)。
  stretch?: boolean
  children: ReactNode
  className?: string
  layout?: 'stack' | 'switch' | 'row'
  suffix?: string
  channels?: readonly UpstreamChannel[]
}) {
  const scope = channels && channels.length > 0 ? <ChannelScopeBadges channels={channels} size="xs" /> : null
  const control = suffix ? (
    <div className="relative min-w-0">
      <div className="[&_[data-slot=input]]:pr-14 [&_[data-slot=select-trigger]]:pr-14 [&_input]:pr-14">
        {children}
      </div>
      <span className="pointer-events-none absolute right-2 top-1/2 -translate-y-1/2 rounded-md bg-muted/70 px-1.5 py-0.5 font-sans text-[10.5px] font-medium tabular-nums text-muted-foreground">
        {suffix}
      </span>
    </div>
  ) : (
    children
  )

  if (layout === 'row') {
    return (
      <div className={cn('-mx-2 flex min-w-0 items-start justify-between gap-4 rounded-xl px-2 py-3.5 transition-colors first:pt-1 last:pb-1 hover:bg-muted/25', className)}>
        <div className="min-w-0 flex-1 space-y-1">
          <div className="flex flex-wrap items-center gap-1.5">
            <label className="text-[13px] font-medium leading-snug text-foreground sm:text-[13.5px]">{label}</label>
            {help ? <SettingHelp text={help} /> : null}
            {scope}
          </div>
          {description ? (
            <p className="max-w-3xl text-xs leading-relaxed text-muted-foreground">{description}</p>
          ) : null}
          {warning ? (
            <p className="text-[11px] leading-relaxed text-amber-600 dark:text-amber-400 sm:text-xs">{warning}</p>
          ) : null}
        </div>
        <div className="flex shrink-0 items-center pt-0.5">{control}</div>
      </div>
    )
  }

  const tooltip = [description, help].filter(Boolean).join(' ')

  if (layout === 'switch') {
    return (
      <div
        onClick={(e) => {
          const target = e.target as HTMLElement | null
          if (!target) return
          if (target.closest('button, a, input, select, textarea, [role="switch"], [data-slot="tooltip-trigger"]')) {
            return
          }
          const switchEl = e.currentTarget.querySelector<HTMLButtonElement>('button[role="switch"]:not(:disabled)')
          switchEl?.click()
        }}
        className={cn(
          'flex min-h-[48px] min-w-0 cursor-pointer select-none items-center justify-between gap-3 rounded-xl border border-border/55 bg-muted/20 px-3.5 py-2.5 transition-all duration-150 hover:border-border/85 hover:bg-muted/40 active:scale-[0.996] has-[[data-state=checked]]:border-primary/30 has-[[data-state=checked]]:bg-primary/[0.045] has-[[data-state=checked]]:shadow-2xs',
          className,
        )}
      >
        <div className="min-w-0 flex-1 space-y-0.5">
          <div className="flex items-center gap-1.5">
            <label className="block cursor-pointer text-[13px] font-medium leading-snug text-foreground">
              {label}
            </label>
            {tooltip ? <SettingHelp text={tooltip} /> : null}
            {scope}
          </div>
          {warning ? (
            <p className="text-[11px] leading-relaxed text-amber-600 dark:text-amber-400 sm:text-xs">
              {warning}
            </p>
          ) : null}
        </div>
        <div className="flex shrink-0 items-center self-center">{control}</div>
      </div>
    )
  }

  return (
    <div className={cn('flex min-w-0 flex-col gap-1.5', stretch && 'flex-1', className)}>
      <div className="flex min-h-5 items-center gap-1.5">
        <label className="block text-[12.5px] font-medium leading-none text-foreground/90">
          {label}
        </label>
        {tooltip ? <SettingHelp text={tooltip} /> : null}
        {scope}
      </div>
      <div className={cn('min-w-0', stretch && 'flex flex-1 flex-col [&>*]:flex-1')}>{control}</div>
      {warning ? (
        <p className="text-[11px] leading-relaxed text-amber-600 dark:text-amber-400 sm:text-xs">
          {warning}
        </p>
      ) : null}
    </div>
  )
}

function SettingsFieldGroup({
  title,
  hint,
  children,
}: {
  title: string
  hint?: string
  children: ReactNode
}) {
  return (
    <div className="grid grid-cols-1 gap-3 p-3.5 sm:p-4 md:grid-cols-[7.5rem_minmax(0,1fr)] md:gap-5">
      <div className="min-w-0 md:pt-0.5">
        <div className="text-[13px] font-semibold leading-snug text-foreground">{title}</div>
        {hint ? <code className="mt-1 block truncate font-mono text-[11px] text-muted-foreground">{hint}</code> : null}
      </div>
      <div className="grid min-w-0 grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">{children}</div>
    </div>
  )
}

function SettingsSkeleton() {
  return (
    <div className="space-y-6" aria-busy="true" aria-live="polite">
      <div className="space-y-2">
        <div className="h-8 w-40 animate-pulse rounded-lg bg-muted" />
        <div className="h-4 w-72 max-w-full animate-pulse rounded-md bg-muted/70" />
      </div>
      <div className="h-11 w-full animate-pulse rounded-full bg-muted" />
      <div className="grid grid-cols-1 gap-3 min-[420px]:grid-cols-2 xl:grid-cols-4">
        {[0, 1, 2, 3].map((i) => (
          <div key={i} className="h-[72px] animate-pulse rounded-lg border border-border bg-muted/40" />
        ))}
      </div>
      <div className="grid gap-4 lg:grid-cols-2">
        {[0, 1].map((i) => (
          <Card key={i} className="gap-0 py-0">
            <CardContent className="space-y-3 p-5">
              <div className="h-4 w-28 animate-pulse rounded bg-muted" />
              <div className="grid grid-cols-2 gap-3">
                <div className="h-9 w-full animate-pulse rounded-md bg-muted/70" />
                <div className="h-9 w-full animate-pulse rounded-md bg-muted/60" />
                <div className="h-9 w-full animate-pulse rounded-md bg-muted/50" />
                <div className="h-9 w-full animate-pulse rounded-md bg-muted/40" />
              </div>
            </CardContent>
          </Card>
        ))}
      </div>
    </div>
  )
}

function UnsavedDot({ label }: { label: string }) {
  return (
    <span className="inline-flex shrink-0 items-center gap-1 rounded-full bg-amber-500/10 px-1.5 py-0.5 text-[10px] font-semibold leading-none text-amber-600 dark:text-amber-400">
      <span className="size-1.5 rounded-full bg-amber-500" aria-hidden="true" />
      {label}
    </span>
  )
}

function ModelSourceBadge({ source }: { source: string }) {
  const { t } = useTranslation()
  const label =
    source === 'official_codex_docs'
      ? t('settings.modelSourceOfficial')
      : source === 'upstream_manifest'
        ? t('settings.modelSourceUpstream')
        : source === 'reasoning_effort'
          ? t('settings.modelSourceReasoning')
          : source === 'manual'
            ? t('settings.modelSourceManual')
            : source === 'daybreak'
              ? 'Daybreak'
              : t('settings.modelSourceBuiltin')
  return (
    <Badge
      variant={source === 'official_codex_docs' ? 'default' : source === 'builtin' ? 'outline' : 'secondary'}
      className="text-[10px]"
    >
      {label}
    </Badge>
  )
}

function ModelRegistryOverview({
  items,
  lastSyncedLabel,
  sourceUrl,
  syncing,
  onSync,
  onOpen,
}: {
  items: ModelInfo[]
  lastSyncedLabel: string
  sourceUrl: string
  syncing: boolean
  onSync: () => void
  onOpen: () => void
}) {
  const { t } = useTranslation()
  const enabled = items.filter((model) => model.enabled)
  const imageCount = enabled.filter((model) => model.category === 'image').length
  const preview = enabled.slice(0, MODEL_REGISTRY_PREVIEW_LIMIT)
  const stats = [
    { label: t('settings.modelsEnabled'), value: `${enabled.length}/${items.length}` },
    { label: t('settings.modelCategoryText'), value: String(enabled.length - imageCount) },
    { label: t('settings.modelImage'), value: String(imageCount) },
    { label: t('settings.modelsLastSynced'), value: lastSyncedLabel },
  ]

  return (
    <SettingsCard
      title={t('settings.modelRegistry')}
      description={t('settings.modelRegistryDesc')}
      icon={<Layers className="size-4" />}
      badge={
        <a
          href={sourceUrl}
          target="_blank"
          rel="noreferrer"
          className="inline-flex items-center gap-1 text-xs font-medium text-muted-foreground transition-colors hover:text-primary"
        >
          {t('settings.nav.openSource')}
          <ExternalLink className="size-3" />
        </a>
      }
    >
      <div className="space-y-3.5">
        <div className="grid grid-cols-2 overflow-hidden rounded-lg border border-border/60 bg-muted/20 sm:grid-cols-[repeat(3,minmax(0,1fr))_minmax(0,1.9fr)]">
          {stats.map((stat, index) => (
            <div
              key={stat.label}
              className={cn(
                'min-w-0 px-3.5 py-2.5',
                index % 2 === 1 && 'border-l border-border/60',
                index >= 2 && 'max-sm:border-t max-sm:border-border/60',
                index === 2 && 'sm:border-l',
              )}
            >
              <div className="text-[11px] font-medium text-muted-foreground">{stat.label}</div>
              <div className="mt-0.5 truncate text-sm font-semibold tabular-nums text-foreground" title={stat.value}>{stat.value}</div>
            </div>
          ))}
        </div>
        <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <button
            type="button"
            onClick={onOpen}
            className="group flex min-w-0 flex-1 flex-wrap items-center gap-1.5 rounded-lg text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
          >
            {preview.map((model) => (
              <span
                key={model.id}
                className="rounded-md border border-border/70 bg-background px-2 py-0.5 font-mono text-[11px] text-foreground/90 transition-colors group-hover:border-primary/30"
              >
                {model.id}
              </span>
            ))}
            {enabled.length > preview.length ? (
              <span className="rounded-md bg-muted px-2 py-0.5 text-[11px] font-semibold tabular-nums text-muted-foreground">
                +{enabled.length - preview.length}
              </span>
            ) : null}
          </button>
          <div className="flex shrink-0 items-center gap-2">
            <Button size="sm" variant="ghost" onClick={onOpen}>
              {t('settings.modelRegistryViewAll', { count: items.length })}
              <ChevronRight className="size-3.5" />
            </Button>
            <Button size="sm" variant="outline" onClick={onSync} disabled={syncing}>
              <RefreshCw className={cn('size-3.5', syncing && 'animate-spin')} />
              {syncing ? t('settings.modelsSyncing') : t('settings.syncUpstreamModels')}
            </Button>
          </div>
        </div>
      </div>
    </SettingsCard>
  )
}

function ModelRuleCard({
  icon,
  title,
  description,
  count,
  preview,
  dirty = false,
  external = false,
  onOpen,
}: {
  icon: ReactNode
  title: string
  description: string
  count: number
  preview?: ReactNode
  dirty?: boolean
  external?: boolean
  onOpen: () => void
}) {
  const { t } = useTranslation()
  const configured = count > 0
  return (
    <button
      type="button"
      onClick={onOpen}
      className="group flex h-full w-full flex-col rounded-xl border border-border/70 bg-card p-4 text-left shadow-2xs transition-all hover:-translate-y-px hover:border-primary/40 hover:shadow-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
    >
      <div className="flex items-start gap-3">
        <div className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-muted/70 text-muted-foreground ring-1 ring-inset ring-border/60 transition-colors group-hover:bg-primary/10 group-hover:text-primary group-hover:ring-primary/20 [&_svg]:size-4">
          {icon}
        </div>
        <div className="min-w-0 flex-1">
          <div className="flex min-w-0 items-center gap-2">
            <span className="truncate text-sm font-semibold leading-snug text-foreground">{title}</span>
            {dirty ? <UnsavedDot label={t('settings.modelRuleUnsaved')} /> : null}
          </div>
          <p className="mt-1 line-clamp-2 text-xs leading-relaxed text-muted-foreground" title={description}>{description}</p>
        </div>
        {external ? (
          <ArrowUpRight className="mt-0.5 size-4 shrink-0 text-muted-foreground transition-transform group-hover:-translate-y-0.5 group-hover:translate-x-0.5 group-hover:text-primary" />
        ) : (
          <ChevronRight className="mt-0.5 size-4 shrink-0 text-muted-foreground transition-transform group-hover:translate-x-0.5 group-hover:text-primary" />
        )}
      </div>
      <div className="mt-3.5 flex flex-1 flex-col justify-end gap-3 border-t border-border/50 pt-3">
        {configured ? (
          preview ? <div className="min-h-[3.25rem]">{preview}</div> : null
        ) : (
          <div className="flex min-h-[3.25rem] items-center justify-center rounded-lg border border-dashed border-border/70 px-3 text-center text-[11px] text-muted-foreground transition-colors group-hover:border-primary/30 group-hover:text-foreground/80">
            {t('settings.modelRuleAddFirst')}
          </div>
        )}
        <div className="flex items-center justify-between gap-2 text-xs">
          {configured ? (
            <Badge variant="secondary" className="font-semibold tabular-nums">
              {t('settings.nav.mappingCount', { count })}
            </Badge>
          ) : (
            <span className="text-muted-foreground">{t('settings.modelRuleEmpty')}</span>
          )}
          <span className="font-medium text-muted-foreground transition-colors group-hover:text-primary">
            {external ? t('settings.modelRuleOpenPage') : t('settings.nav.manage')}
          </span>
        </div>
      </div>
    </button>
  )
}

function ModelMappingPreview({ entries }: { entries: ModelMappingEntry[] }) {
  return (
    <ul className="space-y-1">
      {entries.slice(0, MODEL_RULE_PREVIEW_LIMIT).map(([from, to], index) => (
        <li key={`${from}-${index}`} className="flex min-w-0 items-center gap-1.5 font-mono text-[11px] leading-4">
          <span className="min-w-0 truncate text-muted-foreground">{from}</span>
          <ArrowRight className="size-3 shrink-0 text-muted-foreground/60" />
          <span className="min-w-0 truncate font-medium text-foreground">{to}</span>
        </li>
      ))}
    </ul>
  )
}

function ModelChipPreview({ labels }: { labels: string[] }) {
  return (
    <div className="flex flex-wrap gap-1.5">
      {labels.map((label) => (
        <span key={label} className="rounded-md border border-border/70 bg-muted/30 px-1.5 py-0.5 font-mono text-[11px] text-foreground/90">
          {label}
        </span>
      ))}
    </div>
  )
}

function ModelObservation({ info }: { info?: Awaited<ReturnType<typeof api.getModelObservations>>[string] }) {
  const { t } = useTranslation()
  if (!info) return null
  const details = [
    info.context_window && t('settings.modelContext', { value: info.context_window.toLocaleString() }),
    info.max_context_window && t('settings.modelMaxContext', { value: info.max_context_window.toLocaleString() }),
    info.max_output_tokens && t('settings.modelOutput', { value: info.max_output_tokens.toLocaleString() }),
    info.image_input && t('settings.modelImageInput'),
    info.supported_reasoning_levels?.map(({ effort }) => effort).join(' / '),
  ].filter(Boolean)
  if (!details.length) return null
  return (
    <div className="mt-1 break-words text-[11px] leading-relaxed text-muted-foreground">
      {details.join(' · ')}
      <div>{t('settings.modelObserved', { count: info.accounts })} · {formatBeijingTime(info.observed_at)}</div>
    </div>
  )
}

function ModelRegistryPanel({
  items,
  lastSyncedLabel,
  syncing,
  onSync,
}: {
  items: ModelInfo[]
  lastSyncedLabel: string
  syncing: boolean
  onSync: () => void
}) {
  const { t } = useTranslation()
  const [query, setQuery] = useState('')
  const [category, setCategory] = useState<'all' | 'text' | 'image'>('all')
  const [observations, setObservations] = useState<Awaited<ReturnType<typeof api.getModelObservations>>>({})
  useEffect(() => {
    let active = true
    if (!syncing) {
      api.getModelObservations()
        .then((data) => { if (active) setObservations(data) })
        .catch(() => { if (active) setObservations({}) })
    }
    return () => { active = false }
  }, [syncing])
  const imageCount = items.filter((model) => model.category === 'image').length
  const needle = query.trim().toLowerCase()
  const filtered = items.filter((model) => {
    if (category === 'image' && model.category !== 'image') return false
    if (category === 'text' && model.category === 'image') return false
    return !needle || model.id.toLowerCase().includes(needle)
  })

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border/60 bg-muted/20 px-3 py-2 text-xs text-muted-foreground">
        <span className="tabular-nums">
          {t('settings.modelsEnabled')}{' '}
          <span className="font-semibold text-foreground">{items.filter((model) => model.enabled).length}/{items.length}</span>
          <span className="mx-2 text-border">·</span>
          {t('settings.modelsLastSynced')} <span className="font-semibold text-foreground">{lastSyncedLabel}</span>
        </span>
        <Button size="sm" variant="outline" onClick={onSync} disabled={syncing}>
          <RefreshCw className={cn('size-3.5', syncing && 'animate-spin')} />
          {syncing ? t('settings.modelsSyncing') : t('settings.syncUpstreamModels')}
        </Button>
      </div>
      <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
        <div className="relative min-w-0 flex-1">
          <Search className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-muted-foreground" />
          <Input
            value={query}
            onChange={(e: ChangeEvent<HTMLInputElement>) => setQuery(e.target.value)}
            placeholder={t('settings.modelRegistrySearch')}
            className="h-8 pl-8 font-mono text-xs"
          />
        </div>
        <SegmentedPillGroup
          className="sm:w-auto"
          value={category}
          onChange={setCategory}
          options={[
            { value: 'all', label: `${t('settings.modelCategoryAll')} ${items.length}` },
            { value: 'text', label: `${t('settings.modelCategoryText')} ${items.length - imageCount}` },
            { value: 'image', label: `${t('settings.modelImage')} ${imageCount}` },
          ]}
        />
      </div>
      {filtered.length > 0 ? (
        <div className="grid gap-1.5 sm:grid-cols-2">
          {filtered.map((model) => (
            <div
              key={model.id}
              className={cn(
                'flex min-w-0 items-center justify-between gap-2 rounded-lg border border-border/60 bg-background px-3 py-2',
                !model.enabled && 'opacity-60',
              )}
            >
              <div className="min-w-0">
                <div className="truncate font-mono text-xs font-semibold text-foreground" title={model.id}>{model.id}</div>
                <ModelObservation info={observations[model.id.toLowerCase()]} />
                {model.last_seen_at && <div className="mt-1 text-[11px] text-muted-foreground">{t('settings.modelsLastSynced')} {formatBeijingTime(model.last_seen_at)}</div>}
              </div>
              <div className="flex shrink-0 items-center gap-1">
                {!model.enabled ? <Badge variant="outline" className="text-[10px]">{t('settings.modelDisabled')}</Badge> : null}
                {model.pro_only ? <Badge variant="outline" className="text-[10px]">{t('settings.modelProOnly')}</Badge> : null}
                <ModelSourceBadge source={model.source} />
              </div>
            </div>
          ))}
        </div>
      ) : (
        <div className="rounded-lg border border-dashed border-border/70 py-10 text-center text-xs text-muted-foreground">
          {t('settings.modelRegistryEmpty')}
        </div>
      )}
    </div>
  )
}

function StatusTile({
  label,
  children,
  icon,
}: {
  label: string
  children: ReactNode
  icon?: ReactNode
}) {
  return (
    <div
      data-slot="status-tile"
      className="flex min-h-[78px] flex-col justify-between gap-2.5 rounded-xl border border-border/65 bg-muted/20 p-3.5 transition-colors hover:border-border"
    >
      <div className="flex items-center justify-between gap-2">
        <span className="text-[11.5px] font-medium text-muted-foreground">
          {label}
        </span>
        {icon ? <span className="text-muted-foreground/70 [&_svg]:size-3.5">{icon}</span> : null}
      </div>
      <div className="flex min-h-6 items-center font-sans text-[19px] font-semibold tracking-[-0.02em] tabular-nums text-foreground">
        {children}
      </div>
    </div>
  )
}

function SegmentedPillGroup<T extends string>({
  value,
  onChange,
  options,
  disabled = false,
  className,
}: {
  value: T
  onChange: (value: T) => void
  options: Array<{ label: string; value: T; icon?: ReactNode }>
  disabled?: boolean
  className?: string
}) {
  const activeIndex = options.findIndex((opt) => opt.value === value)
  const count = options.length

  return (
    <div
      className={cn(
        'relative flex items-center rounded-xl border border-border/70 bg-muted/40 p-1 shadow-2xs select-none',
        className,
      )}
    >
      {/* 平滑滑块背景 indicator */}
      {activeIndex >= 0 && count > 0 ? (
        <div
          className="absolute inset-y-1 rounded-lg bg-background shadow-2xs ring-1 ring-border/70 transition-all duration-200 ease-[cubic-bezier(0.16,1,0.3,1)]"
          style={{
            width: `calc((100% - 0.5rem) / ${count})`,
            left: `calc(0.25rem + ${activeIndex} * ((100% - 0.5rem) / ${count}))`,
          }}
        />
      ) : null}

      {/* 选项按钮 */}
      <div className="relative z-10 flex w-full items-center">
        {options.map((opt) => {
          const active = opt.value === value
          return (
            <button
              key={opt.value}
              type="button"
              disabled={disabled}
              onClick={() => onChange(opt.value)}
              className={cn(
                'flex flex-1 items-center justify-center gap-1.5 rounded-lg px-2.5 py-1.5 text-xs font-medium transition-colors duration-150',
                active
                  ? 'font-semibold text-foreground'
                  : 'text-muted-foreground hover:text-foreground',
                disabled && 'opacity-50 cursor-not-allowed',
              )}
            >
              {opt.icon ? <span className="[&_svg]:size-3.5">{opt.icon}</span> : null}
              <span className="whitespace-nowrap">{opt.label}</span>
            </button>
          )
        })}
      </div>
    </div>
  )
}

function SettingsSection({
  id,
  title,
  description,
  icon,
  children,
}: {
  id: string
  title: string
  description?: string
  icon?: ReactNode
  children: ReactNode
}) {
  return (
    <section id={id} data-settings-section={id} className="scroll-mt-36 space-y-4 rounded-2xl transition-shadow duration-500">
      <div className="space-y-1 px-0.5">
        <div className="flex items-center gap-2.5">
          {icon ? (
            <span
              className="flex size-6 shrink-0 items-center justify-center rounded-lg bg-primary/[0.08] text-primary [&_svg]:size-3.5"
              aria-hidden="true"
            >
              {icon}
            </span>
          ) : null}
          <h2 className="text-[15px] font-semibold tracking-tight text-foreground">{title}</h2>
          <div className="ml-1 h-px flex-1 bg-gradient-to-r from-border/75 to-transparent" />
        </div>
        {description ? (
          <p className="max-w-3xl pl-8.5 text-xs leading-relaxed text-muted-foreground">{description}</p>
        ) : null}
      </div>
      <div className="space-y-4">{children}</div>
    </section>
  )
}

type SettingsSectionIndexItem = { id: string; label: string; icon: ReactNode }

// 按滚动位置算出当前分区：最后一个顶部越过判定线的分区即当前分区。
// 点击目录后先锁定所选分区，直到用户手动滚动（滚轮/触摸/键盘）才恢复按位置判定——
// 页尾几个分区挤在同一屏时，滚动位置分不出用户点的是哪一个。
// 滚到底的兜底只在末尾分区真正占据视口下半部分时才把高亮给它，否则会抢走倒数第二个分区。
function useActiveSettingsSection(sectionIds: readonly string[]) {
  const [activeId, setActiveId] = useState<string | null>(sectionIds[0] ?? null)
  const pinnedRef = useRef<string | null>(null)
  const pinSection = useCallback((id: string) => {
    pinnedRef.current = id
    setActiveId(id)
  }, [])
  useEffect(() => {
    pinnedRef.current = null
    setActiveId(sectionIds[0] ?? null)
    if (sectionIds.length < 2) return
    let frame = 0
    const update = () => {
      frame = 0
      if (pinnedRef.current) return
      let current = sectionIds[0]
      for (const id of sectionIds) {
        const el = document.getElementById(id)
        if (el && el.getBoundingClientRect().top <= SETTINGS_SECTION_SPY_OFFSET_PX) current = id
      }
      const doc = document.documentElement
      const atBottom = window.innerHeight + window.scrollY >= doc.scrollHeight - 2
      if (atBottom) {
        const lastId = sectionIds[sectionIds.length - 1]
        const last = document.getElementById(lastId)
        if (last && last.getBoundingClientRect().top <= window.innerHeight / 2) current = lastId
      }
      setActiveId(current)
    }
    const schedule = () => {
      if (!frame) frame = window.requestAnimationFrame(update)
    }
    const unpin = () => {
      if (!pinnedRef.current) return
      pinnedRef.current = null
      schedule()
    }
    update()
    window.addEventListener('scroll', schedule, { passive: true })
    window.addEventListener('resize', schedule)
    window.addEventListener('wheel', unpin, { passive: true })
    window.addEventListener('touchstart', unpin, { passive: true })
    window.addEventListener('keydown', unpin)
    return () => {
      if (frame) window.cancelAnimationFrame(frame)
      window.removeEventListener('scroll', schedule)
      window.removeEventListener('resize', schedule)
      window.removeEventListener('wheel', unpin)
      window.removeEventListener('touchstart', unpin)
      window.removeEventListener('keydown', unpin)
    }
  }, [sectionIds])
  return { activeId, pinSection }
}

// Tab 内分区目录：作为顶部浮动导航坞的下层子导航条，与主 Tab 一体化粘顶。
function SettingsSectionIndex({
  items,
  activeId,
  label,
  onSelect,
}: {
  items: readonly SettingsSectionIndexItem[]
  activeId: string | null
  label: string
  onSelect: (id: string) => void
}) {
  const reducedMotion = useReducedMotion()
  return (
    <nav
      aria-label={label}
      className="flex items-center gap-2 rounded-b-2xl border-t border-border/50 bg-muted/22 px-3 py-1.5 dark:bg-muted/15"
    >
      <span className="hidden shrink-0 items-center gap-1.5 pr-1 text-[11px] font-medium tracking-wide text-muted-foreground/75 sm:inline-flex">
        <span className="size-1.5 rounded-full bg-primary/50" aria-hidden="true" />
        {label}
      </span>
      <span aria-hidden="true" className="hidden h-3.5 w-px shrink-0 bg-border/70 sm:block" />
      <div
        className={cn(
          'flex min-w-0 flex-1 items-center gap-1 overflow-x-auto px-1 py-1 -mx-1 -my-1',
          '[-ms-overflow-style:none] [scrollbar-width:none] [&::-webkit-scrollbar]:hidden',
        )}
      >
        {items.map((item) => {
          const active = item.id === activeId
          return (
            <button
              key={item.id}
              type="button"
              onClick={() => onSelect(item.id)}
              aria-current={active ? 'location' : undefined}
              className={cn(
                'relative inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded-lg px-2.5 py-1 text-xs font-medium transition-colors duration-150 [&_svg]:size-3.5',
                active
                  ? 'font-semibold text-foreground'
                  : 'text-muted-foreground hover:bg-background/60 hover:text-foreground',
              )}
            >
              {active ? (
                <motion.span
                  layoutId="settings-active-section-pill"
                  transition={reducedMotion ? { duration: 0 } : { type: 'spring', stiffness: 500, damping: 38 }}
                  className="pointer-events-none absolute inset-0 rounded-lg bg-background shadow-2xs ring-1 ring-border/75 dark:bg-card dark:ring-primary/30"
                  aria-hidden="true"
                />
              ) : null}
              <span
                className={cn('relative z-10 inline-flex shrink-0 items-center transition-colors', active ? 'text-primary' : 'opacity-70')}
                aria-hidden="true"
              >
                {item.icon}
              </span>
              <span className="relative z-10">{item.label}</span>
            </button>
          )
        })}
      </div>
    </nav>
  )
}

const VISIBLE_CHANNEL_LABELS: Record<UpstreamChannel, string> = {
  codex: 'Codex',
  claude: 'Claude',
  antigravity: 'Antigravity',
  grok: 'Grok',
  kiro: 'Kiro',
  opencode: 'OpenCode',
}

// 供应商显示选择器：一组可多选的 Studio 渠道卡片芯片，点一下即保存；兜底渠道锁定在选中态。
function VisibleChannelsPicker() {
  const { t } = useTranslation()
  const { showToast } = useToast()
  const { channels, saveChannels } = useVisibleChannels()
  const [saving, setSaving] = useState(false)
  const toggle = async (channel: UpstreamChannel) => {
    if (channel === FALLBACK_VISIBLE_CHANNEL || saving) return
    setSaving(true)
    try {
      await saveChannels(toggleVisibleChannel(channels, channel))
      showToast(t('settings.autoSaved'), 'success', AUTO_SAVE_TOAST_MS)
    } catch (error) {
      showToast(`${t('settings.visibleChannelsSaveFailed')}: ${getErrorMessage(error)}`, 'error')
    } finally {
      setSaving(false)
    }
  }
  return (
    <div className="space-y-2.5">
      <div
        role="group"
        aria-label={t('settings.visibleChannelsTitle')}
        className="grid grid-cols-2 gap-2.5 sm:grid-cols-3"
      >
        {ALL_VISIBLE_CHANNEL_OPTIONS.map((channel) => {
          const selected = channels.includes(channel)
          const locked = channel === FALLBACK_VISIBLE_CHANNEL
          return (
            <button
              key={channel}
              type="button"
              aria-pressed={selected}
              aria-disabled={locked || undefined}
              disabled={saving}
              title={locked ? t('settings.visibleChannelsFallbackHint') : undefined}
              onClick={() => void toggle(channel)}
              className={cn(
                'flex items-center justify-between gap-2 rounded-xl border px-3 py-2.5 text-left text-[13px] font-medium transition-all duration-150',
                selected
                  ? 'border-primary/40 bg-background text-foreground shadow-2xs ring-1 ring-primary/15'
                  : 'border-border/55 bg-muted/25 text-muted-foreground opacity-75 hover:border-border hover:bg-muted/45 hover:opacity-100',
                locked && 'cursor-default',
                saving && 'opacity-70',
              )}
            >
              <span className="flex min-w-0 items-center gap-2">
                <span className={cn('inline-flex shrink-0', !selected && 'opacity-65 grayscale')}>
                  <ChannelLogo channel={channel} size={16} />
                </span>
                <span className="truncate">{VISIBLE_CHANNEL_LABELS[channel]}</span>
              </span>
              {locked ? (
                <Lock className="size-3.5 shrink-0 text-muted-foreground/70" aria-hidden="true" />
              ) : selected ? (
                <span className="flex size-4 shrink-0 items-center justify-center rounded-full bg-primary/12 text-primary">
                  <Check className="size-2.5" aria-hidden="true" />
                </span>
              ) : (
                <span className="size-4 shrink-0 rounded-full border border-border/80" aria-hidden="true" />
              )}
            </button>
          )
        })}
      </div>
      <p className="text-xs leading-relaxed text-muted-foreground">{t('settings.visibleChannelsFallbackHint')}</p>
    </div>
  )
}

// 页头保存状态：自动保存进行中 > 手动字段未保存 > 自动保存失败 > 已保存。
function SaveStatusPill({
  autoSaveStatus,
  dirtyCount,
}: {
  autoSaveStatus: AutoSaveStatus
  dirtyCount: number
}) {
  const { t } = useTranslation()
  let tone = 'border-border/65 bg-muted/35 text-muted-foreground'
  let icon: ReactNode = <Check className="size-3.5 text-emerald-600 dark:text-emerald-400" />
  let text = t('settings.saveStatusSaved')
  let title: string | undefined
  if (autoSaveStatus === 'saving') {
    tone = 'border-primary/25 bg-primary/[0.07] text-primary'
    icon = <Loader2 className="size-3.5 animate-spin" />
    text = t('settings.autoSaving')
  } else if (dirtyCount > 0) {
    tone = 'border-amber-500/30 bg-amber-500/[0.08] text-amber-700 dark:text-amber-300'
    icon = <span className="size-1.5 rounded-full bg-amber-500 animate-pulse" aria-hidden="true" />
    text = t('settings.saveStatusUnsaved', { n: dirtyCount })
    title = t('settings.saveStatusUnsavedHint')
  } else if (autoSaveStatus === 'error') {
    tone = 'border-destructive/30 bg-destructive/[0.08] text-destructive'
    icon = <CircleAlert className="size-3.5" />
    text = t('settings.autoSaveFailed')
  } else if (autoSaveStatus === 'saved') {
    tone = 'border-emerald-500/25 bg-emerald-500/[0.08] text-emerald-700 dark:text-emerald-300'
    text = t('settings.autoSaved')
  }
  return (
    <span
      data-slot="save-status"
      title={title}
      aria-live="polite"
      className={cn(
        'inline-flex h-8.5 items-center gap-1.5 whitespace-nowrap rounded-xl border px-2.5 font-sans text-xs font-medium tabular-nums transition-colors',
        tone,
      )}
    >
      {icon}
      {text}
    </span>
  )
}

const SITE_LOGO_MAX_BYTES = 600 * 1024
const SITE_LOGO_CANVAS_SIZE = 80
const BACKGROUND_IMAGE_UPLOAD_MAX_BYTES = 20 * 1024 * 1024
const BACKGROUND_VIDEO_UPLOAD_MAX_BYTES = 40 * 1024 * 1024

function formatBytesKB(bytes: number) {
  return Math.max(1, Math.round(bytes / 1024))
}

function getSiteLogoMimeType(file: File) {
  const type = file.type.toLowerCase()
  const name = file.name.toLowerCase()
  if (type === 'image/png' || name.endsWith('.png')) return 'image/png'
  if (type === 'image/jpeg' || name.endsWith('.jpg') || name.endsWith('.jpeg')) return 'image/jpeg'
  if (type === 'image/svg+xml' || name.endsWith('.svg')) return 'image/svg+xml'
  return ''
}

function getBackgroundImageMimeType(file: File) {
  const type = file.type.toLowerCase()
  const name = file.name.toLowerCase()
  if (type === 'image/png' || name.endsWith('.png')) return 'image/png'
  if (type === 'image/jpeg' || name.endsWith('.jpg') || name.endsWith('.jpeg')) return 'image/jpeg'
  if (type === 'image/webp' || name.endsWith('.webp')) return 'image/webp'
  if (type === 'image/svg+xml' || name.endsWith('.svg')) return 'image/svg+xml'
  if (type === 'video/mp4' || name.endsWith('.mp4')) return 'video/mp4'
  return ''
}

function dataURLByteLength(dataURL: string) {
  const commaIndex = dataURL.indexOf(',')
  if (commaIndex === -1) return new Blob([dataURL]).size
  const meta = dataURL.slice(0, commaIndex)
  const data = dataURL.slice(commaIndex + 1)
  if (meta.endsWith(';base64')) {
    const padding = data.endsWith('==') ? 2 : data.endsWith('=') ? 1 : 0
    return Math.floor((data.length * 3) / 4) - padding
  }
  return new Blob([decodeURIComponent(data)]).size
}

function readFileAsDataURL(file: File) {
  return new Promise<string>((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(typeof reader.result === 'string' ? reader.result : '')
    reader.onerror = reject
    reader.readAsDataURL(file)
  })
}

function textToBase64(value: string) {
  const bytes = new TextEncoder().encode(value)
  let binary = ''
  for (let i = 0; i < bytes.length; i += 0x8000) {
    binary += String.fromCharCode(...bytes.slice(i, i + 0x8000))
  }
  return btoa(binary)
}

function minifySVG(value: string) {
  // 循环剥离注释直到不动点：单次替换可能因相邻片段重新拼出 "<!--" 而残留
  let out = value
  for (let prev = ''; prev !== out; ) {
    prev = out
    out = out.replace(/<!--[\s\S]*?-->/g, '').replace(/<!--/g, '')
  }
  return out
    .replace(/>\s+</g, '><')
    .replace(/\s{2,}/g, ' ')
    .trim()
}

function loadImage(src: string) {
  return new Promise<HTMLImageElement>((resolve, reject) => {
    const image = new Image()
    image.onload = () => resolve(image)
    image.onerror = reject
    image.src = src
  })
}

function canvasToBlob(canvas: HTMLCanvasElement, type: string, quality?: number) {
  return new Promise<Blob>((resolve, reject) => {
    canvas.toBlob((blob) => {
      if (blob) resolve(blob)
      else reject(new Error('canvas-to-blob-failed'))
    }, type, quality)
  })
}

async function blobToDataURL(blob: Blob) {
  return readFileAsDataURL(new File([blob], 'site-logo', { type: blob.type }))
}

async function compressImageSourceToDataURL(src: string, mimeType: string) {
  const image = await loadImage(src)
  const canvas = document.createElement('canvas')
  canvas.width = SITE_LOGO_CANVAS_SIZE
  canvas.height = SITE_LOGO_CANVAS_SIZE
  const ctx = canvas.getContext('2d')
  if (!ctx) throw new Error('canvas-context-unavailable')

  const outputType = mimeType === 'image/jpeg' ? 'image/jpeg' : 'image/png'
  if (outputType === 'image/jpeg') {
    ctx.fillStyle = '#ffffff'
    ctx.fillRect(0, 0, canvas.width, canvas.height)
  } else {
    ctx.clearRect(0, 0, canvas.width, canvas.height)
  }

  const sourceWidth = image.naturalWidth || image.width || SITE_LOGO_CANVAS_SIZE
  const sourceHeight = image.naturalHeight || image.height || SITE_LOGO_CANVAS_SIZE
  const scale = Math.min(canvas.width / sourceWidth, canvas.height / sourceHeight)
  const drawWidth = Math.max(1, Math.round(sourceWidth * scale))
  const drawHeight = Math.max(1, Math.round(sourceHeight * scale))
  const dx = Math.round((canvas.width - drawWidth) / 2)
  const dy = Math.round((canvas.height - drawHeight) / 2)
  ctx.drawImage(image, dx, dy, drawWidth, drawHeight)

  if (outputType === 'image/png') {
    const blob = await canvasToBlob(canvas, outputType)
    return blobToDataURL(blob)
  }

  const qualities = [0.86, 0.72, 0.6, 0.48, 0.36]
  let bestDataURL = ''
  for (const quality of qualities) {
    const blob = await canvasToBlob(canvas, outputType, quality)
    const dataURL = await blobToDataURL(blob)
    bestDataURL = dataURL
    if (dataURLByteLength(dataURL) <= SITE_LOGO_MAX_BYTES) return dataURL
  }
  return bestDataURL
}

async function compressSiteLogoFile(file: File, mimeType: string) {
  if (mimeType === 'image/svg+xml') {
    const minified = minifySVG(await file.text())
    const svgDataURL = `data:image/svg+xml;base64,${textToBase64(minified)}`
    if (dataURLByteLength(svgDataURL) <= SITE_LOGO_MAX_BYTES) return svgDataURL
    return compressImageSourceToDataURL(svgDataURL, mimeType)
  }

  const objectURL = URL.createObjectURL(file)
  try {
    return await compressImageSourceToDataURL(objectURL, mimeType)
  } finally {
    URL.revokeObjectURL(objectURL)
  }
}

export default function Settings() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const { applyBranding, defaultLogo } = useBranding()
  const defaultClaudeModelMappingEntries = useMemo(() => getDefaultModelMappingEntries(), [])
  const schedulerModeOptions = [
    { label: t('settings.schedulerModeRoundRobin'), value: 'round_robin' },
    { label: t('settings.schedulerModeRemainingQuota'), value: 'remaining_quota' },
    { label: t('settings.schedulerModeFillFirst'), value: 'fill_first' },
    { label: t('settings.schedulerModeReset5hFirst'), value: 'reset_5h_first' },
  ]
  const schedulerEngineOptions = [
    { label: t('settings.schedulerEngineLegacy'), value: 'legacy' },
    { label: t('settings.schedulerEngineShadow'), value: 'shadow' },
    { label: t('settings.schedulerEngineIndexed'), value: 'indexed' },
  ]
  const schedulerEngineExplanations = [
    {
      label: t('settings.schedulerEngineLegacy'),
      value: 'legacy',
      description: t('settings.schedulerEngineLegacyDesc'),
    },
    {
      label: t('settings.schedulerEngineShadow'),
      value: 'shadow',
      description: t('settings.schedulerEngineShadowDesc'),
    },
    {
      label: t('settings.schedulerEngineIndexed'),
      value: 'indexed',
      description: t('settings.schedulerEngineIndexedDesc'),
    },
  ]
  const transportRetryPolicyOptions = [
    { label: t('settings.transportRetryPolicyRotate'), value: 'rotate' },
    { label: t('settings.transportRetryPolicySticky'), value: 'sticky' },
  ]
  const continuousRetryCategoryOptions = [
    { label: t('settings.continuousRetryCategoryTransport'), value: 'transport' },
    { label: t('settings.continuousRetryCategory429'), value: 'http_429' },
    { label: t('settings.continuousRetryCategory4xx'), value: 'http_4xx' },
    { label: t('settings.continuousRetryCategory5xx'), value: 'http_5xx' },
    { label: t('settings.continuousRetryCategoryStream'), value: 'stream_error' },
    { label: t('settings.continuousRetryCategoryResponseFailed'), value: 'response_failed', channels: CHANNELS_CODEX_ONLY },
    { label: t('settings.continuousRetryCategoryContext'), value: 'context_error' },
  ]
  const codexFingerprintDefaultModeOptions = [
    { label: t('accounts.codexFingerprintModeOff'), value: 'off' },
    { label: t('accounts.codexFingerprintModeDevice'), value: 'device' },
    { label: t('accounts.codexFingerprintModeSession'), value: 'session' },
    { label: t('accounts.codexFingerprintModeSessionIdentity'), value: 'single_machine_multi_window' },
    { label: t('accounts.codexFingerprintModeFull'), value: 'full' },
  ]
  const modelCooldownModeOptions = [
    { label: t('settings.modelCooldownModeOff'), value: 'off' },
    { label: t('settings.modelCooldownModeFixed'), value: 'fixed' },
    { label: t('settings.modelCooldownModeAdaptive'), value: 'adaptive' },
  ]
  const responseCacheWritePolicyOptions = [
    { label: t('settings.responseCache.writePolicyAlways'), value: 'always' },
    { label: t('settings.responseCache.writePolicyOnDemand'), value: 'on_demand' },
  ]
  const affinityModeOptions = [
    { label: t('settings.affinityModeBounded'), value: 'bounded' },
    { label: t('settings.affinityModeOff'), value: 'off' },
    { label: t('settings.affinityModeStrict'), value: 'strict' },
  ]
  const grokAffinityModeOptions = [
    { label: t('settings.grokAffinityModeStrict'), value: 'strict' },
    { label: t('settings.grokAffinityModeFollow'), value: 'follow' },
    { label: t('settings.affinityModeBounded'), value: 'bounded' },
    { label: t('settings.affinityModeOff'), value: 'off' },
  ]
  const grokFollowUpEffortOptions = [
    { label: t('settings.grokFollowUpEffortLow'), value: 'low' },
    { label: t('settings.grokFollowUpEffortMedium'), value: 'medium' },
    { label: t('settings.grokFollowUpEffortHigh'), value: 'high' },
  ]
  const grokQualityGuardOnExhaustedOptions = [
    { label: t('settings.grokQualityGuardFailClosed'), value: 'fail_closed' },
    { label: t('settings.grokQualityGuardFailOpen'), value: 'fail_open' },
  ]
  const clientCompatOptions = [
    { label: t('settings.clientCompatPreserve'), value: 'preserve' },
    { label: t('settings.clientCompatAuto'), value: 'auto' },
    { label: t('settings.clientCompatForce'), value: 'force' },
  ]
  const usageLogModeOptions = [
    { label: t('settings.usageLogFull'), value: 'full' },
    { label: t('settings.usageLogErrors'), value: 'errors' },
    { label: t('settings.usageLogOff'), value: 'off' },
  ]
  const billingTierPolicyOptions = [
    { label: t('settings.billingTierPolicyActual'), value: 'actual' },
    { label: t('settings.billingTierPolicyRequested'), value: 'requested' },
  ]
  const streamFlushPolicyOptions = [
    { label: t('settings.streamFlushImmediate'), value: 'immediate' },
    { label: t('settings.streamFlushCoalesce'), value: 'coalesce' },
  ]
  const imageStorageBackendOptions = [
    { label: t('settings.imageStorageLocal'), value: 'local' },
    { label: t('settings.imageStorageS3'), value: 's3' },
  ]
  const normalizeLazySettingsForm = useCallback((settings: SystemSettings): SystemSettings => {
    const cacheNormalized = normalizeResponseCacheSettings(settings)
    const normalized = {
      ...cacheNormalized,
      codex_plan_model_allowlists: cacheNormalized.codex_plan_model_allowlists ?? {},
      codex_model_auto_sync_mode: cacheNormalized.codex_model_auto_sync_mode ?? 'off',
      codex_images_main_model: cacheNormalized.codex_images_main_model ?? '',
      codex_images_native_enabled: cacheNormalized.codex_images_native_enabled ?? false,
      codex_ws_fallback_enabled: cacheNormalized.codex_ws_fallback_enabled ?? true,
      codex_ws_fallback_respect_retry_after: cacheNormalized.codex_ws_fallback_respect_retry_after ?? true,
      codex_ws_fallback_session_on_426: cacheNormalized.codex_ws_fallback_session_on_426 ?? true,
      codex_ws_fallback_cooldown_seconds: cacheNormalized.codex_ws_fallback_cooldown_seconds ?? 300,
      persistent_first_token_timeout_seconds: cacheNormalized.persistent_first_token_timeout_seconds ?? 600,
      persistent_silence_exempt: cacheNormalized.persistent_silence_exempt ?? true,
      background_responses_enabled: cacheNormalized.background_responses_enabled ?? false,
      response_binding_ttl_hours: cacheNormalized.response_binding_ttl_hours ?? 25,
      codex_telemetry_enabled: cacheNormalized.codex_telemetry_enabled ?? false,
      codex_telemetry_timing_debug: cacheNormalized.codex_telemetry_timing_debug ?? false,
      billing_tier_policy: normalizeBillingTierPolicyValue(cacheNormalized.billing_tier_policy),
      first_token_mode: 'loose',
      models_list_read_max_bytes:
        Number.isFinite(cacheNormalized.models_list_read_max_bytes) && cacheNormalized.models_list_read_max_bytes >= MIB
          ? cacheNormalized.models_list_read_max_bytes
          : DEFAULT_MODELS_LIST_READ_MAX_BYTES,
    }
    if (!normalized.lazy_mode) {
      return normalized
    }
    return {
      ...normalized,
      auto_clean_full_usage: false,
    }
  }, [])
  const { channels: visibleChannels } = useVisibleChannels()
  const [settingsForm, setSettingsForm] = useState<SystemSettings>({
    site_name: 'CodexProxy',
    site_logo: '',
    background_image: '',
    background_opacity: 18,
    background_blur: 0,
    background_glass_opacity: 58,
    background_glass_blur: 5,
    max_concurrency: 2,
    global_rpm: 0,
    test_model: '',
    test_content: 'hi',
    test_concurrency: 50,
	    background_quiet_hours: [],
    background_refresh_interval_minutes: 2,
	    usage_probe_max_age_minutes: 10,
	    usage_probe_concurrency: 16,
	    usage_probe_responses_fallback_enabled: true,
	    recovery_probe_interval_minutes: 30,
    lazy_mode: false,
    codex_oauth_keepalive_enabled: false,
    claude_oauth_keepalive_enabled: false,
    pg_max_conns: 50,
    redis_pool_size: 30,
    auto_clean_unauthorized: false,
    auto_clean_rate_limited: false,
    auto_clean_error: false,
    auto_clean_expired: false,
    admin_secret: '',
    admin_auth_source: 'disabled',
    auto_clean_full_usage: false,
    proxy_pool_enabled: false,
    fast_scheduler_enabled: false,
    scheduler_engine: 'legacy',
    auto_reset_credits_on_exhaustion_enabled: false,
    auto_reset_credits_on_5h_exhaustion_enabled: false,
    auto_reset_credits_enabled: false,
    auto_reset_credits_before_expiry_min: 60,
    auto_activate_5h_window_enabled: false,
    codex_force_websocket: false,
    codex_plan_model_allowlists: {},
    codex_model_auto_sync_mode: 'off',
    codex_telemetry_enabled: false,
    codex_telemetry_timing_debug: false,
    codex_request_compression: true,
    codex_ws_weak_network_mode: false,
    codex_ws_keepalive_enabled: false,
    codex_ws_keepalive_interval_sec: 60,
    codex_ws_hide_upstream_errors: true,
    codex_ws_silent_retry_enabled: true,
    codex_ws_silent_max_retries: 2,
    codex_ws_fallback_enabled: true,
    codex_ws_fallback_respect_retry_after: true,
    codex_ws_fallback_session_on_426: true,
    codex_ws_fallback_cooldown_seconds: 300,
    codex_ws_size_router_enabled: true,
    codex_ws_busy_acquire_max_wait_sec: 30,
    codex_ws_busy_overflow_enabled: false,
    codex_ws_busy_patience_sec: 2,
    codex_ws_stateless_slots: 8,
    codex_ws_downstream_keepalive_slots: 8,
    github_token_configured: false,
    github_proxy_url: '',
    codex_overload_pause_enabled: false,
    codex_overload_threshold_percent: 20,
    codex_overload_pause_minutes: 30,
    codex_overload_window_minutes: 5,
    codex_continue_thinking_enabled: false,
    overflow_auto_compact_enabled: false,
    disable_chat_completions: false,
    compact_via_responses_enabled: false,
    codex_preflight_sse_passthrough_enabled: false,
    codex_continue_max_rounds: 8,
    utls_shutdown_timeout_minutes: 30,
    scheduler_mode: 'round_robin',
    affinity_mode: 'bounded',
    session_affinity_spread: false,
    session_slot_buffer_enabled: false,
    session_slot_buffer_seconds: 10,
    grok_affinity_mode: 'strict',
    grok_probe_enabled: false,
    grok_probe_interval_minutes: 30,
    grok_max_rate_limit_retries: 0,
    grok_follow_up_effort_enabled: false,
    grok_follow_up_tool_effort: 'medium',
    grok_follow_up_small_effort: 'low',
    grok_quality_guard_enabled: false,
    grok_quality_guard_max_attempts: 6,
    grok_quality_guard_hold_timeout_sec: 30,
    grok_quality_guard_on_exhausted: 'fail_closed',
    grok_quality_guard_account_cooldown_hours: 12,
    grok_oauth_client_id: '',
    max_retries: 2,
    max_rate_limit_retries: 1,
    retry_interval_ms: 0,
    transport_retry_policy: 'rotate',
    continuous_retry_enabled: false,
    continuous_retry_catch_all: false,
    continuous_retry_categories: ['transport', 'http_429', 'http_5xx', 'stream_error'],
    continuous_retry_status_codes: [],
    continuous_retry_error_codes: [],
    continuous_retry_max_duration_seconds: 600,
    codex_fingerprint_default_mode: 'off',
    allow_remote_migration: false,
    database_driver: 'postgres',
    database_label: 'PostgreSQL',
    cache_driver: 'redis',
    cache_label: 'Redis',
    response_cache_local_max_bytes: DEFAULT_RESPONSE_CACHE_TOTAL_BYTES,
    response_cache_local_max_entry_bytes: DEFAULT_RESPONSE_CACHE_ENTRY_BYTES,
    response_cache_reconstruct_max_bytes: DEFAULT_RESPONSE_CACHE_RECONSTRUCT_BYTES,
    response_cache_write_policy: 'always',
    response_cache_config_generation: 0,
    output_guard_enabled: false,
    output_guard_max_tool_argument_bytes: 262144,
    output_guard_max_tool_argument_deltas: 4096,
    output_guard_max_channel_bytes: 2097152,
    output_guard_max_request_bytes: 4194304,
    output_guard_config_generation: 0,
    relay_model_cooldown_mode: 'off',
    relay_model_cooldown_seconds: 2,
    relay_model_cooldown_backoff_enabled: false,
    oauth_model_cooldown_mode: 'adaptive',
    oauth_model_cooldown_seconds: 300,
    oauth_model_cooldown_backoff_enabled: true,
    oauth_unsupported_model_cooldown_seconds: 1800,
    model_mapping: '{}',
    codex_model_mapping: '{}',
    payload_rules: '{}',
    upstream_header_overrides: {},
    reasoning_effort_models: '[]',
    resin_url: '',
    resin_platform_name: '',
    prompt_filter_enabled: false,
    prompt_filter_mode: 'monitor',
    prompt_filter_threshold: 50,
    prompt_filter_strict_threshold: 90,
    prompt_filter_strict_terminal_enabled: false,
    prompt_filter_advanced_config: '{}',
    prompt_filter_log_matches: true,
    prompt_filter_max_text_length: 81920,
    prompt_filter_sensitive_words: '',
    prompt_filter_custom_patterns: '[]',
    prompt_filter_disabled_patterns: '[]',
    prompt_filter_review_enabled: false,
    prompt_filter_review_api_key: '',
    prompt_filter_review_api_key_configured: false,
    prompt_filter_review_base_url: 'https://api.openai.com',
    prompt_filter_review_model: 'omni-moderation-latest',
    prompt_filter_review_timeout_seconds: 10,
    prompt_filter_review_fail_closed: true,
    client_compat_mode: 'preserve',
    codex_min_cli_version: '0.160.0',
    codex_images_main_model: '',
    codex_images_native_enabled: false,
    codex_cli_version_sync_enabled: true,
    codex_cli_version_sync_interval_hours: 12,
    codex_user_agent_config: '{}',
    usage_log_mode: 'full',
    usage_log_batch_size: 200,
    usage_log_flush_interval_seconds: 5,
    stream_flush_policy: 'immediate',
    stream_flush_interval_ms: 20,
    first_token_mode: 'loose',
    first_token_timeout_seconds: 0,
    persistent_first_token_timeout_seconds: 600,
    persistent_silence_exempt: true,
    background_responses_enabled: false,
    response_binding_ttl_hours: 25,
    first_token_excludes_ws_acquire: false,
    billing_tier_policy: 'actual',
    models_list_read_max_bytes: DEFAULT_MODELS_LIST_READ_MAX_BYTES,
    show_full_usage_numbers: false,
    show_upstream_model_mismatch: true,
    public_key_usage_page_enabled: true,
    public_image_studio_page_enabled: true,
    public_account_portal_page_enabled: false,
    image_storage_backend: 'local',
    image_s3_endpoint: '',
    image_s3_region: '',
    image_s3_bucket: '',
    image_s3_access_key: '',
    image_s3_secret_key: '',
    image_s3_prefix: '',
    image_s3_force_path_style: false,
    auto_pause_5h_threshold: 0,
    auto_pause_7d_threshold: 0,
    auto_pause_5h_guard_band_percent: 5,
    auto_pause_5h_guard_concurrency: 1,
    smart_pacing_enabled: false,
    smart_pacing_min_concurrency: 1,
    smart_pacing_windows: '5h,7d',
    ignore_usage_limit_status: false,
  })
  const continuousRetryStatusCodesText = (settingsForm.continuous_retry_status_codes ?? []).join(',')
  const continuousRetryErrorCodesText = (settingsForm.continuous_retry_error_codes ?? []).join(',')
  const continuousRetryFineControlsDisabled = !settingsForm.continuous_retry_enabled || settingsForm.continuous_retry_catch_all
  const [continuousRetryStatusCodesDraft, setContinuousRetryStatusCodesDraft] = useState(continuousRetryStatusCodesText)
  const [continuousRetryErrorCodesDraft, setContinuousRetryErrorCodesDraft] = useState(continuousRetryErrorCodesText)
  const lazyModeActive = settingsForm.lazy_mode
  const responseCacheBudget = responseCacheBudgetFromSettings(settingsForm)
  const [savingSettings, setSavingSettings] = useState(false)
  const [autoSaveStatus, setAutoSaveStatus] = useState<AutoSaveStatus>('idle')
  // 服务端已确认的设置快照，用来算"手动保存字段还有几项没存"。自动保存路径按 key 局部合并，
  // 不能整份覆盖，否则一次开关自动保存会把其他还没点保存的文本改动一起标成已保存。
  const [persistedSettings, setPersistedSettings] = useState<SystemSettings | null>(null)
  const [headerDraft, setHeaderDraft] = useState<HeaderRow[] | null>(null)
  const headerRows = useMemo(
    () => headerDraft ?? Object.entries(settingsForm.upstream_header_overrides ?? {}),
    [headerDraft, settingsForm.upstream_header_overrides],
  )
  const headerUpdate = useMemo(
    () => prepareUpstreamHeaders(headerRows, settingsForm.upstream_header_overrides ?? {}),
    [headerRows, settingsForm.upstream_header_overrides],
  )
  const headerError = headerUpdate.error ? t(`settings.headers.${headerUpdate.error}`) : undefined
  const headersDirty = Boolean(headerUpdate.error || headerUpdate.overrides)
  const markPersisted = useCallback((patch: Partial<SystemSettings>) => {
    setPersistedSettings((current) => (current ? { ...current, ...patch } : current))
  }, [])
  const [responseCacheValidationError, setResponseCacheValidationError] = useState<ResponseCacheBudgetValidationError | null>(null)
  const responseCacheValidationMessage = responseCacheValidationError
    ? t(`settings.responseCache.validation.${responseCacheValidationError}`)
    : ''
  const outputGuardValidationMessage = useMemo(
    () => validateOutputGuardRanges({
      output_guard_max_tool_argument_bytes: settingsForm.output_guard_max_tool_argument_bytes,
      output_guard_max_tool_argument_deltas: settingsForm.output_guard_max_tool_argument_deltas,
      output_guard_max_channel_bytes: settingsForm.output_guard_max_channel_bytes,
      output_guard_max_request_bytes: settingsForm.output_guard_max_request_bytes,
    }, t) ?? validateOutputGuardHierarchy({
      output_guard_max_tool_argument_bytes: settingsForm.output_guard_max_tool_argument_bytes,
      output_guard_max_channel_bytes: settingsForm.output_guard_max_channel_bytes,
      output_guard_max_request_bytes: settingsForm.output_guard_max_request_bytes,
    }, t),
    [
      t,
      settingsForm.output_guard_max_tool_argument_bytes,
      settingsForm.output_guard_max_tool_argument_deltas,
      settingsForm.output_guard_max_channel_bytes,
      settingsForm.output_guard_max_request_bytes,
    ],
  )
  const [testingImageStorage, setTestingImageStorage] = useState(false)
  const [loadedAdminSecret, setLoadedAdminSecret] = useState('')
  const [modelList, setModelList] = useState<string[]>([])
  const [modelItems, setModelItems] = useState<ModelInfo[]>([])
  const [modelsLastSyncedAt, setModelsLastSyncedAt] = useState<string | undefined>()
  const [modelsSourceURL, setModelsSourceURL] = useState('')
  const [syncingModels, setSyncingModels] = useState(false)
  const [syncingCliVersion, setSyncingCliVersion] = useState(false)
  // GitHub token 只写不回显：草稿态独立于 settingsForm，提交后清空（issue #522）
  const [githubTokenDraft, setGithubTokenDraft] = useState('')
  const [syncedCliVersion, setSyncedCliVersion] = useState('')
  // 实际用于出站 UA 的版本(内置与同步取大);「设为同步版本」按钮以它为准,同步值过期/为空时不会把门槛设低
  const [effectiveCliVersion, setEffectiveCliVersion] = useState('')
  const [syncedAppBuilds, setSyncedAppBuilds] = useState({ desktop_mac: '', desktop_windows: '', vscode: '' })
  const [clientSyncErrors, setClientSyncErrors] = useState<Partial<Record<CodexClientSyncSource, string>>>({})
  const [codexClientVersions, setCodexClientVersions] = useState<CodexClientVersionTarget[]>([])
  const logoFileInputRef = useRef<HTMLInputElement>(null)
  const backgroundFileInputRef = useRef<HTMLInputElement>(null)
  const persistedBrandingRef = useRef<Partial<SiteBranding> | null>(null)
  const settingsFormRef = useRef(settingsForm)
  // 最后一次被服务器确认的设置快照（首次加载成功或自动/手动保存成功后更新）。
  // 键入型字段在 blur 提交前已同步进 settingsFormRef，自动保存失败若按该值
  // 回滚，会把从未被服务端接受的草稿留在界面上；回滚必须以本快照为准。
  const confirmedSettingsRef = useRef<SystemSettings | null>(null)
  const confirmedFieldVersionsRef = useRef<Record<string, number>>({})
  const autoSavePendingCountRef = useRef(0)
  const autoSaveFieldVersionsRef = useRef<Record<string, number>>({})
  const autoSaveStatusTimerRef = useRef<number | null>(null)
  const continuousRetrySaveQueueRef = useRef(createContinuousRetrySaveQueue())
  const { toast, showToast } = useToast()
  // 邀请引导开关走独立端点(system_settings.invite_guide_config),不进主设置
  // 表单——那条 UPSERT 的占位符已经排到 $119,每加一列都要整体顺移。
  // null 表示还没加载出来,此时开关不渲染,避免先闪一个错误的默认态。
  const [inviteGuideEnabled, setInviteGuideEnabled] = useState<boolean | null>(null)

  useEffect(() => {
    let cancelled = false
    void api.getInviteGuideSettings()
      .then((res) => { if (!cancelled) setInviteGuideEnabled(res.enabled) })
      .catch(() => undefined)
    return () => { cancelled = true }
  }, [])

  // 乐观更新 + 失败回滚：开关是本地独立状态，写失败必须回到真实值，
  // 否则界面显示开着、后端其实是关的。
  const saveInviteGuideEnabled = async (next: boolean) => {
    const previous = inviteGuideEnabled
    setInviteGuideEnabled(next)
    try {
      await api.updateInviteGuideSettings(next)
      showToast(t('settings.autoSaved'), 'success', AUTO_SAVE_TOAST_MS)
    } catch (error) {
      setInviteGuideEnabled(previous)
      showToast(getErrorMessage(error), 'error')
    }
  }

  useEffect(() => {
    settingsFormRef.current = settingsForm
  }, [settingsForm])

  useEffect(() => {
    setContinuousRetryStatusCodesDraft(continuousRetryStatusCodesText)
  }, [continuousRetryStatusCodesText])

  useEffect(() => {
    setContinuousRetryErrorCodesDraft(continuousRetryErrorCodesText)
  }, [continuousRetryErrorCodesText])

  useEffect(() => {
    return () => {
      if (autoSaveStatusTimerRef.current) {
        window.clearTimeout(autoSaveStatusTimerRef.current)
      }
    }
  }, [])

  const commitSettingsForm = useCallback(
    (next: SystemSettings) => {
      const normalized = normalizeLazySettingsForm(next)
      settingsFormRef.current = normalized
      setSettingsForm(normalized)
      return normalized
    },
    [normalizeLazySettingsForm],
  )

  const scheduleAutoSaveStatusReset = useCallback(() => {
    if (autoSaveStatusTimerRef.current) {
      window.clearTimeout(autoSaveStatusTimerRef.current)
    }
    autoSaveStatusTimerRef.current = window.setTimeout(() => {
      setAutoSaveStatus((status) => (status === 'saved' ? 'idle' : status))
      autoSaveStatusTimerRef.current = null
    }, AUTO_SAVE_STATUS_RESET_MS)
  }, [])

  const finishAutoSaveRequest = useCallback((status: Exclude<AutoSaveStatus, 'idle' | 'saving'>) => {
    autoSavePendingCountRef.current = Math.max(0, autoSavePendingCountRef.current - 1)
    if (autoSavePendingCountRef.current > 0) {
      setAutoSaveStatus('saving')
      return
    }
    setAutoSaveStatus(status)
    if (status === 'saved') {
      scheduleAutoSaveStatusReset()
    }
  }, [scheduleAutoSaveStatusReset])

  const autoSaveSettingsPatch = useCallback(async (patch: Partial<SystemSettings>) => {
    const patchKeys = Object.keys(patch) as Array<keyof SystemSettings>
    if (patchKeys.length === 0) return true

    const previous = settingsFormRef.current
    const optimistic = commitSettingsForm({
      ...previous,
      ...patch,
    })
    markPersisted(getSettingsPatchValues(optimistic, patchKeys))
    const requestedVersions: Record<string, number> = {}

    for (const key of patchKeys) {
      const fieldKey = String(key)
      const nextVersion = (autoSaveFieldVersionsRef.current[fieldKey] ?? 0) + 1
      autoSaveFieldVersionsRef.current[fieldKey] = nextVersion
      requestedVersions[fieldKey] = nextVersion
    }

    autoSavePendingCountRef.current += 1
    if (autoSaveStatusTimerRef.current) {
      window.clearTimeout(autoSaveStatusTimerRef.current)
      autoSaveStatusTimerRef.current = null
    }
    setAutoSaveStatus('saving')

    try {
      const updated = await api.updateSettings(getSettingsPatchValues(optimistic, patchKeys))
      // 本次请求提交的字段已被服务器确认；记录到快照里，"最后一次服务器确认
      // 的设置"才能作为后续失败的可靠回滚目标。
      // 为每个字段检查版本：若同一字段有更新版本的响应已提前到达，旧响应不应覆盖新基线。
      const mergedConfirmedState = mergeConfirmedSettingsWithVersions(
        confirmedSettingsRef.current,
        confirmedFieldVersionsRef.current,
        getSettingsPatchValues(updated, patchKeys),
        requestedVersions,
      )
      const confirmedWithGeneration = mergedConfirmedState.confirmed && typeof updated.output_guard_config_generation === 'number'
        ? {
            ...mergedConfirmedState.confirmed,
            output_guard_config_generation: Math.max(
              mergedConfirmedState.confirmed.output_guard_config_generation || 0,
              updated.output_guard_config_generation,
            ),
          }
        : mergedConfirmedState.confirmed
      confirmedSettingsRef.current = confirmedWithGeneration
      confirmedFieldVersionsRef.current = mergedConfirmedState.confirmedVersions
      const mergeKeys = patchKeys.filter((key) => {
        const fieldKey = String(key)
        return autoSaveFieldVersionsRef.current[fieldKey] === requestedVersions[fieldKey]
      })
      const currentSettings = settingsFormRef.current
      const responseCacheRequest = patchKeys.some(isResponseCacheBudgetKey)
      const mergedResponseCacheGeneration = responseCacheRequest
        ? mergeResponseCacheGeneration(
            currentSettings.response_cache_config_generation,
            updated.response_cache_config_generation,
          )
        : currentSettings.response_cache_config_generation
      const outputGuardRequest = patchKeys.some(
        (key) => OUTPUT_GUARD_KEYS.includes(key as (typeof OUTPUT_GUARD_KEYS)[number]),
      )
      const mergedOutputGuardGeneration = outputGuardRequest && typeof updated.output_guard_config_generation === 'number'
        ? Math.max(currentSettings.output_guard_config_generation || 0, updated.output_guard_config_generation)
        : currentSettings.output_guard_config_generation
      if (
        mergeKeys.length > 0
        || mergedResponseCacheGeneration !== currentSettings.response_cache_config_generation
        || mergedOutputGuardGeneration !== currentSettings.output_guard_config_generation
      ) {
        commitSettingsForm({
          ...currentSettings,
          ...getSettingsPatchValues(updated, mergeKeys),
          ...(responseCacheRequest
            ? { response_cache_config_generation: mergedResponseCacheGeneration }
            : {}),
          ...(outputGuardRequest
            ? { output_guard_config_generation: mergedOutputGuardGeneration }
            : {}),
        })
        markPersisted(getSettingsPatchValues(updated, mergeKeys))
      }
      const autoSaveSuccessMessage = updated.expired_cleaned && updated.expired_cleaned > 0
        ? `${t('settings.autoSaved')} · ${t('settings.expiredCleanedResult', { count: updated.expired_cleaned })}`
        : t('settings.autoSaved')
      showToast(autoSaveSuccessMessage, 'success', AUTO_SAVE_TOAST_MS)
      finishAutoSaveRequest('saved')
      return true
    } catch (error) {
      const rollbackKeys = patchKeys.filter((key) => {
        const fieldKey = String(key)
        return autoSaveFieldVersionsRef.current[fieldKey] === requestedVersions[fieldKey]
      })
      if (rollbackKeys.length > 0) {
        // 回滚到最后的服务器确认值，而不是提交前的表单值：键入型字段在 blur
        // 提交前就把草稿写进了 settingsFormRef，那个值从未被服务端接受。
        const rollbackValues = resolveAutoSaveRollbackValues(
          confirmedSettingsRef.current,
          previous,
          rollbackKeys,
        )
        commitSettingsForm({
          ...settingsFormRef.current,
          ...rollbackValues,
        })
        markPersisted(rollbackValues)
      }
      const message = getErrorMessage(error)
      showToast(`${t('settings.autoSaveFailed')}: ${message}`, 'error')
      finishAutoSaveRequest('error')
      return false
    }
  }, [commitSettingsForm, finishAutoSaveRequest, showToast, t])

  // 字节上限输入框的 blur 提交：展示单位值没变时不做任何写入，并保留持久化的
  // 原始字节值，避免把 131073 这类非整倍数值舍入成 131072。基准取持久化快照
  // 而不是当前表单值——键入时表单已经变成换算后的新字节值了。
  const commitByteLimitField = useCallback((
    field: ByteLimitField,
    submittedUnits: number,
    bytesPerUnit: number,
  ) => {
    const decision = resolveByteLimitCommit(
      persistedSettings?.[field],
      submittedUnits,
      bytesPerUnit,
    )
    if (!decision.submit) {
      if (settingsFormRef.current[field] !== decision.bytes) {
        commitSettingsForm({ ...settingsFormRef.current, [field]: decision.bytes })
      }
      return
    }
    void autoSaveSettingsPatch({ [field]: decision.bytes })
  }, [autoSaveSettingsPatch, commitSettingsForm, persistedSettings])

  const autoSaveContinuousRetryPatch = useCallback((patch: Partial<SystemSettings>) => {
    return continuousRetrySaveQueueRef.current(() => autoSaveSettingsPatch(patch))
  }, [autoSaveSettingsPatch])

  const autoSaveBooleanField = useCallback((field: keyof SystemSettings, value: boolean, extraPatch: Partial<SystemSettings> = {}) => {
    void autoSaveSettingsPatch({
      ...extraPatch,
      [field]: value,
    } as Partial<SystemSettings>)
  }, [autoSaveSettingsPatch])

  const autoSaveStringField = useCallback((field: keyof SystemSettings, value: string, extraPatch: Partial<SystemSettings> = {}) => {
    void autoSaveSettingsPatch({
      ...extraPatch,
      [field]: value,
    } as Partial<SystemSettings>)
  }, [autoSaveSettingsPatch])

  // ===== Antigravity OAuth client 配置(草稿态 + 显式保存;secret 不回显,留空 = 沿用已保存值) =====
  const [agOAuthDraft, setAgOAuthDraft] = useState<{ rows: AntigravityOAuthClientSetting[]; activeKey: string } | null>(null)
  const [agOAuthSaving, setAgOAuthSaving] = useState(false)
  const agOAuthServer = useMemo(() => ({
    rows: (settingsForm.antigravity_oauth_clients ?? []).map(client => ({ ...client, client_secret: '' })),
    activeKey: settingsForm.antigravity_oauth_client_key ?? '',
  }), [settingsForm.antigravity_oauth_clients, settingsForm.antigravity_oauth_client_key])
  const agOAuth = agOAuthDraft ?? agOAuthServer
  const agOAuthDirty = agOAuthDraft !== null
  const updateAgOAuthRow = (index: number, patch: Partial<AntigravityOAuthClientSetting>) => {
    setAgOAuthDraft({
      ...agOAuth,
      rows: agOAuth.rows.map((row, i) => (i === index ? { ...row, ...patch } : row)),
    })
  }
  const removeAgOAuthRow = (index: number) => {
    setAgOAuthDraft({ ...agOAuth, rows: agOAuth.rows.filter((_, i) => i !== index) })
  }
  const addAgOAuthRow = () => {
    setAgOAuthDraft({
      ...agOAuth,
      rows: [...agOAuth.rows, { key: '', client_id: '', client_secret: '', has_secret: false }],
    })
  }
  const saveAgOAuth = async () => {
    setAgOAuthSaving(true)
    try {
      const activeKey = agOAuth.activeKey.trim().toLowerCase()
      const updated = await api.updateSettings({
        antigravity_oauth_clients: agOAuth.rows.map(row => ({
          key: row.key.trim().toLowerCase(),
          client_id: row.client_id.trim(),
          client_secret: (row.client_secret ?? '').trim(),
        })),
        // 活跃 key 指向的条目被删掉时自动回落「第一个」,避免整次保存被后端校验拒绝。
        antigravity_oauth_client_key: agOAuth.rows.some(row => row.key.trim().toLowerCase() === activeKey) ? activeKey : '',
      })
      const agOAuthPatch: Partial<SystemSettings> = {
        antigravity_oauth_clients: updated.antigravity_oauth_clients,
        antigravity_oauth_client_key: updated.antigravity_oauth_client_key,
        antigravity_oauth_env_clients: updated.antigravity_oauth_env_clients,
        antigravity_oauth_client_key_env_override: updated.antigravity_oauth_client_key_env_override,
        antigravity_oauth_active_key_effective: updated.antigravity_oauth_active_key_effective,
        antigravity_oauth_using_builtin: updated.antigravity_oauth_using_builtin,
        antigravity_oauth_builtin_client: updated.antigravity_oauth_builtin_client,
      }
      commitSettingsForm({ ...settingsFormRef.current, ...agOAuthPatch })
      markPersisted(agOAuthPatch)
      setAgOAuthDraft(null)
      showToast(t('settings.antigravityOAuth.saved'), 'success')
    } catch (error) {
      showToast(`${t('settings.antigravityOAuth.saveFailed')}: ${getErrorMessage(error)}`, 'error')
    } finally {
      setAgOAuthSaving(false)
    }
  }

  const updateResponseCacheBudget = (
    field: keyof ResponseCacheBudgetMiB,
    value: number,
  ) => {
    const next = {
      ...responseCacheBudgetFromSettings(settingsFormRef.current),
      [field]: value,
    }
    setResponseCacheValidationError(validateResponseCacheBudget(next))
    commitSettingsForm({
      ...settingsFormRef.current,
      ...responseCacheBudgetFieldPatch(field, value),
    })
  }

  const commitResponseCacheBudget = (
    field: keyof ResponseCacheBudgetMiB,
    value: number,
  ) => {
    const next = {
      ...responseCacheBudgetFromSettings(settingsFormRef.current),
      [field]: value,
    }
    const validationError = validateResponseCacheBudget(next)
    setResponseCacheValidationError(validationError)
    if (validationError) {
      showToast(t(`settings.responseCache.validation.${validationError}`), 'error')
      return
    }
    void autoSaveSettingsPatch(buildResponseCacheBudgetPatch(next))
  }

  const loadSettingsData = useCallback(async () => {
    const [health, settings, modelsResp] = await Promise.all([api.getHealth(), api.getSettings(), api.getModels()])
    setPersistedSettings(commitSettingsForm(settings))
    // commitSettingsForm 已把归一化后的加载结果同步进 settingsFormRef。
    confirmedSettingsRef.current = settingsFormRef.current
    const branding = {
      site_name: settings.site_name,
      site_logo: settings.site_logo,
      background_image: settings.background_image,
      background_opacity: settings.background_opacity,
      background_blur: settings.background_blur,
      background_glass_opacity: settings.background_glass_opacity,
      background_glass_blur: settings.background_glass_blur,
    }
    persistedBrandingRef.current = branding
    applyBranding(branding)
    setLoadedAdminSecret(settings.admin_secret ?? '')
    setSyncedCliVersion(settings.codex_synced_cli_version ?? '')
    setEffectiveCliVersion(settings.codex_effective_cli_version ?? '')
    setSyncedAppBuilds({
      desktop_mac: settings.codex_synced_desktop_mac_build ?? '',
      desktop_windows: settings.codex_synced_desktop_windows_build ?? '',
      vscode: settings.codex_synced_vscode_build ?? '',
    })
    setCodexClientVersions(settings.codex_client_versions ?? [])
    setModelList(modelsResp.models ?? [])
    setModelItems(modelsResp.items ?? [])
    setModelsLastSyncedAt(modelsResp.last_synced_at)
    setModelsSourceURL(modelsResp.source_url ?? '')
    return {
      health,
    }
  }, [applyBranding, commitSettingsForm])

  const { data, loading, error, reload } = useDataLoader<{
    health: HealthResponse | null
  }>({
    initialData: {
      health: null,
    },
    load: loadSettingsData,
  })

  const handleSaveSettings = async () => {
    if (headerError) {
      showToast(`${t('settings.headers.title')} · ${headerError}`, 'error')
      return
    }
    const normalized = normalizeLazySettingsForm(settingsForm)
    const validationError = validateResponseCacheBudget(responseCacheBudgetFromSettings(normalized))
    setResponseCacheValidationError(validationError)
    if (validationError) {
      showToast(t(`settings.responseCache.validation.${validationError}`), 'error')
      return
    }
    setSavingSettings(true)
    try {
      const adminSecretChanged = settingsForm.admin_auth_source !== 'env' && settingsForm.admin_secret !== loadedAdminSecret
      const payload: Partial<SystemSettings> = omitOutputGuardFields(buildWritableSettingsPayload(normalized))
      // Prompt inspection and its rules are edited on their own page, never by a full-form snapshot.
      for (const key of Object.keys(payload)) {
        if (key.startsWith('prompt_filter_') || key.startsWith('prompt_request_recording_')) Reflect.deleteProperty(payload, key)
      }
      // Plan rules have their own Save button. A full-form save must not replay a stale rule map.
      delete payload.codex_plan_model_allowlists
      delete payload.codex_model_auto_sync_mode
      if (headerUpdate.overrides) payload.upstream_header_overrides = headerUpdate.overrides
      else delete payload.upstream_header_overrides
      // 失控防护字段只走自动保存：整表单提交会把手动打开页面时读到的陈旧快照
      // 连同新 generation 一起上送，可能覆盖其他管理员刚改过、甚至刚关闭的 guard。
      const updated = await api.updateSettings(payload)
      // 手动保存成功后以服务器响应更新表单，但必须保留当前本地的 guard 字段，
      // 防止保存期间或之前通过 autosave 生效的新 guard 值被手动响应里的旧 guard 字段冲回。
      const safeMerged = preserveOutputGuardFields(updated, settingsFormRef.current)
      setPersistedSettings(commitSettingsForm(safeMerged))
      setHeaderDraft(null)
      // 手动保存同样刷新"最后一次服务器确认"快照，后续自动保存失败时不会
      // 回滚到这次手动保存之前的旧值。这里只把非 guard 字段从表单复制到确认快照；
      // 若响应中的 generation 大于确认快照，则同步采纳服务器 guard 字段与 generation，
      // 否则保留确认快照中已有的 guard 字段，避免把在途 autosave 的未确认 guard 值带进快照。
      confirmedSettingsRef.current = preserveConfirmedGuardFields(settingsFormRef.current, confirmedSettingsRef.current, updated)
      const branding = {
        site_name: updated.site_name,
        site_logo: updated.site_logo,
        background_image: updated.background_image,
        background_opacity: updated.background_opacity,
        background_blur: updated.background_blur,
        background_glass_opacity: updated.background_glass_opacity,
        background_glass_blur: updated.background_glass_blur,
      }
      persistedBrandingRef.current = branding
      applyBranding(branding)
      setLoadedAdminSecret(updated.admin_secret ?? '')
      if (updated.admin_auth_source !== 'env') {
        setAdminKey(updated.admin_secret ?? '')
      }
      if (adminSecretChanged) {
        resetAdminAuthState()
        return
      }
      if (updated.expired_cleaned && updated.expired_cleaned > 0) {
        showToast(t('settings.expiredCleanedResult', { count: updated.expired_cleaned }))
      } else {
        showToast(t('settings.saveSuccess'))
      }
    } catch (error) {
      showToast(`${t('settings.saveFailed')}: ${getErrorMessage(error)}`, 'error')
    } finally {
      setSavingSettings(false)
    }
  }

  useEffect(() => {
    if (!persistedBrandingRef.current) return
    applyBranding({
      site_name: settingsForm.site_name,
      site_logo: settingsForm.site_logo,
      background_image: settingsForm.background_image,
      background_opacity: settingsForm.background_opacity,
      background_blur: settingsForm.background_blur,
      background_glass_opacity: settingsForm.background_glass_opacity,
      background_glass_blur: settingsForm.background_glass_blur,
    })
  }, [
    applyBranding,
    settingsForm.site_name,
    settingsForm.site_logo,
    settingsForm.background_image,
    settingsForm.background_opacity,
    settingsForm.background_blur,
    settingsForm.background_glass_opacity,
    settingsForm.background_glass_blur,
  ])

  useEffect(() => {
    return () => {
      if (persistedBrandingRef.current) {
        applyBranding(persistedBrandingRef.current)
      }
    }
  }, [applyBranding])

  const handleSiteLogoUpload = async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0]
    event.target.value = ''
    if (!file) return
    const mimeType = getSiteLogoMimeType(file)
    if (!mimeType) {
      showToast(t('settings.siteLogoInvalidType'), 'error')
      return
    }

    try {
      const result = file.size <= SITE_LOGO_MAX_BYTES
        ? await readFileAsDataURL(file)
        : await compressSiteLogoFile(file, mimeType)
      if (dataURLByteLength(result) > SITE_LOGO_MAX_BYTES) {
        showToast(t('settings.siteLogoTooLarge'), 'error')
        return
      }
      setSettingsForm((f) => ({ ...f, site_logo: result }))
      if (file.size > SITE_LOGO_MAX_BYTES) {
        showToast(t('settings.siteLogoCompressed', { size: formatBytesKB(dataURLByteLength(result)) }))
      }
    } catch {
      showToast(t('settings.siteLogoCompressionFailed'), 'error')
    }
  }

  const handleBackgroundImageUpload = async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0]
    event.target.value = ''
    if (!file) return
    const mimeType = getBackgroundImageMimeType(file)
    if (!mimeType) {
      showToast(t('settings.backgroundImageInvalidType'), 'error')
      return
    }
    const maxBytes = mimeType === 'video/mp4' ? BACKGROUND_VIDEO_UPLOAD_MAX_BYTES : BACKGROUND_IMAGE_UPLOAD_MAX_BYTES
    if (file.size > maxBytes) {
      showToast(t(mimeType === 'video/mp4' ? 'settings.backgroundVideoTooLarge' : 'settings.backgroundImageTooLarge'), 'error')
      return
    }

    try {
      const uploaded = await api.uploadBackground(file)
      setSettingsForm((f) => ({
        ...f,
        background_image: uploaded.url,
        background_opacity: f.background_opacity || 18,
      }))
      showToast(t('settings.backgroundImageUploaded'))
    } catch (err) {
      showToast(getErrorMessage(err) || t('settings.backgroundImageUploadFailed'), 'error')
    }
  }

  const handleTestImageStorage = async () => {
    setTestingImageStorage(true)
    try {
      const result = await api.testImageStorageConnection({
        endpoint: settingsForm.image_s3_endpoint,
        region: settingsForm.image_s3_region,
        bucket: settingsForm.image_s3_bucket,
        access_key: settingsForm.image_s3_access_key,
        secret_key: settingsForm.image_s3_secret_key,
        prefix: settingsForm.image_s3_prefix,
        force_path_style: settingsForm.image_s3_force_path_style,
      })
      showToast(t('settings.imageS3TestSuccess', { bucket: result.bucket }))
    } catch (error) {
      showToast(`${t('settings.imageS3TestFailed')}: ${getErrorMessage(error)}`, 'error')
    } finally {
      setTestingImageStorage(false)
    }
  }

  const handleSyncCliVersion = async () => {
    setSyncingCliVersion(true)
    setClientSyncErrors({})
    try {
      const result = await api.syncCodexClientVersions()
      setSyncedCliVersion(result.cli.synced_version || '')
      setEffectiveCliVersion(result.cli.effective_version)
      setSyncedAppBuilds({
        desktop_mac: result.desktop_mac.effective_version,
        desktop_windows: result.desktop_windows.effective_version,
        vscode: result.vscode.effective_version,
      })
      const errors: Partial<Record<CodexClientSyncSource, string>> = {}
      for (const source of CODEX_CLIENT_SYNC_SOURCES) {
        const error = result[source.key].error
        if (error) errors[source.key] = error
      }
      setClientSyncErrors(errors)
      try {
        const settings = await api.getSettings()
        setCodexClientVersions(overlayCodexClientSyncFailures(settings.codex_client_versions ?? [], result))
      } catch {
        // 同步本身已成功；面板沿用旧数据，下次加载设置时刷新。
      }
      const failed = Object.keys(errors).length > 0
      showToast(failed ? t('settings.clientVersionSyncPartial') : t('settings.clientVersionSyncSuccess'), failed ? 'error' : 'success')
    } catch (error) {
      showToast(`${t('settings.cliVersionSyncFailed')}: ${getErrorMessage(error)}`, 'error')
    } finally {
      setSyncingCliVersion(false)
    }
  }

  const handleSyncModels = async () => {
    setSyncingModels(true)
    try {
      const result = await api.syncModels()
      setModelList(result.models ?? [])
      setModelItems(result.items ?? [])
      setModelsLastSyncedAt(result.last_synced_at)
      setModelsSourceURL(result.source_url ?? '')
      showToast(t('settings.modelsSyncSuccess', {
        added: result.added,
        updated: result.updated,
        skipped: result.skipped?.length ?? 0,
        removed: result.removed?.length ?? 0,
      }))
    } catch (error) {
      showToast(`${t('settings.modelsSyncFailed')}: ${getErrorMessage(error)}`, 'error')
    } finally {
      setSyncingModels(false)
    }
  }

  const { health } = data
  const isExternalDatabase = settingsForm.database_driver === 'postgres'
  const isExternalCache = settingsForm.cache_driver === 'redis'
  const showConnectionPool = isExternalDatabase || isExternalCache
  // Resin 生效与否以后端摘要为准(保存后随响应刷新),不按表单里未保存的草稿猜。
  const codexEgress = persistedSettings?.codex_egress
  const resinActive = Boolean(codexEgress?.resin_enabled)
  const canConfigureRemoteMigration = settingsForm.admin_auth_source === 'env' || settingsForm.admin_secret.trim() !== ''
  const saveButtonLabel = savingSettings ? t('common.saving') : t('settings.saveSettings')
  const siteLogoPreview = sanitizeBrandingLogo(settingsForm.site_logo) || defaultLogo
  const backgroundImagePreview = sanitizeBrandingImage(settingsForm.background_image)
  const backgroundIsVideo = isBrandingVideo(backgroundImagePreview)
  const visibleModelItems = useMemo(() => {
    if (modelItems.length > 0) {
      return modelItems
    }
    return modelList.map((id) => ({
      id,
      enabled: true,
      category: id.includes('image') ? 'image' : 'codex',
      source: 'builtin',
      pro_only: id === 'gpt-5.3-codex-spark',
      api_key_auth_available: !['gpt-5.5', 'gpt-5.6-sol', 'gpt-5.6-terra', 'gpt-5.6-luna', 'gpt-6-astra', 'gpt-6-sol', 'gpt-6-luna'].includes(id),
    }))
  }, [modelItems, modelList])
  const codexModelOptions = visibleModelItems
    .filter((model) =>
      model.enabled &&
      !model.id.includes('(') &&
      !model.id.includes(')')
    )
    .map((model) => ({ label: model.id, value: model.id }))
  const textModelOptions = visibleModelItems
    .filter((model) =>
      model.enabled &&
      model.category !== 'image' &&
      !model.id.includes('image') &&
      !model.id.includes('(') &&
      !model.id.includes(')')
    )
    .map((model) => ({ label: model.id, value: model.id }))
  const imagesDefaultMainModel = settingsForm.codex_images_default_main_model || 'gpt-5.6-luna'
  const imagesMainModelOptions = [
    { value: '', label: t('settings.codexImagesDefault', { model: imagesDefaultMainModel }) },
    ...textModelOptions,
  ]
  if (settingsForm.codex_images_main_model && !imagesMainModelOptions.some((option) => option.value === settingsForm.codex_images_main_model)) {
    imagesMainModelOptions.push({ value: settingsForm.codex_images_main_model, label: settingsForm.codex_images_main_model })
  }
  const modelsLastSyncedLabel = modelsLastSyncedAt ? formatBeijingTime(modelsLastSyncedAt) : t('settings.modelsNeverSynced')
  const modelsSourceLabel = modelsSourceURL || 'https://developers.openai.com/codex/models'
  const anthropicMappingEntries = useMemo(
    () => parseModelMappingEntries(settingsForm.model_mapping, defaultClaudeModelMappingEntries),
    [defaultClaudeModelMappingEntries, settingsForm.model_mapping],
  )
  const codexMappingEntries = useMemo(
    () => parseModelMappingEntries(settingsForm.codex_model_mapping),
    [settingsForm.codex_model_mapping],
  )
  const reasoningEffortAliases = useMemo(
    () => parseReasoningEffortModelEntries(settingsForm.reasoning_effort_models).map(reasoningEffortAlias).filter(Boolean),
    [settingsForm.reasoning_effort_models],
  )
  const payloadRuleCount = useMemo(
    () => countPayloadRules(settingsForm.payload_rules),
    [settingsForm.payload_rules],
  )
  const payloadRuleGroupLabels = useMemo(() => {
    try {
      const parsed = JSON.parse(settingsForm.payload_rules || '{}') as Record<string, unknown>
      return PAYLOAD_RULE_GROUPS.flatMap((group) => {
        const rules = parsed[group]
        return Array.isArray(rules) && rules.length > 0 ? [`${group} ×${rules.length}`] : []
      })
    } catch {
      return []
    }
  }, [settingsForm.payload_rules])
  const showInitialSkeleton = loading && !health
  const codexUserAgentConfig = useMemo(
    () => parseCodexUserAgentConfig(settingsForm.codex_user_agent_config),
    [settingsForm.codex_user_agent_config],
  )
  const updateCodexUserAgentConfig = useCallback((patch: Partial<CodexUserAgentConfig>) => {
    setSettingsForm((form) => {
      const current = parseCodexUserAgentConfig(form.codex_user_agent_config)
      return {
        ...form,
        codex_user_agent_config: serializeCodexUserAgentConfig({ ...current, ...patch }),
      }
    })
  }, [])
  const saveCodexUserAgentConfig = useCallback(() => {
    void autoSaveSettingsPatch({ codex_user_agent_config: settingsForm.codex_user_agent_config })
  }, [autoSaveSettingsPatch, settingsForm.codex_user_agent_config])
  // 下拉/分段控件没有 blur,改完直接落库;从 ref 取最新表单避免闭包里的旧值。
  const patchAndSaveCodexUserAgentConfig = useCallback((patch: Partial<CodexUserAgentConfig>) => {
    const current = parseCodexUserAgentConfig(settingsFormRef.current.codex_user_agent_config)
    void autoSaveSettingsPatch({ codex_user_agent_config: serializeCodexUserAgentConfig({ ...current, ...patch }) })
  }, [autoSaveSettingsPatch])
  // 形态目录与出站身份预览都由后端算,前端不复制 UA 拼装/版本配对规则。
  const [codexUACatalog, setCodexUACatalog] = useState<CodexUserAgentCatalog | null>(null)
  const [codexUAPreview, setCodexUAPreview] = useState<CodexUserAgentPreview | null>(null)
  const [codexUAPreviewError, setCodexUAPreviewError] = useState('')
  useEffect(() => {
    let cancelled = false
    api.getCodexUserAgentCatalog()
      .then((catalog) => { if (!cancelled) setCodexUACatalog(catalog) })
      .catch(() => { /* 目录拉不到只影响预设候选,表单仍可自由填写 */ })
    return () => { cancelled = true }
  }, [])
  useEffect(() => {
    let cancelled = false
    const timer = window.setTimeout(() => {
      api.previewCodexUserAgent({
        config: settingsForm.codex_user_agent_config,
        client_compat_mode: settingsForm.client_compat_mode,
        codex_min_cli_version: settingsForm.codex_min_cli_version,
      })
        .then((preview) => {
          if (cancelled) return
          setCodexUAPreview(preview)
          setCodexUAPreviewError('')
        })
        .catch((err: unknown) => {
          if (cancelled) return
          setCodexUAPreview(null)
          setCodexUAPreviewError(err instanceof Error ? err.message : String(err))
        })
    }, 250)
    return () => {
      cancelled = true
      window.clearTimeout(timer)
    }
  }, [settingsForm.codex_user_agent_config, settingsForm.client_compat_mode, settingsForm.codex_min_cli_version, codexClientVersions])
  const codexUAMode: 'single' | 'pool' = codexUserAgentConfig.mode === 'pool' ? 'pool' : 'single'
  const codexUAKind: CodexUAKind = CODEX_UA_KINDS.includes(codexUserAgentConfig.client_kind as CodexUAKind)
    ? (codexUserAgentConfig.client_kind as CodexUAKind)
    : inferCodexUAKind(codexUserAgentConfig.client_name)
  const codexUAKindSpec = codexUACatalog?.kinds.find((kind) => kind.kind === codexUAKind) ?? null
  const codexUAAppFollowsCLI = codexUAKindSpec ? codexUAKindSpec.app_follows_cli : codexUAKind === 'codex-tui' || codexUAKind === 'codex-exec'
  const codexUARawActive = Boolean(codexUserAgentConfig.raw_user_agent?.trim())
  const codexUADefaultPoolMix = codexUACatalog?.default_pool_mix ?? CODEX_UA_FALLBACK_POOL_MIX
  const codexUAKindLabel = useCallback((kind: CodexUAKind) => {
    switch (kind) {
      case 'codex-desktop': return t('settings.codexUAKindDesktop')
      case 'codex-vscode': return t('settings.codexUAKindVscode')
      case 'codex-exec': return t('settings.codexUAKindExec')
      case 'custom': return t('settings.codexUAKindCustom')
      default: return t('settings.codexUAKindTui')
    }
  }, [t])
  const codexUAKindOptions = useMemo(() => CODEX_UA_KINDS.map((kind) => ({ label: codexUAKindLabel(kind), value: kind })), [codexUAKindLabel])
  const codexUAModeOptions = useMemo(() => [
    { label: t('settings.codexUAModeSingle'), value: 'single' as const },
    { label: t('settings.codexUAModePool'), value: 'pool' as const },
  ], [t])
  const selectCodexUAKind = useCallback((kind: CodexUAKind) => {
    patchAndSaveCodexUserAgentConfig({
      client_kind: kind,
      client_name: '',
      client_version: '',
      app_name: '',
      app_version: '',
      os_name: '',
      os_version: '',
      arch: '',
      terminal: '',
    })
  }, [patchAndSaveCodexUserAgentConfig])
  const codexUAPlatformKey = (osName: string, osVersion: string, arch: string) => `${osName}|${osVersion}|${arch}`
  const codexUAPlatformOptions = useMemo(() => {
    const options = (codexUAKindSpec?.platforms ?? []).map((platform) => ({
      label: `${platform.os_name} ${platform.os_version} · ${platform.arch}`,
      value: codexUAPlatformKey(platform.os_name, platform.os_version, platform.arch),
    }))
    const referenceOptions = (codexUAKindSpec?.reference_platforms ?? []).map((platform) => {
      const name = `${platform.os_name} ${platform.os_version} · ${platform.arch}`
      return {
        label: `${name} · ${t('settings.codexUAReference')}`,
        value: codexUAPlatformKey(platform.os_name, platform.os_version, platform.arch),
        triggerLabel: name,
        content: (
          <span className="flex items-start gap-2">
            <span className="min-w-0 flex-1 break-all">{name}</span>
            <span className="shrink-0 rounded bg-muted px-1.5 py-0.5 text-[10px] font-medium leading-none text-muted-foreground">
              {t('settings.codexUAReference')}
            </span>
          </span>
        ),
      }
    })
    return [...referenceOptions, ...options, { label: t('settings.codexUACustomOption'), value: 'custom' }]
  }, [codexUAKindSpec, t])
  const codexUAEffectivePlatform = {
    os_name: (codexUserAgentConfig.os_name ?? '').trim() || codexUAKindSpec?.default_platform.os_name || DEFAULT_CODEX_UA_CONFIG.os_name,
    os_version: (codexUserAgentConfig.os_version ?? '').trim() || codexUAKindSpec?.default_platform.os_version || DEFAULT_CODEX_UA_CONFIG.os_version,
    arch: (codexUserAgentConfig.arch ?? '').trim() || codexUAKindSpec?.default_platform.arch || DEFAULT_CODEX_UA_CONFIG.arch,
  }
  const codexUAPlatformPresetValue = (() => {
    const key = codexUAPlatformKey(codexUAEffectivePlatform.os_name, codexUAEffectivePlatform.os_version, codexUAEffectivePlatform.arch)
    return codexUAPlatformOptions.some((option) => option.value === key) ? key : 'custom'
  })()
  const applyCodexUAPlatformPreset = useCallback((value: string) => {
    if (value === 'custom') return
    const [os_name, os_version, arch] = value.split('|')
    patchAndSaveCodexUserAgentConfig({ os_name, os_version, arch })
  }, [patchAndSaveCodexUserAgentConfig])
  const codexUATerminalOptions = useMemo(() => [
    ...(codexUAKindSpec?.terminals ?? []).map((terminal) => ({ label: terminal.value, value: terminal.value })),
    ...(codexUAKindSpec?.reference_terminals ?? []).map((terminal) => ({
      label: `${terminal} · ${t('settings.codexUAReference')}`,
      value: terminal,
      triggerLabel: terminal,
      content: (
        <span className="flex items-start gap-2">
          <span className="min-w-0 flex-1 break-all">{terminal}</span>
          <span className="shrink-0 rounded bg-muted px-1.5 py-0.5 text-[10px] font-medium leading-none text-muted-foreground">
            {t('settings.codexUAReference')}
          </span>
        </span>
      ),
    })),
    { label: t('settings.codexUACustomOption'), value: 'custom' },
  ], [codexUAKindSpec, t])
  const codexUAEffectiveTerminal = (codexUserAgentConfig.terminal ?? '').trim() || codexUAKindSpec?.default_terminal || DEFAULT_CODEX_UA_CONFIG.terminal
  const codexUATerminalPresetValue = codexUATerminalOptions.some((option) => option.value === codexUAEffectiveTerminal && option.value !== 'custom') ? codexUAEffectiveTerminal : 'custom'
  const codexUAAppNameOptions = useMemo(() => [
    ...(codexUAKindSpec?.app_names ?? []).map((name) => ({ label: name.value, value: name.value })),
    { label: t('settings.codexUACustomOption'), value: 'custom' },
  ], [codexUAKindSpec, t])
  const codexUAEffectiveAppName = (codexUserAgentConfig.app_name ?? '').trim() || codexUAKindSpec?.default_app_name || (codexUserAgentConfig.client_name ?? '').trim() || DEFAULT_CODEX_UA_CONFIG.client_name
  const codexUAAppNamePresetValue = codexUAAppNameOptions.some((option) => option.value === codexUAEffectiveAppName && option.value !== 'custom') ? codexUAEffectiveAppName : 'custom'
  const codexUAShowAppNamePreset = codexUAKind !== 'custom' && !codexUAAppFollowsCLI && (codexUAKindSpec?.app_names?.length ?? 0) > 1
  // 默认版本取后端预览，与出站使用相同的配对选择器。
  const codexUAClientVersionPlaceholder = codexUAPreviewError
    ? t('settings.codexClientVersions.unavailable')
    : codexUAPreview?.persona?.version || t('settings.codexUAPreviewLoading')
  const codexUAAppVersionPlaceholder = codexUAPreviewError
    ? t('settings.codexClientVersions.unavailable')
    : codexUAPreview?.persona?.app_version || t('settings.codexUAAutoPaired')
  const codexUAPoolMixValue = (kind: CodexUAKind) => {
    const weight = codexUserAgentConfig.pool_mix?.[kind]
    return weight === undefined ? '' : String(weight)
  }
  const updateCodexUAPoolMix = useCallback((kind: CodexUAKind, text: string) => {
    const current = parseCodexUserAgentConfig(settingsFormRef.current.codex_user_agent_config)
    const parsed = Number(text)
    const weight = text.trim() === '' || !Number.isFinite(parsed) ? 0 : Math.max(0, Math.floor(parsed))
    // 首次编辑时把其余形态从默认配比补齐,避免只填一项就把别的形态全部清零。
    updateCodexUserAgentConfig({ pool_mix: { ...codexUADefaultPoolMix, ...(current.pool_mix ?? {}), [kind]: weight } })
  }, [codexUADefaultPoolMix, updateCodexUserAgentConfig])
  const dirtyKeys = useMemo(() => {
    if (!persistedSettings) return [] as string[]
    const current = normalizeLazySettingsForm(settingsForm) as unknown as Record<string, unknown>
    const base = persistedSettings as unknown as Record<string, unknown>
    const keys = new Set([...Object.keys(current), ...Object.keys(base)])
    const changed: string[] = headersDirty ? ['upstream_header_overrides'] : []
    for (const key of keys) {
      if (SETTINGS_DIRTY_IGNORED_KEYS.has(key)) continue
      if (!settingsValueEquals(current[key], base[key])) changed.push(key)
    }
    return changed
  }, [headersDirty, normalizeLazySettingsForm, persistedSettings, settingsForm])
  const dirtyCount = dirtyKeys.length
  const discardChanges = useCallback(() => {
    if (!persistedSettings) return
    commitSettingsForm(persistedSettings)
    setHeaderDraft(null)
    setResponseCacheValidationError(null)
  }, [commitSettingsForm, persistedSettings])
  const dirtyKeySet = useMemo(() => new Set(dirtyKeys), [dirtyKeys])
  const dirtyTabSet = useMemo(() => new Set(dirtyKeys.map(resolveDirtyTab)), [dirtyKeys])
  const reducedMotion = useReducedMotion()
  const [copiedEndpoint, setCopiedEndpoint] = useState<string | null>(null)
  const copiedEndpointTimerRef = useRef<number | null>(null)
  const [showBackToTop, setShowBackToTop] = useState(false)
  const saveShortcutLabel = useMemo(
    () => (typeof navigator !== 'undefined' && /Mac|iPhone|iPad/i.test(navigator.platform || navigator.userAgent) ? '⌘S' : 'Ctrl+S'),
    [],
  )
  const saveShortcutStateRef = useRef({
    dirtyCount: 0,
    saving: false,
    save: () => {},
    notifySaved: () => {},
  })
  saveShortcutStateRef.current = {
    dirtyCount,
    saving: savingSettings || autoSaveStatus === 'saving',
    save: () => {
      void handleSaveSettings()
    },
    notifySaved: () => {
      showToast(t('settings.saveStatusSaved'), 'info', 1400)
    },
  }

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && !event.altKey && event.key.toLowerCase() === 's') {
        event.preventDefault()
        const state = saveShortcutStateRef.current
        if (state.saving) return
        if (state.dirtyCount > 0) {
          state.save()
        } else {
          state.notifySaved()
        }
      }
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [])

  useEffect(() => {
    if (dirtyCount === 0) return
    const handleBeforeUnload = (event: BeforeUnloadEvent) => {
      event.preventDefault()
      event.returnValue = ''
    }
    window.addEventListener('beforeunload', handleBeforeUnload)
    return () => window.removeEventListener('beforeunload', handleBeforeUnload)
  }, [dirtyCount])

  useEffect(() => {
    const onScroll = () => {
      setShowBackToTop(window.scrollY > 420)
    }
    onScroll()
    window.addEventListener('scroll', onScroll, { passive: true })
    return () => window.removeEventListener('scroll', onScroll)
  }, [])

  useEffect(() => () => {
    if (copiedEndpointTimerRef.current !== null) {
      window.clearTimeout(copiedEndpointTimerRef.current)
    }
  }, [])

  const discardSettingsField = useCallback((field: keyof SystemSettings) => {
    if (!persistedSettings) return
    setSettingsForm((form) => ({ ...form, [field]: persistedSettings[field] }))
  }, [persistedSettings])
  // 有未保存改动时保存按钮才是主色；没改动也保留可点，脏检查漏判时用户仍能强制保存。
  const renderSaveButton = (className?: string, showShortcutHint = false) => (
    <Button
      className={className}
      variant={dirtyCount > 0 ? 'default' : 'outline'}
      onClick={() => void handleSaveSettings()}
      disabled={savingSettings || autoSaveStatus === 'saving'}
    >
      <Save className="size-4" />
      {saveButtonLabel}
      {showShortcutHint ? (
        <kbd className="ml-1 hidden rounded border border-current/25 bg-current/10 px-1 py-0.2 font-mono text-[10px] font-medium opacity-80 sm:inline-block">
          {saveShortcutLabel}
        </kbd>
      ) : null}
    </Button>
  )

  const settingsTabs = useMemo(
    () =>
      [
        { id: 'codex', label: t('settings.nav.codex'), icon: <ChannelLogo channel="codex" size={16} /> },
        { id: 'claude', label: t('settings.nav.claude'), icon: <ChannelLogo channel="claude" size={16} /> },
        { id: 'antigravity', label: t('settings.nav.antigravity'), icon: <ChannelLogo channel="antigravity" size={16} /> },
        { id: 'grok', label: t('settings.nav.grok'), icon: <ChannelLogo channel="grok" size={16} /> },
        { id: 'kiro', label: t('settings.nav.kiro'), icon: <ChannelLogo channel="kiro" size={16} /> },
        { id: 'opencode', label: t('settings.nav.opencode', { defaultValue: 'OpenCode' }), icon: <ChannelLogo channel="opencode" size={16} /> },
        { id: 'appearance', label: t('settings.nav.appearance'), icon: <Palette className="size-4" /> },
        { id: 'general', label: t('settings.nav.general'), icon: <SlidersHorizontal className="size-4" /> },
      ] as const satisfies ReadonlyArray<{ id: SettingsTabKey; label: string; icon: ReactNode }>,
    [t],
  )
  const [searchParams, setSearchParams] = useSearchParams()
  const location = useLocation()
  const tabParam = searchParams.get('tab')
  const activeTab: SettingsTabKey = isSettingsTabKey(tabParam) ? tabParam : DEFAULT_SETTINGS_TAB
  const [modelPanel, setModelPanel] = useState<ModelPanelKey | null>(null)
  const modelPanelMeta = (() => {
    switch (modelPanel) {
      case 'registry':
        return { title: t('settings.modelRegistry'), description: t('settings.modelRegistryDesc'), icon: <Layers />, count: visibleModelItems.length }
      case 'anthropic':
        return { title: t('settings2.anthropicModelMapping'), description: t('settings2.anthropicModelMappingDesc'), icon: <ChannelLogo channel="claude" size={16} />, count: anthropicMappingEntries.length }
      case 'codex':
        return { title: t('settings2.codexModelMapping'), description: t('settings2.codexModelMappingDesc'), icon: <Shuffle />, count: codexMappingEntries.length }
      case 'reasoning':
        return { title: t('settings2.reasoningEffortModels'), description: t('settings2.reasoningEffortModelsDesc'), icon: <Brain />, count: reasoningEffortAliases.length }
      default:
        return null
    }
  })()
  const modelPanelField = modelPanel && modelPanel !== 'registry' ? MODEL_PANEL_FIELDS[modelPanel] : null
  const modelPanelDirty = modelPanelField ? dirtyKeySet.has(modelPanelField) : false
  const modelPanelOtherDirtyCount = dirtyCount - (modelPanelDirty ? 1 : 0)
  const settingsNavRef = useRef<HTMLElement | null>(null)

  // 切换 Tab 后要定位的 section id：面板内容在下一次渲染才挂载，滚动动作放到 effect 里。
  const pendingSectionRef = useRef<string | null>(null)
  const selectTab = useCallback(
    (tab: SettingsTabKey, sectionId?: string) => {
      pendingSectionRef.current = sectionId ?? null
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev)
          next.set('tab', tab)
          return next
        },
        { replace: true },
      )
      if (!sectionId) window.scrollTo({ top: 0 })
    },
    [setSearchParams],
  )
  // 兼容旧的 #settings-xxx 锚点深链：首次进入时把锚点映射到对应 Tab。
  useEffect(() => {
    if (tabParam) return
    const legacy = LEGACY_SECTION_TABS[location.hash.replace(/^#/, '')]
    if (legacy) selectTab(legacy)
  }, [location.hash, selectTab, tabParam])

  // 当前 Tab 变化时，把对应 pill 滚进顶栏可视区（窄屏横向滚动导航）。
  useEffect(() => {
    const nav = settingsNavRef.current
    if (!nav) return
    const btn = nav.querySelector<HTMLElement>(`[data-tab-id="${activeTab}"]`)
    btn?.scrollIntoView({ behavior: 'smooth', inline: 'center', block: 'nearest' })
  }, [activeTab])

  const sectionIndexItems = useMemo(
    () => SETTINGS_TAB_SECTION_INDEX[activeTab].map((item) => ({ id: item.id, label: t(item.labelKey), icon: item.icon })),
    [activeTab, t],
  )
  const sectionIds = useMemo(() => SETTINGS_TAB_SECTION_INDEX[activeTab].map((item) => item.id), [activeTab])
  const { activeId: activeSectionId, pinSection } = useActiveSettingsSection(sectionIds)
  const hasSectionIndex = sectionIndexItems.length > 1
  const highlightSection = useCallback((sectionId: string) => {
    pinSection(sectionId)
    const el = document.getElementById(sectionId)
    el?.scrollIntoView({ behavior: 'smooth', block: 'start' })
    if (el) {
      el.classList.add('ring-2', 'ring-primary/35', 'ring-offset-4', 'ring-offset-background')
      window.setTimeout(() => {
        el.classList.remove('ring-2', 'ring-primary/35', 'ring-offset-4', 'ring-offset-background')
      }, 1400)
    }
  }, [pinSection])
  const jumpToSection = highlightSection

  useEffect(() => {
    const sectionId = pendingSectionRef.current
    if (!sectionId) return
    pendingSectionRef.current = null
    const timer = window.setTimeout(() => {
      highlightSection(sectionId)
    }, 60)
    return () => window.clearTimeout(timer)
  }, [activeTab, highlightSection])

  const quickSearchEntries = useMemo<ReadonlyArray<SettingsQuickJumpEntry<SettingsTabKey>>>(() => [
    { tab: 'codex', tabLabel: t('settings.nav.codex'), sectionId: 'settings-codex-quota', title: t('settings.probeScheduling'), keywords: 'codex quota probe lazy 惰性 巡检 暂停 探针 测活 连通性 额度' },
    { tab: 'codex', tabLabel: t('settings.nav.codex'), sectionId: 'settings-codex-transport', title: t('settings.codexWebsocket'), keywords: 'codex websocket ws 传输 响应缓存 response cache 过载 压缩 compact 续写' },
    { tab: 'codex', tabLabel: t('settings.nav.codex'), sectionId: 'settings-codex-transport', title: t('settings.persistent.title'), keywords: 'persistent reasoning background responses clock ttl 持久推理 后台任务 首字超时 静默' },
    { tab: 'codex', tabLabel: t('settings.nav.codex'), sectionId: 'settings-codex-client', title: t('settings.codexClientTitle'), keywords: 'codex client ua user-agent 指纹 版本 同步 fingerprint' },
    { tab: 'codex', tabLabel: t('settings.nav.codex'), sectionId: 'settings-codex-images', title: t('settings.nav.codexImages'), keywords: 'codex image 生图 图片 驱动 模型' },
    { tab: 'codex', tabLabel: t('settings.nav.codex'), sectionId: 'settings-models', title: t('settings.nav.models'), keywords: 'models 模型 映射 mapping 思考强度 reasoning effort' },
    { tab: 'codex', tabLabel: t('settings.nav.codex'), sectionId: 'settings-models', title: t('settings.planModelRules.title'), keywords: 'codex plan_type allowed models allowlist 套餐 免费 白名单 free plus pro team' },
    { tab: 'codex', tabLabel: t('settings.nav.codex'), sectionId: 'settings-models', title: t('settings.codexModelSync.title'), keywords: 'codex models automatic upstream sync free 白名单 模型 自动同步' },
    { tab: 'claude', tabLabel: t('settings.nav.claude'), sectionId: 'settings-claude', title: t('settings.nav.claude'), keywords: 'claude anthropic cli oauth 指纹 时区 连通性' },
    { tab: 'antigravity', tabLabel: t('settings.nav.antigravity'), sectionId: 'settings-antigravity', title: t('settings.nav.antigravity'), keywords: 'antigravity oauth redirect 重定向 配额 thinking 思考' },
    { tab: 'grok', tabLabel: t('settings.nav.grok'), sectionId: 'settings-grok', title: t('settings.nav.grok'), keywords: 'grok xai sso 代理 视频 生图' },
    { tab: 'kiro', tabLabel: t('settings.nav.kiro'), sectionId: 'settings-kiro', title: t('settings.nav.kiro'), keywords: 'kiro aws 连通性' },
    { tab: 'opencode', tabLabel: t('settings.nav.opencode', { defaultValue: 'OpenCode' }), sectionId: 'settings-opencode', title: t('settings.nav.opencode', { defaultValue: 'OpenCode' }), keywords: 'opencode go zen 连通性' },
    { tab: 'appearance', tabLabel: t('settings.nav.appearance'), sectionId: 'settings-appearance', title: t('settings.nav.appearance'), keywords: 'appearance 外观 主题 logo 标题 背景 玻璃 模糊 时区' },
    { tab: 'general', tabLabel: t('settings.nav.general'), sectionId: 'settings-overview', title: t('settings.systemStatus'), keywords: 'status overview 系统状态 供应商 显示 visible channels' },
    { tab: 'general', tabLabel: t('settings.nav.general'), sectionId: 'settings-traffic', title: t('settings.trafficProtection'), keywords: 'traffic 流量 并发 rpm 重试 retry 429 冷却 cooldown 调度 scheduler 引擎' },
    { tab: 'general', tabLabel: t('settings.nav.general'), sectionId: 'settings-headers', title: t('settings.headers.title'), keywords: 'upstream header overrides request headers 全局 上游 请求头 添加 覆盖 user-agent' },
    { tab: 'general', tabLabel: t('settings.nav.general'), sectionId: 'settings-runtime', title: t('settings.runtimeOptimization'), keywords: 'runtime 运行时 日志 usage log 输出护栏 output guard github' },
    { tab: 'general', tabLabel: t('settings.nav.general'), sectionId: 'settings-storage', title: t('settings.imageStorage'), keywords: 'storage 存储 图片 清理 cleanup s3 r2' },
    { tab: 'general', tabLabel: t('settings.nav.general'), sectionId: 'settings-security', title: t('settings.security'), keywords: 'security 安全 密钥 admin secret prompt 过滤' },
    { tab: 'general', tabLabel: t('settings.nav.general'), sectionId: 'settings-reference', title: t('settings.apiEndpoints'), keywords: 'api endpoints 端点 文档 /v1/responses /v1/messages' },
  ], [t])

  const handleQuickJump = useCallback((tab: SettingsTabKey, sectionId: string) => {
    if (tab === activeTab) {
      jumpToSection(sectionId)
    } else {
      selectTab(tab, sectionId)
    }
  }, [activeTab, jumpToSection, selectTab])

  if (showInitialSkeleton) {
    return <SettingsSkeleton />
  }

  const activeTabMeta = settingsTabs.find((tab) => tab.id === activeTab) ?? settingsTabs[0]
  const activeTabDesc = (() => {
    switch (activeTab) {
      case 'codex': return t('settings.nav.codexDesc')
      case 'claude': return t('settings.nav.claudeDesc', { defaultValue: t('settings.nav.codexDesc') })
      case 'antigravity': return t('settings.nav.antigravityDesc', { defaultValue: t('settings.description') })
      case 'grok': return t('settings.nav.grokDesc', { defaultValue: t('settings.description') })
      case 'kiro': return t('settings.nav.kiroDesc')
      case 'opencode': return t('settings.nav.opencodeDesc', { defaultValue: t('settings.description') })
      case 'appearance': return t('settings.nav.appearanceDesc', { defaultValue: t('settings.description') })
      case 'general': return t('settings.nav.generalDesc')
    }
  })()

  const heroPills: Array<{
    label: string
    value: string
    tone?: 'emerald' | 'primary' | 'amber' | 'neutral'
    external?: boolean
    onClick: () => void
  }> = (() => {
    if (activeTab === 'codex') {
      return [
        { label: t('settings.backgroundRefreshInterval'), value: `${settingsForm.background_refresh_interval_minutes}m`, tone: 'neutral', onClick: () => jumpToSection('settings-codex-quota') },
        { label: t('settings.usageProbeConcurrency'), value: String(settingsForm.usage_probe_concurrency), tone: 'neutral', onClick: () => jumpToSection('settings-codex-quota') },
        { label: 'WebSocket', value: settingsForm.codex_force_websocket ? t('common.enabled') : t('common.disabled'), tone: settingsForm.codex_force_websocket ? 'emerald' : 'neutral', onClick: () => jumpToSection('settings-codex-transport') },
        { label: t('settings.lazyMode'), value: settingsForm.lazy_mode ? t('common.enabled') : t('common.disabled'), tone: settingsForm.lazy_mode ? 'amber' : 'neutral', onClick: () => jumpToSection('settings-codex-quota') },
      ]
    }
    if (activeTab === 'general') {
      return [
        { label: t('settings.service'), value: health?.status === 'ok' ? t('common.running') : t('common.error'), tone: health?.status === 'ok' ? 'emerald' : 'amber', onClick: () => jumpToSection('settings-overview') },
        { label: t('settings.accountsLabel'), value: `${health?.available ?? 0} / ${health?.total ?? 0}`, tone: 'primary', external: true, onClick: () => navigate('/accounts') },
        { label: t('settings.maxConcurrency'), value: String(settingsForm.max_concurrency), tone: 'neutral', onClick: () => jumpToSection('settings-traffic') },
        { label: t('settings.globalRpm'), value: settingsForm.global_rpm > 0 ? `${settingsForm.global_rpm}/m` : '∞', tone: 'neutral', onClick: () => jumpToSection('settings-traffic') },
      ]
    }
    if (activeTab === 'appearance') {
      return [
        { label: t('settings.siteName', { defaultValue: 'Site' }), value: settingsForm.site_name || 'CodexProxy', tone: 'primary', onClick: () => jumpToSection('settings-appearance') },
        { label: t('settings.visibleChannelsTitle'), value: `${visibleChannels.length} / ${ALL_UPSTREAM_CHANNELS.length}`, tone: 'emerald', onClick: () => selectTab('general', 'settings-overview') },
      ]
    }
    return []
  })()

  const handleTabKeyDown = (event: ReactKeyboardEvent<HTMLButtonElement>, index: number) => {
    let nextIndex: number | null = null
    if (event.key === 'ArrowRight') nextIndex = (index + 1) % settingsTabs.length
    else if (event.key === 'ArrowLeft') nextIndex = (index - 1 + settingsTabs.length) % settingsTabs.length
    else if (event.key === 'Home') nextIndex = 0
    else if (event.key === 'End') nextIndex = settingsTabs.length - 1
    if (nextIndex === null) return
    event.preventDefault()
    const targetTab = settingsTabs[nextIndex]
    selectTab(targetTab.id)
    window.requestAnimationFrame(() => {
      settingsNavRef.current?.querySelector<HTMLButtonElement>(`[data-tab-id="${targetTab.id}"]`)?.focus()
    })
  }

  return (
    <StateShell
      variant="page"
      loading={false}
      error={error && !health ? error : null}
      onRetry={() => void reload()}
      loadingTitle={t('settings.loadingTitle')}
      loadingDescription={t('settings.loadingDesc')}
      errorTitle={t('settings.errorTitle')}
    >
      <>
        <PageHeader
          title={t('settings.title')}
          description={t('settings.description')}
          actions={
            <div className="flex flex-wrap items-center gap-2">
              <SaveStatusPill autoSaveStatus={autoSaveStatus} dirtyCount={dirtyCount} />
              {renderSaveButton('h-8.5 shrink-0 rounded-xl')}
            </div>
          }
        />

        {/* 顶部一体化 Studio 浮动导航坞：主渠道/系统导航 + 快速搜索 + 下层分区目录 */}
        <div className="sticky top-2 z-30 mb-6 rounded-2xl border border-border/75 bg-card/90 shadow-[0_8px_28px_-14px_rgba(15,23,42,0.14)] backdrop-blur-xl dark:bg-card/88 dark:shadow-[0_12px_32px_-12px_rgba(0,0,0,0.45)]">
          <div className="flex flex-col gap-2 p-2 xl:flex-row xl:items-center xl:justify-between xl:gap-3">
            <nav
              ref={settingsNavRef}
              role="tablist"
              aria-label={t('settings.navLabel')}
              className={cn(
                'flex min-w-0 flex-1 items-center gap-1 overflow-x-auto px-1 py-1 -mx-1 -my-1',
                '[-ms-overflow-style:none] [scrollbar-width:none] [&::-webkit-scrollbar]:hidden',
              )}
            >
              {settingsTabs.map((tab, tabIndex) => {
                const active = activeTab === tab.id
                const tabHasDirty = dirtyTabSet.has(tab.id)
                return (
                  <div key={tab.id} className="flex shrink-0 items-center">
                    {tab.id === 'appearance' ? (
                      <span
                        aria-hidden="true"
                        className="mx-1.5 h-5 w-px shrink-0 bg-border/80"
                      />
                    ) : null}
                    <button
                      type="button"
                      role="tab"
                      data-tab-id={tab.id}
                      aria-selected={active}
                      aria-current={active ? 'true' : undefined}
                      onClick={() => selectTab(tab.id)}
                      onKeyDown={(e) => handleTabKeyDown(e, tabIndex)}
                      className={cn(
                        'group relative inline-flex shrink-0 items-center gap-2 whitespace-nowrap rounded-xl px-3 py-2 text-[13px] font-medium tracking-tight transition-colors duration-150',
                        active
                          ? 'font-semibold text-primary'
                          : 'text-muted-foreground hover:bg-muted/65 hover:text-foreground',
                      )}
                    >
                      {active ? (
                        <motion.span
                          layoutId="settings-active-tab-pill"
                          transition={reducedMotion ? { duration: 0 } : { type: 'spring', stiffness: 460, damping: 36 }}
                          className="pointer-events-none absolute inset-0 rounded-xl bg-primary/[0.11] shadow-2xs ring-1 ring-inset ring-primary/25 dark:bg-primary/18 dark:ring-primary/35"
                          aria-hidden="true"
                        />
                      ) : null}
                      <span
                        className={cn(
                          'relative z-10 inline-flex shrink-0 items-center transition-transform duration-150 [&_svg]:size-4',
                          active ? 'scale-[1.03] opacity-100' : 'opacity-80 group-hover:opacity-100',
                        )}
                      >
                        {tab.icon}
                      </span>
                      <span className="relative z-10">{tab.label}</span>
                      {tabHasDirty ? (
                        <span
                          title={t('settings.unsavedTabHint')}
                          aria-label={t('settings.unsavedTabHint')}
                          className="relative z-10 size-1.5 shrink-0 rounded-full bg-amber-500 ring-2 ring-card"
                        />
                      ) : null}
                    </button>
                  </div>
                )
              })}
            </nav>

            <SettingsQuickSearch
              entries={quickSearchEntries}
              onSelect={handleQuickJump}
              align="right"
              className="w-full shrink-0 xl:w-56 2xl:w-64"
            />
          </div>

          {hasSectionIndex ? (
            <SettingsSectionIndex
              items={sectionIndexItems}
              activeId={activeSectionId}
              label={t('settings.sectionIndex')}
              onSelect={jumpToSection}
            />
          ) : null}
        </div>

        <motion.div
          key={activeTab}
          initial={reducedMotion ? false : { opacity: 0, y: 6 }}
          animate={{ opacity: 1, y: 0 }}
          transition={reducedMotion ? { duration: 0 } : { duration: 0.16, ease: [0.22, 1, 0.36, 1] }}
          className="min-w-0 space-y-6 pb-4"
        >
          {/* 全宽上下文 Studio Tab Hero 概览横幅 */}
          <div className="relative overflow-hidden rounded-2xl border border-border/75 bg-card px-5 py-4.5 shadow-2xs sm:px-6">
            <div
              aria-hidden="true"
              className="pointer-events-none absolute inset-x-0 top-0 h-px bg-gradient-to-r from-transparent via-primary/35 to-transparent"
            />
            <div
              aria-hidden="true"
              className="pointer-events-none absolute inset-0 bg-[radial-gradient(ellipse_at_top_right,color-mix(in_oklab,var(--color-primary)_11%,transparent),transparent_62%)]"
            />
            <div className="relative z-10 flex flex-col gap-3.5 lg:flex-row lg:items-center lg:justify-between">
              <div className="flex min-w-0 flex-1 items-center gap-3.5">
                <div className="flex size-12 shrink-0 items-center justify-center rounded-2xl border border-border/70 bg-background/95 shadow-xs [&_svg]:size-5.5">
                  {activeTabMeta.icon}
                </div>
                <div className="min-w-0">
                  <h2 className="text-[18px] font-semibold tracking-tight text-foreground">
                    {activeTabMeta.label}
                  </h2>
                  <p className="mt-0.5 line-clamp-2 max-w-2xl text-[13px] leading-relaxed text-muted-foreground">
                    {activeTabDesc}
                  </p>
                </div>
              </div>

              {heroPills.length > 0 ? (
                <div className="flex shrink-0 flex-wrap items-center gap-2">
                  {heroPills.map((pill) => (
                    <button
                      key={pill.label}
                      type="button"
                      onClick={pill.onClick}
                      title={t('settings.jumpToSection')}
                      className="group rounded-xl border border-border/65 bg-background/85 px-3 py-1.5 text-left shadow-2xs backdrop-blur-xs transition-all duration-150 hover:-translate-y-px hover:border-primary/40 hover:bg-background hover:shadow-xs active:translate-y-0"
                    >
                      <span className="flex items-center justify-between gap-2 whitespace-nowrap text-[10.5px] text-muted-foreground">
                        <span>{pill.label}</span>
                        {pill.external ? (
                          <ArrowUpRight className="size-2.5 text-muted-foreground/50 transition-all group-hover:translate-x-0.5 group-hover:-translate-y-0.5 group-hover:text-primary" aria-hidden="true" />
                        ) : (
                          <ChevronRight className="size-2.5 text-muted-foreground/40 opacity-0 transition-all group-hover:translate-x-0.5 group-hover:text-primary group-hover:opacity-100" aria-hidden="true" />
                        )}
                      </span>
                      <span
                        className={cn(
                          'mt-0.5 flex items-center gap-1.5 whitespace-nowrap font-sans text-[13px] font-semibold tracking-[-0.01em] tabular-nums',
                          pill.tone === 'emerald'
                            ? 'text-emerald-600 dark:text-emerald-400'
                            : pill.tone === 'amber'
                              ? 'text-amber-600 dark:text-amber-400'
                              : pill.tone === 'primary'
                                ? 'text-primary'
                                : 'text-foreground',
                        )}
                      >
                        {pill.tone === 'emerald' || pill.tone === 'amber' ? (
                          <span
                            className={cn(
                              'size-1.5 shrink-0 rounded-full',
                              pill.tone === 'emerald' ? 'bg-emerald-500' : 'bg-amber-500',
                            )}
                            aria-hidden="true"
                          />
                        ) : null}
                        {pill.value}
                      </span>
                    </button>
                  ))}
                </div>
              ) : (
                <Link
                  to={activeTab === 'codex' ? '/accounts' : `/accounts/${activeTab}`}
                  className="inline-flex shrink-0 items-center gap-1.5 rounded-xl border border-border/75 bg-background/90 px-3.5 py-2 text-xs font-medium text-foreground shadow-2xs transition-colors hover:border-primary/35 hover:text-primary"
                >
                  <Users className="size-3.5 text-muted-foreground" />
                  {t('settings.quickManageAccounts')}
                  <ArrowUpRight className="size-3.5 text-muted-foreground" />
                </Link>
              )}
            </div>
          </div>

          <div className="min-w-0 space-y-7">
          {activeTab === 'codex' ? (
            <>
              <SettingsSection id="settings-codex-quota" title={t('settings.nav.codexQuota')} description={t('settings.nav.codexQuotaDesc')} icon={<Gauge className="size-4" />}>
                <SettingsCard title={t('settings.probeScheduling')} icon={<RefreshCw className="size-4" />}>
                  <div className="space-y-4">
                    <div className="grid grid-cols-1 gap-x-4 gap-y-4 sm:grid-cols-2 xl:grid-cols-4">
                      <SettingField label={t('settings.backgroundRefreshInterval')} description={t('settings.backgroundRefreshIntervalDesc')} suffix={t('settings.unit.min')}>
                        <DraftNumberInput
                          min={1}
                          max={1440}
                          value={settingsForm.background_refresh_interval_minutes}
                          onValueChange={(value) => setSettingsForm(f => ({ ...f, background_refresh_interval_minutes: value }))}
                        />
                      </SettingField>
                      <SettingField label={t('settings.usageProbeMaxAge')} description={t('settings.usageProbeMaxAgeDesc')} suffix={t('settings.unit.min')}>
                        <DraftNumberInput
                          min={1}
                          max={10080}
                          value={settingsForm.usage_probe_max_age_minutes}
                          onValueChange={(value) => setSettingsForm(f => ({ ...f, usage_probe_max_age_minutes: value }))}
                        />
                      </SettingField>
                      <SettingField label={t('settings.usageProbeConcurrency')} description={t('settings.usageProbeConcurrencyDesc')} suffix={t('settings.unit.concurrency')}>
                        <DraftNumberInput
                          min={1}
                          max={128}
                          value={settingsForm.usage_probe_concurrency}
                          onValueChange={(value) => setSettingsForm(f => ({ ...f, usage_probe_concurrency: value }))}
                        />
                      </SettingField>
                      <SettingField label={t('settings.recoveryProbeInterval')} description={t('settings.recoveryProbeIntervalDesc')} suffix={t('settings.unit.min')}>
                        {lazyModeActive ? (
                          <Input value="∞" disabled />
                        ) : (
                          <DraftNumberInput
                            min={1}
                            max={10080}
                            value={settingsForm.recovery_probe_interval_minutes}
                            onValueChange={(value) => setSettingsForm(f => ({ ...f, recovery_probe_interval_minutes: value }))}
                          />
                        )}
                      </SettingField>
                    </div>
                    <BackgroundQuietHoursEditor
                      value={settingsForm.background_quiet_hours ?? []}
                      onSave={(periods) => autoSaveSettingsPatch({ background_quiet_hours: periods })}
                    />
                    {(settingsForm.background_quiet_hours ?? []).length > 0 && (settingsForm.codex_oauth_keepalive_enabled || settingsForm.claude_oauth_keepalive_enabled) && (
                      <p className="rounded-lg border border-amber-500/20 bg-amber-500/10 px-3 py-2 text-xs text-amber-900 dark:text-amber-200">
                        {t('settings.quietHoursKeepaliveNotice')}
                      </p>
                    )}
                    <div className={SETTINGS_SWITCH_GRID}>
                      <SettingField label={t('settings.usageProbeResponsesFallback')} description={t('settings.usageProbeResponsesFallbackDesc')} layout="switch">
                        <Switch
                          checked={settingsForm.usage_probe_responses_fallback_enabled}
                          onCheckedChange={(checked) => autoSaveBooleanField('usage_probe_responses_fallback_enabled', checked)}
                        />
                      </SettingField>
                      <SettingField label={t('settings.lazyMode')} description={t('settings.lazyModeDesc')} layout="switch">
                        <Switch
                          checked={settingsForm.lazy_mode}
                          onCheckedChange={(enabled) => {
                            void autoSaveSettingsPatch({
                              lazy_mode: enabled,
                              auto_clean_full_usage: enabled ? false : settingsFormRef.current.auto_clean_full_usage,
                            })
                          }}
                        />
                      </SettingField>
                      <SettingField label={t('settings.codexOAuthKeepalive')} description={t('settings.codexOAuthKeepaliveDesc')} layout="switch">
                        <Switch
                          aria-label={t('settings.codexOAuthKeepalive')}
                          checked={settingsForm.codex_oauth_keepalive_enabled}
                          onCheckedChange={(checked) => autoSaveBooleanField('codex_oauth_keepalive_enabled', checked)}
                        />
                      </SettingField>
                      <SettingField label={t('settings.claudeOAuthKeepalive')} description={t('settings.claudeOAuthKeepaliveDesc')} layout="switch">
                        <Switch
                          aria-label={t('settings.claudeOAuthKeepalive')}
                          checked={settingsForm.claude_oauth_keepalive_enabled}
                          onCheckedChange={(checked) => autoSaveBooleanField('claude_oauth_keepalive_enabled', checked)}
                        />
                      </SettingField>
                      {inviteGuideEnabled !== null && (
                        <SettingField
                          label={t('settings.inviteGuide')}
                          description={t('settings.inviteGuideDesc')}
                          layout="switch"
                        >
                          <Switch
                            aria-label={t('settings.inviteGuide')}
                            checked={inviteGuideEnabled}
                            onCheckedChange={(checked) => void saveInviteGuideEnabled(checked)}
                          />
                        </SettingField>
                      )}
                    </div>
                  </div>
                </SettingsCard>
              <SettingsCard
                title={t('settings.connectivityTest')}
                description={t('settings.connectivityTestDesc')}
                icon={<Wifi className="size-4" />}
              >
                <div className="grid grid-cols-1 gap-4 lg:grid-cols-[minmax(0,1fr)_minmax(0,1.25fr)] lg:items-start">
                  <div className="space-y-4">
                    <SettingField label={t('settings.testModelLabel')} description={t('settings.testModelHint')}>
                      <Select
                        value={settingsForm.test_model}
                        onValueChange={(value) => autoSaveStringField('test_model', value)}
                        options={textModelOptions}
                      />
                    </SettingField>
                    <SettingField label={t('settings.testConcurrency')} description={t('settings.testConcurrencyRange')}>
                      <DraftNumberInput
                        min={1}
                        max={200}
                        value={settingsForm.test_concurrency}
                        onValueChange={(value) => setSettingsForm(f => ({ ...f, test_concurrency: value }))}
                      />
                    </SettingField>
                    <div className="flex flex-wrap items-center gap-1.5 pt-0.5">
                      {(['hi', 'ping', '1+1=?'] as const).map((preset) => (
                        <button
                          key={preset}
                          type="button"
                          onClick={() => {
                            setSettingsForm(f => ({ ...f, test_content: preset }))
                            void autoSaveStringField('test_content', preset)
                          }}
                          className={cn(
                            'rounded-lg border px-2 py-0.5 font-mono text-[11px] transition-colors',
                            settingsForm.test_content === preset
                              ? 'border-primary/35 bg-primary/10 text-primary'
                              : 'border-border/65 bg-muted/35 text-muted-foreground hover:bg-muted hover:text-foreground',
                          )}
                        >
                          {preset}
                        </button>
                      ))}
                    </div>
                  </div>
                  <SettingField label={t('settings.testContent')} description={t('settings.testContentDesc')}>
                    <textarea
                      rows={5}
                      value={settingsForm.test_content}
                      placeholder={t('settings.testContentPlaceholder')}
                      onChange={(e: ChangeEvent<HTMLTextAreaElement>) => setSettingsForm(f => ({ ...f, test_content: e.target.value }))}
                      onBlur={(e) => autoSaveStringField('test_content', e.currentTarget.value)}
                      className={cn(
                        'flex min-h-[124px] max-h-[240px] w-full resize-y rounded-xl border border-input bg-background px-3 py-2.5 text-sm text-foreground shadow-2xs transition-colors placeholder:text-muted-foreground focus-visible:border-ring focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-50',
                      )}
                    />
                  </SettingField>
                </div>
              </SettingsCard>

              <SettingsCard
                title={t('settings.autoResetCreditsTitle')}
                description={t('settings.autoResetCreditsDesc')}
                icon={<RefreshCw className="size-4" />}
              >
                <div className={cn(SETTINGS_SWITCH_GRID, 'items-stretch')}>
                  <SettingField
                    label={t('settings.autoResetCreditsOn5hExhaustionEnabled')}
                    description={t('settings.autoResetCreditsOn5hExhaustionDesc')}
                    layout="switch"
                    className="h-full"
                  >
                    <Switch
                      checked={settingsForm.auto_reset_credits_on_5h_exhaustion_enabled}
                      onCheckedChange={(checked) => autoSaveBooleanField('auto_reset_credits_on_5h_exhaustion_enabled', checked)}
                    />
                  </SettingField>
                  <SettingField
                    label={t('settings.autoResetCreditsOnExhaustionEnabled')}
                    description={t('settings.autoResetCreditsOnExhaustionDesc')}
                    layout="switch"
                    className="h-full"
                  >
                    <Switch
                      checked={settingsForm.auto_reset_credits_on_exhaustion_enabled}
                      onCheckedChange={(checked) => autoSaveBooleanField('auto_reset_credits_on_exhaustion_enabled', checked)}
                    />
                  </SettingField>
                  <SettingField
                    label={t('settings.autoResetCreditsEnabled')}
                    description={t('settings.autoResetCreditsEnabledDesc')}
                    layout="switch"
                    className="h-full"
                  >
                    <Switch
                      checked={settingsForm.auto_reset_credits_enabled}
                      onCheckedChange={(checked) => autoSaveBooleanField(
                        'auto_reset_credits_enabled',
                        checked,
                        checked
                          ? { auto_reset_credits_before_expiry_min: settingsFormRef.current.auto_reset_credits_before_expiry_min }
                          : {},
                      )}
                    />
                  </SettingField>
                  <div className="flex min-h-[48px] min-w-0 items-center justify-between gap-3 rounded-lg border border-border/60 bg-muted/20 px-3 py-2.5">
                    <div className="min-w-0 flex-1 space-y-0.5">
                      <div className="flex items-center gap-1.5">
                        <label className="block text-[13px] font-medium leading-snug text-foreground sm:text-sm">
                          {t('settings.autoResetCreditsBeforeExpiry')}
                        </label>
                        <SettingHelp text={t('settings.autoResetCreditsBeforeExpiryDesc')} />
                      </div>
                    </div>
                    <div className="relative w-[7.5rem] shrink-0 sm:w-[8.5rem]">
                      <DraftNumberInput
                        min={10}
                        max={10080}
                        step={10}
                        className="pr-11"
                        value={settingsForm.auto_reset_credits_before_expiry_min}
                        onValueChange={(value) => {
                          commitSettingsForm({
                            ...settingsFormRef.current,
                            auto_reset_credits_before_expiry_min: value,
                          })
                        }}
                        onValueCommit={(value) => {
                          void autoSaveSettingsPatch({
                            auto_reset_credits_before_expiry_min: value,
                          })
                        }}
                      />
                      <span className="pointer-events-none absolute right-3 top-1/2 -translate-y-1/2 text-[11px] font-medium tabular-nums text-muted-foreground">
                        {t('settings.unit.min')}
                      </span>
                    </div>
                  </div>
                </div>
              </SettingsCard>

              <SettingsCard
                title={t('settings.autoActivate5hTitle')}
                description={t('settings.autoActivate5hDesc')}
                icon={<Timer className="size-4" />}
              >
                <SettingField
                  label={t('settings.autoActivate5hEnabled')}
                  description={t('settings.autoActivate5hEnabledDesc')}
                  layout="switch"
                >
                  <Switch
                    checked={Boolean(settingsForm.auto_activate_5h_window_enabled)}
                    onCheckedChange={(checked) => autoSaveBooleanField('auto_activate_5h_window_enabled', checked)}
                  />
                </SettingField>
              </SettingsCard>

              <SettingsCard title={t('settings.globalAutoPauseTitle')} description={t('settings.globalAutoPauseDesc')} icon={<Activity className="size-4" />} channels={CHANNELS_CODEX_CLAUDE}>
                <div className="space-y-4">
                  <div className={SETTINGS_FIELD_GRID_3}>
                    <SettingField label={t('settings.globalAutoPause5h')} description={t('settings.globalAutoPauseHint')}>
                      <DraftNumberInput
                        min={0}
                        max={100}
                        step={0.1}
                        inputMode="decimal"
                        placeholder={t('settings.globalAutoPausePlaceholder')}
                        integer={false}
                        emptyValue={0}
                        value={settingsForm.auto_pause_5h_threshold * 100}
                        formatValue={(value) => value > 0 ? value.toFixed(1).replace(/\.0$/, '') : ''}
                        onValueChange={(value) => {
                          setSettingsForm(f => ({ ...f, auto_pause_5h_threshold: value / 100 }))
                        }}
                        onValueCommit={(value) => {
                          void autoSaveSettingsPatch({ auto_pause_5h_threshold: value / 100 })
                        }}
                      />
                    </SettingField>
                    <SettingField label={t('settings.globalAutoPause7d')} description={t('settings.globalAutoPauseHint')}>
                      <DraftNumberInput
                        min={0}
                        max={100}
                        step={0.1}
                        inputMode="decimal"
                        placeholder={t('settings.globalAutoPausePlaceholder')}
                        integer={false}
                        emptyValue={0}
                        value={settingsForm.auto_pause_7d_threshold * 100}
                        formatValue={(value) => value > 0 ? value.toFixed(1).replace(/\.0$/, '') : ''}
                        onValueChange={(value) => {
                          setSettingsForm(f => ({ ...f, auto_pause_7d_threshold: value / 100 }))
                        }}
                        onValueCommit={(value) => {
                          void autoSaveSettingsPatch({ auto_pause_7d_threshold: value / 100 })
                        }}
                      />
                    </SettingField>
                    <SettingField label={t('settings.autoPause5hGuardBand')} description={t('settings.autoPause5hGuardBandHint')}>
                      <DraftNumberInput
                        min={0}
                        max={100}
                        step={0.1}
                        inputMode="decimal"
                        placeholder={t('settings.autoPause5hGuardBandPlaceholder')}
                        integer={false}
                        emptyValue={0}
                        value={settingsForm.auto_pause_5h_guard_band_percent}
                        formatValue={(value) => value > 0 ? String(value) : ''}
                        onValueChange={(value) => {
                          setSettingsForm(f => ({ ...f, auto_pause_5h_guard_band_percent: value }))
                        }}
                        onValueCommit={(value) => {
                          void autoSaveSettingsPatch({ auto_pause_5h_guard_band_percent: value })
                        }}
                      />
                    </SettingField>
                    <SettingField label={t('settings.autoPause5hGuardConcurrency')} description={t('settings.autoPause5hGuardConcurrencyHint')}>
                      <DraftNumberInput
                        min={0}
                        max={1000}
                        step={1}
                        inputMode="numeric"
                        value={settingsForm.auto_pause_5h_guard_concurrency ?? 1}
                        emptyValue={0}
                        onValueChange={(value) => {
                          setSettingsForm(f => ({ ...f, auto_pause_5h_guard_concurrency: value }))
                        }}
                        onValueCommit={(value) => {
                          void autoSaveSettingsPatch({ auto_pause_5h_guard_concurrency: value })
                        }}
                      />
                    </SettingField>
                    <SettingField label={t('settings.smartPacingWindows')} description={t('settings.smartPacingWindowsHint')}>
                      <Select
                        value={settingsForm.smart_pacing_windows || '5h,7d'}
                        onValueChange={(value) => {
                          setSettingsForm(f => ({ ...f, smart_pacing_windows: value }))
                          void autoSaveSettingsPatch({ smart_pacing_windows: value })
                        }}
                        options={[
                          { value: '5h,7d', label: t('settings.smartPacingWindowsBoth') },
                          { value: '5h', label: t('settings.smartPacingWindows5h') },
                          { value: '7d', label: t('settings.smartPacingWindows7d') },
                        ]}
                      />
                    </SettingField>
                    <SettingField label={t('settings.smartPacingMinConcurrency')} description={t('settings.smartPacingMinConcurrencyHint')}>
                      <DraftNumberInput
                        min={1}
                        max={1000}
                        step={1}
                        inputMode="numeric"
                        value={settingsForm.smart_pacing_min_concurrency ?? 1}
                        onValueChange={(value) => {
                          setSettingsForm(f => ({ ...f, smart_pacing_min_concurrency: value }))
                        }}
                        onValueCommit={(value) => {
                          void autoSaveSettingsPatch({ smart_pacing_min_concurrency: value })
                        }}
                      />
                    </SettingField>
                  </div>
                  <div className={SETTINGS_SWITCH_GRID}>
                    <SettingField
                      label={t('settings.ignoreUsageLimitStatus')}
                      description={t('settings.ignoreUsageLimitStatusHint')}
                      layout="switch"
                    >
                      <Switch
                        checked={settingsForm.ignore_usage_limit_status}
                        onCheckedChange={(checked) => autoSaveBooleanField('ignore_usage_limit_status', checked)}
                      />
                    </SettingField>
                    <SettingField label={t('settings.smartPacingEnabled')} description={t('settings.smartPacingEnabledHint')} layout="switch">
                      <Switch
                        checked={settingsForm.smart_pacing_enabled}
                        onCheckedChange={(checked) => autoSaveBooleanField('smart_pacing_enabled', checked)}
                      />
                    </SettingField>
                  </div>
                </div>
              </SettingsCard>
              {/* 调度策略跨渠道共用，归在通用设置；这里只做导流，避免用户在 Codex 页找不到。 */}
              <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-dashed border-border bg-muted/20 px-4 py-3">
                <div className="flex min-w-0 items-center gap-3">
                  <div className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-muted/70 text-muted-foreground ring-1 ring-border/60">
                    <Layers className="size-4" />
                  </div>
                  <div className="min-w-0">
                    <div className="text-sm font-semibold text-foreground">{t('settings.codexSchedulingHintTitle')}</div>
                    <p className="mt-0.5 text-xs leading-relaxed text-muted-foreground">{t('settings.codexSchedulingHintDesc')}</p>
                  </div>
                </div>
                <Button size="sm" variant="outline" onClick={() => selectTab('general', 'settings-traffic')}>
                  <ChevronRight className="size-3.5" />
                  {t('settings.codexSchedulingHintAction')}
                </Button>
              </div>
              </SettingsSection>

              <SettingsSection id="settings-codex-transport" title={t('settings.nav.codexTransport')} description={t('settings.nav.codexTransportDesc')} icon={<Wifi className="size-4" />}>
              <SettingsCard title={t('settings.codexWebsocket')} description={t('settings.codexWebsocketDesc')} icon={<Wifi className="size-4" />}>
                <div className="space-y-4">
                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4">
                    <SettingField label={t('settings.codexForceWebsocket')} description={t('settings.codexForceWebsocketDesc')} layout="switch">
                      <Switch
                        checked={settingsForm.codex_force_websocket}
                        onCheckedChange={(checked) => autoSaveBooleanField('codex_force_websocket', checked)}
                      />
                    </SettingField>
                    <SettingField label={t('settings.codexRequestCompression')} description={t('settings.codexRequestCompressionDesc')} layout="switch">
                      <Switch
                        checked={settingsForm.codex_request_compression}
                        onCheckedChange={(checked) => autoSaveBooleanField('codex_request_compression', checked)}
                      />
                    </SettingField>
                    <SettingField label={t('settings.codexWSWeakNetworkMode')} description={t('settings.codexWSWeakNetworkModeDesc')} layout="switch">
                      <Switch
                        checked={settingsForm.codex_ws_weak_network_mode}
                        onCheckedChange={(checked) => autoSaveBooleanField('codex_ws_weak_network_mode', checked)}
                      />
                    </SettingField>
                    <SettingField label={t('settings.codexWSKeepaliveEnabled')} description={t('settings.codexWSKeepaliveEnabledDesc')} layout="switch">
                      <Switch
                        checked={settingsForm.codex_ws_keepalive_enabled}
                        disabled={settingsForm.codex_ws_weak_network_mode}
                        onCheckedChange={(checked) => autoSaveBooleanField('codex_ws_keepalive_enabled', checked)}
                      />
                    </SettingField>
                    <SettingField label={t('settings.codexWSHideUpstreamErrors')} description={t('settings.codexWSHideUpstreamErrorsDesc')} layout="switch">
                      <Switch
                        checked={settingsForm.codex_ws_hide_upstream_errors}
                        onCheckedChange={(checked) => autoSaveBooleanField('codex_ws_hide_upstream_errors', checked)}
                      />
                    </SettingField>
                    <SettingField label={t('settings.codexWSSilentRetryEnabled')} description={t('settings.codexWSSilentRetryEnabledDesc')} layout="switch">
                      <Switch
                        checked={settingsForm.codex_ws_silent_retry_enabled}
                        onCheckedChange={(checked) => autoSaveBooleanField('codex_ws_silent_retry_enabled', checked)}
                      />
                    </SettingField>
                    <SettingField label={t('settings.codexWSSizeRouterEnabled')} description={t('settings.codexWSSizeRouterEnabledDesc')} layout="switch">
                      <Switch
                        checked={settingsForm.codex_ws_size_router_enabled}
                        onCheckedChange={(checked) => autoSaveBooleanField('codex_ws_size_router_enabled', checked)}
                      />
                    </SettingField>
                    <SettingField label={t('settings.codexWSFallbackEnabled')} description={t('settings.codexWSFallbackEnabledDesc')} layout="switch">
                      <Switch
                        checked={settingsForm.codex_ws_fallback_enabled}
                        onCheckedChange={(checked) => autoSaveBooleanField('codex_ws_fallback_enabled', checked)}
                      />
                    </SettingField>
                    <SettingField label={t('settings.codexWSFallbackRespectRetryAfter')} description={t('settings.codexWSFallbackRespectRetryAfterDesc')} layout="switch">
                      <Switch
                        checked={settingsForm.codex_ws_fallback_respect_retry_after}
                        disabled={!settingsForm.codex_ws_fallback_enabled}
                        onCheckedChange={(checked) => autoSaveBooleanField('codex_ws_fallback_respect_retry_after', checked)}
                      />
                    </SettingField>
                    <SettingField label={t('settings.codexWSFallbackSessionOn426')} description={t('settings.codexWSFallbackSessionOn426Desc')} layout="switch">
                      <Switch
                        checked={settingsForm.codex_ws_fallback_session_on_426}
                        disabled={!settingsForm.codex_ws_fallback_enabled}
                        onCheckedChange={(checked) => autoSaveBooleanField('codex_ws_fallback_session_on_426', checked)}
                      />
                    </SettingField>
                    <SettingField label={t('settings.codexWSBusyOverflowEnabled')} description={t('settings.codexWSBusyOverflowEnabledDesc')} layout="switch">
                      <Switch
                        checked={settingsForm.codex_ws_busy_overflow_enabled}
                        onCheckedChange={(checked) => autoSaveBooleanField('codex_ws_busy_overflow_enabled', checked)}
                      />
                    </SettingField>
                  </div>

                  <div className={cn(SETTINGS_FIELD_GRID, 'border-t border-border/80 pt-4')}>
                    <SettingField
                      label={t('settings.codexWSKeepaliveInterval')}
                      description={t('settings.codexWSKeepaliveIntervalDesc')}
                      suffix={t('settings.unit.sec')}
                      className={cn((!settingsForm.codex_ws_keepalive_enabled || settingsForm.codex_ws_weak_network_mode) && 'opacity-60')}
                    >
                      <DraftNumberInput
                        min={10}
                        max={600}
                        disabled={!settingsForm.codex_ws_keepalive_enabled || settingsForm.codex_ws_weak_network_mode}
                        value={settingsForm.codex_ws_keepalive_interval_sec}
                        onValueChange={(value) => setSettingsForm(f => ({ ...f, codex_ws_keepalive_interval_sec: value }))}
                        onValueCommit={(value) => {
                          if (!settingsForm.codex_ws_keepalive_enabled || settingsForm.codex_ws_weak_network_mode) return
                          void autoSaveSettingsPatch({
                            codex_ws_keepalive_interval_sec: value,
                          })
                        }}
                      />
                    </SettingField>
                    <SettingField
                      label={t('settings.codexWSFallbackCooldownSeconds')}
                      description={t('settings.codexWSFallbackCooldownSecondsDesc')}
                      suffix={t('settings.unit.sec')}
                      className={cn(!settingsForm.codex_ws_fallback_enabled && 'opacity-60')}
                    >
                      <DraftNumberInput
                        min={1}
                        max={86400}
                        disabled={!settingsForm.codex_ws_fallback_enabled}
                        value={settingsForm.codex_ws_fallback_cooldown_seconds}
                        onValueChange={(value) => setSettingsForm(f => ({ ...f, codex_ws_fallback_cooldown_seconds: value }))}
                        onValueCommit={(value) => {
                          if (settingsForm.codex_ws_fallback_enabled && value !== persistedSettings?.codex_ws_fallback_cooldown_seconds) {
                            void autoSaveSettingsPatch({ codex_ws_fallback_cooldown_seconds: value })
                          }
                        }}
                      />
                    </SettingField>
                    <SettingField
                      label={t('settings.codexWSSilentMaxRetries')}
                      description={t('settings.codexWSSilentMaxRetriesDesc')}
                      suffix={t('settings.unit.times')}
                      className={cn(!settingsForm.codex_ws_silent_retry_enabled && 'opacity-60')}
                    >
                      <DraftNumberInput
                        min={0}
                        max={10}
                        disabled={!settingsForm.codex_ws_silent_retry_enabled}
                        value={settingsForm.codex_ws_silent_max_retries}
                        emptyValue={0}
                        onValueChange={(value) => setSettingsForm(f => ({ ...f, codex_ws_silent_max_retries: value }))}
                        onValueCommit={(value) => {
                          if (!settingsForm.codex_ws_silent_retry_enabled) return
                          void autoSaveSettingsPatch({
                            codex_ws_silent_max_retries: value,
                          })
                        }}
                      />
                    </SettingField>
                    <SettingField
                      label={t('settings.codexWSBusyAcquireMaxWait')}
                      description={t('settings.codexWSBusyAcquireMaxWaitDesc')}
                      suffix={t('settings.unit.sec')}
                    >
                      <DraftNumberInput
                        min={1}
                        max={300}
                        value={settingsForm.codex_ws_busy_acquire_max_wait_sec}
                        onValueChange={(value) => setSettingsForm(f => ({ ...f, codex_ws_busy_acquire_max_wait_sec: value }))}
                        onValueCommit={(value) => {
                          void autoSaveSettingsPatch({
                            codex_ws_busy_acquire_max_wait_sec: value,
                          })
                        }}
                      />
                    </SettingField>
                    <SettingField
                      label={t('settings.codexWSBusyPatience')}
                      description={t('settings.codexWSBusyPatienceDesc')}
                      suffix={t('settings.unit.sec')}
                      className={cn(!settingsForm.codex_ws_busy_overflow_enabled && 'opacity-60')}
                    >
                      <DraftNumberInput
                        min={0}
                        max={300}
                        disabled={!settingsForm.codex_ws_busy_overflow_enabled}
                        value={settingsForm.codex_ws_busy_patience_sec}
                        emptyValue={0}
                        onValueChange={(value) => setSettingsForm(f => ({ ...f, codex_ws_busy_patience_sec: value }))}
                        onValueCommit={(value) => {
                          if (!settingsForm.codex_ws_busy_overflow_enabled) return
                          void autoSaveSettingsPatch({
                            codex_ws_busy_patience_sec: value,
                          })
                        }}
                      />
                    </SettingField>
                    <SettingField
                      label={t('settings.codexWSDownstreamKeepaliveSlots')}
                      description={t('settings.codexWSDownstreamKeepaliveSlotsDesc')}
                    >
                      <DraftNumberInput
                        min={0}
                        max={32}
                        value={settingsForm.codex_ws_downstream_keepalive_slots}
                        emptyValue={8}
                        onValueChange={(value) => setSettingsForm(f => ({ ...f, codex_ws_downstream_keepalive_slots: value }))}
                        onValueCommit={(value) => {
                          void autoSaveSettingsPatch({ codex_ws_downstream_keepalive_slots: value })
                        }}
                      />
                    </SettingField>
                    <SettingField
                      label={t('settings.codexWSStatelessSlots')}
                      description={t('settings.codexWSStatelessSlotsDesc')}
                    >
                      <DraftNumberInput
                        min={0}
                        max={32}
                        value={settingsForm.codex_ws_stateless_slots}
                        emptyValue={8}
                        onValueChange={(value) => setSettingsForm(f => ({ ...f, codex_ws_stateless_slots: value }))}
                        onValueCommit={(value) => {
                          void autoSaveSettingsPatch({
                            codex_ws_stateless_slots: value,
                          })
                        }}
                      />
                    </SettingField>
                  </div>
                </div>
              </SettingsCard>

              <SettingsCard title={t('settings.codexContinueThinking')} description={t('settings.codexContinueThinkingDesc')} icon={<Brain className="size-4" />}>
                <div className="space-y-4">
                  <div className={SETTINGS_SWITCH_ROW}>
                    <SettingField label={t('settings.codexContinueThinking')} description={t('settings.codexContinueThinkingDesc')} layout="switch">
                      <Switch
                        checked={settingsForm.codex_continue_thinking_enabled}
                        onCheckedChange={(checked) => autoSaveBooleanField('codex_continue_thinking_enabled', checked)}
                      />
                    </SettingField>
                  </div>
                  <div className={SETTINGS_FIELD_GRID}>
                    <SettingField
                      label={t('settings.codexContinueMaxRounds')}
                      description={t('settings.codexContinueMaxRoundsDesc')}
                      className={cn(!settingsForm.codex_continue_thinking_enabled && 'opacity-60')}
                    >
                      <DraftNumberInput
                        min={1}
                        max={32}
                        disabled={!settingsForm.codex_continue_thinking_enabled}
                        value={settingsForm.codex_continue_max_rounds}
                        onValueChange={(value) => setSettingsForm(f => ({ ...f, codex_continue_max_rounds: value }))}
                        onValueCommit={(value) => {
                          if (!settingsForm.codex_continue_thinking_enabled) return
                          void autoSaveSettingsPatch({
                            codex_continue_max_rounds: value,
                          })
                        }}
                      />
                    </SettingField>
                  </div>
                </div>
              </SettingsCard>

              {/* 三个只有一个开关的兼容项合并成一张卡逐行排列，说明外显；拆成三张窄卡时开关会被挤成半宽折行。 */}
              <SettingsCard title={t('settings.codexCompatToggles')} description={t('settings.codexCompatTogglesDesc')} icon={<Layers className="size-4" />}>
                <div className={SETTINGS_ROW_LIST}>
                  <SettingField
                    label={t('settings.overflowAutoCompact')}
                    description={t('settings.overflowAutoCompactDesc')}
                    help={t('settings.overflowAutoCompactEnabledDesc')}
                    layout="row"
                  >
                    <Switch
                      aria-label={t('settings.overflowAutoCompactEnabled')}
                      checked={settingsForm.overflow_auto_compact_enabled}
                      onCheckedChange={(checked) => autoSaveBooleanField('overflow_auto_compact_enabled', checked)}
                    />
                  </SettingField>
                  <SettingField
                    label={t('settings.compactViaResponses')}
                    description={t('settings.compactViaResponsesDesc')}
                    help={t('settings.compactViaResponsesEnabledDesc')}
                    layout="row"
                  >
                    <Switch
                      aria-label={t('settings.compactViaResponsesEnabled')}
                      checked={settingsForm.compact_via_responses_enabled}
                      onCheckedChange={(checked) => autoSaveBooleanField('compact_via_responses_enabled', checked)}
                    />
                  </SettingField>
                  <SettingField
                    label={t('settings.codexPreflightSSEPassthrough')}
                    description={t('settings.codexPreflightSSEPassthroughDesc')}
                    help={t('settings.codexPreflightSSEPassthroughEnabledDesc')}
                    layout="row"
                  >
                    <Switch
                      aria-label={t('settings.codexPreflightSSEPassthroughEnabled')}
                      checked={settingsForm.codex_preflight_sse_passthrough_enabled}
                      onCheckedChange={(checked) => autoSaveBooleanField('codex_preflight_sse_passthrough_enabled', checked)}
                    />
                  </SettingField>
                </div>
              </SettingsCard>

              <SettingsCard title={t('settings.persistent.title')} description={t('settings.persistent.description')} icon={<Brain className="size-4" />}>
                <div className={SETTINGS_ROW_LIST}>
                  <SettingField label={t('settings.persistent.silence')} description={t('settings.persistent.silenceDesc')} layout="row">
                    <Switch
                      aria-label={t('settings.persistent.silence')}
                      checked={settingsForm.persistent_silence_exempt}
                      onCheckedChange={(checked) => autoSaveBooleanField('persistent_silence_exempt', checked)}
                    />
                  </SettingField>
                  <SettingField label={t('settings.persistent.background')} description={t('settings.persistent.backgroundDesc')} layout="row">
                    <Switch
                      aria-label={t('settings.persistent.background')}
                      checked={settingsForm.background_responses_enabled}
                      onCheckedChange={(checked) => autoSaveBooleanField('background_responses_enabled', checked)}
                    />
                  </SettingField>
                  <div className={cn(SETTINGS_FIELD_GRID, 'pt-4')}>
                    <SettingField label={t('settings.persistent.timeout')} description={t('settings.persistent.timeoutDesc')} suffix={t('settings.unit.sec')}>
                      <DraftNumberInput
                        aria-label={t('settings.persistent.timeout')}
                        min={0}
                        max={86400}
                        emptyValue={0}
                        value={settingsForm.persistent_first_token_timeout_seconds}
                        onValueChange={(value) => setSettingsForm(f => ({ ...f, persistent_first_token_timeout_seconds: value }))}
                        onValueCommit={(value) => {
                          if (value !== persistedSettings?.persistent_first_token_timeout_seconds) {
                            void autoSaveSettingsPatch({ persistent_first_token_timeout_seconds: value })
                          }
                        }}
                      />
                    </SettingField>
                    <SettingField label={t('settings.persistent.binding')} description={t('settings.persistent.bindingDesc')} suffix={t('settings.unit.hour')}>
                      <DraftNumberInput
                        aria-label={t('settings.persistent.binding')}
                        min={25}
                        max={168}
                        emptyValue={25}
                        value={settingsForm.response_binding_ttl_hours}
                        onValueChange={(value) => setSettingsForm(f => ({ ...f, response_binding_ttl_hours: value }))}
                        onValueCommit={(value) => {
                          if (value !== persistedSettings?.response_binding_ttl_hours) {
                            void autoSaveSettingsPatch({ response_binding_ttl_hours: value })
                          }
                        }}
                      />
                    </SettingField>
                  </div>
                </div>
              </SettingsCard>

              <SettingsCard title={t('settings.codexOverloadPause')} description={t('settings.codexOverloadPauseDesc')} icon={<ShieldAlert className="size-4" />}>
                <div className="space-y-4">
                  <div className={SETTINGS_SWITCH_ROW}>
                    <SettingField label={t('settings.codexOverloadPauseEnabled')} description={t('settings.codexOverloadPauseEnabledDesc')} layout="switch">
                      <Switch
                        checked={settingsForm.codex_overload_pause_enabled}
                        onCheckedChange={(checked) => autoSaveBooleanField('codex_overload_pause_enabled', checked)}
                      />
                    </SettingField>
                  </div>
                  <div className={cn(SETTINGS_FIELD_GRID_3, !settingsForm.codex_overload_pause_enabled && 'opacity-60')}>
                    <SettingField
                      label={t('settings.codexOverloadThreshold')}
                      description={t('settings.codexOverloadThresholdDesc')}
                      suffix="%"
                    >
                      <DraftNumberInput
                        min={1}
                        max={100}
                        disabled={!settingsForm.codex_overload_pause_enabled}
                        value={settingsForm.codex_overload_threshold_percent}
                        emptyValue={20}
                        onValueChange={(value) => setSettingsForm(f => ({ ...f, codex_overload_threshold_percent: value }))}
                        onValueCommit={(value) => {
                          void autoSaveSettingsPatch({ codex_overload_threshold_percent: value })
                        }}
                      />
                    </SettingField>
                    <SettingField
                      label={t('settings.codexOverloadPauseMinutes')}
                      description={t('settings.codexOverloadPauseMinutesDesc')}
                      suffix={t('settings.unit.min')}
                    >
                      <DraftNumberInput
                        min={1}
                        max={1440}
                        disabled={!settingsForm.codex_overload_pause_enabled}
                        value={settingsForm.codex_overload_pause_minutes}
                        emptyValue={30}
                        onValueChange={(value) => setSettingsForm(f => ({ ...f, codex_overload_pause_minutes: value }))}
                        onValueCommit={(value) => {
                          void autoSaveSettingsPatch({ codex_overload_pause_minutes: value })
                        }}
                      />
                    </SettingField>
                    <SettingField
                      label={t('settings.codexOverloadWindow')}
                      description={t('settings.codexOverloadWindowDesc')}
                      suffix={t('settings.unit.min')}
                    >
                      <DraftNumberInput
                        min={1}
                        max={120}
                        disabled={!settingsForm.codex_overload_pause_enabled}
                        value={settingsForm.codex_overload_window_minutes}
                        emptyValue={5}
                        onValueChange={(value) => setSettingsForm(f => ({ ...f, codex_overload_window_minutes: value }))}
                        onValueCommit={(value) => {
                          void autoSaveSettingsPatch({ codex_overload_window_minutes: value })
                        }}
                      />
                    </SettingField>
                  </div>
                </div>
              </SettingsCard>

              <SettingsCard
                title={t('settings.responseCache.title')}
                description={t('settings.responseCache.description')}
                icon={<Database className="size-4" />}
                badge={
                  <Badge variant="outline" className="text-[11px] tabular-nums">
                    {settingsForm.response_cache_config_generation > 0
                      ? t('settings.responseCache.generation', { value: settingsForm.response_cache_config_generation })
                      : t('settings.responseCache.generationPending')}
                  </Badge>
                }
              >
                <div className="space-y-4">
                  <div className={SETTINGS_FIELD_GRID_3}>
                    <SettingField
                      label={t('settings.responseCache.total')}
                      description={t('settings.responseCache.totalDesc')}
                      suffix="MiB"
                    >
                      <DraftNumberInput
                        step={1}
                        integer={true}
                        value={responseCacheBudget.totalMiB}
                        aria-invalid={Boolean(responseCacheValidationError)}
                        onValueChange={(value) => updateResponseCacheBudget('totalMiB', value)}
                        onValueCommit={(value) => commitResponseCacheBudget('totalMiB', value)}
                      />
                    </SettingField>
                    <SettingField
                      label={t('settings.responseCache.entry')}
                      description={t('settings.responseCache.entryDesc')}
                      suffix="MiB"
                    >
                      <DraftNumberInput
                        step={1}
                        integer={true}
                        value={responseCacheBudget.entryMiB}
                        aria-invalid={Boolean(responseCacheValidationError)}
                        onValueChange={(value) => updateResponseCacheBudget('entryMiB', value)}
                        onValueCommit={(value) => commitResponseCacheBudget('entryMiB', value)}
                      />
                    </SettingField>
                    <SettingField
                      label={t('settings.responseCache.reconstruct')}
                      description={t('settings.responseCache.reconstructDesc')}
                      suffix="MiB"
                    >
                      <DraftNumberInput
                        step={1}
                        integer={true}
                        value={responseCacheBudget.reconstructMiB}
                        aria-invalid={Boolean(responseCacheValidationError)}
                        onValueChange={(value) => updateResponseCacheBudget('reconstructMiB', value)}
                        onValueCommit={(value) => commitResponseCacheBudget('reconstructMiB', value)}
                      />
                    </SettingField>
                  </div>
                  {responseCacheValidationMessage ? (
                    <p role="alert" className="text-xs font-medium text-destructive">
                      {responseCacheValidationMessage}
                    </p>
                  ) : null}

                  <SettingField
                    label={t('settings.responseCache.writePolicy')}
                    description={t('settings.responseCache.writePolicyDesc')}
                  >
                    <SegmentedPillGroup
                      value={settingsForm.response_cache_write_policy}
                      onChange={(value) => autoSaveStringField('response_cache_write_policy', value)}
                      options={responseCacheWritePolicyOptions}
                    />
                  </SettingField>

                  {/* 可视化预算分配比例条 (Memory Allocation Bar) */}
                  <div className="rounded-xl border border-border/70 bg-muted/20 p-3.5 space-y-2.5">
                    <div className="flex items-center justify-between text-xs font-semibold">
                      <span className="text-foreground">{t('settings.responseCache.memoryAllocation')}</span>
                      <span className="font-mono text-primary font-bold">{responseCacheBudget.totalMiB} MiB</span>
                    </div>
                    <div className="flex h-2.5 w-full overflow-hidden rounded-full bg-muted shadow-inner">
                      <div
                        className="bg-primary transition-all duration-300"
                        style={{ width: `${Math.min(100, Math.round((responseCacheBudget.entryMiB / Math.max(1, responseCacheBudget.totalMiB)) * 100))}%` }}
                      />
                      <div
                        className="bg-amber-500 transition-all duration-300"
                        style={{ width: `${Math.min(100 - Math.round((responseCacheBudget.entryMiB / Math.max(1, responseCacheBudget.totalMiB)) * 100), Math.round((responseCacheBudget.reconstructMiB / Math.max(1, responseCacheBudget.totalMiB)) * 100))}%` }}
                      />
                      <div
                        className="bg-emerald-500/40 flex-1 transition-all duration-300"
                      />
                    </div>
                    <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-[11px] text-muted-foreground">
                      <div className="flex items-center gap-1.5">
                        <span className="size-2 rounded-full bg-primary" />
                        <span>{t('settings.responseCache.entry')}: <strong className="text-foreground font-mono">{responseCacheBudget.entryMiB} MiB</strong> ({Math.round((responseCacheBudget.entryMiB / Math.max(1, responseCacheBudget.totalMiB)) * 100)}%)</span>
                      </div>
                      <div className="flex items-center gap-1.5">
                        <span className="size-2 rounded-full bg-amber-500" />
                        <span>{t('settings.responseCache.reconstruct')}: <strong className="text-foreground font-mono">{responseCacheBudget.reconstructMiB} MiB</strong> ({Math.round((responseCacheBudget.reconstructMiB / Math.max(1, responseCacheBudget.totalMiB)) * 100)}%)</span>
                      </div>
                      <div className="flex items-center gap-1.5">
                        <span className="size-2 rounded-full bg-emerald-500/60" />
                        <span>{t('settings.responseCache.hotPool')}: <strong className="text-foreground font-mono">{Math.max(0, responseCacheBudget.totalMiB - responseCacheBudget.entryMiB - responseCacheBudget.reconstructMiB)} MiB</strong></span>
                      </div>
                    </div>
                  </div>

                  <div className="rounded-lg border border-primary/15 bg-primary/5 px-3.5 py-3 text-xs leading-relaxed text-muted-foreground">
                    <p>{t('settings.responseCache.l1Note')}</p>
                    <p className="mt-1.5">{t('settings.responseCache.memoryNote')}</p>
                  </div>
                </div>
              </SettingsCard>
              </SettingsSection>

              <SettingsSection id="settings-codex-client" title={t('settings.nav.codexClient')} description={t('settings.nav.codexClientDesc')} icon={<Terminal className="size-4" />}>
              <SettingsCard title={t('settings.codexClientVersionCardTitle')} description={t('settings.codexClientVersionCardDesc')} icon={<RefreshCw className="size-4" />}>
                <div className="space-y-4">
                  <div className="overflow-hidden rounded-xl border border-border/60">
                    <div className="grid grid-cols-2 gap-px bg-border/60 lg:grid-cols-4">
                      {CODEX_CLIENT_SYNC_SOURCES.map((source) => {
                        const version = source.key === 'cli' ? effectiveCliVersion : syncedAppBuilds[source.key]
                        const error = clientSyncErrors[source.key]
                        return (
                          <div key={source.key} className="min-w-0 bg-card px-3.5 py-3">
                            <div className="flex items-center gap-1.5 text-[11px] font-medium text-muted-foreground">
                              <span
                                aria-hidden="true"
                                className={cn('size-1.5 shrink-0 rounded-full', error ? 'bg-destructive' : version ? 'bg-emerald-500' : 'bg-muted-foreground/40')}
                              />
                              <span className="truncate">{source.label}</span>
                            </div>
                            <div
                              className={cn(
                                'mt-1 truncate font-mono text-sm font-semibold tabular-nums',
                                version ? 'text-foreground' : 'text-muted-foreground',
                                syncingCliVersion && 'motion-safe:animate-pulse',
                              )}
                            >
                              {version || t('settings.clientVersionNotSynced')}
                            </div>
                            {error ? (
                              <p className="mt-1 line-clamp-2 break-all text-[11px] leading-snug text-destructive" title={error}>
                                {t('settings.clientVersionSyncKept')} · {error}
                              </p>
                            ) : null}
                          </div>
                        )
                      })}
                    </div>
                    <div className="flex flex-col gap-3 border-t border-border/60 bg-muted/20 px-3.5 py-2.5 sm:flex-row sm:items-center sm:justify-between">
                      <div className="flex flex-wrap items-center gap-x-6 gap-y-2.5">
                        <div className="flex items-center gap-2">
                          <label className="flex cursor-pointer items-center gap-2">
                            <Switch
                              checked={settingsForm.codex_cli_version_sync_enabled}
                              onCheckedChange={(checked) => autoSaveBooleanField('codex_cli_version_sync_enabled', checked)}
                            />
                            <span className="text-[13px] font-medium text-foreground">{t('settings.codexCliVersionAutoSync')}</span>
                          </label>
                          <SettingHelp text={t('settings.codexCliVersionAutoSyncDesc')} />
                        </div>
                        <div className={cn('flex items-center gap-2 transition-opacity', !settingsForm.codex_cli_version_sync_enabled && 'opacity-50')}>
                          <span className="text-[13px] text-muted-foreground">{t('settings.codexCliVersionSyncInterval')}</span>
                          <SettingHelp text={t('settings.codexCliVersionSyncIntervalDesc')} />
                          <div className="relative w-[6.5rem] shrink-0">
                            <DraftNumberInput
                              min={1}
                              max={720}
                              aria-label={t('settings.codexCliVersionSyncInterval')}
                              className="h-8 pr-10 tabular-nums"
                              disabled={!settingsForm.codex_cli_version_sync_enabled}
                              value={settingsForm.codex_cli_version_sync_interval_hours}
                              onValueChange={(value) =>
                                setSettingsForm((f) => ({
                                  ...f,
                                  codex_cli_version_sync_interval_hours: value,
                                }))
                              }
                              onValueCommit={(value) => {
                                if (!settingsForm.codex_cli_version_sync_enabled) return
                                void autoSaveSettingsPatch({
                                  codex_cli_version_sync_interval_hours: value,
                                })
                              }}
                            />
                            <span className="pointer-events-none absolute right-3 top-1/2 -translate-y-1/2 text-[11px] font-medium text-muted-foreground">
                              {t('settings.unit.hour')}
                            </span>
                          </div>
                        </div>
                      </div>
                      <Button size="sm" variant="outline" className="shrink-0 self-start sm:self-auto" onClick={() => void handleSyncCliVersion()} disabled={syncingCliVersion}>
                        <RefreshCw className={cn('size-3.5', syncingCliVersion && 'animate-spin')} />
                        {syncingCliVersion ? t('settings.cliVersionSyncing') : t('settings.cliVersionSyncNow')}
                      </Button>
                    </div>
                  </div>
                  <div className="rounded-lg border border-border/60 p-3">
                    <CodexClientVersionsPanel targets={codexClientVersions} />
                  </div>
                  <div className={SETTINGS_FIELD_GRID}>
                    <SettingField label={t('settings.clientCompatMode')} description={t('settings.clientCompatModeDesc')}>
                      <SegmentedPillGroup
                        value={settingsForm.client_compat_mode}
                        onChange={(value) => autoSaveStringField('client_compat_mode', value)}
                        options={clientCompatOptions}
                      />
                    </SettingField>
                    <SettingField label={t('settings.codexMinCliVersion')} description={t('settings.codexMinCliVersionDesc')}>
                      <div className="flex items-center gap-2">
                        <Input
                          className="min-w-0 flex-1 font-mono tabular-nums"
                          value={settingsForm.codex_min_cli_version}
                          onChange={(e: ChangeEvent<HTMLInputElement>) => setSettingsForm(f => ({ ...f, codex_min_cli_version: e.target.value }))}
                        />
                        {/* 一键把阈值对齐到当前同步到的 CLI 版本；只改表单值,随「保存设置」落库 */}
                        <Button
                          size="sm"
                          variant="outline"
                          className="shrink-0"
                          disabled={!effectiveCliVersion || settingsForm.codex_min_cli_version.trim() === effectiveCliVersion}
                          title={effectiveCliVersion ? t('settings.codexMinCliVersionUseSyncedDesc', { version: effectiveCliVersion }) : t('settings.codexMinCliVersionNoSynced')}
                          onClick={() => setSettingsForm(f => ({ ...f, codex_min_cli_version: effectiveCliVersion }))}
                        >
                          {t('settings.codexMinCliVersionUseSynced')}
                        </Button>
                      </div>
                    </SettingField>
                  </div>
                </div>
              </SettingsCard>

              <SettingsCard title={t('settings.codexConnectionCardTitle')} description={t('settings.codexConnectionCardDesc')} icon={<Fingerprint className="size-4" />}>
                <div className={SETTINGS_FIELD_GRID}>
                  <SettingField label={t('settings.codexFingerprintDefaultMode')} description={t('settings.codexFingerprintDefaultModeDesc')}>
                    <Select
                      value={settingsForm.codex_fingerprint_default_mode || 'off'}
                      onValueChange={(value) => autoSaveStringField('codex_fingerprint_default_mode', value)}
                      options={codexFingerprintDefaultModeOptions}
                    />
                  </SettingField>
                  <SettingField label={t('settings.utlsShutdownTimeout')} description={t('settings.utlsShutdownTimeoutDesc')} suffix={t('settings.unit.min')}>
                    <DraftNumberInput
                      min={1}
                      max={240}
                      className="tabular-nums"
                      value={settingsForm.utls_shutdown_timeout_minutes}
                      onValueChange={(value) => setSettingsForm(f => ({ ...f, utls_shutdown_timeout_minutes: value }))}
                      onValueCommit={(value) => {
                        void autoSaveSettingsPatch({
                          utls_shutdown_timeout_minutes: value,
                        })
                      }}
                    />
                  </SettingField>
                </div>
                <div className="mt-4 border-t border-border/60 pt-4">
                  <div className={SETTINGS_ROW_LIST}>
                    <SettingField
                      label={t('settings.codexTelemetry')}
                      description={t('settings.codexTelemetryDesc')}
                      layout="row"
                    >
                      <Switch
                        aria-label={t('settings.codexTelemetry')}
                        checked={settingsForm.codex_telemetry_enabled}
                        onCheckedChange={(checked) => autoSaveBooleanField('codex_telemetry_enabled', checked)}
                      />
                    </SettingField>
                    <SettingField
                      label={t('settings.codexTelemetryTiming')}
                      description={t('settings.codexTelemetryTimingDesc')}
                      layout="row"
                    >
                      <Switch
                        aria-label={t('settings.codexTelemetryTiming')}
                        checked={settingsForm.codex_telemetry_timing_debug}
                        onCheckedChange={(checked) => autoSaveBooleanField('codex_telemetry_timing_debug', checked)}
                      />
                    </SettingField>
                  </div>
                </div>
              </SettingsCard>

              <SettingsCard title={t('settings.codexClientTitle')} description={t('settings.codexClientDesc')} icon={<Terminal className="size-4" />}>
                <div className="space-y-4">
                  <div className="grid grid-cols-1 gap-4 lg:grid-cols-[minmax(0,15rem)_minmax(0,1fr)]">
                    <SettingField label={t('settings.codexUAMode')} description={t('settings.codexUAModeDesc')}>
                      <SegmentedPillGroup
                        value={codexUAMode}
                        onChange={(value) => patchAndSaveCodexUserAgentConfig({ mode: value === 'pool' ? 'pool' : '' })}
                        options={codexUAModeOptions}
                      />
                    </SettingField>
                    {codexUAMode === 'pool' ? null : (
                      <SettingField label={t('settings.codexUAKind')} description={t('settings.codexUAKindDesc')}>
                        <div className="overflow-x-auto">
                          <SegmentedPillGroup
                            className="min-w-max"
                            value={codexUAKind}
                            onChange={selectCodexUAKind}
                            options={codexUAKindOptions}
                          />
                        </div>
                      </SettingField>
                    )}
                  </div>
                  {codexUAMode === 'pool' ? (
                    <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
                      {CODEX_UA_POOL_KINDS.map((kind) => (
                        <SettingField key={kind} label={`${t('settings.codexUAPoolMix')} · ${codexUAKindLabel(kind)}`} description={t('settings.codexUAPoolMixDesc')}>
                          <Input
                            type="number"
                            min={0}
                            step={1}
                            inputMode="numeric"
                            className="tabular-nums"
                            value={codexUAPoolMixValue(kind)}
                            placeholder={String(codexUADefaultPoolMix[kind] ?? 0)}
                            onChange={(e: ChangeEvent<HTMLInputElement>) => updateCodexUAPoolMix(kind, e.target.value)}
                            onBlur={saveCodexUserAgentConfig}
                          />
                        </SettingField>
                      ))}
                    </div>
                  ) : null}
                  <div className="min-w-0 rounded-xl border border-primary/15 bg-primary/[0.03] px-3.5 py-3">
                    <div className="mb-2 flex items-center gap-1.5 text-[13px] font-semibold text-foreground">
                      <Eye className="size-3.5 text-primary" aria-hidden="true" />
                      {codexUAMode === 'pool' ? t('settings.codexUAPoolPreview') : t('settings.codexUAPreview')}
                    </div>
                    {codexUAPreviewError ? (
                      <div className="break-all text-[11px] leading-5 text-destructive">{codexUAPreviewError}</div>
                    ) : !codexUAPreview ? (
                      <div className="text-[11px] leading-5 text-muted-foreground">{t('settings.codexUAPreviewLoading')}</div>
                    ) : codexUAPreview.persona ? (
                      <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1 font-mono text-[11px] leading-5 text-muted-foreground sm:text-xs">
                        <dt className="text-foreground/70">User-Agent</dt>
                        <dd className="break-all text-foreground">{codexUAPreview.persona.user_agent}</dd>
                        <dt className="text-foreground/70">Originator</dt>
                        <dd className="break-all">{codexUAPreview.persona.originator}</dd>
                        <dt className="text-foreground/70">Version</dt>
                        <dd className="break-all">{codexUAPreview.persona.version}</dd>
                        <dt className="text-foreground/70">{t('settings.codexClientVersions.source')}</dt>
                        <dd>{t(`settings.codexClientVersions.sources.${codexUAPreview.persona.source ?? 'builtin_observed'}`, { defaultValue: codexUAPreview.persona.source ?? 'builtin_observed' })}</dd>
                      </dl>
                    ) : (
                      <ul className="space-y-1 font-mono text-[11px] leading-5 text-muted-foreground sm:text-xs">
                        {(codexUAPreview.samples ?? []).map((sample) => (
                          <li key={`${sample.label}-${sample.account_id ?? 0}`} className="break-all">
                            <span className="text-foreground/70">{sample.label}{sample.account_id ? ` · ${sample.account_id}` : ''}</span>
                            {' '}<span className="text-foreground">{sample.user_agent}</span>
                            <span className="text-foreground/50">{' · '}{sample.originator}</span>
                          </li>
                        ))}
                      </ul>
                    )}
                    {codexUAPreview?.warnings?.length ? (
                      <div className="mt-2 flex items-start gap-1.5 text-[11px] leading-5 text-amber-600 dark:text-amber-400">
                        <CircleAlert className="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />
                        <span>{t('settings.codexUAWarnUnseen', { fields: codexUAPreview.warnings.map((field) => t(`settings.codexUAWarn_${field}`)).join(' / ') })}</span>
                      </div>
                    ) : null}
                  </div>
                  {codexUAMode === 'pool' ? null : (
                    <>
                      <SettingField label={t('settings.codexUserAgentRaw')} description={t('settings.codexUserAgentRawDesc')}>
                        <Input
                          className="font-mono text-xs"
                          value={codexUserAgentConfig.raw_user_agent ?? ''}
                          placeholder="codex-tui/0.160.0 (Linux Unknown; x86_64) xterm-256color (codex-tui; 0.160.0)"
                          onChange={(e: ChangeEvent<HTMLInputElement>) => updateCodexUserAgentConfig({ raw_user_agent: e.target.value })}
                          onBlur={saveCodexUserAgentConfig}
                        />
                      </SettingField>
                      {codexUARawActive ? (
                        <p className="-mt-1.5 text-[11px] leading-relaxed text-amber-600 dark:text-amber-400 sm:text-xs">
                          {t('settings.codexUARawActiveHint')}
                        </p>
                      ) : null}
                      <div className={cn('divide-y divide-border/60 rounded-xl border border-border/60 transition-opacity', codexUARawActive && 'opacity-60')}>
                        <SettingsFieldGroup title={t('settings.codexUAGroupClient')} hint="name/version">
                          <SettingField label={t('settings.codexUAClientName')} description={t('settings.codexUAClientNameDesc')}>
                            <Input
                              value={codexUserAgentConfig.client_name ?? ''}
                              placeholder={codexUAKindSpec?.client_name ?? DEFAULT_CODEX_UA_CONFIG.client_name}
                              disabled={codexUAKind !== 'custom'}
                              onChange={(e: ChangeEvent<HTMLInputElement>) => updateCodexUserAgentConfig({ client_name: e.target.value })}
                              onBlur={saveCodexUserAgentConfig}
                            />
                          </SettingField>
                          <SettingField label={t('settings.codexUAClientVersion')} description={t('settings.codexUAClientVersionDesc')}>
                            <Input
                              value={codexUserAgentConfig.client_version ?? ''}
                              placeholder={codexUAClientVersionPlaceholder}
                              onChange={(e: ChangeEvent<HTMLInputElement>) => updateCodexUserAgentConfig({ client_version: e.target.value })}
                              onBlur={saveCodexUserAgentConfig}
                            />
                          </SettingField>
                        </SettingsFieldGroup>
                        <SettingsFieldGroup title={t('settings.codexUAGroupPlatform')} hint="(os version; arch)">
                          <SettingField label={t('settings.codexUAPlatformPreset')} description={t('settings.codexUAPlatformPresetDesc')}>
                            <Select
                              value={codexUAPlatformPresetValue}
                              onValueChange={applyCodexUAPlatformPreset}
                              options={codexUAPlatformOptions}
                            />
                          </SettingField>
                          <SettingField label={t('settings.codexUAOSName')} description={t('settings.codexUAOSNameDesc')}>
                            <Input
                              value={codexUserAgentConfig.os_name ?? ''}
                              placeholder={codexUAKindSpec?.default_platform.os_name ?? DEFAULT_CODEX_UA_CONFIG.os_name}
                              onChange={(e: ChangeEvent<HTMLInputElement>) => updateCodexUserAgentConfig({ os_name: e.target.value })}
                              onBlur={saveCodexUserAgentConfig}
                            />
                          </SettingField>
                          <SettingField label={t('settings.codexUAOSVersion')} description={t('settings.codexUAOSVersionDesc')}>
                            <Input
                              value={codexUserAgentConfig.os_version ?? ''}
                              placeholder={codexUAKindSpec?.default_platform.os_version ?? DEFAULT_CODEX_UA_CONFIG.os_version}
                              onChange={(e: ChangeEvent<HTMLInputElement>) => updateCodexUserAgentConfig({ os_version: e.target.value })}
                              onBlur={saveCodexUserAgentConfig}
                            />
                          </SettingField>
                          <SettingField label={t('settings.codexUAArch')} description={t('settings.codexUAArchDesc')}>
                            <Input
                              value={codexUserAgentConfig.arch ?? ''}
                              placeholder={codexUAKindSpec?.default_platform.arch ?? DEFAULT_CODEX_UA_CONFIG.arch}
                              onChange={(e: ChangeEvent<HTMLInputElement>) => updateCodexUserAgentConfig({ arch: e.target.value })}
                              onBlur={saveCodexUserAgentConfig}
                            />
                          </SettingField>
                        </SettingsFieldGroup>
                        <SettingsFieldGroup title={t('settings.codexUAGroupTerminal')} hint="TERM_PROGRAM">
                          <SettingField label={t('settings.codexUATerminalPreset')} description={t('settings.codexUATerminalPresetDesc')}>
                            <Select
                              value={codexUATerminalPresetValue}
                              onValueChange={(value) => { if (value !== 'custom') patchAndSaveCodexUserAgentConfig({ terminal: value }) }}
                              options={codexUATerminalOptions}
                            />
                          </SettingField>
                          <SettingField label={t('settings.codexUATerminal')} description={t('settings.codexUATerminalDesc')}>
                            <Input
                              value={codexUserAgentConfig.terminal ?? ''}
                              placeholder={codexUAKindSpec?.default_terminal ?? DEFAULT_CODEX_UA_CONFIG.terminal}
                              onChange={(e: ChangeEvent<HTMLInputElement>) => updateCodexUserAgentConfig({ terminal: e.target.value })}
                              onBlur={saveCodexUserAgentConfig}
                            />
                          </SettingField>
                        </SettingsFieldGroup>
                        <SettingsFieldGroup title={t('settings.codexUAGroupApp')} hint="(app; version)">
                          <SettingField label={t('settings.codexUAAppName')} description={t('settings.codexUAAppNameDesc')}>
                            <div className="space-y-2">
                              {codexUAShowAppNamePreset ? (
                                <Select
                                  value={codexUAAppNamePresetValue}
                                  onValueChange={(value) => { if (value !== 'custom') patchAndSaveCodexUserAgentConfig({ app_name: value }) }}
                                  options={codexUAAppNameOptions}
                                />
                              ) : null}
                              <Input
                                value={codexUserAgentConfig.app_name ?? ''}
                                placeholder={codexUAAppFollowsCLI ? t('settings.codexUAFollowsClient') : codexUAEffectiveAppName}
                                disabled={codexUAAppFollowsCLI || (codexUAKind === 'codex-desktop')}
                                onChange={(e: ChangeEvent<HTMLInputElement>) => updateCodexUserAgentConfig({ app_name: e.target.value })}
                                onBlur={saveCodexUserAgentConfig}
                              />
                            </div>
                          </SettingField>
                          <SettingField label={t('settings.codexUAAppVersion')} description={t('settings.codexUAAppVersionDesc')}>
                            <Input
                              value={codexUserAgentConfig.app_version ?? ''}
                              placeholder={codexUAAppVersionPlaceholder}
                              disabled={codexUAAppFollowsCLI}
                              onChange={(e: ChangeEvent<HTMLInputElement>) => updateCodexUserAgentConfig({ app_version: e.target.value })}
                              onBlur={saveCodexUserAgentConfig}
                            />
                          </SettingField>
                        </SettingsFieldGroup>
                      </div>
                    </>
                  )}
                </div>
              </SettingsCard>
              </SettingsSection>

              <SettingsSection id="settings-codex-images" title={t('settings.nav.codexImages')} description={t('settings.nav.codexImagesDesc')} icon={<ImageIcon className="size-4" />}>
                <SettingsCard title={t('settings.codexImagesDriver')} description={t('settings.codexImagesDriverDesc')} icon={<ImageIcon className="size-4" />}>
                  <div className="space-y-4">
                    <SettingField label={t('settings.codexImagesNative')} description={t('settings.codexImagesNativeDesc')} layout="row">
                      <Switch
                        aria-label={t('settings.codexImagesNative')}
                        checked={settingsForm.codex_images_native_enabled}
                        onCheckedChange={(checked) => autoSaveBooleanField('codex_images_native_enabled', checked)}
                      />
                    </SettingField>
                    <div className={SETTINGS_FIELD_GRID}>
                      <SettingField label={t('settings.codexImagesMainModel')} description={t('settings.codexImagesMainModelDesc')}>
                        <Select
                          value={settingsForm.codex_images_main_model}
                          options={imagesMainModelOptions.filter(({ value }) => !HIDDEN_IMAGE_DRIVER_MODELS.has(value.toLowerCase()))}
                          onValueChange={(value) => autoSaveStringField('codex_images_main_model', value)}
                        />
                      </SettingField>
                    </div>
                    <div className="rounded-lg border border-border/60 bg-muted/20 px-3.5 py-3 text-xs leading-relaxed text-muted-foreground">
                      <p>{t('settings.codexImagesScope')}</p>
                      <p className="mt-1.5">{t('settings.codexImagesFallback')}</p>
                    </div>
                  </div>
                </SettingsCard>
              </SettingsSection>

              <SettingsSection id="settings-models" title={t('settings.nav.models')} description={t('settings.nav.modelsDesc')} icon={<Layers className="size-4" />}>
                <SettingsCard title={t('settings.planModelRules.title')} description={t('settings.planModelRules.description')} icon={<Users className="size-4" />}>
                  <CodexPlanModelAllowlists
                    value={settingsForm.codex_plan_model_allowlists}
                    disabled={!persistedSettings || savingSettings}
                    onSave={rules => autoSaveSettingsPatch({ codex_plan_model_allowlists: rules })}
                  />
                </SettingsCard>
                <SettingsCard title={t('settings.codexModelSync.title')} description={t('settings.codexModelSync.description')} icon={<RefreshCw className="size-4" />}>
                  <SettingField label={t('settings.codexModelSync.scope')}>
                    <Select
                      aria-label={t('settings.codexModelSync.scope')}
                      value={settingsForm.codex_model_auto_sync_mode}
                      options={(['off', 'free', 'all'] as const).map(value => ({ value, label: t(`settings.codexModelSync.${value}`) }))}
                      onValueChange={value => autoSaveStringField('codex_model_auto_sync_mode', value)}
                    />
                  </SettingField>
                </SettingsCard>
                <ModelRegistryOverview
                  items={visibleModelItems}
                  lastSyncedLabel={modelsLastSyncedLabel}
                  sourceUrl={modelsSourceLabel}
                  syncing={syncingModels}
                  onSync={() => void handleSyncModels()}
                  onOpen={() => setModelPanel('registry')}
                />
                <div className="space-y-2.5">
                  <div className="flex flex-wrap items-center justify-between gap-2 px-0.5 text-[11px] font-semibold uppercase tracking-wider text-muted-foreground/90">
                    {t('settings.modelRulesTitle')}
                    <Button variant="outline" size="sm" onClick={() => selectTab('general', 'settings-headers')}>
                      {t('settings.headers.title')}
                      <ArrowUpRight className="size-3.5" />
                    </Button>
                  </div>
                  <div className="grid gap-3 sm:grid-cols-2">
                    <ModelRuleCard
                      icon={<ChannelLogo channel="claude" size={16} />}
                      title={t('settings2.anthropicModelMapping')}
                      description={t('settings2.anthropicModelMappingDesc')}
                      count={anthropicMappingEntries.length}
                      preview={<ModelMappingPreview entries={anthropicMappingEntries} />}
                      dirty={dirtyKeySet.has(MODEL_PANEL_FIELDS.anthropic)}
                      onOpen={() => setModelPanel('anthropic')}
                    />
                    <ModelRuleCard
                      icon={<Shuffle />}
                      title={t('settings2.codexModelMapping')}
                      description={t('settings2.codexModelMappingDesc')}
                      count={codexMappingEntries.length}
                      preview={<ModelMappingPreview entries={codexMappingEntries} />}
                      dirty={dirtyKeySet.has(MODEL_PANEL_FIELDS.codex)}
                      onOpen={() => setModelPanel('codex')}
                    />
                    <ModelRuleCard
                      icon={<Brain />}
                      title={t('settings2.reasoningEffortModels')}
                      description={t('settings2.reasoningEffortModelsDesc')}
                      count={reasoningEffortAliases.length}
                      preview={<ModelChipPreview labels={reasoningEffortAliases.slice(0, MODEL_REGISTRY_PREVIEW_LIMIT)} />}
                      dirty={dirtyKeySet.has(MODEL_PANEL_FIELDS.reasoning)}
                      onOpen={() => setModelPanel('reasoning')}
                    />
                    <ModelRuleCard
                      icon={<Braces />}
                      title={t('settings2.payloadRules')}
                      description={t('settings2.payloadRulesDesc')}
                      count={payloadRuleCount}
                      preview={<ModelChipPreview labels={payloadRuleGroupLabels} />}
                      external
                      onOpen={() => navigate('/payload-rules')}
                    />
                  </div>
                </div>

                <Sheet open={modelPanel !== null} onOpenChange={(open) => { if (!open) setModelPanel(null) }}>
                  <SheetContent
                    side="right"
                    className="sm:w-[min(calc(100%-2rem),720px)] sm:max-w-[min(calc(100%-2rem),720px)]"
                    onOpenAutoFocus={(event) => {
                      event.preventDefault()
                      ;(event.currentTarget as HTMLElement | null)?.focus()
                    }}
                  >
                    {modelPanelMeta ? (
                      <SheetHeader>
                        <div className="flex items-start gap-3">
                          <div className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary ring-1 ring-inset ring-primary/20 [&_svg]:size-4">
                            {modelPanelMeta.icon}
                          </div>
                          <div className="min-w-0 flex-1 space-y-1">
                            <div className="flex flex-wrap items-center gap-2">
                              <SheetTitle>{modelPanelMeta.title}</SheetTitle>
                              <Badge variant="secondary" className="tabular-nums">{modelPanelMeta.count}</Badge>
                            </div>
                            <SheetDescription className="text-xs leading-relaxed">{modelPanelMeta.description}</SheetDescription>
                          </div>
                        </div>
                      </SheetHeader>
                    ) : null}
                    <SheetBody className="space-y-4">
                      {modelPanel === 'registry' ? (
                        <ModelRegistryPanel
                          items={visibleModelItems}
                          lastSyncedLabel={modelsLastSyncedLabel}
                          syncing={syncingModels}
                          onSync={() => void handleSyncModels()}
                        />
                      ) : null}
                      {modelPanel === 'anthropic' ? (
                        <ModelMappingEditor
                          value={settingsForm.model_mapping}
                          onChange={(v) => setSettingsForm((f) => ({ ...f, model_mapping: v }))}
                          fallbackEntries={defaultClaudeModelMappingEntries}
                          sourceLabel={t('settings2.anthropicModel')}
                          targetLabel={t('settings2.codexModel')}
                          sourcePlaceholder="claude-opus-4-6"
                          targetPlaceholder="gpt-5.5"
                        />
                      ) : null}
                      {modelPanel === 'codex' ? (
                        <ModelMappingEditor
                          value={settingsForm.codex_model_mapping}
                          onChange={(v) => setSettingsForm((f) => ({ ...f, codex_model_mapping: v }))}
                          sourceOptions={codexModelOptions}
                          targetOptions={codexModelOptions}
                          sourceLabel={t('settings2.requestedModel')}
                          targetLabel={t('settings2.targetModel')}
                          sourcePlaceholder="gpt-5.2"
                          targetPlaceholder="gpt-5.5"
                        />
                      ) : null}
                      {modelPanel === 'reasoning' ? (
                        <ReasoningEffortModelsEditor
                          value={settingsForm.reasoning_effort_models}
                          onChange={(v) => setSettingsForm((f) => ({ ...f, reasoning_effort_models: v }))}
                          baseModelOptions={textModelOptions}
                        />
                      ) : null}
                    </SheetBody>
                    {modelPanelField ? (
                      <SheetFooter className="gap-3 sm:flex-row sm:items-center sm:justify-between">
                        <div className="flex min-w-0 items-start gap-2 text-xs">
                          <span
                            className={cn('mt-1 size-2 shrink-0 rounded-full', modelPanelDirty ? 'bg-amber-500' : 'bg-emerald-500')}
                            aria-hidden="true"
                          />
                          <div className="min-w-0">
                            <div className="font-medium text-foreground">
                              {modelPanelDirty ? t('settings.modelPanelUnsaved') : t('settings.saveStatusSaved')}
                            </div>
                            {modelPanelOtherDirtyCount > 0 ? (
                              <p className="mt-0.5 text-[11px] text-muted-foreground">
                                {t('settings.modelPanelOtherDirty', { n: modelPanelOtherDirtyCount })}
                              </p>
                            ) : null}
                          </div>
                        </div>
                        <div className="flex shrink-0 items-center gap-2 max-sm:w-full">
                          {modelPanelDirty ? (
                            <Button
                              variant="ghost"
                              size="sm"
                              className="max-sm:flex-1"
                              onClick={() => discardSettingsField(modelPanelField)}
                              disabled={savingSettings}
                            >
                              <RotateCcw className="size-3.5" />
                              {t('settings.discardChanges')}
                            </Button>
                          ) : null}
                          <Button
                            size="sm"
                            className="max-sm:flex-1"
                            onClick={() => void handleSaveSettings()}
                            disabled={dirtyCount === 0 || savingSettings || autoSaveStatus === 'saving'}
                          >
                            <Save className="size-3.5" />
                            {saveButtonLabel}
                          </Button>
                        </div>
                      </SheetFooter>
                    ) : null}
                  </SheetContent>
                </Sheet>
              </SettingsSection>
            </>
          ) : null}

          {activeTab === 'claude' ? (
            <>
              <SettingsSection id="settings-claude" title={t('settings.nav.claude')} description={t('settings.nav.claudeDesc')} icon={<ChannelLogo channel="claude" size={16} />}>
                <ChannelConnectivityTestCard channel="claude" />
                <ClaudeCodeSettingsCard />
              </SettingsSection>
            </>
          ) : null}

          {activeTab === 'kiro' ? (
            <SettingsSection id="settings-kiro" title={t('settings.nav.kiro')} description={t('settings.nav.kiroDesc')} icon={<ChannelLogo channel="kiro" size={16} />}>
              <ChannelConnectivityTestCard channel="kiro" />
              <KiroSettingsCard />
            </SettingsSection>
          ) : null}

          {activeTab === 'opencode' ? (
            <SettingsSection id="settings-opencode" title={t('settings.nav.opencode', { defaultValue: 'OpenCode' })} description={t('settings.nav.opencodeDesc')} icon={<ChannelLogo channel="opencode" size={16} />}>
              <ChannelConnectivityTestCard channel="opencode" />
            </SettingsSection>
          ) : null}

          {activeTab === 'antigravity' ? (
            <>
              <SettingsSection id="settings-antigravity" title={t('settings.nav.antigravity')} description={t('settings.nav.antigravityDesc')} icon={<ChannelLogo channel="antigravity" size={16} />}>
              <ChannelConnectivityTestCard channel="antigravity" />
              <AntigravityModelRedirectCard />
              <AntigravityThinkingCard />
              <AntigravityQuotaSettingsCard />
              <SettingsCard
                title={t('settings.antigravityOAuth.title')}
                description={t('settings.antigravityOAuth.description')}
                icon={<Shield className="size-4" />}
              >
                <div className="space-y-4">
                  {(settingsForm.antigravity_oauth_env_clients?.length ?? 0) > 0 && (
                    <div className="space-y-1.5 rounded-md border border-dashed border-border/70 p-3 text-xs text-muted-foreground">
                      <div>{t('settings.antigravityOAuth.envClientsHint')}</div>
                      {settingsForm.antigravity_oauth_env_clients?.map(client => (
                        <div key={client.key} className="flex items-center gap-2 font-mono">
                          <Badge variant="outline" className="text-[11px]">{client.key}</Badge>
                          <span className="truncate">{client.client_id}</span>
                        </div>
                      ))}
                    </div>
                  )}
                  {settingsForm.antigravity_oauth_using_builtin && settingsForm.antigravity_oauth_builtin_client && (
                    <div className="space-y-1.5 rounded-md border border-dashed border-border/70 p-3 text-xs text-muted-foreground">
                      <div>{t('settings.antigravityOAuth.builtinHint')}</div>
                      <div className="flex items-center gap-2 font-mono">
                        <Badge variant="outline" className="text-[11px]">{settingsForm.antigravity_oauth_builtin_client.key}</Badge>
                        <span className="truncate">{settingsForm.antigravity_oauth_builtin_client.client_id}</span>
                      </div>
                    </div>
                  )}
                  {agOAuth.rows.length === 0 ? (
                    <div className="text-sm text-muted-foreground">{t('settings.antigravityOAuth.empty')}</div>
                  ) : (
                    <div className="space-y-2">
                      <div className="hidden gap-2 text-xs text-muted-foreground sm:grid sm:grid-cols-[minmax(0,1fr)_minmax(0,2fr)_minmax(0,2fr)_2rem]">
                        <span>{t('settings.antigravityOAuth.key')}</span>
                        <span>{t('settings.antigravityOAuth.clientId')}</span>
                        <span>{t('settings.antigravityOAuth.clientSecret')}</span>
                        <span />
                      </div>
                      {agOAuth.rows.map((row, index) => (
                        <div key={index} className="grid items-center gap-2 sm:grid-cols-[minmax(0,1fr)_minmax(0,2fr)_minmax(0,2fr)_2rem]">
                          <Input
                            value={row.key}
                            placeholder={t('settings.antigravityOAuth.keyPlaceholder')}
                            onChange={(e: ChangeEvent<HTMLInputElement>) => updateAgOAuthRow(index, { key: e.target.value })}
                          />
                          <Input
                            value={row.client_id}
                            placeholder={t('settings.antigravityOAuth.clientIdPlaceholder')}
                            onChange={(e: ChangeEvent<HTMLInputElement>) => updateAgOAuthRow(index, { client_id: e.target.value })}
                          />
                          <Input
                            type="password"
                            autoComplete="new-password"
                            value={row.client_secret ?? ''}
                            placeholder={row.has_secret ? t('settings.antigravityOAuth.secretKeepPlaceholder') : t('settings.antigravityOAuth.secretRequiredPlaceholder')}
                            onChange={(e: ChangeEvent<HTMLInputElement>) => updateAgOAuthRow(index, { client_secret: e.target.value })}
                          />
                          <Button
                            variant="ghost"
                            size="icon"
                            aria-label={t('common.delete')}
                            onClick={() => removeAgOAuthRow(index)}
                          >
                            <Trash2 className="size-4" />
                          </Button>
                        </div>
                      ))}
                    </div>
                  )}
                  <Button variant="outline" size="sm" onClick={addAgOAuthRow}>
                    {t('settings.antigravityOAuth.addClient')}
                  </Button>
                  <div className={SETTINGS_FIELD_GRID_3}>
                    <SettingField
                      label={t('settings.antigravityOAuth.activeKey')}
                      description={
                        settingsForm.antigravity_oauth_client_key_env_override
                          ? t('settings.antigravityOAuth.activeKeyEnvOverride', {
                              value: settingsForm.antigravity_oauth_active_key_effective || '',
                            })
                          : t('settings.antigravityOAuth.activeKeyDesc')
                      }
                    >
                      <Select
                        value={agOAuth.activeKey}
                        disabled={settingsForm.antigravity_oauth_client_key_env_override}
                        onValueChange={(value: string) => setAgOAuthDraft({ ...agOAuth, activeKey: value })}
                        options={[
                          { label: t('settings.antigravityOAuth.activeKeyAuto'), value: '' },
                          ...agOAuth.rows
                            .map(row => row.key.trim().toLowerCase())
                            .filter(key => key !== '')
                            .map(key => ({ label: key, value: key })),
                        ]}
                      />
                    </SettingField>
                  </div>
                  <div className="flex items-center gap-2">
                    <Button size="sm" onClick={() => void saveAgOAuth()} disabled={!agOAuthDirty || agOAuthSaving}>
                      {agOAuthSaving ? t('common.saving') : t('common.save')}
                    </Button>
                    {agOAuthDirty && !agOAuthSaving && (
                      <Button variant="ghost" size="sm" onClick={() => setAgOAuthDraft(null)}>
                        {t('common.cancel')}
                      </Button>
                    )}
                  </div>
                </div>
              </SettingsCard>
              </SettingsSection>
            </>
          ) : null}

          {activeTab === 'grok' ? (
            <>
              <SettingsSection id="settings-grok" title={t('settings.nav.grok')} description={t('settings.nav.grokDesc')} icon={<ChannelLogo channel="grok" size={16} />}>
              <SettingsCard title={t('settings.grokSettingsTitle')} description={t('settings.grokSettingsDesc')} icon={<ChannelLogo channel="grok" size={16} />}>
                {/* 与「探测调度」一致：表单控件同宽网格，开关单独一行，避免 switch 卡片与 input 混排导致高低宽不一致。 */}
                <div className="space-y-4">
                  <div className={SETTINGS_FIELD_GRID_3}>
                    <SettingField label={t('settings.grokAffinityMode')} description={t('settings.grokAffinityModeDesc')}>
                      <Select
                        value={settingsForm.grok_affinity_mode || 'strict'}
                        onValueChange={(value) => autoSaveStringField('grok_affinity_mode', value)}
                        options={grokAffinityModeOptions}
                      />
                    </SettingField>
                    <SettingField
                      label={t('settings.grokProbeInterval')}
                      description={t('settings.grokProbeIntervalDesc')}
                      suffix={t('settings.unit.min')}
                    >
                      <DraftNumberInput
                        min={5}
                        max={1440}
                        step={5}
                        integer
                        emptyValue={30}
                        disabled={!settingsForm.grok_probe_enabled}
                        value={settingsForm.grok_probe_interval_minutes ?? 30}
                        onValueChange={(value) => {
                          setSettingsForm(f => ({ ...f, grok_probe_interval_minutes: value }))
                        }}
                        onValueCommit={(value) => {
                          const v = value < 5 ? 5 : value
                          void autoSaveSettingsPatch({ grok_probe_interval_minutes: v })
                        }}
                      />
                    </SettingField>
                    <SettingField
                      label={t('settings.grokMaxRateLimitRetries')}
                      description={t('settings.grokMaxRateLimitRetriesDesc')}
                      suffix={t('settings.unit.times')}
                    >
                      <DraftNumberInput
                        min={0}
                        max={20}
                        step={1}
                        integer
                        emptyValue={0}
                        value={settingsForm.grok_max_rate_limit_retries ?? 0}
                        onValueChange={(value) => {
                          setSettingsForm(f => ({ ...f, grok_max_rate_limit_retries: value }))
                        }}
                        onValueCommit={(value) => {
                          const v = value < 0 ? 0 : value
                          void autoSaveSettingsPatch({ grok_max_rate_limit_retries: v })
                        }}
                      />
                    </SettingField>
                  </div>
                  <div className={SETTINGS_SWITCH_GRID}>
                    <SettingField label={t('settings.grokProbeEnabled')} description={t('settings.grokProbeEnabledDesc')} layout="switch">
                      <Switch
                        checked={settingsForm.grok_probe_enabled}
                        onCheckedChange={(checked) => autoSaveBooleanField('grok_probe_enabled', checked)}
                      />
                    </SettingField>
                    <SettingField label={t('settings.grokFollowUpEffortEnabled')} description={t('settings.grokFollowUpEffortEnabledDesc')} layout="switch">
                      <Switch
                        checked={settingsForm.grok_follow_up_effort_enabled}
                        onCheckedChange={(checked) => autoSaveBooleanField('grok_follow_up_effort_enabled', checked)}
                      />
                    </SettingField>
                  </div>
                  <div className={SETTINGS_FIELD_GRID_3}>
                    <SettingField label={t('settings.grokFollowUpToolEffort')} description={t('settings.grokFollowUpToolEffortDesc')}>
                      <Select
                        value={settingsForm.grok_follow_up_tool_effort || 'medium'}
                        disabled={!settingsForm.grok_follow_up_effort_enabled}
                        onValueChange={(value) => autoSaveStringField('grok_follow_up_tool_effort', value)}
                        options={grokFollowUpEffortOptions}
                      />
                    </SettingField>
                    <SettingField label={t('settings.grokFollowUpSmallEffort')} description={t('settings.grokFollowUpSmallEffortDesc')}>
                      <Select
                        value={settingsForm.grok_follow_up_small_effort || 'low'}
                        disabled={!settingsForm.grok_follow_up_effort_enabled}
                        onValueChange={(value) => autoSaveStringField('grok_follow_up_small_effort', value)}
                        options={grokFollowUpEffortOptions}
                      />
                    </SettingField>
                  </div>
                  <div className={SETTINGS_SWITCH_ROW}>
                    <SettingField label={t('settings.grokQualityGuardEnabled')} description={t('settings.grokQualityGuardEnabledDesc')} layout="switch">
                      <Switch
                        checked={settingsForm.grok_quality_guard_enabled}
                        onCheckedChange={(checked) => autoSaveBooleanField('grok_quality_guard_enabled', checked)}
                      />
                    </SettingField>
                  </div>
                  <div className={SETTINGS_FIELD_GRID_3}>
                    <SettingField
                      label={t('settings.grokQualityGuardMaxAttempts')}
                      description={t('settings.grokQualityGuardMaxAttemptsDesc')}
                      suffix={t('settings.unit.times')}
                    >
                      <DraftNumberInput
                        min={1}
                        max={20}
                        step={1}
                        integer
                        emptyValue={6}
                        disabled={!settingsForm.grok_quality_guard_enabled}
                        value={settingsForm.grok_quality_guard_max_attempts ?? 6}
                        onValueChange={(value) => {
                          setSettingsForm(f => ({ ...f, grok_quality_guard_max_attempts: value }))
                        }}
                        onValueCommit={(value) => {
                          const v = value < 1 ? 1 : value
                          void autoSaveSettingsPatch({ grok_quality_guard_max_attempts: v })
                        }}
                      />
                    </SettingField>
                    <SettingField
                      label={t('settings.grokQualityGuardHoldTimeout')}
                      description={t('settings.grokQualityGuardHoldTimeoutDesc')}
                      suffix={t('settings.unit.sec')}
                    >
                      <DraftNumberInput
                        min={5}
                        max={300}
                        step={5}
                        integer
                        emptyValue={30}
                        disabled={!settingsForm.grok_quality_guard_enabled}
                        value={settingsForm.grok_quality_guard_hold_timeout_sec ?? 30}
                        onValueChange={(value) => {
                          setSettingsForm(f => ({ ...f, grok_quality_guard_hold_timeout_sec: value }))
                        }}
                        onValueCommit={(value) => {
                          const v = value < 5 ? 5 : value
                          void autoSaveSettingsPatch({ grok_quality_guard_hold_timeout_sec: v })
                        }}
                      />
                    </SettingField>
                    <SettingField
                      label={t('settings.grokQualityGuardCooldownHours')}
                      description={t('settings.grokQualityGuardCooldownHoursDesc')}
                      suffix={t('settings.unit.hour')}
                    >
                      <DraftNumberInput
                        min={1}
                        max={168}
                        step={1}
                        integer
                        emptyValue={12}
                        disabled={!settingsForm.grok_quality_guard_enabled}
                        value={settingsForm.grok_quality_guard_account_cooldown_hours ?? 12}
                        onValueChange={(value) => {
                          setSettingsForm(f => ({ ...f, grok_quality_guard_account_cooldown_hours: value }))
                        }}
                        onValueCommit={(value) => {
                          const v = value < 1 ? 1 : value
                          void autoSaveSettingsPatch({ grok_quality_guard_account_cooldown_hours: v })
                        }}
                      />
                    </SettingField>
                    <SettingField label={t('settings.grokQualityGuardOnExhausted')} description={t('settings.grokQualityGuardOnExhaustedDesc')}>
                      <Select
                        value={settingsForm.grok_quality_guard_on_exhausted || 'fail_closed'}
                        disabled={!settingsForm.grok_quality_guard_enabled}
                        onValueChange={(value) => autoSaveStringField('grok_quality_guard_on_exhausted', value)}
                        options={grokQualityGuardOnExhaustedOptions}
                      />
                    </SettingField>
                  </div>
                  <div className={SETTINGS_FIELD_GRID_3}>
                    {/* client_id 同时可由环境变量 GROK_OAUTH_CLIENT_ID 指定，且环境变量优先级更高；
                        被覆盖时这里禁用输入并说明当前生效值，避免用户以为改了却不起作用。 */}
                    <SettingField
                      className="sm:col-span-2 xl:col-span-3"
                      label={t('settings.grokOAuthClientId')}
                      description={
                        settingsForm.grok_oauth_client_id_env_override
                          ? t('settings.grokOAuthClientIdEnvOverride', {
                              value: settingsForm.grok_oauth_client_id_effective || '',
                            })
                          : t('settings.grokOAuthClientIdDesc')
                      }
                    >
                      <Input
                        value={settingsForm.grok_oauth_client_id ?? ''}
                        disabled={settingsForm.grok_oauth_client_id_env_override}
                        placeholder={t('settings.grokOAuthClientIdPlaceholder')}
                        onChange={(e: ChangeEvent<HTMLInputElement>) =>
                          setSettingsForm(f => ({ ...f, grok_oauth_client_id: e.target.value }))
                        }
                        onBlur={(e) => autoSaveStringField('grok_oauth_client_id', e.currentTarget.value.trim())}
                      />
                    </SettingField>
                  </div>
                </div>
              </SettingsCard>
              </SettingsSection>
            </>
          ) : null}

          {activeTab === 'appearance' ? (
            <>
              <SettingsSection id="settings-appearance" title={t('settings.nav.appearance')} description={t('settings.nav.appearanceDesc')} icon={<Palette className="size-4" />}>
                <SettingsCard title={t('settings.display')} icon={<Palette className="size-4" />}>
                  <div className="space-y-4">
                    <div className={SETTINGS_FIELD_GRID}>
                      <SettingField label={t('settings.siteName')} description={t('settings.siteNameDesc')}>
                        <Input
                          value={settingsForm.site_name}
                          maxLength={80}
                          placeholder="CodexProxy"
                          onChange={(e: ChangeEvent<HTMLInputElement>) => setSettingsForm(f => ({ ...f, site_name: e.target.value }))}
                        />
                      </SettingField>
                      <SettingField label={t('settings.timezone')} description={t('settings.timezoneDesc')}>
                        <DisplayTimezoneSelect />
                      </SettingField>
                    </div>
                    <SettingField label={t('settings.siteLogo')} description={t('settings.siteLogoDesc')}>
                      <div className="flex items-center gap-3">
                        <div className="flex size-11 shrink-0 items-center justify-center overflow-hidden rounded-lg border border-border bg-background shadow-sm">
                          <img src={siteLogoPreview} alt={settingsForm.site_name || 'CodexProxy'} className="size-full object-cover" />
                        </div>
                        <div className="min-w-0 flex-1 space-y-2">
                          <Input
                            value={settingsForm.site_logo}
                            placeholder="/favicon.png or https://..."
                            onChange={(e: ChangeEvent<HTMLInputElement>) => setSettingsForm(f => ({ ...f, site_logo: e.target.value }))}
                          />
                          <div className="flex flex-wrap gap-2">
                            <Button type="button" variant="outline" size="sm" onClick={() => logoFileInputRef.current?.click()}>
                              <Upload className="size-3.5" />
                              {t('settings.siteLogoUpload')}
                            </Button>
                            <Button type="button" variant="ghost" size="sm" onClick={() => setSettingsForm(f => ({ ...f, site_logo: '' }))}>
                              <X className="size-3.5" />
                              {t('settings.siteLogoReset')}
                            </Button>
                          </div>
                          <input
                            ref={logoFileInputRef}
                            type="file"
                            accept="image/png,image/jpeg,image/svg+xml,.png,.jpg,.jpeg,.svg"
                            className="hidden"
                            onChange={handleSiteLogoUpload}
                          />
                        </div>
                      </div>
                    </SettingField>
                    <div className={SETTINGS_SWITCH_ROW}>
                      <SettingField label={t('settings.showFullUsageNumbers')} description={t('settings.showFullUsageNumbersDesc')} layout="switch">
                        <Switch
                          checked={settingsForm.show_full_usage_numbers}
                          onCheckedChange={(checked) => autoSaveBooleanField('show_full_usage_numbers', checked)}
                        />
                      </SettingField>
                      <SettingField label={t('settings.showUpstreamModelMismatch')} description={t('settings.showUpstreamModelMismatchDesc')} layout="switch">
                        <Switch
                          checked={settingsForm.show_upstream_model_mismatch}
                          onCheckedChange={(checked) => autoSaveBooleanField('show_upstream_model_mismatch', checked)}
                        />
                      </SettingField>
                    </div>
                  </div>
                </SettingsCard>

              <SettingsCard title={t('settings.backgroundImage')} description={t('settings.backgroundImageDesc')} icon={<ImageIcon className="size-4" />}>
                <div className="grid gap-5 xl:grid-cols-[minmax(0,1.4fr)_minmax(280px,0.6fr)] xl:items-start">
                  <div className="relative aspect-[16/7] min-h-[180px] overflow-hidden rounded-xl border border-border/80 bg-muted/40 shadow-inner max-sm:aspect-[4/3] sm:min-h-[220px]">
                    {backgroundImagePreview && backgroundIsVideo ? (
                      <video
                        src={backgroundImagePreview}
                        className="size-full object-cover"
                        style={{
                          opacity: Math.min(100, Math.max(0, settingsForm.background_opacity)) / 100,
                          filter: settingsForm.background_blur > 0 ? `blur(${settingsForm.background_blur}px)` : undefined,
                          transform: settingsForm.background_blur > 0 ? 'scale(1.04)' : undefined,
                        }}
                        autoPlay
                        muted
                        loop
                        playsInline
                      />
                    ) : backgroundImagePreview ? (
                      <img
                        src={backgroundImagePreview}
                        alt=""
                        className="size-full object-cover"
                        style={{
                          opacity: Math.min(100, Math.max(0, settingsForm.background_opacity)) / 100,
                          filter: settingsForm.background_blur > 0 ? `blur(${settingsForm.background_blur}px)` : undefined,
                          transform: settingsForm.background_blur > 0 ? 'scale(1.04)' : undefined,
                        }}
                      />
                    ) : (
                      <div className="flex size-full items-center justify-center text-xs font-medium text-muted-foreground bg-gradient-to-br from-primary/10 via-muted/30 to-background">
                        {t('settings.backgroundImageEmpty')}
                      </div>
                    )}
                    {/* 毛玻璃效果实时预览卡片 (Glassmorphism Live Preview Overlay) */}
                    <div
                      className="absolute inset-x-4 bottom-4 flex items-center justify-between rounded-xl border border-white/20 bg-background/60 p-3 shadow-lg backdrop-blur-md dark:border-white/10 dark:bg-black/50"
                      style={{
                        backgroundColor: `rgba(var(--bg-card-rgb, 255, 255, 255), ${Math.min(1, Math.max(0, settingsForm.background_glass_opacity / 100))})`,
                        backdropFilter: `blur(${settingsForm.background_glass_blur}px)`,
                        WebkitBackdropFilter: `blur(${settingsForm.background_glass_blur}px)`,
                      }}
                    >
                      <div className="flex items-center gap-2.5">
                        {siteLogoPreview ? (
                          <img src={siteLogoPreview} alt="" className="size-6 rounded object-contain shadow-2xs" />
                        ) : (
                          <div className="size-6 rounded bg-primary/20 flex items-center justify-center text-[10px] font-bold text-primary">
                            CP
                          </div>
                        )}
                        <div className="space-y-0.5">
                          <div className="text-xs font-bold leading-none text-foreground">{settingsForm.site_name || 'CodexProxy'}</div>
                          <div className="text-[10px] text-muted-foreground">{t('settings.glassPreview')}</div>
                        </div>
                      </div>
                      <Badge variant="outline" className="text-[10px] border-primary/30 bg-primary/10 text-primary font-mono">
                        {settingsForm.background_glass_opacity}% glass
                      </Badge>
                    </div>
                  </div>
                  <div className="flex min-w-0 flex-col gap-4">
                    <div className="min-w-0 space-y-2.5">
                      <Input
                        value={settingsForm.background_image}
                        placeholder="/wallpaper.jpg or https://..."
                        onChange={(e: ChangeEvent<HTMLInputElement>) => setSettingsForm(f => ({ ...f, background_image: e.target.value }))}
                      />
                      <div className="flex flex-wrap gap-2">
                        <Button type="button" variant="outline" size="sm" onClick={() => backgroundFileInputRef.current?.click()}>
                          <Upload className="size-3.5" />
                          {t('settings.backgroundImageUpload')}
                        </Button>
                        <Button type="button" variant="ghost" size="sm" onClick={() => setSettingsForm(f => ({ ...f, background_image: '' }))}>
                          <X className="size-3.5" />
                          {t('settings.backgroundImageReset')}
                        </Button>
                      </div>
                      <input
                        ref={backgroundFileInputRef}
                        type="file"
                        accept="image/png,image/jpeg,image/webp,image/svg+xml,video/mp4,.png,.jpg,.jpeg,.webp,.svg,.mp4"
                        className="hidden"
                        onChange={handleBackgroundImageUpload}
                      />
                    </div>
                    <div className="grid gap-3.5 rounded-lg border border-border/60 bg-muted/15 p-3.5">
                      {([
                        {
                          label: t('settings.backgroundOpacity'),
                          value: settingsForm.background_opacity,
                          unit: '%',
                          min: 0,
                          max: 100,
                          onChange: (v: number) => setSettingsForm(f => ({ ...f, background_opacity: v })),
                        },
                        {
                          label: t('settings.backgroundBlur'),
                          value: settingsForm.background_blur,
                          unit: 'px',
                          min: 0,
                          max: 24,
                          onChange: (v: number) => setSettingsForm(f => ({ ...f, background_blur: v })),
                        },
                        {
                          label: t('settings.backgroundGlassOpacity'),
                          value: settingsForm.background_glass_opacity,
                          unit: '%',
                          min: 0,
                          max: 100,
                          onChange: (v: number) => setSettingsForm(f => ({ ...f, background_glass_opacity: v })),
                        },
                        {
                          label: t('settings.backgroundGlassBlur'),
                          value: settingsForm.background_glass_blur,
                          unit: 'px',
                          min: 0,
                          max: 20,
                          onChange: (v: number) => setSettingsForm(f => ({ ...f, background_glass_blur: v })),
                        },
                      ] as const).map((slider) => (
                        <div key={slider.label} className="space-y-1.5">
                          <div className="flex items-center justify-between gap-3 text-xs">
                            <span className="font-medium text-muted-foreground">{slider.label}</span>
                            <span className="min-w-[3rem] text-right font-semibold tabular-nums text-foreground">
                              {slider.value}{slider.unit}
                            </span>
                          </div>
                          <input
                            type="range"
                            min={slider.min}
                            max={slider.max}
                            value={slider.value}
                            onChange={(e: ChangeEvent<HTMLInputElement>) => slider.onChange(parseInt(e.target.value) || 0)}
                            className="h-1.5 w-full cursor-pointer accent-primary"
                          />
                        </div>
                      ))}
                    </div>
                  </div>
                </div>
              </SettingsCard>
              </SettingsSection>
            </>
          ) : null}

          {activeTab === 'general' ? (
            <>
              <SettingsSection id="settings-overview" title={t('settings.nav.overview')} description={t('settings.nav.overviewDesc')} icon={<Activity className="size-4" />}>
              <SettingsCard
                title={t('settings.systemStatus')}
                icon={<Activity className="size-4" />}
                badge={
                  <span className="inline-flex items-center gap-1 rounded-full bg-emerald-500/10 px-2 py-0.5 text-[11px] font-medium text-emerald-700 ring-1 ring-inset ring-emerald-500/20 dark:bg-emerald-500/15 dark:text-emerald-300">
                    <span className="size-1.5 rounded-full bg-emerald-500 animate-pulse" aria-hidden="true" />
                    {t('settings.nav.live')}
                  </span>
                }
              >
                <div className="grid grid-cols-1 gap-3 min-[420px]:grid-cols-2 xl:grid-cols-4">
                  <StatusTile label={t('settings.service')} icon={<Activity className="size-4" />}>
                    <span
                      className={cn(
                        'inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 font-sans text-xs font-medium ring-1 ring-inset',
                        health?.status === 'ok'
                          ? 'bg-emerald-500/10 text-emerald-700 ring-emerald-500/20 dark:bg-emerald-500/15 dark:text-emerald-300'
                          : 'bg-rose-500/10 text-rose-700 ring-rose-500/20 dark:bg-rose-500/15 dark:text-rose-300',
                      )}
                    >
                      <span className={cn('size-1.5 rounded-full', health?.status === 'ok' ? 'bg-emerald-500' : 'bg-rose-500')} />
                      {health?.status === 'ok' ? t('common.running') : t('common.error')}
                    </span>
                  </StatusTile>
                  <StatusTile label={t('settings.accountsLabel')} icon={<Users className="size-4" />}>
                    <span>
                      {health?.available ?? 0}
                      <span className="font-normal text-muted-foreground/75"> / {health?.total ?? 0}</span>
                    </span>
                  </StatusTile>
                  <StatusTile label={settingsForm.database_label} icon={<Database className="size-4" />}>
                    <span className="inline-flex items-center gap-1.5 rounded-full bg-emerald-500/10 px-2.5 py-1 font-sans text-xs font-medium text-emerald-700 ring-1 ring-inset ring-emerald-500/20 dark:bg-emerald-500/15 dark:text-emerald-300">
                      <span className="size-1.5 rounded-full bg-emerald-500" />
                      {isExternalDatabase ? t('common.connected') : t('common.running')}
                    </span>
                  </StatusTile>
                  <StatusTile label={settingsForm.cache_label} icon={<Layers className="size-4" />}>
                    <span className="inline-flex items-center gap-1.5 rounded-full bg-emerald-500/10 px-2.5 py-1 font-sans text-xs font-medium text-emerald-700 ring-1 ring-inset ring-emerald-500/20 dark:bg-emerald-500/15 dark:text-emerald-300">
                      <span className="size-1.5 rounded-full bg-emerald-500" />
                      {isExternalCache ? t('common.connected') : t('common.running')}
                    </span>
                  </StatusTile>
                </div>
              </SettingsCard>
              <SettingsCard title={t('settings.visibleChannelsTitle')} description={t('settings.visibleChannelsDesc')} icon={<Eye className="size-4" />}>
                <VisibleChannelsPicker />
              </SettingsCard>
              </SettingsSection>

              <SettingsSection id="settings-traffic" title={t('settings.nav.traffic')} description={t('settings.nav.trafficDesc')} icon={<Gauge className="size-4" />}>
                <SettingsCard title={t('settings.trafficProtection')} icon={<Gauge className="size-4" />} channels={ALL_UPSTREAM_CHANNELS}>
                  <div className={SETTINGS_FIELD_GRID_3}>
                    <SettingField label={t('settings.maxConcurrency')} description={t('settings.maxConcurrencyRange')} suffix={t('settings.unit.concurrency')}>
                      <DraftNumberInput
                        min={1}
                        value={settingsForm.max_concurrency}
                        onValueChange={(value) => setSettingsForm(f => ({ ...f, max_concurrency: value }))}
                      />
                    </SettingField>
                    <SettingField label={t('settings.globalRpm')} description={t('settings.globalRpmRange')} suffix={t('settings.unit.rpm')}>
                      <DraftNumberInput
                        min={0}
                        value={settingsForm.global_rpm}
                        emptyValue={0}
                        onValueChange={(value) => setSettingsForm(f => ({ ...f, global_rpm: value }))}
                      />
                    </SettingField>
                    <SettingField label={t('settings.maxRetries')} description={t('settings.maxRetriesRange')} suffix={t('settings.unit.times')}>
                      <DraftNumberInput
                        min={0}
                        max={10}
                        value={settingsForm.max_retries}
                        emptyValue={0}
                        onValueChange={(value) => setSettingsForm(f => ({ ...f, max_retries: value }))}
                      />
                    </SettingField>
                    <SettingField label={t('settings.maxRateLimitRetries')} description={t('settings.maxRateLimitRetriesRange')} suffix={t('settings.unit.times')}>
                      <DraftNumberInput
                        min={0}
                        max={10}
                        value={settingsForm.max_rate_limit_retries}
                        emptyValue={0}
                        onValueChange={(value) => setSettingsForm(f => ({ ...f, max_rate_limit_retries: value }))}
                      />
                    </SettingField>
                    <SettingField label={t('settings.retryIntervalMs')} description={t('settings.retryIntervalMsDesc')} suffix="ms">
                      <DraftNumberInput
                        min={0}
                        max={30000}
                        step={100}
                        value={settingsForm.retry_interval_ms}
                        emptyValue={0}
                        onValueChange={(value) => setSettingsForm(f => ({ ...f, retry_interval_ms: value }))}
                      />
                    </SettingField>
                    <SettingField label={t('settings.transportRetryPolicy')} description={t('settings.transportRetryPolicyDesc')}>
                      <SegmentedPillGroup
                        value={settingsForm.transport_retry_policy || 'rotate'}
                        onChange={(value) => autoSaveStringField('transport_retry_policy', value)}
                        options={transportRetryPolicyOptions}
                      />
                    </SettingField>
                  </div>
                </SettingsCard>

                  <SettingsCard
                    title={t('settings.continuousRetryTitle')}
                    channels={ALL_UPSTREAM_CHANNELS}
                    description={t('settings.continuousRetryDesc')}
                    icon={<RefreshCw className="size-4" />}
                  >
                    <div className="space-y-4">
                      <SettingField
                        label={t('settings.continuousRetryEnabled')}
                        description={t('settings.continuousRetryEnabledDesc')}
                        layout="switch"
                      >
                        <Switch
                          aria-label={t('settings.continuousRetryEnabled')}
                          checked={settingsForm.continuous_retry_enabled}
                          onCheckedChange={(checked) => void autoSaveContinuousRetryPatch(buildContinuousRetryEnabledPatch(checked))}
                        />
                      </SettingField>
                      <SettingField
                        label={t('settings.continuousRetryCatchAll')}
                        description={t('settings.continuousRetryCatchAllDesc')}
                        warning={t('settings.continuousRetryCatchAllWarning')}
                        layout="switch"
                        className={cn(
                          'rounded-lg',
                          settingsForm.continuous_retry_catch_all && 'border-amber-500/50 bg-amber-500/10 hover:border-amber-500/60',
                        )}
                      >
                        <Switch
                          aria-label={t('settings.continuousRetryCatchAll')}
                          checked={settingsForm.continuous_retry_catch_all}
                          onCheckedChange={(checked) => void autoSaveContinuousRetryPatch(buildContinuousRetryCatchAllPatch(checked))}
                        />
                      </SettingField>
                      <SettingField
                        label={t('settings.continuousRetryMaxDuration')}
                        description={t('settings.continuousRetryMaxDurationDesc')}
                      >
                        <Input
                          aria-label={t('settings.continuousRetryMaxDuration')}
                          type="number"
                          min={1}
                          max={900}
                          step={1}
                          value={settingsForm.continuous_retry_max_duration_seconds}
                          disabled={!settingsForm.continuous_retry_enabled}
                          onChange={(event) => {
                            const value = Number(event.target.value)
                            setSettingsForm((current) => ({
                              ...current,
                              continuous_retry_max_duration_seconds: Number.isFinite(value) ? value : 600,
                            }))
                          }}
                          onBlur={(event) => {
                            const value = parseContinuousRetryMaxDurationSeconds(event.target.value)
                            setSettingsForm((current) => ({ ...current, continuous_retry_max_duration_seconds: value }))
                            void autoSaveContinuousRetryPatch({ continuous_retry_max_duration_seconds: value })
                          }}
                        />
                      </SettingField>
                      <div className={cn('grid gap-3 sm:grid-cols-2 lg:grid-cols-4', continuousRetryFineControlsDisabled && 'opacity-60')}>
                        {continuousRetryCategoryOptions.map((option) => (
                          <SettingField
                            key={option.value}
                            label={option.label}
                            layout="switch"
                            className="rounded-lg border border-border/60 px-3 py-2"
                            channels={option.channels}
                          >
                            <Switch
                              aria-label={option.label}
                              checked={(settingsForm.continuous_retry_categories ?? []).includes(option.value)}
                              disabled={continuousRetryFineControlsDisabled}
                              onCheckedChange={(checked) => {
                                const current = settingsFormRef.current.continuous_retry_categories ?? []
                                const next = checked
                                  ? Array.from(new Set([...current, option.value]))
                                  : current.filter((value) => value !== option.value)
                                void autoSaveContinuousRetryPatch({ continuous_retry_categories: next })
                              }}
                            />
                          </SettingField>
                        ))}
                      </div>
                      <div className="grid gap-4 lg:grid-cols-2">
                        <SettingField
                          label={t('settings.continuousRetryStatusCodes')}
                          description={t('settings.continuousRetryStatusCodesDesc')}
                        >
                          <Input
                            aria-label={t('settings.continuousRetryStatusCodes')}
                            value={continuousRetryStatusCodesDraft}
                            disabled={continuousRetryFineControlsDisabled}
                            placeholder="403,404,429,500,501,502,503,504"
                            onChange={(event) => setContinuousRetryStatusCodesDraft(event.target.value)}
                            onBlur={(event) => {
                              const values = parseContinuousRetryStatusCodes(event.target.value)
                              setContinuousRetryStatusCodesDraft(values.join(','))
                              void autoSaveContinuousRetryPatch({ continuous_retry_status_codes: values })
                            }}
                          />
                        </SettingField>
                        <SettingField
                          label={t('settings.continuousRetryErrorCodes')}
                          description={t('settings.continuousRetryErrorCodesDesc')}
                        >
                          <Input
                            aria-label={t('settings.continuousRetryErrorCodes')}
                            value={continuousRetryErrorCodesDraft}
                            disabled={continuousRetryFineControlsDisabled}
                            placeholder="rate_limited,context_length_exceeded"
                            onChange={(event) => setContinuousRetryErrorCodesDraft(event.target.value)}
                            onBlur={(event) => {
                              const values = parseContinuousRetryErrorCodes(event.target.value)
                              setContinuousRetryErrorCodesDraft(values.join(','))
                              void autoSaveContinuousRetryPatch({ continuous_retry_error_codes: values })
                            }}
                          />
                        </SettingField>
                      </div>
                      <p className="text-xs leading-relaxed text-amber-600 dark:text-amber-400">
                        {t('settings.continuousRetryWarning')}
                      </p>
                    </div>
                  </SettingsCard>

              <SettingsCard
                title={t('settings.modelCooldownTitle')}
                channels={ALL_UPSTREAM_CHANNELS}
                description={t('settings.modelCooldownDesc')}
                icon={<Timer className="size-4" />}
              >
                <div className="grid gap-4 lg:grid-cols-2">
                  <div className="space-y-3 rounded-xl border border-emerald-500/20 bg-emerald-500/5 p-3.5">
                    <div>
                      <div className="flex flex-wrap items-center gap-2">
                        <h3 className="text-sm font-semibold">{t('settings.relayModelCooldownTitle')}</h3>
                        <ChannelScopeBadges channels={CHANNELS_RELAY} size="xs" />
                      </div>
                      <p className="mt-1 text-xs leading-relaxed text-muted-foreground">
                        {t('settings.relayModelCooldownDesc')}
                      </p>
                    </div>
                    <div className={SETTINGS_FIELD_GRID}>
                      <SettingField label={t('settings.modelCooldownMode')} description={t('settings.modelCooldownModeDesc')}>
                        <SegmentedPillGroup
                          value={settingsForm.relay_model_cooldown_mode}
                          onChange={(value) => autoSaveStringField('relay_model_cooldown_mode', value)}
                          options={modelCooldownModeOptions}
                        />
                      </SettingField>
                      <SettingField
                        label={t('settings.modelCooldownSeconds')}
                        description={t('settings.modelCooldownSecondsDesc')}
                        suffix={t('settings.unit.sec')}
                        className={cn(settingsForm.relay_model_cooldown_mode === 'off' && 'opacity-60')}
                      >
                        <DraftNumberInput
                          min={1}
                          max={1800}
                          disabled={settingsForm.relay_model_cooldown_mode === 'off'}
                          value={settingsForm.relay_model_cooldown_seconds}
                          onValueChange={(value) => setSettingsForm(f => ({ ...f, relay_model_cooldown_seconds: value }))}
                          onValueCommit={(value) => void autoSaveSettingsPatch({ relay_model_cooldown_seconds: value })}
                        />
                      </SettingField>
                    </div>
                    <SettingField
                      label={t('settings.modelCooldownBackoff')}
                      description={t('settings.modelCooldownBackoffDesc')}
                      layout="switch"
                      className={cn(settingsForm.relay_model_cooldown_mode !== 'adaptive' && 'opacity-60')}
                    >
                      <Switch
                        checked={settingsForm.relay_model_cooldown_backoff_enabled}
                        disabled={settingsForm.relay_model_cooldown_mode !== 'adaptive'}
                        onCheckedChange={(checked) => autoSaveBooleanField('relay_model_cooldown_backoff_enabled', checked)}
                      />
                    </SettingField>
                  </div>

                  <div className="space-y-3 rounded-xl border border-amber-500/20 bg-amber-500/5 p-3.5">
                    <div>
                      <div className="flex flex-wrap items-center gap-2">
                        <h3 className="text-sm font-semibold">{t('settings.oauthModelCooldownTitle')}</h3>
                        <ChannelScopeBadges channels={ALL_UPSTREAM_CHANNELS} size="xs" />
                      </div>
                      <p className="mt-1 text-xs leading-relaxed text-muted-foreground">
                        {t('settings.oauthModelCooldownDesc')}
                      </p>
                    </div>
                    <div className={SETTINGS_FIELD_GRID}>
                      <SettingField label={t('settings.modelCooldownMode')} description={t('settings.modelCooldownModeDesc')}>
                        <SegmentedPillGroup
                          value={settingsForm.oauth_model_cooldown_mode}
                          onChange={(value) => autoSaveStringField('oauth_model_cooldown_mode', value)}
                          options={modelCooldownModeOptions}
                        />
                      </SettingField>
                      <SettingField
                        label={t('settings.modelCooldownSeconds')}
                        description={t('settings.modelCooldownSecondsDesc')}
                        suffix={t('settings.unit.sec')}
                        className={cn(settingsForm.oauth_model_cooldown_mode === 'off' && 'opacity-60')}
                      >
                        <DraftNumberInput
                          min={1}
                          max={1800}
                          disabled={settingsForm.oauth_model_cooldown_mode === 'off'}
                          value={settingsForm.oauth_model_cooldown_seconds}
                          onValueChange={(value) => setSettingsForm(f => ({ ...f, oauth_model_cooldown_seconds: value }))}
                          onValueCommit={(value) => void autoSaveSettingsPatch({ oauth_model_cooldown_seconds: value })}
                        />
                      </SettingField>
                    </div>
                    <SettingField
                      label={t('settings.modelCooldownBackoff')}
                      description={t('settings.modelCooldownBackoffDesc')}
                      layout="switch"
                      className={cn(settingsForm.oauth_model_cooldown_mode !== 'adaptive' && 'opacity-60')}
                    >
                      <Switch
                        checked={settingsForm.oauth_model_cooldown_backoff_enabled}
                        disabled={settingsForm.oauth_model_cooldown_mode !== 'adaptive'}
                        onCheckedChange={(checked) => autoSaveBooleanField('oauth_model_cooldown_backoff_enabled', checked)}
                      />
                    </SettingField>
                    <SettingField
                      label={t('settings.unsupportedModelCooldownSeconds')}
                      description={t('settings.unsupportedModelCooldownSecondsDesc')}
                      suffix={t('settings.unit.sec')}
                    >
                      <DraftNumberInput
                        min={0}
                        max={1800}
                        value={settingsForm.oauth_unsupported_model_cooldown_seconds}
                        onValueChange={(value) => setSettingsForm(f => ({ ...f, oauth_unsupported_model_cooldown_seconds: value }))}
                        onValueCommit={(value) => void autoSaveSettingsPatch({ oauth_unsupported_model_cooldown_seconds: value })}
                      />
                    </SettingField>
                  </div>
                </div>
              </SettingsCard>

              <SettingsCard title={t('settings.schedulingStrategy')} icon={<Layers className="size-4" />} channels={ALL_UPSTREAM_CHANNELS}>
                <div className="grid auto-rows-min items-start gap-4 lg:grid-cols-2">
                  <div className="h-fit space-y-3 rounded-xl border border-border/60 bg-muted/10 p-3.5">
                    <div>
                      <h3 className="text-sm font-semibold">{t('settings.schedulingAccountGroup')}</h3>
                      <p className="mt-1 text-xs leading-relaxed text-muted-foreground">
                        {t('settings.schedulingAccountGroupDesc')}
                      </p>
                    </div>
                    <SettingsCollapsibleNote title={t('settings.schedulerEngineCompatibilityTitle')}>
                      {t('settings.schedulerEngineCompatibilityNote')}
                    </SettingsCollapsibleNote>
                    <SettingField label={t('settings.schedulerEngine')} description={t('settings.schedulerEngineDesc')}>
                      <SegmentedPillGroup
                        value={settingsForm.scheduler_engine}
                        onChange={(value) => autoSaveStringField('scheduler_engine', value)}
                        options={schedulerEngineOptions}
                      />
                    </SettingField>
                    <div className="grid gap-2" role="list" aria-label={t('settings.schedulerEngine')}>
                      {schedulerEngineExplanations.map((option) => {
                        const active = option.value === settingsForm.scheduler_engine
                        return (
                          <div
                            key={option.value}
                            role="listitem"
                            aria-current={active ? 'true' : undefined}
                            className={cn(
                              'rounded-lg border px-3 py-2.5 transition-colors',
                              active
                                ? 'border-primary/35 bg-primary/5'
                                : 'border-border/50 bg-background/45',
                            )}
                          >
                            <div className="flex items-start gap-2.5">
                              <span
                                className={cn(
                                  'mt-1.5 size-1.5 shrink-0 rounded-full',
                                  active ? 'bg-primary' : 'bg-muted-foreground/40',
                                )}
                                aria-hidden="true"
                              />
                              <div className="min-w-0">
                                <div className={cn('text-xs font-semibold', active ? 'text-primary' : 'text-foreground')}>
                                  {option.label}
                                </div>
                                <p className="mt-0.5 text-[11px] leading-relaxed text-muted-foreground sm:text-xs">
                                  {option.description}
                                </p>
                              </div>
                            </div>
                          </div>
                        )
                      })}
                    </div>
                    <SettingField
                      label={t('settings.schedulerMode')}
                      description={settingsForm.scheduler_mode === 'reset_5h_first' ? t('settings.schedulerModeReset5hFirstDesc') : t('settings.schedulerModeDesc')}
                      warning={settingsForm.scheduler_engine !== 'legacy' || settingsForm.scheduler_mode === 'reset_5h_first' ? undefined : t('settings.schedulerModeRequiresFast')}
                      className={cn(settingsForm.scheduler_engine === 'legacy' && settingsForm.scheduler_mode !== 'reset_5h_first' && 'opacity-60')}
                    >
                      <SegmentedPillGroup
                        value={settingsForm.scheduler_mode}
                        onChange={(value) => autoSaveStringField('scheduler_mode', value)}
                        options={schedulerModeOptions}
                      />
                    </SettingField>
                  </div>

                  <div className="h-fit space-y-3 rounded-xl border border-border/60 bg-muted/10 p-3.5">
                    <div>
                      <h3 className="text-sm font-semibold">{t('settings.schedulingAffinityGroup')}</h3>
                      <p className="mt-1 text-xs leading-relaxed text-muted-foreground">
                        {t('settings.schedulingAffinityGroupDesc')}
                      </p>
                    </div>
                    <SettingField label={t('settings.affinityMode')} description={t('settings.affinityModeDesc')}>
                      <SegmentedPillGroup
                        value={settingsForm.affinity_mode || 'bounded'}
                        onChange={(value) => autoSaveStringField('affinity_mode', value)}
                        options={affinityModeOptions}
                      />
                    </SettingField>
                    <SettingField label={t('settings.sessionAffinitySpread')} description={t('settings.sessionAffinitySpreadDesc')} layout="switch">
                      <Switch
                        checked={settingsForm.session_affinity_spread}
                        onCheckedChange={(checked) => autoSaveBooleanField('session_affinity_spread', checked)}
                      />
                    </SettingField>
                    <SettingField label={t('settings.sessionSlotBuffer')} description={t('settings.sessionSlotBufferDesc')} layout="switch">
                      <Switch
                        checked={settingsForm.session_slot_buffer_enabled}
                        onCheckedChange={(checked) => autoSaveBooleanField('session_slot_buffer_enabled', checked)}
                      />
                    </SettingField>
                    <SettingField
                      label={t('settings.sessionSlotBufferSeconds')}
                      description={t('settings.sessionSlotBufferSecondsDesc')}
                      className={cn(!settingsForm.session_slot_buffer_enabled && 'opacity-60')}
                    >
                      <DraftNumberInput
                        min={1}
                        max={60}
                        disabled={!settingsForm.session_slot_buffer_enabled}
                        value={settingsForm.session_slot_buffer_seconds}
                        onValueChange={(value) => setSettingsForm(f => ({ ...f, session_slot_buffer_seconds: value }))}
                        onValueCommit={(value) => void autoSaveSettingsPatch({ session_slot_buffer_seconds: value })}
                      />
                    </SettingField>
                  </div>
                </div>
              </SettingsCard>
              </SettingsSection>

              <SettingsSection id="settings-headers" title={t('settings.headers.title')} icon={<ArrowUpRight />}>
                <SettingsCard
                  title={t('settings.headers.scope')}
                  description={t('settings.headers.description')}
                  channels={ALL_UPSTREAM_CHANNELS}
                  badge={headersDirty ? <UnsavedDot label={t('settings.modelRuleUnsaved')} /> : null}
                >
                  <UpstreamHeadersEditor
                    rows={headerRows}
                    onChange={setHeaderDraft}
                    disabled={!persistedSettings || savingSettings}
                    errorIndex={headerUpdate.index}
                    errorMessage={headerError}
                  />
                </SettingsCard>
              </SettingsSection>

              <SettingsSection id="settings-runtime" title={t('settings.nav.runtime')} description={t('settings.nav.runtimeDesc')} icon={<Wrench className="size-4" />}>
              <SettingsCard title={t('settings.runtimeOptimization')} description={t('settings.runtimeOptimizationDesc')} icon={<Wrench className="size-4" />} channels={ALL_UPSTREAM_CHANNELS}>
                <div className="space-y-4">
                  <div className={SETTINGS_FIELD_GRID_3}>
                    <SettingField label={t('settings.usageLogMode')} description={t('settings.usageLogModeDesc')}>
                      <Select
                        value={settingsForm.usage_log_mode}
                        onValueChange={(value) => autoSaveStringField('usage_log_mode', value)}
                        options={usageLogModeOptions}
                      />
                    </SettingField>
                    <SettingField label={t('settings.usageLogBatchSize')} description={t('settings.usageLogBatchSizeDesc')}>
                      <DraftNumberInput
                        min={1}
                        max={1000}
                        value={settingsForm.usage_log_batch_size}
                        onValueChange={(value) => setSettingsForm(f => ({ ...f, usage_log_batch_size: value }))}
                      />
                    </SettingField>
                    <SettingField label={t('settings.usageLogFlushInterval')} description={t('settings.usageLogFlushIntervalDesc')}>
                      <DraftNumberInput
                        min={1}
                        max={300}
                        value={settingsForm.usage_log_flush_interval_seconds}
                        onValueChange={(value) => setSettingsForm(f => ({ ...f, usage_log_flush_interval_seconds: value }))}
                      />
                    </SettingField>
                    <SettingField label={t('settings.billingTierPolicy')} description={t('settings.billingTierPolicyDesc')} channels={CHANNELS_CODEX_ONLY}>
                      <SegmentedPillGroup
                        value={settingsForm.billing_tier_policy}
                        onChange={(value) => autoSaveStringField('billing_tier_policy', value)}
                        options={billingTierPolicyOptions}
                      />
                    </SettingField>
                    <SettingField label={t('settings.modelsListReadMaxBytes')} description={t('settings.modelsListReadMaxBytesDesc')} channels={CHANNELS_CODEX_ONLY}>
                      <div className="relative">
                        <DraftNumberInput
                          min={1}
                          max={256}
                          className="pr-12 tabular-nums"
                          value={bytesToMiB(settingsForm.models_list_read_max_bytes)}
                          onValueChange={(value) =>
                            setSettingsForm((form) => ({
                              ...form,
                              models_list_read_max_bytes: mibToBytes(value),
                            }))
                          }
                          onValueCommit={(value) =>
                            commitByteLimitField('models_list_read_max_bytes', value, MIB)
                          }
                        />
                        <span className="pointer-events-none absolute right-3 top-1/2 -translate-y-1/2 text-[11px] font-medium text-muted-foreground">
                          MiB
                        </span>
                      </div>
                    </SettingField>
                    <SettingField label={t('settings.streamFlushPolicy')} description={t('settings.streamFlushPolicyDesc')} channels={CHANNELS_STREAMING}>
                      <SegmentedPillGroup
                        value={settingsForm.stream_flush_policy}
                        onChange={(value) => autoSaveStringField('stream_flush_policy', value)}
                        options={streamFlushPolicyOptions}
                      />
                    </SettingField>
                    <SettingField label={t('settings.streamFlushInterval')} description={t('settings.streamFlushIntervalDesc')} channels={CHANNELS_STREAMING}>
                      <DraftNumberInput
                        min={1}
                        max={1000}
                        value={settingsForm.stream_flush_interval_ms}
                        onValueChange={(value) => setSettingsForm(f => ({ ...f, stream_flush_interval_ms: value }))}
                      />
                    </SettingField>
                    <SettingField label={t('settings.firstTokenTimeout')} description={t('settings.firstTokenTimeoutDesc')}>
                      <DraftNumberInput
                        min={0}
                        max={600}
                        value={settingsForm.first_token_timeout_seconds}
                        emptyValue={0}
                        onValueChange={(value) => setSettingsForm(f => ({ ...f, first_token_timeout_seconds: value }))}
                      />
                    </SettingField>
                  </div>
                  <div className={SETTINGS_SWITCH_ROW}>
                    <SettingField label={t('settings.firstTokenExcludesWsAcquire')} description={t('settings.firstTokenExcludesWsAcquireDesc')} layout="switch" channels={CHANNELS_CODEX_ONLY}>
                      <Switch
                        checked={settingsForm.first_token_excludes_ws_acquire}
                        onCheckedChange={(checked) => autoSaveBooleanField('first_token_excludes_ws_acquire', checked)}
                      />
                    </SettingField>
                  </div>
                  <div className={SETTINGS_SWITCH_ROW}>
                    <SettingField label={t('settings.disableChatCompletions')} description={t('settings.disableChatCompletionsDesc')} layout="switch" channels={ALL_UPSTREAM_CHANNELS}>
                      <Switch
                        checked={settingsForm.disable_chat_completions}
                        onCheckedChange={(checked) => autoSaveBooleanField('disable_chat_completions', checked)}
                      />
                    </SettingField>
                  </div>
                </div>
              </SettingsCard>

              <SettingsCard title={t('settings.githubAccess')} description={t('settings.githubAccessDesc')} icon={<Globe className="size-4" />}>
                <div className={SETTINGS_FIELD_GRID}>
                  <SettingField label={t('settings.githubToken')} description={t('settings.githubTokenDesc')}>
                    <div className="flex items-center gap-2">
                      <Input
                        type="password"
                        autoComplete="off"
                        placeholder={settingsForm.github_token_configured ? t('settings.githubTokenConfiguredPlaceholder') : t('settings.githubTokenPlaceholder')}
                        value={githubTokenDraft}
                        onChange={(e: ChangeEvent<HTMLInputElement>) => setGithubTokenDraft(e.target.value)}
                        onBlur={() => {
                          const value = githubTokenDraft.trim()
                          if (!value) return
                          void autoSaveSettingsPatch({ github_token: value, github_token_configured: true })
                          setGithubTokenDraft('')
                        }}
                      />
                      {settingsForm.github_token_configured && (
                        <Button
                          size="sm"
                          variant="outline"
                          onClick={() => {
                            void autoSaveSettingsPatch({ github_token: '', github_token_configured: false })
                          }}
                        >
                          {t('settings.githubTokenClear')}
                        </Button>
                      )}
                    </div>
                  </SettingField>
                  <SettingField label={t('settings.githubProxy')} description={t('settings.githubProxyDesc')}>
                    <Input
                      value={settingsForm.github_proxy_url}
                      placeholder="http://host:port / socks5://host:port"
                      onChange={(e: ChangeEvent<HTMLInputElement>) => setSettingsForm(f => ({ ...f, github_proxy_url: e.target.value }))}
                      onBlur={(e: FocusEvent<HTMLInputElement>) => autoSaveStringField('github_proxy_url', e.target.value.trim())}
                    />
                  </SettingField>
                </div>
              </SettingsCard>

              <SettingsCard
                title={showConnectionPool ? t('settings.connectionPool') : t('settings.resinTitle')}
                description={showConnectionPool ? t('settings.nav.poolRestartHint') : t('settings.resinDesc')}
                icon={<Database className="size-4" />}
                badge={
                  showConnectionPool ? (
                    <Badge variant="outline" className="text-[11px]">
                      {t('settings.nav.restartRequired')}
                    </Badge>
                  ) : (
                    <Badge variant={resinActive ? 'default' : 'outline'} className="text-[11px]">
                      {resinActive ? t('settings.resinActiveBadge') : t('settings.resinInactiveBadge')}
                    </Badge>
                  )
                }
              >
                <div className="space-y-4">
                  {showConnectionPool ? (
                    <div className={SETTINGS_FIELD_GRID}>
                      {isExternalDatabase ? (
                        <SettingField label={t('settings.pgMaxConns')} description={t('settings.pgMaxConnsRange')}>
                          <DraftNumberInput
                            min={5}
                            max={5000}
                            value={settingsForm.pg_max_conns}
                            onValueChange={(value) => setSettingsForm(f => ({ ...f, pg_max_conns: value }))}
                          />
                        </SettingField>
                      ) : null}
                      {isExternalCache ? (
                        <SettingField label={t('settings.redisPoolSize')} description={t('settings.redisPoolSizeRange')}>
                          <DraftNumberInput
                            min={5}
                            max={5000}
                            value={settingsForm.redis_pool_size}
                            onValueChange={(value) => setSettingsForm(f => ({ ...f, redis_pool_size: value }))}
                          />
                        </SettingField>
                      ) : null}
                    </div>
                  ) : null}
                  {showConnectionPool ? (
                    <div className="border-t border-border/80 pt-4">
                      <div className="flex flex-wrap items-center gap-2">
                        <h4 className="text-[13px] font-semibold text-foreground sm:text-sm">{t('settings.resinTitle')}</h4>
                        <Badge variant={resinActive ? 'default' : 'outline'} className="text-[11px]">
                          {resinActive ? t('settings.resinActiveBadge') : t('settings.resinInactiveBadge')}
                        </Badge>
                      </div>
                      <p className="mt-1 text-xs leading-relaxed text-muted-foreground">{t('settings.resinDesc')}</p>
                    </div>
                  ) : null}
                  {/* 三套出口并存时必须明说谁在生效(issue #679):Resin 是整层覆盖,不是叠加。 */}
                  <div
                    className={cn(
                      'rounded-lg border px-3 py-2 text-xs leading-relaxed',
                      resinActive
                        ? 'border-amber-500/30 bg-amber-500/5 text-amber-800 dark:text-amber-200'
                        : 'border-border/60 bg-muted/20 text-muted-foreground',
                    )}
                  >
                    {resinActive
                      ? t('settings.resinActiveNote', { endpoint: codexEgress?.resin_endpoint || '', platform: codexEgress?.resin_platform_name || '' })
                      : t('settings.resinInactiveNote')}
                  </div>
                  <div className={SETTINGS_FIELD_GRID}>
                    <SettingField label={t('settings.resinUrl')} description={t('settings.resinUrlDesc')}>
                      <Input
                        placeholder="http://127.0.0.1:2260/your-token"
                        value={settingsForm.resin_url}
                        onChange={(e: ChangeEvent<HTMLInputElement>) => setSettingsForm(f => ({ ...f, resin_url: e.target.value }))}
                      />
                    </SettingField>
                    <SettingField label={t('settings.resinPlatformName')} description={t('settings.resinPlatformNameDesc')}>
                      <Input
                        placeholder="codex2api"
                        value={settingsForm.resin_platform_name}
                        onChange={(e: ChangeEvent<HTMLInputElement>) => setSettingsForm(f => ({ ...f, resin_platform_name: e.target.value }))}
                      />
                    </SettingField>
                  </div>
                </div>
              </SettingsCard>
              </SettingsSection>

              <SettingsSection id="settings-storage" title={t('settings.nav.storage')} description={t('settings.nav.storageDesc')} icon={<ImageIcon className="size-4" />}>
              <SettingsCard title={t('settings.imageStorage')} description={t('settings.imageStorageDesc')} icon={<ImageIcon className="size-4" />} channels={CHANNELS_CODEX_ONLY}>
                <div className="space-y-4">
                  <SettingField label={t('settings.imageStorageBackend')} description={t('settings.imageStorageBackendDesc')}>
                    <SegmentedPillGroup
                      value={settingsForm.image_storage_backend}
                      onChange={(value) => setSettingsForm((f) => ({ ...f, image_storage_backend: value }))}
                      options={imageStorageBackendOptions}
                    />
                  </SettingField>

                  {settingsForm.image_storage_backend === 's3' ? (
                    <div className="rounded-xl border border-primary/20 bg-primary/5 p-4 space-y-4">
                      <div className="flex items-center gap-2 font-semibold text-foreground text-sm border-b border-primary/10 pb-2.5">
                        <Cloud className="size-4 text-primary" />
                        <span>{t('settings.imageS3CredentialsTitle')}</span>
                      </div>
                      <div className={SETTINGS_FIELD_GRID_3}>
                        <SettingField label={t('settings.imageS3Endpoint')} description={t('settings.imageS3EndpointDesc')}>
                          <Input
                            value={settingsForm.image_s3_endpoint}
                            placeholder="https://..."
                            onChange={(e: ChangeEvent<HTMLInputElement>) => setSettingsForm(f => ({ ...f, image_s3_endpoint: e.target.value }))}
                          />
                        </SettingField>
                        <SettingField label={t('settings.imageS3Region')} description={t('settings.imageS3RegionDesc')}>
                          <Input
                            value={settingsForm.image_s3_region}
                            placeholder="auto"
                            onChange={(e: ChangeEvent<HTMLInputElement>) => setSettingsForm(f => ({ ...f, image_s3_region: e.target.value }))}
                          />
                        </SettingField>
                        <SettingField label={t('settings.imageS3Bucket')} description={t('settings.imageS3BucketDesc')}>
                          <Input
                            value={settingsForm.image_s3_bucket}
                            onChange={(e: ChangeEvent<HTMLInputElement>) => setSettingsForm(f => ({ ...f, image_s3_bucket: e.target.value }))}
                          />
                        </SettingField>
                        <SettingField label={t('settings.imageS3AccessKey')} description={t('settings.imageS3AccessKeyDesc')}>
                          <Input
                            value={settingsForm.image_s3_access_key}
                            autoComplete="off"
                            onChange={(e: ChangeEvent<HTMLInputElement>) => setSettingsForm(f => ({ ...f, image_s3_access_key: e.target.value }))}
                          />
                        </SettingField>
                        <SettingField label={t('settings.imageS3SecretKey')} description={t('settings.imageS3SecretKeyDesc')}>
                          <Input
                            type="password"
                            value={settingsForm.image_s3_secret_key}
                            autoComplete="new-password"
                            onChange={(e: ChangeEvent<HTMLInputElement>) => setSettingsForm(f => ({ ...f, image_s3_secret_key: e.target.value }))}
                          />
                        </SettingField>
                        <SettingField label={t('settings.imageS3Prefix')} description={t('settings.imageS3PrefixDesc')}>
                          <Input
                            value={settingsForm.image_s3_prefix}
                            placeholder="codex/images"
                            onChange={(e: ChangeEvent<HTMLInputElement>) => setSettingsForm(f => ({ ...f, image_s3_prefix: e.target.value }))}
                          />
                        </SettingField>
                      </div>
                      <SettingField label={t('settings.imageS3ForcePathStyle')} description={t('settings.imageS3ForcePathStyleDesc')} layout="switch">
                        <Switch
                          checked={settingsForm.image_s3_force_path_style}
                          onCheckedChange={(checked) => autoSaveBooleanField('image_s3_force_path_style', checked)}
                        />
                      </SettingField>
                    </div>
                  ) : null}
                </div>
                {settingsForm.image_storage_backend === 's3' ? (
                  <div className="mt-4">
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={() => void handleTestImageStorage()}
                      disabled={testingImageStorage || !settingsForm.image_s3_bucket || !settingsForm.image_s3_access_key || !settingsForm.image_s3_secret_key}
                    >
                      {testingImageStorage ? t('settings.imageS3Testing') : t('settings.imageS3Test')}
                    </Button>
                  </div>
                ) : null}
              </SettingsCard>

              <SettingsCard title={t('settings.ipGeo.title')} description={t('settings.ipGeo.desc')} icon={<Globe className="size-4" />}>
                <IPGeoDatabasePanel />
              </SettingsCard>

              <SettingsCard title={t('settings.autoCleanup')} icon={<Trash2 className="size-4" />} tone="danger" channels={ALL_UPSTREAM_CHANNELS}>
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-3">
                  <SettingField label={t('settings.autoCleanUnauthorized')} description={t('settings.autoCleanUnauthorizedDesc')} layout="switch">
                    <Switch
                      checked={settingsForm.auto_clean_unauthorized}
                      onCheckedChange={(checked) => autoSaveBooleanField('auto_clean_unauthorized', checked)}
                    />
                  </SettingField>
                  <SettingField label={t('settings.autoCleanRateLimited')} description={t('settings.autoCleanRateLimitedDesc')} layout="switch">
                    <Switch
                      checked={settingsForm.auto_clean_rate_limited}
                      onCheckedChange={(checked) => autoSaveBooleanField('auto_clean_rate_limited', checked)}
                    />
                  </SettingField>
                  <SettingField label={t('settings.autoCleanFullUsage')} description={t('settings.autoCleanFullUsageDesc')} layout="switch">
                    <Switch
                      checked={lazyModeActive ? false : settingsForm.auto_clean_full_usage}
                      onCheckedChange={(checked) => autoSaveBooleanField('auto_clean_full_usage', checked)}
                      disabled={lazyModeActive}
                    />
                  </SettingField>
                  <SettingField label={t('settings.autoCleanError')} description={t('settings.autoCleanErrorDesc')} layout="switch">
                    <Switch
                      checked={settingsForm.auto_clean_error}
                      onCheckedChange={(checked) => autoSaveBooleanField('auto_clean_error', checked)}
                    />
                  </SettingField>
                  <SettingField label={t('settings.autoCleanExpired')} description={t('settings.autoCleanExpiredDesc')} layout="switch">
                    <Switch
                      checked={settingsForm.auto_clean_expired}
                      onCheckedChange={(checked) => autoSaveBooleanField('auto_clean_expired', checked)}
                    />
                  </SettingField>
                </div>
              </SettingsCard>
              </SettingsSection>

              <SettingsSection id="settings-security" title={t('settings.nav.security')} description={t('settings.nav.securityDesc')} icon={<Shield className="size-4" />}>
                <SettingsCard
                  title={t('settings.security')}
                  icon={<Shield className="size-4" />}
                  tone="danger"
                  badge={
                    <Badge variant="outline" className="border-destructive/30 text-[11px] text-destructive">
                      {t('settings.nav.sensitive')}
                    </Badge>
                  }
                >
                  <div className="space-y-4">
                    <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-destructive/20 bg-destructive/5 p-3.5 text-xs">
                      <div className="flex items-center gap-2 font-medium text-foreground">
                        <ShieldAlert className="size-4 text-destructive" />
                        <span>{t('promptFilter.inspection.title')}</span>
                      </div>
                      <Button variant="outline" size="sm" asChild>
                        <Link to="/prompt-filter/overview?advanced=1">{t('promptFilter.manageProtection')}</Link>
                      </Button>
                    </div>

                    <div className={SETTINGS_FIELD_GRID}>
                      <SettingField
                        label={t('settings.adminSecret')}
                        description={t('settings.adminSecretDesc')}
                        warning={settingsForm.admin_auth_source === 'env' ? t('settings.adminSecretEnvOverride') : undefined}
                      >
                        <Input
                          type="text"
                          placeholder={t('settings.adminSecretPlaceholder')}
                          value={settingsForm.admin_secret}
                          disabled={settingsForm.admin_auth_source === 'env'}
                          onChange={(e: ChangeEvent<HTMLInputElement>) => setSettingsForm(f => {
                            const nextSecret = e.target.value
                            return {
                              ...f,
                              admin_secret: nextSecret,
                              allow_remote_migration: nextSecret.trim() === '' ? false : f.allow_remote_migration,
                            }
                          })}
                        />
                      </SettingField>
                    </div>
                    <div className={SETTINGS_SWITCH_ROW}>
                      <SettingField
                        label={t('settings.allowRemoteMigration')}
                        description={t('settings.allowRemoteMigrationDesc')}
                        warning={
                          !canConfigureRemoteMigration
                            ? t('settings.allowRemoteMigrationRequiresSecret')
                            : undefined
                        }
                        layout="switch"
                      >
                        <Switch
                          checked={settingsForm.allow_remote_migration}
                          disabled={!canConfigureRemoteMigration}
                          onCheckedChange={(checked) => autoSaveBooleanField('allow_remote_migration', checked)}
                        />
                      </SettingField>
                    </div>
                  </div>
                </SettingsCard>

                <SettingsCard
                  title={t('settings.outputGuard.title')}
                  description={t('settings.outputGuard.description')}
                  icon={<ShieldAlert className="size-4" />}
                  tone={settingsForm.output_guard_enabled ? 'default' : 'danger'}
                  channels={ALL_UPSTREAM_CHANNELS}
                  badge={
                    <Badge variant={settingsForm.output_guard_enabled ? 'outline' : 'destructive'} className="text-[11px] gap-1">
                      <span className={`size-1.5 rounded-full ${settingsForm.output_guard_enabled ? 'bg-emerald-400' : 'bg-red-500'}`} />
                      {settingsForm.output_guard_enabled ? t('settings.outputGuard.badgeEnabled') : t('settings.outputGuard.badgeDisabled')}
                    </Badge>
                  }
                  footer={
                    <div className="flex justify-end">
                      <Button
                        variant="outline"
                        size="sm"
                        className="text-xs h-7 gap-1"
                        onClick={() => {
                          const patch = { ...DEFAULT_OUTPUT_GUARD_SETTINGS }
                          setSettingsForm((prev) => ({ ...prev, ...patch }))
                          void autoSaveSettingsPatch(patch)
                        }}
                      >
                        <RotateCcw className="size-3" />
                        {t('settings.outputGuard.restoreDefaults')}
                      </Button>
                    </div>
                  }
                >
                  <div className="space-y-4">
                    {!settingsForm.output_guard_enabled && (
                      <div className="rounded-xl border border-destructive/30 bg-destructive/10 p-3.5 text-xs text-destructive flex items-start gap-2">
                        <ShieldAlert className="size-4 shrink-0 mt-0.5" />
                        <div>
                          <p className="font-semibold">{t('settings.outputGuard.disabledWarningTitle')}</p>
                          <p className="opacity-90">{t('settings.outputGuard.disabledWarningDesc')}</p>
                        </div>
                      </div>
                    )}

                    <div className="rounded-xl border bg-muted/20 p-3.5 text-xs text-muted-foreground space-y-1.5">
                      <p className="font-medium text-foreground">{t('settings.outputGuard.notesTitle')}</p>
                      <ul className="list-disc pl-4 space-y-1">
                        <li><span className="font-medium text-foreground">{t('settings.outputGuard.notes.cpuLabel')}</span>{t('settings.outputGuard.colon')}<Trans i18nKey="settings.outputGuard.notes.cpu" components={{ code: <code className="font-mono" />, b: <b /> }} /></li>
                        <li><span className="font-medium text-foreground">{t('settings.outputGuard.notes.hitLabel')}</span>{t('settings.outputGuard.colon')}<Trans i18nKey="settings.outputGuard.notes.hit" components={{ code: <code className="font-mono" />, b: <b /> }} /></li>
                        <li><span className="font-medium text-foreground">{t('settings.outputGuard.notes.streamBreakLabel')}</span>{t('settings.outputGuard.colon')}<Trans i18nKey="settings.outputGuard.notes.streamBreak" components={{ code: <code className="font-mono" />, b: <b /> }} /></li>
                        <li><span className="font-medium text-foreground">{t('settings.outputGuard.notes.scopeLabel')}</span>{t('settings.outputGuard.colon')}<Trans i18nKey="settings.outputGuard.notes.scope" components={{ code: <code className="font-mono" />, b: <b /> }} /></li>
                        <li><span className="font-medium text-foreground">{t('settings.outputGuard.notes.falsePositiveLabel')}</span>{t('settings.outputGuard.colon')}<Trans i18nKey="settings.outputGuard.notes.falsePositive" components={{ code: <code className="font-mono" />, b: <b /> }} /></li>
                        <li><span className="font-medium text-foreground">{t('settings.outputGuard.notes.privacyLabel')}</span>{t('settings.outputGuard.colon')}<Trans i18nKey="settings.outputGuard.notes.privacy" components={{ code: <code className="font-mono" />, b: <b /> }} /></li>
                      </ul>
                    </div>

                    {outputGuardValidationMessage ? (
                      <div className="rounded-lg border border-amber-500/30 bg-amber-500/10 p-3 text-xs text-amber-700 dark:text-amber-400">
                        {outputGuardValidationMessage}
                      </div>
                    ) : null}

                    <div className="flex items-center justify-between p-3 rounded-lg border bg-muted/20">
                      <div>
                        <div className="text-sm font-medium">{t('settings.outputGuard.enable')}</div>
                        <div className="text-xs text-muted-foreground">{t('settings.outputGuard.enableDesc')}</div>
                      </div>
                      <Switch
                        checked={settingsForm.output_guard_enabled}
                        onCheckedChange={(checked) => {
                          setSettingsForm((f) => ({ ...f, output_guard_enabled: checked }))
                          void autoSaveSettingsPatch({ output_guard_enabled: checked })
                        }}
                      />
                    </div>

                    <div className={SETTINGS_FIELD_GRID}>
                      <SettingField
                        label={t('settings.outputGuard.toolBytes')}
                        description={t('settings.outputGuard.toolBytesDesc')}
                      >
                        <DraftNumberInput
                          min={16}
                          max={4096}
                          value={bytesToKiB(settingsForm.output_guard_max_tool_argument_bytes)}
                          onValueChange={(val) => {
                            setSettingsForm((f) => ({ ...f, output_guard_max_tool_argument_bytes: kibToBytes(val) }))
                          }}
                          onValueCommit={(val) => {
                            commitByteLimitField('output_guard_max_tool_argument_bytes', val, KIB)
                          }}
                        />
                      </SettingField>

                      <SettingField
                        label={t('settings.outputGuard.toolDeltas')}
                        description={t('settings.outputGuard.toolDeltasDesc')}
                      >
                        <DraftNumberInput
                          min={256}
                          max={65536}
                          value={settingsForm.output_guard_max_tool_argument_deltas}
                          onValueChange={(val) => {
                            setSettingsForm((f) => ({ ...f, output_guard_max_tool_argument_deltas: val }))
                          }}
                          onValueCommit={(val) => {
                            void autoSaveSettingsPatch({ output_guard_max_tool_argument_deltas: val })
                          }}
                        />
                      </SettingField>

                      <SettingField
                        label={t('settings.outputGuard.channelBytes')}
                        description={t('settings.outputGuard.channelBytesDesc')}
                      >
                        <DraftNumberInput
                          min={128}
                          max={16384}
                          value={bytesToKiB(settingsForm.output_guard_max_channel_bytes)}
                          onValueChange={(val) => {
                            setSettingsForm((f) => ({ ...f, output_guard_max_channel_bytes: kibToBytes(val) }))
                          }}
                          onValueCommit={(val) => {
                            commitByteLimitField('output_guard_max_channel_bytes', val, KIB)
                          }}
                        />
                      </SettingField>

                      <SettingField
                        label={t('settings.outputGuard.requestBytes')}
                        description={t('settings.outputGuard.requestBytesDesc', { mib: bytesToMiB(DEFAULT_OUTPUT_GUARD_SETTINGS.output_guard_max_request_bytes) })}
                      >
                        <DraftNumberInput
                          min={256}
                          max={65536}
                          value={bytesToKiB(settingsForm.output_guard_max_request_bytes)}
                          onValueChange={(val) => {
                            setSettingsForm((f) => ({ ...f, output_guard_max_request_bytes: kibToBytes(val) }))
                          }}
                          onValueCommit={(val) => {
                            commitByteLimitField('output_guard_max_request_bytes', val, KIB)
                          }}
                        />
                      </SettingField>
                    </div>
                  </div>
                </SettingsCard>
              </SettingsSection>

              <SettingsSection id="settings-reference" title={t('settings.nav.reference')} description={t('settings.nav.referenceDesc')} icon={<Link2 className="size-4" />}>
                {/* 只读参考表常驻展开：折叠起来用户找不到端点列表。 */}
                <SettingsCard title={t('settings.apiEndpoints')} description={t('settings.nav.endpointsHint')} icon={<Link2 className="size-4" />}>
                    <div className="space-y-3">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <p className="text-xs text-muted-foreground">
                          {t('settings.nav.endpointsReadonly')}
                        </p>
                        <Link
                          to="/docs#model-api"
                          className="inline-flex items-center gap-1 text-xs font-semibold text-primary hover:underline"
                        >
                          <ExternalLink className="size-3.5" />
                          {t('settings.nav.openDocs')}
                        </Link>
                      </div>
                      <div className="grid gap-2 sm:hidden">
                        {([
                          { method: 'POST', path: '/v1/chat/completions', desc: t('settings.openaiCompat'), tone: 'default' as const },
                          { method: 'POST', path: '/v1/responses', desc: t('settings.responsesApi'), tone: 'outline' as const },
                          { method: 'POST', path: '/v1/messages', desc: t('settings2.messagesEndpoint'), tone: 'outline' as const },
                          { method: 'POST', path: '/v1/images/generations', desc: t('settings.imageGenerationApi'), tone: 'outline' as const },
                          { method: 'POST', path: '/v1/images/edits', desc: t('settings.imageEditApi'), tone: 'outline' as const },
                          { method: 'GET', path: '/v1/models', desc: t('settings.modelList'), tone: 'secondary' as const },
                        ]).map((item) => (
                          <div
                            key={item.path}
                            className="rounded-xl border border-border bg-background/70 px-3 py-2.5"
                          >
                            <div className="flex items-center gap-2">
                              <Badge variant={item.tone} className="shrink-0 text-[11px]">
                                {item.method}
                              </Badge>
                              <code className="min-w-0 flex-1 truncate font-mono text-[12px] font-semibold text-foreground">
                                {item.path}
                              </code>
                            </div>
                            <p className="mt-1.5 text-[12px] leading-relaxed text-muted-foreground">
                              {item.desc}
                            </p>
                          </div>
                        ))}
                      </div>
                      <div className="data-table-shell hidden overflow-hidden rounded-xl border border-border/70 sm:block">
                        <Table>
                          <TableHeader>
                            <TableRow className="bg-muted/35 hover:bg-muted/35">
                              <TableHead className="h-9 text-[11.5px] font-medium text-muted-foreground">{t('settings.method')}</TableHead>
                              <TableHead className="h-9 text-[11.5px] font-medium text-muted-foreground">{t('settings.path')}</TableHead>
                              <TableHead className="h-9 text-[11.5px] font-medium text-muted-foreground">{t('settings.endpointDesc')}</TableHead>
                              <TableHead className="h-9 w-16 text-right text-[11.5px] font-medium text-muted-foreground" />
                            </TableRow>
                          </TableHeader>
                          <TableBody>
                            {([
                              { method: 'POST', prefix: '/v1/', tail: 'chat/completions', desc: t('settings.openaiCompat') },
                              { method: 'POST', prefix: '/v1/', tail: 'responses', desc: t('settings.responsesApi') },
                              { method: 'POST', prefix: '/v1/', tail: 'messages', desc: t('settings2.messagesEndpoint') },
                              { method: 'POST', prefix: '/v1/', tail: 'images/generations', desc: t('settings.imageGenerationApi') },
                              { method: 'POST', prefix: '/v1/', tail: 'images/edits', desc: t('settings.imageEditApi') },
                              { method: 'GET', prefix: '/v1/', tail: 'models', desc: t('settings.modelList') },
                            ] as const).map((ep) => {
                              const fullPath = `${ep.prefix}${ep.tail}`
                              return (
                                <TableRow key={fullPath} className="border-border/45 transition-colors hover:bg-muted/30">
                                  <TableCell className="py-2.5">
                                    <span
                                      className={cn(
                                        'inline-flex h-5 items-center rounded-md px-1.5 font-mono text-[10.5px] font-semibold ring-1 ring-inset',
                                        ep.method === 'GET'
                                          ? 'bg-emerald-500/10 text-emerald-700 ring-emerald-500/20 dark:bg-emerald-500/15 dark:text-emerald-300'
                                          : 'bg-sky-500/10 text-sky-700 ring-sky-500/20 dark:bg-sky-500/15 dark:text-sky-300',
                                      )}
                                    >
                                      {ep.method}
                                    </span>
                                  </TableCell>
                                  <TableCell className="py-2.5 font-mono text-[12.5px]">
                                    <span className="text-muted-foreground/55">{ep.prefix}</span>
                                    <span className="font-medium text-foreground">{ep.tail}</span>
                                  </TableCell>
                                  <TableCell className="py-2.5 text-xs text-muted-foreground">{ep.desc}</TableCell>
                                  <TableCell className="py-2.5 text-right">
                                    <button
                                      type="button"
                                      onClick={() => {
                                        void navigator.clipboard?.writeText(fullPath).catch(() => {})
                                        setCopiedEndpoint(fullPath)
                                        if (copiedEndpointTimerRef.current !== null) {
                                          window.clearTimeout(copiedEndpointTimerRef.current)
                                        }
                                        copiedEndpointTimerRef.current = window.setTimeout(() => {
                                          setCopiedEndpoint(null)
                                        }, 1600)
                                        showToast(`${t('settings.copiedEndpoint')}: ${fullPath}`, 'success', 1500)
                                      }}
                                      title={copiedEndpoint === fullPath ? t('settings.copiedEndpoint') : t('settings.copyEndpoint')}
                                      aria-label={`${t('settings.copyEndpoint')} ${fullPath}`}
                                      className={cn(
                                        'inline-flex size-7 items-center justify-center rounded-lg transition-all duration-150',
                                        copiedEndpoint === fullPath
                                          ? 'bg-emerald-500/12 text-emerald-600 dark:bg-emerald-500/20 dark:text-emerald-400'
                                          : 'text-muted-foreground hover:bg-muted hover:text-foreground',
                                      )}
                                    >
                                      {copiedEndpoint === fullPath ? (
                                        <Check className="size-3.5" />
                                      ) : (
                                        <Copy className="size-3.5" />
                                      )}
                                    </button>
                                  </TableCell>
                                </TableRow>
                              )
                            })}
                          </TableBody>
                        </Table>
                      </div>
                    </div>
                </SettingsCard>
              </SettingsSection>
            </>
          ) : null}
          </div>
        </motion.div>

        {/* 只有手动保存字段有改动时才出现的底部操作条；开关/下拉类已自动保存，不需要它。 */}
        <AnimatePresence>
          {dirtyCount > 0 ? (
            <motion.div
              key="settings-unsaved-bar"
              role="status"
              initial={reducedMotion ? false : { opacity: 0, y: 18, scale: 0.98 }}
              animate={{ opacity: 1, y: 0, scale: 1 }}
              exit={reducedMotion ? { opacity: 0 } : { opacity: 0, y: 14, scale: 0.98 }}
              transition={reducedMotion ? { duration: 0 } : { type: 'spring', stiffness: 420, damping: 32 }}
              className="sticky bottom-3 z-30 mx-auto mt-3 flex max-w-3xl flex-wrap items-center justify-between gap-3 rounded-2xl border border-amber-500/35 bg-popover/95 px-4 py-2.5 shadow-[0_18px_46px_rgba(15,23,42,0.16)] backdrop-blur-xl dark:shadow-[0_20px_50px_rgba(0,0,0,0.45)] max-lg:bottom-[calc(5.5rem+env(safe-area-inset-bottom,0px))]"
            >
              <div className="flex min-w-0 items-center gap-2.5">
                <span className="relative flex size-2 shrink-0" aria-hidden="true">
                  <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-amber-400 opacity-75" />
                  <span className="relative inline-flex size-2 rounded-full bg-amber-500" />
                </span>
                <div className="min-w-0">
                  <div className="text-[13.5px] font-semibold text-foreground">{t('settings.saveStatusUnsaved', { n: dirtyCount })}</div>
                  <p className="text-[11px] leading-relaxed text-muted-foreground">{t('settings.saveStatusUnsavedHint')}</p>
                </div>
              </div>
              <div className="flex shrink-0 items-center gap-2 max-sm:w-full">
                <Button variant="ghost" size="sm" onClick={discardChanges} disabled={savingSettings} className="h-8 rounded-xl max-sm:flex-1">
                  <RotateCcw className="size-3.5" />
                  {t('settings.discardChanges')}
                </Button>
                {renderSaveButton('h-8 rounded-xl max-sm:flex-1', true)}
              </div>
            </motion.div>
          ) : null}
        </AnimatePresence>

        {/* 长页面滚动时浮现的快捷返回顶部按钮 */}
        <AnimatePresence>
          {showBackToTop ? (
            <motion.button
              key="settings-back-to-top"
              type="button"
              initial={reducedMotion ? false : { opacity: 0, y: 12, scale: 0.92 }}
              animate={{ opacity: 1, y: 0, scale: 1 }}
              exit={reducedMotion ? { opacity: 0 } : { opacity: 0, y: 10, scale: 0.92 }}
              transition={reducedMotion ? { duration: 0 } : { duration: 0.18, ease: [0.22, 1, 0.36, 1] }}
              onClick={() => window.scrollTo({ top: 0, behavior: reducedMotion ? 'auto' : 'smooth' })}
              title={t('settings.backToTop')}
              aria-label={t('settings.backToTop')}
              className={cn(
                'fixed right-6 z-25 hidden size-10 items-center justify-center rounded-full border border-border/75 bg-card/90 text-muted-foreground shadow-lg backdrop-blur-xl transition-colors hover:border-primary/40 hover:text-primary md:inline-flex',
                dirtyCount > 0 ? 'bottom-20' : 'bottom-6',
              )}
            >
              <ArrowUp className="size-4" />
            </motion.button>
          ) : null}
        </AnimatePresence>
      </>
    </StateShell>
  )
}
