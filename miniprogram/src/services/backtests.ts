import type { BacktestConfig, BacktestDaily, BacktestOrder, BacktestRun } from "../types/api"
import { request } from "../utils/request"

export interface CreateBacktestInput {
  strategy_id: number
  revision_id?: number
  from: string
  to: string
  config?: BacktestConfig
}

export function listBacktests(limit = 50): Promise<BacktestRun[]> {
  return request<BacktestRun[]>({ path: "/api/backtests", method: "GET", data: { limit } })
}

export function getBacktest(id: number): Promise<BacktestRun> {
  return request<BacktestRun>({ path: `/api/backtests/${id}` })
}

export function getBacktestOrders(id: number): Promise<BacktestOrder[]> {
  return request<BacktestOrder[]>({ path: `/api/backtests/${id}/orders` })
}

export function getBacktestDaily(id: number): Promise<BacktestDaily[]> {
  return request<BacktestDaily[]>({ path: `/api/backtests/${id}/daily` })
}

export function createBacktest(input: CreateBacktestInput): Promise<BacktestRun> {
  return request<BacktestRun>({
    path: "/api/backtests",
    method: "POST",
    data: input as unknown as Record<string, unknown>,
  })
}

export function cancelBacktest(id: number): Promise<BacktestRun> {
  return request<BacktestRun>({ path: `/api/backtests/${id}/cancel`, method: "POST" })
}

export function starBacktest(id: number, starred: boolean): Promise<BacktestRun> {
  return request<BacktestRun>({
    path: `/api/backtests/${id}/star`,
    method: "POST",
    data: { starred },
  })
}

export function deleteBacktest(id: number): Promise<void> {
  return request<unknown>({ path: `/api/backtests/${id}`, method: "DELETE" }).then(() => undefined)
}
