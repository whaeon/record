package service

import (
	"context"
	"fmt"
	"math"
	"testing"

	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/repository"
)

func TestNormalizeVariantKinds(t *testing.T) {
	all, err := NormalizeVariantKinds(nil)
	if err != nil || len(all) != 4 {
		t.Fatalf("default kinds=%v err=%v", all, err)
	}
	got, err := NormalizeVariantKinds([]string{"fees_x2", "fees_x2", " DELAY_1D "})
	if err != nil || len(got) != 2 || got[0] != "fees_x2" || got[1] != "delay_1d" {
		t.Fatalf("normalized=%v err=%v", got, err)
	}
	if _, err := NormalizeVariantKinds([]string{"bogus"}); err == nil {
		t.Fatal("unknown variant kind accepted")
	}
	if _, err := NormalizeVariantKinds([]string{""}); err == nil {
		t.Fatal("empty variant kinds accepted")
	}
}

func TestBuildVariantConfigs(t *testing.T) {
	base := defaultBacktestConfig()
	base.Fees = model.BacktestFees{
		CommissionRate: 0.00025, MinCommission: 5, StampRate: 0.0005,
		TransferRate: 0.00001, Slippage: 0.001, ImpactCoef: 0.02,
	}
	base.Fill = model.BacktestFill{Mode: model.FillModeProbability, FillProbability: 0.8, QueueMaxAttempts: 1, QueueTimeoutMinutes: 30}

	fees, err := BuildVariantConfig(base, VariantFeesX2)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(fees.Fees.CommissionRate-0.0005) > 1e-12 || fees.Fees.MinCommission != 10 ||
		math.Abs(fees.Fees.StampRate-0.001) > 1e-12 || math.Abs(fees.Fees.TransferRate-0.00002) > 1e-12 {
		t.Fatalf("fees_x2=%+v", fees.Fees)
	}
	if fees.Fees.Slippage != base.Fees.Slippage || fees.Fees.ImpactCoef != base.Fees.ImpactCoef {
		t.Fatalf("fees_x2 changed slippage: %+v", fees.Fees)
	}
	if base.Fees.MinCommission != 5 {
		t.Fatal("base config was mutated")
	}

	slippage, err := BuildVariantConfig(base, VariantSlippageX2)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(slippage.Fees.Slippage-0.002) > 1e-12 || math.Abs(slippage.Fees.ImpactCoef-0.04) > 1e-12 {
		t.Fatalf("slippage_x2=%+v", slippage.Fees)
	}
	if slippage.Fees.MinCommission != base.Fees.MinCommission {
		t.Fatalf("slippage_x2 changed non-slippage fees: %+v", slippage.Fees)
	}
	// Double is capped at 1 (100%) to remain a valid config.
	capBase := base
	capBase.Fees.Slippage = 0.6
	capBase.Fees.ImpactCoef = 0.8
	capped, err := BuildVariantConfig(capBase, VariantSlippageX2)
	if err != nil {
		t.Fatal(err)
	}
	if capped.Fees.Slippage != 1 || capped.Fees.ImpactCoef != 1 {
		t.Fatalf("capped slippage=%+v, want 1/1", capped.Fees)
	}

	discount, err := BuildVariantConfig(base, VariantProbabilityDiscount)
	if err != nil {
		t.Fatal(err)
	}
	if discount.Fill.Mode != model.FillModeProbability || math.Abs(discount.Fill.FillProbability-0.4) > 1e-12 {
		t.Fatalf("probability_discount=%+v, want probability 0.4", discount.Fill)
	}
	touchBase := base
	touchBase.Fill = model.BacktestFill{Mode: model.FillModeTouch}
	discountTouch, err := BuildVariantConfig(touchBase, VariantProbabilityDiscount)
	if err != nil {
		t.Fatal(err)
	}
	if discountTouch.Fill.Mode != model.FillModeProbability || discountTouch.Fill.FillProbability != 0.5 {
		t.Fatalf("touch discount=%+v, want probability 0.5", discountTouch.Fill)
	}

	// next_day delay increments; minute_replay maps to next_day with no extra delay.
	nextBase := base
	nextBase.Execution.SignalMode = model.SignalModeNextDay
	delayed, err := BuildVariantConfig(nextBase, VariantDelay1D)
	if err != nil {
		t.Fatal(err)
	}
	if delayed.Execution.SignalMode != model.SignalModeNextDay || delayed.Execution.SignalDelayDays != 1 {
		t.Fatalf("delay next_day=%+v", delayed.Execution)
	}
	replayBase := base
	replayBase.Execution.SignalMode = model.SignalModeMinuteReplay
	replayBase.Execution.Level = "minute"
	replayDelayed, err := BuildVariantConfig(replayBase, VariantDelay1D)
	if err != nil {
		t.Fatal(err)
	}
	if replayDelayed.Execution.SignalMode != model.SignalModeNextDay || replayDelayed.Execution.SignalDelayDays != 0 {
		t.Fatalf("delay minute_replay=%+v, want next_day delay0", replayDelayed.Execution)
	}

	if _, err := BuildVariantConfig(base, "unknown"); err == nil {
		t.Fatal("unknown variant built")
	}
}

