import { request } from "../utils/request"

export function runStrategyAutoMetrics(strategyId: number, date: string): Promise<unknown> {
  return request<unknown>({
    path: `/api/strategies/${strategyId}/auto`,
    method: "POST",
    data: { date },
  })
}
