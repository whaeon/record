package service

import (
	"context"
	"database/sql"
	"fmt"

	appdb "github.com/whaeon/record/internal/db"
)

// withUserSchemaConn runs fn against a dedicated connection whose search_path
// is pinned to user_<userID>. Request handlers already bind the caller's schema
// through db.WithUserSchema; background tasks must use this explicit binding
// instead of relying on (or retaining) an HTTP request context.
func withUserSchemaConn(
	ctx context.Context,
	database *sql.DB,
	userID int64,
	fn func(context.Context) error,
) error {
	if database == nil {
		return fmt.Errorf("database is unavailable")
	}
	if userID <= 0 {
		return fmt.Errorf("invalid user id %d", userID)
	}
	schema := appdb.SchemaName(userID)
	if err := appdb.ValidateSchemaName(schema); err != nil {
		return err
	}
	conn, err := database.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SET search_path TO public`)
		_ = conn.Close()
	}()
	if _, err := conn.ExecContext(ctx, `SET search_path TO `+appdb.QuoteIdent(schema)); err != nil {
		return err
	}
	return fn(appdb.ContextWithConn(ctx, conn))
}
