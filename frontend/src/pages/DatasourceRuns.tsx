import { useCallback, useEffect, useMemo, useState } from "react"
import {
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Loader2,
  RefreshCw,
  RotateCcw,
  ShieldAlert,
  XCircle,
} from "lucide-react"
import {
  cancelBackfillJob,
  createBackfillJob,
  getBackfillJob,
  getDatasets,
  listRuns,
  retryBackfillJob,
  type BackfillJob,
  type DatasetSummary,
  type FetchRun,
} from "@/api/datasource"
import { DatePicker } from "@/components/date-picker"
import { daysAgoISO, todayISO } from "@/lib/date"
import { datasetLabel, sourceLabel } from "@/lib/datasets"
import { toast } from "sonner"
import { toastApiError } from "@/lib/notify"
import { ListSkeleton } from "@/components/skeletons"
import { Button } from "@/components/ui/button"
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card"
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table"

const STATUS_STYLE: Record<string, string> = {
  success: "text-emerald-500",
  invalid: "text-amber-500",
  failed: "text-destructive",
  running: "text-muted-foreground",
}

const STATUS_OPTIONS = [
  { value: "", label: "全部状态" },
  { value: "success", label: "成功" },
  { value: "invalid", label: "无效" },
  { value: "failed", label: "失败" },
  { value: "running", label: "运行中" },
]

function StatusIcon({ status }: { status: string }) {
  if (status === "success") return <CheckCircle2 className="size-4 text-emerald-500" />
  if (status === "running") return <Loader2 className="size-4 animate-spin text-muted-foreground" />
  if (status === "invalid") return <ShieldAlert className="size-4 text-amber-500" />
  return <XCircle className="size-4 text-destructive" />
}

async function copyText(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    toast.success("已复制")
  } catch {
    toast.error("复制失败")
  }
}

function formatAttempts(run: FetchRun): string {
  if (!run.attempts) return "—"
  try {
    const parsed = JSON.parse(run.attempts) as { attempts?: Array<Record<string, unknown>> }
    const list = parsed.attempts ?? (Array.isArray(parsed) ? (parsed as unknown as Array<Record<string, unknown>>) : [])
    return list
      .map((a) => {
        const src = sourceLabel(String(a.source ?? "?"))
        const outcome = String(a.outcome ?? "?")
        const rows = a.rows != null ? ` ${a.rows}行` : ""
        const ms = a.elapsed_ms != null ? ` ${a.elapsed_ms}ms` : ""
        return `${src}:${outcome}${rows}${ms}`
      })
      .join(" › ")
  } catch {
    return run.attempts
  }
}

function RunRow({ run }: { run: FetchRun }) {
  const [open, setOpen] = useState(false)
  const chain = formatAttempts(run)
  const detail = [run.error_detail, run.raw_payload].filter(Boolean).join("\n\n")
  return (
    <>
      <TableRow>
        <TableCell className="w-6">
          <button
            type="button"
            className="inline-flex size-5 items-center justify-center rounded text-muted-foreground hover:bg-muted"
            aria-label={open ? "收起" : "展开"}
            onClick={() => setOpen((v) => !v)}
          >
            {open ? <ChevronDown className="size-4" /> : <ChevronRight className="size-4" />}
          </button>
        </TableCell>
        <TableCell className="whitespace-nowrap text-xs text-muted-foreground">
          {run.started_at?.replace("T", " ").slice(0, 19)}
        </TableCell>
        <TableCell className="font-medium">{datasetLabel(run.dataset)}</TableCell>
        <TableCell>
          <span className={`inline-flex items-center gap-1.5 ${STATUS_STYLE[run.status] ?? ""}`}>
            <StatusIcon status={run.status} />
            {run.status}
          </span>
        </TableCell>
        <TableCell className="tabular-nums">{run.rows_fetched}</TableCell>
        <TableCell className="max-w-[280px] truncate text-xs text-muted-foreground" title={chain}>
          {chain}
        </TableCell>
        <TableCell className="text-xs text-destructive">{run.error_code || "—"}</TableCell>
      </TableRow>
      {open ? (
        <TableRow>
          <TableCell colSpan={7} className="bg-muted/40">
            <div className="space-y-3 py-1">
              <div>
                <div className="mb-1 text-[11px] font-medium text-muted-foreground">参数</div>
                <pre className="whitespace-pre-wrap break-all rounded bg-background/60 p-2 text-[11px]">{run.params || "—"}</pre>
              </div>
              <div>
                <div className="mb-1 flex items-center justify-between text-[11px] font-medium text-muted-foreground">
                  <span>回退链</span>
                  <Button type="button" variant="ghost" size="xs" onClick={() => void copyText(chain)}>
                    复制
                  </Button>
                </div>
                <pre className="whitespace-pre-wrap break-all rounded bg-background/60 p-2 text-[11px]">{chain}</pre>
              </div>
              {detail ? (
                <div>
                  <div className="mb-1 flex items-center justify-between text-[11px] font-medium text-muted-foreground">
                    <span>错误 / 原始响应</span>
                    <Button type="button" variant="ghost" size="xs" onClick={() => void copyText(detail)}>
                      复制
                    </Button>
                  </div>
                  <pre className="max-h-64 overflow-auto whitespace-pre-wrap break-all rounded bg-background/60 p-2 text-[11px]">{detail}</pre>
                </div>
              ) : null}
            </div>
          </TableCell>
        </TableRow>
      ) : null}
    </>
  )
}

