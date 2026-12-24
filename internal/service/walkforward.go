package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"strings"
	"time"

	"github.com/whaeon/record/internal/model"
)

const (
	walkForwardVariantKind         = "walk_forward"
	walkForwardInternalVariantKind = "walk_forward_internal"
)

var errWalkForwardCancelled = errors.New("walk-forward cancelled")

type walkForwardWindowPlan struct {
	Index     int
	TrainFrom string
	TrainTo   string
	TestFrom  string
	TestTo    string
}

type walkForwardCandidate struct {
	Name   string
	Config model.BacktestConfig
}

type walkForwardCandidateResult struct {
	Candidate walkForwardCandidate
	Summary   model.BacktestSummary
}

type walkForwardRunResult struct {
	Summary model.BacktestSummary
	Daily   []model.BacktestDaily
}

func normalizeWalkForwardConfig(req model.WalkForwardConfig) (model.WalkForwardConfig, error) {
	out := req
	if out.TrainDays <= 0 || out.TestDays <= 0 {
		return out, fmt.Errorf("%w: walk-forward train_days and test_days must be >= 1", ErrInvalidBacktest)
	}
	if out.StepDays <= 0 {
		out.StepDays = out.TestDays
	}
	if out.StepDays < out.TestDays {
		return out, fmt.Errorf("%w: walk-forward step_days must be >= test_days to keep test windows non-overlapping", ErrInvalidBacktest)
	}
	out.Objective = strings.ToLower(strings.TrimSpace(out.Objective))
	if out.Objective == "" {
		out.Objective = "total_return"
	}
	switch out.Objective {
	case "total_return", "sharpe_ratio", "calmar_ratio":
	default:
		return out, fmt.Errorf("%w: walk-forward objective must be total_return, sharpe_ratio or calmar_ratio", ErrInvalidBacktest)
	}
	if len(out.Candidates) > 20 {
		return out, fmt.Errorf("%w: walk-forward candidates must be <= 20", ErrInvalidBacktest)
	}
	if len(out.Candidates) > 0 {
		normalized := make([]model.BacktestConfig, 0, len(out.Candidates))
		for i, c := range out.Candidates {
			if c.WalkForward != nil {
				return out, fmt.Errorf("%w: walk-forward candidate %d cannot contain walk_forward", ErrInvalidBacktest, i+1)
			}
			cfg := normalizeBacktestConfig(c)
			cfg.WalkForward = nil
			if err := validateBacktestConfig(cfg); err != nil {
				return out, fmt.Errorf("%w: walk-forward candidate %d: %v", ErrInvalidBacktest, i+1, err)
			}
			// Candidate comparisons are return-based; benchmark loading is not
			// needed inside rolling training/test sub-windows.
			cfg.Benchmark = "none"
			normalized = append(normalized, cfg)
		}
		out.Candidates = normalized
	}
	return out, nil
}

// splitWalkForwardWindows slices trading dates into contiguous rolling
// train/test windows. Test windows never overlap (step_days >= test_days), and
// each test window starts strictly after its own training window ends.
func splitWalkForwardWindows(dates []string, req model.WalkForwardConfig) ([]walkForwardWindowPlan, error) {
	if req.TrainDays <= 0 || req.TestDays <= 0 || req.StepDays <= 0 {
		return nil, fmt.Errorf("%w: invalid walk-forward window sizes", ErrInvalidBacktest)
	}
	if req.StepDays < req.TestDays {
		return nil, fmt.Errorf("%w: step_days must be >= test_days", ErrInvalidBacktest)
	}
	plans := make([]walkForwardWindowPlan, 0, 16)
	span := req.TrainDays + req.TestDays
	for start := 0; start+span <= len(dates); start += req.StepDays {
		plans = append(plans, walkForwardWindowPlan{
			Index:     len(plans) + 1,
			TrainFrom: dates[start],
			TrainTo:   dates[start+req.TrainDays-1],
			TestFrom:  dates[start+req.TrainDays],
			TestTo:    dates[start+req.TrainDays+req.TestDays-1],
		})
	}
	if len(plans) == 0 {
		return nil, fmt.Errorf("%w: date range too short: need at least train_days+test_days=%d trading days", ErrInvalidBacktest, span)
	}
	return plans, nil
}

