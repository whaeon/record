import { useCallback, useEffect, useState, type FormEvent } from "react"
import {
  CheckCircle2,
  KeyRound,
  Loader2,
  Pencil,
  Plus,
  RefreshCw,
  Search,
  ShieldCheck,
  Trash2,
  UserCheck,
  UserCog,
  UserX,
} from "lucide-react"
import { toast } from "sonner"
import {
  createUser,
  deleteUser,
  getRegistrationConfig,
  listUsers,
  resetUserPassword,
  updateRegistrationConfig,
  updateUser,
  type UserRole,
  type UserSummary,
} from "@/api/users"
import { EmptyState } from "@/components/empty-state"
import { PageHeader } from "@/components/page-header"
import { ListSkeleton } from "@/components/skeletons"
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
import { ApiError } from "@/lib/http"
import { errorMessage, toastApiError } from "@/lib/notify"

const ROLE_OPTIONS = [
  { value: "user", label: "普通用户" },
  { value: "admin", label: "管理员" },
]

const ROLE_FILTERS = [{ value: "", label: "全部角色" }, ...ROLE_OPTIONS]

const STATUS_FILTERS = [
  { value: "", label: "全部状态" },
  { value: "active", label: "启用" },
  { value: "disabled", label: "禁用" },
]

function fmtTime(iso: string): string {
  if (!iso) return "—"
  return iso.replace("T", " ").slice(0, 16)
}

function userError(err: unknown, fallback: string): string {
  if (err instanceof ApiError && err.body && typeof err.body === "object") {
    const code = (err.body as { code?: string }).code
    switch (code) {
      case "cannot_disable_self":
        return "不能禁用当前登录的自己"
      case "cannot_delete_self":
        return "不能删除当前登录的自己"
      case "last_admin":
        return "至少需要保留一个启用中的管理员"
      case "username_conflict":
        return "用户名已存在"
      case "invalid_current_password":
        return "当前密码不正确"
      default:
        break
    }
  }
  return errorMessage(err, fallback)
}

function RoleBadge({ role }: { role: UserRole }) {
  return (
    <span
      className={[
        "inline-flex shrink-0 items-center rounded-full px-2 py-0.5 text-[11px] font-medium",
        role === "admin" ? "bg-info/10 text-info" : "bg-[var(--ui-surface-subtle)] text-muted-foreground",
      ].join(" ")}
    >
      {role === "admin" ? "管理员" : "普通用户"}
    </span>
  )
}

function StatusBadge({ status }: { status: UserSummary["status"] }) {
  return (
    <span
      className={[
        "inline-flex shrink-0 items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium",
        status === "active" ? "bg-success/10 text-success" : "bg-warning/10 text-warning",
      ].join(" ")}
    >
      <span className={`size-1.5 rounded-full ${status === "active" ? "bg-success" : "bg-warning"}`} />
      {status === "active" ? "启用" : "禁用"}
    </span>
  )
}

