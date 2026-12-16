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
