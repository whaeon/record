package handler

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/whaeon/record/internal/auth"
	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/repository"
	"github.com/whaeon/record/internal/service"
)

func (h *Handler) registerDatasource(api *gin.RouterGroup) {
	// Display metadata is shared with ordinary users (dataset/field labels in
	// strategy pages); all collection/import/coverage capabilities are admin-only.
	api.GET("/datasource/metadata", h.DatasourceMetadata)

	admin := api.Group("/datasource", auth.AdminOnly())
	admin.GET("/capabilities", h.DatasourceCapabilities)
	admin.GET("/routing", h.DatasourceRouting)
	admin.GET("/datasets", h.DatasourceDatasets)
	admin.GET("/runs", h.DatasourceRuns)
	admin.GET("/runs/:id", h.DatasourceRun)
	admin.POST("/test", h.DatasourceTest)
	admin.POST("/collect", h.DatasourceCollect)
	admin.POST("/recollect", h.DatasourceRecollect)
	admin.GET("/data/:dataset", h.DatasourceData)
	admin.GET("/coverage", h.DatasourceCoverage)
	admin.GET("/coverage/:dataset/failures", h.DatasourceCoverageFailures)
	admin.GET("/coverage/:dataset/snapshot", h.DatasourceSnapshotChanges)
	admin.POST("/coverage/:dataset/ack", h.DatasourceCoverageAck)
	admin.DELETE("/coverage/:dataset/ack/:date", h.DatasourceCoverageUnack)
	admin.POST("/backfill", h.DatasourceBackfill)
	admin.GET("/backfill", h.DatasourceBackfillJobs)
	admin.GET("/backfill/:id", h.DatasourceBackfillJob)
	admin.POST("/backfill/:id/cancel", h.DatasourceBackfillCancel)
	admin.POST("/backfill/:id/retry", h.DatasourceBackfillRetry)
	admin.GET("/auto-backfill", h.DatasourceAutoBackfill)
	admin.POST("/auto-backfill/pause", h.DatasourceAutoBackfillPause)
	admin.POST("/auto-backfill/resume", h.DatasourceAutoBackfillResume)
	admin.POST("/auto-backfill/run", h.DatasourceAutoBackfillRun)
	admin.POST("/uploads", h.DatasourceUpload)
	admin.GET("/uploads", h.DatasourceUploads)
	admin.GET("/uploads/:id", h.DatasourceUploadJob)
	admin.GET("/export", h.DatasourceExport)
	admin.POST("/import", h.DatasourceImport)
}

// DatasourceExport streams a canonical gzip CSV export produced by the
// datasource service. The browser downloads it as a file.
func (h *Handler) DatasourceExport(c *gin.Context) {
	dataset := c.Query("dataset")
	start := c.Query("start")
	end := c.Query("end")
	resp, err := h.svc.Datasource().ExportDataset(c.Request.Context(), dataset, start, end)
	if err != nil {
		writeDatasourceError(c, err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		c.Data(resp.StatusCode, "application/json; charset=utf-8", raw)
		return
	}
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		c.Header("Content-Disposition", cd)
	}
	c.DataFromReader(resp.StatusCode, resp.ContentLength, resp.Header.Get("Content-Type"), resp.Body, nil)
}

// DatasourceImport streams one canonical export package to the datasource
// service for background-free upsert and ledger refresh.
func (h *Handler) DatasourceImport(c *gin.Context) {
	const uploadLimit = 4 << 30
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, uploadLimit+16<<20)
	raw, status, err := h.svc.Datasource().ImportCanonical(c.Request.Context(), c.GetHeader("Content-Type"), c.Request.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{
				"error": "upload too large (max 4GB)", "code": "invalid_params",
			})
			return
		}
		writeDatasourceError(c, err)
		return
	}
	c.Data(status, "application/json; charset=utf-8", raw)
}

// DatasourceUpload proxies a multipart TDX upload to the datasource service.
// The body is bounded here and the datasource validates extensions, ZIP limits
// and file contents.
func (h *Handler) DatasourceUpload(c *gin.Context) {
	// Stream straight to the datasource service: a multi-GB import must not be
	// buffered in the API process. MaxBytesReader aborts the read once the cap
	// is crossed, and the transport error is mapped back to 413 below.
	const uploadLimit = 4 << 30
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, uploadLimit+16<<20)
	raw, status, err := h.svc.Datasource().Upload(c.Request.Context(), c.GetHeader("Content-Type"), c.Request.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{
				"error": "upload too large (max 4GB)", "code": "invalid_params",
			})
			return
		}
		writeDatasourceError(c, err)
		return
	}
	c.Data(status, "application/json; charset=utf-8", raw)
}

