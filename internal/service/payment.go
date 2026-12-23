package service

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	appdb "github.com/whaeon/record/internal/db"
)

var (
	ErrPaymentInvalid          = errors.New("invalid payment request")
	ErrPaymentDisabled         = errors.New("payment is disabled")
	ErrPaymentPlatformDisabled = errors.New("payment is not enabled for this platform")
	ErrPaymentNotConfigured    = errors.New("payment is not configured")
	ErrPaymentProductNotFound  = errors.New("payment product not found")
	ErrWechatIdentityRequired  = errors.New("wechat identity is required for payment")
	ErrPaymentNotFound         = errors.New("payment order not found")
	ErrPaymentOrderState       = errors.New("payment order state does not allow this action")
	ErrPaymentMismatch         = errors.New("payment notification does not match order")
	ErrPaymentProviderFailed   = errors.New("payment provider failed")
	ErrRedemptionInvalid       = errors.New("redemption code is invalid")
	ErrRedemptionExpired       = errors.New("redemption code is expired")
)

const paymentEnabledKey = "payment_enabled"
const paymentIOSEnabledKey = "payment_ios_enabled"
const pointsPerYuanKey = "points_per_yuan"

type PaymentConfigView struct {
	Enabled           bool `json:"enabled"`
	IOSEnabled        bool `json:"ios_enabled"`
	Configured        bool `json:"configured"`
	RedemptionEnabled bool `json:"redemption_enabled"`
	PointsPerYuan     int  `json:"points_per_yuan"`
}

type PaymentProduct struct {
	Code         string `json:"code"`
	Kind         string `json:"kind"`
	Name         string `json:"name"`
	PriceCents   int    `json:"price_cents"`
	DurationDays int    `json:"duration_days"`
	Points       int    `json:"points"`
	PlanCode     string `json:"plan_code"`
	Active       bool   `json:"active"`
	SortOrder    int    `json:"sort_order"`
}

type PaymentProductPatch struct {
	Name         *string
	PriceCents   *int
	DurationDays *int
	Points       *int
	Active       *bool
	SortOrder    *int
}

