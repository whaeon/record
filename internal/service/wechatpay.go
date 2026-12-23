package service

import (
	"bytes"
	"context"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	defaultWeChatPayAPIBase   = "https://api.mch.weixin.qq.com"
	defaultWeChatPayNotifyURL = "https://ceyan.ccwu.cc/api/payments/wechat/notify"
)

var (
	ErrWeChatPaySignature = errors.New("wechat pay signature verification failed")
	ErrWeChatPayResponse  = errors.New("wechat pay request failed")
)

type WeChatPayError struct {
	Status  int
	Code    string
	Message string
}

func (e *WeChatPayError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("wechat pay %s (http %d): %s", e.Code, e.Status, e.Message)
	}
	return fmt.Sprintf("wechat pay http %d: %s", e.Status, e.Message)
}

type WeChatPayConfig struct {
	AppID             string
	MchID             string
	APIV3Key          string
	CertSerialNo      string
	PrivateKeyPEM     string
	PlatformCertPEM   string
	PlatformPublicKey string
	NotifyURL         string
	APIBase           string
	HTTPClient        *http.Client
	Now               func() time.Time
}

type WeChatPayAmount struct {
	Total      int    `json:"total"`
	PayerTotal int    `json:"payer_total"`
	Currency   string `json:"currency"`
	Refund     int    `json:"refund"`
}

type WeChatPayTransaction struct {
	AppID         string          `json:"appid"`
	MchID         string          `json:"mchid"`
	OutTradeNo    string          `json:"out_trade_no"`
	TransactionID string          `json:"transaction_id"`
	TradeState    string          `json:"trade_state"`
	Amount        WeChatPayAmount `json:"amount"`
	SuccessTime   string          `json:"success_time"`
}

type WeChatPayParams struct {
	TimeStamp string `json:"timeStamp"`
	NonceStr  string `json:"nonceStr"`
	Package   string `json:"package"`
	SignType  string `json:"signType"`
	PaySign   string `json:"paySign"`
}

type WeChatPayOrderRequest struct {
	Description string
	OutTradeNo  string
	TotalCents  int
	OpenID      string
}

type WeChatPayRefundRequest struct {
	OutTradeNo  string
	OutRefundNo string
	Reason      string
	RefundCents int
	TotalCents  int
}

type WeChatPayRefund struct {
	RefundID    string          `json:"refund_id"`
	OutRefundNo string          `json:"out_refund_no"`
	OutTradeNo  string          `json:"out_trade_no"`
	Status      string          `json:"status"`
	Amount      WeChatPayAmount `json:"amount"`
	SuccessTime string          `json:"success_time"`
}

type WeChatPayNotification struct {
	EventType   string
	Transaction *WeChatPayTransaction
	Refund      *WeChatPayRefund
}

// WeChatPayer is the payment provider boundary used by PaymentService.
type WeChatPayer interface {
	AppID() string
	MchID() string
	CreateJSAPIOrder(ctx context.Context, req WeChatPayOrderRequest) (string, error)
	BuildPayParams(prepayID string) (*WeChatPayParams, error)
	QueryOrder(ctx context.Context, outTradeNo string) (*WeChatPayTransaction, error)
	CloseOrder(ctx context.Context, outTradeNo string) error
	Refund(ctx context.Context, req WeChatPayRefundRequest) (*WeChatPayRefund, error)
	QueryRefund(ctx context.Context, outRefundNo string) (*WeChatPayRefund, error)
	ParseNotify(headers http.Header, body []byte) (*WeChatPayNotification, error)
}

type WeChatPayClient struct {
	cfg        WeChatPayConfig
	privateKey *rsa.PrivateKey
	verifyKey  *rsa.PublicKey
	httpClient *http.Client
	now        func() time.Time
}

func normalizePEM(raw string) ([]byte, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return nil, errors.New("empty pem value")
	}
	if strings.Contains(value, "-----BEGIN") {
		value = strings.ReplaceAll(value, `\n`, "\n")
		return []byte(value), nil
	}
	if strings.HasPrefix(value, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			value = home + value[1:]
		}
	}
	data, err := os.ReadFile(value)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func parseRSAPrivateKeyPEM(raw string) (*rsa.PrivateKey, error) {
	data, err := normalizePEM(raw)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("invalid private key pem")
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse private key: %w", err)
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("private key is not RSA")
	}
	return key, nil
}

