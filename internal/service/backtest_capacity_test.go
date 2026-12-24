package service

import (
	"math"
	"testing"

	"github.com/whaeon/record/internal/model"
)

func TestBacktestCapacityConfigDefaults(t *testing.T) {
	cfg := defaultBacktestConfig()
	if cfg.Execution.PartialFillMode != model.PartialFillAllow {
		t.Fatalf("default partial_fill_mode=%q, want allow", cfg.Execution.PartialFillMode)
	}
	if cfg.Execution.MaxVolumeParticipationPct != 0 || cfg.Execution.MaxOrderAmount != 0 || cfg.Execution.MaxOrderShares != 0 {
		t.Fatalf("default caps should be unlimited: %+v", cfg.Execution)
	}
	got := normalizeBacktestConfig(model.BacktestConfig{Version: 2})
	if got.Execution.PartialFillMode != model.PartialFillAllow {
		t.Fatalf("normalized partial_fill_mode=%q, want allow", got.Execution.PartialFillMode)
	}
	cfg.Execution.PartialFillMode = "bogus"
	if err := validateBacktestConfig(cfg); err == nil {
		t.Fatal("unknown partial_fill_mode must be rejected")
	}
	cfg.Execution.PartialFillMode = model.PartialFillAllow
	cfg.Execution.MaxVolumeParticipationPct = 1.2
	if err := validateBacktestConfig(cfg); err == nil {
		t.Fatal("participation > 1 must be rejected")
	}
	cfg.Execution.MaxVolumeParticipationPct = 0.2
	cfg.Execution.MaxOrderAmount = -1
	if err := validateBacktestConfig(cfg); err == nil {
		t.Fatal("negative max_order_amount must be rejected")
	}
	cfg.Execution.MaxOrderAmount = 10000
	cfg.Execution.MaxOrderShares = -100
	if err := validateBacktestConfig(cfg); err == nil {
		t.Fatal("negative max_order_shares must be rejected")
	}
	cfg.Execution.MaxOrderShares = 1000
	cfg.Fees.ImpactCoef = 1.5
	if err := validateBacktestConfig(cfg); err == nil {
		t.Fatal("impact_coef > 1 must be rejected")
	}
}

func TestCapacityPartialFillAllowAndSummary(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Size.InitialCapital = 100_000
	cfg.Execution.MaxVolumeParticipationPct = 0.2
	cfg.Rules = []model.TradeActionRule{{
		ID: "entry", Action: "open",
		Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "at_limit_up", Op: "eq", Value: true},
		}},
	}}
	plan := &backtestPlan{dates: []string{"2026-12-01"}, eligible: map[string]bool{"2026-12-01": true}}
	e := newBacktestEngine(1, testBacktestIR(), cfg, plan)
	bar := testBar("000001", 10.4, 11, 10.3, 11, 10)
	bar.Volume = 1000 // 20% participation = 200 shares, planned 3000
	input := &SelectionInput{Bars: map[string]model.SelectionBar{"000001": bar}}
	e.processDay("2026-12-01", 0, input, true, map[string]bool{"000001": true})
	if e.buys != 1 || len(e.orders) != 1 {
		t.Fatalf("buys=%d orders=%d, want 1/1", e.buys, len(e.orders))
	}
	o := e.orders[0]
	if o.Shares != 200 || o.PlannedShares != 3000 || o.UnfilledShares != 2800 || o.UnfilledReason != "liquidity_cap" {
		t.Fatalf("partial order=%+v, want shares=200 planned=3000 unfilled=2800 liquidity_cap", o)
	}
	if e.Positions["000001"].Shares != 200 {
		t.Fatalf("position shares=%d, want 200", e.Positions["000001"].Shares)
	}
	summary := e.summary(plan)
	if summary.UnfilledShares != 2800 || summary.UnfilledOrders != 1 {
		t.Fatalf("summary unfilled=%d/%d, want 2800/1", summary.UnfilledShares, summary.UnfilledOrders)
	}
	if o.Fee <= 0 || summary.TotalFee <= 0 || summary.FeeDragPct <= 0 {
		t.Fatalf("fees not tracked: order=%v summary fee=%v drag=%v", o.Fee, summary.TotalFee, summary.FeeDragPct)
	}
}

