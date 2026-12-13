import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  Activity,
  AlertTriangle,
  Boxes,
  Flame,
  Gauge,
  Globe,
  KeyRound,
  Loader2,
  Network,
  Pencil,
  RotateCw,
  ShieldAlert,
  ShieldCheck,
  Sliders,
  Tag,
  Timer,
  UserRound,
  Zap,
} from "lucide-react";
import { api } from "../../api";
import type { ProxyRow } from "../../api";
import type {
  AccountGroup,
  AccountRow,
  AntigravityAuthKind,
  APIKeyRow,
  UpdateAntigravityAccountRequest,
} from "../../types";
import Modal from "../../components/Modal";
import APIKeyMultiSelect from "../../components/APIKeyMultiSelect";
import ChipInput from "../../components/ChipInput";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { useToast } from "../../hooks/useToast";
import { GOOGLE_INTERACTIONS_DEFAULT_MODELS } from "../../lib/antigravityModels";
import { accountLabel, parseModelList } from "../../lib/antigravityQuota";
import {
  buildSchedulerPatch,
  schedulerDraftFromAccount,
  type AntigravitySchedulerDraft,
  type AntigravitySchedulerError,
} from "../../lib/antigravityScheduler";
import { getErrorMessage } from "../../utils/error";
import { formatBeijingTime } from "../../utils/time";
import {
  AccountMetadataFields,
  APIKeyModelFields,
  FieldHint,
  FieldLabel,
  SecretInput,
  TEXTAREA_CLASS,
} from "./AntigravityFormFields";
import { AccountAvatar, AntigravityAuthKindChip } from "./AntigravityStatePanel";

type EditSection = "basic" | "dispatch" | "safety" | "network";

interface EditDraft {
  name: string;
  authKind: AntigravityAuthKind;
  authJson: string;
  apiKey: string;
  models: string;
  modelMapping: string;
  proxyUrl: string;
  groupIds: number[];
  userProjectId: string;
}

const EMPTY_EDIT_DRAFT: EditDraft = {
  name: "",
  authKind: "oauth",
  authJson: "",
  apiKey: "",
  models: "",
  modelMapping: "",
  proxyUrl: "",
  groupIds: [],
  userProjectId: "",
};

const SCHEDULER_ERROR_KEYS: Record<AntigravitySchedulerError, string> = {
  score: "accounts.schedulerScoreRange",
  concurrency: "accounts.schedulerConcurrencyRange",
  priority: "accounts.schedulerPriorityRange",
  dispatchLimit: "accounts.dispatchCountLimitRange",
  autoPause: "accounts.autoPauseThresholdRange",
};

function editDraftFromAccount(account: AccountRow): EditDraft {
  const authKind: AntigravityAuthKind =
    account.antigravity_auth_kind === "api_key" ? "api_key" : "oauth";
  return {
    name: account.name ?? "",
    authKind,
    authJson: "",
    apiKey: "",
    models: (account.antigravity_declared_models ?? (account.models?.length
      ? account.models
      : authKind === "api_key"
        ? GOOGLE_INTERACTIONS_DEFAULT_MODELS
        : [])
    ).join("\n"),
    modelMapping: account.model_mapping ?? "",
    proxyUrl: account.proxy_url ?? "",
    groupIds: account.group_ids ?? [],
    userProjectId: account.antigravity_user_project_id ?? "",
  };
}

function SummaryTile({ label, value }: { label: string; value: string }) {
  return (
    <div className="rounded-lg border border-border/70 bg-muted/25 px-2.5 py-2">
      <div className="truncate text-[10px] font-medium text-muted-foreground">
        {label}
      </div>
      <div className="mt-0.5 truncate font-mono text-sm font-semibold tabular-nums text-foreground">
        {value}
      </div>
    </div>
  );
}

/**
 * 编辑 Antigravity 账号。列表行是精简投影(detail_loaded=false),带密钥配置的
 * 字段(模型映射等)必须先拉完整详情再初始化草稿,否则保存会把它们清空。
 */
