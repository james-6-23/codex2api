import { memo, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  Copy,
  Check,
  Play,
  Loader2,
  ChevronRight,
  Link as LinkIcon,
  Eye,
  EyeOff,
  Braces,
  RotateCcw,
} from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Select } from "@/components/ui/select";
import {
  Dialog,
  DialogContent,
  DialogTitle,
  DialogDescription,
} from "@/components/ui/dialog";
import type { EndpointSpec } from "./docsContent";
import { useHighlightedHtml } from "../../hooks/useHighlighter";

async function copyText(text: string) {
  try {
    await navigator.clipboard.writeText(text);
  } catch {
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.style.cssText = "position:fixed;left:-9999px";
    document.body.appendChild(ta);
    ta.select();
    document.execCommand("copy");
    document.body.removeChild(ta);
  }
}

function statusGroup(code: number): "2xx" | "3xx" | "4xx" | "5xx" {
  if (code < 300) return "2xx";
  if (code < 400) return "3xx";
  if (code < 500) return "4xx";
  return "5xx";
}

function formatLangTag(lang: string): string {
  const normalized = lang.toLowerCase();
  if (normalized === "bash" || normalized === "shell" || normalized === "shellscript") {
    return "bash";
  }
  if (normalized === "javascript") return "js";
  if (normalized === "python") return "py";
  return normalized;
}

export const CodeBlock = memo(function CodeBlock({
  label,
  content,
  lang,
}: {
  label?: string;
  content: string;
  lang?: string;
}) {
  const { t } = useTranslation();
  const [copied, setCopied] = useState(false);
  const [shouldHighlight, setShouldHighlight] = useState(false);
  const blockRef = useRef<HTMLDivElement>(null);
  const resolvedLang =
    lang ||
    (label?.endsWith(".toml")
      ? "toml"
      : label?.endsWith(".json")
        ? "json"
        : "bash");
  const langTag = formatLangTag(resolvedLang);
  const lineCount = content ? content.replace(/\r\n/g, "\n").split("\n").length : 0;
  const highlightedHtml = useHighlightedHtml(
    shouldHighlight ? content : "",
    resolvedLang,
  );

  useEffect(() => {
    const el = blockRef.current;
    if (!el || shouldHighlight) return;
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          setShouldHighlight(true);
          observer.disconnect();
        }
      },
      { rootMargin: "360px 0px" },
    );
    observer.observe(el);
    return () => observer.disconnect();
  }, [shouldHighlight]);

  const handleCopy = async () => {
    await copyText(content);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1800);
  };

  return (
    <div ref={blockRef} className="code-panel relative">
      <div className="code-panel-header">
        <div className="docs-code-meta">
          {label ? (
            <span className="code-panel-label" title={label}>
              {label}
            </span>
          ) : null}
          <span className="docs-code-lang">{langTag}</span>
          {lineCount > 1 && <span className="docs-code-lines">{lineCount}L</span>}
        </div>
        <button
          type="button"
          onClick={() => void handleCopy()}
          data-copied={copied ? "true" : undefined}
          className={`code-panel-copy ${
            copied ? "bg-emerald-500/20 text-emerald-500" : ""
          }`}
          aria-label={copied ? t("common.copied") : t("common.copy")}
        >
          {copied ? (
            <>
              <Check className="size-3.5" />
              <span>{t("common.copied")}</span>
            </>
          ) : (
            <>
              <Copy className="size-3.5" />
              <span>{t("common.copy")}</span>
            </>
          )}
        </button>
      </div>
      {highlightedHtml ? (
        <div
          className={`code-panel-pre shiki-wrapper ${lang === "json" ? "text-[12.5px]" : "text-[13px]"}`}
          dangerouslySetInnerHTML={{ __html: highlightedHtml }}
        />
      ) : (
        <pre
          className={`code-panel-pre ${lang === "json" ? "text-[12.5px]" : "text-[13px]"}`}
        >
          <code>{content}</code>
        </pre>
      )}
    </div>
  );
});

