package handler

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/whaeon/record/internal/auth"
	"github.com/whaeon/record/internal/service"
)

func (h *Handler) registerMembership(api *gin.RouterGroup) {
	api.GET("/membership/me", h.GetMembershipMe)
	api.POST("/membership/checkin", h.Checkin)
	api.GET("/membership/points/ledger", h.GetPointsLedger)

	admin := api.Group("/admin", auth.AdminOnly())
	admin.POST("/users/:id/membership/grant", h.AdminGrantMembership)
	admin.POST("/users/:id/membership/revoke", h.AdminRevokeMembership)
	admin.POST("/users/:id/points", h.AdminAdjustPoints)
	admin.GET("/users/:id/points/ledger", h.AdminPointsLedger)
}

func (h *Handler) membershipReady(c *gin.Context) bool {
	if h.membership == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error": "membership service unavailable", "code": "membership_unavailable",
		})
		return false
	}
	return true
}

func (h *Handler) ListMembershipPlans(c *gin.Context) {
	if !h.membershipReady(c) {
		return
	}
	plans, err := h.membership.ListPlans(c.Request.Context())
	if err != nil {
		writeMembershipError(c, err)
		return
	}
	c.JSON(http.StatusOK, plans)
}

func (h *Handler) GetMembershipMe(c *gin.Context) {
	if !h.membershipReady(c) {
		return
	}
	userID, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized"})
		return
	}
	me, err := h.membership.GetMe(c.Request.Context(), userID)
	if err != nil {
		writeMembershipError(c, err)
		return
	}
	c.JSON(http.StatusOK, me)
}

func (h *Handler) Checkin(c *gin.Context) {
	if !h.membershipReady(c) {
		return
	}
	userID, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized"})
		return
	}
	res, err := h.membership.Checkin(c.Request.Context(), userID)
	if err != nil {
		writeMembershipError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

func ledgerLimit(c *gin.Context) int {
	limit, err := strconv.Atoi(c.DefaultQuery("limit", "50"))
	if err != nil || limit <= 0 {
		return 50
	}
	if limit > 200 {
		return 200
	}
	return limit
}

func (h *Handler) GetPointsLedger(c *gin.Context) {
	if !h.membershipReady(c) {
		return
	}
	userID, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized"})
		return
	}
	ledger, err := h.membership.PointsLedger(c.Request.Context(), userID, ledgerLimit(c))
	if err != nil {
		writeMembershipError(c, err)
		return
	}
	c.JSON(http.StatusOK, ledger)
}

type grantMembershipRequest struct {
	PlanCode     string `json:"plan_code"`
	DurationDays int    `json:"duration_days"`
	Extend       bool   `json:"extend"`
	Reason       string `json:"reason"`
}

func (h *Handler) AdminGrantMembership(c *gin.Context) {
	if !h.membershipReady(c) {
		return
	}
	targetID, ok := pathID(c)
	if !ok {
		return
	}
	actorID, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized"})
		return
	}
	var req grantMembershipRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	status, err := h.membership.GrantMembership(
		c.Request.Context(), actorID, targetID, req.PlanCode, req.DurationDays, req.Extend, req.Reason,
	)
	if err != nil {
		writeMembershipError(c, err)
		return
	}
	c.JSON(http.StatusOK, status)
}

type revokeMembershipRequest struct {
	Reason string `json:"reason"`
}

func (h *Handler) AdminRevokeMembership(c *gin.Context) {
	if !h.membershipReady(c) {
		return
	}
	targetID, ok := pathID(c)
	if !ok {
		return
	}
	actorID, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized"})
		return
	}
	var req revokeMembershipRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	status, err := h.membership.RevokeMembership(c.Request.Context(), actorID, targetID, req.Reason)
	if err != nil {
		writeMembershipError(c, err)
		return
	}
	c.JSON(http.StatusOK, status)
}

type adjustPointsRequest struct {
	Delta  int    `json:"delta"`
	Reason string `json:"reason"`
}

func (h *Handler) AdminAdjustPoints(c *gin.Context) {
	if !h.membershipReady(c) {
		return
	}
	targetID, ok := pathID(c)
	if !ok {
		return
	}
	actorID, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized"})
		return
	}
	var req adjustPointsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	res, err := h.membership.AdjustPoints(c.Request.Context(), actorID, targetID, req.Delta, req.Reason)
	if err != nil {
		writeMembershipError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *Handler) AdminPointsLedger(c *gin.Context) {
	if !h.membershipReady(c) {
		return
	}
	targetID, ok := pathID(c)
	if !ok {
		return
	}
	ledger, err := h.membership.AdminPointsLedger(c.Request.Context(), targetID, ledgerLimit(c))
	if err != nil {
		writeMembershipError(c, err)
		return
	}
	c.JSON(http.StatusOK, ledger)
}

func writeMembershipPolicyError(c *gin.Context, err error) bool {
	var quotaErr *service.QuotaError
	if errors.As(err, &quotaErr) {
		c.JSON(http.StatusForbidden, gin.H{
			"error": quotaErr.Error(), "code": "quota_exceeded",
			"feature": quotaErr.Feature, "plan": quotaErr.PlanCode,
			"limit": quotaErr.Limit, "used": quotaErr.Used,
		})
		return true
	}
	var requiredErr *service.MembershipRequiredError
	if errors.As(err, &requiredErr) {
		c.JSON(http.StatusForbidden, gin.H{
			"error": requiredErr.Error(), "code": "membership_required",
			"feature": requiredErr.Feature, "plan": requiredErr.PlanCode,
			"limit": requiredErr.Limit, "required_plan": "pro",
		})
		return true
	}
	if errors.Is(err, service.ErrInsufficientPoints) {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": err.Error(), "code": "insufficient_points",
		})
		return true
	}
	return false
}

func writeMembershipError(c *gin.Context, err error) {
	if writeMembershipPolicyError(c, err) {
		return
	}
	switch {
	case errors.Is(err, service.ErrMembershipInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
	case errors.Is(err, service.ErrUserNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error(), "code": "not_found"})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error(), "code": "internal"})
	}
}
