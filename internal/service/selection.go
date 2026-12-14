package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/whaeon/record/internal/calendar"
	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/repository"
)

// ErrNoSelectionData indicates the datasource lacks the data needed to compute
// picks for a date; nothing is written.
var ErrNoSelectionData = errors.New("no selection data for date")

// Errs around strategy targets.
var ErrNoActiveStrategies = errors.New("no active strategies")

// SelectionService turns read-only datasource rows plus structured strategy
// params into auto strategy_metrics. It never writes the datasource schema and
// never overwrites manual metrics.
type SelectionService struct {
	ds      *DatasourceService
	repo    *repository.DatasourceRepository
	metrics *repository.MetricRepository
}

func NewSelectionService(
	ds *DatasourceService,
	repo *repository.DatasourceRepository,
	metrics *repository.MetricRepository,
) *SelectionService {
	return &SelectionService{ds: ds, repo: repo, metrics: metrics}
}

// tenThousand is the divisor from yuan to 亿元 for free-float market cap.
const yi = 1e8

// Screen applies all ten conditions to one bar. amplitude is (high-low)/pre_close*100.
func Screen(p model.StrategyParams, b model.SelectionBar) bool {
	if b.PreClose <= 0 {
		return false
	}
	amplitude := (b.High - b.Low) / b.PreClose * 100
	// 1. amplitude range
	if p.AmplitudeMin != nil && amplitude < *p.AmplitudeMin {
		return false
	}
	if p.AmplitudeMax != nil && amplitude > *p.AmplitudeMax {
		return false
	}
	// 2. exclude ST
	if p.ExcludeST && b.IsST {
		return false
	}
	// 3. exclude new listings (no list_date data => cannot confirm; treat as not-new)
	if p.ExcludeNew && b.ListDate != "" {
		if days, err := daysBetween(b.ListDate, ""); err == nil && days >= 0 && days < 60 {
			return false
		}
	}
	// 4. main board only
	if p.MainBoardOnly && b.Board != "main" {
		return false
	}
	// 5. high > pre_close * ratio
	if p.HighOverPreClose != nil && b.High <= b.PreClose**p.HighOverPreClose {
		return false
	}
	// 6. open != limit price (limit price ~= pre_close * board limit ratio)
	if p.OpenNotLimit && limitRatio(b.Board) > 0 {
		limitPrice := roundToCent(b.PreClose * limitRatio(b.Board))
		if roundToCent(b.Open) >= limitPrice {
			return false
		}
	}
	// 7. free-float market cap range (亿元)
	if p.FreeFloatMktcapMin != nil || p.FreeFloatMktcapMax != nil {
		if b.FreeFloatMktcap == nil {
			return false
		}
		capYi := *b.FreeFloatMktcap / yi
		if p.FreeFloatMktcapMin != nil && capYi < *p.FreeFloatMktcapMin {
			return false
		}
		if p.FreeFloatMktcapMax != nil && capYi > *p.FreeFloatMktcapMax {
			return false
		}
	}
	// 8. consecutive board count < N (absent => 0)
	if p.MaxConsecutive != nil {
		consecutive := 0
		if b.ConsecutiveCount != nil {
			consecutive = *b.ConsecutiveCount
		}
		if consecutive >= *p.MaxConsecutive {
			return false
		}
	}
	// 9. pct change > threshold
	if p.MinPct != nil && b.PctChg <= *p.MinPct {
		return false
	}
	// 10. price ceiling
	if p.MaxPrice != nil && b.Close > *p.MaxPrice {
		return false
	}
	return true
}

// limitRatio returns the board's daily limit ratio (0 when unknown).
func limitRatio(board string) float64 {
	switch board {
	case "main":
		return 1.10
	case "gem", "star":
		return 1.20
	case "bse":
		return 1.30
	default:
		return 1.10
	}
}

func roundToCent(v float64) float64 {
	return float64(int64(v*100+0.5)) / 100
}

