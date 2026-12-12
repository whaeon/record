import { useEffect, useRef, useState } from "react"
import { Loader2, RotateCcw, XCircle } from "lucide-react"
import {
  cancelBackfillJob,
  createBackfillJob,
  getBackfillJob,
  retryBackfillJob,
  type BackfillJob,
} from "@/api/datasource"
import { DatePicker } from "@/components/date-picker"
import { datasetLabel } from "@/lib/datasets"
import { toastApiError } from "@/lib/notify"
import { toast } from "sonner"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"

const POLL_MS = 2000
const TERMINAL = new Set(["success", "partial", "failed", "cancelled"])

const JOB_STATUS_LABEL: Record<string, string> = {
  pending: "排队中",
  running: "运行中",
  success: "成功",
  partial: "部分成功",
  failed: "失败",
  cancelled: "已取消",
}

function statusTone(status: string): string {
  switch (status) {
    case "success":
      return "text-emerald-600 dark:text-emerald-400"
    case "partial":
      return "text-amber-600 dark:text-amber-400"
    case "failed":
      return "text-destructive"
    case "cancelled":
      return "text-muted-foreground"
    default:
      return "text-sky-600 dark:text-sky-400"
  }
}

type BackfillJobDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  dataset: string
  initialFrom: string
  initialTo: string
  // When a job is supplied the dialog only monitors it. When omitted it shows
  // the create form and starts a new job.
  job?: BackfillJob | null
  onFinished?: () => void
}

