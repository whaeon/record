package handler

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/whaeon/record/internal/service"
)

func (h *Handler) ListIndices(c *gin.Context) {
	if h.svc == nil || h.svc.Datasource() == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "datasource unavailable", "code": "datasource_unavailable"})
		return
	}
	list, err := h.svc.Datasource().ListIndices(c.Request.Context())
	if err != nil {
		writeIndexError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

func (h *Handler) IndexBars(c *gin.Context) {
	if h.svc == nil || h.svc.Datasource() == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "datasource unavailable", "code": "datasource_unavailable"})
		return
	}
	symbol := c.Param("symbol")
	period := c.DefaultQuery("period", "daily")
	if period != "daily" && period != "minute" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "period must be daily or minute", "code": "invalid_params"})
		return
	}
	from := c.Query("from")
	to := c.Query("to")
	for _, value := range []string{from, to} {
		if value == "" {
			continue
		}
		if _, err := time.Parse("2006-01-02", value); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "from/to must be YYYY-MM-DD", "code": "invalid_params"})
			return
		}
	}
	if from != "" && to != "" && from > to {
		c.JSON(http.StatusBadRequest, gin.H{"error": "from must be <= to", "code": "invalid_params"})
		return
	}
	limit := 500
	if raw := c.Query("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 2000 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "limit must be 1..2000", "code": "invalid_params"})
			return
		}
		limit = parsed
	}
	bars, err := h.svc.Datasource().IndexBars(c.Request.Context(), symbol, period, from, to, limit)
	if err != nil {
		writeIndexError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"symbol": symbol, "period": period, "bars": bars})
}

func writeIndexError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrIndexNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "index symbol not found", "code": "not_found"})
	case errors.Is(err, service.ErrDatasourceUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "datasource unavailable", "code": "datasource_unavailable"})
	case errors.Is(err, service.ErrInvalidDate):
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid index query", "code": "invalid_params"})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error(), "code": "internal"})
	}
}