export function MethodBadge({ method, sm }: { method: string; sm?: boolean }) {
  const upper = method.toUpperCase();
  const colors: Record<string, string> = {
    GET: "bg-emerald-500/12 text-emerald-700 dark:bg-emerald-500/15 dark:text-emerald-300 border-emerald-500/25 dark:border-emerald-400/25",
    POST: "bg-blue-500/12 text-blue-700 dark:bg-blue-500/15 dark:text-blue-300 border-blue-500/25 dark:border-blue-400/25",
    PATCH:
      "bg-violet-500/12 text-violet-700 dark:bg-violet-500/15 dark:text-violet-300 border-violet-500/25 dark:border-violet-400/25",
    PUT: "bg-amber-500/14 text-amber-700 dark:bg-amber-500/15 dark:text-amber-300 border-amber-500/30 dark:border-amber-400/25",
    DELETE:
      "bg-rose-500/12 text-rose-700 dark:bg-rose-500/15 dark:text-rose-300 border-rose-500/25 dark:border-rose-400/25",
    WS: "bg-sky-500/12 text-sky-700 dark:bg-sky-500/15 dark:text-sky-300 border-sky-500/25 dark:border-sky-400/25",
  };
  const size = sm
    ? "min-w-[46px] px-1.5 py-0.5 rounded-md text-[10px]"
    : "min-w-[56px] px-2.5 py-1 rounded-lg text-[11px]";
  return (
    <span
      className={`inline-flex shrink-0 items-center justify-center border font-mono font-bold tracking-wide ${size} ${colors[upper] || "bg-muted text-foreground border-border"}`}
    >
      {upper}
    </span>
  );
}

