package service

import (
	"math"
	"testing"

	"github.com/whaeon/record/internal/model"
)

func maReq(field, op string, window, window2 int, value any) model.StrategyIR {
	return model.StrategyIR{Version: 1, Logic: "and", Conditions: []model.StrategyCondition{
		{Field: field, Op: op, Window: window, Window2: window2, Value: value},
	}}
}

func TestSelectionMAFields(t *testing.T) {
	bar := model.SelectionBar{
		Code: "000001", Board: "main", Close: 10, PreClose: 10,
		MAWindows: map[int]model.MASnapshot{
			5:  {BaseSum: 40, PrevMA: 9, HasPrev: true},
			10: {BaseSum: 100, PrevMA: 11, HasPrev: true},
			20: {BaseSum: 180, PrevMA: 10, HasPrev: true},
		},
	}
	if ok, _ := EvaluateIR(maReq("close_vs_ma_pct", "gte", 5, 0, 0.0), bar); !ok {
		t.Fatal("close_vs_ma_pct >= 0 should pass at MA5=10")
	}
	if ok, _ := EvaluateIR(maReq("close_vs_ma_pct", "gt", 5, 0, 0.0), bar); ok {
		t.Fatal("close_vs_ma_pct > 0 should fail at MA5=10")
	}
	if ok, _ := EvaluateIR(maReq("ma_compare_pct", "lt", 5, 10, 0.0), bar); !ok {
		t.Fatal("ma_compare_pct 5v10 should be negative")
	}
	if ok, _ := EvaluateIR(maReq("ma_compare_pct", "gt", 5, 20, 0.0), bar); !ok {
		t.Fatal("ma_compare_pct 5v20 should be positive")
	}

	// Missing period data fails as missing.
	ok, res := EvaluateIR(maReq("close_vs_ma_pct", "lt", 60, 0, 0.0), bar)
	if ok || len(res) != 1 || !res[0].Missing {
		t.Fatalf("missing MA period should fail missing: ok=%v res=%+v", ok, res)
	}
	// window2 surfaces in evidence.
	ok, res = EvaluateIR(maReq("ma_compare_pct", "lt", 5, 10, 0.0), bar)
	if !ok || res[0].Window != 5 || res[0].Window2 != 10 || math.Abs(res[0].Actual.(float64)-(-100.0/11.0)) > 1e-6 {
		t.Fatalf("window2 evidence: ok=%v res=%+v", ok, res[0])
	}

	// Funnel steps carry a server-rendered Chinese explanation for the UI.
	steps := evaluateFunnel(maReq("ma_compare_pct", "gt", 5, 10, 0.0), map[string]model.SelectionBar{"000001": bar})
	if len(steps) != 1 || steps[0].Explain != "5日线相对10日线(%) > 0" || steps[0].Window != 5 || steps[0].Window2 != 10 {
		t.Fatalf("funnel explain/window2: %+v", steps)
	}
}

func TestSelectionMACrossFields(t *testing.T) {
	crossUp := model.SelectionBar{
		Code: "000001", Board: "main", Close: 10.5, PreClose: 9,
		MAWindows: map[int]model.MASnapshot{5: {BaseSum: 40, PrevMA: 9, HasPrev: true}},
	}
	if ok, _ := EvaluateIR(maReq("price_cross_up_ma", "eq", 5, 0, true), crossUp); !ok {
		t.Fatal("price_cross_up_ma should pass")
	}
	if ok, _ := EvaluateIR(maReq("price_cross_down_ma", "eq", 5, 0, true), crossUp); ok {
		t.Fatal("price_cross_down_ma should not pass on up-cross")
	}
	crossDown := model.SelectionBar{
		Code: "000001", Board: "main", Close: 9.5, PreClose: 11,
		MAWindows: map[int]model.MASnapshot{5: {BaseSum: 40, PrevMA: 11, HasPrev: true}},
	}
	if ok, _ := EvaluateIR(maReq("price_cross_down_ma", "eq", 5, 0, true), crossDown); !ok {
		t.Fatal("price_cross_down_ma should pass")
	}

	maUp := model.SelectionBar{
		Code: "000001", Board: "main", Close: 10, PreClose: 10,
		MAWindows: map[int]model.MASnapshot{
			5:  {BaseSum: 55, PrevMA: 10, HasPrev: true},
			10: {BaseSum: 110, PrevMA: 11, HasPrev: true},
		},
	}
	if ok, _ := EvaluateIR(maReq("ma_cross_up", "eq", 5, 10, true), maUp); !ok {
		t.Fatal("ma_cross_up should pass")
	}
	if ok, _ := EvaluateIR(maReq("ma_cross_down", "eq", 5, 10, true), maUp); ok {
		t.Fatal("ma_cross_down should not pass on golden cross")
	}
	maDown := model.SelectionBar{
		Code: "000001", Board: "main", Close: 10, PreClose: 10,
		MAWindows: map[int]model.MASnapshot{
			5:  {BaseSum: 40, PrevMA: 12, HasPrev: true},
			10: {BaseSum: 110, PrevMA: 11, HasPrev: true},
		},
	}
	if ok, _ := EvaluateIR(maReq("ma_cross_down", "eq", 5, 10, true), maDown); !ok {
		t.Fatal("ma_cross_down should pass")
	}

	// Cross requires previous-day MA data.
	noPrev := model.SelectionBar{
		Code: "000001", Board: "main", Close: 10.5, PreClose: 9,
		MAWindows: map[int]model.MASnapshot{5: {BaseSum: 40}},
	}
	ok, res := EvaluateIR(maReq("price_cross_up_ma", "eq", 5, 0, true), noPrev)
	if ok || len(res) != 1 || !res[0].Missing {
		t.Fatalf("cross without HasPrev should be missing: ok=%v res=%+v", ok, res)
	}
}

