import {
  AccountDetailBody,
  AccountDetailContent,
  AccountDetailSection as Section,
  AccountDetailMetric as MetricCard,
} from "./AccountDetailContent";
import AccountIntelligenceBar, {
  AccountIntelligenceActions,
} from "./AccountIntelligenceBar";
import AccountQuickConfigForm, {
  useAccountQuickConfig,
} from "./AccountQuickConfigForm";
import type { IntelligenceBar } from "../lib/intelligenceCheck";
import type { ReactNode } from "react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  AlertTriangle,
  BarChart3,
  Check,
  ChevronLeft,
  ChevronRight,
  Columns2,
  Copy,
  ExternalLink,
  FileJson,
  FlaskConical,
  Loader2,
  Lock,
  MoreHorizontal,
  Pencil,
  RadioTower,
  RefreshCw,
  RotateCcw,
  Save,
  SlidersHorizontal,
  Timer,
  Trash2,
  Unlock,
  X,
} from "lucide-react";
import { useTranslation } from "react-i18next";
import type { AccountGroup, AccountHealthBucket, AccountRow } from "../types";
import AccountHealthBar from "./AccountHealthBar";
import ChannelLogo from "./ChannelLogo";
import ModelLogo from "./ModelLogo";
import StatusBadge from "./StatusBadge";
import RequestCountPills from "./RequestCountPills";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Sheet, SheetDescription, SheetFooter } from "@/components/ui/sheet";
import { formatBeijingTime, formatRelativeTime } from "../utils/time";
import {
  formatLongUsageWindowLabel,
  getAccountStatusBadgeStatus,
} from "../lib/usageFormat";
import { shouldHandleAccountDetailKeyNavigation } from "../lib/accountDetailSheetKeyboard";
import {
  countModelCooldownDirtyFields,
  type ModelCooldownDraft,
} from "../lib/accountQuickConfig";

const SPLIT_MODE_STORAGE_KEY = "codex2api:accountDetailSplitMode";

function isFutureTime(value?: string): boolean {
  if (!value) return false;
  const timestamp = Date.parse(value);
  return Number.isFinite(timestamp) && timestamp > Date.now();
}

function getRateLimitWindow(account: AccountRow): "5h" | "7d" | null {
  const status = (account.status || "").toLowerCase();
  const reason = (account.cooldown_reason || "").toLowerCase();
  if (status === "rate_limited_5h") return "5h";
  if (status === "rate_limited_7d") return "7d";
  if (reason === "rate_limited_5h") return "5h";
  if (reason === "rate_limited_7d") return "7d";
  const explicitlyRateLimited =
    status === "rate_limited" ||
    status === "responses_rate_limited" ||
    status === "quota_paused" ||
    status === "usage_exhausted" ||
    reason === "responses_rate_limited";
  if (!explicitlyRateLimited) return null;

  if (
    typeof account.usage_percent_7d === "number" &&
    account.usage_percent_7d >= 100 &&
    (!account.reset_7d_at || isFutureTime(account.reset_7d_at))
  ) {
    return "7d";
  }
  if (
    typeof account.usage_percent_5h === "number" &&
    account.usage_percent_5h >= 100 &&
    (!account.reset_5h_at || isFutureTime(account.reset_5h_at))
  ) {
    return "5h";
  }

  const has5hWindow =
    typeof account.usage_percent_5h === "number" || !!account.reset_5h_at;
  const has7dWindow =
    typeof account.usage_percent_7d === "number" || !!account.reset_7d_at;
  return has7dWindow && !has5hWindow ? "7d" : "5h";
}

function readCooldownDraftFromAccount(account: AccountRow): ModelCooldownDraft {
  return {
    mode: account.model_cooldown_mode_override ?? "inherit",
    seconds:
      account.model_cooldown_seconds_override ??
      account.model_cooldown_seconds_effective ??
      300,
    backoff:
      account.model_cooldown_backoff_override ??
      account.model_cooldown_backoff_effective ??
      true,
  };
}

function shouldKeepOpenOnOutsideTarget(target: EventTarget | null): boolean {
  if (!(target instanceof Element)) return false;
  return Boolean(
    target.closest(
      '[data-select-dropdown="true"], [data-slot="dialog-content"], [data-slot="dialog-overlay"], [role="dialog"], [role="alertdialog"], tbody tr, .codex-account-card, [data-account-detail-trigger="true"]',
    ),
  );
}

function useMediaQuery(query: string): boolean {
  const [matches, setMatches] = useState<boolean>(() => {
    if (typeof window === "undefined" || !window.matchMedia) return false;
    return window.matchMedia(query).matches;
  });

  useEffect(() => {
    if (typeof window === "undefined" || !window.matchMedia) return undefined;
    const media = window.matchMedia(query);
    const update = () => setMatches(media.matches);
    update();
    media.addEventListener("change", update);
    return () => media.removeEventListener("change", update);
  }, [query]);

  return matches;
}

// 复制邮箱按钮。navigator.clipboard 在非安全上下文（局域网 http 访问）下不存在，
// 回退到隐藏 textarea + execCommand，否则内网部署里这个按钮会静默失效。
async function copyTextToClipboard(text: string): Promise<void> {
  if (navigator.clipboard?.writeText) {
    await navigator.clipboard.writeText(text);
    return;
  }
  const ta = document.createElement("textarea");
  ta.value = text;
  ta.style.position = "fixed";
  ta.style.left = "-9999px";
  document.body.appendChild(ta);
  ta.select();
  document.execCommand("copy");
  document.body.removeChild(ta);
}

function CopyValueButton({ value, label }: { value: string; label: string }) {
  const { t } = useTranslation();
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    if (!copied) return;
    const timer = window.setTimeout(() => setCopied(false), 1500);
    return () => window.clearTimeout(timer);
  }, [copied]);

  const handleCopy = async () => {
    try {
      await copyTextToClipboard(value);
      setCopied(true);
    } catch {
      // 剪贴板权限被拒时不打断查看详情，保持静默。
    }
  };

  return (
    <button
      type="button"
      onClick={() => void handleCopy()}
      title={copied ? t("common.copied") : label}
      aria-label={label}
      className="inline-flex size-6 shrink-0 items-center justify-center rounded-md border border-transparent text-muted-foreground transition-colors hover:border-border hover:bg-muted hover:text-foreground"
    >
      {copied ? (
        <Check className="size-3.5 text-emerald-600 dark:text-emerald-400" />
      ) : (
        <Copy className="size-3.5" />
      )}
    </button>
  );
}

