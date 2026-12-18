package economy_test

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/economy"
	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify"
)

type testApplePKI struct {
	leafKey  *ecdsa.PrivateKey
	x5c      []string
	rootPool *x509.CertPool
}

func newTestApplePKI(t *testing.T) *testApplePKI {
	t.Helper()
	notBefore := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	notAfter := time.Date(2035, 1, 1, 0, 0, 0, 0, time.UTC)

	rootKey, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	rootTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Test Root CA"},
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
		Subject:               pkix.Name{CommonName: "Test Intermediate CA"},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		ExtraExtensions: []pkix.Extension{{
			Id:    asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 2, 1},
			Value: []byte{0x05, 0x00},
		}},
	}
	interDER, err := x509.CreateCertificate(rand.Reader, interTmpl, rootCert, &interKey.PublicKey, rootKey)
	if err != nil {
		t.Fatal(err)
	}
	interCert, err := x509.ParseCertificate(interDER)
	if err != nil {
		t.Fatal(err)
	}

	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leafTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(3),
		Subject:               pkix.Name{CommonName: "Test Leaf"},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		ExtraExtensions: []pkix.Extension{{
			Id:    asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 11, 1},
			Value: []byte{0x05, 0x00},
		}},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, interCert, &leafKey.PublicKey, interKey)
	if err != nil {
		t.Fatal(err)
	}

	pool := x509.NewCertPool()
	pool.AddCert(rootCert)
	return &testApplePKI{
		leafKey: leafKey,
		x5c: []string{
			base64.StdEncoding.EncodeToString(leafDER),
			base64.StdEncoding.EncodeToString(interDER),
			base64.StdEncoding.EncodeToString(rootDER),
		},
		rootPool: pool,
	}
}

func (p *testApplePKI) signJWS(t *testing.T, payload any) string {
	t.Helper()
	hdr, err := json.Marshal(map[string]any{"alg": "ES256", "x5c": p.x5c})
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	b64 := base64.RawURLEncoding
	input := b64.EncodeToString(hdr) + "." + b64.EncodeToString(body)
	sum := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, p.leafKey, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	var sig [64]byte
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return input + "." + b64.EncodeToString(sig[:])
}

type httpFixture struct {
	svc          *economy.Service
	handler      http.Handler
	playerSigner *authtoken.Signer
	serverSigner *authtoken.Signer
	apple        *testApplePKI
	now          time.Time
}

