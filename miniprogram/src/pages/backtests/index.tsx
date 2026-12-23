import { Text, View } from "@tarojs/components"
import Taro, { useDidShow, useLoad, usePullDownRefresh } from "@tarojs/taro"
import { useCallback, useState } from "react"
import { BacktestCreatePanel } from "../../components/BacktestCreatePanel"
import { PageShell } from "../../components/PageShell"
import { EmptyPanel, ErrorPanel, LoadingPanel } from "../../components/StatePanel"
import { listBacktests } from "../../services/backtests"
import type { BacktestRun } from "../../types/api"
import { requireLoginOrRedirect } from "../../utils/authGuard"
import { formatShortDateTime } from "../../utils/format"
import { ApiError, getErrorMessage } from "../../utils/request"

interface RunView {
  id: number
  strategy_name: string
  rangeText: string
  statusLabel: string
  statusClass: string
  returnText: string
  returnClass: string
  drawdownText: string
  tradeCountText: string
  createdText: string
  starred: boolean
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

function signedPercent(ratio: number): string {
  const value = ratio * 100
  return `${value >= 0 ? "+" : ""}${value.toFixed(2)}%`
}

function mapRun(run: BacktestRun): RunView {
  const meta = statusMeta(run.status)
  const ret = run.summary ? run.summary.total_return || 0 : 0
  return {
    id: run.id,
    strategy_name: run.strategy_name || `策略 #${run.strategy_id}`,
    rangeText: `${run.from} → ${run.to}`,
    statusLabel: meta.label,
    statusClass: meta.badge,
    returnText: run.status === "success" ? signedPercent(ret) : "—",
    returnClass: ret > 0 ? "gl-up" : ret < 0 ? "gl-down" : "gl-muted",
    drawdownText: run.status === "success" && run.summary ? `${(run.summary.max_drawdown * 100).toFixed(2)}%` : "—",
    tradeCountText: run.status === "success" && run.summary ? String(run.summary.trade_count) : "—",
    createdText: run.created_at ? formatShortDateTime(run.created_at) : "—",
    starred: !!run.starred,
  }
}

type BacktestMode = "create" | "records"

export default function BacktestsPage() {
  const [mode, setMode] = useState<BacktestMode>("create")
  const [runs, setRuns] = useState<RunView[]>([])
  const [loading, setLoading] = useState(false)
  const [loaded, setLoaded] = useState(false)
  const [error, setError] = useState("")

  useLoad((options) => {
    if (options.mode === "records") setMode("records")
    else if (options.mode === "create") setMode("create")
  })

  const load = useCallback(async () => {
    setLoading(true)
    setError("")
    try {
      const list = await listBacktests(50)
      setRuns(list.map(mapRun))
      setLoaded(true)
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        setError(getErrorMessage(err, "加载回测记录失败"))
      }
    } finally {
      setLoading(false)
      Taro.stopPullDownRefresh()
    }
  }, [])

  useDidShow(() => {
    if (!requireLoginOrRedirect("/pages/backtests/index")) return
    void load()
  })

  usePullDownRefresh(() => {
    void load()
  })

  const switchMode = (next: BacktestMode) => {
    setMode(next)
    Taro.pageScrollTo({ scrollTop: 0, duration: 0 })
  }

  const recordsCountText = loaded ? `（${runs.length}）` : ""

  return (
    <PageShell dock current="backtests" fab={mode === "records"}>
      <View className="gl-tab-switch gl-backtest-tabs">
        <View
          className={`gl-tab-switch-item ${mode === "create" ? "active" : ""}`}
          onClick={() => switchMode("create")}
        >
          新建回测
        </View>
        <View
          className={`gl-tab-switch-item ${mode === "records" ? "active" : ""}`}
          onClick={() => switchMode("records")}
        >
          回测记录{recordsCountText}
        </View>
      </View>

      <View className={mode === "create" ? "" : "gl-hidden"}>
        <BacktestCreatePanel />
      </View>

      {mode === "records" ? (
        <>
          {loading && !loaded ? <LoadingPanel title="正在加载回测记录" desc="读取最近运行" /> : null}
          {!loading && error && !loaded ? <ErrorPanel title="回测记录加载失败" desc={error} onRetry={() => void load()} /> : null}
          {loaded && runs.length === 0 ? (
            <EmptyPanel title="暂无回测记录" desc="选择交易策略与历史区间，开始一次模拟回测。" actionLabel="新建回测" onAction={() => switchMode("create")} />
          ) : null}
          {loaded && runs.length > 0 ? (
            <>
              {error ? <View className="gl-field-error">{error}</View> : null}
              {runs.map((item) => (
                <View className="gl-card gl-run-card" key={item.id} onClick={() => Taro.navigateTo({ url: `/pages/backtest-detail/index?id=${item.id}` })}>
                  <View className="gl-run-head">
                    <View className="gl-grow">
                      <Text className="gl-run-title">{item.strategy_name}</Text>
                      <Text className="gl-run-range">{item.rangeText}</Text>
                    </View>
                    <Text className={`gl-badge ${item.statusClass}`}>{item.statusLabel}</Text>
                  </View>
                  <View className="gl-grid-3 gl-run-metrics">
                    <View className="gl-stat"><View className="gl-stat-label">总收益率</View><View className={`gl-stat-value sm ${item.returnClass}`}>{item.returnText}</View></View>
                    <View className="gl-stat"><View className="gl-stat-label">最大回撤</View><View className="gl-stat-value sm">{item.drawdownText}</View></View>
                    <View className="gl-stat"><View className="gl-stat-label">交易次数</View><View className="gl-stat-value sm">{item.tradeCountText}</View></View>
                  </View>
                  <View className="gl-run-foot">
                    <Text className="gl-mono">#{item.id} · {item.createdText}</Text>
                    <View className="gl-row">
                      {item.starred ? <Text className="gl-badge warning">已收藏</Text> : null}
                      <Text>查看详情 →</Text>
                    </View>
                  </View>
                </View>
              ))}
            </>
          ) : null}
        </>
      ) : null}
    </PageShell>
  )
}
