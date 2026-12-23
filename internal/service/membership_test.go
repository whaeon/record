package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/whaeon/record/internal/auth"
	appdb "github.com/whaeon/record/internal/db"
	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/repository"
)

func membershipTestUser(t *testing.T, database interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, users *UserService, prefix, role string) *auth.User {
	t.Helper()
	u, err := users.CreateUser(context.Background(), CreateUserInput{
		Username: fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano()),
		Password: "member-pass-123",
		Name:     prefix,
		Role:     role,
	})
	if err != nil {
		t.Fatalf("create %s: %v", prefix, err)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = database.ExecContext(ctx, `DELETE FROM public.users WHERE id = $1`, u.ID)
		schema := appdb.SchemaName(u.ID)
		if appdb.ValidateSchemaName(schema) == nil {
			_, _ = database.ExecContext(ctx, `DROP SCHEMA IF EXISTS `+appdb.QuoteIdent(schema)+` CASCADE`)
		}
	})
	return u
}

func TestMembershipPlansCheckinLedgerAndAdminOperations(t *testing.T) {
	database := openUserServiceTestDB(t)
	ctx := context.Background()
	users := NewUserService(database)
	ms := NewMembershipService(database)
	admin := membershipTestUser(t, database, users, "mem_admin", auth.RoleAdmin)
	user := membershipTestUser(t, database, users, "mem_user", auth.RoleUser)

	plans, err := ms.ListPlans(ctx)
	if err != nil {
		t.Fatalf("list plans: %v", err)
	}
	if len(plans) != 2 || plans[0].Code != "free" || plans[0].Limits.StrategyLimit != 3 ||
		plans[0].Limits.MonthlyBacktestLimit != 3 || plans[0].Limits.BacktestMaxDays != 30 ||
		plans[0].Limits.TrackingHistoryDays != 20 {
		t.Fatalf("plans = %+v", plans)
	}
	if plans[1].Code != "pro" || plans[1].Limits.StrategyLimit != 20 || plans[1].Limits.MonthlyBacktestLimit != 100 ||
		plans[1].Limits.BacktestMaxDays != 0 || plans[1].Limits.TrackingHistoryDays != 0 {
		t.Fatalf("pro plan = %+v", plans[1])
	}

	me, err := ms.GetMe(ctx, user.ID)
	if err != nil {
		t.Fatalf("get me: %v", err)
	}
	if me.Membership.Active || me.Membership.PlanCode != "free" || me.Limits.StrategyLimit != 3 ||
		me.Usage.Strategies.Limit != 3 || me.Usage.BacktestsThisMonth.Limit != 3 ||
		me.Points.Balance != 0 || me.Checkin.CheckedInToday {
		t.Fatalf("initial membership me = %+v", me)
	}

	first, err := ms.Checkin(ctx, user.ID)
	if err != nil {
		t.Fatalf("first checkin: %v", err)
	}
	if first.AlreadyCheckedIn || first.Reward != 5 || first.Balance != 5 ||
		first.Checkin.CurrentStreak != 1 || !first.Checkin.CheckedInToday {
		t.Fatalf("first checkin = %+v", first)
	}
	second, err := ms.Checkin(ctx, user.ID)
	if err != nil {
		t.Fatalf("second checkin: %v", err)
	}
	if !second.AlreadyCheckedIn || second.Reward != 0 || second.Balance != 5 {
		t.Fatalf("second checkin = %+v", second)
	}
	ledger, err := ms.PointsLedger(ctx, user.ID, 20)
	if err != nil {
		t.Fatalf("ledger: %v", err)
	}
	if ledger.Balance != 5 || len(ledger.Transactions) != 1 ||
		ledger.Transactions[0].Delta != 5 || ledger.Transactions[0].Type != "checkin" {
		t.Fatalf("ledger = %+v", ledger)
	}

	// A six-day prior streak reaches day seven and earns the +20 bonus.
	streakUser := membershipTestUser(t, database, users, "mem_streak", auth.RoleUser)
	yesterday := time.Now().In(marketLocation).AddDate(0, 0, -1).Format("2006-01-02")
	now := nowISO()
	if _, err := database.ExecContext(ctx,
		`INSERT INTO public.checkin_records (user_id, checkin_date, streak, reward, created_at)
		 VALUES ($1, $2, 6, 5, $3)`, streakUser.ID, yesterday, now); err != nil {
		t.Fatalf("insert prior streak: %v", err)
	}
	seventh, err := ms.Checkin(ctx, streakUser.ID)
	if err != nil {
		t.Fatalf("seventh checkin: %v", err)
	}
	if seventh.Reward != 25 || seventh.Balance != 25 || seventh.Checkin.CurrentStreak != 7 || seventh.Checkin.CheckedInToday != true {
		t.Fatalf("seventh checkin = %+v", seventh)
	}

	// Admin points adjustment records reason and refuses negative balance.
	adj, err := ms.AdjustPoints(ctx, admin.ID, user.ID, 100, "测试补偿")
	if err != nil {
		t.Fatalf("adjust points: %v", err)
	}
	if adj.Balance != 105 || adj.Transaction.Delta != 100 || adj.Transaction.Reason != "测试补偿" {
		t.Fatalf("adjust points = %+v", adj)
	}
	if _, err := ms.AdjustPoints(ctx, admin.ID, user.ID, -1000, "超出余额"); !errors.Is(err, ErrInsufficientPoints) {
		t.Fatalf("negative adjust err = %v, want ErrInsufficientPoints", err)
	}
	if _, err := ms.AdjustPoints(ctx, admin.ID, user.ID, 0, "零"); !errors.Is(err, ErrMembershipInvalid) {
		t.Fatalf("zero adjust err = %v, want ErrMembershipInvalid", err)
	}
	ledger, err = ms.AdminPointsLedger(ctx, user.ID, 20)
	if err != nil {
		t.Fatalf("admin ledger: %v", err)
	}
	if ledger.Balance != 105 || len(ledger.Transactions) != 2 || ledger.Transactions[0].Reason != "测试补偿" {
		t.Fatalf("admin ledger = %+v", ledger)
	}

	// Membership grant, extension and revoke.
	granted, err := ms.GrantMembership(ctx, admin.ID, user.ID, "pro", 30, false, "客服开通")
	if err != nil {
		t.Fatalf("grant membership: %v", err)
	}
	if !granted.Active || granted.PlanCode != "pro" || granted.PlanName != "专业版" || !granted.IsPaid {
		t.Fatalf("granted = %+v", granted)
	}
	firstExpiry, _ := time.Parse(time.RFC3339, granted.ExpiresAt)
	if d := time.Until(firstExpiry); d < 29*24*time.Hour || d > 31*24*time.Hour {
		t.Fatalf("granted expiry %s unexpectedly far (remaining %s)", granted.ExpiresAt, d)
	}
	extended, err := ms.GrantMembership(ctx, admin.ID, user.ID, "pro", 30, true, "续期")
	if err != nil {
		t.Fatalf("extend membership: %v", err)
	}
	secondExpiry, _ := time.Parse(time.RFC3339, extended.ExpiresAt)
	if !extended.Active || secondExpiry.Sub(firstExpiry) < 29*24*time.Hour || secondExpiry.Sub(firstExpiry) > 31*24*time.Hour {
		t.Fatalf("extended expiry %s vs %s", extended.ExpiresAt, granted.ExpiresAt)
	}
	me, err = ms.GetMe(ctx, user.ID)
	if err != nil {
		t.Fatalf("me after grant: %v", err)
	}
	if !me.Membership.Active || me.Membership.PlanCode != "pro" || me.Limits.StrategyLimit != 20 || me.Limits.BacktestMaxDays != 0 {
		t.Fatalf("me after grant = %+v", me)
	}
	revoked, err := ms.RevokeMembership(ctx, admin.ID, user.ID, "测试撤销")
	if err != nil {
		t.Fatalf("revoke membership: %v", err)
	}
	if revoked.Active || revoked.PlanCode != "free" || revoked.Expired {
		t.Fatalf("revoked = %+v", revoked)
	}
	me, err = ms.GetMe(ctx, user.ID)
	if err != nil {
		t.Fatalf("me after revoke: %v", err)
	}
	if me.Membership.Active || me.Limits.StrategyLimit != 3 {
		t.Fatalf("me after revoke = %+v", me)
	}
	if _, err := ms.GrantMembership(ctx, admin.ID, user.ID, "free", 30, false, "不能开通免费版"); !errors.Is(err, ErrMembershipInvalid) {
		t.Fatalf("grant free err = %v, want ErrMembershipInvalid", err)
	}
	if _, err := ms.GrantMembership(ctx, admin.ID, user.ID, "pro", 30, false, ""); !errors.Is(err, ErrMembershipInvalid) {
		t.Fatalf("grant without reason err = %v, want ErrMembershipInvalid", err)
	}
	var auditCount int
	if err := database.QueryRowContext(ctx,
		`SELECT count(*) FROM public.membership_audit WHERE user_id = $1`, user.ID).Scan(&auditCount); err != nil {
		t.Fatalf("count audit: %v", err)
	}
	if auditCount != 3 {
		t.Fatalf("membership audit count = %d, want 3", auditCount)
	}
}

