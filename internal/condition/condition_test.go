package condition

import (
	"strings"
	"testing"
)

type testContext struct {
	numbers map[string]float64
	bools   map[string]bool
	enums   map[string]string
	board   string
}

func (c testContext) Number(field string, window, window2 int) (float64, bool) {
	if field == "window_amplitude_pct" {
		v, ok := c.numbers["window_amplitude_pct_"+itoa(window)]
		return v, ok
	}
	v, ok := c.numbers[field]
	return v, ok
}

func (c testContext) Bool(field string, window, window2, offset int) (bool, bool) {
	v, ok := c.bools[field]
	return v, ok
}

func (c testContext) Enum(field string, window, window2 int) (string, bool) {
	v, ok := c.enums[field]
	return v, ok
}

func (c testContext) Board() string { return c.board }

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	out := ""
	for n > 0 {
		out = string(rune('0'+n%10)) + out
		n /= 10
	}
	return out
}

func TestRegistryCoversSelectionAndTradeFields(t *testing.T) {
	for _, id := range []string{
		"pct_chg", "amplitude", "open_pct", "high_ratio", "close",
		"free_float_mktcap", "consecutive_count", "list_days",
		"prev_limit_up", "prev_limit_down", "prev_consecutive_count", "is_st", "board", "open_limit",
		"window_range_pct", "window_amplitude_pct",
		"holding_days", "prev_sealed", "touched_limit", "sealed",
		"prev_day_status",
		"price", "limit_price", "limit_down", "at_limit_up",
		"at_limit_down", "one_word_up", "one_word_down", "opened_after_seal",
		"from_open_pct", "prev_strategy_seal_rate",
		"close_vs_ma_pct", "ma_compare_pct", "ma_vs_prev_ma_pct",
		"price_cross_up_ma", "price_cross_down_ma",
		"ma_cross_up", "ma_cross_down",
		"total_mktcap", "had_consecutive_board", "had_limit_up", "had_limit_down",
		"turnover", "free_float_turnover",
	} {
		meta, ok := Lookup(id)
		if !ok {
			t.Fatalf("field %q missing from registry", id)
		}
		if meta.Label == "" || meta.KnownAt == "" || meta.Missing == "" || len(meta.Ops) == 0 || len(meta.Domains) == 0 {
			t.Fatalf("field %q has incomplete metadata: %+v", id, meta)
		}
	}
	if FieldKind("no_such_field") != "" {
		t.Fatal("unknown field must have empty kind")
	}
}

