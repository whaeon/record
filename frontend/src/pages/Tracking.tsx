import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { CalendarDays, ChevronDown, History, Loader2, Play, Target } from "lucide-react"
import {
  getStrategyPickDays,
  getStrategyPicks,
  listStrategies,
  runStrategyAutoMetrics,
  type SelectionPickList,
  type SelectionPickDay,
  type Strategy,
  type StrategyParams,
} from "@/api/strategies"
import {
  createScreeningJob,
  getScreeningJob,
  type ScreeningJob,
} from "@/api/screening"
import { DatePicker } from "@/components/date-picker"
import { Select } from "@/components/ui/select"
import { EmptyState } from "@/components/empty-state"
import { ListSkeleton } from "@/components/skeletons"
import { PageHeader } from "@/components/page-header"
import { StockDetailDialog } from "@/components/stock-detail-dialog"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import {
  isTradingDay,
  lastTradingDayOnOrBefore,
  previousTradingDay,
  todayISO,
} from "@/lib/date"
import { toastApiError } from "@/lib/notify"
import { toast } from "sonner"
import { conditionText, explainIR } from "@/lib/strategy-ir"
import { useIRSchema } from "@/hooks/use-ir-schema"
import { cn } from "cn"

const BOARD_LABEL: Record<string, string> = {
  main: "主板",
  gem: "创业板",
  star: "科创板",
  bse: "北交所",
}

const HISTORY_DAYS = 30

// Let other open tabs (the review chart) know auto metrics/snapshots changed so
// they refresh without waiting for a manual page reload.
function notifyMetricsChanged() {
  try {
    window.localStorage.setItem("metrics.refresh", `${Date.now()}:${Math.random()}`)
  } catch {
    // localStorage may be unavailable; the chart still refreshes on focus.
  }
}

function addDaysISO(iso: string, days: number): string {
  const [y, m, d] = iso.split("-").map(Number)
  const dt = new Date(y, m - 1, d + days)
  return `${dt.getFullYear()}-${String(dt.getMonth() + 1).padStart(2, "0")}-${String(
    dt.getDate()
  ).padStart(2, "0")}`
}

function tradingDaysIn(from: string, to: string): string[] {
  const out: string[] = []
  for (let day = from; day <= to; day = addDaysISO(day, 1)) {
    if (isTradingDay(day)) out.push(day)
  }
  return out
}

// criteria renders the snapshot's structured params as readable conditions so
// the page shows exactly how these stocks were screened.
function criteria(p: StrategyParams): string[] {
  const out: string[] = []
  if (p.amplitude_min != null || p.amplitude_max != null) {
    const min = p.amplitude_min != null ? `≥${p.amplitude_min}%` : ""
    const max = p.amplitude_max != null ? `≤${p.amplitude_max}%` : ""
    out.push(`振幅 ${min}${min && max ? " ~ " : ""}${max}`)
  }
  if (p.exclude_st) out.push("排除 ST")
  if (p.exclude_new) out.push("排除次新（上市 < 60 个交易日）")
  if (p.main_board_only) out.push("仅主板")
  if (p.high_over_preclose != null) out.push(`最高价 > 昨收 × ${p.high_over_preclose}`)
  if (p.open_not_limit) out.push("开盘价 ≠ 涨停价")
  if (p.free_float_mktcap_min != null || p.free_float_mktcap_max != null) {
    const min = p.free_float_mktcap_min != null ? `${p.free_float_mktcap_min}` : "不限"
    const max = p.free_float_mktcap_max != null ? `${p.free_float_mktcap_max}` : "不限"
    out.push(`自由流通市值 ${min} ~ ${max} 亿`)
  }
  if (p.max_consecutive != null) out.push(`连板数 < ${p.max_consecutive}`)
  if (p.min_pct != null) out.push(`涨幅 > ${p.min_pct}%`)
  if (p.max_price != null) out.push(`股价 ≤ ${p.max_price} 元`)
  return out
}

function pctTone(pct: number): string {
  if (pct > 0) return "text-error"
  if (pct < 0) return "text-success"
  return "text-muted-foreground"
}

function fmtPrice(v: number): string {
  return v ? v.toFixed(2) : "—"
}

function fmtPct(v: number): string {
  if (!v) return "—"
  return `${v > 0 ? "+" : ""}${v.toFixed(2)}%`
}

function fmtYi(v: number): string {
  return v ? `${v.toFixed(1)} 亿` : "—"
}

