package storeverify

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultGooglePlayBaseURL is the production Google Play Android Publisher API origin.
	DefaultGooglePlayBaseURL = "https://androidpublisher.googleapis.com"
	// DefaultGoogleTokenURL is Google's OAuth 2.0 token endpoint for service-account assertions.
	DefaultGoogleTokenURL = "https://oauth2.googleapis.com/token"
	// DefaultGooglePlayScope is the OAuth 2.0 scope required by the Android Publisher API.
	DefaultGooglePlayScope = "https://www.googleapis.com/auth/androidpublisher"
	// DefaultGoogleJWKSURL is Google's OpenID Connect JWKS endpoint used to verify Pub/Sub push tokens.
	DefaultGoogleJWKSURL = "https://www.googleapis.com/oauth2/v3/certs"

	// Google Play one-time product purchaseState values.
	GooglePlayPurchaseStatePurchased = 0
	GooglePlayPurchaseStateCanceled  = 1
	GooglePlayPurchaseStatePending   = 2

	// Google Play one-time product consumptionState values.
	GooglePlayConsumptionStateNotConsumed = 0
	GooglePlayConsumptionStateConsumed    = 1

	// Google Play one-time product acknowledgementState values.
	GooglePlayAcknowledgementStateNotAcknowledged = 0
	GooglePlayAcknowledgementStateAcknowledged    = 1

	// Google Play purchaseType values (nil means a normal paid purchase).
	GooglePlayPurchaseTypeTest     = 0
	GooglePlayPurchaseTypePromo    = 1
	GooglePlayPurchaseTypeRewarded = 2

	// Google Play subscriptionsv2 subscriptionState values.
	GooglePlaySubStateUnspecified             = "SUBSCRIPTION_STATE_UNSPECIFIED"
	GooglePlaySubStatePending                 = "SUBSCRIPTION_STATE_PENDING"
	GooglePlaySubStateActive                  = "SUBSCRIPTION_STATE_ACTIVE"
	GooglePlaySubStatePaused                  = "SUBSCRIPTION_STATE_PAUSED"
	GooglePlaySubStateInGracePeriod           = "SUBSCRIPTION_STATE_IN_GRACE_PERIOD"
	GooglePlaySubStateOnHold                  = "SUBSCRIPTION_STATE_ON_HOLD"
	GooglePlaySubStateCanceled                = "SUBSCRIPTION_STATE_CANCELED"
	GooglePlaySubStateExpired                 = "SUBSCRIPTION_STATE_EXPIRED"
	GooglePlaySubStatePendingPurchaseCanceled = "SUBSCRIPTION_STATE_PENDING_PURCHASE_CANCELED"

	// Google Play subscriptionsv2 acknowledgementState values.
	GooglePlaySubAckPending      = "ACKNOWLEDGEMENT_STATE_PENDING"
	GooglePlaySubAckAcknowledged = "ACKNOWLEDGEMENT_STATE_ACKNOWLEDGED"

	// Google Play RTDN SubscriptionNotification.NotificationType values.
	GooglePlaySubNotifyRecovered           = 1
	GooglePlaySubNotifyRenewed             = 2
	GooglePlaySubNotifyCanceled            = 3
	GooglePlaySubNotifyPurchased           = 4
	GooglePlaySubNotifyOnHold              = 5
	GooglePlaySubNotifyInGracePeriod       = 6
	GooglePlaySubNotifyRestarted           = 7
	GooglePlaySubNotifyPriceChangeConfirm  = 8
	GooglePlaySubNotifyDeferred            = 9
	GooglePlaySubNotifyPaused              = 10
	GooglePlaySubNotifyPauseScheduleChange = 11
	GooglePlaySubNotifyRevoked             = 12
	GooglePlaySubNotifyExpired             = 13
	GooglePlaySubNotifyPendingCanceled     = 20

	// Google Play RTDN OneTimeProductNotification.NotificationType values.
	GooglePlayOneTimeNotifyPurchased = 1
	GooglePlayOneTimeNotifyCanceled  = 2

	// Google Play RTDN VoidedPurchaseNotification.ProductType values.
	GooglePlayVoidedProductSubscription = 1
	GooglePlayVoidedProductOneTime      = 2

	// Google Play RTDN VoidedPurchaseNotification.RefundType values.
	GooglePlayRefundTypeFull    = 1
	GooglePlayRefundTypePartial = 2

	defaultStoreHTTPTimeout = 10 * time.Second
	maxStoreResponseBytes   = 1 << 20 // 1 MiB
	googleTokenRefreshSkew  = time.Minute
)

// Sentinel errors returned (wrapped with context) by Google Play and Steam verifiers.
var (
	// ErrPackageMismatch reports a payload whose packageName does not match GooglePlayVerifier.PackageName.
	ErrPackageMismatch = errors.New("storeverify: package name mismatch")
	// ErrPurchaseRevoked reports a canceled, refunded, charged-back, or voided purchase.
	ErrPurchaseRevoked = errors.New("storeverify: purchase revoked")
	// ErrPurchasePending reports a purchase whose payment has not completed yet.
	ErrPurchasePending = errors.New("storeverify: purchase pending")
	// ErrPurchaseConsumed reports a purchase that was already consumed or finalized.
	ErrPurchaseConsumed = errors.New("storeverify: purchase already consumed")
	// ErrPurchaseExpired reports a subscription or transaction window that has expired.
	ErrPurchaseExpired = errors.New("storeverify: purchase expired")
	// ErrInvalidNotification reports a malformed, unauthorized, or unverified webhook notification.
	ErrInvalidNotification = errors.New("storeverify: invalid notification")
	// ErrInvalidResponse reports an unexpected, malformed, or oversized upstream store API response.
	ErrInvalidResponse = errors.New("storeverify: invalid store response")
)

// GoogleServiceAccount holds the credentials from a Google Cloud service-account JSON key file.
type GoogleServiceAccount struct {
	ClientEmail  string
	PrivateKey   *rsa.PrivateKey
	PrivateKeyID string
	TokenURL     string
}

