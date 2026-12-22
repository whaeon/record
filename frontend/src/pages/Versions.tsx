import { useCallback, useEffect, useState, type FormEvent } from "react"
import {
  Archive,
  CheckCircle2,
  GitBranch,
  History,
  Layers,
  Loader2,
  Pencil,
  Plus,
  RefreshCw,
  Rocket,
  RotateCcw,
  ShieldAlert,
} from "lucide-react"
import { toast } from "sonner"
import {
  APP_VERSION,
  archiveAppVersion,
  checkVersion,
  createAppVersion,
  listAppVersions,
  publishAppVersion,
  updateAppVersion,
  type AppVersion,
  type AppVersionApp,
  type AppVersionPlatform,
  type AppVersionStatus,
  type VersionCheckResult,
} from "@/api/versions"
import { EmptyState } from "@/components/empty-state"
import { PageHeader } from "@/components/page-header"
import { ListSkeleton } from "@/components/skeletons"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select } from "@/components/ui/select"
import { Textarea } from "@/components/ui/textarea"
import { ApiError } from "@/lib/http"
import { errorMessage, toastApiError } from "@/lib/notify"

const APP_OPTIONS = [
  { value: "web", label: "Web 客户端" },
  { value: "miniprogram", label: "微信小程序" },
]

const PLATFORM_OPTIONS = [
  { value: "web", label: "Web" },
  { value: "wechat", label: "微信" },
]

const APP_FILTERS = [{ value: "", label: "全部应用" }, ...APP_OPTIONS]
const PLATFORM_FILTERS = [{ value: "", label: "全部平台" }, ...PLATFORM_OPTIONS]
const STATUS_FILTERS = [
  { value: "", label: "全部状态" },
  { value: "active", label: "当前生效" },
  { value: "draft", label: "草稿" },
  { value: "archived", label: "已归档" },
]

function appLabel(value: AppVersionApp): string {
  return value === "miniprogram" ? "微信小程序" : "Web 客户端"
}

function platformLabel(value: AppVersionPlatform): string {
  return value === "wechat" ? "微信" : "Web"
}

function statusLabel(value: AppVersionStatus): string {
  if (value === "active") return "当前生效"
  if (value === "draft") return "草稿"
  return "已归档"
}

function fmtTime(iso: string): string {
  if (!iso) return "—"
  return iso.replace("T", " ").slice(0, 16)
}

function versionError(err: unknown, fallback: string): string {
  if (err instanceof ApiError && err.body && typeof err.body === "object") {
    const code = (err.body as { code?: string }).code
    if (code === "version_conflict") return "该应用与平台下已存在相同版本号"
    if (code === "invalid_params") return errorMessage(err, "版本参数不合法")
  }
  return errorMessage(err, fallback)
}

function StatusBadge({ status }: { status: AppVersionStatus }) {
  const tone =
    status === "active"
      ? "bg-success/10 text-success"
      : status === "draft"
        ? "bg-info/10 text-info"
        : "bg-[var(--ui-surface-subtle)] text-muted-foreground"
  return (
    <span className={`inline-flex shrink-0 items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium ${tone}`}>
      <span
        className={`size-1.5 rounded-full ${
          status === "active" ? "bg-success" : status === "draft" ? "bg-info" : "bg-muted-foreground/50"
        }`}
      />
      {statusLabel(status)}
    </span>
  )
}

