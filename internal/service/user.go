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
)

// UserService owns user credential mutations that need coordinated updates to
// public.users and the per-user business schema.
type UserService struct {
	db *sql.DB
}

func NewUserService(database *sql.DB) *UserService {
	return &UserService{db: database}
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
	err = s.db.QueryRowContext(ctx,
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
	err := s.db.QueryRowContext(ctx,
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
	if !auth.CheckPassword(hash, currentPassword) {
		return ErrInvalidCurrentPassword
	}
	hashed, err := auth.HashPassword(newPassword)
	if err != nil {
		return fmt.Errorf("%w: password could not be hashed", ErrInvalidUser)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = s.db.ExecContext(ctx,
		`UPDATE public.users
		 SET password_hash = $1, password_changed_at = $2, token_version = token_version + 1
		 WHERE id = $3`,
		hashed, now, userID,
	)
	return err
}
