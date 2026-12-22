import type { SelectionPickDay, SelectionPickList } from "../types/api"
import { request } from "../utils/request"

export function getStrategyPicks(
  strategyId: number,
  date: string,
  forwardDays = 3,
): Promise<SelectionPickList> {
  return request<SelectionPickList>({
    path: `/api/strategies/${strategyId}/picks`,
    method: "GET",
    data: { date, forward_days: forwardDays },
  })
}

export function getStrategyPickDays(
  strategyId: number,
  from?: string,
  to?: string,
): Promise<SelectionPickDay[]> {
  const data: Record<string, unknown> = {}
  if (from) data.from = from
  if (to) data.to = to
  return request<SelectionPickDay[]>({
    path: `/api/strategies/${strategyId}/pick-days`,
    method: "GET",
    data,
  })
}
