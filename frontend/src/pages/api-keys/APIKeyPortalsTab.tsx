import { useTranslation } from "react-i18next";
import { Link } from "react-router-dom";
import {
  BarChart3,
  Check,
  ClipboardCheck,
  Copy,
  ExternalLink,
  Eye,
  EyeOff,
  LockKeyhole,
  Plus,
  Sparkles,
  UserPlus,
} from "lucide-react";
import KeyUsageAccountPermissions from "../../components/KeyUsageAccountPermissions";
import { ValuePill } from "@/components/ui/beautiful";
import { Button } from "@/components/ui/button";

export interface APIKeyPortalsTabProps {
  keyCount: number;
  enabledPortalsCount: number;
  copiedToken: string | null;
  onCopy: (text: string, token?: string) => void | Promise<void>;
  onCreateKey: () => void;
  publicUsagePageEnabled: boolean;
  savingPublicUsagePage: boolean;
  keyUsageUrl: string;
  onTogglePublicUsagePage: () => void | Promise<void>;
  publicImageStudioPageEnabled: boolean;
  savingPublicImageStudioPage: boolean;
  imageStudioUrl: string;
  onTogglePublicImageStudioPage: () => void | Promise<void>;
  publicAccountPortalPageEnabled: boolean;
  savingPublicAccountPortalPage: boolean;
  accountPortalUrl: string;
  onTogglePublicAccountPortalPage: () => void | Promise<void>;
}

