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
			5:  {Complete: true, HadLimitUp: true},
			6:  {Complete: true, HadConsecutiveBoard: true},
			15: {Complete: true, HadLimitDown: true},
			20: {Complete: false},
		},
		PrevLimitEvents: map[int]model.LimitEventSnapshot{
			8: {Complete: true, HadLimitUp: true},
			9: {Complete: true},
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
	if ok, _ := EvaluateIR(irField("had_limit_up", "eq", 5, true), bar); !ok {
		t.Fatal("window 5 had_limit_up should pass")
	}
	if ok, _ := EvaluateIR(irField("had_limit_up", "eq", 15, true), bar); ok {
		t.Fatal("window 15 had_limit_up should be false")
	}
	if ok, _ := EvaluateIR(irField("had_limit_up", "eq", 6, true), bar); ok {
		t.Fatal("window 6 had_limit_up should be false")
	}
	if ok, res := EvaluateIR(irField("had_limit_up", "eq", 20, true), bar); ok || len(res) != 1 || !res[0].Missing {
		t.Fatalf("incomplete window had_limit_up should be missing: ok=%v res=%+v", ok, res)
	}
	// offset=1 ("前 N 日") reads PrevLimitEvents and excludes the screening day.
	prevBar := model.SelectionBar{
		Code: "000001", Board: "main",
		LimitEvents: map[int]model.LimitEventSnapshot{
			8: {Complete: true, HadLimitUp: true},
		},
		PrevLimitEvents: map[int]model.LimitEventSnapshot{
			8: {Complete: true},
		},
	}
	offsetIR := model.StrategyIR{Version: 1, Logic: "and", Conditions: []model.StrategyCondition{
		{Field: "had_limit_up", Op: "eq", Window: 8, Offset: 1, Value: true},
	}}
	if ok, _ := EvaluateIR(offsetIR, prevBar); ok {
		t.Fatal("前8日 should not use today-inclusive events")
	}
	prevBar.PrevLimitEvents[8] = model.LimitEventSnapshot{Complete: true, HadLimitUp: true}
	if ok, _ := EvaluateIR(offsetIR, prevBar); !ok {
		t.Fatal("前8日 should match previous-day-only event window")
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
	e.MinuteLoader = func(string) ([]model.MinuteBar, bool) { return minutes, true }
	entryRule := model.TradeActionRule{Action: "open", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
		{Field: "free_float_turnover", Op: "gte", Value: 30.0},
	}}}
	res := e.minuteFill(nil, bar, 0, entryRule, 11, 9, true)
	if res.Degraded || !res.OK || res.Price != 10.2 || res.Index != 1 {
		t.Fatalf("entry minute turnover = %v/%d/%v/%v, want 10.2/1/true/false", res.Price, res.Index, res.OK, res.Degraded)
	}
	if res.Audit.Minute != "10:00" || res.Audit.FreeFloatTurnover == nil || *res.Audit.FreeFloatTurnover != 40 {
		t.Fatalf("entry audit = %+v, want minute 10:00 turnover 40", res.Audit)
	}

	// At open only the first-minute cumulative volume is visible (10% < 20%).
	openFail := entryRule
	openFail.At = "open"
	openFail.Trigger.Conditions[0].Value = 20.0
	if res := e.minuteFill(nil, bar, 0, openFail, 11, 9, true); res.OK {
		t.Fatal("at=open must not see future minute volume")
	}
	openPass := openFail
	openPass.Trigger.Conditions[0].Value = 10.0
	res = e.minuteFill(nil, bar, 0, openPass, 11, 9, true)
	if !res.OK || res.Price != 10.1 || res.Index != 0 {
		t.Fatalf("at=open cumulative turnover = %v/%d/%v, want 10.1/0/true", res.Price, res.Index, res.OK)
	}

	// At close all minutes are accumulated (100% >= 99%).
	closeRule := entryRule
	closeRule.At = "close"
	closeRule.Trigger.Conditions[0].Value = 99.0
	res = e.minuteFill(nil, bar, 0, closeRule, 11, 9, true)
	if !res.OK || res.Price != 10.3 || res.Index != 2 {
		t.Fatalf("at=close cumulative turnover = %v/%d/%v, want 10.3/2/true", res.Price, res.Index, res.OK)
	}
	if res.Audit.FreeFloatTurnover == nil || *res.Audit.FreeFloatTurnover != 100 {
		t.Fatalf("at=close audit turnover = %+v, want 100", res.Audit)
	}

	// Add/reduce/clear path also uses cumulative turnover.
	pos := &btPosition{Code: "000001", Shares: 100, Cost: 1000, EntryCost: 1000, Tranches: 1, EntryIndex: 0}
	addRule := model.TradeActionRule{Action: "add", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
		{Field: "free_float_turnover", Op: "gte", Value: 35.0},
	}}}
	res = e.minuteFill(pos, bar, 1, addRule, 11, 9, false)
	if res.Degraded || !res.OK || res.Price != 10.2 || res.Index != 1 {
		t.Fatalf("add minute turnover = %v/%d/%v/%v, want 10.2/1/true/false", res.Price, res.Index, res.OK, res.Degraded)
	}
}

