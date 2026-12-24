package service

import (
	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/trade"
)

// priceCandidates is a test-facing alias for the shared trade core helper.
func priceCandidates(trigger model.TradeRule, bar model.SelectionBar, up, down float64) []float64 {
	return trade.PriceCandidates(trigger, bar, up, down)
}

// annotateOrderReturns derives the whole-position return rate for full-exit
// orders from the persisted order stream.
func annotateOrderReturns(orders []model.BacktestOrder) {
	type positionState struct {
		shares    int64
		totalCost float64
		realized  float64
	}
	states := make(map[string]*positionState)
	for i := range orders {
		o := &orders[i]
		o.PnLRate = nil
		switch o.Side {
		case "buy", "add":
			st := states[o.Code]
			if st == nil {
				st = &positionState{}
				states[o.Code] = st
			}
			st.shares += o.Shares
			st.totalCost += o.Amount + o.Fee
		case "sell", "reduce", "clear":
			st := states[o.Code]
			if st == nil {
				st = &positionState{}
				states[o.Code] = st
			}
			st.shares -= o.Shares
			st.realized += o.PnL
			if st.shares <= 0 {
				if st.totalCost > 0 {
					rate := st.realized / st.totalCost * 100
					o.PnLRate = &rate
				}
				delete(states, o.Code)
			}
		}
	}
}
