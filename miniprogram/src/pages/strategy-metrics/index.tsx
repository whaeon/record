import { ScrollView, Text, View } from "@tarojs/components"
import Taro, { useLoad, usePullDownRefresh } from "@tarojs/taro"
import { useCallback, useState } from "react"
import { DateSheetPicker, type DateOption } from "../../components/DateSheetPicker"
import { LineChart } from "../../components/LineChart"
import { PageShell } from "../../components/PageShell"
import { ErrorPanel, LoadingPanel } from "../../components/StatePanel"
import { listMetricDates, listMetrics } from "../../services/metrics"
import { listStrategies } from "../../services/strategies"
import type { StrategyMetric } from "../../types/api"
import { requireLoginOrRedirect } from "../../utils/authGuard"
import { ApiError, getErrorMessage } from "../../utils/request"

type MetricKey = "total_picks" | "limit_up_count" | "failed_limit_count" | "seal_rate" | "break_rate"

const METRIC_TABS: { key: MetricKey; label: string; axis: string }[] = [
  { key: "total_picks", label: "命中", axis: "命中票数（只）" },
  { key: "limit_up_count", label: "涨停", axis: "涨停票数（只）" },
  { key: "failed_limit_count", label: "炸板", axis: "炸板票数（只）" },
  { key: "seal_rate", label: "封板率", axis: "封板率（%）" },
  { key: "break_rate", label: "炸板率", axis: "炸板率（%）" },
]

function metricValue(m: StrategyMetric, key: MetricKey): number {
  if (key === "seal_rate") return Math.round(m.seal_rate * 1000) / 10
  if (key === "break_rate") return Math.round(m.break_rate * 1000) / 10
  return Number(m[key]) || 0
}