func TestMinuteEntryIgnoresDailyTurnoverPrefilter(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Execution.Level = "minute"
	cfg.Size.InitialCapital = 100_000
	cfg.Rules = []model.TradeActionRule{
		{ID: "board", Action: "open", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "at_limit_up", Op: "eq", Value: true},
			{Field: "free_float_turnover", Op: "lte", Value: 20.0},
		}}},
	}
	ir := model.StrategyIR{Version: 1, Logic: "and", Conditions: []model.StrategyCondition{
		{Field: model.FieldIsST, Op: "eq", Value: false},
	}}
	plan := &backtestPlan{
		dates: []string{"2026-12-15"}, eligible: map[string]bool{"2026-12-15": true},
	}
	e := newBacktestEngine(1, ir, cfg, plan)
	bar := model.SelectionBar{
		Code: "000001", Name: "x", Board: "main", PreClose: 10,
		Open: 10.2, High: 11, Low: 10.1, Close: 11,
		Volume: 4000, FreeFloatShares: 10000, FreeFloatTurnover: ptrF(40),
	}
	minutes := []model.MinuteBar{
		{TS: "09:30", Open: 10.2, High: 10.4, Low: 10.1, Close: 10.3, Volume: 500},
		{TS: "09:31", Open: 10.3, High: 11, Low: 10.3, Close: 10.8, Volume: 500}, // cumulative 10%
		{TS: "14:00", Open: 10.8, High: 11, Low: 10.8, Close: 11, Volume: 3000},  // rest of day reaches 40%
	}
	e.MinuteLoader = func(string) ([]model.MinuteBar, bool) { return minutes, true }
	input := &SelectionInput{Bars: map[string]model.SelectionBar{"000001": bar}}
	e.processDay("2026-12-15", 0, input, true, nil)
	if e.buys != 1 || len(e.orders) != 1 {
		t.Fatalf("buys=%d orders=%d, want 1/1 (daily %v%% must not prefilter minute entry)", e.buys, len(e.orders), *bar.FreeFloatTurnover)
	}
	order := e.orders[0]
	if order.Side != "buy" || order.Price != 11 || order.Minute != "09:31" {
		t.Fatalf("order = %+v, want buy 11 at 09:31", order)
	}
	if order.Reason != "rule:board@minute" || order.FreeFloatTurnover == nil || *order.FreeFloatTurnover != 10 {
		t.Fatalf("order audit = %+v, want minute rule with 10%% turnover", order)
	}
}

func TestMinuteTurnoverRejectsOverLimitAtTouchMinute(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Execution.Level = "minute"
	cfg.Size.InitialCapital = 100_000
	cfg.Rules = []model.TradeActionRule{
		{ID: "board", Action: "open", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "at_limit_up", Op: "eq", Value: true},
			{Field: "free_float_turnover", Op: "lte", Value: 20.0},
		}}},
	}
	ir := model.StrategyIR{Version: 1, Logic: "and", Conditions: []model.StrategyCondition{
		{Field: model.FieldIsST, Op: "eq", Value: false},
	}}
	plan := &backtestPlan{
		dates: []string{"2026-12-15"}, eligible: map[string]bool{"2026-12-15": true},
	}
	e := newBacktestEngine(1, ir, cfg, plan)
	bar := model.SelectionBar{
		Code: "000001", Name: "x", Board: "main", PreClose: 10,
		Open: 10.2, High: 11, Low: 10.1, Close: 11,
		Volume: 3000, FreeFloatShares: 10000, FreeFloatTurnover: ptrF(30),
	}
	minutes := []model.MinuteBar{
		{TS: "09:30", Open: 10.2, High: 10.5, Low: 10.1, Close: 10.3, Volume: 500}, // 5%, not at limit
		{TS: "09:31", Open: 10.3, High: 11, Low: 10.4, Close: 10.9, Volume: 2200},  // 27%, touches limit -> must reject
		{TS: "14:00", Open: 11, High: 11, Low: 11, Close: 11, Volume: 300},         // sealed, cannot buy
	}
	e.MinuteLoader = func(string) ([]model.MinuteBar, bool) { return minutes, true }
	input := &SelectionInput{Bars: map[string]model.SelectionBar{"000001": bar}}
	e.processDay("2026-12-15", 0, input, true, nil)
	if e.buys != 0 || len(e.orders) != 0 {
		t.Fatalf("buys=%d orders=%d, want 0 (cumulative turnover 27%% at touch must reject)", e.buys, len(e.orders))
	}
}

