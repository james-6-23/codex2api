import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { ChangeEvent, ReactNode } from "react";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import {
  AlertTriangle,
  ArrowRight,
  ArrowRightLeft,
  Check,
  ChevronDown,
  Download,
  Eye,
  EyeOff,
  FolderOpen,
  Globe,
  KeyRound,
  Layers,
  Loader2,
  Network,
  Pencil,
  Plus,
  Power,
  PowerOff,
  RefreshCw,
  Search,
  ShieldCheck,
  Sliders,
  SlidersHorizontal,
  Sparkles,
  Trash2,
  Upload,
  UserRound,
  X,
  Zap,
} from "lucide-react";

import { api } from "../api";
import type { NamedBlob, ProxyRow } from "../api";
import type {
  APIKeyRow,
  AccountGroup,
  AccountListSummary,
  AccountRow,
  AccountsPageParams,
  OpenCodeMode,
  OpenCodeModelPreviewRequest,
  OpenCodeNativeProtocol,
  OpenCodeProtocolRule,
  OpenCodeUsageSnapshot,
  OpenCodeUsageWindow,
} from "../types";
import AccountDetailSheet from "../components/AccountDetailSheet";
import AccountGroupFilterSelect, {
  EMPTY_ACCOUNT_GROUP_FILTER,
  isAccountGroupFilterEmpty,
  pruneAccountGroupFilter,
} from "../components/AccountGroupFilterSelect";
import type { AccountGroupFilterValue } from "../components/AccountGroupFilterSelect";
import { AccountGroupManagerModal } from "../components/AccountGroupManagerModal";
import AccountGroupMultiSelect from "../components/AccountGroupMultiSelect";
import AccountProxyBadge from "../components/AccountProxyBadge";
import AccountProxyQuickEditor from "../components/AccountProxyQuickEditor";
import { accountStateTableRowClass } from "../components/AccountStateOverlay";
import APIKeyMultiSelect from "../components/APIKeyMultiSelect";
import BatchAccountGroupModal from "../components/BatchAccountGroupModal";
import ChannelLogo from "../components/ChannelLogo";
import ChipInput from "../components/ChipInput";
import { CompactStat } from "../components/CompactStat";
import Modal from "../components/Modal";
import PageHeader from "../components/PageHeader";
import Pagination from "../components/Pagination";
import { ProxyField } from "../components/ProxyField";
import { SegmentedTabs } from "../components/SegmentedTabs";
import StateShell from "../components/StateShell";
import StatusBadge from "../components/StatusBadge";
import TestConnectionModal from "../components/TestConnectionModal";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { FilterChipBar } from "@/components/ui/beautiful";
import { useConfirmDialog } from "../hooks/useConfirmDialog";
import { DEFAULT_PAGE_SIZE_OPTIONS, usePersistedPageSize } from "../hooks/usePersistedPageSize";
import { useToast } from "../hooks/useToast";
import { buildProxyBindingContext } from "../lib/accountProxyBinding";
import { getAccountStatusBadgeStatus } from "../lib/usageFormat";
import { cn } from "@/lib/utils";
import { getErrorMessage } from "../utils/error";
import { formatBeijingTime, formatRelativeTime } from "../utils/time";

const TEXTAREA_CLASS =
  "flex min-h-[168px] w-full resize-y rounded-lg border border-input bg-background px-3 py-2.5 font-mono text-xs leading-relaxed text-foreground shadow-2xs transition-colors placeholder:text-muted-foreground/80 focus-visible:border-ring focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 dark:bg-input/30";

const DEFAULT_GO_BASE_URL = "https://opencode.ai/zen/go/v1";
const DEFAULT_GO_ANTHROPIC_URL = "https://opencode.ai/zen/go";
const DEFAULT_ZEN_BASE_URL = "https://opencode.ai/zen/v1";
const DEFAULT_ZEN_ANTHROPIC_URL = "https://opencode.ai/zen";

const DEFAULT_GO_RULES: OpenCodeProtocolRule[] = [
  { pattern: "grok-*", protocol: "responses" },
  { pattern: "gpt-*", protocol: "responses" },
  { pattern: "muse-spark-*", protocol: "responses" },
  { pattern: "minimax-*", protocol: "anthropic" },
  { pattern: "qwen*", protocol: "anthropic" },
];

const DEFAULT_ZEN_RULES: OpenCodeProtocolRule[] = [
  { pattern: "grok-*", protocol: "responses" },
  { pattern: "gpt-*", protocol: "responses" },
  { pattern: "muse-spark-*", protocol: "responses" },
  { pattern: "claude-*", protocol: "anthropic" },
  { pattern: "qwen3.8-max", protocol: "chat_completions" },
  { pattern: "qwen*", protocol: "anthropic" },
];

const PROTOCOL_OPTIONS = [
  { value: "chat_completions", label: "Chat Completions" },
  { value: "responses", label: "Responses" },
  { value: "anthropic", label: "Anthropic Messages" },
];

const MODE_CARD_OPTIONS: Array<{
  value: OpenCodeMode;
  title: string;
  badgeKey: string;
  badgeClassName: string;
  activeCardClassName: string;
  activeCheckClassName: string;
  descriptionKey: string;
}> = [
  {
    value: "go",
    title: "OpenCode Go",
    badgeKey: "accounts.openCode.modeGoBadge",
    badgeClassName:
      "bg-emerald-500/12 text-emerald-700 ring-emerald-500/25 dark:text-emerald-300",
    activeCardClassName:
      "border-emerald-500/60 bg-emerald-500/[0.06] shadow-2xs ring-1 ring-emerald-500/20",
    activeCheckClassName: "border-emerald-600 bg-emerald-600 text-white",
    descriptionKey: "accounts.openCode.modeGoDesc",
  },
  {
    value: "zen",
    title: "OpenCode Zen",
    badgeKey: "accounts.openCode.modeZenBadge",
    badgeClassName:
      "bg-sky-500/12 text-sky-700 ring-sky-500/25 dark:text-sky-300",
    activeCardClassName:
      "border-sky-500/60 bg-sky-500/[0.06] shadow-2xs ring-1 ring-sky-500/20",
    activeCheckClassName: "border-sky-600 bg-sky-600 text-white",
    descriptionKey: "accounts.openCode.modeZenDesc",
  },
];

function OpenCodeModeCards({
  value,
  onChange,
  disabled = false,
}: {
  value: OpenCodeMode;
  onChange: (next: OpenCodeMode) => void;
  disabled?: boolean;
}) {
  const { t } = useTranslation();
  return (
    <div role="radiogroup" className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
      {MODE_CARD_OPTIONS.map((option) => {
        const active = value === option.value;
        return (
          <button
            key={option.value}
            type="button"
            role="radio"
            aria-checked={active}
            disabled={disabled}
            onClick={() => onChange(option.value)}
            className={cn(
              "group relative flex h-full flex-col items-start gap-2 rounded-xl border px-3 py-3 text-left transition-all outline-none focus-visible:ring-2 focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-60",
              active
                ? option.activeCardClassName
                : "border-border/80 bg-background hover:border-border hover:bg-muted/30",
            )}
          >
            <div className="flex w-full items-center justify-between gap-2">
              <span className="truncate text-xs font-semibold tracking-tight text-foreground">
                {option.title}
              </span>
              <span
                className={cn(
                  "flex size-4 shrink-0 items-center justify-center rounded-full border transition-colors",
                  active
                    ? option.activeCheckClassName
                    : "border-muted-foreground/35 bg-background group-hover:border-muted-foreground/60",
                )}
              >
                {active ? <Check className="size-2.5 stroke-[3]" /> : null}
              </span>
            </div>
            <span
              className={cn(
                "inline-flex shrink-0 items-center rounded-md px-1.5 py-0.5 text-[10px] font-medium ring-1 ring-inset",
                option.badgeClassName,
              )}
            >
              {t(option.badgeKey)}
            </span>
            <p className="text-[11px] leading-relaxed text-muted-foreground">
              {t(option.descriptionKey)}
            </p>
          </button>
        );
      })}
    </div>
  );
}

function FieldLabel({
  children,
  required,
  optional,
  hint,
}: {
  children: ReactNode;
  required?: boolean;
  optional?: boolean;
  hint?: string;
}) {
  const { t } = useTranslation();
  return (
    <div className="mb-1.5 flex flex-wrap items-baseline justify-between gap-x-2 gap-y-0.5">
      <label className="inline-flex items-center gap-1.5 text-xs font-medium text-foreground">
        <span>{children}</span>
        {required ? <span className="text-destructive">*</span> : null}
        {optional ? <span className="font-normal text-muted-foreground/80">{t("accounts.openCode.optional")}</span> : null}
      </label>
      {hint ? <span className="text-[11px] text-muted-foreground">{hint}</span> : null}
    </div>
  );
}

function detectImportSummary(content: string, t: TFunction): string | null {
  const trimmed = content.trim();
  if (!trimmed) return null;
  if (trimmed.startsWith("{") || trimmed.startsWith("[")) {
    try {
      const parsed = JSON.parse(trimmed);
      if (Array.isArray(parsed)) return t("accounts.openCode.importSummaryArray", { count: parsed.length });
      if (parsed && typeof parsed === "object") {
        const accounts = (parsed as { accounts?: unknown; data?: unknown }).accounts ?? (parsed as { data?: unknown }).data;
        if (Array.isArray(accounts)) return t("accounts.openCode.importSummaryObjectRecords", { count: accounts.length });
        return t("accounts.openCode.importSummaryObject");
      }
    } catch {
      return t("accounts.openCode.importSummaryInvalid");
    }
  }
  const lines = trimmed.split(/\r?\n/).filter((line) => line.trim() !== "");
  return t("accounts.openCode.importSummaryLines", { count: lines.length });
}

const STATUS_OPTIONS = [
  { value: "all", labelKey: "accounts.openCode.statusAll" },
  { value: "normal", labelKey: "accounts.openCode.statusNormal" },
  { value: "rate_limited", labelKey: "accounts.openCode.statusRateLimited" },
  { value: "abnormal", labelKey: "accounts.openCode.statusAbnormal" },
  { value: "disabled", labelKey: "accounts.openCode.statusDisabled" },
];

function downloadNamedBlob(payload: NamedBlob, fallbackName: string): void {
  const objectURL = URL.createObjectURL(payload.blob);
  const anchor = document.createElement("a");
  anchor.href = objectURL;
  anchor.download = payload.filename || fallbackName;
  anchor.rel = "noopener";
  document.body.appendChild(anchor);
  anchor.click();
  anchor.remove();
  window.setTimeout(() => URL.revokeObjectURL(objectURL), 1000);
}

function accountLabel(account: AccountRow): string {
  return account.name || account.email || `#${account.id}`;
}

function barColor(pct: number): string {
  if (pct >= 90) return "bg-destructive";
  if (pct >= 70) return "bg-amber-500";
  return "bg-emerald-500";
}

function UsageWindowRow({ label, win }: { label: string; win?: OpenCodeUsageWindow }) {
  const { t } = useTranslation();
  if (!win) return null;
  const pct = Math.max(0, Math.min(100, Number.isFinite(win.percent) ? win.percent : 0));
  const resetHint = win.resets_at ? formatRelativeTime(win.resets_at) : "";
  return (
    <div
      className="flex items-center gap-2 text-[11px] leading-none"
      title={win.resets_at ? `${label}: ${pct.toFixed(1)}% · ${t("accounts.openCode.resetAt", { time: formatBeijingTime(win.resets_at) })}` : `${label}: ${pct.toFixed(1)}%`}
    >
      <span className="w-6 shrink-0 text-muted-foreground">{label}</span>
      <div className="h-1.5 w-16 overflow-hidden rounded-full bg-muted">
        <div className={cn("h-full rounded-full transition-all", barColor(pct))} style={{ width: `${pct}%` }} />
      </div>
      <span className="w-9 shrink-0 text-right font-mono tabular-nums text-foreground/90">{pct.toFixed(0)}%</span>
      {resetHint ? <span className="truncate text-[10px] text-muted-foreground">{resetHint}</span> : null}
    </div>
  );
}

