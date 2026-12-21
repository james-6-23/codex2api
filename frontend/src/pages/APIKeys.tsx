import { ANTIGRAVITY_DEFAULT_MODELS as DEFAULT_ANTIGRAVITY_MODEL_OPTIONS } from "../lib/antigravityModels";
import type { ChangeEvent, FormEvent, ReactNode } from "react";
import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { useTranslation } from "react-i18next";
import { api } from "../api";
import APIKeyConcurrencyBadge, { useAPIKeyConcurrency } from "../components/APIKeyConcurrencyBadge";
import KeyUsageAccountPermissions from "../components/KeyUsageAccountPermissions";
import APIKeyChannelBadge from "../components/APIKeyChannelBadge";
import APIKeyTokenUsagePanel from "../components/APIKeyTokenUsagePanel";
import APIKeyModelRequestLimitsEditor from "../components/APIKeyModelRequestLimitsEditor";
import APIKeyModelRequestUsageCard from "../components/APIKeyModelRequestUsage";
import ChipInput from "../components/ChipInput";
import Modal from "../components/Modal";
import ChannelLogo from "../components/ChannelLogo";
import PageHeader from "../components/PageHeader";
import { SegmentedTabs } from "../components/SegmentedTabs";
import StateShell from "../components/StateShell";
import { GlideMenu, ValuePill } from "@/components/ui/beautiful";
import APIKeyPortalsTab from "./api-keys/APIKeyPortalsTab";
import {
  APIKeyIPAllowChip,
  APIKeyPromptPolicyChip,
  KeyScopeBudgetChip,
  WindowCostPills,
} from "./api-keys/APIKeyPolicyChips";
import "./api-keys.css";
import { useConfirmDialog } from "../hooks/useConfirmDialog";
import { useDataLoader } from "../hooks/useDataLoader";
import { useToast } from "../hooks/useToast";
import { useVisibleChannels } from "../visibleChannels";
import type {
  AccountGroup,
  APIKeyLimits,
  APIKeyModelRequestUsage,
  APIKeyScopeLimit,
  APIKeyScopeUsageItem,
  APIKeyScopeUsageWindow,
  APIKeyScopeCumulativeUsage,
  APIKeyScopeSummaryItem,
  APIKeyRow,
  PromptFilterNewAPIBinding,
  SystemSettings,
  UpdateAPIKeyRequest,
} from "../types";
import { canStartAPIKeyBulkReset } from "../lib/apiKeyOperationState";
import { canResetAPIKeyWeeklyQuota } from "../lib/apiKeyQuota";
import { createUUID } from "../lib/uuid";
import { supportsChatGPTLive } from "../lib/apiKeyLive";
import {
  ipAllowChanged,
  ipAllowFromAPIKey,
  ipAllowToPayload,
  MAX_IP_ALLOW_RULES,
} from "../lib/apiKeyIPAllow";
import {
  modelRequestLimitsFromAPIKey,
  modelRequestLimitsToPayload,
  type ModelRequestLimitFormState,
} from "../lib/apiKeyModelRequests";
import { getErrorMessage } from "../utils/error";
import { formatBeijingTime, formatRelativeTime } from "../utils/time";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Select, type SelectOption } from "@/components/ui/select";
import {
  Sheet,
  SheetBody,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { Switch } from "@/components/ui/switch";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { cn } from "@/lib/utils";
import {
  Activity,
  BarChart3,
  Check,
  Copy,
  CalendarClock,
  CircleDollarSign,
  Eye,
  EyeOff,
  ArrowUpDown,
  Gauge,
  KeyRound,
  Loader2,
  LockKeyhole,
  Network,
  Pencil,
  Plus,
  Power,
  RotateCcw,
  Search,
  ShieldAlert,
  ShieldCheck,
  SlidersHorizontal,
  Waypoints,
  Trash2,
  X,
  XCircle,
} from "lucide-react";

type ExpireMode = "never" | "7" | "30" | "90" | "custom";
type TokenLimitUnit = "token" | "k" | "m" | "b";
type StatusFilter = "all" | "active" | "expired" | "quota_exhausted" | "expiring_soon" | "disabled";
type ChannelFilter = "all" | UpstreamChannel;
type APIKeyStatus = "active" | "expired" | "quota_exhausted" | "disabled";
type SortMode = "created_desc" | "last_used_desc" | "quota_usage_desc" | "name_asc";

const KEY_REVEAL_MS = 30_000;
const EXPIRING_SOON_MS = 7 * 24 * 60 * 60 * 1000;

interface CreateKeyFormState {
  name: string;
  key: string;
  quotaLimit: string;
  expireMode: ExpireMode;
  expiresAt: string;
  allowedGroupIds: number[];
  limits: LimitsFormState;
}

interface EditKeyFormState {
  name: string;
  quotaLimit: string;
  expireMode: ExpireMode;
  expiresAt: string;
  allowedGroupIds: number[];
  limits: LimitsFormState;
}

interface LimitsFormState {
  ipAllow: string;
  modelAllow: string[];
  modelDeny: string[];
  planAllow: string[];
  noAffinityGroupIds: number[];
  rpm: string;
  rpd: string;
  maxConcurrency: string;
  costLimit5h: string;
  costLimit7d: string;
  costLimit30d: string;
  // 自然日(服务器时区,零点清零)限额,与上面的滑动窗口语义不同(issue #460)。
  costLimitDaily: string;
  tokenLimit5h: string;
  tokenLimit5hUnit: TokenLimitUnit;
  tokenLimit7d: string;
  tokenLimit7dUnit: TokenLimitUnit;
  tokenLimit30d: string;
  tokenLimit30dUnit: TokenLimitUnit;
  tokenLimitDaily: string;
  tokenLimitDailyUnit: TokenLimitUnit;
  imageGenerationPolicy: ImageGenerationPolicy;
  chatCompletionsPolicy: ChatCompletionsPolicy;
  allowLive: boolean;
  externalScheduler: boolean;
  upstreamChannel: UpstreamChannel;
  scopeLimits: ScopeLimitFormState[];
  modelRequestLimits: ModelRequestLimitFormState[];
}

type ImageGenerationPolicy = "allow" | "strip" | "block";
type ChatCompletionsPolicy = "inherit" | "allow" | "block";
type UpstreamChannel = "auto" | "codex" | "grok" | "antigravity" | "claude" | "kiro" | "opencode";

// ScopeLimitFormState 是「该 Key × 某分组/账号」预算的一行表单（issue #439）。
// 数值统一按字符串保存,空串表示不限,与其它限额字段一致。
interface ScopeLimitFormState {
  scopeType: "group" | "account";
  scopeId: string;
  onExhausted: "skip" | "reject";
  cost5h: string;
  cost1d: string;
  cost7d: string;
  cost30d: string;
  token5h: string;
  token1d: string;
  token7d: string;
  token30d: string;
  requests1d: string;
  maxConcurrency: string;
  quotaCost: string;
  quotaTokens: string;
  quotaRequests: string;
}

const emptyScopeLimitRow: ScopeLimitFormState = {
  scopeType: "group",
  scopeId: "",
  onExhausted: "skip",
  cost5h: "",
  cost1d: "",
  cost7d: "",
  cost30d: "",
  token5h: "",
  token1d: "",
  token7d: "",
  token30d: "",
  requests1d: "",
  maxConcurrency: "",
  quotaCost: "",
  quotaTokens: "",
  quotaRequests: "",
};

// Grok 账号都未声明模型时的下拉兜底(与 Grok 账号页测试模型列表一致)。
const DEFAULT_GROK_MODEL_OPTIONS = [
  "grok-4.7",
  "grok-4.7-fast",
  "grok-4.6",
  "grok-4.5",
  "grok-4",
  "grok-3-fast",
  "grok-3",
  "grok-2",
];

// Keep this fallback in lockstep with proxy.defaultClaudeModelIDs. The
// server catalog normally wins; these aliases are only used when no
// Claude account has populated a catalog yet.
const DEFAULT_CLAUDE_MODEL_OPTIONS = [
  "claude-opus-4-5",
  "claude-sonnet-4-5",
  "claude-haiku-4-5",
];

function accountGroupsForUpstreamChannel(
  groups: AccountGroup[],
  channel: UpstreamChannel,
): AccountGroup[] {
  return channel === "auto"
    ? groups
    : groups.filter((group) => group.channel === channel);
}

function compatibleGroupIdsForUpstreamChannel(
  ids: number[],
  groups: AccountGroup[],
  channel: UpstreamChannel,
): number[] {
  if (channel === "auto") return ids;
  const compatibleIds = new Set(
    accountGroupsForUpstreamChannel(groups, channel).map((group) => group.id),
  );
  return ids.filter((id) => compatibleIds.has(id));
}

const TOKEN_LIMIT_UNIT_MULTIPLIERS: Record<TokenLimitUnit, number> = {
  token: 1,
  k: 1_000,
  m: 1_000_000,
  b: 1_000_000_000,
};

const TOKEN_LIMIT_UNIT_ORDER: TokenLimitUnit[] = ["b", "m", "k", "token"];

const emptyLimitsForm: LimitsFormState = {
  ipAllow: "",
  modelAllow: [],
  modelDeny: [],
  planAllow: [],
  noAffinityGroupIds: [],
  rpm: "",
  rpd: "",
  maxConcurrency: "",
  costLimit5h: "",
  costLimit7d: "",
  costLimit30d: "",
  costLimitDaily: "",
  tokenLimit5h: "",
  tokenLimit5hUnit: "token",
  tokenLimitDaily: "",
  tokenLimitDailyUnit: "token",
  tokenLimit7d: "",
  tokenLimit7dUnit: "token",
  tokenLimit30d: "",
  tokenLimit30dUnit: "token",
  imageGenerationPolicy: "allow",
  chatCompletionsPolicy: "inherit",
  allowLive: false,
  externalScheduler: false,
  upstreamChannel: "auto",
  scopeLimits: [],
  modelRequestLimits: [],
};

const initialCreateForm: CreateKeyFormState = {
  name: "",
  key: "",
  quotaLimit: "",
  expireMode: "never",
  expiresAt: "",
  allowedGroupIds: [],
  limits: { ...emptyLimitsForm, allowLive: true },
};

const initialEditForm: EditKeyFormState = {
  name: "",
  quotaLimit: "",
  expireMode: "never",
  expiresAt: "",
  allowedGroupIds: [],
  limits: emptyLimitsForm,
};

// 比较打开抽屉时的表单值。列表刷新可能带回其他管理员的新配置，
// 未改动的字段不能用旧表单覆盖，尤其是仅显示到分钟的过期时间。
function changedKeyFields(before: EditKeyFormState, after: EditKeyFormState) {
  const differs = (a: unknown, b: unknown) =>
    a !== b && (!Array.isArray(a) || JSON.stringify(a) !== JSON.stringify(b));
  const limitKeys = Object.keys(after.limits) as (keyof LimitsFormState)[];
  return {
    name: before.name.trim() !== after.name.trim(),
    quota: before.quotaLimit !== after.quotaLimit.trim(),
    expiration: before.expireMode !== after.expireMode ||
      (after.expireMode === "custom" && before.expiresAt !== after.expiresAt),
    groups: differs(before.allowedGroupIds, after.allowedGroupIds),
    ip: ipAllowChanged(after.limits.ipAllow, before.limits.ipAllow),
    otherLimits: limitKeys.some(
      (key) => key !== "ipAllow" && differs(before.limits[key], after.limits[key]),
    ),
  };
}

export default function APIKeys() {
  const { t } = useTranslation();
  const [createDialogOpen, setCreateDialogOpen] = useState(false);
  const [createForm, setCreateForm] =
    useState<CreateKeyFormState>(initialCreateForm);
  const [createdKeyId, setCreatedKeyId] = useState<number | null>(null);
  const [createdReveal, setCreatedReveal] = useState<{
    id: number;
    name: string;
    key: string;
  } | null>(null);
  const [createdRevealAck, setCreatedRevealAck] = useState(false);
  const [visibleKeys, setVisibleKeys] = useState<Set<number>>(new Set());
  const revealTimers = useRef<Map<number, number>>(new Map());
  const [copiedToken, setCopiedToken] = useState<string | null>(null);
  const copyFeedbackTimer = useRef<number | null>(null);
  const [activeTab, setActiveTab] = useState<"keys" | "token-usage" | "portals">("keys");
  const [statusFilter, setStatusFilter] = useState<StatusFilter>("all");
  const [channelFilter, setChannelFilter] = useState<ChannelFilter>("all");
  const [searchQuery, setSearchQuery] = useState("");
  const [sortMode, setSortMode] = useState<SortMode>("created_desc");
  const [creating, setCreating] = useState(false);
  const [deletingIds, setDeletingIds] = useState<Set<number>>(new Set());
  const [editingKey, setEditingKey] = useState<APIKeyRow | null>(null);
  // 编辑抽屉里展示 scope 预算的当前用量（issue #439）；打开时按需拉一次。
  const [scopeUsage, setScopeUsage] = useState<APIKeyScopeUsageItem[]>([]);
  const [modelRequestUsage, setModelRequestUsage] = useState<APIKeyModelRequestUsage[]>([]);
  const [modelRequestUsageLoading, setModelRequestUsageLoading] = useState(false);
  const [modelRequestUsageError, setModelRequestUsageError] = useState("");
  // 列表页的 scope 预算概览：按 Key ID 索引，仅在存在配了预算的 Key 时才有内容。
  const [scopeSummary, setScopeSummary] = useState<
    Record<string, APIKeyScopeSummaryItem[]>
  >({});
  const [editForm, setEditForm] = useState<EditKeyFormState>(initialEditForm);
  const [editBaseline, setEditBaseline] = useState<EditKeyFormState>(initialEditForm);
  const [editTab, setEditTab] = useState<"basic" | "limits" | "permissions">("basic");
  const editChanges = useMemo(() => changedKeyFields(editBaseline, editForm), [editBaseline, editForm]);
  const editDirty = Object.values(editChanges).some(Boolean);
  const [saving, setSaving] = useState(false);
  const [resettingAll, setResettingAll] = useState(false);
  const weeklyResetRequestIds = useRef(new Map<number, string>());
  const weeklyResetInFlight = useRef(new Set<number>());
  const [savingPublicUsagePage, setSavingPublicUsagePage] = useState(false);
  const [savingPublicImageStudioPage, setSavingPublicImageStudioPage] =
    useState(false);
  const [savingPublicAccountPortalPage, setSavingPublicAccountPortalPage] =
    useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const { showToast } = useToast();
  const { confirm, confirmDialog } = useConfirmDialog();
  const { channels: visibleChannels, isChannelVisible } = useVisibleChannels();

  useEffect(() => {
    if (
      channelFilter !== "all" &&
      channelFilter !== "auto" &&
      !isChannelVisible(channelFilter)
    ) {
      setChannelFilter("all");
    }
  }, [channelFilter, isChannelVisible]);

  useEffect(() => {
    let cancelled = false;
    setModelRequestUsage([]);
    setModelRequestUsageError("");
    setModelRequestUsageLoading(false);
    if (!editingKey || !editingKey.limits?.model_request_limits?.length) return;
    setModelRequestUsageLoading(true);
    void api.getAPIKeyModelRequestUsage(editingKey.id)
      .then((result) => {
        if (!cancelled) setModelRequestUsage(result.model_request_usage ?? []);
      })
      .catch((error) => {
        if (!cancelled) setModelRequestUsageError(getErrorMessage(error));
      })
      .finally(() => {
        if (!cancelled) setModelRequestUsageLoading(false);
      });
    return () => { cancelled = true; };
  }, [editingKey]);

  useEffect(() => {
    return () => {
      revealTimers.current.forEach((timer) => window.clearTimeout(timer));
      revealTimers.current.clear();
      if (copyFeedbackTimer.current) {
        window.clearTimeout(copyFeedbackTimer.current);
      }
    };
  }, []);

  const loadKeys = useCallback(async () => {
    const [keysResponse, groupsResponse, modelsResponse, settingsResponse, promptBindingsResponse] = await Promise.all([
      api.getAPIKeys(),
      api.listAccountGroups().catch(() => ({ groups: [] })),
      api
        .getModels()
        .catch(() => ({ models: [] as string[] })) as Promise<{
        models?: string[];
        grok_models?: string[];
        antigravity_models?: string[];
        claude_models?: string[];
        kiro_models?: string[];
        opencode_models?: string[];
      }>,
      api.getSettings().catch((): SystemSettings | null => null),
      api.getPromptFilterNewAPIBindings().catch(() => ({ bindings: [] as PromptFilterNewAPIBinding[] })),
    ]);
    return {
      keys: keysResponse.keys ?? [],
      groups: groupsResponse.groups ?? [],
      modelOptions: modelsResponse.models ?? [],
      grokModelOptions: modelsResponse.grok_models ?? [],
      antigravityModelOptions: modelsResponse.antigravity_models ?? [],
      claudeModelOptions: modelsResponse.claude_models ?? [],
      kiroModelOptions: modelsResponse.kiro_models ?? [],
      openCodeModelOptions: modelsResponse.opencode_models ?? [],
      settings: settingsResponse,
      promptBindings: promptBindingsResponse.bindings ?? [],
    };
  }, []);

  const { data, setData, loading, error, reload, reloadSilently } = useDataLoader<{
    keys: APIKeyRow[];
    groups: AccountGroup[];
    modelOptions: string[];
    grokModelOptions: string[];
    antigravityModelOptions: string[];
    claudeModelOptions: string[];
    kiroModelOptions: string[];
    openCodeModelOptions: string[];
    settings: SystemSettings | null;
    promptBindings: PromptFilterNewAPIBinding[];
  }>({
    initialData: {
      keys: [],
      groups: [],
      modelOptions: [],
      grokModelOptions: [],
      antigravityModelOptions: [],
      claudeModelOptions: [],
      kiroModelOptions: [],
      openCodeModelOptions: [],
      settings: null,
      promptBindings: [],
    },
    load: loadKeys,
  });
  const concurrency = useAPIKeyConcurrency();
  const keys = data.keys;
  const groups = data.groups;
  const modelOptions = data.modelOptions;
  const promptBindingsByKey = useMemo(
    () => new Map(data.promptBindings.map((binding) => [binding.api_key_id, binding])),
    [data.promptBindings],
  );

  // scope 预算概览单独拉：它需要跨 Key 的用量聚合，不该拖慢 Key 列表本身。
  const anyScopeBudget = keys.some(
    (keyRow) => (keyRow.limits?.scope_limits?.length ?? 0) > 0,
  );
  useEffect(() => {
    if (!anyScopeBudget) {
      setScopeSummary({});
      return;
    }
    let cancelled = false;
    void api
      .getAPIKeysScopeSummary()
      .then((res) => {
        if (!cancelled) setScopeSummary(res.summary ?? {});
      })
      .catch(() => {
        if (!cancelled) setScopeSummary({});
      });
    return () => {
      cancelled = true;
    };
  }, [anyScopeBudget, keys.length]);
  // 模型下拉跟随渠道选择:grok 只列 Grok 模型(账号未声明时用常见兜底),
  // codex 只列 Codex 目录,auto 合并两者。
  const grokModelOptions =
    data.grokModelOptions.length > 0
      ? data.grokModelOptions
      : DEFAULT_GROK_MODEL_OPTIONS;
  const antigravityModelOptions =
    data.antigravityModelOptions.length > 0
      ? data.antigravityModelOptions
      : DEFAULT_ANTIGRAVITY_MODEL_OPTIONS;
  const claudeModelOptions =
    data.claudeModelOptions.length > 0
      ? data.claudeModelOptions
      : DEFAULT_CLAUDE_MODEL_OPTIONS;
  const modelOptionsForChannel = useCallback(
    (channel: UpstreamChannel): string[] => {
      if (channel === "grok") return grokModelOptions;
      if (channel === "antigravity") return antigravityModelOptions;
      if (channel === "codex") return modelOptions;
      if (channel === "claude") return claudeModelOptions;
      if (channel === "kiro") return data.kiroModelOptions;
      if (channel === "opencode") return data.openCodeModelOptions;
      const seen = new Set(modelOptions.map((m) => m.toLowerCase()));
      const merged = [...modelOptions];
      for (const candidate of [...grokModelOptions, ...antigravityModelOptions, ...claudeModelOptions, ...data.kiroModelOptions, ...data.openCodeModelOptions]) {
        if (!seen.has(candidate.toLowerCase())) {
          seen.add(candidate.toLowerCase());
          merged.push(candidate);
        }
      }
      return merged;
    },
    [modelOptions, grokModelOptions, antigravityModelOptions, claudeModelOptions, data.kiroModelOptions, data.openCodeModelOptions],
  );
  const createSelectableGroups = useMemo(
    () =>
      accountGroupsForUpstreamChannel(
        groups,
        createForm.limits.upstreamChannel,
      ),
    [createForm.limits.upstreamChannel, groups],
  );
  const editSelectableGroups = useMemo(
    () =>
      accountGroupsForUpstreamChannel(
        groups,
        editForm.limits.upstreamChannel,
      ),
    [editForm.limits.upstreamChannel, groups],
  );
  const publicUsagePageEnabled = data.settings?.public_key_usage_page_enabled ?? true;
  const publicImageStudioPageEnabled =
    data.settings?.public_image_studio_page_enabled ?? true;
  const publicAccountPortalPageEnabled =
    data.settings?.public_account_portal_page_enabled ?? false;
  const showInitialSkeleton = loading && keys.length === 0;

  const handleRefresh = useCallback(async () => {
    setRefreshing(true);
    try {
      await reloadSilently();
    } finally {
      setRefreshing(false);
    }
  }, [reloadSilently]);

  const keyUsageUrl = useMemo(() => {
    if (typeof window === "undefined") return "/key-usage";
    return `${window.location.origin}/key-usage`;
  }, []);

  const imageStudioUrl = useMemo(() => {
    if (typeof window === "undefined") return "/image-studio";
    return `${window.location.origin}/image-studio`;
  }, []);

  const accountPortalUrl = useMemo(() => {
    if (typeof window === "undefined") return "/account-portal";
    return `${window.location.origin}/account-portal`;
  }, []);

  const statusCounts = useMemo(() => {
    const counts = {
      all: keys.length,
      active: 0,
      expired: 0,
      quota_exhausted: 0,
      expiring_soon: 0,
      disabled: 0,
    };
    const now = Date.now();
    for (const keyRow of keys) {
      const status = getAPIKeyStatus(keyRow);
      if (status === "active") counts.active += 1;
      else if (status === "expired") counts.expired += 1;
      else if (status === "disabled") counts.disabled += 1;
      else counts.quota_exhausted += 1;

      if (
        status === "active" &&
        keyRow.expires_at &&
        new Date(keyRow.expires_at).getTime() - now <= EXPIRING_SOON_MS &&
        new Date(keyRow.expires_at).getTime() > now
      ) {
        counts.expiring_soon += 1;
      }
    }
    return counts;
  }, [keys]);

  const activeConcurrencyTotal = useMemo(
    () =>
      Object.values(concurrency ?? {}).reduce(
        (sum, count) => sum + (Number.isFinite(count) && count > 0 ? count : 0),
        0,
      ),
    [concurrency],
  );

  const enabledPortalsCount =
    Number(publicUsagePageEnabled) +
    Number(publicImageStudioPageEnabled) +
    Number(publicAccountPortalPageEnabled);

  const filteredKeys = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    const now = Date.now();
    const filtered = keys.filter((keyRow) => {
      const status = getAPIKeyStatus(keyRow);
      if (statusFilter === "active" && status !== "active") return false;
      if (statusFilter === "expired" && status !== "expired") return false;
      if (statusFilter === "quota_exhausted" && status !== "quota_exhausted")
        return false;
      if (statusFilter === "disabled" && status !== "disabled") return false;
      if (statusFilter === "expiring_soon") {
        if (status !== "active" || !keyRow.expires_at) return false;
        const expiresAt = new Date(keyRow.expires_at).getTime();
        if (!(expiresAt > now && expiresAt - now <= EXPIRING_SOON_MS))
          return false;
      }
      if (channelFilter !== "all") {
        const keyChannel = keyRow.limits?.upstream_channel || "auto";
        if (keyChannel !== channelFilter) return false;
      }
      if (!q) return true;
      const haystack = [
        keyRow.name,
        keyRow.key,
        keyRow.raw_key,
        String(keyRow.id),
      ]
        .filter(Boolean)
        .join(" ")
        .toLowerCase();
      return haystack.includes(q);
    });

    const sorted = filtered.slice();
    sorted.sort((a, b) => {
      switch (sortMode) {
        case "name_asc":
          return a.name.localeCompare(b.name, undefined, {
            sensitivity: "base",
          });
        case "last_used_desc": {
          const aTime = a.last_used_at
            ? new Date(a.last_used_at).getTime()
            : 0;
          const bTime = b.last_used_at
            ? new Date(b.last_used_at).getTime()
            : 0;
          if (bTime !== aTime) return bTime - aTime;
          return (
            new Date(b.created_at || 0).getTime() -
            new Date(a.created_at || 0).getTime()
          );
        }
        case "quota_usage_desc": {
          const aRatio =
            a.quota_limit > 0 ? a.quota_used / a.quota_limit : -1;
          const bRatio =
            b.quota_limit > 0 ? b.quota_used / b.quota_limit : -1;
          if (bRatio !== aRatio) return bRatio - aRatio;
          return b.total_used - a.total_used;
        }
        case "created_desc":
        default:
          return (
            new Date(b.created_at || 0).getTime() -
            new Date(a.created_at || 0).getTime()
          );
      }
    });
    return sorted;
  }, [channelFilter, keys, searchQuery, sortMode, statusFilter]);

  const channelFilterOptions = useMemo<SelectOption[]>(() => {
    const channelLabels: Record<Exclude<UpstreamChannel, "auto">, string> = {
      codex: t("apiKeys.limits.upstreamChannelCodex"),
      grok: t("apiKeys.limits.upstreamChannelGrok"),
      antigravity: t("apiKeys.limits.upstreamChannelAntigravity"),
      claude: t("apiKeys.limits.upstreamChannelClaude"),
      kiro: t("apiKeys.limits.upstreamChannelKiro"),
      opencode: t("apiKeys.limits.upstreamChannelOpenCode", {
        defaultValue: "OpenCode",
      }),
    };
    return [
      { label: t("apiKeys.channelFilterAll"), value: "all" },
      { label: t("apiKeys.limits.upstreamChannelAutoTab"), value: "auto" },
      ...visibleChannels.map((ch) => ({
        label: channelLabels[ch] ?? ch,
        value: ch,
      })),
    ];
  }, [t, visibleChannels]);

  const sortOptions = useMemo(
    () => [
      { label: t("apiKeys.sortCreated"), value: "created_desc" },
      { label: t("apiKeys.sortLastUsed"), value: "last_used_desc" },
      { label: t("apiKeys.sortQuotaUsage"), value: "quota_usage_desc" },
      { label: t("apiKeys.sortName"), value: "name_asc" },
    ],
    [t],
  );

  const expireOptions = useMemo(
    () => [
      { label: t("apiKeys.expireNever"), value: "never" },
      { label: t("apiKeys.expire7Days"), value: "7" },
      { label: t("apiKeys.expire30Days"), value: "30" },
      { label: t("apiKeys.expire90Days"), value: "90" },
      { label: t("apiKeys.expireCustom"), value: "custom" },
    ],
    [t],
  );

  const updateCreateForm = (patch: Partial<CreateKeyFormState>) => {
    setCreateForm((current) => ({ ...current, ...patch }));
  };

  const updateCreateUpstreamChannel = (upstreamChannel: UpstreamChannel) => {
    setCreateForm((current) => ({
      ...current,
      allowedGroupIds: compatibleGroupIdsForUpstreamChannel(
        current.allowedGroupIds,
        groups,
        upstreamChannel,
      ),
      limits: {
		...applyUpstreamChannel(current.limits, upstreamChannel),
        noAffinityGroupIds: compatibleGroupIdsForUpstreamChannel(
          current.limits.noAffinityGroupIds,
          groups,
          upstreamChannel,
        ),
      },
    }));
  };

  const closeCreateDialog = () => {
    if (creating) return;
    setCreateDialogOpen(false);
  };

  const handleTogglePublicUsagePage = async () => {
    const nextEnabled = !publicUsagePageEnabled;
    setSavingPublicUsagePage(true);
    try {
      await api.updateSettings({ public_key_usage_page_enabled: nextEnabled });
      showToast(
        nextEnabled
          ? t("apiKeys.publicUsageEnabledToast")
          : t("apiKeys.publicUsageDisabledToast"),
        "success",
      );
      setData((current) => ({
        ...current,
        settings: current.settings
          ? {
              ...current.settings,
              public_key_usage_page_enabled: nextEnabled,
            }
          : current.settings,
      }));
      await reloadSilently();
    } catch (err) {
      showToast(getErrorMessage(err), "error");
    } finally {
      setSavingPublicUsagePage(false);
    }
  };

  const handleTogglePublicImageStudioPage = async () => {
    const nextEnabled = !publicImageStudioPageEnabled;
    setSavingPublicImageStudioPage(true);
    try {
      await api.updateSettings({
        public_image_studio_page_enabled: nextEnabled,
      });
      showToast(
        nextEnabled
          ? t("apiKeys.publicImageStudioEnabledToast")
          : t("apiKeys.publicImageStudioDisabledToast"),
        "success",
      );
      setData((current) => ({
        ...current,
        settings: current.settings
          ? {
              ...current.settings,
              public_image_studio_page_enabled: nextEnabled,
            }
          : current.settings,
      }));
      await reloadSilently();
    } catch (err) {
      showToast(getErrorMessage(err), "error");
    } finally {
      setSavingPublicImageStudioPage(false);
    }
  };

  const handleTogglePublicAccountPortalPage = async () => {
    const nextEnabled = !publicAccountPortalPageEnabled;
    setSavingPublicAccountPortalPage(true);
    try {
      await api.updateSettings({
        public_account_portal_page_enabled: nextEnabled,
      });
      showToast(
        nextEnabled
          ? t("apiKeys.publicAccountPortalEnabledToast")
          : t("apiKeys.publicAccountPortalDisabledToast"),
        "success",
      );
      setData((current) => ({
        ...current,
        settings: current.settings
          ? {
              ...current.settings,
              public_account_portal_page_enabled: nextEnabled,
            }
          : current.settings,
      }));
      await reloadSilently();
    } catch (err) {
      showToast(getErrorMessage(err), "error");
    } finally {
      setSavingPublicAccountPortalPage(false);
    }
  };

  const handleCreateKey = async (event?: FormEvent<HTMLFormElement>) => {
    event?.preventDefault();
    setCreating(true);
    try {
      const quotaLimitText = createForm.quotaLimit.trim();
      let quotaLimit: number | undefined;
      if (quotaLimitText) {
        quotaLimit = Number(quotaLimitText);
        if (!Number.isFinite(quotaLimit) || quotaLimit < 0) {
          showToast(t("apiKeys.quotaInvalid"), "error");
          return;
        }
      }

      const expirationPayload = buildExpirationPayload(createForm, t) as {
        expires_in_days?: number;
        expires_at?: string;
      };
      const payload = {
        name: createForm.name.trim() || t("apiKeys.defaultName"),
        ...(createForm.key.trim() ? { key: createForm.key.trim() } : {}),
        ...(quotaLimit && quotaLimit > 0 ? { quota_limit: quotaLimit } : {}),
        allowed_group_ids: createForm.allowedGroupIds,
        limits: {
          ...limitsFormToPayload(createForm.limits, t),
          ip_allow: ipAllowToPayload(createForm.limits.ipAllow, undefined, t),
        },
        ...expirationPayload,
      };

      const result = await api.createAPIKey(payload);
      setCreatedKeyId(result.id);
      setCreatedReveal({
        id: result.id,
        name: result.name,
        key: result.key,
      });
      setCreatedRevealAck(false);
      setCreateForm(initialCreateForm);
      setCreateDialogOpen(false);
      setStatusFilter("all");
      setChannelFilter("all");
      setSearchQuery("");
      setActiveTab("keys");
      showToast(t("apiKeys.keyCreateSuccess"));
      void reloadSilently();
    } catch (error) {
      showToast(
        `${t("apiKeys.createFailed")}: ${getErrorMessage(error)}`,
        "error",
      );
    } finally {
      setCreating(false);
    }
  };

  const handleDeleteKey = async (id: number) => {
    const confirmed = await confirm({
      title: t("apiKeys.deleteKeyTitle"),
      description: t("apiKeys.deleteKeyDesc"),
      confirmText: t("apiKeys.confirmDelete"),
      tone: "destructive",
      confirmVariant: "destructive",
    });
    if (!confirmed) return;

    setDeletingIds((prev) => new Set(prev).add(id));
    const previous = keys;
    setData((current) => ({
      ...current,
      keys: current.keys.filter((item) => item.id !== id),
    }));
    try {
      await api.deleteAPIKey(id);
      showToast(t("apiKeys.keyDeleted"));
      if (createdKeyId === id) setCreatedKeyId(null);
      setVisibleKeys((prev) => {
        const next = new Set(prev);
        next.delete(id);
        return next;
      });
      void reloadSilently();
    } catch (error) {
      setData((current) => ({ ...current, keys: previous }));
      showToast(
        `${t("apiKeys.deleteFailed")}: ${getErrorMessage(error)}`,
        "error",
      );
    } finally {
      setDeletingIds((prev) => {
        const next = new Set(prev);
        next.delete(id);
        return next;
      });
    }
  };

  const [resettingIds, setResettingIds] = useState<Set<number>>(new Set());
  const [togglingIds, setTogglingIds] = useState<Set<number>>(new Set());

  const handleToggleEnabled = async (keyRow: APIKeyRow) => {
    const nextEnabled = getAPIKeyStatus(keyRow) === "disabled";
    if (!nextEnabled) {
      const confirmed = await confirm({
        title: t("apiKeys.disableTitle"),
        description: t("apiKeys.disableDesc"),
        confirmText: t("apiKeys.disableConfirm"),
        tone: "destructive",
        confirmVariant: "destructive",
      });
      if (!confirmed) return;
    }

    setTogglingIds((prev) => new Set(prev).add(keyRow.id));
    try {
      await api.updateAPIKey(keyRow.id, { enabled: nextEnabled });
      setData((current) => ({
        ...current,
        keys: current.keys.map((item) =>
          item.id === keyRow.id
            ? {
                ...item,
                enabled: nextEnabled,
                status: nextEnabled ? undefined : "disabled",
              }
            : item,
        ),
      }));
      showToast(
        nextEnabled
          ? t("apiKeys.enableSuccess")
          : t("apiKeys.disableSuccess"),
      );
      void reloadSilently();
    } catch (error) {
      showToast(
        `${t("apiKeys.toggleFailed")}: ${getErrorMessage(error)}`,
        "error",
      );
    } finally {
      setTogglingIds((prev) => {
        const next = new Set(prev);
        next.delete(keyRow.id);
        return next;
      });
    }
  };
  const canResetAllQuotas = canStartAPIKeyBulkReset({
    keyCount: keys.length,
    resettingAll,
    resettingIds,
    deletingIds,
  });

  const handleResetQuota = async (keyRow: APIKeyRow) => {
    const confirmed = await confirm({
      title: t("apiKeys.resetQuotaTitle"),
      description: t("apiKeys.resetQuotaDesc"),
      confirmText: t("apiKeys.resetQuotaConfirm"),
      tone: "destructive",
      confirmVariant: "destructive",
    });
    if (!confirmed) return;

    setResettingIds((prev) => new Set(prev).add(keyRow.id));
    setData((current) => ({
      ...current,
      keys: current.keys.map((item) =>
        item.id === keyRow.id ? resetAPIKeyQuotaUsage(item) : item,
      ),
    }));
    try {
      await api.resetAPIKeyQuota(keyRow.id);
      showToast(t("apiKeys.resetQuotaSuccess"));
      void reloadSilently();
    } catch (error) {
      setData((current) => ({
        ...current,
        keys: current.keys.map((item) =>
          item.id === keyRow.id ? keyRow : item,
        ),
      }));
      showToast(
        `${t("apiKeys.resetQuotaFailed")}: ${getErrorMessage(error)}`,
        "error",
      );
    } finally {
      setResettingIds((prev) => {
        const next = new Set(prev);
        next.delete(keyRow.id);
        return next;
      });
    }
  };

  const handleResetWeeklyQuota = async (keyRow: APIKeyRow) => {
    if (
      !canResetAPIKeyWeeklyQuota(keyRow.limits) || resettingAll ||
      resettingIds.has(keyRow.id) || deletingIds.has(keyRow.id) ||
      weeklyResetInFlight.current.has(keyRow.id)
    ) return;

    weeklyResetInFlight.current.add(keyRow.id);
    try {
      const confirmed = await confirm({
        title: t("apiKeys.resetWeeklyQuotaTitle"),
        description: t("apiKeys.resetWeeklyQuotaDesc", {
          amount: formatUSD(keyRow.limits?.cost_limit_7d ?? 0),
        }),
        confirmText: t("apiKeys.resetWeeklyQuotaConfirm"),
        tone: "destructive",
        confirmVariant: "destructive",
      });
      if (!confirmed) return;

      setResettingIds((prev) => new Set(prev).add(keyRow.id));
      // Keep the same ID after a lost response so a retry cannot apply a second reset.
      const requestId = weeklyResetRequestIds.current.get(keyRow.id) ?? createUUID();
      weeklyResetRequestIds.current.set(keyRow.id, requestId);
      const result = await api.resetAPIKeyWeeklyQuota(keyRow.id, requestId);
      weeklyResetRequestIds.current.delete(keyRow.id);
      showToast(t("apiKeys.resetWeeklyQuotaSuccess", {
        amount: formatUSD(result.exempted_cost),
      }));
      const refreshed = await reloadSilently();
      if (refreshed) {
        setEditingKey((current) => current?.id === keyRow.id
          ? refreshed.keys.find((item) => item.id === keyRow.id) ?? null
          : current);
      }
    } catch (error) {
      showToast(
        `${t("apiKeys.resetWeeklyQuotaFailed")}: ${getErrorMessage(error)}`,
        "error",
      );
    } finally {
      weeklyResetInFlight.current.delete(keyRow.id);
      setResettingIds((prev) => {
        const next = new Set(prev);
        next.delete(keyRow.id);
        return next;
      });
    }
  };

  const handleResetAllQuotas = async () => {
    if (!canResetAllQuotas) return;
    const confirmed = await confirm({
      title: t("apiKeys.resetAllQuotasTitle"),
      description: t("apiKeys.resetAllQuotasDesc", { count: keys.length }),
      confirmText: t("apiKeys.resetAllQuotasConfirm"),
      tone: "destructive",
      confirmVariant: "destructive",
    });
    if (!confirmed) return;

    setResettingAll(true);
    try {
      const result = await api.resetAllAPIKeyQuotas();
      setData((current) => ({
        ...current,
        keys: current.keys.map(resetAPIKeyQuotaUsage),
      }));
      showToast(
        t("apiKeys.resetAllQuotasSuccess", { count: result.reset_count }),
      );
      void reloadSilently();
    } catch (error) {
      showToast(
        `${t("apiKeys.resetAllQuotasFailed")}: ${getErrorMessage(error)}`,
        "error",
      );
    } finally {
      setResettingAll(false);
    }
  };

  const handleCopy = async (text: string, token?: string) => {
    const markCopied = () => {
      if (!token) return;
      if (copyFeedbackTimer.current) {
        window.clearTimeout(copyFeedbackTimer.current);
      }
      setCopiedToken(token);
      copyFeedbackTimer.current = window.setTimeout(() => {
        setCopiedToken((current) => (current === token ? null : current));
      }, 1500);
    };
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(text);
        markCopied();
        showToast(t("common.copied"));
        return;
      }

      const textarea = document.createElement("textarea");
      textarea.value = text;
      textarea.setAttribute("readonly", "true");
      textarea.style.position = "fixed";
      textarea.style.opacity = "0";
      textarea.style.pointerEvents = "none";
      document.body.appendChild(textarea);
      textarea.select();
      textarea.setSelectionRange(0, text.length);
      const copied = document.execCommand("copy");
      document.body.removeChild(textarea);

      if (!copied) throw new Error("copy failed");
      markCopied();
      showToast(t("common.copied"));
    } catch {
      showToast(t("common.copyFailed"), "error");
    }
  };

  const hideKey = useCallback((id: number) => {
    const existing = revealTimers.current.get(id);
    if (existing) {
      window.clearTimeout(existing);
      revealTimers.current.delete(id);
    }
    setVisibleKeys((prev) => {
      if (!prev.has(id)) return prev;
      const next = new Set(prev);
      next.delete(id);
      return next;
    });
  }, []);

  const toggleVisible = (id: number) => {
    setVisibleKeys((prev) => {
      const next = new Set(prev);
      if (next.has(id)) {
        const existing = revealTimers.current.get(id);
        if (existing) {
          window.clearTimeout(existing);
          revealTimers.current.delete(id);
        }
        next.delete(id);
        return next;
      }
      next.add(id);
      const existing = revealTimers.current.get(id);
      if (existing) window.clearTimeout(existing);
      const timer = window.setTimeout(() => {
        hideKey(id);
      }, KEY_REVEAL_MS);
      revealTimers.current.set(id, timer);
      return next;
    });
  };

  const closeCreatedReveal = () => {
    if (!createdRevealAck) {
      showToast(t("apiKeys.createdRevealAckRequired"), "error");
      return;
    }
    setCreatedReveal(null);
    setCreatedRevealAck(false);
  };

  const startEditing = (keyRow: APIKeyRow) => {
    const limits = limitsFromAPIKey(keyRow.limits);
    setEditingKey(keyRow);
    setScopeUsage([]);
    if ((keyRow.limits?.scope_limits?.length ?? 0) > 0) {
      void api
        .getAPIKeyScopeUsage(keyRow.id)
        .then((res) => setScopeUsage(res.items ?? []))
        .catch(() => setScopeUsage([]));
    }
    const form: EditKeyFormState = {
      name: keyRow.name,
      quotaLimit: keyRow.quota_limit > 0 ? String(keyRow.quota_limit) : "",
      expireMode: keyRow.expires_at ? "custom" : "never",
      expiresAt: toDateTimeLocalValue(keyRow.expires_at),
      allowedGroupIds: compatibleGroupIdsForUpstreamChannel(
        keyRow.allowed_group_ids ?? [],
        groups,
        limits.upstreamChannel,
      ),
      limits: {
        ...limits,
        noAffinityGroupIds: compatibleGroupIdsForUpstreamChannel(
          limits.noAffinityGroupIds,
          groups,
          limits.upstreamChannel,
        ),
      },
    };
    setEditBaseline(form);
    setEditForm(form);
    setEditTab("basic");
  };

  // 重置某条 scope 的累计额度：累计额度不随时间回落，用完必须手动重置。
  const resetScopeQuota = async (
    scopeType: "group" | "account",
    scopeId: number,
  ) => {
    if (!editingKey) return;
    const confirmed = await confirm({
      title: t("apiKeys.limits.scopeQuotaResetTitle"),
      description: t("apiKeys.limits.scopeQuotaResetDesc"),
      confirmText: t("apiKeys.limits.scopeQuotaReset"),
      tone: "warning",
    });
    if (!confirmed) return;
    try {
      await api.resetAPIKeyScopeQuota(editingKey.id, {
        scope_type: scopeType,
        scope_id: scopeId,
      });
      showToast(t("apiKeys.limits.scopeQuotaResetDone"), "success");
      const res = await api.getAPIKeyScopeUsage(editingKey.id);
      setScopeUsage(res.items ?? []);
    } catch (err) {
      showToast(getErrorMessage(err), "error");
    }
  };

  const closeEditDialog = async () => {
    if (saving) return;
    if (editDirty) {
      const confirmed = await confirm({
        title: t("apiKeys.discardEditTitle"),
        description: t("apiKeys.discardEditDesc"),
        confirmText: t("apiKeys.discardEditConfirm"),
        tone: "warning",
      });
      if (!confirmed) return;
    }
    setEditingKey(null);
    setEditForm(initialEditForm);
    setEditBaseline(initialEditForm);
    setEditTab("basic");
    setScopeUsage([]);
  };

  const updateEditForm = (patch: Partial<EditKeyFormState>) => {
    setEditForm((current) => ({ ...current, ...patch }));
  };

  const updateEditUpstreamChannel = (upstreamChannel: UpstreamChannel) => {
    setEditForm((current) => ({
      ...current,
      allowedGroupIds: compatibleGroupIdsForUpstreamChannel(
        current.allowedGroupIds,
        groups,
        upstreamChannel,
      ),
      limits: {
		...applyUpstreamChannel(current.limits, upstreamChannel),
        noAffinityGroupIds: compatibleGroupIdsForUpstreamChannel(
          current.limits.noAffinityGroupIds,
          groups,
          upstreamChannel,
        ),
      },
    }));
  };

  const handleSaveEdit = async (event?: FormEvent<HTMLFormElement>) => {
    event?.preventDefault();
    if (!editingKey || !editDirty || saving) return;
    const trimmed = editForm.name.trim();
    if (!trimmed) {
      showToast(t("apiKeys.nameRequired"), "error");
      return;
    }
    setSaving(true);
    try {
      const patch: UpdateAPIKeyRequest = {};
      if (editChanges.name) patch.name = trimmed;
      if (editChanges.quota) patch.quota_limit = parseQuotaLimit(editForm.quotaLimit, t);
      if (editChanges.groups) patch.allowed_group_ids = editForm.allowedGroupIds;
      if (editChanges.expiration) {
        Object.assign(patch, buildExpirationPayload(editForm, t, { clearNever: true }));
      }

      // 只有 ip_allow 支持独立更新。其他限额仍按整组提交，省略未改动的白名单。
      const ipAllow = ipAllowToPayload(editForm.limits.ipAllow, editBaseline.limits.ipAllow, t);
      if (editChanges.otherLimits) {
        patch.limits = {
          ...editingKey.limits,
          ...limitsFormToPayload(editForm.limits, t),
          ip_allow: ipAllow,
        };
      } else if (ipAllow !== undefined) {
        patch.limits = { ip_allow: ipAllow };
      }
      const saved = await api.updateAPIKey(editingKey.id, patch);

      // 乐观更新列表行，再静默同步
      setData((current) => ({
        ...current,
        keys: current.keys.map((item) => {
          if (item.id !== editingKey.id) return item;
          const nextExpires = patch.expires_in_days
            ? new Date(Date.now() + patch.expires_in_days * 86_400_000).toISOString()
            : patch.expires_at !== undefined ? patch.expires_at : item.expires_at;
          return {
            ...item,
            name: patch.name ?? item.name,
            quota_limit: patch.quota_limit ?? item.quota_limit,
            allowed_group_ids: patch.allowed_group_ids ?? item.allowed_group_ids,
            limits: saved.limits ?? item.limits,
            expires_at: nextExpires,
          };
        }),
      }));

      showToast(t("apiKeys.keyUpdated"));
      setEditingKey(null);
      setEditForm(initialEditForm);
      setEditBaseline(initialEditForm);
      setEditTab("basic");
      void reloadSilently();
    } catch (error) {
      showToast(
        `${t("apiKeys.updateFailed")}: ${getErrorMessage(error)}`,
        "error",
      );
    } finally {
      setSaving(false);
    }
  };

  if (showInitialSkeleton) {
    return <APIKeysSkeleton />;
  }

  const issueKeysCount = statusCounts.expired + statusCounts.quota_exhausted;
  const metricRatio = (count: number) =>
    statusCounts.all > 0 ? Math.round((count / statusCounts.all) * 100) : 0;
  const liveEditingKey = editingKey
    ? keys.find((item) => item.id === editingKey.id) ?? editingKey
    : null;
  const hasActiveFilters =
    statusFilter !== "all" ||
    channelFilter !== "all" ||
    searchQuery.trim().length > 0;

  return (
    <StateShell
      variant="page"
      loading={false}
      error={error && keys.length === 0 ? error : null}
      onRetry={() => void reload()}
      loadingTitle={t("apiKeys.loadingTitle")}
      loadingDescription={t("apiKeys.loadingDesc")}
      errorTitle={t("apiKeys.errorTitle")}
    >
      <div className="api-keys-page space-y-5">
        <PageHeader
          title={t("apiKeys.title")}
          description={t("apiKeys.description")}
          onRefresh={() => void handleRefresh()}
          refreshLabel={
            refreshing ? t("common.loading") : t("common.refresh")
          }
          actionMeta={
            <ValuePill
              tone={keys.length > 0 ? "success" : "warning"}
              dot
              pulse={keys.length > 0}
            >
              {keys.length > 0
                ? t("apiKeys.authEnabledDesc")
                : t("apiKeys.authDisabledDesc")}
            </ValuePill>
          }
          actions={
            <>
              <Button
                variant="outline"
                disabled={!canResetAllQuotas}
                onClick={() => void handleResetAllQuotas()}
                className="max-sm:flex-1"
              >
                {resettingAll ? (
                  <Loader2 className="size-3.5 animate-spin" />
                ) : (
                  <RotateCcw className="size-3.5" />
                )}
                {t("apiKeys.resetAllQuotas")}
              </Button>
              <Button
                disabled={resettingAll}
                onClick={() => setCreateDialogOpen(true)}
                className="max-sm:flex-1"
              >
                <Plus className="size-3.5" />
                {t("apiKeys.createKey")}
              </Button>
            </>
          }
        />

        <div className="ak-view-bar">
          <SegmentedTabs
            size="sm"
            className="w-full sm:w-auto sm:min-w-[420px]"
            tabs={[
              {
                value: "keys",
                label: (
                  <span className="inline-flex items-center gap-1.5">
                    <KeyRound className="size-3.5" />
                    <span>{t("apiKeys.tabKeys")}</span>
                    <span className="rounded-md bg-muted/80 px-1.5 py-px font-mono text-[10px] font-semibold tabular-nums text-muted-foreground">
                      {keys.length}
                    </span>
                  </span>
                ),
              },
              {
                value: "token-usage",
                label: (
                  <span className="inline-flex items-center gap-1.5">
                    <BarChart3 className="size-3.5" />
                    <span>{t("apiKeys.tabTokenUsage")}</span>
                  </span>
                ),
              },
              {
                value: "portals",
                label: (
                  <span className="inline-flex items-center gap-1.5">
                    <LockKeyhole className="size-3.5" />
                    <span>{t("apiKeys.tabPortals")}</span>
                    <span className="rounded-md bg-muted/80 px-1.5 py-px font-mono text-[10px] font-semibold tabular-nums text-muted-foreground">
                      {enabledPortalsCount}/3
                    </span>
                  </span>
                ),
              },
            ]}
            value={activeTab}
            onValueChange={(value) =>
              setActiveTab(value as "keys" | "token-usage" | "portals")
            }
          />
          {activeTab === "keys" ? (
            <div className="flex flex-wrap items-center gap-2">
              {activeConcurrencyTotal > 0 ? (
                <ValuePill tone="primary" dot pulse>
                  <span className="inline-flex items-center gap-1 font-mono tabular-nums">
                    <Activity className="size-3" />
                    {activeConcurrencyTotal}{" "}
                    {t("apiKeys.limits.concurrencySuffix")}
                  </span>
                </ValuePill>
              ) : null}
              <ValuePill tone="neutral">
                <span className="inline-flex items-center gap-1.5 font-mono tabular-nums">
                  {refreshing ? (
                    <Loader2 className="size-3 animate-spin" />
                  ) : null}
                  {t("apiKeys.showingCount", {
                    shown: filteredKeys.length,
                    total: keys.length,
                  })}
                </span>
              </ValuePill>
            </div>
          ) : null}
        </div>

        <div className="space-y-4">
          {activeTab === "keys" && (
            <>
              <div className="ak-metrics">
                <button
                  type="button"
                  className="ak-metric-card"
                  data-tone="primary"
                  data-active={statusFilter === "all"}
                  onClick={() => setStatusFilter("all")}
                >
                  <span className="ak-metric-top">
                    <span className="ak-metric-icon" aria-hidden="true">
                      <KeyRound className="size-4" />
                    </span>
                    <span className="font-mono text-[11px] tabular-nums text-muted-foreground">
                      {statusCounts.all > 0 ? "100%" : "0%"}
                    </span>
                  </span>
                  <div>
                    <div className="ak-metric-value">{statusCounts.all}</div>
                    <div className="ak-metric-label">
                      {t("apiKeys.totalKeys")}
                    </div>
                    <div className="ak-metric-sub">
                      {keys.length > 0
                        ? t("apiKeys.totalKeysDesc")
                        : t("apiKeys.noKeysShort")}
                    </div>
                  </div>
                  <span className="ak-metric-bar" aria-hidden="true">
                    <i
                      style={{ width: statusCounts.all > 0 ? "100%" : "0%" }}
                    />
                  </span>
                </button>

                <button
                  type="button"
                  className="ak-metric-card"
                  data-tone="success"
                  data-active={statusFilter === "active"}
                  onClick={() => setStatusFilter("active")}
                >
                  <span className="ak-metric-top">
                    <span className="ak-metric-icon" aria-hidden="true">
                      <ShieldCheck className="size-4" />
                    </span>
                    <span className="font-mono text-[11px] tabular-nums text-muted-foreground">
                      {metricRatio(statusCounts.active)}%
                    </span>
                  </span>
                  <div>
                    <div className="ak-metric-value">{statusCounts.active}</div>
                    <div className="ak-metric-label">
                      {t("apiKeys.status.active")}
                    </div>
                    <div className="ak-metric-sub">
                      {t("apiKeys.filterActiveDesc")}
                    </div>
                  </div>
                  <span className="ak-metric-bar" aria-hidden="true">
                    <i
                      style={{ width: `${metricRatio(statusCounts.active)}%` }}
                    />
                  </span>
                </button>

                <button
                  type="button"
                  className="ak-metric-card"
                  data-tone="warning"
                  data-active={statusFilter === "expiring_soon"}
                  onClick={() => setStatusFilter("expiring_soon")}
                >
                  <span className="ak-metric-top">
                    <span className="ak-metric-icon" aria-hidden="true">
                      <CalendarClock className="size-4" />
                    </span>
                    <span className="font-mono text-[11px] tabular-nums text-muted-foreground">
                      {metricRatio(statusCounts.expiring_soon)}%
                    </span>
                  </span>
                  <div>
                    <div className="ak-metric-value">
                      {statusCounts.expiring_soon}
                    </div>
                    <div className="ak-metric-label">
                      {t("apiKeys.status.expiring_soon")}
                    </div>
                    <div className="ak-metric-sub">
                      {t("apiKeys.filterExpiringDesc")}
                    </div>
                  </div>
                  <span className="ak-metric-bar" aria-hidden="true">
                    <i
                      style={{
                        width: `${metricRatio(statusCounts.expiring_soon)}%`,
                      }}
                    />
                  </span>
                </button>

                <button
                  type="button"
                  className="ak-metric-card"
                  data-tone="danger"
                  data-active={
                    statusFilter === "expired" ||
                    statusFilter === "quota_exhausted"
                  }
                  onClick={() =>
                    setStatusFilter(
                      statusCounts.quota_exhausted > 0
                        ? "quota_exhausted"
                        : "expired",
                    )
                  }
                >
                  <span className="ak-metric-top">
                    <span className="ak-metric-icon" aria-hidden="true">
                      <XCircle className="size-4" />
                    </span>
                    <span className="font-mono text-[11px] tabular-nums text-muted-foreground">
                      {metricRatio(issueKeysCount)}%
                    </span>
                  </span>
                  <div>
                    <div className="ak-metric-value">{issueKeysCount}</div>
                    <div className="ak-metric-label">
                      {t("apiKeys.filterIssues")}
                    </div>
                    <div className="ak-metric-sub">
                      {t("apiKeys.filterIssuesDesc", {
                        expired: statusCounts.expired,
                        exhausted: statusCounts.quota_exhausted,
                      })}
                    </div>
                  </div>
                  <span className="ak-metric-bar" aria-hidden="true">
                    <i style={{ width: `${metricRatio(issueKeysCount)}%` }} />
                  </span>
                </button>
              </div>

              <div className="ak-toolbar-shell">
                <div className="ak-toolbar">
                  <div className="ak-search">
                    <Search className="pointer-events-none absolute left-3 top-1/2 size-3.5 -translate-y-1/2 text-muted-foreground" />
                    <Input
                      value={searchQuery}
                      onChange={(event: ChangeEvent<HTMLInputElement>) =>
                        setSearchQuery(event.target.value)
                      }
                      placeholder={t("apiKeys.searchPlaceholder")}
                      className="h-9 rounded-xl border-input/80 bg-background/70 pl-9 pr-8 text-xs shadow-none focus-visible:bg-background"
                    />
                    {searchQuery ? (
                      <button
                        type="button"
                        onClick={() => setSearchQuery("")}
                        className="absolute right-2 top-1/2 inline-flex size-5 -translate-y-1/2 items-center justify-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground"
                        aria-label={t("apiKeys.clearFilters")}
                      >
                        <X className="size-3.5" />
                      </button>
                    ) : null}
                  </div>

                  <div className="flex flex-wrap items-center gap-2">
                    <GlideMenu
                      className="ak-status-rail"
                      indicatorClassName="rounded-[9px]"
                      aria-label={t("apiKeys.filter")}
                    >
                      {(
                        [
                          ["all", t("common.all"), statusCounts.all, ""],
                          [
                            "active",
                            t("apiKeys.status.active"),
                            statusCounts.active,
                            "bg-emerald-500",
                          ],
                          [
                            "expiring_soon",
                            t("apiKeys.status.expiring_soon"),
                            statusCounts.expiring_soon,
                            "bg-amber-500",
                          ],
                          [
                            "expired",
                            t("apiKeys.status.expired"),
                            statusCounts.expired,
                            "bg-muted-foreground/60",
                          ],
                          [
                            "quota_exhausted",
                            t("apiKeys.status.quota_exhausted"),
                            statusCounts.quota_exhausted,
                            "bg-rose-500",
                          ],
                          [
                            "disabled",
                            t("apiKeys.status.disabled"),
                            statusCounts.disabled,
                            "bg-amber-500/70",
                          ],
                        ] as const
                      ).map(([key, label, count, dotClass]) => {
                        const active = statusFilter === key;
                        const isDanger =
                          (key === "quota_exhausted" || key === "expired") &&
                          count > 0;
                        return (
                          <button
                            key={key}
                            type="button"
                            role="tab"
                            data-glide-item="true"
                            aria-selected={active}
                            onClick={() => setStatusFilter(key)}
                            className="ak-status-tab"
                          >
                            {dotClass ? (
                              <span
                                className={cn(
                                  "size-1.5 shrink-0 rounded-full",
                                  dotClass,
                                )}
                              />
                            ) : null}
                            <span>{label}</span>
                            <span
                              className={cn(
                                "rounded-md px-1.5 py-px font-mono text-[10px] font-semibold tabular-nums",
                                active
                                  ? isDanger
                                    ? "bg-destructive/15 text-destructive"
                                    : "bg-primary/12 text-primary"
                                  : isDanger
                                    ? "bg-destructive/10 text-destructive"
                                    : "bg-muted/80 text-muted-foreground",
                              )}
                            >
                              {count}
                            </span>
                          </button>
                        );
                      })}
                    </GlideMenu>

                    <div className="flex items-center gap-1.5">
                      <Waypoints className="size-3.5 shrink-0 text-muted-foreground" />
                      <Select
                        className="w-auto shrink-0"
                        triggerClassName="h-9 shrink-0 rounded-xl text-xs font-medium"
                        value={channelFilter}
                        onValueChange={(value) =>
                          setChannelFilter(value as ChannelFilter)
                        }
                        options={channelFilterOptions}
                        compact
                        dropdownFitContent
                      />
                    </div>

                    <div className="flex items-center gap-1.5">
                      <ArrowUpDown className="size-3.5 shrink-0 text-muted-foreground" />
                      <Select
                        className="w-auto shrink-0"
                        triggerClassName="h-9 shrink-0 rounded-xl text-xs font-medium"
                        value={sortMode}
                        onValueChange={(value) =>
                          setSortMode(value as SortMode)
                        }
                        options={sortOptions}
                        compact
                        dropdownFitContent
                      />
                    </div>

                    {hasActiveFilters ? (
                      <Button
                        type="button"
                        variant="ghost"
                        size="sm"
                        onClick={() => {
                          setStatusFilter("all");
                          setChannelFilter("all");
                          setSearchQuery("");
                        }}
                        className="h-9 px-2.5 text-xs text-muted-foreground hover:text-foreground"
                      >
                        <X className="size-3.5" />
                        {t("apiKeys.clearFilters")}
                      </Button>
                    ) : null}
                  </div>
                </div>
              </div>

              <StateShell
                variant="section"
                isEmpty={keys.length === 0}
                emptyTitle={t("apiKeys.noKeys")}
                emptyDescription={t("apiKeys.noKeysDesc")}
                action={
                  <Button onClick={() => setCreateDialogOpen(true)}>
                    <Plus className="size-3.5" />
                    {t("apiKeys.createKey")}
                  </Button>
                }
              >
                {keys.length > 0 && filteredKeys.length === 0 ? (
                  <div className="flex min-h-[220px] flex-col items-center justify-center gap-2 rounded-2xl border border-dashed border-border bg-card/60 px-6 py-10 text-center">
                    <Search className="size-5 text-muted-foreground" />
                    <div className="text-sm font-semibold text-foreground">
                      {t("apiKeys.noFilterResults")}
                    </div>
                    <p className="max-w-sm text-sm text-muted-foreground">
                      {t("apiKeys.noFilterResultsDesc")}
                    </p>
                    <Button
                      variant="outline"
                      size="sm"
                      onClick={() => {
                        setStatusFilter("all");
                        setChannelFilter("all");
                        setSearchQuery("");
                      }}
                    >
                      {t("apiKeys.clearFilters")}
                    </Button>
                  </div>
                ) : (
                  <>
                    {/* Mobile cards */}
                    <div className="grid gap-3 lg:hidden">
                      {filteredKeys.map((keyRow) => {
                        const isVisible = visibleKeys.has(keyRow.id);
                        const isNew = createdKeyId === keyRow.id;
                        const isDisabled =
                          getAPIKeyStatus(keyRow) === "disabled";
                        const isBusy =
                          resettingAll ||
                          deletingIds.has(keyRow.id) ||
                          resettingIds.has(keyRow.id) ||
                          togglingIds.has(keyRow.id);
                        const displayKey = isVisible
                          ? keyRow.raw_key || keyRow.key
                          : keyRow.key;
                        const copyValue = keyRow.raw_key || keyRow.key;
                        const copyToken = `mobile-${keyRow.id}`;
                        const isCopied = copiedToken === copyToken;
                        return (
                          <div
                            key={keyRow.id}
                            data-new={isNew ? "true" : undefined}
                            className={cn(
                              "ak-mobile-card",
                              isBusy && "opacity-70",
                            )}
                          >
                            <div className="flex items-start justify-between gap-2">
                              <div className="min-w-0">
                                <div className="flex flex-wrap items-center gap-1.5">
                                  <button
                                    type="button"
                                    onClick={() => startEditing(keyRow)}
                                    className="truncate text-left text-sm font-semibold text-foreground transition-colors hover:text-primary"
                                  >
                                    {keyRow.name}
                                  </button>
                                  <APIKeyConcurrencyBadge
                                    current={
                                      concurrency?.[String(keyRow.id)] ??
                                      (concurrency ? 0 : undefined)
                                    }
                                    limit={keyRow.limits?.max_concurrency}
                                  />
                                  {isNew ? (
                                    <ValuePill tone="success">
                                      {t("apiKeys.newBadge")}
                                    </ValuePill>
                                  ) : null}
                                  <KeyStatusBadge
                                    status={getAPIKeyStatus(keyRow)}
                                    t={t}
                                  />
                                  <APIKeyChannelBadge
                                    channel={keyRow.limits?.upstream_channel}
                                  />
                                  <APIKeyPromptPolicyChip
                                    binding={promptBindingsByKey.get(keyRow.id)}
                                  />
                                  <APIKeyIPAllowChip count={keyRow.limits?.ip_allow?.length} />
                                  <KeyScopeBudgetChip
                                    items={scopeSummary[String(keyRow.id)]}
                                    t={t}
                                  />
                                  {isBusy ? (
                                    <Loader2 className="size-3.5 animate-spin text-muted-foreground" />
                                  ) : null}
                                </div>
                                <div className="mt-1 text-[11px] text-muted-foreground">
                                  {t("apiKeys.lastUsedLabel")}:{" "}
                                  {formatLastUsed(keyRow, t)}
                                  {" · "}
                                  {formatExpiration(keyRow, t)}
                                </div>
                              </div>
                            </div>

                            <div className="mt-3">
                              <div
                                className="ak-key-capsule w-full"
                                data-revealed={isVisible ? "true" : undefined}
                              >
                                <code
                                  className="min-w-0 flex-1 truncate font-mono text-[12px] tabular-nums text-foreground"
                                  title={displayKey}
                                >
                                  {displayKey}
                                </code>
                                <Button
                                  variant="ghost"
                                  size="icon-xs"
                                  disabled={!keyRow.raw_key}
                                  onClick={() => toggleVisible(keyRow.id)}
                                  title={
                                    isVisible
                                      ? t("apiKeys.hideKey")
                                      : t("apiKeys.showKey")
                                  }
                                  aria-label={
                                    isVisible
                                      ? t("apiKeys.hideKey")
                                      : t("apiKeys.showKey")
                                  }
                                >
                                  {isVisible ? (
                                    <EyeOff className="size-3.5" />
                                  ) : (
                                    <Eye className="size-3.5" />
                                  )}
                                </Button>
                                <Button
                                  variant="ghost"
                                  size="icon-xs"
                                  onClick={() =>
                                    void handleCopy(copyValue, copyToken)
                                  }
                                  title={t("common.copy")}
                                  aria-label={t("common.copy")}
                                >
                                  {isCopied ? (
                                    <Check className="size-3.5 text-emerald-600 dark:text-emerald-400" />
                                  ) : (
                                    <Copy className="size-3.5" />
                                  )}
                                </Button>
                              </div>
                            </div>

                            <div className="mt-3 space-y-2">
                              <div className="flex flex-wrap items-center gap-1.5">
                                <AllowedGroupsDisplay
                                  ids={keyRow.allowed_group_ids ?? []}
                                  groups={groups}
                                  t={t}
                                />
                              </div>
                              <div className="rounded-xl border border-border/70 bg-muted/20 px-2.5 py-2">
                                <div className="flex items-center justify-between gap-2 text-[11px]">
                                  <span className="font-semibold text-muted-foreground">
                                    {t("apiKeys.quotaColumn")}
                                  </span>
                                  <span className="font-medium text-foreground">
                                    {formatQuotaLimit(keyRow, t)}
                                  </span>
                                </div>
                                {keyRow.quota_limit > 0 ? (
                                  <UsageBar
                                    used={keyRow.quota_used}
                                    limit={keyRow.quota_limit}
                                    className="mt-1.5"
                                  />
                                ) : null}
                                {keyRow.window_usage && keyRow.limits ? (
                                  <WindowCostPills
                                    limits={keyRow.limits}
                                    usage={keyRow.window_usage}
                                  />
                                ) : null}
                              </div>
                            </div>

                            <div className="mt-3 flex flex-wrap gap-1.5">
                              <Button
                                variant="outline"
                                size="sm"
                                disabled={isBusy}
                                onClick={() => startEditing(keyRow)}
                                className="min-w-[6rem] flex-1 border-primary/25 bg-primary/5 text-primary hover:bg-primary/10 hover:text-primary dark:border-primary/25 dark:bg-primary/10 dark:hover:bg-primary/15"
                              >
                                <Pencil className="size-3.5" />
                                {t("apiKeys.editKey")}
                              </Button>
                              <Button
                                variant="outline"
                                size="sm"
                                disabled={
                                  resettingAll || resettingIds.has(keyRow.id)
                                }
                                onClick={() => void handleResetQuota(keyRow)}
                                className="min-w-[7rem] flex-1"
                              >
                                {resettingIds.has(keyRow.id) ? (
                                  <Loader2 className="size-3.5 animate-spin" />
                                ) : (
                                  <RotateCcw className="size-3.5" />
                                )}
                                {t("apiKeys.resetQuota")}
                              </Button>
                              {canResetAPIKeyWeeklyQuota(keyRow.limits) ? (
                                <Button
                                  variant="outline"
                                  size="sm"
                                  disabled={isBusy}
                                  onClick={() =>
                                    void handleResetWeeklyQuota(keyRow)
                                  }
                                  title={t("apiKeys.resetWeeklyQuotaTitle")}
                                  className="min-w-[7rem] flex-1"
                                >
                                  <CalendarClock className="size-3.5" />
                                  {t("apiKeys.resetWeeklyQuota")}
                                </Button>
                              ) : null}
                              <Button
                                variant="outline"
                                size="sm"
                                disabled={isBusy}
                                onClick={() => void handleToggleEnabled(keyRow)}
                                className={cn(
                                  "min-w-[6rem] flex-1",
                                  isDisabled
                                    ? "border-emerald-500/25 text-emerald-600 hover:bg-emerald-500/10 hover:text-emerald-600 dark:border-emerald-500/25 dark:text-emerald-400 dark:hover:bg-emerald-500/10 dark:hover:text-emerald-400"
                                    : "border-amber-500/25 text-amber-600 hover:bg-amber-500/10 hover:text-amber-600 dark:border-amber-500/25 dark:text-amber-400 dark:hover:bg-amber-500/10 dark:hover:text-amber-400",
                                )}
                              >
                                {togglingIds.has(keyRow.id) ? (
                                  <Loader2 className="size-3.5 animate-spin" />
                                ) : (
                                  <Power className="size-3.5" />
                                )}
                                {isDisabled
                                  ? t("apiKeys.enable")
                                  : t("apiKeys.disable")}
                              </Button>
                              <Button
                                variant="ghost"
                                size="icon-sm"
                                disabled={isBusy}
                                onClick={() => void handleDeleteKey(keyRow.id)}
                                className="text-destructive hover:bg-destructive/10 hover:text-destructive dark:hover:bg-destructive/10"
                                title={t("common.delete")}
                                aria-label={t("common.delete")}
                              >
                                {deletingIds.has(keyRow.id) ? (
                                  <Loader2 className="size-3.5 animate-spin" />
                                ) : (
                                  <Trash2 className="size-3.5" />
                                )}
                              </Button>
                            </div>
                          </div>
                        );
                      })}
                    </div>

                    {/* Desktop table */}
                    <div className="ak-table-card hidden lg:block">
                      <Table>
                        <TableHeader>
                          <TableRow>
                            <TableHead>{t("common.name")}</TableHead>
                            <TableHead>{t("apiKeys.keyColumn")}</TableHead>
                            <TableHead>{t("apiKeys.allowedGroups")}</TableHead>
                            <TableHead>{t("apiKeys.quotaColumn")}</TableHead>
                            <TableHead>{t("apiKeys.lastUsedColumn")}</TableHead>
                            <TableHead>{t("apiKeys.expiresColumn")}</TableHead>
                            <TableHead className="ak-sticky-actions-head text-right">
                              {t("common.actions")}
                            </TableHead>
                          </TableRow>
                        </TableHeader>
                        <TableBody>
                          {filteredKeys.map((keyRow) => {
                            const isVisible = visibleKeys.has(keyRow.id);
                            const isNew = createdKeyId === keyRow.id;
                            const isDisabled =
                              getAPIKeyStatus(keyRow) === "disabled";
                            const isBusy =
                              resettingAll ||
                              deletingIds.has(keyRow.id) ||
                              resettingIds.has(keyRow.id) ||
                              togglingIds.has(keyRow.id);
                            const displayKey = isVisible
                              ? keyRow.raw_key || keyRow.key
                              : keyRow.key;
                            const copyValue = keyRow.raw_key || keyRow.key;
                            const copyToken = `row-${keyRow.id}`;
                            const isCopied = copiedToken === copyToken;
                            return (
                              <TableRow
                                key={keyRow.id}
                                data-new={isNew ? "true" : undefined}
                                className={cn(
                                  isNew && "bg-[hsl(var(--success-bg))]",
                                  isBusy && "opacity-70",
                                )}
                              >
                                <TableCell className="font-medium text-foreground">
                                  <div className="flex min-w-[180px] max-w-[280px] flex-col gap-1.5">
                                    <div className="flex items-center gap-1.5">
                                      <button
                                        type="button"
                                        onClick={() => startEditing(keyRow)}
                                        className="min-w-0 truncate text-left font-semibold text-foreground transition-colors hover:text-primary"
                                        title={keyRow.name}
                                      >
                                        {keyRow.name}
                                      </button>
                                      <APIKeyConcurrencyBadge
                                        current={
                                          concurrency?.[String(keyRow.id)] ??
                                          (concurrency ? 0 : undefined)
                                        }
                                        limit={keyRow.limits?.max_concurrency}
                                      />
                                      {isNew ? (
                                        <ValuePill tone="success">
                                          {t("apiKeys.newBadge")}
                                        </ValuePill>
                                      ) : null}
                                      {isBusy ? (
                                        <Loader2 className="size-3.5 shrink-0 animate-spin text-muted-foreground" />
                                      ) : null}
                                    </div>
                                    <div className="flex flex-wrap items-center gap-1.5">
                                      <KeyStatusBadge
                                        status={getAPIKeyStatus(keyRow)}
                                        t={t}
                                      />
                                      <APIKeyChannelBadge
                                        channel={
                                          keyRow.limits?.upstream_channel
                                        }
                                      />
                                      <APIKeyPromptPolicyChip
                                        binding={promptBindingsByKey.get(
                                          keyRow.id,
                                        )}
                                      />
                                      <APIKeyIPAllowChip count={keyRow.limits?.ip_allow?.length} />
                                      <KeyScopeBudgetChip
                                        items={scopeSummary[String(keyRow.id)]}
                                        t={t}
                                      />
                                    </div>
                                  </div>
                                </TableCell>
                                <TableCell>
                                  <div
                                    className="ak-key-capsule"
                                    data-revealed={
                                      isVisible ? "true" : undefined
                                    }
                                  >
                                    <code
                                      className="min-w-0 max-w-[260px] truncate font-mono text-[12px] tabular-nums text-foreground"
                                      title={displayKey}
                                    >
                                      {displayKey}
                                    </code>
                                    <Button
                                      variant="ghost"
                                      size="icon-xs"
                                      disabled={!keyRow.raw_key}
                                      onClick={() => toggleVisible(keyRow.id)}
                                      title={
                                        isVisible
                                          ? t("apiKeys.hideKey")
                                          : t("apiKeys.showKey")
                                      }
                                      aria-label={
                                        isVisible
                                          ? t("apiKeys.hideKey")
                                          : t("apiKeys.showKey")
                                      }
                                    >
                                      {isVisible ? (
                                        <EyeOff className="size-3.5" />
                                      ) : (
                                        <Eye className="size-3.5" />
                                      )}
                                    </Button>
                                    <Button
                                      variant="ghost"
                                      size="icon-xs"
                                      onClick={() =>
                                        void handleCopy(copyValue, copyToken)
                                      }
                                      title={t("common.copy")}
                                      aria-label={t("common.copy")}
                                    >
                                      {isCopied ? (
                                        <Check className="size-3.5 text-emerald-600 dark:text-emerald-400" />
                                      ) : (
                                        <Copy className="size-3.5" />
                                      )}
                                    </Button>
                                  </div>
                                </TableCell>
                                <TableCell className="min-w-[140px]">
                                  <AllowedGroupsDisplay
                                    ids={keyRow.allowed_group_ids ?? []}
                                    groups={groups}
                                    t={t}
                                  />
                                </TableCell>
                                <TableCell className="min-w-[175px] text-sm text-muted-foreground">
                                  <div className="space-y-1.5">
                                    <div className="font-medium tabular-nums text-foreground">
                                      {formatQuotaLimit(keyRow, t)}
                                    </div>
                                    {keyRow.quota_limit > 0 ? (
                                      <UsageBar
                                        used={keyRow.quota_used}
                                        limit={keyRow.quota_limit}
                                        className="w-32"
                                        showPercent
                                      />
                                    ) : null}
                                    {keyRow.total_used > 0 ? (
                                      <div className="text-[11px] tabular-nums text-muted-foreground">
                                        {t("apiKeys.totalUsedLabel", {
                                          amount: formatUSD(keyRow.total_used),
                                        })}
                                        {keyRow.reset_count > 0 ? (
                                          <span className="ml-1.5">
                                            (
                                            {t("apiKeys.resetCountLabel", {
                                              count: keyRow.reset_count,
                                            })}
                                            )
                                          </span>
                                        ) : null}
                                      </div>
                                    ) : null}
                                    {keyRow.window_usage && keyRow.limits ? (
                                      <WindowCostPills
                                        limits={keyRow.limits}
                                        usage={keyRow.window_usage}
                                      />
                                    ) : null}
                                  </div>
                                </TableCell>
                                <TableCell className="whitespace-nowrap text-muted-foreground">
                                  <div className="flex flex-col gap-0.5">
                                    <span>{formatLastUsed(keyRow, t)}</span>
                                    <span className="text-[11px] text-muted-foreground/80">
                                      {t("apiKeys.createdLabel")}:{" "}
                                      {formatRelativeTime(keyRow.created_at, {
                                        variant: "compact",
                                      })}
                                    </span>
                                  </div>
                                </TableCell>
                                <TableCell className="text-muted-foreground">
                                  {formatExpiration(keyRow, t)}
                                </TableCell>
                                <TableCell className="ak-sticky-actions-cell">
                                  <div className="flex flex-nowrap items-center justify-end gap-1">
                                    <Button
                                      variant="outline"
                                      size="sm"
                                      disabled={isBusy}
                                      onClick={() => startEditing(keyRow)}
                                      className="whitespace-nowrap border-primary/20 bg-primary/5 text-primary hover:bg-primary/10 hover:text-primary dark:border-primary/25 dark:bg-primary/10 dark:hover:bg-primary/15"
                                      title={t("apiKeys.editKey")}
                                    >
                                      <Pencil className="size-3.5" />
                                      {t("apiKeys.editKey")}
                                    </Button>
                                    <Button
                                      variant="ghost"
                                      size="icon-sm"
                                      disabled={
                                        resettingAll ||
                                        resettingIds.has(keyRow.id)
                                      }
                                      onClick={() =>
                                        void handleResetQuota(keyRow)
                                      }
                                      className="text-muted-foreground hover:text-foreground"
                                      title={t("apiKeys.resetQuota")}
                                      aria-label={t("apiKeys.resetQuota")}
                                    >
                                      {resettingIds.has(keyRow.id) ? (
                                        <Loader2 className="size-3.5 animate-spin" />
                                      ) : (
                                        <RotateCcw className="size-3.5" />
                                      )}
                                    </Button>
                                    {canResetAPIKeyWeeklyQuota(
                                      keyRow.limits,
                                    ) ? (
                                      <Button
                                        variant="ghost"
                                        size="icon-sm"
                                        disabled={isBusy}
                                        onClick={() =>
                                          void handleResetWeeklyQuota(keyRow)
                                        }
                                        className="text-muted-foreground hover:text-foreground"
                                        title={t(
                                          "apiKeys.resetWeeklyQuotaTitle",
                                        )}
                                        aria-label={t(
                                          "apiKeys.resetWeeklyQuota",
                                        )}
                                      >
                                        <CalendarClock className="size-3.5" />
                                      </Button>
                                    ) : null}
                                    <Button
                                      variant="ghost"
                                      size="icon-sm"
                                      disabled={isBusy}
                                      onClick={() =>
                                        void handleToggleEnabled(keyRow)
                                      }
                                      className={
                                        isDisabled
                                          ? "text-emerald-600 hover:bg-emerald-500/10 hover:text-emerald-600 dark:text-emerald-400 dark:hover:bg-emerald-500/10 dark:hover:text-emerald-400"
                                          : "text-amber-600 hover:bg-amber-500/10 hover:text-amber-600 dark:text-amber-400 dark:hover:bg-amber-500/10 dark:hover:text-amber-400"
                                      }
                                      title={
                                        isDisabled
                                          ? t("apiKeys.enable")
                                          : t("apiKeys.disable")
                                      }
                                      aria-label={
                                        isDisabled
                                          ? t("apiKeys.enable")
                                          : t("apiKeys.disable")
                                      }
                                    >
                                      {togglingIds.has(keyRow.id) ? (
                                        <Loader2 className="size-3.5 animate-spin" />
                                      ) : (
                                        <Power className="size-3.5" />
                                      )}
                                    </Button>
                                    <Button
                                      variant="ghost"
                                      size="icon-sm"
                                      disabled={isBusy}
                                      onClick={() =>
                                        void handleDeleteKey(keyRow.id)
                                      }
                                      className="text-destructive hover:bg-destructive/10 hover:text-destructive dark:hover:bg-destructive/10"
                                      title={t("common.delete")}
                                      aria-label={t("common.delete")}
                                    >
                                      {deletingIds.has(keyRow.id) ? (
                                        <Loader2 className="size-3.5 animate-spin" />
                                      ) : (
                                        <Trash2 className="size-3.5" />
                                      )}
                                    </Button>
                                  </div>
                                </TableCell>
                              </TableRow>
                            );
                          })}
                        </TableBody>
                      </Table>
                    </div>
                  </>
                )}
              </StateShell>
            </>
          )}

          {activeTab === "token-usage" && (
            <Card className="ak-table-card gap-0 py-0">
              <CardContent className="p-4 sm:p-5">
                <APIKeyTokenUsagePanel
                  showFullUsageNumbers={
                    data.settings?.show_full_usage_numbers ?? false
                  }
                />
              </CardContent>
            </Card>
          )}

          {activeTab === "portals" && (
            <APIKeyPortalsTab
              keyCount={keys.length}
              enabledPortalsCount={enabledPortalsCount}
              copiedToken={copiedToken}
              onCopy={handleCopy}
              onCreateKey={() => setCreateDialogOpen(true)}
              publicUsagePageEnabled={publicUsagePageEnabled}
              savingPublicUsagePage={savingPublicUsagePage}
              keyUsageUrl={keyUsageUrl}
              onTogglePublicUsagePage={handleTogglePublicUsagePage}
              publicImageStudioPageEnabled={publicImageStudioPageEnabled}
              savingPublicImageStudioPage={savingPublicImageStudioPage}
              imageStudioUrl={imageStudioUrl}
              onTogglePublicImageStudioPage={handleTogglePublicImageStudioPage}
              publicAccountPortalPageEnabled={publicAccountPortalPageEnabled}
              savingPublicAccountPortalPage={savingPublicAccountPortalPage}
              accountPortalUrl={accountPortalUrl}
              onTogglePublicAccountPortalPage={
                handleTogglePublicAccountPortalPage
              }
            />
          )}
        </div>

        <Modal
          show={createDialogOpen}
          title={t("apiKeys.createTitle")}
          onClose={closeCreateDialog}
          contentClassName="sm:max-w-[620px]"
          footer={
            <>
              <Button
                type="button"
                variant="outline"
                onClick={closeCreateDialog}
                disabled={creating}
              >
                {t("common.cancel")}
              </Button>
              <Button
                type="submit"
                form="create-api-key-form"
                disabled={creating}
              >
                <Plus className="size-3.5" />
                {creating ? t("apiKeys.creating") : t("apiKeys.createKey")}
              </Button>
            </>
          }
        >
          <form
            id="create-api-key-form"
            className="space-y-5"
            onSubmit={(event) => void handleCreateKey(event)}
          >
            <div className="flex items-start gap-3 rounded-lg border border-border bg-muted/20 p-3">
              <div className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary">
                <Plus className="size-4" />
              </div>
              <p className="text-sm leading-relaxed text-muted-foreground">
                {t("apiKeys.createDesc")}
              </p>
            </div>

            <div className="grid gap-4 sm:grid-cols-2">
              <FormField label={t("apiKeys.nameLabel")}>
                <Input
                  placeholder={t("apiKeys.keyNamePlaceholder")}
                  value={createForm.name}
                  onChange={(event: ChangeEvent<HTMLInputElement>) =>
                    updateCreateForm({ name: event.target.value })
                  }
                />
              </FormField>
              <FormField label={t("apiKeys.keyLabel")}>
                <Input
                  placeholder={t("apiKeys.keyValuePlaceholder")}
                  value={createForm.key}
                  onChange={(event: ChangeEvent<HTMLInputElement>) =>
                    updateCreateForm({ key: event.target.value })
                  }
                />
              </FormField>
            </div>

            <FormField
              label={t("apiKeys.limits.upstreamChannel")}
              icon={<Waypoints className="size-3.5" />}
              as="div"
            >
              <UpstreamChannelPicker
                value={createForm.limits.upstreamChannel}
                onChange={updateCreateUpstreamChannel}
              />
            </FormField>
            {supportsChatGPTLive(createForm.limits.upstreamChannel) ? (
              <LimitSwitchField
                label={t("apiKeys.limits.allowLive")}
                hint={t("apiKeys.limits.allowLiveHint")}
                checked={createForm.limits.allowLive}
                onCheckedChange={(allowLive) =>
                  updateCreateForm({
                    limits: { ...createForm.limits, allowLive },
                  })
                }
              />
            ) : null}
            <LimitSwitchField
              label={t("apiKeys.limits.externalScheduler")}
              hint={t("apiKeys.limits.externalSchedulerHint")}
              checked={createForm.limits.externalScheduler}
              onCheckedChange={(externalScheduler) =>
                updateCreateForm({
                  limits: { ...createForm.limits, externalScheduler },
                })
              }
            />

            <div className="grid gap-4 sm:grid-cols-2">
              <FormField
                label={t("apiKeys.quotaLimitLabel")}
                icon={<CircleDollarSign className="size-3.5" />}
              >
                <Input
                  type="number"
                  min="0"
                  step="0.000001"
                  inputMode="decimal"
                  placeholder={t("apiKeys.quotaLimitPlaceholder")}
                  value={createForm.quotaLimit}
                  onChange={(event: ChangeEvent<HTMLInputElement>) =>
                    updateCreateForm({ quotaLimit: event.target.value })
                  }
                />
              </FormField>
              <FormField
                label={t("apiKeys.expireModeLabel")}
                icon={<CalendarClock className="size-3.5" />}
              >
                <Select
                  value={createForm.expireMode}
                  onValueChange={(value) =>
                    updateCreateForm({ expireMode: value as ExpireMode })
                  }
                  options={expireOptions}
                  compact
                />
              </FormField>
            </div>

            {createForm.expireMode === "custom" ? (
              <FormField label={t("apiKeys.expiresAtLabel")}>
                <Input
                  type="datetime-local"
                  value={createForm.expiresAt}
                  onChange={(event: ChangeEvent<HTMLInputElement>) =>
                    updateCreateForm({ expiresAt: event.target.value })
                  }
                />
              </FormField>
            ) : null}

            <FormField
              label={t("apiKeys.allowedGroupsLabel")}
              icon={<ShieldCheck className="size-3.5" />}
              as="div"
            >
              <GroupMultiSelect
                groups={createSelectableGroups}
                value={createForm.allowedGroupIds}
                onChange={(allowedGroupIds) =>
                  updateCreateForm({ allowedGroupIds })
                }
                allLabel={t("apiKeys.allowedGroupsAll")}
                placeholder={t("apiKeys.allowedGroupsPlaceholder")}
                emptyLabel={t("accounts.groupsNone")}
              />
              <p className="mt-1.5 text-xs text-muted-foreground">
                {t("apiKeys.allowedGroupsHint")}
              </p>
            </FormField>

            <LimitsEditor
              value={createForm.limits}
              onChange={(limits) => updateCreateForm({ limits })}
              modelOptions={modelOptionsForChannel(
                createForm.limits.upstreamChannel,
              )}
              groups={groups}
              allowedGroupIds={createForm.allowedGroupIds}
            />
          </form>
        </Modal>

        <Sheet
          open={Boolean(liveEditingKey)}
          onOpenChange={(open) => {
            if (!open) void closeEditDialog();
          }}
        >
          <SheetContent
            side="right"
            className="w-[min(calc(100%-1.5rem),740px)] max-w-[min(calc(100%-1.5rem),740px)] sm:w-[min(calc(100%-2rem),740px)] sm:max-w-[min(calc(100%-2rem),740px)]"
          >
            {liveEditingKey ? (
              <>
                <SheetHeader className="space-y-3">
                  <div className="min-w-0">
                    <SheetTitle className="flex flex-wrap items-center gap-2">
                      <span>{t("apiKeys.editTitle")}</span>
                      <KeyStatusBadge
                        status={getAPIKeyStatus(liveEditingKey)}
                        t={t}
                      />
                      <APIKeyChannelBadge
                        channel={liveEditingKey.limits?.upstream_channel}
                      />
                      <APIKeyConcurrencyBadge
                        current={
                          concurrency?.[String(liveEditingKey.id)] ??
                          (concurrency ? 0 : undefined)
                        }
                        limit={liveEditingKey.limits?.max_concurrency}
                      />
                    </SheetTitle>
                    <SheetDescription className="mt-1">
                      {t("apiKeys.editDesc")}
                    </SheetDescription>
                  </div>

                  {/* Sticky Identity & Quick Actions Hero */}
                  <div className="ak-drawer-hero">
                    <div className="min-w-0 flex-1 space-y-1.5">
                      <div className="truncate text-sm font-semibold text-foreground">
                        {liveEditingKey.name}
                      </div>
                      <div className="flex flex-wrap items-center gap-2">
                        <div className="ak-key-capsule max-w-full">
                          <code
                            className="min-w-0 max-w-[220px] truncate font-mono text-[11.5px] tabular-nums text-foreground"
                            title={liveEditingKey.raw_key || liveEditingKey.key}
                          >
                            {liveEditingKey.key}
                          </code>
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon-xs"
                            onClick={() =>
                              void handleCopy(
                                liveEditingKey.raw_key || liveEditingKey.key,
                                `drawer-${liveEditingKey.id}`,
                              )
                            }
                            title={t("common.copy")}
                            aria-label={t("common.copy")}
                          >
                            {copiedToken === `drawer-${liveEditingKey.id}` ? (
                              <Check className="size-3.5 text-emerald-600 dark:text-emerald-400" />
                            ) : (
                              <Copy className="size-3.5" />
                            )}
                          </Button>
                        </div>
                        <span className="text-[11px] tabular-nums text-muted-foreground">
                          {formatQuotaLimit(liveEditingKey, t)}
                        </span>
                      </div>
                    </div>
                    <div className="flex shrink-0 items-center gap-1.5">
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        disabled={
                          resettingAll || resettingIds.has(liveEditingKey.id)
                        }
                        onClick={() => void handleResetQuota(liveEditingKey)}
                        title={t("apiKeys.resetQuota")}
                      >
                        {resettingIds.has(liveEditingKey.id) ? (
                          <Loader2 className="size-3.5 animate-spin" />
                        ) : (
                          <RotateCcw className="size-3.5" />
                        )}
                        <span className="hidden sm:inline">
                          {t("apiKeys.resetQuota")}
                        </span>
                      </Button>
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        disabled={togglingIds.has(liveEditingKey.id)}
                        onClick={() => void handleToggleEnabled(liveEditingKey)}
                        className={
                          getAPIKeyStatus(liveEditingKey) === "disabled"
                            ? "border-emerald-500/25 text-emerald-600 hover:bg-emerald-500/10 hover:text-emerald-600 dark:text-emerald-400"
                            : "border-amber-500/25 text-amber-600 hover:bg-amber-500/10 hover:text-amber-600 dark:text-amber-400"
                        }
                        title={
                          getAPIKeyStatus(liveEditingKey) === "disabled"
                            ? t("apiKeys.enable")
                            : t("apiKeys.disable")
                        }
                      >
                        {togglingIds.has(liveEditingKey.id) ? (
                          <Loader2 className="size-3.5 animate-spin" />
                        ) : (
                          <Power className="size-3.5" />
                        )}
                        <span className="hidden sm:inline">
                          {getAPIKeyStatus(liveEditingKey) === "disabled"
                            ? t("apiKeys.enable")
                            : t("apiKeys.disable")}
                        </span>
                      </Button>
                    </div>
                  </div>
                </SheetHeader>

                <SheetBody>
                  <form
                    id="edit-api-key-form"
                    className="space-y-5"
                    onSubmit={(event) => void handleSaveEdit(event)}
                  >
                    <SegmentedTabs
                      tabs={[
                        { value: "basic", label: t("apiKeys.editTabBasic") },
                        { value: "limits", label: t("apiKeys.editTabLimits") },
                        {
                          value: "permissions",
                          label: t("apiKeys.editTabPermissions"),
                        },
                      ]}
                      value={editTab}
                      onValueChange={(value) =>
                        setEditTab(
                          value as "basic" | "limits" | "permissions",
                        )
                      }
                    />

                    <APIKeyModelRequestUsageCard
                      items={modelRequestUsage}
                      loading={modelRequestUsageLoading}
                      error={modelRequestUsageError}
                    />

                    {/* Keep pending permission saves mounted while switching edit tabs. */}
                    <div hidden={editTab !== "permissions"}>
                      <KeyUsageAccountPermissions
                        key={liveEditingKey.id}
                        keyID={liveEditingKey.id}
                      />
                    </div>

                    {editTab === "basic" ? (
                      <>
                        <div className="grid gap-4 sm:grid-cols-2">
                          <FormField label={t("apiKeys.nameLabel")}>
                            <Input
                              placeholder={t("apiKeys.keyNamePlaceholder")}
                              value={editForm.name}
                              onChange={(
                                event: ChangeEvent<HTMLInputElement>,
                              ) => updateEditForm({ name: event.target.value })}
                              autoFocus
                            />
                          </FormField>
                          <FormField
                            label={t("apiKeys.quotaLimitLabel")}
                            icon={<CircleDollarSign className="size-3.5" />}
                          >
                            <Input
                              type="number"
                              min="0"
                              step="0.000001"
                              inputMode="decimal"
                              placeholder={t("apiKeys.quotaLimitPlaceholder")}
                              value={editForm.quotaLimit}
                              onChange={(
                                event: ChangeEvent<HTMLInputElement>,
                              ) =>
                                updateEditForm({
                                  quotaLimit: event.target.value,
                                })
                              }
                            />
                          </FormField>
                        </div>

                        <FormField
                          label={t("apiKeys.limits.upstreamChannel")}
                          icon={<Waypoints className="size-3.5" />}
                          as="div"
                        >
                          <UpstreamChannelPicker
                            value={editForm.limits.upstreamChannel}
                            onChange={updateEditUpstreamChannel}
                          />
                        </FormField>
                        {supportsChatGPTLive(
                          editForm.limits.upstreamChannel,
                        ) ? (
                          <LimitSwitchField
                            label={t("apiKeys.limits.allowLive")}
                            hint={t("apiKeys.limits.allowLiveHint")}
                            checked={editForm.limits.allowLive}
                            onCheckedChange={(allowLive) =>
                              updateEditForm({
                                limits: { ...editForm.limits, allowLive },
                              })
                            }
                          />
                        ) : null}
                        <LimitSwitchField
                          label={t("apiKeys.limits.externalScheduler")}
                          hint={t("apiKeys.limits.externalSchedulerHint")}
                          checked={editForm.limits.externalScheduler}
                          onCheckedChange={(externalScheduler) =>
                            updateEditForm({
                              limits: {
                                ...editForm.limits,
                                externalScheduler,
                              },
                            })
                          }
                        />

                        <div className="grid gap-4 sm:grid-cols-2">
                          <FormField
                            label={t("apiKeys.expireModeLabel")}
                            icon={<CalendarClock className="size-3.5" />}
                          >
                            <Select
                              value={editForm.expireMode}
                              onValueChange={(value) =>
                                updateEditForm({
                                  expireMode: value as ExpireMode,
                                })
                              }
                              options={expireOptions}
                              compact
                            />
                          </FormField>
                          {editForm.expireMode === "custom" ? (
                            <FormField label={t("apiKeys.expiresAtLabel")}>
                              <Input
                                type="datetime-local"
                                value={editForm.expiresAt}
                                onChange={(
                                  event: ChangeEvent<HTMLInputElement>,
                                ) =>
                                  updateEditForm({
                                    expiresAt: event.target.value,
                                  })
                                }
                              />
                            </FormField>
                          ) : editForm.expireMode === "never" ? (
                            <div className="flex items-center rounded-lg border border-border bg-muted/20 px-3 py-2 text-xs leading-relaxed text-muted-foreground">
                              {t(editChanges.expiration ? "apiKeys.clearExpirationHint" : "apiKeys.expireNever")}
                            </div>
                          ) : (
                            <div className="flex items-center rounded-lg border border-border bg-muted/20 px-3 py-2 text-xs leading-relaxed text-muted-foreground">
                              {t("apiKeys.relativeExpirationHint", {
                                days: editForm.expireMode,
                              })}
                            </div>
                          )}
                        </div>

                        <FormField
                          label={t("apiKeys.allowedGroupsLabel")}
                          icon={<ShieldCheck className="size-3.5" />}
                          as="div"
                        >
                          <GroupMultiSelect
                            groups={editSelectableGroups}
                            value={editForm.allowedGroupIds}
                            onChange={(allowedGroupIds) =>
                              updateEditForm({ allowedGroupIds })
                            }
                            allLabel={t("apiKeys.allowedGroupsAll")}
                            placeholder={t("apiKeys.allowedGroupsPlaceholder")}
                            emptyLabel={t("accounts.groupsNone")}
                          />
                          <p className="mt-1.5 text-xs text-muted-foreground">
                            {t("apiKeys.allowedGroupsHint")}
                          </p>
                        </FormField>

                        <FormField
                          label={t("apiKeys.noAffinityGroupsLabel")}
                          icon={<Waypoints className="size-3.5" />}
                          as="div"
                        >
                          <GroupMultiSelect
                            groups={editSelectableGroups}
                            value={editForm.limits.noAffinityGroupIds}
                            onChange={(noAffinityGroupIds) =>
                              updateEditForm({
                                limits: {
                                  ...editForm.limits,
                                  noAffinityGroupIds,
                                },
                              })
                            }
                            allLabel={t("apiKeys.noAffinityGroupsDisabled")}
                            placeholder={t(
                              "apiKeys.noAffinityGroupsPlaceholder",
                            )}
                            emptyLabel={t("accounts.groupsNone")}
                          />
                          <p className="mt-1.5 text-xs text-muted-foreground">
                            {t("apiKeys.noAffinityGroupsHint")}
                          </p>
                        </FormField>
                      </>
                    ) : editTab === "limits" ? (
                      <LimitsEditor
                        value={editForm.limits}
                        onChange={(limits) => updateEditForm({ limits })}
                        modelOptions={modelOptionsForChannel(
                          editForm.limits.upstreamChannel,
                        )}
                        groups={groups}
                        scopeUsage={scopeUsage}
                        allowedGroupIds={editForm.allowedGroupIds}
                        onResetQuota={resetScopeQuota}
                        expanded
                      />
                    ) : null}
                  </form>
                </SheetBody>

                <SheetFooter className="sm:flex-row sm:items-center sm:justify-between">
                  <div className="flex items-center">
                    {editDirty ? (
                      <ValuePill tone="warning" dot>
                        {t("apiKeys.unsavedChanges")}
                      </ValuePill>
                    ) : null}
                  </div>
                  <div className="flex items-center justify-end gap-2">
                    <Button
                      type="button"
                      variant="outline"
                      onClick={() => void closeEditDialog()}
                      disabled={saving}
                    >
                      {t("common.cancel")}
                    </Button>
                    <Button
                      type="submit"
                      form="edit-api-key-form"
                      disabled={saving || !editForm.name.trim() || !editDirty}
                    >
                      {saving ? (
                        <Loader2 className="size-3.5 animate-spin" />
                      ) : null}
                      {saving ? t("common.saving") : t("common.save")}
                    </Button>
                  </div>
                </SheetFooter>
              </>
            ) : null}
          </SheetContent>
        </Sheet>

        <Modal
          show={Boolean(createdReveal)}
          title={t("apiKeys.createdRevealTitle")}
          onClose={closeCreatedReveal}
          contentClassName="sm:max-w-[560px]"
          footer={
            <>
              <Button
                type="button"
                variant="outline"
                onClick={() => {
                  if (createdReveal) {
                    void handleCopy(createdReveal.key, "created-reveal");
                  }
                }}
              >
                {copiedToken === "created-reveal" ? (
                  <Check className="size-3.5 text-emerald-600 dark:text-emerald-400" />
                ) : (
                  <Copy className="size-3.5" />
                )}
                {copiedToken === "created-reveal"
                  ? t("common.copied")
                  : t("common.copy")}
              </Button>
              <Button
                type="button"
                onClick={closeCreatedReveal}
                disabled={!createdRevealAck}
              >
                <Check className="size-3.5" />
                {t("apiKeys.createdRevealDone")}
              </Button>
            </>
          }
        >
          {createdReveal ? (
            <div className="space-y-4">
              <div className="flex items-start gap-3 rounded-xl border border-[hsl(var(--warning))]/25 bg-[hsl(var(--warning-bg))] p-3">
                <div className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-[hsl(var(--warning))]/15 text-[hsl(var(--warning))]">
                  <ShieldAlert className="size-4" />
                </div>
                <div className="min-w-0">
                  <div className="text-sm font-semibold text-foreground">
                    {t("apiKeys.createdRevealWarnTitle")}
                  </div>
                  <p className="mt-1 text-sm leading-relaxed text-muted-foreground">
                    {t("apiKeys.createdRevealWarnDesc")}
                  </p>
                </div>
              </div>

              <div className="space-y-1.5">
                <div className="text-xs font-semibold text-muted-foreground">
                  {createdReveal.name}
                </div>
                <div className="ak-secret-vault">
                  <code className="min-w-0 flex-1 break-all font-mono text-[13px] leading-relaxed text-foreground">
                    {createdReveal.key}
                  </code>
                  <Button
                    variant="outline"
                    size="icon-sm"
                    onClick={() =>
                      void handleCopy(createdReveal.key, "created-reveal")
                    }
                    title={t("common.copy")}
                    aria-label={t("common.copy")}
                    className="shrink-0"
                  >
                    {copiedToken === "created-reveal" ? (
                      <Check className="size-3.5 text-emerald-600 dark:text-emerald-400" />
                    ) : (
                      <Copy className="size-3.5" />
                    )}
                  </Button>
                </div>
              </div>

              <label className="flex cursor-pointer items-start gap-2.5 rounded-xl border border-border bg-card px-3 py-2.5">
                <input
                  type="checkbox"
                  className="mt-0.5 size-4 rounded border-border accent-primary"
                  checked={createdRevealAck}
                  onChange={(event) =>
                    setCreatedRevealAck(event.target.checked)
                  }
                />
                <span className="text-sm leading-relaxed text-foreground">
                  {t("apiKeys.createdRevealAck")}
                </span>
              </label>
            </div>
          ) : null}
        </Modal>

        {confirmDialog}
      </div>
    </StateShell>
  );
}

