package service

import (
	"math"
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

func TestNormalizeLegacyConditionAliases(t *testing.T) {
	cfg := model.BacktestConfig{
		Version: 2,
		Rules: []model.TradeActionRule{
			{ID: "entry", Action: "open", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
				{Field: "one_word", Op: "eq", Value: true},
				{Field: "limit_up", Op: "eq", Value: 11.0},
			}}},
		},
	}
	got := normalizeBacktestConfig(cfg)
	conds := got.Rules[0].Trigger.Conditions
	if conds[0].Field != "one_word_up" || conds[1].Field != "limit_price" {
		t.Fatalf("legacy aliases not normalized: %+v", conds)
	}
}

func TestPriceCandidatesFromConditions(t *testing.T) {
	bar := model.SelectionBar{PreClose: 10, Open: 10.5, High: 11, Low: 10.2, Close: 10.8}
	rule := model.TradeRule{Conditions: []model.TradeCondition{
		{Field: "pct_chg", Op: "gte", Value: 5.0},
		{Field: "dist_to_down_pct", Op: "lte", Value: 3.0},
		{Field: "from_open_pct", Op: "gte", Value: 4.0},
	}}
	got := priceCandidates(rule, bar, 11, 9)
	foundPct, foundDist, foundFromOpen := false, false, false
	for _, p := range got {
		if p == 10.5 {
			foundPct = true
		}
		// dist_to_down_pct <= 3 → price <= down + 0.3 = 9.3
		if p == 9.3 {
			foundDist = true
		}
		// from_open_pct >= 4 → open 10.5 × 1.04 = 10.92
		if p == 10.92 {
			foundFromOpen = true
		}
	}
	if !foundPct || !foundDist || !foundFromOpen {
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
	e.sellShares(pos, "2026-12-11", 12, 150, "reduce", "tp", orderAudit{})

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
	if e.orders[0].PnLRate != nil {
		t.Fatalf("partial reduce must not carry a whole-position rate: %+v", e.orders[0])
	}

	e.sellShares(pos, "2026-12-14", 14, 150, "clear", "exit", orderAudit{})
	if len(e.orders) != 2 || e.orders[1].Side != "clear" || e.orders[1].PnLRate == nil || len(e.trades) != 1 {
		t.Fatalf("full exit rate missing: orders=%+v trades=%+v", e.orders, e.trades)
	}
	if math.Abs(*e.orders[1].PnLRate-e.trades[0].Return) > 1e-9 {
		t.Fatalf("exit rate=%v, trade return=%v", *e.orders[1].PnLRate, e.trades[0].Return)
	}
}

func TestAnnotateOrderReturnsWholePosition(t *testing.T) {
	orders := []model.BacktestOrder{
		{Code: "000001", Side: "buy", Shares: 1000, Amount: 10000, Fee: 10},
		{Code: "000001", Side: "add", Shares: 1000, Amount: 12000, Fee: 12},
		{Code: "000001", Side: "reduce", Shares: 500, PnL: 1000, Fee: 5},
		{Code: "000001", Side: "clear", Shares: 1500, PnL: 2500, Fee: 8},
		// Re-entry after a full clear starts a fresh position.
		{Code: "000001", Side: "buy", Shares: 100, Amount: 1000, Fee: 1},
		{Code: "000001", Side: "clear", Shares: 100, PnL: 200, Fee: 1},
		// A clear order blocked by T+1 leaves shares open: no rate until the
		// remaining shares are actually closed.
		{Code: "000002", Side: "buy", Shares: 100, Amount: 1000, Fee: 1},
		{Code: "000002", Side: "clear", Shares: 50, PnL: 100, Fee: 1},
		{Code: "000002", Side: "clear", Shares: 50, PnL: 100, Fee: 1},
	}
	annotateOrderReturns(orders)
	if orders[0].PnLRate != nil || orders[1].PnLRate != nil || orders[2].PnLRate != nil {
		t.Fatalf("non-exit orders must not get a rate: %+v", orders[:3])
	}
	wantFirst := (1000.0 + 2500.0) / (10010.0 + 12012.0) * 100
	if orders[3].PnLRate == nil || math.Abs(*orders[3].PnLRate-wantFirst) > 1e-9 {
		t.Fatalf("first clear rate=%v, want %v", orders[3].PnLRate, wantFirst)
	}
	wantSecond := 200.0 / 1001.0 * 100
	if orders[5].PnLRate == nil || math.Abs(*orders[5].PnLRate-wantSecond) > 1e-9 {
		t.Fatalf("re-entry clear rate=%v, want %v", orders[5].PnLRate, wantSecond)
	}
	if orders[7].PnLRate != nil {
		t.Fatalf("partial clear must not get a rate: %+v", orders[7])
	}
	wantFinal := 200.0 / 1001.0 * 100
	if orders[8].PnLRate == nil || math.Abs(*orders[8].PnLRate-wantFinal) > 1e-9 {
		t.Fatalf("final clear rate=%v, want %v", orders[8].PnLRate, wantFinal)
	}
}

func TestAddSkipsOneWordLimitUp(t *testing.T) {
	plan := &backtestPlan{dates: []string{"2026-12-10", "2026-12-11"}}
	cfg := defaultBacktestConfig()
	cfg.Rules = []model.TradeActionRule{
		{ID: "add", Action: "add", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "holding_days", Op: "eq", Value: 1.0},
			{Field: "prev_sealed", Op: "eq", Value: true},
			{Field: "touched_limit", Op: "eq", Value: true},
		}}},
	}
	e := newBacktestEngine(1, model.StrategyIR{}, cfg, plan)
	e.cash = 100000
	e.positions["000001"] = &btPosition{
		Code: "000001", Name: "x", Board: "main", Shares: 1000, Cost: 10000, EntryCost: 10000,
		Tranches: 1, EntryIndex: 0, LastAddIndex: -1, PrevSealed: true, LastPrice: 11,
		Lots: []btLot{{Date: "2026-12-10", Shares: 1000, Cost: 10000}},
	}
	// 2026-12-11 一字涨停：pre_close 10, limit_up 11, O=H=L=C=11.
	input := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": {Code: "000001", Board: "main", PreClose: 10, Open: 11, High: 11, Low: 11, Close: 11},
	}}
	e.processDay("2026-12-11", 1, input, false, nil)
	if e.adds != 0 || e.positions["000001"].Tranches != 1 {
		t.Fatalf("adds=%d tranches=%d, want 0/1 on a one-word board", e.adds, e.positions["000001"].Tranches)
	}
	if e.skipped["open_limit"] != 1 {
		t.Fatalf("open_limit skips=%d, want 1", e.skipped["open_limit"])
	}
}

