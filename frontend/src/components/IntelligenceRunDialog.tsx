import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import {
  AlertTriangle,
  Check,
  ChevronRight,
  Copy,
  FlaskConical,
  RefreshCw,
} from "lucide-react";
import { api } from "../api";
import {
  intelligenceColor,
  intelligenceStatusLabel,
  type IntelligenceRun,
  type IntelligenceStatus,
} from "../lib/intelligenceCheck";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "./ui/dialog";
import { Button } from "./ui/button";
import { CodeSurface, ValuePill, type ValuePillTone } from "./ui/beautiful";
import { getErrorMessage } from "../utils/error";
import { cn } from "../lib/utils";

function statusTone(status: IntelligenceStatus): ValuePillTone {
  switch (status) {
    case "normal":
      return "success";
    case "degraded":
    case "error":
      return "danger";
    case "running":
      return "primary";
    case "queued":
      return "info";
    default:
      return "neutral";
  }
}

function CopySnippetButton({
  text,
  label,
  t,
}: {
  text: string;
  label: string;
  t: TFunction;
}) {
  const [copied, setCopied] = useState(false);
  if (!text) return null;
  const copy = async () => {
    try {
      await navigator.clipboard?.writeText(text);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
    } catch {
      // ignore
    }
  };
  return (
    <button
      type="button"
      onClick={() => void copy()}
      aria-label={label}
      className="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-[11px] font-medium text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
    >
      {copied ? (
        <>
          <Check className="size-3 text-emerald-500" />
          <span className="text-emerald-600 dark:text-emerald-400">
            {t("intelligenceCheck.historyDialog.copied")}
          </span>
        </>
      ) : (
        <>
          <Copy className="size-3" />
          <span>{t("intelligenceCheck.historyDialog.copy")}</span>
        </>
      )}
    </button>
  );
}

