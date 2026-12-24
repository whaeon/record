package service

import (
	"strings"
	"testing"

	"github.com/whaeon/record/internal/model"
)

func TestBacktestDataConfigDefaults(t *testing.T) {
	cfg := defaultBacktestConfig()
	if cfg.Data.MinuteFallback != model.MinuteFallbackForbid {
		t.Fatalf("default minute_fallback=%q, want forbid", cfg.Data.MinuteFallback)
	}
	if cfg.Data.MinCoverageRatio != 0 {
		t.Fatalf("default min_coverage_ratio=%v, want 0", cfg.Data.MinCoverageRatio)
	}
	got := normalizeBacktestConfig(model.BacktestConfig{Version: 2})
	if got.Data.MinuteFallback != model.MinuteFallbackForbid {
		t.Fatalf("normalized minute_fallback=%q, want forbid", got.Data.MinuteFallback)
	}
	cfg.Data.MinuteFallback = "fallback"
	if err := validateBacktestConfig(cfg); err == nil {
		t.Fatal("invalid minute_fallback accepted")
	}
	cfg.Data.MinuteFallback = model.MinuteFallbackAllow
	cfg.Data.MinCoverageRatio = 1.2
	if err := validateBacktestConfig(cfg); err == nil {
		t.Fatal("min_coverage_ratio > 1 accepted")
	}
	cfg.Data.MinCoverageRatio = -0.1
	if err := validateBacktestConfig(cfg); err == nil {
		t.Fatal("negative min_coverage_ratio accepted")
	}
	cfg.Data.MinCoverageRatio = 0.8
	cfg.Data.CompletenessRatio = 1.1
	if err := validateBacktestConfig(cfg); err == nil {
		t.Fatal("completeness_ratio > 1 accepted")
	}
}

func TestClassifyDailyCoverageSkipAndWarn(t *testing.T) {
	dates := []string{"2026-12-01", "2026-12-02", "2026-12-03", "2026-12-04"}
	counts := map[string]int{
		"2026-12-01": 950,
		"2026-12-02": 850, // below 90% warning, above 80% hard floor
		"2026-12-03": 500, // below hard floor -> skipped
		"2026-12-04": 50,  // below minimum daily bars -> skipped
	}
	data := model.BacktestData{CompletenessRatio: 0.9, MinCoverageRatio: 0.8, MinuteFallback: model.MinuteFallbackForbid}
	cov := classifyDailyCoverage(dates, counts, 1000, data)
	if cov.lowCoverageDays != 3 {
		t.Fatalf("lowCoverageDays=%d, want 3", cov.lowCoverageDays)
	}
	if cov.daySkip["2026-12-01"] != "" || cov.daySkip["2026-12-02"] != "" {
		t.Fatalf("above-floor days must not be skipped: %v", cov.daySkip)
	}
	if cov.daySkip["2026-12-03"] != "low_coverage" || cov.daySkip["2026-12-04"] != "daily_bars_insufficient" {
		t.Fatalf("daySkip=%v, want low_coverage + daily_bars_insufficient", cov.daySkip)
	}
	if cov.dataSkippedReasons["low_coverage"] != 1 || cov.dataSkippedReasons["daily_bars_insufficient"] != 1 {
		t.Fatalf("skip reasons=%v", cov.dataSkippedReasons)
	}
	if len(cov.warnings) < 2 {
		t.Fatalf("expected warning + skip warning, got %v", cov.warnings)
	}
	joined := strings.Join(cov.warnings, " | ")
	if !strings.Contains(joined, "最低覆盖") || !strings.Contains(joined, "跳过") {
		t.Fatalf("warnings missing threshold/skip wording: %s", joined)
	}
}

func TestClassifyDailyCoverageWarnOnlyWhenNoHardFloor(t *testing.T) {
	dates := []string{"2026-12-01", "2026-12-02"}
	counts := map[string]int{"2026-12-01": 850, "2026-12-02": 200}
	data := model.BacktestData{CompletenessRatio: 0.9, MinCoverageRatio: 0, MinuteFallback: model.MinuteFallbackForbid}
	cov := classifyDailyCoverage(dates, counts, 1000, data)
	if len(cov.daySkip) != 0 {
		t.Fatalf("min_coverage_ratio=0 should warn only, got skip=%v", cov.daySkip)
	}
	if cov.lowCoverageDays != 2 {
		t.Fatalf("lowCoverageDays=%d, want 2", cov.lowCoverageDays)
	}
	if len(cov.warnings) != 1 || !strings.Contains(cov.warnings[0], "不跳过") {
		t.Fatalf("warnings=%v, want warn-only wording", cov.warnings)
	}
	// The existing minimum-row gate still marks truly missing days.
	counts["2026-12-02"] = 50
	cov = classifyDailyCoverage(dates, counts, 1000, data)
	if cov.daySkip["2026-12-02"] != "daily_bars_insufficient" {
		t.Fatalf("below min daily bars daySkip=%v", cov.daySkip)
	}
}

