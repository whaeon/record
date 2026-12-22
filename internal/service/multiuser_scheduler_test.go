package service

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/whaeon/record/internal/auth"
	"github.com/whaeon/record/internal/calendar"
	appdb "github.com/whaeon/record/internal/db"
	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/repository"
)

func cleanupSchedulerTestUser(db *sql.DB, userID int64) {
	ctx := context.Background()
	_, _ = db.ExecContext(ctx, `DELETE FROM public.users WHERE id = $1`, userID)
	schema := appdb.SchemaName(userID)
	if appdb.ValidateSchemaName(schema) == nil {
		_, _ = db.ExecContext(ctx, `DROP SCHEMA IF EXISTS `+appdb.QuoteIdent(schema)+` CASCADE`)
	}
}

func createSchedulerTestUser(t *testing.T, db *sql.DB, users *UserService, prefix string) *auth.User {
	t.Helper()
	u, err := users.CreateUser(context.Background(), CreateUserInput{
		Username: fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano()),
		Password: "sched-pass-123",
		Name:     prefix,
		Role:     auth.RoleUser,
	})
	if err != nil {
		t.Fatalf("create %s: %v", prefix, err)
	}
	t.Cleanup(func() { cleanupSchedulerTestUser(db, u.ID) })
	return u
}

func createSchedulerTestStrategy(
	t *testing.T, db *sql.DB, userID int64, name string, ir model.StrategyIR,
) int64 {
	t.Helper()
	var strategyID int64
	err := withUserSchemaConn(context.Background(), db, userID, func(ctx context.Context) error {
		repo := repository.NewStrategyRepository(db)
		now := nowISO()
		st := &model.Strategy{
			Name: name, CurrentDetail: name, Params: model.DefaultStrategyParams(),
			IR: ir, IsActive: true, CreatedAt: now, UpdatedAt: now,
		}
		rev := &model.StrategyRevision{
			Detail: name, Params: st.Params, IR: ir, ChangedAt: now,
		}
		if err := repo.Create(ctx, st, rev); err != nil {
			return err
		}
		strategyID = st.ID
		return nil
	})
	if err != nil {
		t.Fatalf("create strategy for user %d: %v", userID, err)
	}
	return strategyID
}

