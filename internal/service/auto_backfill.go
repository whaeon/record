package service

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync/atomic"
	"time"

	"github.com/whaeon/record/internal/calendar"
	"github.com/whaeon/record/internal/model"
)

// Automatic historical backfill: a background planner that fills gaps in the
// coverage ledger during an idle window, creating ordinary backfill jobs (so
// progress, retry and cancellation reuse the T-70 machinery).

type autoPlan struct {
	idx     int
	dataset string
	from    string
	to      string
	params  map[string]any
}

func (s *SchedulerService) autoBackfillLoop() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		s.maybeAutoBackfill(context.Background(), false)
	}
}

func (s *SchedulerService) autoWindowActive(now time.Time) bool {
	cur := now.Hour()*60 + now.Minute()
	if s.autoStartMin <= s.autoEndMin {
		return cur >= s.autoStartMin && cur < s.autoEndMin
	}
	return cur >= s.autoStartMin || cur < s.autoEndMin
}

// inCollectionWindow reports whether the post-close collector may be running
// (from schedule time to deadline); auto backfill yields to it.
func (s *SchedulerService) inCollectionWindow(now time.Time) bool {
	start, ok1 := parseHHMM(s.atTime)
	end, ok2 := parseHHMM(s.deadline)
	if !ok1 || !ok2 {
		return false
	}
	cur := now.Hour()*60 + now.Minute()
	if start <= end {
		return cur >= start && cur < end
	}
	return cur >= start || cur < end
}

func (s *SchedulerService) maybeAutoBackfill(ctx context.Context, force bool) {
	if !s.autoEnabled {
		return
	}
	s.syncContract(ctx)
	s.autoMu.Lock()
	defer s.autoMu.Unlock()
	if s.autoPaused {
		return
	}
	now := time.Now().In(marketLocation)
	if !force && !s.autoWindowActive(now) {
		return
	}
	if !force && s.inCollectionWindow(now) {
		return
	}
	if atomic.LoadInt32(&s.busy) != 0 {
		return
	}
	day := now.Format("2006-01-02")
	if s.autoUnitsDay != day {
		s.autoUnitsDay = day
		s.autoUnitsToday = 0
		s.autoRetried = map[int64]bool{}
	}
	// Quota and attempt caps are derived from the job history, so neither a
	// restart nor the next day hands out a fresh budget/attempt count for work
	// that already failed repeatedly.
	jobs, err := s.recentBackfillJobs(ctx)
	if err != nil {
		log.Printf("auto-backfill: list jobs: %v", err)
		return
	}
	if used := autoUnitsUsed(jobs, day); used > s.autoUnitsToday {
		s.autoUnitsToday = used
	}
	if s.autoUnitsToday >= s.autoMaxUnits {
		return
	}

	// One job at a time; manual jobs take precedence naturally.
	var active *model.BackfillJob
	if err := s.withPlatformSchema(ctx, func(ctx context.Context) error {
		job, err := s.backfill.Active(ctx)
		active = job
		return err
	}); err != nil {
		log.Printf("auto-backfill: active job: %v", err)
		return
	}
	if active != nil {
		return
	}

	// Retry failed auto jobs up to the attempt cap before planning new gaps.
	if s.retryAutoJob(ctx, day, jobs) {
		return
	}

	plan, err := s.planAutoBackfill(ctx, now, jobs)
	if err != nil {
		log.Printf("auto-backfill: plan: %v", err)
		return
	}
	if plan == nil {
		return
	}
	job, err := s.CreateBackfillJob(ctx, plan.dataset, plan.from, plan.to, plan.params)
	if err != nil {
		log.Printf("auto-backfill: create %s %s~%s: %v", plan.dataset, plan.from, plan.to, err)
		return
	}
	s.autoUnitsToday += job.TotalUnits
	s.autoLastPlan = fmt.Sprintf("%s %s~%s（%d 单元）", plan.dataset, plan.from, plan.to, job.TotalUnits)
	s.autoLastRun = now
	// Rotate across datasets so a large backlog in one dataset does not starve
	// the others; each cycle still visits them in priority order.
	if datasets, _, _ := s.autoBackfillState(); len(datasets) > 0 {
		s.autoCursor = (plan.idx + 1) % len(datasets)
	}
	log.Printf("auto-backfill: created job #%d %s", job.ID, s.autoLastPlan)
}

