package repository

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/whaeon/record/internal/model"
)

type ScheduleRepository struct {
	db *sql.DB
}

func NewScheduleRepository(db *sql.DB) *ScheduleRepository {
	return &ScheduleRepository{db: db}
}

func encodeSteps(steps []model.ScheduleStep) string {
	if steps == nil {
		steps = []model.ScheduleStep{}
	}
	b, err := json.Marshal(steps)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func decodeSteps(raw string) []model.ScheduleStep {
	if raw == "" {
		return []model.ScheduleStep{}
	}
	var steps []model.ScheduleStep
	if err := json.Unmarshal([]byte(raw), &steps); err != nil || steps == nil {
		return []model.ScheduleStep{}
	}
	return steps
}

// Create inserts a schedule run and returns its id.
func (r *ScheduleRepository) Create(ctx context.Context, run *model.ScheduleRun) error {
	var retryOf sql.NullInt64
	if run.RetryOf != nil {
		retryOf = sql.NullInt64{Int64: *run.RetryOf, Valid: true}
	}
	return q(ctx, r.db).QueryRowContext(ctx,
		`INSERT INTO schedule_runs (date, trigger, status, started_at, finished_at, steps, error, retry_of)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id`,
		run.Date, run.Trigger, run.Status, run.StartedAt, run.FinishedAt,
		encodeSteps(run.Steps), run.Error, retryOf,
	).Scan(&run.ID)
}

// Update persists the mutable fields of an existing run.
func (r *ScheduleRepository) Update(ctx context.Context, run *model.ScheduleRun) error {
	_, err := q(ctx, r.db).ExecContext(ctx,
		`UPDATE schedule_runs SET status=$1, finished_at=$2, steps=$3, error=$4 WHERE id=$5`,
		run.Status, run.FinishedAt, encodeSteps(run.Steps), run.Error, run.ID)
	return err
}

func (r *ScheduleRepository) scan(scanner interface {
	Scan(dest ...any) error
}) (*model.ScheduleRun, error) {
	var run model.ScheduleRun
	var stepsRaw, finishedAt, errText string
	var retryOf sql.NullInt64
	if err := scanner.Scan(&run.ID, &run.Date, &run.Trigger, &run.Status, &run.StartedAt,
		&finishedAt, &stepsRaw, &errText, &retryOf); err != nil {
		return nil, err
	}
	run.FinishedAt = finishedAt
	run.Steps = decodeSteps(stepsRaw)
	run.Error = errText
	if retryOf.Valid {
		v := retryOf.Int64
		run.RetryOf = &v
	}
	return &run, nil
}

const scheduleCols = `id, date, trigger, status, started_at, finished_at, steps, error, retry_of`

// Get returns one run by id.
func (r *ScheduleRepository) Get(ctx context.Context, id int64) (*model.ScheduleRun, error) {
	row := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT `+scheduleCols+` FROM schedule_runs WHERE id=$1`, id)
	run, err := r.scan(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return run, err
}

// List returns recent runs, newest first.
func (r *ScheduleRepository) List(ctx context.Context, limit int) ([]model.ScheduleRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT `+scheduleCols+` FROM schedule_runs ORDER BY id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.ScheduleRun, 0, limit)
	for rows.Next() {
		run, err := r.scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *run)
	}
	return out, rows.Err()
}

// AutoExists reports whether an auto run already exists for the date, so the
// scheduler fires at most once per trading day (idempotent and retry-safe).
func (r *ScheduleRepository) AutoExists(ctx context.Context, date string) (bool, error) {
	var one int
	err := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT 1 FROM schedule_runs WHERE date=$1 AND trigger='auto' LIMIT 1`, date).Scan(&one)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}
