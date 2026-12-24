package model

// DatasetCoverage is the read-side coverage summary for one dataset. It is
// derived from datasource.dataset_days plus the trading calendar, so the UI
// never has to guess gaps from fetch_runs.
type DatasetCoverage struct {
	Dataset            string   `json:"dataset"`
	Snapshot           bool     `json:"snapshot"`
	Status             string   `json:"status"` // ok / missing / failed / no_data
	LatestDate         string   `json:"latest_date"`
	EarliestDate       string   `json:"earliest_date"`
	Days               int      `json:"days"`
	NoDataDays         int      `json:"no_data_days"`
	RecentMissing      []string `json:"recent_missing"`
	LastSuccessAt      string   `json:"last_success_at"`
	LastAttemptAt      string   `json:"last_attempt_at"`
	LastErrorCode      string   `json:"last_error_code"`
	LastErrorDate      string   `json:"last_error_date"`     // 未确认失败中最近一天的日期
	UnresolvedFailed   int      `json:"unresolved_failed"`   // 未确认失败日数（含过期）
	AcknowledgedFailed int      `json:"acknowledged_failed"` // 已人工确认的失败日数
	ExpiredFailed      int      `json:"expired_failed"`      // 其中超过窗口、不再计入需关注的
	SnapshotDate       string   `json:"snapshot_date"`       // 快照数据集：最近一次快照日期
	SnapshotRows       int      `json:"snapshot_rows"`       // 快照数据集：当次活跃票数
	SnapshotAdded      int      `json:"snapshot_added"`      // 当次新进票数
	SnapshotRetired    int      `json:"snapshot_retired"`    // 当次退市/移出票数
}

// UniverseChange is one security entering or leaving the snapshot universe.
type UniverseChange struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// SnapshotChanges lists the additions and retirements of one snapshot date.
type SnapshotChanges struct {
	Dataset string           `json:"dataset"`
	Date    string           `json:"date"`
	Added   []UniverseChange `json:"added"`
	Retired []UniverseChange `json:"retired"`
}

// DatasetFailure is one failed day in the coverage ledger. Acknowledged failures
// stay visible for auditing but no longer drive coverage status.
type DatasetFailure struct {
	Date           string `json:"date"`
	ErrorCode      string `json:"error_code"`
	LastAttemptAt  string `json:"last_attempt_at"`
	AcknowledgedAt string `json:"acknowledged_at"`
	AckNote        string `json:"ack_note"`
	Expired        bool   `json:"expired"`
}

// DatasetFailures lists a dataset's failed days, split by acknowledgement.
type DatasetFailures struct {
	Dataset      string           `json:"dataset"`
	Cutoff       string           `json:"cutoff"` // 早于该日期的未确认失败视为历史
	Unresolved   []DatasetFailure `json:"unresolved"`
	Acknowledged []DatasetFailure `json:"acknowledged"`
}

// StockBar is one daily candle for a single code, as returned to the K-line
// view. It mirrors datasource.daily_bars without any derived fields.
type StockBar struct {
	Date     string   `json:"date"`
	Open     float64  `json:"open"`
	High     float64  `json:"high"`
	Low      float64  `json:"low"`
	Close    float64  `json:"close"`
	PreClose float64  `json:"pre_close"`
	PctChg   float64  `json:"pct_chg"`
	Volume   float64  `json:"volume"`
	Amount   float64  `json:"amount"`
	Turnover *float64 `json:"turnover"`
}

// StrategyParams is the structured, executable form of a strategy's screening
// conditions. Nil numeric fields mean "no bound" (filter disabled). It is stored
// as JSON on the strategy and snapshotted per revision alongside detail.
type StrategyParams struct {
	AmplitudeMin       *float64 `json:"amplitude_min"`         // 振幅下限（%）
	AmplitudeMax       *float64 `json:"amplitude_max"`         // 振幅上限（%）
	ExcludeST          bool     `json:"exclude_st"`            // 非 ST
	ExcludeNew         bool     `json:"exclude_new"`           // 非次新
	MainBoardOnly      bool     `json:"main_board_only"`       // 仅主板
	HighOverPreClose   *float64 `json:"high_over_preclose"`    // 最高 > 昨收 × ratio（如 1.05）
	OpenNotLimit       bool     `json:"open_not_limit"`        // 开盘 ≠ 涨停
	FreeFloatMktcapMin *float64 `json:"free_float_mktcap_min"` // 自由流通市值下限（亿元）
	FreeFloatMktcapMax *float64 `json:"free_float_mktcap_max"` // 自由流通市值上限（亿元）
	MaxConsecutive     *int     `json:"max_consecutive"`       // 连板 < N
	MinPct             *float64 `json:"min_pct"`               // 涨幅 > %（当日）
	MaxPrice           *float64 `json:"max_price"`             // 股价上限
}

