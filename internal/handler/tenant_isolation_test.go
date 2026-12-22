package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/whaeon/record/internal/auth"
	appdb "github.com/whaeon/record/internal/db"
	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/repository"
	"github.com/whaeon/record/internal/service"
)

func newTenantIsolationRouter(t *testing.T, database *sql.DB, users *service.UserService) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	authn := auth.NewCookie(database, []byte("tenant-isolation-secret"))
	strategyRepo := repository.NewStrategyRepository(database)
	metricRepo := repository.NewMetricRepository(database)
	noteRepo := repository.NewNoteRepository(database)
	dsRepo := repository.NewDatasourceRepository(database)
	dsSvc := service.NewDatasourceService("", dsRepo)
	selectionSvc := service.NewSelectionService(dsSvc, dsRepo, metricRepo)
	backtestSvc := service.NewBacktestService(
		database, repository.NewBacktestRepository(database), strategyRepo, dsRepo, dsSvc, selectionSvc,
	)
	schedulerSvc := service.NewSchedulerService(
		database, dsSvc, selectionSvc, repository.NewScheduleRepository(database), strategyRepo, 1,
	)
	svc := service.New(strategyRepo, metricRepo, noteRepo, dsSvc, selectionSvc, schedulerSvc, backtestSvc, nil)
	h := New(svc, users)
	r := gin.New()
	h.RegisterPublic(r, authn)
	h.Register(r, auth.Middleware(authn), appdb.WithUserSchema(database))
	return r
}

