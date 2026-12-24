package service

import (
	"math"
	"testing"

	"github.com/whaeon/record/internal/model"
)

func TestBacktestSignalModeConfig(t *testing.T) {
	cfg := defaultBacktestConfig()
	if cfg.Execution.SignalMode != model.SignalModeNextDay {
		t.Fatalf("default signal_mode=%q, want next_day", cfg.Execution.SignalMode)
	}
	got := normalizeBacktestConfig(model.BacktestConfig{Version: 2})
	if got.Execution.SignalMode != model.SignalModeNextDay {
		t.Fatalf("normalized empty signal_mode=%q, want next_day", got.Execution.SignalMode)
	}
	if err := validateBacktestConfig(got); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}
	cfg.Execution.SignalMode = model.SignalModeMinuteReplay
	cfg.Execution.Level = "daily"
	if err := validateBacktestConfig(cfg); err == nil {
		t.Fatal("minute_replay with daily execution must be rejected")
	}
	cfg.Execution.Level = "minute"
	if err := validateBacktestConfig(cfg); err != nil {
		t.Fatalf("minute_replay with minute execution: %v", err)
	}
	cfg.Execution.Level = "auto"
	if err := validateBacktestConfig(cfg); err != nil {
		t.Fatalf("minute_replay with auto execution: %v", err)
	}
	cfg.Execution.SignalMode = "same_day"
	if err := validateBacktestConfig(cfg); err == nil {
		t.Fatal("unknown signal_mode must be rejected")
	}
}

func TestMapNextDaySignalDates(t *testing.T) {
	plan := &backtestPlan{
		dates: []string{"2026-12-01", "2026-12-02", "2026-12-03", "2026-12-04"},
		eligible: map[string]bool{
			"2026-12-01": true,
			"2026-12-02": true,
			"2026-12-03": false,
			"2026-12-04": true,
		},
	}
	byTrade, signals := mapNextDaySignalDates(plan)
	if _, ok := byTrade["2026-12-01"]; ok {
		t.Fatal("first trading day of run must not have an in-range prior signal")
	}
	if byTrade["2026-12-02"] != "2026-12-01" {
		t.Fatalf("2026-12-02 signal=%q, want 2026-12-01", byTrade["2026-12-02"])
	}
	if _, ok := byTrade["2026-12-03"]; ok {
		t.Fatal("non-eligible trade day must not be mapped")
	}
	if byTrade["2026-12-04"] != "2026-12-03" {
		t.Fatalf("2026-12-04 signal=%q, want 2026-12-03", byTrade["2026-12-04"])
	}
	wantSignals := []string{"2026-12-01", "2026-12-03"}
	if len(signals) != len(wantSignals) {
		t.Fatalf("signals=%v, want %v", signals, wantSignals)
	}
	for i := range wantSignals {
		if signals[i] != wantSignals[i] {
			t.Fatalf("signals=%v, want %v", signals, wantSignals)
		}
	}
}

func TestNextDayHitPoolDoesNotBuyOnSignalDay(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Size.InitialCapital = 100_000
	cfg.Rules = []model.TradeActionRule{{
		ID: "entry", Action: "open",
		Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "at_limit_up", Op: "eq", Value: true},
		}},
	}}
	plan := &backtestPlan{
		dates:    []string{"2026-12-01", "2026-12-02"},
		eligible: map[string]bool{"2026-12-01": true, "2026-12-02": true},
	}
	byTrade, _ := mapNextDaySignalDates(plan)
	if _, ok := byTrade["2026-12-01"]; ok {
		t.Fatal("2026-12-01 should have no signal")
	}
	// Simulate the run loop's trade-date pool map: the signal produced at
	// 2026-12-01 close can only populate the 2026-12-02 execution pool.
	pools := map[string]map[string]bool{
		"2026-12-01": {},
		"2026-12-02": {"000001": true},
	}
	e := newBacktestEngine(1, testBacktestIR(), cfg, plan)
	day1 := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": testBar("000001", 10.4, 11, 10.3, 11, 10),
	}}
	e.processDay("2026-12-01", 0, day1, true, pools["2026-12-01"])
	if e.buys != 0 || len(e.Positions) != 0 {
		t.Fatalf("bought on signal day: buys=%d positions=%d", e.buys, len(e.Positions))
	}
	// Next day opens with a loss and never touches the limit: the entry rule
	// does not fill, proving the previous-day signal does not create a T-day
	// fill or a guaranteed fill.
	day2 := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": testBar("000001", 10.1, 10.2, 9.8, 9.9, 11),
	}}
	e.processDay("2026-12-02", 1, day2, true, pools["2026-12-02"])
	if e.buys != 0 || len(e.Positions) != 0 {
		t.Fatalf("filled without triggering entry rule: buys=%d positions=%d", e.buys, len(e.Positions))
	}
}

