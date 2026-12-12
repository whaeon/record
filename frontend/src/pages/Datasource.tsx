import { useCallback, useEffect, useMemo, useState, type ReactNode } from "react"
import { Link } from "react-router-dom"
import {
  AlertTriangle,
  ArrowRight,
  CheckCircle2,
  Database,
  History,
  Loader2,
  RefreshCw,
  RotateCcw,
  ShieldAlert,
  TableProperties,
} from "lucide-react"
import {
  getCoverage,
  getDatasets,
  getRouting,
  listBackfillJobs,
  type BackfillJob,
  type DatasetCoverage,
  type DatasetSummary,
  type RoutingInfo,
} from "@/api/datasource"
import {
  getScheduleSession,
  runSchedule,
  type ScheduleSession,
} from "@/api/schedule"
import { BackfillJobDialog } from "@/components/backfill-job-dialog"
import { EmptyState } from "@/components/empty-state"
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
import {
  daysAgoISO,
  isTradingDay,
  lastTradingDayOnOrBefore,
  noteDateLabel,
  todayISO,
} from "@/lib/date"
import { datasetPurpose, datasetShortLabel, sourceLabel } from "@/lib/datasets"
import { toastApiError } from "@/lib/notify"
import { toast } from "sonner"
import { cn } from "cn"

const POLL_MS = 5000
const COVERAGE_DAYS = 7

type HealthState = "attention" | "missing" | "collecting" | "ok"

type HealthRow = {
  coverage: DatasetCoverage
  activeJob: BackfillJob | undefined
  state: HealthState
  order: number
}

type BackfillTarget = {
  dataset: string
  from: string
  to: string
  job?: BackfillJob | null
}

const STATE_RANK: Record<HealthState, number> = {
  attention: 0,
  missing: 1,
  collecting: 2,
  ok: 3,
}

const ERROR_LABELS: Record<string, string> = {
  rate_limited: "上游限流",
  upstream_timeout: "上游超时",
  upstream_error: "上游错误",
  all_sources_failed: "全部数据源失败",
  circuit_open: "数据源熔断",
  out_of_range: "上游无该日数据",
  invalid_params: "参数错误",
  unsupported_dataset: "数据集不支持",
  unknown_source: "未知数据源",
}

function errorLabel(code: string): string {
  if (!code) return ""
  return ERROR_LABELS[code] ?? code
}