func newHTTPFixture(t *testing.T) *httpFixture {
	t.Helper()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	pKey, err := authtoken.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	playerSigner, err := authtoken.NewSigner(pKey, "https://accounts.example.com", "my-game", 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	playerSigner.Now = func() time.Time { return now }

	sKey, err := authtoken.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	serverSigner, err := authtoken.NewSigner(sKey, economy.DefaultServerIssuer, economy.DefaultServerAudience, 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	serverSigner.Now = func() time.Time { return now }

	cfg := economy.Config{
		Version:        economy.ConfigVersion,
		Audience:       economy.DefaultAudience,
		ServerAudience: economy.DefaultServerAudience,
		Currencies: []economy.Currency{
			{ID: "coins", Cap: 1000},
			{ID: "gems"},
		},
		Items: []economy.Item{
			{ID: "potion", Cap: 10},
		},
		Exchanges: []economy.CatalogExchange{{
			ID:              "buy-potion",
			SpendCurrencies: []economy.Amount{{ID: "coins", Amount: 50}},
			GrantItems:      []economy.Amount{{ID: "potion", Amount: 1}},
		}},
		Products: []economy.Product{{
			ID:         "com.example.game.gems100",
			Currencies: []economy.Amount{{ID: "gems", Amount: 100}},
		}},
		ServerKeys:     serverSigner.KeySet().Keys,
		AllowedOrigins: []string{"https://play.example.com"},
	}

	playerVerifier, err := authtoken.NewVerifierFor(playerSigner.KeySet(), cfg.TokenAudience())
	if err != nil {
		t.Fatal(err)
	}
	playerVerifier.Now = func() time.Time { return now }

	apple := newTestApplePKI(t)
	appStore := &storeverify.AppStore{
		BundleID:     "com.example.game",
		AppAppleID:   123456,
		Environments: []storeverify.Environment{storeverify.EnvProduction},
		Roots:        apple.rootPool,
		Now:          func() time.Time { return now },
	}

	if _, err := economy.New(cfg, economy.Options{
		Store:    economy.NewMemoryStore(),
		Tokens:   playerVerifier,
		AppStore: appStore,
		Now:      func() time.Time { return now },
	}); err != nil {
		t.Fatal(err)
	}
	// Inject matching clock on auto-built server verifier via explicit verifier so time matches now.
	srvVerifier, err := authtoken.NewVerifierFor(serverSigner.KeySet(), cfg.ServerTokenAudience())
	if err != nil {
		t.Fatal(err)
	}
	srvVerifier.Now = func() time.Time { return now }
	svc, err := economy.New(cfg, economy.Options{
		Store:        economy.NewMemoryStore(),
		Tokens:       playerVerifier,
		ServerTokens: srvVerifier,
		AppStore:     appStore,
		Now:          func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	return &httpFixture{
		svc:          svc,
		handler:      svc.Handler(),
		playerSigner: playerSigner,
		serverSigner: serverSigner,
		apple:        apple,
		now:          now,
	}
}

func (f *httpFixture) do(t *testing.T, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

func TestHTTPAuthSeparationPlayerCannotGrantServerCan(t *testing.T) {
	f := newHTTPFixture(t)
	playerTok, _, err := f.playerSigner.IssueFor("acct-1", economy.DefaultAudience)
	if err != nil {
		t.Fatal(err)
	}
	gameServerPlayerTok, _, err := f.playerSigner.Issue("acct-1") // wrong audience ("my-game")
	if err != nil {
		t.Fatal(err)
	}
	serverTok, _, err := f.serverSigner.IssueFor("match-node-1", economy.DefaultServerAudience)
	if err != nil {
		t.Fatal(err)
	}

	// Player token CANNOT call server grant, spend, exchange or wallet routes.
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPost, "/v1/server/accounts/acct-1/grant", map[string]any{"currency": "coins", "amount": 100, "key": "cheat-1"}},
		{http.MethodPost, "/v1/server/accounts/acct-1/spend", map[string]any{"currency": "coins", "amount": 10, "key": "cheat-2"}},
		{http.MethodPost, "/v1/server/accounts/acct-1/exchange", map[string]any{"from": "coins", "to": "gems", "amount": 10, "receive": 1, "key": "cheat-3"}},
		{http.MethodGet, "/v1/server/accounts/acct-1/wallet", nil},
	} {
		rec := f.do(t, tc.method, tc.path, playerTok, tc.body)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("player token on %s %s = %d %s, want 401", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// Game-server player token (wrong audience) is refused on BOTH player and server routes.
	if rec := f.do(t, http.MethodGet, "/v1/wallet", gameServerPlayerTok, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("game-server token on /v1/wallet = %d, want 401", rec.Code)
	}
	if rec := f.do(t, http.MethodPost, "/v1/server/accounts/acct-1/grant", gameServerPlayerTok, map[string]any{"currency": "coins", "amount": 10, "key": "k"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("game-server token on server grant = %d, want 401", rec.Code)
	}

	// Server token CANNOT call player routes.
	if rec := f.do(t, http.MethodGet, "/v1/wallet", serverTok, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("server token on /v1/wallet = %d, want 401", rec.Code)
	}

	// Server token CAN grant coins.
	rec := f.do(t, http.MethodPost, "/v1/server/accounts/acct-1/grant", serverTok, map[string]any{
		"currency": "coins",
		"amount":   200,
		"key":      "match-reward-1",
		"reason":   "win",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("server grant = %d %s", rec.Code, rec.Body.String())
	}

	// Player CAN execute catalog exchange and read wallet & history.
	rec = f.do(t, http.MethodPost, "/v1/exchanges/buy-potion", playerTok, map[string]any{"key": "shop-1"})
	if rec.Code != http.StatusOK {
		t.Fatalf("catalog exchange = %d %s", rec.Code, rec.Body.String())
	}
	rec = f.do(t, http.MethodGet, "/v1/wallet", playerTok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/wallet = %d %s", rec.Code, rec.Body.String())
	}
	var wallet struct {
		Balances  map[string]int64 `json:"balances"`
		Inventory map[string]int64 `json:"inventory"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &wallet); err != nil {
		t.Fatal(err)
	}
	if wallet.Balances["coins"] != 150 || wallet.Inventory["potion"] != 1 {
		t.Fatalf("wallet = %+v, want coins=150 potion=1", wallet)
	}
	rec = f.do(t, http.MethodGet, "/v1/history", playerTok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/history = %d %s", rec.Code, rec.Body.String())
	}
	var hist struct {
		Entries []map[string]any `json:"entries"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &hist); err != nil {
		t.Fatal(err)
	}
	if len(hist.Entries) != 2 {
		t.Fatalf("history len = %d, want 2", len(hist.Entries))
	}
}

func TestHTTPPurchaseVerifyAndAppStoreRefundWebhook(t *testing.T) {
	f := newHTTPFixture(t)
	playerTok, _, err := f.playerSigner.IssueFor("acct-1", economy.DefaultAudience)
	if err != nil {
		t.Fatal(err)
	}
	nowMs := f.now.UnixMilli()
	txJWS := f.apple.signJWS(t, map[string]any{
		"transactionId":         "200000012345",
		"originalTransactionId": "200000012345",
		"bundleId":              "com.example.game",
		"productId":             "com.example.game.gems100",
		"purchaseDate":          nowMs,
		"signedDate":            nowMs,
		"quantity":              1,
		"type":                  "Consumable",
		"environment":           "Production",
		"appAppleId":            123456,
	})

	// Verify purchase credits 100 gems.
	rec := f.do(t, http.MethodPost, "/v1/purchases/verify", playerTok, map[string]any{"signedTransaction": txJWS})
	if rec.Code != http.StatusOK {
		t.Fatalf("verify purchase = %d %s", rec.Code, rec.Body.String())
	}
	// Idempotent replay returns 200 without double crediting.
	rec = f.do(t, http.MethodPost, "/v1/purchases/verify", playerTok, map[string]any{"signedTransaction": txJWS})
	if rec.Code != http.StatusOK {
		t.Fatalf("verify purchase replay = %d %s", rec.Code, rec.Body.String())
	}
	if bal, _ := f.svc.Balance(t.Context(), "acct-1", "gems"); bal != 100 {
		t.Fatalf("gems = %d, want 100", bal)
	}

	// Another player cannot replay the same transaction JWS.
	player2Tok, _, _ := f.playerSigner.IssueFor("acct-2", economy.DefaultAudience)
	rec = f.do(t, http.MethodPost, "/v1/purchases/verify", player2Tok, map[string]any{"signedTransaction": txJWS})
	if rec.Code != http.StatusConflict {
		t.Fatalf("other player verify purchase = %d %s, want 409", rec.Code, rec.Body.String())
	}

	// App Store Server Notification V2 REFUND webhook revokes the purchase.
	refundTxJWS := f.apple.signJWS(t, map[string]any{
		"transactionId":         "200000012345",
		"originalTransactionId": "200000012345",
		"bundleId":              "com.example.game",
		"productId":             "com.example.game.gems100",
		"purchaseDate":          nowMs,
		"revocationDate":        nowMs + 1000,
		"signedDate":            nowMs + 1000,
		"quantity":              1,
		"type":                  "Consumable",
		"environment":           "Production",
		"appAppleId":            123456,
	})
	notifJWS := f.apple.signJWS(t, map[string]any{
		"notificationType": "REFUND",
		"notificationUUID": "notif-uuid-1",
		"version":          "2.0",
		"signedDate":       nowMs + 1000,
		"data": map[string]any{
			"appAppleId":            123456,
			"bundleId":              "com.example.game",
			"environment":           "Production",
			"signedTransactionInfo": refundTxJWS,
		},
	})
	rec = f.do(t, http.MethodPost, "/v1/webhooks/appstore", "", map[string]any{"signedPayload": notifJWS})
	if rec.Code != http.StatusOK {
		t.Fatalf("appstore webhook = %d %s", rec.Code, rec.Body.String())
	}
	if bal, _ := f.svc.Balance(t.Context(), "acct-1", "gems"); bal != 0 {
		t.Fatalf("gems after refund = %d, want 0", bal)
	}
}