// daysBetween returns whole days from fromISO to toISO (toISO empty => today).
func daysBetween(fromISO, toISO string) (int, error) {
	from, err := time.Parse("2006-01-02", fromISO)
	if err != nil {
		return 0, err
	}
	var to time.Time
	if toISO == "" {
		to = time.Now().UTC()
	} else {
		to, err = time.Parse("2006-01-02", toISO)
		if err != nil {
			return 0, err
		}
	}
	return int(to.Sub(from).Hours() / 24), nil
}

// SelectionInput holds the assembled, date-scoped market data.
type SelectionInput struct {
	Bars     map[string]model.SelectionBar
	Datasets []model.DatasetVersion
}

// LoadInput assembles the joined market rows for a date. It requires daily_bars
// to be present (the primary dataset); missing optional datasets yield absent
// fields so corresponding conditions simply exclude those codes.
func (s *SelectionService) LoadInput(ctx context.Context, date string) (*SelectionInput, error) {
	return s.loadInput(ctx, date, []int{10})
}

// loadInput assembles one date's screening input, precomputing windowed ranges
// for the requested lookbacks.
func (s *SelectionService) loadInput(ctx context.Context, date string, windows []int) (*SelectionInput, error) {
	bars, err := s.repo.DailyBars(ctx, date)
	if err != nil {
		return nil, err
	}
	if len(bars) == 0 {
		return nil, ErrNoSelectionData
	}
	input := &SelectionInput{Bars: make(map[string]model.SelectionBar, len(bars))}
	for _, b := range bars {
		input.Bars[b.Code] = model.SelectionBar{
			Code:     b.Code,
			Open:     b.Open,
			High:     b.High,
			Low:      b.Low,
			Close:    b.Close,
			PreClose: b.PreClose,
			PctChg:   b.PctChg,
			Amount:   b.Amount,
			Turnover: b.Turnover,
		}
	}

	// Use the universe *as of that date*, not today's: a backtest over last
	// quarter must see the names, boards and ST flags those codes carried then,
	// and a since-delisted code must keep its attributes instead of losing them.
	// For today the as-of set equals the active set, so live selection is
	// unchanged.
	secs, err := s.repo.SecuritiesAsOf(ctx, date)
	if err != nil {
		return nil, err
	}
	if len(secs) == 0 {
		// Interval table empty (migration not run yet): fall back to the current
		// dimension so selection never breaks.
		secs, err = s.repo.Securities(ctx)
		if err != nil {
			return nil, err
		}
	}
	for _, sec := range secs {
		if bar, ok := input.Bars[sec.Code]; ok {
			bar.Name = sec.Name
			bar.Board = sec.Board
			bar.ListDate = sec.ListDate
			bar.IsST = sec.IsST
			if sec.ListDate != "" {
				if days, derr := daysBetween(sec.ListDate, date); derr == nil && days >= 0 {
					bar.ListDays = days
				}
			}
			if bar.PreClose > 0 {
				bar.HighRatio = bar.High / bar.PreClose
				bar.OpenPct = (bar.Open - bar.PreClose) / bar.PreClose * 100
				if up, _, ok := limitPrices(bar.PreClose, limitRatioOn(bar.Board, bar.IsST, date)); ok {
					bar.OpenLimit = bar.Open >= up-amountEpsilon
				}
			}
			input.Bars[sec.Code] = bar
		}
	}

	// Previous trading day's limit-ups feed the "昨日涨停" condition.
	if prev := previousTradingDay(date); prev != "" {
		if up, uerr := s.repo.LimitUpCodes(ctx, prev); uerr == nil {
			for code := range up {
				if bar, ok := input.Bars[code]; ok {
					bar.PrevLimitUp = true
					input.Bars[code] = bar
				}
			}
		}
	}

	limits, err := s.repo.LimitPool(ctx, date)
	if err != nil {
		return nil, err
	}
	for _, l := range limits {
		bar, ok := input.Bars[l.Code]
		if !ok {
			continue
		}
		switch l.Status {
		case "limit_up":
			bar.IsLimitUp = true
			bar.ConsecutiveCount = l.ConsecutiveCount
		case "failed":
			bar.IsFailedLimit = true
			bar.ConsecutiveCount = l.ConsecutiveCount
		case "limit_down":
			// limit-down rows share the dataset but carry no meaning for the
			// ten screening conditions; skip so they cannot set 连板数.
			continue
		}
		input.Bars[l.Code] = bar
	}

	if len(windows) > 0 {
		for _, w := range windows {
			if w < 1 {
				continue
			}
			start := nthTradingDayBack(date, w-1)
			if start == "" {
				continue
			}
			preDate := nthTradingDayBack(date, w)
			ranges, rerr := s.repo.WindowAggregates(ctx, start, preDate, date)
			if rerr != nil {
				return nil, rerr
			}
			for code, agg := range ranges {
				bar, ok := input.Bars[code]
				if !ok {
					continue
				}
				// A window computed from partially collected days is worse than
				// no value: reject it so the condition is marked missing instead
				// of silently screening on 3 of 10 days.
				if agg.Count != w || agg.Lo <= 0 {
					continue
				}
				if bar.WindowRange == nil {
					bar.WindowRange = map[int]float64{}
				}
				bar.WindowRange[w] = (agg.Hi - agg.Lo) / agg.Lo * 100
				if agg.PreClose != nil && *agg.PreClose > 0 {
					if bar.WindowAmplitude == nil {
						bar.WindowAmplitude = map[int]float64{}
					}
					bar.WindowAmplitude[w] = (agg.Hi - agg.Lo) / *agg.PreClose * 100
				}
				input.Bars[code] = bar
			}
		}
	}

	floats, err := s.repo.FreeFloats(ctx, date)
	if err != nil {
		return nil, err
	}
	for _, f := range floats {
		bar, ok := input.Bars[f.Code]
		if !ok || f.FreeFloatShares <= 0 {
			continue
		}
		// Change-point model: free-float shares are stored, market cap is
		// derived from the date's close (same 亿元 result as the old snapshot).
		mktcap := math.Round(float64(f.FreeFloatShares)*bar.Close*100) / 100
		bar.FreeFloatMktcap = &mktcap
		input.Bars[f.Code] = bar
	}

	for _, ds := range []string{"securities", "daily_bars", "limit_pool", "free_float"} {
		dv, err := s.repo.DatasetVersion(ctx, ds, date)
		if err != nil {
			return nil, err
		}
		input.Datasets = append(input.Datasets, dv)
	}
	return input, nil
}

