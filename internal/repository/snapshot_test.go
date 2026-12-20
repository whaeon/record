package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	appdb "github.com/whaeon/record/internal/db"
	"github.com/whaeon/record/internal/model"
)

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://record:record@127.0.0.1:5432/record?sslmode=disable"
	}
	database, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Skipf("database unavailable: %v", err)
	}
	if err := database.PingContext(context.Background()); err != nil {
		database.Close()
		t.Skipf("database unavailable: %v", err)
	}
	return database
}

func withTestUserSchema(t *testing.T) (*sql.DB, context.Context) {
	t.Helper()
	database := openTestDB(t)
	userID := int64(700000000 + time.Now().UnixNano()%100000000)
	if err := appdb.EnsureUserSchema(context.Background(), database, userID); err != nil {
		database.Close()
		t.Fatalf("ensure test schema: %v", err)
	}
	schema := appdb.SchemaName(userID)
	conn, err := database.Conn(context.Background())
	if err != nil {
		_, _ = database.ExecContext(context.Background(), `DROP SCHEMA IF EXISTS `+schema+` CASCADE`)
		database.Close()
		t.Fatalf("conn: %v", err)
	}
	if _, err := conn.ExecContext(context.Background(), `SET search_path TO `+schema); err != nil {
		conn.Close()
		_, _ = database.ExecContext(context.Background(), `DROP SCHEMA IF EXISTS `+schema+` CASCADE`)
		database.Close()
		t.Fatalf("set search_path: %v", err)
	}
	ctx := appdb.ContextWithConn(context.Background(), conn)
	t.Cleanup(func() {
		_, _ = conn.ExecContext(context.Background(), `SET search_path TO public`)
		_ = conn.Close()
		_, _ = database.ExecContext(context.Background(), `DROP SCHEMA IF EXISTS `+schema+` CASCADE`)
		_ = database.Close()
	})
	return database, ctx
}

