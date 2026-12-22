package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/whaeon/record/internal/auth"
	appdb "github.com/whaeon/record/internal/db"
	"github.com/whaeon/record/internal/service"
)

func TestWechatPlatformLoginHTTPFlow(t *testing.T) {
	gin.SetMode(gin.TestMode)
	database := openUserTestDB(t)
	users := service.NewUserService(database)
	const fixedOpenID = "wx-openid-fixed"
	wx := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"openid": fixedOpenID, "unionid": "union-fixed"})
	}))
	defer wx.Close()
	platformAuth := service.NewPlatformAuthService(database, service.NewWechatProvider("wx-app", "wx-secret", wx.URL, false, wx.Client()))

	authn := auth.NewCookie(database, []byte("wechat-platform-test-secret"))
	h := New(nil, users)
	h.SetPlatformAuthService(platformAuth)
	r := gin.New()
	h.RegisterPublic(r, authn)
	h.Register(r, auth.Middleware(authn), appdb.WithUserSchema(database))

	w := userTestAdminRequest(t, r, http.MethodGet, "/api/miniprogram/auth/config", "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"configured":true`) || !strings.Contains(w.Body.String(), `"dev_login":false`) {
		t.Fatalf("auth config status=%d body=%s", w.Code, w.Body.String())
	}

	w = userTestAdminRequest(t, r, http.MethodPost, "/api/miniprogram/auth/wechat/login", "", map[string]any{"code": "code-1"})
	if w.Code != http.StatusOK {
		t.Fatalf("wechat login status=%d body=%s", w.Code, w.Body.String())
	}
	var login struct {
		ID         int64  `json:"id"`
		Username   string `json:"username"`
		Role       string `json:"role"`
		Status     string `json:"status"`
		Token      string `json:"token"`
		Provider   string `json:"provider"`
		Registered bool   `json:"registered"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &login); err != nil {
		t.Fatalf("decode wechat login: %v", err)
	}
	if login.ID <= 0 || login.Token == "" || login.Role != auth.RoleUser || !login.Registered || login.Provider != "wechat" {
		t.Fatalf("wechat login body = %+v", login)
	}
	t.Cleanup(func() { cleanupTestUser(database, login.ID) })

	// The returned Bearer token must work on protected endpoints.
	w = userTestAdminRequest(t, r, http.MethodGet, "/api/me", login.Token, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), fmt.Sprintf(`"id":%d`, login.ID)) {
		t.Fatalf("wechat bearer /api/me status=%d body=%s", w.Code, w.Body.String())
	}
	// Repeat login returns the same account and registered=false.
	w = userTestAdminRequest(t, r, http.MethodPost, "/api/miniprogram/auth/wechat/login", "", map[string]any{"code": "code-2"})
	if w.Code != http.StatusOK {
		t.Fatalf("repeat wechat login status=%d body=%s", w.Code, w.Body.String())
	}
	var again struct {
		ID         int64 `json:"id"`
		Registered bool  `json:"registered"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &again); err != nil {
		t.Fatalf("decode repeat login: %v", err)
	}
	if again.ID != login.ID || again.Registered {
		t.Fatalf("repeat login = %+v, first id=%d", again, login.ID)
	}

	// A platform-created account starts without a password; the authenticated
	// user can set an initial password and then log in with username/password.
	w = userTestAdminRequest(t, r, http.MethodPost, "/api/me/password", login.Token, map[string]string{
		"current_password": "", "new_password": "mini-pass-123",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("set initial password status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userTestAdminRequest(t, r, http.MethodGet, "/api/me", login.Token, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("old token after initial password status=%d, want 401", w.Code)
	}
	w = userTestAdminRequest(t, r, http.MethodPost, "/api/login", "", map[string]string{
		"username": login.Username, "password": "mini-pass-123",
	})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"token":"`) {
		t.Fatalf("password login after initial set status=%d body=%s", w.Code, w.Body.String())
	}
}