func TestValidationDomainsAndTiming(t *testing.T) {
	screen := ValidateOptions{Domains: []string{DomainScreening}}
	trade := ValidateOptions{Domains: []string{DomainTradeTrigger}}
	tradeExit := ValidateOptions{Domains: []string{DomainTradeTrigger}, AllowExitOnly: true}

	// Shared market field works in both domains.
	if err := ValidateGroup("and", []Condition{{Field: "pct_chg", Op: "in", Value: []any{5.0, 10.0}}}, screen); err != nil {
		t.Fatalf("numeric in screening: %v", err)
	}
	if err := ValidateGroup("and", []Condition{{Field: "pct_chg", Op: "between", Value: []any{5.0, 10.0}}}, trade); err != nil {
		t.Fatalf("numeric between trade: %v", err)
	}
	// Cross-domain fields are rejected.
	if err := ValidateGroup("and", []Condition{{Field: "close", Op: "gt", Value: 1.0}}, trade); err == nil {
		t.Fatal("selection-only field accepted in trade rules")
	}
	if err := ValidateGroup("and", []Condition{{Field: "prev_limit_up", Op: "eq", Value: true}}, trade); err == nil {
		t.Fatal("selection-only field prev_limit_up accepted in trade rules")
	}
	if err := ValidateGroup("and", []Condition{{Field: "prev_consecutive_count", Op: "eq", Value: 1.0}}, screen); err != nil {
		t.Fatalf("prev_consecutive_count rejected in screening: %v", err)
	}
	if err := ValidateGroup("and", []Condition{{Field: "prev_consecutive_count", Op: "eq", Value: 1.0}}, trade); err == nil {
		t.Fatal("prev_consecutive_count accepted in trade rules")
	}
	if err := ValidateGroup("and", []Condition{{Field: "prev_day_status", Op: "eq", Value: "limit_up"}}, trade); err != nil {
		t.Fatalf("prev_day_status rejected in trade rules: %v", err)
	}
	if err := ValidateGroup("and", []Condition{{Field: "prev_day_status", Op: "eq", Value: "not_a_status"}}, trade); err == nil {
		t.Fatal("unknown prev_day_status option accepted")
	}
	if err := ValidateGroup("and", []Condition{{Field: "prev_day_status", Op: "eq", Value: "limit_up"}}, screen); err == nil {
		t.Fatal("prev_day_status accepted in screening")
	}
	if err := ValidateGroup("and", []Condition{{Field: "prev_strategy_seal_rate", Op: "gte", Value: 60.0}}, trade); err != nil {
		t.Fatalf("prev_strategy_seal_rate rejected in trade rules: %v", err)
	}
	if err := ValidateGroup("and", []Condition{{Field: "prev_strategy_seal_rate", Op: "gte", Value: 60.0}}, screen); err == nil {
		t.Fatal("prev_strategy_seal_rate accepted in screening")
	}
	// MA fields: both domains, fixed period presets, second window where required.
	if err := ValidateGroup("and", []Condition{{Field: "close_vs_ma_pct", Op: "lt", Window: 10, Value: 0.0}}, screen); err != nil {
		t.Fatalf("close_vs_ma_pct screening: %v", err)
	}
	if err := ValidateGroup("and", []Condition{{Field: "close_vs_ma_pct", Op: "lt", Window: 10, Value: 0.0}}, trade); err != nil {
		t.Fatalf("close_vs_ma_pct trade: %v", err)
	}
	if err := ValidateGroup("and", []Condition{{Field: "close_vs_ma_pct", Op: "lt", Window: 15, Value: 0.0}}, screen); err == nil {
		t.Fatal("unsupported MA period accepted")
	}
	if err := ValidateGroup("and", []Condition{{Field: "close_vs_ma_pct", Op: "lt", Window: 10, Window2: 20, Value: 0.0}}, screen); err == nil {
		t.Fatal("window2 accepted for single-window MA field")
	}
	if err := ValidateGroup("and", []Condition{{Field: "ma_vs_prev_ma_pct", Op: "lt", Window: 20, Value: 0.0}}, screen); err != nil {
		t.Fatalf("ma_vs_prev_ma_pct screening: %v", err)
	}
	if err := ValidateGroup("and", []Condition{{Field: "ma_vs_prev_ma_pct", Op: "lt", Window: 20, Value: 0.0}}, trade); err != nil {
		t.Fatalf("ma_vs_prev_ma_pct trade: %v", err)
	}
	if err := ValidateGroup("and", []Condition{{Field: "ma_vs_prev_ma_pct", Op: "lt", Window: 15, Value: 0.0}}, screen); err == nil {
		t.Fatal("unsupported period for ma_vs_prev_ma_pct accepted")
	}
	if err := ValidateGroup("and", []Condition{{Field: "ma_vs_prev_ma_pct", Op: "lt", Window: 20, Window2: 10, Value: 0.0}}, screen); err == nil {
		t.Fatal("window2 accepted for ma_vs_prev_ma_pct")
	}
	if err := ValidateGroup("and", []Condition{{Field: "ma_compare_pct", Op: "gt", Window: 5, Window2: 10, Value: 0.0}}, trade); err != nil {
		t.Fatalf("ma_compare_pct trade: %v", err)
	}
	if err := ValidateGroup("and", []Condition{{Field: "ma_compare_pct", Op: "gt", Window: 5, Value: 0.0}}, screen); err == nil {
		t.Fatal("ma_compare_pct accepted without window2")
	}
	if err := ValidateGroup("and", []Condition{{Field: "price_cross_up_ma", Op: "eq", Window: 5, Value: true}}, screen); err != nil {
		t.Fatalf("price_cross_up_ma: %v", err)
	}
	if err := ValidateGroup("and", []Condition{{Field: "ma_cross_up", Op: "eq", Window: 5, Window2: 10, Value: true}}, trade); err != nil {
		t.Fatalf("ma_cross_up: %v", err)
	}
	// Total market cap follows free-float market cap across both domains.
	if err := ValidateGroup("and", []Condition{{Field: "total_mktcap", Op: "lt", Value: 300.0}}, screen); err != nil {
		t.Fatalf("total_mktcap screening: %v", err)
	}
	if err := ValidateGroup("and", []Condition{{Field: "total_mktcap", Op: "lt", Window: 5, Value: 300.0}}, screen); err == nil {
		t.Fatal("total_mktcap accepted window")
	}
	// Windowed limit-pool events are screening-only and require a window.
	if err := ValidateGroup("and", []Condition{{Field: "had_consecutive_board", Op: "eq", Window: 6, Value: true}}, screen); err != nil {
		t.Fatalf("had_consecutive_board: %v", err)
	}
	if err := ValidateGroup("and", []Condition{{Field: "had_consecutive_board", Op: "eq", Value: true}}, screen); err == nil {
		t.Fatal("had_consecutive_board accepted without window")
	}
	if err := ValidateGroup("and", []Condition{{Field: "had_consecutive_board", Op: "eq", Window: 6, Value: true}}, trade); err == nil {
		t.Fatal("had_consecutive_board accepted in trade rules")
	}
	if err := ValidateGroup("and", []Condition{{Field: "had_limit_up", Op: "eq", Window: 8, Value: true}}, screen); err != nil {
		t.Fatalf("had_limit_up: %v", err)
	}
	if err := ValidateGroup("and", []Condition{{Field: "had_limit_up", Op: "eq", Value: true}}, screen); err == nil {
		t.Fatal("had_limit_up accepted without window")
	}
	if err := ValidateGroup("and", []Condition{{Field: "had_limit_up", Op: "eq", Window: 8, Offset: 1, Value: true}}, screen); err != nil {
		t.Fatalf("had_limit_up offset accepted: %v", err)
	}
	if err := ValidateGroup("and", []Condition{{Field: "had_limit_up", Op: "eq", Window: 8, Offset: 2, Value: true}}, screen); err == nil {
		t.Fatal("had_limit_up accepted invalid offset 2")
	}
	if err := ValidateGroup("and", []Condition{{Field: "pct_chg", Op: "gt", Window: 8, Offset: 1, Value: 5.0}}, screen); err == nil {
		t.Fatal("non-window-offset field accepted offset")
	}
	if err := ValidateGroup("and", []Condition{{Field: "had_limit_down", Op: "eq", Window: 5, Value: true}}, screen); err != nil {
		t.Fatalf("had_limit_down: %v", err)
	}
	// Actual turnover is a trade-trigger field derived from free-float shares.
	if err := ValidateGroup("and", []Condition{{Field: "free_float_turnover", Op: "gte", Value: 5.0}}, trade); err != nil {
		t.Fatalf("free_float_turnover trade: %v", err)
	}
	if err := ValidateGroup("and", []Condition{{Field: "free_float_turnover", Op: "gte", Value: 5.0}}, screen); err == nil {
		t.Fatal("free_float_turnover accepted in screening")
	}
	if meta, ok := Lookup("free_float_turnover"); !ok || meta.Help == "" || meta.Label != "实际换手率（%）" {
		t.Fatalf("free_float_turnover metadata/help missing: %+v", meta)
	}
	if err := ValidateGroup("and", []Condition{{Field: "holding_days", Op: "gte", Value: 1.0}}, screen); err == nil {
		t.Fatal("trade-only field accepted in screening")
	}
	if err := ValidateGroup("and", []Condition{{Field: "from_open_pct", Op: "gte", Value: 3.0}}, trade); err != nil {
		t.Fatalf("from_open_pct rejected in trade rules: %v", err)
	}
	if err := ValidateGroup("and", []Condition{{Field: "from_open_pct", Op: "gte", Value: 3.0}}, screen); err == nil {
		t.Fatal("from_open_pct accepted in screening")
	}
	// Close-only facts are exit-side only in trade rules.
	if err := ValidateGroup("and", []Condition{{Field: "sealed", Op: "eq", Value: true}}, trade); err == nil {
		t.Fatal("close-only field accepted for entry/add trigger")
	}
	if err := ValidateGroup("and", []Condition{{Field: "sealed", Op: "eq", Value: true}}, tradeExit); err != nil {
		t.Fatalf("close-only field rejected in exit rule: %v", err)
	}
	// Window fields require a valid window.
	if err := ValidateGroup("and", []Condition{{Field: "window_amplitude_pct", Op: "gt", Value: 15.0}}, screen); err == nil {
		t.Fatal("window field accepted without window")
	}
	if err := ValidateGroup("and", []Condition{{Field: "window_amplitude_pct", Op: "gt", Window: 10, Value: 15.0}}, screen); err != nil {
		t.Fatalf("window field rejected: %v", err)
	}
	// Value/op validation.
	if err := ValidateGroup("and", []Condition{{Field: "is_st", Op: "gt", Value: false}}, screen); err == nil {
		t.Fatal("bool field accepted numeric op")
	}
	if err := ValidateGroup("and", []Condition{{Field: "board", Op: "in", Value: []any{"main", "nope"}}}, screen); err == nil {
		t.Fatal("unknown board accepted")
	}
	if err := ValidateGroup("xor", nil, screen); err == nil {
		t.Fatal("invalid logic accepted")
	}
}

