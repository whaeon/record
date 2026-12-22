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
	"github.com/whaeon/record/internal/service"
)

func newUserAdminTestRouter(t *testing.T) (*gin.Engine, *service.UserService, *sql.DB, string, int64) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	database := openUserTestDB(t)
	users := service.NewUserService(database)
	authn := auth.NewCookie(database, []byte("handler-admin-test-secret"))
	adminUsername := fmt.Sprintf("admin_mgmt_%d", time.Now().UnixNano())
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
	token := userTestLogin(t, r, adminUsername, "admin-pass-123")
	return r, users, database, token, admin.ID
}

func TestAdminUserManagementAndProtectionRules(t *testing.T) {
	r, _, database, adminToken, adminID := newUserAdminTestRouter(t)

	normalUsername := fmt.Sprintf("managed_%d", time.Now().UnixNano())
	normalPassword := "user-pass-123"
	w := userTestAdminRequest(t, r, http.MethodPost, "/api/admin/users", adminToken, map[string]string{
		"username": normalUsername, "password": normalPassword, "name": "被管理用户", "role": "user",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create user status=%d body=%s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "password_hash") {
		t.Fatalf("create user leaked password_hash: %s", w.Body.String())
	}
	var created auth.User
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created user: %v", err)
	}
	t.Cleanup(func() { cleanupTestUser(database, created.ID) })

	// List + search/filter returns user summaries without password hashes.
	w = userTestAdminRequest(t, r, http.MethodGet, "/api/admin/users?q="+normalUsername, adminToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list users status=%d body=%s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "password_hash") || !strings.Contains(w.Body.String(), normalUsername) {
		t.Fatalf("list users body unexpected: %s", w.Body.String())
	}
	var listed []service.UserSummary
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list users: %v", err)
	}
	if len(listed) != 1 || listed[0].ID != created.ID || listed[0].Role != auth.RoleUser {
		t.Fatalf("search result = %+v", listed)
	}

	// Edit display name and promote to admin, then demote back to user.
	w = userTestAdminRequest(t, r, http.MethodPut, fmt.Sprintf("/api/admin/users/%d", created.ID), adminToken, map[string]string{
		"name": "管理员甲", "role": "admin",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("promote user status=%d body=%s", w.Code, w.Body.String())
	}
	var updated service.UserSummary
	if err := json.Unmarshal(w.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode updated user: %v", err)
	}
	if updated.Name != "管理员甲" || updated.Role != auth.RoleAdmin {
		t.Fatalf("updated user = %+v", updated)
	}
	w = userTestAdminRequest(t, r, http.MethodPut, fmt.Sprintf("/api/admin/users/%d", created.ID), adminToken, map[string]string{
		"role": "user",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("demote user status=%d body=%s", w.Code, w.Body.String())
	}

	// Logged-in user token can update its own display name, and is rejected immediately after disable.
	userToken := userTestLogin(t, r, normalUsername, normalPassword)
	if w := userTestAdminRequest(t, r, http.MethodPut, "/api/me", userToken, map[string]string{
		"name": "个人显示名",
	}); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"name":"个人显示名"`) {
		t.Fatalf("update own profile status=%d body=%s", w.Code, w.Body.String())
	}
	w = userTestAdminRequest(t, r, http.MethodPut, fmt.Sprintf("/api/admin/users/%d", created.ID), adminToken, map[string]string{
		"status": "disabled",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("disable user status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userTestAdminRequest(t, r, http.MethodGet, "/api/me", userToken, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("disabled user token /api/me status=%d, want 401", w.Code)
	}
	if w := userTestAdminRequest(t, r, http.MethodPost, "/api/login", "", map[string]string{
		"username": normalUsername, "password": normalPassword,
	}); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"code":"account_disabled"`) {
		t.Fatalf("disabled login status=%d body=%s", w.Code, w.Body.String())
	}

	// Re-enable, then reset password invalidates the old token.
	w = userTestAdminRequest(t, r, http.MethodPut, fmt.Sprintf("/api/admin/users/%d", created.ID), adminToken, map[string]string{
		"status": "active",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("enable user status=%d body=%s", w.Code, w.Body.String())
	}
	userToken = userTestLogin(t, r, normalUsername, normalPassword)
	w = userTestAdminRequest(t, r, http.MethodPost, fmt.Sprintf("/api/admin/users/%d/reset-password", created.ID), adminToken, map[string]string{
		"new_password": "reset-pass-456",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("reset password status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userTestAdminRequest(t, r, http.MethodGet, "/api/me", userToken, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("old token after reset status=%d, want 401", w.Code)
	}
	if w := userTestAdminRequest(t, r, http.MethodPost, "/api/login", "", map[string]string{
		"username": normalUsername, "password": normalPassword,
	}); w.Code != http.StatusUnauthorized {
		t.Fatalf("old password after reset status=%d, want 401", w.Code)
	}
	newToken := userTestLogin(t, r, normalUsername, "reset-pass-456")

	// Protection: cannot disable/delete self.
	if w := userTestAdminRequest(t, r, http.MethodPut, fmt.Sprintf("/api/admin/users/%d", adminID), adminToken, map[string]string{
		"status": "disabled",
	}); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"code":"cannot_disable_self"`) {
		t.Fatalf("disable self status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userTestAdminRequest(t, r, http.MethodDelete, fmt.Sprintf("/api/admin/users/%d", adminID), adminToken, nil); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"code":"cannot_delete_self"`) {
		t.Fatalf("delete self status=%d body=%s", w.Code, w.Body.String())
	}

	// Delete user drops the row, invalidates tokens and removes the user schema.
	schema := appdb.SchemaName(created.ID)
	if w := userTestAdminRequest(t, r, http.MethodDelete, fmt.Sprintf("/api/admin/users/%d", created.ID), adminToken, nil); w.Code != http.StatusOK {
		t.Fatalf("delete user status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userTestAdminRequest(t, r, http.MethodGet, "/api/me", newToken, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("deleted user token status=%d, want 401", w.Code)
	}
	var schemaCount int
	if err := database.QueryRowContext(context.Background(),
		`SELECT count(*) FROM information_schema.schemata WHERE schema_name = $1`, schema,
	).Scan(&schemaCount); err != nil {
		t.Fatalf("inspect dropped schema: %v", err)
	}
	if schemaCount != 0 {
		t.Fatalf("schema %s still exists after delete", schema)
	}
}

func TestRegistrationSwitchAndPublicRegister(t *testing.T) {
	r, _, database, adminToken, _ := newUserAdminTestRouter(t)
	t.Cleanup(func() {
		_, _ = database.ExecContext(context.Background(), `DELETE FROM public.app_settings WHERE key = 'registration_enabled'`)
	})

	// Default is closed: public status false, admin config false, register rejected.
	if w := userTestAdminRequest(t, r, http.MethodGet, "/api/registration", "", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"enabled":false`) {
		t.Fatalf("public registration status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userTestAdminRequest(t, r, http.MethodGet, "/api/admin/registration", adminToken, nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"enabled":false`) {
		t.Fatalf("admin registration status=%d body=%s", w.Code, w.Body.String())
	}
	username := fmt.Sprintf("reg_%d", time.Now().UnixNano())
	w := userTestAdminRequest(t, r, http.MethodPost, "/api/register", "", map[string]string{
		"username": username, "password": "reg-pass-123", "name": "注册用户",
	})
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"code":"registration_disabled"`) {
		t.Fatalf("register while disabled status=%d body=%s", w.Code, w.Body.String())
	}

	// Admin enables self-registration; public status updates and register creates a normal user.
	if w := userTestAdminRequest(t, r, http.MethodPut, "/api/admin/registration", adminToken, map[string]bool{"enabled": true}); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"enabled":true`) {
		t.Fatalf("enable registration status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userTestAdminRequest(t, r, http.MethodGet, "/api/registration", "", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"enabled":true`) {
		t.Fatalf("public registration enabled status=%d body=%s", w.Code, w.Body.String())
	}
	w = userTestAdminRequest(t, r, http.MethodPost, "/api/register", "", map[string]string{
		"username": username, "password": "reg-pass-123", "name": "注册用户",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("register status=%d body=%s", w.Code, w.Body.String())
	}
	var created auth.User
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode register response: %v", err)
	}
	t.Cleanup(func() { cleanupTestUser(database, created.ID) })
	if created.Role != auth.RoleUser || created.Status != auth.StatusActive {
		t.Fatalf("registered user = %+v", created)
	}
	var tableCount int
	if err := database.QueryRowContext(context.Background(),
		`SELECT count(*) FROM information_schema.tables WHERE table_schema = $1 AND table_name = 'strategies'`,
		appdb.SchemaName(created.ID),
	).Scan(&tableCount); err != nil {
		t.Fatalf("inspect registered user schema: %v", err)
	}
	if tableCount != 1 {
		t.Fatalf("registered user schema missing strategies table")
	}

	// Registered normal user cannot access admin APIs, including registration config.
	userToken := userTestLogin(t, r, username, "reg-pass-123")
	if w := userTestAdminRequest(t, r, http.MethodGet, "/api/admin/users", userToken, nil); w.Code != http.StatusForbidden {
		t.Fatalf("normal user list users status=%d body=%s, want 403", w.Code, w.Body.String())
	}
	if w := userTestAdminRequest(t, r, http.MethodPut, "/api/admin/registration", userToken, map[string]bool{"enabled": false}); w.Code != http.StatusForbidden {
		t.Fatalf("normal user update registration status=%d body=%s, want 403", w.Code, w.Body.String())
	}

	// Admin closes registration again; new registration is rejected.
	if w := userTestAdminRequest(t, r, http.MethodPut, "/api/admin/registration", adminToken, map[string]bool{"enabled": false}); w.Code != http.StatusOK {
		t.Fatalf("disable registration status=%d body=%s", w.Code, w.Body.String())
	}
	w = userTestAdminRequest(t, r, http.MethodPost, "/api/register", "", map[string]string{
		"username": username + "_2", "password": "reg-pass-123",
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("register after close status=%d body=%s", w.Code, w.Body.String())
	}
}
