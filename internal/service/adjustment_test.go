package service

import (
	"context"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/repository"
)

func TestBacktestAdjustConfig(t *testing.T) {
	cfg := defaultBacktestConfig()
	if cfg.Adjust != model.AdjustQfq {
		t.Fatalf("default adjust=%q, want qfq", cfg.Adjust)
	}
	got := normalizeBacktestConfig(model.BacktestConfig{Version: 2})
	if got.Adjust != model.AdjustQfq {
		t.Fatalf("normalized adjust=%q, want qfq", got.Adjust)
	}
	for _, mode := range []string{model.AdjustNone, model.AdjustQfq, model.AdjustHfq} {
		got.Adjust = mode
		if err := validateBacktestConfig(got); err != nil {
			t.Fatalf("adjust %q rejected: %v", mode, err)
		}
	}
	got.Adjust = "forward"
	if err := validateBacktestConfig(got); err == nil {
		t.Fatal("invalid adjust mode accepted")
	}
}

func TestPriceAdjustFactorsAndExDateContinuity(t *testing.T) {
	prev := 10.0
	actions := []repository.CorporateActionRow{
		// 10派1元 -> ratio = (10 - 1) / 10 = 0.9
		{Date: "2026-06-10", Code: "A", CashDividend: 1, PrevClose: &prev},
		// 10送5 -> previous close is 9, ratio = 9 / (9 * 1.5) = 2/3
		{Date: "2026-09-10", Code: "A", BonusShares: 0.5, PrevClose: adjustmentPtrF(9)},
		// Invalid/missing previous close or all-zero events must be skipped.
		{Date: "2026-07-01", Code: "A", CashDividend: 1},
		{Date: "2026-07-02", Code: "A", CashDividend: 12, PrevClose: &prev},
		{Date: "2026-07-03", Code: "A", PrevClose: &prev},
	}
	qfq := newPriceAdjust(model.AdjustQfq, "2026-12-31", actions)
	hfq := newPriceAdjust(model.AdjustHfq, "2026-12-31", actions)
	if qfq == nil || hfq == nil {
		t.Fatal("active adjustment returned nil")
	}
	near := func(got, want float64) bool { return math.Abs(got-want) < 1e-9 }
	if !near(qfq.factor("A", "2026-06-09"), 0.9*(2.0/3.0)) {
		t.Fatalf("qfq pre first ex=%v", qfq.factor("A", "2026-06-09"))
	}
	if !near(qfq.factor("A", "2026-06-10"), 2.0/3.0) || !near(qfq.factor("A", "2026-09-09"), 2.0/3.0) {
		t.Fatalf("qfq between ex dates=%v/%v", qfq.factor("A", "2026-06-10"), qfq.factor("A", "2026-09-09"))
	}
	if !near(qfq.factor("A", "2026-09-10"), 1) || !near(qfq.factor("A", "2026-10-01"), 1) {
		t.Fatalf("qfq on/after last ex=%v/%v", qfq.factor("A", "2026-09-10"), qfq.factor("A", "2026-10-01"))
	}
	if !near(hfq.factor("A", "2026-06-09"), 1) || !near(hfq.factor("A", "2026-06-10"), 1/0.9) {
		t.Fatalf("hfq before/on first ex=%v/%v", hfq.factor("A", "2026-06-09"), hfq.factor("A", "2026-06-10"))
	}
	if !near(hfq.factor("A", "2026-09-10"), 1/(0.9*2.0/3.0)) {
		t.Fatalf("hfq on second ex=%v", hfq.factor("A", "2026-09-10"))
	}
	if qfq.factor("OTHER", "2026-06-09") != 1 {
		t.Fatal("unknown code adjusted")
	}

	// Adjusted return across the ex-date equals the raw ex-right return.
	rawPrev, rawEx := 10.0, 9.2
	for _, adj := range []*priceAdjust{qfq, hfq} {
		adjPrev := rawPrev * adj.factor("A", "2026-06-09")
		adjEx := rawEx * adj.factor("A", "2026-06-10")
		want := rawEx/(rawPrev-1.0) - 1
		if !near(adjEx/adjPrev-1, want) {
			t.Fatalf("mode=%s adjusted return=%v, want %v (prev=%v ex=%v)", adj.mode, adjEx/adjPrev-1, want, adjPrev, adjEx)
		}
	}
	// Bar scaling multiplies all price fields by the same factor.
	bar := repository.BarRow{Code: "A", Open: 10, High: 10.5, Low: 9.8, Close: 10, PreClose: 10}
	qfq.adjustBarRow(&bar, "2026-06-09")
	if !near(bar.Open, 6) || !near(bar.High, 6.3) || !near(bar.Low, 5.88) || !near(bar.Close, 6) || !near(bar.PreClose, 6) {
		t.Fatalf("adjusted bar=%+v, want factor 0.6", bar)
	}
	if newPriceAdjust(model.AdjustNone, "2026-12-31", actions) != nil {
		t.Fatal("none mode should return nil adjuster")
	}
}

