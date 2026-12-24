package service

import (
	"context"
	"hash/fnv"
	"math"
	"math/rand"
	"sort"
	"time"

	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/repository"
	"github.com/whaeon/record/internal/trade"
)

const amountEpsilon = trade.AmountEpsilon

type btLot = trade.Lot
type btPosition = trade.Position
type btCandidate = trade.Candidate
type orderAudit = trade.OrderAudit
type tradeContext = trade.Context
type minuteFillResult = trade.MinuteFillResult

type btTrade struct {
	Return      float64
	HoldingDays int
	Pnl         float64
}

type sealCheck struct {
	Date  string
	Code  string
	Stage int
}

type backtestEngine struct {
	*trade.Engine
	runID int64
	ir    model.StrategyIR
	plan  *backtestPlan

	orders []model.BacktestOrder
	daily  []model.BacktestDaily
	trades []btTrade

	skipped map[string]int
	signals int
	buys    int
	adds    int
	sells   int
	done    int

	seal1, seal1Total int
	seal2, seal2Total int
	sealChecks        []sealCheck

	dateIndex    map[string]int
	lastInput    *SelectionInput
	lastDate     string
	peak         float64
	degradedDays int
	signalStarts map[string]string

	replayMissingDay          bool
	minuteMissingSkippedDays  map[string]bool
	minuteMissingFallbackDays map[string]bool

	unfilledShares int64
	unfilledOrders int
	slippageCost   float64
	feeTotal       float64

	riskDailyBuyAmount    float64
	riskDailyBuyCount     int
	riskDailyRealized     float64
	riskConsecutiveLosses int
	riskExitReasons       map[string]int
}

func newBacktestEngine(runID int64, ir model.StrategyIR, cfg model.BacktestConfig, plan *backtestPlan) *backtestEngine {
	idx := make(map[string]int, len(plan.dates))
	for i, d := range plan.dates {
		idx[d] = i
	}
	core := trade.NewEngine(cfg)
	level := cfg.Execution.Level
	if level == "" {
		level = "daily"
	}
	fallback := cfg.Data.MinuteFallback
	if fallback == "" {
		fallback = model.MinuteFallbackForbid
	}
	core.RequireMinutes = cfg.Execution.SignalMode == model.SignalModeMinuteReplay ||
		(level != "daily" && fallback != model.MinuteFallbackAllow)
	core.ApplyFillModel = true
	core.FillSeed = runID
	return &backtestEngine{
		Engine: core, runID: runID, ir: ir, plan: plan,
		skipped: map[string]int{}, dateIndex: idx, peak: cfg.Size.InitialCapital,
		minuteMissingSkippedDays: map[string]bool{}, minuteMissingFallbackDays: map[string]bool{},
		riskExitReasons: map[string]int{},
	}
}

// ---- compatibility adapters used by the backtest loop and tests ----

func (e *backtestEngine) bump(day map[string]int, key string) {
	if key == "" {
		return
	}
	day[key]++
	e.skipped[key]++
}

func (e *backtestEngine) sortedPositions() []string { return e.Engine.SortedPositions() }

func (e *backtestEngine) setPreviousDayInput(input *SelectionInput, date string) {
	if input == nil {
		e.Engine.SetPreviousDayInput(nil, date)
		return
	}
	e.Engine.SetPreviousDayInput(input.Bars, date)
}

func (e *backtestEngine) previousDayStatus(code string) (string, bool) {
	return e.Engine.PreviousDayStatus(code)
}

func (e *backtestEngine) ensureCore() *trade.Engine {
	if e.Engine == nil {
		e.Engine = trade.NewEngine(model.BacktestConfig{})
	}
	return e.Engine
}

func (e *backtestEngine) entryTradeContext(bar model.SelectionBar, price, up, down float64) tradeContext {
	return e.ensureCore().EntryTradeContext(bar, price, up, down)
}

func (e *backtestEngine) contextFor(pos *btPosition, bar model.SelectionBar, price float64, holding int) tradeContext {
	return e.ensureCore().ContextFor(pos, bar, price, holding)
}

func (e *backtestEngine) matchRule(pos *btPosition, bar model.SelectionBar, holding int, rule model.TradeActionRule, up, down float64) (float64, bool) {
	return e.Engine.MatchRule(pos, bar, holding, rule, up, down)
}

func (e *backtestEngine) solveEntry(bar model.SelectionBar, rule model.TradeActionRule, up, down float64) (float64, bool, string) {
	return e.Engine.SolveEntry(bar, rule, up, down)
}

