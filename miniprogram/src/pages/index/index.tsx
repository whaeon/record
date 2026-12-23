import { Button, Input, ScrollView, Text, View } from "@tarojs/components"
import Taro, { useDidShow, usePullDownRefresh } from "@tarojs/taro"
import { useCallback, useEffect, useRef, useState } from "react"
import { DateSheetPicker, type DateOption } from "../../components/DateSheetPicker"
import { PageShell } from "../../components/PageShell"
import { getMarketOverview } from "../../services/market"
import { getMiniPublicOverview } from "../../services/overview"
import { searchStocks } from "../../services/stocks"
import { getAvailableDates } from "../../services/dates"
import { getIndices } from "../../services/indices"
import type { IndexSummary, LimitStock, MiniMarketSummary, SuspendedStock } from "../../types/api"
import { ApiError, getErrorMessage } from "../../utils/request"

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
  pctText: string
  subText: string
  consecutive: number
  badgeText: string
  badgeClass: string
}

type MarketTab = "ladder" | "up" | "down" | "suspended"

const EMPTY_MARKET: MiniMarketSummary = {
  date: "", up: 0, down: 0, flat: 0, suspended: 0, limit_up: 0, limit_down: 0,
  limit_down_from_pool: false, coverage_complete: false, bars_ratio: 0,
}

function indexPointText(value: number): string {
  return typeof value === "number" && Number.isFinite(value) && value > 0 ? value.toFixed(2) : "—"
}

function indexPctText(value: number): string {
  if (!Number.isFinite(value)) return "—"
  return `${value >= 0 ? "+" : ""}${value.toFixed(2)}%`
}

function boardLabel(board: string): string {
  if (board === "main") return "主板"
  if (board === "gem") return "创业板"
  if (board === "star") return "科创板"
  if (board === "bse") return "北交所"
  return board || ""
}

function mapLimitRows(list: LimitStock[], kind: "up" | "down"): MarketListRow[] {
  return list.map((s, idx) => ({
    key: `${kind}-${s.code}-${idx}`,
    code: s.code,
    name: s.name,
    pctText: `${s.pct_chg >= 0 ? "+" : ""}${s.pct_chg.toFixed(2)}%`,
    subText: [s.industry, s.reason, s.limit_type].filter((x) => !!x).join(" · ") || boardLabel(s.board),
    consecutive: s.consecutive_count || 0,
    badgeText: kind === "up" ? "涨停" : "跌停",
    badgeClass: kind === "up" ? "rise" : "fall",
  }))
}

function mapSuspendedRows(list: SuspendedStock[]): MarketListRow[] {
  return list.map((s, idx) => ({
    key: `susp-${s.code}-${idx}`,
    code: s.code,
    name: s.name,
    pctText: s.reason || "停牌",
    subText: `开始 ${s.suspend_start || "—"} · 复牌 ${s.resume_date || "—"}`,
    consecutive: 0,
    badgeText: "停牌",
    badgeClass: "warning",
  }))
}

function groupLadder(rows: MarketListRow[]): { count: number; rows: MarketListRow[] }[] {
  const map = new Map<number, MarketListRow[]>()
  rows.filter((item) => item.consecutive >= 2).forEach((item) => {
    const list = map.get(item.consecutive) || []
    list.push(item)
    map.set(item.consecutive, list)
  })
  return Array.from(map.entries())
    .sort((a, b) => b[0] - a[0])
    .map(([count, list]) => ({ count, rows: list }))
}

