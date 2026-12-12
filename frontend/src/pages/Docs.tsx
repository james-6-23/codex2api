import { useEffect, useMemo, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Dialog, DialogContent, DialogTitle } from "@/components/ui/dialog";
import { DocsSearch, GuideArticle } from "./docs/DocsChrome";
import { buildGuides, type DocsSection } from "./docs/docsGuides";
import { resolveDocsTarget, type DocEntry } from "./docs/docsNavigation";
import "./docs/docs.css";
import {
  Copy,
  Check,
  ExternalLink,
  Sparkles,
  Terminal,
  Wand2,
  Server,
  BookOpen,
  LifeBuoy,
  List,
  Info,
  ChevronRight,
  ChevronsUpDown,
  ArrowUpRight,
  RotateCcw,
  CheckCircle2,
  SlidersHorizontal,
} from "lucide-react";
import { api, getAdminKey } from "../api";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Select } from "@/components/ui/select";
import { useToast } from "../hooks/useToast";
import { CodeBlock, EndpointDoc, MethodBadge } from "./docs/EndpointDoc";
import DocsTOC, { type DocsTOCItem } from "./docs/DocsTOC";
import { buildQuickTools, type DocsLocale } from "./docs/quickStartTools";
import {
  buildAdminSpecs,
  buildDocsMarkdown,
  buildEndpointSpecs,
} from "./docs/docsContent";
import { isAstra63, astraFixedEfforts } from "../lib/astra";
import { DEFAULT_CLAUDE_MODEL_MAP } from "../lib/modelMapping";
import { getLobeIconFileUrl } from "../components/ModelLogo";
import type { ModelsResponse, SystemSettings } from "../types";

const FALLBACK_MODELS = [
  "gpt-5.5",
  "gpt-5.6-sol",
  "gpt-5.6-luna",
  "gpt-6-astra",
  "gpt-6.3-astra",
  "claude-sonnet-4-5",
];
const DEFAULT_QUICK_START_MODEL = "gpt-5.5";
type CCSwitchApp = "claude" | "codex" | "gemini";
type QuickToolTab = "codex-cli" | "claude-code" | "cc-switch" | "cherry-studio";
type QuickServiceTier = "default" | "fast" | "ultrafast";
type QuickReasoningEffort =
  | "none"
  | "minimal"
  | "low"
  | "medium"
  | "high"
  | "xhigh"
  | "max"
  | "ultra";

const CC_SWITCH_LOGO = "https://ccswitch.io/assets/cc-switch-logo-BPrI77SG.png";
// Bundled from npm `@lobehub/icons-static-svg`.
const CLIENT_ICON_SRC: Record<QuickToolTab, string> = {
  "codex-cli": getLobeIconFileUrl("codex-color.svg") ?? "",
  "claude-code": getLobeIconFileUrl("claudecode-color.svg") ?? "",
  "cc-switch": CC_SWITCH_LOGO,
  "cherry-studio": getLobeIconFileUrl("cherrystudio-color.svg") ?? "",
};

const QUICK_CLIENT_TABS: readonly {
  value: QuickToolTab;
  label: string;
  tag: string;
}[] = [
  { value: "codex-cli", label: "Codex CLI", tag: "CLI" },
  { value: "claude-code", label: "Claude Code", tag: "CLI" },
  { value: "cc-switch", label: "CC Switch", tag: "Desktop" },
  { value: "cherry-studio", label: "Cherry Studio", tag: "Desktop" },
];

const CC_SWITCH_APPS: Record<
  CCSwitchApp,
  {
    label: string;
    suffix: string;
    endpoint: (baseUrl: string) => string;
    fields: { key: string }[];
  }
> = {
  claude: {
    label: "Claude Code",
    suffix: "Claude",
    endpoint: (baseUrl) => baseUrl,
    fields: [
      { key: "model" },
      { key: "haikuModel" },
      { key: "sonnetModel" },
      { key: "opusModel" },
    ],
  },
  codex: {
    label: "Codex CLI",
    suffix: "Codex",
    endpoint: (baseUrl) => `${baseUrl}/v1`,
    fields: [{ key: "model" }],
  },
  gemini: {
    label: "Gemini CLI",
    suffix: "Gemini",
    endpoint: (baseUrl) => baseUrl,
    fields: [{ key: "model" }],
  },
};

function AppleLogo({ className }: { className?: string }) {
  return (
    <svg
      viewBox="0 0 24 24"
      fill="currentColor"
      fillRule="evenodd"
      className={className}
      aria-hidden="true"
    >
      <path d="M11.932 6.908c.95 0 2.727-1.291 4.595-1.1.782.032 2.976.316 4.388 2.38-.113.069-2.622 1.528-2.593 4.565.034 3.617 3.166 4.828 3.221 4.85-.029.086-.506 1.723-1.658 3.416-1.002 1.463-2.039 2.919-3.675 2.95-1.606.03-2.125-.955-3.96-.955s-2.409.923-3.931.984c-1.581.06-2.78-1.58-3.79-3.037-2.065-2.98-3.64-8.422-1.527-12.087 1.051-1.824 2.93-2.98 4.969-3.009 1.549-.032 3.011 1.043 3.96 1.043zM16.552 0c.153 1.407-.411 2.817-1.251 3.833-.837 1.013-2.214 1.804-3.555 1.7-.185-1.378.495-2.814 1.27-3.712C13.883.805 15.346.05 16.553 0z" />
    </svg>
  );
}

function WindowsLogo({ className }: { className?: string }) {
  return (
    <svg
      viewBox="0 0 24 24"
      fill="currentColor"
      className={className}
      aria-hidden="true"
    >
      <rect x="2" y="2" width="9.35" height="9.35" rx="1" />
      <rect x="12.65" y="2" width="9.35" height="9.35" rx="1" />
      <rect x="2" y="12.65" width="9.35" height="9.35" rx="1" />
      <rect x="12.65" y="12.65" width="9.35" height="9.35" rx="1" />
    </svg>
  );
}

function SegmentedTabs<T extends string>({
  tabs,
  active,
  onChange,
  label,
}: {
  tabs: { value: T; label: string; hint?: string; icon?: ReactNode }[];
  active: T;
  onChange: (value: T) => void;
  label: string;
}) {
  return (
    <div className="docs-segmented" role="tablist" aria-label={label}>
      {tabs.map((tab) => {
        const selected = active === tab.value;
        return (
          <button
            key={tab.value}
            type="button"
            role="tab"
            aria-selected={selected}
            onClick={() => onChange(tab.value)}
            title={tab.hint}
          >
            {tab.icon ? (
              <span className="docs-segmented-icon" aria-hidden="true">
                {tab.icon}
              </span>
            ) : null}
            <span>{tab.label}</span>
          </button>
        );
      })}
    </div>
  );
}

function OsTabs({
  active,
  onChange,
}: {
  active: "unix" | "windows";
  onChange: (v: "unix" | "windows") => void;
}) {
  return (
    <div className="docs-subbar">
      <SegmentedTabs
        label="Operating system"
        active={active}
        onChange={onChange}
        tabs={[
          {
            value: "unix",
            label: "macOS / Linux",
            icon: <AppleLogo className="size-3.5 -translate-y-[0.5px]" />,
          },
          {
            value: "windows",
            label: "Windows",
            icon: (
              <WindowsLogo className="size-[13px] text-[#0078D4] dark:text-[#38AEFF]" />
            ),
          },
        ]}
      />
    </div>
  );
}

function DocsCallout({ children }: { children: ReactNode }) {
  return (
    <div className="docs-callout" role="note">
      <span className="docs-callout-icon" aria-hidden="true">
        <Info className="size-3.5" />
      </span>
      <div className="docs-callout-body">{children}</div>
    </div>
  );
}

