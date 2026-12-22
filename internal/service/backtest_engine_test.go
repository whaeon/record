package service

import (
	"math"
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
	engine.processDay("2026-12-01", 0, day1, true, nil)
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
	engine.processDay("2026-12-02", 1, day2, false, nil)
	if engine.adds != 1 || engine.positions["000001"].Tranches != 2 {
		t.Fatalf("adds=%d tranches=%d", engine.adds, engine.positions["000001"].Tranches)
	}
	if engine.positions["000001"].Shares <= 3000 {
		t.Fatalf("add did not increase shares: %d", engine.positions["000001"].Shares)
	}

	day3 := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": testBar("000001", 12.0, 12.2, 11.9, 12.0, 12.1),
	}}
	engine.processDay("2026-12-03", 2, day3, false, nil)
	if engine.sells != 1 {
		t.Fatalf("sells=%d, want 1", engine.sells)
	}
	if len(engine.positions) != 0 {
		t.Fatalf("position not closed: %v", engine.positions)
	}
	var clearOrder *model.BacktestOrder
	for i := range engine.orders {
		if engine.orders[i].Side == "clear" {
			clearOrder = &engine.orders[i]
		}
	}
	if clearOrder == nil || clearOrder.PnLRate == nil || len(engine.trades) != 1 {
		t.Fatalf("clear order rate missing: order=%+v trades=%+v", clearOrder, engine.trades)
	}
	if math.Abs(*clearOrder.PnLRate-engine.trades[0].Return) > 1e-9 {
		t.Fatalf("clear order rate=%v, trade return=%v", *clearOrder.PnLRate, engine.trades[0].Return)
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

func TestComputeStrategySealRate(t *testing.T) {
	ir := model.StrategyIR{Version: 1, Logic: "and", Conditions: []model.StrategyCondition{
		{Field: model.FieldIsST, Op: "eq", Value: false},
	}}
	input := &SelectionInput{Bars: map[string]model.SelectionBar{
		"a": {Code: "a", IsLimitUp: true},
		"b": {Code: "b", IsFailedLimit: true},
		"c": {Code: "c", IsST: true, IsLimitUp: true},
	}}
	got := computeStrategySealRate(ir, input)
	if !got.Known || got.Rate != 50 {
		t.Fatalf("seal rate = %+v, want 50 known", got)
	}
	if res := computeStrategySealRate(ir, &SelectionInput{Bars: map[string]model.SelectionBar{}}); res.Known {
		t.Fatalf("empty day should be missing: %+v", res)
	}
	noTouch := &SelectionInput{Bars: map[string]model.SelectionBar{"a": {Code: "a"}}}
	if res := computeStrategySealRate(ir, noTouch); res.Known {
		t.Fatalf("no touch day should be missing: %+v", res)
	}
}

func TestPrevStrategySealRateRule(t *testing.T) {
	ir := model.StrategyIR{Version: 1, Logic: "and", Conditions: []model.StrategyCondition{
		{Field: model.FieldIsST, Op: "eq", Value: false},
	}}
	cfg := defaultBacktestConfig()
	cfg.Size.InitialCapital = 100_000
	cfg.Rules = []model.TradeActionRule{
		{ID: "entry", Action: "open", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "prev_strategy_seal_rate", Op: "gte", Value: 60.0},
			{Field: "at_limit_up", Op: "eq", Value: true},
		}}},
	}
	plan := &backtestPlan{dates: []string{"2026-12-01", "2026-12-02"}, eligible: map[string]bool{"2026-12-01": true}}
	input := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": testBar("000001", 10.4, 11, 10.3, 11, 10),
	}}
	e := newBacktestEngine(1, ir, cfg, plan)
	e.prevStrategySealRate, e.hasPrevStrategySeal = 50, true
	e.processDay("2026-12-01", 0, input, true, nil)
	if e.buys != 0 {
		t.Fatalf("below threshold buys = %d, want 0", e.buys)
	}
	e.hasPrevStrategySeal = false
	e.processDay("2026-12-01", 0, input, true, nil)
	if e.buys != 0 {
		t.Fatalf("missing previous seal rate buys = %d, want 0", e.buys)
	}
	e.prevStrategySealRate, e.hasPrevStrategySeal = 60, true
	e.processDay("2026-12-01", 0, input, true, nil)
	if e.buys != 1 {
		t.Fatalf("at threshold buys = %d, want 1", e.buys)
	}
}

