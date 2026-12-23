import { Button, Text, View } from "@tarojs/components"
import Taro, { useLoad } from "@tarojs/taro"
import { useCallback, useEffect, useState } from "react"
import { LineChart } from "../../components/LineChart"
import { PageShell } from "../../components/PageShell"
import { ErrorPanel, LoadingPanel } from "../../components/StatePanel"
import { cancelBacktest, deleteBacktest, getBacktest, getBacktestDaily, getBacktestOrders, starBacktest } from "../../services/backtests"
import { getIRSchema } from "../../services/ir"
import type { BacktestConfig, BacktestDaily, BacktestOrder, BacktestRun, IRSchema, TradeActionRule } from "../../types/api"
import { describeBacktestConfig, describeOrderReason } from "../../utils/backtest"
import { requireLoginOrRedirect } from "../../utils/authGuard"
import { formatDateTime } from "../../utils/format"
import { ApiError, getErrorMessage, showErrorToast } from "../../utils/request"

interface RunView {
  status: string
  statusClass: string
  statusLabel: string
  strategy_name: string
  rangeText: string
  createdText: string
  finishedText: string
  progressDone: number
  progressTotal: number
  currentStep: string
  progressPercent: number
  error: string
  starred: boolean
}

interface SummaryView {
  initialCapital: number
  finalEquity: number
  returnText: string
  returnClass: string
  annualText: string
  annualClass: string
  drawdownText: string
  winRateText: string
  tradeCountText: string
  winCount: number
  lossCount: number
  profitFactorText: string
  avgReturnText: string
  medianReturnText: string
  avgHoldingText: string
  signalCount: number
  buyCount: number
  sellCount: number
}

interface OrderView {
  id: number
  date: string
  minute: string
  codeName: string
  sideLabel: string
  sideClass: string
  priceText: string
  shares: string
  amountText: string
  feeText: string
  turnoverText: string
  pnlText: string
  pnlClass: string
  pnlRateText: string
  pnlRateClass: string
  reason: string
}

const EMPTY_RUN: RunView = {
  status: "", statusClass: "neutral", statusLabel: "—", strategy_name: "", rangeText: "",
  createdText: "", finishedText: "", progressDone: 0, progressTotal: 0, currentStep: "",
  progressPercent: 0, error: "", starred: false,
}

const EMPTY_SUMMARY: SummaryView = {
  initialCapital: 0, finalEquity: 0,
  returnText: "—", returnClass: "gl-muted", annualText: "—", annualClass: "gl-muted", drawdownText: "—",
  winRateText: "—", tradeCountText: "—", winCount: 0, lossCount: 0, profitFactorText: "—",
  avgReturnText: "—", medianReturnText: "—",
  avgHoldingText: "—", signalCount: 0, buyCount: 0, sellCount: 0,
}

function statusMeta(status: BacktestRun["status"]): { label: string; badge: string } {
  switch (status) {
    case "pending": return { label: "排队中", badge: "neutral" }
    case "running": return { label: "运行中", badge: "info" }
    case "success": return { label: "已完成", badge: "success" }
    case "failed": return { label: "失败", badge: "error" }
    case "cancelled": return { label: "已取消", badge: "warning" }
    default: return { label: status, badge: "neutral" }
  }
}

function percent(ratio: number): string {
  const value = ratio * 100
  return `${value >= 0 ? "+" : ""}${value.toFixed(2)}%`
}

function tone(ratio: number): string {
  return ratio > 0 ? "gl-up" : ratio < 0 ? "gl-down" : "gl-muted"
}

function sideMeta(side: BacktestOrder["side"]): { label: string; badge: string } {
  switch (side) {
    case "buy": return { label: "建仓", badge: "rise" }
    case "add": return { label: "加仓", badge: "info" }
    case "sell": return { label: "卖出", badge: "warning" }
    case "reduce": return { label: "减仓", badge: "warning" }
    case "clear": return { label: "清仓", badge: "neutral" }
    case "skip": return { label: "跳过", badge: "neutral" }
    default: return { label: side, badge: "neutral" }
  }
}

