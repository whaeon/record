package service

import (
	"testing"

	"github.com/whaeon/record/internal/model"
)

func TestBacktestFillModelConfigDefaults(t *testing.T) {
	cfg := defaultBacktestConfig()
	if cfg.Fill.Mode != model.FillModeProbability || cfg.Fill.FillProbability != 1 {
		t.Fatalf("default fill=%+v, want probability@1", cfg.Fill)
	}
	if cfg.Fill.QueueMaxAttempts != 1 || cfg.Fill.QueueTimeoutMinutes != 30 {
		t.Fatalf("default queue params=%+v", cfg.Fill)
	}
	got := normalizeBacktestConfig(model.BacktestConfig{Version: 2})
	if got.Fill.Mode != model.FillModeProbability || got.Fill.FillProbability != 1 || got.Fill.QueueMaxAttempts != 1 || got.Fill.QueueTimeoutMinutes != 30 {
		t.Fatalf("normalized fill=%+v", got.Fill)
	}
	cfg.Fill.Mode = "bogus"
	if err := validateBacktestConfig(cfg); err == nil {
		t.Fatal("invalid fill.mode accepted")
	}
	cfg.Fill.Mode = model.FillModeProbability
	cfg.Fill.FillProbability = 1.2
	if err := validateBacktestConfig(cfg); err == nil {
		t.Fatal("fill_probability > 1 accepted")
	}
	cfg.Fill.FillProbability = 0.5
	cfg.Fill.QueueMaxAttempts = 0
	if err := validateBacktestConfig(cfg); err == nil {
		t.Fatal("queue_max_attempts=0 accepted")
	}
	cfg.Fill.QueueMaxAttempts = 1
	cfg.Fill.QueueTimeoutMinutes = -1
	if err := validateBacktestConfig(cfg); err == nil {
		t.Fatal("negative queue timeout accepted")
	}
	cfg.Fill.QueueTimeoutMinutes = 30
	cfg.Fill.QueueMinTurnoverPct = 20
	cfg.Fill.QueueMaxTurnoverPct = 10
	if err := validateBacktestConfig(cfg); err == nil {
		t.Fatal("min turnover > max turnover accepted")
	}
}

func TestProbabilityBoardFillZeroAndOne(t *testing.T) {
	newEngine := func(prob float64) *backtestEngine {
		cfg := defaultBacktestConfig()
		cfg.Size.InitialCapital = 100_000
		cfg.Fill.Mode = model.FillModeProbability
		cfg.Fill.FillProbability = prob
		cfg.Rules = []model.TradeActionRule{{
			ID: "entry", Action: "open",
			Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
				{Field: "at_limit_up", Op: "eq", Value: true},
			}},
		}}
		plan := &backtestPlan{dates: []string{"2026-12-01"}, eligible: map[string]bool{"2026-12-01": true}}
		e := newBacktestEngine(42, testBacktestIR(), cfg, plan)
		input := &SelectionInput{Bars: map[string]model.SelectionBar{
			"000001": testBar("000001", 10.4, 11, 10.3, 11, 10),
		}}
		e.processDay("2026-12-01", 0, input, true, map[string]bool{"000001": true})
		return e
	}
	zero := newEngine(0)
	if zero.buys != 0 || len(zero.orders) != 0 {
		t.Fatalf("probability 0 bought: buys=%d orders=%d", zero.buys, len(zero.orders))
	}
	if zero.skipped["board_unfilled"] == 0 {
		t.Fatalf("probability 0 skips=%v, want board_unfilled", zero.skipped)
	}
	one := newEngine(1)
	if one.buys != 1 || len(one.orders) != 1 {
		t.Fatalf("probability 1 buys=%d orders=%d, want 1/1", one.buys, len(one.orders))
	}
}