type Translator = (key: string, options?: Record<string, unknown>) => string;

function parseQuotaLimit(raw: string, t: Translator): number {
  const quotaLimitText = raw.trim();
  if (!quotaLimitText) return 0;
  const quotaLimit = Number(quotaLimitText);
  if (!Number.isFinite(quotaLimit) || quotaLimit < 0) {
    throw new Error(t("apiKeys.quotaInvalid"));
  }
  return quotaLimit;
}

function buildExpirationPayload(
  form: Pick<CreateKeyFormState, "expireMode" | "expiresAt">,
  t: Translator,
  options: { clearNever?: boolean } = {},
): { expires_in_days?: number; expires_at?: string | null } {
  if (form.expireMode === "never")
    return options.clearNever ? { expires_at: null } : {};
  if (form.expireMode !== "custom") {
    return { expires_in_days: Number(form.expireMode) };
  }
  if (!form.expiresAt) {
    throw new Error(t("apiKeys.expiresAtRequired"));
  }
  const date = new Date(form.expiresAt);
  if (!Number.isFinite(date.getTime())) {
    throw new Error(t("apiKeys.expiresAtInvalid"));
  }
  if (date.getTime() <= Date.now()) {
    throw new Error(t("apiKeys.expiresAtPast"));
  }
  return { expires_at: date.toISOString() };
}

