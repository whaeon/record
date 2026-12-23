package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/whaeon/record/internal/auth"
	appdb "github.com/whaeon/record/internal/db"
	"github.com/whaeon/record/internal/service"
)

type handlerStubPayer struct {
	appID          string
	mchID          string
	prepayID       string
	createErr      error
	payParams      *service.WeChatPayParams
	queryTr        *service.WeChatPayTransaction
	queryErr       error
	closeErr       error
	refundRes      *service.WeChatPayRefund
	refundErr      error
	queryRefundRes *service.WeChatPayRefund
	notify         *service.WeChatPayNotification
	notifyErr      error
}

func (s *handlerStubPayer) AppID() string { return s.appID }
func (s *handlerStubPayer) MchID() string { return s.mchID }
func (s *handlerStubPayer) CreateJSAPIOrder(context.Context, service.WeChatPayOrderRequest) (string, error) {
	if s.createErr != nil {
		return "", s.createErr
	}
	if s.prepayID == "" {
		return "prepay-http", nil
	}
	return s.prepayID, nil
}
func (s *handlerStubPayer) BuildPayParams(prepayID string) (*service.WeChatPayParams, error) {
	if s.payParams != nil {
		return s.payParams, nil
	}
	return &service.WeChatPayParams{TimeStamp: "1", NonceStr: "n", Package: "prepay_id=" + prepayID, SignType: "RSA", PaySign: "sig"}, nil
}
func (s *handlerStubPayer) QueryOrder(context.Context, string) (*service.WeChatPayTransaction, error) {
	if s.queryErr != nil {
		return nil, s.queryErr
	}
	if s.queryTr != nil {
		tr := *s.queryTr
		return &tr, nil
	}
	return &service.WeChatPayTransaction{TradeState: "NOTPAY"}, nil
}
func (s *handlerStubPayer) CloseOrder(context.Context, string) error { return s.closeErr }
func (s *handlerStubPayer) Refund(context.Context, service.WeChatPayRefundRequest) (*service.WeChatPayRefund, error) {
	if s.refundErr != nil {
		return nil, s.refundErr
	}
	if s.refundRes != nil {
		res := *s.refundRes
		return &res, nil
	}
	return &service.WeChatPayRefund{RefundID: "refund-http", Status: "SUCCESS"}, nil
}
func (s *handlerStubPayer) QueryRefund(context.Context, string) (*service.WeChatPayRefund, error) {
	if s.queryRefundRes != nil {
		res := *s.queryRefundRes
		return &res, nil
	}
	return &service.WeChatPayRefund{RefundID: "refund-http", Status: "SUCCESS"}, nil
}
func (s *handlerStubPayer) ParseNotify(http.Header, []byte) (*service.WeChatPayNotification, error) {
	if s.notifyErr != nil {
		return nil, s.notifyErr
	}
	if s.notify == nil {
		return &service.WeChatPayNotification{EventType: "TRANSACTION.SUCCESS"}, nil
	}
	n := *s.notify
	return &n, nil
}

func newPaymentTestRouter(t *testing.T, database *sql.DB, users *service.UserService, member *service.MembershipService, payer service.WeChatPayer) (*gin.Engine, *service.PaymentService) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	authn := auth.NewCookie(database, []byte("payment-http-test-secret"))
	// Service is not needed for payment endpoints; nil-safe Handler fields are enough.
	h := New(nil, users)
	h.SetMembershipService(member)
	payment := service.NewPaymentService(database, member, payer)
	h.SetPaymentService(payment)
	r := gin.New()
	h.RegisterPublic(r, authn)
	h.Register(r, auth.Middleware(authn), appdb.WithUserSchema(database))
	return r, payment
}

func createPaymentHTTPUser(t *testing.T, database *sql.DB, users *service.UserService, prefix, role, openid string) *auth.User {
	t.Helper()
	u, err := users.CreateUser(context.Background(), service.CreateUserInput{
		Username: fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano()),
		Password: "payment-pass-123",
		Name:     prefix,
		Role:     role,
	})
	if err != nil {
		t.Fatalf("create %s: %v", prefix, err)
	}
	t.Cleanup(func() { cleanupTestUser(database, u.ID) })
	if openid != "" {
		if _, err := database.ExecContext(context.Background(),
			`INSERT INTO public.user_identities (user_id, provider, openid, unionid, created_at)
			 VALUES ($1, 'wechat', $2, '', $3)`,
			u.ID, openid, time.Now().UTC().Format(time.RFC3339)); err != nil {
			t.Fatalf("insert identity: %v", err)
		}
	}
	return u
}

