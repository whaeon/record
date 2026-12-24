package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/whaeon/record/internal/calendar"
	"github.com/whaeon/record/internal/condition"
	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/repository"
)

var (
	ErrBacktestActive  = errors.New("backtest already running")
	ErrInvalidBacktest = errors.New("invalid backtest")
)

// BacktestService runs optional trading-plan backtests over stored market data.
// It reuses the selection engine for candidates but never writes strategy
// metrics or pick snapshots.
type BacktestService struct {
	db         *sql.DB
	runs       *repository.BacktestRepository
	strategies *repository.StrategyRepository
	ds         *repository.DatasourceRepository
	dsSvc      *DatasourceService
	selection  *SelectionService
	membership *MembershipService
}

func NewBacktestService(
	database *sql.DB,
	runs *repository.BacktestRepository,
	strategies *repository.StrategyRepository,
	ds *repository.DatasourceRepository,
	dsSvc *DatasourceService,
	selection *SelectionService,
) *BacktestService {
	return &BacktestService{db: database, runs: runs, strategies: strategies, ds: ds, dsSvc: dsSvc, selection: selection}
}

type BacktestRequest struct {
	StrategyID int64
	RevisionID int64
	From       string
	To         string
	Config     *model.BacktestConfig
}

// CreateRun validates and queues a backtest; execution happens in the
// background because a full replay can cover many days.
func (s *BacktestService) SetMembership(m *MembershipService) { s.membership = m }

func (s *BacktestService) CreateRun(ctx context.Context, userID int64, req BacktestRequest) (*model.BacktestRun, error) {
	if s == nil || s.db == nil {
		return nil, ErrNotFound
	}
	if req.StrategyID <= 0 {
		return nil, fmt.Errorf("%w: strategy_id is required", ErrInvalidBacktest)
	}
	if err := validateBacktestRange(req.From, req.To); err != nil {
		return nil, err
	}
	if s.membership != nil {
		if err := s.membership.CheckBacktestQuota(ctx, userID, req.From, req.To); err != nil {
			return nil, err
		}
	}
	active, err := s.runs.Active(ctx)
	if err != nil {
		return nil, err
	}
	if active != nil {
		return nil, ErrBacktestActive
	}
	st, err := s.strategies.GetByID(ctx, req.StrategyID)
	if err != nil {
		return nil, err
	}
	if st == nil {
		return nil, ErrNotFound
	}
	ir := st.IR
	revisionID := req.RevisionID
	if revisionID == 0 {
		if id, _ := s.strategies.LatestRevisionID(ctx, st.ID); id > 0 {
			revisionID = id
		}
	}
	if revisionID > 0 {
		rev, rerr := s.strategies.GetRevision(ctx, revisionID)
		if rerr != nil {
			return nil, rerr
		}
		if rev == nil || rev.StrategyID != st.ID {
			return nil, fmt.Errorf("%w: revision does not belong to strategy", ErrInvalidBacktest)
		}
		ir = rev.IR
	}
	if len(ir.Conditions) == 0 {
		return nil, fmt.Errorf("%w: strategy has no executable conditions", ErrInvalidBacktest)
	}
	cfg := defaultBacktestConfig()
	if req.Config != nil {
		if req.Config.WalkForward != nil {
			return nil, fmt.Errorf("%w: walk_forward config must use POST /api/backtests/:id/walk-forward", ErrInvalidBacktest)
		}
		cfg = normalizeBacktestConfig(*req.Config)
	}
	if err := validateBacktestConfig(cfg); err != nil {
		return nil, err
	}
	now := nowISO()
	run := &model.BacktestRun{
		StrategyID: st.ID, StrategyName: st.Name, RevisionID: revisionID,
		From: req.From, To: req.To, Status: "pending",
		Config: cfg, IR: ir, Summary: model.BacktestSummary{Skipped: map[string]int{}},
		DataVersions: map[string]any{}, CreatedAt: now,
	}
	if err := s.runs.Create(ctx, run); err != nil {
		return nil, err
	}
	go s.execute(st.ID, run.ID, userID)
	return run, nil
}

func (s *BacktestService) ListRuns(ctx context.Context, limit int) ([]model.BacktestRun, error) {
	return s.runs.List(ctx, limit)
}

func (s *BacktestService) GetRun(ctx context.Context, id int64) (*model.BacktestRun, error) {
	run, err := s.runs.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if run == nil {
		return nil, ErrNotFound
	}
	return run, nil
}

func (s *BacktestService) Orders(ctx context.Context, id int64) ([]model.BacktestOrder, error) {
	orders, err := s.runs.Orders(ctx, id)
	if err != nil {
		return nil, err
	}
	annotateOrderReturns(orders)
	return orders, nil
}

func (s *BacktestService) Daily(ctx context.Context, id int64) ([]model.BacktestDaily, error) {
	return s.runs.Daily(ctx, id)
}

func (s *BacktestService) Cancel(ctx context.Context, id int64) (*model.BacktestRun, error) {
	ok, err := s.runs.Cancel(ctx, id, nowISO())
	if err != nil {
		return nil, err
	}
	if !ok {
		run, gerr := s.runs.Get(ctx, id)
		if gerr != nil {
			return nil, gerr
		}
		if run == nil {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("%w: run is already %s", ErrInvalidBacktest, run.Status)
	}
	run, err := s.runs.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	return run, nil
}

func (s *BacktestService) SetRunStarred(ctx context.Context, id int64, starred bool) (*model.BacktestRun, error) {
	ok, err := s.runs.SetStarred(ctx, id, starred)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNotFound
	}
	return s.GetRun(ctx, id)
}

func (s *BacktestService) Delete(ctx context.Context, id int64) error {
	ok, err := s.runs.Delete(ctx, id)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	return nil
}

func (s *BacktestService) withUserSchema(ctx context.Context, userID int64, fn func(context.Context) error) error {
	return withUserSchemaConn(ctx, s.db, userID, fn)
}

func (s *BacktestService) execute(strategyID, runID, userID int64) {
	// Background execution never inherits the creating HTTP request context.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	err := s.withUserSchema(ctx, userID, func(ctx context.Context) error {
		return s.runBacktest(ctx, strategyID, runID)
	})
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			err = fmt.Errorf("回测执行超时（30 分钟）: %w", err)
		}
		log.Printf("backtest: user_id=%d task=backtest run=%d: %v", userID, runID, err)
		_ = s.withUserSchema(context.Background(), userID, func(ctx context.Context) error {
			// Keep the last reported progress/current_step visible: a failed
			// run is much easier to diagnose than a reset 0/0 placeholder.
			return s.runs.FinalizePreserveProgress(ctx, runID, "failed", model.BacktestSummary{Skipped: map[string]int{}},
				err.Error(), nowISO())
		})
	}
}

