import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { AlertTriangle, CheckCircle2, Database, Gauge, Loader2, RotateCcw } from "lucide-react"
import { getRouting, type RateLimitStatus } from "@/api/datasource"
import {
  getScheduleSession,
  listScheduleRuns,
  runSchedule,
  type ScheduleRun,
  type ScheduleSession,
} from "@/api/schedule"
import {
  isTradingDay,
  lastTradingDayOnOrBefore,
  noteDateLabel,
  todayISO,
} from "@/lib/date"
import { datasetShortLabel } from "@/lib/datasets"
import { isConnectionError } from "@/lib/http"
import { toast } from "sonner"
import { toastApiError } from "@/lib/notify"
import { Button } from "@/components/ui/button"

const POLL_MS = 15000

function timeLabel(rfc3339: string | null | undefined): string {
  if (!rfc3339) return ""
  const d = new Date(rfc3339)
  if (Number.isNaN(d.getTime())) return ""
  return `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`
}

function shiftISO(iso: string, days: number): string {
  const d = new Date(Number(iso.slice(0, 4)), Number(iso.slice(5, 7)) - 1, Number(iso.slice(8, 10)))
  d.setDate(d.getDate() + days)
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`
}

// tradingDaysBetween returns the trading days strictly after `from` up to and
// including `to`, in ascending order.
function tradingDaysBetween(from: string, to: string): string[] {
  if (!from || from >= to) return []
  const out: string[] = []
  let cur = shiftISO(from, 1)
  for (let i = 0; i < 4000 && cur <= to; i++) {
    if (isTradingDay(cur)) out.push(cur)
    cur = shiftISO(cur, 1)
  }
  return out
}

type Status = {
  latestComplete: string | null
  missing: string[]
  session: ScheduleSession | null
  rateLimit: RateLimitStatus | null
  routingUnavailable: boolean
  loaded: boolean
}

function useDataStatus() {
  const [status, setStatus] = useState<Status>({
    latestComplete: null,
    missing: [],
    session: null,
    rateLimit: null,
    routingUnavailable: false,
    loaded: false,
  })
  const [refreshing, setRefreshing] = useState(false)
  const [retrying, setRetrying] = useState<string | null>(null)
  const timer = useRef<number | null>(null)

  const load = useCallback(async () => {
    setRefreshing(true)
    const today = todayISO()
    const [runsRes, sessionRes, routingRes] = await Promise.allSettled([
      listScheduleRuns(100),
      getScheduleSession(),
      getRouting(),
    ])

    const runs: ScheduleRun[] = runsRes.status === "fulfilled" ? runsRes.value : []
    const session: ScheduleSession | null =
      sessionRes.status === "fulfilled" ? sessionRes.value : null
    const routingUnavailable =
      routingRes.status === "rejected" &&
      (isConnectionError(routingRes.reason) ||
        (routingRes.reason instanceof Error && /unavailable|503/i.test(routingRes.reason.message)))
    const rateLimit =
      routingRes.status === "fulfilled" ? routingRes.value.rate_limit ?? null : null

    const successfulDates = new Set(
      runs.filter((r) => r.status === "success").map((r) => r.date)
    )
    const latestComplete =
      successfulDates.size > 0 ? [...successfulDates].sort().at(-1) ?? null : null

    // Past trading days (strictly before today) that never completed are gaps.
    // Today only counts as missing once its session is flagged needs_attention;
    // before the post-close run starts it is not yet a gap.
    const lastTrading = lastTradingDayOnOrBefore(today)
    const missing: string[] = []
    if (latestComplete) {
      for (const d of tradingDaysBetween(latestComplete, lastTrading)) {
        if (d >= today) continue
        if (!successfulDates.has(d)) missing.push(d)
      }
    }
    if (
      session != null &&
      session.date === today &&
      session.status === "needs_attention" &&
      !successfulDates.has(today)
    ) {
      missing.push(today)
    }

    setStatus({
      latestComplete,
      missing,
      session,
      rateLimit,
      routingUnavailable,
      loaded: true,
    })
    setRefreshing(false)
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  // Auto-refresh while a collection round is in progress.
  useEffect(() => {
    const active =
      status.session != null &&
      (status.session.status === "running" || status.session.status === "pending")
    if (!active) {
      if (timer.current) {
        window.clearInterval(timer.current)
        timer.current = null
      }
      return
    }
    timer.current = window.setInterval(() => void load(), POLL_MS)
    return () => {
      if (timer.current) {
        window.clearInterval(timer.current)
        timer.current = null
      }
    }
  }, [status.session, load])

  const retry = useCallback(
    async (date: string) => {
      setRetrying(date)
      try {
        const run = await runSchedule(date)
        toast.success(`补齐 ${noteDateLabel(date)} 完成：${run.status}`)
        await load()
      } catch (err) {
        toastApiError(err, `补齐 ${noteDateLabel(date)} 失败`)
      } finally {
        setRetrying(null)
      }
    },
    [load]
  )

  return { ...status, refreshing, retrying, retry, reload: load }
}

function RateLimitBadge({ rateLimit }: { rateLimit: RateLimitStatus | null }) {
  if (!rateLimit) return null
  const limited = rateLimit.rate_limited || rateLimit.backing_off
  if (limited) {
    const remain = Math.max(0, Math.round(rateLimit.backoff_remaining_seconds))
    return (
      <span className="inline-flex items-center gap-1.5 rounded-md bg-destructive/10 px-2 py-1 text-xs text-destructive">
        <AlertTriangle className="size-3.5" />
        上游限流中
        {rateLimit.last_limited_at ? (
          <span className="text-destructive/80">最近 {timeLabel(rateLimit.last_limited_at)}</span>
        ) : null}
        {remain > 0 ? <span className="text-destructive/80">退避剩余 {remain}s</span> : null}
      </span>
    )
  }
  return (
    <span className="inline-flex items-center gap-1.5 rounded-md bg-muted px-2 py-1 text-xs text-muted-foreground">
      <Gauge className="size-3.5" />
      限流正常
    </span>
  )
}

function SessionProgress({ session }: { session: ScheduleSession }) {
  if (session.status === "running" || session.status === "pending") {
    const total = session.datasets.length
    const done = session.complete_datasets.length
    const pending = session.incomplete_datasets.map(datasetShortLabel).join("、")
    return (
      <span className="inline-flex items-center gap-1.5 rounded-md bg-sky-500/10 px-2 py-1 text-xs text-sky-600 dark:text-sky-400">
        <Loader2 className="size-3.5 animate-spin" />
        补齐中 第 {session.round} 轮 · 已齐 {done}/{total}
        {pending ? <span className="text-sky-600/80 dark:text-sky-400/80">待补 {pending}</span> : null}
        {session.next_retry_at ? (
          <span className="text-sky-600/80 dark:text-sky-400/80">
            下次 {timeLabel(session.next_retry_at)}
          </span>
        ) : null}
      </span>
    )
  }
  if (session.status === "needs_attention") {
    const pending = session.incomplete_datasets.map(datasetShortLabel).join("、")
    return (
      <span className="inline-flex items-center gap-1.5 rounded-md bg-amber-500/10 px-2 py-1 text-xs text-amber-600 dark:text-amber-400">
        <AlertTriangle className="size-3.5" />
        需人工关注{pending ? `：${pending} 未齐` : ""}
      </span>
    )
  }
  if (session.status === "success") {
    return (
      <span className="inline-flex items-center gap-1.5 rounded-md bg-emerald-500/10 px-2 py-1 text-xs text-emerald-600 dark:text-emerald-400">
        <CheckCircle2 className="size-3.5" />
        今日数据已完整
      </span>
    )
  }
  return null
}

export function DataStatusBar() {
  const { latestComplete, missing, session, rateLimit, routingUnavailable, loaded, refreshing, retrying, retry, reload } =
    useDataStatus()

  const missingLabel = useMemo(
    () => missing.map((d) => noteDateLabel(d)).join("、"),
    [missing]
  )

  if (!loaded) return null

  return (
    <div className="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-1.5 border-b bg-muted/30 px-4 py-1.5 text-xs md:px-6">
      <span className="inline-flex items-center gap-1.5 font-medium text-foreground">
        <Database className="size-3.5 text-muted-foreground" />
        数据已更新至
        <span className="tabular-nums">
          {latestComplete ? noteDateLabel(latestComplete) : "暂无完整数据"}
        </span>
      </span>

      {missing.length > 0 ? (
        <span className="inline-flex flex-wrap items-center gap-1.5">
          <span className="inline-flex items-center gap-1.5 rounded-md bg-amber-500/10 px-2 py-1 text-amber-600 dark:text-amber-400">
            <AlertTriangle className="size-3.5" />
            缺失 {missingLabel}
          </span>
          {missing.map((d) => (
            <Button
              key={d}
              type="button"
              variant="ghost"
              size="xs"
              onClick={() => void retry(d)}
              disabled={retrying === d}
            >
              {retrying === d ? <Loader2 className="animate-spin" /> : <RotateCcw />}
              补齐 {noteDateLabel(d)}
            </Button>
          ))}
        </span>
      ) : null}

      {session ? <SessionProgress session={session} /> : null}

      {routingUnavailable ? (
        <span className="inline-flex items-center gap-1.5 rounded-md bg-destructive/10 px-2 py-1 text-destructive">
          <AlertTriangle className="size-3.5" />
          数据源服务不可用
        </span>
      ) : (
        <RateLimitBadge rateLimit={rateLimit} />
      )}

      <div className="flex-1" />
      <Button
        type="button"
        variant="ghost"
        size="xs"
        onClick={() => void reload()}
        disabled={refreshing}
        aria-label="刷新数据状态"
      >
        <RotateCcw className={refreshing ? "animate-spin" : ""} />
        刷新
      </Button>
    </div>
  )
}

export default DataStatusBar
