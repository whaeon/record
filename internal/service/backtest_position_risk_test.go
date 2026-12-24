package service

import (
	"math"
	"testing"

	"github.com/whaeon/record/internal/model"
)

func TestBacktestPositionRiskSizingCap(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Size.InitialCapital = 100_000
	cfg.PositionRisk = model.PositionRiskConfig{RiskPerTradePct: 0.01, StopLossPct: 0.05}
	cfg.Rules = []model.TradeActionRule{{
		ID: "entry", Action: "open",
		Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "at_limit_up", Op: "eq", Value: true},
		}},
	}}
	plan := &backtestPlan{dates: []string{"2026-12-01"}, eligible: map[string]bool{"2026-12-01": true}}
	e := newBacktestEngine(1, testBacktestIR(), cfg, plan)
	input := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": testBar("000001", 10.4, 11, 10.3, 11, 10),
	}}
	e.processDay("2026-12-01", 0, input, true, map[string]bool{"000001": true})
	if e.buys != 1 || len(e.orders) != 1 {
		t.Fatalf("buys=%d orders=%d, want 1/1", e.buys, len(e.orders))
	}
	// risk 1000 / (11*5%=0.55) = 1818 -> 1800 shares (lot 100).
	if e.orders[0].Shares != 1800 || e.Positions["000001"].Shares != 1800 {
		t.Fatalf("risk cap shares=%d pos=%d, want 1800", e.orders[0].Shares, e.Positions["000001"].Shares)
	}
}

func TestBacktestRiskExitGapStopAndTrailingPriority(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Size.InitialCapital = 100_000
	cfg.PositionRisk = model.PositionRiskConfig{
		StopLossPct: 0.05, TakeProfitPct: 0.1, TrailingStopPct: 0.05, TrailingActivationPct: 0.1,
	}
	cfg.Rules = []model.TradeActionRule{{
		ID: "entry", Action: "open",
		Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "at_limit_up", Op: "eq", Value: true},
		}},
	}}
	plan := &backtestPlan{dates: []string{"2026-12-01", "2026-12-02"}}
	e := newBacktestEngine(2, testBacktestIR(), cfg, plan)
	e.Positions["000001"] = &btPosition{
		Code: "000001", Name: "x", Board: "main", Shares: 1000, Cost: 10_000, EntryCost: 10_000,
		Tranches: 1, EntryIndex: 0, LastAddIndex: -1, LastPrice: 10, PeakPrice: 15,
		Lots: []btLot{{Date: "2026-12-01", Shares: 1000, Cost: 10_000}},
	}
	input := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": {Code: "000001", Name: "x", Board: "main", PreClose: 10, Open: 9.2, High: 9.4, Low: 9.1, Close: 9.3, Volume: 10000},
	}}
	e.processDay("2026-12-02", 1, input, false, nil)
	if e.sells != 1 || len(e.orders) != 1 {
		t.Fatalf("sells=%d orders=%d, want 1/1", e.sells, len(e.orders))
	}
	o := e.orders[0]
	if o.Reason != "stop_loss" || math.Abs(o.Price-9.2) > 1e-9 {
		t.Fatalf("gap stop order=%+v, want stop_loss @9.2 (priority over trailing)", o)
	}
	if e.Positions["000001"] != nil {
		t.Fatal("position should be fully closed")
	}
	summary := e.summary(plan)
	if summary.RiskExitReasons["stop_loss"] != 1 {
		t.Fatalf("risk exit summary=%v, want stop_loss=1", summary.RiskExitReasons)
	}
}

func TestBacktestRiskExitTrailingStopIntraday(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Size.InitialCapital = 100_000
	cfg.PositionRisk = model.PositionRiskConfig{TrailingStopPct: 0.05, TrailingActivationPct: 0.1}
	plan := &backtestPlan{dates: []string{"2026-12-01", "2026-12-02"}}
	e := newBacktestEngine(3, testBacktestIR(), cfg, plan)
	e.Positions["000001"] = &btPosition{
		Code: "000001", Name: "x", Board: "main", Shares: 1000, Cost: 10_000, EntryCost: 10_000,
		Tranches: 1, EntryIndex: 0, LastAddIndex: -1, LastPrice: 10, PeakPrice: 15,
		Lots: []btLot{{Date: "2026-12-01", Shares: 1000, Cost: 10_000}},
	}
	input := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": {Code: "000001", Name: "x", Board: "main", PreClose: 15, Open: 15.1, High: 15.2, Low: 14.2, Close: 14.5, Volume: 10000},
	}}
	e.processDay("2026-12-02", 1, input, false, nil)
	if e.sells != 1 || len(e.orders) != 1 || e.orders[0].Reason != "trailing_stop" || math.Abs(e.orders[0].Price-14.25) > 1e-9 {
		t.Fatalf("trailing stop orders=%+v, want trailing_stop @14.25", e.orders)
	}
}

