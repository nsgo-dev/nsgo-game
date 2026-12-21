package storeverify_test

import (
	"bytes"
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify"
)

func testRSAKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func rsaKeyToPKCS8PEM(t *testing.T, k *rsa.PrivateKey) []byte {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

func rsaJWKMap(kid string, pub *rsa.PublicKey) map[string]any {
	return map[string]any{
		"kid": kid,
		"kty": "RSA",
		"alg": "RS256",
		"n":   base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
		"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes()),
	}
}

func signRS256JWT(t *testing.T, priv *rsa.PrivateKey, header, claims map[string]any) string {
	t.Helper()
	hb, err := json.Marshal(header)
	if err != nil {
		t.Fatal(err)
	}
	cb, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	in := base64.RawURLEncoding.EncodeToString(hb) + "." + base64.RawURLEncoding.EncodeToString(cb)
	d := sha256.Sum256([]byte(in))
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, d[:])
	if err != nil {
		t.Fatal(err)
	}
	return in + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestParseServiceAccountJSON(t *testing.T) {
	priv := testRSAKey(t)
	rawJSON, err := json.Marshal(map[string]any{
		"type":           "service_account",
		"client_email":   "billing@example.iam.gserviceaccount.com",
		"private_key":    string(rsaKeyToPKCS8PEM(t, priv)),
		"private_key_id": "kid-1",
		"token_uri":      "https://oauth2.example/token",
	})
	if err != nil {
		t.Fatal(err)
	}
	sa, err := storeverify.ParseServiceAccountJSON(rawJSON)
	if err != nil {
		t.Fatalf("ParseServiceAccountJSON: %v", err)
	}
	if sa.ClientEmail != "billing@example.iam.gserviceaccount.com" || sa.PrivateKeyID != "kid-1" || sa.TokenURL != "https://oauth2.example/token" {
		t.Fatalf("unexpected sa: %+v", sa)
	}
	if sa.PrivateKey.N.Cmp(priv.N) != 0 {
		t.Fatal("parsed RSA key does not match input")
	}

	// PKCS#1 RSA key also parses.
	pkcs1PEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(priv)})
	pkcs1JSON, _ := json.Marshal(map[string]any{
		"client_email": "billing@example.iam.gserviceaccount.com",
		"private_key":  string(pkcs1PEM),
	})
	if _, err := storeverify.ParseServiceAccountJSON(pkcs1JSON); err != nil {
		t.Fatalf("PKCS#1 ParseServiceAccountJSON: %v", err)
	}

	// Bad inputs fail with ErrInvalidConfig.
	for name, bad := range map[string]string{
		"invalid json":  "{bad",
		"wrong type":    `{"type":"authorized_user","client_email":"a@b","private_key":"x"}`,
		"missing email": `{"private_key":"x"}`,
		"missing key":   `{"client_email":"a@b"}`,
		"corrupt pem":   `{"client_email":"a@b","private_key":"not-pem"}`,
	} {
		if _, err := storeverify.ParseServiceAccountJSON([]byte(bad)); !errors.Is(err, storeverify.ErrInvalidConfig) {
			t.Errorf("%s: err = %v, want ErrInvalidConfig", name, err)
		}
	}
}