function mapOrder(o: BacktestOrder): OrderView {
  const side = sideMeta(o.side)
  const rate = typeof o.pnl_rate === "number" ? o.pnl_rate : null
  return {
    id: o.id,
    date: o.date,
    minute: o.minute || "",
    codeName: `${o.code} ${o.name}`.trim(),
    sideLabel: side.label,
    sideClass: side.badge,
    priceText: o.price.toFixed(2),
    shares: String(o.shares),
    amountText: o.amount.toFixed(0),
    feeText: o.fee.toFixed(2),
    turnoverText: typeof o.free_float_turnover === "number" ? `${o.free_float_turnover.toFixed(2)}%` : "—",
    pnlText: o.pnl === 0 ? "—" : `${o.pnl >= 0 ? "+" : ""}${o.pnl.toFixed(2)}`,
    pnlClass: o.pnl > 0 ? "gl-up" : o.pnl < 0 ? "gl-down" : "gl-muted",
    pnlRateText: rate === null ? "—" : `${rate >= 0 ? "+" : ""}${rate.toFixed(2)}%`,
    pnlRateClass: rate !== null && rate > 0 ? "gl-up" : rate !== null && rate < 0 ? "gl-down" : "gl-muted",
    reason: o.reason || "—",
  }
}

function mapSummary(run: BacktestRun): SummaryView {
  const s = run.summary
  if (!s) return EMPTY_SUMMARY
  const ret = s.total_return || 0
  const ann = s.annualized_return || 0
  return {
    initialCapital: s.initial_capital || 0,
    finalEquity: s.final_equity || 0,
    returnText: percent(ret),
    returnClass: tone(ret),
    annualText: percent(ann),
    annualClass: tone(ann),
    drawdownText: `${(s.max_drawdown * 100).toFixed(2)}%`,
    winRateText: `${s.win_rate.toFixed(1)}%`,
    tradeCountText: String(s.trade_count),
    winCount: s.win_count,
    lossCount: s.loss_count,
    profitFactorText: Number.isFinite(s.profit_factor) ? s.profit_factor.toFixed(2) : "—",
    avgReturnText: `${(s.avg_return || 0) >= 0 ? "+" : ""}${((s.avg_return || 0) * 100).toFixed(2)}%`,
    medianReturnText: `${(s.median_return || 0) >= 0 ? "+" : ""}${((s.median_return || 0) * 100).toFixed(2)}%`,
    avgHoldingText: `${s.avg_holding_days.toFixed(1)} 天`,
    signalCount: s.signal_count,
    buyCount: s.buy_count,
    sellCount: s.sell_count,
  }
}

