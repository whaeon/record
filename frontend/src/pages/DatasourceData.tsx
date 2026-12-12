import { useCallback, useEffect, useMemo, useState } from "react"
import { Database, RefreshCw } from "lucide-react"
import {
  browseData,
  getDatasets,
  type BrowseResult,
  type DatasetSummary,
} from "@/api/datasource"
import { DatePicker } from "@/components/date-picker"
import { todayISO } from "@/lib/date"
import { datasetLabel, datasetShortLabel, fieldLabel } from "@/lib/datasets"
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
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table"

const PAGE_SIZE = 100

function formatCell(value: unknown): string {
  if (value === null || value === undefined) return "—"
  if (typeof value === "number") {
    if (Number.isInteger(value)) return value.toLocaleString()
    return value.toLocaleString(undefined, { maximumFractionDigits: 4 })
  }
  if (typeof value === "boolean") return value ? "是" : "否"
  if (typeof value === "object") return JSON.stringify(value)
  return String(value)
}

function DataBrowser({ datasets }: { datasets: DatasetSummary[] }) {
  const [dataset, setDataset] = useState("")
  const [date, setDate] = useState(todayISO())
  const [board, setBoard] = useState("")
  const [status, setStatus] = useState("")
  const [code, setCode] = useState("")
  const [offset, setOffset] = useState(0)
  const [result, setResult] = useState<BrowseResult | null>(null)
  const [loading, setLoading] = useState(false)

  const active = useMemo(() => datasets.find((d) => d.name === dataset), [datasets, dataset])
  const readCols = active?.read_params ?? []
  const hasDate = readCols.includes("date")
  const hasBoard = readCols.includes("board")
  const hasStatus = readCols.includes("status")
  const hasCode = readCols.includes("code") || readCols.includes("codes")

  useEffect(() => {
    if (!dataset && datasets.length > 0) setDataset(datasets[0].name)
  }, [datasets, dataset])

  useEffect(() => {
    setOffset(0)
    setResult(null)
  }, [dataset])

  const load = useCallback(
    async (nextOffset = offset) => {
      if (!dataset) return
      setLoading(true)
      try {
        const res = await browseData(dataset, {
          date: hasDate ? date : undefined,
          board: hasBoard ? board || undefined : undefined,
          status: hasStatus ? status || undefined : undefined,
          code: hasCode ? code || undefined : undefined,
          limit: PAGE_SIZE,
          offset: nextOffset,
        })
        setResult(res)
        setOffset(nextOffset)
      } catch (err) {
        toastApiError(err, "加载数据失败")
        setResult(null)
      } finally {
        setLoading(false)
      }
    },
    [dataset, date, board, status, code, hasDate, hasBoard, hasStatus, hasCode, offset]
  )

  const columns = result?.rows?.[0] ? Object.keys(result.rows[0]) : []
  const total = result?.total ?? 0
  const pageEnd = Math.min(offset + PAGE_SIZE, total)

  return (
    <Card>
      <CardHeader>
        <CardTitle>数据浏览</CardTitle>
        <CardDescription>按日期与数据集查看库内规范数据，字段与规范表一致</CardDescription>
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
              {datasets.map((d) => (
                <option key={d.name} value={d.name}>
                  {datasetLabel(d.name)}
                </option>
              ))}
            </select>
          </div>
          {hasDate ? (
            <div className="space-y-1.5">
              <label className="text-xs font-medium text-muted-foreground">
                {fieldLabel("date", "filter")}
              </label>
              <DatePicker value={date} onChange={setDate} mode="filter" compact />
            </div>
          ) : null}
          {hasBoard ? (
            <div className="space-y-1.5">
              <label className="text-xs font-medium text-muted-foreground">板块</label>
              <Input
                value={board}
                onChange={(e) => setBoard(e.target.value)}
                placeholder="主板/创业板…"
                className="w-32"
              />
            </div>
          ) : null}
          {hasStatus ? (
            <div className="space-y-1.5">
              <label className="text-xs font-medium text-muted-foreground">状态</label>
              <select
                value={status}
                onChange={(e) => setStatus(e.target.value)}
                className="h-8 rounded-lg border border-border bg-background px-2 text-sm max-md:h-11"
              >
                <option value="">全部</option>
                <option value="limit_up">涨停</option>
                <option value="failed">炸板</option>
                <option value="limit_down">跌停</option>
              </select>
            </div>
          ) : null}
          {hasCode ? (
            <div className="space-y-1.5">
              <label className="text-xs font-medium text-muted-foreground">代码</label>
              <Input
                value={code}
                onChange={(e) => setCode(e.target.value)}
                placeholder="600000"
                className="w-32"
              />
            </div>
          ) : null}
          <Button type="button" onClick={() => void load(0)} disabled={loading || !dataset}>
            <RefreshCw className={loading ? "animate-spin" : ""} />
            查询
          </Button>
        </div>

        {loading ? (
          <ListSkeleton rows={8} />
        ) : result && columns.length > 0 ? (
          <>
            <div className="rounded-lg border bg-muted/30 px-3 py-2 text-xs text-muted-foreground">
              本结果来自：{datasetLabel(dataset)}
              {hasDate && date ? ` ｜ 这是截至 ${date} 的数据` : ""}
            </div>
            <div className="flex items-center justify-between text-xs text-muted-foreground">
              <span>
                共 {total.toLocaleString()} 行，当前 {total === 0 ? 0 : offset + 1}–{pageEnd}
              </span>
              <div className="flex items-center gap-2">
                <Button
                  type="button"
                  variant="outline"
                  size="xs"
                  disabled={offset <= 0 || loading}
                  onClick={() => void load(Math.max(0, offset - PAGE_SIZE))}
                >
                  上一页
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  size="xs"
                  disabled={pageEnd >= total || loading}
                  onClick={() => void load(offset + PAGE_SIZE)}
                >
                  下一页
                </Button>
              </div>
            </div>
            <div className="overflow-x-auto">
              <Table>
                <TableHeader>
                  <TableRow>
                    {columns.map((col) => (
                      <TableHead key={col} className="whitespace-nowrap">
                        {fieldLabel(col, "table")}
                      </TableHead>
                    ))}
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {result.rows.map((row, idx) => (
                    <TableRow key={idx}>
                      {columns.map((col) => (
                        <TableCell key={col} className="whitespace-nowrap tabular-nums">
                          {formatCell(row[col])}
                        </TableCell>
                      ))}
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          </>
        ) : (
          <div className="flex items-center gap-2 py-6 text-sm text-muted-foreground">
            <Database className="size-4" />
            {hasDate && date ? `截至 ${date} 暂无「${datasetShortLabel(dataset)}」数据` : "该条件下暂无数据"}
          </div>
        )}
      </CardContent>
    </Card>
  )
}

export default function DatasourceDataPage() {
  const [datasets, setDatasets] = useState<DatasetSummary[]>([])

  useEffect(() => {
    getDatasets()
      .then(setDatasets)
      .catch((err) => toastApiError(err, "加载数据集失败"))
  }, [])

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto">
      <h1 className="text-lg font-semibold">数据浏览</h1>
      <DataBrowser datasets={datasets} />
    </div>
  )
}
