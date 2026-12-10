import { useCallback, useEffect, useMemo, useState } from "react"
import {
  CheckCircle2,
  Copy,
  Database,
  Loader2,
  Play,
  RefreshCw,
  ShieldAlert,
  XCircle,
} from "lucide-react"
import {
  getCapabilities,
  getDatasets,
  getRouting,
  listRuns,
  testConnection,
  type Capabilities,
  type DatasetSummary,
  type FetchRun,
  type RoutingInfo,
  type TestResult,
} from "@/api/datasource"
import { todayISO } from "@/lib/date"
import { datasetLabel, datasetPurpose, fieldLabel, sourceLabel } from "@/lib/datasets"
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
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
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

function StatusIcon({ status }: { status: string }) {
  if (status === "success") return <CheckCircle2 className="size-4 text-emerald-500" />
  if (status === "running") return <Loader2 className="size-4 animate-spin text-muted-foreground" />
  if (status === "invalid") return <ShieldAlert className="size-4 text-amber-500" />
  return <XCircle className="size-4 text-destructive" />
}

async function copyText(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    return true
  } catch {
    return false
  }
}

function CopyButton({ text }: { text: string }) {
  return (
    <Button
      type="button"
      variant="ghost"
      size="icon-xs"
      aria-label="复制"
      onClick={async () => {
        const ok = await copyText(text)
        if (ok) toast.success("已复制")
      }}
    >
      <Copy />
    </Button>
  )
}