func TestGooglePlayOAuth2TokenExchangeAndCaching(t *testing.T) {
	priv := testRSAKey(t)
	now := time.Unix(1_700_000_000, 0).UTC()
	var tokenCalls atomic.Int32
	var apiCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/token":
			n := tokenCalls.Add(1)
			if err := r.ParseForm(); err != nil {
				http.Error(w, "bad form", http.StatusBadRequest)
				return
			}
			if got := r.FormValue("grant_type"); got != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
				t.Errorf("grant_type = %q", got)
			}
			assertion := r.FormValue("assertion")
			parts := strings.Split(assertion, ".")
			if len(parts) != 3 {
				http.Error(w, "bad jwt", http.StatusBadRequest)
				return
			}
			digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
			sig, err := base64.RawURLEncoding.DecodeString(parts[2])
			if err != nil || rsa.VerifyPKCS1v15(&priv.PublicKey, crypto.SHA256, digest[:], sig) != nil {
				http.Error(w, "bad sig", http.StatusUnauthorized)
				return
			}
			payBytes, _ := base64.RawURLEncoding.DecodeString(parts[1])
			var claims map[string]any
			_ = json.Unmarshal(payBytes, &claims)
			if claims["iss"] != "svc@example.iam.gserviceaccount.com" {
				t.Errorf("iss = %v", claims["iss"])
			}
			if claims["scope"] != storeverify.DefaultGooglePlayScope {
				t.Errorf("scope = %v", claims["scope"])
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "gp-tok-" + string(rune('0'+n)),
				"token_type":   "Bearer",
				"expires_in":   3600,
			})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/purchases/products/gems_100/tokens/ptok-1"):
			apiCalls.Add(1)
			auth := r.Header.Get("Authorization")
			if auth != "Bearer gp-tok-1" && auth != "Bearer gp-tok-2" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"kind":                        "androidpublisher#productPurchase",
				"purchaseTimeMillis":          "1700000000000",
				"purchaseState":               0,
				"consumptionState":            0,
				"acknowledgementState":        1,
				"orderId":                     "GPA.1000-2000-3000",
				"quantity":                    2,
				"regionCode":                  "US",
				"obfuscatedExternalAccountId": "acct-uuid-1",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	v := &storeverify.GooglePlayVerifier{
		PackageName: "com.example.game",
		ServiceAccount: &storeverify.GoogleServiceAccount{
			ClientEmail:  "svc@example.iam.gserviceaccount.com",
			PrivateKey:   priv,
			PrivateKeyID: "sa-kid-1",
			TokenURL:     srv.URL + "/token",
		},
		BaseURL:    srv.URL,
		HTTPClient: srv.Client(),
		Now:        func() time.Time { return now },
	}

	p, err := v.VerifyProduct(context.Background(), "gems_100", "ptok-1")
	if err != nil {
		t.Fatalf("VerifyProduct: %v", err)
	}
	if p.OrderID != "GPA.1000-2000-3000" || p.Quantity != 2 || p.RegionCode != "US" || p.ProductID != "gems_100" {
		t.Fatalf("unexpected product: %+v", p)
	}
	if !p.IsAcknowledged() || p.IsConsumed() || p.IsTest() {
		t.Fatalf("unexpected flags: %+v", p)
	}
	tx := p.ToTransaction()
	if tx.TransactionID != "GPA.1000-2000-3000" || tx.ProductID != "gems_100" || tx.Quantity != 2 || tx.AppAccountToken != "acct-uuid-1" || tx.Environment != storeverify.EnvProduction {
		t.Fatalf("unexpected Transaction: %+v", tx)
	}

	// Second call within TTL reuses cached OAuth token.
	now = now.Add(30 * time.Minute)
	if _, err := v.VerifyProduct(context.Background(), "gems_100", "ptok-1"); err != nil {
		t.Fatalf("cached VerifyProduct: %v", err)
	}
	if tokenCalls.Load() != 1 {
		t.Fatalf("tokenCalls = %d, want 1", tokenCalls.Load())
	}

	// Advance past refresh skew (3600s - 60s = 59m) -> refreshes token.
	now = now.Add(30 * time.Minute)
	if _, err := v.VerifyProduct(context.Background(), "gems_100", "ptok-1"); err != nil {
		t.Fatalf("refreshed VerifyProduct: %v", err)
	}
	if tokenCalls.Load() != 2 || apiCalls.Load() != 3 {
		t.Fatalf("tokenCalls=%d apiCalls=%d, want 2 and 3", tokenCalls.Load(), apiCalls.Load())
	}
}

