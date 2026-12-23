package db

import (
	"context"
	"database/sql"
	_ "embed"
	"fmt"
	"log"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/whaeon/record/internal/auth"
)

const DefaultDSN = "postgres://record:record@127.0.0.1:5432/record?sslmode=disable"

const maxConnectAttempts = 5

const defaultDisplayName = "admin"

//go:embed schema.sql
var schemaTpl string

const usersDDL = `
CREATE TABLE IF NOT EXISTS public.users (
	id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	name TEXT NOT NULL,
	username TEXT NOT NULL UNIQUE,
	password_hash TEXT NOT NULL DEFAULT '',
	role TEXT NOT NULL DEFAULT 'user',
	status TEXT NOT NULL DEFAULT 'active',
	last_login_at TEXT NOT NULL DEFAULT '',
	password_changed_at TEXT NOT NULL DEFAULT '',
	token_version INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL
);
`

const usersMigrateDDL = `
ALTER TABLE public.users ADD COLUMN IF NOT EXISTS username TEXT NOT NULL DEFAULT '';
ALTER TABLE public.users ADD COLUMN IF NOT EXISTS password_hash TEXT NOT NULL DEFAULT '';
ALTER TABLE public.users ADD COLUMN IF NOT EXISTS role TEXT NOT NULL DEFAULT 'user';
ALTER TABLE public.users ADD COLUMN IF NOT EXISTS status TEXT NOT NULL DEFAULT 'active';
ALTER TABLE public.users ADD COLUMN IF NOT EXISTS last_login_at TEXT NOT NULL DEFAULT '';
ALTER TABLE public.users ADD COLUMN IF NOT EXISTS password_changed_at TEXT NOT NULL DEFAULT '';
ALTER TABLE public.users ADD COLUMN IF NOT EXISTS token_version INTEGER NOT NULL DEFAULT 0;
CREATE UNIQUE INDEX IF NOT EXISTS users_username_key ON public.users (username) WHERE username <> '';
UPDATE public.users SET password_changed_at = created_at WHERE password_changed_at = '' AND password_hash <> '';
`

const userIdentitiesDDL = `
CREATE TABLE IF NOT EXISTS public.user_identities (
	id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	user_id INTEGER NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
	provider TEXT NOT NULL,
	openid TEXT NOT NULL,
	unionid TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	UNIQUE(provider, openid)
);
CREATE INDEX IF NOT EXISTS idx_user_identities_user ON public.user_identities(user_id);
`

const appSettingsDDL = `
CREATE TABLE IF NOT EXISTS public.app_settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL DEFAULT ''
);
`

const appVersionsDDL = `
CREATE TABLE IF NOT EXISTS public.app_versions (
	id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	app TEXT NOT NULL CHECK (app IN ('web', 'miniprogram')),
	platform TEXT NOT NULL CHECK (platform IN ('web', 'wechat')),
	version TEXT NOT NULL,
	build INTEGER NOT NULL DEFAULT 0,
	min_supported_version TEXT NOT NULL DEFAULT '',
	api_compat_version INTEGER NOT NULL DEFAULT 0,
	status TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'active', 'archived')),
	force_update BOOLEAN NOT NULL DEFAULT FALSE,
	release_notes TEXT NOT NULL DEFAULT '',
	published_at TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	created_by INTEGER NOT NULL DEFAULT 0,
	UNIQUE (app, platform, version)
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_app_versions_one_active
	ON public.app_versions (app, platform) WHERE status = 'active';
CREATE INDEX IF NOT EXISTS idx_app_versions_lookup
	ON public.app_versions (app, platform, status, id DESC);
`

const contactMessagesDDL = `
CREATE TABLE IF NOT EXISTS public.contact_messages (
	id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	user_id INTEGER NOT NULL DEFAULT 0,
	username TEXT NOT NULL DEFAULT '',
	name TEXT NOT NULL DEFAULT '',
	contact TEXT NOT NULL DEFAULT '',
	category TEXT NOT NULL DEFAULT 'other',
	content TEXT NOT NULL,
	status TEXT NOT NULL DEFAULT 'new' CHECK (status IN ('new', 'read', 'resolved')),
	admin_note TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_contact_messages_status
	ON public.contact_messages (status, id DESC);
`

