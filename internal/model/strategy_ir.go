package model

import (
	"fmt"
	"strings"
)

// Strategy IR (intermediate representation). The screening engine only ever
// executes an IR condition tree; structured forms and (later) text compilers
// both produce this same shape, so there is exactly one screening semantics.

const IRVersion = 1

// Field names accepted in StrategyCondition.Field.
const (
	FieldPctChg       = "pct_chg"           // 当日涨跌幅（%）
	FieldAmplitude    = "amplitude"         // 当日振幅（%）
	FieldOpenPct      = "open_pct"          // 开盘涨幅（%）
	FieldHighRatio    = "high_ratio"        // 最高价 / 昨收
	FieldClose        = "close"             // 收盘价（元）
	FieldFreeFloatCap = "free_float_mktcap" // 自由流通市值（亿元）
	FieldConsecutive  = "consecutive_count" // 连板数（当日涨停/跌停时）
	FieldListDays     = "list_days"         // 上市天数（自然日）
	FieldPrevLimitUp  = "prev_limit_up"     // 上一交易日是否涨停
	FieldIsST         = "is_st"             // 是否 ST
	FieldBoard        = "board"             // 板块 main/gem/star/bse
	FieldOpenLimit    = "open_limit"        // 开盘价是否等于涨停价
	// Windowed: (max high - min low)/min low *100 over `window` trading days.
	FieldWindowRangePct = "window_range_pct"
	// Windowed: (max high - min low)/close before the window *100 (同花顺 区间振幅).
	FieldWindowAmplitudePct = "window_amplitude_pct"
)

var numericFields = map[string]bool{
	FieldPctChg: true, FieldAmplitude: true, FieldOpenPct: true,
	FieldHighRatio: true, FieldClose: true, FieldFreeFloatCap: true,
	FieldConsecutive: true, FieldListDays: true, FieldWindowRangePct: true,
	FieldWindowAmplitudePct: true,
}

var boolFields = map[string]bool{
	FieldPrevLimitUp: true, FieldIsST: true, FieldOpenLimit: true,
}

// conditionOps lists the operators each field type accepts.
var conditionOps = map[string][]string{
	"number": {"gt", "gte", "lt", "lte", "eq", "neq", "between"},
	"bool":   {"eq", "neq"},
	"board":  {"in", "eq", "neq"},
}

// StrategyCondition is one leaf condition.
type StrategyCondition struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	// Window is the lookback in trading days for windowed fields.
	Window int `json:"window,omitempty"`
	// Value is a number for numeric comparisons, a bool for boolean fields, a
	// string/list for board, and a 2-element array for "between".
	Value any `json:"value"`
}

// StrategyIR is an executable condition tree.
type StrategyIR struct {
	Version    int                 `json:"version"`
	Logic      string              `json:"logic"` // and / or
	Conditions []StrategyCondition `json:"conditions"`
}

// FieldKind returns the value domain of a field, or "" when unknown.
func FieldKind(field string) string {
	switch {
	case numericFields[field]:
		return "number"
	case boolFields[field]:
		return "bool"
	case field == FieldBoard:
		return "board"
	default:
		return ""
	}
}

