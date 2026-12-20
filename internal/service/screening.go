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
// a second one so the worker never runs two ranges at once.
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
	var job *model.ScreeningJob
	err := s.withUserSchema(ctx, func(ctx context.Context) error {
		active, aerr := s.screening.Active(ctx)
		if aerr != nil {
			return aerr
		}
		if active != nil {
			return repository.ErrScreeningActive
		}
		job = &model.ScreeningJob{
			Trigger:     trigger,
			Status:      "pending",
			From:        days[0],
			To:          days[len(days)-1],
			StrategyIDs: strategyIDs,
			TotalDays:   len(days),
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		return s.screening.Create(ctx, job)
	})
	if err != nil {
		return nil, err
	}
	select {
	case s.screeningWake <- struct{}{}:
	default:
	}
	return job, nil
}

// ListScreeningJobs returns recent jobs, newest first.
func (s *SchedulerService) ListScreeningJobs(ctx context.Context, limit int) ([]model.ScreeningJob, error) {
	var out []model.ScreeningJob
	err := s.withUserSchema(ctx, func(ctx context.Context) error {
		list, err := s.screening.List(ctx, limit)
		out = list
		return err
	})
	return out, err
}

// GetScreeningJob returns one job.
func (s *SchedulerService) GetScreeningJob(ctx context.Context, id int64) (*model.ScreeningJob, error) {
	var job *model.ScreeningJob
	err := s.withUserSchema(ctx, func(ctx context.Context) error {
		got, err := s.screening.Get(ctx, id)
		job = got
		return err
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return job, err
}

// CancelScreeningJob stops a pending/running job at the next day boundary.
func (s *SchedulerService) CancelScreeningJob(ctx context.Context, id int64) (*model.ScreeningJob, error) {
	var job *model.ScreeningJob
	err := s.withUserSchema(ctx, func(ctx context.Context) error {
		if err := s.screening.Cancel(ctx, id, nowISO()); err != nil {
			return err
		}
		got, err := s.screening.Get(ctx, id)
		job = got
		return err
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return job, err
}

// screeningLoop is the single worker that walks queued jobs one day at a time.
func (s *SchedulerService) screeningLoop() {
	// Resume a job interrupted by a restart; progress is per-day and idempotent.
	if err := s.withUserSchema(context.Background(), func(ctx context.Context) error {
		n, rerr := s.screening.ResetStaleRunning(ctx, nowISO())
		if rerr == nil && n > 0 {
			log.Printf("screening: resumed %d interrupted job(s)", n)
		}
		return rerr
	}); err != nil {
		log.Printf("screening: reset stale jobs: %v", err)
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
	err := s.withUserSchema(context.Background(), func(ctx context.Context) error {
		job, aerr := s.screening.Active(ctx)
		if aerr != nil || job == nil {
			return aerr
		}
		return s.executeScreeningJob(ctx, job)
	})
	if err != nil {
		log.Printf("screening: %v", err)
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
// the requested subset), under the user's schema.
func (s *SchedulerService) screenOneDay(ctx context.Context, date string, strategyIDs []int64) error {
	if !s.acquire() {
		return ErrSchedulerBusy
	}
	defer s.release()
	return s.withUserSchema(ctx, func(ctx context.Context) error {
		_, err := s.selection.RunAutoMetrics(ctx, AutoMetricsRequest{
			Date:        date,
			StrategyIDs: strategyIDs,
		}, s.strategies.List)
		return err
	})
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
// have complete data but no picks yet. It runs at startup and after a session,
// so a missed evening heals itself instead of leaving a hole in the history.
func (s *SchedulerService) EnsureRecentScreening(ctx context.Context, days int) {
	if days <= 0 {
		return
	}
	if !s.enabled {
		return
	}
	now := time.Now().In(marketLocation)
	recent := lastTradingDays(now, days)
	for _, day := range recent {
		var current bool
		err := s.withUserSchema(ctx, func(ctx context.Context) error {
			ok, _, herr := s.screeningSnapshotsCurrent(ctx, day, nil)
			current = ok
			return herr
		})
		if err != nil || current {
			continue
		}
		ready, cerr := s.hasScreeningInput(ctx, day)
		if cerr != nil || !ready {
			continue
		}
		if serr := s.screenOneDay(ctx, day, nil); serr != nil {
			log.Printf("screening: catch-up %s: %v", day, serr)
			continue
		}
		log.Printf("screening: catch-up computed %s", day)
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
