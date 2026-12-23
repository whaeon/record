package handler

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/whaeon/record/internal/repository"
	"github.com/whaeon/record/internal/service"
)

func (h *Handler) registerScreening(api *gin.RouterGroup) {
	api.POST("/screening/jobs", h.CreateScreeningJob)
	api.GET("/screening/jobs", h.ListScreeningJobs)
	api.GET("/screening/jobs/:id", h.GetScreeningJob)
	api.POST("/screening/jobs/:id/cancel", h.CancelScreeningJob)
}

// CreateScreeningJob queues a strategy-screening pass over a trading-day range.
func (h *Handler) CreateScreeningJob(c *gin.Context) {
	var req struct {
		From        string  `json:"from"`
		To          string  `json:"to"`
		StrategyIDs []int64 `json:"strategy_ids"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	for _, v := range []string{req.From, req.To} {
		if v == "" {
			continue
		}
		if _, err := time.Parse("2006-01-02", v); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "dates must be YYYY-MM-DD", "code": "invalid_params"})
			return
		}
	}
	job, err := h.svc.CreateScreeningJob(c.Request.Context(), req.From, req.To, req.StrategyIDs)
	if err != nil {
		writeScreeningError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, job)
}

func (h *Handler) ListScreeningJobs(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))
	list, err := h.svc.ListScreeningJobs(c.Request.Context(), limit)
	if err != nil {
		writeScreeningError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

func (h *Handler) GetScreeningJob(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid job id", "code": "invalid_params"})
		return
	}
	job, err := h.svc.GetScreeningJob(c.Request.Context(), id)
	if err != nil {
		writeScreeningError(c, err)
		return
	}
	c.JSON(http.StatusOK, job)
}

func (h *Handler) CancelScreeningJob(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid job id", "code": "invalid_params"})
		return
	}
	job, err := h.svc.CancelScreeningJob(c.Request.Context(), id)
	if err != nil {
		writeScreeningError(c, err)
		return
	}
	c.JSON(http.StatusOK, job)
}

func writeScreeningError(c *gin.Context, err error) {
	if writeMembershipPolicyError(c, err) {
		return
	}
	switch {
	case errors.Is(err, service.ErrInvalidScreening):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
	case errors.Is(err, repository.ErrScreeningActive):
		c.JSON(http.StatusConflict, gin.H{"error": "a screening job is already running", "code": "screening_in_progress"})
	case errors.Is(err, service.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "screening job not found", "code": "not_found"})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error(), "code": "internal"})
	}
}
