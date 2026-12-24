package repository

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"time"

	"github.com/whaeon/record/internal/calendar"
	"github.com/whaeon/record/internal/model"
)

// DatasourceRepository reads the datasource schema. It is strictly read-only:
// the datasource service owns writes; the main app only mirrors run records.
type DatasourceRepository struct {
	db *sql.DB
}

func NewDatasourceRepository(db *sql.DB) *DatasourceRepository {
	return &DatasourceRepository{db: db}
}

// RunFilter narrows a run listing. Empty fields are ignored.
type RunFilter struct {
	Dataset string
	Status  string
	From    string
	To      string
	Limit   int
}

const runColumns = `id, dataset, COALESCE(params,''), COALESCE(source,''), started_at,
	COALESCE(finished_at,''), status, rows_fetched, COALESCE(error_code,''),
	COALESCE(error_detail,''), COALESCE(attempts,''), COALESCE(raw_payload,'')`

func scanRun(scanner interface{ Scan(...any) error }) (model.FetchRun, error) {
	var run model.FetchRun
	err := scanner.Scan(
		&run.ID, &run.Dataset, &run.Params, &run.Source, &run.StartedAt,
		&run.FinishedAt, &run.Status, &run.RowsFetched, &run.ErrorCode,
		&run.ErrorDetail, &run.Attempts, &run.RawPayload,
	)
	return run, err
}

// ListRuns returns recent fetch runs, newest first. Filters by dataset, status
// and started_at date range (YYYY-MM-DD, inclusive).
func (r *DatasourceRepository) ListRuns(ctx context.Context, filter RunFilter) ([]model.FetchRun, error) {
	limit := filter.Limit
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	query := `SELECT ` + runColumns + ` FROM datasource.fetch_runs`
	args := make([]any, 0, 5)
	clauses := make([]string, 0, 3)
	if filter.Dataset != "" {
		args = append(args, filter.Dataset)
		clauses = append(clauses, fmt.Sprintf(`dataset = $%d`, len(args)))
	}
	if filter.Status != "" {
		args = append(args, filter.Status)
		clauses = append(clauses, fmt.Sprintf(`status = $%d`, len(args)))
	}
	if filter.From != "" {
		args = append(args, filter.From)
		clauses = append(clauses, fmt.Sprintf(`substr(started_at,1,10) >= $%d`, len(args)))
	}
	if filter.To != "" {
		args = append(args, filter.To)
		clauses = append(clauses, fmt.Sprintf(`substr(started_at,1,10) <= $%d`, len(args)))
	}
	if len(clauses) > 0 {
		query += ` WHERE ` + clauses[0]
		for _, c := range clauses[1:] {
			query += ` AND ` + c
		}
	}
	args = append(args, limit)
	query += fmt.Sprintf(` ORDER BY id DESC LIMIT $%d`, len(args))

	rows, err := q(ctx, r.db).QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]model.FetchRun, 0)
	for rows.Next() {
		run, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, run)
	}
	return list, rows.Err()
}

// GetRun returns a single run by id, or sql.ErrNoRows when missing.
func (r *DatasourceRepository) GetRun(ctx context.Context, id int64) (model.FetchRun, error) {
	query := `SELECT ` + runColumns + ` FROM datasource.fetch_runs WHERE id = $1`
	return scanRun(q(ctx, r.db).QueryRowContext(ctx, query, id))
}

// SecurityRow is a securities row needed for screening.
type SecurityRow struct {
	Code     string
	Name     string
	Board    string
	ListDate string
	IsST     bool
}

// BarRow is a daily_bars row needed for screening.
type BarRow struct {
	Date     string
	Code     string
	Open     float64
	High     float64
	Low      float64
	Close    float64
	PreClose float64
	PctChg   float64
	Volume   float64
	Amount   float64
	Turnover *float64
}

// CorporateActionRow is one ex-rights/ex-dividend event plus the raw close of
// the trading day immediately before it (needed to derive its adjustment ratio).
type CorporateActionRow struct {
	Date           string
	Code           string
	CashDividend   float64
	BonusShares    float64
	TransferShares float64
	PrevClose      *float64
}

// CorporateActionsUpTo returns corporate-action events whose ex-date is on or
// before “to“, ordered by code/date. PrevClose is read from the prior raw
// daily bar; when absent the event cannot produce a valid adjustment ratio.
func (r *DatasourceRepository) CorporateActionsUpTo(ctx context.Context, to string) ([]CorporateActionRow, error) {
	if to == "" {
		to = "9999-12-31"
	}
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT ca.date, ca.code, ca.cash_dividend, ca.bonus_shares, ca.transfer_shares, pc.close
		 FROM datasource.corporate_actions ca
		 LEFT JOIN LATERAL (
		   SELECT close FROM datasource.daily_bars b
		   WHERE b.code = ca.code AND b.date < ca.date
		   ORDER BY b.date DESC LIMIT 1
		 ) pc ON TRUE
		 WHERE ca.date <= $1
		 ORDER BY ca.code, ca.date`, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]CorporateActionRow, 0, 256)
	for rows.Next() {
		var a CorporateActionRow
		var prev sql.NullFloat64
		if err := rows.Scan(&a.Date, &a.Code, &a.CashDividend, &a.BonusShares, &a.TransferShares, &prev); err != nil {
			return nil, err
		}
		if prev.Valid {
			v := prev.Float64
			a.PrevClose = &v
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// DailyBarsRangeForCodes returns raw daily bars for selected codes in an
// inclusive date range grouped by code (ascending date).
func (r *DatasourceRepository) DailyBarsRangeForCodes(ctx context.Context, codes []string, from, to string) (map[string][]BarRow, error) {
	out := make(map[string][]BarRow, len(codes))
	if len(codes) == 0 {
		return out, nil
	}
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT code, date, open, high, low, close, pre_close, pct_chg, volume, amount, turnover
		 FROM datasource.daily_bars
		 WHERE code = ANY($1) AND date >= $2 AND date <= $3
		 ORDER BY code, date`, codes, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var b BarRow
		var turnover sql.NullFloat64
		if err := rows.Scan(&b.Code, &b.Date, &b.Open, &b.High, &b.Low, &b.Close,
			&b.PreClose, &b.PctChg, &b.Volume, &b.Amount, &turnover); err != nil {
			return nil, err
		}
		if turnover.Valid {
			v := turnover.Float64
			b.Turnover = &v
		}
		out[b.Code] = append(out[b.Code], b)
	}
	return out, rows.Err()
}

// LimitRow is a limit_pool row.
// LimitReasonRow is the upstream limit-up/down reason for one code on a date.
type LimitReasonRow struct {
	Code      string
	Reason    string
	LimitType string
}

type LimitRow struct {
	Code             string
	Status           string
	ConsecutiveCount *int
	Industry         string
}

// FloatRow is the latest free_float change point for a code as of a date.
type FloatRow struct {
	Code            string
	EffectiveDate   string
	FreeFloatShares int64
	TotalShares     *int64
}

// LimitEventRow is a limit-up/limit-down pool row used by windowed history checks.
type LimitEventRow struct {
	Date             string
	Code             string
	Status           string
	ConsecutiveCount *int
}

// Securities returns the active universe (retired codes are kept for history
// but excluded from selection and backfill planning).
func (r *DatasourceRepository) Securities(ctx context.Context) ([]SecurityRow, error) {
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT code, name, board, COALESCE(list_date,''), is_st FROM datasource.securities
		 WHERE retired_date IS NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := make([]SecurityRow, 0, 6000)
	for rows.Next() {
		var s SecurityRow
		if err := rows.Scan(&s.Code, &s.Name, &s.Board, &s.ListDate, &s.IsST); err != nil {
			return nil, err
		}
		list = append(list, s)
	}
	return list, rows.Err()
}

