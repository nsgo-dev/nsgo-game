package liveops_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/economy"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops"
	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type economyTestEnv struct {
	svc     *economy.Service
	srv     *httptest.Server
	client  *liveops.EconomyClient
	leafKey *ecdsa.PrivateKey
	x5c     []string
	now     time.Time
	account string
}

func newEconomyTestEnv(t *testing.T) *economyTestEnv {
	t.Helper()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	pKey, err := authtoken.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	pSigner, err := authtoken.NewSigner(pKey, "https://accounts.example.com", "my-game", 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	pSigner.Now = func() time.Time { return now }
	pVerifier, err := authtoken.NewVerifierFor(pSigner.KeySet(), economy.DefaultAudience)
	if err != nil {
		t.Fatal(err)
	}
	pVerifier.Now = func() time.Time { return now }

	// Minimal Apple PKI for testing StoreKit 2 JWS verification end-to-end.
	notBefore := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	notAfter := time.Date(2035, 1, 1, 0, 0, 0, 0, time.UTC)
	rootKey, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	rootTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test Root"},
		NotBefore: notBefore, NotAfter: notAfter,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign, BasicConstraintsValid: true, IsCA: true,
	}
	rootDER, err := x509.CreateCertificate(rand.Reader, rootTmpl, rootTmpl, &rootKey.PublicKey, rootKey)
	if err != nil {
		t.Fatal(err)
	}
	rootCert, _ := x509.ParseCertificate(rootDER)

	interKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	interTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "Test Inter"},
		NotBefore: notBefore, NotAfter: notAfter,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign, BasicConstraintsValid: true, IsCA: true,
		ExtraExtensions: []pkix.Extension{{Id: asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 2, 1}, Value: []byte{0x05, 0x00}}},
	}
	interDER, err := x509.CreateCertificate(rand.Reader, interTmpl, rootCert, &interKey.PublicKey, rootKey)
	if err != nil {
		t.Fatal(err)
	}
	interCert, _ := x509.ParseCertificate(interDER)

	leafKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	leafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(3), Subject: pkix.Name{CommonName: "Test Leaf"},
		NotBefore: notBefore, NotAfter: notAfter,
		KeyUsage: x509.KeyUsageDigitalSignature, BasicConstraintsValid: true,
		ExtraExtensions: []pkix.Extension{{Id: asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 11, 1}, Value: []byte{0x05, 0x00}}},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, interCert, &leafKey.PublicKey, interKey)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(rootCert)

	cfg := economy.Config{
		Version:        economy.ConfigVersion,
		Audience:       economy.DefaultAudience,
		ServerAudience: economy.DefaultServerAudience,
		Currencies:     []economy.Currency{{ID: "coins", Cap: 1000}, {ID: "gems"}},
		Items:          []economy.Item{{ID: "potion", Cap: 10}},
		Exchanges: []economy.CatalogExchange{{
			ID:              "buy-potion",
			SpendCurrencies: []economy.Amount{{ID: "coins", Amount: 50}},
			GrantItems:      []economy.Amount{{ID: "potion", Amount: 1}},
		}},
		Products: []economy.Product{{
			ID:         "coins.100",
			Currencies: []economy.Amount{{ID: "coins", Amount: 100}},
		}},
	}
	appStore := &storeverify.AppStore{
		BundleID:     "com.example.game",
		AppAppleID:   123456,
		Environments: []storeverify.Environment{storeverify.EnvProduction},
		Roots:        pool,
		Now:          func() time.Time { return now },
	}
	svc, err := economy.New(cfg, economy.Options{
		Store:    economy.NewMemoryStore(),
		Tokens:   pVerifier,
		AppStore: appStore,
		Now:      func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(svc.Handler())
	t.Cleanup(srv.Close)

	account := "player-1"
	tok, _, err := pSigner.IssueFor(account, economy.DefaultAudience)
	if err != nil {
		t.Fatal(err)
	}
	client, err := liveops.NewEconomyClient(liveops.EconomyClientOptions{
		URL: srv.URL,
		Token: func(context.Context) (string, error) {
			return tok, nil
		},
		HTTPClient: srv.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return &economyTestEnv{
		svc:     svc,
		srv:     srv,
		client:  client,
		leafKey: leafKey,
		x5c: []string{
			base64.StdEncoding.EncodeToString(leafDER),
			base64.StdEncoding.EncodeToString(interDER),
			base64.StdEncoding.EncodeToString(rootDER),
		},
		now:     now,
		account: account,
	}
}

func (e *economyTestEnv) signTx(t *testing.T, txID, productID string, qty int) string {
	t.Helper()
	hdr, _ := json.Marshal(map[string]any{"alg": "ES256", "x5c": e.x5c})
	nowMs := e.now.UnixMilli()
	body, _ := json.Marshal(map[string]any{
		"transactionId":         txID,
		"originalTransactionId": txID,
		"bundleId":              "com.example.game",
		"productId":             productID,
		"purchaseDate":          nowMs,
		"signedDate":            nowMs,
		"quantity":              qty,
		"type":                  "Consumable",
		"environment":           "Production",
		"appAppleId":            123456,
	})
	b64 := base64.RawURLEncoding
	input := b64.EncodeToString(hdr) + "." + b64.EncodeToString(body)
	sum := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, e.leafKey, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	var sig [64]byte
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return input + "." + b64.EncodeToString(sig[:])
}

func TestNewEconomyClientValidation(t *testing.T) {
	tok := func(context.Context) (string, error) { return "t", nil }
	if _, err := liveops.NewEconomyClient(liveops.EconomyClientOptions{URL: "https://economy.example.com"}); err == nil {
		t.Fatal("expected error for nil Token")
	}
	if _, err := liveops.NewEconomyClient(liveops.EconomyClientOptions{URL: "http://economy.example.com", Token: tok}); err == nil {
		t.Fatal("expected error for non-loopback http URL")
	}
	if _, err := liveops.NewEconomyClient(liveops.EconomyClientOptions{URL: "http://127.0.0.1:8083", Token: tok}); err != nil {
		t.Fatalf("loopback http URL refused: %v", err)
	}
	if _, err := liveops.NewEconomyClient(liveops.EconomyClientOptions{URL: "https://economy.example.com", Token: tok}); err != nil {
		t.Fatalf("https URL refused: %v", err)
	}
}

func TestEconomyClientWalletExchangeHistoryAndVerify(t *testing.T) {
	env := newEconomyTestEnv(t)
	ctx := context.Background()

	// Seed balance on server.
	if _, err := env.svc.Grant(ctx, env.account, "coins", 120, "seed-1", "welcome"); err != nil {
		t.Fatal(err)
	}
	w, err := env.client.Wallet(ctx)
	if err != nil || w.Balances["coins"] != 120 {
		t.Fatalf("Wallet = %+v, %v", w, err)
	}

	// Execute catalog exchange idempotently.
	e1, err := env.client.Exchange(ctx, "buy-potion", "ex-1")
	if err != nil || e1.CatalogID != "buy-potion" {
		t.Fatalf("Exchange = %+v, %v", e1, err)
	}
	e2, err := env.client.Exchange(ctx, "buy-potion", "ex-1")
	if err != nil || e2.Seq != e1.Seq {
		t.Fatalf("Exchange replay = %+v, %v", e2, err)
	}
	if _, err := env.client.Exchange(ctx, "unknown-ex", "ex-2"); !errors.Is(err, liveops.ErrEconomyNotFound) {
		t.Fatalf("unknown exchange = %v, want ErrEconomyNotFound", err)
	}

	// Insufficient balance on third potion (only 70 coins left -> 2nd leaves 20 -> 3rd fails).
	if _, err := env.client.Exchange(ctx, "buy-potion", "ex-3"); err != nil {
		t.Fatal(err)
	}
	if _, err := env.client.Exchange(ctx, "buy-potion", "ex-4"); !errors.Is(err, liveops.ErrEconomyInsufficient) {
		t.Fatalf("overdraw exchange = %v, want ErrEconomyInsufficient", err)
	}

	// History paging.
	h1, err := env.client.History(ctx, 2, 0)
	if err != nil || len(h1.Entries) != 2 || h1.NextCursor == 0 {
		t.Fatalf("History page 1 = %+v, %v", h1, err)
	}
	h2, err := env.client.History(ctx, 2, h1.NextCursor)
	if err != nil || len(h2.Entries) != 1 || h2.NextCursor != 0 {
		t.Fatalf("History page 2 = %+v, %v", h2, err)
	}

	// VerifyPurchase credits coins.100 into server wallet.
	jws := env.signTx(t, "tx-client-1", "coins.100", 2)
	p, err := env.client.VerifyPurchase(ctx, jws)
	if err != nil || p.Status != "credited" || p.Quantity != 2 {
		t.Fatalf("VerifyPurchase = %+v, %v", p, err)
	}
	w, err = env.client.Wallet(ctx)
	if err != nil || w.Balances["coins"] != 220 || w.Inventory["potion"] != 2 {
		t.Fatalf("Wallet after purchase = %+v, %v", w, err)
	}
	if _, err := env.client.VerifyPurchase(ctx, "not-a-jws"); !errors.Is(err, liveops.ErrEconomyInvalidPurchase) {
		t.Fatalf("bad JWS = %v, want ErrEconomyInvalidPurchase", err)
	}
}

func TestPurchasesWiredToEconomyCreditsServerWalletInsteadOfSave(t *testing.T) {
	env := newEconomyTestEnv(t)
	jws := env.signTx(t, "200000999", "coins.100", 1)

	tr := core.Transaction{
		ID:          "200000999",
		OriginalID:  "200000999",
		ProductID:   "coins.100",
		ProductType: core.ProductConsumable,
		Quantity:    1,
		Signed:      jws,
		Verified:    true,
	}

	var (
		purchases *liveops.Purchases
		gotErrs   []error
	)
	app := nsgotest.StartApp(t, func(cx *core.Scope) {
		// Note: NO Ledger, NO Credit, NO Save — consumables go straight to the server wallet!
		purchases = liveops.NewPurchases(cx, liveops.PurchasesOptions{
			Economy: env.client,
			OnError: func(_ core.Transaction, err error) { gotErrs = append(gotErrs, err) },
		})
	}, storeKit, nsgotest.UnfinishedTransactions(tr))
	app.Products = []core.Product{coins, noAds}

	deadline := time.Now().Add(3 * time.Second)
	for len(app.Finished) == 0 && time.Now().Before(deadline) {
		app.Settle()
		time.Sleep(10 * time.Millisecond)
	}
	if len(gotErrs) != 0 {
		t.Fatalf("unexpected OnError: %v", gotErrs)
	}
	if !slices.Equal(app.Finished, []string{"200000999"}) {
		t.Fatalf("Finished = %v, want [200000999]", app.Finished)
	}
	w, err := env.client.Wallet(context.Background())
	if err != nil || w.Balances["coins"] != 100 {
		t.Fatalf("server wallet = %+v, %v; want coins=100", w, err)
	}

	// Non-consumable unlock still works alongside Economy.
	var unlockRes liveops.BuyResult = -1
	var unlockErr error
	purchases.Buy("unlock.noads", 1, func(r liveops.BuyResult, e error) { unlockRes, unlockErr = r, e })
	app.Settle()
	if unlockRes != liveops.Bought || unlockErr != nil || !purchases.Owned("unlock.noads") {
		t.Fatalf("unlock buy = %v, %v, owned=%v", unlockRes, unlockErr, purchases.Owned("unlock.noads"))
	}
}

func TestPurchasesEconomyRefusalKeepsTransactionUnfinished(t *testing.T) {
	env := newEconomyTestEnv(t)
	badTr := core.Transaction{
		ID:          "200000bad",
		OriginalID:  "200000bad",
		ProductID:   "coins.100",
		ProductType: core.ProductConsumable,
		Quantity:    1,
		Signed:      "tampered.jws.payload",
		Verified:    true,
	}
	var gotErrs []error
	app := nsgotest.StartApp(t, func(cx *core.Scope) {
		_ = liveops.NewPurchases(cx, liveops.PurchasesOptions{
			Economy: env.client,
			OnError: func(_ core.Transaction, err error) { gotErrs = append(gotErrs, err) },
		})
	}, storeKit, nsgotest.UnfinishedTransactions(badTr))

	deadline := time.Now().Add(3 * time.Second)
	for len(gotErrs) == 0 && time.Now().Before(deadline) {
		app.Settle()
		time.Sleep(10 * time.Millisecond)
	}
	if len(gotErrs) == 0 || !errors.Is(gotErrs[0], liveops.ErrEconomyInvalidPurchase) {
		t.Fatalf("gotErrs = %v, want ErrEconomyInvalidPurchase", gotErrs)
	}
	if len(app.Finished) != 0 {
		t.Fatalf("refused transaction was finished: %v", app.Finished)
	}
}

func TestEconomyClientRefusesRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://other.example.com/v1/wallet", http.StatusFound)
	}))
	defer srv.Close()
	c, err := liveops.NewEconomyClient(liveops.EconomyClientOptions{
		URL:        srv.URL,
		Token:      func(context.Context) (string, error) { return "tok", nil },
		HTTPClient: srv.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Wallet(context.Background()); !errors.Is(err, liveops.ErrEconomyUnavailable) {
		t.Fatalf("redirect Wallet = %v, want ErrEconomyUnavailable", err)
	}
}
