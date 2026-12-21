// Package storeverify is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package storeverify provides NSGo-free server-side store receipt verification
// and webhook handling:
//   - Apple App Store StoreKit 2 signed transactions (JWS), App Store Server
//     Notifications V2 against Apple Root CA - G3, and ES256 promotional offers
//     (AppStore).
//   - Google Play Billing Android Publisher v3 product and subscription
//     verification, OAuth2 service-account token exchange, and Cloud Pub/Sub
//     Real-Time Developer Notifications (GooglePlayVerifier).
//   - Steam Microtransactions (ISteamMicroTxn) transaction initiation,
//     finalization, query, and verification (SteamMicroTxnVerifier).
package storeverify

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"slices"
	"strings"
	"time"
)

// Environment identifies the App Store environment reported inside a signed transaction, renewal info or notification.
type Environment string

const (
	// EnvProduction is the live App Store environment.
	EnvProduction Environment = "Production"
	// EnvSandbox is the App Store Sandbox environment (TestFlight and sandbox Apple Accounts).
	EnvSandbox Environment = "Sandbox"
	// EnvXcode is Xcode's local StoreKit Testing environment. Never include EnvXcode
	// in a production server's AppStore.Environments: local Xcode JWS tokens do not
	// chain to Apple Root CA - G3.
	EnvXcode Environment = "Xcode"
)

// Sentinel errors returned (wrapped with context) by AppStore verification and signing methods.
var (
	// ErrInvalidConfig reports a missing or invalid verifier/signer configuration.
	ErrInvalidConfig = errors.New("storeverify: invalid configuration")
	// ErrInvalidJWS reports a malformed JWS, unsupported algorithm, corrupt payload or failed signature check.
	ErrInvalidJWS = errors.New("storeverify: invalid JWS")
	// ErrInvalidChain reports an x5c certificate chain that is missing, wrong length, missing Apple's OIDs, expired, broken or not anchored in a trusted root.
	ErrInvalidChain = errors.New("storeverify: invalid certificate chain")
	// ErrBundleMismatch reports a payload whose bundleId does not match AppStore.BundleID.
	ErrBundleMismatch = errors.New("storeverify: bundle ID mismatch")
	// ErrAppAppleIDMismatch reports a payload whose appAppleId does not match AppStore.AppAppleID.
	ErrAppAppleIDMismatch = errors.New("storeverify: app Apple ID mismatch")
	// ErrEnvironmentMismatch reports a payload whose environment is not permitted by AppStore.Environments.
	ErrEnvironmentMismatch = errors.New("storeverify: environment not allowed")
	// ErrInvalidOffer reports invalid inputs to SignPromotionalOffer or ParseOfferKey.
	ErrInvalidOffer = errors.New("storeverify: invalid promotional offer")
)

// Apple PKI extension OIDs required on App Store JWS x5c chains.
var (
	// oidAppleAppStoreReceiptSigning marks an Apple App Store receipt/JWS leaf signing certificate.
	oidAppleAppStoreReceiptSigning = asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 11, 1}
	// oidAppleWWDRIntermediate marks an Apple Worldwide Developer Relations intermediate CA certificate.
	oidAppleWWDRIntermediate = asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 2, 1}
)

// AppStore verifies Apple App Store StoreKit 2 JWS transactions and Server Notifications V2
// payloads, and signs subscription promotional offers for one app.
//
// An AppStore value is safe for concurrent use by multiple goroutines once configured.
type AppStore struct {
	// BundleID is the app's bundle identifier (for example "com.example.game"). Required.
	BundleID string
	// AppAppleID is the app's numeric identifier in App Store Connect. Required when
	// verifying Production notifications, and checked whenever both AppAppleID and
	// the payload's appAppleId are non-zero.
	AppAppleID int64
	// Environments lists the App Store environments accepted by this verifier.
	// When empty, only EnvProduction is accepted (fail closed against Sandbox and Xcode).
	Environments []Environment
	// Roots holds the trusted root certificates for x5c verification.
	// When nil, the embedded Apple Root CA - G3 certificate is used.
	Roots *x509.CertPool
	// Now overrides the current time for certificate checks when a payload carries no
	// signedDate and for promotional offer timestamps. Nil uses time.Now.
	Now func() time.Time
}