// MembershipCountsAsOf returns the number of stocks in the as-of universe for
// each requested date. Dates before the interval table's coverage naturally
// yield 0; callers fall back to the active count in that case.
func (r *DatasourceRepository) MembershipCountsAsOf(ctx context.Context, dates []string) (map[string]int, error) {
	out := make(map[string]int, len(dates))
	if len(dates) == 0 {
		return out, nil
	}
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT d, COUNT(m.code)
		 FROM unnest($1::text[]) AS d
		 LEFT JOIN datasource.securities_memberships m
		   ON m.valid_from <= d AND (m.valid_to IS NULL OR m.valid_to > d)
		 GROUP BY d`, dates)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var date string
		var n int
		if err := rows.Scan(&date, &n); err != nil {
			return nil, err
		}
		out[date] = n
	}
	return out, rows.Err()
}

// SecuritiesAsOf returns the universe as it stood on “date“, with the
// attributes it carried then (name/board/list_date/ST). It reads the interval
// table, so a code that has since been renamed, re-boarded or delisted still
// answers with its historical values instead of vanishing from the screen.
func (r *DatasourceRepository) SecuritiesAsOf(ctx context.Context, date string) ([]SecurityRow, error) {
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT code, name, board, COALESCE(list_date,''), is_st
		 FROM datasource.securities_memberships
		 WHERE valid_from <= $1 AND (valid_to IS NULL OR valid_to > $1)
		 ORDER BY code`, date)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := make([]SecurityRow, 0, 6000)
	for rows.Next() {
		var s SecurityRow
		if err := rows.Scan(&s.Code, &s.Name, &s.Board, &s.ListDate, &s.IsST); err != nil {
			return nil, err
		}
		list = append(list, s)
	}
	return list, rows.Err()
}

// BarPoint is one code's quote on one date.
type BarPoint struct {
	Close  float64
	PctChg float64
}

// BarsForCodes returns close/pct_chg for a set of codes on one date. Used to
// show a pick's performance on an arbitrary comparison date.
func (r *DatasourceRepository) BarsForCodes(ctx context.Context, date string, codes []string) (map[string]BarPoint, error) {
	out := map[string]BarPoint{}
	if len(codes) == 0 {
		return out, nil
	}
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT code, close, pct_chg FROM datasource.daily_bars
		 WHERE date = $1 AND code = ANY($2)`, date, codes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var code string
		var p BarPoint
		if err := rows.Scan(&code, &p.Close, &p.PctChg); err != nil {
			return nil, err
		}
		out[code] = p
	}
	return out, rows.Err()
}

// BarsByCode returns one code's daily bars in ascending date order, optionally
// bounded by from/to (empty means unbounded). limit caps the newest N bars so a
// long history cannot flood the chart.
func (r *DatasourceRepository) BarsByCode(ctx context.Context, code, from, to string, limit int) ([]model.StockBar, error) {
	if limit <= 0 || limit > 2000 {
		limit = 1000
	}
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT date, open, high, low, close, pre_close, pct_chg, volume, amount, turnover
		 FROM (
			SELECT date, open, high, low, close, pre_close, pct_chg, volume, amount, turnover
			FROM datasource.daily_bars
			WHERE code = $1 AND ($2 = '' OR date >= $2) AND ($3 = '' OR date <= $3)
			ORDER BY date DESC
			LIMIT $4
		 ) t
		 ORDER BY date ASC`, code, from, to, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []model.StockBar{}
	for rows.Next() {
		var b model.StockBar
		var turnover sql.NullFloat64
		if err := rows.Scan(&b.Date, &b.Open, &b.High, &b.Low, &b.Close, &b.PreClose,
			&b.PctChg, &b.Volume, &b.Amount, &turnover); err != nil {
			return nil, err
		}
		if turnover.Valid {
			t := turnover.Float64
			b.Turnover = &t
		}
		list = append(list, b)
	}
	return list, rows.Err()
}

// WindowAgg is one code's aggregate over a trading-day window. Count is the
// number of bars found in the window; callers use it to reject incomplete
// windows instead of computing a range from partial data.
type WindowAgg struct {
	Hi, Lo   float64
	Count    int
	PreClose *float64
}

// WindowAggregates aggregates high/low over [from,to] per code and attaches the
// close of the trading day before the window (preDate), which is the denominator
// of the 同花顺-style 区间振幅.
func (r *DatasourceRepository) WindowAggregates(ctx context.Context, from, preDate, to string) (map[string]WindowAgg, error) {
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT b.code, MAX(b.high), MIN(b.low), COUNT(*), MAX(pc.close)
		 FROM datasource.daily_bars b
		 LEFT JOIN datasource.daily_bars pc ON pc.code = b.code AND pc.date = $2
		 WHERE b.date >= $1 AND b.date <= $3 AND b.low > 0
		 GROUP BY b.code`, from, preDate, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]WindowAgg{}
	for rows.Next() {
		var code string
		var agg WindowAgg
		var pre sql.NullFloat64
		if err := rows.Scan(&code, &agg.Hi, &agg.Lo, &agg.Count, &pre); err != nil {
			return nil, err
		}
		if pre.Valid {
			v := pre.Float64
			agg.PreClose = &v
		}
		out[code] = agg
	}
	return out, rows.Err()
}

// MAWindowRange describes one moving-average lookback calculation for a date.
// BaseStart..PrevDate is the last N-1 closing-price window used for today's
// dynamic MA; PrevStart..PrevDate is the last N closes used for yesterday's
// completed MA (needed by cross checks).
type MAWindowRange struct {
	Window    int
	BaseStart string
	PrevStart string
	PrevDate  string
}

// MASnapshots computes moving-average prior-close bases for all requested
// windows in one scan over the deepest lookback window. A code/window entry is
// returned only when the last N-1 closes are complete; HasPrev is set when the
// last N closes are complete.
func (r *DatasourceRepository) MASnapshots(ctx context.Context, ranges []MAWindowRange) (map[int]map[string]model.MASnapshot, error) {
	out := make(map[int]map[string]model.MASnapshot, len(ranges))
	var args []any
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	cols := make([]string, 0, 1+len(ranges)*4)
	cols = append(cols, "code")
	prevDateArg := ""
	if len(ranges) == 0 {
		return out, nil
	}
	minStart := "9999-12-31"
	for _, rg := range ranges {
		out[rg.Window] = map[string]model.MASnapshot{}
		if rg.PrevDate != "" && (prevDateArg == "" || rg.PrevDate != prevDateArg) {
			prevDateArg = rg.PrevDate
		}
		if rg.PrevStart != "" && rg.PrevStart < minStart {
			minStart = rg.PrevStart
		}
	}
	if prevDateArg == "" || minStart == "9999-12-31" {
		return out, nil
	}
	dateArg := addArg(prevDateArg)
	for _, rg := range ranges {
		baseStartArg := addArg(rg.BaseStart)
		prevStartArg := addArg(rg.PrevStart)
		cols = append(cols,
			fmt.Sprintf("SUM(close) FILTER (WHERE date >= %s AND date <= %s)", baseStartArg, dateArg),
			fmt.Sprintf("COUNT(close) FILTER (WHERE date >= %s AND date <= %s)", baseStartArg, dateArg),
			fmt.Sprintf("SUM(close) FILTER (WHERE date >= %s AND date <= %s)", prevStartArg, dateArg),
			fmt.Sprintf("COUNT(close) FILTER (WHERE date >= %s AND date <= %s)", prevStartArg, dateArg),
		)
	}
	startArg := addArg(minStart)
	query := "SELECT " + joinStrings(cols, ", ") + " FROM datasource.daily_bars WHERE date >= " + startArg + " AND date <= " + dateArg + " GROUP BY code"
	rows, err := q(ctx, r.db).QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var code string
		sums := make([]sql.NullFloat64, len(ranges)*2)
		counts := make([]sql.NullInt64, len(ranges)*2)
		dest := make([]any, 0, 1+len(ranges)*4)
		dest = append(dest, &code)
		for i := range ranges {
			dest = append(dest, &sums[2*i], &counts[2*i], &sums[2*i+1], &counts[2*i+1])
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		for i, rg := range ranges {
			baseSum, baseCount := sums[2*i], counts[2*i]
			prevSum, prevCount := sums[2*i+1], counts[2*i+1]
			if !baseCount.Valid || baseCount.Int64 != int64(rg.Window-1) {
				continue
			}
			if rg.Window > 1 && !baseSum.Valid {
				continue
			}
			snap := model.MASnapshot{BaseSum: baseSum.Float64}
			if prevCount.Valid && prevCount.Int64 == int64(rg.Window) && prevSum.Valid {
				snap.PrevMA = prevSum.Float64 / float64(rg.Window)
				snap.HasPrev = true
			}
			out[rg.Window][code] = snap
		}
	}
	return out, rows.Err()
}

func joinStrings(items []string, sep string) string {
	if len(items) == 0 {
		return ""
	}
	res := items[0]
	for _, item := range items[1:] {
		res += sep + item
	}
	return res
}

// DailyBars returns all bars for a date.
func (r *DatasourceRepository) DailyBars(ctx context.Context, date string) ([]BarRow, error) {
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT code, open, high, low, close, pre_close, pct_chg, volume, amount, turnover
		 FROM datasource.daily_bars WHERE date = $1`, date)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := make([]BarRow, 0, 6000)
	for rows.Next() {
		var b BarRow
		if err := rows.Scan(&b.Code, &b.Open, &b.High, &b.Low, &b.Close, &b.PreClose, &b.PctChg, &b.Volume, &b.Amount, &b.Turnover); err != nil {
			return nil, err
		}
		b.Date = date
		list = append(list, b)
	}
	return list, rows.Err()
}

