import { Button, ScrollView, Text, View } from "@tarojs/components"
import Taro, { useLoad, usePullDownRefresh } from "@tarojs/taro"
import { useCallback, useEffect, useRef, useState } from "react"
import { DateSheetPicker, type DateOption } from "../../components/DateSheetPicker"
import { PageShell } from "../../components/PageShell"
import { ErrorPanel } from "../../components/StatePanel"
import { cancelScreeningJob, createScreeningJob, getScreeningJob, type ScreeningJob } from "../../services/screening"
import { runStrategyAutoMetrics } from "../../services/selection"
import { getAvailableDates } from "../../services/dates"
import { listStrategies } from "../../services/strategies"
import { getStrategyPickDays, getStrategyPicks } from "../../services/tracking"
import type { FunnelStep, SelectionPick, SelectionPickList, Strategy } from "../../types/api"
import { requireLoginOrRedirect } from "../../utils/authGuard"
import { formatShortDateTime } from "../../utils/format"
import { membershipLimitError } from "../../utils/membership"
import { ApiError, getErrorMessage, showErrorToast } from "../../utils/request"

const PICK_PAGE_SIZE = 50

interface StrategyChip {
  key: string
  label: string
}

interface FunnelView {
  index: string
  explain: string
  count: number
  width: number
}

interface EvidenceView {
  key: string
  condition: string
  actualText: string
  statusText: string
  statusClass: string
}

interface ForwardView {
  key: string
  date: string
  closeText: string
  pctText: string
  pctClass: string
}

interface PickView {
  code: string
  name: string
  closeText: string
  pctText: string
  pctClass: string
  consecutiveText: string
  statusText: string
  statusClass: string
  forwardText: string
  evidence: EvidenceView[]
  forwards: ForwardView[]
}

interface SnapshotView {
  has_snapshot: boolean
  stale: boolean
  total: number
  limit_up: number
  failed_limit: number
  metric_total: number
  metric_source: string
  snapshotAtText: string
  detail: string
}

const EMPTY_SNAPSHOT: SnapshotView = {
  has_snapshot: false, stale: false, total: 0, limit_up: 0, failed_limit: 0,
  metric_total: 0, metric_source: "", snapshotAtText: "", detail: "",
}

function displayValue(v: unknown): string {
  if (v === null || v === undefined) return "—"
  if (Array.isArray(v)) return v.map((item) => displayValue(item)).join(", ")
  if (typeof v === "object") return JSON.stringify(v)
  return String(v)
}

function mapFunnel(steps: FunnelStep[]): FunnelView[] {
  const max = steps.length > 0 ? Math.max(1, steps[0].count) : 1
  return steps.map((step, idx) => ({
    index: String(idx + 1).padStart(2, "0"),
    explain: step.explain || `${step.field} ${step.op}`,
    count: step.count,
    width: step.count > 0 ? Math.max(2, Math.round((step.count / max) * 100)) : 0,
  }))
}

function mapPick(p: SelectionPick): PickView {
  const pct = p.pct_chg
  return {
    code: p.code,
    name: p.name,
    closeText: p.close.toFixed(2),
    pctText: `${pct >= 0 ? "+" : ""}${pct.toFixed(2)}%`,
    pctClass: pct > 0 ? "gl-up" : pct < 0 ? "gl-down" : "gl-muted",
    consecutiveText: p.consecutive_count > 0 ? `${p.consecutive_count}板` : "—",
    statusText: p.is_limit_up ? "涨停" : p.is_failed_limit ? "炸板" : "未封",
    statusClass: p.is_limit_up ? "rise" : p.is_failed_limit ? "warning" : "neutral",
    forwardText:
      p.forward && p.forward.length > 0
        ? p.forward.map((f) => (f.close > 0 ? `${f.pct_chg >= 0 ? "+" : ""}${f.pct_chg.toFixed(2)}%` : "—")).join("  ")
        : "—",
    evidence: (p.evidence || []).map((e, idx) => ({
      key: `${p.code}-ev-${idx}`,
      condition: `${e.field} ${e.op} ${displayValue(e.value)}`,
      actualText: displayValue(e.actual),
      statusText: e.missing ? "缺失" : e.pass ? "通过" : "未通过",
      statusClass: e.missing ? "warning" : e.pass ? "success" : "error",
    })),
    forwards: (p.forward || []).map((f, idx) => ({
      key: `${p.code}-fwd-${idx}`,
      date: f.date,
      closeText: f.close > 0 ? f.close.toFixed(2) : "—",
      pctText: f.close > 0 ? `${f.pct_chg >= 0 ? "+" : ""}${f.pct_chg.toFixed(2)}%` : "—",
      pctClass: f.close > 0 && f.pct_chg > 0 ? "gl-up" : f.close > 0 && f.pct_chg < 0 ? "gl-down" : "gl-muted",
    })),
  }
}