func buildWalkForwardCandidates(base model.BacktestConfig, req model.WalkForwardConfig) ([]walkForwardCandidate, error) {
	if len(req.Candidates) > 0 {
		out := make([]walkForwardCandidate, 0, len(req.Candidates))
		for i, c := range req.Candidates {
			cfg := c
			cfg.WalkForward = nil
			cfg.Benchmark = "none"
			out = append(out, walkForwardCandidate{Name: fmt.Sprintf("candidate_%d", i+1), Config: cfg})
		}
		return out, nil
	}
	cfg := normalizeBacktestConfig(base)
	cfg.WalkForward = nil
	cfg.Benchmark = "none"
	type axis struct {
		label   string
		baseVal float64
		set     func(*model.BacktestConfig, float64)
	}
	var ax axis
	switch {
	case cfg.PositionRisk.StopLossPct > 0:
		ax = axis{"stop_loss_pct", cfg.PositionRisk.StopLossPct, func(c *model.BacktestConfig, v float64) { c.PositionRisk.StopLossPct = v }}
	case cfg.PositionRisk.TakeProfitPct > 0:
		ax = axis{"take_profit_pct", cfg.PositionRisk.TakeProfitPct, func(c *model.BacktestConfig, v float64) { c.PositionRisk.TakeProfitPct = v }}
	case cfg.PositionRisk.RiskPerTradePct > 0:
		ax = axis{"risk_per_trade_pct", cfg.PositionRisk.RiskPerTradePct, func(c *model.BacktestConfig, v float64) { c.PositionRisk.RiskPerTradePct = v }}
	case cfg.PositionRisk.VolatilityTargetPct > 0:
		ax = axis{"volatility_target_pct", cfg.PositionRisk.VolatilityTargetPct, func(c *model.BacktestConfig, v float64) { c.PositionRisk.VolatilityTargetPct = v }}
	default:
		if cfg.Size.EquityPct <= 0 {
			cfg.Size.EquityPct = 0.33
		}
		ax = axis{"equity_pct", cfg.Size.EquityPct, func(c *model.BacktestConfig, v float64) { c.Size.EquityPct = v }}
	}
	factors := []struct {
		label string
		mult  float64
	}{
		{"0.5x", 0.5}, {"1.0x", 1}, {"1.5x", 1.5},
	}
	out := make([]walkForwardCandidate, 0, len(factors))
	seen := map[float64]bool{}
	for _, f := range factors {
		val := ax.baseVal * f.mult
		if val > 1 {
			val = 1
		}
		if val < 0.001 {
			val = 0.001
		}
		val = math.Round(val*1e6) / 1e6
		if seen[val] {
			continue
		}
		seen[val] = true
		c := cfg
		ax.set(&c, val)
		if err := validateBacktestConfig(c); err != nil {
			return nil, fmt.Errorf("%w: auto candidate %s%s: %v", ErrInvalidBacktest, ax.label, f.label, err)
		}
		out = append(out, walkForwardCandidate{Name: ax.label + "_" + f.label, Config: c})
	}
	return out, nil
}

func walkForwardObjectiveScore(summary model.BacktestSummary, objective string) float64 {
	switch objective {
	case "sharpe_ratio":
		return summary.SharpeRatio
	case "calmar_ratio":
		return summary.CalmarRatio
	default:
		return summary.TotalReturn
	}
}

// selectWalkForwardCandidate picks a parameter config using only results
// produced on the training window. It deliberately receives no test result.
func selectWalkForwardCandidate(results []walkForwardCandidateResult, objective string) (int, []model.WalkForwardCandidateScore) {
	scores := make([]model.WalkForwardCandidateScore, 0, len(results))
	best := 0
	bestScore := math.Inf(-1)
	for i, r := range results {
		score := walkForwardObjectiveScore(r.Summary, objective)
		scores = append(scores, model.WalkForwardCandidateScore{
			Name: r.Candidate.Name, TrainReturn: r.Summary.TotalReturn,
			TrainSharpe: r.Summary.SharpeRatio, TrainCalmar: r.Summary.CalmarRatio,
		})
		if i == 0 || score > bestScore+1e-12 {
			best = i
			bestScore = score
		}
	}
	if len(scores) > 0 {
		scores[best].Selected = true
	}
	return best, scores
}