export default function IndexPage() {
  const [dateOptions, setDateOptions] = useState<DateOption[]>([])
  const [date, setDate] = useState("")
  const [marketDate, setMarketDate] = useState("")
  const [market, setMarket] = useState<MiniMarketSummary>(EMPTY_MARKET)
  const [indices, setIndices] = useState<IndexSummary[]>([])
  const [indicesDate, setIndicesDate] = useState("")
  const [indicesLoading, setIndicesLoading] = useState(false)
  const [indicesError, setIndicesError] = useState("")
  const [hasOverview, setHasOverview] = useState(false)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState("")
  const [searchQuery, setSearchQuery] = useState("")
  const [searching, setSearching] = useState(false)
  const [searchRows, setSearchRows] = useState<StockRowView[]>([])
  const [searchMessage, setSearchMessage] = useState("")
  const [marketDetailLoading, setMarketDetailLoading] = useState(false)
  const [marketDetailError, setMarketDetailError] = useState("")
  const [marketLoadedForDate, setMarketLoadedForDate] = useState("")
  const [marketTab, setMarketTab] = useState<MarketTab>("ladder")
  const [limitUpRows, setLimitUpRows] = useState<MarketListRow[]>([])
  const [limitDownRows, setLimitDownRows] = useState<MarketListRow[]>([])
  const [suspendedRows, setSuspendedRows] = useState<MarketListRow[]>([])
  const detailSeq = useRef(0)

  const loadMarketDetail = useCallback(async (targetDate: string) => {
    const seq = ++detailSeq.current
    setMarketDetailLoading(true)
    setMarketDetailError("")
    try {
      const overview = await getMarketOverview(targetDate)
      if (seq !== detailSeq.current) return
      setLimitUpRows(mapLimitRows(overview.limit_up_stocks || [], "up"))
      setLimitDownRows(mapLimitRows(overview.limit_down_stocks || [], "down"))
      setSuspendedRows(mapSuspendedRows(overview.suspended_stocks || []))
      setMarketLoadedForDate(targetDate)
    } catch (err) {
      if (seq !== detailSeq.current) return
      if (!(err instanceof ApiError && err.status === 401)) {
        setMarketDetailError(getErrorMessage(err, "加载涨跌停名单失败"))
      }
    } finally {
      if (seq === detailSeq.current) setMarketDetailLoading(false)
    }
  }, [])

  const loadIndices = useCallback(async () => {
    setIndicesLoading(true)
    setIndicesError("")
    try {
      const res = await getIndices()
      const list = (res.indices || []).filter((item) => typeof item.price === "number" || typeof item.pct_chg === "number")
      setIndices(list)
      setIndicesDate(res.date || list[0]?.date || "")
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        setIndicesError("指数行情暂不可用")
      }
    } finally {
      setIndicesLoading(false)
    }
  }, [])

  const loadOverview = useCallback(async (targetDate: string) => {
    setLoading(true)
    setError("")
    try {
      const pub = await getMiniPublicOverview(targetDate || undefined)
      setMarketDate(pub.market.date)
      setMarket(pub.market)
      setHasOverview(true)
      void loadMarketDetail(pub.market.date || pub.date)
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        setError(getErrorMessage(err, "加载大盘数据失败"))
      }
    } finally {
      setLoading(false)
      Taro.stopPullDownRefresh()
    }
  }, [loadMarketDetail])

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
    setMarketDetailError("")
    void loadOverview(value)
  }

  const onLatestDate = () => {
    if (!date && marketLoadedForDate) {
      void loadOverview("")
      return
    }
    setDate("")
    setSearchRows([])
    setSearchMessage("")
    setMarketLoadedForDate("")
    setMarketDetailError("")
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
          badgeClass: row.is_limit_up ? "rise" : row.is_failed_limit ? "warning" : "neutral",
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

  const ladderGroups = groupLadder(limitUpRows)
  const tabRows = marketTab === "down" ? limitDownRows : marketTab === "suspended" ? suspendedRows : limitUpRows

  return (
    <PageShell dock current="overview" fab>
      <View className="gl-card gl-market-card">
        <View className="gl-market-head">
          <Text className="gl-section-title">大盘</Text>
          <View className="gl-market-head-tools">
            <DateSheetPicker
              value={marketDate}
              options={dateOptions}
              onChange={onDateChange}
              placeholder="选择交易日"
              title="选择市场交易日"
              emptyText="暂无可用历史交易日数据"
            />
            <Text className={`gl-market-latest ${date ? "" : "is-latest"}`} onClick={onLatestDate}>回到最新</Text>
          </View>
        </View>

        <View className="gl-index-meta">
          <Text>核心指数</Text>
          <Text className="gl-mono">{indicesDate || marketDate || "最新"}</Text>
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
          <ScrollView scrollX className="gl-index-strip">
            <View className="gl-index-strip-inner">
              {indices.map((item) => {
                const up = item.pct_chg > 0
                const down = item.pct_chg < 0
                const pctClass = up ? "gl-up" : down ? "gl-down" : "gl-muted"
                return (
                  <View className="gl-index-chip" key={item.symbol}>
                    <Text className="gl-index-chip-name">{item.name}</Text>
                    <Text className={`gl-index-chip-value gl-mono ${pctClass}`}>{indexPointText(item.price)}</Text>
                    <Text className={`gl-index-chip-pct gl-mono ${pctClass}`}>{indexPctText(item.pct_chg)}</Text>
                  </View>
                )
              })}
            </View>
          </ScrollView>
        )}
        {indices.length > 0 && indicesError ? (
          <View className="gl-index-inline-error" onClick={() => void loadIndices()}>
            <Text>{indicesError}</Text>
            <Text className="gl-index-retry">重试</Text>
          </View>
        ) : null}

        {loading && !hasOverview ? (
          <View className="gl-state compact">
            <View className="gl-state-title">正在读取大盘数据</View>
            <View className="gl-state-desc">加载涨跌分布与涨跌停统计</View>
            <View className="gl-loading-bar"><View className="gl-loading-bar-inner" /></View>
          </View>
        ) : null}
        {!loading && error && !hasOverview ? (
          <View className="gl-state compact">
            <View className="gl-state-title">大盘数据加载失败</View>
            <View className="gl-state-desc">{error}</View>
            <View className="gl-state-action" onClick={() => void loadOverview(date)}>重新加载</View>
          </View>
        ) : null}
        {hasOverview ? (
          <>
            <View className="gl-breadth-compact">
              <View className="gl-breadth-counts">
                <Text className="gl-up">涨 {market.up}</Text>
                <Text>平 {market.flat}</Text>
                <Text className="gl-down">跌 {market.down}</Text>
              </View>
              <View className="gl-stack-bar">
                <View className="gl-stack-up" style={{ width: `${market.up + market.down + market.flat > 0 ? Math.max(0, Math.round((market.up / (market.up + market.down + market.flat)) * 1000) / 10) : 0}%` }} />
                <View className="gl-stack-flat" style={{ width: `${market.up + market.down + market.flat > 0 ? Math.max(0, Math.round((market.flat / (market.up + market.down + market.flat)) * 1000) / 10) : 0}%` }} />
                <View className="gl-stack-down" style={{ width: `${market.up + market.down + market.flat > 0 ? Math.max(0, Math.round((market.down / (market.up + market.down + market.flat)) * 1000) / 10) : 0}%` }} />
              </View>
            </View>
            {error ? <View className="gl-field-error">{error}</View> : null}
          </>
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

      {hasOverview ? (
        <View className="gl-card gl-ladder-card">
          <View className="gl-section-head">
            <Text className="gl-section-title">连板天梯</Text>
            <Text className="gl-section-note">涨停 {market.limit_up} · 跌停 {market.limit_down} · 停牌 {market.suspended}</Text>
          </View>
          <View className="gl-segment full gl-market-tabs">
            <View className={`gl-segment-item ${marketTab === "ladder" ? "active" : ""}`} onClick={() => setMarketTab("ladder")}>连板</View>
            <View className={`gl-segment-item ${marketTab === "up" ? "active" : ""}`} onClick={() => setMarketTab("up")}>涨停 {market.limit_up}</View>
            <View className={`gl-segment-item ${marketTab === "down" ? "active" : ""}`} onClick={() => setMarketTab("down")}>跌停 {market.limit_down}</View>
            <View className={`gl-segment-item ${marketTab === "suspended" ? "active" : ""}`} onClick={() => setMarketTab("suspended")}>停牌 {market.suspended}</View>
          </View>
          {marketDetailLoading && marketLoadedForDate !== (marketDate || "") ? (
            <View className="gl-empty-line">正在读取盘面名单…</View>
          ) : marketDetailError && marketLoadedForDate !== (marketDate || "") ? (
            <View className="gl-state compact">
              <View className="gl-state-desc">{marketDetailError}</View>
              <View className="gl-state-action" onClick={() => void loadMarketDetail(marketDate)}>重试</View>
            </View>
          ) : marketTab === "ladder" ? (
            ladderGroups.length === 0 ? (
              <View className="gl-empty-line">当日暂无连板股</View>
            ) : (
              ladderGroups.map((group) => (
                <View className="gl-ladder-group" key={group.count}>
                  <View className="gl-ladder-tier">
                    <Text className="gl-ladder-tier-label">{group.count} 连板</Text>
                    <Text className="gl-ladder-tier-count">{group.rows.length} 只</Text>
                  </View>
                  {group.rows.map((item) => (
                    <View className="gl-quote-row" key={item.key} onClick={() => openStock(item.code)}>
                      <View className="gl-quote-main">
                        <View className="gl-row">
                          <Text className="gl-quote-code">{item.code}</Text>
                          <Text className="gl-quote-name">{item.name}</Text>
                        </View>
                        <Text className="gl-quote-sub">{item.subText}</Text>
                      </View>
                      <View className="gl-list-side">
                        <Text className="gl-badge rise">{group.count}连板</Text>
                        <Text className="gl-quote-pct gl-up">{item.pctText}</Text>
                      </View>
                    </View>
                  ))}
                </View>
              ))
            )
          ) : tabRows.length === 0 ? (
            <View className="gl-empty-line">当前分类暂无股票</View>
          ) : (
            <View className="gl-search-results">
              {tabRows.map((item) => (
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
                    <Text className={`gl-list-main-text ${marketTab === "down" ? "gl-down" : marketTab === "up" ? "gl-up" : "gl-muted"}`}>{item.pctText}</Text>
                  </View>
                </View>
              ))}
            </View>
          )}
        </View>
      ) : null}
    </PageShell>
  )
}