func TestMembershipExpiredIsFreeAndQuotasEnforced(t *testing.T) {
	database := openUserServiceTestDB(t)
	ctx := context.Background()
	users := NewUserService(database)
	ms := NewMembershipService(database)
	user := membershipTestUser(t, database, users, "mem_quota", auth.RoleUser)

	// Expired active row is reported as free with expired flag.
	past := time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339)
	if _, err := database.ExecContext(ctx,
		`INSERT INTO public.user_memberships (user_id, plan_code, status, started_at, expires_at, source, updated_at)
		 VALUES ($1, 'pro', 'active', $2, $3, 'admin', $2)`,
		user.ID, time.Now().UTC().Add(-48*time.Hour).Format(time.RFC3339), past); err != nil {
		t.Fatalf("insert expired membership: %v", err)
	}
	me, err := ms.GetMe(ctx, user.ID)
	if err != nil {
		t.Fatalf("get expired me: %v", err)
	}
	if me.Membership.Active || !me.Membership.Expired || me.Membership.PlanCode != "free" || me.Limits.StrategyLimit != 3 {
		t.Fatalf("expired me = %+v", me)
	}

	// Strategy quota: free user can create 3 strategies, the 4th is rejected.
	strategies := repository.NewStrategyRepository(database)
	svc := New(strategies, nil, nil, nil, nil, nil, nil, nil)
	svc.SetMembership(ms)
	ir := model.StrategyIR{
		Version: model.IRVersion, Logic: "and",
		Conditions: []model.StrategyCondition{{Field: model.FieldIsST, Op: "eq", Value: false}},
	}
	userCtx := auth.ContextWithUser(ctx, user)
	userCtx = auth.ContextWithUserID(userCtx, user.ID)
	err = withUserSchemaConn(userCtx, database, user.ID, func(ctx context.Context) error {
		for i := 1; i <= 3; i++ {
			if _, err := svc.CreateStrategy(ctx, fmt.Sprintf("配额策略%d", i), "正文", model.DefaultStrategyParams(), &ir); err != nil {
				return fmt.Errorf("create strategy %d: %w", i, err)
			}
		}
		_, err := svc.CreateStrategy(ctx, "配额策略4", "正文", model.DefaultStrategyParams(), &ir)
		var qerr *QuotaError
		if !errors.As(err, &qerr) || qerr.Feature != "strategies" || qerr.Limit != 3 || qerr.Used != 3 {
			return fmt.Errorf("4th strategy err = %v, want QuotaError strategies", err)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("strategy quota check: %v", err)
	}

	// Backtest date range is capped at 30 trading days for free plan.
	var rangeErr *MembershipRequiredError
	if err := ms.CheckBacktestQuota(ctx, user.ID, "2026-01-01", "2026-12-31"); !errors.As(err, &rangeErr) ||
		rangeErr.Feature != "backtest_range" || rangeErr.Limit != 30 {
		t.Fatalf("backtest range err = %v, want MembershipRequiredError backtest_range", err)
	}

	// Three non-failed/non-cancelled runs in the current Beijing month hit the monthly quota.
	now := time.Now().UTC().Format(time.RFC3339)
	table, err := userSchemaTable(user.ID, "backtest_runs")
	if err != nil {
		t.Fatalf("backtest table: %v", err)
	}
	for i := 0; i < 3; i++ {
		if _, err := database.ExecContext(ctx,
			`INSERT INTO `+table+`
			 (strategy_id, strategy_name, from_date, to_date, status, created_at)
			 VALUES (1, 'quota', '2026-12-01', '2026-12-21', 'success', $1)`, now); err != nil {
			t.Fatalf("insert backtest run %d: %v", i, err)
		}
	}
	var qerr *QuotaError
	if err := ms.CheckBacktestQuota(ctx, user.ID, "2026-12-21", "2026-12-21"); !errors.As(err, &qerr) ||
		qerr.Feature != "backtests_monthly" || qerr.Limit != 3 || qerr.Used != 3 {
		t.Fatalf("backtest monthly err = %v, want QuotaError backtests_monthly", err)
	}
	// Failed/cancelled runs do not consume quota.
	if _, err := database.ExecContext(ctx,
		`INSERT INTO `+table+`
		 (strategy_id, strategy_name, from_date, to_date, status, created_at)
		 VALUES (1, 'failed', '2026-12-01', '2026-12-21', 'failed', $1),
		        (1, 'cancelled', '2026-12-01', '2026-12-21', 'cancelled', $1)`, now); err != nil {
		t.Fatalf("insert failed runs: %v", err)
	}
	if err := ms.CheckBacktestQuota(ctx, user.ID, "2026-12-21", "2026-12-21"); !errors.As(err, &qerr) || qerr.Used != 3 {
		t.Fatalf("failed/cancelled should not count: err=%v", err)
	}

	// Tracking range: free plan sees the latest 20 ledger dates only.
	created := make([]string, 0, 25)
	for day := 1; day <= 25; day++ {
		date := fmt.Sprintf("2037-01-%02d", day)
		created = append(created, date)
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
	if err := ms.CheckTrackingDate(ctx, user.ID, "2037-01-05"); !errors.As(err, &rangeErr) || rangeErr.Feature != "tracking_history" {
		t.Fatalf("old tracking date err = %v, want MembershipRequiredError tracking_history", err)
	}
	if err := ms.CheckTrackingDate(ctx, user.ID, "2037-01-06"); err != nil {
		t.Fatalf("cutoff tracking date should be allowed: %v", err)
	}
	from, err := ms.ApplyTrackingRange(ctx, user.ID, "")
	if err != nil || from != "2037-01-06" {
		t.Fatalf("apply empty range = %q, %v; want 2037-01-06", from, err)
	}
	if _, err := ms.ApplyTrackingRange(ctx, user.ID, "2037-01-05"); !errors.As(err, &rangeErr) {
		t.Fatalf("explicit old range err = %v, want MembershipRequiredError", err)
	}
	// Granted pro membership lifts tracking and strategy/backtest limits.
	if _, err := ms.GrantMembership(ctx, user.ID, user.ID, "pro", 30, false, "测试会员"); err != nil {
		t.Fatalf("grant pro for quota: %v", err)
	}
	if err := ms.CheckTrackingDate(ctx, user.ID, "2037-01-01"); err != nil {
		t.Fatalf("pro tracking should allow old date: %v", err)
	}
	if err := ms.CheckStrategyQuota(ctx, user.ID); err != nil {
		t.Fatalf("pro strategy quota should not reject over 3 existing? got %v", err)
	}
}
