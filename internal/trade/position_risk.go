package trade

import (
	"math"

	"github.com/whaeon/record/internal/model"
)

// RiskExit is a shared stop/exit decision. Price already reflects gap/open
// handling and limit-down tradability.
type RiskExit struct {
	Reason string
	Price  float64
	Shares int64
}

// UpdatePositionPeak keeps the highest post-entry price for trailing stops.
func (e *Engine) UpdatePositionPeak(pos *Position, high float64) {
	if pos == nil {
		return
	}
	if high > pos.PeakPrice {
		pos.PeakPrice = high
	}
	if pos.PeakPrice <= 0 {
		if pos.LastPrice > 0 {
			pos.PeakPrice = pos.LastPrice
		} else if pos.Shares > 0 {
			pos.PeakPrice = pos.Cost / float64(pos.Shares)
		}
	}
}

// stopDistance returns the per-share stop distance using ATR when configured
// and available, otherwise the fixed stop-loss percentage.
func (e *Engine) stopDistance(price float64, bar model.SelectionBar) float64 {
	cfg := e.Config.PositionRisk
	if cfg.ATRStopMultiplier > 0 && bar.ATR > 0 {
		return bar.ATR * cfg.ATRStopMultiplier
	}
	if cfg.StopLossPct > 0 {
		return price * cfg.StopLossPct
	}
	return 0
}

// CapBuySharesByRisk applies risk-per-trade and volatility-target sizing to a
// planned open/add. existingShares is the position size before this order.
// It returns the allowed additional shares or a skip reason when the risk
// configuration cannot be evaluated or leaves no room.
func (e *Engine) CapBuySharesByRisk(
	planned, existingShares int64,
	equity, price float64,
	bar model.SelectionBar,
) (int64, string) {
	cfg := e.Config.PositionRisk
	if planned <= 0 {
		return 0, ""
	}
	if cfg.RiskPerTradePct <= 0 && cfg.VolatilityTargetPct <= 0 {
		return planned, ""
	}
	if price <= 0 || equity <= 0 {
		return 0, "risk_sizing_invalid"
	}
	lot := int64(e.Config.Size.Lot)
	if lot < 1 {
		lot = 100
	}
	if existingShares < 0 {
		existingShares = 0
	}
	if cfg.RiskPerTradePct > 0 {
		dist := e.stopDistance(price, bar)
		if dist <= 0 {
			return 0, "missing_stop_distance"
		}
		maxRisk := equity * cfg.RiskPerTradePct
		maxTotal := int64(math.Floor(maxRisk/dist/float64(lot))) * lot
		allowedTotal := existingShares + planned
		if maxTotal < allowedTotal {
			allowedTotal = maxTotal
		}
		if allowedTotal <= existingShares {
			return 0, "risk_per_trade_cap"
		}
		planned = allowedTotal - existingShares
	}
	if cfg.VolatilityTargetPct > 0 {
		if bar.ATR <= 0 {
			return 0, "missing_atr"
		}
		vol := bar.ATR / price
		if vol <= 0 {
			return 0, "missing_atr"
		}
		weight := cfg.VolatilityTargetPct / vol
		if weight > 1 {
			weight = 1
		}
		targetAmount := equity * weight
		maxTotal := int64(math.Floor(targetAmount/price/float64(lot))) * lot
		allowedTotal := existingShares + planned
		if maxTotal < allowedTotal {
			allowedTotal = maxTotal
		}
		if allowedTotal <= existingShares {
			return 0, "volatility_target_cap"
		}
		planned = allowedTotal - existingShares
	}
	return planned, ""
}

func openExitPrice(bar model.SelectionBar, down float64) (float64, bool) {
	if p, ok := SellFillAtOpen(bar, down); ok {
		return p, true
	}
	if bar.Open > 0 && bar.High > down+AmountEpsilon {
		return down, true
	}
	return 0, false
}