func parseRSAPublicKeyPEM(raw string) (*rsa.PublicKey, error) {
	data, err := normalizePEM(raw)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("invalid public key pem")
	}
	if block.Type == "CERTIFICATE" {
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parse platform certificate: %w", err)
		}
		key, ok := cert.PublicKey.(*rsa.PublicKey)
		if !ok {
			return nil, errors.New("platform certificate does not carry an RSA public key")
		}
		return key, nil
	}
	if key, err := x509.ParsePKCS1PublicKey(block.Bytes); err == nil {
		return key, nil
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse public key: %w", err)
	}
	key, ok := parsed.(*rsa.PublicKey)
	if !ok {
		return nil, errors.New("public key is not RSA")
	}
	return key, nil
}

func NewWeChatPayClient(cfg WeChatPayConfig) (*WeChatPayClient, error) {
	cfg.AppID = strings.TrimSpace(cfg.AppID)
	cfg.MchID = strings.TrimSpace(cfg.MchID)
	cfg.CertSerialNo = strings.TrimSpace(cfg.CertSerialNo)
	cfg.NotifyURL = strings.TrimSpace(cfg.NotifyURL)
	if cfg.APIBase == "" {
		cfg.APIBase = defaultWeChatPayAPIBase
	}
	cfg.APIBase = strings.TrimRight(cfg.APIBase, "/")
	if cfg.NotifyURL == "" {
		cfg.NotifyURL = defaultWeChatPayNotifyURL
	}
	if cfg.AppID == "" || cfg.MchID == "" || cfg.APIV3Key == "" || cfg.CertSerialNo == "" ||
		strings.TrimSpace(cfg.PrivateKeyPEM) == "" {
		return nil, errors.New("wechat pay configuration is incomplete")
	}
	if len(cfg.APIV3Key) != 32 {
		return nil, errors.New("WECHAT_PAY_API_V3_KEY must be 32 bytes")
	}
	priv, err := parseRSAPrivateKeyPEM(cfg.PrivateKeyPEM)
	if err != nil {
		return nil, err
	}
	verifyRaw := strings.TrimSpace(cfg.PlatformPublicKey)
	if verifyRaw == "" {
		verifyRaw = strings.TrimSpace(cfg.PlatformCertPEM)
	}
	if verifyRaw == "" {
		return nil, errors.New("wechat pay platform public key or certificate is required")
	}
	pub, err := parseRSAPublicKeyPEM(verifyRaw)
	if err != nil {
		return nil, err
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	return &WeChatPayClient{cfg: cfg, privateKey: priv, verifyKey: pub, httpClient: client, now: now}, nil
}

// NewWeChatPayClientFromEnv returns (nil, nil) when required credentials are
// not configured, so local/test servers can still run with payment disabled.
func NewWeChatPayClientFromEnv() (*WeChatPayClient, error) {
	appID := firstNonEmpty(os.Getenv("WECHAT_APPID"), os.Getenv("WECHAT_PAY_APPID"))
	mchID := strings.TrimSpace(os.Getenv("WECHAT_PAY_MCH_ID"))
	apiV3 := os.Getenv("WECHAT_PAY_API_V3_KEY")
	serial := strings.TrimSpace(os.Getenv("WECHAT_PAY_CERT_SERIAL_NO"))
	privateKey := os.Getenv("WECHAT_PAY_PRIVATE_KEY")
	platformPub := os.Getenv("WECHAT_PAY_PLATFORM_PUBLIC_KEY")
	platformCert := os.Getenv("WECHAT_PAY_PLATFORM_CERT")
	if strings.TrimSpace(appID) == "" || mchID == "" || apiV3 == "" || serial == "" || strings.TrimSpace(privateKey) == "" ||
		(strings.TrimSpace(platformPub) == "" && strings.TrimSpace(platformCert) == "") {
		return nil, nil
	}
	notify := strings.TrimSpace(os.Getenv("WECHAT_PAY_NOTIFY_URL"))
	if notify == "" {
		notify = defaultWeChatPayNotifyURL
	}
	return NewWeChatPayClient(WeChatPayConfig{
		AppID:             appID,
		MchID:             mchID,
		APIV3Key:          apiV3,
		CertSerialNo:      serial,
		PrivateKeyPEM:     privateKey,
		PlatformCertPEM:   platformCert,
		PlatformPublicKey: platformPub,
		NotifyURL:         notify,
		APIBase:           os.Getenv("WECHAT_PAY_API_BASE"),
	})
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func (c *WeChatPayClient) AppID() string { return c.cfg.AppID }
func (c *WeChatPayClient) MchID() string { return c.cfg.MchID }

func randomNonce() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func (c *WeChatPayClient) sign(message string) (string, error) {
	digest := sha256.Sum256([]byte(message))
	sig, err := rsa.SignPKCS1v15(rand.Reader, c.privateKey, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(sig), nil
}

func (c *WeChatPayClient) authorization(method, requestPath string, body []byte) (string, error) {
	ts := strconv.FormatInt(c.now().Unix(), 10)
	nonce, err := randomNonce()
	if err != nil {
		return "", err
	}
	message := method + "\n" + requestPath + "\n" + ts + "\n" + nonce + "\n" + string(body) + "\n"
	sig, err := c.sign(message)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`WECHATPAY2-SHA256-RSA2048 mchid="%s",nonce_str="%s",signature="%s",timestamp="%s",serial_no="%s"`,
		c.cfg.MchID, nonce, sig, ts, c.cfg.CertSerialNo), nil
}

func (c *WeChatPayClient) doRequest(ctx context.Context, method, requestPath string, body []byte, out any) error {
	auth, err := c.authorization(method, requestPath, body)
	if err != nil {
		return err
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.cfg.APIBase+requestPath, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "guanlan-record/1.0")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var payload struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &payload)
		message := payload.Message
		if message == "" {
			message = strings.TrimSpace(string(raw))
		}
		return &WeChatPayError{Status: resp.StatusCode, Code: payload.Code, Message: message}
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("%w: decode response: %v", ErrWeChatPayResponse, err)
		}
	}
	return nil
}

