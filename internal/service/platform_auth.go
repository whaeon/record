package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/whaeon/record/internal/auth"
	appdb "github.com/whaeon/record/internal/db"
)

const (
	PlatformProviderWechat = "wechat"
	PlatformProviderDouyin = "douyin"
)

var (
	// ErrPlatformUnavailable means the provider is not configured on the server.
	ErrPlatformUnavailable = errors.New("platform login unavailable")
	// ErrPlatformAuthFailed means the platform rejected the authorization code.
	ErrPlatformAuthFailed = errors.New("platform authentication failed")
	// ErrPlatformInvalidRequest means required login parameters are missing/invalid.
	ErrPlatformInvalidRequest = errors.New("invalid platform login request")
	// ErrPlatformAccountDisabled means the linked account is disabled.
	ErrPlatformAccountDisabled = errors.New("platform account disabled")
)

// PlatformIdentity is the provider-neutral identity returned after exchanging
// a platform authorization code. WeChat and Douyin implement the same shape so
// future providers only need a new PlatformAuthProvider.
type PlatformIdentity struct {
	Provider string
	OpenID   string
	UnionID  string
}

// PlatformAuthProvider exchanges one platform login code into an identity.
type PlatformAuthProvider interface {
	Name() string
	Configured() bool
	DevLoginEnabled() bool
	ExchangeCode(ctx context.Context, code, devID string) (PlatformIdentity, error)
}

type PlatformAuthService struct {
	db        *sql.DB
	providers map[string]PlatformAuthProvider
}

func NewPlatformAuthService(database *sql.DB, providers ...PlatformAuthProvider) *PlatformAuthService {
	m := make(map[string]PlatformAuthProvider, len(providers))
	for _, p := range providers {
		if p != nil {
			m[p.Name()] = p
		}
	}
	return &PlatformAuthService{db: database, providers: m}
}

type PlatformLoginResult struct {
	User         *auth.User
	TokenVersion int64
	IsNewUser    bool
	Provider     string
}

func (s *PlatformAuthService) providerConfig(name string) (configured, devLogin, ok bool) {
	p, exists := s.providers[name]
	if !exists || p == nil {
		return false, false, false
	}
	return p.Configured(), p.DevLoginEnabled(), true
}

// ProviderConfig reports whether a provider is available for the public
// mini-program auth config endpoint.
func (s *PlatformAuthService) ProviderConfig(name string) (configured, devLogin, ok bool) {
	return s.providerConfig(name)
}

func (s *PlatformAuthService) Login(ctx context.Context, providerName, code, devID, displayName string) (*PlatformLoginResult, error) {
	if s == nil || s.db == nil {
		return nil, ErrPlatformUnavailable
	}
	provider, ok := s.providers[providerName]
	if !ok || provider == nil {
		return nil, fmt.Errorf("%w: unknown provider %q", ErrPlatformInvalidRequest, providerName)
	}
	ident, err := provider.ExchangeCode(ctx, strings.TrimSpace(code), strings.TrimSpace(devID))
	if err != nil {
		return nil, err
	}
	user, tokenVersion, found, err := s.findIdentityUser(ctx, ident.Provider, ident.OpenID)
	if err != nil {
		return nil, err
	}
	if found {
		if user.Status != auth.StatusActive {
			return nil, ErrPlatformAccountDisabled
		}
		if ident.UnionID != "" {
			_, _ = s.db.ExecContext(ctx,
				`UPDATE public.user_identities SET unionid = $1
				 WHERE provider = $2 AND openid = $3 AND unionid = ''`,
				ident.UnionID, ident.Provider, ident.OpenID)
		}
		return &PlatformLoginResult{User: user, TokenVersion: tokenVersion, Provider: ident.Provider}, nil
	}
	return s.registerPlatformUser(ctx, ident, displayName)
}

func (s *PlatformAuthService) findIdentityUser(ctx context.Context, provider, openid string) (*auth.User, int64, bool, error) {
	var u auth.User
	var tokenVersion int64
	err := s.db.QueryRowContext(ctx,
		`SELECT u.id, u.username, u.name, u.role, u.status, u.token_version
		 FROM public.user_identities i
		 JOIN public.users u ON u.id = i.user_id
		 WHERE i.provider = $1 AND i.openid = $2`,
		provider, openid,
	).Scan(&u.ID, &u.Username, &u.Name, &u.Role, &u.Status, &tokenVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, false, nil
	}
	if err != nil {
		return nil, 0, false, err
	}
	return &u, tokenVersion, true, nil
}

func providerUsername(provider, openid string) string {
	sum := sha256.Sum256([]byte(provider + ":" + openid))
	prefix := "wx_"
	if provider == PlatformProviderDouyin {
		prefix = "dy_"
	}
	return prefix + hex.EncodeToString(sum[:])[:20]
}

func providerDisplayLabel(provider string) string {
	if provider == PlatformProviderDouyin {
		return "抖音用户"
	}
	return "微信用户"
}