export default function AntigravityEditModal({
  account,
  proxies,
  groups,
  onCreateGroup,
  onClose,
  onSaved,
}: {
  account: AccountRow | null;
  proxies: ProxyRow[];
  groups: AccountGroup[];
  onCreateGroup: (name: string) => Promise<number | null>;
  onClose: () => void;
  onSaved: () => Promise<void> | void;
}) {
  const { t } = useTranslation();
  const { showToast } = useToast();
  const [editingAccount, setEditingAccount] = useState<AccountRow | null>(null);
  const [editDraft, setEditDraft] = useState<EditDraft>(EMPTY_EDIT_DRAFT);
  const [schedulerDraft, setSchedulerDraft] =
    useState<AntigravitySchedulerDraft | null>(null);
  const [activeSection, setActiveSection] = useState<EditSection>("basic");
  const [apiKeys, setAPIKeys] = useState<APIKeyRow[]>([]);
  const [editing, setEditing] = useState(false);
  const [editingDetailsLoading, setEditingDetailsLoading] = useState(false);
  const [editingDetailsError, setEditingDetailsError] = useState<string | null>(
    null,
  );
  const editLoadGenerationRef = useRef(0);

  const openEditor = async (account: AccountRow) => {
    const generation = editLoadGenerationRef.current + 1;
    editLoadGenerationRef.current = generation;
    setEditingAccount(account);
    setEditingDetailsError(null);
    setActiveSection("basic");

    if (account.detail_loaded !== false) {
      setEditDraft(editDraftFromAccount(account));
      setSchedulerDraft(schedulerDraftFromAccount(account));
      setEditingDetailsLoading(false);
      return;
    }

    setEditingDetailsLoading(true);
    try {
      const detail = await api.getAccount(account.id);
      if (editLoadGenerationRef.current !== generation) return;
      if (detail.id !== account.id) throw new Error(t("common.loadFailed"));
      setEditingAccount(detail);
      setEditDraft(editDraftFromAccount(detail));
      setSchedulerDraft(schedulerDraftFromAccount(detail));
    } catch (detailError) {
      if (editLoadGenerationRef.current === generation) {
        setEditingDetailsError(getErrorMessage(detailError));
      }
    } finally {
      if (editLoadGenerationRef.current === generation) {
        setEditingDetailsLoading(false);
      }
    }
  };

  // 父组件每次换一个编辑目标就重新 hydrate;openEditor 自身用 generation 防串。
  useEffect(() => {
    if (account) {
      void openEditor(account);
    } else {
      editLoadGenerationRef.current += 1;
      setEditingAccount(null);
      setEditingDetailsLoading(false);
      setEditingDetailsError(null);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [account]);

  // 「允许调用 Token」的候选列表;失败时按空列表处理(等同全部 Key 可调用)。
  const isOpen = account !== null;
  useEffect(() => {
    if (!isOpen) return;
    let cancelled = false;
    void api
      .getAPIKeys({ view: "lite" })
      .then((res) => {
        if (!cancelled) setAPIKeys(res.keys ?? []);
      })
      .catch(() => undefined);
    return () => {
      cancelled = true;
    };
  }, [isOpen]);

  const closeEditor = useCallback(() => {
    if (editing) return;
    editLoadGenerationRef.current += 1;
    onClose();
  }, [editing, onClose]);

  const schedulerValidation = useMemo(() => {
    if (!editingAccount || !schedulerDraft) return null;
    return buildSchedulerPatch(editingAccount, schedulerDraft);
  }, [editingAccount, schedulerDraft]);

  const schedulerError: AntigravitySchedulerError | null =
    schedulerValidation && "error" in schedulerValidation
      ? schedulerValidation.error
      : null;

  const dispatchInvalid =
    schedulerError === "score" ||
    schedulerError === "concurrency" ||
    schedulerError === "priority";
  const safetyInvalid =
    schedulerError === "dispatchLimit" || schedulerError === "autoPause";

  const handleEdit = async () => {
    if (
      !editingAccount ||
      !schedulerDraft ||
      editing ||
      editingDetailsLoading ||
      editingDetailsError
    ) {
      return;
    }
    const scheduler = buildSchedulerPatch(editingAccount, schedulerDraft);
    if ("error" in scheduler) {
      showToast(t(SCHEDULER_ERROR_KEYS[scheduler.error]), "error");
      return;
    }
    const payload: UpdateAntigravityAccountRequest = {
      name: editDraft.name.trim(),
      proxy_url: editDraft.proxyUrl.trim(),
      group_ids: editDraft.groupIds,
    };
    if (editDraft.authKind === "oauth" && editDraft.authJson.trim()) {
      payload.auth_json = editDraft.authJson.trim();
    }
    const userProjectId = editDraft.userProjectId.trim();
    if (
      editDraft.authKind === "oauth" &&
      userProjectId !== (editingAccount.antigravity_user_project_id ?? "")
    ) {
      payload.user_project_id = userProjectId;
    }
    if (editDraft.authKind === "api_key") {
      if (editDraft.apiKey.trim()) payload.api_key = editDraft.apiKey.trim();
      if (editDraft.models !== editDraftFromAccount(editingAccount).models) {
        payload.models = parseModelList(editDraft.models);
      }
      payload.model_mapping = editDraft.modelMapping.trim();
    }
    setEditing(true);
    try {
      const result = await api.updateAntigravityAccount(
        editingAccount.id,
        payload,
      );
      if (Object.keys(scheduler.patch).length > 0) {
        await api.updateAccountScheduler(editingAccount.id, scheduler.patch);
      }
      showToast(
        result.warning || t("antigravity.editSuccess"),
        result.warning ? "warning" : "success",
      );
      editLoadGenerationRef.current += 1;
      onClose();
      await onSaved();
    } catch (editError) {
      showToast(getErrorMessage(editError), "error");
    } finally {
      setEditing(false);
    }
  };

  const sectionItems: {
    id: EditSection;
    label: string;
    icon: typeof Gauge;
    invalid?: boolean;
  }[] = [
    {
      id: "basic",
      label: t("antigravity.editSectionBasic"),
      icon: UserRound,
    },
    ...(schedulerDraft
      ? [
          {
            id: "dispatch" as const,
            label: t("accounts.categoryDispatch"),
            icon: Gauge,
            invalid: dispatchInvalid,
          },
          {
            id: "safety" as const,
            label: t("accounts.categorySafety"),
            icon: ShieldCheck,
            invalid: safetyInvalid,
          },
        ]
      : []),
    {
      id: "network",
      label: t("accounts.categoryNetwork"),
      icon: Globe,
    },
  ];

  const liveScoreText = schedulerDraft?.scoreBias.trim()
    ? Number(schedulerDraft.scoreBias.trim()) > 0
      ? `+${schedulerDraft.scoreBias.trim()}`
      : schedulerDraft.scoreBias.trim()
    : t("accounts.editModal.defaultWithValue", { value: editingAccount?.score_bias_effective ?? 0 });
  const liveConcurrencyText =
    schedulerDraft?.concurrency.trim() ||
    String(editingAccount?.base_concurrency_effective ?? "-");
  const livePriorityText = schedulerDraft?.priority.trim() || "0";
  const liveDispatchLimitText =
    schedulerDraft?.dispatchLimit.trim() &&
    Number(schedulerDraft.dispatchLimit.trim()) > 0
      ? schedulerDraft.dispatchLimit.trim()
      : t("accounts.editModal.unlimited");

  return (
    <Modal
      show={account !== null}
      title={
        editingAccount ? (
          <div className="flex items-center gap-3">
            <AccountAvatar account={editingAccount} size={36} />
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-base font-semibold tracking-tight text-foreground">
                  {t("antigravity.editTitle")}
                </span>
                <span className="inline-flex items-center rounded-md border border-border/80 bg-muted/60 px-1.5 py-0.5 font-mono text-[11px] font-medium text-muted-foreground">
                  ID {editingAccount.id}
                </span>
                {editingAccount.plan_type ? (
                  <Badge
                    variant="outline"
                    className="h-5 rounded-md border-primary/25 bg-primary/8 px-1.5 text-[11px] font-semibold text-primary"
                  >
                    {editingAccount.plan_type}
                  </Badge>
                ) : null}
                <AntigravityAuthKindChip account={editingAccount} />
              </div>
              <p className="mt-0.5 truncate text-xs font-normal text-muted-foreground">
                {accountLabel(editingAccount)}
              </p>
            </div>
          </div>
        ) : (
          t("antigravity.editTitle")
        )
      }
      onClose={closeEditor}
      contentClassName="sm:max-w-[860px]"
      bodyClassName="flex flex-col overflow-hidden p-0 sm:p-0"
      footer={
        <div className="flex w-full items-center justify-between gap-3">
          <div className="min-w-0 text-xs">
            {schedulerError ? (
              <span className="inline-flex items-center gap-1.5 font-medium text-destructive">
                <AlertTriangle className="size-3.5 shrink-0" />
                <span className="truncate">
                  {t(SCHEDULER_ERROR_KEYS[schedulerError])}
                </span>
              </span>
            ) : null}
          </div>
          <div className="flex shrink-0 items-center gap-2">
            <Button variant="outline" onClick={closeEditor} disabled={editing}>
              {t("common.cancel")}
            </Button>
            <Button
              onClick={() => void handleEdit()}
              disabled={editing || editingDetailsLoading || Boolean(editingDetailsError) || Boolean(schedulerError)}
            >
              {editing ? (
                <Loader2 className="size-3.5 animate-spin" />
              ) : (
                <Pencil className="size-3.5" />
              )}
              {editing ? t("common.saving") : t("common.save")}
            </Button>
          </div>
        </div>
      }
    >
      {editingDetailsLoading ? (
        <div className="flex min-h-48 items-center justify-center gap-2 p-6 text-sm text-muted-foreground">
          <Loader2 className="size-4 animate-spin" />
          {t("antigravity.editDetailsLoading")}
        </div>
      ) : editingDetailsError ? (
        <div className="p-6">
          <div className="space-y-3 rounded-xl border border-destructive/30 bg-destructive/5 p-4 text-sm text-destructive">
            <p>
              {t("antigravity.editDetailsLoadFailed", {
                error: editingDetailsError,
              })}
            </p>
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() => {
                if (editingAccount) void openEditor(editingAccount);
              }}
            >
              <RotateCw className="size-3.5" />
              {t("common.retry")}
            </Button>
          </div>
        </div>
      ) : (
        <div className="flex min-h-0 flex-1 flex-col overflow-hidden md:flex-row">
          {/* 左侧分类导航 + 固定参数摘要（移动端自动切换为顶部横向胶囊） */}
          <aside className="flex shrink-0 flex-col border-b border-border/70 bg-muted/20 md:w-[224px] md:border-r md:border-b-0">
            <nav
              aria-label={t("accounts.editModal.navLabel")}
              className="flex gap-1 overflow-x-auto px-4 py-2.5 md:flex-col md:overflow-visible md:p-3"
            >
              {sectionItems.map((item) => {
                const Icon = item.icon;
                const active = activeSection === item.id;
                return (
                  <button
                    key={item.id}
                    type="button"
                    onClick={() => setActiveSection(item.id)}
                    className={`flex shrink-0 items-center justify-between gap-2 rounded-lg px-3 py-2 text-left text-xs font-medium transition-all ${
                      active
                        ? "bg-background font-semibold text-foreground shadow-2xs ring-1 ring-border/70"
                        : "text-muted-foreground hover:bg-background/50 hover:text-foreground"
                    }`}
                  >
                    <span className="flex items-center gap-2">
                      <Icon
                        className={`size-3.5 shrink-0 ${
                          active ? "text-primary" : "text-muted-foreground"
                        }`}
                      />
                      <span className="whitespace-nowrap">{item.label}</span>
                    </span>
                    {item.invalid ? (
                      <span
                        className="size-2 shrink-0 rounded-full bg-destructive"
                        title={t("accounts.editModal.sectionInvalid")}
                      />
                    ) : null}
                  </button>
                );
              })}
            </nav>

            {schedulerDraft ? (
              <div className="mt-auto hidden border-t border-border/70 p-3 md:block">
                <div className="rounded-xl border border-border/70 bg-card p-3 shadow-2xs">
                  <div className="mb-2.5 flex items-center gap-1.5 text-[11px] font-semibold uppercase tracking-wide text-muted-foreground">
                    <Activity className="size-3.5 text-primary" />
                    <span>{t("accounts.editModal.liveTitle")}</span>
                  </div>
                  <div className="grid grid-cols-2 gap-2">
                    <SummaryTile label={t("accounts.editModal.scoreBias")} value={liveScoreText} />
                    <SummaryTile label={t("accountGroups.baseConcurrency")} value={liveConcurrencyText} />
                    <SummaryTile label={t("accounts.editModal.priority")} value={livePriorityText} />
                    <SummaryTile label={t("accounts.editModal.dispatchLimit")} value={liveDispatchLimitText} />
                  </div>
                </div>
              </div>
            ) : null}
          </aside>

          {/* 右侧当前分区表单 */}
          <div className="min-h-0 flex-1 overflow-y-auto p-5 sm:p-6">
            {activeSection === "basic" ? (
              <div className="space-y-4">
                <section className="space-y-3 rounded-xl border border-border/75 bg-card p-4 shadow-2xs">
                  <div className="flex items-center gap-2 text-sm font-semibold text-foreground">
                    <span className="flex size-6 items-center justify-center rounded-md bg-primary/10 text-primary">
                      <UserRound className="size-3.5" />
                    </span>
                    <span>{t("antigravity.accountName")}</span>
                  </div>
                  <Input
                    value={editDraft.name}
                    onChange={(event) =>
                      setEditDraft((current) => ({
                        ...current,
                        name: event.target.value,
                      }))
                    }
                  />
                </section>

                <section className="space-y-3.5 rounded-xl border border-border/75 bg-card p-4 shadow-2xs">
                  <div>
                    <div className="flex items-center gap-2 text-sm font-semibold text-foreground">
                      <span className="flex size-6 items-center justify-center rounded-md bg-primary/10 text-primary">
                        <KeyRound className="size-3.5" />
                      </span>
                      <span>{t("antigravity.editSectionCredential")}</span>
                    </div>
                    <p className="mt-1.5 text-xs leading-relaxed text-muted-foreground">
                      {t("antigravity.editSectionCredentialHint")}
                    </p>
                  </div>

                  {editDraft.authKind === "oauth" ? (
                    <>
                      <label className="block space-y-1.5">
                        <FieldLabel>
                          {t("antigravity.replacementAuthJson")}
                        </FieldLabel>
                        <textarea
                          value={editDraft.authJson}
                          onChange={(event) =>
                            setEditDraft((current) => ({
                              ...current,
                              authJson: event.target.value,
                            }))
                          }
                          rows={4}
                          spellCheck={false}
                          placeholder={t(
                            "antigravity.replacementAuthJsonPlaceholder",
                          )}
                          className={TEXTAREA_CLASS}
                        />
                        <FieldHint>
                          {t("antigravity.replacementAuthJsonHint")}
                        </FieldHint>
                      </label>

                      <label className="block space-y-1.5 border-t border-border/50 pt-3">
                        <FieldLabel>
                          {t("antigravity.userProjectId")}
                        </FieldLabel>
                        <Input
                          value={editDraft.userProjectId}
                          onChange={(event) =>
                            setEditDraft((current) => ({
                              ...current,
                              userProjectId: event.target.value,
                            }))
                          }
                          spellCheck={false}
                          placeholder={t("antigravity.userProjectIdPlaceholder")}
                          className="font-mono text-xs"
                        />
                        <FieldHint>
                          {t("antigravity.userProjectIdHint")}
                        </FieldHint>
                      </label>
                    </>
                  ) : (
                    <label className="block space-y-1.5">
                      <FieldLabel>
                        {t("antigravity.replacementApiKey")}
                      </FieldLabel>
                      <SecretInput
                        value={editDraft.apiKey}
                        onChange={(apiKey) =>
                          setEditDraft((current) => ({ ...current, apiKey }))
                        }
                        placeholder={t(
                          "antigravity.replacementApiKeyPlaceholder",
                        )}
                      />
                      <FieldHint>
                        {t("antigravity.replacementApiKeyHint")}
                      </FieldHint>
                    </label>
                  )}
                </section>

                {editDraft.authKind === "api_key" ? (
                  <section className="space-y-3 rounded-xl border border-border/75 bg-card p-4 shadow-2xs">
                    <div className="flex items-center gap-2 text-sm font-semibold text-foreground">
                      <span className="flex size-6 items-center justify-center rounded-md bg-primary/10 text-primary">
                        <Boxes className="size-3.5" />
                      </span>
                      <span>{t("antigravity.editSectionModels")}</span>
                    </div>
                    <APIKeyModelFields
                      models={editDraft.models}
                      modelMapping={editDraft.modelMapping}
                      onModelsChange={(models) =>
                        setEditDraft((current) => ({ ...current, models }))
                      }
                      onModelMappingChange={(modelMapping) =>
                        setEditDraft((current) => ({
                          ...current,
                          modelMapping,
                        }))
                      }
                    />
                  </section>
                ) : null}
              </div>
            ) : null}

            {activeSection === "dispatch" && schedulerDraft ? (
              <div className="space-y-4">
                <div className="grid gap-4 sm:grid-cols-2">
                  <section className="flex flex-col justify-between rounded-xl border border-border/75 bg-card p-4 shadow-2xs">
                    <div>
                      <div className="flex items-center gap-2 text-sm font-semibold text-foreground">
                        <span className="flex size-6 items-center justify-center rounded-md bg-primary/10 text-primary">
                          <Gauge className="size-3.5" />
                        </span>
                        <span>{t("accounts.schedulerScoreLabel")}</span>
                      </div>
                      <p className="mt-1.5 text-xs leading-relaxed text-muted-foreground">
                        {t("antigravity.scoreBiasHint")}
                      </p>
                    </div>
                    <div className="mt-4 space-y-1.5">
                      <Input
                        value={schedulerDraft.scoreBias}
                        onChange={(e) =>
                          setSchedulerDraft({
                            ...schedulerDraft,
                            scoreBias: e.target.value,
                          })
                        }
                        placeholder={t("accounts.schedulerScorePlaceholder")}
                        inputMode="numeric"
                      />
                      {schedulerError === "score" ? (
                        <p className="text-[11px] text-destructive">
                          {t("accounts.schedulerScoreRange")}
                        </p>
                      ) : null}
                    </div>
                  </section>

                  <section className="flex flex-col justify-between rounded-xl border border-border/75 bg-card p-4 shadow-2xs">
                    <div>
                      <div className="flex items-center gap-2 text-sm font-semibold text-foreground">
                        <span className="flex size-6 items-center justify-center rounded-md bg-primary/10 text-primary">
                          <Zap className="size-3.5" />
                        </span>
                        <span>{t("accounts.schedulerConcurrencyLabel")}</span>
                      </div>
                      <p className="mt-1.5 text-xs leading-relaxed text-muted-foreground">
                        {t("accounts.schedulerConcurrencyHint")}
                      </p>
                    </div>
                    <div className="mt-4 space-y-1.5">
                      <Input
                        value={schedulerDraft.concurrency}
                        onChange={(e) =>
                          setSchedulerDraft({
                            ...schedulerDraft,
                            concurrency: e.target.value,
                          })
                        }
                        placeholder={t("accounts.schedulerConcurrencyAutoValue", {
                          value: editingAccount?.base_concurrency_effective ?? "-",
                        })}
                        inputMode="numeric"
                      />
                      {schedulerError === "concurrency" ? (
                        <p className="text-[11px] text-destructive">
                          {t("accounts.schedulerConcurrencyRange")}
                        </p>
                      ) : null}
                    </div>
                  </section>
                </div>

                <section className="rounded-xl border border-border/75 bg-card p-4 shadow-2xs">
                  <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-2 text-sm font-semibold text-foreground">
                        <span className="flex size-6 items-center justify-center rounded-md bg-primary/10 text-primary">
                          <Sliders className="size-3.5" />
                        </span>
                        <span>{t("accounts.schedulerPriorityTitle")}</span>
                      </div>
                      <p className="mt-1.5 text-xs leading-relaxed text-muted-foreground">
                        {t("accounts.schedulerPriorityHint")}
                      </p>
                    </div>
                    <div className="w-full shrink-0 sm:w-44">
                      <Input
                        value={schedulerDraft.priority}
                        onChange={(e) =>
                          setSchedulerDraft({
                            ...schedulerDraft,
                            priority: e.target.value,
                          })
                        }
                        placeholder={t("accounts.schedulerPriorityPlaceholder")}
                        inputMode="numeric"
                      />
                    </div>
                  </div>
                  {schedulerError === "priority" ? (
                    <p className="mt-2 text-[11px] text-destructive">
                      {t("accounts.schedulerPriorityRange")}
                    </p>
                  ) : null}
                </section>
              </div>
            ) : null}

            {activeSection === "safety" && schedulerDraft ? (
              <div className="space-y-4">
                <section className="divide-y divide-border/60 rounded-xl border border-border/75 bg-card shadow-2xs">
                  <div className="flex items-start justify-between gap-4 p-4">
                    <div className="min-w-0 space-y-1">
                      <div className="flex items-center gap-2 text-sm font-semibold text-foreground">
                        <span className="flex size-6 items-center justify-center rounded-md bg-primary/10 text-primary">
                          <Flame className="size-3.5" />
                        </span>
                        <span>{t("accounts.schedulerSkipWarmLabel")}</span>
                      </div>
                      <p className="text-xs leading-relaxed text-muted-foreground">
                        {t("accounts.schedulerSkipWarmHint")}
                      </p>
                    </div>
                    <Switch
                      aria-label={t("accounts.schedulerSkipWarmLabel")}
                      checked={schedulerDraft.skipWarmTier}
                      onCheckedChange={(skipWarmTier) =>
                        setSchedulerDraft({ ...schedulerDraft, skipWarmTier })
                      }
                    />
                  </div>

                  <div className="flex items-start justify-between gap-4 p-4">
                    <div className="min-w-0 space-y-1">
                      <div className="flex items-center gap-2 text-sm font-semibold text-foreground">
                        <span className="flex size-6 items-center justify-center rounded-md bg-primary/10 text-primary">
                          <Gauge className="size-3.5" />
                        </span>
                        <span>
                          {t("accounts.schedulerKeepConcurrencyLabel")}
                        </span>
                      </div>
                      <p className="text-xs leading-relaxed text-muted-foreground">
                        {t("antigravity.keepConcurrencyHint")}
                      </p>
                    </div>
                    <Switch
                      aria-label={t("accounts.schedulerKeepConcurrencyLabel")}
                      checked={schedulerDraft.keepConcurrency}
                      onCheckedChange={(keepConcurrency) =>
                        setSchedulerDraft({
                          ...schedulerDraft,
                          keepConcurrency,
                        })
                      }
                    />
                  </div>
                </section>

                <section className="rounded-xl border border-border/75 bg-card p-4 shadow-2xs">
                  <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-2 text-sm font-semibold text-foreground">
                        <span className="flex size-6 items-center justify-center rounded-md bg-primary/10 text-primary">
                          <Timer className="size-3.5" />
                        </span>
                        <span>{t("accounts.dispatchCountLimitTitle")}</span>
                      </div>
                      <p className="mt-1.5 text-xs leading-relaxed text-muted-foreground">
                        {t("antigravity.dispatchCountLimitHint")}
                      </p>
                    </div>
                    <div className="w-full shrink-0 sm:w-44">
                      <Input
                        value={schedulerDraft.dispatchLimit}
                        onChange={(e) =>
                          setSchedulerDraft({
                            ...schedulerDraft,
                            dispatchLimit: e.target.value,
                          })
                        }
                        placeholder={t("accounts.dispatchCountLimitPlaceholder")}
                        inputMode="numeric"
                      />
                    </div>
                  </div>
                  {schedulerError === "dispatchLimit" ? (
                    <p className="mt-2 text-[11px] text-destructive">
                      {t("accounts.dispatchCountLimitRange")}
                    </p>
                  ) : editingAccount?.dispatch_count_limit ? (
                    <div className="mt-2">
                      <FieldHint>
                        {t("accounts.dispatchCountLimitStatus", {
                          used: editingAccount.dispatch_count_used ?? 0,
                          limit: editingAccount.dispatch_count_limit,
                        })}
                        {editingAccount.dispatch_count_reset_at
                          ? ` · ${t("accounts.dispatchCountLimitResetAt", {
                              time: formatBeijingTime(
                                editingAccount.dispatch_count_reset_at,
                              ),
                            })}`
                          : ""}
                      </FieldHint>
                    </div>
                  ) : null}
                </section>

                <section className="space-y-3.5 rounded-xl border border-border/75 bg-card p-4 shadow-2xs">
                  <div>
                    <div className="flex items-center gap-2 text-sm font-semibold text-foreground">
                      <span className="flex size-6 items-center justify-center rounded-md bg-primary/10 text-primary">
                        <ShieldAlert className="size-3.5" />
                      </span>
                      <span>{t("accounts.autoPauseTitle")}</span>
                    </div>
                    <p className="mt-1.5 text-xs leading-relaxed text-muted-foreground">
                      {t("antigravity.autoPauseHint")}
                    </p>
                  </div>

                  <div className="grid gap-3.5 sm:grid-cols-2">
                    {(
                      [
                        [
                          "autoPause5h",
                          "autoPause5hDisabled",
                          "antigravity.autoPause5hThreshold",
                          "antigravity.autoPause5hDisabled",
                        ],
                        [
                          "autoPause7d",
                          "autoPause7dDisabled",
                          "antigravity.autoPause7dThreshold",
                          "antigravity.autoPause7dDisabled",
                        ],
                      ] as const
                    ).map(([valueKey, disabledKey, label, disabledLabel]) => (
                      <div
                        key={valueKey}
                        className="space-y-2.5 rounded-xl border border-border/70 bg-muted/15 p-3.5"
                      >
                        <label className="flex cursor-pointer items-center justify-between gap-3 text-xs font-semibold text-foreground">
                          <span>{t(disabledLabel)}</span>
                          <Switch
                            checked={schedulerDraft[disabledKey]}
                            onCheckedChange={(checked) =>
                              setSchedulerDraft({
                                ...schedulerDraft,
                                [disabledKey]: checked,
                              })
                            }
                          />
                        </label>
                        <label className="block space-y-1.5 border-t border-border/50 pt-2.5">
                          <FieldLabel>{t(label)}</FieldLabel>
                          <Input
                            value={schedulerDraft[valueKey]}
                            disabled={schedulerDraft[disabledKey]}
                            onChange={(e) =>
                              setSchedulerDraft({
                                ...schedulerDraft,
                                [valueKey]: e.target.value,
                              })
                            }
                            placeholder={t(
                              "accounts.autoPauseThresholdPlaceholder",
                            )}
                            inputMode="decimal"
                          />
                        </label>
                      </div>
                    ))}
                  </div>
                  {schedulerError === "autoPause" ? (
                    <p className="text-[11px] text-destructive">
                      {t("accounts.autoPauseThresholdRange")}
                    </p>
                  ) : (
                    <FieldHint>{t("accounts.autoPauseThresholdHint")}</FieldHint>
                  )}
                </section>
              </div>
            ) : null}

            {activeSection === "network" ? (
              <div className="space-y-4">
                {schedulerDraft ? (
                  <section className="rounded-xl border border-border/75 bg-card p-4 shadow-2xs">
                    <div className="flex items-center gap-2 text-sm font-semibold text-foreground">
                      <span className="flex size-6 items-center justify-center rounded-md bg-primary/10 text-primary">
                        <KeyRound className="size-3.5" />
                      </span>
                      <span>{t("accounts.allowedAPIKeysLabel")}</span>
                    </div>
                    <p className="mt-1.5 text-xs leading-relaxed text-muted-foreground">
                      {t("accounts.allowedAPIKeysHint")}
                    </p>
                    <div className="mt-3">
                      <APIKeyMultiSelect
                        options={apiKeys}
                        value={schedulerDraft.allowedAPIKeyIDs}
                        disabled={apiKeys.length === 0}
                        onChange={(next) =>
                          setSchedulerDraft({
                            ...schedulerDraft,
                            allowedAPIKeyIDs: next,
                          })
                        }
                        allLabel={t("accounts.allowedAPIKeysAll")}
                        selectedLabel={t("accounts.allowedAPIKeysSelected", {
                          count: schedulerDraft.allowedAPIKeyIDs.length,
                        })}
                        placeholder={t("accounts.allowedAPIKeysPlaceholder")}
                        emptyLabel={t("accounts.allowedAPIKeysNoOptions")}
                        emptyHint={t("accounts.allowedAPIKeysNoOptionsHint")}
                      />
                    </div>
                  </section>
                ) : null}

                <section className="space-y-3 rounded-xl border border-border/75 bg-card p-4 shadow-2xs">
                  <div className="flex items-center gap-2 text-sm font-semibold text-foreground">
                    <span className="flex size-6 items-center justify-center rounded-md bg-primary/10 text-primary">
                      <Network className="size-3.5" />
                    </span>
                    <span>{t("antigravity.editSectionNetwork")}</span>
                  </div>
                  <AccountMetadataFields
                    stacked
                    proxyUrl={editDraft.proxyUrl}
                    proxies={proxies}
                    onProxyUrlChange={(proxyUrl) =>
                      setEditDraft((current) => ({ ...current, proxyUrl }))
                    }
                    groupIds={editDraft.groupIds}
                    onGroupIdsChange={(groupIds) =>
                      setEditDraft((current) => ({ ...current, groupIds }))
                    }
                    groups={groups}
                    onCreateGroup={onCreateGroup}
                  />
                </section>

                {schedulerDraft ? (
                  <section className="rounded-xl border border-border/75 bg-card p-4 shadow-2xs">
                    <div className="flex items-center gap-2 text-sm font-semibold text-foreground">
                      <span className="flex size-6 items-center justify-center rounded-md bg-primary/10 text-primary">
                        <Tag className="size-3.5" />
                      </span>
                      <span>{t("accounts.tagsLabel")}</span>
                    </div>
                    <p className="mt-1.5 text-xs leading-relaxed text-muted-foreground">
                      {t("accounts.tagsHint")}
                    </p>
                    <ChipInput
                      className="mt-3"
                      value={schedulerDraft.tags}
                      onChange={(tags) =>
                        setSchedulerDraft({ ...schedulerDraft, tags })
                      }
                      placeholder={t("accounts.tagsPlaceholder")}
                    />
                  </section>
                ) : null}
              </div>
            ) : null}
          </div>
        </div>
      )}
    </Modal>
  );
}
