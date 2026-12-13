package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/whaeon/record/internal/model"
)

// ScreeningRepository persists strategy-screening jobs (T-99). A job walks a
// range of trading days and runs the existing screening engine for each day, so
// the picks snapshot history can be filled incrementally and resumed.
type ScreeningRepository struct {
	db *sql.DB
}

func NewScreeningRepository(db *sql.DB) *ScreeningRepository {
	return &ScreeningRepository{db: db}
}

// ErrScreeningActive is returned when a job is already pending/running.
var ErrScreeningActive = errors.New("a screening job is already in progress")

const screeningColumns = `id, trigger, status, from_date, to_date, strategy_ids,
	total_days, done_days, skipped_days, failed_days, current_day,
	skipped_detail, error, created_at, started_at, finished_at, updated_at`

func decodeInt64s(raw string) []int64 {
	out := []int64{}
	if raw == "" {
		return out
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out == nil {
		return []int64{}
	}
	return out
}

func encodeInt64s(values []int64) string {
	if len(values) == 0 {
		return ""
	}
	b, err := json.Marshal(values)
	if err != nil {
		return ""
	}
	return string(b)
}

func scanScreening(scanner interface{ Scan(...any) error }) (*model.ScreeningJob, error) {
	var job model.ScreeningJob
	var idsRaw, skippedRaw string
	if err := scanner.Scan(
		&job.ID, &job.Trigger, &job.Status, &job.From, &job.To, &idsRaw,
		&job.TotalDays, &job.DoneDays, &job.SkippedDays, &job.FailedDays,
		&job.CurrentDate, &skippedRaw, &job.Error, &job.CreatedAt, &job.StartedAt,
		&job.FinishedAt, &job.UpdatedAt,
	); err != nil {
		return nil, err
	}
	job.StrategyIDs = decodeInt64s(idsRaw)
	job.SkippedDetail = decodeStrings(skippedRaw)
	return &job, nil
}

// Create inserts a new pending job and fills in its id.
func (r *ScreeningRepository) Create(ctx context.Context, job *model.ScreeningJob) error {
	return q(ctx, r.db).QueryRowContext(ctx,
		`INSERT INTO screening_jobs
			(trigger, status, from_date, to_date, strategy_ids, total_days, done_days,
			 skipped_days, failed_days, current_day, skipped_detail, error,
			 created_at, started_at, finished_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
		 RETURNING id`,
		job.Trigger, job.Status, job.From, job.To, encodeInt64s(job.StrategyIDs),
		job.TotalDays, job.DoneDays, job.SkippedDays, job.FailedDays,
		job.CurrentDate, encodeStrings(job.SkippedDetail), job.Error,
		job.CreatedAt, job.StartedAt, job.FinishedAt, job.UpdatedAt,
	).Scan(&job.ID)
}

// Get returns one job, or sql.ErrNoRows when missing.
func (r *ScreeningRepository) Get(ctx context.Context, id int64) (*model.ScreeningJob, error) {
	return scanScreening(q(ctx, r.db).QueryRowContext(ctx,
		`SELECT `+screeningColumns+` FROM screening_jobs WHERE id = $1`, id))
}

// List returns recent jobs, newest first.
func (r *ScreeningRepository) List(ctx context.Context, limit int) ([]model.ScreeningJob, error) {
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT `+screeningColumns+` FROM screening_jobs ORDER BY id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := make([]model.ScreeningJob, 0, limit)
	for rows.Next() {
		job, err := scanScreening(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, *job)
	}
	return list, rows.Err()
}

// Active returns the pending/running job, or nil.
func (r *ScreeningRepository) Active(ctx context.Context) (*model.ScreeningJob, error) {
	job, err := scanScreening(q(ctx, r.db).QueryRowContext(ctx,
		`SELECT `+screeningColumns+` FROM screening_jobs
		 WHERE status IN ('pending','running') ORDER BY id LIMIT 1`))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return job, err
}

// MarkRunning flips a pending job to running and stamps the start time.
func (r *ScreeningRepository) MarkRunning(ctx context.Context, id int64, now string) error {
	_, err := q(ctx, r.db).ExecContext(ctx,
		`UPDATE screening_jobs SET status='running', started_at=COALESCE(NULLIF(started_at,''),$2),
		 updated_at=$2 WHERE id=$1`, id, now)
	return err
}

// UpdateProgress records how many days are done and why some were skipped.
func (r *ScreeningRepository) UpdateProgress(
	ctx context.Context,
	id int64,
	currentDate string,
	done, skipped, failed int,
	skippedDetail []string,
	lastError, now string,
) error {
	_, err := q(ctx, r.db).ExecContext(ctx,
		`UPDATE screening_jobs SET current_day=$2, done_days=$3, skipped_days=$4,
		 failed_days=$5, skipped_detail=$6, error=$7, updated_at=$8 WHERE id=$1`,
		id, currentDate, done, skipped, failed, encodeStrings(skippedDetail), lastError, now)
	return err
}

// Finalize writes the terminal status.
func (r *ScreeningRepository) Finalize(
	ctx context.Context, id int64, status, lastError, finishedAt, now string,
) error {
	_, err := q(ctx, r.db).ExecContext(ctx,
		`UPDATE screening_jobs SET status=$2, error=$3, finished_at=$4, updated_at=$5,
		 current_day='' WHERE id=$1`, id, status, lastError, finishedAt, now)
	return err
}

// Cancel marks a pending/running job cancelled. The worker notices at the next
// day boundary and stops; already-written days stay.
func (r *ScreeningRepository) Cancel(ctx context.Context, id int64, now string) error {
	_, err := q(ctx, r.db).ExecContext(ctx,
		`UPDATE screening_jobs SET status='cancelled', error='',
		 finished_at=COALESCE(NULLIF(finished_at,''),$2), updated_at=$2
		 WHERE id=$1 AND status IN ('pending','running')`, id, now)
	return err
}

// ResetStaleRunning returns jobs interrupted by a restart to pending so the
// worker resumes from done_days.
func (r *ScreeningRepository) ResetStaleRunning(ctx context.Context, now string) (int64, error) {
	res, err := q(ctx, r.db).ExecContext(ctx,
		`UPDATE screening_jobs SET status='pending', updated_at=$1 WHERE status='running'`, now)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