func (e *backtestEngine) minuteFill(pos *btPosition, bar model.SelectionBar, holding int, rule model.TradeActionRule, up, down float64, entry bool) minuteFillResult {
	return e.Engine.MinuteFill(pos, bar, holding, rule, up, down, entry)
}

func (e *backtestEngine) buyShares(equity, price float64, size *model.TradeSize, posValue float64) (int64, float64, float64, string) {
	return e.Engine.BuyShares(equity, price, size, posValue)
}

func (e *backtestEngine) buyFee(amount float64) float64  { return e.Engine.BuyFee(amount) }
func (e *backtestEngine) sellFee(amount float64) float64 { return e.Engine.SellFee(amount) }
func (e *backtestEngine) buyFill(price, up, high float64) float64 {
	return e.Engine.BuyFill(price, up, high)
}
func (e *backtestEngine) sellFill(price, down, low float64) float64 {
	return e.Engine.SellFill(price, down, low)
}
func (e *backtestEngine) boardBuyBlocked() bool { return e.Engine.BoardBuyBlocked() }

func (e *backtestEngine) recordBoardFill(bar model.SelectionBar, date string, price float64, mode string, fillMinute int) {
	e.Engine.RecordBoardFill(bar, date, price, mode, fillMinute)
}

func (e *backtestEngine) equityAtOpen(input *SelectionInput, idx int) float64 {
	return e.Engine.EquityAtOpen(input.Bars, idx)
}

// recordFill converts one shared-engine fill into the backtest order stream.
func (e *backtestEngine) recordFill(fill trade.Fill, date string, idx int) {
	if fill.Shares <= 0 {
		return
	}
	orderSide := fill.Action
	if orderSide == "open" {
		orderSide = "buy"
	}
	order := model.BacktestOrder{
		RunID: e.runID, Date: date, Code: fill.Code, Name: fill.Name,
		Side: orderSide, Tranche: fill.Tranche, Price: fill.Price,
		Shares: fill.Shares, Amount: fill.Amount, Fee: fill.Fee, PnL: fill.PnL,
		PnLRate: fill.PnLRate, Minute: fill.Minute,
		FreeFloatTurnover: fill.FreeFloatTurnover,
		PlannedShares:     fill.PlannedShares,
		UnfilledShares:    fill.UnfilledShares,
		UnfilledReason:    fill.UnfilledReason,
		SlippageCost:      fill.SlippageCost,
		Reason:            fill.Reason,
		CreatedAt:         time.Now().UTC().Format(time.RFC3339),
	}
	e.orders = append(e.orders, order)
	e.feeTotal += fill.Fee
	e.slippageCost += fill.SlippageCost
	if fill.Side == "sell" {
		e.riskDailyRealized += fill.PnL
		if fill.PnL < 0 {
			e.riskConsecutiveLosses++
		} else {
			e.riskConsecutiveLosses = 0
		}
	}
	if fill.Side == "sell" && fill.Closed {
		e.trades = append(e.trades, btTrade{
			Return: fill.TradeReturn, Pnl: fill.TradePnl, HoldingDays: fill.HoldingDays,
		})
	}
}

func (e *backtestEngine) slicePrice(plan *trade.Plan, side string, base, up, down, high, low float64, shares int64, volume float64) float64 {
	if side == "buy" {
		return e.Engine.BuyFillForShares(base, up, high, shares, volume)
	}
	return e.Engine.SellFillForShares(base, down, low, shares, volume)
}

