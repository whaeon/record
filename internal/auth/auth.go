package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
)

const (
	cookieName   = "sid"
	cookieMaxAge = 30 * 24 * 3600
	sessionTTL   = 30 * 24 * time.Hour
)

const (
	RoleAdmin = "admin"
	RoleUser  = "user"

	StatusActive   = "active"
	StatusDisabled = "disabled"
)

type contextKey struct{}
type userContextKey struct{}

type User struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Name     string `json:"name"`
	Role     string `json:"role"`
	Status   string `json:"status"`
}

// LoginResponse keeps the existing /api/login user fields and adds the signed
// bearer token used by API clients (such as the upcoming mini program).
type LoginResponse struct {
	User
	Token string `json:"token"`
}

type Authenticator interface {
	CurrentUser(c *gin.Context) (*User, error)
}

type CookieAuth struct {
	db     *sql.DB
	secret []byte
}

func NewCookie(database *sql.DB, secret []byte) *CookieAuth {
	return &CookieAuth{db: database, secret: secret}
}

func RandomSecret() ([]byte, error) {
	b := make([]byte, 32)
	_, err := rand.Read(b)
	return b, err
}

// CurrentUser resolves the session from Authorization: Bearer <token> or the
// sid cookie, then verifies that the user is still active and the credential
// version carried by the token still matches the database.
func (a *CookieAuth) CurrentUser(c *gin.Context) (*User, error) {
	raw, err := tokenFromRequest(c)
	if err != nil || raw == "" {
		return nil, errUnauthorized
	}
	id, tokenVersion, exp, err := parseToken(a.secret, raw)
	if err != nil {
		return nil, errUnauthorized
	}
	if time.Now().After(exp) {
		return nil, errUnauthorized
	}
	u, dbVersion, err := a.loadUser(c.Request.Context(), id)
	if err != nil {
		return nil, err
	}
	if u.Status != StatusActive || dbVersion != tokenVersion {
		return nil, errUnauthorized
	}
	return u, nil
}

func (a *CookieAuth) HandleLogin(c *gin.Context) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid"})
		return
	}
	u, tokenVersion, err := a.verifyPassword(c.Request.Context(), strings.TrimSpace(req.Username), req.Password)
	if errors.Is(err, errAccountDisabled) {
		c.JSON(http.StatusForbidden, gin.H{"error": "account disabled", "code": "account_disabled"})
		return
	}
	if errors.Is(err, errUnauthorized) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized"})
		return
	}
	if err != nil {
		// Credentials were never checked; say so instead of blaming the user.
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "database unavailable", "code": "database_unavailable"})
		return
	}
	token, err := issueToken(a.secret, u.ID, tokenVersion, time.Now().Add(sessionTTL))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "unauthorized", "code": "internal"})
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := a.db.ExecContext(c.Request.Context(),
		`UPDATE public.users SET last_login_at = $1 WHERE id = $2`, now, u.ID); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "database unavailable", "code": "database_unavailable"})
		return
	}
	setSessionCookie(c, token, cookieMaxAge)
	c.JSON(http.StatusOK, LoginResponse{User: *u, Token: token})
}

func (a *CookieAuth) HandleLogout(c *gin.Context) {
	ClearSessionCookie(c)
	c.Status(http.StatusOK)
}

// IssueLoginToken signs a normal session token for an already authenticated
// platform identity (mini program login) and records the login timestamp.
func (a *CookieAuth) IssueLoginToken(ctx context.Context, userID, tokenVersion int64) (string, error) {
	token, err := issueToken(a.secret, userID, tokenVersion, time.Now().Add(sessionTTL))
	if err != nil {
		return "", err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := a.db.ExecContext(ctx,
		`UPDATE public.users SET last_login_at = $1 WHERE id = $2`, now, userID); err != nil {
		return "", err
	}
	return token, nil
}

func (a *CookieAuth) HandleMe(c *gin.Context) {
	u, err := a.CurrentUser(c)
	if err != nil || u == nil {
		writeAuthError(c, err)
		return
	}
	c.JSON(http.StatusOK, u)
}

// ClearSessionCookie removes the browser session cookie. Password changes call
// this as well because the token version has been bumped server-side.
func ClearSessionCookie(c *gin.Context) {
	setSessionCookie(c, "", -1)
}

func Middleware(a Authenticator) gin.HandlerFunc {
	return func(c *gin.Context) {
		u, err := a.CurrentUser(c)
		if err != nil || u == nil || u.ID <= 0 {
			writeAuthError(c, err)
			c.Abort()
			return
		}
		ctx := ContextWithUser(c.Request.Context(), u)
		ctx = ContextWithUserID(ctx, u.ID)
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

// AdminOnly is the unified role permission middleware for admin capabilities
// (public data collection/import/scheduling, parse maintenance, user management).
func AdminOnly() gin.HandlerFunc {
	return func(c *gin.Context) {
		u, ok := UserFromContext(c.Request.Context())
		if !ok || u == nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized"})
			return
		}
		if u.Role != RoleAdmin {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "forbidden", "code": "forbidden"})
			return
		}
		c.Next()
	}
}