function FieldBox({ label, children }: { label: string; children: ReactNode }) {
  return (
    <label className="block min-w-0">
      <span className="docs-field-label">{label}</span>
      {children}
    </label>
  );
}

async function copyToClipboard(text: string) {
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

function ClientIcon({ id, size = 18 }: { id: QuickToolTab; size?: number }) {
  return (
    <img
      src={CLIENT_ICON_SRC[id]}
      alt=""
      width={size}
      height={size}
      className="rounded-[4px] object-contain"
      loading="lazy"
      decoding="async"
    />
  );
}

function ImportPreviewCard({
  title,
  description,
  icon,
  link,
  disabled,
  onLaunch,
  onCopied,
}: {
  title: string;
  description: string;
  icon: ReactNode;
  link: string;
  disabled?: boolean;
  onLaunch: () => void;
  onCopied: () => void;
}) {
  const { t } = useTranslation();
  const [expanded, setExpanded] = useState(false);
  const [copied, setCopied] = useState(false);

  const handleCopy = async () => {
    await copyToClipboard(link);
    setCopied(true);
    onCopied();
    window.setTimeout(() => setCopied(false), 1200);
  };

  return (
    <div className="docs-import-card">
      <div className="docs-import-head">
        <div className="docs-import-identity">
          <span className="docs-import-icon">{icon}</span>
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2">
              <h4 className="text-[14px] font-semibold text-foreground">
                {title}
              </h4>
              <Badge
                variant="outline"
                className="h-5 px-1.5 font-mono text-[10px] font-semibold"
              >
                {t("docs.quickStart.deeplinkBadge")}
              </Badge>
            </div>
            <p className="mt-1 text-[12.5px] leading-relaxed text-muted-foreground">
              {description}
            </p>
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-2">
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => void handleCopy()}
            className="h-8 gap-1.5"
          >
            {copied ? (
              <Check className="size-3.5 text-emerald-500" />
            ) : (
              <Copy className="size-3.5" />
            )}
            {copied
              ? t("docs.quickStart.copied")
              : t("docs.quickStart.copyLink")}
          </Button>
          <Button
            type="button"
            size="sm"
            disabled={disabled}
            onClick={onLaunch}
            className="h-8 gap-1.5"
          >
            <ExternalLink className="size-3.5" />
            {t("docs.quickStart.openClient")}
          </Button>
        </div>
      </div>
      <button
        type="button"
        aria-expanded={expanded}
        onClick={() => setExpanded((current) => !current)}
        className="docs-import-toggle"
      >
        <ChevronRight
          className={`size-3.5 transition-transform duration-200 ${expanded ? "rotate-90" : ""}`}
        />
        <span>
          {expanded
            ? t("docs.quickStart.collapseFullLink")
            : t("docs.quickStart.viewFullLink")}
        </span>
      </button>
      {expanded && (
        <div className="docs-import-link-box">
          <code className="block max-h-28 overflow-auto break-all font-mono text-[12px] leading-relaxed text-foreground">
            {link}
          </code>
        </div>
      )}
    </div>
  );
}

function ToolTabButton({
  selected,
  id,
  label,
  tag,
  onClick,
}: {
  selected: boolean;
  id: QuickToolTab;
  label: string;
  tag: string;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      role="tab"
      aria-selected={selected}
      onClick={onClick}
      className="docs-client-tab"
    >
      <span className="docs-client-tab-icon">
        <ClientIcon id={id} size={18} />
      </span>
      <span className="docs-client-tab-meta">
        <span className="docs-client-tab-name">{label}</span>
        <span className="docs-client-tab-tag">{tag}</span>
      </span>
      {selected && (
        <span className="docs-client-tab-indicator" aria-hidden="true" />
      )}
    </button>
  );
}

function buildCCSwitchImportUrl({
  app,
  name,
  endpoint,
  apiKey,
  models,
  homepage,
  serviceTier,
  reasoningEffort,
}: {
  app: CCSwitchApp;
  name: string;
  endpoint: string;
  apiKey: string;
  models: Record<string, string>;
  homepage: string;
  serviceTier?: QuickServiceTier;
  reasoningEffort?: QuickReasoningEffort;
}) {
  const params = new URLSearchParams();
  params.set("resource", "provider");
  params.set("app", app);
  params.set("name", name);
  params.set("endpoint", endpoint);
  params.set("apiKey", apiKey);
  Object.entries(models).forEach(([key, value]) => {
    if (value) params.set(key, value);
  });
  if (app === "codex" && serviceTier && serviceTier !== "default") {
    params.set("service_tier", serviceTier);
  }
  if (app === "codex" && reasoningEffort) {
    params.set("model_reasoning_effort", reasoningEffort);
  }
  params.set("homepage", homepage);
  params.set("enabled", "true");
  return `ccswitch://v1/import?${params.toString()}`;
}

function parseModelMapping(
  settings?: SystemSettings | null,
): Record<string, string> {
  if (!settings?.model_mapping) return {};
  try {
    const parsed = JSON.parse(settings.model_mapping);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed))
      return {};
    const entries = Object.entries(parsed).filter(
      ([, value]) => typeof value === "string",
    ) as [string, string][];
    return entries.length > 0 ? Object.fromEntries(entries) : {};
  } catch {
    return {};
  }
}

function slugProviderId(name: string) {
  const slug = name
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");
  return slug || "codexproxy";
}

function modelIncludes(models: string[], model?: string) {
  return Boolean(model && models.includes(model));
}

function preferredMappedClaudeModel(
  mappedClaudeModels: string[],
  keyword: string,
  fallback: string,
) {
  return (
    mappedClaudeModels.find((model) => model.toLowerCase().includes(keyword)) ??
    fallback
  );
}

function encodeBase64(text: string): string {
  return btoa(unescape(encodeURIComponent(text)));
}

