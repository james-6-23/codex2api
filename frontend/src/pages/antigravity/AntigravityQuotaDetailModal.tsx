import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  CheckCircle2,
  CircleGauge,
  Settings2,
  ShieldCheck,
} from "lucide-react";
import type { AccountRow } from "../../types";
import Modal from "../../components/Modal";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  accountLabel,
  identityVerified,
  modelQuotaEntries,
  quotaUpdatedAt,
} from "../../lib/antigravityQuota";
import { formatRelativeTime } from "../../utils/time";
import {
  AntigravityModelQuotaList,
  AntigravityQuotaOverview,
} from "./AntigravityQuotaCells";
import {
  AccountAvatar,
  AntigravityAuthKindChip,
  AntigravityPermissionSection,
  AntigravityStateSection,
  AntigravitySyncWarning,
  PanelSection,
  type AntigravityStateProps,
} from "./AntigravityStatePanel";

/**
 * "额度与权限"宽版窗口:配额分组、状态与能力、Code Assist 权限、逐模型额度。
 * 使用分段标签将配额视图与权限/协议能力视图解耦，减少长滚动并可一键切回管理抽屉。
 */
export default function AntigravityQuotaDetailModal({
  account,
  onClose,
  onOpenManage,
  ...stateProps
}: AntigravityStateProps & {
  account: AccountRow | null;
  onClose: () => void;
  onOpenManage: () => void;
}) {
  const { t } = useTranslation();
  const [activeTab, setActiveTab] = useState<"quota" | "state">("quota");
  const isAPIKey = account?.antigravity_auth_kind === "api_key";
  const modelCount = account
    ? modelQuotaEntries(account.antigravity_quota, account.models).length
    : 0;
  const updatedAt = account ? quotaUpdatedAt(account.antigravity_quota) : "";

  useEffect(() => {
    setActiveTab(isAPIKey ? "state" : "quota");
  }, [account?.id, isAPIKey]);

  return (
    <Modal
      show={account !== null}
      title={
        account ? (
          <div className="flex min-w-0 items-center gap-3">
            <AccountAvatar account={account} size={38} />
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="truncate text-base font-semibold tracking-tight text-foreground">
                  {accountLabel(account)}
                </span>
                {identityVerified(account) ? (
                  <CheckCircle2
                    className="size-4 shrink-0 text-emerald-500"
                    aria-label={t("antigravity.verified")}
                  />
                ) : null}
                <span className="inline-flex items-center rounded-md border border-border/80 bg-muted/60 px-1.5 py-0.5 font-mono text-[11px] font-medium text-muted-foreground">
                  ID {account.id}
                </span>
                {account.plan_type ? (
                  <Badge
                    variant="outline"
                    className="h-5 rounded-md border-primary/25 bg-primary/8 px-1.5 text-[11px] font-semibold text-primary"
                  >
                    {account.plan_type}
                  </Badge>
                ) : null}
                <AntigravityAuthKindChip account={account} />
              </div>
              {account.name && account.email ? (
                <p className="mt-0.5 truncate text-xs font-normal text-muted-foreground">
                  {account.email}
                </p>
              ) : null}
            </div>
          </div>
        ) : (
          t("antigravity.quotaDetailTitle")
        )
      }
      onClose={onClose}
      contentClassName="sm:max-w-[840px]"
      bodyClassName="flex flex-col overflow-hidden p-0 sm:p-0"
      footer={
        <div className="flex w-full items-center justify-between gap-3">
          <span className="min-w-0 truncate text-xs text-muted-foreground">
            {!isAPIKey
              ? updatedAt
                ? t("antigravity.updatedAt", {
                    time: formatRelativeTime(updatedAt, { variant: "compact" }),
                  })
                : t("antigravity.quotaNotSynced")
              : null}
          </span>
          <div className="flex shrink-0 items-center gap-2">
            <Button variant="outline" onClick={onOpenManage}>
              <Settings2 className="size-4" />
              {t("antigravity.openManage")}
            </Button>
            <Button variant="outline" onClick={onClose}>
              {t("common.close")}
            </Button>
          </div>
        </div>
      }
    >
      {account ? (
        <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
          {!isAPIKey ? (
            <div className="flex shrink-0 items-center justify-between gap-3 border-b border-border/70 bg-muted/20 px-5 py-2.5 sm:px-6">
              <div className="inline-flex rounded-lg border border-border/70 bg-muted/50 p-0.5">
                <button
                  type="button"
                  onClick={() => setActiveTab("quota")}
                  className={`inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 text-xs font-semibold transition-all duration-150 ${
                    activeTab === "quota"
                      ? "bg-background text-foreground shadow-2xs ring-1 ring-border/60"
                      : "text-muted-foreground hover:text-foreground"
                  }`}
                >
                  <CircleGauge className="size-3.5" />
                  <span>{t("antigravity.quotaGroupsTitle")}</span>
                  <span className="rounded bg-muted px-1 py-0.2 font-mono text-[10px] text-muted-foreground">
                    {modelCount}
                  </span>
                </button>
                <button
                  type="button"
                  onClick={() => setActiveTab("state")}
                  className={`inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 text-xs font-semibold transition-all duration-150 ${
                    activeTab === "state"
                      ? "bg-background text-foreground shadow-2xs ring-1 ring-border/60"
                      : "text-muted-foreground hover:text-foreground"
                  }`}
                >
                  <ShieldCheck className="size-3.5" />
                  <span>{t("antigravity.quotaTabCapabilities")}</span>
                </button>
              </div>
              <Badge variant="secondary" className="hidden text-[11px] sm:inline-flex">
                {t("antigravity.modelsCount", { count: modelCount })}
              </Badge>
            </div>
          ) : null}

          <div className="min-h-0 flex-1 space-y-5 overflow-y-auto bg-muted/15 p-5 sm:p-6">
            <AntigravitySyncWarning account={account} />

            {!isAPIKey && activeTab === "quota" ? (
              <>
                <PanelSection
                  layout="wide"
                  title={t("antigravity.quotaGroupsTitle")}
                >
                  <div className="rounded-xl border border-border/75 bg-card p-4 shadow-2xs">
                    <AntigravityQuotaOverview account={account} />
                  </div>
                </PanelSection>

                <PanelSection
                  layout="wide"
                  title={t("antigravity.modelQuotaTitle")}
                  action={
                    <Badge variant="secondary">
                      {t("antigravity.modelsCount", { count: modelCount })}
                    </Badge>
                  }
                >
                  <AntigravityModelQuotaList account={account} variant="wide" />
                </PanelSection>
              </>
            ) : (
              <>
                {!isAPIKey ? (
                  <AntigravityPermissionSection account={account} layout="wide" />
                ) : null}
                <AntigravityStateSection {...stateProps} layout="wide" />
              </>
            )}
          </div>
        </div>
      ) : null}
    </Modal>
  );
}