func TestPrevStrategySealRateGateCanReduce(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Rules = []model.TradeActionRule{
		{ID: "reduce", Action: "reduce", Fraction: 0.5, Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "prev_strategy_seal_rate", Op: "lt", Value: 40.0},
			{Field: "holding_days", Op: "gte", Value: 1.0},
		}}},
	}
	plan := &backtestPlan{dates: []string{"2026-12-01", "2026-12-02"}}
	e := newBacktestEngine(1, model.StrategyIR{}, cfg, plan)
	e.cash = 100000
	e.positions["000001"] = &btPosition{
		Code: "000001", Name: "x", Board: "main", Shares: 1000, Cost: 10000, EntryCost: 10000,
		Tranches: 1, EntryIndex: 0, LastAddIndex: -1, LastPrice: 10,
		Lots: []btLot{{Date: "2026-12-01", Shares: 1000, Cost: 10000}},
	}
	input := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": {Code: "000001", Board: "main", PreClose: 10, Open: 10, High: 10.2, Low: 9.9, Close: 10},
	}}
	e.prevStrategySealRate, e.hasPrevStrategySeal = 30, true
	e.processDay("2026-12-02", 1, input, false, nil)
	if e.positions["000001"].Shares != 500 {
		t.Fatalf("reduce with prev seal rate gate shares = %d, want 500", e.positions["000001"].Shares)
	}
}

func TestIntradayFailedBoardGuard(t *testing.T) {
	ir := model.StrategyIR{Version: 1, Logic: "and", Conditions: []model.StrategyCondition{
		{Field: model.FieldIsST, Op: "eq", Value: false},
	}}
	broken := func(code string) model.SelectionBar {
		return testBar(code, 10.4, 11, 10.0, 10.2, 10)
	}
	runCase := func(guard model.BacktestIntradayGuard) *backtestEngine {
		cfg := defaultBacktestConfig()
		cfg.Size.InitialCapital = 1_000_000
		cfg.IntradayGuard = guard
		plan := &backtestPlan{dates: []string{"2026-12-01"}, eligible: map[string]bool{"2026-12-01": true}}
		e := newBacktestEngine(1, ir, cfg, plan)
		input := &SelectionInput{Bars: map[string]model.SelectionBar{
			"000001": broken("000001"),
			"000002": broken("000002"),
			"000003": broken("000003"),
		}}
		e.processDay("2026-12-01", 0, input, true, nil)
		return e
	}

	off := runCase(model.BacktestIntradayGuard{})
	if off.buys != 3 {
		t.Fatalf("guard off buys = %d, want 3", off.buys)
	}
	n1 := runCase(model.BacktestIntradayGuard{FailedBoardStop: true, MinBoardFills: 1})
	if n1.buys != 1 || n1.skipped["day_broken_board"] != 2 {
		t.Fatalf("guard N=1 buys=%d break_skips=%d, want 1/2", n1.buys, n1.skipped["day_broken_board"])
	}
	n2 := runCase(model.BacktestIntradayGuard{FailedBoardStop: true, MinBoardFills: 2})
	if n2.buys != 2 || n2.skipped["day_broken_board"] != 1 {
		t.Fatalf("guard N=2 buys=%d break_skips=%d, want 2/1", n2.buys, n2.skipped["day_broken_board"])
	}
}

