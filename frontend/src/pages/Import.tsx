import { useCallback, useEffect, useMemo, useRef, useState, type InputHTMLAttributes } from "react"
import {
  AlertTriangle,
  CheckCircle2,
  Clock3,
  Download,
  FileArchive,
  FileUp,
  FolderOpen,
  History,
  Loader2,
  RefreshCw,
  UploadCloud,
  X,
  XCircle,
} from "lucide-react"
import {
  canonicalExportUrl,
  createUpload,
  getUpload,
  importCanonicalDataset,
  listUploads,
  type CanonicalDataset,
  type CanonicalImportResult,
  type UploadFileDetail,
  type UploadJob,
  type UploadJobStatus,
} from "@/api/datasource"
import { DatePicker } from "@/components/date-picker"
import { PageHeader } from "@/components/page-header"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { Select } from "@/components/ui/select"
import { ApiError, apiFetch, readError } from "@/lib/http"
import { lastTradingDayOnOrBefore, todayISO } from "@/lib/date"
import { toastApiError } from "@/lib/notify"
import { cn } from "cn"
import { toast } from "sonner"

const MAX_TOTAL_BYTES = 4 * 1024 * 1024 * 1024
// Non-standard directory-picker attributes; typed loosely because React's input
// props do not declare them.
const DIRECTORY_INPUT_PROPS = { webkitdirectory: "", directory: "" } as unknown as InputHTMLAttributes<HTMLInputElement>
const POLL_MS = 1500
const ACCEPT = ".day,.lc1,.lc5,.zip"

type FileKind = "day" | "lc1" | "lc5" | "zip" | "unknown"

const KIND_META: Record<FileKind, { label: string; className: string }> = {
  day: { label: "日线", className: "bg-info/10 text-info" },
  lc1: { label: "1 分钟", className: "bg-[var(--ui-surface-hover)] text-foreground" },
  lc5: { label: "5 分钟", className: "bg-[var(--ui-surface-hover)] text-foreground" },
  zip: { label: "压缩包", className: "bg-warning/10 text-warning" },
  unknown: { label: "未知", className: "bg-[var(--ui-surface-subtle)] text-muted-foreground" },
}

const STATUS_META: Record<UploadJobStatus, { label: string; className: string }> = {
  pending: { label: "排队中", className: "bg-info/10 text-info" },
  running: { label: "导入中", className: "bg-info/10 text-info" },
  success: { label: "成功", className: "bg-success/10 text-success" },
  partial: { label: "部分成功", className: "bg-warning/10 text-warning" },
  failed: { label: "失败", className: "bg-destructive/10 text-destructive" },
}

function kindOf(name: string): FileKind {
  const lower = name.toLowerCase()
  if (lower.endsWith(".day")) return "day"
  if (lower.endsWith(".lc1")) return "lc1"
  if (lower.endsWith(".lc5")) return "lc5"
  if (lower.endsWith(".zip")) return "zip"
  return "unknown"
}

function formatBytes(bytes: number): string {
  if (bytes <= 0) return "0 B"
  const units = ["B", "KB", "MB", "GB"]
  let value = bytes
  let unit = 0
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024
    unit += 1
  }
  return `${value >= 10 || unit === 0 ? Math.round(value) : value.toFixed(1)} ${units[unit]}`
}

