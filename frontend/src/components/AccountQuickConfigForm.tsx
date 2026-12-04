import type { ChangeEvent } from "react";
import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Fingerprint, Gauge, Globe, Tag } from "lucide-react";
import type {
  AccountGroup,
  AccountRow,
  CodexFingerprintMode,
} from "../types";
import { api } from "../api";
import { useToast } from "../hooks/useToast";
import { getErrorMessage } from "../utils/error";
import {
  accountHasQuickConfigDetails,
  buildQuickConfigSavePayload,
  canSaveQuickConfig,
  countQuickConfigDirtyFields,
  formStateFromAccount,
  isAbortError,
  isQuickConfigFormCurrent,
  type QuickConfigFormState,
  type QuickConfigLoadStatus,
  type QuickConfigReadySaveError,
} from "../lib/accountQuickConfig";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import ChipInput from "./ChipInput";
import AccountGroupMultiSelect from "./AccountGroupMultiSelect";
import StateShell from "./StateShell";

function formatSignedNumber(value: number): string {
  if (value > 0) return `+${value}`;
  return String(value);
}

function getDefaultScoreBias(planType?: string | null): number {
  const normalized = (planType || "").toLowerCase();
  if (
    normalized.includes("pro") ||
    normalized.includes("plus") ||
    normalized.includes("team")
  ) {
    return 50;
  }
  return 0;
}

const SAVE_ERROR_TOAST: Record<QuickConfigReadySaveError, string> = {
  invalid_headers: "自定义请求头必须是 JSON 对象，且所有值必须是字符串",
  invalid_score: "自定义加权分必须在 -200 到 200 之间",
  invalid_concurrency: "基础并发覆盖必须大于等于 1",
  invalid_priority: "调度优先级必须在 -100 到 100 之间",
};

export interface UseAccountQuickConfigOptions {
  account: AccountRow | null;
  active: boolean;
  includeFingerprint: boolean;
  includeHeaders: boolean;
  onSaved?: () => void;
}

export interface AccountQuickConfigController {
  form: QuickConfigFormState | null;
  initialForm: QuickConfigFormState | null;
  loadStatus: QuickConfigLoadStatus;
  loadError: string;
  saving: boolean;
  formCurrent: boolean;
  detailsReady: boolean;
  saveEnabled: boolean;
  dirtyCount: number;
  patchForm: (patch: Partial<QuickConfigFormState>) => void;
  retryLoad: () => void;
  reset: () => void;
  save: (options?: { silentToast?: boolean }) => Promise<boolean>;
}

