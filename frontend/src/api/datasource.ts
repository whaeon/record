import { ApiError, ConnectionError, apiFetch, notifyUnauthorized, parseJson } from "@/lib/http"

export type CapabilityEntry = {
  source: string
  supported: boolean
  params?: string[]
}

export type Capabilities = {
  sources: string[]
  matrix: Record<string, CapabilityEntry[]>
}

export type RateLimitStatus = {
  rate_limited: boolean
  backing_off: boolean
  consecutive_limits: number
  last_limited_at: string | null
  backoff_remaining_seconds: number
  backoff_seconds: number
}

export type RecollectResult = {
  dataset: string
  run_id: number
  rows_written: number
  schema_version: number
  skipped?: string
  diff?: { added: number; updated: number; deleted: number }
}

export type RoutingInfo = {
  order: Record<string, string[]>
  breakers: Record<string, { failures: number; open: boolean; half_open: boolean }>
  min_interval_seconds: number
  jitter_seconds?: number
  rate_limit?: RateLimitStatus
}

export type DatasetContract = {
  name: string
  purpose: string
  default_scheduled: boolean
  min_rows: number
  coverage_of: string | null
  coverage_ratio: number
  empty_ok: boolean
  supports_range: boolean
  backfillable: boolean
  snapshot: boolean
  table: string
  date_col: string | null
  has_fetched_at: boolean
  row_scope: "date" | "as_of" | "snapshot_active"
  coverage_unit: "rows" | "codes"
  close_check: boolean
  no_data_on_out_of_range: boolean
  accept_empty_rows: boolean
  backfill_unit: "day" | "trading_day" | "code_batch" | "range"
  ledger_source: boolean
  min_schema_version: number
  auto_backfill: boolean
}

export type DatasetSummary = {
  name: string
  supported: boolean
  fetch_params: string[]
  read_params: string[]
  contract?: DatasetContract
}

export type DatasetDisplayMeta = {
  label: string
  purpose: string
}

export type DatasetMetadata = {
  datasets: Record<string, DatasetDisplayMeta>
  fields: Record<string, string>
  sources: Record<string, string>
}

export type FetchRun = {
  id: number
  dataset: string
  params: string
  source: string
  started_at: string
  finished_at: string
  status: string
  rows_fetched: number
  error_code: string
  error_detail: string
  attempts: string
  raw_payload: string
}

// DatasetCoverage mirrors the backend coverage ledger. Status values are
// computed by the backend from dataset_days and the trading calendar; the UI
// must not infer them from fetch runs.
export type DatasetCoverage = {
  dataset: string
  snapshot: boolean
  status: "ok" | "missing" | "failed" | "no_data"
  latest_date: string
  earliest_date: string
  days: number
  no_data_days: number
  recent_missing: string[]
  last_success_at: string
  last_attempt_at: string
  last_error_code: string
  last_error_date: string
  unresolved_failed: number
  acknowledged_failed: number
  expired_failed: number
  snapshot_date: string
  snapshot_rows: number
  snapshot_added: number
  snapshot_retired: number
}

export type UniverseChange = {
  code: string
  name: string
}

export type SnapshotChanges = {
  dataset: string
  date: string
  added: UniverseChange[]
  retired: UniverseChange[]
}

// DatasetFailure is one failed ledger day. Acknowledged failures stay visible
// for auditing but no longer drive coverage status.
export type DatasetFailure = {
  date: string
  error_code: string
  last_attempt_at: string
  acknowledged_at: string
  ack_note: string
  expired: boolean
}

export type DatasetFailures = {
  dataset: string
  cutoff: string
  unresolved: DatasetFailure[]
  acknowledged: DatasetFailure[]
}

export type TestResult = {
  dataset: string
  ok: boolean
  status: number
  elapsed_ms: number
  count?: number
  schema_version?: number
  attempts?: unknown
  sample?: unknown[]
  error?: string
  error_code?: string
  raw?: unknown
}

export async function getCapabilities(): Promise<Capabilities> {
  const res = await apiFetch("/api/datasource/capabilities")
  return parseJson<Capabilities>(res)
}

export async function getRouting(): Promise<RoutingInfo> {
  const res = await apiFetch("/api/datasource/routing")
  return parseJson<RoutingInfo>(res)
}

export async function getDatasets(): Promise<DatasetSummary[]> {
  const res = await apiFetch("/api/datasource/datasets")
  const body = await parseJson<{ datasets: DatasetSummary[] }>(res)
  return body.datasets ?? []
}

