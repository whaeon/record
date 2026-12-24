package condition

import (
	"fmt"
	"math"
	"strings"
)

// SchemaVersion is the version of the condition contract exposed by
// GET /api/ir/schema. Bump it only for incompatible metadata changes.
const SchemaVersion = 1

// Domains: a field may be usable in screening, trade-rule triggers, or both.
const (
	DomainScreening    = "screening"
	DomainTradeTrigger = "trade_trigger"
)

// KnownAt describes when a value becomes observable.
const (
	KnownOpen     = "open"
	KnownIntraday = "intraday"
	KnownClose    = "close"
)

// Value types shared by selection and trade-rule conditions.
const (
	TypeNumber = "number"
	TypeBool   = "bool"
	TypeBoard  = "board"
	TypeEnum   = "enum"
)

// Previous-day status values for the prev_day_status trade-trigger field.
const (
	PrevDayStatusOneWordUp   = "one_word_up"
	PrevDayStatusLimitUp     = "limit_up"
	PrevDayStatusFailedLimit = "failed_limit"
	PrevDayStatusOneWordDown = "one_word_down"
	PrevDayStatusLimitDown   = "limit_down"
	PrevDayStatusNormal      = "normal"
)

const missingExclude = "exclude"

// FieldMeta is the canonical metadata of one condition field. Labels/types are
// consumed by both the selection and backtest editors via /api/ir/schema.
type FieldMeta struct {
	ID            string        `json:"id"`
	Label         string        `json:"label"`
	ValueType     string        `json:"value_type"`
	Ops           []string      `json:"ops"`
	Domains       []string      `json:"domains"`
	KnownAt       string        `json:"known_at"`
	Window        bool          `json:"window"`
	Window2       bool          `json:"window2,omitempty"`
	Windows       []int         `json:"windows,omitempty"`
	Options       []BoardOption `json:"options,omitempty"`
	OffsetSupport bool          `json:"offset_support,omitempty"`
	Missing       string        `json:"missing"`
	Explain       string        `json:"explain"`
	Help          string        `json:"help,omitempty"`
}

// BoardOption is one board value/label pair.
type BoardOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// ContractSchema is the public condition metadata payload.
type ContractSchema struct {
	Version int           `json:"version"`
	Fields  []FieldMeta   `json:"fields"`
	Boards  []BoardOption `json:"boards"`
}

// Condition is the unified leaf condition shared by StrategyIR and backtest
// trade rule triggers. Window is only meaningful for windowed fields.
type Condition struct {
	Field   string `json:"field"`
	Op      string `json:"op"`
	Window  int    `json:"window,omitempty"`
	Window2 int    `json:"window2,omitempty"`
	Offset  int    `json:"offset,omitempty"`
	Value   any    `json:"value"`
}

// Context supplies field values for evaluating conditions. Selection and
// backtest each adapt their own domain state to this interface. window is the
// condition's lookback (0 for non-window fields).
type Context interface {
	Number(field string, window, window2 int) (float64, bool)
	Bool(field string, window, window2, offset int) (bool, bool)
	Enum(field string, window, window2 int) (string, bool)
	Board() string
}

// Result is one condition's evaluation outcome (including missing inputs).
type Result struct {
	Field   string
	Op      string
	Window  int
	Window2 int
	Offset  int
	Value   any
	Actual  any
	Pass    bool
	Missing bool
}

// ValidateOptions controls domain/timing validation.
type ValidateOptions struct {
	Domains       []string
	AllowExitOnly bool
}

