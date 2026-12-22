import { useEffect, useState, type FormEvent } from "react"
import { Link, useNavigate, useSearchParams } from "react-router-dom"
import {
  AlertCircle,
  ArrowRight,
  Check,
  Database,
  LineChart,
  Loader2,
  MessageSquare,
  ShieldCheck,
  Terminal,
} from "lucide-react"
import { getRegistrationStatus, login, register, type Me } from "@/api/auth"
import { APP_VERSION } from "@/api/versions"
import { ConnectionBanner } from "@/components/connection-banner"
import { Starfield } from "@/components/starfield"
import { ThemeToggle } from "@/components/theme-toggle"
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
import { ApiError } from "@/lib/http"
import { errorMessage } from "@/lib/notify"

const FEATURES = [
  "把策略文字变成可执行条件",
  "每日命中池快照与条件漏斗",
  "四组条件回测与复盘留痕",
] as const

const CONDITION_ROWS = [
  { field: "close", op: "lt", value: "25" },
  { field: "free_float_mktcap", op: "lt", value: "100" },
  { field: "had_limit_up", op: "eq", value: "true · 5d" },
  { field: "ma_cross_up", op: "eq", value: "MA5 / MA10" },
] as const

function safeNext(raw: string | null): string {
  if (!raw || !raw.startsWith("/") || raw.startsWith("//") || raw.startsWith("/login")) {
    return "/"
  }
  return raw
}

