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

func (h *Handler) registerDatasource(api *gin.RouterGroup) {
	api.GET("/datasource/capabilities", h.DatasourceCapabilities)
	api.GET("/datasource/routing", h.DatasourceRouting)
	api.GET("/datasource/datasets", h.DatasourceDatasets)
	api.GET("/datasource/runs", h.DatasourceRuns)
	api.GET("/datasource/runs/:id", h.DatasourceRun)
	api.POST("/datasource/test", h.DatasourceTest)
	api.GET("/datasource/data/:dataset", h.DatasourceData)
	api.GET("/datasource/coverage", h.DatasourceCoverage)
	api.POST("/datasource/backfill", h.DatasourceBackfill)
}

func (h *Handler) DatasourceCapabilities(c *gin.Context) {
	raw, err := h.svc.Datasource().Capabilities(c.Request.Context())
	if err != nil {
		writeDatasourceError(c, err)
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", raw)
}

func (h *Handler) DatasourceRouting(c *gin.Context) {
	raw, err := h.svc.Datasource().Routing(c.Request.Context())
	if err != nil {
		writeDatasourceError(c, err)
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", raw)
}

func (h *Handler) DatasourceDatasets(c *gin.Context) {
	raw, err := h.svc.Datasource().Datasets(c.Request.Context())
	if err != nil {
		writeDatasourceError(c, err)
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", raw)
}

// DatasourceCoverage returns per-dataset coverage over the last N trading days.
func (h *Handler) DatasourceCoverage(c *gin.Context) {
	days, _ := strconv.Atoi(c.DefaultQuery("days", "7"))
	list, err := h.svc.Datasource().Coverage(c.Request.Context(), days)
	if err != nil {
		writeDatasourceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"datasets": list})
}

func (h *Handler) DatasourceRuns(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	filter := repository.RunFilter{
		Dataset: c.Query("dataset"),
		Status:  c.Query("status"),
		From:    c.Query("from"),
		To:      c.Query("to"),
		Limit:   limit,
	}
	for _, key := range []string{"from", "to"} {
		if v := c.Query(key); v != "" {
			if _, err := time.Parse("2006-01-02", v); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": key + " must be YYYY-MM-DD", "code": "invalid_params"})
				return
			}
		}
	}
	list, err := h.svc.Datasource().ListRuns(c.Request.Context(), filter)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

func (h *Handler) DatasourceRun(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid run id", "code": "invalid_params"})
		return
	}
	run, err := h.svc.Datasource().GetRun(c.Request.Context(), id)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, run)
}

func (h *Handler) DatasourceData(c *gin.Context) {
	dataset := c.Param("dataset")
	params := map[string]string{}
	for _, key := range []string{"date", "start", "end", "code", "codes", "board", "status", "limit", "offset"} {
		if v := c.Query(key); v != "" {
			params[key] = v
		}
	}
	raw, err := h.svc.Datasource().BrowseData(c.Request.Context(), dataset, params)
	if err != nil {
		var upstream *service.DatasourceUpstreamError
		if errors.As(err, &upstream) {
			c.Data(upstream.Status, "application/json; charset=utf-8", upstream.Body)
			return
		}
		writeDatasourceError(c, err)
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", raw)
}

type datasourceTestRequest struct {
	Dataset string         `json:"dataset"`
	Params  map[string]any `json:"params"`
}

func (h *Handler) DatasourceTest(c *gin.Context) {
	var req datasourceTestRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	if req.Dataset == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "dataset is required", "code": "invalid_params"})
		return
	}
	if req.Params == nil {
		req.Params = map[string]any{}
	}
	result, err := h.svc.Datasource().TestConnection(c.Request.Context(), req.Dataset, req.Params)
	if err != nil {
		writeDatasourceError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

type datasourceBackfillRequest struct {
	Dataset string         `json:"dataset"`
	From    string         `json:"from"`
	To      string         `json:"to"`
	Params  map[string]any `json:"params"`
}

func (h *Handler) DatasourceBackfill(c *gin.Context) {
	var req datasourceBackfillRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	if req.Dataset == "" || req.From == "" || req.To == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "dataset, from and to are required", "code": "invalid_params"})
		return
	}
	results, err := h.svc.Datasource().Backfill(c.Request.Context(), req.Dataset, req.From, req.To, req.Params)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"dataset": req.Dataset, "from": req.From, "to": req.To, "results": results})
}

func writeDatasourceError(c *gin.Context, err error) {
	if errors.Is(err, service.ErrDatasourceUnavailable) {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error": "data source service unavailable",
			"code":  "datasource_unavailable",
		})
		return
	}
	c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error(), "code": "internal"})
}
