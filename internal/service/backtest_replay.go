package service

import (
	"context"
	"math"
	"sort"

	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/repository"
)

// replayWindowBaseline is the prior-days portion of a rolling window used to
// evaluate strategy conditions at each minute without looking ahead to the
// day's final bar.
type replayWindowBaseline struct {
	OK       bool
	HasPrior bool
	Hi       float64
	Lo       float64
	PreClose float64
}

// replayEventBaseline is the prior-days portion of a limit-pool event window.
// Today's tentative status is added from the current partial bar.
type replayEventBaseline struct {
	Complete            bool
	HadConsecutiveBoard bool
	HadLimitUp          bool
	HadLimitDown        bool
}

type replayMinuteBaseline struct {
	Bar         model.SelectionBar
	TotalShares float64
	Windows     map[int]replayWindowBaseline
	Events      map[int]replayEventBaseline
}

type replayMinuteState struct {
	Idx     int
	Started bool
	Open    float64
	High    float64
	Low     float64
	Close   float64
	Volume  float64
	Amount  float64
}

func minuteReplayAmount(m model.MinuteBar) float64 {
	if m.Amount != nil {
		return *m.Amount
	}
	px := (m.High + m.Low + m.Close) / 3
	if px <= 0 {
		px = m.Close
	}
	return px * m.Volume
}

func newReplayMinuteBaseline(
	raw model.SelectionBar,
	windows map[int]replayWindowBaseline,
	events map[int]replayEventBaseline,
	requestedWindows []int,
) *replayMinuteBaseline {
	totalShares := 0.0
	if raw.TotalMktcap != nil && raw.Close > 0 {
		totalShares = *raw.TotalMktcap / raw.Close
	}
	bar := raw
	bar.Open, bar.High, bar.Low, bar.Close = 0, 0, 0, 0
	bar.PctChg, bar.OpenPct, bar.HighRatio = 0, 0, 0
	bar.Volume, bar.Amount = 0, 0
	bar.Turnover, bar.FreeFloatTurnover = nil, nil
	bar.FreeFloatMktcap, bar.TotalMktcap = nil, nil
	bar.OpenLimit, bar.IsLimitUp, bar.IsFailedLimit = false, false, false
	bar.ConsecutiveCount = nil
	bar.WindowRange, bar.WindowAmplitude = nil, nil
	bar.LimitEvents = nil
	// PrevLimitEvents (前 N 日, excluding today) come from the prior-to-date
	// loadInput pass and stay valid for the whole session.

	w := make(map[int]replayWindowBaseline, len(windows)+1)
	for k, v := range windows {
		w[k] = v
	}
	for _, period := range requestedWindows {
		if period == 1 {
			w[1] = replayWindowBaseline{OK: raw.PreClose > 0, PreClose: raw.PreClose}
		}
	}
	ev := make(map[int]replayEventBaseline, len(events))
	for k, v := range events {
		ev[k] = v
	}
	return &replayMinuteBaseline{Bar: bar, TotalShares: totalShares, Windows: w, Events: ev}
}