func (s *PlatformAuthService) registerPlatformUser(ctx context.Context, ident PlatformIdentity, displayName string) (*PlatformLoginResult, error) {
	username := providerUsername(ident.Provider, ident.OpenID)
	name := strings.TrimSpace(displayName)
	if name == "" {
		suffix := username
		if len(suffix) > 4 {
			suffix = suffix[len(suffix)-4:]
		}
		name = providerDisplayLabel(ident.Provider) + " " + suffix
	}
	now := time.Now().UTC().Format(time.RFC3339)
	var u auth.User
	err := s.db.QueryRowContext(ctx,
		`INSERT INTO public.users
		 (name, username, password_hash, role, status, password_changed_at, created_at)
		 VALUES ($1, $2, '', 'user', 'active', '', $3)
		 RETURNING id, username, name, role, status`,
		name, username, now,
	).Scan(&u.ID, &u.Username, &u.Name, &u.Role, &u.Status)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			// A concurrent registration may have won the race for this identity
			// or, extremely rarely, the hashed username. Re-check the identity.
			if existing, tv, found, ferr := s.findIdentityUser(ctx, ident.Provider, ident.OpenID); ferr == nil && found {
				if existing.Status != auth.StatusActive {
					return nil, ErrPlatformAccountDisabled
				}
				return &PlatformLoginResult{User: existing, TokenVersion: tv, Provider: ident.Provider}, nil
			}
		}
		return nil, err
	}
	cleanup := func() {
		_, _ = s.db.ExecContext(context.Background(), `DELETE FROM public.users WHERE id = $1`, u.ID)
		schema := appdb.SchemaName(u.ID)
		if appdb.ValidateSchemaName(schema) == nil {
			_, _ = s.db.ExecContext(context.Background(), `DROP SCHEMA IF EXISTS `+appdb.QuoteIdent(schema)+` CASCADE`)
		}
	}
	if err := appdb.EnsureUserSchema(ctx, s.db, u.ID); err != nil {
		cleanup()
		return nil, err
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO public.user_identities (user_id, provider, openid, unionid, created_at)
		 VALUES ($1, $2, $3, $4, $5)`,
		u.ID, ident.Provider, ident.OpenID, ident.UnionID, now,
	); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			cleanup()
			if existing, tv, found, ferr := s.findIdentityUser(ctx, ident.Provider, ident.OpenID); ferr == nil && found {
				if existing.Status != auth.StatusActive {
					return nil, ErrPlatformAccountDisabled
				}
				return &PlatformLoginResult{User: existing, TokenVersion: tv, Provider: ident.Provider}, nil
			}
		}
		cleanup()
		return nil, err
	}
	return &PlatformLoginResult{User: &u, TokenVersion: 0, IsNewUser: true, Provider: ident.Provider}, nil
}

// WechatProvider exchanges WeChat mini-program login codes using
// jscode2session. For local DevTools without real app credentials,
// WECHAT_DEV_LOGIN=true enables a stable local identity supplied by the client.
type WechatProvider struct {
	appID    string
	secret   string
	baseURL  string
	devLogin bool
	client   *http.Client
}

func NewWechatProvider(appID, secret, baseURL string, devLogin bool, client *http.Client) *WechatProvider {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = "https://api.weixin.qq.com"
	}
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	return &WechatProvider{
		appID:    strings.TrimSpace(appID),
		secret:   strings.TrimSpace(secret),
		baseURL:  strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		devLogin: devLogin,
		client:   client,
	}
}

func NewWechatProviderFromEnv() *WechatProvider {
	base := strings.TrimSpace(os.Getenv("WECHAT_API_BASE"))
	return NewWechatProvider(
		os.Getenv("WECHAT_APPID"),
		os.Getenv("WECHAT_SECRET"),
		base,
		envBool("WECHAT_DEV_LOGIN", false),
		nil,
	)
}

func (p *WechatProvider) Name() string { return PlatformProviderWechat }

func (p *WechatProvider) Configured() bool {
	return p != nil && p.appID != "" && p.secret != ""
}

func (p *WechatProvider) DevLoginEnabled() bool {
	return p != nil && p.devLogin
}

var devIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func (p *WechatProvider) ExchangeCode(ctx context.Context, code, devID string) (PlatformIdentity, error) {
	if p == nil {
		return PlatformIdentity{}, ErrPlatformUnavailable
	}
	if !p.Configured() {
		if !p.devLogin {
			return PlatformIdentity{}, fmt.Errorf("%w: wechat appid/secret not configured", ErrPlatformUnavailable)
		}
		if !devIDPattern.MatchString(devID) {
			return PlatformIdentity{}, fmt.Errorf("%w: dev_id is required for local wechat dev login", ErrPlatformInvalidRequest)
		}
		return PlatformIdentity{Provider: PlatformProviderWechat, OpenID: "dev:" + devID}, nil
	}
	if code == "" {
		return PlatformIdentity{}, fmt.Errorf("%w: code is required", ErrPlatformInvalidRequest)
	}
	q := url.Values{}
	q.Set("appid", p.appID)
	q.Set("secret", p.secret)
	q.Set("js_code", code)
	q.Set("grant_type", "authorization_code")
	endpoint := p.baseURL + "/sns/jscode2session?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return PlatformIdentity{}, err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return PlatformIdentity{}, fmt.Errorf("%w: %v", ErrPlatformUnavailable, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return PlatformIdentity{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return PlatformIdentity{}, fmt.Errorf("%w: wechat status %d", ErrPlatformAuthFailed, resp.StatusCode)
	}
	var payload struct {
		OpenID     string `json:"openid"`
		UnionID    string `json:"unionid"`
		SessionKey string `json:"session_key"`
		ErrCode    int    `json:"errcode"`
		ErrMsg     string `json:"errmsg"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return PlatformIdentity{}, fmt.Errorf("%w: decode wechat response: %v", ErrPlatformAuthFailed, err)
	}
	if payload.ErrCode != 0 {
		return PlatformIdentity{}, fmt.Errorf("%w: wechat errcode %d (%s)", ErrPlatformAuthFailed, payload.ErrCode, payload.ErrMsg)
	}
	if payload.OpenID == "" {
		return PlatformIdentity{}, fmt.Errorf("%w: wechat response did not include openid", ErrPlatformAuthFailed)
	}
	return PlatformIdentity{
		Provider: PlatformProviderWechat,
		OpenID:   payload.OpenID,
		UnionID:  payload.UnionID,
	}, nil
}
