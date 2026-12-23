import { Button, Input, Picker, ScrollView, Text, Textarea, View } from "@tarojs/components"
import { DateSheetPicker } from "../../components/DateSheetPicker"
import { SelectDropdown } from "../../components/SelectDropdown"
import Taro, { useDidShow, usePullDownRefresh } from "@tarojs/taro"
import { useCallback, useEffect, useRef, useState } from "react"
import { PageShell } from "../../components/PageShell"
import { ErrorPanel, LoadingPanel } from "../../components/StatePanel"
import { getAvailableDates } from "../../services/dates"
import { getMiniOverview } from "../../services/overview"
import { cancelScreeningJob, createScreeningJob, getScreeningJob, type ScreeningJob } from "../../services/screening"
import { parseStrategy, runStrategyAutoMetrics } from "../../services/selection"
import { createStrategy, deleteStrategy, listStrategies, setStrategyActive, updateStrategy } from "../../services/strategies"
import { getStrategyPickDays, getStrategyPicks } from "../../services/tracking"
import type { FunnelStep, ParsedStrategy, SelectionPick, SelectionPickDay, SelectionPickList, Strategy, StrategyMetric } from "../../types/api"
import { requireLoginOrRedirect } from "../../utils/authGuard"
import { formatDateTime, formatShortDateTime } from "../../utils/format"
import { membershipLimitError, type MembershipLimitInfo } from "../../utils/membership"
import { ApiError, getErrorMessage, showErrorToast } from "../../utils/request"

interface ForwardCell {
  key: string
  date: string
  pctText: string
  pctClass: string
  closeText: string
}

interface PickView {
  code: string
  name: string
  closeText: string
  pctText: string
  pctClass: string
  statusText: string
  statusClass: string
  consecutiveText: string
  boardText: string
  amplitudeText: string
  mktcapText: string
  forwardCells: ForwardCell[]
}

type ManageMode = "list" | "form"

function boardLabel(board: string): string {
  if (board === "main") return "主板"
  if (board === "gem") return "创业板"
  if (board === "star") return "科创板"
  if (board === "bse") return "北交所"
  return board || "—"
}

function mapPick(p: SelectionPick): PickView {
  const pct = p.pct_chg
  return {
    code: p.code,
    name: p.name,
    closeText: p.close.toFixed(2),
    pctText: `${pct >= 0 ? "+" : ""}${pct.toFixed(2)}%`,
    pctClass: pct > 0 ? "gl-up" : pct < 0 ? "gl-down" : "gl-muted",
    statusText: p.is_limit_up ? "涨停" : p.is_failed_limit ? "炸板" : "未封",
    statusClass: p.is_limit_up ? "rise" : p.is_failed_limit ? "warning" : "neutral",
    consecutiveText: p.consecutive_count > 0 ? `${p.consecutive_count}连板` : "—",
    boardText: boardLabel(p.board),
    amplitudeText: typeof p.amplitude === "number" && p.amplitude > 0 ? `${p.amplitude.toFixed(2)}%` : "—",
    mktcapText: typeof p.free_float_mktcap === "number" && p.free_float_mktcap > 0
      ? `${p.free_float_mktcap.toFixed(1)} 亿`
      : "—",
    forwardCells: (p.forward || []).map((f, idx) => ({
      key: `${p.code}-fwd-${idx}`,
      date: f.date,
      pctText: f.close > 0 ? `${f.pct_chg >= 0 ? "+" : ""}${f.pct_chg.toFixed(2)}%` : "—",
      pctClass: f.close > 0 && f.pct_chg > 0 ? "gl-up" : f.close > 0 && f.pct_chg < 0 ? "gl-down" : "gl-muted",
      closeText: f.close > 0 ? `收 ${f.close.toFixed(2)}` : "—",
    })),
  }
}