func (s *BacktestService) runBacktest(ctx context.Context, strategyID, runID int64) error {
	run, err := s.runs.Get(ctx, runID)
	if err != nil {
		return err
	}
	if run == nil || run.Status == "cancelled" {
		return nil
	}
	if err := s.runs.MarkRunning(ctx, runID, nowISO()); err != nil {
		return err
	}
	if run.StrategyID != strategyID {
		return fmt.Errorf("run strategy mismatch")
	}
	var priceAdj *priceAdjust
	if activeAdjustMode(run.Config.Adjust) {
		actions, aerr := s.ds.CorporateActionsUpTo(ctx, run.To)
		if aerr != nil {
			return fmt.Errorf("读取复权公司行为失败: %w", aerr)
		}
		priceAdj = newPriceAdjust(run.Config.Adjust, run.To, actions)
	}
	plan, err := s.planWindows(ctx, run)
	if err != nil {
		return err
	}
	_ = s.runs.UpdateDataVersions(ctx, runID, run.DataVersions)
	_ = s.runs.UpdateProgress(ctx, runID, 0, len(plan.eligible), "准备回测")
	if len(plan.eligible) == 0 {
		summary := baselineSummary(run.Config.Size.InitialCapital)
		summary.SkippedDays = len(plan.daySkip)
		summary.LowCoverageDays = plan.lowCoverageDays
		if len(plan.dataSkippedReasons) > 0 {
			summary.DataSkippedReasons = copyReasonCounts(plan.dataSkippedReasons)
		}
		summary.Warnings = append(summary.Warnings, plan.warning)
		summary.Warnings = append(summary.Warnings, plan.warnings...)
		_ = s.runs.UpdateDataVersions(ctx, runID, run.DataVersions)
		return s.runs.Finalize(ctx, runID, "success", summary, "", nowISO(), 0, 0)
	}
	hitPools, snapshotWarnings, err := s.resolveHitPools(ctx, run, plan, runID, priceAdj)
	if err != nil {
		return err
	}
	engine := newBacktestEngine(runID, run.IR, run.Config, plan)
	signalMode := run.Config.Execution.SignalMode
	modeMinuteReplay := signalMode == model.SignalModeMinuteReplay
	replayMissingDays := 0
	participatingDays := 0
	skippedDays := 0
	runtimeSkippedReasons := map[string]int{}
	usesPrevSeal := tradeRulesUseField(run.Config.Rules, "prev_strategy_seal_rate")
	usesPrevDayState := tradeRulesUsePrevDayState(run.Config.Rules)
	usesActualTurnover := tradeRulesUseField(run.Config.Rules, "free_float_turnover")
	sealCache := map[string]strategySealRateResult{}
	loadSealRate := func(date string) strategySealRateResult {
		if date == "" {
			return strategySealRateResult{}
		}
		if cached, ok := sealCache[date]; ok {
			return cached
		}
		prevInput, perr := s.selection.loadInputAdjusted(ctx, date, plan.windows, plan.maWindows, plan.eventWindows, priceAdj)
		if perr != nil {
			sealCache[date] = strategySealRateResult{}
			return strategySealRateResult{}
		}
		res := computeStrategySealRate(run.IR, prevInput)
		sealCache[date] = res
		return res
	}
	var lastLoadedDate string
	var lastLoadedInput *SelectionInput
	for i, date := range plan.dates {
		if err := ctx.Err(); err != nil {
			return err
		}
		cur, gerr := s.runs.Get(ctx, runID)
		if gerr != nil {
			return gerr
		}
		if cur != nil && cur.Status == "cancelled" {
			summary := engine.summary(plan)
			applyDataSummary(&summary, plan, participatingDays, skippedDays, runtimeSkippedReasons, engine)
			summary.Warnings = append(summary.Warnings, "运行被取消，结果为取消前已完成部分")
			summary.Warnings = append(summary.Warnings, s.applyPerformanceMetrics(ctx, run, engine, &summary)...)
			engine.persist(ctx, s.runs)
			return s.runs.Finalize(ctx, runID, "cancelled", summary, "", nowISO(), engine.done, len(plan.eligible))
		}
		if reason := plan.daySkip[date]; reason != "" {
			engine.markDataSkipDay(date, reason)
			skippedDays++
			_ = s.runs.UpdateProgress(ctx, runID, engine.done, len(plan.eligible), date)
			continue
		}
		if usesPrevDayState {
			prevDate := previousTradingDay(date)
			var prevDay *SelectionInput
			if prevDate != "" {
				if prevDate == lastLoadedDate {
					prevDay = lastLoadedInput
				} else if loaded, perr := s.selection.loadInputAdjusted(ctx, prevDate, nil, nil, nil, priceAdj); perr == nil {
					prevDay = loaded
				}
			}
			engine.setPreviousDayInput(prevDay, prevDate)
		}
		input, ierr := s.selection.loadInputAdjusted(ctx, date, plan.windows, plan.maWindows, plan.eventWindows, priceAdj)
		if ierr != nil {
			if errors.Is(ierr, ErrNoSelectionData) {
				if usesPrevSeal {
					sealCache[date] = strategySealRateResult{}
				}
				if usesPrevDayState {
					lastLoadedDate = date
					lastLoadedInput = nil
				}
				engine.markMissingDay(date)
				skippedDays++
				runtimeSkippedReasons["no_daily_data"]++
				continue
			}
			return ierr
		}
		if usesPrevDayState {
			lastLoadedDate = date
			lastLoadedInput = input
		}
		if run.Config.PositionRisk.NeedsATR() {
			period := run.Config.PositionRisk.ATRPeriod
			if period <= 0 {
				period = 14
			}
			if aerr := s.attachATR(ctx, date, input, period, priceAdj); aerr != nil {
				return aerr
			}
		}
		if usesPrevSeal {
			sealCache[date] = computeStrategySealRate(run.IR, input)
			prevDate := ""
			if i > 0 {
				prevDate = plan.dates[i-1]
			} else {
				prevDate = previousTradingDay(date)
			}
			prevRate := loadSealRate(prevDate)
			engine.PrevStrategySealRate = prevRate.Rate
			engine.HasPrevStrategySeal = prevRate.Known
		}
		eligible := plan.eligible[date]
		pool := hitPools[date]
		engine.signalStarts = nil
		engine.replayMissingDay = false
		if eligible && modeMinuteReplay {
			replayedPool, starts, minutes, missingDay, rerr := s.replayDaySignals(ctx, date, run.IR, plan, input, priceAdj)
			if rerr != nil {
				return rerr
			}
			if missingDay {
				replayMissingDays++
			}
			engine.replayMissingDay = missingDay
			pool = replayedPool
			engine.signalStarts = starts
			engine.MinuteLoader = replayMinuteLoader(minutes)
		} else if engine.MinuteLevel != "daily" {
			s.installMinuteLoader(ctx, date, engine, pool, priceAdj)
		}
		if eligible {
			engine.processDay(date, i, input, true, pool)
			engine.done++
			_ = s.runs.UpdateProgress(ctx, runID, engine.done, len(plan.eligible), date)
		} else {
			engine.processDay(date, i, input, false, nil)
		}
		participatingDays++
	}
	engine.forceCloseLast(plan)
	engine.touchLastDaily()
	summary := engine.summary(plan)
	if summary.Warnings == nil {
		summary.Warnings = []string{}
	}
	summary.Warnings = append(summary.Warnings, snapshotWarnings...)
	summary.Warnings = append(summary.Warnings, plan.warnings...)
	if plan.warning != "" {
		summary.Warnings = append(summary.Warnings, plan.warning)
	}
	applyDataSummary(&summary, plan, participatingDays, skippedDays, runtimeSkippedReasons, engine)
	if replayMissingDays > 0 {
		summary.Warnings = append(summary.Warnings, fmt.Sprintf(
			"minute_replay：%d 个交易日完全没有分钟数据，当日策略信号与交易已跳过（未回落日线）", replayMissingDays))
	}
	fallbackDays := len(engine.minuteMissingFallbackDays)
	skippedMinuteDays := len(engine.minuteMissingSkippedDays)
	if skippedMinuteDays > 0 {
		summary.Warnings = append(summary.Warnings, fmt.Sprintf(
			"%d 个交易日存在缺少分钟数据的标的，已跳过其交易（未回落日线，minute_fallback=forbid）", skippedMinuteDays))
	}
	if fallbackDays > 0 {
		summary.Warnings = append(summary.Warnings, fmt.Sprintf(
			"%d 个交易日缺少分钟数据，已按配置回退日线近似（minute_fallback=allow）", fallbackDays))
	}
	if usesActualTurnover {
		if engine.MinuteLevel == "daily" {
			summary.Warnings = append(summary.Warnings, "实际换手率在日线模式下按当日全天成交量近似，非盘中累计值")
		} else if fallbackDays > 0 {
			summary.Warnings = append(summary.Warnings, "部分交易日缺少分钟数据，实际换手率在该日按全天成交量近似")
		}
	}
	summary.Warnings = append(summary.Warnings, s.applyPerformanceMetrics(ctx, run, engine, &summary)...)
	engine.persist(ctx, s.runs)
	return s.runs.Finalize(ctx, runID, "success", summary, "", nowISO(), engine.done, len(plan.eligible))
}

