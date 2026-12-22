package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/whaeon/record/internal/calendar"
	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/repository"
)

// contractTTL bounds how often the scheduler re-reads the dataset contract from
// the datasource service. The contract changes only on deploy, so a few minutes
// of staleness is harmless and keeps each tick cheap.
const contractTTL = 5 * time.Minute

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

// ErrBackfillActive is returned when a backfill job is already pending/running.
var ErrBackfillActive = fmt.Errorf("a backfill job is already in progress")

// ErrInvalidBackfill wraps backfill request validation failures.
var ErrInvalidBackfill = fmt.Errorf("invalid backfill request")

// SchedulerService runs the post-close collection + selection pass on a timer
// and records every execution. Public collection/backfill records are anchored
// to the platform schema (default user id); user-level tasks (auto selection,
// screening history) run in each active user's own schema.
//
// A trading day is modeled as one collection session (schedule_sessions) that
// spans multiple retry rounds. Each round only collects the datasets still
// missing for the day, re-checks completeness, and either finishes (success) or
// schedules the next round. If the deadline passes while data is still missing,
// the session is flagged needs_attention and retries stop for the night.
type SchedulerService struct {
	db             *sql.DB
	ds             *DatasourceService
	selection      *SelectionService
	runs           *repository.ScheduleRepository
	strategies     *repository.StrategyRepository
	platformUserID int64
	// activeUsersFn is an optional test seam; production lists active rows in
	// public.users directly.
	activeUsersFn func(context.Context) ([]int64, error)

	enabled       bool
	atTime        string
	deadline      string
	retryInterval time.Duration
	// explicitDatasets is SCHEDULE_DATASETS when set: an explicit include list
	// applied over the contract's default schedule. nil means "use the contract".
	explicitDatasets []string

	contractMu  sync.RWMutex
	contract    []DatasetContract
	contractAt  time.Time
	contractErr error
	datasets    []string
	defaults    []string
	excluded    []string
	unknown     []string

	busy int32
	loop sync.Once
	// Coverage self-heal runs once at startup and again after every backfill.
	healOnce sync.Once

	// Backfill jobs: one worker processes one job at a time and shares the
	// scheduler busy flag so upstream is never pressed concurrently.
	backfill     *repository.BackfillRepository
	backfillOnce sync.Once
	backfillWake chan struct{}

	// Strategy-screening jobs (T-99): one worker, one day at a time.
	screening     *repository.ScreeningRepository
	screeningOnce sync.Once
	screeningWake chan struct{}

	// Automatic historical backfill planner (T-85).
	autoEnabled      bool
	autoWindow       string
	autoStartMin     int
	autoEndMin       int
	autoMaxUnits     int
	autoLookbackDays int
	autoRangeDays    int
	autoMaxAttempts  int
	autoExplicit     []string
	autoDatasets     []string
	autoExcluded     []string
	autoUnknown      []string
	autoPaused       bool
	autoMu           sync.Mutex
	autoUnitsDay     string
	autoUnitsToday   int
	autoRetried      map[int64]bool
	autoLastPlan     string
	autoLastRun      time.Time
	autoCursor       int
	autoOnce         sync.Once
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
	if raw := strings.TrimSpace(os.Getenv("SCHEDULE_RETRY_INTERVAL_SECONDS")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			interval = time.Duration(v) * time.Second
		} else {
			log.Printf("scheduler: WARNING invalid SCHEDULE_RETRY_INTERVAL_SECONDS=%q; using default %s", raw, interval)
		}
	}
	enabled := envBool("SCHEDULE_ENABLED", true)
	explicit := splitEnvList("SCHEDULE_DATASETS")
	autoEnabled := envBool("AUTO_BACKFILL_ENABLED", true)
	autoWindow := strings.TrimSpace(os.Getenv("AUTO_BACKFILL_WINDOW"))
	if autoWindow == "" {
		autoWindow = "20:00-08:00"
	} else if !validWindow(autoWindow) {
		log.Printf("scheduler: WARNING invalid AUTO_BACKFILL_WINDOW=%q; using default 20:00-08:00", autoWindow)
		autoWindow = "20:00-08:00"
	}
	autoStartMin, autoEndMin := parseWindowMinutes(autoWindow)
	autoMaxUnits := envInt("AUTO_BACKFILL_MAX_UNITS_PER_DAY", 200)
	autoLookback := envInt("AUTO_BACKFILL_LOOKBACK_DAYS", 365)
	autoRange := envInt("AUTO_BACKFILL_RANGE_DAYS", 20)
	autoAttempts := envInt("AUTO_BACKFILL_MAX_ATTEMPTS", 3)
	autoExplicit := splitEnvList("AUTO_BACKFILL_DATASETS")
	return &SchedulerService{
		db:               database,
		ds:               ds,
		selection:        selection,
		runs:             runs,
		strategies:       strategies,
		platformUserID:   userID,
		enabled:          enabled,
		atTime:           at,
		deadline:         deadline,
		retryInterval:    interval,
		explicitDatasets: explicit,
		backfill:         repository.NewBackfillRepository(database),
		backfillWake:     make(chan struct{}, 1),
		screening:        repository.NewScreeningRepository(database),
		screeningWake:    make(chan struct{}, 1),
		autoEnabled:      autoEnabled,
		autoWindow:       autoWindow,
		autoStartMin:     autoStartMin,
		autoEndMin:       autoEndMin,
		autoMaxUnits:     autoMaxUnits,
		autoLookbackDays: autoLookback,
		autoRangeDays:    autoRange,
		autoMaxAttempts:  autoAttempts,
		autoExplicit:     autoExplicit,
		autoRetried:      map[int64]bool{},
	}
}

// envInt reads a positive integer env var with a default, warning on invalid input.
func envInt(key string, def int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		log.Printf("scheduler: WARNING invalid %s=%q; using default %d", key, raw, def)
		return def
	}
	return v
}

