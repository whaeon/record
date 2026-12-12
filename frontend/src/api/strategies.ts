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

export type SelectionPick = {
  date: string
  strategy_id: number
  code: string
  name: string
  board: string
  close: number
  pct_chg: number
  amplitude: number
  free_float_mktcap: number
  consecutive_count: number
  is_limit_up: boolean
  is_failed_limit: boolean
  strategy_revision_id: number
  created_at: string
}

export type SelectionPickList = {
  date: string
  strategy_id: number
  strategy_name: string
  total: number
  limit_up: number
  failed_limit: number
  metric_total: number
  metric_source: string
  detail: string
  params: StrategyParams
  picks: SelectionPick[]
}

export type SelectionPickDay = {
  date: string
  total: number
  limit_up: number
}

export async function getStrategyPicks(id: number, date: string): Promise<SelectionPickList> {
  const res = await apiFetch(`/api/strategies/${id}/picks?date=${encodeURIComponent(date)}`)
  return parseJson<SelectionPickList>(res)
}

export async function getStrategyPickDays(
  id: number,
  opts: { from?: string; to?: string } = {}
): Promise<SelectionPickDay[]> {
  const params = new URLSearchParams()
  if (opts.from) params.set("from", opts.from)
  if (opts.to) params.set("to", opts.to)
  const qs = params.toString()
  const res = await apiFetch(`/api/strategies/${id}/pick-days${qs ? `?${qs}` : ""}`)
  return parseJson<SelectionPickDay[]>(res)
}

// runStrategyAutoMetrics recomputes one strategy's picks and metrics for a date.
export async function runStrategyAutoMetrics(id: number, date: string): Promise<void> {
  const res = await apiFetch(`/api/strategies/${id}/auto`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ date }),
  })
  if (!res.ok) {
    throw new ApiError(res.status, await readError(res))
  }
}
