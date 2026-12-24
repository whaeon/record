package trade

import (
	"math"

	"github.com/whaeon/record/internal/model"
)

// OrderCapacity is the result of applying hard order-size and participation
// caps to one planned order before any fill mutation.
type OrderCapacity struct {
	Planned        int64
	FirstShares    int64
	RetryRemaining int64
	Unfilled       int64
	Reason         string
}

func roundDownLot(shares, lot int64) int64 {
	if shares <= 0 {
		return 0
	}
	if lot <= 1 {
		return shares
	}
	return shares / lot * lot
}

// PlanOrderCapacity applies max_order_shares/max_order_amount and the
// per-order/per-minute volume participation cap. partial_fill_mode controls
// whether a capped order is partially filled (allow/retry) or cancelled
// whole (cancel). For retry, RetryRemaining is the part that may be filled in
// later minutes, and Unfilled only counts the part that can never fill due to
// hard order caps.
func (e *Engine) PlanOrderCapacity(planned int64, price, volume float64) OrderCapacity {
	res := OrderCapacity{Planned: planned}
	if planned <= 0 {
		return res
	}
	mode := e.Config.Execution.PartialFillMode
	if mode == "" {
		mode = model.PartialFillAllow
	}
	if price <= 0 {
		res.Unfilled, res.Reason = planned, "invalid_price"
		return res
	}
	lot := int64(e.Config.Size.Lot)
	if lot < 1 {
		lot = 100
	}
	total := planned
	hardReason := ""
	if maxShares := e.Config.Execution.MaxOrderShares; maxShares > 0 && maxShares < total {
		total = maxShares
		hardReason = "max_order_shares"
	}
	if maxAmount := e.Config.Execution.MaxOrderAmount; maxAmount > 0 {
		byAmt := int64(math.Floor(maxAmount / price))
		if byAmt < total {
			total = byAmt
			hardReason = "max_order_amount"
		}
	}
	if total < planned {
		if mode == model.PartialFillCancel {
			res.Unfilled, res.Reason = planned, hardReason
			return res
		}
		total = roundDownLot(total, lot)
		if total <= 0 {
			res.Unfilled, res.Reason = planned, hardReason
			return res
		}
	}
	capShares := total
	reason := hardReason
	if pct := e.Config.Execution.MaxVolumeParticipationPct; pct > 0 {
		if volume < 0 {
			volume = 0
		}
		byVol := int64(math.Floor(volume * pct))
		if byVol < capShares {
			capShares = byVol
			if reason == "" {
				reason = "liquidity_cap"
			}
		}
	}
	first := capShares
	if first < total {
		if mode == model.PartialFillCancel {
			res.Unfilled, res.Reason = planned, reason
			return res
		}
		first = roundDownLot(first, lot)
		if first <= 0 {
			res.Unfilled, res.Reason = planned, reason
			return res
		}
	}
	if first > total {
		first = total
	}
	res.FirstShares = first
	if mode == model.PartialFillRetry && first < total {
		res.RetryRemaining = total - first
	}
	accounted := first + res.RetryRemaining
	if accounted < planned {
		res.Unfilled = planned - accounted
		res.Reason = reason
		if res.Reason == "" {
			res.Reason = "order_cap"
		}
	} else if first < total && mode == model.PartialFillAllow {
		res.Unfilled = planned - first
		res.Reason = reason
		if res.Reason == "" {
			res.Reason = "liquidity_cap"
		}
	}
	return res
}

func (e *Engine) orderSlippage(shares int64, volume float64) float64 {
	slip := e.Config.Fees.Slippage
	if coef := e.Config.Fees.ImpactCoef; coef > 0 && shares > 0 && volume > 0 {
		r := float64(shares) / volume
		if r > 1 {
			r = 1
		}
		slip += coef * r
	}
	return slip
}

// BuyFillForShares applies base slippage plus volume-proportional impact cost
// for a buy slice, capped by limit-up and the fill moment's high.
func (e *Engine) BuyFillForShares(basePrice, up, high float64, shares int64, volume float64) float64 {
	slip := e.orderSlippage(shares, volume)
	p := RoundPrice(basePrice * (1 + slip))
	if up > 0 && p > up {
		p = up
	}
	if high > 0 && p > high {
		p = high
	}
	return p
}

// SellFillForShares applies base slippage plus volume-proportional impact cost
// for a sell slice, capped by limit-down and the fill moment's low.
func (e *Engine) SellFillForShares(basePrice, down, low float64, shares int64, volume float64) float64 {
	slip := e.orderSlippage(shares, volume)
	p := RoundPrice(basePrice * (1 - slip))
	if down > 0 && p < down {
		p = down
	}
	if low > 0 && p < low {
		p = low
	}
	return p
}

