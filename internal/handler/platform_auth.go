package handler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/whaeon/record/internal/service"
)

func (h *Handler) platformAuthReady(c *gin.Context) (*service.PlatformAuthService, bool) {
	if h.platformAuth == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "platform auth service unavailable", "code": "internal"})
		return nil, false
	}
	return h.platformAuth, true
}

// PlatformAuthConfig exposes provider availability to the mini-program login
// page without leaking secrets.
func (h *Handler) PlatformAuthConfig(c *gin.Context) {
	svc, ok := h.platformAuthReady(c)
	if !ok {
		return
	}
	configured, devLogin, available := svc.ProviderConfig(service.PlatformProviderWechat)
	c.JSON(http.StatusOK, gin.H{
		"wechat": gin.H{
			"available":  available,
			"configured": configured,
			"dev_login":  devLogin,
		},
	})
}

type wechatLoginRequest struct {
	Code  string `json:"code"`
	DevID string `json:"dev_id"`
	Name  string `json:"name"`
}

// WechatLogin authenticates a WeChat mini-program user through wx.login code
// exchange and auto-registers a normal user on first login.
func (h *Handler) WechatLogin(c *gin.Context) {
	svc, ok := h.platformAuthReady(c)
	if !ok {
		return
	}
	var req wechatLoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	res, err := svc.Login(c.Request.Context(), service.PlatformProviderWechat, req.Code, req.DevID, req.Name)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrPlatformInvalidRequest):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		case errors.Is(err, service.ErrPlatformAuthFailed):
			c.JSON(http.StatusUnauthorized, gin.H{"error": "wechat authentication failed", "code": "wechat_auth_failed"})
		case errors.Is(err, service.ErrPlatformUnavailable):
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "wechat login is not configured", "code": "wechat_unavailable"})
		case errors.Is(err, service.ErrPlatformAccountDisabled):
			c.JSON(http.StatusForbidden, gin.H{"error": "account disabled", "code": "account_disabled"})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error(), "code": "internal"})
		}
		return
	}
	if h.authn == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "auth service unavailable", "code": "internal"})
		return
	}
	token, err := h.authn.IssueLoginToken(c.Request.Context(), res.User.ID, res.TokenVersion)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "database unavailable", "code": "database_unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"id":         res.User.ID,
		"username":   res.User.Username,
		"name":       res.User.Name,
		"role":       res.User.Role,
		"status":     res.User.Status,
		"token":      token,
		"provider":   res.Provider,
		"registered": res.IsNewUser,
	})
}