export async function getDatasetMetadata(): Promise<DatasetMetadata> {
  const res = await apiFetch("/api/datasource/metadata")
  const body = await parseJson<Partial<DatasetMetadata>>(res)
  return {
    datasets: body.datasets ?? {},
    fields: body.fields ?? {},
    sources: body.sources ?? {},
  }
}

export type CollectResult = {
  run_id: number
  rows_written: number
  schema_version: number
  skipped?: string
}

// collectDataset fetches one dataset once (normal completeness pre-check, no
// replacement). Snapshot datasets (securities) ignore date and refresh the
// universe for today instead of launching a full scheduled collection round.
export async function collectDataset(dataset: string, date?: string): Promise<CollectResult> {
  const res = await apiFetch("/api/datasource/collect", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ dataset, date: date ?? "" }),
  })
  return parseJson<CollectResult>(res)
}

// getCoverage reads the backend-computed coverage ledger for the last N
// trading days. Missing days, no-data days and status all come from here.
export async function recollectDataset(dataset: string, date: string): Promise<RecollectResult> {
  const res = await apiFetch("/api/datasource/recollect", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ dataset, date }),
  })
  return parseJson<RecollectResult>(res)
}

export async function getCoverage(days = 7): Promise<DatasetCoverage[]> {
  const res = await apiFetch(`/api/datasource/coverage?days=${days}`)
  const body = await parseJson<{ datasets: DatasetCoverage[] }>(res)
  return body.datasets ?? []
}

// getFailures lists a dataset's failed ledger days, split into unresolved and
// acknowledged, so the UI can offer per-day confirmation.
export async function getFailures(dataset: string): Promise<DatasetFailures> {
  const res = await apiFetch(`/api/datasource/coverage/${encodeURIComponent(dataset)}/failures`)
  return parseJson<DatasetFailures>(res)
}

// ackFailure acknowledges one failed day, or all unresolved failures when date
// is omitted. Returns refreshed coverage.
export async function ackFailure(
  dataset: string,
  date?: string,
  note = ""
): Promise<DatasetCoverage> {
  const res = await apiFetch(`/api/datasource/coverage/${encodeURIComponent(dataset)}/ack`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(date ? { date, note } : { note }),
  })
  return parseJson<DatasetCoverage>(res)
}

export async function unackFailure(dataset: string, date: string): Promise<DatasetCoverage> {
  const res = await apiFetch(
    `/api/datasource/coverage/${encodeURIComponent(dataset)}/ack/${encodeURIComponent(date)}`,
    { method: "DELETE" }
  )
  return parseJson<DatasetCoverage>(res)
}

// getSnapshotChanges lists the stocks that entered or left a snapshot dataset's
// universe on its most recent snapshot date.
export async function getSnapshotChanges(dataset: string): Promise<SnapshotChanges> {
  const res = await apiFetch(
    `/api/datasource/coverage/${encodeURIComponent(dataset)}/snapshot`
  )
  return parseJson<SnapshotChanges>(res)
}

// listRuns 按数据集/状态/日期直接查原始采集请求；数据集详情页的「最近采集请求」
// 用它做服务端过滤（不同于按调度轮次下钻）。
export type RunFilter = {
  dataset?: string
  status?: string
  from?: string
  to?: string
  limit?: number
}

export async function listRuns(filter: RunFilter = {}): Promise<FetchRun[]> {
  const q = new URLSearchParams()
  if (filter.dataset) q.set("dataset", filter.dataset)
  if (filter.status) q.set("status", filter.status)
  if (filter.from) q.set("from", filter.from)
  if (filter.to) q.set("to", filter.to)
  q.set("limit", String(filter.limit ?? 50))
  const res = await apiFetch(`/api/datasource/runs?${q.toString()}`)
  return parseJson<FetchRun[]>(res)
}

export async function getRun(id: number): Promise<FetchRun> {
  const res = await apiFetch(`/api/datasource/runs/${id}`)
  return parseJson<FetchRun>(res)
}

export type BrowseParams = {
  date?: string
  start?: string
  end?: string
  code?: string
  codes?: string
  board?: string
  status?: string
  limit?: number
  offset?: number
}

export type BrowseResult = {
  dataset: string
  rows: Record<string, unknown>[]
  total: number
  limit: number
  offset: number
}