export default function Docs() {
  const { t, i18n } = useTranslation();
  const baseUrl = useMemo(() => window.location.origin, []);
  const adminSeed = useMemo(() => getAdminKey(), []);
  const docsLocale = useMemo<DocsLocale>(
    () => ((i18n.language || "zh").startsWith("zh") ? "zh" : "en"),
    [i18n.language],
  );
  const [quickBaseUrl, setQuickBaseUrl] = useState(baseUrl);
  const [copiedBaseUrl, setCopiedBaseUrl] = useState(false);
  const [codexOs, setCodexOs] = useState<"unix" | "windows">("unix");
  const [claudeOs, setClaudeOs] = useState<"unix" | "windows">("unix");
  const [firstKey, setFirstKey] = useState("");
  const [allKeys, setAllKeys] = useState<{ name: string; key: string }[]>([]);
  const [copyingMd, setCopyingMd] = useState(false);
  const { showToast } = useToast();
  const [selectedKey, setSelectedKey] = useState("");
  const [activeToolTab, setActiveToolTab] = useState<QuickToolTab>("codex-cli");
  const [quickStartModel, setQuickStartModel] = useState(
    DEFAULT_QUICK_START_MODEL,
  );
  const [selectedServiceTier, setQuickServiceTier] =
    useState<QuickServiceTier>("default");
  const [selectedEffort, setQuickReasoningEffort] =
    useState<QuickReasoningEffort>("xhigh");
  const [settings, setSettings] = useState<SystemSettings | null>(null);
  const [ccSwitchApp, setCcSwitchApp] = useState<CCSwitchApp>("codex");
  const [ccSwitchName, setCcSwitchName] = useState("");
  const [ccSwitchNameEdited, setCcSwitchNameEdited] = useState(false);
  const [ccSwitchModels, setCcSwitchModels] = useState<Record<string, string>>({
    model: DEFAULT_QUICK_START_MODEL,
  });
  const quickModel = activeToolTab === "cc-switch" && ccSwitchApp === "codex"
    ? ccSwitchModels.model || quickStartModel
    : quickStartModel;
  const astra = isAstra63(quickModel);
  const quickServiceTier = astra && selectedServiceTier === "ultrafast"
    ? "default"
    : selectedServiceTier;
  const quickReasoningEffort = astra && !astraFixedEfforts.includes(selectedEffort)
    ? "xhigh"
    : selectedEffort;
  const [cherryProviderId, setCherryProviderId] = useState("");
  const [cherryProviderEdited, setCherryProviderEdited] = useState(false);
  const [activeCurl, setActiveCurl] = useState<
    "responses" | "chat" | "messages"
  >("responses");
  const [curlModel, setCurlModel] = useState(DEFAULT_QUICK_START_MODEL);
  const [models, setModels] = useState(FALLBACK_MODELS);
  const [claudeModels, setClaudeModels] = useState<string[]>([]);
  const [expandSignal, setExpandSignal] = useState<{
    section: string;
    expanded: boolean;
    version: number;
  }>({ section: "", expanded: false, version: 0 });

  useEffect(() => {
    api
      .getAPIKeys({ view: "lite" })
      .then((res) => {
        const keys = (res.keys ?? []).map((k) => ({
          name: k.name,
          key: k.raw_key || k.key,
        }));
        setAllKeys(keys);
        if (keys.length > 0) {
          setFirstKey(keys[0].key);
          setSelectedKey(keys[0].key);
        }
      })
      .catch(() => {});
  }, []);

  useEffect(() => {
    Promise.all([
      api.getModels().catch(
        (): ModelsResponse => ({
          models: [],
          items: [],
          claude_models: [],
          source_url: "",
        }),
      ),
      api.getSettings().catch(() => null),
    ])
      .then(([res, nextSettings]) => {
        setSettings(nextSettings);
        const next = [
          ...(res.models ?? []),
          ...(res.items ?? []).map((item) => item.id),
        ].filter(
          (model): model is string =>
            Boolean(model) && !model.toLowerCase().startsWith("claude-"),
        );
        const unique = Array.from(new Set(next));
        setClaudeModels(
          Array.from(
            new Set(
              (res.claude_models ?? []).filter(
                (model: string): model is string => Boolean(model),
              ),
            ),
          ),
        );
        if (unique.length === 0) return;
        setModels(unique);
        const configuredModel = nextSettings?.test_model;
        const preferred =
          configuredModel && unique.includes(configuredModel)
            ? configuredModel
            : unique.includes(DEFAULT_QUICK_START_MODEL)
              ? DEFAULT_QUICK_START_MODEL
              : unique[0];
        setQuickStartModel((current) =>
          unique.includes(current) ? current : preferred,
        );
        setCurlModel((current) =>
          unique.includes(current) ? current : preferred,
        );
        setCcSwitchModels((current) => ({
          ...current,
          model: unique.includes(current.model) ? current.model : preferred,
        }));
      })
      .catch(() => {});
  }, []);

  const modelMapping = useMemo(() => {
    const configured = parseModelMapping(settings);
    return Object.keys(configured).length > 0
      ? configured
      : DEFAULT_CLAUDE_MODEL_MAP;
  }, [settings]);
  const mappedClaudeModels = useMemo(
    () => Object.keys(modelMapping),
    [modelMapping],
  );
  const modelOptions = useMemo(
    () => models.map((model) => ({ label: model, value: model })),
    [models],
  );
  const claudeModelOptions = useMemo(() => {
    const catalogModels = [
      ...claudeModels,
      ...models.filter((model) => model.startsWith("claude-")),
    ];
    const merged = Array.from(
      new Set([
        ...(catalogModels.length > 0 ? catalogModels : ["claude-sonnet-4-5"]),
        ...mappedClaudeModels,
      ]),
    );
    return merged.map((model) => ({ label: model, value: model }));
  }, [claudeModels, mappedClaudeModels, models]);
  const curlModelOptions =
    activeCurl === "messages" ? claudeModelOptions : modelOptions;
  useEffect(() => {
    if (curlModelOptions.some((option) => option.value === curlModel)) return;
    if (curlModelOptions[0]) setCurlModel(curlModelOptions[0].value);
  }, [curlModel, curlModelOptions]);
  const ccSwitchModelOptions =
    ccSwitchApp === "claude" ? claudeModelOptions : modelOptions;
  const quickTools = useMemo(() => buildQuickTools(docsLocale), [docsLocale]);
  const ccSwitchConfig = CC_SWITCH_APPS[ccSwitchApp];
  const siteName = settings?.site_name?.trim() || "CodexProxy";
  const defaultCcSwitchName = `${siteName} ${ccSwitchConfig.suffix}`;
  const defaultCherryProviderId = slugProviderId(siteName);
  const showQuickCodexOptions =
    activeToolTab === "codex-cli" ||
    (activeToolTab === "cc-switch" && ccSwitchApp === "codex");

  useEffect(() => {
    if (!ccSwitchNameEdited) setCcSwitchName(defaultCcSwitchName);
  }, [ccSwitchNameEdited, defaultCcSwitchName]);

  useEffect(() => {
    if (!cherryProviderEdited) setCherryProviderId(defaultCherryProviderId);
  }, [cherryProviderEdited, defaultCherryProviderId]);

  useEffect(() => {
    const config = CC_SWITCH_APPS[ccSwitchApp];
    if (!ccSwitchNameEdited) setCcSwitchName(`${siteName} ${config.suffix}`);
    setCcSwitchModels((current) => {
      const preferredClaude = preferredMappedClaudeModel(
        mappedClaudeModels,
        "sonnet",
        "claude-sonnet-4-5",
      );
      const preferredCodex = models.includes(quickStartModel)
        ? quickStartModel
        : (models[0] ?? FALLBACK_MODELS[0]);
      const next: Record<string, string> = {};
      config.fields.forEach((field) => {
        if (ccSwitchApp === "claude") {
          if (field.key === "haikuModel")
            next[field.key] = modelIncludes(
              mappedClaudeModels,
              current[field.key],
            )
              ? current[field.key]
              : preferredMappedClaudeModel(
                  mappedClaudeModels,
                  "haiku",
                  preferredClaude,
                );
          else if (field.key === "opusModel")
            next[field.key] = modelIncludes(
              mappedClaudeModels,
              current[field.key],
            )
              ? current[field.key]
              : preferredMappedClaudeModel(
                  mappedClaudeModels,
                  "opus",
                  preferredClaude,
                );
          else if (field.key === "sonnetModel")
            next[field.key] = modelIncludes(
              mappedClaudeModels,
              current[field.key],
            )
              ? current[field.key]
              : preferredMappedClaudeModel(
                  mappedClaudeModels,
                  "sonnet",
                  preferredClaude,
                );
          else
            next[field.key] = modelIncludes(
              mappedClaudeModels,
              current[field.key],
            )
              ? current[field.key]
              : preferredClaude;
          return;
        }
        next[field.key] = modelIncludes(models, current[field.key])
          ? current[field.key]
          : preferredCodex;
      });
      return next;
    });
  }, [
    ccSwitchApp,
    ccSwitchNameEdited,
    mappedClaudeModels,
    models,
    quickStartModel,
    siteName,
  ]);

  const modelEndpoints = useMemo(
    () => buildEndpointSpecs(quickBaseUrl, docsLocale),
    [quickBaseUrl, docsLocale],
  );
  const adminEndpoints = useMemo(
    () => buildAdminSpecs(quickBaseUrl, docsLocale),
    [quickBaseUrl, docsLocale],
  );

  const copy = useMemo(
    () => (zh: string, en: string) => (docsLocale === "zh" ? zh : en),
    [docsLocale],
  );
  const guides = useMemo(
    () => buildGuides(quickBaseUrl, docsLocale),
    [quickBaseUrl, docsLocale],
  );
  const sections = useMemo(
    () => [
      {
        id: "quick-start" as DocsSection,
        label: copy("快速接入", "Quick start"),
        summary: copy(
          "选好客户端，生成配置，完成第一次请求。",
          "Choose a client, generate its configuration and make your first request.",
        ),
        icon: <Sparkles className="size-4" />,
        count: 0,
      },
      {
        id: "development" as DocsSection,
        label: copy("开发指南", "Development"),
        summary: copy(
          "从地址与认证到 SDK、流式响应和工具调用。",
          "URLs, authentication, SDKs, streaming and tool calls.",
        ),
        icon: <Terminal className="size-4" />,
        count: guides.filter((g) => g.section === "development").length,
      },
      {
        id: "model-api" as DocsSection,
        label: copy("接口参考", "API reference"),
        summary: copy(
          "按需展开文本、图片、视频与进阶接口，查看参数和示例。",
          "Expand text, image, video and advanced endpoints for parameters and examples.",
        ),
        icon: <Wand2 className="size-4" />,
        count: modelEndpoints.length,
      },
      {
        id: "troubleshooting" as DocsSection,
        label: copy("故障排查", "Troubleshooting"),
        summary: copy(
          "根据错误码找到原因，明确下一步操作。",
          "Find the cause by error code and choose the next action.",
        ),
        icon: <LifeBuoy className="size-4" />,
        count: guides.filter((g) => g.section === "troubleshooting").length,
      },
      {
        id: "admin-api" as DocsSection,
        label: copy("管理与进阶", "Administration"),
        summary: copy(
          "理解密钥范围、额度、凭据与模型映射，查阅常用管理接口。",
          "Key scopes, budgets, credentials, model mappings and common admin endpoints.",
        ),
        icon: <Server className="size-4" />,
        count:
          guides.filter((g) => g.section === "admin-api").length +
          adminEndpoints.length,
      },
    ],
    [copy, guides, modelEndpoints.length, adminEndpoints.length],
  );

  const sectionLabels = useMemo(
    () => Object.fromEntries(sections.map((s) => [s.id, s.label])),
    [sections],
  );

  const entries = useMemo<DocEntry[]>(
    () => [
      ...sections.map((s) => ({
        id: s.id,
        section: s.id,
        title: s.label,
        summary: s.summary,
      })),
      {
        id: "qs-tools",
        section: "quick-start",
        title: copy("客户端配置", "Client configuration"),
        summary: "Codex CLI · Claude Code · CC Switch · Cherry Studio",
      },
      {
        id: "qs-curl",
        section: "quick-start",
        title: copy("cURL 验证", "cURL verification"),
        summary: copy(
          "发送第一个请求并验证响应",
          "Send your first request and verify its response",
        ),
      },
      ...guides.map((g) => ({
        id: g.id,
        section: g.section,
        title: g.title,
        summary: [
          g.summary,
          ...(g.paragraphs || []),
          ...(g.table?.rows.map((r) => r.join(" ")) || []),
        ].join(" "),
      })),
      ...modelEndpoints.map((e) => ({
        id: e.id,
        section: "model-api",
        title: `${e.title} · ${e.path}`,
        summary: [
          e.description,
          ...(e.parameters || []).map((p) => `${p.name} ${p.description}`),
        ].join(" "),
        method: e.transport === "websocket" ? "WS" : e.method,
      })),
      ...adminEndpoints.map((e) => ({
        id: e.id,
        section: "admin-api",
        title: `${e.title} · ${e.path}`,
        summary: e.description,
        method: e.method,
      })),
    ],
    [sections, guides, modelEndpoints, adminEndpoints, copy],
  );
  const [hash, setHash] = useState(() => window.location.hash);
  const [navigationRevision, setNavigationRevision] = useState(0);
  const [mobileToc, setMobileToc] = useState(false);
  useEffect(() => {
    const navigate = () => {
      setHash(window.location.hash);
      setNavigationRevision((n) => n + 1);
      setMobileToc(false);
    };
    window.addEventListener("hashchange", navigate);
    return () => window.removeEventListener("hashchange", navigate);
  }, []);
  const target = useMemo(
    () => resolveDocsTarget(hash, entries),
    [hash, entries],
  );
  const activeSection = target.section as DocsSection;
  const section = sections.find((s) => s.id === activeSection) || sections[0];
  useEffect(() => {
    if (target.client) setActiveToolTab(target.client as QuickToolTab);
    if (!hash) return;
    const frame = requestAnimationFrame(() =>
      document.getElementById(target.id)?.scrollIntoView({ block: "start" }),
    );
    return () => cancelAnimationFrame(frame);
  }, [target.id, target.client, hash, navigationRevision]);

  const activeExpandSignal = useMemo(
    () =>
      expandSignal.section === activeSection
        ? { expanded: expandSignal.expanded, version: expandSignal.version }
        : undefined,
    [expandSignal, activeSection],
  );
  const isSectionExpandedAll = Boolean(
    expandSignal.section === activeSection &&
      expandSignal.version > 0 &&
      expandSignal.expanded,
  );
  const handleToggleAllSection = () => {
    setExpandSignal((prev) => ({
      section: activeSection,
      expanded: !(prev.section === activeSection && prev.version > 0 && prev.expanded),
      version: prev.version + 1,
    }));
  };

  const sectionGuides = useMemo(
    () => guides.filter((g) => g.section === activeSection),
    [guides, activeSection],
  );

  const tocItems = useMemo<DocsTOCItem[]>(() => {
    if (activeSection === "model-api") {
      const mediaGuides = guides.filter((g) => g.section === "model-api");
      const categoryGroups = (
        [
          {
            key: "text",
            label: copy("文本与基础接口", "Text & essentials"),
          },
          {
            key: "media",
            label: copy("图片与视频", "Images & video"),
          },
          {
            key: "advanced",
            label: copy("进阶与兼容接口", "Advanced & compatibility"),
          },
        ] as const
      ).map((group) => ({
        id: `toc-group-${group.key}`,
        label: group.label,
        isGroup: true,
        children: modelEndpoints
          .filter((e) => e.category === group.key)
          .map((e) => ({
            id: e.id,
            label: e.title,
            method: e.transport === "websocket" ? "WS" : e.method,
          })),
      }));
      return [
        {
          id: section.id,
          label: section.label,
          children: mediaGuides.map((g) => ({ id: g.id, label: g.title })),
        },
        ...categoryGroups,
      ];
    }

    if (activeSection === "admin-api") {
      const adminGuides = guides.filter((g) => g.section === "admin-api");
      return [
        {
          id: section.id,
          label: section.label,
          children: adminGuides.map((g) => ({ id: g.id, label: g.title })),
        },
        {
          id: "toc-group-admin-endpoints",
          label: copy("常用管理接口", "Common admin endpoints"),
          isGroup: true,
          children: adminEndpoints.map((e) => ({
            id: e.id,
            label: e.title,
            method: e.method,
          })),
        },
      ];
    }

    return [
      {
        id: section.id,
        label: section.label,
        children: entries
          .filter((e) => e.section === activeSection && e.id !== activeSection)
          .map((e) => ({
            id: e.id,
            label: e.method ? e.title.split(" · ")[0] : e.title,
            method: e.method,
          })),
      },
    ];
  }, [
    entries,
    activeSection,
    section,
    guides,
    modelEndpoints,
    adminEndpoints,
    copy,
  ]);

  const handleCopyMarkdown = async () => {
    setCopyingMd(true);
    const md = buildDocsMarkdown({
      baseUrl: quickBaseUrl,
      quickTools,
      apiKeyExample: "YOUR_API_KEY",
      clientConfigs: [
        { label: codexConfigPath, lang: "toml", content: codexConfigToml },
        {
          label: codexAuthPath,
          lang: "json",
          content: codexAuthJson.split(activeKey).join("YOUR_API_KEY"),
        },
        {
          label: claudeSettingsPath,
          lang: "json",
          content: claudeSettingsJson.split(activeKey).join("YOUR_API_KEY"),
        },
      ],
      locale: docsLocale,
    });
    try {
      await copyToClipboard(md);
      showToast(t("docs.markdownCopied"), "success");
    } finally {
      window.setTimeout(() => setCopyingMd(false), 1200);
    }
  };

  const handleCopyBaseUrl = async () => {
    await copyToClipboard(quickBaseUrl);
    setCopiedBaseUrl(true);
    showToast(copy("已复制 Base URL", "Base URL copied"), "success");
    window.setTimeout(() => setCopiedBaseUrl(false), 1500);
  };

  const codexConfigDir =
    codexOs === "windows" ? "%userprofile%\\.codex" : "~/.codex";
  const claudeConfigDir =
    claudeOs === "windows" ? "%userprofile%\\.claude" : "~/.claude";
  const codexConfigPath =
    codexOs === "windows"
      ? `${codexConfigDir}\\config.toml`
      : `${codexConfigDir}/config.toml`;
  const codexAuthPath =
    codexOs === "windows"
      ? `${codexConfigDir}\\auth.json`
      : `${codexConfigDir}/auth.json`;
  const claudeSettingsPath =
    claudeOs === "windows"
      ? `${claudeConfigDir}\\settings.json`
      : `${claudeConfigDir}/settings.json`;
  const activeKey = selectedKey || firstKey || "YOUR_API_KEY";
  const selectedKeyObj = allKeys.find((k) => k.key === activeKey);

  const codexServiceTierLine =
    quickServiceTier === "default"
      ? ""
      : `\nservice_tier = "${quickServiceTier}"`;
  const codexConfigToml = `model_provider = "OpenAI"
model = "${quickStartModel}"
review_model = "${quickStartModel}"
model_reasoning_effort = "${quickReasoningEffort}"${codexServiceTierLine}
disable_response_storage = true
network_access = "enabled"

[model_providers.OpenAI]
name = "OpenAI"
base_url = "${quickBaseUrl}"
wire_api = "responses"
requires_openai_auth = true

[features]
goals = true`;

  const codexAuthJson = `{
  "OPENAI_API_KEY": "${activeKey}"
}`;

  const claudeSettingsJson = `{
  "env": {
    "ANTHROPIC_BASE_URL": "${quickBaseUrl}",
    "ANTHROPIC_AUTH_TOKEN": "${activeKey}",
    "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1"
  }
}`;

  const claudeEnvUnix = `export ANTHROPIC_BASE_URL="${quickBaseUrl}"
export ANTHROPIC_AUTH_TOKEN="${activeKey}"
export CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`;

  const claudeEnvWindows = `set ANTHROPIC_BASE_URL=${quickBaseUrl}
set ANTHROPIC_AUTH_TOKEN=${activeKey}
set CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`;

  const responsesCurl = `curl -N -X POST ${quickBaseUrl}/v1/responses \\
  -H "Authorization: Bearer ${activeKey}" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model": "${curlModel}",
    "input": [{"role": "user", "content": [{"type": "input_text", "text": "Hello"}]}],
    "stream": true
  }'`;
  const chatCurl = `curl -N -X POST ${quickBaseUrl}/v1/chat/completions \\
  -H "Authorization: Bearer ${activeKey}" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model": "${curlModel}",
    "messages": [{"role": "user", "content": "Hello"}],
    "stream": true
  }'`;
  const messagesCurl = `curl -N -X POST ${quickBaseUrl}/v1/messages \\
  -H "x-api-key: ${activeKey}" \\
  -H "Content-Type: application/json" \\
  -H "anthropic-version: 2023-06-01" \\
  -d '{
    "model": "${curlModel.startsWith("claude-") ? curlModel : "claude-sonnet-4-5"}",
    "max_tokens": 1024,
    "messages": [{"role": "user", "content": "Hello"}]
  }'`;
  const curlExamples = {
    responses: responsesCurl,
    chat: chatCurl,
    messages: messagesCurl,
  };
  const ccSwitchUrl = buildCCSwitchImportUrl({
    app: ccSwitchApp,
    name: ccSwitchName,
    endpoint: ccSwitchConfig.endpoint(quickBaseUrl),
    apiKey: activeKey,
    models: ccSwitchModels,
    homepage: quickBaseUrl,
    serviceTier: ccSwitchApp === "codex" ? quickServiceTier : "default",
    reasoningEffort: ccSwitchApp === "codex" ? quickReasoningEffort : undefined,
  });
  const cherryConfig = `cherrystudio://providers/api-keys?v=1&data=${encodeURIComponent(
    encodeBase64(
      JSON.stringify({
        id: cherryProviderId || defaultCherryProviderId,
        baseUrl: quickBaseUrl,
        apiKey: activeKey,
      }),
    ),
  )}`;
  const hasUsableKey = Boolean(selectedKey || firstKey);
  const handleImportLinkCopied = (name: string) => {
    showToast(t("docs.quickStart.copiedToast", { name }), "success");
  };

  const activeCurlPath =
    activeCurl === "responses"
      ? "/v1/responses"
      : activeCurl === "chat"
        ? "/v1/chat/completions"
        : "/v1/messages";
  const totalEndpoints = modelEndpoints.length + adminEndpoints.length;
  const serviceTierDisplay =
    quickServiceTier === "default"
      ? t("docs.clientConfig.fastModeDefault")
      : quickServiceTier === "fast"
        ? "fast"
        : "ultrafast";

  return (
    <div
      className="docs-page"
      onClick={(event) => {
        const anchor = (event.target as Element).closest<HTMLAnchorElement>(
          'a[href^="#"]',
        );
        if (anchor?.getAttribute("href") === window.location.hash)
          setNavigationRevision((n) => n + 1);
      }}
    >
      <header className="docs-hero">
        <div className="docs-hero-main">
          <div className="docs-hero-copy">
            <div className="docs-eyebrow">
              <BookOpen className="size-3.5" />
              CODEX2API / {copy("使用文档", "DOCUMENTATION")}
            </div>
            <h2>
              {copy("从接入到用好每个接口", "Connect. Build. Go further.")}
            </h2>
            <p>
              {copy(
                "客户端配置、开发示例与接口参考，都从这里开始。自动带入当前网关地址与密钥，复制即可运行。",
                "Client configuration, working examples and API reference, all in one place. Prefilled with your gateway URL and active key.",
              )}
            </p>
          </div>
          <div className="docs-hero-actions">
            <Button
              variant="outline"
              size="sm"
              onClick={() => void handleCopyMarkdown()}
              disabled={copyingMd}
              aria-label={t("docs.copyMarkdown")}
              title={t("docs.copyMarkdown")}
              className="h-9 gap-2 px-3.5"
            >
              {copyingMd ? (
                <Check className="size-4 text-emerald-500" />
              ) : (
                <Copy className="size-4" />
              )}
              <span className="docs-export-text">{t("docs.copyMarkdown")}</span>
            </Button>
          </div>
        </div>
        <div className="docs-hero-meta">
          <div className="docs-hero-meta-group">
            <button
              type="button"
              className="docs-meta-chip"
              onClick={() => void handleCopyBaseUrl()}
              title={copy("点击复制网关地址", "Copy gateway Base URL")}
            >
              <span className="docs-meta-label">Base URL</span>
              <code>{quickBaseUrl}</code>
              {copiedBaseUrl ? (
                <Check className="size-3.5 shrink-0 text-emerald-500" />
              ) : (
                <Copy className="size-3 shrink-0 opacity-70" />
              )}
            </button>
            {hasUsableKey ? (
              <span className="docs-meta-chip">
                <span className="docs-meta-dot" data-tone="ready" />
                <span>
                  {copy("已就绪密钥", "Active key")}:{" "}
                  <strong className="font-semibold text-foreground">
                    {selectedKeyObj?.name || copy("默认密钥", "Default key")}
                  </strong>
                </span>
              </span>
            ) : (
              <a href="/admin/api-keys" className="docs-meta-chip">
                <span className="docs-meta-dot" data-tone="warn" />
                <span>{t("docs.quickStart.createKeyFirst")}</span>
                <ArrowUpRight className="size-3 shrink-0" />
              </a>
            )}
          </div>
          <div className="docs-meta-stats">
            <span>Responses · Chat · Messages</span>
            <span aria-hidden="true">·</span>
            <span>
              <strong>{totalEndpoints}</strong> {copy("接口", "endpoints")}
            </span>
            <span aria-hidden="true">·</span>
            <span>
              <strong>{guides.length}</strong> {copy("指南", "guides")}
            </span>
          </div>
        </div>
      </header>

      <div className="docs-toolbar-wrap">
        <div className="docs-toolbar">
          <nav
            className="docs-tabs"
            aria-label={copy("文档分类", "Documentation sections")}
          >
            {sections.map((s) => (
              <a
                key={s.id}
                href={`#${s.id}`}
                aria-current={activeSection === s.id ? "page" : undefined}
              >
                {s.icon}
                <span>{s.label}</span>
                {s.count > 0 && (
                  <span className="docs-tab-count">{s.count}</span>
                )}
              </a>
            ))}
          </nav>
          <div className="docs-toolbar-right">
            <DocsSearch
              entries={entries}
              locale={docsLocale}
              sectionLabels={sectionLabels}
            />
            <Button
              variant="outline"
              size="sm"
              className="docs-mobile-toc h-9 gap-1.5 px-2.5"
              onClick={() => setMobileToc(true)}
              aria-label={copy("打开目录", "Open table of contents")}
            >
              <List className="size-4" />
              <span className="text-xs">{copy("目录", "TOC")}</span>
            </Button>
          </div>
        </div>
      </div>

      <div className="docs-layout">
        <div className="docs-content">
          <div
            id={section.id}
            tabIndex={-1}
            className={
              activeSection === "quick-start"
                ? "docs-start-anchor"
                : "docs-section-heading"
            }
          >
            {activeSection !== "quick-start" && (
              <>
                <div className="docs-section-heading-main">
                  <span className="docs-section-icon" aria-hidden="true">
                    {section.icon}
                  </span>
                  <div className="min-w-0">
                    <h3>{section.label}</h3>
                    <p>{section.summary}</p>
                  </div>
                </div>
                <div className="docs-section-actions">
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    aria-expanded={isSectionExpandedAll}
                    onClick={handleToggleAllSection}
                    className="h-8 gap-1.5 text-xs"
                  >
                    <ChevronsUpDown className="size-3.5" />
                    <span>
                      {isSectionExpandedAll
                        ? copy("全部收起", "Collapse all")
                        : copy("全部展开", "Expand all")}
                    </span>
                  </Button>
                </div>
              </>
            )}
          </div>

          {activeSection === "quick-start" && (
            <>
              <div className="docs-steps">
                <div className="docs-step">
                  <div>
                    <div className="docs-step-top">
                      <span className="docs-step-num">01</span>
                    </div>
                    <strong className="mt-2.5">
                      {copy("准备可用账号", "Prepare an account")}
                    </strong>
                    <p>
                      {copy(
                        "确认号池内存在已启用且支持目标模型的上游账号。",
                        "Ensure at least one enabled account supports your target model.",
                      )}
                    </p>
                  </div>
                  <a href="/admin/accounts" className="docs-step-link">
                    <span>{copy("前往账号管理", "Open Accounts")}</span>
                    <ArrowUpRight className="size-3.5" />
                  </a>
                </div>
                <div className="docs-step">
                  <div>
                    <div className="docs-step-top">
                      <span className="docs-step-num">02</span>
                      {allKeys.length > 0 && (
                        <span className="docs-step-status">
                          <CheckCircle2 className="size-3.5" />
                          <span>
                            {copy(
                              `${allKeys.length} 个可用`,
                              `${allKeys.length} ready`,
                            )}
                          </span>
                        </span>
                      )}
                    </div>
                    <strong className="mt-2.5">
                      {copy("选择客户端密钥", "Choose a client key")}
                    </strong>
                    <p>
                      {copy(
                        "为客户端创建独立的下游 API Key，隔离限额与渠道权限。",
                        "Create a dedicated API key to isolate budgets and channel scopes.",
                      )}
                    </p>
                  </div>
                  <a href="/admin/api-keys" className="docs-step-link">
                    <span>{copy("管理 API 密钥", "Manage API keys")}</span>
                    <ArrowUpRight className="size-3.5" />
                  </a>
                </div>
                <div className="docs-step">
                  <div>
                    <div className="docs-step-top">
                      <span className="docs-step-num">03</span>
                    </div>
                    <strong className="mt-2.5">
                      {copy("配置并验证", "Configure & verify")}
                    </strong>
                    <p>
                      {copy(
                        "写入客户端配置后发送最小测试请求，在使用统计确认结果。",
                        "Apply the client config, send a test call, and verify in Usage.",
                      )}
                    </p>
                  </div>
                  <a href="#qs-curl" className="docs-step-link">
                    <span>{copy("跳到 cURL 验证", "Jump to cURL")}</span>
                    <ArrowUpRight className="size-3.5" />
                  </a>
                </div>
              </div>

              <section id="qs-tools" tabIndex={-1} className="docs-card">
                <div className="docs-card-head">
                  <div className="docs-card-identity">
                    <span className="docs-card-icon" aria-hidden="true">
                      <SlidersHorizontal className="size-4" />
                    </span>
                    <div className="min-w-0">
                      <h3>{copy("生成客户端配置", "Configure your client")}</h3>
                      <p>
                        {copy(
                          "选择工具后，复制实时生成的配置文件或一键唤起客户端导入。",
                          "Choose a client to copy its generated configuration or launch a one-click import.",
                        )}
                      </p>
                    </div>
                  </div>
                  <div className="docs-key-picker">
                    {allKeys.length > 0 ? (
                      <>
                        <span className="docs-key-picker-label">
                          {t("docs.quickStart.useKey")}
                        </span>
                        <Select
                          className="w-48"
                          value={selectedKey}
                          onValueChange={setSelectedKey}
                          options={allKeys.map((k) => ({
                            label: k.name
                              ? `${k.name} · ${k.key.slice(0, 6)}…${k.key.slice(-4)}`
                              : k.key,
                            value: k.key,
                          }))}
                        />
                      </>
                    ) : (
                      <a
                        href="/admin/api-keys"
                        className="inline-flex h-8 items-center gap-1.5 rounded-lg border border-amber-500/30 bg-amber-500/10 px-3 text-xs font-semibold text-amber-700 hover:bg-amber-500/15 dark:text-amber-300"
                      >
                        <span>{t("docs.quickStart.createKeyFirst")}</span>
                        <ArrowUpRight className="size-3.5" />
                      </a>
                    )}
                  </div>
                </div>
                <div className="docs-card-body">
                  <div
                    className="docs-client-tabs"
                    role="tablist"
                    aria-label={copy("客户端工具", "Client tools")}
                  >
                    {QUICK_CLIENT_TABS.map((tab) => (
                      <ToolTabButton
                        key={tab.value}
                        selected={activeToolTab === tab.value}
                        id={tab.value}
                        label={tab.label}
                        tag={tab.tag}
                        onClick={() => setActiveToolTab(tab.value)}
                      />
                    ))}
                  </div>

                  <div className="docs-config-fields">
                    <FieldBox label={t("docs.clientConfig.endpointLabel")}>
                      <div className="relative flex items-center">
                        <input
                          className="docs-field-input font-mono pr-9"
                          value={
                            activeToolTab === "cc-switch"
                              ? ccSwitchConfig.endpoint(quickBaseUrl)
                              : quickBaseUrl
                          }
                          onChange={(event) => {
                            const value = event.target.value;
                            if (
                              activeToolTab === "cc-switch" &&
                              ccSwitchApp === "codex" &&
                              value.endsWith("/v1")
                            ) {
                              setQuickBaseUrl(value.slice(0, -3));
                            } else {
                              setQuickBaseUrl(value);
                            }
                          }}
                        />
                        {quickBaseUrl !== baseUrl && (
                          <button
                            type="button"
                            onClick={() => setQuickBaseUrl(baseUrl)}
                            title={copy("恢复当前访问地址", "Reset to origin")}
                            aria-label={copy(
                              "恢复当前访问地址",
                              "Reset to origin",
                            )}
                            className="absolute right-1.5 inline-flex size-7 items-center justify-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground"
                          >
                            <RotateCcw className="size-3.5" />
                          </button>
                        )}
                      </div>
                    </FieldBox>
                    <FieldBox label={t("docs.clientConfig.defaultModel")}>
                      <Select
                        value={quickStartModel}
                        onValueChange={setQuickStartModel}
                        options={modelOptions}
                      />
                    </FieldBox>
                  </div>

                  {showQuickCodexOptions && (
                    <details className="docs-advanced">
                      <summary>
                        <span className="docs-advanced-summary-left">
                          <ChevronRight className="docs-advanced-chevron size-3.5" />
                          <span>
                            {copy(
                              "高级选项 · 思考强度与服务档位",
                              "Advanced · reasoning effort & service tier",
                            )}
                          </span>
                        </span>
                        <span className="docs-advanced-preview">
                          <span>{quickReasoningEffort}</span>
                          <span>{serviceTierDisplay}</span>
                        </span>
                      </summary>
                      <div className="docs-advanced-grid">
                        <FieldBox
                          label={t("docs.clientConfig.reasoningEffort")}
                        >
                          <Select
                            value={quickReasoningEffort}
                            onValueChange={(value) =>
                              setQuickReasoningEffort(
                                value as QuickReasoningEffort,
                              )
                            }
                            options={astra ? astraFixedEfforts.map((value) => ({ label: value, value })) : [
                              { label: "None", value: "none" },
                              { label: "Minimal", value: "minimal" },
                              { label: "Low", value: "low" },
                              { label: "Medium", value: "medium" },
                              { label: "High", value: "high" },
                              { label: "xhigh", value: "xhigh" },
                              { label: "ultra", value: "ultra" },
                              { label: "max", value: "max" },
                            ]}
                          />
                        </FieldBox>
                        <FieldBox label={t("docs.clientConfig.fastMode")}>
                          <Select
                            value={quickServiceTier}
                            onValueChange={(value) =>
                              setQuickServiceTier(value as QuickServiceTier)
                            }
                            options={[
                              {
                                label: t("docs.clientConfig.fastModeDefault"),
                                value: "default",
                              },
                              {
                                label: t("docs.clientConfig.fastModeEnabled"),
                                value: "fast",
                              },
                              ...(astra ? [] : [{ label: "Ultrafast", value: "ultrafast" }]),
                            ]}
                          />
                        </FieldBox>
                      </div>
                    </details>
                  )}

                  <div className="space-y-4">
                    {activeToolTab === "codex-cli" && (
                      <>
                        <OsTabs active={codexOs} onChange={setCodexOs} />
                        <DocsCallout>
                          {t("docs.clientConfig.codexConfigHint")} ·{" "}
                          {codexOs === "windows"
                            ? t("docs.clientConfig.codexNoteWindows")
                            : t("docs.clientConfig.codexNoteUnix")}
                        </DocsCallout>
                        <CodeBlock
                          label={codexConfigPath}
                          content={codexConfigToml}
                          lang="toml"
                        />
                        <CodeBlock
                          label={codexAuthPath}
                          content={codexAuthJson}
                          lang="json"
                        />
                      </>
                    )}
                    {activeToolTab === "claude-code" && (
                      <>
                        <OsTabs active={claudeOs} onChange={setClaudeOs} />
                        <DocsCallout>
                          {t("docs.clientConfig.claudeEnvNote")}{" "}
                          {t("docs.clientConfig.claudeSettingsNote")}
                        </DocsCallout>
                        <CodeBlock
                          label={
                            claudeOs === "unix"
                              ? t("docs.clientConfig.unixTerminal")
                              : t("docs.clientConfig.windowsTerminal")
                          }
                          content={
                            claudeOs === "unix"
                              ? claudeEnvUnix
                              : claudeEnvWindows
                          }
                          lang="bash"
                        />
                        <CodeBlock
                          label={claudeSettingsPath}
                          content={claudeSettingsJson}
                          lang="json"
                        />
                      </>
                    )}
                    {activeToolTab === "cc-switch" && (
                      <>
                        <div
                          className={`docs-config-panel ${
                            ccSwitchConfig.fields.length === 1
                              ? "md:grid-cols-3"
                              : "md:grid-cols-2"
                          }`}
                        >
                          <FieldBox label={t("docs.clientConfig.importTarget")}>
                            <Select
                              value={ccSwitchApp}
                              onValueChange={(value) =>
                                setCcSwitchApp(value as CCSwitchApp)
                              }
                              options={(
                                Object.keys(CC_SWITCH_APPS) as CCSwitchApp[]
                              ).map((app) => ({
                                label: CC_SWITCH_APPS[app].label,
                                value: app,
                              }))}
                            />
                          </FieldBox>
                          <FieldBox label={t("docs.clientConfig.configName")}>
                            <input
                              className="docs-field-input"
                              value={ccSwitchName}
                              onChange={(event) => {
                                setCcSwitchNameEdited(true);
                                setCcSwitchName(event.target.value);
                              }}
                            />
                          </FieldBox>
                          {ccSwitchConfig.fields.map((field) => (
                            <FieldBox
                              key={field.key}
                              label={t(
                                `docs.clientConfig.ccSwitchFields.${field.key}`,
                              )}
                            >
                              <div className="space-y-1.5">
                                <Select
                                  value={ccSwitchModels[field.key] || ""}
                                  onValueChange={(value) =>
                                    setCcSwitchModels((current) => ({
                                      ...current,
                                      [field.key]: value,
                                    }))
                                  }
                                  options={ccSwitchModelOptions}
                                />
                                {ccSwitchApp === "claude" &&
                                ccSwitchModels[field.key] ? (
                                  <div className="truncate text-[11px] font-medium text-muted-foreground">
                                    {t("docs.clientConfig.mappedTo")}{" "}
                                    <code className="font-mono text-foreground">
                                      {modelMapping[
                                        ccSwitchModels[field.key]
                                      ] ??
                                        t(
                                          "docs.clientConfig.backendDefaultModel",
                                        )}
                                    </code>
                                  </div>
                                ) : null}
                              </div>
                            </FieldBox>
                          ))}
                        </div>
                        <ImportPreviewCard
                          title={t("docs.clientConfig.ccSwitchPreviewTitle")}
                          description={t(
                            "docs.clientConfig.ccSwitchPreviewDesc",
                          )}
                          icon={<ClientIcon id="cc-switch" size={20} />}
                          link={ccSwitchUrl}
                          disabled={!hasUsableKey}
                          onCopied={() => handleImportLinkCopied("CC Switch")}
                          onLaunch={() => {
                            window.open(ccSwitchUrl, "_blank");
                            showToast(
                              t("docs.quickStart.launchedToast", {
                                name: "CC Switch",
                              }),
                              "success",
                            );
                          }}
                        />
                      </>
                    )}
                    {activeToolTab === "cherry-studio" && (
                      <>
                        <div className="docs-config-panel md:grid-cols-2">
                          <FieldBox label={t("docs.clientConfig.importTarget")}>
                            <code className="docs-field-input flex items-center truncate font-mono">
                              Cherry Studio
                            </code>
                          </FieldBox>
                          <FieldBox label={t("docs.clientConfig.providerId")}>
                            <input
                              className="docs-field-input font-mono"
                              value={cherryProviderId}
                              onChange={(event) => {
                                setCherryProviderEdited(true);
                                setCherryProviderId(event.target.value);
                              }}
                            />
                          </FieldBox>
                        </div>
                        <ImportPreviewCard
                          title={t("docs.clientConfig.cherryPreviewTitle")}
                          description={t("docs.clientConfig.cherryPreviewDesc")}
                          icon={<ClientIcon id="cherry-studio" size={20} />}
                          link={cherryConfig}
                          disabled={!hasUsableKey}
                          onCopied={() =>
                            handleImportLinkCopied("Cherry Studio")
                          }
                          onLaunch={() => {
                            window.open(cherryConfig, "_blank");
                            showToast(
                              t("docs.quickStart.launchedToast", {
                                name: "Cherry Studio",
                              }),
                              "success",
                            );
                          }}
                        />
                      </>
                    )}
                  </div>
                </div>
              </section>

              <section id="qs-curl" tabIndex={-1} className="docs-card">
                <div className="docs-card-head">
                  <div className="docs-card-identity">
                    <span className="docs-card-icon" aria-hidden="true">
                      <Terminal className="size-4" />
                    </span>
                    <div className="min-w-0">
                      <h3>{t("docs.quickStart.curlTitle")}</h3>
                      <p>
                        {copy(
                          "使用当前选中的密钥与模型验证。Responses / Chat 返回 SSE，Messages 返回 JSON。",
                          "Verify with the selected key and model. Responses / Chat return SSE; Messages returns JSON.",
                        )}
                      </p>
                    </div>
                  </div>
                  <Select
                    className="w-52 shrink-0"
                    value={curlModel}
                    onValueChange={setCurlModel}
                    options={curlModelOptions}
                  />
                </div>
                <div className="docs-card-body">
                  <div className="docs-subbar">
                    <SegmentedTabs
                      label={copy("接口协议", "API protocol")}
                      active={activeCurl}
                      onChange={setActiveCurl}
                      tabs={[
                        {
                          value: "responses",
                          label: "Responses",
                          hint: "/v1/responses",
                        },
                        {
                          value: "chat",
                          label: "Chat",
                          hint: "/v1/chat/completions",
                        },
                        {
                          value: "messages",
                          label: "Messages",
                          hint: "/v1/messages",
                        },
                      ]}
                    />
                    <span className="docs-endpoint-pill">
                      <MethodBadge method="POST" sm />
                      <span>{activeCurlPath}</span>
                    </span>
                  </div>
                  <CodeBlock
                    label="cURL"
                    content={curlExamples[activeCurl]}
                    lang="bash"
                  />
                </div>
              </section>

              <DocsCallout>
                {copy(
                  "看到完整结束事件或成功 JSON 后，在使用统计确认最终模型与用量。健康检查成功仅代表服务在线。",
                  "After a terminal event or successful JSON response, verify the final model and usage in Usage. A healthy service alone does not prove generation works.",
                )}{" "}
                <a href="#connection-check">
                  {copy("连接排查 →", "Connection checks →")}
                </a>
              </DocsCallout>
            </>
          )}

          {sectionGuides.map((guide, index) => (
            <GuideArticle
              key={`${guide.id}-${target.id === guide.id ? navigationRevision : 0}`}
              guide={guide}
              locale={docsLocale}
              activeId={target.id}
              defaultExpanded={
                index === 0 &&
                (activeSection === "development" ||
                  activeSection === "troubleshooting" ||
                  activeSection === "admin-api")
              }
              expandSignal={activeExpandSignal}
            />
          ))}

          {activeSection === "model-api" &&
            (["text", "media", "advanced"] as const).map((category) => {
              const items = modelEndpoints.filter(
                (e) => e.category === category,
              );
              return (
                <section key={category}>
                  <h4 className="docs-group-title">
                    <span>
                      {category === "text"
                        ? copy("文本与基础接口", "Text & essentials")
                        : category === "media"
                          ? copy("图片与视频", "Images & video")
                          : copy("进阶与兼容接口", "Advanced & compatibility")}
                    </span>
                    <span className="docs-group-count">{items.length}</span>
                  </h4>
                  {items.map((endpoint) => (
                    <EndpointDoc
                      key={`${endpoint.id}-${target.id === endpoint.id ? navigationRevision : 0}`}
                      endpoint={endpoint}
                      activeId={target.id}
                      apiKey={activeKey}
                      baseUrl={quickBaseUrl}
                      allKeys={allKeys}
                      expandSignal={activeExpandSignal}
                    />
                  ))}
                </section>
              );
            })}

          {activeSection === "admin-api" && (
            <section>
              <h4 className="docs-group-title">
                <span>{copy("常用管理接口", "Common admin endpoints")}</span>
                <span className="docs-group-count">{adminEndpoints.length}</span>
              </h4>
              {adminEndpoints.map((endpoint) => (
                <EndpointDoc
                  key={`${endpoint.id}-${target.id === endpoint.id ? navigationRevision : 0}`}
                  endpoint={endpoint}
                  activeId={target.id}
                  apiKey={adminSeed}
                  baseUrl={quickBaseUrl}
                  expandSignal={activeExpandSignal}
                />
              ))}
            </section>
          )}
        </div>

        <aside className="docs-sidebar">
          <DocsTOC
            items={tocItems}
            title={copy("本页目录", "On this page")}
            activeId={target.id}
            backToTopLabel={copy("回到顶部", "Back to top")}
            searchHintLabel={copy("搜索", "Search")}
          />
        </aside>
      </div>

      <Dialog open={mobileToc} onOpenChange={setMobileToc}>
        <DialogContent className="max-h-[80dvh]" aria-describedby={undefined}>
          <DialogTitle>{copy("文档目录", "Contents")}</DialogTitle>
          <div className="overflow-y-auto overscroll-contain max-h-[62dvh]">
            <DocsTOC
              items={tocItems}
              title={section.label}
              activeId={target.id}
              compact
              onNavigate={() => setMobileToc(false)}
            />
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