func findFreeSchedulerTradingDay(t *testing.T, db *sql.DB) string {
	t.Helper()
	ctx := context.Background()
	var table sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT to_regclass('datasource.daily_bars')`).Scan(&table); err != nil {
		t.Skipf("inspect datasource schema: %v", err)
	}
	if !table.Valid {
		t.Skip("datasource schema not initialized")
	}
	start := time.Date(2027, 12, 31, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 30; i++ {
		day := start.AddDate(0, 0, -i).Format("2006-01-02")
		if !calendar.IsTradingDay(day) {
			continue
		}
		var rows int
		if err := db.QueryRowContext(ctx,
			`SELECT count(*) FROM datasource.daily_bars WHERE date = $1`, day,
		).Scan(&rows); err != nil {
			t.Fatalf("check free trading day: %v", err)
		}
		if rows == 0 {
			return day
		}
	}
	t.Skip("no free trading day in test window")
	return ""
}

func insertSchedulerDatasourceFixture(t *testing.T, db *sql.DB, date string) string {
	t.Helper()
	code := fmt.Sprintf("T%d", time.Now().UnixNano())
	now := time.Now().UTC().Format(time.RFC3339)
	ctx := context.Background()
	if _, err := db.ExecContext(ctx,
		`INSERT INTO datasource.securities_memberships
		 (code, valid_from, valid_to, name, board, list_date, is_st, schema_version, fetched_at)
		 VALUES ($1, '2020-01-01', NULL, $2, 'main', '2020-01-01', FALSE, 1, $3)`,
		code, "调度测试股", now,
	); err != nil {
		t.Fatalf("insert membership fixture: %v", err)
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = db.ExecContext(c, `DELETE FROM datasource.daily_bars WHERE date = $1 AND code = $2`, date, code)
		_, _ = db.ExecContext(c, `DELETE FROM datasource.securities_memberships WHERE code = $1`, code)
	})
	if _, err := db.ExecContext(ctx,
		`INSERT INTO datasource.daily_bars
		 (date, code, open, high, low, close, pre_close, pct_chg, volume, amount, turnover, schema_version, fetched_at)
		 VALUES ($1, $2, 10, 10.5, 9.8, 10.2, 10, 2, 1000, 10200, 1, 1, $3)`,
		date, code, now,
	); err != nil {
		t.Fatalf("insert daily bar fixture: %v", err)
	}
	return code
}

// scheduleTestContract describes the four public datasets the selection engine
// reads, plus one scheduled dataset whose fetch call is counted by the fake
// datasource service. Only suspension is scheduled so Execute collects once.
func scheduleTestContract() []DatasetContract {
	return []DatasetContract{
		{Name: "securities", Snapshot: true, MinRows: 1, Table: "securities", RowScope: "snapshot_active", HasFetchedAt: true},
		{Name: "daily_bars", MinRows: 1, Table: "daily_bars", DateCol: "date", RowScope: "date", HasFetchedAt: true, Backfillable: true, BackfillUnit: "code_batch"},
		{Name: "limit_pool", MinRows: 1, Table: "limit_pool", DateCol: "date", RowScope: "date", HasFetchedAt: true, Backfillable: true, BackfillUnit: "trading_day"},
		{Name: "free_float", MinRows: 1, Table: "free_float", DateCol: "effective_date", RowScope: "as_of", HasFetchedAt: true, Backfillable: true, BackfillUnit: "range"},
		{
			Name: "suspension", DefaultScheduled: true, Backfillable: true, MinRows: 0,
			Table: "suspension", DateCol: "date", RowScope: "date", HasFetchedAt: true,
			AcceptEmptyRows: true, BackfillUnit: "trading_day",
		},
	}
}

type fakeScheduleDatasource struct {
	srv        *httptest.Server
	fetchCalls atomic.Int32
}

func newFakeScheduleDatasource(t *testing.T) *fakeScheduleDatasource {
	t.Helper()
	f := &fakeScheduleDatasource{}
	contract, err := json.Marshal(map[string]any{"datasets": scheduleTestContract()})
	if err != nil {
		t.Fatal(err)
	}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/contract":
			_, _ = w.Write(contract)
		case strings.HasPrefix(r.URL.Path, "/datasets/") && strings.HasSuffix(r.URL.Path, "/fetch"):
			f.fetchCalls.Add(1)
			_ = json.NewEncoder(w).Encode(FetchResult{RunID: 1, RowsWritten: 1, SchemaVersion: 1})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func newScheduleTestService(t *testing.T, db *sql.DB, dsURL string, platformUserID int64) (*SchedulerService, *SelectionService) {
	t.Helper()
	dsRepo := repository.NewDatasourceRepository(db)
	dsSvc := NewDatasourceService(dsURL, dsRepo)
	selectionSvc := NewSelectionService(dsSvc, dsRepo, repository.NewMetricRepository(db))
	strategyRepo := repository.NewStrategyRepository(db)
	sched := NewSchedulerService(
		db, dsSvc, selectionSvc, repository.NewScheduleRepository(db), strategyRepo, platformUserID,
	)
	return sched, selectionSvc
}

func schedulerMetricForDate(t *testing.T, db *sql.DB, userID int64, date string) (total int, source string, found bool) {
	t.Helper()
	schema := appdb.SchemaName(userID)
	err := db.QueryRowContext(context.Background(),
		`SELECT total_picks, source FROM `+appdb.QuoteIdent(schema)+`.strategy_metrics WHERE date = $1 ORDER BY id LIMIT 1`,
		date,
	).Scan(&total, &source)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", false
	}
	if err != nil {
		t.Fatalf("query metrics for user %d: %v", userID, err)
	}
	return total, source, true
}

func schedulerPicksForDate(t *testing.T, db *sql.DB, userID int64, date string) []string {
	t.Helper()
	schema := appdb.SchemaName(userID)
	rows, err := db.QueryContext(context.Background(),
		`SELECT code FROM `+appdb.QuoteIdent(schema)+`.selection_picks WHERE date = $1 ORDER BY code`, date)
	if err != nil {
		t.Fatalf("query picks for user %d: %v", userID, err)
	}
	defer rows.Close()
	var codes []string
	for rows.Next() {
		var code string
		if err := rows.Scan(&code); err != nil {
			t.Fatalf("scan pick: %v", err)
		}
		codes = append(codes, code)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate picks: %v", err)
	}
	return codes
}

func TestScheduleCollectsPublicDataOnceAndRunsSelectionPerUser(t *testing.T) {
	db := openUserServiceTestDB(t)
	users := NewUserService(db)
	date := findFreeSchedulerTradingDay(t, db)
	code := insertSchedulerDatasourceFixture(t, db, date)

	platform := createSchedulerTestUser(t, db, users, "sched_platform")
	userA := createSchedulerTestUser(t, db, users, "sched_a")
	userB := createSchedulerTestUser(t, db, users, "sched_b")

	createSchedulerTestStrategy(t, db, userA.ID, "用户A策略", model.StrategyIR{
		Version: model.IRVersion, Logic: "and",
		Conditions: []model.StrategyCondition{{Field: model.FieldIsST, Op: "eq", Value: false}},
	})
	createSchedulerTestStrategy(t, db, userB.ID, "用户B策略", model.StrategyIR{
		Version: model.IRVersion, Logic: "and",
		Conditions: []model.StrategyCondition{{Field: model.FieldPctChg, Op: "gt", Value: 99.0}},
	})

	fake := newFakeScheduleDatasource(t)
	sched, _ := newScheduleTestService(t, db, fake.srv.URL, platform.ID)
	sched.activeUsersFn = func(context.Context) ([]int64, error) {
		return []int64{userA.ID, userB.ID}, nil
	}

	run, err := sched.Execute(context.Background(), date, "manual", nil, false)
	if err != nil {
		t.Fatalf("execute schedule: %v", err)
	}
	if run.Status != "success" {
		t.Fatalf("run status=%q error=%q steps=%+v", run.Status, run.Error, run.Steps)
	}
	if got := fake.fetchCalls.Load(); got != 1 {
		t.Fatalf("public dataset fetch calls = %d, want 1", got)
	}

	// Each user has independent auto metrics and pick snapshots in their schema.
	totalA, sourceA, okA := schedulerMetricForDate(t, db, userA.ID, date)
	if !okA || sourceA != "auto" || totalA != 1 {
		t.Fatalf("user A metric = %d/%s/found=%v, want 1/auto/true", totalA, sourceA, okA)
	}
	totalB, sourceB, okB := schedulerMetricForDate(t, db, userB.ID, date)
	if !okB || sourceB != "auto" || totalB != 0 {
		t.Fatalf("user B metric = %d/%s/found=%v, want 0/auto/true", totalB, sourceB, okB)
	}
	picksA := schedulerPicksForDate(t, db, userA.ID, date)
	if len(picksA) != 1 || picksA[0] != code {
		t.Fatalf("user A picks = %v, want [%s]", picksA, code)
	}
	if picksB := schedulerPicksForDate(t, db, userB.ID, date); len(picksB) != 0 {
		t.Fatalf("user B picks = %v, want none", picksB)
	}

	// Per-user selection steps are present and success; platform session completed.
	stepStatus := map[string]string{}
	for _, step := range run.Steps {
		stepStatus[step.Name] = step.Status
	}
	for _, uid := range []int64{userA.ID, userB.ID} {
		name := fmt.Sprintf("selection:user_%d", uid)
		if stepStatus[name] != "success" {
			t.Fatalf("step %s status=%q, steps=%+v", name, stepStatus[name], run.Steps)
		}
	}
	if stepStatus["suspension"] != "success" {
		t.Fatalf("suspension step status=%q, steps=%+v", stepStatus["suspension"], run.Steps)
	}

	platformSchema := appdb.QuoteIdent(appdb.SchemaName(platform.ID))
	var sessStatus string
	var selectionDone bool
	if err := db.QueryRowContext(context.Background(),
		`SELECT status, selection_done FROM `+platformSchema+`.schedule_sessions WHERE date = $1`, date,
	).Scan(&sessStatus, &selectionDone); err != nil {
		t.Fatalf("read platform session: %v", err)
	}
	if sessStatus != "success" || !selectionDone {
		t.Fatalf("platform session = %s/%v, want success/true", sessStatus, selectionDone)
	}
	// User schemas hold only user business rows, not the platform run ledger.
	for _, uid := range []int64{userA.ID, userB.ID} {
		var runs int
		schema := appdb.QuoteIdent(appdb.SchemaName(uid))
		if err := db.QueryRowContext(context.Background(), `SELECT count(*) FROM `+schema+`.schedule_runs`).Scan(&runs); err != nil {
			t.Fatalf("count user schedule runs: %v", err)
		}
		if runs != 0 {
			t.Fatalf("user %d schema has %d platform schedule_runs, want 0", uid, runs)
		}
	}
}

func TestScheduleUserSelectionFailureDoesNotBlockOtherUsers(t *testing.T) {
	db := openUserServiceTestDB(t)
	users := NewUserService(db)
	date := findFreeSchedulerTradingDay(t, db)
	insertSchedulerDatasourceFixture(t, db, date)

	platform := createSchedulerTestUser(t, db, users, "sched_platform_fail")
	good := createSchedulerTestUser(t, db, users, "sched_good")
	broken := createSchedulerTestUser(t, db, users, "sched_broken")
	createSchedulerTestStrategy(t, db, good.ID, "好用户策略", model.StrategyIR{
		Version: model.IRVersion, Logic: "and",
		Conditions: []model.StrategyCondition{{Field: model.FieldIsST, Op: "eq", Value: false}},
	})
	// Break only the failing user's schema: its strategies table is gone, so
	// selection for that user fails while the good user must still run.
	if _, err := db.ExecContext(context.Background(),
		`DROP TABLE `+appdb.QuoteIdent(appdb.SchemaName(broken.ID))+`.strategies CASCADE`,
	); err != nil {
		t.Fatalf("break user schema: %v", err)
	}

	fake := newFakeScheduleDatasource(t)
	sched, _ := newScheduleTestService(t, db, fake.srv.URL, platform.ID)
	sched.activeUsersFn = func(context.Context) ([]int64, error) {
		// Broken user is processed first; the good user must still run.
		return []int64{broken.ID, good.ID}, nil
	}

	var logs bytes.Buffer
	oldOut := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(oldOut)

	run, err := sched.Execute(context.Background(), date, "manual", nil, false)
	if err != nil {
		t.Fatalf("execute schedule: %v", err)
	}
	if fake.fetchCalls.Load() != 1 {
		t.Fatalf("public dataset fetch calls = %d, want 1", fake.fetchCalls.Load())
	}
	if run.Status != "failed" || !strings.Contains(run.Error, fmt.Sprintf("user %d", broken.ID)) {
		t.Fatalf("run status=%q error=%q, want failed for broken user", run.Status, run.Error)
	}
	if total, source, ok := schedulerMetricForDate(t, db, good.ID, date); !ok || source != "auto" || total != 1 {
		t.Fatalf("good user metric = %d/%s/%v, want 1/auto/true", total, source, ok)
	}
	stepStatus := map[string]string{}
	for _, step := range run.Steps {
		stepStatus[step.Name] = step.Status
	}
	if stepStatus[fmt.Sprintf("selection:user_%d", broken.ID)] != "failed" {
		t.Fatalf("broken user step status=%q, steps=%+v", stepStatus[fmt.Sprintf("selection:user_%d", broken.ID)], run.Steps)
	}
	if stepStatus[fmt.Sprintf("selection:user_%d", good.ID)] != "success" {
		t.Fatalf("good user step status=%q, steps=%+v", stepStatus[fmt.Sprintf("selection:user_%d", good.ID)], run.Steps)
	}
	wantLog := fmt.Sprintf("user_id=%d task=selection", broken.ID)
	if !strings.Contains(logs.String(), wantLog) {
		t.Fatalf("failure log missing %q; log=%q", wantLog, logs.String())
	}

	platformSchema := appdb.QuoteIdent(appdb.SchemaName(platform.ID))
	var sessStatus string
	var selectionDone bool
	if err := db.QueryRowContext(context.Background(),
		`SELECT status, selection_done FROM `+platformSchema+`.schedule_sessions WHERE date = $1`, date,
	).Scan(&sessStatus, &selectionDone); err != nil {
		t.Fatalf("read platform session: %v", err)
	}
	if sessStatus != "needs_attention" || selectionDone {
		t.Fatalf("platform session = %s/%v, want needs_attention/false", sessStatus, selectionDone)
	}
}

func TestActiveUserIDsFiltersDisabled(t *testing.T) {
	db := openUserServiceTestDB(t)
	users := NewUserService(db)
	active := createSchedulerTestUser(t, db, users, "sched_active")
	disabled := createSchedulerTestUser(t, db, users, "sched_disabled")
	if _, err := db.ExecContext(context.Background(),
		`UPDATE public.users SET status = 'disabled' WHERE id = $1`, disabled.ID,
	); err != nil {
		t.Fatalf("disable test user: %v", err)
	}
	sched := &SchedulerService{db: db}
	ids, err := sched.activeUserIDs(context.Background())
	if err != nil {
		t.Fatalf("active user ids: %v", err)
	}
	seen := map[int64]bool{}
	for _, id := range ids {
		seen[id] = true
	}
	if !seen[active.ID] {
		t.Fatalf("active user %d missing from %v", active.ID, ids)
	}
	if seen[disabled.ID] {
		t.Fatalf("disabled user %d should not be scheduled: %v", disabled.ID, ids)
	}
}
