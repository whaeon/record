package service

import (
	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/trade"
)

// Thin test-facing adapters over the shared trade core.

func limitRatioOn(board string, isST bool, date string) float64 {
	return trade.LimitRatioOn(board, isST, date)
}

func limitPrices(preClose, ratio float64) (up, down float64, ok bool) {
	return trade.LimitPrices(preClose, ratio)
}

func roundPrice(v float64) float64 { return trade.RoundPrice(v) }
func openAtLimit(bar model.SelectionBar, up float64) bool {
	return trade.OpenAtLimit(bar, up)
}
func sealedAtLimit(bar model.SelectionBar, up float64) bool {
	return trade.SealedAtLimit(bar, up)
}
func oneWordUp(bar model.SelectionBar, up float64) bool {
	return trade.OneWordUp(bar, up)
}
func oneWordDown(bar model.SelectionBar, down float64) bool {
	return trade.OneWordDown(bar, down)
}
func openedAfterSeal(bar model.SelectionBar, up float64) bool {
	return trade.OpenedAfterSeal(bar, up)
}
func fillableSeal(bar model.SelectionBar, up float64) bool {
	return trade.FillableSeal(bar, up)
}
func sellFillAtOpen(bar model.SelectionBar, down float64) (float64, bool) {
	return trade.SellFillAtOpen(bar, down)
}
func sellFillAtClose(bar model.SelectionBar, down float64) (float64, bool) {
	return trade.SellFillAtClose(bar, down)
}
