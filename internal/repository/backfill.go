package repository

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/whaeon/record/internal/model"
)

// BackfillRepository persists background backfill jobs in the user schema. It
// is only ever used from a context whose connection is pinned to the current
// user's search_path (see db.WithUserSchema / SchedulerService.withUserSchema).
type BackfillRepository struct {
	db *sql.DB
}

func NewBackfillRepository(db *sql.DB) *BackfillRepository {
	return &BackfillRepository{db: db}
}

const backfillColumns = `id, dataset, status, from_date, to_date, params,
	total_units, done_units, failed_units, rows_written, current_unit,
	failed_unit_keys, error, created_at, started_at, finished_at, updated_at`

func encodeJobParams(params map[string]any) string {
	if params == nil {
		return "{}"
	}
	b, err := json.Marshal(params)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func decodeJobParams(raw string) map[string]any {
	out := map[string]any{}
	if raw == "" {
		return out
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out == nil {
		return map[string]any{}
	}
	return out
}

func encodeUnitKeys(keys []string) string {
	if len(keys) == 0 {
		return "[]"
	}
	b, err := json.Marshal(keys)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func decodeUnitKeys(raw string) []string {
	out := []string{}
	if raw == "" {
		return out
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out == nil {
		return []string{}
	}
	return out
}

func scanBackfill(scanner interface{ Scan(...any) error }) (*model.BackfillJob, error) {
	var job model.BackfillJob
	var paramsRaw, failedRaw string
	if err := scanner.Scan(
		&job.ID, &job.Dataset, &job.Status, &job.From, &job.To, &paramsRaw,
		&job.TotalUnits, &job.DoneUnits, &job.FailedUnits, &job.RowsWritten,
		&job.CurrentUnit, &failedRaw, &job.Error, &job.CreatedAt, &job.StartedAt,
		&job.FinishedAt, &job.UpdatedAt,
	); err != nil {
		return nil, err
	}
	job.Params = decodeJobParams(paramsRaw)
	job.FailedUnitKeys = decodeUnitKeys(failedRaw)
	return &job, nil
}

// Create inserts a new job and fills in its id.
func (r *BackfillRepository) Create(ctx context.Context, job *model.BackfillJob) error {
	return q(ctx, r.db).QueryRowContext(ctx,
		`INSERT INTO backfill_jobs
			(dataset, status, from_date, to_date, params, total_units, done_units,
			 failed_units, rows_written, current_unit, failed_unit_keys, error,
			 created_at, started_at, finished_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
		 RETURNING id`,
		job.Dataset, job.Status, job.From, job.To, encodeJobParams(job.Params),
		job.TotalUnits, job.DoneUnits, job.FailedUnits, job.RowsWritten,
		job.CurrentUnit, encodeUnitKeys(job.FailedUnitKeys), job.Error,
		job.CreatedAt, job.StartedAt, job.FinishedAt, job.UpdatedAt,
	).Scan(&job.ID)
}

// Get returns one job, or sql.ErrNoRows when missing.
func (r *BackfillRepository) Get(ctx context.Context, id int64) (*model.BackfillJob, error) {
	return scanBackfill(q(ctx, r.db).QueryRowContext(ctx,
		`SELECT `+backfillColumns+` FROM backfill_jobs WHERE id = $1`, id))
}

// List returns recent jobs, newest first.
func (r *BackfillRepository) List(ctx context.Context, limit int) ([]model.BackfillJob, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT `+backfillColumns+` FROM backfill_jobs ORDER BY id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := make([]model.BackfillJob, 0, limit)
	for rows.Next() {
		job, err := scanBackfill(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, *job)
	}
	return list, rows.Err()
}

// Active returns the pending/running job if one exists, otherwise nil. The
// worker uses it to enforce "one job at a time".
func (r *BackfillRepository) Active(ctx context.Context) (*model.BackfillJob, error) {
	job, err := scanBackfill(q(ctx, r.db).QueryRowContext(ctx,
		`SELECT `+backfillColumns+`
		 FROM backfill_jobs
		 WHERE status IN ('pending','running')
		 ORDER BY id ASC
		 LIMIT 1`))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return job, err
}

// MarkRunning transitions a pending job to running and records its start time.
func (r *BackfillRepository) MarkRunning(ctx context.Context, id int64, startedAt, updatedAt string) error {
	_, err := q(ctx, r.db).ExecContext(ctx,
		`UPDATE backfill_jobs
		 SET status = 'running',
		     started_at = CASE WHEN started_at = '' THEN $2 ELSE started_at END,
		     updated_at = $3
		 WHERE id = $1 AND status = 'pending'`,
		id, startedAt, updatedAt)
	return err
}

// UpdateProgress persists per-unit progress. It never touches status so a
// concurrent cancel is not overwritten.
func (r *BackfillRepository) UpdateProgress(
	ctx context.Context, id int64, currentUnit string, doneUnits, failedUnits int,
	rowsWritten int64, failedKeys []string, errText, updatedAt string,
) error {
	_, err := q(ctx, r.db).ExecContext(ctx,
		`UPDATE backfill_jobs
		 SET current_unit = $2, done_units = $3, failed_units = $4,
		     rows_written = $5, failed_unit_keys = $6, error = $7, updated_at = $8
		 WHERE id = $1`,
		id, currentUnit, doneUnits, failedUnits, rowsWritten,
		encodeUnitKeys(failedKeys), errText, updatedAt)
	return err
}

// Finalize moves a job to a terminal status. A cancel that landed first wins:
// the status stays 'cancelled' and only the finish time is recorded.
func (r *BackfillRepository) Finalize(
	ctx context.Context, id int64, status, errText, finishedAt, updatedAt string,
) error {
	_, err := q(ctx, r.db).ExecContext(ctx,
		`UPDATE backfill_jobs
		 SET status = CASE WHEN status = 'cancelled' THEN 'cancelled' ELSE $2 END,
		     current_unit = '',
		     error = CASE WHEN status = 'cancelled' THEN error ELSE $3 END,
		     finished_at = $4,
		     updated_at = $5
		 WHERE id = $1`,
		id, status, errText, finishedAt, updatedAt)
	return err
}

// Cancel marks a pending/running job cancelled. Returns false when the job is
// already terminal or missing.
func (r *BackfillRepository) Cancel(ctx context.Context, id int64, at string) (bool, error) {
	res, err := q(ctx, r.db).ExecContext(ctx,
		`UPDATE backfill_jobs
		 SET status = 'cancelled', finished_at = $2, updated_at = $2
		 WHERE id = $1 AND status IN ('pending','running')`,
		id, at)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// ResetStaleRunning flips jobs left 'running' by a crash back to 'pending' so
// the worker resumes them (per-unit progress is retained; upserts are
// idempotent so re-running a unit never duplicates rows).
func (r *BackfillRepository) ResetStaleRunning(ctx context.Context, updatedAt string) (int64, error) {
	res, err := q(ctx, r.db).ExecContext(ctx,
		`UPDATE backfill_jobs SET status = 'pending', updated_at = $1
		 WHERE status = 'running'`, updatedAt)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
