import { useCallback, useEffect, useState } from "react"
import { Search } from "lucide-react"
import { searchStocks, type StockSearchResult } from "@/api/stocks"
import { ListSkeleton } from "@/components/skeletons"
import { StockDetailDialog } from "@/components/stock-detail-dialog"
import { Input } from "@/components/ui/input"
import { Popover, PopoverAnchor, PopoverContent } from "@/components/ui/popover"
import { toastApiError } from "@/lib/notify"
import { cn } from "cn"
import { formatPct, pctToneClass } from "@/lib/stock-format"

const BOARD_LABELS: Record<string, string> = {
  main: "主板",
  gem: "创业板",
  star: "科创板",
  bse: "北交所",
}

export function StockSearchPanel({ date, className }: { date?: string; className?: string }) {
  const [query, setQuery] = useState("")
  const [selected, setSelected] = useState<{ code: string; date?: string } | null>(null)
  const [result, setResult] = useState<StockSearchResult | null>(null)
  const [loading, setLoading] = useState(false)
  const [dismissed, setDismissed] = useState(false)

  const runSearch = useCallback(
    async (value: string) => {
      const term = value.trim()
      if (!term) {
        setResult(null)
        return
      }
      setLoading(true)
      try {
        const next = await searchStocks(term, date)
        setResult(next)
      } catch (err) {
        toastApiError(err, "搜索失败")
        setResult(null)
      } finally {
        setLoading(false)
      }
    },
    [date]
  )

  useEffect(() => {
    const timer = setTimeout(() => void runSearch(query), query.trim() ? 300 : 0)
    return () => clearTimeout(timer)
  }, [query, runSearch])

  const rows = result?.rows ?? []
  const openStock = (code: string) => {
    setSelected({ code, date: result?.date || date })
    setDismissed(true)
    setQuery("")
  }

  return (
    <Popover
      open={!dismissed && query.trim().length > 0}
      onOpenChange={(open) => {
        if (!open) setDismissed(true)
      }}
    >
      <PopoverAnchor asChild>
        <div className={cn("relative w-full min-w-0 max-w-sm", className)}>
          <Search className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            value={query}
            onChange={(event) => {
              setQuery(event.target.value)
              setDismissed(false)
            }}
            placeholder="搜索个股代码或名称"
            className="pl-8"
            aria-label="搜索个股"
          />
        </div>
      </PopoverAnchor>
      <PopoverContent
        align="start"
        sideOffset={6}
        className="max-h-80 w-[var(--radix-popover-trigger-width)] min-w-64 overflow-auto p-1"
        onOpenAutoFocus={(event) => event.preventDefault()}
      >
        {loading ? (
          <div className="p-3">
            <ListSkeleton rows={3} />
          </div>
        ) : rows.length > 0 ? (
          rows.map((row) => (
            <button
              key={row.code}
              type="button"
              className="flex w-full items-center justify-between gap-3 rounded-md px-3 py-2 text-left text-sm hover:bg-accent"
              onClick={() => openStock(row.code)}
            >
              <span className="min-w-0">
                <span className="font-medium">{row.name}</span>
                <span className="ml-2 text-xs text-muted-foreground">
                  {row.code} · {BOARD_LABELS[row.board] ?? row.board}
                  {row.industry ? ` · ${row.industry}` : ""}
                </span>
              </span>
              <span className={`shrink-0 tabular-nums ${pctToneClass(row.pct_chg)}`}>
                {formatPct(row.pct_chg)}
              </span>
            </button>
          ))
        ) : (
          <div className="px-3 py-4 text-sm text-muted-foreground">
            {result ? "没有匹配的股票" : "搜索中…"}
          </div>
        )}
      </PopoverContent>
      <span className="sr-only">{rows.length} 个搜索结果</span>
      <StockDetailDialog
        code={selected?.code ?? null}
        date={selected?.date}
        onClose={() => setSelected(null)}
      />
    </Popover>
  )
}
