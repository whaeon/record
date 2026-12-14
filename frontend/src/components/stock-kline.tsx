import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { Loader2 } from "lucide-react"
import {
  CandlestickSeries,
  ColorType,
  createChart,
  createSeriesMarkers,
  HistogramSeries,
  LineSeries,
  type IChartApi,
  type ISeriesApi,
  type ISeriesMarkersPluginApi,
  type MouseEventParams,
  type SeriesMarker,
  type Time,
} from "lightweight-charts"
import { getStockBars, type StockBar } from "@/api/stocks"
import { Button } from "@/components/ui/button"
import { toastApiError } from "@/lib/notify"
import {
  formatAmount,
  formatPct,
  formatVolumeLots,
  pctToneClass,
} from "@/lib/stock-format"
import { cn } from "cn"

const UP = "#ef4444"
const DOWN = "#22c55e"
const LIMIT_UP = "#f59e0b"
const LIMIT_DOWN = "#3b82f6"
const FAILED = "#a855f7"

const RANGES = [
  { key: "1m", label: "1月", months: 1 },
  { key: "3m", label: "3月", months: 3 },
  { key: "6m", label: "6月", months: 6 },
  { key: "1y", label: "1年", months: 12 },
  { key: "all", label: "全部", months: 0 },
] as const

type RangeKey = (typeof RANGES)[number]["key"]

// KlineMarker is a backtest trade marker: buy, sell, or both on one day.
export type KlineMarker = { date: string; label: "B" | "S" | "T" }

type LimitStatus = "" | "up" | "down" | "failed"

