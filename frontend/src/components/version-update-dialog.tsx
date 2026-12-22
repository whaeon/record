import { useState } from "react"
import { RefreshCw, Sparkles, X } from "lucide-react"
import type { VersionCheckResult } from "@/api/versions"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"

// VersionUpdateDialog warns when the current client is below the active minimum
// supported version or the active release forces an update. It stays dismissible
// so an administrator can still open /versions to roll back a bad release.
export function VersionUpdateDialog({ check }: { check: VersionCheckResult | null }) {
  const [dismissedKey, setDismissedKey] = useState<string | null>(null)
  const key = check
    ? `${check.app}|${check.platform}|${check.latest_version}|${check.current_version}|${check.update_required}`
    : ""

  if (!check || !check.has_active || !check.update_required || dismissedKey === key) return null
  const forced = check.force_update || !check.compatible
  return (
    <AlertDialog open onOpenChange={(open) => !open && setDismissedKey(key)}>
      <AlertDialogContent className="sm:max-w-md">
        <AlertDialogHeader>
          <AlertDialogTitle>{forced ? "当前版本需要更新" : "发现新版本"}</AlertDialogTitle>
          <AlertDialogDescription>
            当前版本 v{check.current_version}，最新版本 v{check.latest_version}
            {check.min_supported_version ? `，最低兼容版本 v${check.min_supported_version}` : ""}。
            {!check.compatible ? " 当前版本低于最低兼容版本，请更新后继续使用。" : ""}
          </AlertDialogDescription>
        </AlertDialogHeader>
        {check.release_notes ? (
          <div className="max-h-48 overflow-y-auto rounded-xl border border-border bg-[var(--ui-surface-subtle)] p-3 text-xs leading-5 whitespace-pre-wrap text-muted-foreground">
            {check.release_notes}
          </div>
        ) : null}
        <AlertDialogFooter>
          <AlertDialogCancel onClick={() => setDismissedKey(key)}>暂不更新</AlertDialogCancel>
          <AlertDialogAction
            onClick={() => window.location.reload()}
            className="w-full sm:w-auto"
          >
            <RefreshCw />
            重新加载
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

// VersionUpdateBanner is the non-blocking hint for compatible clients that
// merely have a newer optional release available.
export function VersionUpdateBanner({
  check,
  onDismiss,
}: {
  check: VersionCheckResult | null
  onDismiss: () => void
}) {
  if (!check || !check.has_active || !check.update_available || check.update_required) return null
  const notes = check.release_notes.replace(/\s+/g, " ").trim()
  return (
    <div className="flex shrink-0 items-center gap-2 border-b border-border bg-info/10 px-3 py-1.5 text-[11px] text-info md:px-5">
      <Sparkles className="size-3.5 shrink-0" />
      <span className="min-w-0 flex-1 truncate">
        发现新版本 v{check.latest_version}（当前 v{check.current_version}）
        {notes ? ` · ${notes}` : ""}
      </span>
      <Button
        type="button"
        variant="ghost"
        size="xs"
        className="shrink-0 text-info hover:bg-info/15 hover:text-info"
        onClick={() => window.location.reload()}
      >
        刷新
      </Button>
      <Button
        type="button"
        variant="ghost"
        size="icon-xs"
        className="shrink-0 text-info hover:bg-info/15 hover:text-info"
        onClick={onDismiss}
        aria-label="关闭更新提示"
      >
        <X />
      </Button>
    </div>
  )
}
