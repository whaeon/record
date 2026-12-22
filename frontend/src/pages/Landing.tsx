import type { ReactNode } from "react"
import { Link } from "react-router-dom"
import {
  ArrowRight,
  Check,
  CircleDot,
  Database,
  FileText,
  FlaskConical,
  GitBranch,
  LineChart,
  Lock,
  NotebookPen,
  Server,
  ShieldCheck,
  Sparkles,
  Target,
  Terminal,
} from "lucide-react"
import { Starfield } from "@/components/starfield"
import { ThemeToggle } from "@/components/theme-toggle"

const NAV_LINKS = [
  { href: "#capabilities", label: "能力" },
  { href: "#workflow", label: "工作流" },
  { href: "#architecture", label: "架构" },
  { href: "#security", label: "安全" },
] as const

const MARQUEE_ITEMS = [
  "股价在 25 元以下，流通市值 100 亿以内",
  "近 5 日曾涨停，且 MA5 上穿 MA10",
  "封板率高于 70%，炸板率低于 20%",
  "量比大于 2，换手率在 5% 到 15% 之间",
  "回测 2025 全年，分三批建仓 30% / 30% / 40%",
  "把今天的命中票按封板时间排序",
  "写一段今日复盘，记录炸板原因",
  "统计近 20 个交易日的策略命中率",
] as const

const STAGE_TOOLS = [
  { verb: "解析", target: "策略正文 → 统一条件树", meta: "4 条条件", state: "完成" },
  { verb: "筛选", target: "全市场日线快照", meta: "5,300 只", state: "完成" },
  { verb: "写入", target: "命中池快照", meta: "18 只", state: "完成" },
] as const

const FUNNEL = [
  { label: "全市场", value: "5,300", width: "100%" },
  { label: "价格 / 市值", value: "1,280", width: "74%" },
  { label: "涨停 / 均线", value: "342", width: "48%" },
  { label: "最终命中", value: "18", width: "22%" },
] as const

const CAPABILITIES = [
  {
    icon: Sparkles,
    title: "策略解析",
    tag: "版本化语法",
    description:
      "把自然语言交易规则解析为统一条件树。未识别片段可见、可维护，不静默丢条件；语法版本发布后可热加载、可回滚。",
    art: "parse",
  },
  {
    icon: Target,
    title: "选股追踪",
    tag: "每日快照",
    description:
      "每日命中池快照与条件漏斗，持续追踪封板率、炸板率和命中后的表现，历史快照不随后续改策略漂移。",
    art: "tracking",
  },
  {
    icon: FlaskConical,
    title: "条件回测",
    tag: "四组条件",
    description:
      "基于每日命中池快照运行，支持建仓、加仓、减仓、清仓四组条件，模拟仓位、费用与滑点。",
    art: "backtest",
  },
  {
    icon: NotebookPen,
    title: "复盘记录",
    tag: "执行留痕",
    description:
      "Markdown 复盘与策略指标联动，保留每一次判断、修正和执行轨迹，让研究沉淀成可复用的系统。",
    art: "notes",
  },
  {
    icon: Database,
    title: "数据健康",
    tag: "自动补齐",
    description:
      "数据集覆盖、采集台账与自动补齐，缺口、失败与补齐进度一目了然；盘后自动采集，非交易日跳过。",
    art: "data",
  },
  {
    icon: Lock,
    title: "本地优先",
    tag: "自托管",
    description:
      "PostgreSQL + TimescaleDB 自托管部署，数据留在自己的服务器，不依赖第三方 SaaS。",
    art: "local",
  },
] as const

const WORKFLOW = [
  {
    step: "01",
    title: "输入策略正文",
    description: "用熟悉的交易语言描述选股条件，无需学习复杂配置格式。",
  },
  {
    step: "02",
    title: "解析为可执行条件",
    description: "统一条件核心校验字段与操作符，生成可追踪、可回放的条件树。",
  },
  {
    step: "03",
    title: "每日选股与追踪",
    description: "收盘后生成命中池快照、条件漏斗与策略指标，持续观察系统表现。",
  },
  {
    step: "04",
    title: "回测与复盘",
    description: "用历史快照验证交易规则，再把执行判断沉淀为每日复盘。",
  },
] as const

const SERVICES = [
  {
    icon: Server,
    name: "独立数据源服务",
    description: "采集、规范化与补齐全市场行情，主应用只读公共数据集。",
  },
  {
    icon: GitBranch,
    name: "版本化解析服务",
    description: "语法与词条按版本发布、热加载、可回滚，历史策略条件不被改写。",
  },
  {
    icon: ShieldCheck,
    name: "统一条件核心",
    description: "选股与回测交易规则共用同一套字段注册表和求值语义。",
  },
] as const

const SECURITY_ITEMS = [
  {
    title: "数据留在自己的服务器",
    description: "会话、策略、指标与快照都存在本地 PostgreSQL，没有第三方 SaaS 依赖。",
  },
  {
    title: "历史快照不可改写",
    description: "命中池快照按交易日留存，回看时不会因为后来修改策略而漂移。",
  },
  {
    title: "语法版本可回滚",
    description: "解析语法按版本发布与归档，出问题时可回退，不影响已保存策略。",
  },
  {
    title: "账号密码门禁",
    description: "未登录仅可访问官网与登录页，业务页面与接口统一鉴权。",
  },
] as const

function MonoTag({ children }: { children: ReactNode }) {
  return (
    <span className="rounded-full border border-border bg-[var(--ui-surface-subtle)] px-2 py-0.5 font-mono text-[10px] text-[var(--ui-text-muted)]">
      {children}
    </span>
  )
}

