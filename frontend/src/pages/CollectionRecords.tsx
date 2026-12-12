import { useCallback, useEffect, useMemo, useState } from "react"
import {
  AlertTriangle,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Clock,
  Copy,
  Database,
  History,
  Loader2,
  Play,
  RefreshCw,
  RotateCcw,
  ShieldAlert,
  SkipForward,
  XCircle,
} from "lucide-react"
import {
  getDatasets,
  getRun,
  listBackfillJobs,
  type BackfillJob,
  type DatasetSummary,
  type FetchRun,
} from "@/api/datasource"
import {
  getScheduleConfig,
  getScheduleSession,
  listScheduleRuns,
  retryScheduleRun,
  runSchedule,
  type ScheduleConfig,
  type ScheduleRun,
  type ScheduleSession,
  type ScheduleStep,
} from "@/api/schedule"
import { BackfillJobDialog } from "@/components/backfill-job-dialog"
import {
  describeErrorText,
  summarizeRunError,
  toneChipClass,
  toneClass,
} from "@/components/collect-error"
import { DatePicker } from "@/components/date-picker"
import { EmptyState } from "@/components/empty-state"
import { ListSkeleton } from "@/components/skeletons"
import { Button } from "@/components/ui/button"
import { datasetShortLabel, sourceLabel } from "@/lib/datasets"
import { todayISO } from "@/lib/date"
import { toastApiError } from "@/lib/notify"
import { toast } from "sonner"
import { cn } from "cn"

const POLL_MS = 10000

const RUN_STATUS_META: Record<string, { label: string; className: string }> = {
  success: { label: "成功", className: "bg-emerald-500/10 text-emerald-600 dark:text-emerald-400" },
  failed: { label: "失败", className: "bg-destructive/10 text-destructive" },
  skipped: { label: "跳过", className: "bg-amber-500/10 text-amber-600 dark:text-amber-400" },
  running: { label: "运行中", className: "bg-sky-500/10 text-sky-600 dark:text-sky-400" },
}

const STEP_STATUS_META: Record<string, { label: string; className: string }> = {
  success: { label: "成功", className: "text-emerald-600 dark:text-emerald-400" },
  failed: { label: "失败", className: "text-destructive" },
  skipped: { label: "跳过", className: "text-amber-600 dark:text-amber-400" },
  running: { label: "运行中", className: "text-sky-600 dark:text-sky-400" },
}

const JOB_STATUS_META: Record<string, { label: string; className: string }> = {
  pending: { label: "排队中", className: "text-sky-600 dark:text-sky-400" },
  running: { label: "运行中", className: "text-sky-600 dark:text-sky-400" },
  success: { label: "成功", className: "text-emerald-600 dark:text-emerald-400" },
  partial: { label: "部分成功", className: "text-amber-600 dark:text-amber-400" },
  failed: { label: "失败", className: "text-destructive" },
  cancelled: { label: "已取消", className: "text-muted-foreground" },
}

const TRIGGER_LABEL: Record<string, string> = {
  auto: "定时",
  manual: "手动",
  retry: "重试",
}

const FETCH_STATUS_LABEL: Record<string, string> = {
  success: "成功",
  failed: "失败",
  invalid: "无效",
  running: "运行中",
}

const STEP_EXTRA_LABELS: Record<string, string> = {
  selection: "自动选股",
  datasource: "数据源服务",
}

const STATUS_OPTIONS = [
  { value: "attention", label: "需关注" },
  { value: "all", label: "全部" },
  { value: "failed", label: "失败" },
  { value: "skipped", label: "跳过" },
  { value: "running", label: "运行中" },
  { value: "success", label: "成功" },
]

function stepLabel(name: string): string {
  return STEP_EXTRA_LABELS[name] ?? datasetShortLabel(name)
}

