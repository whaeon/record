package model

import "github.com/whaeon/record/internal/condition"

// TradeCondition is one condition in the buy/sell rule engine. It shares the
// unified condition node with selection IR; validation enforces trade domains
// and close-only fields so trading fields cannot leak into screening.
type TradeCondition = condition.Condition

// TradeRule is an ordered AND/OR condition group. At is only meaningful for
// exit rules: "open" or "close".
type TradeRule struct {
	Logic      string           `json:"logic"`
	Conditions []TradeCondition `json:"conditions"`
	At         string           `json:"at,omitempty"`
}

// TradeSize is the per-action sizing. Type is pct (share of current equity) or
// amount (fixed yuan).
type TradeSize struct {
	Type  string  `json:"type"`
	Value float64 `json:"value"`
}

// BacktestSize controls capital and tranche sizing. EquityPct is applied to the
// account equity at the moment of each buy/add, not to the initial capital.
type BacktestSize struct {
	InitialCapital float64 `json:"initial_capital"`
	EquityPct      float64 `json:"equity_pct"`
	// DefaultPositionPct overrides EquityPct as the fallback size when a rule
	// does not carry its own size. 0 means "use EquityPct".
	DefaultPositionPct float64 `json:"default_position_pct"`
	MaxPositionPct     float64 `json:"max_position_pct"`
	MaxTotalPct        float64 `json:"max_total_pct"`
	AllowAddOnEntryDay bool    `json:"allow_add_on_entry_day"`
	Lot                int     `json:"lot"`
	MaxTranches        int     `json:"max_tranches"`
	MaxPositions       int     `json:"max_positions"`
	MinHoldingDays     int     `json:"min_holding_days"`
	MaxHoldingDays     int     `json:"max_holding_days"`
}

// BacktestFees uses decimal rates (0.00025 = 0.025%).
type BacktestFees struct {
	CommissionRate float64 `json:"commission_rate"`
	MinCommission  float64 `json:"min_commission"`
	StampRate      float64 `json:"stamp_rate"`
	TransferRate   float64 `json:"transfer_rate"`
	Slippage       float64 `json:"slippage"`
	// ImpactCoef adds extra adverse price movement proportional to the fill's
	// share of the execution moment's volume: slip = slippage + impact_coef * participation.
	ImpactCoef float64 `json:"impact_coef"`
}

// BacktestData controls which trading windows are eligible and how missing
// minute data is handled.
type BacktestData struct {
	CompletenessRatio float64 `json:"completeness_ratio"`
	// MinCoverageRatio is the hard minimum daily-bars coverage ratio for a
	// trading day to participate; 0 disables hard skipping (warning only).
	MinCoverageRatio float64 `json:"min_coverage_ratio"`
	// MinuteFallback is allow|forbid. Forbid skips codes/days with missing
	// minute bars instead of silently approximating with daily bars.
	MinuteFallback   string `json:"minute_fallback"`
	RequireLimitPool bool   `json:"require_limit_pool"`
}

const (
	MinuteFallbackAllow  = "allow"
	MinuteFallbackForbid = "forbid"
)

// BacktestFill carries the execution assumptions that are not prices or
// conditions. Mode is touch (legacy), probability, or queue.
type BacktestFill struct {
	Mode                string  `json:"mode"`
	FillProbability     float64 `json:"fill_probability"`
	QueueMaxAttempts    int     `json:"queue_max_attempts"`
	QueueTimeoutMinutes int     `json:"queue_timeout_minutes"`
	QueueMinTurnoverPct float64 `json:"queue_min_turnover_pct"`
	QueueMaxTurnoverPct float64 `json:"queue_max_turnover_pct"`
}

const (
	FillModeTouch       = "touch"
	FillModeProbability = "probability"
	FillModeQueue       = "queue"
)

// TradeActionRule is one ordered execution rule. Action is one of
// open|add|reduce|clear. At is only meaningful for position rules: "open" or
// "close" pin the evaluation to that price, empty means the intraday price
// solver. Fraction is the share of the sellable position to reduce (reduce
// only).
type TradeActionRule struct {
	ID       string     `json:"id"`
	Action   string     `json:"action"`
	At       string     `json:"at,omitempty"`
	Trigger  TradeRule  `json:"trigger"`
	Fraction float64    `json:"fraction,omitempty"`
	Size     *TradeSize `json:"size,omitempty"`
}