// MinuteBars returns one code's minute bars for a date, ordered by ts. The
// Asia/Shanghai timestamp range is deliberate: minute_bars is a TimescaleDB
// hypertable partitioned on ts, and adding the local-day bounds lets the planner
// prune chunks instead of scanning the whole table for a date/code pair.
func (r *DatasourceRepository) MinuteBars(ctx context.Context, date, code string) ([]model.MinuteBar, error) {
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT to_char(ts AT TIME ZONE 'Asia/Shanghai', 'HH24:MI'),
		        open, high, low, close, volume, amount
		 FROM datasource.minute_bars
		 WHERE date = $1 AND code = $2
		   AND ts >= ($1::date::timestamp AT TIME ZONE 'Asia/Shanghai')
		   AND ts < (($1::date + 1)::timestamp AT TIME ZONE 'Asia/Shanghai')
		 ORDER BY ts`, date, code)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.MinuteBar, 0, 240)
	for rows.Next() {
		var b model.MinuteBar
		var amount sql.NullFloat64
		if err := rows.Scan(&b.TS, &b.Open, &b.High, &b.Low, &b.Close, &b.Volume, &amount); err != nil {
			return nil, err
		}
		if amount.Valid {
			v := amount.Float64
			b.Amount = &v
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// MinuteBarsForCodes returns minute bars for the requested codes on one date,
// grouped by code. Backtests call it once per day for the day's hit pool and
// held positions so the cohort costs one chunk-pruned query instead of one
// round trip per code.
func (r *DatasourceRepository) MinuteBarsForCodes(ctx context.Context, date string, codes []string) (map[string][]model.MinuteBar, error) {
	out := make(map[string][]model.MinuteBar, len(codes))
	for _, code := range codes {
		out[code] = []model.MinuteBar{}
	}
	if len(codes) == 0 {
		return out, nil
	}
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT code, to_char(ts AT TIME ZONE 'Asia/Shanghai', 'HH24:MI'),
		        open, high, low, close, volume, amount
		 FROM datasource.minute_bars
		 WHERE date = $1 AND code = ANY($2)
		   AND ts >= ($1::date::timestamp AT TIME ZONE 'Asia/Shanghai')
		   AND ts < (($1::date + 1)::timestamp AT TIME ZONE 'Asia/Shanghai')
		 ORDER BY code, ts`, date, codes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var code string
		var b model.MinuteBar
		var amount sql.NullFloat64
		if err := rows.Scan(&code, &b.TS, &b.Open, &b.High, &b.Low, &b.Close, &b.Volume, &amount); err != nil {
			return nil, err
		}
		if amount.Valid {
			v := amount.Float64
			b.Amount = &v
		}
		out[code] = append(out[code], b)
	}
	return out, rows.Err()
}

// DailyBarsFetchedAt returns the latest fetch time of a day's daily bars.
func (r *DatasourceRepository) DailyBarsFetchedAt(ctx context.Context, date string) (string, error) {
	var ts sql.NullString
	err := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT MAX(fetched_at) FROM datasource.daily_bars WHERE date = $1`, date).Scan(&ts)
	if err != nil || !ts.Valid {
		return "", err
	}
	return ts.String, nil
}

// LimitPoolFetchedAt returns the latest fetch time of a day's limit pool.
func (r *DatasourceRepository) LimitPoolFetchedAt(ctx context.Context, date string) (string, error) {
	var ts sql.NullString
	err := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT MAX(fetched_at) FROM datasource.limit_pool WHERE date = $1`, date).Scan(&ts)
	if err != nil || !ts.Valid {
		return "", err
	}
	return ts.String, nil
}

// LimitPool returns all limit_pool rows for a date.
func (r *DatasourceRepository) LimitPool(ctx context.Context, date string) ([]LimitRow, error) {
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT lp.code, lp.status, lp.consecutive_count,
		        COALESCE(NULLIF(lp.industry, ''), si.industry, '')
		 FROM datasource.limit_pool lp
		 LEFT JOIN datasource.securities_industry si ON si.code = lp.code
		 WHERE lp.date = $1`, date)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := make([]LimitRow, 0, 256)
	for rows.Next() {
		var l LimitRow
		if err := rows.Scan(&l.Code, &l.Status, &l.ConsecutiveCount, &l.Industry); err != nil {
			return nil, err
		}
		list = append(list, l)
	}
	return list, rows.Err()
}

// LimitReasons returns the day's upstream limit reasons keyed by code. Days
// without reason data (or collections where the upstream has none) yield an
// empty map, never an error.
func (r *DatasourceRepository) LimitReasons(ctx context.Context, date string) (map[string]LimitReasonRow, error) {
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT code, COALESCE(reason,''), COALESCE(limit_type,'')
		 FROM datasource.limit_reason WHERE date = $1`, date)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]LimitReasonRow, 64)
	for rows.Next() {
		var row LimitReasonRow
		if err := rows.Scan(&row.Code, &row.Reason, &row.LimitType); err != nil {
			return nil, err
		}
		out[row.Code] = row
	}
	return out, rows.Err()
}

// FreeFloats returns each code's latest free-float change point effective on or
// before the given date. Free-float shares only; market cap and free-float
// turnover are derived from the date's close/volume by the caller.
func (r *DatasourceRepository) FreeFloats(ctx context.Context, date string) ([]FloatRow, error) {
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT DISTINCT ON (code) code, effective_date, free_float_shares, total_shares
		 FROM datasource.free_float
		 WHERE effective_date <= $1
		 ORDER BY code, effective_date DESC`, date)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := make([]FloatRow, 0, 6000)
	for rows.Next() {
		var f FloatRow
		var total sql.NullInt64
		if err := rows.Scan(&f.Code, &f.EffectiveDate, &f.FreeFloatShares, &total); err != nil {
			return nil, err
		}
		if total.Valid {
			v := total.Int64
			f.TotalShares = &v
		}
		list = append(list, f)
	}
	return list, rows.Err()
}

// DatasetFetched reports whether a successful collection record exists for the
// dataset on the given date. Dated datasets match the run's “date“ parameter;
// snapshots (e.g. securities) match any successful run because they carry no
// date. The params column is TEXT, so the JSON cast is guarded.
func (r *DatasourceRepository) DatasetFetched(ctx context.Context, dataset, date string, snapshot bool) (bool, error) {
	var exists bool
	if snapshot {
		err := q(ctx, r.db).QueryRowContext(ctx,
			`SELECT EXISTS(
				SELECT 1 FROM datasource.fetch_runs
				WHERE dataset = $1 AND status = 'success'
			)`, dataset).Scan(&exists)
		return exists, err
	}
	err := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT EXISTS(
			SELECT 1 FROM datasource.fetch_runs
			WHERE dataset = $1 AND status = 'success'
			  AND CASE WHEN params ~ '^\s*\{'
			           THEN params::jsonb ->> 'date'
			           ELSE NULL END = $2
		)`, dataset, date).Scan(&exists)
	return exists, err
}