func TestShuffleCandidatesDeterministicPerRunDate(t *testing.T) {
	makeCands := func() []btCandidate {
		out := make([]btCandidate, 0, 20)
		for i := 0; i < 20; i++ {
			out = append(out, btCandidate{Bar: model.SelectionBar{Code: string(rune('A' + i))}})
		}
		return out
	}
	order := func(runID int64) []string {
		e := newBacktestEngine(runID, model.StrategyIR{}, defaultBacktestConfig(), &backtestPlan{})
		cands := makeCands()
		e.shuffleCandidates(cands, "2026-12-10")
		out := make([]string, len(cands))
		for i, c := range cands {
			out[i] = c.Bar.Code
		}
		return out
	}
	a1, a2 := order(7), order(7)
	for i := range a1 {
		if a1[i] != a2[i] {
			t.Fatalf("same run/date order differs: %v vs %v", a1, a2)
		}
	}
	b := order(8)
	same := true
	for i := range a1 {
		if a1[i] != b[i] {
			same = false
			break
		}
	}
	if same {
		t.Fatal("different run ids should draw a different order")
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
	e.processDay("2026-12-11", 1, input, false, nil)
	if e.adds != 0 {
		t.Fatalf("adds = %d, want 0 (clear has higher priority)", e.adds)
	}
	if _, ok := e.positions["000001"]; ok {
		t.Fatal("position should be cleared")
	}
}

func TestBuySharesCaps(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Size.InitialCapital = 100_000
	cfg.Size.DefaultPositionPct = 0.5
	cfg.Size.MaxPositionPct = 0.3
	cfg.Size.MaxTotalPct = 1
	e := newBacktestEngine(1, model.StrategyIR{}, cfg, &backtestPlan{})
	e.cash = 100_000

	// Default 50% would be 50k, capped by the 30% per-stock limit.
	shares, amount, _, skip := e.buyShares(100_000, 10, nil, 0)
	if skip != "" || shares != 3000 || amount != 30_000 {
		t.Fatalf("per-stock cap: shares=%d amount=%v skip=%s", shares, amount, skip)
	}
	// Already holding 25k of the stock: only 5k of room remains.
	shares, _, _, _ = e.buyShares(100_000, 10, nil, 25_000)
	if shares != 500 {
		t.Fatalf("remaining room shares=%d, want 500", shares)
	}
	// Fixed amount sizing ignores the percentage.
	shares, amount, _, _ = e.buyShares(100_000, 10, &model.TradeSize{Type: "amount", Value: 20_000}, 0)
	if shares != 2000 || amount != 20_000 {
		t.Fatalf("amount size: shares=%d amount=%v", shares, amount)
	}
	// Percentage sizing.
	shares, _, _, _ = e.buyShares(100_000, 10, &model.TradeSize{Type: "pct", Value: 0.2}, 0)
	if shares != 2000 {
		t.Fatalf("pct size shares=%d, want 2000", shares)
	}
}

func TestBuySharesTotalCap(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Size.InitialCapital = 100_000
	cfg.Size.EquityPct = 0.5
	cfg.Size.MaxTotalPct = 0.5
	e := newBacktestEngine(1, model.StrategyIR{}, cfg, &backtestPlan{})
	e.cash = 60_000 // 40k already invested

	shares, _, _, skip := e.buyShares(100_000, 10, nil, 0)
	if skip != "" || shares != 1000 {
		t.Fatalf("total cap: shares=%d skip=%s", shares, skip)
	}
	e.cash = 50_000 // fully invested
	shares, _, _, skip = e.buyShares(100_000, 10, nil, 0)
	if shares != 0 || skip != "max_total" {
		t.Fatalf("full exposure: shares=%d skip=%s", shares, skip)
	}
}

func TestAddOnEntryDayFlag(t *testing.T) {
	plan := &backtestPlan{dates: []string{"2026-12-10"}}
	cfg := defaultBacktestConfig()
	cfg.Rules = []model.TradeActionRule{
		{ID: "add", Action: "add", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "at_limit_up", Op: "eq", Value: true},
		}}},
	}
	bar := model.SelectionBar{Code: "000001", Board: "main", PreClose: 10, Open: 10.4, High: 11, Low: 10.3, Close: 11}
	run := func(allow bool) int {
		cfg.Size.AllowAddOnEntryDay = allow
		e := newBacktestEngine(1, model.StrategyIR{}, cfg, plan)
		e.positions["000001"] = &btPosition{
			Code: "000001", Shares: 1000, Cost: 10_000, EntryCost: 10_000,
			Tranches: 1, EntryIndex: 0, LastAddIndex: -1,
			Lots: []btLot{{Date: "2026-12-10", Shares: 1000, Cost: 10_000}},
		}
		input := &SelectionInput{Bars: map[string]model.SelectionBar{"000001": bar}}
		e.processDay("2026-12-10", 0, input, false, nil)
		return e.adds
	}
	if got := run(false); got != 0 {
		t.Fatalf("adds on entry day = %d, want 0", got)
	}
	if got := run(true); got != 1 {
		t.Fatalf("adds on entry day with flag = %d, want 1", got)
	}
}