// apply advances the cumulative minute state and returns the partial daily
// bar visible at the end of m. Only prior-day static fields and the current
// minute's cumulative OHLC/volume/amount are used.
func (b *replayMinuteBaseline) apply(st *replayMinuteState, m model.MinuteBar, date string) model.SelectionBar {
	bar := b.Bar
	if !st.Started {
		st.Started = true
		st.Open = m.Open
		if st.Open <= 0 {
			st.Open = m.Close
		}
		st.High = m.High
		st.Low = m.Low
	} else {
		if m.High > st.High {
			st.High = m.High
		}
		if m.Low > 0 && (st.Low <= 0 || m.Low < st.Low) {
			st.Low = m.Low
		}
	}
	st.Close = m.Close
	st.Volume += m.Volume
	st.Amount += minuteReplayAmount(m)

	bar.Open, bar.High, bar.Low, bar.Close = st.Open, st.High, st.Low, st.Close
	bar.Volume, bar.Amount = st.Volume, st.Amount
	if bar.PreClose > 0 {
		bar.PctChg = (st.Close - bar.PreClose) / bar.PreClose * 100
		bar.OpenPct = (st.Open - bar.PreClose) / bar.PreClose * 100
		bar.HighRatio = st.High / bar.PreClose
	}
	if bar.FreeFloatShares > 0 {
		v := st.Volume / float64(bar.FreeFloatShares) * 100
		bar.FreeFloatTurnover = &v
		cap := math.Round(float64(bar.FreeFloatShares)*st.Close*100) / 100
		bar.FreeFloatMktcap = &cap
	}
	if b.TotalShares > 0 && st.Close > 0 {
		cap := math.Round(b.TotalShares*st.Close*100) / 100
		bar.TotalMktcap = &cap
		turn := st.Volume / b.TotalShares * 100
		bar.Turnover = &turn
	}
	up, down, ok := limitPrices(bar.PreClose, limitRatioOn(bar.Board, bar.IsST, date))
	if ok && st.Close > 0 {
		bar.OpenLimit = st.Open >= up-amountEpsilon
		bar.IsLimitUp = st.Close >= up-amountEpsilon
		bar.IsFailedLimit = st.High >= up-amountEpsilon && st.Close < up-amountEpsilon
		if bar.IsLimitUp {
			n := 1
			if bar.PrevLimitUp && bar.PrevConsecutiveCount != nil {
				n = *bar.PrevConsecutiveCount + 1
			}
			bar.ConsecutiveCount = &n
		} else {
			bar.ConsecutiveCount = nil
		}
	}

	if len(b.Windows) > 0 {
		wr := make(map[int]float64, len(b.Windows))
		wa := make(map[int]float64, len(b.Windows))
		for w, base := range b.Windows {
			if !base.OK || st.Low <= 0 || st.High <= 0 {
				continue
			}
			hi, lo := st.High, st.Low
			if base.HasPrior {
				if base.Hi > hi {
					hi = base.Hi
				}
				if base.Lo > 0 && base.Lo < lo {
					lo = base.Lo
				}
			}
			if lo <= 0 {
				continue
			}
			wr[w] = (hi - lo) / lo * 100
			if base.PreClose > 0 {
				wa[w] = (hi - lo) / base.PreClose * 100
			}
		}
		if len(wr) > 0 {
			bar.WindowRange = wr
		}
		if len(wa) > 0 {
			bar.WindowAmplitude = wa
		}
	}

	if len(b.Events) > 0 {
		todayConsecutive := ok && bar.IsLimitUp && bar.ConsecutiveCount != nil && *bar.ConsecutiveCount >= 2
		todayUp := ok && st.Close > 0 && st.Close >= up-amountEpsilon
		todayDown := ok && st.Close > 0 && down > 0 && st.Close <= down+amountEpsilon
		le := make(map[int]model.LimitEventSnapshot, len(b.Events))
		for w, base := range b.Events {
			le[w] = model.LimitEventSnapshot{
				Complete:            base.Complete,
				HadConsecutiveBoard: base.HadConsecutiveBoard || todayConsecutive,
				HadLimitUp:          base.HadLimitUp || todayUp,
				HadLimitDown:        base.HadLimitDown || todayDown,
			}
		}
		bar.LimitEvents = le
	}
	return bar
}

func (s *BacktestService) loadReplayWindowBaselines(
	ctx context.Context, date string, windows []int, codes []string, adj *priceAdjust,
) (map[string]map[int]replayWindowBaseline, error) {
	out := make(map[string]map[int]replayWindowBaseline)
	prevDate := previousTradingDay(date)
	for _, w := range windows {
		if w <= 1 || prevDate == "" {
			continue
		}
		start := nthTradingDayBack(date, w-1)
		preDate := nthTradingDayBack(date, w)
		if start == "" || preDate == "" {
			continue
		}
		aggs, err := s.ds.WindowAggregates(ctx, start, preDate, prevDate)
		if err != nil {
			return nil, err
		}
		if adj != nil {
			aggs, err = adj.adjustWindowAggregates(ctx, s.ds, aggs, start, preDate, prevDate)
			if err != nil {
				return nil, err
			}
		}
		for _, code := range codes {
			agg, ok := aggs[code]
			if !ok || agg.Count != w-1 || agg.Lo <= 0 || agg.PreClose == nil || *agg.PreClose <= 0 {
				continue
			}
			if out[code] == nil {
				out[code] = map[int]replayWindowBaseline{}
			}
			out[code][w] = replayWindowBaseline{OK: true, HasPrior: true, Hi: agg.Hi, Lo: agg.Lo, PreClose: *agg.PreClose}
		}
	}
	return out, nil
}