// ParseServiceAccountJSON parses a Google Cloud service-account JSON key file
// containing client_email and private_key (PKCS#8 or PKCS#1 RSA PEM).
func ParseServiceAccountJSON(data []byte) (GoogleServiceAccount, error) {
	var raw struct {
		Type         string `json:"type"`
		ClientEmail  string `json:"client_email"`
		PrivateKey   string `json:"private_key"`
		PrivateKeyID string `json:"private_key_id"`
		TokenURI     string `json:"token_uri"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return GoogleServiceAccount{}, fmt.Errorf("%w: parse service account JSON: %v", ErrInvalidConfig, err)
	}
	if raw.Type != "" && raw.Type != "service_account" {
		return GoogleServiceAccount{}, fmt.Errorf("%w: unexpected credential type %q", ErrInvalidConfig, raw.Type)
	}
	if strings.TrimSpace(raw.ClientEmail) == "" {
		return GoogleServiceAccount{}, fmt.Errorf("%w: service account missing client_email", ErrInvalidConfig)
	}
	if strings.TrimSpace(raw.PrivateKey) == "" {
		return GoogleServiceAccount{}, fmt.Errorf("%w: service account missing private_key", ErrInvalidConfig)
	}
	key, err := parseRSAPrivateKeyPEM([]byte(raw.PrivateKey))
	if err != nil {
		return GoogleServiceAccount{}, err
	}
	return GoogleServiceAccount{
		ClientEmail:  strings.TrimSpace(raw.ClientEmail),
		PrivateKey:   key,
		PrivateKeyID: strings.TrimSpace(raw.PrivateKeyID),
		TokenURL:     strings.TrimSpace(raw.TokenURI),
	}, nil
}

func parseRSAPrivateKeyPEM(pemBytes []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, fmt.Errorf("%w: invalid PEM private key", ErrInvalidConfig)
	}
	if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		rsaKey, ok := k.(*rsa.PrivateKey)
		if !ok {
			return nil, fmt.Errorf("%w: service account private key is not RSA", ErrInvalidConfig)
		}
		return rsaKey, nil
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	return nil, fmt.Errorf("%w: parse RSA private key failed", ErrInvalidConfig)
}

// GooglePlayAPIError reports a non-2xx error response from the Google Play Android Publisher API.
type GooglePlayAPIError struct {
	StatusCode int
	Status     string
	Message    string
}

// Error implements error.
func (e *GooglePlayAPIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("storeverify: google play API HTTP %d (%s): %s", e.StatusCode, e.Status, e.Message)
	}
	return fmt.Sprintf("storeverify: google play API HTTP %d", e.StatusCode)
}

// GooglePlayVerifier verifies Google Play Billing one-time products and subscriptions
// via the Android Publisher v3 REST API, exchanges service-account RS256 JWT assertions
// for cached OAuth2 access tokens, and parses/authenticates Cloud Pub/Sub Real-Time
// Developer Notifications (RTDN).
//
// A GooglePlayVerifier is safe for concurrent use by multiple goroutines once configured.
type GooglePlayVerifier struct {
	// PackageName is the Android application ID (for example "com.example.game"). Required.
	PackageName string
	// ServiceAccount configures OAuth2 RS256 JWT assertion token exchange.
	// Required for Android Publisher API calls unless AccessToken is set.
	ServiceAccount *GoogleServiceAccount
	// AccessToken overrides ServiceAccount OAuth2 token exchange when set.
	AccessToken func(context.Context) (string, error)
	// Scope overrides DefaultGooglePlayScope when set.
	Scope string
	// BaseURL overrides DefaultGooglePlayBaseURL (for tests or proxies).
	BaseURL string
	// TokenURL overrides ServiceAccount.TokenURL and DefaultGoogleTokenURL.
	TokenURL string
	// HTTPClient performs outbound HTTP requests; nil uses a 10-second timeout client.
	HTTPClient *http.Client
	// Now overrides the current time for OAuth2 JWTs, token expiry, subscription expiry,
	// and RTDN token checks. Nil uses time.Now.
	Now func() time.Time
	// AllowTestPurchases permits license-tester purchases (purchaseType == 0 / testPurchase).
	// False by default (fail closed in production).
	AllowTestPurchases bool
	// AllowConsumed permits VerifyProduct to succeed on already-consumed purchases.
	// False by default so replayed consumed receipts fail with ErrPurchaseConsumed.
	AllowConsumed bool

	// RTDNAudience is the expected JWT "aud" claim on Pub/Sub push Authorization Bearer tokens.
	RTDNAudience string
	// RTDNServiceAccountEmail, when set, requires the verified Pub/Sub push JWT to carry
	// matching "email" with "email_verified": true.
	RTDNServiceAccountEmail string
	// RTDNJWKSURL overrides DefaultGoogleJWKSURL for Pub/Sub OIDC token verification.
	RTDNJWKSURL string
	// RTDNLeeway allows clock skew when validating Pub/Sub OIDC JWT exp/nbf claims.
	RTDNLeeway time.Duration
	// VerifyPushToken overrides built-in Google OIDC verification for Pub/Sub push Bearer tokens.
	VerifyPushToken func(ctx context.Context, bearerToken string) error
	// AllowUnauthenticatedRTDN must be set to true to run RTDNHandler without RTDNAudience,
	// RTDNServiceAccountEmail, or VerifyPushToken configured (for example when authentication
	// is enforced by an upstream reverse proxy).
	AllowUnauthenticatedRTDN bool

	tokenMu     sync.Mutex
	cachedToken string
	tokenExpiry time.Time

	jwksMu      sync.Mutex
	jwksKeys    map[string]crypto.PublicKey
	jwksFetched time.Time
}

// GooglePlayProductPurchase is a verified Google Play one-time product purchase.
type GooglePlayProductPurchase struct {
	Kind                        string
	PackageName                 string
	ProductID                   string
	PurchaseToken               string
	OrderID                     string
	PurchaseTime                time.Time
	PurchaseState               int
	ConsumptionState            int
	AcknowledgementState        int
	PurchaseType                *int
	Quantity                    int
	RegionCode                  string
	DeveloperPayload            string
	ObfuscatedExternalAccountID string
	ObfuscatedExternalProfileID string
}

// IsTest reports whether Google Play marked the purchase as a test purchase.
func (p GooglePlayProductPurchase) IsTest() bool {
	return p.PurchaseType != nil && *p.PurchaseType == GooglePlayPurchaseTypeTest
}

// IsConsumed reports whether Google Play marked the purchase as already consumed.
func (p GooglePlayProductPurchase) IsConsumed() bool {
	return p.ConsumptionState == GooglePlayConsumptionStateConsumed
}

// IsAcknowledged reports whether the purchase has been acknowledged.
func (p GooglePlayProductPurchase) IsAcknowledged() bool {
	return p.AcknowledgementState == GooglePlayAcknowledgementStateAcknowledged
}

// ToTransaction converts a verified Google Play product purchase into a storeverify.Transaction
// suitable for economy.Service.CreditPurchase.
func (p GooglePlayProductPurchase) ToTransaction() Transaction {
	txID := p.OrderID
	if txID == "" {
		txID = p.PurchaseToken
	}
	qty := p.Quantity
	if qty <= 0 {
		qty = 1
	}
	env := EnvProduction
	if p.IsTest() {
		env = EnvSandbox
	}
	return Transaction{
		TransactionID:   txID,
		BundleID:        p.PackageName,
		ProductID:       p.ProductID,
		PurchaseDate:    p.PurchaseTime,
		Quantity:        qty,
		AppAccountToken: p.ObfuscatedExternalAccountID,
		Storefront:      p.RegionCode,
		Environment:     env,
	}
}

// GooglePlaySubscriptionLineItem is one entitlement line item inside a subscriptionsv2 purchase.
type GooglePlaySubscriptionLineItem struct {
	ProductID    string
	ExpiryTime   time.Time
	AutoRenewing bool
	BasePlanID   string
	OfferID      string
}

// GooglePlaySubscriptionPurchase is a verified Google Play subscriptionsv2 purchase.
type GooglePlaySubscriptionPurchase struct {
	Kind                 string
	PackageName          string
	PurchaseToken        string
	RegionCode           string
	StartTime            time.Time
	SubscriptionState    string
	LatestOrderID        string
	LinkedPurchaseToken  string
	AcknowledgementState string
	TestPurchase         bool
	Revoked              bool
	ExternalAccountID    string
	ExternalProfileID    string
	LineItems            []GooglePlaySubscriptionLineItem

	verifiedAt time.Time
}

// IsActive reports whether the subscription currently grants entitlement, matching
// VerifySubscription's rules (active or in grace period before expiry, or a non-revoked
// user-canceled subscription still before ExpiresAt). When returned by VerifySubscription,
// it evaluates against the verifier's clock at verification time; otherwise it uses time.Now.
func (s GooglePlaySubscriptionPurchase) IsActive() bool {
	now := s.verifiedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	return s.IsActiveAt(now)
}

// IsActiveAt reports whether the subscription grants entitlement at time now.
func (s GooglePlaySubscriptionPurchase) IsActiveAt(now time.Time) bool {
	switch s.SubscriptionState {
	case GooglePlaySubStateActive, GooglePlaySubStateInGracePeriod:
		exp := s.ExpiresAt()
		return exp.IsZero() || !now.After(exp)
	case GooglePlaySubStateCanceled:
		if s.Revoked {
			return false
		}
		exp := s.ExpiresAt()
		return !exp.IsZero() && !now.After(exp)
	default:
		return false
	}
}

// ExpiresAt returns the latest expiry timestamp across all line items, or zero if none.
func (s GooglePlaySubscriptionPurchase) ExpiresAt() time.Time {
	var latest time.Time
	for _, li := range s.LineItems {
		if li.ExpiryTime.After(latest) {
			latest = li.ExpiryTime
		}
	}
	return latest
}

// ToTransaction converts a verified Google Play subscription into a storeverify.Transaction.
func (s GooglePlaySubscriptionPurchase) ToTransaction() Transaction {
	txID := s.LatestOrderID
	if txID == "" {
		txID = s.PurchaseToken
	}
	productID := ""
	if len(s.LineItems) > 0 {
		productID = s.LineItems[0].ProductID
	}
	env := EnvProduction
	if s.TestPurchase {
		env = EnvSandbox
	}
	return Transaction{
		TransactionID:         txID,
		OriginalTransactionID: s.LinkedPurchaseToken,
		BundleID:              s.PackageName,
		ProductID:             productID,
		PurchaseDate:          s.StartTime,
		ExpiresDate:           s.ExpiresAt(),
		Quantity:              1,
		AppAccountToken:       s.ExternalAccountID,
		Storefront:            s.RegionCode,
		Environment:           env,
	}
}

// GooglePlayNotification is a decoded Google Play Real-Time Developer Notification
// extracted from a Cloud Pub/Sub push message.
type GooglePlayNotification struct {
	MessageID       string
	Subscription    string
	PublishTime     time.Time
	Version         string
	PackageName     string
	EventTime       time.Time
	SubNotification *GooglePlaySubscriptionNotification
	OneTimeProduct  *GooglePlayOneTimeProductNotification
	VoidedPurchase  *GooglePlayVoidedPurchaseNotification
	Test            *GooglePlayTestNotification
}

// GooglePlaySubscriptionNotification describes a subscription lifecycle event in an RTDN.
type GooglePlaySubscriptionNotification struct {
	Version          string
	NotificationType int
	PurchaseToken    string
	SubscriptionID   string
}

// GooglePlayOneTimeProductNotification describes a one-time product event in an RTDN.
type GooglePlayOneTimeProductNotification struct {
	Version          string
	NotificationType int
	PurchaseToken    string
	SKU              string
}

// GooglePlayVoidedPurchaseNotification describes a refunded or charged-back purchase in an RTDN.
type GooglePlayVoidedPurchaseNotification struct {
	PurchaseToken string
	OrderID       string
	ProductType   int
	RefundType    int
}

// GooglePlayTestNotification marks a test RTDN sent from Google Play Console.
type GooglePlayTestNotification struct {
	Version string
}

// VerifyProduct queries the Android Publisher v3 products endpoint and validates the purchase state.
// On canceled, pending, or already-consumed purchases (unless AllowConsumed is true), it returns
// the decoded purchase alongside ErrPurchaseRevoked, ErrPurchasePending, or ErrPurchaseConsumed.
func (v *GooglePlayVerifier) VerifyProduct(ctx context.Context, productID, purchaseToken string) (GooglePlayProductPurchase, error) {
	if err := v.validateAPIConfig(); err != nil {
		return GooglePlayProductPurchase{}, err
	}
	if !validPathToken(productID) || !validPathToken(purchaseToken) {
		return GooglePlayProductPurchase{}, fmt.Errorf("%w: productID and purchaseToken are required", ErrInvalidConfig)
	}
	endpoint := fmt.Sprintf("%s/androidpublisher/v3/applications/%s/purchases/products/%s/tokens/%s",
		v.baseURL(),
		url.PathEscape(v.PackageName),
		url.PathEscape(productID),
		url.PathEscape(purchaseToken),
	)
	body, err := v.doAPI(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return GooglePlayProductPurchase{}, err
	}
	var raw struct {
		Kind                        string    `json:"kind"`
		PurchaseTimeMillis          flexInt64 `json:"purchaseTimeMillis"`
		PurchaseState               *int      `json:"purchaseState"`
		ConsumptionState            int       `json:"consumptionState"`
		DeveloperPayload            string    `json:"developerPayload"`
		OrderID                     string    `json:"orderId"`
		PurchaseType                *int      `json:"purchaseType"`
		AcknowledgementState        int       `json:"acknowledgementState"`
		ProductID                   string    `json:"productId"`
		Quantity                    int       `json:"quantity"`
		ObfuscatedExternalAccountID string    `json:"obfuscatedExternalAccountId"`
		ObfuscatedExternalProfileID string    `json:"obfuscatedExternalProfileId"`
		RegionCode                  string    `json:"regionCode"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return GooglePlayProductPurchase{}, fmt.Errorf("%w: decode product purchase: %v", ErrInvalidResponse, err)
	}
	if raw.PurchaseState == nil {
		return GooglePlayProductPurchase{}, fmt.Errorf("%w: missing purchaseState", ErrInvalidResponse)
	}
	if raw.ProductID != "" && raw.ProductID != productID {
		return GooglePlayProductPurchase{}, fmt.Errorf("%w: productId mismatch: got %q, want %q", ErrInvalidResponse, raw.ProductID, productID)
	}
	pid := productID
	qty := raw.Quantity
	if qty <= 0 {
		qty = 1
	}
	var pType *int
	if raw.PurchaseType != nil {
		t := *raw.PurchaseType
		pType = &t
	}
	purchase := GooglePlayProductPurchase{
		Kind:                        raw.Kind,
		PackageName:                 v.PackageName,
		ProductID:                   pid,
		PurchaseToken:               purchaseToken,
		OrderID:                     raw.OrderID,
		PurchaseTime:                millisToTime(int64(raw.PurchaseTimeMillis)),
		PurchaseState:               *raw.PurchaseState,
		ConsumptionState:            raw.ConsumptionState,
		AcknowledgementState:        raw.AcknowledgementState,
		PurchaseType:                pType,
		Quantity:                    qty,
		RegionCode:                  raw.RegionCode,
		DeveloperPayload:            raw.DeveloperPayload,
		ObfuscatedExternalAccountID: raw.ObfuscatedExternalAccountID,
		ObfuscatedExternalProfileID: raw.ObfuscatedExternalProfileID,
	}
	if purchase.IsTest() && !v.AllowTestPurchases {
		return purchase, fmt.Errorf("%w: test purchases are not allowed", ErrEnvironmentMismatch)
	}
	switch purchase.PurchaseState {
	case GooglePlayPurchaseStatePurchased:
	case GooglePlayPurchaseStateCanceled:
		return purchase, fmt.Errorf("%w: google play product purchase canceled", ErrPurchaseRevoked)
	case GooglePlayPurchaseStatePending:
		return purchase, fmt.Errorf("%w: google play product purchase pending", ErrPurchasePending)
	default:
		return purchase, fmt.Errorf("%w: unknown purchaseState %d", ErrInvalidResponse, purchase.PurchaseState)
	}
	if purchase.IsConsumed() && !v.AllowConsumed {
		return purchase, fmt.Errorf("%w: google play product purchase already consumed", ErrPurchaseConsumed)
	}
	return purchase, nil
}