func insertStrategyRevision(t *testing.T, ctx context.Context, conn *sql.Conn, name, detail string, ir model.StrategyIR) (int64, int64) {
	t.Helper()
	irJSON, err := json.Marshal(ir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	var strategyID int64
	if err := conn.QueryRowContext(ctx,
		`INSERT INTO strategies (name, current_detail, params, ir, is_active, sort_order, created_at, updated_at)
		 VALUES ($1, $2, '{}', $3, TRUE, 1, $4, $4) RETURNING id`,
		name, detail, string(irJSON), now).Scan(&strategyID); err != nil {
		t.Fatalf("insert strategy: %v", err)
	}
	var revisionID int64
	if err := conn.QueryRowContext(ctx,
		`INSERT INTO strategy_revisions (strategy_id, detail, params, ir, note, changed_at)
		 VALUES ($1, $2, '{}', $3, '', $4) RETURNING id`,
		strategyID, detail, string(irJSON), now).Scan(&revisionID); err != nil {
		t.Fatalf("insert revision: %v", err)
	}
	return strategyID, revisionID
}

func TestSelectionSnapshotVersioningAndStaleness(t *testing.T) {
	database, ctx := withTestUserSchema(t)
	conn := appdb.ConnFromContext(ctx)
	repo := NewMetricRepository(database)

	irV1 := model.StrategyIR{Version: 1, Logic: "and", Conditions: []model.StrategyCondition{
		{Field: model.FieldIsST, Op: "eq", Value: false},
	}}
	irV2 := model.StrategyIR{Version: 1, Logic: "and", Conditions: []model.StrategyCondition{
		{Field: model.FieldPctChg, Op: "gt", Value: 5.0},
	}}
	strategyID, rev1 := insertStrategyRevision(t, ctx, conn, "首板", "旧版", irV1)
	hash1 := model.IRFingerprint(irV1)
	hash2 := model.IRFingerprint(irV2)
	now := time.Now().UTC().Format(time.RFC3339)

	pickJSON, _ := json.Marshal(model.StrategyParams{})
	irJSON1, _ := json.Marshal(irV1)
	funnelJSON, _ := json.Marshal([]model.FunnelStep{{Field: model.FieldIsST, Op: "eq", Value: false, Count: 1}})
	if err := repo.ReplacePicks(ctx, "2026-12-10", strategyID, rev1, hash1, string(pickJSON), string(irJSON1), 1,
		[]model.Pick{{Code: "000001", Name: "A", Board: "main", Close: 10, PctChg: 10, IsLimitUp: true}}, now); err != nil {
		t.Fatalf("replace picks: %v", err)
	}
	if err := repo.ReplaceFunnel(ctx, "2026-12-10", strategyID, rev1, hash1, string(funnelJSON), 1, now); err != nil {
		t.Fatalf("replace funnel: %v", err)
	}
	// A zero-hit day is still a valid snapshot because the funnel row exists.
	emptyFunnel, _ := json.Marshal([]model.FunnelStep{{Field: model.FieldIsST, Op: "eq", Value: false, Count: 0}})
	if err := repo.ReplacePicks(ctx, "2026-12-11", strategyID, rev1, hash1, string(pickJSON), string(irJSON1), 1, nil, now); err != nil {
		t.Fatalf("replace empty picks: %v", err)
	}
	if err := repo.ReplaceFunnel(ctx, "2026-12-11", strategyID, rev1, hash1, string(emptyFunnel), 1, now); err != nil {
		t.Fatalf("replace empty funnel: %v", err)
	}

	list, err := repo.Picks(ctx, strategyID, "2026-12-10")
	if err != nil {
		t.Fatalf("picks: %v", err)
	}
	if !list.HasSnapshot || list.Stale || list.StrategyRevisionID != rev1 || list.IRHash != hash1 || list.LatestRevisionID != rev1 {
		t.Fatalf("v1 snapshot metadata = %+v", list)
	}
	if list.Total != 1 || len(list.Picks) != 1 || list.Picks[0].StrategyRevisionID != rev1 {
		t.Fatalf("v1 picks = %+v", list.Picks)
	}
	zero, err := repo.Picks(ctx, strategyID, "2026-12-11")
	if err != nil {
		t.Fatalf("zero-hit picks: %v", err)
	}
	if !zero.HasSnapshot || zero.Stale || zero.Total != 0 || zero.StrategyRevisionID != rev1 || zero.IRHash != hash1 {
		t.Fatalf("zero-hit snapshot metadata = %+v", zero)
	}

	// Strategy update creates rev2. Both old snapshots (including 0-hit) become
	// stale until recomputed.
	irJSON2, _ := json.Marshal(irV2)
	var rev2 int64
	if err := conn.QueryRowContext(ctx,
		`INSERT INTO strategy_revisions (strategy_id, detail, params, ir, note, changed_at)
		 VALUES ($1, '新版', '{}', $2, 'update', $3) RETURNING id`,
		strategyID, string(irJSON2), now).Scan(&rev2); err != nil {
		t.Fatalf("insert v2 revision: %v", err)
	}
	if _, err := conn.ExecContext(ctx, `UPDATE strategies SET ir = $1 WHERE id = $2`, string(irJSON2), strategyID); err != nil {
		t.Fatalf("update strategy ir: %v", err)
	}
	list, err = repo.Picks(ctx, strategyID, "2026-12-10")
	if err != nil {
		t.Fatalf("picks after update: %v", err)
	}
	if !list.Stale || list.LatestRevisionID != rev2 || list.StrategyRevisionID != rev1 {
		t.Fatalf("old snapshot should be stale after rev2: %+v", list)
	}
	zero, err = repo.Picks(ctx, strategyID, "2026-12-11")
	if err != nil {
		t.Fatalf("zero-hit after update: %v", err)
	}
	if !zero.Stale || zero.LatestRevisionID != rev2 {
		t.Fatalf("old zero-hit snapshot should be stale after rev2: %+v", zero)
	}
	days, err := repo.PickDays(ctx, strategyID, "", "")
	if err != nil {
		t.Fatalf("pick days: %v", err)
	}
	if len(days) != 2 {
		t.Fatalf("pick days = %+v, want 2", days)
	}
	for _, d := range days {
		if !d.Stale || d.LatestRevisionID != rev2 {
			t.Fatalf("pick day should be stale before recompute: %+v", d)
		}
	}

	// Recompute both days under rev2: freshness clears for picks and 0-hit days.
	if err := repo.ReplacePicks(ctx, "2026-12-10", strategyID, rev2, hash2, string(pickJSON), string(irJSON2), 1,
		[]model.Pick{{Code: "000002", Name: "B", Board: "main", Close: 12, PctChg: 10, IsLimitUp: true}}, now); err != nil {
		t.Fatalf("replace v2 picks: %v", err)
	}
	if err := repo.ReplaceFunnel(ctx, "2026-12-10", strategyID, rev2, hash2, string(funnelJSON), 1, now); err != nil {
		t.Fatalf("replace v2 funnel: %v", err)
	}
	if err := repo.ReplacePicks(ctx, "2026-12-11", strategyID, rev2, hash2, string(pickJSON), string(irJSON2), 1, nil, now); err != nil {
		t.Fatalf("replace v2 empty picks: %v", err)
	}
	if err := repo.ReplaceFunnel(ctx, "2026-12-11", strategyID, rev2, hash2, string(emptyFunnel), 1, now); err != nil {
		t.Fatalf("replace v2 empty funnel: %v", err)
	}
	days, err = repo.PickDays(ctx, strategyID, "", "")
	if err != nil {
		t.Fatalf("pick days after recompute: %v", err)
	}
	for _, d := range days {
		if d.Stale || d.StrategyRevisionID != rev2 || d.IRHash != hash2 {
			t.Fatalf("pick day should be current after rev2 recompute: %+v", d)
		}
	}
	list, _ = repo.Picks(ctx, strategyID, "2026-12-10")
	if list.Stale || len(list.Picks) != 1 || list.Picks[0].Code != "000002" {
		t.Fatalf("recomputed snapshot = %+v", list)
	}
	zero, _ = repo.Picks(ctx, strategyID, "2026-12-11")
	if zero.Stale || !zero.HasSnapshot || zero.Total != 0 {
		t.Fatalf("recomputed zero-hit snapshot = %+v", zero)
	}
}

func TestBacktestFinalizePreserveProgress(t *testing.T) {
	database, ctx := withTestUserSchema(t)
	conn := appdb.ConnFromContext(ctx)
	runs := NewBacktestRepository(database)
	now := time.Now().UTC().Format(time.RFC3339)
	var runID int64
	if err := conn.QueryRowContext(ctx,
		`INSERT INTO backtest_runs (strategy_id, strategy_name, revision_id, from_date, to_date,
		   status, config, ir, summary, data_versions, progress_done, progress_total,
		   current_step, error, created_at, started_at, finished_at)
		 VALUES (1,'首板',1,'2026-12-01','2026-12-31','running','{}','{}','{}','{}',3,10,'2026-12-08','',$1,$1,'')
		 RETURNING id`, now).Scan(&runID); err != nil {
		t.Fatalf("insert run: %v", err)
	}
	err := runs.FinalizePreserveProgress(ctx, runID, "failed", model.BacktestSummary{Skipped: map[string]int{}},
		fmt.Sprintf("timeout at day 4"), time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		t.Fatalf("finalize preserve: %v", err)
	}
	got, err := runs.Get(ctx, runID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if got.Status != "failed" || got.ProgressDone != 3 || got.ProgressTotal != 10 || got.CurrentStep != "2026-12-08" {
		t.Fatalf("preserved progress = %+v", got)
	}
	if got.Error == "" {
		t.Fatal("error text missing")
	}
}