export function Login({ onSuccess }: { onSuccess: (me: Me) => void }) {
  const [params] = useSearchParams()
  const navigate = useNavigate()
  const [username, setUsername] = useState("admin")
  const [password, setPassword] = useState("")
  const [error, setError] = useState("")
  const [notice, setNotice] = useState("")
  const [pending, setPending] = useState(false)
  const [registrationEnabled, setRegistrationEnabled] = useState(false)
  const [regOpen, setRegOpen] = useState(false)
  const [regUsername, setRegUsername] = useState("")
  const [regName, setRegName] = useState("")
  const [regPassword, setRegPassword] = useState("")
  const [regError, setRegError] = useState("")
  const [regPending, setRegPending] = useState(false)

  useEffect(() => {
    let cancelled = false
    getRegistrationStatus()
      .then((res) => {
        if (!cancelled) setRegistrationEnabled(res.enabled)
      })
      .catch(() => {
        if (!cancelled) setRegistrationEnabled(false)
      })
    return () => {
      cancelled = true
    }
  }, [])

  async function onSubmit(e: FormEvent) {
    e.preventDefault()
    setError("")
    setNotice("")
    setPending(true)
    try {
      const me = await login(username.trim(), password)
      onSuccess(me)
      navigate(safeNext(params.get("next")), { replace: true })
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        setError("用户名或密码错误")
      } else if (
        err instanceof ApiError &&
        err.status === 403 &&
        typeof err.body === "object" &&
        err.body !== null &&
        (err.body as { code?: string }).code === "account_disabled"
      ) {
        setError("账号已被禁用，请联系管理员")
      } else {
        setError(errorMessage(err, "登录失败"))
      }
    } finally {
      setPending(false)
    }
  }

  function showReserved(label: string) {
    setNotice(`${label}暂未开放，请联系管理员处理。`)
  }

  function openRegister() {
    setError("")
    setNotice("")
    if (!registrationEnabled) {
      setNotice("当前未开放自助注册，请联系管理员创建账号。")
      return
    }
    setRegUsername("")
    setRegName("")
    setRegPassword("")
    setRegError("")
    setRegOpen(true)
  }

  async function onRegister(e: FormEvent) {
    e.preventDefault()
    setRegError("")
    setRegPending(true)
    try {
      const created = await register(regUsername.trim(), regPassword, regName.trim() || undefined)
      setRegOpen(false)
      setUsername(created.username)
      setPassword("")
      setNotice("注册成功，请使用新账号登录。")
    } catch (err) {
      if (
        err instanceof ApiError &&
        err.status === 403 &&
        typeof err.body === "object" &&
        err.body !== null &&
        (err.body as { code?: string }).code === "registration_disabled"
      ) {
        setRegistrationEnabled(false)
        setRegError("当前未开放自助注册，请联系管理员创建账号。")
      } else if (
        err instanceof ApiError &&
        err.status === 409 &&
        typeof err.body === "object" &&
        err.body !== null &&
        (err.body as { code?: string }).code === "username_conflict"
      ) {
        setRegError("用户名已存在，请换一个。")
      } else {
        setRegError(errorMessage(err, "注册失败"))
      }
    } finally {
      setRegPending(false)
    }
  }

  return (
    <div className="site-shell relative h-dvh overflow-x-hidden overflow-y-auto bg-background text-foreground">
      <div className="site-canvas pointer-events-none fixed inset-0 z-0 overflow-hidden" aria-hidden="true">
        <div className="site-grid-bg absolute inset-0" />
        <div className="site-dots absolute inset-0 opacity-70" />
        <Starfield className="absolute inset-0 size-full" />
        <div
          className="absolute inset-x-0 top-[-18%] h-[64vh]"
          style={{ background: "var(--gx-atmo-top)" }}
        />
        <div
          className="absolute inset-x-0 bottom-0 h-[48vh]"
          style={{ background: "var(--gx-atmo-bottom)" }}
        />
        <div className="site-orbit absolute left-1/2 top-1/2 size-[1040px] -translate-x-1/2 -translate-y-1/2 rounded-full" />
        <div className="site-orbit-dashed absolute left-1/2 top-1/2 size-[760px] -translate-x-1/2 -translate-y-1/2 rounded-full" />
        <div
          className="absolute left-1/2 top-1/2 size-[520px] -translate-x-1/2 -translate-y-1/2 rounded-full"
          style={{ background: "var(--gx-hero-spot)" }}
        />
      </div>

      <header className="pointer-events-none fixed inset-x-0 top-3 z-40 flex justify-center px-4">
        <nav className="site-glass pointer-events-auto flex h-14 w-full max-w-[1200px] items-center gap-2 rounded-full pr-2 pl-5">
          <Link to="/" className="flex shrink-0 items-center gap-2" aria-label="返回观澜官网">
            <span className="grid size-7 place-items-center rounded-full bg-primary text-primary-foreground">
              <LineChart className="size-3.5" />
            </span>
            <span className="text-[15px] font-semibold tracking-tight">观澜</span>
          </Link>
          <span className="ml-1 hidden items-center gap-2 rounded-full border border-border bg-[var(--ui-surface-subtle)] py-1 pr-3 pl-2.5 text-[11px] text-[var(--ui-text-muted)] sm:inline-flex">
            <span className="size-1.5 rounded-full bg-success" />
            自托管 · 本地优先
          </span>
          <div className="ml-auto flex shrink-0 items-center gap-2">
            <ThemeToggle className="size-9 rounded-full border border-border bg-[var(--ui-surface-subtle)] text-foreground hover:bg-[var(--ui-surface-hover)]" />
            <Link
              to="/"
              className="inline-flex h-9 shrink-0 items-center gap-1.5 rounded-full border border-border bg-[var(--ui-surface-subtle)] px-4 text-[13px] text-muted-foreground transition-colors hover:bg-[var(--ui-surface-hover)] hover:text-foreground"
            >
              返回官网
            </Link>
          </div>
        </nav>
      </header>

      <div className="relative z-10 flex min-h-dvh flex-col px-4 pt-24 pb-8 sm:px-8 sm:pt-28">
        <ConnectionBanner />

        <main className="mx-auto grid w-full max-w-[1120px] flex-1 items-center gap-10 py-6 lg:grid-cols-[1.04fr_.96fr] lg:gap-14">
          <aside className="min-w-0">
            <div className="site-glass inline-flex items-center gap-2 rounded-full py-1 pr-1.5 pl-3.5 text-[12px] text-muted-foreground">
              <span className="size-1.5 rounded-full bg-primary" />
              SELF-HOSTED STRATEGY RESEARCH
              <span className="rounded-full bg-[var(--ui-surface-hover)] px-2 py-0.5 font-mono text-[10px] text-foreground">
                v{APP_VERSION}
              </span>
            </div>

            <h1 className="mt-6 text-[clamp(2.2rem,5.2vw,3.8rem)] leading-[1.07] font-semibold tracking-[-0.045em] text-balance [font-weight:650]">
              研究策略，
              <br />
              <span className="site-heading-gradient">构建交易系统。</span>
            </h1>
            <p className="mt-5 max-w-lg text-[14.5px] leading-7 text-muted-foreground sm:text-[15px]">
              观澜把策略文字变成可执行条件，用同一套引擎完成选股、追踪、回测与复盘。
              数据采集、策略版本与执行记录都留在自己的服务器里。
            </p>

            <ul className="mt-7 hidden gap-3 sm:grid">
              {FEATURES.map((item) => (
                <li key={item} className="flex items-center gap-3 text-[13.5px] text-muted-foreground">
                  <span className="grid size-5 shrink-0 place-items-center rounded-full border border-border bg-[var(--ui-surface-hover)] text-foreground">
                    <Check className="size-3" />
                  </span>
                  {item}
                </li>
              ))}
            </ul>

            <div className="site-glass mt-8 hidden max-w-lg overflow-hidden rounded-[24px] p-0 lg:block">
              <div className="flex h-10 items-center gap-3 border-b border-border px-4">
                <div className="flex items-center gap-1.5">
                  <span className="size-2.5 rounded-full bg-muted-foreground/40" />
                  <span className="size-2.5 rounded-full bg-muted-foreground/25" />
                  <span className="size-2.5 rounded-full bg-muted-foreground/15" />
                </div>
                <span className="mx-auto inline-flex items-center gap-2 font-mono text-[10.5px] text-[var(--ui-text-muted)]">
                  <Terminal className="size-3" />
                  策略正文 → 统一条件
                </span>
              </div>
              <div className="grid gap-3 p-4">
                <p className="rounded-xl border border-border bg-[var(--ui-surface-subtle)] p-3 text-[12.5px] leading-6 text-foreground">
                  股价在 25 元以下，流通市值 100 亿以内，近 5 日曾涨停，且 MA5 上穿 MA10。
                </p>
                <div className="grid grid-cols-2 gap-1.5">
                  {CONDITION_ROWS.map((row) => (
                    <div
                      key={row.field}
                      className="flex min-w-0 items-center gap-2 rounded-xl border border-border bg-[var(--ui-surface-subtle)] px-2.5 py-1.5 font-mono text-[10px]"
                    >
                      <span className="truncate text-foreground">{row.field}</span>
                      <span className="ml-auto shrink-0 text-[var(--ui-text-muted)]">{row.value}</span>
                    </div>
                  ))}
                </div>
                <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 font-mono text-[10px] text-[var(--ui-text-muted)]">
                  <span className="inline-flex items-center gap-1.5">
                    <Database className="size-3" /> PostgreSQL
                  </span>
                  <span className="inline-flex items-center gap-1.5">
                    <ShieldCheck className="size-3" /> 本地鉴权
                  </span>
                  <span className="inline-flex items-center gap-1.5">
                    <span className="size-1.5 rounded-full bg-success" /> 无第三方 SaaS
                  </span>
                </div>
              </div>
            </div>
          </aside>

          <div className="relative min-w-0">
            <div className="pointer-events-none absolute -inset-3 hidden sm:block" aria-hidden="true">
              <span className="absolute top-0 left-0 size-4 rounded-tl-lg border-t border-l border-[var(--gx-edge-strong)]" />
              <span className="absolute top-0 right-0 size-4 rounded-tr-lg border-t border-r border-[var(--gx-edge-strong)]" />
              <span className="absolute bottom-0 left-0 size-4 rounded-bl-lg border-b border-l border-[var(--gx-edge-strong)]" />
              <span className="absolute right-0 bottom-0 size-4 rounded-br-lg border-r border-b border-[var(--gx-edge-strong)]" />
            </div>
            <section className="site-glass relative min-w-0 overflow-hidden rounded-[28px] p-5 shadow-[var(--gx-shadow)] sm:p-8">
              <div
                className="pointer-events-none absolute inset-x-0 top-0 h-40 opacity-80"
                style={{ background: "var(--gx-card-glow)" }}
                aria-hidden="true"
              />
              <div className="relative mx-auto w-full max-w-[380px]">
                <div className="mb-6">
                  <div className="font-mono text-[11px] font-medium tracking-[0.16em] text-[var(--ui-text-muted)] uppercase">
                    WELCOME BACK
                  </div>
                  <h2 className="mt-2 text-[26px] font-semibold tracking-[-0.035em] sm:text-[30px]">
                    登录观澜
                  </h2>
                  <p className="mt-2 text-[13.5px] text-muted-foreground">观水有术，必观其澜。</p>
                </div>

                <form onSubmit={onSubmit}>
                  <div className="grid gap-4">
                    <div className="grid gap-2">
                      <Label htmlFor="username" className="text-[12px] text-muted-foreground">
                        用户名
                      </Label>
                      <Input
                        id="username"
                        name="username"
                        autoComplete="username"
                        className="h-11 rounded-full border-border bg-[var(--ui-surface-subtle)] px-4 text-[14px] text-foreground placeholder:text-[var(--ui-text-muted)] focus-visible:border-[var(--ui-border-strong)] focus-visible:ring-[3px] focus-visible:ring-foreground/10"
                        value={username}
                        onChange={(e) => setUsername(e.target.value)}
                        required
                      />
                    </div>
                    <div className="grid gap-2">
                      <Label htmlFor="password" className="text-[12px] text-muted-foreground">
                        密码
                      </Label>
                      <Input
                        id="password"
                        name="password"
                        type="password"
                        autoComplete="current-password"
                        className="h-11 rounded-full border-border bg-[var(--ui-surface-subtle)] px-4 text-[14px] text-foreground placeholder:text-[var(--ui-text-muted)] focus-visible:border-[var(--ui-border-strong)] focus-visible:ring-[3px] focus-visible:ring-foreground/10"
                        value={password}
                        onChange={(e) => setPassword(e.target.value)}
                        required
                      />
                    </div>
                    {error ? (
                      <p
                        className="flex items-start gap-2 rounded-2xl border border-error/25 bg-error/10 px-3.5 py-2.5 text-xs leading-5 text-error"
                        role="alert"
                      >
                        <AlertCircle className="mt-0.5 size-3.5 shrink-0" />
                        {error}
                      </p>
                    ) : null}
                    <button
                      type="submit"
                      disabled={pending}
                      className="inline-flex h-11 w-full items-center justify-center gap-2 rounded-full bg-primary text-[14px] font-semibold text-primary-foreground shadow-[var(--gx-cta-shadow)] transition-colors hover:bg-[var(--ui-brand-hover)] disabled:cursor-not-allowed disabled:opacity-60"
                    >
                      {pending ? <Loader2 className="size-4 animate-spin" /> : null}
                      {pending ? "登录中…" : "登录"}
                      {!pending ? <ArrowRight className="size-4" /> : null}
                    </button>
                  </div>
                </form>

                <div className="mt-6 flex items-center gap-3 text-[11px] text-[var(--ui-text-muted)]">
                  <span className="h-px flex-1 bg-[var(--ui-surface-hover)]" />
                  其他登录方式
                  <span className="h-px flex-1 bg-[var(--ui-surface-hover)]" />
                </div>

                <button
                  type="button"
                  onClick={() => showReserved("微信登录")}
                  className="site-glass-soft mt-3 flex h-11 w-full items-center justify-center gap-2 rounded-full text-[13px] font-medium text-muted-foreground transition-colors hover:bg-[var(--ui-surface-hover)] hover:text-foreground"
                >
                  <MessageSquare className="size-4" />
                  微信登录
                  <span className="rounded-full border border-border bg-[var(--ui-surface-hover)] px-2 py-0.5 text-[10px] text-[var(--ui-text-muted)]">
                    即将开放
                  </span>
                </button>

                <div className="mt-4 flex items-center justify-between gap-2 text-xs">
                  <button
                    type="button"
                    onClick={openRegister}
                    className="text-foreground underline-offset-4 hover:underline"
                  >
                    注册账号
                  </button>
                  <button
                    type="button"
                    onClick={() => showReserved("找回密码")}
                    className="text-[var(--ui-text-muted)] underline-offset-4 transition-colors hover:text-foreground hover:underline"
                  >
                    忘记密码
                  </button>
                </div>

                {notice ? (
                  <p
                    role="status"
                    className="mt-3 rounded-2xl border border-border bg-[var(--ui-surface-subtle)] px-3.5 py-2.5 text-xs leading-5 text-muted-foreground"
                  >
                    {notice}
                  </p>
                ) : null}

                <div className="mt-6 flex flex-wrap items-center justify-between gap-2 border-t border-border pt-4 text-[11px] text-[var(--ui-text-muted)]">
                  <span>自托管 · {registrationEnabled ? "开放自助注册" : "当前由管理员创建账号"}</span>
                  <Link
                    className="inline-flex items-center gap-1 underline-offset-4 transition-colors hover:text-foreground hover:underline"
                    to="/"
                  >
                    了解观澜 <ArrowRight className="size-3" />
                  </Link>
                </div>
              </div>
            </section>
          </div>
        </main>

        <footer className="mx-auto mt-4 flex w-full max-w-[1120px] flex-col items-center justify-between gap-2 text-[11px] text-[var(--ui-text-muted)] sm:flex-row">
          <span className="inline-flex items-center gap-2">
            <LineChart className="size-3" />
            观澜 · 策略研究与交易系统构建平台
          </span>
          <span className="font-mono">自托管 · 数据本地留存</span>
        </footer>
      </div>

      <Dialog
        open={regOpen}
        onOpenChange={(open) => {
          if (!regPending) setRegOpen(open)
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>注册观澜账号</DialogTitle>
            <DialogDescription>注册后为普通用户账号，拥有独立的策略、追踪、回测与复盘空间。</DialogDescription>
          </DialogHeader>
          <form onSubmit={onRegister} className="grid gap-4">
            <div className="grid gap-2">
              <Label htmlFor="reg-username" className="text-[12px] text-muted-foreground">
                用户名
              </Label>
              <Input
                id="reg-username"
                value={regUsername}
                onChange={(e) => setRegUsername(e.target.value)}
                autoComplete="username"
                placeholder="登录用户名"
                required
              />
            </div>
            <div className="grid gap-2">
              <Label htmlFor="reg-name" className="text-[12px] text-muted-foreground">
                显示名（可选）
              </Label>
              <Input
                id="reg-name"
                value={regName}
                onChange={(e) => setRegName(e.target.value)}
                placeholder="缺省使用用户名"
              />
            </div>
            <div className="grid gap-2">
              <Label htmlFor="reg-password" className="text-[12px] text-muted-foreground">
                密码
              </Label>
              <Input
                id="reg-password"
                type="password"
                value={regPassword}
                onChange={(e) => setRegPassword(e.target.value)}
                autoComplete="new-password"
                placeholder="设置登录密码"
                required
              />
            </div>
            {regError ? (
              <p
                className="flex items-start gap-2 rounded-2xl border border-error/25 bg-error/10 px-3.5 py-2.5 text-xs leading-5 text-error"
                role="alert"
              >
                <AlertCircle className="mt-0.5 size-3.5 shrink-0" />
                {regError}
              </p>
            ) : null}
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setRegOpen(false)} disabled={regPending}>
                取消
              </Button>
              <Button type="submit" disabled={regPending}>
                {regPending ? <Loader2 className="animate-spin" /> : null}
                {regPending ? "注册中…" : "注册账号"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  )
}
