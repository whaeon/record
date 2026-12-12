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