// Transaction is a verified App Store StoreKit 2 transaction decoded from a JWS payload.
type Transaction struct {
	TransactionID         string
	OriginalTransactionID string
	WebOrderLineItemID    string
	BundleID              string
	ProductID             string
	SubscriptionGroupID   string
	PurchaseDate          time.Time
	OriginalPurchaseDate  time.Time
	ExpiresDate           time.Time
	RevocationDate        time.Time
	SignedDate            time.Time
	Quantity              int
	Type                  string
	AppAccountToken       string
	InAppOwnershipType    string
	Environment           Environment
	TransactionReason     string
	Storefront            string
	StorefrontID          string
	Price                 int64
	Currency              string
	OfferType             int
	OfferIdentifier       string
	OfferDiscountType     string
	RevocationReason      *int
	IsUpgraded            bool
	AppAppleID            int64
}

// RenewalInfo is a verified App Store subscription renewal info decoded from a JWS payload.
type RenewalInfo struct {
	OriginalTransactionID       string
	AutoRenewProductID          string
	ProductID                   string
	AutoRenewStatus             int
	ExpirationIntent            int
	GracePeriodExpiresDate      time.Time
	IsInBillingRetryPeriod      bool
	OfferIdentifier             string
	OfferType                   int
	OfferDiscountType           string
	PriceIncreaseStatus         *int
	SignedDate                  time.Time
	Environment                 Environment
	RecentSubscriptionStartDate time.Time
	RenewalDate                 time.Time
	RenewalPrice                int64
	Currency                    string
	EligibleWinBackOfferIDs     []string
}

type jwsHeader struct {
	Alg string   `json:"alg"`
	Kid string   `json:"kid"`
	X5C []string `json:"x5c"`
}

type rawTransaction struct {
	TransactionID         string `json:"transactionId"`
	OriginalTransactionID string `json:"originalTransactionId"`
	WebOrderLineItemID    string `json:"webOrderLineItemId"`
	BundleID              string `json:"bundleId"`
	ProductID             string `json:"productId"`
	SubscriptionGroupID   string `json:"subscriptionGroupIdentifier"`
	PurchaseDate          int64  `json:"purchaseDate"`
	OriginalPurchaseDate  int64  `json:"originalPurchaseDate"`
	ExpiresDate           int64  `json:"expiresDate"`
	RevocationDate        int64  `json:"revocationDate"`
	SignedDate            int64  `json:"signedDate"`
	Quantity              int    `json:"quantity"`
	Type                  string `json:"type"`
	AppAccountToken       string `json:"appAccountToken"`
	InAppOwnershipType    string `json:"inAppOwnershipType"`
	Environment           string `json:"environment"`
	TransactionReason     string `json:"transactionReason"`
	Storefront            string `json:"storefront"`
	StorefrontID          string `json:"storefrontId"`
	Price                 int64  `json:"price"`
	Currency              string `json:"currency"`
	OfferType             int    `json:"offerType"`
	OfferIdentifier       string `json:"offerIdentifier"`
	OfferDiscountType     string `json:"offerDiscountType"`
	RevocationReason      *int   `json:"revocationReason"`
	IsUpgraded            bool   `json:"isUpgraded"`
	AppAppleID            int64  `json:"appAppleId"`
}

type rawRenewalInfo struct {
	OriginalTransactionID       string   `json:"originalTransactionId"`
	AutoRenewProductID          string   `json:"autoRenewProductId"`
	ProductID                   string   `json:"productId"`
	AutoRenewStatus             int      `json:"autoRenewStatus"`
	ExpirationIntent            int      `json:"expirationIntent"`
	GracePeriodExpiresDate      int64    `json:"gracePeriodExpiresDate"`
	IsInBillingRetryPeriod      bool     `json:"isInBillingRetryPeriod"`
	OfferIdentifier             string   `json:"offerIdentifier"`
	OfferType                   int      `json:"offerType"`
	OfferDiscountType           string   `json:"offerDiscountType"`
	PriceIncreaseStatus         *int     `json:"priceIncreaseStatus"`
	SignedDate                  int64    `json:"signedDate"`
	Environment                 string   `json:"environment"`
	RecentSubscriptionStartDate int64    `json:"recentSubscriptionStartDate"`
	RenewalDate                 int64    `json:"renewalDate"`
	RenewalPrice                int64    `json:"renewalPrice"`
	Currency                    string   `json:"currency"`
	EligibleWinBackOfferIDs     []string `json:"eligibleWinBackOfferIds"`
}