// AcknowledgeProduct acknowledges a one-time product purchase so Google Play does not auto-refund it after 3 days.
func (v *GooglePlayVerifier) AcknowledgeProduct(ctx context.Context, productID, purchaseToken, developerPayload string) error {
	if err := v.validateAPIConfig(); err != nil {
		return err
	}
	if !validPathToken(productID) || !validPathToken(purchaseToken) {
		return fmt.Errorf("%w: productID and purchaseToken are required", ErrInvalidConfig)
	}
	endpoint := fmt.Sprintf("%s/androidpublisher/v3/applications/%s/purchases/products/%s/tokens/%s:acknowledge",
		v.baseURL(),
		url.PathEscape(v.PackageName),
		url.PathEscape(productID),
		url.PathEscape(purchaseToken),
	)
	var payload []byte
	if developerPayload != "" {
		b, err := json.Marshal(struct {
			DeveloperPayload string `json:"developerPayload"`
		}{DeveloperPayload: developerPayload})
		if err != nil {
			return err
		}
		payload = b
	}
	_, err := v.doAPI(ctx, http.MethodPost, endpoint, payload)
	return err
}

// ConsumeProduct marks a consumable one-time product purchase as consumed on Google Play.
func (v *GooglePlayVerifier) ConsumeProduct(ctx context.Context, productID, purchaseToken string) error {
	if err := v.validateAPIConfig(); err != nil {
		return err
	}
	if !validPathToken(productID) || !validPathToken(purchaseToken) {
		return fmt.Errorf("%w: productID and purchaseToken are required", ErrInvalidConfig)
	}
	endpoint := fmt.Sprintf("%s/androidpublisher/v3/applications/%s/purchases/products/%s/tokens/%s:consume",
		v.baseURL(),
		url.PathEscape(v.PackageName),
		url.PathEscape(productID),
		url.PathEscape(purchaseToken),
	)
	_, err := v.doAPI(ctx, http.MethodPost, endpoint, nil)
	return err
}

