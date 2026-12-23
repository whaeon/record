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

export interface WechatLoginResponse extends LoginResponse {
  provider: "wechat" | "douyin"
  registered: boolean
}

export interface PlatformProviderConfig {
  available: boolean
  configured: boolean
  dev_login: boolean
}

export interface PlatformAuthConfig {
  wechat: PlatformProviderConfig
  douyin?: PlatformProviderConfig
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

export interface MiniPublicOverview {
  date: string
  market: MiniMarketSummary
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

export interface MarketBucket {
  label: string
  count: number
}

export interface LimitStock {
  code: string
  name: string
  board: string
  pct_chg: number
  consecutive_count: number | null
  industry: string
  reason: string
  limit_type: string
}

export interface SuspendedStock {
  code: string
  name: string
  reason: string
  suspend_start: string
  resume_date: string
}

export interface MarketOverview {
  date: string
  up: number
  down: number
  flat: number
  suspended: number
  limit_up: number
  limit_down: number
  limit_down_from_pool: boolean
  up_buckets: MarketBucket[]
  down_buckets: MarketBucket[]
  suspended_stocks: SuspendedStock[]
  limit_up_stocks: LimitStock[]
  limit_down_stocks: LimitStock[]
  coverage: {
    bars: number
    expected: number
    bars_ratio: number
    limit_pool_rows: number
    limit_pool_ready: boolean
    suspension_rows: number
    bars_fetched_at: string
    pool_fetched_at: string
    complete: boolean
  }
}

export interface StockSearchRow {
  code: string
  name: string
  board: string
  close: number | null
  pct_chg: number | null
  turnover: number | null
  amount: number | null
  free_float_mktcap: number | null
  free_float_turnover: number | null
  is_limit_up: boolean
  is_failed_limit: boolean
  is_suspended: boolean
  industry: string
}

export interface StockSearchResult {
  date: string
  rows: StockSearchRow[]
}

export interface StockSuspension {
  is_suspended: boolean
  suspend_start?: string
  suspend_end?: string
  suspend_duration?: string
  reason?: string
  market?: string
  resume_date?: string
}

export interface StockDetail {
  date: string
  code: string
  name: string
  board: string
  list_date: string
  is_st: boolean
  industry: string
  open: number | null
  high: number | null
  low: number | null
  close: number | null
  pre_close: number | null
  pct_chg: number | null
  volume: number | null
  amount: number | null
  turnover: number | null
  free_float_mktcap: number | null
  free_float_turnover: number | null
  limit_status: string
  consecutive_count: number | null
  suspension: StockSuspension | null
}

export interface StockBar {
  date: string
  open: number
  high: number
  low: number
  close: number
  pre_close: number
  pct_chg: number
  volume: number
  amount: number
  turnover: number | null
}

export interface StockBars {
  code: string
  from: string
  to: string
  bars: StockBar[]
}

export interface LegalSummary {
  key: string
  title: string
  version: string
  effective_date: string
  summary: string
}

export interface LegalSection {
  heading: string
  paragraphs?: string[]
  bullets?: string[]
}

export interface LegalDocument extends LegalSummary {
  sections: LegalSection[]
}


export interface AvailableDate {
  date: string
  bars: number
}

export interface AvailableDatesResponse {
  dates: AvailableDate[]
  earliest: string
  latest: string
  total: number
  reference_rows: number
}


export interface ContactMessage {
  id: number
  user_id: number
  username: string
  name: string
  contact: string
  category: "suggestion" | "bug" | "data" | "other"
  content: string
  status: "new" | "read" | "resolved"
  admin_note: string
  created_at: string
  updated_at: string
}

export interface MembershipLimits {
  strategy_limit: number
  monthly_backtest_limit: number
  backtest_max_days: number
  tracking_history_days: number
}

export interface MembershipPlan {
  code: string
  name: string
  is_paid: boolean
  sort_order: number
  limits: MembershipLimits
}

export interface MembershipStatus {
  active: boolean
  plan_code: string
  plan_name: string
  is_paid: boolean
  started_at: string
  expires_at: string
  expired: boolean
  source: string
}

export interface MembershipQuota {
  used: number
  limit: number
  remaining: number
}

export interface MembershipUsage {
  strategies: MembershipQuota
  backtests_this_month: MembershipQuota
  backtest_month: string
  tracking_history_days: number
  tracking_earliest_date: string
  tracking_unlimited: boolean
}

export interface MembershipPoints {
  balance: number
}

export interface MembershipCheckin {
  checked_in_today: boolean
  current_streak: number
  next_streak: number
  next_reward: number
  last_checkin_date: string
}

export interface MembershipMe {
  membership: MembershipStatus
  limits: MembershipLimits
  usage: MembershipUsage
  points: MembershipPoints
  checkin: MembershipCheckin
}

export interface PointTransaction {
  id: number
  delta: number
  balance_after: number
  type: string
  reason: string
  ref_type?: string
  ref_id?: string
  created_at: string
}

export interface PointsLedger {
  balance: number
  transactions: PointTransaction[]
}

export interface CheckinResult {
  checkin: MembershipCheckin
  reward: number
  balance: number
  already_checked_in: boolean
}

export interface PaymentConfig {
  enabled: boolean
  ios_enabled: boolean
  configured: boolean
  redemption_enabled: boolean
  points_per_yuan: number
}

export interface PaymentProduct {
  code: string
  kind: "membership" | "points"
  name: string
  price_cents: number
  duration_days: number
  points: number
  plan_code: string
  active: boolean
  sort_order: number
}

export interface PaymentParams {
  timeStamp: string
  nonceStr: string
  package: string
  signType: string
  paySign: string
}

export interface PaymentOrder {
  id: number
  order_no: string
  user_id: number
  username: string
  product_code: string
  product_kind: "membership" | "points"
  product_name: string
  price_cents: number
  duration_days: number
  points: number
  plan_code: string
  platform: string
  status: "pending" | "paid" | "delivered" | "closed" | "failed" | "refunding" | "refunded"
  transaction_id: string
  paid_at: string
  delivered_at: string
  closed_at: string
  error: string
  refund_no: string
  refund_id: string
  refund_amount_cents: number
  refund_reason: string
  refund_status: string
  refunded_at: string
  created_at: string
  updated_at: string
}

export interface PaymentOrderResult {
  order: PaymentOrder
  payment: PaymentParams
}

export interface RedeemResult {
  kind: "membership" | "points"
  membership?: MembershipStatus
  points_balance?: number
  batch_no: string
  note: string
}

export interface IndexSummary {
  symbol: string
  name: string
  market: string
  sort_order: number
  price: number
  pre_close: number
  open: number
  high: number
  low: number
  pct_chg: number
  volume: number
  amount: number
  quote_time?: string
  date: string
}

export interface IndexListResponse {
  date: string
  indices: IndexSummary[]
}

export interface PreviewPick {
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
}

export interface ParsedStrategyPreview {
  date: string
  status: string
  message?: string
  total_picks: number
  limit_up_count: number
  failed_limit_count: number
  funnel?: FunnelStep[]
  picks?: PreviewPick[]
}

export interface ParsedStrategy {
  detail: string
  date: string
  parser?: string
  grammar_version?: number
  explanation: string[]
  warnings: string[]
  preview: ParsedStrategyPreview
}

export type IRValueType = "number" | "bool" | "board" | "enum"

export interface IRBoardOption {
  value: string
  label: string
}

export interface IRFieldMeta {
  id: string
  label: string
  value_type: IRValueType
  ops: string[]
  domains: string[]
  known_at: string
  window: boolean
  window2?: boolean
  windows?: number[]
  options?: IRBoardOption[]
  help?: string
  explain?: string
}

export interface IRSchema {
  version: number
  fields: IRFieldMeta[]
  boards: IRBoardOption[]
}

export interface TradeCondition {
  field: string
  op: string
  value: unknown
  window?: number
  window2?: number
}

export interface TradeRule {
  logic: "and" | "or"
  conditions: TradeCondition[]
  at?: "open" | "close"
}

export interface TradeSize {
  type: "pct" | "amount"
  value: number
}

export interface TradeActionRule {
  id: string
  action: "open" | "add" | "reduce" | "clear"
  at?: "open" | "close"
  trigger: TradeRule
  fraction?: number
  size?: TradeSize
}