func copyReasonCounts(src map[string]int) map[string]int {
	out := make(map[string]int, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func applyDataSummary(
	summary *model.BacktestSummary,
	plan *backtestPlan,
	participatingDays, skippedDays int,
	runtimeSkippedReasons map[string]int,
	engine *backtestEngine,
) {
	if summary == nil {
		return
	}
	summary.ParticipatingDays = participatingDays
	summary.SkippedDays = skippedDays
	summary.LowCoverageDays = plan.lowCoverageDays
	reasons := copyReasonCounts(plan.dataSkippedReasons)
	for k, v := range runtimeSkippedReasons {
		reasons[k] += v
	}
	if len(reasons) > 0 {
		summary.DataSkippedReasons = reasons
	}
	if engine != nil {
		summary.MinuteMissingSkippedDays = len(engine.minuteMissingSkippedDays)
		summary.MinuteMissingFallbackDays = len(engine.minuteMissingFallbackDays)
	}
}

func (s *BacktestService) attachATR(ctx context.Context, date string, input *SelectionInput, period int, adj *priceAdjust) error {
	if input == nil || period <= 0 || s.ds == nil {
		return nil
	}
	asOf := previousTradingDay(date)
	if asOf == "" {
		return nil
	}
	atr, err := s.ds.ATRValues(ctx, asOf, period)
	if err != nil {
		return nil
	}
	if adj != nil {
		atr, err = adj.adjustATR(ctx, s.ds, asOf, period, atr)
		if err != nil {
			return err
		}
	}
	for code, v := range atr {
		if bar, ok := input.Bars[code]; ok {
			bar.ATR = v
			input.Bars[code] = bar
		}
	}
	return nil
}

// resolveHitPools resolves the strategy's daily hit pool for every eligible
// entry day before the trading loop. The pool is the sole source of entry
// candidates: missing/stale snapshots are filled for the current revision, and
// older revisions are screened independently so the tracking snapshot is never
// overwritten.
func (s *BacktestService) resolveHitPools(
	ctx context.Context, run *model.BacktestRun, plan *backtestPlan, runID int64, adj *priceAdjust,
) (map[string]map[string]bool, []string, error) {
	pools := make(map[string]map[string]bool)
	warnings := []string{}
	mode := run.Config.Execution.SignalMode
	if mode == model.SignalModeMinuteReplay {
		// Minute replay evaluates the strategy IR while walking the day's
		// minutes in runBacktest; it never consumes a close-based snapshot.
		return pools, warnings, nil
	}
	// next_day: each execution day uses the hit pool produced by the prior
	// trading day's close. The first day of the run has no in-range signal.
	signalForTrade, signalDates := mapNextDaySignalDatesDelay(plan, run.Config.Execution.SignalDelayDays)
	for _, date := range plan.dates {
		if plan.eligible[date] {
			if _, ok := signalForTrade[date]; !ok {
				pools[date] = map[string]bool{}
			}
		}
	}
	if len(signalDates) == 0 {
		return pools, warnings, nil
	}
	st, err := s.strategies.GetByID(ctx, run.StrategyID)
	if err != nil {
		return nil, nil, err
	}
	var latestRevID int64
	if st != nil {
		latestRevID, err = s.strategies.LatestRevisionID(ctx, run.StrategyID)
		if err != nil {
			return nil, nil, err
		}
	}
	selectedHash := model.IRFingerprint(run.IR)
	latestHash := ""
	if st != nil {
		latestHash = model.IRFingerprint(irOf(*st))
	}
	currentRevision := st != nil && run.RevisionID == latestRevID &&
		selectedHash != "" && selectedHash == latestHash
	resolved := make(map[string]map[string]bool, len(signalDates))

	if adj != nil {
		// Adjusted runs cannot reuse unadjusted screening snapshots: re-screen
		// each signal date through the same adjusted input path as execution.
		for i, date := range signalDates {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
			if reason := plan.daySkip[date]; reason != "" {
				resolved[date] = map[string]bool{}
				warnings = append(warnings, fmt.Sprintf("%s 因日线覆盖不足（%s）已跳过信号筛选", date, reason))
				continue
			}
			step := fmt.Sprintf("按复权口径 %s 筛选命中池 %s (%d/%d)", adj.mode, date, i+1, len(signalDates))
			_ = s.runs.UpdateProgress(ctx, runID, 0, len(plan.eligible), step)
			codes, serr := s.screenRevisionDate(ctx, run, st, date, adj)
			if serr != nil {
				if isSelectionDataUnavailable(serr) {
					warnings = append(warnings, fmt.Sprintf("%s 缺少筛选所需日线行情，已跳过对应信号/建仓：%v", date, serr))
					resolved[date] = map[string]bool{}
					continue
				}
				return nil, nil, serr
			}
			resolved[date] = codes
		}
		warnings = append(warnings, fmt.Sprintf(
			"已按复权口径（%s，锚定 %s）重新筛选命中池，未使用未复权筛选快照", adj.mode, adj.anchor))
	} else if currentRevision {
		need := make([]string, 0)
		for _, date := range signalDates {
			if reason := plan.daySkip[date]; reason != "" {
				resolved[date] = map[string]bool{}
				warnings = append(warnings, fmt.Sprintf("%s 因日线覆盖不足（%s）已跳过信号筛选", date, reason))
				continue
			}
			list, perr := s.selection.metrics.Picks(ctx, run.StrategyID, date)
			if perr != nil {
				return nil, nil, perr
			}
			if snapshotMatchesRevision(list, run.RevisionID, selectedHash) {
				resolved[date] = pickListCodes(list)
			} else {
				need = append(need, date)
			}
		}
		filled := 0
		for i, date := range need {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
			step := fmt.Sprintf("补齐历史筛选 %s (%d/%d)", date, i+1, len(need))
			_ = s.runs.UpdateProgress(ctx, runID, 0, len(plan.eligible), step)
			codes, serr := s.screenCurrentDate(ctx, date, run.StrategyID)
			if serr != nil {
				if isSelectionDataUnavailable(serr) {
					warnings = append(warnings, fmt.Sprintf("%s 缺少筛选所需日线行情，已跳过对应信号/建仓：%v", date, serr))
					resolved[date] = map[string]bool{}
					continue
				}
				return nil, nil, serr
			}
			resolved[date] = codes
			filled++
		}
		if filled > 0 {
			warnings = append(warnings, fmt.Sprintf("自动补齐了 %d 个缺失/过期交易日的策略筛选快照", filled))
		}
	} else {
		// Selected revision is not the strategy's current revision (or its IR no
		// longer matches the latest strategy IR): screen on demand with that IR and
		// never write into the tracking-page snapshot tables.
		for i, date := range signalDates {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
			if reason := plan.daySkip[date]; reason != "" {
				resolved[date] = map[string]bool{}
				warnings = append(warnings, fmt.Sprintf("%s 因日线覆盖不足（%s）已跳过信号筛选", date, reason))
				continue
			}
			step := fmt.Sprintf("按修订 #%d 重新筛选命中池 %s (%d/%d)", run.RevisionID, date, i+1, len(signalDates))
			_ = s.runs.UpdateProgress(ctx, runID, 0, len(plan.eligible), step)
			codes, serr := s.screenRevisionDate(ctx, run, st, date, nil)
			if serr != nil {
				if isSelectionDataUnavailable(serr) {
					warnings = append(warnings, fmt.Sprintf("%s 缺少筛选所需日线行情，已跳过对应信号/建仓：%v", date, serr))
					resolved[date] = map[string]bool{}
					continue
				}
				return nil, nil, serr
			}
			resolved[date] = codes
		}
		warnings = append(warnings, fmt.Sprintf(
			"所选策略修订 #%d 与当前最新修订不一致：已按该修订 IR 独立筛选命中池，未覆盖策略追踪页快照",
			run.RevisionID,
		))
	}
	for date, sig := range signalForTrade {
		if codes, ok := resolved[sig]; ok {
			pools[date] = codes
		} else {
			pools[date] = map[string]bool{}
		}
	}
	return pools, warnings, nil
}

// mapNextDaySignalDates maps each eligible execution day to the previous
// trading day within the run range. The first day has no in-range signal.
func mapNextDaySignalDates(plan *backtestPlan) (map[string]string, []string) {
	return mapNextDaySignalDatesDelay(plan, 0)
}

func mapNextDaySignalDatesDelay(plan *backtestPlan, delayDays int) (map[string]string, []string) {
	signalForTrade := map[string]string{}
	order := make([]string, 0, len(plan.dates))
	seen := map[string]bool{}
	if plan == nil || len(plan.dates) == 0 {
		return signalForTrade, order
	}
	if delayDays < 0 {
		delayDays = 0
	}
	first := plan.dates[0]
	for _, date := range plan.dates {
		if !plan.eligible[date] {
			continue
		}
		var sig string
		if delayDays == 0 {
			sig = previousTradingDay(date)
		} else {
			sig = nthTradingDayBack(date, delayDays+1)
		}
		if sig == "" || sig < first {
			continue
		}
		signalForTrade[date] = sig
		if !seen[sig] {
			seen[sig] = true
			order = append(order, sig)
		}
	}
	return signalForTrade, order
}

func pickCodes(picks []model.Pick) map[string]bool {
	out := make(map[string]bool, len(picks))
	for _, p := range picks {
		if p.Code != "" {
			out[p.Code] = true
		}
	}
	return out
}

func pickListCodes(list model.SelectionPickList) map[string]bool {
	out := make(map[string]bool, len(list.Picks))
	for _, p := range list.Picks {
		if p.Code != "" {
			out[p.Code] = true
		}
	}
	return out
}

func isSelectionDataUnavailable(err error) bool {
	return errors.Is(err, ErrNoSelectionData) || errors.Is(err, ErrDatasourceUnavailable)
}

func (s *BacktestService) collectDailyBars(ctx context.Context, date string) error {
	if s.dsSvc == nil || !s.dsSvc.Enabled() {
		return ErrDatasourceUnavailable
	}
	_, err := s.dsSvc.Collect(ctx, "daily_bars", date)
	return err
}

// screenCurrentDate fills one missing/stale current-revision snapshot through
// the same screening chain as the tracking-page history backfill (auto metrics
// + picks/funnel snapshot metadata).
func (s *BacktestService) screenCurrentDate(ctx context.Context, date string, strategyID int64) (map[string]bool, error) {
	runScreen := func() ([]model.SelectionResult, error) {
		return s.selection.RunAutoMetrics(ctx, AutoMetricsRequest{
			Date:        date,
			StrategyIDs: []int64{strategyID},
		}, s.strategies.List)
	}
	results, err := runScreen()
	if errors.Is(err, ErrNoSelectionData) {
		if cerr := s.collectDailyBars(ctx, date); cerr != nil {
			return nil, fmt.Errorf("%w: 自动补齐日线失败: %v", err, cerr)
		}
		results, err = runScreen()
	}
	if err != nil {
		return nil, err
	}
	for _, res := range results {
		if res.StrategyID == strategyID {
			return pickCodes(res.Picks), nil
		}
	}
	return map[string]bool{}, nil
}

// screenRevisionDate screens one date with the run's selected revision IR
// without persisting to selection_picks/selection_funnels.
func (s *BacktestService) screenRevisionDate(
	ctx context.Context, run *model.BacktestRun, st *model.Strategy, date string, adj *priceAdjust,
) (map[string]bool, error) {
	screen := func() (model.SelectionResult, error) {
		strategy := model.Strategy{ID: run.StrategyID, Name: run.StrategyName, IR: run.IR}
		if st != nil {
			strategy = *st
		}
		return s.selection.screenForRevisionWithAdjust(ctx, date, strategy, run.IR, adj)
	}
	res, err := screen()
	if errors.Is(err, ErrNoSelectionData) {
		if cerr := s.collectDailyBars(ctx, date); cerr != nil {
			return nil, fmt.Errorf("%w: 自动补齐日线失败: %v", err, cerr)
		}
		res, err = screen()
	}
	if err != nil {
		return nil, err
	}
	return pickCodes(res.Picks), nil
}

// installMinuteLoader prefetches the day's hit pool plus held-position codes in
// one chunk-pruned query. If the batch query fails it falls back to lazy
// per-code loading so a transient error still degrades to daily bars safely.
func (s *BacktestService) installMinuteLoader(
	ctx context.Context, date string, engine *backtestEngine, pool map[string]bool, adj *priceAdjust,
) {
	codeSet := make(map[string]bool, len(pool)+len(engine.Positions))
	for code := range pool {
		codeSet[code] = true
	}
	for code := range engine.Positions {
		codeSet[code] = true
	}
	codes := make([]string, 0, len(codeSet))
	for code := range codeSet {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	if len(codes) > 0 {
		if batch, err := s.ds.MinuteBarsForCodes(ctx, date, codes); err == nil {
			cache := make(map[string][]model.MinuteBar, len(codes))
			for _, code := range codes {
				cache[code] = adj.adjustMinuteBars(batch[code], code, date)
			}
			engine.MinuteLoader = func(code string) ([]model.MinuteBar, bool) {
				bars, ok := cache[code]
				if !ok {
					return nil, false
				}
				return bars, len(bars) > 0
			}
			return
		}
	}
	cache := map[string][]model.MinuteBar{}
	engine.MinuteLoader = func(code string) ([]model.MinuteBar, bool) {
		if bars, ok := cache[code]; ok {
			return bars, len(bars) > 0
		}
		bars, merr := s.ds.MinuteBars(ctx, date, code)
		if merr != nil {
			cache[code] = nil
			return nil, false
		}
		cache[code] = adj.adjustMinuteBars(bars, code, date)
		return cache[code], len(cache[code]) > 0
	}
}

type strategySealRateResult struct {
	Rate  float64
	Known bool
}

// tradeRulesUseField reports whether any rule trigger references field.
func tradeRulesUseField(rules []model.TradeActionRule, field string) bool {
	for _, r := range rules {
		for _, c := range r.Trigger.Conditions {
			if c.Field == field {
				return true
			}
		}
	}
	return false
}

// tradeRulesUsePrevDayState reports whether any trigger needs the previous
// trading day's per-stock closing status loaded into the engine.
func tradeRulesUsePrevDayState(rules []model.TradeActionRule) bool {
	return tradeRulesUseField(rules, model.FieldPrevDayStatus)
}

// computeStrategySealRate mirrors the automatic strategy-metric seal rate for a
// day: picks matching the strategy IR with is_limit_up / (is_limit_up +
// is_failed_limit) * 100. No touched limit-up or failed picks means the rate is
// unavailable (the condition core treats it as missing rather than 0).
func computeStrategySealRate(ir model.StrategyIR, input *SelectionInput) strategySealRateResult {
	if input == nil || len(ir.Conditions) == 0 {
		return strategySealRateResult{}
	}
	limitUp, failed := 0, 0
	for _, bar := range input.Bars {
		ok, _ := EvaluateIR(ir, bar)
		if !ok {
			continue
		}
		if bar.IsLimitUp {
			limitUp++
		}
		if bar.IsFailedLimit {
			failed++
		}
	}
	touch := limitUp + failed
	if touch == 0 {
		return strategySealRateResult{}
	}
	return strategySealRateResult{Rate: float64(limitUp) / float64(touch) * 100, Known: true}
}

// ---- planning ----

type backtestPlan struct {
	dates              []string
	eligible           map[string]bool
	daySkip            map[string]string
	dataSkippedReasons map[string]int
	lowCoverageDays    int
	windows            []int
	maWindows          []int
	eventWindows       []int
	warning            string
	warnings           []string
}

// backtestMinDailyBars is the minimum daily_bars coverage for a trading day to
// take part in backtesting, matching the screening history readiness floor. The
// completeness ratio stays as a coverage warning instead of silently dropping
// valid strategy-hit days when the whole market history is partial.
const backtestMinDailyBars = 100

type coverageClassification struct {
	daySkip            map[string]string
	dataSkippedReasons map[string]int
	lowCoverageDays    int
	warnThreshold      int
	minThreshold       int
	warnings           []string
}

func classifyDailyCoverage(dates []string, counts map[string]int, active int, data model.BacktestData) coverageClassification {
	return classifyDailyCoverageAsOf(dates, counts, func(string) int { return active }, active, data)
}

func classifyDailyCoverageAsOf(
	dates []string, counts map[string]int, reference func(string) int, fallback int, data model.BacktestData,
) coverageClassification {
	out := coverageClassification{
		daySkip: map[string]string{}, dataSkippedReasons: map[string]int{},
	}
	thresholds := func(date string) (int, int) {
		ref := fallback
		if reference != nil {
			if v := reference(date); v > 0 {
				ref = v
			}
		}
		warn := int(math.Ceil(float64(ref) * data.CompletenessRatio))
		if warn < 1 {
			warn = 1
		}
		min := 0
		if data.MinCoverageRatio > 0 {
			min = int(math.Ceil(float64(ref) * data.MinCoverageRatio))
			if min < 1 {
				min = 1
			}
		}
		return warn, min
	}
	firstWarn, firstMin := 0, 0
	if len(dates) > 0 {
		firstWarn, firstMin = thresholds(dates[0])
	}
	out.warnThreshold, out.minThreshold = firstWarn, firstMin
	variedReference := false
	firstRef := 0
	if reference != nil && len(dates) > 0 {
		firstRef = reference(dates[0])
	}
	for _, date := range dates {
		warnThreshold, minThreshold := thresholds(date)
		if reference != nil && reference(date) != firstRef {
			variedReference = true
		}
		c := counts[date]
		if c < warnThreshold || (minThreshold > 0 && c < minThreshold) {
			out.lowCoverageDays++
		}
		reason := ""
		if c < backtestMinDailyBars {
			reason = "daily_bars_insufficient"
		} else if minThreshold > 0 && c < minThreshold {
			reason = "low_coverage"
		}
		if reason != "" {
			out.daySkip[date] = reason
			out.dataSkippedReasons[reason]++
		}
	}
	if out.lowCoverageDays > 0 {
		scope := ""
		if variedReference {
			scope = "（按当日 as-of 股票池阈值判定）"
		}
		if firstMin > 0 {
			out.warnings = append(out.warnings, fmt.Sprintf(
				"%d 个交易日全市场日线覆盖不足%s（告警阈值 %d%%=%d 行，最低覆盖 %d%%=%d 行）；低于最低覆盖的交易日已跳过",
				out.lowCoverageDays, scope, int(math.Round(data.CompletenessRatio*100)), firstWarn,
				int(math.Round(data.MinCoverageRatio*100)), firstMin))
		} else {
			out.warnings = append(out.warnings, fmt.Sprintf(
				"%d 个交易日的全市场日线覆盖低于告警阈值 %d%%（%d 行）%s，已按现有数据回测（min_coverage_ratio=0 不跳过）",
				out.lowCoverageDays, int(math.Round(data.CompletenessRatio*100)), firstWarn, scope))
		}
	}
	if skipped := len(out.daySkip); skipped > 0 {
		parts := make([]string, 0, len(out.dataSkippedReasons))
		for reason, n := range out.dataSkippedReasons {
			parts = append(parts, fmt.Sprintf("%s=%d", reason, n))
		}
		sort.Strings(parts)
		out.warnings = append(out.warnings, fmt.Sprintf(
			"因日线数据覆盖不足跳过 %d 个交易日（%s）", skipped, strings.Join(parts, ", ")))
	}
	return out
}

func (s *BacktestService) planWindows(ctx context.Context, run *model.BacktestRun) (*backtestPlan, error) {
	dates := tradingDaysBetween(run.From, run.To)
	plan := &backtestPlan{
		dates: dates, eligible: map[string]bool{}, daySkip: map[string]string{},
		dataSkippedReasons: map[string]int{},
	}
	if len(dates) == 0 {
		plan.warning = "区间内没有交易日"
		return plan, nil
	}
	windows := map[int]bool{}
	maWindows := map[int]bool{}
	eventWindows := map[int]bool{}
	addWindowSets(windows, maWindows, eventWindows, run.IR.Conditions)
	for _, rule := range run.Config.Rules {
		addWindowSets(windows, maWindows, eventWindows, rule.Trigger.Conditions)
	}
	plan.windows = windowListFrom(windows)
	plan.maWindows = windowListFrom(maWindows)
	plan.eventWindows = windowListFrom(eventWindows)
	active, err := s.ds.ActiveSecurityCount(ctx)
	if err != nil {
		return nil, err
	}
	if active <= 0 {
		return nil, fmt.Errorf("%w: no active securities", ErrInvalidBacktest)
	}
	start := nthTradingDayBack(run.From, 5)
	counts, err := s.ds.DailyBarCounts(ctx, start, run.To)
	if err != nil {
		return nil, err
	}
	pool := map[string]string{}
	if run.Config.Data.RequireLimitPool {
		pool, err = s.ds.DatasetStatuses(ctx, "limit_pool", start, run.To)
		if err != nil {
			return nil, err
		}
	}
	refCounts, rerr := s.ds.MembershipCountsAsOf(ctx, dates)
	if rerr != nil {
		return nil, rerr
	}
	cov := classifyDailyCoverageAsOf(dates, counts, func(date string) int {
		return refCounts[date]
	}, active, run.Config.Data)
	plan.daySkip = cov.daySkip
	plan.dataSkippedReasons = cov.dataSkippedReasons
	plan.lowCoverageDays = cov.lowCoverageDays
	plan.warnings = append(plan.warnings, cov.warnings...)
	for i, date := range dates {
		if i+2 >= len(dates) {
			continue
		}
		next1, next2 := dates[i+1], dates[i+2]
		if counts[date] < backtestMinDailyBars || counts[next1] < backtestMinDailyBars || counts[next2] < backtestMinDailyBars {
			continue
		}
		if plan.daySkip[date] != "" || plan.daySkip[next1] != "" || plan.daySkip[next2] != "" {
			continue
		}
		prev := previousTradingDay(date)
		if prev == "" {
			continue
		}
		if run.Config.Data.RequireLimitPool && pool[prev] != "success" {
			continue
		}
		plan.eligible[date] = true
	}
	if len(plan.eligible) == 0 {
		plan.warning = fmt.Sprintf("没有完整的 T/T+1/T+2 交易日（每日至少 %d 行）；请先补齐日线", backtestMinDailyBars)
	}
	run.DataVersions = map[string]any{
		"active_securities":  active,
		"coverage_as_of":     true,
		"daily_bars_min":     backtestMinDailyBars,
		"completeness":       run.Config.Data.CompletenessRatio,
		"min_coverage_ratio": run.Config.Data.MinCoverageRatio,
		"minute_fallback":    run.Config.Data.MinuteFallback,
		"candidate_order":    "random",
		"signal_mode":        run.Config.Execution.SignalMode,
		"adjust":             run.Config.Adjust,
		"from":               run.From,
		"to":                 run.To,
	}
	for _, dataset := range []string{"daily_bars", "limit_pool"} {
		if dv, derr := s.dsSvc.DatasetVersion(ctx, dataset, run.To); derr == nil {
			run.DataVersions[dataset] = dv
		}
	}
	return plan, nil
}

func tradingDaysBetween(from, to string) []string {
	start, err := time.Parse("2006-01-02", from)
	if err != nil {
		return nil
	}
	end, err := time.Parse("2006-01-02", to)
	if err != nil {
		return nil
	}
	out := make([]string, 0, 64)
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		iso := d.Format("2006-01-02")
		if calendar.IsTradingDay(iso) {
			out = append(out, iso)
		}
	}
	return out
}

// ---- config defaults / validation ----

func defaultBacktestConfig() model.BacktestConfig {
	return model.BacktestConfig{
		Version:   2,
		Adjust:    model.AdjustQfq,
		Benchmark: "hs300",
		Fill: model.BacktestFill{
			Mode: model.FillModeProbability, FillProbability: 1,
			QueueMaxAttempts: 1, QueueTimeoutMinutes: 30,
		},
		Execution: model.BacktestExecution{
			Level: "daily", SignalMode: model.SignalModeNextDay, PartialFillMode: model.PartialFillAllow,
		},
		Rules: []model.TradeActionRule{
			{ID: "entry", Action: "open", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
				{Field: "at_limit_up", Op: "eq", Value: true},
			}}},
			{ID: "add", Action: "add", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
				{Field: "holding_days", Op: "eq", Value: float64(1)},
				{Field: "prev_sealed", Op: "eq", Value: true},
				{Field: "at_limit_up", Op: "eq", Value: true},
			}}},
			{ID: "exit_open", Action: "clear", At: "open", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
				{Field: "holding_days", Op: "gte", Value: float64(2)},
				{Field: "open_limit", Op: "eq", Value: false},
			}}},
			{ID: "exit_close", Action: "clear", At: "close", Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
				{Field: "holding_days", Op: "gte", Value: float64(2)},
				{Field: "sealed", Op: "eq", Value: false},
			}}},
		},
		Size: model.BacktestSize{
			InitialCapital: 1_000_000, EquityPct: 0.33, Lot: 100,
			MaxPositionPct: 1, MaxTotalPct: 1,
			MaxTranches: 2, MaxPositions: 3, MinHoldingDays: 1, MaxHoldingDays: 5,
		},
		Fees:          model.BacktestFees{CommissionRate: 0.00025, MinCommission: 5, StampRate: 0.0005, TransferRate: 0.00001},
		Data:          model.BacktestData{CompletenessRatio: 0.9, MinCoverageRatio: 0, MinuteFallback: model.MinuteFallbackForbid, RequireLimitPool: true},
		IntradayGuard: model.BacktestIntradayGuard{MinBoardFills: 1},
	}
}