var (
	numberOps = []string{"gt", "gte", "lt", "lte", "eq", "neq", "in", "between"}
	boolOps   = []string{"eq", "neq"}
	boardOps  = []string{"in", "eq", "neq"}
	enumOps   = []string{"eq", "neq"}

	boards = []BoardOption{
		{Value: "main", Label: "主板"},
		{Value: "gem", Label: "创业板"},
		{Value: "star", Label: "科创板"},
		{Value: "bse", Label: "北交所"},
	}
	prevDayStatusOptions = []BoardOption{
		{Value: PrevDayStatusOneWordUp, Label: "一字板"},
		{Value: PrevDayStatusLimitUp, Label: "涨停"},
		{Value: PrevDayStatusFailedLimit, Label: "炸板"},
		{Value: PrevDayStatusOneWordDown, Label: "一字跌停"},
		{Value: PrevDayStatusLimitDown, Label: "跌停"},
		{Value: PrevDayStatusNormal, Label: "正常"},
	}
	maWindowPresets = []int{5, 10, 20, 60, 120, 250}

	fieldList = []FieldMeta{
		// ---- selection + shared market fields ----
		{ID: "pct_chg", Label: "涨幅(%)", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainScreening, DomainTradeTrigger}, KnownAt: KnownIntraday, Missing: missingExclude, Explain: "当日涨跌幅（%）"},
		{ID: "amplitude", Label: "振幅(%)", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainScreening, DomainTradeTrigger}, KnownAt: KnownIntraday, Missing: missingExclude, Explain: "当日振幅（%）"},
		{ID: "open_pct", Label: "开盘涨幅(%)", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainScreening, DomainTradeTrigger}, KnownAt: KnownOpen, Missing: missingExclude, Explain: "开盘涨幅（%）"},
		{ID: "high_ratio", Label: "最高/昨收", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainScreening, DomainTradeTrigger}, KnownAt: KnownIntraday, Missing: missingExclude, Explain: "最高价/昨收"},
		{ID: "free_float_mktcap", Label: "自由流通市值(亿)", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainScreening, DomainTradeTrigger}, KnownAt: KnownIntraday, Missing: missingExclude, Explain: "自由流通市值（亿元）"},
		{ID: "total_mktcap", Label: "总市值(亿)", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainScreening, DomainTradeTrigger}, KnownAt: KnownIntraday, Missing: missingExclude, Explain: "总市值（亿元）= 总股本 × 收盘价"},
		{ID: "consecutive_count", Label: "连板数", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainScreening, DomainTradeTrigger}, KnownAt: KnownIntraday, Missing: missingExclude, Explain: "连板数"},
		{ID: "is_st", Label: "ST", ValueType: TypeBool, Ops: boolOps, Domains: []string{DomainScreening, DomainTradeTrigger}, KnownAt: KnownOpen, Missing: missingExclude, Explain: "是否 ST"},
		{ID: "board", Label: "板块", ValueType: TypeBoard, Ops: boardOps, Domains: []string{DomainScreening, DomainTradeTrigger}, KnownAt: KnownOpen, Missing: missingExclude, Explain: "所属板块"},
		{ID: "open_limit", Label: "开盘涨停", ValueType: TypeBool, Ops: boolOps, Domains: []string{DomainScreening, DomainTradeTrigger}, KnownAt: KnownOpen, Missing: missingExclude, Explain: "开盘价是否等于涨停价"},
		// ---- selection-only fields ----
		{ID: "close", Label: "股价(元)", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainScreening}, KnownAt: KnownIntraday, Missing: missingExclude, Explain: "收盘价（元）"},
		{ID: "list_days", Label: "上市天数", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainScreening}, KnownAt: KnownOpen, Missing: missingExclude, Explain: "上市自然日数"},
		{ID: "prev_limit_up", Label: "昨日涨停", ValueType: TypeBool, Ops: boolOps, Domains: []string{DomainScreening}, KnownAt: KnownOpen, Missing: missingExclude, Explain: "上一交易日是否涨停"},
		{ID: "prev_limit_down", Label: "昨日跌停", ValueType: TypeBool, Ops: boolOps, Domains: []string{DomainScreening}, KnownAt: KnownOpen, Missing: missingExclude, Explain: "上一交易日是否跌停"},
		{ID: "prev_consecutive_count", Label: "昨日连板数", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainScreening}, KnownAt: KnownOpen, Missing: missingExclude, Explain: "上一交易日涨停时的连板数（仅上一交易日涨停股有值）"},
		{ID: "window_range_pct", Label: "区间高低差(%)", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainScreening}, KnownAt: KnownClose, Window: true, Missing: missingExclude, Explain: "近 N 日区间高低差（%）"},
		{ID: "window_amplitude_pct", Label: "区间振幅(%)", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainScreening}, KnownAt: KnownClose, Window: true, Missing: missingExclude, Explain: "近 N 日区间振幅（同花顺口径，%）"},
		{ID: "close_vs_ma_pct", Label: "股价相对均线(%)", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainScreening, DomainTradeTrigger}, KnownAt: KnownIntraday, Window: true, Windows: maWindowPresets, Missing: missingExclude, Explain: "当前价格相对 N 日简单均线（含当前价）的偏离百分比"},
		{ID: "ma_compare_pct", Label: "均线相对均线(%)", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainScreening, DomainTradeTrigger}, KnownAt: KnownIntraday, Window: true, Window2: true, Windows: maWindowPresets, Missing: missingExclude, Explain: "短周期均线相对长周期均线的差值百分比"},
		{ID: "ma_vs_prev_ma_pct", Label: "均线相对昨日均线(%)", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainScreening, DomainTradeTrigger}, KnownAt: KnownIntraday, Window: true, Windows: maWindowPresets, Missing: missingExclude, Explain: "今日 N 日简单均线（含当前价）相对昨日完整 N 日均线的变化百分比；历史不足或缺失按缺失处理", Help: "今日 N 日均线=(前 N-1 日收盘和+当前价)/N；昨日 N 日均线=昨日完整 N 日均线；公式 (今日 MA - 昨日 MA)/昨日 MA × 100；历史不足按缺失不触发"},
		{ID: "price_cross_up_ma", Label: "股价上穿均线", ValueType: TypeBool, Ops: boolOps, Domains: []string{DomainScreening, DomainTradeTrigger}, KnownAt: KnownIntraday, Window: true, Windows: maWindowPresets, Missing: missingExclude, Explain: "今日价格上穿 N 日均线（昨日收盘不高于昨日 N 日均线）"},
		{ID: "price_cross_down_ma", Label: "股价下穿均线", ValueType: TypeBool, Ops: boolOps, Domains: []string{DomainScreening, DomainTradeTrigger}, KnownAt: KnownIntraday, Window: true, Windows: maWindowPresets, Missing: missingExclude, Explain: "今日价格下穿 N 日均线（昨日收盘不低于昨日 N 日均线）"},
		{ID: "ma_cross_up", Label: "均线上穿（金叉）", ValueType: TypeBool, Ops: boolOps, Domains: []string{DomainScreening, DomainTradeTrigger}, KnownAt: KnownIntraday, Window: true, Window2: true, Windows: maWindowPresets, Missing: missingExclude, Explain: "短周期均线上穿长周期均线（昨日短周期不高于长周期）"},
		{ID: "ma_cross_down", Label: "均线下穿（死叉）", ValueType: TypeBool, Ops: boolOps, Domains: []string{DomainScreening, DomainTradeTrigger}, KnownAt: KnownIntraday, Window: true, Window2: true, Windows: maWindowPresets, Missing: missingExclude, Explain: "短周期均线下穿长周期均线（昨日短周期不低于长周期）"},
		{ID: "had_consecutive_board", Label: "曾连板", ValueType: TypeBool, Ops: boolOps, Domains: []string{DomainScreening}, KnownAt: KnownClose, Window: true, OffsetSupport: true, Missing: missingExclude, Explain: "近 N 个交易日内曾出现连板（涨停且连板数≥2）；offset=1 表示前 N 日不含当日"},
		{ID: "had_limit_up", Label: "曾涨停", ValueType: TypeBool, Ops: boolOps, Domains: []string{DomainScreening}, KnownAt: KnownClose, Window: true, OffsetSupport: true, Missing: missingExclude, Explain: "近 N 个交易日内曾出现涨停（收盘涨停池）；offset=1 表示前 N 日不含当日"},
		{ID: "had_limit_down", Label: "有跌停", ValueType: TypeBool, Ops: boolOps, Domains: []string{DomainScreening}, KnownAt: KnownClose, Window: true, OffsetSupport: true, Missing: missingExclude, Explain: "近 N 个交易日内曾出现跌停（收盘跌停池）；offset=1 表示前 N 日不含当日"},
		// ---- trade-trigger-only fields ----
		{ID: "prev_strategy_seal_rate", Label: "前一日策略封板率(%)", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainTradeTrigger}, KnownAt: KnownOpen, Missing: missingExclude, Explain: "前一交易日该策略自动指标封板率（%）= 涨停/(涨停+炸板)×100"},
		{ID: "prev_day_status", Label: "前日状态", ValueType: TypeEnum, Ops: enumOps, Domains: []string{DomainTradeTrigger}, KnownAt: KnownOpen, Missing: missingExclude, Options: prevDayStatusOptions, Explain: "前一交易日收盘状态（一字板/涨停/炸板/一字跌停/跌停/正常）"},
		{ID: "holding_days", Label: "持有交易日", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainTradeTrigger}, KnownAt: KnownIntraday, Missing: missingExclude, Explain: "持有交易日"},
		{ID: "prev_sealed", Label: "前日封板", ValueType: TypeBool, Ops: boolOps, Domains: []string{DomainTradeTrigger}, KnownAt: KnownOpen, Missing: missingExclude, Explain: "前一交易日收盘封板"},
		{ID: "touched_limit", Label: "触板", ValueType: TypeBool, Ops: boolOps, Domains: []string{DomainTradeTrigger}, KnownAt: KnownIntraday, Missing: missingExclude, Explain: "当日最高价触及涨停价"},
		{ID: "sealed", Label: "收盘封板", ValueType: TypeBool, Ops: boolOps, Domains: []string{DomainTradeTrigger}, KnownAt: KnownClose, Missing: missingExclude, Explain: "收盘价等于涨停价"},
		{ID: "price", Label: "触发价", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainTradeTrigger}, KnownAt: KnownIntraday, Missing: missingExclude, Explain: "触发时的价格"},
		{ID: "limit_price", Label: "涨停价", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainTradeTrigger}, KnownAt: KnownOpen, Missing: missingExclude, Explain: "涨停价"},
		{ID: "limit_down", Label: "跌停价", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainTradeTrigger}, KnownAt: KnownOpen, Missing: missingExclude, Explain: "跌停价"},
		{ID: "dist_to_up_pct", Label: "距涨停（%）", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainTradeTrigger}, KnownAt: KnownIntraday, Missing: missingExclude, Explain: "当前价距涨停价（%）"},
		{ID: "dist_to_down_pct", Label: "距跌停（%）", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainTradeTrigger}, KnownAt: KnownIntraday, Missing: missingExclude, Explain: "当前价距跌停价（%）"},
		{ID: "from_open_pct", Label: "距开盘涨幅(%)", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainTradeTrigger}, KnownAt: KnownIntraday, Missing: missingExclude, Explain: "触发价距开盘价涨幅（%），(价格-开盘价)/开盘价×100"},
		{ID: "high_pct", Label: "最高涨幅（%）", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainTradeTrigger}, KnownAt: KnownIntraday, Missing: missingExclude, Explain: "最高涨幅（%）"},
		{ID: "low_pct", Label: "最低涨幅（%）", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainTradeTrigger}, KnownAt: KnownIntraday, Missing: missingExclude, Explain: "最低涨幅（%）"},
		{ID: "turnover", Label: "换手率（%）", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainTradeTrigger}, KnownAt: KnownIntraday, Missing: missingExclude, Explain: "换手率（%，日线行情流通股本口径）", Help: "日线行情换手率（流通股本口径，来自 daily_bars）；实际换手率请使用「实际换手率（%）」"},
		{ID: "free_float_turnover", Label: "实际换手率（%）", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainTradeTrigger}, KnownAt: KnownIntraday, Missing: missingExclude, Explain: "实际换手率（%）= 成交量 ÷ 自由流通股本 × 100（自由流通口径）", Help: "按自由流通股本换算：成交量 ÷ 自由流通股本 × 100；分钟撮合按截至触发时点的累计分钟成交量计算，日线模式/缺少分钟数据时按当日全天成交量近似并告警；不是按总股本或总市值口径计算的换手率。"},
		{ID: "amount", Label: "成交额（亿元）", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainTradeTrigger}, KnownAt: KnownIntraday, Missing: missingExclude, Explain: "成交额（亿元）"},
		{ID: "at_limit_up", Label: "触及涨停价", ValueType: TypeBool, Ops: boolOps, Domains: []string{DomainTradeTrigger}, KnownAt: KnownIntraday, Missing: missingExclude, Explain: "当前价等于涨停价"},
		{ID: "at_limit_down", Label: "触及跌停价", ValueType: TypeBool, Ops: boolOps, Domains: []string{DomainTradeTrigger}, KnownAt: KnownIntraday, Missing: missingExclude, Explain: "当前价等于跌停价"},
		{ID: "one_word_up", Label: "一字涨停", ValueType: TypeBool, Ops: boolOps, Domains: []string{DomainTradeTrigger}, KnownAt: KnownClose, Missing: missingExclude, Explain: "一字涨停"},
		{ID: "one_word_down", Label: "一字跌停", ValueType: TypeBool, Ops: boolOps, Domains: []string{DomainTradeTrigger}, KnownAt: KnownClose, Missing: missingExclude, Explain: "一字跌停"},
		{ID: "opened_after_seal", Label: "开过板", ValueType: TypeBool, Ops: boolOps, Domains: []string{DomainTradeTrigger}, KnownAt: KnownClose, Missing: missingExclude, Explain: "盘中触板后打开"},
		{ID: "open", Label: "开盘价", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainTradeTrigger}, KnownAt: KnownOpen, Missing: missingExclude, Explain: "开盘价"},
		{ID: "prev_close", Label: "昨收", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainTradeTrigger}, KnownAt: KnownOpen, Missing: missingExclude, Explain: "昨收价"},
		{ID: "tranche", Label: "买入笔数", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainTradeTrigger}, KnownAt: KnownIntraday, Missing: missingExclude, Explain: "当前持仓买入笔数"},
		{ID: "position_return", Label: "持仓收益（%）", ValueType: TypeNumber, Ops: numberOps, Domains: []string{DomainTradeTrigger}, KnownAt: KnownIntraday, Missing: missingExclude, Explain: "当前持仓收益率（%）"},
		{ID: "suspended", Label: "停牌", ValueType: TypeBool, Ops: boolOps, Domains: []string{DomainTradeTrigger}, KnownAt: KnownOpen, Missing: missingExclude, Explain: "是否停牌"},
	}
)

