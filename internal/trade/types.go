package trade

import (
	"errors"
	"math"

	"github.com/whaeon/record/internal/model"
)

const AmountEpsilon = 0.005

var (
	ErrInsufficientCash   = errors.New("insufficient cash")
	ErrInsufficientShares = errors.New("insufficient shares")
	ErrT1Locked           = errors.New("T+1 locked shares")
	ErrInvalidFill        = errors.New("invalid execution fill")
)

// Lot is one purchase batch. T+1 is judged per batch: shares bought today
// cannot be sold today, older batches can.
type Lot struct {
	Date   string
	Shares int64
	Cost   float64
}

// Position is one held stock. It is shared by the backtest engine and the live
// execution ledger.
type Position struct {
	Code         string
	Name         string
	Board        string
	Shares       int64
	Cost         float64
	Tranches     int
	EntryDate    string
	EntryIndex   int
	LastAddIndex int
	LastPrice    float64
	PrevSealed   bool
	Lots         []Lot
	EntryCost    float64
	Realized     float64
	PeakPrice    float64
	EntryATR     float64
}

// AvailableShares returns the shares sellable on date (bought before date).
func (p *Position) AvailableShares(date string) int64 {
	var n int64
	for _, lot := range p.Lots {
		if lot.Date < date {
			n += lot.Shares
		}
	}
	return n
}

type Candidate struct {
	Bar         model.SelectionBar
	Limit       float64
	BasePrice   float64
	RuleID      string
	Mode        string
	MinuteIndex int
	Audit       OrderAudit
	Size        *model.TradeSize
	Fillable    bool
	Skip        string
	FillHigh    float64
	FillLow     float64
	Volume      float64
}

type OrderAudit struct {
	Minute            string
	FreeFloatTurnover *float64
}

func DailyOrderAudit(bar model.SelectionBar) OrderAudit {
	if bar.FreeFloatTurnover == nil {
		return OrderAudit{}
	}
	v := *bar.FreeFloatTurnover
	return OrderAudit{FreeFloatTurnover: &v}
}

// Context is the trade-rule evaluation context shared by backtest and live.
type Context struct {
	Price                float64
	MAWindows            map[int]model.MASnapshot
	LimitPrice           float64
	LimitDown            float64
	DistToUpPct          float64
	DistToDownPct        float64
	AtLimitUp            bool
	AtLimitDown          bool
	Open                 float64
	PrevClose            float64
	PctChg               float64
	OpenPct              float64
	FromOpenPct          float64
	HighPct              float64
	LowPct               float64
	Amplitude            float64
	HighRatio            float64
	Turnover             float64
	HasTurnover          bool
	Amount               float64
	FreeFloatMktcap      float64
	TotalMktcap          float64
	FreeFloatTurnover    float64
	HasFreeFloatTurnover bool
	HoldingDays          int
	Tranche              int
	ConsecutiveCount     int
	PositionReturn       float64
	PrevStrategySealRate float64
	HasPrevStrategySeal  bool
	Board                string
	OpenLimit            bool
	Sealed               bool
	OneWord              bool
	OneWordDown          bool
	TouchedLimit         bool
	PrevSealed           bool
	PrevDayStatus        string
	HasPrevDay           bool
	IsST                 bool
	SealedKnown          bool
}

// Plan is one buy or sell proposal. It does not mutate portfolio state.
type Plan struct {
	Code          string
	Name          string
	Board         string
	Action        string // open/add/reduce/clear
	Side          string // buy/sell
	Tranche       int
	Price         float64
	Shares        int64
	Amount        float64
	Fee           float64
	FeeSet        bool
	RuleID        string
	Mode          string
	Reason        string
	Audit         OrderAudit
	MinuteIndex   int
	BasePrice     float64
	FillHigh      float64
	FillLow       float64
	Volume        float64
	PlannedShares int64
	ATR           float64
}

// Fill is the result of applying a plan or an actual broker fill.
type Fill struct {
	Code              string
	Name              string
	Action            string
	Side              string
	Tranche           int
	Price             float64
	Shares            int64
	Amount            float64
	Fee               float64
	PnL               float64
	PnLRate           *float64
	Reason            string
	Minute            string
	FreeFloatTurnover *float64
	Closed            bool
	TradeReturn       float64 // whole-position return (%) when Closed
	TradePnl          float64 // whole-position realized PnL when Closed
	HoldingDays       int
	PlannedShares     int64
	UnfilledShares    int64
	UnfilledReason    string
	SlippageCost      float64
}

type MinuteFillResult struct {
	Price      float64
	Index      int
	Minute     string
	High       float64
	Low        float64
	Volume     float64
	Audit      OrderAudit
	OK         bool
	Degraded   bool
	SkipReason string
}

// RetrySlice is one later-minute liquidity slice for a remainder of a limit
// order under partial_fill_mode=retry.
type RetrySlice struct {
	Shares      int64
	MinuteIndex int
	Minute      string
	High        float64
	Low         float64
	Volume      float64
}

// PlanSlice is one concrete fill slice for ApplyPlanSlices.
type PlanSlice struct {
	Shares      int64
	Price       float64
	Audit       OrderAudit
	MinuteIndex int
}

// ExecutionRecord is persisted for live fill accounting (actual price/shares).
type ExecutionRecord struct {
	Code   string
	Name   string
	Board  string
	Action string
	Side   string // buy/sell
	Price  float64
	Shares int64
	Date   string
	Index  int
	Reason string
	// Fee overrides the configured buy/sell fee when non-nil (actual fee
	// recorded from the broker/human confirmation).
	Fee *float64
}

func validNumber(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}