type PaymentOrder struct {
	ID            int64  `json:"id"`
	OrderNo       string `json:"order_no"`
	UserID        int64  `json:"user_id"`
	Username      string `json:"username"`
	ProductCode   string `json:"product_code"`
	ProductKind   string `json:"product_kind"`
	ProductName   string `json:"product_name"`
	PriceCents    int    `json:"price_cents"`
	DurationDays  int    `json:"duration_days"`
	Points        int    `json:"points"`
	PlanCode      string `json:"plan_code"`
	Platform      string `json:"platform"`
	Status        string `json:"status"`
	PrepayID      string `json:"-"`
	TransactionID string `json:"transaction_id"`
	PaidAt        string `json:"paid_at"`
	DeliveredAt   string `json:"delivered_at"`
	ClosedAt      string `json:"closed_at"`
	Error         string `json:"error"`
	RefundNo      string `json:"refund_no"`
	RefundID      string `json:"refund_id"`
	RefundAmount  int    `json:"refund_amount_cents"`
	RefundReason  string `json:"refund_reason"`
	RefundStatus  string `json:"refund_status"`
	RefundedAt    string `json:"refunded_at"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

type PaymentOrderResult struct {
	Order   *PaymentOrder    `json:"order"`
	Payment *WeChatPayParams `json:"payment"`
}

type PaymentOrderFilter struct {
	Status string
	Query  string
	Limit  int
}

type RedemptionCode struct {
	ID           int64  `json:"id"`
	Code         string `json:"code"`
	Kind         string `json:"kind"`
	PlanCode     string `json:"plan_code"`
	DurationDays int    `json:"duration_days"`
	Points       int    `json:"points"`
	Status       string `json:"status"`
	BatchNo      string `json:"batch_no"`
	Note         string `json:"note"`
	ExpiresAt    string `json:"expires_at"`
	CreatedBy    int64  `json:"created_by"`
	CreatedAt    string `json:"created_at"`
	UsedBy       int64  `json:"used_by"`
	UsedAt       string `json:"used_at"`
	DisabledAt   string `json:"disabled_at"`
}

type RedemptionCodeFilter struct {
	Status  string
	Kind    string
	BatchNo string
	Query   string
	Limit   int
}

type RedemptionBatchRequest struct {
	Kind         string
	PlanCode     string
	DurationDays int
	Points       int
	Count        int
	BatchNo      string
	Note         string
	ExpiresAt    string
}

type RedeemResult struct {
	Kind          string            `json:"kind"`
	Membership    *MembershipStatus `json:"membership,omitempty"`
	PointsBalance *int              `json:"points_balance,omitempty"`
	BatchNo       string            `json:"batch_no"`
	Note          string            `json:"note"`
}

type PaymentService struct {
	db         *sql.DB
	membership *MembershipService
	wechat     WeChatPayer
}

func NewPaymentService(database *sql.DB, membership *MembershipService, wechat WeChatPayer) *PaymentService {
	return &PaymentService{db: database, membership: membership, wechat: wechat}
}

func (s *PaymentService) withTx(ctx context.Context, fn func(*sql.Tx) error) error {
	var tx *sql.Tx
	var err error
	if conn := appdb.ConnFromContext(ctx); conn != nil {
		tx, err = conn.BeginTx(ctx, nil)
	} else {
		tx, err = s.db.BeginTx(ctx, nil)
	}
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func paymentSetting(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, key string) (bool, error) {
	var value string
	err := q.QueryRowContext(ctx, `SELECT value FROM public.app_settings WHERE key = $1`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return strings.EqualFold(strings.TrimSpace(value), "true"), nil
}

func setPaymentSettingValue(ctx context.Context, database *sql.DB, key, value, now string) error {
	_, err := userQ(ctx, database).ExecContext(ctx,
		`INSERT INTO public.app_settings (key, value, updated_at)
		 VALUES ($1, $2, $3)
		 ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = EXCLUDED.updated_at`,
		key, value, now)
	return err
}

func setPaymentSetting(ctx context.Context, database *sql.DB, key string, enabled bool, now string) error {
	value := "false"
	if enabled {
		value = "true"
	}
	return setPaymentSettingValue(ctx, database, key, value, now)
}

func paymentIntSetting(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, key string, fallback int) (int, error) {
	var value string
	err := q.QueryRowContext(ctx, `SELECT value FROM public.app_settings WHERE key = $1`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return fallback, nil
	}
	if err != nil {
		return fallback, err
	}
	parsed, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || parsed <= 0 {
		return fallback, nil
	}
	return parsed, nil
}

func (s *PaymentService) GetConfig(ctx context.Context) (*PaymentConfigView, error) {
	if s == nil || s.db == nil {
		return nil, ErrPaymentNotConfigured
	}
	q := userQ(ctx, s.db)
	enabled, err := paymentSetting(ctx, q, paymentEnabledKey)
	if err != nil {
		return nil, err
	}
	iosEnabled, err := paymentSetting(ctx, q, paymentIOSEnabledKey)
	if err != nil {
		return nil, err
	}
	pointsPerYuan, err := paymentIntSetting(ctx, q, pointsPerYuanKey, 10)
	if err != nil {
		return nil, err
	}
	return &PaymentConfigView{
		Enabled:           enabled,
		IOSEnabled:        iosEnabled,
		Configured:        s.wechat != nil,
		RedemptionEnabled: true,
		PointsPerYuan:     pointsPerYuan,
	}, nil
}

func (s *PaymentService) UpdateConfig(ctx context.Context, enabled, iosEnabled *bool, pointsPerYuan *int) (*PaymentConfigView, error) {
	if s == nil || s.db == nil {
		return nil, ErrPaymentNotConfigured
	}
	now := nowISO()
	if enabled != nil {
		if err := setPaymentSetting(ctx, s.db, paymentEnabledKey, *enabled, now); err != nil {
			return nil, err
		}
	}
	if iosEnabled != nil {
		if err := setPaymentSetting(ctx, s.db, paymentIOSEnabledKey, *iosEnabled, now); err != nil {
			return nil, err
		}
	}
	if pointsPerYuan != nil {
		if *pointsPerYuan <= 0 || *pointsPerYuan > 1000 {
			return nil, fmt.Errorf("%w: points_per_yuan must be 1..1000", ErrPaymentInvalid)
		}
		if err := setPaymentSettingValue(ctx, s.db, pointsPerYuanKey, strconv.Itoa(*pointsPerYuan), now); err != nil {
			return nil, err
		}
	}
	return s.GetConfig(ctx)
}

const paymentProductColumns = `code, kind, name, price_cents, duration_days, points, plan_code, active, sort_order`

func scanPaymentProduct(scanner interface{ Scan(...any) error }) (*PaymentProduct, error) {
	var p PaymentProduct
	if err := scanner.Scan(&p.Code, &p.Kind, &p.Name, &p.PriceCents, &p.DurationDays,
		&p.Points, &p.PlanCode, &p.Active, &p.SortOrder); err != nil {
		return nil, err
	}
	return &p, nil
}

func (s *PaymentService) ListProducts(ctx context.Context, includeInactive bool) ([]PaymentProduct, error) {
	if s == nil || s.db == nil {
		return nil, ErrPaymentInvalid
	}
	where := "WHERE active = TRUE"
	if includeInactive {
		where = ""
	}
	rows, err := userQ(ctx, s.db).QueryContext(ctx,
		`SELECT `+paymentProductColumns+` FROM public.payment_products `+where+` ORDER BY sort_order ASC, code ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PaymentProduct{}
	for rows.Next() {
		p, serr := scanPaymentProduct(rows)
		if serr != nil {
			return nil, serr
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (s *PaymentService) UpdateProduct(ctx context.Context, code string, patch PaymentProductPatch) (*PaymentProduct, error) {
	if s == nil || s.db == nil || strings.TrimSpace(code) == "" {
		return nil, ErrPaymentInvalid
	}
	code = strings.TrimSpace(code)
	p, err := scanPaymentProduct(userQ(ctx, s.db).QueryRowContext(ctx,
		`SELECT `+paymentProductColumns+` FROM public.payment_products WHERE code = $1`, code))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrPaymentProductNotFound
	}
	if err != nil {
		return nil, err
	}
	if patch.Name != nil {
		p.Name = strings.TrimSpace(*patch.Name)
	}
	if patch.PriceCents != nil {
		p.PriceCents = *patch.PriceCents
	}
	if patch.DurationDays != nil {
		p.DurationDays = *patch.DurationDays
	}
	if patch.Points != nil {
		p.Points = *patch.Points
	}
	if patch.Active != nil {
		p.Active = *patch.Active
	}
	if patch.SortOrder != nil {
		p.SortOrder = *patch.SortOrder
	}
	if p.Name == "" || p.PriceCents <= 0 || p.PriceCents > 100_000_000 {
		return nil, fmt.Errorf("%w: invalid product name or price", ErrPaymentInvalid)
	}
	if p.Kind == "membership" {
		if p.DurationDays <= 0 || p.DurationDays > 3650 || p.Points != 0 {
			return nil, fmt.Errorf("%w: invalid membership product", ErrPaymentInvalid)
		}
	} else if p.Kind == "points" {
		if p.Points <= 0 || p.Points > 10_000_000 || p.DurationDays != 0 {
			return nil, fmt.Errorf("%w: invalid points product", ErrPaymentInvalid)
		}
	}
	now := nowISO()
	_, err = userQ(ctx, s.db).ExecContext(ctx,
		`UPDATE public.payment_products
		 SET name=$2, price_cents=$3, duration_days=$4, points=$5, active=$6, sort_order=$7, updated_at=$8
		 WHERE code=$1`, p.Code, p.Name, p.PriceCents, p.DurationDays, p.Points, p.Active, p.SortOrder, now)
	if err != nil {
		return nil, err
	}
	return p, nil
}

const paymentOrderColumns = `id, order_no, user_id, product_code, product_kind, product_name,
	price_cents, duration_days, points, plan_code, platform, status, prepay_id,
	transaction_id, paid_at, delivered_at, closed_at, error, refund_no, refund_id,
	refund_amount_cents, refund_reason, refund_status, refunded_at, created_at, updated_at`

func scanPaymentOrder(scanner interface{ Scan(...any) error }) (*PaymentOrder, error) {
	var o PaymentOrder
	err := scanner.Scan(
		&o.ID, &o.OrderNo, &o.UserID, &o.ProductCode, &o.ProductKind, &o.ProductName,
		&o.PriceCents, &o.DurationDays, &o.Points, &o.PlanCode, &o.Platform, &o.Status,
		&o.PrepayID, &o.TransactionID, &o.PaidAt, &o.DeliveredAt, &o.ClosedAt, &o.Error,
		&o.RefundNo, &o.RefundID, &o.RefundAmount, &o.RefundReason, &o.RefundStatus,
		&o.RefundedAt, &o.CreatedAt, &o.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &o, nil
}

const paymentOrderViewColumns = `o.id, o.order_no, o.user_id, COALESCE(u.username, ''), o.product_code, o.product_kind,
	o.product_name, o.price_cents, o.duration_days, o.points, o.plan_code, o.platform, o.status,
	o.prepay_id, o.transaction_id, o.paid_at, o.delivered_at, o.closed_at, o.error,
	o.refund_no, o.refund_id, o.refund_amount_cents, o.refund_reason, o.refund_status,
	o.refunded_at, o.created_at, o.updated_at`

func scanPaymentOrderView(scanner interface{ Scan(...any) error }) (*PaymentOrder, error) {
	var o PaymentOrder
	err := scanner.Scan(
		&o.ID, &o.OrderNo, &o.UserID, &o.Username, &o.ProductCode, &o.ProductKind,
		&o.ProductName, &o.PriceCents, &o.DurationDays, &o.Points, &o.PlanCode, &o.Platform,
		&o.Status, &o.PrepayID, &o.TransactionID, &o.PaidAt, &o.DeliveredAt, &o.ClosedAt,
		&o.Error, &o.RefundNo, &o.RefundID, &o.RefundAmount, &o.RefundReason,
		&o.RefundStatus, &o.RefundedAt, &o.CreatedAt, &o.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &o, nil
}

func paymentOrderViewByID(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id int64) (*PaymentOrder, error) {
	o, err := scanPaymentOrderView(q.QueryRowContext(ctx,
		`SELECT `+paymentOrderViewColumns+` FROM public.payment_orders o
		 LEFT JOIN public.users u ON u.id = o.user_id WHERE o.id = $1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrPaymentNotFound
	}
	return o, err
}

func paymentOrderBaseByNo(ctx context.Context, tx *sql.Tx, orderNo string, forUpdate bool) (*PaymentOrder, error) {
	query := `SELECT ` + paymentOrderColumns + ` FROM public.payment_orders WHERE order_no = $1`
	if forUpdate {
		query += " FOR UPDATE"
	}
	o, err := scanPaymentOrder(tx.QueryRowContext(ctx, query, orderNo))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrPaymentNotFound
	}
	return o, err
}

func paymentOrderBaseByID(ctx context.Context, tx *sql.Tx, id int64, forUpdate bool) (*PaymentOrder, error) {
	query := `SELECT ` + paymentOrderColumns + ` FROM public.payment_orders WHERE id = $1`
	if forUpdate {
		query += " FOR UPDATE"
	}
	o, err := scanPaymentOrder(tx.QueryRowContext(ctx, query, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrPaymentNotFound
	}
	return o, err
}

func randomDigitsHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func newOrderNo() (string, error) {
	suffix, err := randomDigitsHex(4)
	if err != nil {
		return "", err
	}
	return "GL" + time.Now().UTC().Format("20060102150405") + strings.ToUpper(suffix), nil
}

func newRefundNo() (string, error) {
	suffix, err := randomDigitsHex(4)
	if err != nil {
		return "", err
	}
	return "RF" + time.Now().UTC().Format("20060102150405") + strings.ToUpper(suffix), nil
}

func truncatePaymentError(err error) string {
	if err == nil {
		return ""
	}
	text := err.Error()
	if len(text) > 400 {
		return text[:400]
	}
	return text
}

func (s *PaymentService) validateOnlinePayment(ctx context.Context, platform string) (*PaymentConfigView, error) {
	platform = strings.ToLower(strings.TrimSpace(platform))
	cfg, err := s.GetConfig(ctx)
	if err != nil {
		return nil, err
	}
	if !cfg.Enabled {
		return nil, ErrPaymentDisabled
	}
	if platform == "ios" && !cfg.IOSEnabled {
		return nil, ErrPaymentPlatformDisabled
	}
	if s.wechat == nil {
		return nil, ErrPaymentNotConfigured
	}
	return cfg, nil
}

func (s *PaymentService) CreateOrder(ctx context.Context, userID int64, productCode, platform string) (*PaymentOrderResult, error) {
	if s == nil || s.db == nil || userID <= 0 {
		return nil, ErrPaymentInvalid
	}
	productCode = strings.TrimSpace(productCode)
	platform = strings.ToLower(strings.TrimSpace(platform))
	if productCode == "" {
		return nil, fmt.Errorf("%w: product_code is required", ErrPaymentInvalid)
	}
	if _, err := s.validateOnlinePayment(ctx, platform); err != nil {
		return nil, err
	}
	product, err := scanPaymentProduct(userQ(ctx, s.db).QueryRowContext(ctx,
		`SELECT `+paymentProductColumns+` FROM public.payment_products WHERE code = $1 AND active = TRUE`, productCode))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrPaymentProductNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.createOrderForProduct(ctx, userID, *product, platform)
}

// CreateCustomPointsOrder creates a points order for an arbitrary whole-yuan
// amount using the configured points_per_yuan rate.
func (s *PaymentService) CreateCustomPointsOrder(ctx context.Context, userID int64, amountYuan int, platform string) (*PaymentOrderResult, error) {
	if s == nil || s.db == nil || userID <= 0 {
		return nil, ErrPaymentInvalid
	}
	if amountYuan < 1 || amountYuan > 100000 {
		return nil, fmt.Errorf("%w: custom_amount_yuan must be at least 1 yuan", ErrPaymentInvalid)
	}
	platform = strings.ToLower(strings.TrimSpace(platform))
	cfg, err := s.validateOnlinePayment(ctx, platform)
	if err != nil {
		return nil, err
	}
	rate := cfg.PointsPerYuan
	if rate <= 0 {
		rate = 10
	}
	points := amountYuan * rate
	if points <= 0 || points > 100_000_000 {
		return nil, fmt.Errorf("%w: custom points out of range", ErrPaymentInvalid)
	}
	product := PaymentProduct{
		Code:       "custom_points",
		Kind:       "points",
		Name:       fmt.Sprintf("自定义充值 %d 元", amountYuan),
		PriceCents: amountYuan * 100,
		Points:     points,
		Active:     true,
	}
	return s.createOrderForProduct(ctx, userID, product, platform)
}

func (s *PaymentService) createOrderForProduct(ctx context.Context, userID int64, product PaymentProduct, platform string) (*PaymentOrderResult, error) {
	var openID string
	err := userQ(ctx, s.db).QueryRowContext(ctx,
		`SELECT openid FROM public.user_identities
		 WHERE user_id = $1 AND provider = 'wechat' ORDER BY id ASC LIMIT 1`, userID,
	).Scan(&openID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && strings.TrimSpace(openID) == "") {
		return nil, ErrWechatIdentityRequired
	}
	if err != nil {
		return nil, err
	}
	orderNo, err := newOrderNo()
	if err != nil {
		return nil, err
	}
	now := nowISO()
	var orderID int64
	err = userQ(ctx, s.db).QueryRowContext(ctx,
		`INSERT INTO public.payment_orders
		 (order_no, user_id, product_code, product_kind, product_name, price_cents,
		  duration_days, points, plan_code, platform, status, created_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,'pending',$11,$11)
		 RETURNING id`,
		orderNo, userID, product.Code, product.Kind, product.Name, product.PriceCents,
		product.DurationDays, product.Points, product.PlanCode, platform, now,
	).Scan(&orderID)
	if err != nil {
		return nil, err
	}
	prepayID, err := s.wechat.CreateJSAPIOrder(ctx, WeChatPayOrderRequest{
		Description: "观澜-" + product.Name,
		OutTradeNo:  orderNo,
		TotalCents:  product.PriceCents,
		OpenID:      openID,
	})
	if err != nil {
		_, _ = userQ(ctx, s.db).ExecContext(ctx,
			`UPDATE public.payment_orders SET error=$2, updated_at=$3 WHERE id=$1`,
			orderID, truncatePaymentError(err), nowISO())
		return nil, fmt.Errorf("%w: %v", ErrPaymentProviderFailed, err)
	}
	if _, err := userQ(ctx, s.db).ExecContext(ctx,
		`UPDATE public.payment_orders SET prepay_id=$2, updated_at=$3 WHERE id=$1`,
		orderID, prepayID, nowISO()); err != nil {
		return nil, err
	}
	params, err := s.wechat.BuildPayParams(prepayID)
	if err != nil {
		_, _ = userQ(ctx, s.db).ExecContext(ctx,
			`UPDATE public.payment_orders SET error=$2, updated_at=$3 WHERE id=$1`,
			orderID, truncatePaymentError(err), nowISO())
		return nil, fmt.Errorf("%w: %v", ErrPaymentProviderFailed, err)
	}
	order, err := paymentOrderViewByID(ctx, userQ(ctx, s.db), orderID)
	if err != nil {
		return nil, err
	}
	return &PaymentOrderResult{Order: order, Payment: params}, nil
}

func (s *PaymentService) GetUserOrder(ctx context.Context, userID, orderID int64) (*PaymentOrder, error) {
	if s == nil || s.db == nil || userID <= 0 || orderID <= 0 {
		return nil, ErrPaymentNotFound
	}
	o, err := paymentOrderViewByID(ctx, userQ(ctx, s.db), orderID)
	if err != nil {
		return nil, err
	}
	if o.UserID != userID {
		return nil, ErrPaymentNotFound
	}
	return o, nil
}

func (s *PaymentService) ListUserOrders(ctx context.Context, userID int64, limit int) ([]PaymentOrder, error) {
	if s == nil || s.db == nil || userID <= 0 {
		return nil, ErrPaymentInvalid
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	rows, err := userQ(ctx, s.db).QueryContext(ctx,
		`SELECT `+paymentOrderViewColumns+` FROM public.payment_orders o
		 LEFT JOIN public.users u ON u.id = o.user_id
		 WHERE o.user_id = $1 ORDER BY o.id DESC LIMIT $2`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PaymentOrder{}
	for rows.Next() {
		o, serr := scanPaymentOrderView(rows)
		if serr != nil {
			return nil, serr
		}
		out = append(out, *o)
	}
	return out, rows.Err()
}

func (s *PaymentService) ListAdminOrders(ctx context.Context, filter PaymentOrderFilter) ([]PaymentOrder, error) {
	if s == nil || s.db == nil {
		return nil, ErrPaymentInvalid
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	status := strings.TrimSpace(filter.Status)
	switch status {
	case "", "pending", "paid", "delivered", "closed", "failed", "refunding", "refunded":
	default:
		return nil, fmt.Errorf("%w: invalid status filter", ErrPaymentInvalid)
	}
	query := strings.TrimSpace(filter.Query)
	rows, err := userQ(ctx, s.db).QueryContext(ctx,
		`SELECT `+paymentOrderViewColumns+` FROM public.payment_orders o
		 LEFT JOIN public.users u ON u.id = o.user_id
		 WHERE ($1 = '' OR o.status = $1)
		   AND ($2 = '' OR o.order_no ILIKE '%' || $2 || '%' OR u.username ILIKE '%' || $2 || '%'
		        OR u.name ILIKE '%' || $2 || '%' OR o.product_name ILIKE '%' || $2 || '%')
		 ORDER BY o.id DESC LIMIT $3`, status, query, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PaymentOrder{}
	for rows.Next() {
		o, serr := scanPaymentOrderView(rows)
		if serr != nil {
			return nil, serr
		}
		out = append(out, *o)
	}
	return out, rows.Err()
}

func (s *PaymentService) GetAdminOrder(ctx context.Context, id int64) (*PaymentOrder, error) {
	if s == nil || s.db == nil || id <= 0 {
		return nil, ErrPaymentNotFound
	}
	return paymentOrderViewByID(ctx, userQ(ctx, s.db), id)
}

func (s *PaymentService) updateOrderError(ctx context.Context, orderID int64, message string) {
	_, _ = userQ(ctx, s.db).ExecContext(ctx,
		`UPDATE public.payment_orders SET error=$2, updated_at=$3 WHERE id=$1`,
		orderID, message, nowISO())
}

func (s *PaymentService) applyTransactionSuccess(ctx context.Context, tr *WeChatPayTransaction) error {
	if s == nil || s.db == nil || tr == nil || strings.TrimSpace(tr.OutTradeNo) == "" {
		return ErrPaymentInvalid
	}
	if strings.TrimSpace(tr.TransactionID) == "" {
		return fmt.Errorf("%w: missing transaction_id", ErrPaymentInvalid)
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		order, err := paymentOrderBaseByNo(ctx, tx, tr.OutTradeNo, true)
		if err != nil {
			return err
		}
		if s.wechat != nil {
			if tr.AppID != s.wechat.AppID() || tr.MchID != s.wechat.MchID() {
				return ErrPaymentMismatch
			}
		}
		if tr.Amount.Total != order.PriceCents {
			return ErrPaymentMismatch
		}
		if order.Status == "delivered" || order.Status == "refunding" || order.Status == "refunded" {
			return nil
		}
		if order.Status == "closed" {
			return fmt.Errorf("%w: order is closed", ErrPaymentOrderState)
		}
		now := nowISO()
		if _, err := tx.ExecContext(ctx,
			`UPDATE public.payment_orders
			 SET status='paid', transaction_id=$2, paid_at=$3, error='', updated_at=$3
			 WHERE id=$1`, order.ID, tr.TransactionID, now); err != nil {
			return err
		}
		switch order.ProductKind {
		case "membership":
			if s.membership == nil {
				return ErrPaymentInvalid
			}
			if _, _, err := s.membership.grantMembershipTx(ctx, tx, 0, order.UserID,
				order.PlanCode, order.DurationDays, true, "微信支付订单 "+order.OrderNo, "order"); err != nil {
				return err
			}
		case "points":
			if s.membership == nil {
				return ErrPaymentInvalid
			}
			if _, err := s.membership.addPointsTx(ctx, tx, order.UserID, order.Points,
				"order_delivery", "payment_order", order.OrderNo,
				"购买积分包："+order.ProductName, "order:"+order.OrderNo, 0); err != nil {
				return err
			}
		default:
			return ErrPaymentInvalid
		}
		_, err = tx.ExecContext(ctx,
			`UPDATE public.payment_orders SET status='delivered', delivered_at=$2, updated_at=$2 WHERE id=$1`,
			order.ID, now)
		return err
	})
}

func (s *PaymentService) HandleNotify(ctx context.Context, headers http.Header, body []byte) error {
	if s == nil || s.db == nil {
		return ErrPaymentNotConfigured
	}
	if s.wechat == nil {
		return ErrPaymentNotConfigured
	}
	notif, err := s.wechat.ParseNotify(headers, body)
	if err != nil {
		return err
	}
	if notif == nil {
		return ErrPaymentInvalid
	}
	if notif.Transaction != nil {
		if strings.ToUpper(notif.Transaction.TradeState) != "SUCCESS" {
			return nil
		}
		return s.applyTransactionSuccess(ctx, notif.Transaction)
	}
	if notif.Refund != nil {
		return s.applyRefundNotification(ctx, notif.Refund)
	}
	return nil
}

func mapRefundStatus(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "SUCCESS":
		return "success"
	case "CLOSED", "ABNORMAL", "FAILED", "FAIL":
		return "failed"
	default:
		return "processing"
	}
}

func (s *PaymentService) applyRefundNotification(ctx context.Context, refund *WeChatPayRefund) error {
	if refund == nil || strings.TrimSpace(refund.OutRefundNo) == "" {
		return ErrPaymentInvalid
	}
	return s.applyRefundStatus(ctx, refund.OutRefundNo, mapRefundStatus(refund.Status), refund.RefundID, "")
}

func (s *PaymentService) applyRefundStatus(ctx context.Context, outRefundNo, status, refundID, errorText string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		var id, orderID int64
		var amount int
		err := tx.QueryRowContext(ctx,
			`SELECT id, order_id, amount_cents FROM public.payment_refunds
			 WHERE out_refund_no = $1 FOR UPDATE`, outRefundNo,
		).Scan(&id, &orderID, &amount)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrPaymentNotFound
		}
		if err != nil {
			return err
		}
		now := nowISO()
		switch status {
		case "success":
			if _, err := tx.ExecContext(ctx,
				`UPDATE public.payment_refunds
				 SET status='success', refund_id=$2, error='', updated_at=$3 WHERE id=$1`,
				id, refundID, now); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx,
				`UPDATE public.payment_orders
				 SET status='refunded', refund_id=$2, refund_status='success', refunded_at=$3,
				     error='', updated_at=$3 WHERE id=$1`, orderID, refundID, now)
			return err
		case "failed":
			if _, err := tx.ExecContext(ctx,
				`UPDATE public.payment_refunds
				 SET status='failed', refund_id=$2, error=$3, updated_at=$4 WHERE id=$1`,
				id, refundID, errorText, now); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx,
				`UPDATE public.payment_orders
				 SET status='delivered', refund_id=$2, refund_status='failed', error=$3, updated_at=$4
				 WHERE id=$1`, orderID, refundID, errorText, now)
			return err
		default:
			if _, err := tx.ExecContext(ctx,
				`UPDATE public.payment_refunds
				 SET status='processing', refund_id=$2, updated_at=$3 WHERE id=$1`,
				id, refundID, now); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx,
				`UPDATE public.payment_orders
				 SET status='refunding', refund_id=$2, refund_status='processing', updated_at=$3
				 WHERE id=$1`, orderID, refundID, now)
			return err
		}
	})
}

func (s *PaymentService) RefundOrder(ctx context.Context, actorID, orderID int64, reason string) (*PaymentOrder, error) {
	if s == nil || s.db == nil || orderID <= 0 {
		return nil, ErrPaymentNotFound
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, fmt.Errorf("%w: reason is required", ErrPaymentInvalid)
	}
	if s.wechat == nil {
		return nil, ErrPaymentNotConfigured
	}
	order, err := paymentOrderViewByID(ctx, userQ(ctx, s.db), orderID)
	if err != nil {
		return nil, err
	}
	if order.Status != "delivered" {
		return nil, ErrPaymentOrderState
	}
	outRefundNo, err := newRefundNo()
	if err != nil {
		return nil, err
	}
	now := nowISO()
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		cur, err := paymentOrderBaseByID(ctx, tx, orderID, true)
		if err != nil {
			return err
		}
		if cur.Status != "delivered" {
			return ErrPaymentOrderState
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO public.payment_refunds
			 (order_id, out_refund_no, amount_cents, status, reason, created_by, created_at, updated_at)
			 VALUES ($1,$2,$3,'processing',$4,$5,$6,$6)`,
			orderID, outRefundNo, cur.PriceCents, reason, actorID, now); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx,
			`UPDATE public.payment_orders
			 SET status='refunding', refund_no=$2, refund_id='', refund_amount_cents=$3,
			     refund_reason=$4, refund_status='processing', refunded_at='', error='', updated_at=$5
			 WHERE id=$1`, orderID, outRefundNo, cur.PriceCents, reason, now)
		return err
	})
	if err != nil {
		return nil, err
	}
	res, rerr := s.wechat.Refund(ctx, WeChatPayRefundRequest{
		OutTradeNo: order.OrderNo, OutRefundNo: outRefundNo,
		Reason: reason, RefundCents: order.PriceCents, TotalCents: order.PriceCents,
	})
	if rerr != nil {
		_ = s.applyRefundStatus(ctx, outRefundNo, "failed", "", truncatePaymentError(rerr))
		updated, _ := paymentOrderViewByID(ctx, userQ(ctx, s.db), orderID)
		if updated != nil {
			return updated, fmt.Errorf("%w: %v", ErrPaymentProviderFailed, rerr)
		}
		return nil, fmt.Errorf("%w: %v", ErrPaymentProviderFailed, rerr)
	}
	status := mapRefundStatus(res.Status)
	if err := s.applyRefundStatus(ctx, outRefundNo, status, res.RefundID, ""); err != nil {
		return nil, err
	}
	return paymentOrderViewByID(ctx, userQ(ctx, s.db), orderID)
}

func (s *PaymentService) closeOrder(ctx context.Context, orderID int64, userID int64, allowAdmin bool) (*PaymentOrder, error) {
	if s == nil || s.db == nil || orderID <= 0 {
		return nil, ErrPaymentNotFound
	}
	order, err := paymentOrderViewByID(ctx, userQ(ctx, s.db), orderID)
	if err != nil {
		return nil, err
	}
	if !allowAdmin && order.UserID != userID {
		return nil, ErrPaymentNotFound
	}
	if order.Status != "pending" && order.Status != "failed" {
		return nil, ErrPaymentOrderState
	}
	if s.wechat != nil {
		if err := s.wechat.CloseOrder(ctx, order.OrderNo); err != nil {
			var payErr *WeChatPayError
			if !(errors.As(err, &payErr) && payErr.Code == "ORDERNOTEXIST") {
				return nil, fmt.Errorf("%w: %v", ErrPaymentProviderFailed, err)
			}
		}
	}
	now := nowISO()
	if _, err := userQ(ctx, s.db).ExecContext(ctx,
		`UPDATE public.payment_orders SET status='closed', closed_at=$2, updated_at=$2
		 WHERE id=$1 AND status IN ('pending','failed')`, orderID, now); err != nil {
		return nil, err
	}
	return paymentOrderViewByID(ctx, userQ(ctx, s.db), orderID)
}

func (s *PaymentService) CloseUserOrder(ctx context.Context, userID, orderID int64) (*PaymentOrder, error) {
	return s.closeOrder(ctx, orderID, userID, false)
}

func (s *PaymentService) CloseAdminOrder(ctx context.Context, orderID int64, actorID int64) (*PaymentOrder, error) {
	_ = actorID
	return s.closeOrder(ctx, orderID, 0, true)
}

func (s *PaymentService) SyncOrder(ctx context.Context, orderID int64) (*PaymentOrder, error) {
	if s == nil || s.db == nil || orderID <= 0 {
		return nil, ErrPaymentNotFound
	}
	if s.wechat == nil {
		return nil, ErrPaymentNotConfigured
	}
	order, err := paymentOrderViewByID(ctx, userQ(ctx, s.db), orderID)
	if err != nil {
		return nil, err
	}
	if order.Status == "refunding" && order.RefundNo != "" {
		ref, qerr := s.wechat.QueryRefund(ctx, order.RefundNo)
		if qerr != nil {
			return nil, fmt.Errorf("%w: %v", ErrPaymentProviderFailed, qerr)
		}
		if err := s.applyRefundStatus(ctx, order.RefundNo, mapRefundStatus(ref.Status), ref.RefundID, ""); err != nil {
			return nil, err
		}
		return paymentOrderViewByID(ctx, userQ(ctx, s.db), orderID)
	}
	if order.Status != "pending" && order.Status != "failed" && order.Status != "paid" {
		return order, nil
	}
	tr, qerr := s.wechat.QueryOrder(ctx, order.OrderNo)
	if qerr != nil {
		var payErr *WeChatPayError
		if errors.As(qerr, &payErr) && payErr.Code == "ORDERNOTEXIST" {
			now := nowISO()
			_, _ = userQ(ctx, s.db).ExecContext(ctx,
				`UPDATE public.payment_orders SET status='failed', error=$2, updated_at=$3
				 WHERE id=$1 AND status IN ('pending','failed')`, orderID, "微信支付订单不存在", now)
			return paymentOrderViewByID(ctx, userQ(ctx, s.db), orderID)
		}
		return nil, fmt.Errorf("%w: %v", ErrPaymentProviderFailed, qerr)
	}
	switch strings.ToUpper(strings.TrimSpace(tr.TradeState)) {
	case "SUCCESS":
		if err := s.applyTransactionSuccess(ctx, tr); err != nil {
			return nil, err
		}
	case "CLOSED", "REVOKED":
		now := nowISO()
		_, _ = userQ(ctx, s.db).ExecContext(ctx,
			`UPDATE public.payment_orders SET status='closed', closed_at=$2, updated_at=$2
			 WHERE id=$1 AND status IN ('pending','failed','paid')`, orderID, now)
	case "PAYERROR":
		now := nowISO()
		_, _ = userQ(ctx, s.db).ExecContext(ctx,
			`UPDATE public.payment_orders SET status='failed', error=$2, updated_at=$3
			 WHERE id=$1 AND status IN ('pending','failed')`, orderID, "微信支付失败", now)
	}
	return paymentOrderViewByID(ctx, userQ(ctx, s.db), orderID)
}

const redemptionColumns = `id, code, kind, plan_code, duration_days, points, status, batch_no, note,
	expires_at, created_by, created_at, used_by, used_at, disabled_at`

func scanRedemptionCode(scanner interface{ Scan(...any) error }) (*RedemptionCode, error) {
	var c RedemptionCode
	if err := scanner.Scan(&c.ID, &c.Code, &c.Kind, &c.PlanCode, &c.DurationDays, &c.Points,
		&c.Status, &c.BatchNo, &c.Note, &c.ExpiresAt, &c.CreatedBy, &c.CreatedAt,
		&c.UsedBy, &c.UsedAt, &c.DisabledAt); err != nil {
		return nil, err
	}
	return &c, nil
}

const redemptionAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func randomRedemptionCode() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	out := make([]byte, 0, 19)
	for i, b := range buf {
		if i > 0 && i%4 == 0 {
			out = append(out, '-')
		}
		out = append(out, redemptionAlphabet[int(b)%len(redemptionAlphabet)])
	}
	return string(out), nil
}

func normalizeRedemptionCode(raw string) string {
	value := strings.ToUpper(strings.TrimSpace(raw))
	value = strings.ReplaceAll(value, " ", "")
	value = strings.ReplaceAll(value, "_", "-")
	return value
}

func normalizeExpiresAt(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", nil
	}
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return t.UTC().Format(time.RFC3339), nil
	}
	day, err := time.ParseInLocation("2006-01-02", value, marketLocation)
	if err != nil {
		return "", fmt.Errorf("%w: expires_at must be YYYY-MM-DD or RFC3339", ErrPaymentInvalid)
	}
	day = day.Add(24*time.Hour - time.Second)
	return day.UTC().Format(time.RFC3339), nil
}