func TestMATradeRuleContext(t *testing.T) {
	cfg := defaultBacktestConfig()
	e := newBacktestEngine(1, model.StrategyIR{}, cfg, &backtestPlan{})
	bar := model.SelectionBar{
		Code: "000001", Board: "main", PreClose: 10, Open: 10.5, High: 11, Low: 9.5, Close: 10.5,
		MAWindows: map[int]model.MASnapshot{
			5:  {BaseSum: 40, PrevMA: 9, HasPrev: true},
			10: {BaseSum: 100, PrevMA: 11, HasPrev: true},
		},
	}
	pos := &btPosition{Code: "000001", Shares: 100, Cost: 1000, EntryCost: 1000, Tranches: 1, EntryIndex: 0}
	rule := model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
		{Field: "close_vs_ma_pct", Op: "lt", Window: 5, Value: 0.0},
		{Field: "price_cross_up_ma", Op: "eq", Window: 5, Value: true},
	}}
	// Price 9.5 is below MA5 ~9.9; previous close 10 > PrevMA 9 so
	// price_cross_up_ma is false here, but the derivative fields must be wired.
	ctx := e.contextFor(pos, bar, 9.5, 1)
	if ok, _ := conditionNumber(t, ctx, "close_vs_ma_pct", 5, 0); !ok {
		t.Fatal("contextFor close_vs_ma_pct missing")
	}
	if !evalTradeRule(model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
		{Field: "close_vs_ma_pct", Op: "lt", Window: 5, Value: 0.0},
	}}, ctx) {
		t.Fatal("contextFor close vs MA lt 0 should match at 9.5")
	}
	if evalTradeRule(rule, ctx) {
		t.Fatal("price cross up should be false when previous close above PrevMA")
	}
	crossCtx := e.contextFor(pos, model.SelectionBar{
		Code: "000001", Board: "main", PreClose: 9, Open: 10.5, High: 11, Low: 9.5, Close: 10.5,
		MAWindows: bar.MAWindows,
	}, 10.5, 1)
	if !evalTradeRule(model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
		{Field: "price_cross_up_ma", Op: "eq", Window: 5, Value: true},
	}}, crossCtx) {
		t.Fatal("contextFor price cross up should match")
	}
	entryCtx := e.entryTradeContext(bar, 9.5, 11, 9)
	if !evalTradeRule(model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
		{Field: "ma_compare_pct", Op: "lt", Window: 5, Window2: 10, Value: 0.0},
	}}, entryCtx) {
		t.Fatal("entryTradeContext ma_compare_pct lt 0 should match")
	}
}

func conditionNumber(t *testing.T, ctx tradeContext, field string, window, window2 int) (bool, bool) {
	t.Helper()
	v, ok := (tradeConditionContext{c: ctx}).Number(field, window, window2)
	return ok && !math.IsNaN(v), ok
}

func TestPriceCandidatesIncludeMAThresholds(t *testing.T) {
	bar := model.SelectionBar{
		PreClose: 10, Open: 10.2, High: 10.8, Low: 9.5, Close: 10.5,
		MAWindows: map[int]model.MASnapshot{
			5:  {BaseSum: 40, PrevMA: 9, HasPrev: true},
			10: {BaseSum: 100, PrevMA: 11, HasPrev: true},
		},
	}
	rule := model.TradeRule{Conditions: []model.TradeCondition{
		{Field: "close_vs_ma_pct", Op: "lt", Window: 5, Value: 0.0},
		{Field: "ma_compare_pct", Op: "gt", Window: 5, Window2: 10, Value: 0.0},
	}}
	got := priceCandidates(rule, model.StrategyIR{}, bar, 11, 9)
	foundPrice, foundCompare := false, false
	for _, p := range got {
		if math.Abs(p-10) < 1e-9 {
			foundPrice = true
		}
		if math.Abs(p-20) < 1e-9 {
			foundCompare = true
		}
	}
	if !foundPrice || !foundCompare {
		t.Fatalf("MA thresholds missing from candidates: %v", got)
	}

	// Non-zero thresholds are reverse-solved too.
	thr := model.TradeRule{Conditions: []model.TradeCondition{
		{Field: "close_vs_ma_pct", Op: "gte", Window: 5, Value: 2.0},
		{Field: "ma_compare_pct", Op: "gte", Window: 5, Window2: 10, Value: 1.0},
	}}
	got2 := priceCandidates(thr, model.StrategyIR{}, bar, 11, 9)
	// F(p)=((4p-40)/(40+p))*100=2 -> p=40*1.02/(4-0.02)
	wantClose := roundPrice(40 * 1.02 / (4 - 0.02))
	// Ms/Ml=((40+p)/5) / ((100+p)/10)=1.01 -> p=(1.01*5*100-10*40)/(10-1.01*5)
	wantCompare := roundPrice((1.01*5*100 - 10*40) / (10 - 1.01*5))
	hasClose, hasCompare := false, false
	for _, p := range got2 {
		if math.Abs(p-wantClose) < 1e-9 {
			hasClose = true
		}
		if math.Abs(p-wantCompare) < 1e-9 {
			hasCompare = true
		}
	}
	if !hasClose || !hasCompare {
		t.Fatalf("non-zero MA thresholds missing: want %v/%v got %v", wantClose, wantCompare, got2)
	}
}