// writeAuthError keeps "not logged in" and "database is down" distinct: only
// the former must clear the session, the latter is a retryable outage.
func writeAuthError(c *gin.Context, err error) {
	if err == nil || errors.Is(err, errUnauthorized) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized"})
		return
	}
	c.JSON(http.StatusServiceUnavailable, gin.H{"error": "database unavailable", "code": "database_unavailable"})
}

func ContextWithUserID(ctx context.Context, id int64) context.Context {
	return context.WithValue(ctx, contextKey{}, id)
}

func UserIDFromContext(ctx context.Context) (int64, bool) {
	id, ok := ctx.Value(contextKey{}).(int64)
	return id, ok && id > 0
}

func ContextWithUser(ctx context.Context, u *User) context.Context {
	return context.WithValue(ctx, userContextKey{}, u)
}

func UserFromContext(ctx context.Context) (*User, bool) {
	u, ok := ctx.Value(userContextKey{}).(*User)
	return u, ok && u != nil
}

func tokenFromRequest(c *gin.Context) (string, error) {
	if header := strings.TrimSpace(c.GetHeader("Authorization")); header != "" {
		const prefix = "Bearer "
		if len(header) >= len(prefix) && strings.EqualFold(header[:len(prefix)], prefix) {
			if token := strings.TrimSpace(header[len(prefix):]); token != "" {
				return token, nil
			}
		}
		return "", errUnauthorized
	}
	raw, err := c.Cookie(cookieName)
	if err != nil || raw == "" {
		return "", errUnauthorized
	}
	return raw, nil
}

func (a *CookieAuth) loadUser(ctx context.Context, id int64) (*User, int64, error) {
	var u User
	var tokenVersion int64
	err := a.db.QueryRowContext(ctx,
		`SELECT id, username, name, role, status, token_version FROM public.users WHERE id = $1`, id,
	).Scan(&u.ID, &u.Username, &u.Name, &u.Role, &u.Status, &tokenVersion)
	if errors.Is(err, sql.ErrNoRows) {
		// The token names a user that no longer exists: really unauthenticated.
		return nil, 0, errUnauthorized
	}
	if err != nil {
		// A database problem is not a logout. Reporting it as 401 made every
		// connection shortage look like the session had expired, so the UI
		// bounced to the login page instead of showing a retryable outage.
		return nil, 0, fmt.Errorf("load user %d: %w", id, err)
	}
	return &u, tokenVersion, nil
}

func (a *CookieAuth) verifyPassword(ctx context.Context, username, password string) (*User, int64, error) {
	if username == "" || password == "" {
		return nil, 0, errUnauthorized
	}
	var u User
	var hash string
	var tokenVersion int64
	err := a.db.QueryRowContext(ctx,
		`SELECT id, username, name, role, status, password_hash, token_version FROM public.users WHERE username = $1`, username,
	).Scan(&u.ID, &u.Username, &u.Name, &u.Role, &u.Status, &hash, &tokenVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, errUnauthorized
	}
	if err != nil {
		return nil, 0, fmt.Errorf("load user %q: %w", username, err)
	}
	if hash == "" || bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return nil, 0, errUnauthorized
	}
	if u.Status != StatusActive {
		return nil, 0, errAccountDisabled
	}
	return &u, tokenVersion, nil
}

var errUnauthorized = errors.New("unauthorized")
var errAccountDisabled = errors.New("account disabled")

func setSessionCookie(c *gin.Context, value string, maxAge int) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(cookieName, value, maxAge, "/", "", false, true)
}

// Token payload: user id (8) + expiry unix seconds (8) + token version (8).
const tokenPayloadSize = 24

func issueToken(secret []byte, userID, tokenVersion int64, exp time.Time) (string, error) {
	if len(secret) == 0 {
		return "", errUnauthorized
	}
	payload := make([]byte, tokenPayloadSize)
	binary.BigEndian.PutUint64(payload[0:8], uint64(userID))
	binary.BigEndian.PutUint64(payload[8:16], uint64(exp.Unix()))
	binary.BigEndian.PutUint64(payload[16:24], uint64(tokenVersion))
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write(payload)
	sig := mac.Sum(nil)
	out := append(payload, sig...)
	return base64.RawURLEncoding.EncodeToString(out), nil
}

func parseToken(secret []byte, raw string) (int64, int64, time.Time, error) {
	if len(secret) == 0 {
		return 0, 0, time.Time{}, errUnauthorized
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || len(b) != tokenPayloadSize+sha256.Size {
		return 0, 0, time.Time{}, errUnauthorized
	}
	payload, sig := b[:tokenPayloadSize], b[tokenPayloadSize:]
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write(payload)
	if !hmac.Equal(mac.Sum(nil), sig) {
		return 0, 0, time.Time{}, errUnauthorized
	}
	id := int64(binary.BigEndian.Uint64(payload[0:8]))
	exp := time.Unix(int64(binary.BigEndian.Uint64(payload[8:16])), 0)
	version := int64(binary.BigEndian.Uint64(payload[16:24]))
	if id <= 0 {
		return 0, 0, time.Time{}, errUnauthorized
	}
	return id, version, exp, nil
}

func HashPassword(password string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func CheckPassword(hash, password string) bool {
	return hash != "" && bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}