// previousTradingDay returns the last trading day strictly before date.
func previousTradingDay(date string) string {
	d, err := time.Parse("2006-01-02", date)
	if err != nil {
		return ""
	}
	for i := 0; i < 30; i++ {
		d = d.AddDate(0, 0, -1)
		iso := d.Format("2006-01-02")
		if calendar.IsTradingDay(iso) {
			return iso
		}
	}
	return ""
}

// nthTradingDayBack returns the trading day n steps before date (0 = date).
func nthTradingDayBack(date string, n int) string {
	d, err := time.Parse("2006-01-02", date)
	if err != nil {
		return ""
	}
	count := 0
	for i := 0; i < 400; i++ {
		iso := d.Format("2006-01-02")
		if calendar.IsTradingDay(iso) {
			if count == n {
				return iso
			}
			count++
		}
		d = d.AddDate(0, 0, -1)
	}
	return ""
}

// irOf returns a strategy's executable IR, compiling legacy params when the
// stored IR is absent or invalid.
func irOf(st model.Strategy) model.StrategyIR {
	ir := st.IR
	if ir.Version == 0 {
		ir.Version = model.IRVersion
	}
	if ir.Logic == "" {
		ir.Logic = "and"
	}
	if len(ir.Conditions) == 0 || model.ValidateIR(ir) != nil {
		return model.CompileIR(st.Params)
	}
	return ir
}

// MatchIR evaluates an IR tree against one stock's daily values.
func MatchIR(ir model.StrategyIR, b model.SelectionBar) bool {
	ok, _ := EvaluateIR(ir, b)
	return ok
}