func TestGooglePlayVerifyProductStatesAndActions(t *testing.T) {
	var ackCalled, consumeCalled atomic.Bool
	respBody := `{}`
	respStatus := http.StatusOK

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, ":acknowledge"):
			ackCalled.Store(true)
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, ":consume"):
			consumeCalled.Store(true)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(respStatus)
			_, _ = w.Write([]byte(respBody))
		}
	}))
	defer srv.Close()

	v := &storeverify.GooglePlayVerifier{
		PackageName: "com.example.game",
		AccessToken: func(context.Context) (string, error) { return "tok-ok", nil },
		BaseURL:     srv.URL,
		HTTPClient:  srv.Client(),
	}

	// Empty JSON object missing purchaseState must fail closed with ErrInvalidResponse.
	respBody = `{}`
	if _, err := v.VerifyProduct(context.Background(), "gems", "ptok"); !errors.Is(err, storeverify.ErrInvalidResponse) {
		t.Fatalf("empty product json: err=%v, want ErrInvalidResponse", err)
	}

	// Mismatched productId in response must fail closed with ErrInvalidResponse.
	respBody = `{"purchaseState":0,"productId":"other_sku","orderId":"GPA.MISMATCH"}`
	if _, err := v.VerifyProduct(context.Background(), "gems", "ptok"); !errors.Is(err, storeverify.ErrInvalidResponse) {
		t.Fatalf("productId mismatch: err=%v, want ErrInvalidResponse", err)
	}

	// Invalid PackageName path token rejected before HTTP.
	badPkg := &storeverify.GooglePlayVerifier{
		PackageName: "com.example/bad",
		AccessToken: v.AccessToken,
		BaseURL:     v.BaseURL,
		HTTPClient:  v.HTTPClient,
	}
	if _, err := badPkg.VerifyProduct(context.Background(), "gems", "ptok"); !errors.Is(err, storeverify.ErrInvalidConfig) {
		t.Fatalf("invalid PackageName: err=%v, want ErrInvalidConfig", err)
	}

	// Canceled -> ErrPurchaseRevoked.
	respBody = `{"purchaseState":1,"orderId":"GPA.CANCELED"}`
	p, err := v.VerifyProduct(context.Background(), "gems", "ptok")
	if !errors.Is(err, storeverify.ErrPurchaseRevoked) || p.OrderID != "GPA.CANCELED" {
		t.Fatalf("canceled: p=%+v err=%v", p, err)
	}

	// Pending -> ErrPurchasePending.
	respBody = `{"purchaseState":2,"orderId":"GPA.PENDING"}`
	if _, err := v.VerifyProduct(context.Background(), "gems", "ptok"); !errors.Is(err, storeverify.ErrPurchasePending) {
		t.Fatalf("pending: err=%v, want ErrPurchasePending", err)
	}

	// Already consumed -> ErrPurchaseConsumed unless AllowConsumed.
	respBody = `{"purchaseState":0,"consumptionState":1,"orderId":"GPA.USED"}`
	if _, err := v.VerifyProduct(context.Background(), "gems", "ptok"); !errors.Is(err, storeverify.ErrPurchaseConsumed) {
		t.Fatalf("consumed: err=%v, want ErrPurchaseConsumed", err)
	}
	v.AllowConsumed = true
	if p, err := v.VerifyProduct(context.Background(), "gems", "ptok"); err != nil || !p.IsConsumed() {
		t.Fatalf("AllowConsumed: p=%+v err=%v", p, err)
	}
	v.AllowConsumed = false

	// Test purchase -> ErrEnvironmentMismatch unless AllowTestPurchases.
	respBody = `{"purchaseState":0,"consumptionState":0,"purchaseType":0,"orderId":"GPA.TEST"}`
	if _, err := v.VerifyProduct(context.Background(), "gems", "ptok"); !errors.Is(err, storeverify.ErrEnvironmentMismatch) {
		t.Fatalf("test purchase: err=%v, want ErrEnvironmentMismatch", err)
	}
	v.AllowTestPurchases = true
	if p, err := v.VerifyProduct(context.Background(), "gems", "ptok"); err != nil || !p.IsTest() || p.ToTransaction().Environment != storeverify.EnvSandbox {
		t.Fatalf("AllowTestPurchases: p=%+v err=%v", p, err)
	}

	// API 404 returns *GooglePlayAPIError.
	respStatus = http.StatusNotFound
	respBody = `{"error":{"code":404,"message":"purchase token not found","status":"NOT_FOUND"}}`
	_, err = v.VerifyProduct(context.Background(), "gems", "ptok")
	var apiErr *storeverify.GooglePlayAPIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 404 || apiErr.Status != "NOT_FOUND" {
		t.Fatalf("404: err=%v", err)
	}

	// Path traversal in productID or purchaseToken rejected before HTTP.
	if _, err := v.VerifyProduct(context.Background(), "../other", "ptok"); !errors.Is(err, storeverify.ErrInvalidConfig) {
		t.Fatalf("path traversal productID: err=%v", err)
	}
	if _, err := v.VerifyProduct(context.Background(), "gems", "bad/tok"); !errors.Is(err, storeverify.ErrInvalidConfig) {
		t.Fatalf("path traversal token: err=%v", err)
	}

	// Acknowledge and Consume succeed.
	if err := v.AcknowledgeProduct(context.Background(), "gems", "ptok", "payload"); err != nil || !ackCalled.Load() {
		t.Fatalf("AcknowledgeProduct: err=%v called=%v", err, ackCalled.Load())
	}
	if err := v.ConsumeProduct(context.Background(), "gems", "ptok"); err != nil || !consumeCalled.Load() {
		t.Fatalf("ConsumeProduct: err=%v called=%v", err, consumeCalled.Load())
	}
}