export default function APIKeyPortalsTab({
  keyCount,
  enabledPortalsCount,
  copiedToken,
  onCopy,
  onCreateKey,
  publicUsagePageEnabled,
  savingPublicUsagePage,
  keyUsageUrl,
  onTogglePublicUsagePage,
  publicImageStudioPageEnabled,
  savingPublicImageStudioPage,
  imageStudioUrl,
  onTogglePublicImageStudioPage,
  publicAccountPortalPageEnabled,
  savingPublicAccountPortalPage,
  accountPortalUrl,
  onTogglePublicAccountPortalPage,
}: APIKeyPortalsTabProps) {
  const { t } = useTranslation();

  return (
    <div className="space-y-4">
      {/* Auth Overview Banner */}
      <div
        className="ak-auth-banner"
        data-active={keyCount > 0 ? "true" : undefined}
      >
        <div className="flex min-w-0 items-start gap-3">
          <span className="ak-portal-icon" aria-hidden="true">
            <LockKeyhole className="size-4 text-primary" />
          </span>
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2">
              <h3 className="text-sm font-semibold text-foreground">
                {t("apiKeys.securityTitle")}
              </h3>
              <ValuePill
                tone={keyCount > 0 ? "success" : "warning"}
                dot
                pulse={keyCount > 0}
              >
                {keyCount > 0
                  ? t("apiKeys.authEnabled")
                  : t("apiKeys.authDisabled")}
              </ValuePill>
              <ValuePill
                tone={enabledPortalsCount > 0 ? "primary" : "neutral"}
                count={`${enabledPortalsCount}/3`}
              >
                {t("apiKeys.portalsActiveLabel")}
              </ValuePill>
            </div>
            <p className="mt-1.5 text-xs leading-relaxed text-muted-foreground">
              {t("apiKeys.keyAuthNote")}
            </p>
          </div>
        </div>
        {keyCount === 0 ? (
          <Button size="sm" onClick={onCreateKey} className="shrink-0">
            <Plus className="size-3.5" />
            {t("apiKeys.createKey")}
          </Button>
        ) : null}
      </div>

      {/* Global Self-Service Account Permissions */}
      <KeyUsageAccountPermissions />

      {/* Three-Column Portals Deck */}
      <div className="ak-portals-grid">
        {/* Usage Self-Service Portal */}
        <div
          className="ak-portal-card"
          data-active={publicUsagePageEnabled ? "true" : undefined}
        >
          <div className="space-y-3">
            <div className="flex items-start gap-2.5">
              <span className="ak-portal-icon" aria-hidden="true">
                <BarChart3 className="size-4" />
              </span>
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="text-[13.5px] font-semibold text-foreground">
                    {t("apiKeys.publicUsageTitle")}
                  </span>
                  <ValuePill
                    tone={publicUsagePageEnabled ? "success" : "neutral"}
                    dot={publicUsagePageEnabled}
                  >
                    {publicUsagePageEnabled
                      ? t("apiKeys.publicUsageEnabled")
                      : t("apiKeys.publicUsageDisabled")}
                  </ValuePill>
                </div>
                <p className="mt-1 text-xs leading-relaxed text-muted-foreground">
                  {t("apiKeys.publicUsageDesc")}
                </p>
              </div>
            </div>
            {publicUsagePageEnabled ? (
              <div className="ak-key-capsule w-full">
                <code
                  className="min-w-0 flex-1 truncate font-mono text-[11.5px] text-foreground"
                  title={keyUsageUrl}
                >
                  {keyUsageUrl}
                </code>
                <Button
                  variant="ghost"
                  size="icon-xs"
                  onClick={() => void onCopy(keyUsageUrl, "portal-usage")}
                  title={t("apiKeys.publicUsageCopyUrl")}
                  aria-label={t("apiKeys.publicUsageCopyUrl")}
                >
                  {copiedToken === "portal-usage" ? (
                    <Check className="size-3.5 text-emerald-600 dark:text-emerald-400" />
                  ) : (
                    <Copy className="size-3.5" />
                  )}
                </Button>
              </div>
            ) : null}
          </div>
          <div className="ak-portal-footer">
            <div className="flex items-center gap-2">
              {publicUsagePageEnabled ? (
                <a
                  href={keyUsageUrl}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="inline-flex items-center gap-1 text-xs font-semibold text-primary hover:underline"
                >
                  <ExternalLink className="size-3.5" />
                  {t("apiKeys.publicUsageOpen")}
                </a>
              ) : null}
            </div>
            <Button
              variant={publicUsagePageEnabled ? "outline" : "default"}
              size="sm"
              className="shrink-0"
              onClick={() => void onTogglePublicUsagePage()}
              disabled={savingPublicUsagePage}
            >
              {publicUsagePageEnabled ? (
                <EyeOff className="size-3.5" />
              ) : (
                <Eye className="size-3.5" />
              )}
              {savingPublicUsagePage
                ? t("common.saving")
                : publicUsagePageEnabled
                  ? t("apiKeys.disablePublicUsage")
                  : t("apiKeys.enablePublicUsage")}
            </Button>
          </div>
        </div>

        {/* Image Studio Portal */}
        <div
          className="ak-portal-card"
          data-active={publicImageStudioPageEnabled ? "true" : undefined}
        >
          <div className="space-y-3">
            <div className="flex items-start gap-2.5">
              <span className="ak-portal-icon" aria-hidden="true">
                <Sparkles className="size-4" />
              </span>
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="text-[13.5px] font-semibold text-foreground">
                    {t("apiKeys.publicImageStudioTitle")}
                  </span>
                  <ValuePill
                    tone={publicImageStudioPageEnabled ? "success" : "neutral"}
                    dot={publicImageStudioPageEnabled}
                  >
                    {publicImageStudioPageEnabled
                      ? t("apiKeys.publicImageStudioEnabled")
                      : t("apiKeys.publicImageStudioDisabled")}
                  </ValuePill>
                </div>
                <p className="mt-1 text-xs leading-relaxed text-muted-foreground">
                  {t("apiKeys.publicImageStudioDesc")}
                </p>
              </div>
            </div>
            {publicImageStudioPageEnabled ? (
              <div className="ak-key-capsule w-full">
                <code
                  className="min-w-0 flex-1 truncate font-mono text-[11.5px] text-foreground"
                  title={imageStudioUrl}
                >
                  {imageStudioUrl}
                </code>
                <Button
                  variant="ghost"
                  size="icon-xs"
                  onClick={() => void onCopy(imageStudioUrl, "portal-image")}
                  title={t("apiKeys.publicUsageCopyUrl")}
                  aria-label={t("apiKeys.publicUsageCopyUrl")}
                >
                  {copiedToken === "portal-image" ? (
                    <Check className="size-3.5 text-emerald-600 dark:text-emerald-400" />
                  ) : (
                    <Copy className="size-3.5" />
                  )}
                </Button>
              </div>
            ) : null}
          </div>
          <div className="ak-portal-footer">
            <div className="flex items-center gap-2">
              {publicImageStudioPageEnabled ? (
                <a
                  href={imageStudioUrl}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="inline-flex items-center gap-1 text-xs font-semibold text-primary hover:underline"
                >
                  <ExternalLink className="size-3.5" />
                  {t("apiKeys.publicUsageOpen")}
                </a>
              ) : null}
            </div>
            <Button
              variant={publicImageStudioPageEnabled ? "outline" : "default"}
              size="sm"
              className="shrink-0"
              onClick={() => void onTogglePublicImageStudioPage()}
              disabled={savingPublicImageStudioPage}
            >
              {publicImageStudioPageEnabled ? (
                <EyeOff className="size-3.5" />
              ) : (
                <Eye className="size-3.5" />
              )}
              {savingPublicImageStudioPage
                ? t("common.saving")
                : publicImageStudioPageEnabled
                  ? t("apiKeys.disablePublicImageStudio")
                  : t("apiKeys.enablePublicImageStudio")}
            </Button>
          </div>
        </div>

        {/* Account Self-Service Portal */}
        <div
          className="ak-portal-card"
          data-active={publicAccountPortalPageEnabled ? "true" : undefined}
        >
          <div className="space-y-3">
            <div className="flex items-start gap-2.5">
              <span className="ak-portal-icon" aria-hidden="true">
                <UserPlus className="size-4" />
              </span>
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="text-[13.5px] font-semibold text-foreground">
                    {t("apiKeys.publicAccountPortalTitle")}
                  </span>
                  <ValuePill
                    tone={
                      publicAccountPortalPageEnabled ? "success" : "neutral"
                    }
                    dot={publicAccountPortalPageEnabled}
                  >
                    {publicAccountPortalPageEnabled
                      ? t("apiKeys.publicAccountPortalEnabled")
                      : t("apiKeys.publicAccountPortalDisabled")}
                  </ValuePill>
                </div>
                <p className="mt-1 text-xs leading-relaxed text-muted-foreground">
                  {t("apiKeys.publicAccountPortalDesc")}
                </p>
              </div>
            </div>
            {publicAccountPortalPageEnabled ? (
              <div className="ak-key-capsule w-full">
                <code
                  className="min-w-0 flex-1 truncate font-mono text-[11.5px] text-foreground"
                  title={accountPortalUrl}
                >
                  {accountPortalUrl}
                </code>
                <Button
                  variant="ghost"
                  size="icon-xs"
                  onClick={() =>
                    void onCopy(accountPortalUrl, "portal-account")
                  }
                  title={t("apiKeys.publicUsageCopyUrl")}
                  aria-label={t("apiKeys.publicUsageCopyUrl")}
                >
                  {copiedToken === "portal-account" ? (
                    <Check className="size-3.5 text-emerald-600 dark:text-emerald-400" />
                  ) : (
                    <Copy className="size-3.5" />
                  )}
                </Button>
              </div>
            ) : null}
          </div>
          <div className="ak-portal-footer">
            <div className="flex flex-wrap items-center gap-3">
              {publicAccountPortalPageEnabled ? (
                <a
                  href={accountPortalUrl}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="inline-flex items-center gap-1 text-xs font-semibold text-primary hover:underline"
                >
                  <ExternalLink className="size-3.5" />
                  {t("apiKeys.publicUsageOpen")}
                </a>
              ) : null}
              <Link
                to="/accounts?pending=1"
                className="inline-flex items-center gap-1 text-xs font-semibold text-primary hover:underline"
              >
                <ClipboardCheck className="size-3.5" />
                {t("apiKeys.publicAccountPortalReview")}
              </Link>
            </div>
            <Button
              variant={publicAccountPortalPageEnabled ? "outline" : "default"}
              size="sm"
              className="shrink-0"
              onClick={() => void onTogglePublicAccountPortalPage()}
              disabled={savingPublicAccountPortalPage}
            >
              {publicAccountPortalPageEnabled ? (
                <EyeOff className="size-3.5" />
              ) : (
                <Eye className="size-3.5" />
              )}
              {savingPublicAccountPortalPage
                ? t("common.saving")
                : publicAccountPortalPageEnabled
                  ? t("apiKeys.disablePublicAccountPortal")
                  : t("apiKeys.enablePublicAccountPortal")}
            </Button>
          </div>
        </div>
      </div>
    </div>
  );
}