// evaluateFunnel counts, for every condition in order, how many stocks pass
// that condition and all previous ones. The last step equals the final pick
// count; earlier steps show "非ST 4078只" style context.
func evaluateFunnel(ir model.StrategyIR, bars map[string]model.SelectionBar) []model.FunnelStep {
	if len(ir.Conditions) == 0 {
		return []model.FunnelStep{}
	}
	steps := make([]model.FunnelStep, len(ir.Conditions))
	for i, c := range ir.Conditions {
		steps[i] = model.FunnelStep{Field: c.Field, Op: c.Op, Window: c.Window, Value: c.Value}
	}
	for _, bar := range bars {
		pass := true
		for i, c := range ir.Conditions {
			if pass {
				pass = evaluateCondition(c, bar).Pass
			}
			if pass {
				steps[i].Count++
			}
		}
	}
	return steps
}

// EvaluateIR returns the overall decision plus per-condition evidence. A
// condition whose input is unavailable (e.g. no free-float row) fails and is
// marked Missing rather than silently passing.
func EvaluateIR(ir model.StrategyIR, b model.SelectionBar) (bool, []model.ConditionResult) {
	results := make([]model.ConditionResult, 0, len(ir.Conditions))
	if len(ir.Conditions) == 0 {
		return false, results
	}
	logic := ir.Logic
	if logic == "" {
		logic = "and"
	}
	allPass, anyPass := true, false
	for _, c := range ir.Conditions {
		res := evaluateCondition(c, b)
		results = append(results, res)
		if res.Pass {
			anyPass = true
		} else {
			allPass = false
		}
	}
	if logic == "or" {
		return anyPass, results
	}
	return allPass, results
}

func evaluateCondition(c model.StrategyCondition, b model.SelectionBar) model.ConditionResult {
	res := model.ConditionResult{Field: c.Field, Op: c.Op, Window: c.Window, Value: c.Value}
	switch model.FieldKind(c.Field) {
	case "number":
		var v float64
		var ok bool
		switch c.Field {
		case model.FieldWindowRangePct:
			v, ok = windowRange(b, c.Window)
		case model.FieldWindowAmplitudePct:
			v, ok = windowAmplitude(b, c.Window)
		default:
			v, ok = barNumber(c.Field, b)
		}
		if !ok {
			res.Missing = true
			return res
		}
		res.Actual = v
		res.Pass = compareNumber(v, c)
	case "bool":
		v, ok := barBool(c.Field, b)
		if !ok {
			res.Missing = true
			return res
		}
		res.Actual = v
		want, ok := c.Value.(bool)
		if !ok {
			return res
		}
		if c.Op == "neq" {
			res.Pass = v != want
		} else {
			res.Pass = v == want
		}
	case "board":
		res.Actual = b.Board
		if c.Op == "in" {
			list, ok := stringList(c.Value)
			if !ok {
				return res
			}
			for _, item := range list {
				if item == b.Board {
					res.Pass = true
					break
				}
			}
			return res
		}
		want, ok := c.Value.(string)
		if !ok {
			return res
		}
		if c.Op == "neq" {
			res.Pass = b.Board != want
		} else {
			res.Pass = b.Board == want
		}
	default:
		res.Missing = true
	}
	return res
}

func barNumber(field string, b model.SelectionBar) (float64, bool) {
	switch field {
	case model.FieldPctChg:
		return b.PctChg, true
	case model.FieldAmplitude:
		if b.PreClose <= 0 {
			return 0, false
		}
		return (b.High - b.Low) / b.PreClose * 100, true
	case model.FieldOpenPct:
		return b.OpenPct, true
	case model.FieldHighRatio:
		return b.HighRatio, true
	case model.FieldClose:
		return b.Close, true
	case model.FieldFreeFloatCap:
		if b.FreeFloatMktcap == nil {
			return 0, false
		}
		return *b.FreeFloatMktcap / yi, true
	case model.FieldConsecutive:
		return float64(derefInt(b.ConsecutiveCount)), true
	case model.FieldListDays:
		return float64(b.ListDays), b.ListDate != ""
	}
	return 0, false
}

// windowRange returns the precomputed amplitude for a lookback.
func windowRange(b model.SelectionBar, window int) (float64, bool) {
	if b.WindowRange == nil {
		return 0, false
	}
	v, ok := b.WindowRange[window]
	return v, ok
}

func windowAmplitude(b model.SelectionBar, window int) (float64, bool) {
	if b.WindowAmplitude == nil {
		return 0, false
	}
	v, ok := b.WindowAmplitude[window]
	return v, ok
}

