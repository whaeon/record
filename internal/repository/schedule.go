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
		`INSERT INTO schedule_runs (date, trigger, status, started_at, finished_at, steps, error, retry_of, round)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id`,
		run.Date, run.Trigger, run.Status, run.StartedAt, run.FinishedAt,
		encodeSteps(run.Steps), run.Error, retryOf, run.Round,
	).Scan(&run.ID)
}

// Update persists the mutable fields of an existing run.
func (r *ScheduleRepository) Update(ctx context.Context, run *model.ScheduleRun) error {
	_, err := q(ctx, r.db).ExecContext(ctx,
		`UPDATE schedule_runs SET status=$1, finished_at=$2, steps=$3, error=$4, round=$5 WHERE id=$6`,
		run.Status, run.FinishedAt, encodeSteps(run.Steps), run.Error, run.Round, run.ID)
	return err
}

func (r *ScheduleRepository) scan(scanner interface {
	Scan(dest ...any) error
}) (*model.ScheduleRun, error) {
	var run model.ScheduleRun
	var stepsRaw, finishedAt, errText string
	var retryOf sql.NullInt64
	if err := scanner.Scan(&run.ID, &run.Date, &run.Trigger, &run.Status, &run.StartedAt,
		&finishedAt, &stepsRaw, &errText, &retryOf, &run.Round); err != nil {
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

const scheduleCols = `id, date, trigger, status, started_at, finished_at, steps, error, retry_of, round`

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

func encodeStrings(values []string) string {
	if values == nil {
		values = []string{}
	}
	b, err := json.Marshal(values)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func decodeStrings(raw string) []string {
	if raw == "" {
		return []string{}
	}
	var values []string
	if err := json.Unmarshal([]byte(raw), &values); err != nil || values == nil {
		return []string{}
	}
	return values
}

const sessionCols = `date, status, round, complete_datasets, incomplete_datasets, datasets,
	selection_done, next_retry_at, started_at, updated_at, finished_at`

func (r *ScheduleRepository) scanSession(scanner interface {
	Scan(dest ...any) error
}) (*model.ScheduleSession, error) {
	var sess model.ScheduleSession
	var completeRaw, incompleteRaw, datasetsRaw string
	var selectionDone bool
	if err := scanner.Scan(&sess.Date, &sess.Status, &sess.Round, &completeRaw,
		&incompleteRaw, &datasetsRaw, &selectionDone, &sess.NextRetryAt,
		&sess.StartedAt, &sess.UpdatedAt, &sess.FinishedAt); err != nil {
		return nil, err
	}
	sess.CompleteDatasets = decodeStrings(completeRaw)
	sess.IncompleteDatasets = decodeStrings(incompleteRaw)
	sess.Datasets = decodeStrings(datasetsRaw)
	sess.SelectionDone = selectionDone
	return &sess, nil
}

// GetSession returns the collection session for a date, or nil when absent.
func (r *ScheduleRepository) GetSession(ctx context.Context, date string) (*model.ScheduleSession, error) {
	row := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT `+sessionCols+` FROM schedule_sessions WHERE date=$1`, date)
	sess, err := r.scanSession(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return sess, err
}

// UpsertSession inserts or updates the collection session for a date. The date
// is the primary key, so a restart re-reads the same state instead of
// re-running the whole day.
func (r *ScheduleRepository) UpsertSession(ctx context.Context, sess *model.ScheduleSession) error {
	_, err := q(ctx, r.db).ExecContext(ctx,
		`INSERT INTO schedule_sessions
			(date, status, round, complete_datasets, incomplete_datasets, datasets,
			 selection_done, next_retry_at, started_at, updated_at, finished_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		 ON CONFLICT (date) DO UPDATE SET
			status=EXCLUDED.status,
			round=EXCLUDED.round,
			complete_datasets=EXCLUDED.complete_datasets,
			incomplete_datasets=EXCLUDED.incomplete_datasets,
			datasets=EXCLUDED.datasets,
			selection_done=EXCLUDED.selection_done,
			next_retry_at=EXCLUDED.next_retry_at,
			updated_at=EXCLUDED.updated_at,
			finished_at=EXCLUDED.finished_at`,
		sess.Date, sess.Status, sess.Round, encodeStrings(sess.CompleteDatasets),
		encodeStrings(sess.IncompleteDatasets), encodeStrings(sess.Datasets),
		sess.SelectionDone, sess.NextRetryAt, sess.StartedAt, sess.UpdatedAt,
		sess.FinishedAt,
	)
	return err
}