export async function browseData(dataset: string, params: BrowseParams = {}): Promise<BrowseResult> {
  const q = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== "") q.set(key, String(value))
  }
  const res = await apiFetch(`/api/datasource/data/${dataset}?${q.toString()}`)
  return parseJson<BrowseResult>(res)
}

export type BackfillJob = {
  id: number
  dataset: string
  status: "pending" | "running" | "success" | "partial" | "failed" | "cancelled"
  from: string
  to: string
  params: Record<string, unknown>
  total_units: number
  done_units: number
  failed_units: number
  rows_written: number
  current_unit: string
  failed_unit_keys: string[]
  error: string
  created_at: string
  started_at: string
  finished_at: string
  updated_at: string
}

// AutoBackfillStatus mirrors the backend automatic historical backfill planner.
export type AutoBackfillStatus = {
  enabled: boolean
  paused: boolean
  window: string
  window_active: boolean
  units_today: number
  max_units: number
  lookback_days: number
  range_days: number
  max_attempts: number
  datasets: string[]
  excluded_datasets?: string[]
  unknown_override?: string[]
  explicit_override?: string[]
  active_job_id: number
  active_dataset: string
  active_status: string
  active_unit: string
  active_done: number
  active_total: number
  last_plan: string
  last_run_at: string
  next_run_at: string
}

export async function getAutoBackfillStatus(): Promise<AutoBackfillStatus> {
  const res = await apiFetch("/api/datasource/auto-backfill")
  return parseJson<AutoBackfillStatus>(res)
}

export async function pauseAutoBackfill(): Promise<AutoBackfillStatus> {
  const res = await apiFetch("/api/datasource/auto-backfill/pause", { method: "POST" })
  return parseJson<AutoBackfillStatus>(res)
}

export async function resumeAutoBackfill(): Promise<AutoBackfillStatus> {
  const res = await apiFetch("/api/datasource/auto-backfill/resume", { method: "POST" })
  return parseJson<AutoBackfillStatus>(res)
}

export async function runAutoBackfill(): Promise<AutoBackfillStatus> {
  const res = await apiFetch("/api/datasource/auto-backfill/run", { method: "POST" })
  return parseJson<AutoBackfillStatus>(res)
}

export async function createBackfillJob(
  dataset: string,
  from: string,
  to: string,
  params: Record<string, unknown> = {}
): Promise<BackfillJob> {
  const res = await apiFetch("/api/datasource/backfill", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ dataset, from, to, params }),
  })
  return parseJson<BackfillJob>(res)
}

export async function listBackfillJobs(limit = 20): Promise<BackfillJob[]> {
  const res = await apiFetch(`/api/datasource/backfill?limit=${limit}`)
  return parseJson<BackfillJob[]>(res)
}

export async function getBackfillJob(id: number): Promise<BackfillJob> {
  const res = await apiFetch(`/api/datasource/backfill/${id}`)
  return parseJson<BackfillJob>(res)
}

export async function cancelBackfillJob(id: number): Promise<BackfillJob> {
  const res = await apiFetch(`/api/datasource/backfill/${id}/cancel`, { method: "POST" })
  return parseJson<BackfillJob>(res)
}

export async function retryBackfillJob(id: number): Promise<BackfillJob> {
  const res = await apiFetch(`/api/datasource/backfill/${id}/retry`, { method: "POST" })
  return parseJson<BackfillJob>(res)
}

export async function testConnection(
  dataset: string,
  params: Record<string, unknown>
): Promise<TestResult> {
  const res = await apiFetch("/api/datasource/test", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ dataset, params }),
  })
  return parseJson<TestResult>(res)
}

// ---- TDX file imports (T-108) ---------------------------------------------
// A job is created immediately and processed in the datasource service; the
// page polls getUpload until the status leaves pending/running.

export type UploadFileKind = "day" | "lc1" | "lc5" | "zip" | "unknown"

export type UploadFileDetail = {
  file: string
  code: string
  kind: Exclude<UploadFileKind, "zip" | "unknown">
  rows?: number
  added?: number
  updated?: number
  existing?: number
  no_prev_close?: number
  invalid?: number
  skipped?: number
  mapping_version?: number
  period?: number
  error?: string
}

export type UploadJobStatus = "pending" | "running" | "success" | "partial" | "failed"