function mapSnapshot(res: SelectionPickList): SnapshotView {
  return {
    has_snapshot: res.has_snapshot,
    stale: res.stale,
    total: res.total,
    limit_up: res.limit_up,
    failed_limit: res.failed_limit,
    metric_total: res.metric_total,
    metric_source: res.metric_source,
    snapshotAtText: formatShortDateTime(res.snapshot_at),
    detail: res.detail,
  }
}



function jobStatusLabel(status: string): string {
  switch (status) {
    case "pending": return "排队中"
    case "running": return "补齐中"
    case "success": return "已完成"
    case "partial": return "部分完成"
    case "failed": return "失败"
    case "cancelled": return "已取消"
    default: return status
  }
}

function isTerminalJob(status: string): boolean {
  return status === "success" || status === "partial" || status === "failed" || status === "cancelled"
}

export default function TrackingPage() {
  const [strategyChips, setStrategyChips] = useState<StrategyChip[]>([])
  const [dateOptions, setDateOptions] = useState<DateOption[]>([])
  const [strategyKey, setStrategyKey] = useState("")
  const [pickDates, setPickDates] = useState<string[]>([])
  const [selectedDate, setSelectedDate] = useState("")
  const [snapshot, setSnapshot] = useState<SnapshotView>(EMPTY_SNAPSHOT)
  const [funnel, setFunnel] = useState<FunnelView[]>([])
  const [picks, setPicks] = useState<PickView[]>([])
  const [picksTotal, setPicksTotal] = useState(0)
  const [selectedCode, setSelectedCode] = useState("")
  const [selectedPick, setSelectedPick] = useState<PickView | null>(null)
  const [loadingMeta, setLoadingMeta] = useState(false)
  const [loadingPicks, setLoadingPicks] = useState(false)
  const [metaError, setMetaError] = useState("")
  const [picksError, setPicksError] = useState("")
  const [recomputing, setRecomputing] = useState(false)
  const [recoverOpen, setRecoverOpen] = useState(false)
  const [recoverFrom, setRecoverFrom] = useState("")
  const [recoverTo, setRecoverTo] = useState("")
  const [recoverJob, setRecoverJob] = useState<ScreeningJob | null>(null)
  const [recoverStatusText, setRecoverStatusText] = useState("")
  const [recoverError, setRecoverError] = useState("")
  const [recoverSubmitting, setRecoverSubmitting] = useState(false)
  const [limitNotice, setLimitNotice] = useState("")
  const rawPicks = useRef<SelectionPick[]>([])

  const pickWindow = (start: number): PickView[] => rawPicks.current.slice(start, start + PICK_PAGE_SIZE).map(mapPick)

  const loadPicks = useCallback(async (targetStrategyKey: string, targetDate: string) => {
    const strategyId = Number(targetStrategyKey)
    if (!strategyId || !targetDate) return
    setLoadingPicks(true)
    setPicksError("")
    setLimitNotice("")
    try {
      const res = await getStrategyPicks(strategyId, targetDate, 3)
      rawPicks.current = res.picks || []
      const nextPicks = pickWindow(0)
      setSnapshot(mapSnapshot(res))
      setFunnel(mapFunnel(res.funnel || []))
      setPicks(nextPicks)
      setPicksTotal(rawPicks.current.length)
      setSelectedCode(nextPicks.length > 0 ? nextPicks[0].code : "")
      setSelectedPick(nextPicks.length > 0 ? nextPicks[0] : null)
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        const limit = membershipLimitError(err)
        if (limit) {
          setPicksError(limit.message)
          setLimitNotice(limit.message)
        } else {
          setPicksError(getErrorMessage(err, "加载命中池快照失败"))
        }
      }
    } finally {
      setLoadingPicks(false)
      Taro.stopPullDownRefresh()
    }
  }, [])

  const loadDates = useCallback(async (strategyId: number) => {
    setLoadingMeta(true)
    setLimitNotice("")
    try {
      const dates = await getStrategyPickDays(strategyId)
      const sorted = dates.map((d) => d.date).filter((d) => !!d).sort().reverse()
      const nextSelected = sorted.length > 0 ? sorted[0] : ""
      rawPicks.current = []
      setPickDates(sorted)
      setSelectedDate(nextSelected)
      setSnapshot(EMPTY_SNAPSHOT)
      setFunnel([])
      setPicks([])
      setPicksTotal(0)
      setSelectedCode("")
      setSelectedPick(null)
      setPicksError("")
      if (nextSelected) {
        await loadPicks(String(strategyId), nextSelected)
      }
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        const limit = membershipLimitError(err)
        setMetaError(limit ? limit.message : getErrorMessage(err, "加载快照日期失败"))
        if (limit) setLimitNotice(limit.message)
      }
    } finally {
      setLoadingMeta(false)
    }
  }, [loadPicks])

  const init = useCallback(async () => {
    setLoadingMeta(true)
    setMetaError("")
    try {
      const [strategies, availability] = await Promise.all([
        listStrategies(),
        getAvailableDates(250).catch(() => null),
      ])
      const chips: StrategyChip[] = strategies.map((s: Strategy) => ({
        key: String(s.id),
        label: s.is_active ? s.name : `${s.name}（停用）`,
      }))
      const options: DateOption[] = availability
        ? availability.dates.map((d) => ({
            date: d.date,
            hint: `当日行情 ${d.bars} 只`,
            warn: availability.reference_rows > 0 && d.bars < availability.reference_rows * 0.9,
          }))
        : []
      setDateOptions(options)
      let nextKey = ""
      if (strategies.length > 0) {
        const active = strategies.find((s) => s.is_active)
        nextKey = String((active || strategies[0]).id)
      }
      setStrategyChips(chips)
      setStrategyKey(nextKey)
      if (nextKey) await loadDates(Number(nextKey))
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        setMetaError(getErrorMessage(err, "加载策略失败"))
      }
    } finally {
      setLoadingMeta(false)
    }
  }, [loadDates])

  useLoad(() => {
    if (!requireLoginOrRedirect("/pages/tracking/index")) return
    void init()
  })

  usePullDownRefresh(() => {
    if (selectedDate) void loadPicks(strategyKey, selectedDate)
    else Taro.stopPullDownRefresh()
  })

  // Poll an active screening job until it reaches a terminal state.
  useEffect(() => {
    if (!recoverJob || isTerminalJob(recoverJob.status)) return
    let cancelled = false
    let timer: ReturnType<typeof setTimeout> | null = null
    const jobId = recoverJob.id
    const tick = async () => {
      try {
        const next = await getScreeningJob(jobId)
        if (cancelled) return
        setRecoverJob(next)
        setRecoverStatusText(jobStatusLabel(next.status))
        if (isTerminalJob(next.status)) {
          if (next.status === "success" || next.status === "partial") {
            showErrorToast(`历史补齐${jobStatusLabel(next.status)}`)
            await loadDates(Number(strategyKey))
          }
          return
        }
      } catch (err) {
        if (cancelled || (err instanceof ApiError && err.status === 401)) return
      }
      if (!cancelled) timer = setTimeout(tick, 2000)
    }
    timer = setTimeout(tick, 2000)
    return () => {
      cancelled = true
      if (timer) clearTimeout(timer)
    }
  }, [recoverJob?.id, recoverJob?.status, strategyKey, loadDates])

  const switchMode = (mode: "metrics" | "tracking") => {
    if (mode === "metrics") Taro.redirectTo({ url: "/pages/metrics/index" })
  }

  const onRecompute = async () => {
    const strategyId = Number(strategyKey)
    if (!strategyId || !selectedDate) {
      showErrorToast("请先选择策略和快照日期")
      return
    }
    setRecomputing(true)
    try {
      await runStrategyAutoMetrics(strategyId, selectedDate)
      showErrorToast(`已重算 ${selectedDate} 快照与自动指标`)
      setLimitNotice("")
      await loadDates(strategyId)
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        const limit = membershipLimitError(err)
        if (limit) setLimitNotice(limit.message)
        else showErrorToast(getErrorMessage(err, "重算失败"))
      }
    } finally {
      setRecomputing(false)
    }
  }

  const toggleRecover = () => {
    const next = !recoverOpen
    if (next) {
      const hasDate = (d: string) => dateOptions.some((o) => o.date === d)
      const to = recoverTo && hasDate(recoverTo)
        ? recoverTo
        : selectedDate && hasDate(selectedDate)
          ? selectedDate
          : dateOptions[0]?.date || ""
      let from = recoverFrom && hasDate(recoverFrom) ? recoverFrom : ""
      if (!from && to) {
        const idx = dateOptions.findIndex((o) => o.date === to)
        const startIdx = idx >= 0 ? Math.min(dateOptions.length - 1, idx + 20) : dateOptions.length - 1
        from = dateOptions[startIdx]?.date || to
      }
      setRecoverOpen(true)
      setRecoverFrom(from)
      setRecoverTo(to)
      setRecoverError(to ? "" : "暂无可用历史交易日数据")
    } else {
      setRecoverOpen(false)
    }
  }

  const applyJob = (job: ScreeningJob) => {
    setRecoverJob(job)
    setRecoverStatusText(jobStatusLabel(job.status))
  }

  const createJob = async () => {
    const strategyId = Number(strategyKey)
    if (!strategyId) {
      setRecoverError("请先选择策略")
      return
    }
    if (dateOptions.length === 0) {
      setRecoverError("暂无可用历史交易日数据")
      return
    }
    if (!recoverFrom || !recoverTo || !dateOptions.some((o) => o.date === recoverFrom) || !dateOptions.some((o) => o.date === recoverTo)) {
      setRecoverError("请选择有历史数据的交易日")
      return
    }
    if (recoverFrom > recoverTo) {
      setRecoverError("开始日期不能晚于结束日期")
      return
    }
    setRecoverSubmitting(true)
    setRecoverError("")
    try {
      const job = await createScreeningJob(recoverFrom, recoverTo, [strategyId])
      applyJob(job)
      showErrorToast("已创建历史补齐任务")
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        const limit = membershipLimitError(err)
        if (limit) {
          setRecoverError(limit.message)
          setLimitNotice(limit.message)
        } else {
          let message = getErrorMessage(err, "创建补齐任务失败")
          if (err instanceof ApiError && err.status === 409) message = "当前已有补齐任务在执行，请等待完成或取消"
          setRecoverError(message)
        }
      }
    } finally {
      setRecoverSubmitting(false)
    }
  }

  const refreshJob = async () => {
    if (!recoverJob) return
    try {
      const next = await getScreeningJob(recoverJob.id)
      applyJob(next)
      if ((next.status === "success" || next.status === "partial") && Number(strategyKey)) {
        await loadDates(Number(strategyKey))
      }
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        showErrorToast(getErrorMessage(err, "刷新任务失败"))
      }
    }
  }

  const cancelJob = async () => {
    if (!recoverJob) return
    try {
      const next = await cancelScreeningJob(recoverJob.id)
      applyJob(next)
      showErrorToast("已取消补齐任务")
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        showErrorToast(getErrorMessage(err, "取消任务失败"))
      }
    }
  }

  const loadMorePicks = () => {
    const start = picks.length
    if (start >= rawPicks.current.length) return
    setPicks(picks.concat(pickWindow(start)))
  }

  const onPickTap = (code: string) => {
    if (!code || code === selectedCode) return
    const pick = picks.find((item) => item.code === code) || null
    setSelectedCode(code)
    setSelectedPick(pick)
  }

  return (
    <PageShell dock current="strategy" fab>
      <View className="gl-tab-switch">
        <View className="gl-tab-switch-item" onClick={() => switchMode("metrics")}>策略指标</View>
        <View className="gl-tab-switch-item active" onClick={() => switchMode("tracking")}>策略追踪</View>
      </View>

      {limitNotice ? (
        <View className="gl-limit-banner" onClick={() => Taro.navigateTo({ url: "/pages/membership/index" })}>
          <Text className="gl-limit-banner-text">{limitNotice}</Text>
          <Text className="gl-limit-banner-action">会员中心 →</Text>
        </View>
      ) : null}

      <View className="gl-card tight">
        <View className="gl-section-head">
          <Text className="gl-section-title">快照操作</Text>
          <Button className="gl-btn ghost" onClick={() => void init()}>刷新策略</Button>
        </View>
        <View className="gl-action-row">
          <Button className="gl-btn secondary small" loading={recomputing} disabled={recomputing || !selectedDate} onClick={onRecompute}>
            重算当前日
          </Button>
          <Button className="gl-btn secondary small" onClick={toggleRecover}>{recoverOpen ? "收起补齐" : "补齐历史"}</Button>
        </View>
        {recoverOpen ? (
          <View className="gl-recover-box">
            <View className="gl-recover-dates">
              <View>
                <Text className="gl-label">开始日期</Text>
                <DateSheetPicker
                  value={recoverFrom}
                  options={dateOptions}
                  onChange={setRecoverFrom}
                  placeholder="选择交易日"
                  title="补齐开始日期"
                  emptyText="暂无可用历史交易日数据"
                />
              </View>
              <View>
                <Text className="gl-label">结束日期</Text>
                <DateSheetPicker
                  value={recoverTo}
                  options={dateOptions}
                  onChange={setRecoverTo}
                  placeholder="选择交易日"
                  title="补齐结束日期"
                  emptyText="暂无可用历史交易日数据"
                />
              </View>
            </View>
            <View className="gl-foot-note">仅列出有历史行情的交易日；补齐任务会自动跳过无行情或快照已是最新版本的日期。</View>
            {recoverError ? <View className="gl-field-error">{recoverError}</View> : null}
            <View className="gl-recover-submit">
              <Button className="gl-btn small" loading={recoverSubmitting} disabled={recoverSubmitting} onClick={createJob}>
                开始补齐历史快照
              </Button>
            </View>
            {recoverJob ? (
              <View className="gl-job-card">
                <View className="gl-row gl-between">
                  <Text className="gl-section-title">补齐任务 #{recoverJob.id}</Text>
                  <Text className={`gl-badge ${recoverJob.status === "success" ? "success" : recoverJob.status === "failed" ? "error" : recoverJob.status === "cancelled" ? "warning" : "info"}`}>
                    {recoverStatusText}
                  </Text>
                </View>
                <View className="gl-kv gl-mt-16"><Text className="gl-kv-key">日期范围</Text><Text className="gl-kv-value gl-mono">{recoverJob.from} → {recoverJob.to}</Text></View>
                <View className="gl-kv"><Text className="gl-kv-key">任务进度</Text><Text className="gl-kv-value gl-mono">{recoverJob.done_days} / {recoverJob.total_days} 天</Text></View>
                <View className="gl-kv"><Text className="gl-kv-key">跳过 / 失败</Text><Text className="gl-kv-value gl-mono">{recoverJob.skipped_days} / {recoverJob.failed_days}</Text></View>
                {recoverJob.current_date ? <View className="gl-kv"><Text className="gl-kv-key">当前日期</Text><Text className="gl-kv-value gl-mono">{recoverJob.current_date}</Text></View> : null}
                {recoverJob.error ? <View className="gl-field-error">{recoverJob.error}</View> : null}
                {(recoverJob.skipped_detail || []).length > 0 ? (
                  <View className="gl-job-detail">
                    {(recoverJob.skipped_detail || []).map((line, idx) => (
                      <Text className="gl-job-detail-line" key={`skip-${idx}`}>· {line}</Text>
                    ))}
                  </View>
                ) : null}
                <View className="gl-job-actions">
                  <Button className="gl-btn ghost" onClick={refreshJob}>刷新进度</Button>
                  {recoverJob.status === "pending" || recoverJob.status === "running" ? (
                    <Button className="gl-btn ghost" style={{ color: "var(--danger)" }} onClick={cancelJob}>取消任务</Button>
                  ) : null}
                </View>
              </View>
            ) : null}
          </View>
        ) : null}
      </View>

      <View className="gl-card tight">
        <View className="gl-section-head">
          <Text className="gl-section-title">交易策略</Text>
          <Text className="gl-section-note">{strategyChips.length} 个</Text>
        </View>
        {strategyChips.length === 0 ? (
          <View className="gl-state compact">
            <View className="gl-state-title">还没有交易策略</View>
            <View className="gl-state-desc">请先在策略管理中创建策略并完成一次选股或补齐历史。</View>
          </View>
        ) : (
          <ScrollView scrollX className="gl-chip-scroll">
            <View className="gl-chip-row">
              {strategyChips.map((chip) => (
                <View
                  key={chip.key}
                  className={`gl-chip ${strategyKey === chip.key ? "active" : ""}`}
                  onClick={() => {
                    if (chip.key === strategyKey) return
                    setStrategyKey(chip.key)
                    void loadDates(Number(chip.key))
                  }}
                >
                  {chip.label}
                </View>
              ))}
            </View>
          </ScrollView>
        )}
      </View>

      {metaError ? <ErrorPanel title="数据加载失败" desc={metaError} onRetry={() => void init()} /> : null}

      {!metaError ? (
        <>
          <View className="gl-card tight">
            <View className="gl-section-head">
              <Text className="gl-section-title">快照日期</Text>
              <Text className="gl-section-note">{pickDates.length} 天</Text>
            </View>
            {loadingMeta && pickDates.length === 0 ? (
              <View className="gl-empty-line">正在读取快照日期…</View>
            ) : pickDates.length === 0 ? (
              <View className="gl-state compact">
                <View className="gl-state-title">暂无命中池快照</View>
                <View className="gl-state-desc">该策略尚未生成历史筛选快照，可使用上方「补齐历史」生成。</View>
              </View>
            ) : (
              <ScrollView scrollX className="gl-chip-scroll">
                <View className="gl-chip-row">
                  {pickDates.map((date) => (
                    <View
                      key={date}
                      className={`gl-chip gl-mono ${selectedDate === date ? "active" : ""}`}
                      onClick={() => {
                        if (date === selectedDate) return
                        setSelectedDate(date)
                        void loadPicks(strategyKey, date)
                      }}
                    >
                      {date}
                    </View>
                  ))}
                </View>
              </ScrollView>
            )}
          </View>

          {selectedDate ? (
            <View className="gl-card">
              <View className="gl-section-head">
                <Text className="gl-section-title">快照详情</Text>
                <Text className="gl-section-note gl-mono">{selectedDate}</Text>
              </View>
              {loadingPicks ? (
                <View className="gl-state compact">正在读取命中池快照…</View>
              ) : picksError ? (
                <View className="gl-state compact">
                  <View className="gl-state-title">快照加载失败</View>
                  <View className="gl-state-desc">{picksError}</View>
                  <View className="gl-state-action" onClick={() => void loadPicks(strategyKey, selectedDate)}>重试</View>
                </View>
              ) : (
                <>
                  <View className="gl-snapshot-hero">
                    <View className="gl-snapshot-badges">
                      <Text className={`gl-badge ${snapshot.has_snapshot ? (snapshot.stale ? "warning" : "success") : "neutral"}`}>
                        {snapshot.has_snapshot ? (snapshot.stale ? "旧版本快照" : "当前版本快照") : "暂无快照"}
                      </Text>
                      {snapshot.has_snapshot ? <Text className="gl-badge neutral gl-mono">{snapshot.snapshotAtText}</Text> : null}
                      {snapshot.metric_source ? <Text className="gl-badge info">指标 {snapshot.metric_source}</Text> : null}
                    </View>
                    <View className="gl-grid-3">
                      <View className="gl-stat">
                        <View className="gl-stat-label">命中</View>
                        <View className="gl-stat-value">{snapshot.total}</View>
                        {snapshot.metric_total !== snapshot.total ? <View className="gl-stat-foot">手动指标 {snapshot.metric_total}</View> : null}
                      </View>
                      <View className="gl-stat"><View className="gl-stat-label">涨停</View><View className="gl-stat-value" style={{ color: "var(--up)" }}>{snapshot.limit_up}</View></View>
                      <View className="gl-stat"><View className="gl-stat-label">炸板</View><View className="gl-stat-value" style={{ color: "var(--warn)" }}>{snapshot.failed_limit}</View></View>
                    </View>
                    {snapshot.detail ? (
                      <View className="gl-mt-20">
                        <Text className="gl-label">策略说明</Text>
                        <Text className="gl-secondary gl-break">{snapshot.detail}</Text>
                      </View>
                    ) : null}
                  </View>

                  {funnel.length > 0 ? (
                    <>
                      <View className="gl-subhead">
                        <Text className="gl-subhead-label">条件漏斗</Text>
                        <Text className="gl-section-note">{funnel.length} 个条件</Text>
                      </View>
                      <View className="gl-funnel-list">
                        {funnel.map((item) => (
                          <View key={item.index}>
                            <View className="gl-funnel-head">
                              <Text className="gl-funnel-explain">{item.index} · {item.explain}</Text>
                              <Text className="gl-funnel-count">{item.count}</Text>
                            </View>
                            <View className="gl-funnel-rail"><View className="gl-funnel-fill" style={{ width: `${item.width}%` }} /></View>
                          </View>
                        ))}
                      </View>
                    </>
                  ) : null}

                  <View className="gl-subhead">
                    <Text className="gl-subhead-label">命中明细</Text>
                    <Text className="gl-section-note">{picks.length < picksTotal ? `已展示 ${picks.length} / ${picksTotal}` : `${snapshot.total} 只`}</Text>
                  </View>
                  {!snapshot.has_snapshot ? (
                    <View className="gl-state compact">
                      <View className="gl-state-title">该日尚未筛选</View>
                      <View className="gl-state-desc">快照尚未生成，暂无命中票名单。</View>
                    </View>
                  ) : picks.length === 0 ? (
                    <View className="gl-state compact">
                      <View className="gl-state-title">当日筛选命中 0 只</View>
                      <View className="gl-state-desc">该日快照有效，没有股票同时通过全部条件。</View>
                    </View>
                  ) : (
                    <>
                      <View className="gl-pick-list">
                        {picks.map((item) => {
                          const selected = selectedCode === item.code && !!selectedPick
                          return (
                            <View className={`gl-pick-card ${selected ? "selected" : ""}`} key={item.code} onClick={() => onPickTap(item.code)}>
                              <View className="gl-pick-head">
                                <View className="gl-pick-title">
                                  <Text className="gl-pick-code gl-mono">{item.code}</Text>
                                  <Text className="gl-pick-name">{item.name}</Text>
                                </View>
                                <View className="gl-pick-quote">
                                  <Text className="gl-pick-close">{item.closeText}</Text>
                                  <Text className={`gl-pick-pct ${item.pctClass}`}>{item.pctText}</Text>
                                </View>
                              </View>
                              <View className="gl-pick-meta">
                                <Text className={`gl-badge ${item.statusClass}`}>{item.statusText}</Text>
                                {item.consecutiveText !== "—" ? <Text className="gl-badge neutral gl-mono">{item.consecutiveText}</Text> : null}
                                <Text className="gl-badge neutral">后续 {item.forwardText}</Text>
                              </View>
                              {selected ? (
                                <View className="gl-pick-detail">
                                  {item.forwards.length > 0 ? (
                                    <>
                                      <Text className="gl-subhead-label">后续表现</Text>
                                      <View className="gl-forward-grid">
                                        {item.forwards.map((f) => (
                                          <View className="gl-forward-item" key={f.key}>
                                            <Text className="gl-forward-date">{f.date}</Text>
                                            <Text className={`gl-forward-pct ${f.pctClass}`}>{f.pctText}</Text>
                                            <Text className="gl-forward-close">收 {f.closeText}</Text>
                                          </View>
                                        ))}
                                      </View>
                                    </>
                                  ) : null}
                                  {item.evidence.length > 0 ? (
                                    <>
                                      <Text className="gl-subhead-label" style={{ display: "block", marginTop: "20px" }}>逐条件证据</Text>
                                      <View className="gl-evidence-list">
                                        {item.evidence.map((e) => (
                                          <View className="gl-evidence-row" key={e.key}>
                                            <View className="gl-evidence-main">
                                              <Text className="gl-evidence-condition">{e.condition}</Text>
                                              <Text className="gl-evidence-actual">实际值 {e.actualText}</Text>
                                            </View>
                                            <Text className={`gl-badge ${e.statusClass}`}>{e.statusText}</Text>
                                          </View>
                                        ))}
                                      </View>
                                    </>
                                  ) : null}
                                </View>
                              ) : null}
                            </View>
                          )
                        })}
                      </View>
                      {picks.length < picksTotal ? (
                        <View className="gl-load-more">
                          <Text className="gl-muted">已展示 {picks.length} / {picksTotal} 只</Text>
                          <Button className="gl-btn secondary small" onClick={loadMorePicks}>加载更多</Button>
                        </View>
                      ) : null}
                    </>
                  )}
                </>
              )}
            </View>
          ) : null}
        </>
      ) : null}
    </PageShell>
  )
}