export function useAccountQuickConfig({
  account,
  active,
  includeFingerprint,
  includeHeaders,
  onSaved,
}: UseAccountQuickConfigOptions): AccountQuickConfigController {
  const { showToast } = useToast();

  const [saving, setSaving] = useState(false);
  const [loadStatus, setLoadStatus] = useState<QuickConfigLoadStatus>("loading");
  const [loadError, setLoadError] = useState("");
  const [retryNonce, setRetryNonce] = useState(0);
  const [initialForm, setInitialForm] = useState<QuickConfigFormState | null>(null);
  const [form, setForm] = useState<QuickConfigFormState | null>(null);
  const [syncedId, setSyncedId] = useState<number | null>(null);

  const accountId = account?.id ?? null;
  const detailLoaded = Boolean(account?.detail_loaded);

  if (accountId !== syncedId) {
    setSyncedId(accountId);
    if (account && accountHasQuickConfigDetails(account)) {
      const next = formStateFromAccount(account);
      setInitialForm(next);
      setForm(next);
      setLoadStatus("ready");
      setLoadError("");
    } else {
      setInitialForm(null);
      setForm(null);
      setLoadStatus("loading");
      setLoadError("");
    }
  }

  // If the parent asynchronously upgrades the same account with detail_loaded=true
  // while we were still waiting on details, adopt it immediately without refetching.
  useEffect(() => {
    if (!account || !detailLoaded) return;
    if (loadStatus === "ready" && isQuickConfigFormCurrent(form, account.id)) {
      return;
    }
    const next = formStateFromAccount(account);
    setInitialForm(next);
    setForm(next);
    setLoadStatus("ready");
    setLoadError("");
  }, [account, detailLoaded, form, loadStatus]);

  useEffect(() => {
    if (!active || accountId == null || detailLoaded) {
      return undefined;
    }
    if (loadStatus === "ready" && isQuickConfigFormCurrent(form, accountId)) {
      return undefined;
    }

    const controller = new AbortController();
    setInitialForm(null);
    setForm(null);
    setLoadStatus("loading");
    setLoadError("");
    void api
      .getAccount(accountId, controller.signal)
      .then((detailed) => {
        if (controller.signal.aborted) return;
        const next = formStateFromAccount(detailed);
        setInitialForm(next);
        setForm(next);
        setLoadStatus("ready");
      })
      .catch((error: unknown) => {
        if (isAbortError(error) || controller.signal.aborted) return;
        const message = getErrorMessage(error);
        setInitialForm(null);
        setForm(null);
        setLoadStatus("error");
        setLoadError(message);
        showToast(message, "error");
      });

    return () => {
      controller.abort();
    };
  }, [active, accountId, detailLoaded, retryNonce, showToast]);

  const formCurrent = isQuickConfigFormCurrent(form, accountId);
  const detailsReady = loadStatus === "ready" && formCurrent;
  const saveEnabled = canSaveQuickConfig({
    status: loadStatus,
    saving,
    form,
    accountId,
  });

  const dirtyCount = useMemo(
    () =>
      countQuickConfigDirtyFields(initialForm, form, {
        includeFingerprint,
        includeHeaders,
      }),
    [initialForm, form, includeFingerprint, includeHeaders],
  );

  const patchForm = useCallback((patch: Partial<QuickConfigFormState>) => {
    setForm((current) => (current ? { ...current, ...patch } : current));
  }, []);

  const retryLoad = useCallback(() => {
    setInitialForm(null);
    setForm(null);
    setLoadStatus("loading");
    setLoadError("");
    setRetryNonce((value) => value + 1);
  }, []);

  const reset = useCallback(() => {
    if (initialForm) {
      setForm({
        ...initialForm,
        tags: [...initialForm.tags],
        groupIds: [...initialForm.groupIds],
        initialGroupIds: [...initialForm.initialGroupIds],
      });
    }
  }, [initialForm]);

  const save = useCallback(
    async (options?: { silentToast?: boolean }): Promise<boolean> => {
      if (!account || !saveEnabled) return false;
      const result = buildQuickConfigSavePayload(form, detailsReady, {
        includeFingerprint,
        includeHeaders,
      });
      if (!result.ok) {
        if (result.error !== "not_ready") {
          showToast(SAVE_ERROR_TOAST[result.error], "error");
        }
        return false;
      }

      setSaving(true);
      try {
        await api.updateAccountScheduler(account.id, result.payload);
        if (form) {
          const committed: QuickConfigFormState = {
            ...form,
            tags: [...form.tags],
            groupIds: [...form.groupIds],
            initialGroupIds: [...form.groupIds],
          };
          setInitialForm(committed);
          setForm(committed);
        }
        if (!options?.silentToast) {
          showToast(
            includeFingerprint ? "账号配置与设备指纹已保存" : "账号调度配置已保存",
          );
        }
        onSaved?.();
        return true;
      } catch (err) {
        showToast(`保存失败: ${getErrorMessage(err)}`, "error");
        return false;
      } finally {
        setSaving(false);
      }
    },
    [
      account,
      saveEnabled,
      form,
      detailsReady,
      includeFingerprint,
      includeHeaders,
      showToast,
      onSaved,
    ],
  );

  return {
    form,
    initialForm,
    loadStatus,
    loadError,
    saving,
    formCurrent,
    detailsReady,
    saveEnabled,
    dirtyCount,
    patchForm,
    retryLoad,
    reset,
    save,
  };
}

export interface AccountQuickConfigFormProps {
  account: AccountRow;
  groups: AccountGroup[];
  controller: AccountQuickConfigController;
  includeFingerprint: boolean;
  includeHeaders: boolean;
}

