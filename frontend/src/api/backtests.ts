import { ApiError, apiFetch, parseJson, readError } from "@/lib/http"

export type TradeCondition = {
  field: string
  op: string
  value: unknown
  window?: number
  window2?: number
}

export type TradeRule = {
  logic: "and" | "or"
  conditions: TradeCondition[]
  at?: "open" | "close"
}

export type BacktestSize = {
  initial_capital: number
  equity_pct: number
  default_position_pct?: number
  max_position_pct?: number
  max_total_pct?: number
  allow_add_on_entry_day?: boolean
  lot: number
  max_tranches: number
  max_positions: number
  min_holding_days: number
  max_holding_days: number
}

export type BacktestFees = {
  commission_rate: number
  min_commission: number
  stamp_rate: number
  transfer_rate: number
  slippage: number
  impact_coef?: number
}

export type TradeSize = {
  type: "pct" | "amount"
  value: number
}

export type TradeActionRule = {
  id: string
  action: "open" | "add" | "reduce" | "clear"
  at?: "open" | "close"
  trigger: TradeRule
  fraction?: number
  size?: TradeSize
}

export type BacktestIntradayGuard = {
  failed_board_stop?: boolean
  min_board_fills?: number
}

export type BacktestPositionRiskConfig = {
  risk_per_trade_pct?: number
  stop_loss_pct?: number
  take_profit_pct?: number
  trailing_stop_pct?: number
  trailing_activation_pct?: number
  atr_period?: number
  atr_stop_multiplier?: number
  volatility_target_pct?: number
  time_stop_days?: number
  drawdown_stop_pct?: number
}

export type BacktestRiskConfig = {
  max_total_pct?: number
  max_position_pct?: number
  max_positions?: number
  min_cash_reserve_pct?: number
  daily_max_buy_amount?: number
  daily_max_buy_count?: number
  daily_max_loss?: number
  max_consecutive_losses?: number
  max_order_amount?: number
  max_order_shares?: number
  price_deviation_pct?: number
  no_open_before?: string
  no_open_after?: string
}

export type BacktestConfig = {
  version?: number
  rules?: TradeActionRule[]
  fill?: {
    mode: string
    fill_probability?: number
    queue_max_attempts?: number
    queue_timeout_minutes?: number
    queue_min_turnover_pct?: number
    queue_max_turnover_pct?: number
  }
  execution?: {
    level: "daily" | "minute" | "auto"
    signal_mode?: "next_day" | "minute_replay"
    signal_delay_days?: number
    max_volume_participation_pct?: number
    max_order_amount?: number
    max_order_shares?: number
    partial_fill_mode?: "allow" | "retry" | "cancel"
  }
  size: BacktestSize
  fees: BacktestFees
  data: {
    completeness_ratio: number
    min_coverage_ratio?: number
    minute_fallback?: "allow" | "forbid"
    require_limit_pool: boolean
  }
  risk_config?: BacktestRiskConfig
  position_risk?: BacktestPositionRiskConfig
  adjust?: "none" | "qfq" | "hfq"
  benchmark?: "none" | "hs300" | "zz500" | "zz1000" | "equal_weight"
  intraday_guard?: BacktestIntradayGuard
  walk_forward?: WalkForwardConfig
}

export type WalkForwardConfig = {
  train_days: number
  test_days: number
  step_days?: number
  objective?: "total_return" | "sharpe_ratio" | "calmar_ratio"
  candidates?: BacktestConfig[]
}

export type WalkForwardCandidateScore = {
  name: string
  train_return: number
  train_sharpe: number
  train_calmar: number
  selected: boolean
}

export type WalkForwardWindow = {
  index: number
  train_from: string
  train_to: string
  test_from: string
  test_to: string
  best_candidate: string
  train_return: number
  train_sharpe: number
  train_calmar: number
  test_is_out_of_sample: boolean
  test_return: number
  test_max_drawdown: number
  test_sharpe: number
  test_trade_count: number
  test_win_count: number
  test_loss_count: number
  test_win_rate: number
  candidates?: WalkForwardCandidateScore[]
}

export type WalkForwardResult = {
  out_of_sample: boolean
  train_days: number
  test_days: number
  step_days: number
  objective: string
  windows: WalkForwardWindow[]
  oos_compounded_return: number
  oos_average_window_return: number
  oos_max_drawdown: number
  oos_sharpe_ratio: number
  oos_positive_windows: number
  oos_window_count: number
  oos_positive_rate: number
  oos_return_std_dev: number
  oos_worst_window_return: number
  oos_best_window_return: number
  unstable: boolean
  stability_note?: string
}

