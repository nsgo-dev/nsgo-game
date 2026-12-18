package storeverify_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify"
)

const (
	testBundleID      = "com.example.nsgogame"
	testAppAppleID    = int64(6449012345)
	testAccountID     = "0123456789abcdef0123456789abcdef"
	appleRootG3SHA256 = "63343abfb89a6a03ebb57e9b3f5fa7be7c4f5c756f3017b3a8c488c3653e9179"
)

var (
	oidLeafSigning      = asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 11, 1}
	oidWWDRIntermediate = asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 2, 1}
)

type testPKI struct {
	rootKey, interKey, leafKey    *ecdsa.PrivateKey
	rootCert, interCert, leafCert *x509.Certificate
	rootPool                      *x509.CertPool
	rootPEM                       []byte
}

type pkiOptions struct {
	omitLeafOID      bool
	omitInterOID     bool
	leafCurve        elliptic.Curve
	leafNotBefore    time.Time
	leafNotAfter     time.Time
	leafSignedByRoot bool
}

func newTestPKI(t *testing.T, opts pkiOptions) *testPKI {
	t.Helper()
	notBefore := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	notAfter := time.Date(2035, 1, 1, 0, 0, 0, 0, time.UTC)
	leafNotBefore := opts.leafNotBefore
	if leafNotBefore.IsZero() {
		leafNotBefore = notBefore
	}
	leafNotAfter := opts.leafNotAfter
	if leafNotAfter.IsZero() {
		leafNotAfter = notAfter
	}
	leafCurve := opts.leafCurve
	if leafCurve == nil {
		leafCurve = elliptic.P256()
	}

	rootKey, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	rootTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Test Apple Root CA - G3", Organization: []string{"Test PKI"}},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	rootDER, err := x509.CreateCertificate(rand.Reader, rootTmpl, rootTmpl, &rootKey.PublicKey, rootKey)
	if err != nil {
		t.Fatal(err)
	}
	rootCert, err := x509.ParseCertificate(rootDER)
	if err != nil {
		t.Fatal(err)
	}

	interKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	interTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(2),
		Subject:               pkix.Name{CommonName: "Test Apple Worldwide Developer Relations CA"},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	if !opts.omitInterOID {
		interTmpl.ExtraExtensions = append(interTmpl.ExtraExtensions, pkix.Extension{Id: oidWWDRIntermediate, Value: []byte{0x05, 0x00}})
	}
	interDER, err := x509.CreateCertificate(rand.Reader, interTmpl, rootCert, &interKey.PublicKey, rootKey)
	if err != nil {
		t.Fatal(err)
	}
	interCert, err := x509.ParseCertificate(interDER)
	if err != nil {
		t.Fatal(err)
	}

	leafKey, err := ecdsa.GenerateKey(leafCurve, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leafTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(3),
		Subject:               pkix.Name{CommonName: "Test Mac App Store and iTunes Store Receipt Signing"},
		NotBefore:             leafNotBefore,
		NotAfter:              leafNotAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  false,
	}
	if !opts.omitLeafOID {
		leafTmpl.ExtraExtensions = append(leafTmpl.ExtraExtensions, pkix.Extension{Id: oidLeafSigning, Value: []byte{0x05, 0x00}})
	}
	signerCert, signerKey := interCert, interKey
	if opts.leafSignedByRoot {
		signerCert, signerKey = rootCert, rootKey
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, signerCert, &leafKey.PublicKey, signerKey)
	if err != nil {
		t.Fatal(err)
	}
	leafCert, err := x509.ParseCertificate(leafDER)
	if err != nil {
		t.Fatal(err)
	}

	pool := x509.NewCertPool()
	pool.AddCert(rootCert)
	rootPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: rootDER})

	return &testPKI{
		rootKey:   rootKey,
		interKey:  interKey,
		leafKey:   leafKey,
		rootCert:  rootCert,
		interCert: interCert,
		leafCert:  leafCert,
		rootPool:  pool,
		rootPEM:   rootPEM,
	}
}

func (p *testPKI) x5c() []string {
	return []string{
		base64.StdEncoding.EncodeToString(p.leafCert.Raw),
		base64.StdEncoding.EncodeToString(p.interCert.Raw),
		base64.StdEncoding.EncodeToString(p.rootCert.Raw),
	}
}