// CompileIR maps the legacy structured params onto an equivalent IR. It is
// used for migration and for callers that still submit only params.
func CompileIR(p StrategyParams) StrategyIR {
	ir := StrategyIR{Version: IRVersion, Logic: "and", Conditions: []StrategyCondition{}}
	addNum := func(field, op string, v float64) {
		ir.Conditions = append(ir.Conditions, StrategyCondition{Field: field, Op: op, Value: v})
	}
	if p.AmplitudeMin != nil && p.AmplitudeMax != nil {
		ir.Conditions = append(ir.Conditions, StrategyCondition{
			Field: FieldAmplitude, Op: "between",
			Value: []any{*p.AmplitudeMin, *p.AmplitudeMax},
		})
	} else if p.AmplitudeMin != nil {
		addNum(FieldAmplitude, "gte", *p.AmplitudeMin)
	} else if p.AmplitudeMax != nil {
		addNum(FieldAmplitude, "lte", *p.AmplitudeMax)
	}
	if p.ExcludeST {
		ir.Conditions = append(ir.Conditions, StrategyCondition{Field: FieldIsST, Op: "eq", Value: false})
	}
	if p.ExcludeNew {
		addNum(FieldListDays, "gte", 60)
	}
	if p.MainBoardOnly {
		ir.Conditions = append(ir.Conditions, StrategyCondition{
			Field: FieldBoard, Op: "in", Value: []any{"main"},
		})
	}
	if p.HighOverPreClose != nil {
		addNum(FieldHighRatio, "gt", *p.HighOverPreClose)
	}
	if p.OpenNotLimit {
		ir.Conditions = append(ir.Conditions, StrategyCondition{Field: FieldOpenLimit, Op: "eq", Value: false})
	}
	if p.FreeFloatMktcapMin != nil && p.FreeFloatMktcapMax != nil {
		ir.Conditions = append(ir.Conditions, StrategyCondition{
			Field: FieldFreeFloatCap, Op: "between",
			Value: []any{*p.FreeFloatMktcapMin, *p.FreeFloatMktcapMax},
		})
	} else if p.FreeFloatMktcapMin != nil {
		addNum(FieldFreeFloatCap, "gte", *p.FreeFloatMktcapMin)
	} else if p.FreeFloatMktcapMax != nil {
		addNum(FieldFreeFloatCap, "lte", *p.FreeFloatMktcapMax)
	}
	if p.MaxConsecutive != nil {
		addNum(FieldConsecutive, "lt", float64(*p.MaxConsecutive))
	}
	if p.MinPct != nil {
		addNum(FieldPctChg, "gt", *p.MinPct)
	}
	if p.MaxPrice != nil {
		addNum(FieldClose, "lte", *p.MaxPrice)
	}
	return ir
}

// ValidateIR enforces the whitelist so an unsupported condition is rejected
// instead of silently dropped.
func ValidateIR(ir StrategyIR) error {
	if ir.Version != IRVersion {
		return fmt.Errorf("unsupported ir version %d", ir.Version)
	}
	switch ir.Logic {
	case "", "and", "or":
	default:
		return fmt.Errorf("unsupported logic %q", ir.Logic)
	}
	for i, c := range ir.Conditions {
		kind := FieldKind(c.Field)
		if kind == "" {
			return fmt.Errorf("condition %d: unknown field %q", i+1, c.Field)
		}
		allowed := conditionOps[kind]
		ok := false
		for _, op := range allowed {
			if c.Op == op {
				ok = true
				break
			}
		}
		if !ok {
			return fmt.Errorf("condition %d: op %q not allowed for %s", i+1, c.Op, c.Field)
		}
		switch kind {
		case "number":
			if c.Field == FieldWindowRangePct || c.Field == FieldWindowAmplitudePct {
				if c.Window < 1 || c.Window > 250 {
					return fmt.Errorf("condition %d: window must be 1-250 trading days", i+1)
				}
			}
			if c.Op == "between" {
				pair, ok := toFloatPair(c.Value)
				if !ok {
					return fmt.Errorf("condition %d: between needs [min,max]", i+1)
				}
				if pair[0] > pair[1] {
					return fmt.Errorf("condition %d: between min > max", i+1)
				}
			} else if _, ok := toFloat(c.Value); !ok {
				return fmt.Errorf("condition %d: value must be a number", i+1)
			}
		case "bool":
			if _, ok := c.Value.(bool); !ok {
				return fmt.Errorf("condition %d: value must be true/false", i+1)
			}
		case "board":
			switch v := c.Value.(type) {
			case string:
				if !validBoard(v) {
					return fmt.Errorf("condition %d: unknown board %q", i+1, v)
				}
			default:
				list, ok := toStringList(c.Value)
				if !ok || len(list) == 0 {
					return fmt.Errorf("condition %d: board needs a board name or list", i+1)
				}
				for _, b := range list {
					if !validBoard(b) {
						return fmt.Errorf("condition %d: unknown board %q", i+1, b)
					}
				}
			}
		}
	}
	return nil
}

