package service

import (
	"testing"

	"github.com/whaeon/record/internal/model"
)

func TestEvaluateIRReturnsEvidence(t *testing.T) {
	bar := model.SelectionBar{
		Code: "000001", Board: "main", ListDate: "2020-01-01", ListDays: 1800,
		Open: 10.2, High: 11, Low: 9.5, Close: 10.8, PreClose: 10, PctChg: 8,
		OpenPct: 2, HighRatio: 1.1, IsST: false,
	}
	ir := model.StrategyIR{Version: 1, Logic: "and", Conditions: []model.StrategyCondition{
		{Field: model.FieldPctChg, Op: "gt", Value: 5.0},
		{Field: model.FieldClose, Op: "lte", Value: 10.0},
		{Field: model.FieldIsST, Op: "eq", Value: false},
		{Field: model.FieldFreeFloatCap, Op: "gte", Value: 10.0},
	}}
	ok, results := EvaluateIR(ir, bar)
	if ok {
		t.Fatalf("expected overall mismatch")
	}
	if len(results) != 4 {
		t.Fatalf("expected 4 results, got %d", len(results))
	}
	if !results[0].Pass || results[0].Actual != 8.0 {
		t.Fatalf("pct condition: %+v", results[0])
	}
	if results[1].Pass || results[1].Actual != 10.8 {
		t.Fatalf("close condition: %+v", results[1])
	}
	if !results[2].Pass || results[2].Actual != false {
		t.Fatalf("is_st condition: %+v", results[2])
	}
	if !results[3].Missing || results[3].Pass {
		t.Fatalf("missing free float should fail and be marked missing: %+v", results[3])
	}
}

func TestEvaluateIRPrevConsecutiveCount(t *testing.T) {
	ir := model.StrategyIR{Version: 1, Logic: "and", Conditions: []model.StrategyCondition{
		{Field: model.FieldPrevConsecutive, Op: "eq", Value: 1.0},
	}}
	bar := model.SelectionBar{Code: "000001", PrevLimitUp: true, PrevConsecutiveCount: ptrI(1)}
	ok, results := EvaluateIR(ir, bar)
	if !ok || len(results) != 1 || !results[0].Pass || results[0].Actual != 1.0 || results[0].Missing {
		t.Fatalf("prev consecutive match: ok=%v results=%+v", ok, results)
	}
	bar.PrevConsecutiveCount = ptrI(2)
	if ok, results = EvaluateIR(ir, bar); ok || results[0].Missing || results[0].Actual != 2.0 {
		t.Fatalf("prev consecutive mismatch: ok=%v results=%+v", ok, results)
	}
	// Absent count (yesterday not limit-up, or upstream left it empty) is
	// missing and must fail rather than be treated as 0.
	bar.PrevConsecutiveCount = nil
	if ok, results = EvaluateIR(ir, bar); ok || !results[0].Missing {
		t.Fatalf("missing prev consecutive should fail as missing: ok=%v results=%+v", ok, results)
	}
}

func TestApplyPreviousLimitUp(t *testing.T) {
	input := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": {Code: "000001"},
		"000002": {Code: "000002"},
		"000003": {Code: "000003"},
	}}
	streaks := map[string]*int{
		"000001": ptrI(1),
		"000002": nil,
		"999999": ptrI(1), // not in today's bars
	}
	applyPreviousLimitUp(input, streaks)
	if !input.Bars["000001"].PrevLimitUp || input.Bars["000001"].PrevConsecutiveCount == nil || *input.Bars["000001"].PrevConsecutiveCount != 1 {
		t.Fatalf("000001 = %+v", input.Bars["000001"])
	}
	if !input.Bars["000002"].PrevLimitUp || input.Bars["000002"].PrevConsecutiveCount != nil {
		t.Fatalf("000002 = %+v", input.Bars["000002"])
	}
	if input.Bars["000003"].PrevLimitUp || input.Bars["000003"].PrevConsecutiveCount != nil {
		t.Fatalf("000003 = %+v", input.Bars["000003"])
	}
}

func TestApplyPreviousLimitDown(t *testing.T) {
	input := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": {Code: "000001"},
		"000002": {Code: "000002"},
	}}
	applyPreviousLimitDown(input, map[string]bool{"000001": true, "999999": true})
	if !input.Bars["000001"].PrevLimitDown {
		t.Fatalf("000001 should be previous-day limit-down: %+v", input.Bars["000001"])
	}
	if input.Bars["000002"].PrevLimitDown {
		t.Fatalf("000002 should not be previous-day limit-down: %+v", input.Bars["000002"])
	}
	ir := model.StrategyIR{Version: 1, Logic: "and", Conditions: []model.StrategyCondition{
		{Field: model.FieldPrevLimitDown, Op: "eq", Value: true},
	}}
	if ok, res := EvaluateIR(ir, input.Bars["000001"]); !ok || len(res) != 1 || !res[0].Pass {
		t.Fatalf("prev_limit_down eq true should pass: ok=%v res=%+v", ok, res)
	}
	if ok, _ := EvaluateIR(ir, input.Bars["000002"]); ok {
		t.Fatal("prev_limit_down eq true should fail for other codes")
	}
}

func TestApplyDerivedFailedLimits(t *testing.T) {
	input := &SelectionInput{Bars: map[string]model.SelectionBar{
		"main_failed": {Code: "main_failed", Board: "main", PreClose: 10, High: 11.0, Close: 10.5},
		"main_sealed": {Code: "main_sealed", Board: "main", PreClose: 10, High: 11.0, Close: 11.0},
		"main_below":  {Code: "main_below", Board: "main", PreClose: 10, High: 10.9, Close: 10.2},
		"main_st":     {Code: "main_st", Board: "main", IsST: true, PreClose: 10, High: 10.5, Close: 10.1},
		"gem_failed":  {Code: "gem_failed", Board: "gem", PreClose: 10, High: 12.0, Close: 11.0},
		"gem_below":   {Code: "gem_below", Board: "gem", PreClose: 10, High: 11.9, Close: 11.0},
		"bse_failed":  {Code: "bse_failed", Board: "bse", PreClose: 10, High: 13.0, Close: 12.9},
	}}
	applyDerivedFailedLimits(input, "2026-10-30")
	want := map[string]bool{
		"main_failed": true,
		"main_sealed": false,
		"main_below":  false,
		"main_st":     false,
		"gem_failed":  true,
		"gem_below":   false,
		"bse_failed":  true,
	}
	for code, expected := range want {
		if got := input.Bars[code].IsFailedLimit; got != expected {
			t.Fatalf("%s IsFailedLimit=%v, want %v", code, got, expected)
		}
	}
}