function formatTime(iso: string): string {
  if (!iso) return "—"
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

function sumBy(files: UploadFileDetail[], key: keyof UploadFileDetail): number {
  return files.reduce((total, file) => total + (typeof file[key] === "number" ? (file[key] as number) : 0), 0)
}

function StatusChip({ status }: { status: UploadJobStatus }) {
  const meta = STATUS_META[status] ?? STATUS_META.running
  return (
    <span className={cn("inline-flex items-center rounded-full px-2 py-0.5 text-xs font-medium", meta.className)}>
      {meta.label}
    </span>
  )
}

function KindChip({ kind }: { kind: FileKind }) {
  const meta = KIND_META[kind] ?? KIND_META.unknown
  return (
    <span className={cn("inline-flex items-center rounded-full px-1.5 py-0.5 text-[11px] font-medium", meta.className)}>
      {meta.label}
    </span>
  )
}

function Stat({ label, value, tone }: { label: string; value: number; tone?: string }) {
  return (
    <div className="rounded-[16px] border border-border bg-[var(--ui-surface-subtle)] px-3 py-2">
      <div className="text-[11px] text-muted-foreground">{label}</div>
      <div className={cn("font-heading text-lg leading-tight tabular-nums", tone)}>
        {value.toLocaleString()}
      </div>
    </div>
  )
}

function JobDetail({ job }: { job: UploadJob }) {
  const files = job.detail?.files ?? []
  const unknownCodes = job.detail?.unknown_codes ?? []
  // When the per-file detail is present, sum its added/updated counts: job-level
  // rows_written includes both and would double-count the summary.
  // The datasource stores at most 500 per-file rows per job; beyond that (or
  // while the job is still running) only the job-level totals are authoritative.
  const terminal = job.status === "success" || job.status === "partial" || job.status === "failed"
  const truncated = terminal && files.length > 0 && files.length < job.files_total
  const showBreakdown = files.length > 0 && files.length >= job.files_total
  const added = showBreakdown ? sumBy(files, "added") : job.rows_written
  const updated = showBreakdown ? sumBy(files, "updated") : 0
  const existing = sumBy(files, "existing")
  const noPrev = sumBy(files, "no_prev_close")
  const invalid = sumBy(files, "invalid")
  const skipped = job.rows_skipped
  const progress = job.files_total > 0 ? Math.min(100, Math.round((job.files_done / job.files_total) * 100)) : 0
  const active = job.status === "pending" || job.status === "running"

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2 text-[13px]">
        <StatusChip status={job.status} />
        <span className="text-muted-foreground">
          {job.overwrite ? "覆盖已有日线" : "只补缺（日线已有行不覆盖）"}
        </span>
        <span className="text-muted-foreground">
          文件 {job.files_done}/{job.files_total}
        </span>
        {job.min_date ? (
          <span className="text-muted-foreground">
            日期范围 {job.min_date} ~ {job.max_date}
          </span>
        ) : null}
      </div>

      {active ? (
        <div className="space-y-1.5">
          <div className="h-2 w-full overflow-hidden rounded-full bg-[var(--ui-surface-subtle)]">
            <div className="h-full rounded-full bg-primary transition-all" style={{ width: `${progress}%` }} />
          </div>
          <div className="flex items-center gap-1.5 text-xs text-muted-foreground">
            <Loader2 className="size-3 animate-spin" />
            {job.status === "pending" ? "排队等待上一个导入结束…" : "正在解析并写入，可离开页面稍后回来查看"}
          </div>
        </div>
      ) : null}

      {job.error ? (
        <div className="flex items-start gap-2 rounded-[16px] border border-destructive/30 bg-destructive/5 px-3 py-2 text-[13px] text-destructive">
          <XCircle className="mt-0.5 size-4 shrink-0" />
          <span>{job.error}</span>
        </div>
      ) : null}

      <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
        <Stat
          label={showBreakdown ? "新增" : "写入"}
          value={added}
          tone="text-success"
        />
        {showBreakdown ? (
          <Stat label="更新" value={updated} />
        ) : (
          <Stat label="文件数" value={job.files_done} />
        )}
        <Stat label="读取行数" value={job.rows_read} />
        <Stat label="跳过" value={skipped} tone={skipped > 0 ? "text-warning" : undefined} />
      </div>
      {truncated ? (
        <div className="text-xs text-muted-foreground">
          文件较多，服务端只保留前 {files.length.toLocaleString()} 个文件的明细；合计行数以上方写入/读取为准。
        </div>
      ) : null}

      {skipped > 0 ? (
        <div className="text-xs text-muted-foreground">
          跳过构成：已存在 {existing.toLocaleString()} · 无前收 {noPrev.toLocaleString()} · 非法{" "}
          {invalid.toLocaleString()}
        </div>
      ) : null}

      {unknownCodes.length > 0 ? (
        <div className="rounded-[16px] border border-warning/30 bg-warning/5 px-3 py-2 text-[13px]">
          <div className="mb-1 flex items-center gap-1.5 font-medium text-warning">
            <AlertTriangle className="size-3.5" /> 股票池中不存在的代码（未写入）
          </div>
          <div className="flex flex-wrap gap-1">
            {unknownCodes.map((code) => (
              <span key={code} className="rounded bg-background px-1.5 py-0.5 font-mono text-xs">
                {code}
              </span>
            ))}
          </div>
        </div>
      ) : null}

      {files.length > 0 ? (
        <>
        <div className="hidden overflow-x-auto rounded-[16px] border border-border md:block">
          <table className="w-full min-w-[620px] text-left text-[12px]">
            <thead className="bg-[var(--ui-surface-subtle)] text-[11px] text-muted-foreground">
              <tr>
                <th className="px-2.5 py-1.5 font-medium">文件</th>
                <th className="px-2 py-1.5 font-medium">类型</th>
                <th className="px-2 py-1.5 text-right font-medium">解析</th>
                <th className="px-2 py-1.5 text-right font-medium">新增</th>
                <th className="px-2 py-1.5 text-right font-medium">更新</th>
                <th className="px-2 py-1.5 text-right font-medium">跳过</th>
                <th className="px-2.5 py-1.5 font-medium">说明</th>
              </tr>
            </thead>
            <tbody>
              {files.map((file, index) => {
                const kind: FileKind = file.kind ?? "unknown"
                return (
                  <tr key={`${file.file}-${index}`} className="border-t border-border">
                    <td className="max-w-[260px] truncate px-2.5 py-1.5 font-mono" title={file.file}>
                      {file.file}
                    </td>
                    <td className="px-2 py-1.5">
                      <KindChip kind={kind} />
                    </td>
                    <td className="px-2 py-1.5 text-right tabular-nums">{(file.rows ?? 0).toLocaleString()}</td>
                    <td className="px-2 py-1.5 text-right tabular-nums">{(file.added ?? 0).toLocaleString()}</td>
                    <td className="px-2 py-1.5 text-right tabular-nums">{(file.updated ?? 0).toLocaleString()}</td>
                    <td className="px-2 py-1.5 text-right tabular-nums">{(file.skipped ?? 0).toLocaleString()}</td>
                    <td className="px-2.5 py-1.5">
                      {file.error ? (
                        <span className="text-destructive">{file.error}</span>
                      ) : (
                        <span className="text-muted-foreground">
                          {[
                            file.existing ? `已存在 ${file.existing}` : "",
                            file.no_prev_close ? `无前收 ${file.no_prev_close}` : "",
                            file.invalid ? `非法 ${file.invalid}` : "",
                            file.period ? `${file.period} 分钟` : "",
                          ]
                            .filter(Boolean)
                            .join(" · ") || "—"}
                        </span>
                      )}
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
        <div className="grid gap-2 md:hidden">
          {files.map((file, index) => {
            const kind: FileKind = file.kind ?? "unknown"
            return (
              <div key={`${file.file}-${index}`} className="rounded-[16px] border border-border p-2.5 text-[12px]">
                <div className="flex items-start justify-between gap-2">
                  <span className="min-w-0 break-all font-mono text-[11px]" title={file.file}>
                    {file.file}
                  </span>
                  <KindChip kind={kind} />
                </div>
                <div className="mt-2 grid grid-cols-4 gap-1.5 text-center text-[11px]">
                  <div className="rounded bg-[var(--ui-surface-subtle)] px-1 py-1">
                    <div className="text-muted-foreground">解析</div>
                    <div className="tabular-nums">{(file.rows ?? 0).toLocaleString()}</div>
                  </div>
                  <div className="rounded bg-[var(--ui-surface-subtle)] px-1 py-1">
                    <div className="text-muted-foreground">新增</div>
                    <div className="tabular-nums">{(file.added ?? 0).toLocaleString()}</div>
                  </div>
                  <div className="rounded bg-[var(--ui-surface-subtle)] px-1 py-1">
                    <div className="text-muted-foreground">更新</div>
                    <div className="tabular-nums">{(file.updated ?? 0).toLocaleString()}</div>
                  </div>
                  <div className="rounded bg-[var(--ui-surface-subtle)] px-1 py-1">
                    <div className="text-muted-foreground">跳过</div>
                    <div className="tabular-nums">{(file.skipped ?? 0).toLocaleString()}</div>
                  </div>
                </div>
                {file.error ? (
                  <div className="mt-1.5 break-all text-[11px] text-destructive">{file.error}</div>
                ) : null}
                {[
                  file.existing ? `已存在 ${file.existing}` : "",
                  file.no_prev_close ? `无前收 ${file.no_prev_close}` : "",
                  file.invalid ? `非法 ${file.invalid}` : "",
                  file.period ? `${file.period} 分钟` : "",
                ].filter(Boolean).length > 0 ? (
                  <div className="mt-1.5 text-[11px] text-muted-foreground">
                    {[
                      file.existing ? `已存在 ${file.existing}` : "",
                      file.no_prev_close ? `无前收 ${file.no_prev_close}` : "",
                      file.invalid ? `非法 ${file.invalid}` : "",
                      file.period ? `${file.period} 分钟` : "",
                    ]
                      .filter(Boolean)
                      .join(" · ")}
                  </div>
                ) : null}
              </div>
            )
          })}
        </div>
        </>
      ) : null}
    </div>
  )
}

function CanonicalTransferCard() {
  const [dataset, setDataset] = useState<CanonicalDataset>("minute_bars")
  const [from, setFrom] = useState(() => lastTradingDayOnOrBefore(todayISO()))
  const [to, setTo] = useState(() => lastTradingDayOnOrBefore(todayISO()))
  const [exporting, setExporting] = useState(false)
  const [file, setFile] = useState<File | null>(null)
  const [overwrite, setOverwrite] = useState(false)
  const [importing, setImporting] = useState(false)
  const [importPercent, setImportPercent] = useState<number | null>(null)
  const [result, setResult] = useState<CanonicalImportResult | null>(null)
  const fileInputRef = useRef<HTMLInputElement>(null)

  async function exportData() {
    if (!from || !to || from > to) {
      toast.error("请选择正确的导出日期范围")
      return
    }
    setExporting(true)
    try {
      const res = await apiFetch(canonicalExportUrl(dataset, from, to))
      if (!res.ok) throw new ApiError(res.status, await readError(res))
      const blob = await res.blob()
      const url = URL.createObjectURL(blob)
      const a = document.createElement("a")
      const header = res.headers.get("content-disposition")
      const match = header?.match(/filename="?([^"]+)"?/)
      a.href = url
      a.download = match?.[1] ?? `${dataset}_${from}_${to}.csv.gz`
      a.click()
      URL.revokeObjectURL(url)
      toast.success("导出文件已开始下载")
    } catch (err) {
      toastApiError(err, "导出失败")
    } finally {
      setExporting(false)
    }
  }

  async function importData() {
    if (!file || importing) return
    setImporting(true)
    setImportPercent(0)
    setResult(null)
    try {
      const res = await importCanonicalDataset(dataset, file, overwrite, (loaded, total) => {
        setImportPercent(total > 0 ? Math.min(100, Math.floor((loaded / total) * 100)) : 0)
      })
      setResult(res)
      toast.success(
        `导入完成：读取 ${res.rows_read.toLocaleString()} 行，写入 ${res.rows_written.toLocaleString()} 行`
      )
    } catch (err) {
      toastApiError(err, "导入失败")
    } finally {
      setImporting(false)
      setImportPercent(null)
    }
  }

  return (
    <Card className="shrink-0">
      <CardHeader>
        <CardTitle>规范数据导出 / 导入（跨服务器补数）</CardTitle>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="flex flex-wrap items-end gap-3 max-md:grid max-md:grid-cols-2 max-md:items-stretch max-md:gap-2">
          <div className="grid min-w-36 gap-1 max-md:col-span-2 max-md:min-w-0">
            <span className="text-[11px] text-muted-foreground">数据集</span>
            <Select
              size="sm"
              value={dataset}
              onChange={(v) => setDataset(v as CanonicalDataset)}
              options={[
                { value: "minute_bars", label: "分钟线 minute_bars" },
                { value: "daily_bars", label: "日线 daily_bars" },
              ]}
              aria-label="规范数据数据集"
            />
          </div>
          <div className="grid gap-1">
            <span className="text-[11px] text-muted-foreground">开始日期</span>
            <DatePicker value={from} onChange={setFrom} mode="entry" tradingOnly={false} compact />
          </div>
          <div className="grid gap-1">
            <span className="text-[11px] text-muted-foreground">结束日期</span>
            <DatePicker value={to} onChange={setTo} mode="entry" tradingOnly={false} compact />
          </div>
          <Button type="button" variant="outline" className="max-md:col-span-2 max-md:w-full" onClick={() => void exportData()} disabled={exporting}>
            {exporting ? <Loader2 className="animate-spin" /> : <Download />}
            导出当前服务器数据
          </Button>
        </div>

        <div className="grid gap-3 rounded-[18px] border border-border bg-[var(--ui-surface-subtle)] p-3 md:grid-cols-2">
          <div className="space-y-1 text-[11px] text-muted-foreground">
            <div className="text-xs font-medium text-foreground">导出说明</div>
            <p>
              导出所选数据集与日期范围的规范 gzip CSV，可在另一套服务器的本页面选择相同数据集后导入。
            </p>
            <p>分钟线单日约百万行，导出文件可能需要几十 MB 到上百 MB，请等待下载完成。</p>
          </div>
          <div className="space-y-2">
            <div className="text-xs font-medium text-foreground">导入到当前服务器</div>
            <div className="flex flex-wrap items-center gap-2">
              <input
                ref={fileInputRef}
                type="file"
                accept=".gz"
                className="hidden"
                onChange={(e) => {
                  setFile(e.target.files?.[0] ?? null)
                  setResult(null)
                  e.target.value = ""
                }}
              />
              <Button type="button" variant="outline" size="sm" onClick={() => fileInputRef.current?.click()} disabled={importing}>
                <FileUp /> 选择 .csv.gz 文件
              </Button>
              <span className="min-w-0 flex-1 truncate text-[11px] text-muted-foreground" title={file?.name}>
                {file ? `${file.name}（${formatBytes(file.size)}）` : "未选择文件"}
              </span>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <div className="flex gap-1">
                <button
                  type="button"
                  aria-pressed={!overwrite}
                  onClick={() => setOverwrite(false)}
                  className={cn(
                    "rounded-md border px-2 py-1 text-[11px] transition-colors",
                    !overwrite
                      ? "border-primary/40 bg-primary/10 text-foreground"
                      : "border-border text-muted-foreground hover:bg-[var(--ui-surface-subtle)]"
                  )}
                >
                  只补缺
                </button>
                <button
                  type="button"
                  aria-pressed={overwrite}
                  onClick={() => setOverwrite(true)}
                  className={cn(
                    "rounded-md border px-2 py-1 text-[11px] transition-colors",
                    overwrite
                      ? "border-primary/40 bg-primary/10 text-foreground"
                      : "border-border text-muted-foreground hover:bg-[var(--ui-surface-subtle)]"
                  )}
                >
                  覆盖已有
                </button>
              </div>
              <Button type="button" size="sm" onClick={() => void importData()} disabled={!file || importing}>
                {importing ? <Loader2 className="animate-spin" /> : <UploadCloud />}
                {importing ? `导入中 ${importPercent ?? 0}%…` : "上传并导入"}
              </Button>
            </div>
            {result ? (
              <div className="rounded-md border border-success/30 bg-success/5 px-2.5 py-2 text-[11px] text-success">
                已导入 {result.dataset}：读取 {result.rows_read.toLocaleString()} 行，写入{" "}
                {result.rows_written.toLocaleString()} 行，跳过 {result.rows_skipped.toLocaleString()} 行；
                日期 {result.min_date} ~ {result.max_date}
              </div>
            ) : null}
          </div>
        </div>
      </CardContent>
    </Card>
  )
}

export default function ImportPage() {
  const [files, setFiles] = useState<File[]>([])
  const [overwrite, setOverwrite] = useState(false)
  const [job, setJob] = useState<UploadJob | null>(null)
  // The job created by this page in this visit. Recent-list rows are read-only:
  // their raw files are gone from the server, so "retry" must not show for them.
  const [ownJobId, setOwnJobId] = useState<number | null>(null)
  const [recent, setRecent] = useState<UploadJob[]>([])
  const [recentLoading, setRecentLoading] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const [uploadStats, setUploadStats] = useState<{ loaded: number; total: number } | null>(null)
  const [uploadedBatch, setUploadedBatch] = useState(false)
  const [dragging, setDragging] = useState(false)
  const inputRef = useRef<HTMLInputElement>(null)
  const folderInputRef = useRef<HTMLInputElement>(null)

  const totalBytes = useMemo(() => files.reduce((total, file) => total + file.size, 0), [files])
  const tooLarge = totalBytes > MAX_TOTAL_BYTES
  const kinds = useMemo(() => {
    const counts: Partial<Record<FileKind, number>> = {}
    for (const file of files) {
      const kind = kindOf(file.name)
      counts[kind] = (counts[kind] ?? 0) + 1
    }
    return counts
  }, [files])
  const active = job !== null && (job.status === "pending" || job.status === "running")
  const uploadPercent =
    submitting && uploadStats && uploadStats.total > 0
      ? Math.min(100, Math.floor((uploadStats.loaded / uploadStats.total) * 100))
      : submitting
        ? 0
        : null
  // Map the multipart upload's cumulative bytes onto the ordered file list: the
  // browser streams the form body in order, so each file's share of the loaded
  // bytes is a good estimate of its own progress (no per-file requests needed).
  const fileProgress = useMemo(() => {
    if (!submitting || files.length === 0) return null
    const ratio =
      uploadStats && uploadStats.total > 0 ? Math.min(1, uploadStats.loaded / uploadStats.total) : 0
    const uploadedBytes = ratio * totalBytes
    let acc = 0
    return files.map((file) => {
      const start = acc
      acc += file.size
      if (uploadedBytes >= acc) return 1
      if (uploadedBytes <= start || file.size === 0) return 0
      return (uploadedBytes - start) / file.size
    })
  }, [submitting, uploadStats, files, totalBytes])

  useEffect(() => {
    setUploadedBatch(false)
  }, [files])

  const refreshRecent = useCallback(async () => {
    setRecentLoading(true)
    try {
      setRecent(await listUploads(20))
    } catch (err) {
      toastApiError(err, "读取导入记录失败")
    } finally {
      setRecentLoading(false)
    }
  }, [])

  useEffect(() => {
    void refreshRecent()
  }, [refreshRecent])

  // Poll the current job until it leaves pending/running. The dependency is the
  // job id plus status so a finished job never keeps a timer alive.
  useEffect(() => {
    if (!job || (job.status !== "pending" && job.status !== "running")) return
    const id = job.id
    let cancelled = false
    const timer = window.setInterval(() => {
      getUpload(id)
        .then((next) => {
          if (cancelled) return
          setJob(next)
          if (next.status !== "pending" && next.status !== "running") {
            void refreshRecent()
            if (next.status === "success") {
              toast.success(`导入完成：写入 ${next.rows_written.toLocaleString()} 行`)
            } else if (next.status === "partial") {
              toast.warning("导入完成，但有文件被跳过或失败，请查看明细")
            } else {
              toast.error("导入失败，请查看错误信息")
            }
          }
        })
        .catch(() => {
          if (!cancelled) setJob((current) => (current ? { ...current, status: "failed" } : current))
        })
    }, POLL_MS)
    return () => {
      cancelled = true
      window.clearInterval(timer)
    }
  }, [job?.id, job?.status, refreshRecent])

  function addFiles(incoming: FileList | File[]) {
    if (submitting) return
    const next: File[] = []
    let rejected = 0
    for (const file of Array.from(incoming)) {
      if (kindOf(file.name) === "unknown") {
        rejected += 1
        continue
      }
      next.push(file)
    }
    if (rejected > 0) {
      toast.error(`已忽略 ${rejected} 个非通达信文件（只接受 .day / .lc1 / .lc5 / .zip）`)
    }
    if (next.length === 0) return
    setFiles((current) => {
      const seen = new Set(current.map((file) => `${file.name}:${file.size}:${file.lastModified}`))
      const merged = [...current]
      for (const file of next) {
        const key = `${file.name}:${file.size}:${file.lastModified}`
        if (!seen.has(key)) {
          seen.add(key)
          merged.push(file)
        }
      }
      return merged
    })
  }

  async function submit() {
    if (files.length === 0 || tooLarge || submitting) return
    setSubmitting(true)
    setUploadedBatch(false)
    setUploadStats({ loaded: 0, total: totalBytes })
    try {
      const created = await createUpload(files, overwrite, (loaded, total) =>
        setUploadStats({ loaded, total })
      )
      setUploadedBatch(true)
      setOwnJobId(created.id)
      toast.success(
        `已开始导入 ${created.files_total} 个文件` + (created.ignored > 0 ? `，忽略 ${created.ignored} 个` : "")
      )
      setJob(await getUpload(created.id))
      void refreshRecent()
    } catch (err) {
      toastApiError(err, "上传失败")
    } finally {
      setSubmitting(false)
      setUploadStats(null)
    }
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto pb-6 max-md:gap-3 max-md:pb-4">
      <PageHeader
        icon={FileUp}
        title="数据导入"
        description={
          <p>
            上传从 Windows 通达信客户端导出的日线与分钟线文件（vipdoc/&lt;market&gt;/lday 与
            minline 目录），解析后写入规范数据集。支持多文件或包含目录结构的 ZIP。
          </p>
        }
      />

      <CanonicalTransferCard />

      <Card className="shrink-0">
        <CardHeader>
          <CardTitle>选择文件</CardTitle>
        </CardHeader>
        <CardContent className="space-y-3">
          <div
            role="button"
            tabIndex={0}
            onClick={() => {
              if (!submitting) inputRef.current?.click()
            }}
            onKeyDown={(event) => {
              if (!submitting && (event.key === "Enter" || event.key === " ")) inputRef.current?.click()
            }}
            onDragOver={(event) => {
              event.preventDefault()
              setDragging(true)
            }}
            onDragLeave={() => setDragging(false)}
            onDrop={(event) => {
              event.preventDefault()
              setDragging(false)
              if (!submitting) addFiles(event.dataTransfer.files)
            }}
            className={cn(
              "flex cursor-pointer flex-col items-center justify-center gap-2 rounded-[20px] border border-dashed px-4 py-8 text-center transition-colors max-md:px-3 max-md:py-5",
              dragging ? "border-primary bg-primary/5" : "border-border bg-[var(--ui-surface-subtle)] hover:border-[var(--ui-border-strong)] hover:bg-[var(--ui-surface-hover)]"
            )}
          >
            <span className="grid size-10 place-items-center rounded-full bg-[var(--ui-surface-subtle)] text-muted-foreground">
              <UploadCloud className="size-5" />
            </span>
            <div className="text-[13px]">拖拽文件或文件夹到这里</div>
            <div className="flex items-center gap-2 max-md:w-full max-md:flex-col">
              <Button
                type="button"
                variant="outline"
                size="sm"
                className="max-md:w-full"
                disabled={submitting}
                onClick={(event) => {
                  event.stopPropagation()
                  inputRef.current?.click()
                }}
              >
                <FileUp /> 选择文件
              </Button>
              <Button
                type="button"
                variant="outline"
                size="sm"
                className="max-md:w-full"
                disabled={submitting}
                onClick={(event) => {
                  event.stopPropagation()
                  folderInputRef.current?.click()
                }}
              >
                <FolderOpen /> 选择文件夹
              </Button>
            </div>
            <div className="text-xs text-muted-foreground">
              .day / .lc1 / .lc5 / .zip · 单次最多 4GB · ZIP 解压后 12GB / 3 万个文件
            </div>
            <div className="text-xs text-muted-foreground">
              选择文件夹会递归收集其中的通达信文件（如 vipdoc/sh/lday、minline）
            </div>
          </div>
          <input
            ref={inputRef}
            type="file"
            multiple
            accept={ACCEPT}
            className="hidden"
            onChange={(event) => {
              if (event.target.files) addFiles(event.target.files)
              event.target.value = ""
            }}
          />
          <input
            ref={folderInputRef}
            type="file"
            multiple
            {...DIRECTORY_INPUT_PROPS}
            className="hidden"
            onChange={(event) => {
              if (event.target.files) addFiles(event.target.files)
              event.target.value = ""
            }}
          />

          {files.length > 0 ? (
            <div className="space-y-2">
              <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
                <span>
                  {files.length} 个文件 · 共 {formatBytes(totalBytes)}
                </span>
                {Object.entries(kinds).map(([kind, count]) => (
                  <span key={kind} className="inline-flex items-center gap-1">
                    <KindChip kind={kind as FileKind} />× {count}
                  </span>
                ))}
                <button
                  type="button"
                  disabled={submitting}
                  className="ml-auto text-xs text-muted-foreground underline-offset-2 hover:text-foreground hover:underline disabled:pointer-events-none disabled:opacity-40"
                  onClick={() => setFiles([])}
                >
                  清空
                </button>
              </div>
              <div className="max-h-56 overflow-y-auto rounded-[16px] border border-border">
                {files.map((file, index) => (
                  <div
                    key={`${file.name}-${index}`}
                    className="flex flex-wrap items-center gap-2 border-b border-border px-2.5 py-1.5 text-[12px] last:border-b-0 max-md:gap-y-1 max-md:py-2"
                  >
                    {kindOf(file.name) === "zip" ? (
                      <FileArchive className="size-3.5 shrink-0 text-warning" />
                    ) : (
                      <FileUp className="size-3.5 shrink-0 text-info" />
                    )}
                    <span className="min-w-0 flex-1 truncate font-mono" title={file.name}>
                      {file.name}
                    </span>
                    <KindChip kind={kindOf(file.name)} />
                    {fileProgress ? (
                      <span
                        className={cn(
                          "w-24 shrink-0 text-right text-[11px] tabular-nums",
                          fileProgress[index] >= 1
                            ? "text-success"
                            : fileProgress[index] > 0
                              ? "text-info"
                              : "text-muted-foreground"
                        )}
                      >
                        {fileProgress[index] >= 1
                          ? "已上传"
                          : fileProgress[index] > 0
                            ? `上传中 ${Math.round(fileProgress[index] * 100)}%`
                            : "等待"}
                      </span>
                    ) : uploadedBatch ? (
                      <span className="w-24 shrink-0 text-right text-[11px] text-success">
                        已上传
                      </span>
                    ) : null}
                    <span className="w-16 text-right text-muted-foreground tabular-nums">
                      {formatBytes(file.size)}
                    </span>
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-xs"
                      disabled={submitting}
                      aria-label={`移除 ${file.name}`}
                      onClick={() => setFiles((current) => current.filter((_, i) => i !== index))}
                    >
                      <X />
                    </Button>
                  </div>
                ))}
              </div>
              {tooLarge ? (
                <div className="flex items-start gap-1.5 text-xs text-destructive">
                  <AlertTriangle className="mt-0.5 size-3.5 shrink-0" />
                  文件合计 {formatBytes(totalBytes)}，超过单次 4GB 上限，请分批上传。
                </div>
              ) : null}
              {submitting ? (
                <div className="space-y-1">
                  <div className="flex items-center justify-between text-xs">
                    <span>正在上传文件到服务器…</span>
                    <span className="tabular-nums text-muted-foreground">
                      {formatBytes(uploadStats?.loaded ?? 0)} /{" "}
                      {formatBytes(uploadStats?.total || totalBytes)} · {uploadPercent ?? 0}%
                    </span>
                  </div>
                  <div className="h-2 w-full overflow-hidden rounded-full bg-[var(--ui-surface-subtle)]">
                    <div
                      className="h-full rounded-full bg-primary transition-all"
                      style={{ width: `${uploadPercent ?? 0}%` }}
                    />
                  </div>
                </div>
              ) : uploadedBatch && active ? (
                <div className="flex items-center gap-1.5 text-xs text-success">
                  <CheckCircle2 className="size-3.5" /> 文件已上传，服务端解析入库中（进度见下方作业）
                </div>
              ) : null}
            </div>
          ) : null}

          <div className="flex flex-col gap-2 border-t border-border pt-3 sm:flex-row sm:items-center sm:justify-between max-md:gap-3">
            <div className="space-y-1">
              <div className="text-[11px] text-muted-foreground">日线写入策略</div>
              <div className="flex gap-1">
                <button
                  type="button"
                  aria-pressed={!overwrite}
                  onClick={() => setOverwrite(false)}
                  className={cn(
                    "rounded-md border px-2.5 py-1 text-xs transition-colors",
                    !overwrite
                      ? "border-primary/40 bg-primary/10 text-foreground"
                      : "border-border text-muted-foreground hover:bg-[var(--ui-surface-subtle)]"
                  )}
                >
                  只补缺
                </button>
                <button
                  type="button"
                  aria-pressed={overwrite}
                  onClick={() => setOverwrite(true)}
                  className={cn(
                    "rounded-md border px-2.5 py-1 text-xs transition-colors",
                    overwrite
                      ? "border-primary/40 bg-primary/10 text-foreground"
                      : "border-border text-muted-foreground hover:bg-[var(--ui-surface-subtle)]"
                  )}
                >
                  覆盖已有
                </button>
              </div>
              <p className="max-w-xl text-[11px] text-muted-foreground">
                只补缺：已有交易日不覆盖，适合补历史；覆盖：以文件为准重写当日行。分钟线始终按
                (代码, 分钟) 覆盖。
              </p>
            </div>
            <Button
              type="button"
              className="max-md:w-full"
              onClick={() => void submit()}
              disabled={files.length === 0 || tooLarge || submitting || active}
            >
              {submitting || active ? <Loader2 className="animate-spin" /> : <UploadCloud />}
              {submitting
                ? `上传中 ${uploadPercent ?? 0}%…`
                : active
                  ? "服务端解析中…"
                  : "开始导入"}
            </Button>
          </div>
        </CardContent>
      </Card>

      {job ? (
        <Card className="shrink-0">
          <CardHeader className="flex flex-row items-center justify-between gap-2">
            <CardTitle>
              导入结果 <span className="text-muted-foreground">#{job.id}</span>
            </CardTitle>
            <div className="flex items-center gap-2">
              {job.id === ownJobId && (job.status === "partial" || job.status === "failed") ? (
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={files.length === 0 || submitting || active}
                  onClick={() => void submit()}
                >
                  <RefreshCw /> 重试当前文件
                </Button>
              ) : null}
              <span className="text-xs text-muted-foreground">{formatTime(job.created_at)}</span>
            </div>
          </CardHeader>
          <CardContent>
            <JobDetail job={job} />
          </CardContent>
        </Card>
      ) : null}

      <Card className="shrink-0">
        <CardHeader className="flex flex-row items-center justify-between gap-2">
          <CardTitle className="flex items-center gap-2">
            <History className="size-4 text-muted-foreground" /> 最近导入
          </CardTitle>
          <Button type="button" variant="ghost" size="sm" onClick={() => void refreshRecent()} disabled={recentLoading}>
            <RefreshCw className={recentLoading ? "animate-spin" : undefined} /> 刷新
          </Button>
        </CardHeader>
        <CardContent>
          {recent.length === 0 ? (
            <div className="flex flex-col items-center gap-1 py-8 text-center text-muted-foreground">
              <Clock3 className="size-5" />
              <div className="text-[13px]">{recentLoading ? "读取中…" : "还没有导入记录"}</div>
            </div>
          ) : (
            <>
            <div className="hidden overflow-x-auto rounded-[16px] border border-border md:block">
              <table className="w-full min-w-[680px] text-left text-[12px]">
                <thead className="bg-[var(--ui-surface-subtle)] text-[11px] text-muted-foreground">
                  <tr>
                    <th className="px-2.5 py-1.5 font-medium">时间</th>
                    <th className="px-2 py-1.5 font-medium">状态</th>
                    <th className="px-2 py-1.5 text-right font-medium">文件</th>
                    <th className="px-2 py-1.5 text-right font-medium">新增</th>
                    <th className="px-2 py-1.5 text-right font-medium">更新</th>
                    <th className="px-2 py-1.5 text-right font-medium">跳过</th>
                    <th className="px-2 py-1.5 font-medium">日期范围</th>
                    <th className="px-2.5 py-1.5 font-medium">策略</th>
                  </tr>
                </thead>
                <tbody>
                  {recent.map((row) => {
                    const selected = job?.id === row.id
                    return (
                      <tr
                        key={row.id}
                        onClick={() => setJob(row)}
                        className={cn(
                          "cursor-pointer border-t border-border transition-colors hover:bg-[var(--ui-surface-subtle)]",
                          selected ? "bg-[var(--ui-surface-subtle)]" : undefined
                        )}
                      >
                        <td className="px-2.5 py-1.5 tabular-nums">{formatTime(row.created_at)}</td>
                        <td className="px-2 py-1.5">
                          <StatusChip status={row.status} />
                        </td>
                        <td className="px-2 py-1.5 text-right tabular-nums">
                          {row.files_done}/{row.files_total}
                        </td>
                        <td className="px-2 py-1.5 text-right tabular-nums">{row.rows_written.toLocaleString()}</td>
                        <td className="px-2 py-1.5 text-right tabular-nums">{row.rows_skipped.toLocaleString()}</td>
                        <td className="px-2 py-1.5 text-muted-foreground">
                          {row.min_date ? `${row.min_date} ~ ${row.max_date}` : "—"}
                        </td>
                        <td className="px-2.5 py-1.5 text-muted-foreground">
                          {row.overwrite ? "覆盖" : "补缺"}
                        </td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>
            <div className="grid gap-2 md:hidden">
              {recent.map((row) => {
                const selected = job?.id === row.id
                return (
                  <button
                    key={row.id}
                    type="button"
                    onClick={() => setJob(row)}
                    className={cn(
                      "rounded-[16px] border border-border p-2.5 text-left text-[12px] transition-colors active:bg-[var(--ui-surface-subtle)]",
                      selected ? "border-primary/40 bg-[var(--ui-surface-subtle)]" : undefined
                    )}
                  >
                    <div className="flex flex-wrap items-center gap-2">
                      <StatusChip status={row.status} />
                      <span className="font-medium tabular-nums">#{row.id}</span>
                      <span className="text-muted-foreground">{formatTime(row.created_at)}</span>
                      <span className="ml-auto text-muted-foreground">
                        {row.overwrite ? "覆盖" : "补缺"}
                      </span>
                    </div>
                    <div className="mt-2 grid grid-cols-3 gap-1.5 text-[11px]">
                      <div className="rounded bg-[var(--ui-surface-subtle)] px-1.5 py-1">
                        <div className="text-muted-foreground">文件</div>
                        <div className="tabular-nums">{row.files_done}/{row.files_total}</div>
                      </div>
                      <div className="rounded bg-[var(--ui-surface-subtle)] px-1.5 py-1">
                        <div className="text-muted-foreground">写入</div>
                        <div className="tabular-nums">{row.rows_written.toLocaleString()}</div>
                      </div>
                      <div className="rounded bg-[var(--ui-surface-subtle)] px-1.5 py-1">
                        <div className="text-muted-foreground">跳过</div>
                        <div className="tabular-nums">{row.rows_skipped.toLocaleString()}</div>
                      </div>
                    </div>
                    {row.min_date ? (
                      <div className="mt-1.5 text-[11px] text-muted-foreground">
                        日期范围 {row.min_date} ~ {row.max_date}
                      </div>
                    ) : null}
                  </button>
                )
              })}
            </div>
            </>
          )}
          <p className="mt-2 flex items-center gap-1 text-[11px] text-muted-foreground">
            <CheckCircle2 className="size-3" />
            点击任意一行查看逐文件明细；导入在服务端后台执行，离开页面不会中断。
          </p>
        </CardContent>
      </Card>
    </div>
  )
}