// runWalkForwardWindows executes the rolling windows in order. Training
// candidates are run only on [TrainFrom, TrainTo]; the selected config is then
// run once on [TestFrom, TestTo]. The test execution result never flows back
// into candidate selection.
func runWalkForwardWindows(
	ctx context.Context,
	plans []walkForwardWindowPlan,
	candidates []walkForwardCandidate,
	objective string,
	execute func(ctx context.Context, from, to string, cfg model.BacktestConfig, needDaily bool) (walkForwardRunResult, error),
	progress func(done, total int, step string),
) ([]model.WalkForwardWindow, []model.BacktestSummary, [][]model.BacktestDaily, error) {
	if len(candidates) == 0 {
		return nil, nil, nil, fmt.Errorf("%w: no walk-forward candidates", ErrInvalidBacktest)
	}
	total := len(plans) * (len(candidates) + 1)
	done := 0
	report := func(step string) {
		if progress != nil {
			progress(done, total, step)
		}
	}
	report("滚动验证：准备窗口")
	windows := make([]model.WalkForwardWindow, 0, len(plans))
	testSummaries := make([]model.BacktestSummary, 0, len(plans))
	testDailies := make([][]model.BacktestDaily, 0, len(plans))
	for _, wp := range plans {
		if err := ctx.Err(); err != nil {
			return nil, nil, nil, err
		}
		trainResults := make([]walkForwardCandidateResult, 0, len(candidates))
		for _, cand := range candidates {
			if err := ctx.Err(); err != nil {
				return nil, nil, nil, err
			}
			report(fmt.Sprintf("窗口 %d/%d 训练候选 %s", wp.Index, len(plans), cand.Name))
			res, err := execute(ctx, wp.TrainFrom, wp.TrainTo, cand.Config, false)
			if err != nil {
				if errors.Is(err, errWalkForwardCancelled) {
					return nil, nil, nil, err
				}
				return nil, nil, nil, fmt.Errorf("训练窗口回测失败（%s~%s · %s）: %w",
					wp.TrainFrom, wp.TrainTo, cand.Name, err)
			}
			trainResults = append(trainResults, walkForwardCandidateResult{Candidate: cand, Summary: res.Summary})
			done++
			report(fmt.Sprintf("窗口 %d/%d 训练候选 %s 完成", wp.Index, len(plans), cand.Name))
		}
		if len(trainResults) == 0 {
			return nil, nil, nil, fmt.Errorf("%w: no walk-forward training results", ErrInvalidBacktest)
		}
		bestIdx, scores := selectWalkForwardCandidate(trainResults, objective)
		best := trainResults[bestIdx]
		if err := ctx.Err(); err != nil {
			return nil, nil, nil, err
		}
		report(fmt.Sprintf("窗口 %d/%d 样本外验证 %s", wp.Index, len(plans), best.Candidate.Name))
		testRes, err := execute(ctx, wp.TestFrom, wp.TestTo, best.Candidate.Config, true)
		if err != nil {
			if errors.Is(err, errWalkForwardCancelled) {
				return nil, nil, nil, err
			}
			return nil, nil, nil, fmt.Errorf("样本外窗口回测失败（%s~%s）: %w",
				wp.TestFrom, wp.TestTo, err)
		}
		ts := testRes.Summary
		windows = append(windows, model.WalkForwardWindow{
			Index: wp.Index, TrainFrom: wp.TrainFrom, TrainTo: wp.TrainTo,
			TestFrom: wp.TestFrom, TestTo: wp.TestTo,
			BestCandidate: best.Candidate.Name,
			TrainReturn:   best.Summary.TotalReturn, TrainSharpe: best.Summary.SharpeRatio, TrainCalmar: best.Summary.CalmarRatio,
			TestIsOutOfSample: true,
			TestReturn:        ts.TotalReturn, TestMaxDrawdown: ts.MaxDrawdown, TestSharpe: ts.SharpeRatio,
			TestTradeCount: ts.TradeCount, TestWinCount: ts.WinCount, TestLossCount: ts.LossCount, TestWinRate: ts.WinRate,
			Candidates: scores,
		})
		testSummaries = append(testSummaries, ts)
		testDailies = append(testDailies, testRes.Daily)
		done++
		report(fmt.Sprintf("窗口 %d/%d 样本外验证完成", wp.Index, len(plans)))
	}
	return windows, testSummaries, testDailies, nil
}

