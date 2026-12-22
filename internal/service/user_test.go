package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/whaeon/record/internal/auth"
	appdb "github.com/whaeon/record/internal/db"
)

func openUserServiceTestDB(t *testing.T) *sql.DB {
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
		_ = database.Close()
		t.Skipf("database unavailable: %v", err)
	}
	if err := appdb.EnsureAuthSchema(context.Background(), database); err != nil {
		_ = database.Close()
		t.Fatalf("ensure auth schema: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	return database
}

func TestLastAdminAndSelfProtection(t *testing.T) {
	database := openUserServiceTestDB(t)
	users := NewUserService(database)
	username := fmt.Sprintf("svc_admin_%d", time.Now().UnixNano())
	admin, err := users.CreateUser(context.Background(), CreateUserInput{
		Username: username, Password: "admin-pass-123", Name: "Admin", Role: auth.RoleAdmin,
	})
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = database.ExecContext(ctx, `DELETE FROM public.users WHERE id = $1`, admin.ID)
		schema := appdb.SchemaName(admin.ID)
		if appdb.ValidateSchemaName(schema) == nil {
			_, _ = database.ExecContext(ctx, `DROP SCHEMA IF EXISTS `+appdb.QuoteIdent(schema)+` CASCADE`)
		}
	})

	conn, err := database.Conn(context.Background())
	if err != nil {
		t.Fatalf("conn: %v", err)
	}
	defer conn.Close()
	tx, err := conn.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	defer tx.Rollback()
	ctx := appdb.ContextWithConn(context.Background(), conn)
	// Isolate this admin as the only active admin inside the transaction.
	if _, err := tx.ExecContext(ctx,
		`UPDATE public.users SET status = 'disabled' WHERE role = 'admin' AND status = 'active' AND id <> $1`,
		admin.ID,
	); err != nil {
		t.Fatalf("disable other admins in tx: %v", err)
	}

	role := auth.RoleUser
	if _, err := users.UpdateUser(ctx, admin.ID, admin.ID, UpdateUserInput{Role: &role}); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("demote last admin err=%v, want ErrLastAdmin", err)
	}
	disabled := auth.StatusDisabled
	if _, err := users.UpdateUser(ctx, admin.ID, admin.ID, UpdateUserInput{Status: &disabled}); !errors.Is(err, ErrCannotDisableSelf) {
		t.Fatalf("disable self err=%v, want ErrCannotDisableSelf", err)
	}
	if err := users.DeleteUser(ctx, admin.ID, admin.ID); !errors.Is(err, ErrCannotDeleteSelf) {
		t.Fatalf("delete self err=%v, want ErrCannotDeleteSelf", err)
	}
}