func (h *Handler) DatasourceUploads(c *gin.Context) {
	raw, status, err := h.svc.Datasource().Uploads(c.Request.Context(), c.Query("limit"))
	if err != nil {
		writeDatasourceError(c, err)
		return
	}
	c.Data(status, "application/json; charset=utf-8", raw)
}

func (h *Handler) DatasourceUploadJob(c *gin.Context) {
	raw, status, err := h.svc.Datasource().UploadJob(c.Request.Context(), c.Param("id"))
	if err != nil {
		writeDatasourceError(c, err)
		return
	}
	c.Data(status, "application/json; charset=utf-8", raw)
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

func (h *Handler) DatasourceMetadata(c *gin.Context) {
	raw, err := h.svc.Datasource().Metadata(c.Request.Context())
	if err != nil {
		writeDatasourceError(c, err)
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", raw)
}

// DatasourceCollect fetches one dataset once (normal completeness pre-check,
// no replacement). It is used for actions that target a single dataset — most
// notably refreshing the securities snapshot — so they do not launch a whole
// scheduled collection round.
func (h *Handler) DatasourceCollect(c *gin.Context) {
	var req struct {
		Dataset string `json:"dataset"`
		Date    string `json:"date"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	if req.Dataset == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "dataset is required", "code": "invalid_params"})
		return
	}
	if req.Date != "" {
		if _, err := time.Parse("2006-01-02", req.Date); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "date must be YYYY-MM-DD", "code": "invalid_params"})
			return
		}
	}
	res, err := h.svc.Datasource().Collect(c.Request.Context(), req.Dataset, req.Date)
	if err != nil {
		writeDatasourceError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

// DatasourceRecollect re-fetches one dataset for one day even when it already
// looks complete, replacing the stored rows and returning the diff. This is the
// explicit "强制重采" path; normal collection and retry never replace data.
func (h *Handler) DatasourceRecollect(c *gin.Context) {
	var req struct {
		Dataset string `json:"dataset"`
		Date    string `json:"date"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	if req.Dataset == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "dataset is required", "code": "invalid_params"})
		return
	}
	if req.Date != "" {
		if _, err := time.Parse("2006-01-02", req.Date); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "date must be YYYY-MM-DD", "code": "invalid_params"})
			return
		}
	}
	res, err := h.svc.Datasource().Recollect(c.Request.Context(), req.Dataset, req.Date)
	if err != nil {
		writeDatasourceError(c, err)
		return
	}
	// The canonical rows changed, so refresh the ledger before the caller reads
	// coverage again.
	if _, herr := h.svc.Datasource().HealCoverage(c.Request.Context(), true); herr != nil {
		_ = herr
	}
	c.JSON(http.StatusOK, res)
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

// DatasourceCoverageFailures lists a dataset's failed ledger days, split by
// acknowledgement, so the detail page can offer per-day confirmation.
func (h *Handler) DatasourceCoverageFailures(c *gin.Context) {
	dataset := c.Param("dataset")
	list, err := h.svc.Datasource().Failures(c.Request.Context(), dataset)
	if err != nil {
		writeDatasourceError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// DatasourceSnapshotChanges lists the stocks that entered or left a snapshot
// dataset's universe on the most recent snapshot date.
func (h *Handler) DatasourceSnapshotChanges(c *gin.Context) {
	changes, err := h.svc.Datasource().SnapshotChanges(c.Request.Context(), c.Param("dataset"))
	if err != nil {
		writeDatasourceError(c, err)
		return
	}
	c.JSON(http.StatusOK, changes)
}

type coverageAckRequest struct {
	Date string `json:"date"`
	Note string `json:"note"`
}

// DatasourceCoverageAck acknowledges one failed day (body.date) or every
// unresolved failed day of the dataset (no date). Returns refreshed coverage.
func (h *Handler) DatasourceCoverageAck(c *gin.Context) {
	var req coverageAckRequest
	if err := c.ShouldBindJSON(&req); err != nil && err.Error() != "EOF" {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	cov, err := h.svc.Datasource().AckFailure(c.Request.Context(), c.Param("dataset"), req.Date, req.Note)
	if err != nil {
		writeDatasourceError(c, err)
		return
	}
	c.JSON(http.StatusOK, cov)
}

// DatasourceCoverageUnack revokes the acknowledgement of one failed day.
func (h *Handler) DatasourceCoverageUnack(c *gin.Context) {
	cov, err := h.svc.Datasource().UnackFailure(c.Request.Context(), c.Param("dataset"), c.Param("date"))
	if err != nil {
		writeDatasourceError(c, err)
		return
	}
	c.JSON(http.StatusOK, cov)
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

// DatasourceBackfill creates a background backfill job and returns it
// immediately (202). Progress is polled via GET /datasource/backfill/{id}.
func (h *Handler) DatasourceBackfill(c *gin.Context) {
	var req datasourceBackfillRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	job, err := h.svc.Scheduler().CreateBackfillJob(
		c.Request.Context(), req.Dataset, req.From, req.To, req.Params,
	)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrBackfillActive):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "backfill_in_progress"})
		case errors.Is(err, service.ErrInvalidBackfill):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		case errors.Is(err, service.ErrDatasourceUnavailable):
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "datasource service unavailable", "code": "datasource_unavailable"})
		default:
			writeError(c, err)
		}
		return
	}
	c.JSON(http.StatusAccepted, publicBackfillJob(job))
}