// DefaultStrategyParams returns the defaults mapped from the ten screening
// conditions. Optional range bounds stay nil (disabled).
func DefaultStrategyParams() StrategyParams {
	ratio := 1.05
	consecutive := 3
	minPct := 5.0
	return StrategyParams{
		ExcludeST:        true,
		ExcludeNew:       true,
		MainBoardOnly:    true,
		HighOverPreClose: &ratio,
		OpenNotLimit:     true,
		MaxConsecutive:   &consecutive,
		MinPct:           &minPct,
	}
}

type Strategy struct {
	ID            int64          `json:"id"`
	Name          string         `json:"name"`
	CurrentDetail string         `json:"current_detail"`
	Params        StrategyParams `json:"params"`
	IR            StrategyIR     `json:"ir"`
	IsActive      bool           `json:"is_active"`
	SortOrder     int            `json:"sort_order"`
	CreatedAt     string         `json:"created_at"`
	UpdatedAt     string         `json:"updated_at"`
	// Warnings is transient: unrecognized prose fragments returned after a
	// save parsed by the parser service (never persisted on the strategy row).
	Warnings []string `json:"warnings,omitempty"`
}

type StrategyRevision struct {
	ID         int64          `json:"id"`
	StrategyID int64          `json:"strategy_id"`
	Detail     string         `json:"detail"`
	Params     StrategyParams `json:"params"`
	IR         StrategyIR     `json:"ir"`
	Note       string         `json:"note"`
	ChangedAt  string         `json:"changed_at"`
}

// SelectionPick is one stock in a strategy's daily snapshot. The values are
// frozen at screening time so historical views never drift with later data.
// PickForward is a pick's quote on one later trading day. Only that day's own
// change is reported (no cumulative or adjacent-day arithmetic).
type PickForward struct {
	Date   string  `json:"date"`
	Close  float64 `json:"close"`
	PctChg float64 `json:"pct_chg"`
}

type SelectionPick struct {
	Date               string            `json:"date"`
	StrategyID         int64             `json:"strategy_id"`
	Code               string            `json:"code"`
	Name               string            `json:"name"`
	Board              string            `json:"board"`
	Close              float64           `json:"close"`
	PctChg             float64           `json:"pct_chg"`
	Amplitude          float64           `json:"amplitude"`
	FreeFloatMktcap    float64           `json:"free_float_mktcap"`
	ConsecutiveCount   int               `json:"consecutive_count"`
	IsLimitUp          bool              `json:"is_limit_up"`
	IsFailedLimit      bool              `json:"is_failed_limit"`
	StrategyRevisionID int64             `json:"strategy_revision_id"`
	CreatedAt          string            `json:"created_at"`
	Evidence           []ConditionResult `json:"evidence"`
	Forward            []PickForward     `json:"forward,omitempty"`
}

// SelectionPickList is one strategy/date's snapshot of screened stocks.
type SelectionPickList struct {
	Date               string          `json:"date"`
	StrategyID         int64           `json:"strategy_id"`
	StrategyName       string          `json:"strategy_name"`
	StrategyRevisionID int64           `json:"strategy_revision_id"`
	IRHash             string          `json:"ir_hash"`
	SnapshotAt         string          `json:"snapshot_at"`
	HasSnapshot        bool            `json:"has_snapshot"`
	LatestRevisionID   int64           `json:"latest_revision_id"`
	Stale              bool            `json:"stale"`
	Total              int             `json:"total"`
	LimitUp            int             `json:"limit_up"`
	FailedLimit        int             `json:"failed_limit"`
	MetricTotal        int             `json:"metric_total"`  // 同日指标里的命中数（可能来自手动覆盖）
	MetricSource       string          `json:"metric_source"` // auto / manual / ""
	MetricLimitUp      int             `json:"metric_limit_up"`
	MetricFailedLimit  int             `json:"metric_failed_limit"`
	Funnel             []FunnelStep    `json:"funnel"` // 条件漏斗计数
	Detail             string          `json:"detail"` // 快照时点的策略说明（来自修订）
	Params             StrategyParams  `json:"params"` // 旧版结构化参数（兼容）
	IR                 StrategyIR      `json:"ir"`     // 快照时点的执行条件树
	ForwardDates       []string        `json:"forward_dates,omitempty"`
	Picks              []SelectionPick `json:"picks"`
}

// SelectionPickDay summarizes how many stocks a strategy picked on one day.
type SelectionPickDay struct {
	Date               string `json:"date"`
	Total              int    `json:"total"`
	LimitUp            int    `json:"limit_up"`
	StrategyRevisionID int64  `json:"strategy_revision_id"`
	IRHash             string `json:"ir_hash"`
	SnapshotAt         string `json:"snapshot_at"`
	Stale              bool   `json:"stale"`
	LatestRevisionID   int64  `json:"latest_revision_id"`
}