// BackfillJobDialog creates (or monitors) one T-70 backfill job and shows its
// persisted progress. It polls the job endpoint until a terminal state.
export function BackfillJobDialog({
  open,
  onOpenChange,
  dataset,
  initialFrom,
  initialTo,
  job: initialJob = null,
  onFinished,
}: BackfillJobDialogProps) {
  const [from, setFrom] = useState(initialFrom)
  const [to, setTo] = useState(initialTo)
  const [job, setJob] = useState<BackfillJob | null>(initialJob)
  const [creating, setCreating] = useState(false)
  const [cancelling, setCancelling] = useState(false)
  const [retrying, setRetrying] = useState(false)
  // Bumped after each poll so a transient request error does not stop the
  // progress loop; a successful poll also updates job and reschedules.
  const [pollKey, setPollKey] = useState(0)
  const notifiedRef = useRef("")
  const initialJobID = initialJob?.id

  // Reset the form when the dialog opens for another dataset/range. Depend on
  // ids instead of object identity so parent refreshes do not reset progress.
  useEffect(() => {
    if (!open) return
    setFrom(initialFrom)
    setTo(initialTo)
    setJob(initialJob ?? null)
    notifiedRef.current = ""
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, dataset, initialFrom, initialTo, initialJobID])

  // Poll the active job until it reaches a terminal state.
  useEffect(() => {
    if (!job || TERMINAL.has(job.status)) return
    let stopped = false
    const timer = window.setTimeout(async () => {
      try {
        const next = await getBackfillJob(job.id)
        if (!stopped) setJob(next)
      } catch (err) {
        if (!stopped) toastApiError(err, "查询回填进度失败")
      } finally {
        if (!stopped) setPollKey((k) => k + 1)
      }
    }, POLL_MS)
    return () => {
      stopped = true
      window.clearTimeout(timer)
    }
  }, [job, pollKey])

  // Announce the terminal state once and let the parent refresh coverage.
  useEffect(() => {
    if (!job || !TERMINAL.has(job.status)) return
    const key = `${job.id}:${job.status}`
    if (notifiedRef.current === key) return
    notifiedRef.current = key
    if (job.status === "success") {
      toast.success(`回填作业 #${job.id} 已完成，写入 ${job.rows_written} 行`)
    } else if (job.status === "partial") {
      toast.warning(`回填作业 #${job.id} 部分成功，失败 ${job.failed_units} 个单元`)
    } else if (job.status === "failed") {
      toast.error(`回填作业 #${job.id} 失败`)
    }
    onFinished?.()
  }, [job, onFinished])

  const running = job?.status === "pending" || job?.status === "running"
  const pct =
    job && job.total_units > 0
      ? Math.min(100, Math.round((job.done_units / job.total_units) * 100))
      : 0

  async function start() {
    if (!from || !to) {
      toast.error("请选择起止日期")
      return
    }
    if (from > to) {
      toast.error("起始日不能晚于结束日")
      return
    }
    setCreating(true)
    try {
      const created = await createBackfillJob(dataset, from, to)
      setJob(created)
      notifiedRef.current = ""
      toast.success(`回填作业 #${created.id} 已创建`)
    } catch (err) {
      toastApiError(err, "创建回填作业失败")
    } finally {
      setCreating(false)
    }
  }

  async function cancel() {
    if (!job) return
    setCancelling(true)
    try {
      setJob(await cancelBackfillJob(job.id))
      toast.success("已请求取消")
    } catch (err) {
      toastApiError(err, "取消失败")
    } finally {
      setCancelling(false)
    }
  }

  async function retry() {
    if (!job) return
    setRetrying(true)
    try {
      const next = await retryBackfillJob(job.id)
      notifiedRef.current = ""
      setJob(next)
      toast.success(`已创建失败单元重试作业 #${next.id}`)
    } catch (err) {
      toastApiError(err, "重试失败单元失败")
    } finally {
      setRetrying(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>补齐历史数据</DialogTitle>
          <DialogDescription>
            {datasetLabel(dataset)} · 后台串行执行，可关闭窗口，进度会保留
          </DialogDescription>
        </DialogHeader>

        {job === null ? (
          <div className="space-y-3">
            <div className="flex flex-wrap items-end gap-3">
              <div className="space-y-1.5">
                <div className="text-xs font-medium text-muted-foreground">起始日</div>
                <DatePicker value={from} onChange={setFrom} mode="entry" />
              </div>
              <div className="space-y-1.5">
                <div className="text-xs font-medium text-muted-foreground">结束日</div>
                <DatePicker value={to} onChange={setTo} mode="entry" />
              </div>
            </div>
            <p className="text-xs text-muted-foreground">
              只补缺失的历史交易日即可；重复执行同一区间不会产生重复行。
            </p>
          </div>
        ) : (
          <div className="space-y-3">
            <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm">
              <span className="font-medium tabular-nums">作业 #{job.id}</span>
              <span className={`font-medium ${statusTone(job.status)}`}>
                {JOB_STATUS_LABEL[job.status] ?? job.status}
              </span>
              <span className="text-muted-foreground tabular-nums">
                {job.done_units}/{job.total_units} 单元
                {job.failed_units > 0 ? ` · 失败 ${job.failed_units}` : ""} · 写入{" "}
                {job.rows_written} 行
              </span>
              {job.current_unit ? (
                <span className="text-muted-foreground">当前 {job.current_unit}</span>
              ) : null}
            </div>
            <div className="h-2 w-full overflow-hidden rounded-full bg-muted">
              <div
                className="h-full rounded-full bg-primary transition-all"
                style={{ width: `${pct}%` }}
              />
            </div>
            {job.error ? <p className="text-xs text-destructive">{job.error}</p> : null}
            <p className="text-xs text-muted-foreground">
              {job.status === "pending"
                ? "排队中，前面的单元完成后自动开始。"
                : running
                  ? "正在后台采集，可以关闭窗口，稍后回到数据健康页查看。"
                  : "作业已结束。"}
            </p>
          </div>
        )}

        <DialogFooter>
          {running ? (
            <Button type="button" variant="outline" onClick={() => void cancel()} disabled={cancelling}>
              {cancelling ? <Loader2 className="animate-spin" /> : <XCircle />}
              取消作业
            </Button>
          ) : null}
          {!running && job && job.failed_units > 0 ? (
            <Button type="button" variant="outline" onClick={() => void retry()} disabled={retrying}>
              {retrying ? <Loader2 className="animate-spin" /> : <RotateCcw />}
              重试失败单元
            </Button>
          ) : null}
          {job === null ? (
            <Button
              type="button"
              onClick={() => void start()}
              disabled={creating || !from || !to || from > to}
            >
              {creating ? <Loader2 className="animate-spin" /> : <RotateCcw />}
              开始补齐
            </Button>
          ) : null}
          <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
            {running ? "后台运行" : "关闭"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
