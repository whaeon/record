package service

import (
	"context"
	"math"
	"testing"

	"github.com/whaeon/record/internal/model"
)

func TestBacktestBenchmarkConfig(t *testing.T) {
	cfg := defaultBacktestConfig()
	if cfg.Benchmark != "hs300" {
		t.Fatalf("default benchmark=%q, want hs300", cfg.Benchmark)
	}
	got := normalizeBacktestConfig(model.BacktestConfig{Version: 2})
	if got.Benchmark != "hs300" {
		t.Fatalf("normalized empty benchmark=%q, want hs300", got.Benchmark)
	}
	got.Benchmark = "sp500"
	if err := validateBacktestConfig(got); err == nil {
		t.Fatal("invalid benchmark accepted")
	}
	for _, b := range []string{"none", "hs300", "zz500", "zz1000", "equal_weight"} {
		got.Benchmark = b
		if err := validateBacktestConfig(got); err != nil {
			t.Fatalf("valid benchmark %q rejected: %v", b, err)
		}
	}
}

func TestApplyPerformanceMetricsWithoutBenchmark(t *testing.T) {
	svc := &BacktestService{}
	run := &model.BacktestRun{
		From: "2026-01-02", To: "2026-02-02",
		Config: model.BacktestConfig{
			Benchmark: "none",
			Size:      model.BacktestSize{InitialCapital: 100_000},
		},
	}
	summary := &model.BacktestSummary{
		InitialCapital: 100_000, TotalReturn: 0.064, AnnualizedReturn: 0.2,
		MaxDrawdown: 0.1, TradeCount: 30,
	}
	rows := []model.BacktestDaily{
		{Date: "2026-01-02", Equity: 100000, MarketValue: 50000},
		{Date: "2026-01-05", Equity: 110000, MarketValue: 60000},
		{Date: "2026-01-06", Equity: 105000, MarketValue: 55000},
		{Date: "2026-01-07", Equity: 100000, MarketValue: 50000},
		{Date: "2026-01-08", Equity: 112000, MarketValue: 62000},
		{Date: "2026-02-02", Equity: 106400, MarketValue: 56400},
	}
	trades := make([]btTrade, 0, 30)
	for i := 0; i < 30; i++ {
		if i%2 == 0 {
			trades = append(trades, btTrade{Return: 2.0, Pnl: 200})
		} else {
			trades = append(trades, btTrade{Return: -1.0, Pnl: -100})
		}
	}
	eng := &backtestEngine{
		daily: rows,
		orders: []model.BacktestOrder{
			{Amount: 50000}, {Amount: 60000},
		},
		trades: trades,
	}
	warns := svc.applyPerformanceMetrics(context.Background(), run, eng, summary)
	if len(warns) != 0 {
		t.Fatalf("warnings=%v, want none", warns)
	}
	if summary.BenchmarkName != "" || summary.BenchmarkReturn != 0 {
		t.Fatalf("benchmark none should not set benchmark fields: %+v", summary)
	}
	if summary.SharpeRatio == 0 || summary.SortinoRatio == 0 {
		t.Fatalf("risk ratios not computed: sharpe=%v sortino=%v", summary.SharpeRatio, summary.SortinoRatio)
	}
	if math.Abs(summary.CalmarRatio-2.0) > 1e-9 {
		t.Fatalf("calmar=%v, want 2", summary.CalmarRatio)
	}
	if summary.MaxDrawdownDays != 2 {
		t.Fatalf("max drawdown days=%d, want 2", summary.MaxDrawdownDays)
	}
	if len(summary.MonthlyReturns) != 2 ||
		math.Abs(summary.MonthlyReturns[0].Return-0.12) > 1e-9 ||
		math.Abs(summary.MonthlyReturns[1].Return-(-0.05)) > 1e-9 {
		t.Fatalf("monthly returns=%+v, want Jan 12%% Feb -5%%", summary.MonthlyReturns)
	}
	if len(summary.YearlyReturns) != 1 || math.Abs(summary.YearlyReturns[0].Return-0.064) > 1e-9 {
		t.Fatalf("yearly returns=%+v, want 6.4%%", summary.YearlyReturns)
	}
	if summary.TurnoverRate <= 0 || summary.CashUtilizationPct < 50 || summary.CashUtilizationPct > 55 {
		t.Fatalf("turnover=%v cash utilization=%v", summary.TurnoverRate, summary.CashUtilizationPct)
	}
	if !summary.SampleSufficient || summary.SampleNote != "" {
		t.Fatalf("sample should be sufficient: sufficient=%v note=%q", summary.SampleSufficient, summary.SampleNote)
	}
	if !(summary.AvgReturnCi95Low < summary.AvgReturnCi95High) {
		t.Fatalf("CI not computed: %v~%v", summary.AvgReturnCi95Low, summary.AvgReturnCi95High)
	}
	// Small sample note.
	eng.trades = trades[:3]
	summary2 := &model.BacktestSummary{InitialCapital: 100000, AvgReturn: 1}
	svc.applyPerformanceMetrics(context.Background(), run, eng, summary2)
	if summary2.SampleSufficient || summary2.SampleNote == "" {
		t.Fatalf("small sample should be flagged: %+v", summary2)
	}
}