func (s *SchedulerService) retryAutoJob(ctx context.Context, day string, jobs []model.BackfillJob) bool {
	for _, job := range jobs {
		if !isAutoJob(&job) || s.autoRetried[job.ID] {
			continue
		}
		// A dataset removed from the planner (or a one-off test dataset) must
		// not be revived by retries.
		if datasets, _, _ := s.autoBackfillState(); !containsString(datasets, job.Dataset) {
			continue
		}
		// Only retry jobs created today: an old failure should not be revived
		// after a restart once its range has moved on.
		if len(job.CreatedAt) < 10 || job.CreatedAt[:10] != day {
			continue
		}
		if job.Status != "failed" && job.Status != "partial" {
			continue
		}
		if job.FailedUnits == 0 {
			continue
		}
		if autoAttemptCount(jobs, job.Dataset, job.From, job.To) >= s.autoMaxAttempts {
			s.autoRetried[job.ID] = true
			continue
		}
		if s.autoUnitsToday+job.FailedUnits > s.autoMaxUnits {
			return false
		}
		next, err := s.RetryBackfillJob(ctx, job.ID)
		if err != nil {
			log.Printf("auto-backfill: retry job #%d: %v", job.ID, err)
			s.autoRetried[job.ID] = true
			continue
		}
		s.autoRetried[job.ID] = true
		s.autoUnitsToday += next.TotalUnits
		s.autoLastPlan = fmt.Sprintf("重试失败单元 %s %s~%s（%d 单元）", job.Dataset, job.From, job.To, next.TotalUnits)
		s.autoLastRun = time.Now().In(marketLocation)
		log.Printf("auto-backfill: retry created job #%d (%s)", next.ID, s.autoLastPlan)
		return true
	}
	return false
}

// recentBackfillJobs returns the job history the planner reasons about.
func (s *SchedulerService) recentBackfillJobs(ctx context.Context) ([]model.BackfillJob, error) {
	var jobs []model.BackfillJob
	err := s.withPlatformSchema(ctx, func(ctx context.Context) error {
		list, err := s.backfill.List(ctx, 200)
		jobs = list
		return err
	})
	return jobs, err
}

// autoUnitsUsed sums the units automatic jobs actually processed on a date.
// Counting progress (not planned size) means a cancelled or still-queued job
// does not burn the whole day's budget.
func autoUnitsUsed(jobs []model.BackfillJob, day string) int {
	used := 0
	for i := range jobs {
		if isAutoJob(&jobs[i]) && strings.HasPrefix(jobs[i].CreatedAt, day) {
			used += jobs[i].DoneUnits
		}
	}
	return used
}

// autoAttemptCount counts how many automatic jobs already targeted a range.
func autoAttemptCount(jobs []model.BackfillJob, dataset, from, to string) int {
	n := 0
	for i := range jobs {
		j := &jobs[i]
		if isAutoJob(j) && j.Dataset == dataset && j.From == from && j.To == to {
			n++
		}
	}
	return n
}

func containsString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

func isAutoJob(job *model.BackfillJob) bool {
	if job == nil {
		return false
	}
	v, ok := job.Params["_auto"]
	if !ok {
		return false
	}
	b, ok := v.(bool)
	return ok && b
}

