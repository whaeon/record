package service

import (
	"fmt"
	"testing"
	"time"

	"github.com/whaeon/record/internal/model"
)

func TestParseWindowMinutes(t *testing.T) {
	cases := []struct {
		raw        string
		start, end int
	}{
		{"20:00-08:00", 20 * 60, 8 * 60},
		{"00:30-06:15", 30, 6*60 + 15},
		{"bad", 20 * 60, 8 * 60},
		{"24:00-08:00", 20 * 60, 8 * 60},
	}
	for _, c := range cases {
		start, end := parseWindowMinutes(c.raw)
		if start != c.start || end != c.end {
			t.Fatalf("%q: got %d-%d", c.raw, start, end)
		}
	}
}

func TestAutoWindowActive(t *testing.T) {
	s := &SchedulerService{autoStartMin: 20 * 60, autoEndMin: 8 * 60}
	cases := map[int]bool{
		19*60 + 59: false,
		20 * 60:    true,
		23 * 60:    true,
		0:          true,
		7*60 + 59:  true,
		8 * 60:     false,
		12 * 60:    false,
	}
	for minute, want := range cases {
		now := time.Date(2026, 12, 12, minute/60, minute%60, 0, 0, time.Local)
		if got := s.autoWindowActive(now); got != want {
			t.Fatalf("%02d:%02d: got %v want %v", minute/60, minute%60, got, want)
		}
	}
}

