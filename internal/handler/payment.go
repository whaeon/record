package handler

import (
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/whaeon/record/internal/auth"
	"github.com/whaeon/record/internal/service"
)

func (h *Handler) registerPayment(api *gin.RouterGroup) {
	api.POST("/membership/orders", h.CreatePaymentOrder)
	api.GET("/membership/orders", h.ListUserPaymentOrders)
	api.GET("/membership/orders/:id", h.GetUserPaymentOrder)
	api.POST("/membership/orders/:id/close", h.CloseUserPaymentOrder)
	api.POST("/membership/redeem", h.RedeemCode)

	admin := api.Group("/admin", auth.AdminOnly())
	admin.GET("/payment/config", h.AdminGetPaymentConfig)
	admin.PUT("/payment/config", h.AdminUpdatePaymentConfig)
	admin.GET("/payment/products", h.AdminListPaymentProducts)
	admin.PUT("/payment/products/:code", h.AdminUpdatePaymentProduct)
	admin.GET("/payment/orders", h.AdminListPaymentOrders)
	admin.GET("/payment/orders/:id", h.AdminGetPaymentOrder)
	admin.POST("/payment/orders/:id/sync", h.AdminSyncPaymentOrder)
	admin.POST("/payment/orders/:id/close", h.AdminClosePaymentOrder)
	admin.POST("/payment/orders/:id/refund", h.AdminRefundPaymentOrder)
	admin.GET("/redemption-codes", h.AdminListRedemptionCodes)
	admin.POST("/redemption-codes/batch", h.AdminGenerateRedemptionCodes)
	admin.POST("/redemption-codes/:id/disable", h.AdminDisableRedemptionCode)
}

func (h *Handler) paymentReady(c *gin.Context) bool {
	if h.payment == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "payment service unavailable", "code": "payment_unavailable"})
		return false
	}
	return true
}

func (h *Handler) requireUserID(c *gin.Context) (int64, bool) {
	id, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized"})
		return 0, false
	}
	return id, true
}

func (h *Handler) ListPaymentProducts(c *gin.Context) {
	if !h.paymentReady(c) {
		return
	}
	list, err := h.payment.ListProducts(c.Request.Context(), false)
	if err != nil {
		writePaymentError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

func (h *Handler) GetPaymentConfig(c *gin.Context) {
	if !h.paymentReady(c) {
		return
	}
	cfg, err := h.payment.GetConfig(c.Request.Context())
	if err != nil {
		writePaymentError(c, err)
		return
	}
	c.JSON(http.StatusOK, cfg)
}

type createPaymentOrderRequest struct {
	ProductCode      string `json:"product_code"`
	CustomAmountYuan *int   `json:"custom_amount_yuan"`
	Platform         string `json:"platform"`
}

func (h *Handler) CreatePaymentOrder(c *gin.Context) {
	if !h.paymentReady(c) {
		return
	}
	userID, ok := h.requireUserID(c)
	if !ok {
		return
	}
	var req createPaymentOrderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	var result *service.PaymentOrderResult
	var err error
	if req.CustomAmountYuan != nil {
		if req.ProductCode != "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "product_code and custom_amount_yuan are mutually exclusive", "code": "invalid_params"})
			return
		}
		result, err = h.payment.CreateCustomPointsOrder(c.Request.Context(), userID, *req.CustomAmountYuan, req.Platform)
	} else {
		result, err = h.payment.CreateOrder(c.Request.Context(), userID, req.ProductCode, req.Platform)
	}
	if err != nil {
		writePaymentError(c, err)
		return
	}
	c.JSON(http.StatusCreated, result)
}

func (h *Handler) ListUserPaymentOrders(c *gin.Context) {
	if !h.paymentReady(c) {
		return
	}
	userID, ok := h.requireUserID(c)
	if !ok {
		return
	}
	limit := 50
	if raw := c.Query("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 || parsed > 200 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "limit must be 1..200", "code": "invalid_params"})
			return
		}
		limit = parsed
	}
	list, err := h.payment.ListUserOrders(c.Request.Context(), userID, limit)
	if err != nil {
		writePaymentError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

func (h *Handler) GetUserPaymentOrder(c *gin.Context) {
	if !h.paymentReady(c) {
		return
	}
	userID, ok := h.requireUserID(c)
	if !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	order, err := h.payment.GetUserOrder(c.Request.Context(), userID, id)
	if err != nil {
		writePaymentError(c, err)
		return
	}
	c.JSON(http.StatusOK, order)
}

func (h *Handler) CloseUserPaymentOrder(c *gin.Context) {
	if !h.paymentReady(c) {
		return
	}
	userID, ok := h.requireUserID(c)
	if !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	order, err := h.payment.CloseUserOrder(c.Request.Context(), userID, id)
	if err != nil {
		writePaymentError(c, err)
		return
	}
	c.JSON(http.StatusOK, order)
}

type redeemCodeRequest struct {
	Code string `json:"code"`
}

func (h *Handler) RedeemCode(c *gin.Context) {
	if !h.paymentReady(c) {
		return
	}
	userID, ok := h.requireUserID(c)
	if !ok {
		return
	}
	var req redeemCodeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	res, err := h.payment.RedeemCode(c.Request.Context(), userID, req.Code)
	if err != nil {
		writePaymentError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *Handler) WechatPayNotify(c *gin.Context) {
	if !h.paymentReady(c) {
		return
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, 1<<20))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "FAIL", "message": "invalid body"})
		return
	}
	if err := h.payment.HandleNotify(c.Request.Context(), c.Request.Header, body); err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, service.ErrWeChatPaySignature) || errors.Is(err, service.ErrPaymentMismatch) ||
			errors.Is(err, service.ErrPaymentInvalid) {
			status = http.StatusBadRequest
		}
		c.JSON(status, gin.H{"code": "FAIL", "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": "SUCCESS", "message": "成功"})
}

