import { useCallback, useEffect, useState } from "react"
import {
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Clock,
  Loader2,
  Play,
  RefreshCw,
  RotateCcw,
  SkipForward,
  XCircle,
} from "lucide-react"
import {
  getScheduleConfig,
  listScheduleRuns,
  retryScheduleRun,
  runSchedule,
  type ScheduleConfig,
  type ScheduleRun,
  type ScheduleStep,
} from "@/api/schedule"
import { todayISO } from "@/lib/date"
import { toast } from "sonner"
import { toastApiError } from "@/lib/notify"
import { ListSkeleton } from "@/components/skeletons"
import { Button } from "@/components/ui/button"
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card"
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table"

const STATUS_STYLE: Record<string, string> = {
  success: "text-emerald-500",
  skipped: "text-amber-500",
  failed: "text-destructive",
  running: "text-muted-foreground",
}

const TRIGGER_LABEL: Record<string, string> = {
  auto: "定时",
  manual: "手动",
  retry: "重试",
}

function StatusIcon({ status }: { status: string }) {
  if (status === "success") return <CheckCircle2 className="size-4 text-emerald-500" />
  if (status === "running") return <Loader2 className="size-4 animate-spin text-muted-foreground" />
  if (status === "skipped") return <SkipForward className="size-4 text-amber-500" />
  return <XCircle className="size-4 text-destructive" />
}

function stepSummary(steps: ScheduleStep[]): string {
  if (!steps || steps.length === 0) return "—"
  return steps
    .map((s) => {
      const mark = s.status === "success" ? "ok" : s.status === "failed" ? "fail" : s.status
      return `${s.name}:${mark}`
    })
    .join(" › ")
}