export type BacktestSummary = {
  initial_capital: number
  final_equity: number
  total_return: number
  annualized_return: number
  max_drawdown: number
  trade_count: number
  win_count: number
  loss_count: number
  win_rate: number
  avg_return: number
  median_return: number
  profit_factor: number
  avg_holding_days: number
  signal_count: number
  buy_count: number
  add_count: number
  sell_count: number
  seal_continue_1: number
  seal_continue_1_total: number
  seal_continue_2: number
  seal_continue_2_total: number
  skipped: Record<string, number>
  warnings: string[]
  participating_days?: number
  skipped_days?: number
  low_coverage_days?: number
  minute_missing_fallback_days?: number
  minute_missing_skipped_days?: number
  data_skipped_reasons?: Record<string, number>
  risk_exit_reasons?: Record<string, number>
  unfilled_shares?: number
  unfilled_orders?: number
  slippage_cost?: number
  total_fee?: number
  fee_drag_pct?: number
  benchmark_name?: string
  benchmark_return?: number
  benchmark_annualized_return?: number
  excess_return?: number
  annualized_excess_return?: number
  alpha?: number
  beta?: number
  sharpe_ratio?: number
  sortino_ratio?: number
  calmar_ratio?: number
  max_drawdown_days?: number
  monthly_returns?: { period: string; return: number }[]
  yearly_returns?: { period: string; return: number }[]
  turnover_rate?: number
  cash_utilization_pct?: number
  sample_sufficient?: boolean
  sample_note?: string
  avg_return_ci95_low?: number
  avg_return_ci95_high?: number
  walk_forward?: WalkForwardResult
}

export type BacktestRun = {
  id: number
  strategy_id: number
  strategy_name: string
  revision_id: number
  from: string
  to: string
  status: "pending" | "running" | "success" | "failed" | "cancelled"
  config: BacktestConfig
  summary: BacktestSummary
  data_versions: Record<string, unknown>
  progress_done: number
  progress_total: number
  current_step: string
  error: string
  starred: boolean
  parent_run_id?: number
  variant_kind?: string
  created_at: string
  started_at: string
  finished_at: string
}

export type BacktestOrder = {
  id: number
  run_id: number
  date: string
  code: string
  name: string
  side: "buy" | "add" | "sell" | "reduce" | "clear" | "skip"
  tranche: number
  price: number
  shares: number
  amount: number
  fee: number
  pnl: number
  pnl_rate?: number
  minute?: string
  free_float_turnover?: number
  planned_shares?: number
  unfilled_shares?: number
  unfilled_reason?: string
  slippage_cost?: number
  reason: string
  created_at: string
}

export type BacktestDaily = {
  run_id: number
  date: string
  equity: number
  cash: number
  market_value: number
  positions: number
  signals: number
  buys: number
  adds: number
  sells: number
  drawdown: number
  skips: Record<string, number>
  benchmark_equity?: number
  benchmark_return?: number
  excess_return?: number
}

export async function listBacktests(limit = 50): Promise<BacktestRun[]> {
  const res = await apiFetch(`/api/backtests?limit=${limit}`)
  return parseJson<BacktestRun[]>(res)
}

export async function getBacktest(id: number): Promise<BacktestRun> {
  const res = await apiFetch(`/api/backtests/${id}`)
  return parseJson<BacktestRun>(res)
}

export async function createBacktestVariants(
  id: number,
  kinds?: string[]
): Promise<{ items: BacktestRun[] }> {
  const res = await apiFetch(`/api/backtests/${id}/variants`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(kinds?.length ? { kinds } : {}),
  })
  return parseJson<{ items: BacktestRun[] }>(res)
}

export async function getBacktestVariants(id: number): Promise<{ items: BacktestRun[] }> {
  const res = await apiFetch(`/api/backtests/${id}/variants`)
  return parseJson<{ items: BacktestRun[] }>(res)
}

export async function createBacktestWalkForward(
  id: number,
  config: WalkForwardConfig
): Promise<BacktestRun> {
  const res = await apiFetch(`/api/backtests/${id}/walk-forward`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(config),
  })
  return parseJson<BacktestRun>(res)
}

export async function getBacktestOrders(id: number): Promise<BacktestOrder[]> {
  const res = await apiFetch(`/api/backtests/${id}/orders`)
  return parseJson<BacktestOrder[]>(res)
}

export async function getBacktestDaily(id: number): Promise<BacktestDaily[]> {
  const res = await apiFetch(`/api/backtests/${id}/daily`)
  return parseJson<BacktestDaily[]>(res)
}

export async function createBacktest(input: {
  strategy_id: number
  revision_id?: number
  from: string
  to: string
  config?: BacktestConfig
}): Promise<BacktestRun> {
  const res = await apiFetch("/api/backtests", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  })
  return parseJson<BacktestRun>(res)
}

export async function cancelBacktest(id: number): Promise<BacktestRun> {
  const res = await apiFetch(`/api/backtests/${id}/cancel`, { method: "POST" })
  return parseJson<BacktestRun>(res)
}

export async function starBacktest(id: number, starred: boolean): Promise<BacktestRun> {
  const res = await apiFetch(`/api/backtests/${id}/star`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ starred }),
  })
  return parseJson<BacktestRun>(res)
}

export async function deleteBacktest(id: number): Promise<void> {
  const res = await apiFetch(`/api/backtests/${id}`, { method: "DELETE" })
  if (!res.ok) {
    throw new ApiError(res.status, await readError(res))
  }
}
