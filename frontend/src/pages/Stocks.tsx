import { useCallback, useEffect, useState } from "react"
import { Search } from "lucide-react"
import { searchStocks, type StockSearchResult, type StockSearchRow } from "@/api/stocks"
import { StockDetailCard } from "@/components/stock-detail-card"
import { ListSkeleton } from "@/components/skeletons"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table"
import { toastApiError } from "@/lib/notify"
import {
  formatAmount,
  formatPct,
  formatPrice,
  formatTurnover,
  pctToneClass,
} from "@/lib/stock-format"

const BOARD_LABELS: Record<string, string> = {
  main: "主板",
  gem: "创业板",
  star: "科创板",
  bse: "北交所",
}

function StatusTags({ row }: { row: StockSearchRow }) {
  const tags: { label: string; tone: string }[] = []
  if (row.is_limit_up) tags.push({ label: "涨停", tone: "text-red-600 dark:text-red-400" })
  if (row.is_failed_limit) tags.push({ label: "炸板", tone: "text-amber-600 dark:text-amber-400" })
  if (row.is_suspended) tags.push({ label: "停牌", tone: "text-muted-foreground" })
  if (tags.length === 0) return <span className="text-muted-foreground">—</span>
  return (
    <span className="flex flex-wrap gap-1">
      {tags.map((t) => (
        <span key={t.label} className={`text-xs ${t.tone}`}>
          {t.label}
        </span>
      ))}
    </span>
  )
}

export default function StocksPage() {
  const [query, setQuery] = useState("")
  const [result, setResult] = useState<StockSearchResult | null>(null)
  const [loading, setLoading] = useState(false)
  const [selected, setSelected] = useState<string | null>(null)

  const runSearch = useCallback(async (q: string) => {
    const term = q.trim()
    if (!term) {
      setResult(null)
      setSelected(null)
      return
    }
    setLoading(true)
    try {
      const res = await searchStocks(term)
      setResult(res)
      setSelected(res.rows[0]?.code ?? null)
    } catch (err) {
      toastApiError(err, "搜索失败")
      setResult(null)
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    const term = query.trim()
    if (!term) {
      setResult(null)
      setSelected(null)
      return
    }
    const timer = setTimeout(() => void runSearch(term), 300)
    return () => clearTimeout(timer)
  }, [query, runSearch])

  const rows = result?.rows ?? []

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-hidden">
      <div className="flex items-center gap-2">
        <h1 className="text-lg font-semibold">个股搜索</h1>
        {result?.date ? (
          <span className="text-xs text-muted-foreground">数据日期 {result.date}</span>
        ) : null}
      </div>

      <div className="flex items-center gap-2">
        <div className="relative flex-1">
          <Search className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="输入代码或名称，如 600000 / 浦发 / 京"
            className="pl-8"
            autoFocus
          />
        </div>
        <Button type="button" onClick={() => void runSearch(query)} disabled={loading}>
          {loading ? "搜索中…" : "搜索"}
        </Button>
      </div>

      <div className="grid min-h-0 flex-1 gap-3 lg:grid-cols-[1fr_360px]">
        <Card className="flex min-h-0 flex-col overflow-hidden">
          <CardHeader className="shrink-0">
            <CardTitle className="text-base">搜索结果</CardTitle>
            <CardDescription>
              {rows.length > 0 ? `共 ${rows.length} 只，按涨跌幅降序` : "输入代码或名称开始搜索"}
            </CardDescription>
          </CardHeader>
          <CardContent className="min-h-0 flex-1 overflow-y-auto">
            {loading ? (
              <ListSkeleton rows={8} />
            ) : rows.length > 0 ? (
              <Table>
                <TableHeader className="sticky top-0 bg-card">
                  <TableRow>
                    <TableHead className="whitespace-nowrap">代码</TableHead>
                    <TableHead className="whitespace-nowrap">名称</TableHead>
                    <TableHead className="whitespace-nowrap text-right">收盘</TableHead>
                    <TableHead className="whitespace-nowrap text-right">涨跌幅</TableHead>
                    <TableHead className="whitespace-nowrap text-right">换手</TableHead>
                    <TableHead className="whitespace-nowrap text-right">成交额</TableHead>
                    <TableHead className="whitespace-nowrap">状态</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {rows.map((row) => (
                    <TableRow
                      key={row.code}
                      onClick={() => setSelected(row.code)}
                      className={`cursor-pointer ${selected === row.code ? "bg-muted/60" : ""}`}
                    >
                      <TableCell className="whitespace-nowrap tabular-nums">{row.code}</TableCell>
                      <TableCell className="whitespace-nowrap">
                        <span className="flex items-center gap-1.5">
                          {row.name}
                          {row.board ? (
                            <span className="text-[10px] text-muted-foreground">
                              {BOARD_LABELS[row.board] ?? row.board}
                            </span>
                          ) : null}
                        </span>
                      </TableCell>
                      <TableCell className="whitespace-nowrap text-right tabular-nums">
                        {formatPrice(row.close)}
                      </TableCell>
                      <TableCell
                        className={`whitespace-nowrap text-right tabular-nums ${pctToneClass(row.pct_chg)}`}
                      >
                        {formatPct(row.pct_chg)}
                      </TableCell>
                      <TableCell className="whitespace-nowrap text-right tabular-nums">
                        {formatTurnover(row.turnover)}
                      </TableCell>
                      <TableCell className="whitespace-nowrap text-right tabular-nums">
                        {formatAmount(row.amount)}
                      </TableCell>
                      <TableCell className="whitespace-nowrap">
                        <StatusTags row={row} />
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            ) : (
              <div className="flex items-center gap-2 py-8 text-sm text-muted-foreground">
                <Search className="size-4" />
                {result ? "没有匹配的股票" : "输入代码或名称开始搜索"}
              </div>
            )}
          </CardContent>
        </Card>

        <div className="min-h-0 overflow-y-auto">
          {selected ? (
            <StockDetailCard code={selected} />
          ) : (
            <Card>
              <CardContent className="py-10 text-center text-sm text-muted-foreground">
                选择左侧一只股票查看详情
              </CardContent>
            </Card>
          )}
        </div>
      </div>
    </div>
  )
}