func TestGooglePlayVerifySubscriptionStates(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	respBody := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(respBody))
	}))
	defer srv.Close()

	v := &storeverify.GooglePlayVerifier{
		PackageName: "com.example.game",
		AccessToken: func(context.Context) (string, error) { return "tok-sub", nil },
		BaseURL:     srv.URL,
		HTTPClient:  srv.Client(),
		Now:         func() time.Time { return now },
	}

	// Active subscription.
	respBody = `{
		"kind":"androidpublisher#subscriptionPurchaseV2",
		"regionCode":"US",
		"startTime":"2026-05-01T12:00:00Z",
		"subscriptionState":"SUBSCRIPTION_STATE_ACTIVE",
		"latestOrderId":"GPA.SUB-1",
		"acknowledgementState":"ACKNOWLEDGEMENT_STATE_ACKNOWLEDGED",
		"externalAccountIdentifiers":{"obfuscatedExternalAccountId":"acct-1"},
		"lineItems":[{"productId":"pass_monthly","expiryTime":"2026-07-01T12:00:00Z","autoRenewingPlan":{"autoRenewEnabled":true},"offerDetails":{"basePlanId":"monthly","offerId":"intro"}}]
	}`
	sub, err := v.VerifySubscription(context.Background(), "sub-tok-1")
	if err != nil {
		t.Fatalf("active subscription: %v", err)
	}
	if !sub.IsActive() || sub.LatestOrderID != "GPA.SUB-1" || len(sub.LineItems) != 1 || sub.LineItems[0].BasePlanID != "monthly" {
		t.Fatalf("unexpected sub: %+v", sub)
	}
	tx := sub.ToTransaction()
	if tx.TransactionID != "GPA.SUB-1" || tx.ProductID != "pass_monthly" || tx.AppAccountToken != "acct-1" {
		t.Fatalf("unexpected sub tx: %+v", tx)
	}

	// Expired subscription.
	respBody = `{"subscriptionState":"SUBSCRIPTION_STATE_EXPIRED","latestOrderId":"GPA.EXP","lineItems":[{"productId":"pass_monthly","expiryTime":"2026-05-15T00:00:00Z"}]}`
	if _, err := v.VerifySubscription(context.Background(), "sub-tok-1"); !errors.Is(err, storeverify.ErrPurchaseExpired) {
		t.Fatalf("expired sub: err=%v, want ErrPurchaseExpired", err)
	}

	// Active state but line item expiry already in the past -> ErrPurchaseExpired.
	respBody = `{"subscriptionState":"SUBSCRIPTION_STATE_ACTIVE","latestOrderId":"GPA.PAST","lineItems":[{"productId":"pass_monthly","expiryTime":"2026-05-31T00:00:00Z"}]}`
	if _, err := v.VerifySubscription(context.Background(), "sub-tok-1"); !errors.Is(err, storeverify.ErrPurchaseExpired) {
		t.Fatalf("past expiry sub: err=%v, want ErrPurchaseExpired", err)
	}

	// Developer-revoked canceled subscription -> ErrPurchaseRevoked.
	respBody = `{"subscriptionState":"SUBSCRIPTION_STATE_CANCELED","latestOrderId":"GPA.REV","canceledStateContext":{"developerInitiatedCancellation":{}},"lineItems":[{"productId":"pass_monthly","expiryTime":"2026-07-01T12:00:00Z"}]}`
	revSub, err := v.VerifySubscription(context.Background(), "sub-tok-1")
	if !errors.Is(err, storeverify.ErrPurchaseRevoked) || !revSub.Revoked || revSub.IsActive() {
		t.Fatalf("revoked sub: sub=%+v err=%v, want ErrPurchaseRevoked", revSub, err)
	}

	// Replacement-canceled subscription (upgraded/downgraded old token) -> ErrPurchaseRevoked.
	respBody = `{"subscriptionState":"SUBSCRIPTION_STATE_CANCELED","latestOrderId":"GPA.REPL","canceledStateContext":{"replacementCancellation":{}},"lineItems":[{"productId":"pass_monthly","expiryTime":"2026-07-01T12:00:00Z"}]}`
	replSub, err := v.VerifySubscription(context.Background(), "sub-tok-1")
	if !errors.Is(err, storeverify.ErrPurchaseRevoked) || !replSub.Revoked || replSub.IsActive() {
		t.Fatalf("replacement sub: sub=%+v err=%v, want ErrPurchaseRevoked", replSub, err)
	}

	// User-canceled subscription still before expiry remains active until ExpiresAt.
	respBody = `{"subscriptionState":"SUBSCRIPTION_STATE_CANCELED","latestOrderId":"GPA.USERCANCEL","canceledStateContext":{"userInitiatedCancellation":{}},"lineItems":[{"productId":"pass_monthly","expiryTime":"2026-07-01T12:00:00Z"}]}`
	ucSub, err := v.VerifySubscription(context.Background(), "sub-tok-1")
	if err != nil || ucSub.Revoked || !ucSub.IsActive() || !ucSub.IsActiveAt(now) || ucSub.IsActiveAt(now.Add(40*24*time.Hour)) {
		t.Fatalf("user-canceled sub: sub=%+v err=%v", ucSub, err)
	}

	// Pending subscription -> ErrPurchasePending.
	respBody = `{"subscriptionState":"SUBSCRIPTION_STATE_PENDING","latestOrderId":"GPA.PEND"}`
	if _, err := v.VerifySubscription(context.Background(), "sub-tok-1"); !errors.Is(err, storeverify.ErrPurchasePending) {
		t.Fatalf("pending sub: err=%v, want ErrPurchasePending", err)
	}

	// Test subscription rejected when AllowTestPurchases == false.
	respBody = `{"subscriptionState":"SUBSCRIPTION_STATE_ACTIVE","testPurchase":{},"lineItems":[{"productId":"pass_monthly","expiryTime":"2026-07-01T12:00:00Z"}]}`
	if _, err := v.VerifySubscription(context.Background(), "sub-tok-1"); !errors.Is(err, storeverify.ErrEnvironmentMismatch) {
		t.Fatalf("test sub: err=%v, want ErrEnvironmentMismatch", err)
	}
}

