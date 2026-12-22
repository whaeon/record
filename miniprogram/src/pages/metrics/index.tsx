import { Button, Input, ScrollView, Text, View } from "@tarojs/components"
import Taro, { useDidShow, usePullDownRefresh } from "@tarojs/taro"
import { useCallback, useState } from "react"
import { DateSheetPicker, type DateOption } from "../../components/DateSheetPicker"
import { LineChart } from "../../components/LineChart"
import { PageShell } from "../../components/PageShell"
import { ErrorPanel, LoadingPanel } from "../../components/StatePanel"
import { createMetric, existingMetricFromConflict, listMetricDates, listMetrics, updateMetric, type MetricInput } from "../../services/metrics"
import { getAvailableDates } from "../../services/dates"
import { listStrategies } from "../../services/strategies"
import type { Strategy, StrategyMetric } from "../../types/api"
import { requireLoginOrRedirect } from "../../utils/authGuard"
import { ApiError, getErrorMessage, showErrorToast } from "../../utils/request"

interface MetricRow {
  id: number
  date: string
  strategy_id: number
  strategy_name: string
  total_picks: number
  limit_up_count: number
  failed_limit_count: number
  source: string
  sealRateText: string
  breakRateText: string
  sourceLabel: string
}

interface StrategyChip {
  key: string
  label: string
}

function mapRow(m: StrategyMetric): MetricRow {
  return {
    id: m.id,
    date: m.date,
    strategy_id: m.strategy_id || 0,
    strategy_name: m.strategy_name,
    total_picks: m.total_picks,
    limit_up_count: m.limit_up_count,
    failed_limit_count: m.failed_limit_count,
    source: m.source || "auto",
    sealRateText: `${(m.seal_rate * 100).toFixed(1)}%`,
    breakRateText: `${(m.break_rate * 100).toFixed(1)}%`,
    sourceLabel: m.source === "manual" ? "手动" : "自动",
  }
}

function metricError(err: unknown, fallback: string): string {
  if (err instanceof ApiError) {
    if (err.code === "parser_unavailable") return "解析服务不可用，请稍后重试"
    if (err.status === 409) return "该日期该策略已有指标"
    if (err.status === 400) return "指标参数不合法，请检查日期与数字"
  }
  return getErrorMessage(err, fallback)
}