function TryItDialog({
  open,
  onClose,
  method,
  path,
  defaultBody,
  apiKey,
  baseUrl,
  allKeys,
}: {
  open: boolean;
  onClose: () => void;
  method: string;
  path: string;
  defaultBody: string;
  apiKey: string;
  baseUrl: string;
  allKeys: { name: string; key: string }[];
}) {
  const { t, i18n } = useTranslation();
  const zh = i18n.language.startsWith("zh");
  const [body, setBody] = useState(defaultBody);
  const [token, setToken] = useState(apiKey);
  const [showToken, setShowToken] = useState(false);
  const [response, setResponse] = useState("");
  const [copiedResp, setCopiedResp] = useState(false);
  const [status, setStatus] = useState<number | null>(null);
  const [loading, setLoading] = useState(false);
  const [duration, setDuration] = useState<number | null>(null);
  const abortRef = useRef<AbortController | null>(null);
  useEffect(() => () => abortRef.current?.abort(), []);

  useEffect(() => {
    if (open) {
      setBody(defaultBody);
      setToken(apiKey);
      setShowToken(false);
      setResponse("");
      setStatus(null);
      setDuration(null);
      setCopiedResp(false);
    }
  }, [open, defaultBody, apiKey]);

  const handleSend = async () => {
    if (loading) return;
    const controller = new AbortController();
    abortRef.current = controller;
    setLoading(true);
    setResponse("");
    setStatus(null);
    setDuration(null);
    const start = performance.now();
    try {
      const isAdmin = path.startsWith("/api/admin");
      const headers: Record<string, string> = {
        "Content-Type": "application/json",
      };
      if (isAdmin) {
        headers["X-Admin-Key"] = token;
      } else if (path.startsWith("/v1/messages")) {
        headers["x-api-key"] = token;
        headers["anthropic-version"] = "2023-06-01";
      } else if (path !== "/health") {
        headers["Authorization"] = `Bearer ${token}`;
      }

      const isGet = method === "GET";
      const url = baseUrl + path;
      const res = await fetch(url, {
        method,
        headers,
        signal: controller.signal,
        body: isGet ? undefined : body.trim() || undefined,
      });
      setStatus(res.status);
      setDuration(Math.round(performance.now() - start));
      const text = await res.text();
      try {
        setResponse(JSON.stringify(JSON.parse(text), null, 2));
      } catch {
        setResponse(text);
      }
    } catch (e) {
      setDuration(Math.round(performance.now() - start));
      setResponse(`Error: ${e instanceof Error ? e.message : String(e)}`);
    } finally {
      setLoading(false);
    }
  };

  const handleFormatJson = () => {
    try {
      setBody(JSON.stringify(JSON.parse(body), null, 2));
    } catch {
      // Keep invalid JSON untouched for the user to edit.
    }
  };

  const handleCopyResponse = async () => {
    if (!response) return;
    await copyText(response);
    setCopiedResp(true);
    window.setTimeout(() => setCopiedResp(false), 1600);
  };

  const statusColor =
    status === null
      ? ""
      : status < 300
        ? "text-emerald-600 dark:text-emerald-300"
        : status < 400
          ? "text-amber-600 dark:text-amber-300"
          : "text-rose-600 dark:text-rose-300";
  const statusBg =
    status === null
      ? ""
      : status < 300
        ? "bg-emerald-500/12 border-emerald-500/25"
        : status < 400
          ? "bg-amber-500/12 border-amber-500/25"
          : "bg-rose-500/12 border-rose-500/25";

  return (
    <Dialog
      open={open}
      onOpenChange={(v) => {
        if (!v) {
          abortRef.current?.abort();
          onClose();
        }
      }}
    >
      <DialogContent className="sm:max-w-4xl max-h-[90dvh] overflow-hidden flex flex-col gap-0 p-0">
        <DialogTitle className="sr-only">
          {t("apiRef.tryIt.button")} {path}
        </DialogTitle>
        <DialogDescription className="sr-only">
          {t("apiRef.tryIt.requestBody")} / {t("apiRef.tryIt.responseTitle")}
        </DialogDescription>
        <div className="flex flex-wrap items-center gap-3 pl-4 pr-12 py-3.5 border-b border-border bg-muted/30">
          <div className="flex min-w-0 items-center gap-2.5 flex-1 basis-56 px-3 py-1.5 rounded-xl border border-border bg-background">
            <MethodBadge method={method} />
            <code className="min-w-0 break-all text-xs font-mono text-foreground">
              {baseUrl}
              {path}
            </code>
          </div>
          <Button
            onClick={() => void handleSend()}
            disabled={loading}
            className="gap-2 bg-emerald-600 px-5 text-white shrink-0 hover:bg-emerald-600/90 dark:bg-emerald-500/90 dark:hover:bg-emerald-500"
          >
            {loading ? (
              <Loader2 className="size-4 animate-spin" />
            ) : (
              <Play className="size-4" />
            )}
            {loading ? t("apiRef.tryIt.sending") : t("apiRef.tryIt.send")}
          </Button>
        </div>

        <div className="grid md:grid-cols-2 flex-1 min-h-0 overflow-y-auto overscroll-contain">
          <div className="min-w-0 p-4 space-y-4 md:border-r border-b md:border-b-0 border-border">
            {path !== "/health" && (
              <div className="rounded-xl border border-border overflow-visible bg-card">
                <div className="px-4 py-2.5 bg-muted/30 border-b border-border flex items-center justify-between gap-2">
                  <span className="text-xs font-semibold uppercase tracking-wider text-muted-foreground">
                    {t("apiRef.tryIt.authTitle")}
                  </span>
                  <Badge
                    variant="destructive"
                    className="text-[10px] px-1.5 py-0"
                  >
                    {t("apiRef.tryIt.required")}
                  </Badge>
                </div>
                <div className="p-4 space-y-3">
                  <div className="flex items-center gap-2">
                    <span className="text-xs font-mono font-semibold text-foreground">
                      {path.startsWith("/v1/messages")
                        ? "x-api-key"
                        : path.startsWith("/api/admin")
                          ? "X-Admin-Key"
                          : "Authorization"}
                    </span>
                    <span className="code-inline text-[10.5px]">string</span>
                  </div>
                  <div className="relative flex items-center">
                    <input
                      type={showToken ? "text" : "password"}
                      autoComplete="off"
                      data-1p-ignore="true"
                      data-lpignore="true"
                      aria-label={t("apiRef.tryIt.keyPlaceholder")}
                      className="w-full min-w-0 h-9 pl-3 pr-11 rounded-lg border border-input bg-background text-sm font-mono focus:outline-none focus:ring-2 focus:ring-primary/25"
                      placeholder={t("apiRef.tryIt.keyPlaceholder")}
                      value={token}
                      onChange={(e) => setToken(e.target.value)}
                    />
                    <button
                      type="button"
                      onClick={() => setShowToken((v) => !v)}
                      aria-label={
                        showToken
                          ? zh
                            ? "隐藏密钥"
                            : "Hide key"
                          : zh
                            ? "显示密钥"
                            : "Show key"
                      }
                      className="absolute right-1.5 inline-flex size-7 items-center justify-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground"
                    >
                      {showToken ? (
                        <EyeOff className="size-3.5" />
                      ) : (
                        <Eye className="size-3.5" />
                      )}
                    </button>
                  </div>
                  {allKeys.length > 0 && (
                    <div className="space-y-1.5">
                      <span className="block text-xs text-muted-foreground">
                        {t("apiRef.tryIt.selectKey")}
                      </span>
                      <Select
                        value={token}
                        onValueChange={(v) => setToken(v)}
                        options={allKeys.map((k) => ({
                          label: `${k.name} — ${k.key.length > 20 ? k.key.slice(0, 8) + "..." + k.key.slice(-4) : k.key}`,
                          value: k.key,
                        }))}
                      />
                    </div>
                  )}
                </div>
              </div>
            )}

            {method !== "GET" && method !== "DELETE" && (
              <div className="rounded-xl border border-border overflow-hidden bg-card">
                <div className="px-4 py-2 bg-muted/30 border-b border-border flex items-center justify-between gap-2">
                  <span className="text-xs font-semibold uppercase tracking-wider text-muted-foreground">
                    {t("apiRef.tryIt.requestBody")}
                  </span>
                  <div className="flex items-center gap-1">
                    <button
                      type="button"
                      onClick={handleFormatJson}
                      className="inline-flex h-6 items-center gap-1 rounded-md px-2 text-[11px] font-medium text-muted-foreground hover:bg-muted hover:text-foreground"
                      title={zh ? "格式化 JSON" : "Format JSON"}
                    >
                      <Braces className="size-3" />
                      <span>{zh ? "格式化" : "Format"}</span>
                    </button>
                    {defaultBody && body !== defaultBody && (
                      <button
                        type="button"
                        onClick={() => setBody(defaultBody)}
                        className="inline-flex h-6 items-center gap-1 rounded-md px-2 text-[11px] font-medium text-muted-foreground hover:bg-muted hover:text-foreground"
                        title={zh ? "重置示例" : "Reset example"}
                      >
                        <RotateCcw className="size-3" />
                        <span>{zh ? "重置" : "Reset"}</span>
                      </button>
                    )}
                  </div>
                </div>
                <textarea
                  aria-label={t("apiRef.tryIt.requestBody")}
                  className="w-full min-w-0 h-56 resize-y border-0 bg-background p-4 text-[13px] leading-relaxed outline-none"
                  style={{ fontFamily: "var(--font-mono)" }}
                  value={body}
                  onChange={(e) => setBody(e.target.value)}
                  spellCheck={false}
                />
              </div>
            )}
          </div>

          <div className="min-w-0 p-4">
            <div className="rounded-xl border border-border overflow-hidden h-full flex flex-col bg-card">
              <div className="px-4 py-2 bg-muted/30 border-b border-border flex items-center justify-between gap-2 min-h-[37px]">
                <span className="text-xs font-semibold uppercase tracking-wider text-muted-foreground">
                  {t("apiRef.tryIt.responseTitle")}
                </span>
                <div className="flex items-center gap-2">
                  {status !== null && (
                    <span
                      className={`px-2 py-0.5 rounded-md border text-[11px] font-mono font-bold ${statusColor} ${statusBg}`}
                    >
                      {status}
                    </span>
                  )}
                  {duration !== null && (
                    <span className="text-[11px] font-mono tabular-nums text-muted-foreground">
                      {duration}ms
                    </span>
                  )}
                  {response && (
                    <button
                      type="button"
                      onClick={() => void handleCopyResponse()}
                      className="inline-flex h-6 items-center gap-1 rounded-md px-2 text-[11px] font-medium text-muted-foreground hover:bg-muted hover:text-foreground"
                    >
                      {copiedResp ? (
                        <>
                          <Check className="size-3 text-emerald-500" />
                          <span className="text-emerald-600 dark:text-emerald-400">
                            {t("common.copied")}
                          </span>
                        </>
                      ) : (
                        <>
                          <Copy className="size-3" />
                          <span>{t("common.copy")}</span>
                        </>
                      )}
                    </button>
                  )}
                </div>
              </div>
              <div className="flex-1 overflow-auto overscroll-contain">
                {response ? (
                  <pre
                    className="p-4 text-[12.5px] text-foreground leading-relaxed whitespace-pre-wrap break-all max-h-[480px]"
                    style={{ fontFamily: "var(--font-mono)" }}
                  >
                    <code>{response}</code>
                  </pre>
                ) : (
                  <div className="flex items-center justify-center h-full min-h-[220px] px-4 text-center text-sm text-muted-foreground">
                    {loading ? (
                      <div className="flex items-center gap-2">
                        <Loader2 className="size-4 animate-spin text-primary" />
                        <span>{t("apiRef.tryIt.sending")}</span>
                      </div>
                    ) : (
                      <span>{t("apiRef.tryIt.placeholder")}</span>
                    )}
                  </div>
                )}
              </div>
            </div>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}

export const EndpointDoc = memo(function EndpointDoc({
  endpoint,
  apiKey = "",
  baseUrl = "",
  allKeys = [],
  activeId,
  expandSignal,
}: {
  endpoint: EndpointSpec;
  apiKey?: string;
  baseUrl?: string;
  allKeys?: { name: string; key: string }[];
  activeId: string;
  expandSignal?: { expanded: boolean; version: number };
}) {
  const { t, i18n } = useTranslation();
  const zh = i18n.language.startsWith("zh");
  const { id, method, path, title, description, responses, parameters } =
    endpoint;
  const isTarget = activeId === id;
  const [expanded, setExpanded] = useState(isTarget);
  const [activeResponse, setActiveResponse] = useState(0);
  const [activeRequest, setActiveRequest] = useState(0);
  const [tryOpen, setTryOpen] = useState(false);
  const [copiedLink, setCopiedLink] = useState(false);

  useEffect(() => {
    if (isTarget) setExpanded(true);
  }, [isTarget]);

  useEffect(() => {
    if (expandSignal && expandSignal.version > 0) {
      setExpanded(expandSignal.expanded);
    }
  }, [expandSignal]);

  const requests = [
    {
      label: endpoint.transport === "websocket" ? "WebSocket" : "cURL",
      lang: "bash",
      content: endpoint.curl,
    },
    ...(endpoint.requestExamples || []),
  ];
  const supportsTryIt =
    !endpoint.transport &&
    !path.includes(":") &&
    path !== "/api/admin/accounts/import";
  const displayMethod = endpoint.transport === "websocket" ? "WS" : method;
  const response = responses[activeResponse] || responses[0];

  const handleCopyAnchor = async () => {
    const url = `${window.location.origin}${window.location.pathname}#${id}`;
    await copyText(url);
    setCopiedLink(true);
    window.setTimeout(() => setCopiedLink(false), 1500);
  };

  return (
    <article
      id={id}
      tabIndex={-1}
      className="docs-endpoint"
      data-expanded={expanded ? "true" : "false"}
      data-active={isTarget ? "true" : undefined}
    >
      <div className="docs-endpoint-heading">
        <h4 className="min-w-0 flex-1">
          <button
            type="button"
            className="docs-endpoint-trigger w-full"
            onClick={() => setExpanded((current) => !current)}
            aria-expanded={expanded}
            aria-controls={`${id}-body`}
          >
            <span className="docs-chevron-well" aria-hidden="true">
              <ChevronRight className="docs-chevron-icon size-3.5" />
            </span>
            <MethodBadge method={displayMethod} sm />
            <span className="docs-endpoint-summary">
              <span className="docs-endpoint-title-row">
                <span className="docs-endpoint-path">{path}</span>
                <span className="docs-endpoint-name">{title}</span>
              </span>
              {!expanded && (
                <span className="docs-endpoint-desc-preview">{description}</span>
              )}
            </span>
          </button>
        </h4>
        <div className="docs-endpoint-actions">
          {supportsTryIt && expanded && (
            <Button
              size="sm"
              variant="outline"
              onClick={() => setTryOpen(true)}
              className="h-8 gap-1.5 px-2.5 text-xs border-emerald-500/30 text-emerald-700 hover:bg-emerald-500/10 hover:text-emerald-700 dark:text-emerald-300 dark:hover:text-emerald-200"
            >
              <Play className="size-3" />
              {t("apiRef.tryIt.button")}
            </Button>
          )}
          <a
            href={`#${id}`}
            onClick={() => void handleCopyAnchor()}
            aria-label={`${zh ? "复制章节链接" : "Copy section link"}: ${title}`}
            title={
              copiedLink
                ? zh
                  ? "已复制链接"
                  : "Link copied"
                : zh
                  ? "章节链接"
                  : "Section link"
            }
            className="docs-anchor-btn"
          >
            {copiedLink ? (
              <Check className="size-3.5 text-emerald-500" />
            ) : (
              <LinkIcon className="size-3.5" />
            )}
          </a>
        </div>
      </div>
      {expanded && (
        <div id={`${id}-body`} className="docs-endpoint-body">
          <p className="docs-endpoint-description">{description}</p>
          {!!parameters?.length && (
            <>
              <h5 className="docs-endpoint-subtitle">
                <span>{zh ? "请求参数" : "Request parameters"}</span>
                <span className="docs-group-count">{parameters.length}</span>
              </h5>
              <div
                className="docs-table-wrap"
                tabIndex={0}
                role="region"
                aria-label={`${title} ${zh ? "请求参数" : "Request parameters"}`}
              >
                <table>
                  <thead>
                    <tr>
                      <th scope="col">
                        {zh ? "参数 / 类型" : "Parameter / type"}
                      </th>
                      <th scope="col">{zh ? "说明" : "Description"}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {parameters.map((p) => (
                      <tr key={p.name}>
                        <td>
                          <code className="docs-param-name">{p.name}</code>
                          <div className="docs-param-meta">
                            <span className="docs-param-type">{p.type}</span>
                            {p.required ? (
                              <span className="docs-param-req">
                                {zh ? "必填" : "required"}
                              </span>
                            ) : (
                              <span className="docs-param-opt">
                                {zh ? "可选" : "optional"}
                              </span>
                            )}
                          </div>
                        </td>
                        <td>
                          <div>{p.description}</div>
                          {p.defaultValue && (
                            <div className="docs-param-default">
                              {zh ? "默认" : "Default"}:{" "}
                              <code>{p.defaultValue}</code>
                            </div>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </>
          )}
          <div className="flex flex-wrap items-center justify-between gap-3 mt-5 mb-2.5">
            <h5 className="docs-endpoint-subtitle !m-0">
              {zh ? "请求示例" : "Request example"}
            </h5>
            {supportsTryIt && (
              <Button
                size="sm"
                variant="outline"
                onClick={() => setTryOpen(true)}
                className="h-7 gap-1.5 px-2.5 text-xs"
              >
                <Play className="size-3" />
                {t("apiRef.tryIt.button")}
              </Button>
            )}
          </div>
          {requests.length > 1 && (
            <div
              className="docs-example-tabs"
              role="tablist"
              aria-label={zh ? "请求示例" : "Request examples"}
            >
              {requests.map((request, i) => (
                <button
                  type="button"
                  role="tab"
                  key={request.label}
                  aria-selected={i === activeRequest}
                  onClick={() => setActiveRequest(i)}
                >
                  {request.label}
                </button>
              ))}
            </div>
          )}
          <CodeBlock {...(requests[activeRequest] || requests[0])} />
          <h5 className="docs-endpoint-subtitle">
            {zh ? "响应示例" : "Response examples"}
          </h5>
          <div
            className="docs-example-tabs"
            role="tablist"
            aria-label={zh ? "响应示例" : "Response examples"}
          >
            {responses.map((r, i) => (
              <button
                type="button"
                role="tab"
                key={`${r.code}-${i}`}
                aria-selected={i === activeResponse}
                onClick={() => setActiveResponse(i)}
              >
                <span
                  className="docs-status-dot"
                  data-group={statusGroup(r.code)}
                  aria-hidden="true"
                />
                <span className="font-mono font-semibold">{r.code}</span>
                {r.label ? <span>· {r.label}</span> : null}
              </button>
            ))}
          </div>
          {response && (
            <CodeBlock
              label={`${response.code}${response.label ? ` · ${response.label}` : ""}`}
              content={response.body}
              lang={response.lang || "json"}
            />
          )}
        </div>
      )}
      {tryOpen && (
        <TryItDialog
          open={tryOpen}
          onClose={() => setTryOpen(false)}
          method={method}
          path={path}
          defaultBody={endpoint.defaultBody || ""}
          apiKey={apiKey}
          baseUrl={baseUrl}
          allKeys={allKeys}
        />
      )}
    </article>
  );
});
