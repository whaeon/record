package service

import (
	"context"
	"hash/fnv"
	"math"
	"math/rand"
	"sort"
	"time"

	"github.com/whaeon/record/internal/condition"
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
	EntryCost    float64
	Realized     float64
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
	Bar         model.SelectionBar
	Limit       float64
	RuleID      string
	Mode        string
	MinuteIndex int
	Audit       orderAudit
	Size        *model.TradeSize
	Fillable    bool
	Skip        string
}

type orderAudit struct {
	Minute            string
	FreeFloatTurnover *float64
}

func dailyOrderAudit(bar model.SelectionBar) orderAudit {
	if bar.FreeFloatTurnover == nil {
		return orderAudit{}
	}
	v := *bar.FreeFloatTurnover
	return orderAudit{FreeFloatTurnover: &v}
}

type tradeContext struct {
	Price                float64
	MAWindows            map[int]model.MASnapshot
	LimitPrice           float64
	LimitDown            float64
	DistToUpPct          float64
	DistToDownPct        float64
	AtLimitUp            bool
	AtLimitDown          bool
	Open                 float64
	PrevClose            float64
	PctChg               float64
	OpenPct              float64
	FromOpenPct          float64
	HighPct              float64
	LowPct               float64
	Amplitude            float64
	HighRatio            float64
	Turnover             float64
	HasTurnover          bool
	Amount               float64
	FreeFloatMktcap      float64
	TotalMktcap          float64
	FreeFloatTurnover    float64
	HasFreeFloatTurnover bool
	HoldingDays          int
	Tranche              int
	ConsecutiveCount     int
	PositionReturn       float64
	PrevStrategySealRate float64
	HasPrevStrategySeal  bool
	Board                string
	OpenLimit            bool
	Sealed               bool
	OneWord              bool
	OneWordDown          bool
	TouchedLimit         bool
	PrevSealed           bool
	PrevDayStatus        string
	HasPrevDay           bool
	IsST                 bool
	SealedKnown          bool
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

	prevStrategySealRate float64
	hasPrevStrategySeal  bool
	prevDayStatuses      map[string]string
	hasPrevDayData       bool
	dayBoardFills        int
	dayBoardBroken       bool

	minuteLevel   string
	minuteLoader  func(code string) ([]model.MinuteBar, bool)
	degradedCodes map[string]bool
	degradedDays  int
}

func newBacktestEngine(runID int64, ir model.StrategyIR, cfg model.BacktestConfig, plan *backtestPlan) *backtestEngine {
	level := cfg.Execution.Level
	if level == "" {
		level = "daily"
	}
	idx := make(map[string]int, len(plan.dates))
	for i, d := range plan.dates {
		idx[d] = i
	}
	return &backtestEngine{
		runID: runID, ir: ir, cfg: cfg, plan: plan,
		cash: cfg.Size.InitialCapital, positions: map[string]*btPosition{},
		skipped: map[string]int{}, dateIndex: idx, peak: cfg.Size.InitialCapital,
		minuteLevel: level, degradedCodes: map[string]bool{},
	}
}

// setPreviousDayInput computes the previous trading day's closing status for
// every stock in input. A nil input means that day's market data was
// unavailable, so prev_day_status is marked missing instead of silently normal.
func (e *backtestEngine) setPreviousDayInput(input *SelectionInput, date string) {
	if input == nil {
		e.prevDayStatuses = nil
		e.hasPrevDayData = false
		return
	}
	statuses := make(map[string]string, len(input.Bars))
	for code, bar := range input.Bars {
		statuses[code] = computePrevDayStatus(bar, date)
	}
	e.prevDayStatuses = statuses
	e.hasPrevDayData = true
}

func (e *backtestEngine) previousDayStatus(code string) (string, bool) {
	if !e.hasPrevDayData {
		return "", false
	}
	status, ok := e.prevDayStatuses[code]
	if !ok {
		return condition.PrevDayStatusNormal, true
	}
	return status, true
}

