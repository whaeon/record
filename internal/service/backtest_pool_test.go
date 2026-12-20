package service

import (
	"testing"

	"github.com/whaeon/record/internal/model"
)

func TestBacktestEntriesOnlyUseHitPool(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Size.InitialCapital = 100_000
	plan := &backtestPlan{
		dates:    []string{"2026-12-01"},
		eligible: map[string]bool{"2026-12-01": true},
	}
	// This IR intentionally matches none of the bars below; candidate
	// membership comes exclusively from the day's hit pool.
	ir := model.StrategyIR{Version: 1, Logic: "and", Conditions: []model.StrategyCondition{
		{Field: model.FieldIsST, Op: "eq", Value: true},
	}}
	e := newBacktestEngine(1, ir, cfg, plan)
	input := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": testBar("000001", 10.4, 11, 10.3, 11, 10),
		"000002": testBar("000002", 10.4, 11, 10.3, 11, 10),
	}}
	pool := map[string]bool{"000001": true}
	e.processDay("2026-12-01", 0, input, true, pool)
	if e.signals != 1 {
		t.Fatalf("signals = %d, want 1 (only hit pool candidate)", e.signals)
	}
	if e.buys != 1 {
		t.Fatalf("buys = %d, want 1", e.buys)
	}
	if _, ok := e.positions["000001"]; !ok {
		t.Fatal("pooled stock should be opened even though strategy IR was not re-evaluated")
	}
	if _, ok := e.positions["000002"]; ok {
		t.Fatal("non-pooled stock must not be opened")
	}
}

func TestBacktestMinuteLoaderOnlyRunsForHitPool(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Execution.Level = "minute"
	cfg.Size.InitialCapital = 100_000
	plan := &backtestPlan{
		dates:    []string{"2026-12-01"},
		eligible: map[string]bool{"2026-12-01": true},
	}
	e := newBacktestEngine(1, model.StrategyIR{}, cfg, plan)
	loaded := make([]string, 0)
	minutes := []model.MinuteBar{
		{TS: "09:30", Open: 10.4, High: 11, Low: 10.3, Close: 10.9, Volume: 100},
	}
	e.minuteLoader = func(code string) ([]model.MinuteBar, bool) {
		loaded = append(loaded, code)
		return minutes, true
	}
	input := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": testBar("000001", 10.4, 11, 10.3, 11, 10),
		"000002": testBar("000002", 10.4, 11, 10.3, 11, 10),
	}}
	e.processDay("2026-12-01", 0, input, true, map[string]bool{"000001": true})
	if e.buys != 1 || len(e.orders) != 1 {
		t.Fatalf("buys=%d orders=%d, want 1/1", e.buys, len(e.orders))
	}
	if len(loaded) != 1 || loaded[0] != "000001" {
		t.Fatalf("minute loader called for %v, want only hit-pool code 000001", loaded)
	}
}

func TestBacktestEmptyHitPoolSkipsEntryAndMinuteLoading(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Execution.Level = "minute"
	cfg.Size.InitialCapital = 100_000
	plan := &backtestPlan{
		dates:    []string{"2026-12-01"},
		eligible: map[string]bool{"2026-12-01": true},
	}
	e := newBacktestEngine(1, testBacktestIR(), cfg, plan)
	loaded := false
	e.minuteLoader = func(string) ([]model.MinuteBar, bool) {
		loaded = true
		return []model.MinuteBar{{TS: "09:30", Open: 10.4, High: 11, Low: 10.3, Close: 10.9}}, true
	}
	input := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": testBar("000001", 10.4, 11, 10.3, 11, 10),
	}}
	// Non-nil empty map is a valid zero-hit snapshot.
	e.processDay("2026-12-01", 0, input, true, map[string]bool{})
	if e.signals != 0 || e.buys != 0 {
		t.Fatalf("signals=%d buys=%d, want 0/0 for zero-hit snapshot", e.signals, e.buys)
	}
	if loaded {
		t.Fatal("minute loader must not run for an empty hit pool")
	}
}
