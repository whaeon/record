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
	ErrInvalidUser            = errors.New("invalid user")
	ErrInvalidRole            = errors.New("invalid role")
	ErrUsernameConflict       = errors.New("username already exists")
	ErrUserNotFound           = errors.New("user not found")
	ErrInvalidCurrentPassword = errors.New("current password is incorrect")
	ErrCannotDisableSelf      = errors.New("cannot disable yourself")
	ErrCannotDeleteSelf       = errors.New("cannot delete yourself")
	ErrLastAdmin              = errors.New("at least one active admin is required")
	ErrRegistrationDisabled   = errors.New("registration is disabled")
)

// UserService owns user credential mutations that need coordinated updates to
// public.users and the per-user business schema.
type UserService struct {
	db *sql.DB
}

func NewUserService(database *sql.DB) *UserService {
	return &UserService{db: database}
}

type userQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// userQ uses the request-pinned connection when present (single-connection
// budget per authenticated request) and falls back to the pool for callers
// without a bound connection (startup/tests).
func userQ(ctx context.Context, database *sql.DB) userQuerier {
	if c := appdb.ConnFromContext(ctx); c != nil {
		return c
	}
	return database
}

type CreateUserInput struct {
	Username string
	Password string
	Name     string
	Role     string
}

// CreateUser creates a user row (bcrypt password hash) and initializes the
// user's isolated user_<id> schema with all business tables.
func (s *UserService) CreateUser(ctx context.Context, in CreateUserInput) (*auth.User, error) {
	if s == nil || s.db == nil {
		return nil, ErrInvalidUser
	}
	username := strings.TrimSpace(in.Username)
	name := strings.TrimSpace(in.Name)
	role := strings.TrimSpace(in.Role)
	if role == "" {
		role = auth.RoleUser
	}
	if username == "" || in.Password == "" {
		return nil, fmt.Errorf("%w: username and password are required", ErrInvalidUser)
	}
	if role != auth.RoleAdmin && role != auth.RoleUser {
		return nil, fmt.Errorf("%w: %q", ErrInvalidRole, role)
	}
	if name == "" {
		name = username
	}

	hashed, err := auth.HashPassword(in.Password)
	if err != nil {
		return nil, fmt.Errorf("%w: password could not be hashed", ErrInvalidUser)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	var u auth.User
	err = userQ(ctx, s.db).QueryRowContext(ctx,
		`INSERT INTO public.users
			(name, username, password_hash, role, status, password_changed_at, created_at)
		 VALUES ($1, $2, $3, $4, 'active', $5, $5)
		 RETURNING id, username, name, role, status`,
		name, username, hashed, role, now,
	).Scan(&u.ID, &u.Username, &u.Name, &u.Role, &u.Status)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrUsernameConflict
		}
		return nil, err
	}
	if err := appdb.EnsureUserSchema(ctx, s.db, u.ID); err != nil {
		// Keep public.users consistent with schema provisioning: roll back the
		// row and any partially created schema so the username can be reused.
		schema := appdb.SchemaName(u.ID)
		if appdb.ValidateSchemaName(schema) == nil {
			_, _ = s.db.ExecContext(context.Background(), `DROP SCHEMA IF EXISTS `+appdb.QuoteIdent(schema)+` CASCADE`)
		}
		_, _ = s.db.ExecContext(context.Background(), `DELETE FROM public.users WHERE id = $1`, u.ID)
		return nil, err
	}
	return &u, nil
}

