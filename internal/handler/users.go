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
	api.PUT("/me", h.UpdateMe)
	api.POST("/me/password", h.ChangePassword)

	admin := api.Group("/admin", auth.AdminOnly())
	admin.GET("/users", h.ListUsers)
	admin.POST("/users", h.CreateUser)
	admin.PUT("/users/:id", h.UpdateUser)
	admin.DELETE("/users/:id", h.DeleteUser)
	admin.POST("/users/:id/reset-password", h.ResetUserPassword)
	admin.GET("/registration", h.RegistrationConfig)
	admin.PUT("/registration", h.UpdateRegistrationConfig)
}

type updateMeRequest struct {
	Name string `json:"name"`
}

func (h *Handler) UpdateMe(c *gin.Context) {
	userID, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized"})
		return
	}
	var req updateMeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	if h.users == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "user service unavailable", "code": "internal"})
		return
	}
	u, err := h.users.UpdateOwnProfile(c.Request.Context(), userID, req.Name)
	if err != nil {
		writeUserError(c, err)
		return
	}
	c.JSON(http.StatusOK, u)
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
		writeUserError(c, err)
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
		writeUserError(c, err)
		return
	}
	c.JSON(http.StatusCreated, u)
}

func (h *Handler) ListUsers(c *gin.Context) {
	if h.users == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "user service unavailable", "code": "internal"})
		return
	}
	list, err := h.users.ListUsers(c.Request.Context(), service.ListUsersFilter{
		Query:  c.Query("q"),
		Role:   c.Query("role"),
		Status: c.Query("status"),
	})
	if err != nil {
		writeUserError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

type updateUserRequest struct {
	Name   *string `json:"name"`
	Role   *string `json:"role"`
	Status *string `json:"status"`
}

func (h *Handler) UpdateUser(c *gin.Context) {
	targetID, ok := pathID(c)
	if !ok {
		return
	}
	actorID, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized"})
		return
	}
	var req updateUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	if h.users == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "user service unavailable", "code": "internal"})
		return
	}
	u, err := h.users.UpdateUser(c.Request.Context(), actorID, targetID, service.UpdateUserInput{
		Name: req.Name, Role: req.Role, Status: req.Status,
	})
	if err != nil {
		writeUserError(c, err)
		return
	}
	c.JSON(http.StatusOK, u)
}

func (h *Handler) DeleteUser(c *gin.Context) {
	targetID, ok := pathID(c)
	if !ok {
		return
	}
	actorID, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized"})
		return
	}
	if h.users == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "user service unavailable", "code": "internal"})
		return
	}
	if err := h.users.DeleteUser(c.Request.Context(), actorID, targetID); err != nil {
		writeUserError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

type resetPasswordRequest struct {
	NewPassword string `json:"new_password"`
}

func (h *Handler) ResetUserPassword(c *gin.Context) {
	targetID, ok := pathID(c)
	if !ok {
		return
	}
	var req resetPasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	if h.users == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "user service unavailable", "code": "internal"})
		return
	}
	if err := h.users.ResetPassword(c.Request.Context(), targetID, req.NewPassword); err != nil {
		writeUserError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (h *Handler) RegistrationStatus(c *gin.Context) {
	if h.users == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "user service unavailable", "code": "internal"})
		return
	}
	enabled, err := h.users.RegistrationEnabled(c.Request.Context())
	if err != nil {
		writeUserError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"enabled": enabled})
}

type registerRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Name     string `json:"name"`
}

func (h *Handler) RegisterAccount(c *gin.Context) {
	var req registerRequest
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
	u, err := h.users.RegisterUser(c.Request.Context(), req.Username, req.Password, req.Name)
	if err != nil {
		writeUserError(c, err)
		return
	}
	c.JSON(http.StatusCreated, u)
}

func (h *Handler) RegistrationConfig(c *gin.Context) {
	if h.users == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "user service unavailable", "code": "internal"})
		return
	}
	enabled, err := h.users.RegistrationEnabled(c.Request.Context())
	if err != nil {
		writeUserError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"enabled": enabled})
}

type updateRegistrationRequest struct {
	Enabled *bool `json:"enabled"`
}

func (h *Handler) UpdateRegistrationConfig(c *gin.Context) {
	var req updateRegistrationRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.Enabled == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "enabled is required", "code": "invalid_params"})
		return
	}
	if h.users == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "user service unavailable", "code": "internal"})
		return
	}
	if err := h.users.SetRegistrationEnabled(c.Request.Context(), *req.Enabled); err != nil {
		writeUserError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"enabled": *req.Enabled})
}

func writeUserError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrUsernameConflict):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "username_conflict"})
	case errors.Is(err, service.ErrRegistrationDisabled):
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error(), "code": "registration_disabled"})
	case errors.Is(err, service.ErrCannotDisableSelf):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "cannot_disable_self"})
	case errors.Is(err, service.ErrCannotDeleteSelf):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "cannot_delete_self"})
	case errors.Is(err, service.ErrLastAdmin):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "last_admin"})
	case errors.Is(err, service.ErrInvalidCurrentPassword):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_current_password"})
	case errors.Is(err, service.ErrUserNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error(), "code": "not_found"})
	case errors.Is(err, service.ErrInvalidUser), errors.Is(err, service.ErrInvalidRole):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error(), "code": "internal"})
	}
}
