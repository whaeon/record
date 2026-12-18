package service

import (
	"math"
	"testing"

	"github.com/whaeon/record/internal/model"
)

func TestSelectionTotalMktcap(t *testing.T) {
	bar := model.SelectionBar{Code: "000001", Board: "main", Close: 10, PreClose: 10}
	ir := model.StrategyIR{Version: 1, Logic: "and", Conditions: []model.StrategyCondition{
		{Field: "total_mktcap", Op: "lte", Value: 300.0},
	}}
	ok, res := EvaluateIR(ir, bar)
	if ok || len(res) != 1 || !res[0].Missing {
		t.Fatalf("missing total mktcap should fail missing: ok=%v res=%+v", ok, res)
	}
	bar.TotalMktcap = ptrF(300 * yi)
	ok, res = EvaluateIR(ir, bar)
	if !ok || res[0].Missing || math.Abs(res[0].Actual.(float64)-300) > 1e-9 {
		t.Fatalf("total mktcap = 300亿 should pass: ok=%v res=%+v", ok, res)
	}
	bar.TotalMktcap = ptrF(301 * yi)
	if ok, _ := EvaluateIR(ir, bar); ok {
		t.Fatal("total mktcap 301亿 should fail lte 300")
	}
}

func TestSelectionLimitEventWindows(t *testing.T) {
	bar := model.SelectionBar{
		Code: "000001", Board: "main",
		LimitEvents: map[int]model.LimitEventSnapshot{
			6:  {Complete: true, HadConsecutiveBoard: true},
			15: {Complete: true, HadLimitDown: true},
			20: {Complete: false},
		},
	}
	if ok, _ := EvaluateIR(irField("had_consecutive_board", "eq", 6, true), bar); !ok {
		t.Fatal("window 6 had_consecutive should pass")
	}
	if ok, _ := EvaluateIR(irField("had_consecutive_board", "eq", 15, true), bar); ok {
		t.Fatal("window 15 had_consecutive should be false")
	}
	if ok, _ := EvaluateIR(irField("had_consecutive_board", "eq", 15, false), bar); !ok {
		t.Fatal("complete window 15 with no consecutive should be false, so eq false passes")
	}
	ok, res := EvaluateIR(irField("had_consecutive_board", "eq", 20, true), bar)
	if ok || len(res) != 1 || !res[0].Missing {
		t.Fatalf("incomplete window unmatched should be missing: ok=%v res=%+v", ok, res)
	}
	if ok, _ := EvaluateIR(irField("had_limit_down", "eq", 15, true), bar); !ok {
		t.Fatal("window 15 had_limit_down should pass")
	}
	if ok, _ := EvaluateIR(irField("had_limit_down", "eq", 6, true), bar); ok {
		t.Fatal("window 6 had_limit_down should be false")
	}
}

func irField(field, op string, window int, value any) model.StrategyIR {
	return model.StrategyIR{Version: 1, Logic: "and", Conditions: []model.StrategyCondition{
		{Field: field, Op: op, Window: window, Value: value},
	}}
}

func TestTotalMktcapTradeContext(t *testing.T) {
	e := newBacktestEngine(1, model.StrategyIR{}, defaultBacktestConfig(), &backtestPlan{})
	bar := model.SelectionBar{
		Code: "000001", Board: "main", Close: 10, PreClose: 10,
		Open: 10, High: 11, Low: 9.5,
		TotalMktcap: ptrF(100 * yi),
	}
	pos := &btPosition{Code: "000001", Shares: 100, Cost: 1000, EntryCost: 1000, Tranches: 1, EntryIndex: 0}
	ctx := e.contextFor(pos, bar, 20, 1) // price doubles -> total mktcap = 200亿
	if ctx.TotalMktcap != 200 {
		t.Fatalf("contextFor total mktcap = %v, want 200", ctx.TotalMktcap)
	}
	entry := e.entryTradeContext(bar, 20, 22, 8)
	if entry.TotalMktcap != 200 {
		t.Fatalf("entryTradeContext total mktcap = %v, want 200", entry.TotalMktcap)
	}
	rule := model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
		{Field: "total_mktcap", Op: "gte", Value: 150.0},
	}}
	if !evalTradeRule(rule, entry) {
		t.Fatal("total_mktcap >= 150 should match at scaled price")
	}
}

