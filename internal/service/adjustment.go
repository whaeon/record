package service

import (
	"context"
	"math"
	"sort"
	"time"

	"github.com/whaeon/record/internal/calendar"
	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/repository"
)

type adjustmentEvent struct {
	Date  string
	Ratio float64
}

// priceAdjust applies 前复权 (qfq, anchored at the run's end date) or 后复权
// (hfq, anchored at the earliest loaded history) consistently to prices, moving
// averages, rolling ranges and intraday fills. Corporate actions are the only
// source of adjustment events; missing/invalid events are skipped rather than
// synthesized from price gaps.
type priceAdjust struct {
	mode   string
	anchor string
	events map[string][]adjustmentEvent
}

func activeAdjustMode(mode string) bool {
	return mode == model.AdjustQfq || mode == model.AdjustHfq
}

func newPriceAdjust(mode, anchor string, actions []repository.CorporateActionRow) *priceAdjust {
	if !activeAdjustMode(mode) {
		return nil
	}
	out := &priceAdjust{mode: mode, anchor: anchor, events: make(map[string][]adjustmentEvent)}
	for _, a := range actions {
		if a.PrevClose == nil || *a.PrevClose <= 0 || a.CashDividend < 0 || a.BonusShares < 0 || a.TransferShares < 0 {
			continue
		}
		prev := *a.PrevClose
		denom := prev * (1 + a.BonusShares + a.TransferShares)
		exRef := prev - a.CashDividend
		if denom <= 0 || exRef <= 0 {
			continue
		}
		ratio := exRef / denom
		if ratio <= 0 || math.IsNaN(ratio) || math.IsInf(ratio, 0) || math.Abs(ratio-1) < 1e-12 {
			continue
		}
		out.events[a.Code] = append(out.events[a.Code], adjustmentEvent{Date: a.Date, Ratio: ratio})
	}
	for code := range out.events {
		ev := out.events[code]
		sort.Slice(ev, func(i, j int) bool { return ev[i].Date < ev[j].Date })
		out.events[code] = ev
	}
	return out
}

// factor returns the scalar applied to raw prices on date.
func (a *priceAdjust) factor(code, date string) float64 {
	if a == nil || !activeAdjustMode(a.mode) {
		return 1
	}
	ev := a.events[code]
	if len(ev) == 0 {
		return 1
	}
	f := 1.0
	if a.mode == model.AdjustQfq {
		// Forward adjustment: prices before each ex-date are scaled by the
		// ex-right reference ratio; the ex-date bar itself is already raw.
		for _, e := range ev {
			if e.Date > date && e.Date <= a.anchor {
				f *= e.Ratio
			}
		}
	} else {
		// Backward adjustment: the ex-date and all later prices are scaled up
		// by the inverse ratio so the price series is continuous before/after.
		for _, e := range ev {
			if e.Date <= date {
				f /= e.Ratio
			}
		}
	}
	if f <= 0 || math.IsNaN(f) || math.IsInf(f, 0) {
		return 1
	}
	return f
}

func (a *priceAdjust) hasEventInRange(code, from, to string) bool {
	if a == nil || !activeAdjustMode(a.mode) {
		return false
	}
	for _, e := range a.events[code] {
		if from != "" && e.Date < from {
			continue
		}
		if to != "" && e.Date > to {
			continue
		}
		return true
	}
	return false
}

func (a *priceAdjust) adjustBarRow(b *repository.BarRow, date string) {
	if a == nil || b == nil {
		return
	}
	f := a.factor(b.Code, date)
	if f == 1 {
		return
	}
	b.Open *= f
	b.High *= f
	b.Low *= f
	b.Close *= f
	b.PreClose *= f
}

func (a *priceAdjust) adjustWindowAggregates(
	ctx context.Context,
	repo *repository.DatasourceRepository,
	aggs map[string]repository.WindowAgg,
	start, preDate, date string,
) (map[string]repository.WindowAgg, error) {
	if a == nil || len(aggs) == 0 {
		return aggs, nil
	}
	affected := make([]string, 0)
	for code, agg := range aggs {
		if a.hasEventInRange(code, start, date) {
			affected = append(affected, code)
			continue
		}
		f := a.factor(code, date)
		agg.Hi *= f
		agg.Lo *= f
		if agg.PreClose != nil {
			v := *agg.PreClose * a.factor(code, preDate)
			agg.PreClose = &v
		}
		aggs[code] = agg
	}
	if len(affected) == 0 {
		return aggs, nil
	}
	sort.Strings(affected)
	byCode, err := repo.DailyBarsRangeForCodes(ctx, affected, preDate, date)
	if err != nil {
		return nil, err
	}
	for _, code := range affected {
		var hi, lo float64
		count := 0
		var preClose *float64
		for _, b := range byCode[code] {
			f := a.factor(code, b.Date)
			if b.Date == preDate && b.Close > 0 {
				v := b.Close * f
				preClose = &v
			}
			if b.Date < start || b.Date > date || b.Low <= 0 {
				continue
			}
			ah, al := b.High*f, b.Low*f
			if count == 0 || ah > hi {
				hi = ah
			}
			if count == 0 || al < lo {
				lo = al
			}
			count++
		}
		agg := aggs[code]
		agg.Hi, agg.Lo, agg.Count, agg.PreClose = hi, lo, count, preClose
		aggs[code] = agg
	}
	return aggs, nil
}