func TestReplayMinuteUsesOnlyVisibleData(t *testing.T) {
	raw := model.SelectionBar{
		Code: "000001", Name: "测试", Board: "main", PreClose: 10,
		Open: 11, High: 11, Low: 10, Close: 11, PctChg: 10, OpenPct: 10,
		HighRatio: 1.1, Volume: 999999, Amount: 999999, IsLimitUp: true,
		ConsecutiveCount: ptrI(3), Turnover: ptrF(9.9), FreeFloatTurnover: ptrF(9.9),
	}
	base := newReplayMinuteBaseline(raw, nil, nil, nil)
	st := &replayMinuteState{}
	bar := base.apply(st, model.MinuteBar{
		TS: "09:35", Open: 10.1, High: 10.3, Low: 10.0, Close: 10.2, Volume: 1000,
	}, "2026-12-01")
	if bar.Close != 10.2 || bar.High != 10.3 || bar.Low != 10.0 || bar.Open != 10.1 {
		t.Fatalf("partial OHLC leaked daily values: %+v", bar)
	}
	if math.Abs(bar.PctChg-2) > 1e-9 || bar.Volume != 1000 {
		t.Fatalf("partial derived fields leaked daily values: pct=%v vol=%v", bar.PctChg, bar.Volume)
	}
	if bar.IsLimitUp || bar.IsFailedLimit || bar.ConsecutiveCount != nil {
		t.Fatalf("daily limit flags leaked into minute bar: %+v", bar)
	}
	ir := testBacktestIR()
	if ok, _ := EvaluateIR(ir, bar); ok {
		t.Fatal("IR based on limit/close must not match at 09:35")
	}
	// At 10:30 the cumulative bar reaches +6%; the condition becomes true only
	// after that minute is visible.
	bar2 := base.apply(st, model.MinuteBar{
		TS: "10:30", Open: 10.2, High: 10.7, Low: 10.15, Close: 10.6, Volume: 2000,
	}, "2026-12-01")
	if math.Abs(bar2.PctChg-6) > 1e-9 {
		t.Fatalf("10:30 pct_chg=%v, want 6", bar2.PctChg)
	}
	ir2 := model.StrategyIR{Version: 1, Logic: "and", Conditions: []model.StrategyCondition{
		{Field: model.FieldPctChg, Op: "gt", Value: 5.0},
	}}
	if ok, _ := EvaluateIR(ir2, bar2); !ok {
		t.Fatal("IR should match at 10:30 once cumulative pct exceeds 5")
	}
}

func TestMinuteReplayEntryNotBeforeSignalMinute(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Execution.Level = "minute"
	cfg.Execution.SignalMode = model.SignalModeMinuteReplay
	cfg.Size.InitialCapital = 100_000
	cfg.Rules = []model.TradeActionRule{{
		ID: "entry", Action: "open",
		Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "at_limit_up", Op: "eq", Value: true},
		}},
	}}
	plan := &backtestPlan{dates: []string{"2026-12-01"}, eligible: map[string]bool{"2026-12-01": true}}
	e := newBacktestEngine(1, testBacktestIR(), cfg, plan)
	e.signalStarts = map[string]string{"000001": "10:30"}
	e.MinuteLoader = func(code string) ([]model.MinuteBar, bool) {
		if code != "000001" {
			return nil, false
		}
		return []model.MinuteBar{
			{TS: "09:35", Open: 10.5, High: 11, Low: 10.4, Close: 11, Volume: 100},
			{TS: "10:30", Open: 11, High: 11, Low: 10.7, Close: 11, Volume: 100},
		}, true
	}
	input := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": testBar("000001", 10.4, 11, 10.3, 11, 10),
	}}
	e.processDay("2026-12-01", 0, input, true, map[string]bool{"000001": true})
	if e.buys != 1 || len(e.orders) != 1 {
		t.Fatalf("buys=%d orders=%d, want 1/1", e.buys, len(e.orders))
	}
	if e.orders[0].Minute != "10:30" {
		t.Fatalf("entry minute=%q, want 10:30 (not before signal)", e.orders[0].Minute)
	}
}

func TestMinuteReplayMissingMinutesSkipsWithoutDailyFallback(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Execution.Level = "minute"
	cfg.Execution.SignalMode = model.SignalModeMinuteReplay
	cfg.Size.InitialCapital = 100_000
	cfg.Rules = []model.TradeActionRule{{
		ID: "entry", Action: "open",
		Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "at_limit_up", Op: "eq", Value: true},
		}},
	}, {
		ID: "exit", Action: "clear", At: "close",
		Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "holding_days", Op: "gte", Value: 1.0},
		}},
	}}
	plan := &backtestPlan{dates: []string{"2026-12-01", "2026-12-02"}, eligible: map[string]bool{"2026-12-02": true}}
	e := newBacktestEngine(1, testBacktestIR(), cfg, plan)
	e.MinuteLoader = func(string) ([]model.MinuteBar, bool) { return nil, false }
	// Entry candidate with no minutes: skip, never fall back to daily solver.
	input := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": testBar("000001", 10.4, 11, 10.3, 11, 10),
	}}
	e.processDay("2026-12-02", 1, input, true, map[string]bool{"000001": true})
	if e.buys != 0 || e.skipped["minute_missing"] == 0 {
		t.Fatalf("missing-minute entry: buys=%d skipped=%v", e.buys, e.skipped)
	}
	// Held position with no minutes must also skip exit rather than use daily close.
	e.Positions["000001"] = &btPosition{
		Code: "000001", Name: "x", Board: "main", Shares: 1000, Cost: 10000, EntryCost: 10000,
		Tranches: 1, EntryIndex: 0, LastAddIndex: -1, LastPrice: 10,
		Lots: []btLot{{Date: "2026-12-01", Shares: 1000, Cost: 10000}},
	}
	e.skipped = map[string]int{}
	e.processDay("2026-12-02", 1, input, false, nil)
	if e.sells != 0 || e.Positions["000001"] == nil || e.Positions["000001"].Shares != 1000 {
		t.Fatalf("missing-minute exit must not fall back: sells=%d pos=%+v", e.sells, e.Positions["000001"])
	}
	if e.skipped["minute_missing"] == 0 {
		t.Fatalf("missing-minute exit should record minute_missing skip: %v", e.skipped)
	}
}
