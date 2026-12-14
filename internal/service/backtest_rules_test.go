package service

import (
	"testing"

	"github.com/whaeon/record/internal/model"
)

func TestNormalizeV1Migration(t *testing.T) {
	cfg := model.BacktestConfig{
		Version: 1,
		Entry: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "consecutive_count", Op: "lte", Value: 2.0},
		}},
		Add: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "holding_days", Op: "eq", Value: 1.0},
		}},
		Exit: []model.TradeRule{
			{At: "open", Logic: "and", Conditions: []model.TradeCondition{
				{Field: "holding_days", Op: "gte", Value: 2.0},
			}},
			{At: "close", Logic: "and", Conditions: []model.TradeCondition{
				{Field: "sealed", Op: "eq", Value: false},
			}},
		},
	}
	got := normalizeBacktestConfig(cfg)
	if got.Version != 2 {
		t.Fatalf("version = %d, want 2", got.Version)
	}
	if len(got.Rules) != 4 {
		t.Fatalf("rules = %d, want 4", len(got.Rules))
	}
	wantActions := []string{"open", "add", "clear", "clear"}
	wantAt := []string{"", "", "open", "close"}
	for i, r := range got.Rules {
		if r.Action != wantActions[i] || r.At != wantAt[i] {
			t.Fatalf("rule %d = %s/%s, want %s/%s", i, r.Action, r.At, wantActions[i], wantAt[i])
		}
	}
	// The v1 engine always filled at the limit-up price; migration makes it
	// explicit for entry and add.
	for _, i := range []int{0, 1} {
		found := false
		for _, c := range got.Rules[i].Trigger.Conditions {
			if c.Field == "at_limit_up" && c.Value == true {
				found = true
			}
		}
		if !found {
			t.Fatalf("rule %d missing at_limit_up condition", i)
		}
	}
	if len(got.Entry.Conditions) != 0 || len(got.Add.Conditions) != 0 || len(got.Exit) != 0 {
		t.Fatal("legacy fields must be cleared after migration")
	}
}

func TestPriceCandidatesFromConditions(t *testing.T) {
	bar := model.SelectionBar{PreClose: 10, Open: 10.5, High: 11, Low: 10.2, Close: 10.8}
	rule := model.TradeRule{Conditions: []model.TradeCondition{
		{Field: "pct_chg", Op: "gte", Value: 5.0},
		{Field: "dist_to_down_pct", Op: "lte", Value: 3.0},
	}}
	got := priceCandidates(rule, model.StrategyIR{}, bar, 11, 9)
	foundPct, foundDist := false, false
	for _, p := range got {
		if p == 10.5 {
			foundPct = true
		}
		// dist_to_down_pct <= 3 → price <= down + 0.3 = 9.3
		if p == 9.3 {
			foundDist = true
		}
	}
	if !foundPct || !foundDist {
		t.Fatalf("candidates missing thresholds: %v", got)
	}
}

func TestSellSharesFIFO(t *testing.T) {
	e := newBacktestEngine(1, model.StrategyIR{}, defaultBacktestConfig(), &backtestPlan{
		dates: []string{"2026-12-09", "2026-12-10", "2026-12-11"},
	})
	pos := &btPosition{
		Code: "000001", Name: "x", Shares: 300, Cost: 3000, EntryCost: 3000,
		Tranches: 1, EntryIndex: 0,
		Lots: []btLot{
			{Date: "2026-12-09", Shares: 100, Cost: 1000},
			{Date: "2026-12-10", Shares: 200, Cost: 2000},
		},
	}
	e.positions[pos.Code] = pos
	e.sellShares(pos, "2026-12-11", 12, 150, "reduce", "tp")

	if pos.Shares != 150 {
		t.Fatalf("remaining shares = %d, want 150", pos.Shares)
	}
	if pos.Cost != 1500 {
		t.Fatalf("remaining cost = %v, want 1500", pos.Cost)
	}
	if len(pos.Lots) != 1 || pos.Lots[0].Shares != 150 || pos.Lots[0].Date != "2026-12-10" {
		t.Fatalf("lots after FIFO = %+v", pos.Lots)
	}
	if len(e.orders) != 1 || e.orders[0].Side != "reduce" || e.orders[0].Shares != 150 {
		t.Fatalf("order = %+v", e.orders)
	}
	if len(e.trades) != 0 {
		t.Fatal("partial sale must not record a completed trade")
	}
}

func TestGroupOrderClearBeforeAdd(t *testing.T) {
	plan := &backtestPlan{dates: []string{"2026-12-10", "2026-12-11"}}
	cfg := defaultBacktestConfig()
	cfg.Rules = []model.TradeActionRule{
		{ID: "add", Action: "add", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "holding_days", Op: "gte", Value: 1.0},
		}}},
		{ID: "exit", Action: "clear", At: "close", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "holding_days", Op: "gte", Value: 1.0},
		}}},
	}
	e := newBacktestEngine(1, model.StrategyIR{}, cfg, plan)
	e.positions["000001"] = &btPosition{
		Code: "000001", Name: "x", Shares: 100, Cost: 1000, EntryCost: 1000,
		Tranches: 1, EntryIndex: 0, LastAddIndex: -1,
		Lots: []btLot{{Date: "2026-12-10", Shares: 100, Cost: 1000}},
	}
	input := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": {Code: "000001", Board: "main", PreClose: 10, Open: 10.5, High: 10.8, Low: 10.4, Close: 10.6},
	}}
	e.processDay("2026-12-11", 1, input, false)
	if e.adds != 0 {
		t.Fatalf("adds = %d, want 0 (clear has higher priority)", e.adds)
	}
	if _, ok := e.positions["000001"]; ok {
		t.Fatal("position should be cleared")
	}
}