func TestSlippageCaps(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Fees.Slippage = 0.001
	e := newBacktestEngine(1, model.StrategyIR{}, cfg, &backtestPlan{})
	if p := e.buyFill(10, 11, 10.5); p != 10.01 {
		t.Fatalf("buy fill = %v, want 10.01", p)
	}
	if p := e.buyFill(10, 11, 10.0); p != 10 {
		t.Fatalf("buy fill above high = %v, want 10", p)
	}
	if p := e.sellFill(10, 9, 9.5); p != 9.99 {
		t.Fatalf("sell fill = %v, want 9.99", p)
	}
	if p := e.sellFill(9, 9, 8.5); p != 9 {
		t.Fatalf("sell fill below limit-down = %v, want 9", p)
	}
}

func TestMinuteFillOrdering(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Execution.Level = "auto"
	ir := model.StrategyIR{Logic: "and", Conditions: []model.StrategyCondition{
		{Field: model.FieldIsST, Op: "eq", Value: false},
	}}
	e := newBacktestEngine(1, ir, cfg, &backtestPlan{})
	bar := model.SelectionBar{Code: "000001", Board: "main", PreClose: 10, Open: 10.1, High: 11, Low: 10, Close: 10.9}
	minutes := []model.MinuteBar{
		{TS: "09:30", Open: 10.1, High: 10.2, Low: 10.0, Close: 10.1},
		{TS: "10:00", Open: 10.1, High: 10.6, Low: 10.1, Close: 10.5},
		{TS: "14:00", Open: 10.5, High: 10.9, Low: 10.5, Close: 10.9},
	}
	e.minuteLoader = func(string) ([]model.MinuteBar, bool) { return minutes, true }
	rule := model.TradeActionRule{Action: "open", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
		{Field: "pct_chg", Op: "gte", Value: 5.0},
	}}}
	res := e.minuteFill(nil, bar, 0, rule, 11, 9, true)
	if res.Degraded || !res.OK || res.Price != 10.5 {
		t.Fatalf("minute fill = %v/%v/%v, want 10.5/true/false", res.Price, res.OK, res.Degraded)
	}
}