func (c *WeChatPayClient) CreateJSAPIOrder(ctx context.Context, req WeChatPayOrderRequest) (string, error) {
	payload := map[string]any{
		"appid":        c.cfg.AppID,
		"mchid":        c.cfg.MchID,
		"description":  req.Description,
		"out_trade_no": req.OutTradeNo,
		"notify_url":   c.cfg.NotifyURL,
		"amount":       map[string]any{"total": req.TotalCents, "currency": "CNY"},
		"payer":        map[string]any{"openid": req.OpenID},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	var out struct {
		PrepayID string `json:"prepay_id"`
	}
	if err := c.doRequest(ctx, http.MethodPost, "/v3/pay/transactions/jsapi", body, &out); err != nil {
		return "", err
	}
	if out.PrepayID == "" {
		return "", fmt.Errorf("%w: missing prepay_id", ErrWeChatPayResponse)
	}
	return out.PrepayID, nil
}

func (c *WeChatPayClient) BuildPayParams(prepayID string) (*WeChatPayParams, error) {
	nonce, err := randomNonce()
	if err != nil {
		return nil, err
	}
	ts := strconv.FormatInt(c.now().Unix(), 10)
	pkg := "prepay_id=" + prepayID
	message := c.cfg.AppID + "\n" + ts + "\n" + nonce + "\n" + pkg + "\n"
	sig, err := c.sign(message)
	if err != nil {
		return nil, err
	}
	return &WeChatPayParams{TimeStamp: ts, NonceStr: nonce, Package: pkg, SignType: "RSA", PaySign: sig}, nil
}

func (c *WeChatPayClient) QueryOrder(ctx context.Context, outTradeNo string) (*WeChatPayTransaction, error) {
	path := "/v3/pay/transactions/out-trade-no/" + url.PathEscape(outTradeNo) + "?mchid=" + url.QueryEscape(c.cfg.MchID)
	var out WeChatPayTransaction
	if err := c.doRequest(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *WeChatPayClient) CloseOrder(ctx context.Context, outTradeNo string) error {
	body, err := json.Marshal(map[string]string{"mchid": c.cfg.MchID})
	if err != nil {
		return err
	}
	path := "/v3/pay/transactions/out-trade-no/" + url.PathEscape(outTradeNo) + "/close"
	return c.doRequest(ctx, http.MethodPost, path, body, nil)
}

func (c *WeChatPayClient) Refund(ctx context.Context, req WeChatPayRefundRequest) (*WeChatPayRefund, error) {
	payload := map[string]any{
		"out_trade_no":  req.OutTradeNo,
		"out_refund_no": req.OutRefundNo,
		"amount":        map[string]any{"refund": req.RefundCents, "total": req.TotalCents, "currency": "CNY"},
	}
	if strings.TrimSpace(req.Reason) != "" {
		payload["reason"] = req.Reason
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	var out WeChatPayRefund
	if err := c.doRequest(ctx, http.MethodPost, "/v3/refund/domestic/refunds", body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *WeChatPayClient) QueryRefund(ctx context.Context, outRefundNo string) (*WeChatPayRefund, error) {
	path := "/v3/refund/domestic/refunds/" + url.PathEscape(outRefundNo)
	var out WeChatPayRefund
	if err := c.doRequest(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *WeChatPayClient) ParseNotify(headers http.Header, body []byte) (*WeChatPayNotification, error) {
	ts := strings.TrimSpace(headers.Get("Wechatpay-Timestamp"))
	nonce := strings.TrimSpace(headers.Get("Wechatpay-Nonce"))
	signature := strings.TrimSpace(headers.Get("Wechatpay-Signature"))
	if ts == "" || nonce == "" || signature == "" {
		return nil, fmt.Errorf("%w: missing signature headers", ErrWeChatPaySignature)
	}
	tsUnix, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid timestamp", ErrWeChatPaySignature)
	}
	delta := c.now().Unix() - tsUnix
	if delta < 0 {
		delta = -delta
	}
	if delta > 300 {
		return nil, fmt.Errorf("%w: timestamp outside allowed window", ErrWeChatPaySignature)
	}
	sigBytes, err := base64.StdEncoding.DecodeString(signature)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid base64 signature", ErrWeChatPaySignature)
	}
	digest := sha256.Sum256([]byte(ts + "\n" + nonce + "\n" + string(body) + "\n"))
	if err := rsa.VerifyPKCS1v15(c.verifyKey, crypto.SHA256, digest[:], sigBytes); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrWeChatPaySignature, err)
	}
	var envelope struct {
		EventType string `json:"event_type"`
		Resource  *struct {
			Algorithm      string `json:"algorithm"`
			Ciphertext     string `json:"ciphertext"`
			Nonce          string `json:"nonce"`
			AssociatedData string `json:"associated_data"`
		} `json:"resource"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("%w: invalid notification json", ErrWeChatPaySignature)
	}
	notif := &WeChatPayNotification{EventType: strings.TrimSpace(envelope.EventType)}
	if envelope.Resource == nil || strings.TrimSpace(envelope.Resource.Ciphertext) == "" {
		return notif, nil
	}
	if envelope.Resource.Algorithm != "" && envelope.Resource.Algorithm != "AEAD_AES_256_GCM" {
		return nil, fmt.Errorf("%w: unsupported resource algorithm", ErrWeChatPaySignature)
	}
	cipherBytes, err := base64.StdEncoding.DecodeString(envelope.Resource.Ciphertext)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid ciphertext", ErrWeChatPaySignature)
	}
	block, err := aes.NewCipher([]byte(c.cfg.APIV3Key))
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	plain, err := gcm.Open(nil, []byte(envelope.Resource.Nonce), cipherBytes, []byte(envelope.Resource.AssociatedData))
	if err != nil {
		return nil, fmt.Errorf("%w: decrypt resource failed", ErrWeChatPaySignature)
	}
	if strings.HasPrefix(notif.EventType, "TRANSACTION.") {
		var tx WeChatPayTransaction
		if err := json.Unmarshal(plain, &tx); err != nil {
			return nil, fmt.Errorf("%w: invalid transaction resource", ErrWeChatPaySignature)
		}
		notif.Transaction = &tx
	} else if strings.HasPrefix(notif.EventType, "REFUND.") {
		var raw struct {
			RefundID     string          `json:"refund_id"`
			OutRefundNo  string          `json:"out_refund_no"`
			OutTradeNo   string          `json:"out_trade_no"`
			Status       string          `json:"status"`
			RefundStatus string          `json:"refund_status"`
			Amount       WeChatPayAmount `json:"amount"`
			SuccessTime  string          `json:"success_time"`
		}
		if err := json.Unmarshal(plain, &raw); err != nil {
			return nil, fmt.Errorf("%w: invalid refund resource", ErrWeChatPaySignature)
		}
		status := raw.Status
		if status == "" {
			status = raw.RefundStatus
		}
		notif.Refund = &WeChatPayRefund{
			RefundID: raw.RefundID, OutRefundNo: raw.OutRefundNo, OutTradeNo: raw.OutTradeNo,
			Status: status, Amount: raw.Amount, SuccessTime: raw.SuccessTime,
		}
	}
	return notif, nil
}
