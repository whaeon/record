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
  hint,
}: {
  label: string
  value: number
  tone: "up" | "down" | "flat" | "neutral"
  hint?: string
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
    <div className="grid min-w-0 gap-0.5 rounded-lg border border-border/55 bg-background/45 p-2.5">
      <div className="text-[11px] text-muted-foreground">{label}</div>
      <div className={`text-lg font-semibold leading-tight tracking-tight tabular-nums ${toneClass}`}>{value}</div>
      {hint ? <div className="text-[10px] text-muted-foreground/75">{hint}</div> : null}
    </div>
  )
}

function BucketBars({ up, down, flat }: { up: MarketBucket[]; down: MarketBucket[]; flat: number }) {
  const items = useMemo(() => {
    const upSeries = up
      .filter((b) => b.label !== "平")
      .reverse()
      .map((b) => ({ label: b.label, count: b.count, tone: "up" as const }))
    const downSeries = down.map((b) => ({ label: b.label, count: b.count, tone: "down" as const }))
    return [...upSeries, { label: "平", count: flat, tone: "flat" as const }, ...downSeries]
  }, [up, down, flat])
  const max = useMemo(() => items.reduce((m, b) => Math.max(m, b.count), 0), [items])
  const barTone = { up: "bg-red-500/80", flat: "bg-muted-foreground/50", down: "bg-green-500/80" }
  const textTone = {
    up: "text-red-600 dark:text-red-400",
    flat: "text-muted-foreground",
    down: "text-green-600 dark:text-green-400",
  }
  return (
    <div className="grid min-w-0 gap-2">
      <div className="flex items-center justify-center gap-4 text-xs font-medium">
        <span className={textTone.up}>涨幅分布（%）</span>
        <span className={textTone.flat}>平</span>
        <span className={textTone.down}>跌幅分布（%）</span>
      </div>
      <div className="flex h-36 items-stretch gap-1 border-b border-border/70 px-1">
        {items.map((item, index) => {
          // 上限 92%，给柱顶数字留出空间
          const height = max > 0 ? Math.min(92, Math.max((item.count / max) * 92, item.count > 0 ? 4 : 0)) : 0
          return (
            <div key={`${item.tone}-${item.label}-${index}`} className="flex min-w-0 flex-1 flex-col items-center gap-1">
              <div className="relative min-h-0 w-full flex-1">
                <div
                  className={`absolute inset-x-0 bottom-0 rounded-t-sm ${barTone[item.tone]}`}
                  style={{ height: `${height}%` }}
                  title={`${item.label}：${item.count} 家`}
                />
                <span
                  className={`absolute inset-x-0 text-center text-[10px] font-medium tabular-nums ${textTone[item.tone]}`}
                  style={{ bottom: `calc(${height}% + 2px)` }}
                >
                  {item.count > 0 ? item.count : ""}
                </span>
              </div>
              <span className="w-full truncate text-center text-[10px] text-muted-foreground" title={item.label}>{item.label}</span>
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
          <span className="flex items-center gap-2 text-sm font-semibold tracking-tight">
            <span className="grid size-6 place-items-center rounded-md bg-muted text-muted-foreground">
              <Activity className="size-3.5" />
            </span>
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
          <div className="grid gap-3 lg:grid-cols-2">
            <div className="grid grid-cols-3 gap-2">
              <SummaryCell label="上涨" value={data.up} tone="up" />
              <SummaryCell label="下跌" value={data.down} tone="down" />
              <SummaryCell label="平" value={data.flat} tone="flat" />
              <SummaryCell label="涨停" value={data.limit_up} tone="up" />
              <SummaryCell
                label="跌停"
                value={data.limit_down}
                tone="down"
                hint={data.limit_down_from_pool ? undefined : "按价格推算"}
              />
              <button
                type="button"
                onClick={() => setSuspendedOpen(true)}
                disabled={data.suspended === 0}
                className="grid min-w-0 gap-0.5 rounded-lg border border-border/55 bg-background/45 p-2.5 text-left transition-colors hover:bg-muted/50 disabled:cursor-default disabled:hover:bg-background/45"
              >
                <span className="text-[11px] text-muted-foreground">停牌</span>
                <span className="flex items-baseline gap-1">
                  <span className="text-lg font-semibold leading-tight tracking-tight tabular-nums">{data.suspended}</span>
                  {data.suspended > 0 ? (
                    <span className="text-[10px] text-muted-foreground underline-offset-2 hover:underline">
                      查看
                    </span>
                  ) : null}
                </span>
              </button>
            </div>

            <BucketBars up={data.up_buckets} down={data.down_buckets} flat={data.flat} />
          </div>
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