// AutoBackfillStatus describes the automatic historical backfill planner.
type AutoBackfillStatus struct {
	Enabled          bool     `json:"enabled"`
	Paused           bool     `json:"paused"`
	Window           string   `json:"window"`
	WindowActive     bool     `json:"window_active"`
	UnitsToday       int      `json:"units_today"`
	MaxUnits         int      `json:"max_units"`
	LookbackDays     int      `json:"lookback_days"`
	RangeDays        int      `json:"range_days"`
	MaxAttempts      int      `json:"max_attempts"`
	Datasets         []string `json:"datasets"`
	ExcludedDatasets []string `json:"excluded_datasets,omitempty"`
	UnknownOverride  []string `json:"unknown_override,omitempty"`
	ExplicitOverride []string `json:"explicit_override,omitempty"`
	ActiveJobID      int64    `json:"active_job_id"`
	ActiveDataset    string   `json:"active_dataset"`
	ActiveStatus     string   `json:"active_status"`
	ActiveUnit       string   `json:"active_unit"`
	ActiveDone       int      `json:"active_done"`
	ActiveTotal      int      `json:"active_total"`
	LastPlan         string   `json:"last_plan"`
	LastRunAt        string   `json:"last_run_at"`
	NextRunAt        string   `json:"next_run_at"`
}

type StrategyMetric struct {
	ID               int64  `json:"id"`
	Date             string `json:"date"`
	StrategyID       int64  `json:"strategy_id"`
	StrategyName     string `json:"strategy_name"`
	TotalPicks       int    `json:"total_picks"`
	LimitUpCount     int    `json:"limit_up_count"`
	FailedLimitCount int    `json:"failed_limit_count"`
	Source           string `json:"source"`
	Provenance       string `json:"provenance,omitempty"`
	// Correction audit: when an auto row is manually corrected these hold the
	// pre-correction auto values and the correction time. Nil/empty otherwise.
	AutoTotalPicks       *int    `json:"auto_total_picks,omitempty"`
	AutoLimitUpCount     *int    `json:"auto_limit_up_count,omitempty"`
	AutoFailedLimitCount *int    `json:"auto_failed_limit_count,omitempty"`
	CorrectedAt          string  `json:"corrected_at,omitempty"`
	SealRate             float64 `json:"seal_rate"`
	BreakRate            float64 `json:"break_rate"`
}

// MASnapshot carries the prior-close bases needed to evaluate moving-average
// conditions dynamically against the current price. An entry's presence in
// SelectionBar.MAWindows means BaseSum is complete (last N-1 closes); HasPrev
// reports whether the full N-day previous-close MA is available for cross checks.
type MASnapshot struct {
	BaseSum float64
	PrevMA  float64
	HasPrev bool
}

// LimitEventSnapshot is the windowed limit-pool fact set for one stock over N
// trading days. Complete reports whether every trading day in the window had a
// successful limit_pool collection; when false and no event matched, the
// condition is missing rather than false.
type LimitEventSnapshot struct {
	Complete            bool
	HadConsecutiveBoard bool
	HadLimitUp          bool
	HadLimitDown        bool
}

// SelectionBar is one code's joined market row for a date, assembled from the
// read-only datasource datasets. Pointers are nil when the source row is
// absent (e.g. no free-float snapshot or not in the limit pool).
type SelectionBar struct {
	Code              string
	Name              string
	Board             string
	ListDate          string
	IsST              bool
	Open              float64
	High              float64
	Low               float64
	Close             float64
	PreClose          float64
	PctChg            float64
	Volume            float64
	Amount            float64
	Turnover          *float64
	FreeFloatMktcap   *float64
	FreeFloatShares   int64
	FreeFloatTurnover *float64
	TotalMktcap       *float64
	ConsecutiveCount  *int
	IsLimitUp         bool
	IsFailedLimit     bool
	// IR-derived fields (T-82).
	OpenPct              float64
	HighRatio            float64
	ListDays             int
	PrevLimitUp          bool
	PrevLimitDown        bool
	PrevConsecutiveCount *int
	OpenLimit            bool
	// WindowRange maps lookback (trading days) -> (max high - min low)/min low *100.
	WindowRange map[int]float64
	// WindowAmplitude maps lookback -> (max high - min low)/pre-window close *100.
	WindowAmplitude map[int]float64
	// ATR is the prior-session average true range (absolute price), attached
	// when position risk sizing/ATR stops are enabled.
	ATR float64
	// MAWindows maps moving-average period -> prior-close sums for dynamic MA checks.
	MAWindows map[int]MASnapshot
	// LimitEvents maps window length -> limit-up / consecutive-board / limit-down
	// facts over the recent window ending on the screening date (includes today).
	LimitEvents map[int]LimitEventSnapshot
	// PrevLimitEvents maps window length -> the same facts over the previous N
	// trading days ending the day before the screening date (excludes today).
	PrevLimitEvents map[int]LimitEventSnapshot
}