export type UploadJob = {
  id: number
  source: string
  status: UploadJobStatus
  overwrite: boolean
  files_total: number
  files_done: number
  rows_read: number
  rows_written: number
  rows_skipped: number
  min_date: string
  max_date: string
  detail: {
    files?: UploadFileDetail[]
    unknown_codes?: string[]
  }
  error: string
  created_at: string
  started_at: string
  finished_at: string
}

export type UploadCreated = {
  id: number
  status: string
  files_total: number
  ignored: number
}

// createUpload posts the files through XMLHttpRequest rather than fetch so the
// browser can report upload progress (fetch has no upload-side events). The
// callback receives cumulative bytes of the multipart body; callers map that
// to per-file status using the submitted file sizes.
export function createUpload(
  files: File[],
  overwrite: boolean,
  onProgress?: (loaded: number, total: number) => void
): Promise<UploadCreated> {
  return new Promise((resolve, reject) => {
    const form = new FormData()
    form.set("overwrite", overwrite ? "true" : "false")
    for (const file of files) form.append("files", file, file.name)
    const xhr = new XMLHttpRequest()
    xhr.open("POST", "/api/datasource/uploads")
    xhr.withCredentials = true
    xhr.upload.onprogress = (event) => {
      if (event.lengthComputable) onProgress?.(event.loaded, event.total)
    }
    xhr.onload = () => {
      let body: unknown = null
      try {
        body = JSON.parse(xhr.responseText)
      } catch {
        // non-JSON response (e.g. nginx 413 page)
      }
      if (xhr.status >= 200 && xhr.status < 300) {
        resolve(body as UploadCreated)
        return
      }
      if (xhr.status === 401) notifyUnauthorized("/api/datasource/uploads")
      const message =
        (body as { error?: string } | null)?.error ?? `上传失败（HTTP ${xhr.status}）`
      reject(new ApiError(xhr.status, message, body))
    }
    xhr.onerror = () => reject(new ConnectionError())
    xhr.onabort = () => reject(new Error("上传已取消"))
    xhr.send(form)
  })
}

export async function getUpload(id: number): Promise<UploadJob> {
  const res = await apiFetch(`/api/datasource/uploads/${id}`)
  return parseJson<UploadJob>(res)
}

export async function listUploads(limit = 20): Promise<UploadJob[]> {
  const res = await apiFetch(`/api/datasource/uploads?limit=${limit}`)
  const body = await parseJson<{ jobs: UploadJob[] }>(res)
  return body.jobs ?? []
}

// ---- canonical dataset transfer (minute_bars / daily_bars) -----------------

export type CanonicalDataset = "minute_bars" | "daily_bars"

export type CanonicalImportResult = {
  dataset: CanonicalDataset
  overwrite: boolean
  rows_read: number
  rows_written: number
  rows_skipped: number
  dates: string[]
  min_date: string
  max_date: string
}

export function canonicalExportUrl(dataset: CanonicalDataset, start: string, end: string): string {
  const q = new URLSearchParams({ dataset, start, end })
  return `/api/datasource/export?${q.toString()}`
}

export function importCanonicalDataset(
  dataset: CanonicalDataset,
  file: File,
  overwrite: boolean,
  onProgress?: (loaded: number, total: number) => void
): Promise<CanonicalImportResult> {
  return new Promise((resolve, reject) => {
    const form = new FormData()
    form.set("dataset", dataset)
    form.set("overwrite", overwrite ? "true" : "false")
    form.append("file", file, file.name)
    const xhr = new XMLHttpRequest()
    xhr.open("POST", "/api/datasource/import")
    xhr.withCredentials = true
    xhr.upload.onprogress = (event) => {
      if (event.lengthComputable) onProgress?.(event.loaded, event.total)
    }
    xhr.onload = () => {
      let body: unknown = null
      try {
        body = JSON.parse(xhr.responseText)
      } catch {
        // non-JSON response (e.g. nginx 413 page)
      }
      if (xhr.status >= 200 && xhr.status < 300) {
        resolve(body as CanonicalImportResult)
        return
      }
      if (xhr.status === 401) notifyUnauthorized("/api/datasource/import")
      const message =
        (body as { error?: string } | null)?.error ?? `导入失败（HTTP ${xhr.status}）`
      reject(new ApiError(xhr.status, message, body))
    }
    xhr.onerror = () => reject(new ConnectionError())
    xhr.onabort = () => reject(new Error("导入已取消"))
    xhr.send(form)
  })
}