// DatasourceAutoBackfill reports the automatic historical backfill planner.
func (h *Handler) DatasourceAutoBackfill(c *gin.Context) {
	c.JSON(http.StatusOK, h.svc.Scheduler().AutoBackfillStatus(c.Request.Context()))
}

// DatasourceAutoBackfillPause suspends automatic gap filling until resumed.
func (h *Handler) DatasourceAutoBackfillPause(c *gin.Context) {
	h.svc.Scheduler().SetAutoBackfillPaused(true)
	c.JSON(http.StatusOK, h.svc.Scheduler().AutoBackfillStatus(c.Request.Context()))
}

// DatasourceAutoBackfillResume re-enables automatic gap filling.
func (h *Handler) DatasourceAutoBackfillResume(c *gin.Context) {
	h.svc.Scheduler().SetAutoBackfillPaused(false)
	c.JSON(http.StatusOK, h.svc.Scheduler().AutoBackfillStatus(c.Request.Context()))
}

// DatasourceAutoBackfillRun plans and creates one job now, bypassing the
// window check but still respecting pause, quota and the active-job lock.
func (h *Handler) DatasourceAutoBackfillRun(c *gin.Context) {
	h.svc.Scheduler().RunAutoBackfillNow(c.Request.Context())
	c.JSON(http.StatusOK, h.svc.Scheduler().AutoBackfillStatus(c.Request.Context()))
}

// DatasourceBackfillJobs lists recent backfill jobs, newest first.
func (h *Handler) DatasourceBackfillJobs(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))
	list, err := h.svc.Scheduler().ListBackfillJobs(c.Request.Context(), limit)
	if err != nil {
		writeError(c, err)
		return
	}
	if list == nil {
		list = []model.BackfillJob{}
	}
	for i := range list {
		list[i] = *publicBackfillJob(&list[i])
	}
	c.JSON(http.StatusOK, list)
}

// DatasourceBackfillJob returns one backfill job by id.
func (h *Handler) DatasourceBackfillJob(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid job id", "code": "invalid_params"})
		return
	}
	job, err := h.svc.Scheduler().GetBackfillJob(c.Request.Context(), id)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, publicBackfillJob(job))
}

// DatasourceBackfillCancel requests cancellation of a pending/running job.
func (h *Handler) DatasourceBackfillCancel(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid job id", "code": "invalid_params"})
		return
	}
	job, err := h.svc.Scheduler().CancelBackfillJob(c.Request.Context(), id)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, publicBackfillJob(job))
}

// DatasourceBackfillRetry re-queues only the failed units of a finished job.
func (h *Handler) DatasourceBackfillRetry(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid job id", "code": "invalid_params"})
		return
	}
	job, err := h.svc.Scheduler().RetryBackfillJob(c.Request.Context(), id)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrBackfillActive):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "backfill_in_progress"})
		case errors.Is(err, service.ErrInvalidBackfill):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		case errors.Is(err, service.ErrDatasourceUnavailable):
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "datasource service unavailable", "code": "datasource_unavailable"})
		default:
			writeError(c, err)
		}
		return
	}
	c.JSON(http.StatusAccepted, publicBackfillJob(job))
}

// publicBackfillJob strips internal (underscore prefixed) planning metadata such
// as the full code universe so list responses stay small.
func publicBackfillJob(job *model.BackfillJob) *model.BackfillJob {
	if job == nil {
		return nil
	}
	out := *job
	if job.Params != nil {
		params := make(map[string]any, len(job.Params))
		for k, v := range job.Params {
			if strings.HasPrefix(k, "_") {
				continue
			}
			params[k] = v
		}
		out.Params = params
	}
	return &out
}

func writeDatasourceError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrDatasourceUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error": "data source service unavailable",
			"code":  "datasource_unavailable",
		})
	case errors.Is(err, service.ErrUnknownDataset), errors.Is(err, service.ErrInvalidDate),
		errors.Is(err, service.ErrNotSnapshot):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
	case errors.Is(err, service.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error(), "code": "not_found"})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error(), "code": "internal"})
	}
}