func (s *PaymentService) GenerateRedemptionCodes(ctx context.Context, actorID int64, req RedemptionBatchRequest) ([]RedemptionCode, error) {
	if s == nil || s.db == nil {
		return nil, ErrPaymentInvalid
	}
	kind := strings.TrimSpace(req.Kind)
	planCode := strings.TrimSpace(req.PlanCode)
	note := strings.TrimSpace(req.Note)
	if req.Count <= 0 || req.Count > 200 {
		return nil, fmt.Errorf("%w: count must be 1..200", ErrPaymentInvalid)
	}
	expiresAt, err := normalizeExpiresAt(req.ExpiresAt)
	if err != nil {
		return nil, err
	}
	if expiresAt != "" {
		if exp, _ := parseRFC3339(expiresAt); !time.Now().Before(exp) {
			return nil, fmt.Errorf("%w: expires_at must be in the future", ErrPaymentInvalid)
		}
	}
	switch kind {
	case "membership":
		if planCode == "" || req.DurationDays <= 0 || req.DurationDays > 3650 || req.Points != 0 {
			return nil, fmt.Errorf("%w: invalid membership redemption code", ErrPaymentInvalid)
		}
		var isPaid bool
		err := userQ(ctx, s.db).QueryRowContext(ctx,
			`SELECT is_paid FROM public.membership_plans WHERE code = $1`, planCode).Scan(&isPaid)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && !isPaid) {
			return nil, fmt.Errorf("%w: plan_code must be a paid plan", ErrPaymentInvalid)
		}
		if err != nil {
			return nil, err
		}
	case "points":
		if req.Points <= 0 || req.Points > 10_000_000 || planCode != "" || req.DurationDays != 0 {
			return nil, fmt.Errorf("%w: invalid points redemption code", ErrPaymentInvalid)
		}
	default:
		return nil, fmt.Errorf("%w: kind must be membership or points", ErrPaymentInvalid)
	}
	batchNo := strings.TrimSpace(req.BatchNo)
	if batchNo == "" {
		suffix, _ := randomDigitsHex(2)
		batchNo = "B" + time.Now().UTC().Format("20060102150405") + strings.ToUpper(suffix)
	}
	now := nowISO()
	created := make([]RedemptionCode, 0, req.Count)
	for i := 0; i < req.Count; i++ {
		var code RedemptionCode
		var inserted bool
		for attempt := 0; attempt < 5 && !inserted; attempt++ {
			raw, rerr := randomRedemptionCode()
			if rerr != nil {
				return nil, rerr
			}
			row := userQ(ctx, s.db).QueryRowContext(ctx,
				`INSERT INTO public.redemption_codes
				 (code, kind, plan_code, duration_days, points, status, batch_no, note,
				  expires_at, created_by, created_at)
				 VALUES ($1,$2,$3,$4,$5,'unused',$6,$7,$8,$9,$10)
				 ON CONFLICT (code) DO NOTHING
				 RETURNING `+redemptionColumns,
				raw, kind, planCode, req.DurationDays, req.Points, batchNo, note,
				expiresAt, actorID, now)
			item, serr := scanRedemptionCode(row)
			if errors.Is(serr, sql.ErrNoRows) {
				continue
			}
			if serr != nil {
				return nil, serr
			}
			code = *item
			inserted = true
		}
		if !inserted {
			return nil, fmt.Errorf("%w: could not allocate unique redemption code", ErrPaymentInvalid)
		}
		created = append(created, code)
	}
	return created, nil
}

