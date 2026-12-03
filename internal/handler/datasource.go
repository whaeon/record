package handler

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/whaeon/record/internal/service"
)

func (h *Handler) registerDatasource(api *gin.RouterGroup) {
	api.GET("/datasource/capabilities", h.DatasourceCapabilities)
	api.GET("/datasource/routing", h.DatasourceRouting)
	api.GET("/datasource/datasets", h.DatasourceDatasets)
	api.GET("/datasource/runs", h.DatasourceRuns)
	api.POST("/datasource/test", h.DatasourceTest)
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

func (h *Handler) DatasourceRuns(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	list, err := h.svc.Datasource().ListRuns(c.Request.Context(), c.Query("dataset"), limit)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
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
