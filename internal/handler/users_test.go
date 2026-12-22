package handler

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/whaeon/record/internal/auth"
	appdb "github.com/whaeon/record/internal/db"
	"github.com/whaeon/record/internal/service"
)

func openUserTestDB(t *testing.T) *sql.DB {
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

func cleanupTestUser(database *sql.DB, userID int64) {
	ctx := context.Background()
	_, _ = database.ExecContext(ctx, `DELETE FROM public.users WHERE id = $1`, userID)
	schema := appdb.SchemaName(userID)
	if appdb.ValidateSchemaName(schema) == nil {
		_, _ = database.ExecContext(ctx, `DROP SCHEMA IF EXISTS `+appdb.QuoteIdent(schema)+` CASCADE`)
	}
}

func userTestLogin(t *testing.T, router http.Handler, username, password string) string {
	t.Helper()
	raw, _ := json.Marshal(map[string]string{"username": username, "password": password})
	req := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("login %s status=%d body=%s", username, w.Code, w.Body.String())
	}
	var out auth.LoginResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode login: %v", err)
	}
	return out.Token
}

func userTestAdminRequest(t *testing.T, router http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func TestAdminCreateUserInitializesSchemaAndPermissions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	database := openUserTestDB(t)
	users := service.NewUserService(database)
	authn := auth.NewCookie(database, []byte("handler-test-secret"))

	adminUsername := fmt.Sprintf("admin_route_%d", time.Now().UnixNano())
	admin, err := users.CreateUser(context.Background(), service.CreateUserInput{
		Username: adminUsername, Password: "admin-pass-123", Name: "Admin", Role: auth.RoleAdmin,
	})
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
	t.Cleanup(func() { cleanupTestUser(database, admin.ID) })

	h := New(nil, users)
	r := gin.New()
	h.RegisterPublic(r, authn)
	h.Register(r, auth.Middleware(authn), appdb.WithUserSchema(database))

	adminToken := userTestLogin(t, r, adminUsername, "admin-pass-123")

	username := fmt.Sprintf("normal_%d", time.Now().UnixNano())
	password := "user-pass-123"
	w := userTestAdminRequest(t, r, http.MethodPost, "/api/admin/users", adminToken, map[string]string{
		"username": username, "password": password, "name": "普通用户", "role": "user",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("admin create user status=%d body=%s", w.Code, w.Body.String())
	}
	var created auth.User
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created user: %v", err)
	}
	t.Cleanup(func() { cleanupTestUser(database, created.ID) })
	if created.ID <= 0 || created.Role != auth.RoleUser || created.Status != auth.StatusActive {
		t.Fatalf("unexpected created user: %+v", created)
	}

	// The new user gets an isolated user_<id> schema with the business tables.
	schema := appdb.SchemaName(created.ID)
	var tables int
	if err := database.QueryRowContext(context.Background(),
		`SELECT count(*) FROM information_schema.tables WHERE table_schema = $1 AND table_name IN ('strategies','strategy_revisions','review_notes','backtest_runs')`,
		schema,
	).Scan(&tables); err != nil {
		t.Fatalf("inspect user schema: %v", err)
	}
	if tables != 4 {
		t.Fatalf("schema %s business tables = %d, want 4", schema, tables)
	}
	var strategies int
	if err := database.QueryRowContext(context.Background(), `SELECT count(*) FROM `+appdb.QuoteIdent(schema)+`.strategies`).Scan(&strategies); err != nil {
		t.Fatalf("query isolated strategies: %v", err)
	}
	if strategies != 0 {
		t.Fatalf("new user schema starts with %d strategies, want 0", strategies)
	}

	// The new user can log in, change its own password, and gets 403 on admin APIs.
	userToken := userTestLogin(t, r, username, password)
	if w := userTestAdminRequest(t, r, http.MethodGet, "/api/me", userToken, nil); w.Code != http.StatusOK {
		t.Fatalf("new user /api/me status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userTestAdminRequest(t, r, http.MethodPost, "/api/me/password", userToken, map[string]string{
		"current_password": "wrong-current", "new_password": "user-pass-456",
	}); w.Code != http.StatusBadRequest {
		t.Fatalf("wrong current password status=%d body=%s, want 400", w.Code, w.Body.String())
	}
	if w := userTestAdminRequest(t, r, http.MethodPost, "/api/me/password", userToken, map[string]string{
		"current_password": password, "new_password": "user-pass-456",
	}); w.Code != http.StatusOK {
		t.Fatalf("change password status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userTestAdminRequest(t, r, http.MethodGet, "/api/me", userToken, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("old token after password change status=%d, want 401", w.Code)
	}
	userToken = userTestLogin(t, r, username, "user-pass-456")
	if w := userTestAdminRequest(t, r, http.MethodGet, "/api/me", userToken, nil); w.Code != http.StatusOK {
		t.Fatalf("new password token /api/me status=%d body=%s", w.Code, w.Body.String())
	}
	for _, path := range []string{"/api/admin/parse/grammars", "/api/datasource/coverage", "/api/schedule/config"} {
		if w := userTestAdminRequest(t, r, http.MethodGet, path, userToken, nil); w.Code != http.StatusForbidden {
			t.Fatalf("normal user %s status=%d body=%s, want 403", path, w.Code, w.Body.String())
		}
	}
	if w := userTestAdminRequest(t, r, http.MethodPost, "/api/admin/users", userToken, map[string]string{
		"username": username + "_x", "password": "x-pass-123",
	}); w.Code != http.StatusForbidden {
		t.Fatalf("normal user create user status=%d body=%s, want 403", w.Code, w.Body.String())
	}
}
