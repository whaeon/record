package trade

import (
	"math"

	"github.com/whaeon/record/internal/model"
)

// AccountRiskState is the shared account/day state consumed by the unified
// LiveRiskConfig checks (backtest and live execution).
type AccountRiskState struct {
	CashAvail         float64
	Equity            float64
	Exposure          float64
	Positions         int
	PlannedOpens      int
	DailyBuyAmount    float64
	DailyBuyCount     int
	DailyRealized     float64
	ConsecutiveLosses int
}

// BuyRiskInput is one planned buy/add evaluated against account risk limits.
type BuyRiskInput struct {
	Risk             model.LiveRiskConfig
	State            AccountRiskState
	Action           string
	Price            float64
	Shares           int64
	PosValue         float64 // existing position value for add
	CurrentPrice     float64 // reference price for deviation guard
	HHMM             string
	CheckTiming      bool
	CapitalWeight    float64 // strategy weight (0/1 = no extra cap)
	StrategyExposure float64
}

// BuyRiskDecision is the allowed portion after account/strategy risk caps.
type BuyRiskDecision struct {
	Shares int64
	Amount float64
	Fee    float64
	Skip   string
}

// RiskTimingAllowed checks the account-level no-open and no-close entry
// windows (HH:MM lexicographic comparison).
func RiskTimingAllowed(risk model.LiveRiskConfig, hhmm string) (bool, string) {
	if risk.NoOpenBefore != "" && hhmm < risk.NoOpenBefore {
		return false, "outside_entry_window"
	}
	if risk.NoOpenAfter != "" && hhmm > risk.NoOpenAfter {
		return false, "outside_entry_window"
	}
	return true, ""
}

// RiskPriceDeviationAllowed checks the account-level price deviation limit
// for an order price relative to the current reference price.
func RiskPriceDeviationAllowed(risk model.LiveRiskConfig, price, current float64) bool {
	if risk.PriceDeviationPct <= 0 {
		return true
	}
	if current <= 0 || price <= 0 {
		return false
	}
	return math.Abs(price-current)/current*100 <= risk.PriceDeviationPct+1e-9
}

// ApplyBuyRisk applies the account-level LiveRiskConfig constraints plus the
// optional strategy capital weight to a buy/add plan. It never mutates the
// portfolio; callers submit the allowed shares/amount/fee.
func (e *Engine) ApplyBuyRisk(in BuyRiskInput) BuyRiskDecision {
	risk := in.Risk
	state := in.State
	price := in.Price
	if price <= 0 || in.Shares <= 0 {
		return BuyRiskDecision{Skip: "invalid_price"}
	}
	if risk.PriceDeviationPct > 0 && !RiskPriceDeviationAllowed(risk, price, in.CurrentPrice) {
		return BuyRiskDecision{Skip: "price_deviation"}
	}
	if in.CheckTiming {
		if ok, skip := RiskTimingAllowed(risk, in.HHMM); !ok {
			return BuyRiskDecision{Skip: skip}
		}
	}
	if risk.DailyMaxLoss > 0 && state.DailyRealized <= -risk.DailyMaxLoss {
		return BuyRiskDecision{Skip: "daily_max_loss"}
	}
	if risk.MaxConsecutiveLosses > 0 && state.ConsecutiveLosses >= risk.MaxConsecutiveLosses {
		return BuyRiskDecision{Skip: "consecutive_losses"}
	}
	if risk.DailyMaxBuyCount > 0 && state.DailyBuyCount >= risk.DailyMaxBuyCount {
		return BuyRiskDecision{Skip: "daily_max_buy_count"}
	}
	if in.Action == "open" && risk.MaxPositions > 0 && state.Positions+state.PlannedOpens >= risk.MaxPositions {
		return BuyRiskDecision{Skip: "max_positions"}
	}
	equity := state.Equity
	capAmt := 0.0
	if risk.MaxTotalPct > 0 {
		room := equity*risk.MaxTotalPct - state.Exposure
		if room <= 1e-9 {
			return BuyRiskDecision{Skip: "max_total"}
		}
		capAmt = room
	}
	weight := in.CapitalWeight
	if weight <= 0 || weight > 1 {
		weight = 1
	}
	if weight < 1 {
		room := equity*weight - in.StrategyExposure
		if room <= 1e-9 {
			return BuyRiskDecision{Skip: "strategy_capital"}
		}
		if capAmt <= 0 || room < capAmt {
			capAmt = room
		}
	}
	if risk.MaxPositionPct > 0 {
		room := equity*risk.MaxPositionPct - in.PosValue
		if room <= 1e-9 {
			return BuyRiskDecision{Skip: "max_position"}
		}
		if capAmt <= 0 || room < capAmt {
			capAmt = room
		}
	}
	if risk.DailyMaxBuyAmount > 0 {
		room := risk.DailyMaxBuyAmount - state.DailyBuyAmount
		if room <= 1e-9 {
			return BuyRiskDecision{Skip: "daily_max_buy_amount"}
		}
		if capAmt <= 0 || room < capAmt {
			capAmt = room
		}
	}
	if state.CashAvail <= 0 {
		return BuyRiskDecision{Skip: "no_cash"}
	}
	if capAmt <= 0 || state.CashAvail < capAmt {
		capAmt = state.CashAvail
	}
	if risk.MinCashReservePct > 0 {
		reserve := equity * risk.MinCashReservePct
		room := state.CashAvail - reserve
		if room <= 1e-9 {
			return BuyRiskDecision{Skip: "min_cash_reserve"}
		}
		if capAmt <= 0 || room < capAmt {
			capAmt = room
		}
	}
	if capAmt <= 0 {
		return BuyRiskDecision{Skip: "max_total"}
	}
	if risk.MaxOrderAmount > 0 && capAmt > risk.MaxOrderAmount {
		capAmt = risk.MaxOrderAmount
	}
	maxShares := in.Shares
	if risk.MaxOrderShares > 0 && maxShares > risk.MaxOrderShares {
		maxShares = risk.MaxOrderShares
	}
	if risk.DailyMaxBuyAmount > 0 {
		room := risk.DailyMaxBuyAmount - state.DailyBuyAmount
		if room < capAmt {
			capAmt = room
		}
	}
	lot := int64(e.Config.Size.Lot)
	if lot < 1 {
		lot = 100
	}
	byAmt := int64(math.Floor(capAmt/price/float64(lot))) * lot
	if byAmt > maxShares {
		byAmt = maxShares
	}
	for byAmt > 0 {
		amt := float64(byAmt) * price
		fee := e.BuyFee(amt)
		if amt+fee <= state.CashAvail+1e-6 &&
			(risk.DailyMaxBuyAmount <= 0 || state.DailyBuyAmount+amt+fee <= risk.DailyMaxBuyAmount+1e-6) {
			break
		}
		byAmt -= lot
	}
	if byAmt <= 0 {
		return BuyRiskDecision{Skip: "capacity"}
	}
	amount := float64(byAmt) * price
	fee := e.BuyFee(amount)
	return BuyRiskDecision{Shares: byAmt, Amount: amount, Fee: fee}
}