function CapabilityArt({ kind }: { kind: (typeof CAPABILITIES)[number]["art"] }) {
  if (kind === "parse") {
    return (
      <div className="grid gap-1.5">
        {[
          { field: "close", op: "lt", value: "25" },
          { field: "free_float_mktcap", op: "lt", value: "100" },
          { field: "had_limit_up", op: "eq", value: "true · 5d" },
          { field: "ma_cross_up", op: "eq", value: "MA5 / MA10" },
        ].map((row) => (
          <div
            key={row.field}
            className="flex min-w-0 items-center gap-2 rounded-lg border border-border bg-[var(--ui-surface-subtle)] px-2.5 py-1.5 font-mono text-[10.5px]"
          >
            <span className="truncate text-foreground">{row.field}</span>
            <span className="shrink-0 rounded bg-[var(--ui-surface-hover)] px-1 py-0.5 text-[9px] text-muted-foreground">
              {row.op}
            </span>
            <span className="ml-auto shrink-0 text-[var(--ui-text-muted)]">{row.value}</span>
          </div>
        ))}
      </div>
    )
  }
  if (kind === "tracking") {
    return (
      <div className="grid gap-2.5">
        <div className="grid grid-cols-3 gap-1.5">
          {[
            { label: "命中", value: "18" },
            { label: "涨停", value: "9" },
            { label: "封板率", value: "75%" },
          ].map((item) => (
            <div key={item.label} className="rounded-lg border border-border bg-[var(--ui-surface-subtle)] px-2 py-1.5">
              <div className="text-[9px] text-[var(--ui-text-muted)]">{item.label}</div>
              <div className="mt-0.5 text-sm font-semibold tabular-nums">{item.value}</div>
            </div>
          ))}
        </div>
        <div className="grid gap-1">
          {FUNNEL.slice(1).map((row) => (
            <div key={row.label} className="flex items-center gap-2 text-[10px]">
              <span className="w-14 shrink-0 text-[var(--ui-text-muted)]">{row.label}</span>
              <span className="h-1.5 flex-1 overflow-hidden rounded-full bg-[var(--ui-surface-hover)]">
                <span
                  className="block h-full rounded-full bg-foreground/70"
                  style={{ width: row.width }}
                />
              </span>
              <span className="w-8 shrink-0 text-right font-mono text-muted-foreground">{row.value}</span>
            </div>
          ))}
        </div>
      </div>
    )
  }
  if (kind === "backtest") {
    return (
      <div>
        <svg viewBox="0 0 320 92" className="w-full" role="img" aria-label="回测资金曲线示意">
          <defs>
            <linearGradient id="capBacktest" x1="0" y1="0" x2="0" y2="1">
              <stop offset="0" stopColor="var(--ui-text)" stopOpacity=".22" />
              <stop offset="1" stopColor="var(--ui-text)" stopOpacity="0" />
            </linearGradient>
          </defs>
          <g stroke="var(--ui-border)" strokeWidth="1">
            <path d="M0 20h320M0 48h320M0 76h320" />
          </g>
          <path
            d="M4 72 C42 68 62 48 96 54 S150 70 184 48 S238 20 270 32 S304 14 316 20 L316 92 L4 92 Z"
            fill="url(#capBacktest)"
          />
          <path
            d="M4 72 C42 68 62 48 96 54 S150 70 184 48 S238 20 270 32 S304 14 316 20"
            fill="none"
            stroke="var(--ui-text)"
            strokeWidth="2"
            strokeLinecap="round"
          />
          <circle cx="316" cy="20" r="3" fill="var(--ui-text)" />
        </svg>
        <div className="mt-2 flex items-center gap-3 font-mono text-[10px] text-[var(--ui-text-muted)]">
          <span>收益 +18.4%</span>
          <span>胜率 61%</span>
          <span>回撤 -6.2%</span>
        </div>
      </div>
    )
  }
  if (kind === "notes") {
    return (
      <div className="grid gap-1.5 font-mono text-[10.5px] leading-5">
        <div className="text-[var(--ui-text-muted)]">## 2026-12-22</div>
        <div className="text-muted-foreground">- 封板率 75%，情绪回暖</div>
        <div className="text-muted-foreground">- 高位炸板增多，明日观察承接</div>
        <div className="text-muted-foreground">- 策略修订：收紧流通市值上限</div>
        <div className="mt-1 h-1.5 w-2/3 rounded-full bg-[var(--ui-surface-hover)]" />
        <div className="h-1.5 w-1/2 rounded-full bg-[var(--ui-surface-hover)]" />
      </div>
    )
  }
  if (kind === "data") {
    return (
      <div className="grid gap-2">
        {[
          { name: "日线行情", pct: "100%", width: "100%" },
          { name: "分钟线", pct: "98%", width: "98%" },
          { name: "基础信息", pct: "100%", width: "100%" },
          { name: "交易日历", pct: "100%", width: "100%" },
        ].map((row) => (
          <div key={row.name} className="flex items-center gap-2 text-[10px]">
            <span className="w-14 shrink-0 text-muted-foreground">{row.name}</span>
            <span className="h-1.5 flex-1 overflow-hidden rounded-full bg-[var(--ui-surface-hover)]">
              <span className="block h-full rounded-full bg-success/70" style={{ width: row.width }} />
            </span>
            <span className="w-8 shrink-0 text-right font-mono text-[var(--ui-text-muted)]">{row.pct}</span>
          </div>
        ))}
      </div>
    )
  }
  return (
    <div className="grid gap-1.5 font-mono text-[10.5px] leading-5">
      <div className="text-[var(--ui-text-muted)]">$ docker compose up -d</div>
      <div className="text-muted-foreground">✓ web · api · datasource · parser · db</div>
      <div className="text-success/80">✓ PostgreSQL + TimescaleDB ready</div>
      <div className="mt-1 flex items-center gap-1.5 text-[var(--ui-text-muted)]">
        <span className="size-1.5 rounded-full bg-success" />
        数据仅存于自己的服务器
      </div>
    </div>
  )
}