// migrateV1Rules converts the pre-T-104 entry/add/exit config into the ordered
// rule list. The mapping is lossless: entry→open, add→add, exit→clear with the
// original at.
func migrateV1Rules(c model.BacktestConfig) []model.TradeActionRule {
	def := defaultBacktestConfig()
	rules := make([]model.TradeActionRule, 0, 4)
	entry := c.Entry
	if entry.Logic == "" {
		entry.Logic = "and"
	}
	if entry.Conditions == nil {
		entry.Conditions = []model.TradeCondition{}
	}
	// Version 1 always filled at the limit-up price; make that explicit.
	hasLimit := false
	for _, c := range entry.Conditions {
		if c.Field == "at_limit_up" {
			hasLimit = true
			break
		}
	}
	if !hasLimit {
		entry.Conditions = append(entry.Conditions, model.TradeCondition{Field: "at_limit_up", Op: "eq", Value: true})
	}
	rules = append(rules, model.TradeActionRule{ID: "entry", Action: "open", Trigger: entry})
	add := c.Add
	if add.Logic == "" {
		add.Logic = "and"
	}
	if len(add.Conditions) == 0 && len(c.Exit) == 0 && c.Entry.Conditions == nil {
		// Empty payload: keep the canonical default script.
		return def.Rules
	}
	// Version 1 added at the limit-up price; make that explicit too.
	hasAddLimit := false
	for _, c := range add.Conditions {
		if c.Field == "at_limit_up" {
			hasAddLimit = true
			break
		}
	}
	if !hasAddLimit {
		add.Conditions = append(add.Conditions, model.TradeCondition{Field: "at_limit_up", Op: "eq", Value: true})
	}
	rules = append(rules, model.TradeActionRule{ID: "add", Action: "add", Trigger: add})
	for i, ex := range c.Exit {
		rule := model.TradeActionRule{
			ID:      fmt.Sprintf("exit_%d", i+1),
			Action:  "clear",
			At:      ex.At,
			Trigger: model.TradeRule{Logic: ex.Logic, Conditions: ex.Conditions},
		}
		if rule.Trigger.Logic == "" {
			rule.Trigger.Logic = "and"
		}
		rules = append(rules, rule)
	}
	return rules
}