export default function TrackingPage() {
  const { schema: irSchema } = useIRSchema()
  const [strategies, setStrategies] = useState<Strategy[]>([])
  const [strategyID, setStrategyID] = useState<number | null>(null)
  const [days, setDays] = useState<SelectionPickDay[]>([])
  const [date, setDate] = useState(lastTradingDayOnOrBefore(todayISO()))
  const [data, setData] = useState<SelectionPickList | null>(null)
  const [loading, setLoading] = useState(true)
  const [loadingPicks, setLoadingPicks] = useState(false)
  const [running, setRunning] = useState(false)
  const [stock, setStock] = useState<{ code: string; date: string } | null>(null)
  const [forwardDays, setForwardDays] = useState(3)
  const [historyOpen, setHistoryOpen] = useState(false)
  const [historyFrom, setHistoryFrom] = useState("")
  const [historyTo, setHistoryTo] = useState("")
  const [job, setJob] = useState<ScreeningJob | null>(null)
  const [startingJob, setStartingJob] = useState(false)
  const [criteriaOpen, setCriteriaOpen] = useState(false)
  const [visiblePickCount, setVisiblePickCount] = useState(12)
  const [expandedPick, setExpandedPick] = useState<string | null>(null)
  // Monotonic request ids: switching strategy/date fires overlapping requests,
  // and a slow earlier response must never overwrite the newer one.
  const daysSeq = useRef(0)
  const picksSeq = useRef(0)

  useEffect(() => {
    listStrategies()
      .then((list) => {
        setStrategies(list)
        if (list.length > 0) {
          setStrategyID((prev) => prev ?? list[0].id)
        }
      })
      .catch((err) => toastApiError(err, "加载策略列表失败"))
      .finally(() => setLoading(false))
  }, [])

  const loadDays = useCallback(async (id: number, from?: string, to?: string) => {
    const seq = (daysSeq.current += 1)
    try {
      const list = await getStrategyPickDays(id, { from, to })
      if (seq !== daysSeq.current) return []
      setDays(list)
      return list
    } catch (err) {
      if (seq === daysSeq.current) toastApiError(err, "加载命中日期失败")
      return []
    }
  }, [])

  const loadPicks = useCallback(async (id: number, d: string) => {
    const seq = (picksSeq.current += 1)
    setLoadingPicks(true)
    try {
      const res = await getStrategyPicks(id, d, forwardDays)
      // Drop responses that belong to an older strategy/date selection.
      if (seq !== picksSeq.current || res.strategy_id !== id) return
      setData(res)
    } catch (err) {
      if (seq !== picksSeq.current) return
      toastApiError(err, "加载命中票快照失败")
      setData(null)
    } finally {
      if (seq === picksSeq.current) setLoadingPicks(false)
    }
  }, [forwardDays])

  // Strategy change: load its snapshot dates and jump to the newest one.
  useEffect(() => {
    if (strategyID == null) return
    let cancelled = false
    // Never keep the previous strategy's snapshot on screen while the new one
    // loads; a slow response for the old strategy is the classic "other
    // strategies still show the first strategy" symptom.
    setData(null)
    void (async () => {
      const list = await loadDays(strategyID)
      if (cancelled) return
      const newest = list[0]?.date
      setDate(newest ?? lastTradingDayOnOrBefore(todayISO()))
    })()
    return () => {
      cancelled = true
    }
  }, [strategyID, loadDays])

  // Date change (or strategy's dates resolved): load the snapshot.
  useEffect(() => {
    if (strategyID == null || !date) return
    void loadPicks(strategyID, date)
  }, [strategyID, date, forwardDays, loadPicks])

  useEffect(() => {
    setVisiblePickCount(12)
    setExpandedPick(null)
  }, [strategyID, date])

  useEffect(() => {
    setVisiblePickCount(12)
    setExpandedPick(null)
  }, [data?.date])

  const strategy = useMemo(
    () => strategies.find((s) => s.id === strategyID),
    [strategies, strategyID]
  )

  // Snapshot version state comes from the backend metadata: it covers zero-hit
  // days too (funnel row) and compares revision + IR fingerprint, not just the
  // rendered condition list.
  const snapshotStale = Boolean(data?.has_snapshot && data?.stale)

  const historyDays = useMemo(
    () => (historyFrom && historyTo ? tradingDaysIn(historyFrom, historyTo) : []),
    [historyFrom, historyTo]
  )
  const dayStats = useMemo(() => {
    const map = new Map<string, SelectionPickDay>()
    for (const d of days) map.set(d.date, d)
    return map
  }, [days])
  const historySummary = useMemo(() => {
    let current = 0
    let stale = 0
    let missing = 0
    for (const day of historyDays) {
      const stat = dayStats.get(day)
      if (!stat) missing += 1
      else if (stat.stale) stale += 1
      else current += 1
    }
    return { current, stale, missing }
  }, [historyDays, dayStats])

  function openHistory() {
    const to = lastTradingDayOnOrBefore(todayISO())
    let from = to
    for (let i = 1; i < HISTORY_DAYS; i += 1) {
      from = previousTradingDay(from)
    }
    setHistoryFrom(from)
    setHistoryTo(to)
    setHistoryOpen(true)
    if (strategyID != null) void loadDays(strategyID, from, to)
  }

  async function startBackfill() {
    if (strategyID == null || !historyFrom || !historyTo) return
    setStartingJob(true)
    try {
      const created = await createScreeningJob(historyFrom, historyTo, [strategyID])
      setJob(created)
      toast.success(`已开始补齐 ${historyFrom} ~ ${historyTo} 的筛选结果`)
      void pollJob(created.id)
    } catch (err) {
      toastApiError(err, "启动补齐失败")
    } finally {
      setStartingJob(false)
    }
  }

  async function pollJob(id: number) {
    for (let i = 0; i < 900; i += 1) {
      await new Promise((r) => setTimeout(r, 2000))
      try {
        const cur = await getScreeningJob(id)
        setJob(cur)
        if (!["pending", "running"].includes(cur.status)) {
          if (strategyID != null) {
            await loadDays(strategyID, historyFrom, historyTo)
            await loadPicks(strategyID, date)
          }
          notifyMetricsChanged()
          toast.success(`补齐结束：${cur.status}（完成 ${cur.done_days}/${cur.total_days} 天）`)
          return
        }
      } catch {
        return
      }
    }
  }

  async function runSelection() {
    if (strategyID == null) return
    setRunning(true)
    try {
      await runStrategyAutoMetrics(strategyID, date)
      toast.success(`已按「${strategy?.name ?? strategyID}」重算 ${date} 的选股与命中票快照`)
      notifyMetricsChanged()
      await loadDays(strategyID)
      await loadPicks(strategyID, date)
    } catch (err) {
      toastApiError(err, "重算失败（需要该日数据齐全）")
    } finally {
      setRunning(false)
    }
  }

  if (loading) {
    return (
      <div className="space-y-4">
        <ListSkeleton rows={6} />
      </div>
    )
  }

  if (strategies.length === 0) {
    return (
      <div className="min-h-0 flex-1 space-y-4 overflow-y-auto">
        <PageHeader
          icon={Target}
          title="策略追踪"
          description="查看每个策略在指定交易日的命中票、筛选依据与快照时点说明。"
        />
        <EmptyState
          icon={Target}
          title="还没有策略"
          description="先在「策略回顾」页创建策略，盘后数据齐全时系统会自动筛选并保存命中票快照。"
        />
      </div>
    )
  }

  return (
    <div className="flex min-h-0 min-w-0 flex-1 flex-col gap-4 overflow-hidden max-md:flex-none max-md:gap-3 max-md:overflow-visible">
      <PageHeader
        icon={Target}
        title="策略追踪"
        description="查看每个策略在指定交易日的命中票、筛选依据与快照时点说明。"
        className="shrink-0"
      />

      <p className="hidden shrink-0 rounded-[16px] border border-border bg-[var(--ui-surface-subtle)] px-3 py-2 text-[13px] text-muted-foreground md:block">
        {strategy ? (
          <>
            <span className="font-medium text-foreground">{strategy.name}</span>
            {" · "}
            <span className="line-clamp-2">
              {data?.detail || strategy.current_detail}
            </span>
            {data?.detail ? (
              <span className="ml-1 text-[11px]">（快照时点说明）</span>
            ) : null}
          </>
        ) : null}
      </p>

      {data && (data.has_snapshot || data.total > 0) ? (
        <div className="shrink-0 rounded-[18px] border border-border bg-[var(--gx-glass-soft-bg)] px-3 py-2.5 backdrop-blur-xl max-md:px-2.5 max-md:py-2">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-xs font-medium">筛选依据</span>
            <span className="text-[11px] text-muted-foreground">
              快照时点参数 · 策略修订 #{data.strategy_revision_id || 0}
              {data.snapshot_at
                ? ` · 快照于 ${data.snapshot_at.replace("T", " ").slice(0, 16)}`
                : ""}
            </span>
            {snapshotStale ? (
              <span className="text-[11px] text-warning">
                当前策略已更新到修订 #{data.latest_revision_id || 0}，该日仍是旧版本快照（修订 #
                {data.strategy_revision_id || 0}）；点「重算当日」或「补齐历史」重算
              </span>
            ) : data.has_snapshot ? (
              <span className="text-[11px] text-success">
                当前版本快照
              </span>
            ) : null}
            <button
              type="button"
              onClick={() => setCriteriaOpen((v) => !v)}
              className="ml-auto inline-flex items-center gap-0.5 rounded-md px-1.5 py-1 text-[11px] text-muted-foreground md:hidden"
              aria-expanded={criteriaOpen}
            >
              {criteriaOpen ? "收起" : "展开"}
              <ChevronDown className={cn("size-3 transition-transform", criteriaOpen && "rotate-180")} />
            </button>
          </div>
          <div className={cn("md:block", !criteriaOpen && "max-md:hidden")}>
          <div className="mt-1.5 flex flex-wrap gap-1.5">
            {data.funnel && data.funnel.length > 0
              ? data.funnel.map((step, i) => (
                  <span
                    key={`${step.field}-${i}`}
                    className="inline-flex items-center gap-1 rounded border bg-[var(--ui-surface-subtle)] px-1.5 py-0.5 text-[11px] text-foreground"
                  >
                    {step.explain || conditionText(step, irSchema)}
                    <span className="font-semibold tabular-nums">{step.count}</span>
                    <span className="text-muted-foreground">只</span>
                  </span>
                ))
              : (data.ir?.conditions?.length ? explainIR(data.ir, irSchema) : criteria(data.params)).map((c) => (
                  <span key={c} className="rounded border bg-[var(--ui-surface-subtle)] px-1.5 py-0.5 text-[11px] text-foreground">
                    {c}
                  </span>
                ))}
            {(!data.funnel || data.funnel.length === 0) &&
            (data.ir?.conditions?.length ? explainIR(data.ir, irSchema) : criteria(data.params)).length === 0 ? (
              <span className="text-[11px] text-muted-foreground">无额外限制</span>
            ) : null}
          </div>
          <p className="mt-1.5 text-[11px] text-muted-foreground">
            以上条件同时满足才会命中，未列出的条件未启用；筛选以这些结构化参数为准，上方策略说明仅作解释。
            表格中的收盘、涨幅、振幅、自由流通市值、连板即判定所依据的当日值。
          </p>
          </div>
        </div>
      ) : null}

      <div className="space-y-2 rounded-[20px] border border-border bg-card backdrop-blur-xl p-2.5 text-sm shadow-[var(--gx-shadow-xs)] md:hidden">
        <div className="grid grid-cols-[minmax(0,1fr)_auto] gap-2">
          <Select
            size="sm"
            value={strategyID == null ? "" : String(strategyID)}
            onChange={(v) => setStrategyID(Number(v))}
            aria-label="选择策略"
            options={strategies.map((s) => ({
              value: String(s.id),
              label: `${s.name}${s.is_active ? "" : "（停用）"}`,
            }))}
          />
          <DatePicker
            value={date}
            onChange={setDate}
            mode="entry"
            tradingOnly
            compact
            className="bg-[var(--ui-surface-subtle)]"
          />
        </div>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs">
          <span>
            命中 <span className="font-semibold tabular-nums">{data?.total ?? 0}</span> 只
          </span>
          <span className="text-error">
            涨停 <span className="font-semibold tabular-nums">{data?.limit_up ?? 0}</span>
          </span>
          <span className="text-warning">
            炸板 <span className="font-semibold tabular-nums">{data?.failed_limit ?? 0}</span>
          </span>
          <span className="ml-auto text-[11px] text-muted-foreground">
            {data
              ? `快照 ${data.date}${
                  data.has_snapshot ? (data.stale ? " · 旧版本" : " · 当前版本") : ""
                }`
              : "该日期没有快照"}
          </span>
        </div>
        <div className="flex items-center gap-1.5">
          <div className="flex min-w-0 flex-1 items-center gap-0.5 rounded-full border border-border bg-[var(--ui-surface-subtle)] p-0.5">
            <span className="shrink-0 px-1 text-[11px] text-muted-foreground">后续</span>
            {[1, 2, 3].map((n) => (
              <Button
                key={n}
                type="button"
                size="xs"
                variant={forwardDays === n ? "default" : "ghost"}
                className="min-w-0 flex-1 px-1"
                onClick={() => setForwardDays(n)}
              >
                {n === 1 ? "次日" : `${n}日`}
              </Button>
            ))}
          </div>
          <Button type="button" variant="outline" size="sm" className="shrink-0 px-2" onClick={openHistory}>
            <History className="size-3.5" />
            历史
          </Button>
          <Button type="button" size="sm" className="shrink-0 px-2.5" onClick={() => void runSelection()} disabled={running}>
            {running ? <Loader2 className="animate-spin" /> : <Play />}
            重算
          </Button>
        </div>
        <div className="flex items-center gap-1.5 overflow-x-auto pb-0.5">
          <CalendarDays className="size-3.5 shrink-0 text-muted-foreground" />
          <span className="shrink-0 text-[11px] text-muted-foreground">快照日</span>
          {days.length === 0 ? (
            <span className="shrink-0 text-[11px] text-muted-foreground">暂无快照，点「历史」补齐</span>
          ) : (
            days.slice(0, 5).map((d) => (
              <button
                key={d.date}
                type="button"
                onClick={() => setDate(d.date)}
                className={cn(
                  "shrink-0 rounded-full border px-2 py-1 text-[11px] tabular-nums transition-colors",
                  d.date === date
                    ? "border-primary bg-primary/10 font-medium text-foreground"
                    : "border-border text-muted-foreground"
                )}
              >
                {d.date.slice(5)}
                <span className="ml-1 opacity-70">{d.total}</span>
              </button>
            ))
          )}
          {days.length > 5 ? (
            <span className="shrink-0 text-[11px] text-muted-foreground">共 {days.length} 天</span>
          ) : null}
        </div>
      </div>

      <div className="hidden shrink-0 rounded-[20px] border border-border bg-card backdrop-blur-xl px-3 py-2.5 text-sm shadow-[var(--gx-shadow-xs)] md:block">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
          <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
            <span>
              命中 <span className="font-semibold tabular-nums">{data?.total ?? 0}</span> 只
            </span>
            <span className="text-error">
              涨停 <span className="font-semibold tabular-nums">{data?.limit_up ?? 0}</span>
            </span>
            <span className="text-warning">
              炸板 <span className="font-semibold tabular-nums">{data?.failed_limit ?? 0}</span>
            </span>
          </div>

          <span className="hidden h-4 w-px bg-border sm:block" aria-hidden />

          <div className="flex flex-wrap items-center gap-2 max-md:w-full">
            <Select
              size="sm"
              width="auto"
              className="max-w-48"
              value={strategyID == null ? "" : String(strategyID)}
              onChange={(v) => setStrategyID(Number(v))}
              aria-label="选择策略"
              options={strategies.map((s) => ({
                value: String(s.id),
                label: `${s.name}${s.is_active ? "" : "（停用）"}`,
              }))}
            />
            <Button type="button" variant="outline" size="sm" onClick={openHistory}>
              <History />
              历史
            </Button>
            <Button type="button" size="sm" onClick={() => void runSelection()} disabled={running}>
              {running ? <Loader2 className="animate-spin" /> : <Play />}
              重算当日
            </Button>
          </div>

          <span className="ml-auto text-xs text-muted-foreground max-md:ml-0 max-md:w-full">
            {data ? (
              <>
                {data.metric_source === "manual" && data.total > 0 && data.metric_total !== data.total ? (
                  <span className="mr-2 text-warning">
                    手动指标 {data.metric_total} 只（引擎快照 {data.total} 只）
                  </span>
                ) : null}
                快照 {data.date} · 修订 #{data.strategy_revision_id || 0}
                {data.has_snapshot ? (data.stale ? " · 旧版本" : " · 当前版本") : ""}
                {data.snapshot_at || data.picks[0]?.created_at
                  ? ` · 记录于 ${(data.snapshot_at || data.picks[0]?.created_at || "").replace("T", " ").slice(0, 16)}`
                  : ""}
              </>
            ) : (
              "该日期没有快照"
            )}
          </span>
        </div>

        <div className="mt-2 flex flex-wrap items-center gap-2 border-t border-border/50 pt-2 max-md:gap-1.5">
          <DatePicker
            value={date}
            onChange={setDate}
            mode="entry"
            tradingOnly
            compact
            className="bg-[var(--ui-surface-subtle)] hover:bg-[var(--ui-surface-hover)]"
          />
          <div className="flex items-center gap-0.5 rounded-full border border-border bg-[var(--ui-surface-subtle)] p-0.5">
            <span className="px-1 text-[11px] text-muted-foreground">后续</span>
            {[1, 2, 3].map((n) => (
              <Button
                key={n}
                type="button"
                size="xs"
                variant={forwardDays === n ? "default" : "ghost"}
                onClick={() => setForwardDays(n)}
                title={`对比命中日后 ${n} 个交易日`}
              >
                {n === 1 ? "次日" : `${n}日`}
              </Button>
            ))}
          </div>
          <span className="mx-1 h-4 w-px bg-border" aria-hidden />
          <CalendarDays className="size-3.5 shrink-0 text-muted-foreground" />
          <span className="shrink-0 text-[11px] text-muted-foreground">快照日</span>
          {days.length === 0 ? (
            <span className="text-[11px] text-muted-foreground">
              暂无快照；点「历史」补齐，或由定时调度生成。
            </span>
          ) : (
            <>
              <div className="flex flex-wrap gap-1">
                {days.slice(0, 5).map((d) => (
                  <button
                    key={d.date}
                    type="button"
                    onClick={() => setDate(d.date)}
                    className={cn(
                      "rounded-md border px-1.5 py-0.5 text-[11px] tabular-nums transition-colors",
                      d.date === date
                        ? "border-primary bg-primary/10 font-medium text-foreground"
                        : "border-border text-muted-foreground hover:bg-[var(--ui-surface-hover)]"
                    )}
                    title={`${d.date} · 命中 ${d.total} 只`}
                  >
                    {d.date.slice(5)}
                    <span className="ml-1 opacity-70">{d.total}</span>
                  </button>
                ))}
              </div>
              <span className="shrink-0 text-[11px] text-muted-foreground">共 {days.length} 天</span>
            </>
          )}
        </div>
      </div>

      <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden rounded-[20px] border border-border bg-card backdrop-blur-xl text-sm shadow-[var(--gx-shadow-xs)] max-md:flex-none max-md:overflow-visible">
        {loadingPicks ? (
          <div className="min-h-0 flex-1 overflow-auto p-3">
            <ListSkeleton rows={8} />
          </div>
        ) : data && data.picks.length > 0 ? (
          <>
          <div className="hidden min-h-0 min-w-0 flex-1 overflow-auto md:block">
            <table className="w-full min-w-[760px] text-sm">
              <thead className="sticky top-0 z-10 border-b border-border bg-[var(--ui-bg)]/90 backdrop-blur-xl">
                <tr className="border-b text-left text-[11px] font-medium tracking-wide text-muted-foreground uppercase">
                  <th className="px-3 py-2 font-medium whitespace-nowrap">代码</th>
                  <th className="px-3 py-2 font-medium whitespace-nowrap">名称</th>
                  <th className="px-3 py-2 font-medium whitespace-nowrap">板块</th>
                  <th className="px-3 py-2 font-medium text-right whitespace-nowrap">收盘</th>
                  <th className="px-3 py-2 font-medium text-right whitespace-nowrap">涨幅</th>
                  {(data.forward_dates ?? []).map((d) => (
                    <th key={d} className="px-3 py-2 font-medium text-right whitespace-nowrap">
                      {d.slice(5)} 涨幅
                    </th>
                  ))}
                  <th className="px-3 py-2 font-medium text-right whitespace-nowrap">振幅</th>
                  <th className="px-3 py-2 font-medium text-right whitespace-nowrap">自由流通市值</th>
                  <th className="px-3 py-2 font-medium text-right whitespace-nowrap">连板</th>
                  <th className="px-3 py-2 font-medium whitespace-nowrap">状态</th>
                </tr>
              </thead>
              <tbody>
                {data.picks.map((p) => (
                  <tr
                    key={p.code}
                    role="link"
                    tabIndex={0}
                    title={`查看 ${p.name} ${p.code} 的 K 线`}
                    onClick={() => setStock({ code: p.code, date: data.date })}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" || e.key === " ") {
                        e.preventDefault()
                        setStock({ code: p.code, date: data.date })
                      }
                    }}
                    className="cursor-pointer border-b transition-colors last:border-0 hover:bg-[var(--ui-surface-hover)] focus-visible:bg-[var(--ui-surface-hover)] focus-visible:outline-none"
                  >
                    <td className="px-3 py-2 font-medium tabular-nums text-foreground">{p.code}</td>
                    <td className="px-3 py-2">{p.name}</td>
                    <td className="px-3 py-2 text-muted-foreground">
                      {BOARD_LABEL[p.board] ?? (p.board || "—")}
                    </td>
                    <td className="px-3 py-2 text-right tabular-nums">{fmtPrice(p.close)}</td>
                    <td className={cn("px-3 py-2 text-right tabular-nums", pctTone(p.pct_chg))}>
                      {fmtPct(p.pct_chg)}
                    </td>
                    {(data.forward_dates ?? []).map((d) => {
                      const hit = p.forward?.find((f) => f.date === d)
                      return (
                        <td
                          key={d}
                          className={cn(
                            "px-3 py-2 text-right tabular-nums",
                            hit && hit.close > 0 ? pctTone(hit.pct_chg) : "text-muted-foreground"
                          )}
                        >
                          {hit && hit.close > 0 ? fmtPct(hit.pct_chg) : "—"}
                        </td>
                      )
                    })}
                    <td className="px-3 py-2 text-right tabular-nums text-muted-foreground">
                      {p.amplitude ? `${p.amplitude.toFixed(2)}%` : "—"}
                    </td>
                    <td className="px-3 py-2 text-right tabular-nums text-muted-foreground">
                      {fmtYi(p.free_float_mktcap)}
                    </td>
                    <td className="px-3 py-2 text-right tabular-nums">
                      {p.consecutive_count || "—"}
                    </td>
                    <td className="px-3 py-2">
                      {p.is_limit_up ? (
                        <span className="rounded bg-error/10 px-1.5 py-0.5 text-xs text-error">
                          涨停
                        </span>
                      ) : p.is_failed_limit ? (
                        <span className="rounded bg-warning/10 px-1.5 py-0.5 text-xs text-warning">
                          炸板
                        </span>
                      ) : (
                        <span className="text-xs text-muted-foreground">—</span>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <div className="divide-y divide-border/50 md:hidden">
            {data.picks.slice(0, visiblePickCount).map((p) => {
              const expanded = expandedPick === p.code
              return (
                <div key={p.code} className="flex flex-wrap items-center gap-x-1.5 gap-y-0 px-3 py-1.5">
                  <button
                    type="button"
                    onClick={() => setStock({ code: p.code, date: data.date })}
                    className="flex min-w-0 flex-1 items-center justify-between gap-2 py-1 text-left active:opacity-70"
                  >
                    <div className="min-w-0">
                      <div className="flex items-center gap-1.5">
                        <span className="font-medium tabular-nums text-foreground">{p.code}</span>
                        <span className="truncate text-[13px]">{p.name}</span>
                        {p.is_limit_up ? (
                          <span className="shrink-0 rounded bg-error/10 px-1 py-0.5 text-[10px] text-error">
                            涨停
                          </span>
                        ) : p.is_failed_limit ? (
                          <span className="shrink-0 rounded bg-warning/10 px-1 py-0.5 text-[10px] text-warning">
                            炸板
                          </span>
                        ) : null}
                      </div>
                      <div className="mt-0.5 truncate text-[11px] text-muted-foreground">
                        收 {fmtPrice(p.close)}
                      </div>
                    </div>
                    <div className={cn("shrink-0 text-right text-[15px] font-semibold leading-tight tabular-nums", pctTone(p.pct_chg))}>
                      {fmtPct(p.pct_chg)}
                    </div>
                  </button>
                  <button
                    type="button"
                    onClick={() => setExpandedPick(expanded ? null : p.code)}
                    className="grid size-8 shrink-0 place-items-center rounded-md text-muted-foreground active:bg-[var(--ui-surface-hover)]"
                    aria-label={expanded ? `收起 ${p.name} 详情` : `展开 ${p.name} 详情`}
                    aria-expanded={expanded}
                  >
                    <ChevronDown className={cn("size-4 transition-transform", expanded && "rotate-180")} />
                  </button>
                  {expanded ? (
                    <div className="order-last mt-1 grid w-full grid-cols-3 gap-1.5 rounded-lg bg-[var(--ui-surface-subtle)] p-2 text-[11px] basis-full">
                      <div>
                        <div className="text-muted-foreground">板块</div>
                        <div className="text-foreground">{BOARD_LABEL[p.board] ?? (p.board || "—")}</div>
                      </div>
                      <div>
                        <div className="text-muted-foreground">振幅</div>
                        <div className="tabular-nums text-foreground">
                          {p.amplitude ? `${p.amplitude.toFixed(2)}%` : "—"}
                        </div>
                      </div>
                      <div>
                        <div className="text-muted-foreground">自由流通市值</div>
                        <div className="tabular-nums text-foreground">{fmtYi(p.free_float_mktcap)}</div>
                      </div>
                      <div>
                        <div className="text-muted-foreground">连板</div>
                        <div className="tabular-nums text-foreground">{p.consecutive_count || "—"}</div>
                      </div>
                      {(data.forward_dates ?? []).map((d) => {
                        const hit = p.forward?.find((f) => f.date === d)
                        return (
                          <div key={d}>
                            <div className="text-muted-foreground">{d.slice(5)} 涨幅</div>
                            <div
                              className={cn(
                                "tabular-nums",
                                hit && hit.close > 0 ? pctTone(hit.pct_chg) : "text-muted-foreground"
                              )}
                            >
                              {hit && hit.close > 0 ? fmtPct(hit.pct_chg) : "—"}
                            </div>
                          </div>
                        )
                      })}
                    </div>
                  ) : null}
                </div>
              )
            })}
            {data.picks.length > visiblePickCount ? (
              <div className="border-t border-border/50 p-2">
                <Button
                  type="button"
                  variant="outline"
                  className="h-8 w-full"
                  onClick={() => setVisiblePickCount((n) => n + 12)}
                >
                  加载更多（剩余 {data.picks.length - visiblePickCount} 只）
                </Button>
              </div>
            ) : null}
          </div>
          </>
        ) : (
          <div className="flex min-h-0 flex-1 items-center justify-center px-3 py-8 text-center text-sm text-muted-foreground">
            {data && data.has_snapshot && data.total === 0
              ? `${data.date} 该策略没有命中任何票（快照为空${
                  data.stale ? `，旧版本修订 #${data.strategy_revision_id || 0}` : ""
                }）。`
              : "该日期没有快照记录。"}
          </div>
        )}
      </div>

      <Dialog open={historyOpen} onOpenChange={setHistoryOpen}>
        <DialogContent className="sm:max-w-2xl">
          <DialogHeader>
            <DialogTitle>历史命中</DialogTitle>
            <DialogDescription>
              选区间看每天命中多少票和快照版本；缺失或旧版本的日子可以一次补齐（已有当前版本快照会跳过，只补数据齐全的交易日）。
            </DialogDescription>
          </DialogHeader>
          <div className="flex flex-wrap items-center gap-2">
            <DatePicker
              value={historyFrom}
              onChange={setHistoryFrom}
              mode="entry"
              compact
            />
            <span className="text-muted-foreground">~</span>
            <DatePicker
              value={historyTo}
              onChange={setHistoryTo}
              mode="entry"
              compact
            />
            <Button
              type="button"
              size="sm"
              onClick={() => void startBackfill()}
              disabled={startingJob || (job != null && ["pending", "running"].includes(job.status))}
            >
              {startingJob || (job != null && ["pending", "running"].includes(job.status)) ? (
                <Loader2 className="animate-spin" />
              ) : (
                <Play />
              )}
              补齐历史
            </Button>
            {job ? (
              <span className="text-xs text-muted-foreground">
                {job.done_days}/{job.total_days} 天
                {job.skipped_days > 0 ? ` · 跳过 ${job.skipped_days}` : ""} · {job.status}
              </span>
            ) : null}
          </div>
          {historyDays.length > 0 ? (
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
              <span>当前版本 {historySummary.current} 天</span>
              <span className="text-warning">
                旧版本/待重算 {historySummary.stale} 天
              </span>
              <span>未计算 {historySummary.missing} 天</span>
            </div>
          ) : null}
          <div className="max-h-80 overflow-auto rounded-[16px] border border-border">
            <table className="w-full text-sm">
              <thead className="sticky top-0 border-b border-border bg-[var(--ui-bg)]/90 text-[11px] text-muted-foreground backdrop-blur-xl">
                <tr>
                  <th className="px-3 py-1.5 text-left font-medium">日期</th>
                  <th className="px-3 py-1.5 text-right font-medium">命中</th>
                  <th className="px-3 py-1.5 text-right font-medium">涨停</th>
                  <th className="px-3 py-1.5 text-right font-medium">快照版本</th>
                </tr>
              </thead>
              <tbody>
                {historyDays.length === 0 ? (
                  <tr>
                    <td colSpan={5} className="px-3 py-6 text-center text-xs text-muted-foreground">
                      选择区间后显示交易日
                    </td>
                  </tr>
                ) : (
                  historyDays.map((day) => {
                    const stat = dayStats.get(day)
                    return (
                      <tr
                        key={day}
                        className="cursor-pointer border-t border-border/40 hover:bg-[var(--ui-surface-subtle)]"
                        onClick={() => {
                          setDate(day)
                          setHistoryOpen(false)
                        }}
                      >
                        <td className="px-3 py-1.5 tabular-nums">{day}</td>
                        <td className="px-3 py-1.5 text-right tabular-nums">
                          {stat ? stat.total : "—"}
                        </td>
                        <td className="px-3 py-1.5 text-right tabular-nums text-error">
                          {stat ? stat.limit_up : "—"}
                        </td>
                        <td className="px-3 py-1.5 text-right text-[11px]">
                          {stat ? (
                            stat.stale ? (
                              <span className="text-warning">
                                旧版本 #{stat.strategy_revision_id || 0}（当前 #{stat.latest_revision_id || 0}）
                              </span>
                            ) : (
                              <span className="text-success">
                                当前版本 #{stat.strategy_revision_id || 0}
                              </span>
                            )
                          ) : (
                            <span className="text-muted-foreground">未计算</span>
                          )}
                        </td>
                      </tr>
                    )
                  })
                )}
              </tbody>
            </table>
          </div>
        </DialogContent>
      </Dialog>

      <StockDetailDialog
        code={stock?.code ?? null}
        date={stock?.date}
        onClose={() => setStock(null)}
      />
    </div>
  )
}
