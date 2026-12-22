package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/whaeon/record/internal/auth"
	appdb "github.com/whaeon/record/internal/db"
	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/service"
)

type versionTestEnv struct {
	router     *gin.Engine
	adminToken string
	userToken  string
}

func newVersionTestEnv(t *testing.T) versionTestEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)
	database := openUserTestDB(t)
	users := service.NewUserService(database)
	versions := service.NewVersionService(database)

	admin, err := users.CreateUser(context.Background(), service.CreateUserInput{
		Username: fmt.Sprintf("ver_admin_%d", time.Now().UnixNano()),
		Password: "admin-pass-123",
		Name:     "Admin",
		Role:     auth.RoleAdmin,
	})
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
	t.Cleanup(func() { cleanupTestUser(database, admin.ID) })
	normal, err := users.CreateUser(context.Background(), service.CreateUserInput{
		Username: fmt.Sprintf("ver_user_%d", time.Now().UnixNano()),
		Password: "user-pass-123",
		Name:     "User",
		Role:     auth.RoleUser,
	})
	if err != nil {
		t.Fatalf("create normal user: %v", err)
	}
	t.Cleanup(func() { cleanupTestUser(database, normal.ID) })
	t.Cleanup(func() {
		_, _ = database.ExecContext(context.Background(),
			`DELETE FROM public.app_versions WHERE created_by = $1`, admin.ID)
	})

	authn := auth.NewCookie(database, []byte("version-test-secret"))
	h := New(nil, users)
	h.SetVersionService(versions)
	r := gin.New()
	h.RegisterPublic(r, authn)
	h.Register(r, auth.Middleware(authn), appdb.WithUserSchema(database))
	return versionTestEnv{
		router:     r,
		adminToken: userTestLogin(t, r, admin.Username, "admin-pass-123"),
		userToken:  userTestLogin(t, r, normal.Username, "user-pass-123"),
	}
}

func decodeVersionCheck(t *testing.T, body []byte) model.VersionCheckResult {
	t.Helper()
	var out model.VersionCheckResult
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode version check: %v body=%s", err, body)
	}
	return out
}