func aggregateWalkForwardResult(
	initial float64,
	req model.WalkForwardConfig,
	windows []model.WalkForwardWindow,
	testSummaries []model.BacktestSummary,
	testDailies [][]model.BacktestDaily,
) (model.WalkForwardResult, model.BacktestSummary) {
	res := model.WalkForwardResult{
		OutOfSample: true,
		TrainDays:   req.TrainDays, TestDays: req.TestDays, StepDays: req.StepDays,
		Objective: req.Objective, Windows: windows,
		OOSWindowCount: len(windows),
	}
	winReturns := make([]float64, 0, len(windows))
	oosComp := 1.0
	for i, w := range windows {
		winReturns = append(winReturns, w.TestReturn)
		oosComp *= 1 + w.TestReturn
		if w.TestReturn > 0 {
			res.OOSPositiveWindows++
		}
		if i == 0 || w.TestReturn < res.OOSWorstWindowReturn {
			res.OOSWorstWindowReturn = w.TestReturn
		}
		if i == 0 || w.TestReturn > res.OOSBestWindowReturn {
			res.OOSBestWindowReturn = w.TestReturn
		}
	}
	res.OOSCompoundedReturn = oosComp - 1
	if len(winReturns) > 0 {
		mean, std := meanStd(winReturns)
		res.OOSAverageWindowReturn = mean
		res.OOSReturnStdDev = std
		res.OOSPositiveRate = float64(res.OOSPositiveWindows) / float64(len(winReturns))
	}
	// OOS combined drawdown/Sharpe from chained test-window equity curves.
	cur, peak := initial, initial
	maxDD := 0.0
	dailyReturns := make([]float64, 0, len(windows)*req.TestDays)
	for i, w := range windows {
		var rows []model.BacktestDaily
		if i < len(testDailies) {
			rows = testDailies[i]
		}
		prev := initial
		for _, row := range rows {
			r := 0.0
			if prev > 0 {
				r = row.Equity/prev - 1
			}
			dailyReturns = append(dailyReturns, r)
			cur *= 1 + r
			if cur > peak {
				peak = cur
			}
			if peak > 0 {
				dd := (peak - cur) / peak
				if dd > maxDD {
					maxDD = dd
				}
			}
			prev = row.Equity
		}
		if len(rows) == 0 {
			r := w.TestReturn
			dailyReturns = append(dailyReturns, r)
			cur *= 1 + r
			if cur > peak {
				peak = cur
			}
			if peak > 0 {
				dd := (peak - cur) / peak
				if dd > maxDD {
					maxDD = dd
				}
			}
			if w.TestMaxDrawdown > maxDD {
				maxDD = w.TestMaxDrawdown
			}
		}
	}
	res.OOSMaxDrawdown = maxDD
	if mean, std := meanStd(dailyReturns); std > 0 {
		res.OOSSharpeRatio = mean / std * math.Sqrt(250)
	}
	res.Unstable = len(windows) < 2 || res.OOSPositiveRate < 0.6 || res.OOSCompoundedReturn <= 0
	if res.Unstable {
		parts := make([]string, 0, 3)
		if len(windows) < 2 {
			parts = append(parts, "样本外窗口不足 2 个")
		}
		if res.OOSPositiveRate < 0.6 {
			parts = append(parts, fmt.Sprintf("正收益窗口占比 %.0f%% < 60%%", res.OOSPositiveRate*100))
		}
		if res.OOSCompoundedReturn <= 0 {
			parts = append(parts, fmt.Sprintf("样本外累计收益 %.2f%% <= 0", res.OOSCompoundedReturn*100))
		}
		res.StabilityNote = "样本外不稳定：" + strings.Join(parts, "；")
	}

	summary := baselineSummary(initial)
	summary.FinalEquity = initial * (1 + res.OOSCompoundedReturn)
	summary.TotalReturn = res.OOSCompoundedReturn
	totalTestDays := len(windows) * req.TestDays
	if initial > 0 && summary.FinalEquity > 0 && totalTestDays > 0 {
		summary.AnnualizedReturn = math.Pow(summary.FinalEquity/initial, 250/float64(totalTestDays)) - 1
	}
	summary.MaxDrawdown = res.OOSMaxDrawdown
	summary.SharpeRatio = res.OOSSharpeRatio
	var trades, wins, losses, unfilledOrders int
	var unfilledShares int64
	var totalFee, slippage float64
	for _, ts := range testSummaries {
		trades += ts.TradeCount
		wins += ts.WinCount
		losses += ts.LossCount
		unfilledOrders += ts.UnfilledOrders
		unfilledShares += ts.UnfilledShares
		totalFee += ts.TotalFee
		slippage += ts.SlippageCost
	}
	summary.TradeCount = trades
	summary.WinCount = wins
	summary.LossCount = losses
	if trades > 0 {
		summary.WinRate = float64(wins) / float64(trades) * 100
	}
	summary.UnfilledOrders = unfilledOrders
	summary.UnfilledShares = unfilledShares
	summary.TotalFee = totalFee
	if initial > 0 {
		summary.FeeDragPct = totalFee / initial * 100
	}
	summary.SlippageCost = slippage
	summary.SampleSufficient = trades >= 30
	if trades < 30 {
		summary.SampleNote = fmt.Sprintf("样本不足：样本外仅 %d 笔交易（建议至少 30 笔）", trades)
	}
	summary.WalkForward = &res
	if res.Unstable {
		summary.Warnings = append(summary.Warnings, res.StabilityNote)
	} else {
		summary.Warnings = append(summary.Warnings,
			fmt.Sprintf("样本外滚动验证完成：%d 个窗口，正收益占比 %.0f%%", len(windows), res.OOSPositiveRate*100))
	}
	return res, summary
}