func TestEvaluateGroupSharedSemantics(t *testing.T) {
	ctx := testContext{
		numbers: map[string]float64{
			"pct_chg": 8, "close": 12, "amplitude": 5,
			"window_amplitude_pct_10": 18,
		},
		bools: map[string]bool{
			"is_st": false, "open_limit": false, "prev_sealed": true,
		},
		enums: map[string]string{"prev_day_status": "limit_up"},
		board: "main",
	}
	ok, results := EvaluateGroup("and", []Condition{
		{Field: "pct_chg", Op: "in", Value: []any{5.0, 8.0}},
		{Field: "close", Op: "lte", Value: 12.0},
		{Field: "board", Op: "in", Value: []any{"main", "gem"}},
		{Field: "is_st", Op: "eq", Value: false},
		{Field: "prev_sealed", Op: "neq", Value: false},
	}, ctx)
	if !ok {
		t.Fatalf("expected match, results=%+v", results)
	}
	if len(results) != 5 || results[0].Actual != 8.0 || results[0].Missing {
		t.Fatalf("unexpected evidence: %+v", results)
	}
	if ok, _ := EvaluateGroup("or", []Condition{
		{Field: "pct_chg", Op: "lt", Value: 1.0},
		{Field: "board", Op: "eq", Value: "main"},
	}, ctx); !ok {
		t.Fatal("or group should pass")
	}
	// Missing numeric input fails and is marked missing.
	ok, results = EvaluateGroup("and", []Condition{{Field: "turnover", Op: "gt", Value: 1.0}}, ctx)
	if ok || !results[0].Missing {
		t.Fatalf("missing input: ok=%v results=%+v", ok, results)
	}
	// Enum value comparisons and missing semantics.
	if ok, _ := EvaluateGroup("and", []Condition{{Field: "prev_day_status", Op: "eq", Value: "limit_up"}}, ctx); !ok {
		t.Fatal("enum eq should match")
	}
	if ok, _ := EvaluateGroup("and", []Condition{{Field: "prev_day_status", Op: "neq", Value: "one_word_up"}}, ctx); !ok {
		t.Fatal("enum neq should match")
	}
	missingEnum := testContext{}
	if ok, results := EvaluateGroup("and", []Condition{{Field: "prev_day_status", Op: "eq", Value: "limit_up"}}, missingEnum); ok || !results[0].Missing {
		t.Fatalf("missing enum should be marked missing: ok=%v results=%+v", ok, results)
	}
	// Window value is resolved by the context using condition.Window.
	ok, _ = EvaluateGroup("and", []Condition{{Field: "window_amplitude_pct", Op: "gt", Window: 10, Value: 15.0}}, ctx)
	if !ok {
		t.Fatal("window condition should match")
	}
	if ok, _ := EvaluateGroup("and", nil, ctx); !ok {
		t.Fatal("empty trade rule group must be true")
	}
}

