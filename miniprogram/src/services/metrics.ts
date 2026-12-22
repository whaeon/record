import type { StrategyMetric } from "../types/api"
import { ApiError, request } from "../utils/request"

export interface ListMetricsParams {
  from?: string
  to?: string
  strategy_id?: number | "all"
  source?: "auto" | "manual"
}

export interface MetricInput {
  date: string
  strategy_id: number
  total_picks: number
  limit_up_count: number
  failed_limit_count: number
}

export function listMetricDates(): Promise<string[]> {
  return request<string[]>({ path: "/api/metrics/dates" })
}

export function listMetrics(params: ListMetricsParams = {}): Promise<StrategyMetric[]> {
  const data: Record<string, unknown> = {}
  if (params.from) data.from = params.from
  if (params.to) data.to = params.to
  if (params.strategy_id !== undefined) data.strategy_id = String(params.strategy_id)
  if (params.source) data.source = params.source
  return request<StrategyMetric[]>({ path: "/api/metrics", method: "GET", data })
}

export function createMetric(input: MetricInput): Promise<StrategyMetric> {
  return request<StrategyMetric>({
    path: "/api/metrics",
    method: "POST",
    data: input as unknown as Record<string, unknown>,
  })
}

export function updateMetric(id: number, input: MetricInput): Promise<StrategyMetric> {
  return request<StrategyMetric>({
    path: `/api/metrics/${id}`,
    method: "PUT",
    data: input as unknown as Record<string, unknown>,
  })
}

export function existingMetricFromConflict(err: unknown): StrategyMetric | null {
  if (!(err instanceof ApiError) || err.status !== 409) return null
  const body = err.body
  if (!body || typeof body !== "object" || !("id" in body)) return null
  const record = body as Partial<StrategyMetric>
  if (typeof record.id !== "number") return null
  return record as StrategyMetric
}