// VerifyTransaction verifies a StoreKit 2 JWS transaction string against the x5c certificate
// chain, Apple's OIDs, trusted roots, ES256 signature, BundleID, AppAppleID (when present)
// and allowed Environments, and returns the decoded Transaction.
func (a *AppStore) VerifyTransaction(jws string) (Transaction, error) {
	if a == nil || strings.TrimSpace(a.BundleID) == "" {
		return Transaction{}, fmt.Errorf("%w: BundleID is required", ErrInvalidConfig)
	}
	var raw rawTransaction
	if err := a.verifyJWS(jws, &raw, func() (Environment, int64) {
		return Environment(raw.Environment), raw.SignedDate
	}); err != nil {
		return Transaction{}, err
	}
	if raw.BundleID != a.BundleID {
		return Transaction{}, fmt.Errorf("%w: got %q, want %q", ErrBundleMismatch, raw.BundleID, a.BundleID)
	}
	env := Environment(raw.Environment)
	if !a.allowsEnv(env) {
		return Transaction{}, fmt.Errorf("%w: %q", ErrEnvironmentMismatch, raw.Environment)
	}
	if a.AppAppleID != 0 && raw.AppAppleID != 0 && raw.AppAppleID != a.AppAppleID {
		return Transaction{}, fmt.Errorf("%w: got %d, want %d", ErrAppAppleIDMismatch, raw.AppAppleID, a.AppAppleID)
	}
	if raw.TransactionID == "" || raw.ProductID == "" {
		return Transaction{}, fmt.Errorf("%w: transaction missing transactionId or productId", ErrInvalidJWS)
	}

	var revReason *int
	if raw.RevocationReason != nil {
		v := *raw.RevocationReason
		revReason = &v
	}

	return Transaction{
		TransactionID:         raw.TransactionID,
		OriginalTransactionID: raw.OriginalTransactionID,
		WebOrderLineItemID:    raw.WebOrderLineItemID,
		BundleID:              raw.BundleID,
		ProductID:             raw.ProductID,
		SubscriptionGroupID:   raw.SubscriptionGroupID,
		PurchaseDate:          millisToTime(raw.PurchaseDate),
		OriginalPurchaseDate:  millisToTime(raw.OriginalPurchaseDate),
		ExpiresDate:           millisToTime(raw.ExpiresDate),
		RevocationDate:        millisToTime(raw.RevocationDate),
		SignedDate:            millisToTime(raw.SignedDate),
		Quantity:              raw.Quantity,
		Type:                  raw.Type,
		AppAccountToken:       raw.AppAccountToken,
		InAppOwnershipType:    raw.InAppOwnershipType,
		Environment:           env,
		TransactionReason:     raw.TransactionReason,
		Storefront:            raw.Storefront,
		StorefrontID:          raw.StorefrontID,
		Price:                 raw.Price,
		Currency:              raw.Currency,
		OfferType:             raw.OfferType,
		OfferIdentifier:       raw.OfferIdentifier,
		OfferDiscountType:     raw.OfferDiscountType,
		RevocationReason:      revReason,
		IsUpgraded:            raw.IsUpgraded,
		AppAppleID:            raw.AppAppleID,
	}, nil
}