// MinuteBar is one intraday minute used by minute-level backtest execution.
type MinuteBar struct {
	TS     string
	Open   float64
	High   float64
	Low    float64
	Close  float64
	Volume float64
	Amount *float64
}

// ConditionResult records how one IR condition evaluated for one stock at
// screening time. Actual is nil when the required input was unavailable.
type ConditionResult struct {
	Field   string `json:"field"`
	Op      string `json:"op"`
	Window  int    `json:"window,omitempty"`
	Window2 int    `json:"window2,omitempty"`
	Offset  int    `json:"offset,omitempty"`
	Value   any    `json:"value"`
	Actual  any    `json:"actual"`
	Pass    bool   `json:"pass"`
	Missing bool   `json:"missing,omitempty"`
}

// FunnelStep is one condition's cumulative match count (stocks passing this
// condition and every previous one), for the "非ST 4078只" summary.
type FunnelStep struct {
	Field   string `json:"field"`
	Op      string `json:"op"`
	Window  int    `json:"window,omitempty"`
	Window2 int    `json:"window2,omitempty"`
	Offset  int    `json:"offset,omitempty"`
	Value   any    `json:"value"`
	Explain string `json:"explain,omitempty"`
	Count   int    `json:"count"`
}

// Pick is a code that passed all screening conditions.
type Pick struct {
	Code             string            `json:"code"`
	Name             string            `json:"name"`
	Board            string            `json:"board"`
	Close            float64           `json:"close"`
	PctChg           float64           `json:"pct_chg"`
	Amplitude        float64           `json:"amplitude"`
	FreeFloatMktcap  float64           `json:"free_float_mktcap"`
	ConsecutiveCount int               `json:"consecutive_count"`
	IsLimitUp        bool              `json:"is_limit_up"`
	IsFailedLimit    bool              `json:"is_failed_limit"`
	Evidence         []ConditionResult `json:"evidence,omitempty"`
}

// DatasetVersion records the source dataset provenance for a computed metric.
type DatasetVersion struct {
	Name          string `json:"name"`
	SchemaVersion int    `json:"schema_version"`
	FetchedAt     string `json:"fetched_at"`
	Rows          int    `json:"rows"`
}

// SelectionResult is the outcome of screening one strategy for one date.
type SelectionResult struct {
	Date             string           `json:"date"`
	StrategyID       int64            `json:"strategy_id"`
	StrategyName     string           `json:"strategy_name"`
	Status           string           `json:"status"` // computed / written / kept_manual / no_data / no_strategy
	TotalPicks       int              `json:"total_picks"`
	LimitUpCount     int              `json:"limit_up_count"`
	FailedLimitCount int              `json:"failed_limit_count"`
	Message          string           `json:"message,omitempty"`
	Funnel           []FunnelStep     `json:"funnel,omitempty"`
	Picks            []Pick           `json:"picks,omitempty"`
	Datasets         []DatasetVersion `json:"datasets,omitempty"`
}

type ReviewNote struct {
	ID        int64  `json:"id"`
	Date      string `json:"date"`
	Content   string `json:"content"`
	UpdatedAt string `json:"updated_at"`
}

// FetchRun is one datasource collection run record (read-only mirror of
// datasource.fetch_runs). Attempts is the raw JSON fallback chain.
// ScheduleStep is one stage of a scheduled job (a dataset collection or the
// selection computation). Status is success / failed / skipped.
type ScheduleStep struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
	Rows   int    `json:"rows,omitempty"`
	RunID  int64  `json:"run_id,omitempty"`
	Error  string `json:"error,omitempty"`
}

// ScheduleRun is one scheduled/manual execution record. Trigger is auto /
// manual / retry; Status is running / success / failed / skipped.
type ScheduleRun struct {
	ID         int64          `json:"id"`
	Date       string         `json:"date"`
	Trigger    string         `json:"trigger"`
	Status     string         `json:"status"`
	StartedAt  string         `json:"started_at"`
	FinishedAt string         `json:"finished_at"`
	Steps      []ScheduleStep `json:"steps"`
	Error      string         `json:"error"`
	RetryOf    *int64         `json:"retry_of,omitempty"`
	Round      int            `json:"round,omitempty"`
}

