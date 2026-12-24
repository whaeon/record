package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	appdb "github.com/whaeon/record/internal/db"
	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/repository"
)

func TestNormalizeWalkForwardConfig(t *testing.T) {
	req, err := normalizeWalkForwardConfig(model.WalkForwardConfig{TrainDays: 5, TestDays: 3})
	if err != nil {
		t.Fatal(err)
	}
	if req.StepDays != 3 || req.Objective != "total_return" {
		t.Fatalf("defaults step=%d objective=%q, want 3/total_return", req.StepDays, req.Objective)
	}
	explicit, err := normalizeWalkForwardConfig(model.WalkForwardConfig{
		TrainDays: 10, TestDays: 4, StepDays: 5, Objective: " SHARPE_RATIO ",
	})
	if err != nil {
		t.Fatal(err)
	}
	if explicit.StepDays != 5 || explicit.Objective != "sharpe_ratio" {
		t.Fatalf("normalized=%+v", explicit)
	}

	invalid := []model.WalkForwardConfig{
		{TrainDays: 0, TestDays: 3},
		{TrainDays: 5, TestDays: 0},
		{TrainDays: 5, TestDays: 3, StepDays: 2},
		{TrainDays: 5, TestDays: 3, Objective: "profit_factor"},
	}
	for i, r := range invalid {
		if _, err := normalizeWalkForwardConfig(r); !errors.Is(err, ErrInvalidBacktest) {
			t.Fatalf("invalid[%d] %+v err=%v, want ErrInvalidBacktest", i, r, err)
		}
	}

	badCfg := defaultBacktestConfig()
	badCfg.Benchmark = "sp500"
	if _, err := normalizeWalkForwardConfig(model.WalkForwardConfig{
		TrainDays: 5, TestDays: 3, Candidates: []model.BacktestConfig{badCfg},
	}); !errors.Is(err, ErrInvalidBacktest) {
		t.Fatalf("invalid candidate err=%v, want ErrInvalidBacktest", err)
	}
	withNested := defaultBacktestConfig()
	withNested.WalkForward = &model.WalkForwardConfig{TrainDays: 2, TestDays: 1}
	if _, err := normalizeWalkForwardConfig(model.WalkForwardConfig{
		TrainDays: 5, TestDays: 3, Candidates: []model.BacktestConfig{withNested},
	}); !errors.Is(err, ErrInvalidBacktest) {
		t.Fatalf("nested walk-forward candidate err=%v, want ErrInvalidBacktest", err)
	}
	tooMany := make([]model.BacktestConfig, 21)
	for i := range tooMany {
		tooMany[i] = defaultBacktestConfig()
	}
	if _, err := normalizeWalkForwardConfig(model.WalkForwardConfig{
		TrainDays: 5, TestDays: 3, Candidates: tooMany,
	}); !errors.Is(err, ErrInvalidBacktest) {
		t.Fatalf("21 candidates err=%v, want ErrInvalidBacktest", err)
	}

	goodCand := defaultBacktestConfig()
	goodCand.Benchmark = "hs300"
	got, err := normalizeWalkForwardConfig(model.WalkForwardConfig{
		TrainDays: 5, TestDays: 3, Candidates: []model.BacktestConfig{goodCand},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Candidates[0].Benchmark != "none" || got.Candidates[0].WalkForward != nil {
		t.Fatalf("normalized candidate=%+v", got.Candidates[0])
	}
}

func TestSplitWalkForwardWindows(t *testing.T) {
	dates := make([]string, 0, 25)
	for i := 1; i <= 25; i++ {
		dates = append(dates, fmt.Sprintf("2026-01-%02d", i))
	}
	req := model.WalkForwardConfig{TrainDays: 6, TestDays: 4, StepDays: 4}
	plans, err := splitWalkForwardWindows(dates, req)
	if err != nil {
		t.Fatal(err)
	}
	// starts at 0,4,8,12,16; start+10<=25 => 0..15 = 4 windows.
	if len(plans) != 4 {
		t.Fatalf("plans=%d, want 4: %+v", len(plans), plans)
	}
	want := []walkForwardWindowPlan{
		{Index: 1, TrainFrom: dates[0], TrainTo: dates[5], TestFrom: dates[6], TestTo: dates[9]},
		{Index: 2, TrainFrom: dates[4], TrainTo: dates[9], TestFrom: dates[10], TestTo: dates[13]},
		{Index: 3, TrainFrom: dates[8], TrainTo: dates[13], TestFrom: dates[14], TestTo: dates[17]},
		{Index: 4, TrainFrom: dates[12], TrainTo: dates[17], TestFrom: dates[18], TestTo: dates[21]},
	}
	for i, w := range want {
		if plans[i] != w {
			t.Fatalf("plan[%d]=%+v, want %+v", i, plans[i], w)
		}
		if plans[i].TrainTo >= plans[i].TestFrom {
			t.Fatalf("plan[%d] train overlaps test: %+v", i, plans[i])
		}
		if i > 0 && plans[i].TestFrom <= plans[i-1].TestTo {
			t.Fatalf("test windows overlap: %+v then %+v", plans[i-1], plans[i])
		}
	}

	// Step > test leaves a gap and reduces the number of windows.
	strided, err := splitWalkForwardWindows(dates, model.WalkForwardConfig{TrainDays: 6, TestDays: 3, StepDays: 5})
	if err != nil {
		t.Fatal(err)
	}
	// starts 0,5,10,15 => 4 windows (start+9<=25 for 0..15, 20+9=29 > 25).
	if len(strided) != 4 {
		t.Fatalf("strided plans=%d, want 4", len(strided))
	}
	if strided[1].TestFrom <= strided[0].TestTo {
		t.Fatalf("strided test windows overlap: %+v", strided)
	}
	if _, err := splitWalkForwardWindows(dates[:9], model.WalkForwardConfig{TrainDays: 6, TestDays: 4, StepDays: 4}); !errors.Is(err, ErrInvalidBacktest) {
		t.Fatalf("short range err=%v, want ErrInvalidBacktest", err)
	}
	if _, err := splitWalkForwardWindows(dates, model.WalkForwardConfig{TrainDays: 6, TestDays: 4, StepDays: 3}); !errors.Is(err, ErrInvalidBacktest) {
		t.Fatalf("step<test err=%v, want ErrInvalidBacktest", err)
	}
}

func TestBuildWalkForwardCandidates(t *testing.T) {
	base := defaultBacktestConfig()
	base.Size.EquityPct = 0.4
	cands, err := buildWalkForwardCandidates(base, model.WalkForwardConfig{TrainDays: 5, TestDays: 3, StepDays: 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 3 {
		t.Fatalf("auto candidates=%d, want 3", len(cands))
	}
	names := []string{"equity_pct_0.5x", "equity_pct_1.0x", "equity_pct_1.5x"}
	vals := []float64{0.2, 0.4, 0.6}
	for i, c := range cands {
		if c.Name != names[i] {
			t.Fatalf("cand[%d] name=%q, want %q", i, c.Name, names[i])
		}
		if math.Abs(c.Config.Size.EquityPct-vals[i]) > 1e-12 {
			t.Fatalf("cand[%d] equity=%v, want %v", i, c.Config.Size.EquityPct, vals[i])
		}
		if c.Config.Benchmark != "none" || c.Config.WalkForward != nil {
			t.Fatalf("cand[%d] config=%+v", i, c.Config)
		}
	}
	if base.Size.EquityPct != 0.4 {
		t.Fatalf("base config mutated: %v", base.Size.EquityPct)
	}
	// Stop-loss axis is selected when the base config has a stop loss.
	riskBase := defaultBacktestConfig()
	riskBase.PositionRisk.StopLossPct = 0.08
	riskCands, err := buildWalkForwardCandidates(riskBase, model.WalkForwardConfig{TrainDays: 5, TestDays: 3, StepDays: 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(riskCands) != 3 || riskCands[0].Name != "stop_loss_pct_0.5x" ||
		math.Abs(riskCands[0].Config.PositionRisk.StopLossPct-0.04) > 1e-12 {
		t.Fatalf("risk candidates=%+v", riskCands)
	}
	// Explicit candidates keep their order and get candidate_N names.
	explicitReq, err := normalizeWalkForwardConfig(model.WalkForwardConfig{
		TrainDays: 5, TestDays: 3, Candidates: []model.BacktestConfig{base, riskBase},
	})
	if err != nil {
		t.Fatal(err)
	}
	explicit, err := buildWalkForwardCandidates(base, explicitReq)
	if err != nil {
		t.Fatal(err)
	}
	if len(explicit) != 2 || explicit[0].Name != "candidate_1" || explicit[1].Name != "candidate_2" {
		t.Fatalf("explicit candidates=%+v", explicit)
	}
}

func TestWalkForwardSelectionDoesNotLeakTestData(t *testing.T) {
	plans := []walkForwardWindowPlan{
		{Index: 1, TrainFrom: "2026-01-01", TrainTo: "2026-01-10", TestFrom: "2026-01-11", TestTo: "2026-01-13"},
		{Index: 2, TrainFrom: "2026-01-14", TrainTo: "2026-01-23", TestFrom: "2026-01-24", TestTo: "2026-01-26"},
	}
	low := defaultBacktestConfig()
	low.Size.EquityPct = 0.2
	high := defaultBacktestConfig()
	high.Size.EquityPct = 0.8
	candidates := []walkForwardCandidate{
		{Name: "low", Config: low},
		{Name: "high", Config: high},
	}
	type call struct {
		from, to  string
		equity    float64
		needDaily bool
	}
	var calls []call
	execute := func(ctx context.Context, from, to string, cfg model.BacktestConfig, needDaily bool) (walkForwardRunResult, error) {
		calls = append(calls, call{from: from, to: to, equity: cfg.Size.EquityPct, needDaily: needDaily})
		if !needDaily {
			// Training: low materially wins total_return on every train window.
			ret, sharpe := 0.20, 1.0
			if cfg.Size.EquityPct == 0.8 {
				ret, sharpe = 0.05, 2.0
			}
			return walkForwardRunResult{Summary: model.BacktestSummary{TotalReturn: ret, SharpeRatio: sharpe}}, nil
		}
		// Test execution must use the training winner "low". A test value
		// favouring "high" must never be consulted for selection.
		if cfg.Size.EquityPct != 0.2 {
			t.Errorf("test window %s~%s ran %v candidate, want low", from, to, cfg.Size.EquityPct)
		}
		eq := 100000 * 0.97
		if cfg.Size.EquityPct == 0.8 {
			eq = 100000 * 2.0 // would dominate if test data leaked into selection
		}
		daily := []model.BacktestDaily{{Date: from, Equity: eq}}
		return walkForwardRunResult{
			Summary: model.BacktestSummary{TotalReturn: eq/100000 - 1, MaxDrawdown: 0.03, SharpeRatio: -0.5, TradeCount: 2},
			Daily:   daily,
		}, nil
	}
	windows, testSummaries, dailies, err := runWalkForwardWindows(
		context.Background(), plans, candidates, "total_return", execute, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(windows) != 2 || len(testSummaries) != 2 || len(dailies) != 2 {
		t.Fatalf("windows=%d summaries=%d dailies=%d", len(windows), len(testSummaries), len(dailies))
	}
	// 2 train candidates + 1 test per window.
	if len(calls) != 6 {
		t.Fatalf("calls=%d, want 6", len(calls))
	}
	trainByWindow := 0
	testByWindow := 0
	trainDates := map[string]bool{}
	testDates := map[string]bool{}
	for _, p := range plans {
		trainDates[p.TrainFrom] = true
		trainDates[p.TrainTo] = true
		testDates[p.TestFrom] = true
		testDates[p.TestTo] = true
	}
	for _, c := range calls {
		if c.needDaily {
			if c.from != plans[testByWindow].TestFrom || c.to != plans[testByWindow].TestTo {
				t.Fatalf("test call dates=%s~%s, want %s~%s", c.from, c.to, plans[testByWindow].TestFrom, plans[testByWindow].TestTo)
			}
			if c.equity != 0.2 {
				t.Fatalf("test call candidate=%v, want low 0.2", c.equity)
			}
			testByWindow++
			continue
		}
		if c.from != plans[trainByWindow/2].TrainFrom || c.to != plans[trainByWindow/2].TrainTo {
			t.Fatalf("train call dates=%s~%s, want %s~%s", c.from, c.to, plans[trainByWindow/2].TrainFrom, plans[trainByWindow/2].TrainTo)
		}
		if trainDates[c.from] == false || trainDates[c.to] == false {
			t.Fatalf("train call not in training range: %+v", c)
		}
		if testDates[c.from] || testDates[c.to] {
			t.Fatalf("training run touched a test boundary date: %+v", c)
		}
		trainByWindow++
	}
	if testByWindow != 2 {
		t.Fatalf("test runs=%d, want 2", testByWindow)
	}
	for i, w := range windows {
		if w.BestCandidate != "low" {
			t.Fatalf("window[%d] best=%q, want low", i, w.BestCandidate)
		}
		if !w.TestIsOutOfSample {
			t.Fatalf("window[%d] TestIsOutOfSample=false", i)
		}
		if math.Abs(w.TrainReturn-0.20) > 1e-9 || math.Abs(w.TestReturn+0.03) > 1e-9 {
			t.Fatalf("window[%d] returns train=%v test=%v", i, w.TrainReturn, w.TestReturn)
		}
		selected := 0
		for _, c := range w.Candidates {
			if c.Selected {
				selected++
				if c.Name != "low" {
					t.Fatalf("window[%d] selected candidate=%q", i, c.Name)
				}
			}
		}
		if selected != 1 {
			t.Fatalf("window[%d] selected count=%d", i, selected)
		}
	}
}

func TestAggregateWalkForwardStabilityAndOOSMark(t *testing.T) {
	req := model.WalkForwardConfig{TrainDays: 6, TestDays: 4, StepDays: 4, Objective: "total_return"}
	stableWindows := []model.WalkForwardWindow{
		{Index: 1, TestReturn: 0.10, TestIsOutOfSample: true, TestMaxDrawdown: 0.02},
		{Index: 2, TestReturn: 0.05, TestIsOutOfSample: true, TestMaxDrawdown: 0.01},
	}
	summaries := []model.BacktestSummary{
		{TradeCount: 20, WinCount: 12, LossCount: 8, TotalFee: 10, SlippageCost: 2},
		{TradeCount: 15, WinCount: 9, LossCount: 6, TotalFee: 5, SlippageCost: 1},
	}
	dailies := [][]model.BacktestDaily{
		{{Date: "2026-01-11", Equity: 110000}},
		{{Date: "2026-01-24", Equity: 105000}},
	}
	res, summary := aggregateWalkForwardResult(100000, req, stableWindows, summaries, dailies)
	if !res.OutOfSample {
		t.Fatal("walk-forward result must be marked out_of_sample")
	}
	if res.Unstable {
		t.Fatalf("stable sequence flagged unstable: %+v", res)
	}
	if math.Abs(res.OOSCompoundedReturn-(1.10*1.05-1)) > 1e-9 {
		t.Fatalf("oos compounded=%v, want 0.155", res.OOSCompoundedReturn)
	}
	if res.OOSPositiveWindows != 2 || math.Abs(res.OOSPositiveRate-1) > 1e-9 {
		t.Fatalf("positive windows=%d rate=%v", res.OOSPositiveWindows, res.OOSPositiveRate)
	}
	if math.Abs(res.OOSMaxDrawdown) > 1e-12 || res.OOSSharpeRatio <= 0 {
		t.Fatalf("maxDD=%v sharpe=%v", res.OOSMaxDrawdown, res.OOSSharpeRatio)
	}
	if summary.WalkForward == nil {
		t.Fatal("summary.walk_forward not attached")
	}
	if math.Abs(summary.TotalReturn-res.OOSCompoundedReturn) > 1e-9 ||
		math.Abs(summary.FinalEquity-115500) > 1e-6 {
		t.Fatalf("summary return=%v equity=%v", summary.TotalReturn, summary.FinalEquity)
	}
	if summary.TradeCount != 35 || summary.WinCount != 21 || math.Abs(summary.WinRate-60) > 1e-9 {
		t.Fatalf("aggregated trades=%d wins=%d rate=%v", summary.TradeCount, summary.WinCount, summary.WinRate)
	}
	if summary.UnfilledOrders != 0 || summary.SlippageCost != 3 || summary.TotalFee != 15 {
		t.Fatalf("aggregated costs=%+v", summary)
	}
	if !summary.SampleSufficient || summary.SampleNote != "" {
		t.Fatalf("sample flag=%v note=%q", summary.SampleSufficient, summary.SampleNote)
	}
	if len(summary.Warnings) == 0 || !strings.Contains(strings.Join(summary.Warnings, "|"), "样本外滚动验证完成") {
		t.Fatalf("warnings=%v", summary.Warnings)
	}

	// One window, mixed windows and non-positive compounded return are unstable.
	oneRes, oneSummary := aggregateWalkForwardResult(100000, req,
		stableWindows[:1], summaries[:1], dailies[:1])
	if !oneRes.Unstable || !strings.Contains(oneRes.StabilityNote, "窗口不足 2 个") {
		t.Fatalf("one window unstable=%v note=%q", oneRes.Unstable, oneRes.StabilityNote)
	}
	if !strings.Contains(strings.Join(oneSummary.Warnings, "|"), "样本外不稳定") {
		t.Fatalf("one window warnings=%v", oneSummary.Warnings)
	}

	mixed := []model.WalkForwardWindow{
		{Index: 1, TestReturn: 0.10, TestIsOutOfSample: true},
		{Index: 2, TestReturn: -0.02, TestIsOutOfSample: true},
	}
	mixedRes, _ := aggregateWalkForwardResult(100000, req, mixed, summaries, dailies)
	if !mixedRes.Unstable || !strings.Contains(mixedRes.StabilityNote, "正收益窗口占比 50%") {
		t.Fatalf("mixed unstable=%v note=%q", mixedRes.Unstable, mixedRes.StabilityNote)
	}
	negative := []model.WalkForwardWindow{
		{Index: 1, TestReturn: 0.01, TestIsOutOfSample: true},
		{Index: 2, TestReturn: -0.02, TestIsOutOfSample: true},
	}
	negRes, _ := aggregateWalkForwardResult(100000, req, negative, summaries, dailies)
	if !negRes.Unstable || !strings.Contains(negRes.StabilityNote, "样本外累计收益") {
		t.Fatalf("negative unstable=%v note=%q", negRes.Unstable, negRes.StabilityNote)
	}
	// Chained drawdown spans the boundary between test windows.
	ddRes, _ := aggregateWalkForwardResult(100000, req, stableWindows,
		[]model.BacktestSummary{{}, {}},
		[][]model.BacktestDaily{
			{{Date: "d1", Equity: 110000}},
			{{Date: "d2", Equity: 90000}}, // -10% local return chains to 99k from 110k peak
		})
	if math.Abs(ddRes.OOSMaxDrawdown-0.10) > 1e-9 {
		t.Fatalf("chained maxDD=%v, want 0.10", ddRes.OOSMaxDrawdown)
	}
}

func TestCreateWalkForwardRejectsInvalidBaseAndWindow(t *testing.T) {
	_, db, userID, _, cleanup := setupExecutionUser(t)
	defer cleanup()
	ctx := context.Background()
	baseCfg := defaultBacktestConfig()
	baseCfg.Size.InitialCapital = 100000
	newRun := func(status, variantKind string) *model.BacktestRun {
		return &model.BacktestRun{
			StrategyID: 101, StrategyName: "滚动验证测试", RevisionID: 202,
			From: "2026-01-01", To: "2026-03-31", Status: status,
			Config: baseCfg, IR: model.StrategyIR{Version: 1, Logic: "and"},
			Summary: model.BacktestSummary{InitialCapital: 100000}, DataVersions: map[string]any{},
			VariantKind: variantKind, CreatedAt: nowISO(),
		}
	}
	err := withUserSchemaConn(ctx, db, userID, func(uctx context.Context) error {
		runs := repository.NewBacktestRepository(db)
		base := newRun("success", "")
		if err := runs.Create(uctx, base); err != nil {
			return err
		}
		svc := &BacktestService{db: db, runs: runs}
		valid := model.WalkForwardConfig{TrainDays: 10, TestDays: 5, StepDays: 5}
		if _, err := svc.CreateWalkForward(uctx, userID, 999999, valid); !errors.Is(err, ErrNotFound) {
			return fmt.Errorf("missing base err=%v, want ErrNotFound", err)
		}
		if _, err := svc.CreateWalkForward(uctx, userID, base.ID, model.WalkForwardConfig{
			TrainDays: 0, TestDays: 5,
		}); !errors.Is(err, ErrInvalidBacktest) {
			return fmt.Errorf("invalid days err=%v, want ErrInvalidBacktest", err)
		}
		if _, err := svc.CreateWalkForward(uctx, userID, base.ID, model.WalkForwardConfig{
			TrainDays: 200, TestDays: 100, StepDays: 100,
		}); !errors.Is(err, ErrInvalidBacktest) {
			return fmt.Errorf("short range err=%v, want ErrInvalidBacktest", err)
		}
		failed := newRun("failed", "")
		if err := runs.Create(uctx, failed); err != nil {
			return err
		}
		if _, err := svc.CreateWalkForward(uctx, userID, failed.ID, valid); !errors.Is(err, ErrInvalidBacktest) {
			return fmt.Errorf("failed base err=%v, want ErrInvalidBacktest", err)
		}
		wfBase := newRun("success", walkForwardVariantKind)
		if err := runs.Create(uctx, wfBase); err != nil {
			return err
		}
		if _, err := svc.CreateWalkForward(uctx, userID, wfBase.ID, valid); !errors.Is(err, ErrInvalidBacktest) {
			return fmt.Errorf("nested walk-forward base err=%v, want ErrInvalidBacktest", err)
		}
		active := newRun("pending", "")
		if err := runs.Create(uctx, active); err != nil {
			return err
		}
		if _, err := svc.CreateWalkForward(uctx, userID, base.ID, valid); !errors.Is(err, ErrBacktestActive) {
			return fmt.Errorf("active run err=%v, want ErrBacktestActive", err)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("CreateWalkForward validation: %v", err)
	}
}

func TestRunWalkForwardEndToEndPersistsAndCleansTemporaryRuns(t *testing.T) {
	_, db, userID, _, cleanup := setupExecutionUser(t)
	defer cleanup()
	ctx := context.Background()

	allDates := tradingDaysBetween("2027-03-01", "2027-04-30")
	if len(allDates) < 30 {
		t.Skipf("not enough test trading days: %d", len(allDates))
	}
	from, to := allDates[10], allDates[len(allDates)-10]
	prefix := fmt.Sprintf("WF%d", time.Now().UnixNano())
	now := nowISO()

	// Seed 100 active names and plain daily bars for every date around the
	// range. backtestMinDailyBars=100 is satisfied; low coverage only warns.
	if _, err := db.ExecContext(ctx,
		`INSERT INTO datasource.securities (code, name, board, list_date, is_st, schema_version, fetched_at)
		 SELECT $1 || lpad(g::text, 3, '0'), '滚动验证测试', 'main', '2020-01-01', FALSE, 1, $2
		 FROM generate_series(1, 100) g`, prefix, now); err != nil {
		t.Fatalf("insert securities: %v", err)
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = db.ExecContext(c, `DELETE FROM datasource.daily_bars WHERE code LIKE $1`, prefix+"%")
		_, _ = db.ExecContext(c, `DELETE FROM datasource.securities_memberships WHERE code LIKE $1`, prefix+"%")
		_, _ = db.ExecContext(c, `DELETE FROM datasource.securities WHERE code LIKE $1`, prefix+"%")
	})
	if _, err := db.ExecContext(ctx,
		`INSERT INTO datasource.securities_memberships
		 (code, valid_from, valid_to, name, board, list_date, is_st, schema_version, fetched_at)
		 SELECT $1 || lpad(g::text, 3, '0'), '2020-01-01', NULL, '滚动验证测试', 'main', '2020-01-01', FALSE, 1, $2
		 FROM generate_series(1, 100) g`, prefix, now); err != nil {
		t.Fatalf("insert memberships: %v", err)
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO datasource.daily_bars
		 (date, code, open, high, low, close, pre_close, pct_chg, volume, amount, turnover, schema_version, fetched_at)
		 SELECT d, $1 || lpad(g::text, 3, '0'), 10, 10, 10, 10, 10, 0, 1000, 10000, 1, 1, $2
		 FROM unnest($3::text[]) AS d CROSS JOIN generate_series(1, 100) g
		 ON CONFLICT (date, code) DO NOTHING`, prefix, now, allDates); err != nil {
		t.Fatalf("insert daily bars: %v", err)
	}

	dsRepo := repository.NewDatasourceRepository(db)
	dsSvc := NewDatasourceService("", dsRepo)
	// Prime the contract cache so loadInput can resolve dataset shapes without
	// an external datasource service during this test.
	dsSvc.contractCache = scheduleTestContract()
	dsSvc.contractCacheAt = time.Now()
	metrics := repository.NewMetricRepository(db)
	selection := NewSelectionService(dsSvc, dsRepo, metrics)
	runs := repository.NewBacktestRepository(db)
	strategies := repository.NewStrategyRepository(db)
	svc := NewBacktestService(db, runs, strategies, dsRepo, dsSvc, selection)

	ir := testBacktestIR()
	ir.Version = model.IRVersion
	cfg := defaultBacktestConfig()
	cfg.Benchmark = "none"
	cfg.Size.InitialCapital = 100000
	cfg.Data.RequireLimitPool = false
	cfg.Data.MinCoverageRatio = 0

	err := withUserSchemaConn(ctx, db, userID, func(uctx context.Context) error {
		st := &model.Strategy{
			Name: fmt.Sprintf("滚动验证策略_%d", time.Now().UnixNano()), CurrentDetail: "test",
			Params: model.DefaultStrategyParams(), IR: ir, IsActive: true,
			CreatedAt: now, UpdatedAt: now,
		}
		rev := &model.StrategyRevision{
			Detail: "test", Params: st.Params, IR: ir, ChangedAt: now,
		}
		if err := strategies.Create(uctx, st, rev); err != nil {
			return fmt.Errorf("create strategy: %w", err)
		}
		irHash := model.IRFingerprint(ir)
		for _, date := range allDates {
			if _, err := appdb.ConnFromContext(uctx).ExecContext(uctx,
				`INSERT INTO selection_funnels
				 (date, strategy_id, funnel, ir_version, created_at, strategy_revision_id, ir_hash)
				 VALUES ($1, $2, '[]', $3, $4, $5, $6)
				 ON CONFLICT (date, strategy_id) DO UPDATE SET
				   strategy_revision_id = EXCLUDED.strategy_revision_id,
				   ir_hash = EXCLUDED.ir_hash,
				   funnel = EXCLUDED.funnel,
				   ir_version = EXCLUDED.ir_version,
				   created_at = EXCLUDED.created_at`,
				date, st.ID, model.IRVersion, now, rev.ID, irHash); err != nil {
				return fmt.Errorf("seed funnel %s: %w", date, err)
			}
		}
		baseCfg := cfg
		base := &model.BacktestRun{
			StrategyID: st.ID, StrategyName: st.Name, RevisionID: rev.ID,
			From: from, To: to, Status: "success", Config: baseCfg, IR: ir,
			Summary: baselineSummary(100000), DataVersions: map[string]any{},
			CreatedAt: now, FinishedAt: now,
		}
		if err := runs.Create(uctx, base); err != nil {
			return fmt.Errorf("create base run: %w", err)
		}
		wfCfg := cfg
		wf := model.WalkForwardConfig{TrainDays: 4, TestDays: 2, StepDays: 2, Objective: "total_return"}
		wfCfg.WalkForward = &wf
		child := &model.BacktestRun{
			StrategyID: st.ID, StrategyName: st.Name, RevisionID: rev.ID,
			From: from, To: to, Status: "pending", Config: wfCfg, IR: ir,
			Summary: baselineSummary(100000), DataVersions: map[string]any{},
			CreatedAt: now, ParentRunID: base.ID, VariantKind: walkForwardVariantKind,
		}
		if err := runs.Create(uctx, child); err != nil {
			return fmt.Errorf("create walk-forward run: %w", err)
		}
		if err := svc.runWalkForward(uctx, st.ID, child.ID); err != nil {
			return fmt.Errorf("runWalkForward: %w", err)
		}
		got, err := runs.Get(uctx, child.ID)
		if err != nil {
			return err
		}
		if got == nil || got.Status != "success" || got.Summary.WalkForward == nil {
			return fmt.Errorf("walk-forward result = %+v", got)
		}
		plans, err := splitWalkForwardWindows(tradingDaysBetween(from, to), wf)
		if err != nil {
			return err
		}
		if len(got.Summary.WalkForward.Windows) != len(plans) {
			return fmt.Errorf("windows=%d, want %d", len(got.Summary.WalkForward.Windows), len(plans))
		}
		for i, w := range got.Summary.WalkForward.Windows {
			if !w.TestIsOutOfSample || w.BestCandidate == "" ||
				w.TrainFrom != plans[i].TrainFrom || w.TestTo != plans[i].TestTo {
				return fmt.Errorf("window[%d] = %+v, plan=%+v", i, w, plans[i])
			}
		}
		if !got.Summary.WalkForward.OutOfSample || !got.Summary.WalkForward.Unstable {
			return fmt.Errorf("flat OOS result flags=%+v", got.Summary.WalkForward)
		}
		var internal int
		if err := appdb.ConnFromContext(uctx).QueryRowContext(uctx,
			`SELECT COUNT(*) FROM backtest_runs WHERE variant_kind = $1`,
			walkForwardInternalVariantKind).Scan(&internal); err != nil {
			return err
		}
		if internal != 0 {
			return fmt.Errorf("temporary walk-forward runs left behind: %d", internal)
		}
		baseGot, err := runs.Get(uctx, base.ID)
		if err != nil {
			return err
		}
		if baseGot == nil || baseGot.Status != "success" || baseGot.Summary.TotalReturn != 0 ||
			baseGot.Config.WalkForward != nil {
			return fmt.Errorf("base run mutated: %+v", baseGot)
		}
		list, err := runs.List(uctx, 50)
		if err != nil {
			return err
		}
		for _, item := range list {
			if item.VariantKind == walkForwardInternalVariantKind {
				return fmt.Errorf("internal run leaked into list: %+v", item)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk-forward end-to-end: %v", err)
	}
}