// DatasetDayStats aggregates the coverage ledger per dataset.
type DatasetDayStats struct {
	Dataset            string
	LatestDate         string
	LatestRows         int
	EarliestDate       string
	Days               int
	NoDataDays         int
	LastSuccessAt      string
	LastAttemptAt      string
	UnresolvedFailed   int
	ExpiredFailed      int
	AcknowledgedFailed int
	LastErrorDate      string
	LastErrorCode      string
	LastErrorAttemptAt string
}

// DatasetDayStats returns one aggregate row per dataset that has any ledger
// entry. Latest/earliest/days/last_success_at only count days that actually
// hold data (success); no_data days (outside the upstream window) are counted
// separately so coverage can tell "source has nothing" from "never collected".
// Failure counts only cover status='failed': unresolved means not acknowledged
// by a human, and expired means its date is older than cutoff (so it no longer
// drives coverage status). last_error_* describe the most recent unresolved
// failure within the window, not the latest attempt of any status.
func (r *DatasourceRepository) DatasetDayStats(ctx context.Context, cutoff string) ([]DatasetDayStats, error) {
	query := `
		WITH success AS (
			SELECT dataset,
			       MAX(date) AS latest_date,
			       MIN(date) AS earliest_date,
			       COUNT(*) AS days,
			       MAX(fetched_at) AS last_success_at
			FROM datasource.dataset_days
			WHERE status = 'success'
			GROUP BY dataset
		), nodata AS (
			SELECT dataset, COUNT(*) AS no_data_days
			FROM datasource.dataset_days
			WHERE status = 'no_data'
			GROUP BY dataset
		), failed AS (
			SELECT dataset,
			       COUNT(*) FILTER (WHERE acknowledged_at IS NULL) AS unresolved_failed,
			       COUNT(*) FILTER (WHERE acknowledged_at IS NULL AND date < $1) AS expired_failed,
			       COUNT(*) FILTER (WHERE acknowledged_at IS NOT NULL) AS acknowledged_failed
			FROM datasource.dataset_days
			WHERE status = 'failed'
			GROUP BY dataset
		), lastfail AS (
			SELECT DISTINCT ON (dataset) dataset, date, last_error_code, last_attempt_at
			FROM datasource.dataset_days
			WHERE status = 'failed' AND acknowledged_at IS NULL AND date >= $1
			ORDER BY dataset, last_attempt_at DESC, date DESC
		), latest AS (
			SELECT DISTINCT ON (dataset) dataset, rows
			FROM datasource.dataset_days
			WHERE status = 'success'
			ORDER BY dataset, date DESC
		), last AS (
			SELECT DISTINCT ON (dataset) dataset, last_attempt_at
			FROM datasource.dataset_days
			ORDER BY dataset, last_attempt_at DESC, date DESC
		)
		SELECT last.dataset,
		       COALESCE(success.latest_date, ''),
		       COALESCE(latest.rows, 0),
		       COALESCE(success.earliest_date, ''),
		       COALESCE(success.days, 0),
		       COALESCE(nodata.no_data_days, 0),
		       COALESCE(success.last_success_at, ''),
		       COALESCE(last.last_attempt_at, ''),
		       COALESCE(failed.unresolved_failed, 0),
		       COALESCE(failed.expired_failed, 0),
		       COALESCE(failed.acknowledged_failed, 0),
		       COALESCE(lastfail.date, ''),
		       COALESCE(lastfail.last_error_code, ''),
		       COALESCE(lastfail.last_attempt_at, '')
		FROM last
		LEFT JOIN success ON success.dataset = last.dataset
		LEFT JOIN latest ON latest.dataset = last.dataset
		LEFT JOIN nodata ON nodata.dataset = last.dataset
		LEFT JOIN failed ON failed.dataset = last.dataset
		LEFT JOIN lastfail ON lastfail.dataset = last.dataset
		ORDER BY last.dataset`
	rows, err := q(ctx, r.db).QueryContext(ctx, query, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []DatasetDayStats{}
	for rows.Next() {
		var s DatasetDayStats
		if err := rows.Scan(&s.Dataset, &s.LatestDate, &s.LatestRows, &s.EarliestDate,
			&s.Days, &s.NoDataDays, &s.LastSuccessAt, &s.LastAttemptAt,
			&s.UnresolvedFailed, &s.ExpiredFailed, &s.AcknowledgedFailed,
			&s.LastErrorDate, &s.LastErrorCode, &s.LastErrorAttemptAt); err != nil {
			return nil, err
		}
		list = append(list, s)
	}
	return list, rows.Err()
}

// LatestSnapshotDate returns the most recent successful ledger date for a
// snapshot dataset, or "" when it has never been collected.
func (r *DatasourceRepository) LatestSnapshotDate(ctx context.Context, dataset string) (string, error) {
	var date string
	err := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT COALESCE(MAX(date), '') FROM datasource.dataset_days
		 WHERE dataset = $1 AND status = 'success'`, dataset).Scan(&date)
	return date, err
}

// SnapshotUniverseChanges lists the codes that entered or left the securities// universe on one snapshot date. Retired codes are kept in the table, so this
// is a pure date filter.
func (r *DatasourceRepository) SnapshotUniverseChanges(ctx context.Context, date string) ([]model.UniverseChange, []model.UniverseChange, error) {
	query := func(column string) ([]model.UniverseChange, error) {
		rows, err := q(ctx, r.db).QueryContext(ctx,
			`SELECT code, name FROM datasource.securities WHERE `+column+` = $1 ORDER BY code`, date)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []model.UniverseChange{}
		for rows.Next() {
			var u model.UniverseChange
			if err := rows.Scan(&u.Code, &u.Name); err != nil {
				return nil, err
			}
			out = append(out, u)
		}
		return out, rows.Err()
	}
	added, err := query("first_seen_date")
	if err != nil {
		return nil, nil, err
	}
	retired, err := query("retired_date")
	if err != nil {
		return nil, nil, err
	}
	return added, retired, nil
}

// DatasetFailedDays lists every failed day of a dataset, newest first. It is
// small in practice: a day leaves this set as soon as a later attempt succeeds.
func (r *DatasourceRepository) DatasetFailedDays(ctx context.Context, dataset string) ([]model.DatasetFailure, error) {
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT date, COALESCE(last_error_code, ''), last_attempt_at,
		        COALESCE(acknowledged_at, ''), COALESCE(ack_note, '')
		 FROM datasource.dataset_days
		 WHERE dataset = $1 AND status = 'failed'
		 ORDER BY date DESC`, dataset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []model.DatasetFailure{}
	for rows.Next() {
		var f model.DatasetFailure
		if err := rows.Scan(&f.Date, &f.ErrorCode, &f.LastAttemptAt, &f.AcknowledgedAt, &f.AckNote); err != nil {
			return nil, err
		}
		list = append(list, f)
	}
	return list, rows.Err()
}

// AckDatasetDay marks one failed day as acknowledged. Returns false when the
// day is not a failed ledger row (nothing to acknowledge).
func (r *DatasourceRepository) AckDatasetDay(ctx context.Context, dataset, date, note, at string) (bool, error) {
	var ok int
	err := q(ctx, r.db).QueryRowContext(ctx,
		`UPDATE datasource.dataset_days
		 SET acknowledged_at = $3, ack_note = $4
		 WHERE dataset = $1 AND date = $2 AND status = 'failed'
		 RETURNING 1`, dataset, date, at, note).Scan(&ok)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// AckAllFailed acknowledges every unresolved failed day of a dataset.
func (r *DatasourceRepository) AckAllFailed(ctx context.Context, dataset, note, at string) (int64, error) {
	res, err := q(ctx, r.db).ExecContext(ctx,
		`UPDATE datasource.dataset_days
		 SET acknowledged_at = $2, ack_note = $3
		 WHERE dataset = $1 AND status = 'failed' AND acknowledged_at IS NULL`,
		dataset, at, note)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// UnackDatasetDay revokes an acknowledgement. Returns false when the day is not
// a failed ledger row.
func (r *DatasourceRepository) UnackDatasetDay(ctx context.Context, dataset, date string) (bool, error) {
	var ok int
	err := q(ctx, r.db).QueryRowContext(ctx,
		`UPDATE datasource.dataset_days
		 SET acknowledged_at = NULL, ack_note = NULL
		 WHERE dataset = $1 AND date = $2 AND status = 'failed'
		 RETURNING 1`, dataset, date).Scan(&ok)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// DatasetCoveredDates returns the set of dates a dataset has a coverage answer
// for within [from, to], keyed by dataset. A no_data day counts as covered: the
// source was asked and has nothing, so it is not a coverage gap.
func (r *DatasourceRepository) DatasetCoveredDates(ctx context.Context, from, to string, minRows int) (map[string]map[string]bool, error) {
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT dataset, date FROM datasource.dataset_days
		 WHERE (status = 'no_data' OR (status = 'success' AND rows >= $3))
		   AND date >= $1 AND date <= $2`, from, to, minRows)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]bool{}
	for rows.Next() {
		var dataset, date string
		if err := rows.Scan(&dataset, &date); err != nil {
			return nil, err
		}
		if out[dataset] == nil {
			out[dataset] = map[string]bool{}
		}
		out[dataset][date] = true
	}
	return out, rows.Err()
}

// DatasetVersionShape is the resolved storage metadata from the datasource
// dataset contract. Go passes it in instead of branching on dataset names.
type DatasetVersionShape struct {
	Table        string
	DateCol      string
	RowScope     string // date | as_of | snapshot_active
	HasFetchedAt bool
}

func safeSQLIdent(name string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9' && i > 0) || r == '_' {
			continue
		}
		return false
	}
	return true
}

// DatasetVersion summarizes one dataset's rows for a date (max schema_version
// and fetched_at, plus row count). Returns zero when no rows exist.
func (r *DatasourceRepository) DatasetVersion(
	ctx context.Context, dataset, date string, shape DatasetVersionShape,
) (model.DatasetVersion, error) {
	var dv model.DatasetVersion
	dv.Name = dataset
	if !safeSQLIdent(shape.Table) {
		return dv, fmt.Errorf("invalid dataset table %q", shape.Table)
	}
	table := "datasource." + shape.Table
	noFetched := !shape.HasFetchedAt
	var err error
	switch shape.RowScope {
	case "as_of":
		if !safeSQLIdent(shape.DateCol) {
			return dv, fmt.Errorf("invalid dataset date column %q", shape.DateCol)
		}
		// Change-point model: the rows applicable to an as-of date are all
		// change points effective on/before it, not just that exact date.
		if noFetched {
			err = q(ctx, r.db).QueryRowContext(ctx,
				`SELECT COALESCE(MAX(schema_version),0), COUNT(*) FROM `+table+
					` WHERE `+shape.DateCol+` <= $1`, date,
			).Scan(&dv.SchemaVersion, &dv.Rows)
		} else {
			err = q(ctx, r.db).QueryRowContext(ctx,
				`SELECT COALESCE(MAX(schema_version),0), COALESCE(MAX(fetched_at),''), COUNT(*)
				 FROM `+table+` WHERE `+shape.DateCol+` <= $1`, date,
			).Scan(&dv.SchemaVersion, &dv.FetchedAt, &dv.Rows)
		}
		return dv, err
	case "snapshot_active":
		// Active universe only; retired codes stay for history.
		if noFetched {
			err = q(ctx, r.db).QueryRowContext(ctx,
				`SELECT COALESCE(MAX(schema_version),0), COUNT(*) FROM `+table+
					` WHERE retired_date IS NULL`,
			).Scan(&dv.SchemaVersion, &dv.Rows)
		} else {
			err = q(ctx, r.db).QueryRowContext(ctx,
				`SELECT COALESCE(MAX(schema_version),0), COALESCE(MAX(fetched_at),''), COUNT(*)
				 FROM `+table+` WHERE retired_date IS NULL`,
			).Scan(&dv.SchemaVersion, &dv.FetchedAt, &dv.Rows)
		}
		return dv, err
	default: // "date"
		if !safeSQLIdent(shape.DateCol) {
			return dv, fmt.Errorf("invalid dataset date column %q", shape.DateCol)
		}
		if noFetched {
			err = q(ctx, r.db).QueryRowContext(ctx,
				`SELECT COALESCE(MAX(schema_version),0), COUNT(*) FROM `+table+
					` WHERE `+shape.DateCol+` = $1`, date,
			).Scan(&dv.SchemaVersion, &dv.Rows)
		} else {
			err = q(ctx, r.db).QueryRowContext(ctx,
				`SELECT COALESCE(MAX(schema_version),0), COALESCE(MAX(fetched_at),''), COUNT(*)
				 FROM `+table+` WHERE `+shape.DateCol+` = $1`, date,
			).Scan(&dv.SchemaVersion, &dv.FetchedAt, &dv.Rows)
		}
		return dv, err
	}
}

// LatestTradingDate returns the most recent trading date present in daily_bars
// or suspension (whichever is later), or "" when both are empty.
func (r *DatasourceRepository) LatestTradingDate(ctx context.Context) (string, error) {
	var d sql.NullString
	err := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT GREATEST(
			(SELECT MAX(date) FROM datasource.daily_bars),
			(SELECT MAX(date) FROM datasource.suspension)
		)`).Scan(&d)
	if err != nil {
		return "", err
	}
	return d.String, nil
}

// SearchStocks returns stocks whose code or name matches q as of a date. It is
// driven by the securities universe (suspended stocks without a bar still
// appear) left-joined with the date's daily bar, free_float, limit_pool and
// suspension, sorted by pct_chg descending (suspended/no-bar rows last).
// An empty q returns no rows. limit caps the result size.
func (r *DatasourceRepository) SearchStocks(ctx context.Context, date, query string, limit int) ([]model.StockSearchRow, error) {
	if query == "" {
		return []model.StockSearchRow{}, nil
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	like := "%" + query + "%"
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT s.code, COALESCE(s.name,''), COALESCE(s.board,''),
			COALESCE(si.industry,''),
			b.close, b.pct_chg, b.turnover, b.amount,
			ff.free_float_shares * b.close AS free_float_mktcap,
			CASE WHEN ff.free_float_shares > 0 AND b.volume IS NOT NULL
			     THEN b.volume / ff.free_float_shares * 100 END AS free_float_turnover,
			COALESCE(lp.status = 'limit_up', false) AS is_limit_up,
			COALESCE(lp.status = 'failed', false) AS is_failed_limit,
			(su.code IS NOT NULL) AS is_suspended
		 FROM datasource.securities s
		 LEFT JOIN datasource.daily_bars b ON b.date = $1 AND b.code = s.code
		 LEFT JOIN LATERAL (
			SELECT f.free_float_shares
			FROM datasource.free_float f
			WHERE f.code = s.code AND f.effective_date <= $1
			ORDER BY f.effective_date DESC
			LIMIT 1
		 ) ff ON TRUE
		 LEFT JOIN datasource.limit_pool lp ON lp.date = $1 AND lp.code = s.code
		 LEFT JOIN datasource.suspension su ON su.date = $1 AND su.code = s.code
		 LEFT JOIN datasource.securities_industry si ON si.code = s.code
		 WHERE (s.code LIKE $2 OR s.name LIKE $2) AND s.retired_date IS NULL
		 ORDER BY b.pct_chg DESC NULLS LAST, s.code ASC
		 LIMIT $3`,
		date, like, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := make([]model.StockSearchRow, 0, 64)
	for rows.Next() {
		var row model.StockSearchRow
		if err := rows.Scan(
			&row.Code, &row.Name, &row.Board, &row.Industry, &row.Close, &row.PctChg,
			&row.Turnover, &row.Amount, &row.FreeFloatMktcap, &row.FreeFloatTurnover,
			&row.IsLimitUp, &row.IsFailedLimit, &row.IsSuspended,
		); err != nil {
			return nil, err
		}
		list = append(list, row)
	}
	return list, rows.Err()
}

// LimitUpStreaks returns a day's limit-up pool codes mapped to their
// consecutive-board count. Every status='limit_up' row yields a key; the value
// is nil when the upstream pool left consecutive_count empty.
func (r *DatasourceRepository) LimitUpStreaks(ctx context.Context, date string) (map[string]*int, error) {
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT code, consecutive_count FROM datasource.limit_pool WHERE date = $1 AND status = 'limit_up'`, date)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	streaks := make(map[string]*int, 256)
	for rows.Next() {
		var code string
		var count sql.NullInt64
		if err := rows.Scan(&code, &count); err != nil {
			return nil, err
		}
		if count.Valid {
			v := int(count.Int64)
			streaks[code] = &v
		} else {
			streaks[code] = nil
		}
	}
	return streaks, rows.Err()
}

// LimitDownCodes returns the day's limit-down pool codes.
func (r *DatasourceRepository) LimitDownCodes(ctx context.Context, date string) (map[string]bool, error) {
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT code FROM datasource.limit_pool WHERE date = $1 AND status = 'limit_down'`, date)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]bool, 64)
	for rows.Next() {
		var code string
		if err := rows.Scan(&code); err != nil {
			return nil, err
		}
		out[code] = true
	}
	return out, rows.Err()
}

// LimitPoolEvents returns limit-up/limit-down pool rows across a date range
// for windowed screening facts (consecutive-board history and limit-down days).
func (r *DatasourceRepository) LimitPoolEvents(ctx context.Context, from, to string) ([]LimitEventRow, error) {
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT date, code, status, consecutive_count
		 FROM datasource.limit_pool
		 WHERE date >= $1 AND date <= $2 AND status IN ('limit_up', 'limit_down')
		 ORDER BY date, code`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]LimitEventRow, 0, 512)
	for rows.Next() {
		var row LimitEventRow
		var count sql.NullInt64
		if err := rows.Scan(&row.Date, &row.Code, &row.Status, &count); err != nil {
			return nil, err
		}
		if count.Valid {
			v := int(count.Int64)
			row.ConsecutiveCount = &v
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// MarketBar is one daily_bars row joined with its security's board/is_st, used
// to compute the market breadth view (limit-down detection is board/ST aware).
type MarketBar struct {
	Code     string
	Name     string
	PctChg   float64
	Close    float64
	PreClose float64
	Board    string
	IsST     bool
}

// ATRValues computes a simple average true range (period) as of the last
// completed trading day for every code with a complete prior-session window.
func (r *DatasourceRepository) ATRValues(ctx context.Context, asOf string, period int) (map[string]float64, error) {
	out := map[string]float64{}
	if period <= 0 || asOf == "" {
		return out, nil
	}
	end, err := time.Parse("2006-01-02", asOf)
	if err != nil {
		return out, nil
	}
	start := ""
	need := period + 1
	count := 0
	for i := 0; i < need*4+30; i++ {
		iso := end.Format("2006-01-02")
		if calendar.IsTradingDay(iso) {
			count++
			if count == need {
				start = iso
				break
			}
		}
		end = end.AddDate(0, 0, -1)
	}
	if start == "" {
		return out, nil
	}
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`WITH bars AS (
		   SELECT code, date, high, low, close,
		          LAG(close) OVER (PARTITION BY code ORDER BY date) AS prev_close
		   FROM datasource.daily_bars
		   WHERE date >= $1 AND date <= $2 AND high > 0 AND low > 0 AND close > 0
		 )
		 SELECT code, high, low, close, prev_close FROM bars ORDER BY code, date`, start, asOf)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type acc struct {
		trs []float64
	}
	byCode := map[string]*acc{}
	cur := ""
	var curAcc *acc
	flush := func() {
		if curAcc != nil && len(curAcc.trs) == period {
			sum := 0.0
			for _, v := range curAcc.trs {
				sum += v
			}
			out[cur] = sum / float64(period)
		}
	}
	for rows.Next() {
		var code string
		var high, low, closePrice float64
		var prev sql.NullFloat64
		if err := rows.Scan(&code, &high, &low, &closePrice, &prev); err != nil {
			return nil, err
		}
		if code != cur {
			flush()
			cur = code
			curAcc = &acc{}
			byCode[code] = curAcc
		}
		if prev.Valid && prev.Float64 > 0 {
			tr := high - low
			if d := math.Abs(high - prev.Float64); d > tr {
				tr = d
			}
			if d := math.Abs(low - prev.Float64); d > tr {
				tr = d
			}
			curAcc.trs = append(curAcc.trs, tr)
		}
	}
	flush()
	return out, rows.Err()
}

// EqualWeightDailyPct returns the equal-weight average pct_chg (percentage
// points) of all daily_bars rows per date in [from, to].
func (r *DatasourceRepository) EqualWeightDailyPct(ctx context.Context, from, to string) (map[string]float64, error) {
	out := map[string]float64{}
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT date, AVG(pct_chg) FROM datasource.daily_bars
		 WHERE date >= $1 AND date <= $2 AND pct_chg IS NOT NULL
		 GROUP BY date ORDER BY date`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var date string
		var avg float64
		if err := rows.Scan(&date, &avg); err != nil {
			return nil, err
		}
		out[date] = avg
	}
	return out, rows.Err()
}

// DailyBarCounts returns the stored daily_bars row count per date in a range.
// The backtest planner uses it to reject incomplete market days.
func (r *DatasourceRepository) DailyBarCounts(ctx context.Context, from, to string) (map[string]int, error) {
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT date, COUNT(*) FROM datasource.daily_bars
		 WHERE date >= $1 AND date <= $2 GROUP BY date`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var date string
		var n int
		if err := rows.Scan(&date, &n); err != nil {
			return nil, err
		}
		out[date] = n
	}
	return out, rows.Err()
}

// DailyBarDateStats lists dates that have stored daily bars, newest first,
// together with the total number of distinct dates and the overall date span.
// It reads the maintained dataset_days ledger (not the hypertable) so the
// public date picker stays fast on large production databases.
func (r *DatasourceRepository) DailyBarDateStats(ctx context.Context, limit int) ([]model.DateBarCount, int, string, string, error) {
	var total int
	var earliest, latest string
	if err := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT COUNT(*), COALESCE(MIN(date), ''), COALESCE(MAX(date), '')
		 FROM datasource.dataset_days
		 WHERE dataset = 'daily_bars' AND status = 'success' AND rows > 0`,
	).Scan(&total, &earliest, &latest); err != nil {
		return nil, 0, "", "", err
	}
	if total == 0 {
		return []model.DateBarCount{}, 0, "", "", nil
	}
	if limit <= 0 {
		limit = 500
	}
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT date, rows FROM datasource.dataset_days
		 WHERE dataset = 'daily_bars' AND status = 'success' AND rows > 0
		 ORDER BY date DESC LIMIT $1`, limit)
	if err != nil {
		return nil, 0, "", "", err
	}
	defer rows.Close()
	out := make([]model.DateBarCount, 0, limit)
	for rows.Next() {
		var item model.DateBarCount
		if err := rows.Scan(&item.Date, &item.Bars); err != nil {
			return nil, 0, "", "", err
		}
		out = append(out, item)
	}
	return out, total, earliest, latest, rows.Err()
}

// ActiveSecurityCount returns the current active universe size.
func (r *DatasourceRepository) ActiveSecurityCount(ctx context.Context) (int, error) {
	var n int
	err := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT COUNT(*) FROM datasource.securities WHERE retired_date IS NULL`).Scan(&n)
	return n, err
}

// DatasetStatuses returns dataset_days statuses per date for one dataset.
func (r *DatasourceRepository) DatasetStatuses(ctx context.Context, dataset, from, to string) (map[string]string, error) {
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT date, status FROM datasource.dataset_days
		 WHERE dataset = $1 AND date >= $2 AND date <= $3`, dataset, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var date, status string
		if err := rows.Scan(&date, &status); err != nil {
			return nil, err
		}
		out[date] = status
	}
	return out, rows.Err()
}

