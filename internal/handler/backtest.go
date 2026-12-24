package handler

import (
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/whaeon/record/internal/auth"
	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/service"
)

type backtestCreateRequest struct {
	StrategyID int64                 `json:"strategy_id"`
	RevisionID int64                 `json:"revision_id"`
	From       string                `json:"from"`
	To         string                `json:"to"`
	Config     *model.BacktestConfig `json:"config"`
}

func (h *Handler) registerBacktest(api *gin.RouterGroup) {
	api.POST("/backtests", h.CreateBacktest)
	api.GET("/backtests", h.ListBacktests)
	api.GET("/backtests/:id", h.GetBacktest)
	api.GET("/backtests/:id/orders", h.BacktestOrders)
	api.GET("/backtests/:id/daily", h.BacktestDaily)
	api.POST("/backtests/:id/cancel", h.CancelBacktest)
	api.POST("/backtests/:id/star", h.StarBacktest)
	api.POST("/backtests/:id/variants", h.CreateBacktestVariants)
	api.GET("/backtests/:id/variants", h.ListBacktestVariants)
	api.POST("/backtests/:id/walk-forward", h.CreateBacktestWalkForward)
	api.DELETE("/backtests/:id", h.DeleteBacktest)
}

func (h *Handler) CreateBacktest(c *gin.Context) {
	var req backtestCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	userID, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized"})
		return
	}
	run, err := h.svc.Backtest().CreateRun(c.Request.Context(), userID, service.BacktestRequest{
		StrategyID: req.StrategyID, RevisionID: req.RevisionID,
		From: req.From, To: req.To, Config: req.Config,
	})
	if err != nil {
		switch {
		case errors.Is(err, service.ErrBacktestActive):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "backtest_in_progress"})
		case errors.Is(err, service.ErrInvalidBacktest):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		case errors.Is(err, service.ErrNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error(), "code": "not_found"})
		default:
			writeError(c, err)
		}
		return
	}
	c.JSON(http.StatusAccepted, run)
}

func (h *Handler) CreateBacktestWalkForward(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	userID, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized"})
		return
	}
	var req model.WalkForwardConfig
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	run, err := h.svc.Backtest().CreateWalkForward(c.Request.Context(), userID, id, req)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrBacktestActive):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "backtest_in_progress"})
		case errors.Is(err, service.ErrInvalidBacktest):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		case errors.Is(err, service.ErrNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error(), "code": "not_found"})
		default:
			writeError(c, err)
		}
		return
	}
	c.JSON(http.StatusAccepted, run)
}

func (h *Handler) CreateBacktestVariants(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	userID, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized"})
		return
	}
	var req struct {
		Kinds []string `json:"kinds"`
	}
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	runs, err := h.svc.Backtest().CreateVariants(c.Request.Context(), userID, id, req.Kinds)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrBacktestActive):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "backtest_in_progress"})
		case errors.Is(err, service.ErrInvalidBacktest):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		case errors.Is(err, service.ErrNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error(), "code": "not_found"})
		default:
			writeError(c, err)
		}
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"items": runs})
}

func (h *Handler) ListBacktestVariants(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	list, err := h.svc.Backtest().ListVariants(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, service.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error(), "code": "not_found"})
			return
		}
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": list})
}

func (h *Handler) ListBacktests(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	list, err := h.svc.Backtest().ListRuns(c.Request.Context(), limit)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

func (h *Handler) GetBacktest(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	run, err := h.svc.Backtest().GetRun(c.Request.Context(), id)
	if err != nil {
		writeBacktestError(c, err)
		return
	}
	c.JSON(http.StatusOK, run)
}

func (h *Handler) StarBacktest(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req struct {
		Starred *bool `json:"starred"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Starred == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "starred is required", "code": "invalid_params"})
		return
	}
	run, err := h.svc.Backtest().SetRunStarred(c.Request.Context(), id, *req.Starred)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error(), "code": "not_found"})
		default:
			writeError(c, err)
		}
		return
	}
	c.JSON(http.StatusOK, run)
}

func (h *Handler) BacktestOrders(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if _, err := h.svc.Backtest().GetRun(c.Request.Context(), id); err != nil {
		writeBacktestError(c, err)
		return
	}
	list, err := h.svc.Backtest().Orders(c.Request.Context(), id)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

func (h *Handler) BacktestDaily(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if _, err := h.svc.Backtest().GetRun(c.Request.Context(), id); err != nil {
		writeBacktestError(c, err)
		return
	}
	list, err := h.svc.Backtest().Daily(c.Request.Context(), id)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

func (h *Handler) CancelBacktest(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	run, err := h.svc.Backtest().Cancel(c.Request.Context(), id)
	if err != nil {
		writeBacktestError(c, err)
		return
	}
	c.JSON(http.StatusOK, run)
}

func (h *Handler) DeleteBacktest(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := h.svc.Backtest().Delete(c.Request.Context(), id); err != nil {
		writeBacktestError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func writeBacktestError(c *gin.Context, err error) {
	if writeMembershipPolicyError(c, err) {
		return
	}
	switch {
	case errors.Is(err, service.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error(), "code": "not_found"})
	case errors.Is(err, service.ErrInvalidBacktest):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
	default:
		writeError(c, err)
	}
}