func TestMinuteTouchedLimitIsPointInTime(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Execution.Level = "minute"
	ir := model.StrategyIR{Version: 1, Logic: "and", Conditions: []model.StrategyCondition{
		{Field: model.FieldIsST, Op: "eq", Value: false},
	}}
	e := newBacktestEngine(1, ir, cfg, &backtestPlan{})
	bar := model.SelectionBar{
		Code: "000001", Board: "main", PreClose: 10,
		Open: 10.2, High: 11, Low: 10.1, Close: 10.8,
	}
	minutes := []model.MinuteBar{
		{TS: "09:30", Open: 10.2, High: 10.5, Low: 10.1, Close: 10.3},
		{TS: "09:31", Open: 10.3, High: 11, Low: 10.3, Close: 10.8},
	}
	e.MinuteLoader = func(string) ([]model.MinuteBar, bool) { return minutes, true }
	rule := model.TradeActionRule{Action: "open", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
		{Field: "touched_limit", Op: "eq", Value: true},
	}}}
	res := e.minuteFill(nil, bar, 0, rule, 11, 9, true)
	if !res.OK || res.Index != 1 || res.Price != 10.8 {
		t.Fatalf("touched_limit minute fill = %+v, want first touch at index 1 price 10.8", res)
	}
}

func TestMinuteCumulativeTurnoverAndAmount(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Execution.Level = "minute"
	ir := model.StrategyIR{Version: 1, Logic: "and", Conditions: []model.StrategyCondition{
		{Field: model.FieldIsST, Op: "eq", Value: false},
	}}
	e := newBacktestEngine(1, ir, cfg, &backtestPlan{})
	bar := model.SelectionBar{
		Code: "000001", Board: "main", PreClose: 10, Open: 10.1, High: 10.4, Low: 10,
		Close: 10.3, Volume: 1000, Turnover: ptrF(10), Amount: 50_000,
	}
	minutes := []model.MinuteBar{
		{TS: "09:30", Open: 10.1, High: 10.2, Low: 10.0, Close: 10.1, Volume: 100, Amount: ptrF(10_000)},
		{TS: "09:31", Open: 10.1, High: 10.3, Low: 10.1, Close: 10.2, Volume: 400, Amount: ptrF(20_000)},
	}
	e.MinuteLoader = func(string) ([]model.MinuteBar, bool) { return minutes, true }
	rule := model.TradeActionRule{Action: "open", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
		{Field: "turnover", Op: "gte", Value: 4.0},
		{Field: "amount", Op: "gte", Value: 0.00025},
	}}}
	res := e.minuteFill(nil, bar, 0, rule, 11, 9, true)
	if !res.OK || res.Index != 1 || res.Price != 10.2 {
		t.Fatalf("minute turnover/amount = %+v, want index 1 price 10.2", res)
	}
}

func TestMinuteSlippageCappedByMinuteHigh(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Execution.Level = "minute"
	cfg.Size.InitialCapital = 100_000
	cfg.Fees.Slippage = 0.01
	cfg.Rules = []model.TradeActionRule{
		{ID: "entry", Action: "open", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "pct_chg", Op: "gte", Value: 5.0},
		}}},
	}
	ir := model.StrategyIR{Version: 1, Logic: "and", Conditions: []model.StrategyCondition{
		{Field: model.FieldIsST, Op: "eq", Value: false},
	}}
	plan := &backtestPlan{
		dates: []string{"2026-12-15"}, eligible: map[string]bool{"2026-12-15": true},
	}
	e := newBacktestEngine(1, ir, cfg, plan)
	bar := model.SelectionBar{
		Code: "000001", Name: "x", Board: "main", PreClose: 10,
		Open: 10.2, High: 11, Low: 10.1, Close: 10.8,
	}
	minutes := []model.MinuteBar{
		{TS: "09:30", Open: 10.2, High: 10.55, Low: 10.2, Close: 10.5, Volume: 100},
		{TS: "14:00", Open: 10.6, High: 11, Low: 10.6, Close: 10.8, Volume: 100},
	}
	e.MinuteLoader = func(string) ([]model.MinuteBar, bool) { return minutes, true }
	input := &SelectionInput{Bars: map[string]model.SelectionBar{"000001": bar}}
	e.processDay("2026-12-15", 0, input, true, nil)
	if e.buys != 1 || len(e.orders) != 1 || e.orders[0].Price != 10.55 {
		t.Fatalf("order = %+v, want fill capped at minute high 10.55 not day high", e.orders)
	}
}

func TestMinuteMissingFreeFloatSharesDoesNotFallBackToDailyTurnover(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Execution.Level = "minute"
	ir := model.StrategyIR{Version: 1, Logic: "and", Conditions: []model.StrategyCondition{
		{Field: model.FieldIsST, Op: "eq", Value: false},
	}}
	e := newBacktestEngine(1, ir, cfg, &backtestPlan{})
	bar := model.SelectionBar{
		Code: "000001", Board: "main", PreClose: 10, Open: 10.1, High: 10.6, Low: 10, Close: 10.5,
		FreeFloatShares: 0, FreeFloatTurnover: ptrF(100),
	}
	minutes := []model.MinuteBar{
		{TS: "09:30", Open: 10.1, High: 10.2, Low: 10.0, Close: 10.1, Volume: 100},
	}
	e.MinuteLoader = func(string) ([]model.MinuteBar, bool) { return minutes, true }
	rule := model.TradeActionRule{Action: "open", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
		{Field: "free_float_turnover", Op: "gte", Value: 50.0},
	}}}
	if res := e.minuteFill(nil, bar, 0, rule, 11, 9, true); res.OK {
		t.Fatalf("missing free_float_shares must not use daily full-day turnover: %+v", res)
	}
}