export default function StrategyMetricsPage() {
  const [strategyId, setStrategyId] = useState(0)
  const [strategyName, setStrategyName] = useState("")
  const [booted, setBooted] = useState(false)
  const [loading, setLoading] = useState(false)
  const [loaded, setLoaded] = useState(false)
  const [error, setError] = useState("")
  const [dateOptions, setDateOptions] = useState<DateOption[]>([])
  const [source, setSource] = useState<"auto" | "manual">("auto")
  const [fromDate, setFromDate] = useState("")
  const [toDate, setToDate] = useState("")
  const [rows, setRows] = useState<StrategyMetric[]>([])
  const [metricKey, setMetricKey] = useState<MetricKey>("total_picks")
  const [dateSheetOpen, setDateSheetOpen] = useState(false)

  const fetchMetrics = useCallback(async (sid: number, src: "auto" | "manual", from: string, to: string) => {
    setLoading(true)
    setError("")
    try {
      const list = await listMetrics({
        from: from || undefined,
        to: to || undefined,
        strategy_id: sid,
        source: src,
      })
      const sorted = list.slice().sort((a, b) => a.date.localeCompare(b.date) || a.id - b.id)
      setRows(sorted)
      setLoaded(true)
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        setError(getErrorMessage(err, "加载指标历史失败"))
      }
    } finally {
      setLoading(false)
      Taro.stopPullDownRefresh()
    }
  }, [])

  const bootstrap = useCallback(async (sid: number, preferredFrom = "", preferredTo = "") => {
    setBooted(false)
    setLoading(true)
    setError("")
    try {
      const [strategies, dates] = await Promise.all([listStrategies(), listMetricDates()])
      const target = strategies.find((s) => s.id === sid)
      if (!target) {
        setError("策略不存在或已删除")
        setLoaded(false)
        return
      }
      setStrategyId(sid)
      setStrategyName(target.name)
      const sorted = dates.slice().sort()
      setDateOptions(sorted.slice().reverse().map((d) => ({ date: d })))
      const nextFrom = preferredFrom && sorted.includes(preferredFrom)
        ? preferredFrom
        : (sorted.length > 0 ? sorted[Math.max(0, sorted.length - 45)] : "")
      const nextTo = preferredTo && sorted.includes(preferredTo)
        ? preferredTo
        : (sorted.length > 0 ? sorted[sorted.length - 1] : "")
      setFromDate(nextFrom)
      setToDate(nextTo)
      await fetchMetrics(sid, "auto", nextFrom, nextTo)
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        setError(getErrorMessage(err, "加载策略失败"))
      }
    } finally {
      setLoading(false)
      setBooted(true)
      Taro.stopPullDownRefresh()
    }
  }, [fetchMetrics])

  useLoad((options: Record<string, string | undefined>) => {
    const sid = Number(options.strategy_id || "")
    const raw = `/pages/strategy-metrics/index?strategy_id=${encodeURIComponent(String(options.strategy_id || ""))}&name=${encodeURIComponent(options.name || "")}`
    if (!requireLoginOrRedirect(raw)) return
    if (!sid) {
      setError("缺少策略参数")
      setBooted(true)
      return
    }
    setStrategyId(sid)
    if (options.name) {
      try { setStrategyName(decodeURIComponent(options.name)) } catch { setStrategyName(options.name) }
    }
    void bootstrap(sid)
  })

  usePullDownRefresh(() => {
    if (!strategyId) {
      Taro.stopPullDownRefresh()
      return
    }
    void fetchMetrics(strategyId, source, fromDate, toDate)
  })

  if (!booted) {
    return (
      <PageShell fab>
        <LoadingPanel title="正在读取指标历史" desc="加载策略、指标日期与历史记录" />
      </PageShell>
    )
  }

  if (error && !loaded) {
    return (
      <PageShell fab>
        <ErrorPanel title="指标历史加载失败" desc={error} onRetry={() => {
          if (strategyId) void bootstrap(strategyId, fromDate, toDate)
          else Taro.navigateBack()
        }} />
      </PageShell>
    )
  }

  const latest = rows.length > 0 ? rows[rows.length - 1] : null
  const chartLabels = rows.map((m) => m.date)
  const chartValues = rows.map((m) => metricValue(m, metricKey))
  const activeTab = METRIC_TABS.find((t) => t.key === metricKey) || METRIC_TABS[0]
  const rowsDesc = rows.slice().reverse()

  const onSourceChange = (next: "auto" | "manual") => {
    if (next === source) return
    setSource(next)
    if (strategyId) void fetchMetrics(strategyId, next, fromDate, toDate)
  }

  const onFromChange = (value: string) => {
    setFromDate(value)
    if (strategyId) void fetchMetrics(strategyId, source, value, toDate)
  }

  const onToChange = (value: string) => {
    setToDate(value)
    if (strategyId) void fetchMetrics(strategyId, source, fromDate, value)
  }

  return (
    <PageShell fab>
      {error ? <View className="gl-field-error">{error}</View> : null}

      <View className="gl-card">
        <View className="gl-section-head">
          <View className="gl-grow">
            <Text className="gl-section-title">{strategyName || "策略指标"}</Text>
            <Text className="gl-section-note gl-block-note">指标历史</Text>
          </View>
          <Text className="gl-badge neutral">{source === "manual" ? "手动" : "自动"}</Text>
        </View>
        <View className="gl-filter-row">
          <Text className="gl-filter-label">指标来源</Text>
          <View className="gl-segment">
            <View className={`gl-segment-item ${source === "auto" ? "active" : ""}`} onClick={() => onSourceChange("auto")}>自动</View>
            <View className={`gl-segment-item ${source === "manual" ? "active" : ""}`} onClick={() => onSourceChange("manual")}>手动</View>
          </View>
        </View>
        <View className="gl-date-grid">
          <View>
            <Text className="gl-label">开始日期</Text>
            <DateSheetPicker
              value={fromDate}
              options={dateOptions}
              onChange={onFromChange}
              onOpenChange={setDateSheetOpen}
              placeholder="不限"
              title="指标开始日期"
              allowClear
              clearLabel="不限日期"
              emptyText="暂无指标日期数据"
            />
          </View>
          <Text className="gl-muted" style={{ paddingTop: "28px" }}>—</Text>
          <View>
            <Text className="gl-label">结束日期</Text>
            <DateSheetPicker
              value={toDate}
              options={dateOptions}
              onChange={onToChange}
              onOpenChange={setDateSheetOpen}
              placeholder="不限"
              title="指标结束日期"
              allowClear
              clearLabel="不限日期"
              emptyText="暂无指标日期数据"
            />
          </View>
        </View>
      </View>

      <View className="gl-card">
        <View className="gl-section-head">
          <Text className="gl-section-title">历史趋势</Text>
          <Text className="gl-section-note gl-mono">{latest ? `最新 ${latest.date}` : "—"}</Text>
        </View>
        <ScrollView scrollX className="gl-chip-scroll">
          <View className="gl-chip-row">
            {METRIC_TABS.map((tab) => (
              <View
                key={tab.key}
                className={`gl-chip ${metricKey === tab.key ? "active" : ""}`}
                onClick={() => setMetricKey(tab.key)}
              >
                {tab.label}
              </View>
            ))}
          </View>
        </ScrollView>
        {loading && !loaded ? (
          <View className="gl-state compact">
            <View className="gl-state-title">正在加载指标历史…</View>
          </View>
        ) : dateSheetOpen ? (
          <View className="gl-chart-box">
            <View className="gl-chart-empty">选择日期中…</View>
          </View>
        ) : rows.length === 0 ? (
          <View className="gl-chart-box">
            <View className="gl-chart-empty">所选范围内暂无指标数据</View>
          </View>
        ) : (
          <LineChart values={chartValues} labels={chartLabels} emptyText="所选范围内暂无指标数据" />
        )}
        <View className="gl-chart-legend">纵轴：{activeTab.axis} · 横轴：指标日期</View>
      </View>

      <View className="gl-card">
        <View className="gl-section-head">
          <Text className="gl-section-title">历史指标</Text>
          <Text className="gl-section-note">共 {rows.length} 条</Text>
        </View>
        {rowsDesc.length === 0 ? (
          <View className="gl-state compact">
            <View className="gl-state-title">所选范围内暂无指标</View>
            <View className="gl-state-desc">调整指标来源或日期范围后再查看。</View>
          </View>
        ) : (
          <View className="gl-metrics-history-list">
            {rowsDesc.map((m) => (
              <View className="gl-metrics-history-row" key={m.id}>
                <View className="gl-metrics-history-head">
                  <Text className="gl-metric-row-date gl-mono">{m.date}</Text>
                  <Text className="gl-badge neutral">{m.source === "manual" ? "手动" : "自动"}</Text>
                </View>
                <View className="gl-metrics-history-nums">
                  <Text>命中 <Text className="gl-metrics-history-strong gl-mono">{m.total_picks}</Text></Text>
                  <Text style={{ color: "var(--up)" }}>涨停 <Text className="gl-mono">{m.limit_up_count}</Text></Text>
                  <Text style={{ color: "var(--warn)" }}>炸板 <Text className="gl-mono">{m.failed_limit_count}</Text></Text>
                  <Text>封板 <Text className="gl-mono">{(m.seal_rate * 100).toFixed(1)}%</Text></Text>
                  <Text>炸板率 <Text className="gl-mono">{(m.break_rate * 100).toFixed(1)}%</Text></Text>
                </View>
              </View>
            ))}
          </View>
        )}
      </View>
    </PageShell>
  )
}