func TestGooglePlayParseRTDNAndHandler(t *testing.T) {
	priv := testRSAKey(t)
	now := time.Unix(1_700_000_000, 0).UTC()

	jwksSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []any{rsaJWKMap("gk1", &priv.PublicKey)},
		})
	}))
	defer jwksSrv.Close()

	makePubSubBody := func(devNotif map[string]any) []byte {
		inner, _ := json.Marshal(devNotif)
		env, _ := json.Marshal(map[string]any{
			"message": map[string]any{
				"data":        base64.StdEncoding.EncodeToString(inner),
				"messageId":   "msg-42",
				"publishTime": "2026-06-01T12:00:00Z",
			},
			"subscription": "projects/demo/subscriptions/play-rtdn",
		})
		return env
	}

	v := &storeverify.GooglePlayVerifier{
		PackageName:             "com.example.game",
		RTDNAudience:            "https://api.example.com/webhooks/googleplay",
		RTDNServiceAccountEmail: "pubsub@example.iam.gserviceaccount.com",
		RTDNJWKSURL:             jwksSrv.URL,
		HTTPClient:              jwksSrv.Client(),
		Now:                     func() time.Time { return now },
	}

	// Parse subscription, one-time, voided, and test RTDNs.
	subBody := makePubSubBody(map[string]any{
		"version":         "1.0",
		"packageName":     "com.example.game",
		"eventTimeMillis": "1700000000000",
		"subscriptionNotification": map[string]any{
			"version":          "1.0",
			"notificationType": storeverify.GooglePlaySubNotifyRenewed,
			"purchaseToken":    "sub-tok-9",
			"subscriptionId":   "pass_monthly",
		},
	})
	n, err := v.ParseRTDN(subBody)
	if err != nil {
		t.Fatalf("ParseRTDN sub: %v", err)
	}
	if n.MessageID != "msg-42" || n.SubNotification == nil || n.SubNotification.NotificationType != storeverify.GooglePlaySubNotifyRenewed || n.SubNotification.SubscriptionID != "pass_monthly" {
		t.Fatalf("unexpected sub notification: %+v", n)
	}

	voidBody := makePubSubBody(map[string]any{
		"version":         "1.0",
		"packageName":     "com.example.game",
		"eventTimeMillis": "1700000000000",
		"voidedPurchaseNotification": map[string]any{
			"purchaseToken": "void-tok",
			"orderId":       "GPA.VOID-1",
			"productType":   storeverify.GooglePlayVoidedProductOneTime,
			"refundType":    storeverify.GooglePlayRefundTypeFull,
		},
	})
	vn, err := v.ParseRTDN(voidBody)
	if err != nil || vn.VoidedPurchase == nil || vn.VoidedPurchase.OrderID != "GPA.VOID-1" {
		t.Fatalf("ParseRTDN voided: vn=%+v err=%v", vn, err)
	}

	oneTimeBody := makePubSubBody(map[string]any{
		"version":         "1.0",
		"packageName":     "com.example.game",
		"eventTimeMillis": "1700000000000",
		"oneTimeProductNotification": map[string]any{
			"version":          "1.0",
			"notificationType": storeverify.GooglePlayOneTimeNotifyPurchased,
			"purchaseToken":    "ot-tok-1",
			"sku":              "gems_100",
		},
	})
	otn, err := v.ParseRTDN(oneTimeBody)
	if err != nil || otn.OneTimeProduct == nil || otn.OneTimeProduct.SKU != "gems_100" || otn.OneTimeProduct.NotificationType != storeverify.GooglePlayOneTimeNotifyPurchased {
		t.Fatalf("ParseRTDN one-time: otn=%+v err=%v", otn, err)
	}

	testBody := makePubSubBody(map[string]any{
		"version":          "1.0",
		"packageName":      "com.example.game",
		"eventTimeMillis":  "1700000000000",
		"testNotification": map[string]any{"version": "1.0"},
	})
	tn, err := v.ParseRTDN(testBody)
	if err != nil || tn.Test == nil || tn.Test.Version != "1.0" {
		t.Fatalf("ParseRTDN test: tn=%+v err=%v", tn, err)
	}

	// Multiple notification subtypes in one envelope violates strict oneof -> ErrInvalidNotification.
	multiBody := makePubSubBody(map[string]any{
		"version":          "1.0",
		"packageName":      "com.example.game",
		"testNotification": map[string]any{"version": "1.0"},
		"oneTimeProductNotification": map[string]any{
			"version":          "1.0",
			"notificationType": storeverify.GooglePlayOneTimeNotifyPurchased,
			"purchaseToken":    "ot-tok-1",
			"sku":              "gems_100",
		},
	})
	if _, err := v.ParseRTDN(multiBody); !errors.Is(err, storeverify.ErrInvalidNotification) {
		t.Fatalf("multi-oneof payload: err=%v, want ErrInvalidNotification", err)
	}

	// Wrong packageName -> ErrPackageMismatch.
	wrongPkg := makePubSubBody(map[string]any{
		"version":          "1.0",
		"packageName":      "com.other.game",
		"testNotification": map[string]any{"version": "1.0"},
	})
	if _, err := v.ParseRTDN(wrongPkg); !errors.Is(err, storeverify.ErrPackageMismatch) {
		t.Fatalf("wrong package: err=%v, want ErrPackageMismatch", err)
	}

	// Missing payload -> ErrInvalidNotification.
	emptyPayload := makePubSubBody(map[string]any{"version": "1.0", "packageName": "com.example.game"})
	if _, err := v.ParseRTDN(emptyPayload); !errors.Is(err, storeverify.ErrInvalidNotification) {
		t.Fatalf("empty payload: err=%v, want ErrInvalidNotification", err)
	}

	// Valid Pub/Sub OIDC Bearer JWT through RTDNHandler -> 200 OK.
	goodJWT := signRS256JWT(t, priv,
		map[string]any{"alg": "RS256", "kid": "gk1"},
		map[string]any{
			"iss":            "https://accounts.google.com",
			"aud":            "https://api.example.com/webhooks/googleplay",
			"email":          "pubsub@example.iam.gserviceaccount.com",
			"email_verified": true,
			"exp":            now.Add(time.Hour).Unix(),
		},
	)
	var received storeverify.GooglePlayNotification
	var callbackErr error
	handler := v.RTDNHandler(func(_ context.Context, got storeverify.GooglePlayNotification) error {
		received = got
		return callbackErr
	})

	req := httptest.NewRequest(http.MethodPost, "/webhooks/googleplay", bytes.NewReader(subBody))
	req.Header.Set("Authorization", "Bearer "+goodJWT)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || received.MessageID != "msg-42" {
		t.Fatalf("good webhook: code=%d msg=%q", rec.Code, received.MessageID)
	}

	// Missing bearer token -> 401.
	req = httptest.NewRequest(http.MethodPost, "/webhooks/googleplay", bytes.NewReader(subBody))
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing bearer: code=%d, want 401", rec.Code)
	}

	// Alg confusion (none & HS256), expired, wrong aud, wrong email -> 401.
	badTokens := map[string]string{
		"alg none": func() string {
			h, _ := json.Marshal(map[string]any{"alg": "none", "kid": "gk1"})
			c, _ := json.Marshal(map[string]any{"iss": "https://accounts.google.com", "aud": v.RTDNAudience, "email": v.RTDNServiceAccountEmail, "email_verified": true, "exp": now.Add(time.Hour).Unix()})
			return base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(c) + ".sig"
		}(),
		"alg HS256": func() string {
			h, _ := json.Marshal(map[string]any{"alg": "HS256", "kid": "gk1"})
			c, _ := json.Marshal(map[string]any{"iss": "https://accounts.google.com", "aud": v.RTDNAudience, "email": v.RTDNServiceAccountEmail, "email_verified": true, "exp": now.Add(time.Hour).Unix()})
			in := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(c)
			mac := hmac.New(sha256.New, priv.PublicKey.N.Bytes())
			mac.Write([]byte(in))
			return in + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
		}(),
		"expired":          signRS256JWT(t, priv, map[string]any{"alg": "RS256", "kid": "gk1"}, map[string]any{"iss": "https://accounts.google.com", "aud": v.RTDNAudience, "email": v.RTDNServiceAccountEmail, "email_verified": true, "exp": now.Add(-time.Minute).Unix()}),
		"wrong aud":        signRS256JWT(t, priv, map[string]any{"alg": "RS256", "kid": "gk1"}, map[string]any{"iss": "https://accounts.google.com", "aud": "https://other.example", "email": v.RTDNServiceAccountEmail, "email_verified": true, "exp": now.Add(time.Hour).Unix()}),
		"unverified email": signRS256JWT(t, priv, map[string]any{"alg": "RS256", "kid": "gk1"}, map[string]any{"iss": "https://accounts.google.com", "aud": v.RTDNAudience, "email": v.RTDNServiceAccountEmail, "email_verified": false, "exp": now.Add(time.Hour).Unix()}),
	}
	for name, tok := range badTokens {
		req := httptest.NewRequest(http.MethodPost, "/webhooks/googleplay", bytes.NewReader(subBody))
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: code=%d, want 401", name, rec.Code)
		}
	}

	// Callback error -> 500 (triggers Pub/Sub retry).
	callbackErr = errors.New("db down")
	req = httptest.NewRequest(http.MethodPost, "/webhooks/googleplay", bytes.NewReader(subBody))
	req.Header.Set("Authorization", "Bearer "+goodJWT)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("callback error: code=%d, want 500", rec.Code)
	}
	callbackErr = nil

	// Non-POST -> 405.
	req = httptest.NewRequest(http.MethodGet, "/webhooks/googleplay", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET: code=%d, want 405", rec.Code)
	}

	// Unconfigured auth without AllowUnauthenticatedRTDN fails closed with 500.
	unauth := &storeverify.GooglePlayVerifier{PackageName: "com.example.game"}
	req = httptest.NewRequest(http.MethodPost, "/webhooks/googleplay", bytes.NewReader(subBody))
	rec = httptest.NewRecorder()
	unauth.RTDNHandler(func(context.Context, storeverify.GooglePlayNotification) error { return nil }).ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("unconfigured auth: code=%d, want 500", rec.Code)
	}

	// RTDNAudience with surrounding whitespace is trimmed.
	trimmedAud := &storeverify.GooglePlayVerifier{
		PackageName:             "com.example.game",
		RTDNAudience:            "  https://api.example.com/webhooks/googleplay  ",
		RTDNServiceAccountEmail: "pubsub@example.iam.gserviceaccount.com",
		RTDNJWKSURL:             jwksSrv.URL,
		HTTPClient:              jwksSrv.Client(),
		Now:                     func() time.Time { return now },
	}
	if err := trimmedAud.VerifyRTDNToken(context.Background(), goodJWT); err != nil {
		t.Fatalf("trimmed RTDNAudience: %v", err)
	}

	// Oversized body (> 1 MiB) -> 413 Request Entity Too Large.
	bigBody := bytes.Repeat([]byte("a"), (1<<20)+64)
	req = httptest.NewRequest(http.MethodPost, "/webhooks/googleplay", bytes.NewReader(bigBody))
	req.Header.Set("Authorization", "Bearer "+goodJWT)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body: code=%d, want 413", rec.Code)
	}

	// Transient JWKS outage -> 503 Service Unavailable (so Pub/Sub retries).
	downJWKS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "upstream down", http.StatusBadGateway)
	}))
	defer downJWKS.Close()
	jwksOutageV := &storeverify.GooglePlayVerifier{
		PackageName:             "com.example.game",
		RTDNAudience:            "https://api.example.com/webhooks/googleplay",
		RTDNServiceAccountEmail: "pubsub@example.iam.gserviceaccount.com",
		RTDNJWKSURL:             downJWKS.URL,
		HTTPClient:              downJWKS.Client(),
		Now:                     func() time.Time { return now },
	}
	req = httptest.NewRequest(http.MethodPost, "/webhooks/googleplay", bytes.NewReader(subBody))
	req.Header.Set("Authorization", "Bearer "+goodJWT)
	rec = httptest.NewRecorder()
	jwksOutageV.RTDNHandler(func(context.Context, storeverify.GooglePlayNotification) error { return nil }).ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("JWKS outage: code=%d, want 503", rec.Code)
	}
}

