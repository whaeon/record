import { useEffect, useMemo, useRef, useState } from "react"
import { Loader2 } from "lucide-react"
import {
  CandlestickSeries,
  ColorType,
  createChart,
  HistogramSeries,
  LineSeries,
  type IChartApi,
  type ISeriesApi,
  type Time,
} from "lightweight-charts"
import { getStockBars, type StockBar } from "@/api/stocks"
import { Button } from "@/components/ui/button"
import { toastApiError } from "@/lib/notify"
import { cn } from "cn"

const UP = "#ef4444"
const DOWN = "#22c55e"

const RANGES = [
  { key: "1m", label: "1月", months: 1 },
  { key: "3m", label: "3月", months: 3 },
  { key: "6m", label: "6月", months: 6 },
  { key: "1y", label: "1年", months: 12 },
  { key: "all", label: "全部", months: 0 },
] as const

type RangeKey = (typeof RANGES)[number]["key"]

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

// StockKline renders a daily candlestick chart with volume and MA5/10/20.
// `to` anchors the range window (normally the selected trading day) but the
// data is loaded through the latest available bar, so historical picks can be
// followed forward.
export function StockKline({ code, to }: { code: string; to: string }) {
  const containerRef = useRef<HTMLDivElement | null>(null)
  const chartRef = useRef<IChartApi | null>(null)
  const candleRef = useRef<ISeriesApi<"Candlestick"> | null>(null)
  const volumeRef = useRef<ISeriesApi<"Histogram"> | null>(null)
  const ma5Ref = useRef<ISeriesApi<"Line"> | null>(null)
  const ma10Ref = useRef<ISeriesApi<"Line"> | null>(null)
  const ma20Ref = useRef<ISeriesApi<"Line"> | null>(null)
  const [range, setRange] = useState<RangeKey>("6m")
  const [bars, setBars] = useState<StockBar[]>([])
  const [loading, setLoading] = useState(true)
  const [loaded, setLoaded] = useState(false)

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

    const observer = new ResizeObserver((entries) => {
      const width = entries[0]?.contentRect.width
      if (width && chartRef.current) chartRef.current.applyOptions({ width })
    })
    observer.observe(el)

    return () => {
      observer.disconnect()
      chart.remove()
      chartRef.current = null
      candleRef.current = null
      volumeRef.current = null
      ma5Ref.current = null
      ma10Ref.current = null
      ma20Ref.current = null
    }
  }, [])

  useEffect(() => {
    let cancelled = false
    // No upper bound: a historical pick must still show the days after it.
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
        setLoading(false)
        setLoaded(true)
      })
    return () => {
      cancelled = true
    }
  }, [code, from, anchor])

  useEffect(() => {
    if (!candleRef.current || !volumeRef.current) return
    candleRef.current.setData(
      bars.map((b) => ({
        time: b.date as Time,
        open: b.open,
        high: b.high,
        low: b.low,
        close: b.close,
      }))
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
    chartRef.current?.timeScale().fitContent()
  }, [bars])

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
        ) : null}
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
        <span className="ml-auto">红涨绿跌 · 成交量在下</span>
      </div>
    </div>
  )
}
