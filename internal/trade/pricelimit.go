package trade

import (
	"math"

	"github.com/whaeon/record/internal/model"
)

// STMainBoardCutover is the date the main-board ST price limit moved from 5%
// to 10% (effective 2026-07-06).
const STMainBoardCutover = "2026-07-06"

func LimitRatioOn(board string, isST bool, date string) float64 {
	switch board {
	case "bse":
		return 0.30
	case "gem", "star":
		return 0.20
	case "main", "":
		if isST && date != "" && date < STMainBoardCutover {
			return 0.05
		}
		return 0.10
	default:
		return 0.10
	}
}

func LimitPrices(preClose, ratio float64) (up, down float64, ok bool) {
	if preClose <= 0 || ratio <= 0 {
		return 0, 0, false
	}
	up = RoundPrice(preClose * (1 + ratio))
	down = RoundPrice(preClose * (1 - ratio))
	if up <= 0 || down <= 0 {
		return 0, 0, false
	}
	return up, down, true
}

// RoundPrice rounds to the cent half-up, matching exchange tick rules.
func RoundPrice(v float64) float64 {
	return math.Round((v+1e-9)*100) / 100
}

func OpenAtLimit(bar model.SelectionBar, up float64) bool {
	return up > 0 && bar.Open >= up-AmountEpsilon
}

func SealedAtLimit(bar model.SelectionBar, up float64) bool {
	return up > 0 && bar.Close >= up-AmountEpsilon
}

func OneWordUp(bar model.SelectionBar, up float64) bool {
	return up > 0 && bar.Open >= up-AmountEpsilon && bar.Low >= up-AmountEpsilon
}

func OneWordDown(bar model.SelectionBar, down float64) bool {
	return down > 0 && bar.Open <= down+AmountEpsilon && bar.High <= down+AmountEpsilon
}

func OpenedAfterSeal(bar model.SelectionBar, up float64) bool {
	return up > 0 && bar.High >= up-AmountEpsilon && bar.Low < up-AmountEpsilon
}

func FillableSeal(bar model.SelectionBar, up float64) bool {
	if up <= 0 {
		return false
	}
	return bar.High >= up-AmountEpsilon &&
		bar.Low < up-AmountEpsilon &&
		bar.Open < up-AmountEpsilon
}

func SellFillAtOpen(bar model.SelectionBar, down float64) (float64, bool) {
	if bar.Open <= 0 || down <= 0 {
		return 0, false
	}
	if bar.Open > down+AmountEpsilon {
		return bar.Open, true
	}
	return 0, false
}

func SellFillAtClose(bar model.SelectionBar, down float64) (float64, bool) {
	if bar.Close <= 0 || down <= 0 {
		return 0, false
	}
	if bar.Close > down+AmountEpsilon {
		return bar.Close, true
	}
	if bar.High > down+AmountEpsilon {
		return down, true
	}
	return 0, false
}
