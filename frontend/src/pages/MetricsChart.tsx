import { useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react"
import { useNavigate, useSearchParams } from "react-router-dom"
import { useMediaQuery } from "@/hooks/use-media-query"
import {
  CartesianGrid,
  Line,
  LineChart,
  ReferenceArea,
  ReferenceLine,
  XAxis,
  YAxis,
} from "recharts"
import {
  ArrowDown,
  ArrowUp,
  ChevronsUpDown,
  Expand,
  LineChart as LineChartIcon,
  Minus,
  SlidersHorizontal,
} from "lucide-react"
import { listMetricDates, listMetrics, type StrategyMetric } from "@/api/metrics"
import { listNotes } from "@/api/notes"
import { listStrategies, type Strategy } from "@/api/strategies"
import { DatePicker } from "@/components/date-picker"
import { EmptyState } from "@/components/empty-state"
import { MetricsEntryDialog } from "@/components/metrics-entry-dialog"
import { PageHeader } from "@/components/page-header"
import { ChartSkeleton } from "@/components/skeletons"
import { SourceBadge, SourceHint } from "@/components/source-badge"
import { StrategyManageDialog } from "@/components/strategy-manage-dialog"
import { MarketOverviewPanel } from "@/components/market-overview"
import {
  allTradingRange,
  calendarReady,
  clipRangeToExistingDates,
  getCalendarVersion,
  lastTwoMonthsTradingRange,
  matchRangePreset,
  subscribeCalendar,
  thisMonthTradingRange,
  todayISO,
  weekdayLabel,
  type RangePreset,
} from "@/lib/date"
import {
  notesPath,
  parseDateParam,
  parseStrategyParam,
  type StrategyFilter,
} from "@/lib/nav"
import { toastApiError } from "@/lib/notify"
import {
  ChartContainer,
  ChartTooltip,
  type ChartConfig,
} from "@/components/ui/chart"
import { Button } from "@/components/ui/button"
import { Card, CardContent } from "@/components/ui/card"
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from "@/components/ui/command"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"

const METRIC_OPTIONS = [
  { key: "total_picks", label: "筛出票数", color: "var(--chart-1)", kind: "count" },
  { key: "limit_up_count", label: "涨停数", color: "var(--chart-2)", kind: "count" },
  { key: "failed_limit_count", label: "炸板数", color: "var(--chart-3)", kind: "count" },
  { key: "seal_rate", label: "封板率", color: "var(--chart-4)", kind: "rate" },
  { key: "break_rate", label: "炸板率", color: "var(--chart-5)", kind: "rate" },
] as const

type MetricKey = (typeof METRIC_OPTIONS)[number]["key"]

const chartConfig = {
  total_picks: { label: "筛出票数", color: "var(--chart-1)" },
  limit_up_count: { label: "涨停数", color: "var(--chart-2)" },
  failed_limit_count: { label: "炸板数", color: "var(--chart-3)" },
  seal_rate: { label: "封板率", color: "var(--chart-4)" },
  break_rate: { label: "炸板率", color: "var(--chart-5)" },
} satisfies ChartConfig

const SEAL_THRESHOLD_KEY = "chart.sealRateThreshold"
const DEFAULT_SEAL_THRESHOLD = 60
const STRATEGY_METRICS_KEY = "chart.strategyMetrics"
const GLOBAL_METRICS_KEY = "chart.globalMetrics"

type StoredStrategyMetrics = Record<string, MetricKey[]>

function clampThreshold(n: number): number {
  if (!Number.isFinite(n)) return DEFAULT_SEAL_THRESHOLD
  return Math.min(100, Math.max(0, Math.round(n)))
}

function loadSealThreshold(): number {
  try {
    const raw = localStorage.getItem(SEAL_THRESHOLD_KEY)
    if (raw == null) return DEFAULT_SEAL_THRESHOLD
    return clampThreshold(Number(raw))
  } catch {
    return DEFAULT_SEAL_THRESHOLD
  }
}

function saveSealThreshold(n: number) {
  try {
    localStorage.setItem(SEAL_THRESHOLD_KEY, String(n))
  } catch {
    return
  }
}

function defaultMetricKeys(): MetricKey[] {
  if (METRIC_OPTIONS.some((m) => m.key === "seal_rate")) return ["seal_rate"]
  return [METRIC_OPTIONS[0].key]
}

function sanitizeMetricKeys(raw: unknown): MetricKey[] | undefined {
  if (!Array.isArray(raw)) return undefined
  // An empty selection is treated as "unset": a stored [] (for example after
  // deselecting the last metric in an older build) must not leave the chart
  // grid permanently blank.
  const keys = METRIC_OPTIONS.filter((m) => raw.includes(m.key)).map((m) => m.key)
  if (keys.length === 0) return undefined
  return keys
}

function loadStrategyMetrics(): StoredStrategyMetrics {
  try {
    const raw = localStorage.getItem(STRATEGY_METRICS_KEY)
    if (!raw) return {}
    const parsed = JSON.parse(raw) as unknown
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return {}
    const out: StoredStrategyMetrics = {}
    for (const [k, v] of Object.entries(parsed as Record<string, unknown>)) {
      if (!/^\d+$/.test(k)) continue
      const keys = sanitizeMetricKeys(v)
      if (keys === undefined) continue
      out[k] = keys
    }
    return out
  } catch {
    return {}
  }
}

function saveStrategyMetrics(map: StoredStrategyMetrics) {
  try {
    localStorage.setItem(STRATEGY_METRICS_KEY, JSON.stringify(map))
  } catch {
    return
  }
}

function loadGlobalMetrics(): MetricKey[] {
  try {
    const raw = localStorage.getItem(GLOBAL_METRICS_KEY)
    if (raw === null) return defaultMetricKeys()
    const parsed = JSON.parse(raw) as unknown
    const keys = sanitizeMetricKeys(parsed)
    return keys === undefined ? defaultMetricKeys() : keys
  } catch {
    return defaultMetricKeys()
  }
}

function saveGlobalMetrics(keys: MetricKey[]) {
  try {
    localStorage.setItem(GLOBAL_METRICS_KEY, JSON.stringify(keys))
  } catch {
    return
  }
}

function metricsForStrategy(stored: StoredStrategyMetrics, id: number): MetricKey[] {
  const key = String(id)
  if (!Object.prototype.hasOwnProperty.call(stored, key)) return defaultMetricKeys()
  const keys = stored[key]
  return keys.length === 0 ? defaultMetricKeys() : keys
}

function orderMetricKeys(keys: MetricKey[]): MetricKey[] {
  return METRIC_OPTIONS.filter((m) => keys.includes(m.key)).map((m) => m.key)
}

function metricSetLabel(keys: MetricKey[]): string {
  if (keys.length === 0) return "选择指标"
  if (keys.length === 1) return METRIC_OPTIONS.find((m) => m.key === keys[0])?.label ?? "1 项指标"
  return `${keys.length} 项指标`
}

function MetricPicker({
  selected,
  open,
  onOpenChange,
  onToggle,
  compact = false,
}: {
  selected: MetricKey[]
  open: boolean
  onOpenChange: (open: boolean) => void
  onToggle: (key: MetricKey) => void
  compact?: boolean
}) {
  return (
    <Popover open={open} onOpenChange={onOpenChange} modal>
      <PopoverTrigger asChild>
        <Button
          type="button"
          variant={compact ? "ghost" : "outline"}
          size={compact ? "xs" : "sm"}
          role="combobox"
          aria-expanded={open}
          className={
            compact
              ? "h-5 max-w-[5.5rem] shrink-0 justify-between gap-0.5 px-1 text-xs font-normal text-muted-foreground max-md:h-8 max-md:max-w-[7rem] max-md:gap-1 max-md:px-2"
              : "max-w-36 justify-between font-normal"
          }
        >
          <span className="truncate">{metricSetLabel(selected)}</span>
          <ChevronsUpDown className={compact ? "size-3 opacity-50" : "size-4 opacity-50"} />
        </Button>
      </PopoverTrigger>
      <PopoverContent
        align={compact ? "end" : "start"}
        className="z-[80] w-44 p-0"
        onOpenAutoFocus={(e) => e.preventDefault()}
      >
        <Command>
          <CommandList>
            <CommandGroup>
              {METRIC_OPTIONS.map((m) => (
                <CommandItem
                  key={m.key}
                  value={m.label}
                  data-checked={selected.includes(m.key) || undefined}
                  onSelect={() => onToggle(m.key)}
                >
                  {m.label}
                </CommandItem>
              ))}
            </CommandGroup>
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  )
}

function compactDateLabel(iso: string, peer: string): string {
  if (!iso) return "日期"
  if (iso.slice(0, 4) !== peer.slice(0, 4)) return iso
  return iso.slice(5)
}

type ChartRow = {
  date: string
  source?: string
  corrected_at?: string
  auto_total_picks?: number
  auto_limit_up_count?: number
  auto_failed_limit_count?: number
  total_picks: number
  limit_up_count: number
  failed_limit_count: number
  seal_rate: number
  break_rate: number
}

export default function MetricsChart() {
  const [searchParams, setSearchParams] = useSearchParams()
  const navigate = useNavigate()
  const defaultRange = lastTwoMonthsTradingRange()
  const from = parseDateParam(searchParams.get("from")) ?? defaultRange.from
  const to = parseDateParam(searchParams.get("to")) ?? defaultRange.to
  const urlStrategy = parseStrategyParam(searchParams.get("strategy_id"))
  const initialUrlStrategy = useRef(urlStrategy)
  const focusDate = parseDateParam(searchParams.get("date"))
  const [strategies, setStrategies] = useState<Strategy[]>([])
  const [rows, setRows] = useState<StrategyMetric[]>([])
  const [loading, setLoading] = useState(false)
  const [existingDates, setExistingDates] = useState<string[]>([])
  const [datesReady, setDatesReady] = useState(false)
  const [pinnedPreset, setPinnedPreset] = useState<RangePreset | null>(null)
  const defaultSynced = useRef(false)
  const calVersion = useSyncExternalStore(subscribeCalendar, getCalendarVersion, getCalendarVersion)
  const calReady = calendarReady()
  const [noteDates, setNoteDates] = useState<Set<string>>(new Set())
  const [pendingDate, setPendingDate] = useState<string | null>(null)
  const [reloadTick, setReloadTick] = useState(0)
  // 自动指标来自每日筛选，是回顾页的主要数据；手动录入作为补充。
  const [metricSource, setMetricSource] = useState<"manual" | "auto">("auto")
  const [sealThreshold, setSealThreshold] = useState(loadSealThreshold)
  const [thresholdDraft, setThresholdDraft] = useState(String(loadSealThreshold()))
  const isMobile = useMediaQuery("(max-width: 767px)")
  const [entryOpen, setEntryOpen] = useState(false)
  const [entryDate, setEntryDate] = useState(todayISO())
  const [manageOpen, setManageOpen] = useState(false)
  const [selectedIds, setSelectedIds] = useState<number[]>([])
  const [strategyMetrics, setStrategyMetrics] = useState<StoredStrategyMetrics>(loadStrategyMetrics)
  const [globalMetrics, setGlobalMetrics] = useState<MetricKey[]>(loadGlobalMetrics)
  const [strategyPickerOpen, setStrategyPickerOpen] = useState(false)
  const [globalMetricOpen, setGlobalMetricOpen] = useState(false)
  const [gridPickerId, setGridPickerId] = useState<number | null>(null)
  const [overviewPickerId, setOverviewPickerId] = useState<number | null>(null)
  const [overviewOpen, setOverviewOpen] = useState(false)
  const [mobileFilterOpen, setMobileFilterOpen] = useState(false)


  function openEntry(date?: string) {
    setEntryDate(date ?? focusDate ?? todayISO())
    setEntryOpen(true)
  }

  function onMetricsSaved() {
    setReloadTick((n) => n + 1)
    listMetricDates()
      .then(setExistingDates)
      .catch(() => {})
  }

  function applySealThreshold(raw: string) {
    const next = clampThreshold(Number(raw))
    setSealThreshold(next)
    setThresholdDraft(String(next))
    saveSealThreshold(next)
  }

  const activePreset = pinnedPreset ?? matchRangePreset(from, to, existingDates)

  function applyPreset(preset: RangePreset) {
    setPinnedPreset(preset)
    if (preset === "month") {
      const r = clipRangeToExistingDates(thisMonthTradingRange(), existingDates)
      patchParams({ from: r.from, to: r.to })
      return
    }
    if (preset === "2months") {
      const r = clipRangeToExistingDates(lastTwoMonthsTradingRange(), existingDates)
      patchParams({ from: r.from, to: r.to })
      return
    }
    const r = allTradingRange(existingDates)
    patchParams({ from: r.from, to: r.to })
  }

  function notesStrategy(ids = selectedIds): StrategyFilter {
    return ids.length === 1 ? ids[0] : "all"
  }

  function patchParams(next: { from?: string; to?: string; date?: string | null; strategy_id?: StrategyFilter }) {
    const q = new URLSearchParams()
    q.set("from", next.from ?? from)
    q.set("to", next.to ?? to)
    const sid = next.strategy_id ?? notesStrategy()
    q.set("strategy_id", sid === "all" ? "all" : String(sid))
    const d = next.date === undefined ? focusDate : next.date
    if (d) q.set("date", d)
    setSearchParams(q, { replace: true })
  }

  useEffect(() => {
    if (!calReady || !datesReady || defaultSynced.current) return
    const urlFrom = parseDateParam(searchParams.get("from"))
    const urlTo = parseDateParam(searchParams.get("to"))
    const two = clipRangeToExistingDates(lastTwoMonthsTradingRange(), existingDates)
    defaultSynced.current = true
    if (!urlFrom || !urlTo) {
      setPinnedPreset("2months")
      const q = new URLSearchParams(searchParams)
      q.set("from", two.from)
      q.set("to", two.to)
      setSearchParams(q, { replace: true })
      return
    }
    if (urlFrom === two.from && urlTo === two.to) setPinnedPreset("2months")
  }, [calReady, calVersion, datesReady, existingDates, searchParams, setSearchParams])

  useEffect(() => {
    listStrategies()
      .then((list) => {
        setStrategies(list)
        const initial = initialUrlStrategy.current
        if (typeof initial === "number") {
          setSelectedIds(list.some((s) => s.id === initial) ? [initial] : [])
        } else {
          setSelectedIds(list.filter((s) => s.is_active).map((s) => s.id))
        }
      })
      .catch(() => {})
    listMetricDates()
      .then((d) => {
        setExistingDates(d)
        setDatesReady(true)
      })
      .catch(() => setDatesReady(true))
    listNotes()
      .then((list) => setNoteDates(new Set(list.filter((n) => n.content.trim()).map((n) => n.date))))
      .catch(() => {})
  }, [])

  // A screening/backfill job or a manual entry can finish while this page is
  // open in another tab/window. Refresh on focus/visibility so the auto chart
  // does not keep stale pre-backfill values (mirrors MarketOverviewPanel).
  useEffect(() => {
    let lastRun = 0
    const reload = () => {
      const now = Date.now()
      if (now - lastRun < 800) return
      lastRun = now
      setReloadTick((n) => n + 1)
      listMetricDates()
        .then(setExistingDates)
        .catch(() => {})
      listNotes()
        .then((list) => setNoteDates(new Set(list.filter((n) => n.content.trim()).map((n) => n.date))))
        .catch(() => {})
    }
    const refresh = () => {
      if (document.visibilityState === "hidden") return
      reload()
    }
    const onStorage = (event: StorageEvent) => {
      if (event.key === "metrics.refresh") reload()
    }
    window.addEventListener("focus", refresh)
    window.addEventListener("storage", onStorage)
    const onVisibility = () => {
      if (document.visibilityState === "visible") refresh()
    }
    document.addEventListener("visibilitychange", onVisibility)
    return () => {
      window.removeEventListener("focus", refresh)
      window.removeEventListener("storage", onStorage)
      document.removeEventListener("visibilitychange", onVisibility)
    }
  }, [])

  // When dates arrive after a backfill (e.g. while a preset was active), extend
  // the preset's URL range so newly generated auto metrics are included without
  // requiring the user to re-click the preset.
  useEffect(() => {
    if (!datesReady || !pinnedPreset) return
    let next: { from: string; to: string } | null = null
    if (pinnedPreset === "month") next = clipRangeToExistingDates(thisMonthTradingRange(), existingDates)
    else if (pinnedPreset === "2months") next = clipRangeToExistingDates(lastTwoMonthsTradingRange(), existingDates)
    else if (pinnedPreset === "all") next = allTradingRange(existingDates)
    if (!next || (next.from === from && next.to === to)) return
    const q = new URLSearchParams(searchParams)
    q.set("from", next.from)
    q.set("to", next.to)
    const sid = selectedIds.length === 1 ? selectedIds[0] : "all"
    q.set("strategy_id", sid === "all" ? "all" : String(sid))
    if (focusDate) q.set("date", focusDate)
    setSearchParams(q, { replace: true })
  }, [existingDates, datesReady, pinnedPreset, from, to, searchParams, focusDate, selectedIds, setSearchParams])

  useEffect(() => {
    let cancelled = false
    setLoading(true)
    // 手动 / 自动 两组数据分开取，图表按选择展示；默认自动指标。
    listMetrics({ from, to, source: metricSource })
      .then((list) => {
        if (!cancelled) setRows(list)
      })
      .catch((err: unknown) => {
        if (!cancelled) {
          toastApiError(err, "查询失败", () => setReloadTick((n) => n + 1))
          setRows([])
        }
      })
      .finally(() => {
        if (!cancelled) setLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [from, to, reloadTick, metricSource])

  const groups = useMemo(() => {
    return strategies
      .filter((s) => selectedIds.includes(s.id))
      .map((strategy) => {
        const data: ChartRow[] = rows
          .filter((r) => r.strategy_id === strategy.id)
          .map((r) => ({
            date: r.date,
            source: r.source,
            corrected_at: r.corrected_at,
            auto_total_picks: r.auto_total_picks,
            auto_limit_up_count: r.auto_limit_up_count,
            auto_failed_limit_count: r.auto_failed_limit_count,
            total_picks: r.total_picks,
            limit_up_count: r.limit_up_count,
            failed_limit_count: r.failed_limit_count,
            seal_rate: r.seal_rate * 100,
            break_rate: r.break_rate * 100,
          }))
        return { strategy, data }
      })
  }, [selectedIds, strategies, rows])

  const visibleGroups = groups.filter((g) => g.data.length > 0)

  function goToNote(date: string) {
    if (noteDates.has(date)) {
      navigate(notesPath({ date, from, to, strategy_id: notesStrategy() }))
      return
    }
    setPendingDate(date)
  }

  function onChartClick(state: unknown) {
    if (!state || typeof state !== "object") return
    const payload = (state as { activePayload?: { payload?: { date?: string } }[] }).activePayload
    const date = payload?.[0]?.payload?.date
    if (date) goToNote(date)
  }

  function toggleStrategy(id: number) {
    setSelectedIds((prev) => {
      const next = prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]
      patchParams({ strategy_id: notesStrategy(next) })
      return next
    })
  }

  function toggleStrategyMetric(id: number, key: MetricKey) {
    setStrategyMetrics((prev) => {
      const current = metricsForStrategy(prev, id)
      const toggled = current.includes(key) ? current.filter((k) => k !== key) : [...current, key]
      // Never leave a strategy with zero metrics: an empty grid looks identical
      // to "no data", so fall back to the default metric instead.
      const next = toggled.length > 0 ? toggled : defaultMetricKeys()
      const map = { ...prev, [String(id)]: orderMetricKeys(next) }
      saveStrategyMetrics(map)
      return map
    })
  }

  function toggleGlobalMetric(key: MetricKey) {
    const add = !globalMetrics.includes(key)
    const toggledGlobal = add ? [...globalMetrics, key] : globalMetrics.filter((k) => k !== key)
    const nextGlobal = orderMetricKeys(
      toggledGlobal.length > 0 ? toggledGlobal : defaultMetricKeys()
    )
    setGlobalMetrics(nextGlobal)
    saveGlobalMetrics(nextGlobal)

    const ids = strategies.map((s) => s.id)
    setStrategyMetrics((prev) => {
      const map = { ...prev }
      for (const id of ids) {
        const current = metricsForStrategy(prev, id)
        const toggled = add ? [...current, key] : current.filter((k) => k !== key)
        const next = toggled.length > 0 ? toggled : defaultMetricKeys()
        map[String(id)] = orderMetricKeys(next)
      }
      saveStrategyMetrics(map)
      return map
    })
  }

  const strategyLabel =
    selectedIds.length === 0
      ? "选择策略"
      : selectedIds.length === strategies.length && strategies.length > 0
        ? "全部策略"
        : selectedIds.length === 1
          ? (strategies.find((s) => s.id === selectedIds[0])?.name ?? "1 个策略")
          : `${selectedIds.length} 个策略`

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3">
      <PageHeader
        icon={LineChartIcon}
        title="策略回顾"
        description="大盘全景、策略指标走势与选股结果放在同一工作台；切换日期、勾选策略即可对比。"
        className="shrink-0"
      />
      <div className="shrink-0">
        <MarketOverviewPanel />
      </div>
      <Card size="sm" className="hidden shrink-0 md:block">
        <CardContent className="flex flex-wrap items-center gap-2">
          <div className="flex items-center gap-1 max-md:col-span-2">
            {(
              [
                ["month", "本月"],
                ["2months", "近两月"],
                ["all", "全部"],
              ] as const
            ).map(([key, label]) => (
              <Button
                key={key}
                type="button"
                variant={activePreset === key ? "default" : "outline"}
                size="sm"
                className=""
                onClick={() => applyPreset(key)}
              >
                {label}
              </Button>
            ))}
          </div>
          <div
            className="inline-flex h-7 shrink-0 items-center rounded-full border border-border bg-[var(--ui-surface-subtle)] px-0.5"
            role="group"
            aria-label="日期范围"
          >
            <DatePicker
              id="from"
              mode="filter"
              compact
              bare
              value={from}
              dates={existingDates}
              displayValue={compactDateLabel(from, to)}
              onChange={(v) => {
                setPinnedPreset(null)
                patchParams({ from: v })
              }}
            />
            <span className="px-0.5 text-xs text-muted-foreground" aria-hidden>
              –
            </span>
            <DatePicker
              id="to"
              mode="filter"
              compact
              bare
              value={to}
              dates={existingDates}
              displayValue={compactDateLabel(to, from)}
              onChange={(v) => {
                setPinnedPreset(null)
                patchParams({ to: v })
              }}
            />
          </div>
          <Popover open={strategyPickerOpen} onOpenChange={setStrategyPickerOpen}>
            <PopoverTrigger asChild>
              <Button
                type="button"
                variant="outline"
                size="sm"
                role="combobox"
                aria-expanded={strategyPickerOpen}
                className="max-w-40 justify-between font-normal"
              >
                <span className="truncate">{strategyLabel}</span>
                <ChevronsUpDown className="size-4 opacity-50" />
              </Button>
            </PopoverTrigger>
            <PopoverContent align="start" className="z-[90] w-56 max-w-[calc(100vw-2rem)] p-0">
              <Command>
                <CommandInput placeholder="搜索交易策略" />
                <CommandList>
                  <CommandEmpty>未找到交易策略</CommandEmpty>
                  <CommandGroup>
                    {strategies.map((s) => (
                      <CommandItem
                        key={s.id}
                        value={s.name}
                        data-checked={selectedIds.includes(s.id) || undefined}
                        onSelect={() => toggleStrategy(s.id)}
                      >
                        {s.is_active ? s.name : `${s.name}（已停用）`}
                      </CommandItem>
                    ))}
                  </CommandGroup>
                </CommandList>
              </Command>
            </PopoverContent>
          </Popover>
          <MetricPicker
            selected={globalMetrics}
            open={globalMetricOpen}
            onOpenChange={setGlobalMetricOpen}
            onToggle={toggleGlobalMetric}
          />
          <div className="flex items-center gap-1.5 max-md:min-w-0">
            <Label htmlFor="seal-threshold" className="whitespace-nowrap text-xs text-muted-foreground">
              封板率阈值
            </Label>
            <Input
              id="seal-threshold"
              type="number"
              min={0}
              max={100}
              step={1}
              inputMode="numeric"
              className="h-8 w-14"
              value={thresholdDraft}
              onChange={(e) => setThresholdDraft(e.target.value)}
              onBlur={() => applySealThreshold(thresholdDraft)}
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  e.currentTarget.blur()
                }
              }}
              aria-label="封板率阈值百分比"
            />
            <span className="text-xs text-muted-foreground">%</span>
          </div>
          <div className="ml-auto flex items-center gap-2 max-md:col-span-2 max-md:ml-0 max-md:flex-wrap">
            <div className="inline-flex h-7 items-center rounded-full border border-border bg-[var(--ui-surface-subtle)] p-0.5">
              <Button
                type="button"
                size="xs"
                variant={metricSource === "manual" ? "default" : "ghost"}
                onClick={() => setMetricSource("manual")}
                title="展示手动录入的指标"
              >
                手动
              </Button>
              <Button
                type="button"
                size="xs"
                variant={metricSource === "auto" ? "default" : "ghost"}
                onClick={() => setMetricSource("auto")}
                title="展示每日自动筛选计算出的指标"
              >
                自动
              </Button>
            </div>
            <Button
              type="button"
              size="sm"
              variant="outline"
              className=""
              disabled={visibleGroups.length === 0}
              onClick={() => setOverviewOpen(true)}
            >
              <Expand className="size-4" />
              全览
            </Button>
            <Button type="button" size="sm" onClick={() => openEntry()}>
              录入
            </Button>
            <Button type="button" size="sm" variant="outline" onClick={() => setManageOpen(true)}>
              策略管理
            </Button>
          </div>
        </CardContent>
      </Card>

      <div className="space-y-2 md:hidden">
        <div className="flex items-center gap-1.5 overflow-x-auto pb-0.5">
          {(
            [
              ["month", "本月"],
              ["2months", "近两月"],
              ["all", "全部"],
            ] as const
          ).map(([key, label]) => (
            <Button
              key={key}
              type="button"
              variant={activePreset === key ? "default" : "outline"}
              size="sm"
              className="h-8 shrink-0 rounded-full px-2.5 text-xs"
              onClick={() => applyPreset(key)}
            >
              {label}
            </Button>
          ))}
          <span className="mx-0.5 h-4 w-px shrink-0 bg-border" aria-hidden />
          <div
            className="inline-flex h-8 shrink-0 items-center rounded-full border border-border bg-[var(--ui-surface-subtle)] px-0.5"
            role="group"
            aria-label="日期范围"
          >
            <DatePicker
              id="mobile-from"
              mode="filter"
              compact
              bare
              value={from}
              dates={existingDates}
              displayValue={compactDateLabel(from, to)}
              onChange={(v) => {
                setPinnedPreset(null)
                patchParams({ from: v })
              }}
            />
            <span className="px-0.5 text-xs text-muted-foreground" aria-hidden>
              –
            </span>
            <DatePicker
              id="mobile-to"
              mode="filter"
              compact
              bare
              value={to}
              dates={existingDates}
              displayValue={compactDateLabel(to, from)}
              onChange={(v) => {
                setPinnedPreset(null)
                patchParams({ to: v })
              }}
            />
          </div>
        </div>
        <div className="grid grid-cols-[minmax(0,1fr)_auto_auto] gap-1.5">
          <button
            type="button"
            onClick={() => setMobileFilterOpen(true)}
            className="flex h-9 min-w-0 items-center gap-1.5 rounded-full border border-border bg-[var(--gx-glass-soft-bg)] px-3 text-left text-xs shadow-[var(--gx-shadow-xs)] backdrop-blur-xl"
          >
            <SlidersHorizontal className="size-3.5 shrink-0 text-muted-foreground" />
            <span className="truncate">
              {strategyLabel} · {metricSetLabel(globalMetrics)} · 阈值 {sealThreshold}%
            </span>
          </button>
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="h-9 px-2.5"
            onClick={() => setManageOpen(true)}
          >
            策略管理
          </Button>
          <Button type="button" size="sm" className="h-9 px-3" onClick={() => openEntry()}>
            录入
          </Button>
        </div>
      </div>

      <Card size="sm" className="flex min-h-0 flex-1 flex-col max-md:flex-none">
        <CardContent className="min-h-0 flex-1 overflow-y-auto overscroll-contain pr-1 max-md:flex-none max-md:overflow-visible max-md:pr-0">
          {loading ? (
            <ChartSkeleton />
          ) : rows.length === 0 ? (
            metricSource === "auto" ? (
              <EmptyState
                icon={LineChartIcon}
                title="该区间暂无自动指标"
                description="自动指标由每日筛选计算。历史区间可在策略追踪页「历史 → 补齐历史」生成后再回来查看。"
                action={
                  <Button type="button" onClick={() => navigate("/tracking")}>
                    去策略追踪
                  </Button>
                }
              />
            ) : (
              <EmptyState
                icon={LineChartIcon}
                title="暂无指标数据"
                description="请先录入每日指标，再查看走势。"
                action={
                  <Button type="button" onClick={() => openEntry()}>
                    去录入
                  </Button>
                }
              />
            )
          ) : visibleGroups.length === 0 && selectedIds.length === 0 ? (
            <EmptyState
              icon={LineChartIcon}
              title="请勾选策略"
              description="至少选择一个交易策略后才会绘图。"
            />
          ) : visibleGroups.length === 0 ? (
            <EmptyState
              icon={LineChartIcon}
              title={metricSource === "auto" ? "所选策略该区间没有自动指标" : "所选策略暂无数据"}
              description={
                metricSource === "auto"
                  ? "换一个日期范围，或在策略追踪页「历史 → 补齐历史」生成自动指标。"
                  : "换个日期范围，或勾选其他交易策略。"
              }
            />
          ) : (
            <ChartGrid
              groups={visibleGroups}
              strategyMetrics={strategyMetrics}
              pickerOpenId={gridPickerId}
              onPickerOpenChange={setGridPickerId}
              onToggleMetric={toggleStrategyMetric}
              sealThreshold={sealThreshold}
              isMobile={isMobile}
              focusDate={focusDate}
              onChartClick={onChartClick}
            />
          )}
        </CardContent>
      </Card>

      <Dialog
        open={overviewOpen}
        onOpenChange={(open) => {
          setOverviewOpen(open)
          setOverviewPickerId(null)
          setGridPickerId(null)
        }}
      >
        <DialogContent
          className="flex h-[min(92vh,56rem)] w-[min(96vw,80rem)] max-w-none flex-col overflow-hidden sm:max-w-none max-md:h-[calc(100dvh-1rem)] max-md:w-[calc(100vw-1rem)] max-md:max-w-[calc(100vw-1rem)] max-md:p-3"
          onPointerDownOutside={(e) => {
            const t = e.target
            if (t instanceof Element && t.closest("[data-slot=popover-content]")) e.preventDefault()
          }}
          onFocusOutside={(e) => {
            const t = e.target
            if (t instanceof Element && t.closest("[data-slot=popover-content]")) e.preventDefault()
          }}
          onInteractOutside={(e) => {
            const t = e.target
            if (t instanceof Element && t.closest("[data-slot=popover-content]")) e.preventDefault()
          }}
        >
          <DialogHeader>
            <DialogTitle>图表全览</DialogTitle>
          </DialogHeader>
          <div className="min-h-0 flex-1 overflow-auto pr-1">
            <ChartGrid
              groups={visibleGroups}
              strategyMetrics={strategyMetrics}
              pickerOpenId={overviewPickerId}
              onPickerOpenChange={setOverviewPickerId}
              onToggleMetric={toggleStrategyMetric}
              sealThreshold={sealThreshold}
              isMobile={isMobile}
              focusDate={focusDate}
              onChartClick={onChartClick}
              tall
            />
          </div>
        </DialogContent>
      </Dialog>

      <Sheet open={mobileFilterOpen} onOpenChange={setMobileFilterOpen}>
        <SheetContent
          side="bottom"
          className="max-h-[88dvh] overflow-y-auto rounded-t-2xl p-0 pb-[calc(env(safe-area-inset-bottom)+1rem)] md:hidden"
        >
          <SheetHeader className="border-b px-4 pt-4 pb-3 text-left">
            <SheetTitle>筛选与显示</SheetTitle>
          </SheetHeader>
          <div className="space-y-4 px-4 py-3">
            <div className="space-y-2">
              <div className="text-xs font-medium text-muted-foreground">日期范围</div>
              <div className="grid grid-cols-2 gap-2">
                <DatePicker
                  mode="filter"
                  value={from}
                  dates={existingDates}
                  onChange={(v) => {
                    setPinnedPreset(null)
                    patchParams({ from: v })
                  }}
                />
                <DatePicker
                  mode="filter"
                  value={to}
                  dates={existingDates}
                  onChange={(v) => {
                    setPinnedPreset(null)
                    patchParams({ to: v })
                  }}
                />
              </div>
            </div>
            <div className="space-y-2">
              <div className="text-xs font-medium text-muted-foreground">交易策略</div>
              <Popover open={strategyPickerOpen} onOpenChange={setStrategyPickerOpen}>
                <PopoverTrigger asChild>
                  <Button
                    type="button"
                    variant="outline"
                    role="combobox"
                    aria-expanded={strategyPickerOpen}
                    className="h-9 w-full justify-between font-normal"
                  >
                    <span className="truncate">{strategyLabel}</span>
                    <ChevronsUpDown className="size-4 opacity-50" />
                  </Button>
                </PopoverTrigger>
                <PopoverContent align="start" className="z-[90] w-[var(--radix-popover-trigger-width)] p-0">
                  <Command>
                    <CommandInput placeholder="搜索交易策略" />
                    <CommandList>
                      <CommandEmpty>未找到交易策略</CommandEmpty>
                      <CommandGroup>
                        {strategies.map((s) => (
                          <CommandItem
                            key={s.id}
                            value={s.name}
                            data-checked={selectedIds.includes(s.id) || undefined}
                            onSelect={() => toggleStrategy(s.id)}
                          >
                            {s.is_active ? s.name : `${s.name}（已停用）`}
                          </CommandItem>
                        ))}
                      </CommandGroup>
                    </CommandList>
                  </Command>
                </PopoverContent>
              </Popover>
            </div>
            <div className="space-y-2">
              <div className="text-xs font-medium text-muted-foreground">显示指标</div>
              <MetricPicker
                selected={globalMetrics}
                open={globalMetricOpen}
                onOpenChange={setGlobalMetricOpen}
                onToggle={toggleGlobalMetric}
              />
            </div>
            <div className="space-y-2">
              <div className="text-xs font-medium text-muted-foreground">封板率阈值（%）</div>
              <div className="flex items-center gap-2">
                <Input
                  type="number"
                  min={0}
                  max={100}
                  step={1}
                  inputMode="numeric"
                  className="h-9 w-24 tabular-nums"
                  value={thresholdDraft}
                  onChange={(e) => setThresholdDraft(e.target.value)}
                  onBlur={() => applySealThreshold(thresholdDraft)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter") e.currentTarget.blur()
                  }}
                  aria-label="封板率阈值百分比"
                />
                <span className="text-xs text-muted-foreground">%</span>
              </div>
            </div>
            <div className="space-y-2">
              <div className="text-xs font-medium text-muted-foreground">指标来源</div>
              <div className="inline-flex h-9 items-center rounded-full border border-border bg-[var(--ui-surface-subtle)] p-0.5">
                <Button
                  type="button"
                  size="sm"
                  variant={metricSource === "manual" ? "default" : "ghost"}
                  className="h-8 px-4"
                  onClick={() => setMetricSource("manual")}
                >
                  手动
                </Button>
                <Button
                  type="button"
                  size="sm"
                  variant={metricSource === "auto" ? "default" : "ghost"}
                  className="h-9 px-4"
                  onClick={() => setMetricSource("auto")}
                >
                  自动
                </Button>
              </div>
            </div>
            <Button
              type="button"
              variant="outline"
              className="h-9 w-full"
              disabled={visibleGroups.length === 0}
              onClick={() => {
                setMobileFilterOpen(false)
                setOverviewOpen(true)
              }}
            >
              <Expand className="size-4" />
              打开图表全览
            </Button>
          </div>
        </SheetContent>
      </Sheet>

      <MetricsEntryDialog
        open={entryOpen}
        onOpenChange={setEntryOpen}
        date={entryDate}
        dates={existingDates}
        onSaved={onMetricsSaved}
        onNeedStrategies={() => setManageOpen(true)}
      />
      <StrategyManageDialog
        open={manageOpen}
        onOpenChange={setManageOpen}
        onChanged={() => {
          listStrategies()
            .then((list) => {
              setStrategies(list)
              setSelectedIds((prev) => prev.filter((id) => list.some((s) => s.id === id)))
            })
            .catch(() => {})
          setReloadTick((n) => n + 1)
        }}
      />

      <AlertDialog open={pendingDate !== null} onOpenChange={(open) => !open && setPendingDate(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>该日暂无复盘，是否新建？</AlertDialogTitle>
            <AlertDialogDescription>
              {pendingDate ? `${pendingDate} 还没有复盘记录。确认后将打开编辑页。` : ""}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>取消</AlertDialogCancel>
            <AlertDialogAction
              onClick={() => {
                if (!pendingDate) return
                navigate(notesPath({ date: pendingDate, from, to, strategy_id: notesStrategy() }))
              }}
            >
              新建复盘
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}

function formatChartPercent(n: number): string {
  return `${n.toFixed(1)}%`
}

function barDateLabel(iso: string): string {
  if (iso.length < 10) return iso
  return `${iso.slice(0, 4)}.${Number(iso.slice(5, 7))}.${Number(iso.slice(8, 10))} ${weekdayLabel(iso)}`
}

function SealTrend({ mean, latest }: { mean: number | null; latest: number | null }) {
  if (mean === null || latest === null) return null
  const diff = Math.round((mean - latest) * 10) / 10
  if (diff > 0) return <ArrowUp className="size-3 text-error" aria-label="均值高于今日" />
  if (diff < 0) return <ArrowDown className="size-3 text-success" aria-label="均值低于今日" />
  return <Minus className="size-3 text-muted-foreground" aria-label="均值等于今日" />
}

function strategySealMean(data: ChartRow[]): number | null {
  let limit = 0
  let failed = 0
  for (const r of data) {
    limit += r.limit_up_count
    failed += r.failed_limit_count
  }
  const touch = limit + failed
  if (touch === 0) return null
  return (limit / touch) * 100
}

function thresholdDayCounts(
  data: ChartRow[],
  threshold: number
): { above: number; equal: number; below: number } {
  let above = 0
  let equal = 0
  let below = 0
  for (const r of data) {
    const v = Math.round(r.seal_rate * 10) / 10
    if (v > threshold) above += 1
    else if (v === threshold) equal += 1
    else below += 1
  }
  return { above, equal, below }
}

function chartActiveDate(state: unknown): string | null {
  if (!state || typeof state !== "object") return null
  const payload = (state as { activePayload?: { payload?: { date?: string } }[] }).activePayload
  return payload?.[0]?.payload?.date ?? null
}

function ChartGrid({
  groups,
  strategyMetrics,
  pickerOpenId,
  onPickerOpenChange,
  onToggleMetric,
  sealThreshold,
  isMobile,
  focusDate,
  onChartClick,
  tall = false,
}: {
  groups: { strategy: Strategy; data: ChartRow[] }[]
  strategyMetrics: StoredStrategyMetrics
  pickerOpenId: number | null
  onPickerOpenChange: (id: number | null) => void
  onToggleMetric: (id: number, key: MetricKey) => void
  sealThreshold: number
  isMobile: boolean
  focusDate: string | null
  onChartClick: (state: unknown) => void
  tall?: boolean
}) {
  const columns = isMobile ? [groups] : [groups.filter((_, i) => i % 2 === 0), groups.filter((_, i) => i % 2 === 1)]
  return (
    <div className={isMobile ? "grid gap-4" : "grid grid-cols-2 items-start gap-4"}>
      {columns.map((column, ci) => (
        <div key={ci} className="grid min-w-0 content-start gap-4">
          {column.map((group) => (
            <ChartGroup
              key={group.strategy.id}
              group={group}
              selected={metricsForStrategy(strategyMetrics, group.strategy.id)}
              pickerOpen={pickerOpenId === group.strategy.id}
              onPickerOpenChange={(open) => onPickerOpenChange(open ? group.strategy.id : null)}
              onToggleMetric={(key) => onToggleMetric(group.strategy.id, key)}
              sealThreshold={sealThreshold}
              isMobile={isMobile}
              focusDate={focusDate}
              onChartClick={onChartClick}
              tall={tall}
            />
          ))}
        </div>
      ))}
    </div>
  )
}

function ChartGroup({
  group,
  selected,
  pickerOpen,
  onPickerOpenChange,
  onToggleMetric,
  sealThreshold,
  isMobile,
  focusDate,
  onChartClick,
  tall,
}: {
  group: { strategy: Strategy; data: ChartRow[] }
  selected: MetricKey[]
  pickerOpen: boolean
  onPickerOpenChange: (open: boolean) => void
  onToggleMetric: (key: MetricKey) => void
  sealThreshold: number
  isMobile: boolean
  focusDate: string | null
  onChartClick: (state: unknown) => void
  tall: boolean
}) {
  const [hoverDate, setHoverDate] = useState<string | null>(null)
  const today = todayISO()
  const metrics = METRIC_OPTIONS.filter((m) => selected.includes(m.key))
  const name = group.strategy.is_active
    ? group.strategy.name
    : `${group.strategy.name}（已停用）`
  const detail = group.strategy.current_detail.trim().replace(/\s+/g, " ")
  const latestDate = group.data.reduce(
    (acc, r) => (r.date > acc ? r.date : acc),
    group.data[0]?.date ?? today
  )
  const barDate = hoverDate ?? latestDate
  const row = group.data.find((r) => r.date === barDate)
  const latestRow = group.data.find((r) => r.date === latestDate)
  const mean = strategySealMean(group.data)
  const days = thresholdDayCounts(group.data, sealThreshold)
  const totalDays = group.data.length
  const dash = "—"
  return (
    <section
      className="site-glass-soft grid h-fit min-w-0 content-start gap-1 self-start rounded-[20px] p-3 sm:p-4"
      onMouseLeave={() => setHoverDate(null)}
    >
      <h3 className="flex min-h-5 min-w-0 items-start gap-1 md:items-center">
        <span className="flex min-w-0 flex-1 items-baseline gap-1.5 overflow-hidden max-md:w-full max-md:flex-col max-md:items-start max-md:gap-0.5">
          <span className="max-w-full shrink-0 truncate text-xs font-medium md:shrink-0">{name}</span>
          {detail ? (
            <span className="min-w-0 flex-1 truncate text-[11px] font-normal text-muted-foreground md:text-xs max-md:w-full max-md:whitespace-normal max-md:line-clamp-2">{detail}</span>
          ) : null}
        </span>
        <MetricPicker
          selected={selected}
          open={pickerOpen}
          onOpenChange={onPickerOpenChange}
          onToggle={onToggleMetric}
          compact
        />
      </h3>
      <div className="flex min-w-0 items-center justify-between gap-2 pr-2.5 text-xs tabular-nums text-muted-foreground max-md:flex-col max-md:items-start max-md:gap-1 max-md:pr-0">
        <span className="shrink-0" title="日期">{barDateLabel(barDate)}</span>
        <div className="flex min-w-0 flex-wrap items-center justify-end gap-x-2.5 gap-y-0.5 max-md:justify-start max-md:gap-x-3">
          <span title="涨停">{`涨停 ${row ? row.limit_up_count : dash}`}</span>
          <span title="炸板">{`炸板 ${row ? row.failed_limit_count : dash}`}</span>
          <span className="inline-flex items-center gap-0.5" title="封板率 当日·区间均值">
            <span>{`封板率 ${row ? formatChartPercent(row.seal_rate) : dash}·均 ${mean === null ? dash : formatChartPercent(mean)}`}</span>
            <SealTrend mean={mean} latest={latestRow ? latestRow.seal_rate : null} />
          </span>
          <span className="text-error" title="高于阈值天数">{`${days.above}天`}</span>
          <span className="text-muted-foreground/70" title="等于阈值天数">{`${days.equal}天`}</span>
          <span className="text-success" title="低于阈值天数">{`${days.below}天`}</span>
          <span className="text-foreground" title="区间内有记录的天数">{`共${totalDays}天`}</span>
        </div>
      </div>
      <div className="grid gap-2" onMouseLeave={() => setHoverDate(null)}>
        {metrics.map((metric) => (
          <MiniChart
            key={metric.key}
            title={metric.label}
            data={group.data}
            metric={metric}
            sealThreshold={sealThreshold}
            isMobile={isMobile}
            focusDate={focusDate}
            onChartClick={onChartClick}
            onHoverDate={setHoverDate}
            tall={tall}
          />
        ))}
      </div>
    </section>
  )
}

function MiniChart({
  title,
  data,
  metric,
  sealThreshold,
  isMobile,
  focusDate,
  onChartClick,
  onHoverDate,
  tall = false,
}: {
  title: string
  data: ChartRow[]
  metric: (typeof METRIC_OPTIONS)[number]
  sealThreshold: number
  isMobile: boolean
  focusDate: string | null
  onChartClick: (state: unknown) => void
  onHoverDate?: (date: string | null) => void
  tall?: boolean
}) {
  const isRate = metric.kind === "rate"
  const isSeal = metric.key === "seal_rate"
  return (
    <div className="grid gap-2">
      <div className="text-xs text-muted-foreground">{title}</div>
      <ChartContainer
        config={chartConfig}
        className={
          tall
            ? "aspect-auto h-[200px] w-full md:h-[240px]"
            : "aspect-auto h-[140px] w-full md:h-[160px]"
        }
      >
        <LineChart
          accessibilityLayer
          data={data}
          margin={isMobile ? { left: 0, right: 8, top: 12, bottom: 0 } : { right: 12, top: 12 }}
          onClick={(state) => {
            const d = chartActiveDate(state)
            if (d) onHoverDate?.(d)
            onChartClick(state)
          }}
          onMouseMove={(state) => {
            const d = chartActiveDate(state)
            if (d) onHoverDate?.(d)
          }}
          onMouseLeave={() => onHoverDate?.(null)}
        >
          <CartesianGrid vertical={false} />
          <XAxis
            dataKey="date"
            tickLine={false}
            axisLine={false}
            tickMargin={8}
            interval={isMobile ? "preserveStartEnd" : undefined}
            minTickGap={isMobile ? 28 : 8}
            tickFormatter={(v: string) => (isMobile && v.length >= 10 ? v.slice(5) : v)}
          />
          <YAxis
            tickLine={false}
            axisLine={false}
            width={isMobile ? 44 : 40}
            tickCount={isMobile ? 4 : undefined}
            domain={isRate ? [0, 100] : undefined}
            tickFormatter={isRate ? (v: number) => `${v}%` : undefined}
          />
          {isSeal ? (
            <>
              <ReferenceArea
                y1={0}
                y2={sealThreshold}
                fill="var(--ui-success)"
                fillOpacity={isMobile ? 0.12 : 0.08}
                strokeOpacity={0}
                ifOverflow="visible"
              />
              <ReferenceArea
                y1={sealThreshold}
                y2={100}
                fill="var(--ui-error)"
                fillOpacity={isMobile ? 0.12 : 0.08}
                strokeOpacity={0}
                ifOverflow="visible"
              />
              <ReferenceLine
                y={sealThreshold}
                stroke="var(--ui-error)"
                strokeDasharray="6 4"
                strokeWidth={isMobile ? 1.5 : 1}
                ifOverflow="visible"
                label={{
                  value: `${sealThreshold}%`,
                  position: "insideTopRight",
                  fill: "var(--muted-foreground)",
                  fontSize: isMobile ? 10 : 11,
                }}
              />
            </>
          ) : null}
          <ChartTooltip
            trigger={isMobile ? "click" : "hover"}
            content={(props) => (
              <>
                <HoverDateReporter
                  active={props.active}
                  label={props.label}
                  onDate={onHoverDate}
                />
                <SingleTooltip
                  active={props.active}
                  payload={props.payload as unknown as TooltipItem[]}
                  label={typeof props.label === "string" ? props.label : undefined}
                  isRate={isRate}
                />
              </>
            )}
          />
          {focusDate ? (
            <ReferenceLine
              x={focusDate}
              stroke="var(--foreground)"
              strokeDasharray="4 4"
              ifOverflow="visible"
            />
          ) : null}
          <Line
            type="monotone"
            dataKey={metric.key}
            stroke={`var(--color-${metric.key})`}
            strokeWidth={2}
            dot={isMobile ? { r: 2.5 } : false}
            activeDot={{ r: 6 }}
          />
        </LineChart>
      </ChartContainer>
    </div>
  )
}

function HoverDateReporter({
  active,
  label,
  onDate,
}: {
  active?: boolean
  label?: string | number
  onDate?: (date: string | null) => void
}) {
  useEffect(() => {
    if (!onDate) return
    if (active && typeof label === "string" && label) onDate(label)
  }, [active, label, onDate])
  return null
}

type TooltipItem = {
  dataKey?: string | number
  name?: string
  value?: number | string
  color?: string
  payload?: {
    source?: string
    corrected_at?: string
    auto_total_picks?: number
    auto_limit_up_count?: number
    auto_failed_limit_count?: number
  }
}

function SingleTooltip({
  active,
  payload,
  label,
  isRate,
}: {
  active?: boolean
  payload?: TooltipItem[]
  label?: string
  isRate: boolean
}) {
  if (!active || !payload?.length) return null
  const item = payload[0]
  const source = item.payload?.source
  const correctedAt = item.payload?.corrected_at
  const autoTotal = item.payload?.auto_total_picks
  const key = String(item.dataKey ?? item.name ?? "")
  const cfg = chartConfig[key as keyof typeof chartConfig]
  const text = isRate ? `${Number(item.value).toFixed(1)}%` : String(item.value ?? "")
  return (
    <div className="max-w-[min(100vw-2rem,16rem)] rounded-[14px] border border-border bg-popover px-3 py-2 text-xs shadow-[var(--ui-shadow-md)] backdrop-blur-xl">
      <div className="mb-1 flex items-center gap-1.5 font-medium">
        <span>{label}</span>
        <SourceBadge source={source} />
        <SourceHint source={source} />
      </div>
      <div className="flex items-center gap-2">
        <span className="size-2 rounded-full" style={{ background: item.color }} />
        <span>{cfg?.label ?? key}</span>
        <span className="ml-auto tabular-nums">{text}</span>
      </div>
      {correctedAt ? (
        <div className="mt-1 border-t pt-1 text-[10px] text-muted-foreground">
          已人工修正
          {typeof autoTotal === "number" ? `（原自动 total_picks=${autoTotal}）` : ""}
          <span className="ml-1">· {correctedAt.replace("T", " ").slice(0, 16)}</span>
        </div>
      ) : null}
    </div>
  )
}