export default function IntelligenceRunDialog({
  id,
  onClose,
}: {
  id: number | null;
  onClose: () => void;
}) {
  const { t, i18n } = useTranslation();
  const locale = i18n.language || undefined;
  const [run, setRun] = useState<IntelligenceRun | null>(null);
  const [error, setError] = useState("");
  const [retry, setRetry] = useState(0);

  useEffect(() => {
    setRun(null);
    setError("");
    if (!id) return;
    const controller = new AbortController();
    let timer: ReturnType<typeof window.setTimeout> | undefined;
    const load = async () => {
      try {
        const { run } = await api.getIntelligenceRun(id, controller.signal);
        if (controller.signal.aborted) return;
        setRun(run);
        setError("");
        if (run.status === "queued" || run.status === "running") {
          timer = window.setTimeout(() => {
            void load();
          }, 4000);
        }
      } catch (e) {
        if (!controller.signal.aborted) setError(getErrorMessage(e));
      }
    };
    void load();
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [id, retry]);

  const durationMs = run?.duration_ms ?? 0;
  const thresholdMs = run?.question.max_duration_ms || 1;
  const latencyRatio = Math.min(
    100,
    Math.round((durationMs / thresholdMs) * 100),
  );
  const latencyOver = durationMs >= thresholdMs;

  const judgeModeLabel = run
    ? {
        answer: t("intelligenceCheck.judgeMode.answer"),
        latency: t("intelligenceCheck.judgeMode.latency"),
        both: t("intelligenceCheck.judgeMode.bothShort"),
      }[run.judge_mode]
    : "";

  const matchModeLabel = run
    ? t(`intelligenceCheck.matchMode.${run.question.match_mode}`, {
        defaultValue: run.question.match_mode,
      })
    : "";

  return (
    <Dialog
      open={!!id}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="sm:max-w-3xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <span className="flex size-7 shrink-0 items-center justify-center rounded-lg border border-primary/20 bg-primary/10 text-primary">
              <FlaskConical className="size-3.5" />
            </span>
            <span>{t("intelligenceCheck.runDialog.title", { id: id ?? "" })}</span>
          </DialogTitle>
          <DialogDescription>
            {t("intelligenceCheck.runDialog.description")}
          </DialogDescription>
        </DialogHeader>

        {error && (
          <div
            role="alert"
            className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-destructive/40 bg-destructive/8 px-4 py-3 text-sm text-destructive"
          >
            <span className="inline-flex items-center gap-2">
              <AlertTriangle className="size-4 shrink-0" />
              {error}
            </span>
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() => setRetry((n) => n + 1)}
            >
              <RefreshCw className="size-3.5" />
              {t("intelligenceCheck.runDialog.retry")}
            </Button>
          </div>
        )}

        {!run && !error && (
          <p className="py-10 text-center text-sm text-muted-foreground">
            {t("intelligenceCheck.runDialog.loading")}
          </p>
        )}

        {run && (
          <div className="space-y-4 text-sm">
            {/* Hero Status Banner */}
            <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-border/80 bg-muted/30 p-3.5">
              <div className="flex flex-wrap items-center gap-2">
                <ValuePill tone={statusTone(run.status)}>
                  <span
                    className="size-1.5 rounded-full bg-current"
                    style={{ backgroundColor: intelligenceColor(run.status) }}
                  />
                  {intelligenceStatusLabel(run.status, t)}
                </ValuePill>
                <span className="font-medium text-foreground break-all">
                  {run.account_name} (#{run.account_id})
                </span>
                <span className="rounded-md border border-border/70 bg-card px-1.5 py-0.5 text-[11px] text-muted-foreground">
                  {run.source === "manual"
                    ? t("intelligenceCheck.historyDialog.sourceManual")
                    : t("intelligenceCheck.historyDialog.sourceAutomatic")}
                </span>
              </div>

              <div className="flex min-w-[180px] flex-col gap-1">
                <div className="flex items-center justify-between gap-2 text-[11px] tabular-nums">
                  <span className="text-muted-foreground">
                    {t("intelligenceCheck.runDialog.durationShort", {
                      actual: (durationMs / 1000).toFixed(2),
                      threshold: (thresholdMs / 1000).toFixed(2),
                    })}
                  </span>
                  <span
                    className={cn(
                      "font-mono font-medium",
                      latencyOver
                        ? "text-destructive"
                        : "text-emerald-600 dark:text-emerald-400",
                    )}
                  >
                    {latencyRatio}%
                  </span>
                </div>
                <div className="h-1.5 w-full overflow-hidden rounded-full bg-muted">
                  <div
                    className={cn(
                      "h-full rounded-full",
                      latencyOver ? "bg-destructive" : "bg-emerald-500",
                    )}
                    style={{ width: `${Math.max(4, latencyRatio)}%` }}
                  />
                </div>
              </div>
            </div>

            {/* Structured Metadata Grid */}
            <dl className="grid grid-cols-2 gap-2.5 sm:grid-cols-3">
              {[
                [t("intelligenceCheck.runDialog.requestModel"), run.model],
                [t("intelligenceCheck.runDialog.responseModel"), run.response_model || "—"],
                [
                  t("intelligenceCheck.runDialog.reasoningEffort"),
                  run.reasoning_effort || t("intelligenceCheck.runDialog.reasoningDefault"),
                ],
                [t("intelligenceCheck.runDialog.judgeMode"), judgeModeLabel],
                [t("intelligenceCheck.runDialog.configRevision"), `rev.${run.config_revision}`],
                [
                  t("intelligenceCheck.runDialog.action"),
                  run.action
                    ? intelligenceStatusLabel(run.action, t)
                    : t("intelligenceCheck.runDialog.actionNone"),
                ],
                [
                  t("intelligenceCheck.runDialog.tokens"),
                  `${run.input_tokens} / ${run.output_tokens} / ${run.reasoning_tokens}`,
                ],
                [
                  t("intelligenceCheck.runDialog.durationThreshold"),
                  `${run.duration_ms ?? 0} / ${run.question.max_duration_ms} ms`,
                ],
                [
                  t("intelligenceCheck.runDialog.startedAt"),
                  run.started_at
                    ? new Date(run.started_at).toLocaleString(locale)
                    : t("intelligenceCheck.runDialog.notStarted"),
                ],
              ].map(([label, value]) => (
                <div
                  key={label}
                  className="rounded-xl border border-border/70 bg-card px-3 py-2"
                >
                  <dt className="text-[11px] text-muted-foreground">{label}</dt>
                  <dd className="mt-1 break-words font-mono text-xs font-medium tabular-nums text-foreground">
                    {value}
                  </dd>
                </div>
              ))}
            </dl>

            {/* Prompt Block */}
            <div className="space-y-1.5">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-2">
                  <h3 className="font-semibold text-foreground">
                    {run.question.name}
                  </h3>
                  <span className="rounded-md bg-muted/70 px-1.5 py-0.5 text-[11px] text-muted-foreground">
                    {matchModeLabel}
                  </span>
                </div>
                <CopySnippetButton
                  text={run.question.prompt}
                  label={t("intelligenceCheck.runDialog.copyPromptAria")}
                  t={t}
                />
              </div>
              <pre className="max-h-56 overflow-auto overscroll-contain whitespace-pre-wrap break-words rounded-xl border border-border/75 bg-muted/30 p-3.5 font-sans text-sm leading-relaxed">
                {run.question.prompt}
              </pre>
            </div>

            {/* Expected vs Actual Answer */}
            <div className="space-y-2 rounded-xl border border-border/75 bg-card p-3.5">
              <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/60 pb-2.5 text-xs">
                <span className="text-muted-foreground">
                  {t("intelligenceCheck.runDialog.expectedPrefix")}
                  <code className="rounded bg-primary/10 px-1.5 py-0.5 font-mono text-primary">
                    {run.question.expected_answer}
                  </code>
                </span>
                <CopySnippetButton
                  text={run.output}
                  label={t("intelligenceCheck.runDialog.copyOutputAria")}
                  t={t}
                />
              </div>
              <div>
                <h3 className="mb-1.5 text-xs font-medium text-muted-foreground">
                  {t("intelligenceCheck.runDialog.finalOutput")}
                </h3>
                <pre className="max-h-72 overflow-auto overscroll-contain whitespace-pre-wrap break-words rounded-lg border border-border/65 bg-muted/30 p-3 font-sans text-sm">
                  {run.output || t("intelligenceCheck.runDialog.noAnswer")}
                </pre>
              </div>
            </div>

            {run.action_message && (
              <p className="rounded-xl border border-amber-500/25 bg-amber-500/8 px-3.5 py-2.5 text-xs text-amber-800 dark:text-amber-300">
                {run.action_message}
              </p>
            )}

            {run.error && (
              <div
                role="alert"
                className="rounded-xl border border-destructive/35 bg-destructive/[0.06] p-3.5 text-sm text-destructive"
              >
                <div className="mb-1 flex items-center gap-1.5 text-xs font-semibold">
                  <AlertTriangle className="size-3.5" />
                  <span>{t("intelligenceCheck.runDialog.errorTitle")}</span>
                </div>
                <pre className="whitespace-pre-wrap break-words font-sans text-xs">
                  {run.error}
                </pre>
              </div>
            )}

            {run.effective_context && (
              <details className="rounded-xl border border-border/75 bg-muted/20 p-3">
                <summary className="flex cursor-pointer list-none items-center gap-1.5 text-xs font-medium text-muted-foreground hover:text-foreground [&::-webkit-details-marker]:hidden">
                  <ChevronRight className="size-3.5 transition-transform [[open]>&]:rotate-90" />
                  <span>{t("intelligenceCheck.runDialog.effectiveContext")}</span>
                </summary>
                <div className="mt-2.5">
                  <CodeSurface
                    code={JSON.stringify(run.effective_context, null, 2)}
                    title="effective_context"
                    language="json"
                    maxHeightClassName="max-h-64"
                  />
                </div>
              </details>
            )}
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}