// normalizeLegacyConditionFields maps removed duplicate field IDs from older
// saved configurations onto their canonical fields so redundant schema entries
// can be deleted without breaking existing backtests.
func normalizeLegacyConditionFields(rules []model.TradeActionRule) []model.TradeActionRule {
	for i := range rules {
		for j := range rules[i].Trigger.Conditions {
			switch rules[i].Trigger.Conditions[j].Field {
			case "one_word":
				rules[i].Trigger.Conditions[j].Field = "one_word_up"
			case "limit_up":
				rules[i].Trigger.Conditions[j].Field = "limit_price"
			}
		}
	}
	return rules
}

func normalizeBacktestConfig(c model.BacktestConfig) model.BacktestConfig {
	def := defaultBacktestConfig()
	if c.Adjust == "" {
		c.Adjust = def.Adjust
	}
	if c.Benchmark == "" {
		c.Benchmark = def.Benchmark
	}
	if c.Fill.Mode == "" {
		c.Fill.Mode = model.FillModeProbability
		if c.Fill.FillProbability == 0 {
			c.Fill.FillProbability = def.Fill.FillProbability
		}
	}
	if c.Fill.QueueMaxAttempts <= 0 {
		c.Fill.QueueMaxAttempts = def.Fill.QueueMaxAttempts
	}
	if c.Fill.QueueTimeoutMinutes <= 0 {
		c.Fill.QueueTimeoutMinutes = def.Fill.QueueTimeoutMinutes
	}
	if c.Execution.Level == "" {
		c.Execution.Level = "daily"
	}
	if c.Execution.SignalMode == "" {
		c.Execution.SignalMode = model.SignalModeNextDay
	}
	if c.Execution.PartialFillMode == "" {
		c.Execution.PartialFillMode = model.PartialFillAllow
	}
	if c.Version >= 2 {
		if c.Rules == nil {
			c.Rules = def.Rules
		}
	} else {
		c.Rules = migrateV1Rules(c)
		c.Version = 2
	}
	c.Rules = normalizeLegacyConditionFields(c.Rules)
	for i := range c.Rules {
		if c.Rules[i].ID == "" {
			c.Rules[i].ID = fmt.Sprintf("rule_%d", i+1)
		}
		if c.Rules[i].Trigger.Logic == "" {
			c.Rules[i].Trigger.Logic = "and"
		}
		if c.Rules[i].Action == "reduce" && c.Rules[i].Fraction <= 0 {
			c.Rules[i].Fraction = 1
		}
	}
	if c.IntradayGuard.MinBoardFills <= 0 {
		c.IntradayGuard.MinBoardFills = 1
	}
	// Legacy fields are migration input only.
	c.Entry = model.TradeRule{}
	c.Add = model.TradeRule{}
	c.Exit = nil

	if c.Size.InitialCapital <= 0 {
		c.Size.InitialCapital = def.Size.InitialCapital
	}
	if c.Size.EquityPct <= 0 {
		c.Size.EquityPct = def.Size.EquityPct
	}
	if c.Size.DefaultPositionPct < 0 || c.Size.DefaultPositionPct > 1 {
		c.Size.DefaultPositionPct = 0
	}
	if c.Size.MaxPositionPct <= 0 || c.Size.MaxPositionPct > 1 {
		c.Size.MaxPositionPct = def.Size.MaxPositionPct
	}
	if c.Size.MaxTotalPct <= 0 || c.Size.MaxTotalPct > 1 {
		c.Size.MaxTotalPct = def.Size.MaxTotalPct
	}
	if c.Size.Lot <= 0 {
		c.Size.Lot = def.Size.Lot
	}
	if c.Size.MaxTranches <= 0 {
		c.Size.MaxTranches = def.Size.MaxTranches
	}
	if c.Size.MaxPositions <= 0 {
		c.Size.MaxPositions = def.Size.MaxPositions
	}
	if c.Size.MaxHoldingDays <= 0 {
		c.Size.MaxHoldingDays = def.Size.MaxHoldingDays
	}
	if c.Size.MinHoldingDays <= 0 {
		c.Size.MinHoldingDays = def.Size.MinHoldingDays
	}
	if c.Fees.CommissionRate <= 0 {
		c.Fees.CommissionRate = def.Fees.CommissionRate
	}
	if c.Fees.MinCommission <= 0 {
		c.Fees.MinCommission = def.Fees.MinCommission
	}
	if c.Fees.StampRate <= 0 {
		c.Fees.StampRate = def.Fees.StampRate
	}
	if c.Fees.TransferRate <= 0 {
		c.Fees.TransferRate = def.Fees.TransferRate
	}
	if c.Data == (model.BacktestData{}) {
		c.Data = def.Data
	}
	if c.Data.CompletenessRatio <= 0 {
		c.Data.CompletenessRatio = def.Data.CompletenessRatio
	}
	if c.Data.MinuteFallback == "" {
		c.Data.MinuteFallback = model.MinuteFallbackForbid
	}
	c.RiskConfig = normalizeRiskConfig(c.RiskConfig)
	if c.PositionRisk.NeedsATR() && c.PositionRisk.ATRPeriod <= 0 {
		c.PositionRisk.ATRPeriod = 14
	}
	return c
}

