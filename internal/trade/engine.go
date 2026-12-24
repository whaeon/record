package trade

import (
	"math"

	"github.com/whaeon/record/internal/condition"
	"github.com/whaeon/record/internal/model"
)

// Engine is the shared buy/sell decision and portfolio engine. Backtests feed
// full historical bars to it and apply plans; live execution feeds only the
// current partial bar and turns plans into execution intents, then applies the
// human-confirmed actual fill through the same portfolio arithmetic.
type Engine struct {
	Config        model.BacktestConfig
	Cash          float64
	Positions     map[string]*Position
	MinuteLevel   string
	MinuteLoader  func(code string) ([]model.MinuteBar, bool)
	DegradedCodes map[string]bool

	Date                 string
	PrevStrategySealRate float64
	HasPrevStrategySeal  bool
	PrevDayStatuses      map[string]string
	HasPrevDayData       bool

	DayBoardFills  int
	DayBoardBroken bool

	// LiveNow makes rule matching evaluate only at the current visible price
	// (bar.Close) instead of solving over the day's high/low range. LiveMinute
	// and CloseEvalFrom gate At=close rules to the configured closing window.
	LiveNow       bool
	LiveMinute    string
	CloseEvalFrom string
	OpenEvalUntil string

	// RequireMinutes forbids silent daily fallback when minute-level
	// execution is requested and a code has no minute bars.
	RequireMinutes bool
	// EntryNotBefore maps code -> HH:MM. When signal_mode=minute_replay, entry
	// execution may not use minutes before the strategy signal first appeared.
	EntryNotBefore map[string]string

	// ApplyFillModel enables T-145 board fill probability/queue models. Live
	// execution keeps this false so human-confirmed fills are never randomly
	// dropped by backtest assumptions.
	ApplyFillModel bool
	FillSeed       int64
}

func NewEngine(cfg model.BacktestConfig) *Engine {
	level := cfg.Execution.Level
	if level == "" {
		level = "daily"
	}
	return &Engine{
		Config:        cfg,
		Cash:          cfg.Size.InitialCapital,
		Positions:     map[string]*Position{},
		MinuteLevel:   level,
		DegradedCodes: map[string]bool{},
	}
}

// SetDay resets the per-day guard and minute-degradation state.
func (e *Engine) SetDay(date string) {
	e.Date = date
	e.DayBoardFills = 0
	e.DayBoardBroken = false
	e.DegradedCodes = map[string]bool{}
	e.EntryNotBefore = nil
}

func (e *Engine) SortedPositions() []string {
	codes := make([]string, 0, len(e.Positions))
	for code := range e.Positions {
		codes = append(codes, code)
	}
	for i := 1; i < len(codes); i++ {
		for j := i; j > 0 && codes[j] < codes[j-1]; j-- {
			codes[j], codes[j-1] = codes[j-1], codes[j]
		}
	}
	return codes
}

// SetPreviousDayInput computes the previous trading day's closing status for
// every stock. A nil/empty input means that day's data was unavailable.
func (e *Engine) SetPreviousDayInput(bars map[string]model.SelectionBar, date string) {
	if bars == nil {
		e.PrevDayStatuses = nil
		e.HasPrevDayData = false
		return
	}
	statuses := make(map[string]string, len(bars))
	for code, bar := range bars {
		statuses[code] = ComputePrevDayStatus(bar, date)
	}
	e.PrevDayStatuses = statuses
	e.HasPrevDayData = true
}

func (e *Engine) PreviousDayStatus(code string) (string, bool) {
	if !e.HasPrevDayData {
		return "", false
	}
	status, ok := e.PrevDayStatuses[code]
	if !ok {
		return condition.PrevDayStatusNormal, true
	}
	return status, true
}

func ComputePrevDayStatus(bar model.SelectionBar, date string) string {
	up, down, ok := LimitPrices(bar.PreClose, LimitRatioOn(bar.Board, bar.IsST, date))
	if !ok {
		return condition.PrevDayStatusNormal
	}
	sealedUp := SealedAtLimit(bar, up) || bar.IsLimitUp
	sealedDown := down > 0 && bar.Close > 0 && bar.Close <= down+AmountEpsilon
	touchedUp := up > 0 && (bar.High >= up-AmountEpsilon || bar.IsLimitUp)
	switch {
	case OneWordUp(bar, up):
		return condition.PrevDayStatusOneWordUp
	case OneWordDown(bar, down):
		return condition.PrevDayStatusOneWordDown
	case sealedUp:
		return condition.PrevDayStatusLimitUp
	case sealedDown:
		return condition.PrevDayStatusLimitDown
	case touchedUp && !sealedUp:
		return condition.PrevDayStatusFailedLimit
	default:
		return condition.PrevDayStatusNormal
	}
}