export default function VersionsPage() {
  const [versions, setVersions] = useState<AppVersion[]>([])
  const [loading, setLoading] = useState(true)
  const [appFilter, setAppFilter] = useState("")
  const [platformFilter, setPlatformFilter] = useState("")
  const [statusFilter, setStatusFilter] = useState("")
  const [webCheck, setWebCheck] = useState<VersionCheckResult | null>(null)

  const [createOpen, setCreateOpen] = useState(false)
  const [createApp, setCreateApp] = useState<AppVersionApp>("web")
  const [createPlatform, setCreatePlatform] = useState<AppVersionPlatform>("web")
  const [createVersion, setCreateVersion] = useState("")
  const [createBuild, setCreateBuild] = useState("0")
  const [createMinSupported, setCreateMinSupported] = useState("")
  const [createApiCompat, setCreateApiCompat] = useState("1")
  const [createForceUpdate, setCreateForceUpdate] = useState(false)
  const [createNotes, setCreateNotes] = useState("")
  const [createError, setCreateError] = useState("")
  const [creating, setCreating] = useState(false)

  const [editTarget, setEditTarget] = useState<AppVersion | null>(null)
  const [editBuild, setEditBuild] = useState("0")
  const [editMinSupported, setEditMinSupported] = useState("")
  const [editApiCompat, setEditApiCompat] = useState("0")
  const [editForceUpdate, setEditForceUpdate] = useState(false)
  const [editNotes, setEditNotes] = useState("")
  const [editError, setEditError] = useState("")
  const [savingEdit, setSavingEdit] = useState(false)
  const [busyId, setBusyId] = useState<number | null>(null)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const [list, check] = await Promise.all([
        listAppVersions({ app: appFilter, platform: platformFilter, status: statusFilter }),
        checkVersion("web", "web", APP_VERSION).catch(() => null),
      ])
      setVersions(list)
      setWebCheck(check)
    } catch (err) {
      toastApiError(err, "加载版本列表失败")
    } finally {
      setLoading(false)
    }
  }, [appFilter, platformFilter, statusFilter])

  useEffect(() => {
    const timer = window.setTimeout(() => void load(), 0)
    return () => window.clearTimeout(timer)
  }, [load])

  function openCreate() {
    setCreateApp("web")
    setCreatePlatform("web")
    setCreateVersion("")
    setCreateBuild("0")
    setCreateMinSupported("")
    setCreateApiCompat("1")
    setCreateForceUpdate(false)
    setCreateNotes("")
    setCreateError("")
    setCreateOpen(true)
  }

  function updateCreateApp(next: AppVersionApp) {
    setCreateApp(next)
    setCreatePlatform(next === "miniprogram" ? "wechat" : "web")
  }

  async function onCreate(e: FormEvent) {
    e.preventDefault()
    setCreateError("")
    const build = Number(createBuild)
    const apiCompat = Number(createApiCompat)
    if (!Number.isInteger(build) || build < 0) {
      setCreateError("构建号必须是非负整数")
      return
    }
    if (!Number.isInteger(apiCompat) || apiCompat < 0) {
      setCreateError("API 兼容版本必须是非负整数")
      return
    }
    setCreating(true)
    try {
      const created = await createAppVersion({
        app: createApp,
        platform: createPlatform,
        version: createVersion.trim(),
        build,
        min_supported_version: createMinSupported.trim(),
        api_compat_version: apiCompat,
        force_update: createForceUpdate,
        release_notes: createNotes.trim(),
      })
      setCreateOpen(false)
      toast.success(`已创建 v${created.version} 草稿`)
      await load()
    } catch (err) {
      setCreateError(versionError(err, "创建版本草稿失败"))
    } finally {
      setCreating(false)
    }
  }

  function openEdit(v: AppVersion) {
    setEditTarget(v)
    setEditBuild(String(v.build))
    setEditMinSupported(v.min_supported_version)
    setEditApiCompat(String(v.api_compat_version))
    setEditForceUpdate(v.force_update)
    setEditNotes(v.release_notes)
    setEditError("")
  }

  async function onEdit(e: FormEvent) {
    e.preventDefault()
    if (!editTarget) return
    setEditError("")
    const build = Number(editBuild)
    const apiCompat = Number(editApiCompat)
    if (!Number.isInteger(build) || build < 0) {
      setEditError("构建号必须是非负整数")
      return
    }
    if (!Number.isInteger(apiCompat) || apiCompat < 0) {
      setEditError("API 兼容版本必须是非负整数")
      return
    }
    setSavingEdit(true)
    try {
      await updateAppVersion(editTarget.id, {
        build,
        min_supported_version: editMinSupported.trim(),
        api_compat_version: apiCompat,
        force_update: editForceUpdate,
        release_notes: editNotes.trim(),
      })
      setEditTarget(null)
      toast.success("版本信息已保存")
      await load()
    } catch (err) {
      setEditError(versionError(err, "保存版本失败"))
    } finally {
      setSavingEdit(false)
    }
  }

  async function onPublish(v: AppVersion) {
    setBusyId(v.id)
    try {
      const updated = await publishAppVersion(v.id)
      toast.success(
        v.status === "archived"
          ? `已回滚到 v${updated.version}`
          : `已发布 v${updated.version} 为当前生效版本`,
      )
      await load()
    } catch (err) {
      toastApiError(err, "发布版本失败")
    } finally {
      setBusyId(null)
    }
  }

  async function onArchive(v: AppVersion) {
    setBusyId(v.id)
    try {
      await archiveAppVersion(v.id)
      toast.success(`已归档 v${v.version}`)
      await load()
    } catch (err) {
      toastApiError(err, "归档版本失败")
    } finally {
      setBusyId(null)
    }
  }

  function renderActions(v: AppVersion) {
    const busy = busyId === v.id
    return (
      <div className="flex flex-wrap items-center gap-1.5 xl:flex-nowrap xl:justify-end">
        {v.status !== "active" ? (
          <Button type="button" size="xs" onClick={() => void onPublish(v)} disabled={busy}>
            {busy ? <Loader2 className="animate-spin" /> : v.status === "archived" ? <RotateCcw /> : <Rocket />}
            {v.status === "archived" ? "回滚" : "发布"}
          </Button>
        ) : null}
        <Button type="button" variant="outline" size="xs" onClick={() => openEdit(v)} disabled={busy}>
          <Pencil />
          编辑
        </Button>
        {v.status !== "archived" ? (
          <Button type="button" variant="outline" size="xs" onClick={() => void onArchive(v)} disabled={busy}>
            <Archive />
            归档
          </Button>
        ) : null}
      </div>
    )
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-hidden max-md:gap-3">
      <PageHeader
        icon={Layers}
        title="版本管理"
        description="登记 Web 与小程序客户端版本、兼容下限与强制更新策略；草稿不影响线上检查，同一应用/平台仅一个生效版本。"
        actions={
          <>
            <Button type="button" variant="outline" size="sm" onClick={() => void load()} disabled={loading}>
              <RefreshCw className={loading ? "animate-spin" : ""} />
              刷新
            </Button>
            <Button type="button" size="sm" onClick={openCreate}>
              <Plus />
              新建草稿
            </Button>
          </>
        }
        className="shrink-0"
      />

      <div className="grid shrink-0 gap-3 rounded-[20px] border border-border bg-card p-4 backdrop-blur-xl shadow-[var(--gx-shadow-xs)] md:grid-cols-[minmax(0,1fr)_auto] md:items-center">
        <div className="flex min-w-0 items-start gap-3">
          <span className="site-glass-soft grid size-9 shrink-0 place-items-center rounded-full text-foreground">
            <GitBranch className="size-4" />
          </span>
          <div className="min-w-0">
            <div className="text-sm font-medium">当前 Web 客户端版本</div>
            <p className="mt-0.5 text-xs leading-5 text-muted-foreground">
              前端构建版本 <span className="font-mono text-foreground">v{APP_VERSION}</span>
              {webCheck?.has_active
                ? ` · 线上生效 v${webCheck.latest_version} · ${
                    !webCheck.compatible
                      ? "低于最低兼容版本"
                      : webCheck.update_required
                        ? "需要更新"
                        : webCheck.update_available
                          ? "有可用更新"
                          : "已是最新"
                  }`
                : " · 尚未登记生效版本"}
            </p>
          </div>
        </div>
        <span
          className={[
            "inline-flex h-9 shrink-0 items-center justify-center gap-2 rounded-full border px-4 text-xs font-medium",
            !webCheck?.has_active
              ? "border-border bg-[var(--ui-surface-subtle)] text-muted-foreground"
              : !webCheck.compatible
                ? "border-error/25 bg-error/10 text-error"
                : webCheck.update_available
                  ? "border-warning/25 bg-warning/10 text-warning"
                  : "border-success/25 bg-success/10 text-success",
          ].join(" ")}
        >
          {!webCheck?.has_active ? (
            <History className="size-3.5" />
          ) : !webCheck.compatible ? (
            <ShieldAlert className="size-3.5" />
          ) : webCheck.update_required ? (
            <Rocket className="size-3.5" />
          ) : (
            <CheckCircle2 className="size-3.5" />
          )}
          {!webCheck?.has_active
            ? "未发布"
            : !webCheck.compatible
              ? "不兼容"
              : webCheck.update_required
                ? "需更新"
                : webCheck.update_available
                  ? "有更新"
                  : "最新"}
        </span>
      </div>

      <div className="flex shrink-0 flex-wrap items-center gap-2 rounded-[18px] border border-border bg-card px-3 py-2.5 backdrop-blur-xl shadow-[var(--gx-shadow-xs)]">
        <Select
          size="sm"
          width="auto"
          value={appFilter}
          onChange={setAppFilter}
          options={APP_FILTERS}
          aria-label="应用筛选"
        />
        <Select
          size="sm"
          width="auto"
          value={platformFilter}
          onChange={setPlatformFilter}
          options={PLATFORM_FILTERS}
          aria-label="平台筛选"
        />
        <Select
          size="sm"
          width="auto"
          value={statusFilter}
          onChange={setStatusFilter}
          options={STATUS_FILTERS}
          aria-label="状态筛选"
        />
        <span className="ml-auto text-[11px] text-muted-foreground">共 {versions.length} 个版本</span>
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto pb-4 max-md:flex-none max-md:overflow-visible">
        {loading && versions.length === 0 ? (
          <div className="rounded-[20px] border border-border bg-card p-4 backdrop-blur-xl">
            <ListSkeleton rows={5} />
          </div>
        ) : versions.length === 0 ? (
          <EmptyState
            icon={Layers}
            title="没有符合条件的版本"
            description="调整筛选条件，或者登记一个新的客户端版本草稿。"
            action={
              <Button type="button" size="sm" onClick={openCreate}>
                <Plus />
                新建草稿
              </Button>
            }
          />
        ) : (
          <div className="overflow-hidden rounded-[20px] border border-border bg-card backdrop-blur-xl shadow-[var(--gx-shadow-xs)]">
            <div className="hidden overflow-x-auto xl:block">
              <table className="w-full min-w-[960px] table-fixed text-sm">
                <colgroup>
                  <col />
                  <col className="w-[150px]" />
                  <col className="w-[170px]" />
                  <col className="w-[100px]" />
                  <col className="w-[150px]" />
                  <col className="w-[220px]" />
                </colgroup>
                <thead className="border-b border-border bg-[var(--ui-surface-subtle)] text-left font-mono text-[10px] tracking-[0.08em] text-muted-foreground uppercase">
                  <tr>
                    <th className="px-4 py-2 font-medium">应用 / 发布说明</th>
                    <th className="px-4 py-2 font-medium">版本 / 构建</th>
                    <th className="px-4 py-2 font-medium">兼容要求</th>
                    <th className="px-4 py-2 font-medium">状态</th>
                    <th className="px-4 py-2 font-medium">发布时间</th>
                    <th className="px-4 py-2 text-right font-medium">操作</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-border">
                  {versions.map((v) => (
                    <tr key={v.id} className="transition-colors hover:bg-[var(--ui-surface-subtle)]">
                      <td className="px-4 py-3">
                        <div className="min-w-0">
                          <div className="flex min-w-0 items-center gap-2 font-medium">
                            <span className="truncate">{appLabel(v.app)}</span>
                            <span className="shrink-0 rounded-full border border-border bg-[var(--ui-surface-subtle)] px-2 py-0.5 text-[10px] font-normal text-muted-foreground">
                              {platformLabel(v.platform)}
                            </span>
                          </div>
                          <div className="mt-1 truncate text-[11px] text-muted-foreground">
                            {v.release_notes || "暂无发布说明"}
                          </div>
                        </div>
                      </td>
                      <td className="px-4 py-3">
                        <div className="font-mono text-sm font-medium">v{v.version}</div>
                        <div className="mt-0.5 font-mono text-[11px] text-muted-foreground">
                          build {v.build} · api {v.api_compat_version}
                        </div>
                      </td>
                      <td className="px-4 py-3">
                        <div className="font-mono text-xs">
                          {v.min_supported_version ? `≥ v${v.min_supported_version}` : "不限最低版本"}
                        </div>
                        {v.force_update ? (
                          <span className="mt-1 inline-flex items-center gap-1 rounded-full bg-warning/10 px-2 py-0.5 text-[10px] font-medium text-warning">
                            <ShieldAlert className="size-3" />
                            强制更新
                          </span>
                        ) : null}
                      </td>
                      <td className="px-4 py-3">
                        <StatusBadge status={v.status} />
                      </td>
                      <td className="px-4 py-3 text-xs whitespace-nowrap tabular-nums text-muted-foreground">
                        {v.published_at ? fmtTime(v.published_at) : "尚未发布"}
                      </td>
                      <td className="px-4 py-3">{renderActions(v)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>

            <div className="divide-y divide-border xl:hidden">
              {versions.map((v) => (
                <div key={v.id} className="grid gap-2.5 px-4 py-3 transition-colors hover:bg-[var(--ui-surface-subtle)]">
                  <div className="flex min-w-0 items-start gap-3">
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                        <span className="font-medium">{appLabel(v.app)}</span>
                        <span className="rounded-full border border-border bg-[var(--ui-surface-subtle)] px-2 py-0.5 text-[10px] text-muted-foreground">
                          {platformLabel(v.platform)}
                        </span>
                        <span className="font-mono text-sm font-medium">v{v.version}</span>
                      </div>
                      <div className="mt-1 font-mono text-[11px] text-muted-foreground">
                        build {v.build} · api {v.api_compat_version} ·{" "}
                        {v.min_supported_version ? `最低兼容 v${v.min_supported_version}` : "不限最低版本"}
                      </div>
                    </div>
                    <StatusBadge status={v.status} />
                  </div>
                  {v.release_notes ? (
                    <p className="line-clamp-2 text-xs leading-5 text-muted-foreground">{v.release_notes}</p>
                  ) : null}
                  <div className="flex flex-wrap items-center gap-2 text-[11px] text-muted-foreground">
                    {v.force_update ? (
                      <span className="inline-flex items-center gap-1 rounded-full bg-warning/10 px-2 py-0.5 font-medium text-warning">
                        <ShieldAlert className="size-3" />
                        强制更新
                      </span>
                    ) : null}
                    <span>{v.published_at ? `发布于 ${fmtTime(v.published_at)}` : "尚未发布"}</span>
                  </div>
                  {renderActions(v)}
                </div>
              ))}
            </div>
          </div>
        )}
      </div>

      <Dialog open={createOpen} onOpenChange={(open) => !creating && setCreateOpen(open)}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>新建版本草稿</DialogTitle>
            <DialogDescription>
              草稿不会影响客户端检查结果；发布后会成为该应用/平台的唯一生效版本。
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={onCreate} className="grid gap-4">
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="grid gap-2">
                <Label className="text-xs text-muted-foreground">应用</Label>
                <Select
                  value={createApp}
                  onChange={(v) => updateCreateApp(v as AppVersionApp)}
                  options={APP_OPTIONS}
                  aria-label="应用"
                />
              </div>
              <div className="grid gap-2">
                <Label className="text-xs text-muted-foreground">平台</Label>
                <Select
                  value={createPlatform}
                  onChange={(v) => setCreatePlatform(v as AppVersionPlatform)}
                  options={PLATFORM_OPTIONS}
                  aria-label="平台"
                />
              </div>
            </div>
            <div className="grid gap-3 sm:grid-cols-[1.2fr_.8fr]">
              <div className="grid gap-2">
                <Label htmlFor="version-create-number" className="text-xs text-muted-foreground">
                  语义化版本
                </Label>
                <Input
                  id="version-create-number"
                  value={createVersion}
                  onChange={(e) => setCreateVersion(e.target.value)}
                  placeholder="例如 1.0.0"
                  autoComplete="off"
                  required
                />
              </div>
              <div className="grid gap-2">
                <Label htmlFor="version-create-build" className="text-xs text-muted-foreground">
                  构建号
                </Label>
                <Input
                  id="version-create-build"
                  type="number"
                  min={0}
                  value={createBuild}
                  onChange={(e) => setCreateBuild(e.target.value)}
                  required
                />
              </div>
            </div>
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="grid gap-2">
                <Label htmlFor="version-create-min" className="text-xs text-muted-foreground">
                  最低兼容版本（可选）
                </Label>
                <Input
                  id="version-create-min"
                  value={createMinSupported}
                  onChange={(e) => setCreateMinSupported(e.target.value)}
                  placeholder="例如 1.0.0"
                  autoComplete="off"
                />
              </div>
              <div className="grid gap-2">
                <Label htmlFor="version-create-api" className="text-xs text-muted-foreground">
                  API 兼容版本
                </Label>
                <Input
                  id="version-create-api"
                  type="number"
                  min={0}
                  value={createApiCompat}
                  onChange={(e) => setCreateApiCompat(e.target.value)}
                  required
                />
              </div>
            </div>
            <label className="flex items-center justify-between gap-3 rounded-xl border border-border bg-[var(--ui-surface-subtle)] px-3 py-2.5">
              <span className="min-w-0">
                <span className="block text-xs font-medium">强制更新</span>
                <span className="block text-[11px] text-muted-foreground">
                  低于最新版本的客户端必须更新后才能继续使用
                </span>
              </span>
              <input
                type="checkbox"
                checked={createForceUpdate}
                onChange={(e) => setCreateForceUpdate(e.target.checked)}
                className="size-4 shrink-0 accent-[var(--ui-brand)]"
              />
            </label>
            <div className="grid gap-2">
              <Label htmlFor="version-create-notes" className="text-xs text-muted-foreground">
                发布说明
              </Label>
              <Textarea
                id="version-create-notes"
                value={createNotes}
                onChange={(e) => setCreateNotes(e.target.value)}
                placeholder="本次更新内容、修复项或升级注意事项"
                rows={3}
              />
            </div>
            {createError ? (
              <p className="rounded-2xl border border-error/25 bg-error/10 px-3.5 py-2.5 text-xs leading-5 text-error" role="alert">
                {createError}
              </p>
            ) : null}
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setCreateOpen(false)} disabled={creating}>
                取消
              </Button>
              <Button type="submit" disabled={creating}>
                {creating ? <Loader2 className="animate-spin" /> : <Plus />}
                创建草稿
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <Dialog open={editTarget !== null} onOpenChange={(open) => !savingEdit && !open && setEditTarget(null)}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>编辑版本</DialogTitle>
            <DialogDescription>
              {editTarget
                ? `${appLabel(editTarget.app)} · ${platformLabel(editTarget.platform)} · v${editTarget.version}；可调整构建号、最低兼容版本、强制更新与发布说明。`
                : ""}
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={onEdit} className="grid gap-4">
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="grid gap-2">
                <Label htmlFor="version-edit-build" className="text-xs text-muted-foreground">
                  构建号
                </Label>
                <Input
                  id="version-edit-build"
                  type="number"
                  min={0}
                  value={editBuild}
                  onChange={(e) => setEditBuild(e.target.value)}
                  required
                />
              </div>
              <div className="grid gap-2">
                <Label htmlFor="version-edit-api" className="text-xs text-muted-foreground">
                  API 兼容版本
                </Label>
                <Input
                  id="version-edit-api"
                  type="number"
                  min={0}
                  value={editApiCompat}
                  onChange={(e) => setEditApiCompat(e.target.value)}
                  required
                />
              </div>
            </div>
            <div className="grid gap-2">
              <Label htmlFor="version-edit-min" className="text-xs text-muted-foreground">
                最低兼容版本（留空表示不限制）
              </Label>
              <Input
                id="version-edit-min"
                value={editMinSupported}
                onChange={(e) => setEditMinSupported(e.target.value)}
                placeholder="例如 1.0.0"
                autoComplete="off"
              />
            </div>
            <label className="flex items-center justify-between gap-3 rounded-xl border border-border bg-[var(--ui-surface-subtle)] px-3 py-2.5">
              <span className="min-w-0">
                <span className="block text-xs font-medium">强制更新</span>
                <span className="block text-[11px] text-muted-foreground">
                  低于该版本的客户端将被要求更新
                </span>
              </span>
              <input
                type="checkbox"
                checked={editForceUpdate}
                onChange={(e) => setEditForceUpdate(e.target.checked)}
                className="size-4 shrink-0 accent-[var(--ui-brand)]"
              />
            </label>
            <div className="grid gap-2">
              <Label htmlFor="version-edit-notes" className="text-xs text-muted-foreground">
                发布说明
              </Label>
              <Textarea
                id="version-edit-notes"
                value={editNotes}
                onChange={(e) => setEditNotes(e.target.value)}
                rows={4}
              />
            </div>
            {editError ? (
              <p className="rounded-2xl border border-error/25 bg-error/10 px-3.5 py-2.5 text-xs leading-5 text-error" role="alert">
                {editError}
              </p>
            ) : null}
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setEditTarget(null)} disabled={savingEdit}>
                取消
              </Button>
              <Button type="submit" disabled={savingEdit}>
                {savingEdit ? <Loader2 className="animate-spin" /> : null}
                保存修改
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  )
}
