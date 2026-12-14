package service

import (
	"context"
	"encoding/json"
	"math"
	"sort"
	"time"

	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/repository"
)

const amountEpsilon = 0.005

// btLot is one purchase batch. T+1 is judged per batch: shares bought today
// cannot be sold today, older batches can.
type btLot struct {
	Date   string
	Shares int64
	Cost   float64
}

type btPosition struct {
	Code         string
	Name         string
	Board        string
	Shares       int64
	Cost         float64
	Tranches     int
	EntryDate    string
	EntryIndex   int
	LastAddIndex int
	LastPrice    float64
	PrevSealed   bool
	Lots         []btLot
}

// availableShares returns the shares that are sellable on the given date
// (bought before that date).
func (p *btPosition) availableShares(date string) int64 {
	var n int64
	for _, lot := range p.Lots {
		if lot.Date < date {
			n += lot.Shares
		}
	}
	return n
}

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

type btCandidate struct {
	Bar      model.SelectionBar
	Limit    float64
	Fillable bool
	Skip     string
}

type tradeContext struct {
	Price            float64
	LimitPrice       float64
	LimitDown        float64
	DistToUpPct      float64
	DistToDownPct    float64
	AtLimitUp        bool
	AtLimitDown      bool
	Open             float64
	PrevClose        float64
	PctChg           float64
	HoldingDays      int
	Tranche          int
	ConsecutiveCount int
	PositionReturn   float64
	Board            string
	OpenLimit        bool
	Sealed           bool
	OneWord          bool
	OneWordDown      bool
	TouchedLimit     bool
	PrevSealed       bool
	IsST             bool
	SealedKnown      bool
}

type backtestEngine struct {
	runID int64
	ir    model.StrategyIR
	cfg   model.BacktestConfig
	plan  *backtestPlan

	cash      float64
	positions map[string]*btPosition
	orders    []model.BacktestOrder
	daily     []model.BacktestDaily
	trades    []btTrade

	skipped map[string]int
	signals int
	buys    int
	adds    int
	sells   int
	done    int

	seal1, seal1Total int
	seal2, seal2Total int
	sealChecks        []sealCheck

	dateIndex map[string]int
	lastInput *SelectionInput
	lastDate  string
	peak      float64
}

func newBacktestEngine(runID int64, ir model.StrategyIR, cfg model.BacktestConfig, plan *backtestPlan) *backtestEngine {
	idx := make(map[string]int, len(plan.dates))
	for i, d := range plan.dates {
		idx[d] = i
	}
	return &backtestEngine{
		runID: runID, ir: ir, cfg: cfg, plan: plan,
		cash: cfg.Size.InitialCapital, positions: map[string]*btPosition{},
		skipped: map[string]int{}, dateIndex: idx, peak: cfg.Size.InitialCapital,
	}
}

