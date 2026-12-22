package handler

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/whaeon/record/internal/auth"
	"github.com/whaeon/record/internal/service"
)

func (h *Handler) registerUsers(api *gin.RouterGroup) {
	api.POST("/me/password", h.ChangePassword)
	api.POST("/admin/users", auth.AdminOnly(), h.CreateUser)
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

func (h *Handler) ChangePassword(c *gin.Context) {
	userID, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized"})
		return
	}
	var req changePasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	if h.users == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "user service unavailable", "code": "internal"})
		return
	}
	if err := h.users.ChangePassword(c.Request.Context(), userID, req.CurrentPassword, req.NewPassword); err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidCurrentPassword):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_current_password"})
		case errors.Is(err, service.ErrUserNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error(), "code": "not_found"})
		case errors.Is(err, service.ErrInvalidUser):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error(), "code": "internal"})
		}
		return
	}
	// Password change bumped token_version; clear the browser cookie too.
	auth.ClearSessionCookie(c)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

type createUserRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Name     string `json:"name"`
	Role     string `json:"role"`
}

func (h *Handler) CreateUser(c *gin.Context) {
	var req createUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	if strings.TrimSpace(req.Username) == "" || req.Password == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "username and password are required", "code": "invalid_params"})
		return
	}
	if h.users == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "user service unavailable", "code": "internal"})
		return
	}
	u, err := h.users.CreateUser(c.Request.Context(), service.CreateUserInput{
		Username: req.Username,
		Password: req.Password,
		Name:     req.Name,
		Role:     req.Role,
	})
	if err != nil {
		switch {
		case errors.Is(err, service.ErrUsernameConflict):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "username_conflict"})
		case errors.Is(err, service.ErrInvalidUser), errors.Is(err, service.ErrInvalidRole):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error(), "code": "internal"})
		}
		return
	}
	c.JSON(http.StatusCreated, u)
}
