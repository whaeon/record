import { apiFetch, parseJson } from "@/lib/http"

export type ExecutionSide = "buy" | "sell"
export type ExecutionPriceMode = "limit" | "manual"
export type ExecutionStatus =
  | "pending"
  | "received"
  | "filling"
  | "filled"
  | "skipped"
  | "failed"
  | "cancelled"
export type ExecutionAction = "manual" | "open" | "add" | "reduce" | "clear" | ""
export type ExecutionSource = "manual" | "live"

export type ExecutionIntent = {
  id: number
  code: string
  name: string
  side: ExecutionSide
  action: ExecutionAction
  source: ExecutionSource
  shares: number
  price_mode: ExecutionPriceMode
  limit_price: number | null
  strategy_id: number
  strategy_name: string
  reason: string
  note: string
  config_id: number
  status: ExecutionStatus
  message: string
  filled_price: number | null
  filled_shares: number
  filled_fee: number
  expires_at: string
  created_by: string
  created_at: string
  acked_at: string
  completed_at: string
  updated_at: string
}

export type ExecutionIntentList = {
  items: ExecutionIntent[]
  agent_online: number
}

export type CreateExecutionIntentInput = {
  code: string
  name?: string
  side: ExecutionSide
  shares: number
  price_mode: ExecutionPriceMode
  limit_price?: number
  reason?: string
  note?: string
  ttl_seconds?: number
  expires_at?: string
}

export async function listExecutionIntents(params: { limit?: number; active?: boolean } = {}): Promise<ExecutionIntentList> {
  const query = new URLSearchParams()
  if (params.limit) query.set("limit", String(params.limit))
  if (params.active) query.set("active", "1")
  const suffix = query.toString() ? `?${query.toString()}` : ""
  const res = await apiFetch(`/api/execution/intents${suffix}`)
  return parseJson<ExecutionIntentList>(res)
}

export async function createExecutionIntent(input: CreateExecutionIntentInput): Promise<ExecutionIntent> {
  const res = await apiFetch("/api/execution/intents", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  })
  return parseJson<ExecutionIntent>(res)
}

export async function cancelExecutionIntent(id: number): Promise<ExecutionIntent> {
  const res = await apiFetch(`/api/execution/intents/${id}/cancel`, { method: "POST" })
  return parseJson<ExecutionIntent>(res)
}

export async function fillExecutionIntent(
  id: number,
  price: number,
  shares: number,
  fee?: number,
): Promise<ExecutionIntent> {
  const res = await apiFetch(`/api/execution/intents/${id}/fill`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ price, shares, fee }),
  })
  return parseJson<ExecutionIntent>(res)
}

export type LiveParams = {
  eval_mode: "snapshot" | "bar" | "minute"
  no_open_before: string
  no_open_after: string
  open_eval_until: string
  close_eval_from: string
  confirm_seconds: number
  max_signals_per_round: number
  max_signals_per_day: number
  max_triggers_per_code_per_day: number
  cooldown_seconds: number
  retrigger_cancelled: boolean
  order_ttl_seconds: number
  requote_enabled: boolean
  max_chase_slippage_pct: number
  daily_max_opens: number
  add_min_interval_minutes: number
  capital_weight: number
  priority: number
  boards?: string[]
  exclude_st: boolean
  min_list_days: number
  max_price: number
  min_price: number
}

export type LiveParamsInput = Partial<LiveParams>

export type ExecutionConfig = {
  id: number
  strategy_id: number
  strategy_name: string
  enabled: boolean
  price_mode: ExecutionPriceMode
  config: string
  live_params: LiveParams
  backtest_run_id: number
  created_at: string
  updated_at: string
}

export type ExecutionConfigInput = {
  strategy_id: number
  enabled: boolean
  price_mode: ExecutionPriceMode
  backtest_run_id?: number
  config?: unknown
  live_params?: LiveParamsInput
}

export async function listExecutionConfigs(): Promise<ExecutionConfig[]> {
  const res = await apiFetch("/api/execution/configs")
  const data = await parseJson<{ items: ExecutionConfig[] }>(res)
  return data.items ?? []
}

export async function upsertExecutionConfig(input: ExecutionConfigInput): Promise<ExecutionConfig> {
  const res = await apiFetch("/api/execution/configs", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  })
  return parseJson<ExecutionConfig>(res)
}

export type LivePosition = {
  code: string
  name: string
  board: string
  shares: number
  cost: number
  tranches: number
  entry_date: string
  last_price: number
  available_shares: number
  realized: number
  config_id: number
}

export type LiveRiskConfig = {
  max_total_pct: number
  max_position_pct: number
  max_positions: number
  min_cash_reserve_pct: number
  daily_max_buy_amount: number
  daily_max_buy_count: number
  daily_max_loss: number
  max_consecutive_losses: number
  max_order_amount: number
  max_order_shares: number
  price_deviation_pct: number
  no_open_before: string
  no_open_after: string
}

