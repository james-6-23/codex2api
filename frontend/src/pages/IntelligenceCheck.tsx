import {
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { useSearchParams } from "react-router-dom";
import {
  Activity,
  AlertTriangle,
  ArrowDown,
  ArrowRight,
  ArrowUp,
  BookOpenCheck,
  CheckCircle2,
  ChevronRight,
  ChevronUp,
  Clock3,
  Copy,
  FlaskConical,
  Gauge,
  Info,
  Layers,
  Loader2,
  PauseCircle,
  Pencil,
  Plus,
  RotateCcw,
  Save,
  Search,
  ShieldAlert,
  ShieldCheck,
  SlidersHorizontal,
  Sparkles,
  Trash2,
  X,
  XCircle,
} from "lucide-react";
import { api } from "../api";
import PageHeader from "../components/PageHeader";
import StateShell from "../components/StateShell";
import ChannelLogo from "../components/ChannelLogo";
import AccountIntelligenceHistoryDialog from "../components/AccountIntelligenceHistoryDialog";
import IntelligenceRunDialog from "../components/IntelligenceRunDialog";
import { Button } from "../components/ui/button";
import { Input } from "../components/ui/input";
import { Switch } from "../components/ui/switch";
import { Select } from "../components/ui/select";
import { ValuePill } from "../components/ui/beautiful";
import { useToast } from "../hooks/useToast";
import { getErrorMessage } from "../utils/error";
import { refreshIntelligenceBars } from "../hooks/useIntelligenceBars";
import { createUUID } from "../lib/uuid";
import { cn } from "../lib/utils";
import {
  formatIntelligenceDuration,
  formatIntelligenceDurationMs,
  intelligenceActionLabels,
  intelligenceMatchModeLabels,
  intelligenceTargetConflict,
  previewIntelligenceAnswerMatch,
  type IntelligenceChannel,
  type IntelligenceQuestion,
  type IntelligenceSettings,
  type IntelligenceTargetConflict,
} from "../lib/intelligenceCheck";
import "./intelligence-check.css";

type ChannelMeta = {
  channel: IntelligenceChannel;
  label: string;
  modelLabel: string;
  modelKey:
    | "gpt_model"
    | "claude_model"
    | "grok_model"
    | "antigravity_model"
    | "kiro_model"
    | "opencode_model";
  defaultModel: string;
  defaultEnabled: boolean;
  note?: string;
};

const CHANNELS: readonly ChannelMeta[] = [
  {
    channel: "codex",
    label: "GPT / Codex",
    modelLabel: "GPT / Codex 模型",
    modelKey: "gpt_model",
    defaultModel: "gpt-6-astra",
    defaultEnabled: true,
    note: "支持下方 GPT 推理强度配置",
  },
  {
    channel: "claude",
    label: "Claude",
    modelLabel: "Claude 模型",
    modelKey: "claude_model",
    defaultModel: "claude-sonnet-4-6",
    defaultEnabled: true,
  },
  {
    channel: "grok",
    label: "Grok",
    modelLabel: "Grok 检测模型",
    modelKey: "grok_model",
    defaultModel: "grok-4.5",
    defaultEnabled: false,
    note: "默认关闭，开启前请核对模型",
  },
  {
    channel: "antigravity",
    label: "Antigravity",
    modelLabel: "Antigravity 检测模型",
    modelKey: "antigravity_model",
    defaultModel: "gemini-3.8-flash-medium",
    defaultEnabled: false,
    note: "Antigravity 内 Claude 仍归此来源",
  },
  {
    channel: "kiro",
    label: "Kiro",
    modelLabel: "Kiro 检测模型",
    modelKey: "kiro_model",
    defaultModel: "claude-sonnet-4.6",
    defaultEnabled: false,
  },
  {
    channel: "opencode",
    label: "OpenCode",
    modelLabel: "OpenCode 检测模型",
    modelKey: "opencode_model",
    defaultModel: "glm-5.3",
    defaultEnabled: false,
  },
];

const CHANNEL_DISPLAY_NAMES: Record<string, string> = {
  codex: "Codex",
  claude: "Claude",
  grok: "Grok",
  antigravity: "Antigravity",
  kiro: "Kiro",
  opencode: "OpenCode",
};

const REASONING_OPTIONS = [
  { value: "", label: "模型默认" },
  { value: "none", label: "none" },
  { value: "minimal", label: "minimal" },
  { value: "low", label: "low" },
  { value: "medium", label: "medium" },
  { value: "high", label: "high" },
  { value: "xhigh", label: "xhigh" },
  { value: "max", label: "max" },
  { value: "ultra", label: "ultra" },
];

const JUDGE_MODE_OPTIONS: ReadonlyArray<{
  value: IntelligenceSettings["judge_mode"];
  title: string;
  desc: string;
}> = [
  {
    value: "answer",
    title: "仅答案",
    desc: "输出符合预期答案即判定正常",
  },
  {
    value: "latency",
    title: "仅耗时",
    desc: "成功耗时严格小于阈值即判定正常",
  },
  {
    value: "both",
    title: "答案和耗时均满足",
    desc: "答案匹配且耗时达标才判定正常",
  },
];

const ACTION_OPTIONS: ReadonlyArray<{
  value: IntelligenceSettings["action"];
  title: string;
  desc: string;
}> = [
  {
    value: "none",
    title: "不自动处置",
    desc: "仅记录结果与通过率，不改动调度",
  },
  {
    value: "pause",
    title: "暂停业务调度",
    desc: "独立检测暂停，不覆盖人工开关",
  },
  {
    value: "switch_group",
    title: "切换分组",
    desc: "切入指定隔离分组，恢复后自动还原",
  },
];

const MATCH_MODE_OPTIONS = [
  { value: "exact", label: "标准答案（完整匹配）" },
  { value: "contains", label: "包含匹配" },
  { value: "regex", label: "正则匹配（RE2）" },
];

const DURATION_PRESETS_MS = [10000, 20000, 30000, 60000] as const;

type NumericSettingKey =
  | "pause_initial_seconds"
  | "pause_max_seconds"
  | "recovery_initial_seconds"
  | "recovery_min_seconds"
  | "interval_seconds"
  | "retry_seconds"
  | "timeout_seconds"
  | "concurrency"
  | "retention"
  | "degrade_threshold"
  | "recover_threshold";

function Field({
  id,
  label,
  meta,
  hint,
  error,
  children,
  className,
}: {
  id: string;
  label: string;
  meta?: ReactNode;
  hint?: string;
  error?: string;
  children: ReactNode;
  className?: string;
}) {
  return (
    <div className={cn("ic-field", className)}>
      <div className="ic-field-head">
        <label htmlFor={id} className="ic-field-label">
          {label}
        </label>
        {meta}
      </div>
      {children}
      {error ? (
        <span role="alert" className="text-xs text-destructive">
          {error}
        </span>
      ) : hint ? (
        <span className="ic-field-hint">{hint}</span>
      ) : null}
    </div>
  );
}

function isChannelEnabled(
  settings: IntelligenceSettings,
  channel: IntelligenceChannel,
  defaultEnabled: boolean,
): boolean {
  const explicit = settings.channels?.[channel];
  return explicit !== undefined ? explicit : defaultEnabled;
}

function summarizeChangedSections(
  current: IntelligenceSettings | null,
  saved: IntelligenceSettings | null,
): string[] {
  if (!current || !saved) return [];
  const parts: string[] = [];
  if (
    current.enabled !== saved.enabled ||
    current.new_accounts_enabled !== saved.new_accounts_enabled ||
    current.gpt_model !== saved.gpt_model ||
    current.claude_model !== saved.claude_model ||
    current.grok_model !== saved.grok_model ||
    current.antigravity_model !== saved.antigravity_model ||
    current.kiro_model !== saved.kiro_model ||
    current.opencode_model !== saved.opencode_model ||
    current.reasoning_effort !== saved.reasoning_effort ||
    current.judge_mode !== saved.judge_mode ||
    JSON.stringify(current.channels ?? null) !==
      JSON.stringify(saved.channels ?? null)
  ) {
    parts.push("模型与判定");
  }
  if (
    current.interval_seconds !== saved.interval_seconds ||
    current.retry_seconds !== saved.retry_seconds ||
    current.timeout_seconds !== saved.timeout_seconds ||
    current.concurrency !== saved.concurrency ||
    current.retention !== saved.retention ||
    current.adaptive_enabled !== saved.adaptive_enabled ||
    current.pause_initial_seconds !== saved.pause_initial_seconds ||
    current.pause_max_seconds !== saved.pause_max_seconds ||
    current.recovery_initial_seconds !== saved.recovery_initial_seconds ||
    current.recovery_min_seconds !== saved.recovery_min_seconds
  ) {
    parts.push("频率与资源");
  }
  if (
    current.action !== saved.action ||
    current.degrade_threshold !== saved.degrade_threshold ||
    current.recover_threshold !== saved.recover_threshold ||
    current.target_group_id !== saved.target_group_id
  ) {
    parts.push("自动处置");
  }
  if (JSON.stringify(current.questions) !== JSON.stringify(saved.questions)) {
    parts.push("检测题库");
  }
  return parts;
}

export default function IntelligenceCheck() {
  const baseId = useId();
  const [params, setParams] = useSearchParams();
  const accountID = Number(params.get("account_id")) || undefined;
  const runID = Number(params.get("run")) || null;
  const [settings, setSettings] = useState<IntelligenceSettings | null>(null);
  const [saved, setSaved] = useState<IntelligenceSettings | null>(null);
  const [groups, setGroups] = useState<
    { id: number; name: string; channel?: string }[]
  >([]);
  const [targetConflict, setTargetConflict] =
    useState<IntelligenceTargetConflict | null>(null);
  const conflictPanel = useRef<HTMLDivElement>(null);
  const [configError, setConfigError] = useState("");
  const [loading, setLoading] = useState(true);
  const [reloadToken, setReloadToken] = useState(0);
  const [busy, setBusy] = useState(false);
  const [editor, setEditor] = useState<string | null>(null);
  const [questionQuery, setQuestionQuery] = useState("");
  const [onlyEnabledQuestions, setOnlyEnabledQuestions] = useState(false);
  const [sampleOutput, setSampleOutput] = useState("");
  const { showToast } = useToast();

  const dirty =
    !!settings && JSON.stringify(settings) !== JSON.stringify(saved);

  const changedSections = useMemo(
    () => summarizeChangedSections(settings, saved),
    [settings, saved],
  );

  useEffect(() => {
    if (targetConflict)
      conflictPanel.current?.scrollIntoView({
        behavior: "smooth",
        block: "center",
      });
  }, [targetConflict]);

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    void Promise.all([
      api.getIntelligenceSettings(controller.signal),
      api.listAccountGroups(),
    ])
      .then(([config, result]) => {
        if (controller.signal.aborted) return;
        setSettings(config);
        setSaved(config);
        setGroups(result.groups ?? []);
        setConfigError("");
      })
      .catch((e) => {
        if (!controller.signal.aborted) setConfigError(getErrorMessage(e));
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [reloadToken]);

  useEffect(() => {
    if (!dirty) return;
    const handler = (event: BeforeUnloadEvent) => {
      event.preventDefault();
    };
    window.addEventListener("beforeunload", handler);
    return () => window.removeEventListener("beforeunload", handler);
  }, [dirty]);

  const change = useCallback(
    <K extends keyof IntelligenceSettings>(
      key: K,
      value: IntelligenceSettings[K],
    ) => {
      if (key === "action" || key === "target_group_id")
        setTargetConflict(null);
      setSettings((s) => (s ? { ...s, [key]: value } : s));
    },
    [],
  );

  const toggleChannel = useCallback(
    (channel: IntelligenceChannel, value: boolean) => {
      setSettings((s) => {
        if (!s) return s;
        return {
          ...s,
          channels: {
            ...(s.channels ?? {}),
            codex: s.channels?.codex ?? true,
            claude: s.channels?.claude ?? true,
            grok: s.channels?.grok ?? false,
            antigravity: s.channels?.antigravity ?? false,
            [channel]: value,
          },
        };
      });
    },
    [],
  );

  const mutate = useCallback(
    async (fn: () => Promise<unknown>, message: string) => {
      setBusy(true);
      try {
        await fn();
        showToast(message);
      } catch (e) {
        const conflict = intelligenceTargetConflict(e);
        if (conflict) setTargetConflict(conflict);
        showToast(
          conflict
            ? `有 ${conflict.conflict_count} 个账号的检测通道不兼容，请处理下方列表后重新保存`
            : getErrorMessage(e),
          "error",
        );
      } finally {
        setBusy(false);
      }
    },
    [showToast],
  );

  const save = useCallback(
    () =>
      mutate(async () => {
        if (!settings) return;
        const next = await api.saveIntelligenceSettings(settings);
        setSettings(next);
        setSaved(next);
        setTargetConflict(null);
      }, "检测配置和题库已保存"),
    [mutate, settings],
  );

  const discardChanges = useCallback(() => {
    if (!saved) return;
    setSettings(saved);
    setTargetConflict(null);
    setEditor((prev) =>
      prev && saved.questions.some((q) => q.id === prev) ? prev : null,
    );
    showToast("已还原未保存的更改");
  }, [saved, showToast]);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.isComposing) return;
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "s") {
        if (!dirty || busy || !settings) return;
        event.preventDefault();
        void save();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [dirty, busy, settings, save]);

  const disableConflicts = () =>
    mutate(async () => {
      if (!targetConflict) return;
      await api.setIntelligenceAccounts(
        targetConflict.conflicts.map((a) => a.account_id),
        false,
      );
      refreshIntelligenceBars();
      setTargetConflict(null);
    }, "已关闭所列账号的自动检测，请重新保存配置");

  const question = settings?.questions.find((q) => q.id === editor);
  const editQuestion = (patch: Partial<IntelligenceQuestion>) => {
    if (settings) {
      change(
        "questions",
        settings.questions.map((q) =>
          q.id === editor ? { ...q, ...patch } : q,
        ),
      );
    }
  };

  const reorder = (index: number, direction: number) => {
    if (!settings) return;
    const questions = [...settings.questions];
    [questions[index], questions[index + direction]] = [
      questions[index + direction],
      questions[index],
    ];
    change("questions", questions);
  };

  const duplicateQuestion = (source: IntelligenceQuestion) => {
    if (!settings) return;
    const id = createUUID();
    const copy: IntelligenceQuestion = {
      ...source,
      id,
      name: `${source.name}（副本）`,
      enabled: false,
    };
    const idx = settings.questions.findIndex((q) => q.id === source.id);
    const next = [...settings.questions];
    next.splice(idx >= 0 ? idx + 1 : next.length, 0, copy);
    change("questions", next);
    setEditor(id);
    setSampleOutput("");
  };

  const addQuestion = () => {
    if (!settings) return;
    const id = createUUID();
    change("questions", [
      ...settings.questions,
      {
        id,
        name: "新题目",
        prompt: "",
        expected_answer: "",
        match_mode: "exact",
        max_duration_ms: 20000,
        enabled: false,
      },
    ]);
    setQuestionQuery("");
    setOnlyEnabledQuestions(false);
    setEditor(id);
    setSampleOutput("");
  };

  const scrollToSection = (elementId: string) => {
    const el = document.getElementById(elementId);
    el?.scrollIntoView({ behavior: "smooth", block: "start" });
  };

  const savedQuestionMap = useMemo(() => {
    const map = new Map<string, string>();
    for (const q of saved?.questions ?? []) {
      map.set(q.id, JSON.stringify(q));
    }
    return map;
  }, [saved]);

  const enabledChannels = useMemo(() => {
    if (!settings) return [];
    return CHANNELS.filter((item) =>
      isChannelEnabled(settings, item.channel, item.defaultEnabled),
    );
  }, [settings]);

  const enabledQuestionCount = useMemo(
    () => (settings ? settings.questions.filter((q) => q.enabled).length : 0),
    [settings],
  );

  const visibleQuestions = useMemo(() => {
    if (!settings) return [];
    const query = questionQuery.trim().toLowerCase();
    return settings.questions
      .map((item, index) => ({ item, index }))
      .filter(({ item }) => {
        if (onlyEnabledQuestions && !item.enabled) return false;
        if (!query) return true;
        return (
          item.name.toLowerCase().includes(query) ||
          item.prompt.toLowerCase().includes(query) ||
          item.expected_answer.toLowerCase().includes(query)
        );
      });
  }, [settings, questionQuery, onlyEnabledQuestions]);

  const adaptiveBoundsError = useMemo(() => {
    if (!settings?.adaptive_enabled) return "";
    if (settings.pause_max_seconds < settings.pause_initial_seconds) {
      return "暂停最大间隔不能小于暂停初始间隔。";
    }
    if (settings.recovery_min_seconds > settings.recovery_initial_seconds) {
      return "恢复确认最短间隔不能大于恢复确认初始间隔。";
    }
    if (settings.recovery_initial_seconds > settings.pause_initial_seconds) {
      return "恢复确认初始间隔不能大于暂停初始间隔。";
    }
    return "";
  }, [settings]);

  const targetGroupName = useMemo(() => {
    if (!settings?.target_group_id) return "";
    return (
      groups.find((g) => g.id === settings.target_group_id)?.name ||
      `#${settings.target_group_id}`
    );
  }, [groups, settings?.target_group_id]);

  const eligibleGroups = useMemo(
    () =>
      groups.filter(
        (g) =>
          !g.channel ||
          [
            "codex",
            "claude",
            "grok",
            "antigravity",
            "kiro",
            "opencode",
          ].includes(g.channel),
      ),
    [groups],
  );

  const regexIssue = useMemo(() => {
    if (!question || question.match_mode !== "regex") return "";
    if (!question.expected_answer) return "请输入正则表达式";
    try {
      new RegExp(question.expected_answer);
      return "";
    } catch (e) {
      return e instanceof Error ? e.message : "正则表达式语法有误";
    }
  }, [question]);

  const matchPreview = useMemo(() => {
    if (!question || !sampleOutput.trim()) return null;
    return previewIntelligenceAnswerMatch(question, sampleOutput);
  }, [question, sampleOutput]);

  const renderNumericField = (
    key: NumericSettingKey,
    label: string,
    min: number,
    max: number,
    options?: { duration?: boolean; unitLabel?: string },
  ) => {
    const id = `${baseId}-${key}`;
    const value = settings?.[key];
    const metaText = options?.duration
      ? formatIntelligenceDuration(value)
      : options?.unitLabel;
    return (
      <Field
        id={id}
        label={label}
        meta={metaText ? <span className="ic-field-meta">{metaText}</span> : null}
      >
        <Input
          id={id}
          type="number"
          inputMode="numeric"
          min={min}
          max={max}
          value={value ?? ""}
          onChange={(e) => change(key, Number(e.target.value))}
          className="font-mono tabular-nums"
        />
      </Field>
    );
  };

  return (
    <div className="intelligence-page">
      <PageHeader
        title="降智检测"
        description="固定账号逐题检测，记录答案与耗时，按已保存策略处理连续结果。"
        titleAdornment={
          settings ? (
            <div className="flex flex-wrap items-center gap-1.5">
              <ValuePill
                tone={settings.enabled ? "success" : "neutral"}
                dot
                pulse={settings.enabled}
              >
                {settings.enabled ? "自动检测已开启" : "仅手动检测"}
              </ValuePill>
              <span className="rounded-full border border-border/75 bg-muted/45 px-2 py-0.5 font-mono text-[11px] tabular-nums text-muted-foreground">
                rev.{settings.revision}
              </span>
            </div>
          ) : null
        }
        actions={
          <div className="flex flex-wrap items-center gap-2">
            {dirty && (
              <>
                <ValuePill tone="warning" dot>
                  有未保存更改
                </ValuePill>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={busy}
                  onClick={discardChanges}
                >
                  <RotateCcw className="size-3.5" />
                  放弃更改
                </Button>
              </>
            )}
            <Button
              type="button"
              onClick={() => void save()}
              disabled={!settings || busy || !dirty}
            >
              {busy ? (
                <Loader2 className="size-4 animate-spin" />
              ) : (
                <Save className="size-4" />
              )}
              保存配置
            </Button>
          </div>
        }
      />

      {configError && !settings ? (
        <StateShell
          variant="page"
          error={`配置加载失败：${configError}。请刷新页面重试。`}
          errorTitle="降智检测配置加载失败"
          onRetry={() => setReloadToken((n) => n + 1)}
        >
          {null}
        </StateShell>
      ) : loading && !settings ? (
        <StateShell
          variant="page"
          loading
          loadingTitle="正在加载降智检测配置…"
          loadingDescription="同步检测策略、渠道模型与题目库"
        >
          {null}
        </StateShell>
      ) : null}

      {configError && settings && (
        <div
          role="alert"
          className="mb-4 flex flex-wrap items-center justify-between gap-2 rounded-xl border border-destructive/40 bg-destructive/8 px-4 py-3 text-sm text-destructive"
        >
          <span>配置加载失败：{configError}。请刷新页面重试。</span>
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => setReloadToken((n) => n + 1)}
          >
            重试
          </Button>
        </div>
      )}

      {settings && (
        <>
          {/* ===== Top At-a-Glance Strategy Overview ===== */}
          <div className="ic-overview-grid" aria-label="当前检测策略概览">
            <button
              type="button"
              className="ic-kpi-card"
              data-tone={settings.enabled ? "active" : "neutral"}
              onClick={() => scrollToSection("ic-card-models")}
            >
              <div className="ic-kpi-top">
                <span className="ic-kpi-label">自动检测状态</span>
                <span className="ic-kpi-icon">
                  <FlaskConical className="size-4" />
                </span>
              </div>
              <div className="ic-kpi-value">
                <span>{settings.enabled ? "运行中" : "已关闭"}</span>
              </div>
              <div className="ic-kpi-sub">
                <span className="truncate">
                  {settings.new_accounts_enabled
                    ? "新账号默认参与自动检测"
                    : "新账号默认不参与"}
                </span>
              </div>
            </button>

            <button
              type="button"
              className="ic-kpi-card"
              data-tone={enabledChannels.length > 0 ? "primary" : "warning"}
              onClick={() => scrollToSection("ic-card-sources")}
            >
              <div className="ic-kpi-top">
                <span className="ic-kpi-label">活跃检测来源</span>
                <span className="ic-kpi-icon">
                  <Layers className="size-4" />
                </span>
              </div>
              <div className="ic-kpi-value">
                <span>{enabledChannels.length}</span>
                <span className="text-sm font-normal text-muted-foreground">
                  / {CHANNELS.length}
                </span>
              </div>
              <div className="ic-kpi-sub">
                {enabledChannels.length > 0 ? (
                  <span className="inline-flex items-center gap-1.5 truncate">
                    <span className="inline-flex items-center gap-1">
                      {enabledChannels.slice(0, 4).map((ch) => (
                        <ChannelLogo
                          key={ch.channel}
                          channel={ch.channel}
                          size={13}
                        />
                      ))}
                    </span>
                    <span className="truncate">
                      {enabledChannels
                        .map((c) => CHANNEL_DISPLAY_NAMES[c.channel] ?? c.label)
                        .join(" · ")}
                    </span>
                  </span>
                ) : (
                  <span>尚未开启任何自动来源</span>
                )}
              </div>
            </button>

            <button
              type="button"
              className="ic-kpi-card"
              data-tone={settings.adaptive_enabled ? "primary" : "neutral"}
              onClick={() => scrollToSection("ic-card-schedule")}
            >
              <div className="ic-kpi-top">
                <span className="ic-kpi-label">频率与调度</span>
                <span className="ic-kpi-icon">
                  <Gauge className="size-4" />
                </span>
              </div>
              <div className="ic-kpi-value">
                <span>
                  {formatIntelligenceDuration(settings.interval_seconds)}
                </span>
              </div>
              <div className="ic-kpi-sub">
                <span className="truncate">
                  并发 {settings.concurrency} ·{" "}
                  {settings.adaptive_enabled ? "自适应退避已开" : "固定间隔"}
                </span>
              </div>
            </button>

            <button
              type="button"
              className="ic-kpi-card"
              data-tone={
                settings.enabled && enabledQuestionCount === 0
                  ? "warning"
                  : settings.action !== "none"
                    ? "primary"
                    : "neutral"
              }
              onClick={() => scrollToSection("intelligence-questions-title")}
            >
              <div className="ic-kpi-top">
                <span className="ic-kpi-label">启用题库与处置</span>
                <span className="ic-kpi-icon">
                  <BookOpenCheck className="size-4" />
                </span>
              </div>
              <div className="ic-kpi-value">
                <span>{enabledQuestionCount}</span>
                <span className="text-sm font-normal text-muted-foreground">
                  / {settings.questions.length} 题
                </span>
              </div>
              <div className="ic-kpi-sub">
                <span className="truncate">
                  {settings.enabled && enabledQuestionCount === 0
                    ? "开启自动检测需至少启用 1 道题"
                    : settings.action === "none"
                      ? "仅记录，不自动处置"
                      : `连错 ${settings.degrade_threshold} 次 → ${intelligenceActionLabels[settings.action]}`}
                </span>
              </div>
            </button>
          </div>

          {/* ===== Main Two-Column Workspace ===== */}
          <div className="ic-workspace">
            {/* Left Column: Detection Configuration */}
            <section
              aria-labelledby="intelligence-settings-title"
              className="min-w-0 space-y-4"
            >
              <div className="space-y-1.5">
                <div className="ic-section-head">
                  <div className="ic-section-title-group">
                    <h2
                      id="intelligence-settings-title"
                      className="ic-section-title"
                    >
                      检测配置
                    </h2>
                  </div>
                </div>
                <p className="ic-section-caption flex items-start gap-1.5">
                  <Info className="mt-0.5 size-3.5 shrink-0" />
                  <span>
                    代理、客户端身份、指纹和时区沿用账号或全局配置（未绑代理则直连）。
                  </span>
                </p>
              </div>

              {/* Card 1: Models, Sources & Judge Rules */}
              <div id="ic-card-models" className="ic-card">
                <div className="ic-card-header">
                  <div className="ic-card-heading">
                    <span className="ic-card-icon">
                      <SlidersHorizontal className="size-4" />
                    </span>
                    <div className="min-w-0">
                      <h3 className="text-sm font-semibold leading-tight text-foreground">
                        模型与判定
                      </h3>
                      <p className="mt-0.5 text-xs text-muted-foreground">
                        控制自动检测总开关、各渠道检测模型与通过判定标准
                      </p>
                    </div>
                  </div>
                  <ValuePill
                    tone={settings.enabled ? "success" : "neutral"}
                    dot
                  >
                    {settings.enabled ? "自动已开" : "手动模式"}
                  </ValuePill>
                </div>

                <div className="ic-card-body space-y-5">
                  {/* Master Switch Deck */}
                  <div className="ic-toggle-deck">
                    <div
                      className="ic-toggle-tile"
                      data-active={settings.enabled}
                      data-tone="success"
                    >
                      <div className="min-w-0 space-y-1">
                        <div className="flex items-center gap-2 text-sm font-medium text-foreground">
                          <span>自动检测总开关</span>
                        </div>
                        <p className="text-xs leading-relaxed text-muted-foreground">
                          保存后生效；关闭时仍可手动检测。
                        </p>
                      </div>
                      <Switch
                        aria-label="自动检测总开关"
                        checked={settings.enabled}
                        onCheckedChange={(v) => change("enabled", v)}
                      />
                    </div>

                    <div
                      className="ic-toggle-tile"
                      data-active={settings.new_accounts_enabled}
                    >
                      <div className="min-w-0 space-y-1">
                        <div className="text-sm font-medium text-foreground">
                          新增账号默认检测
                        </div>
                        <p className="text-xs leading-relaxed text-muted-foreground">
                          仅对已开启来源的新账号生效；切换分组时限同来源。已有账号不受影响。
                        </p>
                      </div>
                      <Switch
                        aria-label="新增账号默认检测"
                        checked={settings.new_accounts_enabled}
                        onCheckedChange={(v) =>
                          change("new_accounts_enabled", v)
                        }
                      />
                    </div>
                  </div>

                  {/* Unified Source + Model Matrix */}
                  <div id="ic-card-sources" className="space-y-3">
                    <div className="flex flex-wrap items-start justify-between gap-2 sm:flex-nowrap">
                      <div className="min-w-0 flex-1">
                        <h4 className="text-sm font-semibold text-foreground">
                          自动检测来源与模型
                        </h4>
                        <p className="mt-0.5 text-xs leading-relaxed text-muted-foreground">
                          按账号来源独立控制，不按调用模型名分类；保存后停止关闭来源的新自动检测，手动立即检测不受影响。
                        </p>
                      </div>
                      <ValuePill
                        tone="primary"
                        count={`${enabledChannels.length}/${CHANNELS.length}`}
                        className="shrink-0"
                      >
                        已启用来源
                      </ValuePill>
                    </div>

                    <div className="ic-channel-grid">
                      {CHANNELS.map((item) => {
                        const enabled = isChannelEnabled(
                          settings,
                          item.channel,
                          item.defaultEnabled,
                        );
                        const inputId = `${baseId}-model-${item.channel}`;
                        const value =
                          item.modelKey === "gpt_model"
                            ? settings.gpt_model
                            : item.modelKey === "claude_model"
                              ? settings.claude_model
                              : (settings[item.modelKey] ?? item.defaultModel);
                        return (
                          <div
                            key={item.channel}
                            className="ic-channel-card"
                            data-enabled={enabled}
                          >
                            <div className="ic-channel-head">
                              <div className="ic-channel-brand">
                                <span className="ic-channel-logo-box">
                                  <ChannelLogo
                                    channel={item.channel}
                                    size={16}
                                  />
                                </span>
                                <div className="min-w-0">
                                  <div className="truncate text-sm font-semibold text-foreground">
                                    {item.label}
                                  </div>
                                  <div className="text-[11px] text-muted-foreground">
                                    {enabled ? "自动检测已启用" : "仅手动检测"}
                                  </div>
                                </div>
                              </div>
                              <Switch
                                aria-label={`${item.label} 自动降智检测`}
                                checked={enabled}
                                onCheckedChange={(val) =>
                                  toggleChannel(item.channel, val)
                                }
                              />
                            </div>

                            <div className="ic-field">
                              <label
                                htmlFor={inputId}
                                className="text-xs font-medium text-muted-foreground"
                              >
                                {item.modelLabel}
                              </label>
                              <Input
                                id={inputId}
                                value={value}
                                placeholder={item.defaultModel}
                                autoCorrect="off"
                                autoCapitalize="none"
                                spellCheck={false}
                                className="h-8.5 font-mono text-xs"
                                onChange={(e) =>
                                  change(item.modelKey, e.target.value)
                                }
                              />
                              {item.note && (
                                <span className="text-[11px] leading-snug text-muted-foreground/85">
                                  {item.note}
                                </span>
                              )}
                            </div>
                          </div>
                        );
                      })}
                    </div>
                  </div>

                  {/* Judge Mode + Reasoning Effort */}
                  <div className="space-y-4 border-t border-border/70 pt-4">
                    <fieldset className="space-y-2.5">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <legend className="text-sm font-medium text-foreground">
                          判断方式
                        </legend>
                        <span className="text-xs text-muted-foreground">
                          仅完整成功响应参与判定，耗时必须严格小于题目阈值
                        </span>
                      </div>
                      <div className="ic-choice-grid">
                        {JUDGE_MODE_OPTIONS.map((opt) => {
                          const selected = settings.judge_mode === opt.value;
                          return (
                            <label
                              key={opt.value}
                              className="ic-choice-card"
                              data-selected={selected}
                            >
                              <input
                                type="radio"
                                name={`${baseId}-judge-mode`}
                                value={opt.value}
                                checked={selected}
                                onChange={() => change("judge_mode", opt.value)}
                                className="sr-only"
                              />
                              <span className="flex items-center justify-between gap-2 text-sm font-medium text-foreground">
                                <span>{opt.title}</span>
                                {selected && (
                                  <CheckCircle2 className="size-3.5 shrink-0 text-primary" />
                                )}
                              </span>
                              <span className="text-[11.5px] leading-relaxed text-muted-foreground">
                                {opt.desc}
                              </span>
                            </label>
                          );
                        })}
                      </div>
                    </fieldset>

                    <div className="flex flex-col gap-3 rounded-xl border border-border/75 bg-muted/25 px-4 py-3 sm:flex-row sm:items-center sm:justify-between">
                      <div className="min-w-0 space-y-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <label
                            htmlFor={`${baseId}-reasoning-effort`}
                            className="ic-field-label"
                          >
                            GPT 推理强度
                          </label>
                          <span className="ic-field-meta">仅 Codex 生效</span>
                        </div>
                        <p className="ic-field-hint">
                          控制 GPT / Codex 通道发起检测时的 reasoning.effort 参数；Claude 等来源不发送该字段。
                        </p>
                      </div>
                      <div className="w-full shrink-0 sm:w-44">
                        <Select
                          id={`${baseId}-reasoning-effort`}
                          aria-label="GPT 推理强度"
                          value={settings.reasoning_effort}
                          onValueChange={(v) => change("reasoning_effort", v)}
                          options={REASONING_OPTIONS}
                        />
                      </div>
                    </div>
                  </div>
                </div>
              </div>

              {/* Card 2: Frequency, Concurrency & Adaptive Backoff */}
              <div id="ic-card-schedule" className="ic-card">
                <div className="ic-card-header">
                  <div className="ic-card-heading">
                    <span className="ic-card-icon">
                      <Clock3 className="size-4" />
                    </span>
                    <div className="min-w-0">
                      <h3 className="text-sm font-semibold leading-tight text-foreground">
                        频率与资源
                      </h3>
                      <p className="mt-0.5 text-xs text-muted-foreground">
                        调节巡检周期、并发上限、记录保留及自适应退避策略
                      </p>
                    </div>
                  </div>
                  <ValuePill tone={settings.adaptive_enabled ? "info" : "neutral"}>
                    {settings.adaptive_enabled ? "自适应退避" : "固定间隔"}
                  </ValuePill>
                </div>

                <div className="ic-card-body space-y-5">
                  <div className="grid gap-4 sm:grid-cols-3">
                    {renderNumericField(
                      "interval_seconds",
                      "正常间隔（秒）",
                      1,
                      86400,
                      { duration: true },
                    )}
                    {renderNumericField(
                      "retry_seconds",
                      "异常重试间隔（秒）",
                      1,
                      86400,
                      { duration: true },
                    )}
                    {renderNumericField(
                      "timeout_seconds",
                      "请求超时（秒）",
                      1,
                      3600,
                      { duration: true },
                    )}
                  </div>

                  <div className="grid gap-4 sm:grid-cols-2">
                    {renderNumericField("concurrency", "全局检测并发", 1, 100, {
                      unitLabel: "手动 + 自动共享",
                    })}
                    {renderNumericField(
                      "retention",
                      "每账号保留记录",
                      1,
                      10000,
                      { unitLabel: "条 / 账号" },
                    )}
                  </div>

                  {/* Adaptive Probing Panel */}
                  <div
                    className="ic-adaptive-panel space-y-4"
                    data-active={settings.adaptive_enabled ?? false}
                  >
                    <div className="flex items-start justify-between gap-3">
                      <div className="flex items-start gap-2.5">
                        <span className="mt-0.5 flex size-7 shrink-0 items-center justify-center rounded-lg border border-border/75 bg-card text-primary">
                          <Activity className="size-3.5" />
                        </span>
                        <div className="min-w-0">
                          <div className="flex flex-wrap items-center gap-2">
                            <span className="text-sm font-semibold text-foreground">
                              自适应检测
                            </span>
                            {settings.adaptive_enabled && (
                              <ValuePill tone="primary">已启用</ValuePill>
                            )}
                          </div>
                          <p className="mt-0.5 text-xs leading-relaxed text-muted-foreground">
                            暂停后未通过则间隔翻倍；检测正常后加速确认。恢复调度后，正常检测逐步减轻历史退避。关闭时沿用固定间隔。
                          </p>
                        </div>
                      </div>
                      <Switch
                        aria-label="自适应检测"
                        checked={settings.adaptive_enabled ?? false}
                        onCheckedChange={(v) => change("adaptive_enabled", v)}
                      />
                    </div>

                    {settings.adaptive_enabled && (
                      <div className="space-y-4 border-t border-border/70 pt-4">
                        <div className="ic-flow-strip">
                          <span className="text-[11px] font-medium text-muted-foreground">
                            退避
                          </span>
                          <span className="ic-flow-node">
                            {formatIntelligenceDuration(
                              settings.pause_initial_seconds,
                            )}
                          </span>
                          <ArrowRight className="size-3 text-muted-foreground" />
                          <span className="text-[11px] text-muted-foreground">
                            ×2 指数退避
                          </span>
                          <ArrowRight className="size-3 text-muted-foreground" />
                          <span className="ic-flow-node">
                            上限{" "}
                            {formatIntelligenceDuration(
                              settings.pause_max_seconds,
                            )}
                          </span>
                          <span className="mx-1 text-border">|</span>
                          <span className="text-[11px] font-medium text-muted-foreground">
                            恢复确认
                          </span>
                          <span className="ic-flow-node">
                            {formatIntelligenceDuration(
                              settings.recovery_initial_seconds,
                            )}
                          </span>
                          <ArrowRight className="size-3 text-muted-foreground" />
                          <span className="ic-flow-node">
                            最短{" "}
                            {formatIntelligenceDuration(
                              settings.recovery_min_seconds,
                            )}
                          </span>
                        </div>

                        {adaptiveBoundsError && (
                          <div
                            role="alert"
                            className="flex items-center gap-2 rounded-lg border border-destructive/40 bg-destructive/8 px-3 py-2 text-xs text-destructive"
                          >
                            <AlertTriangle className="size-3.5 shrink-0" />
                            <span>{adaptiveBoundsError}</span>
                          </div>
                        )}

                        <div className="grid gap-4 sm:grid-cols-2">
                          {renderNumericField(
                            "pause_initial_seconds",
                            "暂停初始间隔（秒）",
                            1,
                            2592000,
                            { duration: true },
                          )}
                          {renderNumericField(
                            "pause_max_seconds",
                            "暂停最大间隔（秒）",
                            1,
                            2592000,
                            { duration: true },
                          )}
                          {renderNumericField(
                            "recovery_initial_seconds",
                            "恢复确认初始间隔（秒）",
                            1,
                            2592000,
                            { duration: true },
                          )}
                          {renderNumericField(
                            "recovery_min_seconds",
                            "恢复确认最短间隔（秒）",
                            1,
                            2592000,
                            { duration: true },
                          )}
                        </div>

                        <p className="text-xs leading-relaxed text-muted-foreground">
                          恢复确认间隔逐次减半（最短间隔至少一分钟时按整分钟向下取整），直到达到下方连续通过次数。实际等待有最多
                          10% 的提前抖动。最大间隔越长，发现恢复可能越晚。
                        </p>
                      </div>
                    )}
                  </div>
                </div>
              </div>

              {/* Card 3: Auto Action Policy */}
              <div id="ic-card-policy" className="ic-card">
                <div className="ic-card-header">
                  <div className="ic-card-heading">
                    <span className="ic-card-icon">
                      <ShieldAlert className="size-4" />
                    </span>
                    <div className="min-w-0">
                      <h3 className="text-sm font-semibold leading-tight text-foreground">
                        自动处置
                      </h3>
                      <p className="mt-0.5 text-xs text-muted-foreground">
                        连续未通过达到阈值时的自动隔离动作与恢复门槛
                      </p>
                    </div>
                  </div>
                  <ValuePill
                    tone={settings.action === "none" ? "neutral" : "warning"}
                    dot
                  >
                    {intelligenceActionLabels[settings.action]}
                  </ValuePill>
                </div>

                <div className="ic-card-body space-y-5">
                  <fieldset className="space-y-2.5">
                    <legend className="text-sm font-medium text-foreground">
                      达到未通过阈值时
                    </legend>
                    <div className="ic-choice-grid">
                      {ACTION_OPTIONS.map((opt) => {
                        const selected = settings.action === opt.value;
                        return (
                          <label
                            key={opt.value}
                            className="ic-choice-card"
                            data-selected={selected}
                          >
                            <input
                              type="radio"
                              name={`${baseId}-action`}
                              value={opt.value}
                              checked={selected}
                              onChange={() => change("action", opt.value)}
                              className="sr-only"
                            />
                            <span className="flex items-center justify-between gap-2 text-sm font-medium text-foreground">
                              <span>{opt.title}</span>
                              {selected && (
                                <CheckCircle2 className="size-3.5 shrink-0 text-primary" />
                              )}
                            </span>
                            <span className="text-[11.5px] leading-relaxed text-muted-foreground">
                              {opt.desc}
                            </span>
                          </label>
                        );
                      })}
                    </div>
                  </fieldset>

                  <div className="grid gap-4 sm:grid-cols-2">
                    {renderNumericField(
                      "degrade_threshold",
                      "连续未通过次数",
                      1,
                      1000,
                      { unitLabel: "触发处置" },
                    )}
                    {renderNumericField(
                      "recover_threshold",
                      "连续恢复次数",
                      1,
                      1000,
                      { unitLabel: "自动解除" },
                    )}
                    {settings.action === "switch_group" && (
                      <Field
                        id={`${baseId}-target-group`}
                        label="目标分组"
                        className="sm:col-span-2"
                        hint="切组仅允许与已启用检测来源兼容的分组；保存时会自动校验冲突账号。"
                      >
                        <Select
                          id={`${baseId}-target-group`}
                          aria-label="目标分组"
                          value={String(settings.target_group_id || "")}
                          onValueChange={(v) =>
                            change("target_group_id", Number(v))
                          }
                          placeholder="选择分组"
                          options={eligibleGroups.map((g) => ({
                            value: String(g.id),
                            label: `${g.name}（${CHANNEL_DISPLAY_NAMES[g.channel ?? "codex"] ?? g.channel}）`,
                          }))}
                        />
                      </Field>
                    )}
                  </div>

                  {/* Live Policy Flow Summary */}
                  {settings.action !== "none" && (
                    <div className="ic-flow-strip">
                      <span className="ic-flow-node text-destructive">
                        <XCircle className="size-3.5" />
                        连续 {settings.degrade_threshold} 次未通过
                      </span>
                      <ArrowRight className="size-3.5 text-muted-foreground" />
                      <span className="ic-flow-node text-amber-700 dark:text-amber-300">
                        <PauseCircle className="size-3.5" />
                        {settings.action === "pause"
                          ? "暂停业务调度"
                          : `切入${targetGroupName ? `「${targetGroupName}」` : "目标分组"}`}
                      </span>
                      <ArrowRight className="size-3.5 text-muted-foreground" />
                      <span className="ic-flow-node text-emerald-700 dark:text-emerald-300">
                        <ShieldCheck className="size-3.5" />
                        连续 {settings.recover_threshold} 次正常后
                        {settings.action === "pause" ? "恢复调度" : "还原原分组"}
                      </span>
                    </div>
                  )}

                  {/* Target Group Channel Conflict Panel */}
                  {targetConflict && (
                    <div
                      ref={conflictPanel}
                      role="alert"
                      className="space-y-3 rounded-xl border border-destructive/45 bg-destructive/[0.06] p-4 text-sm"
                    >
                      <div className="flex items-start gap-2.5">
                        <AlertTriangle className="mt-0.5 size-4 shrink-0 text-destructive" />
                        <div className="min-w-0 space-y-1">
                          <p className="font-semibold text-foreground">
                            有 {targetConflict.conflict_count}{" "}
                            个账号的检测通道与目标分组不兼容，配置尚未保存。
                          </p>
                          <p className="text-xs leading-relaxed text-muted-foreground">
                            目标分组：
                            {groups.find(
                              (g) => g.id === targetConflict.target_group_id,
                            )?.name || `#${targetConflict.target_group_id}`}
                            （{targetConflict.target_group_channel}
                            ）。可关闭下列账号的自动检测后重新保存，或调整处置策略。
                          </p>
                        </div>
                      </div>

                      <ul className="max-h-60 space-y-2 overflow-y-auto overscroll-contain pr-1">
                        {targetConflict.conflicts.map((account) => (
                          <li
                            key={account.account_id}
                            className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border/75 bg-card px-3 py-2"
                          >
                            <span className="min-w-0 break-all text-xs font-medium text-foreground">
                              #{account.account_id} ·{" "}
                              {account.account_name || "未命名账号"} ·{" "}
                              {account.channel}
                            </span>
                            <Button
                              type="button"
                              variant="outline"
                              size="xs"
                              disabled={busy}
                              onClick={() => {
                                const next = new URLSearchParams(params);
                                next.delete("run");
                                next.set(
                                  "account_id",
                                  String(account.account_id),
                                );
                                setParams(next);
                              }}
                            >
                              查看账号检测
                            </Button>
                          </li>
                        ))}
                      </ul>

                      {targetConflict.conflict_count >
                        targetConflict.conflicts.length && (
                        <p className="text-xs text-muted-foreground">
                          当前列出前 {targetConflict.conflicts.length}{" "}
                          个；处理后重新保存可查看剩余冲突。
                        </p>
                      )}

                      <div className="flex flex-wrap items-center gap-3 border-t border-destructive/20 pt-3">
                        <Button
                          type="button"
                          variant="outline"
                          size="sm"
                          disabled={busy}
                          onClick={() => void disableConflicts()}
                        >
                          关闭以上 {targetConflict.conflicts.length}{" "}
                          个账号的自动检测
                        </Button>
                        <p className="text-xs text-muted-foreground">
                          仅关闭自动检测，账号的业务调度和已有处置恢复状态保持不变。
                        </p>
                      </div>
                    </div>
                  )}

                  {/* Collapsible Policy Notes */}
                  <details className="ic-details">
                    <summary>
                      <ChevronRight className="ic-details-chevron size-4" />
                      <span>处置规则与边界说明</span>
                    </summary>
                    <div className="ic-details-content">
                      <ul className="list-disc space-y-1 pl-4">
                        <li>
                          上游错误不计为降智；开启自适应时会中断恢复确认。
                        </li>
                        <li>人工修改调度或分组优先，并重置连续次数。</li>
                        <li>
                          关闭暂停策略不会自动释放已有暂停；关闭切组策略后，已切组账号仍可按恢复阈值还原原分组。
                        </li>
                        <li>检测暂停期间继续检测，以观察何时恢复正常。</li>
                      </ul>
                    </div>
                  </details>
                </div>
              </div>
            </section>

            {/* Right Column: Question Bank (Sticky on wide screens) */}
            <section
              aria-labelledby="intelligence-questions-title"
              className="ic-questions-col min-w-0 space-y-4"
            >
              <div className="space-y-1.5">
                <div className="ic-section-head">
                  <div className="ic-section-title-group">
                    <h2
                      id="intelligence-questions-title"
                      className="ic-section-title"
                    >
                      检测题库
                    </h2>
                    <ValuePill
                      tone={
                        settings.enabled && enabledQuestionCount === 0
                          ? "warning"
                          : enabledQuestionCount > 0
                            ? "success"
                            : "neutral"
                      }
                    >
                      {enabledQuestionCount} / {settings.questions.length} 启用
                    </ValuePill>
                  </div>
                </div>

                <p className="ic-section-caption">
                  每个账号按启用题目顺序轮换，每次一道题；编辑后统一保存。
                </p>
              </div>

              <div className="ic-card">
                <div className="ic-card-header">
                  <div className="ic-card-heading">
                    <span className="ic-card-icon">
                      <BookOpenCheck className="size-4" />
                    </span>
                    <div className="min-w-0">
                      <h3 className="text-sm font-semibold leading-tight text-foreground">
                        题目列表
                      </h3>
                      <p className="mt-0.5 text-xs text-muted-foreground">
                        共 {settings.questions.length} 道题 ·{" "}
                        {enabledQuestionCount} 道参与轮换
                      </p>
                    </div>
                  </div>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={addQuestion}
                  >
                    <Plus className="size-4" />
                    新增题目
                  </Button>
                </div>

                <div className="ic-card-body space-y-3.5">
                  {/* Show search/filter bar once bank has 3+ questions */}
                  {settings.questions.length >= 3 && (
                    <search className="flex flex-wrap items-center gap-2">
                      <div className="relative min-w-0 flex-1">
                        <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
                        <Input
                          type="search"
                          value={questionQuery}
                          onChange={(e) => setQuestionQuery(e.target.value)}
                          placeholder="筛选题目名称、正文或预期答案…"
                          aria-label="筛选题目"
                          className="h-8.5 pl-8 pr-8 text-xs"
                        />
                        {questionQuery && (
                          <button
                            type="button"
                            aria-label="清空题目筛选"
                            onClick={() => setQuestionQuery("")}
                            className="absolute top-1/2 right-2 -translate-y-1/2 rounded p-0.5 text-muted-foreground hover:text-foreground"
                          >
                            <X className="size-3.5" />
                          </button>
                        )}
                      </div>
                      <Button
                        type="button"
                        variant={onlyEnabledQuestions ? "secondary" : "outline"}
                        size="sm"
                        aria-pressed={onlyEnabledQuestions}
                        onClick={() => setOnlyEnabledQuestions((v) => !v)}
                        className="h-8.5 text-xs"
                      >
                        仅看已启用
                      </Button>
                    </search>
                  )}

                  {visibleQuestions.length > 0 && (
                    <div className="space-y-3">
                      {visibleQuestions.map(({ item: q, index }) => {
                        const isEditing = question?.id === q.id;
                        const isQuestionDirty =
                          savedQuestionMap.get(q.id) !== JSON.stringify(q);
                        const expectedPreview = q.expected_answer
                          ? q.expected_answer.length > 36
                            ? `${q.expected_answer.slice(0, 36)}…`
                            : q.expected_answer
                          : "未填写";

                        return (
                          <article
                            key={q.id}
                            className="ic-question-card"
                            data-enabled={q.enabled}
                            data-editing={isEditing}
                          >
                            <div className="ic-question-body">
                              <div className="ic-question-head">
                                <div className="flex min-w-0 flex-1 items-center gap-2">
                                  <span
                                    className={cn(
                                      "inline-flex h-5.5 min-w-6 shrink-0 items-center justify-center rounded-md border px-1.5 font-mono text-[11px] font-semibold tabular-nums",
                                      q.enabled
                                        ? "border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300"
                                        : "border-border/80 bg-muted/60 text-muted-foreground",
                                    )}
                                    title={`轮换顺序第 ${index + 1} 题`}
                                  >
                                    #{index + 1}
                                  </span>
                                  <span className="truncate text-sm font-semibold text-foreground">
                                    {q.name || "未命名题目"}
                                  </span>
                                  <span
                                    className={cn(
                                      "inline-flex shrink-0 items-center gap-1 rounded-full px-1.5 py-0.5 text-[10.5px] font-medium",
                                      q.enabled
                                        ? "bg-emerald-500/10 text-emerald-700 dark:text-emerald-300"
                                        : "bg-muted text-muted-foreground",
                                    )}
                                  >
                                    <span
                                      className={cn(
                                        "size-1.5 rounded-full",
                                        q.enabled
                                          ? "bg-emerald-500"
                                          : "bg-muted-foreground/50",
                                      )}
                                    />
                                    {q.enabled ? "已启用" : "已停用"}
                                  </span>
                                  {isQuestionDirty && (
                                    <span className="inline-flex shrink-0 items-center rounded-full bg-amber-500/12 px-1.5 py-0.5 text-[10px] font-medium text-amber-700 dark:text-amber-300">
                                      未保存
                                    </span>
                                  )}
                                </div>
                                <Switch
                                  aria-label={`启用 ${q.name}`}
                                  checked={q.enabled}
                                  onCheckedChange={(enabled) =>
                                    change(
                                      "questions",
                                      settings.questions.map((item) =>
                                        item.id === q.id
                                          ? { ...item, enabled }
                                          : item,
                                      ),
                                    )
                                  }
                                />
                              </div>

                              {!isEditing && (
                                <div className="ic-question-prompt-box">
                                  <p className="ic-question-prompt-text">
                                    {q.prompt.trim() ||
                                      "尚未填写题目正文，点击下方编辑补充内容…"}
                                  </p>
                                </div>
                              )}

                              <div className="ic-question-specs">
                                <span className="ic-question-spec font-medium">
                                  {intelligenceMatchModeLabels[q.match_mode]}
                                </span>
                                <span
                                  className="ic-question-spec font-mono tabular-nums"
                                  title={`${q.max_duration_ms} ms`}
                                >
                                  <Clock3
                                    aria-hidden="true"
                                    className="size-3 shrink-0 opacity-75"
                                  />
                                  ≤{" "}
                                  {formatIntelligenceDurationMs(
                                    q.max_duration_ms,
                                  )}
                                </span>
                                <span className="ic-question-spec ic-question-spec-expected font-mono">
                                  <span className="font-sans text-[10.5px] opacity-80">
                                    预期
                                  </span>
                                  <span className="truncate">
                                    {expectedPreview}
                                  </span>
                                </span>
                              </div>
                            </div>

                            <div className="ic-question-footer">
                              <div className="flex items-center gap-0.5">
                                <Button
                                  type="button"
                                  variant="ghost"
                                  size="icon-sm"
                                  aria-label={`上移 ${q.name}`}
                                  title="上移"
                                  disabled={index === 0}
                                  onClick={() => reorder(index, -1)}
                                  className="size-7 text-muted-foreground hover:text-foreground"
                                >
                                  <ArrowUp className="size-3.5" />
                                </Button>
                                <Button
                                  type="button"
                                  variant="ghost"
                                  size="icon-sm"
                                  aria-label={`下移 ${q.name}`}
                                  title="下移"
                                  disabled={
                                    index === settings.questions.length - 1
                                  }
                                  onClick={() => reorder(index, 1)}
                                  className="size-7 text-muted-foreground hover:text-foreground"
                                >
                                  <ArrowDown className="size-3.5" />
                                </Button>
                                <span
                                  aria-hidden="true"
                                  className="mx-1 h-3.5 w-px bg-border/80"
                                />
                                <Button
                                  type="button"
                                  variant="ghost"
                                  size="icon-sm"
                                  aria-label={`复制 ${q.name}`}
                                  title="复制题目"
                                  onClick={() => duplicateQuestion(q)}
                                  className="size-7 text-muted-foreground hover:text-foreground"
                                >
                                  <Copy className="size-3.5" />
                                </Button>
                                <Button
                                  type="button"
                                  variant="ghost"
                                  size="icon-sm"
                                  aria-label={`删除 ${q.name}`}
                                  title="删除题目"
                                  className="size-7 text-muted-foreground hover:text-destructive"
                                  onClick={() => {
                                    change(
                                      "questions",
                                      settings.questions.filter(
                                        (item) => item.id !== q.id,
                                      ),
                                    );
                                    if (editor === q.id) setEditor(null);
                                  }}
                                >
                                  <Trash2 className="size-3.5" />
                                </Button>
                              </div>

                              <Button
                                type="button"
                                variant={isEditing ? "secondary" : "outline"}
                                size="xs"
                                aria-expanded={isEditing}
                                onClick={() => {
                                  setEditor(isEditing ? null : q.id);
                                  setSampleOutput("");
                                }}
                                className="h-7 gap-1.5 px-2.5 text-xs"
                              >
                                {isEditing ? (
                                  <>
                                    <ChevronUp
                                      aria-hidden="true"
                                      className="size-3.5"
                                    />
                                    收起
                                  </>
                                ) : (
                                  <>
                                    <Pencil
                                      aria-hidden="true"
                                      className="size-3"
                                    />
                                    编辑
                                  </>
                                )}
                              </Button>
                            </div>

                            {isEditing && question && (
                              <div className="ic-question-editor space-y-4">
                                <div className="grid gap-4 sm:grid-cols-2">
                                  <Field
                                    id={`${baseId}-q-name-${q.id}`}
                                    label="题目名称"
                                  >
                                    <Input
                                      id={`${baseId}-q-name-${q.id}`}
                                      value={question.name}
                                      placeholder="例如：糖果配对"
                                      onChange={(e) =>
                                        editQuestion({ name: e.target.value })
                                      }
                                    />
                                  </Field>

                                  <Field
                                    id={`${baseId}-q-mode-${q.id}`}
                                    label="匹配方式"
                                  >
                                    <Select
                                      id={`${baseId}-q-mode-${q.id}`}
                                      aria-label="匹配方式"
                                      value={question.match_mode}
                                      onValueChange={(v) =>
                                        editQuestion({
                                          match_mode:
                                            v as IntelligenceQuestion["match_mode"],
                                        })
                                      }
                                      options={MATCH_MODE_OPTIONS}
                                    />
                                  </Field>

                                  <Field
                                    id={`${baseId}-q-prompt-${q.id}`}
                                    label="题目正文"
                                    className="sm:col-span-2"
                                    meta={
                                      <span className="ic-field-meta">
                                        {question.prompt.length} 字
                                      </span>
                                    }
                                  >
                                    <textarea
                                      id={`${baseId}-q-prompt-${q.id}`}
                                      rows={6}
                                      className="ic-textarea"
                                      placeholder="输入发送给模型的固定检测提示词…"
                                      value={question.prompt}
                                      onChange={(e) =>
                                        editQuestion({ prompt: e.target.value })
                                      }
                                    />
                                  </Field>

                                  <Field
                                    id={`${baseId}-q-expected-${q.id}`}
                                    label="预期答案 / 正则"
                                    error={regexIssue || undefined}
                                    hint={
                                      question.match_mode === "regex"
                                        ? "后端使用 Go RE2 引擎匹配标准化后的文本。"
                                        : "判定前自动执行 NFKC 标准化并去除首尾空白及单层代码围栏。"
                                    }
                                  >
                                    <Input
                                      id={`${baseId}-q-expected-${q.id}`}
                                      value={question.expected_answer}
                                      autoCorrect="off"
                                      autoCapitalize="none"
                                      spellCheck={false}
                                      aria-invalid={
                                        Boolean(regexIssue) || undefined
                                      }
                                      className="font-mono text-xs"
                                      onChange={(e) =>
                                        editQuestion({
                                          expected_answer: e.target.value,
                                        })
                                      }
                                    />
                                  </Field>

                                  <Field
                                    id={`${baseId}-q-duration-${q.id}`}
                                    label="耗时阈值（毫秒）"
                                    meta={
                                      <span className="ic-field-meta">
                                        {formatIntelligenceDurationMs(
                                          question.max_duration_ms,
                                        )}
                                      </span>
                                    }
                                  >
                                    <Input
                                      id={`${baseId}-q-duration-${q.id}`}
                                      type="number"
                                      inputMode="numeric"
                                      min={1}
                                      value={question.max_duration_ms}
                                      className="font-mono tabular-nums"
                                      onChange={(e) =>
                                        editQuestion({
                                          max_duration_ms: Number(
                                            e.target.value,
                                          ),
                                        })
                                      }
                                    />
                                    <div className="flex flex-wrap items-center gap-1.5 pt-0.5">
                                      {DURATION_PRESETS_MS.map((preset) => (
                                        <button
                                          key={preset}
                                          type="button"
                                          className="ic-preset-chip"
                                          data-active={
                                            question.max_duration_ms === preset
                                          }
                                          onClick={() =>
                                            editQuestion({
                                              max_duration_ms: preset,
                                            })
                                          }
                                        >
                                          {preset / 1000}s
                                        </button>
                                      ))}
                                    </div>
                                  </Field>
                                </div>

                                {/* Local Answer Match Sandbox */}
                                <details className="ic-details">
                                  <summary>
                                    <ChevronRight className="ic-details-chevron size-4" />
                                    <Sparkles className="size-3.5 text-primary" />
                                    <span>本地试测答案匹配规则</span>
                                  </summary>
                                  <div className="ic-details-content space-y-2.5">
                                    <Input
                                      value={sampleOutput}
                                      onChange={(e) =>
                                        setSampleOutput(e.target.value)
                                      }
                                      placeholder="粘贴一段模拟输出，即时验证是否命中预期规则…"
                                      aria-label="模拟模型输出"
                                      className="h-8.5 font-mono text-xs"
                                    />
                                    {matchPreview && (
                                      <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border/75 bg-card px-3 py-2 text-xs">
                                        <span
                                          className={cn(
                                            "inline-flex items-center gap-1.5 font-medium",
                                            matchPreview.error
                                              ? "text-destructive"
                                              : matchPreview.matched
                                                ? "text-emerald-700 dark:text-emerald-400"
                                                : "text-destructive",
                                          )}
                                        >
                                          {matchPreview.matched ? (
                                            <CheckCircle2 className="size-3.5" />
                                          ) : (
                                            <XCircle className="size-3.5" />
                                          )}
                                          {matchPreview.error
                                            ? `规则无效：${matchPreview.error}`
                                            : matchPreview.matched
                                              ? "匹配通过（判定为正常）"
                                              : "未匹配（判定为未通过）"}
                                        </span>
                                        <span className="truncate font-mono text-[11px] text-muted-foreground">
                                          归一化：
                                          {matchPreview.normalizedOutput ||
                                            "空"}
                                        </span>
                                      </div>
                                    )}
                                  </div>
                                </details>
                              </div>
                            )}
                          </article>
                        );
                      })}
                    </div>
                  )}

                  {settings.questions.length > 0 &&
                    visibleQuestions.length === 0 && (
                      <div className="rounded-xl border border-dashed border-border bg-muted/20 px-4 py-8 text-center text-sm text-muted-foreground">
                        <p>当前筛选条件下没有匹配的题目。</p>
                        <Button
                          type="button"
                          variant="outline"
                          size="sm"
                          className="mt-3"
                          onClick={() => {
                            setQuestionQuery("");
                            setOnlyEnabledQuestions(false);
                          }}
                        >
                          重置筛选
                        </Button>
                      </div>
                    )}

                  {!settings.questions.length && (
                    <div className="flex flex-col items-center justify-center gap-3 rounded-xl border border-dashed border-border bg-muted/20 px-6 py-10 text-center">
                      <div className="flex size-11 items-center justify-center rounded-xl bg-muted/70 text-muted-foreground">
                        <BookOpenCheck className="size-5" />
                      </div>
                      <p className="max-w-xs text-sm leading-relaxed text-muted-foreground">
                        暂无题目，开启自动检测前请添加并启用至少一道题。
                      </p>
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        onClick={addQuestion}
                      >
                        <Plus className="size-4" />
                        添加第一道题
                      </Button>
                    </div>
                  )}
                </div>

                {settings.questions.length > 0 && (
                  <div className="ic-rotation-footer">
                    {enabledQuestionCount > 0 ? (
                      <>
                        <span className="shrink-0 font-medium text-foreground/80">
                          轮换顺序
                        </span>
                        {settings.questions
                          .map((q, i) => ({ q, i }))
                          .filter(({ q }) => q.enabled)
                          .map(({ q, i }, pos) => (
                            <span
                              key={q.id}
                              className="inline-flex items-center gap-1.5"
                            >
                              {pos > 0 && (
                                <ArrowRight className="size-3 text-muted-foreground/70" />
                              )}
                              <span className="inline-flex items-center gap-1 rounded-md border border-border/75 bg-card px-1.5 py-0.5 text-[11px] text-foreground">
                                <span className="font-mono text-[10px] text-muted-foreground">
                                  #{i + 1}
                                </span>
                                <span className="max-w-28 truncate">
                                  {q.name || "未命名"}
                                </span>
                              </span>
                            </span>
                          ))}
                      </>
                    ) : (
                      <span className="inline-flex items-center gap-1.5 text-amber-700 dark:text-amber-300">
                        <AlertTriangle className="size-3.5 shrink-0" />
                        <span>
                          当前没有已启用的题目；开启自动检测或手动检测前请至少启用一道题。
                        </span>
                      </span>
                    )}
                  </div>
                )}
              </div>
            </section>
          </div>
        </>
      )}

      {/* Floating Unsaved Changes Action Bar */}
      {dirty && settings && (
        <div className="ic-save-bar" role="status" aria-live="polite">
          <div className="ic-save-bar-inner">
            <div className="flex min-w-0 items-center gap-2.5">
              <span className="size-2 shrink-0 animate-pulse rounded-full bg-amber-500" />
              <div className="min-w-0">
                <div className="flex flex-wrap items-center gap-2 text-xs font-semibold text-foreground">
                  <span>存在未保存的更改</span>
                  <span className="ic-kbd hidden sm:inline-flex">⌘/Ctrl+S</span>
                </div>
                {changedSections.length > 0 && (
                  <p className="mt-0.5 truncate text-[11px] text-muted-foreground">
                    已变更：{changedSections.join(" · ")}
                  </p>
                )}
              </div>
            </div>
            <div className="flex shrink-0 items-center gap-2 max-[540px]:w-full">
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={busy}
                onClick={discardChanges}
                className="max-[540px]:flex-1"
              >
                <RotateCcw className="size-3.5" />
                放弃
              </Button>
              <Button
                type="button"
                size="sm"
                disabled={busy}
                onClick={() => void save()}
                className="max-[540px]:flex-1"
              >
                {busy ? (
                  <Loader2 className="size-3.5 animate-spin" />
                ) : (
                  <Save className="size-3.5" />
                )}
                立即保存
              </Button>
            </div>
          </div>
        </div>
      )}

      <AccountIntelligenceHistoryDialog
        accountID={runID ? null : (accountID ?? null)}
        onClose={() => {
          const next = new URLSearchParams(params);
          next.delete("account_id");
          setParams(next);
        }}
      />
      <IntelligenceRunDialog
        id={runID}
        onClose={() => {
          const next = new URLSearchParams(params);
          next.delete("run");
          setParams(next);
        }}
      />
    </div>
  );
}