// MarketBars returns every daily bar for a date joined with securities
// board/is_st, for market breadth aggregation.
func (r *DatasourceRepository) MarketBars(ctx context.Context, date string) ([]MarketBar, error) {
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT b.code, COALESCE(s.name,''), b.pct_chg, b.close, b.pre_close,
		        COALESCE(s.board,''), COALESCE(s.is_st,false)
		 FROM datasource.daily_bars b
		 LEFT JOIN datasource.securities s ON s.code = b.code
		 WHERE b.date = $1`, date)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := make([]MarketBar, 0, 6000)
	for rows.Next() {
		var b MarketBar
		if err := rows.Scan(&b.Code, &b.Name, &b.PctChg, &b.Close, &b.PreClose, &b.Board, &b.IsST); err != nil {
			return nil, err
		}
		list = append(list, b)
	}
	return list, rows.Err()
}

// Suspensions returns the day's suspended stocks (code/name/reason/start/resume)
// for the market breadth view, ordered by code.
func (r *DatasourceRepository) Suspensions(ctx context.Context, date string) ([]model.SuspendedStock, error) {
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT code, COALESCE(name,''), COALESCE(reason,''),
			COALESCE(suspend_start,''), COALESCE(resume_date,'')
		 FROM datasource.suspension WHERE date = $1 ORDER BY code`, date)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := make([]model.SuspendedStock, 0, 16)
	for rows.Next() {
		var s model.SuspendedStock
		if err := rows.Scan(&s.Code, &s.Name, &s.Reason, &s.SuspendStart, &s.ResumeDate); err != nil {
			return nil, err
		}
		list = append(list, s)
	}
	return list, rows.Err()
}