function limitsFromAPIKey(limits: APIKeyLimits | undefined): LimitsFormState {
  if (!limits) return emptyLimitsForm;
  const token5h = formatTokenLimitForForm(limits.token_limit_5h);
  const token7d = formatTokenLimitForForm(limits.token_limit_7d);
  const token30d = formatTokenLimitForForm(limits.token_limit_30d);
  const tokenDaily = formatTokenLimitForForm(limits.token_limit_daily);
  return {
    ipAllow: ipAllowFromAPIKey(limits.ip_allow),
    modelAllow: Array.isArray(limits.model_allow) ? limits.model_allow : [],
    modelDeny: Array.isArray(limits.model_deny) ? limits.model_deny : [],
    planAllow: Array.isArray(limits.plan_allow) ? limits.plan_allow : [],
    noAffinityGroupIds: Array.isArray(limits.no_affinity_group_ids)
      ? limits.no_affinity_group_ids
      : [],
    rpm: limits.rpm && limits.rpm > 0 ? String(limits.rpm) : "",
    rpd: limits.rpd && limits.rpd > 0 ? String(limits.rpd) : "",
    maxConcurrency:
      limits.max_concurrency && limits.max_concurrency > 0
        ? String(limits.max_concurrency)
        : "",
    costLimit5h:
      limits.cost_limit_5h && limits.cost_limit_5h > 0
        ? String(limits.cost_limit_5h)
        : "",
    costLimit7d:
      limits.cost_limit_7d && limits.cost_limit_7d > 0
        ? String(limits.cost_limit_7d)
        : "",
    costLimit30d:
      limits.cost_limit_30d && limits.cost_limit_30d > 0
        ? String(limits.cost_limit_30d)
        : "",
    costLimitDaily:
      limits.cost_limit_daily && limits.cost_limit_daily > 0
        ? String(limits.cost_limit_daily)
        : "",
    tokenLimit5h: token5h.value,
    tokenLimit5hUnit: token5h.unit,
    tokenLimit7d: token7d.value,
    tokenLimit7dUnit: token7d.unit,
    tokenLimit30d: token30d.value,
    tokenLimit30dUnit: token30d.unit,
    tokenLimitDaily: tokenDaily.value,
    tokenLimitDailyUnit: tokenDaily.unit,
    imageGenerationPolicy: resolveImageGenerationPolicy(limits),
    chatCompletionsPolicy: resolveChatCompletionsPolicy(limits),
    allowLive: Boolean(limits.allow_live),
    externalScheduler: Boolean(limits.external_scheduler),
    upstreamChannel:
      limits.upstream_channel === "codex" ||
      limits.upstream_channel === "grok" ||
      limits.upstream_channel === "antigravity"
      || limits.upstream_channel === "claude"
      || limits.upstream_channel === "kiro"
      || limits.upstream_channel === "opencode"
        ? limits.upstream_channel
        : "auto",
    scopeLimits: scopeLimitsFromAPIKey(limits.scope_limits),
    modelRequestLimits: modelRequestLimitsFromAPIKey(limits.model_request_limits),
  };
}

