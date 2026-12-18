package service

import (
	"math"
	"time"

	"github.com/whaeon/record/internal/model"
)

// runGroup evaluates one action group for a held position. Rules are checked in
// config order; the first matching rule executes and stops the group. A matched
// rule that cannot execute (T+1 lock, cash) also stops the group: the decision
// was made, the rest of the group must not act on the same signal.
func (e *backtestEngine) runGroup(
	pos *btPosition,
	bar model.SelectionBar,
	date string,
	idx, holding int,
	up, down float64,
	action string,
	skips map[string]int,
) bool {
	for _, rule := range e.cfg.Rules {
		if rule.Action != action {
			continue
		}
		if action == "add" {
			if pos.EntryIndex == idx {
				if !e.cfg.Size.AllowAddOnEntryDay {
					continue
				}
			} else if holding < e.cfg.Size.MinHoldingDays {
				continue
			}
			if pos.Tranches >= e.cfg.Size.MaxTranches || pos.LastAddIndex == idx {
				continue
			}
		}
		price, ok := 0.0, false
		mode := "daily"
		fillMinute := -1
		fillHigh, fillLow := bar.High, bar.Low
		audit := orderAudit{}
		if e.minuteLevel != "daily" {
			res := e.minuteFill(pos, bar, holding, rule, up, down, false)
			if res.OK {
				price, ok, mode, fillMinute = res.Price, true, "minute", res.Index
				fillHigh, fillLow = res.High, res.Low
				audit = res.Audit
			} else if res.Degraded {
				price, ok = e.matchRule(pos, bar, holding, rule, up, down)
				audit = dailyOrderAudit(bar)
			} else {
				continue // matched nothing intraday
			}
		} else {
			price, ok = e.matchRule(pos, bar, holding, rule, up, down)
			audit = dailyOrderAudit(bar)
		}
		if !ok {
			continue
		}
		if action == "add" && e.boardBuyBlocked() {
			e.bump(skips, "day_broken_board")
			return false
		}
		if action == "add" {
			price = e.buyFill(price, up, fillHigh)
			// Daily approximation: a buy at the limit-up price follows the same
			// touch fill rule as entries. One-word / open-limit boards cannot be
			// bought, so an "add on limit touch" must not fill on them. Minute
			// fills already require an unlocked minute, so this guard is daily
			// only.
			if mode == "daily" && up > 0 && price >= up-amountEpsilon && !fillableSeal(bar, up) {
				if openAtLimit(bar, up) {
					e.bump(skips, "open_limit")
				} else {
					e.bump(skips, "no_fill")
				}
				return true
			}
		} else {
			price = e.sellFill(price, down, fillLow)
		}
		switch action {
		case "clear":
			avail := pos.availableShares(date)
			if avail <= 0 {
				e.bump(skips, "t1_locked")
				return true
			}
			e.sellShares(pos, date, price, avail, "clear", rule.ID+"@"+mode, audit)
			return true
		case "reduce":
			avail := pos.availableShares(date)
			if avail <= 0 {
				e.bump(skips, "t1_locked")
				return true
			}
			lot := int64(e.cfg.Size.Lot)
			shares := int64(math.Floor(float64(avail)*rule.Fraction/float64(lot))) * lot
			if shares <= 0 {
				e.bump(skips, "reduce_too_small")
				return true
			}
			if shares > avail {
				shares = avail
			}
			e.sellShares(pos, date, price, shares, "reduce", rule.ID+"@"+mode, audit)
			return true
		case "add":
			equity := e.equityAtOpen(e.lastInput, idx)
			posValue := float64(pos.Shares) * price
			shares, amount, fee, skip := e.buyShares(equity, price, rule.Size, posValue)
			if shares <= 0 {
				e.bump(skips, skip)
				return true
			}
			e.cash -= amount + fee
			pos.Shares += shares
			pos.Cost += amount + fee
			pos.EntryCost += amount + fee
			pos.Lots = append(pos.Lots, btLot{Date: date, Shares: shares, Cost: amount + fee})
			pos.Tranches++
			pos.LastAddIndex = idx
			e.adds++
			e.orders = append(e.orders, model.BacktestOrder{
				RunID: e.runID, Date: date, Code: pos.Code, Name: pos.Name,
				Side: "add", Tranche: pos.Tranches, Price: price, Shares: shares,
				Amount: amount, Fee: fee,
				Minute: audit.Minute, FreeFloatTurnover: audit.FreeFloatTurnover,
				Reason:    "rule:" + rule.ID + "@" + mode,
				CreatedAt: time.Now().UTC().Format(time.RFC3339),
			})
			e.recordBoardFill(bar, date, price, mode, fillMinute)
			if next := e.nextDate(idx); next != "" {
				e.seal2Total++
				e.sealChecks = append(e.sealChecks, sealCheck{Date: next, Code: pos.Code, Stage: 2})
			}
			return true
		}
	}
	return false
}