// buildOrderSlices applies capacity caps and, in retry mode with minute data,
// allocates the capped remainder to later-minute liquidity slices.
func (e *backtestEngine) buildOrderSlices(plan *trade.Plan, bar model.SelectionBar, up, down float64) ([]trade.PlanSlice, int64, string) {
	planned := plan.PlannedShares
	if planned <= 0 {
		planned = plan.Shares
	}
	base := plan.BasePrice
	if base <= 0 {
		base = plan.Price
	}
	high := plan.FillHigh
	if high <= 0 {
		high = bar.High
	}
	low := plan.FillLow
	if low <= 0 {
		low = bar.Low
	}
	volume := plan.Volume
	if volume <= 0 {
		volume = bar.Volume
	}
	capacity := e.Engine.PlanOrderCapacity(planned, plan.Price, volume)
	slices := make([]trade.PlanSlice, 0, 4)
	if capacity.FirstShares > 0 {
		price := e.slicePrice(plan, plan.Side, base, up, down, high, low, capacity.FirstShares, volume)
		slices = append(slices, trade.PlanSlice{
			Shares: capacity.FirstShares, Price: price, Audit: plan.Audit, MinuteIndex: plan.MinuteIndex,
		})
	}
	retryRemaining := capacity.RetryRemaining
	if retryRemaining > 0 && plan.MinuteIndex >= 0 && plan.Side != "" {
		for _, rs := range e.Engine.RetryLiquidity(bar, plan.Side, base, up, down, plan.MinuteIndex, retryRemaining) {
			price := e.slicePrice(plan, plan.Side, base, up, down, rs.High, rs.Low, rs.Shares, rs.Volume)
			slices = append(slices, trade.PlanSlice{
				Shares: rs.Shares, Price: price, Audit: trade.OrderAudit{Minute: rs.Minute}, MinuteIndex: rs.MinuteIndex,
			})
			retryRemaining -= rs.Shares
			if retryRemaining <= 0 {
				break
			}
		}
	}
	unfilled := capacity.Unfilled
	reason := capacity.Reason
	if retryRemaining > 0 {
		unfilled += retryRemaining
		if reason == "" {
			reason = "liquidity_cap"
		}
	}
	return slices, unfilled, reason
}

// applyOrderSlices applies capacity/impact to one logical plan, records every
// partial fill and returns the fills plus final unfilled shares/reason.
func (e *backtestEngine) applyOrderSlices(plan *trade.Plan, bar model.SelectionBar, date string, idx int, up, down float64) ([]trade.Fill, int64, string) {
	if plan == nil {
		return nil, 0, ""
	}
	planned := plan.PlannedShares
	if planned <= 0 {
		planned = plan.Shares
	}
	slices, unfilled, reason := e.buildOrderSlices(plan, bar, up, down)
	var fills []trade.Fill
	if len(slices) > 0 {
		fills = e.Engine.ApplyPlanSlices(plan, date, idx, slices)
	}
	var total int64
	for _, f := range fills {
		total += f.Shares
	}
	extra := planned - total - unfilled
	if extra < 0 {
		extra = 0
	}
	if extra > 0 && reason == "" {
		reason = "no_cash"
	}
	finalUnfilled := unfilled + extra
	if finalUnfilled > 0 {
		e.unfilledShares += finalUnfilled
		e.unfilledOrders++
	}
	if len(fills) > 0 {
		if plan.Side == "buy" {
			var buyAmt, buyFee float64
			for _, f := range fills {
				buyAmt += f.Amount
				buyFee += f.Fee
			}
			e.riskDailyBuyAmount += buyAmt + buyFee
			e.riskDailyBuyCount++
		}
		fills[0].PlannedShares = planned
		fills[0].UnfilledShares = finalUnfilled
		fills[0].UnfilledReason = reason
		for _, f := range fills {
			e.recordFill(f, date, idx)
		}
	}
	return fills, finalUnfilled, reason
}

func orderHHMM(audit trade.OrderAudit) string {
	if audit.Minute != "" {
		return audit.Minute
	}
	return "09:30"
}

// applyAccountBuyRisk runs the shared LiveRiskConfig buy/add constraints. It
// updates the plan's shares when partially capped and returns a skip reason
// when the order is rejected.
func (e *backtestEngine) applyAccountBuyRisk(
	plan *trade.Plan,
	equity float64,
	currentPrice float64,
	hhmm string,
	posValue float64,
) (int64, string) {
	if plan == nil || plan.Side != "buy" {
		return 0, ""
	}
	if e.Config.RiskConfig == (model.LiveRiskConfig{}) {
		return plan.Shares, ""
	}
	exposure := equity - e.Cash
	if exposure < 0 {
		exposure = 0
	}
	decision := e.Engine.ApplyBuyRisk(trade.BuyRiskInput{
		Risk: e.Config.RiskConfig,
		State: trade.AccountRiskState{
			CashAvail:         e.Cash,
			Equity:            equity,
			Exposure:          exposure,
			Positions:         len(e.Positions),
			DailyBuyAmount:    e.riskDailyBuyAmount,
			DailyBuyCount:     e.riskDailyBuyCount,
			DailyRealized:     e.riskDailyRealized,
			ConsecutiveLosses: e.riskConsecutiveLosses,
		},
		Action:       plan.Action,
		Price:        plan.Price,
		Shares:       plan.Shares,
		PosValue:     posValue,
		CurrentPrice: currentPrice,
		HHMM:         hhmm,
		CheckTiming:  true,
	})
	if decision.Skip != "" {
		return 0, decision.Skip
	}
	if decision.Shares <= 0 {
		return 0, "capacity"
	}
	plan.Shares = decision.Shares
	plan.PlannedShares = decision.Shares
	plan.Amount = decision.Amount
	plan.Fee = decision.Fee
	plan.FeeSet = true
	return decision.Shares, ""
}