// scopeLimitsFromAPIKey 把后端的 scope 限额数组转成表单行。0 值统一还原成空串,
// 保证「保存后再打开」不会把未配置的项显示成 0。
function scopeLimitsFromAPIKey(
  scopes: APIKeyScopeLimit[] | undefined,
): ScopeLimitFormState[] {
  if (!Array.isArray(scopes)) return [];
  const numToInput = (value?: number) =>
    value && value > 0 ? String(value) : "";
  return scopes.map((scope) => ({
    scopeType: scope.scope_type === "account" ? "account" : "group",
    scopeId: scope.scope_id > 0 ? String(scope.scope_id) : "",
    onExhausted: scope.on_exhausted === "reject" ? "reject" : "skip",
    cost5h: numToInput(scope.cost_5h),
    cost1d: numToInput(scope.cost_1d),
    cost7d: numToInput(scope.cost_7d),
    cost30d: numToInput(scope.cost_30d),
    token5h: numToInput(scope.token_5h),
    token1d: numToInput(scope.token_1d),
    token7d: numToInput(scope.token_7d),
    token30d: numToInput(scope.token_30d),
    requests1d: numToInput(scope.requests_1d),
    maxConcurrency: numToInput(scope.max_concurrency),
    quotaCost: numToInput(scope.quota_cost),
    quotaTokens: numToInput(scope.quota_tokens),
    quotaRequests: numToInput(scope.quota_requests),
  }));
}