// matchRule returns the fill price for one rule, or false when the rule does
// not match on that day.
func (e *backtestEngine) matchRule(
	pos *btPosition,
	bar model.SelectionBar,
	holding int,
	rule model.TradeActionRule,
	up, down float64,
) (float64, bool) {
	switch rule.At {
	case "open":
		ctx := e.contextFor(pos, bar, bar.Open, holding)
		ctx.SealedKnown = false
		if !evalTradeRule(rule.Trigger, ctx) {
			return 0, false
		}
		return bar.Open, true
	case "close":
		ctx := e.contextFor(pos, bar, bar.Close, holding)
		ctx.Sealed = sealedAtLimit(bar, up)
		ctx.SealedKnown = true
		if !evalTradeRule(rule.Trigger, ctx) {
			return 0, false
		}
		return bar.Close, true
	default:
		return e.solvePrice(pos, bar, holding, rule, up, down)
	}
}

// solvePrice finds the first reachable price at which the rule matches. The
// open price wins when it matches; otherwise the matching price closest to the
// open is used (the boundary the market must cross first).
func (e *backtestEngine) solvePrice(
	pos *btPosition,
	bar model.SelectionBar,
	holding int,
	rule model.TradeActionRule,
	up, down float64,
) (float64, bool) {
	cands := priceCandidates(rule.Trigger, e.ir, bar, up, down)
	best, bestDist, found := 0.0, math.Inf(1), false
	for _, p := range cands {
		if p < bar.Low-amountEpsilon || p > bar.High+amountEpsilon {
			continue
		}
		if p < down-amountEpsilon || p > up+amountEpsilon {
			continue
		}
		ctx := e.contextFor(pos, bar, p, holding)
		ctx.Sealed = sealedAtLimit(bar, up)
		ctx.SealedKnown = true
		if !evalTradeRule(rule.Trigger, ctx) {
			continue
		}
		if math.Abs(p-bar.Open) <= amountEpsilon {
			return p, true
		}
		if d := math.Abs(p - bar.Open); d < bestDist {
			bestDist, best, found = d, p, true
		}
	}
	return best, found
}

// minuteFill walks the day's minute bars and returns the first price at which
// the rule matches. degraded means the stock has no minute data for the day and
// the caller should fall back to the daily approximation.
type minuteFillResult struct {
	Price    float64
	Index    int
	Minute   string
	High     float64
	Low      float64
	Audit    orderAudit
	OK       bool
	Degraded bool
}

func minuteAmount(m model.MinuteBar) float64 {
	if m.Amount != nil {
		return *m.Amount
	}
	px := (m.High + m.Low + m.Close) / 3
	if px <= 0 {
		px = m.Close
	}
	return px * m.Volume
}

