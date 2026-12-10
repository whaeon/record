package handler

import (
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

func (h *Handler) registerMarket(api *gin.RouterGroup) {
	api.GET("/market/overview", h.GetMarketOverview)
}

// GetMarketOverview returns the day's market breadth snapshot (up/down/flat,
// limit-up/limit-down, pct_chg distribution buckets, suspended list). When
// date is empty it resolves the latest trading date.
func (h *Handler) GetMarketOverview(c *gin.Context) {
	date := c.Query("date")
	if date != "" {
		if _, err := time.Parse("2006-01-02", date); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "date must be YYYY-MM-DD", "code": "invalid_params"})
			return
		}
	}
	overview, err := h.svc.Datasource().MarketOverview(c.Request.Context(), date)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "no daily bars available", "code": "no_data"})
			return
		}
		writeDatasourceError(c, err)
		return
	}
	c.JSON(http.StatusOK, overview)
}