// CreateWalkForward creates a child rolling-validation job. Each window picks
// its best candidate using only its training sub-window, then runs that config
// once on the untouched test sub-window.
func (s *BacktestService) CreateWalkForward(
	ctx context.Context,
	userID int64,
	baseRunID int64,
	req model.WalkForwardConfig,
) (*model.BacktestRun, error) {
	if s == nil || s.db == nil {
		return nil, ErrNotFound
	}
	base, err := s.runs.Get(ctx, baseRunID)
	if err != nil {
		return nil, err
	}
	if base == nil {
		return nil, ErrNotFound
	}
	if base.Status != "success" {
		return nil, fmt.Errorf("%w: base run must be successful", ErrInvalidBacktest)
	}
	if base.VariantKind == walkForwardVariantKind {
		return nil, fmt.Errorf("%w: cannot run walk-forward on a walk-forward result", ErrInvalidBacktest)
	}
	normReq, err := normalizeWalkForwardConfig(req)
	if err != nil {
		return nil, err
	}
	// Fail fast for ranges that cannot hold one complete train+test window.
	if _, err := splitWalkForwardWindows(tradingDaysBetween(base.From, base.To), normReq); err != nil {
		return nil, err
	}
	baseCfg := normalizeBacktestConfig(base.Config)
	baseCfg.WalkForward = nil
	baseCfg.Benchmark = "none"
	if _, err := buildWalkForwardCandidates(baseCfg, normReq); err != nil {
		return nil, err
	}
	active, err := s.runs.Active(ctx)
	if err != nil {
		return nil, err
	}
	if active != nil {
		return nil, ErrBacktestActive
	}
	cfg := normalizeBacktestConfig(base.Config)
	cfg.WalkForward = &normReq
	dv := make(map[string]any, len(base.DataVersions))
	for k, v := range base.DataVersions {
		dv[k] = v
	}
	now := nowISO()
	run := &model.BacktestRun{
		StrategyID: base.StrategyID, StrategyName: base.StrategyName,
		RevisionID: base.RevisionID, From: base.From, To: base.To,
		Status: "pending", Config: cfg, IR: base.IR,
		Summary: baselineSummary(cfg.Size.InitialCapital), DataVersions: dv,
		CreatedAt: now, ParentRunID: base.ID, VariantKind: walkForwardVariantKind,
	}
	if err := s.runs.Create(ctx, run); err != nil {
		return nil, err
	}
	go s.executeWalkForward(base.StrategyID, run.ID, userID)
	return run, nil
}