// BacktestConfig is the saved trading script. All percentages and conditions
// are data, so the UI can change them without an engine release.
//
// Version 2 carries the ordered rule list. The version-1 fields (entry/add/
// exit) are kept for reading old runs only; normalizeBacktestConfig migrates
// them into Rules and clears them.
// BacktestExecution selects the fill path: daily bars only, minute bars, or
// auto (minutes when the stock/day has them, daily otherwise).
type BacktestExecution struct {
	Level                     string  `json:"level"`
	SignalMode                string  `json:"signal_mode,omitempty"`
	SignalDelayDays           int     `json:"signal_delay_days,omitempty"`
	MaxVolumeParticipationPct float64 `json:"max_volume_participation_pct"`
	MaxOrderAmount            float64 `json:"max_order_amount"`
	MaxOrderShares            int64   `json:"max_order_shares"`
	PartialFillMode           string  `json:"partial_fill_mode"`
}

const (
	PartialFillAllow  = "allow"
	PartialFillRetry  = "retry"
	PartialFillCancel = "cancel"
)

const (
	AdjustNone = "none"
	AdjustQfq  = "qfq"
	AdjustHfq  = "hfq"
)

const (
	// SignalModeNextDay evaluates strategy conditions from a completed trading
	// day and executes the resulting hit pool no earlier than the next day.
	SignalModeNextDay = "next_day"
	// SignalModeMinuteReplay replays strategy conditions minute by minute with
	// only data visible up to each minute.
	SignalModeMinuteReplay = "minute_replay"
)

// BacktestIntradayGuard controls same-day portfolio risk rules. Currently it
// stops later open/add attempts after a day's board fill breaks once at least
// MinBoardFills board fills (open + add) have occurred; reduce/clear stay free.
// PositionRiskConfig controls shared position sizing and stop/exit risk for
// backtests and live execution. Zero values disable each feature.
type PositionRiskConfig struct {
	RiskPerTradePct       float64 `json:"risk_per_trade_pct"`
	StopLossPct           float64 `json:"stop_loss_pct"`
	TakeProfitPct         float64 `json:"take_profit_pct"`
	TrailingStopPct       float64 `json:"trailing_stop_pct"`
	TrailingActivationPct float64 `json:"trailing_activation_pct"`
	ATRPeriod             int     `json:"atr_period"`
	ATRStopMultiplier     float64 `json:"atr_stop_multiplier"`
	VolatilityTargetPct   float64 `json:"volatility_target_pct"`
	TimeStopDays          int     `json:"time_stop_days"`
	DrawdownStopPct       float64 `json:"drawdown_stop_pct"`
}

func (p PositionRiskConfig) NeedsATR() bool {
	return p.ATRStopMultiplier > 0 || p.VolatilityTargetPct > 0
}

type BacktestIntradayGuard struct {
	FailedBoardStop bool `json:"failed_board_stop"`
	MinBoardFills   int  `json:"min_board_fills"`
}

// WalkForwardConfig describes rolling train/test validation and the
// parameter candidates evaluated only on each training window.
type WalkForwardConfig struct {
	TrainDays  int              `json:"train_days"`
	TestDays   int              `json:"test_days"`
	StepDays   int              `json:"step_days,omitempty"`
	Objective  string           `json:"objective,omitempty"`
	Candidates []BacktestConfig `json:"candidates,omitempty"`
}

type WalkForwardCandidateScore struct {
	Name        string  `json:"name"`
	TrainReturn float64 `json:"train_return"`
	TrainSharpe float64 `json:"train_sharpe"`
	TrainCalmar float64 `json:"train_calmar"`
	Selected    bool    `json:"selected"`
}

type WalkForwardWindow struct {
	Index             int                         `json:"index"`
	TrainFrom         string                      `json:"train_from"`
	TrainTo           string                      `json:"train_to"`
	TestFrom          string                      `json:"test_from"`
	TestTo            string                      `json:"test_to"`
	BestCandidate     string                      `json:"best_candidate"`
	TrainReturn       float64                     `json:"train_return"`
	TrainSharpe       float64                     `json:"train_sharpe"`
	TrainCalmar       float64                     `json:"train_calmar"`
	TestIsOutOfSample bool                        `json:"test_is_out_of_sample"`
	TestReturn        float64                     `json:"test_return"`
	TestMaxDrawdown   float64                     `json:"test_max_drawdown"`
	TestSharpe        float64                     `json:"test_sharpe"`
	TestTradeCount    int                         `json:"test_trade_count"`
	TestWinCount      int                         `json:"test_win_count"`
	TestLossCount     int                         `json:"test_loss_count"`
	TestWinRate       float64                     `json:"test_win_rate"`
	Candidates        []WalkForwardCandidateScore `json:"candidates,omitempty"`
}

