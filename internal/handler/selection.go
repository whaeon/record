package handler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/whaeon/record/internal/service"
)

type autoMetricsRequest struct {
	Date        string  `json:"date"`
	StrategyIDs []int64 `json:"strategy_ids"`
}

func (h *Handler) registerSelection(api *gin.RouterGroup) {
	api.POST("/selection/run", h.RunAutoMetrics)
	api.POST("/strategies/:id/auto", h.RunStrategyAutoMetrics)
	api.GET("/strategies/:id/picks", h.StrategyPicks)
	api.GET("/strategies/:id/pick-days", h.StrategyPickDays)
}

// StrategyPicks returns one strategy/date pick snapshot (date required).
func (h *Handler) StrategyPicks(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	date := c.Query("date")
	if date == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "date is required", "code": "invalid_params"})
		return
	}
	list, err := h.svc.StrategyPicks(c.Request.Context(), id, date)
	if err != nil {
		writeSelectionError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// StrategyPickDays lists dates that have pick snapshots, newest first.
func (h *Handler) StrategyPickDays(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	list, err := h.svc.StrategyPickDays(c.Request.Context(), id, c.Query("from"), c.Query("to"))
	if err != nil {
		writeSelectionError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// RunAutoMetrics computes auto metrics for a date across all active strategies
// or a given subset. It never overwrites manual rows.
func (h *Handler) RunAutoMetrics(c *gin.Context) {
	var req autoMetricsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	if req.Date == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "date is required", "code": "invalid_params"})
		return
	}
	results, err := h.svc.RunAutoMetrics(c.Request.Context(), service.AutoMetricsRequest{
		Date:        req.Date,
		StrategyIDs: req.StrategyIDs,
	})
	if err != nil {
		writeSelectionError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"date": req.Date, "results": results})
}

// RunStrategyAutoMetrics computes auto metrics for a single strategy/date.
func (h *Handler) RunStrategyAutoMetrics(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req autoMetricsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	if req.Date == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "date is required", "code": "invalid_params"})
		return
	}
	results, err := h.svc.RunAutoMetrics(c.Request.Context(), service.AutoMetricsRequest{
		Date:        req.Date,
		StrategyIDs: []int64{id},
	})
	if err != nil {
		writeSelectionError(c, err)
		return
	}
	if len(results) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "strategy not found", "code": "not_found"})
		return
	}
	c.JSON(http.StatusOK, results[0])
}

func writeSelectionError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrDatasourceUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "data source service unavailable", "code": "datasource_unavailable"})
	case errors.Is(err, service.ErrNoSelectionData):
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "no selection data for date (run collection first)", "code": "no_data"})
	case errors.Is(err, service.ErrNoActiveStrategies):
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "no active strategies", "code": "no_active_strategies"})
	case errors.Is(err, service.ErrInvalidDate):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
	default:
		writeError(c, err)
	}
}
