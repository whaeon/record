package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/repository"
)

// Screening jobs fill the strategy pick-snapshot history (T-99).
//
// Each trading day is screened independently through the existing engine, so a
// long range can be walked one day at a time, resumed after a restart and
// cancelled between days. Days whose data is not complete are skipped and
// recorded — a pick snapshot is never invented for a day without its inputs.

// ErrInvalidScreening wraps screening job request validation failures.
var ErrInvalidScreening = errors.New("invalid screening request")

// CreateScreeningJob validates the range and queues a job. An active job blocks
// a second one so the worker never runs two ranges at once. Request handlers
// call this with the caller's schema-bound connection; the queued job lives in
// that user's schema only.
func (s *SchedulerService) CreateScreeningJob(
	ctx context.Context, from, to string, strategyIDs []int64, trigger string,
) (*model.ScreeningJob, error) {
	from = strings.TrimSpace(from)
	to = strings.TrimSpace(to)
	if from == "" || to == "" {
		return nil, fmt.Errorf("%w: from and to are required", ErrInvalidScreening)
	}
	if _, err := time.Parse("2006-01-02", from); err != nil {
		return nil, fmt.Errorf("%w: from must be YYYY-MM-DD", ErrInvalidScreening)
	}
	if _, err := time.Parse("2006-01-02", to); err != nil {
		return nil, fmt.Errorf("%w: to must be YYYY-MM-DD", ErrInvalidScreening)
	}
	if from > to {
		return nil, fmt.Errorf("%w: from is after to", ErrInvalidScreening)
	}
	days := tradingDaysBetween(from, to)
	if len(days) == 0 {
		return nil, fmt.Errorf("%w: no trading days in range", ErrInvalidScreening)
	}
	now := nowISO()
	active, aerr := s.screening.Active(ctx)
	if aerr != nil {
		return nil, aerr
	}
	if active != nil {
		return nil, repository.ErrScreeningActive
	}
	job := &model.ScreeningJob{
		Trigger:     trigger,
		Status:      "pending",
		From:        days[0],
		To:          days[len(days)-1],
		StrategyIDs: strategyIDs,
		TotalDays:   len(days),
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.screening.Create(ctx, job); err != nil {
		return nil, err
	}
	select {
	case s.screeningWake <- struct{}{}:
	default:
	}
	return job, nil
}

// ListScreeningJobs returns the current user's recent jobs, newest first.
func (s *SchedulerService) ListScreeningJobs(ctx context.Context, limit int) ([]model.ScreeningJob, error) {
	return s.screening.List(ctx, limit)
}

// GetScreeningJob returns one job from the current user's schema.
func (s *SchedulerService) GetScreeningJob(ctx context.Context, id int64) (*model.ScreeningJob, error) {
	job, err := s.screening.Get(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return job, err
}

// CancelScreeningJob stops a pending/running job at the next day boundary.
func (s *SchedulerService) CancelScreeningJob(ctx context.Context, id int64) (*model.ScreeningJob, error) {
	if err := s.screening.Cancel(ctx, id, nowISO()); err != nil {
		return nil, err
	}
	job, err := s.screening.Get(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return job, err
}

// screeningLoop is the single worker that walks queued jobs one day at a time.
// Each active user has an independent queue in their own schema; a failure for
// one user is logged and skipped so the other users' queues keep moving.
func (s *SchedulerService) screeningLoop() {
	// Resume jobs interrupted by a restart; progress is per-day and idempotent.
	ctx := context.Background()
	ids, err := s.activeUserIDs(ctx)
	if err != nil {
		log.Printf("scheduler: task=screening list_active_users: %v", err)
	}
	for _, uid := range ids {
		err := s.withUserSchema(ctx, uid, func(ctx context.Context) error {
			n, rerr := s.screening.ResetStaleRunning(ctx, nowISO())
			if rerr == nil && n > 0 {
				log.Printf("scheduler: user_id=%d task=screening resumed %d interrupted job(s)", uid, n)
			}
			return rerr
		})
		if err != nil {
			log.Printf("scheduler: user_id=%d task=screening_reset: %v", uid, err)
		}
	}
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.screeningWake:
		case <-ticker.C:
		}
		s.runNextScreening()
	}
}

func (s *SchedulerService) runNextScreening() {
	ctx := context.Background()
	ids, err := s.activeUserIDs(ctx)
	if err != nil {
		log.Printf("scheduler: task=screening list_active_users: %v", err)
		return
	}
	for _, uid := range ids {
		if err := s.withUserSchema(ctx, uid, func(ctx context.Context) error {
			job, aerr := s.screening.Active(ctx)
			if aerr != nil || job == nil {
				return aerr
			}
			return s.executeScreeningJob(ctx, job)
		}); err != nil {
			log.Printf("scheduler: user_id=%d task=screening: %v", uid, err)
		}
	}
}

// executeScreeningJob walks the range, one trading day at a time.
func (s *SchedulerService) executeScreeningJob(ctx context.Context, job *model.ScreeningJob) error {
	days := tradingDaysBetween(job.From, job.To)
	if len(days) == 0 {
		return s.screening.Finalize(ctx, job.ID, "failed", "no trading days in range", nowISO(), nowISO())
	}
	if job.Status == "pending" {
		if err := s.screening.MarkRunning(ctx, job.ID, nowISO()); err != nil {
			return err
		}
		job.Status = "running"
	}
	done := job.DoneDays
	skipped := job.SkippedDays
	failed := job.FailedDays
	skippedDetail := append([]string{}, job.SkippedDetail...)
	lastError := job.Error
	start := done
	if start > len(days) {
		start = len(days)
	}
	for i := start; i < len(days); i++ {
		// Cancellation is checked at day boundaries so a finished day stays.
		cur, gerr := s.screening.Get(ctx, job.ID)
		if gerr != nil {
			return gerr
		}
		if cur.Status == "cancelled" {
			return nil
		}
		day := days[i]

		// Same input rule as the manual "重算当日": a day is worth screening when
		// it has daily bars. Requiring the whole contract (90% of the universe)
		// would skip almost every historical day and fill nothing.
		ready, cerr := s.hasScreeningInput(ctx, day)
		if cerr != nil {
			failed++
			lastError = truncateError(cerr.Error())
			skippedDetail = append(skippedDetail, fmt.Sprintf("%s: input check failed", day))
		} else if !ready {
			skipped++
			skippedDetail = append(skippedDetail, fmt.Sprintf("%s: no daily bars", day))
		} else if current, hasTargets, scerr := s.screeningSnapshotsCurrent(ctx, day, job.StrategyIDs); scerr != nil {
			failed++
			lastError = truncateError(scerr.Error())
			skippedDetail = append(skippedDetail, fmt.Sprintf("%s: snapshot check failed", day))
		} else if !hasTargets {
			skipped++
			skippedDetail = append(skippedDetail, fmt.Sprintf("%s: no active strategies", day))
		} else if current {
			// Backfill only fills missing or stale-version days; an already
			// current snapshot (including a zero-hit day) is not recomputed.
			skipped++
			skippedDetail = append(skippedDetail, fmt.Sprintf("%s: 快照已是最新版本", day))
		} else if serr := s.screenOneDay(ctx, day, job.StrategyIDs); serr != nil {
			if errors.Is(serr, ErrNoActiveStrategies) {
				skipped++
				skippedDetail = append(skippedDetail, fmt.Sprintf("%s: no active strategies", day))
			} else {
				failed++
				lastError = truncateError(serr.Error())
				skippedDetail = append(skippedDetail, fmt.Sprintf("%s: %v", day, serr))
			}
		}
		done = i + 1
		if len(skippedDetail) > 40 {
			skippedDetail = skippedDetail[len(skippedDetail)-40:]
		}
		if perr := s.screening.UpdateProgress(ctx, job.ID, day, done, skipped, failed,
			skippedDetail, lastError, nowISO()); perr != nil {
			return perr
		}
	}
	status := "success"
	switch {
	case failed > 0 && done >= len(days) && failed >= skipped+failed && failed == len(days):
		status = "failed"
	case failed > 0 || skipped > 0:
		status = "partial"
	}
	return s.screening.Finalize(ctx, job.ID, status, lastError, nowISO(), nowISO())
}

// screenOneDay runs the existing engine for one date (all active strategies, or
// the requested subset). The caller must pass a context already bound to the
// target user's schema.
func (s *SchedulerService) screenOneDay(ctx context.Context, date string, strategyIDs []int64) error {
	if !s.acquire() {
		return ErrSchedulerBusy
	}
	defer s.release()
	_, err := s.selection.RunAutoMetrics(ctx, AutoMetricsRequest{
		Date:        date,
		StrategyIDs: strategyIDs,
	}, s.strategies.List)
	return err
}

// screeningSnapshotsCurrent reports whether every target strategy already has
// a snapshot for date matching its latest revision and IR fingerprint.
func (s *SchedulerService) screeningSnapshotsCurrent(
	ctx context.Context, date string, strategyIDs []int64,
) (current bool, hasTargets bool, err error) {
	strategies, err := s.strategies.List(ctx)
	if err != nil {
		return false, false, err
	}
	var targets []model.Strategy
	if len(strategyIDs) > 0 {
		ids := make(map[int64]bool, len(strategyIDs))
		for _, id := range strategyIDs {
			ids[id] = true
		}
		for _, st := range strategies {
			if ids[st.ID] {
				targets = append(targets, st)
			}
		}
	} else {
		for _, st := range strategies {
			if st.IsActive {
				targets = append(targets, st)
			}
		}
	}
	if len(targets) == 0 {
		return false, false, nil
	}
	for _, st := range targets {
		revisionID, rerr := s.strategies.LatestRevisionID(ctx, st.ID)
		if rerr != nil {
			return false, true, rerr
		}
		list, perr := s.selection.metrics.Picks(ctx, st.ID, date)
		if errors.Is(perr, sql.ErrNoRows) {
			return false, true, nil
		}
		if perr != nil {
			return false, true, perr
		}
		irHash := model.IRFingerprint(irOf(st))
		if !snapshotMatchesRevision(list, revisionID, irHash) {
			return false, true, nil
		}
	}
	return true, true, nil
}

// EnsureRecentScreening fills snapshots for the most recent trading days that
// have data but no picks yet. It runs at startup and after a session, once per
// active user schema, so a missed evening heals itself without letting one
// broken user schema stop the others.
func (s *SchedulerService) EnsureRecentScreening(ctx context.Context, days int) {
	if days <= 0 {
		return
	}
	if !s.enabled {
		return
	}
	now := time.Now().In(marketLocation)
	recent := lastTradingDays(now, days)
	ids, err := s.activeUserIDs(ctx)
	if err != nil {
		log.Printf("scheduler: task=screening_catchup list_active_users: %v", err)
		return
	}
	for _, uid := range ids {
		if err := s.withUserSchema(ctx, uid, func(ctx context.Context) error {
			for _, day := range recent {
				current, hasTargets, herr := s.screeningSnapshotsCurrent(ctx, day, nil)
				if herr != nil {
					log.Printf("scheduler: user_id=%d task=screening_catchup day=%s snapshot_check: %v", uid, day, herr)
					continue
				}
				if !hasTargets || current {
					continue
				}
				ready, cerr := s.hasScreeningInput(ctx, day)
				if cerr != nil {
					log.Printf("scheduler: user_id=%d task=screening_catchup day=%s input_check: %v", uid, day, cerr)
					continue
				}
				if !ready {
					continue
				}
				if serr := s.screenOneDay(ctx, day, nil); serr != nil {
					log.Printf("scheduler: user_id=%d task=screening_catchup day=%s: %v", uid, day, serr)
					continue
				}
				log.Printf("scheduler: user_id=%d task=screening_catchup day=%s computed", uid, day)
			}
			return nil
		}); err != nil {
			log.Printf("scheduler: user_id=%d task=screening_catchup: %v", uid, err)
		}
	}
}

// hasScreeningInput reports whether the day has enough daily bars to screen.
// Deliberately looser than contract completeness: a partially collected day is
// still screenable (that is exactly what the history backfill is for), while an
// empty day is not.
func (s *SchedulerService) hasScreeningInput(ctx context.Context, day string) (bool, error) {
	const minBars = 100
	dv, err := s.ds.DatasetVersion(ctx, "daily_bars", day)
	if err != nil {
		return false, err
	}
	return dv.Rows >= minBars, nil
}