var fieldsByID = func() map[string]FieldMeta {
	out := make(map[string]FieldMeta, len(fieldList))
	for _, f := range fieldList {
		if _, dup := out[f.ID]; dup {
			panic("condition: duplicate field " + f.ID)
		}
		out[f.ID] = f
	}
	return out
}()

// Lookup returns a field's metadata.
func Lookup(field string) (FieldMeta, bool) {
	f, ok := fieldsByID[field]
	return f, ok
}

// FieldKind returns a field's value type or "" when unknown.
func FieldKind(field string) string {
	if f, ok := fieldsByID[field]; ok {
		return f.ValueType
	}
	return ""
}

// AllFields returns the registry in stable display order (deep-copied slices).
func AllFields() []FieldMeta {
	out := make([]FieldMeta, 0, len(fieldList))
	for _, f := range fieldList {
		out = append(out, cloneMeta(f))
	}
	return out
}

// Schema returns the public condition metadata payload.
func Schema() ContractSchema {
	return ContractSchema{
		Version: SchemaVersion,
		Fields:  AllFields(),
		Boards:  append([]BoardOption(nil), boards...),
	}
}

func cloneMeta(f FieldMeta) FieldMeta {
	f.Ops = append([]string(nil), f.Ops...)
	f.Domains = append([]string(nil), f.Domains...)
	f.Windows = append([]int(nil), f.Windows...)
	f.Options = append([]BoardOption(nil), f.Options...)
	return f
}