func (s *BacktestService) executeWalkForward(strategyID, runID, userID int64) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Minute)
	defer cancel()
	err := s.withUserSchema(ctx, userID, func(uctx context.Context) error {
		return s.runWalkForward(uctx, strategyID, runID)
	})
	if err == nil {
		return
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		err = fmt.Errorf("滚动验证执行失败: %w", err)
	}
	log.Printf("backtest: user_id=%d task=walk_forward run=%d: %v", userID, runID, err)
	_ = s.withUserSchema(context.Background(), userID, func(uctx context.Context) error {
		cur, _ := s.runs.Get(uctx, runID)
		if cur != nil && cur.Status == "cancelled" {
			return nil
		}
		return s.runs.FinalizePreserveProgress(uctx, runID, "failed", baselineSummary(0), err.Error(), nowISO())
	})
}

func (s *BacktestService) runWalkForward(ctx context.Context, strategyID, runID int64) error {
	run, err := s.runs.Get(ctx, runID)
	if err != nil {
		return err
	}
	if run == nil || run.Status == "cancelled" {
		return nil
	}
	if run.StrategyID != strategyID {
		return fmt.Errorf("run strategy mismatch")
	}
	if err := s.runs.MarkRunning(ctx, runID, nowISO()); err != nil {
		return err
	}
	if run.Config.WalkForward == nil {
		return fmt.Errorf("missing walk_forward config")
	}
	req, err := normalizeWalkForwardConfig(*run.Config.WalkForward)
	if err != nil {
		return err
	}
	dates := tradingDaysBetween(run.From, run.To)
	plans, err := splitWalkForwardWindows(dates, req)
	if err != nil {
		return err
	}
	baseCfg := normalizeBacktestConfig(run.Config)
	baseCfg.WalkForward = nil
	baseCfg.Benchmark = "none"
	candidates, err := buildWalkForwardCandidates(baseCfg, req)
	if err != nil {
		return err
	}
	initial := baseCfg.Size.InitialCapital
	cancelled := func() bool {
		cur, gerr := s.runs.Get(ctx, runID)
		return gerr == nil && cur != nil && cur.Status == "cancelled"
	}
	execute := func(ctx context.Context, from, to string, cfg model.BacktestConfig, needDaily bool) (walkForwardRunResult, error) {
		if cancelled() {
			return walkForwardRunResult{}, errWalkForwardCancelled
		}
		now := nowISO()
		tmp := &model.BacktestRun{
			StrategyID: run.StrategyID, StrategyName: run.StrategyName, RevisionID: run.RevisionID,
			From: from, To: to, Status: "pending",
			Config: cfg, IR: run.IR,
			Summary: baselineSummary(cfg.Size.InitialCapital), DataVersions: map[string]any{},
			CreatedAt: now, ParentRunID: runID, VariantKind: walkForwardInternalVariantKind,
		}
		if cerr := s.runs.Create(ctx, tmp); cerr != nil {
			return walkForwardRunResult{}, cerr
		}
		defer func() {
			_, _ = s.runs.Delete(context.WithoutCancel(ctx), tmp.ID)
		}()
		runErr := s.runBacktest(ctx, strategyID, tmp.ID)
		res, _ := s.runs.Get(ctx, tmp.ID)
		var daily []model.BacktestDaily
		if needDaily && res != nil {
			daily, _ = s.runs.Daily(ctx, tmp.ID)
		}
		if runErr != nil {
			return walkForwardRunResult{}, runErr
		}
		if res == nil || res.Status != "success" {
			msg := "unknown"
			if res != nil && res.Error != "" {
				msg = res.Error
			}
			return walkForwardRunResult{}, fmt.Errorf("%s~%s 回测未成功: %s", from, to, msg)
		}
		return walkForwardRunResult{Summary: res.Summary, Daily: daily}, nil
	}
	progress := func(done, total int, step string) {
		_ = s.runs.UpdateProgress(ctx, runID, done, total, step)
	}
	windows, testSummaries, testDailies, err := runWalkForwardWindows(
		ctx, plans, candidates, req.Objective, execute, progress)
	if errors.Is(err, errWalkForwardCancelled) {
		return nil
	}
	if err != nil {
		return err
	}
	if cancelled() {
		return nil
	}
	_, summary := aggregateWalkForwardResult(initial, req, windows, testSummaries, testDailies)
	total := len(plans) * (len(candidates) + 1)
	return s.runs.Finalize(ctx, runID, "success", summary, "", nowISO(), total, total)
}