// scopeLimitRowHasLimit 判断一行是否配了至少一个上限。没配上限的行不会被提交,
// 后端也会丢弃(避免白白多跑一次窗口聚合查询)。
function scopeLimitRowHasLimit(row: ScopeLimitFormState): boolean {
  return [
    row.cost5h,
    row.cost1d,
    row.cost7d,
    row.cost30d,
    row.token5h,
    row.token1d,
    row.token7d,
    row.token30d,
    row.requests1d,
    row.maxConcurrency,
    row.quotaCost,
    row.quotaTokens,
    row.quotaRequests,
  ].some((value) => Number(value.trim()) > 0);
}

// UpstreamChannelPicker 是创建/编辑 Key 时的上游渠道选择。
// 渠道决定 Key 的调度账号池，作为一级表单字段展示（不藏在高级限制里）。
function UpstreamChannelPicker({
  value,
  onChange,
}: {
  value: UpstreamChannel;
  onChange: (next: UpstreamChannel) => void;
}) {
  const { t } = useTranslation();
  const { isChannelVisible } = useVisibleChannels();
  const allOptions: Array<{
    key: UpstreamChannel;
    label: string;
    icon: ReactNode;
  }> = [
    {
      key: "auto",
      label: t("apiKeys.limits.upstreamChannelAutoTab"),
      icon: <Waypoints className="size-4 shrink-0" />,
    },
    {
      key: "codex",
      label: t("apiKeys.limits.upstreamChannelCodex"),
      icon: <ChannelLogo channel="codex" size={18} />,
    },
    {
      key: "grok",
      label: t("apiKeys.limits.upstreamChannelGrok"),
      icon: <ChannelLogo channel="grok" size={18} />,
    },
    {
      key: "antigravity",
      label: t("apiKeys.limits.upstreamChannelAntigravity"),
      icon: <ChannelLogo channel="antigravity" size={18} />,
    },
    {
      key: "claude",
      label: t("apiKeys.limits.upstreamChannelClaude"),
      icon: <ChannelLogo channel="claude" size={18} />,
    },
    {
      key: "kiro",
      label: t("apiKeys.limits.upstreamChannelKiro"),
      icon: <ChannelLogo channel="kiro" size={18} />,
    },
    {
      key: "opencode",
      label: t("apiKeys.limits.upstreamChannelOpenCode", { defaultValue: "OpenCode" }),
      icon: <ChannelLogo channel="opencode" size={18} />,
    },
  ];
  const options = allOptions.filter(
    (option) =>
      option.key === "auto" ||
      option.key === value ||
      isChannelVisible(option.key),
  );
  return (
    <div>
      <div className="ak-channel-picker">
        {options.map(({ key, label, icon }) => (
          <button
            key={key}
            type="button"
            onClick={() => onChange(key)}
            aria-pressed={value === key}
            className="ak-channel-btn"
          >
            {icon}
            <span className="truncate">{label}</span>
          </button>
        ))}
      </div>
      <p className="mt-1.5 text-xs text-muted-foreground">
        {t(`apiKeys.limits.upstreamChannelHint.${value}`, {
          defaultValue: t("apiKeys.limits.upstreamChannelHint.auto"),
        })}
      </p>
    </div>
  );
}

