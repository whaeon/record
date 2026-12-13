package handler

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/service"
)

type autoMetricsRequest struct {
	Date        string  `json:"date"`
	StrategyIDs []int64 `json:"strategy_ids"`
}

func (h *Handler) registerSelection(api *gin.RouterGroup) {
	api.POST("/selection/run", h.RunAutoMetrics)
	api.POST("/strategies/:id/auto", h.RunStrategyAutoMetrics)
	api.POST("/selection/preview", h.PreviewSelection)
	api.POST("/strategies/parse", h.ParseStrategy)
	api.GET("/parse/unknowns", h.ParseUnknowns)
	api.POST("/parse/unknowns/status", h.ParseUnknownStatus)
	api.GET("/parse/lexicon", h.ParseLexicon)
	api.POST("/parse/lexicon", h.SaveParseLexicon)
	api.PUT("/parse/lexicon/:id/enabled", h.SetParseLexiconEnabled)
	api.DELETE("/parse/lexicon/:id", h.DeleteParseLexicon)
	api.GET("/strategies/:id/picks", h.StrategyPicks)
	api.GET("/strategies/:id/pick-days", h.StrategyPickDays)
}

// ParseStrategy compiles prose into IR and previews the matches for a date.
func (h *Handler) ParseStrategy(c *gin.Context) {
	var req struct {
		Detail string `json:"detail"`
		Date   string `json:"date"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	if strings.TrimSpace(req.Detail) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "detail is required", "code": "invalid_params"})
		return
	}
	res, err := h.svc.ParseStrategy(c.Request.Context(), req.Detail, req.Date)
	if err != nil {
		writeSelectionError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

// PreviewSelection screens an IR for one date without writing anything.
func (h *Handler) PreviewSelection(c *gin.Context) {
	var req struct {
		Date string           `json:"date"`
		IR   model.StrategyIR `json:"ir"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	if req.Date == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "date is required", "code": "invalid_params"})
		return
	}
	res, err := h.svc.PreviewSelection(c.Request.Context(), req.Date, req.IR)
	if err != nil {
		writeSelectionError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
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
	forwardDays, _ := strconv.Atoi(c.DefaultQuery("forward_days", "3"))
	if forwardDays < 0 || forwardDays > 5 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "forward_days must be 0..5", "code": "invalid_params"})
		return
	}
	list, err := h.svc.StrategyPicks(c.Request.Context(), id, date, forwardDays)
	if err != nil {
		writeSelectionError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// SetStrategyDisplaySource switches the tracking page between auto snapshots
// and manually entered metrics for a strategy.
func (h *Handler) SetStrategyDisplaySource(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req struct {
		Source string `json:"source"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	st, err := h.svc.SetStrategyDisplaySource(c.Request.Context(), id, req.Source)
	if err != nil {
		writeSelectionError(c, err)
		return
	}
	c.JSON(http.StatusOK, st)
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
	case errors.Is(err, service.ErrUnparseable):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "unparseable"})
	case errors.Is(err, service.ErrInvalidIR):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_ir"})
	case errors.Is(err, service.ErrInvalidDate), errors.Is(err, service.ErrInvalidParams):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
	default:
		writeError(c, err)
	}
}

// ParseUnknowns lists unresolved strategy-text fragments.
func (h *Handler) ParseUnknowns(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "200"))
	list, err := h.svc.ParseUnknowns(c.Request.Context(), limit)
	if err != nil {
		writeSelectionError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// ParseUnknownStatus marks a fragment as new / mapped / ignored.
func (h *Handler) ParseUnknownStatus(c *gin.Context) {
	var req struct {
		Normalized string `json:"normalized"`
		Status     string `json:"status"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Normalized == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "normalized and status are required", "code": "invalid_params"})
		return
	}
	if err := h.svc.SetParseUnknownStatus(c.Request.Context(), req.Normalized, req.Status); err != nil {
		writeSelectionError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// ParseLexicon lists user-maintained parse entries.
func (h *Handler) ParseLexicon(c *gin.Context) {
	list, err := h.svc.ParseLexicon(c.Request.Context())
	if err != nil {
		writeSelectionError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// SaveParseLexicon stores one synonym or clause mapping.
func (h *Handler) SaveParseLexicon(c *gin.Context) {
	var req struct {
		Phrase  string `json:"phrase"`
		Kind    string `json:"kind"`
		Mapping string `json:"mapping"`
		Unknown string `json:"unknown"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	entry, err := h.svc.SaveParseLexicon(c.Request.Context(), req.Phrase, req.Kind, req.Mapping, req.Unknown)
	if err != nil {
		writeSelectionError(c, err)
		return
	}
	c.JSON(http.StatusOK, entry)
}

// SetParseLexiconEnabled toggles one entry.
func (h *Handler) SetParseLexiconEnabled(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Enabled == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "enabled is required", "code": "invalid_params"})
		return
	}
	if err := h.svc.SetParseLexiconEnabled(c.Request.Context(), id, *req.Enabled); err != nil {
		writeSelectionError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// DeleteParseLexicon removes one entry.
func (h *Handler) DeleteParseLexicon(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := h.svc.DeleteParseLexicon(c.Request.Context(), id); err != nil {
		writeSelectionError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