func (e *backtestEngine) applyRiskExit(
	pos *btPosition,
	bar model.SelectionBar,
	date string,
	idx int,
	up, down float64,
	price float64,
	shares int64,
	reason string,
	skips map[string]int,
) bool {
	if pos == nil || shares <= 0 || price <= 0 {
		return false
	}
	plan := &trade.Plan{
		Code: pos.Code, Name: pos.Name, Board: pos.Board, Action: "clear", Side: "sell",
		Tranche: pos.Tranches, Price: price, Shares: shares, Reason: reason,
		Audit: trade.DailyOrderAudit(bar), BasePrice: price,
		FillHigh: bar.High, FillLow: bar.Low, Volume: bar.Volume,
		PlannedShares: shares, ATR: bar.ATR,
	}
	fills, _, skip := e.applyOrderSlices(plan, bar, date, idx, up, down)
	if len(fills) == 0 {
		if skip != "" {
			e.bump(skips, skip)
		}
		return false
	}
	e.riskExitReasons[reason]++
	return true
}

// runGroup evaluates one action group through the shared trade engine and
// applies the resulting plan. It preserves the first-matching-rule semantics.
func (e *backtestEngine) runGroup(
	pos *btPosition,
	bar model.SelectionBar,
	date string,
	idx, holding int,
	up, down float64,
	action string,
	skips map[string]int,
) bool {
	equity := 0.0
	if action == "add" && e.lastInput != nil {
		equity = e.equityAtOpen(e.lastInput, idx)
	}
	plan, handled := e.Engine.PlanPositionAction(pos, bar, date, idx, holding, up, down, equity, action, skips, e.bump)
	if plan != nil {
		if plan.Side == "buy" && plan.Action == "add" {
			if sized, skip := e.Engine.CapBuySharesByRisk(plan.Shares, pos.Shares, equity, plan.Price, bar); skip != "" {
				e.bump(skips, skip)
				return handled
			} else if sized <= 0 {
				e.bump(skips, "risk_per_trade_cap")
				return handled
			} else if sized != plan.Shares {
				plan.Shares = sized
				plan.PlannedShares = sized
				plan.Amount = float64(sized) * plan.Price
				plan.Fee = e.Engine.BuyFee(plan.Amount)
				plan.FeeSet = true
			}
			posValue := float64(pos.Shares) * plan.Price
			if _, skip := e.applyAccountBuyRisk(plan, equity, bar.Close, orderHHMM(plan.Audit), posValue); skip != "" {
				e.bump(skips, skip)
				return handled
			}
		}
		fills, _, reason := e.applyOrderSlices(plan, bar, date, idx, up, down)
		if len(fills) == 0 {
			if reason != "" {
				e.bump(skips, reason)
			}
			return handled
		}
		if plan.Side == "buy" && plan.Action == "add" {
			e.adds++
			e.recordBoardFill(bar, date, fills[0].Price, plan.Mode, plan.MinuteIndex)
			if next := e.nextDate(idx); next != "" {
				e.seal2Total++
				e.sealChecks = append(e.sealChecks, sealCheck{Date: next, Code: pos.Code, Stage: 2})
			}
		} else if plan.Side == "sell" {
			e.sells++
		}
	}
	return handled
}

// sellShares is kept as a thin adapter for existing unit tests that sell an
// exact share count directly.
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
	plan := &trade.Plan{
		Code: pos.Code, Name: pos.Name, Board: pos.Board, Action: side, Side: "sell",
		Tranche: pos.Tranches, Price: price, Shares: shares, Reason: reason, Audit: audit,
	}
	idx := e.dateIndex[date]
	fill := e.Engine.ApplyPlan(plan, date, idx)
	if fill.Shares > 0 {
		e.sells++
	}
	e.recordFill(fill, date, idx)
}

