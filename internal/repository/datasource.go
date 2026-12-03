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