func TestMinuteFallbackForbidSkipsEntryAndAllowFallsBack(t *testing.T) {
	newCfg := func(fallback string) model.BacktestConfig {
		cfg := defaultBacktestConfig()
		cfg.Execution.Level = "auto"
		cfg.Data.MinuteFallback = fallback
		cfg.Size.InitialCapital = 100_000
		cfg.Rules = []model.TradeActionRule{{
			ID: "entry", Action: "open",
			Trigger: model.TradeRule{Logic: "and", Conditions: []model.TradeCondition{
				{Field: "at_limit_up", Op: "eq", Value: true},
			}},
		}}
		return cfg
	}
	plan := &backtestPlan{dates: []string{"2026-12-01"}, eligible: map[string]bool{"2026-12-01": true}}
	input := &SelectionInput{Bars: map[string]model.SelectionBar{
		"000001": testBar("000001", 10.4, 11, 10.3, 11, 10),
	}}
	noMinutes := func(string) ([]model.MinuteBar, bool) { return nil, false }

	forbid := newBacktestEngine(1, testBacktestIR(), newCfg(model.MinuteFallbackForbid), plan)
	if !forbid.RequireMinutes {
		t.Fatal("auto+forbid must require minutes")
	}
	forbid.MinuteLoader = noMinutes
	forbid.processDay("2026-12-01", 0, input, true, map[string]bool{"000001": true})
	if forbid.buys != 0 || len(forbid.orders) != 0 {
		t.Fatalf("forbid missing minutes: buys=%d orders=%d, want 0/0", forbid.buys, len(forbid.orders))
	}
	if forbid.skipped["minute_missing"] == 0 {
		t.Fatalf("forbid missing minutes should record minute_missing: %v", forbid.skipped)
	}
	if !forbid.minuteMissingSkippedDays["2026-12-01"] || len(forbid.minuteMissingFallbackDays) != 0 {
		t.Fatalf("forbid day maps skipped=%v fallback=%v", forbid.minuteMissingSkippedDays, forbid.minuteMissingFallbackDays)
	}

	allow := newBacktestEngine(1, testBacktestIR(), newCfg(model.MinuteFallbackAllow), plan)
	if allow.RequireMinutes {
		t.Fatal("auto+allow must permit daily fallback")
	}
	allow.MinuteLoader = noMinutes
	allow.processDay("2026-12-01", 0, input, true, map[string]bool{"000001": true})
	if allow.buys != 1 || len(allow.orders) != 1 {
		t.Fatalf("allow fallback: buys=%d orders=%d, want 1/1", allow.buys, len(allow.orders))
	}
	if !allow.minuteMissingFallbackDays["2026-12-01"] || len(allow.minuteMissingSkippedDays) != 0 {
		t.Fatalf("allow day maps skipped=%v fallback=%v", allow.minuteMissingSkippedDays, allow.minuteMissingFallbackDays)
	}

	// minute_replay stays strict even when allow is supplied: a daily fallback
	// would reintroduce look-ahead.
	replayCfg := newCfg(model.MinuteFallbackAllow)
	replayCfg.Execution.SignalMode = model.SignalModeMinuteReplay
	replayCfg.Execution.Level = "minute"
	replay := newBacktestEngine(1, testBacktestIR(), replayCfg, plan)
	if !replay.RequireMinutes {
		t.Fatal("minute_replay must always require minutes")
	}
}

func TestApplyDataSummaryFieldsAndReasons(t *testing.T) {
	plan := &backtestPlan{
		daySkip:            map[string]string{"2026-12-03": "low_coverage"},
		dataSkippedReasons: map[string]int{"low_coverage": 1},
		lowCoverageDays:    2,
	}
	engine := &backtestEngine{
		minuteMissingSkippedDays:  map[string]bool{"2026-12-02": true},
		minuteMissingFallbackDays: map[string]bool{"2026-12-01": true},
	}
	summary := model.BacktestSummary{}
	applyDataSummary(&summary, plan, 9, 2, map[string]int{"no_daily_data": 1}, engine)
	if summary.ParticipatingDays != 9 || summary.SkippedDays != 2 || summary.LowCoverageDays != 2 {
		t.Fatalf("day summary=%+v", summary)
	}
	if summary.MinuteMissingSkippedDays != 1 || summary.MinuteMissingFallbackDays != 1 {
		t.Fatalf("minute summary=%+v", summary)
	}
	if summary.DataSkippedReasons["low_coverage"] != 1 || summary.DataSkippedReasons["no_daily_data"] != 1 {
		t.Fatalf("skip reasons=%v", summary.DataSkippedReasons)
	}
}
