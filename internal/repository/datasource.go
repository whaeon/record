package repository

import (
	"context"
	"database/sql"
	"fmt"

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

	rows, err := r.db.QueryContext(ctx, query, args...)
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
	return scanRun(r.db.QueryRowContext(ctx, query, id))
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
	Code     string
	Open     float64
	High     float64
	Low      float64
	Close    float64
	PreClose float64
	PctChg   float64
}

// LimitRow is a limit_pool row.
type LimitRow struct {
	Code             string
	Status           string
	ConsecutiveCount *int
}

// FloatRow is a free_float row.
type FloatRow struct {
	Code            string
	FreeFloatMktcap *float64
}

// SecuritiesForDate returns all securities (name/board/list_date/is_st).
func (r *DatasourceRepository) Securities(ctx context.Context) ([]SecurityRow, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT code, name, board, COALESCE(list_date,''), is_st FROM datasource.securities`)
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

// DailyBars returns all bars for a date.
func (r *DatasourceRepository) DailyBars(ctx context.Context, date string) ([]BarRow, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT code, open, high, low, close, pre_close, pct_chg FROM datasource.daily_bars WHERE date = $1`, date)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := make([]BarRow, 0, 6000)
	for rows.Next() {
		var b BarRow
		if err := rows.Scan(&b.Code, &b.Open, &b.High, &b.Low, &b.Close, &b.PreClose, &b.PctChg); err != nil {
			return nil, err
		}
		list = append(list, b)
	}
	return list, rows.Err()
}

// LimitPool returns all limit_pool rows for a date.
func (r *DatasourceRepository) LimitPool(ctx context.Context, date string) ([]LimitRow, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT code, status, consecutive_count FROM datasource.limit_pool WHERE date = $1`, date)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := make([]LimitRow, 0, 256)
	for rows.Next() {
		var l LimitRow
		if err := rows.Scan(&l.Code, &l.Status, &l.ConsecutiveCount); err != nil {
			return nil, err
		}
		list = append(list, l)
	}
	return list, rows.Err()
}

// FreeFloats returns all free_float rows for a date.
func (r *DatasourceRepository) FreeFloats(ctx context.Context, date string) ([]FloatRow, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT code, free_float_mktcap FROM datasource.free_float WHERE date = $1`, date)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := make([]FloatRow, 0, 6000)
	for rows.Next() {
		var f FloatRow
		if err := rows.Scan(&f.Code, &f.FreeFloatMktcap); err != nil {
			return nil, err
		}
		list = append(list, f)
	}
	return list, rows.Err()
}

// DatasetVersion summarizes one dataset's rows for a date (max schema_version
// and fetched_at, plus row count). Returns zero when no rows exist.
func (r *DatasourceRepository) DatasetVersion(ctx context.Context, dataset, date string) (model.DatasetVersion, error) {
	table, hasDate := datasetTable(dataset)
	var query string
	if hasDate {
		query = fmt.Sprintf(`SELECT COALESCE(MAX(schema_version),0), COALESCE(MAX(fetched_at),''), COUNT(*) FROM datasource.%s WHERE date = $1`, table)
	} else {
		query = fmt.Sprintf(`SELECT COALESCE(MAX(schema_version),0), COALESCE(MAX(fetched_at),''), COUNT(*) FROM datasource.%s`, table)
	}
	var dv model.DatasetVersion
	dv.Name = dataset
	var err error
	if hasDate {
		err = r.db.QueryRowContext(ctx, query, date).Scan(&dv.SchemaVersion, &dv.FetchedAt, &dv.Rows)
	} else {
		err = r.db.QueryRowContext(ctx, query).Scan(&dv.SchemaVersion, &dv.FetchedAt, &dv.Rows)
	}
	if err != nil {
		return dv, err
	}
	return dv, nil
}

func datasetTable(dataset string) (string, bool) {
	switch dataset {
	case "securities":
		return "securities", false
	case "daily_bars":
		return "daily_bars", true
	case "limit_pool":
		return "limit_pool", true
	case "free_float":
		return "free_float", true
	default:
		return dataset, true
	}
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
