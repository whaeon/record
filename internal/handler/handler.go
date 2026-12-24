package handler

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/whaeon/record/internal/auth"
	"github.com/whaeon/record/internal/calendar"
	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/service"
)

type Handler struct {
	svc          *service.Service
	users        *service.UserService
	versions     *service.VersionService
	platformAuth *service.PlatformAuthService
	contact      *service.ContactService
	membership   *service.MembershipService
	payment      *service.PaymentService
	execution    *service.ExecutionService
	authn        *auth.CookieAuth
}

func New(svc *service.Service, users ...*service.UserService) *Handler {
	h := &Handler{svc: svc}
	if len(users) > 0 {
		h.users = users[0]
	}
	return h
}

// SetVersionService wires the platform client-version service. It is optional
// so existing tests that only exercise user/strategy routes keep working.
func (h *Handler) SetVersionService(versions *service.VersionService) {
	h.versions = versions
}

// SetPlatformAuthService wires platform-specific mini-program login providers.
func (h *Handler) SetPlatformAuthService(platformAuth *service.PlatformAuthService) {
	h.platformAuth = platformAuth
}

func (h *Handler) SetContactService(contact *service.ContactService) {
	h.contact = contact
}

// SetMembershipService wires membership, points and check-in endpoints.
func (h *Handler) SetMembershipService(membership *service.MembershipService) {
	h.membership = membership
}

// SetPaymentService wires payment orders, redemption and admin payment tools.
func (h *Handler) SetPaymentService(payment *service.PaymentService) {
	h.payment = payment
}

// SetExecutionService wires the manual execution queue and WebSocket dispatch.
func (h *Handler) SetExecutionService(execution *service.ExecutionService) {
	h.execution = execution
}

func (h *Handler) RegisterPublic(r *gin.Engine, a *auth.CookieAuth) {
	h.authn = a
	api := r.Group("/api")
	api.POST("/login", a.HandleLogin)
	api.POST("/logout", a.HandleLogout)
	api.GET("/me", a.HandleMe)
	api.GET("/registration", h.RegistrationStatus)
	api.POST("/register", h.RegisterAccount)
	api.GET("/version/check", h.CheckVersion)
	api.GET("/miniprogram/auth/config", h.PlatformAuthConfig)
	api.POST("/miniprogram/auth/wechat/login", h.WechatLogin)
	api.GET("/legal/docs", h.ListLegalDocuments)
	api.GET("/legal/docs/:key", h.GetLegalDocument)
	api.POST("/contact/messages", h.CreateContactMessage)
	api.GET("/membership/plans", h.ListMembershipPlans)
	api.GET("/membership/products", h.ListPaymentProducts)
	api.GET("/membership/payment/config", h.GetPaymentConfig)
	api.POST("/payments/wechat/notify", h.WechatPayNotify)
	// Guest browse endpoints: public market data is readable before login.
	api.GET("/miniprogram/public/overview", h.GetMiniProgramPublicOverview)
	api.GET("/miniprogram/public/dates", h.GetMiniProgramAvailableDates)
	api.GET("/miniprogram/public/market", h.GetMarketOverview)
	api.GET("/miniprogram/public/stocks/search", h.SearchStocks)
	api.GET("/miniprogram/public/stocks/:code/bars", h.StockBars)
	api.GET("/miniprogram/public/stocks/:code", h.GetStock)
	api.GET("/indices", h.ListIndices)
	api.GET("/indices/:symbol/bars", h.IndexBars)
}

