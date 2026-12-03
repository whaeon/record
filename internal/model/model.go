package model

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
	IsActive      bool           `json:"is_active"`
	SortOrder     int            `json:"sort_order"`
	CreatedAt     string         `json:"created_at"`
	UpdatedAt     string         `json:"updated_at"`
}

type StrategyRevision struct {
	ID         int64          `json:"id"`
	StrategyID int64          `json:"strategy_id"`
	Detail     string         `json:"detail"`
	Params     StrategyParams `json:"params"`
	Note       string         `json:"note"`
	ChangedAt  string         `json:"changed_at"`
}

type StrategyMetric struct {
	ID               int64   `json:"id"`
	Date             string  `json:"date"`
	StrategyID       int64   `json:"strategy_id"`
	StrategyName     string  `json:"strategy_name"`
	TotalPicks       int     `json:"total_picks"`
	LimitUpCount     int     `json:"limit_up_count"`
	FailedLimitCount int     `json:"failed_limit_count"`
	Source           string  `json:"source"`
	SealRate         float64 `json:"seal_rate"`
	BreakRate        float64 `json:"break_rate"`
}

type ReviewNote struct {
	ID        int64  `json:"id"`
	Date      string `json:"date"`
	Content   string `json:"content"`
	UpdatedAt string `json:"updated_at"`
}

// FetchRun is one datasource collection run record (read-only mirror of
// datasource.fetch_runs). Attempts is the raw JSON fallback chain.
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
