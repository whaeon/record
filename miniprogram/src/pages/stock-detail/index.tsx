import { Button, Text, View } from "@tarojs/components"
import Taro, { useLoad } from "@tarojs/taro"
import { useCallback, useState } from "react"
import { LineChart } from "../../components/LineChart"
import { PageShell } from "../../components/PageShell"
import { ErrorPanel, LoadingPanel } from "../../components/StatePanel"
import { getStock, getStockBars } from "../../services/stocks"
import type { StockBars, StockDetail } from "../../types/api"
import { ApiError, getErrorMessage } from "../../utils/request"

interface DetailView {
  code: string
  name: string
  date: string
  boardLabel: string
  industry: string
  listDate: string
  isSt: boolean
  closeText: string
  pctText: string
  pctClass: string
  openText: string
  highText: string
  lowText: string
  preCloseText: string
  amountText: string
  volumeText: string
  turnoverText: string
  freeFloatMktcapText: string
  freeFloatTurnoverText: string
  statusText: string
  statusClass: string
  limitStatusText: string
  consecutiveText: string
  suspensionText: string
}

const EMPTY_DETAIL: DetailView = {
  code: "", name: "", date: "", boardLabel: "—", industry: "", listDate: "", isSt: false,
  closeText: "—", pctText: "—", pctClass: "gl-muted", openText: "—", highText: "—", lowText: "—",
  preCloseText: "—", amountText: "—", volumeText: "—", turnoverText: "—", freeFloatMktcapText: "—",
  freeFloatTurnoverText: "—", statusText: "—", statusClass: "neutral", limitStatusText: "—",
  consecutiveText: "—", suspensionText: "",
}

function fmtPrice(v: number | null | undefined): string {
  return typeof v === "number" && v > 0 ? v.toFixed(2) : "—"
}

function fmtPct(v: number | null | undefined): string {
  if (typeof v !== "number") return "—"
  return `${v >= 0 ? "+" : ""}${v.toFixed(2)}%`
}

function fmtAmount(v: number | null | undefined): string {
  if (typeof v !== "number") return "—"
  if (Math.abs(v) >= 1e8) return `${(v / 1e8).toFixed(2)} 亿`
  if (Math.abs(v) >= 1e4) return `${(v / 1e4).toFixed(2)} 万`
  return v.toFixed(0)
}

function fmtVolume(v: number | null | undefined): string {
  if (typeof v !== "number") return "—"
  if (v >= 1e8) return `${(v / 1e8).toFixed(2)} 亿`
  if (v >= 1e4) return `${(v / 1e4).toFixed(2)} 万`
  return v.toFixed(0)
}

function fmtCap(v: number | null | undefined): string {
  if (typeof v !== "number") return "—"
  return `${(v / 1e8).toFixed(2)} 亿`
}

function boardLabel(board: string): string {
  if (board === "main") return "主板"
  if (board === "gem") return "创业板"
  if (board === "star") return "科创板"
  if (board === "bse") return "北交所"
  return board || "—"
}

function limitStatusLabel(status: string): string {
  if (status === "limit_up") return "涨停"
  if (status === "limit_down") return "跌停"
  if (status === "failed") return "炸板"
  return status || "—"
}

