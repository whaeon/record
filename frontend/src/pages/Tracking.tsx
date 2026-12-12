import { useCallback, useEffect, useMemo, useState } from "react"
import { CalendarDays, Loader2, Play, RefreshCw, Target } from "lucide-react"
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
import { DatePicker } from "@/components/date-picker"
import { EmptyState } from "@/components/empty-state"
import { ListSkeleton } from "@/components/skeletons"
import { PageHeader } from "@/components/page-header"
import { StockDetailDialog } from "@/components/stock-detail-dialog"
import { Button } from "@/components/ui/button"
import { lastTradingDayOnOrBefore, todayISO } from "@/lib/date"
import { toastApiError } from "@/lib/notify"
import { toast } from "sonner"
import { conditionText, explainIR } from "@/lib/strategy-ir"
import { cn } from "cn"

const BOARD_LABEL: Record<string, string> = {
  main: "主板",
  gem: "创业板",
  star: "科创板",
  bse: "北交所",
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
  if (pct > 0) return "text-red-600 dark:text-red-400"
  if (pct < 0) return "text-green-600 dark:text-green-400"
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
  const [strategies, setStrategies] = useState<Strategy[]>([])
  const [strategyID, setStrategyID] = useState<number | null>(null)
  const [days, setDays] = useState<SelectionPickDay[]>([])
  const [date, setDate] = useState(lastTradingDayOnOrBefore(todayISO()))
  const [data, setData] = useState<SelectionPickList | null>(null)
  const [loading, setLoading] = useState(true)
  const [loadingPicks, setLoadingPicks] = useState(false)
  const [running, setRunning] = useState(false)
  const [stock, setStock] = useState<{ code: string; date: string } | null>(null)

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

  const loadDays = useCallback(async (id: number) => {
    try {
      const list = await getStrategyPickDays(id)
      setDays(list)
      return list
    } catch (err) {
      toastApiError(err, "加载命中日期失败")
      return []
    }
  }, [])

  const loadPicks = useCallback(async (id: number, d: string) => {
    setLoadingPicks(true)
    try {
      const res = await getStrategyPicks(id, d)
      setData(res)
    } catch (err) {
      toastApiError(err, "加载命中票快照失败")
      setData(null)
    } finally {
      setLoadingPicks(false)
    }
  }, [])

  // Strategy change: load its snapshot dates and jump to the newest one.
  useEffect(() => {
    if (strategyID == null) return
    let cancelled = false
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
  }, [strategyID, date, loadPicks])

  const strategy = useMemo(
    () => strategies.find((s) => s.id === strategyID),
    [strategies, strategyID]
  )

  async function reload() {
    if (strategyID == null) return
    await loadDays(strategyID)
    await loadPicks(strategyID, date)
  }

  async function runSelection() {
    if (strategyID == null) return
    setRunning(true)
    try {
      await runStrategyAutoMetrics(strategyID, date)
      toast.success(`已按「${strategy?.name ?? strategyID}」重算 ${date} 的选股与命中票快照`)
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
    <div className="flex min-h-0 min-w-0 flex-1 flex-col gap-4 overflow-hidden">
      <PageHeader
        icon={Target}
        title="策略追踪"
        description="查看每个策略在指定交易日的命中票、筛选依据与快照时点说明。"
        className="shrink-0"
      />

      <p className="shrink-0 rounded-lg border border-border/60 bg-muted/25 px-3 py-2 text-[13px] text-muted-foreground">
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

      {data && data.total > 0 ? (
        <div className="shrink-0 rounded-lg border bg-card px-3 py-2.5">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-xs font-medium">筛选依据</span>
            <span className="text-[11px] text-muted-foreground">
              快照时点参数 · 策略修订 #{data.picks[0]?.strategy_revision_id || 0}
            </span>
          </div>
          <div className="mt-1.5 flex flex-wrap gap-1.5">
            {data.funnel && data.funnel.length > 0
              ? data.funnel.map((step, i) => (
                  <span
                    key={`${step.field}-${i}`}
                    className="inline-flex items-center gap-1 rounded border bg-muted/40 px-1.5 py-0.5 text-[11px] text-foreground"
                  >
                    {conditionText(step)}
                    <span className="font-semibold tabular-nums">{step.count}</span>
                    <span className="text-muted-foreground">只</span>
                  </span>
                ))
              : (data.ir?.conditions?.length ? explainIR(data.ir) : criteria(data.params)).map((c) => (
                  <span key={c} className="rounded border bg-muted/40 px-1.5 py-0.5 text-[11px] text-foreground">
                    {c}
                  </span>
                ))}
            {(!data.funnel || data.funnel.length === 0) &&
            (data.ir?.conditions?.length ? explainIR(data.ir) : criteria(data.params)).length === 0 ? (
              <span className="text-[11px] text-muted-foreground">无额外限制</span>
            ) : null}
          </div>
          <p className="mt-1.5 text-[11px] text-muted-foreground">
            以上条件同时满足才会命中，未列出的条件未启用；筛选以这些结构化参数为准，上方策略说明仅作解释。
            表格中的收盘、涨幅、振幅、自由流通市值、连板即判定所依据的当日值。
          </p>
        </div>
      ) : null}

      <div className="shrink-0 rounded-xl border border-border/60 bg-card px-3 py-2.5 text-sm shadow-[0_1px_2px_rgb(0_0_0/0.03)]">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
          <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
            <span>
              命中 <span className="font-semibold tabular-nums">{data?.total ?? 0}</span> 只
            </span>
            <span className="text-red-600 dark:text-red-400">
              涨停 <span className="font-semibold tabular-nums">{data?.limit_up ?? 0}</span>
            </span>
            <span className="text-amber-600 dark:text-amber-400">
              炸板 <span className="font-semibold tabular-nums">{data?.failed_limit ?? 0}</span>
            </span>
          </div>

          <span className="hidden h-4 w-px bg-border sm:block" aria-hidden />

          <div className="flex flex-wrap items-center gap-2">
            <select
              value={strategyID ?? ""}
              onChange={(e) => setStrategyID(Number(e.target.value))}
              className="app-control max-w-48"
              aria-label="选择策略"
            >
              {strategies.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                  {s.is_active ? "" : "（停用）"}
                </option>
              ))}
            </select>
            <DatePicker value={date} onChange={setDate} mode="entry" tradingOnly={false} compact />
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() => void reload()}
              disabled={loadingPicks}
              aria-label="刷新"
              title="刷新"
            >
              <RefreshCw className={loadingPicks ? "animate-spin" : ""} />
              刷新
            </Button>
            <Button type="button" size="sm" onClick={() => void runSelection()} disabled={running}>
              {running ? <Loader2 className="animate-spin" /> : <Play />}
              重算当日
            </Button>
          </div>

          <span className="ml-auto text-xs text-muted-foreground">
            {data ? (
              <>
                {data.metric_source === "manual" && data.total > 0 && data.metric_total !== data.total ? (
                  <span className="mr-2 text-amber-600 dark:text-amber-400">
                    手动指标 {data.metric_total} 只（引擎快照 {data.total} 只）
                  </span>
                ) : null}
                快照 {data.date}
                {data.picks[0]?.created_at
                  ? ` · 记录于 ${data.picks[0].created_at.replace("T", " ").slice(0, 16)}`
                  : ""}
              </>
            ) : (
              "该日期没有快照"
            )}
          </span>
        </div>

        <div className="mt-2 flex items-center gap-2 overflow-x-auto border-t border-border/50 pt-2">
          <CalendarDays className="size-3.5 shrink-0 text-muted-foreground" />
          <span className="shrink-0 text-[11px] text-muted-foreground">快照日</span>
          {days.length === 0 ? (
            <span className="text-[11px] text-muted-foreground">
              暂无快照；数据齐全后由定时调度生成，或点「重算当日」。
            </span>
          ) : (
            <>
              <div className="flex flex-wrap gap-1">
                {days.slice(0, 30).map((d) => (
                  <button
                    key={d.date}
                    type="button"
                    onClick={() => setDate(d.date)}
                    className={cn(
                      "rounded-md border px-1.5 py-0.5 text-[11px] tabular-nums transition-colors",
                      d.date === date
                        ? "border-primary bg-primary/10 font-medium text-foreground"
                        : "border-border text-muted-foreground hover:bg-muted"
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

      <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden rounded-xl border border-border/60 bg-card text-sm shadow-[0_1px_2px_rgb(0_0_0/0.03)]">
        {loadingPicks ? (
          <div className="min-h-0 flex-1 overflow-auto p-3">
            <ListSkeleton rows={8} />
          </div>
        ) : data && data.picks.length > 0 ? (
          <div className="min-h-0 min-w-0 flex-1 overflow-auto">
            <table className="w-full min-w-[760px] text-sm">
              <thead className="sticky top-0 z-10 bg-muted">
                <tr className="border-b text-left text-[11px] font-medium tracking-wide text-muted-foreground uppercase">
                  <th className="px-3 py-2 font-medium whitespace-nowrap">代码</th>
                  <th className="px-3 py-2 font-medium whitespace-nowrap">名称</th>
                  <th className="px-3 py-2 font-medium whitespace-nowrap">板块</th>
                  <th className="px-3 py-2 font-medium text-right whitespace-nowrap">收盘</th>
                  <th className="px-3 py-2 font-medium text-right whitespace-nowrap">涨幅</th>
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
                    className="cursor-pointer border-b transition-colors last:border-0 hover:bg-muted/35 focus-visible:bg-muted/50 focus-visible:outline-none"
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
                        <span className="rounded bg-red-600/10 px-1.5 py-0.5 text-xs text-red-600 dark:text-red-400">
                          涨停
                        </span>
                      ) : p.is_failed_limit ? (
                        <span className="rounded bg-amber-500/10 px-1.5 py-0.5 text-xs text-amber-600 dark:text-amber-400">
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
        ) : (
          <div className="flex min-h-0 flex-1 items-center justify-center px-3 py-8 text-center text-sm text-muted-foreground">
            {data && data.total === 0
              ? `${data.date} 该策略没有命中任何票（快照为空）。`
              : "该日期没有快照记录。"}
          </div>
        )}
      </div>

      <StockDetailDialog
        code={stock?.code ?? null}
        date={stock?.date}
        onClose={() => setStock(null)}
      />
    </div>
  )
}
