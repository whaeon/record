import { ApiError, apiFetch, parseJson } from "@/lib/http"

export type StrategyMetric = {
  id: number
  date: string
  strategy_id: number
  strategy_name: string
  total_picks: number
  limit_up_count: number
  failed_limit_count: number
  source?: string
  provenance?: string
  auto_total_picks?: number
  auto_limit_up_count?: number
  auto_failed_limit_count?: number
  corrected_at?: string
  seal_rate: number
  break_rate: number
}

export type CreateMetricInput = {
  date: string
  strategy_id: number
  total_picks: number
  limit_up_count: number
  failed_limit_count: number
}

export async function listMetricDates(): Promise<string[]> {
  const res = await apiFetch("/api/metrics/dates")
  return parseJson<string[]>(res)
}

export async function listMetrics(params?: {
  from?: string
  to?: string
  strategy_id?: number | "all"
  source?: "auto" | "manual"
}): Promise<StrategyMetric[]> {
  const q = new URLSearchParams()
  if (params?.from) q.set("from", params.from)
  if (params?.to) q.set("to", params.to)
  if (params?.strategy_id !== undefined) q.set("strategy_id", String(params.strategy_id))
  if (params?.source) q.set("source", params.source)
  const qs = q.toString()
  const res = await apiFetch(qs ? `/api/metrics?${qs}` : "/api/metrics")
  return parseJson<StrategyMetric[]>(res)
}

export async function createMetric(input: CreateMetricInput): Promise<StrategyMetric> {
  const res = await apiFetch("/api/metrics", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  })
  return parseJson<StrategyMetric>(res)
}

export async function updateMetric(
  id: number,
  input: CreateMetricInput
): Promise<StrategyMetric> {
  const res = await apiFetch(`/api/metrics/${id}`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  })
  return parseJson<StrategyMetric>(res)
}

export function existingMetricFromConflict(err: unknown): StrategyMetric | null {
  if (!(err instanceof ApiError) || err.status !== 409) return null
  const body = err.body
  if (!body || typeof body !== "object" || !("id" in body)) return null
  const rec = body as Partial<StrategyMetric>
  if (typeof rec.id !== "number") return null
  return rec as StrategyMetric
}