func (a *priceAdjust) adjustMASnapshots(
	ctx context.Context,
	repo *repository.DatasourceRepository,
	ranges []repository.MAWindowRange,
	snaps map[int]map[string]model.MASnapshot,
) (map[int]map[string]model.MASnapshot, error) {
	if a == nil || len(snaps) == 0 {
		return snaps, nil
	}
	minStart, maxPrev := "", ""
	affectedSet := map[string]bool{}
	for _, rg := range ranges {
		if minStart == "" || rg.PrevStart < minStart {
			minStart = rg.PrevStart
		}
		if rg.PrevDate > maxPrev {
			maxPrev = rg.PrevDate
		}
		for code := range snaps[rg.Window] {
			if a.hasEventInRange(code, rg.PrevStart, rg.PrevDate) {
				affectedSet[code] = true
			}
		}
	}
	byCode := map[string][]repository.BarRow{}
	if len(affectedSet) > 0 && minStart != "" && maxPrev != "" {
		codes := make([]string, 0, len(affectedSet))
		for code := range affectedSet {
			codes = append(codes, code)
		}
		sort.Strings(codes)
		var err error
		byCode, err = repo.DailyBarsRangeForCodes(ctx, codes, minStart, maxPrev)
		if err != nil {
			return nil, err
		}
	}
	for _, rg := range ranges {
		windowSnaps := snaps[rg.Window]
		for code, snap := range windowSnaps {
			if !a.hasEventInRange(code, rg.PrevStart, rg.PrevDate) {
				f := a.factor(code, rg.PrevDate)
				snap.BaseSum *= f
				if snap.HasPrev {
					snap.PrevMA *= f
				}
				windowSnaps[code] = snap
				continue
			}
			baseSum, prevSum := 0.0, 0.0
			baseCount, prevCount := 0, 0
			for _, b := range byCode[code] {
				if b.Close <= 0 {
					continue
				}
				v := b.Close * a.factor(code, b.Date)
				if b.Date >= rg.BaseStart && b.Date <= rg.PrevDate {
					baseSum += v
					baseCount++
				}
				if b.Date >= rg.PrevStart && b.Date <= rg.PrevDate {
					prevSum += v
					prevCount++
				}
			}
			if baseCount != rg.Window-1 {
				delete(windowSnaps, code)
				continue
			}
			snap.BaseSum = baseSum
			if prevCount == rg.Window {
				snap.PrevMA = prevSum / float64(rg.Window)
				snap.HasPrev = true
			} else {
				snap.PrevMA = 0
				snap.HasPrev = false
			}
			windowSnaps[code] = snap
		}
	}
	return snaps, nil
}

func atrLookbackStart(asOf string, period int) string {
	if period <= 0 || asOf == "" {
		return ""
	}
	end, err := time.Parse("2006-01-02", asOf)
	if err != nil {
		return ""
	}
	need := period + 1
	count := 0
	for i := 0; i < need*4+30; i++ {
		iso := end.Format("2006-01-02")
		if calendar.IsTradingDay(iso) {
			count++
			if count == need {
				return iso
			}
		}
		end = end.AddDate(0, 0, -1)
	}
	return ""
}

func (a *priceAdjust) adjustATR(
	ctx context.Context,
	repo *repository.DatasourceRepository,
	asOf string,
	period int,
	raw map[string]float64,
) (map[string]float64, error) {
	if a == nil || len(raw) == 0 {
		return raw, nil
	}
	start := atrLookbackStart(asOf, period)
	if start == "" {
		return raw, nil
	}
	out := make(map[string]float64, len(raw))
	affected := make([]string, 0)
	for code, v := range raw {
		if a.hasEventInRange(code, start, asOf) {
			affected = append(affected, code)
		} else {
			out[code] = v * a.factor(code, asOf)
		}
	}
	if len(affected) == 0 {
		return out, nil
	}
	sort.Strings(affected)
	byCode, err := repo.DailyBarsRangeForCodes(ctx, affected, start, asOf)
	if err != nil {
		return nil, err
	}
	for _, code := range affected {
		type point struct {
			date      string
			high, low float64
			close     float64
		}
		pts := make([]point, 0, period+1)
		for _, b := range byCode[code] {
			if b.High <= 0 || b.Low <= 0 || b.Close <= 0 {
				continue
			}
			pts = append(pts, point{date: b.Date, high: b.High, low: b.Low, close: b.Close})
		}
		if len(pts) != period+1 {
			continue
		}
		sum := 0.0
		for i := 1; i < len(pts); i++ {
			prevClose := pts[i-1].close * a.factor(code, pts[i-1].date)
			high := pts[i].high * a.factor(code, pts[i].date)
			low := pts[i].low * a.factor(code, pts[i].date)
			tr := high - low
			if d := math.Abs(high - prevClose); d > tr {
				tr = d
			}
			if d := math.Abs(low - prevClose); d > tr {
				tr = d
			}
			sum += tr
		}
		out[code] = sum / float64(period)
	}
	return out, nil
}

func (a *priceAdjust) adjustMinuteBars(bars []model.MinuteBar, code, date string) []model.MinuteBar {
	if a == nil || len(bars) == 0 {
		return bars
	}
	f := a.factor(code, date)
	if f == 1 {
		return bars
	}
	out := make([]model.MinuteBar, len(bars))
	for i, b := range bars {
		b.Open *= f
		b.High *= f
		b.Low *= f
		b.Close *= f
		out[i] = b
	}
	return out
}
