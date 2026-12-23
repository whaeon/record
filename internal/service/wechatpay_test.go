package service

import (
	"context"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

func testKeyPair(t *testing.T) (*rsa.PrivateKey, *rsa.PublicKey) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	return key, &key.PublicKey
}

func privateKeyPEM(key *rsa.PrivateKey) string {
	return string(pem.EncodeToMemory(&pem.Block{
		Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key),
	}))
}

func publicKeyPEM(key *rsa.PublicKey) string {
	der, err := x509.MarshalPKIXPublicKey(key)
	if err != nil {
		panic(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

var authFieldRE = regexp.MustCompile(`([a-z_]+)="([^"]+)"`)

func verifyWeChatAuth(t *testing.T, header, method, path string, body []byte, pub *rsa.PublicKey) {
	t.Helper()
	if !strings.HasPrefix(header, "WECHATPAY2-SHA256-RSA2048 ") {
		t.Fatalf("authorization scheme = %q", header)
	}
	fields := map[string]string{}
	for _, match := range authFieldRE.FindAllStringSubmatch(header, -1) {
		fields[match[1]] = match[2]
	}
	for _, key := range []string{"mchid", "nonce_str", "signature", "timestamp", "serial_no"} {
		if fields[key] == "" {
			t.Fatalf("missing auth field %s in %q", key, header)
		}
	}
	sig, err := base64.StdEncoding.DecodeString(fields["signature"])
	if err != nil {
		t.Fatalf("decode auth signature: %v", err)
	}
	message := method + "\n" + path + "\n" + fields["timestamp"] + "\n" + fields["nonce_str"] + "\n" + string(body) + "\n"
	digest := sha256.Sum256([]byte(message))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], sig); err != nil {
		t.Fatalf("verify auth signature: %v", err)
	}
}

func TestWeChatPayClientOrderRefundAndParams(t *testing.T) {
	merchantKey, merchantPub := testKeyPair(t)
	_, platformPub := testKeyPair(t)
	apiV3Key := "0123456789abcdef0123456789abcdef"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		verifyWeChatAuth(t, r.Header.Get("Authorization"), r.Method, r.URL.RequestURI(), body, merchantPub)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v3/pay/transactions/jsapi":
			var req map[string]any
			_ = json.Unmarshal(body, &req)
			if req["appid"] != "wx-test" || req["mchid"] != "mch-test" || req["out_trade_no"] != "GL-TEST-1" {
				t.Errorf("unexpected create order payload: %s", string(body))
			}
			_, _ = w.Write([]byte(`{"prepay_id":"wx-prepay-123"}`))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v3/pay/transactions/out-trade-no/"):
			_, _ = w.Write([]byte(`{"appid":"wx-test","mchid":"mch-test","out_trade_no":"GL-TEST-1","transaction_id":"4200001","trade_state":"SUCCESS","amount":{"total":1900,"payer_total":1900,"currency":"CNY"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v3/pay/transactions/out-trade-no/GL-TEST-1/close":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/v3/refund/domestic/refunds":
			_, _ = w.Write([]byte(`{"refund_id":"500001","out_refund_no":"RF-TEST-1","status":"PROCESSING","amount":{"refund":1900,"total":1900,"currency":"CNY"}}`))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v3/refund/domestic/refunds/"):
			_, _ = w.Write([]byte(`{"refund_id":"500001","out_refund_no":"RF-TEST-1","status":"SUCCESS","amount":{"refund":1900,"total":1900,"currency":"CNY"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client, err := NewWeChatPayClient(WeChatPayConfig{
		AppID: "wx-test", MchID: "mch-test", APIV3Key: apiV3Key,
		CertSerialNo: "SERIAL123", PrivateKeyPEM: privateKeyPEM(merchantKey),
		PlatformPublicKey: publicKeyPEM(platformPub), NotifyURL: "https://example.test/api/payments/wechat/notify",
		APIBase: srv.URL, HTTPClient: srv.Client(),
	})
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	if client.AppID() != "wx-test" || client.MchID() != "mch-test" {
		t.Fatalf("client identity mismatch")
	}
	prepayID, err := client.CreateJSAPIOrder(context.Background(), WeChatPayOrderRequest{
		Description: "观澜-专业版月卡", OutTradeNo: "GL-TEST-1", TotalCents: 1900, OpenID: "openid-1",
	})
	if err != nil || prepayID != "wx-prepay-123" {
		t.Fatalf("create order prepay=%q err=%v", prepayID, err)
	}
	params, err := client.BuildPayParams(prepayID)
	if err != nil {
		t.Fatalf("build pay params: %v", err)
	}
	if params.Package != "prepay_id=wx-prepay-123" || params.SignType != "RSA" || params.PaySign == "" {
		t.Fatalf("pay params = %+v", params)
	}
	sig, err := base64.StdEncoding.DecodeString(params.PaySign)
	if err != nil {
		t.Fatalf("decode paySign: %v", err)
	}
	message := "wx-test\n" + params.TimeStamp + "\n" + params.NonceStr + "\n" + params.Package + "\n"
	digest := sha256.Sum256([]byte(message))
	if err := rsa.VerifyPKCS1v15(merchantPub, crypto.SHA256, digest[:], sig); err != nil {
		t.Fatalf("verify paySign: %v", err)
	}
	tr, err := client.QueryOrder(context.Background(), "GL-TEST-1")
	if err != nil || tr.TradeState != "SUCCESS" || tr.TransactionID != "4200001" || tr.Amount.Total != 1900 {
		t.Fatalf("query order = %+v err=%v", tr, err)
	}
	if err := client.CloseOrder(context.Background(), "GL-TEST-1"); err != nil {
		t.Fatalf("close order: %v", err)
	}
	ref, err := client.Refund(context.Background(), WeChatPayRefundRequest{
		OutTradeNo: "GL-TEST-1", OutRefundNo: "RF-TEST-1", Reason: "测试退款", RefundCents: 1900, TotalCents: 1900,
	})
	if err != nil || ref.Status != "PROCESSING" || ref.RefundID != "500001" {
		t.Fatalf("refund = %+v err=%v", ref, err)
	}
	ref, err = client.QueryRefund(context.Background(), "RF-TEST-1")
	if err != nil || ref.Status != "SUCCESS" {
		t.Fatalf("query refund = %+v err=%v", ref, err)
	}
}

func encryptNotification(t *testing.T, apiV3Key, eventType string, resource any) []byte {
	t.Helper()
	plain, err := json.Marshal(resource)
	if err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher([]byte(apiV3Key))
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	nonce := []byte("abcdefghijkl")
	aad := []byte("transaction")
	cipherText := gcm.Seal(nil, nonce, plain, aad)
	body, err := json.Marshal(map[string]any{
		"id": "notify-id", "event_type": eventType,
		"resource": map[string]any{
			"algorithm": "AEAD_AES_256_GCM", "ciphertext": base64.StdEncoding.EncodeToString(cipherText),
			"nonce": string(nonce), "associated_data": string(aad),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func signNotifyHeaders(t *testing.T, platformKey *rsa.PrivateKey, ts int64, nonce string, body []byte) http.Header {
	t.Helper()
	message := strconv.FormatInt(ts, 10) + "\n" + nonce + "\n" + string(body) + "\n"
	digest := sha256.Sum256([]byte(message))
	sig, err := rsa.SignPKCS1v15(rand.Reader, platformKey, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return http.Header{
		"Wechatpay-Timestamp": []string{strconv.FormatInt(ts, 10)},
		"Wechatpay-Nonce":     []string{nonce},
		"Wechatpay-Signature": []string{base64.StdEncoding.EncodeToString(sig)},
		"Wechatpay-Serial":    []string{"PLATFORM"},
	}
}

func TestWeChatPayClientParseNotifyVerification(t *testing.T) {
	merchantKey, _ := testKeyPair(t)
	platformKey, platformPub := testKeyPair(t)
	apiV3Key := "0123456789abcdef0123456789abcdef"
	client, err := NewWeChatPayClient(WeChatPayConfig{
		AppID: "wx-test", MchID: "mch-test", APIV3Key: apiV3Key,
		CertSerialNo: "SERIAL123", PrivateKeyPEM: privateKeyPEM(merchantKey),
		PlatformPublicKey: publicKeyPEM(platformPub), NotifyURL: "https://example.test/notify",
	})
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	body := encryptNotification(t, apiV3Key, "TRANSACTION.SUCCESS", map[string]any{
		"appid": "wx-test", "mchid": "mch-test", "out_trade_no": "GL-NOTIFY-1",
		"transaction_id": "4200009", "trade_state": "SUCCESS",
		"amount": map[string]any{"total": 1900, "payer_total": 1900, "currency": "CNY"},
	})
	now := time.Now().Unix()
	notif, err := client.ParseNotify(signNotifyHeaders(t, platformKey, now, "nonce-1", body), body)
	if err != nil {
		t.Fatalf("parse notify: %v", err)
	}
	if notif.EventType != "TRANSACTION.SUCCESS" || notif.Transaction == nil ||
		notif.Transaction.OutTradeNo != "GL-NOTIFY-1" || notif.Transaction.Amount.Total != 1900 {
		t.Fatalf("notification = %+v", notif)
	}

	// Tampered body and wrong signature fail.
	if _, err := client.ParseNotify(signNotifyHeaders(t, platformKey, now, "nonce-1", body), append(body, ' ')); err != ErrWeChatPaySignature && !strings.Contains(err.Error(), "signature") {
		t.Fatalf("tampered body err = %v", err)
	}
	if _, err := client.ParseNotify(signNotifyHeaders(t, platformKey, now-600, "nonce-1", body), body); !strings.Contains(err.Error(), "timestamp") {
		t.Fatalf("old timestamp err = %v", err)
	}
	otherKey, _ := testKeyPair(t)
	if _, err := client.ParseNotify(signNotifyHeaders(t, otherKey, now, "nonce-1", body), body); err == nil {
		t.Fatalf("wrong signing key should fail")
	}

	refundBody := encryptNotification(t, apiV3Key, "REFUND.SUCCESS", map[string]any{
		"refund_id": "500001", "out_refund_no": "RF-1", "out_trade_no": "GL-NOTIFY-1",
		"refund_status": "SUCCESS", "amount": map[string]any{"total": 1900, "refund": 1900},
	})
	refundNotif, err := client.ParseNotify(signNotifyHeaders(t, platformKey, now, "nonce-2", refundBody), refundBody)
	if err != nil || refundNotif.Refund == nil || refundNotif.Refund.OutRefundNo != "RF-1" || refundNotif.Refund.Status != "SUCCESS" {
		t.Fatalf("refund notify = %+v err=%v", refundNotif, err)
	}
}
