package trade

import (
	"math"

	"github.com/whaeon/record/internal/condition"
	"github.com/whaeon/record/internal/indicator"
	"github.com/whaeon/record/internal/model"
)

const yi = 1e8

func EvalRule(rule model.TradeRule, c Context) bool {
	ok, _ := condition.EvaluateGroup(rule.Logic, rule.Conditions, conditionContext{c: c})
	return ok
}

// EntryContext builds the trade context for a stock not held yet.
func EntryContext(bar model.SelectionBar, price, up, down float64) Context {
	ctx := baseContext(bar, price, up, down)
	ctx.Tranche = 1
	return ctx
}

func baseContext(bar model.SelectionBar, price, up, down float64) Context {
	pct := 0.0
	distUp, distDown := 0.0, 0.0
	openPct, highPct, lowPct, amplitude, highRatio := 0.0, 0.0, 0.0, 0.0, 0.0
	fromOpenPct := 0.0
	if bar.Open > 0 {
		fromOpenPct = (price - bar.Open) / bar.Open * 100
	}
	if bar.PreClose > 0 {
		pct = (price - bar.PreClose) / bar.PreClose * 100
		distUp = (up - price) / bar.PreClose * 100
		distDown = (price - down) / bar.PreClose * 100
		openPct = (bar.Open - bar.PreClose) / bar.PreClose * 100
		highPct = (bar.High - bar.PreClose) / bar.PreClose * 100
		lowPct = (bar.Low - bar.PreClose) / bar.PreClose * 100
		amplitude = (bar.High - bar.Low) / bar.PreClose * 100
		highRatio = bar.High / bar.PreClose
	}
	turnover, hasTurnover := 0.0, false
	if bar.Turnover != nil {
		turnover, hasTurnover = *bar.Turnover, true
	}
	capYi := 0.0
	if bar.FreeFloatMktcap != nil && bar.Close > 0 {
		capYi = *bar.FreeFloatMktcap * price / bar.Close / yi
	}
	totalCapYi := 0.0
	if bar.TotalMktcap != nil && bar.Close > 0 {
		totalCapYi = *bar.TotalMktcap * price / bar.Close / yi
	}
	ffTurnover, hasFFTurnover := 0.0, false
	if bar.FreeFloatTurnover != nil {
		ffTurnover, hasFFTurnover = *bar.FreeFloatTurnover, true
	}
	return Context{
		Price: price, MAWindows: bar.MAWindows, LimitPrice: up, LimitDown: down,
		DistToUpPct: distUp, DistToDownPct: distDown,
		AtLimitUp: price >= up-AmountEpsilon, AtLimitDown: price <= down+AmountEpsilon,
		Open: bar.Open, PrevClose: bar.PreClose, PctChg: pct,
		OpenPct: openPct, FromOpenPct: fromOpenPct, HighPct: highPct, LowPct: lowPct,
		Amplitude: amplitude, HighRatio: highRatio,
		Turnover: turnover, HasTurnover: hasTurnover, Amount: bar.Amount / yi,
		FreeFloatMktcap: capYi, TotalMktcap: totalCapYi,
		FreeFloatTurnover: ffTurnover, HasFreeFloatTurnover: hasFFTurnover,
		ConsecutiveCount: derefInt(bar.ConsecutiveCount),
		Board:            bar.Board, OpenLimit: OpenAtLimit(bar, up),
		OneWord: OneWordUp(bar, up), OneWordDown: OneWordDown(bar, down),
		TouchedLimit: bar.High >= up-AmountEpsilon,
		IsST:         bar.IsST,
	}
}

func derefInt(v *int) int {
	if v == nil {
		return 0
	}
	return *v
}

type conditionContext struct{ c Context }