export default function BacktestDetailPage() {
  const [runId, setRunId] = useState(0)
  const [authorized, setAuthorized] = useState(true)
  const [loading, setLoading] = useState(false)
  const [loaded, setLoaded] = useState(false)
  const [error, setError] = useState("")
  const [run, setRun] = useState<RunView>(EMPTY_RUN)
  const [hasSummary, setHasSummary] = useState(false)
  const [summary, setSummary] = useState<SummaryView>(EMPTY_SUMMARY)
  const [warnings, setWarnings] = useState<string[]>([])
  const [skippedRows, setSkippedRows] = useState<Array<{ key: string; count: number }>>([])
  const [runConfig, setRunConfig] = useState<BacktestConfig | null>(null)
  const [runRules, setRunRules] = useState<TradeActionRule[]>([])
  const [schema, setSchema] = useState<IRSchema | null>(null)
  const [chartMode, setChartMode] = useState<"return" | "equity">("return")
  const [equityValues, setEquityValues] = useState<number[]>([])
  const [equityLabels, setEquityLabels] = useState<string[]>([])
  const [orders, setOrders] = useState<OrderView[]>([])
  const [actionBusy, setActionBusy] = useState(false)

  const load = useCallback(async (id: number, showLoading = true) => {
    if (!id) return
    if (showLoading) {
      setLoading(true)
      setError("")
    }
    try {
      const data = await getBacktest(id)
      const [daily, orderList] = await Promise.all([
        getBacktestDaily(id).catch(() => [] as BacktestDaily[]),
        getBacktestOrders(id).catch(() => [] as BacktestOrder[]),
      ])
      const meta = statusMeta(data.status)
      const total = data.progress_total || 0
      const done = data.progress_done || 0
      setRun({
        status: data.status,
        statusClass: meta.badge,
        statusLabel: meta.label,
        strategy_name: data.strategy_name || `策略 #${data.strategy_id}`,
        rangeText: `${data.from} → ${data.to}`,
        createdText: formatDateTime(data.created_at) || "—",
        finishedText: data.finished_at ? formatDateTime(data.finished_at) : "",
        progressDone: done,
        progressTotal: total,
        currentStep: data.current_step || "",
        progressPercent: total > 0 ? Math.min(100, Math.round((done / total) * 100)) : 0,
        error: data.error || "",
        starred: !!data.starred,
      })
      const skipped = (data.summary && data.summary.skipped) || {}
      setSkippedRows(
        Object.keys(skipped)
          .filter((key) => Number(skipped[key]) > 0)
          .map((key) => ({ key, count: Number(skipped[key]) })),
      )
      setHasSummary(data.status === "success" || data.status === "cancelled")
      setSummary(mapSummary(data))
      setWarnings((data.summary && data.summary.warnings) || [])
      setRunConfig(data.config || null)
      setRunRules(((data.config && data.config.rules) || []) as TradeActionRule[])
      setEquityValues(daily.map((d) => d.equity))
      setEquityLabels(daily.map((d) => d.date))
      setOrders(orderList.map(mapOrder))
      setLoaded(true)
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        setError(getErrorMessage(err, "加载回测详情失败"))
      }
    } finally {
      if (showLoading) setLoading(false)
    }
  }, [])

  useLoad((options: Record<string, string | undefined>) => {
    const id = Number(options.id)
    if (!id) {
      setError("无效的回测编号")
      return
    }
    if (!requireLoginOrRedirect(`/pages/backtest-detail/index?id=${id}`)) {
      setAuthorized(false)
      return
    }
    setRunId(id)
    getIRSchema().then(setSchema).catch(() => undefined)
    void load(id)
  })

  useEffect(() => {
    if (!runId) return
    if (run.status !== "pending" && run.status !== "running") return
    const timer = setTimeout(() => {
      void load(runId, false)
    }, 2500)
    return () => clearTimeout(timer)
  }, [runId, run.status, load])

  if (!authorized) return null

  const onCancelRun = () => {
    if (!runId || actionBusy) return
    Taro.showModal({
      title: "取消回测",
      content: "确认取消当前运行中的回测？已完成的逐日结果与成交记录会保留。",
      confirmText: "取消回测",
      confirmColor: "#dc2626",
      success: (res) => {
        if (!res.confirm) return
        setActionBusy(true)
        cancelBacktest(runId)
          .then(async () => {
            showErrorToast("已请求取消回测")
            await load(runId, false)
          })
          .catch((err) => {
            if (!(err instanceof ApiError && err.status === 401)) showErrorToast(getErrorMessage(err, "取消回测失败"))
          })
          .finally(() => setActionBusy(false))
      },
    })
  }

  const onToggleStar = async () => {
    if (!runId || actionBusy) return
    setActionBusy(true)
    try {
      await starBacktest(runId, !run.starred)
      showErrorToast(run.starred ? "已取消收藏" : "已收藏")
      await load(runId, false)
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) showErrorToast(getErrorMessage(err, "更新收藏状态失败"))
    } finally {
      setActionBusy(false)
    }
  }

  const onDeleteRun = () => {
    if (!runId) return
    Taro.showModal({
      title: "删除回测记录",
      content: "将删除该运行记录及其成交与逐日数据，删除后不可恢复。确认删除？",
      confirmText: "删除",
      confirmColor: "#dc2626",
      success: (res) => {
        if (!res.confirm) return
        deleteBacktest(runId)
          .then(() => {
            showErrorToast("回测记录已删除")
            Taro.navigateBack({ fail: () => Taro.reLaunch({ url: "/pages/backtests/index?mode=records" }) })
          })
          .catch((err) => {
            if (!(err instanceof ApiError && err.status === 401)) showErrorToast(getErrorMessage(err, "删除回测失败"))
          })
      },
    })
  }

  const initialCapital = summary.initialCapital || Number(((runConfig?.size || {}) as Record<string, unknown>).initial_capital || 0)
  const chartValues = chartMode === "return" && initialCapital > 0
    ? equityValues.map((v) => ((v - initialCapital) / initialCapital) * 100)
    : equityValues
  const configLines = describeBacktestConfig(runConfig || undefined, schema)

  return (
    <PageShell fab>
      {loading && !loaded ? <LoadingPanel title="正在加载回测结果" desc="读取运行信息、权益曲线与成交记录" /> : null}
      {!loading && error && !loaded ? <ErrorPanel title="回测详情加载失败" desc={error} onRetry={() => void load(runId)} /> : null}
      {loaded ? (
        <>
          {error ? <View className="gl-field-error">{error}</View> : null}
          <View className="gl-card">
            <View className="gl-section-head">
              <Text className="gl-section-title">运行状态 · #{runId}</Text>
              <View className="gl-row">
                <Text className={`gl-badge ${run.statusClass}`}>{run.statusLabel}</Text>
                <Button className="gl-btn ghost" onClick={() => void load(runId)}>刷新</Button>
              </View>
            </View>
            <View className="gl-kv"><Text className="gl-kv-key">策略</Text><Text className="gl-kv-value">{run.strategy_name}</Text></View>
            <View className="gl-kv"><Text className="gl-kv-key">区间</Text><Text className="gl-kv-value gl-mono">{run.rangeText}</Text></View>
            <View className="gl-kv"><Text className="gl-kv-key">创建时间</Text><Text className="gl-kv-value gl-mono">{run.createdText}</Text></View>
            {run.finishedText ? <View className="gl-kv"><Text className="gl-kv-key">结束时间</Text><Text className="gl-kv-value gl-mono">{run.finishedText}</Text></View> : null}
            {run.status === "running" || run.status === "pending" ? (
              <View className="gl-mt-16">
                <View className="gl-row gl-between">
                  <Text className="gl-muted">进度 {run.progressDone} / {run.progressTotal}</Text>
                  <Text className="gl-muted gl-mono">{run.currentStep || "等待执行"}</Text>
                </View>
                <View className="gl-progress-rail"><View className="gl-progress-fill" style={{ width: `${run.progressPercent}%` }} /></View>
              </View>
            ) : null}
            {run.error ? <View className="gl-field-error">{run.error}</View> : null}
            {run.starred ? <View className="gl-mt-16"><Text className="gl-badge warning">已收藏</Text></View> : null}
            <View className="gl-run-actions">
              {run.status === "pending" || run.status === "running" ? (
                <Button className="gl-btn secondary small" loading={actionBusy} disabled={actionBusy} onClick={onCancelRun}>取消回测</Button>
              ) : null}
              <Button className="gl-btn secondary small" disabled={actionBusy} onClick={onToggleStar}>{run.starred ? "取消收藏" : "收藏"}</Button>
              <Button className="gl-btn ghost" style={{ color: "var(--danger)" }} onClick={onDeleteRun}>删除记录</Button>
            </View>
          </View>

          <View className="gl-card">
            <View className="gl-section-head">
              <Text className="gl-section-title">结果摘要</Text>
              <Text className="gl-section-note">模拟撮合</Text>
            </View>
            {!hasSummary ? (
              <View className="gl-state compact">
                <View className="gl-state-title">暂无汇总数据</View>
                <View className="gl-state-desc">回测尚未完成或运行失败。</View>
              </View>
            ) : (
              <>
                <View className="gl-grid-2">
                  <View className="gl-stat"><View className="gl-stat-label">总收益率</View><View className={`gl-stat-value ${summary.returnClass}`}>{summary.returnText}</View></View>
                  <View className="gl-stat"><View className="gl-stat-label">年化收益率</View><View className={`gl-stat-value ${summary.annualClass}`}>{summary.annualText}</View></View>
                  <View className="gl-stat"><View className="gl-stat-label">最大回撤</View><View className="gl-stat-value">{summary.drawdownText}</View></View>
                  <View className="gl-stat"><View className="gl-stat-label">胜率</View><View className="gl-stat-value">{summary.winRateText}</View></View>
                  <View className="gl-stat"><View className="gl-stat-label">交易次数</View><View className="gl-stat-value">{summary.tradeCountText}</View><View className="gl-stat-foot">盈利 {summary.winCount} · 亏损 {summary.lossCount}</View></View>
                  <View className="gl-stat"><View className="gl-stat-label">盈亏比</View><View className="gl-stat-value">{summary.profitFactorText}</View></View>
                  <View className="gl-stat"><View className="gl-stat-label">平均持仓</View><View className="gl-stat-value">{summary.avgHoldingText}</View></View>
                  <View className="gl-stat"><View className="gl-stat-label">信号 / 买入 / 卖出</View><View className="gl-stat-value sm">{summary.signalCount} / {summary.buyCount} / {summary.sellCount}</View></View>
                </View>
                <View className="gl-foot-note">
                  初始资金 ¥{summary.initialCapital.toLocaleString("zh-CN")} · 期末权益 ¥{summary.finalEquity.toLocaleString("zh-CN")} · 平均收益 {summary.avgReturnText} · 中位收益 {summary.medianReturnText}
                </View>
                {warnings.length > 0 ? (
                  <View className="gl-warning-list">
                    {warnings.map((w, idx) => <View className="gl-warning-item" key={`warn-${idx}`}>· {w}</View>)}
                  </View>
                ) : null}
              </>
            )}
          </View>

          {skippedRows.length > 0 ? (
            <View className="gl-card">
              <View className="gl-section-head"><Text className="gl-section-title">跳过原因</Text><Text className="gl-section-note">{skippedRows.length} 项</Text></View>
              {skippedRows.map((row) => (
                <View className="gl-kv" key={row.key}><Text className="gl-kv-key">{row.key}</Text><Text className="gl-kv-value gl-mono">{row.count} 次</Text></View>
              ))}
            </View>
          ) : null}

          <View className="gl-card">
            <View className="gl-section-head">
              <Text className="gl-section-title">权益曲线</Text>
              <View className="gl-range-tabs">
                <Text className={`gl-range-tab ${chartMode === "return" ? "active" : ""}`} onClick={() => setChartMode("return")}>收益率</Text>
                <Text className={`gl-range-tab ${chartMode === "equity" ? "active" : ""}`} onClick={() => setChartMode("equity")}>资金</Text>
              </View>
            </View>
            <LineChart values={chartValues} labels={equityLabels} emptyText="暂无逐日权益数据" />
            <View className="gl-chart-legend">
              纵轴：{chartMode === "return" ? "收益率（%）" : "账户权益（元）"} · 横轴：交易日 · {equityLabels.length} 个交易日
            </View>
          </View>

          <View className="gl-card">
            <View className="gl-section-head"><Text className="gl-section-title">本次配置</Text><Text className="gl-section-note">规则 · 仓位 · 费用</Text></View>
            {configLines.length > 0 ? (
              <View className="gl-config-box">
                {configLines.map((line, idx) => (
                  <Text className="gl-config-line" key={`cfg-${idx}`}>{line}</Text>
                ))}
              </View>
            ) : (
              <View className="gl-caption">旧记录未保存完整配置。</View>
            )}
          </View>

          <View className="gl-card">
            <View className="gl-section-head"><Text className="gl-section-title">成交明细</Text><Text className="gl-section-note">{orders.length} 笔</Text></View>
            {orders.length === 0 ? (
              <View className="gl-state compact">
                <View className="gl-state-title">暂无成交记录</View>
                <View className="gl-state-desc">回测尚未成交，或运行仍在进行中。</View>
              </View>
            ) : (
              <View className="gl-order-list">
                {orders.map((item) => (
                  <View className="gl-order-card" key={item.id}>
                    <View className="gl-order-head">
                      <View className="gl-grow">
                        <View className="gl-order-code">{item.codeName}</View>
                        <View className="gl-order-date">{item.date}{item.minute ? ` ${item.minute}` : ""}</View>
                      </View>
                      <Text className={`gl-badge ${item.sideClass}`}>{item.sideLabel}</Text>
                    </View>
                    <View className="gl-order-grid">
                      <View><Text className="gl-order-cell-label">价格</Text><Text className="gl-order-cell-value">{item.priceText}</Text></View>
                      <View><Text className="gl-order-cell-label">股数</Text><Text className="gl-order-cell-value">{item.shares}</Text></View>
                      <View><Text className="gl-order-cell-label">金额</Text><Text className="gl-order-cell-value">{item.amountText}</Text></View>
                      <View><Text className="gl-order-cell-label">费用</Text><Text className="gl-order-cell-value">{item.feeText}</Text></View>
                      <View><Text className="gl-order-cell-label">实际换手率</Text><Text className="gl-order-cell-value">{item.turnoverText}</Text></View>
                      <View><Text className="gl-order-cell-label">整票收益率</Text><Text className={`gl-order-cell-value ${item.pnlRateClass}`}>{item.pnlRateText}</Text></View>
                      <View><Text className="gl-order-cell-label">盈亏</Text><Text className={`gl-order-cell-value ${item.pnlClass}`}>{item.pnlText}</Text></View>
                    </View>
                    <View className="gl-order-reason">原因：{describeOrderReason(item.reason, runRules, schema)}</View>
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
