package trade

import (
	"fmt"
	"hash/fnv"

	"github.com/whaeon/record/internal/model"
)

// boardTurnover returns the best available turnover metric for a board-order
// queue constraint (prefer actual free-float turnover).
func boardTurnover(bar model.SelectionBar) (float64, bool) {
	if bar.FreeFloatTurnover != nil {
		return *bar.FreeFloatTurnover, true
	}
	if bar.Turnover != nil {
		return *bar.Turnover, true
	}
	return 0, false
}

// boardProbabilityPass deterministically decides a board fill using the run
// seed, date, code, rule, action, side and minute. The same run and data
// always produce the same outcome.
func (e *Engine) boardProbabilityPass(code string, rule model.TradeActionRule, action, side, minute string) bool {
	prob := e.Config.Fill.FillProbability
	if prob >= 1 {
		return true
	}
	if prob <= 0 {
		return false
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(fmt.Sprintf("%d|%s|%s|%s|%s|%s|%s",
		e.FillSeed, e.Date, code, rule.ID, action, side, minute)))
	v := float64(h.Sum64()%1_000_000) / 1_000_000.0
	return v < prob
}

// boardModelDailyReject applies probability/queue models to a daily-bar board
// fill (limit-up buy; sell limit-down only uses probability). It returns an
// empty string when the fill is allowed.
func (e *Engine) boardModelDailyReject(
	bar model.SelectionBar,
	rule model.TradeActionRule,
	action string,
	side string,
	price, up, down float64,
) string {
	if !e.ApplyFillModel {
		return ""
	}
	mode := e.Config.Fill.Mode
	if mode == "" || mode == model.FillModeTouch {
		return ""
	}
	atBoard := (side == "buy" && up > 0 && price >= up-AmountEpsilon) ||
		(side == "sell" && down > 0 && price <= down+AmountEpsilon)
	if !atBoard {
		return ""
	}
	switch mode {
	case model.FillModeProbability:
		if !e.boardProbabilityPass(bar.Code, rule, action, side, "") {
			return "board_unfilled"
		}
		return ""
	case model.FillModeQueue:
		if side != "buy" {
			return ""
		}
		if bar.Close < up-AmountEpsilon {
			return "board_unfilled"
		}
		turnover, has := boardTurnover(bar)
		if max := e.Config.Fill.QueueMaxTurnoverPct; max > 0 && has && turnover > max {
			return "board_unfilled"
		}
		if min := e.Config.Fill.QueueMinTurnoverPct; min > 0 {
			if !has || turnover < min {
				return "queue_timeout"
			}
		}
		return ""
	}
	return ""
}

func clockMinutes(hhmm string) int {
	if len(hhmm) < 5 {
		return 0
	}
	h, m := 0, 0
	for i := 0; i < 2; i++ {
		if hhmm[i] < '0' || hhmm[i] > '9' {
			return 0
		}
		h = h*10 + int(hhmm[i]-'0')
	}
	for i := 3; i < 5; i++ {
		if hhmm[i] < '0' || hhmm[i] > '9' {
			return 0
		}
		m = m*10 + int(hhmm[i]-'0')
	}
	return h*60 + m
}