function OpenCodeUsageCell({ account }: { account: AccountRow }) {
  const { t } = useTranslation();
  const mode: OpenCodeMode = account.opencode_mode === "zen" ? "zen" : "go";
  if (mode === "zen") {
    return (
      <span className="inline-flex items-center rounded-md bg-muted px-2 py-0.5 text-[11px] text-muted-foreground">
        {t("accounts.openCode.zenPayAsYouGo")}
      </span>
    );
  }
  const usage: OpenCodeUsageSnapshot | undefined = account.opencode_usage;
  if (!usage) {
    return <span className="text-xs text-muted-foreground">{t("accounts.openCode.notSynced")}</span>;
  }
  if (usage.status !== "ok") {
    return (
      <span
        className="inline-flex items-center rounded-md bg-destructive/10 px-2 py-0.5 text-[11px] text-destructive"
        title={usage.last_error || usage.status}
      >
        {usage.status === "unauthorized" ? t("accounts.openCode.unauthorized401") : `${t("accounts.openCode.syncFailed")}${usage.http_status ? ` (${usage.http_status})` : ""}`}
      </span>
    );
  }
  return (
    <div className="space-y-1">
      <UsageWindowRow label="5h" win={usage.rolling} />
      <UsageWindowRow label={t("accounts.openCode.windowWeek")} win={usage.weekly} />
      <UsageWindowRow label={t("accounts.openCode.windowMonth")} win={usage.monthly} />
    </div>
  );
}

function ProtocolRulesEditor({
  mode,
  rules,
  onChange,
}: {
  mode: OpenCodeMode;
  rules: OpenCodeProtocolRule[];
  onChange: (next: OpenCodeProtocolRule[]) => void;
}) {
  const { t } = useTranslation();
  const defaults = mode === "zen" ? DEFAULT_ZEN_RULES : DEFAULT_GO_RULES;
  const protocolBadgeTone = (protocol: OpenCodeNativeProtocol) => {
    if (protocol === "responses") {
      return "border-violet-500/25 bg-violet-500/10 text-violet-700 dark:text-violet-300";
    }
    if (protocol === "anthropic") {
      return "border-amber-500/25 bg-amber-500/10 text-amber-700 dark:text-amber-300";
    }
    return "border-emerald-500/25 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300";
  };

  return (
    <div className="space-y-3">
      <div className="space-y-1.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <span className="flex size-6 items-center justify-center rounded-md bg-primary/10 text-primary">
              <Network className="size-3.5" />
            </span>
            <span className="text-sm font-semibold text-foreground">{t("accounts.openCode.protocolEngine")}</span>
            <code className="rounded-md border border-border/70 bg-muted/60 px-1.5 py-0.5 font-mono text-[10px] text-muted-foreground">
              protocol_rules
            </code>
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            <Button
              type="button"
              variant="outline"
              size="xs"
              onClick={() => onChange(defaults.map((r) => ({ ...r })))}
            >
              {t("accounts.openCode.loadDefaults", { mode: mode === "zen" ? "Zen" : "Go" })}
            </Button>
            {rules.length > 0 && (
              <Button
                type="button"
                variant="ghost"
                size="xs"
                className="text-muted-foreground hover:text-foreground"
                onClick={() => onChange([])}
              >
                {t("accounts.openCode.restoreBuiltin")}
              </Button>
            )}
            <Button
              type="button"
              variant="outline"
              size="xs"
              onClick={() => onChange([...rules, { pattern: "", protocol: "chat_completions" }])}
            >
              <Plus className="size-3" /> {t("accounts.openCode.addRule")}
            </Button>
          </div>
        </div>
        <p className="text-[11px] leading-relaxed text-muted-foreground">
          {t("accounts.openCode.rulesHint", { mode: mode === "zen" ? "Zen" : "Go" })}{" "}
          <code className="rounded bg-muted px-1 font-mono text-[10px]">*</code>{t("accounts.openCode.rulesHintEnd")}
        </p>
      </div>

      {rules.length === 0 ? (
        <div className="space-y-2 rounded-xl border border-dashed border-border/80 bg-muted/20 p-3">
          <div className="flex items-center justify-between gap-2 text-[10px] font-semibold uppercase tracking-wider text-muted-foreground">
            <span>{t("accounts.openCode.builtinPipeline")}</span>
            <span className="font-mono normal-case">{t("accounts.openCode.presetCount", { count: defaults.length })}</span>
          </div>
          <div className="flex flex-wrap gap-1.5">
            {defaults.map((r) => (
              <span
                key={`${r.pattern}-${r.protocol}`}
                className="inline-flex items-center gap-1.5 rounded-lg border border-border/75 bg-background px-2.5 py-1 font-mono text-[11px] shadow-2xs"
              >
                <span className="font-medium text-foreground">{r.pattern}</span>
                <ArrowRight className="size-3 text-muted-foreground/70" />
                <span className={cn("rounded px-1.5 py-0.5 text-[10px] font-semibold border", protocolBadgeTone(r.protocol))}>
                  {r.protocol}
                </span>
              </span>
            ))}
            <span className="inline-flex items-center gap-1.5 rounded-lg border border-dashed border-border/80 bg-muted/40 px-2.5 py-1 font-mono text-[11px] text-muted-foreground">
              <span>{t("accounts.openCode.fallbackAll")}</span>
              <ArrowRight className="size-3 opacity-60" />
              <span>chat_completions</span>
            </span>
          </div>
        </div>
      ) : (
        <div className="space-y-2">
          {rules.map((rule, idx) => (
            <div
              key={idx}
              className="flex flex-wrap items-center gap-2 rounded-xl border border-border/75 bg-muted/20 p-2 sm:flex-nowrap"
            >
              <span className="flex size-6 shrink-0 items-center justify-center rounded-md border border-border/70 bg-background font-mono text-[11px] font-semibold text-muted-foreground">
                {idx + 1}
              </span>
              <Input
                value={rule.pattern}
                onChange={(e) => {
                  const next = [...rules];
                  next[idx] = { ...rule, pattern: e.target.value };
                  onChange(next);
                }}
                placeholder={t("accounts.openCode.rulePatternPlaceholder")}
                className="h-8 min-w-[140px] flex-1 bg-background font-mono text-xs"
              />
              <ArrowRight className="hidden size-3.5 shrink-0 text-muted-foreground/70 sm:block" />
              <Select
                value={rule.protocol}
                onValueChange={(value) => {
                  const next = [...rules];
                  next[idx] = { ...rule, protocol: value as OpenCodeNativeProtocol };
                  onChange(next);
                }}
                options={PROTOCOL_OPTIONS}
                compact
                className="w-40 shrink-0 sm:w-44"
              />
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                className="size-8 shrink-0 text-muted-foreground hover:bg-destructive/10 hover:text-destructive"
                aria-label={t("accounts.openCode.deleteRule")}
                onClick={() => onChange(rules.filter((_, i) => i !== idx))}
              >
                <X className="size-3.5" />
              </Button>
            </div>
          ))}
          <div className="flex items-center justify-between gap-2 rounded-lg border border-dashed border-border/75 bg-muted/15 px-3 py-1.5 font-mono text-[11px] text-muted-foreground">
            <span>{t("accounts.openCode.fallbackUnmatched")}</span>
            <span className="inline-flex items-center gap-1">
              <ArrowRight className="size-3" />
              chat_completions
            </span>
          </div>
        </div>
      )}
    </div>
  );
}

function parseHeadersText(text: string, t: TFunction): { headers: Record<string, string>; error: string | null } {
  const trimmed = text.trim();
  if (!trimmed) return { headers: {}, error: null };
  try {
    const parsed = JSON.parse(trimmed);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
      return { headers: {}, error: t("accounts.openCode.headersMustBeObject", { example: '{"User-Agent":"opencode/1.19.6"}', interpolation: { escapeValue: false } }) };
    }
    const headers: Record<string, string> = {};
    for (const [k, v] of Object.entries(parsed as Record<string, unknown>)) {
      if (k.trim()) headers[k.trim()] = String(v ?? "");
    }
    return { headers, error: null };
  } catch {
    return { headers: {}, error: t("accounts.openCode.headersInvalidJson") };
  }
}

function OpenCodeModelPicker({
  account, mode, apiKey, baseURL, proxyURL, headersText, value, onChange, disabled,
}: {
  account?: AccountRow | null;
  mode: OpenCodeMode;
  apiKey: string;
  baseURL: string;
  proxyURL: string;
  headersText: string;
  value: string[] | null;
  onChange: (models: string[] | null) => void;
  disabled: boolean;
}) {
  const { t } = useTranslation();
  // Only connection inputs may recreate the request source: a language switch
  // gives `t` a new identity and must not discard an already-fetched catalog.
  // The translated error text is irrelevant here, so pass an identity `t`.
  const source = useMemo((): OpenCodeModelPreviewRequest | null => {
    const { headers, error } = parseHeadersText(headersText, ((key: string) => key) as unknown as TFunction);
    if (error) return null;
    if (apiKey.trim()) {
      return { api_key: apiKey.trim(), mode, base_url: baseURL.trim(), proxy_url: proxyURL.trim(), custom_headers: headers };
    }
    if (!account) return null;
    const savedHeaders = account.custom_headers ?? {};
    const matchesSaved = mode === (account.opencode_mode ?? "go") &&
      baseURL.trim() === (account.base_url ?? "") && proxyURL.trim() === (account.proxy_url ?? "") &&
      Object.keys(headers).length === Object.keys(savedHeaders).length &&
      Object.entries(headers).every(([name, val]) => savedHeaders[name] === val);
    return matchesSaved ? { account_id: account.id } : null;
  }, [account, mode, apiKey, baseURL, proxyURL, headersText]);
  const [models, setModels] = useState<string[] | null>(null);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const activeRequest = useRef<AbortController | null>(null);
  useEffect(() => {
    setModels(null);
    setError("");
    setLoading(false);
    return () => activeRequest.current?.abort();
  }, [source]);

  const fetchModels = async () => {
    if (!source) return;
    activeRequest.current?.abort();
    const controller = new AbortController();
    activeRequest.current = controller;
    setLoading(true);
    setError("");
    try {
      const result = await api.fetchOpenCodeModels(source, controller.signal);
      if (!controller.signal.aborted) setModels(result.models);
    } catch (err) {
      if (!controller.signal.aborted) setError(getErrorMessage(err));
    } finally {
      if (!controller.signal.aborted) setLoading(false);
    }
  };
  const catalog = models ?? (source && "account_id" in source ? account?.opencode_catalog_models : undefined);

  return (
    <div className="space-y-2">
      <div className="flex items-center justify-between gap-2">
        <span className="text-xs font-medium">{t("accounts.openCodePicker.label")}</span>
        <Button type="button" variant="outline" size="sm" onClick={() => void fetchModels()} disabled={disabled || loading || !source}>
          <RefreshCw className={cn("size-3.5", loading && "animate-spin")} />
          {t("accounts.openCodePicker.fetch")}
        </Button>
      </div>
      <ChipInput value={value ?? []} onChange={onChange} options={catalog} emptyMeansAll={false}
        placeholder={t("accounts.openCodePicker.placeholder")} disabled={disabled} />
      <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 text-xs text-muted-foreground">
        <span>{value === null ? t("accounts.openCodePicker.all") : value.length
          ? t("accounts.openCodePicker.selected", { count: value.length }) : t("accounts.openCodePicker.required")}</span>
        {value !== null && (
          <button type="button" disabled={disabled} className="text-primary hover:underline" onClick={() => onChange(null)}>
            {t("accounts.openCodePicker.useAll")}
          </button>
        )}
      </div>
      <div aria-live="polite" className="empty:hidden text-xs text-muted-foreground">
        {error ? <span className="text-destructive">{error}</span> :
          !source && account && !apiKey.trim() ? t("accounts.openCodePicker.saveConnection") :
          models !== null ? t("accounts.openCodePicker.fetched", { count: models.length }) : null}
      </div>
    </div>
  );
}