func TestBacktestRiskExitTimeStopAndT1(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Size.InitialCapital = 100_000
	cfg.Size.MaxHoldingDays = 10
	cfg.PositionRisk = model.PositionRiskConfig{TimeStopDays: 2}
	plan := &backtestPlan{dates: []string{"2026-12-01", "2026-12-02", "2026-12-03"}}
	e := newBacktestEngine(4, testBacktestIR(), cfg, plan)
	e.Positions["000001"] = &btPosition{
		Code: "000001", Name: "x", Board: "main", Shares: 1000, Cost: 10_000, EntryCost: 10_000,
		Tranches: 1, EntryIndex: 0, LastAddIndex: -1, LastPrice: 10, PeakPrice: 10,
		Lots: []btLot{{Date: "2026-12-01", Shares: 1000, Cost: 10_000}},
	}
	input := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": {Code: "000001", Name: "x", Board: "main", PreClose: 10, Open: 10.1, High: 10.2, Low: 10.0, Close: 10.1, Volume: 10000},
	}}
	// Holding 1 < TimeStopDays 2: no exit.
	e.processDay("2026-12-02", 1, input, false, nil)
	if e.sells != 0 || e.Positions["000001"] == nil {
		t.Fatalf("time stop too early: sells=%d", e.sells)
	}
	// Holding 2 >= 2: exits at open.
	e.processDay("2026-12-03", 2, input, false, nil)
	if e.sells != 1 || len(e.orders) != 1 || e.orders[0].Reason != "time_stop" {
		t.Fatalf("time stop orders=%+v, want time_stop", e.orders)
	}
	// Same-day T+1 locked: new position bought today must not be stop-exited.
	cfg2 := cfg
	cfg2.PositionRisk = model.PositionRiskConfig{StopLossPct: 0.05}
	e2 := newBacktestEngine(5, testBacktestIR(), cfg2, plan)
	e2.Positions["000002"] = &btPosition{
		Code: "000002", Name: "y", Board: "main", Shares: 1000, Cost: 10_000, EntryCost: 10_000,
		Tranches: 1, EntryIndex: 2, LastAddIndex: -1, LastPrice: 10, PeakPrice: 10,
		Lots: []btLot{{Date: "2026-12-03", Shares: 1000, Cost: 10_000}},
	}
	gapDown := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000002": {Code: "000002", Name: "y", Board: "main", PreClose: 10, Open: 9.1, High: 9.2, Low: 9.0, Close: 9.1, Volume: 10000},
	}}
	e2.processDay("2026-12-03", 2, gapDown, false, nil)
	if e2.sells != 0 || e2.Positions["000002"] == nil {
		t.Fatalf("T+1 locked position must not stop-exit same day: sells=%d", e2.sells)
	}
}

func TestBacktestDrawdownStopLiquidatesAndBlocksEntries(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Size.InitialCapital = 100_000
	cfg.PositionRisk = model.PositionRiskConfig{DrawdownStopPct: 0.1}
	cfg.Rules = []model.TradeActionRule{{
		ID: "entry", Action: "open",
		Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "at_limit_up", Op: "eq", Value: true},
		}},
	}}
	plan := &backtestPlan{dates: []string{"2026-12-01", "2026-12-02"}, eligible: map[string]bool{"2026-12-02": true}}
	e := newBacktestEngine(6, testBacktestIR(), cfg, plan)
	e.peak = 200_000 // prior equity peak; open equity now ~109k => >10% drawdown
	e.Positions["000001"] = &btPosition{
		Code: "000001", Name: "x", Board: "main", Shares: 1000, Cost: 10_000, EntryCost: 10_000,
		Tranches: 1, EntryIndex: 0, LastAddIndex: -1, LastPrice: 10, PeakPrice: 10,
		Lots: []btLot{{Date: "2026-12-01", Shares: 1000, Cost: 10_000}},
	}
	input := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": {Code: "000001", Name: "x", Board: "main", PreClose: 10, Open: 9.5, High: 9.8, Low: 9.4, Close: 9.6, Volume: 10000},
		"000002": testBar("000002", 10.4, 11, 10.3, 11, 10),
	}}
	e.processDay("2026-12-02", 1, input, true, map[string]bool{"000002": true})
	if e.sells != 1 || len(e.orders) != 1 || e.orders[0].Reason != "drawdown_stop" || e.orders[0].Price != 9.5 {
		t.Fatalf("drawdown stop orders=%+v, want drawdown_stop @9.5", e.orders)
	}
	if e.buys != 0 || e.skipped["drawdown_stop"] == 0 {
		t.Fatalf("drawdown stop entries: buys=%d skipped=%v", e.buys, e.skipped)
	}
}