func (s *BacktestService) loadReplayEventBaselines(
	ctx context.Context, date string, windows []int, codes []string,
) (map[string]map[int]replayEventBaseline, error) {
	out := make(map[string]map[int]replayEventBaseline, len(codes))
	for _, code := range codes {
		out[code] = map[int]replayEventBaseline{}
	}
	prevDate := previousTradingDay(date)
	earliest := ""
	starts := map[int]string{}
	for _, w := range windows {
		if w < 2 || prevDate == "" {
			continue
		}
		start := nthTradingDayBack(date, w-1)
		if start == "" {
			continue
		}
		starts[w] = start
		if earliest == "" || start < earliest {
			earliest = start
		}
	}
	var rows []repository.LimitEventRow
	statuses := map[string]string{}
	if earliest != "" {
		var err error
		rows, err = s.ds.LimitPoolEvents(ctx, earliest, prevDate)
		if err != nil {
			return nil, err
		}
		statuses, err = s.ds.DatasetStatuses(ctx, "limit_pool", earliest, prevDate)
		if err != nil {
			return nil, err
		}
	}
	complete := map[int]bool{}
	for _, w := range windows {
		if w == 1 {
			complete[w] = true
			continue
		}
		start, ok := starts[w]
		if !ok || prevDate == "" {
			complete[w] = false
			continue
		}
		okAll := true
		for i := 1; i <= w-1; i++ {
			d := nthTradingDayBack(date, i)
			if d == "" || d < start || statuses[d] != "success" {
				okAll = false
				break
			}
		}
		complete[w] = okAll
	}
	for _, w := range windows {
		if w < 1 {
			continue
		}
		if w == 1 {
			for _, code := range codes {
				out[code][w] = replayEventBaseline{Complete: true}
			}
			continue
		}
		start := starts[w]
		if start == "" {
			for _, code := range codes {
				out[code][w] = replayEventBaseline{Complete: false}
			}
			continue
		}
		facts := map[string]replayEventBaseline{}
		for _, row := range rows {
			if row.Date < start || row.Date > prevDate {
				continue
			}
			f := facts[row.Code]
			switch row.Status {
			case "limit_up":
				f.HadLimitUp = true
				if row.ConsecutiveCount != nil && *row.ConsecutiveCount >= 2 {
					f.HadConsecutiveBoard = true
				}
			case "limit_down":
				f.HadLimitDown = true
			}
			facts[row.Code] = f
		}
		for _, code := range codes {
			f := facts[code]
			f.Complete = complete[w]
			out[code][w] = f
		}
	}
	return out, nil
}

// replayDaySignals evaluates the strategy IR minute by minute for one day
// using only data visible through each minute. It returns the codes whose
// conditions first become true, their first-hit HH:MM, and the minute bars
// so the execution engine can reuse the same data without another query.
func (s *BacktestService) replayDaySignals(
	ctx context.Context,
	date string,
	ir model.StrategyIR,
	plan *backtestPlan,
	input *SelectionInput,
	adj *priceAdjust,
) (map[string]bool, map[string]string, map[string][]model.MinuteBar, bool, error) {
	pool := map[string]bool{}
	starts := map[string]string{}
	codes := make([]string, 0, len(input.Bars))
	for code := range input.Bars {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	minutes, err := s.ds.MinuteBarsForCodes(ctx, date, codes)
	if err != nil {
		return nil, nil, nil, false, err
	}
	if adj != nil {
		for _, code := range codes {
			minutes[code] = adj.adjustMinuteBars(minutes[code], code, date)
		}
	}
	active := make([]string, 0, len(codes))
	for _, code := range codes {
		if len(minutes[code]) > 0 {
			active = append(active, code)
		}
	}
	if len(active) == 0 {
		return pool, starts, minutes, true, nil
	}
	winBaselines, err := s.loadReplayWindowBaselines(ctx, date, plan.windows, codes, adj)
	if err != nil {
		return nil, nil, nil, false, err
	}
	evBaselines, err := s.loadReplayEventBaselines(ctx, date, plan.eventWindows, codes)
	if err != nil {
		return nil, nil, nil, false, err
	}
	baselines := make(map[string]*replayMinuteBaseline, len(active))
	for _, code := range active {
		baselines[code] = newReplayMinuteBaseline(input.Bars[code], winBaselines[code], evBaselines[code], plan.windows)
	}
	states := make(map[string]*replayMinuteState, len(active))
	timesSet := map[string]bool{}
	for _, code := range active {
		states[code] = &replayMinuteState{}
		for _, m := range minutes[code] {
			timesSet[m.TS] = true
		}
	}
	times := make([]string, 0, len(timesSet))
	for ts := range timesSet {
		times = append(times, ts)
	}
	sort.Strings(times)
	for _, ts := range times {
		for _, code := range active {
			if pool[code] {
				continue
			}
			st := states[code]
			bars := minutes[code]
			if st.Idx >= len(bars) || bars[st.Idx].TS != ts {
				continue
			}
			m := bars[st.Idx]
			st.Idx++
			if m.Close <= 0 {
				continue
			}
			bar := baselines[code].apply(st, m, date)
			if ok, _ := EvaluateIR(ir, bar); ok {
				pool[code] = true
				starts[code] = ts
			}
		}
	}
	return pool, starts, minutes, false, nil
}

func replayMinuteLoader(minutes map[string][]model.MinuteBar) func(string) ([]model.MinuteBar, bool) {
	return func(code string) ([]model.MinuteBar, bool) {
		bars, ok := minutes[code]
		return bars, ok && len(bars) > 0
	}
}