func TestIntradayFailedBoardGuardCountsAddsAndAllowsReduce(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.IntradayGuard = model.BacktestIntradayGuard{FailedBoardStop: true, MinBoardFills: 1}
	cfg.Rules = []model.TradeActionRule{
		{ID: "reduce", Action: "reduce", Fraction: 0.5, Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "holding_days", Op: "gte", Value: 1.0},
		}}},
		{ID: "add", Action: "add", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "holding_days", Op: "gte", Value: 1.0},
			{Field: "at_limit_up", Op: "eq", Value: true},
		}}},
	}
	plan := &backtestPlan{dates: []string{"2026-12-01", "2026-12-02"}}
	e := newBacktestEngine(1, model.StrategyIR{}, cfg, plan)
	e.cash = 100000
	for _, code := range []string{"000001", "000002"} {
		e.positions[code] = &btPosition{
			Code: code, Name: code, Board: "main", Shares: 1000, Cost: 10000, EntryCost: 10000,
			Tranches: 1, EntryIndex: 0, LastAddIndex: -1, LastPrice: 10,
			Lots: []btLot{{Date: "2026-12-01", Shares: 1000, Cost: 10000}},
		}
	}
	input := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": testBar("000001", 10.4, 11, 10.0, 10.2, 10),
		"000002": testBar("000002", 10.4, 11, 10.0, 10.2, 10),
	}}
	e.processDay("2026-12-02", 1, input, false, nil)
	if e.adds != 1 || e.skipped["day_broken_board"] != 1 {
		t.Fatalf("adds=%d broken_skips=%d, want 1/1", e.adds, e.skipped["day_broken_board"])
	}
	if e.positions["000001"].Shares <= 1000 || e.positions["000002"].Shares >= 1000 {
		t.Fatalf("expected first add and both reductions preserved: %d/%d",
			e.positions["000001"].Shares, e.positions["000002"].Shares)
	}
	if e.positions["000002"].Tranches != 1 {
		t.Fatalf("second add should be blocked, tranches=%d", e.positions["000002"].Tranches)
	}
}

func TestIntradayFailedBoardGuardMinuteBreak(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Execution.Level = "minute"
	cfg.IntradayGuard = model.BacktestIntradayGuard{FailedBoardStop: true, MinBoardFills: 1}
	e := newBacktestEngine(1, model.StrategyIR{}, cfg, &backtestPlan{})
	bar := model.SelectionBar{Code: "000001", Board: "main", PreClose: 10, Open: 10.5, High: 11, Low: 10, Close: 11}
	minutes := []model.MinuteBar{
		{TS: "09:30", Open: 10.5, High: 11, Low: 10.4, Close: 10.9},
		{TS: "10:00", Open: 10.9, High: 11, Low: 10.8, Close: 11},
		{TS: "10:30", Open: 11, High: 11, Low: 10.95, Close: 11},
	}
	e.minuteLoader = func(string) ([]model.MinuteBar, bool) { return minutes, true }
	e.recordBoardFill(bar, "2026-12-01", 11, "minute", 1)
	if e.dayBoardFills != 1 || !e.dayBoardBroken || !e.boardBuyBlocked() {
		t.Fatalf("minute fill after break: fills=%d broken=%v blocked=%v", e.dayBoardFills, e.dayBoardBroken, e.boardBuyBlocked())
	}

	// A later fill at limit-up where all remaining minutes stay sealed does not
	// count as broken.
	e2 := newBacktestEngine(1, model.StrategyIR{}, cfg, &backtestPlan{})
	e2.minuteLoader = func(string) ([]model.MinuteBar, bool) {
		return []model.MinuteBar{
			{TS: "09:30", Open: 10.5, High: 11, Low: 10.4, Close: 10.9},
			{TS: "10:00", Open: 10.9, High: 11, Low: 10.8, Close: 11},
			{TS: "10:30", Open: 11, High: 11, Low: 11, Close: 11},
		}, true
	}
	e2.recordBoardFill(bar, "2026-12-01", 11, "minute", 1)
	if e2.dayBoardFills != 1 || e2.dayBoardBroken || e2.boardBuyBlocked() {
		t.Fatalf("sealed fill: fills=%d broken=%v blocked=%v", e2.dayBoardFills, e2.dayBoardBroken, e2.boardBuyBlocked())
	}
}

