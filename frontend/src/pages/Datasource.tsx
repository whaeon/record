import { useCallback, useEffect, useMemo, useState, type ReactNode } from "react"
import { Link } from "react-router-dom"
import {
  AlertTriangle,
  ArrowRight,
  Database,
  History,
  Loader2,
  RefreshCw,
  RotateCcw,
  ShieldAlert,
} from "lucide-react"
import {
  getAutoBackfillStatus,
  getCoverage,
  getDatasets,
  getRouting,
  listBackfillJobs,
  pauseAutoBackfill,
  resumeAutoBackfill,
  runAutoBackfill,
  ackFailure as apiAckFailure,
  collectDataset,
  type AutoBackfillStatus,
  type BackfillJob,
  type DatasetCoverage,
  type DatasetSummary,
  type RoutingInfo,
  recollectDataset,
} from "@/api/datasource"
import { getScheduleSession, runSchedule, type ScheduleSession } from "@/api/schedule"
import { BackfillJobDialog } from "@/components/backfill-job-dialog"
import {
  CoverageStrip,
  HealthBadge,
  type HealthState,
} from "@/components/dataset-health"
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

// 列表排序：问题行置顶，其余按后端返回顺序（接口本身按契约顺序）。
const HEALTH_RANK: Record<HealthState, number> = {
  attention: 0,
  missing: 1,
  collecting: 2,
  ok: 3,
}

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

const ERROR_LABELS: Record<string, string> = {
  rate_limited: "上游限流",
  upstream_timeout: "上游超时",
  upstream_error: "上游错误",
  all_sources_failed: "全部数据源失败",
  not_ready: "该日尚未收盘",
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
  if (coverage.snapshot) {
    if (coverage.status === "missing") {
      return {
        text: coverage.snapshot_date ? "需更新" : "未采集",
        className: "text-amber-600 dark:text-amber-400",
      }
    }
    return { text: "快照已更新", className: "text-emerald-600 dark:text-emerald-400" }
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
    const when = coverage.last_error_date
      ? noteDateLabel(coverage.last_error_date)
      : timeLabel(coverage.last_attempt_at)
    const extra = coverage.unresolved_failed > 1 ? ` 等 ${coverage.unresolved_failed} 天` : ""
    return {
      text: `${when} ${errorLabel(coverage.last_error_code)}${extra}`,
      className: "text-destructive",
    }
  }
  if (coverage.acknowledged_failed > 0) {
    return {
      text: `已确认 ${coverage.acknowledged_failed} 天失败`,
      className: "text-muted-foreground",
    }
  }
  return { text: "无", className: "text-muted-foreground" }
}

