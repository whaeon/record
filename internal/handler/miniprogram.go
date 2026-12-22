package handler

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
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

type miniProgramPublicOverviewResponse struct {
	Date   string                   `json:"date"`
	Market miniProgramMarketSummary `json:"market"`
}

// GetMiniProgramPublicOverview is the guest-accessible market summary used
// before login. Personal metrics are intentionally omitted from this payload.
func (h *Handler) GetMiniProgramPublicOverview(c *gin.Context) {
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
	c.JSON(http.StatusOK, miniProgramPublicOverviewResponse{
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
	})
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

// GetMiniProgramAvailableDates exposes data-backed trading dates for date
// pickers. Only days with stored daily bars are returned; bars counts let the
// client warn when a day has sparse history.
func (h *Handler) GetMiniProgramAvailableDates(c *gin.Context) {
	limit := 500
	if raw := c.Query("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 || parsed > 1000 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "limit must be 1..1000", "code": "invalid_params"})
			return
		}
		limit = parsed
	}
	res, err := h.svc.Datasource().AvailableDates(c.Request.Context(), limit)
	if err != nil {
		writeDatasourceError(c, err)
		return
	}
	if res.Dates == nil {
		res.Dates = []model.DateBarCount{}
	}
	c.JSON(http.StatusOK, res)
}
