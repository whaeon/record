package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"

	"github.com/whaeon/record/internal/auth"
	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/service"
)

const (
	executionPingInterval = 25 * time.Second
	executionReadTimeout  = 75 * time.Second
)

var executionUpgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	CheckOrigin: func(r *http.Request) bool {
		// Local agents send no Origin. Browsers (same-origin web UI) must match
		// the request host; cross-site WebSocket connections are rejected because
		// the session cookie is sent automatically by browsers.
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if origin == "" {
			return true
		}
		u, err := url.Parse(origin)
		if err != nil {
			return false
		}
		return strings.EqualFold(u.Host, r.Host)
	},
}

func (h *Handler) executionReady(c *gin.Context) (*service.ExecutionService, bool) {
	if h.execution == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "execution service unavailable", "code": "internal"})
		return nil, false
	}
	return h.execution, true
}

func (h *Handler) registerExecution(api *gin.RouterGroup) {
	api.GET("/execution/intents", h.ListExecutionIntents)
	api.POST("/execution/intents", h.CreateExecutionIntent)
	api.POST("/execution/intents/:id/cancel", h.CancelExecutionIntent)
	api.POST("/execution/intents/:id/fill", h.FillExecutionIntent)
	api.GET("/execution/configs", h.ListExecutionConfigs)
	api.POST("/execution/configs", h.UpsertExecutionConfig)
	api.GET("/execution/account", h.GetLiveAccount)
	api.POST("/execution/account/reset", h.ResetLiveAccount)
	api.POST("/execution/account/settings", h.UpdateLiveAccountSettings)
	api.GET("/execution/cash-flows", h.ListLiveCashFlows)
	api.POST("/execution/cash-flows", h.AddLiveCashFlow)
	api.GET("/execution/trades", h.ListLiveTrades)
	api.POST("/execution/trades/:id/correct", h.CorrectLiveTrade)
	api.GET("/execution/live/status", h.LiveEngineStatus)
	api.POST("/execution/live/scan", h.ScanLiveNow)
	api.GET("/execution/live/logs", h.ListLiveScanLogs)
	api.GET("/execution/ws", h.ExecutionWS)
}

type createExecutionIntentRequest struct {
	Code         string   `json:"code"`
	Name         string   `json:"name"`
	Side         string   `json:"side"`
	Shares       int64    `json:"shares"`
	PriceMode    string   `json:"price_mode"`
	LimitPrice   *float64 `json:"limit_price"`
	StrategyID   int64    `json:"strategy_id"`
	StrategyName string   `json:"strategy_name"`
	Reason       string   `json:"reason"`
	Note         string   `json:"note"`
	TTLSeconds   int      `json:"ttl_seconds"`
	ExpiresAt    string   `json:"expires_at"`
}

func (h *Handler) CreateExecutionIntent(c *gin.Context) {
	svc, ok := h.executionReady(c)
	if !ok {
		return
	}
	userID, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized"})
		return
	}
	var req createExecutionIntentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	createdBy := "manual"
	if u, ok := auth.UserFromContext(c.Request.Context()); ok && u != nil {
		createdBy = u.Username
	}
	expiresAt := strings.TrimSpace(req.ExpiresAt)
	if expiresAt == "" && req.TTLSeconds > 0 {
		expiresAt = time.Now().UTC().Add(time.Duration(req.TTLSeconds) * time.Second).Format(time.RFC3339)
	}
	in := service.ExecutionInput{
		Code:         req.Code,
		Name:         req.Name,
		Side:         req.Side,
		Shares:       req.Shares,
		PriceMode:    req.PriceMode,
		LimitPrice:   req.LimitPrice,
		StrategyID:   req.StrategyID,
		StrategyName: req.StrategyName,
		Reason:       req.Reason,
		Note:         req.Note,
		ExpiresAt:    expiresAt,
		CreatedBy:    createdBy,
	}
	intent, err := svc.Create(c.Request.Context(), userID, in)
	if err != nil {
		if errors.Is(err, service.ErrInvalidExecution) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
			return
		}
		writeError(c, err)
		return
	}
	c.JSON(http.StatusCreated, intent)
}

type executionIntentListResponse struct {
	Items       []model.ExecutionIntent `json:"items"`
	AgentOnline int                     `json:"agent_online"`
}

func (h *Handler) ListExecutionIntents(c *gin.Context) {
	svc, ok := h.executionReady(c)
	if !ok {
		return
	}
	userID, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized"})
		return
	}
	limit := 100
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 || parsed > 500 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "limit must be 1..500", "code": "invalid_params"})
			return
		}
		limit = parsed
	}
	activeOnly := c.Query("active") == "1" || c.Query("active") == "true"
	list, err := svc.List(c.Request.Context(), limit, activeOnly)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, executionIntentListResponse{
		Items:       list,
		AgentOnline: svc.Hub().Online(userID),
	})
}

func (h *Handler) CancelExecutionIntent(c *gin.Context) {
	svc, ok := h.executionReady(c)
	if !ok {
		return
	}
	userID, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized"})
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	intent, err := svc.Cancel(c.Request.Context(), userID, id)
	if err != nil {
		if errors.Is(err, service.ErrExecutionFinal) {
			c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "invalid_state"})
			return
		}
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, intent)
}