// GetStock returns the detail card for one code on a date, or sql.ErrNoRows
// when the code is not a known security. Price fields are null when the stock
// has no bar for the date (e.g. suspended).
func (r *DatasourceRepository) GetStock(ctx context.Context, date, code string) (model.StockDetail, error) {
	var d model.StockDetail
	var suspendStart, suspendEnd, suspendDuration, reason, market, resumeDate sql.NullString
	err := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT $1, s.code, COALESCE(s.name,''), COALESCE(s.board,''),
			COALESCE(s.list_date,''), COALESCE(s.is_st,false), COALESCE(si.industry,''),
			b.open, b.high, b.low, b.close, b.pre_close, b.pct_chg,
			b.volume, b.amount, b.turnover,
			ff.free_float_shares * b.close AS free_float_mktcap,
			CASE WHEN ff.free_float_shares > 0 AND b.volume IS NOT NULL
			     THEN b.volume / ff.free_float_shares * 100 END AS free_float_turnover,
			COALESCE(lp.status,''), lp.consecutive_count,
			su.suspend_start, su.suspend_end, su.suspend_duration, su.reason, su.market, su.resume_date
		 FROM datasource.securities s
		 LEFT JOIN datasource.daily_bars b ON b.date = $1 AND b.code = s.code
		 LEFT JOIN LATERAL (
			SELECT f.free_float_shares
			FROM datasource.free_float f
			WHERE f.code = s.code AND f.effective_date <= $1
			ORDER BY f.effective_date DESC
			LIMIT 1
		 ) ff ON TRUE
		 LEFT JOIN datasource.limit_pool lp ON lp.date = $1 AND lp.code = s.code
		 LEFT JOIN datasource.suspension su ON su.date = $1 AND su.code = s.code
		 LEFT JOIN datasource.securities_industry si ON si.code = s.code
		 WHERE s.code = $2`,
		date, code,
	).Scan(
		&d.Date, &d.Code, &d.Name, &d.Board, &d.ListDate, &d.IsST, &d.Industry,
		&d.Open, &d.High, &d.Low, &d.Close, &d.PreClose, &d.PctChg,
		&d.Volume, &d.Amount, &d.Turnover, &d.FreeFloatMktcap, &d.FreeFloatTurnover,
		&d.LimitStatus, &d.ConsecutiveCount,
		&suspendStart, &suspendEnd, &suspendDuration, &reason, &market, &resumeDate,
	)
	if err != nil {
		return d, err
	}
	if suspendStart.Valid {
		d.Suspension = &model.StockSuspension{
			IsSuspended:     true,
			SuspendStart:    suspendStart.String,
			SuspendEnd:      suspendEnd.String,
			SuspendDuration: suspendDuration.String,
			Reason:          reason.String,
			Market:          market.String,
			ResumeDate:      resumeDate.String,
		}
	}
	return d, nil
}

// UpsertAutoMetric inserts or updates an auto metric for (date, strategy),
// but never overwrites an existing manual row. It returns the action taken:
// "inserted", "updated", or "kept_manual".
func (r *MetricRepository) UpsertAuto(ctx context.Context, m *model.StrategyMetric, provenance string) (string, error) {
	// Check current source.
	var existingSource string
	var existingID int64
	err := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT id, source FROM strategy_metrics WHERE date = $1 AND strategy_id = $2`,
		m.Date, m.StrategyID,
	).Scan(&existingID, &existingSource)
	if err != nil && err != sql.ErrNoRows {
		return "", err
	}
	if err == nil && existingSource == "manual" {
		// Preserve the manual row's values/source, but record the freshly
		// computed auto result so source=auto (backfill/scheduled/auto chart) can
		// show values that match the selection snapshot instead of a gap.
		if _, uerr := q(ctx, r.db).ExecContext(ctx,
			`UPDATE strategy_metrics
			    SET auto_total_picks = $1, auto_limit_up_count = $2, auto_failed_limit_count = $3
			  WHERE id = $4`,
			m.TotalPicks, m.LimitUpCount, m.FailedLimitCount, existingID,
		); uerr != nil {
			return "", uerr
		}
		return "kept_manual", nil
	}
	if err == sql.ErrNoRows {
		var id int64
		ierr := q(ctx, r.db).QueryRowContext(ctx,
			`INSERT INTO strategy_metrics (date, strategy_id, total_picks, limit_up_count, failed_limit_count, source, provenance)
			 VALUES ($1,$2,$3,$4,$5,'auto',$6) RETURNING id`,
			m.Date, m.StrategyID, m.TotalPicks, m.LimitUpCount, m.FailedLimitCount, provenance,
		).Scan(&id)
		if ierr != nil {
			return "", ierr
		}
		m.ID = id
		m.Source = "auto"
		return "inserted", nil
	}
	if _, uerr := q(ctx, r.db).ExecContext(ctx,
		`UPDATE strategy_metrics SET total_picks=$1, limit_up_count=$2, failed_limit_count=$3, source='auto', provenance=$4 WHERE id=$5`,
		m.TotalPicks, m.LimitUpCount, m.FailedLimitCount, provenance, existingID,
	); uerr != nil {
		return "", uerr
	}
	m.ID = existingID
	m.Source = "auto"
	return "updated", nil
}

