import { useCallback, useEffect, useMemo, useState } from "react"
import { Link, useParams, useSearchParams } from "react-router-dom"
import {
  AlertTriangle,
  ArrowLeft,
  ChevronRight,
  Database,
  FlaskConical,
  History,
  Loader2,
  Play,
  RefreshCw,
  RotateCcw,
  TableProperties,
} from "lucide-react"
import {
  ackFailure,
  collectDataset,
  getCapabilities,
  getCoverage,
  getDatasets,
  getFailures,
  getRouting,
  getSnapshotChanges,
  listBackfillJobs,
  listRuns,
  testConnection,
  unackFailure,
  type BackfillJob,
  type Capabilities,
  type DatasetCoverage,
  type DatasetFailure,
  type DatasetFailures,
  type DatasetSummary,
  type FetchRun,
  type RoutingInfo,
  type SnapshotChanges,
  type TestResult,
} from "@/api/datasource"
import { runSchedule } from "@/api/schedule"
import { BackfillJobDialog } from "@/components/backfill-job-dialog"
import { DataBrowser } from "@/components/data-browser"
import { CoverageStrip, HealthBadge, type HealthState } from "@/components/dataset-health"
import { describeErrorText, toneClass } from "@/components/collect-error"
import { EmptyState } from "@/components/empty-state"
import { FoldedPre } from "@/components/folded-pre"
import { ListSkeleton } from "@/components/skeletons"
import { Button } from "@/components/ui/button"
import {
  isTradingDay,
  lastTradingDayOnOrBefore,
  noteDateLabel,
  todayISO,
} from "@/lib/date"
import { datasetPurpose, datasetShortLabel, fieldLabel, sourceLabel } from "@/lib/datasets"
import { toastApiError } from "@/lib/notify"
import { toast } from "sonner"
import { cn } from "cn"

const POLL_MS = 10000
const COVERAGE_DAYS = 7
const RUN_LIMIT = 8

const FETCH_STATUS_LABEL: Record<string, string> = {
  success: "成功",
  failed: "失败",
  invalid: "无效",
  running: "运行中",
}

type Tab = "overview" | "data" | "advanced"

function shiftISO(iso: string, days: number): string {
  const d = new Date(Number(iso.slice(0, 4)), Number(iso.slice(5, 7)) - 1, Number(iso.slice(8, 10)))
  d.setDate(d.getDate() + days)
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}

function lastTradingDays(target: string, n: number): string[] {
  const out: string[] = []
  let cur = target
  for (let i = 0; i < 4000 && out.length < n; i++) {
    if (isTradingDay(cur)) out.push(cur)
    cur = shiftISO(cur, -1)
  }
  return out.reverse()
}

