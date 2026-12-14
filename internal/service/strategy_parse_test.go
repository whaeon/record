package service

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/whaeon/record/internal/model"
)

// key flattens one condition for order-insensitive comparison.
func key(c model.StrategyCondition) string {
	return fmt.Sprintf("%s|%s|%d|%v", c.Field, c.Op, c.Window, c.Value)
}

func conditionSet(ir model.StrategyIR) map[string]bool {
	out := map[string]bool{}
	for _, c := range ir.Conditions {
		out[key(c)] = true
	}
	return out
}

func wantSet(conds ...model.StrategyCondition) map[string]bool {
	out := map[string]bool{}
	for _, c := range conds {
		out[key(c)] = true
	}
	return out
}

func TestParseSynonyms(t *testing.T) {
	cases := []string{"非ST", "不是ST", "去除ST", "排除ST", "不要ST", "避开ST", "规避ST"}
	want := wantSet(model.StrategyCondition{Field: model.FieldIsST, Op: "eq", Value: false})
	for _, text := range cases {
		ir, _, warnings, err := ParseStrategyText(text, nil)
		if err != nil {
			t.Fatalf("%q: %v", text, err)
		}
		if len(warnings) > 0 {
			t.Fatalf("%q: unexpected warnings %v", text, warnings)
		}
		if !reflect.DeepEqual(conditionSet(ir), want) {
			t.Fatalf("%q: got %v", text, conditionSet(ir))
		}
	}
}

func TestParseChineseNumbers(t *testing.T) {
	ir, _, warnings, err := ParseStrategyText("自由流通市值二十亿到一百五十亿", nil)
	if err != nil || len(warnings) > 0 {
		t.Fatalf("err=%v warnings=%v", err, warnings)
	}
	want := wantSet(model.StrategyCondition{
		Field: model.FieldFreeFloatCap, Op: "between", Value: []any{20.0, 150.0},
	})
	if !reflect.DeepEqual(conditionSet(ir), want) {
		t.Fatalf("got %v", conditionSet(ir))
	}
}

func TestParseChineseRangeWithoutUnitOnFirst(t *testing.T) {
	ir, _, warnings, err := ParseStrategyText("自由流通市值在二十至一百五十亿之间", nil)
	if err != nil || len(warnings) > 0 {
		t.Fatalf("err=%v warnings=%v", err, warnings)
	}
	want := wantSet(model.StrategyCondition{
		Field: model.FieldFreeFloatCap, Op: "between", Value: []any{20.0, 150.0},
	})
	if !reflect.DeepEqual(conditionSet(ir), want) {
		t.Fatalf("got %v", conditionSet(ir))
	}
}

func TestParseComparators(t *testing.T) {
	cases := []struct {
		text string
		cond model.StrategyCondition
	}{
		{"自由流通市值低于十亿", model.StrategyCondition{Field: model.FieldFreeFloatCap, Op: "lte", Value: 10.0}},
		{"股价高于25元", model.StrategyCondition{Field: model.FieldClose, Op: "gte", Value: 25.0}},
		{"涨幅低于3%", model.StrategyCondition{Field: model.FieldPctChg, Op: "lt", Value: 3.0}},
		{"连板大于2", model.StrategyCondition{Field: model.FieldConsecutive, Op: "gt", Value: 2.0}},
	}
	for _, c := range cases {
		ir, _, warnings, err := ParseStrategyText(c.text, nil)
		if err != nil || len(warnings) > 0 {
			t.Fatalf("%q: err=%v warnings=%v", c.text, err, warnings)
		}
		want := wantSet(c.cond)
		if !reflect.DeepEqual(conditionSet(ir), want) {
			t.Fatalf("%q: got %v", c.text, conditionSet(ir))
		}
	}
}

