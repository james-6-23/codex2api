import { useTranslation } from "react-i18next";
import { Network, ShieldAlert, ShieldCheck, ShieldOff } from "lucide-react";
import type {
  APIKeyLimits,
  APIKeyScopeSummaryItem,
  APIKeyWindowUsage,
  PromptFilterNewAPIBinding,
} from "../../types";
import { cn } from "@/lib/utils";

type Translator = (key: string, options?: Record<string, unknown>) => string;

function formatCompactUSD(value: number) {
  if (!Number.isFinite(value)) return "$0";
  if (value >= 1) return `$${value.toFixed(2)}`;
  if (value >= 0.01) return `$${value.toFixed(4)}`;
  if (value === 0) return "$0";
  return `$${value.toFixed(6)}`;
}

/**
 * Compact, low-noise prompt policy & NewAPI identity indicator.
 * Default inherited global policy renders as a quiet icon chip with full tooltip,
 * while explicit overrides (off / local_only / bound / signed) stand out clearly.
 */
export function APIKeyPromptPolicyChip({
  binding,
}: {
  binding?: PromptFilterNewAPIBinding;
}) {
  const { t } = useTranslation();
  const scope = binding?.prompt_filter_scope ?? "inherit";
  const scopeLabel =
    scope === "off"
      ? t("apiKeys.promptFilterScopeOff")
      : scope === "local_only"
        ? t("apiKeys.promptFilterScopeLocal")
        : t("apiKeys.promptFilterScopeGlobal");
  const identityLabel = binding
    ? binding.require_signed_identity
      ? t("apiKeys.promptFilterIdentityRequired")
      : t("apiKeys.promptFilterIdentityBound")
    : t("apiKeys.promptFilterIdentityUnbound");
  const fullTitle = `${scopeLabel} · ${identityLabel}`;

  if (scope === "off") {
    return (
      <span
        className="ak-policy-chip"
        data-tone="danger"
        title={fullTitle}
        aria-label={fullTitle}
      >
        <ShieldOff className="size-3 shrink-0" />
        <span className="truncate">{t("apiKeys.policyCompactOff")}</span>
      </span>
    );
  }

  if (scope === "local_only") {
    return (
      <span
        className="ak-policy-chip"
        data-tone="warning"
        title={fullTitle}
        aria-label={fullTitle}
      >
        <ShieldAlert className="size-3 shrink-0" />
        <span className="truncate">{t("apiKeys.policyCompactLocal")}</span>
      </span>
    );
  }

  if (binding) {
    return (
      <span
        className="ak-policy-chip"
        data-tone="info"
        title={fullTitle}
        aria-label={fullTitle}
      >
        <ShieldCheck className="size-3 shrink-0" />
        <span className="truncate">
          {binding.require_signed_identity
            ? t("apiKeys.policyCompactSigned")
            : t("apiKeys.policyCompactBound")}
        </span>
      </span>
    );
  }

  // Default global inherit without NewAPI binding: keep row calm, expose details on hover.
  return (
    <span
      className="ak-policy-chip"
      data-tone="muted"
      title={fullTitle}
      aria-label={fullTitle}
    >
      <ShieldCheck className="size-3 shrink-0" />
    </span>
  );
}

export function APIKeyIPAllowChip({ count }: { count?: number }) {
  const { t } = useTranslation();
  if (!count) return null;
  const label = t("apiKeys.limits.ipAllowBadge", { count });
  return (
    <span className="ak-policy-chip" data-tone="info" title={label}>
      <Network className="size-3 shrink-0" aria-hidden="true" />
      <span className="truncate">{label}</span>
    </span>
  );
}

/**
 * Compact scope budget indicator for table/card rows.
 */
export function KeyScopeBudgetChip({
  items,
  t,
}: {
  items?: APIKeyScopeSummaryItem[];
  t: Translator;
}) {
  if (!items || items.length === 0) return null;
  const exhausted = items.filter((item) => item.exhausted);
  if (exhausted.length > 0) {
    const title = exhausted
      .map((item) => item.scope_name || `#${item.scope_id}`)
      .join(", ");
    return (
      <span
        className="ak-policy-chip"
        data-tone="danger"
        title={title}
      >
        <ShieldAlert className="size-3 shrink-0" />
        <span>
          {t("apiKeys.limits.scopeBadgeExhausted", {
            count: exhausted.length,
            total: items.length,
          })}
        </span>
      </span>
    );
  }

  const tightest = items.reduce(
    (best, item) => (item.ratio > best.ratio ? item : best),
    items[0],
  );
  const percent = Math.min(100, Math.round(tightest.ratio * 100));
  const tone = percent >= 85 ? "warning" : "muted";
  return (
    <span
      className="ak-policy-chip"
      data-tone={tone}
      title={`${tightest.scope_name || `#${tightest.scope_id}`} · ${percent}%`}
    >
      <ShieldCheck className="size-3 shrink-0" />
      <span>
        {t("apiKeys.limits.scopeBadgeActive", {
          percent,
          window: tightest.window || "-",
        })}
      </span>
    </span>
  );
}

/**
 * Compact inline window cost pills (1D / 5h / 7d / 30d) with bottom fill accent.
 * Keeps table row heights sleek while preserving instant scanability.
 */
export function WindowCostPills({
  limits,
  usage,
}: {
  limits: APIKeyLimits;
  usage: APIKeyWindowUsage;
}) {
  const bars: { label: string; used: number; limit: number }[] = [];
  if (limits.cost_limit_daily && limits.cost_limit_daily > 0) {
    bars.push({
      label: "1D",
      used: usage.cost_today ?? 0,
      limit: limits.cost_limit_daily,
    });
  }
  if (limits.cost_limit_5h && limits.cost_limit_5h > 0) {
    bars.push({
      label: "5h",
      used: usage.cost_5h,
      limit: limits.cost_limit_5h,
    });
  }
  if (limits.cost_limit_7d && limits.cost_limit_7d > 0) {
    bars.push({
      label: "7d",
      used: usage.cost_7d,
      limit: limits.cost_limit_7d,
    });
  }
  if (limits.cost_limit_30d && limits.cost_limit_30d > 0) {
    bars.push({
      label: "30d",
      used: usage.cost_30d,
      limit: limits.cost_limit_30d,
    });
  }
  if (bars.length === 0) return null;

  return (
    <div className="ak-window-pills">
      {bars.map((bar) => {
        const pct = Math.min(100, Math.max(0, (bar.used / bar.limit) * 100));
        const tone = pct >= 90 ? "danger" : pct >= 70 ? "warning" : "normal";
        return (
          <span
            key={bar.label}
            className="ak-window-pill"
            data-tone={tone}
            title={`${bar.label}: ${formatCompactUSD(bar.used)} / ${formatCompactUSD(bar.limit)} (${pct.toFixed(0)}%)`}
          >
            <span className="font-mono text-[10px] font-semibold uppercase opacity-75">
              {bar.label}
            </span>
            <span className="font-mono text-[10.5px] font-semibold tabular-nums">
              {formatCompactUSD(bar.used)}/{formatCompactUSD(bar.limit)}
            </span>
            <span className="ak-window-pill-bar" aria-hidden="true">
              <i
                className={cn(
                  tone === "danger"
                    ? "bg-rose-500"
                    : tone === "warning"
                      ? "bg-amber-500"
                      : "bg-emerald-500",
                )}
                style={{ width: `${pct}%` }}
              />
            </span>
          </span>
        );
      })}
    </div>
  );
}