func validateBacktestConfig(c model.BacktestConfig) error {
	if err := validateRiskConfig(c.RiskConfig); err != nil {
		return fmt.Errorf("%w: risk_config: %v", ErrInvalidBacktest, err)
	}
	switch c.Adjust {
	case model.AdjustNone, model.AdjustQfq, model.AdjustHfq:
	default:
		return fmt.Errorf("%w: adjust must be none, qfq or hfq", ErrInvalidBacktest)
	}
	switch c.Benchmark {
	case "none", "hs300", "zz500", "zz1000", "equal_weight":
	default:
		return fmt.Errorf("%w: benchmark must be none, hs300, zz500, zz1000 or equal_weight", ErrInvalidBacktest)
	}
	pr := c.PositionRisk
	for name, v := range map[string]float64{
		"risk_per_trade_pct": pr.RiskPerTradePct, "stop_loss_pct": pr.StopLossPct,
		"take_profit_pct": pr.TakeProfitPct, "trailing_stop_pct": pr.TrailingStopPct,
		"trailing_activation_pct": pr.TrailingActivationPct,
		"volatility_target_pct":   pr.VolatilityTargetPct, "drawdown_stop_pct": pr.DrawdownStopPct,
	} {
		if v < 0 || v > 1 || math.IsNaN(v) {
			return fmt.Errorf("%w: position_risk.%s must be in [0,1]", ErrInvalidBacktest, name)
		}
	}
	if pr.ATRPeriod < 0 || pr.ATRPeriod > 250 {
		return fmt.Errorf("%w: position_risk.atr_period must be in [0,250]", ErrInvalidBacktest)
	}
	if pr.ATRStopMultiplier < 0 || pr.ATRStopMultiplier > 100 || math.IsNaN(pr.ATRStopMultiplier) {
		return fmt.Errorf("%w: position_risk.atr_stop_multiplier must be in [0,100]", ErrInvalidBacktest)
	}
	if pr.TimeStopDays < 0 || pr.TimeStopDays > 1000 {
		return fmt.Errorf("%w: position_risk.time_stop_days must be in [0,1000]", ErrInvalidBacktest)
	}
	switch c.Fill.Mode {
	case model.FillModeTouch, model.FillModeProbability, model.FillModeQueue:
	default:
		return fmt.Errorf("%w: fill.mode must be touch, probability or queue", ErrInvalidBacktest)
	}
	if c.Fill.FillProbability < 0 || c.Fill.FillProbability > 1 || math.IsNaN(c.Fill.FillProbability) {
		return fmt.Errorf("%w: fill.fill_probability must be in [0,1]", ErrInvalidBacktest)
	}
	if c.Fill.QueueMaxAttempts < 1 || c.Fill.QueueMaxAttempts > 100 {
		return fmt.Errorf("%w: fill.queue_max_attempts must be in [1,100]", ErrInvalidBacktest)
	}
	if c.Fill.QueueTimeoutMinutes < 0 || c.Fill.QueueTimeoutMinutes > 1440 {
		return fmt.Errorf("%w: fill.queue_timeout_minutes must be in [0,1440]", ErrInvalidBacktest)
	}
	if c.Fill.QueueMinTurnoverPct < 0 || c.Fill.QueueMinTurnoverPct > 100 || c.Fill.QueueMaxTurnoverPct < 0 || c.Fill.QueueMaxTurnoverPct > 100 {
		return fmt.Errorf("%w: fill.queue turnover thresholds must be in [0,100]", ErrInvalidBacktest)
	}
	if c.Fill.QueueMinTurnoverPct > 0 && c.Fill.QueueMaxTurnoverPct > 0 && c.Fill.QueueMinTurnoverPct > c.Fill.QueueMaxTurnoverPct {
		return fmt.Errorf("%w: fill.queue_min_turnover_pct must be <= queue_max_turnover_pct", ErrInvalidBacktest)
	}
	if c.Version != 2 {
		return fmt.Errorf("%w: config version must be 2", ErrInvalidBacktest)
	}
	switch c.Execution.Level {
	case "daily", "minute", "auto":
	default:
		return fmt.Errorf("%w: execution.level must be daily, minute or auto", ErrInvalidBacktest)
	}
	switch c.Execution.SignalMode {
	case model.SignalModeNextDay, model.SignalModeMinuteReplay:
	default:
		return fmt.Errorf("%w: execution.signal_mode must be next_day or minute_replay", ErrInvalidBacktest)
	}
	if c.Execution.SignalMode == model.SignalModeMinuteReplay && c.Execution.Level == "daily" {
		return fmt.Errorf("%w: minute_replay requires execution.level minute or auto", ErrInvalidBacktest)
	}
	if c.Execution.SignalDelayDays < 0 || c.Execution.SignalDelayDays > 10 {
		return fmt.Errorf("%w: execution.signal_delay_days must be in [0,10]", ErrInvalidBacktest)
	}
	if c.Execution.SignalMode == model.SignalModeMinuteReplay && c.Execution.SignalDelayDays > 0 {
		return fmt.Errorf("%w: signal_delay_days is only supported with next_day signal_mode", ErrInvalidBacktest)
	}
	if c.Execution.MaxVolumeParticipationPct < 0 || c.Execution.MaxVolumeParticipationPct > 1 {
		return fmt.Errorf("%w: execution.max_volume_participation_pct must be in [0,1]", ErrInvalidBacktest)
	}
	if c.Execution.MaxOrderAmount < 0 || math.IsNaN(c.Execution.MaxOrderAmount) || math.IsInf(c.Execution.MaxOrderAmount, 0) {
		return fmt.Errorf("%w: execution.max_order_amount must be >= 0", ErrInvalidBacktest)
	}
	if c.Execution.MaxOrderShares < 0 {
		return fmt.Errorf("%w: execution.max_order_shares must be >= 0", ErrInvalidBacktest)
	}
	switch c.Execution.PartialFillMode {
	case model.PartialFillAllow, model.PartialFillRetry, model.PartialFillCancel:
	default:
		return fmt.Errorf("%w: execution.partial_fill_mode must be allow, retry or cancel", ErrInvalidBacktest)
	}
	if c.Fees.ImpactCoef < 0 || c.Fees.ImpactCoef > 1 || math.IsNaN(c.Fees.ImpactCoef) {
		return fmt.Errorf("%w: fees.impact_coef must be in [0,1]", ErrInvalidBacktest)
	}
	if c.Fees.Slippage < 0 || c.Fees.Slippage > 1 {
		return fmt.Errorf("%w: fees.slippage must be in [0,1]", ErrInvalidBacktest)
	}
	if c.Size.EquityPct <= 0 || c.Size.EquityPct > 1 {
		return fmt.Errorf("%w: equity_pct must be in (0,1]", ErrInvalidBacktest)
	}
	if c.Size.MaxTranches < 1 {
		return fmt.Errorf("%w: max_tranches must be >= 1", ErrInvalidBacktest)
	}
	if c.Size.MaxPositions < 1 {
		return fmt.Errorf("%w: max_positions must be >= 1", ErrInvalidBacktest)
	}
	if c.Size.Lot < 1 {
		return fmt.Errorf("%w: lot must be >= 1", ErrInvalidBacktest)
	}
	if c.Data.CompletenessRatio <= 0 || c.Data.CompletenessRatio > 1 {
		return fmt.Errorf("%w: data.completeness_ratio must be in (0,1]", ErrInvalidBacktest)
	}
	if c.Data.MinCoverageRatio < 0 || c.Data.MinCoverageRatio > 1 {
		return fmt.Errorf("%w: data.min_coverage_ratio must be in [0,1]", ErrInvalidBacktest)
	}
	switch c.Data.MinuteFallback {
	case model.MinuteFallbackAllow, model.MinuteFallbackForbid:
	default:
		return fmt.Errorf("%w: data.minute_fallback must be allow or forbid", ErrInvalidBacktest)
	}
	if c.Size.DefaultPositionPct < 0 || c.Size.DefaultPositionPct > 1 {
		return fmt.Errorf("%w: default_position_pct must be in [0,1]", ErrInvalidBacktest)
	}
	if c.Size.MaxPositionPct <= 0 || c.Size.MaxPositionPct > 1 {
		return fmt.Errorf("%w: max_position_pct must be in (0,1]", ErrInvalidBacktest)
	}
	if c.Size.MaxTotalPct <= 0 || c.Size.MaxTotalPct > 1 {
		return fmt.Errorf("%w: max_total_pct must be in (0,1]", ErrInvalidBacktest)
	}
	if c.IntradayGuard.MinBoardFills < 1 {
		return fmt.Errorf("%w: intraday_guard.min_board_fills must be >= 1", ErrInvalidBacktest)
	}
	seen := make(map[string]bool, len(c.Rules))
	for _, r := range c.Rules {
		switch r.Action {
		case "open", "add", "reduce", "clear":
		default:
			return fmt.Errorf("%w: unknown action %q", ErrInvalidBacktest, r.Action)
		}
		if r.At != "" && r.At != "open" && r.At != "close" {
			return fmt.Errorf("%w: at must be open, close or empty", ErrInvalidBacktest)
		}
		if r.Action == "open" && r.At != "" {
			return fmt.Errorf("%w: open rules are intraday only", ErrInvalidBacktest)
		}
		if r.Action == "reduce" && (r.Fraction <= 0 || r.Fraction > 1) {
			return fmt.Errorf("%w: reduce fraction must be in (0,1]", ErrInvalidBacktest)
		}
		if r.Size != nil {
			switch r.Size.Type {
			case "pct":
				if r.Size.Value <= 0 || r.Size.Value > 1 {
					return fmt.Errorf("%w: pct size must be in (0,1]", ErrInvalidBacktest)
				}
			case "amount":
				if r.Size.Value <= 0 {
					return fmt.Errorf("%w: amount size must be > 0", ErrInvalidBacktest)
				}
			default:
				return fmt.Errorf("%w: size type must be pct or amount", ErrInvalidBacktest)
			}
		}
		if seen[r.ID] {
			return fmt.Errorf("%w: duplicate rule id %q", ErrInvalidBacktest, r.ID)
		}
		seen[r.ID] = true
		exitSide := r.Action == "clear" || r.Action == "reduce"
		if err := validateTradeRule(r.Trigger, exitSide); err != nil {
			return err
		}
	}
	return nil
}

