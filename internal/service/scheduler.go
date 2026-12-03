package service

import (
	"context"
	"database/sql"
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
var defaultScheduleDatasets = []string{"securities", "daily_bars", "limit_pool", "free_float"}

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
type SchedulerService struct {
	db         *sql.DB
	ds         *DatasourceService
	selection  *SelectionService
	runs       *repository.ScheduleRepository
	strategies *repository.StrategyRepository
	userID     int64

	enabled  bool
	atTime   string
	datasets []string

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
		at = "15:10"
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
		db:         database,
		ds:         ds,
		selection:  selection,
		runs:       runs,
		strategies: strategies,
		userID:     userID,
		enabled:    enabled,
		atTime:     at,
		datasets:   datasets,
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
		"enabled":  s.enabled,
		"time":     s.atTime,
		"datasets": s.datasets,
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

// maybeFire triggers at most one auto run per trading day once the configured
// time has passed. AutoExists makes it idempotent across ticks/restarts.
func (s *SchedulerService) maybeFire(now time.Time) {
	date := now.Format("2006-01-02")
	if !calendar.IsTradingDay(date) {
		return
	}
	if now.Format("15:04") < s.atTime {
		return
	}
	ctx := context.Background()
	exists, err := s.autoExists(ctx, date)
	if err != nil {
		log.Printf("scheduler: check auto run %s: %v", date, err)
		return
	}
	if exists {
		return
	}
	if _, err := s.Execute(ctx, date, "auto", nil); err != nil {
		log.Printf("scheduler: auto run %s: %v", date, err)
	}
}

func (s *SchedulerService) autoExists(ctx context.Context, date string) (bool, error) {
	var exists bool
	err := s.withUserSchema(ctx, func(ctx context.Context) error {
		ok, err := s.runs.AutoExists(ctx, date)
		exists = ok
		return err
	})
	return exists, err
}

// Execute runs one collection + selection pass and records it. trigger is auto /
// manual / retry. retryOf links a retry to the run it repeats.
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

	run := &model.ScheduleRun{
		Date:      date,
		Trigger:   trigger,
		Status:    "running",
		StartedAt: nowISO(),
		RetryOf:   retryOf,
	}
	if err := s.withUserSchema(ctx, func(ctx context.Context) error {
		return s.runs.Create(ctx, run)
	}); err != nil {
		return nil, err
	}

	steps, runErr := s.runPass(ctx, date)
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
	return run, nil
}

// runPass collects the configured datasets then computes auto metrics.
func (s *SchedulerService) runPass(ctx context.Context, date string) ([]model.ScheduleStep, error) {
	if !s.ds.Enabled() {
		return []model.ScheduleStep{{
			Name:   "datasource",
			Status: "skipped",
			Detail: "data source service unavailable",
		}}, nil
	}

	steps := make([]model.ScheduleStep, 0, len(s.datasets)+1)
	dailyOK := true
	for _, dataset := range s.datasets {
		step := model.ScheduleStep{Name: dataset}
		params := map[string]any{}
		if dataset != "securities" {
			params["date"] = date
		}
		res, err := s.ds.Fetch(ctx, dataset, params)
		if err != nil {
			step.Status = "failed"
			step.Error = err.Error()
			if dataset == "daily_bars" {
				dailyOK = false
			}
		} else {
			step.Status = "success"
			step.Rows = res.RowsWritten
			step.RunID = res.RunID
		}
		steps = append(steps, step)
	}

	sel := model.ScheduleStep{Name: "selection"}
	if !dailyOK {
		sel.Status = "failed"
		sel.Error = "daily_bars collection failed; selection skipped"
		steps = append(steps, sel)
		return steps, fmt.Errorf("daily_bars collection failed")
	}

	var results []model.SelectionResult
	err := s.withUserSchema(ctx, func(ctx context.Context) error {
		res, err := s.selection.RunAutoMetrics(ctx, AutoMetricsRequest{Date: date}, s.strategies.List)
		results = res
		return err
	})
	if err != nil {
		sel.Status = "failed"
		sel.Error = err.Error()
		steps = append(steps, sel)
		if err == ErrNoSelectionData {
			return steps, fmt.Errorf("selection: no data for %s", date)
		}
		return steps, fmt.Errorf("selection: %w", err)
	}
	sel.Status = "success"
	sel.Rows = len(results)
	steps = append(steps, sel)
	return steps, nil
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