func barBool(field string, b model.SelectionBar) (bool, bool) {
	switch field {
	case model.FieldPrevLimitUp:
		return b.PrevLimitUp, true
	case model.FieldIsST:
		return b.IsST, true
	case model.FieldOpenLimit:
		return b.OpenLimit, true
	}
	return false, false
}

func compareNumber(v float64, c model.StrategyCondition) bool {
	switch c.Op {
	case "between":
		pair, ok := numberPair(c.Value)
		if !ok {
			return false
		}
		return v >= pair[0] && v <= pair[1]
	}
	want, ok := toFloatAny(c.Value)
	if !ok {
		return false
	}
	switch c.Op {
	case "gt":
		return v > want
	case "gte":
		return v >= want
	case "lt":
		return v < want
	case "lte":
		return v <= want
	case "eq":
		return v == want
	case "neq":
		return v != want
	}
	return false
}

func toFloatAny(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	}
	return 0, false
}

func numberPair(v any) ([2]float64, bool) {
	list, ok := v.([]any)
	if !ok || len(list) != 2 {
		return [2]float64{}, false
	}
	a, ok1 := toFloatAny(list[0])
	b, ok2 := toFloatAny(list[1])
	if !ok1 || !ok2 {
		return [2]float64{}, false
	}
	return [2]float64{a, b}, true
}