func envBool(key string, def bool) bool {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		log.Printf("scheduler: WARNING invalid %s=%q; using default %v", key, raw, def)
		return def
	}
	return v
}

func splitEnvList(key string) []string {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return nil
	}
	out := make([]string, 0)
	for _, part := range strings.Split(raw, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func validWindow(raw string) bool {
	parts := strings.Split(raw, "-")
	if len(parts) != 2 {
		return false
	}
	_, ok1 := parseHHMM(parts[0])
	_, ok2 := parseHHMM(parts[1])
	return ok1 && ok2
}

// parseWindowMinutes parses "HH:MM-HH:MM" into start/end minutes.
func parseWindowMinutes(raw string) (int, int) {
	parts := strings.Split(raw, "-")
	if len(parts) != 2 {
		return 20 * 60, 8 * 60
	}
	start, ok1 := parseHHMM(parts[0])
	end, ok2 := parseHHMM(parts[1])
	if !ok1 || !ok2 {
		return 20 * 60, 8 * 60
	}
	return start, end
}

func parseHHMM(raw string) (int, bool) {
	parts := strings.Split(strings.TrimSpace(raw), ":")
	if len(parts) != 2 {
		return 0, false
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

// Start begins the background tick loop (no-op if already started).
func (s *SchedulerService) Start() {
	// Repair the coverage ledger from the canonical tables before anything
	// reads it: the health page and the backfill planner both trust the ledger.
	s.healOnce.Do(func() {
		go func() {
			if _, err := s.ds.HealCoverage(context.Background(), true); err != nil {
				log.Printf("coverage heal: %v", err)
			}
		}()
	})
	// The backfill worker runs regardless of whether the auto schedule is
	// enabled: manual backfills must still work on demand.
	s.backfillOnce.Do(func() {
		go s.backfillLoop()
	})
	s.screeningOnce.Do(func() {
		go s.screeningLoop()
		// Fill snapshots missed while the process was down (bounded, complete
		// days only).
		go s.EnsureRecentScreening(context.Background(), 3)
	})
	s.autoOnce.Do(func() {
		go s.autoBackfillLoop()
	})
	s.loop.Do(func() {
		if !s.enabled {
			log.Printf("scheduler: disabled via SCHEDULE_ENABLED")
			return
		}
		// Load the contract once at startup so misconfiguration is visible in
		// the logs even before the first collection round.
		s.syncContract(context.Background())
		go s.tickLoop()
	})
}

// Config reports the effective config for the status page.
func (s *SchedulerService) Config(ctx context.Context) map[string]any {
	s.syncContract(ctx)
	datasets, defaults, excluded, unknown, contractErr, fetchedAt := s.contractState()
	status := "ok"
	errText := ""
	if contractErr != nil {
		status = "unavailable"
		errText = contractErr.Error()
	}
	fetched := ""
	if !fetchedAt.IsZero() {
		fetched = fetchedAt.UTC().Format(time.RFC3339)
	}
	explicit := append([]string{}, s.explicitDatasets...)
	return map[string]any{
		"enabled":                s.enabled,
		"time":                   s.atTime,
		"deadline":               s.deadline,
		"retry_interval_seconds": int(s.retryInterval.Seconds()),
		"datasets":               datasets,
		"default_datasets":       defaults,
		"excluded_datasets":      excluded,
		"unknown_override":       unknown,
		"explicit_override":      explicit,
		"contract": map[string]any{
			"status":     status,
			"error":      errText,
			"fetched_at": fetched,
		},
	}
}

// syncContract refreshes the dataset contract from the datasource service when
// the cached copy is stale. Failures keep the last good contract so a transient
// outage does not erase the schedule; the error is surfaced in Config instead.
func (s *SchedulerService) syncContract(ctx context.Context) {
	s.contractMu.RLock()
	fresh := !s.contractAt.IsZero() && time.Since(s.contractAt) < contractTTL
	s.contractMu.RUnlock()
	if fresh {
		return
	}
	if !s.ds.Enabled() {
		s.setContractErr(ErrDatasourceUnavailable)
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	list, err := s.ds.Contract(cctx)
	if err != nil {
		s.setContractErr(err)
		return
	}
	s.applyContract(list)
}

func (s *SchedulerService) setContractErr(err error) {
	s.contractMu.Lock()
	changed := s.contractErr == nil || s.contractErr.Error() != err.Error()
	s.contractErr = err
	s.contractMu.Unlock()
	if changed {
		log.Printf("scheduler: dataset contract unavailable: %v", err)
	}
}

func (s *SchedulerService) applyContract(list []DatasetContract) {
	effective, excluded, unknown := resolveScheduleDatasets(list, s.explicitDatasets)
	defaults := make([]string, 0, len(list))
	for _, c := range list {
		if c.DefaultScheduled {
			defaults = append(defaults, c.Name)
		}
	}
	autoEffective, autoExcluded, autoUnknown := resolveAutoBackfillDatasets(list, s.autoExplicit)
	s.contractMu.Lock()
	s.contract = list
	s.contractAt = time.Now()
	s.contractErr = nil
	s.datasets = effective
	s.defaults = defaults
	s.excluded = excluded
	s.unknown = unknown
	s.autoDatasets = autoEffective
	s.autoExcluded = autoExcluded
	s.autoUnknown = autoUnknown
	s.contractMu.Unlock()
	s.logContractWarnings()
}

// logContractWarnings makes a misconfiguration loud. A dataset the contract
// marks as auto-collected but that is excluded by SCHEDULE_DATASETS is a
// deliberate override, but it must never be silent.
func (s *SchedulerService) logContractWarnings() {
	s.contractMu.RLock()
	excluded := append([]string{}, s.excluded...)
	unknown := append([]string{}, s.unknown...)
	autoExcluded := append([]string{}, s.autoExcluded...)
	autoUnknown := append([]string{}, s.autoUnknown...)
	s.contractMu.RUnlock()
	if len(excluded) > 0 {
		log.Printf("scheduler: WARNING SCHEDULE_DATASETS excludes auto-scheduled datasets: %s", strings.Join(excluded, ", "))
	}
	if len(unknown) > 0 {
		log.Printf("scheduler: WARNING SCHEDULE_DATASETS names unknown datasets: %s", strings.Join(unknown, ", "))
	}
	if len(autoExcluded) > 0 {
		log.Printf("scheduler: WARNING AUTO_BACKFILL_DATASETS excludes auto-backfill datasets: %s", strings.Join(autoExcluded, ", "))
	}
	if len(autoUnknown) > 0 {
		log.Printf("scheduler: WARNING AUTO_BACKFILL_DATASETS names unknown datasets: %s", strings.Join(autoUnknown, ", "))
	}
}

func (s *SchedulerService) contractState() (datasets, defaults, excluded, unknown []string, contractErr error, at time.Time) {
	s.contractMu.RLock()
	defer s.contractMu.RUnlock()
	return append([]string{}, s.datasets...),
		append([]string{}, s.defaults...),
		append([]string{}, s.excluded...),
		append([]string{}, s.unknown...),
		s.contractErr,
		s.contractAt
}

// contractMap returns the current contract keyed by dataset name.
func (s *SchedulerService) contractMap() map[string]DatasetContract {
	s.contractMu.RLock()
	defer s.contractMu.RUnlock()
	out := make(map[string]DatasetContract, len(s.contract))
	for _, c := range s.contract {
		out[c.Name] = c
	}
	return out
}

// scheduleDatasets returns the effective dataset list for a round.
func (s *SchedulerService) scheduleDatasets() []string {
	s.contractMu.RLock()
	defer s.contractMu.RUnlock()
	return append([]string{}, s.datasets...)
}

// resolveScheduleDatasets applies SCHEDULE_DATASETS as an explicit include list
// over the contract's default schedule, preserving contract order.
func resolveScheduleDatasets(list []DatasetContract, explicit []string) (effective, excluded, unknown []string) {
	if len(explicit) == 0 {
		for _, c := range list {
			if c.DefaultScheduled {
				effective = append(effective, c.Name)
			}
		}
		return effective, nil, nil
	}
	want := make(map[string]struct{}, len(explicit))
	for _, name := range explicit {
		want[name] = struct{}{}
	}
	known := make(map[string]struct{}, len(list))
	for _, c := range list {
		known[c.Name] = struct{}{}
		if _, ok := want[c.Name]; ok {
			effective = append(effective, c.Name)
		} else if c.DefaultScheduled {
			excluded = append(excluded, c.Name)
		}
	}
	for _, name := range explicit {
		if _, ok := known[name]; !ok {
			unknown = append(unknown, name)
		}
	}
	return effective, excluded, unknown
}

// resolveAutoBackfillDatasets derives the automatic backfill set from the
// dataset contract (auto_backfill is the default set, explicit env is an
// include override). Unknown names and excluded defaults stay visible.
func resolveAutoBackfillDatasets(list []DatasetContract, explicit []string) (effective, excluded, unknown []string) {
	if len(explicit) == 0 {
		for _, c := range list {
			if c.AutoBackfill {
				effective = append(effective, c.Name)
			}
		}
		return effective, nil, nil
	}
	want := make(map[string]struct{}, len(explicit))
	for _, name := range explicit {
		want[name] = struct{}{}
	}
	known := make(map[string]struct{}, len(list))
	for _, c := range list {
		known[c.Name] = struct{}{}
		if _, ok := want[c.Name]; ok {
			effective = append(effective, c.Name)
		} else if c.AutoBackfill {
			excluded = append(excluded, c.Name)
		}
	}
	for _, name := range explicit {
		if _, ok := known[name]; !ok {
			unknown = append(unknown, name)
		}
	}
	return effective, excluded, unknown
}

func (s *SchedulerService) autoBackfillState() (datasets, excluded, unknown []string) {
	s.contractMu.RLock()
	defer s.contractMu.RUnlock()
	return append([]string{}, s.autoDatasets...),
		append([]string{}, s.autoExcluded...),
		append([]string{}, s.autoUnknown...)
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
	s.syncContract(ctx)
	if len(s.scheduleDatasets()) == 0 {
		// No contract and no override: nothing to collect. Do not create a
		// session, so a later successful contract load can start the day cleanly.
		return
	}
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
	if _, err := s.Execute(ctx, date, "auto", nil, false); err != nil && !errors.Is(err, ErrSchedulerBusy) {
		log.Printf("scheduler: auto run %s: %v", date, err)
	}
}

// Execute runs one collection round and records it. trigger is auto / manual /
// retry. Every trigger only collects what the day is missing; “force“ is the
// explicit "collect everything again and replace it" switch. retryOf links a
// retry to the run it repeats.
func (s *SchedulerService) Execute(ctx context.Context, date, trigger string, retryOf *int64, force bool) (*model.ScheduleRun, error) {
	if _, err := time.Parse("2006-01-02", date); err != nil {
		return nil, ErrInvalidDate
	}
	// A non-trading day has no market data to collect. This guard covers manual
	// runs and retries (the automatic tick loop already skips closed days) and
	// prevents a holiday/weekend from fanning out a full-market daily_bars fetch.
	// It runs before the busy CAS so a closed day is skipped even while a
	// backfill/correction holds the scheduler lock.
	if !calendar.IsTradingDay(date) {
		return s.skipRun(ctx, date, trigger, retryOf, "非交易日，跳过采集")
	}
	if !s.acquire() {
		return nil, ErrSchedulerBusy
	}
	defer s.release()

	// Detach from request cancellation so a client disconnect never strands a
	// run in "running": the pass finalizes and records its outcome regardless.
	ctx = context.WithoutCancel(ctx)

	// Refresh the contract if needed. Without one we cannot know which datasets
	// to collect or how to judge completeness, so record a skipped round instead
	// of silently treating the day as complete.
	s.syncContract(ctx)
	datasets := s.scheduleDatasets()
	if len(datasets) == 0 {
		return s.skipRun(ctx, date, trigger, retryOf, "dataset contract unavailable; no schedulable datasets")
	}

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
			Datasets:           append([]string{}, datasets...),
			CompleteDatasets:   []string{},
			IncompleteDatasets: append([]string{}, datasets...),
			StartedAt:          nowISO(),
			UpdatedAt:          nowISO(),
		}
	}
	// The contract is authoritative: pick up newly registered datasets even for
	// a session that was created earlier in the day.
	sess.Datasets = append([]string{}, datasets...)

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
	if err := s.withPlatformSchema(ctx, func(ctx context.Context) error {
		return s.runs.Create(ctx, run)
	}); err != nil {
		return nil, err
	}

	// Mark the session running before collecting so a crash mid-round is visible
	// as an in-progress session on restart (the next tick re-runs the round).
	sess.Status = "running"
	sess.Round = round
	sess.UpdatedAt = nowISO()
	if err := s.withPlatformSchema(ctx, func(ctx context.Context) error {
		return s.runs.UpsertSession(ctx, sess)
	}); err != nil {
		return nil, err
	}

	steps := s.collectDatasets(ctx, date, toFetch, force)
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
			selSteps, selErr := s.runSelectionAllUsers(ctx, date)
			steps = append(steps, selSteps...)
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

	if uerr := s.withPlatformSchema(ctx, func(ctx context.Context) error {
		return s.runs.Update(ctx, run)
	}); uerr != nil {
		return run, uerr
	}
	if serr := s.withPlatformSchema(ctx, func(ctx context.Context) error {
		return s.runs.UpsertSession(ctx, sess)
	}); serr != nil {
		return run, serr
	}
	return run, nil
}

// skipRun records a round that could not run (e.g. the dataset contract is
// unavailable) without touching the day's session state.
func (s *SchedulerService) skipRun(ctx context.Context, date, trigger string, retryOf *int64, reason string) (*model.ScheduleRun, error) {
	run := &model.ScheduleRun{
		Date:      date,
		Trigger:   trigger,
		Status:    "skipped",
		StartedAt: nowISO(),
		RetryOf:   retryOf,
		Error:     reason,
		Steps: []model.ScheduleStep{{
			Name:   "datasource",
			Status: "skipped",
			Detail: reason,
		}},
	}
	if err := s.withPlatformSchema(ctx, func(ctx context.Context) error {
		return s.runs.Create(ctx, run)
	}); err != nil {
		return nil, err
	}
	run.FinishedAt = nowISO()
	if err := s.withPlatformSchema(ctx, func(ctx context.Context) error {
		return s.runs.Update(ctx, run)
	}); err != nil {
		return run, err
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
func (s *SchedulerService) collectDatasets(ctx context.Context, date string, datasets []string, force bool) []model.ScheduleStep {
	if !s.ds.Enabled() {
		return []model.ScheduleStep{{
			Name:   "datasource",
			Status: "skipped",
			Detail: "data source service unavailable",
		}}
	}
	steps := make([]model.ScheduleStep, 0, len(datasets))
	contract := s.contractMap()
	for _, dataset := range datasets {
		step := model.ScheduleStep{Name: dataset}
		params := map[string]any{}
		if spec, ok := contract[dataset]; !ok || !spec.Snapshot {
			params["date"] = date
		}
		if force {
			// The datasource service treats force as "re-fetch and replace";
			// without it a complete day is skipped before any upstream call.
			params["force"] = true
		}
		res, err := s.ds.Fetch(ctx, dataset, params)
		if err != nil {
			step.Status = "failed"
			step.Error = err.Error()
		} else if res.Skipped != "" {
			// Already complete: no upstream call, no rows. Visible instead of a
			// misleading "success 0 rows".
			step.Status = "skipped"
			step.Detail = "already complete"
		} else {
			step.Status = "success"
			step.Rows = res.RowsWritten
			step.RunID = res.RunID
		}
		steps = append(steps, step)
	}
	return steps
}

// runSelectionAllUsers computes auto metrics in every active user schema once
// the platform-level collection is complete. Public market data is fetched
// only once by Execute; this fan-out only reads it and writes user-scoped data.
func (s *SchedulerService) runSelectionAllUsers(ctx context.Context, date string) ([]model.ScheduleStep, error) {
	userIDs, err := s.activeUserIDs(ctx)
	if err != nil {
		log.Printf("scheduler: task=selection date=%s list_active_users: %v", date, err)
		return []model.ScheduleStep{{
			Name:   "selection",
			Status: "failed",
			Error:  err.Error(),
		}}, fmt.Errorf("selection: list active users: %w", err)
	}
	return s.runSelectionForUsers(ctx, date, userIDs)
}

// runSelectionForUsers runs auto selection independently per user schema. One
// user's failure is logged and recorded but never stops the remaining users.
func (s *SchedulerService) runSelectionForUsers(ctx context.Context, date string, userIDs []int64) ([]model.ScheduleStep, error) {
	if len(userIDs) == 0 {
		return []model.ScheduleStep{{
			Name:   "selection",
			Status: "success",
			Detail: "no active users",
		}}, nil
	}
	steps := make([]model.ScheduleStep, 0, len(userIDs))
	var errs []error
	for _, uid := range userIDs {
		sel := model.ScheduleStep{Name: fmt.Sprintf("selection:user_%d", uid)}
		var results []model.SelectionResult
		err := s.withUserSchema(ctx, uid, func(ctx context.Context) error {
			res, rerr := s.selection.RunAutoMetrics(ctx, AutoMetricsRequest{Date: date}, s.strategies.List)
			results = res
			return rerr
		})
		if err != nil {
			if errors.Is(err, ErrNoActiveStrategies) {
				// A user with no enabled strategies has nothing to screen; this
				// is a normal no-op, not a failure of the platform session.
				sel.Status = "success"
				sel.Detail = fmt.Sprintf("user_id=%d no active strategies", uid)
				steps = append(steps, sel)
				continue
			}
			sel.Status = "failed"
			sel.Error = err.Error()
			sel.Detail = fmt.Sprintf("user_id=%d", uid)
			log.Printf("scheduler: user_id=%d task=selection date=%s: %v", uid, date, err)
			errs = append(errs, fmt.Errorf("user %d selection: %w", uid, err))
			steps = append(steps, sel)
			continue
		}
		sel.Status = "success"
		sel.Rows = len(results)
		sel.Detail = fmt.Sprintf("user_id=%d", uid)
		steps = append(steps, sel)
	}
	if len(errs) > 0 {
		return steps, fmt.Errorf("selection: %w", errors.Join(errs...))
	}
	return steps, nil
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
	contract := s.contractMap()
	for _, d := range datasets {
		spec, ok := contract[d]
		if !ok {
			// No contract means we cannot prove the day is complete. Treat it as
			// incomplete so it is surfaced rather than silently accepted.
			incomplete = append(incomplete, d)
			continue
		}
		done, derr := s.datasetComplete(ctx, date, spec, counts)
		if derr != nil {
			return nil, nil, derr
		}
		if done {
			complete = append(complete, d)
		} else {
			incomplete = append(incomplete, d)
		}
	}
	return complete, incomplete, nil
}

// effectiveFloor is the row count that proves a dated dataset is complete: the
// contract's min_rows raised by its coverage requirement. Both the backfill
// planner and the post-collection judge use it so they cannot disagree.
func effectiveFloor(spec DatasetContract, referenceRows int) int {
	floor := spec.MinRows
	if spec.CoverageOf != "" && referenceRows > 0 {
		if cov := int(float64(referenceRows) * spec.CoverageRatio); cov > floor {
			floor = cov
		}
	}
	return floor
}

// datasetComplete applies the contract's completeness policy. Row counts alone
// prove a dated dataset was collected (only validated runs write rows), but an
// empty_ok dataset needs a successful collection record: "no suspended stocks"
// and "never fetched suspension" both have zero rows and must not be conflated.
func (s *SchedulerService) datasetComplete(ctx context.Context, date string, spec DatasetContract, counts map[string]int) (bool, error) {
	rows := counts[spec.Name]
	floor := effectiveFloor(spec, counts[spec.CoverageOf])
	if rows < floor {
		return false, nil
	}
	if spec.EmptyOK {
		fetched, err := s.ds.DatasetFetched(ctx, spec.Name, date, spec.Snapshot)
		if err != nil {
			return false, err
		}
		return fetched, nil
	}
	return true, nil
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
	if err := s.withPlatformSchema(ctx, func(ctx context.Context) error {
		return s.runs.UpsertSession(ctx, sess)
	}); err != nil {
		log.Printf("scheduler: finalize %s: %v", sess.Date, err)
	}
}

func (s *SchedulerService) loadSession(ctx context.Context, date string) (*model.ScheduleSession, error) {
	var sess *model.ScheduleSession
	err := s.withPlatformSchema(ctx, func(ctx context.Context) error {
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
	err := s.withPlatformSchema(ctx, func(ctx context.Context) error {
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
	err := s.withPlatformSchema(ctx, func(ctx context.Context) error {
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
	return s.Execute(ctx, date, "retry", &retryOf, false)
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

// withUserSchema runs fn against the explicitly named user's schema.
func (s *SchedulerService) withUserSchema(ctx context.Context, userID int64, fn func(context.Context) error) error {
	return withUserSchemaConn(ctx, s.db, userID, fn)
}

// withPlatformSchema pins platform-level records (public collection runs,
// sessions, backfill jobs) to the default user schema.
func (s *SchedulerService) withPlatformSchema(ctx context.Context, fn func(context.Context) error) error {
	return s.withUserSchema(ctx, s.platformUserID, fn)
}

// activeUserIDs returns every enabled account. User-level background tasks
// (selection, screening jobs, catch-up screening) run only for these accounts;
// disabled accounts keep their data for reactivation but do no work.
func (s *SchedulerService) activeUserIDs(ctx context.Context) ([]int64, error) {
	if s.activeUsersFn != nil {
		return s.activeUsersFn(ctx)
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id FROM public.users WHERE status = 'active' ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]int64, 0, 8)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// --- backfill job engine -------------------------------------------------

// daily_bars jobs split the code universe into small batches so every fetch
// stays around 60-90s under per-code throttling (measured: 60 codes ~50-80s).
const (
	defaultDailyBarsBatch = 25
	minDailyBarsBatch     = 10
	maxDailyBarsBatch     = 100
	// New backfill plans cap the batch below the API maximum: a 100-code
	// historical unit can take longer than the HTTP timeout because Sina
	// returns the whole history per code. 25 keeps one unit comfortably inside
	// the client timeout and preserves progress between units.
	safeDailyBarsBatch = 25
)

// backfillUnit is one atomic step of a job. Key identifies the unit for
// retry/progress, Label is shown in the UI, Params is sent to the fetch API.
type backfillUnit struct {
	Key    string
	Label  string
	Params map[string]any
}

// planDailyBarsRange turns [from,to] into a code-batch plan. The resolved code
// universe (or the caller's explicit subset) is stored in the job params so a
// restart regenerates identical batches and progress stays resumable.
func (s *SchedulerService) planDailyBarsRange(
	ctx context.Context, from, to string, params map[string]any,
) (map[string]any, int, error) {
	codes, err := codesFromParams(params)
	if err != nil {
		return nil, 0, err
	}
	if len(codes) == 0 {
		secs, serr := s.ds.Securities(ctx)
		if serr != nil {
			return nil, 0, serr
		}
		for _, sec := range secs {
			if sec.Code != "" {
				codes = append(codes, sec.Code)
			}
		}
	}
	if len(codes) == 0 {
		return nil, 0, fmt.Errorf("%w: no securities universe; collect securities before backfilling daily_bars", ErrInvalidBackfill)
	}
	sort.Strings(codes)
	batch := batchSizeFromParams(params)
	if batch > safeDailyBarsBatch {
		batch = safeDailyBarsBatch
	}
	plan := map[string]any{
		"start":       from,
		"end":         to,
		"_codes":      codes,
		"_batch_size": batch,
	}
	// Preserve planner metadata (e.g. the automatic-backfill marker) so retries
	// and status reporting can still recognize the job's origin.
	for k, v := range params {
		if _, exists := plan[k]; exists || k == "codes" || k == "batch_size" {
			continue
		}
		plan[k] = v
	}
	return plan, (len(codes) + batch - 1) / batch, nil
}

// batchSizeFromParams reads the batch size from explicit params (planning) or
// from the stored plan (execution) and clamps it to a safe range.
func batchSizeFromParams(params map[string]any) int {
	raw, ok := params["_batch_size"]
	if !ok {
		raw, ok = params["batch_size"]
	}
	n := defaultDailyBarsBatch
	if ok {
		n = intParam(raw, n)
	}
	if n < minDailyBarsBatch {
		n = minDailyBarsBatch
	}
	if n > maxDailyBarsBatch {
		n = maxDailyBarsBatch
	}
	return n
}

func intParam(v any, def int) int {
	switch n := v.(type) {
	case int:
		return n
	case int32:
		return int(n)
	case int64:
		return int(n)
	case float64:
		return int(n)
	}
	return def
}

// toStringSlice normalizes a JSON-decoded list of strings.
func toStringSlice(v any) []string {
	switch list := v.(type) {
	case []string:
		return append([]string(nil), list...)
	case []any:
		out := make([]string, 0, len(list))
		for _, item := range list {
			if s, ok := item.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// codesFromParams validates an explicit codes subset supplied by the caller.
func codesFromParams(params map[string]any) ([]string, error) {
	raw, ok := params["codes"]
	if !ok || raw == nil {
		return nil, nil
	}
	list := toStringSlice(raw)
	out := make([]string, 0, len(list))
	for _, c := range list {
		if c = strings.TrimSpace(c); c != "" {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: codes must be a non-empty string list", ErrInvalidBackfill)
	}
	return out, nil
}

// unitParams copies a job's stored params minus internal keys (underscore
// prefixed planning/retry metadata) for the fetch body.
func unitParams(base map[string]any) map[string]any {
	out := make(map[string]any, len(base)+1)
	for k, v := range base {
		if strings.HasPrefix(k, "_") {
			continue
		}
		out[k] = v
	}
	return out
}

// backfillUnitDates expands a job range into per-day units. trading_day units
// skip weekends/holidays (the upstream publishes nothing there); day units
// include every calendar day.
func backfillUnitDates(unit, from, to string) ([]string, error) {
	days, err := dateRange(from, to)
	if err != nil {
		return nil, err
	}
	if unit != "trading_day" {
		return days, nil
	}
	trading := make([]string, 0, len(days))
	for _, day := range days {
		if calendar.IsTradingDay(day) {
			trading = append(trading, day)
		}
	}
	return trading, nil
}

// buildBackfillUnits materializes the job's units from the dataset contract's
// backfill_unit: code_batch -> one unit per code batch, range -> one range
// unit, day/trading_day -> one unit per date. A retry job filters down to the
// units recorded in _retry_units.
func (s *SchedulerService) buildBackfillUnits(job *model.BackfillJob, spec DatasetContract) ([]backfillUnit, error) {
	units := make([]backfillUnit, 0)
	switch spec.BackfillUnit {
	case "code_batch":
		if job.Params["_codes"] == nil {
			return nil, fmt.Errorf("%s job has no code plan", job.Dataset)
		}
		codes := toStringSlice(job.Params["_codes"])
		if len(codes) == 0 {
			return nil, fmt.Errorf("%s job has no code plan", job.Dataset)
		}
		batch := batchSizeFromParams(job.Params)
		start, _ := job.Params["start"].(string)
		end, _ := job.Params["end"].(string)
		total := (len(codes) + batch - 1) / batch
		for i := 0; i < len(codes); i += batch {
			j := i + batch
			if j > len(codes) {
				j = len(codes)
			}
			chunk := codes[i:j]
			units = append(units, backfillUnit{
				Key:   strconv.Itoa(i / batch),
				Label: fmt.Sprintf("批次 %d/%d · %s~%s", i/batch+1, total, chunk[0], chunk[len(chunk)-1]),
				Params: map[string]any{
					"start": start,
					"end":   end,
					"codes": chunk,
				},
			})
		}
	case "range":
		// A change-point dataset answers a whole range in one request.
		units = append(units, backfillUnit{
			Key:    "range",
			Label:  fmt.Sprintf("%s~%s · 区间", job.From, job.To),
			Params: map[string]any{"start": job.From, "end": job.To},
		})
	default:
		days, err := backfillUnitDates(spec.BackfillUnit, job.From, job.To)
		if err != nil {
			return nil, err
		}
		for _, day := range days {
			params := unitParams(job.Params)
			params["date"] = day
			units = append(units, backfillUnit{Key: day, Label: day, Params: params})
		}
	}
	if keys := toStringSlice(job.Params["_retry_units"]); len(keys) > 0 {
		want := make(map[string]bool, len(keys))
		for _, k := range keys {
			want[k] = true
		}
		filtered := make([]backfillUnit, 0, len(units))
		for _, u := range units {
			if want[u.Key] {
				filtered = append(filtered, u)
			}
		}
		units = filtered
	}
	return units, nil
}

// acquire/release guard the in-process "one upstream collection at a time"
// invariant shared by the auto scheduler and the backfill worker.
func (s *SchedulerService) acquire() bool { return atomic.CompareAndSwapInt32(&s.busy, 0, 1) }
func (s *SchedulerService) release()      { atomic.StoreInt32(&s.busy, 0) }

func (s *SchedulerService) wakeBackfill() {
	select {
	case s.backfillWake <- struct{}{}:
	default:
	}
}

// CreateBackfillJob validates the range, inserts a pending job and wakes the
// worker. It returns immediately with the job row so the caller can poll.
func (s *SchedulerService) CreateBackfillJob(ctx context.Context, dataset, from, to string, params map[string]any) (*model.BackfillJob, error) {
	if dataset == "" || from == "" || to == "" {
		return nil, fmt.Errorf("%w: dataset, from and to are required", ErrInvalidBackfill)
	}
	if _, err := dateRange(from, to); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidBackfill, err)
	}
	if params == nil {
		params = map[string]any{}
	}
	spec, serr := s.ds.DatasetPolicy(ctx, dataset)
	if serr != nil {
		if errors.Is(serr, ErrUnknownDataset) {
			return nil, fmt.Errorf("%w: unknown dataset %q", ErrInvalidBackfill, dataset)
		}
		return nil, serr
	}
	jobParams := params
	var totalUnits int
	var err error
	// The contract's backfill_unit defines how a range is split into units.
	if spec.BackfillUnit == "code_batch" {
		jobParams, totalUnits, err = s.planDailyBarsRange(ctx, from, to, params)
		if err != nil {
			return nil, err
		}
	} else {
		units, uerr := s.buildBackfillUnits(&model.BackfillJob{
			Dataset: dataset,
			From:    from,
			To:      to,
			Params:  params,
		}, spec)
		if uerr != nil {
			return nil, uerr
		}
		if len(units) == 0 {
			return nil, fmt.Errorf("%w: range yields no units", ErrInvalidBackfill)
		}
		totalUnits = len(units)
	}
	autoJob, _ := params["_auto"].(bool)
	var job *model.BackfillJob
	err = s.withPlatformSchema(ctx, func(ctx context.Context) error {
		active, err := s.backfill.Active(ctx)
		if err != nil {
			return err
		}
		if active != nil {
			// Manual work takes precedence: stop a running automatic job and
			// let the caller queue its own. The worker stops at the next unit
			// boundary and the new job runs immediately after.
			if !autoJob && isAutoJob(active) {
				ok, cerr := s.backfill.Cancel(ctx, active.ID, nowISO())
				if cerr != nil {
					return cerr
				}
				if !ok {
					return ErrBackfillActive
				}
				log.Printf("backfill: manual job preempted auto job #%d", active.ID)
			} else {
				return ErrBackfillActive
			}
		}
		now := nowISO()
		job = &model.BackfillJob{
			Dataset:        dataset,
			Status:         "pending",
			From:           from,
			To:             to,
			Params:         jobParams,
			TotalUnits:     totalUnits,
			FailedUnitKeys: []string{},
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		return s.backfill.Create(ctx, job)
	})
	if err != nil {
		return nil, err
	}
	s.wakeBackfill()
	return job, nil
}

// GetBackfillJob returns one job by id.
func (s *SchedulerService) GetBackfillJob(ctx context.Context, id int64) (*model.BackfillJob, error) {
	var job *model.BackfillJob
	err := s.withPlatformSchema(ctx, func(ctx context.Context) error {
		j, jerr := s.backfill.Get(ctx, id)
		job = j
		return jerr
	})
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	return job, err
}

// ListBackfillJobs returns recent jobs, newest first.
func (s *SchedulerService) ListBackfillJobs(ctx context.Context, limit int) ([]model.BackfillJob, error) {
	var list []model.BackfillJob
	err := s.withPlatformSchema(ctx, func(ctx context.Context) error {
		l, lerr := s.backfill.List(ctx, limit)
		list = l
		return lerr
	})
	return list, err
}

// CancelBackfillJob marks a pending/running job cancelled. An in-flight unit
// finishes and is persisted; already-written data is kept.
func (s *SchedulerService) CancelBackfillJob(ctx context.Context, id int64) (*model.BackfillJob, error) {
	var job *model.BackfillJob
	err := s.withPlatformSchema(ctx, func(ctx context.Context) error {
		ok, cerr := s.backfill.Cancel(ctx, id, nowISO())
		if cerr != nil {
			return cerr
		}
		if !ok {
			return ErrNotFound
		}
		j, jerr := s.backfill.Get(ctx, id)
		job = j
		return jerr
	})
	return job, err
}

// RetryBackfillJob creates a new job that re-runs only the units that failed in
// a finished job. Because upserts are idempotent, retrying a batch never
// duplicates rows and successful batches are not re-fetched.
func (s *SchedulerService) RetryBackfillJob(ctx context.Context, id int64) (*model.BackfillJob, error) {
	var job *model.BackfillJob
	err := s.withPlatformSchema(ctx, func(ctx context.Context) error {
		active, aerr := s.backfill.Active(ctx)
		if aerr != nil {
			return aerr
		}
		if active != nil {
			return ErrBackfillActive
		}
		src, gerr := s.backfill.Get(ctx, id)
		if gerr == sql.ErrNoRows {
			return ErrNotFound
		}
		if gerr != nil {
			return gerr
		}
		if src.Status == "pending" || src.Status == "running" {
			return fmt.Errorf("%w: job is still %s", ErrInvalidBackfill, src.Status)
		}
		if len(src.FailedUnitKeys) == 0 {
			return fmt.Errorf("%w: job #%d has no failed units to retry", ErrInvalidBackfill, src.ID)
		}
		params := make(map[string]any, len(src.Params)+1)
		for k, v := range src.Params {
			params[k] = v
		}
		params["_retry_units"] = src.FailedUnitKeys
		spec, perr := s.ds.DatasetPolicy(ctx, src.Dataset)
		if perr != nil {
			return perr
		}
		units, uerr := s.buildBackfillUnits(&model.BackfillJob{
			Dataset: src.Dataset,
			From:    src.From,
			To:      src.To,
			Params:  params,
		}, spec)
		if uerr != nil {
			return uerr
		}
		if len(units) == 0 {
			return fmt.Errorf("%w: job #%d failed units no longer match", ErrInvalidBackfill, src.ID)
		}
		now := nowISO()
		job = &model.BackfillJob{
			Dataset:        src.Dataset,
			Status:         "pending",
			From:           src.From,
			To:             src.To,
			Params:         params,
			TotalUnits:     len(units),
			FailedUnitKeys: []string{},
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		return s.backfill.Create(ctx, job)
	})
	if err != nil {
		return nil, err
	}
	s.wakeBackfill()
	return job, nil
}

// backfillLoop is the single worker that runs queued jobs one at a time.
func (s *SchedulerService) backfillLoop() {
	// Resume jobs left running by a crash. Per-unit progress is retained and
	// upserts are idempotent, so re-running a unit never duplicates rows.
	if err := s.withPlatformSchema(context.Background(), func(ctx context.Context) error {
		n, rerr := s.backfill.ResetStaleRunning(ctx, nowISO())
		if rerr == nil && n > 0 {
			log.Printf("backfill: resumed %d interrupted job(s)", n)
		}
		return rerr
	}); err != nil {
		log.Printf("backfill: reset stale jobs: %v", err)
	}
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.backfillWake:
		case <-ticker.C:
		}
		s.runNextBackfill()
	}
}

func (s *SchedulerService) runNextBackfill() {
	err := s.withPlatformSchema(context.Background(), func(ctx context.Context) error {
		job, aerr := s.backfill.Active(ctx)
		if aerr != nil || job == nil {
			return aerr
		}
		return s.executeBackfill(ctx, job)
	})
	if err != nil {
		log.Printf("backfill: %v", err)
	}
}

// executeBackfill runs the job's remaining units, persisting progress after
// each unit so a restart resumes from the next one.
func (s *SchedulerService) executeBackfill(ctx context.Context, job *model.BackfillJob) error {
	spec, perr := s.ds.DatasetPolicy(ctx, job.Dataset)
	if perr != nil {
		return s.backfill.Finalize(ctx, job.ID, "failed", truncateError(perr.Error()), nowISO(), nowISO())
	}
	units, err := s.buildBackfillUnits(job, spec)
	if err != nil {
		return s.backfill.Finalize(ctx, job.ID, "failed", truncateError(err.Error()), nowISO(), nowISO())
	}
	if job.Status == "pending" {
		if err := s.backfill.MarkRunning(ctx, job.ID, nowISO(), nowISO()); err != nil {
			return err
		}
		job.Status = "running"
	}
	// Keep failed units recorded earlier in this same job (e.g. before a crash)
	// so the final status and retry list stay accurate across resumes.
	failedKeys := append([]string(nil), job.FailedUnitKeys...)
	failedSet := make(map[string]bool, len(failedKeys))
	for _, k := range failedKeys {
		failedSet[k] = true
	}
	start := job.DoneUnits
	if start > len(units) {
		start = len(units)
	}
	for i := start; i < len(units); i++ {
		// Check cancellation at unit boundaries so already-written data is kept
		// and no partial unit is left in limbo.
		cur, gerr := s.backfill.Get(ctx, job.ID)
		if gerr != nil {
			return gerr
		}
		if cur.Status == "cancelled" {
			return nil
		}
		if !s.acquireUpstream(ctx) {
			return ctx.Err()
		}
		res, ferr := s.ds.FetchBackfill(ctx, job.Dataset, units[i].Params)
		s.release()

		job.DoneUnits = i + 1
		job.RowsWritten += int64(res.RowsWritten)
		job.CurrentUnit = units[i].Label
		if ferr != nil {
			if !failedSet[units[i].Key] {
				failedSet[units[i].Key] = true
				failedKeys = append(failedKeys, units[i].Key)
			}
			job.Error = truncateError(ferr.Error())
		}
		job.FailedUnits = len(failedKeys)
		if perr := s.backfill.UpdateProgress(ctx, job.ID, job.CurrentUnit, job.DoneUnits,
			job.FailedUnits, job.RowsWritten, failedKeys, job.Error, nowISO()); perr != nil {
			return perr
		}
		if ferr != nil && errors.Is(ferr, ErrDatasourceUnavailable) {
			// Upstream is down: fail fast instead of hammering every remaining
			// batch; the failed keys stay recorded for a later retry.
			return s.backfill.Finalize(ctx, job.ID, "failed", job.Error, nowISO(), nowISO())
		}
	}
	job.FailedUnitKeys = failedKeys
	status := "success"
	if job.FailedUnits > 0 {
		if job.FailedUnits >= job.TotalUnits {
			status = "failed"
		} else {
			status = "partial"
		}
	}
	// A backfill writes canonical rows directly through the datasource service,
	// so refresh the ledger before the health page reads the job's result.
	if _, herr := s.ds.HealCoverage(context.Background(), true); herr != nil {
		log.Printf("coverage heal after backfill: %v", herr)
	}
	return s.backfill.Finalize(ctx, job.ID, status, job.Error, nowISO(), nowISO())
}

// acquireUpstream blocks until the shared busy flag is free so the auto
// scheduler and the backfill worker never press upstream concurrently.
func (s *SchedulerService) acquireUpstream(ctx context.Context) bool {
	for {
		if s.acquire() {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(2 * time.Second):
		}
	}
}

func truncateError(s string) string {
	const max = 500
	if len(s) > max {
		return s[:max]
	}
	return s
}