func (e *backtestEngine) processDay(date string, idx int, input *SelectionInput, eligible bool, pool map[string]bool) {
	e.lastInput = input
	e.lastDate = date
	e.Engine.SetDay(date)
	e.Engine.EntryNotBefore = e.signalStarts
	e.riskDailyBuyAmount = 0
	e.riskDailyBuyCount = 0
	e.riskDailyRealized = 0
	daySignals, dayBuys, dayAdds, daySells := 0, 0, 0, 0
	daySkips := map[string]int{}
	if input == nil {
		e.appendDaily(date, e.Cash, 0, 0, 0, 0, 0, 0, map[string]int{"no_data": 1})
		return
	}
	drawdownStop := false
	if cfg := e.Config.PositionRisk; cfg.DrawdownStopPct > 0 && e.peak > 0 {
		openEquity := e.Cash
		for code, p := range e.Positions {
			price := p.LastPrice
			if bar, ok := input.Bars[code]; ok && bar.Open > 0 {
				price = bar.Open
			}
			openEquity += float64(p.Shares) * price
		}
		if openEquity > 0 && openEquity < e.peak &&
			(e.peak-openEquity)/e.peak >= cfg.DrawdownStopPct {
			drawdownStop = true
		}
	}

	exitedToday := map[string]bool{}
	for _, code := range e.sortedPositions() {
		pos := e.Positions[code]
		if pos == nil {
			continue
		}
		bar, ok := input.Bars[code]
		if !ok {
			continue
		}
		up, down, lok := trade.LimitPrices(bar.PreClose, trade.LimitRatioOn(bar.Board, bar.IsST, date))
		if !lok {
			continue
		}
		holding := idx - pos.EntryIndex
		if drawdownStop {
			avail := pos.AvailableShares(date)
			if avail > 0 {
				if price, ok := trade.SellFillAtOpen(bar, down); ok {
					if e.applyRiskExit(pos, bar, date, idx, up, down, price, avail, "drawdown_stop", daySkips) {
						e.sells++
						daySells++
						if _, stillHeld := e.Positions[code]; !stillHeld {
							exitedToday[code] = true
						}
					}
					continue
				}
			}
		}
		if exit := e.Engine.RiskExit(pos, bar, date, holding, up, down); exit != nil {
			if e.applyRiskExit(pos, bar, date, idx, up, down, exit.Price, exit.Shares, exit.Reason, daySkips) {
				e.sells++
				daySells++
				if _, stillHeld := e.Positions[code]; !stillHeld {
					exitedToday[code] = true
				}
			}
			continue
		}
		if holding > e.Config.Size.MaxHoldingDays {
			if avail := pos.AvailableShares(date); avail > 0 {
				if price, ok := trade.SellFillAtClose(bar, down); ok {
					plan := &trade.Plan{Code: pos.Code, Name: pos.Name, Board: pos.Board, Action: "clear", Side: "sell",
						Tranche: pos.Tranches, Price: price, Shares: avail, Reason: "max_holding",
						Audit: trade.DailyOrderAudit(bar), BasePrice: price, FillHigh: bar.High, FillLow: bar.Low,
						Volume: bar.Volume, PlannedShares: avail}
					fills, _, reason := e.applyOrderSlices(plan, bar, date, idx, up, down)
					if len(fills) > 0 {
						e.sells++
						daySells++
						if _, stillHeld := e.Positions[code]; !stillHeld {
							exitedToday[code] = true
						}
					} else if reason != "" {
						e.bump(daySkips, reason)
					}
					continue
				}
			}
			e.bump(daySkips, "limit_down_sell")
			continue
		}
		if e.runGroup(pos, bar, date, idx, holding, up, down, "clear", daySkips) {
			daySells++
			if _, stillHeld := e.Positions[code]; !stillHeld {
				exitedToday[code] = true
			}
			continue
		}
		if e.runGroup(pos, bar, date, idx, holding, up, down, "reduce", daySkips) {
			daySells++
			if _, stillHeld := e.Positions[code]; !stillHeld {
				exitedToday[code] = true
				continue
			}
		}
		if e.runGroup(pos, bar, date, idx, holding, up, down, "add", daySkips) {
			dayAdds++
		}
	}

	if eligible {
		if drawdownStop {
			e.bump(daySkips, "drawdown_stop")
		} else {
			cands := e.Engine.EntryCandidates(input.Bars, date, daySkips, pool, e.bump)
			e.signals += len(cands)
			daySignals = len(cands)
			e.shuffleCandidates(cands, date)
			for _, c := range cands {
				if _, held := e.Positions[c.Bar.Code]; held {
					e.bump(daySkips, "already_held")
					continue
				}
				if exitedToday[c.Bar.Code] {
					e.bump(daySkips, "sold_today")
					continue
				}
				if len(e.Positions) >= e.Config.Size.MaxPositions {
					e.bump(daySkips, "max_positions")
					continue
				}
				if e.boardBuyBlocked() {
					e.bump(daySkips, "day_broken_board")
					continue
				}
				equity := e.equityAtOpen(input, idx)
				shares, amount, fee, skip := e.buyShares(equity, c.Limit, c.Size, 0)
				if shares <= 0 {
					e.bump(daySkips, skip)
					continue
				}
				if sized, riskSkip := e.Engine.CapBuySharesByRisk(shares, 0, equity, c.Limit, c.Bar); riskSkip != "" {
					e.bump(daySkips, riskSkip)
					continue
				} else if sized <= 0 {
					e.bump(daySkips, "risk_per_trade_cap")
					continue
				} else if sized != shares {
					shares = sized
					amount = float64(shares) * c.Limit
					fee = e.Engine.BuyFee(amount)
				}
				up, down, _ := trade.LimitPrices(c.Bar.PreClose, trade.LimitRatioOn(c.Bar.Board, c.Bar.IsST, date))
				plan := &trade.Plan{
					Code: c.Bar.Code, Name: c.Bar.Name, Board: c.Bar.Board, Action: "open", Side: "buy",
					Tranche: 1, Price: c.Limit, Shares: shares, Amount: amount, Fee: fee,
					RuleID: c.RuleID, Mode: c.Mode, Reason: "rule:" + c.RuleID + "@" + c.Mode,
					Audit: c.Audit, MinuteIndex: c.MinuteIndex,
					BasePrice: c.BasePrice, FillHigh: c.FillHigh, FillLow: c.FillLow, Volume: c.Volume,
					PlannedShares: shares, ATR: c.Bar.ATR,
				}
				if _, skip := e.applyAccountBuyRisk(plan, equity, c.Bar.Close, orderHHMM(c.Audit), 0); skip != "" {
					e.bump(daySkips, skip)
					continue
				}
				fills, _, reason := e.applyOrderSlices(plan, c.Bar, date, idx, up, down)
				if len(fills) == 0 {
					if reason != "" {
						e.bump(daySkips, reason)
					}
					continue
				}
				e.buys++
				dayBuys++
				e.recordBoardFill(c.Bar, date, fills[0].Price, c.Mode, c.MinuteIndex)
				if next := e.nextDate(idx); next != "" {
					e.seal1Total++
					e.sealChecks = append(e.sealChecks, sealCheck{Date: next, Code: c.Bar.Code, Stage: 1})
				}
			}
		}
	}

	for _, pos := range e.Positions {
		if bar, ok := input.Bars[pos.Code]; ok {
			pos.LastPrice = bar.Close
			e.Engine.UpdatePositionPeak(pos, bar.High)
			up, _, lok := trade.LimitPrices(bar.PreClose, trade.LimitRatioOn(bar.Board, bar.IsST, date))
			pos.PrevSealed = lok && trade.SealedAtLimit(bar, up)
		}
	}
	for _, chk := range append([]sealCheck(nil), e.sealChecks...) {
		if chk.Date != date {
			continue
		}
		bar, ok := input.Bars[chk.Code]
		up, _, lok := trade.LimitPrices(bar.PreClose, trade.LimitRatioOn(bar.Board, bar.IsST, chk.Date))
		if ok && lok && trade.SealedAtLimit(bar, up) {
			if chk.Stage == 1 {
				e.seal1++
			} else {
				e.seal2++
			}
		}
	}
	e.sealChecks = filterSealChecks(e.sealChecks, date)

	equity, market := e.markAt(input, func(pos *btPosition, bar model.SelectionBar) float64 {
		return bar.Close
	})
	if equity > e.peak {
		e.peak = equity
	}
	e.appendDaily(date, e.Cash, market, len(e.Positions), daySignals, dayBuys, dayAdds, daySells, daySkips)
	if len(e.DegradedCodes) > 0 || e.replayMissingDay {
		if e.minuteMissingSkippedDays == nil {
			e.minuteMissingSkippedDays = map[string]bool{}
		}
		if e.minuteMissingFallbackDays == nil {
			e.minuteMissingFallbackDays = map[string]bool{}
		}
		if e.RequireMinutes {
			e.minuteMissingSkippedDays[date] = true
		} else {
			e.minuteMissingFallbackDays[date] = true
		}
		e.degradedDays++
	}
	e.replayMissingDay = false
}