type WalkForwardResult struct {
	OutOfSample            bool                `json:"out_of_sample"`
	TrainDays              int                 `json:"train_days"`
	TestDays               int                 `json:"test_days"`
	StepDays               int                 `json:"step_days"`
	Objective              string              `json:"objective"`
	Windows                []WalkForwardWindow `json:"windows"`
	OOSCompoundedReturn    float64             `json:"oos_compounded_return"`
	OOSAverageWindowReturn float64             `json:"oos_average_window_return"`
	OOSMaxDrawdown         float64             `json:"oos_max_drawdown"`
	OOSSharpeRatio         float64             `json:"oos_sharpe_ratio"`
	OOSPositiveWindows     int                 `json:"oos_positive_windows"`
	OOSWindowCount         int                 `json:"oos_window_count"`
	OOSPositiveRate        float64             `json:"oos_positive_rate"`
	OOSReturnStdDev        float64             `json:"oos_return_std_dev"`
	OOSWorstWindowReturn   float64             `json:"oos_worst_window_return"`
	OOSBestWindowReturn    float64             `json:"oos_best_window_return"`
	Unstable               bool                `json:"unstable"`
	StabilityNote          string              `json:"stability_note,omitempty"`
}

type BacktestConfig struct {
	Version       int                   `json:"version"`
	Execution     BacktestExecution     `json:"execution"`
	Rules         []TradeActionRule     `json:"rules"`
	Fill          BacktestFill          `json:"fill"`
	Size          BacktestSize          `json:"size"`
	Fees          BacktestFees          `json:"fees"`
	Data          BacktestData          `json:"data"`
	Adjust        string                `json:"adjust,omitempty"`
	Benchmark     string                `json:"benchmark,omitempty"`
	RiskConfig    LiveRiskConfig        `json:"risk_config,omitempty"`
	PositionRisk  PositionRiskConfig    `json:"position_risk,omitempty"`
	IntradayGuard BacktestIntradayGuard `json:"intraday_guard,omitempty"`
	WalkForward   *WalkForwardConfig    `json:"walk_forward,omitempty"`
	Entry         TradeRule             `json:"entry,omitempty"`
	Add           TradeRule             `json:"add,omitempty"`
	Exit          []TradeRule           `json:"exit,omitempty"`
}

// PeriodReturn is one calendar-period compounded return (fraction, 1 = 100%).
type PeriodReturn struct {
	Period string  `json:"period"`
	Return float64 `json:"return"`
}

// BacktestSummary is the run-level result. Per-order and per-day detail lives
// in backtest_orders / backtest_daily.
type BacktestSummary struct {
	InitialCapital     float64        `json:"initial_capital"`
	FinalEquity        float64        `json:"final_equity"`
	TotalReturn        float64        `json:"total_return"`
	AnnualizedReturn   float64        `json:"annualized_return"`
	MaxDrawdown        float64        `json:"max_drawdown"`
	TradeCount         int            `json:"trade_count"`
	WinCount           int            `json:"win_count"`
	LossCount          int            `json:"loss_count"`
	WinRate            float64        `json:"win_rate"`
	AvgReturn          float64        `json:"avg_return"`
	MedianReturn       float64        `json:"median_return"`
	ProfitFactor       float64        `json:"profit_factor"`
	AvgHoldingDays     float64        `json:"avg_holding_days"`
	SignalCount        int            `json:"signal_count"`
	BuyCount           int            `json:"buy_count"`
	AddCount           int            `json:"add_count"`
	SellCount          int            `json:"sell_count"`
	SealContinue1      int            `json:"seal_continue_1"`
	SealContinue1Total int            `json:"seal_continue_1_total"`
	SealContinue2      int            `json:"seal_continue_2"`
	SealContinue2Total int            `json:"seal_continue_2_total"`
	Skipped            map[string]int `json:"skipped"`
	Warnings           []string       `json:"warnings"`
	// Data completeness summary (T-143).
	ParticipatingDays         int            `json:"participating_days"`
	SkippedDays               int            `json:"skipped_days"`
	LowCoverageDays           int            `json:"low_coverage_days"`
	MinuteMissingFallbackDays int            `json:"minute_missing_fallback_days"`
	MinuteMissingSkippedDays  int            `json:"minute_missing_skipped_days"`
	DataSkippedReasons        map[string]int `json:"data_skipped_reasons,omitempty"`
	RiskExitReasons           map[string]int `json:"risk_exit_reasons,omitempty"`
	// Capacity / cost audit (T-144).
	UnfilledShares int64   `json:"unfilled_shares"`
	UnfilledOrders int     `json:"unfilled_orders"`
	SlippageCost   float64 `json:"slippage_cost"`
	TotalFee       float64 `json:"total_fee"`
	FeeDragPct     float64 `json:"fee_drag_pct"`
	// Benchmark and performance metrics (T-148).
	BenchmarkName       string             `json:"benchmark_name,omitempty"`
	BenchmarkReturn     float64            `json:"benchmark_return,omitempty"`
	BenchmarkAnnualized float64            `json:"benchmark_annualized_return,omitempty"`
	ExcessReturn        float64            `json:"excess_return,omitempty"`
	AnnualizedExcess    float64            `json:"annualized_excess_return,omitempty"`
	Alpha               float64            `json:"alpha,omitempty"`
	Beta                float64            `json:"beta,omitempty"`
	SharpeRatio         float64            `json:"sharpe_ratio,omitempty"`
	SortinoRatio        float64            `json:"sortino_ratio,omitempty"`
	CalmarRatio         float64            `json:"calmar_ratio,omitempty"`
	MaxDrawdownDays     int                `json:"max_drawdown_days,omitempty"`
	MonthlyReturns      []PeriodReturn     `json:"monthly_returns,omitempty"`
	YearlyReturns       []PeriodReturn     `json:"yearly_returns,omitempty"`
	TurnoverRate        float64            `json:"turnover_rate,omitempty"`
	CashUtilizationPct  float64            `json:"cash_utilization_pct,omitempty"`
	SampleSufficient    bool               `json:"sample_sufficient,omitempty"`
	SampleNote          string             `json:"sample_note,omitempty"`
	AvgReturnCi95Low    float64            `json:"avg_return_ci95_low,omitempty"`
	AvgReturnCi95High   float64            `json:"avg_return_ci95_high,omitempty"`
	WalkForward         *WalkForwardResult `json:"walk_forward,omitempty"`
}