func adjustmentPtrF(v float64) *float64 { return &v }

func TestLoadInputAdjustedCorporateActionsAsOfUniverse(t *testing.T) {
	_, db, userID, _, cleanup := setupExecutionUser(t)
	defer cleanup()
	ctx := context.Background()
	all := tradingDaysBetween("2027-05-03", "2027-05-21")
	if len(all) < 5 {
		t.Skipf("not enough trading dates: %v", all)
	}
	d0, d1, d2, d3 := all[0], all[1], all[2], all[3]
	prefix := fmt.Sprintf("AJ%d", time.Now().UnixNano())
	div := prefix + "D"
	del := prefix + "L"
	sus := prefix + "S"
	other := prefix + "O"
	now := nowISO()

	cleanupDS := func() {
		c := context.Background()
		_, _ = db.ExecContext(c, `DELETE FROM datasource.corporate_actions WHERE code LIKE $1`, prefix+"%")
		_, _ = db.ExecContext(c, `DELETE FROM datasource.daily_bars WHERE code LIKE $1`, prefix+"%")
		_, _ = db.ExecContext(c, `DELETE FROM datasource.securities_memberships WHERE code LIKE $1`, prefix+"%")
	}
	t.Cleanup(cleanupDS)
	if _, err := db.ExecContext(ctx,
		`INSERT INTO datasource.securities_memberships
		 (code, valid_from, valid_to, name, board, list_date, is_st, schema_version, fetched_at)
		 VALUES
		 ($1, '2020-01-01', NULL, '复权测试', 'main', '2020-01-01', FALSE, 1, $5),
		 ($2, '2020-01-01', $4, '退市旧名', 'main', '2020-01-01', TRUE, 1, $5),
		 ($3, '2020-01-01', NULL, '停牌测试', 'main', '2020-01-01', FALSE, 1, $5),
		 ($6, '2020-01-01', NULL, '其他测试', 'main', '2020-01-01', FALSE, 1, $5)`,
		div, del, sus, d1, now, other); err != nil {
		t.Fatalf("insert memberships: %v", err)
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO datasource.daily_bars
		 (date, code, open, high, low, close, pre_close, pct_chg, volume, amount, turnover, schema_version, fetched_at)
		 VALUES
		 ($1,$2,10,10.5,9.8,10,10,0,1000,10000,1,1,$5),
		 ($3,$2,9,9.5,8.8,9.2,9,2.2222,1000,9200,1,1,$5),
		 ($4,$2,9.2,9.8,9.1,9.6,9.2,4.3478,1000,9600,1,1,$5),
		 ($1,$6,5,5.2,4.9,5.1,5,2,1000,5100,1,1,$5),
		 ($3,$6,5.1,5.3,5.0,5.2,5.1,1.96,1000,5200,1,1,$5),
		 ($8,$7,7,7.2,6.8,7.1,7,1.4,1000,7100,1,1,$5)`,
		d0, div, d1, d2, now, del, other, d3); err != nil {
		t.Fatalf("insert daily bars: %v", err)
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO datasource.corporate_actions
		 (date, code, report_period, cash_dividend, bonus_shares, transfer_shares, schema_version, fetched_at)
		 VALUES ($1, $2, '2026-12-31', 1.0, 0, 0, 1, $3)`,
		d1, div, now); err != nil {
		t.Fatalf("insert corporate action: %v", err)
	}

	dsRepo := repository.NewDatasourceRepository(db)
	dsSvc := NewDatasourceService("", dsRepo)
	dsSvc.contractCache = scheduleTestContract()
	dsSvc.contractCacheAt = time.Now()
	selection := NewSelectionService(dsSvc, dsRepo, repository.NewMetricRepository(db))

	actions, err := dsRepo.CorporateActionsUpTo(ctx, d3)
	if err != nil {
		t.Fatalf("load corporate actions: %v", err)
	}
	found := false
	for _, a := range actions {
		if a.Code == div && a.Date == d1 {
			if a.PrevClose == nil || math.Abs(*a.PrevClose-10) > 1e-9 ||
				math.Abs(a.CashDividend-1) > 1e-9 {
				t.Fatalf("corporate action row=%+v", a)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("seeded corporate action not returned with previous close")
	}
	near := func(got, want float64) bool { return math.Abs(got-want) < 1e-6 }
	err = withUserSchemaConn(ctx, db, userID, func(uctx context.Context) error {
		// Raw (none) baseline.
		none, err := selection.loadInputAdjusted(uctx, d2, []int{2}, []int{2}, nil, nil)
		if err != nil {
			return fmt.Errorf("raw loadInput d2: %w", err)
		}
		bar := none.Bars[div]
		if !near(bar.Close, 9.6) || !near(bar.WindowRange[2], (9.8-8.8)/8.8*100) ||
			!near(bar.WindowAmplitude[2], (9.8-8.8)/10*100) ||
			!near(bar.MAWindows[2].BaseSum, 9.2) ||
			!near(bar.MAWindows[2].PrevMA, (10+9.2)/2) || !bar.MAWindows[2].HasPrev {
			return fmt.Errorf("raw d2 bar mismatch: %+v", bar)
		}

		for _, mode := range []string{model.AdjustQfq, model.AdjustHfq} {
			adj := newPriceAdjust(mode, d3, actions)
			// Ex-date d0 before dividend is adjusted by qfq, ex-date d1 by hfq.
			inD0, err := selection.loadInputAdjusted(uctx, d0, nil, nil, nil, adj)
			if err != nil {
				return fmt.Errorf("%s d0: %w", mode, err)
			}
			gotD0 := inD0.Bars[div]
			wantD0Close := 10.0
			if mode == model.AdjustQfq {
				wantD0Close = 9.0
			}
			if !near(gotD0.Close, wantD0Close) || !near(gotD0.High, 10.5*wantD0Close/10) ||
				!near(gotD0.PreClose, 10*wantD0Close/10) {
				return fmt.Errorf("%s d0 adjusted bar=%+v, want close %v", mode, gotD0, wantD0Close)
			}
			// As-of universe: delisted sample active on d0 with historical ST/name.
			d0Del, ok := inD0.Bars[del]
			if !ok || !d0Del.IsST || d0Del.Name != "退市旧名" {
				return fmt.Errorf("%s d0 delisted as-of sample=%+v ok=%v", mode, d0Del, ok)
			}
			if _, ok := inD0.Bars[sus]; ok {
				return fmt.Errorf("%s synthesized missing/suspended bar", mode)
			}

			inD1, err := selection.loadInputAdjusted(uctx, d1, nil, nil, nil, adj)
			if err != nil {
				return fmt.Errorf("%s d1: %w", mode, err)
			}
			if _, ok := inD1.Bars[del]; ok {
				return fmt.Errorf("%s leaked delisted sample after membership ended", mode)
			}
			if _, ok := inD1.Bars[div]; !ok {
				return fmt.Errorf("%s missing active DIV bar", mode)
			}
			if mode == model.AdjustHfq {
				if !near(inD1.Bars[div].Close, 9.2/0.9) || !near(inD1.Bars[div].PreClose, 10) {
					return fmt.Errorf("hfq d1 bar=%+v", inD1.Bars[div])
				}
			} else if !near(inD1.Bars[div].Close, 9.2) || !near(inD1.Bars[div].PreClose, 9) {
				return fmt.Errorf("qfq d1 bar=%+v", inD1.Bars[div])
			}

			inD2, err := selection.loadInputAdjusted(uctx, d2, []int{2}, []int{2}, nil, adj)
			if err != nil {
				return fmt.Errorf("%s d2: %w", mode, err)
			}
			b := inD2.Bars[div]
			wantHi, wantLo, wantPre, wantBase, wantPrevMA := 9.8, 8.8, 9.0, 9.2, (9.0+9.2)/2
			if mode == model.AdjustHfq {
				f := 1 / 0.9
				wantHi, wantLo, wantPre = 9.8*f, 8.8*f, 10.0
				wantBase, wantPrevMA = 9.2*f, (10.0+9.2*f)/2
			}
			if !near(b.WindowRange[2], (wantHi-wantLo)/wantLo*100) ||
				!near(b.WindowAmplitude[2], (wantHi-wantLo)/wantPre*100) ||
				!near(b.MAWindows[2].BaseSum, wantBase) ||
				!near(b.MAWindows[2].PrevMA, wantPrevMA) || !b.MAWindows[2].HasPrev {
				return fmt.Errorf("%s d2 window/MA mismatch: range=%v amp=%v ma=%+v want hi=%v lo=%v pre=%v base=%v prev=%v",
					mode, b.WindowRange, b.WindowAmplitude, b.MAWindows, wantHi, wantLo, wantPre, wantBase, wantPrevMA)
			}
			// d3 has no bar for div: absence must remain absence, not a zero bar.
			inD3, err := selection.loadInputAdjusted(uctx, d3, nil, nil, nil, adj)
			if err != nil {
				return fmt.Errorf("%s d3: %w", mode, err)
			}
			if _, ok := inD3.Bars[div]; ok {
				return fmt.Errorf("%s fabricated d3 bar for missing day", mode)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("adjusted loadInput: %v", err)
	}
}

func TestClassifyDailyCoverageAsOfUsesDailyUniverse(t *testing.T) {
	dates := []string{"2027-01-04", "2027-01-05"}
	counts := map[string]int{"2027-01-04": 180, "2027-01-05": 350}
	refs := map[string]int{"2027-01-04": 200, "2027-01-05": 400}
	data := model.BacktestData{CompletenessRatio: 0.9, MinCoverageRatio: 0}
	cov := classifyDailyCoverageAsOf(dates, counts, func(d string) int { return refs[d] }, 9999, data)
	// Thresholds are 180 and 360 by as-of universe; day 2 is short by 10.
	if cov.lowCoverageDays != 1 {
		t.Fatalf("lowCoverageDays=%d, want 1", cov.lowCoverageDays)
	}
	if len(cov.daySkip) != 0 {
		t.Fatalf("min_coverage_ratio=0 must warn only, skip=%v", cov.daySkip)
	}
	counts["2027-01-05"] = 360
	cov = classifyDailyCoverageAsOf(dates, counts, func(d string) int { return refs[d] }, 9999, data)
	if cov.lowCoverageDays != 0 {
		t.Fatalf("as-of thresholds should both pass, lowCoverageDays=%d warnings=%v", cov.lowCoverageDays, cov.warnings)
	}
	data.MinCoverageRatio = 0.85
	refs["2027-01-05"] = 500 // threshold 425; 360 < 425 -> skip low_coverage
	cov = classifyDailyCoverageAsOf(dates, counts, func(d string) int { return refs[d] }, 9999, data)
	if cov.daySkip["2027-01-05"] != "low_coverage" || cov.daySkip["2027-01-04"] != "" {
		t.Fatalf("daySkip=%v, want only day2 low_coverage", cov.daySkip)
	}
}