const membershipDDL = `
CREATE TABLE IF NOT EXISTS public.membership_plans (
	code TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	is_paid BOOLEAN NOT NULL DEFAULT FALSE,
	strategy_limit INTEGER NOT NULL DEFAULT 0,
	monthly_backtest_limit INTEGER NOT NULL DEFAULT 0,
	backtest_max_days INTEGER NOT NULL DEFAULT 0,
	tracking_history_days INTEGER NOT NULL DEFAULT 0,
	sort_order INTEGER NOT NULL DEFAULT 0,
	updated_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS public.user_memberships (
	user_id INTEGER PRIMARY KEY REFERENCES public.users(id) ON DELETE CASCADE,
	plan_code TEXT NOT NULL,
	status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'revoked')),
	started_at TEXT NOT NULL DEFAULT '',
	expires_at TEXT NOT NULL DEFAULT '',
	source TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_user_memberships_plan ON public.user_memberships (plan_code);
CREATE TABLE IF NOT EXISTS public.membership_audit (
	id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	user_id INTEGER NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
	actor_id INTEGER NOT NULL DEFAULT 0,
	action TEXT NOT NULL,
	plan_code TEXT NOT NULL DEFAULT '',
	expires_at TEXT NOT NULL DEFAULT '',
	reason TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_membership_audit_user
	ON public.membership_audit (user_id, id DESC);
CREATE TABLE IF NOT EXISTS public.points_accounts (
	user_id INTEGER PRIMARY KEY REFERENCES public.users(id) ON DELETE CASCADE,
	balance INTEGER NOT NULL DEFAULT 0 CHECK (balance >= 0),
	total_earned INTEGER NOT NULL DEFAULT 0 CHECK (total_earned >= 0),
	total_spent INTEGER NOT NULL DEFAULT 0 CHECK (total_spent >= 0),
	updated_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS public.point_transactions (
	id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	user_id INTEGER NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
	delta INTEGER NOT NULL CHECK (delta <> 0),
	balance_after INTEGER NOT NULL CHECK (balance_after >= 0),
	type TEXT NOT NULL,
	ref_type TEXT NOT NULL DEFAULT '',
	ref_id TEXT NOT NULL DEFAULT '',
	reason TEXT NOT NULL DEFAULT '',
	actor_id INTEGER NOT NULL DEFAULT 0,
	idempotency_key TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_point_transactions_user
	ON public.point_transactions (user_id, id DESC);
CREATE UNIQUE INDEX IF NOT EXISTS idx_point_transactions_idempotency
	ON public.point_transactions (user_id, idempotency_key)
	WHERE idempotency_key <> '';
CREATE TABLE IF NOT EXISTS public.checkin_records (
	user_id INTEGER NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
	checkin_date TEXT NOT NULL,
	streak INTEGER NOT NULL DEFAULT 1,
	reward INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL,
	PRIMARY KEY (user_id, checkin_date)
);
`

const membershipPlanSeed = `
INSERT INTO public.membership_plans
	(code, name, is_paid, strategy_limit, monthly_backtest_limit, backtest_max_days, tracking_history_days, sort_order, updated_at)
VALUES
	('free', '免费版', FALSE, 3, 3, 30, 20, 0, $1),
	('pro', '专业版', TRUE, 20, 100, 0, 0, 1, $1)
ON CONFLICT (code) DO NOTHING
`

