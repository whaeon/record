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

// ListRuns returns recent fetch runs for one dataset, newest first. Empty
// dataset returns runs across all datasets.
func (r *DatasourceRepository) ListRuns(ctx context.Context, dataset string, limit int) ([]model.FetchRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	query := `SELECT id, dataset, COALESCE(params,''), COALESCE(source,''), started_at,
		COALESCE(finished_at,''), status, rows_fetched, COALESCE(error_code,''),
		COALESCE(error_detail,''), COALESCE(attempts,''), COALESCE(raw_payload,'')
		FROM datasource.fetch_runs`
	args := make([]any, 0, 2)
	if dataset != "" {
		args = append(args, dataset)
		query += ` WHERE dataset = $1`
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
		var run model.FetchRun
		if err := rows.Scan(
			&run.ID, &run.Dataset, &run.Params, &run.Source, &run.StartedAt,
			&run.FinishedAt, &run.Status, &run.RowsFetched, &run.ErrorCode,
			&run.ErrorDetail, &run.Attempts, &run.RawPayload,
		); err != nil {
			return nil, err
		}
		list = append(list, run)
	}
	return list, rows.Err()
}