function shiftMonths(iso: string, months: number): string {
  const y = Number(iso.slice(0, 4))
  const m = Number(iso.slice(5, 7)) - 1
  const d = Number(iso.slice(8, 10))
  const dt = new Date(y, m + months, 1)
  const last = new Date(dt.getFullYear(), dt.getMonth() + 1, 0).getDate()
  dt.setDate(Math.min(d, last))
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${dt.getFullYear()}-${pad(dt.getMonth() + 1)}-${pad(dt.getDate())}`
}

function dayBefore(iso: string): string {
  const d = new Date(`${iso}T00:00:00Z`)
  d.setUTCDate(d.getUTCDate() - 1)
  return d.toISOString().slice(0, 10)
}

function sma(bars: StockBar[], period: number): Array<{ time: Time; value: number }> {
  const out: Array<{ time: Time; value: number }> = []
  let sum = 0
  for (let i = 0; i < bars.length; i++) {
    sum += bars[i].close
    if (i >= period) sum -= bars[i - period].close
    if (i >= period - 1) {
      out.push({ time: bars[i].date as Time, value: sum / period })
    }
  }
  return out
}

// limitRatio mirrors the backend price-limit rules, including the main-board
// ST change on 2026-07-06.
function limitRatio(board: string, isSt: boolean, date: string): number {
  if (board === "bse") return 0.3
  if (board === "gem" || board === "star") return 0.2
  if (isSt && date < "2026-07-06") return 0.05
  return 0.1
}

function roundPrice(v: number): number {
  return Math.round((v + 1e-9) * 100) / 100
}

function limitStatusOf(bar: StockBar, board: string, isSt: boolean): LimitStatus {
  if (!(bar.pre_close > 0)) return ""
  const ratio = limitRatio(board, isSt, bar.date)
  const up = roundPrice(bar.pre_close * (1 + ratio))
  const down = roundPrice(bar.pre_close * (1 - ratio))
  const eps = 0.005
  if (bar.close >= up - eps) return "up"
  if (bar.close <= down + eps) return "down"
  if (bar.high >= up - eps && bar.close < up - eps) return "failed"
  return ""
}

const STATUS_LABEL: Record<LimitStatus, string> = {
  up: "涨停",
  down: "跌停",
  failed: "炸板",
  "": "",
}

const STATUS_COLOR: Record<LimitStatus, string> = {
  up: LIMIT_UP,
  down: LIMIT_DOWN,
  failed: FAILED,
  "": "",
}

// StockKline renders a daily candlestick chart with volume and MA5/10/20.
// `to` anchors the range window (normally the selected trading day) but the
// data is loaded through the latest available bar, so historical picks can be
// followed forward. Limit-up / limit-down / failed-limit days are coloured
// separately from the ordinary red/green candles, and `markers` adds backtest
// B/S/T trade marks.
export function StockKline({
  code,
  to,
  markers,
  board = "",
  isSt = false,
}: {
  code: string
  to: string
  markers?: KlineMarker[]
  board?: string
  isSt?: boolean
}) {
  const containerRef = useRef<HTMLDivElement | null>(null)
  const chartRef = useRef<IChartApi | null>(null)
  const candleRef = useRef<ISeriesApi<"Candlestick"> | null>(null)
  const volumeRef = useRef<ISeriesApi<"Histogram"> | null>(null)
  const ma5Ref = useRef<ISeriesApi<"Line"> | null>(null)
  const ma10Ref = useRef<ISeriesApi<"Line"> | null>(null)
  const ma20Ref = useRef<ISeriesApi<"Line"> | null>(null)
  const markersRef = useRef<ISeriesMarkersPluginApi<Time> | null>(null)
  // Auto-loading older history when the user zooms/pans past the loaded window.
  const barsRef = useRef<StockBar[]>([])
  const hasMoreRef = useRef(true)
  const loadingRef = useRef(true)
  const loadingMoreRef = useRef(false)
  const codeRef = useRef(code)
  const interactedRef = useRef(false)
  const prependShiftRef = useRef(0)
  const restoreRangeRef = useRef<{ from: number; to: number } | null>(null)
  const loadOlderRef = useRef<() => Promise<void>>(async () => {})
  const [range, setRange] = useState<RangeKey>("6m")
  const [bars, setBars] = useState<StockBar[]>([])
  const [loading, setLoading] = useState(true)
  const [loadingMore, setLoadingMore] = useState(false)
  const [hasMore, setHasMore] = useState(true)
  const [loaded, setLoaded] = useState(false)
  const [hover, setHover] = useState<{ bar: StockBar; status: LimitStatus } | null>(null)

  const anchor = to
  const from = useMemo(() => {
    const preset = RANGES.find((r) => r.key === range)
    if (!preset || preset.months === 0) return ""
    return shiftMonths(anchor, -preset.months)
  }, [range, anchor])

  // Create the chart once; data and ranges are applied in later effects.
  useEffect(() => {
    const el = containerRef.current
    if (!el) return
    const chart = createChart(el, {
      height: 320,
      layout: {
        background: { type: ColorType.Solid, color: "transparent" },
        textColor: "#94a3b8",
        attributionLogo: false,
        fontSize: 11,
      },
      grid: {
        vertLines: { color: "rgba(148,163,184,0.12)" },
        horzLines: { color: "rgba(148,163,184,0.12)" },
      },
      rightPriceScale: { borderVisible: false },
      timeScale: { borderVisible: false, rightOffset: 3 },
      crosshair: { mode: 0 },
    })
    const candle = chart.addSeries(CandlestickSeries, {
      upColor: UP,
      downColor: DOWN,
      borderUpColor: UP,
      borderDownColor: DOWN,
      wickUpColor: UP,
      wickDownColor: DOWN,
    })
    const volume = chart.addSeries(HistogramSeries, {
      priceFormat: { type: "volume" },
      priceScaleId: "vol",
    })
    volume.priceScale().applyOptions({ scaleMargins: { top: 0.8, bottom: 0 } })
    const ma5 = chart.addSeries(LineSeries, { color: "#f59e0b", lineWidth: 1, priceLineVisible: false })
    const ma10 = chart.addSeries(LineSeries, { color: "#3b82f6", lineWidth: 1, priceLineVisible: false })
    const ma20 = chart.addSeries(LineSeries, { color: "#a855f7", lineWidth: 1, priceLineVisible: false })

    chartRef.current = chart
    candleRef.current = candle
    volumeRef.current = volume
    ma5Ref.current = ma5
    ma10Ref.current = ma10
    ma20Ref.current = ma20

    // Negative logical indices mean the viewport has moved past the oldest
    // loaded bar. Only fetch after the user actually zooms or drags: fitting
    // the initial window can itself produce a transient negative range while
    // the dialog is still being laid out.
    const onVisibleRange = () => {
      if (!interactedRef.current) return
      const visible = chart.timeScale().getVisibleLogicalRange()
      if (visible && visible.from < -6) void loadOlderRef.current()
    }
    chart.timeScale().subscribeVisibleLogicalRangeChange(onVisibleRange)
    const markInteracted = () => {
      interactedRef.current = true
    }
    el.addEventListener("wheel", markInteracted, { passive: true })
    el.addEventListener("pointerdown", markInteracted)

    const observer = new ResizeObserver((entries) => {
      const width = entries[0]?.contentRect.width
      if (width && chartRef.current) chartRef.current.applyOptions({ width })
    })
    observer.observe(el)

    return () => {
      el.removeEventListener("wheel", markInteracted)
      el.removeEventListener("pointerdown", markInteracted)
      chart.timeScale().unsubscribeVisibleLogicalRangeChange(onVisibleRange)
      observer.disconnect()
      chart.remove()
      chartRef.current = null
      candleRef.current = null
      volumeRef.current = null
      ma5Ref.current = null
      ma10Ref.current = null
      ma20Ref.current = null
      markersRef.current = null
    }
  }, [])

  useEffect(() => {
    let cancelled = false
    // No upper bound: a historical pick must still show the days after it.
    loadingRef.current = true
    setLoading(true)
    setHasMore(true)
    setLoadingMore(false)
    loadingMoreRef.current = false
    interactedRef.current = false
    prependShiftRef.current = 0
    restoreRangeRef.current = null
    getStockBars(code, { from: from || undefined, limit: 1000 })
      .then((res) => {
        if (cancelled) return
        setBars(res.bars)
      })
      .catch((err) => {
        if (!cancelled) toastApiError(err, "加载日K数据失败")
      })
      .finally(() => {
        if (cancelled) return
        loadingRef.current = false
        setLoading(false)
        setLoaded(true)
      })
    return () => {
      cancelled = true
    }
  }, [code, from, anchor])

  useEffect(() => {
    barsRef.current = bars
  }, [bars])

  useEffect(() => {
    hasMoreRef.current = hasMore
  }, [hasMore])

  useEffect(() => {
    codeRef.current = code
  }, [code])

  const loadOlder = useCallback(async () => {
    if (loadingRef.current || loadingMoreRef.current || !hasMoreRef.current) return
    const current = barsRef.current
    if (current.length === 0) return
    const requestedCode = code
    loadingMoreRef.current = true
    setLoadingMore(true)
    const view = chartRef.current?.timeScale().getVisibleLogicalRange() ?? null
    let earliest = current[0].date
    let older: StockBar[] = []
    let more = true
    try {
      // Up to 8 chunks of 500 bars: enough to fill a deep zoom-out in one
      // gesture without letting a runaway loop walk the whole listing history.
      for (let i = 0; i < 8 && more; i++) {
        const res = await getStockBars(requestedCode, { to: dayBefore(earliest), limit: 500 })
        if (requestedCode !== codeRef.current) return
        if (res.bars.length === 0) {
          more = false
          break
        }
        older = [...res.bars, ...older]
        earliest = res.bars[0].date
        if (res.bars.length < 500) more = false
        if (!view || view.from + older.length >= 0) break
      }
      if (requestedCode !== codeRef.current) return
      if (older.length > 0) {
        prependShiftRef.current = older.length
        restoreRangeRef.current = view
          ? { from: view.from + older.length, to: view.to + older.length }
          : null
        setBars((prev) => [...older, ...prev])
      }
      setHasMore(more)
    } catch (err) {
      if (requestedCode === codeRef.current) toastApiError(err, "加载更早的日K数据失败")
    } finally {
      loadingMoreRef.current = false
      setLoadingMore(false)
    }
  }, [code])

  useEffect(() => {
    loadOlderRef.current = loadOlder
  }, [loadOlder])

  useEffect(() => {
    if (!candleRef.current || !volumeRef.current) return
    candleRef.current.setData(
      bars.map((b) => {
        const status = limitStatusOf(b, board, isSt)
        const color = STATUS_COLOR[status]
        return {
          time: b.date as Time,
          open: b.open,
          high: b.high,
          low: b.low,
          close: b.close,
          ...(color
            ? { color, borderColor: color, wickColor: color }
            : {}),
        }
      })
    )
    volumeRef.current.setData(
      bars.map((b) => ({
        time: b.date as Time,
        value: b.volume,
        color: b.close >= b.open ? `${UP}66` : `${DOWN}66`,
      }))
    )
    ma5Ref.current?.setData(sma(bars, 5))
    ma10Ref.current?.setData(sma(bars, 10))
    ma20Ref.current?.setData(sma(bars, 20))
    const chart = chartRef.current
    if (!chart) return
    if (prependShiftRef.current > 0) {
      // Older bars were prepended: shift the viewport by the same count so the
      // candles on screen do not jump.
      prependShiftRef.current = 0
      const target = restoreRangeRef.current
      restoreRangeRef.current = null
      if (target) chart.timeScale().setVisibleLogicalRange(target)
    } else {
      chart.timeScale().fitContent()
    }
  }, [bars, board, isSt])

  // Trade markers (B/S/T) on top of the candles.
  useEffect(() => {
    if (!candleRef.current) return
    const list: SeriesMarker<Time>[] = (markers ?? []).map((m) => ({
      time: m.date as Time,
      position: m.label === "S" ? "aboveBar" : "belowBar",
      color: m.label === "B" ? UP : m.label === "S" ? DOWN : "#a855f7",
      shape: m.label === "S" ? "arrowDown" : "arrowUp",
      text: m.label,
      size: 2,
    }))
    if (!markersRef.current) {
      markersRef.current = createSeriesMarkers(candleRef.current, list)
    } else {
      markersRef.current.setMarkers(list)
    }
  }, [markers, bars])

  // Crosshair readout: the hovered bar's OHLC / pct / volume / limit status.
  useEffect(() => {
    const chart = chartRef.current
    if (!chart) return
    const handler = (param: MouseEventParams<Time>) => {
      if (!param.time) {
        setHover(null)
        return
      }
      const date = String(param.time)
      const bar = bars.find((b) => b.date === date)
      setHover(bar ? { bar, status: limitStatusOf(bar, board, isSt) } : null)
    }
    chart.subscribeCrosshairMove(handler)
    return () => chart.unsubscribeCrosshairMove(handler)
  }, [bars, board, isSt])

  const coverage = bars.length
    ? `数据覆盖 ${bars[0].date} ~ ${bars[bars.length - 1].date}，共 ${bars.length} 根`
    : loaded
      ? "该区间暂无日线数据"
      : ""

  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-center gap-1">
        {RANGES.map((r) => (
          <Button
            key={r.key}
            type="button"
            variant={range === r.key ? "secondary" : "ghost"}
            size="xs"
            onClick={() => {
              setLoading(true)
              setRange(r.key)
            }}
          >
            {r.label}
          </Button>
        ))}
        <div className="flex-1" />
        {loading ? (
          <span className="inline-flex items-center gap-1 text-[11px] text-muted-foreground">
            <Loader2 className="size-3 animate-spin" />
            加载中
          </span>
        ) : loadingMore ? (
          <span className="inline-flex items-center gap-1 text-[11px] text-muted-foreground">
            <Loader2 className="size-3 animate-spin" />
            加载更早…
          </span>
        ) : null}
      </div>

      <div className="flex min-h-6 flex-wrap items-center gap-x-3 gap-y-1 rounded-md border border-border/50 bg-muted/20 px-2 py-1 text-[11px] tabular-nums">
        {hover ? (
          <>
            <span className="text-muted-foreground">{hover.bar.date}</span>
            <span>开 {hover.bar.open.toFixed(2)}</span>
            <span>高 {hover.bar.high.toFixed(2)}</span>
            <span>低 {hover.bar.low.toFixed(2)}</span>
            <span>收 {hover.bar.close.toFixed(2)}</span>
            <span className={pctToneClass(hover.bar.pct_chg)}>{formatPct(hover.bar.pct_chg)}</span>
            <span className="text-muted-foreground">量 {formatVolumeLots(hover.bar.volume)}</span>
            <span className="text-muted-foreground">额 {formatAmount(hover.bar.amount)}</span>
            {hover.status ? (
              <span className="font-medium" style={{ color: STATUS_COLOR[hover.status] }}>
                {STATUS_LABEL[hover.status]}
              </span>
            ) : null}
          </>
        ) : (
          <span className="text-muted-foreground">把鼠标移到 K 线上查看当日数据</span>
        )}
      </div>

      <div className="relative">
        <div ref={containerRef} className="w-full" />
        {loaded && bars.length === 0 && !loading ? (
          <div className="absolute inset-0 flex items-center justify-center text-xs text-muted-foreground">
            该区间暂无日线数据
          </div>
        ) : null}
      </div>

      <div className={cn("flex flex-wrap items-center gap-x-4 gap-y-1 text-[11px] text-muted-foreground")}>
        {coverage ? <span>{coverage}</span> : null}
        {from && bars.length > 0 && bars[0].date > from ? (
          <span className="text-amber-600 dark:text-amber-400">
            请求区间早于数据覆盖，已从 {bars[0].date} 开始
          </span>
        ) : null}
        <span className="inline-flex items-center gap-1">
          <span className="size-1.5 rounded-full" style={{ background: "#f59e0b" }} /> MA5
          <span className="ml-2 size-1.5 rounded-full" style={{ background: "#3b82f6" }} /> MA10
          <span className="ml-2 size-1.5 rounded-full" style={{ background: "#a855f7" }} /> MA20
        </span>
        <span className="inline-flex items-center gap-1">
          <span className="size-1.5 rounded-full" style={{ background: LIMIT_UP }} /> 涨停
          <span className="ml-2 size-1.5 rounded-full" style={{ background: LIMIT_DOWN }} /> 跌停
          <span className="ml-2 size-1.5 rounded-full" style={{ background: FAILED }} /> 炸板
        </span>
        {markers && markers.length > 0 ? (
          <span className="inline-flex items-center gap-1">
            <span className="font-medium text-red-500">B</span> 买入
            <span className="ml-2 font-medium text-green-500">S</span> 卖出
            <span className="ml-2 font-medium text-purple-500">T</span> 同日买卖
          </span>
        ) : null}
        <span className="ml-auto">普通K线红涨绿跌 · 成交量在下</span>
      </div>
    </div>
  )
}