const paymentDDL = `
CREATE TABLE IF NOT EXISTS public.payment_products (
	code TEXT PRIMARY KEY,
	kind TEXT NOT NULL CHECK (kind IN ('membership', 'points')),
	name TEXT NOT NULL,
	price_cents INTEGER NOT NULL CHECK (price_cents > 0),
	duration_days INTEGER NOT NULL DEFAULT 0 CHECK (duration_days >= 0),
	points INTEGER NOT NULL DEFAULT 0 CHECK (points >= 0),
	plan_code TEXT NOT NULL DEFAULT '',
	active BOOLEAN NOT NULL DEFAULT TRUE,
	sort_order INTEGER NOT NULL DEFAULT 0,
	updated_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS public.payment_orders (
	id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	order_no TEXT NOT NULL UNIQUE,
	user_id INTEGER NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
	product_code TEXT NOT NULL,
	product_kind TEXT NOT NULL CHECK (product_kind IN ('membership', 'points')),
	product_name TEXT NOT NULL,
	price_cents INTEGER NOT NULL CHECK (price_cents > 0),
	duration_days INTEGER NOT NULL DEFAULT 0 CHECK (duration_days >= 0),
	points INTEGER NOT NULL DEFAULT 0 CHECK (points >= 0),
	plan_code TEXT NOT NULL DEFAULT '',
	platform TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT 'pending'
		CHECK (status IN ('pending', 'paid', 'delivered', 'closed', 'failed', 'refunding', 'refunded')),
	prepay_id TEXT NOT NULL DEFAULT '',
	transaction_id TEXT NOT NULL DEFAULT '',
	paid_at TEXT NOT NULL DEFAULT '',
	delivered_at TEXT NOT NULL DEFAULT '',
	closed_at TEXT NOT NULL DEFAULT '',
	error TEXT NOT NULL DEFAULT '',
	refund_no TEXT NOT NULL DEFAULT '',
	refund_id TEXT NOT NULL DEFAULT '',
	refund_amount_cents INTEGER NOT NULL DEFAULT 0,
	refund_reason TEXT NOT NULL DEFAULT '',
	refund_status TEXT NOT NULL DEFAULT '',
	refunded_at TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_payment_orders_transaction
	ON public.payment_orders (transaction_id) WHERE transaction_id <> '';
CREATE INDEX IF NOT EXISTS idx_payment_orders_user
	ON public.payment_orders (user_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_payment_orders_status
	ON public.payment_orders (status, id DESC);
CREATE TABLE IF NOT EXISTS public.payment_refunds (
	id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	order_id INTEGER NOT NULL REFERENCES public.payment_orders(id) ON DELETE CASCADE,
	out_refund_no TEXT NOT NULL UNIQUE,
	refund_id TEXT NOT NULL DEFAULT '',
	amount_cents INTEGER NOT NULL CHECK (amount_cents > 0),
	status TEXT NOT NULL CHECK (status IN ('processing', 'success', 'failed')),
	reason TEXT NOT NULL DEFAULT '',
	error TEXT NOT NULL DEFAULT '',
	created_by INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_payment_refunds_order
	ON public.payment_refunds (order_id, id DESC);
CREATE TABLE IF NOT EXISTS public.redemption_codes (
	id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	code TEXT NOT NULL UNIQUE,
	kind TEXT NOT NULL CHECK (kind IN ('membership', 'points')),
	plan_code TEXT NOT NULL DEFAULT '',
	duration_days INTEGER NOT NULL DEFAULT 0 CHECK (duration_days >= 0),
	points INTEGER NOT NULL DEFAULT 0 CHECK (points >= 0),
	status TEXT NOT NULL DEFAULT 'unused' CHECK (status IN ('unused', 'used', 'disabled')),
	batch_no TEXT NOT NULL DEFAULT '',
	note TEXT NOT NULL DEFAULT '',
	expires_at TEXT NOT NULL DEFAULT '',
	created_by INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL,
	used_by INTEGER NOT NULL DEFAULT 0,
	used_at TEXT NOT NULL DEFAULT '',
	disabled_at TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL DEFAULT ''
);
ALTER TABLE public.redemption_codes ADD COLUMN IF NOT EXISTS updated_at TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_redemption_codes_status
	ON public.redemption_codes (status, id DESC);
CREATE INDEX IF NOT EXISTS idx_redemption_codes_batch
	ON public.redemption_codes (batch_no, id DESC);
`

const paymentProductSeed = `
INSERT INTO public.payment_products
	(code, kind, name, price_cents, duration_days, points, plan_code, active, sort_order, updated_at)
VALUES
	('pro_month', 'membership', '专业版月卡', 1900, 30, 0, 'pro', TRUE, 10, $1),
	('pro_quarter', 'membership', '专业版季卡', 4900, 90, 0, 'pro', TRUE, 20, $1),
	('pro_year', 'membership', '专业版年卡', 16800, 365, 0, 'pro', TRUE, 30, $1),
	('points_100', 'points', '100 积分', 1000, 0, 100, '', TRUE, 40, $1),
	('points_500', 'points', '500 积分', 4500, 0, 500, '', TRUE, 50, $1),
	('points_2000', 'points', '2000 积分', 16000, 0, 2000, '', TRUE, 60, $1)
ON CONFLICT (code) DO NOTHING
`