function RunsExplorer({ datasets }: { datasets: DatasetSummary[] }) {
  const [dataset, setDataset] = useState("")
  const [status, setStatus] = useState("")
  const [from, setFrom] = useState(daysAgoISO(7))
  const [to, setTo] = useState(todayISO())
  const [limit, setLimit] = useState("50")
  const [runs, setRuns] = useState<FetchRun[] | null>(null)
  const [loading, setLoading] = useState(true)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const list = await listRuns({
        dataset: dataset || undefined,
        status: status || undefined,
        from: from || undefined,
        to: to || undefined,
        limit: Number(limit) || 50,
      })
      setRuns(list)
    } catch (err) {
      toastApiError(err, "加载运行记录失败")
      setRuns([])
    } finally {
      setLoading(false)
    }
  }, [dataset, status, from, to, limit])

  useEffect(() => {
    void load()
  }, [load])

  return (
    <Card>
      <CardHeader>
        <CardTitle>运行记录</CardTitle>
        <CardDescription>按数据集、状态、日期筛选，展开查看回退链与错误详情</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="flex flex-wrap items-end gap-3">
          <div className="space-y-1.5">
            <label className="text-xs font-medium text-muted-foreground">数据集</label>
            <select
              value={dataset}
              onChange={(e) => setDataset(e.target.value)}
              className="h-8 rounded-lg border border-border bg-background px-2 text-sm max-md:h-11"
            >
              <option value="">全部数据集</option>
              {datasets.map((d) => (
                <option key={d.name} value={d.name}>
                  {datasetLabel(d.name)}
                </option>
              ))}
            </select>
          </div>
          <div className="space-y-1.5">
            <label className="text-xs font-medium text-muted-foreground">状态</label>
            <select
              value={status}
              onChange={(e) => setStatus(e.target.value)}
              className="h-8 rounded-lg border border-border bg-background px-2 text-sm max-md:h-11"
            >
              {STATUS_OPTIONS.map((o) => (
                <option key={o.value} value={o.value}>
                  {o.label}
                </option>
              ))}
            </select>
          </div>
          <div className="space-y-1.5">
            <label className="text-xs font-medium text-muted-foreground">起始日</label>
            <DatePicker value={from} onChange={setFrom} mode="filter" compact />
          </div>
          <div className="space-y-1.5">
            <label className="text-xs font-medium text-muted-foreground">结束日</label>
            <DatePicker value={to} onChange={setTo} mode="filter" compact />
          </div>
          <div className="space-y-1.5">
            <label className="text-xs font-medium text-muted-foreground">条数</label>
            <select
              value={limit}
              onChange={(e) => setLimit(e.target.value)}
              className="h-8 rounded-lg border border-border bg-background px-2 text-sm max-md:h-11"
            >
              {["50", "100", "200", "500"].map((n) => (
                <option key={n} value={n}>
                  {n}
                </option>
              ))}
            </select>
          </div>
          <Button type="button" onClick={() => void load()} disabled={loading}>
            <RefreshCw className={loading ? "animate-spin" : ""} />
            查询
          </Button>
        </div>

        {loading ? (
          <ListSkeleton rows={6} />
        ) : runs && runs.length > 0 ? (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead />
                <TableHead>时间</TableHead>
                <TableHead>数据集</TableHead>
                <TableHead>状态</TableHead>
                <TableHead>行数</TableHead>
                <TableHead>回退链</TableHead>
                <TableHead>错误</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {runs.map((r) => (
                <RunRow key={r.id} run={r} />
              ))}
            </TableBody>
          </Table>
        ) : (
          <p className="py-3 text-sm text-muted-foreground">无符合条件的运行记录</p>
        )}
      </CardContent>
    </Card>
  )
}