func (t conditionContext) Number(field string, window, window2 int) (float64, bool) {
	c := t.c
	switch field {
	case "close_vs_ma_pct":
		return indicator.CloseVsMAPctFrom(c.MAWindows, window, c.Price)
	case "ma_compare_pct":
		return indicator.MAComparePctFrom(c.MAWindows, window, window2, c.Price)
	case "ma_vs_prev_ma_pct":
		return indicator.MAVsPrevMAPctFrom(c.MAWindows, window, c.Price)
	case "price":
		return c.Price, c.Price > 0
	case "limit_price":
		return c.LimitPrice, c.LimitPrice > 0
	case "limit_down":
		return c.LimitDown, c.LimitDown > 0
	case "dist_to_up_pct":
		return c.DistToUpPct, c.LimitPrice > 0
	case "dist_to_down_pct":
		return c.DistToDownPct, c.LimitDown > 0
	case "open":
		return c.Open, c.Open > 0
	case "prev_close":
		return c.PrevClose, c.PrevClose > 0
	case "pct_chg":
		return c.PctChg, true
	case "open_pct":
		return c.OpenPct, c.PrevClose > 0
	case "from_open_pct":
		return c.FromOpenPct, c.Open > 0
	case "high_pct":
		return c.HighPct, c.PrevClose > 0
	case "low_pct":
		return c.LowPct, c.PrevClose > 0
	case "amplitude":
		return c.Amplitude, c.PrevClose > 0
	case "high_ratio":
		return c.HighRatio, c.PrevClose > 0
	case "turnover":
		return c.Turnover, c.HasTurnover
	case "amount":
		return c.Amount, c.Amount > 0
	case "free_float_mktcap":
		return c.FreeFloatMktcap, c.FreeFloatMktcap > 0
	case "free_float_turnover":
		return c.FreeFloatTurnover, c.HasFreeFloatTurnover
	case "total_mktcap":
		return c.TotalMktcap, c.TotalMktcap > 0
	case "holding_days":
		return float64(c.HoldingDays), true
	case "tranche":
		return float64(c.Tranche), true
	case "consecutive_count":
		return float64(c.ConsecutiveCount), true
	case "position_return":
		return c.PositionReturn, true
	case "prev_strategy_seal_rate":
		return c.PrevStrategySealRate, c.HasPrevStrategySeal
	}
	return 0, false
}

func (t conditionContext) Bool(field string, window, window2, offset int) (bool, bool) {
	c := t.c
	switch field {
	case "price_cross_up_ma":
		return indicator.PriceCrossMAFrom(c.MAWindows, window, c.Price, c.PrevClose, true)
	case "price_cross_down_ma":
		return indicator.PriceCrossMAFrom(c.MAWindows, window, c.Price, c.PrevClose, false)
	case "ma_cross_up":
		return indicator.MACrossFrom(c.MAWindows, window, window2, c.Price, true)
	case "ma_cross_down":
		return indicator.MACrossFrom(c.MAWindows, window, window2, c.Price, false)
	case "open_limit":
		return c.OpenLimit, true
	case "one_word_up":
		return c.OneWord, true
	case "one_word_down":
		return c.OneWordDown, true
	case "at_limit_up":
		return c.AtLimitUp, true
	case "at_limit_down":
		return c.AtLimitDown, true
	case "opened_after_seal":
		return c.TouchedLimit && !c.OneWord, true
	case "touched_limit":
		return c.TouchedLimit, true
	case "prev_sealed":
		return c.PrevSealed, true
	case "suspended":
		return false, true
	case "is_st":
		return c.IsST, true
	case "sealed":
		return c.Sealed, c.SealedKnown
	}
	return false, false
}

func (t conditionContext) Enum(field string, window, window2 int) (string, bool) {
	c := t.c
	switch field {
	case "prev_day_status":
		if !c.HasPrevDay {
			return "", false
		}
		return c.PrevDayStatus, true
	}
	return "", false
}

func (t conditionContext) Board() string { return t.c.Board }