func (e *backtestEngine) processDay(date string, idx int, input *SelectionInput, eligible bool) {
	e.lastInput = input
	e.lastDate = date
	daySignals, dayBuys, dayAdds, daySells := 0, 0, 0, 0
	daySkips := map[string]int{}
	if input == nil {
		e.appendDaily(date, e.cash, 0, 0, 0, 0, 0, 0, map[string]int{"no_data": 1})
		return
	}

	// 1. Open exits.
	for _, code := range e.sortedPositions() {
		pos := e.positions[code]
		if pos == nil {
			continue
		}
		bar, ok := input.Bars[code]
		holding := idx - pos.EntryIndex
		if !ok || holding < 1 {
			continue
		}
		if pos.availableShares(date) < pos.Shares {
			continue // T+1: shares bought today cannot be sold today
		}
		_, down, lok := limitPrices(bar.PreClose, limitRatioOn(bar.Board, bar.IsST, date))
		if !lok {
			continue
		}
		ctx := e.contextFor(pos, bar, bar.Open, holding)
		ctx.SealedKnown = false
		if e.exitMatches(ctx, "open") {
			if price, ok := sellFillAtOpen(bar, down); ok {
				e.sell(pos, date, price, "exit_open")
				daySells++
				continue
			}
			e.bump(daySkips, "limit_down_sell")
		}
	}

	// 2. Adds at the limit (only after at least one session).
	for _, code := range e.sortedPositions() {
		pos := e.positions[code]
		if pos == nil {
			continue
		}
		bar, ok := input.Bars[code]
		holding := idx - pos.EntryIndex
		if !ok || holding < e.cfg.Size.MinHoldingDays || pos.Tranches >= e.cfg.Size.MaxTranches || pos.LastAddIndex == idx {
			continue
		}
		up, _, lok := limitPrices(bar.PreClose, limitRatioOn(bar.Board, bar.IsST, date))
		if !lok {
			continue
		}
		if !fillableSeal(bar, up) {
			continue
		}
		lp := up
		ctx := e.contextFor(pos, bar, lp, holding)
		ctx.Tranche = pos.Tranches + 1
		ctx.PrevSealed = pos.PrevSealed
		if !evalTradeRule(e.cfg.Add, ctx) {
			continue
		}
		equity := e.equityAtOpen(input, idx)
		shares, amount, fee := e.buyShares(equity, lp)
		if shares <= 0 {
			e.bump(daySkips, "add_no_cash")
			continue
		}
		e.cash -= amount + fee
		pos.Shares += shares
		pos.Cost += amount + fee
		pos.Lots = append(pos.Lots, btLot{Date: date, Shares: shares, Cost: amount + fee})
		pos.Tranches++
		pos.LastAddIndex = idx
		e.adds++
		dayAdds++
		e.orders = append(e.orders, model.BacktestOrder{
			RunID: e.runID, Date: date, Code: pos.Code, Name: pos.Name,
			Side: "add", Tranche: pos.Tranches, Price: lp, Shares: shares,
			Amount: amount, Fee: fee, Reason: "add_limit",
			CreatedAt: time.Now().UTC().Format(time.RFC3339),
		})
		if next := e.nextDate(idx); next != "" {
			e.seal2Total++
			e.sealChecks = append(e.sealChecks, sealCheck{Date: next, Code: pos.Code, Stage: 2})
		}
	}

	// 3. New entries from the selected strategy, only on eligible windows.
	if eligible {
		cands := e.candidates(input)
		if len(cands) > 0 {
			e.signals += len(cands)
			daySignals = len(cands)
			sort.SliceStable(cands, func(i, j int) bool {
				if derefInt(cands[i].Bar.ConsecutiveCount) != derefInt(cands[j].Bar.ConsecutiveCount) {
					return derefInt(cands[i].Bar.ConsecutiveCount) > derefInt(cands[j].Bar.ConsecutiveCount)
				}
				if math.Abs(cands[i].Bar.OpenPct-cands[j].Bar.OpenPct) > 1e-9 {
					return cands[i].Bar.OpenPct > cands[j].Bar.OpenPct
				}
				return cands[i].Bar.Code < cands[j].Bar.Code
			})
			for _, c := range cands {
				if _, held := e.positions[c.Bar.Code]; held {
					e.bump(daySkips, "already_held")
					continue
				}
				if len(e.positions) >= e.cfg.Size.MaxPositions {
					e.bump(daySkips, "max_positions")
					continue
				}
				if !c.Fillable {
					e.bump(daySkips, c.Skip)
					continue
				}
				equity := e.equityAtOpen(input, idx)
				shares, amount, fee := e.buyShares(equity, c.Limit)
				if shares <= 0 {
					e.bump(daySkips, "no_cash")
					continue
				}
				e.cash -= amount + fee
				pos := &btPosition{
					Code: c.Bar.Code, Name: c.Bar.Name, Board: c.Bar.Board,
					Shares: shares, Cost: amount + fee, Tranches: 1,
					EntryDate: date, EntryIndex: idx, LastAddIndex: -1,
					LastPrice: c.Limit,
					Lots:      []btLot{{Date: date, Shares: shares, Cost: amount + fee}},
				}
				e.positions[pos.Code] = pos
				e.buys++
				dayBuys++
				e.orders = append(e.orders, model.BacktestOrder{
					RunID: e.runID, Date: date, Code: pos.Code, Name: pos.Name,
					Side: "buy", Tranche: 1, Price: c.Limit, Shares: shares,
					Amount: amount, Fee: fee, Reason: "entry_limit",
					CreatedAt: time.Now().UTC().Format(time.RFC3339),
				})
				if next := e.nextDate(idx); next != "" {
					e.seal1Total++
					e.sealChecks = append(e.sealChecks, sealCheck{Date: next, Code: pos.Code, Stage: 1})
				}
			}
		}
	}

	// 4. Close exits and max-holding protection.
	for _, code := range e.sortedPositions() {
		pos := e.positions[code]
		if pos == nil {
			continue
		}
		bar, ok := input.Bars[code]
		holding := idx - pos.EntryIndex
		if !ok || holding < 1 || pos.availableShares(date) < pos.Shares {
			// T+1: shares bought today cannot be sold today; keep the whole
			// position for one more session rather than partially selling it.
			continue
		}
		up, down, lok := limitPrices(bar.PreClose, limitRatioOn(bar.Board, bar.IsST, date))
		if !lok {
			continue
		}
		if holding > e.cfg.Size.MaxHoldingDays {
			if price, ok := sellFillAtClose(bar, down); ok {
				e.sell(pos, date, price, "max_holding")
				daySells++
				continue
			}
			e.bump(daySkips, "limit_down_sell")
			continue
		}
		ctx := e.contextFor(pos, bar, bar.Close, holding)
		ctx.Sealed = sealedAtLimit(bar, up)
		ctx.SealedKnown = true
		if e.exitMatches(ctx, "close") {
			if price, ok := sellFillAtClose(bar, down); ok {
				e.sell(pos, date, price, "exit_close")
				daySells++
				continue
			}
			e.bump(daySkips, "limit_down_sell")
		}
	}

	// 5. Marks, seal continuation checks and daily row.
	for _, pos := range e.positions {
		if bar, ok := input.Bars[pos.Code]; ok {
			pos.LastPrice = bar.Close
			up, _, lok := limitPrices(bar.PreClose, limitRatioOn(bar.Board, bar.IsST, date))
			pos.PrevSealed = lok && sealedAtLimit(bar, up)
		}
	}
	for _, chk := range append([]sealCheck(nil), e.sealChecks...) {
		if chk.Date != date {
			continue
		}
		bar, ok := input.Bars[chk.Code]
		up, _, lok := limitPrices(bar.PreClose, limitRatioOn(bar.Board, bar.IsST, chk.Date))
		if ok && lok && sealedAtLimit(bar, up) {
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
	drawdown := 0.0
	if e.peak > 0 {
		drawdown = (e.peak - equity) / e.peak
	}
	e.appendDaily(date, e.cash, market, len(e.positions), daySignals, dayBuys, dayAdds, daySells, daySkips)
	_ = equity
	_ = drawdown
}

func (e *backtestEngine) candidates(input *SelectionInput) []btCandidate {
	out := make([]btCandidate, 0, 32)
	date := e.lastDate
	for _, bar := range input.Bars {
		up, down, ok := limitPrices(bar.PreClose, limitRatioOn(bar.Board, bar.IsST, date))
		if !ok {
			continue
		}
		touched := bar.High >= up-amountEpsilon
		if !touched {
			continue
		}
		tb := bar
		tb.Close = up
		tb.High = up
		if tb.Open < up {
			tb.Low = math.Min(tb.Open, up)
		}
		if bar.PreClose > 0 {
			tb.PctChg = (up - bar.PreClose) / bar.PreClose * 100
		}
		if bar.FreeFloatMktcap != nil && bar.Close > 0 {
			v := *bar.FreeFloatMktcap * up / bar.Close
			tb.FreeFloatMktcap = &v
		}
		tb.IsLimitUp = true
		okIR, _ := EvaluateIR(e.ir, tb)
		if !okIR {
			continue
		}
		fill := fillableSeal(bar, up)
		ctx := tradeContext{
			Price: up, LimitPrice: up, LimitDown: down,
			Open: bar.Open, PrevClose: bar.PreClose,
			PctChg: tb.PctChg, Tranche: 1, ConsecutiveCount: derefInt(bar.ConsecutiveCount),
			Board: bar.Board, OpenLimit: openAtLimit(bar, up),
			OneWord: oneWordUp(bar, up), OneWordDown: oneWordDown(bar, down),
			TouchedLimit: true, AtLimitUp: true, IsST: bar.IsST,
		}
		if !evalTradeRule(e.cfg.Entry, ctx) {
			continue
		}
		skip := ""
		if !fill {
			if ctx.OpenLimit {
				skip = "open_limit"
			} else {
				skip = "no_fill"
			}
		}
		out = append(out, btCandidate{Bar: tb, Limit: up, Fillable: fill, Skip: skip})
	}
	return out
}

func (e *backtestEngine) contextFor(pos *btPosition, bar model.SelectionBar, price float64, holding int) tradeContext {
	avg := 0.0
	if pos.Shares > 0 {
		avg = pos.Cost / float64(pos.Shares)
	}
	ret := 0.0
	if avg > 0 {
		ret = (price - avg) / avg * 100
	}
	pct := 0.0
	if bar.PreClose > 0 {
		pct = (price - bar.PreClose) / bar.PreClose * 100
	}
	up, down, ok := limitPrices(bar.PreClose, limitRatioOn(bar.Board, bar.IsST, e.lastDate))
	distUp, distDown := 0.0, 0.0
	if ok && bar.PreClose > 0 {
		distUp = (up - price) / bar.PreClose * 100
		distDown = (price - down) / bar.PreClose * 100
	}
	return tradeContext{
		Price: price, LimitPrice: up, LimitDown: down,
		DistToUpPct: distUp, DistToDownPct: distDown,
		AtLimitUp:   ok && price >= up-amountEpsilon,
		AtLimitDown: ok && price <= down+amountEpsilon,
		Open:        bar.Open, PrevClose: bar.PreClose,
		PctChg: pct, HoldingDays: holding, Tranche: pos.Tranches,
		ConsecutiveCount: derefInt(bar.ConsecutiveCount), PositionReturn: ret,
		Board: bar.Board, OpenLimit: ok && openAtLimit(bar, up),
		OneWord: ok && oneWordUp(bar, up), OneWordDown: ok && oneWordDown(bar, down),
		TouchedLimit: ok && bar.High >= up-amountEpsilon,
		PrevSealed:   pos.PrevSealed, IsST: bar.IsST,
	}
}

func (e *backtestEngine) exitMatches(ctx tradeContext, at string) bool {
	for _, rule := range e.cfg.Exit {
		if rule.At != at {
			continue
		}
		if evalTradeRule(rule, ctx) {
			return true
		}
	}
	return false
}

func (e *backtestEngine) buyShares(equity, price float64) (int64, float64, float64) {
	if equity <= 0 || price <= 0 {
		return 0, 0, 0
	}
	lot := int64(e.cfg.Size.Lot)
	if lot < 1 {
		lot = 100
	}
	target := equity * e.cfg.Size.EquityPct
	if target > e.cash {
		target = e.cash
	}
	shares := int64(math.Floor(target/price/float64(lot))) * lot
	for shares > 0 {
		amount := float64(shares) * price
		fee := e.buyFee(amount)
		if amount+fee <= e.cash+1e-9 {
			return shares, amount, fee
		}
		shares -= lot
	}
	return 0, 0, 0
}

func (e *backtestEngine) buyFee(amount float64) float64 {
	commission := amount * e.cfg.Fees.CommissionRate
	if commission < e.cfg.Fees.MinCommission {
		commission = e.cfg.Fees.MinCommission
	}
	return commission + amount*e.cfg.Fees.TransferRate
}

func (e *backtestEngine) sellFee(amount float64) float64 {
	commission := amount * e.cfg.Fees.CommissionRate
	if commission < e.cfg.Fees.MinCommission {
		commission = e.cfg.Fees.MinCommission
	}
	return commission + amount*e.cfg.Fees.TransferRate + amount*e.cfg.Fees.StampRate
}

func (e *backtestEngine) sell(pos *btPosition, date string, price float64, reason string) {
	if pos == nil || pos.Shares <= 0 || price <= 0 {
		return
	}
	amount := float64(pos.Shares) * price
	fee := e.sellFee(amount)
	proceeds := amount - fee
	pnl := proceeds - pos.Cost
	e.cash += proceeds
	e.sells++
	e.trades = append(e.trades, btTrade{
		Return: pnl / pos.Cost * 100, Pnl: pnl,
		HoldingDays: e.dateIndex[date] - pos.EntryIndex,
	})
	e.orders = append(e.orders, model.BacktestOrder{
		RunID: e.runID, Date: date, Code: pos.Code, Name: pos.Name,
		Side: "sell", Tranche: pos.Tranches, Price: price, Shares: pos.Shares,
		Amount: amount, Fee: fee, PnL: pnl, Reason: reason,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	})
	delete(e.positions, pos.Code)
}

func (e *backtestEngine) equityAtOpen(input *SelectionInput, idx int) float64 {
	equity := e.cash
	for _, pos := range e.positions {
		mark := pos.LastPrice
		if bar, ok := input.Bars[pos.Code]; ok {
			mark = bar.Open
			if pos.EntryIndex == idx {
				mark = pos.LastPrice
			}
		}
		equity += float64(pos.Shares) * mark
	}
	return equity
}

func (e *backtestEngine) markAt(input *SelectionInput, mark func(*btPosition, model.SelectionBar) float64) (float64, float64) {
	market := 0.0
	for _, pos := range e.positions {
		price := pos.LastPrice
		if bar, ok := input.Bars[pos.Code]; ok {
			price = mark(pos, bar)
		}
		market += float64(pos.Shares) * price
	}
	return e.cash + market, market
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
	for _, pos := range e.positions {
		market += float64(pos.Shares) * pos.LastPrice
	}
	e.appendDaily(date, e.cash, market, len(e.positions), 0, 0, 0, 0, map[string]int{"no_data": 1})
}

func (e *backtestEngine) forceCloseLast(plan *backtestPlan) {
	if e.lastInput == nil {
		return
	}
	for _, code := range e.sortedPositions() {
		pos := e.positions[code]
		bar, ok := e.lastInput.Bars[code]
		if !ok {
			continue
		}
		e.sell(pos, e.lastDate, bar.Close, "range_end")
	}
}

func (e *backtestEngine) touchLastDaily() {
	if len(e.daily) == 0 {
		return
	}
	d := &e.daily[len(e.daily)-1]
	d.Cash = e.cash
	d.MarketValue = 0
	d.Equity = e.cash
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
	s := baselineSummary(e.cfg.Size.InitialCapital)
	equity := e.cfg.Size.InitialCapital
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
	if len(plan.eligible) == 0 && plan.warning != "" {
		s.Warnings = append(s.Warnings, plan.warning)
	}
	return s
}

func (e *backtestEngine) bump(day map[string]int, key string) {
	if key == "" {
		return
	}
	day[key]++
	e.skipped[key]++
}

func (e *backtestEngine) sortedPositions() []string {
	codes := make([]string, 0, len(e.positions))
	for code := range e.positions {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	return codes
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
	if len(rule.Conditions) == 0 {
		return true
	}
	logic := rule.Logic
	if logic == "" {
		logic = "and"
	}
	any := false
	for _, cond := range rule.Conditions {
		ok := evalTradeCondition(cond, c)
		if ok {
			any = true
		} else if logic != "or" {
			return false
		}
	}
	if logic == "or" {
		return any
	}
	return true
}

func evalTradeCondition(cond model.TradeCondition, c tradeContext) bool {
	if tradeNumberFields[cond.Field] {
		actual, ok := tradeNumberValue(cond.Field, c)
		if !ok {
			return false
		}
		return compareTradeNumber(actual, cond.Op, cond.Value)
	}
	if tradeBoolFields[cond.Field] {
		actual, ok := tradeBoolValue(cond.Field, c)
		if !ok {
			return false
		}
		want, ok := cond.Value.(bool)
		if !ok {
			return false
		}
		if cond.Op == "neq" {
			return actual != want
		}
		return actual == want
	}
	if cond.Field == "board" {
		if cond.Op == "in" {
			list, ok := cond.Value.([]any)
			if !ok {
				return false
			}
			for _, item := range list {
				if v, ok := item.(string); ok && v == c.Board {
					return true
				}
			}
			return false
		}
		want, ok := cond.Value.(string)
		if !ok {
			return false
		}
		if cond.Op == "neq" {
			return c.Board != want
		}
		return c.Board == want
	}
	return false
}

func tradeNumberValue(field string, c tradeContext) (float64, bool) {
	switch field {
	case "price":
		return c.Price, c.Price > 0
	case "limit_price", "limit_up":
		return c.LimitPrice, c.LimitPrice > 0
	case "limit_down":
		return c.LimitDown, c.LimitDown > 0
	case "dist_to_up_pct":
		return c.DistToUpPct, c.LimitPrice > 0
	case "dist_to_down_pct":
		return c.DistToDownPct, c.LimitDown > 0
	case "open":
		return c.Open, c.Open > 0
	case "prev_close":
		return c.PrevClose, c.PrevClose > 0
	case "pct_chg":
		return c.PctChg, true
	case "holding_days":
		return float64(c.HoldingDays), true
	case "tranche":
		return float64(c.Tranche), true
	case "consecutive_count":
		return float64(c.ConsecutiveCount), true
	case "position_return":
		return c.PositionReturn, true
	}
	return 0, false
}

func tradeBoolValue(field string, c tradeContext) (bool, bool) {
	switch field {
	case "open_limit":
		return c.OpenLimit, true
	case "one_word", "one_word_up":
		return c.OneWord, true
	case "one_word_down":
		return c.OneWordDown, true
	case "at_limit_up":
		return c.AtLimitUp, true
	case "at_limit_down":
		return c.AtLimitDown, true
	case "opened_after_seal":
		// True when the session touched limit-up and traded below it later.
		return c.TouchedLimit && !c.OneWord, true
	case "touched_limit":
		return c.TouchedLimit, true
	case "prev_sealed":
		return c.PrevSealed, true
	case "suspended":
		return false, true
	case "is_st":
		return c.IsST, true
	case "sealed":
		return c.Sealed, c.SealedKnown
	}
	return false, false
}

func compareTradeNumber(actual float64, op string, value any) bool {
	if op == "between" {
		list, ok := value.([]any)
		if !ok || len(list) != 2 {
			return false
		}
		lo, ok1 := asFloat(list[0])
		hi, ok2 := asFloat(list[1])
		return ok1 && ok2 && actual >= lo && actual <= hi
	}
	if op == "in" {
		list, ok := value.([]any)
		if !ok {
			return false
		}
		for _, item := range list {
			if v, ok := asFloat(item); ok && math.Abs(actual-v) < 1e-9 {
				return true
			}
		}
		return false
	}
	want, ok := asFloat(value)
	if !ok {
		return false
	}
	switch op {
	case "eq":
		return math.Abs(actual-want) < 1e-9
	case "neq":
		return math.Abs(actual-want) >= 1e-9
	case "gt":
		return actual > want
	case "gte":
		return actual >= want
	case "lt":
		return actual < want
	case "lte":
		return actual <= want
	}
	return false
}

func asFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}
