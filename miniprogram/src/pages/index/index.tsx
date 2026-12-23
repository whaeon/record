import { Button, Input, ScrollView, Text, View } from "@tarojs/components"
import Taro, { useDidShow, usePullDownRefresh } from "@tarojs/taro"
import { useCallback, useEffect, useState } from "react"
import { DateSheetPicker, type DateOption } from "../../components/DateSheetPicker"
import { PageShell } from "../../components/PageShell"
import { ErrorPanel, LoadingPanel } from "../../components/StatePanel"
import { hasSession } from "../../services/auth"
import { getMarketOverview } from "../../services/market"
import { getMiniOverview, getMiniPublicOverview } from "../../services/overview"
import { searchStocks } from "../../services/stocks"
import { getAvailableDates } from "../../services/dates"
import { getIndices } from "../../services/indices"
import type { IndexSummary, LimitStock, MiniMarketSummary, StrategyMetric, SuspendedStock } from "../../types/api"
import { clearSession } from "../../utils/session"
import { ApiError, getErrorMessage } from "../../utils/request"

interface MetricView {
  id: number
  strategy_name: string
  total_picks: number
  limit_up_count: number
  failed_limit_count: number
  sourceLabel: string
  sealRateText: string
  breakRateText: string
  sealWidth: number
}

interface StockRowView {
  code: string
  name: string
  detailText: string
  closeText: string
  pctText: string
  pctClass: string
  badgeText: string
  badgeClass: string
}

interface MarketListRow {
  key: string
  code: string
  name: string
  mainText: string
  subText: string
  badgeText: string
  badgeClass: string
}

const EMPTY_MARKET: MiniMarketSummary = {
  date: "", up: 0, down: 0, flat: 0, suspended: 0, limit_up: 0, limit_down: 0,
  limit_down_from_pool: false, coverage_complete: false, bars_ratio: 0,
}

const HOME_INDEX_SYMBOLS = ["sh000001", "sz399001", "sz399006", "sh000300"] as const

function indexPointText(value: number): string {
  return typeof value === "number" && Number.isFinite(value) && value > 0 ? value.toFixed(2) : "—"
}

function indexPctText(value: number): string {
  if (!Number.isFinite(value)) return "—"
  return `${value >= 0 ? "+" : ""}${value.toFixed(2)}%`
}

function percent(value: number): string {
  return `${(value * 100).toFixed(1)}%`
}

function boardLabel(board: string): string {
  if (board === "main") return "主板"
  if (board === "gem") return "创业板"
  if (board === "star") return "科创板"
  if (board === "bse") return "北交所"
  return board || ""
}

function mapMetric(m: StrategyMetric): MetricView {
  const seal = Math.max(0, Math.min(100, Math.round(m.seal_rate * 100)))
  return {
    id: m.id,
    strategy_name: m.strategy_name,
    total_picks: m.total_picks,
    limit_up_count: m.limit_up_count,
    failed_limit_count: m.failed_limit_count,
    sourceLabel: m.source === "manual" ? "手动修正" : "自动计算",
    sealRateText: `${(m.seal_rate * 100).toFixed(1)}%`,
    breakRateText: `${(m.break_rate * 100).toFixed(1)}%`,
    sealWidth: seal,
  }
}

function mapLimitRows(list: LimitStock[], kind: "up" | "down"): MarketListRow[] {
  return list.map((s, idx) => ({
    key: `${kind}-${s.code}-${idx}`,
    code: s.code,
    name: s.name,
    mainText: `${s.pct_chg >= 0 ? "+" : ""}${s.pct_chg.toFixed(2)}%${s.consecutive_count ? ` · ${s.consecutive_count} 连板` : ""}`,
    subText: [s.industry, s.reason, s.limit_type].filter((x) => !!x).join(" · ") || boardLabel(s.board),
    badgeText: kind === "up" ? "涨停" : "跌停",
    badgeClass: kind === "up" ? "rise" : "fall",
  }))
}