func TestCapacityCancelOrder(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Size.InitialCapital = 100_000
	cfg.Execution.MaxVolumeParticipationPct = 0.2
	cfg.Execution.PartialFillMode = model.PartialFillCancel
	cfg.Rules = []model.TradeActionRule{{
		ID: "entry", Action: "open",
		Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "at_limit_up", Op: "eq", Value: true},
		}},
	}}
	plan := &backtestPlan{dates: []string{"2026-12-01"}, eligible: map[string]bool{"2026-12-01": true}}
	e := newBacktestEngine(1, testBacktestIR(), cfg, plan)
	bar := testBar("000001", 10.4, 11, 10.3, 11, 10)
	bar.Volume = 1000
	input := &SelectionInput{Bars: map[string]model.SelectionBar{"000001": bar}}
	e.processDay("2026-12-01", 0, input, true, map[string]bool{"000001": true})
	if e.buys != 0 || len(e.orders) != 0 || len(e.Positions) != 0 {
		t.Fatalf("cancel should not fill: buys=%d orders=%d positions=%d", e.buys, len(e.orders), len(e.Positions))
	}
	if e.skipped["liquidity_cap"] == 0 {
		t.Fatalf("cancel skip reasons=%v, want liquidity_cap", e.skipped)
	}
	if e.unfilledShares != 3000 || e.unfilledOrders != 1 {
		t.Fatalf("cancel unfilled=%d/%d, want 3000/1", e.unfilledShares, e.unfilledOrders)
	}
}

func TestCapacityRetryMinutePartialFillsIndependentFees(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Execution.Level = "minute"
	cfg.Size.InitialCapital = 100_000
	cfg.Execution.MaxVolumeParticipationPct = 0.1
	cfg.Execution.PartialFillMode = model.PartialFillRetry
	cfg.Rules = []model.TradeActionRule{{
		ID: "entry", Action: "open",
		Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "at_limit_up", Op: "eq", Value: true},
		}},
		Size: &model.TradeSize{Type: "amount", Value: 3300}, // 300 shares at 11
	}}
	plan := &backtestPlan{dates: []string{"2026-12-01"}, eligible: map[string]bool{"2026-12-01": true}}
	e := newBacktestEngine(1, testBacktestIR(), cfg, plan)
	bar := testBar("000001", 10.4, 11, 10.3, 11, 10)
	bar.Volume = 5000
	e.MinuteLoader = func(string) ([]model.MinuteBar, bool) {
		return []model.MinuteBar{
			{TS: "09:30", Open: 10.4, High: 10.8, Low: 10.3, Close: 10.6, Volume: 1000}, // no trigger
			{TS: "09:31", Open: 10.6, High: 11, Low: 10.5, Close: 11, Volume: 1000},     // 100 shares cap
			{TS: "10:00", Open: 11, High: 11, Low: 10.9, Close: 11, Volume: 2000},       // retry 200 shares
		}, true
	}
	input := &SelectionInput{Bars: map[string]model.SelectionBar{"000001": bar}}
	e.processDay("2026-12-01", 0, input, true, map[string]bool{"000001": true})
	if e.buys != 1 || len(e.orders) != 2 {
		t.Fatalf("buys=%d orders=%d, want 1/2", e.buys, len(e.orders))
	}
	if e.orders[0].Shares != 100 || e.orders[0].Minute != "09:31" || e.orders[0].PlannedShares != 300 {
		t.Fatalf("first slice=%+v", e.orders[0])
	}
	if e.orders[1].Shares != 200 || e.orders[1].Minute != "10:00" {
		t.Fatalf("retry slice=%+v", e.orders[1])
	}
	pos := e.Positions["000001"]
	if pos == nil || pos.Shares != 300 || pos.Tranches != 1 {
		t.Fatalf("position=%+v, want 300 shares in one tranche", pos)
	}
	if e.orders[0].Fee < 5 || e.orders[1].Fee < 5 || math.Abs(e.orders[0].Fee+e.orders[1].Fee-e.feeTotal) > 1e-9 {
		t.Fatalf("partial fees=%v+%v total=%v, want independently charged min commission", e.orders[0].Fee, e.orders[1].Fee, e.feeTotal)
	}
	if e.unfilledShares != 0 || e.unfilledOrders != 0 {
		t.Fatalf("fully retried order should have no unfilled: %d/%d", e.unfilledShares, e.unfilledOrders)
	}
}