// BoardLabel returns the display label for a board value.
func BoardLabel(board string) string {
	for _, b := range boards {
		if b.Value == board {
			return b.Label
		}
	}
	return board
}

// ValidBoard reports whether a board name is one of the known boards.
func ValidBoard(board string) bool {
	for _, b := range boards {
		if b.Value == board {
			return true
		}
	}
	return false
}

func validOption(options []BoardOption, value string) bool {
	for _, o := range options {
		if o.Value == value {
			return true
		}
	}
	return false
}

func optionLabel(meta FieldMeta, value string) string {
	for _, o := range meta.Options {
		if o.Value == value {
			return o.Label
		}
	}
	return value
}

func hasDomain(meta FieldMeta, domain string) bool {
	if domain == "" {
		return true
	}
	for _, d := range meta.Domains {
		if d == domain {
			return true
		}
	}
	return false
}

func allowedOp(meta FieldMeta, op string) bool {
	for _, o := range meta.Ops {
		if o == op {
			return true
		}
	}
	return false
}

// ValidateGroup validates a condition group against the canonical registry.
func ValidateGroup(logic string, conditions []Condition, opts ValidateOptions) error {
	switch logic {
	case "", "and", "or":
	default:
		return fmt.Errorf("unsupported logic %q", logic)
	}
	for i, c := range conditions {
		if err := validateCondition(c, opts, i+1); err != nil {
			return err
		}
	}
	return nil
}

