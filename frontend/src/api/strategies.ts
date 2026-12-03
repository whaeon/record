import { ApiError, apiFetch, parseJson, readError } from "@/lib/http"

export type StrategyParams = {
  amplitude_min: number | null
  amplitude_max: number | null
  exclude_st: boolean
  exclude_new: boolean
  main_board_only: boolean
  high_over_preclose: number | null
  open_not_limit: boolean
  free_float_mktcap_min: number | null
  free_float_mktcap_max: number | null
  max_consecutive: number | null
  min_pct: number | null
  max_price: number | null
}

export const DEFAULT_STRATEGY_PARAMS: StrategyParams = {
  amplitude_min: null,
  amplitude_max: null,
  exclude_st: true,
  exclude_new: true,
  main_board_only: true,
  high_over_preclose: 1.05,
  open_not_limit: true,
  free_float_mktcap_min: null,
  free_float_mktcap_max: null,
  max_consecutive: 3,
  min_pct: 5,
  max_price: null,
}

export type Strategy = {
  id: number
  name: string
  current_detail: string
  params: StrategyParams
  is_active: boolean
  sort_order: number
  created_at: string
  updated_at: string
}

export async function listStrategies(): Promise<Strategy[]> {
  const res = await apiFetch("/api/strategies")
  return parseJson<Strategy[]>(res)
}

export async function createStrategy(input: {
  name: string
  current_detail: string
  params?: StrategyParams
}): Promise<Strategy> {
  const res = await apiFetch("/api/strategies", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  })
  return parseJson<Strategy>(res)
}

export async function deleteStrategy(id: number): Promise<void> {
  const res = await apiFetch(`/api/strategies/${id}?confirm=true`, {
    method: "DELETE",
  })
  if (!res.ok) {
    throw new ApiError(res.status, await readError(res))
  }
}

export type StrategyRevision = {
  id: number
  strategy_id: number
  detail: string
  params: StrategyParams
  note: string
  changed_at: string
}

export async function setStrategyActive(id: number, is_active: boolean): Promise<Strategy> {
  const res = await apiFetch(`/api/strategies/${id}/active`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ is_active }),
  })
  return parseJson<Strategy>(res)
}

export async function updateStrategy(
  id: number,
  input: { name: string; current_detail: string; params?: StrategyParams; note?: string }
): Promise<Strategy> {
  const res = await apiFetch(`/api/strategies/${id}`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  })
  return parseJson<Strategy>(res)
}

export async function listRevisions(id: number): Promise<StrategyRevision[]> {
  const res = await apiFetch(`/api/strategies/${id}/revisions`)
  return parseJson<StrategyRevision[]>(res)
}

export async function reorderStrategies(ids: number[]): Promise<void> {
  const res = await apiFetch("/api/strategies/reorder", {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ ids }),
  })
  if (!res.ok) {
    throw new ApiError(res.status, await readError(res))
  }
}
