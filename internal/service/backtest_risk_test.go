package service

import (
	"testing"

	"github.com/whaeon/record/internal/model"
)

func riskTestConfig(r model.LiveRiskConfig) model.BacktestConfig {
	cfg := defaultBacktestConfig()
	cfg.Size.InitialCapital = 100_000
	cfg.RiskConfig = r
	cfg.Rules = []model.TradeActionRule{
		{ID: "entry", Action: "open", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "at_limit_up", Op: "eq", Value: true},
		}}},
		{ID: "clear", Action: "clear", At: "close", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "holding_days", Op: "gte", Value: 1.0},
		}}},
	}
	return cfg
}

func TestBacktestRiskConfigValidation(t *testing.T) {
	cfg := defaultBacktestConfig()
	if err := validateBacktestConfig(cfg); err != nil {
		t.Fatalf("default risk config invalid: %v", err)
	}
	cfg.RiskConfig.MaxTotalPct = 1.5
	if err := validateBacktestConfig(cfg); err == nil {
		t.Fatal("risk max_total_pct > 1 accepted")
	}
	cfg.RiskConfig = model.LiveRiskConfig{NoOpenBefore: "9:30"}
	if err := validateBacktestConfig(cfg); err == nil {
		t.Fatal("invalid risk time accepted")
	}
}

func TestBacktestRiskMaxPositionsAndDailyBuyCount(t *testing.T) {
	cfg := riskTestConfig(model.LiveRiskConfig{MaxPositions: 1})
	cfg.Size.MaxPositions = 3
	plan := &backtestPlan{dates: []string{"2026-12-01", "2026-12-02"}}
	e := newBacktestEngine(1, testBacktestIR(), cfg, plan)
	e.Positions["000009"] = &btPosition{
		Code: "000009", Name: "held", Board: "main", Shares: 100, Cost: 1000, EntryCost: 1000,
		Tranches: 1, EntryIndex: 0, LastAddIndex: -1, LastPrice: 10,
		Lots: []btLot{{Date: "2026-12-01", Shares: 100, Cost: 1000}},
	}
	input := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": testBar("000001", 10.4, 11, 10.3, 11, 10),
	}}
	e.processDay("2026-12-02", 1, input, true, map[string]bool{"000001": true})
	if e.buys != 0 || e.skipped["max_positions"] == 0 {
		t.Fatalf("max_positions: buys=%d skipped=%v", e.buys, e.skipped)
	}

	cfg = riskTestConfig(model.LiveRiskConfig{DailyMaxBuyCount: 1})
	cfg.Size.MaxPositions = 3
	plan = &backtestPlan{dates: []string{"2026-12-01"}, eligible: map[string]bool{"2026-12-01": true}}
	e = newBacktestEngine(2, testBacktestIR(), cfg, plan)
	input = &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": testBar("000001", 10.4, 11, 10.3, 11, 10),
		"000002": testBar("000002", 10.4, 11, 10.3, 11, 10),
	}}
	pool := map[string]bool{"000001": true, "000002": true}
	e.processDay("2026-12-01", 0, input, true, pool)
	if e.buys != 1 || len(e.orders) != 1 || e.skipped["daily_max_buy_count"] == 0 {
		t.Fatalf("daily buy count: buys=%d orders=%d skipped=%v", e.buys, len(e.orders), e.skipped)
	}
}

func TestBacktestRiskDailyBuyAmountTrim(t *testing.T) {
	cfg := riskTestConfig(model.LiveRiskConfig{DailyMaxBuyAmount: 5000})
	plan := &backtestPlan{dates: []string{"2026-12-01"}, eligible: map[string]bool{"2026-12-01": true}}
	e := newBacktestEngine(3, testBacktestIR(), cfg, plan)
	input := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": testBar("000001", 10.4, 11, 10.3, 11, 10),
	}}
	e.processDay("2026-12-01", 0, input, true, map[string]bool{"000001": true})
	if e.buys != 1 || len(e.orders) != 1 {
		t.Fatalf("buys=%d orders=%d, want 1/1", e.buys, len(e.orders))
	}
	// 5000 / 11 floors to 400 shares (lot 100).
	if e.orders[0].Shares != 400 || e.Positions["000001"].Shares != 400 {
		t.Fatalf("daily amount trim order=%+v pos=%+v, want 400 shares", e.orders[0], e.Positions["000001"])
	}
}

