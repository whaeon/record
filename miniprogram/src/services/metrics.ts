import type { StrategyMetric } from "../types/api"
import { request } from "../utils/request"

export interface ListMetricsParams {
  from?: string
  to?: string
  strategy_id?: number | "all"
  source?: "auto" | "manual"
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