func TestFullReduceSkipsSameDayAddAndReentry(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Size.InitialCapital = 100_000
	cfg.Size.EquityPct = 0.25
	cfg.Rules = []model.TradeActionRule{
		{ID: "reduce_all", Action: "reduce", Fraction: 1, Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "holding_days", Op: "gte", Value: float64(1)},
		}}},
		{ID: "add", Action: "add", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "holding_days", Op: "gte", Value: float64(1)},
		}}},
		{ID: "entry", Action: "open", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "at_limit_up", Op: "eq", Value: true},
		}}},
	}
	plan := &backtestPlan{
		dates:    []string{"2026-12-01", "2026-12-02"},
		eligible: map[string]bool{"2026-12-02": true},
	}
	e := newBacktestEngine(1, model.StrategyIR{}, cfg, plan)
	e.cash = 90_000
	e.positions["000001"] = &btPosition{
		Code: "000001", Name: "A", Board: "main", Shares: 1000, Cost: 10_000, EntryCost: 10_000,
		Tranches: 1, EntryDate: "2026-12-01", EntryIndex: 0, LastAddIndex: -1, LastPrice: 10,
		Lots: []btLot{{Date: "2026-12-01", Shares: 1000, Cost: 10_000}},
	}
	bar := testBar("000001", 10.4, 11, 10.3, 11, 10)
	input := &SelectionInput{Bars: map[string]model.SelectionBar{"000001": bar}}
	e.processDay("2026-12-02", 1, input, true, map[string]bool{"000001": true})

	if len(e.orders) != 1 || e.orders[0].Side != "reduce" || e.orders[0].Shares != 1000 {
		t.Fatalf("orders = %+v, want only full reduce", e.orders)
	}
	if len(e.positions) != 0 {
		t.Fatalf("positions = %+v, want empty after full reduce", e.positions)
	}
	if e.adds != 0 || e.buys != 0 {
		t.Fatalf("adds=%d buys=%d, want 0/0", e.adds, e.buys)
	}
	if e.skipped["sold_today"] != 1 {
		t.Fatalf("sold_today skips = %d, want 1", e.skipped["sold_today"])
	}
	if len(e.daily) != 1 || e.daily[0].Cash != e.cash || e.daily[0].Equity != e.cash || e.daily[0].MarketValue != 0 {
		t.Fatalf("daily after full reduce = %+v cash=%v, cash must stay conserved without orphan position", e.daily, e.cash)
	}
}

func TestAddGuardRejectsRemovedPosition(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Rules = []model.TradeActionRule{
		{ID: "add", Action: "add", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "holding_days", Op: "gte", Value: float64(1)},
		}}},
	}
	e := newBacktestEngine(1, model.StrategyIR{}, cfg, &backtestPlan{dates: []string{"2026-12-01", "2026-12-02"}})
	orphan := &btPosition{
		Code: "000001", Name: "A", Board: "main", Shares: 1000, Cost: 10_000, EntryCost: 10_000,
		Tranches: 1, EntryIndex: 0, LastAddIndex: -1, LastPrice: 10,
		Lots: []btLot{{Date: "2026-12-01", Shares: 1000, Cost: 10_000}},
	}
	bar := testBar("000001", 10.4, 11, 10.3, 11, 10)
	if e.runGroup(orphan, bar, "2026-12-02", 1, 1, 11, 9, "add", map[string]int{}) {
		t.Fatal("add must be skipped when the position is no longer held")
	}
	if len(e.orders) != 0 || e.cash != cfg.Size.InitialCapital {
		t.Fatalf("orphan add mutated orders/cash: orders=%+v cash=%v", e.orders, e.cash)
	}
}