func (e *backtestEngine) minuteFill(
	pos *btPosition,
	bar model.SelectionBar,
	holding int,
	rule model.TradeActionRule,
	up, down float64,
	entry bool,
) minuteFillResult {
	if e.minuteLevel == "daily" || e.minuteLoader == nil {
		return minuteFillResult{Index: -1}
	}
	minutes, ok := e.minuteLoader(bar.Code)
	if !ok || len(minutes) == 0 {
		e.degradedCodes[bar.Code] = true
		return minuteFillResult{Index: -1, Degraded: true}
	}
	buySide := entry || rule.Action == "add"
	cumVolume := 0.0
	cumAmount := 0.0
	runHigh, runLow := 0.0, 0.0
	for i, m := range minutes {
		cumVolume += m.Volume
		cumAmount += minuteAmount(m)
		if i == 0 {
			runHigh, runLow = m.High, m.Low
		} else {
			if m.High > runHigh {
				runHigh = m.High
			}
			if m.Low < runLow {
				runLow = m.Low
			}
		}
		if rule.At == "open" && i != 0 {
			break
		}
		if rule.At == "close" && i != len(minutes)-1 {
			continue
		}
		basePrice := m.Close
		if rule.At == "open" {
			basePrice = m.Open
		}
		if basePrice <= 0 {
			continue
		}
		prices := []float64{basePrice}
		if rule.At == "" {
			// 1-minute OHLC approximation for board trading: when the minute
			// touched limit-up but also traded below it (low < limit_up), allow
			// the board trigger at the limit-up price for that minute.
			if buySide && up > 0 && m.High >= up-amountEpsilon && m.Low < up-amountEpsilon && basePrice < up-amountEpsilon {
				prices = append(prices, up)
			}
			if !buySide && down > 0 && m.Low <= down+amountEpsilon && m.High > down+amountEpsilon && basePrice > down+amountEpsilon {
				prices = append(prices, down)
			}
		}
		for _, price := range prices {
			if buySide {
				// A minute entirely locked at limit-up cannot be bought.
				if up > 0 && price >= up-amountEpsilon && m.Low >= up-amountEpsilon {
					continue
				}
				// Opening at limit-up cannot be bought at the opening price.
				if rule.At == "open" && up > 0 && price >= up-amountEpsilon {
					continue
				}
			} else {
				if down > 0 && price <= down+amountEpsilon && m.High <= down+amountEpsilon {
					continue
				}
				if rule.At == "open" && down > 0 && price <= down+amountEpsilon {
					continue
				}
			}
			ctxBar := bar
			ctxBar.High = runHigh
			ctxBar.Low = runLow
			ctxBar.Volume = cumVolume
			ctxBar.Amount = cumAmount
			if bar.Turnover != nil && bar.Volume > 0 {
				v := *bar.Turnover * cumVolume / bar.Volume
				ctxBar.Turnover = &v
			} else {
				ctxBar.Turnover = nil
			}
			var ffTurnover *float64
			if bar.FreeFloatShares > 0 {
				v := cumVolume / float64(bar.FreeFloatShares) * 100
				ffTurnover = &v
			}
			ctxBar.FreeFloatTurnover = ffTurnover
			var ctx tradeContext
			if entry {
				tb := barAt(bar, price, up)
				tb.High = runHigh
				tb.Low = runLow
				tb.Volume = cumVolume
				tb.Amount = cumAmount
				tb.Turnover = ctxBar.Turnover
				tb.FreeFloatTurnover = ffTurnover
				if ok, _ := EvaluateIR(e.ir, tb); !ok {
					continue
				}
				ctx = e.entryTradeContext(ctxBar, price, up, down)
			} else {
				ctx = e.contextFor(pos, ctxBar, price, holding)
			}
			if rule.At == "open" {
				ctx.SealedKnown = false
			} else {
				ctx.Sealed = up > 0 && price >= up-amountEpsilon
				ctx.SealedKnown = true
			}
			if !evalTradeRule(rule.Trigger, ctx) {
				continue
			}
			audit := orderAudit{Minute: m.TS}
			if ffTurnover != nil {
				v := *ffTurnover
				audit.FreeFloatTurnover = &v
			}
			fillHigh, fillLow := m.High, m.Low
			if fillHigh <= 0 {
				fillHigh = price
			}
			if fillLow <= 0 {
				fillLow = price
			}
			return minuteFillResult{
				Price: price, Index: i, Minute: m.TS,
				High: fillHigh, Low: fillLow, Audit: audit, OK: true,
			}
		}
	}
	return minuteFillResult{Index: -1}
}