func stringList(v any) ([]string, bool) {
	list, ok := v.([]any)
	if !ok {
		if list2, ok2 := v.([]string); ok2 {
			return list2, true
		}
		return nil, false
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		s, ok := item.(string)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

// ScreenStrategy computes picks for one strategy/date and returns the result
// with limit-up/failed counts among the picks. It does not write.
func ScreenStrategy(date string, st model.Strategy, input *SelectionInput) model.SelectionResult {
	res := model.SelectionResult{
		Date:         date,
		StrategyID:   st.ID,
		StrategyName: st.Name,
		Datasets:     input.Datasets,
	}
	ir := irOf(st)
	res.Funnel = evaluateFunnel(ir, input.Bars)
	for _, bar := range input.Bars {
		ok, evidence := EvaluateIR(ir, bar)
		if !ok {
			continue
		}
		pick := model.Pick{
			Code:             bar.Code,
			Name:             bar.Name,
			Board:            bar.Board,
			Close:            bar.Close,
			PctChg:           bar.PctChg,
			Amplitude:        amplitudeOf(bar),
			ConsecutiveCount: derefInt(bar.ConsecutiveCount),
			IsLimitUp:        bar.IsLimitUp,
			IsFailedLimit:    bar.IsFailedLimit,
			Evidence:         evidence,
		}
		if bar.FreeFloatMktcap != nil {
			pick.FreeFloatMktcap = *bar.FreeFloatMktcap / yi
		}
		res.Picks = append(res.Picks, pick)
		if bar.IsLimitUp {
			res.LimitUpCount++
		}
		if bar.IsFailedLimit {
			res.FailedLimitCount++
		}
	}
	res.TotalPicks = len(res.Picks)
	res.Status = "computed"
	return res
}

func amplitudeOf(b model.SelectionBar) float64 {
	if b.PreClose <= 0 {
		return 0
	}
	return (b.High - b.Low) / b.PreClose * 100
}

func derefInt(v *int) int {
	if v == nil {
		return 0
	}
	return *v
}

// AutoMetricsRequest declares what to compute.
type AutoMetricsRequest struct {
	Date        string
	StrategyIDs []int64 // empty = all active strategies
}

// RunAutoMetrics screens all target strategies for a date and persists results
// as source='auto' metrics, preserving manual rows. It is idempotent.
func (s *SelectionService) RunAutoMetrics(ctx context.Context, req AutoMetricsRequest, listStrategies func(context.Context) ([]model.Strategy, error)) ([]model.SelectionResult, error) {
	if !s.ds.Enabled() {
		return nil, ErrDatasourceUnavailable
	}
	date, derr := parseSelectionDate(req.Date)
	if derr != nil {
		return nil, derr
	}
	req.Date = date
	strategies, err := listStrategies(ctx)
	if err != nil {
		return nil, err
	}
	var targets []model.Strategy
	if len(req.StrategyIDs) > 0 {
		ids := make(map[int64]bool, len(req.StrategyIDs))
		for _, id := range req.StrategyIDs {
			ids[id] = true
		}
		for _, st := range strategies {
			if ids[st.ID] {
				targets = append(targets, st)
			}
		}
	} else {
		for _, st := range strategies {
			if st.IsActive {
				targets = append(targets, st)
			}
		}
	}
	if len(targets) == 0 {
		return nil, ErrNoActiveStrategies
	}

	windows := map[int]bool{}
	for _, st := range targets {
		for _, c := range irOf(st).Conditions {
			if c.Window > 0 {
				windows[c.Window] = true
			}
		}
	}
	windowList := make([]int, 0, len(windows))
	for w := range windows {
		windowList = append(windowList, w)
	}
	input, err := s.loadInput(ctx, req.Date, windowList)
	if err != nil {
		return nil, err
	}

	results := make([]model.SelectionResult, 0, len(targets))
	for _, st := range targets {
		res := ScreenStrategy(req.Date, st, input)
		metric := &model.StrategyMetric{
			Date:             req.Date,
			StrategyID:       st.ID,
			StrategyName:     st.Name,
			TotalPicks:       res.TotalPicks,
			LimitUpCount:     res.LimitUpCount,
			FailedLimitCount: res.FailedLimitCount,
		}
		provenance := buildProvenance(st, input.Datasets)
		action, uerr := s.metrics.UpsertAuto(ctx, metric, provenance)
		if uerr != nil {
			return results, uerr
		}
		switch action {
		case "kept_manual":
			res.Status = "kept_manual"
			res.Message = "existing manual metric preserved"
		case "inserted", "updated":
			res.Status = "written"
		}
		// Persist the pick snapshot for this strategy/date. Rerunning the date
		// replaces it; other dates are untouched.
		revisionID, rerr := s.metrics.LatestRevisionID(ctx, st.ID)
		if rerr != nil {
			return results, rerr
		}
		paramsJSON, perr := json.Marshal(st.Params)
		if perr != nil {
			return results, perr
		}
		ir := irOf(st)
		irJSON, ierr := json.Marshal(ir)
		if ierr != nil {
			return results, ierr
		}
		funnelJSON, ferr := json.Marshal(res.Funnel)
		if ferr != nil {
			return results, ferr
		}
		now := time.Now().UTC().Format(time.RFC3339)
		if werr := s.metrics.ReplacePicks(
			ctx, req.Date, st.ID, revisionID, string(paramsJSON), string(irJSON), ir.Version,
			res.Picks, now,
		); werr != nil {
			return results, werr
		}
		if werr := s.metrics.ReplaceFunnel(ctx, req.Date, st.ID, string(funnelJSON), ir.Version, now); werr != nil {
			return results, werr
		}
		results = append(results, res)
	}
	return results, nil
}

// Picks returns one strategy/date pick snapshot.
func (s *SelectionService) Picks(
	ctx context.Context, strategyID int64, date string, forwardDays int,
) (model.SelectionPickList, error) {
	if _, err := parseSelectionDate(date); err != nil {
		return model.SelectionPickList{}, err
	}
	list, err := s.metrics.Picks(ctx, strategyID, date)
	if errors.Is(err, sql.ErrNoRows) {
		return model.SelectionPickList{}, ErrNotFound
	}
	if err != nil {
		return list, err
	}
	if len(list.Picks) == 0 {
		return list, nil
	}
	// "后续表现": one column per trading day after the pick date.
	if forwardDays <= 0 {
		forwardDays = 3
	}
	if forwardDays > 5 {
		forwardDays = 5
	}
	dates := forwardTradingDays(date, forwardDays)
	if len(dates) == 0 {
		return list, nil
	}
	codes := make([]string, 0, len(list.Picks))
	for _, p := range list.Picks {
		codes = append(codes, p.Code)
	}
	byDate := make(map[string]map[string]repository.BarPoint, len(dates))
	for _, d := range dates {
		points, perr := s.repo.BarsForCodes(ctx, d, codes)
		if perr != nil {
			continue // a missing day only leaves its column empty
		}
		byDate[d] = points
	}
	kept := make([]string, 0, len(dates))
	for _, d := range dates {
		// Only show days that actually have quotes; an empty day would render a
		// column of dashes for every pick.
		if len(byDate[d]) > 0 {
			kept = append(kept, d)
		}
	}
	if len(kept) == 0 {
		return list, nil
	}
	list.ForwardDates = kept
	for i := range list.Picks {
		points := make([]model.PickForward, 0, len(kept))
		for _, d := range kept {
			if p, ok := byDate[d][list.Picks[i].Code]; ok {
				points = append(points, model.PickForward{Date: d, Close: p.Close, PctChg: p.PctChg})
			} else {
				points = append(points, model.PickForward{Date: d})
			}
		}
		list.Picks[i].Forward = points
	}
	return list, nil
}

// forwardTradingDays lists the next “days“ trading days strictly after date.
func forwardTradingDays(date string, days int) []string {
	out := make([]string, 0, days)
	cur := date
	for len(out) < days {
		cur = nextTradingDay(cur)
		if cur == "" {
			break
		}
		out = append(out, cur)
	}
	return out
}

// nextTradingDay returns the first trading day after date, or "" when the
// calendar runs out.
func nextTradingDay(date string) string {
	t, err := time.Parse("2006-01-02", date)
	if err != nil {
		return ""
	}
	for i := 1; i <= 15; i++ {
		iso := t.AddDate(0, 0, i).Format("2006-01-02")
		if calendar.IsTradingDay(iso) {
			return iso
		}
	}
	return ""
}

// Preview screens a date against an IR without writing anything.
func (s *SelectionService) Preview(ctx context.Context, date string, ir model.StrategyIR) (model.SelectionResult, error) {
	d, derr := parseSelectionDate(date)
	if derr != nil {
		return model.SelectionResult{}, derr
	}
	if err := model.ValidateIR(ir); err != nil {
		return model.SelectionResult{}, fmt.Errorf("%w: %v", ErrInvalidIR, err)
	}
	windows := map[int]bool{}
	for _, c := range ir.Conditions {
		if c.Window > 0 {
			windows[c.Window] = true
		}
	}
	windowList := make([]int, 0, len(windows))
	for w := range windows {
		windowList = append(windowList, w)
	}
	input, err := s.loadInput(ctx, d, windowList)
	if err != nil {
		return model.SelectionResult{}, err
	}
	st := model.Strategy{Name: "预览", IR: ir}
	res := ScreenStrategy(d, st, input)
	res.Status = "computed"
	return res, nil
}

// PickDays lists dates with pick snapshots for the history navigator.
func (s *SelectionService) PickDays(ctx context.Context, strategyID int64, from, to string) ([]model.SelectionPickDay, error) {
	for _, v := range []string{from, to} {
		if v == "" {
			continue
		}
		if _, err := parseSelectionDate(v); err != nil {
			return nil, err
		}
	}
	if _, err := s.metrics.Picks(ctx, strategyID, ""); errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	return s.metrics.PickDays(ctx, strategyID, from, to)
}

// buildProvenance encodes the strategy-params version (revision id fallback to
// strategy id) and the source dataset versions for traceability.
func buildProvenance(st model.Strategy, datasets []model.DatasetVersion) string {
	type dsRef struct {
		Name          string `json:"name"`
		SchemaVersion int    `json:"schema_version"`
		Rows          int    `json:"rows"`
	}
	refs := make([]dsRef, 0, len(datasets))
	for _, d := range datasets {
		refs = append(refs, dsRef{Name: d.Name, SchemaVersion: d.SchemaVersion, Rows: d.Rows})
	}
	payload := map[string]any{
		"strategy_id":      st.ID,
		"strategy_updated": st.UpdatedAt,
		"datasets":         refs,
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	return string(b)
}

// parseSelectionDate validates and normalizes a date argument.
func parseSelectionDate(date string) (string, error) {
	date = strings.TrimSpace(date)
	if date == "" {
		return "", fmt.Errorf("date is required")
	}
	if _, err := time.Parse("2006-01-02", date); err != nil {
		return "", ErrInvalidDate
	}
	return date, nil
}
