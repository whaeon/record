package trade

import (
	"math"
	"testing"

	"github.com/whaeon/record/internal/model"
)

func riskPositionEngine(pr model.PositionRiskConfig) *Engine {
	return NewEngine(model.BacktestConfig{
		Size:         model.BacktestSize{Lot: 100},
		Fees:         model.BacktestFees{CommissionRate: 0.00025, MinCommission: 5, TransferRate: 0.00001},
		PositionRisk: pr,
	})
}

func TestCapBuySharesByRisk(t *testing.T) {
	bar := model.SelectionBar{Code: "000001", PreClose: 10, Close: 10}
	e := riskPositionEngine(model.PositionRiskConfig{RiskPerTradePct: 0.01, StopLossPct: 0.05})
	// risk 1000 / stop distance 0.5 = 2000 shares max.
	if got, skip := e.CapBuySharesByRisk(5000, 0, 100_000, 10, bar); skip != "" || got != 2000 {
		t.Fatalf("fixed stop sizing = %d/%q, want 2000", got, skip)
	}
	// Existing 1000 shares leaves room for 1000 more.
	if got, skip := e.CapBuySharesByRisk(5000, 1000, 100_000, 10, bar); skip != "" || got != 1000 {
		t.Fatalf("add sizing = %d/%q, want 1000", got, skip)
	}
	// Already at cap blocks add.
	if got, skip := e.CapBuySharesByRisk(100, 2000, 100_000, 10, bar); skip != "risk_per_trade_cap" || got != 0 {
		t.Fatalf("over cap add = %d/%q, want risk_per_trade_cap", got, skip)
	}
	// Missing stop distance is explicit.
	e = riskPositionEngine(model.PositionRiskConfig{RiskPerTradePct: 0.01})
	if got, skip := e.CapBuySharesByRisk(1000, 0, 100_000, 10, bar); skip != "missing_stop_distance" || got != 0 {
		t.Fatalf("missing stop distance = %d/%q", got, skip)
	}
	// ATR stop distance overrides fixed pct (ATR 0.25 * 2 = 0.5).
	barATR := bar
	barATR.ATR = 0.25
	e = riskPositionEngine(model.PositionRiskConfig{RiskPerTradePct: 0.01, StopLossPct: 0.2, ATRStopMultiplier: 2})
	if got, skip := e.CapBuySharesByRisk(5000, 0, 100_000, 10, barATR); skip != "" || got != 2000 {
		t.Fatalf("ATR stop sizing = %d/%q, want 2000", got, skip)
	}
	// Volatility target: 2% target / (0.5/10 = 5%) = 0.4 weight => 40k => 4000 shares.
	barVol := bar
	barVol.ATR = 0.5
	e = riskPositionEngine(model.PositionRiskConfig{VolatilityTargetPct: 0.02})
	if got, skip := e.CapBuySharesByRisk(5000, 0, 100_000, 10, barVol); skip != "" || got != 4000 {
		t.Fatalf("vol target sizing = %d/%q, want 4000", got, skip)
	}
	if got, skip := e.CapBuySharesByRisk(3000, 0, 100_000, 10, barVol); skip != "" || got != 3000 {
		t.Fatalf("vol target below cap = %d/%q, want 3000", got, skip)
	}
	if got, skip := e.CapBuySharesByRisk(1000, 0, 100_000, 10, bar); skip != "missing_atr" || got != 0 {
		t.Fatalf("missing ATR = %d/%q, want missing_atr", got, skip)
	}
	// Both sizing caps apply the tighter one (risk cap 2000 vs vol cap 4000).
	e = riskPositionEngine(model.PositionRiskConfig{
		RiskPerTradePct: 0.01, StopLossPct: 0.05, VolatilityTargetPct: 0.02,
	})
	if got, skip := e.CapBuySharesByRisk(5000, 0, 100_000, 10, barVol); skip != "" || got != 2000 {
		t.Fatalf("combined sizing = %d/%q, want 2000", got, skip)
	}
}