func validateCondition(c Condition, opts ValidateOptions, index int) error {
	meta, ok := fieldsByID[c.Field]
	if !ok {
		return fmt.Errorf("condition %d: unknown field %q", index, c.Field)
	}
	if len(opts.Domains) > 0 {
		allowedDomain := false
		for _, d := range opts.Domains {
			if hasDomain(meta, d) {
				allowedDomain = true
				break
			}
		}
		if !allowedDomain {
			return fmt.Errorf("condition %d: field %q is not allowed in this condition domain", index, c.Field)
		}
	}
	allowTradeTrigger := false
	for _, d := range opts.Domains {
		if d == DomainTradeTrigger {
			allowTradeTrigger = true
			break
		}
	}
	if meta.KnownAt == KnownClose && allowTradeTrigger && !opts.AllowExitOnly {
		return fmt.Errorf("condition %d: field %q is not known at the trigger", index, c.Field)
	}
	if !allowedOp(meta, c.Op) {
		return fmt.Errorf("condition %d: op %q not allowed for %s", index, c.Op, c.Field)
	}
	if meta.Window {
		if c.Window < 1 || c.Window > 250 {
			return fmt.Errorf("condition %d: window must be 1-250 trading days", index)
		}
		if len(meta.Windows) > 0 && !containsInt(meta.Windows, c.Window) {
			return fmt.Errorf("condition %d: window %d is not a supported period for %s", index, c.Window, c.Field)
		}
	} else if c.Window != 0 {
		return fmt.Errorf("condition %d: field %q does not support window", index, c.Field)
	}
	if meta.Window2 {
		if c.Window2 < 1 || c.Window2 > 250 {
			return fmt.Errorf("condition %d: window2 must be 1-250 trading days", index)
		}
		if len(meta.Windows) > 0 && !containsInt(meta.Windows, c.Window2) {
			return fmt.Errorf("condition %d: window2 %d is not a supported period for %s", index, c.Window2, c.Field)
		}
	} else if c.Window2 != 0 {
		return fmt.Errorf("condition %d: field %q does not support window2", index, c.Field)
	}
	if c.Offset < 0 || c.Offset > 1 {
		return fmt.Errorf("condition %d: offset must be 0 or 1", index)
	}
	if c.Offset != 0 && (!meta.Window || !meta.OffsetSupport) {
		return fmt.Errorf("condition %d: field %q does not support offset", index, c.Field)
	}
	switch meta.ValueType {
	case TypeNumber:
		return validateNumberValue(c.Value, c.Op, index)
	case TypeBool:
		if _, ok := c.Value.(bool); !ok {
			return fmt.Errorf("condition %d: value must be true/false", index)
		}
	case TypeBoard:
		switch v := c.Value.(type) {
		case string:
			if !ValidBoard(v) {
				return fmt.Errorf("condition %d: unknown board %q", index, v)
			}
		default:
			list, ok := AsStringList(c.Value)
			if !ok || len(list) == 0 {
				return fmt.Errorf("condition %d: board needs a board name or list", index)
			}
			for _, b := range list {
				if !ValidBoard(b) {
					return fmt.Errorf("condition %d: unknown board %q", index, b)
				}
			}
		}
	case TypeEnum:
		v, ok := c.Value.(string)
		if !ok {
			return fmt.Errorf("condition %d: value must be a string option", index)
		}
		if !validOption(meta.Options, v) {
			return fmt.Errorf("condition %d: unknown option %q", index, v)
		}
	default:
		return fmt.Errorf("condition %d: field %q has unsupported value type %q", index, c.Field, meta.ValueType)
	}
	return nil
}

