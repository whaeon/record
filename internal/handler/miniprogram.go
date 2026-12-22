package handler

import (
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/whaeon/record/internal/model"
)

func (h *Handler) registerMiniProgram(api *gin.RouterGroup) {
	api.GET("/miniprogram/overview", h.GetMiniProgramOverview)
}

type miniProgramMarketSummary struct {
	Date              string  `json:"date"`
	Up                int     `json:"up"`
	Down              int     `json:"down"`
	Flat              int     `json:"flat"`
	Suspended         int     `json:"suspended"`
	LimitUp           int     `json:"limit_up"`
	LimitDown         int     `json:"limit_down"`
	LimitDownFromPool bool    `json:"limit_down_from_pool"`
	CoverageComplete  bool    `json:"coverage_complete"`
	BarsRatio         float64 `json:"bars_ratio"`
}

type miniProgramOverviewResponse struct {
	Date        string                   `json:"date"`
	Market      miniProgramMarketSummary `json:"market"`
	MetricsDate string                   `json:"metrics_date"`
	Metrics     []model.StrategyMetric   `json:"metrics"`
}

// GetMiniProgramOverview is the compact home payload for the mini program. It
// reuses the existing market-overview semantics and latest metric date, but
// omits large stock lists so the first screen stays lightweight.
func (h *Handler) GetMiniProgramOverview(c *gin.Context) {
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
	dates, err := h.svc.ListMetricDates(c.Request.Context())
	if err != nil {
		writeError(c, err)
		return
	}
	metricsDate := ""
	if len(dates) > 0 {
		metricsDate = dates[len(dates)-1]
	}
	metrics := make([]model.StrategyMetric, 0)
	if metricsDate != "" {
		metrics, err = h.svc.ListMetrics(c.Request.Context(), metricsDate, metricsDate, "", "auto")
		if err != nil {
			writeError(c, err)
			return
		}
		if metrics == nil {
			metrics = make([]model.StrategyMetric, 0)
		}
	}
	c.JSON(http.StatusOK, miniProgramOverviewResponse{
		Date: overview.Date,
		Market: miniProgramMarketSummary{
			Date:              overview.Date,
			Up:                overview.Up,
			Down:              overview.Down,
			Flat:              overview.Flat,
			Suspended:         overview.Suspended,
			LimitUp:           overview.LimitUp,
			LimitDown:         overview.LimitDown,
			LimitDownFromPool: overview.LimitDownFromPool,
			CoverageComplete:  overview.Coverage.Complete,
			BarsRatio:         overview.Coverage.BarsRatio,
		},
		MetricsDate: metricsDate,
		Metrics:     metrics,
	})
}
