package trade

import (
	"math"
	"testing"

	"github.com/whaeon/record/internal/model"
)

func riskEngine() *Engine {
	return NewEngine(model.BacktestConfig{
		Size: model.BacktestSize{Lot: 100},
		Fees: model.BacktestFees{CommissionRate: 0.00025, MinCommission: 5, TransferRate: 0.00001},
	})
}

func baseRiskInput() BuyRiskInput {
	return BuyRiskInput{
		State:  AccountRiskState{CashAvail: 100_000, Equity: 100_000},
		Action: "open", Price: 10, Shares: 1000, CurrentPrice: 10, HHMM: "10:00", CheckTiming: true,
	}
}

func TestApplyBuyRiskAccountCaps(t *testing.T) {
	e := riskEngine()
	in := baseRiskInput()
	got := e.ApplyBuyRisk(in)
	if got.Skip != "" || got.Shares != 1000 || math.Abs(got.Amount-10_000) > 1e-9 {
		t.Fatalf("no risk = %+v", got)
	}
	// Max total exposure.
	in = baseRiskInput()
	in.Risk.MaxTotalPct = 0.05
	got = e.ApplyBuyRisk(in)
	if got.Skip != "" || got.Shares != 500 {
		t.Fatalf("max_total trim = %+v, want 500", got)
	}
	in.State.Exposure = 5000
	in.State.CashAvail = 95_000
	if got = e.ApplyBuyRisk(in); got.Skip != "max_total" {
		t.Fatalf("max_total reject = %+v", got)
	}
	// Max single position value (add uses existing position value).
	in = baseRiskInput()
	in.Action = "add"
	in.Risk.MaxPositionPct = 0.05
	in.PosValue = 3000
	if got = e.ApplyBuyRisk(in); got.Skip != "" || got.Shares != 200 {
		t.Fatalf("max_position trim = %+v, want 200", got)
	}
	in.PosValue = 5000
	if got = e.ApplyBuyRisk(in); got.Skip != "max_position" {
		t.Fatalf("max_position reject = %+v", got)
	}
	// Max positions only gates open, not add.
	in = baseRiskInput()
	in.Risk.MaxPositions = 1
	in.State.Positions = 1
	if got = e.ApplyBuyRisk(in); got.Skip != "max_positions" {
		t.Fatalf("max_positions reject = %+v", got)
	}
	in.Action = "add"
	if got = e.ApplyBuyRisk(in); got.Skip != "" || got.Shares != 1000 {
		t.Fatalf("max_positions should not block add: %+v", got)
	}
	// Min cash reserve.
	in = baseRiskInput()
	in.Risk.MinCashReservePct = 0.6
	in.State.CashAvail = 50_000
	if got = e.ApplyBuyRisk(in); got.Skip != "min_cash_reserve" {
		t.Fatalf("min_cash_reserve reject = %+v", got)
	}
	in.State.CashAvail = 65_000 // 5k room above 60k reserve
	if got = e.ApplyBuyRisk(in); got.Skip != "" || got.Shares != 500 {
		t.Fatalf("min_cash_reserve trim = %+v, want 500", got)
	}
	// Strategy capital weight.
	in = baseRiskInput()
	in.CapitalWeight = 0.05
	in.StrategyExposure = 3000
	if got = e.ApplyBuyRisk(in); got.Skip != "" || got.Shares != 200 {
		t.Fatalf("strategy capital trim = %+v, want 200", got)
	}
	in.StrategyExposure = 5000
	if got = e.ApplyBuyRisk(in); got.Skip != "strategy_capital" {
		t.Fatalf("strategy capital reject = %+v", got)
	}
}

