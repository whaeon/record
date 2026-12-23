package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/whaeon/record/internal/auth"
)

func clearPaymentTestSettings(t *testing.T, db *sql.DB) {
	t.Helper()
	ctx := context.Background()
	// Payment settings and products are shared public fixtures across test
	// packages; serialize payment tests with a session advisory lock.
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("payment test lock conn: %v", err)
	}
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock(918273645)`); err != nil {
		t.Fatalf("payment test advisory lock: %v", err)
	}
	t.Cleanup(func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock(918273645)`)
		_ = conn.Close()
	})
	_, _ = db.ExecContext(ctx, `DELETE FROM public.app_settings WHERE key IN ('payment_enabled','payment_ios_enabled','points_per_yuan')`)
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DELETE FROM public.app_settings WHERE key IN ('payment_enabled','payment_ios_enabled','points_per_yuan')`)
	})
}

func insertTestWechatIdentity(t *testing.T, db *sql.DB, userID int64, openid string) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(),
		`INSERT INTO public.user_identities (user_id, provider, openid, unionid, created_at)
		 VALUES ($1, 'wechat', $2, '', $3)`,
		userID, openid, time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatalf("insert wechat identity: %v", err)
	}
}

type stubWeChatPayer struct {
	appID          string
	mchID          string
	prepayID       string
	createErr      error
	createReqs     []WeChatPayOrderRequest
	payParams      *WeChatPayParams
	payParamsErr   error
	queryTr        *WeChatPayTransaction
	queryErr       error
	closeErr       error
	closeCalls     []string
	refundRes      *WeChatPayRefund
	refundErr      error
	refundReqs     []WeChatPayRefundRequest
	queryRefundRes *WeChatPayRefund
	queryRefundErr error
	notify         *WeChatPayNotification
	notifyErr      error
}

func (s *stubWeChatPayer) AppID() string { return s.appID }
func (s *stubWeChatPayer) MchID() string { return s.mchID }
func (s *stubWeChatPayer) CreateJSAPIOrder(_ context.Context, req WeChatPayOrderRequest) (string, error) {
	s.createReqs = append(s.createReqs, req)
	if s.createErr != nil {
		return "", s.createErr
	}
	if s.prepayID == "" {
		return "prepay-default", nil
	}
	return s.prepayID, nil
}
func (s *stubWeChatPayer) BuildPayParams(prepayID string) (*WeChatPayParams, error) {
	if s.payParamsErr != nil {
		return nil, s.payParamsErr
	}
	if s.payParams != nil {
		return s.payParams, nil
	}
	return &WeChatPayParams{TimeStamp: "1", NonceStr: "n", Package: "prepay_id=" + prepayID, SignType: "RSA", PaySign: "sig"}, nil
}
func (s *stubWeChatPayer) QueryOrder(_ context.Context, outTradeNo string) (*WeChatPayTransaction, error) {
	if s.queryErr != nil {
		return nil, s.queryErr
	}
	if s.queryTr == nil {
		return &WeChatPayTransaction{OutTradeNo: outTradeNo, TradeState: "NOTPAY"}, nil
	}
	tr := *s.queryTr
	if tr.OutTradeNo == "" {
		tr.OutTradeNo = outTradeNo
	}
	return &tr, nil
}
func (s *stubWeChatPayer) CloseOrder(_ context.Context, outTradeNo string) error {
	s.closeCalls = append(s.closeCalls, outTradeNo)
	return s.closeErr
}
func (s *stubWeChatPayer) Refund(_ context.Context, req WeChatPayRefundRequest) (*WeChatPayRefund, error) {
	s.refundReqs = append(s.refundReqs, req)
	if s.refundErr != nil {
		return nil, s.refundErr
	}
	if s.refundRes != nil {
		res := *s.refundRes
		if res.OutRefundNo == "" {
			res.OutRefundNo = req.OutRefundNo
		}
		return &res, nil
	}
	return &WeChatPayRefund{RefundID: "refund-default", OutRefundNo: req.OutRefundNo, Status: "PROCESSING"}, nil
}
func (s *stubWeChatPayer) QueryRefund(_ context.Context, outRefundNo string) (*WeChatPayRefund, error) {
	if s.queryRefundErr != nil {
		return nil, s.queryRefundErr
	}
	if s.queryRefundRes != nil {
		res := *s.queryRefundRes
		if res.OutRefundNo == "" {
			res.OutRefundNo = outRefundNo
		}
		return &res, nil
	}
	return &WeChatPayRefund{OutRefundNo: outRefundNo, Status: "SUCCESS", RefundID: "refund-query"}, nil
}
func (s *stubWeChatPayer) ParseNotify(http.Header, []byte) (*WeChatPayNotification, error) {
	if s.notifyErr != nil {
		return nil, s.notifyErr
	}
	if s.notify == nil {
		return &WeChatPayNotification{EventType: "TRANSACTION.SUCCESS"}, nil
	}
	n := *s.notify
	return &n, nil
}

func TestPaymentOrdersDeliveryIdempotencyAndRefund(t *testing.T) {
	database := openUserServiceTestDB(t)
	clearPaymentTestSettings(t, database)
	ctx := context.Background()
	users := NewUserService(database)
	ms := NewMembershipService(database)
	payer := &stubWeChatPayer{appID: "wx-test", mchID: "mch-test", prepayID: "prepay-1"}
	ps := NewPaymentService(database, ms, payer)
	admin := membershipTestUser(t, database, users, "pay_admin", auth.RoleAdmin)
	user := membershipTestUser(t, database, users, "pay_user", auth.RoleUser)
	insertTestWechatIdentity(t, database, user.ID, "openid-pay-user")

	products, err := ps.ListProducts(ctx, true)
	if err != nil || len(products) < 6 {
		t.Fatalf("products = %+v err=%v", products, err)
	}
	_, _ = database.ExecContext(ctx, `UPDATE public.payment_products SET price_cents=1000, active=TRUE WHERE code='points_100'`)
	t.Cleanup(func() {
		_, _ = database.ExecContext(context.Background(), `UPDATE public.payment_products SET price_cents=1000, active=TRUE WHERE code='points_100'`)
	})
	cfg, err := ps.GetConfig(ctx)
	if err != nil || cfg.Enabled || cfg.IOSEnabled || !cfg.Configured || cfg.PointsPerYuan != 10 {
		t.Fatalf("initial config = %+v err=%v", cfg, err)
	}
	if _, err := ps.CreateOrder(ctx, user.ID, "points_100", "android"); !errors.Is(err, ErrPaymentDisabled) {
		t.Fatalf("disabled order err = %v, want ErrPaymentDisabled", err)
	}
	yes := true
	cfg, err = ps.UpdateConfig(ctx, &yes, nil, nil)
	if err != nil || !cfg.Enabled || cfg.IOSEnabled {
		t.Fatalf("enabled config = %+v err=%v", cfg, err)
	}
	if _, err := ps.CreateOrder(ctx, user.ID, "points_100", "ios"); !errors.Is(err, ErrPaymentPlatformDisabled) {
		t.Fatalf("ios disabled order err = %v, want ErrPaymentPlatformDisabled", err)
	}
	if _, err := ps.CreateOrder(ctx, user.ID, "pro_month", "ios"); !errors.Is(err, ErrPaymentPlatformDisabled) {
		t.Fatalf("ios disabled membership err = %v, want ErrPaymentPlatformDisabled", err)
	}

	// Points order delivery via notify, then idempotent duplicate.
	pointsResult, err := ps.CreateOrder(ctx, user.ID, "points_100", "android")
	if err != nil {
		t.Fatalf("create points order: %v", err)
	}
	if pointsResult.Order.Status != "pending" || pointsResult.Order.PriceCents != 1000 ||
		pointsResult.Payment == nil || pointsResult.Payment.Package != "prepay_id=prepay-1" {
		t.Fatalf("points order result = %+v payment=%+v", pointsResult.Order, pointsResult.Payment)
	}
	if len(payer.createReqs) != 1 || payer.createReqs[0].OpenID != "openid-pay-user" || payer.createReqs[0].TotalCents != 1000 {
		t.Fatalf("create requests = %+v", payer.createReqs)
	}
	payer.notify = &WeChatPayNotification{
		EventType: "TRANSACTION.SUCCESS",
		Transaction: &WeChatPayTransaction{
			AppID: "wx-test", MchID: "mch-test", OutTradeNo: pointsResult.Order.OrderNo,
			TransactionID: "tx-points-1", TradeState: "SUCCESS",
			Amount: WeChatPayAmount{Total: 1000, Currency: "CNY"},
		},
	}
	if err := ps.HandleNotify(ctx, nil, []byte(`{}`)); err != nil {
		t.Fatalf("handle points notify: %v", err)
	}
	delivered, err := ps.GetAdminOrder(ctx, pointsResult.Order.ID)
	if err != nil || delivered.Status != "delivered" || delivered.TransactionID != "tx-points-1" || delivered.DeliveredAt == "" {
		t.Fatalf("delivered points order = %+v err=%v", delivered, err)
	}
	me, err := ms.GetMe(ctx, user.ID)
	if err != nil || me.Points.Balance != 100 || me.Membership.Active {
		t.Fatalf("me after points delivery = %+v err=%v", me, err)
	}
	if err := ps.HandleNotify(ctx, nil, []byte(`{}`)); err != nil {
		t.Fatalf("duplicate points notify: %v", err)
	}
	ledger, err := ms.PointsLedger(ctx, user.ID, 20)
	if err != nil || ledger.Balance != 100 || len(ledger.Transactions) != 1 ||
		ledger.Transactions[0].Type != "order_delivery" || ledger.Transactions[0].Delta != 100 {
		t.Fatalf("ledger after duplicate notify = %+v err=%v", ledger, err)
	}

	// Amount mismatch is rejected and does not deliver.
	mismatchOrder, err := ps.CreateOrder(ctx, user.ID, "points_100", "android")
	if err != nil {
		t.Fatalf("create mismatch order: %v", err)
	}
	payer.notify = &WeChatPayNotification{
		EventType: "TRANSACTION.SUCCESS",
		Transaction: &WeChatPayTransaction{
			AppID: "wx-test", MchID: "mch-test", OutTradeNo: mismatchOrder.Order.OrderNo,
			TransactionID: "tx-bad", TradeState: "SUCCESS", Amount: WeChatPayAmount{Total: 999},
		},
	}
	if err := ps.HandleNotify(ctx, nil, []byte(`{}`)); !errors.Is(err, ErrPaymentMismatch) {
		t.Fatalf("mismatch notify err = %v, want ErrPaymentMismatch", err)
	}
	stillPending, _ := ps.GetAdminOrder(ctx, mismatchOrder.Order.ID)
	if stillPending.Status != "pending" {
		t.Fatalf("mismatch order status = %s, want pending", stillPending.Status)
	}

	// Query-order reconciliation delivers a pending order.
	payer.queryTr = &WeChatPayTransaction{
		AppID: "wx-test", MchID: "mch-test", OutTradeNo: mismatchOrder.Order.OrderNo,
		TransactionID: "tx-points-2", TradeState: "SUCCESS", Amount: WeChatPayAmount{Total: 1000},
	}
	synced, err := ps.SyncOrder(ctx, mismatchOrder.Order.ID)
	if err != nil || synced.Status != "delivered" || synced.TransactionID != "tx-points-2" {
		t.Fatalf("sync order = %+v err=%v", synced, err)
	}
	me, _ = ms.GetMe(ctx, user.ID)
	if me.Points.Balance != 200 {
		t.Fatalf("balance after sync = %d, want 200", me.Points.Balance)
	}

	// Membership order creates/extends membership once.
	membershipResult, err := ps.CreateOrder(ctx, user.ID, "pro_month", "android")
	if err != nil {
		t.Fatalf("create membership order: %v", err)
	}
	payer.notify = &WeChatPayNotification{
		EventType: "TRANSACTION.SUCCESS",
		Transaction: &WeChatPayTransaction{
			AppID: "wx-test", MchID: "mch-test", OutTradeNo: membershipResult.Order.OrderNo,
			TransactionID: "tx-member-1", TradeState: "SUCCESS", Amount: WeChatPayAmount{Total: 1900},
		},
	}
	if err := ps.HandleNotify(ctx, nil, []byte(`{}`)); err != nil {
		t.Fatalf("membership notify: %v", err)
	}
	me, err = ms.GetMe(ctx, user.ID)
	if err != nil || !me.Membership.Active || me.Membership.PlanCode != "pro" || me.Points.Balance != 200 {
		t.Fatalf("me after membership = %+v err=%v", me, err)
	}
	expiry, _ := time.Parse(time.RFC3339, me.Membership.ExpiresAt)
	if remaining := time.Until(expiry); remaining < 29*24*time.Hour || remaining > 31*24*time.Hour {
		t.Fatalf("membership expiry = %s (remaining %s)", me.Membership.ExpiresAt, remaining)
	}
	if err := ps.HandleNotify(ctx, nil, []byte(`{}`)); err != nil {
		t.Fatalf("duplicate membership notify: %v", err)
	}
	me, _ = ms.GetMe(ctx, user.ID)
	expiry2, _ := time.Parse(time.RFC3339, me.Membership.ExpiresAt)
	if expiry2.Sub(expiry) > time.Minute {
		t.Fatalf("duplicate notify extended membership: %s -> %s", me.Membership.ExpiresAt, expiry2)
	}

	// Custom recharge uses configured points_per_yuan and validates bounds/platform.
	customOrder, err := ps.CreateCustomPointsOrder(ctx, user.ID, 25, "android")
	if err != nil || customOrder.Order.PriceCents != 2500 || customOrder.Order.Points != 250 ||
		customOrder.Order.ProductCode != "custom_points" || customOrder.Order.ProductKind != "points" {
		t.Fatalf("custom order = %+v err=%v", customOrder, err)
	}
	payer.queryTr = &WeChatPayTransaction{
		AppID: "wx-test", MchID: "mch-test", OutTradeNo: customOrder.Order.OrderNo,
		TransactionID: "tx-custom-1", TradeState: "SUCCESS", Amount: WeChatPayAmount{Total: 2500},
	}
	customDelivered, err := ps.SyncOrder(ctx, customOrder.Order.ID)
	if err != nil || customDelivered.Status != "delivered" {
		t.Fatalf("custom sync = %+v err=%v", customDelivered, err)
	}
	me, _ = ms.GetMe(ctx, user.ID)
	if me.Points.Balance != 450 {
		t.Fatalf("balance after custom = %d, want 450", me.Points.Balance)
	}
	if _, err := ps.CreateCustomPointsOrder(ctx, user.ID, 0, "android"); !errors.Is(err, ErrPaymentInvalid) {
		t.Fatalf("custom 0 err = %v, want ErrPaymentInvalid", err)
	}
	if _, err := ps.CreateCustomPointsOrder(ctx, user.ID, 100001, "android"); !errors.Is(err, ErrPaymentInvalid) {
		t.Fatalf("custom too large err = %v, want ErrPaymentInvalid", err)
	}
	maxOrder, err := ps.CreateCustomPointsOrder(ctx, user.ID, 100000, "android")
	if err != nil || maxOrder.Order.PriceCents != 10_000_000 || maxOrder.Order.Points != 1_000_000 {
		t.Fatalf("max custom order = %+v err=%v", maxOrder, err)
	}
	if _, err := ps.CreateCustomPointsOrder(ctx, user.ID, 10, "ios"); !errors.Is(err, ErrPaymentPlatformDisabled) {
		t.Fatalf("custom ios err = %v, want ErrPaymentPlatformDisabled", err)
	}
	rate := 12
	if cfg, err = ps.UpdateConfig(ctx, nil, nil, &rate); err != nil || cfg.PointsPerYuan != 12 {
		t.Fatalf("update rate = %+v err=%v", cfg, err)
	}
	customRate, err := ps.CreateCustomPointsOrder(ctx, user.ID, 10, "android")
	if err != nil || customRate.Order.PriceCents != 1000 || customRate.Order.Points != 120 {
		t.Fatalf("custom at rate 12 = %+v err=%v", customRate, err)
	}
	restoreRate := 10
	_, _ = ps.UpdateConfig(ctx, nil, nil, &restoreRate)

	// Refund: processing -> query success -> refunded; refunds do not auto-claw rights.
	payer.refundRes = &WeChatPayRefund{RefundID: "refund-1", Status: "PROCESSING"}
	refunding, err := ps.RefundOrder(ctx, admin.ID, membershipResult.Order.ID, "测试退款")
	if err != nil || refunding.Status != "refunding" || refunding.RefundStatus != "processing" || refunding.RefundNo == "" {
		t.Fatalf("refunding = %+v err=%v", refunding, err)
	}
	payer.queryRefundRes = &WeChatPayRefund{RefundID: "refund-1", Status: "SUCCESS"}
	refunded, err := ps.SyncOrder(ctx, membershipResult.Order.ID)
	if err != nil || refunded.Status != "refunded" || refunded.RefundStatus != "success" || refunded.RefundedAt == "" {
		t.Fatalf("refunded = %+v err=%v", refunded, err)
	}
	if _, err := ps.RefundOrder(ctx, admin.ID, membershipResult.Order.ID, "重复退款"); !errors.Is(err, ErrPaymentOrderState) {
		t.Fatalf("double refund err = %v, want ErrPaymentOrderState", err)
	}
	if got, _ := ms.GetMe(ctx, user.ID); !got.Membership.Active || got.Points.Balance != 450 {
		t.Fatalf("refund should not auto-revoke rights: %+v", got)
	}
	// Refund provider error restores delivered state and records failed refund.
	failOrder, err := ps.CreateOrder(ctx, user.ID, "points_100", "android")
	if err != nil {
		t.Fatalf("create fail-refund order: %v", err)
	}
	payer.notify = &WeChatPayNotification{
		EventType: "TRANSACTION.SUCCESS",
		Transaction: &WeChatPayTransaction{
			AppID: "wx-test", MchID: "mch-test", OutTradeNo: failOrder.Order.OrderNo,
			TransactionID: "tx-points-3", TradeState: "SUCCESS", Amount: WeChatPayAmount{Total: 1000},
		},
	}
	if err := ps.HandleNotify(ctx, nil, []byte(`{}`)); err != nil {
		t.Fatalf("deliver fail-refund order: %v", err)
	}
	payer.refundErr = &WeChatPayError{Status: 400, Code: "PARAM_ERROR", Message: "bad refund"}
	failedRefund, err := ps.RefundOrder(ctx, admin.ID, failOrder.Order.ID, "退款失败测试")
	if !errors.Is(err, ErrPaymentProviderFailed) {
		t.Fatalf("refund provider err = %v, want ErrPaymentProviderFailed", err)
	}
	if failedRefund == nil || failedRefund.Status != "delivered" || failedRefund.RefundStatus != "failed" {
		t.Fatalf("failed refund order = %+v", failedRefund)
	}
	payer.refundErr = nil

	// Close pending order via WeChat close and sync CLOSED order.
	closeOrder, err := ps.CreateOrder(ctx, user.ID, "points_100", "android")
	if err != nil {
		t.Fatalf("create close order: %v", err)
	}
	closed, err := ps.CloseAdminOrder(ctx, closeOrder.Order.ID, admin.ID)
	if err != nil || closed.Status != "closed" || closed.ClosedAt == "" {
		t.Fatalf("closed order = %+v err=%v", closed, err)
	}
	if len(payer.closeCalls) != 1 || payer.closeCalls[0] != closeOrder.Order.OrderNo {
		t.Fatalf("close calls = %+v", payer.closeCalls)
	}
	syncClosedOrder, err := ps.CreateOrder(ctx, user.ID, "points_100", "android")
	if err != nil {
		t.Fatalf("create sync closed order: %v", err)
	}
	payer.queryTr = &WeChatPayTransaction{AppID: "wx-test", MchID: "mch-test", OutTradeNo: syncClosedOrder.Order.OrderNo, TradeState: "CLOSED"}
	syncedClosed, err := ps.SyncOrder(ctx, syncClosedOrder.Order.ID)
	if err != nil || syncedClosed.Status != "closed" {
		t.Fatalf("synced closed = %+v err=%v", syncedClosed, err)
	}

	// User without WeChat identity cannot create an order.
	noIdentity := membershipTestUser(t, database, users, "pay_no_identity", auth.RoleUser)
	if _, err := ps.CreateOrder(ctx, noIdentity.ID, "points_100", "android"); !errors.Is(err, ErrWechatIdentityRequired) {
		t.Fatalf("no identity order err = %v, want ErrWechatIdentityRequired", err)
	}

	// Product editing: price/expose and active hide from public list.
	newPrice := 2500
	active := false
	updated, err := ps.UpdateProduct(ctx, "points_100", PaymentProductPatch{PriceCents: &newPrice, Active: &active})
	if err != nil || updated.PriceCents != 2500 || updated.Active {
		t.Fatalf("updated product = %+v err=%v", updated, err)
	}
	publicProducts, _ := ps.ListProducts(ctx, false)
	for _, p := range publicProducts {
		if p.Code == "points_100" {
			t.Fatalf("inactive product should be hidden from public list")
		}
	}
	badPrice := 0
	if _, err := ps.UpdateProduct(ctx, "points_100", PaymentProductPatch{PriceCents: &badPrice}); !errors.Is(err, ErrPaymentInvalid) {
		t.Fatalf("bad price err = %v, want ErrPaymentInvalid", err)
	}
	// restore product for other tests
	_, _ = ps.UpdateProduct(ctx, "points_100", PaymentProductPatch{PriceCents: intPtr(1000), Active: &yes})
}

func intPtr(v int) *int { return &v }

func TestPaymentRedemptionCodes(t *testing.T) {
	database := openUserServiceTestDB(t)
	ctx := context.Background()
	users := NewUserService(database)
	ms := NewMembershipService(database)
	ps := NewPaymentService(database, ms, nil)
	admin := membershipTestUser(t, database, users, "redeem_admin", auth.RoleAdmin)
	user := membershipTestUser(t, database, users, "redeem_user", auth.RoleUser)

	if _, err := ps.GenerateRedemptionCodes(ctx, admin.ID, RedemptionBatchRequest{
		Kind: "membership", PlanCode: "free", DurationDays: 30, Count: 1,
	}); !errors.Is(err, ErrPaymentInvalid) {
		t.Fatalf("free plan redeem generation err = %v, want ErrPaymentInvalid", err)
	}
	if _, err := ps.GenerateRedemptionCodes(ctx, admin.ID, RedemptionBatchRequest{
		Kind: "points", Points: 100, Count: 0,
	}); !errors.Is(err, ErrPaymentInvalid) {
		t.Fatalf("count 0 err = %v, want ErrPaymentInvalid", err)
	}
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	memberBatch := "MB" + suffix
	pointBatch := "PB" + suffix
	t.Cleanup(func() {
		_, _ = database.ExecContext(context.Background(), `DELETE FROM public.redemption_codes WHERE created_by = $1`, admin.ID)
	})
	memberCodes, err := ps.GenerateRedemptionCodes(ctx, admin.ID, RedemptionBatchRequest{
		Kind: "membership", PlanCode: "pro", DurationDays: 30, Count: 2, BatchNo: memberBatch, Note: "活动赠送", ExpiresAt: "2099-01-01",
	})
	if err != nil || len(memberCodes) != 2 || memberCodes[0].Code == memberCodes[1].Code ||
		!strings.HasPrefix(memberCodes[0].Code, "GL") && len(strings.Split(memberCodes[0].Code, "-")) != 4 {
		t.Fatalf("member codes = %+v err=%v", memberCodes, err)
	}
	if memberCodes[0].Kind != "membership" || memberCodes[0].PlanCode != "pro" || memberCodes[0].DurationDays != 30 ||
		memberCodes[0].Status != "unused" || memberCodes[0].ExpiresAt == "" || memberCodes[0].BatchNo != memberBatch {
		t.Fatalf("member code fields = %+v", memberCodes[0])
	}
	pointCodes, err := ps.GenerateRedemptionCodes(ctx, admin.ID, RedemptionBatchRequest{
		Kind: "points", Points: 150, Count: 2, BatchNo: pointBatch, Note: "积分包",
	})
	if err != nil || len(pointCodes) != 2 || pointCodes[0].Points != 150 || pointCodes[0].Status != "unused" {
		t.Fatalf("point codes = %+v err=%v", pointCodes, err)
	}
	listed, err := ps.ListRedemptionCodes(ctx, RedemptionCodeFilter{Kind: "membership", BatchNo: memberBatch, Limit: 10})
	if err != nil || len(listed) != 2 {
		t.Fatalf("listed member codes = %+v err=%v", listed, err)
	}

	// Disabled code cannot be redeemed.
	disabled, err := ps.DisableRedemptionCode(ctx, memberCodes[0].ID)
	if err != nil || disabled.Status != "disabled" || disabled.DisabledAt == "" {
		t.Fatalf("disabled code = %+v err=%v", disabled, err)
	}
	if _, err := ps.DisableRedemptionCode(ctx, memberCodes[0].ID); !errors.Is(err, ErrPaymentOrderState) {
		t.Fatalf("disable again err = %v, want ErrPaymentOrderState", err)
	}
	if _, err := ps.RedeemCode(ctx, user.ID, memberCodes[0].Code); !errors.Is(err, ErrRedemptionInvalid) {
		t.Fatalf("redeem disabled err = %v, want ErrRedemptionInvalid", err)
	}

	// Points redemption: balance/ledger/status/idempotency.
	res, err := ps.RedeemCode(ctx, user.ID, "  "+strings.ToLower(pointCodes[0].Code)+" ")
	if err != nil || res.Kind != "points" || res.PointsBalance == nil || *res.PointsBalance != 150 {
		t.Fatalf("redeem points = %+v err=%v", res, err)
	}
	if _, err := ps.RedeemCode(ctx, user.ID, pointCodes[0].Code); !errors.Is(err, ErrRedemptionInvalid) {
		t.Fatalf("redeem used points err = %v, want ErrRedemptionInvalid", err)
	}
	ledger, _ := ms.PointsLedger(ctx, user.ID, 10)
	if ledger.Balance != 150 || len(ledger.Transactions) != 1 || ledger.Transactions[0].Type != "redeem" {
		t.Fatalf("points ledger after redeem = %+v", ledger)
	}

	// Membership redemption extends/creates pro membership and marks code used.
	mres, err := ps.RedeemCode(ctx, user.ID, memberCodes[1].Code)
	if err != nil || mres.Kind != "membership" || mres.Membership == nil || !mres.Membership.Active ||
		mres.Membership.PlanCode != "pro" {
		t.Fatalf("redeem membership = %+v err=%v", mres, err)
	}
	if _, err := ps.RedeemCode(ctx, user.ID, "GL-NOPE"); !errors.Is(err, ErrRedemptionInvalid) {
		t.Fatalf("unknown code err = %v, want ErrRedemptionInvalid", err)
	}
	usedList, _ := ps.ListRedemptionCodes(ctx, RedemptionCodeFilter{Status: "used", Limit: 10})
	if len(usedList) < 2 {
		t.Fatalf("used codes list = %+v", usedList)
	}

	// Expired code is rejected and stays unused.
	expiredCode := fmt.Sprintf("GL-EXPD-%d", time.Now().UnixNano())
	if _, err := database.ExecContext(ctx,
		`INSERT INTO public.redemption_codes
		 (code, kind, plan_code, duration_days, points, status, batch_no, note, expires_at, created_by, created_at)
		 VALUES ($1, 'points', '', 0, 50, 'unused', 'EXP', '', $2, $3, $4)`,
		expiredCode, time.Now().UTC().Add(-time.Hour).Format(time.RFC3339), admin.ID, nowISO()); err != nil {
		t.Fatalf("insert expired code: %v", err)
	}
	t.Cleanup(func() {
		_, _ = database.ExecContext(context.Background(), `DELETE FROM public.redemption_codes WHERE code = $1`, expiredCode)
	})
	if _, err := ps.RedeemCode(ctx, user.ID, expiredCode); !errors.Is(err, ErrRedemptionExpired) {
		t.Fatalf("expired code err = %v, want ErrRedemptionExpired", err)
	}
	var status string
	_ = database.QueryRowContext(ctx, `SELECT status FROM public.redemption_codes WHERE code = $1`, expiredCode).Scan(&status)
	if status != "unused" {
		t.Fatalf("expired code status = %q, want unused", status)
	}
}