function mapDetail(d: StockDetail): DetailView {
  const pct = d.pct_chg
  let statusText = "正常交易"
  let statusClass = "neutral"
  if (d.suspension && d.suspension.is_suspended) {
    statusText = "停牌"
    statusClass = "warning"
  } else if (d.limit_status === "limit_up") {
    statusText = "涨停"
    statusClass = "rise"
  } else if (d.limit_status === "limit_down" || d.limit_status === "failed") {
    statusText = d.limit_status === "limit_down" ? "跌停" : "炸板"
    statusClass = d.limit_status === "limit_down" ? "fall" : "warning"
  }
  const parts: string[] = []
  if (d.suspension && d.suspension.is_suspended) {
    if (d.suspension.suspend_start) parts.push(`开始 ${d.suspension.suspend_start}`)
    if (d.suspension.resume_date) parts.push(`复牌 ${d.suspension.resume_date}`)
    if (d.suspension.reason) parts.push(d.suspension.reason)
  }
  return {
    code: d.code,
    name: d.name,
    date: d.date,
    boardLabel: boardLabel(d.board),
    industry: d.industry,
    listDate: d.list_date,
    isSt: d.is_st,
    closeText: fmtPrice(d.close),
    pctText: fmtPct(pct),
    pctClass: typeof pct === "number" && pct > 0 ? "gl-up" : typeof pct === "number" && pct < 0 ? "gl-down" : "gl-muted",
    openText: fmtPrice(d.open),
    highText: fmtPrice(d.high),
    lowText: fmtPrice(d.low),
    preCloseText: fmtPrice(d.pre_close),
    amountText: fmtAmount(d.amount),
    volumeText: fmtVolume(d.volume),
    turnoverText: typeof d.turnover === "number" ? `${d.turnover.toFixed(2)}%` : "—",
    freeFloatMktcapText: fmtCap(d.free_float_mktcap),
    freeFloatTurnoverText: typeof d.free_float_turnover === "number" ? `${d.free_float_turnover.toFixed(2)}%` : "—",
    statusText,
    statusClass,
    limitStatusText: limitStatusLabel(d.limit_status),
    consecutiveText: d.consecutive_count && d.consecutive_count > 0 ? `${d.consecutive_count} 板` : "—",
    suspensionText: parts.join(" · "),
  }
}

