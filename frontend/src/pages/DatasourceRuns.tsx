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
  backfill,
  getDatasets,
  listRuns,
  type DayResult,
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

function BackfillPanel({ datasets }: { datasets: DatasetSummary[] }) {
  const fetchable = useMemo(() => datasets.filter((d) => d.supported), [datasets])
  const [dataset, setDataset] = useState("")
  const [from, setFrom] = useState("")
  const [to, setTo] = useState("")
  const [running, setRunning] = useState(false)
  const [results, setResults] = useState<DayResult[] | null>(null)

  useEffect(() => {
    if (!dataset && fetchable.length > 0) {
      setDataset(fetchable[0].name)
    }
  }, [fetchable, dataset])

  const active = fetchable.find((d) => d.name === dataset)
  const supportsDate = useMemo(
    () => (active?.fetch_params ?? []).includes("date"),
    [active]
  )

  const run = useCallback(
    async (onlyDate?: string) => {
      if (!active || !from || !to) {
        toast.error("请选择数据集与区间")
        return
      }
      setRunning(true)
      if (!onlyDate) setResults(null)
      try {
        const res = await backfill(
          active.name,
          onlyDate ?? from,
          onlyDate ?? to,
          {}
        )
        setResults((prev) => {
          if (onlyDate && prev) {
            const byDate = new Map(prev.map((r) => [r.date, r]))
            for (const r of res.results) byDate.set(r.date, r)
            return [...byDate.values()].sort((a, b) => a.date.localeCompare(b.date))
          }
          return res.results
        })
        const failed = res.results.filter((r) => !r.ok).length
        if (failed > 0) toast.warning(`${res.results.length} 天中 ${failed} 天失败`)
        else toast.success(`${res.results.length} 天全部成功`)
      } catch (err) {
        toastApiError(err, "区间回填失败")
      } finally {
        setRunning(false)
      }
    },
    [active, from, to]
  )

  return (
    <Card>
      <CardHeader>
        <CardTitle>区间回填</CardTitle>
        <CardDescription>按日期逐日串行采集，展示每天结果，失败可单独重试</CardDescription>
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
          <Button type="button" onClick={() => void run()} disabled={!active || running || !supportsDate}>
            {running ? <Loader2 className="animate-spin" /> : <RotateCcw />}
            开始回填
          </Button>
        </div>
        {active && !supportsDate ? (
          <p className="text-xs text-amber-500">该数据集不支持按日期回填（无 date 参数）</p>
        ) : null}

        {results && results.length > 0 ? (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>日期</TableHead>
                <TableHead>状态</TableHead>
                <TableHead>行数</TableHead>
                <TableHead>耗时</TableHead>
                <TableHead>错误</TableHead>
                <TableHead>操作</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {results.map((r) => (
                <TableRow key={r.date}>
                  <TableCell className="font-medium">{r.date}</TableCell>
                  <TableCell>
                    <span className={`inline-flex items-center gap-1.5 ${r.ok ? "text-emerald-500" : "text-destructive"}`}>
                      {r.ok ? <CheckCircle2 className="size-4" /> : <XCircle className="size-4" />}
                      {r.ok ? "成功" : "失败"}
                    </span>
                  </TableCell>
                  <TableCell className="tabular-nums">{r.rows_written ?? "—"}</TableCell>
                  <TableCell className="tabular-nums text-muted-foreground">{r.elapsed_ms} ms</TableCell>
                  <TableCell className="text-xs text-destructive">
                    {r.ok ? "—" : `${r.error_code ?? ""} ${r.error ?? ""}`.trim()}
                  </TableCell>
                  <TableCell>
                    {!r.ok ? (
                      <Button
                        type="button"
                        variant="outline"
                        size="xs"
                        disabled={running}
                        onClick={() => void run(r.date)}
                      >
                        重试
                      </Button>
                    ) : null}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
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