// LedgerSource is one dated canonical table mirrored into dataset_days. The
// list is derived from the datasource dataset contract in the service layer
// (snapshot and change-point datasets opt out via ledger_source=false).
type LedgerSource struct {
	Dataset string
	Table   string
	DateCol string
}

// LedgerHeal reports what a self-heal pass changed.
type LedgerHeal struct {
	Repaired          int
	NonTradingRemoved int
	ExpiredRemoved    int
}

// HealLedger makes datasource.dataset_days agree with the canonical tables.
//
// The ledger is a cache of "what the canonical tables hold", so it must not be
// able to disagree with them: a day with rows is never reported missing, and a
// holiday never shows up as a gap.
//
// The cheap repairs always run (they touch nothing when the ledger is healthy):
//   - ledger rows for non-trading days are deleted;
//   - a day recorded as failed/no_data that actually holds canonical rows is
//     rewritten to success with the real count (error and ack fields cleared);
//   - failures older than cutoff whose day has no canonical rows at all are
//     deleted, so an old outage cannot haunt the health page forever.
//
// “full“ additionally discovers canonical days that are missing from the
// ledger entirely, which needs an aggregate over the whole window (expensive on
// minute_bars) and therefore only runs at startup and after a backfill.
//
// fetch_runs is never touched: the audit trail of what was attempted survives.
func (r *DatasourceRepository) HealLedger(
	ctx context.Context, from, to, cutoff string, trading []string, full bool, ledgerSources []LedgerSource,
) (LedgerHeal, error) {
	var out LedgerHeal
	if from == "" || to == "" || from > to {
		return out, nil
	}
	for _, src := range ledgerSources {
		if !safeSQLIdent(src.Table) || !safeSQLIdent(src.DateCol) {
			return out, fmt.Errorf("invalid ledger source %q/%q", src.Table, src.DateCol)
		}
	}
	conn := q(ctx, r.db)
	now := time.Now().UTC().Format(time.RFC3339)
	if len(trading) > 0 {
		// Only dated datasets: a snapshot's ledger date is the *collection*
		// day, which is legitimately a weekend ("refresh the universe on
		// Saturday"). Deleting those would make a fresh snapshot look missing.
		dated := make([]string, 0, len(ledgerSources))
		for _, src := range ledgerSources {
			dated = append(dated, src.Dataset)
		}
		res, err := conn.ExecContext(ctx,
			`DELETE FROM datasource.dataset_days
			 WHERE date >= $1 AND date <= $2 AND NOT (date = ANY($3))
			   AND dataset = ANY($4)`,
			from, to, trading, dated)
		if err != nil {
			return out, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			out.NonTradingRemoved = int(n)
		}
	}

	for _, src := range ledgerSources {
		// Which ledger days disagree, before touching the canonical table?
		// Usually none, which is what makes the read-path heal cheap.
		rows, err := conn.QueryContext(ctx,
			`SELECT date FROM datasource.dataset_days
			 WHERE dataset = $1 AND date >= $2 AND date <= $3 AND status <> 'success'`,
			src.Dataset, from, to)
		if err != nil {
			return out, err
		}
		suspects := make([]string, 0, 8)
		for rows.Next() {
			var day string
			if err := rows.Scan(&day); err != nil {
				rows.Close()
				return out, err
			}
			suspects = append(suspects, day)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return out, err
		}

		actual := map[string]int{}
		if len(suspects) > 0 {
			counts, err := conn.QueryContext(ctx,
				`SELECT `+src.DateCol+`, count(*) FROM datasource.`+src.Table+`
				 WHERE `+src.DateCol+` = ANY($1)
				 GROUP BY `+src.DateCol, suspects)
			if err != nil {
				return out, err
			}
			for counts.Next() {
				var day string
				var n int
				if err := counts.Scan(&day, &n); err != nil {
					counts.Close()
					return out, err
				}
				actual[day] = n
			}
			counts.Close()
			if err := counts.Err(); err != nil {
				return out, err
			}
		}

		if full {
			rows, err := conn.QueryContext(ctx,
				`SELECT `+src.DateCol+`, count(*) FROM datasource.`+src.Table+`
				 WHERE `+src.DateCol+` >= $1 AND `+src.DateCol+` <= $2
				 GROUP BY `+src.DateCol, from, to)
			if err != nil {
				return out, err
			}
			for rows.Next() {
				var day string
				var n int
				if err := rows.Scan(&day, &n); err != nil {
					rows.Close()
					return out, err
				}
				if _, ok := actual[day]; !ok && n > 0 {
					actual[day] = n
				}
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return out, err
			}
		}

		for day, n := range actual {
			if n <= 0 {
				continue
			}
			res, err := conn.ExecContext(ctx,
				`INSERT INTO datasource.dataset_days
				   (dataset, date, status, rows, last_error_code, fetched_at, last_attempt_at)
				 VALUES ($1, $2, 'success', $3, NULL, $4, $5)
				 ON CONFLICT (dataset, date) DO UPDATE SET
				   status = 'success',
				   rows = EXCLUDED.rows,
				   last_error_code = NULL,
				   acknowledged_at = NULL,
				   ack_note = NULL,
				   fetched_at = CASE WHEN dataset_days.fetched_at <> ''
				                     THEN dataset_days.fetched_at ELSE EXCLUDED.fetched_at END,
				   last_attempt_at = EXCLUDED.last_attempt_at
				 WHERE dataset_days.status <> 'success' OR dataset_days.rows <> EXCLUDED.rows`,
				src.Dataset, day, n, now, now)
			if err != nil {
				return out, err
			}
			if affected, _ := res.RowsAffected(); affected > 0 {
				out.Repaired++
			}
		}
	}

	if cutoff != "" {
		for _, src := range ledgerSources {
			res, err := conn.ExecContext(ctx,
				`DELETE FROM datasource.dataset_days dd
				 WHERE dd.dataset = $1 AND dd.status = 'failed' AND dd.date < $2
				   AND dd.date >= $3
				   AND NOT EXISTS (
				     SELECT 1 FROM datasource.`+src.Table+` t WHERE t.`+src.DateCol+` = dd.date
				   )`,
				src.Dataset, cutoff, from)
			if err != nil {
				return out, err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				out.ExpiredRemoved += int(n)
			}
		}
	}
	return out, nil
}