function mapSuspendedRows(list: SuspendedStock[]): MarketListRow[] {
  return list.map((s, idx) => ({
    key: `susp-${s.code}-${idx}`,
    code: s.code,
    name: s.name,
    mainText: s.reason || "停牌",
    subText: `开始 ${s.suspend_start || "—"} · 复牌 ${s.resume_date || "—"}`,
    badgeText: "停牌",
    badgeClass: "warning",
  }))
}

export default function IndexPage() {
  const [isLoggedIn, setIsLoggedIn] = useState(false)
  const [dateOptions, setDateOptions] = useState<DateOption[]>([])
  const [date, setDate] = useState("")
  const [marketDate, setMarketDate] = useState("")
  const [market, setMarket] = useState<MiniMarketSummary>(EMPTY_MARKET)
  const [indices, setIndices] = useState<IndexSummary[]>([])
  const [indicesDate, setIndicesDate] = useState("")
  const [indicesLoading, setIndicesLoading] = useState(false)
  const [indicesError, setIndicesError] = useState("")
  const [hasOverview, setHasOverview] = useState(false)
  const [metricsDate, setMetricsDate] = useState("")
  const [metrics, setMetrics] = useState<MetricView[]>([])
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState("")
  const [searchQuery, setSearchQuery] = useState("")
  const [searching, setSearching] = useState(false)
  const [searchRows, setSearchRows] = useState<StockRowView[]>([])
  const [searchMessage, setSearchMessage] = useState("")
  const [showMarketDetail, setShowMarketDetail] = useState(false)
  const [marketDetailLoading, setMarketDetailLoading] = useState(false)
  const [marketDetailError, setMarketDetailError] = useState("")
  const [marketLoadedForDate, setMarketLoadedForDate] = useState("")
  const [marketTab, setMarketTab] = useState("up")
  const [limitUpRows, setLimitUpRows] = useState<MarketListRow[]>([])
  const [limitDownRows, setLimitDownRows] = useState<MarketListRow[]>([])
  const [suspendedRows, setSuspendedRows] = useState<MarketListRow[]>([])

  const loadMarketDetail = useCallback(async (targetDate: string) => {
    setMarketDetailLoading(true)
    setMarketDetailError("")
    try {
      const overview = await getMarketOverview(targetDate)
      const up = mapLimitRows(overview.limit_up_stocks || [], "up")
      const down = mapLimitRows(overview.limit_down_stocks || [], "down")
      const susp = mapSuspendedRows(overview.suspended_stocks || [])
      const tab = up.length > 0 ? "up" : down.length > 0 ? "down" : "suspended"
      setLimitUpRows(up)
      setLimitDownRows(down)
      setSuspendedRows(susp)
      setMarketTab(tab)
      setMarketLoadedForDate(targetDate)
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        setMarketDetailError(getErrorMessage(err, "加载涨跌停名单失败"))
      }
    } finally {
      setMarketDetailLoading(false)
    }
  }, [])

  const loadIndices = useCallback(async () => {
    setIndicesLoading(true)
    setIndicesError("")
    try {
      const res = await getIndices()
      const bySymbol = new Map((res.indices || []).map((item) => [item.symbol, item]))
      const core = HOME_INDEX_SYMBOLS.map((symbol) => bySymbol.get(symbol)).filter((item): item is IndexSummary => !!item)
      setIndices(core)
      setIndicesDate(res.date || core[0]?.date || "")
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        setIndicesError("指数行情暂不可用")
      }
      // Keep any already loaded indices visible; a failure must not block the
      // market overview or other homepage modules.
    } finally {
      setIndicesLoading(false)
    }
  }, [])

  const loadOverview = useCallback(async (targetDate: string) => {
    setLoading(true)
    setError("")
    try {
      type OverviewLike = {
        date: string
        market: MiniMarketSummary
        metrics_date?: string
        metrics?: StrategyMetric[]
      }
      let overview: OverviewLike
      if (hasSession()) {
        try {
          overview = await getMiniOverview(targetDate || undefined, true)
          setIsLoggedIn(true)
        } catch (err) {
          if (err instanceof ApiError && err.status === 401) {
            clearSession()
            setIsLoggedIn(false)
            const pub = await getMiniPublicOverview(targetDate || undefined)
            overview = { date: pub.date, market: pub.market, metrics_date: "", metrics: [] }
          } else {
            throw err
          }
        }
      } else {
        const pub = await getMiniPublicOverview(targetDate || undefined)
        overview = { date: pub.date, market: pub.market, metrics_date: "", metrics: [] }
        setIsLoggedIn(false)
      }
      setMarketDate(overview.market.date)
      setMarket(overview.market)
      setHasOverview(true)
      setMetricsDate(overview.metrics_date || "")
      setMetrics((overview.metrics || []).map(mapMetric))
      setMarketDate(overview.market.date)
      if (showMarketDetail && marketLoadedForDate !== overview.date) {
        void loadMarketDetail(overview.date)
      }
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        setError(getErrorMessage(err, "加载概览失败"))
      }
    } finally {
      setLoading(false)
      Taro.stopPullDownRefresh()
    }
  }, [showMarketDetail, marketLoadedForDate, loadMarketDetail])

  useEffect(() => {
    getAvailableDates(250)
      .then((res) => {
        const options: DateOption[] = res.dates.map((d) => ({
          date: d.date,
          hint: `当日行情 ${d.bars} 只`,
          warn: res.reference_rows > 0 && d.bars < res.reference_rows * 0.9,
        }))
        setDateOptions(options)
      })
      .catch(() => undefined)
  }, [])

  useDidShow(() => {
    setIsLoggedIn(hasSession())
    void loadOverview(date)
    void loadIndices()
  })

  usePullDownRefresh(() => {
    void loadOverview(date)
    void loadIndices()
  })

  const onDateChange = (value: string) => {
    setDate(value)
    setSearchRows([])
    setSearchMessage("")
    setMarketLoadedForDate("")
    void loadOverview(value)
  }

  const onLatestDate = () => {
    setDate("")
    setMarketLoadedForDate("")
    void loadOverview("")
  }

  const onSearch = async () => {
    const q = searchQuery.trim()
    if (!q) {
      setSearchRows([])
      setSearchMessage("")
      return
    }
    setSearching(true)
    setSearchMessage("")
    try {
      const res = await searchStocks(q, marketDate || undefined)
      const rows: StockRowView[] = res.rows.map((row) => {
        const pct = row.pct_chg
        return {
          code: row.code,
          name: row.name,
          detailText: `${boardLabel(row.board)}${row.industry ? ` · ${row.industry}` : ""}${row.is_suspended ? " · 停牌" : ""}`,
          closeText: typeof row.close === "number" ? row.close.toFixed(2) : "—",
          pctText: typeof pct === "number" ? `${pct >= 0 ? "+" : ""}${pct.toFixed(2)}%` : "—",
          pctClass: typeof pct === "number" && pct > 0 ? "gl-up" : typeof pct === "number" && pct < 0 ? "gl-down" : "gl-muted",
          badgeText: row.is_limit_up ? "涨停" : row.is_failed_limit ? "炸板" : row.is_suspended ? "停牌" : "",
          badgeClass: row.is_limit_up ? "success" : row.is_failed_limit ? "warning" : "neutral",
        }
      })
      setSearchRows(rows)
      setSearchMessage(rows.length === 0 ? "未搜索到匹配股票" : "")
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        setSearchMessage(getErrorMessage(err, "搜索股票失败"))
        setSearchRows([])
      }
    } finally {
      setSearching(false)
    }
  }

  const openStock = (code: string) => {
    const dateQuery = marketDate ? `&date=${encodeURIComponent(marketDate)}` : ""
    Taro.navigateTo({ url: `/pages/stock-detail/index?code=${encodeURIComponent(code)}${dateQuery}` })
  }

  const toggleMarketDetail = () => {
    const next = !showMarketDetail
    setShowMarketDetail(next)
    if (!next) return
    const targetDate = marketDate || date
    if (targetDate && marketLoadedForDate !== targetDate) {
      void loadMarketDetail(targetDate)
    }
  }

  const rowsForTab = (tab: string) => (tab === "down" ? limitDownRows : tab === "suspended" ? suspendedRows : limitUpRows)

  const total = market.up + market.down + market.flat
  const upPercent = total > 0 ? Math.round((market.up / total) * 1000) / 10 : 0
  const downPercent = total > 0 ? Math.round((market.down / total) * 1000) / 10 : 0
  const flatPercent = total > 0 ? Math.max(0, Math.round((100 - upPercent - downPercent) * 10) / 10) : 0
  const marketRows = rowsForTab(marketTab)

  return (
    <PageShell dock current="overview" fab>
      <View className="gl-date-bar">
        <DateSheetPicker
          value={date || marketDate}
          options={dateOptions}
          onChange={onDateChange}
          placeholder="选择交易日"
          title="选择市场交易日"
          emptyText="暂无可用历史交易日数据"
        />
        <Button className="gl-btn ghost" onClick={onLatestDate}>回到最新</Button>
      </View>

      <View className="gl-card tight">
        <View className="gl-section-head">
          <Text className="gl-section-title">核心指数</Text>
          <Text className="gl-section-note gl-mono">{indicesDate || "最新"}</Text>
        </View>
        {indicesLoading && indices.length === 0 ? (
          <View className="gl-empty-line">正在读取指数行情…</View>
        ) : indices.length === 0 && indicesError ? (
          <View className="gl-index-error" onClick={() => void loadIndices()}>
            <Text className="gl-index-error-text">{indicesError}</Text>
            <Text className="gl-index-retry">重试</Text>
          </View>
        ) : indices.length === 0 ? (
          <View className="gl-empty-line">暂无指数行情</View>
        ) : (
          <View className="gl-index-grid">
            {indices.map((item) => {
              const up = item.pct_chg > 0
              const down = item.pct_chg < 0
              const pctClass = up ? "gl-up" : down ? "gl-down" : "gl-muted"
              return (
                <View className="gl-index-item" key={item.symbol}>
                  <Text className="gl-index-name">{item.name}</Text>
                  <Text className={`gl-index-point gl-mono ${pctClass}`}>{indexPointText(item.price)}</Text>
                  <Text className={`gl-index-pct gl-mono ${pctClass}`}>{indexPctText(item.pct_chg)}</Text>
                </View>
              )
            })}
          </View>
        )}
        {indices.length > 0 && indicesError ? (
          <View className="gl-index-inline-error" onClick={() => void loadIndices()}>
            <Text>{indicesError}</Text>
            <Text className="gl-index-retry">重试</Text>
          </View>
        ) : null}
      </View>

      <View className="gl-card tight">
        <View className="gl-search">
          <View className="gl-search-wrap">
            <View className="gl-search-icon" />
            <Input
              className="gl-search-input"
              value={searchQuery}
              placeholder="搜索代码或名称，例如 600000 / 平安"
              placeholderClass="gl-placeholder"
              confirmType="search"
              onInput={(e) => setSearchQuery(e.detail.value)}
              onConfirm={onSearch}
            />
          </View>
          <Button className="gl-btn small" loading={searching} disabled={searching} onClick={onSearch}>搜索</Button>
        </View>
        {searchMessage ? <View className="gl-empty-line">{searchMessage}</View> : null}
        {searchRows.length > 0 ? (
          <View className="gl-search-results">
            {searchRows.map((item) => (
              <View className="gl-quote-row" key={item.code} onClick={() => openStock(item.code)}>
                <View className="gl-quote-main">
                  <View className="gl-row">
                    <Text className="gl-quote-code">{item.code}</Text>
                    <Text className="gl-quote-name">{item.name}</Text>
                    {item.badgeText ? <Text className={`gl-badge ${item.badgeClass}`}>{item.badgeText}</Text> : null}
                  </View>
                  <Text className="gl-quote-sub">{item.detailText}</Text>
                </View>
                <View className="gl-quote-side">
                  <Text className="gl-quote-price">{item.closeText}</Text>
                  <Text className={`gl-quote-pct ${item.pctClass}`}>{item.pctText}</Text>
                </View>
              </View>
            ))}
          </View>
        ) : null}
      </View>

      {loading && !hasOverview ? <LoadingPanel title="正在读取市场全景" desc="加载盘面宽度、涨跌停名单与策略视图" /> : null}
      {!loading && error && !hasOverview ? <ErrorPanel title="市场概览加载失败" desc={error} onRetry={() => void loadOverview(date)} /> : null}

      {hasOverview ? (
        <>
          {error ? <View className="gl-field-error">{error}</View> : null}

          <View className="gl-card">
            <View className="gl-section-head">
              <Text className="gl-section-title">盘面宽度</Text>
              <Text className={`gl-badge ${market.coverage_complete ? "success" : "warning"}`}>
                {market.coverage_complete ? "数据完整" : "部分覆盖"}
              </Text>
            </View>
            <View className="gl-breadth-main">
              <Text className="gl-breadth-pct gl-up">
                {upPercent}%
              </Text>
              <View className="gl-breadth-meta">
                <View className="gl-breadth-meta-title">上涨占比</View>
                <View className="gl-breadth-meta-value">涨 {market.up} · 平 {market.flat} · 跌 {market.down}</View>
              </View>
            </View>
            <View className="gl-stack-bar">
              <View className="gl-stack-up" style={{ width: `${upPercent}%` }} />
              <View className="gl-stack-flat" style={{ width: `${flatPercent}%` }} />
              <View className="gl-stack-down" style={{ width: `${downPercent}%` }} />
            </View>
            <View className="gl-breadth-legend">
              <Text className="gl-up">涨 {upPercent}%</Text>
              <Text>平 {flatPercent}%</Text>
              <Text className="gl-down">跌 {downPercent}%</Text>
            </View>
            <View className="gl-limit-row">
              <View className="gl-limit-tile">
                <View className="gl-limit-tile-label">涨停</View>
                <View className="gl-limit-tile-value" style={{ color: "var(--up)" }}>{market.limit_up}</View>
              </View>
              <View className="gl-limit-tile">
                <View className="gl-limit-tile-label">跌停</View>
                <View className="gl-limit-tile-value" style={{ color: "var(--down)" }}>{market.limit_down}</View>
              </View>
              <View className="gl-limit-tile">
                <View className="gl-limit-tile-label">停牌</View>
                <View className="gl-limit-tile-value">{market.suspended}</View>
              </View>
            </View>
            <View className="gl-foot-note">
              日线覆盖率 {percent(market.bars_ratio)} · {market.coverage_complete ? "涨跌停统计来自完整采集" : "部分数据尚未齐全，统计仅含已采集个股"}
            </View>
          </View>

          <View className="gl-card">
            <View className="gl-section-head">
              <Text className="gl-section-title">涨跌停与停牌</Text>
              <Button className="gl-btn ghost" onClick={toggleMarketDetail}>{showMarketDetail ? "收起" : "展开名单"}</Button>
            </View>
            {showMarketDetail ? (
              <>
                <View className="gl-segment full">
                  <View className={`gl-segment-item ${marketTab === "up" ? "active" : ""}`} onClick={() => setMarketTab("up")}>涨停 {market.limit_up}</View>
                  <View className={`gl-segment-item ${marketTab === "down" ? "active" : ""}`} onClick={() => setMarketTab("down")}>跌停 {market.limit_down}</View>
                  <View className={`gl-segment-item ${marketTab === "suspended" ? "active" : ""}`} onClick={() => setMarketTab("suspended")}>停牌 {market.suspended}</View>
                </View>
                {marketDetailLoading ? (
                  <View className="gl-empty-line">正在读取盘面名单…</View>
                ) : marketDetailError ? (
                  <View className="gl-state compact">
                    <View className="gl-state-desc">{marketDetailError}</View>
                    <View className="gl-state-action" onClick={() => void loadMarketDetail(marketDate || date)}>重试</View>
                  </View>
                ) : marketRows.length === 0 ? (
                  <View className="gl-empty-line">当前分类暂无股票</View>
                ) : (
                  <View className="gl-search-results">
                    {marketRows.map((item) => (
                      <View className="gl-quote-row" key={item.key} onClick={() => openStock(item.code)}>
                        <View className="gl-quote-main">
                          <View className="gl-row">
                            <Text className="gl-quote-code">{item.code}</Text>
                            <Text className="gl-quote-name">{item.name}</Text>
                          </View>
                          <Text className="gl-quote-sub">{item.subText}</Text>
                        </View>
                        <View className="gl-list-side">
                          <Text className={`gl-badge ${item.badgeClass}`}>{item.badgeText}</Text>
                          <Text className="gl-list-main-text">{item.mainText}</Text>
                        </View>
                      </View>
                    ))}
                  </View>
                )}
              </>
            ) : (
              <View className="gl-empty-line">展开查看当日涨停、跌停与停牌清单，点击可进入个股详情。</View>
            )}
          </View>

          <View className="gl-card">
            <View className="gl-section-head">
              <Text className="gl-section-title">策略指标</Text>
              <Text className="gl-section-note gl-mono">{metricsDate || "—"}</Text>
            </View>
            {!isLoggedIn ? (
              <View className="gl-upsell">
                <View className="gl-state-title">登录解锁个人策略视图</View>
                <View className="gl-state-desc">游客可继续浏览市场、搜索个股与查看 K 线；策略指标、追踪、回测与复盘属于个人数据。</View>
                <View className="gl-state-action" onClick={() => Taro.navigateTo({ url: `/pages/login/index?redirect=${encodeURIComponent("/pages/index/index")}` })}>
                  登录 / 注册
                </View>
              </View>
            ) : metrics.length === 0 ? (
              <View className="gl-state compact">
                <View className="gl-state-title">暂无策略指标</View>
                <View className="gl-state-desc">创建策略并完成一次盘后计算后，这里会展示策略表现。</View>
              </View>
            ) : (
              <ScrollView scrollX className="gl-metric-strip">
                <View className="gl-metric-strip-inner">
                  {metrics.map((item) => (
                    <View className="gl-strategy-metric-card" key={item.id}>
                      <View className="gl-strategy-metric-head">
                        <Text className="gl-strategy-metric-name">{item.strategy_name}</Text>
                        <Text className="gl-badge neutral">{item.sourceLabel}</Text>
                      </View>
                      <View className="gl-strategy-metric-nums">
                        <View>
                          <Text className="gl-strategy-metric-num-label">命中</Text>
                          <Text className="gl-strategy-metric-num-value">{item.total_picks}</Text>
                        </View>
                        <View>
                          <Text className="gl-strategy-metric-num-label">涨停</Text>
                          <Text className="gl-strategy-metric-num-value" style={{ color: "var(--up)" }}>{item.limit_up_count}</Text>
                        </View>
                        <View>
                          <Text className="gl-strategy-metric-num-label">炸板</Text>
                          <Text className="gl-strategy-metric-num-value" style={{ color: "var(--warn)" }}>{item.failed_limit_count}</Text>
                        </View>
                      </View>
                      <View className="gl-progress-rail"><View className="gl-progress-fill" style={{ width: `${item.sealWidth}%` }} /></View>
                      <View className="gl-strategy-metric-foot">
                        <Text>封板率 {item.sealRateText}</Text>
                        <Text>炸板率 {item.breakRateText}</Text>
                      </View>
                    </View>
                  ))}
                </View>
              </ScrollView>
            )}
          </View>
        </>
      ) : null}
    </PageShell>
  )
}