function timeLabel(rfc3339: string | null | undefined): string {
  if (!rfc3339) return ""
  const d = new Date(rfc3339)
  if (Number.isNaN(d.getTime())) return rfc3339
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function fullTimeLabel(rfc3339: string | null | undefined): string {
  if (!rfc3339) return ""
  const d = new Date(rfc3339)
  if (Number.isNaN(d.getTime())) return rfc3339
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function stateOf(coverage: DatasetCoverage | undefined, hasActiveJob: boolean): HealthState {
  if (hasActiveJob) return "collecting"
  if (!coverage) return "missing"
  if (coverage.status === "failed" || coverage.status === "no_data") return "attention"
  if (coverage.status === "missing") return "missing"
  return "ok"
}

function InfoRow({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div>
      <div className="text-[11px] text-muted-foreground">{label}</div>
      <div className="mt-0.5 text-sm">{children}</div>
    </div>
  )
}

// FailureRow renders one failed ledger day with its acknowledgement action.
function FailureRow({
  failure,
  acknowledged,
  busy,
  disabled,
  onAck,
  onUnack,
}: {
  failure: DatasetFailure
  acknowledged: boolean
  busy: boolean
  disabled: boolean
  onAck: () => void
  onUnack: () => void
}) {
  const kind = failure.error_code ? describeErrorText(failure.error_code) : null
  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2 text-xs">
      <span className="font-medium tabular-nums">{failure.date}</span>
      <span className={toneClass(kind?.tone ?? "destructive")}>
        {kind?.label ?? failure.error_code ?? "采集失败"}
      </span>
      {failure.expired && !acknowledged ? (
        <span className="rounded bg-[var(--ui-surface-subtle)] px-1.5 py-0.5 text-[11px] text-muted-foreground">
          历史（不计入需关注）
        </span>
      ) : null}
      <span className="text-muted-foreground">尝试 {fullTimeLabel(failure.last_attempt_at)}</span>
      {acknowledged ? (
        <span className="text-muted-foreground">
          确认于 {fullTimeLabel(failure.acknowledged_at)}
          {failure.ack_note ? ` · ${failure.ack_note}` : ""}
        </span>
      ) : null}
      <div className="flex-1" />
      {acknowledged ? (
        <Button type="button" variant="ghost" size="xs" onClick={onUnack} disabled={disabled}>
          {busy ? <Loader2 className="animate-spin" /> : null}
          撤销
        </Button>
      ) : (
        <Button type="button" variant="outline" size="xs" onClick={onAck} disabled={disabled}>
          {busy ? <Loader2 className="animate-spin" /> : null}
          标记已处理
        </Button>
      )}
    </div>
  )
}

function TestConnectionPanel({ dataset, summary }: { dataset: string; summary?: DatasetSummary }) {
  const fetchParams = summary?.fetch_params ?? []
  const [params, setParams] = useState<Record<string, string>>({})
  const [running, setRunning] = useState(false)
  const [result, setResult] = useState<TestResult | null>(null)

  useEffect(() => {
    const next: Record<string, string> = {}
    for (const p of fetchParams) next[p] = p === "date" ? todayISO() : ""
    setParams(next)
    setResult(null)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [dataset])

  async function run() {
    setRunning(true)
    setResult(null)
    try {
      const payload: Record<string, unknown> = {}
      for (const p of fetchParams) {
        const v = params[p]?.trim()
        if (v) payload[p] = v
      }
      const r = await testConnection(dataset, payload)
      setResult(r)
      if (!r.ok) toastApiError(new Error(r.error ?? "测试失败"), "测试连接失败")
    } catch (err) {
      toastApiError(err, "测试连接失败")
    } finally {
      setRunning(false)
    }
  }

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-end gap-3 max-md:grid max-md:grid-cols-2 max-md:items-stretch max-md:gap-2">
        {fetchParams.length === 0 ? (
          <p className="text-xs text-muted-foreground">该数据集不需要参数。</p>
        ) : (
          fetchParams.map((p) => (
            <div key={p} className="space-y-1.5">
              <div className="text-xs font-medium text-muted-foreground">
                {fieldLabel(p, "filter")}
              </div>
              <input
                value={params[p] ?? ""}
                placeholder={p === "date" ? "YYYY-MM-DD" : p}
                onChange={(e) => setParams((prev) => ({ ...prev, [p]: e.target.value }))}
                className="h-8 w-40 rounded-full border border-border bg-[var(--ui-surface-subtle)] px-3 text-sm tabular-nums max-md:h-9 max-md:w-full"
              />
            </div>
          ))
        )}
        <Button type="button" variant="outline" className="max-md:col-span-2 max-md:w-full" onClick={() => void run()} disabled={running}>
          {running ? <Loader2 className="animate-spin" /> : <FlaskConical />}
          试采集一次
        </Button>
      </div>
      <p className="text-[11px] text-muted-foreground">
        会真实调用上游并按正常流程写库；仅用于确认源可用与字段是否变化，日常采集不需要手动点。
      </p>

      {result ? (
        <div className="space-y-2 rounded-[16px] border border-border bg-[var(--ui-surface-subtle)] p-3 text-sm">
          <div className="flex flex-wrap items-center gap-3">
            <span className={result.ok ? "text-success" : "text-destructive"}>
              {result.ok ? "成功" : "失败"}
            </span>
            <span className="text-muted-foreground">{result.elapsed_ms} ms</span>
            <span className="text-muted-foreground">HTTP {result.status}</span>
            {result.ok && typeof result.count === "number" ? (
              <span className="text-muted-foreground">{result.count} 行</span>
            ) : null}
            {typeof result.schema_version === "number" ? (
              <span className="text-muted-foreground">数据版本 v{result.schema_version}</span>
            ) : null}
            {result.error_code ? (
              <span className="text-destructive">
                {describeErrorText(result.error_code)?.label ?? result.error_code}
              </span>
            ) : null}
            {!result.ok && result.error ? (
              <span className="break-all text-xs text-destructive">{result.error}</span>
            ) : null}
          </div>
          {result.ok && result.sample?.length ? (
            <FoldedPre title="样本数据" text={JSON.stringify(result.sample, null, 2)} />
          ) : null}
          {result.raw !== undefined ? (
            <FoldedPre title="原始响应" text={JSON.stringify(result.raw, null, 2)} />
          ) : null}
        </div>
      ) : null}
    </div>
  )
}

export default function DatasetDetailPage() {
  const { dataset = "" } = useParams()
  const [searchParams] = useSearchParams()
  const [datasets, setDatasets] = useState<DatasetSummary[]>([])
  const [coverage, setCoverage] = useState<DatasetCoverage | undefined>()
  const [runs, setRuns] = useState<FetchRun[]>([])
  const [routing, setRouting] = useState<RoutingInfo | null>(null)
  const [caps, setCaps] = useState<Capabilities | null>(null)
  const [jobs, setJobs] = useState<BackfillJob[]>([])
  const [failures, setFailures] = useState<DatasetFailures | null>(null)
  const [changes, setChanges] = useState<SnapshotChanges | null>(null)
  const [ackNote, setAckNote] = useState("")
  const [acking, setAcking] = useState<string | null>(null)
  const [loadedOnce, setLoadedOnce] = useState(false)
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState("")
  const [tab, setTab] = useState<Tab>(() => {
    const t = searchParams.get("tab")
    return t === "data" || t === "advanced" ? t : "overview"
  })
  const [retrying, setRetrying] = useState(false)
  const [backfill, setBackfill] = useState<{ from: string; to: string; job?: BackfillJob | null } | null>(
    null
  )

  const today = todayISO()
  const target = lastTradingDayOnOrBefore(today)
  const days = useMemo(() => lastTradingDays(target, COVERAGE_DAYS), [target])

  const load = useCallback(
    async (silent = false) => {
      if (!dataset) return
      if (!silent) setLoading(true)
      const [dsRes, covRes, runRes, routingRes, capRes, jobRes, failRes] = await Promise.allSettled([
        getDatasets(),
        getCoverage(COVERAGE_DAYS),
        listRuns({ dataset, limit: RUN_LIMIT }),
        getRouting(),
        getCapabilities(),
        listBackfillJobs(20),
        getFailures(dataset),
      ])

      if (dsRes.status === "fulfilled") setDatasets(dsRes.value)
      if (covRes.status === "fulfilled") {
        setCoverage(covRes.value.find((c) => c.dataset === dataset))
        setLoadError("")
      } else {
        const err = covRes.reason
        setLoadError(err instanceof Error ? err.message : "数据源暂不可用")
      }
      if (runRes.status === "fulfilled") setRuns(runRes.value)
      if (routingRes.status === "fulfilled") setRouting(routingRes.value)
      if (capRes.status === "fulfilled") setCaps(capRes.value)
      if (jobRes.status === "fulfilled") setJobs(jobRes.value)
      if (failRes.status === "fulfilled") setFailures(failRes.value)

      // Snapshot datasets additionally expose which stocks entered/left the
      // universe on the latest snapshot date.
      const cov = covRes.status === "fulfilled"
        ? covRes.value.find((c) => c.dataset === dataset)
        : undefined
      const isSnapshot =
        cov?.snapshot ??
        (dsRes.status === "fulfilled"
          ? dsRes.value.find((d) => d.name === dataset)?.contract?.snapshot
          : undefined) ??
        false
      if (isSnapshot) {
        try {
          setChanges(await getSnapshotChanges(dataset))
        } catch {
          setChanges(null)
        }
      } else {
        setChanges(null)
      }

      setLoadedOnce(true)
      if (!silent) setLoading(false)
    },
    [dataset]
  )

  useEffect(() => {
    void load()
  }, [load])

  const summary = useMemo(() => datasets.find((d) => d.name === dataset), [datasets, dataset])
  const activeJob = useMemo(
    () =>
      jobs.find(
        (j) => j.dataset === dataset && (j.status === "pending" || j.status === "running")
      ),
    [jobs, dataset]
  )
  const state = stateOf(coverage, Boolean(activeJob))

  useEffect(() => {
    if (!activeJob) return
    const timer = window.setInterval(() => void load(true), POLL_MS)
    return () => window.clearInterval(timer)
  }, [activeJob, load])

  const orderedSources = useMemo(() => {
    const fromRouting = routing?.order?.[dataset]
    if (fromRouting?.length) return fromRouting
    return (caps?.matrix?.[dataset] ?? []).filter((e) => e.supported).map((e) => e.source)
  }, [routing, caps, dataset])

  const errorKind = coverage?.last_error_code ? describeErrorText(coverage.last_error_code) : null

  // 快照数据集不写按日台账，coverage 的最近成功/尝试为空；详情页已加载采集请求，
  // 用最近一次成功请求补足展示，避免显示「从未成功」这种误导。
  const lastSuccessRun = useMemo(
    () => runs.find((r) => r.status === "success"),
    [runs]
  )
  const successAt = coverage?.last_success_at || lastSuccessRun?.started_at || ""
  const attemptAt = coverage?.last_attempt_at || runs[0]?.started_at || ""
  const successFromRun = !coverage?.last_success_at && Boolean(lastSuccessRun)

  async function collectNow() {
    setRetrying(true)
    try {
      if (coverage?.snapshot) {
        // Refresh only the snapshot; a single missing universe must not launch
        // a full collection round for all day datasets.
        const res = await collectDataset(dataset)
        toast.success(
          res.skipped
            ? "今日快照已是最新"
            : `已更新快照：${res.rows_written} 行`
        )
      } else {
        const run = await runSchedule(target)
        toast.success(`已触发 ${noteDateLabel(target)} 采集：${run.status}`)
      }
      await load(true)
    } catch (err) {
      toastApiError(err, "触发采集失败")
    } finally {
      setRetrying(false)
    }
  }

  function openBackfill() {
    let from = coverage?.recent_missing?.[0] ?? ""
    if (!from) {
      from = coverage?.latest_date ? shiftISO(coverage.latest_date, 1) : shiftISO(target, -30)
    }
    if (from > target) from = target
    setBackfill({ from, to: target })
  }

  async function ackDay(date: string) {
    setAcking(`day:${date}`)
    try {
      await ackFailure(dataset, date, ackNote.trim())
      toast.success(`已标记 ${date} 的失败为已处理`)
      setAckNote("")
      await load(true)
    } catch (err) {
      toastApiError(err, "标记已处理失败")
    } finally {
      setAcking(null)
    }
  }

  async function ackAllDays() {
    setAcking("all")
    try {
      const cov = await ackFailure(dataset, undefined, ackNote.trim())
      toast.success(
        cov.unresolved_failed > 0
          ? `已确认现有失败，仍有 ${cov.unresolved_failed} 天新的未解决失败`
          : "已标记全部失败为已处理"
      )
      setAckNote("")
      await load(true)
    } catch (err) {
      toastApiError(err, "全部标记失败")
    } finally {
      setAcking(null)
    }
  }

  async function unackDay(date: string) {
    setAcking(`unack:${date}`)
    try {
      await unackFailure(dataset, date)
      toast.success(`已撤销 ${date} 的确认`)
      await load(true)
    } catch (err) {
      toastApiError(err, "撤销确认失败")
    } finally {
      setAcking(null)
    }
  }

  if (!loadedOnce && loading) {
    return (
      <div className="space-y-4">
        <ListSkeleton rows={6} />
      </div>
    )
  }

  // 未知数据集：契约里没有、也没有覆盖记录，明确告诉用户而不是渲染空页。
  const known = summary !== undefined || coverage !== undefined
  if (!known) {
    return (
      <div className="min-h-0 flex-1 space-y-4 overflow-y-auto">
        <Link
          to="/datasource"
          className="inline-flex items-center gap-1 text-sm text-muted-foreground hover:text-foreground"
        >
          <ArrowLeft className="size-4" />
          返回数据健康
        </Link>
        <EmptyState
          icon={Database}
          title="未知数据集"
          description={`数据集「${dataset}」不在当前服务端契约中，请返回数据健康页选择已有数据集。`}
        />
      </div>
    )
  }

  const purpose = datasetPurpose(dataset) || summary?.contract?.purpose || ""
  const title = datasetShortLabel(dataset)

  return (
    <div className="min-h-0 flex-1 space-y-4 overflow-y-auto max-md:space-y-3 max-md:pb-4">
      <div className="flex flex-wrap items-center justify-between gap-3 max-md:gap-2">
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-3 gap-y-2">
          <Link
            to="/datasource"
            className="inline-flex h-9 shrink-0 items-center gap-1.5 rounded-full border border-border bg-[var(--ui-surface-subtle)] px-3 text-xs text-muted-foreground transition-colors hover:bg-[var(--ui-surface-hover)] hover:text-foreground"
          >
            <ArrowLeft className="size-3.5" />
            数据健康
          </Link>
          <h1 className="shrink-0 whitespace-nowrap font-heading text-[20px] leading-tight font-semibold tracking-[-0.03em] text-foreground md:text-[22px]">
            {title}
          </h1>
          <span className="shrink-0 whitespace-nowrap font-mono text-[11px] text-muted-foreground">
            ({dataset})
          </span>
          <span className="shrink-0">
            <HealthBadge state={state} />
          </span>
          <p className="min-w-0 flex-1 basis-48 truncate text-xs leading-5 whitespace-nowrap text-muted-foreground">
            {purpose || "暂无用途说明"}
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2 max-md:w-full">
          <Button
            type="button"
            size="sm"
            className="max-md:flex-1"
            onClick={() => void collectNow()}
            disabled={retrying || Boolean(activeJob)}
          >
            {retrying ? <Loader2 className="animate-spin" /> : <Play />}
            采集 {noteDateLabel(target)}
          </Button>
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="max-md:flex-1"
            onClick={openBackfill}
            disabled={coverage?.snapshot === true}
          >
            <RotateCcw />
            补齐历史
          </Button>
          <Button type="button" variant="outline" size="sm" className="max-md:flex-1" onClick={() => setTab("data")}>
            <TableProperties />
            浏览数据
          </Button>
          <Button type="button" variant="ghost" size="sm" onClick={() => void load()}>
            <RefreshCw className={loading ? "animate-spin" : ""} />
            刷新
          </Button>
        </div>
      </div>

      {datasetShortLabel(dataset) === dataset ? (
        <p className="inline-flex items-center gap-1 rounded-full border border-warning/30 bg-warning/10 px-2.5 py-1 text-[11px] text-warning">
          <AlertTriangle className="size-3" />
          元数据暂不可用，暂以原始标识显示。
        </p>
      ) : null}

      {loadError ? (
        <div className="flex items-start gap-2 rounded-[16px] border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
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

      {activeJob ? (
        <div className="flex flex-wrap items-center gap-2 rounded-[16px] border border-info/25 bg-info/10 px-3 py-2 text-xs text-info">
          <Loader2 className="size-3.5 animate-spin" />
          回填作业 #{activeJob.id} 进行中：{activeJob.done_units}/{activeJob.total_units} 单元
          {activeJob.current_unit ? ` · 当前 ${activeJob.current_unit}` : ""}
          <Button
            type="button"
            variant="ghost"
            size="xs"
            onClick={() =>
              setBackfill({ from: activeJob.from, to: activeJob.to, job: activeJob })
            }
          >
            查看进度
          </Button>
        </div>
      ) : null}

      <div className="flex w-fit max-w-full gap-1 overflow-x-auto rounded-full border border-border bg-[var(--ui-surface-subtle)] p-1">
        {(
          [
            { key: "overview", label: "概览" },
            { key: "data", label: "数据" },
            { key: "advanced", label: "高级" },
          ] as Array<{ key: Tab; label: string }>
        ).map((t) => (
          <button
            key={t.key}
            type="button"
            onClick={() => setTab(t.key)}
            className={cn(
              "shrink-0 rounded-full px-3.5 py-1.5 text-xs font-medium transition-colors",
              tab === t.key
                ? "bg-primary text-primary-foreground shadow-[var(--gx-cta-shadow)]"
                : "text-muted-foreground hover:bg-[var(--ui-surface-hover)] hover:text-foreground"
            )}
          >
            {t.label}
          </button>
        ))}
      </div>

      {tab === "overview" ? (
        <div className="space-y-4">
          <div className="rounded-[20px] border border-border bg-card px-4 py-4 backdrop-blur-xl shadow-[var(--gx-shadow-xs)] max-md:px-3 max-md:py-3">
            <div className="grid grid-cols-2 gap-x-6 gap-y-3 sm:grid-cols-3 xl:grid-cols-4 max-md:gap-x-3 max-md:gap-y-2">
              {coverage?.snapshot ? (
                <>
                  <InfoRow label="最近快照">
                    {coverage.snapshot_date ? (
                      <div>
                        <div className="tabular-nums">{coverage.snapshot_date}</div>
                        <div className="text-[11px] text-muted-foreground">
                          {timeLabel(coverage.last_success_at)}
                        </div>
                      </div>
                    ) : (
                      <span className="text-muted-foreground">未采集</span>
                    )}
                  </InfoRow>
                  <InfoRow label="当前票数">
                    {coverage.snapshot_date ? (
                      <span className="tabular-nums">
                        {coverage.snapshot_rows.toLocaleString()} 只
                      </span>
                    ) : (
                      <span className="text-muted-foreground">—</span>
                    )}
                  </InfoRow>
                  <InfoRow label="本次变化">
                    {coverage.snapshot_date ? (
                      <span className="tabular-nums">
                        <span className="text-success">
                          +{coverage.snapshot_added}
                        </span>
                        <span className="text-muted-foreground"> / </span>
                        <span className="text-destructive">
                          −{coverage.snapshot_retired}
                        </span>
                      </span>
                    ) : (
                      <span className="text-muted-foreground">—</span>
                    )}
                  </InfoRow>
                </>
              ) : (
                <>
                  <InfoRow label="最新日期">
                    {coverage?.latest_date ? (
                      <div>
                        <div className="tabular-nums">{coverage.latest_date}</div>
                        <div className="text-[11px] text-muted-foreground">
                          共 {coverage.days} 天
                          {coverage.earliest_date ? ` · 最早 ${coverage.earliest_date}` : ""}
                        </div>
                      </div>
                    ) : (
                      <span className="text-muted-foreground">—</span>
                    )}
                  </InfoRow>
                  <InfoRow label={`近 ${COVERAGE_DAYS} 个交易日`}>
                    {coverage ? (
                      <CoverageStrip coverage={coverage} days={days} />
                    ) : (
                      <span className="text-muted-foreground">暂无覆盖记录</span>
                    )}
                  </InfoRow>
                </>
              )}
              <InfoRow label="最近成功">
                {successAt ? (
                  <span className="tabular-nums" title={fullTimeLabel(successAt)}>
                    {timeLabel(successAt)}
                    {successFromRun ? (
                      <span className="ml-1 text-[11px] text-muted-foreground">（按采集请求）</span>
                    ) : null}
                  </span>
                ) : (
                  <span className="text-muted-foreground">从未成功</span>
                )}
              </InfoRow>
              <InfoRow label="最近尝试">
                {attemptAt ? (
                  <span className="tabular-nums" title={fullTimeLabel(attemptAt)}>
                    {timeLabel(attemptAt)}
                  </span>
                ) : (
                  <span className="text-muted-foreground">—</span>
                )}
              </InfoRow>
              <InfoRow label="最近错误">
                {errorKind ? (
                  <div className={toneClass(errorKind.tone)}>
                    <div>
                      {coverage?.last_error_date ? `${coverage.last_error_date} · ` : ""}
                      {errorKind.label}
                      {(coverage?.unresolved_failed ?? 0) > 1
                        ? `（未解决 ${coverage?.unresolved_failed} 天）`
                        : ""}
                    </div>
                    <div className="text-[11px] opacity-90">{errorKind.hint}</div>
                  </div>
                ) : (
                  <span className="text-muted-foreground">
                    {coverage?.acknowledged_failed
                      ? `无未解决失败 · 已确认 ${coverage.acknowledged_failed} 天`
                      : "无"}
                  </span>
                )}
              </InfoRow>
              <InfoRow label="数据结构">
                <span className="text-muted-foreground">
                  {coverage?.snapshot
                    ? "每交易日全量快照 · 识别新增/退市"
                    : "按日补齐"}
                </span>
              </InfoRow>
            </div>
            {coverage && !coverage.snapshot && coverage.recent_missing.length > 0 ? (
              <div className="mt-3">
                <div className="mb-1 text-[11px] text-muted-foreground">
                  近 {COVERAGE_DAYS} 个交易日缺失
                </div>
                <div className="flex flex-wrap gap-1">
                  {coverage.recent_missing.map((d) => (
                    <span
                      key={d}
                      className="rounded bg-warning/10 px-1.5 py-0.5 text-xs tabular-nums text-warning"
                    >
                      {d}
                    </span>
                  ))}
                </div>
              </div>
            ) : null}
          </div>

          {coverage?.snapshot && changes ? (
            <div className="overflow-hidden rounded-[20px] border border-border bg-card backdrop-blur-xl shadow-[var(--gx-shadow-xs)]">
              <div className="flex flex-wrap items-center gap-2 border-b px-3 py-2">
                <Database className="size-3.5 text-muted-foreground" />
                <span className="text-xs font-medium">快照变化</span>
                <span className="text-[11px] text-muted-foreground">
                  {changes.date ? `${changes.date} · ` : ""}
                  新增 {changes.added.length} · 退市 {changes.retired.length}
                </span>
              </div>
              {changes.added.length === 0 && changes.retired.length === 0 ? (
                <p className="px-3 py-3 text-xs text-muted-foreground">
                  与上一次快照相比没有新增或退市。
                </p>
              ) : (
                <div className="grid gap-3 px-3 py-3 sm:grid-cols-2">
                  <div>
                    <div className="mb-1 text-[11px] text-muted-foreground">
                      新增（{changes.added.length}）
                    </div>
                    {changes.added.length === 0 ? (
                      <p className="text-xs text-muted-foreground">无</p>
                    ) : (
                      <div className="max-h-48 space-y-0.5 overflow-auto text-xs">
                        {changes.added.map((u) => (
                          <div key={u.code} className="tabular-nums">
                            <span>{u.code}</span>
                            <span className="ml-2 text-muted-foreground">{u.name}</span>
                          </div>
                        ))}
                      </div>
                    )}
                  </div>
                  <div>
                    <div className="mb-1 text-[11px] text-muted-foreground">
                      退市 / 移出（{changes.retired.length}）
                    </div>
                    {changes.retired.length === 0 ? (
                      <p className="text-xs text-muted-foreground">无</p>
                    ) : (
                      <div className="max-h-48 space-y-0.5 overflow-auto text-xs">
                        {changes.retired.map((u) => (
                          <div key={u.code} className="tabular-nums">
                            <span>{u.code}</span>
                            <span className="ml-2 text-muted-foreground">{u.name}</span>
                          </div>
                        ))}
                      </div>
                    )}
                  </div>
                </div>
              )}
            </div>
          ) : null}

          <div className="overflow-hidden rounded-[20px] border border-border bg-card backdrop-blur-xl shadow-[var(--gx-shadow-xs)]">
            <div className="flex flex-wrap items-center gap-2 border-b px-3 py-2">
              <History className="size-3.5 text-muted-foreground" />
              <span className="text-xs font-medium">最近采集请求</span>
              <span className="text-[11px] text-muted-foreground">
                最近 {RUN_LIMIT} 次 · 含手动、定时与回填
              </span>
              <div className="flex-1" />
              <Link
                to={`/datasource/runs?dataset=${encodeURIComponent(dataset)}`}
                className="text-[11px] text-muted-foreground underline-offset-2 hover:text-foreground hover:underline"
              >
                在采集记录中查看
              </Link>
            </div>
            {runs.length === 0 ? (
              <p className="px-3 py-4 text-xs text-muted-foreground">暂无采集请求记录。</p>
            ) : (
              <div className="divide-y">
                {runs.map((run) => {
                  const kind = run.error_code ? describeErrorText(run.error_code) : null
                  return (
                    <div
                      key={run.id}
                      className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2 text-xs"
                    >
                      <span className="tabular-nums text-muted-foreground">
                        {fullTimeLabel(run.started_at)}
                      </span>
                      <span className="tabular-nums">#{run.id}</span>
                      <span
                        className={
                          run.status === "success"
                            ? "text-success"
                            : "text-destructive"
                        }
                      >
                        {FETCH_STATUS_LABEL[run.status] ?? run.status}
                      </span>
                      <span className="tabular-nums text-muted-foreground">{run.rows_fetched} 行</span>
                      <span className="text-muted-foreground">
                        {run.source ? sourceLabel(run.source) : "—"}
                      </span>
                      {kind ? <span className={toneClass(kind.tone)}>{kind.label}</span> : null}
                    </div>
                  )
                })}
              </div>
            )}
          </div>

          {failures && (failures.unresolved.length > 0 || failures.acknowledged.length > 0) ? (
            <div className="overflow-hidden rounded-[20px] border border-border bg-card backdrop-blur-xl shadow-[var(--gx-shadow-xs)]">
              <div className="flex flex-wrap items-center gap-2 border-b px-3 py-2">
                <AlertTriangle className="size-3.5 text-muted-foreground" />
                <span className="text-xs font-medium">失败处理</span>
                <span className="text-[11px] text-muted-foreground">
                  未解决 {failures.unresolved.length} · 已确认 {failures.acknowledged.length}
                  {failures.cutoff ? ` · 早于 ${failures.cutoff} 的失败视为历史` : ""}
                </span>
                <div className="flex-1" />
                {failures.unresolved.length > 0 ? (
                  <Button
                    type="button"
                    size="xs"
                    onClick={() => void ackAllDays()}
                    disabled={acking !== null}
                  >
                    {acking === "all" ? <Loader2 className="animate-spin" /> : null}
                    全部标记已处理
                  </Button>
                ) : null}
              </div>

              {failures.unresolved.length > 0 ? (
                <div className="flex items-center gap-2 border-b px-3 py-2 max-md:flex-col max-md:items-stretch">
                  <span className="shrink-0 text-[11px] text-muted-foreground">确认备注</span>
                  <input
                    value={ackNote}
                    onChange={(e) => setAckNote(e.target.value)}
                    placeholder="可选，例如「上游保留窗口外，不再追补」"
                    className="h-7 flex-1 rounded-full border border-border bg-[var(--ui-surface-subtle)] px-2.5 text-xs max-md:h-9"
                  />
                </div>
              ) : null}

              {failures.unresolved.length === 0 ? (
                <p className="px-3 py-3 text-xs text-muted-foreground">
                  没有未解决的失败。确认过的失败保留在下方，可随时撤销。
                </p>
              ) : (
                <div className="divide-y">
                  {failures.unresolved.map((f) => (
                    <FailureRow
                      key={f.date}
                      failure={f}
                      acknowledged={false}
                      busy={acking === `day:${f.date}`}
                      disabled={acking !== null}
                      onAck={() => void ackDay(f.date)}
                      onUnack={() => void unackDay(f.date)}
                    />
                  ))}
                </div>
              )}

              {failures.acknowledged.length > 0 ? (
                <details className="group border-t">
                  <summary className="flex cursor-pointer list-none items-center gap-1.5 px-3 py-2 text-[11px] font-medium text-muted-foreground hover:text-foreground">
                    <ChevronRight className="size-3 transition-transform group-open:rotate-90" />
                    已确认的失败（{failures.acknowledged.length}）
                  </summary>
                  <div className="divide-y border-t">
                    {failures.acknowledged.map((f) => (
                      <FailureRow
                        key={f.date}
                        failure={f}
                        acknowledged
                        busy={acking === `unack:${f.date}`}
                        disabled={acking !== null}
                        onAck={() => void ackDay(f.date)}
                        onUnack={() => void unackDay(f.date)}
                      />
                    ))}
                  </div>
                </details>
              ) : null}
            </div>
          ) : null}
        </div>
      ) : null}

      {tab === "data" ? (
        <div className="rounded-[20px] border border-border bg-card px-4 py-4 backdrop-blur-xl shadow-[var(--gx-shadow-xs)] max-md:px-3 max-md:py-3">
          <DataBrowser
            dataset={dataset}
            summary={summary}
            initialDate={coverage?.latest_date || target}
          />
        </div>
      ) : null}

      {tab === "advanced" ? (
        <div className="space-y-4">
          <div className="rounded-[20px] border border-border bg-card px-4 py-4 backdrop-blur-xl shadow-[var(--gx-shadow-xs)] max-md:px-3 max-md:py-3">
            <div className="mb-2 text-xs font-medium">源优先级与能力</div>
            <p className="mb-3 text-[11px] text-muted-foreground">
              采集按以下顺序回退；熔断中的源会自动跳过，恢复后回到原顺序。仅调试时才允许临时钉源。
            </p>
            {orderedSources.length === 0 ? (
              <p className="text-xs text-muted-foreground">该数据集暂无可用源。</p>
            ) : (
              <div className="space-y-1.5">
                {orderedSources.map((source, i) => {
                  const entry = caps?.matrix?.[dataset]?.find((e) => e.source === source)
                  const breaker = routing?.breakers?.[source]
                  const open = breaker?.open
                  return (
                    <div
                      key={source}
                      className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-[14px] border border-border bg-[var(--ui-surface-subtle)] px-2.5 py-1.5 text-xs"
                    >
                      <span className="w-4 text-muted-foreground tabular-nums">{i + 1}</span>
                      <span className="font-medium">{sourceLabel(source)}</span>
                      <span className="text-muted-foreground">（{source}）</span>
                      <span className={entry?.supported ? "text-success" : "text-muted-foreground"}>
                        {entry?.supported ? "支持" : "未声明支持"}
                      </span>
                      {entry?.params?.length ? (
                        <span className="text-muted-foreground">参数 {entry.params.join(", ")}</span>
                      ) : null}
                      {open ? (
                        <span className="text-warning">
                          熔断冷却中（连续失败 {breaker?.failures ?? 0} 次）
                        </span>
                      ) : null}
                    </div>
                  )
                })}
              </div>
            )}
            <div className="mt-3 flex flex-wrap gap-x-4 gap-y-1 text-[11px] text-muted-foreground">
              <span>最小请求间隔 {routing?.min_interval_seconds ?? "—"} 秒</span>
              <span>抖动 {routing?.jitter_seconds ?? 0} 秒</span>
              {routing?.rate_limit ? (
                <span>
                  限流：
                  {routing.rate_limit.rate_limited || routing.rate_limit.backing_off
                    ? `退避中（剩余 ${Math.max(0, Math.round(routing.rate_limit.backoff_remaining_seconds))} 秒）`
                    : "正常"}
                </span>
              ) : null}
            </div>

            {caps ? (
              <details className="group mt-4">
                <summary className="flex cursor-pointer list-none items-center gap-1.5 text-[11px] font-medium text-muted-foreground hover:text-foreground">
                  <ChevronRight className="size-3 transition-transform group-open:rotate-90" />
                  全部数据集能力矩阵
                </summary>
                <div className="mt-2 overflow-x-auto">
                  <table className="w-full text-[11px]">
                    <thead>
                      <tr className="border-b text-left text-muted-foreground">
                        <th className="py-1.5 pr-3 font-medium">数据集</th>
                        {caps.sources.map((s) => (
                          <th key={s} className="py-1.5 px-2 font-medium" title={s}>
                            {sourceLabel(s)}
                          </th>
                        ))}
                        <th className="py-1.5 pl-2 font-medium">优先级</th>
                      </tr>
                    </thead>
                    <tbody>
                      {Object.keys(caps.matrix).map((ds) => {
                        const entries = caps.matrix[ds] ?? []
                        const order =
                          routing?.order?.[ds] ??
                          entries.filter((e) => e.supported).map((e) => e.source)
                        return (
                          <tr key={ds} className="border-b last:border-0">
                            <td className="py-1.5 pr-3">
                              {ds === dataset ? (
                                <span className="font-medium">{datasetShortLabel(ds)}</span>
                              ) : (
                                <Link
                                  to={`/datasource/${encodeURIComponent(ds)}`}
                                  className="underline-offset-2 hover:underline"
                                >
                                  {datasetShortLabel(ds)}
                                </Link>
                              )}
                            </td>
                            {caps.sources.map((s) => {
                              const supported = entries.some((e) => e.source === s && e.supported)
                              return (
                                <td
                                  key={s}
                                  className={
                                    supported
                                      ? "px-2 text-success"
                                      : "px-2 text-muted-foreground"
                                  }
                                >
                                  {supported ? "✓" : "—"}
                                </td>
                              )
                            })}
                            <td className="py-1.5 pl-2 text-muted-foreground">
                              {order.map(sourceLabel).join(" › ") || "—"}
                            </td>
                          </tr>
                        )
                      })}
                    </tbody>
                  </table>
                </div>
              </details>
            ) : null}
          </div>

          <div className="rounded-[20px] border border-border bg-card px-4 py-4 backdrop-blur-xl shadow-[var(--gx-shadow-xs)] max-md:px-3 max-md:py-2.5">
            <div className="mb-2 text-xs font-medium">测试连接（调试）</div>
            <TestConnectionPanel dataset={dataset} summary={summary} />
          </div>
        </div>
      ) : null}

      {backfill ? (
        <BackfillJobDialog
          open
          onOpenChange={(open) => {
            if (!open) {
              setBackfill(null)
              void load(true)
            }
          }}
          dataset={dataset}
          initialFrom={backfill.from}
          initialTo={backfill.to}
          job={backfill.job ?? null}
          onFinished={() => void load(true)}
        />
      ) : null}
    </div>
  )
}