// ScheduleSession tracks one trading day's post-close collection as a single
// session spanning multiple retry rounds. Status is pending / running / success
// / needs_attention. CompleteDatasets holds the datasets already collected for
// the day; IncompleteDatasets is the complement. NextRetryAt is when the next
// round may fire (empty once finished).
type ScheduleSession struct {
	Date               string   `json:"date"`
	Status             string   `json:"status"`
	Round              int      `json:"round"`
	Datasets           []string `json:"datasets"`
	CompleteDatasets   []string `json:"complete_datasets"`
	IncompleteDatasets []string `json:"incomplete_datasets"`
	SelectionDone      bool     `json:"selection_done"`
	NextRetryAt        string   `json:"next_retry_at"`
	StartedAt          string   `json:"started_at"`
	UpdatedAt          string   `json:"updated_at"`
	FinishedAt         string   `json:"finished_at"`
}

// BackfillJob is one persistent background backfill job. Units are the trading
// days in [From, To] for day jobs, or code batches for daily_bars range jobs;
// DoneUnits counts attempted units, FailedUnits the failed subset, and
// RowsWritten is the cumulative upserted row count. Status is pending / running
// / success / partial / failed / cancelled.
type BackfillJob struct {
	ID             int64          `json:"id"`
	Dataset        string         `json:"dataset"`
	Status         string         `json:"status"`
	From           string         `json:"from"`
	To             string         `json:"to"`
	Params         map[string]any `json:"params"`
	TotalUnits     int            `json:"total_units"`
	DoneUnits      int            `json:"done_units"`
	FailedUnits    int            `json:"failed_units"`
	RowsWritten    int64          `json:"rows_written"`
	CurrentUnit    string         `json:"current_unit"`
	FailedUnitKeys []string       `json:"failed_unit_keys"`
	Error          string         `json:"error"`
	CreatedAt      string         `json:"created_at"`
	StartedAt      string         `json:"started_at"`
	FinishedAt     string         `json:"finished_at"`
	UpdatedAt      string         `json:"updated_at"`
}

// ScreeningJob is a strategy-screening pass over a trading-day range. It runs
// one day at a time so a long history can be filled incrementally and resumed.
type ScreeningJob struct {
	ID            int64    `json:"id"`
	Trigger       string   `json:"trigger"`
	Status        string   `json:"status"`
	From          string   `json:"from"`
	To            string   `json:"to"`
	StrategyIDs   []int64  `json:"strategy_ids"`
	TotalDays     int      `json:"total_days"`
	DoneDays      int      `json:"done_days"`
	SkippedDays   int      `json:"skipped_days"`
	FailedDays    int      `json:"failed_days"`
	CurrentDate   string   `json:"current_date"`
	SkippedDetail []string `json:"skipped_detail"`
	Error         string   `json:"error"`
	CreatedAt     string   `json:"created_at"`
	StartedAt     string   `json:"started_at"`
	FinishedAt    string   `json:"finished_at"`
	UpdatedAt     string   `json:"updated_at"`
}

type FetchRun struct {
	ID          int64  `json:"id"`
	Dataset     string `json:"dataset"`
	Params      string `json:"params"`
	Source      string `json:"source"`
	StartedAt   string `json:"started_at"`
	FinishedAt  string `json:"finished_at"`
	Status      string `json:"status"`
	RowsFetched int    `json:"rows_fetched"`
	ErrorCode   string `json:"error_code"`
	ErrorDetail string `json:"error_detail"`
	Attempts    string `json:"attempts"`
	RawPayload  string `json:"raw_payload"`
}

// StockSearchRow is one row of the individual-stock search result. It is driven
// by the securities universe (so suspended stocks without a bar still appear)
// left-joined with the date's daily bar, free_float, limit_pool and suspension.
// Price fields are pointers because a suspended stock has no bar that day.
type StockSearchRow struct {
	Code              string   `json:"code"`
	Name              string   `json:"name"`
	Board             string   `json:"board"`
	Close             *float64 `json:"close"`
	PctChg            *float64 `json:"pct_chg"`
	Turnover          *float64 `json:"turnover"`
	Amount            *float64 `json:"amount"`
	FreeFloatMktcap   *float64 `json:"free_float_mktcap"`
	FreeFloatTurnover *float64 `json:"free_float_turnover"`
	IsLimitUp         bool     `json:"is_limit_up"`
	IsFailedLimit     bool     `json:"is_failed_limit"`
	IsSuspended       bool     `json:"is_suspended"`
	Industry          string   `json:"industry"`
}

// StockSearchResult is the search response envelope.
type StockSearchResult struct {
	Date string           `json:"date"`
	Rows []StockSearchRow `json:"rows"`
}

