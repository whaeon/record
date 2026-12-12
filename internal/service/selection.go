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
		}
	}

	secs, err := s.repo.Securities(ctx)
	if err != nil {
		return nil, err
	}
	for _, sec := range secs {
		if bar, ok := input.Bars[sec.Code]; ok {
			bar.Name = sec.Name
			bar.Board = sec.Board
			bar.ListDate = sec.ListDate
			bar.IsST = sec.IsST
			input.Bars[sec.Code] = bar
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

// ScreenStrategy computes picks for one strategy/date and returns the result
// with limit-up/failed counts among the picks. It does not write.
func ScreenStrategy(date string, st model.Strategy, input *SelectionInput) model.SelectionResult {
	res := model.SelectionResult{
		Date:         date,
		StrategyID:   st.ID,
		StrategyName: st.Name,
		Datasets:     input.Datasets,
	}
	for _, bar := range input.Bars {
		if !Screen(st.Params, bar) {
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

	input, err := s.LoadInput(ctx, req.Date)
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
		if werr := s.metrics.ReplacePicks(
			ctx, req.Date, st.ID, revisionID, string(paramsJSON),
			res.Picks, time.Now().UTC().Format(time.RFC3339),
		); werr != nil {
			return results, werr
		}
		results = append(results, res)
	}
	return results, nil
}

// Picks returns one strategy/date pick snapshot.
func (s *SelectionService) Picks(ctx context.Context, strategyID int64, date string) (model.SelectionPickList, error) {
	if _, err := parseSelectionDate(date); err != nil {
		return model.SelectionPickList{}, err
	}
	list, err := s.metrics.Picks(ctx, strategyID, date)
	if errors.Is(err, sql.ErrNoRows) {
		return model.SelectionPickList{}, ErrNotFound
	}
	return list, err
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