func TestGooglePlayConcurrentTokenAndJWKSCache(t *testing.T) {
	priv := testRSAKey(t)
	now := time.Unix(1_700_000_000, 0).UTC()
	var tokenFetches, jwksFetches atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			tokenFetches.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "tok-concurrent",
				"expires_in":   3600,
			})
		case r.URL.Path == "/jwks":
			jwksFetches.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"keys": []any{rsaJWKMap("ck1", &priv.PublicKey)},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"purchaseState":    0,
				"consumptionState": 0,
				"orderId":          "GPA.RACE",
			})
		}
	}))
	defer srv.Close()

	v := &storeverify.GooglePlayVerifier{
		PackageName: "com.example.game",
		ServiceAccount: &storeverify.GoogleServiceAccount{
			ClientEmail: "svc@example.iam.gserviceaccount.com",
			PrivateKey:  priv,
			TokenURL:    srv.URL + "/token",
		},
		BaseURL:      srv.URL,
		RTDNAudience: "https://api.example.com/webhooks/googleplay",
		RTDNJWKSURL:  srv.URL + "/jwks",
		HTTPClient:   srv.Client(),
		Now:          func() time.Time { return now },
	}
	jwtTok := signRS256JWT(t, priv,
		map[string]any{"alg": "RS256", "kid": "ck1"},
		map[string]any{
			"iss": "https://accounts.google.com",
			"aud": v.RTDNAudience,
			"exp": now.Add(time.Hour).Unix(),
		},
	)

	var wg sync.WaitGroup
	errs := make(chan error, 32)
	for range 16 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if _, err := v.VerifyProduct(context.Background(), "gems", "ptok"); err != nil {
				errs <- err
			}
		}()
		go func() {
			defer wg.Done()
			if err := v.VerifyRTDNToken(context.Background(), jwtTok); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent error: %v", err)
	}
	if tokenFetches.Load() != 1 {
		t.Fatalf("tokenFetches = %d, want 1", tokenFetches.Load())
	}
	if jwksFetches.Load() != 1 {
		t.Fatalf("jwksFetches = %d, want 1", jwksFetches.Load())
	}
}
