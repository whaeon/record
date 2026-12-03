import { apiFetch, parseJson } from "@/lib/http"

export type CapabilityEntry = {
  source: string
  supported: boolean
  params?: string[]
}

export type Capabilities = {
  sources: string[]
  matrix: Record<string, CapabilityEntry[]>
}

export type RoutingInfo = {
  order: Record<string, string[]>
  breakers: Record<string, { failures: number; open: boolean; half_open: boolean }>
  min_interval_seconds: number
}

export type DatasetSummary = {
  name: string
  supported: boolean
  fetch_params: string[]
  read_params: string[]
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

export async function listRuns(dataset?: string, limit = 50): Promise<FetchRun[]> {
  const q = new URLSearchParams()
  if (dataset) q.set("dataset", dataset)
  q.set("limit", String(limit))
  const res = await apiFetch(`/api/datasource/runs?${q.toString()}`)
  return parseJson<FetchRun[]>(res)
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