func (e *backtestEngine) markAt(input *SelectionInput, mark func(*btPosition, model.SelectionBar) float64) (float64, float64) {
	market := 0.0
	for _, pos := range e.Positions {
		price := pos.LastPrice
		if bar, ok := input.Bars[pos.Code]; ok {
			price = mark(pos, bar)
		}
		market += float64(pos.Shares) * price
	}
	return e.Cash + market, market
}

func (e *backtestEngine) appendDaily(date string, cash, market float64, positions, signals, buys, adds, sells int, skips map[string]int) {
	equity := cash + market
	drawdown := 0.0
	if e.peak > 0 {
		drawdown = (e.peak - equity) / e.peak
	}
	e.daily = append(e.daily, model.BacktestDaily{
		RunID: e.runID, Date: date, Equity: equity, Cash: cash, MarketValue: market,
		Positions: positions, Signals: signals, Buys: buys, Adds: adds, Sells: sells,
		Drawdown: drawdown, Skips: skips,
	})
}

func (e *backtestEngine) markMissingDay(date string) {
	market := 0.0
	for _, pos := range e.Positions {
		market += float64(pos.Shares) * pos.LastPrice
	}
	e.appendDaily(date, e.Cash, market, len(e.Positions), 0, 0, 0, 0, map[string]int{"no_data": 1})
}

