import type { ParsedStrategy } from "../types/api"
import { request } from "../utils/request"

export function runStrategyAutoMetrics(strategyId: number, date: string): Promise<unknown> {
  return request<unknown>({
    path: `/api/strategies/${strategyId}/auto`,
    method: "POST",
    data: { date },
  })
}

export function parseStrategy(detail: string, date: string): Promise<ParsedStrategy> {
  return request<ParsedStrategy>({
    path: "/api/strategies/parse",
    method: "POST",
    data: { detail, date },
  })
}