func (e *Engine) EntryTradeContext(bar model.SelectionBar, price, up, down float64) Context {
	ctx := EntryContext(bar, price, up, down)
	ctx.MAWindows = bar.MAWindows
	ctx.PrevStrategySealRate = e.PrevStrategySealRate
	ctx.HasPrevStrategySeal = e.HasPrevStrategySeal
	ctx.PrevDayStatus, ctx.HasPrevDay = e.PreviousDayStatus(bar.Code)
	return ctx
}

func (e *Engine) ContextFor(pos *Position, bar model.SelectionBar, price float64, holding int) Context {
	avg := 0.0
	if pos != nil && pos.Shares > 0 {
		avg = pos.Cost / float64(pos.Shares)
	}
	ret := 0.0
	if avg > 0 {
		ret = (price - avg) / avg * 100
	}
	up, down, ok := LimitPrices(bar.PreClose, LimitRatioOn(bar.Board, bar.IsST, e.Date))
	ctx := baseContext(bar, price, up, down)
	if ok && bar.PreClose > 0 {
		ctx.DistToUpPct = (up - price) / bar.PreClose * 100
		ctx.DistToDownPct = (price - down) / bar.PreClose * 100
	}
	ctx.AtLimitUp = ok && price >= up-AmountEpsilon
	ctx.AtLimitDown = ok && price <= down+AmountEpsilon
	ctx.OpenLimit = ok && OpenAtLimit(bar, up)
	ctx.OneWord = ok && OneWordUp(bar, up)
	ctx.OneWordDown = ok && OneWordDown(bar, down)
	ctx.TouchedLimit = ok && bar.High >= up-AmountEpsilon
	ctx.HoldingDays = holding
	if pos != nil {
		ctx.Tranche = pos.Tranches
		ctx.PrevSealed = pos.PrevSealed
	}
	ctx.PositionReturn = ret
	ctx.PrevStrategySealRate = e.PrevStrategySealRate
	ctx.HasPrevStrategySeal = e.HasPrevStrategySeal
	ctx.PrevDayStatus, ctx.HasPrevDay = e.PreviousDayStatus(bar.Code)
	return ctx
}

// --- daily / minute matching -------------------------------------------------

func (e *Engine) closeRuleAllowed(rule model.TradeActionRule) bool {
	if e.LiveMinute == "" {
		return true
	}
	if rule.At == "close" && e.CloseEvalFrom != "" && e.LiveMinute < e.CloseEvalFrom {
		return false
	}
	if rule.At == "open" && e.OpenEvalUntil != "" && e.LiveMinute > e.OpenEvalUntil {
		return false
	}
	return true
}

func (e *Engine) MatchRule(pos *Position, bar model.SelectionBar, holding int, rule model.TradeActionRule, up, down float64) (float64, bool) {
	if !e.closeRuleAllowed(rule) {
		return 0, false
	}
	switch rule.At {
	case "open":
		ctx := e.ContextFor(pos, bar, bar.Open, holding)
		ctx.SealedKnown = false
		if !EvalRule(rule.Trigger, ctx) {
			return 0, false
		}
		return bar.Open, true
	case "close":
		ctx := e.ContextFor(pos, bar, bar.Close, holding)
		ctx.Sealed = SealedAtLimit(bar, up)
		ctx.SealedKnown = true
		if !EvalRule(rule.Trigger, ctx) {
			return 0, false
		}
		return bar.Close, true
	default:
		if e.LiveNow {
			price := bar.Close
			if price <= 0 {
				return 0, false
			}
			ctx := e.ContextFor(pos, bar, price, holding)
			ctx.Sealed = SealedAtLimit(bar, up)
			ctx.SealedKnown = e.LiveMinute >= e.CloseEvalFrom || e.CloseEvalFrom == ""
			if !EvalRule(rule.Trigger, ctx) {
				return 0, false
			}
			return price, true
		}
		return e.solvePrice(pos, bar, holding, rule, up, down)
	}
}