export type LiveFeeConfig = {
  commission_rate: number
  min_commission: number
  stamp_rate: number
  transfer_rate: number
  slippage: number
}

export type LiveAccount = {
  initial_capital: number
  cash: number
  positions: LivePosition[]
  risk_config: LiveRiskConfig
  fee_config: LiveFeeConfig | null
  market_value: number
  equity: number
  realized_pnl: number
  today_realized_pnl: number
  unrealized_pnl: number
  cash_flow_total: number
  updated_at: string
}

export async function getLiveAccount(): Promise<LiveAccount> {
  const res = await apiFetch("/api/execution/account")
  return parseJson<LiveAccount>(res)
}

export async function resetLiveAccount(initial_capital: number): Promise<LiveAccount> {
  const res = await apiFetch("/api/execution/account/reset", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ initial_capital }),
  })
  return parseJson<LiveAccount>(res)
}

export type LiveEngineStatus = {
  enabled: boolean
  running: boolean
  in_session: boolean
  force_session: boolean
  poll_seconds: number
  active_configs: number
  last_scan_at: string
  last_error: string
  last_message: string
  data_status: string
  data_age_seconds: number
  data_source: string
  snapshot_codes: number
  expired_last: number
  dry_run: boolean
}

export async function getLiveEngineStatus(): Promise<LiveEngineStatus> {
  const res = await apiFetch("/api/execution/live/status")
  return parseJson<LiveEngineStatus>(res)
}

export async function scanLiveNow(): Promise<{ created: number; status: LiveEngineStatus }> {
  const res = await apiFetch("/api/execution/live/scan", { method: "POST" })
  return parseJson<{ created: number; status: LiveEngineStatus }>(res)
}

export async function updateLiveAccountSettings(input: {
  risk_config?: LiveRiskConfig
  fee_config?: LiveFeeConfig | null
}): Promise<LiveAccount> {
  const res = await apiFetch("/api/execution/account/settings", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  })
  return parseJson<LiveAccount>(res)
}

export type LiveTrade = {
  id: number
  intent_id: number
  code: string
  name: string
  board: string
  side: ExecutionSide
  action: string
  shares: number
  price: number
  amount: number
  fee: number
  realized_pnl: number
  trade_date: string
  config_id: number
  source: string
  reversed: boolean
  corrected: boolean
  note: string
  created_at: string
  updated_at: string
}

export async function listLiveTrades(params: { limit?: number; date?: string } = {}): Promise<LiveTrade[]> {
  const query = new URLSearchParams()
  if (params.limit) query.set("limit", String(params.limit))
  if (params.date) query.set("date", params.date)
  const suffix = query.toString() ? `?${query.toString()}` : ""
  const res = await apiFetch(`/api/execution/trades${suffix}`)
  const data = await parseJson<{ items: LiveTrade[] }>(res)
  return data.items ?? []
}

export async function correctLiveTrade(
  id: number,
  input: { price: number; shares: number; fee?: number; reason?: string },
): Promise<{ trade: LiveTrade; intent: ExecutionIntent | null }> {
  const res = await apiFetch(`/api/execution/trades/${id}/correct`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  })
  return parseJson<{ trade: LiveTrade; intent: ExecutionIntent | null }>(res)
}

export type LiveScanLog = {
  id: number
  scan_at: string
  trading_date: string
  config_id: number
  strategy_id: number
  code: string
  action: string
  outcome: string
  reason: string
  detail: string
  created_at: string
}

export async function listLiveScanLogs(
  params: { limit?: number; date?: string; config_id?: number } = {},
): Promise<LiveScanLog[]> {
  const query = new URLSearchParams()
  if (params.limit) query.set("limit", String(params.limit))
  if (params.date) query.set("date", params.date)
  if (params.config_id) query.set("config_id", String(params.config_id))
  const suffix = query.toString() ? `?${query.toString()}` : ""
  const res = await apiFetch(`/api/execution/live/logs${suffix}`)
  const data = await parseJson<{ items: LiveScanLog[] }>(res)
  return data.items ?? []
}

export type LiveCashFlow = {
  id: number
  amount: number
  note: string
  created_at: string
}

export async function listLiveCashFlows(limit = 100): Promise<LiveCashFlow[]> {
  const res = await apiFetch(`/api/execution/cash-flows?limit=${limit}`)
  const data = await parseJson<{ items: LiveCashFlow[] }>(res)
  return data.items ?? []
}

export async function addLiveCashFlow(amount: number, note: string): Promise<LiveCashFlow> {
  const res = await apiFetch("/api/execution/cash-flows", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ amount, note }),
  })
  return parseJson<LiveCashFlow>(res)
}