// VerifyRenewalInfo verifies an App Store JWS subscription renewal info payload and returns the decoded RenewalInfo.
func (a *AppStore) VerifyRenewalInfo(jws string) (RenewalInfo, error) {
	if a == nil || strings.TrimSpace(a.BundleID) == "" {
		return RenewalInfo{}, fmt.Errorf("%w: BundleID is required", ErrInvalidConfig)
	}
	var raw rawRenewalInfo
	if err := a.verifyJWS(jws, &raw, func() (Environment, int64) {
		return Environment(raw.Environment), raw.SignedDate
	}); err != nil {
		return RenewalInfo{}, err
	}
	env := Environment(raw.Environment)
	if !a.allowsEnv(env) {
		return RenewalInfo{}, fmt.Errorf("%w: %q", ErrEnvironmentMismatch, raw.Environment)
	}
	if raw.OriginalTransactionID == "" || raw.ProductID == "" {
		return RenewalInfo{}, fmt.Errorf("%w: renewal info missing originalTransactionId or productId", ErrInvalidJWS)
	}

	var priceInc *int
	if raw.PriceIncreaseStatus != nil {
		v := *raw.PriceIncreaseStatus
		priceInc = &v
	}

	return RenewalInfo{
		OriginalTransactionID:       raw.OriginalTransactionID,
		AutoRenewProductID:          raw.AutoRenewProductID,
		ProductID:                   raw.ProductID,
		AutoRenewStatus:             raw.AutoRenewStatus,
		ExpirationIntent:            raw.ExpirationIntent,
		GracePeriodExpiresDate:      millisToTime(raw.GracePeriodExpiresDate),
		IsInBillingRetryPeriod:      raw.IsInBillingRetryPeriod,
		OfferIdentifier:             raw.OfferIdentifier,
		OfferType:                   raw.OfferType,
		OfferDiscountType:           raw.OfferDiscountType,
		PriceIncreaseStatus:         priceInc,
		SignedDate:                  millisToTime(raw.SignedDate),
		Environment:                 env,
		RecentSubscriptionStartDate: millisToTime(raw.RecentSubscriptionStartDate),
		RenewalDate:                 millisToTime(raw.RenewalDate),
		RenewalPrice:                raw.RenewalPrice,
		Currency:                    raw.Currency,
		EligibleWinBackOfferIDs:     slices.Clone(raw.EligibleWinBackOfferIDs),
	}, nil
}

// verifyJWS parses and verifies a compact JWS into dst. meta returns the payload's declared
// environment and signedDate (ms since Unix epoch) after dst has been unmarshaled.
func (a *AppStore) verifyJWS(jws string, dst any, meta func() (Environment, int64)) error {
	if jws == "" || strings.ContainsAny(jws, " \t\r\n") {
		return fmt.Errorf("%w: empty or whitespace-containing JWS", ErrInvalidJWS)
	}
	parts := strings.Split(jws, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return fmt.Errorf("%w: expected 3 dot-separated JWS parts", ErrInvalidJWS)
	}

	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return fmt.Errorf("%w: header base64: %v", ErrInvalidJWS, err)
	}
	var hdr jwsHeader
	hdrDec := json.NewDecoder(bytes.NewReader(headerBytes))
	hdrDec.DisallowUnknownFields()
	if err := hdrDec.Decode(&hdr); err != nil {
		return fmt.Errorf("%w: header JSON: %v", ErrInvalidJWS, err)
	}
	if err := hdrDec.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("%w: unexpected trailing data in header JSON", ErrInvalidJWS)
	}
	if hdr.Alg != "ES256" {
		return fmt.Errorf("%w: unsupported algorithm %q (want ES256)", ErrInvalidJWS, hdr.Alg)
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return fmt.Errorf("%w: payload base64: %v", ErrInvalidJWS, err)
	}
	if err := json.Unmarshal(payloadBytes, dst); err != nil {
		return fmt.Errorf("%w: payload JSON: %v", ErrInvalidJWS, err)
	}

	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return fmt.Errorf("%w: signature base64: %v", ErrInvalidJWS, err)
	}

	env, signedDateMs := meta()

	// Xcode local StoreKit Testing emits JWS tokens with no x5c certificate chain
	// (typically header {"alg":"ES256","kid":"Apple_Xcode_Key"}). Only permit skipping
	// x5c verification when the payload explicitly declares EnvXcode AND the caller
	// opted into EnvXcode in AppStore.Environments. Production and Sandbox JWS tokens
	// always require a full x5c chain anchored to a trusted root.
	if len(hdr.X5C) == 0 {
		if env == EnvXcode {
			if !a.allowsEnv(EnvXcode) {
				return fmt.Errorf("%w: %q", ErrEnvironmentMismatch, env)
			}
			if len(sigBytes) == 0 {
				return fmt.Errorf("%w: empty signature", ErrInvalidJWS)
			}
			return nil
		}
		return fmt.Errorf("%w: missing x5c certificate chain", ErrInvalidChain)
	}

	effectiveTime := a.now()
	if signedDateMs > 0 {
		effectiveTime = time.UnixMilli(signedDateMs).UTC()
	}

	leafPub, err := a.verifyChain(hdr.X5C, effectiveTime)
	if err != nil {
		return err
	}
	if err := verifyES256(leafPub, parts[0]+"."+parts[1], sigBytes); err != nil {
		return err
	}
	return nil
}