function strategyError(err: unknown, fallback: string): string {
  if (err instanceof ApiError) {
    if (err.code === "parser_unavailable") return "解析服务不可用，请稍后重试"
    if (err.status === 409) return "策略名称已存在"
    if (err.status === 400) return getErrorMessage(err, fallback)
  }
  return getErrorMessage(err, fallback)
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

function deriveStrategyName(detail: string, existing: string[]): string {
  const cleaned = detail.replace(/[\s，,。.;；:：!！?？、]+/g, " ").replace(/\s+/g, " ").trim()
  let base = (cleaned.slice(0, 16) || "一句话策略").trim()
  if (cleaned.length > 16 && cleaned[16] !== " ") {
    const cut = base.lastIndexOf(" ")
    if (cut >= 4) base = base.slice(0, cut).trim()
  }
  if (!existing.includes(base)) return base
  for (let i = 2; i < 100; i += 1) {
    const candidate = `${base} ${i}`
    if (!existing.includes(candidate)) return candidate
  }
  return `${base} ${Date.now() % 10000}`
}

function snapAvailableDate(value: string, options: { date: string }[]): string {
  if (!value || options.length === 0) return options[0]?.date || ""
  if (options.some((o) => o.date === value)) return value
  const earlier = options.find((o) => o.date <= value)
  return earlier?.date || options[options.length - 1]?.date || value
}


export default function StrategyWorkspacePage() {
  const [booted, setBooted] = useState(false)
  const [bootError, setBootError] = useState("")
  const [strategies, setStrategies] = useState<Strategy[]>([])
  const [strategyKey, setStrategyKey] = useState("")
  const [marketDateOptions, setMarketDateOptions] = useState<{ date: string; hint?: string; warn?: boolean }[]>([])

  const [quickDetail, setQuickDetail] = useState("")
  const [quickParsing, setQuickParsing] = useState(false)
  const [quickPreview, setQuickPreview] = useState<ParsedStrategy | null>(null)
  const [previewExpanded, setPreviewExpanded] = useState(true)
  const [quickSaving, setQuickSaving] = useState(false)
  const [quickError, setQuickError] = useState("")
  const [quickLimit, setQuickLimit] = useState<MembershipLimitInfo | null>(null)

  const [summaryMetrics, setSummaryMetrics] = useState<StrategyMetric[]>([])
  const [summaryDate, setSummaryDate] = useState("")
  const [summaryLoading, setSummaryLoading] = useState(true)

  const [pickDays, setPickDays] = useState<SelectionPickDay[]>([])
  const [selectedDate, setSelectedDate] = useState("")
  const [pickList, setPickList] = useState<SelectionPickList | null>(null)
  const [forwardDays, setForwardDays] = useState<1 | 2 | 3>(3)
  const [expandedCode, setExpandedCode] = useState("")
  const [visiblePickCount, setVisiblePickCount] = useState(5)
  const [loadingMeta, setLoadingMeta] = useState(false)
  const [metaError, setMetaError] = useState("")
  const [loadingPicks, setLoadingPicks] = useState(false)
  const [picksError, setPicksError] = useState("")
  const [recomputing, setRecomputing] = useState(false)
  const [criteriaOpen, setCriteriaOpen] = useState(false)
  const [limitNotice, setLimitNotice] = useState("")

  const [historyOpen, setHistoryOpen] = useState(false)
  const [historyFrom, setHistoryFrom] = useState("")
  const [historyTo, setHistoryTo] = useState("")
  const [recoverJob, setRecoverJob] = useState<ScreeningJob | null>(null)
  const [recoverStatusText, setRecoverStatusText] = useState("")
  const [recoverError, setRecoverError] = useState("")
  const [recoverSubmitting, setRecoverSubmitting] = useState(false)

  const [manageOpen, setManageOpen] = useState(false)
  const [manageMode, setManageMode] = useState<ManageMode>("list")
  const [manageEditingId, setManageEditingId] = useState(0)
  const [manageName, setManageName] = useState("")
  const [manageDetail, setManageDetail] = useState("")
  const [manageSaving, setManageSaving] = useState(false)
  const [manageError, setManageError] = useState("")
  const [manageLimit, setManageLimit] = useState<MembershipLimitInfo | null>(null)
  const [manageTogglingId, setManageTogglingId] = useState(0)

  const pickSeq = useRef(0)

  const selectedStrategy = strategies.find((s) => String(s.id) === strategyKey) || null
  const pickDaysMap = new Map(pickDays.map((d) => [d.date, d]))
  const pickDateOptions = pickDays
    .slice()
    .sort((a, b) => b.date.localeCompare(a.date))
    .map((d) => ({ date: d.date, hint: `命中 ${d.total} 只` }))
  const historyDays = marketDateOptions
    .filter((o) => (!historyFrom || o.date >= historyFrom) && (!historyTo || o.date <= historyTo))
    .slice(0, 120)
    .map((o) => o.date)
  const historyStats = historyDays.reduce((acc, day) => {
    const stat = pickDaysMap.get(day)
    if (!stat) acc.missing += 1
    else if (stat.stale) acc.stale += 1
    else acc.current += 1
    return acc
  }, { current: 0, stale: 0, missing: 0 })

  const clearTracking = () => {
    pickSeq.current += 1
    setPickDays([])
    setSelectedDate("")
    setPickList(null)
    setExpandedCode("")
    setCriteriaOpen(false)
    setMetaError("")
    setPicksError("")
    setLoadingMeta(false)
    setLoadingPicks(false)
    setRecoverJob(null)
    setRecoverError("")
    setLimitNotice("")
  }

  const loadMetricSummary = useCallback(async () => {
    setSummaryLoading(true)
    try {
      const res = await getMiniOverview(undefined, true)
      setSummaryMetrics(res.metrics || [])
      setSummaryDate(res.metrics_date || "")
    } catch {
      // Summary card is independent; keep previously loaded data on failure.
    } finally {
      setSummaryLoading(false)
    }
  }, [])

  const loadPicks = useCallback(async (strategyId: number, date: string, days: number) => {
    const seq = ++pickSeq.current
    setLoadingPicks(true)
    setPicksError("")
    setLimitNotice("")
    try {
      const res = await getStrategyPicks(strategyId, date, days)
      if (seq !== pickSeq.current) return
      setPickList(res)
      setExpandedCode("")
      setVisiblePickCount(5)
    } catch (err) {
      if (seq !== pickSeq.current) return
      if (!(err instanceof ApiError && err.status === 401)) {
        const limit = membershipLimitError(err)
        if (limit) {
          setPicksError(limit.message)
          setLimitNotice(limit.message)
        } else {
          setPicksError(getErrorMessage(err, "加载命中池快照失败"))
        }
        setPickList(null)
      }
    } finally {
      if (seq === pickSeq.current) {
        setLoadingPicks(false)
        Taro.stopPullDownRefresh()
      }
    }
  }, [])

  const loadTracking = useCallback(async (strategyId: number, opts: { preferredDate?: string; days?: number } = {}) => {
    const days = opts.days ?? forwardDays
    setLoadingMeta(true)
    setMetaError("")
    setLimitNotice("")
    try {
      const list = await getStrategyPickDays(strategyId)
      const sorted = list.slice().sort((a, b) => b.date.localeCompare(a.date))
      setPickDays(sorted)
      const preferred = opts.preferredDate
      const nextDate = preferred && sorted.some((d) => d.date === preferred) ? preferred : (preferred || sorted[0]?.date || "")
      setSelectedDate(nextDate)
      setPickList(null)
      setExpandedCode("")
      setPicksError("")
      if (nextDate) await loadPicks(strategyId, nextDate, days)
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        const limit = membershipLimitError(err)
        if (limit) {
          setMetaError(limit.message)
          setLimitNotice(limit.message)
        } else {
          setMetaError(getErrorMessage(err, "加载快照日期失败"))
        }
      }
      setPickDays([])
      setSelectedDate("")
      setPickList(null)
    } finally {
      setLoadingMeta(false)
    }
  }, [forwardDays, loadPicks])

  const applyStrategyList = useCallback(async (list: Strategy[], preferredKey: string) => {
    let nextKey = preferredKey
    if (!list.some((s) => String(s.id) === nextKey)) {
      const preferred = list.find((s) => s.is_active) || list[0]
      nextKey = preferred ? String(preferred.id) : ""
    }
    setStrategies(list)
    setStrategyKey(nextKey)
    if (nextKey) {
      await loadTracking(Number(nextKey), {
        preferredDate: nextKey === strategyKey ? selectedDate || undefined : undefined,
        days: forwardDays,
      })
    } else {
      clearTracking()
    }
  }, [forwardDays, loadTracking, selectedDate, strategyKey])

  const init = useCallback(async () => {
    setBootError("")
    try {
      const [list, availability, summary] = await Promise.all([
        listStrategies(),
        getAvailableDates(250).catch(() => null),
        getMiniOverview(undefined, true).catch(() => null),
      ])
      setStrategies(list)
      if (summary) {
        setSummaryMetrics(summary.metrics || [])
        setSummaryDate(summary.metrics_date || "")
      }
      setSummaryLoading(false)
      const marketOptions = availability
        ? availability.dates
          .slice()
          .sort((a, b) => b.date.localeCompare(a.date))
          .map((d) => ({
            date: d.date,
            hint: `当日行情 ${d.bars} 只`,
            warn: availability.reference_rows > 0 && d.bars < availability.reference_rows * 0.9,
          }))
        : []
      setMarketDateOptions(marketOptions)

      let nextKey = strategyKey
      if (!list.some((s) => String(s.id) === nextKey)) {
        const preferred = list.find((s) => s.is_active) || list[0]
        nextKey = preferred ? String(preferred.id) : ""
      }
      setStrategyKey(nextKey)
      if (nextKey) {
        await loadTracking(Number(nextKey), { preferredDate: selectedDate || undefined, days: forwardDays })
      } else {
        clearTracking()
      }
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        const limit = membershipLimitError(err)
        if (limit) {
          setBootError(limit.message)
        } else {
          setBootError(getErrorMessage(err, "加载策略数据失败"))
        }
      }
    } finally {
      setBooted(true)
      setSummaryLoading(false)
      Taro.stopPullDownRefresh()
    }
  }, [forwardDays, loadTracking, selectedDate, strategyKey])

  useDidShow(() => {
    if (!requireLoginOrRedirect("/pages/metrics/index")) return
    void init()
  })

  usePullDownRefresh(() => {
    void init()
  })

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
            const id = Number(strategyKey)
            if (id) {
              await loadTracking(id, { preferredDate: selectedDate, days: forwardDays })
              void loadMetricSummary()
            }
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
  }, [recoverJob?.id, recoverJob?.status])

  if (!booted) {
    return (
      <PageShell dock current="strategy" fab>
        <LoadingPanel title="正在加载策略工作台" desc="读取策略、指标与追踪快照" />
      </PageShell>
    )
  }

  if (bootError && strategies.length === 0) {
    return (
      <PageShell dock current="strategy" fab>
        <ErrorPanel title="策略数据加载失败" desc={bootError} onRetry={() => void init()} />
      </PageShell>
    )
  }

  const onSelectStrategy = (key: string) => {
    if (key === strategyKey) return
    setStrategyKey(key)
    setLimitNotice("")
    setMetaError("")
    setPicksError("")
    setPickList(null)
    setPickDays([])
    setSelectedDate("")
    setCriteriaOpen(false)
    setRecoverJob(null)
    void loadTracking(Number(key), { days: forwardDays })
  }

  const onQuickPreview = async () => {
    const detail = quickDetail.trim()
    if (!detail) {
      setQuickError("请输入一句话策略描述")
      return
    }
    if (quickParsing) return
    setQuickParsing(true)
    setQuickError("")
    setQuickLimit(null)
    setQuickPreview(null)
    try {
      const res = await parseStrategy(detail, marketDateOptions[0]?.date || "")
      setQuickPreview(res)
      setPreviewExpanded(true)
    } catch (err) {
      const limit = membershipLimitError(err)
      if (limit) {
        setQuickError(limit.message)
        setQuickLimit(limit)
      } else {
        setQuickError(strategyError(err, "解析策略失败，请稍后重试"))
      }
    } finally {
      setQuickParsing(false)
    }
  }

  const onQuickSave = async () => {
    const detail = quickDetail.trim()
    if (!quickPreview || quickPreview.detail.trim() !== detail) {
      setQuickError("请先解析并预览命中结果，再决定是否保存")
      return
    }
    if ((quickPreview.explanation || []).length === 0) {
      setQuickError("未识别出可执行条件，请修改描述后重新解析")
      return
    }
    if (quickSaving) return
    setQuickSaving(true)
    setQuickError("")
    setQuickLimit(null)
    try {
      const name = deriveStrategyName(detail, strategies.map((s) => s.name))
      const created = await createStrategy({ name, current_detail: detail })
      const warnings = created.warnings || []
      setQuickDetail("")
      setQuickPreview(null)
      Taro.showToast({
        title: warnings.length > 0 ? "策略已创建（部分内容未识别）" : `策略已创建：${created.name}`,
        icon: "none",
        duration: 2200,
      })
      const list = await listStrategies()
      await applyStrategyList(list, String(created.id))
      void loadMetricSummary()
    } catch (err) {
      const limit = membershipLimitError(err)
      if (limit) {
        setQuickError(limit.message)
        setQuickLimit(limit)
      } else {
        setQuickError(strategyError(err, "创建策略失败，请稍后重试"))
      }
    } finally {
      setQuickSaving(false)
    }
  }

  const onDateTap = (date: string) => {
    if (!strategyKey || date === selectedDate) return
    setSelectedDate(date)
    setPickList(null)
    setPicksError("")
    void loadPicks(Number(strategyKey), date, forwardDays)
  }

  const onForwardDaysChange = (days: 1 | 2 | 3) => {
    if (days === forwardDays) return
    setForwardDays(days)
    if (strategyKey && selectedDate) {
      void loadPicks(Number(strategyKey), selectedDate, days)
    }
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
      await loadTracking(strategyId, { preferredDate: selectedDate, days: forwardDays })
      void loadMetricSummary()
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

  const openHistory = () => {
    const options = marketDateOptions
    const to = selectedDate && options.some((o) => o.date === selectedDate) ? selectedDate : options[0]?.date || ""
    const idx = options.findIndex((o) => o.date === to)
    const fromIdx = idx >= 0 ? Math.min(options.length - 1, idx + 29) : 0
    const from = options[fromIdx]?.date || to
    setHistoryFrom(from)
    setHistoryTo(to)
    setRecoverError("")
    setHistoryOpen(true)
  }

  const onHistoryDatePick = (historyDate: string) => {
    const option = marketDateOptions.find((o) => o.date === historyDate)
    if (!strategyKey) return
    setHistoryOpen(false)
    setSelectedDate(option?.date || historyDate)
    setPickList(null)
    setPicksError("")
    void loadPicks(Number(strategyKey), option?.date || historyDate, forwardDays)
  }

  const onBackfill = async () => {
    const strategyId = Number(strategyKey)
    if (!strategyId) {
      setRecoverError("请先选择策略")
      return
    }
    if (marketDateOptions.length === 0) {
      setRecoverError("暂无可用历史交易日数据")
      return
    }
    if (!historyFrom || !historyTo || !marketDateOptions.some((o) => o.date === historyFrom) || !marketDateOptions.some((o) => o.date === historyTo)) {
      setRecoverError("请选择有历史数据的交易日")
      return
    }
    if (historyFrom > historyTo) {
      setRecoverError("开始日期不能晚于结束日期")
      return
    }
    setRecoverSubmitting(true)
    setRecoverError("")
    try {
      const job = await createScreeningJob(historyFrom, historyTo, [strategyId])
      setRecoverJob(job)
      setRecoverStatusText(jobStatusLabel(job.status))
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

  const onCancelBackfill = async () => {
    if (!recoverJob) return
    try {
      const next = await cancelScreeningJob(recoverJob.id)
      setRecoverJob(next)
      setRecoverStatusText(jobStatusLabel(next.status))
      showErrorToast("已取消补齐任务")
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        showErrorToast(getErrorMessage(err, "取消任务失败"))
      }
    }
  }

  const openManage = () => {
    setHistoryOpen(false)
    setManageOpen(true)
    setManageMode("list")
    setManageError("")
    setManageLimit(null)
    setManageEditingId(0)
  }

  const closeManage = () => {
    setManageOpen(false)
    setManageMode("list")
    setManageError("")
    setManageLimit(null)
  }

  const openManageForm = (item: Strategy | null) => {
    setManageMode("form")
    setManageEditingId(item ? item.id : 0)
    setManageName(item ? item.name : "")
    setManageDetail(item ? item.current_detail : "")
    setManageError("")
    setManageLimit(null)
  }

  const onManageSave = async () => {
    const name = manageName.trim()
    const detail = manageDetail.trim()
    if (!name) {
      setManageError("请输入策略名称")
      return
    }
    if (!detail) {
      setManageError("请输入策略条件描述")
      return
    }
    if (manageSaving) return
    setManageSaving(true)
    setManageError("")
    setManageLimit(null)
    try {
      let createdId = 0
      if (manageEditingId > 0) {
        await updateStrategy(manageEditingId, { name, current_detail: detail })
        showErrorToast("策略已更新")
      } else {
        const created = await createStrategy({ name, current_detail: detail })
        createdId = created.id
        const warnings = created.warnings || []
        showErrorToast(warnings.length > 0 ? "策略已创建（部分内容未识别）" : "策略已创建")
      }
      const list = await listStrategies()
      const targetId = manageEditingId > 0 ? strategyKey : String(createdId)
      await applyStrategyList(list, targetId)
      void loadMetricSummary()
      setManageMode("list")
      setManageEditingId(0)
    } catch (err) {
      const limit = membershipLimitError(err)
      if (limit) {
        setManageError(limit.message)
        setManageLimit(limit)
      } else {
        setManageError(strategyError(err, "保存策略失败"))
      }
    } finally {
      setManageSaving(false)
    }
  }

  const onManageToggle = async (item: Strategy) => {
    if (manageTogglingId) return
    setManageTogglingId(item.id)
    setManageError("")
    try {
      await setStrategyActive(item.id, !item.is_active)
      showErrorToast(!item.is_active ? "策略已启用" : "策略已停用")
      const list = await listStrategies()
      await applyStrategyList(list, strategyKey)
      void loadMetricSummary()
    } catch (err) {
      setManageError(strategyError(err, "更新策略状态失败"))
    } finally {
      setManageTogglingId(0)
    }
  }

  const onManageDelete = (item: Strategy) => {
    Taro.showModal({
      title: "删除策略",
      content: `确认删除「${item.name}」？关联指标与命中池快照会一起删除，且不可恢复。`,
      confirmText: "删除",
      confirmColor: "#dc2626",
      success: (res) => {
        if (!res.confirm) return
        deleteStrategy(item.id)
          .then(async () => {
            showErrorToast("策略已删除")
            const list = await listStrategies()
            const nextKey = String(item.id) === strategyKey ? "" : strategyKey
            await applyStrategyList(list, nextKey)
            void loadMetricSummary()
            if (manageEditingId === item.id) {
              setManageMode("list")
              setManageEditingId(0)
            }
          })
          .catch((err) => setManageError(strategyError(err, "删除策略失败")))
      },
    })
  }


  const pickViews = (pickList?.picks || []).map(mapPick)
  const visiblePicks = pickViews.slice(0, visiblePickCount)
  const criteriaChips = (pickList?.funnel || []).map((step: FunnelStep, idx: number) => ({
    key: `${step.field}-${idx}`,
    text: step.explain || `${step.field} ${step.op}`,
    count: step.count,
  }))
  const strategyOptions = strategies.map((s) => ({
    value: String(s.id),
    label: s.is_active ? s.name : `${s.name}（停用）`,
  }))

  const openMetricHistory = (item: StrategyMetric) => {
    if (!item.strategy_id) {
      showErrorToast("该指标缺少策略信息")
      return
    }
    Taro.navigateTo({
      url: `/pages/strategy-metrics/index?strategy_id=${item.strategy_id}&name=${encodeURIComponent(item.strategy_name || "")}`,
    })
  }

  const loadMorePicks = () => {
    if (visiblePickCount < pickViews.length) {
      setVisiblePickCount((n) => Math.min(pickViews.length, n + 10))
    }
  }

  const pickCards = visiblePicks.map((item) => {
    const expanded = expandedCode === item.code
    return (
      <View className={`gl-pick-card ${expanded ? "selected" : ""}`} key={item.code}>
        <View className="gl-pick-head" onClick={() => setExpandedCode(expanded ? "" : item.code)}>
          <View className="gl-pick-title">
            <View className="gl-row">
              <Text className="gl-pick-code gl-mono">{item.code}</Text>
              <Text className="gl-pick-name">{item.name}</Text>
            </View>
          </View>
          <View className="gl-pick-quote">
            <Text className="gl-pick-close">{item.closeText}</Text>
            <Text className={`gl-pick-pct ${item.pctClass}`}>{item.pctText}</Text>
          </View>
        </View>
        <View className="gl-pick-meta">
          <Text className={`gl-badge ${item.statusClass}`}>{item.statusText}</Text>
          {item.consecutiveText !== "—" ? <Text className="gl-badge neutral gl-mono">{item.consecutiveText}</Text> : null}
          <Text className="gl-badge neutral">{item.boardText}</Text>
        </View>
        <View className="gl-pick-forward">
          <Text>后续表现</Text>
          {item.forwardCells.length > 0 ? (
            <View className="gl-forward-grid">
              {item.forwardCells.map((f) => (
                <View className="gl-forward-item" key={f.key}>
                  <Text className="gl-forward-date">{f.date.slice(5)}</Text>
                  <Text className={`gl-forward-pct ${f.pctClass}`}>{f.pctText}</Text>
                  <Text className="gl-forward-close">{f.closeText}</Text>
                </View>
              ))}
            </View>
          ) : (
            <View className="gl-pick-forward-empty">暂无后续行情数据</View>
          )}
        </View>
        {expanded ? (
          <View className="gl-pick-detail">
            <View className="gl-pick-expand-meta">
              <View>
                <Text className="gl-pick-meta-item-label">振幅</Text>
                <Text className="gl-pick-meta-item-value gl-mono">{item.amplitudeText}</Text>
              </View>
              <View>
                <Text className="gl-pick-meta-item-label">自由流通市值</Text>
                <Text className="gl-pick-meta-item-value gl-mono">{item.mktcapText}</Text>
              </View>
              <View>
                <Text className="gl-pick-meta-item-label">连板</Text>
                <Text className="gl-pick-meta-item-value gl-mono">{item.consecutiveText}</Text>
              </View>
              <View>
                <Text className="gl-pick-meta-item-label">板块</Text>
                <Text className="gl-pick-meta-item-value">{item.boardText}</Text>
              </View>
            </View>
            <View
              className="gl-pick-expand-action"
              onClick={() => Taro.navigateTo({ url: `/pages/stock-detail/index?code=${encodeURIComponent(item.code)}&date=${encodeURIComponent(pickList?.date || selectedDate)}` })}
            >
              查看个股行情 →
            </View>
          </View>
        ) : (
          <View className="gl-pick-expand-hint" onClick={() => setExpandedCode(item.code)}>展开更多参数 ▾</View>
        )}
      </View>
    )
  })

  return (
    <PageShell dock current="strategy" fab>
      {bootError ? <View className="gl-field-error">{bootError}</View> : null}
      {limitNotice ? (
        <View className="gl-limit-banner" onClick={() => Taro.navigateTo({ url: "/pages/membership/index" })}>
          <Text className="gl-limit-banner-text">{limitNotice}</Text>
          <Text className="gl-limit-banner-action">会员中心 →</Text>
        </View>
      ) : null}

      <View className="gl-card gl-quick-card">
        <View className="gl-section-head">
          <Text className="gl-section-title">一句话配置策略</Text>
          <View className="gl-quick-help" onClick={() => Taro.navigateTo({ url: "/pages/contact/index" })}>
            <Text className="gl-quick-help-text">查询条件不存在？</Text>
            <Text className="gl-quick-help-link">联系我们尽快补充</Text>
          </View>
        </View>
        <Textarea
          className="gl-textarea gl-quick-textarea"
          value={quickDetail}
          placeholder="输入选股条件"
          placeholderClass="gl-placeholder"
          maxlength={2000}
          onInput={(e) => {
            setQuickDetail(e.detail.value)
            setQuickError("")
            if (quickPreview) setQuickPreview(null)
          }}
        />
        {quickError ? <View className="gl-field-error">{quickError}</View> : null}
        {quickLimit ? (
          <View className="gl-limit-cta" onClick={() => Taro.navigateTo({ url: "/pages/membership/index" })}>
            查看会员权益与额度 →
          </View>
        ) : null}
        <Button className="gl-btn gl-quick-parse-btn" loading={quickParsing} disabled={quickParsing || quickSaving} onClick={() => void onQuickPreview()}>
          解析并预览命中
        </Button>
        {quickPreview ? (() => {
          const preview = quickPreview.preview
          const computed = preview.status === "computed"
          const explanation = quickPreview.explanation || []
          const warnings = quickPreview.warnings || []
          const hasConditions = explanation.length > 0
          const previewPicks = preview.picks || []
          const funnel = preview.funnel || []
          const conditionChips = computed && funnel.length > 0
            ? funnel.map((step, idx) => ({
                key: `${step.field}-${idx}`,
                text: step.explain || explanation[idx] || `${step.field} ${step.op}`,
                count: step.count,
              }))
            : explanation.map((text, idx) => ({ key: `cond-${idx}`, text, count: null as number | null }))
          const headSummary = computed
            ? `命中 ${preview.total_picks} · 涨停 ${preview.limit_up_count} · 炸板 ${preview.failed_limit_count}`
            : (preview.message || "暂未试算")
          return (
            <View className="gl-preview-box">
              <View className="gl-preview-head" onClick={() => setPreviewExpanded((v) => !v)}>
                <View className="gl-grow">
                  <Text className="gl-preview-title">命中预览</Text>
                  <Text className="gl-caption gl-mono gl-preview-head-meta">
                    {preview.date || quickPreview.date || "—"} · {headSummary}
                  </Text>
                </View>
                <Text className="gl-preview-toggle">{previewExpanded ? "收起 ▴" : "展开 ▾"}</Text>
              </View>
              {previewExpanded ? (
                <>
                  {warnings.length > 0 ? (
                    <View className="gl-preview-warning">
                      未识别：{warnings.map((w) => w.replace(/^未识别：/, "")).join("；")}
                    </View>
                  ) : null}
                  {!hasConditions ? (
                    <View className="gl-preview-warning">未识别出任何可执行条件，请修改描述后重新解析。</View>
                  ) : null}
                  {conditionChips.length > 0 ? (
                    <View className="gl-criteria-chips">
                      {conditionChips.map((chip) => (
                        <View className="gl-criteria-chip" key={chip.key}>
                          <Text>{chip.text}</Text>
                          {chip.count !== null ? <Text className="gl-criteria-chip-count gl-mono">{chip.count}</Text> : null}
                        </View>
                      ))}
                    </View>
                  ) : null}
                  {computed ? (
                    <>
                      <View className="gl-grid-3 gl-mt-16">
                        <View className="gl-stat">
                          <View className="gl-stat-label">命中</View>
                          <View className="gl-stat-value">{preview.total_picks}</View>
                        </View>
                        <View className="gl-stat">
                          <View className="gl-stat-label">涨停</View>
                          <View className="gl-stat-value" style={{ color: "var(--up)" }}>{preview.limit_up_count}</View>
                        </View>
                        <View className="gl-stat">
                          <View className="gl-stat-label">炸板</View>
                          <View className="gl-stat-value" style={{ color: "var(--warn)" }}>{preview.failed_limit_count}</View>
                        </View>
                      </View>
                      {previewPicks.length > 0 ? (() => {
                        const rows = previewPicks.map((pick) => {
                          const pct = pick.pct_chg
                          const pctClass = pct > 0 ? "gl-up" : pct < 0 ? "gl-down" : "gl-muted"
                          return (
                            <View className="gl-preview-pick-row" key={pick.code}>
                              <Text className="gl-quote-code gl-mono">{pick.code}</Text>
                              <Text className="gl-preview-pick-name">{pick.name}</Text>
                              <Text className={`gl-preview-pick-pct ${pctClass}`}>
                                {pct >= 0 ? "+" : ""}{pct.toFixed(2)}%
                              </Text>
                            </View>
                          )
                        })
                        return (
                          <>
                            <View className="gl-preview-picks-head">
                              <Text>命中样本</Text>
                              <Text className="gl-caption gl-mono">
                                {previewPicks.length < preview.total_picks
                                  ? `显示前 ${previewPicks.length} / 共 ${preview.total_picks} 只`
                                  : `共 ${preview.total_picks} 只`}
                              </Text>
                            </View>
                            {previewPicks.length > 6 ? (
                              <ScrollView scrollY className="gl-preview-picks-scroll">
                                <View className="gl-preview-picks">{rows}</View>
                              </ScrollView>
                            ) : (
                              <View className="gl-preview-picks">{rows}</View>
                            )}
                          </>
                        )
                      })() : (
                        <View className="gl-empty-line">当日无命中股票</View>
                      )}
                    </>
                  ) : (
                    <View className="gl-caption gl-mt-16">{preview.message || "暂未试算，仅展示解析出的条件。"}</View>
                  )}
                </>
              ) : null}
              <View className="gl-preview-save">
                <Text className="gl-caption">
                  确认命中结果后再保存为「{deriveStrategyName(quickDetail.trim(), strategies.map((s) => s.name))}」，保存后可在策略管理中修改名称与条件。
                </Text>
                <Button
                  className="gl-btn"
                  loading={quickSaving}
                  disabled={quickSaving || quickParsing || !hasConditions}
                  onClick={() => void onQuickSave()}
                >
                  保存为新策略
                </Button>
              </View>
            </View>
          )
        })() : null}
      </View>

      <View className="gl-card">
        <View className="gl-section-head gl-summary-head">
          <Text className="gl-section-title">策略指标</Text>
          <View className="gl-row">
            <Text className="gl-section-note gl-mono">{summaryDate || "—"}</Text>
            <Text className="gl-manage-link" onClick={openManage}>策略管理 →</Text>
          </View>
        </View>
        {summaryLoading && summaryMetrics.length === 0 ? (
          <View className="gl-empty-line">正在读取策略指标…</View>
        ) : summaryMetrics.length === 0 ? (
          <View className="gl-state compact">
            <View className="gl-state-title">暂无策略指标</View>
            <View className="gl-state-desc">创建策略并完成一次盘后计算后，这里会展示策略表现。</View>
          </View>
        ) : (
          <ScrollView scrollX className="gl-metric-strip">
            <View className="gl-metric-strip-inner">
              {summaryMetrics.map((item) => {
                const seal = Math.max(0, Math.min(100, Math.round(item.seal_rate * 100)))
                return (
                  <View className="gl-strategy-metric-card" key={item.id} onClick={() => openMetricHistory(item)}>
                    <View className="gl-strategy-metric-head">
                      <Text className="gl-strategy-metric-name">{item.strategy_name}</Text>
                      <View className="gl-row">
                        <Text className="gl-badge neutral">{item.source === "manual" ? "手动" : "自动"}</Text>
                        <Text className="gl-metric-card-arrow">›</Text>
                      </View>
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
                    <View className="gl-progress-rail"><View className="gl-progress-fill" style={{ width: `${seal}%` }} /></View>
                    <View className="gl-strategy-metric-foot">
                      <Text>封板率 {(item.seal_rate * 100).toFixed(1)}%</Text>
                      <Text>炸板率 {(item.break_rate * 100).toFixed(1)}%</Text>
                    </View>
                  </View>
                )
              })}
            </View>
          </ScrollView>
        )}
      </View>

      {selectedStrategy ? (
        <>
          <View className="gl-card">
            <View className="gl-section-head">
              <Text className="gl-section-title">追踪快照</Text>
              <Text className="gl-section-note gl-mono">{selectedDate || "—"}</Text>
            </View>
            <View className="gl-strategy-toolbar">
              <Text className="gl-label">交易策略</Text>
              <View className="gl-strategy-picker-wrap">
                <SelectDropdown
                  value={strategyKey}
                  options={strategyOptions}
                  onChange={onSelectStrategy}
                  triggerClassName="gl-strategy-dropdown"
                  placeholder="选择策略"
                />
              </View>
              <DateSheetPicker
                value={selectedDate}
                options={pickDateOptions}
                onChange={onDateTap}
                placeholder="日期"
                title="选择快照日期"
                emptyText="暂无命中池快照"
                disabled={pickDays.length === 0}
              />
            </View>
            {metaError ? (
              <View className="gl-state compact">
                <View className="gl-state-title">快照加载失败</View>
                <View className="gl-state-desc">{metaError}</View>
                <View className="gl-state-action" onClick={() => void loadTracking(Number(strategyKey), { days: forwardDays })}>重试</View>
              </View>
            ) : (
              <>
                {loadingMeta && pickDays.length === 0 ? (
                  <View className="gl-empty-line">正在读取快照日期…</View>
                ) : pickDays.length === 0 ? (
                  <View className="gl-state compact">
                    <View className="gl-state-title">暂无命中池快照</View>
                    <View className="gl-state-desc">可使用「历史」补齐历史快照，或点「重算当日」生成。</View>
                  </View>
                ) : null}
                <View className="gl-track-controls">
                  <View className="gl-forward-tabs">
                    <Text className="gl-track-tabs-label">后续</Text>
                    {([1, 2, 3] as const).map((n) => (
                      <View
                        key={n}
                        className={`gl-forward-tab ${forwardDays === n ? "active" : ""}`}
                        onClick={() => onForwardDaysChange(n)}
                      >
                        {n === 1 ? "次日" : `${n}日`}
                      </View>
                    ))}
                  </View>
                  <Button className="gl-btn secondary small" onClick={openHistory}>历史</Button>
                  <Button className="gl-btn small" loading={recomputing} disabled={recomputing || !selectedDate} onClick={() => void onRecompute()}>重算当日</Button>
                </View>

                {selectedDate ? (
                  loadingPicks ? (
                    <View className="gl-state compact">
                      <View className="gl-state-title">正在读取命中池快照…</View>
                    </View>
                  ) : picksError ? (
                    <View className="gl-state compact">
                      <View className="gl-state-title">快照加载失败</View>
                      <View className="gl-state-desc">{picksError}</View>
                      <View className="gl-state-action" onClick={() => void loadPicks(Number(strategyKey), selectedDate, forwardDays)}>重试</View>
                    </View>
                  ) : pickList ? (
                    <>
                      <View className="gl-snapshot-status">
                        <Text className={`gl-badge ${pickList.has_snapshot ? (pickList.stale ? "warning" : "neutral") : "neutral"}`}>
                          {pickList.has_snapshot ? (pickList.stale ? "旧版本快照" : "当前版本快照") : "暂无快照"}
                        </Text>
                        {pickList.has_snapshot ? <Text className="gl-badge neutral gl-mono">修订 #{pickList.strategy_revision_id || 0}</Text> : null}
                        {pickList.snapshot_at ? <Text className="gl-caption gl-mono">{formatShortDateTime(pickList.snapshot_at)}</Text> : null}
                        {pickList.metric_source === "manual" && pickList.total > 0 && pickList.metric_total !== pickList.total ? (
                          <Text className="gl-badge warning">手动指标 {pickList.metric_total}</Text>
                        ) : null}
                      </View>
                      {pickList.has_snapshot && pickList.stale ? (
                        <View className="gl-foot-note" style={{ color: "var(--warn)" }}>
                          当前策略已更新至修订 #{pickList.latest_revision_id || 0}，该日仍为旧版本快照；可点「重算当日」或补齐历史。
                        </View>
                      ) : null}
                      <View className="gl-grid-3 gl-mt-16">
                        <View className="gl-stat">
                          <View className="gl-stat-label">命中</View>
                          <View className="gl-stat-value">{pickList.total}</View>
                        </View>
                        <View className="gl-stat">
                          <View className="gl-stat-label">涨停</View>
                          <View className="gl-stat-value" style={{ color: "var(--up)" }}>{pickList.limit_up}</View>
                        </View>
                        <View className="gl-stat">
                          <View className="gl-stat-label">炸板</View>
                          <View className="gl-stat-value" style={{ color: "var(--warn)" }}>{pickList.failed_limit}</View>
                        </View>
                      </View>
                      <View className="gl-criteria">
                        <View className="gl-criteria-toggle" onClick={() => setCriteriaOpen((v) => !v)}>
                          <Text>筛选依据</Text>
                          <Text className="gl-caption">{criteriaOpen ? "收起 ▴" : `展开 ▾${criteriaChips.length > 0 ? ` · ${criteriaChips.length} 项` : ""}`}</Text>
                        </View>
                        {criteriaOpen ? (
                          <View className="gl-criteria-box">
                            {pickList.detail ? <Text className="gl-criteria-detail">{pickList.detail}</Text> : null}
                            {criteriaChips.length > 0 ? (
                              <View className="gl-criteria-chips">
                                {criteriaChips.map((chip) => (
                                  <View className="gl-criteria-chip" key={chip.key}>
                                    <Text>{chip.text}</Text>
                                    <Text className="gl-criteria-chip-count gl-mono">{chip.count}</Text>
                                  </View>
                                ))}
                              </View>
                            ) : null}
                          </View>
                        ) : null}
                      </View>
                    </>
                  ) : null
                ) : null}
              </>
            )}
          </View>

          {selectedDate && pickList && !loadingPicks && !picksError ? (
            <View className="gl-card">
              <View className="gl-section-head">
                <Text className="gl-section-title">命中明细</Text>
                <Text className="gl-section-note">
                  {pickList.has_snapshot
                    ? visiblePicks.length < pickViews.length
                      ? `已展示 ${visiblePicks.length} / ${pickList.total} 只`
                      : `${pickList.total} 只`
                    : "暂无快照"}
                </Text>
              </View>
              {!pickList.has_snapshot ? (
                <View className="gl-state compact">
                  <View className="gl-state-title">该日尚未筛选</View>
                  <View className="gl-state-desc">快照尚未生成，可点「重算当日」生成或通过历史补齐。</View>
                </View>
              ) : pickViews.length === 0 ? (
                <View className="gl-state compact">
                  <View className="gl-state-title">当日筛选命中 0 只</View>
                  <View className="gl-state-desc">该日快照有效，没有股票同时通过全部条件。</View>
                </View>
              ) : (
                <>
                  {pickViews.length > 2 ? (
                    <ScrollView
                      scrollY
                      key={`${strategyKey}-${selectedDate}-${pickList.date || ""}`}
                      className="gl-pick-scroll"
                      lowerThreshold={120}
                      onScrollToLower={loadMorePicks}
                    >
                      <View className="gl-pick-list">{pickCards}</View>
                      <View className="gl-pick-scroll-foot">
                        <Text className="gl-caption">
                          {visiblePicks.length < pickViews.length
                            ? `继续下滑自动加载更多 · 已展示 ${visiblePicks.length} / ${pickViews.length} 只`
                            : `已展示全部 ${pickViews.length} 只`}
                        </Text>
                      </View>
                    </ScrollView>
                  ) : (
                    <View className="gl-pick-list">{pickCards}</View>
                  )}
                </>
              )}
            </View>
          ) : null}
        </>
      ) : null}

      {historyOpen ? (
        <View className="gl-mask" onClick={() => setHistoryOpen(false)}>
          <View className="gl-sheet gl-history-sheet" onClick={(e) => e.stopPropagation()}>
            <View className="gl-sheet-handle" />
            <View className="gl-sheet-head">
              <View className="gl-sheet-head-main">
                <View className="gl-sheet-title">历史快照</View>
                <View className="gl-sheet-sub">选择区间查看每日命中与版本，缺失或旧版本可一次补齐</View>
              </View>
              <View className="gl-sheet-close" onClick={() => setHistoryOpen(false)}>关闭</View>
            </View>
            <View className="gl-history-range">
              <View>
                <Text className="gl-label">开始日期</Text>
                <Picker
                  mode="date"
                  value={historyFrom || marketDateOptions[0]?.date || ""}
                  onChange={(e) => setHistoryFrom(snapAvailableDate(e.detail.value, marketDateOptions))}
                >
                  <View className="gl-history-picker gl-mono">{historyFrom || "选择日期"}</View>
                </Picker>
              </View>
              <View>
                <Text className="gl-label">结束日期</Text>
                <Picker
                  mode="date"
                  value={historyTo || marketDateOptions[0]?.date || ""}
                  onChange={(e) => setHistoryTo(snapAvailableDate(e.detail.value, marketDateOptions))}
                >
                  <View className="gl-history-picker gl-mono">{historyTo || "选择日期"}</View>
                </Picker>
              </View>
            </View>
            <View className="gl-history-summary">
              <Text>当前版本 {historyStats.current} 天</Text>
              <Text style={{ color: "var(--warn)" }}>旧版本/待重算 {historyStats.stale} 天</Text>
              <Text>未计算 {historyStats.missing} 天</Text>
            </View>
            <View className="gl-history-actions">
              <Button className="gl-btn small" loading={recoverSubmitting} disabled={recoverSubmitting} onClick={() => void onBackfill()}>
                补齐历史
              </Button>
              {recoverJob ? <Text className="gl-caption gl-mono">{recoverJob.done_days}/{recoverJob.total_days} 天{recoverJob.skipped_days > 0 ? ` · 跳过 ${recoverJob.skipped_days}` : ""} · {recoverStatusText}</Text> : null}
            </View>
            {recoverError ? <View className="gl-field-error">{recoverError}</View> : null}
            {recoverJob ? (
              <View className="gl-job-card">
                <View className="gl-row gl-between">
                  <Text className="gl-section-title">补齐任务 #{recoverJob.id}</Text>
                  <Text className={`gl-badge ${recoverJob.status === "success" || recoverJob.status === "partial" ? "neutral" : recoverJob.status === "failed" ? "error" : recoverJob.status === "cancelled" ? "warning" : "info"}`}>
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
                {recoverJob.status === "pending" || recoverJob.status === "running" ? (
                  <View className="gl-job-actions">
                    <Button className="gl-btn ghost" style={{ color: "var(--danger)" }} onClick={() => void onCancelBackfill()}>取消任务</Button>
                  </View>
                ) : null}
              </View>
            ) : null}
            <ScrollView scrollY className="gl-history-list">
              {historyDays.length === 0 ? (
                <View className="gl-empty-line">选择区间后显示交易日</View>
              ) : (
                historyDays.map((day) => {
                  const stat = pickDaysMap.get(day)
                  return (
                    <View className="gl-history-row" key={day} onClick={() => onHistoryDatePick(day)}>
                      <Text className="gl-history-row-date">{day}</Text>
                      <View className="gl-history-row-meta">
                        <Text className="gl-history-row-nums">命中 {stat ? stat.total : "—"} · 涨停 {stat ? stat.limit_up : "—"}</Text>
                        {stat ? (
                          stat.stale ? (
                            <Text className="gl-history-version-stale">旧版 #{stat.strategy_revision_id || 0}</Text>
                          ) : (
                            <Text className="gl-history-version-current">当前 #{stat.strategy_revision_id || 0}</Text>
                          )
                        ) : (
                          <Text className="gl-history-version-missing">未计算</Text>
                        )}
                      </View>
                    </View>
                  )
                })
              )}
            </ScrollView>
          </View>
        </View>
      ) : null}

      {manageOpen ? (
        <View className="gl-mask" onClick={closeManage}>
          <View className="gl-sheet gl-manage-sheet" onClick={(e) => e.stopPropagation()}>
            <View className="gl-sheet-handle" />
            <View className="gl-sheet-head">
              <View className="gl-sheet-head-main">
                <View className="gl-sheet-title">{manageMode === "form" ? (manageEditingId > 0 ? "编辑策略" : "新建策略") : "策略管理"}</View>
                <View className="gl-sheet-sub">{manageMode === "form" ? "名称与自然语言条件" : "编辑、启停或删除交易策略"}</View>
              </View>
              <View className="gl-sheet-close" onClick={closeManage}>关闭</View>
            </View>
            {manageError ? <View className="gl-field-error">{manageError}</View> : null}
            {manageLimit ? (
              <View className="gl-limit-cta" onClick={() => Taro.navigateTo({ url: "/pages/membership/index" })}>
                查看会员权益与额度 →
              </View>
            ) : null}
            {manageMode === "list" ? (
              <>
                <View className="gl-row gl-between gl-mt-16">
                  <Text className="gl-caption">{strategies.length} 个策略</Text>
                  <Button className="gl-btn secondary small" onClick={() => openManageForm(null)}>＋ 新建策略</Button>
                </View>
                {strategies.length === 0 ? (
                  <View className="gl-state compact">
                    <View className="gl-state-title">还没有交易策略</View>
                    <View className="gl-state-desc">可点击上方新建策略，或关闭抽屉后用一句话配置。</View>
                  </View>
                ) : (
                  <View className="gl-manage-list">
                    {strategies.map((item) => (
                      <View className="gl-strategy-item" key={item.id}>
                        <View className="gl-strategy-title-row">
                          <View className="gl-grow">
                            <Text className="gl-strategy-name">{item.name}</Text>
                            <View className="gl-strategy-detail">{item.current_detail}</View>
                          </View>
                          <Text className={`gl-badge ${item.is_active ? "info" : "neutral"}`}>{item.is_active ? "启用中" : "已停用"}</Text>
                        </View>
                        <View className="gl-strategy-actions">
                          <Button className="gl-btn secondary small" onClick={() => openManageForm(item)}>编辑</Button>
                          <Button
                            className="gl-btn secondary small"
                            loading={manageTogglingId === item.id}
                            disabled={!!manageTogglingId}
                            onClick={() => void onManageToggle(item)}
                          >
                            {item.is_active ? "停用" : "启用"}
                          </Button>
                          <Button className="gl-btn ghost" style={{ color: "var(--danger)" }} onClick={() => onManageDelete(item)}>删除</Button>
                          <Text className="gl-strategy-time gl-mono" style={{ marginLeft: "auto" }}>{formatDateTime(item.updated_at)}</Text>
                        </View>
                      </View>
                    ))}
                  </View>
                )}
              </>
            ) : (
              <>
                <View className="gl-field gl-mt-16">
                  <Text className="gl-label">策略名称</Text>
                  <Input
                    className="gl-input"
                    value={manageName}
                    placeholder="输入策略名称"
                    placeholderClass="gl-placeholder"
                    maxlength={60}
                    onInput={(e) => { setManageName(e.detail.value); setManageError("") }}
                  />
                </View>
                <View className="gl-field">
                  <Text className="gl-label">条件描述</Text>
                  <Textarea
                    className="gl-textarea"
                    value={manageDetail}
                    placeholder="输入策略条件描述"
                    placeholderClass="gl-placeholder"
                    maxlength={2000}
                    onInput={(e) => { setManageDetail(e.detail.value); setManageError("") }}
                  />
                </View>
                <View className="gl-form-actions">
                  <Button
                    className="gl-btn secondary"
                    disabled={manageSaving}
                    onClick={() => {
                      if (manageEditingId > 0) setManageMode("list")
                      else closeManage()
                      setManageError("")
                      setManageLimit(null)
                    }}
                  >
                    取消
                  </Button>
                  <Button className="gl-btn" loading={manageSaving} disabled={manageSaving} onClick={() => void onManageSave()}>保存策略</Button>
                </View>
              </>
            )}
          </View>
        </View>
      ) : null}

    </PageShell>
  )
}