func TestApplyBuyRiskDailyAndOrderLimits(t *testing.T) {
	e := riskEngine()
	in := baseRiskInput()
	in.Risk.DailyMaxBuyAmount = 5000
	if got := e.ApplyBuyRisk(in); got.Skip != "" || got.Shares != 400 {
		t.Fatalf("daily amount trim = %+v, want 400 (fee must fit)", got)
	}
	in.State.DailyBuyAmount = 3000
	in.State.CashAvail = 97_000
	if got := e.ApplyBuyRisk(in); got.Skip != "" || got.Shares != 100 {
		t.Fatalf("daily amount remaining = %+v, want 100", got)
	}
	in.State.DailyBuyAmount = 5000
	if got := e.ApplyBuyRisk(in); got.Skip != "daily_max_buy_amount" {
		t.Fatalf("daily amount reject = %+v", got)
	}
	in = baseRiskInput()
	in.Risk.DailyMaxBuyAmount = 500 // below one lot after fee
	if got := e.ApplyBuyRisk(in); got.Skip != "capacity" {
		t.Fatalf("below-lot daily amount = %+v, want capacity", got)
	}
	in = baseRiskInput()
	in.Risk.DailyMaxBuyCount = 2
	in.State.DailyBuyCount = 2
	if got := e.ApplyBuyRisk(in); got.Skip != "daily_max_buy_count" {
		t.Fatalf("daily count reject = %+v", got)
	}
	in = baseRiskInput()
	in.Risk.DailyMaxLoss = 500
	in.State.DailyRealized = -500
	if got := e.ApplyBuyRisk(in); got.Skip != "daily_max_loss" {
		t.Fatalf("daily loss reject = %+v", got)
	}
	in = baseRiskInput()
	in.Risk.MaxConsecutiveLosses = 2
	in.State.ConsecutiveLosses = 2
	if got := e.ApplyBuyRisk(in); got.Skip != "consecutive_losses" {
		t.Fatalf("consecutive losses reject = %+v", got)
	}
	in = baseRiskInput()
	in.Risk.MaxOrderAmount = 3000
	if got := e.ApplyBuyRisk(in); got.Skip != "" || got.Shares != 300 {
		t.Fatalf("max order amount trim = %+v, want 300", got)
	}
	in = baseRiskInput()
	in.Risk.MaxOrderShares = 250
	if got := e.ApplyBuyRisk(in); got.Skip != "" || got.Shares != 250 {
		t.Fatalf("max order shares trim = %+v, want 250", got)
	}
	in = baseRiskInput()
	in.State.CashAvail = 0
	if got := e.ApplyBuyRisk(in); got.Skip != "no_cash" {
		t.Fatalf("no cash = %+v", got)
	}
}

func TestApplyBuyRiskPriceAndTiming(t *testing.T) {
	e := riskEngine()
	in := baseRiskInput()
	in.Risk.PriceDeviationPct = 2
	in.Price = 10.5
	if got := e.ApplyBuyRisk(in); got.Skip != "price_deviation" {
		t.Fatalf("price deviation reject = %+v", got)
	}
	in.Price = 10.1
	if got := e.ApplyBuyRisk(in); got.Skip != "" {
		t.Fatalf("within price deviation rejected = %+v", got)
	}
	in = baseRiskInput()
	in.Risk.NoOpenBefore = "10:00"
	in.HHMM = "09:30"
	if got := e.ApplyBuyRisk(in); got.Skip != "outside_entry_window" {
		t.Fatalf("before window reject = %+v", got)
	}
	in.HHMM = "10:00"
	if got := e.ApplyBuyRisk(in); got.Skip != "" {
		t.Fatalf("at window start rejected = %+v", got)
	}
	in.Risk.NoOpenAfter = "14:55"
	in.HHMM = "15:00"
	if got := e.ApplyBuyRisk(in); got.Skip != "outside_entry_window" {
		t.Fatalf("after window reject = %+v", got)
	}
	if ok, skip := RiskTimingAllowed(model.LiveRiskConfig{NoOpenBefore: "09:35"}, "09:30"); ok || skip != "outside_entry_window" {
		t.Fatalf("RiskTimingAllowed = %v/%q", ok, skip)
	}
}