function CapabilityMatrix({
  caps,
  routing,
}: {
  caps: Capabilities | null
  routing: RoutingInfo | null
}) {
  if (!caps) return null
  const datasets = Object.keys(caps.matrix)
  return (
    <Card>
      <CardHeader>
        <CardTitle>能力矩阵</CardTitle>
        <CardDescription>各数据集能帮你做什么，以及由哪些源提供、优先级顺序</CardDescription>
      </CardHeader>
      <CardContent>
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead>
              <tr className="border-b text-left text-xs text-muted-foreground">
                <th className="py-2 pr-4 font-medium">数据集</th>
                <th className="py-2 pr-4 font-medium">能帮你做什么</th>
                {caps.sources.map((s) => (
                  <th key={s} className="py-2 px-3 font-medium" title={s}>
                    {sourceLabel(s)}
                  </th>
                ))}
                <th className="py-2 pl-3 font-medium">优先级</th>
              </tr>
            </thead>
            <tbody>
              {datasets.map((ds) => {
                const entries = caps.matrix[ds] ?? []
                const open = new Set(
                  Object.entries(routing?.breakers ?? {})
                    .filter(([, v]) => v.open)
                    .map(([k]) => k)
                )
                return (
                  <tr key={ds} className="border-b last:border-0">
                    <td className="py-2 pr-4 font-medium">{datasetLabel(ds)}</td>
                    <td className="py-2 pr-4 text-xs text-muted-foreground">
                      {datasetPurpose(ds) || "—"}
                    </td>
                    {caps.sources.map((s) => {
                      const e = entries.find((x) => x.source === s)
                      const supported = !!e?.supported
                      return (
                        <td key={s} className="py-2 px-3">
                          {supported ? (
                            <span className="inline-flex flex-col gap-0.5">
                              <span className="inline-flex items-center gap-1 text-emerald-500">
                                <CheckCircle2 className="size-3.5" /> 支持
                              </span>
                              {e?.params?.length ? (
                                <span className="text-[10px] text-muted-foreground">
                                  {e.params.join(", ")}
                                </span>
                              ) : null}
                              {open.has(s) ? (
                                <span className="text-[10px] text-amber-500">熔断中</span>
                              ) : null}
                            </span>
                          ) : (
                            <span className="text-muted-foreground">—</span>
                          )}
                        </td>
                      )
                    })}
                    <td className="py-2 pl-3 text-xs text-muted-foreground">
                      {(routing?.order?.[ds] ?? entries.filter((e) => e.supported).map((e) => e.source))
                        .map(sourceLabel)
                        .join(" › ") || "—"}
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
      </CardContent>
    </Card>
  )
}

function TestPanel({ datasets }: { datasets: DatasetSummary[] }) {
  const fetchable = useMemo(() => datasets.filter((d) => d.supported), [datasets])
  const [dataset, setDataset] = useState("")
  const [paramValues, setParamValues] = useState<Record<string, string>>({})
  const [running, setRunning] = useState(false)
  const [result, setResult] = useState<TestResult | null>(null)
  const [showRaw, setShowRaw] = useState(false)

  useEffect(() => {
    if (!dataset && fetchable.length > 0) setDataset(fetchable[0].name)
  }, [fetchable, dataset])

  const active = fetchable.find((d) => d.name === dataset)

  useEffect(() => {
    const next: Record<string, string> = {}
    for (const p of active?.fetch_params ?? []) {
      if (p === "date") next[p] = todayISO()
      else next[p] = ""
    }
    setParamValues(next)
    setResult(null)
  }, [active])

  const onRun = useCallback(async () => {
    if (!active) return
    const params: Record<string, unknown> = {}
    for (const p of active.fetch_params) {
      const v = paramValues[p]?.trim()
      if (v) params[p] = v
    }
    setRunning(true)
    setResult(null)
    try {
      const r = await testConnection(active.name, params)
      setResult(r)
      if (!r.ok) {
        toastApiError(new Error(r.error ?? "测试失败"), "测试失败")
      }
    } catch (err) {
      toastApiError(err, "测试失败")
    } finally {
      setRunning(false)
    }
  }, [active, paramValues])

  return (
    <Card>
      <CardHeader>
        <CardTitle>测试连接</CardTitle>
        <CardDescription>按数据集触发一次采集，查看耗时、状态与样本</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <div className="flex flex-wrap items-end gap-3">
          <div className="space-y-1.5">
            <Label htmlFor="ds-select">数据集</Label>
            <select
              id="ds-select"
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
          {(active?.fetch_params ?? []).map((p) => (
            <div key={p} className="space-y-1.5">
              <Label htmlFor={`p-${p}`}>{fieldLabel(p, "filter")}</Label>
              <Input
                id={`p-${p}`}
                value={paramValues[p] ?? ""}
                placeholder={p === "date" ? "YYYY-MM-DD" : p}
                onChange={(e) =>
                  setParamValues((prev) => ({ ...prev, [p]: e.target.value }))
                }
                className="w-40"
              />
            </div>
          ))}
          <Button type="button" onClick={() => void onRun()} disabled={!active || running}>
            {running ? <Loader2 className="animate-spin" /> : <Play />}
            测试
          </Button>
        </div>

        {result ? (
          <div className="rounded-lg border p-3 text-sm">
            <div className="flex flex-wrap items-center gap-3">
              <span className="inline-flex items-center gap-1.5">
                {result.ok ? (
                  <CheckCircle2 className="size-4 text-emerald-500" />
                ) : (
                  <XCircle className="size-4 text-destructive" />
                )}
                {result.ok ? "成功" : "失败"}
              </span>
              <span className="text-muted-foreground">{result.elapsed_ms} ms</span>
              <span className="text-muted-foreground">HTTP {result.status}</span>
              {result.ok && typeof result.count === "number" ? (
                <span className="text-muted-foreground">{result.count} 行</span>
              ) : null}
              {!result.ok && result.error ? (
                <span className="text-destructive">{result.error}</span>
              ) : null}
              <Button
                type="button"
                variant="ghost"
                size="xs"
                onClick={() => setShowRaw((v) => !v)}
              >
                {showRaw ? "收起原始响应" : "展开原始响应"}
              </Button>
              {result.raw !== undefined ? (
                <CopyButton text={JSON.stringify(result.raw, null, 2)} />
              ) : null}
            </div>
            {showRaw ? (
              <pre className="mt-2 max-h-64 overflow-auto rounded bg-muted p-2 text-[11px] leading-relaxed">
                {JSON.stringify(result.raw, null, 2)}
              </pre>
            ) : null}
            {result.ok && result.sample?.length ? (
              <pre className="mt-2 max-h-48 overflow-auto rounded bg-muted p-2 text-[11px] leading-relaxed">
                {JSON.stringify(result.sample, null, 2)}
              </pre>
            ) : null}
          </div>
        ) : null}
      </CardContent>
    </Card>
  )
}

function RunRow({ run }: { run: FetchRun }) {
  const [open, setOpen] = useState(false)
  const detail = run.error_detail || run.raw_payload || run.attempts
  return (
    <>
      <TableRow>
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
        <TableCell className="text-muted-foreground">
          {run.source ? sourceLabel(run.source) : "—"}
        </TableCell>
        <TableCell className="tabular-nums">{run.rows_fetched}</TableCell>
        <TableCell className="text-xs text-muted-foreground">
          {run.error_code || "—"}
          {detail ? (
            <Button
              type="button"
              variant="link"
              size="xs"
              className="ml-1 h-auto p-0"
              onClick={() => setOpen((v) => !v)}
            >
              {open ? "收起" : "详情"}
            </Button>
          ) : null}
        </TableCell>
      </TableRow>
      {open ? (
        <TableRow>
          <TableCell colSpan={6} className="bg-muted/40">
            <div className="flex items-start justify-between gap-2">
              <pre className="max-h-64 flex-1 overflow-auto whitespace-pre-wrap break-all text-[11px] leading-relaxed">
                {detail}
              </pre>
              <CopyButton text={detail} />
            </div>
          </TableCell>
        </TableRow>
      ) : null}
    </>
  )
}

function RecentRuns({ datasets }: { datasets: DatasetSummary[] }) {
  const [filter, setFilter] = useState("")
  const [runs, setRuns] = useState<FetchRun[] | null>(null)
  const [loading, setLoading] = useState(true)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const list = await listRuns({ dataset: filter || undefined, limit: 50 })
      setRuns(list)
    } catch (err) {
      toastApiError(err, "加载运行记录失败")
      setRuns([])
    } finally {
      setLoading(false)
    }
  }, [filter])

  useEffect(() => {
    void load()
  }, [load])

  return (
    <Card>
      <CardHeader>
        <CardTitle>最近运行</CardTitle>
        <CardDescription>采集运行记录，失败可展开错误详情</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="flex items-center gap-2">
          <select
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
            className="h-8 rounded-lg border border-border bg-background px-2 text-sm max-md:h-11"
          >
            <option value="">全部数据集</option>
            {datasets.map((d) => (
              <option key={d.name} value={d.name}>
                {datasetLabel(d.name)}
              </option>
            ))}
          </select>
          <Button type="button" variant="outline" size="sm" onClick={() => void load()}>
            <RefreshCw />
            刷新
          </Button>
        </div>
        {loading ? (
          <div className="py-3">
            <ListSkeleton rows={6} />
          </div>
        ) : runs && runs.length > 0 ? (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>时间</TableHead>
                <TableHead>数据集</TableHead>
                <TableHead>状态</TableHead>
                <TableHead>源</TableHead>
                <TableHead>行数</TableHead>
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
          <p className="py-3 text-sm text-muted-foreground">暂无运行记录</p>
        )}
      </CardContent>
    </Card>
  )
}

export default function DatasourcePage() {
  const [caps, setCaps] = useState<Capabilities | null>(null)
  const [routing, setRouting] = useState<RoutingInfo | null>(null)
  const [datasets, setDatasets] = useState<DatasetSummary[]>([])
  const [loading, setLoading] = useState(true)

  useEffect(() => {
    let cancelled = false
    Promise.all([getCapabilities(), getRouting(), getDatasets()])
      .then(([c, r, d]) => {
        if (cancelled) return
        setCaps(c)
        setRouting(r)
        setDatasets(d)
      })
      .catch((err) => {
        if (!cancelled) toastApiError(err, "加载数据源信息失败")
      })
      .finally(() => {
        if (!cancelled) setLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [])

  if (loading) {
    return (
      <div className="space-y-4">
        <ListSkeleton rows={6} />
      </div>
    )
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto">
      <div className="flex items-center gap-2">
        <Database className="size-5" />
        <h1 className="text-lg font-semibold">数据源管理</h1>
      </div>
      <CapabilityMatrix caps={caps} routing={routing} />
      <TestPanel datasets={datasets} />
      <RecentRuns datasets={datasets} />
    </div>
  )
}
