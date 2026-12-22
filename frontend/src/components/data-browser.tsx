import { useCallback, useEffect, useMemo, useState } from "react"
import { Database, RefreshCw } from "lucide-react"
import { browseData, type BrowseResult, type DatasetSummary } from "@/api/datasource"
import { DatePicker } from "@/components/date-picker"
import { ListSkeleton } from "@/components/skeletons"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Select } from "@/components/ui/select"
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table"
import { todayISO } from "@/lib/date"
import { datasetLabel, datasetShortLabel, fieldLabel } from "@/lib/datasets"
import { toastApiError } from "@/lib/notify"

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

type DataBrowserProps = {
  dataset: string
  summary?: DatasetSummary
  // 预筛选日期，通常取该数据集的最新日期，方便「看数据」一步到位。
  initialDate?: string
}

// DataBrowser 只浏览一个数据集：字段、筛选条件全部由数据集契约的 read_params 决定。
// 独立的数据浏览页已并入数据集详情，这里保留通用查询能力。
export function DataBrowser({ dataset, summary, initialDate }: DataBrowserProps) {
  const [date, setDate] = useState(initialDate || todayISO())
  const [board, setBoard] = useState("")
  const [status, setStatus] = useState("")
  const [code, setCode] = useState("")
  const [offset, setOffset] = useState(0)
  const [result, setResult] = useState<BrowseResult | null>(null)
  const [loading, setLoading] = useState(false)

  useEffect(() => {
    setOffset(0)
    setResult(null)
  }, [dataset])

  const readCols = useMemo(() => summary?.read_params ?? [], [summary])
  const hasDate = readCols.includes("date")
  const hasBoard = readCols.includes("board")
  const hasStatus = readCols.includes("status")
  const hasCode = readCols.includes("code") || readCols.includes("codes")

  const load = useCallback(
    async (nextOffset = 0) => {
      if (!dataset) return
      setLoading(true)
      try {
        const res = await browseData(dataset, {
          date: hasDate ? date || undefined : undefined,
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
    [dataset, date, board, status, code, hasDate, hasBoard, hasStatus, hasCode]
  )

  // 首次进入或切换数据集时自动查一次，避免用户还要先点「查询」。
  useEffect(() => {
    void load(0)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [dataset])

  const columns = result?.rows?.[0] ? Object.keys(result.rows[0]) : []
  const total = result?.total ?? 0
  const pageEnd = Math.min(offset + PAGE_SIZE, total)

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-end gap-3 max-md:grid max-md:grid-cols-2 max-md:items-stretch max-md:gap-2">
        {hasDate ? (
          <div className="space-y-1.5 max-md:col-span-2">
            <div className="text-xs font-medium text-muted-foreground">
              {fieldLabel("date", "filter")}
            </div>
            <DatePicker
              value={date}
              onChange={(v) => {
                setDate(v)
                setOffset(0)
              }}
              mode="entry"
              tradingOnly={false}
              compact
            />
          </div>
        ) : null}
        {hasBoard ? (
          <div className="space-y-1.5">
            <div className="text-xs font-medium text-muted-foreground">板块</div>
            <Input
              value={board}
              onChange={(e) => setBoard(e.target.value)}
              placeholder="主板/创业板…"
              className="w-32 max-md:w-full"
            />
          </div>
        ) : null}
        {hasStatus ? (
          <div className="space-y-1.5">
            <div className="text-xs font-medium text-muted-foreground">状态</div>
            <Select
              value={status}
              onChange={setStatus}
              options={[
                { value: "", label: "全部" },
                { value: "limit_up", label: "涨停" },
                { value: "failed", label: "炸板" },
                { value: "limit_down", label: "跌停" },
              ]}
            />
          </div>
        ) : null}
        {hasCode ? (
          <div className="space-y-1.5">
            <div className="text-xs font-medium text-muted-foreground">代码</div>
            <Input
              value={code}
              onChange={(e) => setCode(e.target.value)}
              placeholder="600000"
              className="w-32 max-md:w-full"
            />
          </div>
        ) : null}
        <Button type="button" className="max-md:col-span-2 max-md:w-full" onClick={() => void load(0)} disabled={loading || !dataset}>
          <RefreshCw className={loading ? "animate-spin" : ""} />
          查询
        </Button>
      </div>

      {loading ? (
        <ListSkeleton rows={8} />
      ) : result && columns.length > 0 ? (
        <>
          <div className="rounded-lg border bg-[var(--ui-surface-subtle)] px-3 py-2 text-xs text-muted-foreground">
            本结果来自：{datasetLabel(dataset)}
            {hasDate && date ? ` ｜ 这是截至 ${date} 的数据` : ""}
          </div>
          <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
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
          <div className="text-[11px] text-muted-foreground md:hidden">表格可左右滑动查看全部列</div>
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
          {hasDate && date
            ? `截至 ${date} 暂无「${datasetShortLabel(dataset)}」数据`
            : "该条件下暂无数据"}
        </div>
      )}
    </div>
  )
}