func TestParseLexiconSynonymAndClause(t *testing.T) {
	lex := &ParseLexicon{
		Synonyms: map[string]string{"盘子": "流通市值"},
		Clauses: map[string][]model.StrategyCondition{
			"小盘股": {{Field: model.FieldFreeFloatCap, Op: "lte", Value: 50.0}},
		},
	}
	ir, _, warnings, err := ParseStrategyText("盘子二十到五十亿,小盘股", lex)
	if err != nil || len(warnings) > 0 {
		t.Fatalf("err=%v warnings=%v", err, warnings)
	}
	want := wantSet(
		model.StrategyCondition{Field: model.FieldFreeFloatCap, Op: "between", Value: []any{20.0, 50.0}},
		model.StrategyCondition{Field: model.FieldFreeFloatCap, Op: "lte", Value: 50.0},
	)
	if !reflect.DeepEqual(conditionSet(ir), want) {
		t.Fatalf("got %v", conditionSet(ir))
	}
}

func TestParseWindowRange(t *testing.T) {
	ir, _, warnings, err := ParseStrategyText("最近10个交易日内区间最高价超过区间最低价15%", nil)
	if err != nil || len(warnings) > 0 {
		t.Fatalf("err=%v warnings=%v", err, warnings)
	}
	// 同花顺口径：文本里的「最高价超过最低价」折算为区间振幅。
	want := wantSet(model.StrategyCondition{
		Field: model.FieldWindowAmplitudePct, Op: "gt", Window: 10, Value: 15.0,
	})
	if !reflect.DeepEqual(conditionSet(ir), want) {
		t.Fatalf("got %v", conditionSet(ir))
	}
}

func TestParsePrevLimitUp(t *testing.T) {
	cases := map[string]bool{
		"昨日涨停":     true,
		"昨日的涨停":    true,
		"昨日的涨停板":   true,
		"上一交易日的涨停": true,
		"上个交易日未涨停": false,
		"昨天没涨停":    false,
		"昨日没有涨停":   false,
	}
	for text, wantVal := range cases {
		ir, _, warnings, err := ParseStrategyText(text, nil)
		if err != nil || len(warnings) > 0 {
			t.Fatalf("%q: err=%v warnings=%v", text, err, warnings)
		}
		want := wantSet(model.StrategyCondition{Field: model.FieldPrevLimitUp, Op: "eq", Value: wantVal})
		if !reflect.DeepEqual(conditionSet(ir), want) {
			t.Fatalf("%q: got %v", text, conditionSet(ir))
		}
	}
}

func TestParseUnknownIsRecordedNotFatal(t *testing.T) {
	ir, _, warnings, err := ParseStrategyText("非ST,近期有资金流入", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(ir.Conditions) != 1 {
		t.Fatalf("expected 1 recognised condition, got %v", ir.Conditions)
	}
	if len(warnings) != 1 {
		t.Fatalf("expected 1 warning, got %v", warnings)
	}
}

func TestParseAllUnknownSavesEmptyIR(t *testing.T) {
	ir, explanation, warnings, err := ParseStrategyText("有资金流入", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(ir.Conditions) != 0 || len(explanation) != 0 {
		t.Fatalf("expected empty IR, got %v", ir.Conditions)
	}
	if len(warnings) != 1 {
		t.Fatalf("expected warning, got %v", warnings)
	}
}

func TestParseWindowRangeVsAmplitude(t *testing.T) {
	// 同花顺口径的「区间振幅」：分母是区间前收。
	ir, _, warnings, err := ParseStrategyText("近10个交易日区间振幅(%) > 15", nil)
	if err != nil || len(warnings) > 0 {
		t.Fatalf("amplitude parse: %v %v", err, warnings)
	}
	if len(ir.Conditions) != 1 {
		t.Fatalf("amplitude conditions = %d", len(ir.Conditions))
	}
	c := ir.Conditions[0]
	if c.Field != model.FieldWindowAmplitudePct || c.Window != 10 || c.Value != 15.0 {
		t.Fatalf("amplitude condition = %+v", c)
	}

	// 「最高价超过最低价」也按同花顺口径解析为区间振幅。
	ir2, _, warnings2, err := ParseStrategyText("最近10个交易日内区间最高价超过区间最低价15%", nil)
	if err != nil || len(warnings2) > 0 {
		t.Fatalf("range parse: %v %v", err, warnings2)
	}
	c2 := ir2.Conditions[0]
	if c2.Field != model.FieldWindowAmplitudePct || c2.Window != 10 || c2.Value != 15.0 {
		t.Fatalf("range condition = %+v", c2)
	}
}