// collectEntries returns one candidate per unheld stock, using the first
// matching open rule in config order.
func (e *backtestEngine) collectEntries(input *SelectionInput, date string, skips map[string]int) []btCandidate {
	out := make([]btCandidate, 0, 64)
	for code, bar := range input.Bars {
		if _, held := e.positions[code]; held {
			continue
		}
		up, down, ok := limitPrices(bar.PreClose, limitRatioOn(bar.Board, bar.IsST, date))
		if !ok {
			continue
		}
		for _, rule := range e.cfg.Rules {
			if rule.Action != "open" {
				continue
			}
			price := 0.0
			found := false
			mode := "daily"
			skip := ""
			minuteIndex := -1
			fillHigh := bar.High
			audit := orderAudit{}
			if e.minuteLevel != "daily" {
				res := e.minuteFill(nil, bar, 0, rule, up, down, true)
				if res.OK {
					price, found, mode, minuteIndex, audit = res.Price, true, "minute", res.Index, res.Audit
					fillHigh = res.High
				} else if res.Degraded {
					price, found, skip = e.solveEntry(bar, rule, up, down)
					audit = dailyOrderAudit(bar)
				} else {
					continue
				}
			} else {
				price, found, skip = e.solveEntry(bar, rule, up, down)
				audit = dailyOrderAudit(bar)
			}
			if !found {
				if skip != "" {
					e.bump(skips, skip)
				}
				continue
			}
			price = e.buyFill(price, up, fillHigh)
			out = append(out, btCandidate{
				Bar: bar, Limit: price, RuleID: rule.ID, Mode: mode,
				MinuteIndex: minuteIndex, Audit: audit, Fillable: true, Size: rule.Size,
			})
			break
		}
	}
	return out
}

// solveEntry applies the strategy IR and the entry rule at each reachable
// price. A limit-up price only fills when the board is not one-word/locked.
func (e *backtestEngine) solveEntry(
	bar model.SelectionBar,
	rule model.TradeActionRule,
	up, down float64,
) (float64, bool, string) {
	cands := priceCandidates(rule.Trigger, e.ir, bar, up, down)
	best, bestDist, found := 0.0, math.Inf(1), false
	blocked := false
	for _, p := range cands {
		if p < bar.Low-amountEpsilon || p > bar.High+amountEpsilon {
			continue
		}
		if p < down-amountEpsilon || p > up+amountEpsilon {
			continue
		}
		tb := barAt(bar, p, up)
		if ok, _ := EvaluateIR(e.ir, tb); !ok {
			continue
		}
		ctx := e.entryTradeContext(bar, p, up, down)
		if !evalTradeRule(rule.Trigger, ctx) {
			continue
		}
		if p >= up-amountEpsilon && !fillableSeal(bar, up) {
			blocked = true
			continue
		}
		if math.Abs(p-bar.Open) <= amountEpsilon {
			return p, true, ""
		}
		if d := math.Abs(p - bar.Open); d < bestDist {
			bestDist, best, found = d, p, true
		}
	}
	if found {
		return best, true, ""
	}
	if blocked {
		if openAtLimit(bar, up) {
			return 0, false, "open_limit"
		}
		return 0, false, "no_fill"
	}
	return 0, false, ""
}

