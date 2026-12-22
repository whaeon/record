package handler

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/whaeon/record/internal/auth"
	"github.com/whaeon/record/internal/service"
)

func (h *Handler) registerScheduler(api *gin.RouterGroup) {
	admin := api.Group("/schedule", auth.AdminOnly())
	admin.GET("/runs", h.ListScheduleRuns)
	admin.GET("/config", h.ScheduleConfig)
	admin.GET("/session", h.ScheduleSession)
	admin.POST("/run", h.RunSchedule)
	admin.POST("/runs/:id/retry", h.RetryScheduleRun)
}

func (h *Handler) ScheduleConfig(c *gin.Context) {
	c.JSON(http.StatusOK, h.svc.Scheduler().Config(c.Request.Context()))
}

// ScheduleSession returns the day's collection session progress (complete /
// incomplete datasets, current round, next retry time). A missing session
// returns 200 with a null body so the UI can render "not started yet".
func (h *Handler) ScheduleSession(c *gin.Context) {
	date := c.Query("date")
	if date != "" {
		if _, err := time.Parse("2006-01-02", date); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "date must be YYYY-MM-DD", "code": "invalid_params"})
			return
		}
	}
	sess, err := h.svc.ScheduleSession(c.Request.Context(), date)
	if err != nil {
		writeScheduleError(c, err)
		return
	}
	c.JSON(http.StatusOK, sess)
}

func (h *Handler) ListScheduleRuns(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	list, err := h.svc.ListScheduleRuns(c.Request.Context(), limit)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

type scheduleRunRequest struct {
	Date  string `json:"date"`
	Force bool   `json:"force"`
}

type scheduleRetryRequest struct {
	Date string `json:"date"`
}

func (h *Handler) RunSchedule(c *gin.Context) {
	var req scheduleRunRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	if req.Date == "" {
		req.Date = time.Now().Format("2006-01-02")
	}
	if _, err := time.Parse("2006-01-02", req.Date); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "date must be YYYY-MM-DD", "code": "invalid_params"})
		return
	}
	run, err := h.svc.RunSchedule(c.Request.Context(), req.Date, "manual", nil, req.Force)
	if err != nil {
		writeScheduleError(c, err)
		return
	}
	c.JSON(http.StatusOK, run)
}

func (h *Handler) RetryScheduleRun(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid run id", "code": "invalid_params"})
		return
	}
	var req scheduleRetryRequest
	if err := c.ShouldBindJSON(&req); err != nil && err.Error() != "EOF" {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	run, err := h.svc.RetryScheduleRun(c.Request.Context(), id, req.Date)
	if err != nil {
		writeScheduleError(c, err)
		return
	}
	c.JSON(http.StatusOK, run)
}

func writeScheduleError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrSchedulerBusy):
		c.JSON(http.StatusConflict, gin.H{"error": "scheduler is already running", "code": "scheduler_busy"})
	case errors.Is(err, service.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error(), "code": "not_found"})
	case errors.Is(err, service.ErrInvalidDate):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
	default:
		writeError(c, err)
	}
}