// VerifySubscription queries the Android Publisher v3 subscriptionsv2 endpoint and validates
// subscription state. For expired, pending, or revoked subscriptions it returns the decoded
// subscription alongside ErrPurchaseExpired, ErrPurchasePending, or ErrPurchaseRevoked.
func (v *GooglePlayVerifier) VerifySubscription(ctx context.Context, purchaseToken string) (GooglePlaySubscriptionPurchase, error) {
	if err := v.validateAPIConfig(); err != nil {
		return GooglePlaySubscriptionPurchase{}, err
	}
	if !validPathToken(purchaseToken) {
		return GooglePlaySubscriptionPurchase{}, fmt.Errorf("%w: purchaseToken is required", ErrInvalidConfig)
	}
	endpoint := fmt.Sprintf("%s/androidpublisher/v3/applications/%s/purchases/subscriptionsv2/tokens/%s",
		v.baseURL(),
		url.PathEscape(v.PackageName),
		url.PathEscape(purchaseToken),
	)
	body, err := v.doAPI(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return GooglePlaySubscriptionPurchase{}, err
	}
	var raw struct {
		Kind                 string          `json:"kind"`
		RegionCode           string          `json:"regionCode"`
		StartTime            string          `json:"startTime"`
		SubscriptionState    string          `json:"subscriptionState"`
		LatestOrderID        string          `json:"latestOrderId"`
		LinkedPurchaseToken  string          `json:"linkedPurchaseToken"`
		AcknowledgementState string          `json:"acknowledgementState"`
		TestPurchase         json.RawMessage `json:"testPurchase"`
		ExternalAccountIDs   *struct {
			ExternalAccountID string `json:"externalAccountId"`
			ObfuscatedAccount string `json:"obfuscatedExternalAccountId"`
			ObfuscatedProfile string `json:"obfuscatedExternalProfileId"`
		} `json:"externalAccountIdentifiers"`
		CanceledStateContext *struct {
			UserInitiated      json.RawMessage `json:"userInitiatedCancellation"`
			SystemInitiated    json.RawMessage `json:"systemInitiatedCancellation"`
			DeveloperInitiated json.RawMessage `json:"developerInitiatedCancellation"`
			Replacement        json.RawMessage `json:"replacementCancellation"`
		} `json:"canceledStateContext"`
		LineItems []struct {
			ProductID        string `json:"productId"`
			ExpiryTime       string `json:"expiryTime"`
			AutoRenewingPlan *struct {
				AutoRenewEnabled bool `json:"autoRenewEnabled"`
			} `json:"autoRenewingPlan"`
			OfferDetails *struct {
				BasePlanID string `json:"basePlanId"`
				OfferID    string `json:"offerId"`
			} `json:"offerDetails"`
		} `json:"lineItems"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return GooglePlaySubscriptionPurchase{}, fmt.Errorf("%w: decode subscription purchase: %v", ErrInvalidResponse, err)
	}

	var startTime time.Time
	if raw.StartTime != "" {
		t, err := time.Parse(time.RFC3339Nano, raw.StartTime)
		if err != nil {
			return GooglePlaySubscriptionPurchase{}, fmt.Errorf("%w: parse subscription startTime: %v", ErrInvalidResponse, err)
		}
		startTime = t.UTC()
	}

	items := make([]GooglePlaySubscriptionLineItem, 0, len(raw.LineItems))
	for _, li := range raw.LineItems {
		var exp time.Time
		if li.ExpiryTime != "" {
			t, err := time.Parse(time.RFC3339Nano, li.ExpiryTime)
			if err != nil {
				return GooglePlaySubscriptionPurchase{}, fmt.Errorf("%w: parse lineItem expiryTime: %v", ErrInvalidResponse, err)
			}
			exp = t.UTC()
		}
		item := GooglePlaySubscriptionLineItem{
			ProductID:  li.ProductID,
			ExpiryTime: exp,
		}
		if li.AutoRenewingPlan != nil {
			item.AutoRenewing = li.AutoRenewingPlan.AutoRenewEnabled
		}
		if li.OfferDetails != nil {
			item.BasePlanID = li.OfferDetails.BasePlanID
			item.OfferID = li.OfferDetails.OfferID
		}
		items = append(items, item)
	}

	now := v.now()
	revoked := raw.SubscriptionState == GooglePlaySubStatePendingPurchaseCanceled ||
		(raw.CanceledStateContext != nil && (!isJSONNullOrEmpty(raw.CanceledStateContext.DeveloperInitiated) ||
			!isJSONNullOrEmpty(raw.CanceledStateContext.SystemInitiated) ||
			!isJSONNullOrEmpty(raw.CanceledStateContext.Replacement)))
	sub := GooglePlaySubscriptionPurchase{
		Kind:                 raw.Kind,
		PackageName:          v.PackageName,
		PurchaseToken:        purchaseToken,
		RegionCode:           raw.RegionCode,
		StartTime:            startTime,
		SubscriptionState:    raw.SubscriptionState,
		LatestOrderID:        raw.LatestOrderID,
		LinkedPurchaseToken:  raw.LinkedPurchaseToken,
		AcknowledgementState: raw.AcknowledgementState,
		TestPurchase:         !isJSONNullOrEmpty(raw.TestPurchase),
		Revoked:              revoked,
		LineItems:            items,
		verifiedAt:           now,
	}
	if raw.ExternalAccountIDs != nil {
		sub.ExternalAccountID = raw.ExternalAccountIDs.ObfuscatedAccount
		if sub.ExternalAccountID == "" {
			sub.ExternalAccountID = raw.ExternalAccountIDs.ExternalAccountID
		}
		sub.ExternalProfileID = raw.ExternalAccountIDs.ObfuscatedProfile
	}

	if sub.TestPurchase && !v.AllowTestPurchases {
		return sub, fmt.Errorf("%w: test subscriptions are not allowed", ErrEnvironmentMismatch)
	}

	switch sub.SubscriptionState {
	case GooglePlaySubStateActive, GooglePlaySubStateInGracePeriod:
		if !sub.IsActiveAt(now) {
			return sub, fmt.Errorf("%w: subscription expired at %s", ErrPurchaseExpired, sub.ExpiresAt().Format(time.RFC3339))
		}
		return sub, nil
	case GooglePlaySubStateCanceled:
		// A canceled subscription that is developer/system/replacement revoked or past expiry no longer grants access.
		if sub.Revoked {
			return sub, fmt.Errorf("%w: subscription revoked", ErrPurchaseRevoked)
		}
		if !sub.IsActiveAt(now) {
			return sub, fmt.Errorf("%w: canceled subscription expired", ErrPurchaseExpired)
		}
		return sub, nil
	case GooglePlaySubStateExpired:
		return sub, fmt.Errorf("%w: subscription state expired", ErrPurchaseExpired)
	case GooglePlaySubStatePending:
		return sub, fmt.Errorf("%w: subscription state pending", ErrPurchasePending)
	case GooglePlaySubStatePendingPurchaseCanceled:
		return sub, fmt.Errorf("%w: pending subscription canceled", ErrPurchaseRevoked)
	case GooglePlaySubStatePaused, GooglePlaySubStateOnHold:
		return sub, fmt.Errorf("%w: subscription state %s", ErrPurchasePending, sub.SubscriptionState)
	default:
		return sub, fmt.Errorf("%w: unexpected subscriptionState %q", ErrInvalidResponse, sub.SubscriptionState)
	}
}

// ParseRTDN parses a Cloud Pub/Sub push HTTP body carrying a Google Play Real-Time
// Developer Notification and verifies that its packageName matches GooglePlayVerifier.PackageName.
func (v *GooglePlayVerifier) ParseRTDN(body []byte) (GooglePlayNotification, error) {
	if v == nil || strings.TrimSpace(v.PackageName) == "" {
		return GooglePlayNotification{}, fmt.Errorf("%w: PackageName is required", ErrInvalidConfig)
	}
	if len(body) == 0 || len(body) > maxNotificationBodyBytes {
		return GooglePlayNotification{}, fmt.Errorf("%w: invalid Pub/Sub body size", ErrInvalidNotification)
	}
	var env struct {
		Message *struct {
			Data        string            `json:"data"`
			MessageID   string            `json:"messageId"`
			PublishTime string            `json:"publishTime"`
			Attributes  map[string]string `json:"attributes"`
		} `json:"message"`
		Subscription string `json:"subscription"`
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	if err := dec.Decode(&env); err != nil {
		return GooglePlayNotification{}, fmt.Errorf("%w: decode Pub/Sub envelope: %v", ErrInvalidNotification, err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return GooglePlayNotification{}, fmt.Errorf("%w: trailing data in Pub/Sub envelope", ErrInvalidNotification)
	}
	if env.Message == nil || strings.TrimSpace(env.Message.Data) == "" {
		return GooglePlayNotification{}, fmt.Errorf("%w: missing Pub/Sub message.data", ErrInvalidNotification)
	}
	decoded, err := decodeFlexibleBase64(env.Message.Data)
	if err != nil {
		return GooglePlayNotification{}, fmt.Errorf("%w: decode message.data base64: %v", ErrInvalidNotification, err)
	}
	var payload struct {
		Version         string    `json:"version"`
		PackageName     string    `json:"packageName"`
		EventTimeMillis flexInt64 `json:"eventTimeMillis"`
		Sub             *struct {
			Version          string `json:"version"`
			NotificationType int    `json:"notificationType"`
			PurchaseToken    string `json:"purchaseToken"`
			SubscriptionID   string `json:"subscriptionId"`
		} `json:"subscriptionNotification"`
		OneTime *struct {
			Version          string `json:"version"`
			NotificationType int    `json:"notificationType"`
			PurchaseToken    string `json:"purchaseToken"`
			SKU              string `json:"sku"`
		} `json:"oneTimeProductNotification"`
		Voided *struct {
			PurchaseToken string `json:"purchaseToken"`
			OrderID       string `json:"orderId"`
			ProductType   int    `json:"productType"`
			RefundType    int    `json:"refundType"`
		} `json:"voidedPurchaseNotification"`
		Test *struct {
			Version string `json:"version"`
		} `json:"testNotification"`
	}
	if err := json.Unmarshal(decoded, &payload); err != nil {
		return GooglePlayNotification{}, fmt.Errorf("%w: decode DeveloperNotification: %v", ErrInvalidNotification, err)
	}
	if payload.PackageName != v.PackageName {
		return GooglePlayNotification{}, fmt.Errorf("%w: got %q, want %q", ErrPackageMismatch, payload.PackageName, v.PackageName)
	}

	var pubTime time.Time
	if env.Message.PublishTime != "" {
		t, err := time.Parse(time.RFC3339Nano, env.Message.PublishTime)
		if err != nil {
			return GooglePlayNotification{}, fmt.Errorf("%w: invalid publishTime: %v", ErrInvalidNotification, err)
		}
		pubTime = t.UTC()
	}

	n := GooglePlayNotification{
		MessageID:    env.Message.MessageID,
		Subscription: env.Subscription,
		PublishTime:  pubTime,
		Version:      payload.Version,
		PackageName:  payload.PackageName,
		EventTime:    millisToTime(int64(payload.EventTimeMillis)),
	}
	count := 0
	if payload.Sub != nil {
		count++
		if payload.Sub.PurchaseToken == "" || payload.Sub.SubscriptionID == "" {
			return GooglePlayNotification{}, fmt.Errorf("%w: subscriptionNotification missing purchaseToken or subscriptionId", ErrInvalidNotification)
		}
		n.SubNotification = &GooglePlaySubscriptionNotification{
			Version:          payload.Sub.Version,
			NotificationType: payload.Sub.NotificationType,
			PurchaseToken:    payload.Sub.PurchaseToken,
			SubscriptionID:   payload.Sub.SubscriptionID,
		}
	}
	if payload.OneTime != nil {
		count++
		if payload.OneTime.PurchaseToken == "" || payload.OneTime.SKU == "" {
			return GooglePlayNotification{}, fmt.Errorf("%w: oneTimeProductNotification missing purchaseToken or sku", ErrInvalidNotification)
		}
		n.OneTimeProduct = &GooglePlayOneTimeProductNotification{
			Version:          payload.OneTime.Version,
			NotificationType: payload.OneTime.NotificationType,
			PurchaseToken:    payload.OneTime.PurchaseToken,
			SKU:              payload.OneTime.SKU,
		}
	}
	if payload.Voided != nil {
		count++
		if payload.Voided.PurchaseToken == "" || payload.Voided.OrderID == "" {
			return GooglePlayNotification{}, fmt.Errorf("%w: voidedPurchaseNotification missing purchaseToken or orderId", ErrInvalidNotification)
		}
		n.VoidedPurchase = &GooglePlayVoidedPurchaseNotification{
			PurchaseToken: payload.Voided.PurchaseToken,
			OrderID:       payload.Voided.OrderID,
			ProductType:   payload.Voided.ProductType,
			RefundType:    payload.Voided.RefundType,
		}
	}
	if payload.Test != nil {
		count++
		n.Test = &GooglePlayTestNotification{Version: payload.Test.Version}
	}
	if count == 0 {
		return GooglePlayNotification{}, fmt.Errorf("%w: DeveloperNotification has no notification payload", ErrInvalidNotification)
	}
	if count > 1 {
		return GooglePlayNotification{}, fmt.Errorf("%w: DeveloperNotification has multiple notification payloads", ErrInvalidNotification)
	}
	return n, nil
}

// VerifyRTDNToken verifies a Google Cloud Pub/Sub push OIDC Bearer JWT against Google's
// JWKS, checking issuer (https://accounts.google.com or accounts.google.com), audience
// (RTDNAudience), expiry/not-before, asymmetric signature algorithm, and optional
// RTDNServiceAccountEmail with email_verified == true.
func (v *GooglePlayVerifier) VerifyRTDNToken(ctx context.Context, bearerToken string) error {
	if v == nil {
		return fmt.Errorf("%w: verifier is nil", ErrInvalidConfig)
	}
	if v.VerifyPushToken != nil {
		if strings.TrimSpace(bearerToken) == "" {
			return fmt.Errorf("%w: empty bearer token", ErrInvalidNotification)
		}
		if err := v.VerifyPushToken(ctx, bearerToken); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("%w: push token rejected", ErrInvalidNotification)
		}
		return nil
	}
	wantAud := strings.TrimSpace(v.RTDNAudience)
	if wantAud == "" {
		return fmt.Errorf("%w: RTDNAudience or VerifyPushToken is required", ErrInvalidConfig)
	}
	parts := strings.Split(bearerToken, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return fmt.Errorf("%w: malformed bearer JWT", ErrInvalidNotification)
	}
	hdrBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return fmt.Errorf("%w: malformed JWT header", ErrInvalidNotification)
	}
	var hdr struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(hdrBytes, &hdr); err != nil {
		return fmt.Errorf("%w: invalid JWT header JSON", ErrInvalidNotification)
	}
	if hdr.Alg != "RS256" && hdr.Alg != "ES256" && hdr.Alg != "EdDSA" {
		return fmt.Errorf("%w: unsupported JWT algorithm %q", ErrInvalidNotification, hdr.Alg)
	}

	payBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return fmt.Errorf("%w: malformed JWT payload", ErrInvalidNotification)
	}
	var claims struct {
		Iss           string          `json:"iss"`
		Sub           string          `json:"sub"`
		Aud           json.RawMessage `json:"aud"`
		Exp           int64           `json:"exp"`
		Nbf           int64           `json:"nbf"`
		Email         string          `json:"email"`
		EmailVerified bool            `json:"email_verified"`
	}
	if err := json.Unmarshal(payBytes, &claims); err != nil {
		return fmt.Errorf("%w: invalid JWT payload JSON", ErrInvalidNotification)
	}
	if claims.Iss != "https://accounts.google.com" && claims.Iss != "accounts.google.com" {
		return fmt.Errorf("%w: unexpected issuer %q", ErrInvalidNotification, claims.Iss)
	}
	if !jsonAudMatches(claims.Aud, wantAud) {
		return fmt.Errorf("%w: audience mismatch", ErrInvalidNotification)
	}
	now := v.now().Unix()
	leeway := int64(max(v.RTDNLeeway, 0) / time.Second)
	if claims.Exp == 0 || now > claims.Exp+leeway || (claims.Nbf > 0 && now+leeway < claims.Nbf) {
		return fmt.Errorf("%w: bearer JWT expired or not yet valid", ErrInvalidNotification)
	}
	if wantEmail := strings.TrimSpace(v.RTDNServiceAccountEmail); wantEmail != "" {
		if !claims.EmailVerified || !strings.EqualFold(claims.Email, wantEmail) {
			return fmt.Errorf("%w: service account email mismatch", ErrInvalidNotification)
		}
	}

	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return fmt.Errorf("%w: malformed JWT signature", ErrInvalidNotification)
	}
	pub, err := v.googleJWKSKey(ctx, hdr.Kid)
	if err != nil {
		return err
	}
	signingInput := []byte(parts[0] + "." + parts[1])
	digest := sha256.Sum256(signingInput)
	switch hdr.Alg {
	case "RS256":
		k, ok := pub.(*rsa.PublicKey)
		if !ok || rsa.VerifyPKCS1v15(k, crypto.SHA256, digest[:], sigBytes) != nil {
			return fmt.Errorf("%w: invalid RS256 signature", ErrInvalidNotification)
		}
	case "ES256":
		k, ok := pub.(*ecdsa.PublicKey)
		if !ok || verifyES256(k, parts[0]+"."+parts[1], sigBytes) != nil {
			return fmt.Errorf("%w: invalid ES256 signature", ErrInvalidNotification)
		}
	case "EdDSA":
		k, ok := pub.(ed25519.PublicKey)
		if !ok || !ed25519.Verify(k, signingInput, sigBytes) {
			return fmt.Errorf("%w: invalid EdDSA signature", ErrInvalidNotification)
		}
	}
	return nil
}

// RTDNHandler returns an http.Handler for Google Cloud Pub/Sub push webhooks delivering
// Google Play Real-Time Developer Notifications.
//
// HTTP status semantics match Pub/Sub push delivery and retry rules:
//   - 200 OK: verified and onNotification returned nil (Pub/Sub acknowledges the message).
//   - 400 Bad Request: malformed envelope, missing notification payload, or package mismatch.
//   - 401 Unauthorized: missing or invalid Authorization Bearer token when push auth is enabled.
//   - 405 Method Not Allowed: non-POST request.
//   - 413 Request Entity Too Large: body exceeds 1 MiB.
//   - 500 Internal Server Error: misconfigured verifier (including missing push auth without
//     AllowUnauthenticatedRTDN), nil callback, or callback returned an error (Pub/Sub retries).
//   - 503 Service Unavailable: transient JWKS fetch failure while verifying the push token (Pub/Sub retries).
func (v *GooglePlayVerifier) RTDNHandler(onNotification func(context.Context, GooglePlayNotification) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if v == nil || strings.TrimSpace(v.PackageName) == "" || onNotification == nil {
			http.Error(w, "verifier not configured", http.StatusInternalServerError)
			return
		}
		needsAuth := v.VerifyPushToken != nil || strings.TrimSpace(v.RTDNAudience) != "" || strings.TrimSpace(v.RTDNServiceAccountEmail) != ""
		if !needsAuth && !v.AllowUnauthenticatedRTDN {
			http.Error(w, "push authentication not configured", http.StatusInternalServerError)
			return
		}
		if needsAuth {
			bearer, ok := parseBearerHeader(r.Header.Get("Authorization"))
			if !ok {
				http.Error(w, "missing bearer token", http.StatusUnauthorized)
				return
			}
			if err := v.VerifyRTDNToken(r.Context(), bearer); err != nil {
				switch {
				case errors.Is(err, ErrInvalidConfig):
					http.Error(w, "verifier misconfigured", http.StatusInternalServerError)
				case errors.Is(err, ErrInvalidNotification):
					http.Error(w, "unauthorized push notification", http.StatusUnauthorized)
				default:
					http.Error(w, "push token verification temporarily unavailable", http.StatusServiceUnavailable)
				}
				return
			}
		}
		if r.Body == nil {
			http.Error(w, "missing request body", http.StatusBadRequest)
			return
		}
		limited := http.MaxBytesReader(w, r.Body, maxNotificationBodyBytes)
		defer limited.Close()
		raw, err := io.ReadAll(limited)
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "read request body failed", http.StatusBadRequest)
			return
		}
		n, err := v.ParseRTDN(raw)
		if err != nil {
			if errors.Is(err, ErrInvalidConfig) {
				http.Error(w, "verifier misconfigured", http.StatusInternalServerError)
				return
			}
			http.Error(w, "invalid notification", http.StatusBadRequest)
			return
		}
		if err := onNotification(r.Context(), n); err != nil {
			http.Error(w, "notification processing failed", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
}

func (v *GooglePlayVerifier) validateAPIConfig() error {
	if v == nil || !validPathToken(v.PackageName) {
		return fmt.Errorf("%w: PackageName is required and must be a valid path token", ErrInvalidConfig)
	}
	if v.AccessToken == nil {
		if v.ServiceAccount == nil || strings.TrimSpace(v.ServiceAccount.ClientEmail) == "" || v.ServiceAccount.PrivateKey == nil {
			return fmt.Errorf("%w: ServiceAccount or AccessToken is required", ErrInvalidConfig)
		}
	}
	return nil
}

func (v *GooglePlayVerifier) accessToken(ctx context.Context) (string, error) {
	if v.AccessToken != nil {
		tok, err := v.AccessToken(ctx)
		if err != nil {
			return "", fmt.Errorf("storeverify: google play access token: %w", err)
		}
		if strings.TrimSpace(tok) == "" {
			return "", fmt.Errorf("%w: empty access token", ErrInvalidConfig)
		}
		return tok, nil
	}

	v.tokenMu.Lock()
	defer v.tokenMu.Unlock()

	now := v.now()
	if v.cachedToken != "" && now.Before(v.tokenExpiry) {
		return v.cachedToken, nil
	}

	tokenURL := v.tokenURL()
	assertion, err := v.signServiceAccountJWT(now, tokenURL)
	if err != nil {
		return "", err
	}
	form := url.Values{
		"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"},
		"assertion":  {assertion},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("%w: token URL: %v", ErrInvalidConfig, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := v.httpClient().Do(req)
	if err != nil {
		return "", redactedTransportError("google oauth token request", err)
	}
	defer resp.Body.Close()

	raw, err := readBoundedBody(resp.Body, maxStoreResponseBytes)
	if err != nil {
		return "", fmt.Errorf("%w: read oauth token response: %v", ErrInvalidResponse, err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("storeverify: google oauth token HTTP %d", resp.StatusCode)
	}
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("%w: decode oauth token response: %v", ErrInvalidResponse, err)
	}
	if strings.TrimSpace(out.AccessToken) == "" {
		return "", fmt.Errorf("%w: oauth token response missing access_token", ErrInvalidResponse)
	}
	ttl := time.Duration(out.ExpiresIn) * time.Second
	if ttl > googleTokenRefreshSkew {
		ttl -= googleTokenRefreshSkew
	} else if ttl > 0 {
		ttl /= 2
	}
	v.cachedToken = out.AccessToken
	v.tokenExpiry = now.Add(ttl)
	return out.AccessToken, nil
}

func (v *GooglePlayVerifier) signServiceAccountJWT(now time.Time, aud string) (string, error) {
	sa := v.ServiceAccount
	if sa == nil || strings.TrimSpace(sa.ClientEmail) == "" || sa.PrivateKey == nil {
		return "", fmt.Errorf("%w: ServiceAccount requires ClientEmail and PrivateKey", ErrInvalidConfig)
	}
	hdr := map[string]string{
		"alg": "RS256",
		"typ": "JWT",
	}
	if sa.PrivateKeyID != "" {
		hdr["kid"] = sa.PrivateKeyID
	}
	scope := strings.TrimSpace(v.Scope)
	if scope == "" {
		scope = DefaultGooglePlayScope
	}
	claims := map[string]any{
		"iss":   sa.ClientEmail,
		"scope": scope,
		"aud":   aud,
		"iat":   now.Unix(),
		"exp":   now.Add(time.Hour).Unix(),
	}
	hdrJSON, err := json.Marshal(hdr)
	if err != nil {
		return "", err
	}
	claimsJSON, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	signingInput := base64.RawURLEncoding.EncodeToString(hdrJSON) + "." + base64.RawURLEncoding.EncodeToString(claimsJSON)
	digest := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, sa.PrivateKey, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("storeverify: sign service account JWT: %w", err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

func (v *GooglePlayVerifier) doAPI(ctx context.Context, method, endpoint string, body []byte) ([]byte, error) {
	tok, err := v.accessToken(ctx)
	if err != nil {
		return nil, err
	}
	var bodyReader io.Reader
	if len(body) > 0 {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("%w: build request: %v", ErrInvalidConfig, err)
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := v.httpClient().Do(req)
	if err != nil {
		return nil, redactedTransportError("google play API request", err)
	}
	defer resp.Body.Close()

	raw, err := readBoundedBody(resp.Body, maxStoreResponseBytes)
	if err != nil {
		return nil, fmt.Errorf("%w: read google play API response: %v", ErrInvalidResponse, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		apiErr := &GooglePlayAPIError{StatusCode: resp.StatusCode}
		var errDoc struct {
			Error struct {
				Status  string `json:"status"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(raw, &errDoc) == nil {
			apiErr.Status = errDoc.Error.Status
			apiErr.Message = errDoc.Error.Message
		}
		return nil, apiErr
	}
	return raw, nil
}