func TestRiskExitPriorityGapAndT1(t *testing.T) {
	cfg := model.PositionRiskConfig{
		StopLossPct: 0.05, TakeProfitPct: 0.1,
		TrailingStopPct: 0.05, TrailingActivationPct: 0.1, TimeStopDays: 3,
	}
	e := riskPositionEngine(cfg)
	newPos := func(peak float64, lotDate string) *Position {
		return &Position{
			Code: "000001", Name: "x", Board: "main", Shares: 1000, Cost: 10_000,
			EntryCost: 10_000, Tranches: 1, EntryIndex: 0, LastPrice: 10, PeakPrice: peak,
			Lots: []Lot{{Date: lotDate, Shares: 1000, Cost: 10_000}},
		}
	}
	// Same-day T+1 locked: no exit even on gap stop.
	pos := newPos(10, "2026-12-02")
	barGapStop := model.SelectionBar{Code: "000001", Board: "main", PreClose: 10, Open: 9.2, High: 9.4, Low: 9.1, Close: 9.3}
	if exit := e.RiskExit(pos, barGapStop, "2026-12-02", 0, 11, 9); exit != nil {
		t.Fatalf("T+1 locked same-day exit = %+v", exit)
	}
	pos = newPos(10, "2026-12-01")
	// Gap stop loss fills at open, before trailing/intraday/take-profit.
	if exit := e.RiskExit(pos, barGapStop, "2026-12-02", 1, 11, 9); exit == nil || exit.Reason != "stop_loss" || exit.Price != 9.2 || exit.Shares != 1000 {
		t.Fatalf("gap stop exit = %+v, want stop_loss @9.2", exit)
	}
	// Gap take-profit fills at open.
	barGapTP := model.SelectionBar{Code: "000001", Board: "main", PreClose: 10, Open: 11.2, High: 11.4, Low: 11.0, Close: 11.3}
	if exit := e.RiskExit(pos, barGapTP, "2026-12-02", 1, 11.2, 9); exit == nil || exit.Reason != "take_profit" || math.Abs(exit.Price-11.2) > 1e-9 {
		t.Fatalf("gap take profit exit = %+v, want take_profit @11.2", exit)
	}
	// Intraday stop-loss at stop price.
	barStop := model.SelectionBar{Code: "000001", Board: "main", PreClose: 10, Open: 10, High: 10.2, Low: 9.4, Close: 9.6}
	if exit := e.RiskExit(pos, barStop, "2026-12-02", 1, 11, 9); exit == nil || exit.Reason != "stop_loss" || math.Abs(exit.Price-9.5) > 1e-9 {
		t.Fatalf("intraday stop exit = %+v, want stop_loss @9.5", exit)
	}
	// Intraday take-profit at target.
	barTP := model.SelectionBar{Code: "000001", Board: "main", PreClose: 10, Open: 10, High: 11.1, Low: 9.8, Close: 10.9}
	if exit := e.RiskExit(pos, barTP, "2026-12-02", 1, 11, 9); exit == nil || exit.Reason != "take_profit" || math.Abs(exit.Price-11.0) > 1e-9 {
		t.Fatalf("intraday take profit exit = %+v, want take_profit @11", exit)
	}
	// Locked limit-down cannot sell.
	barLocked := model.SelectionBar{Code: "000001", Board: "main", PreClose: 10, Open: 9, High: 9, Low: 9, Close: 9}
	if exit := e.RiskExit(pos, barLocked, "2026-12-02", 1, 11, 9); exit != nil {
		t.Fatalf("locked limit-down exit = %+v, want nil", exit)
	}
}

func TestRiskExitTrailingTimeAndPriority(t *testing.T) {
	cfg := model.PositionRiskConfig{
		StopLossPct: 0.05, TrailingStopPct: 0.05, TrailingActivationPct: 0.1, TimeStopDays: 3,
	}
	e := riskPositionEngine(cfg)
	newPos := func(peak float64) *Position {
		return &Position{
			Code: "000001", Name: "x", Board: "main", Shares: 1000, Cost: 10_000,
			EntryCost: 10_000, Tranches: 1, EntryIndex: 0, LastPrice: 10, PeakPrice: peak,
			Lots: []Lot{{Date: "2026-12-01", Shares: 1000, Cost: 10_000}},
		}
	}
	// Trailing stop intraday: peak 15, trail 14.25.
	pos := newPos(15)
	bar := model.SelectionBar{Code: "000001", Board: "main", PreClose: 15, Open: 15.1, High: 15.2, Low: 14.2, Close: 14.5}
	if exit := e.RiskExit(pos, bar, "2026-12-02", 1, 16.5, 13.5); exit == nil || exit.Reason != "trailing_stop" || math.Abs(exit.Price-14.25) > 1e-9 {
		t.Fatalf("intraday trailing exit = %+v, want trailing_stop @14.25", exit)
	}
	// Trailing gap open below trail fills at open.
	barGap := model.SelectionBar{Code: "000001", Board: "main", PreClose: 15, Open: 14.0, High: 14.1, Low: 13.9, Close: 14.0}
	if exit := e.RiskExit(pos, barGap, "2026-12-02", 1, 16.5, 13.5); exit == nil || exit.Reason != "trailing_stop" || exit.Price != 14.0 {
		t.Fatalf("gap trailing exit = %+v, want trailing_stop @14", exit)
	}
	// Activation not reached: peak 10.5 (+5% < 10%) => trailing inactive.
	posNoAct := newPos(10.5)
	barBelow := model.SelectionBar{Code: "000001", Board: "main", PreClose: 10.5, Open: 10.5, High: 10.5, Low: 9.9, Close: 10}
	if exit := e.RiskExit(posNoAct, barBelow, "2026-12-02", 1, 11.55, 9.45); exit != nil {
		t.Fatalf("inactive trailing exit = %+v, want nil", exit)
	}
	// Fixed stop has priority over trailing when both breach.
	posBoth := newPos(15)
	barBoth := model.SelectionBar{Code: "000001", Board: "main", PreClose: 10, Open: 9.2, High: 9.4, Low: 9.1, Close: 9.3}
	if exit := e.RiskExit(posBoth, barBoth, "2026-12-02", 1, 11, 9); exit == nil || exit.Reason != "stop_loss" {
		t.Fatalf("priority exit = %+v, want stop_loss before trailing_stop", exit)
	}
	// Time stop after 3 days when no price stop/tp/trailing triggers.
	eTime := riskPositionEngine(model.PositionRiskConfig{TimeStopDays: 3})
	posTime := newPos(10)
	barTime := model.SelectionBar{Code: "000001", Board: "main", PreClose: 10, Open: 10.1, High: 10.2, Low: 10.0, Close: 10.1}
	if exit := eTime.RiskExit(posTime, barTime, "2026-12-02", 2, 11, 9); exit != nil {
		t.Fatalf("time stop before day threshold = %+v", exit)
	}
	if exit := eTime.RiskExit(posTime, barTime, "2026-12-02", 3, 11, 9); exit == nil || exit.Reason != "time_stop" || exit.Price != 10.1 {
		t.Fatalf("time stop exit = %+v, want time_stop @10.1", exit)
	}
}