func containsInt(list []int, target int) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}

func validateNumberValue(value any, op string, index int) error {
	if op == "between" {
		pair, ok := AsFloatPair(value)
		if !ok || math.IsNaN(pair[0]) || math.IsNaN(pair[1]) || math.IsInf(pair[0], 0) || math.IsInf(pair[1], 0) {
			return fmt.Errorf("condition %d: between needs [min,max]", index)
		}
		if pair[0] > pair[1] {
			return fmt.Errorf("condition %d: between min > max", index)
		}
		return nil
	}
	if op == "in" {
		list, ok := AsFloatList(value)
		if !ok || len(list) == 0 {
			return fmt.Errorf("condition %d: in needs a number list", index)
		}
		for _, v := range list {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return fmt.Errorf("condition %d: in values must be finite numbers", index)
			}
		}
		return nil
	}
	v, ok := AsFloat(value)
	if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
		return fmt.Errorf("condition %d: value must be a number", index)
	}
	return nil
}

// EvaluateGroup evaluates a condition group. Empty conditions are true (callers
// that need "empty = no match" such as selection handle that before calling).
func EvaluateGroup(logic string, conditions []Condition, ctx Context) (bool, []Result) {
	if len(conditions) == 0 {
		return true, nil
	}
	if logic == "" {
		logic = "and"
	}
	results := make([]Result, 0, len(conditions))
	allPass, anyPass := true, false
	for _, c := range conditions {
		res := EvaluateCondition(c, ctx)
		results = append(results, res)
		if res.Pass {
			anyPass = true
		} else {
			allPass = false
		}
	}
	if logic == "or" {
		return anyPass, results
	}
	return allPass, results
}

// EvaluateCondition evaluates one leaf condition against ctx.
func EvaluateCondition(c Condition, ctx Context) Result {
	meta, known := fieldsByID[c.Field]
	res := Result{Field: c.Field, Op: c.Op, Window: c.Window, Window2: c.Window2, Offset: c.Offset, Value: c.Value}
	if !known || ctx == nil {
		res.Missing = true
		return res
	}
	switch meta.ValueType {
	case TypeNumber:
		v, ok := ctx.Number(c.Field, c.Window, c.Window2)
		if !ok {
			res.Missing = true
			return res
		}
		res.Actual = v
		res.Pass = CompareNumber(v, c.Op, c.Value)
	case TypeBool:
		v, ok := ctx.Bool(c.Field, c.Window, c.Window2, c.Offset)
		if !ok {
			res.Missing = true
			return res
		}
		res.Actual = v
		want, ok := c.Value.(bool)
		if !ok {
			return res
		}
		if c.Op == "neq" {
			res.Pass = v != want
		} else {
			res.Pass = v == want
		}
	case TypeBoard:
		board := ctx.Board()
		res.Actual = board
		if c.Op == "in" {
			list, ok := AsStringList(c.Value)
			if !ok {
				return res
			}
			for _, item := range list {
				if item == board {
					res.Pass = true
					break
				}
			}
			return res
		}
		want, ok := c.Value.(string)
		if !ok {
			return res
		}
		if c.Op == "neq" {
			res.Pass = board != want
		} else {
			res.Pass = board == want
		}
	case TypeEnum:
		v, ok := ctx.Enum(c.Field, c.Window, c.Window2)
		if !ok {
			res.Missing = true
			return res
		}
		res.Actual = v
		want, ok := c.Value.(string)
		if !ok {
			return res
		}
		if c.Op == "neq" {
			res.Pass = v != want
		} else {
			res.Pass = v == want
		}
	default:
		res.Missing = true
	}
	return res
}

