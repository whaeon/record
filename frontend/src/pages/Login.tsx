import { useState, type FormEvent } from "react"
import {
  AlertCircle,
  ArrowRight,
  Check,
  Database,
  LineChart,
  Loader2,
  ShieldCheck,
} from "lucide-react"
import { login, type Me } from "@/api/auth"
import { ConnectionBanner } from "@/components/connection-banner"
import { ThemeToggle } from "@/components/theme-toggle"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { ApiError } from "@/lib/http"
import { errorMessage } from "@/lib/notify"

const FEATURES = [
  "记录每天的盘面、判断与执行",
  "把策略文字变成可执行条件",
  "用历史快照持续校准系统",
] as const

export function Login({ onSuccess }: { onSuccess: (me: Me) => void }) {
  const [username, setUsername] = useState("admin")
  const [password, setPassword] = useState("")
  const [error, setError] = useState("")
  const [pending, setPending] = useState(false)

  async function onSubmit(e: FormEvent) {
    e.preventDefault()
    setError("")
    setPending(true)
    try {
      const me = await login(username.trim(), password)
      onSuccess(me)
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        setError("用户名或密码错误")
      } else {
        setError(errorMessage(err, "登录失败"))
      }
    } finally {
      setPending(false)
    }
  }

  return (
    <div className="grid min-h-dvh bg-background max-md:min-h-dvh lg:grid-cols-[1.05fr_.95fr]">
      <aside className="relative hidden overflow-hidden bg-[#0b0e13] px-10 py-9 text-white lg:flex lg:flex-col xl:px-14">
        <div
          className="pointer-events-none absolute inset-0 opacity-70"
          style={{
            backgroundImage:
              "linear-gradient(rgba(255,255,255,.035) 1px, transparent 1px), linear-gradient(90deg, rgba(255,255,255,.035) 1px, transparent 1px)",
            backgroundSize: "52px 52px",
            maskImage: "linear-gradient(to bottom, black, transparent 92%)",
          }}
          aria-hidden="true"
        />
        <div
          className="pointer-events-none absolute -top-32 -right-24 size-96 rounded-full opacity-40 blur-3xl"
          style={{ background: "radial-gradient(closest-side, rgba(241,99,99,.55), transparent)" }}
          aria-hidden="true"
        />
        <div
          className="pointer-events-none absolute -bottom-40 -left-28 size-96 rounded-full opacity-30 blur-3xl"
          style={{ background: "radial-gradient(closest-side, rgba(71,210,155,.45), transparent)" }}
          aria-hidden="true"
        />

        <div className="relative flex items-center gap-2.5">
          <span className="grid size-8 place-items-center rounded-lg bg-white text-[#10141b]">
            <LineChart className="size-4" />
          </span>
          <span className="text-[15px] font-semibold tracking-tight">观澜</span>
          <span className="ml-2 rounded-full border border-white/15 px-2 py-0.5 text-[10px] font-medium tracking-wide text-white/50">
            SELF-HOSTED
          </span>
        </div>

        <div className="relative my-auto max-w-xl py-12">
          <div className="mb-5 flex items-center gap-2 text-[10px] font-semibold tracking-[0.18em] text-[#9fe8c8]">
            <span className="size-1.5 rounded-full bg-[#47d29b] shadow-[0_0_0_4px_rgba(71,210,155,.12)]" />
            STRATEGY RESEARCH · SYSTEM BUILDING
          </div>
          <h1 className="text-[clamp(34px,4.2vw,58px)] leading-[1.08] font-bold tracking-[-0.055em] text-balance">
            研究策略，
            <br />
            构建
            <span className="bg-gradient-to-r from-[#ffd6ca] via-[#f16363] to-[#f2b45c] bg-clip-text text-transparent">
              交易系统
            </span>
          </h1>
          <p className="mt-6 max-w-lg text-[15px] leading-7 text-white/55">
            观澜是策略研究与交易系统构建平台：把策略文字变成可执行条件，用同一套引擎做选股、追踪、回测与复盘。
          </p>
          <ul className="mt-7 grid gap-3">
            {FEATURES.map((item) => (
              <li key={item} className="flex items-center gap-3 text-[13px] text-white/70">
                <span className="grid size-5 shrink-0 place-items-center rounded-full border border-[#47d29b]/25 bg-[#47d29b]/10 text-[#9fe8c8]">
                  <Check className="size-3" />
                </span>
                {item}
              </li>
            ))}
          </ul>
        </div>

        <div className="relative mt-4 overflow-hidden rounded-2xl border border-white/10 bg-white/[0.035] p-4">
          <div className="flex items-center justify-between text-[10px] text-white/35">
            <span>策略回顾 / 每日执行</span>
            <span className="font-mono">2026-12-11</span>
          </div>
          <svg
            viewBox="0 0 520 104"
            className="mt-2 w-full"
            role="img"
            aria-label="策略指标趋势示意"
          >
            <defs>
              <linearGradient id="loginArea" x1="0" y1="0" x2="0" y2="1">
                <stop offset="0" stopColor="#f16363" stopOpacity=".25" />
                <stop offset="1" stopColor="#f16363" stopOpacity="0" />
              </linearGradient>
            </defs>
            <g stroke="#fff" strokeOpacity=".06">
              <path d="M0 22h520M0 52h520M0 82h520" />
            </g>
            <path
              d="M8 78 C58 72 84 42 126 54 S194 78 238 54 S314 22 362 36 S458 12 504 22 L504 104 L8 104 Z"
              fill="url(#loginArea)"
            />
            <path
              d="M8 78 C58 72 84 42 126 54 S194 78 238 54 S314 22 362 36 S458 12 504 22"
              fill="none"
              stroke="#f16363"
              strokeWidth="2.5"
              strokeLinecap="round"
            />
            <circle cx="504" cy="22" r="4" fill="#f16363" stroke="#0b0e13" strokeWidth="2" />
          </svg>
          <div className="mt-1 flex items-center gap-2 text-[10px] text-white/35">
            <span className="inline-flex items-center gap-1">
              <span className="size-1.5 rounded-full bg-[#f16363]" /> 指标
            </span>
            <span className="inline-flex items-center gap-1">
              <span className="size-1.5 rounded-full bg-[#47d29b]" /> 命中票
            </span>
            <span className="ml-auto">本地数据 · 无第三方 SaaS</span>
          </div>
        </div>

        <div className="relative mt-5 flex items-center gap-5 text-[10px] text-white/35">
          <span className="inline-flex items-center gap-1.5">
            <Database className="size-3" /> PostgreSQL
          </span>
          <span className="inline-flex items-center gap-1.5">
            <ShieldCheck className="size-3" /> 单用户门禁
          </span>
        </div>
      </aside>

      <main className="flex min-h-dvh min-w-0 flex-col">
        <header className="flex h-14 shrink-0 items-center justify-between border-b px-4 sm:h-16 sm:px-8">
          <div className="flex items-center gap-2 lg:hidden">
            <span className="grid size-7 place-items-center rounded-md bg-primary text-primary-foreground">
              <LineChart className="size-3.5" />
            </span>
            <span className="text-sm font-semibold tracking-tight">观澜</span>
          </div>
          <div className="ml-auto flex items-center gap-4">
            <a
              className="text-xs text-muted-foreground underline-offset-4 hover:text-foreground hover:underline"
              href="/intro.html"
            >
              项目介绍
            </a>
            <ThemeToggle />
          </div>
        </header>
        <ConnectionBanner />

        <div className="flex flex-1 items-center justify-center px-4 py-6 sm:px-8 sm:py-10">
          <div className="w-full max-w-[390px]">
            <div className="mb-5 sm:mb-7">
              <div className="mb-2 text-[10px] font-semibold tracking-[0.18em] text-muted-foreground">
                WELCOME BACK
              </div>
              <h2 className="text-2xl font-semibold tracking-[-0.04em] sm:text-3xl">登录观澜</h2>
              <p className="mt-2 text-sm text-muted-foreground">观水有术，必观其澜。</p>
            </div>

            <form
              className="rounded-2xl border border-border/70 bg-card p-4 shadow-[0_18px_50px_rgb(0_0_0/0.06)] sm:p-6"
              onSubmit={onSubmit}
            >
              <div className="grid gap-4">
                <div className="grid gap-2">
                  <Label htmlFor="username">用户名</Label>
                  <Input
                    id="username"
                    name="username"
                    autoComplete="username"
                    className="h-10"
                    value={username}
                    onChange={(e) => setUsername(e.target.value)}
                    required
                  />
                </div>
                <div className="grid gap-2">
                  <Label htmlFor="password">密码</Label>
                  <Input
                    id="password"
                    name="password"
                    type="password"
                    autoComplete="current-password"
                    className="h-10"
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                    required
                  />
                </div>
                {error ? (
                  <p
                    className="flex items-start gap-2 rounded-lg border border-destructive/25 bg-destructive/10 px-3 py-2 text-xs text-destructive"
                    role="alert"
                  >
                    <AlertCircle className="mt-0.5 size-3.5 shrink-0" />
                    {error}
                  </p>
                ) : null}
                <Button type="submit" className="h-10 w-full" disabled={pending}>
                  {pending ? <Loader2 className="animate-spin" /> : null}
                  {pending ? "登录中…" : "登录"}
                  {!pending ? <ArrowRight className="ml-1 opacity-60" /> : null}
                </Button>
              </div>
            </form>

            <div className="mt-5 flex flex-wrap items-center justify-between gap-2 text-[11px] text-muted-foreground">
              <span>自托管 · 不开放注册</span>
              <a
                className="inline-flex items-center gap-1 underline-offset-4 hover:text-foreground hover:underline"
                href="/intro.html"
              >
                了解项目 <ArrowRight className="size-3" />
              </a>
            </div>
          </div>
        </div>
      </main>
    </div>
  )
}