function reasonText(row: HealthRow): string {
  const { coverage, activeJob } = row
  if (activeJob) {
    return "后台回填作业正在采集中。可以关闭窗口，进度会保留；完成后本页会自动刷新。"
  }
  if (coverage.snapshot) {
    if (coverage.status === "missing") {
      return coverage.snapshot_date
        ? `最近快照是 ${coverage.snapshot_date}，早于最近交易日，股票名单可能已有新增上市或退市。采集一次即可更新。`
        : "还没有成功采集过股票名单快照。采集一次即可建立当天票数与新增/退市基线。"
    }
    return `最近快照 ${coverage.snapshot_date || "—"}，共 ${coverage.snapshot_rows} 只；与上一次快照相比新增 ${coverage.snapshot_added}、退市 ${coverage.snapshot_retired}。快照每次全量刷新，不做按日缺口判断。`
  }
  if (coverage.status === "no_data") {
    return "上游在可查询区间内没有该数据集的数据，已按「无数据」记录，不是采集故障。常见原因是请求日期早于上游保留窗口（部分上游只保留近 1 个月），换一个更近的区间即可。"
  }
  if (coverage.status === "failed") {
    const when = coverage.last_error_date
      ? `最近未解决的失败是 ${coverage.last_error_date}`
      : "最近有采集失败"
    const more =
      coverage.unresolved_failed > 1
        ? `，共 ${coverage.unresolved_failed} 天未处理${coverage.expired_failed > 0 ? `（其中 ${coverage.expired_failed} 天已超出关注窗口）` : ""}`
        : ""
    return `${when}${more}。可以重试该日；确认是上游限制或一次性故障、不再追补时，标记「已处理」后就不再计入需关注（记录仍保留可查）。`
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
  const [acking, setAcking] = useState(false)
  const [backfill, setBackfill] = useState<BackfillTarget | null>(null)
  const [reasonRow, setReasonRow] = useState<HealthRow | null>(null)
  const [recollectRow, setRecollectRow] = useState<HealthRow | null>(null)
  const [recollecting, setRecollecting] = useState(false)
  const [auto, setAuto] = useState<AutoBackfillStatus | null>(null)
  const [autoBusy, setAutoBusy] = useState(false)

  const today = todayISO()
  const target = lastTradingDayOnOrBefore(today)
  const days = useMemo(() => lastTradingDays(target, COVERAGE_DAYS), [target])

  const load = useCallback(
    async (silent = false) => {
      if (!silent) setLoading(true)
      const [covRes, dsRes, jobRes, routingRes, sessionRes, autoRes] = await Promise.allSettled([
        getCoverage(COVERAGE_DAYS),
        getDatasets(),
        listBackfillJobs(20),
        getRouting(),
        getScheduleSession(target),
        getAutoBackfillStatus(),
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
      if (autoRes.status === "fulfilled") setAuto(autoRes.value)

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
      .sort((a, b) => HEALTH_RANK[a.state] - HEALTH_RANK[b.state] || a.order - b.order)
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

  async function toggleAuto() {
    if (!auto) return
    setAutoBusy(true)
    try {
      const next = auto.paused ? await resumeAutoBackfill() : await pauseAutoBackfill()
      setAuto(next)
      toast.success(next.paused ? "已暂停自动补齐" : "已继续自动补齐")
    } catch (err) {
      toastApiError(err, "切换自动补齐失败")
    } finally {
      setAutoBusy(false)
    }
  }

  async function runAutoNow() {
    setAutoBusy(true)
    try {
      const next = await runAutoBackfill()
      setAuto(next)
      if (next.active_job_id > 0) {
        toast.success("已创建自动补齐作业，进度会显示在下方")
        void load(true)
      } else {
        toast.message("当前没有可补的缺口，或今日配额已用完")
      }
    } catch (err) {
      toastApiError(err, "启动自动补齐失败")
    } finally {
      setAutoBusy(false)
    }
  }

  async function retryDataset(dataset: string) {
    setRetrying(dataset)
    try {
      const snapshot = Boolean(contractByName.get(dataset)?.snapshot)
      if (snapshot) {
        // A snapshot refresh is a single-dataset fetch: do not start a full
        // collection round for the whole day just because the universe is stale.
        const res = await collectDataset(dataset)
        toast.success(
          res.skipped
            ? `${datasetShortLabel(dataset)}今日快照已是最新`
            : `已更新${datasetShortLabel(dataset)}：${res.rows_written} 行`
        )
      } else {
        const run = await runSchedule(target)
        toast.success(`已触发 ${noteDateLabel(target)} 采集：${run.status}`)
      }
      await load(true)
    } catch (err) {
      toastApiError(err, "触发今日采集失败")
    } finally {
      setRetrying(null)
    }
  }

  async function forceRecollect(row: HealthRow) {
    setRecollecting(true)
    try {
      const res = await recollectDataset(row.coverage.dataset, target)
      const diff = res.diff
      if (!diff) {
        toast.success(`已重采 ${datasetShortLabel(row.coverage.dataset)}`, {
          description: `写入 ${res.rows_written} 行`,
        })
      } else {
        toast.success(`已重采 ${datasetShortLabel(row.coverage.dataset)}`, {
          description: `新增 ${diff.added}、更新 ${diff.updated}、删除 ${diff.deleted} 行`,
        })
      }
      setRecollectRow(null)
      await load(true)
    } catch (err) {
      toastApiError(err, "强制重采失败")
    } finally {
      setRecollecting(false)
    }
  }

  async function ackFailures(dataset: string, date?: string) {
    setAcking(true)
    try {
      const cov = await apiAckFailure(dataset, date)
      toast.success(
        date
          ? `已标记 ${date} 的失败为已处理`
          : `已标记全部失败为已处理（未解决剩余 ${cov.unresolved_failed} 天）`
      )
      setReasonRow(null)
      await load(true)
    } catch (err) {
      toastApiError(err, "标记已处理失败")
    } finally {
      setAcking(false)
    }
  }

  function canBackfill(row: HealthRow): boolean {
    const contract = contractByName.get(row.coverage.dataset)
    return !row.coverage.snapshot && contract?.backfillable !== false
  }

  // 需要关注但失败不在最近交易日时，主按钮就是「查看原因」，行尾不再重复一个入口。
  function reasonIsPrimary(row: HealthRow): boolean {
    if (row.state !== "attention") return false
    const cov = row.coverage
    if (cov.status === "no_data") return true
    return Boolean(cov.last_error_date && cov.last_error_date !== target)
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
          <Link to="/datasource/runs">查看采集记录</Link>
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
      const failedToday =
        !row.coverage.last_error_date || row.coverage.last_error_date === target
      if (!failedToday) {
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
      if (row.coverage.snapshot) {
        return (
          <Button
            type="button"
            size="sm"
            onClick={() => void retryDataset(row.coverage.dataset)}
            disabled={retrying !== null}
          >
            {retrying === row.coverage.dataset ? <Loader2 className="animate-spin" /> : <RotateCcw />}
            采集快照
          </Button>
        )
      }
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
      <div className="min-h-0 flex-1 space-y-4 overflow-y-auto">
        <PageHeader icon={Database} title="数据健康" description="数据集覆盖、采集状态与下一步操作。" />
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
    <div className="min-h-0 flex-1 space-y-4 overflow-y-auto max-md:space-y-3 max-md:pb-4">
      <PageHeader
        icon={Database}
        title="数据健康"
        description={
          <>
            <p>
              每个数据集一行：最近成功到哪、近 {COVERAGE_DAYS} 个交易日缺哪几天、下一步该点什么。
              状态全部来自后端覆盖台账。
            </p>
            <p>
              覆盖统计截至最近交易日 {noteDateLabel(target)}
              {target !== today ? "（今天休市）" : ""}。
            </p>
          </>
        }
        actions={
          <>
            {lastLoadedAt ? (
              <span className="text-xs text-muted-foreground">更新于 {lastLoadedAt}</span>
            ) : null}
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
          </>
        }
      />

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

      {auto ? (
        <div className="rounded-lg border px-3 py-2.5">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
            <div className="flex items-center gap-2 text-xs font-medium">
              <History className="size-3.5" />
              自动补齐
            </div>
            <span
              className={cn(
                "rounded px-1.5 py-0.5 text-[11px]",
                !auto.enabled
                  ? "bg-muted text-muted-foreground"
                  : auto.paused
                    ? "bg-amber-500/10 text-amber-700 dark:text-amber-400"
                    : auto.window_active
                      ? "bg-emerald-500/10 text-emerald-700 dark:text-emerald-400"
                      : "bg-sky-500/10 text-sky-700 dark:text-sky-400"
              )}
            >
              {!auto.enabled
                ? "未启用"
                : auto.paused
                  ? "已暂停"
                  : auto.window_active
                    ? "运行窗口内"
                    : "等待窗口"}
            </span>
            <span className="text-xs text-muted-foreground">
              今日 {Math.min(auto.units_today, auto.max_units)}/{auto.max_units} 单元
              {auto.units_today >= auto.max_units ? "（今日配额已用完）" : ""} · 窗口{" "}
              {auto.window} · 回看 {auto.lookback_days} 天 · 同一缺口最多尝试 {auto.max_attempts} 次
            </span>
            <div className="ml-auto flex items-center gap-2 max-md:ml-0 max-md:w-full max-md:flex-wrap">
              <Button
                type="button"
                variant="outline"
                size="sm"
                className="max-md:flex-1"
                onClick={() => void runAutoNow()}
                disabled={autoBusy || !auto.enabled}
              >
                立即补一次
              </Button>
              <Button
                type="button"
                variant="outline"
                size="sm"
                className="max-md:flex-1"
                onClick={() => void toggleAuto()}
                disabled={autoBusy || !auto.enabled}
              >
                {auto.paused ? "继续" : "暂停"}
              </Button>
            </div>
          </div>
          <p className="mt-1 text-[11px] text-muted-foreground">
            {auto.active_job_id > 0
              ? `正在补齐 ${auto.active_dataset ? datasetShortLabel(auto.active_dataset) : ""} ${auto.active_done}/${auto.active_total}${auto.active_unit ? ` · ${auto.active_unit}` : ""}`
              : auto.last_plan
                ? `上次：${auto.last_plan}`
                : auto.units_today > 0
                  ? `今日已处理 ${auto.units_today} 个单元；空闲时按缺口从近到远补。`
                  : "还没有自动补齐记录；空闲时按缺口从近到远补。"}
            {auto.enabled && !auto.paused && auto.next_run_at ? ` · 下次运行 ${auto.next_run_at}` : ""}
          </p>
        </div>
      ) : null}

      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground">
        <span className="inline-flex items-center gap-1">
          <span className="size-2 rounded-full bg-emerald-500" /> 正常 {counts.ok}
        </span>
        <span className="inline-flex items-center gap-1">
          <span className="size-2 rounded-full bg-amber-500" /> 缺失/需更新 {counts.missing}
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
                    "flex flex-col gap-3 px-4 py-4 xl:flex-row xl:items-center max-md:gap-2 max-md:px-3 max-md:py-3",
                    row.state === "attention" && "border-l-4 border-l-destructive/70",
                    row.state === "missing" && "border-l-4 border-l-amber-500/70",
                    row.state === "collecting" && "border-l-4 border-l-sky-500/70",
                    row.state === "ok" && "border-l-4 border-l-emerald-500/40"
                  )}
                >
                  <div className="min-w-0 xl:w-56 xl:shrink-0">
                    <div className="flex flex-wrap items-center gap-2">
                      <Link
                        to={`/datasource/${encodeURIComponent(cov.dataset)}`}
                        className="font-medium underline-offset-2 hover:underline"
                        title="查看数据集详情：覆盖、最近运行、浏览数据、补齐历史"
                      >
                        {datasetShortLabel(cov.dataset)}
                        <span className="ml-1 text-xs font-normal text-muted-foreground">
                          （{cov.dataset}）
                        </span>
                      </Link>
                      <HealthBadge state={row.state} snapshot={cov.snapshot} />
                    </div>
                    <div className="mt-0.5 text-xs text-muted-foreground">
                      {datasetPurpose(cov.dataset) || contract?.purpose || "—"}
                    </div>
                  </div>

                  <div className="grid flex-1 grid-cols-2 gap-x-6 gap-y-3 sm:grid-cols-3 xl:grid-cols-5 max-md:gap-x-3 max-md:gap-y-2">
                    {cov.snapshot ? (
                      <>
                        <Field label="最近快照">
                          {cov.snapshot_date ? (
                            <>
                              <div className="tabular-nums">{cov.snapshot_date}</div>
                              <div className="text-[11px] text-muted-foreground">
                                {timeLabel(cov.last_success_at)}
                              </div>
                            </>
                          ) : (
                            <span className="text-muted-foreground">未采集</span>
                          )}
                        </Field>

                        <Field label="当前票数">
                          {cov.snapshot_date ? (
                            <span className="tabular-nums">
                              {cov.snapshot_rows.toLocaleString()} 只
                            </span>
                          ) : (
                            <span className="text-muted-foreground">—</span>
                          )}
                        </Field>

                        <Field
                          label="本次变化"
                          className="xl:border-l xl:border-border/60 xl:pl-5"
                        >
                          {cov.snapshot_date ? (
                            <span className="tabular-nums text-xs">
                              <span className="text-emerald-600 dark:text-emerald-400">
                                +{cov.snapshot_added}
                              </span>
                              <span className="text-muted-foreground"> / </span>
                              <span className="text-destructive">
                                −{cov.snapshot_retired}
                              </span>
                            </span>
                          ) : (
                            <span className="text-muted-foreground">—</span>
                          )}
                        </Field>

                        <Field label="今日状态">
                          <span className={status.className}>{status.text}</span>
                        </Field>

                        <Field label="最近错误">
                          <span className={error.className} title={error.text}>
                            {error.text}
                          </span>
                        </Field>
                      </>
                    ) : (
                      <>
                        <Field label="最新日期">
                          {cov.latest_date ? (
                            <>
                              <div className="tabular-nums">{cov.latest_date}</div>
                              <div className="text-[11px] text-muted-foreground">
                                共 {cov.days} 天
                              </div>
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
                            <span
                              className="tabular-nums"
                              title={dateTimeLabel(cov.last_success_at)}
                            >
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
                      </>
                    )}
                  </div>

                  <div className="flex shrink-0 flex-wrap items-center gap-2 xl:justify-end max-md:w-full">
                    {primaryAction(row)}
                    {row.coverage.snapshot || row.state === "collecting" ? null : (
                      <Button
                        type="button"
                        variant="outline"
                        size="xs"
                        onClick={() => setRecollectRow(row)}
                      >
                        强制重采
                      </Button>
                    )}
                    {reasonIsPrimary(row) ? null : (
                      <Button
                        type="button"
                        variant="ghost"
                        size="xs"
                        onClick={() => setReasonRow(row)}
                      >
                        原因
                      </Button>
                    )}
                  </div>
                </div>
              )
            })
          )}
        </div>
      </div>

      <div className="grid gap-2">
        <QuickLink
          to="/datasource/runs"
          icon={History}
          title="采集记录"
          description="每轮采集、数据集步骤与上游原因"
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

      <AlertDialog
        open={recollectRow !== null}
        onOpenChange={(open) => !open && setRecollectRow(null)}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              强制重采 {recollectRow ? datasetShortLabel(recollectRow.coverage.dataset) : ""}
            </AlertDialogTitle>
            <AlertDialogDescription>
              会重新请求上游并<strong>替换</strong> {recollectRow?.coverage.dataset} 在 {noteDateLabel(target)}
              的已存数据；新数据不完整时保留旧数据并记失败。返回新增 / 更新 / 删除行数。
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={recollecting}>取消</AlertDialogCancel>
            <AlertDialogAction
              disabled={recollecting}
              onClick={(event) => {
                event.preventDefault()
                if (recollectRow) void forceRecollect(recollectRow)
              }}
            >
              {recollecting ? <Loader2 className="animate-spin" /> : null}
              确认重采
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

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
                  <HealthBadge state={reasonRow.state} />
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
                    <div className="text-[11px] text-muted-foreground">最近未解决失败</div>
                    <div className={reasonRow.coverage.last_error_code ? "text-destructive" : ""}>
                      {reasonRow.coverage.last_error_code
                        ? `${reasonRow.coverage.last_error_date || "—"} · ${errorLabel(
                            reasonRow.coverage.last_error_code
                          )}（${reasonRow.coverage.last_error_code}）`
                        : "无"}
                    </div>
                  </div>
                </div>

                {reasonRow.coverage.unresolved_failed > 0 ||
                reasonRow.coverage.acknowledged_failed > 0 ? (
                  <div className="space-y-2 rounded-lg border bg-muted/30 p-3">
                    <div className="text-xs text-muted-foreground">
                      未解决失败 {reasonRow.coverage.unresolved_failed} 天
                      {reasonRow.coverage.expired_failed > 0
                        ? `（其中 ${reasonRow.coverage.expired_failed} 天已超出 30 个交易日关注窗口）`
                        : ""}
                      {reasonRow.coverage.acknowledged_failed > 0
                        ? ` · 已确认 ${reasonRow.coverage.acknowledged_failed} 天`
                        : ""}
                    </div>
                    {reasonRow.coverage.unresolved_failed > 0 ? (
                      <div className="flex flex-wrap gap-2">
                        {reasonRow.coverage.last_error_date ? (
                          <Button
                            type="button"
                            size="xs"
                            onClick={() =>
                              void ackFailures(
                                reasonRow.coverage.dataset,
                                reasonRow.coverage.last_error_date
                              )
                            }
                            disabled={acking}
                          >
                            {acking ? <Loader2 className="animate-spin" /> : null}
                            标记 {reasonRow.coverage.last_error_date} 已处理
                          </Button>
                        ) : null}
                        {reasonRow.coverage.unresolved_failed > 1 ? (
                          <Button
                            type="button"
                            size="xs"
                            variant="outline"
                            onClick={() => void ackFailures(reasonRow.coverage.dataset)}
                            disabled={acking}
                          >
                            全部标记已处理
                          </Button>
                        ) : null}
                      </div>
                    ) : null}
                    <Link
                      to={`/datasource/${encodeURIComponent(reasonRow.coverage.dataset)}`}
                      className="inline-block text-[11px] text-muted-foreground underline-offset-2 hover:text-foreground hover:underline"
                    >
                      在数据集详情里逐日确认/撤销
                    </Link>
                  </div>
                ) : null}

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
                  <Link to={`/datasource/runs?dataset=${encodeURIComponent(reasonRow.coverage.dataset)}`}>
                    采集记录
                  </Link>
                </Button>
                <Button asChild variant="outline">
                  <Link
                    to={`/datasource/${encodeURIComponent(reasonRow.coverage.dataset)}?tab=data`}
                  >
                    查看数据
                  </Link>
                </Button>
                <Button asChild variant="outline">
                  <Link to={`/datasource/${encodeURIComponent(reasonRow.coverage.dataset)}`}>
                    数据集详情
                  </Link>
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