func TestProbabilityBoardFillDeterministicPerRun(t *testing.T) {
	runOnce := func(seed int64) int {
		cfg := defaultBacktestConfig()
		cfg.Size.InitialCapital = 100_000
		cfg.Fill.Mode = model.FillModeProbability
		cfg.Fill.FillProbability = 0.5
		cfg.Rules = []model.TradeActionRule{{
			ID: "entry", Action: "open",
			Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
				{Field: "at_limit_up", Op: "eq", Value: true},
			}},
		}}
		plan := &backtestPlan{dates: []string{"2026-12-01"}, eligible: map[string]bool{"2026-12-01": true}}
		e := newBacktestEngine(seed, testBacktestIR(), cfg, plan)
		input := &SelectionInput{Bars: map[string]model.SelectionBar{
			"000001": testBar("000001", 10.4, 11, 10.3, 11, 10),
		}}
		e.processDay("2026-12-01", 0, input, true, map[string]bool{"000001": true})
		return e.buys
	}
	first := runOnce(777)
	for i := 0; i < 3; i++ {
		if got := runOnce(777); got != first {
			t.Fatalf("same run seed outcome changed: first=%d run%d=%d", first, i, got)
		}
	}
}

func TestQueueModeDailyAndTurnoverConstraints(t *testing.T) {
	run := func(bar model.SelectionBar, fill model.BacktestFill) *backtestEngine {
		cfg := defaultBacktestConfig()
		cfg.Size.InitialCapital = 100_000
		cfg.Fill = fill
		cfg.Rules = []model.TradeActionRule{{
			ID: "entry", Action: "open",
			Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
				{Field: "at_limit_up", Op: "eq", Value: true},
			}},
		}}
		plan := &backtestPlan{dates: []string{"2026-12-01"}, eligible: map[string]bool{"2026-12-01": true}}
		e := newBacktestEngine(7, testBacktestIR(), cfg, plan)
		input := &SelectionInput{Bars: map[string]model.SelectionBar{"000001": bar}}
		e.processDay("2026-12-01", 0, input, true, map[string]bool{"000001": true})
		return e
	}
	base := model.BacktestFill{
		Mode: model.FillModeQueue, QueueMaxAttempts: 1, QueueTimeoutMinutes: 30,
		QueueMinTurnoverPct: 5, QueueMaxTurnoverPct: 25,
	}
	opened := testBar("000001", 10.4, 11, 10.3, 10.8, 10)
	e := run(opened, base)
	if e.buys != 0 || e.skipped["board_unfilled"] == 0 {
		t.Fatalf("queue open-board close not sealed: buys=%d skipped=%v", e.buys, e.skipped)
	}
	sealed := testBar("000001", 10.4, 11, 10.3, 11, 10)
	sealed.FreeFloatTurnover = ptrF(10)
	if e = run(sealed, base); e.buys != 1 {
		t.Fatalf("queue sealed with turnover 10%% buys=%d, want 1", e.buys)
	}
	lowTurnover := sealed
	lowTurnover.FreeFloatTurnover = ptrF(1)
	if e = run(lowTurnover, base); e.buys != 0 || e.skipped["queue_timeout"] == 0 {
		t.Fatalf("queue low turnover: buys=%d skipped=%v, want queue_timeout", e.buys, e.skipped)
	}
	highTurnover := sealed
	highTurnover.FreeFloatTurnover = ptrF(30)
	if e = run(highTurnover, base); e.buys != 0 || e.skipped["board_unfilled"] == 0 {
		t.Fatalf("queue high turnover: buys=%d skipped=%v, want board_unfilled", e.buys, e.skipped)
	}
	oneWord := testBar("000001", 11, 11, 11, 11, 10)
	if e = run(oneWord, base); e.buys != 0 || e.skipped["open_limit"] == 0 {
		t.Fatalf("queue one-word: buys=%d skipped=%v, want open_limit", e.buys, e.skipped)
	}
}