func TestApplyBenchmarkSeriesAndAlphaBeta(t *testing.T) {
	rows := []model.BacktestDaily{
		{Date: "2026-01-02", Equity: 100000},
		{Date: "2026-01-05", Equity: 102000},   // portfolio +2% vs bench +1%
		{Date: "2026-01-06", Equity: 97920},    // portfolio -4% vs bench -2%
		{Date: "2026-01-07", Equity: 103795.2}, // portfolio +6% vs bench +3%
	}
	returns := map[string]float64{
		"2026-01-02": 0.01,
		"2026-01-05": -0.02,
		"2026-01-06": 0.03,
	}
	st := applyBenchmarkSeries(rows, 100000, returns)
	if !st.Loaded || st.Missing != 1 {
		t.Fatalf("benchmark stats loaded=%v missing=%d", st.Loaded, st.Missing)
	}
	wantBench := 100000 * 1.01 * 0.98 * 1.03
	if math.Abs(rows[3].BenchmarkEquity-wantBench) > 1e-6 {
		t.Fatalf("benchmark equity=%v, want %v", rows[3].BenchmarkEquity, wantBench)
	}
	if math.Abs(st.Total-(wantBench/100000-1)) > 1e-9 {
		t.Fatalf("benchmark total=%v", st.Total)
	}
	wantExcess := (103795.2/100000 - 1) - st.Total
	if math.Abs(rows[3].ExcessReturn-wantExcess) > 1e-9 {
		t.Fatalf("excess=%v, want %v", rows[3].ExcessReturn, wantExcess)
	}
	if len(st.PortReturns) != 4 || len(st.BenchReturns) != 4 {
		t.Fatalf("daily returns length=%d/%d", len(st.PortReturns), len(st.BenchReturns))
	}
	// Exact 2x daily returns => Beta 2, Alpha 0.
	rows2 := []model.BacktestDaily{
		{Date: "d1", Equity: 102000},
		{Date: "d2", Equity: 97920},
		{Date: "d3", Equity: 103795.2},
	}
	retMap := map[string]float64{"d1": 0.01, "d2": -0.02, "d3": 0.03}
	st2 := applyBenchmarkSeries(rows2, 100000, retMap)
	sharpe, sortino, beta, alpha := returnRiskStats(st2.PortReturns, st2.BenchReturns, st2.Loaded)
	if math.Abs(beta-2) > 1e-9 || math.Abs(alpha) > 1e-9 {
		t.Fatalf("beta=%v alpha=%v, want 2/0", beta, alpha)
	}
	if sharpe == 0 || sortino == 0 {
		t.Fatalf("ratios not computed: sharpe=%v sortino=%v", sharpe, sortino)
	}
}