// CompareNumber compares a numeric value using the shared operator semantics.
func CompareNumber(actual float64, op string, value any) bool {
	switch op {
	case "between":
		pair, ok := AsFloatPair(value)
		if !ok {
			return false
		}
		return actual >= pair[0] && actual <= pair[1]
	case "in":
		list, ok := AsFloatList(value)
		if !ok {
			return false
		}
		for _, v := range list {
			if closeFloat(actual, v) {
				return true
			}
		}
		return false
	case "eq", "neq", "gt", "gte", "lt", "lte":
		want, ok := AsFloat(value)
		if !ok {
			return false
		}
		switch op {
		case "eq":
			return closeFloat(actual, want)
		case "neq":
			return !closeFloat(actual, want)
		case "gt":
			return actual > want
		case "gte":
			return actual >= want
		case "lt":
			return actual < want
		case "lte":
			return actual <= want
		}
	}
	return false
}

const floatEpsilon = 1e-9

func closeFloat(a, b float64) bool {
	return math.Abs(a-b) < floatEpsilon
}

// AsFloat converts a JSON-decoded numeric value.
func AsFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case int32:
		return float64(n), true
	}
	return 0, false
}

// AsFloatPair converts a JSON-decoded [min,max] pair.
func AsFloatPair(v any) ([2]float64, bool) {
	list, ok := AsList(v)
	if !ok || len(list) != 2 {
		return [2]float64{}, false
	}
	a, ok1 := AsFloat(list[0])
	b, ok2 := AsFloat(list[1])
	if !ok1 || !ok2 {
		return [2]float64{}, false
	}
	return [2]float64{a, b}, true
}

// AsFloatList converts a JSON-decoded numeric list.
func AsFloatList(v any) ([]float64, bool) {
	list, ok := AsList(v)
	if !ok {
		return nil, false
	}
	out := make([]float64, 0, len(list))
	for _, item := range list {
		f, ok := AsFloat(item)
		if !ok {
			return nil, false
		}
		out = append(out, f)
	}
	return out, true
}

// AsStringList converts a JSON-decoded string list.
func AsStringList(v any) ([]string, bool) {
	switch list := v.(type) {
	case []string:
		return list, true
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
	default:
		return nil, false
	}
}

func AsList(v any) ([]any, bool) {
	switch list := v.(type) {
	case []any:
		return list, true
	case []float64:
		out := make([]any, len(list))
		for i, f := range list {
			out[i] = f
		}
		return out, true
	case []int:
		out := make([]any, len(list))
		for i, n := range list {
			out[i] = n
		}
		return out, true
	default:
		return nil, false
	}
}

func windowOffsetPrefix(offset int) string {
	if offset == 1 {
		return "前"
	}
	return "近"
}

func directComparisonSymbol(op string) (string, bool) {
	switch op {
	case "gt":
		return ">", true
	case "gte":
		return "≥", true
	case "lt":
		return "<", true
	case "lte":
		return "≤", true
	}
	return "", false
}

