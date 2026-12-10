package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/whaeon/record/internal/calendar"
	appdb "github.com/whaeon/record/internal/db"
	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/repository"
)

// defaultScheduleDatasets is the ordered set of datasets a scheduled pass
// collects before computing picks. securities is a snapshot (no date).
var defaultScheduleDatasets = []string{"securities", "daily_bars", "limit_pool", "free_float", "suspension"}

// Completeness thresholds. A dataset counts as "complete" for the day once it
// has at least this many canonical rows (daily_bars additionally requires
// coverage relative to the securities snapshot). These decide whether a session
// keeps retrying or is flagged for manual attention.
const (
	minSecuritiesRows = 500
	minDailyBarsRows  = 500
	minFreeFloatRows  = 500
	dailyBarsCoverage = 0.9
)

// marketLocation is the timezone the schedule is evaluated in. It is fixed so a
// container defaulting to UTC still fires at the configured Beijing time.
var marketLocation = loadMarketLocation()

func loadMarketLocation() *time.Location {
	if loc, err := time.LoadLocation("Asia/Shanghai"); err == nil {
		return loc
	}
	return time.FixedZone("CST", 8*60*60)
}

// ErrSchedulerBusy is returned when another execution is already in progress.
var ErrSchedulerBusy = fmt.Errorf("scheduler is busy")

// SchedulerService runs the post-close collection + selection pass on a timer
// and records every execution. All writes go through the default user schema;
// it never writes the datasource schema directly.
//
// A trading day is modeled as one collection session (schedule_sessions) that
// spans multiple retry rounds. Each round only collects the datasets still
// missing for the day, re-checks completeness, and either finishes (success) or
// schedules the next round. If the deadline passes while data is still missing,
// the session is flagged needs_attention and retries stop for the night.
type SchedulerService struct {
	db         *sql.DB
	ds         *DatasourceService
	selection  *SelectionService
	runs       *repository.ScheduleRepository
	strategies *repository.StrategyRepository
	userID     int64

	enabled       bool
	atTime        string
	deadline      string
	retryInterval time.Duration
	datasets      []string

	busy int32
	loop sync.Once
}

// NewSchedulerService builds the scheduler from environment configuration.
func NewSchedulerService(
	database *sql.DB,
	ds *DatasourceService,
	selection *SelectionService,
	runs *repository.ScheduleRepository,
	strategies *repository.StrategyRepository,
	userID int64,
) *SchedulerService {
	at := os.Getenv("SCHEDULE_TIME")
	if at == "" {
		at = "15:30"
	}
	deadline := os.Getenv("SCHEDULE_DEADLINE")
	if deadline == "" {
		deadline = "23:00"
	}
	interval := 15 * time.Minute
	if raw := os.Getenv("SCHEDULE_RETRY_INTERVAL_SECONDS"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			interval = time.Duration(v) * time.Second
		}
	}
	enabled := true
	if raw := os.Getenv("SCHEDULE_ENABLED"); raw != "" {
		if v, err := strconv.ParseBool(raw); err == nil {
			enabled = v
		}
	}
	datasets := defaultScheduleDatasets
	if raw := strings.TrimSpace(os.Getenv("SCHEDULE_DATASETS")); raw != "" {
		parts := []string{}
		for _, p := range strings.Split(raw, ",") {
			if p = strings.TrimSpace(p); p != "" {
				parts = append(parts, p)
			}
		}
		if len(parts) > 0 {
			datasets = parts
		}
	}
	return &SchedulerService{
		db:            database,
		ds:            ds,
		selection:     selection,
		runs:          runs,
		strategies:    strategies,
		userID:        userID,
		enabled:       enabled,
		atTime:        at,
		deadline:      deadline,
		retryInterval: interval,
		datasets:      datasets,
	}
}

// Start begins the background tick loop (no-op if already started).
func (s *SchedulerService) Start() {
	s.loop.Do(func() {
		if !s.enabled {
			log.Printf("scheduler: disabled via SCHEDULE_ENABLED")
			return
		}
		go s.tickLoop()
	})
}

// Config reports the effective config for the status page.
func (s *SchedulerService) Config() map[string]any {
	return map[string]any{
		"enabled":                s.enabled,
		"time":                   s.atTime,
		"deadline":               s.deadline,
		"retry_interval_seconds": int(s.retryInterval.Seconds()),
		"datasets":               s.datasets,
	}
}

