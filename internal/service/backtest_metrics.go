package service

import (
	"context"
	"fmt"
	"math"
	"sort"

	"github.com/whaeon/record/internal/model"
)

type benchmarkSpec struct {
	Key    string
	Name   string
	Symbol string
}

func benchmarkFor(key string) (benchmarkSpec, bool) {
	switch key {
	case "hs300":
		return benchmarkSpec{Key: key, Name: "沪深300", Symbol: "sh000300"}, true
	case "zz500":
		return benchmarkSpec{Key: key, Name: "中证500", Symbol: "sh000905"}, true
	case "zz1000":
		return benchmarkSpec{Key: key, Name: "中证1000", Symbol: "sh000852"}, true
	case "equal_weight":
		return benchmarkSpec{Key: key, Name: "等权市场"}, true
	default:
		return benchmarkSpec{}, false
	}
}

func loadBenchmarkReturns(ctx context.Context, s *BacktestService, spec benchmarkSpec, from, to string) (map[string]float64, error) {
	out := map[string]float64{}
	if spec.Key == "equal_weight" {
		pct, err := s.ds.EqualWeightDailyPct(ctx, from, to)
		if err != nil {
			return out, err
		}
		for date, v := range pct {
			out[date] = v / 100
		}
		return out, nil
	}
	if spec.Symbol == "" {
		return out, nil
	}
	bars, err := s.ds.IndexDailyBars(ctx, spec.Symbol, from, to, 1000)
	if err != nil {
		return out, err
	}
	for _, b := range bars {
		ret := b.PctChg / 100
		if math.Abs(b.PctChg) < 1e-12 && b.PreClose > 0 && b.Close > 0 {
			ret = b.Close/b.PreClose - 1
		}
		out[b.Date] = ret
	}
	return out, nil
}

func meanStd(xs []float64) (float64, float64) {
	n := len(xs)
	if n == 0 {
		return 0, 0
	}
	sum := 0.0
	for _, v := range xs {
		sum += v
	}
	mean := sum / float64(n)
	if n < 2 {
		return mean, 0
	}
	ss := 0.0
	for _, v := range xs {
		d := v - mean
		ss += d * d
	}
	return mean, math.Sqrt(ss / float64(n-1))
}

func meanPop(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	sum := 0.0
	for _, v := range xs {
		sum += v
	}
	return sum / float64(len(xs))
}

func periodReturns(rows []model.BacktestDaily, initial float64, periodOf func(string) string) []model.PeriodReturn {
	if len(rows) == 0 {
		return nil
	}
	type bucket struct {
		period string
		last   float64
	}
	order := make([]string, 0)
	lastByPeriod := map[string]float64{}
	for _, r := range rows {
		p := periodOf(r.Date)
		if p == "" {
			continue
		}
		if _, ok := lastByPeriod[p]; !ok {
			order = append(order, p)
		}
		lastByPeriod[p] = r.Equity
	}
	if len(order) == 0 {
		return nil
	}
	sort.Strings(order)
	out := make([]model.PeriodReturn, 0, len(order))
	start := initial
	for _, p := range order {
		end := lastByPeriod[p]
		ret := 0.0
		if start > 0 {
			ret = end/start - 1
		}
		out = append(out, model.PeriodReturn{Period: p, Return: ret})
		start = end
	}
	return out
}

func maxDrawdownDurationDays(rows []model.BacktestDaily, initial float64) int {
	peak := initial
	underwater := 0
	best := 0
	for _, r := range rows {
		if r.Equity >= peak {
			peak = r.Equity
			underwater = 0
			continue
		}
		underwater++
		if underwater > best {
			best = underwater
		}
	}
	return best
}

type benchmarkSeriesStats struct {
	Loaded       bool
	Missing      int
	Total        float64
	Annualized   float64
	PortReturns  []float64
	BenchReturns []float64
}

// applyBenchmarkSeries overlays a normalized benchmark curve on daily rows and
// returns cumulative benchmark stats plus aligned daily return series.
func applyBenchmarkSeries(rows []model.BacktestDaily, initial float64, returns map[string]float64) benchmarkSeriesStats {
	st := benchmarkSeriesStats{Loaded: len(returns) > 0}
	benchEquity := initial
	prevPort := initial
	prevBench := initial
	for i := range rows {
		r := &rows[i]
		ret, ok := returns[r.Date]
		if !ok {
			st.Missing++
			ret = 0
		}
		benchEquity *= 1 + ret
		r.BenchmarkEquity = benchEquity
		if initial > 0 {
			r.BenchmarkReturn = benchEquity/initial - 1
			r.ExcessReturn = (r.Equity/initial - 1) - r.BenchmarkReturn
		}
		pr := 0.0
		if prevPort > 0 {
			pr = r.Equity/prevPort - 1
		}
		prevPort = r.Equity
		br := 0.0
		if prevBench > 0 && r.BenchmarkEquity > 0 {
			br = r.BenchmarkEquity/prevBench - 1
		}
		prevBench = r.BenchmarkEquity
		st.PortReturns = append(st.PortReturns, pr)
		st.BenchReturns = append(st.BenchReturns, br)
	}
	if initial > 0 {
		st.Total = benchEquity/initial - 1
		if benchEquity > 0 && len(rows) > 0 {
			st.Annualized = math.Pow(benchEquity/initial, 250/float64(len(rows))) - 1
		}
	}
	return st
}