// ExplainCondition renders one condition into a human-readable string using
// the registry labels (used by StrategyIR explanations and admin UI).
func ExplainCondition(c Condition) string {
	name := c.Field
	if meta, ok := fieldsByID[c.Field]; ok {
		name = meta.Label
	}
	if c.Field == "window_range_pct" && c.Window > 0 {
		name = fmt.Sprintf("近%d日区间高低差(%%)", c.Window)
	}
	if c.Field == "window_amplitude_pct" && c.Window > 0 {
		name = fmt.Sprintf("近%d日区间振幅(%%)", c.Window)
	}
	switch c.Field {
	case "close_vs_ma_pct":
		if c.Window > 0 {
			name = fmt.Sprintf("股价相对%d日均线(%%)", c.Window)
		}
	case "ma_compare_pct":
		if c.Window > 0 && c.Window2 > 0 {
			name = fmt.Sprintf("%d日线相对%d日线(%%)", c.Window, c.Window2)
		}
	case "ma_vs_prev_ma_pct":
		if c.Window > 0 {
			name = fmt.Sprintf("%d日均线相对昨日%d日均线(%%)", c.Window, c.Window)
		}
	case "price_cross_up_ma":
		if c.Window > 0 {
			name = fmt.Sprintf("股价上穿%d日均线", c.Window)
		}
	case "price_cross_down_ma":
		if c.Window > 0 {
			name = fmt.Sprintf("股价下穿%d日均线", c.Window)
		}
	case "ma_cross_up":
		if c.Window > 0 && c.Window2 > 0 {
			name = fmt.Sprintf("%d日线上穿%d日线", c.Window, c.Window2)
		}
	case "ma_cross_down":
		if c.Window > 0 && c.Window2 > 0 {
			name = fmt.Sprintf("%d日线下穿%d日线", c.Window, c.Window2)
		}
	case "had_consecutive_board":
		if c.Window > 0 {
			name = fmt.Sprintf("%s%d日曾连板", windowOffsetPrefix(c.Offset), c.Window)
		}
	case "had_limit_up":
		if c.Window > 0 {
			name = fmt.Sprintf("%s%d日曾涨停", windowOffsetPrefix(c.Offset), c.Window)
		}
	case "had_limit_down":
		if c.Window > 0 {
			name = fmt.Sprintf("%s%d日有跌停", windowOffsetPrefix(c.Offset), c.Window)
		}
	}
	if sym, ok := directComparisonSymbol(c.Op); ok {
		if v, ok := AsFloat(c.Value); ok && v == 0 {
			if c.Field == "ma_compare_pct" && c.Window > 0 && c.Window2 > 0 {
				return fmt.Sprintf("%d日线 %s %d日线", c.Window, sym, c.Window2)
			}
			if c.Field == "close_vs_ma_pct" && c.Window > 0 {
				return fmt.Sprintf("股价 %s %d日均线", sym, c.Window)
			}
			if c.Field == "ma_vs_prev_ma_pct" && c.Window > 0 {
				return fmt.Sprintf("%d日均线 %s 昨日%d日均线", c.Window, sym, c.Window)
			}
		}
	}
	opText := map[string]string{
		"gt": ">", "gte": "≥", "lt": "<", "lte": "≤", "eq": "=", "neq": "≠",
	}[c.Op]
	switch c.Op {
	case "between":
		pair, _ := AsFloatPair(c.Value)
		return fmt.Sprintf("%s %g ~ %g", name, pair[0], pair[1])
	case "in":
		if meta, ok := fieldsByID[c.Field]; ok && meta.ValueType == TypeBoard {
			list, _ := AsStringList(c.Value)
			labels := make([]string, 0, len(list))
			for _, b := range list {
				labels = append(labels, BoardLabel(b))
			}
			return fmt.Sprintf("%s ∈ %s", name, strings.Join(labels, "/"))
		}
		list, _ := AsFloatList(c.Value)
		parts := make([]string, 0, len(list))
		for _, v := range list {
			parts = append(parts, fmt.Sprintf("%g", v))
		}
		return fmt.Sprintf("%s ∈ %s", name, strings.Join(parts, "/"))
	case "eq", "neq":
		switch v := c.Value.(type) {
		case bool:
			if isCrossField(c.Field) {
				want := v
				if c.Op == "neq" {
					want = !want
				}
				if want {
					return name
				}
				if strings.Contains(name, "上穿") {
					return strings.Replace(name, "上穿", "未上穿", 1)
				}
				return strings.Replace(name, "下穿", "未下穿", 1)
			}
			if c.Field == "had_consecutive_board" || c.Field == "had_limit_up" || c.Field == "had_limit_down" {
				want := v
				if c.Op == "neq" {
					want = !want
				}
				if want {
					return name
				}
				switch c.Field {
				case "had_consecutive_board":
					return strings.Replace(name, "曾连板", "未连板", 1)
				case "had_limit_up":
					return strings.Replace(name, "曾涨停", "未涨停", 1)
				default:
					return strings.Replace(name, "有跌停", "无跌停", 1)
				}
			}
			if c.Field == "open_limit" {
				if v {
					return "开盘价 = 涨停价"
				}
				return "开盘价 ≠ 涨停价"
			}
			if c.Field == "prev_limit_up" {
				if v {
					return "昨日涨停"
				}
				return "昨日未涨停"
			}
			if c.Field == "prev_limit_down" {
				if v {
					return "昨日跌停"
				}
				return "昨日未跌停"
			}
			if v {
				return name
			}
			return "非" + name
		case string:
			if meta, ok := fieldsByID[c.Field]; ok && meta.ValueType == TypeEnum {
				return fmt.Sprintf("%s %s %s", name, opText, optionLabel(meta, v))
			}
			return fmt.Sprintf("%s %s %s", name, opText, BoardLabel(v))
		default:
			f, _ := AsFloat(c.Value)
			return fmt.Sprintf("%s %s %g", name, opText, f)
		}
	default:
		f, _ := AsFloat(c.Value)
		return fmt.Sprintf("%s %s %g", name, opText, f)
	}
}

func isCrossField(field string) bool {
	switch field {
	case "price_cross_up_ma", "price_cross_down_ma", "ma_cross_up", "ma_cross_down":
		return true
	}
	return false
}

// ExplainGroup renders all conditions in order.
func ExplainGroup(conditions []Condition) []string {
	out := make([]string, 0, len(conditions))
	for _, c := range conditions {
		out = append(out, ExplainCondition(c))
	}
	return out
}