func TestExplainCondition(t *testing.T) {
	cases := []struct {
		cond Condition
		want string
	}{
		{Condition{Field: "open_limit", Op: "eq", Value: false}, "开盘价 ≠ 涨停价"},
		{Condition{Field: "prev_limit_up", Op: "eq", Value: true}, "昨日涨停"},
		{Condition{Field: "prev_limit_down", Op: "eq", Value: true}, "昨日跌停"},
		{Condition{Field: "prev_limit_down", Op: "eq", Value: false}, "昨日未跌停"},
		{Condition{Field: "prev_consecutive_count", Op: "eq", Value: 1.0}, "昨日连板数 = 1"},
		{Condition{Field: "prev_strategy_seal_rate", Op: "gte", Value: 60.0}, "前一日策略封板率(%) ≥ 60"},
		{Condition{Field: "close_vs_ma_pct", Op: "lt", Window: 10, Value: 0.0}, "股价 < 10日均线"},
		{Condition{Field: "ma_compare_pct", Op: "gt", Window: 5, Window2: 10, Value: 0.0}, "5日线 > 10日线"},
		{Condition{Field: "ma_vs_prev_ma_pct", Op: "lt", Window: 5, Value: 0.0}, "5日均线 < 昨日5日均线"},
		{Condition{Field: "ma_vs_prev_ma_pct", Op: "gte", Window: 10, Value: 0.0}, "10日均线 ≥ 昨日10日均线"},
		{Condition{Field: "ma_vs_prev_ma_pct", Op: "gt", Window: 20, Value: 1.0}, "20日均线相对昨日20日均线(%) > 1"},
		{Condition{Field: "price_cross_up_ma", Op: "eq", Window: 5, Value: true}, "股价上穿5日均线"},
		{Condition{Field: "price_cross_up_ma", Op: "eq", Window: 5, Value: false}, "股价未上穿5日均线"},
		{Condition{Field: "ma_cross_down", Op: "eq", Window: 5, Window2: 20, Value: true}, "5日线下穿20日线"},
		{Condition{Field: "window_amplitude_pct", Op: "gt", Window: 10, Value: 15.0}, "近10日区间振幅(%) > 15"},
		{Condition{Field: "free_float_mktcap", Op: "between", Value: []any{20.0, 150.0}}, "自由流通市值(亿) 20 ~ 150"},
		{Condition{Field: "total_mktcap", Op: "lte", Value: 300.0}, "总市值(亿) ≤ 300"},
		{Condition{Field: "had_consecutive_board", Op: "eq", Window: 6, Value: true}, "近6日曾连板"},
		{Condition{Field: "had_consecutive_board", Op: "eq", Window: 6, Value: false}, "近6日未连板"},
		{Condition{Field: "had_limit_up", Op: "eq", Window: 8, Value: true}, "近8日曾涨停"},
		{Condition{Field: "had_limit_up", Op: "eq", Window: 8, Offset: 1, Value: true}, "前8日曾涨停"},
		{Condition{Field: "had_limit_up", Op: "eq", Window: 8, Value: false}, "近8日未涨停"},
		{Condition{Field: "had_limit_down", Op: "eq", Window: 5, Value: true}, "近5日有跌停"},
		{Condition{Field: "had_limit_down", Op: "eq", Window: 5, Value: false}, "近5日无跌停"},
		{Condition{Field: "free_float_turnover", Op: "gte", Value: 5.0}, "实际换手率（%） ≥ 5"},
		{Condition{Field: "prev_day_status", Op: "eq", Value: "one_word_up"}, "前日状态 = 一字板"},
		{Condition{Field: "prev_day_status", Op: "neq", Value: "limit_down"}, "前日状态 ≠ 跌停"},
		{Condition{Field: "board", Op: "in", Value: []any{"main", "gem"}}, "板块 ∈ 主板/创业板"},
	}
	for _, tc := range cases {
		if got := ExplainCondition(tc.cond); got != tc.want {
			t.Fatalf("%+v: got %q want %q", tc.cond, got, tc.want)
		}
	}
	if !strings.Contains(ExplainCondition(Condition{Field: "pct_chg", Op: "gte", Value: 5.0}), "≥ 5") {
		t.Fatal("numeric explanation mismatch")
	}
}