func TestMissingTradingDays(t *testing.T) {
	covered := map[string]bool{"2026-12-09": true, "2026-12-10": true}
	got := missingTradingDays("2026-12-08", "2026-12-11", covered)
	want := []string{"2026-12-08", "2026-12-11"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
}

func TestNthTradingDayBefore(t *testing.T) {
	// 2026-12-11 is a Friday; 20 trading days back is 2026-11-13.
	if got := nthTradingDayBefore("2026-12-11", 20); got != "2026-11-13" {
		t.Fatalf("got %s", got)
	}
	if got := nthTradingDayBefore("2026-12-11", 0); got != "2026-12-11" {
		t.Fatalf("got %s", got)
	}
}

func TestAutoAttemptAndUnits(t *testing.T) {
	jobs := []model.BackfillJob{
		{Dataset: "limit_pool", From: "2026-12-01", To: "2026-12-05", TotalUnits: 5, DoneUnits: 5, CreatedAt: "2026-12-12T20:00:00Z", Params: map[string]any{"_auto": true}},
		{Dataset: "limit_pool", From: "2026-12-01", To: "2026-12-05", TotalUnits: 5, DoneUnits: 3, CreatedAt: "2026-12-12T21:00:00Z", Params: map[string]any{"_auto": true}},
		{Dataset: "limit_pool", From: "2026-12-01", To: "2026-12-05", TotalUnits: 5, DoneUnits: 5, CreatedAt: "2026-12-11T21:00:00Z", Params: map[string]any{"_auto": true}},
		{Dataset: "limit_pool", From: "2026-12-01", To: "2026-12-05", TotalUnits: 9, DoneUnits: 9, CreatedAt: "2026-12-12T22:00:00Z", Params: map[string]any{}},
	}
	if got := autoAttemptCount(jobs, "limit_pool", "2026-12-01", "2026-12-05"); got != 3 {
		t.Fatalf("attempts: got %d", got)
	}
	if got := autoUnitsUsed(jobs, "2026-12-12"); got != 8 {
		t.Fatalf("units: got %d", got)
	}
	if !containsString([]string{"a", "b"}, "b") || containsString(nil, "a") {
		t.Fatal("containsString")
	}
}

func TestNextAutoRunSkipsCollectionWindow(t *testing.T) {
	s := &SchedulerService{autoStartMin: 20 * 60, autoEndMin: 8 * 60, atTime: "15:30", deadline: "23:00"}
	now := time.Date(2026, 12, 12, 19, 30, 0, 0, time.Local)
	next, ok := s.nextAutoRun(now)
	if !ok {
		t.Fatal("no next run")
	}
	if got := next.Format("2006-01-02 15:04"); got != "2026-12-12 23:00" {
		t.Fatalf("got %s", got)
	}
}

func TestEffectiveFloor(t *testing.T) {
	cases := []struct {
		name string
		spec DatasetContract
		ref  int
		want int
	}{
		{
			name: "daily_bars uses 90% of the universe",
			spec: DatasetContract{MinRows: 500, CoverageOf: "securities", CoverageRatio: 0.9},
			ref:  5583,
			want: 5024,
		},
		{
			name: "no reference data falls back to min_rows",
			spec: DatasetContract{MinRows: 500, CoverageOf: "securities", CoverageRatio: 0.9},
			ref:  0,
			want: 500,
		},
		{
			name: "small universe keeps min_rows",
			spec: DatasetContract{MinRows: 500, CoverageOf: "securities", CoverageRatio: 0.9},
			ref:  100,
			want: 500,
		},
		{
			name: "no coverage requirement",
			spec: DatasetContract{MinRows: 1},
			ref:  5583,
			want: 1,
		},
	}
	for _, c := range cases {
		if got := effectiveFloor(c.spec, c.ref); got != c.want {
			t.Fatalf("%s: got %d want %d", c.name, got, c.want)
		}
	}
}

func TestResolveAutoBackfillDatasetsFromContract(t *testing.T) {
	list := []DatasetContract{
		{Name: "securities", Backfillable: false, AutoBackfill: false},
		{Name: "daily_bars", Backfillable: true, AutoBackfill: true},
		{Name: "minute_bars", Backfillable: true, AutoBackfill: false},
		{Name: "limit_reason", Backfillable: true, AutoBackfill: true},
	}
	effective, excluded, unknown := resolveAutoBackfillDatasets(list, nil)
	if len(effective) != 2 || effective[0] != "daily_bars" || effective[1] != "limit_reason" {
		t.Fatalf("default effective = %v", effective)
	}
	if len(excluded) != 0 || len(unknown) != 0 {
		t.Fatalf("default excluded=%v unknown=%v", excluded, unknown)
	}

	effective, excluded, unknown = resolveAutoBackfillDatasets(list, []string{"limit_reason", "bogus"})
	if len(effective) != 1 || effective[0] != "limit_reason" {
		t.Fatalf("override effective = %v", effective)
	}
	if len(excluded) != 1 || excluded[0] != "daily_bars" {
		t.Fatalf("override excluded = %v", excluded)
	}
	if len(unknown) != 1 || unknown[0] != "bogus" {
		t.Fatalf("override unknown = %v", unknown)
	}
}

func TestBackfillUnitsFollowContractShape(t *testing.T) {
	s := &SchedulerService{}
	tradingSpec := DatasetContract{Name: "limit_pool", BackfillUnit: "trading_day"}
	for _, job := range []*model.BackfillJob{
		{Dataset: "limit_pool", From: "2026-12-11", To: "2026-12-14"},
	} {
		units, err := s.buildBackfillUnits(job, tradingSpec)
		if err != nil {
			t.Fatal(err)
		}
		// Friday 12-11 and Monday 12-14; weekend skipped.
		if len(units) != 2 || units[0].Key != "2026-12-11" || units[1].Key != "2026-12-14" {
			t.Fatalf("trading_day units = %+v", units)
		}
	}

	daySpec := DatasetContract{Name: "minute_bars", BackfillUnit: "day"}
	units, err := s.buildBackfillUnits(&model.BackfillJob{
		Dataset: "minute_bars", From: "2026-12-11", To: "2026-12-13",
	}, daySpec)
	if err != nil {
		t.Fatal(err)
	}
	if len(units) != 3 {
		t.Fatalf("day units = %d, want 3", len(units))
	}

	rangeSpec := DatasetContract{Name: "free_float", BackfillUnit: "range"}
	units, err = s.buildBackfillUnits(&model.BackfillJob{
		Dataset: "free_float", From: "2026-12-01", To: "2026-12-31",
	}, rangeSpec)
	if err != nil || len(units) != 1 || units[0].Key != "range" {
		t.Fatalf("range units = %+v err=%v", units, err)
	}

	batchSpec := DatasetContract{Name: "daily_bars", BackfillUnit: "code_batch"}
	codes := make([]any, 25)
	for i := range codes {
		codes[i] = fmt.Sprintf("%06d", i+1)
	}
	units, err = s.buildBackfillUnits(&model.BackfillJob{
		Dataset: "daily_bars", From: "2026-12-11", To: "2026-12-12",
		Params: map[string]any{"_codes": codes, "_batch_size": float64(10), "start": "2026-12-11", "end": "2026-12-12"},
	}, batchSpec)
	if err != nil || len(units) != 3 || units[0].Key != "0" || units[2].Key != "2" {
		t.Fatalf("code_batch units = %+v err=%v", units, err)
	}
}

func TestLedgerSourcesDerivedFromContractIncludeLimitReason(t *testing.T) {
	contract := []DatasetContract{
		{Name: "securities", Table: "securities", LedgerSource: false},
		{Name: "limit_pool", Table: "limit_pool", DateCol: "date", LedgerSource: true},
		{Name: "limit_reason", Table: "limit_reason", DateCol: "date", LedgerSource: true},
		{Name: "free_float", Table: "free_float", DateCol: "effective_date", LedgerSource: false},
	}
	sources := ledgerSourcesFromContract(contract)
	if len(sources) != 2 || sources[0].Dataset != "limit_pool" || sources[1].Dataset != "limit_reason" {
		t.Fatalf("ledger sources = %+v", sources)
	}
}