func (s *SchedulerService) tickLoop() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	s.maybeFire(time.Now().In(marketLocation))
	for range ticker.C {
		s.maybeFire(time.Now().In(marketLocation))
	}
}

// maybeFire advances the day's session when it is due: after the start time,
// once the next retry time has arrived, and before the deadline. A finished
// session (success / needs_attention) never fires again. Busy CAS makes it
// idempotent across ticks and restarts.
func (s *SchedulerService) maybeFire(now time.Time) {
	date := now.Format("2006-01-02")
	if !calendar.IsTradingDay(date) {
		return
	}
	if now.Format("15:04") < s.atTime {
		return
	}
	ctx := context.Background()
	sess, err := s.loadSession(ctx, date)
	if err != nil {
		log.Printf("scheduler: load session %s: %v", date, err)
		return
	}
	if sess != nil {
		if sess.Status == "success" || sess.Status == "needs_attention" {
			return
		}
		// Past the deadline with data still missing: flag and stop for the night.
		if s.pastDeadline(now) {
			s.finalizeNeedsAttention(ctx, sess)
			return
		}
		if sess.NextRetryAt != "" {
			if t, perr := time.Parse(time.RFC3339, sess.NextRetryAt); perr == nil && now.Before(t.In(marketLocation)) {
				return
			}
		}
	}
	if _, err := s.Execute(ctx, date, "auto", nil); err != nil && !errors.Is(err, ErrSchedulerBusy) {
		log.Printf("scheduler: auto run %s: %v", date, err)
	}
}

// Execute runs one collection round and records it. trigger is auto / manual /
// retry. Auto rounds only collect datasets still missing for the day; manual and
// retry force a full pass. retryOf links a retry to the run it repeats.
func (s *SchedulerService) Execute(ctx context.Context, date, trigger string, retryOf *int64) (*model.ScheduleRun, error) {
	if !atomic.CompareAndSwapInt32(&s.busy, 0, 1) {
		return nil, ErrSchedulerBusy
	}
	defer atomic.StoreInt32(&s.busy, 0)

	if _, err := time.Parse("2006-01-02", date); err != nil {
		return nil, ErrInvalidDate
	}
	// Detach from request cancellation so a client disconnect never strands a
	// run in "running": the pass finalizes and records its outcome regardless.
	ctx = context.WithoutCancel(ctx)

	now := time.Now().In(marketLocation)
	sess, err := s.loadSession(ctx, date)
	if err != nil {
		return nil, err
	}
	if sess == nil {
		sess = &model.ScheduleSession{
			Date:               date,
			Status:             "pending",
			Round:              0,
			Datasets:           append([]string{}, s.datasets...),
			CompleteDatasets:   []string{},
			IncompleteDatasets: append([]string{}, s.datasets...),
			StartedAt:          nowISO(),
			UpdatedAt:          nowISO(),
		}
	}

	force := trigger != "auto"
	toFetch := s.datasetsToFetch(sess, force)
	round := sess.Round + 1

	run := &model.ScheduleRun{
		Date:      date,
		Trigger:   trigger,
		Status:    "running",
		StartedAt: nowISO(),
		RetryOf:   retryOf,
		Round:     round,
	}
	if err := s.withUserSchema(ctx, func(ctx context.Context) error {
		return s.runs.Create(ctx, run)
	}); err != nil {
		return nil, err
	}

	// Mark the session running before collecting so a crash mid-round is visible
	// as an in-progress session on restart (the next tick re-runs the round).
	sess.Status = "running"
	sess.Round = round
	sess.UpdatedAt = nowISO()
	if err := s.withUserSchema(ctx, func(ctx context.Context) error {
		return s.runs.UpsertSession(ctx, sess)
	}); err != nil {
		return nil, err
	}

	steps := s.collectDatasets(ctx, date, toFetch)
	complete, incomplete, cerr := s.completeness(ctx, date, sess.Datasets)
	if cerr != nil {
		// A read failure here must not lose the collected rows; record it and
		// treat the day as still incomplete so the next round re-checks.
		log.Printf("scheduler: completeness %s: %v", date, cerr)
		complete, incomplete = sess.CompleteDatasets, sess.IncompleteDatasets
	}

	sess.Round = round
	sess.CompleteDatasets = complete
	sess.IncompleteDatasets = incomplete
	sess.UpdatedAt = nowISO()

	var runErr error
	if len(incomplete) == 0 {
		if !sess.SelectionDone {
			selStep, selErr := s.runSelection(ctx, date)
			steps = append(steps, selStep)
			if selErr == nil {
				sess.SelectionDone = true
			} else {
				runErr = selErr
			}
		}
		if sess.SelectionDone {
			sess.Status = "success"
		} else {
			sess.Status = "needs_attention"
		}
		sess.FinishedAt = nowISO()
		sess.NextRetryAt = ""
	} else {
		next := now.Add(s.retryInterval)
		if !next.Before(s.deadlineTime(date)) {
			// No further round fits before the deadline: flag for attention.
			sess.Status = "needs_attention"
			sess.FinishedAt = nowISO()
			sess.NextRetryAt = ""
		} else {
			sess.Status = "pending"
			sess.NextRetryAt = next.UTC().Format(time.RFC3339)
		}
	}

	run.Steps = steps
	run.FinishedAt = nowISO()
	switch {
	case runErr != nil:
		run.Status = "failed"
		run.Error = runErr.Error()
	case anyStatus(steps, "failed"):
		run.Status = "failed"
		run.Error = firstError(steps)
	case anyStatus(steps, "skipped"):
		run.Status = "skipped"
	default:
		run.Status = "success"
	}

	if uerr := s.withUserSchema(ctx, func(ctx context.Context) error {
		return s.runs.Update(ctx, run)
	}); uerr != nil {
		return run, uerr
	}
	if serr := s.withUserSchema(ctx, func(ctx context.Context) error {
		return s.runs.UpsertSession(ctx, sess)
	}); serr != nil {
		return run, serr
	}
	return run, nil
}