func TestPaymentHTTPFlowOrdersNotifyRefundAndRedemption(t *testing.T) {
	database := openUserTestDB(t)
	ctx := context.Background()
	lockConn, err := database.Conn(ctx)
	if err != nil {
		t.Fatalf("payment test lock conn: %v", err)
	}
	if _, err := lockConn.ExecContext(ctx, `SELECT pg_advisory_lock(918273645)`); err != nil {
		t.Fatalf("payment test advisory lock: %v", err)
	}
	t.Cleanup(func() {
		_, _ = lockConn.ExecContext(context.Background(), `SELECT pg_advisory_unlock(918273645)`)
		_ = lockConn.Close()
	})
	_, _ = database.ExecContext(ctx, `DELETE FROM public.app_settings WHERE key IN ('payment_enabled','payment_ios_enabled','points_per_yuan')`)
	_, _ = database.ExecContext(ctx, `UPDATE public.payment_products SET price_cents=1000, active=TRUE WHERE code='points_100'`)
	_, _ = database.ExecContext(ctx, `UPDATE public.payment_products SET price_cents=1900 WHERE code='pro_month'`)
	t.Cleanup(func() {
		_, _ = database.ExecContext(context.Background(), `DELETE FROM public.app_settings WHERE key IN ('payment_enabled','payment_ios_enabled','points_per_yuan')`)
		_, _ = database.ExecContext(context.Background(), `UPDATE public.payment_products SET price_cents=1000, active=TRUE WHERE code='points_100'`)
	})
	users := service.NewUserService(database)
	member := service.NewMembershipService(database)
	payer := &handlerStubPayer{appID: "wx-http", mchID: "mch-http", prepayID: "prepay-http"}
	router, _ := newPaymentTestRouter(t, database, users, member, payer)
	admin := createPaymentHTTPUser(t, database, users, "pay_http_admin", auth.RoleAdmin, "")
	t.Cleanup(func() {
		_, _ = database.ExecContext(context.Background(), `DELETE FROM public.redemption_codes WHERE created_by = $1`, admin.ID)
	})
	user := createPaymentHTTPUser(t, database, users, "pay_http_user", auth.RoleUser, "openid-http-user")
	adminToken := userTestLogin(t, router, admin.Username, "payment-pass-123")
	userToken := userTestLogin(t, router, user.Username, "payment-pass-123")

	// Public config/products.
	w := userTestAdminRequest(t, router, http.MethodGet, "/api/membership/payment/config", "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"enabled":false`) || !strings.Contains(w.Body.String(), `"configured":true`) {
		t.Fatalf("public config status=%d body=%s", w.Code, w.Body.String())
	}
	w = userTestAdminRequest(t, router, http.MethodGet, "/api/membership/products", "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"code":"pro_month"`) {
		t.Fatalf("public products status=%d body=%s", w.Code, w.Body.String())
	}

	// Payment disabled rejects ordering; normal user cannot toggle config/admin routes.
	w = userTestAdminRequest(t, router, http.MethodPost, "/api/membership/orders", userToken, map[string]any{
		"product_code": "points_100", "platform": "android",
	})
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"code":"payment_disabled"`) {
		t.Fatalf("disabled order status=%d body=%s", w.Code, w.Body.String())
	}
	w = userTestAdminRequest(t, router, http.MethodPut, "/api/admin/payment/config", userToken, map[string]any{"enabled": true})
	if w.Code != http.StatusForbidden {
		t.Fatalf("normal user config update status=%d body=%s", w.Code, w.Body.String())
	}
	w = userTestAdminRequest(t, router, http.MethodPut, "/api/admin/payment/config", adminToken, map[string]any{"enabled": true})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"enabled":true`) {
		t.Fatalf("admin enable payment status=%d body=%s", w.Code, w.Body.String())
	}
	// iOS remains disabled by default.
	w = userTestAdminRequest(t, router, http.MethodPost, "/api/membership/orders", userToken, map[string]any{
		"product_code": "points_100", "platform": "ios",
	})
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"code":"payment_platform_disabled"`) {
		t.Fatalf("ios order status=%d body=%s", w.Code, w.Body.String())
	}

	// Create points order.
	w = userTestAdminRequest(t, router, http.MethodPost, "/api/membership/orders", userToken, map[string]any{
		"product_code": "points_100", "platform": "android",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create order status=%d body=%s", w.Code, w.Body.String())
	}
	var orderResult service.PaymentOrderResult
	if err := json.Unmarshal(w.Body.Bytes(), &orderResult); err != nil || orderResult.Order == nil || orderResult.Payment == nil ||
		orderResult.Order.Status != "pending" || orderResult.Order.PriceCents != 1000 {
		t.Fatalf("order result = %+v err=%v", orderResult, err)
	}
	w = userTestAdminRequest(t, router, http.MethodGet, fmt.Sprintf("/api/membership/orders/%d", orderResult.Order.ID), userToken, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), orderResult.Order.OrderNo) {
		t.Fatalf("get order status=%d body=%s", w.Code, w.Body.String())
	}
	w = userTestAdminRequest(t, router, http.MethodGet, "/api/membership/orders?limit=10", userToken, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), orderResult.Order.OrderNo) {
		t.Fatalf("list orders status=%d body=%s", w.Code, w.Body.String())
	}
	// Another user cannot read this order.
	other := createPaymentHTTPUser(t, database, users, "pay_http_other", auth.RoleUser, "openid-http-other")
	otherToken := userTestLogin(t, router, other.Username, "payment-pass-123")
	if w := userTestAdminRequest(t, router, http.MethodGet, fmt.Sprintf("/api/membership/orders/%d", orderResult.Order.ID), otherToken, nil); w.Code != http.StatusNotFound {
		t.Fatalf("other user get order status=%d body=%s", w.Code, w.Body.String())
	}

	// Payment callback (public, no auth) delivers once and is idempotent.
	payer.notify = &service.WeChatPayNotification{
		EventType: "TRANSACTION.SUCCESS",
		Transaction: &service.WeChatPayTransaction{
			AppID: "wx-http", MchID: "mch-http", OutTradeNo: orderResult.Order.OrderNo,
			TransactionID: "tx-http-1", TradeState: "SUCCESS", Amount: service.WeChatPayAmount{Total: 1000},
		},
	}
	notifyReq := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/payments/wechat/notify", strings.NewReader(`{"id":"n1"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Wechatpay-Timestamp", "1")
		req.Header.Set("Wechatpay-Nonce", "n")
		req.Header.Set("Wechatpay-Signature", "sig")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	if rec := notifyReq(); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"code":"SUCCESS"`) {
		t.Fatalf("notify status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := notifyReq(); rec.Code != http.StatusOK {
		t.Fatalf("duplicate notify status=%d body=%s", rec.Code, rec.Body.String())
	}
	w = userTestAdminRequest(t, router, http.MethodGet, fmt.Sprintf("/api/membership/orders/%d", orderResult.Order.ID), userToken, nil)
	var delivered service.PaymentOrder
	if err := json.Unmarshal(w.Body.Bytes(), &delivered); err != nil || delivered.Status != "delivered" || delivered.TransactionID != "tx-http-1" {
		t.Fatalf("delivered order = %+v err=%v", delivered, err)
	}
	me, err := member.GetMe(ctx, user.ID)
	if err != nil || me.Points.Balance != 100 {
		t.Fatalf("points after notify = %+v err=%v", me, err)
	}
	payer.notifyErr = service.ErrWeChatPaySignature
	if rec := notifyReq(); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"FAIL"`) {
		t.Fatalf("bad signature notify status=%d body=%s", rec.Code, rec.Body.String())
	}
	payer.notifyErr = nil

	// Admin order list, sync and refund.
	w = userTestAdminRequest(t, router, http.MethodGet, "/api/admin/payment/orders?status=delivered", adminToken, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), orderResult.Order.OrderNo) {
		t.Fatalf("admin orders status=%d body=%s", w.Code, w.Body.String())
	}
	payer.refundRes = &service.WeChatPayRefund{RefundID: "refund-http-1", Status: "SUCCESS"}
	w = userTestAdminRequest(t, router, http.MethodPost, fmt.Sprintf("/api/admin/payment/orders/%d/refund", orderResult.Order.ID), adminToken, map[string]any{"reason": "测试退款"})
	if w.Code != http.StatusOK {
		t.Fatalf("admin refund status=%d body=%s", w.Code, w.Body.String())
	}
	var refunded service.PaymentOrder
	if err := json.Unmarshal(w.Body.Bytes(), &refunded); err != nil || refunded.Status != "refunded" || refunded.RefundStatus != "success" || refunded.RefundedAt == "" {
		t.Fatalf("refunded order = %+v err=%v", refunded, err)
	}
	payer.queryTr = &service.WeChatPayTransaction{AppID: "wx-http", MchID: "mch-http", TradeState: "CLOSED"}
	// Create one more pending order then close via admin.
	w = userTestAdminRequest(t, router, http.MethodPost, "/api/membership/orders", userToken, map[string]any{
		"product_code": "points_100", "platform": "android",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create second order status=%d body=%s", w.Code, w.Body.String())
	}
	var second service.PaymentOrderResult
	_ = json.Unmarshal(w.Body.Bytes(), &second)
	w = userTestAdminRequest(t, router, http.MethodPost, fmt.Sprintf("/api/admin/payment/orders/%d/close", second.Order.ID), adminToken, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"closed"`) {
		t.Fatalf("admin close order status=%d body=%s", w.Code, w.Body.String())
	}

	// Admin product update.
	w = userTestAdminRequest(t, router, http.MethodPut, "/api/admin/payment/products/points_100", adminToken, map[string]any{
		"price_cents": 1200, "active": true,
	})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"price_cents":1200`) {
		t.Fatalf("admin update product status=%d body=%s", w.Code, w.Body.String())
	}

	// Admin can adjust points_per_yuan; custom recharge order uses it.
	w = userTestAdminRequest(t, router, http.MethodPut, "/api/admin/payment/config", adminToken, map[string]any{"points_per_yuan": 20})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"points_per_yuan":20`) {
		t.Fatalf("admin update rate status=%d body=%s", w.Code, w.Body.String())
	}
	w = userTestAdminRequest(t, router, http.MethodPost, "/api/membership/orders", userToken, map[string]any{
		"custom_amount_yuan": 12, "platform": "android",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("custom order status=%d body=%s", w.Code, w.Body.String())
	}
	var customResult service.PaymentOrderResult
	if err := json.Unmarshal(w.Body.Bytes(), &customResult); err != nil || customResult.Order.PriceCents != 1200 ||
		customResult.Order.Points != 240 || customResult.Order.ProductCode != "custom_points" {
		t.Fatalf("custom order result = %+v err=%v", customResult, err)
	}

	// Redemption codes: admin batch generate, user redeem, wrong code rejected.
	w = userTestAdminRequest(t, router, http.MethodPost, "/api/admin/redemption-codes/batch", adminToken, map[string]any{
		"kind": "points", "points": 50, "count": 1, "note": "HTTP 测试",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("generate codes status=%d body=%s", w.Code, w.Body.String())
	}
	var codes []service.RedemptionCode
	if err := json.Unmarshal(w.Body.Bytes(), &codes); err != nil || len(codes) != 1 {
		t.Fatalf("codes = %+v err=%v", codes, err)
	}
	w = userTestAdminRequest(t, router, http.MethodPost, "/api/membership/redeem", userToken, map[string]any{"code": codes[0].Code})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"points_balance":150`) {
		t.Fatalf("redeem status=%d body=%s", w.Code, w.Body.String())
	}
	w = userTestAdminRequest(t, router, http.MethodPost, "/api/membership/redeem", userToken, map[string]any{"code": "GL-NOT-EXIST"})
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"code":"redemption_invalid"`) {
		t.Fatalf("invalid redeem status=%d body=%s", w.Code, w.Body.String())
	}
	w = userTestAdminRequest(t, router, http.MethodGet, "/api/admin/redemption-codes?kind=points", adminToken, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), codes[0].Code) {
		t.Fatalf("admin codes list status=%d body=%s", w.Code, w.Body.String())
	}
}
