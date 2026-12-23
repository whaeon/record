package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/whaeon/record/internal/auth"
	appdb "github.com/whaeon/record/internal/db"
)

var (
	ErrMembershipInvalid  = errors.New("invalid membership request")
	ErrQuotaExceeded      = errors.New("quota exceeded")
	ErrMembershipRequired = errors.New("membership required")
	ErrInsufficientPoints = errors.New("insufficient points")
)

// QuotaError describes a count quota rejection with enough context for the API
// and for the client to route the user to the membership center.
type QuotaError struct {
	Feature  string
	PlanCode string
	Limit    int
	Used     int
}

func (e *QuotaError) Error() string {
	return fmt.Sprintf("%s quota exceeded for plan %s (limit %d)", e.Feature, e.PlanCode, e.Limit)
}

func (e *QuotaError) Unwrap() error { return ErrQuotaExceeded }

// MembershipRequiredError describes a feature/range gated to paid members.
type MembershipRequiredError struct {
	Feature  string
	PlanCode string
	Limit    int
}

func (e *MembershipRequiredError) Error() string {
	return fmt.Sprintf("%s requires membership (plan %s limit %d)", e.Feature, e.PlanCode, e.Limit)
}

func (e *MembershipRequiredError) Unwrap() error { return ErrMembershipRequired }

type MembershipLimits struct {
	StrategyLimit        int `json:"strategy_limit"`         // 0 = unlimited
	MonthlyBacktestLimit int `json:"monthly_backtest_limit"` // 0 = unlimited
	BacktestMaxDays      int `json:"backtest_max_days"`      // trading days, 0 = unlimited
	TrackingHistoryDays  int `json:"tracking_history_days"`  // trading days, 0 = unlimited
}

type MembershipPlan struct {
	Code      string           `json:"code"`
	Name      string           `json:"name"`
	IsPaid    bool             `json:"is_paid"`
	SortOrder int              `json:"sort_order"`
	Limits    MembershipLimits `json:"limits"`
}

type MembershipStatus struct {
	Active    bool   `json:"active"`
	PlanCode  string `json:"plan_code"`
	PlanName  string `json:"plan_name"`
	IsPaid    bool   `json:"is_paid"`
	StartedAt string `json:"started_at"`
	ExpiresAt string `json:"expires_at"`
	Expired   bool   `json:"expired"`
	Source    string `json:"source"`
}

type MembershipQuota struct {
	Used      int `json:"used"`
	Limit     int `json:"limit"`     // 0 = unlimited
	Remaining int `json:"remaining"` // -1 = unlimited
}

type MembershipUsage struct {
	Strategies           MembershipQuota `json:"strategies"`
	BacktestsThisMonth   MembershipQuota `json:"backtests_this_month"`
	BacktestMonth        string          `json:"backtest_month"`
	TrackingHistoryDays  int             `json:"tracking_history_days"`
	TrackingEarliestDate string          `json:"tracking_earliest_date"`
	TrackingUnlimited    bool            `json:"tracking_unlimited"`
}

type MembershipPoints struct {
	Balance int `json:"balance"`
}

type CheckinStatus struct {
	CheckedInToday  bool   `json:"checked_in_today"`
	CurrentStreak   int    `json:"current_streak"`
	NextStreak      int    `json:"next_streak"`
	NextReward      int    `json:"next_reward"`
	LastCheckinDate string `json:"last_checkin_date"`
}

type MembershipMe struct {
	Membership MembershipStatus `json:"membership"`
	Limits     MembershipLimits `json:"limits"`
	Usage      MembershipUsage  `json:"usage"`
	Points     MembershipPoints `json:"points"`
	Checkin    CheckinStatus    `json:"checkin"`
}

type CheckinResult struct {
	Checkin          CheckinStatus `json:"checkin"`
	Reward           int           `json:"reward"`
	Balance          int           `json:"balance"`
	AlreadyCheckedIn bool          `json:"already_checked_in"`
}

type PointTransaction struct {
	ID           int64  `json:"id"`
	Delta        int    `json:"delta"`
	BalanceAfter int    `json:"balance_after"`
	Type         string `json:"type"`
	Reason       string `json:"reason"`
	RefType      string `json:"ref_type,omitempty"`
	RefID        string `json:"ref_id,omitempty"`
	CreatedAt    string `json:"created_at"`
}