func TestCapacityImpactCostAndFeeDragSummary(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Size.InitialCapital = 100_000
	cfg.Fees.Slippage = 0.001
	cfg.Fees.ImpactCoef = 0.1
	cfg.Rules = []model.TradeActionRule{{
		ID: "entry", Action: "open",
		Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "pct_chg", Op: "gte", Value: 5.0},
		}},
		Size: &model.TradeSize{Type: "amount", Value: 2200}, // 200 shares after slippage
	}}
	plan := &backtestPlan{dates: []string{"2026-12-01"}, eligible: map[string]bool{"2026-12-01": true}}
	ir := model.StrategyIR{Version: 1, Logic: "and", Conditions: []model.StrategyCondition{
		{Field: model.FieldIsST, Op: "eq", Value: false},
	}}
	e := newBacktestEngine(1, ir, cfg, plan)
	bar := model.SelectionBar{
		Code: "000001", Name: "x", Board: "main", PreClose: 10,
		Open: 10.2, High: 10.6, Low: 10.1, Close: 10.5, Volume: 10000,
	}
	input := &SelectionInput{Bars: map[string]model.SelectionBar{"000001": bar}}
	e.processDay("2026-12-01", 0, input, true, nil)
	if e.buys != 1 || len(e.orders) != 1 {
		t.Fatalf("buys=%d orders=%d, want 1/1", e.buys, len(e.orders))
	}
	o := e.orders[0]
	if o.Shares != 200 || o.Price != 10.53 {
		t.Fatalf("impact fill order=%+v, want 200 shares @10.53", o)
	}
	wantSlip := math.Abs(o.Price-10.5) * float64(o.Shares)
	if math.Abs(o.SlippageCost-wantSlip) > 1e-9 || math.Abs(e.slippageCost-wantSlip) > 1e-9 {
		t.Fatalf("slippage cost order=%v engine=%v want=%v", o.SlippageCost, e.slippageCost, wantSlip)
	}
	summary := e.summary(plan)
	if math.Abs(summary.SlippageCost-wantSlip) > 1e-9 || math.Abs(summary.TotalFee-e.feeTotal) > 1e-9 {
		t.Fatalf("summary slippage=%v fee=%v", summary.SlippageCost, summary.TotalFee)
	}
	if math.Abs(summary.FeeDragPct-e.feeTotal/cfg.Size.InitialCapital*100) > 1e-9 {
		t.Fatalf("fee drag=%v", summary.FeeDragPct)
	}
}

func TestCapacitySellClearPartialByOrderShareCap(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Execution.MaxOrderShares = 300
	cfg.Rules = []model.TradeActionRule{{
		ID: "clear", Action: "clear", At: "close",
		Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "holding_days", Op: "gte", Value: 1.0},
		}},
	}}
	plan := &backtestPlan{
		dates: []string{"2026-12-01", "2026-12-02"}, eligible: map[string]bool{"2026-12-02": true},
	}
	e := newBacktestEngine(1, testBacktestIR(), cfg, plan)
	e.Positions["000001"] = &btPosition{
		Code: "000001", Name: "x", Board: "main", Shares: 1000, Cost: 10000, EntryCost: 10000,
		Tranches: 1, EntryIndex: 0, LastAddIndex: -1, LastPrice: 10,
		Lots: []btLot{{Date: "2026-12-01", Shares: 1000, Cost: 10000}},
	}
	input := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": {Code: "000001", Name: "x", Board: "main", PreClose: 10, Open: 10, High: 10.2, Low: 9.9, Close: 10, Volume: 10000},
	}}
	e.processDay("2026-12-02", 1, input, false, nil)
	if e.sells != 1 || len(e.orders) != 1 {
		t.Fatalf("sells=%d orders=%d, want 1/1", e.sells, len(e.orders))
	}
	o := e.orders[0]
	if o.Shares != 300 || o.PlannedShares != 1000 || o.UnfilledShares != 700 || o.UnfilledReason != "max_order_shares" {
		t.Fatalf("partial sell order=%+v, want 300/1000 unfilled 700 max_order_shares", o)
	}
	if e.Positions["000001"] == nil || e.Positions["000001"].Shares != 700 {
		t.Fatalf("remaining position=%+v, want 700 shares", e.Positions["000001"])
	}
	if len(e.trades) != 0 {
		t.Fatal("partial clear must not record a completed trade")
	}
}