// PriceCandidates lists the prices worth testing for a trade rule: the
// session's own prices plus every threshold the rule mentions.
func PriceCandidates(trigger model.TradeRule, bar model.SelectionBar, up, down float64) []float64 {
	out := []float64{bar.Open, bar.High, bar.Low, bar.Close, up, down}
	pre := bar.PreClose
	numericValues := func(value any) []float64 {
		values := make([]float64, 0, 2)
		switch v := value.(type) {
		case float64:
			values = append(values, v)
		case int:
			values = append(values, float64(v))
		case []any:
			for _, item := range v {
				if f, ok := toFloat(item); ok {
					values = append(values, f)
				}
			}
		}
		return values
	}
	addCond := func(field string, value any) {
		for _, v := range numericValues(value) {
			switch field {
			case "price":
				out = append(out, v)
			case "pct_chg":
				if pre > 0 {
					out = append(out, pre*(1+v/100))
				}
			case "dist_to_up_pct":
				if pre > 0 {
					out = append(out, up-v/100*pre)
				}
			case "dist_to_down_pct":
				if pre > 0 {
					out = append(out, down+v/100*pre)
				}
			case "from_open_pct":
				if bar.Open > 0 {
					out = append(out, bar.Open*(1+v/100))
				}
			case "limit_price":
				out = append(out, up)
			case "limit_down":
				out = append(out, down)
			}
		}
	}
	addMA := func(field string, window, window2 int, value any) {
		switch field {
		case "close_vs_ma_pct":
			if window > 1 {
				if snap, ok := bar.MAWindows[window]; ok {
					out = append(out, RoundPrice(snap.BaseSum/float64(window-1)))
					for _, f := range numericValues(value) {
						k := f / 100
						denom := float64(window-1) - k
						if math.Abs(denom) > 1e-12 {
							p := snap.BaseSum * (1 + k) / denom
							if p > 0 {
								out = append(out, RoundPrice(p))
							}
						}
					}
				}
			}
		case "ma_vs_prev_ma_pct":
			if window > 0 {
				if snap, ok := bar.MAWindows[window]; ok && snap.HasPrev && snap.PrevMA > 0 {
					base := float64(window)*snap.PrevMA - snap.BaseSum
					if base > 0 {
						out = append(out, RoundPrice(base))
					}
					for _, f := range numericValues(value) {
						p := float64(window)*snap.PrevMA*(1+f/100) - snap.BaseSum
						if p > 0 {
							out = append(out, RoundPrice(p))
						}
					}
				}
			}
		case "price_cross_up_ma", "price_cross_down_ma":
			if window > 1 {
				if snap, ok := bar.MAWindows[window]; ok {
					out = append(out, RoundPrice(snap.BaseSum/float64(window-1)))
				}
			}
		case "ma_compare_pct", "ma_cross_up", "ma_cross_down":
			if window > 0 && window2 > 0 && window != window2 {
				s1, ok1 := bar.MAWindows[window]
				s2, ok2 := bar.MAWindows[window2]
				if ok1 && ok2 {
					zero := (float64(window)*s2.BaseSum - float64(window2)*s1.BaseSum) / float64(window2-window)
					out = append(out, RoundPrice(zero))
					if field == "ma_compare_pct" {
						for _, f := range numericValues(value) {
							r := 1 + f/100
							denom := float64(window2) - r*float64(window)
							if math.Abs(denom) > 1e-12 {
								p := (r*float64(window)*s2.BaseSum - float64(window2)*s1.BaseSum) / denom
								if p > 0 {
									out = append(out, RoundPrice(p))
								}
							}
						}
					}
				}
			}
		}
	}
	for _, c := range trigger.Conditions {
		addCond(c.Field, c.Value)
		addMA(c.Field, c.Window, c.Window2, c.Value)
	}
	seen := make(map[float64]bool, len(out))
	dedup := out[:0]
	for _, p := range out {
		p = RoundPrice(p)
		if p <= 0 || seen[p] {
			continue
		}
		seen[p] = true
		dedup = append(dedup, p)
	}
	return dedup
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	}
	return 0, false
}

// FieldNumber exposes the condition-core numeric field lookup for callers that
// inspect trade contexts (tests, diagnostics).
func FieldNumber(c Context, field string, window, window2 int) (float64, bool) {
	return conditionContext{c: c}.Number(field, window, window2)
}

func FieldBool(c Context, field string, window, window2, offset int) (bool, bool) {
	return conditionContext{c: c}.Bool(field, window, window2, offset)
}

func FieldEnum(c Context, field string, window, window2 int) (string, bool) {
	return conditionContext{c: c}.Enum(field, window, window2)
}