func signJWS(t *testing.T, key *ecdsa.PrivateKey, header map[string]any, payload any) string {
	t.Helper()
	hBytes, err := json.Marshal(header)
	if err != nil {
		t.Fatal(err)
	}
	pBytes, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	hEnc := base64.RawURLEncoding.EncodeToString(hBytes)
	pEnc := base64.RawURLEncoding.EncodeToString(pBytes)
	signingInput := hEnc + "." + pEnc
	digest := sha256.Sum256([]byte(signingInput))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	partLen := (key.Curve.Params().BitSize + 7) / 8
	sig := make([]byte, 2*partLen)
	r.FillBytes(sig[:partLen])
	s.FillBytes(sig[partLen:])
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func (p *testPKI) sign(t *testing.T, payload any) string {
	t.Helper()
	return signJWS(t, p.leafKey, map[string]any{"alg": "ES256", "x5c": p.x5c()}, payload)
}

// TestGenerateFixtures regenerates testdata/ recorded fixtures when GENERATE_STOREVERIFY_FIXTURES=1.
func TestGenerateFixtures(t *testing.T) {
	if os.Getenv("GENERATE_STOREVERIFY_FIXTURES") != "1" {
		return
	}
	dir := "testdata"
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	pki := newTestPKI(t, pkiOptions{})
	if err := os.WriteFile(filepath.Join(dir, "test_root_ca.cert.txt"), pki.rootPEM, 0o644); err != nil {
		t.Fatal(err)
	}

	acctToken := accounts.AppAccountToken(testAccountID)
	signedMs := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC).UnixMilli()
	expiresMs := time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC).UnixMilli()
	revokedMs := time.Date(2026, 6, 16, 8, 30, 0, 0, time.UTC).UnixMilli()

	// 1. Sandbox consumable transaction JWS.
	sandboxTx := map[string]any{
		"transactionId":         "2000000812345678",
		"originalTransactionId": "2000000812345678",
		"bundleId":              testBundleID,
		"productId":             "com.example.coins.100",
		"purchaseDate":          signedMs,
		"originalPurchaseDate":  signedMs,
		"signedDate":            signedMs,
		"quantity":              2,
		"type":                  "Consumable",
		"appAccountToken":       acctToken,
		"inAppOwnershipType":    "PURCHASED",
		"environment":           "Sandbox",
		"transactionReason":     "PURCHASE",
		"storefront":            "USA",
		"storefrontId":          "143441",
		"price":                 1990,
		"currency":              "USD",
	}
	writeFixture(t, filepath.Join(dir, "sandbox_transaction.jws"), pki.sign(t, sandboxTx))

	// 2. Xcode StoreKit Testing transaction JWS (header has kid "Apple_Xcode_Key" and no x5c).
	xcodeKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	xcodeTx := map[string]any{
		"transactionId":         "1000000000000001",
		"originalTransactionId": "1000000000000001",
		"bundleId":              testBundleID,
		"productId":             "com.example.noads",
		"purchaseDate":          signedMs,
		"originalPurchaseDate":  signedMs,
		"signedDate":            signedMs,
		"quantity":              1,
		"type":                  "Non-Consumable",
		"appAccountToken":       acctToken,
		"inAppOwnershipType":    "PURCHASED",
		"environment":           "Xcode",
		"transactionReason":     "PURCHASE",
		"storefront":            "USA",
		"storefrontId":          "143441",
	}
	writeFixture(t, filepath.Join(dir, "xcode_transaction.jws"), signJWS(t, xcodeKey, map[string]any{"alg": "ES256", "kid": "Apple_Xcode_Key"}, xcodeTx))

	// 3. Notification V2: REFUND (consumable revoked with reason 0).
	refundTx := map[string]any{
		"transactionId":         "2000000812345678",
		"originalTransactionId": "2000000812345678",
		"bundleId":              testBundleID,
		"productId":             "com.example.coins.100",
		"purchaseDate":          signedMs,
		"originalPurchaseDate":  signedMs,
		"revocationDate":        revokedMs,
		"revocationReason":      0,
		"signedDate":            revokedMs,
		"quantity":              2,
		"type":                  "Consumable",
		"appAccountToken":       acctToken,
		"inAppOwnershipType":    "PURCHASED",
		"environment":           "Sandbox",
		"transactionReason":     "PURCHASE",
	}
	refundNotif := map[string]any{
		"notificationType": "REFUND",
		"notificationUUID": "9c6a0c8d-7d50-4f7c-8c5a-3b1e0a4c1001",
		"version":          "2.0",
		"signedDate":       revokedMs,
		"data": map[string]any{
			"bundleId":              testBundleID,
			"bundleVersion":         "42",
			"environment":           "Sandbox",
			"signedTransactionInfo": pki.sign(t, refundTx),
		},
	}
	writeFixture(t, filepath.Join(dir, "notification_refund.jws"), pki.sign(t, refundNotif))

	// 4. Notification V2: DID_RENEW (auto-renewable subscription).
	renewTx := map[string]any{
		"transactionId":               "2000000899990002",
		"originalTransactionId":       "2000000899990001",
		"webOrderLineItemId":          "2000000011112222",
		"bundleId":                    testBundleID,
		"productId":                   "com.example.pass.monthly",
		"subscriptionGroupIdentifier": "21482910",
		"purchaseDate":                signedMs,
		"originalPurchaseDate":        signedMs - int64(30*24*time.Hour/time.Millisecond),
		"expiresDate":                 expiresMs,
		"signedDate":                  signedMs,
		"quantity":                    1,
		"type":                        "Auto-Renewable Subscription",
		"appAccountToken":             acctToken,
		"inAppOwnershipType":          "PURCHASED",
		"environment":                 "Sandbox",
		"transactionReason":           "RENEWAL",
	}
	renewInfo := map[string]any{
		"originalTransactionId":       "2000000899990001",
		"autoRenewProductId":          "com.example.pass.monthly",
		"productId":                   "com.example.pass.monthly",
		"autoRenewStatus":             1,
		"signedDate":                  signedMs,
		"environment":                 "Sandbox",
		"recentSubscriptionStartDate": signedMs - int64(30*24*time.Hour/time.Millisecond),
		"renewalDate":                 expiresMs,
		"renewalPrice":                4990,
		"currency":                    "USD",
	}
	didRenewNotif := map[string]any{
		"notificationType": "DID_RENEW",
		"subtype":          "BILLING_RECOVERY",
		"notificationUUID": "9c6a0c8d-7d50-4f7c-8c5a-3b1e0a4c1002",
		"version":          "2.0",
		"signedDate":       signedMs,
		"data": map[string]any{
			"bundleId":              testBundleID,
			"bundleVersion":         "42",
			"environment":           "Sandbox",
			"status":                1,
			"signedTransactionInfo": pki.sign(t, renewTx),
			"signedRenewalInfo":     pki.sign(t, renewInfo),
		},
	}
	writeFixture(t, filepath.Join(dir, "notification_did_renew.jws"), pki.sign(t, didRenewNotif))

	// 5. Notification V2: EXPIRED / VOLUNTARY.
	expiredTx := map[string]any{
		"transactionId":               "2000000899990002",
		"originalTransactionId":       "2000000899990001",
		"webOrderLineItemId":          "2000000011112222",
		"bundleId":                    testBundleID,
		"productId":                   "com.example.pass.monthly",
		"subscriptionGroupIdentifier": "21482910",
		"purchaseDate":                signedMs,
		"originalPurchaseDate":        signedMs - int64(30*24*time.Hour/time.Millisecond),
		"expiresDate":                 expiresMs,
		"signedDate":                  expiresMs,
		"quantity":                    1,
		"type":                        "Auto-Renewable Subscription",
		"appAccountToken":             acctToken,
		"inAppOwnershipType":          "PURCHASED",
		"environment":                 "Sandbox",
		"transactionReason":           "RENEWAL",
	}
	expiredRenewalInfo := map[string]any{
		"originalTransactionId": "2000000899990001",
		"autoRenewProductId":    "com.example.pass.monthly",
		"productId":             "com.example.pass.monthly",
		"autoRenewStatus":       0,
		"expirationIntent":      1,
		"signedDate":            expiresMs,
		"environment":           "Sandbox",
	}
	expiredNotif := map[string]any{
		"notificationType": "EXPIRED",
		"subtype":          "VOLUNTARY",
		"notificationUUID": "9c6a0c8d-7d50-4f7c-8c5a-3b1e0a4c1003",
		"version":          "2.0",
		"signedDate":       expiresMs,
		"data": map[string]any{
			"bundleId":              testBundleID,
			"bundleVersion":         "42",
			"environment":           "Sandbox",
			"status":                2,
			"signedTransactionInfo": pki.sign(t, expiredTx),
			"signedRenewalInfo":     pki.sign(t, expiredRenewalInfo),
		},
	}
	writeFixture(t, filepath.Join(dir, "notification_expired.jws"), pki.sign(t, expiredNotif))
}

func writeFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func fixtureRootPool(t *testing.T) *x509.CertPool {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "test_root_ca.cert.txt"))
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(b) {
		t.Fatal("failed to parse test_root_ca.cert.txt")
	}
	return pool
}

func TestEmbeddedAppleRootCAG3(t *testing.T) {
	cert := storeverify.AppleRootCAG3()
	if cert == nil {
		t.Fatal("AppleRootCAG3 returned nil")
	}
	if cert.Subject.CommonName != "Apple Root CA - G3" {
		t.Fatalf("CN = %q, want Apple Root CA - G3", cert.Subject.CommonName)
	}
	sum := sha256.Sum256(cert.Raw)
	if got := hex.EncodeToString(sum[:]); got != appleRootG3SHA256 {
		t.Fatalf("SHA-256 = %s, want %s", got, appleRootG3SHA256)
	}
	if storeverify.DefaultRoots() == nil {
		t.Fatal("DefaultRoots returned nil")
	}
}

func TestVerifyTransactionRecordedSandboxFixture(t *testing.T) {
	jws := readFixture(t, "sandbox_transaction.jws")
	v := &storeverify.AppStore{
		BundleID:     testBundleID,
		Environments: []storeverify.Environment{storeverify.EnvSandbox},
		Roots:        fixtureRootPool(t),
	}

	tx, err := v.VerifyTransaction(jws)
	if err != nil {
		t.Fatalf("VerifyTransaction: %v", err)
	}
	if tx.TransactionID != "2000000812345678" ||
		tx.OriginalTransactionID != "2000000812345678" ||
		tx.BundleID != testBundleID ||
		tx.ProductID != "com.example.coins.100" ||
		tx.Quantity != 2 ||
		tx.Type != "Consumable" ||
		tx.Environment != storeverify.EnvSandbox ||
		tx.AppAccountToken != accounts.AppAccountToken(testAccountID) ||
		tx.Price != 1990 ||
		tx.Currency != "USD" ||
		tx.SignedDate.IsZero() ||
		!tx.RevocationDate.IsZero() {
		t.Fatalf("unexpected decoded transaction: %+v", tx)
	}

	// Wrong bundle ID.
	wrongBundle := *v
	wrongBundle.BundleID = "com.example.other"
	if _, err := wrongBundle.VerifyTransaction(jws); !errors.Is(err, storeverify.ErrBundleMismatch) {
		t.Fatalf("wrong bundle: got %v, want ErrBundleMismatch", err)
	}

	// Wrong environment (default is Production only).
	prodOnly := &storeverify.AppStore{BundleID: testBundleID, Roots: fixtureRootPool(t)}
	if _, err := prodOnly.VerifyTransaction(jws); !errors.Is(err, storeverify.ErrEnvironmentMismatch) {
		t.Fatalf("wrong environment (default prod): got %v, want ErrEnvironmentMismatch", err)
	}

	// Unknown root: embedded Apple Root CA - G3 must reject the test-rooted fixture.
	realRootVerifier := &storeverify.AppStore{
		BundleID:     testBundleID,
		Environments: []storeverify.Environment{storeverify.EnvSandbox},
	}
	if _, err := realRootVerifier.VerifyTransaction(jws); !errors.Is(err, storeverify.ErrInvalidChain) {
		t.Fatalf("unknown root: got %v, want ErrInvalidChain", err)
	}

	// Tampered payload: modify quantity from 2 to 99 without re-signing.
	parts := strings.Split(jws, ".")
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	tamperedPayload := strings.Replace(string(payloadBytes), `"quantity":2`, `"quantity":99`, 1)
	if tamperedPayload == string(payloadBytes) {
		t.Fatal("failed to tamper payload")
	}
	tampered := parts[0] + "." + base64.RawURLEncoding.EncodeToString([]byte(tamperedPayload)) + "." + parts[2]
	if _, err := v.VerifyTransaction(tampered); !errors.Is(err, storeverify.ErrInvalidJWS) {
		t.Fatalf("tampered payload: got %v, want ErrInvalidJWS", err)
	}

	// Tampered signature: flip one byte.
	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatal(err)
	}
	sigBytes[0] ^= 0xff
	tamperedSig := parts[0] + "." + parts[1] + "." + base64.RawURLEncoding.EncodeToString(sigBytes)
	if _, err := v.VerifyTransaction(tamperedSig); !errors.Is(err, storeverify.ErrInvalidJWS) {
		t.Fatalf("tampered signature: got %v, want ErrInvalidJWS", err)
	}
}