func Open(dsn string) (*sql.DB, error) {
	var lastErr error
	for attempt := 1; attempt <= maxConnectAttempts; attempt++ {
		database, err := sql.Open("pgx", dsn)
		if err != nil {
			lastErr = err
			log.Printf("database connection attempt %d/%d failed: %v", attempt, maxConnectAttempts, err)
			if attempt < maxConnectAttempts {
				time.Sleep(backoff(attempt))
			}
			continue
		}
		if err := database.Ping(); err != nil {
			lastErr = err
			database.Close()
			log.Printf("database connection attempt %d/%d failed: %v", attempt, maxConnectAttempts, err)
			if attempt < maxConnectAttempts {
				time.Sleep(backoff(attempt))
			}
			continue
		}
		// Bound the pool. Every authenticated request borrows a dedicated
		// connection for its whole lifetime (search_path middleware), so an
		// unbounded pool turns a request burst into "too many clients" for the
		// whole server. Queueing here is always better than the database
		// refusing connections to the datasource service as well.
		database.SetMaxOpenConns(40)
		database.SetMaxIdleConns(10)
		database.SetConnMaxIdleTime(5 * time.Minute)
		database.SetConnMaxLifetime(30 * time.Minute)
		return database, nil
	}
	return nil, fmt.Errorf("database connection failed after %d retries: %w", maxConnectAttempts, lastErr)
}

type BootstrapOpts struct {
	UserID      int64
	Username    string
	Password    string
	DisplayName string
}

func Bootstrap(ctx context.Context, database *sql.DB, opts BootstrapOpts) error {
	if opts.UserID <= 0 {
		return fmt.Errorf("invalid default user id %d", opts.UserID)
	}
	if strings.TrimSpace(opts.Password) == "" {
		return fmt.Errorf("INITIAL_PASSWORD is required")
	}
	username := strings.TrimSpace(opts.Username)
	if username == "" {
		username = "admin"
	}
	display := strings.TrimSpace(opts.DisplayName)
	if display == "" {
		display = defaultDisplayName
	}
	if err := EnsureAuthSchema(ctx, database); err != nil {
		return err
	}
	if err := ensureUser(ctx, database, opts.UserID, username, display); err != nil {
		return err
	}
	if err := seedPassword(ctx, database, opts.UserID, username, opts.Password); err != nil {
		return err
	}
	return EnsureAllUserSchemas(ctx, database)
}

// EnsureAuthSchema creates/migrates public.users and public.user_identities.
// When upgrading a pre-multi-user database, existing users become admins.
// A session advisory lock serializes startup/tests migrating concurrently.
func EnsureAuthSchema(ctx context.Context, database *sql.DB) error {
	conn, err := database.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	const lockKey = 734928401
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1::bigint)`, lockKey); err != nil {
		return fmt.Errorf("lock auth schema migration: %w", err)
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1::bigint)`, lockKey)
	}()
	var hadRole bool
	if err := conn.QueryRowContext(ctx,
		`SELECT EXISTS (
			SELECT 1 FROM information_schema.columns
			WHERE table_schema = 'public' AND table_name = 'users' AND column_name = 'role'
		)`,
	).Scan(&hadRole); err != nil {
		return fmt.Errorf("inspect users table: %w", err)
	}
	if _, err := conn.ExecContext(ctx, usersDDL); err != nil {
		return fmt.Errorf("create users table: %w", err)
	}
	if _, err := conn.ExecContext(ctx, usersMigrateDDL); err != nil {
		return fmt.Errorf("migrate users table: %w", err)
	}
	if !hadRole {
		if _, err := conn.ExecContext(ctx, `UPDATE public.users SET role = 'admin'`); err != nil {
			return fmt.Errorf("migrate existing users to admin: %w", err)
		}
	}
	if _, err := conn.ExecContext(ctx, userIdentitiesDDL); err != nil {
		return fmt.Errorf("create user_identities table: %w", err)
	}
	if _, err := conn.ExecContext(ctx, appSettingsDDL); err != nil {
		return fmt.Errorf("create app_settings table: %w", err)
	}
	if _, err := conn.ExecContext(ctx, appVersionsDDL); err != nil {
		return fmt.Errorf("create app_versions table: %w", err)
	}
	if _, err := conn.ExecContext(ctx, contactMessagesDDL); err != nil {
		return fmt.Errorf("create contact_messages table: %w", err)
	}
	if _, err := conn.ExecContext(ctx, membershipDDL); err != nil {
		return fmt.Errorf("create membership tables: %w", err)
	}
	nowText := time.Now().UTC().Format(time.RFC3339)
	if _, err := conn.ExecContext(ctx, membershipPlanSeed, nowText); err != nil {
		return fmt.Errorf("seed membership plans: %w", err)
	}
	if _, err := conn.ExecContext(ctx, paymentDDL); err != nil {
		return fmt.Errorf("create payment tables: %w", err)
	}
	if _, err := conn.ExecContext(ctx, paymentProductSeed, nowText); err != nil {
		return fmt.Errorf("seed payment products: %w", err)
	}
	return nil
}

