package model

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/whaeon/record/internal/condition"
)

// Strategy IR (intermediate representation). The screening engine only ever
// executes an IR condition tree; structured forms and (later) text compilers
// both produce this same shape, so there is exactly one screening semantics.

const IRVersion = 1

// Field names accepted in StrategyCondition.Field.
const (
	FieldPctChg          = "pct_chg"                // 当日涨跌幅（%）
	FieldAmplitude       = "amplitude"              // 当日振幅（%）
	FieldOpenPct         = "open_pct"               // 开盘涨幅（%）
	FieldHighRatio       = "high_ratio"             // 最高价 / 昨收
	FieldClose           = "close"                  // 收盘价（元）
	FieldFreeFloatCap    = "free_float_mktcap"      // 自由流通市值（亿元）
	FieldTotalMktcap     = "total_mktcap"           // 总市值（亿元）
	FieldConsecutive     = "consecutive_count"      // 连板数（当日涨停/跌停时）
	FieldListDays        = "list_days"              // 上市天数（自然日）
	FieldPrevLimitUp     = "prev_limit_up"          // 上一交易日是否涨停
	FieldPrevLimitDown   = "prev_limit_down"        // 上一交易日是否跌停
	FieldPrevConsecutive = "prev_consecutive_count" // 上一交易日涨停时的连板数
	FieldPrevDayStatus   = "prev_day_status"        // 前一交易日收盘状态（回测交易触发域）
	FieldIsST            = "is_st"                  // 是否 ST
	FieldBoard           = "board"                  // 板块 main/gem/star/bse
	FieldOpenLimit       = "open_limit"             // 开盘价是否等于涨停价
	FieldCloseVsMA       = "close_vs_ma_pct"        // 当前价格相对 N 日均线(%)
	FieldMACompare       = "ma_compare_pct"         // 短周期均线相对长周期均线(%)
	FieldMAVsPrevMA      = "ma_vs_prev_ma_pct"      // 今日 N 日均线相对昨日 N 日均线(%)
	FieldPriceCrossUpMA  = "price_cross_up_ma"      // 股价上穿 N 日均线
	FieldPriceCrossDnMA  = "price_cross_down_ma"    // 股价下穿 N 日均线
	FieldMACrossUp       = "ma_cross_up"            // 短期均线上穿长期均线（金叉）
	FieldMACrossDown     = "ma_cross_down"          // 短期均线下穿长期均线（死叉）
	FieldHadConsecutive  = "had_consecutive_board"  // 近 N 个交易日曾连板
	FieldHadLimitUp      = "had_limit_up"           // 近 N 个交易日曾涨停
	FieldHadLimitDown    = "had_limit_down"         // 近 N 个交易日有跌停
	// Windowed: (max high - min low)/min low *100 over `window` trading days.
	FieldWindowRangePct = "window_range_pct"
	// Windowed: (max high - min low)/close before the window *100 (同花顺 区间振幅).
	FieldWindowAmplitudePct = "window_amplitude_pct"
)

// StrategyCondition is the unified condition node defined by the shared
// condition core (same JSON shape as trade-rule trigger conditions).
type StrategyCondition = condition.Condition

// StrategyIR is an executable condition tree.
type StrategyIR struct {
	Version    int                 `json:"version"`
	Logic      string              `json:"logic"` // and / or
	Conditions []StrategyCondition `json:"conditions"`
}

// FieldKind returns the value domain of a field, or "" when unknown.
func FieldKind(field string) string {
	return condition.FieldKind(field)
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

// IRFingerprint returns a stable SHA-256 hex fingerprint of a strategy IR.
// Screening snapshots store it together with the revision id so a backtest can
// tell a current hit pool from a stale one after the strategy changes.
func IRFingerprint(ir StrategyIR) string {
	if ir.Version == 0 {
		ir.Version = IRVersion
	}
	if ir.Logic == "" {
		ir.Logic = "and"
	}
	raw, err := json.Marshal(ir)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// ValidateIR enforces the canonical field/op/domain contract so an unsupported
// condition is rejected instead of silently dropped.
func ValidateIR(ir StrategyIR) error {
	if ir.Version != IRVersion {
		return fmt.Errorf("unsupported ir version %d", ir.Version)
	}
	return condition.ValidateGroup(ir.Logic, ir.Conditions, condition.ValidateOptions{
		Domains: []string{condition.DomainScreening},
	})
}

// ExplainIR renders an IR into human-readable condition strings for the UI.
func ExplainIR(ir StrategyIR) []string {
	return condition.ExplainGroup(ir.Conditions)
}