func intradaySellPrice(price, low, high, down float64) (float64, bool) {
	if price <= 0 || low <= 0 || high <= 0 {
		return 0, false
	}
	if down > 0 && high <= down+AmountEpsilon {
		return 0, false
	}
	if down > 0 && price < down {
		price = down
	}
	if low > 0 && price < low {
		price = low
	}
	if high > 0 && price > high {
		price = high
	}
	return price, price > 0
}

// RiskExit evaluates shared position risk exits in priority order:
// gap/open stop-loss, gap/open take-profit, intraday stop-loss, intraday
// take-profit, trailing stop (activation-aware), then time stop. T+1 is
// enforced by selling only the available shares; newly bought same-day shares
// are never sold.
func (e *Engine) RiskExit(
	pos *Position,
	bar model.SelectionBar,
	date string,
	holding int,
	up, down float64,
) *RiskExit {
	if pos == nil || pos.Shares <= 0 {
		return nil
	}
	cfg := e.Config.PositionRisk
	if cfg == (model.PositionRiskConfig{}) {
		return nil
	}
	avail := pos.AvailableShares(date)
	if avail <= 0 {
		return nil
	}
	avg := pos.Cost / float64(pos.Shares)
	if avg <= 0 {
		return nil
	}
	if pos.PeakPrice <= 0 {
		pos.PeakPrice = avg
	}
	stopPrice := 0.0
	if dist := e.stopDistance(avg, bar); dist > 0 {
		stopPrice = avg - dist
	}
	tpPrice := 0.0
	if cfg.TakeProfitPct > 0 {
		tpPrice = avg * (1 + cfg.TakeProfitPct)
	}
	if bar.Open > 0 {
		if stopPrice > 0 && bar.Open <= stopPrice+AmountEpsilon {
			if p, ok := openExitPrice(bar, down); ok {
				return &RiskExit{Reason: "stop_loss", Price: p, Shares: avail}
			}
		}
		if tpPrice > 0 && bar.Open >= tpPrice-AmountEpsilon {
			if p, ok := openExitPrice(bar, down); ok {
				return &RiskExit{Reason: "take_profit", Price: p, Shares: avail}
			}
		}
	}
	if stopPrice > 0 && bar.Low > 0 && bar.Low <= stopPrice+AmountEpsilon {
		if p, ok := intradaySellPrice(stopPrice, bar.Low, bar.High, down); ok {
			return &RiskExit{Reason: "stop_loss", Price: p, Shares: avail}
		}
	}
	if tpPrice > 0 && bar.High > 0 && bar.High >= tpPrice-AmountEpsilon {
		p := tpPrice
		if up > 0 && p > up {
			p = up
		}
		if p2, ok := intradaySellPrice(p, bar.Low, bar.High, down); ok {
			return &RiskExit{Reason: "take_profit", Price: p2, Shares: avail}
		}
	}
	if cfg.TrailingStopPct > 0 && pos.PeakPrice > 0 {
		active := cfg.TrailingActivationPct <= 0 ||
			(pos.PeakPrice-avg)/avg >= cfg.TrailingActivationPct
		if active {
			trail := pos.PeakPrice * (1 - cfg.TrailingStopPct)
			if trail > 0 {
				if bar.Open > 0 && bar.Open <= trail+AmountEpsilon {
					if p, ok := openExitPrice(bar, down); ok {
						return &RiskExit{Reason: "trailing_stop", Price: p, Shares: avail}
					}
				}
				if bar.Low > 0 && bar.Low <= trail+AmountEpsilon {
					if p, ok := intradaySellPrice(trail, bar.Low, bar.High, down); ok {
						return &RiskExit{Reason: "trailing_stop", Price: p, Shares: avail}
					}
				}
			}
		}
	}
	if cfg.TimeStopDays > 0 && holding >= cfg.TimeStopDays {
		if p, ok := openExitPrice(bar, down); ok {
			return &RiskExit{Reason: "time_stop", Price: p, Shares: avail}
		}
		if p, ok := SellFillAtClose(bar, down); ok {
			return &RiskExit{Reason: "time_stop", Price: p, Shares: avail}
		}
	}
	return nil
}