// BacktestRun is one saved backtest execution.
type BacktestRun struct {
	ID            int64           `json:"id"`
	StrategyID    int64           `json:"strategy_id"`
	StrategyName  string          `json:"strategy_name"`
	RevisionID    int64           `json:"revision_id"`
	From          string          `json:"from"`
	To            string          `json:"to"`
	Status        string          `json:"status"` // pending/running/success/failed/cancelled
	Config        BacktestConfig  `json:"config"`
	IR            StrategyIR      `json:"ir"`
	Summary       BacktestSummary `json:"summary"`
	DataVersions  map[string]any  `json:"data_versions"`
	ProgressDone  int             `json:"progress_done"`
	ProgressTotal int             `json:"progress_total"`
	CurrentStep   string          `json:"current_step"`
	Error         string          `json:"error"`
	Starred       bool            `json:"starred"`
	ParentRunID   int64           `json:"parent_run_id,omitempty"`
	VariantKind   string          `json:"variant_kind,omitempty"`
	CreatedAt     string          `json:"created_at"`
	StartedAt     string          `json:"started_at"`
	FinishedAt    string          `json:"finished_at"`
}

// BacktestOrder is one simulated buy/add/sell fill (or a skipped fill reason
// when Side="skip").
type BacktestOrder struct {
	ID                int64    `json:"id"`
	RunID             int64    `json:"run_id"`
	Date              string   `json:"date"`
	Code              string   `json:"code"`
	Name              string   `json:"name"`
	Side              string   `json:"side"` // buy/add/sell/skip
	Tranche           int      `json:"tranche"`
	Price             float64  `json:"price"`
	Shares            int64    `json:"shares"`
	Amount            float64  `json:"amount"`
	Fee               float64  `json:"fee"`
	PnL               float64  `json:"pnl"`
	PnLRate           *float64 `json:"pnl_rate,omitempty"`
	Minute            string   `json:"minute,omitempty"`
	FreeFloatTurnover *float64 `json:"free_float_turnover,omitempty"`
	PlannedShares     int64    `json:"planned_shares,omitempty"`
	UnfilledShares    int64    `json:"unfilled_shares,omitempty"`
	UnfilledReason    string   `json:"unfilled_reason,omitempty"`
	SlippageCost      float64  `json:"slippage_cost,omitempty"`
	Reason            string   `json:"reason"`
	CreatedAt         string   `json:"created_at"`
}

// BacktestDaily is the marked-to-market daily state.
type BacktestDaily struct {
	RunID           int64          `json:"run_id"`
	Date            string         `json:"date"`
	Equity          float64        `json:"equity"`
	Cash            float64        `json:"cash"`
	MarketValue     float64        `json:"market_value"`
	Positions       int            `json:"positions"`
	Signals         int            `json:"signals"`
	Buys            int            `json:"buys"`
	Adds            int            `json:"adds"`
	Sells           int            `json:"sells"`
	Drawdown        float64        `json:"drawdown"`
	Skips           map[string]int `json:"skips"`
	BenchmarkEquity float64        `json:"benchmark_equity,omitempty"`
	BenchmarkReturn float64        `json:"benchmark_return,omitempty"`
	ExcessReturn    float64        `json:"excess_return,omitempty"`
}