export interface AccountDetailSheetProps {
  account: AccountRow | null;
  groups: AccountGroup[];
  availableGroups?: AccountGroup[];
  healthBuckets?: AccountHealthBucket[];
  intelligenceBar?: IntelligenceBar;
  intelligenceError?: boolean;
  sequence?: number;
  usageSlot?: ReactNode;
  providerSlot?: ReactNode;
  canGoPrev?: boolean;
  canGoNext?: boolean;
  refreshing?: boolean;
  authJsonExporting?: boolean;
  onClose: () => void;
  onPrev?: () => void;
  onNext?: () => void;
  onConfigSaved?: () => void;
  requestedTab?: "overview" | "config";
  requestedTabNonce?: number;
  onQuickConfig?: () => void;
  onChannelMonitor?: () => void;
  onEdit: () => void;
  onUsage: () => void;
  onTest: () => void;
  onRefresh: () => void;
  onGenerateAuthJson: () => void;
  onToggleEnabled: () => void;
  onToggleLock: () => void;
  onResetStatus: () => void;
  onSaveModelCooldownPolicy: (data: {
    mode: "off" | "fixed" | "adaptive" | null;
    seconds: number | null;
    backoff_enabled: boolean | null;
  }) => void | Promise<void>;
  onClearModelCooldown: (model: string) => void;
  onClearAllModelCooldowns: () => void;
  onResetCredits: () => void;
  onDelete: () => void;
}

