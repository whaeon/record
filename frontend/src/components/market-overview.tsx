import { useEffect, useMemo, useState } from "react"
import { Activity } from "lucide-react"
import { getMarketOverview, type MarketBucket, type MarketOverview } from "@/api/market"
import { DatePicker } from "@/components/date-picker"
import { EmptyState } from "@/components/empty-state"
import { StatsSkeleton } from "@/components/skeletons"
import { Card, CardContent } from "@/components/ui/card"
import { StockSearchPanel } from "@/components/stock-search-panel"
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { toastApiError } from "@/lib/notify"
import { lastTradingDayOnOrBefore, todayISO } from "@/lib/date"

function defaultDate(): string {
  return lastTradingDayOnOrBefore(todayISO())
}

function SummaryCell({
  label,
  value,
  tone,
}: {
  label: string
  value: number
  tone: "up" | "down" | "flat" | "neutral"
}) {
  const toneClass =
    tone === "up"
      ? "text-red-600 dark:text-red-400"
      : tone === "down"
        ? "text-green-600 dark:text-green-400"
        : tone === "flat"
          ? "text-muted-foreground"
          : "text-foreground"
  return (
    <div className="grid min-w-0 gap-0.5 rounded-lg border p-2.5">
      <div className="text-xs text-muted-foreground">{label}</div>
      <div className={`text-lg font-medium leading-tight tabular-nums ${toneClass}`}>{value}</div>
    </div>
  )
}

function BucketBars({ up, down }: { up: MarketBucket[]; down: MarketBucket[] }) {
  const buckets = up.map((item, index) => ({ up: item, down: down[index] ?? { ...item, count: 0 } }))
  const max = useMemo(() => buckets.reduce((m, b) => Math.max(m, b.up.count, b.down.count), 0), [buckets])
  return (
    <div className="grid gap-2">
      <div className="flex items-center gap-4 text-xs font-medium">
        <span className="text-red-600 dark:text-red-400">涨幅分布（%）</span>
        <span className="text-green-600 dark:text-green-400">跌幅分布（%）</span>
        <span className="text-muted-foreground">平</span>
      </div>
      <div className="flex h-36 items-end gap-1.5 border-b border-border/70 px-1">
        {buckets.map(({ up: rising, down: falling }) => {
          const upHeight = max > 0 ? Math.max((rising.count / max) * 100, rising.count > 0 ? 4 : 0) : 0
          const downHeight = max > 0 ? Math.max((falling.count / max) * 100, falling.count > 0 ? 4 : 0) : 0
          return (
            <div key={rising.label} className="flex h-full min-w-0 flex-1 flex-col items-center justify-end gap-1 text-[10px] tabular-nums">
              <div className="flex h-full w-full items-end justify-center gap-px rounded-t-sm bg-muted/40">
                <div className="w-1/2 rounded-t-sm bg-red-500/75" style={{ height: `${upHeight}%` }} title={`涨 ${rising.count}`} />
                <div className="w-1/2 rounded-t-sm bg-green-500/75" style={{ height: `${downHeight}%` }} title={`跌 ${falling.count}`} />
              </div>
              <span className="w-10 truncate text-center text-muted-foreground" title={rising.label}>{rising.label}</span>
            </div>
          )
        })}
      </div>
    </div>
  )
}

export function MarketOverviewPanel() {
  const [date, setDate] = useState<string>(defaultDate)
  const [data, setData] = useState<MarketOverview | null>(null)
  const [loading, setLoading] = useState(true)
  const [reloadTick, setReloadTick] = useState(0)
  const [suspendedOpen, setSuspendedOpen] = useState(false)

  useEffect(() => {
    let cancelled = false
    setLoading(true)
    getMarketOverview(date)
      .then((res) => {
        if (!cancelled) setData(res)
      })
      .catch((err: unknown) => {
        if (cancelled) return
        toastApiError(err, "加载大盘数据失败", () => setReloadTick((n) => n + 1))
        setData(null)
      })
      .finally(() => {
        if (!cancelled) setLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [date, reloadTick])

  return (
    <Card size="sm">
      <CardContent className="grid gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <span className="flex items-center gap-1.5 text-sm font-medium">
            <Activity className="size-4 text-muted-foreground" />
            大盘全景
          </span>
          <div className="ml-auto flex items-center gap-2">
            <DatePicker
              id="market-date"
              mode="entry"
              tradingOnly
              compact
              value={date}
              onChange={setDate}
            />
            <StockSearchPanel />
          </div>
        </div>

        {loading ? (
          <StatsSkeleton />
        ) : !data ? (
          <EmptyState
            icon={Activity}
            title="该日暂无大盘数据"
            description="换一个交易日，或先采集当日行情。"
          />
        ) : (
          <>
            <div className="grid grid-cols-3 gap-2 sm:grid-cols-6">
              <SummaryCell label="上涨" value={data.up} tone="up" />
              <SummaryCell label="下跌" value={data.down} tone="down" />
              <SummaryCell label="平" value={data.flat} tone="flat" />
              <SummaryCell label="涨停" value={data.limit_up} tone="up" />
              <SummaryCell label="跌停" value={data.limit_down} tone="down" />
              <button
                type="button"
                onClick={() => setSuspendedOpen(true)}
                disabled={data.suspended === 0}
                className="grid min-w-0 gap-0.5 rounded-lg border p-2.5 text-left transition-colors hover:bg-muted/50 disabled:cursor-default disabled:hover:bg-transparent"
              >
                <span className="text-xs text-muted-foreground">停牌</span>
                <span className="flex items-baseline gap-1">
                  <span className="text-lg font-medium leading-tight tabular-nums">{data.suspended}</span>
                  {data.suspended > 0 ? (
                    <span className="text-[10px] text-muted-foreground underline-offset-2 hover:underline">
                      查看
                    </span>
                  ) : null}
                </span>
              </button>
            </div>

            <BucketBars up={data.up_buckets} down={data.down_buckets} />
          </>
        )}
      </CardContent>

      <Dialog open={suspendedOpen} onOpenChange={setSuspendedOpen}>
        <DialogContent className="max-h-[80vh] overflow-hidden sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>停牌清单{data ? `（${data.suspended} 家）` : ""}</DialogTitle>
          </DialogHeader>
          <div className="max-h-[60vh] overflow-y-auto">
            {data && data.suspended_stocks.length > 0 ? (
              <div className="grid gap-1.5">
                {data.suspended_stocks.map((s) => (
                  <div
                    key={s.code}
                    className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5 rounded-md border px-2.5 py-1.5 text-xs"
                  >
                    <span className="font-medium tabular-nums">{s.code}</span>
                    <span>{s.name}</span>
                    {s.reason ? <span className="text-muted-foreground">{s.reason}</span> : null}
                    {s.resume_date ? (
                      <span className="ml-auto text-muted-foreground">预计复牌 {s.resume_date}</span>
                    ) : null}
                  </div>
                ))}
              </div>
            ) : (
              <div className="py-6 text-center text-sm text-muted-foreground">当日无停牌股票</div>
            )}
          </div>
        </DialogContent>
      </Dialog>
    </Card>
  )
}
