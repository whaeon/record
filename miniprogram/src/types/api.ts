export type UserRole = "admin" | "user"
export type UserStatus = "active" | "disabled"

export interface Me {
  id: number
  username: string
  name: string
  role: UserRole
  status: UserStatus
}

export interface LoginResponse extends Me {
  token: string
}

export interface VersionCheckResult {
  app: "web" | "miniprogram"
  platform: "web" | "wechat"
  current_version: string
  has_active: boolean
  latest_version: string
  build: number
  min_supported_version: string
  api_compat_version: number
  force_update: boolean
  release_notes: string
  published_at: string
  compatible: boolean
  update_available: boolean
  update_required: boolean
}

export interface MiniMarketSummary {
  date: string
  up: number
  down: number
  flat: number
  suspended: number
  limit_up: number
  limit_down: number
  limit_down_from_pool: boolean
  coverage_complete: boolean
  bars_ratio: number
}

export interface StrategyMetric {
  id: number
  date: string
  strategy_id: number
  strategy_name: string
  total_picks: number
  limit_up_count: number
  failed_limit_count: number
  source?: string
  provenance?: string
  auto_total_picks?: number
  auto_limit_up_count?: number
  auto_failed_limit_count?: number
  corrected_at?: string
  seal_rate: number
  break_rate: number
}

export interface MiniOverview {
  date: string
  market: MiniMarketSummary
  metrics_date: string
  metrics: StrategyMetric[]
}

export interface Strategy {
  id: number
  name: string
  current_detail: string
  is_active: boolean
  sort_order: number
  created_at: string
  updated_at: string
  warnings?: string[]
}

export interface FunnelStep {
  field: string
  op: string
  window?: number
  window2?: number
  offset?: number
  value: unknown
  explain?: string
  count: number
}

export interface ConditionResult {
  field: string
  op: string
  window?: number
  window2?: number
  offset?: number
  value: unknown
  actual: unknown
  pass: boolean
  missing?: boolean
}

export interface PickForward {
  date: string
  close: number
  pct_chg: number
}

export interface SelectionPick {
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

export interface SelectionPickList {
  date: string
  strategy_id: number
  strategy_name: string
  strategy_revision_id: number
  ir_hash: string
  snapshot_at: string
  has_snapshot: boolean
  latest_revision_id: number
  stale: boolean
  total: number
  limit_up: number
  failed_limit: number
  metric_total: number
  metric_source: string
  detail: string
  funnel: FunnelStep[]
  forward_dates?: string[]
  picks: SelectionPick[]
}

export interface SelectionPickDay {
  date: string
  total: number
  limit_up: number
  strategy_revision_id: number
  ir_hash: string
  snapshot_at: string
  stale: boolean
  latest_revision_id: number
}

export interface BacktestConfig {
  version?: number
  rules?: unknown[]
  fill?: Record<string, unknown>
  execution?: Record<string, unknown>
  size?: Record<string, unknown>
  fees?: Record<string, unknown>
  data?: Record<string, unknown>
  intraday_guard?: Record<string, unknown>
  [key: string]: unknown
}

export interface BacktestSummary {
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
  skipped: Record<string, number>
  warnings: string[]
}

export interface BacktestRun {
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
  created_at: string
  started_at: string
  finished_at: string
}

export interface BacktestOrder {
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
  reason: string
  created_at: string
}

export interface BacktestDaily {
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
}

export interface ReviewNote {
  id: number
  date: string
  content: string
  updated_at: string
}