export default function StockDetailPage() {
  const [code, setCode] = useState("")
  const [date, setDate] = useState("")
  const [range, setRange] = useState(60)
  const [detail, setDetail] = useState<DetailView>(EMPTY_DETAIL)
  const [values, setValues] = useState<number[]>([])
  const [labels, setLabels] = useState<string[]>([])
  const [loading, setLoading] = useState(false)
  const [loaded, setLoaded] = useState(false)
  const [error, setError] = useState("")

  const loadBars = useCallback(async (targetCode: string, targetDate: string, targetRange: number) => {
    try {
      const bars: StockBars = await getStockBars(targetCode, {
        to: targetDate || undefined,
        limit: targetRange,
      })
      setValues(bars.bars.map((b) => b.close))
      setLabels(bars.bars.map((b) => b.date))
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        setValues([])
        setLabels([])
        setError(getErrorMessage(err, "加载 K 线失败"))
      }
    }
  }, [])

  const load = useCallback(async (targetCode: string, targetDate: string, targetRange: number) => {
    if (!targetCode) return
    setLoading(true)
    setError("")
    try {
      const res = await getStock(targetCode, targetDate || undefined)
      setDetail(mapDetail(res))
      setLoaded(true)
      Taro.setNavigationBarTitle({ title: res.name || "个股详情" })
      await loadBars(targetCode, targetDate, targetRange)
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        setError(getErrorMessage(err, "加载个股详情失败"))
      }
    } finally {
      setLoading(false)
    }
  }, [loadBars])

  useLoad((options: Record<string, string | undefined>) => {
    const targetCode = options.code ? decodeURIComponent(options.code) : ""
    const targetDate = options.date ? decodeURIComponent(options.date) : ""
    setCode(targetCode)
    setDate(targetDate)
    if (!targetCode) {
      setError("缺少股票代码")
      return
    }
    void load(targetCode, targetDate, 60)
  })

  const onRangeTap = (next: number) => {
    if (next === range) return
    setRange(next)
    void loadBars(code, date, next)
  }

  return (
    <PageShell fab>
      {loading && !loaded ? <LoadingPanel title="正在读取个股详情" desc="加载行情快照与 K 线走势" /> : null}
      {!loading && error && !loaded ? <ErrorPanel title="个股详情加载失败" desc={error} onRetry={() => void load(code, date, range)} /> : null}
      {loaded ? (
        <>
          {error ? <View className="gl-field-error">{error}</View> : null}
          <View className="gl-card">
            <View className="gl-section-head">
              <Text className="gl-section-title">行情快照</Text>
              <View className="gl-row">
                <Text className={`gl-badge ${detail.statusClass}`}>{detail.statusText}</Text>
                <Button className="gl-btn ghost" onClick={() => void load(code, date, range)}>刷新</Button>
              </View>
            </View>
            <View className="gl-quote-context">{detail.code} · {detail.date} · {detail.boardLabel}</View>
            <View className="gl-quote-hero">
              <View>
                <Text className="gl-quote-big">{detail.closeText}</Text>
                <View className={`gl-quote-change ${detail.pctClass}`}>{detail.pctText}</View>
              </View>
              <View className="gl-quote-badges">
                {detail.isSt ? <Text className="gl-badge warning">ST</Text> : null}
                {detail.consecutiveText !== "—" ? <Text className="gl-badge info">{detail.consecutiveText}</Text> : null}
              </View>
            </View>
            <View className="gl-grid-3 gl-mt-24">
              <View className="gl-stat"><View className="gl-stat-label">今开</View><View className="gl-stat-value sm">{detail.openText}</View></View>
              <View className="gl-stat"><View className="gl-stat-label">最高</View><View className="gl-stat-value sm">{detail.highText}</View></View>
              <View className="gl-stat"><View className="gl-stat-label">最低</View><View className="gl-stat-value sm">{detail.lowText}</View></View>
              <View className="gl-stat"><View className="gl-stat-label">昨收</View><View className="gl-stat-value sm">{detail.preCloseText}</View></View>
              <View className="gl-stat"><View className="gl-stat-label">成交额</View><View className="gl-stat-value sm">{detail.amountText}</View></View>
              <View className="gl-stat"><View className="gl-stat-label">换手率</View><View className="gl-stat-value sm">{detail.turnoverText}</View></View>
              <View className="gl-stat"><View className="gl-stat-label">自由流通市值</View><View className="gl-stat-value sm">{detail.freeFloatMktcapText}</View></View>
              <View className="gl-stat"><View className="gl-stat-label">实际换手率</View><View className="gl-stat-value sm">{detail.freeFloatTurnoverText}</View></View>
              <View className="gl-stat"><View className="gl-stat-label">成交量</View><View className="gl-stat-value sm">{detail.volumeText}</View></View>
            </View>
            {detail.suspensionText ? (
              <View className="gl-suspension-note">
                <Text className="gl-badge warning">停牌</Text>
                <Text className="gl-muted">{detail.suspensionText}</Text>
              </View>
            ) : null}
          </View>

          <View className="gl-card">
            <View className="gl-section-head">
              <Text className="gl-section-title">收盘价走势</Text>
              <View className="gl-range-tabs">
                {[30, 60, 120].map((r) => (
                  <Text key={r} className={`gl-range-tab ${range === r ? "active" : ""}`} onClick={() => onRangeTap(r)}>
                    {r}日
                  </Text>
                ))}
              </View>
            </View>
            <LineChart values={values} labels={labels} emptyText="暂无日 K 线数据" />
            <View className="gl-chart-legend">纵轴：收盘价（元）· 横轴：交易日</View>
          </View>

          <View className="gl-card">
            <View className="gl-section-head">
              <Text className="gl-section-title">基础信息</Text>
            </View>
            <View className="gl-kv"><Text className="gl-kv-key">所属板块</Text><Text className="gl-kv-value">{detail.boardLabel}</Text></View>
            <View className="gl-kv"><Text className="gl-kv-key">所属行业</Text><Text className="gl-kv-value">{detail.industry || "—"}</Text></View>
            <View className="gl-kv"><Text className="gl-kv-key">上市日期</Text><Text className="gl-kv-value gl-mono">{detail.listDate || "—"}</Text></View>
            <View className="gl-kv"><Text className="gl-kv-key">涨跌停状态</Text><Text className="gl-kv-value">{detail.limitStatusText}</Text></View>
            <View className="gl-kv"><Text className="gl-kv-key">连板数</Text><Text className="gl-kv-value">{detail.consecutiveText}</Text></View>
          </View>
        </>
      ) : null}
    </PageShell>
  )
}
