import { useEffect, useMemo, useState } from "react"
import { Activity, AlertTriangle, RefreshCw } from "lucide-react"
import { getMarketOverview, type LimitStock, type MarketBucket, type MarketOverview } from "@/api/market"
import { DatePicker } from "@/components/date-picker"
import { EmptyState } from "@/components/empty-state"
import { StatsSkeleton } from "@/components/skeletons"
import { Button } from "@/components/ui/button"
import { Card, CardContent } from "@/components/ui/card"
import { StockSearchPanel } from "@/components/stock-search-panel"
import { StockDetailDialog } from "@/components/stock-detail-dialog"
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { ApiError } from "@/lib/http"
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
  onClick,
  title,
}: {
  label: string
  value: number
  tone: "up" | "down" | "flat" | "neutral"
  hint?: string
  onClick?: () => void
  title?: string
}) {
  const toneClass =
    tone === "up"
      ? "text-error"
      : tone === "down"
        ? "text-success"
        : tone === "flat"
          ? "text-muted-foreground"
          : "text-foreground"
  const body = (
    <>
      <div className="text-[11px] text-muted-foreground">{label}</div>
      <div className={`flex items-baseline gap-1 text-lg font-semibold leading-tight tracking-tight tabular-nums ${toneClass}`}>
        {value}
        {onClick && value > 0 ? (
          <span className="text-[10px] font-normal text-muted-foreground">查看</span>
        ) : null}
      </div>
      {hint ? <div className="text-[10px] text-muted-foreground/75">{hint}</div> : null}
    </>
  )
  if (!onClick) {
    return (
      <div title={title} className="grid min-w-0 gap-0.5 rounded-[16px] border border-border bg-[var(--ui-surface-subtle)] p-2.5 max-md:p-2">
        {body}
      </div>
    )
  }
  return (
    <button
      type="button"
      onClick={onClick}
      disabled={value === 0}
      title={title}
      className="grid min-w-0 gap-0.5 rounded-[16px] border border-border bg-[var(--ui-surface-subtle)] p-2.5 text-left transition-colors hover:bg-[var(--ui-surface-hover)] disabled:cursor-default disabled:hover:bg-[var(--ui-surface-subtle)] max-md:p-2"
    >
      {body}
    </button>
  )
}

const BOARD_LABELS: Record<string, string> = {
  main: "主板",
  gem: "创业板",
  star: "科创板",
  bse: "北交所",
}