func TestVerifyTransactionRecordedXcodeFixture(t *testing.T) {
	jws := readFixture(t, "xcode_transaction.jws")

	// Accepted only when EnvXcode is explicitly listed.
	v := &storeverify.AppStore{
		BundleID:     testBundleID,
		Environments: []storeverify.Environment{storeverify.EnvXcode},
	}
	tx, err := v.VerifyTransaction(jws)
	if err != nil {
		t.Fatalf("VerifyTransaction(Xcode): %v", err)
	}
	if tx.TransactionID != "1000000000000001" ||
		tx.ProductID != "com.example.noads" ||
		tx.Environment != storeverify.EnvXcode ||
		tx.AppAccountToken != accounts.AppAccountToken(testAccountID) {
		t.Fatalf("unexpected Xcode tx: %+v", tx)
	}

	// Rejected by default Production-only verifier.
	prod := &storeverify.AppStore{BundleID: testBundleID}
	if _, err := prod.VerifyTransaction(jws); !errors.Is(err, storeverify.ErrEnvironmentMismatch) {
		t.Fatalf("Xcode on Production verifier: got %v, want ErrEnvironmentMismatch", err)
	}

	// Rejected by Sandbox-only verifier.
	sandbox := &storeverify.AppStore{BundleID: testBundleID, Environments: []storeverify.Environment{storeverify.EnvSandbox}}
	if _, err := sandbox.VerifyTransaction(jws); !errors.Is(err, storeverify.ErrEnvironmentMismatch) {
		t.Fatalf("Xcode on Sandbox verifier: got %v, want ErrEnvironmentMismatch", err)
	}

	// Rejected on wrong bundle even when EnvXcode is enabled.
	wrongBundle := &storeverify.AppStore{BundleID: "com.example.other", Environments: []storeverify.Environment{storeverify.EnvXcode}}
	if _, err := wrongBundle.VerifyTransaction(jws); !errors.Is(err, storeverify.ErrBundleMismatch) {
		t.Fatalf("Xcode wrong bundle: got %v, want ErrBundleMismatch", err)
	}

	// Allowing EnvXcode alongside EnvSandbox must NEVER let a Sandbox JWS bypass x5c checks.
	mixed := &storeverify.AppStore{
		BundleID:     testBundleID,
		Environments: []storeverify.Environment{storeverify.EnvSandbox, storeverify.EnvXcode},
	}
	sandboxNoX5C := readFixture(t, "sandbox_transaction.jws")
	parts := strings.Split(sandboxNoX5C, ".")
	noX5CHdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"ES256","kid":"forged"}`))
	if _, err := mixed.VerifyTransaction(noX5CHdr + "." + parts[1] + "." + parts[2]); !errors.Is(err, storeverify.ErrInvalidChain) {
		t.Fatalf("Sandbox without x5c when EnvXcode enabled: got %v, want ErrInvalidChain", err)
	}
}

func TestVerifyTransactionChainAndAlgorithmFailures(t *testing.T) {
	signedMs := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC).UnixMilli()
	payload := map[string]any{
		"transactionId":         "90001",
		"originalTransactionId": "90001",
		"bundleId":              testBundleID,
		"productId":             "com.example.coins.100",
		"purchaseDate":          signedMs,
		"signedDate":            signedMs,
		"quantity":              1,
		"type":                  "Consumable",
		"environment":           "Sandbox",
	}

	validPKI := newTestPKI(t, pkiOptions{})
	otherPKI := newTestPKI(t, pkiOptions{})
	noLeafOID := newTestPKI(t, pkiOptions{omitLeafOID: true})
	noInterOID := newTestPKI(t, pkiOptions{omitInterOID: true})
	p384Leaf := newTestPKI(t, pkiOptions{leafCurve: elliptic.P384()})
	directRootLeaf := newTestPKI(t, pkiOptions{leafSignedByRoot: true})
	expiredLeaf := newTestPKI(t, pkiOptions{
		leafNotBefore: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
		leafNotAfter:  time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	})

	cases := []struct {
		name    string
		roots   *x509.CertPool
		jws     string
		wantErr error
	}{
		{
			name:    "unknown root in x5c",
			roots:   validPKI.rootPool,
			jws:     otherPKI.sign(t, payload),
			wantErr: storeverify.ErrInvalidChain,
		},
		{
			name:    "broken chain (leaf from PKI A, intermediate from PKI B)",
			roots:   validPKI.rootPool,
			jws:     signJWS(t, otherPKI.leafKey, map[string]any{"alg": "ES256", "x5c": []string{otherPKI.x5c()[0], validPKI.x5c()[1], validPKI.x5c()[2]}}, payload),
			wantErr: storeverify.ErrInvalidChain,
		},
		{
			name:    "too few certs in x5c",
			roots:   validPKI.rootPool,
			jws:     signJWS(t, validPKI.leafKey, map[string]any{"alg": "ES256", "x5c": validPKI.x5c()[:2]}, payload),
			wantErr: storeverify.ErrInvalidChain,
		},
		{
			name:    "too many certs in x5c",
			roots:   validPKI.rootPool,
			jws:     signJWS(t, validPKI.leafKey, map[string]any{"alg": "ES256", "x5c": append(validPKI.x5c(), validPKI.x5c()[2])}, payload),
			wantErr: storeverify.ErrInvalidChain,
		},
		{
			name:    "missing leaf Apple signing OID",
			roots:   noLeafOID.rootPool,
			jws:     noLeafOID.sign(t, payload),
			wantErr: storeverify.ErrInvalidChain,
		},
		{
			name:    "missing intermediate WWDR OID",
			roots:   noInterOID.rootPool,
			jws:     noInterOID.sign(t, payload),
			wantErr: storeverify.ErrInvalidChain,
		},
		{
			name:    "leaf directly signed by root bypassing intermediate",
			roots:   directRootLeaf.rootPool,
			jws:     directRootLeaf.sign(t, payload),
			wantErr: storeverify.ErrInvalidChain,
		},
		{
			name:    "leaf key not P-256",
			roots:   p384Leaf.rootPool,
			jws:     p384Leaf.sign(t, payload),
			wantErr: storeverify.ErrInvalidChain,
		},
		{
			name:    "expired leaf at signedDate",
			roots:   expiredLeaf.rootPool,
			jws:     expiredLeaf.sign(t, payload),
			wantErr: storeverify.ErrInvalidChain,
		},
		{
			name:    "unsupported alg none",
			roots:   validPKI.rootPool,
			jws:     signJWS(t, validPKI.leafKey, map[string]any{"alg": "none", "x5c": validPKI.x5c()}, payload),
			wantErr: storeverify.ErrInvalidJWS,
		},
		{
			name:    "unsupported alg RS256",
			roots:   validPKI.rootPool,
			jws:     signJWS(t, validPKI.leafKey, map[string]any{"alg": "RS256", "x5c": validPKI.x5c()}, payload),
			wantErr: storeverify.ErrInvalidJWS,
		},
		{
			name:    "critical header extension rejected",
			roots:   validPKI.rootPool,
			jws:     signJWS(t, validPKI.leafKey, map[string]any{"alg": "ES256", "x5c": validPKI.x5c(), "crit": []string{"exp"}}, payload),
			wantErr: storeverify.ErrInvalidJWS,
		},
		{
			name:    "unexpected b64 header rejected",
			roots:   validPKI.rootPool,
			jws:     signJWS(t, validPKI.leafKey, map[string]any{"alg": "ES256", "x5c": validPKI.x5c(), "b64": false}, payload),
			wantErr: storeverify.ErrInvalidJWS,
		},
		{
			name:    "unexpected jwk header rejected",
			roots:   validPKI.rootPool,
			jws:     signJWS(t, validPKI.leafKey, map[string]any{"alg": "ES256", "x5c": validPKI.x5c(), "jwk": map[string]any{"kty": "EC"}}, payload),
			wantErr: storeverify.ErrInvalidJWS,
		},
		{
			name:    "malformed JWS (2 parts)",
			roots:   validPKI.rootPool,
			jws:     "abc.def",
			wantErr: storeverify.ErrInvalidJWS,
		},
		{
			name:    "whitespace in JWS",
			roots:   validPKI.rootPool,
			jws:     validPKI.sign(t, payload) + "\n",
			wantErr: storeverify.ErrInvalidJWS,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := &storeverify.AppStore{
				BundleID:     testBundleID,
				Environments: []storeverify.Environment{storeverify.EnvSandbox},
				Roots:        tc.roots,
			}
			if _, err := v.VerifyTransaction(tc.jws); !errors.Is(err, tc.wantErr) {
				t.Fatalf("got %v, want %v", err, tc.wantErr)
			}
		})
	}

	// ASN.1 DER signature (not 64-byte JWS r||s) must be rejected.
	t.Run("DER signature rejected", func(t *testing.T) {
		hBytes, _ := json.Marshal(map[string]any{"alg": "ES256", "x5c": validPKI.x5c()})
		pBytes, _ := json.Marshal(payload)
		input := base64.RawURLEncoding.EncodeToString(hBytes) + "." + base64.RawURLEncoding.EncodeToString(pBytes)
		digest := sha256.Sum256([]byte(input))
		derSig, err := ecdsa.SignASN1(rand.Reader, validPKI.leafKey, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		v := &storeverify.AppStore{BundleID: testBundleID, Environments: []storeverify.Environment{storeverify.EnvSandbox}, Roots: validPKI.rootPool}
		if _, err := v.VerifyTransaction(input + "." + base64.RawURLEncoding.EncodeToString(derSig)); !errors.Is(err, storeverify.ErrInvalidJWS) {
			t.Fatalf("got %v, want ErrInvalidJWS", err)
		}
	})

	// When signedDate is absent, certificate validity is checked against AppStore.Now.
	t.Run("AppStore.Now fallback without signedDate", func(t *testing.T) {
		noSignedDate := map[string]any{
			"transactionId":         "90002",
			"originalTransactionId": "90002",
			"bundleId":              testBundleID,
			"productId":             "com.example.coins.100",
			"purchaseDate":          signedMs,
			"quantity":              1,
			"type":                  "Consumable",
			"environment":           "Sandbox",
		}
		jws := expiredLeaf.sign(t, noSignedDate)
		inWindow := &storeverify.AppStore{
			BundleID:     testBundleID,
			Environments: []storeverify.Environment{storeverify.EnvSandbox},
			Roots:        expiredLeaf.rootPool,
			Now:          func() time.Time { return time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC) },
		}
		if _, err := inWindow.VerifyTransaction(jws); err != nil {
			t.Fatalf("valid at Now: unexpected error %v", err)
		}
		pastExpiry := *inWindow
		pastExpiry.Now = func() time.Time { return time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC) }
		if _, err := pastExpiry.VerifyTransaction(jws); !errors.Is(err, storeverify.ErrInvalidChain) {
			t.Fatalf("expired at Now: got %v, want ErrInvalidChain", err)
		}
	})

	// AppAppleID mismatch on Transaction is rejected when both verifier and payload set it.
	t.Run("AppAppleID mismatch on transaction", func(t *testing.T) {
		withAppID := map[string]any{
			"transactionId":         "90003",
			"originalTransactionId": "90003",
			"bundleId":              testBundleID,
			"productId":             "com.example.coins.100",
			"purchaseDate":          signedMs,
			"signedDate":            signedMs,
			"quantity":              1,
			"type":                  "Consumable",
			"environment":           "Sandbox",
			"appAppleId":            testAppAppleID,
		}
		jws := validPKI.sign(t, withAppID)
		v := &storeverify.AppStore{
			BundleID:     testBundleID,
			AppAppleID:   9999,
			Environments: []storeverify.Environment{storeverify.EnvSandbox},
			Roots:        validPKI.rootPool,
		}
		if _, err := v.VerifyTransaction(jws); !errors.Is(err, storeverify.ErrAppAppleIDMismatch) {
			t.Fatalf("got %v, want ErrAppAppleIDMismatch", err)
		}
	})
}

func TestVerifyNotificationRecordedFixtures(t *testing.T) {
	v := &storeverify.AppStore{
		BundleID:     testBundleID,
		Environments: []storeverify.Environment{storeverify.EnvSandbox},
		Roots:        fixtureRootPool(t),
	}

	t.Run("REFUND", func(t *testing.T) {
		n, err := v.VerifyNotification(readFixture(t, "notification_refund.jws"))
		if err != nil {
			t.Fatalf("VerifyNotification(REFUND): %v", err)
		}
		if n.NotificationType != storeverify.NotificationRefund ||
			n.NotificationUUID != "9c6a0c8d-7d50-4f7c-8c5a-3b1e0a4c1001" ||
			n.Version != "2.0" ||
			n.Environment != storeverify.EnvSandbox ||
			n.BundleID != testBundleID ||
			n.Transaction == nil ||
			n.RenewalInfo != nil {
			t.Fatalf("unexpected REFUND notification: %+v", n)
		}
		if n.Transaction.TransactionID != "2000000812345678" ||
			n.Transaction.ProductID != "com.example.coins.100" ||
			n.Transaction.RevocationDate.IsZero() ||
			n.Transaction.RevocationReason == nil ||
			*n.Transaction.RevocationReason != 0 {
			t.Fatalf("unexpected REFUND transaction: %+v", n.Transaction)
		}
	})

	t.Run("DID_RENEW", func(t *testing.T) {
		n, err := v.VerifyNotification(readFixture(t, "notification_did_renew.jws"))
		if err != nil {
			t.Fatalf("VerifyNotification(DID_RENEW): %v", err)
		}
		if n.NotificationType != storeverify.NotificationDidRenew ||
			n.Subtype != storeverify.SubtypeBillingRecovery ||
			n.Status != 1 ||
			n.Transaction == nil ||
			n.RenewalInfo == nil {
			t.Fatalf("unexpected DID_RENEW notification: %+v", n)
		}
		if n.Transaction.ProductID != "com.example.pass.monthly" ||
			n.Transaction.ExpiresDate.IsZero() ||
			n.RenewalInfo.AutoRenewStatus != 1 ||
			n.RenewalInfo.RenewalPrice != 4990 ||
			n.RenewalInfo.Currency != "USD" {
			t.Fatalf("unexpected DID_RENEW inner payloads: tx=%+v ri=%+v", n.Transaction, n.RenewalInfo)
		}
	})

	t.Run("EXPIRED", func(t *testing.T) {
		n, err := v.VerifyNotification(readFixture(t, "notification_expired.jws"))
		if err != nil {
			t.Fatalf("VerifyNotification(EXPIRED): %v", err)
		}
		if n.NotificationType != storeverify.NotificationExpired ||
			n.Subtype != storeverify.SubtypeVoluntary ||
			n.Status != 2 ||
			n.Transaction == nil ||
			n.RenewalInfo == nil {
			t.Fatalf("unexpected EXPIRED notification: %+v", n)
		}
		if n.RenewalInfo.ExpirationIntent != 1 || n.RenewalInfo.AutoRenewStatus != 0 {
			t.Fatalf("unexpected EXPIRED renewal info: %+v", n.RenewalInfo)
		}
	})
}

func TestVerifyNotificationEdgeCasesAndProductionAppAppleID(t *testing.T) {
	pki := newTestPKI(t, pkiOptions{})
	signedMs := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC).UnixMilli()

	// Production TEST notification checks AppAppleID.
	prodTestJWS := pki.sign(t, map[string]any{
		"notificationType": "TEST",
		"notificationUUID": "00000000-0000-4000-8000-000000000001",
		"version":          "2.0",
		"signedDate":       signedMs,
		"data": map[string]any{
			"appAppleId":  testAppAppleID,
			"bundleId":    testBundleID,
			"environment": "Production",
		},
	})

	// Missing AppAppleID in verifier config -> ErrInvalidConfig.
	noAppID := &storeverify.AppStore{BundleID: testBundleID, Roots: pki.rootPool}
	if _, err := noAppID.VerifyNotification(prodTestJWS); !errors.Is(err, storeverify.ErrInvalidConfig) {
		t.Fatalf("missing AppAppleID: got %v, want ErrInvalidConfig", err)
	}

	// Wrong AppAppleID -> ErrAppAppleIDMismatch.
	wrongAppID := &storeverify.AppStore{BundleID: testBundleID, AppAppleID: 9999, Roots: pki.rootPool}
	if _, err := wrongAppID.VerifyNotification(prodTestJWS); !errors.Is(err, storeverify.ErrAppAppleIDMismatch) {
		t.Fatalf("wrong AppAppleID: got %v, want ErrAppAppleIDMismatch", err)
	}

	// Matching AppAppleID -> succeeds with nil Transaction and nil RenewalInfo.
	prod := &storeverify.AppStore{BundleID: testBundleID, AppAppleID: testAppAppleID, Roots: pki.rootPool}
	n, err := prod.VerifyNotification(prodTestJWS)
	if err != nil || n.NotificationType != storeverify.NotificationTest || n.Transaction != nil || n.RenewalInfo != nil {
		t.Fatalf("TEST notification: %+v, err=%v", n, err)
	}

	// Tampered inner signedTransactionInfo must fail.
	badInnerTx := pki.sign(t, map[string]any{
		"notificationType": "REFUND",
		"notificationUUID": "00000000-0000-4000-8000-000000000002",
		"version":          "2.0",
		"signedDate":       signedMs,
		"data": map[string]any{
			"appAppleId":            testAppAppleID,
			"bundleId":              testBundleID,
			"environment":           "Production",
			"signedTransactionInfo": "not.a.validjws",
		},
	})
	if _, err := prod.VerifyNotification(badInnerTx); !errors.Is(err, storeverify.ErrInvalidJWS) {
		t.Fatalf("bad inner tx: got %v, want ErrInvalidJWS", err)
	}

	// RENEWAL_EXTENSION / SUMMARY notification (summary instead of data).
	summaryJWS := pki.sign(t, map[string]any{
		"notificationType": "RENEWAL_EXTENSION",
		"subtype":          "SUMMARY",
		"notificationUUID": "00000000-0000-4000-8000-000000000004",
		"version":          "2.0",
		"signedDate":       signedMs,
		"summary": map[string]any{
			"requestIdentifier":      "req-1",
			"environment":            "Production",
			"appAppleId":             testAppAppleID,
			"bundleId":               testBundleID,
			"productId":              "com.example.pass.monthly",
			"storefrontCountryCodes": []string{"USA", "JPN"},
			"succeededCount":         12,
			"failedCount":            1,
		},
	})
	sumN, err := prod.VerifyNotification(summaryJWS)
	if err != nil || sumN.Summary == nil || sumN.Summary.SucceededCount != 12 || sumN.Summary.FailedCount != 1 {
		t.Fatalf("SUMMARY notification: %+v, err=%v", sumN, err)
	}

	// Unsupported notification version must fail.
	v1JWS := pki.sign(t, map[string]any{
		"notificationType": "TEST",
		"notificationUUID": "00000000-0000-4000-8000-000000000005",
		"version":          "1.0",
		"signedDate":       signedMs,
		"data": map[string]any{
			"appAppleId":  testAppAppleID,
			"bundleId":    testBundleID,
			"environment": "Production",
		},
	})
	if _, err := prod.VerifyNotification(v1JWS); !errors.Is(err, storeverify.ErrInvalidJWS) {
		t.Fatalf("v1 notification: got %v, want ErrInvalidJWS", err)
	}

	// Tampered inner signedRenewalInfo must fail.
	badInnerRenewal := pki.sign(t, map[string]any{
		"notificationType": "DID_RENEW",
		"notificationUUID": "00000000-0000-4000-8000-000000000006",
		"version":          "2.0",
		"signedDate":       signedMs,
		"data": map[string]any{
			"appAppleId":        testAppAppleID,
			"bundleId":          testBundleID,
			"environment":       "Production",
			"signedRenewalInfo": "bad.renewal.jws",
		},
	})
	if _, err := prod.VerifyNotification(badInnerRenewal); !errors.Is(err, storeverify.ErrInvalidJWS) {
		t.Fatalf("bad inner renewal: got %v, want ErrInvalidJWS", err)
	}

	// Payload carrying both data and summary must be rejected.
	bothDataAndSummary := pki.sign(t, map[string]any{
		"notificationType": "TEST",
		"notificationUUID": "00000000-0000-4000-8000-000000000007",
		"version":          "2.0",
		"signedDate":       signedMs,
		"data": map[string]any{
			"appAppleId":  testAppAppleID,
			"bundleId":    testBundleID,
			"environment": "Production",
		},
		"summary": map[string]any{
			"appAppleId":  testAppAppleID,
			"bundleId":    testBundleID,
			"environment": "Production",
		},
	})
	if _, err := prod.VerifyNotification(bothDataAndSummary); !errors.Is(err, storeverify.ErrInvalidJWS) {
		t.Fatalf("both data and summary: got %v, want ErrInvalidJWS", err)
	}

	// Inner transaction with different environment than outer notification must fail even when both environments are enabled.
	mixed := &storeverify.AppStore{
		BundleID:     testBundleID,
		AppAppleID:   testAppAppleID,
		Environments: []storeverify.Environment{storeverify.EnvProduction, storeverify.EnvSandbox},
		Roots:        pki.rootPool,
	}
	sandboxInnerTx := pki.sign(t, map[string]any{
		"transactionId":         "123",
		"originalTransactionId": "123",
		"bundleId":              testBundleID,
		"productId":             "com.example.coins.100",
		"purchaseDate":          signedMs,
		"signedDate":            signedMs,
		"quantity":              1,
		"type":                  "Consumable",
		"environment":           "Sandbox",
	})
	mismatchedEnvNotif := pki.sign(t, map[string]any{
		"notificationType": "REFUND",
		"notificationUUID": "00000000-0000-4000-8000-000000000003",
		"version":          "2.0",
		"signedDate":       signedMs,
		"data": map[string]any{
			"appAppleId":            testAppAppleID,
			"bundleId":              testBundleID,
			"environment":           "Production",
			"signedTransactionInfo": sandboxInnerTx,
		},
	})
	if _, err := mixed.VerifyNotification(mismatchedEnvNotif); !errors.Is(err, storeverify.ErrEnvironmentMismatch) {
		t.Fatalf("mismatched inner env: got %v, want ErrEnvironmentMismatch", err)
	}
}

func TestNotificationHandlerRetrySemantics(t *testing.T) {
	v := &storeverify.AppStore{
		BundleID:     testBundleID,
		Environments: []storeverify.Environment{storeverify.EnvSandbox},
		Roots:        fixtureRootPool(t),
	}
	refundJWS := readFixture(t, "notification_refund.jws")
	validBody, _ := json.Marshal(map[string]string{"signedPayload": refundJWS})

	t.Run("200 OK when callback succeeds", func(t *testing.T) {
		var got storeverify.Notification
		h := v.NotificationHandler(func(_ context.Context, n storeverify.Notification) error {
			got = n
			return nil
		})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/webhooks/apple", bytes.NewReader(validBody))
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || got.NotificationType != storeverify.NotificationRefund {
			t.Fatalf("status=%d type=%q", rec.Code, got.NotificationType)
		}
	})

	t.Run("500 when callback returns transient error so Apple retries", func(t *testing.T) {
		h := v.NotificationHandler(func(_ context.Context, _ storeverify.Notification) error {
			return errors.New("database unavailable")
		})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/webhooks/apple", bytes.NewReader(validBody))
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status=%d, want 500", rec.Code)
		}
	})

	t.Run("400 on verification failure without calling callback", func(t *testing.T) {
		called := false
		// Default roots (Apple Root CA - G3) rejects test-rooted fixture.
		strict := &storeverify.AppStore{BundleID: testBundleID, Environments: []storeverify.Environment{storeverify.EnvSandbox}}
		h := strict.NotificationHandler(func(_ context.Context, _ storeverify.Notification) error {
			called = true
			return nil
		})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/webhooks/apple", bytes.NewReader(validBody))
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest || called {
			t.Fatalf("status=%d called=%v, want 400 and called=false", rec.Code, called)
		}
	})

	t.Run("400 on bad JSON, unknown fields, nil body or empty signedPayload", func(t *testing.T) {
		h := v.NotificationHandler(func(_ context.Context, _ storeverify.Notification) error { return nil })
		unknownFieldBody := fmt.Sprintf(`{"signedPayload":%q,"extra":true}`, refundJWS)
		for _, body := range []string{`{`, `{}`, `{"signedPayload":""}`, `{"signedPayload":"a"}{"extra":1}`, unknownFieldBody} {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/webhooks/apple", strings.NewReader(body))
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("body %q: status=%d, want 400", body, rec.Code)
			}
		}
		rec := httptest.NewRecorder()
		req := &http.Request{Method: http.MethodPost, Body: nil}
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("nil body: status=%d, want 400", rec.Code)
		}
	})

	t.Run("405 on GET", func(t *testing.T) {
		h := v.NotificationHandler(func(_ context.Context, _ storeverify.Notification) error { return nil })
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/webhooks/apple", nil)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPost {
			t.Fatalf("status=%d allow=%q", rec.Code, rec.Header().Get("Allow"))
		}
	})

	t.Run("413 on oversized body", func(t *testing.T) {
		h := v.NotificationHandler(func(_ context.Context, _ storeverify.Notification) error { return nil })
		oversized := `{"signedPayload":"` + strings.Repeat("a", 1<<20) + `"}`
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/webhooks/apple", strings.NewReader(oversized))
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("oversized status=%d, want 413", rec.Code)
		}
	})

	t.Run("500 on misconfigured verifier or nil callback", func(t *testing.T) {
		misconfigured := &storeverify.AppStore{}
		rec := httptest.NewRecorder()
		misconfigured.NotificationHandler(func(_ context.Context, _ storeverify.Notification) error { return nil }).
			ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/webhooks/apple", bytes.NewReader(validBody)))
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("misconfigured status=%d, want 500", rec.Code)
		}

		rec2 := httptest.NewRecorder()
		v.NotificationHandler(nil).ServeHTTP(rec2, httptest.NewRequest(http.MethodPost, "/webhooks/apple", bytes.NewReader(validBody)))
		if rec2.Code != http.StatusInternalServerError {
			t.Fatalf("nil callback status=%d, want 500", rec2.Code)
		}
	})
}

func TestSignPromotionalOfferAndParseOfferKey(t *testing.T) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	p8PEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})

	key, err := storeverify.ParseOfferKey("ABC123DEF4", p8PEM)
	if err != nil {
		t.Fatalf("ParseOfferKey(PKCS8): %v", err)
	}
	if key.KeyID != "ABC123DEF4" {
		t.Fatalf("KeyID = %q", key.KeyID)
	}

	// SEC 1 EC PRIVATE KEY PEM also parses.
	sec1, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := storeverify.ParseOfferKey("ABC123DEF4", pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: sec1})); err != nil {
		t.Fatalf("ParseOfferKey(SEC1): %v", err)
	}

	fixedNow := time.Date(2026, 6, 15, 12, 34, 56, 789_000_000, time.UTC)
	app := &storeverify.AppStore{
		BundleID: testBundleID,
		Now:      func() time.Time { return fixedNow },
	}

	token := accounts.AppAccountToken(testAccountID)
	offer1, err := app.SignPromotionalOffer(key, "com.example.pass.monthly", "winback_50", strings.ToUpper(token))
	if err != nil {
		t.Fatalf("SignPromotionalOffer: %v", err)
	}
	if offer1.ID != "winback_50" ||
		offer1.KeyID != "ABC123DEF4" ||
		offer1.Timestamp != fixedNow.UnixMilli() ||
		offer1.Nonce != strings.ToLower(offer1.Nonce) ||
		len(offer1.Nonce) != 36 {
		t.Fatalf("unexpected offer: %+v", offer1)
	}

	// Independently verify the ASN.1 DER ECDSA signature against Apple's exact U+2063-joined payload.
	wantPayload := strings.Join([]string{
		testBundleID,
		"ABC123DEF4",
		"com.example.pass.monthly",
		"winback_50",
		token,
		offer1.Nonce,
		strconv.FormatInt(offer1.Timestamp, 10),
	}, "\u2063")
	digest := sha256.Sum256([]byte(wantPayload))
	if !ecdsa.VerifyASN1(&priv.PublicKey, digest[:], offer1.Signature) {
		t.Fatal("ASN.1 DER signature failed independent verification")
	}

	// Second call produces a fresh nonce.
	offer2, err := app.SignPromotionalOffer(key, "com.example.pass.monthly", "winback_50", "")
	if err != nil {
		t.Fatalf("SignPromotionalOffer(empty token): %v", err)
	}
	if offer2.Nonce == offer1.Nonce {
		t.Fatal("nonces must be unique per call")
	}
	emptyPayload := strings.Join([]string{
		testBundleID,
		"ABC123DEF4",
		"com.example.pass.monthly",
		"winback_50",
		"",
		offer2.Nonce,
		strconv.FormatInt(offer2.Timestamp, 10),
	}, "\u2063")
	emptyDigest := sha256.Sum256([]byte(emptyPayload))
	if !ecdsa.VerifyASN1(&priv.PublicKey, emptyDigest[:], offer2.Signature) {
		t.Fatal("ASN.1 DER signature with empty appAccountToken failed verification")
	}

	// JSON wire compatibility with core.PromotionalOffer field names.
	wire, err := json.Marshal(offer1)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		ID, KeyID, Nonce string
		Signature        []byte
		Timestamp        int64
	}
	if err := json.Unmarshal(wire, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.ID != offer1.ID || decoded.KeyID != offer1.KeyID || decoded.Nonce != offer1.Nonce || !bytes.Equal(decoded.Signature, offer1.Signature) || decoded.Timestamp != offer1.Timestamp {
		t.Fatalf("JSON round-trip mismatch: %+v", decoded)
	}

	// Validation errors.
	if _, err := app.SignPromotionalOffer(key, "com.example.pass.monthly", "winback", testAccountID); !errors.Is(err, storeverify.ErrInvalidOffer) {
		t.Fatalf("raw 32-hex account ID accepted as UUID: %v", err)
	}
	if _, err := app.SignPromotionalOffer(key, "", "winback", token); !errors.Is(err, storeverify.ErrInvalidOffer) {
		t.Fatalf("empty productID: %v", err)
	}
	if _, err := app.SignPromotionalOffer(key, "prod\u2063inject", "winback", token); !errors.Is(err, storeverify.ErrInvalidOffer) {
		t.Fatalf("separator injection in productID: %v", err)
	}
	if _, err := app.SignPromotionalOffer(storeverify.OfferKey{KeyID: "   ", PrivateKey: priv}, "prod", "winback", token); !errors.Is(err, storeverify.ErrInvalidOffer) {
		t.Fatalf("whitespace KeyID accepted: %v", err)
	}
	zeroDKey := storeverify.OfferKey{
		KeyID:      "ABC123DEF4",
		PrivateKey: &ecdsa.PrivateKey{PublicKey: ecdsa.PublicKey{Curve: elliptic.P256()}},
	}
	if _, err := app.SignPromotionalOffer(zeroDKey, "prod", "winback", token); !errors.Is(err, storeverify.ErrInvalidOffer) {
		t.Fatalf("nil-D P-256 key accepted: %v", err)
	}
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	rsaDER, _ := x509.MarshalPKCS8PrivateKey(rsaKey)
	if _, err := storeverify.ParseOfferKey("KEY1", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: rsaDER})); !errors.Is(err, storeverify.ErrInvalidOffer) {
		t.Fatalf("RSA key accepted: %v", err)
	}
	p384, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	p384DER, _ := x509.MarshalPKCS8PrivateKey(p384)
	if _, err := storeverify.ParseOfferKey("KEY1", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: p384DER})); !errors.Is(err, storeverify.ErrInvalidOffer) {
		t.Fatalf("P-384 key accepted: %v", err)
	}
	if _, err := storeverify.ParseOfferKey("KEY1", []byte("not pem")); !errors.Is(err, storeverify.ErrInvalidOffer) {
		t.Fatalf("garbage PEM accepted: %v", err)
	}
	if _, err := (&storeverify.AppStore{}).SignPromotionalOffer(key, "p", "o", ""); !errors.Is(err, storeverify.ErrInvalidConfig) {
		t.Fatalf("empty BundleID: %v", err)
	}
	_ = fmt.Sprint(offer1.ID)
}