// StockSuspension is the suspension snapshot for one stock on a date.
type StockSuspension struct {
	IsSuspended     bool   `json:"is_suspended"`
	SuspendStart    string `json:"suspend_start,omitempty"`
	SuspendEnd      string `json:"suspend_end,omitempty"`
	SuspendDuration string `json:"suspend_duration,omitempty"`
	Reason          string `json:"reason,omitempty"`
	Market          string `json:"market,omitempty"`
	ResumeDate      string `json:"resume_date,omitempty"`
}

// MarketBucket is one distribution bucket of the market breadth view. Label is
// the display range ("0-3", "3-5", ..., ">10", "平"); Count is the number of
// stocks in that bucket.
type MarketBucket struct {
	Label string `json:"label"`
	Count int    `json:"count"`
}

// SuspendedStock is one entry of the day's suspension list shown under the
// market breadth summary.
type SuspendedStock struct {
	Code         string `json:"code"`
	Name         string `json:"name"`
	Reason       string `json:"reason"`
	SuspendStart string `json:"suspend_start"`
	ResumeDate   string `json:"resume_date"`
}

// LimitStock is one stock in a day's limit-up or limit-down list. Price move
// and board let the UI show the list without a second request; the streak is
// only known when the limit pool supplied the row.
type LimitStock struct {
	Code             string  `json:"code"`
	Name             string  `json:"name"`
	Board            string  `json:"board"`
	PctChg           float64 `json:"pct_chg"`
	ConsecutiveCount *int    `json:"consecutive_count"`
	Industry         string  `json:"industry"`
	// Reason is the upstream limit-up/down reason (同花顺), empty when the day
	// has no reason data or the upstream has none for this code.
	Reason    string `json:"reason"`
	LimitType string `json:"limit_type"`
}

// MarketCoverage reports how complete the day's inputs are. The overview is
// computed from whatever bars have been collected, so an incomplete day can
// show fewer limit-ups than the pool actually contains.
type MarketCoverage struct {
	Bars           int     `json:"bars"`
	Expected       int     `json:"expected"`
	BarsRatio      float64 `json:"bars_ratio"`
	LimitPoolRows  int     `json:"limit_pool_rows"`
	LimitPoolReady bool    `json:"limit_pool_ready"`
	SuspensionRows int     `json:"suspension_rows"`
	BarsFetchedAt  string  `json:"bars_fetched_at"`
	PoolFetchedAt  string  `json:"pool_fetched_at"`
	Complete       bool    `json:"complete"`
}

// MarketOverview is the day's market breadth snapshot: up/down/flat counts,
// limit-up/limit-down counts, the pct_chg distribution buckets (left-closed
// right-open, >10 includes limit-ups) and the suspended-stock list. Flat
// includes suspended stocks (no bar that day).
type MarketOverview struct {
	Date              string           `json:"date"`
	Up                int              `json:"up"`
	Down              int              `json:"down"`
	Flat              int              `json:"flat"`
	Suspended         int              `json:"suspended"`
	LimitUp           int              `json:"limit_up"`
	LimitDown         int              `json:"limit_down"`
	LimitDownFromPool bool             `json:"limit_down_from_pool"`
	UpBuckets         []MarketBucket   `json:"up_buckets"`
	DownBuckets       []MarketBucket   `json:"down_buckets"`
	SuspendedStocks   []SuspendedStock `json:"suspended_stocks"`
	LimitUpStocks     []LimitStock     `json:"limit_up_stocks"`
	LimitDownStocks   []LimitStock     `json:"limit_down_stocks"`
	Coverage          MarketCoverage   `json:"coverage"`
}

// StockDetail is the individual-stock detail card payload. Price fields are
// pointers so a suspended stock (no bar) still returns a card.
type StockDetail struct {
	Date              string           `json:"date"`
	Code              string           `json:"code"`
	Name              string           `json:"name"`
	Board             string           `json:"board"`
	ListDate          string           `json:"list_date"`
	IsST              bool             `json:"is_st"`
	Industry          string           `json:"industry"`
	Open              *float64         `json:"open"`
	High              *float64         `json:"high"`
	Low               *float64         `json:"low"`
	Close             *float64         `json:"close"`
	PreClose          *float64         `json:"pre_close"`
	PctChg            *float64         `json:"pct_chg"`
	Volume            *float64         `json:"volume"`
	Amount            *float64         `json:"amount"`
	Turnover          *float64         `json:"turnover"`
	FreeFloatMktcap   *float64         `json:"free_float_mktcap"`
	FreeFloatTurnover *float64         `json:"free_float_turnover"`
	LimitStatus       string           `json:"limit_status"`
	ConsecutiveCount  *int             `json:"consecutive_count"`
	Suspension        *StockSuspension `json:"suspension"`
}

// DateBarCount is one historical trading day and the number of daily bars
// stored for it. It powers data-aware date pickers in the mini program.
type DateBarCount struct {
	Date string `json:"date"`
	Bars int    `json:"bars"`
}