// computePrevDayStatus classifies one previous-day closing bar using the same
// board/ST and date-aware limit prices as the backtest execution engine. The
// statuses are mutually exclusive: one-word boards, sealed limit-up/down,
// failed limit-up (touched but not sealed), otherwise normal.
func computePrevDayStatus(bar model.SelectionBar, date string) string {
	up, down, ok := limitPrices(bar.PreClose, limitRatioOn(bar.Board, bar.IsST, date))
	if !ok {
		return condition.PrevDayStatusNormal
	}
	sealedUp := sealedAtLimit(bar, up) || bar.IsLimitUp
	sealedDown := down > 0 && bar.Close > 0 && bar.Close <= down+amountEpsilon
	touchedUp := up > 0 && (bar.High >= up-amountEpsilon || bar.IsLimitUp)
	switch {
	case oneWordUp(bar, up):
		return condition.PrevDayStatusOneWordUp
	case oneWordDown(bar, down):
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

func (e *backtestEngine) processDay(date string, idx int, input *SelectionInput, eligible bool, pool map[string]bool) {
	e.lastInput = input
	e.lastDate = date
	e.dayBoardFills = 0
	e.dayBoardBroken = false
	daySignals, dayBuys, dayAdds, daySells := 0, 0, 0, 0
	daySkips := map[string]int{}
	e.degradedCodes = map[string]bool{}
	if input == nil {
		e.appendDaily(date, e.cash, 0, 0, 0, 0, 0, 0, map[string]int{"no_data": 1})
		return
	}

	// 1. Held positions: 清仓 → 减仓 → 加仓. Each group stops at its first
	// matching rule (firewall semantics); a cleared position skips the rest.
	// A position fully closed today (including a reduce with fraction=1) must
	// not be reused by later add/entry groups: the pointer is no longer in
	// e.positions and acting on it would spend cash into an orphan position.
	exitedToday := map[string]bool{}
	for _, code := range e.sortedPositions() {
		pos := e.positions[code]
		if pos == nil {
			continue
		}
		bar, ok := input.Bars[code]
		if !ok {
			continue
		}
		up, down, lok := limitPrices(bar.PreClose, limitRatioOn(bar.Board, bar.IsST, date))
		if !lok {
			continue
		}
		holding := idx - pos.EntryIndex
		if holding > e.cfg.Size.MaxHoldingDays {
			if avail := pos.availableShares(date); avail > 0 {
				if price, ok := sellFillAtClose(bar, down); ok {
					e.sellShares(pos, date, price, avail, "clear", "max_holding", dailyOrderAudit(bar))
					daySells++
					if _, stillHeld := e.positions[code]; !stillHeld {
						exitedToday[code] = true
					}
					continue
				}
			}
			e.bump(daySkips, "limit_down_sell")
			continue
		}
		if e.runGroup(pos, bar, date, idx, holding, up, down, "clear", daySkips) {
			daySells++
			if _, stillHeld := e.positions[code]; !stillHeld {
				exitedToday[code] = true
			}
			continue
		}
		if e.runGroup(pos, bar, date, idx, holding, up, down, "reduce", daySkips) {
			daySells++
			if _, stillHeld := e.positions[code]; !stillHeld {
				exitedToday[code] = true
				continue
			}
		}
		if e.runGroup(pos, bar, date, idx, holding, up, down, "add", daySkips) {
			dayAdds++
		}
	}

	// 2. New entries: the first matching open rule per stock, then the hit pool
	// is shuffled before filling until cash or position limits stop us. Real
	// execution does not rank a whole day's hit pool by code or streak; a
	// deterministic sort would always pick the same first few names. The seed
	// comes from run id + date so one run stays reproducible while separate runs
	// draw different candidates.
	if eligible {
		cands := e.collectEntries(input, date, daySkips, pool)
		e.signals += len(cands)
		daySignals = len(cands)
		e.shuffleCandidates(cands, date)
		for _, c := range cands {
			if _, held := e.positions[c.Bar.Code]; held {
				e.bump(daySkips, "already_held")
				continue
			}
			if exitedToday[c.Bar.Code] {
				e.bump(daySkips, "sold_today")
				continue
			}
			if len(e.positions) >= e.cfg.Size.MaxPositions {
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
			e.cash -= amount + fee
			pos := &btPosition{
				Code: c.Bar.Code, Name: c.Bar.Name, Board: c.Bar.Board,
				Shares: shares, Cost: amount + fee, Tranches: 1,
				EntryDate: date, EntryIndex: idx, LastAddIndex: -1,
				LastPrice: c.Limit,
				Lots:      []btLot{{Date: date, Shares: shares, Cost: amount + fee}},
				EntryCost: amount + fee,
			}
			e.positions[pos.Code] = pos
			e.buys++
			dayBuys++
			e.recordBoardFill(c.Bar, date, c.Limit, c.Mode, c.MinuteIndex)
			e.orders = append(e.orders, model.BacktestOrder{
				RunID: e.runID, Date: date, Code: pos.Code, Name: pos.Name,
				Side: "buy", Tranche: 1, Price: c.Limit, Shares: shares,
				Amount: amount, Fee: fee,
				Minute: c.Audit.Minute, FreeFloatTurnover: c.Audit.FreeFloatTurnover,
				Reason:    "rule:" + c.RuleID + "@" + c.Mode,
				CreatedAt: time.Now().UTC().Format(time.RFC3339),
			})
			if next := e.nextDate(idx); next != "" {
				e.seal1Total++
				e.sealChecks = append(e.sealChecks, sealCheck{Date: next, Code: pos.Code, Stage: 1})
			}
		}
	}

	// 3. Marks, seal continuation checks and daily row.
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
	if len(e.degradedCodes) > 0 {
		e.degradedDays++
	}
	_ = equity
	_ = drawdown
}

// boardBuyBlocked reports whether the intraday failed-board guard should stop
// subsequent open/add attempts today.
func (e *backtestEngine) boardBuyBlocked() bool {
	g := e.cfg.IntradayGuard
	if !g.FailedBoardStop {
		return false
	}
	need := g.MinBoardFills
	if need < 1 {
		need = 1
	}
	return e.dayBoardFills >= need && e.dayBoardBroken
}

// recordBoardFill counts one board-price fill (open/add) for today's guard and
// records whether that board broke after the fill. Daily mode approximates the
// break by close < limit-up; minute mode scans later minutes for a trade below
// the limit-up price (low < limit-up) after the fill minute.
func (e *backtestEngine) recordBoardFill(bar model.SelectionBar, date string, price float64, mode string, fillMinute int) {
	if !e.cfg.IntradayGuard.FailedBoardStop {
		return
	}
	up, _, ok := limitPrices(bar.PreClose, limitRatioOn(bar.Board, bar.IsST, date))
	if !ok || price < up-amountEpsilon {
		return
	}
	e.dayBoardFills++
	if e.dayBoardBroken {
		return
	}
	if mode == "minute" && fillMinute >= 0 && e.minuteLoader != nil {
		if minutes, ok := e.minuteLoader(bar.Code); ok && len(minutes) > 0 {
			for i := fillMinute + 1; i < len(minutes); i++ {
				if minutes[i].Low < up-amountEpsilon {
					e.dayBoardBroken = true
					return
				}
			}
		}
	}
	// Daily approximation, or minute data that ended before the close.
	if bar.Close < up-amountEpsilon {
		e.dayBoardBroken = true
	}
}

// entryTradeContext is entryContext plus the day-level backtest context fields.
func (e *backtestEngine) entryTradeContext(bar model.SelectionBar, price, up, down float64) tradeContext {
	ctx := entryContext(bar, price, up, down)
	ctx.MAWindows = bar.MAWindows
	ctx.PrevStrategySealRate = e.prevStrategySealRate
	ctx.HasPrevStrategySeal = e.hasPrevStrategySeal
	ctx.PrevDayStatus, ctx.HasPrevDay = e.previousDayStatus(bar.Code)
	return ctx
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
	openPct, highPct, lowPct, amplitude, highRatio := 0.0, 0.0, 0.0, 0.0, 0.0
	fromOpenPct := 0.0
	if bar.Open > 0 {
		fromOpenPct = (price - bar.Open) / bar.Open * 100
	}
	if bar.PreClose > 0 {
		pct = (price - bar.PreClose) / bar.PreClose * 100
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
	up, down, ok := limitPrices(bar.PreClose, limitRatioOn(bar.Board, bar.IsST, e.lastDate))
	distUp, distDown := 0.0, 0.0
	if ok && bar.PreClose > 0 {
		distUp = (up - price) / bar.PreClose * 100
		distDown = (price - down) / bar.PreClose * 100
	}
	prevDayStatus, hasPrevDay := e.previousDayStatus(bar.Code)
	return tradeContext{
		Price: price, MAWindows: bar.MAWindows, LimitPrice: up, LimitDown: down,
		DistToUpPct: distUp, DistToDownPct: distDown,
		AtLimitUp:   ok && price >= up-amountEpsilon,
		AtLimitDown: ok && price <= down+amountEpsilon,
		Open:        bar.Open, PrevClose: bar.PreClose,
		PctChg: pct, OpenPct: openPct, FromOpenPct: fromOpenPct, HighPct: highPct, LowPct: lowPct,
		Amplitude: amplitude, HighRatio: highRatio,
		Turnover: turnover, HasTurnover: hasTurnover, Amount: bar.Amount / yi,
		FreeFloatMktcap: capYi, TotalMktcap: totalCapYi,
		FreeFloatTurnover: ffTurnover, HasFreeFloatTurnover: hasFFTurnover,
		HoldingDays: holding, Tranche: pos.Tranches,
		ConsecutiveCount: derefInt(bar.ConsecutiveCount), PositionReturn: ret,
		PrevStrategySealRate: e.prevStrategySealRate, HasPrevStrategySeal: e.hasPrevStrategySeal,
		Board: bar.Board, OpenLimit: ok && openAtLimit(bar, up),
		OneWord: ok && oneWordUp(bar, up), OneWordDown: ok && oneWordDown(bar, down),
		TouchedLimit: ok && bar.High >= up-amountEpsilon,
		PrevSealed:   pos.PrevSealed, PrevDayStatus: prevDayStatus, HasPrevDay: hasPrevDay, IsST: bar.IsST,
	}
}

// buyShares sizes one buy/add: the rule's own size, else the default position
// percentage. It then clamps by the per-stock cap, the total exposure cap and
// available cash, and rounds down to whole lots. The returned skip reason is
// recorded when nothing can be bought.
func (e *backtestEngine) buyShares(
	equity, price float64,
	size *model.TradeSize,
	posValue float64,
) (int64, float64, float64, string) {
	if equity <= 0 || price <= 0 {
		return 0, 0, 0, "no_cash"
	}
	lot := int64(e.cfg.Size.Lot)
	if lot < 1 {
		lot = 100
	}
	pct := e.cfg.Size.DefaultPositionPct
	if pct <= 0 {
		pct = e.cfg.Size.EquityPct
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
	maxPos := e.cfg.Size.MaxPositionPct
	if maxPos <= 0 {
		maxPos = 1
	}
	if room := equity*maxPos - posValue; target > room {
		target = room
	}
	if target <= 0 {
		return 0, 0, 0, "max_position"
	}
	maxTotal := e.cfg.Size.MaxTotalPct
	if maxTotal <= 0 {
		maxTotal = 1
	}
	totalValue := equity - e.cash
	if room := equity*maxTotal - totalValue; target > room {
		target = room
	}
	if target <= 0 {
		return 0, 0, 0, "max_total"
	}
	if target > e.cash {
		target = e.cash
	}
	shares := int64(math.Floor(target/price/float64(lot))) * lot
	for shares > 0 {
		amount := float64(shares) * price
		fee := e.buyFee(amount)
		if amount+fee <= e.cash+1e-9 {
			return shares, amount, fee, ""
		}
		shares -= lot
	}
	return 0, 0, 0, "no_cash"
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
		e.sellShares(pos, e.lastDate, bar.Close, pos.availableShares(e.lastDate), "clear", "range_end", dailyOrderAudit(bar))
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

// shuffleCandidates draws the day's hit pool in random order. The RNG is seeded
// by (run id, date): reruns of the same run record reproduce the same orders,
// while a new run id gets a fresh draw each day.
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
	ok, _ := condition.EvaluateGroup(rule.Logic, rule.Conditions, tradeConditionContext{c: c})
	return ok
}

// tradeConditionContext adapts the backtest trade context to the shared
// condition core. Market-field metadata/validation/comparison are shared with
// selection; only the domain-specific value extraction lives here.
type tradeConditionContext struct {
	c tradeContext
}

func (t tradeConditionContext) Number(field string, window, window2 int) (float64, bool) {
	c := t.c
	switch field {
	case "close_vs_ma_pct":
		return closeVsMAPctFrom(c.MAWindows, window, c.Price)
	case "ma_compare_pct":
		return maComparePctFrom(c.MAWindows, window, window2, c.Price)
	case "price":
		return c.Price, c.Price > 0
	case "limit_price":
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
	case "open_pct":
		return c.OpenPct, c.PrevClose > 0
	case "from_open_pct":
		return c.FromOpenPct, c.Open > 0
	case "high_pct":
		return c.HighPct, c.PrevClose > 0
	case "low_pct":
		return c.LowPct, c.PrevClose > 0
	case "amplitude":
		return c.Amplitude, c.PrevClose > 0
	case "high_ratio":
		return c.HighRatio, c.PrevClose > 0
	case "turnover":
		return c.Turnover, c.HasTurnover
	case "amount":
		return c.Amount, c.Amount > 0
	case "free_float_mktcap":
		return c.FreeFloatMktcap, c.FreeFloatMktcap > 0
	case "free_float_turnover":
		return c.FreeFloatTurnover, c.HasFreeFloatTurnover
	case "total_mktcap":
		return c.TotalMktcap, c.TotalMktcap > 0
	case "holding_days":
		return float64(c.HoldingDays), true
	case "tranche":
		return float64(c.Tranche), true
	case "consecutive_count":
		return float64(c.ConsecutiveCount), true
	case "position_return":
		return c.PositionReturn, true
	case "prev_strategy_seal_rate":
		return c.PrevStrategySealRate, c.HasPrevStrategySeal
	}
	return 0, false
}

func (t tradeConditionContext) Bool(field string, window, window2, offset int) (bool, bool) {
	c := t.c
	switch field {
	case "price_cross_up_ma":
		return priceCrossMAFrom(c.MAWindows, window, c.Price, c.PrevClose, true)
	case "price_cross_down_ma":
		return priceCrossMAFrom(c.MAWindows, window, c.Price, c.PrevClose, false)
	case "ma_cross_up":
		return maCrossFrom(c.MAWindows, window, window2, c.Price, true)
	case "ma_cross_down":
		return maCrossFrom(c.MAWindows, window, window2, c.Price, false)
	case "open_limit":
		return c.OpenLimit, true
	case "one_word_up":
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

func (t tradeConditionContext) Enum(field string, window, window2 int) (string, bool) {
	c := t.c
	switch field {
	case "prev_day_status":
		if !c.HasPrevDay {
			return "", false
		}
		return c.PrevDayStatus, true
	}
	return "", false
}

func (t tradeConditionContext) Board() string {
	return t.c.Board
}