function StepDetail({ steps }: { steps: ScheduleStep[] }) {
  if (!steps || steps.length === 0) {
    return <p className="text-xs text-muted-foreground">无步骤记录</p>
  }
  return (
    <div className="space-y-1.5">
      {steps.map((s, i) => (
        <div key={`${s.name}-${i}`} className="flex items-start gap-2 text-[11px]">
          <span className={`mt-0.5 ${STATUS_STYLE[s.status] ?? ""}`}>
            <StatusIcon status={s.status} />
          </span>
          <div className="min-w-0 flex-1">
            <span className="font-medium">{s.name}</span>
            <span className="ml-2 text-muted-foreground">{s.status}</span>
            {s.rows != null ? <span className="ml-2 text-muted-foreground">{s.rows}行</span> : null}
            {s.run_id ? <span className="ml-2 text-muted-foreground">run #{s.run_id}</span> : null}
            {s.detail ? <div className="text-muted-foreground">{s.detail}</div> : null}
            {s.error ? <div className="break-all text-destructive">{s.error}</div> : null}
          </div>
        </div>
      ))}
    </div>
  )
}

function RunRow({ run, onRetry }: { run: ScheduleRun; onRetry: (run: ScheduleRun) => void }) {
  const [open, setOpen] = useState(false)
  const [retrying, setRetrying] = useState(false)

  async function retry() {
    setRetrying(true)
    try {
      await onRetry(run)
    } finally {
      setRetrying(false)
    }
  }

  const canRetry = run.status === "failed" || run.status === "skipped"

  return (
    <>
      <TableRow>
        <TableCell className="w-6">
          <button
            type="button"
            className="inline-flex size-5 items-center justify-center rounded text-muted-foreground hover:bg-muted"
            aria-label={open ? "收起" : "展开"}
            onClick={() => setOpen((v) => !v)}
          >
            {open ? <ChevronDown className="size-4" /> : <ChevronRight className="size-4" />}
          </button>
        </TableCell>
        <TableCell className="whitespace-nowrap text-xs text-muted-foreground">
          {run.started_at?.replace("T", " ").slice(0, 19)}
        </TableCell>
        <TableCell className="tabular-nums">{run.date}</TableCell>
        <TableCell>{TRIGGER_LABEL[run.trigger] ?? run.trigger}</TableCell>
        <TableCell>
          <span className={`inline-flex items-center gap-1.5 ${STATUS_STYLE[run.status] ?? ""}`}>
            <StatusIcon status={run.status} />
            {run.status}
          </span>
        </TableCell>
        <TableCell className="max-w-[280px] truncate text-xs text-muted-foreground" title={stepSummary(run.steps)}>
          {stepSummary(run.steps)}
        </TableCell>
        <TableCell className="text-right">
          {canRetry ? (
            <Button type="button" variant="ghost" size="xs" onClick={() => void retry()} disabled={retrying}>
              {retrying ? <Loader2 className="animate-spin" /> : <RotateCcw />}
              重试
            </Button>
          ) : (
            <span className="text-xs text-muted-foreground">—</span>
          )}
        </TableCell>
      </TableRow>
      {open ? (
        <TableRow>
          <TableCell colSpan={7} className="bg-muted/40">
            <div className="space-y-2 py-1">
              <div className="text-[11px] font-medium text-muted-foreground">执行步骤</div>
              <StepDetail steps={run.steps} />
              {run.error ? (
                <div>
                  <div className="mb-1 text-[11px] font-medium text-muted-foreground">错误</div>
                  <pre className="whitespace-pre-wrap break-all rounded bg-background/60 p-2 text-[11px] text-destructive">
                    {run.error}
                  </pre>
                </div>
              ) : null}
              {run.retry_of ? (
                <div className="text-[11px] text-muted-foreground">重试自 run #{run.retry_of}</div>
              ) : null}
            </div>
          </TableCell>
        </TableRow>
      ) : null}
    </>
  )
}

export function SchedulerPage() {
  const [config, setConfig] = useState<ScheduleConfig | null>(null)
  const [runs, setRuns] = useState<ScheduleRun[] | null>(null)
  const [loading, setLoading] = useState(true)
  const [running, setRunning] = useState(false)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const [cfg, list] = await Promise.all([
        getScheduleConfig().catch(() => null),
        listScheduleRuns(50),
      ])
      setConfig(cfg)
      setRuns(list)
    } catch (err) {
      toastApiError(err, "加载调度状态失败")
      setRuns([])
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  async function runNow() {
    setRunning(true)
    try {
      const run = await runSchedule(todayISO())
      toast.success(`执行完成：${run.status}`)
      await load()
    } catch (err) {
      toastApiError(err, "触发调度失败")
    } finally {
      setRunning(false)
    }
  }

  async function retry(run: ScheduleRun) {
    try {
      const next = await retryScheduleRun(run.id)
      toast.success(`重试完成：${next.status}`)
      await load()
    } catch (err) {
      toastApiError(err, "重试失败")
    }
  }

  return (
    <div className="mx-auto w-full max-w-6xl space-y-4 p-4 md:p-6">
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <Clock className="size-4" />
            定时调度
          </CardTitle>
          <CardDescription>
            盘后自动采集全市场数据并计算自动选股指标，记录每次执行状态，失败可重试
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="flex flex-wrap items-center gap-x-6 gap-y-2 text-sm">
            <span>
              状态：
              {config?.enabled ? (
                <span className="text-emerald-500">已启用</span>
              ) : (
                <span className="text-muted-foreground">已停用</span>
              )}
            </span>
            <span className="text-muted-foreground">
              触发时间：<span className="tabular-nums text-foreground">{config?.time ?? "—"}</span>（交易日）
            </span>
            <span className="text-muted-foreground">
              数据集：{config?.datasets?.join(" / ") ?? "—"}
            </span>
          </div>
          <div className="flex flex-wrap gap-2">
            <Button type="button" onClick={() => void load()} disabled={loading}>
              <RefreshCw className={loading ? "animate-spin" : ""} />
              刷新
            </Button>
            <Button type="button" variant="secondary" onClick={() => void runNow()} disabled={running}>
              {running ? <Loader2 className="animate-spin" /> : <Play />}
              立即执行今日
            </Button>
          </div>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>执行记录</CardTitle>
          <CardDescription>最近 50 次，展开查看各步骤结果</CardDescription>
        </CardHeader>
        <CardContent>
          {loading ? (
            <ListSkeleton rows={6} />
          ) : runs && runs.length > 0 ? (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead />
                  <TableHead>时间</TableHead>
                  <TableHead>日期</TableHead>
                  <TableHead>触发</TableHead>
                  <TableHead>状态</TableHead>
                  <TableHead>步骤</TableHead>
                  <TableHead className="text-right">操作</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {runs.map((r) => (
                  <RunRow key={r.id} run={r} onRetry={retry} />
                ))}
              </TableBody>
            </Table>
          ) : (
            <p className="py-3 text-sm text-muted-foreground">暂无执行记录</p>
          )}
        </CardContent>
      </Card>
    </div>
  )
}

export default SchedulerPage