func (e *backtestEngine) markDataSkipDay(date, reason string) {
	market := 0.0
	for _, pos := range e.Positions {
		market += float64(pos.Shares) * pos.LastPrice
	}
	skips := map[string]int{}
	if reason != "" {
		skips[reason] = 1
	}
	e.appendDaily(date, e.Cash, market, len(e.Positions), 0, 0, 0, 0, skips)
}

func (e *backtestEngine) forceCloseLast(plan *backtestPlan) {
	if e.lastInput == nil {
		return
	}
	idx := e.dateIndex[e.lastDate]
	for _, code := range e.sortedPositions() {
		pos := e.Positions[code]
		bar, ok := e.lastInput.Bars[code]
		if !ok {
			continue
		}
		avail := pos.AvailableShares(e.lastDate)
		if avail <= 0 {
			continue
		}
		up, down, _ := trade.LimitPrices(bar.PreClose, trade.LimitRatioOn(bar.Board, bar.IsST, e.lastDate))
		plan := &trade.Plan{
			Code: pos.Code, Name: pos.Name, Board: pos.Board, Action: "clear", Side: "sell",
			Tranche: pos.Tranches, Price: bar.Close, Shares: avail,
			Reason: "range_end", Audit: trade.DailyOrderAudit(bar),
			BasePrice: bar.Close, FillHigh: bar.High, FillLow: bar.Low, Volume: bar.Volume, PlannedShares: avail,
		}
		fills, _, _ := e.applyOrderSlices(plan, bar, e.lastDate, idx, up, down)
		if len(fills) > 0 {
			e.sells++
		}
	}
}

func (e *backtestEngine) touchLastDaily() {
	if len(e.daily) == 0 {
		return
	}
	d := &e.daily[len(e.daily)-1]
	d.Cash = e.Cash
	d.MarketValue = 0
	d.Equity = e.Cash
	d.Positions = 0
}

func (e *backtestEngine) persist(ctx context.Context, runs *repository.BacktestRepository) {
	if len(e.orders) > 0 {
		_ = runs.InsertOrders(ctx, e.orders)
	}
	if len(e.daily) > 0 {
		_ = runs.InsertDaily(ctx, e.daily)
	}
}