type PointsLedger struct {
	Balance      int                `json:"balance"`
	Transactions []PointTransaction `json:"transactions"`
}

type PointsAdjustment struct {
	Balance     int              `json:"balance"`
	Transaction PointTransaction `json:"transaction"`
}

type MembershipService struct {
	db *sql.DB
}

func NewMembershipService(database *sql.DB) *MembershipService {
	return &MembershipService{db: database}
}

type resolvedMembership struct {
	Status  MembershipStatus
	Limits  MembershipLimits
	IsAdmin bool
}

func (s *MembershipService) withTx(ctx context.Context, fn func(*sql.Tx) error) error {
	var tx *sql.Tx
	var err error
	if conn := appdb.ConnFromContext(ctx); conn != nil {
		tx, err = conn.BeginTx(ctx, nil)
	} else {
		tx, err = s.db.BeginTx(ctx, nil)
	}
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func userSchemaTable(userID int64, table string) (string, error) {
	schema := appdb.SchemaName(userID)
	if err := appdb.ValidateSchemaName(schema); err != nil {
		return "", err
	}
	return appdb.QuoteIdent(schema) + "." + appdb.QuoteIdent(table), nil
}

func scanPlan(scanner interface{ Scan(...any) error }) (*MembershipPlan, error) {
	var p MembershipPlan
	err := scanner.Scan(
		&p.Code, &p.Name, &p.IsPaid,
		&p.Limits.StrategyLimit, &p.Limits.MonthlyBacktestLimit,
		&p.Limits.BacktestMaxDays, &p.Limits.TrackingHistoryDays,
		&p.SortOrder,
	)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (s *MembershipService) ListPlans(ctx context.Context) ([]MembershipPlan, error) {
	if s == nil || s.db == nil {
		return nil, ErrMembershipInvalid
	}
	rows, err := userQ(ctx, s.db).QueryContext(ctx,
		`SELECT code, name, is_paid, strategy_limit, monthly_backtest_limit,
		        backtest_max_days, tracking_history_days, sort_order
		 FROM public.membership_plans ORDER BY sort_order ASC, code ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MembershipPlan, 0, 4)
	for rows.Next() {
		p, serr := scanPlan(rows)
		if serr != nil {
			return nil, serr
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (s *MembershipService) freePlan(ctx context.Context) (*MembershipPlan, error) {
	p, err := scanPlan(userQ(ctx, s.db).QueryRowContext(ctx,
		`SELECT code, name, is_paid, strategy_limit, monthly_backtest_limit,
		        backtest_max_days, tracking_history_days, sort_order
		 FROM public.membership_plans WHERE code = 'free'`))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: free plan is not configured", ErrMembershipInvalid)
	}
	return p, err
}

func parseRFC3339(value string) (time.Time, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func (s *MembershipService) resolve(ctx context.Context, userID int64) (*resolvedMembership, error) {
	if s == nil || s.db == nil || userID <= 0 {
		return nil, ErrUserNotFound
	}
	var role string
	err := userQ(ctx, s.db).QueryRowContext(ctx,
		`SELECT role FROM public.users WHERE id = $1`, userID).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	if role == auth.RoleAdmin {
		return &resolvedMembership{
			Status: MembershipStatus{
				Active: true, PlanCode: "pro", PlanName: "专业版", IsPaid: true, Source: "admin",
			},
			Limits:  MembershipLimits{},
			IsAdmin: true,
		}, nil
	}
	free, err := s.freePlan(ctx)
	if err != nil {
		return nil, err
	}
	freeAccess := &resolvedMembership{
		Status: MembershipStatus{
			Active: false, PlanCode: free.Code, PlanName: free.Name, IsPaid: false,
		},
		Limits: free.Limits,
	}
	var planCode, status, startedAt, expiresAt, source string
	var planName string
	var isPaid bool
	var limits MembershipLimits
	err = userQ(ctx, s.db).QueryRowContext(ctx,
		`SELECT m.plan_code, m.status, m.started_at, m.expires_at, m.source,
		        COALESCE(p.name, m.plan_code), COALESCE(p.is_paid, FALSE),
		        COALESCE(p.strategy_limit, 0), COALESCE(p.monthly_backtest_limit, 0),
		        COALESCE(p.backtest_max_days, 0), COALESCE(p.tracking_history_days, 0)
		 FROM public.user_memberships m
		 LEFT JOIN public.membership_plans p ON p.code = m.plan_code
		 WHERE m.user_id = $1`, userID,
	).Scan(&planCode, &status, &startedAt, &expiresAt, &source,
		&planName, &isPaid, &limits.StrategyLimit, &limits.MonthlyBacktestLimit,
		&limits.BacktestMaxDays, &limits.TrackingHistoryDays)
	if errors.Is(err, sql.ErrNoRows) {
		return freeAccess, nil
	}
	if err != nil {
		return nil, err
	}
	exp, hasExp := parseRFC3339(expiresAt)
	now := time.Now()
	active := status == "active" && hasExp && now.Before(exp)
	if !active {
		expired := status == "active" && hasExp && !now.Before(exp)
		freeAccess.Status.StartedAt = startedAt
		freeAccess.Status.ExpiresAt = expiresAt
		freeAccess.Status.Source = source
		freeAccess.Status.Expired = expired
		return freeAccess, nil
	}
	return &resolvedMembership{
		Status: MembershipStatus{
			Active: true, PlanCode: planCode, PlanName: planName, IsPaid: isPaid,
			StartedAt: startedAt, ExpiresAt: expiresAt, Source: source,
		},
		Limits: limits,
	}, nil
}

func quotaRemaining(used, limit int) int {
	if limit <= 0 {
		return -1
	}
	rem := limit - used
	if rem < 0 {
		return 0
	}
	return rem
}

// MonthRange returns the current Beijing natural month bounds in UTC RFC3339.
func MonthRange(now time.Time) (start, end, month string) {
	local := now.In(marketLocation)
	startTime := time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, marketLocation)
	endTime := startTime.AddDate(0, 1, 0)
	return startTime.UTC().Format(time.RFC3339), endTime.UTC().Format(time.RFC3339), local.Format("2006-01")
}

func (s *MembershipService) countStrategies(ctx context.Context, userID int64) (int, error) {
	table, err := userSchemaTable(userID, "strategies")
	if err != nil {
		return 0, err
	}
	var n int
	err = userQ(ctx, s.db).QueryRowContext(ctx, `SELECT count(*) FROM `+table).Scan(&n)
	return n, err
}

func (s *MembershipService) countBacktestsThisMonth(ctx context.Context, userID int64, now time.Time) (int, string, error) {
	start, end, month := MonthRange(now)
	table, err := userSchemaTable(userID, "backtest_runs")
	if err != nil {
		return 0, month, err
	}
	var n int
	err = userQ(ctx, s.db).QueryRowContext(ctx,
		`SELECT count(*) FROM `+table+`
		 WHERE created_at >= $1 AND created_at < $2
		   AND status NOT IN ('failed', 'cancelled')`, start, end).Scan(&n)
	return n, month, err
}

// trackingCutoff returns the earliest date a free user may view/track. An
// empty cutoff means no restriction (unlimited or no ledger data yet).
func (s *MembershipService) trackingCutoff(ctx context.Context, historyDays int) (string, error) {
	if historyDays <= 0 {
		return "", nil
	}
	rows, err := userQ(ctx, s.db).QueryContext(ctx,
		`SELECT date FROM datasource.dataset_days
		 WHERE dataset = 'daily_bars' AND status = 'success' AND rows > 0
		 ORDER BY date DESC LIMIT $1`, historyDays)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "42P01" {
			return "", nil
		}
		return "", err
	}
	defer rows.Close()
	cutoff := ""
	for rows.Next() {
		var date string
		if err := rows.Scan(&date); err != nil {
			return "", err
		}
		cutoff = date
	}
	return cutoff, rows.Err()
}

func (s *MembershipService) checkinStatus(ctx context.Context, userID int64) (CheckinStatus, error) {
	status := CheckinStatus{}
	today := time.Now().In(marketLocation).Format("2006-01-02")
	yesterday := time.Now().In(marketLocation).AddDate(0, 0, -1).Format("2006-01-02")
	var date string
	var streak int
	err := userQ(ctx, s.db).QueryRowContext(ctx,
		`SELECT checkin_date, streak FROM public.checkin_records
		 WHERE user_id = $1 ORDER BY checkin_date DESC LIMIT 1`, userID,
	).Scan(&date, &streak)
	if errors.Is(err, sql.ErrNoRows) {
		status.NextStreak = 1
		status.NextReward = checkinReward(1)
		return status, nil
	}
	if err != nil {
		return status, err
	}
	status.LastCheckinDate = date
	switch {
	case date == today:
		status.CheckedInToday = true
		status.CurrentStreak = streak
		status.NextStreak = streak + 1
		status.NextReward = checkinReward(streak + 1)
	case date == yesterday:
		status.CurrentStreak = streak
		status.NextStreak = streak + 1
		status.NextReward = checkinReward(streak + 1)
	default:
		status.CurrentStreak = 0
		status.NextStreak = 1
		status.NextReward = checkinReward(1)
	}
	return status, nil
}

func checkinReward(streak int) int {
	reward := 5
	if streak > 0 && streak%7 == 0 {
		reward += 20
	}
	return reward
}

func (s *MembershipService) pointsBalance(ctx context.Context, userID int64) (int, error) {
	var balance int
	err := userQ(ctx, s.db).QueryRowContext(ctx,
		`SELECT balance FROM public.points_accounts WHERE user_id = $1`, userID,
	).Scan(&balance)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return balance, err
}

func (s *MembershipService) GetMe(ctx context.Context, userID int64) (*MembershipMe, error) {
	resolved, err := s.resolve(ctx, userID)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	strategyCount, err := s.countStrategies(ctx, userID)
	if err != nil {
		return nil, err
	}
	backtestCount, month, err := s.countBacktestsThisMonth(ctx, userID, now)
	if err != nil {
		return nil, err
	}
	cutoff, err := s.trackingCutoff(ctx, resolved.Limits.TrackingHistoryDays)
	if err != nil {
		return nil, err
	}
	balance, err := s.pointsBalance(ctx, userID)
	if err != nil {
		return nil, err
	}
	checkin, err := s.checkinStatus(ctx, userID)
	if err != nil {
		return nil, err
	}
	return &MembershipMe{
		Membership: resolved.Status,
		Limits:     resolved.Limits,
		Usage: MembershipUsage{
			Strategies: MembershipQuota{
				Used:      strategyCount,
				Limit:     resolved.Limits.StrategyLimit,
				Remaining: quotaRemaining(strategyCount, resolved.Limits.StrategyLimit),
			},
			BacktestsThisMonth: MembershipQuota{
				Used:      backtestCount,
				Limit:     resolved.Limits.MonthlyBacktestLimit,
				Remaining: quotaRemaining(backtestCount, resolved.Limits.MonthlyBacktestLimit),
			},
			BacktestMonth:        month,
			TrackingHistoryDays:  resolved.Limits.TrackingHistoryDays,
			TrackingEarliestDate: cutoff,
			TrackingUnlimited:    resolved.Limits.TrackingHistoryDays <= 0,
		},
		Points:  MembershipPoints{Balance: balance},
		Checkin: checkin,
	}, nil
}

func (s *MembershipService) ensurePointsAccount(ctx context.Context, tx *sql.Tx, userID int64, now string) error {
	_, err := tx.ExecContext(ctx,
		`INSERT INTO public.points_accounts (user_id, balance, total_earned, total_spent, updated_at)
		 VALUES ($1, 0, 0, 0, $2)
		 ON CONFLICT (user_id) DO NOTHING`, userID, now)
	return err
}

// addPointsTx credits/debits a user's points inside the caller's transaction.
// A non-empty idempotency_key makes repeated delivery/redemption a no-op.
func (s *MembershipService) addPointsTx(
	ctx context.Context, tx *sql.Tx, userID int64, delta int,
	txType, refType, refID, reason, idempotencyKey string, actorID int64,
) (int, error) {
	if delta == 0 {
		return 0, fmt.Errorf("%w: delta must not be zero", ErrMembershipInvalid)
	}
	if idempotencyKey != "" {
		var existing int
		err := tx.QueryRowContext(ctx,
			`SELECT balance_after FROM public.point_transactions
			 WHERE user_id = $1 AND idempotency_key = $2`, userID, idempotencyKey,
		).Scan(&existing)
		if err == nil {
			return existing, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return 0, err
		}
	}
	now := nowISO()
	if err := s.ensurePointsAccount(ctx, tx, userID, now); err != nil {
		return 0, err
	}
	var balance int
	if err := tx.QueryRowContext(ctx,
		`SELECT balance FROM public.points_accounts WHERE user_id = $1 FOR UPDATE`, userID,
	).Scan(&balance); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrUserNotFound
		}
		return 0, err
	}
	newBalance := balance + delta
	if newBalance < 0 {
		return 0, ErrInsufficientPoints
	}
	if delta > 0 {
		_, err := tx.ExecContext(ctx,
			`UPDATE public.points_accounts
			 SET balance = $1, total_earned = total_earned + $2, updated_at = $3
			 WHERE user_id = $4`, newBalance, delta, now, userID)
		if err != nil {
			return 0, err
		}
	} else {
		_, err := tx.ExecContext(ctx,
			`UPDATE public.points_accounts
			 SET balance = $1, total_spent = total_spent + $2, updated_at = $3
			 WHERE user_id = $4`, newBalance, -delta, now, userID)
		if err != nil {
			return 0, err
		}
	}
	_, err := tx.ExecContext(ctx,
		`INSERT INTO public.point_transactions
		 (user_id, delta, balance_after, type, ref_type, ref_id, reason, actor_id, idempotency_key, created_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		userID, delta, newBalance, txType, refType, refID, reason, actorID, idempotencyKey, now)
	if err != nil {
		return 0, err
	}
	return newBalance, nil
}

// grantMembershipTx creates or extends a paid membership in the caller's tx.
func (s *MembershipService) grantMembershipTx(
	ctx context.Context, tx *sql.Tx, actorID, targetID int64,
	planCode string, durationDays int, extend bool, reason, source string,
) (action string, expiresAt string, err error) {
	planCode = strings.TrimSpace(planCode)
	reason = strings.TrimSpace(reason)
	if targetID <= 0 || planCode == "" || durationDays <= 0 || durationDays > 3650 || reason == "" {
		return "", "", fmt.Errorf("%w: plan_code, duration_days and reason are required", ErrMembershipInvalid)
	}
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM public.users WHERE id = $1`, targetID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", "", ErrUserNotFound
		}
		return "", "", err
	}
	var isPaid bool
	if err := tx.QueryRowContext(ctx,
		`SELECT is_paid FROM public.membership_plans WHERE code = $1`, planCode,
	).Scan(&isPaid); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", "", fmt.Errorf("%w: plan_code must be a paid plan", ErrMembershipInvalid)
		}
		return "", "", err
	}
	if !isPaid {
		return "", "", fmt.Errorf("%w: plan_code must be a paid plan", ErrMembershipInvalid)
	}
	now := time.Now().UTC()
	nowText := now.Format(time.RFC3339)
	var curPlan, curStatus, curExpires, oldStarted string
	hasRow := true
	err = tx.QueryRowContext(ctx,
		`SELECT plan_code, status, started_at, expires_at FROM public.user_memberships
		 WHERE user_id = $1 FOR UPDATE`, targetID,
	).Scan(&curPlan, &curStatus, &oldStarted, &curExpires)
	if errors.Is(err, sql.ErrNoRows) {
		hasRow = false
	} else if err != nil {
		return "", "", err
	}
	base := now
	action = "grant"
	startedAt := nowText
	if extend && hasRow && curStatus == "active" && curPlan == planCode {
		if exp, ok := parseRFC3339(curExpires); ok && now.Before(exp) {
			base = exp
			action = "extend"
			if oldStarted != "" {
				startedAt = oldStarted
			}
		}
	}
	expires := base.Add(time.Duration(durationDays) * 24 * time.Hour).Format(time.RFC3339)
	if source == "" {
		source = "admin"
	}
	if hasRow {
		if _, err := tx.ExecContext(ctx,
			`UPDATE public.user_memberships
			 SET plan_code = $1, status = 'active', started_at = $2, expires_at = $3,
			     source = $4, updated_at = $5
			 WHERE user_id = $6`, planCode, startedAt, expires, source, nowText, targetID,
		); err != nil {
			return "", "", err
		}
	} else {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO public.user_memberships
			 (user_id, plan_code, status, started_at, expires_at, source, updated_at)
			 VALUES ($1, $2, 'active', $3, $4, $5, $6)`,
			targetID, planCode, startedAt, expires, source, nowText,
		); err != nil {
			return "", "", err
		}
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO public.membership_audit
		 (user_id, actor_id, action, plan_code, expires_at, reason, created_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		targetID, actorID, action, planCode, expires, reason, nowText)
	if err != nil {
		return "", "", err
	}
	return action, expires, nil
}

func (s *MembershipService) Checkin(ctx context.Context, userID int64) (*CheckinResult, error) {
	if s == nil || s.db == nil || userID <= 0 {
		return nil, ErrUserNotFound
	}
	localNow := time.Now().In(marketLocation)
	today := localNow.Format("2006-01-02")
	yesterday := localNow.AddDate(0, 0, -1).Format("2006-01-02")
	now := nowISO()
	var result CheckinResult
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if err := s.ensurePointsAccount(ctx, tx, userID, now); err != nil {
			return err
		}
		var balance int
		err := tx.QueryRowContext(ctx,
			`SELECT balance FROM public.points_accounts WHERE user_id = $1 FOR UPDATE`, userID,
		).Scan(&balance)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrUserNotFound
		}
		if err != nil {
			return err
		}
		var streak, reward int
		err = tx.QueryRowContext(ctx,
			`SELECT streak, reward FROM public.checkin_records
			 WHERE user_id = $1 AND checkin_date = $2`, userID, today,
		).Scan(&streak, &reward)
		if err == nil {
			result = CheckinResult{
				Reward: 0, Balance: balance, AlreadyCheckedIn: true,
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		prevStreak := 0
		var lastDate string
		err = tx.QueryRowContext(ctx,
			`SELECT checkin_date, streak FROM public.checkin_records
			 WHERE user_id = $1 ORDER BY checkin_date DESC LIMIT 1`, userID,
		).Scan(&lastDate, &prevStreak)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		streak = 1
		if err == nil && lastDate == yesterday {
			streak = prevStreak + 1
		}
		reward = checkinReward(streak)
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO public.checkin_records (user_id, checkin_date, streak, reward, created_at)
			 VALUES ($1, $2, $3, $4, $5)`, userID, today, streak, reward, now,
		); err != nil {
			return err
		}
		newBalance := balance + reward
		if _, err := tx.ExecContext(ctx,
			`UPDATE public.points_accounts
			 SET balance = $1, total_earned = total_earned + $2, updated_at = $3
			 WHERE user_id = $4`, newBalance, reward, now, userID,
		); err != nil {
			return err
		}
		reason := "每日签到"
		if reward > 5 {
			reason = fmt.Sprintf("每日签到（连续 %d 天）", streak)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO public.point_transactions
			 (user_id, delta, balance_after, type, ref_type, ref_id, reason, actor_id, idempotency_key, created_at)
			 VALUES ($1, $2, $3, 'checkin', 'checkin', $4, $5, 0, $6, $7)`,
			userID, reward, newBalance, today, reason, "checkin:"+today, now,
		); err != nil {
			return err
		}
		result = CheckinResult{Reward: reward, Balance: newBalance}
		return nil
	})
	if err != nil {
		return nil, err
	}
	status, err := s.checkinStatus(ctx, userID)
	if err != nil {
		return nil, err
	}
	result.Checkin = status
	return &result, nil
}