type fillExecutionIntentRequest struct {
	Price  float64  `json:"price"`
	Shares int64    `json:"shares"`
	Fee    *float64 `json:"fee"`
}

func (h *Handler) FillExecutionIntent(c *gin.Context) {
	svc, ok := h.executionReady(c)
	if !ok {
		return
	}
	userID, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized"})
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req fillExecutionIntentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	intent, err := svc.AckFillWithFee(c.Request.Context(), userID, id, "filled", "人工确认成交", &req.Price, req.Shares, req.Fee)
	if err != nil {
		writeExecutionError(c, err)
		return
	}
	c.JSON(http.StatusOK, intent)
}

func writeExecutionError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrFillRejected):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "fill_rejected"})
	case errors.Is(err, service.ErrInvalidExecution):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
	case errors.Is(err, service.ErrExecutionFinal):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "invalid_state"})
	default:
		writeError(c, err)
	}
}

type executionConfigRequest struct {
	StrategyID    int64           `json:"strategy_id"`
	Enabled       bool            `json:"enabled"`
	PriceMode     string          `json:"price_mode"`
	BacktestRunID int64           `json:"backtest_run_id"`
	Config        json.RawMessage `json:"config"`
	LiveParams    json.RawMessage `json:"live_params"`
}

func (h *Handler) ListExecutionConfigs(c *gin.Context) {
	svc, ok := h.executionReady(c)
	if !ok {
		return
	}
	list, err := svc.ListConfigs(c.Request.Context())
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": list})
}

func (h *Handler) UpsertExecutionConfig(c *gin.Context) {
	svc, ok := h.executionReady(c)
	if !ok {
		return
	}
	var req executionConfigRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	cfgJSON := ""
	if len(req.Config) > 0 && string(req.Config) != "null" {
		cfgJSON = string(req.Config)
	}
	liveParamsJSON := ""
	if len(req.LiveParams) > 0 && string(req.LiveParams) != "null" {
		liveParamsJSON = string(req.LiveParams)
	}
	cfg, err := svc.UpsertConfig(c.Request.Context(), service.ExecutionConfigInput{
		StrategyID: req.StrategyID, Enabled: req.Enabled, PriceMode: req.PriceMode,
		BacktestRunID: req.BacktestRunID, ConfigJSON: cfgJSON, LiveParamsJSON: liveParamsJSON,
	})
	if err != nil {
		writeExecutionError(c, err)
		return
	}
	c.JSON(http.StatusOK, cfg)
}

func (h *Handler) GetLiveAccount(c *gin.Context) {
	svc, ok := h.executionReady(c)
	if !ok {
		return
	}
	acc, err := svc.GetLiveAccount(c.Request.Context())
	if err != nil {
		writeExecutionError(c, err)
		return
	}
	c.JSON(http.StatusOK, acc)
}

func (h *Handler) ResetLiveAccount(c *gin.Context) {
	svc, ok := h.executionReady(c)
	if !ok {
		return
	}
	var req struct {
		InitialCapital float64 `json:"initial_capital"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	acc, err := svc.ResetLiveAccount(c.Request.Context(), req.InitialCapital)
	if err != nil {
		writeExecutionError(c, err)
		return
	}
	c.JSON(http.StatusOK, acc)
}

func (h *Handler) UpdateLiveAccountSettings(c *gin.Context) {
	svc, ok := h.executionReady(c)
	if !ok {
		return
	}
	var req struct {
		RiskConfig *model.LiveRiskConfig `json:"risk_config"`
		FeeConfig  json.RawMessage       `json:"fee_config"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	setFee := len(req.FeeConfig) > 0
	var fee *model.BacktestFees
	if setFee && string(req.FeeConfig) != "null" {
		var f model.BacktestFees
		if err := json.Unmarshal(req.FeeConfig, &f); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
			return
		}
		fee = &f
	}
	acc, err := svc.UpdateLiveAccountSettings(c.Request.Context(), req.RiskConfig, setFee, fee)
	if err != nil {
		writeExecutionError(c, err)
		return
	}
	c.JSON(http.StatusOK, acc)
}

func (h *Handler) ListLiveCashFlows(c *gin.Context) {
	svc, ok := h.executionReady(c)
	if !ok {
		return
	}
	limit := 100
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 || parsed > 500 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "limit must be 1..500", "code": "invalid_params"})
			return
		}
		limit = parsed
	}
	list, err := svc.ListCashFlows(c.Request.Context(), limit)
	if err != nil {
		writeExecutionError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": list})
}