func (e *backtestEngine) summary(plan *backtestPlan) model.BacktestSummary {
	s := baselineSummary(e.Config.Size.InitialCapital)
	equity := e.Config.Size.InitialCapital
	if len(e.daily) > 0 {
		equity = e.daily[len(e.daily)-1].Equity
	}
	s.FinalEquity = equity
	s.TotalReturn = (equity - s.InitialCapital) / s.InitialCapital
	if len(e.daily) > 0 {
		days := len(e.daily)
		if s.InitialCapital > 0 && equity > 0 {
			s.AnnualizedReturn = math.Pow(equity/s.InitialCapital, 250/float64(days)) - 1
		}
	}
	maxDD := 0.0
	for _, d := range e.daily {
		if d.Drawdown > maxDD {
			maxDD = d.Drawdown
		}
	}
	s.MaxDrawdown = maxDD
	s.TradeCount = len(e.trades)
	wins, losses := 0, 0
	grossWin, grossLoss := 0.0, 0.0
	returns := make([]float64, 0, len(e.trades))
	holding := 0
	for _, t := range e.trades {
		returns = append(returns, t.Return)
		holding += t.HoldingDays
		if t.Return > 0 {
			wins++
			grossWin += t.Pnl
		} else if t.Return < 0 {
			losses++
			grossLoss += math.Abs(t.Pnl)
		}
	}
	s.WinCount, s.LossCount = wins, losses
	if s.TradeCount > 0 {
		s.WinRate = float64(wins) / float64(s.TradeCount) * 100
		s.AvgHoldingDays = float64(holding) / float64(s.TradeCount)
		s.AvgReturn = average(returns)
		s.MedianReturn = median(returns)
	}
	if grossLoss > 0 {
		s.ProfitFactor = grossWin / grossLoss
	}
	s.SignalCount = e.signals
	s.BuyCount = e.buys
	s.AddCount = e.adds
	s.SellCount = e.sells
	s.SealContinue1, s.SealContinue1Total = e.seal1, e.seal1Total
	s.SealContinue2, s.SealContinue2Total = e.seal2, e.seal2Total
	s.Skipped = e.skipped
	if len(e.riskExitReasons) > 0 {
		s.RiskExitReasons = make(map[string]int, len(e.riskExitReasons))
		for k, v := range e.riskExitReasons {
			s.RiskExitReasons[k] = v
		}
	}
	s.UnfilledShares = e.unfilledShares
	s.UnfilledOrders = e.unfilledOrders
	s.SlippageCost = e.slippageCost
	s.TotalFee = e.feeTotal
	if s.InitialCapital > 0 {
		s.FeeDragPct = e.feeTotal / s.InitialCapital * 100
	}
	if len(plan.eligible) == 0 && plan.warning != "" {
		s.Warnings = append(s.Warnings, plan.warning)
	}
	return s
}

func (e *backtestEngine) shuffleCandidates(cands []btCandidate, date string) {
	if len(cands) < 2 {
		return
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(date))
	seed := int64(uint64(e.runID)*0x9e3779b97f4a7c15 ^ h.Sum64())
	rng := rand.New(rand.NewSource(seed))
	rng.Shuffle(len(cands), func(i, j int) {
		cands[i], cands[j] = cands[j], cands[i]
	})
}

func (e *backtestEngine) nextDate(idx int) string {
	if idx+1 < len(e.plan.dates) {
		return e.plan.dates[idx+1]
	}
	return ""
}

func filterSealChecks(in []sealCheck, date string) []sealCheck {
	out := in[:0]
	for _, c := range in {
		if c.Date != date {
			out = append(out, c)
		}
	}
	return out
}

func average(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	sum := 0.0
	for _, x := range xs {
		sum += x
	}
	return sum / float64(len(xs))
}

func median(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	cp := append([]float64(nil), xs...)
	sort.Float64s(cp)
	mid := len(cp) / 2
	if len(cp)%2 == 1 {
		return cp[mid]
	}
	return (cp[mid-1] + cp[mid]) / 2
}

func evalTradeRule(rule model.TradeRule, c tradeContext) bool {
	return trade.EvalRule(rule, c)
}

// tradeConditionContext is retained for tests that inspect condition number
// extraction directly. The field mapping itself lives in the shared trade core.
type tradeConditionContext struct {
	c tradeContext
}

func (t tradeConditionContext) Number(field string, window, window2 int) (float64, bool) {
	return trade.FieldNumber(t.c, field, window, window2)
}

func (t tradeConditionContext) Bool(field string, window, window2, offset int) (bool, bool) {
	return trade.FieldBool(t.c, field, window, window2, offset)
}

func (t tradeConditionContext) Enum(field string, window, window2 int) (string, bool) {
	return trade.FieldEnum(t.c, field, window, window2)
}

func (t tradeConditionContext) Board() string { return t.c.Board }

func entryContext(bar model.SelectionBar, price, up, down float64) tradeContext {
	return trade.EntryContext(bar, price, up, down)
}

func computePrevDayStatus(bar model.SelectionBar, date string) string {
	return trade.ComputePrevDayStatus(bar, date)
}