// priceCandidates lists the prices worth testing for a rule: the session's own
// prices plus every threshold the rule or the strategy IR mentions on a
// price-monotonic field.
func priceCandidates(
	trigger model.TradeRule,
	ir model.StrategyIR,
	bar model.SelectionBar,
	up, down float64,
) []float64 {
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
			case "limit_up", "limit_price":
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
					// Price equals the dynamic MA (0% boundary).
					out = append(out, roundPrice(snap.BaseSum/float64(window-1)))
					// Reverse-solve any explicit threshold for the monotonic
					// F(p)=((N-1)*p-S)/(S+p).
					for _, f := range numericValues(value) {
						k := f / 100
						denom := float64(window-1) - k
						if math.Abs(denom) > 1e-12 {
							p := snap.BaseSum * (1 + k) / denom
							if p > 0 {
								out = append(out, roundPrice(p))
							}
						}
					}
				}
			}
		case "price_cross_up_ma", "price_cross_down_ma":
			if window > 1 {
				if snap, ok := bar.MAWindows[window]; ok {
					out = append(out, roundPrice(snap.BaseSum/float64(window-1)))
				}
			}
		case "ma_compare_pct", "ma_cross_up", "ma_cross_down":
			if window > 0 && window2 > 0 && window != window2 {
				s1, ok1 := bar.MAWindows[window]
				s2, ok2 := bar.MAWindows[window2]
				if ok1 && ok2 {
					zero := (float64(window)*s2.BaseSum - float64(window2)*s1.BaseSum) / float64(window2-window)
					out = append(out, roundPrice(zero))
					if field == "ma_compare_pct" {
						for _, f := range numericValues(value) {
							r := 1 + f/100
							denom := float64(window2) - r*float64(window)
							if math.Abs(denom) > 1e-12 {
								p := (r*float64(window)*s2.BaseSum - float64(window2)*s1.BaseSum) / denom
								if p > 0 {
									out = append(out, roundPrice(p))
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
	for _, c := range ir.Conditions {
		addCond(c.Field, c.Value)
		addMA(c.Field, c.Window, c.Window2, c.Value)
	}
	seen := make(map[float64]bool, len(out))
	dedup := out[:0]
	for _, p := range out {
		p = roundPrice(p)
		if p <= 0 || seen[p] {
			continue
		}
		seen[p] = true
		dedup = append(dedup, p)
	}
	return dedup
}

// buyFill applies slippage to a buy fill, capped by the limit-up price and the
// session high (a fill above the day's high is impossible).
func (e *backtestEngine) buyFill(price, up, high float64) float64 {
	p := roundPrice(price * (1 + e.cfg.Fees.Slippage))
	if up > 0 && p > up {
		p = up
	}
	if high > 0 && p > high {
		p = high
	}
	return p
}

// sellFill applies slippage to a sell fill, floored by the limit-down price and
// the session low.
func (e *backtestEngine) sellFill(price, down, low float64) float64 {
	p := roundPrice(price * (1 - e.cfg.Fees.Slippage))
	if down > 0 && p < down {
		p = down
	}
	if low > 0 && p < low {
		p = low
	}
	return p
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

// barAt views the session as if the fill happened at the given price: close and
// pct_chg move to that price, while high/low stay the session's real range.
func barAt(bar model.SelectionBar, price, up float64) model.SelectionBar {
	tb := bar
	if bar.PreClose > 0 {
		tb.PctChg = (price - bar.PreClose) / bar.PreClose * 100
	}
	tb.Close = price
	tb.IsLimitUp = price >= up-amountEpsilon
	if bar.FreeFloatMktcap != nil && bar.Close > 0 {
		v := *bar.FreeFloatMktcap * price / bar.Close
		tb.FreeFloatMktcap = &v
	}
	if bar.TotalMktcap != nil && bar.Close > 0 {
		v := *bar.TotalMktcap * price / bar.Close
		tb.TotalMktcap = &v
	}
	return tb
}

// entryContext is the trade context for a stock we do not hold yet.
func entryContext(bar model.SelectionBar, price, up, down float64) tradeContext {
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
	return tradeContext{
		Price: price, MAWindows: bar.MAWindows, LimitPrice: up, LimitDown: down,
		DistToUpPct: distUp, DistToDownPct: distDown,
		AtLimitUp: price >= up-amountEpsilon, AtLimitDown: price <= down+amountEpsilon,
		Open: bar.Open, PrevClose: bar.PreClose, PctChg: pct,
		OpenPct: openPct, FromOpenPct: fromOpenPct, HighPct: highPct, LowPct: lowPct,
		Amplitude: amplitude, HighRatio: highRatio,
		Turnover: turnover, HasTurnover: hasTurnover, Amount: bar.Amount / yi,
		FreeFloatMktcap: capYi, TotalMktcap: totalCapYi,
		FreeFloatTurnover: ffTurnover, HasFreeFloatTurnover: hasFFTurnover,
		Tranche: 1, ConsecutiveCount: derefInt(bar.ConsecutiveCount),
		Board: bar.Board, OpenLimit: openAtLimit(bar, up),
		OneWord: oneWordUp(bar, up), OneWordDown: oneWordDown(bar, down),
		TouchedLimit: bar.High >= up-amountEpsilon,
		IsST:         bar.IsST,
	}
}

// sellShares sells a number of shares with FIFO cost accounting. A partial sale
// keeps the position and its remaining lots; a full sale closes it and records
// the completed trade.
// annotateOrderReturns derives the whole-position return rate for full-exit
// orders from the persisted order stream. Old runs gain the rate without a
// schema migration, and clearing positions reset the accumulator so a later
// re-entry starts a fresh position.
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

func (e *backtestEngine) sellShares(
	pos *btPosition,
	date string,
	price float64,
	shares int64,
	side, reason string,
	audit orderAudit,
) {
	if pos == nil || shares <= 0 || price <= 0 {
		return
	}
	if shares > pos.Shares {
		shares = pos.Shares
	}
	remaining := shares
	cost := 0.0
	next := make([]btLot, 0, len(pos.Lots))
	for _, lot := range pos.Lots {
		if remaining <= 0 {
			next = append(next, lot)
			continue
		}
		take := lot.Shares
		if take > remaining {
			take = remaining
		}
		unit := 0.0
		if lot.Shares > 0 {
			unit = lot.Cost / float64(lot.Shares)
		}
		cost += unit * float64(take)
		remaining -= take
		if take < lot.Shares {
			next = append(next, btLot{Date: lot.Date, Shares: lot.Shares - take, Cost: lot.Cost - unit*float64(take)})
		}
	}
	pos.Lots = next
	amount := float64(shares) * price
	fee := e.sellFee(amount)
	proceeds := amount - fee
	pnl := proceeds - cost
	e.cash += proceeds
	pos.Shares -= shares
	pos.Cost -= cost
	pos.Realized += pnl
	e.sells++
	e.orders = append(e.orders, model.BacktestOrder{
		RunID: e.runID, Date: date, Code: pos.Code, Name: pos.Name,
		Side: side, Tranche: pos.Tranches, Price: price, Shares: shares,
		Amount: amount, Fee: fee, PnL: pnl,
		Minute: audit.Minute, FreeFloatTurnover: audit.FreeFloatTurnover,
		Reason:    reason,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	})
	if pos.Shares <= 0 {
		base := pos.EntryCost
		if base <= 0 {
			base = pos.Cost + cost
		}
		ret := 0.0
		if base > 0 {
			ret = pos.Realized / base * 100
		}
		if n := len(e.orders); n > 0 {
			rate := ret
			e.orders[n-1].PnLRate = &rate
		}
		e.trades = append(e.trades, btTrade{
			Return:      ret,
			Pnl:         pos.Realized,
			HoldingDays: e.dateIndex[date] - pos.EntryIndex,
		})
		delete(e.positions, pos.Code)
	}
}