func (s *PaymentService) ListRedemptionCodes(ctx context.Context, filter RedemptionCodeFilter) ([]RedemptionCode, error) {
	if s == nil || s.db == nil {
		return nil, ErrPaymentInvalid
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	status := strings.TrimSpace(filter.Status)
	kind := strings.TrimSpace(filter.Kind)
	if status != "" && status != "unused" && status != "used" && status != "disabled" {
		return nil, fmt.Errorf("%w: invalid status filter", ErrPaymentInvalid)
	}
	if kind != "" && kind != "membership" && kind != "points" {
		return nil, fmt.Errorf("%w: invalid kind filter", ErrPaymentInvalid)
	}
	rows, err := userQ(ctx, s.db).QueryContext(ctx,
		`SELECT `+redemptionColumns+` FROM public.redemption_codes
		 WHERE ($1 = '' OR status = $1)
		   AND ($2 = '' OR kind = $2)
		   AND ($3 = '' OR batch_no = $3)
		   AND ($4 = '' OR code ILIKE '%' || $4 || '%' OR batch_no ILIKE '%' || $4 || '%' OR note ILIKE '%' || $4 || '%')
		 ORDER BY id DESC LIMIT $5`,
		status, kind, strings.TrimSpace(filter.BatchNo), strings.TrimSpace(filter.Query), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RedemptionCode{}
	for rows.Next() {
		item, serr := scanRedemptionCode(rows)
		if serr != nil {
			return nil, serr
		}
		out = append(out, *item)
	}
	return out, rows.Err()
}

func (s *PaymentService) DisableRedemptionCode(ctx context.Context, id int64) (*RedemptionCode, error) {
	if s == nil || s.db == nil || id <= 0 {
		return nil, ErrPaymentNotFound
	}
	now := nowISO()
	item, err := scanRedemptionCode(userQ(ctx, s.db).QueryRowContext(ctx,
		`UPDATE public.redemption_codes SET status='disabled', disabled_at=$2, updated_at=$2
		 WHERE id=$1 AND status='unused' RETURNING `+redemptionColumns, id, now))
	if errors.Is(err, sql.ErrNoRows) {
		var exists int
		e := userQ(ctx, s.db).QueryRowContext(ctx,
			`SELECT 1 FROM public.redemption_codes WHERE id=$1`, id).Scan(&exists)
		if errors.Is(e, sql.ErrNoRows) {
			return nil, ErrPaymentNotFound
		}
		if e != nil {
			return nil, e
		}
		return nil, ErrPaymentOrderState
	}
	return item, err
}

func (s *PaymentService) RedeemCode(ctx context.Context, userID int64, rawCode string) (*RedeemResult, error) {
	if s == nil || s.db == nil || s.membership == nil || userID <= 0 {
		return nil, ErrRedemptionInvalid
	}
	code := normalizeRedemptionCode(rawCode)
	if code == "" {
		return nil, fmt.Errorf("%w: code is required", ErrRedemptionInvalid)
	}
	var result RedeemResult
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		item, err := scanRedemptionCode(tx.QueryRowContext(ctx,
			`SELECT `+redemptionColumns+` FROM public.redemption_codes
			 WHERE code = $1 FOR UPDATE`, code))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrRedemptionInvalid
		}
		if err != nil {
			return err
		}
		if item.Status != "unused" {
			return fmt.Errorf("%w: code has already been used or disabled", ErrRedemptionInvalid)
		}
		nowTime := time.Now()
		if item.ExpiresAt != "" {
			exp, ok := parseRFC3339(item.ExpiresAt)
			if !ok || !nowTime.Before(exp) {
				return ErrRedemptionExpired
			}
		}
		now := nowTime.UTC().Format(time.RFC3339)
		if _, err := tx.ExecContext(ctx,
			`UPDATE public.redemption_codes SET status='used', used_by=$2, used_at=$3
			 WHERE id=$1 AND status='unused'`, item.ID, userID, now); err != nil {
			return err
		}
		result.Kind = item.Kind
		result.BatchNo = item.BatchNo
		result.Note = item.Note
		switch item.Kind {
		case "membership":
			_, _, gerr := s.membership.grantMembershipTx(ctx, tx, 0, userID,
				item.PlanCode, item.DurationDays, true, "兑换码核销", "redeem")
			if gerr != nil {
				return gerr
			}
		case "points":
			balance, aerr := s.membership.addPointsTx(ctx, tx, userID, item.Points,
				"redeem", "redemption_code", strconv.FormatInt(item.ID, 10),
				"兑换码兑换积分", "redeem:"+strconv.FormatInt(item.ID, 10), 0)
			if aerr != nil {
				return aerr
			}
			result.PointsBalance = &balance
		default:
			return ErrRedemptionInvalid
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if result.Kind == "membership" {
		access, rerr := s.membership.resolve(ctx, userID)
		if rerr != nil {
			return nil, rerr
		}
		result.Membership = &access.Status
	}
	return &result, nil
}