func (h *Handler) AddLiveCashFlow(c *gin.Context) {
	svc, ok := h.executionReady(c)
	if !ok {
		return
	}
	var req struct {
		Amount float64 `json:"amount"`
		Note   string  `json:"note"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	flow, err := svc.AddCashFlow(c.Request.Context(), req.Amount, req.Note)
	if err != nil {
		writeExecutionError(c, err)
		return
	}
	c.JSON(http.StatusCreated, flow)
}

func (h *Handler) ListLiveTrades(c *gin.Context) {
	svc, ok := h.executionReady(c)
	if !ok {
		return
	}
	limit := 100
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 || parsed > 500 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "limit must be 1..500", "code": "invalid_params"})
			return
		}
		limit = parsed
	}
	list, err := svc.ListTrades(c.Request.Context(), limit, c.Query("date"))
	if err != nil {
		writeExecutionError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": list})
}

func (h *Handler) CorrectLiveTrade(c *gin.Context) {
	svc, ok := h.executionReady(c)
	if !ok {
		return
	}
	userID, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized"})
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req struct {
		Price  float64  `json:"price"`
		Shares int64    `json:"shares"`
		Fee    *float64 `json:"fee"`
		Reason string   `json:"reason"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	trade, intent, err := svc.CorrectTrade(c.Request.Context(), userID, id, req.Price, req.Shares, req.Fee, req.Reason)
	if err != nil {
		writeExecutionError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"trade": trade, "intent": intent})
}

func (h *Handler) ListLiveScanLogs(c *gin.Context) {
	svc, ok := h.executionReady(c)
	if !ok {
		return
	}
	limit := 100
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 || parsed > 500 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "limit must be 1..500", "code": "invalid_params"})
			return
		}
		limit = parsed
	}
	var configID int64
	if raw := strings.TrimSpace(c.Query("config_id")); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed < 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "config_id must be non-negative", "code": "invalid_params"})
			return
		}
		configID = parsed
	}
	list, err := svc.ListScanLogs(c.Request.Context(), limit, c.Query("date"), configID)
	if err != nil {
		writeExecutionError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": list})
}

func (h *Handler) LiveEngineStatus(c *gin.Context) {
	svc, ok := h.executionReady(c)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, svc.LiveStatus())
}

func (h *Handler) ScanLiveNow(c *gin.Context) {
	svc, ok := h.executionReady(c)
	if !ok {
		return
	}
	userID, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized"})
		return
	}
	created, err := svc.ScanLiveNow(c.Request.Context(), userID)
	if err != nil {
		writeExecutionError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"created": created, "status": svc.LiveStatus()})
}

type executionAckMessage struct {
	Type         string   `json:"type"`
	IntentID     int64    `json:"intent_id"`
	Status       string   `json:"status"`
	Message      string   `json:"message"`
	FilledPrice  *float64 `json:"filled_price"`
	FilledShares int64    `json:"filled_shares"`
	FilledFee    *float64 `json:"filled_fee"`
	Client       string   `json:"client"`
	Version      string   `json:"version"`
}

func (h *Handler) ExecutionWS(c *gin.Context) {
	svc, ok := h.executionReady(c)
	if !ok {
		return
	}
	userID, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized"})
		return
	}
	conn, err := executionUpgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	ctx := c.Request.Context()
	client := svc.Hub().Subscribe(userID)
	defer svc.Hub().Unsubscribe(userID, client)

	// Subscribe first, then take the durable snapshot, then write the snapshot
	// before starting the pump: events published during the query stay queued
	// and are delivered after the snapshot, so nothing can be lost or reordered.
	active, err := svc.Active(ctx)
	if err != nil {
		_ = conn.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseInternalServerErr, "snapshot failed"),
			time.Now().Add(5*time.Second))
		return
	}
	_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if err := conn.WriteJSON(service.ExecutionEvent{Type: "snapshot", Intents: active}); err != nil {
		return
	}
	_ = conn.SetWriteDeadline(time.Time{})

	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		defer conn.Close()
		ticker := time.NewTicker(executionPingInterval)
		defer ticker.Stop()
		for {
			select {
			case payload := <-client.Messages():
				_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
				if err := conn.WriteMessage(websocket.TextMessage, payload); err != nil {
					return
				}
			case <-ticker.C:
				_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
				if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
					return
				}
			case <-client.Done():
				return
			}
		}
	}()
	defer func() {
		client.Close()
		<-writerDone
	}()

	conn.SetReadLimit(64 * 1024)
	_ = conn.SetReadDeadline(time.Now().Add(executionReadTimeout))
	conn.SetPongHandler(func(string) error {
		_ = conn.SetReadDeadline(time.Now().Add(executionReadTimeout))
		return nil
	})

	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(executionReadTimeout))
		var msg executionAckMessage
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		switch msg.Type {
		case "ack":
			if msg.IntentID <= 0 {
				continue
			}
			if _, err := svc.AckFillWithFee(ctx, userID, msg.IntentID, msg.Status, msg.Message, msg.FilledPrice, msg.FilledShares, msg.FilledFee); err != nil {
				if errors.Is(err, service.ErrNotFound) || errors.Is(err, service.ErrExecutionFinal) || errors.Is(err, service.ErrInvalidExecution) || errors.Is(err, service.ErrFillRejected) {
					// The agent still receives the authoritative intent update via
					// the regular publish path (or can resync on reconnect).
					continue
				}
			}
		case "ping":
			client.Send(service.ExecutionEvent{Type: "pong", AgentOnline: svc.Hub().Online(userID)})
		}
	}
}