function applyUpstreamChannel(
  limits: LimitsFormState,
  upstreamChannel: UpstreamChannel,
): LimitsFormState {
  return {
    ...limits,
    upstreamChannel,
    planAllow: prunePlanAllow(limits.planAllow, upstreamChannel),
  };
}

function LimitSwitchField({
  label,
  hint,
  checked,
  onCheckedChange,
}: {
  label: string;
  hint: string;
  checked: boolean;
  onCheckedChange: (checked: boolean) => void;
}) {
  return (
    <div className="space-y-1.5 rounded-md border border-border/60 px-3 py-2">
      <div className="flex items-center justify-between gap-3">
        <label className="text-xs font-medium text-foreground">{label}</label>
        <Switch checked={checked} onCheckedChange={onCheckedChange} />
      </div>
      <p className="text-[10px] text-muted-foreground">{hint}</p>
    </div>
  );
}

// resolveImageGenerationPolicy 统一新旧两种后端配置：显式 image_generation_policy 优先，
// 未设时旧的 disable_image_generation=true 视为 block，其余为 allow。
function resolveImageGenerationPolicy(
  limits: APIKeyLimits,
): ImageGenerationPolicy {
  switch (limits.image_generation_policy) {
    case "strip":
      return "strip";
    case "block":
      return "block";
    case "allow":
      return "allow";
  }
  return limits.disable_image_generation === true ? "block" : "allow";
}

function resolveChatCompletionsPolicy(
  limits: APIKeyLimits,
): ChatCompletionsPolicy {
  switch (limits.chat_completions_policy) {
    case "allow":
      return "allow";
    case "block":
      return "block";
  }
  return "inherit";
}

function formatTokenLimitForForm(value?: number): {
  value: string;
  unit: TokenLimitUnit;
} {
  if (!value || value <= 0 || !Number.isFinite(value)) {
    return { value: "", unit: "token" };
  }
  const integerValue = Math.trunc(value);
  const unit =
    TOKEN_LIMIT_UNIT_ORDER.find(
      (candidate) => integerValue % TOKEN_LIMIT_UNIT_MULTIPLIERS[candidate] === 0,
    ) ?? "token";
  return {
    value: String(integerValue / TOKEN_LIMIT_UNIT_MULTIPLIERS[unit]),
    unit,
  };
}

function parseTokenLimit(value: string, unit: TokenLimitUnit): number {
  const trimmed = value.trim();
  if (!trimmed) return 0;
  const amount = Number(trimmed);
  if (!Number.isFinite(amount) || amount <= 0) return 0;
  const tokens = amount * TOKEN_LIMIT_UNIT_MULTIPLIERS[unit];
  return Number.isInteger(tokens) && tokens > 0 ? tokens : 0;
}

// limitsFormToPayload 把表单值转为后端期望的 APIKeyLimits。
// 空字符串或 0 在后端被视为 "未配置";所以不一一过滤,直接把全部字段都发出去。
// (sanitizeAPIKeyLimits 在后端会把负值与空白清理掉)
function limitsFormToPayload(form: LimitsFormState, t: Translator): APIKeyLimits {
  const num = (s: string) => {
    const n = Number(s.trim());
    return Number.isFinite(n) && n > 0 ? n : 0;
  };
  const intNum = (s: string) => {
    const n = Number(s.trim());
    return Number.isInteger(n) && n > 0 ? n : 0;
  };
  return {
    model_allow: form.modelAllow.map((m) => m.trim()).filter(Boolean),
    model_deny: form.modelDeny.map((m) => m.trim()).filter(Boolean),
    plan_allow: prunePlanAllow(
      form.planAllow.map((p) => p.trim()).filter(Boolean),
      form.upstreamChannel,
    ),
    no_affinity_group_ids: form.noAffinityGroupIds,
    rpm: intNum(form.rpm),
    rpd: intNum(form.rpd),
    max_concurrency: intNum(form.maxConcurrency),
    cost_limit_5h: num(form.costLimit5h),
    cost_limit_7d: num(form.costLimit7d),
    cost_limit_30d: num(form.costLimit30d),
    cost_limit_daily: num(form.costLimitDaily),
    token_limit_5h: parseTokenLimit(form.tokenLimit5h, form.tokenLimit5hUnit),
    token_limit_7d: parseTokenLimit(form.tokenLimit7d, form.tokenLimit7dUnit),
    token_limit_30d: parseTokenLimit(form.tokenLimit30d, form.tokenLimit30dUnit),
    token_limit_daily: parseTokenLimit(form.tokenLimitDaily, form.tokenLimitDailyUnit),
    image_generation_policy:
      form.imageGenerationPolicy === "allow"
        ? undefined
        : form.imageGenerationPolicy,
    // 兼容旧字段：block 时同步置位，其余留空由后端按 policy 归一。
    disable_image_generation:
      form.imageGenerationPolicy === "block" || undefined,
    chat_completions_policy:
      form.chatCompletionsPolicy === "inherit"
        ? undefined
        : form.chatCompletionsPolicy,
    allow_live: supportsChatGPTLive(form.upstreamChannel) && form.allowLive,
    external_scheduler: form.externalScheduler || undefined,
    upstream_channel:
      form.upstreamChannel === "auto" ? undefined : form.upstreamChannel,
    model_request_limits: modelRequestLimitsToPayload(form.modelRequestLimits, t),
    scope_limits: form.scopeLimits
      .filter((row) => Number(row.scopeId.trim()) > 0)
      .filter(scopeLimitRowHasLimit)
      .map((row) => ({
        scope_type: row.scopeType,
        scope_id: Number(row.scopeId.trim()),
        on_exhausted: row.onExhausted,
        cost_5h: num(row.cost5h),
        cost_1d: num(row.cost1d),
        cost_7d: num(row.cost7d),
        cost_30d: num(row.cost30d),
        token_5h: intNum(row.token5h),
        token_1d: intNum(row.token1d),
        token_7d: intNum(row.token7d),
        token_30d: intNum(row.token30d),
        requests_1d: intNum(row.requests1d),
        max_concurrency: intNum(row.maxConcurrency),
        quota_cost: num(row.quotaCost),
        quota_tokens: intNum(row.quotaTokens),
        quota_requests: intNum(row.quotaRequests),
      })),
  };
}

function toDateTimeLocalValue(value?: string | null) {
  if (!value) return "";
  const date = new Date(value);
  if (!Number.isFinite(date.getTime())) return "";
  const local = new Date(date.getTime() - date.getTimezoneOffset() * 60000);
  return local.toISOString().slice(0, 16);
}

function getAPIKeyStatus(keyRow: APIKeyRow): APIKeyStatus {
  if (keyRow.enabled === false || keyRow.status === "disabled") {
    return "disabled";
  }
  if (keyRow.status === "expired" || keyRow.status === "quota_exhausted") {
    return keyRow.status;
  }
  if (
    keyRow.expires_at &&
    new Date(keyRow.expires_at).getTime() <= Date.now()
  ) {
    return "expired";
  }
  if (keyRow.quota_limit > 0 && keyRow.quota_used >= keyRow.quota_limit) {
    return "quota_exhausted";
  }
  return "active";
}

function resetAPIKeyQuotaUsage(keyRow: APIKeyRow): APIKeyRow {
  return {
    ...keyRow,
    quota_used: 0,
    window_usage: keyRow.window_usage
      ? {
          ...keyRow.window_usage,
          cost_5h: 0,
          cost_7d: 0,
        }
      : keyRow.window_usage,
  };
}

function usageToneClass(pct: number) {
  if (pct >= 90) return "bg-rose-500 shadow-2xs";
  if (pct >= 70) return "bg-amber-500 shadow-2xs";
  return "bg-emerald-500 shadow-2xs";
}

function UsageBar({
  used,
  limit,
  className,
  showPercent = false,
}: {
  used: number;
  limit: number;
  className?: string;
  showPercent?: boolean;
}) {
  const { t } = useTranslation();
  if (!limit || limit <= 0) return null;
  const pct = Math.min(100, Math.max(0, (used / limit) * 100));
  return (
    <div className={cn("space-y-1.5", className)}>
      <div className="h-2 w-full overflow-hidden rounded-full bg-muted/80 shadow-inner">
        <div
          className={cn("h-full rounded-full transition-all duration-300", usageToneClass(pct))}
          style={{ width: `${pct}%` }}
        />
      </div>
      {showPercent ? (
        <div className="flex items-center justify-between text-[10px] font-semibold tabular-nums text-muted-foreground">
          <span>{t("apiKeys.quotaUsageRatio")}</span>
          <span className={cn(pct >= 90 ? "text-rose-500 font-bold" : pct >= 70 ? "text-amber-500 font-bold" : "text-emerald-600 dark:text-emerald-400 font-bold")}>
            {pct.toFixed(0)}%
          </span>
        </div>
      ) : null}
    </div>
  );
}

function KeyStatusBadge({
  status,
  t,
}: {
  status: APIKeyStatus;
  t: Translator;
}) {
  const config = {
    active: {
      dot: "bg-emerald-500 animate-pulse",
      className:
        "border-emerald-500/20 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300",
    },
    expired: {
      dot: "bg-muted-foreground",
      className: "border-transparent bg-muted text-muted-foreground",
    },
    quota_exhausted: {
      dot: "bg-rose-500 animate-pulse",
      className: "border-rose-500/20 bg-rose-500/10 text-rose-600 dark:text-rose-400",
    },
    disabled: {
      dot: "bg-amber-500",
      className:
        "border-amber-500/20 bg-amber-500/10 text-amber-700 dark:text-amber-300",
    },
  }[status];

  return (
    <Badge
      variant="outline"
      className={cn("gap-1.5 px-2 py-0.5 text-[11px] font-semibold rounded-full shadow-2xs", config.className)}
    >
      <span className={cn("size-1.5 rounded-full", config.dot)} />
      {t(`apiKeys.status.${status}`)}
    </Badge>
  );
}