func TestSignalDelayOneDayMapping(t *testing.T) {
	dates := tradingDaysBetween("2026-12-01", "2026-12-09")
	if len(dates) < 4 {
		t.Fatalf("test calendar dates=%v", dates)
	}
	plan := &backtestPlan{dates: dates, eligible: map[string]bool{}}
	for _, d := range dates {
		plan.eligible[d] = true
	}
	baseMap, baseSignals := mapNextDaySignalDatesDelay(plan, 0)
	if baseMap[dates[0]] != "" || baseSignals[0] != "" {
		// first day has no mapping; map value missing is empty
	}
	if _, ok := baseMap[dates[0]]; ok {
		t.Fatalf("delay0 first day should have no signal: %v", baseMap)
	}
	if baseMap[dates[1]] != dates[0] {
		t.Fatalf("delay0 trade date %s signal=%q, want %s", dates[1], baseMap[dates[1]], dates[0])
	}
	delayedMap, _ := mapNextDaySignalDatesDelay(plan, 1)
	if _, ok := delayedMap[dates[0]]; ok {
		t.Fatalf("delay1 first day should have no signal")
	}
	if _, ok := delayedMap[dates[1]]; ok {
		t.Fatalf("delay1 second day should not have an in-range signal (needs 2 prior days): %v", delayedMap)
	}
	if delayedMap[dates[2]] != dates[0] {
		t.Fatalf("delay1 trade date %s signal=%q, want %s", dates[2], delayedMap[dates[2]], dates[0])
	}
	if delayedMap[dates[3]] != dates[1] {
		t.Fatalf("delay1 trade date %s signal=%q, want %s", dates[3], delayedMap[dates[3]], dates[1])
	}
}

func TestCreateVariantRunsDoesNotOverwriteBase(t *testing.T) {
	_, db, userID, _, cleanup := setupExecutionUser(t)
	defer cleanup()
	ctx := context.Background()
	baseCfg := defaultBacktestConfig()
	baseCfg.Size.InitialCapital = 100_000
	base := &model.BacktestRun{
		StrategyID: 123, StrategyName: "变体基准", RevisionID: 456,
		From: "2026-11-01", To: "2026-11-30", Status: "success",
		Config: baseCfg, IR: model.StrategyIR{Version: 1, Logic: "and"},
		Summary:      model.BacktestSummary{InitialCapital: 100_000, FinalEquity: 105_000},
		DataVersions: map[string]any{"signal_mode": "next_day"},
		CreatedAt:    nowISO(), FinishedAt: nowISO(),
	}
	var variants []*model.BacktestRun
	err := withUserSchemaConn(ctx, db, userID, func(uctx context.Context) error {
		runs := repository.NewBacktestRepository(db)
		if err := runs.Create(uctx, base); err != nil {
			return err
		}
		svc := &BacktestService{db: db, runs: runs}
		created, err := svc.createVariantRuns(uctx, base, nil)
		if err != nil {
			return err
		}
		variants = created
		list, err := svc.ListVariants(uctx, base.ID)
		if err != nil {
			return err
		}
		if len(list) != 4 {
			return fmt.Errorf("listed variants=%d, want 4", len(list))
		}
		got, err := runs.Get(uctx, base.ID)
		if err != nil {
			return err
		}
		if got.Status != "success" || got.Config.Fees.MinCommission != baseCfg.Fees.MinCommission {
			return fmt.Errorf("base run mutated: %+v", got)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("create variant runs: %v", err)
	}
	if len(variants) != 4 {
		t.Fatalf("created=%d, want 4", len(variants))
	}
	byKind := map[string]*model.BacktestRun{}
	for _, v := range variants {
		if v.ParentRunID != base.ID || v.Status != "pending" || v.StrategyID != base.StrategyID || v.From != base.From || v.To != base.To {
			t.Fatalf("bad variant metadata: %+v", v)
		}
		byKind[v.VariantKind] = v
	}
	if fees := byKind[VariantFeesX2]; fees == nil || fees.Config.Fees.MinCommission != baseCfg.Fees.MinCommission*2 {
		t.Fatalf("fees_x2 variant=%+v", fees)
	}
	if delay := byKind[VariantDelay1D]; delay == nil || delay.Config.Execution.SignalDelayDays != 1 {
		t.Fatalf("delay variant=%+v", delay)
	}
	if prob := byKind[VariantProbabilityDiscount]; prob == nil || prob.Config.Fill.FillProbability != 0.5 {
		t.Fatalf("probability variant=%+v", prob)
	}
}