func validateBacktestRange(from, to string) error {
	for _, v := range []string{from, to} {
		if _, err := time.Parse("2006-01-02", v); err != nil {
			return fmt.Errorf("%w: dates must be YYYY-MM-DD", ErrInvalidBacktest)
		}
	}
	if from > to {
		return fmt.Errorf("%w: from must be <= to", ErrInvalidBacktest)
	}
	start, _ := time.Parse("2006-01-02", from)
	end, _ := time.Parse("2006-01-02", to)
	if end.Sub(start).Hours() > 365*24 {
		return fmt.Errorf("%w: range must be <= 365 days", ErrInvalidBacktest)
	}
	return nil
}

func validateTradeRule(rule model.TradeRule, exit bool) error {
	// Validation uses the shared condition registry/contract; domain=trade_trigger
	// and AllowExitOnly reject close-only fields in entry/add triggers.
	if err := condition.ValidateGroup(rule.Logic, rule.Conditions, condition.ValidateOptions{
		Domains:       []string{condition.DomainTradeTrigger},
		AllowExitOnly: exit,
	}); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidBacktest, err)
	}
	return nil
}

func baselineSummary(capital float64) model.BacktestSummary {
	return model.BacktestSummary{
		InitialCapital: capital, FinalEquity: capital, Skipped: map[string]int{}, Warnings: []string{},
	}
}
