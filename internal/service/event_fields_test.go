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