// datasetsToFetch returns the datasets this round should collect. Auto rounds
// skip datasets already complete for the day; forced rounds collect them all.
func (s *SchedulerService) datasetsToFetch(sess *model.ScheduleSession, force bool) []string {
	if force || len(sess.CompleteDatasets) == 0 {
		return append([]string{}, sess.Datasets...)
	}
	done := make(map[string]struct{}, len(sess.CompleteDatasets))
	for _, d := range sess.CompleteDatasets {
		done[d] = struct{}{}
	}
	out := make([]string, 0, len(sess.Datasets))
	for _, d := range sess.Datasets {
		if _, ok := done[d]; !ok {
			out = append(out, d)
		}
	}
	return out
}

// collectDatasets fetches each dataset serially and returns per-dataset steps.
func (s *SchedulerService) collectDatasets(ctx context.Context, date string, datasets []string) []model.ScheduleStep {
	if !s.ds.Enabled() {
		return []model.ScheduleStep{{
			Name:   "datasource",
			Status: "skipped",
			Detail: "data source service unavailable",
		}}
	}
	steps := make([]model.ScheduleStep, 0, len(datasets))
	for _, dataset := range datasets {
		step := model.ScheduleStep{Name: dataset}
		params := map[string]any{}
		if dataset != "securities" {
			params["date"] = date
		}
		res, err := s.ds.Fetch(ctx, dataset, params)
		if err != nil {
			step.Status = "failed"
			step.Error = err.Error()
		} else {
			step.Status = "success"
			step.Rows = res.RowsWritten
			step.RunID = res.RunID
		}
		steps = append(steps, step)
	}
	return steps
}

// runSelection computes auto metrics once every dataset is complete for the day.
func (s *SchedulerService) runSelection(ctx context.Context, date string) (model.ScheduleStep, error) {
	sel := model.ScheduleStep{Name: "selection"}
	var results []model.SelectionResult
	err := s.withUserSchema(ctx, func(ctx context.Context) error {
		res, err := s.selection.RunAutoMetrics(ctx, AutoMetricsRequest{Date: date}, s.strategies.List)
		results = res
		return err
	})
	if err != nil {
		sel.Status = "failed"
		sel.Error = err.Error()
		if err == ErrNoSelectionData {
			return sel, fmt.Errorf("selection: no data for %s", date)
		}
		return sel, fmt.Errorf("selection: %w", err)
	}
	sel.Status = "success"
	sel.Rows = len(results)
	return sel, nil
}

// completeness reports which datasets have enough canonical rows for the day.
func (s *SchedulerService) completeness(ctx context.Context, date string, datasets []string) (complete, incomplete []string, err error) {
	counts := make(map[string]int, len(datasets))
	for _, d := range datasets {
		dv, derr := s.ds.DatasetVersion(ctx, d, date)
		if derr != nil {
			return nil, nil, derr
		}
		counts[d] = dv.Rows
	}
	secRows := counts["securities"]
	for _, d := range datasets {
		if datasetComplete(d, counts[d], secRows) {
			complete = append(complete, d)
		} else {
			incomplete = append(incomplete, d)
		}
	}
	return complete, incomplete, nil
}