func withTenantUserConn(t *testing.T, database *sql.DB, userID int64, fn func(context.Context) error) {
	t.Helper()
	ctx := context.Background()
	conn, err := database.Conn(ctx)
	if err != nil {
		t.Fatalf("tenant conn: %v", err)
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SET search_path TO public`)
		_ = conn.Close()
	}()
	if _, err := conn.ExecContext(ctx, `SET search_path TO `+appdb.QuoteIdent(appdb.SchemaName(userID))); err != nil {
		t.Fatalf("set tenant search_path: %v", err)
	}
	if err := fn(appdb.ContextWithConn(ctx, conn)); err != nil {
		t.Fatalf("tenant query: %v", err)
	}
}

func createTenantTestUser(t *testing.T, database *sql.DB, users *service.UserService, prefix string) *auth.User {
	t.Helper()
	u, err := users.CreateUser(context.Background(), service.CreateUserInput{
		Username: fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano()),
		Password: "tenant-pass-123",
		Name:     prefix,
		Role:     auth.RoleUser,
	})
	if err != nil {
		t.Fatalf("create tenant user %s: %v", prefix, err)
	}
	t.Cleanup(func() { cleanupTestUser(database, u.ID) })
	return u
}

func tenantStrategyBody(name string) map[string]any {
	ir := model.StrategyIR{
		Version: model.IRVersion, Logic: "and",
		Conditions: []model.StrategyCondition{{Field: model.FieldIsST, Op: "eq", Value: false}},
	}
	return map[string]any{"name": name, "current_detail": name, "ir": ir}
}

func TestTenantDataIsolationAcrossUserSessions(t *testing.T) {
	database := openUserTestDB(t)
	users := service.NewUserService(database)
	router := newTenantIsolationRouter(t, database, users)

	userA := createTenantTestUser(t, database, users, "tenant_a")
	userB := createTenantTestUser(t, database, users, "tenant_b")
	tokenA := userTestLogin(t, router, userA.Username, "tenant-pass-123")
	tokenB := userTestLogin(t, router, userB.Username, "tenant-pass-123")

	createStrategy := func(token, name string) model.Strategy {
		w := userTestAdminRequest(t, router, http.MethodPost, "/api/strategies", token, tenantStrategyBody(name))
		if w.Code != http.StatusOK {
			t.Fatalf("create strategy %s status=%d body=%s", name, w.Code, w.Body.String())
		}
		var st model.Strategy
		if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
			t.Fatalf("decode strategy %s: %v", name, err)
		}
		return st
	}
	a1 := createStrategy(tokenA, "A策略一")
	a2 := createStrategy(tokenA, "A策略二")
	b1 := createStrategy(tokenB, "B策略一")

	// User A creates a metric, a review note and an owned backtest run.
	w := userTestAdminRequest(t, router, http.MethodPost, "/api/metrics", tokenA, map[string]any{
		"date": "2026-12-21", "strategy_id": a1.ID,
		"total_picks": 3, "limit_up_count": 1, "failed_limit_count": 1,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("create metric status=%d body=%s", w.Code, w.Body.String())
	}
	var metric model.StrategyMetric
	if err := json.Unmarshal(w.Body.Bytes(), &metric); err != nil {
		t.Fatalf("decode metric: %v", err)
	}

	w = userTestAdminRequest(t, router, http.MethodPut, "/api/notes/2026-12-21", tokenA, map[string]string{
		"content": "A 的复盘内容",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("upsert note status=%d body=%s", w.Code, w.Body.String())
	}

	now := time.Now().UTC().Format(time.RFC3339)
	var runID int64
	schemaA := appdb.QuoteIdent(appdb.SchemaName(userA.ID))
	if err := database.QueryRowContext(context.Background(),
		`INSERT INTO `+schemaA+`.backtest_runs
		 (strategy_id, strategy_name, revision_id, from_date, to_date, status,
		  config, ir, summary, data_versions, progress_done, progress_total,
		  current_step, error, created_at, started_at, finished_at)
		 VALUES ($1, $2, 1, '2026-12-01', '2026-12-31', 'success',
		  '{}', '{}', '{}', '{}', 1, 1, '', '', $3, $3, $3) RETURNING id`,
		a2.ID, a2.Name, now,
	).Scan(&runID); err != nil {
		t.Fatalf("insert backtest run: %v", err)
	}

	// User A's pick snapshot for a2 exists only in user_A's schema.
	ir := model.StrategyIR{
		Version: model.IRVersion, Logic: "and",
		Conditions: []model.StrategyCondition{{Field: model.FieldIsST, Op: "eq", Value: false}},
	}
	hash := model.IRFingerprint(ir)
	irJSON, err := json.Marshal(ir)
	if err != nil {
		t.Fatal(err)
	}
	withTenantUserConn(t, database, userA.ID, func(ctx context.Context) error {
		metrics := repository.NewMetricRepository(database)
		revID, rerr := metrics.LatestRevisionID(ctx, a2.ID)
		if rerr != nil {
			return rerr
		}
		if werr := metrics.ReplacePicks(ctx, "2026-12-21", a2.ID, revID, hash, "{}", string(irJSON),
			model.IRVersion, []model.Pick{{
				Code: "000001", Name: "A命中", Board: "main", Close: 10, PctChg: 3,
			}}, now); werr != nil {
			return werr
		}
		return metrics.ReplaceFunnel(ctx, "2026-12-21", a2.ID, revID, hash, "[]", model.IRVersion, now)
	})

	// Strategies: A sees only its own two, B sees only its own one; A's second
	// strategy id is absent in B's schema and cannot be fetched across schemas.
	w = userTestAdminRequest(t, router, http.MethodGet, "/api/strategies", tokenB, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list B strategies status=%d body=%s", w.Code, w.Body.String())
	}
	var bStrategies []model.Strategy
	if err := json.Unmarshal(w.Body.Bytes(), &bStrategies); err != nil {
		t.Fatalf("decode B strategies: %v", err)
	}
	if len(bStrategies) != 1 || bStrategies[0].ID != b1.ID || bStrategies[0].Name != "B策略一" {
		t.Fatalf("B strategies = %+v, want only own %d", bStrategies, b1.ID)
	}
	if w := userTestAdminRequest(t, router, http.MethodGet, fmt.Sprintf("/api/strategies/%d", a2.ID), tokenB, nil); w.Code != http.StatusNotFound {
		t.Fatalf("B get A strategy status=%d body=%s, want 404", w.Code, w.Body.String())
	}
	if w := userTestAdminRequest(t, router, http.MethodGet, fmt.Sprintf("/api/strategies/%d", a2.ID), tokenA, nil); w.Code != http.StatusOK {
		t.Fatalf("A get own strategy status=%d body=%s", w.Code, w.Body.String())
	}

	// Metrics: B cannot list A's metric or overwrite A's metric id.
	w = userTestAdminRequest(t, router, http.MethodGet, "/api/metrics", tokenB, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list B metrics status=%d body=%s", w.Code, w.Body.String())
	}
	var bMetrics []model.StrategyMetric
	if err := json.Unmarshal(w.Body.Bytes(), &bMetrics); err != nil {
		t.Fatalf("decode B metrics: %v", err)
	}
	if len(bMetrics) != 0 {
		t.Fatalf("B metrics = %+v, want none", bMetrics)
	}
	w = userTestAdminRequest(t, router, http.MethodPut, fmt.Sprintf("/api/metrics/%d", metric.ID), tokenB, map[string]any{
		"date": "2026-12-21", "strategy_id": b1.ID,
		"total_picks": 9, "limit_up_count": 9, "failed_limit_count": 0,
	})
	if w.Code != http.StatusNotFound {
		t.Fatalf("B update A metric status=%d body=%s, want 404", w.Code, w.Body.String())
	}

	// Review notes: B's same-date note is empty and its list is empty.
	w = userTestAdminRequest(t, router, http.MethodGet, "/api/notes/2026-12-21", tokenB, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("B get note status=%d body=%s", w.Code, w.Body.String())
	}
	var bNote model.ReviewNote
	if err := json.Unmarshal(w.Body.Bytes(), &bNote); err != nil {
		t.Fatalf("decode B note: %v", err)
	}
	if bNote.Content != "" {
		t.Fatalf("B note content = %q, want empty", bNote.Content)
	}
	w = userTestAdminRequest(t, router, http.MethodGet, "/api/notes/2026-12-21", tokenA, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("A get note status=%d body=%s", w.Code, w.Body.String())
	}
	var aNote model.ReviewNote
	if err := json.Unmarshal(w.Body.Bytes(), &aNote); err != nil || aNote.Content != "A 的复盘内容" {
		t.Fatalf("A note = %+v err=%v", aNote, err)
	}

	// Backtests: B cannot see or fetch A's run.
	w = userTestAdminRequest(t, router, http.MethodGet, "/api/backtests", tokenB, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list B backtests status=%d body=%s", w.Code, w.Body.String())
	}
	var bRuns []model.BacktestRun
	if err := json.Unmarshal(w.Body.Bytes(), &bRuns); err != nil {
		t.Fatalf("decode B backtests: %v", err)
	}
	if len(bRuns) != 0 {
		t.Fatalf("B backtests = %+v, want none", bRuns)
	}
	if w := userTestAdminRequest(t, router, http.MethodGet, fmt.Sprintf("/api/backtests/%d", runID), tokenB, nil); w.Code != http.StatusNotFound {
		t.Fatalf("B get A backtest status=%d body=%s, want 404", w.Code, w.Body.String())
	}
	if w := userTestAdminRequest(t, router, http.MethodGet, fmt.Sprintf("/api/backtests/%d", runID), tokenA, nil); w.Code != http.StatusOK {
		t.Fatalf("A get own backtest status=%d body=%s", w.Code, w.Body.String())
	}

	// Pick snapshots: B cannot access A's snapshot through A's strategy id; A can.
	picksPath := fmt.Sprintf("/api/strategies/%d/picks?date=2026-12-21", a2.ID)
	if w := userTestAdminRequest(t, router, http.MethodGet, picksPath, tokenB, nil); w.Code != http.StatusNotFound {
		t.Fatalf("B get A pick snapshot status=%d body=%s, want 404", w.Code, w.Body.String())
	}
	w = userTestAdminRequest(t, router, http.MethodGet, picksPath, tokenA, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("A get own picks status=%d body=%s", w.Code, w.Body.String())
	}
	var picks model.SelectionPickList
	if err := json.Unmarshal(w.Body.Bytes(), &picks); err != nil {
		t.Fatalf("decode A picks: %v", err)
	}
	if picks.Total != 1 || len(picks.Picks) != 1 || picks.Picks[0].Code != "000001" {
		t.Fatalf("A picks = %+v, want one 000001 pick", picks)
	}
}

func TestScreeningJobsAreScopedPerUser(t *testing.T) {
	database := openUserTestDB(t)
	users := service.NewUserService(database)
	router := newTenantIsolationRouter(t, database, users)

	userA := createTenantTestUser(t, database, users, "screen_a")
	userB := createTenantTestUser(t, database, users, "screen_b")
	tokenA := userTestLogin(t, router, userA.Username, "tenant-pass-123")
	tokenB := userTestLogin(t, router, userB.Username, "tenant-pass-123")

	createJob := func(token, from, to string) model.ScreeningJob {
		w := userTestAdminRequest(t, router, http.MethodPost, "/api/screening/jobs", token, map[string]any{
			"from": from, "to": to,
		})
		if w.Code != http.StatusAccepted {
			t.Fatalf("create screening job %s~%s status=%d body=%s", from, to, w.Code, w.Body.String())
		}
		var job model.ScreeningJob
		if err := json.Unmarshal(w.Body.Bytes(), &job); err != nil {
			t.Fatalf("decode screening job: %v", err)
		}
		return job
	}
	jobA := createJob(tokenA, "2026-12-21", "2026-12-21")
	jobB := createJob(tokenB, "2026-12-22", "2026-12-22")

	listJobs := func(token string) []model.ScreeningJob {
		w := userTestAdminRequest(t, router, http.MethodGet, "/api/screening/jobs", token, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("list screening jobs status=%d body=%s", w.Code, w.Body.String())
		}
		var jobs []model.ScreeningJob
		if err := json.Unmarshal(w.Body.Bytes(), &jobs); err != nil {
			t.Fatalf("decode screening jobs: %v", err)
		}
		return jobs
	}
	if jobs := listJobs(tokenA); len(jobs) != 1 || jobs[0].ID != jobA.ID || jobs[0].From != "2026-12-21" {
		t.Fatalf("A jobs = %+v, want own %+v", jobs, jobA)
	}
	if jobs := listJobs(tokenB); len(jobs) != 1 || jobs[0].ID != jobB.ID || jobs[0].From != "2026-12-22" {
		t.Fatalf("B jobs = %+v, want own %+v", jobs, jobB)
	}

	// Finish A's first job and queue a second one so A's next id (2) does not
	// exist in B's schema, making cross-schema access unambiguous.
	if w := userTestAdminRequest(t, router, http.MethodPost, fmt.Sprintf("/api/screening/jobs/%d/cancel", jobA.ID), tokenA, nil); w.Code != http.StatusOK {
		t.Fatalf("A cancel job status=%d body=%s", w.Code, w.Body.String())
	}
	jobA2 := createJob(tokenA, "2026-12-21", "2026-12-22")
	if w := userTestAdminRequest(t, router, http.MethodGet, fmt.Sprintf("/api/screening/jobs/%d", jobA2.ID), tokenB, nil); w.Code != http.StatusNotFound {
		t.Fatalf("B get A job status=%d body=%s, want 404", w.Code, w.Body.String())
	}
	if w := userTestAdminRequest(t, router, http.MethodPost, fmt.Sprintf("/api/screening/jobs/%d/cancel", jobA2.ID), tokenB, nil); w.Code != http.StatusNotFound {
		t.Fatalf("B cancel A job status=%d body=%s, want 404", w.Code, w.Body.String())
	}
	if w := userTestAdminRequest(t, router, http.MethodGet, fmt.Sprintf("/api/screening/jobs/%d", jobA2.ID), tokenA, nil); w.Code != http.StatusOK {
		t.Fatalf("A get own job status=%d body=%s", w.Code, w.Body.String())
	}
}