func TestBacktestRiskDailyLossAndConsecutiveLosses(t *testing.T) {
	run := func(risk model.LiveRiskConfig) *backtestEngine {
		cfg := riskTestConfig(risk)
		plan := &backtestPlan{dates: []string{"2026-12-01", "2026-12-02"}}
		e := newBacktestEngine(4, testBacktestIR(), cfg, plan)
		e.Positions["000001"] = &btPosition{
			Code: "000001", Name: "loss", Board: "main", Shares: 1000, Cost: 11000, EntryCost: 11000,
			Tranches: 1, EntryIndex: 0, LastAddIndex: -1, LastPrice: 10,
			Lots: []btLot{{Date: "2026-12-01", Shares: 1000, Cost: 11000}},
		}
		input := &SelectionInput{Bars: map[string]model.SelectionBar{
			"000001": {Code: "000001", Name: "loss", Board: "main", PreClose: 10, Open: 10, High: 10.2, Low: 9.8, Close: 10, Volume: 10000},
			"000002": testBar("000002", 10.4, 11, 10.3, 11, 10),
		}}
		e.processDay("2026-12-02", 1, input, true, map[string]bool{"000002": true})
		return e
	}
	daily := run(model.LiveRiskConfig{DailyMaxLoss: 100})
	if daily.buys != 0 || daily.skipped["daily_max_loss"] == 0 {
		t.Fatalf("daily max loss: buys=%d skipped=%v", daily.buys, daily.skipped)
	}
	consec := run(model.LiveRiskConfig{MaxConsecutiveLosses: 1})
	if consec.buys != 0 || consec.skipped["consecutive_losses"] == 0 {
		t.Fatalf("consecutive losses: buys=%d skipped=%v", consec.buys, consec.skipped)
	}
	if consec.riskConsecutiveLosses < 1 || consec.riskDailyRealized >= 0 {
		t.Fatalf("risk state not updated: realized=%v losses=%d", consec.riskDailyRealized, consec.riskConsecutiveLosses)
	}
}

func TestBacktestRiskPriceDeviationAndTimeWindow(t *testing.T) {
	cfg := riskTestConfig(model.LiveRiskConfig{PriceDeviationPct: 2})
	plan := &backtestPlan{dates: []string{"2026-12-01"}, eligible: map[string]bool{"2026-12-01": true}}
	e := newBacktestEngine(5, testBacktestIR(), cfg, plan)
	bar := testBar("000001", 10.4, 11, 10.3, 10.5, 10) // trigger at 11 vs close 10.5 = 4.76%
	input := &SelectionInput{Bars: map[string]model.SelectionBar{"000001": bar}}
	e.processDay("2026-12-01", 0, input, true, map[string]bool{"000001": true})
	if e.buys != 0 || e.skipped["price_deviation"] == 0 {
		t.Fatalf("price deviation: buys=%d skipped=%v", e.buys, e.skipped)
	}

	cfg = riskTestConfig(model.LiveRiskConfig{NoOpenBefore: "09:35"})
	e = newBacktestEngine(6, testBacktestIR(), cfg, plan)
	bar = testBar("000001", 10.4, 11, 10.3, 11, 10)
	input = &SelectionInput{Bars: map[string]model.SelectionBar{"000001": bar}}
	e.processDay("2026-12-01", 0, input, true, map[string]bool{"000001": true})
	if e.buys != 0 || e.skipped["outside_entry_window"] == 0 {
		t.Fatalf("time window: buys=%d skipped=%v", e.buys, e.skipped)
	}
}

func TestBacktestRiskAddUsesSharedConfig(t *testing.T) {
	cfg := riskTestConfig(model.LiveRiskConfig{MaxOrderShares: 100})
	// Remove clear so only add applies.
	cfg.Rules = []model.TradeActionRule{{
		ID: "add", Action: "add",
		Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "holding_days", Op: "gte", Value: 1.0},
			{Field: "at_limit_up", Op: "eq", Value: true},
		}},
	}}
	plan := &backtestPlan{dates: []string{"2026-12-01", "2026-12-02"}}
	e := newBacktestEngine(7, testBacktestIR(), cfg, plan)
	e.Positions["000001"] = &btPosition{
		Code: "000001", Name: "x", Board: "main", Shares: 1000, Cost: 10000, EntryCost: 10000,
		Tranches: 1, EntryIndex: 0, LastAddIndex: -1, LastPrice: 10,
		Lots: []btLot{{Date: "2026-12-01", Shares: 1000, Cost: 10000}},
	}
	input := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": testBar("000001", 10.4, 11, 10.3, 11, 10),
	}}
	e.processDay("2026-12-02", 1, input, false, nil)
	if e.adds != 1 || len(e.orders) != 1 {
		t.Fatalf("adds=%d orders=%d, want 1/1", e.adds, len(e.orders))
	}
	if e.orders[0].Shares != 100 || e.Positions["000001"].Shares != 1100 {
		t.Fatalf("risk add trim order=%+v pos=%+v, want 100 sold", e.orders[0], e.Positions["000001"])
	}
}