export default function Landing() {
  return (
    <div className="site-shell relative h-dvh scroll-smooth overflow-x-hidden overflow-y-auto bg-background text-foreground">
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
      </div>

      <header className="pointer-events-none fixed inset-x-0 top-3 z-40 flex justify-center px-4">
        <nav className="site-glass pointer-events-auto flex h-14 w-full max-w-[1200px] items-center gap-2 rounded-full pr-2 pl-5">
          <Link to="/" className="flex shrink-0 items-center gap-2" aria-label="观澜首页">
            <span className="grid size-7 place-items-center rounded-full bg-primary text-primary-foreground">
              <LineChart className="size-3.5" />
            </span>
            <span className="text-[15px] font-semibold tracking-tight">观澜</span>
          </Link>

          <div className="ml-4 hidden items-center gap-0.5 md:flex">
            {NAV_LINKS.map((link) => (
              <a
                key={link.href}
                href={link.href}
                className="rounded-full px-3.5 py-2 text-sm text-muted-foreground transition-colors hover:bg-[var(--ui-surface-hover)] hover:text-foreground"
              >
                {link.label}
              </a>
            ))}
          </div>

          <div className="ml-auto flex shrink-0 items-center gap-2">
            <span className="hidden items-center gap-2 rounded-full border border-border bg-[var(--ui-surface-subtle)] py-1 pr-3 pl-2.5 text-[11px] text-[var(--ui-text-muted)] sm:inline-flex">
              <span className="size-1.5 rounded-full bg-success" />
              自托管 · v1.0
            </span>
            <ThemeToggle className="size-9 rounded-full border border-border bg-[var(--ui-surface-subtle)] text-foreground hover:bg-[var(--ui-surface-hover)]" />
            <Link
              to="/login"
              className="inline-flex h-9 items-center gap-1.5 rounded-full bg-primary px-4 text-sm font-semibold text-primary-foreground transition-colors hover:bg-[var(--ui-brand-hover)]"
            >
              进入工作台
              <ArrowRight className="size-3.5" />
            </Link>
          </div>
        </nav>
      </header>

      <main className="relative z-10">
        <section className="relative overflow-hidden px-5 pt-32 pb-8 sm:px-8 sm:pt-36">
          <div className="pointer-events-none absolute inset-0" aria-hidden="true">
            <div className="site-orbit absolute left-1/2 top-[-560px] size-[1040px] -translate-x-1/2 rounded-full" />
            <div className="site-orbit-dashed absolute left-1/2 top-[-390px] size-[760px] -translate-x-1/2 rounded-full" />
            <div
              className="absolute left-1/2 top-[-250px] size-[500px] -translate-x-1/2 rounded-full"
              style={{ background: "var(--gx-hero-spot)" }}
            />
            <div className="absolute inset-x-0 top-0 h-px bg-gradient-to-r from-transparent via-[var(--gx-ring)] to-transparent" />
            <span className="absolute top-[118px] left-[8%] hidden font-mono text-[10px] tracking-[0.2em] text-[var(--ui-text-muted)] lg:block">
              SYSTEM · 01
            </span>
            <span className="absolute top-[118px] right-[8%] hidden font-mono text-[10px] tracking-[0.2em] text-[var(--ui-text-muted)] lg:block">
              SELF-HOSTED
            </span>
          </div>
          <div className="relative z-10 mx-auto flex max-w-[1200px] flex-col items-center text-center">
            <div className="site-glass inline-flex items-center gap-2 rounded-full py-1 pr-1.5 pl-3.5 text-[12px] text-muted-foreground">
              <CircleDot className="size-3 text-foreground" />
              观澜 · 策略研究与交易系统构建平台
              <span className="rounded-full bg-[var(--ui-surface-hover)] px-2 py-0.5 font-mono text-[10px] text-foreground">
                v1.0
              </span>
            </div>

            <h1 className="mt-8 text-[clamp(2.5rem,7.2vw,6rem)] leading-[1.05] font-semibold tracking-[-0.045em] text-balance [font-weight:650]">
              研究策略，
              <br />
              <span className="site-heading-gradient">构建交易系统。</span>
            </h1>

            <p className="mt-6 max-w-2xl text-[15px] leading-7 text-muted-foreground sm:text-[17px] sm:leading-8">
              把策略文字变成可执行条件，用同一套引擎完成选股、追踪、回测与复盘。
              <br className="hidden sm:block" />
              数据采集、策略版本与执行记录，全都留在自己的服务器里。
            </p>

            <div className="mt-9 flex w-full flex-col items-center justify-center gap-3 sm:w-auto sm:flex-row">
              <Link
                to="/login"
                className="inline-flex h-[54px] w-full items-center justify-center gap-3 rounded-full bg-primary px-6 text-primary-foreground shadow-[var(--gx-cta-shadow)] transition-transform hover:-translate-y-0.5 sm:w-auto"
              >
                <span className="flex flex-col items-start leading-tight">
                  <span className="text-[15px] font-semibold">进入工作台</span>
                  <span className="text-[10px] font-medium opacity-55">自托管 · 数据本地留存</span>
                </span>
                <ArrowRight className="size-4" />
              </Link>
              <a
                href="#capabilities"
                className="site-glass inline-flex h-[54px] w-full items-center justify-center rounded-full px-7 text-[15px] font-medium text-foreground transition-colors hover:bg-[var(--ui-surface-hover)] sm:w-auto"
              >
                看看它能做什么
              </a>
            </div>

            <div className="mt-6 flex flex-wrap items-center justify-center gap-x-5 gap-y-2 text-[12px] text-[var(--ui-text-muted)]">
              {["策略解析", "每日选股", "条件回测", "复盘留痕", "数据自动补齐"].map((item) => (
                <span key={item} className="inline-flex items-center gap-1.5">
                  <Check className="size-3 text-foreground/70" />
                  {item}
                </span>
              ))}
            </div>
          </div>

          <div className="relative z-10 mx-auto mt-16 w-full max-w-[1080px] sm:mt-20">
            <div
              className="pointer-events-none absolute inset-x-[-20%] top-1/2 h-[70%] -translate-y-1/2 opacity-90"
              style={{
                background:
                  "var(--gx-stage-glow)",
                filter: "blur(40px)",
              }}
              aria-hidden="true"
            />
            <div
              className="pointer-events-none absolute inset-x-10 top-1/2 h-px bg-gradient-to-r from-transparent via-[var(--gx-horizon)] to-transparent"
              aria-hidden="true"
            />

            <div
              className="pointer-events-none absolute -inset-3 hidden rounded-[30px] sm:block"
              aria-hidden="true"
            >
              <span className="absolute top-0 left-0 size-4 rounded-tl-lg border-t border-l border-[var(--gx-edge-strong)]" />
              <span className="absolute top-0 right-0 size-4 rounded-tr-lg border-t border-r border-[var(--gx-edge-strong)]" />
              <span className="absolute bottom-0 left-0 size-4 rounded-bl-lg border-b border-l border-[var(--gx-edge-strong)]" />
              <span className="absolute right-0 bottom-0 size-4 rounded-br-lg border-r border-b border-[var(--gx-edge-strong)]" />
            </div>
            <div className="site-glass relative overflow-hidden rounded-[24px] shadow-[var(--gx-shadow)]">
              <div className="pointer-events-none absolute inset-x-0 top-0 h-24 opacity-70" style={{ background: "var(--gx-card-glow)" }} aria-hidden="true" />
              <div className="relative flex h-11 items-center gap-3 border-b border-border px-4">
                <div className="flex items-center gap-1.5">
                  <span className="size-2.5 rounded-full bg-muted-foreground/40" />
                  <span className="size-2.5 rounded-full bg-muted-foreground/25" />
                  <span className="size-2.5 rounded-full bg-muted-foreground/15" />
                </div>
                <div className="mx-auto truncate font-mono text-[11px] text-[var(--ui-text-muted)]">
                  观澜 · 策略工作台
                </div>
                <span className="hidden items-center gap-1.5 rounded-full border border-border bg-[var(--ui-surface-subtle)] px-2 py-0.5 text-[10px] text-success sm:inline-flex">
                  <span className="size-1.5 rounded-full bg-success" />
                  快照已生成
                </span>
              </div>

              <div className="grid md:grid-cols-[184px_1fr]">
                <aside className="hidden flex-col gap-1 border-r border-border bg-[var(--gx-inset)] p-3 md:flex">
                  <div className="px-2 pb-2 font-mono text-[10px] tracking-[0.14em] text-[var(--ui-text-muted)] uppercase">
                    工作台
                  </div>
                  {[
                    { label: "策略回顾", active: false },
                    { label: "策略追踪", active: true },
                    { label: "策略回测", active: false },
                    { label: "复盘记录", active: false },
                  ].map((item) => (
                    <div
                      key={item.label}
                      className={`flex items-center gap-2 rounded-lg px-2 py-1.5 text-[12px] ${
                        item.active ? "bg-[var(--ui-surface-hover)] text-foreground" : "text-[var(--ui-text-muted)]"
                      }`}
                    >
                      <span
                        className={`size-1.5 rounded-full ${item.active ? "bg-primary" : "bg-[var(--ui-surface-hover)]"}`}
                      />
                      {item.label}
                    </div>
                  ))}
                  <div className="mt-3 px-2 font-mono text-[10px] tracking-[0.14em] text-[var(--ui-text-muted)] uppercase">
                    数据
                  </div>
                  {["数据健康", "采集记录", "解析维护"].map((label) => (
                    <div key={label} className="flex items-center gap-2 rounded-lg px-2 py-1.5 text-[12px] text-[var(--ui-text-muted)]">
                      <span className="size-1.5 rounded-full bg-[var(--ui-surface-hover)]" />
                      {label}
                    </div>
                  ))}
                  <div className="mt-auto flex items-center gap-2 rounded-xl border border-border bg-[var(--ui-surface-subtle)] p-2">
                    <span className="grid size-6 place-items-center rounded-full bg-[var(--ui-surface-hover)] font-mono text-[10px]">
                      A
                    </span>
                    <div className="min-w-0">
                      <div className="truncate text-[11px]">admin</div>
                      <div className="truncate font-mono text-[9px] text-[var(--ui-text-muted)]">本地账号</div>
                    </div>
                  </div>
                </aside>

                <div className="min-w-0 p-4 sm:p-5">
                  <div className="flex items-center justify-between gap-3">
                    <div className="min-w-0">
                      <div className="truncate text-[13px] font-medium">策略追踪 · 今日命中池</div>
                      <div className="mt-0.5 font-mono text-[10px] text-[var(--ui-text-muted)]">
                        2026-12-22 · 收盘后快照
                      </div>
                    </div>
                    <MonoTag>4 条条件</MonoTag>
                  </div>

                  <div className="mt-4 rounded-2xl rounded-tl-md border border-border bg-[var(--ui-surface-hover)] px-3.5 py-2.5 text-[12.5px] leading-6 text-foreground">
                    股价在 25 元以下，流通市值 100 亿以内，近 5 日曾涨停，且 MA5 上穿 MA10。
                  </div>

                  <div className="mt-3 grid gap-1.5">
                    {STAGE_TOOLS.map((tool) => (
                      <div key={tool.verb} className="flex min-w-0 items-center gap-2 text-[11.5px]">
                        <span className="grid size-5 shrink-0 place-items-center rounded-md border border-border bg-[var(--ui-surface-subtle)]">
                          <Terminal className="size-2.5 text-muted-foreground" />
                        </span>
                        <span className="shrink-0 font-medium text-foreground">{tool.verb}</span>
                        <span className="truncate font-mono text-[10.5px] text-[var(--ui-text-muted)]">
                          {tool.target}
                        </span>
                        <span className="ml-auto hidden shrink-0 font-mono text-[10px] text-[var(--ui-text-muted)] sm:inline">
                          {tool.meta}
                        </span>
                        <span className="shrink-0 font-mono text-[10px] text-success/85">
                          {tool.state}
                        </span>
                      </div>
                    ))}
                  </div>

                  <div className="mt-4 grid gap-3 lg:grid-cols-[1.15fr_.85fr]">
                    <div className="min-w-0 rounded-2xl border border-border bg-[var(--gx-inset)] p-3">
                      <div className="flex items-center justify-between text-[10px] text-[var(--ui-text-muted)]">
                        <span>封板率趋势</span>
                        <span className="font-mono">近 20 个交易日</span>
                      </div>
                      <svg viewBox="0 0 420 96" className="mt-2 w-full" role="img" aria-label="策略指标趋势示意">
                        <defs>
                          <linearGradient id="stageArea" x1="0" y1="0" x2="0" y2="1">
                            <stop offset="0" stopColor="var(--ui-text)" stopOpacity=".22" />
                            <stop offset="1" stopColor="var(--ui-text)" stopOpacity="0" />
                          </linearGradient>
                        </defs>
                        <g stroke="var(--ui-border)" strokeWidth="1">
                          <path d="M0 18h420M0 48h420M0 78h420" />
                        </g>
                        <path
                          d="M4 70 C44 64 66 40 100 48 S154 70 190 48 S242 18 282 30 S348 10 384 18 L416 14 L416 96 L4 96 Z"
                          fill="url(#stageArea)"
                        />
                        <path
                          d="M4 70 C44 64 66 40 100 48 S154 70 190 48 S242 18 282 30 S348 10 384 18 L416 14"
                          fill="none"
                          stroke="var(--ui-text)"
                          strokeWidth="2"
                          strokeLinecap="round"
                        />
                        <circle cx="416" cy="14" r="3" fill="var(--ui-text)" />
                      </svg>
                    </div>

                    <div className="min-w-0 rounded-2xl border border-border bg-[var(--gx-inset)] p-3">
                      <div className="text-[10px] text-[var(--ui-text-muted)]">条件漏斗</div>
                      <div className="mt-2.5 grid gap-2">
                        {FUNNEL.map((row) => (
                          <div key={row.label} className="flex items-center gap-2 text-[10px]">
                            <span className="w-16 shrink-0 text-[var(--ui-text-muted)]">{row.label}</span>
                            <span className="h-1.5 flex-1 overflow-hidden rounded-full bg-[var(--ui-surface-hover)]">
                              <span
                                className="block h-full rounded-full bg-foreground/65"
                                style={{ width: row.width }}
                              />
                            </span>
                            <span className="w-9 shrink-0 text-right font-mono text-muted-foreground">
                              {row.value}
                            </span>
                          </div>
                        ))}
                      </div>
                    </div>
                  </div>

                  <div className="mt-3 grid gap-1.5">
                    {[
                      { code: "600519", name: "贵州茅台", tag: "消费", pct: "+2.16%" },
                      { code: "300750", name: "宁德时代", tag: "新能源", pct: "+4.82%" },
                      { code: "002594", name: "比亚迪", tag: "汽车", pct: "+1.37%" },
                    ].map((row) => (
                      <div
                        key={row.code}
                        className="flex min-w-0 items-center gap-2 rounded-xl border border-border bg-[var(--ui-surface-subtle)] px-3 py-1.5 text-[11.5px]"
                      >
                        <span className="font-mono text-[10px] text-[var(--ui-text-muted)]">{row.code}</span>
                        <span className="truncate font-medium">{row.name}</span>
                        <span className="hidden rounded-full bg-[var(--ui-surface-hover)] px-1.5 py-0.5 text-[9px] text-[var(--ui-text-muted)] sm:inline">
                          {row.tag}
                        </span>
                        <span className="ml-auto shrink-0 font-mono text-[10.5px] text-error">
                          {row.pct}
                        </span>
                      </div>
                    ))}
                  </div>

                  <div className="mt-4 flex items-center gap-2 rounded-2xl border border-border bg-[var(--ui-surface-subtle)] py-2 pr-2 pl-3.5">
                    <span className="min-w-0 flex-1 truncate text-[11.5px] text-[var(--ui-text-muted)]">
                      继续追问，@ 引用指标，/ 调用策略模板
                    </span>
                    <span className="hidden shrink-0 rounded-full border border-border px-2 py-0.5 font-mono text-[9px] text-[var(--ui-text-muted)] sm:inline">
                      本地
                    </span>
                    <span className="grid size-7 shrink-0 place-items-center rounded-full bg-primary text-primary-foreground">
                      <ArrowRight className="size-3.5" />
                    </span>
                  </div>
                </div>
              </div>
            </div>
            <div className="mt-4 text-center font-mono text-[10px] text-[var(--ui-text-muted)]">
              界面示意 · 实际数据以系统内为准
            </div>
          </div>
        </section>

        <section className="relative overflow-hidden border-y border-border/70 bg-[var(--ui-surface-subtle)] py-14 sm:py-20">
          <h2 className="mb-7 text-center font-mono text-[12px] font-medium tracking-[0.18em] text-[var(--ui-text-muted)] uppercase">
            你只需要这样说
          </h2>
          <div className="relative flex overflow-hidden">
            <div className="pointer-events-none absolute inset-y-0 left-0 z-10 w-16 bg-gradient-to-r from-[var(--ui-bg)] to-transparent sm:w-32" />
            <div className="pointer-events-none absolute inset-y-0 right-0 z-10 w-16 bg-gradient-to-l from-[var(--ui-bg)] to-transparent sm:w-32" />
            <div className="animate-gx-marquee flex w-max items-center gap-3">
              {[...MARQUEE_ITEMS, ...MARQUEE_ITEMS].map((item, index) => (
                <span
                  key={`${item}-${index}`}
                  className="site-glass-soft inline-flex shrink-0 items-center gap-3 rounded-full px-4 py-2 text-[13px] text-muted-foreground"
                >
                  <span className="text-muted-foreground">›</span>
                  {item}
                </span>
              ))}
            </div>
          </div>
        </section>

        <section id="capabilities" className="relative scroll-mt-24 px-5 py-20 sm:px-8 sm:py-28">
          <div className="mx-auto w-full max-w-[1200px]">
            <div className="max-w-3xl">
              <div className="flex items-center gap-2 font-mono text-[12px] tracking-[0.16em] text-[var(--ui-text-muted)] uppercase">
                <span className="size-1.5 rounded-full bg-primary" />
                01 · 能力
              </div>
              <h2 className="site-heading-gradient mt-5 text-[clamp(2rem,5.2vw,4rem)] leading-[1.06] font-semibold tracking-[-0.04em] text-balance [font-weight:650]">
                不是聊天工具，
                <br />
                是真的跑通研究闭环。
              </h2>
              <p className="mt-5 max-w-2xl text-[15px] leading-7 text-muted-foreground">
                从策略文字解析为可执行条件，到每日选股追踪、四组条件回测与复盘留痕，
                每一步都看得见、可回放、可修正。
              </p>
            </div>

            <div className="mt-12 grid gap-4 md:grid-cols-2 lg:grid-cols-3">
              {CAPABILITIES.map((item) => (
                <article
                  key={item.title}
                  className="site-glass site-panel-hover group flex min-w-0 flex-col rounded-[24px] p-5 sm:p-6"
                >
                  <div className="mb-5 rounded-2xl border border-border bg-[var(--gx-inset)] p-3.5">
                    <CapabilityArt kind={item.art} />
                  </div>
                  <div className="flex items-start justify-between gap-3">
                    <div className="flex items-center gap-2.5">
                      <span className="grid size-8 shrink-0 place-items-center rounded-xl border border-border bg-[var(--ui-surface-hover)]">
                        <item.icon className="size-4 text-foreground" />
                      </span>
                      <h3 className="text-[19px] leading-tight font-semibold tracking-[-0.02em]">
                        {item.title}
                      </h3>
                    </div>
                    <MonoTag>{item.tag}</MonoTag>
                  </div>
                  <p className="mt-3 text-[13.5px] leading-6 text-muted-foreground">{item.description}</p>
                </article>
              ))}
            </div>
          </div>
        </section>

        <section id="workflow" className="relative scroll-mt-24 px-5 py-20 sm:px-8 sm:py-28">
          <div className="mx-auto w-full max-w-[1200px]">
            <div className="max-w-3xl">
              <div className="flex items-center gap-2 font-mono text-[12px] tracking-[0.16em] text-[var(--ui-text-muted)] uppercase">
                <span className="size-1.5 rounded-full bg-primary" />
                02 · 工作流
              </div>
              <h2 className="site-heading-gradient mt-5 text-[clamp(2rem,5.2vw,4rem)] leading-[1.06] font-semibold tracking-[-0.04em] text-balance [font-weight:650]">
                四步形成闭环，
                <br />
                不靠手工搬数据。
              </h2>
              <p className="mt-5 max-w-2xl text-[15px] leading-7 text-muted-foreground">
                策略、选股、回测与复盘使用同一份条件与快照，减少口径漂移。
              </p>
            </div>

            <ol className="mt-12 grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
              {WORKFLOW.map((item, index) => (
                <li
                  key={item.step}
                  className="site-glass site-panel-hover relative flex min-w-0 flex-col rounded-[24px] p-5 sm:p-6"
                >
                  <div className="flex items-center justify-between">
                    <span className="font-mono text-[13px] text-[var(--ui-text-muted)]">{item.step}</span>
                    {index < WORKFLOW.length - 1 ? (
                      <ArrowRight className="hidden size-3.5 text-muted-foreground/50 lg:block" />
                    ) : null}
                  </div>
                  <h3 className="mt-8 text-[21px] leading-tight font-semibold tracking-[-0.02em]">
                    {item.title}
                  </h3>
                  <p className="mt-2.5 text-[13.5px] leading-6 text-muted-foreground">{item.description}</p>
                </li>
              ))}
            </ol>
          </div>
        </section>

        <section id="architecture" className="relative scroll-mt-24 px-5 py-20 sm:px-8 sm:py-28">
          <div className="mx-auto grid w-full max-w-[1200px] gap-12 lg:grid-cols-[.92fr_1.08fr] lg:items-center">
            <div className="min-w-0">
              <div className="flex items-center gap-2 font-mono text-[12px] tracking-[0.16em] text-[var(--ui-text-muted)] uppercase">
                <span className="size-1.5 rounded-full bg-primary" />
                03 · 架构
              </div>
              <h2 className="site-heading-gradient mt-5 text-[clamp(1.65rem,3.1vw,2.7rem)] leading-[1.12] font-semibold tracking-[-0.04em] text-balance [font-weight:650]">
                数据在自己的服务器，
                <br />
                能力按服务拆分。
              </h2>
              <p className="mt-5 max-w-xl text-[15px] leading-7 text-muted-foreground">
                主应用、数据源服务与解析服务独立部署，共享 PostgreSQL；
                语法版本热加载，历史策略条件不被自动改写。
              </p>
              <div className="mt-8 grid gap-3">
                {SERVICES.map((item) => (
                  <div
                    key={item.name}
                    className="site-glass-soft site-panel-hover flex min-w-0 items-start gap-3 rounded-2xl p-4"
                  >
                    <span className="grid size-9 shrink-0 place-items-center rounded-xl border border-border bg-[var(--ui-surface-subtle)]">
                      <item.icon className="size-4 text-muted-foreground" />
                    </span>
                    <div className="min-w-0">
                      <div className="text-[14px] font-semibold">{item.name}</div>
                      <div className="mt-1 text-[12.5px] leading-5 text-[var(--ui-text-muted)]">
                        {item.description}
                      </div>
                    </div>
                  </div>
                ))}
              </div>
            </div>

            <div className="site-glass min-w-0 overflow-hidden rounded-[24px] shadow-[var(--gx-shadow)]">
              <div className="flex h-11 items-center gap-3 border-b border-border px-4">
                <div className="flex items-center gap-1.5">
                  <span className="size-2.5 rounded-full bg-muted-foreground/40" />
                  <span className="size-2.5 rounded-full bg-muted-foreground/25" />
                  <span className="size-2.5 rounded-full bg-muted-foreground/15" />
                </div>
                <div className="mx-auto truncate font-mono text-[11px] text-[var(--ui-text-muted)]">
                  观澜 · 服务拓扑
                </div>
                <Terminal className="size-3.5 text-[var(--ui-text-muted)]" />
              </div>

              <div className="grid gap-4 p-4 sm:p-5">
                <div className="rounded-2xl border border-border bg-[var(--gx-inset)] p-4 font-mono text-[11px] leading-6">
                  <div className="text-[var(--ui-text-muted)]">$ docker compose ps</div>
                  {[
                    ["web", "80", "React + Vite"],
                    ["api", "8080", "Go · 鉴权 / 策略 / 回测"],
                    ["datasource", "8090", "Python · 行情采集"],
                    ["parser", "8070", "Python · 条件解析"],
                    ["db", "5432", "PostgreSQL + TimescaleDB"],
                  ].map(([name, port, desc]) => (
                    <div key={name} className="mt-1 flex min-w-0 items-center gap-3">
                      <span className="size-1.5 shrink-0 rounded-full bg-success/80" />
                      <span className="w-20 shrink-0 text-foreground">{name}</span>
                      <span className="hidden w-10 shrink-0 text-[var(--ui-text-muted)] sm:inline">{port}</span>
                      <span className="truncate text-[var(--ui-text-muted)]">{desc}</span>
                    </div>
                  ))}
                </div>

                <div className="grid gap-2.5 rounded-2xl border border-border bg-[var(--gx-inset)] p-4 sm:grid-cols-2">
                  <div className="min-w-0 sm:col-span-2">
                    <div className="flex items-center justify-between gap-2">
                      <span className="inline-flex items-center gap-2 text-[12px] text-muted-foreground">
                        <FileText className="size-3.5" />
                        策略正文 → 统一条件
                      </span>
                      <MonoTag>解析预览</MonoTag>
                    </div>
                    <p className="mt-2.5 rounded-xl border border-border bg-[var(--ui-surface-subtle)] p-3 text-[12px] leading-6 text-foreground">
                      股价在 25 元以下，流通市值 100 亿以内，近 5 日曾涨停，且 MA5 上穿 MA10。
                    </p>
                  </div>
                  <div className="grid gap-1.5 sm:col-span-2 sm:grid-cols-2">
                    {[
                      { field: "close", op: "lt", value: "25" },
                      { field: "free_float_mktcap", op: "lt", value: "100" },
                      { field: "had_limit_up", op: "eq", value: "true · window 5" },
                      { field: "ma_cross_up", op: "eq", value: "true · MA5 / MA10" },
                    ].map((row) => (
                      <div
                        key={row.field}
                        className="flex min-w-0 items-center gap-2 rounded-xl border border-border bg-[var(--ui-surface-subtle)] px-3 py-2 font-mono text-[10.5px]"
                      >
                        <span className="truncate text-foreground">{row.field}</span>
                        <span className="shrink-0 rounded bg-[var(--ui-surface-hover)] px-1.5 py-0.5 text-[9px] text-muted-foreground">
                          {row.op}
                        </span>
                        <span className="ml-auto shrink-0 text-[var(--ui-text-muted)]">{row.value}</span>
                      </div>
                    ))}
                  </div>
                </div>
              </div>
            </div>
          </div>
        </section>

        <section id="security" className="relative scroll-mt-24 px-5 py-20 sm:px-8 sm:py-28">
          <div className="mx-auto w-full max-w-[1200px]">
            <div className="site-glass relative overflow-hidden rounded-[28px] p-6 sm:p-10">
              <div
                className="pointer-events-none absolute inset-x-0 top-0 h-48 opacity-80"
                style={{ background: "var(--gx-card-glow)" }}
                aria-hidden="true"
              />
              <div className="relative grid gap-10 lg:grid-cols-[.85fr_1.15fr]">
                <div>
                  <div className="flex items-center gap-2 font-mono text-[12px] tracking-[0.16em] text-[var(--ui-text-muted)] uppercase">
                    <span className="size-1.5 rounded-full bg-primary" />
                    04 · 安全
                  </div>
                  <h2 className="site-heading-gradient mt-5 text-[clamp(2rem,4.2vw,3.25rem)] leading-[1.08] font-semibold tracking-[-0.04em] text-balance [font-weight:650]">
                    放心交给它。
                  </h2>
                  <p className="mt-5 max-w-md text-[15px] leading-7 text-muted-foreground">
                    自托管、本地数据库与版本化解析，让研究数据与执行轨迹始终留在自己手里。
                  </p>
                </div>
                <div className="grid gap-3 sm:grid-cols-2">
                  {SECURITY_ITEMS.map((item) => (
                    <div key={item.title} className="site-panel-hover rounded-2xl border border-border bg-[var(--ui-surface-subtle)] p-4">
                      <div className="flex items-center gap-2">
                        <ShieldCheck className="size-4 shrink-0 text-foreground/80" />
                        <h3 className="text-[14px] font-semibold">{item.title}</h3>
                      </div>
                      <p className="mt-2 text-[12.5px] leading-5 text-[var(--ui-text-muted)]">{item.description}</p>
                    </div>
                  ))}
                </div>
              </div>
            </div>
          </div>
        </section>

        <section className="relative px-5 py-20 sm:px-8 sm:py-28">
          <div className="site-glass relative mx-auto max-w-[1200px] overflow-hidden rounded-[32px] px-6 py-16 text-center sm:px-10 sm:py-20">
            <div className="site-grid-bg pointer-events-none absolute inset-0" aria-hidden="true" />
            <div
              className="pointer-events-none absolute inset-0"
              style={{ background: "var(--gx-card-glow)" }}
              aria-hidden="true"
            />
            <div className="pointer-events-none absolute left-1/2 top-1/2 size-[640px] -translate-x-1/2 -translate-y-1/2 rounded-full site-orbit" aria-hidden="true" />
            <div className="pointer-events-none absolute left-1/2 top-1/2 size-[420px] -translate-x-1/2 -translate-y-1/2 rounded-full site-orbit-dashed" aria-hidden="true" />
            <div className="relative flex flex-col items-center">
              <div className="flex items-center gap-2 font-mono text-[12px] tracking-[0.16em] text-[var(--ui-text-muted)] uppercase">
                <span className="size-1.5 rounded-full bg-primary" />
                05 · 开始
              </div>
              <h2 className="site-heading-gradient mt-5 text-[clamp(2.4rem,6vw,4.5rem)] leading-[1.05] font-semibold tracking-[-0.045em] [font-weight:650]">
                现在开始。
              </h2>
              <p className="mt-5 max-w-xl text-[15px] leading-7 text-muted-foreground">
                登录后进入策略研究工作台，查看今日命中池、策略指标与回测记录。
              </p>
              <Link
                to="/login"
                className="mt-8 inline-flex h-[54px] items-center justify-center gap-3 rounded-full bg-primary px-7 text-[15px] font-semibold text-primary-foreground shadow-[var(--gx-cta-shadow)] transition-transform hover:-translate-y-0.5"
              >
                登录工作台
                <ArrowRight className="size-4" />
              </Link>
              <div className="mt-5 font-mono text-[10.5px] text-[var(--ui-text-muted)]">
                自托管部署 · PostgreSQL + TimescaleDB · 不依赖第三方 SaaS
              </div>
            </div>
          </div>
        </section>
      </main>

      <footer className="relative z-10 border-t border-border px-5 py-8 sm:px-8">
        <div className="mx-auto flex w-full max-w-[1200px] flex-col gap-4 text-[12px] text-[var(--ui-text-muted)] sm:flex-row sm:items-center sm:justify-between">
          <div className="flex min-w-0 items-center gap-2.5">
            <span className="grid size-6 shrink-0 place-items-center rounded-full bg-primary text-primary-foreground">
              <LineChart className="size-3" />
            </span>
            <span className="font-medium text-foreground">观澜</span>
            <span className="truncate">· 策略研究与交易系统构建平台</span>
          </div>
          <div className="flex flex-wrap items-center gap-x-5 gap-y-2">
            {NAV_LINKS.map((link) => (
              <a key={link.href} href={link.href} className="transition-colors hover:text-foreground">
                {link.label}
              </a>
            ))}
            <Link className="transition-colors hover:text-foreground" to="/login">
              登录
            </Link>
          </div>
        </div>
      </footer>
    </div>
  )
}
