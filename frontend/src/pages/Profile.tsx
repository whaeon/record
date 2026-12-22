import { useEffect, useState, type FormEvent } from "react"
import {
  CircleUserRound,
  KeyRound,
  Loader2,
  Save,
  ShieldCheck,
} from "lucide-react"
import { toast } from "sonner"
import { changePassword, getMe, updateMe, type Me } from "@/api/auth"
import { APP_VERSION } from "@/api/versions"
import { PageHeader } from "@/components/page-header"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { errorMessage } from "@/lib/notify"

const ADMIN_PERMISSIONS = [
  "用户管理与开放注册设置",
  "公共数据采集、导入与调度",
  "解析维护与语法版本发布",
  "数据健康、覆盖台账与历史补齐",
  "个人策略、追踪、回测与复盘",
]

const USER_PERMISSIONS = [
  "策略解析与策略回顾",
  "每日选股追踪与命中池快照",
  "四组条件策略回测",
  "复盘记录与 Markdown 编辑",
  "个人数据导出与主题设置",
]

function RoleBadge({ role }: { role: Me["role"] }) {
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

function StatusBadge({ status }: { status: Me["status"] }) {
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

export default function ProfilePage({
  me,
  onMeChange,
}: {
  me: Me
  onMeChange: (me: Me | null) => void
}) {
  const [displayName, setDisplayName] = useState(me.name)
  const [profileError, setProfileError] = useState("")
  const [savingProfile, setSavingProfile] = useState(false)

  const [currentPassword, setCurrentPassword] = useState("")
  const [newPassword, setNewPassword] = useState("")
  const [confirmPassword, setConfirmPassword] = useState("")
  const [passwordError, setPasswordError] = useState("")
  const [savingPassword, setSavingPassword] = useState(false)

  useEffect(() => {
    let cancelled = false
    getMe()
      .then((fresh) => {
        if (cancelled) return
        onMeChange(fresh)
        setDisplayName(fresh.name)
      })
      .catch(() => {})
    return () => {
      cancelled = true
    }
  }, [onMeChange])

  async function onSaveProfile(e: FormEvent) {
    e.preventDefault()
    setProfileError("")
    const clean = displayName.trim()
    if (!clean) {
      setProfileError("显示名不能为空")
      return
    }
    setSavingProfile(true)
    try {
      const updated = await updateMe(clean)
      onMeChange(updated)
      setDisplayName(updated.name)
      toast.success("显示名已更新")
    } catch (err) {
      setProfileError(errorMessage(err, "更新显示名失败"))
    } finally {
      setSavingProfile(false)
    }
  }

  async function onChangePassword(e: FormEvent) {
    e.preventDefault()
    setPasswordError("")
    if (!newPassword) {
      setPasswordError("请输入新密码")
      return
    }
    if (newPassword !== confirmPassword) {
      setPasswordError("两次输入的新密码不一致")
      return
    }
    setSavingPassword(true)
    try {
      await changePassword(currentPassword, newPassword)
      toast.success("密码已修改，请使用新密码重新登录")
      setCurrentPassword("")
      setNewPassword("")
      setConfirmPassword("")
      onMeChange(null)
    } catch (err) {
      setPasswordError(errorMessage(err, "修改密码失败"))
    } finally {
      setSavingPassword(false)
    }
  }

  const permissions = me.role === "admin" ? ADMIN_PERMISSIONS : USER_PERMISSIONS

  return (
    <div className="min-h-0 flex-1 space-y-4 overflow-y-auto pb-4 max-md:space-y-3">
      <PageHeader
        icon={CircleUserRound}
        title="个人中心"
        description="查看当前账号信息与权限范围，修改显示名和登录密码。"
      />

      <div className="grid gap-4 lg:grid-cols-[minmax(0,0.9fr)_minmax(0,1.1fr)]">
        <div className="space-y-4">
          <section className="rounded-[20px] border border-border bg-card p-5 backdrop-blur-xl shadow-[var(--gx-shadow-xs)]">
            <div className="flex min-w-0 items-center gap-4">
              <span className="grid size-14 shrink-0 place-items-center rounded-full border border-border bg-[var(--ui-surface-subtle)] text-lg font-semibold uppercase">
                {me.username.slice(0, 1)}
              </span>
              <div className="min-w-0">
                <div className="truncate font-heading text-[20px] leading-tight font-semibold tracking-[-0.02em]">
                  {me.name}
                </div>
                <div className="mt-1 truncate font-mono text-xs text-muted-foreground">@{me.username}</div>
                <div className="mt-2 flex flex-wrap items-center gap-2">
                  <RoleBadge role={me.role} />
                  <StatusBadge status={me.status} />
                </div>
              </div>
            </div>

            <dl className="mt-5 grid gap-2.5 border-t border-border pt-4 text-sm">
              <div className="flex items-center justify-between gap-3">
                <dt className="text-xs text-muted-foreground">用户 ID</dt>
                <dd className="font-mono text-xs tabular-nums">#{me.id}</dd>
              </div>
              <div className="flex items-center justify-between gap-3">
                <dt className="text-xs text-muted-foreground">用户名</dt>
                <dd className="min-w-0 truncate font-mono text-xs">{me.username}</dd>
              </div>
              <div className="flex items-center justify-between gap-3">
                <dt className="text-xs text-muted-foreground">显示名</dt>
                <dd className="min-w-0 truncate text-xs">{me.name}</dd>
              </div>
              <div className="flex items-center justify-between gap-3">
                <dt className="text-xs text-muted-foreground">角色</dt>
                <dd className="text-xs">{me.role === "admin" ? "管理员" : "普通用户"}</dd>
              </div>
              <div className="flex items-center justify-between gap-3">
                <dt className="text-xs text-muted-foreground">前端版本</dt>
                <dd className="font-mono text-xs tabular-nums">v{APP_VERSION}</dd>
              </div>
            </dl>
          </section>

          <section className="rounded-[20px] border border-border bg-card p-5 backdrop-blur-xl shadow-[var(--gx-shadow-xs)]">
            <div className="flex items-center gap-2 text-sm font-medium">
              <ShieldCheck className="size-4 text-muted-foreground" />
              当前权限范围
            </div>
            <p className="mt-1 text-xs text-muted-foreground">
              {me.role === "admin"
                ? "管理员可访问平台公共能力与其他用户数据，请谨慎操作。"
                : "普通用户只能访问个人策略与复盘空间，公共数据能力由管理员维护。"}
            </p>
            <ul className="mt-3 grid gap-2">
              {permissions.map((item) => (
                <li key={item} className="flex items-center gap-2 text-xs text-muted-foreground">
                  <span className="size-1.5 shrink-0 rounded-full bg-foreground/60" />
                  {item}
                </li>
              ))}
            </ul>
          </section>
        </div>

        <div className="space-y-4">
          <section className="rounded-[20px] border border-border bg-card p-5 backdrop-blur-xl shadow-[var(--gx-shadow-xs)]">
            <div className="text-sm font-medium">账号资料</div>
            <p className="mt-1 text-xs text-muted-foreground">显示名会展示在登录后的个人界面与用户列表中。</p>
            <form onSubmit={onSaveProfile} className="mt-4 grid gap-3">
              <div className="grid gap-2">
                <Label htmlFor="profile-name" className="text-xs text-muted-foreground">
                  显示名
                </Label>
                <Input
                  id="profile-name"
                  value={displayName}
                  onChange={(e) => setDisplayName(e.target.value)}
                  className="h-10 max-w-md rounded-full border-border bg-[var(--ui-surface-subtle)] px-3.5"
                  required
                />
              </div>
              {profileError ? (
                <p className="max-w-md rounded-2xl border border-error/25 bg-error/10 px-3.5 py-2.5 text-xs leading-5 text-error" role="alert">
                  {profileError}
                </p>
              ) : null}
              <div>
                <Button type="submit" size="sm" disabled={savingProfile}>
                  {savingProfile ? <Loader2 className="animate-spin" /> : <Save />}
                  保存显示名
                </Button>
              </div>
            </form>
          </section>

          <section className="rounded-[20px] border border-border bg-card p-5 backdrop-blur-xl shadow-[var(--gx-shadow-xs)]">
            <div className="flex items-center gap-2 text-sm font-medium">
              <KeyRound className="size-4 text-muted-foreground" />
              修改密码
            </div>
            <p className="mt-1 text-xs text-muted-foreground">
              修改成功后，当前账号所有旧的登录会话与 token 会立即失效，需要重新登录。
            </p>
            <form onSubmit={onChangePassword} className="mt-4 grid gap-3">
              <div className="grid gap-2">
                <Label htmlFor="profile-current-password" className="text-xs text-muted-foreground">
                  当前密码
                </Label>
                <Input
                  id="profile-current-password"
                  type="password"
                  value={currentPassword}
                  onChange={(e) => setCurrentPassword(e.target.value)}
                  autoComplete="current-password"
                  className="h-10 max-w-md rounded-full border-border bg-[var(--ui-surface-subtle)] px-3.5"
                  required
                />
              </div>
              <div className="grid gap-2 sm:grid-cols-2">
                <div className="grid gap-2">
                  <Label htmlFor="profile-new-password" className="text-xs text-muted-foreground">
                    新密码
                  </Label>
                  <Input
                    id="profile-new-password"
                    type="password"
                    value={newPassword}
                    onChange={(e) => setNewPassword(e.target.value)}
                    autoComplete="new-password"
                    className="h-10 rounded-full border-border bg-[var(--ui-surface-subtle)] px-3.5"
                    required
                  />
                </div>
                <div className="grid gap-2">
                  <Label htmlFor="profile-confirm-password" className="text-xs text-muted-foreground">
                    确认新密码
                  </Label>
                  <Input
                    id="profile-confirm-password"
                    type="password"
                    value={confirmPassword}
                    onChange={(e) => setConfirmPassword(e.target.value)}
                    autoComplete="new-password"
                    className="h-10 rounded-full border-border bg-[var(--ui-surface-subtle)] px-3.5"
                    required
                  />
                </div>
              </div>
              {passwordError ? (
                <p className="max-w-md rounded-2xl border border-error/25 bg-error/10 px-3.5 py-2.5 text-xs leading-5 text-error" role="alert">
                  {passwordError}
                </p>
              ) : null}
              <div>
                <Button type="submit" size="sm" disabled={savingPassword}>
                  {savingPassword ? <Loader2 className="animate-spin" /> : <KeyRound />}
                  修改密码
                </Button>
              </div>
            </form>
          </section>
        </div>
      </div>
    </div>
  )
}
