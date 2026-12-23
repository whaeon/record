package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/whaeon/record/internal/auth"
	appdb "github.com/whaeon/record/internal/db"
	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/repository"
	"github.com/whaeon/record/internal/service"
)

func newMembershipTestRouter(t *testing.T, database *sql.DB, users *service.UserService) (*gin.Engine, *service.MembershipService) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	authn := auth.NewCookie(database, []byte("membership-http-test-secret"))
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
	ms := service.NewMembershipService(database)
	svc.SetMembership(ms)
	backtestSvc.SetMembership(ms)
	h := New(svc, users)
	h.SetMembershipService(ms)
	r := gin.New()
	h.RegisterPublic(r, authn)
	h.Register(r, auth.Middleware(authn), appdb.WithUserSchema(database))
	return r, ms
}

func createMembershipHTTPUser(t *testing.T, database *sql.DB, users *service.UserService, prefix, role string) *auth.User {
	t.Helper()
	u, err := users.CreateUser(context.Background(), service.CreateUserInput{
		Username: fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano()),
		Password: "membership-pass-123",
		Name:     prefix,
		Role:     role,
	})
	if err != nil {
		t.Fatalf("create %s: %v", prefix, err)
	}
	t.Cleanup(func() { cleanupTestUser(database, u.ID) })
	return u
}

func insertMembershipHTTPFutureLedger(t *testing.T, database *sql.DB) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().Format(time.RFC3339)
	for day := 1; day <= 25; day++ {
		date := fmt.Sprintf("2037-01-%02d", day)
		if _, err := database.ExecContext(ctx,
			`INSERT INTO datasource.dataset_days (dataset, date, status, rows, fetched_at, last_attempt_at)
			 VALUES ('daily_bars', $1, 'success', 1, $2, $2)
			 ON CONFLICT (dataset, date) DO UPDATE
			 SET status = 'success', rows = GREATEST(datasource.dataset_days.rows, 1),
			     fetched_at = EXCLUDED.fetched_at, last_attempt_at = EXCLUDED.last_attempt_at`, date, now); err != nil {
			t.Fatalf("insert dataset_days %s: %v", date, err)
		}
	}
	t.Cleanup(func() {
		_, _ = database.ExecContext(context.Background(),
			`DELETE FROM datasource.dataset_days WHERE dataset = 'daily_bars' AND date >= '2037-01-01' AND date <= '2037-01-25'`)
	})
}

