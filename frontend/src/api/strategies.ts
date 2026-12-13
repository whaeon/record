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

export type StrategyCondition = {
  field: string
  op: string
  value: unknown
  window?: number
}

export type StrategyIR = {
  version: number
  logic: "and" | "or"
  conditions: StrategyCondition[]
}

export type Strategy = {
  id: number
  name: string
  current_detail: string
  params: StrategyParams
  ir: StrategyIR
  is_active: boolean
  sort_order: number
  display_source: "auto" | "manual"
  created_at: string
  updated_at: string
}

// compileParamsToIR mirrors the backend migration so new strategies start from
// an equivalent condition tree instead of an empty one.
export function compileParamsToIR(p: StrategyParams): StrategyIR {
  const conditions: StrategyCondition[] = []
  const num = (field: string, op: string, value: number) => conditions.push({ field, op, value })
  if (p.amplitude_min != null && p.amplitude_max != null) {
    conditions.push({ field: "amplitude", op: "between", value: [p.amplitude_min, p.amplitude_max] })
  } else if (p.amplitude_min != null) num("amplitude", "gte", p.amplitude_min)
  else if (p.amplitude_max != null) num("amplitude", "lte", p.amplitude_max)
  if (p.exclude_st) conditions.push({ field: "is_st", op: "eq", value: false })
  if (p.exclude_new) num("list_days", "gte", 60)
  if (p.main_board_only) conditions.push({ field: "board", op: "in", value: ["main"] })
  if (p.high_over_preclose != null) num("high_ratio", "gt", p.high_over_preclose)
  if (p.open_not_limit) conditions.push({ field: "open_limit", op: "eq", value: false })
  if (p.free_float_mktcap_min != null && p.free_float_mktcap_max != null) {
    conditions.push({
      field: "free_float_mktcap",
      op: "between",
      value: [p.free_float_mktcap_min, p.free_float_mktcap_max],
    })
  } else if (p.free_float_mktcap_min != null) num("free_float_mktcap", "gte", p.free_float_mktcap_min)
  else if (p.free_float_mktcap_max != null) num("free_float_mktcap", "lte", p.free_float_mktcap_max)
  if (p.max_consecutive != null) num("consecutive_count", "lt", p.max_consecutive)
  if (p.min_pct != null) num("pct_chg", "gt", p.min_pct)
  if (p.max_price != null) num("close", "lte", p.max_price)
  return { version: 1, logic: "and", conditions }
}

export async function listStrategies(): Promise<Strategy[]> {
  const res = await apiFetch("/api/strategies")
  return parseJson<Strategy[]>(res)
}

export async function createStrategy(input: {
  name: string
  current_detail: string
  params?: StrategyParams
  ir?: StrategyIR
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
  input: {
    name: string
    current_detail: string
    params?: StrategyParams
    ir?: StrategyIR
    note?: string
  }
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

export type ConditionResult = {
  field: string
  op: string
  window?: number
  value: unknown
  actual: unknown
  pass: boolean
  missing?: boolean
}

export type PickForward = {
  date: string
  close: number
  pct_chg: number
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
  evidence: ConditionResult[]
  forward?: PickForward[]
}

export type FunnelStep = {
  field: string
  op: string
  window?: number
  value: unknown
  count: number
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
  metric_limit_up: number
  metric_failed_limit: number
  detail: string
  funnel: FunnelStep[]
  params: StrategyParams
  ir: StrategyIR
  forward_dates?: string[]
  picks: SelectionPick[]
}

export type SelectionPickDay = {
  date: string
  total: number
  limit_up: number
}

export async function getStrategyPicks(
  id: number,
  date: string,
  forwardDays = 3
): Promise<SelectionPickList> {
  const params = new URLSearchParams({ date, forward_days: String(forwardDays) })
  const res = await apiFetch(`/api/strategies/${id}/picks?${params.toString()}`)
  return parseJson<SelectionPickList>(res)
}

// setStrategyDisplaySource switches the tracking page between the auto snapshot
// and manually entered metrics for this strategy.
export async function setStrategyDisplaySource(
  id: number,
  source: "auto" | "manual"
): Promise<Strategy> {
  const res = await apiFetch(`/api/strategies/${id}/display-source`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ source }),
  })
  return parseJson<Strategy>(res)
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

export type PreviewResult = {
  date: string
  strategy_id: number
  strategy_name: string
  status: string
  total_picks: number
  limit_up_count: number
  failed_limit_count: number
  picks: Array<{ code: string; name: string; close: number; pct_chg: number }>
  message?: string
}

// previewSelection screens an IR for a date without writing anything.
export async function previewSelection(date: string, ir: StrategyIR): Promise<PreviewResult> {
  const res = await apiFetch("/api/selection/preview", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ date, ir }),
  })
  return parseJson<PreviewResult>(res)
}

export type ParsedStrategy = {
  detail: string
  date: string
  ir: StrategyIR
  explanation: string[]
  warnings: string[]
  preview: {
    date: string
    status: string
    total_picks: number
    limit_up_count: number
    failed_limit_count: number
    funnel: FunnelStep[]
    picks: Array<{ code: string; name: string; close: number; pct_chg: number }>
  }
}

// parseStrategy compiles prose into IR and previews the matches (no writes).
export async function parseStrategy(detail: string, date: string): Promise<ParsedStrategy> {
  const res = await apiFetch("/api/strategies/parse", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ detail, date }),
  })
  return parseJson<ParsedStrategy>(res)
}