func (e *Engine) solvePrice(pos *Position, bar model.SelectionBar, holding int, rule model.TradeActionRule, up, down float64) (float64, bool) {
	cands := PriceCandidates(rule.Trigger, bar, up, down)
	best, bestDist, found := 0.0, math.Inf(1), false
	for _, p := range cands {
		if p < bar.Low-AmountEpsilon || p > bar.High+AmountEpsilon {
			continue
		}
		if p < down-AmountEpsilon || p > up+AmountEpsilon {
			continue
		}
		ctx := e.ContextFor(pos, bar, p, holding)
		ctx.Sealed = SealedAtLimit(bar, up)
		ctx.SealedKnown = true
		if !EvalRule(rule.Trigger, ctx) {
			continue
		}
		if math.Abs(p-bar.Open) <= AmountEpsilon {
			return p, true
		}
		if d := math.Abs(p - bar.Open); d < bestDist {
			bestDist, best, found = d, p, true
		}
	}
	return best, found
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

func (e *Engine) MinuteFill(pos *Position, bar model.SelectionBar, holding int, rule model.TradeActionRule, up, down float64, entry bool) MinuteFillResult {
	if !e.closeRuleAllowed(rule) {
		return MinuteFillResult{Index: -1}
	}
	if e.MinuteLevel == "daily" || e.MinuteLoader == nil {
		return MinuteFillResult{Index: -1}
	}
	minutes, ok := e.MinuteLoader(bar.Code)
	if !ok || len(minutes) == 0 {
		e.DegradedCodes[bar.Code] = true
		return MinuteFillResult{Index: -1, Degraded: true}
	}
	buySide := entry || rule.Action == "add"
	cumVolume, cumAmount := 0.0, 0.0
	runHigh, runLow := 0.0, 0.0
	notBefore := ""
	if entry {
		notBefore = e.EntryNotBefore[bar.Code]
	}
	side := "buy"
	if !buySide {
		side = "sell"
	}
	fillMode := e.Config.Fill.Mode
	fillModelOn := e.ApplyFillModel && fillMode != "" && fillMode != model.FillModeTouch
	queueBuyPending := false
	queueStartIdx := -1
	queueStartMinute := 0
	queueAttempts := 0
	lastClock := 0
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
		if notBefore != "" && m.TS < notBefore {
			continue
		}
		nowClock := clockMinutes(m.TS)
		lastClock = nowClock
		if queueBuyPending && e.Config.Fill.QueueTimeoutMinutes > 0 &&
			nowClock-queueStartMinute > e.Config.Fill.QueueTimeoutMinutes {
			return MinuteFillResult{Index: -1, SkipReason: "queue_timeout"}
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
			if buySide && up > 0 && m.High >= up-AmountEpsilon && m.Low < up-AmountEpsilon && basePrice < up-AmountEpsilon {
				prices = append(prices, up)
			}
			if !buySide && down > 0 && m.Low <= down+AmountEpsilon && m.High > down+AmountEpsilon && basePrice > down+AmountEpsilon {
				prices = append(prices, down)
			}
		}
		queuedThisMinute := false
		for _, price := range prices {
			if queuedThisMinute {
				continue
			}
			if buySide {
				if up > 0 && price >= up-AmountEpsilon && m.Low >= up-AmountEpsilon {
					continue
				}
				if rule.At == "open" && up > 0 && price >= up-AmountEpsilon {
					continue
				}
			} else {
				if down > 0 && price <= down+AmountEpsilon && m.High <= down+AmountEpsilon {
					continue
				}
				if rule.At == "open" && down > 0 && price <= down+AmountEpsilon {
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
			// Do not leak full-day limit-pool facts into a minute evaluation.
			ctxBar.IsLimitUp = up > 0 && price >= up-AmountEpsilon
			ctxBar.IsFailedLimit = up > 0 && runHigh >= up-AmountEpsilon && price < up-AmountEpsilon
			ctxBar.ConsecutiveCount = nil
			var ctx Context
			if entry {
				ctx = e.EntryTradeContext(ctxBar, price, up, down)
			} else {
				ctx = e.ContextFor(pos, ctxBar, price, holding)
			}
			if rule.At == "open" {
				ctx.SealedKnown = false
			} else {
				ctx.Sealed = up > 0 && price >= up-AmountEpsilon
				ctx.SealedKnown = true
			}
			if !EvalRule(rule.Trigger, ctx) {
				continue
			}
			audit := OrderAudit{Minute: m.TS}
			if ffTurnover != nil {
				v := *ffTurnover
				audit.FreeFloatTurnover = &v
			}
			if fillModelOn {
				atUp := buySide && up > 0 && price >= up-AmountEpsilon
				atDown := !buySide && down > 0 && price <= down+AmountEpsilon
				switch fillMode {
				case model.FillModeProbability:
					if (atUp || atDown) && !e.boardProbabilityPass(bar.Code, rule, rule.Action, side, m.TS) {
						return MinuteFillResult{Index: -1, SkipReason: "board_unfilled"}
					}
				case model.FillModeQueue:
					if atUp {
						if !queueBuyPending {
							queueBuyPending = true
							queueStartIdx = i
							queueStartMinute = nowClock
							queuedThisMinute = true
							continue
						}
						if i <= queueStartIdx {
							queuedThisMinute = true
							continue
						}
						// Queue mode waits for a later minute that opens the board
						// (low below limit) and re-seals by the close.
						if !(m.Low < up-AmountEpsilon && m.Close >= up-AmountEpsilon) {
							continue
						}
						turnover, hasTurnover := 0.0, false
						if ffTurnover != nil {
							turnover, hasTurnover = *ffTurnover, true
						} else if ctxBar.Turnover != nil {
							turnover, hasTurnover = *ctxBar.Turnover, true
						}
						if max := e.Config.Fill.QueueMaxTurnoverPct; max > 0 && hasTurnover && turnover > max {
							return MinuteFillResult{Index: -1, SkipReason: "board_unfilled"}
						}
						if min := e.Config.Fill.QueueMinTurnoverPct; min > 0 && (!hasTurnover || turnover < min) {
							queueAttempts++
							if queueAttempts >= e.Config.Fill.QueueMaxAttempts {
								return MinuteFillResult{Index: -1, SkipReason: "queue_timeout"}
							}
							continue
						}
					}
				}
			}
			fillHigh, fillLow := m.High, m.Low
			if fillHigh <= 0 {
				fillHigh = price
			}
			if fillLow <= 0 {
				fillLow = price
			}
			return MinuteFillResult{Price: price, Index: i, Minute: m.TS, High: fillHigh, Low: fillLow, Volume: m.Volume, Audit: audit, OK: true}
		}
	}
	if queueBuyPending {
		if e.Config.Fill.QueueTimeoutMinutes > 0 && lastClock-queueStartMinute > e.Config.Fill.QueueTimeoutMinutes {
			return MinuteFillResult{Index: -1, SkipReason: "queue_timeout"}
		}
		return MinuteFillResult{Index: -1, SkipReason: "board_unfilled"}
	}
	return MinuteFillResult{Index: -1}
}

// EntryCandidates returns one candidate per unheld stock in the day's hit pool,
// using the first matching open rule.
func (e *Engine) EntryCandidates(bars map[string]model.SelectionBar, date string, skips map[string]int, pool map[string]bool, bump func(map[string]int, string)) []Candidate {
	out := make([]Candidate, 0, 64)
	codes := make([]string, 0, len(bars))
	if pool == nil {
		for code := range bars {
			codes = append(codes, code)
		}
	} else {
		for code := range pool {
			if _, ok := bars[code]; ok {
				codes = append(codes, code)
			}
		}
	}
	sortStrings(codes)
	for _, code := range codes {
		bar := bars[code]
		if _, held := e.Positions[code]; held {
			continue
		}
		up, down, ok := LimitPrices(bar.PreClose, LimitRatioOn(bar.Board, bar.IsST, date))
		if !ok {
			continue
		}
		for _, rule := range e.Config.Rules {
			if rule.Action != "open" {
				continue
			}
			price := 0.0
			basePrice := 0.0
			found := false
			mode := "daily"
			skip := ""
			minuteIndex := -1
			fillHigh := bar.High
			fillLow := bar.Low
			volume := bar.Volume
			audit := OrderAudit{}
			if e.MinuteLevel != "daily" {
				res := e.MinuteFill(nil, bar, 0, rule, up, down, true)
				if res.OK {
					price, found, mode, minuteIndex, audit = res.Price, true, "minute", res.Index, res.Audit
					basePrice = res.Price
					fillHigh, fillLow, volume = res.High, res.Low, res.Volume
				} else if res.SkipReason != "" {
					if bump != nil {
						bump(skips, res.SkipReason)
					}
					continue
				} else if res.Degraded {
					if e.RequireMinutes {
						if bump != nil {
							bump(skips, "minute_missing")
						}
						continue
					}
					price, found, skip = e.SolveEntry(bar, rule, up, down)
					basePrice = price
					audit = DailyOrderAudit(bar)
				} else {
					continue
				}
			} else {
				price, found, skip = e.SolveEntry(bar, rule, up, down)
				basePrice = price
				audit = DailyOrderAudit(bar)
			}
			if !found {
				if skip != "" && bump != nil {
					bump(skips, skip)
				}
				continue
			}
			price = e.BuyFill(basePrice, up, fillHigh)
			out = append(out, Candidate{
				Bar: bar, Limit: price, BasePrice: basePrice, RuleID: rule.ID, Mode: mode,
				MinuteIndex: minuteIndex, Audit: audit, Fillable: true, Size: rule.Size,
				FillHigh: fillHigh, FillLow: fillLow, Volume: volume,
			})
			break
		}
	}
	return out
}

func (e *Engine) SolveEntry(bar model.SelectionBar, rule model.TradeActionRule, up, down float64) (float64, bool, string) {
	if !e.closeRuleAllowed(rule) {
		return 0, false, ""
	}
	if e.LiveNow {
		price := bar.Close
		if price <= 0 {
			return 0, false, ""
		}
		ctx := e.EntryTradeContext(bar, price, up, down)
		ctx.Sealed = SealedAtLimit(bar, up)
		ctx.SealedKnown = e.LiveMinute >= e.CloseEvalFrom || e.CloseEvalFrom == ""
		if !EvalRule(rule.Trigger, ctx) {
			return 0, false, ""
		}
		if up > 0 && price >= up-AmountEpsilon && !FillableSeal(bar, up) {
			if OpenAtLimit(bar, up) {
				return 0, false, "open_limit"
			}
			return 0, false, "no_fill"
		}
		return price, true, ""
	}
	cands := PriceCandidates(rule.Trigger, bar, up, down)
	best, bestDist, found := 0.0, math.Inf(1), false
	blocked := false
	for _, p := range cands {
		if p < bar.Low-AmountEpsilon || p > bar.High+AmountEpsilon {
			continue
		}
		if p < down-AmountEpsilon || p > up+AmountEpsilon {
			continue
		}
		ctx := e.EntryTradeContext(bar, p, up, down)
		if !EvalRule(rule.Trigger, ctx) {
			continue
		}
		if p >= up-AmountEpsilon && !FillableSeal(bar, up) {
			blocked = true
			continue
		}
		if reason := e.boardModelDailyReject(bar, rule, "open", "buy", p, up, down); reason != "" {
			return 0, false, reason
		}
		if math.Abs(p-bar.Open) <= AmountEpsilon {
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
		if OpenAtLimit(bar, up) {
			return 0, false, "open_limit"
		}
		return 0, false, "no_fill"
	}
	return 0, false, ""
}

// --- board guard -------------------------------------------------------------

func (e *Engine) BoardBuyBlocked() bool {
	g := e.Config.IntradayGuard
	if !g.FailedBoardStop {
		return false
	}
	need := g.MinBoardFills
	if need < 1 {
		need = 1
	}
	return e.DayBoardFills >= need && e.DayBoardBroken
}

func (e *Engine) RecordBoardFill(bar model.SelectionBar, date string, price float64, mode string, fillMinute int) {
	if !e.Config.IntradayGuard.FailedBoardStop {
		return
	}
	up, _, ok := LimitPrices(bar.PreClose, LimitRatioOn(bar.Board, bar.IsST, date))
	if !ok || price < up-AmountEpsilon {
		return
	}
	e.DayBoardFills++
	if e.DayBoardBroken {
		return
	}
	if mode == "minute" && fillMinute >= 0 && e.MinuteLoader != nil {
		if minutes, ok := e.MinuteLoader(bar.Code); ok && len(minutes) > 0 {
			for i := fillMinute + 1; i < len(minutes); i++ {
				if minutes[i].Low < up-AmountEpsilon {
					e.DayBoardBroken = true
					return
				}
			}
		}
	}
	if bar.Close < up-AmountEpsilon {
		e.DayBoardBroken = true
	}
}

// --- sizing and fees ---------------------------------------------------------

func (e *Engine) BuyShares(equity, price float64, size *model.TradeSize, posValue float64) (int64, float64, float64, string) {
	if equity <= 0 || price <= 0 {
		return 0, 0, 0, "no_cash"
	}
	lot := int64(e.Config.Size.Lot)
	if lot < 1 {
		lot = 100
	}
	pct := e.Config.Size.DefaultPositionPct
	if pct <= 0 {
		pct = e.Config.Size.EquityPct
	}
	target := equity * pct
	if size != nil {
		switch size.Type {
		case "pct":
			target = equity * size.Value
		case "amount":
			target = size.Value
		}
	}
	maxPos := e.Config.Size.MaxPositionPct
	if maxPos <= 0 {
		maxPos = 1
	}
	if room := equity*maxPos - posValue; target > room {
		target = room
	}
	if target <= 0 {
		return 0, 0, 0, "max_position"
	}
	maxTotal := e.Config.Size.MaxTotalPct
	if maxTotal <= 0 {
		maxTotal = 1
	}
	totalValue := equity - e.Cash
	if room := equity*maxTotal - totalValue; target > room {
		target = room
	}
	if target <= 0 {
		return 0, 0, 0, "max_total"
	}
	if target > e.Cash {
		target = e.Cash
	}
	shares := int64(math.Floor(target/price/float64(lot))) * lot
	for shares > 0 {
		amount := float64(shares) * price
		fee := e.BuyFee(amount)
		if amount+fee <= e.Cash+1e-9 {
			return shares, amount, fee, ""
		}
		shares -= lot
	}
	return 0, 0, 0, "no_cash"
}

func (e *Engine) BuyFee(amount float64) float64 {
	commission := amount * e.Config.Fees.CommissionRate
	if commission < e.Config.Fees.MinCommission {
		commission = e.Config.Fees.MinCommission
	}
	return commission + amount*e.Config.Fees.TransferRate
}

func (e *Engine) SellFee(amount float64) float64 {
	commission := amount * e.Config.Fees.CommissionRate
	if commission < e.Config.Fees.MinCommission {
		commission = e.Config.Fees.MinCommission
	}
	return commission + amount*e.Config.Fees.TransferRate + amount*e.Config.Fees.StampRate
}

func (e *Engine) BuyFill(price, up, high float64) float64 {
	return e.BuyFillForShares(price, up, high, 0, 0)
}

func (e *Engine) SellFill(price, down, low float64) float64 {
	return e.SellFillForShares(price, down, low, 0, 0)
}

// --- action planning (no state mutation) -------------------------------------

// PlanPositionAction evaluates the clear/reduce/add group for one held
// position and returns the first executable plan. handled reports that the
// group hit its first matching rule (even if it was skipped), preserving the
// "first decision stops the group" semantics.
func (e *Engine) PlanPositionAction(
	pos *Position,
	bar model.SelectionBar,
	date string,
	idx, holding int,
	up, down float64,
	equity float64,
	action string,
	skips map[string]int,
	bump func(map[string]int, string),
) (*Plan, bool) {
	if action == "add" {
		if pos == nil || pos.Shares <= 0 {
			return nil, false
		}
		if _, ok := e.Positions[pos.Code]; !ok {
			return nil, false
		}
	}
	for _, rule := range e.Config.Rules {
		if rule.Action != action {
			continue
		}
		if action == "add" {
			if pos.EntryIndex == idx {
				if !e.Config.Size.AllowAddOnEntryDay {
					continue
				}
			} else if holding < e.Config.Size.MinHoldingDays {
				continue
			}
			if pos.Tranches >= e.Config.Size.MaxTranches || pos.LastAddIndex == idx {
				continue
			}
		}
		price, ok := 0.0, false
		mode := "daily"
		fillMinute := -1
		fillHigh, fillLow := bar.High, bar.Low
		volume := bar.Volume
		audit := OrderAudit{}
		if e.MinuteLevel != "daily" {
			res := e.MinuteFill(pos, bar, holding, rule, up, down, false)
			if res.OK {
				price, ok, mode, fillMinute = res.Price, true, "minute", res.Index
				fillHigh, fillLow, volume = res.High, res.Low, res.Volume
				audit = res.Audit
			} else if res.SkipReason != "" {
				if bump != nil {
					bump(skips, res.SkipReason)
				}
				continue
			} else if res.Degraded {
				if e.RequireMinutes {
					if bump != nil {
						bump(skips, "minute_missing")
					}
					continue
				}
				price, ok = e.MatchRule(pos, bar, holding, rule, up, down)
				audit = DailyOrderAudit(bar)
			} else {
				continue
			}
		} else {
			price, ok = e.MatchRule(pos, bar, holding, rule, up, down)
			audit = DailyOrderAudit(bar)
		}
		if !ok {
			continue
		}
		if action == "add" && e.BoardBuyBlocked() {
			if bump != nil {
				bump(skips, "day_broken_board")
			}
			return nil, false
		}
		rawPrice := price
		if action == "add" {
			price = e.BuyFill(rawPrice, up, fillHigh)
			if mode == "daily" && up > 0 && price >= up-AmountEpsilon && !FillableSeal(bar, up) {
				if bump != nil {
					if OpenAtLimit(bar, up) {
						bump(skips, "open_limit")
					} else {
						bump(skips, "no_fill")
					}
				}
				return nil, true
			}
			if mode == "daily" && rawPrice >= up-AmountEpsilon {
				if reason := e.boardModelDailyReject(bar, rule, "add", "buy", rawPrice, up, down); reason != "" {
					if bump != nil {
						bump(skips, reason)
					}
					return nil, true
				}
			}
		} else {
			price = e.SellFill(rawPrice, down, fillLow)
		}
		reason := "rule:" + rule.ID + "@" + mode
		switch action {
		case "clear":
			avail := pos.AvailableShares(date)
			if avail <= 0 {
				if bump != nil {
					bump(skips, "t1_locked")
				}
				return nil, true
			}
			p := e.makePlan(pos, bar, "clear", price, avail, rule, mode, reason, audit, fillMinute)
			p.BasePrice, p.FillHigh, p.FillLow, p.Volume, p.PlannedShares = rawPrice, fillHigh, fillLow, volume, avail
			return p, true
		case "reduce":
			avail := pos.AvailableShares(date)
			if avail <= 0 {
				if bump != nil {
					bump(skips, "t1_locked")
				}
				return nil, true
			}
			lot := int64(e.Config.Size.Lot)
			if lot < 1 {
				lot = 100
			}
			shares := int64(math.Floor(float64(avail)*rule.Fraction/float64(lot))) * lot
			if shares <= 0 {
				if bump != nil {
					bump(skips, "reduce_too_small")
				}
				return nil, true
			}
			if shares > avail {
				shares = avail
			}
			p := e.makePlan(pos, bar, "reduce", price, shares, rule, mode, reason, audit, fillMinute)
			p.BasePrice, p.FillHigh, p.FillLow, p.Volume, p.PlannedShares = rawPrice, fillHigh, fillLow, volume, shares
			return p, true
		case "add":
			posValue := float64(pos.Shares) * price
			shares, amount, fee, skip := e.BuyShares(equity, price, rule.Size, posValue)
			if shares <= 0 {
				if bump != nil {
					bump(skips, skip)
				}
				return nil, true
			}
			plan := e.makePlan(pos, bar, "add", price, shares, rule, mode, reason, audit, fillMinute)
			plan.Amount, plan.Fee, plan.FeeSet = amount, fee, true
			plan.Tranche = pos.Tranches + 1
			plan.BasePrice, plan.FillHigh, plan.FillLow, plan.Volume, plan.PlannedShares = rawPrice, fillHigh, fillLow, volume, shares
			return plan, true
		}
	}
	return nil, false
}

func (e *Engine) makePlan(pos *Position, bar model.SelectionBar, action string, price float64, shares int64, rule model.TradeActionRule, mode, reason string, audit OrderAudit, fillMinute int) *Plan {
	side := "sell"
	if action == "add" {
		side = "buy"
	}
	p := &Plan{
		Code: bar.Code, Name: bar.Name, Board: bar.Board, Action: action, Side: side,
		Price: price, Shares: shares, RuleID: rule.ID, Mode: mode, Reason: reason,
		Audit: audit, MinuteIndex: fillMinute, ATR: bar.ATR,
	}
	if pos != nil {
		p.Tranche = pos.Tranches
	}
	return p
}

// ApplyPlan mutates portfolio state and returns the resulting fill.
func (e *Engine) ApplyPlan(plan *Plan, date string, idx int) Fill {
	if plan == nil || plan.Shares <= 0 || plan.Price <= 0 {
		return Fill{}
	}
	if plan.Side == "buy" {
		amount := float64(plan.Shares) * plan.Price
		fee := plan.Fee
		if !plan.FeeSet && fee == 0 {
			fee = e.BuyFee(amount)
		}
		e.Cash -= amount + fee
		pos := e.Positions[plan.Code]
		if plan.Action == "open" || pos == nil {
			pos = &Position{
				Code: plan.Code, Name: plan.Name, Board: plan.Board,
				Shares: plan.Shares, Cost: amount + fee, Tranches: 1,
				EntryDate: date, EntryIndex: idx, LastAddIndex: -1,
				LastPrice: plan.Price, PeakPrice: plan.Price, EntryATR: plan.ATR,
				Lots:      []Lot{{Date: date, Shares: plan.Shares, Cost: amount + fee}},
				EntryCost: amount + fee,
			}
			e.Positions[plan.Code] = pos
		} else {
			pos.Shares += plan.Shares
			pos.Cost += amount + fee
			pos.EntryCost += amount + fee
			pos.Lots = append(pos.Lots, Lot{Date: date, Shares: plan.Shares, Cost: amount + fee})
			pos.Tranches++
			pos.LastAddIndex = idx
			pos.LastPrice = plan.Price
			if plan.Price > pos.PeakPrice {
				pos.PeakPrice = plan.Price
			}
			if pos.EntryATR <= 0 && plan.ATR > 0 {
				pos.EntryATR = plan.ATR
			}
		}
		slippageCost := 0.0
		if plan.BasePrice > 0 {
			slippageCost = math.Abs(plan.Price-plan.BasePrice) * float64(plan.Shares)
		}
		return Fill{
			Code: plan.Code, Name: plan.Name, Action: plan.Action, Side: "buy",
			Tranche: pos.Tranches, Price: plan.Price, Shares: plan.Shares,
			Amount: amount, Fee: fee, Reason: plan.Reason,
			Minute: plan.Audit.Minute, FreeFloatTurnover: plan.Audit.FreeFloatTurnover,
			SlippageCost: slippageCost,
		}
	}
	pos := e.Positions[plan.Code]
	if pos == nil {
		return Fill{}
	}
	fill := e.applySell(pos, plan.Action, plan.Price, plan.Shares, date, idx, plan.Reason, plan.Audit)
	if plan.BasePrice > 0 && fill.Shares > 0 {
		fill.SlippageCost = math.Abs(plan.Price-plan.BasePrice) * float64(fill.Shares)
	}
	return fill
}

func (e *Engine) applySell(pos *Position, action string, price float64, shares int64, date string, idx int, reason string, audit OrderAudit) Fill {
	if shares > pos.Shares {
		shares = pos.Shares
	}
	remaining := shares
	cost := 0.0
	next := make([]Lot, 0, len(pos.Lots))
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
			next = append(next, Lot{Date: lot.Date, Shares: lot.Shares - take, Cost: lot.Cost - unit*float64(take)})
		}
	}
	pos.Lots = next
	amount := float64(shares) * price
	fee := e.SellFee(amount)
	proceeds := amount - fee
	pnl := proceeds - cost
	e.Cash += proceeds
	pos.Shares -= shares
	pos.Cost -= cost
	pos.Realized += pnl
	pos.LastPrice = price
	fill := Fill{
		Code: pos.Code, Name: pos.Name, Action: action, Side: "sell",
		Tranche: pos.Tranches, Price: price, Shares: shares,
		Amount: amount, Fee: fee, PnL: pnl, Reason: reason,
		Minute: audit.Minute, FreeFloatTurnover: audit.FreeFloatTurnover,
		HoldingDays: idx - pos.EntryIndex,
	}
	if pos.Shares <= 0 {
		base := pos.EntryCost
		if base <= 0 {
			base = pos.Cost + cost
		}
		ret := 0.0
		if base > 0 {
			ret = pos.Realized / base * 100
		}
		fill.Closed = true
		fill.TradeReturn = ret
		fill.TradePnl = pos.Realized
		rate := ret
		fill.PnLRate = &rate
		delete(e.Positions, pos.Code)
	}
	return fill
}

// ApplyExecution applies an actual broker fill (human-confirmed) to the live
// portfolio using the same FIFO/T+1/fee arithmetic as backtests. Invalid
// fills (negative cash, T+1-locked or unavailable shares) are rejected and
// leave the portfolio unchanged.
func (e *Engine) ApplyExecution(rec ExecutionRecord) Fill {
	fill, err := e.ApplyExecutionChecked(rec)
	if err != nil {
		return Fill{}
	}
	return fill
}

func (e *Engine) ApplyExecutionChecked(rec ExecutionRecord) (Fill, error) {
	if rec.Shares <= 0 || rec.Side == "" || !validNumber(rec.Price) || rec.Price <= 0 {
		return Fill{}, ErrInvalidFill
	}
	if rec.Fee != nil && (!validNumber(*rec.Fee) || *rec.Fee < 0) {
		return Fill{}, ErrInvalidFill
	}
	pos := e.Positions[rec.Code]
	if rec.Side == "buy" {
		amount := float64(rec.Shares) * rec.Price
		fee := e.BuyFee(amount)
		if rec.Fee != nil {
			fee = *rec.Fee
		}
		if amount+fee > e.Cash+1e-6 {
			return Fill{}, ErrInsufficientCash
		}
		action := "open"
		tranche := 1
		board := rec.Board
		if pos != nil {
			action = "add"
			tranche = pos.Tranches + 1
			if pos.Board != "" {
				board = pos.Board
			}
		}
		plan := &Plan{
			Code: rec.Code, Name: rec.Name, Board: board, Action: action, Side: "buy",
			Tranche: tranche, Price: rec.Price, Shares: rec.Shares, Amount: amount, Fee: fee,
			FeeSet: true, Reason: rec.Reason,
		}
		return e.ApplyPlan(plan, rec.Date, rec.Index), nil
	}
	if rec.Side != "sell" {
		return Fill{}, ErrInvalidFill
	}
	if pos == nil {
		return Fill{}, ErrInsufficientShares
	}
	if rec.Shares > pos.Shares {
		return Fill{}, ErrInsufficientShares
	}
	if avail := pos.AvailableShares(rec.Date); rec.Shares > avail {
		if avail == 0 {
			return Fill{}, ErrT1Locked
		}
		return Fill{}, ErrT1Locked
	}
	action := "reduce"
	if rec.Shares >= pos.Shares {
		action = "clear"
	}
	if rec.Fee != nil {
		// Apply the actual fee without rewriting applySell's standard path:
		// adjust cash/proceeds by the fee delta after the standard sell.
		stdFee := e.SellFee(float64(rec.Shares) * rec.Price)
		fill := e.applySell(pos, action, rec.Price, rec.Shares, rec.Date, rec.Index, rec.Reason, OrderAudit{})
		if fill.Shares > 0 && rec.Fee != nil {
			delta := *rec.Fee - stdFee
			e.Cash -= delta
			fill.Fee = *rec.Fee
			fill.PnL -= delta
			if pos2 := e.Positions[rec.Code]; pos2 != nil {
				pos2.Realized -= delta
			} else {
				pos.Realized -= delta
				fill.TradePnl -= delta
				if fill.PnLRate != nil && pos.EntryCost > 0 {
					r := pos.Realized / pos.EntryCost * 100
					fill.PnLRate = &r
					fill.TradeReturn = r
				}
			}
		}
		return fill, nil
	}
	fill := e.applySell(pos, action, rec.Price, rec.Shares, rec.Date, rec.Index, rec.Reason, OrderAudit{})
	return fill, nil
}

// ApplyBuyCandidate opens a new position from an entry candidate with the
// already sized shares/amount/fee.
func (e *Engine) ApplyBuyCandidate(c Candidate, shares int64, date string, idx int) Fill {
	plan := &Plan{
		Code: c.Bar.Code, Name: c.Bar.Name, Board: c.Bar.Board, Action: "open", Side: "buy",
		Tranche: 1, Price: c.Limit, Shares: shares,
		Amount: float64(shares) * c.Limit,
		Reason: "rule:" + c.RuleID + "@" + c.Mode,
		RuleID: c.RuleID, Mode: c.Mode, Audit: c.Audit, MinuteIndex: c.MinuteIndex,
		BasePrice: c.BasePrice, PlannedShares: shares, ATR: c.Bar.ATR,
	}
	plan.Fee = e.BuyFee(plan.Amount)
	plan.FeeSet = true
	return e.ApplyPlan(plan, date, idx)
}

// EquityAtOpen mirrors the backtest equity calculation at the open.
func (e *Engine) EquityAtOpen(bars map[string]model.SelectionBar, idx int) float64 {
	equity := e.Cash
	for _, pos := range e.Positions {
		mark := pos.LastPrice
		if bar, ok := bars[pos.Code]; ok {
			mark = bar.Open
			if pos.EntryIndex == idx {
				mark = pos.LastPrice
			}
		}
		equity += float64(pos.Shares) * mark
	}
	return equity
}

func sortStrings(xs []string) {
	for i := 1; i < len(xs); i++ {
		for j := i; j > 0 && xs[j] < xs[j-1]; j-- {
			xs[j], xs[j-1] = xs[j-1], xs[j]
		}
	}
}