function timeLabel(rfc3339: string | null | undefined): string {
  if (!rfc3339) return ""
  const d = new Date(rfc3339)
  if (Number.isNaN(d.getTime())) return rfc3339
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

function dateTimeLabel(rfc3339: string | null | undefined): string {
  if (!rfc3339) return ""
  const d = new Date(rfc3339)
  if (Number.isNaN(d.getTime())) return rfc3339
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

async function copyText(text: string, okMessage = "已复制") {
  try {
    await navigator.clipboard.writeText(text)
    toast.success(okMessage)
  } catch {
    toast.error("复制失败，请手动选择文本")
  }
}

function CopyButton({ text, label = "复制" }: { text: string; label?: string }) {
  return (
    <Button type="button" variant="ghost" size="xs" onClick={() => void copyText(text)}>
      <Copy />
      {label}
    </Button>
  )
}

type Attempt = {
  source?: string
  outcome?: string
  code?: string
  rows?: number
  elapsed_ms?: number
}

function parseAttempts(raw: string): Attempt[] {
  if (!raw) return []
  try {
    const parsed = JSON.parse(raw) as unknown
    if (Array.isArray(parsed)) return parsed as Attempt[]
    const wrapped = parsed as { attempts?: Attempt[] }
    return Array.isArray(wrapped.attempts) ? wrapped.attempts : []
  } catch {
    return []
  }
}

function attemptChain(raw: string): string {
  const list = parseAttempts(raw)
  if (list.length === 0) return ""
  return list
    .map((a) => {
      const src = sourceLabel(String(a.source ?? "?"))
      const outcome = String(a.outcome ?? "?")
      const code = a.code ? `(${a.code})` : ""
      const rows = a.rows != null ? ` ${a.rows}行` : ""
      const ms = a.elapsed_ms != null ? ` ${a.elapsed_ms}ms` : ""
      return `${src}:${outcome}${code}${rows}${ms}`
    })
    .join(" › ")
}

function FoldedPre({
  title,
  text,
  tone = "",
}: {
  title: string
  text: string
  tone?: string
}) {
  return (
    <details className="group">
      <summary className="flex cursor-pointer list-none items-center gap-1.5 text-[11px] font-medium text-muted-foreground hover:text-foreground">
        <ChevronRight className="size-3 transition-transform group-open:rotate-90" />
        {title}
      </summary>
      <div className="mt-1 flex items-start gap-2">
        <pre
          className={cn(
            "max-h-64 flex-1 overflow-auto whitespace-pre-wrap break-all rounded bg-muted/60 p-2 text-[11px] leading-relaxed",
            tone
          )}
        >
          {text}
        </pre>
        <CopyButton text={text} />
      </div>
    </details>
  )
}

// FetchRunDetail 展示一个步骤对应的原始采集请求：源、回退链、错误与响应。
function FetchRunDetail({ runID }: { runID: number }) {
  const [run, setRun] = useState<FetchRun | null>(null)
  const [loading, setLoading] = useState(true)

  useEffect(() => {
    let cancelled = false
    getRun(runID)
      .then((r) => {
        if (!cancelled) setRun(r)
      })
      .catch((err) => {
        if (!cancelled) toastApiError(err, "加载采集请求失败")
      })
      .finally(() => {
        if (!cancelled) setLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [runID])

  if (loading) {
    return (
      <div className="flex items-center gap-2 py-2 text-[11px] text-muted-foreground">
        <Loader2 className="size-3 animate-spin" />
        加载采集请求 #{runID}…
      </div>
    )
  }
  if (!run) {
    return <p className="py-2 text-[11px] text-muted-foreground">采集请求 #{runID} 不可用</p>
  }

  const chain = attemptChain(run.attempts)
  const detail = [run.error_code ? `code: ${run.error_code}` : "", run.error_detail]
    .filter(Boolean)
    .join("\n")

  return (
    <div className="space-y-2 rounded-md border bg-background/60 p-2.5">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-[11px]">
        <span className="font-medium">采集请求 #{run.id}</span>
        <span className="text-muted-foreground">
          {FETCH_STATUS_LABEL[run.status] ?? run.status} · {run.rows_fetched} 行 ·{" "}
          {run.source ? sourceLabel(run.source) : "—"}
        </span>
        <span className="tabular-nums text-muted-foreground">
          {dateTimeLabel(run.started_at)} → {timeLabel(run.finished_at) || "—"}
        </span>
      </div>
      {run.params ? (
        <div className="text-[11px] text-muted-foreground">
          参数 <code className="rounded bg-muted px-1">{run.params}</code>
        </div>
      ) : null}
      {chain ? <FoldedPre title="回退链（按尝试顺序）" text={chain} /> : null}
      {detail ? <FoldedPre title="错误" text={detail} tone="text-destructive" /> : null}
      {run.raw_payload ? <FoldedPre title="原始响应" text={run.raw_payload} /> : null}
    </div>
  )
}

function StepRow({ step }: { step: ScheduleStep }) {
  const [open, setOpen] = useState(false)
  const meta = STEP_STATUS_META[step.status] ?? { label: step.status, className: "" }
  const kind = step.error || step.detail ? describeErrorText(step.error || step.detail) : null
  const hasDetail = Boolean(step.run_id) || Boolean(step.error) || Boolean(step.detail)

  return (
    <div className="rounded-md border bg-background/40">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 px-2.5 py-2 text-xs">
        <span className={cn("inline-flex w-4 justify-center", meta.className)}>
          {step.status === "success" ? <CheckCircle2 className="size-3.5" /> : null}
          {step.status === "failed" ? <XCircle className="size-3.5" /> : null}
          {step.status === "skipped" ? <SkipForward className="size-3.5" /> : null}
          {step.status === "running" ? <Loader2 className="size-3.5 animate-spin" /> : null}
        </span>
        <span className="font-medium">{stepLabel(step.name)}</span>
        <span className={meta.className}>{meta.label}</span>
        {step.rows != null ? (
          <span className="tabular-nums text-muted-foreground">{step.rows} 行</span>
        ) : null}
        {kind ? (
          <span className={cn("rounded px-1.5 py-0.5 text-[11px]", toneChipClass(kind.tone))}>
            {kind.label}
          </span>
        ) : null}
        {step.run_id ? (
          <span className="text-muted-foreground">请求 #{step.run_id}</span>
        ) : null}
        <div className="flex-1" />
        {hasDetail ? (
          <Button type="button" variant="ghost" size="xs" onClick={() => setOpen((v) => !v)}>
            {open ? <ChevronDown /> : <ChevronRight />}
            {open ? "收起" : "详情"}
          </Button>
        ) : null}
      </div>
      {open ? (
        <div className="space-y-2 border-t px-2.5 py-2">
          {kind ? (
            <p className={cn("text-[11px]", toneClass(kind.tone))}>
              {kind.label}：{kind.hint}
            </p>
          ) : null}
          {step.detail ? (
            <p className="text-[11px] text-muted-foreground">{step.detail}</p>
          ) : null}
          {step.error ? <FoldedPre title="步骤错误原文" text={step.error} tone="text-destructive" /> : null}
          {step.run_id ? <FetchRunDetail key={step.run_id} runID={step.run_id} /> : null}
          {!step.run_id && (step.error || step.detail) ? (
            <p className="text-[11px] text-muted-foreground">
              该步骤没有写入采集请求记录：失败发生在调用数据源之前（如数据源服务不可用、整轮跳过），或该步骤本身不采集数据（如选股计算）。
            </p>
          ) : null}
        </div>
      ) : null}
    </div>
  )
}

function SessionLine({ date }: { date: string }) {
  const [session, setSession] = useState<ScheduleSession | null>(null)
  const [loading, setLoading] = useState(true)

  useEffect(() => {
    let cancelled = false
    getScheduleSession(date)
      .then((s) => {
        if (!cancelled) setSession(s)
      })
      .catch(() => {
        if (!cancelled) setSession(null)
      })
      .finally(() => {
        if (!cancelled) setLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [date])

  if (loading) {
    return (
      <div className="flex items-center gap-2 text-[11px] text-muted-foreground">
        <Loader2 className="size-3 animate-spin" />
        加载当日会话…
      </div>
    )
  }
  if (!session) {
    return <p className="text-[11px] text-muted-foreground">当日没有采集会话记录（手动或重试触发）。</p>
  }

  const statusLabel: Record<string, string> = {
    pending: "等待下一轮",
    running: "采集中",
    success: "当日已齐全",
    needs_attention: "需人工关注",
  }
  const pending = session.incomplete_datasets.map(datasetShortLabel).join("、")

  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-muted-foreground">
      <span className="font-medium text-foreground">当日会话</span>
      <span>{statusLabel[session.status] ?? session.status}</span>
      <span className="tabular-nums">
        第 {session.round} 轮 · 已齐 {session.complete_datasets.length}/{session.datasets.length}
      </span>
      {pending ? <span>待补 {pending}</span> : null}
      {session.next_retry_at ? (
        <span className="tabular-nums">下次 {timeLabel(session.next_retry_at)}</span>
      ) : null}
      {session.selection_done ? <span>✓ 已选股</span> : null}
    </div>
  )
}

function RunRow({
  run,
  onRetry,
  retrying,
}: {
  run: ScheduleRun
  onRetry: (run: ScheduleRun) => void
  retrying: boolean
}) {
  const [open, setOpen] = useState(false)
  const meta = RUN_STATUS_META[run.status] ?? { label: run.status, className: "" }
  const steps = run.steps ?? []
  const failedSteps = steps.filter((s) => s.status === "failed")
  const skippedSteps = steps.filter((s) => s.status === "skipped")
  const summary = summarizeRunError(run.error, steps)
  const canRetry = run.status === "failed" || run.status === "skipped"

  return (
    <div
      className={cn(
        "border-l-4",
        run.status === "failed" && "border-l-destructive/70",
        run.status === "skipped" && "border-l-amber-500/70",
        run.status === "running" && "border-l-sky-500/70",
        run.status === "success" && "border-l-emerald-500/30"
      )}
    >
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5 px-3 py-2.5 text-sm">
        <button
          type="button"
          className="inline-flex size-5 shrink-0 items-center justify-center rounded text-muted-foreground hover:bg-muted"
          aria-label={open ? "收起" : "展开"}
          onClick={() => setOpen((v) => !v)}
        >
          {open ? <ChevronDown className="size-4" /> : <ChevronRight className="size-4" />}
        </button>
        <span className="font-medium tabular-nums">{run.date}</span>
        <span className="text-xs text-muted-foreground">第 {run.round ?? 1} 轮</span>
        <span className="text-xs text-muted-foreground">{TRIGGER_LABEL[run.trigger] ?? run.trigger}</span>
        <span className={cn("rounded px-1.5 py-0.5 text-xs font-medium", meta.className)}>
          {meta.label}
        </span>
        <span className="text-xs text-muted-foreground tabular-nums">
          {timeLabel(run.started_at)} → {timeLabel(run.finished_at) || "—"}
        </span>
        <span className="text-xs text-muted-foreground">
          {steps.length} 步
          {failedSteps.length > 0 ? ` · ${failedSteps.length} 失败` : ""}
          {skippedSteps.length > 0 ? ` · ${skippedSteps.length} 跳过` : ""}
        </span>
        {summary ? (
          <span className={cn("text-xs", toneClass(summary.kind.tone))}>
            {summary.kind.label}
          </span>
        ) : null}
        <div className="flex-1" />
        {canRetry ? (
          <Button
            type="button"
            variant="outline"
            size="xs"
            onClick={() => onRetry(run)}
            disabled={retrying}
          >
            {retrying ? <Loader2 className="animate-spin" /> : <RotateCcw />}
            重试
          </Button>
        ) : null}
      </div>

      {open ? (
        <div className="space-y-2.5 border-t bg-muted/20 px-3 py-3">
          <SessionLine key={run.date} date={run.date} />

          {summary ? (
            <div className={cn("rounded-md px-2.5 py-2 text-xs", toneChipClass(summary.kind.tone))}>
              <span className="font-medium">{summary.kind.label}</span>
              <span className="ml-2 opacity-90">{summary.kind.hint}</span>
            </div>
          ) : null}

          <div className="space-y-1.5">
            <div className="text-[11px] font-medium text-muted-foreground">数据集步骤</div>
            {steps.length === 0 ? (
              <p className="text-[11px] text-muted-foreground">本轮没有步骤记录。</p>
            ) : (
              steps.map((s, i) => <StepRow key={`${s.name}-${i}`} step={s} />)
            )}
          </div>

          {run.error ? <FoldedPre title="本轮错误原文" text={run.error} tone="text-destructive" /> : null}
          {run.retry_of ? (
            <p className="text-[11px] text-muted-foreground">重试自第 {run.retry_of} 号记录</p>
          ) : null}
        </div>
      ) : null}
    </div>
  )
}

function BackfillJobs({
  jobs,
  onMonitor,
}: {
  jobs: BackfillJob[]
  onMonitor: (job: BackfillJob) => void
}) {
  if (jobs.length === 0) {
    return <p className="text-xs text-muted-foreground">暂无回填作业。可从「数据健康」页的「补齐历史」发起。</p>
  }
  return (
    <div className="divide-y">
      {jobs.map((job) => {
        const meta = JOB_STATUS_META[job.status] ?? { label: job.status, className: "" }
        const active = job.status === "pending" || job.status === "running"
        const pct =
          job.total_units > 0 ? Math.min(100, Math.round((job.done_units / job.total_units) * 100)) : 0
        return (
          <div key={job.id} className="flex flex-wrap items-center gap-x-3 gap-y-1.5 px-3 py-2 text-xs">
            <span className="font-medium tabular-nums">#{job.id}</span>
            <span className="font-medium">{datasetShortLabel(job.dataset)}</span>
            <span className="tabular-nums text-muted-foreground">
              {job.from} ~ {job.to}
            </span>
            <span className={cn("font-medium", meta.className)}>{meta.label}</span>
            <span className="tabular-nums text-muted-foreground">
              {job.done_units}/{job.total_units} 单元 · 写入 {job.rows_written} 行
              {job.failed_units > 0 ? ` · 失败 ${job.failed_units}` : ""}
            </span>
            {active ? (
              <span className="flex items-center gap-1.5 text-muted-foreground">
                <span className="h-1.5 w-24 overflow-hidden rounded-full bg-muted">
                  <span
                    className="block h-full rounded-full bg-primary"
                    style={{ width: `${pct}%` }}
                  />
                </span>
                {pct}%
              </span>
            ) : (
              <span className="tabular-nums text-muted-foreground">
                {dateTimeLabel(job.finished_at || job.updated_at)}
              </span>
            )}
            <div className="flex-1" />
            <Button type="button" variant="ghost" size="xs" onClick={() => onMonitor(job)}>
              {active ? <Loader2 className="animate-spin" /> : <ChevronRight />}
              查看进度
            </Button>
          </div>
        )
      })}
    </div>
  )
}

export default function CollectionRecordsPage() {
  const [config, setConfig] = useState<ScheduleConfig | null>(null)
  const [runs, setRuns] = useState<ScheduleRun[]>([])
  const [jobs, setJobs] = useState<BackfillJob[]>([])
  const [datasets, setDatasets] = useState<DatasetSummary[]>([])
  const [loading, setLoading] = useState(true)
  const [loadedOnce, setLoadedOnce] = useState(false)
  const [loadError, setLoadError] = useState("")
  const [statusFilter, setStatusFilter] = useState("attention")
  const [datasetFilter, setDatasetFilter] = useState("")
  const [from, setFrom] = useState("")
  const [to, setTo] = useState("")
  const [limit, setLimit] = useState("50")
  const [runningNow, setRunningNow] = useState(false)
  const [retryingID, setRetryingID] = useState<number | null>(null)
  const [monitorJob, setMonitorJob] = useState<BackfillJob | null>(null)

  const load = useCallback(
    async (silent = false) => {
      if (!silent) setLoading(true)
      const [cfgRes, runsRes, jobsRes, dsRes] = await Promise.allSettled([
        getScheduleConfig(),
        listScheduleRuns(Number(limit) || 50),
        listBackfillJobs(10),
        getDatasets(),
      ])

      if (runsRes.status === "fulfilled") {
        setRuns(runsRes.value)
        setLoadError("")
      } else {
        const err = runsRes.reason
        setLoadError(err instanceof Error ? err.message : "采集记录暂不可用")
      }
      if (cfgRes.status === "fulfilled") setConfig(cfgRes.value)
      if (jobsRes.status === "fulfilled") setJobs(jobsRes.value)
      if (dsRes.status === "fulfilled") setDatasets(dsRes.value)

      setLoadedOnce(true)
      if (!silent) setLoading(false)
    },
    [limit]
  )

  useEffect(() => {
    void load()
  }, [load])

  const hasRunningRun = runs.some((r) => r.status === "running")
  const hasActiveJob = jobs.some((j) => j.status === "pending" || j.status === "running")
  useEffect(() => {
    if (!hasRunningRun && !hasActiveJob) return
    const timer = window.setInterval(() => void load(true), POLL_MS)
    return () => window.clearInterval(timer)
  }, [hasRunningRun, hasActiveJob, load])

  const datasetOptions = useMemo(() => {
    if (datasets.length > 0) return datasets.map((d) => d.name)
    return config?.datasets ?? []
  }, [datasets, config])

  const filteredRuns = useMemo(() => {
    const list = runs.filter((run) => {
      if (statusFilter === "attention") {
        if (run.status !== "failed" && run.status !== "skipped") return false
      } else if (statusFilter !== "all" && run.status !== statusFilter) {
        return false
      }
      if (datasetFilter) {
        const names = (run.steps ?? []).map((s) => s.name)
        if (!names.includes(datasetFilter)) return false
      }
      if (from && run.date < from) return false
      if (to && run.date > to) return false
      return true
    })
    const rank = (status: string) =>
      status === "failed" ? 0 : status === "skipped" ? 1 : status === "running" ? 2 : 3
    return list.sort((a, b) => {
      const byRank = rank(a.status) - rank(b.status)
      if (byRank !== 0) return byRank
      return (b.started_at ?? "").localeCompare(a.started_at ?? "")
    })
  }, [runs, statusFilter, datasetFilter, from, to])

  const problemCount = useMemo(
    () => runs.filter((r) => r.status === "failed" || r.status === "skipped").length,
    [runs]
  )

  async function runNow() {
    setRunningNow(true)
    try {
      const run = await runSchedule(todayISO())
      toast.success(`本轮采集结束：${RUN_STATUS_META[run.status]?.label ?? run.status}`)
      await load(true)
    } catch (err) {
      toastApiError(err, "触发采集失败")
    } finally {
      setRunningNow(false)
    }
  }

  async function retryRun(run: ScheduleRun) {
    setRetryingID(run.id)
    try {
      const next = await retryScheduleRun(run.id)
      toast.success(`重试结束：${RUN_STATUS_META[next.status]?.label ?? next.status}`)
      await load(true)
    } catch (err) {
      toastApiError(err, "重试失败")
    } finally {
      setRetryingID(null)
    }
  }

  const filtersActive = Boolean(datasetFilter || from || to) || statusFilter !== "attention"

  if (loading && !loadedOnce) {
    return (
      <div className="space-y-4">
        <ListSkeleton rows={6} />
      </div>
    )
  }

  if (loadError && runs.length === 0) {
    return (
      <div className="min-h-0 flex-1 space-y-4 overflow-y-auto">
        <div className="flex items-center gap-2">
          <History className="size-5" />
          <h1 className="text-lg font-semibold">采集记录</h1>
        </div>
        <EmptyState
          icon={AlertTriangle}
          title="采集记录暂不可用"
          description={`无法读取调度记录：${loadError}。稍后重试，主应用其它功能不受影响。`}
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
    <div className="min-h-0 flex-1 space-y-4 overflow-y-auto">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-2">
          <History className="size-5" />
          <h1 className="text-lg font-semibold">采集记录</h1>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button type="button" variant="outline" size="sm" onClick={() => void load()} disabled={loading}>
            <RefreshCw className={loading ? "animate-spin" : ""} />
            刷新
          </Button>
          <Button type="button" size="sm" onClick={() => void runNow()} disabled={runningNow}>
            {runningNow ? <Loader2 className="animate-spin" /> : <Play />}
            立即采集今日
          </Button>
        </div>
      </div>

      <p className="text-sm text-muted-foreground">
        每轮采集一行，展开看当日会话、各数据集步骤与原始采集请求。默认只看需要处理的轮次。
      </p>

      {loadError ? (
        <div className="flex items-start gap-2 rounded-lg border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
          <AlertTriangle className="mt-0.5 size-4 shrink-0" />
          <span>
            采集记录暂不可用，下面是最近一次成功加载的结果。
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

      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground">
        <span className="inline-flex items-center gap-1.5">
          <Clock className="size-3.5" />
          {config?.enabled ? (
            <span className="text-emerald-600 dark:text-emerald-400">自动采集已启用</span>
          ) : (
            <span>自动采集已停用</span>
          )}
        </span>
        <span className="tabular-nums">
          触发 {config?.time ?? "—"}
          {config?.deadline ? ` · 截止 ${config.deadline}` : ""}
          {config?.retry_interval_seconds
            ? ` · 间隔 ${Math.round(config.retry_interval_seconds / 60)} 分钟`
            : ""}
        </span>
        <span>
          数据集 {config?.datasets?.length ? config.datasets.map(datasetShortLabel).join("、") : "—"}
        </span>
        {config?.contract && config.contract.status !== "ok" ? (
          <span className="inline-flex items-center gap-1 text-amber-600 dark:text-amber-400">
            <ShieldAlert className="size-3.5" />
            契约不可用
          </span>
        ) : null}
      </div>

      <div className="flex flex-wrap items-end gap-3 rounded-lg border bg-card px-3 py-2.5">
        <div className="space-y-1">
          <div className="text-[11px] text-muted-foreground">状态</div>
          <select
            value={statusFilter}
            onChange={(e) => setStatusFilter(e.target.value)}
            className="h-8 rounded-lg border border-border bg-background px-2 text-sm max-md:h-11"
          >
            {STATUS_OPTIONS.map((o) => (
              <option key={o.value} value={o.value}>
                {o.label}
                {o.value === "attention" && problemCount > 0 ? `（${problemCount}）` : ""}
              </option>
            ))}
          </select>
        </div>
        <div className="space-y-1">
          <div className="text-[11px] text-muted-foreground">数据集</div>
          <select
            value={datasetFilter}
            onChange={(e) => setDatasetFilter(e.target.value)}
            className="h-8 rounded-lg border border-border bg-background px-2 text-sm max-md:h-11"
          >
            <option value="">全部数据集</option>
            {datasetOptions.map((name) => (
              <option key={name} value={name}>
                {datasetShortLabel(name)}
              </option>
            ))}
            <option value="selection">{STEP_EXTRA_LABELS.selection}</option>
          </select>
        </div>
        <div className="space-y-1">
          <div className="text-[11px] text-muted-foreground">起始日</div>
          <DatePicker value={from} onChange={setFrom} mode="entry" tradingOnly={false} compact />
        </div>
        <div className="space-y-1">
          <div className="text-[11px] text-muted-foreground">结束日</div>
          <DatePicker value={to} onChange={setTo} mode="entry" tradingOnly={false} compact />
        </div>
        <div className="space-y-1">
          <div className="text-[11px] text-muted-foreground">条数</div>
          <select
            value={limit}
            onChange={(e) => setLimit(e.target.value)}
            className="h-8 rounded-lg border border-border bg-background px-2 text-sm max-md:h-11"
          >
            {["50", "100", "200"].map((n) => (
              <option key={n} value={n}>
                {n}
              </option>
            ))}
          </select>
        </div>
        {filtersActive ? (
          <Button
            type="button"
            variant="ghost"
            size="sm"
            onClick={() => {
              setStatusFilter("attention")
              setDatasetFilter("")
              setFrom("")
              setTo("")
            }}
          >
            重置筛选
          </Button>
        ) : null}
        <div className="flex-1" />
        <span className="text-[11px] text-muted-foreground">
          最近 {runs.length} 轮 · 符合条件的 {filteredRuns.length} 轮
        </span>
      </div>

      <div className="overflow-hidden rounded-xl bg-card text-sm ring-1 ring-foreground/10">
        {filteredRuns.length === 0 ? (
          <div className="px-4 py-8 text-center text-sm text-muted-foreground">
            {statusFilter === "attention" && !filtersActive
              ? "最近没有需要处理的采集轮次。切换到「全部」查看成功记录。"
              : "没有符合条件的采集记录，调整筛选条件试试。"}
          </div>
        ) : (
          <div className="divide-y">
            {filteredRuns.map((run) => (
              <RunRow
                key={run.id}
                run={run}
                onRetry={(r) => void retryRun(r)}
                retrying={retryingID === run.id}
              />
            ))}
          </div>
        )}
      </div>

      <div className="overflow-hidden rounded-xl bg-card text-sm ring-1 ring-foreground/10">
        <div className="flex items-center gap-2 border-b px-3 py-2">
          <Database className="size-3.5 text-muted-foreground" />
          <span className="text-xs font-medium">回填作业</span>
          <span className="text-[11px] text-muted-foreground">最近 10 个 · 后台串行，可查看进度</span>
        </div>
        <BackfillJobs jobs={jobs} onMonitor={(job) => setMonitorJob(job)} />
      </div>

      {monitorJob ? (
        <BackfillJobDialog
          open
          onOpenChange={(open) => {
            if (!open) {
              setMonitorJob(null)
              void load(true)
            }
          }}
          dataset={monitorJob.dataset}
          initialFrom={monitorJob.from}
          initialTo={monitorJob.to}
          job={monitorJob}
          onFinished={() => void load(true)}
        />
      ) : null}
    </div>
  )
}