func (h *Handler) AdminGetPaymentConfig(c *gin.Context) {
	if !h.paymentReady(c) {
		return
	}
	cfg, err := h.payment.GetConfig(c.Request.Context())
	if err != nil {
		writePaymentError(c, err)
		return
	}
	c.JSON(http.StatusOK, cfg)
}

type updatePaymentConfigRequest struct {
	Enabled       *bool `json:"enabled"`
	IOSEnabled    *bool `json:"ios_enabled"`
	PointsPerYuan *int  `json:"points_per_yuan"`
}

func (h *Handler) AdminUpdatePaymentConfig(c *gin.Context) {
	if !h.paymentReady(c) {
		return
	}
	var req updatePaymentConfigRequest
	if err := c.ShouldBindJSON(&req); err != nil || (req.Enabled == nil && req.IOSEnabled == nil && req.PointsPerYuan == nil) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "enabled, ios_enabled or points_per_yuan is required", "code": "invalid_params"})
		return
	}
	cfg, err := h.payment.UpdateConfig(c.Request.Context(), req.Enabled, req.IOSEnabled, req.PointsPerYuan)
	if err != nil {
		writePaymentError(c, err)
		return
	}
	c.JSON(http.StatusOK, cfg)
}

func (h *Handler) AdminListPaymentProducts(c *gin.Context) {
	if !h.paymentReady(c) {
		return
	}
	list, err := h.payment.ListProducts(c.Request.Context(), true)
	if err != nil {
		writePaymentError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

type updatePaymentProductRequest struct {
	Name         *string `json:"name"`
	PriceCents   *int    `json:"price_cents"`
	DurationDays *int    `json:"duration_days"`
	Points       *int    `json:"points"`
	Active       *bool   `json:"active"`
	SortOrder    *int    `json:"sort_order"`
}

func (h *Handler) AdminUpdatePaymentProduct(c *gin.Context) {
	if !h.paymentReady(c) {
		return
	}
	code := c.Param("code")
	var req updatePaymentProductRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	product, err := h.payment.UpdateProduct(c.Request.Context(), code, service.PaymentProductPatch{
		Name: req.Name, PriceCents: req.PriceCents, DurationDays: req.DurationDays,
		Points: req.Points, Active: req.Active, SortOrder: req.SortOrder,
	})
	if err != nil {
		writePaymentError(c, err)
		return
	}
	c.JSON(http.StatusOK, product)
}

func (h *Handler) AdminListPaymentOrders(c *gin.Context) {
	if !h.paymentReady(c) {
		return
	}
	limit := 100
	if raw := c.Query("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 || parsed > 500 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "limit must be 1..500", "code": "invalid_params"})
			return
		}
		limit = parsed
	}
	list, err := h.payment.ListAdminOrders(c.Request.Context(), service.PaymentOrderFilter{
		Status: c.Query("status"), Query: c.Query("q"), Limit: limit,
	})
	if err != nil {
		writePaymentError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

func (h *Handler) AdminGetPaymentOrder(c *gin.Context) {
	if !h.paymentReady(c) {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	order, err := h.payment.GetAdminOrder(c.Request.Context(), id)
	if err != nil {
		writePaymentError(c, err)
		return
	}
	c.JSON(http.StatusOK, order)
}

func (h *Handler) AdminSyncPaymentOrder(c *gin.Context) {
	if !h.paymentReady(c) {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	order, err := h.payment.SyncOrder(c.Request.Context(), id)
	if err != nil {
		writePaymentError(c, err)
		return
	}
	c.JSON(http.StatusOK, order)
}

func (h *Handler) AdminClosePaymentOrder(c *gin.Context) {
	if !h.paymentReady(c) {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	actorID, _ := auth.UserIDFromContext(c.Request.Context())
	order, err := h.payment.CloseAdminOrder(c.Request.Context(), id, actorID)
	if err != nil {
		writePaymentError(c, err)
		return
	}
	c.JSON(http.StatusOK, order)
}

type refundPaymentOrderRequest struct {
	Reason string `json:"reason"`
}

func (h *Handler) AdminRefundPaymentOrder(c *gin.Context) {
	if !h.paymentReady(c) {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	actorID, _ := auth.UserIDFromContext(c.Request.Context())
	var req refundPaymentOrderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	order, err := h.payment.RefundOrder(c.Request.Context(), actorID, id, req.Reason)
	if err != nil {
		writePaymentError(c, err)
		return
	}
	c.JSON(http.StatusOK, order)
}

func (h *Handler) AdminListRedemptionCodes(c *gin.Context) {
	if !h.paymentReady(c) {
		return
	}
	limit := 100
	if raw := c.Query("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 || parsed > 500 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "limit must be 1..500", "code": "invalid_params"})
			return
		}
		limit = parsed
	}
	list, err := h.payment.ListRedemptionCodes(c.Request.Context(), service.RedemptionCodeFilter{
		Status: c.Query("status"), Kind: c.Query("kind"), BatchNo: c.Query("batch_no"),
		Query: c.Query("q"), Limit: limit,
	})
	if err != nil {
		writePaymentError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

type generateRedemptionCodesRequest struct {
	Kind         string `json:"kind"`
	PlanCode     string `json:"plan_code"`
	DurationDays int    `json:"duration_days"`
	Points       int    `json:"points"`
	Count        int    `json:"count"`
	BatchNo      string `json:"batch_no"`
	Note         string `json:"note"`
	ExpiresAt    string `json:"expires_at"`
}

func (h *Handler) AdminGenerateRedemptionCodes(c *gin.Context) {
	if !h.paymentReady(c) {
		return
	}
	actorID, _ := auth.UserIDFromContext(c.Request.Context())
	var req generateRedemptionCodesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	codes, err := h.payment.GenerateRedemptionCodes(c.Request.Context(), actorID, service.RedemptionBatchRequest{
		Kind: req.Kind, PlanCode: req.PlanCode, DurationDays: req.DurationDays, Points: req.Points,
		Count: req.Count, BatchNo: req.BatchNo, Note: req.Note, ExpiresAt: req.ExpiresAt,
	})
	if err != nil {
		writePaymentError(c, err)
		return
	}
	c.JSON(http.StatusCreated, codes)
}

func (h *Handler) AdminDisableRedemptionCode(c *gin.Context) {
	if !h.paymentReady(c) {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	code, err := h.payment.DisableRedemptionCode(c.Request.Context(), id)
	if err != nil {
		writePaymentError(c, err)
		return
	}
	c.JSON(http.StatusOK, code)
}

func writePaymentError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrPaymentInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
	case errors.Is(err, service.ErrPaymentDisabled):
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error(), "code": "payment_disabled"})
	case errors.Is(err, service.ErrPaymentPlatformDisabled):
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error(), "code": "payment_platform_disabled"})
	case errors.Is(err, service.ErrPaymentNotConfigured):
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error(), "code": "payment_not_configured"})
	case errors.Is(err, service.ErrPaymentProductNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error(), "code": "not_found"})
	case errors.Is(err, service.ErrWechatIdentityRequired):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "wechat_identity_required"})
	case errors.Is(err, service.ErrPaymentNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error(), "code": "not_found"})
	case errors.Is(err, service.ErrPaymentOrderState):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "invalid_state"})
	case errors.Is(err, service.ErrPaymentMismatch):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "payment_mismatch"})
	case errors.Is(err, service.ErrPaymentProviderFailed):
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error(), "code": "payment_provider_failed"})
	case errors.Is(err, service.ErrRedemptionInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "redemption_invalid"})
	case errors.Is(err, service.ErrRedemptionExpired):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "redemption_expired"})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error(), "code": "internal"})
	}
}