// RetryLiquidity returns later-minute slices that can fill the remainder of a
// limit order at basePrice. It only applies to minute-level execution; daily
// mode returns nil. A limit-up buy needs a later minute trading below the cap
// (opening the board); a limit-down sell needs a later minute above the floor.
func (e *Engine) RetryLiquidity(
	bar model.SelectionBar,
	side string,
	basePrice, up, down float64,
	afterMinuteIndex int,
	remaining int64,
) []RetrySlice {
	if remaining <= 0 || afterMinuteIndex < 0 || e.MinuteLevel == "daily" || e.MinuteLoader == nil {
		return nil
	}
	pct := e.Config.Execution.MaxVolumeParticipationPct
	if pct <= 0 {
		return nil
	}
	minutes, ok := e.MinuteLoader(bar.Code)
	if !ok || len(minutes) == 0 {
		return nil
	}
	lot := int64(e.Config.Size.Lot)
	if lot < 1 {
		lot = 100
	}
	out := make([]RetrySlice, 0, 4)
	for i := afterMinuteIndex + 1; i < len(minutes) && remaining > 0; i++ {
		m := minutes[i]
		if m.Close <= 0 || m.Volume <= 0 {
			continue
		}
		touched := false
		if side == "buy" {
			if up > 0 && basePrice >= up-AmountEpsilon {
				touched = m.Low > 0 && m.Low < up-AmountEpsilon
			} else {
				touched = m.Low > 0 && m.Low <= basePrice+AmountEpsilon
			}
		} else {
			if down > 0 && basePrice <= down+AmountEpsilon {
				touched = m.High > down+AmountEpsilon
			} else {
				touched = m.High >= basePrice-AmountEpsilon
			}
		}
		if !touched {
			continue
		}
		avail := int64(math.Floor(m.Volume * pct))
		if avail <= 0 {
			continue
		}
		shares := avail
		if shares > remaining {
			shares = remaining
		}
		if shares < remaining {
			shares = roundDownLot(shares, lot)
		}
		if shares <= 0 {
			continue
		}
		out = append(out, RetrySlice{
			Shares: shares, MinuteIndex: i, Minute: m.TS,
			High: m.High, Low: m.Low, Volume: m.Volume,
		})
		remaining -= shares
	}
	return out
}

// ApplyPlanSlices applies one logical plan as one or more concrete fill
// slices. Every slice is charged its own fee and mutates cash/position/lots
// sequentially; a buy order increments its tranche only once, and a sell
// closes the position only when the final slice exhausts it.
func (e *Engine) ApplyPlanSlices(plan *Plan, date string, idx int, slices []PlanSlice) []Fill {
	out := make([]Fill, 0, len(slices))
	if plan == nil || len(slices) == 0 {
		return out
	}
	lot := int64(e.Config.Size.Lot)
	if lot < 1 {
		lot = 100
	}
	if plan.Side == "buy" {
		pos := e.Positions[plan.Code]
		trancheIncremented := plan.Action != "add"
		for _, sl := range slices {
			shares, price := sl.Shares, sl.Price
			if shares <= 0 || price <= 0 {
				continue
			}
			var amount, fee float64
			for shares > 0 {
				amount = float64(shares) * price
				fee = e.BuyFee(amount)
				if amount+fee <= e.Cash+1e-6 {
					break
				}
				if shares <= lot {
					shares = 0
					break
				}
				shares = roundDownLot(shares-lot, lot)
			}
			if shares <= 0 {
				continue
			}
			amount = float64(shares) * price
			fee = e.BuyFee(amount)
			e.Cash -= amount + fee
			if pos == nil {
				pos = &Position{
					Code: plan.Code, Name: plan.Name, Board: plan.Board,
					Shares: shares, Cost: amount + fee, Tranches: 1,
					EntryDate: date, EntryIndex: idx, LastAddIndex: -1, LastPrice: price,
					PeakPrice: price, EntryATR: plan.ATR,
					Lots: []Lot{{Date: date, Shares: shares, Cost: amount + fee}}, EntryCost: amount + fee,
				}
				e.Positions[plan.Code] = pos
				trancheIncremented = true
			} else {
				if plan.Action == "add" && !trancheIncremented {
					pos.Tranches++
					pos.LastAddIndex = idx
					trancheIncremented = true
				}
				pos.Shares += shares
				pos.Cost += amount + fee
				pos.EntryCost += amount + fee
				pos.LastPrice = price
				if price > pos.PeakPrice {
					pos.PeakPrice = price
				}
				if pos.EntryATR <= 0 && plan.ATR > 0 {
					pos.EntryATR = plan.ATR
				}
				pos.Lots = append(pos.Lots, Lot{Date: date, Shares: shares, Cost: amount + fee})
			}
			slipCost := 0.0
			if plan.BasePrice > 0 {
				slipCost = math.Abs(price-plan.BasePrice) * float64(shares)
			}
			out = append(out, Fill{
				Code: plan.Code, Name: plan.Name, Action: plan.Action, Side: "buy",
				Tranche: pos.Tranches, Price: price, Shares: shares,
				Amount: amount, Fee: fee, Reason: plan.Reason,
				Minute: sl.Audit.Minute, FreeFloatTurnover: sl.Audit.FreeFloatTurnover,
				SlippageCost: slipCost,
			})
		}
		return out
	}
	pos := e.Positions[plan.Code]
	if pos == nil {
		return out
	}
	for _, sl := range slices {
		if sl.Shares <= 0 || sl.Price <= 0 || pos.Shares <= 0 {
			continue
		}
		shares := sl.Shares
		if shares > pos.Shares {
			shares = pos.Shares
		}
		fill := e.applySell(pos, plan.Action, sl.Price, shares, date, idx, plan.Reason, sl.Audit)
		if fill.Shares <= 0 {
			continue
		}
		if plan.BasePrice > 0 {
			fill.SlippageCost = math.Abs(sl.Price-plan.BasePrice) * float64(fill.Shares)
		}
		out = append(out, fill)
	}
	return out
}
