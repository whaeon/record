package service

import (
	"testing"

	"github.com/whaeon/record/internal/model"
)

func testBacktestIR() model.StrategyIR {
	return model.StrategyIR{Logic: "and", Conditions: []model.StrategyCondition{
		{Field: model.FieldPrevLimitUp, Op: "eq", Value: true},
		{Field: model.FieldBoard, Op: "in", Value: []any{"main"}},
		{Field: model.FieldClose, Op: "lte", Value: 25.0},
		{Field: model.FieldOpenPct, Op: "gt", Value: 3.0},
	}}
}

func testBar(code string, open, high, low, close, pre float64) model.SelectionBar {
	return model.SelectionBar{
		Code: code, Name: code, Board: "main", PrevLimitUp: true,
		Open: open, High: high, Low: low, Close: close, PreClose: pre,
		OpenPct: (open - pre) / pre * 100,
	}
}

func TestBacktestEngineEntryAddExit(t *testing.T) {
	plan := &backtestPlan{
		dates: []string{"2026-12-01", "2026-12-02", "2026-12-03"},
		eligible: map[string]bool{
			"2026-12-01": true,
		},
	}
	cfg := defaultBacktestConfig()
	cfg.Size.InitialCapital = 100_000
	engine := newBacktestEngine(1, testBacktestIR(), cfg, plan)

	day1 := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": testBar("000001", 10.4, 11, 10.3, 11, 10),
		"000002": testBar("000002", 11, 11, 11, 11, 10), // one-word, must not fill
	}}
	engine.processDay("2026-12-01", 0, day1, true)
	if engine.buys != 1 {
		t.Fatalf("buys=%d, want 1", engine.buys)
	}
	if engine.skipped["open_limit"] != 1 {
		t.Fatalf("open-limit skips=%d", engine.skipped["open_limit"])
	}
	if _, ok := engine.positions["000001"]; !ok {
		t.Fatal("position not opened")
	}
	if engine.positions["000001"].Shares != 3000 {
		t.Fatalf("first tranche shares=%d, want 3000", engine.positions["000001"].Shares)
	}

	day2 := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": testBar("000001", 11.5, 12.1, 11.4, 12.1, 11),
	}}
	engine.processDay("2026-12-02", 1, day2, false)
	if engine.adds != 1 || engine.positions["000001"].Tranches != 2 {
		t.Fatalf("adds=%d tranches=%d", engine.adds, engine.positions["000001"].Tranches)
	}
	if engine.positions["000001"].Shares <= 3000 {
		t.Fatalf("add did not increase shares: %d", engine.positions["000001"].Shares)
	}

	day3 := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": testBar("000001", 12.0, 12.2, 11.9, 12.0, 12.1),
	}}
	engine.processDay("2026-12-03", 2, day3, false)
	if engine.sells != 1 {
		t.Fatalf("sells=%d, want 1", engine.sells)
	}
	if len(engine.positions) != 0 {
		t.Fatalf("position not closed: %v", engine.positions)
	}
	engine.forceCloseLast(plan)
	engine.touchLastDaily()
	summary := engine.summary(plan)
	if summary.BuyCount != 1 || summary.AddCount != 1 || summary.SellCount != 1 {
		t.Fatalf("summary counts: %+v", summary)
	}
	if summary.TradeCount != 1 || summary.WinCount != 1 {
		t.Fatalf("trade stats: %+v", summary)
	}
	if summary.SealContinue1Total != 1 || summary.SealContinue1 != 1 {
		t.Fatalf("seal1: %+v", summary)
	}
	if summary.SealContinue2Total != 1 || summary.SealContinue2 != 0 {
		t.Fatalf("seal2: %+v", summary)
	}
}

func TestTradeRuleEvaluation(t *testing.T) {
	ctx := tradeContext{
		Price: 11, LimitPrice: 11, Open: 10.4, PrevClose: 10, PctChg: 10,
		HoldingDays: 1, Tranche: 1, Board: "main", OpenLimit: false,
		OneWord: false, TouchedLimit: true, PrevSealed: true,
	}
	cases := []struct {
		name string
		rule model.TradeRule
		want bool
	}{
		{"empty", model.TradeRule{}, true},
		{"and true", model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "holding_days", Op: "eq", Value: 1.0},
			{Field: "prev_sealed", Op: "eq", Value: true},
		}}, true},
		{"or true", model.TradeRule{Logic: "or", Conditions: []model.TradeCondition{
			{Field: "holding_days", Op: "eq", Value: 2.0},
			{Field: "board", Op: "eq", Value: "main"},
		}}, true},
		{"and false", model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "open_limit", Op: "eq", Value: true},
			{Field: "holding_days", Op: "gte", Value: 1.0},
		}}, false},
		{"between", model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "pct_chg", Op: "between", Value: []any{5.0, 15.0}},
		}}, true},
	}
	for _, c := range cases {
		if got := evalTradeRule(c.rule, ctx); got != c.want {
			t.Fatalf("%s: got %v", c.name, got)
		}
	}
}

func TestLimitPriceAndFill(t *testing.T) {
	up, down, ok := limitPrices(10, limitRatioOn("main", false, "2026-12-11"))
	if !ok || up != 11 || down != 9 {
		t.Fatalf("limit=%v/%v ok=%v", up, down, ok)
	}
	if !fillableSeal(model.SelectionBar{Board: "main", PreClose: 10, Open: 10.4, High: 11, Low: 10.3, Close: 11}, 11) {
		t.Fatal("touch from below should fill")
	}
	if fillableSeal(model.SelectionBar{Board: "main", PreClose: 10, Open: 11, High: 11, Low: 10.5, Close: 11}, 11) {
		t.Fatal("open at limit must not fill")
	}
	oneWord := model.SelectionBar{Board: "main", PreClose: 10, Open: 11, High: 11, Low: 11, Close: 11}
	if fillableSeal(oneWord, 11) {
		t.Fatal("one-word must not fill")
	}
	// 主板 ST：2026-07-06 前 5%，之后 10%。
	stBefore, _, _ := limitPrices(10, limitRatioOn("main", true, "2026-07-05"))
	if stBefore != 10.5 {
		t.Fatalf("ST limit before cutover=%v, want 10.5", stBefore)
	}
	stAfter, _, _ := limitPrices(10, limitRatioOn("main", true, "2026-07-06"))
	if stAfter != 11 {
		t.Fatalf("ST limit after cutover=%v, want 11", stAfter)
	}
}

func TestFromOpenPctEvaluation(t *testing.T) {
	bar := model.SelectionBar{Open: 10, PreClose: 9.5, High: 11, Low: 9.8, Close: 10.5}
	rule := model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
		{Field: "from_open_pct", Op: "gte", Value: 5.0},
	}}
	if !evalTradeRule(rule, entryContext(bar, 10.5, 11, 9)) {
		t.Fatal("entry context should match 5% above open")
	}
	if evalTradeRule(rule, entryContext(bar, 10.4, 11, 9)) {
		t.Fatal("entry context should not match below 5% above open")
	}
	pos := &btPosition{Code: "000001", Shares: 100, Cost: 1000, Tranches: 1}
	if !evalTradeRule(rule, (&backtestEngine{}).contextFor(pos, bar, 10.5, 1)) {
		t.Fatal("position context should match 5% above open")
	}
}