export default function AccountQuickConfigForm({
  account,
  groups,
  controller,
  includeFingerprint,
  includeHeaders,
}: AccountQuickConfigFormProps) {
  const { t } = useTranslation();
  const { form, loadStatus, loadError, formCurrent, patchForm, retryLoad } =
    controller;

  const fingerprintOptions: { value: CodexFingerprintMode; label: string }[] = [
    { value: "off", label: t("accounts.codexFingerprintModeOff") },
    { value: "device", label: t("accounts.codexFingerprintModeDevice") },
    { value: "session", label: t("accounts.codexFingerprintModeSession") },
    {
      value: "single_machine_multi_window",
      label: t("accounts.codexFingerprintModeSessionIdentity"),
    },
    { value: "full", label: t("accounts.codexFingerprintModeFull") },
  ];

  const fingerprintDetails: Record<CodexFingerprintMode, string> = {
    off: t("accounts.codexFingerprintModeOffDetail"),
    device: t("accounts.codexFingerprintModeDeviceDetail"),
    session: t("accounts.codexFingerprintModeSessionDetail"),
    single_machine_multi_window: t(
      "accounts.codexFingerprintModeSessionIdentityDetail",
    ),
    full: t("accounts.codexFingerprintModeFullDetail"),
  };

  const fingerprintMode = form?.fingerprintMode ?? "off";
  const scoreMode = form?.scoreMode ?? "default";
  const concurrencyMode = form?.concurrencyMode ?? "default";

  return (
    <StateShell
      variant="section"
      loading={loadStatus === "loading" || (loadStatus === "ready" && !formCurrent)}
      error={loadStatus === "error" ? loadError || t("common.loadFailed") : null}
      onRetry={retryLoad}
      loadingTitle={t("common.loading")}
      loadingDescription={t("accounts.quickConfigLoadingDesc")}
      errorTitle={t("common.loadFailed")}
    >
      {form ? (
        <div className="space-y-4">
          {includeFingerprint ? (
            <div className="space-y-3 rounded-xl border border-border/70 bg-card p-3.5 shadow-2xs">
              <div className="flex items-center gap-2 border-b border-border/50 pb-2">
                <Fingerprint className="size-4 text-teal-500" />
                <span className="text-xs font-bold uppercase tracking-wider text-foreground">
                  {t("accounts.codexFingerprintModeTitle")}
                </span>
              </div>
              <p className="text-xs leading-relaxed text-muted-foreground">
                {t("accounts.codexFingerprintModeHint")}
              </p>
              <div className="grid grid-cols-2 gap-1.5 rounded-xl border border-border/70 bg-muted/30 p-1">
                {fingerprintOptions.map((opt) => (
                  <button
                    key={opt.value}
                    type="button"
                    onClick={() => patchForm({ fingerprintMode: opt.value })}
                    className={`rounded-lg px-2.5 py-1.5 text-xs font-semibold transition-all duration-150 ${
                      fingerprintMode === opt.value
                        ? "bg-primary font-bold text-primary-foreground shadow-xs ring-1 ring-primary/30"
                        : "text-muted-foreground hover:bg-background/60 hover:text-foreground"
                    }`}
                  >
                    {opt.label}
                  </button>
                ))}
              </div>
              <div className="rounded-lg border border-border/50 bg-muted/20 p-2.5 text-xs text-muted-foreground">
                {fingerprintDetails[fingerprintMode]}
              </div>
            </div>
          ) : null}

          <div className="space-y-3.5 rounded-xl border border-border/70 bg-card p-3.5 shadow-2xs">
            <div className="flex items-center gap-2 border-b border-border/50 pb-2">
              <Gauge className="size-4 text-amber-500" />
              <span className="text-xs font-bold uppercase tracking-wider text-foreground">
                调度与并发加权
              </span>
            </div>

            <div className="space-y-2">
              <div className="flex items-center justify-between text-xs font-semibold">
                <span className="text-foreground">
                  {t("accounts.schedulerScoreLabel")}
                </span>
                <span className="text-[11px] text-muted-foreground">
                  {t("accounts.schedulerScoreHint")}
                </span>
              </div>
              <div className="flex gap-2">
                <button
                  type="button"
                  onClick={() => patchForm({ scoreMode: "default" })}
                  className={`flex-1 rounded-lg px-3 py-1.5 text-xs font-semibold transition-all ${
                    scoreMode === "default"
                      ? "bg-primary text-primary-foreground shadow-2xs"
                      : "bg-muted/60 text-muted-foreground hover:bg-muted"
                  }`}
                >
                  {t("accounts.schedulerScoreAuto")}
                </button>
                <button
                  type="button"
                  onClick={() => patchForm({ scoreMode: "custom" })}
                  className={`flex-1 rounded-lg px-3 py-1.5 text-xs font-semibold transition-all ${
                    scoreMode === "custom"
                      ? "bg-primary text-primary-foreground shadow-2xs"
                      : "bg-muted/60 text-muted-foreground hover:bg-muted"
                  }`}
                >
                  {t("accounts.schedulerCustom")}
                </button>
              </div>
              {scoreMode === "default" ? (
                <div className="flex items-center justify-between rounded-lg border border-border/60 bg-muted/20 px-3 py-2 text-xs text-muted-foreground">
                  <span>跟随套餐默认</span>
                  <span className="font-mono font-bold text-primary">
                    {formatSignedNumber(getDefaultScoreBias(account.plan_type))}
                  </span>
                </div>
              ) : (
                <Input
                  inputMode="numeric"
                  value={form.scoreInput}
                  onChange={(e: ChangeEvent<HTMLInputElement>) =>
                    patchForm({ scoreInput: e.target.value })
                  }
                  placeholder={t("accounts.schedulerScorePlaceholder")}
                />
              )}
            </div>

            <div className="space-y-2 border-t border-border/40 pt-2">
              <div className="flex items-center justify-between text-xs font-semibold">
                <span className="text-foreground">
                  {t("accounts.schedulerConcurrencyLabel")}
                </span>
                <span className="text-[11px] text-muted-foreground">
                  {t("accounts.schedulerConcurrencyHint")}
                </span>
              </div>
              <div className="flex gap-2">
                <button
                  type="button"
                  onClick={() => patchForm({ concurrencyMode: "default" })}
                  className={`flex-1 rounded-lg px-3 py-1.5 text-xs font-semibold transition-all ${
                    concurrencyMode === "default"
                      ? "bg-primary text-primary-foreground shadow-2xs"
                      : "bg-muted/60 text-muted-foreground hover:bg-muted"
                  }`}
                >
                  {t("accounts.schedulerConcurrencyAuto")}
                </button>
                <button
                  type="button"
                  onClick={() => patchForm({ concurrencyMode: "custom" })}
                  className={`flex-1 rounded-lg px-3 py-1.5 text-xs font-semibold transition-all ${
                    concurrencyMode === "custom"
                      ? "bg-primary text-primary-foreground shadow-2xs"
                      : "bg-muted/60 text-muted-foreground hover:bg-muted"
                  }`}
                >
                  {t("accounts.schedulerCustom")}
                </button>
              </div>
              {concurrencyMode === "default" ? (
                <div className="flex items-center justify-between rounded-lg border border-border/60 bg-muted/20 px-3 py-2 text-xs text-muted-foreground">
                  <span>跟随分组/全局</span>
                  <span className="font-mono font-bold text-primary">
                    {account.base_concurrency_effective ?? 2}
                  </span>
                </div>
              ) : (
                <Input
                  inputMode="numeric"
                  value={form.concurrencyInput}
                  onChange={(e: ChangeEvent<HTMLInputElement>) =>
                    patchForm({ concurrencyInput: e.target.value })
                  }
                  placeholder={t("accounts.schedulerConcurrencyPlaceholder")}
                />
              )}
            </div>

            <div className="space-y-1.5 border-t border-border/40 pt-2">
              <label className="block text-xs font-semibold text-foreground">
                {t("accounts.schedulerPriorityTitle")}
              </label>
              <Input
                inputMode="numeric"
                value={form.schedulerPriorityInput}
                onChange={(e: ChangeEvent<HTMLInputElement>) =>
                  patchForm({ schedulerPriorityInput: e.target.value })
                }
                placeholder={t("accounts.schedulerPriorityPlaceholder")}
              />
            </div>
          </div>

          <div className="space-y-3.5 rounded-xl border border-border/70 bg-card p-3.5 shadow-2xs">
            <div className="flex items-center gap-2 border-b border-border/50 pb-2">
              <Globe className="size-4 text-indigo-500" />
              <span className="text-xs font-bold uppercase tracking-wider text-foreground">
                防护与网络代理
              </span>
            </div>

            <div className="flex items-center justify-between gap-3">
              <div>
                <div className="text-xs font-semibold text-foreground">
                  {t("accounts.schedulerSkipWarmLabel")}
                </div>
                <div className="text-[11px] text-muted-foreground">
                  {t("accounts.schedulerSkipWarmHint")}
                </div>
              </div>
              <Switch
                checked={form.skipWarmTier}
                onCheckedChange={(checked) =>
                  patchForm({ skipWarmTier: checked })
                }
              />
            </div>

            <div className="flex items-center justify-between gap-3">
              <div>
                <div className="text-xs font-semibold text-foreground">
                  {t("accounts.schedulerKeepConcurrencyLabel")}
                </div>
                <div className="text-[11px] text-muted-foreground">
                  {t("accounts.schedulerKeepConcurrencyHint")}
                </div>
              </div>
              <Switch
                checked={form.keepConcurrencyOnDegrade}
                onCheckedChange={(checked) =>
                  patchForm({ keepConcurrencyOnDegrade: checked })
                }
              />
            </div>

            <div className="space-y-1.5 border-t border-border/40 pt-2">
              <label className="block text-xs font-semibold text-foreground">
                代理服务器 (Proxy URL)
              </label>
              <Input
                value={form.proxyUrl}
                onChange={(e: ChangeEvent<HTMLInputElement>) =>
                  patchForm({ proxyUrl: e.target.value })
                }
                placeholder="http://user:pass@host:port"
              />
            </div>

            {includeHeaders ? (
              <>
                <div className="space-y-1.5">
                  <label
                    className="block text-xs font-semibold text-foreground"
                    htmlFor="upstream-request-id-header"
                  >
                    上游请求 ID 响应头
                  </label>
                  <Input
                    id="upstream-request-id-header"
                    maxLength={64}
                    value={form.upstreamRequestIdHeader}
                    onChange={(e: ChangeEvent<HTMLInputElement>) =>
                      patchForm({ upstreamRequestIdHeader: e.target.value })
                    }
                    placeholder="自动识别 X-Request-ID / Request-ID"
                  />
                  <p className="text-[11px] text-muted-foreground">
                    填写上游用于定位请求的响应头名称，留空自动识别。WebSocket 轮次不记录握手请求 ID。
                  </p>
                </div>

                <div className="space-y-1.5 border-t border-border/40 pt-2">
                  <label className="block text-xs font-semibold text-foreground">
                    自定义请求头 JSON
                  </label>
                  <textarea
                    rows={3}
                    value={form.customHeadersText}
                    onChange={(e: ChangeEvent<HTMLTextAreaElement>) =>
                      patchForm({ customHeadersText: e.target.value })
                    }
                    placeholder='{"Chatgpt-Account-Id": "workspace-id"}'
                    className="w-full rounded-lg border border-input bg-background px-3 py-2 font-mono text-xs shadow-2xs focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  />
                </div>
              </>
            ) : null}
          </div>

          <div className="space-y-3.5 rounded-xl border border-border/70 bg-card p-3.5 shadow-2xs">
            <div className="flex items-center gap-2 border-b border-border/50 pb-2">
              <Tag className="size-4 text-violet-500" />
              <span className="text-xs font-bold uppercase tracking-wider text-foreground">
                标签与分组
              </span>
            </div>

            <div className="space-y-1.5">
              <label className="block text-xs font-semibold text-foreground">
                {t("accounts.tagsLabel")}
              </label>
              <ChipInput
                value={form.tags}
                onChange={(tags) => patchForm({ tags })}
                placeholder={t("accounts.tagsPlaceholder")}
                maxVisible={3}
              />
            </div>

            <div className="space-y-1.5 border-t border-border/40 pt-2">
              <label className="block text-xs font-semibold text-foreground">
                {t("accounts.groupsLabel")}
              </label>
              <AccountGroupMultiSelect
                groups={groups}
                value={form.groupIds}
                onChange={(groupIds) => patchForm({ groupIds })}
                allLabel={t("accounts.groupsUnbound")}
                selectedLabel={t("accounts.groupsSelected", {
                  count: form.groupIds.length,
                })}
                placeholder={t("accounts.groupsPlaceholder")}
                emptyLabel={t("accounts.groupsNone")}
                emptyHint={t("accounts.groupsSelectHint")}
              />
            </div>
          </div>
        </div>
      ) : null}
    </StateShell>
  );
}