const BACKFILL_STATUS_LABEL: Record<string, string> = {
  pending: "排队中",
  running: "运行中",
  success: "成功",
  partial: "部分成功",
  failed: "失败",
  cancelled: "已取消",
}

function backfillStatusTone(status: string): string {
  switch (status) {
    case "success":
      return "text-emerald-500"
    case "partial":
      return "text-amber-500"
    case "failed":
      return "text-destructive"
    case "cancelled":
      return "text-muted-foreground"
    default:
      return "text-sky-500"
  }
}

function BackfillPanel({ datasets }: { datasets: DatasetSummary[] }) {
  const fetchable = useMemo(
    () => datasets.filter((d) => d.supported && (d.fetch_params ?? []).includes("date")),
    [datasets]
  )
  const [dataset, setDataset] = useState("")
  const [from, setFrom] = useState("")
  const [to, setTo] = useState("")
  const [job, setJob] = useState<BackfillJob | null>(null)
  const [creating, setCreating] = useState(false)
  const [cancelling, setCancelling] = useState(false)
  const [retrying, setRetrying] = useState(false)

  useEffect(() => {
    if (!dataset && fetchable.length > 0) setDataset(fetchable[0].name)
  }, [fetchable, dataset])

  const active = fetchable.find((d) => d.name === dataset)
  const running = job?.status === "pending" || job?.status === "running"
  const pct =
    job && job.total_units > 0
      ? Math.min(100, Math.round((job.done_units / job.total_units) * 100))
      : 0

  // Poll the active job until it reaches a terminal state.
  useEffect(() => {
    if (!job || (job.status !== "pending" && job.status !== "running")) return
    let stopped = false
    const timer = window.setInterval(async () => {
      try {
        const next = await getBackfillJob(job.id)
        if (!stopped) setJob(next)
      } catch (err) {
        if (!stopped) toastApiError(err, "查询回填进度失败")
      }
    }, 2000)
    return () => {
      stopped = true
      window.clearInterval(timer)
    }
  }, [job])

  const start = useCallback(async () => {
    if (!active || !from || !to) {
      toast.error("请选择数据集与区间")
      return
    }
    setCreating(true)
    try {
      const created = await createBackfillJob(active.name, from, to)
      setJob(created)
      toast.success(`回填作业 #${created.id} 已创建`)
    } catch (err) {
      toastApiError(err, "创建回填作业失败")
    } finally {
      setCreating(false)
    }
  }, [active, from, to])

  const cancel = useCallback(async () => {
    if (!job) return
    setCancelling(true)
    try {
      const next = await cancelBackfillJob(job.id)
      setJob(next)
      toast.success("已请求取消")
    } catch (err) {
      toastApiError(err, "取消失败")
    } finally {
      setCancelling(false)
    }
  }, [job])

  const retry = useCallback(async () => {
    if (!job) return
    setRetrying(true)
    try {
      const next = await retryBackfillJob(job.id)
      setJob(next)
      toast.success(`已重试失败批次（作业 #${next.id}）`)
    } catch (err) {
      toastApiError(err, "重试失败批次失败")
    } finally {
      setRetrying(false)
    }
  }, [job])

  const canRetry = !running && job !== null && job.failed_units > 0

  return (
    <Card>
      <CardHeader>
        <CardTitle>区间回填</CardTitle>
        <CardDescription>
          后台串行补齐历史：日线按代码批、其它按自然日推进；进度可轮询、可取消、失败批次可单独重试
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="flex flex-wrap items-end gap-3">
          <div className="space-y-1.5">
            <label className="text-xs font-medium text-muted-foreground">数据集</label>
            <select
              value={dataset}
              onChange={(e) => setDataset(e.target.value)}
              className="h-8 rounded-lg border border-border bg-background px-2 text-sm max-md:h-11"
            >
              {fetchable.map((d) => (
                <option key={d.name} value={d.name}>
                  {datasetLabel(d.name)}
                </option>
              ))}
            </select>
          </div>
          <div className="space-y-1.5">
            <label className="text-xs font-medium text-muted-foreground">起始日</label>
            <DatePicker value={from} onChange={setFrom} mode="entry" compact />
          </div>
          <div className="space-y-1.5">
            <label className="text-xs font-medium text-muted-foreground">结束日</label>
            <DatePicker value={to} onChange={setTo} mode="entry" compact />
          </div>
          <Button
            type="button"
            onClick={() => void start()}
            disabled={!active || creating || running}
          >
            {creating ? <Loader2 className="animate-spin" /> : <RotateCcw />}
            开始回填
          </Button>
          {running ? (
            <Button
              type="button"
              variant="outline"
              onClick={() => void cancel()}
              disabled={cancelling}
            >
              {cancelling ? <Loader2 className="animate-spin" /> : <XCircle />}
              取消
            </Button>
          ) : null}
        </div>
        {fetchable.length === 0 ? (
          <p className="text-xs text-amber-500">没有支持按日期回填的数据集</p>
        ) : null}

        {job ? (
          <div className="space-y-2 rounded-lg border border-border p-3">
            <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm">
              <span className="font-medium tabular-nums">作业 #{job.id}</span>
              <span className={`font-medium ${backfillStatusTone(job.status)}`}>
                {BACKFILL_STATUS_LABEL[job.status] ?? job.status}
              </span>
              <span className="text-muted-foreground">
                {datasetLabel(job.dataset)} · {job.from} ~ {job.to}
              </span>
              <span className="text-muted-foreground tabular-nums">
                {job.done_units}/{job.total_units} 单元
                {job.failed_units > 0 ? ` · 失败 ${job.failed_units}` : ""} · 写入{" "}
                {job.rows_written} 行
              </span>
              {job.current_unit ? (
                <span className="text-muted-foreground">当前 {job.current_unit}</span>
              ) : null}
              {canRetry ? (
                <Button
                  type="button"
                  variant="outline"
                  size="xs"
                  onClick={() => void retry()}
                  disabled={retrying}
                >
                  {retrying ? <Loader2 className="animate-spin" /> : <RotateCcw />}
                  重试失败批次
                </Button>
              ) : null}
            </div>
            <div className="h-2 w-full overflow-hidden rounded-full bg-muted">
              <div
                className="h-full rounded-full bg-primary transition-all"
                style={{ width: `${pct}%` }}
              />
            </div>
            {job.error ? (
              <p className="text-xs text-destructive">{job.error}</p>
            ) : null}
          </div>
        ) : null}
      </CardContent>
    </Card>
  )
}

export default function DatasourceRunsPage() {
  const [datasets, setDatasets] = useState<DatasetSummary[]>([])

  useEffect(() => {
    getDatasets()
      .then(setDatasets)
      .catch((err) => toastApiError(err, "加载数据集失败"))
  }, [])

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto">
      <h1 className="text-lg font-semibold">运行记录与回填</h1>
      <RunsExplorer datasets={datasets} />
      <BackfillPanel datasets={datasets} />
    </div>
  )
}
