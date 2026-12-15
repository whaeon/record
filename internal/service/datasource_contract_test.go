package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/whaeon/record/internal/model"
)

func contractFixture() []DatasetContract {
	return []DatasetContract{
		{Name: "securities", DefaultScheduled: true, MinRows: 500, Snapshot: true, Table: "securities", RowScope: "snapshot_active", CoverageUnit: "rows", BackfillUnit: "day", HasFetchedAt: true},
		{Name: "daily_bars", DefaultScheduled: true, MinRows: 500, CoverageOf: "securities", CoverageRatio: 0.9, SupportsRange: true, Backfillable: true, Table: "daily_bars", DateCol: "date", HasFetchedAt: true, RowScope: "date", CoverageUnit: "rows", CloseCheck: true, BackfillUnit: "code_batch", LedgerSource: true, AutoBackfill: true},
		{Name: "minute_bars", MinRows: 500, CoverageOf: "securities", CoverageRatio: 0.9, SupportsRange: true, Backfillable: true, Table: "minute_bars", DateCol: "date", HasFetchedAt: false, RowScope: "date", CoverageUnit: "codes", BackfillUnit: "day", LedgerSource: true},
		{Name: "limit_pool", DefaultScheduled: true, MinRows: 1, Backfillable: true, Table: "limit_pool", DateCol: "date", HasFetchedAt: true, RowScope: "date", CoverageUnit: "rows", CloseCheck: true, NoDataOnOutOfRange: true, BackfillUnit: "trading_day", LedgerSource: true, MinSchemaVersion: 3, AutoBackfill: true},
		{Name: "limit_reason", DefaultScheduled: true, EmptyOK: true, Backfillable: true, Table: "limit_reason", DateCol: "date", HasFetchedAt: true, RowScope: "date", CoverageUnit: "rows", CloseCheck: true, BackfillUnit: "trading_day", LedgerSource: true, AutoBackfill: true},
		{Name: "free_float", DefaultScheduled: true, MinRows: 500, Backfillable: true, Table: "free_float", DateCol: "effective_date", HasFetchedAt: true, RowScope: "as_of", CoverageUnit: "rows", BackfillUnit: "range", AutoBackfill: true},
		{Name: "suspension", DefaultScheduled: true, EmptyOK: true, Backfillable: true, Table: "suspension", DateCol: "date", HasFetchedAt: true, RowScope: "date", CoverageUnit: "rows", NoDataOnOutOfRange: true, AcceptEmptyRows: true, BackfillUnit: "trading_day", LedgerSource: true, AutoBackfill: true},
	}
}

func TestContractDecodeAndMetadataProxyAllFields(t *testing.T) {
	fixture := contractFixture()
	payload, err := json.Marshal(map[string]any{"datasets": fixture})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/contract":
			_, _ = w.Write(payload)
		case "/metadata":
			_, _ = w.Write([]byte(`{"datasets":{"daily_bars":{"label":"每日行情","purpose":"用于看开高低收"}},"fields":{"date":"数据日期"},"sources":{"akshare":"akshare"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc := NewDatasourceService(srv.URL, nil)
	got, err := svc.Contract(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(fixture) {
		t.Fatalf("contract count = %d, want %d", len(got), len(fixture))
	}
	for i := range fixture {
		if got[i] != fixture[i] {
			t.Fatalf("contract[%d] = %+v, want %+v", i, got[i], fixture[i])
		}
	}
	raw, err := svc.Metadata(context.Background())
	if err != nil || len(raw) == 0 {
		t.Fatalf("metadata proxy err=%v raw=%s", err, raw)
	}
	// CachedContract and DatasetPolicy use the same parsed payload.
	spec, err := svc.DatasetPolicy(context.Background(), "limit_pool")
	if err != nil || spec.MinSchemaVersion != 3 || !spec.NoDataOnOutOfRange {
		t.Fatalf("limit_pool policy = %+v err=%v", spec, err)
	}
}

func TestAllSevenDatasetsDriveGenericLogic(t *testing.T) {
	fixture := contractFixture()
	scheduled, _, _ := resolveScheduleDatasets(fixture, nil)
	auto, _, _ := resolveAutoBackfillDatasets(fixture, nil)
	sources := ledgerSourcesFromContract(fixture)
	wantScheduled := 0
	for _, c := range fixture {
		if c.DefaultScheduled {
			wantScheduled++
		}
	}
	if len(scheduled) != wantScheduled {
		t.Fatalf("scheduled = %v, want %d entries", scheduled, wantScheduled)
	}
	if len(auto) != 5 { // daily_bars, limit_pool, limit_reason, free_float, suspension
		t.Fatalf("auto default = %v", auto)
	}
	if len(sources) != 5 {
		t.Fatalf("ledger sources = %+v", sources)
	}
	foundLimitReason := false
	for _, src := range sources {
		if src.Dataset == "limit_reason" {
			foundLimitReason = true
		}
	}
	if !foundLimitReason {
		t.Fatal("ledger sources missing limit_reason")
	}

	s := &SchedulerService{}
	for _, spec := range fixture {
		if !spec.Backfillable {
			continue
		}
		job := &model.BackfillJob{
			Dataset: spec.Name, From: "2026-12-11", To: "2026-12-14",
			Params: map[string]any{
				"_codes": []any{"000001", "000002"}, "start": "2026-12-11", "end": "2026-12-14",
				"_batch_size": float64(10),
			},
		}
		units, err := s.buildBackfillUnits(job, spec)
		if err != nil || len(units) == 0 {
			t.Fatalf("%s units = %+v err=%v", spec.Name, units, err)
		}
	}
}

func TestSyntheticDatasetFlowsWithoutNameChanges(t *testing.T) {
	synthetic := DatasetContract{
		Name: "new_dataset", DefaultScheduled: true, Backfillable: true, AutoBackfill: true,
		Table: "new_dataset", DateCol: "date", RowScope: "date", LedgerSource: true,
		BackfillUnit: "trading_day", HasFetchedAt: true,
	}
	list := []DatasetContract{synthetic}
	scheduled, _, _ := resolveScheduleDatasets(list, nil)
	if len(scheduled) != 1 || scheduled[0] != "new_dataset" {
		t.Fatalf("schedule = %v", scheduled)
	}
	auto, _, _ := resolveAutoBackfillDatasets(list, nil)
	if len(auto) != 1 || auto[0] != "new_dataset" {
		t.Fatalf("auto = %v", auto)
	}
	srcs := ledgerSourcesFromContract(list)
	if len(srcs) != 1 || srcs[0].Dataset != "new_dataset" {
		t.Fatalf("ledger sources = %+v", srcs)
	}
	s := &SchedulerService{}
	units, err := s.buildBackfillUnits(&model.BackfillJob{Dataset: "new_dataset", From: "2026-12-11", To: "2026-12-14"}, synthetic)
	if err != nil || len(units) != 2 {
		t.Fatalf("synthetic units = %+v err=%v", units, err)
	}
}