func ensureUser(ctx context.Context, database *sql.DB, id int64, username, name string) error {
	var exists int
	err := database.QueryRowContext(ctx, `SELECT 1 FROM public.users WHERE id = $1`, id).Scan(&exists)
	if err == nil {
		return nil
	}
	if err != sql.ErrNoRows {
		return err
	}
	_, err = database.ExecContext(ctx,
		`INSERT INTO public.users (id, name, username, password_hash, role, status, created_at)
		 OVERRIDING SYSTEM VALUE
		 VALUES ($1, $2, $3, '', 'admin', 'active', $4)`,
		id, name, username, time.Now().UTC().Format(time.RFC3339),
	)
	if err != nil {
		return fmt.Errorf("insert default user: %w", err)
	}
	_, err = database.ExecContext(ctx, `
		SELECT setval(
			pg_get_serial_sequence('public.users', 'id'),
			GREATEST((SELECT MAX(id) FROM public.users), 1)
		)`)
	if err != nil {
		return fmt.Errorf("sync users sequence: %w", err)
	}
	return nil
}

func seedPassword(ctx context.Context, database *sql.DB, id int64, username, password string) error {
	var hash string
	err := database.QueryRowContext(ctx, `SELECT password_hash FROM public.users WHERE id = $1`, id).Scan(&hash)
	if err != nil {
		return fmt.Errorf("read password_hash: %w", err)
	}
	if hash != "" {
		return nil
	}
	hashed, err := auth.HashPassword(password)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = database.ExecContext(ctx,
		`UPDATE public.users SET username = $1, password_hash = $2, password_changed_at = $3 WHERE id = $4 AND password_hash = ''`,
		username, hashed, now, id,
	)
	if err != nil {
		return fmt.Errorf("seed password: %w", err)
	}
	return nil
}

func EnsureUserSchema(ctx context.Context, database *sql.DB, userID int64) error {
	name := SchemaName(userID)
	if err := ValidateSchemaName(name); err != nil {
		return err
	}
	quoted := QuoteIdent(name)
	if _, err := database.ExecContext(ctx, `CREATE SCHEMA IF NOT EXISTS `+quoted); err != nil {
		return fmt.Errorf("create schema %s: %w", name, err)
	}
	ddl := strings.ReplaceAll(schemaTpl, "__SCHEMA__", quoted)
	if _, err := database.ExecContext(ctx, ddl); err != nil {
		return fmt.Errorf("apply schema %s: %w", name, err)
	}
	return nil
}

// ListUserIDs returns every user id in public.users (ascending).
func ListUserIDs(ctx context.Context, database *sql.DB) ([]int64, error) {
	rows, err := database.QueryContext(ctx, `SELECT id FROM public.users ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// EnsureAllUserSchemas applies the idempotent business schema to every user.
func EnsureAllUserSchemas(ctx context.Context, database *sql.DB) error {
	ids, err := ListUserIDs(ctx, database)
	if err != nil {
		return fmt.Errorf("list users: %w", err)
	}
	for _, id := range ids {
		if err := EnsureUserSchema(ctx, database, id); err != nil {
			return err
		}
	}
	return nil
}

func backoff(attempt int) time.Duration {
	return time.Duration(1<<uint(attempt-1)) * time.Second
}
