package repository

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	appdb "github.com/whaeon/record/internal/db"
	"github.com/whaeon/record/internal/model"
)

func TestMetricAutoSourceCoexistsWithManualRow(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://record:record@127.0.0.1:5432/record?sslmode=disable"
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Skipf("database unavailable: %v", err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := db.PingContext(ctx); err != nil {
		t.Skipf("database unavailable: %v", err)
	}

	schema := fmt.Sprintf("metric_auto_test_%d", time.Now().UnixNano())
	if _, err := db.ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatalf("create temp schema: %v", err)
	}
	defer func() {
		_, _ = db.ExecContext(context.Background(), `DROP SCHEMA IF EXISTS `+schema+` CASCADE`)
	}()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("conn: %v", err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `SET search_path TO `+schema); err != nil {
		t.Fatalf("set search_path: %v", err)
	}
	if _, err := conn.ExecContext(ctx, `
		CREATE TABLE strategies (id INTEGER PRIMARY KEY, name TEXT NOT NULL);
		CREATE TABLE strategy_metrics (
			id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
			date TEXT NOT NULL,
			strategy_id INTEGER NOT NULL,
			total_picks INTEGER NOT NULL DEFAULT 0,
			limit_up_count INTEGER NOT NULL DEFAULT 0,
			failed_limit_count INTEGER NOT NULL DEFAULT 0,
			source TEXT NOT NULL DEFAULT 'manual',
			provenance TEXT NOT NULL DEFAULT '',
			auto_total_picks INTEGER,
			auto_limit_up_count INTEGER,
			auto_failed_limit_count INTEGER,
			corrected_at TEXT NOT NULL DEFAULT '',
			UNIQUE(date, strategy_id)
		);
		INSERT INTO strategies (id, name) VALUES (1, '首板'), (2, '连板');
	`); err != nil {
		t.Fatalf("create temp tables: %v", err)
	}
	ctx = appdb.ContextWithConn(ctx, conn)
	repo := NewMetricRepository(db)

	// Pre-existing manual row on 2026-12-10 (historical input before auto runs).
	manual := &model.StrategyMetric{Date: "2026-12-10", StrategyID: 1, TotalPicks: 46, LimitUpCount: 23, FailedLimitCount: 6}
	if err := repo.Create(ctx, manual); err != nil {
		t.Fatalf("create manual row: %v", err)
	}
	if _, err := conn.ExecContext(ctx, `UPDATE strategy_metrics SET corrected_at = '2026-12-11T00:00:00Z' WHERE id = $1`, manual.ID); err != nil {
		t.Fatalf("set corrected_at: %v", err)
	}

	// A screening/backfill run computes auto values for the same day; the manual
	// row keeps its own values, but records auto_* so auto charts include the day.
	action, err := repo.UpsertAuto(ctx, &model.StrategyMetric{
		Date: "2026-12-10", StrategyID: 1, TotalPicks: 314, LimitUpCount: 12, FailedLimitCount: 4,
	}, `{"source":"test"}`)
	if err != nil || action != "kept_manual" {
		t.Fatalf("UpsertAuto over manual: action=%q err=%v", action, err)
	}
	raw, err := repo.GetByDateAndStrategy(ctx, "2026-12-10", 1)
	if err != nil || raw == nil {
		t.Fatalf("get manual row: %v %v", raw, err)
	}
	if raw.Source != "manual" || raw.TotalPicks != 46 || raw.LimitUpCount != 23 || raw.FailedLimitCount != 6 {
		t.Fatalf("manual values overwritten: %+v", raw)
	}
	if raw.CorrectedAt != "2026-12-11T00:00:00Z" {
		t.Fatalf("corrected_at lost: %+v", raw)
	}
	if raw.AutoTotalPicks == nil || *raw.AutoTotalPicks != 314 || raw.AutoLimitUpCount == nil || *raw.AutoLimitUpCount != 12 || raw.AutoFailedLimitCount == nil || *raw.AutoFailedLimitCount != 4 {
		t.Fatalf("auto snapshot not recorded on manual row: %+v", raw)
	}

	autoRows, err := repo.List(ctx, "2026-12-10", "2026-12-10", 1, "auto")
	if err != nil || len(autoRows) != 1 {
		t.Fatalf("list auto: rows=%d err=%v", len(autoRows), err)
	}
	got := autoRows[0]
	if got.Source != "auto" || got.TotalPicks != 314 || got.LimitUpCount != 12 || got.FailedLimitCount != 4 {
		t.Fatalf("auto projection wrong: %+v", got)
	}
	if got.CorrectedAt != "" || got.AutoTotalPicks != nil || got.AutoLimitUpCount != nil || got.AutoFailedLimitCount != nil {
		t.Fatalf("auto projection leaked manual audit fields: %+v", got)
	}

	manualRows, err := repo.List(ctx, "2026-12-10", "2026-12-10", 1, "manual")
	if err != nil || len(manualRows) != 1 {
		t.Fatalf("list manual: rows=%d err=%v", len(manualRows), err)
	}
	if manualRows[0].Source != "manual" || manualRows[0].TotalPicks != 46 || manualRows[0].AutoTotalPicks == nil || *manualRows[0].AutoTotalPicks != 314 {
		t.Fatalf("manual projection wrong: %+v", manualRows[0])
	}

	// A normal auto row on another day and a manual row never auto-computed.
	if action, err := repo.UpsertAuto(ctx, &model.StrategyMetric{
		Date: "2026-12-11", StrategyID: 1, TotalPicks: 5, LimitUpCount: 2, FailedLimitCount: 1,
	}, `{"source":"test"}`); err != nil || action != "inserted" {
		t.Fatalf("insert auto row: action=%q err=%v", action, err)
	}
	if err := repo.Create(ctx, &model.StrategyMetric{Date: "2026-12-10", StrategyID: 2, TotalPicks: 7, LimitUpCount: 3, FailedLimitCount: 1}); err != nil {
		t.Fatalf("create second manual row: %v", err)
	}
	allAuto, err := repo.List(ctx, "2026-12-10", "2026-12-11", 0, "auto")
	if err != nil || len(allAuto) != 2 {
		t.Fatalf("list auto all strategies: rows=%d err=%v", len(allAuto), err)
	}
	allManual, err := repo.List(ctx, "2026-12-10", "2026-12-11", 0, "manual")
	if err != nil || len(allManual) != 2 {
		t.Fatalf("list manual all strategies: rows=%d err=%v", len(allManual), err)
	}

	aggAuto, err := repo.ListAggregatedByDate(ctx, "2026-12-10", "2026-12-11", "auto")
	if err != nil || len(aggAuto) != 2 {
		t.Fatalf("aggregate auto: rows=%d err=%v", len(aggAuto), err)
	}
	if aggAuto[0].Date != "2026-12-10" || aggAuto[0].TotalPicks != 314 || aggAuto[0].LimitUpCount != 12 || aggAuto[0].FailedLimitCount != 4 || aggAuto[0].Source != "auto" {
		t.Fatalf("aggregate auto 12-10 wrong: %+v", aggAuto[0])
	}
	if aggAuto[1].Date != "2026-12-11" || aggAuto[1].TotalPicks != 5 || aggAuto[1].Source != "auto" {
		t.Fatalf("aggregate auto 12-11 wrong: %+v", aggAuto[1])
	}
	aggManual, err := repo.ListAggregatedByDate(ctx, "2026-12-10", "2026-12-11", "manual")
	if err != nil || len(aggManual) != 1 {
		t.Fatalf("aggregate manual: rows=%d err=%v", len(aggManual), err)
	}
	if aggManual[0].Date != "2026-12-10" || aggManual[0].TotalPicks != 53 || aggManual[0].LimitUpCount != 26 || aggManual[0].Source != "manual" {
		t.Fatalf("aggregate manual wrong: %+v", aggManual[0])
	}
}