// ChangePassword verifies the current password, writes the new bcrypt hash and
// bumps token_version so every previously issued cookie/bearer token is invalid.
func (s *UserService) ChangePassword(ctx context.Context, userID int64, currentPassword, newPassword string) error {
	if s == nil || s.db == nil || userID <= 0 {
		return ErrInvalidUser
	}
	if newPassword == "" {
		return fmt.Errorf("%w: new password is required", ErrInvalidUser)
	}
	var hash, status string
	err := userQ(ctx, s.db).QueryRowContext(ctx,
		`SELECT password_hash, status FROM public.users WHERE id = $1`, userID,
	).Scan(&hash, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrUserNotFound
	}
	if err != nil {
		return err
	}
	if status != auth.StatusActive {
		return fmt.Errorf("%w: user disabled", ErrInvalidUser)
	}
	// Platform-created accounts (for example WeChat one-click registration)
	// start without a password hash. An authenticated user may set an initial
	// password once; afterwards the current password must be verified.
	if hash != "" {
		if !auth.CheckPassword(hash, currentPassword) {
			return ErrInvalidCurrentPassword
		}
	} else if currentPassword != "" {
		return ErrInvalidCurrentPassword
	}
	hashed, err := auth.HashPassword(newPassword)
	if err != nil {
		return fmt.Errorf("%w: password could not be hashed", ErrInvalidUser)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = userQ(ctx, s.db).ExecContext(ctx,
		`UPDATE public.users
		 SET password_hash = $1, password_changed_at = $2, token_version = token_version + 1
		 WHERE id = $3`,
		hashed, now, userID,
	)
	return err
}

type UserSummary struct {
	ID                  int64  `json:"id"`
	Username            string `json:"username"`
	Name                string `json:"name"`
	Role                string `json:"role"`
	Status              string `json:"status"`
	LastLoginAt         string `json:"last_login_at"`
	PasswordChangedAt   string `json:"password_changed_at"`
	CreatedAt           string `json:"created_at"`
	MembershipPlan      string `json:"membership_plan"`       // effective plan code: free/pro
	MembershipActive    bool   `json:"membership_active"`     // active paid membership
	MembershipExpiresAt string `json:"membership_expires_at"` // stored expiry, empty if none
	MembershipExpired   bool   `json:"membership_expired"`    // active row whose expiry passed
	PointsBalance       int    `json:"points_balance"`
}

type ListUsersFilter struct {
	Query  string
	Role   string
	Status string
}

type UpdateUserInput struct {
	Name   *string
	Role   *string
	Status *string
}

const userSummarySelect = `SELECT u.id, u.username, u.name, u.role, u.status,
	COALESCE(u.last_login_at, ''), COALESCE(u.password_changed_at, ''), COALESCE(u.created_at, ''),
	COALESCE(m.plan_code, ''), COALESCE(m.status, ''), COALESCE(m.expires_at, ''),
	COALESCE(p.balance, 0)
	FROM public.users u
	LEFT JOIN public.user_memberships m ON m.user_id = u.id
	LEFT JOIN public.points_accounts p ON p.user_id = u.id`

func scanUserSummary(scanner interface{ Scan(...any) error }) (*UserSummary, error) {
	var u UserSummary
	var storedPlan, membershipStatus string
	err := scanner.Scan(
		&u.ID, &u.Username, &u.Name, &u.Role, &u.Status,
		&u.LastLoginAt, &u.PasswordChangedAt, &u.CreatedAt,
		&storedPlan, &membershipStatus, &u.MembershipExpiresAt, &u.PointsBalance,
	)
	if err != nil {
		return nil, err
	}
	u.MembershipPlan = "free"
	if storedPlan != "" {
		exp, hasExp := parseRFC3339(u.MembershipExpiresAt)
		switch {
		case membershipStatus == "active" && (!hasExp || time.Now().Before(exp)):
			u.MembershipPlan = storedPlan
			u.MembershipActive = true
		case membershipStatus == "active" && hasExp && !time.Now().Before(exp):
			u.MembershipExpired = true
		}
	}
	return &u, nil
}

func (s *UserService) ListUsers(ctx context.Context, filter ListUsersFilter) ([]UserSummary, error) {
	if s == nil || s.db == nil {
		return nil, ErrInvalidUser
	}
	where := []string{"1=1"}
	args := make([]any, 0, 3)
	if query := strings.TrimSpace(filter.Query); query != "" {
		args = append(args, "%"+query+"%")
		n := len(args)
		where = append(where, fmt.Sprintf("(u.username ILIKE $%d OR u.name ILIKE $%d)", n, n))
	}
	if role := strings.TrimSpace(filter.Role); role != "" {
		if role != auth.RoleAdmin && role != auth.RoleUser {
			return nil, ErrInvalidRole
		}
		args = append(args, role)
		where = append(where, fmt.Sprintf("u.role = $%d", len(args)))
	}
	if status := strings.TrimSpace(filter.Status); status != "" {
		if status != auth.StatusActive && status != auth.StatusDisabled {
			return nil, fmt.Errorf("%w: status %q", ErrInvalidUser, status)
		}
		args = append(args, status)
		where = append(where, fmt.Sprintf("u.status = $%d", len(args)))
	}
	rows, err := userQ(ctx, s.db).QueryContext(ctx,
		userSummarySelect+` WHERE `+strings.Join(where, " AND ")+` ORDER BY u.id ASC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := make([]UserSummary, 0)
	for rows.Next() {
		u, err := scanUserSummary(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, *u)
	}
	return list, rows.Err()
}

func (s *UserService) getUserSummary(ctx context.Context, id int64) (*UserSummary, error) {
	u, err := scanUserSummary(userQ(ctx, s.db).QueryRowContext(ctx,
		userSummarySelect+` WHERE u.id = $1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUserNotFound
	}
	return u, err
}

func (s *UserService) countActiveAdmins(ctx context.Context) (int, error) {
	var count int
	err := userQ(ctx, s.db).QueryRowContext(ctx,
		`SELECT count(*) FROM public.users WHERE role = 'admin' AND status = 'active'`,
	).Scan(&count)
	return count, err
}

// UpdateUser edits display name, role and/or status. It refuses to disable
// yourself or to remove the last active administrator.
func (s *UserService) UpdateUser(ctx context.Context, actorID, targetID int64, in UpdateUserInput) (*UserSummary, error) {
	if s == nil || s.db == nil || targetID <= 0 {
		return nil, ErrInvalidUser
	}
	target, err := s.getUserSummary(ctx, targetID)
	if err != nil {
		return nil, err
	}
	newName, newRole, newStatus := target.Name, target.Role, target.Status
	if in.Name != nil {
		v := strings.TrimSpace(*in.Name)
		if v == "" {
			return nil, fmt.Errorf("%w: name is required", ErrInvalidUser)
		}
		newName = v
	}
	if in.Role != nil {
		v := strings.TrimSpace(*in.Role)
		if v != auth.RoleAdmin && v != auth.RoleUser {
			return nil, ErrInvalidRole
		}
		newRole = v
	}
	if in.Status != nil {
		v := strings.TrimSpace(*in.Status)
		if v != auth.StatusActive && v != auth.StatusDisabled {
			return nil, fmt.Errorf("%w: status %q", ErrInvalidUser, v)
		}
		newStatus = v
	}
	if actorID == targetID && target.Status == auth.StatusActive && newStatus == auth.StatusDisabled {
		return nil, ErrCannotDisableSelf
	}
	if target.Role == auth.RoleAdmin && target.Status == auth.StatusActive &&
		(newRole != auth.RoleAdmin || newStatus != auth.StatusActive) {
		count, err := s.countActiveAdmins(ctx)
		if err != nil {
			return nil, err
		}
		if count <= 1 {
			return nil, ErrLastAdmin
		}
	}
	if _, err := userQ(ctx, s.db).ExecContext(ctx,
		`UPDATE public.users SET name = $1, role = $2, status = $3 WHERE id = $4`,
		newName, newRole, newStatus, targetID,
	); err != nil {
		return nil, err
	}
	return s.getUserSummary(ctx, targetID)
}

// ResetPassword writes a new bcrypt hash and invalidates every token of the
// target user by bumping token_version.
func (s *UserService) ResetPassword(ctx context.Context, targetID int64, newPassword string) error {
	if s == nil || s.db == nil || targetID <= 0 {
		return ErrInvalidUser
	}
	if newPassword == "" {
		return fmt.Errorf("%w: new password is required", ErrInvalidUser)
	}
	if _, err := s.getUserSummary(ctx, targetID); err != nil {
		return err
	}
	hashed, err := auth.HashPassword(newPassword)
	if err != nil {
		return fmt.Errorf("%w: password could not be hashed", ErrInvalidUser)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = userQ(ctx, s.db).ExecContext(ctx,
		`UPDATE public.users
		 SET password_hash = $1, password_changed_at = $2, token_version = token_version + 1
		 WHERE id = $3`,
		hashed, now, targetID,
	)
	return err
}

// DeleteUser removes the user row, cascades identity bindings and drops the
// user's isolated schema. Self-deletion and deleting the last active admin are
// forbidden.
func (s *UserService) DeleteUser(ctx context.Context, actorID, targetID int64) error {
	if s == nil || s.db == nil || targetID <= 0 {
		return ErrInvalidUser
	}
	if actorID == targetID {
		return ErrCannotDeleteSelf
	}
	target, err := s.getUserSummary(ctx, targetID)
	if err != nil {
		return err
	}
	if target.Role == auth.RoleAdmin && target.Status == auth.StatusActive {
		count, err := s.countActiveAdmins(ctx)
		if err != nil {
			return err
		}
		if count <= 1 {
			return ErrLastAdmin
		}
	}
	schema := appdb.SchemaName(targetID)
	if err := appdb.ValidateSchemaName(schema); err != nil {
		return err
	}
	var tx *sql.Tx
	if conn := appdb.ConnFromContext(ctx); conn != nil {
		tx, err = conn.BeginTx(ctx, nil)
	} else {
		tx, err = s.db.BeginTx(ctx, nil)
	}
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DROP SCHEMA IF EXISTS `+appdb.QuoteIdent(schema)+` CASCADE`); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM public.users WHERE id = $1`, targetID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrUserNotFound
	}
	return tx.Commit()
}

const registrationSettingKey = "registration_enabled"

func (s *UserService) RegistrationEnabled(ctx context.Context) (bool, error) {
	if s == nil || s.db == nil {
		return false, ErrInvalidUser
	}
	var value string
	err := userQ(ctx, s.db).QueryRowContext(ctx,
		`SELECT value FROM public.app_settings WHERE key = $1`, registrationSettingKey,
	).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return strings.EqualFold(strings.TrimSpace(value), "true"), nil
}

func (s *UserService) SetRegistrationEnabled(ctx context.Context, enabled bool) error {
	if s == nil || s.db == nil {
		return ErrInvalidUser
	}
	value := "false"
	if enabled {
		value = "true"
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := userQ(ctx, s.db).ExecContext(ctx,
		`INSERT INTO public.app_settings (key, value, updated_at)
		 VALUES ($1, $2, $3)
		 ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = EXCLUDED.updated_at`,
		registrationSettingKey, value, now,
	)
	return err
}

// RegisterUser creates a normal user only when self-registration is enabled.
func (s *UserService) RegisterUser(ctx context.Context, username, password, name string) (*auth.User, error) {
	enabled, err := s.RegistrationEnabled(ctx)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, ErrRegistrationDisabled
	}
	return s.CreateUser(ctx, CreateUserInput{
		Username: username,
		Password: password,
		Name:     name,
		Role:     auth.RoleUser,
	})
}

// UpdateOwnProfile lets any signed-in user change only their own display name.
func (s *UserService) UpdateOwnProfile(ctx context.Context, userID int64, name string) (*auth.User, error) {
	if s == nil || s.db == nil || userID <= 0 {
		return nil, ErrInvalidUser
	}
	clean := strings.TrimSpace(name)
	if clean == "" {
		return nil, fmt.Errorf("%w: name is required", ErrInvalidUser)
	}
	var u auth.User
	err := userQ(ctx, s.db).QueryRowContext(ctx,
		`UPDATE public.users SET name = $1 WHERE id = $2
		 RETURNING id, username, name, role, status`,
		clean, userID,
	).Scan(&u.ID, &u.Username, &u.Name, &u.Role, &u.Status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}