export default function UsersPage() {
  const [users, setUsers] = useState<UserSummary[]>([])
  const [loading, setLoading] = useState(true)
  const [query, setQuery] = useState("")
  const [roleFilter, setRoleFilter] = useState("")
  const [statusFilter, setStatusFilter] = useState("")
  const [registrationEnabled, setRegistrationEnabled] = useState(false)
  const [registrationBusy, setRegistrationBusy] = useState(false)

  const [createOpen, setCreateOpen] = useState(false)
  const [createUsername, setCreateUsername] = useState("")
  const [createName, setCreateName] = useState("")
  const [createPassword, setCreatePassword] = useState("")
  const [createRole, setCreateRole] = useState<UserRole>("user")
  const [createError, setCreateError] = useState("")
  const [creating, setCreating] = useState(false)

  const [editTarget, setEditTarget] = useState<UserSummary | null>(null)
  const [editName, setEditName] = useState("")
  const [editRole, setEditRole] = useState<UserRole>("user")
  const [editError, setEditError] = useState("")
  const [savingEdit, setSavingEdit] = useState(false)

  const [resetTarget, setResetTarget] = useState<UserSummary | null>(null)
  const [resetPassword, setResetPassword] = useState("")
  const [resetError, setResetError] = useState("")
  const [resetting, setResetting] = useState(false)

  const [deleteTarget, setDeleteTarget] = useState<UserSummary | null>(null)
  const [deleteError, setDeleteError] = useState("")
  const [deleting, setDeleting] = useState(false)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const list = await listUsers({ q: query, role: roleFilter, status: statusFilter })
      setUsers(list)
    } catch (err) {
      toastApiError(err, "加载用户失败")
    } finally {
      setLoading(false)
    }
  }, [query, roleFilter, statusFilter])

  useEffect(() => {
    const timer = window.setTimeout(() => void load(), 180)
    return () => window.clearTimeout(timer)
  }, [load])

  useEffect(() => {
    let cancelled = false
    getRegistrationConfig()
      .then((res) => {
        if (!cancelled) setRegistrationEnabled(res.enabled)
      })
      .catch(() => {})
    return () => {
      cancelled = true
    }
  }, [])

  async function toggleRegistration() {
    setRegistrationBusy(true)
    const next = !registrationEnabled
    try {
      const res = await updateRegistrationConfig(next)
      setRegistrationEnabled(res.enabled)
      toast.success(res.enabled ? "已开启开放自助注册" : "已关闭开放自助注册")
    } catch (err) {
      toast.error(userError(err, "更新注册设置失败"))
    } finally {
      setRegistrationBusy(false)
    }
  }

  function openCreate() {
    setCreateUsername("")
    setCreateName("")
    setCreatePassword("")
    setCreateRole("user")
    setCreateError("")
    setCreateOpen(true)
  }

  async function onCreate(e: FormEvent) {
    e.preventDefault()
    setCreateError("")
    setCreating(true)
    try {
      const user = await createUser({
        username: createUsername.trim(),
        password: createPassword,
        name: createName.trim() || undefined,
        role: createRole,
      })
      setCreateOpen(false)
      toast.success(`已创建用户 ${user.username}`)
      await load()
    } catch (err) {
      setCreateError(userError(err, "创建用户失败"))
    } finally {
      setCreating(false)
    }
  }

  function openEdit(u: UserSummary) {
    setEditTarget(u)
    setEditName(u.name)
    setEditRole(u.role)
    setEditError("")
  }

  async function onEdit(e: FormEvent) {
    e.preventDefault()
    if (!editTarget) return
    setEditError("")
    setSavingEdit(true)
    try {
      await updateUser(editTarget.id, { name: editName.trim(), role: editRole })
      setEditTarget(null)
      toast.success("用户信息已更新")
      await load()
    } catch (err) {
      setEditError(userError(err, "更新用户失败"))
    } finally {
      setSavingEdit(false)
    }
  }

  async function toggleStatus(u: UserSummary) {
    const next = u.status === "active" ? "disabled" : "active"
    try {
      await updateUser(u.id, { status: next })
      toast.success(next === "active" ? `已启用 ${u.username}` : `已禁用 ${u.username}`)
      await load()
    } catch (err) {
      toast.error(userError(err, "更新用户状态失败"))
    }
  }

  function openReset(u: UserSummary) {
    setResetTarget(u)
    setResetPassword("")
    setResetError("")
  }

  async function onReset(e: FormEvent) {
    e.preventDefault()
    if (!resetTarget) return
    setResetError("")
    setResetting(true)
    try {
      await resetUserPassword(resetTarget.id, resetPassword)
      const username = resetTarget.username
      setResetTarget(null)
      toast.success(`已重置 ${username} 的密码，旧会话已失效`)
    } catch (err) {
      setResetError(userError(err, "重置密码失败"))
    } finally {
      setResetting(false)
    }
  }

  function openDelete(u: UserSummary) {
    setDeleteTarget(u)
    setDeleteError("")
  }

  async function onDelete() {
    if (!deleteTarget) return
    setDeleteError("")
    setDeleting(true)
    try {
      const username = deleteTarget.username
      await deleteUser(deleteTarget.id)
      setDeleteTarget(null)
      toast.success(`已删除用户 ${username}`)
      await load()
    } catch (err) {
      setDeleteError(userError(err, "删除用户失败"))
    } finally {
      setDeleting(false)
    }
  }

  function renderActions(u: UserSummary) {
    return (
      <div className="flex flex-wrap items-center gap-1.5 xl:flex-nowrap xl:justify-end">
        <Button type="button" variant="outline" size="xs" onClick={() => openEdit(u)}>
          <Pencil />
          编辑
        </Button>
        <Button type="button" variant="outline" size="xs" onClick={() => void toggleStatus(u)}>
          {u.status === "active" ? <UserX /> : <UserCheck />}
          {u.status === "active" ? "禁用" : "启用"}
        </Button>
        <Button type="button" variant="outline" size="xs" onClick={() => openReset(u)}>
          <KeyRound />
          重置密码
        </Button>
        <Button
          type="button"
          variant="ghost"
          size="xs"
          className="text-error hover:text-error"
          onClick={() => openDelete(u)}
        >
          <Trash2 />
          删除
        </Button>
      </div>
    )
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-hidden max-md:gap-3">
      <PageHeader
        icon={UserCog}
        title="用户管理"
        description="管理员可创建、编辑、启停与重置用户；普通用户只能访问自己的策略、追踪、回测与复盘空间。"
        actions={
          <>
            <Button type="button" variant="outline" size="sm" onClick={() => void load()} disabled={loading}>
              <RefreshCw className={loading ? "animate-spin" : ""} />
              刷新
            </Button>
            <Button type="button" size="sm" onClick={openCreate}>
              <Plus />
              新建用户
            </Button>
          </>
        }
        className="shrink-0"
      />

      <div className="grid shrink-0 gap-3 rounded-[20px] border border-border bg-card p-4 backdrop-blur-xl shadow-[var(--gx-shadow-xs)] md:grid-cols-[minmax(0,1fr)_auto] md:items-center">
        <div className="flex min-w-0 items-start gap-3">
          <span className="site-glass-soft grid size-9 shrink-0 place-items-center rounded-full text-foreground">
            <ShieldCheck className="size-4" />
          </span>
          <div className="min-w-0">
            <div className="text-sm font-medium">开放自助注册</div>
            <p className="mt-0.5 text-xs leading-5 text-muted-foreground">
              默认关闭，由管理员创建用户；开启后登录页可自助注册普通用户，并自动初始化独立数据空间。
            </p>
          </div>
        </div>
        <button
          type="button"
          role="switch"
          aria-checked={registrationEnabled}
          disabled={registrationBusy}
          onClick={() => void toggleRegistration()}
          className={[
            "inline-flex h-9 shrink-0 items-center justify-center gap-2 rounded-full border px-4 text-xs font-medium transition-colors disabled:opacity-60",
            registrationEnabled
              ? "border-primary bg-primary text-primary-foreground shadow-[var(--gx-cta-shadow)]"
              : "border-border bg-[var(--ui-surface-subtle)] text-muted-foreground hover:bg-[var(--ui-surface-hover)] hover:text-foreground",
          ].join(" ")}
        >
          {registrationBusy ? (
            <Loader2 className="size-3.5 animate-spin" />
          ) : registrationEnabled ? (
            <CheckCircle2 className="size-3.5" />
          ) : (
            <UserX className="size-3.5" />
          )}
          {registrationEnabled ? "已开启" : "已关闭"}
        </button>
      </div>

      <div className="flex shrink-0 flex-wrap items-center gap-2 rounded-[18px] border border-border bg-card px-3 py-2.5 backdrop-blur-xl shadow-[var(--gx-shadow-xs)]">
        <div className="relative min-w-56 flex-1">
          <Search className="pointer-events-none absolute top-1/2 left-3 size-3.5 -translate-y-1/2 text-muted-foreground" />
          <Input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="搜索用户名或显示名"
            className="h-9 rounded-full bg-[var(--ui-surface-subtle)] pl-9"
            aria-label="搜索用户"
          />
        </div>
        <Select
          size="sm"
          width="auto"
          value={roleFilter}
          onChange={setRoleFilter}
          options={ROLE_FILTERS}
          aria-label="角色筛选"
        />
        <Select
          size="sm"
          width="auto"
          value={statusFilter}
          onChange={setStatusFilter}
          options={STATUS_FILTERS}
          aria-label="状态筛选"
        />
        <span className="ml-auto text-[11px] text-muted-foreground">共 {users.length} 个用户</span>
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto pb-4 max-md:flex-none max-md:overflow-visible">
        {loading && users.length === 0 ? (
          <div className="rounded-[20px] border border-border bg-card p-4 backdrop-blur-xl">
            <ListSkeleton rows={6} />
          </div>
        ) : users.length === 0 ? (
          <EmptyState
            icon={UserCog}
            title="没有符合条件的用户"
            description="调整搜索或筛选条件，或者新建一个用户。"
            action={
              <Button type="button" size="sm" onClick={openCreate}>
                <Plus />
                新建用户
              </Button>
            }
          />
        ) : (
          <div className="overflow-hidden rounded-[20px] border border-border bg-card backdrop-blur-xl shadow-[var(--gx-shadow-xs)]">
            <div className="hidden overflow-x-auto xl:block">
              <table className="w-full min-w-[860px] table-fixed text-sm">
                <colgroup>
                  <col />
                  <col className="w-[88px]" />
                  <col className="w-[88px]" />
                  <col className="w-[150px]" />
                  <col className="w-[300px]" />
                </colgroup>
                <thead className="border-b border-border bg-[var(--ui-surface-subtle)] text-left font-mono text-[10px] tracking-[0.08em] text-muted-foreground uppercase">
                  <tr>
                    <th className="px-4 py-2 font-medium">用户</th>
                    <th className="px-4 py-2 font-medium">角色</th>
                    <th className="px-4 py-2 font-medium">状态</th>
                    <th className="px-4 py-2 font-medium">最近登录</th>
                    <th className="px-4 py-2 text-right font-medium">操作</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-border">
                  {users.map((u) => (
                    <tr key={u.id} className="transition-colors hover:bg-[var(--ui-surface-subtle)]">
                      <td className="px-4 py-3">
                        <div className="flex min-w-0 items-center gap-3">
                          <span className="grid size-9 shrink-0 place-items-center rounded-full border border-border bg-[var(--ui-surface-subtle)] text-xs font-semibold uppercase">
                            {u.username.slice(0, 1)}
                          </span>
                          <div className="min-w-0">
                            <div className="truncate font-medium">{u.name}</div>
                            <div className="mt-0.5 truncate font-mono text-[11px] text-muted-foreground">
                              @{u.username} · 创建于 {fmtTime(u.created_at)}
                            </div>
                          </div>
                        </div>
                      </td>
                      <td className="px-4 py-3">
                        <RoleBadge role={u.role} />
                      </td>
                      <td className="px-4 py-3">
                        <StatusBadge status={u.status} />
                      </td>
                      <td className="px-4 py-3 text-xs tabular-nums whitespace-nowrap text-muted-foreground">
                        {u.last_login_at ? fmtTime(u.last_login_at) : "从未登录"}
                      </td>
                      <td className="px-4 py-3">{renderActions(u)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>

            <div className="divide-y divide-border xl:hidden">
              {users.map((u) => (
                <div key={u.id} className="grid gap-2.5 px-4 py-3 transition-colors hover:bg-[var(--ui-surface-subtle)]">
                  <div className="flex min-w-0 items-center gap-3">
                    <span className="grid size-9 shrink-0 place-items-center rounded-full border border-border bg-[var(--ui-surface-subtle)] text-xs font-semibold uppercase">
                      {u.username.slice(0, 1)}
                    </span>
                    <div className="min-w-0">
                      <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5">
                        <span className="truncate font-medium">{u.name}</span>
                        <span className="font-mono text-[11px] text-muted-foreground">@{u.username}</span>
                      </div>
                      <div className="mt-0.5 text-[11px] text-muted-foreground">创建于 {fmtTime(u.created_at)}</div>
                    </div>
                  </div>
                  <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-xs">
                    <span className="inline-flex items-center gap-2">
                      <span className="text-[11px] text-muted-foreground">角色</span>
                      <RoleBadge role={u.role} />
                    </span>
                    <span className="inline-flex items-center gap-2">
                      <span className="text-[11px] text-muted-foreground">状态</span>
                      <StatusBadge status={u.status} />
                    </span>
                  </div>
                  <div className="text-xs tabular-nums text-muted-foreground">
                    <span className="mr-2 text-[11px]">最近登录</span>
                    {u.last_login_at ? fmtTime(u.last_login_at) : "从未登录"}
                  </div>
                  {renderActions(u)}
                </div>
              ))}
            </div>
          </div>
        )}
      </div>

      <Dialog open={createOpen} onOpenChange={(open) => !creating && setCreateOpen(open)}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>新建用户</DialogTitle>
            <DialogDescription>创建账号并初始化独立 user_&lt;id&gt; 数据空间。</DialogDescription>
          </DialogHeader>
          <form onSubmit={onCreate} className="grid gap-4">
            <div className="grid gap-2">
              <Label htmlFor="new-username" className="text-xs text-muted-foreground">
                用户名
              </Label>
              <Input
                id="new-username"
                value={createUsername}
                onChange={(e) => setCreateUsername(e.target.value)}
                placeholder="登录用户名"
                autoComplete="off"
                required
              />
            </div>
            <div className="grid gap-2">
              <Label htmlFor="new-name" className="text-xs text-muted-foreground">
                显示名（可选）
              </Label>
              <Input
                id="new-name"
                value={createName}
                onChange={(e) => setCreateName(e.target.value)}
                placeholder="缺省使用用户名"
                autoComplete="off"
              />
            </div>
            <div className="grid gap-2">
              <Label htmlFor="new-password" className="text-xs text-muted-foreground">
                初始密码
              </Label>
              <Input
                id="new-password"
                type="password"
                value={createPassword}
                onChange={(e) => setCreatePassword(e.target.value)}
                placeholder="设置登录密码"
                autoComplete="new-password"
                required
              />
            </div>
            <div className="grid gap-2">
              <Label className="text-xs text-muted-foreground">角色</Label>
              <Select
                value={createRole}
                onChange={(v) => setCreateRole(v as UserRole)}
                options={ROLE_OPTIONS}
                aria-label="角色"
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
                创建用户
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <Dialog open={editTarget !== null} onOpenChange={(open) => !savingEdit && !open && setEditTarget(null)}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>编辑用户</DialogTitle>
            <DialogDescription>
              {editTarget ? `修改 @${editTarget.username} 的显示名与角色。` : ""}
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={onEdit} className="grid gap-4">
            <div className="grid gap-2">
              <Label htmlFor="edit-name" className="text-xs text-muted-foreground">
                显示名
              </Label>
              <Input
                id="edit-name"
                value={editName}
                onChange={(e) => setEditName(e.target.value)}
                required
              />
            </div>
            <div className="grid gap-2">
              <Label className="text-xs text-muted-foreground">角色</Label>
              <Select
                value={editRole}
                onChange={(v) => setEditRole(v as UserRole)}
                options={ROLE_OPTIONS}
                aria-label="角色"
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

      <Dialog open={resetTarget !== null} onOpenChange={(open) => !resetting && !open && setResetTarget(null)}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>重置密码</DialogTitle>
            <DialogDescription>
              {resetTarget ? `为 @${resetTarget.username} 设置新密码；重置后该用户旧会话与旧 token 立即失效。` : ""}
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={onReset} className="grid gap-4">
            <div className="grid gap-2">
              <Label htmlFor="reset-password-input" className="text-xs text-muted-foreground">
                新密码
              </Label>
              <Input
                id="reset-password-input"
                type="password"
                value={resetPassword}
                onChange={(e) => setResetPassword(e.target.value)}
                autoComplete="new-password"
                required
              />
            </div>
            {resetError ? (
              <p className="rounded-2xl border border-error/25 bg-error/10 px-3.5 py-2.5 text-xs leading-5 text-error" role="alert">
                {resetError}
              </p>
            ) : null}
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setResetTarget(null)} disabled={resetting}>
                取消
              </Button>
              <Button type="submit" disabled={resetting}>
                {resetting ? <Loader2 className="animate-spin" /> : <KeyRound />}
                确认重置
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <AlertDialog
        open={deleteTarget !== null}
        onOpenChange={(open) => !deleting && !open && setDeleteTarget(null)}
      >
        <AlertDialogContent className="sm:max-w-md">
          <AlertDialogHeader>
            <AlertDialogTitle>删除用户</AlertDialogTitle>
            <AlertDialogDescription>
              {deleteTarget
                ? `将删除用户 @${deleteTarget.username} 及其独立数据空间（策略、指标、复盘、回测结果与作业记录），删除后不可恢复。`
                : "删除后不可恢复。"}
            </AlertDialogDescription>
          </AlertDialogHeader>
          {deleteError ? (
            <p className="rounded-2xl border border-error/25 bg-error/10 px-3.5 py-2.5 text-xs leading-5 text-error" role="alert">
              {deleteError}
            </p>
          ) : null}
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleting}>取消</AlertDialogCancel>
            <AlertDialogAction variant="destructive" disabled={deleting} onClick={(e) => { e.preventDefault(); void onDelete() }}>
              {deleting ? <Loader2 className="animate-spin" /> : <Trash2 />}
              确认删除
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}
