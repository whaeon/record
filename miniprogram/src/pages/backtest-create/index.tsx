import { Button, Input, ScrollView, Text, View } from "@tarojs/components"
import Taro, { useLoad } from "@tarojs/taro"
import { useCallback, useState } from "react"
import { DateSheetPicker, type DateOption } from "../../components/DateSheetPicker"
import { PageShell } from "../../components/PageShell"
import { ErrorPanel, LoadingPanel } from "../../components/StatePanel"
import { createBacktest } from "../../services/backtests"
import { getAvailableDates } from "../../services/dates"
import { listStrategies } from "../../services/strategies"
import type { BacktestConfig, Strategy } from "../../types/api"
import { requireLoginOrRedirect } from "../../utils/authGuard"
import { membershipLimitError, type MembershipLimitInfo } from "../../utils/membership"
import { ApiError, getErrorMessage, showErrorToast } from "../../utils/request"

interface StrategyChip {
  key: string
  label: string
  active: boolean
}

const EXECUTIONS = [
  { key: "auto", label: "自动（有分钟用分钟）" },
  { key: "daily", label: "日线" },
  { key: "minute", label: "分钟" },
]



function backtestError(err: unknown, fallback: string): string {
  if (err instanceof ApiError) {
    if (err.status === 409) return "当前已有回测正在运行，请等待完成或取消后再创建"
    if (err.status === 404) return "策略不存在或已删除"
    if (err.status === 400) return err.message || "回测参数不合法"
    if (err.status === 503) return "数据源或解析服务暂时不可用，请稍后重试"
  }
  return getErrorMessage(err, fallback)
}

