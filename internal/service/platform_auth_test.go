package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/whaeon/record/internal/auth"
	appdb "github.com/whaeon/record/internal/db"
)

func cleanupPlatformUser(db *sql.DB, userID int64) {
	ctx := context.Background()
	_, _ = db.ExecContext(ctx, `DELETE FROM public.users WHERE id = $1`, userID)
	schema := appdb.SchemaName(userID)
	if appdb.ValidateSchemaName(schema) == nil {
		_, _ = db.ExecContext(ctx, `DROP SCHEMA IF EXISTS `+appdb.QuoteIdent(schema)+` CASCADE`)
	}
}

func TestWechatLoginRegistersNormalUserAndReusesIdentity(t *testing.T) {
	db := openUserServiceTestDB(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/sns/jscode2session" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("appid") != "wx-app" || r.URL.Query().Get("secret") != "wx-secret" ||
			r.URL.Query().Get("js_code") != "code-1" || r.URL.Query().Get("grant_type") != "authorization_code" {
			t.Errorf("unexpected jscode2session query: %s", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"openid": "openid-1", "unionid": "union-1", "session_key": "sk",
		})
	}))
	defer srv.Close()

	provider := NewWechatProvider("wx-app", "wx-secret", srv.URL, false, srv.Client())
	if !provider.Configured() || provider.DevLoginEnabled() {
		t.Fatalf("provider configured=%v dev=%v, want true/false", provider.Configured(), provider.DevLoginEnabled())
	}
	svc := NewPlatformAuthService(db, provider)
	ctx := context.Background()

	first, err := svc.Login(ctx, PlatformProviderWechat, "code-1", "", "")
	if err != nil {
		t.Fatalf("first wechat login: %v", err)
	}
	if first.User == nil || !first.IsNewUser || first.Provider != PlatformProviderWechat {
		t.Fatalf("first login = %+v", first)
	}
	if first.User.Role != auth.RoleUser || first.User.Status != auth.StatusActive {
		t.Fatalf("new platform user role/status = %s/%s, want user/active", first.User.Role, first.User.Status)
	}
	if len(first.User.Username) < 4 || first.User.Username[:3] != "wx_" {
		t.Fatalf("generated username = %q", first.User.Username)
	}
	t.Cleanup(func() { cleanupPlatformUser(db, first.User.ID) })

	var identities int
	if err := db.QueryRowContext(ctx,
		`SELECT count(*) FROM public.user_identities WHERE provider='wechat' AND openid='openid-1' AND user_id=$1`,
		first.User.ID,
	).Scan(&identities); err != nil || identities != 1 {
		t.Fatalf("identity rows = %d err=%v, want 1", identities, err)
	}
	var tables int
	if err := db.QueryRowContext(ctx,
		`SELECT count(*) FROM information_schema.tables WHERE table_schema=$1 AND table_name='strategies'`,
		appdb.SchemaName(first.User.ID),
	).Scan(&tables); err != nil || tables != 1 {
		t.Fatalf("user schema strategies table = %d err=%v, want 1", tables, err)
	}

	second, err := svc.Login(ctx, PlatformProviderWechat, "code-1", "", "")
	if err != nil {
		t.Fatalf("second wechat login: %v", err)
	}
	if second.IsNewUser || second.User.ID != first.User.ID {
		t.Fatalf("second login = %+v, want existing user %d", second, first.User.ID)
	}
	if err := db.QueryRowContext(ctx,
		`SELECT count(*) FROM public.users WHERE username=$1`, first.User.Username,
	).Scan(&identities); err != nil || identities != 1 {
		t.Fatalf("user rows for generated username = %d err=%v, want 1", identities, err)
	}

	// Disabled accounts must be rejected on platform login too.
	if _, err := db.ExecContext(ctx, `UPDATE public.users SET status='disabled' WHERE id=$1`, first.User.ID); err != nil {
		t.Fatalf("disable user: %v", err)
	}
	if _, err := svc.Login(ctx, PlatformProviderWechat, "code-1", "", ""); !errors.Is(err, ErrPlatformAccountDisabled) {
		t.Fatalf("disabled platform login err=%v, want ErrPlatformAccountDisabled", err)
	}
}

func TestWechatLoginErrorsAndDevMode(t *testing.T) {
	db := openUserServiceTestDB(t)
	ctx := context.Background()

	// Configured provider: WeChat errcode becomes auth failure; missing code is bad request.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"errcode": 40029, "errmsg": "invalid code"})
	}))
	defer srv.Close()
	provider := NewWechatProvider("wx-app", "wx-secret", srv.URL, false, srv.Client())
	svc := NewPlatformAuthService(db, provider)
	if _, err := svc.Login(ctx, PlatformProviderWechat, "", "", ""); !errors.Is(err, ErrPlatformInvalidRequest) {
		t.Fatalf("missing code err=%v, want ErrPlatformInvalidRequest", err)
	}
	if _, err := svc.Login(ctx, PlatformProviderWechat, "bad-code", "", ""); !errors.Is(err, ErrPlatformAuthFailed) {
		t.Fatalf("wechat errcode err=%v, want ErrPlatformAuthFailed", err)
	}

	// Unconfigured without dev login is explicitly unavailable.
	noConfig := NewPlatformAuthService(db, NewWechatProvider("", "", srv.URL, false, srv.Client()))
	if _, err := noConfig.Login(ctx, PlatformProviderWechat, "code", "dev-a", ""); !errors.Is(err, ErrPlatformUnavailable) {
		t.Fatalf("unconfigured login err=%v, want ErrPlatformUnavailable", err)
	}

	// Dev login uses a stable client dev_id and never calls WeChat.
	dev := NewPlatformAuthService(db, NewWechatProvider("", "", srv.URL, true, srv.Client()))
	first, err := dev.Login(ctx, PlatformProviderWechat, "", "dev-a", "开发用户")
	if err != nil {
		t.Fatalf("dev login: %v", err)
	}
	t.Cleanup(func() { cleanupPlatformUser(db, first.User.ID) })
	if !first.IsNewUser || first.User.Role != auth.RoleUser || first.User.Name != "开发用户" {
		t.Fatalf("dev first login = %+v", first)
	}
	again, err := dev.Login(ctx, PlatformProviderWechat, "", "dev-a", "")
	if err != nil || again.IsNewUser || again.User.ID != first.User.ID {
		t.Fatalf("dev repeat login = %+v err=%v", again, err)
	}
	other, err := dev.Login(ctx, PlatformProviderWechat, "", "dev-b", "")
	if err != nil {
		t.Fatalf("dev second identity: %v", err)
	}
	t.Cleanup(func() { cleanupPlatformUser(db, other.User.ID) })
	if other.User.ID == first.User.ID || !other.IsNewUser {
		t.Fatalf("dev other user = %+v, first=%d", other, first.User.ID)
	}
	var identities int
	if err := db.QueryRowContext(ctx,
		`SELECT count(*) FROM public.user_identities WHERE provider='wechat' AND user_id=$1`,
		first.User.ID,
	).Scan(&identities); err != nil || identities != 1 {
		t.Fatalf("dev identity rows = %d err=%v, want 1", identities, err)
	}
	if _, err := dev.Login(ctx, PlatformProviderWechat, "", "", ""); !errors.Is(err, ErrPlatformInvalidRequest) {
		t.Fatalf("dev login without dev_id err=%v, want ErrPlatformInvalidRequest", err)
	}
}