export default function AccountDetailSheet({
  account,
  groups,
  availableGroups,
  healthBuckets,
  intelligenceBar,
  intelligenceError,
  sequence,
  usageSlot,
  providerSlot,
  canGoPrev = false,
  canGoNext = false,
  refreshing = false,
  authJsonExporting = false,
  onClose,
  onPrev,
  onNext,
  onConfigSaved,
  requestedTab,
  requestedTabNonce,
  onChannelMonitor,
  onEdit,
  onUsage,
  onTest,
  onRefresh,
  onGenerateAuthJson,
  onToggleEnabled,
  onToggleLock,
  onResetStatus,
  onSaveModelCooldownPolicy,
  onClearModelCooldown,
  onClearAllModelCooldowns,
  onResetCredits,
  onDelete,
}: AccountDetailSheetProps) {
  const { t } = useTranslation();
  const open = Boolean(account);

  const isDesktop = useMediaQuery("(min-width: 1024px)");
  const isWideDesktop = useMediaQuery("(min-width: 1280px)");

  const [activeTab, setActiveTab] = useState<"overview" | "config">("overview");
  const [splitMode, setSplitMode] = useState<boolean>(() => {
    if (typeof window === "undefined") return false;
    try {
      return window.localStorage.getItem(SPLIT_MODE_STORAGE_KEY) === "1";
    } catch {
      return false;
    }
  });
  const [moreMenuOpen, setMoreMenuOpen] = useState(false);
  const moreMenuRef = useRef<HTMLDivElement | null>(null);

  const [cooldownInitial, setCooldownInitial] = useState<ModelCooldownDraft>({
    mode: "inherit",
    seconds: 300,
    backoff: true,
  });
  const [cooldownDraft, setCooldownDraft] = useState<ModelCooldownDraft>({
    mode: "inherit",
    seconds: 300,
    backoff: true,
  });
  const [savingCooldown, setSavingCooldown] = useState(false);

  const [dirtyPromptOpen, setDirtyPromptOpen] = useState(false);
  const pendingActionRef = useRef<(() => void) | null>(null);

  const isGrok = Boolean(account?.grok_api);
  const isClaude = Boolean(account?.claude_api);
  const isAntigravity = Boolean(account?.antigravity_api);
  const isKiro = Boolean(account?.kiro_api);
  const isOpenCode = Boolean(account?.opencode_api);
  const isCodexChannel = Boolean(
    account && !isGrok && !isClaude && !isAntigravity && !isKiro && !isOpenCode,
  );

  const hasQuickConfig = Boolean(availableGroups);
  const hasModelCooldown = Boolean(account && !isGrok);
  const hasConfigTab = hasQuickConfig || hasModelCooldown;
  const effectiveSplit = isWideDesktop && splitMode && hasConfigTab;
  const configVisible =
    open && hasConfigTab && (effectiveSplit || activeTab === "config");

  const quickConfig = useAccountQuickConfig({
    account,
    active: open && hasQuickConfig && (effectiveSplit || activeTab === "config"),
    includeFingerprint: isCodexChannel,
    includeHeaders: isCodexChannel,
    onSaved: onConfigSaved,
  });

  // Sync cooldown policy draft whenever the viewed account or its cooldown fields change.
  useEffect(() => {
    if (!account) return;
    const next = readCooldownDraftFromAccount(account);
    setCooldownInitial(next);
    setCooldownDraft(next);
  }, [
    account?.id,
    account?.model_cooldown_mode_override,
    account?.model_cooldown_seconds_override,
    account?.model_cooldown_seconds_effective,
    account?.model_cooldown_backoff_override,
    account?.model_cooldown_backoff_effective,
  ]);

  // Reset transient overlays when switching accounts or closing.
  useEffect(() => {
    setMoreMenuOpen(false);
    setDirtyPromptOpen(false);
    pendingActionRef.current = null;
  }, [account?.id, open]);

  // If the caller explicitly requests a tab (e.g. clicking the row's quick-config icon),
  // switch to it cleanly.
  useEffect(() => {
    if (!requestedTab || !open) return;
    if (requestedTab === "config" && !hasConfigTab) return;
    setActiveTab(requestedTab);
  }, [requestedTab, requestedTabNonce, open, hasConfigTab]);

  // If the current account has no config tab (e.g. caller didn't pass availableGroups on Grok),
  // ensure we stay on overview.
  useEffect(() => {
    if (!hasConfigTab && activeTab !== "overview") {
      setActiveTab("overview");
    }
  }, [hasConfigTab, activeTab]);

  // Close the overflow menu on outside pointerdown or Escape.
  useEffect(() => {
    if (!moreMenuOpen) return undefined;
    const handlePointerDown = (event: MouseEvent) => {
      if (
        moreMenuRef.current &&
        event.target instanceof Node &&
        !moreMenuRef.current.contains(event.target)
      ) {
        setMoreMenuOpen(false);
      }
    };
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.stopPropagation();
        setMoreMenuOpen(false);
      }
    };
    document.addEventListener("mousedown", handlePointerDown);
    document.addEventListener("keydown", handleKeyDown, true);
    return () => {
      document.removeEventListener("mousedown", handlePointerDown);
      document.removeEventListener("keydown", handleKeyDown, true);
    };
  }, [moreMenuOpen]);

  const cooldownDirtyCount = useMemo(
    () =>
      hasModelCooldown
        ? countModelCooldownDirtyFields(cooldownInitial, cooldownDraft)
        : 0,
    [hasModelCooldown, cooldownInitial, cooldownDraft],
  );

  const totalDirtyCount =
    (hasQuickConfig ? quickConfig.dirtyCount : 0) + cooldownDirtyCount;
  const anySaving = quickConfig.saving || savingCooldown;

  const toggleSplitMode = useCallback(() => {
    setSplitMode((current) => {
      const next = !current;
      try {
        window.localStorage.setItem(SPLIT_MODE_STORAGE_KEY, next ? "1" : "0");
      } catch {
        // Ignore storage errors in private browsing modes.
      }
      return next;
    });
  }, []);

  const resetAllDrafts = useCallback(() => {
    if (hasQuickConfig) {
      quickConfig.reset();
    }
    setCooldownDraft(cooldownInitial);
  }, [hasQuickConfig, quickConfig, cooldownInitial]);

  const saveAllDrafts = useCallback(async (): Promise<boolean> => {
    if (anySaving) return false;
    let ok = true;

    if (hasQuickConfig && quickConfig.dirtyCount > 0) {
      const savedQuick = await quickConfig.save();
      if (!savedQuick) {
        ok = false;
      }
    }

    if (ok && hasModelCooldown && cooldownDirtyCount > 0) {
      setSavingCooldown(true);
      try {
        await Promise.resolve(
          onSaveModelCooldownPolicy({
            mode:
              cooldownDraft.mode === "inherit"
                ? null
                : (cooldownDraft.mode as "off" | "fixed" | "adaptive"),
            seconds:
              cooldownDraft.mode === "inherit" ? null : cooldownDraft.seconds,
            backoff_enabled:
              cooldownDraft.mode === "inherit" ? null : cooldownDraft.backoff,
          }),
        );
        setCooldownInitial(cooldownDraft);
      } catch {
        ok = false;
      } finally {
        setSavingCooldown(false);
      }
    }

    return ok;
  }, [
    anySaving,
    hasQuickConfig,
    quickConfig,
    hasModelCooldown,
    cooldownDirtyCount,
    cooldownDraft,
    onSaveModelCooldownPolicy,
  ]);

  const requestGuardedAction = useCallback(
    (action: () => void) => {
      if (totalDirtyCount === 0) {
        action();
        return;
      }
      pendingActionRef.current = action;
      setDirtyPromptOpen(true);
    },
    [totalDirtyCount],
  );

  const handleDirtyDecision = useCallback(
    async (choice: "stay" | "discard" | "save") => {
      const action = pendingActionRef.current;
      if (choice === "stay") {
        setDirtyPromptOpen(false);
        pendingActionRef.current = null;
        return;
      }
      if (choice === "discard") {
        resetAllDrafts();
        setDirtyPromptOpen(false);
        pendingActionRef.current = null;
        action?.();
        return;
      }
      const saved = await saveAllDrafts();
      if (saved) {
        setDirtyPromptOpen(false);
        pendingActionRef.current = null;
        action?.();
      }
    },
    [resetAllDrafts, saveAllDrafts],
  );

  const guardedClose = useCallback(() => {
    requestGuardedAction(onClose);
  }, [requestGuardedAction, onClose]);

  const guardedPrev = useCallback(() => {
    if (!canGoPrev || !onPrev) return;
    requestGuardedAction(onPrev);
  }, [canGoPrev, onPrev, requestGuardedAction]);

  const guardedNext = useCallback(() => {
    if (!canGoNext || !onNext) return;
    requestGuardedAction(onNext);
  }, [canGoNext, onNext, requestGuardedAction]);

  useEffect(() => {
    if (!open) return;
    /**
     * Keyboard navigation handler for switching accounts via ArrowLeft / ArrowRight.
     */
    const onKeyDown = (event: KeyboardEvent) => {
      if (!shouldHandleAccountDetailKeyNavigation(event)) {
        return;
      }
      if (dirtyPromptOpen) {
        return;
      }
      if (event.key === "ArrowLeft" && canGoPrev) {
        event.preventDefault();
        guardedPrev();
      } else if (event.key === "ArrowRight" && canGoNext) {
        event.preventDefault();
        guardedNext();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [open, dirtyPromptOpen, canGoPrev, canGoNext, guardedPrev, guardedNext]);

  const displayName = account
    ? account.openai_responses_api
      ? account.name || account.email || `#${account.id}`
      : account.email || account.name || `#${account.id}`
    : "";
  // 标题退化成 "#12" 这种 id 兜底时没有复制价值（旁边就有 ID 徽章），不显示按钮。
  const copyableName = Boolean(
    account && displayName && displayName !== `#${account.id}`,
  );
  const rateWindow = account ? getRateLimitWindow(account) : null;
  // Grok API Key 无 refresh_token；Codex AT-only / Responses 也不走 AT 刷新。
  const refreshDisabled = Boolean(
    account &&
      (refreshing ||
        account.at_only ||
        account.openai_responses_api ||
        (isGrok && account.grok_auth_kind !== "oauth") ||
        (isAntigravity && account.antigravity_auth_kind === "api_key")),
  );
  // 凭据导出由各 provider 自己决定格式；Claude 使用专用安全导出端点，
  // Grok OAuth 由其页面生成 Grok CLI 格式（API Key 账号没有 CLI 登录态）。
  const showAuthJson = Boolean(
    account && (!isGrok || account.grok_auth_kind === "oauth"),
  );
  const showResetCredits = Boolean(
    account && !isGrok && !isClaude && !isAntigravity && !isKiro && !isOpenCode,
  );
  const authJsonDisabled = Boolean(
    account &&
      (authJsonExporting ||
        (!isClaude && (account.at_only || account.openai_responses_api))),
  );
  const resetCredits = account?.rate_limit_reset_credits ?? 0;
  const healthLabel = (() => {
    switch (account?.health_tier) {
      case "healthy":
        return t("accounts.healthy");
      case "warm":
        return t("accounts.warm");
      case "risky":
        return t("accounts.risky");
      case "banned":
        return t("accounts.quarantine");
      default:
        return t("accounts.unknown");
    }
  })();
  const longWindowLabel = account
    ? formatLongUsageWindowLabel(account)
    : "7d";
  const h5 =
    typeof account?.billed_5h === "number"
      ? account.billed_5h.toFixed(2)
      : null;
  const d7 =
    typeof account?.billed_7d === "number"
      ? account.billed_7d.toFixed(2)
      : null;

  const isAbnormalStatus = Boolean(
    account &&
      (account.status === "error" ||
        rateWindow != null ||
        Boolean(account.error_message)),
  );
  const activeCount = Math.max(
    account?.active_requests ?? 0,
    account?.occupied_requests ?? 0,
  );
  const dispatchScore = Math.round(
    account?.dispatch_score ?? account?.scheduler_score ?? 0,
  );
  const concurrencyLimit = account?.dynamic_concurrency_limit ?? "-";

  // Desktop uses non-blocking mode when clean so clicking another row in the table
  // switches the open drawer in place. When unsaved config edits exist (or on narrow
  // viewports), use modal mode with a light backdrop so edits cannot be silently lost.
  const useNonModalDesktop = isDesktop && totalDirtyCount === 0;
  const showSaveFooter =
    hasConfigTab &&
    ((!effectiveSplit && activeTab === "config") ||
      (effectiveSplit && totalDirtyCount > 0));
  const saveButtonDisabled =
    anySaving ||
    totalDirtyCount === 0 ||
    (hasQuickConfig && quickConfig.dirtyCount > 0 && !quickConfig.saveEnabled);

  const refreshLabel = isClaude
    ? t("claude.actionRefresh")
    : isAntigravity
      ? t("antigravity.syncAccount")
      : isGrok
        ? t("grok.actionRefresh")
        : t("accounts.actionRefreshAT");

  const authJsonLabel = isClaude
    ? t("claude.exportCredential")
    : isAntigravity
      ? t("antigravity.exportOne")
      : t("accounts.actionAuthJson");

  const overviewContent = account ? (
    <>
      {isAbnormalStatus ? (
        <div
          className={`space-y-2.5 rounded-xl border p-3 text-xs ${
            account.status === "error"
              ? "border-red-500/30 bg-red-500/10 text-red-700 dark:text-red-300"
              : "border-amber-500/30 bg-amber-500/10 text-amber-800 dark:text-amber-200"
          }`}
        >
          <div className="flex items-start gap-2">
            <AlertTriangle className="mt-0.5 size-4 shrink-0" />
            <div className="min-w-0 flex-1 space-y-1">
              <div className="font-semibold">
                {account.status === "error"
                  ? t("accounts.detailSheet.statusError")
                  : rateWindow
                    ? t("accounts.detailSheet.statusRateLimited", { window: rateWindow })
                    : t("accounts.detailSheet.statusWarning")}
              </div>
              {account.error_message ? (
                <p className="break-words leading-relaxed opacity-90">
                  {account.error_message}
                </p>
              ) : null}
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button
              type="button"
              variant="outline"
              size="xs"
              className="h-7 border-current/25 bg-background/80 text-foreground hover:bg-background"
              onClick={onResetStatus}
            >
              <RotateCcw className="size-3" />
              {t("accounts.resetStatus")}
            </Button>
            {showResetCredits && resetCredits > 0 ? (
              <Button
                type="button"
                variant="outline"
                size="xs"
                className="h-7 border-current/25 bg-background/80 text-foreground hover:bg-background"
                onClick={onResetCredits}
              >
                <Timer className="size-3" />
                {t("accounts.resetCreditsButton")} ({resetCredits})
              </Button>
            ) : null}
          </div>
        </div>
      ) : null}

      {(account.model_cooldowns?.length ?? 0) > 0 ? (
        <div className="space-y-2 rounded-xl border border-amber-500/30 bg-amber-500/10 p-3">
          <div className="flex items-center justify-between gap-2">
            <span className="text-xs font-semibold text-amber-800 dark:text-amber-200">
              {t("accounts.modelCooldownCount", {
                count: account.model_cooldowns?.length ?? 0,
              })}
            </span>
            <Button
              type="button"
              variant="ghost"
              size="xs"
              onClick={onClearAllModelCooldowns}
              className="h-6 px-2 text-[11px] text-amber-800 hover:bg-amber-500/15 dark:text-amber-200"
            >
              <X className="size-3" />
              {t("accounts.clearAllModelCooldowns")}
            </Button>
          </div>
          <div className="space-y-1.5">
            {account.model_cooldowns?.map((cooldown) => (
              <div
                key={cooldown.model}
                className="flex items-center justify-between gap-2 rounded-lg bg-background/70 px-2.5 py-1.5 text-xs"
              >
                <div className="min-w-0">
                  <div className="truncate font-medium text-amber-900 dark:text-amber-200">
                    {cooldown.model}
                  </div>
                  <div className="text-[11px] text-muted-foreground">
                    {cooldown.reason} · {cooldown.remaining_seconds}s
                  </div>
                </div>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  onClick={() => onClearModelCooldown(cooldown.model)}
                  title={t("accounts.clearModelCooldown")}
                >
                  <X className="size-3.5" />
                </Button>
              </div>
            ))}
          </div>
        </div>
      ) : null}

      {account.codex_refresh_error ||
      account.claude_refresh_error ||
      account.claude_refresh_next_retry_at ? (
        <Section title={t("accounts.tokenRefreshNotice")}>
          <div className="space-y-1.5 rounded-xl border border-amber-500/20 bg-amber-500/10 p-3 text-xs text-amber-900 dark:text-amber-200">
            {account.codex_refresh_error || account.claude_refresh_error ? (
              <p className="break-words">
                {account.codex_refresh_error || account.claude_refresh_error}
              </p>
            ) : null}
            {account.claude_refresh_next_retry_at ? (
              <p className="text-[11px] opacity-85">
                {t("accounts.nextTokenRefreshRetry")}:{" "}
                {formatBeijingTime(account.claude_refresh_next_retry_at)}
              </p>
            ) : null}
          </div>
        </Section>
      ) : null}

      <Section title={t("accounts.healthBarLabel")}>
        <div className="space-y-2.5 rounded-xl border border-border bg-card p-3">
          <div className="flex flex-wrap items-center justify-between gap-2 text-[12px] text-muted-foreground">
            <span>
              {t("accounts.healthSummary", {
                health: healthLabel,
                score: dispatchScore,
                concurrency: concurrencyLimit,
              })}
            </span>
            {activeCount > 0 ? (
              <span className="inline-flex items-center gap-1 rounded-md bg-blue-500/10 px-1.5 py-0.5 text-[11px] font-medium tabular-nums text-blue-600 dark:text-blue-400">
                <span className="size-1.5 animate-pulse rounded-full bg-blue-500" />
                {account.session_slot_buffer_enabled === true
                  ? t("accounts.occupiedRequestsTooltip", {
                      active: account.active_requests ?? 0,
                      occupied:
                        account.occupied_requests ??
                        account.active_requests ??
                        0,
                      buffered:
                        (account.occupied_requests ??
                          account.active_requests ??
                          0) - (account.active_requests ?? 0),
                    })
                  : t("accounts.activeRequestsTooltip", {
                      count: account.active_requests ?? 0,
                    })}
              </span>
            ) : null}
          </div>
          <AccountHealthBar buckets={healthBuckets} />
          <AccountIntelligenceBar
            bar={intelligenceBar}
            accountID={account.id}
            accountName={account.email || account.name}
            error={intelligenceError}
          />
        </div>
      </Section>

      {providerSlot}

      <Section
        title={t("accounts.usage")}
        action={
          <Button
            type="button"
            variant="ghost"
            size="xs"
            onClick={onUsage}
            className="h-7 text-[11px]"
          >
            <ExternalLink className="size-3" />
            {t("accounts.actionUsageDetail")}
          </Button>
        }
      >
        <div className="rounded-xl border border-border bg-card p-3">
          {usageSlot ?? (
            <span className="text-sm text-muted-foreground">—</span>
          )}
        </div>
      </Section>

      <Section title={t("accounts.detailMetrics")}>
        <div className="grid grid-cols-2 gap-2">
          <MetricCard label={t("accounts.requests")}>
            <RequestCountPills account={account} />
          </MetricCard>
          <MetricCard label={t("accounts.billed")}>
            {h5 === null && d7 === null ? (
              <span className="text-muted-foreground">—</span>
            ) : (
              <div className="space-y-0.5 text-[12px] tabular-nums">
                <div>5h: {h5 !== null ? `$${h5}` : "—"}</div>
                <div>
                  {longWindowLabel}: {d7 !== null ? `$${d7}` : "—"}
                </div>
              </div>
            )}
          </MetricCard>
          <MetricCard label={t("accounts.importTime")}>
            <span className="text-[12px]">
              {formatBeijingTime(account.created_at)}
            </span>
          </MetricCard>
          {account.codex_last_refresh_at || account.claude_last_refresh_at ? (
            <MetricCard label={t("accounts.lastTokenRefresh")}>
              <span className="text-[12px]">
                {formatBeijingTime(
                  account.codex_last_refresh_at ||
                    account.claude_last_refresh_at!,
                )}
              </span>
            </MetricCard>
          ) : null}
          <MetricCard label={t("accounts.updatedAt")}>
            <div className="space-y-0.5 text-[12px]">
              <div>{formatRelativeTime(account.updated_at)}</div>
              {account.codex_usage_updated_at ? (
                <div className="text-muted-foreground">
                  {t("accounts.usageUpdatedAtShort")}{" "}
                  {formatRelativeTime(account.codex_usage_updated_at)}
                </div>
              ) : null}
            </div>
          </MetricCard>
        </div>
      </Section>

      {((account.tags ?? []).length > 0 || groups.length > 0) && (
        <Section
          title={t("accounts.detailOrganization")}
          action={
            hasQuickConfig && !effectiveSplit ? (
              <Button
                type="button"
                variant="ghost"
                size="xs"
                className="h-7 text-[11px]"
                onClick={() => setActiveTab("config")}
              >
                <SlidersHorizontal className="size-3" />
                {t("accounts.detailSheet.goConfigure")}
              </Button>
            ) : null
          }
        >
          <div className="space-y-2 rounded-xl border border-border bg-card p-3">
            {(account.tags ?? []).length > 0 && (
              <div className="flex flex-wrap gap-1">
                {(account.tags ?? []).map((tag) => (
                  <span
                    key={tag}
                    className="inline-flex items-center rounded-md bg-muted px-1.5 py-0.5 text-[11px] font-medium text-muted-foreground"
                  >
                    {tag}
                  </span>
                ))}
              </div>
            )}
            {groups.length > 0 && (
              <div className="flex flex-wrap gap-1">
                {groups.map((group) => {
                  const color = /^#[0-9a-fA-F]{6}$/.test(group.color || "")
                    ? group.color!
                    : "#2563eb";
                  return (
                    <span
                      key={group.id}
                      className="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-[11px] font-medium"
                      style={{
                        backgroundColor: `${color}14`,
                        color,
                        boxShadow: `inset 0 0 0 1px ${color}33`,
                      }}
                    >
                      <span className="size-1.5 rounded-full bg-current" />
                      {group.name}
                    </span>
                  );
                })}
              </div>
            )}
          </div>
        </Section>
      )}

      {(account.proxy_url ||
        account.at_only ||
        account.openai_responses_api ||
        account.grok_api ||
        account.claude_api ||
        account.antigravity_api ||
        account.base_url ||
        (!account.openai_responses_api &&
          (account.models?.length ?? 0) > 0)) && (
        <Section title={t("accounts.detailTechnical")}>
          <div className="space-y-2 rounded-xl border border-border bg-card p-3 text-[12px]">
            {account.at_only && (
              <div className="flex justify-between gap-3">
                <span className="text-muted-foreground">
                  {t("accounts.detailAuthType")}
                </span>
                <span className="font-medium text-foreground">
                  {t("accounts.detailAuthTypeAT")}
                </span>
              </div>
            )}
            {account.openai_responses_api && (
              <div className="flex justify-between gap-3">
                <span className="text-muted-foreground">
                  {t("accounts.detailApiLabel")}
                </span>
                <span className="font-medium text-foreground">
                  {t("accounts.detailApiResponses")}
                </span>
              </div>
            )}
            {isClaude && (
              <div className="flex justify-between gap-3">
                <span className="text-muted-foreground">
                  {t("accounts.detailAuthType")}
                </span>
                <span className="font-medium text-foreground">
                  {t("claude.authOAuth")}
                </span>
              </div>
            )}
            {isAntigravity && (
              <div className="flex justify-between gap-3">
                <span className="text-muted-foreground">
                  {t("accounts.detailAuthType")}
                </span>
                <span className="font-medium text-foreground">
                  {account.antigravity_auth_kind === "api_key"
                    ? t("antigravity.authKindApiKey")
                    : t("antigravity.authKindOAuth")}
                </span>
              </div>
            )}
            {isGrok && (
              <div className="flex justify-between gap-3">
                <span className="text-muted-foreground">
                  {t("accounts.detailAuthType")}
                </span>
                <span className="font-medium text-foreground">
                  {account.grok_auth_kind === "oauth"
                    ? t("grok.authKindOAuthShort")
                    : t("grok.authKindApiKey")}
                </span>
              </div>
            )}
            {account.base_url && (
              <div className="flex justify-between gap-3">
                <span className="shrink-0 text-muted-foreground">
                  {t("accounts.detailBaseUrl")}
                </span>
                <span className="min-w-0 break-all text-right font-mono text-[11px] text-foreground">
                  {account.base_url}
                </span>
              </div>
            )}
            {account.proxy_url && (
              <div className="flex justify-between gap-3">
                <span className="shrink-0 text-muted-foreground">
                  {t("accounts.detailProxy")}
                </span>
                <span className="min-w-0 break-all text-right font-mono text-[11px] text-foreground">
                  {account.proxy_url}
                </span>
              </div>
            )}
            {showResetCredits && resetCredits > 0 && (
              <div className="flex justify-between gap-3">
                <span className="text-muted-foreground">
                  {t("accounts.resetCreditsButton")}
                </span>
                <span className="font-medium tabular-nums text-foreground">
                  {resetCredits}
                </span>
              </div>
            )}
            {(account.models?.length ?? 0) > 0 && (
              <div className="flex justify-between gap-3">
                <span className="shrink-0 text-muted-foreground">
                  {t("accounts.supportedModelsAction")}
                </span>
                <span className="font-medium tabular-nums text-foreground">
                  {t("accounts.supportedModelsCount", {
                    count: account.models?.length ?? 0,
                  })}
                </span>
              </div>
            )}
          </div>
        </Section>
      )}
    </>
  ) : null;

  const configContent = account ? (
    <div className="space-y-4">
      {effectiveSplit ? (
        <div className="flex items-center justify-between gap-2">
          <h3 className="text-[11px] font-semibold uppercase tracking-wide text-muted-foreground">
            {t("accounts.detailSheet.configTitle")}
          </h3>
          {totalDirtyCount > 0 ? (
            <span className="inline-flex items-center gap-1 rounded-full bg-amber-500/15 px-2 py-0.5 text-[11px] font-medium text-amber-700 dark:text-amber-300">
              {t("accounts.detailSheet.dirtyCountShort", { count: totalDirtyCount })}
            </span>
          ) : null}
        </div>
      ) : null}

      {hasQuickConfig ? (
        <AccountQuickConfigForm
          account={account}
          groups={availableGroups ?? []}
          controller={quickConfig}
          includeFingerprint={isCodexChannel}
          includeHeaders={isCodexChannel}
        />
      ) : null}

      {hasModelCooldown ? (
        <Section title={t("accounts.modelCooldownPolicy")}>
          <div className="space-y-3 rounded-xl border border-border/70 bg-card p-3.5 shadow-2xs">
            <div className="rounded-lg bg-muted/40 px-2.5 py-2 text-[11px] leading-relaxed text-muted-foreground">
              {t("accounts.modelCooldownEffective", {
                mode: t(
                  `settings.modelCooldownMode${(
                    account.model_cooldown_mode_effective ?? "adaptive"
                  )
                    .charAt(0)
                    .toUpperCase()}${(
                    account.model_cooldown_mode_effective ?? "adaptive"
                  ).slice(1)}`,
                ),
                seconds: account.model_cooldown_seconds_effective ?? 0,
                backoff: account.model_cooldown_backoff_effective
                  ? t("common.enabled")
                  : t("common.disabled"),
              })}
            </div>
            <div className="grid grid-cols-2 gap-2">
              <div className="col-span-2">
                <label className="mb-1 block text-[11px] font-medium text-muted-foreground">
                  {t("accounts.modelCooldownModeOverride")}
                </label>
                <Select
                  value={cooldownDraft.mode}
                  onValueChange={(mode) =>
                    setCooldownDraft((prev) => ({ ...prev, mode }))
                  }
                  options={[
                    {
                      label: t("accounts.modelCooldownInherit"),
                      value: "inherit",
                    },
                    {
                      label: t("settings.modelCooldownModeOff"),
                      value: "off",
                    },
                    {
                      label: t("settings.modelCooldownModeFixed"),
                      value: "fixed",
                    },
                    {
                      label: t("settings.modelCooldownModeAdaptive"),
                      value: "adaptive",
                    },
                  ]}
                />
              </div>
              <div>
                <label className="mb-1 block text-[11px] font-medium text-muted-foreground">
                  {t("settings.modelCooldownSeconds")}
                </label>
                <Input
                  type="number"
                  min={1}
                  max={1800}
                  value={cooldownDraft.seconds}
                  disabled={
                    cooldownDraft.mode === "off" ||
                    cooldownDraft.mode === "inherit"
                  }
                  onChange={(event) =>
                    setCooldownDraft((prev) => ({
                      ...prev,
                      seconds: Math.max(
                        1,
                        Math.min(1800, Number(event.target.value) || 1),
                      ),
                    }))
                  }
                />
              </div>
              <div className="flex items-end">
                <div className="flex h-10 w-full items-center justify-between rounded-md border border-input px-3">
                  <span className="text-xs text-muted-foreground">
                    {t("settings.modelCooldownBackoff")}
                  </span>
                  <Switch
                    checked={cooldownDraft.backoff}
                    disabled={cooldownDraft.mode !== "adaptive"}
                    onCheckedChange={(backoff) =>
                      setCooldownDraft((prev) => ({ ...prev, backoff }))
                    }
                  />
                </div>
              </div>
            </div>
          </div>
        </Section>
      ) : null}

      <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-dashed border-border bg-muted/20 px-3.5 py-2.5 text-xs">
        <span className="text-muted-foreground">
          {t("accounts.detailSheet.editHint")}
        </span>
        <div className="flex items-center gap-1.5">
          {onChannelMonitor ? (
            <Button
              type="button"
              variant="outline"
              size="xs"
              onClick={onChannelMonitor}
            >
              <RadioTower className="size-3 text-emerald-600 dark:text-emerald-400" />
              {t("nav.channelMonitor")}
            </Button>
          ) : null}
          <Button type="button" variant="outline" size="xs" onClick={onEdit}>
            <Pencil className="size-3" />
            {t("accounts.editScheduler")}
          </Button>
        </div>
      </div>
    </div>
  ) : null;

  return (
    <Sheet
      open={open}
      modal={!useNonModalDesktop}
      onOpenChange={(next) => {
        if (!next) guardedClose();
      }}
    >
      {account ? (
        <AccountDetailContent
          id={account.id}
          sequence={sequence}
          name={displayName}
          plan={account.plan_type}
          showOverlay={!useNonModalDesktop}
          overlayClassName={
            isDesktop && totalDirtyCount > 0 ? "bg-black/15" : undefined
          }
          contentClassName={[
            useNonModalDesktop
              ? "z-[45] ring-1 ring-black/5 dark:ring-white/10"
              : "",
            effectiveSplit
              ? "w-[min(calc(100%-2rem),880px)] max-w-[min(calc(100%-2rem),880px)] sm:w-[min(calc(100%-2rem),880px)] sm:max-w-[min(calc(100%-2rem),880px)]"
              : "w-[min(calc(100%-1.5rem),520px)] max-w-[min(calc(100%-1.5rem),520px)] sm:w-[min(calc(100%-2rem),520px)] sm:max-w-[min(calc(100%-2rem),520px)]",
          ]
            .filter(Boolean)
            .join(" ")}
          onPointerDownOutside={(event) => {
            if (useNonModalDesktop && shouldKeepOpenOnOutsideTarget(event.target)) {
              event.preventDefault();
              return;
            }
            if (totalDirtyCount > 0) {
              event.preventDefault();
              guardedClose();
            }
          }}
          onInteractOutside={(event) => {
            if (useNonModalDesktop && shouldKeepOpenOnOutsideTarget(event.target)) {
              event.preventDefault();
              return;
            }
            if (totalDirtyCount > 0) {
              event.preventDefault();
              guardedClose();
            }
          }}
          onEscapeKeyDown={(event) => {
            if (moreMenuOpen) {
              event.preventDefault();
              setMoreMenuOpen(false);
              return;
            }
            if (totalDirtyCount > 0) {
              event.preventDefault();
              guardedClose();
            }
          }}
          icon={
            account.claude_api ? (
              <ChannelLogo channel="claude" size={22} />
            ) : account.kiro_api ? (
              <ChannelLogo channel="kiro" size={22} />
            ) : account.opencode_api ? (
              <ChannelLogo channel="opencode" size={22} />
            ) : account.antigravity_api ? (
              <ChannelLogo channel="antigravity" size={22} />
            ) : account.grok_api ? (
              <ChannelLogo channel="grok" size={22} />
            ) : account.openai_responses_api ? (
              <ModelLogo model="openai" variant="plain" size={22} />
            ) : (
              <ChannelLogo channel="codex" size={40} className="rounded-xl" />
            )
          }
          titleAction={
            copyableName && (
              <span className="mt-0.5">
                <CopyValueButton
                  value={displayName}
                  label={
                    displayName.includes("@")
                      ? t("accounts.detailCopyEmail")
                      : t("common.copy")
                  }
                />
              </span>
            )
          }
          description={
            account.effective_workspace_id ? (
              <div className="mt-1 space-y-0.5">
                <SheetDescription className="break-all font-mono text-[11px]">
                  {account.workspace_id_override
                    ? `${t("accounts.workspaceRouteBadge")}: `
                    : ""}
                  {account.effective_workspace_id}
                </SheetDescription>
                {account.workspace_id_override &&
                account.token_workspace_id &&
                account.token_workspace_id !==
                  account.effective_workspace_id ? (
                  <SheetDescription className="break-all font-mono text-[10px] text-muted-foreground/70">
                    {t("accounts.tokenWorkspaceLabel")}:{" "}
                    {account.token_workspace_id}
                  </SheetDescription>
                ) : null}
              </div>
            ) : (isGrok || isAntigravity) &&
              account.email &&
              account.name &&
              account.email !== account.name ? (
              <SheetDescription className="mt-1 break-all text-[12px]">
                {account.email}
              </SheetDescription>
            ) : (
              <SheetDescription className="mt-1 text-xs">
                {t("accounts.detailSubtitle")}
              </SheetDescription>
            )
          }
          navigation={
            <div className="flex shrink-0 items-center gap-0.5">
              {isWideDesktop && hasConfigTab ? (
                <Button
                  type="button"
                  variant={effectiveSplit ? "secondary" : "ghost"}
                  size="icon-sm"
                  onClick={toggleSplitMode}
                  title={effectiveSplit ? t("accounts.detailSheet.splitOff") : t("accounts.detailSheet.splitOn")}
                  aria-label={
                    effectiveSplit ? t("accounts.detailSheet.splitOff") : t("accounts.detailSheet.splitOn")
                  }
                >
                  <Columns2 className="size-4" />
                </Button>
              ) : null}
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                disabled={!canGoPrev}
                onClick={guardedPrev}
                title={t("accounts.detailPrev")}
                aria-label={t("accounts.detailPrev")}
              >
                <ChevronLeft className="size-4" />
              </Button>
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                disabled={!canGoNext}
                onClick={guardedNext}
                title={t("accounts.detailNext")}
                aria-label={t("accounts.detailNext")}
              >
                <ChevronRight className="size-4" />
              </Button>
            </div>
          }
          headerExtra={
            <>
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border/80 bg-muted/35 px-3 py-2">
                <div className="flex flex-wrap items-center gap-2">
                  <div className="inline-flex shrink-0 items-center gap-1.5">
                    <StatusBadge
                      status={getAccountStatusBadgeStatus(account)}
                      detail={rateWindow ?? undefined}
                      errorMessage={account.error_message}
                    />
                    <AccountIntelligenceActions
                      bar={intelligenceBar}
                      accountID={account.id}
                      accountName={account.email || account.name}
                    />
                  </div>
                  <span className="font-mono text-[11px] tabular-nums text-muted-foreground">
                    {t("accounts.detailSheet.scoreConcurrency", { score: dispatchScore, concurrency: concurrencyLimit })}
                  </span>
                </div>

                <div className="flex items-center gap-2.5">
                  <button
                    type="button"
                    onClick={onToggleLock}
                    title={
                      account.locked
                        ? t("accounts.actionUnlockAccount")
                        : t("accounts.actionLockAccount")
                    }
                    className={`inline-flex items-center gap-1 rounded-md border px-2 py-1 text-[11px] font-medium transition-colors ${
                      account.locked
                        ? "border-blue-500/35 bg-blue-500/12 text-blue-700 hover:bg-blue-500/20 dark:text-blue-300"
                        : "border-border bg-background/80 text-muted-foreground hover:bg-muted hover:text-foreground"
                    }`}
                  >
                    {account.locked ? (
                      <Lock className="size-3" />
                    ) : (
                      <Unlock className="size-3" />
                    )}
                    <span>{account.locked ? t("accounts.filterLocked") : t("accounts.lock")}</span>
                  </button>

                  <div className="flex items-center gap-1.5">
                    <span className="text-[11px] font-medium text-muted-foreground">
                      {t("accounts.detailSheet.schedule")}
                    </span>
                    <Switch
                      checked={account.enabled !== false}
                      onCheckedChange={() => onToggleEnabled()}
                      aria-label={
                        account.enabled === false
                          ? t("accounts.actionEnableScheduling")
                          : t("accounts.actionDisableScheduling")
                      }
                    />
                  </div>
                </div>
              </div>

              {hasConfigTab && !effectiveSplit ? (
                <div
                  className="grid grid-cols-2 gap-1 rounded-xl border border-border/80 bg-muted/40 p-1 text-xs"
                  role="tablist"
                >
                  <button
                    type="button"
                    role="tab"
                    aria-selected={activeTab === "overview"}
                    onClick={() => setActiveTab("overview")}
                    className={`flex items-center justify-center gap-1.5 rounded-lg py-1.5 font-medium transition-all ${
                      activeTab === "overview"
                        ? "bg-background font-semibold text-foreground shadow-2xs"
                        : "text-muted-foreground hover:text-foreground"
                    }`}
                  >
                    <span>{t("accounts.detailSheet.tabOverview")}</span>
                  </button>
                  <button
                    type="button"
                    role="tab"
                    aria-selected={activeTab === "config"}
                    onClick={() => setActiveTab("config")}
                    className={`flex items-center justify-center gap-1.5 rounded-lg py-1.5 font-medium transition-all ${
                      activeTab === "config"
                        ? "bg-background font-semibold text-foreground shadow-2xs"
                        : "text-muted-foreground hover:text-foreground"
                    }`}
                  >
                    <span>{t("accounts.detailSheet.tabConfig")}</span>
                    {totalDirtyCount > 0 ? (
                      <span className="inline-flex size-4 items-center justify-center rounded-full bg-amber-500 text-[10px] font-bold text-white">
                        {totalDirtyCount}
                      </span>
                    ) : null}
                  </button>
                </div>
              ) : null}
            </>
          }
        >
          {effectiveSplit ? (
            <div className="grid min-h-0 flex-1 grid-cols-2 divide-x divide-border overflow-hidden">
              <div className="min-h-0 overflow-y-auto px-5 py-4 space-y-5">
                {overviewContent}
              </div>
              <div className="min-h-0 overflow-y-auto px-5 py-4 space-y-4">
                {configContent}
              </div>
            </div>
          ) : (
            <AccountDetailBody>
              {configVisible ? configContent : overviewContent}
            </AccountDetailBody>
          )}

          {dirtyPromptOpen ? (
            <div className="absolute inset-0 z-20 flex items-center justify-center bg-background/80 p-5 backdrop-blur-[2px]">
              <div className="w-full max-w-sm space-y-4 rounded-2xl border border-border bg-card p-5 shadow-2xl">
                <div className="space-y-1.5">
                  <h4 className="text-sm font-semibold text-foreground">
                    {t("accounts.detailSheet.dirtyPromptTitle", { count: totalDirtyCount })}
                  </h4>
                  <p className="text-xs leading-relaxed text-muted-foreground">
                    {t("accounts.detailSheet.dirtyPromptDesc")}
                  </p>
                </div>
                <div className="flex flex-wrap items-center justify-end gap-2">
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={anySaving}
                    onClick={() => void handleDirtyDecision("stay")}
                  >
                    {t("accounts.detailSheet.stay")}
                  </Button>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={anySaving}
                    className="text-destructive hover:bg-destructive/10 hover:text-destructive"
                    onClick={() => void handleDirtyDecision("discard")}
                  >
                    {t("accounts.detailSheet.discard")}
                  </Button>
                  <Button
                    type="button"
                    size="sm"
                    disabled={saveButtonDisabled}
                    onClick={() => void handleDirtyDecision("save")}
                  >
                    {anySaving ? (
                      <Loader2 className="size-3.5 animate-spin" />
                    ) : (
                      <Save className="size-3.5" />
                    )}
                    {t("accounts.detailSheet.saveAndContinue")}
                  </Button>
                </div>
              </div>
            </div>
          ) : null}

          <SheetFooter className="relative py-3 sm:py-3.5">
            {showSaveFooter ? (
              <div className="flex items-center justify-between gap-3">
                <div className="flex min-w-0 items-center gap-2 text-xs">
                  {totalDirtyCount > 0 ? (
                    <>
                      <span className="size-2 shrink-0 rounded-full bg-amber-500" />
                      <span className="truncate font-medium text-foreground">
                        {t("accounts.detailSheet.dirtyCount", { count: totalDirtyCount })}
                      </span>
                    </>
                  ) : (
                    <span className="truncate text-muted-foreground">
                      {t("accounts.detailSheet.allSynced")}
                    </span>
                  )}
                </div>
                <div className="flex shrink-0 items-center gap-2">
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={anySaving || totalDirtyCount === 0}
                    onClick={resetAllDrafts}
                  >
                    {t("accounts.detailSheet.reset")}
                  </Button>
                  <Button
                    type="button"
                    size="sm"
                    disabled={saveButtonDisabled}
                    onClick={() => void saveAllDrafts()}
                  >
                    {anySaving ? (
                      <Loader2 className="size-3.5 animate-spin" />
                    ) : (
                      <Save className="size-3.5" />
                    )}
                    {t("accounts.quickConfig.saveConfig")}
                  </Button>
                </div>
              </div>
            ) : (
              <div className="flex items-center justify-between gap-2">
                <div className="flex min-w-0 flex-1 items-center gap-2">
                  <Button
                    type="button"
                    variant="default"
                    size="sm"
                    className="flex-1"
                    onClick={onTest}
                  >
                    <FlaskConical className="size-3.5" />
                    {t("accounts.testConnection")}
                  </Button>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    className="flex-1"
                    disabled={refreshDisabled}
                    onClick={onRefresh}
                  >
                    <RefreshCw
                      className={`size-3.5 ${refreshing ? "animate-spin" : ""}`}
                    />
                    {refreshLabel}
                  </Button>
                </div>

                <div ref={moreMenuRef} className="relative shrink-0">
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() => setMoreMenuOpen((prev) => !prev)}
                    aria-expanded={moreMenuOpen}
                    aria-haspopup="menu"
                    title={t("accounts.rowActions")}
                  >
                    <MoreHorizontal className="size-4" />
                    <span>{t("common.more")}</span>
                  </Button>

                  {moreMenuOpen ? (
                    <div
                      role="menu"
                      data-slot="sheet-more-menu"
                      className="absolute right-0 bottom-full z-30 mb-2 w-52 rounded-xl border border-border bg-popover p-1.5 text-xs text-popover-foreground shadow-xl"
                    >
                      <button
                        type="button"
                        role="menuitem"
                        onClick={() => {
                          setMoreMenuOpen(false);
                          onEdit();
                        }}
                        className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left transition-colors hover:bg-muted"
                      >
                        <Pencil className="size-3.5 text-muted-foreground" />
                        <span>{t("accounts.editScheduler")}</span>
                      </button>
                      <button
                        type="button"
                        role="menuitem"
                        onClick={() => {
                          setMoreMenuOpen(false);
                          onUsage();
                        }}
                        className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left transition-colors hover:bg-muted"
                      >
                        <BarChart3 className="size-3.5 text-muted-foreground" />
                        <span>{t("accounts.usageDetail")}</span>
                      </button>
                      {onChannelMonitor ? (
                        <button
                          type="button"
                          role="menuitem"
                          onClick={() => {
                            setMoreMenuOpen(false);
                            onChannelMonitor();
                          }}
                          className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left transition-colors hover:bg-muted"
                        >
                          <RadioTower className="size-3.5 text-emerald-600 dark:text-emerald-400" />
                          <span>{t("nav.channelMonitor")}</span>
                        </button>
                      ) : null}
                      {showAuthJson ? (
                        <button
                          type="button"
                          role="menuitem"
                          disabled={authJsonDisabled}
                          onClick={() => {
                            setMoreMenuOpen(false);
                            onGenerateAuthJson();
                          }}
                          className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left transition-colors hover:bg-muted disabled:pointer-events-none disabled:opacity-45"
                        >
                          <FileJson className="size-3.5 text-muted-foreground" />
                          <span>{authJsonLabel}</span>
                        </button>
                      ) : null}
                      <button
                        type="button"
                        role="menuitem"
                        onClick={() => {
                          setMoreMenuOpen(false);
                          onResetStatus();
                        }}
                        className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left transition-colors hover:bg-muted"
                      >
                        <RotateCcw className="size-3.5 text-muted-foreground" />
                        <span>{t("accounts.resetStatus")}</span>
                      </button>
                      {showResetCredits ? (
                        <button
                          type="button"
                          role="menuitem"
                          disabled={resetCredits <= 0}
                          onClick={() => {
                            setMoreMenuOpen(false);
                            onResetCredits();
                          }}
                          className="flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-2 text-left transition-colors hover:bg-muted disabled:pointer-events-none disabled:opacity-45"
                        >
                          <span className="inline-flex items-center gap-2">
                            <Timer className="size-3.5 text-muted-foreground" />
                            <span>{t("accounts.resetCreditsButton")}</span>
                          </span>
                          <span className="font-mono text-[11px] text-muted-foreground">
                            {resetCredits}
                          </span>
                        </button>
                      ) : null}
                      <div className="my-1 border-t border-border" />
                      <button
                        type="button"
                        role="menuitem"
                        onClick={() => {
                          setMoreMenuOpen(false);
                          onDelete();
                        }}
                        className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left font-medium text-destructive transition-colors hover:bg-destructive/10"
                      >
                        <Trash2 className="size-3.5" />
                        <span>{t("accounts.deleteAccount")}</span>
                      </button>
                    </div>
                  ) : null}
                </div>
              </div>
            )}
          </SheetFooter>
        </AccountDetailContent>
      ) : null}
    </Sheet>
  );
}