func TestMembershipHTTPFlowAndQuotas(t *testing.T) {
	database := openUserTestDB(t)
	users := service.NewUserService(database)
	router, _ := newMembershipTestRouter(t, database, users)
	admin := createMembershipHTTPUser(t, database, users, "mem_http_admin", auth.RoleAdmin)
	user := createMembershipHTTPUser(t, database, users, "mem_http_user", auth.RoleUser)
	adminToken := userTestLogin(t, router, admin.Username, "membership-pass-123")
	userToken := userTestLogin(t, router, user.Username, "membership-pass-123")

	// Public plans and authenticated me/checkin/ledger.
	w := userTestAdminRequest(t, router, http.MethodGet, "/api/membership/plans", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("plans status=%d body=%s", w.Code, w.Body.String())
	}
	var plans []service.MembershipPlan
	if err := json.Unmarshal(w.Body.Bytes(), &plans); err != nil || len(plans) != 2 {
		t.Fatalf("plans decode err=%v body=%s", err, w.Body.String())
	}
	if w := userTestAdminRequest(t, router, http.MethodGet, "/api/membership/me", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauth membership me status=%d body=%s", w.Code, w.Body.String())
	}
	w = userTestAdminRequest(t, router, http.MethodGet, "/api/membership/me", userToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("membership me status=%d body=%s", w.Code, w.Body.String())
	}
	var me service.MembershipMe
	if err := json.Unmarshal(w.Body.Bytes(), &me); err != nil {
		t.Fatalf("decode me: %v", err)
	}
	if me.Membership.Active || me.Membership.PlanCode != "free" || me.Limits.StrategyLimit != 3 ||
		me.Usage.Strategies.Limit != 3 || me.Usage.BacktestsThisMonth.Limit != 3 ||
		me.Points.Balance != 0 || me.Checkin.CheckedInToday {
		t.Fatalf("initial me = %+v", me)
	}
	w = userTestAdminRequest(t, router, http.MethodPost, "/api/membership/checkin", userToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("checkin status=%d body=%s", w.Code, w.Body.String())
	}
	var checkin service.CheckinResult
	if err := json.Unmarshal(w.Body.Bytes(), &checkin); err != nil {
		t.Fatalf("decode checkin: %v", err)
	}
	if checkin.AlreadyCheckedIn || checkin.Reward != 5 || checkin.Balance != 5 {
		t.Fatalf("checkin = %+v", checkin)
	}
	w = userTestAdminRequest(t, router, http.MethodPost, "/api/membership/checkin", userToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("repeat checkin status=%d body=%s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &checkin); err != nil || !checkin.AlreadyCheckedIn || checkin.Balance != 5 {
		t.Fatalf("repeat checkin = %+v err=%v", checkin, err)
	}
	w = userTestAdminRequest(t, router, http.MethodGet, "/api/membership/points/ledger?limit=10", userToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("ledger status=%d body=%s", w.Code, w.Body.String())
	}
	var ledger service.PointsLedger
	if err := json.Unmarshal(w.Body.Bytes(), &ledger); err != nil || ledger.Balance != 5 || len(ledger.Transactions) != 1 {
		t.Fatalf("ledger = %+v err=%v", ledger, err)
	}

	// Normal users cannot call admin membership/points routes.
	if w := userTestAdminRequest(t, router, http.MethodPost,
		fmt.Sprintf("/api/admin/users/%d/points", user.ID), userToken,
		map[string]any{"delta": 10, "reason": "越权"}); w.Code != http.StatusForbidden {
		t.Fatalf("normal user admin points status=%d body=%s", w.Code, w.Body.String())
	}

	// Admin grant, points adjust, list summary and revoke.
	w = userTestAdminRequest(t, router, http.MethodPost,
		fmt.Sprintf("/api/admin/users/%d/membership/grant", user.ID), adminToken,
		map[string]any{"plan_code": "pro", "duration_days": 30, "reason": "客服开通"})
	if w.Code != http.StatusOK {
		t.Fatalf("admin grant status=%d body=%s", w.Code, w.Body.String())
	}
	var status service.MembershipStatus
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil || !status.Active || status.PlanCode != "pro" {
		t.Fatalf("grant status = %+v err=%v", status, err)
	}
	w = userTestAdminRequest(t, router, http.MethodPost,
		fmt.Sprintf("/api/admin/users/%d/points", user.ID), adminToken,
		map[string]any{"delta": 100, "reason": "活动赠送"})
	if w.Code != http.StatusOK {
		t.Fatalf("admin points status=%d body=%s", w.Code, w.Body.String())
	}
	var adj service.PointsAdjustment
	if err := json.Unmarshal(w.Body.Bytes(), &adj); err != nil || adj.Balance != 105 || adj.Transaction.Reason != "活动赠送" {
		t.Fatalf("admin points = %+v err=%v", adj, err)
	}
	w = userTestAdminRequest(t, router, http.MethodGet,
		fmt.Sprintf("/api/admin/users/%d/points/ledger?limit=10", user.ID), adminToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("admin ledger status=%d body=%s", w.Code, w.Body.String())
	}
	ledger = service.PointsLedger{}
	if err := json.Unmarshal(w.Body.Bytes(), &ledger); err != nil || ledger.Balance != 105 || len(ledger.Transactions) != 2 ||
		ledger.Transactions[0].Reason != "活动赠送" {
		t.Fatalf("admin ledger = %+v err=%v", ledger, err)
	}
	w = userTestAdminRequest(t, router, http.MethodGet, "/api/admin/users?q="+user.Username, adminToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("admin users status=%d body=%s", w.Code, w.Body.String())
	}
	var summaries []service.UserSummary
	if err := json.Unmarshal(w.Body.Bytes(), &summaries); err != nil || len(summaries) != 1 {
		t.Fatalf("admin users decode err=%v body=%s", err, w.Body.String())
	}
	if summaries[0].MembershipPlan != "pro" || !summaries[0].MembershipActive || summaries[0].PointsBalance != 105 {
		t.Fatalf("admin user summary = %+v", summaries[0])
	}
	w = userTestAdminRequest(t, router, http.MethodPost,
		fmt.Sprintf("/api/admin/users/%d/membership/revoke", user.ID), adminToken,
		map[string]any{"reason": "测试撤销"})
	if w.Code != http.StatusOK {
		t.Fatalf("admin revoke status=%d body=%s", w.Code, w.Body.String())
	}
	w = userTestAdminRequest(t, router, http.MethodGet, "/api/membership/me", userToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("me after revoke status=%d body=%s", w.Code, w.Body.String())
	}
	me = service.MembershipMe{}
	if err := json.Unmarshal(w.Body.Bytes(), &me); err != nil || me.Membership.Active || me.Limits.StrategyLimit != 3 {
		t.Fatalf("me after revoke = %+v err=%v", me, err)
	}

	// Strategy count quota: 3 free strategies allowed, the 4th is rejected.
	var first model.Strategy
	for i := 1; i <= 3; i++ {
		w = userTestAdminRequest(t, router, http.MethodPost, "/api/strategies", userToken,
			tenantStrategyBody(fmt.Sprintf("会员测试策略%d", i)))
		if w.Code != http.StatusOK {
			t.Fatalf("create strategy %d status=%d body=%s", i, w.Code, w.Body.String())
		}
		if i == 1 {
			if err := json.Unmarshal(w.Body.Bytes(), &first); err != nil {
				t.Fatalf("decode first strategy: %v", err)
			}
		}
	}
	w = userTestAdminRequest(t, router, http.MethodPost, "/api/strategies", userToken, tenantStrategyBody("会员测试策略4"))
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"code":"quota_exceeded"`) ||
		!strings.Contains(w.Body.String(), `"feature":"strategies"`) {
		t.Fatalf("4th strategy status=%d body=%s", w.Code, w.Body.String())
	}

	// Backtest range beyond 30 trading days requires membership.
	w = userTestAdminRequest(t, router, http.MethodPost, "/api/backtests", userToken, map[string]any{
		"strategy_id": first.ID, "from": "2026-01-01", "to": "2026-12-31", "config": map[string]any{},
	})
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"code":"membership_required"`) ||
		!strings.Contains(w.Body.String(), `"feature":"backtest_range"`) {
		t.Fatalf("long backtest status=%d body=%s", w.Code, w.Body.String())
	}

	// Monthly backtest count: three successful runs use the free quota.
	schema := appdb.QuoteIdent(appdb.SchemaName(user.ID))
	now := time.Now().UTC().Format(time.RFC3339)
	for i := 0; i < 3; i++ {
		if _, err := database.ExecContext(context.Background(),
			`INSERT INTO `+schema+`.backtest_runs
			 (strategy_id, strategy_name, from_date, to_date, status, created_at)
			 VALUES ($1, 'quota', '2026-12-01', '2026-12-21', 'success', $2)`, first.ID, now); err != nil {
			t.Fatalf("insert backtest run %d: %v", i, err)
		}
	}
	w = userTestAdminRequest(t, router, http.MethodPost, "/api/backtests", userToken, map[string]any{
		"strategy_id": first.ID, "from": "2026-12-21", "to": "2026-12-21", "config": map[string]any{},
	})
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"code":"quota_exceeded"`) ||
		!strings.Contains(w.Body.String(), `"feature":"backtests_monthly"`) {
		t.Fatalf("monthly backtest status=%d body=%s", w.Code, w.Body.String())
	}

	// Tracking free range: last 20 ledger dates; older explicit date rejected.
	insertMembershipHTTPFutureLedger(t, database)
	w = userTestAdminRequest(t, router, http.MethodGet,
		fmt.Sprintf("/api/strategies/%d/pick-days?from=2037-01-05", first.ID), userToken, nil)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"code":"membership_required"`) ||
		!strings.Contains(w.Body.String(), `"feature":"tracking_history"`) {
		t.Fatalf("old pick-days status=%d body=%s", w.Code, w.Body.String())
	}
	w = userTestAdminRequest(t, router, http.MethodGet,
		fmt.Sprintf("/api/strategies/%d/picks?date=2037-01-05", first.ID), userToken, nil)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"code":"membership_required"`) {
		t.Fatalf("old picks status=%d body=%s", w.Code, w.Body.String())
	}
	w = userTestAdminRequest(t, router, http.MethodPost, "/api/screening/jobs", userToken, map[string]any{
		"from": "2037-01-05", "to": "2037-01-25", "strategy_ids": []int64{first.ID},
	})
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"code":"membership_required"`) {
		t.Fatalf("old screening job status=%d body=%s", w.Code, w.Body.String())
	}
	w = userTestAdminRequest(t, router, http.MethodPost,
		fmt.Sprintf("/api/strategies/%d/auto", first.ID), userToken, map[string]any{"date": "2037-01-05"})
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"code":"membership_required"`) {
		t.Fatalf("old auto status=%d body=%s", w.Code, w.Body.String())
	}
}
