package service

import (
	"testing"

	"github.com/whaeon/record/internal/condition"
	"github.com/whaeon/record/internal/model"
)

func prevTestBar(code string, open, high, low, close, pre float64) model.SelectionBar {
	return model.SelectionBar{
		Code: code, Name: code, Board: "main", IsST: false,
		Open: open, High: high, Low: low, Close: close, PreClose: pre,
	}
}

func TestComputePrevDayStatus(t *testing.T) {
	cases := []struct {
		name string
		bar  model.SelectionBar
		want string
	}{
		{
			name: "one-word limit-up",
			bar:  prevTestBar("000002", 11, 11, 11, 11, 10),
			want: condition.PrevDayStatusOneWordUp,
		},
		{
			name: "sealed limit-up that opened board",
			bar:  prevTestBar("000001", 10.2, 11, 10.1, 11, 10),
			want: condition.PrevDayStatusLimitUp,
		},
		{
			name: "failed limit-up",
			bar:  prevTestBar("000003", 10.2, 11, 10.1, 10.5, 10),
			want: condition.PrevDayStatusFailedLimit,
		},
		{
			name: "limit-down",
			bar:  prevTestBar("000004", 9.2, 9.4, 9, 9, 10),
			want: condition.PrevDayStatusLimitDown,
		},
		{
			name: "one-word limit-down",
			bar:  prevTestBar("000005", 9, 9, 9, 9, 10),
			want: condition.PrevDayStatusOneWordDown,
		},
		{
			name: "normal day",
			bar:  prevTestBar("000006", 10, 10.2, 9.9, 10.1, 10),
			want: condition.PrevDayStatusNormal,
		},
	}
	for _, tc := range cases {
		if got := computePrevDayStatus(tc.bar, "2026-12-10"); got != tc.want {
			t.Fatalf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
}

func TestBacktestPrevDayStatusCondition(t *testing.T) {
	cfg := defaultBacktestConfig()
	plan := &backtestPlan{
		dates:    []string{"2026-12-10", "2026-12-11"},
		eligible: map[string]bool{"2026-12-11": true},
	}
	e := newBacktestEngine(1, model.StrategyIR{}, cfg, plan)
	e.setPreviousDayInput(&SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": prevTestBar("000001", 10.2, 11, 10.1, 11, 10),   // 涨停
		"000002": prevTestBar("000002", 11, 11, 11, 11, 10),       // 一字板
		"000003": prevTestBar("000003", 10.2, 11, 10.1, 10.5, 10), // 炸板
		"000004": prevTestBar("000004", 9.2, 9.4, 9, 9, 10),       // 跌停
		"000005": prevTestBar("000005", 9, 9, 9, 9, 10),           // 一字跌停
		"000006": prevTestBar("000006", 10, 10.2, 9.9, 10.1, 10),  // 正常
	}}, "2026-12-10")

	statusOf := func(code string) string {
		bar := testBar(code, 10.4, 11, 10.3, 11, 10)
		ctx := e.entryTradeContext(bar, 10.4, 11, 9)
		status, ok := tradeConditionContext{c: ctx}.Enum(model.FieldPrevDayStatus, 0, 0)
		if !ok {
			t.Fatalf("%s: prev_day_status missing", code)
		}
		return status
	}
	want := map[string]string{
		"000001": condition.PrevDayStatusLimitUp,
		"000002": condition.PrevDayStatusOneWordUp,
		"000003": condition.PrevDayStatusFailedLimit,
		"000004": condition.PrevDayStatusLimitDown,
		"000005": condition.PrevDayStatusOneWordDown,
		"000006": condition.PrevDayStatusNormal,
	}
	for code, expect := range want {
		if got := statusOf(code); got != expect {
			t.Fatalf("%s: prev_day_status=%q want %q", code, got, expect)
		}
		bar := testBar(code, 10.4, 11, 10.3, 11, 10)
		ctx := e.entryTradeContext(bar, 10.4, 11, 9)
		if !evalTradeRule(model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: model.FieldPrevDayStatus, Op: "eq", Value: expect},
		}}, ctx) {
			t.Fatalf("%s: condition eq %q should match", code, expect)
		}
		if evalTradeRule(model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: model.FieldPrevDayStatus, Op: "neq", Value: expect},
		}}, ctx) {
			t.Fatalf("%s: condition neq %q should not match", code, expect)
		}
	}

	// Without loaded T-1 data, prev_day_status is missing and even neq fails.
	missing := newBacktestEngine(1, model.StrategyIR{}, cfg, &backtestPlan{})
	bar := testBar("000001", 10.4, 11, 10.3, 11, 10)
	ctx := missing.entryTradeContext(bar, 10.4, 11, 9)
	if evalTradeRule(model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
		{Field: model.FieldPrevDayStatus, Op: "neq", Value: condition.PrevDayStatusLimitUp},
	}}, ctx) {
		t.Fatal("missing previous-day data must not match prev_day_status neq")
	}
}

func TestTradeRulesUsePrevDayState(t *testing.T) {
	if tradeRulesUsePrevDayState([]model.TradeActionRule{
		{Action: "add", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: "prev_sealed", Op: "eq", Value: true},
		}}},
	}) {
		t.Fatal("position prev_sealed should not trigger T-1 market input loading")
	}
	if !tradeRulesUsePrevDayState([]model.TradeActionRule{
		{Action: "open", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
			{Field: model.FieldPrevDayStatus, Op: "eq", Value: condition.PrevDayStatusLimitUp},
		}}},
	}) {
		t.Fatal("prev_day_status should require T-1 data loading")
	}
}