function formatQuotaLimit(keyRow: APIKeyRow, t: Translator) {
  if (!keyRow.quota_limit || keyRow.quota_limit <= 0) {
    return t("apiKeys.unlimited");
  }
  return t("apiKeys.quotaUsedOfLimit", {
    used: formatUSD(keyRow.quota_used),
    limit: formatUSD(keyRow.quota_limit),
  });
}

function formatExpiration(keyRow: APIKeyRow, t: Translator) {
  if (!keyRow.expires_at) {
    return t("apiKeys.neverExpires");
  }
  return formatBeijingTime(keyRow.expires_at);
}

function formatLastUsed(keyRow: APIKeyRow, t: Translator) {
  if (!keyRow.last_used_at) {
    return t("apiKeys.neverUsed");
  }
  return formatRelativeTime(keyRow.last_used_at, { variant: "compact" });
}

function formatUSD(value: number) {
  if (!Number.isFinite(value)) return "$0";
  if (value >= 1) return `$${value.toFixed(2)}`;
  if (value >= 0.01) return `$${value.toFixed(4)}`;
  return `$${value.toFixed(6)}`;
}

function AllowedGroupsDisplay({
  ids,
  groups,
  t,
}: {
  ids: number[];
  groups: AccountGroup[];
  t: Translator;
}) {
  const selected = resolveGroups(ids, groups);
  if (ids.length === 0) {
    return <Badge variant="secondary">{t("apiKeys.allowedGroupsAll")}</Badge>;
  }
  if (selected.length === 0) {
    return (
      <Badge variant="destructive">{t("apiKeys.allowedGroupsMissing")}</Badge>
    );
  }
  return (
    <div className="flex flex-wrap gap-1">
      {selected.slice(0, 2).map((group) => (
        <span
          key={group.id}
          className="inline-flex items-center rounded-md bg-primary/10 px-1.5 py-0.5 text-[11px] font-semibold text-primary"
        >
          {group.name}
        </span>
      ))}
      {selected.length > 2 ? (
        <span className="inline-flex items-center rounded-md bg-muted px-1.5 py-0.5 text-[11px] font-semibold text-muted-foreground">
          +{selected.length - 2}
        </span>
      ) : null}
    </div>
  );
}

function resolveGroups(ids: number[], groups: AccountGroup[]): AccountGroup[] {
  const byID = new Map(groups.map((group) => [group.id, group]));
  return ids.map((id) => byID.get(id)).filter(Boolean) as AccountGroup[];
}