func TestVersionManagementPublishRollbackArchiveAndCheck(t *testing.T) {
	env := newVersionTestEnv(t)

	// Public check works without auth. Before anything is published there is no
	// active release, and drafts never influence the result.
	w := userTestAdminRequest(t, env.router, http.MethodGet,
		"/api/version/check?app=web&platform=web&current_version=1.0.0", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("public check before active status=%d body=%s", w.Code, w.Body.String())
	}
	check := decodeVersionCheck(t, w.Body.Bytes())
	if check.HasActive || !check.Compatible || check.UpdateAvailable || check.UpdateRequired {
		t.Fatalf("check before active = %+v", check)
	}
	if w := userTestAdminRequest(t, env.router, http.MethodGet,
		"/api/version/check?app=web&platform=web&current_version=bad", "", nil); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid check version status=%d body=%s, want 400", w.Code, w.Body.String())
	}

	// Create draft 1.0.0.
	w = userTestAdminRequest(t, env.router, http.MethodPost, "/api/admin/versions", env.adminToken, map[string]any{
		"app": "web", "platform": "web", "version": "1.0.0", "build": 100,
		"min_supported_version": "1.0.0", "api_compat_version": 1,
		"force_update": false, "release_notes": "首个版本",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create draft status=%d body=%s", w.Code, w.Body.String())
	}
	var v1 model.AppVersion
	if err := json.Unmarshal(w.Body.Bytes(), &v1); err != nil {
		t.Fatalf("decode v1: %v", err)
	}
	if v1.ID <= 0 || v1.Status != model.VersionStatusDraft || v1.PublishedAt != "" || v1.CreatedBy <= 0 {
		t.Fatalf("created draft = %+v", v1)
	}
	// Duplicate app/platform/version is rejected.
	if w := userTestAdminRequest(t, env.router, http.MethodPost, "/api/admin/versions", env.adminToken, map[string]any{
		"app": "web", "platform": "web", "version": "1.0.0",
	}); w.Code != http.StatusConflict {
		t.Fatalf("duplicate version status=%d body=%s, want 409", w.Code, w.Body.String())
	}
	// Draft does not affect public check.
	w = userTestAdminRequest(t, env.router, http.MethodGet,
		"/api/version/check?app=web&platform=web&current_version=1.0.0", "", nil)
	check = decodeVersionCheck(t, w.Body.Bytes())
	if check.HasActive || check.LatestVersion != "" {
		t.Fatalf("draft leaked into check: %+v", check)
	}

	// Publish v1; clients on v1 are compatible and up to date, older clients are
	// below min_supported_version so they are incompatible and need an update.
	if w := userTestAdminRequest(t, env.router, http.MethodPost,
		fmt.Sprintf("/api/admin/versions/%d/publish", v1.ID), env.adminToken, nil); w.Code != http.StatusOK {
		t.Fatalf("publish v1 status=%d body=%s", w.Code, w.Body.String())
	}
	w = userTestAdminRequest(t, env.router, http.MethodGet,
		"/api/version/check?app=web&platform=web&current_version=1.0.0", "", nil)
	check = decodeVersionCheck(t, w.Body.Bytes())
	if !check.HasActive || check.LatestVersion != "1.0.0" || !check.Compatible || check.UpdateAvailable || check.UpdateRequired {
		t.Fatalf("check current active = %+v", check)
	}
	w = userTestAdminRequest(t, env.router, http.MethodGet,
		"/api/version/check?app=web&platform=web&current_version=0.9.0", "", nil)
	check = decodeVersionCheck(t, w.Body.Bytes())
	if check.Compatible || !check.UpdateAvailable || !check.UpdateRequired {
		t.Fatalf("check incompatible current = %+v", check)
	}

	// Create and edit draft 1.1.0 with force_update. Editing a draft still does
	// not affect the active version served by check.
	w = userTestAdminRequest(t, env.router, http.MethodPost, "/api/admin/versions", env.adminToken, map[string]any{
		"app": "web", "platform": "web", "version": "1.1.0", "build": 110,
		"min_supported_version": "1.0.0", "api_compat_version": 2,
		"release_notes": "草稿",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create v2 draft status=%d body=%s", w.Code, w.Body.String())
	}
	var v2 model.AppVersion
	if err := json.Unmarshal(w.Body.Bytes(), &v2); err != nil {
		t.Fatalf("decode v2: %v", err)
	}
	w = userTestAdminRequest(t, env.router, http.MethodPut,
		fmt.Sprintf("/api/admin/versions/%d", v2.ID), env.adminToken, map[string]any{
			"min_supported_version": "0.9.0", "force_update": true, "release_notes": "强制更新说明",
		})
	if w.Code != http.StatusOK {
		t.Fatalf("update v2 status=%d body=%s", w.Code, w.Body.String())
	}
	var updated model.AppVersion
	if err := json.Unmarshal(w.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode updated v2: %v", err)
	}
	if !updated.ForceUpdate || updated.MinSupportedVersion != "0.9.0" || updated.ReleaseNotes != "强制更新说明" {
		t.Fatalf("updated v2 = %+v", updated)
	}
	w = userTestAdminRequest(t, env.router, http.MethodGet,
		"/api/version/check?app=web&platform=web&current_version=1.0.0", "", nil)
	check = decodeVersionCheck(t, w.Body.Bytes())
	if check.LatestVersion != "1.0.0" || check.ForceUpdate {
		t.Fatalf("draft 1.1.0 leaked into check: %+v", check)
	}

	// Publish v2: v1 is archived, v2 is the only active row, force_update makes
	// the update required even though 1.0.0 >= min 0.9.0.
	if w := userTestAdminRequest(t, env.router, http.MethodPost,
		fmt.Sprintf("/api/admin/versions/%d/publish", v2.ID), env.adminToken, nil); w.Code != http.StatusOK {
		t.Fatalf("publish v2 status=%d body=%s", w.Code, w.Body.String())
	}
	w = userTestAdminRequest(t, env.router, http.MethodGet,
		"/api/version/check?app=web&platform=web&current_version=1.0.0", "", nil)
	check = decodeVersionCheck(t, w.Body.Bytes())
	if !check.HasActive || check.LatestVersion != "1.1.0" || check.Build != 110 ||
		check.MinSupportedVersion != "0.9.0" || !check.ForceUpdate ||
		!check.Compatible || !check.UpdateAvailable || !check.UpdateRequired ||
		check.ReleaseNotes != "强制更新说明" {
		t.Fatalf("check after publish v2 = %+v", check)
	}
	// A client already on 1.1.0 does not need an update even with force_update.
	w = userTestAdminRequest(t, env.router, http.MethodGet,
		"/api/version/check?app=web&platform=web&current_version=1.1.0", "", nil)
	check = decodeVersionCheck(t, w.Body.Bytes())
	if check.UpdateAvailable || check.UpdateRequired || !check.Compatible {
		t.Fatalf("check on latest = %+v", check)
	}

	list := func() []model.AppVersion {
		w := userTestAdminRequest(t, env.router, http.MethodGet,
			"/api/admin/versions?app=web&platform=web", env.adminToken, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("list versions status=%d body=%s", w.Code, w.Body.String())
		}
		var out []model.AppVersion
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode versions: %v", err)
		}
		return out
	}
	assertOneActive := func(activeID int64) {
		rows := list()
		active := 0
		for _, row := range rows {
			if row.Status == model.VersionStatusActive {
				active++
				if row.ID != activeID {
					t.Fatalf("active version id=%d, want %d; rows=%+v", row.ID, activeID, rows)
				}
			}
		}
		if active != 1 {
			t.Fatalf("active count=%d, want 1; rows=%+v", active, rows)
		}
	}
	assertOneActive(v2.ID)

	// Rollback: publishing archived v1 again archives v2 and restores v1 active.
	if w := userTestAdminRequest(t, env.router, http.MethodPost,
		fmt.Sprintf("/api/admin/versions/%d/publish", v1.ID), env.adminToken, nil); w.Code != http.StatusOK {
		t.Fatalf("rollback publish v1 status=%d body=%s", w.Code, w.Body.String())
	}
	assertOneActive(v1.ID)
	w = userTestAdminRequest(t, env.router, http.MethodGet,
		"/api/version/check?app=web&platform=web&current_version=1.0.0", "", nil)
	check = decodeVersionCheck(t, w.Body.Bytes())
	if check.LatestVersion != "1.0.0" || check.ForceUpdate || !check.Compatible || check.UpdateAvailable {
		t.Fatalf("check after rollback = %+v", check)
	}

	// Archive the active version: no active release remains and check stays safe.
	if w := userTestAdminRequest(t, env.router, http.MethodPost,
		fmt.Sprintf("/api/admin/versions/%d/archive", v1.ID), env.adminToken, nil); w.Code != http.StatusOK {
		t.Fatalf("archive v1 status=%d body=%s", w.Code, w.Body.String())
	}
	w = userTestAdminRequest(t, env.router, http.MethodGet,
		"/api/version/check?app=web&platform=web&current_version=1.0.0", "", nil)
	check = decodeVersionCheck(t, w.Body.Bytes())
	if check.HasActive || !check.Compatible || check.UpdateRequired {
		t.Fatalf("check after archive = %+v", check)
	}

	// A second app/platform pair has its own independent active slot.
	w = userTestAdminRequest(t, env.router, http.MethodPost, "/api/admin/versions", env.adminToken, map[string]any{
		"app": "miniprogram", "platform": "wechat", "version": "2.0.0",
		"min_supported_version": "2.0.0", "force_update": false,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create mini draft status=%d body=%s", w.Code, w.Body.String())
	}
	var mini model.AppVersion
	if err := json.Unmarshal(w.Body.Bytes(), &mini); err != nil {
		t.Fatal(err)
	}
	if w := userTestAdminRequest(t, env.router, http.MethodPost,
		fmt.Sprintf("/api/admin/versions/%d/publish", mini.ID), env.adminToken, nil); w.Code != http.StatusOK {
		t.Fatalf("publish mini status=%d body=%s", w.Code, w.Body.String())
	}
	w = userTestAdminRequest(t, env.router, http.MethodGet,
		"/api/version/check?app=miniprogram&platform=wechat&current_version=1.0.0", "", nil)
	check = decodeVersionCheck(t, w.Body.Bytes())
	if !check.HasActive || check.LatestVersion != "2.0.0" || check.Compatible {
		t.Fatalf("mini check = %+v", check)
	}
	// Web/web remains empty after its active was archived.
	w = userTestAdminRequest(t, env.router, http.MethodGet,
		"/api/version/check?app=web&platform=web&current_version=1.0.0", "", nil)
	if check = decodeVersionCheck(t, w.Body.Bytes()); check.HasActive {
		t.Fatalf("web check should stay empty: %+v", check)
	}

	// Normal users cannot read/write admin version APIs.
	if w := userTestAdminRequest(t, env.router, http.MethodGet, "/api/admin/versions", env.userToken, nil); w.Code != http.StatusForbidden {
		t.Fatalf("normal user list versions status=%d body=%s, want 403", w.Code, w.Body.String())
	}
	if w := userTestAdminRequest(t, env.router, http.MethodPost, "/api/admin/versions", env.userToken, map[string]any{
		"app": "web", "platform": "web", "version": "3.0.0",
	}); w.Code != http.StatusForbidden {
		t.Fatalf("normal user create version status=%d body=%s, want 403", w.Code, w.Body.String())
	}
	if w := userTestAdminRequest(t, env.router, http.MethodPost,
		fmt.Sprintf("/api/admin/versions/%d/publish", v1.ID), env.userToken, nil); w.Code != http.StatusForbidden {
		t.Fatalf("normal user publish version status=%d body=%s, want 403", w.Code, w.Body.String())
	}
	if w := userTestAdminRequest(t, env.router, http.MethodPost,
		fmt.Sprintf("/api/admin/versions/%d/archive", v1.ID), env.userToken, nil); w.Code != http.StatusForbidden {
		t.Fatalf("normal user archive version status=%d body=%s, want 403", w.Code, w.Body.String())
	}
}