// IntradayDayBars aggregates today's completed minute bars up to one
// whole-market daily OHLCV snapshot per code. It also returns the latest
// completed minute "HH:MM" so the live engine can poll only newer bars.
func (r *DatasourceRepository) IntradayDayBars(ctx context.Context, date string) (map[string]model.MinuteBar, string, error) {
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT code,
		        (array_agg(open ORDER BY ts ASC))[1],
		        MAX(high), MIN(low),
		        (array_agg(close ORDER BY ts DESC))[1],
		        COALESCE(SUM(volume), 0), SUM(amount)
		 FROM datasource.minute_bars
		 WHERE date = $1
		 GROUP BY code`, date)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	out := make(map[string]model.MinuteBar, 6000)
	for rows.Next() {
		var code string
		var b model.MinuteBar
		var amount sql.NullFloat64
		if err := rows.Scan(&code, &b.Open, &b.High, &b.Low, &b.Close, &b.Volume, &amount); err != nil {
			return nil, "", err
		}
		if amount.Valid {
			v := amount.Float64
			b.Amount = &v
		}
		out[code] = b
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	var lastTS sql.NullString
	if err := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT MAX(to_char(ts AT TIME ZONE 'Asia/Shanghai', 'HH24:MI'))
		 FROM datasource.minute_bars WHERE date = $1`, date).Scan(&lastTS); err != nil {
		return nil, "", err
	}
	return out, lastTS.String, nil
}