func (h *Handler) Register(r *gin.Engine, mws ...gin.HandlerFunc) {
	api := r.Group("/api")
	if len(mws) > 0 {
		api.Use(mws...)
	}
	api.GET("/strategies", h.ListStrategies)
	api.POST("/strategies", h.CreateStrategy)
	api.PUT("/strategies/reorder", h.ReorderStrategies)
	api.GET("/strategies/:id/revisions", h.ListRevisions)
	api.GET("/strategies/:id", h.GetStrategy)
	api.PUT("/strategies/:id/active", h.SetStrategyActive)
	api.PUT("/strategies/:id", h.UpdateStrategy)
	api.DELETE("/strategies/:id", h.DeleteStrategy)

	api.GET("/metrics/dates", h.ListMetricDates)
	api.GET("/metrics", h.ListMetrics)
	api.POST("/metrics", h.CreateMetric)
	api.PUT("/metrics/:id", h.UpdateMetric)

	api.GET("/notes", h.ListNotes)
	api.GET("/notes/:date", h.GetNote)
	api.PUT("/notes/:date", h.UpsertNote)

	api.GET("/export/metrics.csv", h.ExportMetricsCSV)
	api.GET("/export/notes.md", h.ExportNotesZip)

	api.GET("/calendar", h.ListCalendar)
	api.GET("/ir/schema", h.IRSchema)

	h.registerUsers(api)
	h.registerMembership(api)
	h.registerPayment(api)
	h.registerVersions(api)
	h.registerContact(api)
	h.registerMiniProgram(api)
	h.registerDatasource(api)
	h.registerStocks(api)
	h.registerMarket(api)
	h.registerSelection(api)
	h.registerScheduler(api)
	h.registerScreening(api)
	h.registerBacktest(api)
	h.registerExecution(api)
	h.registerParseAdmin(api)
}

type strategyRequest struct {
	Name          string                `json:"name"`
	CurrentDetail string                `json:"current_detail"`
	Params        *model.StrategyParams `json:"params"`
	IR            *model.StrategyIR     `json:"ir"`
	Note          string                `json:"note"`
}

// paramsOrDefault keeps existing clients working: omitted params inherit the
// current strategy params on update, or defaults on create.
func paramsOrDefault(p *model.StrategyParams, fallback model.StrategyParams) model.StrategyParams {
	if p == nil {
		return fallback
	}
	return *p
}

type strategyActiveRequest struct {
	IsActive *bool `json:"is_active"`
}

type strategyReorderRequest struct {
	IDs []int64 `json:"ids"`
}

type metricRequest struct {
	Date             string `json:"date"`
	StrategyID       int64  `json:"strategy_id"`
	TotalPicks       int    `json:"total_picks"`
	LimitUpCount     int    `json:"limit_up_count"`
	FailedLimitCount int    `json:"failed_limit_count"`
}

type upsertNoteRequest struct {
	Content string `json:"content"`
}

func (h *Handler) ListStrategies(c *gin.Context) {
	list, err := h.svc.ListStrategies(c.Request.Context())
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

func (h *Handler) CreateStrategy(c *gin.Context) {
	var req strategyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	st, err := h.svc.CreateStrategy(c.Request.Context(), req.Name, req.CurrentDetail, paramsOrDefault(req.Params, model.DefaultStrategyParams()), req.IR)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, st)
}

func (h *Handler) ReorderStrategies(c *gin.Context) {
	var req strategyReorderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.svc.ReorderStrategies(c.Request.Context(), req.IDs); err != nil {
		writeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) GetStrategy(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	st, err := h.svc.GetStrategy(c.Request.Context(), id)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, st)
}

func (h *Handler) UpdateStrategy(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req strategyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	current, gerr := h.svc.GetStrategy(c.Request.Context(), id)
	fallback := model.DefaultStrategyParams()
	if gerr == nil && current != nil {
		fallback = current.Params
	}
	st, err := h.svc.UpdateStrategy(c.Request.Context(), id, req.Name, req.CurrentDetail, paramsOrDefault(req.Params, fallback), req.IR, req.Note)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, st)
}

func (h *Handler) SetStrategyActive(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req strategyActiveRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.IsActive == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "is_active is required"})
		return
	}
	st, err := h.svc.SetStrategyActive(c.Request.Context(), id, *req.IsActive)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, st)
}

func (h *Handler) DeleteStrategy(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	confirm := c.Query("confirm") == "true"
	if err := h.svc.DeleteStrategy(c.Request.Context(), id, confirm); err != nil {
		writeError(c, err)
		return
	}
	c.Status(http.StatusOK)
}

