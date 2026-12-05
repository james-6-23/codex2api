import { useTranslation } from "react-i18next";
import { Fingerprint, Loader2, Save } from "lucide-react";
import type { AccountGroup, AccountRow } from "../types";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Sheet,
  SheetBody,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import AccountQuickConfigForm, {
  useAccountQuickConfig,
} from "./AccountQuickConfigForm";

interface AccountQuickConfigSheetProps {
  account: AccountRow | null;
  groups: AccountGroup[];
  show: boolean;
  onClose: () => void;
  onSaved: () => void;
}

export default function AccountQuickConfigSheet({
  account,
  groups,
  show,
  onClose,
  onSaved,
}: AccountQuickConfigSheetProps) {
  const { t } = useTranslation();

  const controller = useAccountQuickConfig({
    account,
    active: show,
    includeFingerprint: true,
    includeHeaders: true,
    onSaved,
  });

  if (!account) return null;

  const handleSave = async () => {
    const ok = await controller.save();
    if (ok) {
      onClose();
    }
  };

  return (
    <Sheet
      open={show}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <SheetContent
        side="left"
        className="sm:w-[min(calc(100%-1.5rem),520px)] sm:max-w-[min(calc(100%-1.5rem),520px)]"
      >
        <SheetHeader>
          <div className="flex items-center gap-2">
            <div className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary ring-1 ring-primary/20">
              <Fingerprint className="size-4.5" />
            </div>
            <div className="min-w-0">
              <SheetTitle className="text-base font-bold text-foreground">
                {t("accounts.quickConfig.sheetTitle")}
              </SheetTitle>
              <SheetDescription className="truncate text-xs text-muted-foreground">
                {account.email || account.name || `ID ${account.id}`}
              </SheetDescription>
            </div>
          </div>
        </SheetHeader>

        <SheetBody className="space-y-5">
          <div className="rounded-xl border border-border/70 bg-gradient-to-r from-primary/5 via-muted/30 to-background p-3.5 shadow-2xs">
            <div className="flex items-center justify-between gap-2">
              <div className="min-w-0 space-y-0.5">
                <div className="truncate text-xs font-bold text-foreground">
                  {account.email || account.name || `ID ${account.id}`}
                </div>
                <div className="text-[11px] text-muted-foreground">
                  {t("accounts.quickConfig.accountMeta", { id: account.id, plan: account.plan_type || "Standard" })}
                </div>
              </div>
              <Badge variant="outline" className="font-mono text-xs font-semibold">
                {account.status || "active"}
              </Badge>
            </div>
          </div>

          <AccountQuickConfigForm
            account={account}
            groups={groups}
            controller={controller}
            includeFingerprint
            includeHeaders
          />
        </SheetBody>

        <SheetFooter>
          <Button
            variant="outline"
            onClick={onClose}
            disabled={controller.saving}
          >
            {t("common.cancel")}
          </Button>
          <Button
            onClick={() => void handleSave()}
            disabled={!controller.saveEnabled}
          >
            {controller.saving ? (
              <Loader2 className="size-4 animate-spin" />
            ) : (
              <Save className="size-4" />
            )}
            {t("accounts.quickConfig.saveConfig")}
          </Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  );
}
