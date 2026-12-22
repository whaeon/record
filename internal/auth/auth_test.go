package auth_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/whaeon/record/internal/auth"
	appdb "github.com/whaeon/record/internal/db"
	"github.com/whaeon/record/internal/service"
)

func openAuthTestDB(t *testing.T) *sql.DB {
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

func createTestUser(t *testing.T, database *sql.DB, users *service.UserService, username, password, role string) *auth.User {
	t.Helper()
	u, err := users.CreateUser(context.Background(), service.CreateUserInput{
		Username: username,
		Password: password,
		Name:     username,
		Role:     role,
	})
	if err != nil {
		t.Fatalf("create test user %s: %v", username, err)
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

func doJSONRequest(t *testing.T, router http.Handler, method, path string, body any, token string, cookie *http.Cookie) *httptest.ResponseRecorder {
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
	if cookie != nil {
		req.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func newAuthTestRouter(authn *auth.CookieAuth) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/api/login", authn.HandleLogin)
	r.POST("/api/logout", authn.HandleLogout)
	r.GET("/api/me", authn.HandleMe)
	r.GET("/protected", auth.Middleware(authn), func(c *gin.Context) {
		u, ok := auth.UserFromContext(c.Request.Context())
		if !ok || u == nil {
			c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"id": u.ID, "role": u.Role})
	})
	r.GET("/admin-only", auth.Middleware(authn), auth.AdminOnly(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	return r
}

func loginForToken(t *testing.T, router http.Handler, username, password string) (string, *http.Cookie) {
	t.Helper()
	w := doJSONRequest(t, router, http.MethodPost, "/api/login", map[string]string{
		"username": username,
		"password": password,
	}, "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("login %s status=%d body=%s", username, w.Code, w.Body.String())
	}
	var resp auth.LoginResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode login response: %v", err)
	}
	if resp.Token == "" || resp.ID <= 0 || resp.Role == "" || resp.Status != auth.StatusActive {
		t.Fatalf("unexpected login response: %+v", resp)
	}
	var sid *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == "sid" {
			sid = c
		}
	}
	if sid == nil || sid.Value == "" || !sid.HttpOnly {
		t.Fatalf("login did not set HttpOnly sid cookie: %+v", w.Result().Cookies())
	}
	return resp.Token, sid
}

func TestAuthMiddlewareBearerRoleAndPasswordInvalidation(t *testing.T) {
	database := openAuthTestDB(t)
	users := service.NewUserService(database)
	username := fmt.Sprintf("auth_user_%d", time.Now().UnixNano())
	password := "old-pass-123"
	u := createTestUser(t, database, users, username, password, auth.RoleUser)
	adminUsername := fmt.Sprintf("auth_admin_%d", time.Now().UnixNano())
	admin := createTestUser(t, database, users, adminUsername, "admin-pass-123", auth.RoleAdmin)
	_ = admin

	authn := auth.NewCookie(database, []byte("auth-test-secret"))
	router := newAuthTestRouter(authn)

	// No credentials: protected endpoints return 401.
	if w := doJSONRequest(t, router, http.MethodGet, "/protected", nil, "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("no credentials status=%d body=%s", w.Code, w.Body.String())
	}
	// Malformed bearer header is not silently downgraded to cookie auth.
	if w := doJSONRequest(t, router, http.MethodGet, "/protected", nil, "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", w.Code)
	}

	userToken, userCookie := loginForToken(t, router, username, password)

	// Cookie session and bearer token both resolve the same user.
	w := doJSONRequest(t, router, http.MethodGet, "/api/me", nil, "", userCookie)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"role":"user"`) || !strings.Contains(w.Body.String(), `"status":"active"`) {
		t.Fatalf("/api/me with cookie status=%d body=%s", w.Code, w.Body.String())
	}
	w = doJSONRequest(t, router, http.MethodGet, "/api/me", nil, userToken, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"username":"`+username+`"`) {
		t.Fatalf("/api/me with bearer status=%d body=%s", w.Code, w.Body.String())
	}
	w = doJSONRequest(t, router, http.MethodGet, "/protected", nil, userToken, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"id":`+fmt.Sprint(u.ID)) {
		t.Fatalf("bearer protected status=%d body=%s", w.Code, w.Body.String())
	}

	// Ordinary users get 403 on admin-only endpoints.
	w = doJSONRequest(t, router, http.MethodGet, "/admin-only", nil, userToken, nil)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"code":"forbidden"`) {
		t.Fatalf("normal user admin-only status=%d body=%s", w.Code, w.Body.String())
	}
	adminToken, _ := loginForToken(t, router, adminUsername, "admin-pass-123")
	if w := doJSONRequest(t, router, http.MethodGet, "/admin-only", nil, adminToken, nil); w.Code != http.StatusOK {
		t.Fatalf("admin-only status=%d body=%s", w.Code, w.Body.String())
	}

	// Password change invalidates all previously issued cookie/bearer tokens.
	if err := users.ChangePassword(context.Background(), u.ID, password, "new-pass-456"); err != nil {
		t.Fatalf("change password: %v", err)
	}
	if w := doJSONRequest(t, router, http.MethodGet, "/api/me", nil, userToken, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("old bearer after password change status=%d body=%s", w.Code, w.Body.String())
	}
	if w := doJSONRequest(t, router, http.MethodGet, "/api/me", nil, "", userCookie); w.Code != http.StatusUnauthorized {
		t.Fatalf("old cookie after password change status=%d body=%s", w.Code, w.Body.String())
	}
	if w := doJSONRequest(t, router, http.MethodPost, "/api/login", map[string]string{
		"username": username, "password": password,
	}, "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("old password login status=%d body=%s", w.Code, w.Body.String())
	}
	newToken, _ := loginForToken(t, router, username, "new-pass-456")

	// Disabling the user rejects existing tokens immediately and blocks login.
	if _, err := database.ExecContext(context.Background(), `UPDATE public.users SET status = 'disabled' WHERE id = $1`, u.ID); err != nil {
		t.Fatalf("disable user: %v", err)
	}
	if w := doJSONRequest(t, router, http.MethodGet, "/api/me", nil, newToken, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("disabled bearer status=%d body=%s", w.Code, w.Body.String())
	}
	if w := doJSONRequest(t, router, http.MethodPost, "/api/login", map[string]string{
		"username": username, "password": "new-pass-456",
	}, "", nil); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"code":"account_disabled"`) {
		t.Fatalf("disabled login status=%d body=%s", w.Code, w.Body.String())
	}
}
