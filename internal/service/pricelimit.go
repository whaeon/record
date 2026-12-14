package service

import (
	"math"

	"github.com/whaeon/record/internal/model"
)

// stMainBoardCutover is the date the main-board ST price limit moved from 5% to
// 10% (SSE/SZSE trading-rule revision, effective 2026-07-06). Backtests that
// cross this date must use the ratio that was in force on each day.
const stMainBoardCutover = "2026-07-06"

// limitRatioOn returns the daily price-limit width for a board on a date,
// taking the risk-warning (ST) state into account.
//
//	北交所 30%
//	创业板 / 科创板 20%
//	主板 ST：2026-07-06 之前 5%，之后 10%
//	主板（含未知板块）：10%
func limitRatioOn(board string, isST bool, date string) float64 {
	switch board {
	case "bse":
		return 0.30
	case "gem", "star":
		return 0.20
	case "main", "":
		if isST && date != "" && date < stMainBoardCutover {
			return 0.05
		}
		return 0.10
	default:
		return 0.10
	}
}

// limitPrices derives the up/down limit prices from the previous close. Prices
// are rounded half-up to the cent, matching the exchange tick rule.
func limitPrices(preClose, ratio float64) (up, down float64, ok bool) {
	if preClose <= 0 || ratio <= 0 {
		return 0, 0, false
	}
	up = roundPrice(preClose * (1 + ratio))
	down = roundPrice(preClose * (1 - ratio))
	if up <= 0 || down <= 0 {
		return 0, 0, false
	}
	return up, down, true
}

// roundPrice rounds to the cent half-up. A tiny epsilon keeps binary floating
// point error (10.05*1.1 = 11.055000000000001) from rounding down.
func roundPrice(v float64) float64 {
	return math.Round((v+1e-9)*100) / 100
}

// openAtLimit reports whether the session opened at the limit-up price.
func openAtLimit(bar model.SelectionBar, up float64) bool {
	return up > 0 && bar.Open >= up-amountEpsilon
}

// sealedAtLimit reports whether the session closed at the limit-up price.
func sealedAtLimit(bar model.SelectionBar, up float64) bool {
	return up > 0 && bar.Close >= up-amountEpsilon
}

// oneWordUp reports a session locked at limit-up from open to close (the low
// never left the limit price), so a buy order cannot fill.
func oneWordUp(bar model.SelectionBar, up float64) bool {
	return up > 0 && bar.Open >= up-amountEpsilon && bar.Low >= up-amountEpsilon
}

// oneWordDown reports a session locked at limit-down from open to close, so a
// sell order cannot fill.
func oneWordDown(bar model.SelectionBar, down float64) bool {
	return down > 0 && bar.Open <= down+amountEpsilon && bar.High <= down+amountEpsilon
}

// openedAfterSeal reports whether the price left the limit-up price at some
// point after touching it (the board opened).
func openedAfterSeal(bar model.SelectionBar, up float64) bool {
	return up > 0 && bar.High >= up-amountEpsilon && bar.Low < up-amountEpsilon
}

// fillableSeal implements fill.mode=touch for a limit-up buy: the price must
// touch the limit from below during the session. A one-word board never fills.
func fillableSeal(bar model.SelectionBar, up float64) bool {
	if up <= 0 {
		return false
	}
	return bar.High >= up-amountEpsilon &&
		bar.Low < up-amountEpsilon &&
		bar.Open < up-amountEpsilon
}

// sellFillAtOpen returns the fill price for a sell evaluated at the open. A
// stock that opens at limit-down cannot be sold at the open.
func sellFillAtOpen(bar model.SelectionBar, down float64) (float64, bool) {
	if bar.Open <= 0 || down <= 0 {
		return 0, false
	}
	if bar.Open > down+amountEpsilon {
		return bar.Open, true
	}
	return 0, false
}

// sellFillAtClose returns the fill price for a sell evaluated at the close.
// When the close is at limit-down but the board opened during the session, the
// fill happens at the limit-down price (the configured rule); a one-word
// limit-down cannot be sold.
func sellFillAtClose(bar model.SelectionBar, down float64) (float64, bool) {
	if bar.Close <= 0 || down <= 0 {
		return 0, false
	}
	if bar.Close > down+amountEpsilon {
		return bar.Close, true
	}
	if bar.High > down+amountEpsilon {
		return down, true
	}
	return 0, false
}