func (h *Handler) ListRevisions(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	list, err := h.svc.ListRevisions(c.Request.Context(), id)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

func (h *Handler) CreateMetric(c *gin.Context) {
	var req metricRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	m, err := h.svc.CreateMetric(c.Request.Context(), &model.StrategyMetric{
		Date:             req.Date,
		StrategyID:       req.StrategyID,
		TotalPicks:       req.TotalPicks,
		LimitUpCount:     req.LimitUpCount,
		FailedLimitCount: req.FailedLimitCount,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, m)
}

func (h *Handler) UpdateMetric(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req metricRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	m, err := h.svc.UpdateMetric(c.Request.Context(), id, &model.StrategyMetric{
		Date:             req.Date,
		StrategyID:       req.StrategyID,
		TotalPicks:       req.TotalPicks,
		LimitUpCount:     req.LimitUpCount,
		FailedLimitCount: req.FailedLimitCount,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, m)
}

func (h *Handler) ListMetrics(c *gin.Context) {
	list, err := h.svc.ListMetrics(c.Request.Context(), c.Query("from"), c.Query("to"), c.Query("strategy_id"), c.Query("source"))
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

func (h *Handler) ListMetricDates(c *gin.Context) {
	dates, err := h.svc.ListMetricDates(c.Request.Context())
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, dates)
}

func (h *Handler) ListNotes(c *gin.Context) {
	list, err := h.svc.ListNotes(c.Request.Context())
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

func (h *Handler) GetNote(c *gin.Context) {
	n, err := h.svc.GetNote(c.Request.Context(), c.Param("date"))
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, n)
}

func (h *Handler) ListCalendar(c *gin.Context) {
	days, err := calendar.Range(c.Query("from"), c.Query("to"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, days)
}

func (h *Handler) ExportMetricsCSV(c *gin.Context) {
	data, err := h.svc.ExportMetricsCSV(c.Request.Context())
	if err != nil {
		writeError(c, err)
		return
	}
	c.Header("Content-Disposition", `attachment; filename="metrics.csv"`)
	c.Data(http.StatusOK, "text/csv; charset=utf-8", data)
}

func (h *Handler) ExportNotesZip(c *gin.Context) {
	data, err := h.svc.ExportNotesZip(c.Request.Context())
	if err != nil {
		writeError(c, err)
		return
	}
	c.Header("Content-Disposition", `attachment; filename="notes.zip"`)
	c.Data(http.StatusOK, "application/zip", data)
}

func (h *Handler) UpsertNote(c *gin.Context) {
	var req upsertNoteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	n, err := h.svc.UpsertNote(c.Request.Context(), c.Param("date"), req.Content)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, n)
}

func pathID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": service.ErrInvalidID.Error()})
		return 0, false
	}
	return id, true
}

func writeError(c *gin.Context, err error) {
	if writeMembershipPolicyError(c, err) {
		return
	}
	var conflict *service.MetricConflictError
	if errors.As(err, &conflict) {
		c.JSON(http.StatusConflict, conflict.Existing)
		return
	}
	switch {
	case errors.Is(err, service.ErrParserUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "parser service unavailable", "code": "parser_unavailable"})
	case errors.Is(err, service.ErrNameConflict), errors.Is(err, service.ErrDeleteConfirmRequired):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case errors.Is(err, service.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case errors.Is(err, service.ErrInvalidIR):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_ir"})
	case errors.Is(err, service.ErrInvalidExecution):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
	case errors.Is(err, service.ErrExecutionFinal):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "invalid_state"})
	case errors.Is(err, service.ErrInvalidDate),
		errors.Is(err, service.ErrInvalidMetric),
		errors.Is(err, service.ErrInvalidID),
		errors.Is(err, service.ErrNameRequired),
		errors.Is(err, service.ErrDetailRequired),
		errors.Is(err, service.ErrStrategyRequired),
		errors.Is(err, service.ErrReorderInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
	}
}