func TestMinuteLockedLimitUp(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Execution.Level = "minute"
	ir := model.StrategyIR{Logic: "and", Conditions: []model.StrategyCondition{
		{Field: model.FieldIsST, Op: "eq", Value: false},
	}}
	e := newBacktestEngine(1, ir, cfg, &backtestPlan{})
	bar := model.SelectionBar{Code: "000001", Board: "main", PreClose: 10, Open: 11, High: 11, Low: 10.9, Close: 11}
	minutes := []model.MinuteBar{
		{TS: "09:30", Open: 11, High: 11, Low: 11, Close: 11},      // locked, cannot buy
		{TS: "10:00", Open: 10.95, High: 11, Low: 10.9, Close: 11}, // opened, can buy at 11
	}
	e.minuteLoader = func(string) ([]model.MinuteBar, bool) { return minutes, true }
	rule := model.TradeActionRule{Action: "open", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
		{Field: "at_limit_up", Op: "eq", Value: true},
	}}}
	res := e.minuteFill(nil, bar, 0, rule, 11, 9, true)
	if res.Degraded || !res.OK || res.Price != 11 {
		t.Fatalf("locked limit-up fill = %v/%v/%v, want 11/true/false", res.Price, res.OK, res.Degraded)
	}
}

func TestMinuteLockedLimitDown(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Execution.Level = "minute"
	e := newBacktestEngine(1, model.StrategyIR{}, cfg, &backtestPlan{})
	pos := &btPosition{Code: "000001", Shares: 100, Cost: 1000, EntryCost: 1000, Tranches: 1, EntryIndex: 0}
	e.positions[pos.Code] = pos
	bar := model.SelectionBar{Code: "000001", Board: "main", PreClose: 10, Open: 9, High: 9.2, Low: 9, Close: 9.1}
	minutes := []model.MinuteBar{
		{TS: "09:30", Open: 9, High: 9, Low: 9, Close: 9},           // locked at limit-down
		{TS: "10:00", Open: 9.05, High: 9.2, Low: 9.05, Close: 9.1}, // opened
	}
	e.minuteLoader = func(string) ([]model.MinuteBar, bool) { return minutes, true }
	rule := model.TradeActionRule{Action: "clear", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
		{Field: "holding_days", Op: "gte", Value: 1.0},
	}}}
	res := e.minuteFill(pos, bar, 1, rule, 11, 9, false)
	if res.Degraded || !res.OK || res.Price != 9.1 {
		t.Fatalf("locked limit-down fill = %v/%v/%v, want 9.1/true/false", res.Price, res.OK, res.Degraded)
	}
}

func TestMinuteDegraded(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Execution.Level = "auto"
	ir := model.StrategyIR{Version: 1, Logic: "and", Conditions: []model.StrategyCondition{
		{Field: model.FieldPctChg, Op: "gte", Value: -100.0},
	}}
	e := newBacktestEngine(1, ir, cfg, &backtestPlan{})
	e.minuteLoader = func(string) ([]model.MinuteBar, bool) { return nil, false }
	bar := model.SelectionBar{Code: "000001", Board: "main", PreClose: 10, Open: 10.2, High: 10.5, Low: 10, Close: 10.4}
	rule := model.TradeActionRule{Action: "open", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
		{Field: "at_limit_up", Op: "eq", Value: true},
	}}}
	if res := e.minuteFill(nil, bar, 0, rule, 11, 9, true); res.OK || !res.Degraded {
		t.Fatalf("degraded = %v/%v, want false/true", res.OK, res.Degraded)
	}
	if !e.degradedCodes["000001"] {
		t.Fatal("degraded code not recorded")
	}
}

func TestFromOpenPctDailyFallbackForReduceAndClear(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Execution.Level = "auto"
	ir := model.StrategyIR{Version: 1, Logic: "and", Conditions: []model.StrategyCondition{
		{Field: model.FieldPctChg, Op: "gte", Value: -100.0},
	}}
	e := newBacktestEngine(1, ir, cfg, &backtestPlan{})
	pos := &btPosition{Code: "000001", Shares: 100, Cost: 1000, EntryCost: 1000, Tranches: 1, EntryIndex: 0}
	bar := model.SelectionBar{
		Code: "000001", Board: "main", PreClose: 9.8,
		Open: 10, High: 10.6, Low: 9.9, Close: 10.4,
	}
	for _, action := range []string{"reduce", "clear"} {
		rule := model.TradeActionRule{
			ID: "tp-" + action, Action: action, Fraction: 0.5,
			Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
				{Field: "from_open_pct", Op: "gte", Value: 5.0},
			}},
		}
		price, ok := e.matchRule(pos, bar, 1, rule, 10.78, 8.82)
		if !ok || price < 10.49 || price > 10.51 {
			t.Fatalf("%s fallback fill = %v/%v, want 10.5", action, price, ok)
		}
	}
	entryRule := model.TradeActionRule{
		ID: "entry", Action: "open",
		Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "from_open_pct", Op: "gte", Value: 5.0},
		}},
	}
	price, ok, skip := e.solveEntry(bar, entryRule, 10.78, 8.82)
	if !ok || skip != "" || price < 10.49 || price > 10.51 {
		t.Fatalf("entry fallback fill = %v/%v/%q, want 10.5", price, ok, skip)
	}
}