func (v *GooglePlayVerifier) googleJWKSKey(ctx context.Context, kid string) (crypto.PublicKey, error) {
	v.jwksMu.Lock()
	defer v.jwksMu.Unlock()

	now := v.now()
	age := now.Sub(v.jwksFetched)
	k, ok := v.jwksKeys[kid]
	if v.jwksKeys == nil || age > time.Hour || (!ok && age > 5*time.Minute) {
		if err := v.fetchGoogleJWKSLocked(ctx, now); err != nil {
			return nil, err
		}
		k, ok = v.jwksKeys[kid]
	}
	if !ok {
		return nil, fmt.Errorf("%w: unknown Google JWKS key", ErrInvalidNotification)
	}
	return k, nil
}

func (v *GooglePlayVerifier) fetchGoogleJWKSLocked(ctx context.Context, now time.Time) error {
	jwksURL := strings.TrimSpace(v.RTDNJWKSURL)
	if jwksURL == "" {
		jwksURL = DefaultGoogleJWKSURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jwksURL, nil)
	if err != nil {
		return fmt.Errorf("%w: JWKS URL: %v", ErrInvalidConfig, err)
	}
	resp, err := v.httpClient().Do(req)
	if err != nil {
		return redactedTransportError("google JWKS fetch", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: google JWKS HTTP %d", ErrInvalidResponse, resp.StatusCode)
	}
	raw, err := readBoundedBody(resp.Body, maxStoreResponseBytes)
	if err != nil {
		return fmt.Errorf("%w: read google JWKS: %v", ErrInvalidResponse, err)
	}
	var doc struct {
		Keys []json.RawMessage `json:"keys"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("%w: decode google JWKS: %v", ErrInvalidResponse, err)
	}
	keys := make(map[string]crypto.PublicKey, len(doc.Keys))
	for _, entry := range doc.Keys {
		if pub, kid, err := parseStoreJWK(entry); err == nil && kid != "" {
			keys[kid] = pub
		}
	}
	v.jwksKeys = keys
	v.jwksFetched = now
	return nil
}

func parseStoreJWK(raw []byte) (crypto.PublicKey, string, error) {
	var j struct {
		Kid string `json:"kid"`
		Kty string `json:"kty"`
		Crv string `json:"crv"`
		N   string `json:"n"`
		E   string `json:"e"`
		X   string `json:"x"`
		Y   string `json:"y"`
	}
	if err := json.Unmarshal(raw, &j); err != nil {
		return nil, "", err
	}
	switch j.Kty {
	case "RSA":
		nBytes, err := base64.RawURLEncoding.DecodeString(j.N)
		if err != nil || len(nBytes) == 0 {
			return nil, "", errors.New("invalid RSA modulus")
		}
		eBytes, err := base64.RawURLEncoding.DecodeString(j.E)
		if err != nil || len(eBytes) == 0 || len(eBytes) > 4 {
			return nil, "", errors.New("invalid RSA exponent")
		}
		n := new(big.Int).SetBytes(nBytes)
		e := int(new(big.Int).SetBytes(eBytes).Int64())
		if n.BitLen() < 1024 || e < 3 {
			return nil, "", errors.New("invalid RSA key")
		}
		return &rsa.PublicKey{N: n, E: e}, j.Kid, nil
	case "EC":
		if j.Crv != "P-256" {
			return nil, "", errors.New("unsupported curve")
		}
		xBytes, err := base64.RawURLEncoding.DecodeString(j.X)
		if err != nil || len(xBytes) == 0 || len(xBytes) > 32 {
			return nil, "", errors.New("invalid EC x")
		}
		yBytes, err := base64.RawURLEncoding.DecodeString(j.Y)
		if err != nil || len(yBytes) == 0 || len(yBytes) > 32 {
			return nil, "", errors.New("invalid EC y")
		}
		var uncompressed [65]byte
		uncompressed[0] = 0x04
		copy(uncompressed[33-len(xBytes):33], xBytes)
		copy(uncompressed[65-len(yBytes):65], yBytes)
		pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), uncompressed[:])
		if err != nil {
			return nil, "", err
		}
		return pub, j.Kid, nil
	case "OKP":
		if j.Crv != "Ed25519" {
			return nil, "", errors.New("unsupported OKP curve")
		}
		xBytes, err := base64.RawURLEncoding.DecodeString(j.X)
		if err != nil || len(xBytes) != ed25519.PublicKeySize {
			return nil, "", errors.New("invalid Ed25519 key")
		}
		return ed25519.PublicKey(xBytes), j.Kid, nil
	default:
		return nil, "", errors.New("unsupported key type")
	}
}

func (v *GooglePlayVerifier) baseURL() string {
	if s := strings.TrimRight(strings.TrimSpace(v.BaseURL), "/"); s != "" {
		return s
	}
	return DefaultGooglePlayBaseURL
}

func (v *GooglePlayVerifier) tokenURL() string {
	if s := strings.TrimSpace(v.TokenURL); s != "" {
		return s
	}
	if v.ServiceAccount != nil && strings.TrimSpace(v.ServiceAccount.TokenURL) != "" {
		return strings.TrimSpace(v.ServiceAccount.TokenURL)
	}
	return DefaultGoogleTokenURL
}

var defaultStoreHTTPClient = &http.Client{Timeout: defaultStoreHTTPTimeout}

func (v *GooglePlayVerifier) httpClient() *http.Client {
	if v.HTTPClient != nil {
		return v.HTTPClient
	}
	return defaultStoreHTTPClient
}

func (v *GooglePlayVerifier) now() time.Time {
	if v.Now != nil {
		return v.Now().UTC()
	}
	return time.Now().UTC()
}

func validPathToken(s string) bool {
	if strings.TrimSpace(s) == "" || s == "." || s == ".." {
		return false
	}
	return !strings.ContainsAny(s, " \t\r\n/\\?#")
}

func parseBearerHeader(h string) (string, bool) {
	scheme, tok, ok := strings.Cut(strings.TrimSpace(h), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	tok = strings.TrimSpace(tok)
	return tok, tok != ""
}

func jsonAudMatches(raw json.RawMessage, want string) bool {
	var single string
	if json.Unmarshal(raw, &single) == nil && single == want {
		return true
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		for _, item := range list {
			if item == want {
				return true
			}
		}
	}
	return false
}

func decodeFlexibleBase64(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if b, err := base64.StdEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.RawStdEncoding.DecodeString(s)
}

func isJSONNullOrEmpty(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null"))
}

func readBoundedBody(r io.Reader, limit int64) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("response exceeds %d bytes", limit)
	}
	return raw, nil
}

// redactedTransportError unwraps *url.Error so query parameters (such as API keys or tokens)
// never leak into error messages or logs.
func redactedTransportError(op string, err error) error {
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		return fmt.Errorf("storeverify: %s: %w", op, ue.Err)
	}
	return fmt.Errorf("storeverify: %s failed", op)
}

// flexInt64 unmarshals either a JSON number or a quoted base-10 integer string.
type flexInt64 int64

func (f *flexInt64) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*f = 0
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		if s == "" {
			*f = 0
			return nil
		}
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return err
		}
		*f = flexInt64(v)
		return nil
	}
	var v int64
	if err := json.Unmarshal(trimmed, &v); err != nil {
		return err
	}
	*f = flexInt64(v)
	return nil
}

// flexUint64 unmarshals either a JSON number or a quoted unsigned base-10 integer string.
type flexUint64 uint64

func (f *flexUint64) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*f = 0
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		if s == "" {
			*f = 0
			return nil
		}
		v, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			return err
		}
		*f = flexUint64(v)
		return nil
	}
	var v uint64
	if err := json.Unmarshal(trimmed, &v); err != nil {
		return err
	}
	*f = flexUint64(v)
	return nil
}