export default function MetricsPage() {
  const [strategyChips, setStrategyChips] = useState<StrategyChip[]>([])
  const [strategyKey, setStrategyKey] = useState("all")
  const [metricDateOptions, setMetricDateOptions] = useState<DateOption[]>([])
  const [marketDateOptions, setMarketDateOptions] = useState<DateOption[]>([])
  const [source, setSource] = useState<"auto" | "manual">("auto")
  const [fromDate, setFromDate] = useState("")
  const [toDate, setToDate] = useState("")
  const [rows, setRows] = useState<MetricRow[]>([])
  const [chartValues, setChartValues] = useState<number[]>([])
  const [chartLabels, setChartLabels] = useState<string[]>([])
  const [loading, setLoading] = useState(false)
  const [loaded, setLoaded] = useState(false)
  const [error, setError] = useState("")

  const [entryOpen, setEntryOpen] = useState(false)
  const [entryEditingId, setEntryEditingId] = useState(0)
  const [entryDate, setEntryDate] = useState("")
  const [entryStrategyKey, setEntryStrategyKey] = useState("")
  const [entryTotal, setEntryTotal] = useState("0")
  const [entryLimitUp, setEntryLimitUp] = useState("0")
  const [entryFailed, setEntryFailed] = useState("0")
  const [entryError, setEntryError] = useState("")
  const [entrySaving, setEntrySaving] = useState(false)

  const caption = (chips: StrategyChip[], key: string): string => {
    const chip = chips.find((c) => c.key === key)
    return chip ? `${chip.label} · 命中票数` : "命中票数"
  }

  const loadData = useCallback(async (opts: {
    source: "auto" | "manual"
    strategyKey: string
    fromDate: string
    toDate: string
    chips: StrategyChip[]
  }) => {
    setLoading(true)
    setError("")
    try {
      const strategyId = opts.strategyKey === "all" ? "all" : Number(opts.strategyKey)
      const list = await listMetrics({
        from: opts.fromDate || undefined,
        to: opts.toDate || undefined,
        strategy_id: strategyId,
        source: opts.source,
      })
      const sorted = list.slice().sort((a, b) => a.date.localeCompare(b.date) || a.id - b.id)
      setRows(sorted.slice().reverse().map(mapRow))
      setChartValues(sorted.map((m) => m.total_picks))
      setChartLabels(sorted.map((m) => m.date))
      setLoaded(true)
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        setError(metricError(err, "加载指标失败"))
      }
    } finally {
      setLoading(false)
      Taro.stopPullDownRefresh()
    }
  }, [])

  const init = useCallback(async () => {
    setLoading(true)
    setError("")
    try {
      const [strategies, dates, availability] = await Promise.all([
        listStrategies(),
        listMetricDates(),
        getAvailableDates(250).catch(() => null),
      ])
      const chips: StrategyChip[] = [{ key: "all", label: "全部策略" }].concat(
        strategies.map((s: Strategy) => ({ key: String(s.id), label: s.name })),
      )
      const metricOptions: DateOption[] = dates.slice().sort().reverse().map((d) => ({ date: d }))
      const marketOptions: DateOption[] = availability
        ? availability.dates.map((d) => ({
            date: d.date,
            hint: `当日行情 ${d.bars} 只`,
            warn: availability.reference_rows > 0 && d.bars < availability.reference_rows * 0.9,
          }))
        : []
      setMetricDateOptions(metricOptions)
      setMarketDateOptions(marketOptions)
      let nextFrom = fromDate
      let nextTo = toDate
      if (dates.length > 0) {
        const sorted = dates.slice().sort()
        nextFrom = nextFrom || sorted[Math.max(0, sorted.length - 45)]
        nextTo = nextTo || sorted[sorted.length - 1]
      }
      setStrategyChips(chips)
      setFromDate(nextFrom)
      setToDate(nextTo)
      const currentKey = chips.some((c) => c.key === strategyKey) ? strategyKey : "all"
      setStrategyKey(currentKey)
      await loadData({ source, strategyKey: currentKey, fromDate: nextFrom, toDate: nextTo, chips })
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        setError(metricError(err, "加载指标失败"))
      }
      setLoading(false)
    }
  }, [fromDate, toDate, strategyKey, source, loadData])

  useDidShow(() => {
    if (!requireLoginOrRedirect("/pages/metrics/index")) return
    void init()
  })

  usePullDownRefresh(() => {
    void loadData({ source, strategyKey, fromDate, toDate, chips: strategyChips })
  })

  const reloadWith = (next: { source?: "auto" | "manual"; strategyKey?: string; fromDate?: string; toDate?: string }) => {
    const nextSource = next.source ?? source
    const nextKey = next.strategyKey ?? strategyKey
    const nextFrom = next.fromDate ?? fromDate
    const nextTo = next.toDate ?? toDate
    if (next.source !== undefined) setSource(nextSource)
    if (next.strategyKey !== undefined) setStrategyKey(nextKey)
    if (next.fromDate !== undefined) setFromDate(nextFrom)
    if (next.toDate !== undefined) setToDate(nextTo)
    void loadData({ source: nextSource, strategyKey: nextKey, fromDate: nextFrom, toDate: nextTo, chips: strategyChips })
  }

  const openEntry = () => {
    const candidates = strategyChips.filter((c) => c.key !== "all")
    const defaultStrategy = candidates.some((c) => c.key === strategyKey)
      ? strategyKey
      : candidates.length > 0
        ? candidates[0].key
        : ""
    setEntryOpen(true)
    setEntryEditingId(0)
    setEntryDate(toDate || marketDateOptions[0]?.date || "")
    setEntryStrategyKey(defaultStrategy)
    setEntryTotal("0")
    setEntryLimitUp("0")
    setEntryFailed("0")
    setEntryError("")
  }

  const openEditRow = (row: MetricRow) => {
    if (row.strategy_id <= 0) {
      showErrorToast("汇总行不能直接修正，请先筛选到具体策略")
      return
    }
    setEntryOpen(true)
    setEntryEditingId(row.id)
    setEntryDate(row.date)
    setEntryStrategyKey(String(row.strategy_id))
    setEntryTotal(String(row.total_picks))
    setEntryLimitUp(String(row.limit_up_count))
    setEntryFailed(String(row.failed_limit_count))
    setEntryError("")
  }

  const onEntrySave = async () => {
    const strategyId = Number(entryStrategyKey)
    const total = Number(entryTotal)
    const limitUp = Number(entryLimitUp)
    const failed = Number(entryFailed)
    if (!entryDate) {
      setEntryError("请选择指标日期")
      return
    }
    if (!strategyId) {
      setEntryError("请选择具体策略")
      return
    }
    if (![total, limitUp, failed].every((n) => Number.isInteger(n) && n >= 0)) {
      setEntryError("命中、涨停、炸板必须是非负整数")
      return
    }
    const input: MetricInput = {
      date: entryDate,
      strategy_id: strategyId,
      total_picks: total,
      limit_up_count: limitUp,
      failed_limit_count: failed,
    }
    setEntrySaving(true)
    setEntryError("")
    try {
      if (entryEditingId > 0) {
        await updateMetric(entryEditingId, input)
        showErrorToast("指标已修正")
      } else {
        try {
          await createMetric(input)
          showErrorToast("指标已录入")
        } catch (err) {
          const existing = existingMetricFromConflict(err)
          if (!existing) throw err
          const confirmed = await new Promise<boolean>((resolve) => {
            Taro.showModal({
              title: "已有指标",
              content: "该日期该策略已有指标，是否覆盖为当前手动值？",
              confirmText: "覆盖",
              success: (res) => resolve(!!res.confirm),
              fail: () => resolve(false),
            })
          })
          if (!confirmed) {
            setEntrySaving(false)
            return
          }
          await updateMetric(existing.id, input)
          showErrorToast("指标已覆盖修正")
        }
      }
      setEntryOpen(false)
      await loadData({ source, strategyKey, fromDate, toDate, chips: strategyChips })
    } catch (err) {
      setEntryError(metricError(err, "保存指标失败"))
    } finally {
      setEntrySaving(false)
    }
  }

  const switchMode = (mode: "metrics" | "tracking") => {
    if (mode === "tracking") {
      Taro.redirectTo({ url: "/pages/tracking/index" })
    }
  }

  return (
    <PageShell dock current="strategy" fab>
      <View className="gl-page-tools">
        <Button className="gl-btn secondary small" onClick={() => Taro.navigateTo({ url: "/pages/strategy-manage/index" })}>策略管理</Button>
      </View>
      <View className="gl-tab-switch">
        <View className="gl-tab-switch-item active" onClick={() => switchMode("metrics")}>策略指标</View>
        <View className="gl-tab-switch-item" onClick={() => switchMode("tracking")}>策略追踪</View>
      </View>

      <View className="gl-card tight">
        <View className="gl-filter-row">
          <Text className="gl-filter-label">指标来源</Text>
          <View className="gl-segment">
            <View className={`gl-segment-item ${source === "auto" ? "active" : ""}`} onClick={() => reloadWith({ source: "auto" })}>自动</View>
            <View className={`gl-segment-item ${source === "manual" ? "active" : ""}`} onClick={() => reloadWith({ source: "manual" })}>手动</View>
          </View>
        </View>
        <View className="gl-filter-row">
          <Text className="gl-filter-label">交易策略</Text>
          <ScrollView scrollX className="gl-filter-main gl-chip-scroll">
            <View className="gl-chip-row">
              {strategyChips.map((chip) => (
                <View key={chip.key} className={`gl-chip ${strategyKey === chip.key ? "active" : ""}`} onClick={() => reloadWith({ strategyKey: chip.key })}>
                  {chip.label}
                </View>
              ))}
            </View>
          </ScrollView>
        </View>
        <View className="gl-date-grid">
          <View>
            <Text className="gl-label">开始日期</Text>
            <DateSheetPicker
              value={fromDate}
              options={metricDateOptions}
              onChange={(value) => reloadWith({ fromDate: value })}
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
              options={metricDateOptions}
              onChange={(value) => reloadWith({ toDate: value })}
              placeholder="不限"
              title="指标结束日期"
              allowClear
              clearLabel="不限日期"
              emptyText="暂无指标日期数据"
            />
          </View>
        </View>
        <View className="gl-filter-actions">
          <Button className="gl-btn secondary small" onClick={openEntry}>＋ 录入 / 修正</Button>
        </View>
      </View>

      {entryOpen ? (
        <View className="gl-card gl-entry-panel">
          <View className="gl-section-head">
            <Text className="gl-section-title">{entryEditingId > 0 ? "修正指标" : "手动录入指标"}</Text>
            <Text className="gl-section-note">{entryEditingId > 0 ? `记录 #${entryEditingId}` : "新增"}</Text>
          </View>
          <View className="gl-field">
            <Text className="gl-label">指标日期</Text>
            <DateSheetPicker
              value={entryDate}
              options={marketDateOptions}
              onChange={setEntryDate}
              placeholder="选择有历史数据的交易日"
              title="选择指标日期"
              emptyText="暂无可用历史交易日数据"
            />
          </View>
          <View className="gl-field">
            <Text className="gl-label">交易策略</Text>
            <ScrollView scrollX className="gl-chip-scroll">
              <View className="gl-chip-row">
                {strategyChips.filter((c) => c.key !== "all").map((chip) => (
                  <View key={chip.key} className={`gl-chip ${entryStrategyKey === chip.key ? "active" : ""}`} onClick={() => setEntryStrategyKey(chip.key)}>
                    {chip.label}
                  </View>
                ))}
              </View>
            </ScrollView>
          </View>
          <View className="gl-entry-grid">
            <View><Text className="gl-label">命中数</Text><Input className="gl-input gl-mono" type="number" value={entryTotal} onInput={(e) => setEntryTotal(e.detail.value)} /></View>
            <View><Text className="gl-label">涨停数</Text><Input className="gl-input gl-mono" type="number" value={entryLimitUp} onInput={(e) => setEntryLimitUp(e.detail.value)} /></View>
            <View><Text className="gl-label">炸板数</Text><Input className="gl-input gl-mono" type="number" value={entryFailed} onInput={(e) => setEntryFailed(e.detail.value)} /></View>
          </View>
          {entryError ? <View className="gl-field-error">{entryError}</View> : null}
          <View className="gl-form-actions">
            <Button className="gl-btn secondary" onClick={() => { setEntryOpen(false); setEntryError("") }} disabled={entrySaving}>取消</Button>
            <Button className="gl-btn" loading={entrySaving} disabled={entrySaving} onClick={onEntrySave}>保存指标</Button>
          </View>
        </View>
      ) : null}

      {loading && !loaded ? <LoadingPanel title="正在加载策略指标" desc="读取策略列表与指标记录" /> : null}
      {!loading && error && !loaded ? <ErrorPanel title="指标加载失败" desc={error} onRetry={() => void init()} /> : null}

      {loaded ? (
        <>
          {error ? <View className="gl-field-error">{error}</View> : null}
          <View className="gl-card">
            <View className="gl-section-head">
              <Text className="gl-section-title">命中趋势</Text>
              <Text className="gl-section-note">{caption(strategyChips, strategyKey)}</Text>
            </View>
            <LineChart values={chartValues} labels={chartLabels} emptyText="所选范围内暂无指标数据" />
            <View className="gl-chart-legend">纵轴：每日命中票数 · 横轴：指标日期</View>
          </View>

          <View className="gl-card">
            <View className="gl-section-head">
              <Text className="gl-section-title">指标明细</Text>
              <Text className="gl-section-note">共 {rows.length} 条</Text>
            </View>
            {rows.length === 0 ? (
              <View className="gl-state compact">
                <View className="gl-state-title">该范围内暂无指标</View>
                <View className="gl-state-desc">调整策略、来源或日期范围，或手动录入一条指标。</View>
              </View>
            ) : (
              <View className="gl-rows">
                {rows.map((item) => (
                  <View className="gl-metric-row" key={`${item.id}-${item.date}`} onClick={() => openEditRow(item)}>
                    <View className="gl-metric-row-main">
                      <Text className="gl-metric-row-date">{item.date}</Text>
                      <View className="gl-metric-row-name">{item.strategy_name}</View>
                      <View className="gl-metric-row-meta">{item.sourceLabel}{item.strategy_id > 0 ? " · 点击修正" : " · 汇总行"}</View>
                    </View>
                    <View className="gl-metric-row-side">
                      <View className="gl-metric-row-primary">命中 {item.total_picks}</View>
                      <View className="gl-metric-row-stats">涨停 {item.limit_up_count} · 炸板 {item.failed_limit_count}</View>
                      <View className="gl-metric-row-rates">封板 {item.sealRateText} · 炸板率 {item.breakRateText}</View>
                    </View>
                  </View>
                ))}
              </View>
            )}
          </View>
        </>
      ) : null}
    </PageShell>
  )
}