function GroupMultiSelect({
  groups,
  value,
  onChange,
  allLabel,
  placeholder,
  emptyLabel,
}: {
  groups: AccountGroup[];
  value: number[];
  onChange: (value: number[]) => void;
  allLabel: string;
  placeholder: string;
  emptyLabel: string;
}) {
  const selected = resolveGroups(value, groups);
  const summary =
    value.length === 0
      ? allLabel
      : selected.length > 0
        ? selected.map((group) => group.name).join(", ")
        : placeholder;

  return (
    <div className="rounded-lg border border-border bg-background p-2">
      <div className="mb-2 truncate text-sm font-medium text-foreground">
        {summary}
      </div>
      {groups.length === 0 ? (
        <div className="rounded-md bg-muted/50 px-2 py-2 text-sm text-muted-foreground">
          {emptyLabel}
        </div>
      ) : (
        <div className="flex flex-wrap gap-1.5">
          <button
            type="button"
            onClick={() => onChange([])}
            className={`rounded-md border px-2.5 py-1 text-xs font-semibold transition-colors ${
              value.length === 0
                ? "border-primary bg-primary text-primary-foreground"
                : "border-border bg-muted/30 text-muted-foreground hover:text-foreground"
            }`}
          >
            {allLabel}
          </button>
          {groups.map((group) => {
            const active = value.includes(group.id);
            return (
              <button
                key={group.id}
                type="button"
                onClick={() =>
                  onChange(
                    active
                      ? value.filter((id) => id !== group.id)
                      : [...value, group.id],
                  )
                }
                className={`rounded-md border px-2.5 py-1 text-xs font-semibold transition-colors ${
                  active
                    ? "border-primary bg-primary/10 text-primary"
                    : "border-border bg-muted/30 text-muted-foreground hover:text-foreground"
                }`}
              >
                {group.name}
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
}

// LimitsEditor 渲染 API Key 的"高级限制"配置:模型策略 / 限流 / 成本 / Token 分区卡片。
// 默认折叠,有任一字段非默认时展开。
function LimitsEditor({
  value,
  onChange,
  modelOptions,
  groups,
  scopeUsage,
  allowedGroupIds,
  onResetQuota,
  expanded,
}: {
  value: LimitsFormState;
  onChange: (next: LimitsFormState) => void;
  modelOptions: string[];
  groups: AccountGroup[];
  scopeUsage?: APIKeyScopeUsageItem[];
  allowedGroupIds: number[];
  onResetQuota?: (
    scopeType: "group" | "account",
    scopeId: number,
  ) => void | Promise<void>;
  expanded?: boolean;
}) {
  const { t } = useTranslation();
  const hasAny =
    value.ipAllow.trim() !== "" ||
    value.modelAllow.length > 0 ||
    value.modelDeny.length > 0 ||
    value.planAllow.length > 0 ||
    value.rpm !== "" ||
    value.rpd !== "" ||
    value.maxConcurrency !== "" ||
    value.costLimit5h !== "" ||
    value.costLimit7d !== "" ||
    value.costLimit30d !== "" ||
    value.costLimitDaily !== "" ||
    value.tokenLimit5h !== "" ||
    value.tokenLimit7d !== "" ||
    value.tokenLimit30d !== "" ||
    value.tokenLimitDaily !== "" ||
    value.scopeLimits.length > 0 ||
    value.modelRequestLimits.length > 0 ||
    value.imageGenerationPolicy !== "allow" ||
    value.chatCompletionsPolicy !== "inherit";
  const [open, setOpen] = useState(hasAny || !!expanded);
  const tokenUnitOptions = useMemo(
    () =>
      (["token", "k", "m", "b"] as TokenLimitUnit[]).map((unit) => ({
        label: t(`apiKeys.limits.tokenUnits.${unit}`),
        triggerLabel: t(`apiKeys.limits.tokenUnitShort.${unit}`),
        value: unit,
      })),
    [t],
  );

  const patch = (next: Partial<LimitsFormState>) =>
    onChange({ ...value, ...next });

  const limitsContent = (
    <div
      className={cn(
        "space-y-3",
        expanded ? "" : "border-t border-border p-3",
      )}
    >
      <p className="text-[11px] leading-relaxed text-muted-foreground">
        {t("apiKeys.limits.desc")}
      </p>

      <LimitSection
        icon={<Network className="size-3.5" />}
        title={t("apiKeys.limits.ipAllow")}
        description={t("apiKeys.limits.ipAllowHint", { max: MAX_IP_ALLOW_RULES })}
      >
        <textarea
          aria-label={t("apiKeys.limits.ipAllow")}
          value={value.ipAllow}
          onChange={(event) => patch({ ipAllow: event.target.value })}
          rows={3}
          spellCheck={false}
          autoCapitalize="none"
          autoComplete="off"
          placeholder={"192.0.2.10\n198.51.100.0/24\n2001:db8::/48"}
          className="block w-full resize-y rounded-md border border-input bg-background px-3 py-2 font-mono text-xs leading-relaxed text-foreground outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/30"
        />
        <p className="text-[11px] leading-relaxed text-muted-foreground [overflow-wrap:anywhere]">
          {t("apiKeys.limits.ipAllowProxyHint")}
        </p>
      </LimitSection>

      <LimitSection
        icon={<SlidersHorizontal className="size-3.5" />}
        title={t("apiKeys.limits.sectionModels")}
        description={t("apiKeys.limits.sectionModelsDesc")}
      >
        <div className="space-y-3">
          <div className="space-y-1.5">
            <label className="text-xs font-medium text-foreground">
              {t("apiKeys.limits.modelAllow")}
            </label>
            <ChipInput
              value={value.modelAllow}
              onChange={(modelAllow) => patch({ modelAllow })}
              options={modelOptions}
              placeholder={t("apiKeys.limits.modelAllowPlaceholder")}
            />
            <p className="text-[10px] text-muted-foreground">
              {t("apiKeys.limits.modelAllowHint")}
            </p>
          </div>
          <div className="space-y-1.5">
            <label className="text-xs font-medium text-foreground">
              {t("apiKeys.limits.modelDeny")}
            </label>
            <ChipInput
              value={value.modelDeny}
              onChange={(modelDeny) => patch({ modelDeny })}
              options={modelOptions}
              placeholder={t("apiKeys.limits.modelDenyPlaceholder")}
            />
            <p className="text-[10px] text-muted-foreground">
              {t("apiKeys.limits.modelDenyHint")}
            </p>
          </div>
          <div className="space-y-1.5">
            <label className="text-xs font-medium text-foreground">
              {t("apiKeys.limits.planAllow")}
            </label>
            <PlanMultiSelect
              value={value.planAllow}
              onChange={(planAllow) => patch({ planAllow })}
              options={planOptionsForChannel(value.upstreamChannel)}
              allLabel={t("apiKeys.limits.planAllowAll")}
            />
            <p className="text-[10px] text-muted-foreground">
              {t("apiKeys.limits.planAllowHint")}
            </p>
          </div>
          <div className="space-y-1.5 rounded-md border border-border/60 px-3 py-2">
            <label className="text-xs font-medium text-foreground">
              {t("apiKeys.limits.imageGenerationPolicy")}
            </label>
            <Select
              value={value.imageGenerationPolicy}
              onValueChange={(policy) =>
                patch({
                  imageGenerationPolicy: policy as ImageGenerationPolicy,
                })
              }
              options={[
                {
                  label: t("apiKeys.limits.imageGenerationPolicyAllow"),
                  value: "allow",
                },
                {
                  label: t("apiKeys.limits.imageGenerationPolicyStrip"),
                  value: "strip",
                },
                {
                  label: t("apiKeys.limits.imageGenerationPolicyBlock"),
                  value: "block",
                },
              ]}
            />
            <p className="text-[10px] text-muted-foreground">
              {t(
                `apiKeys.limits.imageGenerationPolicyHint.${value.imageGenerationPolicy}`,
              )}
            </p>
          </div>
          <div className="space-y-1.5 rounded-md border border-border/60 px-3 py-2">
            <label className="text-xs font-medium text-foreground">
              {t("apiKeys.limits.chatCompletionsPolicy")}
            </label>
            <Select
              value={value.chatCompletionsPolicy}
              onValueChange={(policy) =>
                patch({
                  chatCompletionsPolicy: policy as ChatCompletionsPolicy,
                })
              }
              options={[
                {
                  label: t("apiKeys.limits.chatCompletionsPolicyInherit"),
                  value: "inherit",
                },
                {
                  label: t("apiKeys.limits.chatCompletionsPolicyAllow"),
                  value: "allow",
                },
                {
                  label: t("apiKeys.limits.chatCompletionsPolicyBlock"),
                  value: "block",
                },
              ]}
            />
            <p className="text-[10px] text-muted-foreground">
              {t(
                `apiKeys.limits.chatCompletionsPolicyHint.${value.chatCompletionsPolicy}`,
              )}
            </p>
          </div>
        </div>
      </LimitSection>

      <LimitSection
        icon={<Gauge className="size-3.5" />}
        title={t("apiKeys.limits.sectionRate")}
        description={t("apiKeys.limits.sectionRateDesc")}
      >
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
          <LimitNumberField
            label={t("apiKeys.limits.rpm")}
            value={value.rpm}
            onChange={(rpm) => patch({ rpm })}
            suffix={t("apiKeys.limits.rpmSuffix")}
          />
          <LimitNumberField
            label={t("apiKeys.limits.rpd")}
            value={value.rpd}
            onChange={(rpd) => patch({ rpd })}
            suffix={t("apiKeys.limits.rpdSuffix")}
          />
          <LimitNumberField
            label={t("apiKeys.limits.maxConcurrency")}
            value={value.maxConcurrency}
            onChange={(maxConcurrency) => patch({ maxConcurrency })}
            suffix={t("apiKeys.limits.concurrencySuffix")}
          />
        </div>
      </LimitSection>

      <LimitSection
        icon={<CalendarClock className="size-3.5" />}
        title={t("modelRequests.title")}
        description={t("modelRequests.description")}
      >
        <APIKeyModelRequestLimitsEditor
          value={value.modelRequestLimits}
          onChange={(modelRequestLimits) => patch({ modelRequestLimits })}
        />
      </LimitSection>

      <LimitSection
        icon={<CircleDollarSign className="size-3.5" />}
        title={t("apiKeys.limits.sectionCost")}
        description={t("apiKeys.limits.sectionCostDesc")}
      >
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <LimitNumberField
            label={t("apiKeys.limits.cost5h")}
            value={value.costLimit5h}
            onChange={(costLimit5h) => patch({ costLimit5h })}
            suffix="$"
            step="0.01"
          />
          <LimitNumberField
            label={t("apiKeys.limits.cost7d")}
            value={value.costLimit7d}
            onChange={(costLimit7d) => patch({ costLimit7d })}
            suffix="$"
            step="0.01"
          />
          <LimitNumberField
            label={t("apiKeys.limits.cost30d")}
            value={value.costLimit30d}
            onChange={(costLimit30d) => patch({ costLimit30d })}
            suffix="$"
            step="0.01"
          />
          <LimitNumberField
            label={t("apiKeys.limits.costDaily")}
            value={value.costLimitDaily}
            onChange={(costLimitDaily) => patch({ costLimitDaily })}
            suffix="$"
            step="0.01"
          />
        </div>
        <p className="text-[11px] leading-relaxed text-muted-foreground">
          {t("apiKeys.limits.dailyHint")}
        </p>
      </LimitSection>

      <LimitSection
        icon={<KeyRound className="size-3.5" />}
        title={t("apiKeys.limits.sectionTokens")}
        description={t("apiKeys.limits.sectionTokensDesc")}
      >
        <div className="grid grid-cols-1 gap-3">
          <TokenLimitField
            label={t("apiKeys.limits.tokens5h")}
            value={value.tokenLimit5h}
            unit={value.tokenLimit5hUnit}
            unitOptions={tokenUnitOptions}
            onValueChange={(tokenLimit5h) => patch({ tokenLimit5h })}
            onUnitChange={(tokenLimit5hUnit) => patch({ tokenLimit5hUnit })}
          />
          <TokenLimitField
            label={t("apiKeys.limits.tokens7d")}
            value={value.tokenLimit7d}
            unit={value.tokenLimit7dUnit}
            unitOptions={tokenUnitOptions}
            onValueChange={(tokenLimit7d) => patch({ tokenLimit7d })}
            onUnitChange={(tokenLimit7dUnit) => patch({ tokenLimit7dUnit })}
          />
          <TokenLimitField
            label={t("apiKeys.limits.tokens30d")}
            value={value.tokenLimit30d}
            unit={value.tokenLimit30dUnit}
            unitOptions={tokenUnitOptions}
            onValueChange={(tokenLimit30d) => patch({ tokenLimit30d })}
            onUnitChange={(tokenLimit30dUnit) => patch({ tokenLimit30dUnit })}
          />
          <TokenLimitField
            label={t("apiKeys.limits.tokensDaily")}
            value={value.tokenLimitDaily}
            unit={value.tokenLimitDailyUnit}
            unitOptions={tokenUnitOptions}
            onValueChange={(tokenLimitDaily) => patch({ tokenLimitDaily })}
            onUnitChange={(tokenLimitDailyUnit) => patch({ tokenLimitDailyUnit })}
          />
        </div>
      </LimitSection>

      <LimitSection
        icon={<ShieldCheck className="size-3.5" />}
        title={t("apiKeys.limits.sectionScope")}
        description={t("apiKeys.limits.sectionScopeDesc")}
      >
        <ScopeLimitsEditor
          value={value.scopeLimits}
          onChange={(scopeLimits) => patch({ scopeLimits })}
          groups={groups}
          scopeUsage={scopeUsage}
          allowedGroupIds={allowedGroupIds}
          onResetQuota={onResetQuota}
        />
      </LimitSection>
    </div>
  );

  if (expanded) return limitsContent;

  return (
    <div className="overflow-hidden rounded-xl border border-border">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className="flex w-full items-center justify-between px-3 py-2.5 text-left text-sm font-medium transition-colors hover:bg-muted/30"
      >
        <span className="flex items-center gap-2">
          <span>{t("apiKeys.limits.title")}</span>
          {hasAny && (
            <span className="inline-flex items-center rounded-full bg-primary/10 px-1.5 py-0.5 text-[10px] font-semibold text-primary">
              {t("apiKeys.limits.active")}
            </span>
          )}
        </span>
        <span className="text-xs text-muted-foreground">
          {open ? t("apiKeys.limits.hide") : t("apiKeys.limits.show")}
        </span>
      </button>
      {open && limitsContent}
    </div>
  );
}

function LimitSection({
  icon,
  title,
  description,
  children,
}: {
  icon: ReactNode;
  title: string;
  description: string;
  children: ReactNode;
}) {
  return (
    <div className="rounded-xl border border-border/70 bg-card p-4 shadow-2xs space-y-3">
      <div className="flex items-start gap-3 border-b border-border/50 pb-2.5">
        <div className="mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary ring-1 ring-primary/20">
          {icon}
        </div>
        <div className="min-w-0">
          <div className="text-xs font-bold uppercase tracking-wider text-foreground">
            {title}
          </div>
          <p className="mt-0.5 text-[11px] leading-relaxed text-muted-foreground/90">
            {description}
          </p>
        </div>
      </div>
      {children}
    </div>
  );
}

function APIKeysSkeleton() {
  return (
    <div
      className="api-keys-page space-y-5"
      aria-busy="true"
      aria-live="polite"
    >
      <div className="flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
        <div className="space-y-2">
          <div className="h-8 w-40 animate-pulse rounded-lg bg-muted" />
          <div className="h-4 w-72 max-w-full animate-pulse rounded-md bg-muted/70" />
        </div>
        <div className="flex gap-2">
          <div className="h-8 w-24 animate-pulse rounded-lg bg-muted" />
          <div className="h-8 w-28 animate-pulse rounded-lg bg-muted" />
        </div>
      </div>
      <div className="ak-metrics">
        {[0, 1, 2, 3].map((i) => (
          <div
            key={i}
            className="h-[118px] animate-pulse rounded-[18px] border border-border bg-muted/40"
          />
        ))}
      </div>
      <div className="h-9 w-56 animate-pulse rounded-xl bg-muted/60" />
      <div className="ak-toolbar">
        <div className="h-9 w-full max-w-[300px] animate-pulse rounded-xl bg-muted/70" />
        <div className="flex gap-2">
          {[0, 1, 2, 3].map((i) => (
            <div
              key={i}
              className="h-8 w-16 animate-pulse rounded-lg bg-muted"
            />
          ))}
        </div>
      </div>
      <div className="ak-table-card hidden lg:block">
        <div className="space-y-0">
          {[0, 1, 2, 3, 4, 5].map((i) => (
            <div
              key={i}
              className="flex items-center gap-4 border-b border-border/70 px-4 py-3.5 last:border-b-0"
            >
              <div className="h-4 w-28 animate-pulse rounded bg-muted" />
              <div className="h-6 w-44 animate-pulse rounded-lg bg-muted/70" />
              <div className="h-4 w-20 animate-pulse rounded bg-muted/60" />
              <div className="h-4 w-24 animate-pulse rounded bg-muted/50" />
              <div className="ml-auto h-7 w-28 animate-pulse rounded-lg bg-muted/40" />
            </div>
          ))}
        </div>
      </div>
      <div className="grid gap-3 lg:hidden">
        {[0, 1, 2].map((i) => (
          <div key={i} className="ak-mobile-card space-y-3">
            <div className="h-4 w-32 animate-pulse rounded bg-muted" />
            <div className="h-8 w-full animate-pulse rounded-lg bg-muted/70" />
            <div className="h-12 w-full animate-pulse rounded-xl bg-muted/50" />
          </div>
        ))}
      </div>
    </div>
  );
}

// 套餐选项与后端 cleanPlanAllow 白名单保持一致(pro 与 prolite/promax 相互独立)。
// Codex / Grok 分列，自动渠道再合并；切渠道时只保留当前渠道能调度的套餐。
const CODEX_PLAN_FILTER_OPTIONS = [
  "free",
  "plus",
  "pro",
  "promax",
  "prolite",
  "team",
  "k12",
  "go",
] as const;

const GROK_PLAN_FILTER_OPTIONS = [
  "free",
  "api",
  "supergrok",
  "x_basic",
  "x_premium",
  "x_premium_plus",
  "supergrok_heavy",
  "supergrok_lite",
  "supergrok_plus",
] as const;

// Claude OAuth profiles expose these normalized plan keys. Keep them
// separate from the Codex/Grok plan allowlist so a Claude-bound API key
// cannot accidentally be configured with an unrelated plan.
const CLAUDE_PLAN_FILTER_OPTIONS = [
  "claude",
  "free",
  "pro",
  "max",
  "max-5x",
  "max-20x",
  "team",
  "enterprise",
  "business",
] as const;

// Kiro 套餐键由后端按订阅标题关键词归一（auth.KiroPlanKey）。
const KIRO_PLAN_FILTER_OPTIONS = [
  "kiro free",
  "kiro pro",
  "kiro pro+",
  "kiro max",
  "kiro power",
  "kiro student",
] as const;

// Antigravity 套餐键由 Google tier id 折叠而来(g1-plus-tier → plus,g1-pro-tier → pro,
// g1-ultra-tier → ultra,standard-tier → standard);API Key 账号为 api。
const ANTIGRAVITY_PLAN_FILTER_OPTIONS = [
  "free",
  "plus",
  "pro",
  "ultra",
  "standard",
  "api",
] as const;

const PLAN_FILTER_OPTIONS: readonly string[] = Array.from(
  new Set<string>([
    ...CODEX_PLAN_FILTER_OPTIONS,
    ...GROK_PLAN_FILTER_OPTIONS,
    ...CLAUDE_PLAN_FILTER_OPTIONS,
    ...ANTIGRAVITY_PLAN_FILTER_OPTIONS,
    ...KIRO_PLAN_FILTER_OPTIONS,
  ]),
);

function planOptionsForChannel(channel: UpstreamChannel): readonly string[] {
  if (channel === "codex") return CODEX_PLAN_FILTER_OPTIONS;
  if (channel === "grok") return GROK_PLAN_FILTER_OPTIONS;
  if (channel === "claude") return CLAUDE_PLAN_FILTER_OPTIONS;
  if (channel === "antigravity") return ANTIGRAVITY_PLAN_FILTER_OPTIONS;
  if (channel === "kiro") return KIRO_PLAN_FILTER_OPTIONS;
  return PLAN_FILTER_OPTIONS;
}

function prunePlanAllow(
  plans: string[],
  channel: UpstreamChannel,
): string[] {
  if (channel === "auto") return plans;
  const allowed = new Set(
    planOptionsForChannel(channel).map((plan) => plan.toLowerCase()),
  );
  return plans.filter((plan) => allowed.has(plan.toLowerCase()));
}

// PlanMultiSelect 让 API Key 选择只调度哪些账号套餐。空表示不限套餐。
function PlanMultiSelect({
  value,
  onChange,
  options,
  allLabel,
}: {
  value: string[];
  onChange: (value: string[]) => void;
  options: readonly string[];
  allLabel: string;
}) {
  return (
    <div className="rounded-lg border border-border bg-background p-2">
      <div className="flex flex-wrap gap-1.5">
        <button
          type="button"
          onClick={() => onChange([])}
          className={`rounded-md border px-2.5 py-1 text-xs font-semibold transition-colors ${
            value.length === 0
              ? "border-primary bg-primary text-primary-foreground"
              : "border-border bg-muted/30 text-muted-foreground hover:text-foreground"
          }`}
        >
          {allLabel}
        </button>
        {options.map((plan) => {
          const active = value.includes(plan);
          return (
            <button
              key={plan}
              type="button"
              onClick={() =>
                onChange(
                  active
                    ? value.filter((p) => p !== plan)
                    : [...value, plan],
                )
              }
              className={`rounded-md border px-2.5 py-1 text-xs font-semibold uppercase transition-colors ${
                active
                  ? "border-primary bg-primary/10 text-primary"
                  : "border-border bg-muted/30 text-muted-foreground hover:text-foreground"
              }`}
            >
              {plan}
            </button>
          );
        })}
      </div>
    </div>
  );
}

function TokenLimitField({
  label,
  value,
  unit,
  unitOptions,
  onValueChange,
  onUnitChange,
}: {
  label: string;
  value: string;
  unit: TokenLimitUnit;
  unitOptions: SelectOption[];
  onValueChange: (next: string) => void;
  onUnitChange: (next: TokenLimitUnit) => void;
}) {
  return (
    <div className="space-y-1">
      <label className="text-[11px] font-medium text-muted-foreground">
        {label}
      </label>
      <div className="grid grid-cols-[minmax(0,1fr)_112px] gap-2">
        <Input
          type="number"
          min="0"
          step="0.01"
          inputMode="decimal"
          value={value}
          onChange={(e) => onValueChange(e.target.value)}
          placeholder="0"
          className="text-xs"
        />
        <Select
          value={unit}
          onValueChange={(next) => onUnitChange(next as TokenLimitUnit)}
          options={unitOptions}
          compact
          dropdownFitContent
        />
      </div>
    </div>
  );
}

// ScopeLimitsEditor 编辑「该 Key × 某分组/账号」的用量预算（issue #439）。
// 每张卡片一个 scope：先选分组（或填账号 ID），再填窗口上限；成本上限常用，
// Token / 请求数上限收进「更多口径」里，避免默认铺满 9 个输入框。
function ScopeLimitsEditor({
  value,
  onChange,
  groups,
  scopeUsage,
  allowedGroupIds,
  onResetQuota,
}: {
  value: ScopeLimitFormState[];
  onChange: (next: ScopeLimitFormState[]) => void;
  groups: AccountGroup[];
  scopeUsage?: APIKeyScopeUsageItem[];
  allowedGroupIds: number[];
  onResetQuota?: (
    scopeType: "group" | "account",
    scopeId: number,
  ) => void | Promise<void>;
}) {
  const { t } = useTranslation();
  const scopeTypeOptions: SelectOption[] = [
    { label: t("apiKeys.limits.scopeTypeGroup"), value: "group" },
    { label: t("apiKeys.limits.scopeTypeAccount"), value: "account" },
  ];
  const onExhaustedOptions: SelectOption[] = [
    { label: t("apiKeys.limits.scopeOnExhaustedSkip"), value: "skip" },
    { label: t("apiKeys.limits.scopeOnExhaustedReject"), value: "reject" },
  ];
  const groupOptions: SelectOption[] = [
    { label: t("apiKeys.limits.scopeGroupPlaceholder"), value: "" },
    ...groups.map((group) => ({
      label: group.name,
      value: String(group.id),
    })),
  ];

  const patchRow = (index: number, next: Partial<ScopeLimitFormState>) =>
    onChange(
      value.map((row, i) => (i === index ? { ...row, ...next } : row)),
    );

  return (
    <div className="space-y-3">
      {value.length === 0 && (
        <p className="text-[11px] text-muted-foreground">
          {t("apiKeys.limits.scopeEmpty")}
        </p>
      )}

      {value.map((row, index) => (
        <ScopeLimitCard
          key={index}
          row={row}
          groups={groups}
          groupOptions={groupOptions}
          scopeTypeOptions={scopeTypeOptions}
          onExhaustedOptions={onExhaustedOptions}
          usage={findScopeUsage(scopeUsage, row)}
          allowedGroupIds={allowedGroupIds}
          onResetQuota={
            onResetQuota && Number(row.scopeId) > 0
              ? () => onResetQuota(row.scopeType, Number(row.scopeId))
              : undefined
          }
          onPatch={(next) => patchRow(index, next)}
          onRemove={() => onChange(value.filter((_, i) => i !== index))}
        />
      ))}

      <Button
        type="button"
        variant="outline"
        size="sm"
        onClick={() => onChange([...value, { ...emptyScopeLimitRow }])}
        className="w-full text-xs"
      >
        <Plus className="mr-1 size-3.5" />
        {t("apiKeys.limits.scopeAdd")}
      </Button>
    </div>
  );
}

// formatScopeUsageWindow 把一个窗口的用量压成一行紧凑文本，优先展示配了上限的口径。
function formatScopeUsageWindow(window: APIKeyScopeUsageWindow): string {
  if (window.cost_limit && window.cost_limit > 0) {
    return `${window.window} $${window.user_billed.toFixed(2)} / $${window.cost_limit.toFixed(2)}`;
  }
  if (window.token_limit && window.token_limit > 0) {
    return `${window.window} ${window.tokens} / ${window.token_limit} tok`;
  }
  if (window.request_limit && window.request_limit > 0) {
    return `${window.window} ${window.requests} / ${window.request_limit} req`;
  }
  return `${window.window} $${window.user_billed.toFixed(2)}`;
}

// formatScopeCumulative 把累计额度状态压成一行：优先展示配了上限的那个口径。
function formatScopeCumulative(
  cumulative: APIKeyScopeCumulativeUsage,
  t: (key: string) => string,
): string {
  const prefix = t("apiKeys.limits.scopeQuotaLabel");
  if (cumulative.quota_cost && cumulative.quota_cost > 0) {
    return `${prefix} $${cumulative.used_cost.toFixed(2)} / $${cumulative.quota_cost.toFixed(2)}`;
  }
  if (cumulative.quota_tokens && cumulative.quota_tokens > 0) {
    return `${prefix} ${cumulative.used_tokens} / ${cumulative.quota_tokens} tok`;
  }
  if (cumulative.quota_requests && cumulative.quota_requests > 0) {
    return `${prefix} ${cumulative.used_requests} / ${cumulative.quota_requests} req`;
  }
  return `${prefix} $${cumulative.used_cost.toFixed(2)}`;
}

// findScopeUsage 用 (维度, 目标 ID) 把后端返回的用量对上表单行。
function findScopeUsage(
  scopeUsage: APIKeyScopeUsageItem[] | undefined,
  row: ScopeLimitFormState,
): APIKeyScopeUsageItem | undefined {
  if (!scopeUsage || row.scopeId === "") return undefined;
  const scopeId = Number(row.scopeId);
  return scopeUsage.find(
    (item) => item.scope_type === row.scopeType && item.scope_id === scopeId,
  );
}

function ScopeLimitCard({
  row,
  groups,
  groupOptions,
  scopeTypeOptions,
  onExhaustedOptions,
  usage,
  allowedGroupIds,
  onResetQuota,
  onPatch,
  onRemove,
}: {
  row: ScopeLimitFormState;
  groups: AccountGroup[];
  groupOptions: SelectOption[];
  scopeTypeOptions: SelectOption[];
  onExhaustedOptions: SelectOption[];
  usage?: APIKeyScopeUsageItem;
  allowedGroupIds: number[];
  onResetQuota?: () => void | Promise<void>;
  onPatch: (next: Partial<ScopeLimitFormState>) => void;
  onRemove: () => void;
}) {
  const { t } = useTranslation();
  const hasOtherMetrics =
    row.token5h !== "" ||
    row.token1d !== "" ||
    row.token7d !== "" ||
    row.token30d !== "" ||
    row.requests1d !== "";
  const [showOther, setShowOther] = useState(hasOtherMetrics);
  const groupMissing =
    row.scopeType === "group" &&
    row.scopeId !== "" &&
    !groups.some((group) => String(group.id) === row.scopeId);
  // 唯一允许的分组又配了 skip 预算：预算耗尽后没有别的组可落，等价于整把 Key 停用。
  const selfLockWarning =
    row.scopeType === "group" &&
    row.onExhausted === "skip" &&
    allowedGroupIds.length === 1 &&
    String(allowedGroupIds[0]) === row.scopeId;

  return (
    <div className="space-y-3 rounded-lg border border-border/80 bg-background p-3">
      <div className="flex flex-col gap-2 sm:flex-row sm:items-end">
        <div className="w-full space-y-1 sm:w-32">
          <label className="text-[11px] font-medium text-muted-foreground">
            {t("apiKeys.limits.scopeType")}
          </label>
          <Select
            value={row.scopeType}
            options={scopeTypeOptions}
            onValueChange={(next) =>
              onPatch({
                scopeType: next === "account" ? "account" : "group",
                scopeId: "",
              })
            }
            className="text-xs"
            dropdownFitContent
          />
        </div>
        <div className="w-full min-w-0 flex-1 space-y-1">
          <label className="text-[11px] font-medium text-muted-foreground">
            {t("apiKeys.limits.scopeTarget")}
          </label>
          {row.scopeType === "group" ? (
            <Select
              value={row.scopeId}
              options={groupOptions}
              onValueChange={(scopeId) => onPatch({ scopeId })}
              className="text-xs"
            />
          ) : (
            <Input
              type="number"
              min="1"
              value={row.scopeId}
              onChange={(e) => onPatch({ scopeId: e.target.value })}
              placeholder={t("apiKeys.limits.scopeAccountPlaceholder")}
              className="text-xs"
            />
          )}
        </div>
        <div className="w-full space-y-1 sm:w-44">
          <label className="text-[11px] font-medium text-muted-foreground">
            {t("apiKeys.limits.scopeOnExhausted")}
          </label>
          <Select
            value={row.onExhausted}
            options={onExhaustedOptions}
            onValueChange={(next) =>
              onPatch({ onExhausted: next === "reject" ? "reject" : "skip" })
            }
            className="text-xs"
          />
        </div>
        <Button
          type="button"
          variant="ghost"
          size="sm"
          onClick={onRemove}
          aria-label={t("apiKeys.limits.scopeRemove")}
          className="shrink-0 self-end text-muted-foreground hover:text-destructive"
        >
          <Trash2 className="size-4" />
        </Button>
      </div>

      {groupMissing && (
        <p className="text-[11px] text-destructive">
          {t("apiKeys.limits.scopeGroupMissing")}
        </p>
      )}

      {usage?.cumulative && (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-md bg-muted/40 px-2 py-1.5">
          <span
            className={cn(
              "text-[10px] tabular-nums",
              usage.cumulative.exhausted
                ? "font-semibold text-destructive"
                : "text-muted-foreground",
            )}
          >
            {formatScopeCumulative(usage.cumulative, t)}
          </span>
          {usage.cumulative.reset_count > 0 && (
            <span className="text-[10px] text-muted-foreground">
              {t("apiKeys.limits.scopeQuotaResetCount", {
                count: usage.cumulative.reset_count,
              })}
            </span>
          )}
          {onResetQuota && (
            <Button
              type="button"
              variant="outline"
              size="sm"
              className="h-6 px-2 text-[10px]"
              onClick={() => void onResetQuota()}
            >
              <RotateCcw className="mr-1 size-3" />
              {t("apiKeys.limits.scopeQuotaReset")}
            </Button>
          )}
        </div>
      )}

      {usage?.skips && (
        <p className="text-[10px] text-muted-foreground">
          {t("apiKeys.limits.scopeSkipStat", {
            count: usage.skips.requests,
            time: formatRelativeTime(usage.skips.last_at),
          })}
        </p>
      )}

      {selfLockWarning && (
        <p className="text-[11px] text-[hsl(var(--warning))]">
          {t("apiKeys.limits.scopeSelfLockWarning")}
        </p>
      )}

      {usage && usage.windows.length > 0 && (
        <div className="flex flex-wrap gap-x-3 gap-y-1 rounded-md bg-muted/40 px-2 py-1.5">
          {usage.windows.map((window) => (
            <span
              key={window.window}
              className={cn(
                "text-[10px] tabular-nums",
                window.exhausted
                  ? "font-semibold text-destructive"
                  : "text-muted-foreground",
              )}
            >
              {formatScopeUsageWindow(window)}
            </span>
          ))}
        </div>
      )}

      <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
        <LimitNumberField
          label={t("apiKeys.limits.scopeCost5h")}
          value={row.cost5h}
          onChange={(cost5h) => onPatch({ cost5h })}
          suffix="$"
          step="0.01"
        />
        <LimitNumberField
          label={t("apiKeys.limits.scopeCost1d")}
          value={row.cost1d}
          onChange={(cost1d) => onPatch({ cost1d })}
          suffix="$"
          step="0.01"
        />
        <LimitNumberField
          label={t("apiKeys.limits.scopeCost7d")}
          value={row.cost7d}
          onChange={(cost7d) => onPatch({ cost7d })}
          suffix="$"
          step="0.01"
        />
        <LimitNumberField
          label={t("apiKeys.limits.scopeCost30d")}
          value={row.cost30d}
          onChange={(cost30d) => onPatch({ cost30d })}
          suffix="$"
          step="0.01"
        />
      </div>

      <button
        type="button"
        onClick={() => setShowOther((v) => !v)}
        className="text-[11px] text-muted-foreground underline-offset-2 hover:underline"
      >
        {showOther
          ? t("apiKeys.limits.scopeHideOther")
          : t("apiKeys.limits.scopeShowOther")}
      </button>

      {showOther && (
        <div className="grid grid-cols-2 gap-2 sm:grid-cols-5">
          <LimitNumberField
            label={t("apiKeys.limits.scopeMaxConcurrency")}
            value={row.maxConcurrency}
            onChange={(maxConcurrency) => onPatch({ maxConcurrency })}
            suffix={t("apiKeys.limits.concurrencySuffix")}
          />
          <LimitNumberField
            label={t("apiKeys.limits.scopeQuotaCost")}
            value={row.quotaCost}
            onChange={(quotaCost) => onPatch({ quotaCost })}
            suffix="$"
            step="0.01"
          />
          <LimitNumberField
            label={t("apiKeys.limits.scopeQuotaTokens")}
            value={row.quotaTokens}
            onChange={(quotaTokens) => onPatch({ quotaTokens })}
          />
          <LimitNumberField
            label={t("apiKeys.limits.scopeQuotaRequests")}
            value={row.quotaRequests}
            onChange={(quotaRequests) => onPatch({ quotaRequests })}
          />
          <LimitNumberField
            label={t("apiKeys.limits.scopeToken5h")}
            value={row.token5h}
            onChange={(token5h) => onPatch({ token5h })}
          />
          <LimitNumberField
            label={t("apiKeys.limits.scopeToken1d")}
            value={row.token1d}
            onChange={(token1d) => onPatch({ token1d })}
          />
          <LimitNumberField
            label={t("apiKeys.limits.scopeToken7d")}
            value={row.token7d}
            onChange={(token7d) => onPatch({ token7d })}
          />
          <LimitNumberField
            label={t("apiKeys.limits.scopeToken30d")}
            value={row.token30d}
            onChange={(token30d) => onPatch({ token30d })}
          />
          <LimitNumberField
            label={t("apiKeys.limits.scopeRequests1d")}
            value={row.requests1d}
            onChange={(requests1d) => onPatch({ requests1d })}
          />
        </div>
      )}
    </div>
  );
}

function LimitNumberField({
  label,
  value,
  onChange,
  suffix,
  step,
}: {
  label: string;
  value: string;
  onChange: (next: string) => void;
  suffix?: string;
  step?: string;
}) {
  return (
    <div className="space-y-1">
      <label className="text-[11px] font-medium text-muted-foreground">
        {label}
      </label>
      <div className="relative">
        <Input
          aria-label={label}
          type="number"
          min="0"
          step={step || "1"}
          value={value}
          onChange={(e) => onChange(e.target.value)}
          placeholder="0"
          className="pr-10 text-xs"
        />
        {suffix && (
          <span className="pointer-events-none absolute right-2 top-1/2 -translate-y-1/2 text-[10px] text-muted-foreground">
            {suffix}
          </span>
        )}
      </div>
    </div>
  );
}

function FormField({
  label,
  icon,
  children,
  as = "label",
}: {
  label: string;
  icon?: ReactNode;
  children: ReactNode;
  as?: "label" | "div";
}) {
  const Component = as;
  return (
    <Component className="block min-w-0">
      <span className="mb-1.5 flex items-center gap-1.5 text-xs font-semibold text-muted-foreground">
        {icon}
        {label}
      </span>
      {children}
    </Component>
  );
}
