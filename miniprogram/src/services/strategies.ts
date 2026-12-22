import type { Strategy } from "../types/api"
import { request } from "../utils/request"

export interface StrategyInput {
  name: string
  current_detail: string
  note?: string
}

export function listStrategies(): Promise<Strategy[]> {
  return request<Strategy[]>({ path: "/api/strategies" })
}

export function createStrategy(input: StrategyInput): Promise<Strategy> {
  return request<Strategy>({
    path: "/api/strategies",
    method: "POST",
    data: input as unknown as Record<string, unknown>,
  })
}

export function updateStrategy(id: number, input: StrategyInput): Promise<Strategy> {
  return request<Strategy>({
    path: `/api/strategies/${id}`,
    method: "PUT",
    data: input as unknown as Record<string, unknown>,
  })
}

export function setStrategyActive(id: number, isActive: boolean): Promise<Strategy> {
  return request<Strategy>({
    path: `/api/strategies/${id}/active`,
    method: "PUT",
    data: { is_active: isActive },
  })
}

export function deleteStrategy(id: number): Promise<void> {
  return request<unknown>({
    path: `/api/strategies/${id}?confirm=true`,
    method: "DELETE",
  }).then(() => undefined)
}