function LimitListDialog({
  open,
  onOpenChange,
  title,
  stocks,
  note,
  onSelect,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  title: string
  stocks: LimitStock[]
  note?: string
  onSelect: (code: string) => void
}) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[80vh] overflow-hidden sm:max-w-xl max-md:max-h-[calc(100dvh-1rem)]">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
        </DialogHeader>
        {note ? <p className="-mt-1 text-xs text-warning">{note}</p> : null}
        <div className="max-h-[60vh] overflow-y-auto max-md:max-h-[calc(100dvh-8rem)]">
          {stocks.length > 0 ? (
            <div className="grid gap-1">
              {stocks.map((s) => (
                <button
                  key={s.code}
                  type="button"
                  onClick={() => onSelect(s.code)}
                  className="flex flex-col gap-0.5 rounded-md border px-2.5 py-1 text-left text-xs transition-colors hover:bg-[var(--ui-surface-hover)]"
                >
                  <span className="flex flex-wrap items-baseline gap-x-2">
                    <span className="font-medium tabular-nums">{s.code}</span>
                    <span>{s.name}</span>
                    <span className="text-muted-foreground">{BOARD_LABELS[s.board] ?? s.board}</span>
                    {s.industry ? (
                      <span className="rounded bg-[var(--ui-surface-hover)] px-1 text-[11px] text-muted-foreground">
                        {s.industry}
                      </span>
                    ) : null}
                    {s.consecutive_count != null ? (
                      <span className="text-muted-foreground">连板 {s.consecutive_count}</span>
                    ) : null}
                    {s.limit_type ? (
                      <span className="text-muted-foreground">{s.limit_type}</span>
                    ) : null}
                    <span
                      className={`ml-auto tabular-nums ${
                        s.pct_chg > 0
                          ? "text-error"
                          : s.pct_chg < 0
                            ? "text-success"
                            : "text-muted-foreground"
                      }`}
                    >
                      {s.pct_chg > 0 ? "+" : ""}
                      {s.pct_chg.toFixed(2)}%
                    </span>
                  </span>
                  {s.reason ? (
                    <span className="line-clamp-1 text-[11px] leading-4 text-muted-foreground">
                      原因：{s.reason}
                    </span>
                  ) : null}
                </button>
              ))}
            </div>
          ) : (
            <div className="py-6 text-center text-sm text-muted-foreground">当日无股票</div>
          )}
        </div>
      </DialogContent>
    </Dialog>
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
  const barTone = { up: "bg-error/80", flat: "bg-muted-foreground/50", down: "bg-success/80" }
  const textTone = {
    up: "text-error",
    flat: "text-muted-foreground",
    down: "text-success",
  }
  return (
    <div className="grid min-w-0 gap-2">
      <div className="flex items-center justify-center gap-4 text-xs font-medium">
        <span className={textTone.up}>涨幅分布（%）</span>
        <span className={textTone.flat}>平</span>
        <span className={textTone.down}>跌幅分布（%）</span>
      </div>
      <div className="flex h-36 max-md:h-28 items-stretch gap-1 border-b border-border/70 px-1">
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
  const [emptyReason, setEmptyReason] = useState("")
  const [loading, setLoading] = useState(true)
  const [reloadTick, setReloadTick] = useState(0)
  const [suspendedOpen, setSuspendedOpen] = useState(false)
  const [limitOpen, setLimitOpen] = useState<"up" | "down" | null>(null)
  const [stock, setStock] = useState<{ code: string; date: string } | null>(null)

  useEffect(() => {
    let cancelled = false
    setLoading(true)
    getMarketOverview(date)
      .then((res) => {
        if (!cancelled) {
          setData(res)
          setEmptyReason("")
        }
      })
      .catch((err: unknown) => {
        if (cancelled) return
        // 收盘前/未采集时该日没有行情是正常状态，不弹告警。
        const code =
          err instanceof ApiError && err.body && typeof err.body === "object"
            ? (err.body as { code?: string }).code
            : ""
        if (code === "no_data") {
          setData(null)
          setEmptyReason(date === todayISO() ? "今日行情尚未生成（未收盘或未采集）" : "该日没有行情数据")
          return
        }
        toastApiError(err, "加载大盘数据失败", () => setReloadTick((n) => n + 1))
        setData(null)
        setEmptyReason("")
      })
      .finally(() => {
        if (!cancelled) setLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [date, reloadTick])

  // Data may be collected while the page stays open; refresh when the window
  // regains focus so the panel does not keep showing the pre-collection day.
  useEffect(() => {
    const onFocus = () => setReloadTick((n) => n + 1)
    window.addEventListener("focus", onFocus)
    return () => window.removeEventListener("focus", onFocus)
  }, [])

  return (
    <Card size="sm">
      <CardContent className="grid gap-3 max-md:gap-2.5">
        <div className="flex flex-wrap items-center gap-2 max-md:gap-x-1.5 max-md:gap-y-2">
          <span className="flex items-center gap-2 text-sm font-semibold tracking-tight">
            <span className="grid size-7 place-items-center rounded-full border border-border bg-[var(--ui-surface-subtle)] text-muted-foreground">
              <Activity className="size-3.5" />
            </span>
            大盘全景
          </span>
          <div className="ml-auto flex items-center gap-2 max-md:contents">
            <DatePicker
              id="market-date"
              mode="entry"
              tradingOnly
              compact
              className="max-md:ml-auto"
              value={date}
              onChange={setDate}
            />
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              onClick={() => setReloadTick((n) => n + 1)}
              title="刷新当日大盘数据"
              aria-label="刷新当日大盘数据"
            >
              <RefreshCw className="size-3.5" />
            </Button>
            <StockSearchPanel date={date} className="max-md:order-last max-md:basis-full" />
          </div>
        </div>

        {data && data.coverage && !data.coverage.complete ? (
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1 rounded-lg border border-warning/30 bg-warning/10 px-3 py-2 text-[11px] text-warning">
            <AlertTriangle className="size-3.5 shrink-0" />
            <span>
              该日数据不完整：日线 {data.coverage.bars}/{data.coverage.expected || "?"}
              {data.coverage.expected
                ? `（${Math.round(data.coverage.bars_ratio * 100)}%）`
                : ""}
              · 涨跌停池 {data.coverage.limit_pool_rows} 行
              {!data.coverage.limit_pool_ready ? "（未采集）" : ""}
            </span>
            {data.coverage.bars_fetched_at ? (
              <span className="text-muted-foreground">
                日线采集于 {data.coverage.bars_fetched_at.slice(5, 16).replace("T", " ")}
              </span>
            ) : null}
            {data.coverage.pool_fetched_at ? (
              <span className="text-muted-foreground">
                池采集于 {data.coverage.pool_fetched_at.slice(5, 16).replace("T", " ")}
              </span>
            ) : null}
            <span className="text-muted-foreground">
              涨跌与涨跌停只统计已采集个股，补齐后点右侧刷新。
            </span>
          </div>
        ) : null}

        {loading ? (
          <StatsSkeleton />
        ) : !data ? (
          <EmptyState
            icon={Activity}
            title="该日暂无大盘数据"
            description={emptyReason || "换一个交易日，或先采集当日行情。"}
          />
        ) : (
          <>
          <div className="grid gap-3 lg:grid-cols-2">
            <div className="grid grid-cols-3 gap-2">
              <SummaryCell label="上涨" value={data.up} tone="up" />
              <SummaryCell label="下跌" value={data.down} tone="down" />
              <SummaryCell label="平" value={data.flat} tone="flat" />
              <SummaryCell
                label="涨停"
                value={data.limit_up}
                tone="up"
                title="收盘涨停，来自当日涨停池；盘中触板后回落计入炸板，不在此数中"
                onClick={() => setLimitOpen("up")}
              />
              <SummaryCell
                label="跌停"
                value={data.limit_down}
                tone="down"
                hint={data.limit_down_from_pool ? undefined : "按价格推算"}
                title="优先取当日跌停池；池不可用时按板块涨跌停比率推算（主板/ST 10%、创业板/科创板 20%、北交所 30%）"
                onClick={() => setLimitOpen("down")}
              />
              <button
                type="button"
                onClick={() => setSuspendedOpen(true)}
                disabled={data.suspended === 0}
                className="grid min-w-0 gap-0.5 rounded-[16px] border border-border bg-[var(--ui-surface-subtle)] p-2.5 text-left transition-colors hover:bg-[var(--ui-surface-hover)] disabled:cursor-default disabled:hover:bg-[var(--ui-surface-subtle)]"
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

            <div className="hidden md:block">
              <BucketBars up={data.up_buckets} down={data.down_buckets} flat={data.flat} />
            </div>
            <details className="rounded-[16px] border border-border bg-[var(--ui-surface-subtle)] px-2.5 py-2 md:hidden">
              <summary className="cursor-pointer select-none text-xs font-medium text-muted-foreground">
                查看涨跌分布
              </summary>
              <div className="pt-2">
                <BucketBars up={data.up_buckets} down={data.down_buckets} flat={data.flat} />
              </div>
            </details>
          </div>
          </>
        )}
      </CardContent>

      <LimitListDialog
        open={limitOpen === "up"}
        onOpenChange={(open) => setLimitOpen(open ? "up" : null)}
        title={`涨停清单${data ? `（${data.limit_up} 家）` : ""}`}
        stocks={data?.limit_up_stocks ?? []}
        note="来自当日收盘涨停池；盘中触板后回落计入炸板，不在清单内。"
        onSelect={(code) => {
          setLimitOpen(null)
          setStock({ code, date: data?.date ?? date })
        }}
      />
      <LimitListDialog
        open={limitOpen === "down"}
        onOpenChange={(open) => setLimitOpen(open ? "down" : null)}
        title={`跌停清单${data ? `（${data.limit_down} 家）` : ""}`}
        stocks={data?.limit_down_stocks ?? []}
        note={
          data && !data.limit_down_from_pool
            ? "当日跌停池不可用，清单按价格推算，仅作参考。"
            : undefined
        }
        onSelect={(code) => {
          setLimitOpen(null)
          setStock({ code, date: data?.date ?? date })
        }}
      />
      <StockDetailDialog
        code={stock?.code ?? null}
        date={stock?.date}
        onClose={() => setStock(null)}
      />
      <Dialog open={suspendedOpen} onOpenChange={setSuspendedOpen}>
        <DialogContent className="max-h-[80vh] overflow-hidden sm:max-w-lg max-md:max-h-[calc(100dvh-1rem)]">
          <DialogHeader>
            <DialogTitle>停牌清单{data ? `（${data.suspended} 家）` : ""}</DialogTitle>
          </DialogHeader>
          <div className="max-h-[60vh] overflow-y-auto max-md:max-h-[calc(100dvh-8rem)]">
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