function timeLabel(rfc3339: string | null | undefined): string {
  if (!rfc3339) return ""
  const d = new Date(rfc3339)
  if (Number.isNaN(d.getTime())) return rfc3339
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function dateTimeLabel(rfc3339: string | null | undefined): string {
  if (!rfc3339) return ""
  const d = new Date(rfc3339)
  if (Number.isNaN(d.getTime())) return rfc3339
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function shiftISO(iso: string, days: number): string {
  const d = new Date(Number(iso.slice(0, 4)), Number(iso.slice(5, 7)) - 1, Number(iso.slice(8, 10)))
  d.setDate(d.getDate() + days)
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}

// lastTradingDays returns the n most recent trading days up to and including
// target, ascending. The backend computes the same window; this is only used to
// lay out the seven-day strip from the dates the backend reported missing.
function lastTradingDays(target: string, n: number): string[] {
  const out: string[] = []
  let cur = target
  for (let i = 0; i < 4000 && out.length < n; i++) {
    if (isTradingDay(cur)) out.push(cur)
    cur = shiftISO(cur, -1)
  }
  return out.reverse()
}

function healthState(
  coverage: DatasetCoverage,
  job: BackfillJob | undefined,
  session: ScheduleSession | null
): HealthState {
  if (job) return "collecting"
  if (
    session &&
    (session.status === "running" || session.status === "pending") &&
    session.incomplete_datasets.includes(coverage.dataset)
  ) {
    return "collecting"
  }
  if (coverage.status === "failed" || coverage.status === "no_data") return "attention"
  if (
    session?.status === "needs_attention" &&
    session.incomplete_datasets.includes(coverage.dataset)
  ) {
    return "attention"
  }
  if (coverage.status === "missing") return "missing"
  return "ok"
}

function StateBadge({ state }: { state: HealthState }) {
  const meta: Record<HealthState, { label: string; className: string }> = {
    ok: {
      label: "正常",
      className: "bg-emerald-500/10 text-emerald-600 dark:text-emerald-400",
    },
    missing: {
      label: "缺失",
      className: "bg-amber-500/10 text-amber-600 dark:text-amber-400",
    },
    collecting: {
      label: "采集中",
      className: "bg-sky-500/10 text-sky-600 dark:text-sky-400",
    },
    attention: {
      label: "需关注",
      className: "bg-destructive/10 text-destructive",
    },
  }
  const { label, className } = meta[state]
  return (
    <span className={cn("inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-xs font-medium", className)}>
      {state === "ok" ? <CheckCircle2 className="size-3" /> : null}
      {state === "missing" ? <AlertTriangle className="size-3" /> : null}
      {state === "collecting" ? <Loader2 className="size-3 animate-spin" /> : null}
      {state === "attention" ? <ShieldAlert className="size-3" /> : null}
      {label}
    </span>
  )
}

function Field({
  label,
  children,
  className,
}: {
  label: string
  children: ReactNode
  className?: string
}) {
  return (
    <div className={cn("min-w-0", className)}>
      <div className="text-[11px] text-muted-foreground">{label}</div>
      <div className="mt-0.5 text-sm">{children}</div>
    </div>
  )
}

function CoverageStrip({
  coverage,
  days,
}: {
  coverage: DatasetCoverage
  days: string[]
}) {
  if (coverage.snapshot) {
    return <span className="text-xs text-muted-foreground">快照，不按日</span>
  }
  const missing = new Set(coverage.recent_missing)
  const covered = days.filter((d) => !missing.has(d)).length
  return (
    <div className="flex items-center gap-2">
      <div className="flex gap-0.5">
        {days.map((d) => {
          const isMissing = missing.has(d)
          return (
            <span
              key={d}
              title={`${d} ${isMissing ? "缺失" : "已覆盖"}`}
              className={cn(
                "h-3 w-4 rounded-[3px]",
                isMissing ? "bg-amber-500/70" : "bg-emerald-500/70"
              )}
            />
          )
        })}
      </div>
      <span className="text-xs tabular-nums text-muted-foreground">
        {covered}/{days.length}
      </span>
    </div>
  )
}

function todayStatusText(
  row: HealthRow,
  target: string
): { text: string; className: string } {
  const { coverage, activeJob, state } = row
  if (activeJob) {
    const pct =
      activeJob.total_units > 0
        ? Math.min(100, Math.round((activeJob.done_units / activeJob.total_units) * 100))
        : 0
    return {
      text: `回填 ${activeJob.done_units}/${activeJob.total_units}（${pct}%）`,
      className: "text-sky-600 dark:text-sky-400",
    }
  }
  if (state === "collecting") {
    return { text: "自动采集中", className: "text-sky-600 dark:text-sky-400" }
  }
  if (coverage.status === "failed") {
    return { text: "采集失败", className: "text-destructive" }
  }
  if (coverage.status === "no_data") {
    return { text: "上游无数据", className: "text-amber-600 dark:text-amber-400" }
  }
  if (coverage.status === "missing") {
    const missingToday = coverage.recent_missing.includes(target)
    const missingCount = coverage.recent_missing.length
    return {
      text: missingToday || missingCount === 0 ? "待采集" : `缺 ${missingCount} 天`,
      className: "text-amber-600 dark:text-amber-400",
    }
  }
  return {
    text: coverage.snapshot ? "快照已就绪" : "已采集",
    className: "text-emerald-600 dark:text-emerald-400",
  }
}

function errorSummary(coverage: DatasetCoverage): { text: string; className: string } {
  if (coverage.status === "no_data") {
    return {
      text: coverage.last_attempt_at
        ? `上游无数据 · ${timeLabel(coverage.last_attempt_at)}`
        : "上游无数据",
      className: "text-amber-600 dark:text-amber-400",
    }
  }
  if (coverage.last_error_code) {
    return {
      text: `${errorLabel(coverage.last_error_code)} · ${timeLabel(coverage.last_attempt_at)}`,
      className: "text-destructive",
    }
  }
  return { text: "无", className: "text-muted-foreground" }
}

function reasonText(row: HealthRow): string {
  const { coverage, activeJob } = row
  if (activeJob) {
    return "后台回填作业正在采集中。可以关闭窗口，进度会保留；完成后本页会自动刷新。"
  }
  if (coverage.status === "no_data") {
    return "上游在可查询区间内没有该数据集的数据，已按「无数据」记录，不是采集故障。常见原因是请求日期早于上游保留窗口（部分上游只保留近 1 个月），换一个更近的区间即可。"
  }
  if (coverage.status === "failed") {
    return "最近一次采集失败。可先「重试今天」；若持续失败，到运行记录里查看回退链和原始错误，确认是限流、上游超时还是数据格式变化。"
  }
  if (coverage.status === "missing") {
    return `最近 ${COVERAGE_DAYS} 个交易日里有 ${coverage.recent_missing.length} 天没有成功记录。可以用「补齐历史」发起后台作业，也可以等收盘后的自动采集。`
  }
  return "最近覆盖窗口内的交易日都有成功记录。上游确无数据的日期单独计数，不计入缺失。"
}

function QuickLink({
  to,
  icon: Icon,
  title,
  description,
}: {
  to: string
  icon: typeof Database
  title: string
  description: string
}) {
  return (
    <Link
      to={to}
      className="flex items-center gap-3 rounded-lg border bg-card px-3 py-2.5 text-sm transition-colors hover:bg-muted/50"
    >
      <Icon className="size-4 shrink-0 text-muted-foreground" />
      <span className="min-w-0 flex-1">
        <span className="block font-medium">{title}</span>
        <span className="block truncate text-xs text-muted-foreground">{description}</span>
      </span>
      <ArrowRight className="size-3.5 shrink-0 text-muted-foreground" />
    </Link>
  )
}

export default function DatasourcePage() {
  const [coverage, setCoverage] = useState<DatasetCoverage[]>([])
  const [datasets, setDatasets] = useState<DatasetSummary[]>([])
  const [jobs, setJobs] = useState<BackfillJob[]>([])
  const [routing, setRouting] = useState<RoutingInfo | null>(null)
  const [session, setSession] = useState<ScheduleSession | null>(null)
  const [loading, setLoading] = useState(true)
  const [loadedOnce, setLoadedOnce] = useState(false)
  const [loadError, setLoadError] = useState("")
  const [lastLoadedAt, setLastLoadedAt] = useState("")
  const [retrying, setRetrying] = useState<string | null>(null)
  const [backfill, setBackfill] = useState<BackfillTarget | null>(null)
  const [reasonRow, setReasonRow] = useState<HealthRow | null>(null)

  const today = todayISO()
  const target = lastTradingDayOnOrBefore(today)
  const days = useMemo(() => lastTradingDays(target, COVERAGE_DAYS), [target])

  const load = useCallback(
    async (silent = false) => {
      if (!silent) setLoading(true)
      const [covRes, dsRes, jobRes, routingRes, sessionRes] = await Promise.allSettled([
        getCoverage(COVERAGE_DAYS),
        getDatasets(),
        listBackfillJobs(20),
        getRouting(),
        getScheduleSession(target),
      ])

      if (covRes.status === "fulfilled") {
        setCoverage(covRes.value)
        setLoadError("")
        setLastLoadedAt(new Date().toLocaleTimeString())
      } else {
        const err = covRes.reason
        setLoadError(err instanceof Error ? err.message : "数据源暂不可用")
      }
      if (dsRes.status === "fulfilled") setDatasets(dsRes.value)
      if (jobRes.status === "fulfilled") setJobs(jobRes.value)
      if (routingRes.status === "fulfilled") setRouting(routingRes.value)
      setSession(sessionRes.status === "fulfilled" ? sessionRes.value : null)

      setLoadedOnce(true)
      if (!silent) setLoading(false)
    },
    [target]
  )

  useEffect(() => {
    void load()
  }, [load])

  // Poll while a collection job or the day's session is running. Coverage is
  // still the source of truth; polling only re-reads the backend ledger.
  const hasActiveJob = jobs.some((j) => j.status === "pending" || j.status === "running")
  const hasActiveSession =
    session != null && (session.status === "running" || session.status === "pending")
  useEffect(() => {
    if (!hasActiveJob && !hasActiveSession) return
    const timer = window.setInterval(() => void load(true), POLL_MS)
    return () => window.clearInterval(timer)
  }, [hasActiveJob, hasActiveSession, load])

  const activeJobByDataset = useMemo(() => {
    const map = new Map<string, BackfillJob>()
    for (const job of jobs) {
      if (job.status === "pending" || job.status === "running") map.set(job.dataset, job)
    }
    return map
  }, [jobs])

  const contractByName = useMemo(() => {
    const map = new Map(datasets.map((d) => [d.name, d.contract]))
    return map
  }, [datasets])

  const rows = useMemo<HealthRow[]>(() => {
    return coverage
      .map((cov) => {
        const activeJob = activeJobByDataset.get(cov.dataset)
        return {
          coverage: cov,
          activeJob,
          state: healthState(cov, activeJob, session),
          order: 0,
        }
      })
      .map((row, index) => ({ ...row, order: index }))
      .sort((a, b) => STATE_RANK[a.state] - STATE_RANK[b.state] || a.order - b.order)
  }, [coverage, activeJobByDataset, session])

  const counts = useMemo(() => {
    const base: Record<HealthState, number> = { attention: 0, missing: 0, collecting: 0, ok: 0 }
    for (const row of rows) base[row.state] += 1
    return base
  }, [rows])

  const openBreakers = useMemo(() => {
    if (!routing) return []
    return Object.entries(routing.breakers ?? {})
      .filter(([, v]) => v.open)
      .map(([name]) => sourceLabel(name))
  }, [routing])

  const rateLimit = routing?.rate_limit
  const limited = !!rateLimit && (rateLimit.rate_limited || rateLimit.backing_off)

  const sessionHint = (() => {
    if (!session) return null
    if (session.status === "running" || session.status === "pending") {
      return {
        tone: "sky" as const,
        text: `自动采集进行中：第 ${session.round} 轮，已齐 ${session.complete_datasets.length}/${session.datasets.length}`,
      }
    }
    if (session.status === "needs_attention") {
      const names = session.incomplete_datasets.map(datasetShortLabel).join("、")
      return {
        tone: "amber" as const,
        text: `自动采集需人工关注${names ? `：${names} 未齐` : ""}`,
      }
    }
    return null
  })()

  async function retryDataset(dataset: string) {
    setRetrying(dataset)
    try {
      const run = await runSchedule(target)
      toast.success(`已触发 ${noteDateLabel(target)} 采集：${run.status}`)
      await load(true)
    } catch (err) {
      toastApiError(err, "触发今日采集失败")
    } finally {
      setRetrying(null)
    }
  }

  function canBackfill(row: HealthRow): boolean {
    const contract = contractByName.get(row.coverage.dataset)
    return !row.coverage.snapshot && contract?.backfillable !== false
  }

  function openBackfill(row: HealthRow) {
    const missing = row.coverage.recent_missing
    let from = missing[0] ?? ""
    if (!from) {
      from = row.coverage.latest_date ? shiftISO(row.coverage.latest_date, 1) : daysAgoISO(30)
    }
    if (from > target) from = target
    setBackfill({ dataset: row.coverage.dataset, from, to: target })
  }

  function primaryAction(row: HealthRow) {
    if (row.activeJob) {
      return (
        <Button
          type="button"
          size="sm"
          onClick={() =>
            setBackfill({
              dataset: row.coverage.dataset,
              from: row.activeJob!.from,
              to: row.activeJob!.to,
              job: row.activeJob,
            })
          }
        >
          <Loader2 className="animate-spin" />
          查看进度
        </Button>
      )
    }
    if (row.state === "collecting") {
      return (
        <Button asChild size="sm" variant="outline">
          <Link to="/schedule">查看调度</Link>
        </Button>
      )
    }
    if (row.state === "attention") {
      if (row.coverage.status === "no_data") {
        return (
          <Button type="button" size="sm" variant="outline" onClick={() => setReasonRow(row)}>
            查看原因
          </Button>
        )
      }
      return (
        <Button
          type="button"
          size="sm"
          onClick={() => void retryDataset(row.coverage.dataset)}
          disabled={retrying !== null}
        >
          {retrying === row.coverage.dataset ? <Loader2 className="animate-spin" /> : <RotateCcw />}
          重试今天
        </Button>
      )
    }
    if (row.state === "missing") {
      if (canBackfill(row)) {
        return (
          <Button type="button" size="sm" onClick={() => openBackfill(row)}>
            <RotateCcw />
            补齐历史
          </Button>
        )
      }
      return (
        <Button
          type="button"
          size="sm"
          onClick={() => void retryDataset(row.coverage.dataset)}
          disabled={retrying !== null}
        >
          {retrying === row.coverage.dataset ? <Loader2 className="animate-spin" /> : <RotateCcw />}
          重试今天
        </Button>
      )
    }
    return null
  }

  if (loading && !loadedOnce) {
    return (
      <div className="space-y-4">
        <ListSkeleton rows={6} />
      </div>
    )
  }

  if (loadError && coverage.length === 0) {
    return (
      <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto">
        <div className="flex items-center gap-2">
          <Database className="size-5" />
          <h1 className="text-lg font-semibold">数据健康</h1>
        </div>
        <EmptyState
          icon={AlertTriangle}
          title="数据源暂不可用"
          description={`无法读取覆盖台账：${loadError}。主应用其他功能不受影响，可稍后重试。`}
          action={
            <Button type="button" variant="outline" onClick={() => void load()}>
              <RefreshCw />
              重新加载
            </Button>
          }
        />
      </div>
    )
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-2">
          <Database className="size-5" />
          <h1 className="text-lg font-semibold">数据健康</h1>
        </div>
        <div className="flex items-center gap-3 text-xs text-muted-foreground">
          {lastLoadedAt ? <span>更新于 {lastLoadedAt}</span> : null}
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => void load()}
            disabled={loading}
          >
            <RefreshCw className={loading ? "animate-spin" : ""} />
            刷新
          </Button>
        </div>
      </div>

      <div className="space-y-1">
        <p className="text-sm text-muted-foreground">
          每个数据集一行：最近成功到哪、近 {COVERAGE_DAYS} 个交易日缺哪几天、下一步该点什么。
          状态全部来自后端覆盖台账。
        </p>
        <p className="text-xs text-muted-foreground">
          覆盖统计截至最近交易日 {noteDateLabel(target)}
          {target !== today ? "（今天休市）" : ""}。
        </p>
      </div>

      {/* Hints are one-liners on purpose: rate limits and breakers are context,
          not per-dataset failures. */}
      {loadError ? (
        <div className="flex items-start gap-2 rounded-lg border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
          <AlertTriangle className="mt-0.5 size-4 shrink-0" />
          <span>
            数据源暂不可用，无法刷新覆盖状态；下面是最近一次成功加载的结果。
            <button
              type="button"
              className="ml-2 underline underline-offset-2"
              onClick={() => void load()}
            >
              重试
            </button>
          </span>
        </div>
      ) : null}

      {limited && rateLimit ? (
        <div className="flex items-center gap-2 rounded-lg border bg-amber-500/10 px-3 py-2 text-xs text-amber-700 dark:text-amber-400">
          <AlertTriangle className="size-3.5 shrink-0" />
          上游限流中，退避剩余 {Math.max(0, Math.round(rateLimit.backoff_remaining_seconds))} 秒；
          只影响采集速度，不代表数据错误。
        </div>
      ) : null}

      {openBreakers.length > 0 ? (
        <div className="flex items-center gap-2 rounded-lg border bg-amber-500/10 px-3 py-2 text-xs text-amber-700 dark:text-amber-400">
          <ShieldAlert className="size-3.5 shrink-0" />
          数据源熔断冷却中：{openBreakers.join("、")}。冷却结束会自动恢复，暂时会走备用源。
        </div>
      ) : null}

      {sessionHint ? (
        <div
          className={cn(
            "flex items-center gap-2 rounded-lg border px-3 py-2 text-xs",
            sessionHint.tone === "sky"
              ? "bg-sky-500/10 text-sky-700 dark:text-sky-400"
              : "bg-amber-500/10 text-amber-700 dark:text-amber-400"
          )}
        >
          {sessionHint.tone === "sky" ? (
            <Loader2 className="size-3.5 shrink-0 animate-spin" />
          ) : (
            <AlertTriangle className="size-3.5 shrink-0" />
          )}
          {sessionHint.text}
        </div>
      ) : null}

      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground">
        <span className="inline-flex items-center gap-1">
          <span className="size-2 rounded-full bg-emerald-500" /> 正常 {counts.ok}
        </span>
        <span className="inline-flex items-center gap-1">
          <span className="size-2 rounded-full bg-amber-500" /> 缺失 {counts.missing}
        </span>
        <span className="inline-flex items-center gap-1">
          <span className="size-2 rounded-full bg-sky-500" /> 采集中 {counts.collecting}
        </span>
        <span className="inline-flex items-center gap-1">
          <span className="size-2 rounded-full bg-destructive" /> 需关注 {counts.attention}
        </span>
      </div>

      <div className="overflow-hidden rounded-xl bg-card text-sm ring-1 ring-foreground/10">
        <div className="divide-y">
          {rows.length === 0 ? (
            <div className="px-4 py-8 text-center text-sm text-muted-foreground">
              暂无覆盖记录。等待首次采集后这里会出现每个数据集的状态。
            </div>
          ) : (
            rows.map((row) => {
              const cov = row.coverage
              const status = todayStatusText(row, target)
              const error = errorSummary(cov)
              const contract = contractByName.get(cov.dataset)
              return (
                <div
                  key={cov.dataset}
                  className={cn(
                    "flex flex-col gap-3 px-4 py-4 xl:flex-row xl:items-center",
                    row.state === "attention" && "border-l-4 border-l-destructive/70",
                    row.state === "missing" && "border-l-4 border-l-amber-500/70",
                    row.state === "collecting" && "border-l-4 border-l-sky-500/70",
                    row.state === "ok" && "border-l-4 border-l-emerald-500/40"
                  )}
                >
                  <div className="min-w-0 xl:w-56 xl:shrink-0">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="font-medium">
                        {datasetShortLabel(cov.dataset)}
                        <span className="ml-1 text-xs font-normal text-muted-foreground">
                          （{cov.dataset}）
                        </span>
                      </span>
                      <StateBadge state={row.state} />
                    </div>
                    <div className="mt-0.5 text-xs text-muted-foreground">
                      {datasetPurpose(cov.dataset) || contract?.purpose || "—"}
                    </div>
                  </div>

                  <div className="grid flex-1 grid-cols-2 gap-x-6 gap-y-3 sm:grid-cols-3 xl:grid-cols-5">
                    <Field label="最新日期">
                      {cov.snapshot ? (
                        <span className="text-muted-foreground">快照</span>
                      ) : cov.latest_date ? (
                        <>
                          <div className="tabular-nums">{cov.latest_date}</div>
                          <div className="text-[11px] text-muted-foreground">共 {cov.days} 天</div>
                        </>
                      ) : (
                        <span className="text-muted-foreground">—</span>
                      )}
                    </Field>

                    <Field label={`近 ${COVERAGE_DAYS} 天`}>
                      <CoverageStrip coverage={cov} days={days} />
                    </Field>

                    <Field
                      label="今日状态"
                      className="xl:border-l xl:border-border/60 xl:pl-5"
                    >
                      <span className={status.className}>{status.text}</span>
                    </Field>

                    <Field label="最近成功">
                      {cov.last_success_at ? (
                        <span className="tabular-nums" title={dateTimeLabel(cov.last_success_at)}>
                          {timeLabel(cov.last_success_at)}
                        </span>
                      ) : (
                        <span className="text-muted-foreground">从未成功</span>
                      )}
                    </Field>

                    <Field label="最近错误">
                      <span className={error.className} title={error.text}>
                        {error.text}
                      </span>
                    </Field>
                  </div>

                  <div className="flex shrink-0 flex-wrap items-center gap-2 xl:justify-end">
                    {primaryAction(row)}
                    {row.state !== "attention" || cov.status !== "no_data" ? (
                      <Button
                        type="button"
                        variant="ghost"
                        size="xs"
                        onClick={() => setReasonRow(row)}
                      >
                        详情
                      </Button>
                    ) : null}
                  </div>
                </div>
              )
            })
          )}
        </div>
      </div>

      <div className="grid gap-2 sm:grid-cols-3">
        <QuickLink
          to="/datasource/runs"
          icon={History}
          title="运行记录"
          description="逐次采集状态、回退链与原始错误"
        />
        <QuickLink
          to="/datasource/data"
          icon={TableProperties}
          title="数据浏览"
          description="按日期和股票查看已入库的数据"
        />
        <QuickLink
          to="/schedule"
          icon={RefreshCw}
          title="定时调度"
          description="自动采集配置与每轮执行记录"
        />
      </div>

      {backfill ? (
        <BackfillJobDialog
          open
          onOpenChange={(open) => {
            if (!open) {
              setBackfill(null)
              void load(true)
            }
          }}
          dataset={backfill.dataset}
          initialFrom={backfill.from}
          initialTo={backfill.to}
          job={backfill.job ?? null}
          onFinished={() => void load(true)}
        />
      ) : null}

      <Dialog open={reasonRow !== null} onOpenChange={(open) => !open && setReasonRow(null)}>
        <DialogContent className="sm:max-w-lg">
          {reasonRow ? (
            <>
              <DialogHeader>
                <DialogTitle>
                  {datasetShortLabel(reasonRow.coverage.dataset)}（{reasonRow.coverage.dataset}）
                </DialogTitle>
                <DialogDescription>
                  {datasetPurpose(reasonRow.coverage.dataset)} · 覆盖详情与建议动作
                </DialogDescription>
              </DialogHeader>

              <div className="space-y-4">
                <div className="flex flex-wrap items-center gap-2">
                  <StateBadge state={reasonRow.state} />
                  {reasonRow.activeJob ? (
                    <span className="text-xs text-sky-600 dark:text-sky-400">
                      作业 #{reasonRow.activeJob.id} · {reasonRow.activeJob.done_units}/
                      {reasonRow.activeJob.total_units} 单元
                    </span>
                  ) : null}
                </div>

                <p className="text-sm text-muted-foreground">{reasonText(reasonRow)}</p>

                <div className="grid grid-cols-2 gap-x-4 gap-y-2 text-sm">
                  <div>
                    <div className="text-[11px] text-muted-foreground">最新日期</div>
                    <div className="tabular-nums">
                      {reasonRow.coverage.snapshot ? "快照" : reasonRow.coverage.latest_date || "—"}
                    </div>
                  </div>
                  <div>
                    <div className="text-[11px] text-muted-foreground">最早日期</div>
                    <div className="tabular-nums">
                      {reasonRow.coverage.snapshot ? "快照" : reasonRow.coverage.earliest_date || "—"}
                    </div>
                  </div>
                  <div>
                    <div className="text-[11px] text-muted-foreground">有数据天数</div>
                    <div className="tabular-nums">{reasonRow.coverage.days}</div>
                  </div>
                  <div>
                    <div className="text-[11px] text-muted-foreground">上游无数据天数</div>
                    <div className="tabular-nums">{reasonRow.coverage.no_data_days}</div>
                  </div>
                  <div>
                    <div className="text-[11px] text-muted-foreground">最近成功</div>
                    <div className="tabular-nums">
                      {dateTimeLabel(reasonRow.coverage.last_success_at) || "从未成功"}
                    </div>
                  </div>
                  <div>
                    <div className="text-[11px] text-muted-foreground">最近尝试</div>
                    <div className="tabular-nums">
                      {dateTimeLabel(reasonRow.coverage.last_attempt_at) || "—"}
                    </div>
                  </div>
                  <div className="col-span-2">
                    <div className="text-[11px] text-muted-foreground">最近错误码</div>
                    <div className={reasonRow.coverage.last_error_code ? "text-destructive" : ""}>
                      {reasonRow.coverage.last_error_code
                        ? `${errorLabel(reasonRow.coverage.last_error_code)}（${reasonRow.coverage.last_error_code}）`
                        : "无"}
                    </div>
                  </div>
                </div>

                {reasonRow.coverage.recent_missing.length > 0 ? (
                  <div>
                    <div className="mb-1 text-[11px] text-muted-foreground">
                      近 {COVERAGE_DAYS} 个交易日缺失
                    </div>
                    <div className="flex flex-wrap gap-1">
                      {reasonRow.coverage.recent_missing.map((d) => (
                        <span
                          key={d}
                          className="rounded bg-amber-500/10 px-1.5 py-0.5 text-xs tabular-nums text-amber-700 dark:text-amber-400"
                        >
                          {d}
                        </span>
                      ))}
                    </div>
                  </div>
                ) : null}
              </div>

              <DialogFooter>
                <Button asChild variant="outline">
                  <Link to="/datasource/runs">运行记录</Link>
                </Button>
                <Button asChild variant="outline">
                  <Link to="/datasource/data">数据浏览</Link>
                </Button>
                {reasonRow.coverage.status === "failed" ||
                reasonRow.coverage.status === "missing" ? (
                  <Button
                    type="button"
                    onClick={() => {
                      if (
                        reasonRow.coverage.status === "missing" &&
                        canBackfill(reasonRow)
                      ) {
                        openBackfill(reasonRow)
                      } else {
                        void retryDataset(reasonRow.coverage.dataset)
                      }
                      setReasonRow(null)
                    }}
                    disabled={retrying !== null}
                  >
                    {reasonRow.coverage.status === "missing" && canBackfill(reasonRow)
                      ? "补齐历史"
                      : "重试今天"}
                  </Button>
                ) : null}
              </DialogFooter>
            </>
          ) : null}
        </DialogContent>
      </Dialog>
    </div>
  )
}