func datasetComplete(dataset string, rows, secRows int) bool {
	switch dataset {
	case "securities":
		return rows >= minSecuritiesRows
	case "daily_bars":
		floor := minDailyBarsRows
		if secRows > 0 {
			if cov := int(float64(secRows) * dailyBarsCoverage); cov > floor {
				floor = cov
			}
		}
		return rows >= floor
	case "limit_pool":
		return rows >= 1
	case "free_float":
		return rows >= minFreeFloatRows
	case "suspension":
		// "No suspended stocks" is a valid state; a successful (possibly empty)
		// snapshot always counts as complete.
		return true
	default:
		return rows > 0
	}
}

func (s *SchedulerService) deadlineTime(date string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", date+" "+s.deadline, marketLocation)
	if err != nil {
		// Fall back to end of day if the configured deadline is malformed.
		t, _ = time.ParseInLocation("2006-01-02 15:04", date+" 23:59", marketLocation)
	}
	return t
}

func (s *SchedulerService) pastDeadline(now time.Time) bool {
	return !now.Before(s.deadlineTime(now.Format("2006-01-02")))
}

func (s *SchedulerService) finalizeNeedsAttention(ctx context.Context, sess *model.ScheduleSession) {
	sess.Status = "needs_attention"
	sess.FinishedAt = nowISO()
	sess.NextRetryAt = ""
	sess.UpdatedAt = nowISO()
	if err := s.withUserSchema(ctx, func(ctx context.Context) error {
		return s.runs.UpsertSession(ctx, sess)
	}); err != nil {
		log.Printf("scheduler: finalize %s: %v", sess.Date, err)
	}
}

func (s *SchedulerService) loadSession(ctx context.Context, date string) (*model.ScheduleSession, error) {
	var sess *model.ScheduleSession
	err := s.withUserSchema(ctx, func(ctx context.Context) error {
		got, err := s.runs.GetSession(ctx, date)
		sess = got
		return err
	})
	return sess, err
}

// Session returns the collection session for a date (defaults to today in the
// market timezone). Returns nil when no session exists yet.
func (s *SchedulerService) Session(ctx context.Context, date string) (*model.ScheduleSession, error) {
	if date == "" {
		date = time.Now().In(marketLocation).Format("2006-01-02")
	}
	return s.loadSession(ctx, date)
}

// ListRuns returns recent runs (newest first) from the default user schema.
func (s *SchedulerService) ListRuns(ctx context.Context, limit int) ([]model.ScheduleRun, error) {
	var out []model.ScheduleRun
	err := s.withUserSchema(ctx, func(ctx context.Context) error {
		list, err := s.runs.List(ctx, limit)
		out = list
		return err
	})
	return out, err
}

// Retry re-runs a previous run's date. An explicit dateOverride wins; otherwise
// the original run's date is reused. The new run links back via retry_of.
func (s *SchedulerService) Retry(ctx context.Context, id int64, dateOverride string) (*model.ScheduleRun, error) {
	var original *model.ScheduleRun
	err := s.withUserSchema(ctx, func(ctx context.Context) error {
		run, err := s.runs.Get(ctx, id)
		original = run
		return err
	})
	if err != nil {
		return nil, err
	}
	if original == nil {
		return nil, ErrNotFound
	}
	date := original.Date
	if dateOverride != "" {
		date = dateOverride
	}
	retryOf := original.ID
	return s.Execute(ctx, date, "retry", &retryOf)
}

func anyStatus(steps []model.ScheduleStep, status string) bool {
	for _, st := range steps {
		if st.Status == status {
			return true
		}
	}
	return false
}

func firstError(steps []model.ScheduleStep) string {
	for _, st := range steps {
		if st.Status == "failed" && st.Error != "" {
			return st.Name + ": " + st.Error
		}
	}
	return ""
}

// withUserSchema runs fn against the default user's schema by pinning a
// connection's search_path into the context.
func (s *SchedulerService) withUserSchema(ctx context.Context, fn func(context.Context) error) error {
	schema := appdb.SchemaName(s.userID)
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SET search_path TO public`)
		_ = conn.Close()
	}()
	if _, err := conn.ExecContext(ctx, `SET search_path TO `+appdb.QuoteIdent(schema)); err != nil {
		return err
	}
	return fn(appdb.ContextWithConn(ctx, conn))
}