// AvailableDates is the public date availability payload. Dates are ordered
// newest first and only contain days that actually have daily_bars rows.
type AvailableDates struct {
	Dates         []DateBarCount `json:"dates"`
	Earliest      string         `json:"earliest"`
	Latest        string         `json:"latest"`
	Total         int            `json:"total"`
	ReferenceRows int            `json:"reference_rows"`
}

// ContactMessage is a user or guest feedback submission.
type ContactMessage struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"user_id"`
	Username  string `json:"username"`
	Name      string `json:"name"`
	Contact   string `json:"contact"`
	Category  string `json:"category"`
	Content   string `json:"content"`
	Status    string `json:"status"`
	AdminNote string `json:"admin_note"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// ExecutionIntent is one manually confirmed order suggestion queued for the
// local Windows trading agent. It is separate from backtest orders: the server
// never submits an order to a broker, it only dispatches the intent over the
// authenticated WebSocket stream and records the agent's acknowledgements.
type ExecutionIntent struct {
	ID           int64    `json:"id"`
	Code         string   `json:"code"`
	Name         string   `json:"name"`
	Side         string   `json:"side"`       // buy / sell
	Action       string   `json:"action"`     // open/add/reduce/clear/manual
	Source       string   `json:"source"`     // manual / live
	Shares       int64    `json:"shares"`     // planned/requested shares
	PriceMode    string   `json:"price_mode"` // limit / manual
	LimitPrice   *float64 `json:"limit_price"`
	StrategyID   int64    `json:"strategy_id"`
	StrategyName string   `json:"strategy_name"`
	Reason       string   `json:"reason"`
	Note         string   `json:"note"`
	ConfigID     int64    `json:"config_id"`
	SignalKey    string   `json:"signal_key,omitempty"`
	Status       string   `json:"status"` // pending / received / filling / filled / skipped / failed / cancelled
	Message      string   `json:"message"`
	FilledPrice  *float64 `json:"filled_price"`
	FilledShares int64    `json:"filled_shares"`
	FilledFee    float64  `json:"filled_fee"`
	ExpiresAt    string   `json:"expires_at"`
	CreatedBy    string   `json:"created_by"`
	CreatedAt    string   `json:"created_at"`
	AckedAt      string   `json:"acked_at"`
	CompletedAt  string   `json:"completed_at"`
	UpdatedAt    string   `json:"updated_at"`
}

// ExecutionConfig binds one strategy to a backtest-sourced trade config for
// server-side intraday signal triggering.
type ExecutionConfig struct {
	ID            int64      `json:"id"`
	StrategyID    int64      `json:"strategy_id"`
	StrategyName  string     `json:"strategy_name"`
	Enabled       bool       `json:"enabled"`
	PriceMode     string     `json:"price_mode"`
	ConfigJSON    string     `json:"config"`
	LiveParams    LiveParams `json:"live_params"`
	BacktestRunID int64      `json:"backtest_run_id"`
	CreatedAt     string     `json:"created_at"`
	UpdatedAt     string     `json:"updated_at"`
}

// LiveParams controls when and how an enabled intraday strategy emits signals.
// Defaults are filled by normalizeLiveParams; zero values mean "use default".
type LiveParams struct {
	EvalMode                 string   `json:"eval_mode"`       // snapshot / bar / minute
	NoOpenBefore             string   `json:"no_open_before"`  // HH:MM earliest new entry/add
	NoOpenAfter              string   `json:"no_open_after"`   // HH:MM latest new entry/add
	OpenEvalUntil            string   `json:"open_eval_until"` // HH:MM At=open rules allowed until
	CloseEvalFrom            string   `json:"close_eval_from"` // HH:MM At=close rules allowed from
	ConfirmSeconds           int      `json:"confirm_seconds"` // require signal persist N seconds
	MaxSignalsPerRound       int      `json:"max_signals_per_round"`
	MaxSignalsPerDay         int      `json:"max_signals_per_day"`
	MaxTriggersPerCodePerDay int      `json:"max_triggers_per_code_per_day"`
	CooldownSeconds          int      `json:"cooldown_seconds"`
	RetriggerCancelled       bool     `json:"retrigger_cancelled"`
	OrderTTLSeconds          int      `json:"order_ttl_seconds"`
	RequoteEnabled           bool     `json:"requote_enabled"`
	MaxChaseSlippagePct      float64  `json:"max_chase_slippage_pct"`
	DailyMaxOpens            int      `json:"daily_max_opens"`
	AddMinIntervalMinutes    int      `json:"add_min_interval_minutes"`
	CapitalWeight            float64  `json:"capital_weight"`
	Priority                 int      `json:"priority"`
	Boards                   []string `json:"boards,omitempty"` // empty = all main/gem/star/bse
	ExcludeST                bool     `json:"exclude_st"`
	MinListDays              int      `json:"min_list_days"`
	MaxPrice                 float64  `json:"max_price"`
	MinPrice                 float64  `json:"min_price"`
}