func returnRiskStats(portRet, benchRet []float64, benchmarkLoaded bool) (sharpe, sortino, beta, alpha float64) {
	if mean, std := meanStd(portRet); std > 0 {
		sharpe = mean / std * math.Sqrt(250)
	}
	if len(portRet) > 0 {
		downSum := 0.0
		for _, r := range portRet {
			if r < 0 {
				downSum += r * r
			}
		}
		downside := math.Sqrt(downSum / float64(len(portRet)))
		meanPort := meanPop(portRet)
		if downside > 0 {
			sortino = meanPort / downside * math.Sqrt(250)
		}
		if benchmarkLoaded && len(benchRet) == len(portRet) {
			meanBench := meanPop(benchRet)
			variance := 0.0
			cov := 0.0
			for i := range portRet {
				db := benchRet[i] - meanBench
				variance += db * db
				cov += (portRet[i] - meanPort) * db
			}
			variance /= float64(len(portRet))
			cov /= float64(len(portRet))
			if variance > 1e-18 {
				beta = cov / variance
				alpha = (meanPort - beta*meanBench) * 250
			} else {
				alpha = meanPort * 250
			}
		}
	}
	return sharpe, sortino, beta, alpha
}

// applyPerformanceMetrics computes benchmark curve, excess/Alpha/Beta,
// risk-adjusted ratios, turnover, cash utilization, period returns and
// trade-sample confidence metadata on the in-memory engine results before
// persistence.
func (s *BacktestService) applyPerformanceMetrics(
	ctx context.Context,
	run *model.BacktestRun,
	engine *backtestEngine,
	summary *model.BacktestSummary,
) []string {
	if engine == nil || summary == nil {
		return nil
	}
	warnings := make([]string, 0)
	initial := run.Config.Size.InitialCapital
	if initial <= 0 {
		initial = summary.InitialCapital
	}
	rows := engine.daily
	days := len(rows)
	benchmarkLoaded := false
	var portRet, benchRet []float64
	// Benchmark curve and metrics.
	if spec, ok := benchmarkFor(run.Config.Benchmark); ok && days > 0 {
		returns, err := loadBenchmarkReturns(ctx, s, spec, run.From, run.To)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("基准 %s 数据加载失败，未计算基准/超额：%v", spec.Name, err))
		} else {
			summary.BenchmarkName = spec.Name
			st := applyBenchmarkSeries(rows, initial, returns)
			benchmarkLoaded = st.Loaded
			portRet, benchRet = st.PortReturns, st.BenchReturns
			summary.BenchmarkReturn = st.Total
			summary.BenchmarkAnnualized = st.Annualized
			summary.ExcessReturn = summary.TotalReturn - st.Total
			summary.AnnualizedExcess = summary.AnnualizedReturn - st.Annualized
			if st.Missing > 0 {
				if len(returns) == 0 {
					warnings = append(warnings, fmt.Sprintf("基准 %s 缺少区间内日线数据，基准收益按 0 处理", spec.Name))
				} else {
					warnings = append(warnings, fmt.Sprintf("基准 %s 缺少 %d 个交易日的日线数据，缺失日按 0 收益处理", spec.Name, st.Missing))
				}
			}
		}
	}
	if len(portRet) == 0 && days > 0 {
		// Benchmark disabled: still build portfolio daily returns for ratios.
		prev := initial
		for i := range rows {
			ret := 0.0
			if prev > 0 {
				ret = rows[i].Equity/prev - 1
			}
			prev = rows[i].Equity
			portRet = append(portRet, ret)
		}
		benchRet = make([]float64, len(portRet))
	}
	summary.SharpeRatio, summary.SortinoRatio, summary.Beta, summary.Alpha =
		returnRiskStats(portRet, benchRet, benchmarkLoaded)
	if summary.MaxDrawdown > 0 {
		summary.CalmarRatio = summary.AnnualizedReturn / summary.MaxDrawdown
	}
	summary.MaxDrawdownDays = maxDrawdownDurationDays(rows, initial)
	summary.MonthlyReturns = periodReturns(rows, initial, func(date string) string {
		if len(date) >= 7 {
			return date[:7]
		}
		return ""
	})
	summary.YearlyReturns = periodReturns(rows, initial, func(date string) string {
		if len(date) >= 4 {
			return date[:4]
		}
		return ""
	})
	// Turnover: total traded notional (buy + sell) / average equity / years.
	traded := 0.0
	for _, o := range engine.orders {
		traded += o.Amount
	}
	sumEquity := 0.0
	cashUtil := 0.0
	for _, r := range rows {
		sumEquity += r.Equity
		if r.Equity > 0 {
			cashUtil += r.MarketValue / r.Equity * 100
		}
	}
	if days > 0 {
		avgEquity := sumEquity / float64(days)
		years := float64(days) / 250
		if avgEquity > 0 && years > 0 {
			summary.TurnoverRate = traded / avgEquity / years
		}
		summary.CashUtilizationPct = cashUtil / float64(days)
	}
	// Trade sample confidence (trade returns are percentages).
	n := len(engine.trades)
	summary.SampleSufficient = n >= 30
	if n < 30 {
		summary.SampleNote = fmt.Sprintf("样本不足：仅 %d 笔交易（建议至少 30 笔）", n)
	}
	if n >= 2 {
		returns := make([]float64, 0, n)
		for _, t := range engine.trades {
			returns = append(returns, t.Return)
		}
		mean, std := meanStd(returns)
		half := 1.96 * std / math.Sqrt(float64(n))
		summary.AvgReturnCi95Low = mean - half
		summary.AvgReturnCi95High = mean + half
	} else {
		summary.AvgReturnCi95Low = summary.AvgReturn
		summary.AvgReturnCi95High = summary.AvgReturn
	}
	return warnings
}