func (s *MembershipService) PointsLedger(ctx context.Context, userID int64, limit int) (*PointsLedger, error) {
	if s == nil || s.db == nil || userID <= 0 {
		return nil, ErrUserNotFound
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	balance, err := s.pointsBalance(ctx, userID)
	if err != nil {
		return nil, err
	}
	rows, err := userQ(ctx, s.db).QueryContext(ctx,
		`SELECT id, delta, balance_after, type, reason, ref_type, ref_id, created_at
		 FROM public.point_transactions WHERE user_id = $1
		 ORDER BY id DESC LIMIT $2`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &PointsLedger{Balance: balance, Transactions: make([]PointTransaction, 0, limit)}
	for rows.Next() {
		var t PointTransaction
		if err := rows.Scan(&t.ID, &t.Delta, &t.BalanceAfter, &t.Type, &t.Reason,
			&t.RefType, &t.RefID, &t.CreatedAt); err != nil {
			return nil, err
		}
		out.Transactions = append(out.Transactions, t)
	}
	return out, rows.Err()
}

func (s *MembershipService) targetExists(ctx context.Context, userID int64) error {
	var exists int
	err := userQ(ctx, s.db).QueryRowContext(ctx,
		`SELECT 1 FROM public.users WHERE id = $1`, userID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrUserNotFound
	}
	return err
}

func (s *MembershipService) GrantMembership(
	ctx context.Context, actorID, targetID int64, planCode string, durationDays int, extend bool, reason string,
) (*MembershipStatus, error) {
	if s == nil || s.db == nil || targetID <= 0 {
		return nil, ErrMembershipInvalid
	}
	planCode = strings.TrimSpace(planCode)
	reason = strings.TrimSpace(reason)
	if planCode == "" || durationDays <= 0 || durationDays > 3650 || reason == "" {
		return nil, fmt.Errorf("%w: plan_code, duration_days and reason are required", ErrMembershipInvalid)
	}
	if err := s.targetExists(ctx, targetID); err != nil {
		return nil, err
	}
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		_, _, gerr := s.grantMembershipTx(ctx, tx, actorID, targetID, planCode, durationDays, extend, reason, "admin")
		return gerr
	})
	if err != nil {
		return nil, err
	}
	access, err := s.resolve(ctx, targetID)
	if err != nil {
		return nil, err
	}
	return &access.Status, nil
}