func (s *SchedulerService) planAutoBackfill(ctx context.Context, now time.Time, jobs []model.BackfillJob) (*autoPlan, error) {
	to := lastClosedTradingDay(now)
	from := now.AddDate(0, 0, -s.autoLookbackDays).Format("2006-01-02")
	if from > to {
		return nil, nil
	}
	remaining := s.autoMaxUnits - s.autoUnitsToday
	if remaining <= 0 {
		return nil, nil
	}
	contract := s.contractMap()
	autoDatasets, _, _ := s.autoBackfillState()
	n := len(autoDatasets)
	if n == 0 {
		return nil, nil
	}
	for offset := 0; offset < n; offset++ {
		idx := (s.autoCursor + offset) % n
		dataset := autoDatasets[idx]
		spec, hasSpec := contract[dataset]
		if !hasSpec || !spec.Backfillable {
			continue
		}
		// A range unit writes rows for every day it touches, so a day can look
		// "successful" after one code batch. Judge coverage with the contract's
		// effective floor (e.g. relative coverage of the reference universe),
		// not a hard-coded number.
		referenceRows := 0
		if spec.CoverageOf != "" {
			if ref, cerr := s.ds.DatasetVersion(ctx, spec.CoverageOf, ""); cerr == nil {
				referenceRows = ref.Rows
			}
		}
		// Only coverage-relative contracts use the ledger's per-day row count
		// this way; event/change-point datasets have no coverage_of and keep
		// the "has a success row" rule.
		minRows := 0
		if spec.CoverageOf != "" {
			minRows = effectiveFloor(spec, referenceRows)
		}
		covered, err := s.ds.CoveredDates(ctx, dataset, from, to, minRows)
		if err != nil {
			return nil, err
		}
		missing := missingTradingDays(from, to, covered)
		if len(missing) == 0 {
			continue
		}
		newest := missing[len(missing)-1]
		start := nthTradingDayBefore(newest, s.autoRangeDays-1)

		params := map[string]any{"_auto": true}
		switch spec.BackfillUnit {
		case "code_batch":
			secs, serr := s.ds.Securities(ctx)
			if serr != nil {
				return nil, serr
			}
			codes := make([]any, 0, len(secs))
			for _, sec := range secs {
				if sec.Code != "" {
					codes = append(codes, sec.Code)
				}
			}
			if len(codes) == 0 {
				continue
			}
			params["codes"] = codes
			// Larger batches keep a full-market 20-day range inside one day's
			// unit budget (100 is the adapter's upper bound).
			params["batch_size"] = 25
			units := (len(codes) + 24) / 25
			if units > remaining {
				// One full-market batch pass exceeds today's quota; let a
				// smaller dataset use the remaining budget and try tomorrow.
				continue
			}
		case "range":
			// One range unit regardless of length.
		default:
			days := len(missingTradingDays(start, newest, nil))
			if days > remaining {
				start = nthTradingDayBefore(newest, remaining-1)
			}
		}
		if start < from {
			start = from
		}
		// Stop retrying a range that has already exhausted its attempts (for
		// example an upstream day that will never be served). Other datasets
		// still get their turn.
		if autoAttemptCount(jobs, dataset, start, newest) >= s.autoMaxAttempts {
			continue
		}
		return &autoPlan{idx: idx, dataset: dataset, from: start, to: newest, params: params}, nil
	}
	return nil, nil
}