export default function OpenCodeAccounts({ headerSlot }: { headerSlot?: ReactNode }) {
  const { t } = useTranslation();
  const { showToast } = useToast();
  const { confirm, confirmDialog } = useConfirmDialog();

  const [accounts, setAccounts] = useState<AccountRow[]>([]);
  const [summary, setSummary] = useState<AccountListSummary | null>(null);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(true);
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = usePersistedPageSize("opencode-accounts", 20, DEFAULT_PAGE_SIZE_OPTIONS);

  const [searchInput, setSearchInput] = useState("");
  const [search, setSearch] = useState("");
  const [statusFilter, setStatusFilter] = useState("all");
  const [modeFilter, setModeFilter] = useState<"all" | OpenCodeMode>("all");
  const [groupFilter, setGroupFilter] = useState<AccountGroupFilterValue>(EMPTY_ACCOUNT_GROUP_FILTER);

  const [groups, setGroups] = useState<AccountGroup[]>([]);
  const [proxies, setProxies] = useState<ProxyRow[]>([]);
  const [apiKeys, setApiKeys] = useState<APIKeyRow[]>([]);
  const [selectedIds, setSelectedIds] = useState<Set<number>>(new Set());

  const [syncingAll, setSyncingAll] = useState(false);
  const [syncingId, setSyncingId] = useState<number | null>(null);
  const [exporting, setExporting] = useState(false);

  const [showAddModal, setShowAddModal] = useState(false);
  const [addTab, setAddTab] = useState<"single" | "import">("single");
  const [addSubmitting, setAddSubmitting] = useState(false);
  const [addName, setAddName] = useState("");
  const [addEmail, setAddEmail] = useState("");
  const [addAPIKey, setAddAPIKey] = useState("");
  const [addMode, setAddMode] = useState<OpenCodeMode>("go");
  const [addBaseURL, setAddBaseURL] = useState("");
  const [addAnthropicBaseURL, setAddAnthropicBaseURL] = useState("");
  const [addProxyURL, setAddProxyURL] = useState("");
  const [addModels, setAddModels] = useState<string[] | null>(null);
  const [addModelMapping, setAddModelMapping] = useState("");
  const [addProtocolRules, setAddProtocolRules] = useState<OpenCodeProtocolRule[]>([]);
  const [addCustomHeadersText, setAddCustomHeadersText] = useState("");
  const [addAutoSync, setAddAutoSync] = useState(true);
  const [showAddAPIKey, setShowAddAPIKey] = useState(false);
  const [showAddAdvanced, setShowAddAdvanced] = useState(false);

  const [importContent, setImportContent] = useState("");
  const [importMode, setImportMode] = useState<OpenCodeMode>("go");
  const [importBaseURL, setImportBaseURL] = useState("");
  const [importProxyURL, setImportProxyURL] = useState("");
  const [importAutoSync, setImportAutoSync] = useState(true);
  const importFileRef = useRef<HTMLInputElement | null>(null);

  const [editingAccount, setEditingAccount] = useState<AccountRow | null>(null);
  const [editAdvancedTab, setEditAdvancedTab] = useState<"mapping" | "headers">("mapping");
  const editDetailRequest = useRef<AbortController | null>(null);
  const [editLoading, setEditLoading] = useState(false);
  const [editSaving, setEditSaving] = useState(false);
  const [editName, setEditName] = useState("");
  const [editEmail, setEditEmail] = useState("");
  const [editAPIKey, setEditAPIKey] = useState("");
  const [showEditAPIKey, setShowEditAPIKey] = useState(false);
  const [editMode, setEditMode] = useState<OpenCodeMode>("go");
  const [editBaseURL, setEditBaseURL] = useState("");
  const [editAnthropicBaseURL, setEditAnthropicBaseURL] = useState("");
  const [editProxyURL, setEditProxyURL] = useState("");
  const [editModels, setEditModels] = useState<string[] | null>(null);
  const [editModelMapping, setEditModelMapping] = useState("");
  const [editProtocolRules, setEditProtocolRules] = useState<OpenCodeProtocolRule[]>([]);
  const [editCustomHeadersText, setEditCustomHeadersText] = useState("");
  const [editGroupIDs, setEditGroupIDs] = useState<number[]>([]);
  const [editAllowedKeyIDs, setEditAllowedKeyIDs] = useState<number[]>([]);

  const [testingAccount, setTestingAccount] = useState<AccountRow | null>(null);
  const [detailAccount, setDetailAccount] = useState<AccountRow | null>(null);
  const [quickProxyAccount, setQuickProxyAccount] = useState<AccountRow | null>(null);
  const [showGroupManager, setShowGroupManager] = useState(false);
  const [showBatchGroupModal, setShowBatchGroupModal] = useState(false);

  const openCodeGroups = useMemo(
    () => groups.filter((g) => (g.channel || "codex") === "opencode"),
    [groups],
  );
  const groupMap = useMemo(() => new Map(openCodeGroups.map((g) => [g.id, g])), [openCodeGroups]);
  const proxyBindingContext = useMemo(
    () => buildProxyBindingContext({ proxies, groups }),
    [proxies, groups],
  );

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setSearch(searchInput.trim());
      setPage(1);
    }, 250);
    return () => window.clearTimeout(timer);
  }, [searchInput]);

  const loadAux = useCallback(async () => {
    try {
      const [gRes, pRes, kRes] = await Promise.all([
        api.listAccountGroups().catch(() => ({ groups: [] as AccountGroup[] })),
        api.listProxies().catch(() => ({ proxies: [] as ProxyRow[] })),
        api.getAPIKeys().catch(() => ({ keys: [] as APIKeyRow[] })),
      ]);
      setGroups(gRes.groups || []);
      setProxies(pRes.proxies || []);
      setApiKeys(kRes.keys || []);
    } catch {
      // ignore aux errors
    }
  }, []);

  const loadAccounts = useCallback(async () => {
    setLoading(true);
    try {
      const params: AccountsPageParams = {
        channel: "opencode",
        page,
        pageSize,
      };
      if (search) params.search = search;
      if (statusFilter !== "all") params.status = statusFilter;
      if (modeFilter !== "all") params.authKind = modeFilter;
      if (!isAccountGroupFilterEmpty(groupFilter)) {
        if (groupFilter.ungrouped) params.ungrouped = true;
        else if (groupFilter.include.length > 0) params.groupInclude = groupFilter.include;
        if (groupFilter.exclude.length > 0) params.groupExclude = groupFilter.exclude;
      }
      const res = await api.getAccountsPage(params);
      setAccounts(res.accounts || []);
      setTotal(res.total || 0);
      setSummary(res.summary || null);
      setSelectedIds(new Set());
    } catch (err) {
      showToast(getErrorMessage(err), "error");
    } finally {
      setLoading(false);
    }
  }, [page, pageSize, search, statusFilter, modeFilter, groupFilter, showToast]);

  useEffect(() => {
    void loadAux();
  }, [loadAux]);

  useEffect(() => {
    void loadAccounts();
  }, [loadAccounts]);

  useEffect(() => {
    setGroupFilter((prev) => pruneAccountGroupFilter(prev, openCodeGroups));
  }, [openCodeGroups]);

  const resetAddForm = () => {
    setAddName("");
    setAddEmail("");
    setAddAPIKey("");
    setAddMode("go");
    setAddBaseURL("");
    setAddAnthropicBaseURL("");
    setAddProxyURL("");
    setAddModels(null);
    setAddModelMapping("");
    setAddProtocolRules([]);
    setAddCustomHeadersText("");
    setAddAutoSync(true);
    setShowAddAPIKey(false);
    setShowAddAdvanced(false);
    setImportContent("");
    setImportMode("go");
    setImportBaseURL("");
    setImportProxyURL("");
    setImportAutoSync(true);
  };

  const handleAddSingle = async () => {
    if (!addAPIKey.trim()) {
      showToast(t("accounts.openCode.apiKeyRequired"), "warning");
      return;
    }
    const { headers, error: headerErr } = parseHeadersText(addCustomHeadersText, t);
    if (headerErr) {
      showToast(headerErr, "error");
      return;
    }
    setAddSubmitting(true);
    try {
      const cleanedRules = addProtocolRules.filter((r) => r.pattern.trim() !== "");
      const res = await api.addOpenCodeAccount({
        name: addName.trim() || undefined,
        email: addEmail.trim() || undefined,
        api_key: addAPIKey.trim(),
        mode: addMode,
        base_url: addBaseURL.trim() || undefined,
        anthropic_base_url: addAnthropicBaseURL.trim() || undefined,
        proxy_url: addProxyURL.trim() || undefined,
        models: addModels ?? undefined,
        model_mapping: addModelMapping.trim() || undefined,
        protocol_rules: cleanedRules.length > 0 ? cleanedRules : undefined,
        custom_headers: Object.keys(headers).length > 0 ? headers : undefined,
        auto_sync: addAutoSync,
      });
      const warn = res.warnings && res.warnings.length > 0 ? t("accounts.openCode.warningSuffix", { warnings: res.warnings.join("; ") }) : "";
      showToast(`${t("accounts.openCode.addedAccount", { name: res.name })}${res.models > 0 ? t("accounts.openCode.addedModelsSuffix", { count: res.models }) : ""}${warn}`, "success");
      setShowAddModal(false);
      resetAddForm();
      void loadAccounts();
    } catch (err) {
      showToast(getErrorMessage(err), "error");
    } finally {
      setAddSubmitting(false);
    }
  };

  const handleBatchImport = async () => {
    if (!importContent.trim()) {
      showToast(t("accounts.openCode.importContentRequired"), "warning");
      return;
    }
    setAddSubmitting(true);
    try {
      const res = await api.importOpenCodeAccounts({
        content: importContent,
        mode: importMode,
        base_url: importBaseURL.trim() || undefined,
        proxy_url: importProxyURL.trim() || undefined,
        auto_sync: importAutoSync,
      });
      showToast(
        t("accounts.openCode.importDone", { imported: res.imported, duplicates: res.duplicates, failed: res.failed }),
        res.failed > 0 && res.imported === 0 ? "error" : "success",
      );
      if (res.imported > 0) {
        setShowAddModal(false);
        resetAddForm();
        void loadAccounts();
      }
    } catch (err) {
      showToast(getErrorMessage(err), "error");
    } finally {
      setAddSubmitting(false);
    }
  };

  const handleImportFileChange = async (e: ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (!file) return;
    try {
      const text = await file.text();
      setImportContent(text);
    } catch (err) {
      showToast(getErrorMessage(err), "error");
    } finally {
      e.target.value = "";
    }
  };

  const closeEditModal = () => {
    editDetailRequest.current?.abort();
    setEditingAccount(null);
  };

  useEffect(() => () => editDetailRequest.current?.abort(), []);

  const openEditModal = async (account: AccountRow) => {
    editDetailRequest.current?.abort();
    const controller = new AbortController();
    editDetailRequest.current = controller;
    setEditingAccount(account);
    setEditAdvancedTab("mapping");
    setEditLoading(true);
    setEditAPIKey("");
    setShowEditAPIKey(false);
    try {
      const detail = await api.getAccount(account.id, controller.signal);
      if (controller.signal.aborted) return;
      const src = detail || account;
      setEditName(src.name || "");
      setEditEmail(src.email || "");
      setEditMode(src.opencode_mode === "zen" ? "zen" : "go");
      setEditBaseURL(src.base_url || "");
      setEditAnthropicBaseURL(src.opencode_anthropic_base_url || "");
      setEditProxyURL(src.proxy_url || "");
      setEditingAccount(src);
      setEditModels(src.models?.length ? src.models : null);
      setEditModelMapping(src.model_mapping || "");
      setEditProtocolRules(src.opencode_protocol_rules || []);
      setEditCustomHeadersText(
        src.custom_headers && Object.keys(src.custom_headers).length > 0
          ? JSON.stringify(src.custom_headers, null, 2)
          : "",
      );
      setEditGroupIDs(src.group_ids || []);
      setEditAllowedKeyIDs(src.allowed_api_key_ids || []);
    } catch (err) {
      if (controller.signal.aborted) return;
      showToast(getErrorMessage(err), "error");
      setEditingAccount(null);
    } finally {
      if (!controller.signal.aborted) setEditLoading(false);
    }
  };

  const handleSaveEdit = async () => {
    if (!editingAccount) return;
    const { headers, error: headerErr } = parseHeadersText(editCustomHeadersText, t);
    if (headerErr) {
      showToast(headerErr, "error");
      return;
    }
    setEditSaving(true);
    try {
      const cleanedRules = editProtocolRules.filter((r) => r.pattern.trim() !== "");
      await api.updateOpenCodeAccount(editingAccount.id, {
        name: editName.trim() || undefined,
        email: editEmail.trim(),
        api_key: editAPIKey.trim() || undefined,
        mode: editMode,
        base_url: editBaseURL.trim(),
        anthropic_base_url: editAnthropicBaseURL.trim(),
        proxy_url: editProxyURL.trim(),
        models: editModels ?? [],
        model_mapping: editModelMapping.trim(),
        protocol_rules: cleanedRules,
        clear_protocol_rules: cleanedRules.length === 0,
        custom_headers: headers,
      });
      await api.updateAccountScheduler(editingAccount.id, {
        group_ids: editGroupIDs,
        allowed_api_key_ids: editAllowedKeyIDs,
      });
      showToast(t("accounts.openCode.savedConfig"), "success");
      setEditingAccount(null);
      void loadAccounts();
    } catch (err) {
      showToast(getErrorMessage(err), "error");
    } finally {
      setEditSaving(false);
    }
  };

  const handleSyncOne = async (account: AccountRow) => {
    setSyncingId(account.id);
    try {
      const res = await api.syncOpenCodeAccount(account.id);
      const warn = res.warnings && res.warnings.length > 0 ? t("accounts.openCode.parenSuffix", { text: res.warnings.join("; ") }) : "";
      showToast(`${t("accounts.openCode.syncDone", { count: res.models?.length ?? 0 })}${warn}`, "success");
      void loadAccounts();
    } catch (err) {
      showToast(getErrorMessage(err), "error");
    } finally {
      setSyncingId(null);
    }
  };

  const handleSyncAll = async () => {
    setSyncingAll(true);
    try {
      const res = await api.syncAllOpenCodeAccounts();
      showToast(t("accounts.openCode.syncAllDone", { succeeded: res.succeeded, failed: res.failed }), res.failed > 0 && res.succeeded === 0 ? "error" : "success");
      void loadAccounts();
    } catch (err) {
      showToast(getErrorMessage(err), "error");
    } finally {
      setSyncingAll(false);
    }
  };

  const handleExport = async (ids?: number[]) => {
    setExporting(true);
    try {
      const blob = await api.exportOpenCodeAccounts(ids);
      downloadNamedBlob(blob, "opencode-accounts.json");
      showToast(t("accounts.openCode.exported"), "success");
    } catch (err) {
      showToast(getErrorMessage(err), "error");
    } finally {
      setExporting(false);
    }
  };

  const handleToggleEnabled = async (account: AccountRow) => {
    try {
      await api.toggleAccountEnabled(account.id, !account.enabled);
      showToast(account.enabled ? t("accounts.openCode.schedulingPaused") : t("accounts.openCode.schedulingResumed"), "success");
      void loadAccounts();
    } catch (err) {
      showToast(getErrorMessage(err), "error");
    }
  };

  const handleDeleteOne = async (account: AccountRow) => {
    const ok = await confirm({
      title: t("accounts.openCode.deleteTitle"),
      description: t("accounts.openCode.deleteConfirm", { name: accountLabel(account) }),
      confirmText: t("common.delete"),
      confirmVariant: "destructive",
    });
    if (!ok) return;
    try {
      await api.deleteAccount(account.id);
      showToast(t("accounts.openCode.deleted"), "success");
      void loadAccounts();
    } catch (err) {
      showToast(getErrorMessage(err), "error");
    }
  };

  const handleBatchDelete = async () => {
    const ids = Array.from(selectedIds);
    if (ids.length === 0) return;
    const ok = await confirm({
      title: t("accounts.openCode.batchDeleteTitle"),
      description: t("accounts.openCode.batchDeleteConfirm", { count: ids.length }),
      confirmText: t("common.delete"),
      confirmVariant: "destructive",
    });
    if (!ok) return;
    try {
      await api.batchDeleteAccounts(ids);
      showToast(t("accounts.openCode.batchDeleted", { count: ids.length }), "success");
      void loadAccounts();
    } catch (err) {
      showToast(getErrorMessage(err), "error");
    }
  };

  const handleBatchEnabled = async (enabled: boolean) => {
    const ids = Array.from(selectedIds);
    if (ids.length === 0) return;
    try {
      await api.batchUpdateAccounts({ ids, enabled });
      showToast(enabled ? t("accounts.openCode.batchEnabled", { count: ids.length }) : t("accounts.openCode.batchPaused", { count: ids.length }), "success");
      void loadAccounts();
    } catch (err) {
      showToast(getErrorMessage(err), "error");
    }
  };

  const allSelected = accounts.length > 0 && accounts.every((a) => selectedIds.has(a.id));
  const toggleSelectAll = () => {
    if (allSelected) {
      setSelectedIds(new Set());
    } else {
      setSelectedIds(new Set(accounts.map((a) => a.id)));
    }
  };

  const goCount = summary?.opencode_modes?.go ?? 0;
  const zenCount = summary?.opencode_modes?.zen ?? 0;
  const totalPages = Math.max(1, Math.ceil(total / Math.max(1, pageSize)));

  const addAdvancedCount = useMemo(() => {
    let count = 0;
    if (addBaseURL.trim() || addAnthropicBaseURL.trim()) count += 1;
    if (addProtocolRules.some((r) => r.pattern.trim() !== "")) count += 1;
    if (addCustomHeadersText.trim()) count += 1;
    return count;
  }, [addBaseURL, addAnthropicBaseURL, addProtocolRules, addCustomHeadersText]);

  const addHeaderError = useMemo(
    () => (addCustomHeadersText.trim() ? parseHeadersText(addCustomHeadersText, t).error : null),
    [addCustomHeadersText, t],
  );
  const editHeaderError = useMemo(
    () => (editCustomHeadersText.trim() ? parseHeadersText(editCustomHeadersText, t).error : null),
    [editCustomHeadersText, t],
  );
  const importSummary = useMemo(() => detectImportSummary(importContent, t), [importContent, t]);

  return (
    <div className="space-y-4">
      <PageHeader
        title={t("accounts.openCode.pageTitle")}
        description={t("accounts.openCode.pageDesc")}
        titleAdornment={headerSlot}
        hideTitle={Boolean(headerSlot)}
        actionsBelow={Boolean(headerSlot)}
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <Button variant="outline" size="sm" onClick={() => setShowGroupManager(true)}>
              <Sliders className="mr-1.5 size-3.5" /> {t("accounts.openCode.groupManage")}
            </Button>
            <Button variant="outline" size="sm" disabled={syncingAll} onClick={() => void handleSyncAll()}>
              {syncingAll ? <Loader2 className="mr-1.5 size-3.5 animate-spin" /> : <RefreshCw className="mr-1.5 size-3.5" />}
              {t("accounts.openCode.syncAll")}
            </Button>
            <Button variant="outline" size="sm" disabled={exporting} onClick={() => void handleExport()}>
              <Download className="mr-1.5 size-3.5" /> {t("accounts.export")}
            </Button>
            <Button
              size="sm"
              onClick={() => {
                setAddTab("single");
                setShowAddModal(true);
              }}
            >
              <Plus className="mr-1.5 size-3.5" /> {t("accounts.openCode.addAccount")}
            </Button>
          </div>
        }
      />

      {summary && (
        <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-6">
          <CompactStat
            label={t("accounts.openCode.statTotal")}
            value={summary.total}
            tone="neutral"
            active={statusFilter === "all" && modeFilter === "all"}
            onClick={() => {
              setStatusFilter("all");
              setModeFilter("all");
              setPage(1);
            }}
          />
          <CompactStat
            label={t("accounts.openCode.statusNormal")}
            value={summary.normal}
            tone="success"
            active={statusFilter === "normal"}
            onClick={() => {
              setStatusFilter((prev) => (prev === "normal" ? "all" : "normal"));
              setPage(1);
            }}
          />
          <CompactStat
            label={t("accounts.openCode.statusRateLimited")}
            value={summary.rate_limited}
            tone="warning"
            active={statusFilter === "rate_limited"}
            onClick={() => {
              setStatusFilter((prev) => (prev === "rate_limited" ? "all" : "rate_limited"));
              setPage(1);
            }}
          />
          <CompactStat
            label={t("accounts.openCode.statusAbnormal")}
            value={summary.abnormal}
            tone="danger"
            active={statusFilter === "abnormal"}
            onClick={() => {
              setStatusFilter((prev) => (prev === "abnormal" ? "all" : "abnormal"));
              setPage(1);
            }}
          />
          <CompactStat
            label={t("accounts.openCode.goSubscription")}
            value={goCount}
            tone="neutral"
            active={modeFilter === "go"}
            onClick={() => {
              setModeFilter((prev) => (prev === "go" ? "all" : "go"));
              setPage(1);
            }}
          />
          <CompactStat
            label={t("accounts.openCode.zenPayg")}
            value={zenCount}
            tone="neutral"
            active={modeFilter === "zen"}
            onClick={() => {
              setModeFilter((prev) => (prev === "zen" ? "all" : "zen"));
              setPage(1);
            }}
          />
        </div>
      )}

      <Card>
        <CardContent className="space-y-3 p-4">
          <div className="flex flex-wrap items-center gap-2">
            <div className="relative flex-1 min-w-[200px] max-w-sm">
              <Search className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-muted-foreground" />
              <Input
                value={searchInput}
                onChange={(e) => setSearchInput(e.target.value)}
                placeholder={t("accounts.openCode.searchPlaceholder")}
                className="h-8 pl-8 text-xs"
              />
            </div>

            <FilterChipBar
              value={modeFilter}
              onChange={(next) => {
                setModeFilter(next);
                setPage(1);
              }}
              options={[
                { value: "all", label: t("common.all"), count: summary?.total ?? total },
                { value: "go", label: t("accounts.openCode.goSubscription"), count: goCount, dotClassName: "bg-emerald-500" },
                { value: "zen", label: t("accounts.openCode.zenPayg"), count: zenCount, dotClassName: "bg-sky-500" },
              ]}
            />

            <Select
              value={statusFilter}
              onValueChange={(value) => {
                setStatusFilter(value);
                setPage(1);
              }}
              options={STATUS_OPTIONS.map((o) => ({ value: o.value, label: t(o.labelKey) }))}
              compact
              className="w-32"
            />

            <AccountGroupFilterSelect
              groups={openCodeGroups}
              value={groupFilter}
              onChange={(next) => {
                setGroupFilter(next);
                setPage(1);
              }}
            />

            <Button variant="ghost" size="sm" className="h-8 px-2" onClick={() => void loadAccounts()} title={t("common.refresh")}>
              <RefreshCw className={cn("size-3.5", loading && "animate-spin")} />
            </Button>
          </div>

          {selectedIds.size > 0 && (
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-primary/20 bg-primary/5 px-3 py-2 text-xs">
              <span className="font-medium">{t("accounts.openCode.selectedCount", { count: selectedIds.size })}</span>
              <div className="flex flex-wrap items-center gap-1.5">
                <Button size="sm" variant="outline" className="h-7 text-xs" onClick={() => void handleBatchEnabled(true)}>
                  <Power className="mr-1 size-3" /> {t("accounts.enable")}
                </Button>
                <Button size="sm" variant="outline" className="h-7 text-xs" onClick={() => void handleBatchEnabled(false)}>
                  <PowerOff className="mr-1 size-3" /> {t("accounts.openCode.pause")}
                </Button>
                <Button size="sm" variant="outline" className="h-7 text-xs" onClick={() => setShowBatchGroupModal(true)}>
                  <Sliders className="mr-1 size-3" /> {t("accounts.openCode.assignGroup")}
                </Button>
                <Button size="sm" variant="outline" className="h-7 text-xs" onClick={() => void handleExport(Array.from(selectedIds))}>
                  <Download className="mr-1 size-3" /> {t("accounts.openCode.exportSelected")}
                </Button>
                <Button size="sm" variant="destructive" className="h-7 text-xs" onClick={() => void handleBatchDelete()}>
                  <Trash2 className="mr-1 size-3" /> {t("common.delete")}
                </Button>
              </div>
            </div>
          )}

          <StateShell
            loading={loading && accounts.length === 0}
            isEmpty={!loading && accounts.length === 0}
            emptyIcon={<ChannelLogo channel="opencode" size={28} />}
            emptyTitle={t("accounts.openCode.emptyTitle")}
            emptyDescription={t("accounts.openCode.emptyDesc")}
            action={
              <Button
                size="sm"
                onClick={() => {
                  setAddTab("single");
                  setShowAddModal(true);
                }}
              >
                <Plus className="mr-1.5 size-3.5" /> {t("accounts.openCode.addTitle")}
              </Button>
            }
          >
            <div className="overflow-x-auto">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead className="w-9">
                      <input type="checkbox" checked={allSelected} onChange={toggleSelectAll} aria-label={t("accounts.selectAll")} />
                    </TableHead>
                    <TableHead>{t("accounts.openCode.colAccountMode")}</TableHead>
                    <TableHead>{t("accounts.openCode.colStatus")}</TableHead>
                    <TableHead>{t("accounts.openCode.colUsage")}</TableHead>
                    <TableHead>{t("accounts.openCode.colModels")}</TableHead>
                    <TableHead>{t("accounts.openCode.colProxy")}</TableHead>
                    <TableHead className="text-right">{t("common.actions")}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {accounts.map((acc) => {
                    const checked = selectedIds.has(acc.id);
                    const mode: OpenCodeMode = acc.opencode_mode === "zen" ? "zen" : "go";
                    const explicitModels = acc.models?.length ?? 0;
                    const catalogModels = acc.opencode_catalog_models?.length ?? 0;
                    const customRuleCount = acc.opencode_protocol_rules?.length ?? 0;
                    return (
                      <TableRow
                        key={acc.id}
                        onClick={(event) => {
                          if (
                            event.target instanceof Element &&
                            event.target.closest(
                              'button, a, input, label, [role="menuitem"], [role="menu"]',
                            )
                          ) {
                            return;
                          }
                          setDetailAccount(acc);
                        }}
                        className={cn(
                          "relative cursor-pointer transition-colors",
                          detailAccount?.id === acc.id && "bg-primary/[0.05]",
                          accountStateTableRowClass(acc),
                        )}
                      >
                        <TableCell>
                          <input
                            type="checkbox"
                            checked={checked}
                            onChange={() => {
                              setSelectedIds((prev) => {
                                const next = new Set(prev);
                                if (next.has(acc.id)) next.delete(acc.id);
                                else next.add(acc.id);
                                return next;
                              });
                            }}
                          />
                        </TableCell>
                        <TableCell>
                          <div className="flex items-start gap-2">
                            <ChannelLogo channel="opencode" size={16} className="mt-0.5 shrink-0" />
                            <div className="min-w-0">
                              <div className="flex flex-wrap items-center gap-1.5">
                                <button
                                  type="button"
                                  onClick={() => setDetailAccount(acc)}
                                  className="truncate font-medium text-foreground hover:underline"
                                >
                                  {accountLabel(acc)}
                                </button>
                                <span
                                  className={cn(
                                    "inline-flex items-center rounded px-1.5 py-0.5 text-[10px] font-semibold uppercase",
                                    mode === "go"
                                      ? "bg-emerald-500/15 text-emerald-700 dark:text-emerald-300"
                                      : "bg-sky-500/15 text-sky-700 dark:text-sky-300",
                                  )}
                                >
                                  {mode === "go" ? t("accounts.openCode.goSubscription") : t("accounts.openCode.zenPayg")}
                                </span>
                              </div>
                              {acc.base_url ? (
                                <div className="truncate font-mono text-[11px] text-muted-foreground" title={acc.base_url}>
                                  {acc.base_url}
                                </div>
                              ) : null}
                            </div>
                          </div>
                        </TableCell>
                        <TableCell>
                          <StatusBadge status={getAccountStatusBadgeStatus(acc)} />
                        </TableCell>
                        <TableCell>
                          <OpenCodeUsageCell account={acc} />
                        </TableCell>
                        <TableCell>
                          <div className="space-y-0.5 text-xs">
                            <div className="text-foreground/90">
                              {explicitModels > 0
                                ? t("accounts.openCode.allowlistCount", { count: explicitModels })
                                : catalogModels > 0
                                  ? t("accounts.openCode.catalogCount", { count: catalogModels })
                                  : t("accounts.openCode.defaultCatalog")}
                            </div>
                            <div className="text-[11px] text-muted-foreground">
                              {customRuleCount > 0 ? t("accounts.openCode.customRuleCount", { count: customRuleCount }) : t("accounts.openCode.builtinRouting", { mode: mode === "zen" ? "Zen" : "Go" })}
                            </div>
                          </div>
                        </TableCell>
                        <TableCell>
                          <AccountProxyBadge
                            account={acc}
                            ctx={proxyBindingContext}
                            onClick={() => setQuickProxyAccount(acc)}
                          />
                        </TableCell>
                        <TableCell className="text-right">
                          <div className="inline-flex items-center justify-end gap-1">
                            <Button
                              variant="ghost"
                              size="icon"
                              className="h-7 w-7"
                              disabled={syncingId === acc.id}
                              title={t("accounts.openCode.syncModelsUsage")}
                              onClick={() => void handleSyncOne(acc)}
                            >
                              <RefreshCw className={cn("size-3.5", syncingId === acc.id && "animate-spin")} />
                            </Button>
                            <Button
                              variant="ghost"
                              size="icon"
                              className="h-7 w-7"
                              title={t("accounts.openCode.testConnection")}
                              onClick={() => setTestingAccount(acc)}
                            >
                              <Zap className="size-3.5" />
                            </Button>
                            <Button
                              variant="ghost"
                              size="icon"
                              className="h-7 w-7"
                              title={t("accounts.openCode.editConfig")}
                              onClick={() => void openEditModal(acc)}
                            >
                              <Pencil className="size-3.5" />
                            </Button>
                            <Button
                              variant="ghost"
                              size="icon"
                              className="h-7 w-7"
                              title={acc.enabled ? t("accounts.openCode.pauseScheduling") : t("accounts.openCode.resumeScheduling")}
                              onClick={() => void handleToggleEnabled(acc)}
                            >
                              {acc.enabled ? <PowerOff className="size-3.5 text-amber-600" /> : <Power className="size-3.5 text-emerald-600" />}
                            </Button>
                            <Button
                              variant="ghost"
                              size="icon"
                              className="h-7 w-7 text-muted-foreground hover:text-destructive"
                              title={t("common.delete")}
                              onClick={() => void handleDeleteOne(acc)}
                            >
                              <Trash2 className="size-3.5" />
                            </Button>
                          </div>
                        </TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
            </div>
          </StateShell>

          {total > 0 && (
            <Pagination
              page={page}
              totalPages={totalPages}
              totalItems={total}
              pageSize={pageSize}
              pageSizeOptions={DEFAULT_PAGE_SIZE_OPTIONS}
              onPageChange={setPage}
              onPageSizeChange={(size) => {
                setPageSize(size);
                setPage(1);
              }}
            />
          )}
        </CardContent>
      </Card>

      {/* 添加 / 批量导入弹窗 */}
      <Modal
        show={showAddModal}
        onClose={() => {
          if (!addSubmitting) setShowAddModal(false);
        }}
        title={
          <span className="inline-flex items-center gap-2.5">
            <span className="inline-flex size-7 shrink-0 items-center justify-center rounded-lg border border-border/80 bg-muted/50 shadow-2xs">
              <ChannelLogo channel="opencode" size={16} />
            </span>
            <span>{t("accounts.openCode.addTitle")}</span>
          </span>
        }
        contentClassName="sm:max-w-[680px]"
        bodyClassName="space-y-4 py-4"
        footer={
          <div className="flex w-full flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
            <label className="flex cursor-pointer items-center gap-2.5 select-none">
              <Switch
                checked={addTab === "single" ? addAutoSync : importAutoSync}
                onCheckedChange={(checked) => {
                  if (addTab === "single") setAddAutoSync(checked);
                  else setImportAutoSync(checked);
                }}
                disabled={addSubmitting}
              />
              <span className="text-xs text-muted-foreground">
                {addTab === "single"
                  ? (addMode === "go" ? t("accounts.openCode.autoSyncAddGo") : t("accounts.openCode.autoSyncAdd"))
                  : t("accounts.openCode.autoSyncImport")}
              </span>
            </label>
            <div className="flex items-center justify-end gap-2">
              <Button variant="outline" size="sm" disabled={addSubmitting} onClick={() => setShowAddModal(false)}>
                {t("common.cancel")}
              </Button>
              {addTab === "single" ? (
                <Button size="sm" disabled={addSubmitting || addModels?.length === 0} onClick={() => void handleAddSingle()}>
                  {addSubmitting ? <Loader2 className="mr-1.5 size-3.5 animate-spin" /> : null}
                  {t("accounts.openCode.saveAndAdd")}
                </Button>
              ) : (
                <Button size="sm" disabled={addSubmitting} onClick={() => void handleBatchImport()}>
                  {addSubmitting ? <Loader2 className="mr-1.5 size-3.5 animate-spin" /> : null}
                  {t("accounts.openCode.startImport")}
                </Button>
              )}
            </div>
          </div>
        }
      >
        <SegmentedTabs
          size="sm"
          className="w-full"
          value={addTab}
          onValueChange={(value) => setAddTab(value as "single" | "import")}
          tabs={[
            {
              value: "single",
              label: (
                <>
                  <KeyRound className="size-3.5" />
                  <span>{t("accounts.openCode.tabSingle")}</span>
                </>
              ),
            },
            {
              value: "import",
              label: (
                <>
                  <Upload className="size-3.5" />
                  <span>{t("accounts.openCode.tabImport")}</span>
                </>
              ),
            },
          ]}
        />

        {addTab === "single" ? (
          <div className="space-y-4">
            {/* 基础凭据 */}
            <section className="space-y-3.5 rounded-xl border border-border/75 bg-card p-4 shadow-2xs">
              <div>
                <FieldLabel>{t("accounts.openCode.accessMode")}</FieldLabel>
                <OpenCodeModeCards value={addMode} onChange={setAddMode} disabled={addSubmitting} />
              </div>

              <div>
                <FieldLabel required hint={t("accounts.openCode.apiKeyHint")}>
                  API Key
                </FieldLabel>
                <div className="relative">
                  <Input
                    type={showAddAPIKey ? "text" : "password"}
                    value={addAPIKey}
                    onChange={(e) => setAddAPIKey(e.target.value)}
                    placeholder="sk-..."
                    autoComplete="off"
                    className="h-9 pr-9 font-mono text-xs"
                  />
                  <button
                    type="button"
                    tabIndex={-1}
                    onClick={() => setShowAddAPIKey((prev) => !prev)}
                    aria-label={showAddAPIKey ? t("accounts.openCode.hideApiKey") : t("accounts.openCode.showApiKey")}
                    className="absolute inset-y-0 right-0 flex w-9 items-center justify-center text-muted-foreground transition-colors hover:text-foreground"
                  >
                    {showAddAPIKey ? <EyeOff className="size-3.5" /> : <Eye className="size-3.5" />}
                  </button>
                </div>
              </div>

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <div>
                  <FieldLabel optional>{t("common.name")}</FieldLabel>
                  <Input
                    value={addName}
                    onChange={(e) => setAddName(e.target.value)}
                    placeholder={t("accounts.openCode.namePlaceholder")}
                    className="h-9 text-xs"
                  />
                </div>
                <div>
                  <FieldLabel optional>{t("accounts.openCode.noteEmail")}</FieldLabel>
                  <Input
                    value={addEmail}
                    onChange={(e) => setAddEmail(e.target.value)}
                    placeholder="user@example.com"
                    className="h-9 text-xs"
                  />
                </div>
              </div>
            </section>

            {/* 网络代理 */}
            <section className="space-y-2.5 rounded-xl border border-border/75 bg-card p-4 shadow-2xs">
              <div className="flex items-center justify-between gap-2">
                <div className="flex items-center gap-2 text-xs font-semibold text-foreground">
                  <Globe className="size-3.5 text-muted-foreground" />
                  <span>{t("accounts.openCode.networkProxy")}</span>
                  <span className="font-normal text-muted-foreground/80">{t("accounts.openCode.optional")}</span>
                </div>
                <span className="text-[11px] text-muted-foreground">{t("accounts.openCode.proxyHint")}</span>
              </div>
              <ProxyField value={addProxyURL} onChange={setAddProxyURL} proxies={proxies} label="" />
            </section>

            <section className="rounded-xl border border-border/75 bg-card p-4 shadow-2xs">
              <OpenCodeModelPicker mode={addMode} apiKey={addAPIKey} baseURL={addBaseURL}
                proxyURL={addProxyURL} headersText={addCustomHeadersText} disabled={addSubmitting}
                value={addModels} onChange={setAddModels} />
            </section>

            {/* 高级配置（可折叠） */}
            <section className="overflow-hidden rounded-xl border border-border/75 bg-card shadow-2xs">
              <button
                type="button"
                onClick={() => setShowAddAdvanced((prev) => !prev)}
                aria-expanded={showAddAdvanced}
                className="flex w-full items-center justify-between gap-3 px-4 py-3 text-left transition-colors hover:bg-muted/30"
              >
                <div className="flex min-w-0 items-center gap-2.5">
                  <SlidersHorizontal className="size-3.5 shrink-0 text-muted-foreground" />
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="text-xs font-semibold text-foreground">{t("accounts.openCode.advanced")}</span>
                      {addAdvancedCount > 0 ? (
                        <span className="inline-flex items-center rounded-full bg-primary/10 px-2 py-0.5 text-[10px] font-medium text-primary">
                          {t("accounts.openCode.advancedCustomized", { count: addAdvancedCount })}
                        </span>
                      ) : (
                        <span className="text-[11px] text-muted-foreground">
                          {t("accounts.openCode.advancedSummary")}
                        </span>
                      )}
                    </div>
                  </div>
                </div>
                <ChevronDown
                  className={cn(
                    "size-4 shrink-0 text-muted-foreground transition-transform duration-200",
                    showAddAdvanced && "rotate-180",
                  )}
                />
              </button>

              {showAddAdvanced && (
                <div className="space-y-4 border-t border-border/70 bg-muted/10 px-4 py-4">
                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                    <div>
                      <FieldLabel optional>{t("accounts.openCode.customBaseUrl")}</FieldLabel>
                      <Input
                        value={addBaseURL}
                        onChange={(e) => setAddBaseURL(e.target.value)}
                        placeholder={addMode === "zen" ? DEFAULT_ZEN_BASE_URL : DEFAULT_GO_BASE_URL}
                        className="h-9 font-mono text-xs"
                      />
                    </div>
                    <div>
                      <FieldLabel optional>Anthropic Base URL</FieldLabel>
                      <Input
                        value={addAnthropicBaseURL}
                        onChange={(e) => setAddAnthropicBaseURL(e.target.value)}
                        placeholder={addMode === "zen" ? DEFAULT_ZEN_ANTHROPIC_URL : DEFAULT_GO_ANTHROPIC_URL}
                        className="h-9 font-mono text-xs"
                      />
                    </div>
                  </div>

                  <ProtocolRulesEditor mode={addMode} rules={addProtocolRules} onChange={setAddProtocolRules} />

                  <div>
                    <FieldLabel optional hint={t("accounts.openCode.headersHintAdd")}>
                      {t("accounts.openCode.customHeaders")}
                    </FieldLabel>
                    <Input
                      value={addCustomHeadersText}
                      onChange={(e) => setAddCustomHeadersText(e.target.value)}
                      placeholder='{"User-Agent": "opencode/1.19.6"}'
                      aria-invalid={Boolean(addHeaderError)}
                      className="h-9 font-mono text-xs"
                    />
                    {addHeaderError ? (
                      <p className="mt-1 text-[11px] text-destructive">{addHeaderError}</p>
                    ) : null}
                  </div>
                </div>
              )}
            </section>
          </div>
        ) : (
          <div className="space-y-4">
            {/* 默认接入模式 */}
            <section className="space-y-2.5 rounded-xl border border-border/75 bg-card p-4 shadow-2xs">
              <FieldLabel hint={t("accounts.openCode.defaultModeHint")}>{t("accounts.openCode.defaultMode")}</FieldLabel>
              <OpenCodeModeCards value={importMode} onChange={setImportMode} disabled={addSubmitting} />
            </section>

            {/* 导入内容 */}
            <section className="space-y-2.5 rounded-xl border border-border/75 bg-card p-4 shadow-2xs">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-2">
                  <label className="text-xs font-semibold text-foreground">{t("accounts.openCode.importContent")}</label>
                  {importSummary ? (
                    <span className="inline-flex items-center rounded-md bg-muted px-2 py-0.5 font-mono text-[10px] font-medium text-muted-foreground">
                      {importSummary}
                    </span>
                  ) : null}
                </div>
                <div className="flex items-center gap-1.5">
                  <input
                    ref={importFileRef}
                    type="file"
                    accept=".json,.txt"
                    className="hidden"
                    onChange={(e) => void handleImportFileChange(e)}
                  />
                  {importContent.trim() ? (
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      className="h-7 px-2 text-[11px] text-muted-foreground hover:text-foreground"
                      onClick={() => setImportContent("")}
                    >
                      {t("accounts.openCode.clear")}
                    </Button>
                  ) : null}
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    className="h-7 px-2.5 text-xs"
                    onClick={() => importFileRef.current?.click()}
                  >
                    <FolderOpen className="mr-1.5 size-3.5" /> {t("accounts.openCode.chooseFile")}
                  </Button>
                </div>
              </div>

              <textarea
                value={importContent}
                onChange={(e) => setImportContent(e.target.value)}
                className={TEXTAREA_CLASS}
                placeholder={t("accounts.openCode.importPlaceholder")}
              />

              <div className="flex flex-wrap items-center gap-1.5 text-[11px] text-muted-foreground">
                <span className="text-muted-foreground/80">{t("accounts.openCode.supportedFormats")}</span>
                <span className="rounded-md border border-border/60 bg-muted/40 px-2 py-0.5">{t("accounts.openCode.formatLines")}</span>
                <span className="rounded-md border border-border/60 bg-muted/40 px-2 py-0.5">{t("accounts.openCode.formatExport")}</span>
                <span className="rounded-md border border-border/60 bg-muted/40 px-2 py-0.5">
                  Sub2API JSON (<code className="font-mono text-[10px]">opencode_go</code>)
                </span>
              </div>
            </section>

            {/* 默认代理与端点 */}
            <section className="space-y-3.5 rounded-xl border border-border/75 bg-card p-4 shadow-2xs">
              <div className="flex items-center justify-between gap-2">
                <div className="flex items-center gap-2 text-xs font-semibold text-foreground">
                  <Globe className="size-3.5 text-muted-foreground" />
                  <span>{t("accounts.openCode.defaultProxyEndpoint")}</span>
                  <span className="font-normal text-muted-foreground/80">{t("accounts.openCode.optional")}</span>
                </div>
                <span className="text-[11px] text-muted-foreground">{t("accounts.openCode.defaultProxyHint")}</span>
              </div>
              <ProxyField value={importProxyURL} onChange={setImportProxyURL} proxies={proxies} label="" />
              <div>
                <FieldLabel optional>{t("accounts.openCode.defaultBaseUrl")}</FieldLabel>
                <Input
                  value={importBaseURL}
                  onChange={(e) => setImportBaseURL(e.target.value)}
                  placeholder={importMode === "zen" ? DEFAULT_ZEN_BASE_URL : DEFAULT_GO_BASE_URL}
                  className="h-9 font-mono text-xs"
                />
              </div>
            </section>
          </div>
        )}
      </Modal>

      {/* 编辑弹窗：OpenCode 专属双栏网关路由工作台 */}
      <Modal
        show={Boolean(editingAccount)}
        onClose={() => {
          if (!editSaving) closeEditModal();
        }}
        title={
          editingAccount ? (
            <div className="flex items-center gap-3">
              <span
                className={cn(
                  "flex size-9 shrink-0 items-center justify-center overflow-hidden rounded-xl border shadow-2xs",
                  editMode === "zen"
                    ? "border-sky-500/30 bg-sky-500/10"
                    : "border-emerald-500/30 bg-emerald-500/10",
                )}
              >
                <ChannelLogo channel="opencode" size={20} />
              </span>
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-base font-semibold tracking-tight text-foreground">
                    {t("accounts.openCode.editTitle")}
                  </span>
                  <span className="inline-flex items-center rounded-md border border-border/80 bg-muted/60 px-1.5 py-0.5 font-mono text-[11px] font-medium text-muted-foreground">
                    ID {editingAccount.id}
                  </span>
                  <span
                    className={cn(
                      "inline-flex items-center rounded-md px-1.5 py-0.5 text-[11px] font-semibold ring-1 ring-inset",
                      editMode === "zen"
                        ? "bg-sky-500/12 text-sky-700 ring-sky-500/25 dark:text-sky-300"
                        : "bg-emerald-500/12 text-emerald-700 ring-emerald-500/25 dark:text-emerald-300",
                    )}
                  >
                    {editMode === "zen" ? t("accounts.openCode.zenGateway") : t("accounts.openCode.goGateway")}
                  </span>
                </div>
                <p className="mt-0.5 truncate text-xs font-normal text-muted-foreground">
                  {accountLabel(editingAccount)}
                </p>
              </div>
            </div>
          ) : (
            t("accounts.openCode.editAccount")
          )
        }
        contentClassName="sm:max-w-[980px]"
        bodyClassName="flex flex-col overflow-hidden p-0 sm:p-0"
        footer={
          !editLoading ? (
            <div className="flex w-full items-center justify-between gap-3">
              <div className="min-w-0 text-xs">
                {editHeaderError ? (
                  <span className="inline-flex items-center gap-1.5 font-medium text-destructive">
                    <AlertTriangle className="size-3.5 shrink-0" />
                    <span className="truncate">{editHeaderError}</span>
                  </span>
                ) : editModels?.length === 0 ? (
                  <span className="inline-flex items-center gap-1.5 font-medium text-destructive">
                    <AlertTriangle className="size-3.5 shrink-0" />
                    <span className="truncate">{t("accounts.openCode.selectAtLeastOneModel")}</span>
                  </span>
                ) : (
                  <span className="hidden truncate text-muted-foreground sm:inline">
                    {t("accounts.openCode.editFooterHint")}
                  </span>
                )}
              </div>
              <div className="flex shrink-0 items-center gap-2">
                <Button variant="outline" disabled={editSaving} onClick={closeEditModal}>
                  {t("common.cancel")}
                </Button>
                <Button
                  disabled={editSaving || Boolean(editHeaderError) || editModels?.length === 0}
                  onClick={() => void handleSaveEdit()}
                >
                  {editSaving ? <Loader2 className="size-3.5 animate-spin" /> : null}
                  {t("accounts.openCode.saveChanges")}
                </Button>
              </div>
            </div>
          ) : undefined
        }
      >
        {editLoading ? (
          <div className="flex min-h-56 items-center justify-center gap-2 p-6 text-sm text-muted-foreground">
            <Loader2 className="size-4 animate-spin" /> {t("accounts.openCode.loadingConfig")}
          </div>
        ) : (
          <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
            {/* 顶部实时请求路由链路条 */}
            <div
              className={cn(
                "shrink-0 border-b border-border/70 px-5 py-2.5 sm:px-6",
                editMode === "zen"
                  ? "bg-gradient-to-r from-sky-500/[0.07] via-muted/25 to-background"
                  : "bg-gradient-to-r from-emerald-500/[0.07] via-muted/25 to-background",
              )}
            >
              <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
                <span className="inline-flex items-center gap-1.5 rounded-lg border border-border/80 bg-background px-2.5 py-1 font-medium text-foreground shadow-2xs">
                  <span
                    className={cn(
                      "size-1.5 rounded-full",
                      editMode === "zen" ? "bg-sky-500" : "bg-emerald-500",
                    )}
                  />
                  <span>{editMode === "zen" ? t("accounts.openCode.zenPayg") : t("accounts.openCode.goSubscription")}</span>
                </span>
                <ArrowRight className="size-3 text-muted-foreground/70" />
                <span className="inline-flex items-center gap-1.5 rounded-lg border border-border/80 bg-background px-2.5 py-1 font-mono text-foreground shadow-2xs">
                  <Sparkles className="size-3 text-primary" />
                  <span>
                    {editModels === null
                      ? t("accounts.openCode.allModels")
                      : editModels.length === 0
                        ? t("accounts.openCode.noModelsSelected")
                        : t("accounts.openCode.allowlistN", { count: editModels.length })}
                  </span>
                </span>
                <ArrowRight className="size-3 text-muted-foreground/70" />
                <span className="inline-flex items-center gap-1.5 rounded-lg border border-border/80 bg-background px-2.5 py-1 font-mono text-foreground shadow-2xs">
                  <Network className="size-3 text-primary" />
                  <span>
                    {editProtocolRules.length > 0
                      ? t("accounts.openCode.customRoutes", { count: editProtocolRules.length })
                      : t("accounts.openCode.builtinRoutes", { mode: editMode === "zen" ? "Zen" : "Go" })}
                  </span>
                </span>
                <ArrowRight className="size-3 text-muted-foreground/70" />
                <span className="inline-flex items-center gap-1.5 rounded-lg border border-border/80 bg-background px-2.5 py-1 text-foreground shadow-2xs">
                  <Globe className="size-3 text-muted-foreground" />
                  <span className="max-w-[160px] truncate font-mono">
                    {editProxyURL.trim() ? t("accounts.openCode.viaProxy") : t("accounts.openCode.directUpstream")}
                  </span>
                </span>
                <span className="ml-auto hidden items-center gap-1.5 rounded-lg border border-border/70 bg-muted/40 px-2.5 py-1 text-muted-foreground lg:inline-flex">
                  <ShieldCheck className="size-3 text-primary" />
                  <span>
                    {editAllowedKeyIDs.length > 0
                      ? t("accounts.openCode.restrictedKeys", { count: editAllowedKeyIDs.length })
                      : t("accounts.openCode.allKeysAllowed")}
                  </span>
                </span>
              </div>
            </div>

            {/* 非对称双栏工作台：左栏连接与边界（360px），右栏模型与路由引擎（自适应） */}
            <div className="grid min-h-0 flex-1 grid-cols-1 divide-y divide-border/70 overflow-y-auto lg:grid-cols-[360px_minmax(0,1fr)] lg:divide-x lg:divide-y-0 lg:overflow-hidden">
              {/* 左栏：网关身份、双端点与访问边界 */}
              <div className="space-y-4 bg-muted/15 p-5 lg:min-h-0 lg:overflow-y-auto">
                <section className="space-y-3 rounded-xl border border-border/75 bg-card p-3.5 shadow-2xs">
                  <div className="flex items-center gap-2 text-xs font-semibold uppercase tracking-wider text-muted-foreground">
                    <UserRound className="size-3.5 text-primary" />
                    <span>{t("accounts.openCode.modeIdentity")}</span>
                  </div>
                  <OpenCodeModeCards value={editMode} onChange={setEditMode} disabled={editSaving} />
                  <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2 lg:grid-cols-1">
                    <div>
                      <FieldLabel>{t("common.name")}</FieldLabel>
                      <Input value={editName} onChange={(e) => setEditName(e.target.value)} className="h-9 text-xs" />
                    </div>
                    <div>
                      <FieldLabel optional>{t("accounts.openCode.noteEmail")}</FieldLabel>
                      <Input value={editEmail} onChange={(e) => setEditEmail(e.target.value)} className="h-9 text-xs" />
                    </div>
                  </div>
                  <div className="border-t border-border/50 pt-2.5">
                    <FieldLabel optional hint={t("accounts.openCode.keepUnchangedHint")}>
                      {t("accounts.openCode.replaceApiKey")}
                    </FieldLabel>
                    <div className="relative">
                      <Input
                        type={showEditAPIKey ? "text" : "password"}
                        value={editAPIKey}
                        onChange={(e) => setEditAPIKey(e.target.value)}
                        placeholder={t("accounts.openCode.leaveBlankNoChange")}
                        autoComplete="off"
                        className="h-9 pr-9 font-mono text-xs"
                      />
                      <button
                        type="button"
                        tabIndex={-1}
                        onClick={() => setShowEditAPIKey((prev) => !prev)}
                        aria-label={showEditAPIKey ? t("accounts.openCode.hideApiKey") : t("accounts.openCode.showApiKey")}
                        className="absolute inset-y-0 right-0 flex w-9 items-center justify-center text-muted-foreground transition-colors hover:text-foreground"
                      >
                        {showEditAPIKey ? <EyeOff className="size-3.5" /> : <Eye className="size-3.5" />}
                      </button>
                    </div>
                  </div>
                </section>

                <section className="space-y-3 rounded-xl border border-border/75 bg-card p-3.5 shadow-2xs">
                  <div className="flex items-center gap-2 text-xs font-semibold uppercase tracking-wider text-muted-foreground">
                    <Globe className="size-3.5 text-primary" />
                    <span>{t("accounts.openCode.endpointsProxy")}</span>
                  </div>
                  <div className="space-y-2.5">
                    <div>
                      <FieldLabel optional hint="OpenAI / Responses">
                        Base URL
                      </FieldLabel>
                      <Input
                        value={editBaseURL}
                        onChange={(e) => setEditBaseURL(e.target.value)}
                        placeholder={editMode === "zen" ? DEFAULT_ZEN_BASE_URL : DEFAULT_GO_BASE_URL}
                        className="h-9 font-mono text-xs"
                      />
                    </div>
                    <div>
                      <FieldLabel optional hint="Anthropic Messages">
                        Anthropic Base URL
                      </FieldLabel>
                      <Input
                        value={editAnthropicBaseURL}
                        onChange={(e) => setEditAnthropicBaseURL(e.target.value)}
                        placeholder={editMode === "zen" ? DEFAULT_ZEN_ANTHROPIC_URL : DEFAULT_GO_ANTHROPIC_URL}
                        className="h-9 font-mono text-xs"
                      />
                    </div>
                  </div>
                  <div className="border-t border-border/50 pt-2.5">
                    <ProxyField value={editProxyURL} onChange={setEditProxyURL} proxies={proxies} label="" />
                  </div>
                </section>

                <section className="space-y-3 rounded-xl border border-border/75 bg-card p-3.5 shadow-2xs">
                  <div className="flex items-center gap-2 text-xs font-semibold uppercase tracking-wider text-muted-foreground">
                    <FolderOpen className="size-3.5 text-primary" />
                    <span>{t("accounts.openCode.groupsAccess")}</span>
                  </div>
                  <div className="space-y-2.5">
                    <div>
                      <FieldLabel>{t("accounts.openCode.groups")}</FieldLabel>
                      <AccountGroupMultiSelect
                        groups={openCodeGroups}
                        value={editGroupIDs}
                        onChange={setEditGroupIDs}
                        placeholder={t("accounts.groupsPlaceholder")}
                        emptyLabel={t("accounts.openCode.noGroups")}
                        selectedLabel={t("accounts.openCode.selectedGroups", { count: editGroupIDs.length })}
                      />
                    </div>
                    <div>
                      <FieldLabel optional hint={t("accounts.openCode.blankNoLimit")}>
                        {t("accounts.openCode.restrictApiKeys")}
                      </FieldLabel>
                      <APIKeyMultiSelect
                        options={apiKeys}
                        value={editAllowedKeyIDs}
                        disabled={false}
                        onChange={setEditAllowedKeyIDs}
                        allLabel={t("accounts.openCode.allApiKeys")}
                        selectedLabel={t("accounts.openCode.selectedKeys", { count: editAllowedKeyIDs.length })}
                        placeholder={t("accounts.openCode.selectAllowedKeys")}
                        emptyLabel={t("accounts.openCode.noApiKeys")}
                        emptyHint={t("accounts.openCode.noApiKeysHint")}
                      />
                    </div>
                  </div>
                </section>
              </div>

              {/* 右栏：模型目录、协议分流引擎与高级覆盖 */}
              <div className="space-y-4 p-5 lg:min-h-0 lg:overflow-y-auto">
                <section className="space-y-3 rounded-xl border border-border/75 bg-card p-4 shadow-2xs">
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex items-center gap-2 text-sm font-semibold text-foreground">
                      <span className="flex size-6 items-center justify-center rounded-md bg-primary/10 text-primary">
                        <Sparkles className="size-3.5" />
                      </span>
                      <span>{t("accounts.openCode.upstreamCatalog")}</span>
                    </div>
                    <span className="rounded-md bg-muted px-2 py-0.5 font-mono text-[11px] font-medium text-muted-foreground">
                      {editModels === null ? t("accounts.openCode.allowAll") : t("accounts.openCode.selectedModels", { count: editModels.length })}
                    </span>
                  </div>
                  <OpenCodeModelPicker
                    account={editingAccount}
                    mode={editMode}
                    apiKey={editAPIKey}
                    baseURL={editBaseURL}
                    proxyURL={editProxyURL}
                    headersText={editCustomHeadersText}
                    disabled={editSaving}
                    value={editModels}
                    onChange={setEditModels}
                  />
                </section>

                <section className="rounded-xl border border-border/75 bg-card p-4 shadow-2xs">
                  <ProtocolRulesEditor
                    mode={editMode}
                    rules={editProtocolRules}
                    onChange={setEditProtocolRules}
                  />
                </section>

                <section className="space-y-3 rounded-xl border border-border/75 bg-card p-4 shadow-2xs">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-2 text-sm font-semibold text-foreground">
                      <span className="flex size-6 items-center justify-center rounded-md bg-primary/10 text-primary">
                        <ArrowRightLeft className="size-3.5" />
                      </span>
                      <span>{t("accounts.openCode.advancedOverrides")}</span>
                    </div>
                    <div className="inline-flex rounded-lg border border-border/70 bg-muted/45 p-0.5 text-xs">
                      <button
                        type="button"
                        onClick={() => setEditAdvancedTab("mapping")}
                        className={cn(
                          "rounded-md px-2.5 py-1 font-medium transition-all",
                          editAdvancedTab === "mapping"
                            ? "bg-background font-semibold text-foreground shadow-2xs ring-1 ring-border/60"
                            : "text-muted-foreground hover:text-foreground",
                        )}
                      >
                        {t("accounts.openCode.modelMapping")}
                      </button>
                      <button
                        type="button"
                        onClick={() => setEditAdvancedTab("headers")}
                        className={cn(
                          "inline-flex items-center gap-1.5 rounded-md px-2.5 py-1 font-medium transition-all",
                          editAdvancedTab === "headers"
                            ? "bg-background font-semibold text-foreground shadow-2xs ring-1 ring-border/60"
                            : "text-muted-foreground hover:text-foreground",
                        )}
                      >
                        <span>{t("accounts.openCode.customHeaders")}</span>
                        {editHeaderError ? (
                          <span className="size-1.5 rounded-full bg-destructive" />
                        ) : null}
                      </button>
                    </div>
                  </div>

                  {editAdvancedTab === "mapping" ? (
                    <div className="space-y-1.5">
                      <FieldLabel optional hint={t("accounts.openCode.mappingHint")}>
                        {t("accounts.openCode.accountModelMapping")}
                      </FieldLabel>
                      <Input
                        value={editModelMapping}
                        onChange={(e) => setEditModelMapping(e.target.value)}
                        placeholder='{"gpt-4o": "glm-5.3", "claude-sonnet-4-5": "kimi-k2.5"}'
                        className="h-9 font-mono text-xs"
                      />
                    </div>
                  ) : (
                    <div className="space-y-1.5">
                      <FieldLabel optional hint={t("accounts.openCode.headersHintEdit")}>
                        {t("accounts.openCode.customHeaders")}
                      </FieldLabel>
                      <textarea
                        value={editCustomHeadersText}
                        onChange={(e) => setEditCustomHeadersText(e.target.value)}
                        aria-invalid={Boolean(editHeaderError)}
                        className="flex min-h-[88px] w-full resize-y rounded-lg border border-input bg-background px-3 py-2 font-mono text-xs leading-relaxed shadow-2xs transition-colors focus-visible:border-ring focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 dark:bg-input/30"
                        placeholder='{"User-Agent": "opencode/1.19.6"}'
                      />
                      {editHeaderError ? (
                        <p className="text-[11px] text-destructive">{editHeaderError}</p>
                      ) : null}
                    </div>
                  )}
                </section>
              </div>
            </div>
          </div>
        )}
      </Modal>

      {testingAccount && (
        <TestConnectionModal
          account={testingAccount}
          onClose={() => setTestingAccount(null)}
          onSettled={() => void loadAccounts()}
        />
      )}

      {detailAccount && (() => {
        const liveDetailAccount =
          accounts.find((item) => item.id === detailAccount.id) ?? detailAccount;
        const detailMode: OpenCodeMode =
          liveDetailAccount.opencode_mode === "zen" ? "zen" : "go";
        const detailRules =
          (liveDetailAccount.opencode_protocol_rules?.length ?? 0) > 0
            ? liveDetailAccount.opencode_protocol_rules!
            : detailMode === "zen"
              ? DEFAULT_ZEN_RULES
              : DEFAULT_GO_RULES;
        return (
        <AccountDetailSheet
          account={liveDetailAccount}
          groups={(liveDetailAccount.group_ids ?? []).map((id) => groupMap.get(id)).filter(Boolean) as AccountGroup[]}
          availableGroups={groups}
          onConfigSaved={() => void loadAccounts()}
          refreshing={syncingId === liveDetailAccount.id}
          usageSlot={<OpenCodeUsageCell account={liveDetailAccount} />}
          providerSlot={
            <section className="space-y-2.5">
              <div className="flex items-center justify-between gap-2">
                <h3 className="text-[11px] font-semibold uppercase tracking-wide text-muted-foreground">
                  {t("accounts.openCode.detailTitle")}
                </h3>
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  className="h-7 text-[11px]"
                  disabled={syncingId === liveDetailAccount.id}
                  onClick={() => void handleSyncOne(liveDetailAccount)}
                >
                  <RefreshCw
                    className={cn(
                      "size-3",
                      syncingId === liveDetailAccount.id && "animate-spin",
                    )}
                  />
                  {t("accounts.openCode.syncModelsUsage")}
                </Button>
              </div>
              <div
                className={cn(
                  "space-y-3 rounded-xl border p-3 text-xs",
                  detailMode === "zen"
                    ? "border-sky-500/25 bg-sky-500/[0.04]"
                    : "border-emerald-500/25 bg-emerald-500/[0.04]",
                )}
              >
                <div className="grid grid-cols-2 gap-2">
                  <div className="rounded-lg border border-border/70 bg-background/80 px-2.5 py-2">
                    <div className="text-[10px] text-muted-foreground">{t("accounts.openCode.accessMode")}</div>
                    <div className="mt-0.5 font-semibold text-foreground">
                      {detailMode === "zen" ? t("accounts.openCode.zenGateway") : t("accounts.openCode.goGateway")}
                    </div>
                  </div>
                  <div className="rounded-lg border border-border/70 bg-background/80 px-2.5 py-2">
                    <div className="text-[10px] text-muted-foreground">{t("accounts.openCode.modelCatalog")}</div>
                    <div className="mt-0.5 font-mono font-semibold text-foreground">
                      {(liveDetailAccount.models?.length ?? 0) > 0
                        ? t("accounts.openCode.allowlistN", { count: liveDetailAccount.models?.length ?? 0 })
                        : (liveDetailAccount.opencode_catalog_models?.length ?? 0) > 0
                          ? t("accounts.openCode.catalogN", { count: liveDetailAccount.opencode_catalog_models?.length ?? 0 })
                          : t("accounts.openCode.defaultAll")}
                    </div>
                  </div>
                </div>

                {liveDetailAccount.opencode_anthropic_base_url ? (
                  <div className="flex items-start justify-between gap-3 text-[11px]">
                    <span className="shrink-0 text-muted-foreground">{t("accounts.openCode.anthropicEndpoint")}</span>
                    <span className="min-w-0 break-all text-right font-mono text-foreground">
                      {liveDetailAccount.opencode_anthropic_base_url}
                    </span>
                  </div>
                ) : null}

                <div className="space-y-1.5 border-t border-border/50 pt-2">
                  <div className="flex items-center justify-between text-[11px] text-muted-foreground">
                    <span className="inline-flex items-center gap-1">
                      <Layers className="size-3" />
                      <span>
                        {(liveDetailAccount.opencode_protocol_rules?.length ?? 0) > 0
                          ? t("accounts.openCode.customRules")
                          : t("accounts.openCode.builtinRoutes", { mode: detailMode === "zen" ? "Zen" : "Go" })}
                      </span>
                    </span>
                    <span className="font-mono">{t("accounts.openCode.ruleCount", { count: detailRules.length })}</span>
                  </div>
                  <div className="flex flex-wrap gap-1">
                    {detailRules.slice(0, 6).map((rule) => (
                      <span
                        key={`${rule.pattern}-${rule.protocol}`}
                        className="inline-flex items-center gap-1 rounded-md border border-border/70 bg-background/85 px-1.5 py-0.5 font-mono text-[10px]"
                      >
                        <span className="text-foreground">{rule.pattern}</span>
                        <span className="text-muted-foreground">→</span>
                        <span className="text-primary">{rule.protocol}</span>
                      </span>
                    ))}
                  </div>
                </div>
              </div>
            </section>
          }
          onClose={() => setDetailAccount(null)}
          onEdit={() => {
            const target = liveDetailAccount;
            setDetailAccount(null);
            void openEditModal(target);
          }}
          onUsage={() => void handleSyncOne(liveDetailAccount)}
          onTest={() => {
            setTestingAccount(liveDetailAccount);
            setDetailAccount(null);
          }}
          onRefresh={() => void handleSyncOne(liveDetailAccount)}
          onGenerateAuthJson={() => void handleExport([liveDetailAccount.id])}
          onToggleEnabled={() => void handleToggleEnabled(liveDetailAccount)}
          onToggleLock={() => {
            void api
              .toggleAccountLock(liveDetailAccount.id, !liveDetailAccount.locked)
              .then(() => {
                showToast(liveDetailAccount.locked ? t("accounts.openCode.unlocked") : t("accounts.openCode.locked"), "success");
                void loadAccounts();
              })
              .catch((err) => showToast(getErrorMessage(err), "error"));
          }}
          onResetStatus={() => {
            void api
              .resetAccountStatus(liveDetailAccount.id)
              .then(() => {
                showToast(t("accounts.resetStatusSuccess"), "success");
                void loadAccounts();
              })
              .catch((err) => showToast(getErrorMessage(err), "error"));
          }}
          onSaveModelCooldownPolicy={(data) => {
            void api
              .updateAccountModelCooldownPolicy(liveDetailAccount.id, data)
              .then(() => {
                showToast(t("accounts.modelCooldownPolicySaved"), "success");
                void loadAccounts();
              })
              .catch((err) => showToast(getErrorMessage(err), "error"));
          }}
          onClearModelCooldown={(model) => {
            void api
              .clearAccountModelCooldown(liveDetailAccount.id, model)
              .then(() => {
                showToast(t("accounts.modelCooldownCleared", { model }), "success");
                void loadAccounts();
              })
              .catch((err) => showToast(getErrorMessage(err), "error"));
          }}
          onClearAllModelCooldowns={() => {
            void api
              .clearAllAccountModelCooldowns(liveDetailAccount.id)
              .then((res) => {
                showToast(t("accounts.allModelCooldownsCleared", { count: res.cleared }), "success");
                void loadAccounts();
              })
              .catch((err) => showToast(getErrorMessage(err), "error"));
          }}
          onResetCredits={() => undefined}
          onDelete={() => {
            const target = liveDetailAccount;
            setDetailAccount(null);
            void handleDeleteOne(target);
          }}
        />
        );
      })()}

      <AccountProxyQuickEditor
        account={quickProxyAccount}
        accountLabel={quickProxyAccount ? accountLabel(quickProxyAccount) : ""}
        proxies={proxies}
        ctx={proxyBindingContext}
        onClose={() => setQuickProxyAccount(null)}
        onSaved={() => {
          setQuickProxyAccount(null);
          void loadAccounts();
        }}
      />

      {showGroupManager ? (
        <AccountGroupManagerModal
          channel="opencode"
          groups={openCodeGroups}
          title={t("accounts.openCode.groupManagerTitle")}
          onClose={() => setShowGroupManager(false)}
          onChanged={() => {
            void loadAux();
            void loadAccounts();
          }}
        />
      ) : null}

      <BatchAccountGroupModal
        show={showBatchGroupModal}
        ids={Array.from(selectedIds)}
        channel="opencode"
        groups={openCodeGroups}
        onClose={() => setShowBatchGroupModal(false)}
        onSaved={() => {
          setShowBatchGroupModal(false);
          void loadAccounts();
        }}
        onGroupsChanged={() => void loadAux()}
      />
      {confirmDialog}
    </div>
  );
}