func (s *MembershipService) RevokeMembership(
	ctx context.Context, actorID, targetID int64, reason string,
) (*MembershipStatus, error) {
	if s == nil || s.db == nil || targetID <= 0 {
		return nil, ErrMembershipInvalid
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, fmt.Errorf("%w: reason is required", ErrMembershipInvalid)
	}
	if err := s.targetExists(ctx, targetID); err != nil {
		return nil, err
	}
	now := nowISO()
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var planCode string
		err := tx.QueryRowContext(ctx,
			`UPDATE public.user_memberships SET status = 'revoked', updated_at = $2
			 WHERE user_id = $1 RETURNING plan_code`, targetID, now,
		).Scan(&planCode)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: user has no membership", ErrMembershipInvalid)
		}
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx,
			`INSERT INTO public.membership_audit
			 (user_id, actor_id, action, plan_code, expires_at, reason, created_at)
			 VALUES ($1, $2, 'revoke', $3, '', $4, $5)`,
			targetID, actorID, planCode, reason, now)
		return err
	})
	if err != nil {
		return nil, err
	}
	access, err := s.resolve(ctx, targetID)
	if err != nil {
		return nil, err
	}
	return &access.Status, nil
}

func (s *MembershipService) AdjustPoints(
	ctx context.Context, actorID, targetID int64, delta int, reason string,
) (*PointsAdjustment, error) {
	if s == nil || s.db == nil || targetID <= 0 {
		return nil, ErrMembershipInvalid
	}
	reason = strings.TrimSpace(reason)
	if delta == 0 || reason == "" {
		return nil, fmt.Errorf("%w: delta and reason are required", ErrMembershipInvalid)
	}
	if delta < -1_000_000 || delta > 1_000_000 {
		return nil, fmt.Errorf("%w: delta out of range", ErrMembershipInvalid)
	}
	if err := s.targetExists(ctx, targetID); err != nil {
		return nil, err
	}
	now := nowISO()
	var out PointsAdjustment
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if err := s.ensurePointsAccount(ctx, tx, targetID, now); err != nil {
			return err
		}
		var balance int
		if err := tx.QueryRowContext(ctx,
			`SELECT balance FROM public.points_accounts WHERE user_id = $1 FOR UPDATE`, targetID,
		).Scan(&balance); err != nil {
			return err
		}
		newBalance := balance + delta
		if newBalance < 0 {
			return ErrInsufficientPoints
		}
		var uerr error
		if delta > 0 {
			_, uerr = tx.ExecContext(ctx,
				`UPDATE public.points_accounts
				 SET balance = $1, total_earned = total_earned + $2, updated_at = $3
				 WHERE user_id = $4`, newBalance, delta, now, targetID)
		} else {
			_, uerr = tx.ExecContext(ctx,
				`UPDATE public.points_accounts
				 SET balance = $1, total_spent = total_spent + $2, updated_at = $3
				 WHERE user_id = $4`, newBalance, -delta, now, targetID)
		}
		if uerr != nil {
			return uerr
		}
		var txID int64
		if err := tx.QueryRowContext(ctx,
			`INSERT INTO public.point_transactions
			 (user_id, delta, balance_after, type, reason, actor_id, created_at)
			 VALUES ($1, $2, $3, 'admin_adjust', $4, $5, $6) RETURNING id`,
			targetID, delta, newBalance, reason, actorID, now,
		).Scan(&txID); err != nil {
			return err
		}
		out = PointsAdjustment{
			Balance: newBalance,
			Transaction: PointTransaction{
				ID: txID, Delta: delta, BalanceAfter: newBalance,
				Type: "admin_adjust", Reason: reason, CreatedAt: now,
			},
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *MembershipService) AdminPointsLedger(ctx context.Context, targetID int64, limit int) (*PointsLedger, error) {
	if s == nil || s.db == nil || targetID <= 0 {
		return nil, ErrUserNotFound
	}
	if err := s.targetExists(ctx, targetID); err != nil {
		return nil, err
	}
	return s.PointsLedger(ctx, targetID, limit)
}

// ---- quota checks used by the strategy, selection and backtest services ----

func (s *MembershipService) CheckStrategyQuota(ctx context.Context, userID int64) error {
	resolved, err := s.resolve(ctx, userID)
	if err != nil {
		return err
	}
	if resolved.Limits.StrategyLimit <= 0 {
		return nil
	}
	count, err := s.countStrategies(ctx, userID)
	if err != nil {
		return err
	}
	if count >= resolved.Limits.StrategyLimit {
		return &QuotaError{
			Feature: "strategies", PlanCode: resolved.Status.PlanCode,
			Limit: resolved.Limits.StrategyLimit, Used: count,
		}
	}
	return nil
}

func (s *MembershipService) CheckBacktestQuota(ctx context.Context, userID int64, from, to string) error {
	resolved, err := s.resolve(ctx, userID)
	if err != nil {
		return err
	}
	if resolved.Limits.BacktestMaxDays > 0 {
		days := len(tradingDaysBetween(from, to))
		if days > resolved.Limits.BacktestMaxDays {
			return &MembershipRequiredError{
				Feature: "backtest_range", PlanCode: resolved.Status.PlanCode,
				Limit: resolved.Limits.BacktestMaxDays,
			}
		}
	}
	if resolved.Limits.MonthlyBacktestLimit <= 0 {
		return nil
	}
	count, _, err := s.countBacktestsThisMonth(ctx, userID, time.Now())
	if err != nil {
		return err
	}
	if count >= resolved.Limits.MonthlyBacktestLimit {
		return &QuotaError{
			Feature: "backtests_monthly", PlanCode: resolved.Status.PlanCode,
			Limit: resolved.Limits.MonthlyBacktestLimit, Used: count,
		}
	}
	return nil
}

// ApplyTrackingRange clamps an omitted lower bound to the free user's tracking
// cutoff and rejects an explicit lower bound older than the cutoff.
func (s *MembershipService) ApplyTrackingRange(ctx context.Context, userID int64, from string) (string, error) {
	resolved, err := s.resolve(ctx, userID)
	if err != nil {
		return "", err
	}
	cutoff, err := s.trackingCutoff(ctx, resolved.Limits.TrackingHistoryDays)
	if err != nil {
		return "", err
	}
	if cutoff == "" {
		return from, nil
	}
	if from == "" {
		return cutoff, nil
	}
	if from < cutoff {
		return "", &MembershipRequiredError{
			Feature: "tracking_history", PlanCode: resolved.Status.PlanCode,
			Limit: resolved.Limits.TrackingHistoryDays,
		}
	}
	return from, nil
}

func (s *MembershipService) CheckTrackingDate(ctx context.Context, userID int64, date string) error {
	resolved, err := s.resolve(ctx, userID)
	if err != nil {
		return err
	}
	cutoff, err := s.trackingCutoff(ctx, resolved.Limits.TrackingHistoryDays)
	if err != nil {
		return err
	}
	if cutoff != "" && date != "" && date < cutoff {
		return &MembershipRequiredError{
			Feature: "tracking_history", PlanCode: resolved.Status.PlanCode,
			Limit: resolved.Limits.TrackingHistoryDays,
		}
	}
	return nil
}

func (s *MembershipService) CheckTrackingRange(ctx context.Context, userID int64, from string) error {
	resolved, err := s.resolve(ctx, userID)
	if err != nil {
		return err
	}
	cutoff, err := s.trackingCutoff(ctx, resolved.Limits.TrackingHistoryDays)
	if err != nil {
		return err
	}
	if cutoff != "" && from != "" && from < cutoff {
		return &MembershipRequiredError{
			Feature: "tracking_history", PlanCode: resolved.Status.PlanCode,
			Limit: resolved.Limits.TrackingHistoryDays,
		}
	}
	return nil
}