func (s *SchedulerService) AutoBackfillStatus(ctx context.Context) model.AutoBackfillStatus {
	s.syncContract(ctx)
	now := time.Now().In(marketLocation)
	autoDatasets, autoExcluded, autoUnknown := s.autoBackfillState()
	s.autoMu.Lock()
	status := model.AutoBackfillStatus{
		Enabled:          s.autoEnabled,
		Paused:           s.autoPaused,
		Window:           s.autoWindow,
		WindowActive:     s.autoWindowActive(now),
		UnitsToday:       s.autoUnitsToday,
		MaxUnits:         s.autoMaxUnits,
		LookbackDays:     s.autoLookbackDays,
		RangeDays:        s.autoRangeDays,
		MaxAttempts:      s.autoMaxAttempts,
		Datasets:         autoDatasets,
		ExcludedDatasets: autoExcluded,
		UnknownOverride:  autoUnknown,
		ExplicitOverride: append([]string{}, s.autoExplicit...),
		LastPlan:         s.autoLastPlan,
	}
	if s.autoUnitsDay != now.Format("2006-01-02") {
		status.UnitsToday = 0
	}
	if !s.autoLastRun.IsZero() {
		status.LastRunAt = s.autoLastRun.Format(time.RFC3339)
	}
	if status.Enabled && !status.Paused {
		if status.WindowActive && !s.inCollectionWindow(now) {
			status.NextRunAt = "运行窗口内"
		} else if next, ok := s.nextAutoRun(now); ok {
			status.NextRunAt = next.Format("2006-01-02 15:04")
		}
	}
	s.autoMu.Unlock()

	_ = s.withPlatformSchema(ctx, func(ctx context.Context) error {
		if jobs, err := s.backfill.List(ctx, 200); err == nil {
			used := 0
			for i := range jobs {
				if isAutoJob(&jobs[i]) && strings.HasPrefix(jobs[i].CreatedAt, now.Format("2006-01-02")) {
					used += jobs[i].DoneUnits
				}
			}
			status.UnitsToday = used
		}
		job, err := s.backfill.Active(ctx)
		if err != nil || job == nil {
			return err
		}
		status.ActiveJobID = job.ID
		status.ActiveDataset = job.Dataset
		status.ActiveStatus = job.Status
		status.ActiveUnit = job.CurrentUnit
		status.ActiveDone = job.DoneUnits
		status.ActiveTotal = job.TotalUnits
		return nil
	})
	return status
}

// nextAutoRun scans forward for the next minute that is both inside the
// configured window and outside the post-close collection window.
func (s *SchedulerService) nextAutoRun(now time.Time) (time.Time, bool) {
	t := now.Truncate(time.Minute).Add(time.Minute)
	for i := 0; i < 2*24*60; i++ {
		if s.autoWindowActive(t) && !s.inCollectionWindow(t) {
			return t, true
		}
		t = t.Add(time.Minute)
	}
	return time.Time{}, false
}

func (s *SchedulerService) SetAutoBackfillPaused(paused bool) {
	s.autoMu.Lock()
	s.autoPaused = paused
	s.autoMu.Unlock()
}

func (s *SchedulerService) RunAutoBackfillNow(ctx context.Context) {
	s.maybeAutoBackfill(ctx, true)
}

// --- date helpers ---

func lastTradingDayOnOrBefore(iso string) string {
	d, err := time.Parse("2006-01-02", iso)
	if err != nil {
		return iso
	}
	for i := 0; i < 400; i++ {
		cur := d.Format("2006-01-02")
		if calendar.IsTradingDay(cur) {
			return cur
		}
		d = d.AddDate(0, 0, -1)
	}
	return iso
}

// lastClosedTradingDay is the most recent trading day whose session has closed.
// Before 15:05 Asia/Shanghai the previous session is used, so a planner running
// overnight never targets a day that has not traded yet (the upstream would
// return the previous day's payload and it would be stored under the new date).
func lastClosedTradingDay(now time.Time) string {
	local := now.In(marketLocation)
	day := local.Format("2006-01-02")
	if local.Hour() < 15 || (local.Hour() == 15 && local.Minute() < 5) {
		day = local.AddDate(0, 0, -1).Format("2006-01-02")
	}
	return lastTradingDayOnOrBefore(day)
}

func missingTradingDays(from, to string, covered map[string]bool) []string {
	start, err1 := time.Parse("2006-01-02", from)
	end, err2 := time.Parse("2006-01-02", to)
	if err1 != nil || err2 != nil {
		return nil
	}
	out := []string{}
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		iso := d.Format("2006-01-02")
		if !calendar.IsTradingDay(iso) {
			continue
		}
		if covered != nil && covered[iso] {
			continue
		}
		out = append(out, iso)
	}
	return out
}

func nthTradingDayBefore(end string, n int) string {
	if n < 0 {
		n = 0
	}
	d, err := time.Parse("2006-01-02", end)
	if err != nil {
		return end
	}
	count := 0
	for i := 0; i < 400; i++ {
		iso := d.Format("2006-01-02")
		if calendar.IsTradingDay(iso) {
			if count == n {
				return iso
			}
			count++
		}
		d = d.AddDate(0, 0, -1)
	}
	return end
}