export default function BacktestCreatePage() {
  const [authorized, setAuthorized] = useState(true)
  const [strategies, setStrategies] = useState<StrategyChip[]>([])
  const [dateOptions, setDateOptions] = useState<DateOption[]>([])
  const [dateRange, setDateRange] = useState({ earliest: "", latest: "", total: 0 })
  const [strategyKey, setStrategyKey] = useState("")
  const [fromDate, setFromDate] = useState("")
  const [toDate, setToDate] = useState("")
  const [capital, setCapital] = useState("1000000")
  const [execution, setExecution] = useState<"daily" | "auto" | "minute">("auto")
  const [loading, setLoading] = useState(false)
  const [loaded, setLoaded] = useState(false)
  const [error, setError] = useState("")
  const [creating, setCreating] = useState(false)
  const [formError, setFormError] = useState("")
  const [formLimit, setFormLimit] = useState<MembershipLimitInfo | null>(null)

  const init = useCallback(async () => {
    setLoading(true)
    setError("")
    try {
      const [list, availability] = await Promise.all([
        listStrategies(),
        getAvailableDates(250).catch(() => null),
      ])
      const chips: StrategyChip[] = list.map((s: Strategy) => ({
        key: String(s.id),
        label: s.is_active ? s.name : `${s.name}（停用）`,
        active: !!s.is_active,
      }))
      const preferred = chips.find((s) => s.active) || chips[0]
      setStrategies(chips)
      setStrategyKey((current) => (chips.some((s) => s.key === current) ? current : preferred ? preferred.key : ""))
      const options: DateOption[] = availability
        ? availability.dates.map((d) => ({
            date: d.date,
            hint: `当日行情 ${d.bars} 只`,
            warn: availability.reference_rows > 0 && d.bars < availability.reference_rows * 0.9,
          }))
        : []
      setDateOptions(options)
      if (availability) {
        setDateRange({ earliest: availability.earliest, latest: availability.latest, total: availability.total })
      }
      if (options.length > 0) {
        const latest = options[0].date
        const recent = options.slice(0, 21)
        const preferred = [...recent].reverse().find((o) => !o.warn) || recent[recent.length - 1] || options[0]
        setToDate((current) => (current && options.some((o) => o.date === current) ? current : latest))
        setFromDate((current) => (current && options.some((o) => o.date === current) ? current : preferred.date))
      }
      setLoaded(true)
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        setError(backtestError(err, "加载策略失败"))
      }
    } finally {
      setLoading(false)
    }
  }, [])

  useLoad(() => {
    if (!requireLoginOrRedirect("/pages/backtest-create/index")) {
      setAuthorized(false)
      return
    }
    void init()
  })

  if (!authorized) return null

  const onCreate = async () => {
    const strategyId = Number(strategyKey)
    const capitalValue = Number(capital)
    if (!strategyId) {
      setFormError("请选择回测策略")
      return
    }
    if (!fromDate || !toDate || !dateOptions.some((o) => o.date === fromDate) || !dateOptions.some((o) => o.date === toDate)) {
      setFormError("请选择有历史数据的交易日")
      return
    }
    if (fromDate > toDate) {
      setFormError("回测开始日期不能晚于结束日期")
      return
    }
    if (!Number.isFinite(capitalValue) || capitalValue <= 0) {
      setFormError("初始资金必须大于 0")
      return
    }
    const config: BacktestConfig = {
      version: 2,
      execution: { level: execution },
      size: { initial_capital: capitalValue },
    }
    setCreating(true)
    setFormError("")
    setFormLimit(null)
    try {
      const run = await createBacktest({ strategy_id: strategyId, from: fromDate, to: toDate, config })
      showErrorToast("回测已创建并开始执行")
      Taro.redirectTo({ url: `/pages/backtest-detail/index?id=${run.id}` })
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        const limit = membershipLimitError(err)
        if (limit) {
          setFormError(limit.message)
          setFormLimit(limit)
        } else {
          setFormError(backtestError(err, "创建回测失败"))
        }
      }
    } finally {
      setCreating(false)
    }
  }

  return (
    <PageShell fab={false}>
      {loading && !loaded ? <LoadingPanel title="正在读取策略" /> : null}
      {!loading && error && !loaded ? <ErrorPanel title="策略加载失败" desc={error} onRetry={() => void init()} /> : null}
      {loaded && strategies.length === 0 ? (
        <View className="gl-card"><View className="gl-state">
          <View className="gl-state-title">还没有交易策略</View>
          <View className="gl-state-desc">请先在「策略」中创建策略，再回来新建回测。</View>
        </View></View>
      ) : null}
      {loaded && strategies.length > 0 && dateOptions.length === 0 ? (
        <View className="gl-card"><View className="gl-state">
          <View className="gl-state-title">暂无历史行情数据</View>
          <View className="gl-state-desc">需要先采集历史日线数据后才能按日期创建回测，请稍后再试。</View>
        </View></View>
      ) : null}
      {loaded && strategies.length > 0 && dateOptions.length > 0 ? (
        <>
          <View className="gl-card">
            <View className="gl-section-head"><Text className="gl-section-title">选择策略</Text><Text className="gl-section-note">单选</Text></View>
            <ScrollView scrollX className="gl-chip-scroll">
              <View className="gl-chip-row">
                {strategies.map((item) => (
                  <View key={item.key} className={`gl-chip ${strategyKey === item.key ? "active" : ""}`} onClick={() => setStrategyKey(item.key)}>
                    {item.label}
                  </View>
                ))}
              </View>
            </ScrollView>
          </View>

          <View className="gl-card">
            <View className="gl-section-head"><Text className="gl-section-title">日期区间</Text><Text className="gl-section-note">T / T+1 / T+2</Text></View>
            <View className="gl-recover-dates">
              <View>
                <Text className="gl-label">开始日期</Text>
                <DateSheetPicker
                  value={fromDate}
                  options={dateOptions}
                  onChange={setFromDate}
                  placeholder="选择交易日"
                  title="回测开始日期"
                  emptyText="暂无可用历史交易日数据"
                />
              </View>
              <View>
                <Text className="gl-label">结束日期</Text>
                <DateSheetPicker
                  value={toDate}
                  options={dateOptions}
                  onChange={setToDate}
                  placeholder="选择交易日"
                  title="回测结束日期"
                  emptyText="暂无可用历史交易日数据"
                />
              </View>
            </View>
            <View className="gl-foot-note">
              可用历史行情：{dateRange.earliest || "—"} 至 {dateRange.latest || "—"} · 共 {dateRange.total} 个交易日。回测需要区间内 T/T+1/T+2 交易日均有日线数据。
            </View>
            {([fromDate, toDate].some((d) => dateOptions.find((o) => o.date === d)?.warn)) ? (
              <View className="gl-foot-note" style={{ color: "var(--warn)" }}>所选日期行情覆盖较少，回测结果可能不准确。</View>
            ) : null}
          </View>

          <View className="gl-card">
            <View className="gl-section-head"><Text className="gl-section-title">资金与撮合</Text></View>
            <View className="gl-field">
              <Text className="gl-label">初始资金（元）</Text>
              <Input className="gl-input gl-mono" type="digit" value={capital} onInput={(e) => setCapital(e.detail.value)} />
            </View>
            <View className="gl-field">
              <Text className="gl-label">撮合级别</Text>
              <View className="gl-exec-chips">
                {EXECUTIONS.map((item) => (
                  <View key={item.key} className={`gl-chip ${execution === item.key ? "active" : ""}`} onClick={() => setExecution(item.key as "daily" | "auto" | "minute")}>
                    {item.label}
                  </View>
                ))}
              </View>
            </View>
            <View className="gl-foot-note">其余仓位、费用和交易规则使用系统默认交易剧本；创建后可在详情页查看完整运行配置。</View>
          </View>

          {formError ? <View className="gl-field-error">{formError}</View> : null}
          {formLimit ? (
            <View className="gl-limit-cta" onClick={() => Taro.navigateTo({ url: "/pages/membership/index" })}>
              查看会员权益与额度 →
            </View>
          ) : null}
          <View className="gl-mt-24">
            <Button className="gl-btn" loading={creating} disabled={creating} onClick={onCreate}>开始回测</Button>
          </View>
        </>
      ) : null}
    </PageShell>
  )
}