// LiveRiskConfig is the account-level hard constraint set enforced before any
// signal intent is created. Zero values mean "no additional account limit".
type LiveRiskConfig struct {
	MaxTotalPct          float64 `json:"max_total_pct"`
	MaxPositionPct       float64 `json:"max_position_pct"`
	MaxPositions         int     `json:"max_positions"`
	MinCashReservePct    float64 `json:"min_cash_reserve_pct"`
	DailyMaxBuyAmount    float64 `json:"daily_max_buy_amount"`
	DailyMaxBuyCount     int     `json:"daily_max_buy_count"`
	DailyMaxLoss         float64 `json:"daily_max_loss"`
	MaxConsecutiveLosses int     `json:"max_consecutive_losses"`
	MaxOrderAmount       float64 `json:"max_order_amount"`
	MaxOrderShares       int64   `json:"max_order_shares"`
	PriceDeviationPct    float64 `json:"price_deviation_pct"`
	NoOpenBefore         string  `json:"no_open_before"`
	NoOpenAfter          string  `json:"no_open_after"`
}

// LiveAccount is the live portfolio ledger state. Positions carry the same
// lot/T+1/FIFO fields as the backtest engine.
type LiveAccount struct {
	InitialCapital float64        `json:"initial_capital"`
	Cash           float64        `json:"cash"`
	Positions      []LivePosition `json:"positions"`
	RiskConfig     LiveRiskConfig `json:"risk_config"`
	FeeConfig      *BacktestFees  `json:"fee_config"`
	MarketValue    float64        `json:"market_value"`
	Equity         float64        `json:"equity"`
	RealizedPnl    float64        `json:"realized_pnl"`
	TodayRealized  float64        `json:"today_realized_pnl"`
	UnrealizedPnl  float64        `json:"unrealized_pnl"`
	CashFlowTotal  float64        `json:"cash_flow_total"`
	UpdatedAt      string         `json:"updated_at"`
}

type LiveCashFlow struct {
	ID        int64   `json:"id"`
	Amount    float64 `json:"amount"`
	Note      string  `json:"note"`
	CreatedAt string  `json:"created_at"`
}

type LivePosition struct {
	Code         string  `json:"code"`
	Name         string  `json:"name"`
	Board        string  `json:"board"`
	Shares       int64   `json:"shares"`
	Cost         float64 `json:"cost"`
	Tranches     int     `json:"tranches"`
	EntryDate    string  `json:"entry_date"`
	LastPrice    float64 `json:"last_price"`
	Available    int64   `json:"available_shares"`
	Realized     float64 `json:"realized"`
	LotsJSON     string  `json:"-"`
	EntryIndex   int     `json:"-"`
	LastAddIndex int     `json:"-"`
	PrevSealed   bool    `json:"-"`
	EntryCost    float64 `json:"-"`
	PeakPrice    float64 `json:"-"`
	EntryATR     float64 `json:"-"`
	ConfigID     int64   `json:"config_id"`
}

// LiveTrade is one recorded fill event in the live ledger. Multiple rows may
// belong to one partial-fill execution intent.
type LiveTrade struct {
	ID          int64   `json:"id"`
	IntentID    int64   `json:"intent_id"`
	Code        string  `json:"code"`
	Name        string  `json:"name"`
	Board       string  `json:"board"`
	Side        string  `json:"side"`
	Action      string  `json:"action"`
	Shares      int64   `json:"shares"`
	Price       float64 `json:"price"`
	Amount      float64 `json:"amount"`
	Fee         float64 `json:"fee"`
	RealizedPnL float64 `json:"realized_pnl"`
	TradeDate   string  `json:"trade_date"`
	ConfigID    int64   `json:"config_id"`
	Source      string  `json:"source"`
	Reversed    bool    `json:"reversed"`
	Corrected   bool    `json:"corrected"`
	Note        string  `json:"note"`
	CreatedAt   string  `json:"created_at"`
	UpdatedAt   string  `json:"updated_at"`
}

type LiveScanLog struct {
	ID          int64  `json:"id"`
	ScanAt      string `json:"scan_at"`
	TradingDate string `json:"trading_date"`
	ConfigID    int64  `json:"config_id"`
	StrategyID  int64  `json:"strategy_id"`
	Code        string `json:"code"`
	Action      string `json:"action"`
	Outcome     string `json:"outcome"`
	Reason      string `json:"reason"`
	Detail      string `json:"detail"`
	CreatedAt   string `json:"created_at"`
}