// ExplainIR renders an IR into human-readable condition strings for the UI.
func ExplainIR(ir StrategyIR) []string {
	out := make([]string, 0, len(ir.Conditions))
	for _, c := range ir.Conditions {
		out = append(out, explainCondition(c))
	}
	return out
}

func explainCondition(c StrategyCondition) string {
	name := fieldChinese(c.Field)
	if c.Field == FieldWindowRangePct && c.Window > 0 {
		name = fmt.Sprintf("近%d日区间高低差(%%)", c.Window)
	}
	if c.Field == FieldWindowAmplitudePct && c.Window > 0 {
		name = fmt.Sprintf("近%d日区间振幅(%%)", c.Window)
	}
	opText := map[string]string{
		"gt": ">", "gte": "≥", "lt": "<", "lte": "≤", "eq": "=", "neq": "≠",
	}[c.Op]
	switch c.Op {
	case "between":
		pair, _ := toFloatPair(c.Value)
		return fmt.Sprintf("%s %g ~ %g", name, pair[0], pair[1])
	case "in":
		list, _ := toStringList(c.Value)
		labels := make([]string, 0, len(list))
		for _, b := range list {
			labels = append(labels, boardChinese(b))
		}
		return fmt.Sprintf("%s ∈ %s", name, strings.Join(labels, "/"))
	case "eq", "neq":
		switch v := c.Value.(type) {
		case bool:
			if c.Field == FieldOpenLimit {
				if v {
					return "开盘价 = 涨停价"
				}
				return "开盘价 ≠ 涨停价"
			}
			if c.Field == FieldPrevLimitUp {
				if v {
					return "昨日涨停"
				}
				return "昨日未涨停"
			}
			if v {
				return name
			}
			return "非" + name
		case string:
			return fmt.Sprintf("%s %s %s", name, opText, boardChinese(v))
		default:
			f, _ := toFloat(c.Value)
			return fmt.Sprintf("%s %s %g", name, opText, f)
		}
	default:
		f, _ := toFloat(c.Value)
		return fmt.Sprintf("%s %s %g", name, opText, f)
	}
}

func fieldChinese(field string) string {
	switch field {
	case FieldPctChg:
		return "涨幅(%)"
	case FieldAmplitude:
		return "振幅(%)"
	case FieldOpenPct:
		return "开盘涨幅(%)"
	case FieldHighRatio:
		return "最高/昨收"
	case FieldClose:
		return "股价(元)"
	case FieldFreeFloatCap:
		return "自由流通市值(亿)"
	case FieldConsecutive:
		return "连板数"
	case FieldListDays:
		return "上市天数"
	case FieldPrevLimitUp:
		return "昨日涨停"
	case FieldIsST:
		return "ST"
	case FieldBoard:
		return "板块"
	case FieldOpenLimit:
		return "开盘涨停"
	case FieldWindowRangePct:
		return "区间高低差(%)"
	case FieldWindowAmplitudePct:
		return "区间振幅(%)"
	default:
		return field
	}
}

func boardChinese(b string) string {
	switch b {
	case "main":
		return "主板"
	case "gem":
		return "创业板"
	case "star":
		return "科创板"
	case "bse":
		return "北交所"
	default:
		return b
	}
}

func validBoard(b string) bool {
	switch b {
	case "main", "gem", "star", "bse":
		return true
	}
	return false
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	default:
		return 0, false
	}
}

func toFloatPair(v any) ([2]float64, bool) {
	list, ok := v.([]any)
	if !ok || len(list) != 2 {
		return [2]float64{}, false
	}
	a, ok1 := toFloat(list[0])
	b, ok2 := toFloat(list[1])
	if !ok1 || !ok2 {
		return [2]float64{}, false
	}
	return [2]float64{a, b}, true
}

func toStringList(v any) ([]string, bool) {
	switch list := v.(type) {
	case []any:
		out := make([]string, 0, len(list))
		for _, item := range list {
			s, ok := item.(string)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	case []string:
		return list, true
	default:
		return nil, false
	}
}