func TestQueueModeMinuteReopenAndTimeout(t *testing.T) {
	run := func(timeout int) *backtestEngine {
		cfg := defaultBacktestConfig()
		cfg.Execution.Level = "minute"
		cfg.Size.InitialCapital = 100_000
		cfg.Fill = model.BacktestFill{
			Mode: model.FillModeQueue, QueueMaxAttempts: 1, QueueTimeoutMinutes: timeout,
		}
		cfg.Rules = []model.TradeActionRule{{
			ID: "entry", Action: "open",
			Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
				{Field: "at_limit_up", Op: "eq", Value: true},
			}},
		}}
		plan := &backtestPlan{dates: []string{"2026-12-01"}, eligible: map[string]bool{"2026-12-01": true}}
		e := newBacktestEngine(9, testBacktestIR(), cfg, plan)
		e.MinuteLoader = func(string) ([]model.MinuteBar, bool) {
			return []model.MinuteBar{
				{TS: "09:30", Open: 10.4, High: 11, Low: 10.5, Close: 11, Volume: 1000}, // first touch: queue
				{TS: "09:40", Open: 11, High: 11, Low: 11, Close: 11, Volume: 1000},     // locked, no reopen
				{TS: "09:50", Open: 11, High: 11, Low: 10.8, Close: 11, Volume: 2000},   // opens and re-seals
			}, true
		}
		bar := testBar("000001", 10.4, 11, 10.3, 11, 10)
		input := &SelectionInput{Bars: map[string]model.SelectionBar{"000001": bar}}
		e.processDay("2026-12-01", 0, input, true, map[string]bool{"000001": true})
		return e
	}
	ok := run(60)
	if ok.buys != 1 || len(ok.orders) != 1 || ok.orders[0].Minute != "09:50" {
		t.Fatalf("queue reopen fill buys=%d orders=%+v, want 1 at 09:50", ok.buys, ok.orders)
	}
	timeout := run(5) // 09:40 is 10 minutes after first touch
	if timeout.buys != 0 || timeout.skipped["queue_timeout"] == 0 {
		t.Fatalf("queue timeout buys=%d skipped=%v, want queue_timeout", timeout.buys, timeout.skipped)
	}
}

func TestQueueModeAddUsesSameModel(t *testing.T) {
	cfg := defaultBacktestConfig()
	cfg.Fill = model.BacktestFill{Mode: model.FillModeQueue, QueueMaxAttempts: 1, QueueTimeoutMinutes: 30}
	cfg.Rules = []model.TradeActionRule{{
		ID: "add", Action: "add",
		Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "holding_days", Op: "gte", Value: 1.0},
			{Field: "at_limit_up", Op: "eq", Value: true},
		}},
	}}
	plan := &backtestPlan{dates: []string{"2026-12-01", "2026-12-02"}}
	e := newBacktestEngine(3, testBacktestIR(), cfg, plan)
	e.Positions["000001"] = &btPosition{
		Code: "000001", Name: "x", Board: "main", Shares: 1000, Cost: 10000, EntryCost: 10000,
		Tranches: 1, EntryIndex: 0, LastAddIndex: -1, LastPrice: 10,
		Lots: []btLot{{Date: "2026-12-01", Shares: 1000, Cost: 10000}},
	}
	input := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": testBar("000001", 10.4, 11, 10.3, 10.8, 10),
	}}
	e.processDay("2026-12-02", 1, input, false, nil)
	if e.adds != 0 || e.skipped["board_unfilled"] == 0 {
		t.Fatalf("queue add open-board: adds=%d skipped=%v, want board_unfilled", e.adds, e.skipped)
	}
	e2 := newBacktestEngine(3, testBacktestIR(), cfg, plan)
	e2.Positions["000001"] = &btPosition{
		Code: "000001", Name: "x", Board: "main", Shares: 1000, Cost: 10000, EntryCost: 10000,
		Tranches: 1, EntryIndex: 0, LastAddIndex: -1, LastPrice: 10,
		Lots: []btLot{{Date: "2026-12-01", Shares: 1000, Cost: 10000}},
	}
	sealed := testBar("000001", 10.4, 11, 10.3, 11, 10)
	sealed.FreeFloatTurnover = ptrF(10)
	e2.processDay("2026-12-02", 1, &SelectionInput{Bars: map[string]model.SelectionBar{"000001": sealed}}, false, nil)
	if e2.adds != 1 {
		t.Fatalf("queue add sealed: adds=%d, want 1", e2.adds)
	}
}