// verifyChain validates Apple's 3-certificate x5c chain [leaf, intermediate, root]
// against a.roots(), enforcing Apple's receipt signing and WWDR intermediate OIDs.
// The root certificate inside x5c[2] is never trusted directly.
func (a *AppStore) verifyChain(x5c []string, effectiveTime time.Time) (*ecdsa.PublicKey, error) {
	if len(x5c) != 3 {
		return nil, fmt.Errorf("%w: expected 3 certificates in x5c, got %d", ErrInvalidChain, len(x5c))
	}
	certs := make([]*x509.Certificate, 3)
	for i, b64 := range x5c {
		der, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return nil, fmt.Errorf("%w: x5c[%d] base64: %v", ErrInvalidChain, i, err)
		}
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			return nil, fmt.Errorf("%w: x5c[%d] parse: %v", ErrInvalidChain, i, err)
		}
		certs[i] = cert
	}

	leaf, intermediate := certs[0], certs[1]
	if !hasExtensionOID(leaf, oidAppleAppStoreReceiptSigning) {
		return nil, fmt.Errorf("%w: leaf certificate missing Apple App Store signing OID %s", ErrInvalidChain, oidAppleAppStoreReceiptSigning)
	}
	if !hasExtensionOID(intermediate, oidAppleWWDRIntermediate) {
		return nil, fmt.Errorf("%w: intermediate certificate missing Apple WWDR OID %s", ErrInvalidChain, oidAppleWWDRIntermediate)
	}

	leafPub, ok := leaf.PublicKey.(*ecdsa.PublicKey)
	if !ok || leafPub.Curve != elliptic.P256() {
		return nil, fmt.Errorf("%w: leaf public key is not ECDSA P-256", ErrInvalidChain)
	}

	intermediates := x509.NewCertPool()
	intermediates.AddCert(intermediate)

	chains, err := leaf.Verify(x509.VerifyOptions{
		Roots:         a.roots(),
		Intermediates: intermediates,
		CurrentTime:   effectiveTime,
		// App Store signing leaves are not TLS server certificates; Go defaults
		// an empty KeyUsages slice to ExtKeyUsageServerAuth, which rejects them.
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidChain, err)
	}

	// Ensure the verified path actually traverses leaf -> intermediate -> trusted root,
	// so a decoy intermediate carrying the WWDR OID cannot mask a direct root-signed leaf.
	matched := slices.ContainsFunc(chains, func(chain []*x509.Certificate) bool {
		return len(chain) == 3 && chain[0].Equal(leaf) && chain[1].Equal(intermediate)
	})
	if !matched {
		return nil, fmt.Errorf("%w: verified chain does not match leaf -> intermediate -> trusted root", ErrInvalidChain)
	}

	return leafPub, nil
}

func hasExtensionOID(cert *x509.Certificate, oid asn1.ObjectIdentifier) bool {
	for _, ext := range cert.Extensions {
		if ext.Id.Equal(oid) {
			return true
		}
	}
	return false
}

// verifyES256 checks a JWS RFC 7518 ES256 signature (raw 64-byte R || S) over signingInput.
func verifyES256(pub *ecdsa.PublicKey, signingInput string, sig []byte) error {
	if len(sig) != 64 {
		return fmt.Errorf("%w: ES256 signature must be 64 bytes, got %d", ErrInvalidJWS, len(sig))
	}
	r := new(big.Int).SetBytes(sig[:32])
	s := new(big.Int).SetBytes(sig[32:])
	digest := sha256.Sum256([]byte(signingInput))
	if !ecdsa.Verify(pub, digest[:], r, s) {
		return fmt.Errorf("%w: invalid ES256 signature", ErrInvalidJWS)
	}
	return nil
}

func (a *AppStore) roots() *x509.CertPool {
	if a.Roots != nil {
		return a.Roots
	}
	return DefaultRoots()
}

func (a *AppStore) allowsEnv(env Environment) bool {
	if env == "" {
		return false
	}
	if len(a.Environments) == 0 {
		return env == EnvProduction
	}
	return slices.Contains(a.Environments, env)
}

func (a *AppStore) now() time.Time {
	if a.Now != nil {
		return a.Now().UTC()
	}
	return time.Now().UTC()
}

func millisToTime(ms int64) time.Time {
	if ms == 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}