func TestFreeFloatTurnoverPctAndTradeContext(t *testing.T) {
	got, ok := freeFloatTurnoverPct(1_000_000, 50_000_000)
	if !ok || math.Abs(got-2) > 1e-9 {
		t.Fatalf("freeFloatTurnoverPct = %v, %v; want 2, true", got, ok)
	}
	if _, ok := freeFloatTurnoverPct(1_000_000, 0); ok {
		t.Fatal("zero free-float shares must be missing")
	}

	e := newBacktestEngine(1, model.StrategyIR{}, defaultBacktestConfig(), &backtestPlan{})
	bar := model.SelectionBar{
		Code: "000001", Board: "main", Close: 10, PreClose: 10,
		Open: 10, High: 11, Low: 9.5,
		FreeFloatTurnover: ptrF(4.2),
	}
	pos := &btPosition{Code: "000001", Shares: 100, Cost: 1000, EntryCost: 1000, Tranches: 1, EntryIndex: 0}
	rule := model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
		{Field: "free_float_turnover", Op: "gte", Value: 4.0},
	}}
	if !evalTradeRule(rule, e.contextFor(pos, bar, 10, 1)) {
		t.Fatal("contextFor free_float_turnover >= 4 should match")
	}
	if !evalTradeRule(rule, e.entryTradeContext(bar, 10, 11, 9)) {
		t.Fatal("entryTradeContext free_float_turnover >= 4 should match")
	}
	missing := bar
	missing.FreeFloatTurnover = nil
	ctx := tradeConditionContext{c: e.contextFor(pos, missing, 10, 1)}
	if _, ok := ctx.Number("free_float_turnover", 0, 0); ok {
		t.Fatal("missing free_float_turnover must be marked missing")
	}
	if evalTradeRule(rule, ctx.c) {
		t.Fatal("missing free_float_turnover condition must not match")
	}
}

func TestMinuteFreeFloatTurnoverCumulative(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Execution.Level = "minute"
	ir := model.StrategyIR{Version: 1, Logic: "and", Conditions: []model.StrategyCondition{
		{Field: model.FieldIsST, Op: "eq", Value: false},
	}}
	e := newBacktestEngine(1, ir, cfg, &backtestPlan{})
	// Daily turnover is intentionally 100% to prove minute path ignores it.
	bar := model.SelectionBar{
		Code: "000001", Board: "main", PreClose: 10, Open: 10.1, High: 10.6, Low: 10, Close: 10.5,
		FreeFloatShares: 1000, FreeFloatTurnover: ptrF(100),
	}
	minutes := []model.MinuteBar{
		{TS: "09:30", Open: 10.1, High: 10.2, Low: 10.0, Close: 10.1, Volume: 100},  // 10%
		{TS: "10:00", Open: 10.15, High: 10.3, Low: 10.1, Close: 10.2, Volume: 300}, // 40%
		{TS: "14:00", Open: 10.25, High: 10.4, Low: 10.2, Close: 10.3, Volume: 600}, // 100%
	}
	e.minuteLoader = func(string) ([]model.MinuteBar, bool) { return minutes, true }
	entryRule := model.TradeActionRule{Action: "open", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
		{Field: "free_float_turnover", Op: "gte", Value: 30.0},
	}}}
	price, idx, ok, degraded := e.minuteFill(nil, bar, 0, entryRule, 11, 9, true)
	if degraded || !ok || price != 10.2 || idx != 1 {
		t.Fatalf("entry minute turnover = %v/%d/%v/%v, want 10.2/1/true/false", price, idx, ok, degraded)
	}

	// At open only the first-minute cumulative volume is visible (10% < 20%).
	openFail := entryRule
	openFail.At = "open"
	openFail.Trigger.Conditions[0].Value = 20.0
	if _, _, ok, _ := e.minuteFill(nil, bar, 0, openFail, 11, 9, true); ok {
		t.Fatal("at=open must not see future minute volume")
	}
	openPass := openFail
	openPass.Trigger.Conditions[0].Value = 10.0
	price, idx, ok, _ = e.minuteFill(nil, bar, 0, openPass, 11, 9, true)
	if !ok || price != 10.1 || idx != 0 {
		t.Fatalf("at=open cumulative turnover = %v/%d/%v, want 10.1/0/true", price, idx, ok)
	}

	// At close all minutes are accumulated (100% >= 99%).
	closeRule := entryRule
	closeRule.At = "close"
	closeRule.Trigger.Conditions[0].Value = 99.0
	price, idx, ok, _ = e.minuteFill(nil, bar, 0, closeRule, 11, 9, true)
	if !ok || price != 10.3 || idx != 2 {
		t.Fatalf("at=close cumulative turnover = %v/%d/%v, want 10.3/2/true", price, idx, ok)
	}

	// Add/reduce/clear path also uses cumulative turnover.
	pos := &btPosition{Code: "000001", Shares: 100, Cost: 1000, EntryCost: 1000, Tranches: 1, EntryIndex: 0}
	addRule := model.TradeActionRule{Action: "add", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
		{Field: "free_float_turnover", Op: "gte", Value: 35.0},
	}}}
	price, idx, ok, degraded = e.minuteFill(pos, bar, 1, addRule, 11, 9, false)
	if degraded || !ok || price != 10.2 || idx != 1 {
		t.Fatalf("add minute turnover = %v/%d/%v/%v, want 10.2/1/true/false", price, idx, ok, degraded)
	}
}
