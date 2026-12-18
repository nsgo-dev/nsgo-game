package economy

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pb33f/libopenapi"
	validator "github.com/pb33f/libopenapi-validator"
	"github.com/pb33f/libopenapi-validator/config"
	v3 "github.com/pb33f/libopenapi/datamodel/high/v3"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
	"github.com/nsgo-dev/nsgo-game/pkg/online/audit"
)

func loadOpenAPI(t *testing.T) (*v3.Document, validator.Validator) {
	t.Helper()
	doc, err := libopenapi.NewDocument(openapiSpec)
	if err != nil {
		t.Fatalf("libopenapi.NewDocument: %v", err)
	}
	if !strings.HasPrefix(doc.GetVersion(), "3.1.") {
		t.Fatalf("openapi version = %q, want 3.1.x", doc.GetVersion())
	}
	model, err := doc.BuildV3Model()
	if err != nil {
		t.Fatalf("BuildV3Model: %v", err)
	}
	v, errs := validator.NewValidator(
		doc,
		config.WithStrictMode(),
		config.WithFormatAssertions(),
		config.WithStrictIgnoredHeaders("Content-Type", "Content-Length", "Accept", "Accept-Encoding", "Host", "User-Agent"),
	)
	if len(errs) > 0 {
		t.Fatalf("NewValidator: %v", errs)
	}
	t.Cleanup(v.Release)
	return &model.Model, v
}

func TestOpenAPIDocumentValid(t *testing.T) {
	model, v := loadOpenAPI(t)
	if model.Info == nil || model.Info.Version == "" {
		t.Fatal("openapi.yaml must declare info.version")
	}
	if ok, errs := v.ValidateDocument(); !ok {
		for _, e := range errs {
			t.Errorf("document validation error: %s", e.Error())
		}
	}
}

func TestOpenAPIRoutesMatchHandler(t *testing.T) {
	model, _ := loadOpenAPI(t)
	var specRoutes []string
	for p, item := range model.Paths.PathItems.FromOldest() {
		for m := range item.GetOperations().FromOldest() {
			specRoutes = append(specRoutes, strings.ToUpper(m)+" "+p)
		}
	}
	slices.Sort(specRoutes)

	svc, err := New(DefaultConfig(), Options{Store: NewMemoryStore()})
	if err != nil {
		t.Fatal(err)
	}
	_, handlerRoutes := svc.newMux()
	for _, r := range svc.AdminRoutes() {
		handlerRoutes = append(handlerRoutes, r.Method+" "+r.Path)
	}
	slices.Sort(handlerRoutes)

	if !slices.Equal(specRoutes, handlerRoutes) {
		t.Fatalf("OpenAPI routes != handler+admin routes\nspec:    %v\nhandler: %v", specRoutes, handlerRoutes)
	}
}

func TestOpenAPIContract(t *testing.T) {
	_, v := loadOpenAPI(t)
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
	pVerifier, err := authtoken.NewVerifierFor(pSigner.KeySet(), DefaultAudience)
	if err != nil {
		t.Fatal(err)
	}
	pVerifier.Now = func() time.Time { return now }

	sKey, err := authtoken.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	sSigner, err := authtoken.NewSigner(sKey, DefaultServerIssuer, DefaultServerAudience, 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	sSigner.Now = func() time.Time { return now }
	sVerifier, err := authtoken.NewVerifierFor(sSigner.KeySet(), DefaultServerAudience)
	if err != nil {
		t.Fatal(err)
	}
	sVerifier.Now = func() time.Time { return now }

	cfg := Config{
		Version:        ConfigVersion,
		Audience:       DefaultAudience,
		ServerAudience: DefaultServerAudience,
		Currencies:     []Currency{{ID: "coins", Cap: 1000}, {ID: "gems"}},
		Items:          []Item{{ID: "potion", Cap: 10}},
		Exchanges: []CatalogExchange{{
			ID:              "buy-potion",
			SpendCurrencies: []Amount{{ID: "coins", Amount: 50}},
			GrantItems:      []Amount{{ID: "potion", Amount: 1}},
		}},
	}
	svc, err := New(cfg, Options{
		Store:        NewMemoryStore(),
		Tokens:       pVerifier,
		ServerTokens: sVerifier,
		Now:          func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	h := svc.Handler()

	playerTok, _, _ := pSigner.IssueFor("acct-1", DefaultAudience)
	serverTok, _, _ := sSigner.IssueFor("node-1", DefaultServerAudience)

	check := func(name, method, path, tok string, body any, wantCode int) {
		t.Helper()
		var raw []byte
		if body != nil {
			raw, _ = json.Marshal(body)
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(raw))
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != wantCode {
			t.Fatalf("%s: status = %d %s, want %d", name, rec.Code, rec.Body.String(), wantCode)
		}
		req2 := httptest.NewRequest(method, path, bytes.NewReader(raw))
		if body != nil {
			req2.Header.Set("Content-Type", "application/json")
		}
		if tok != "" {
			req2.Header.Set("Authorization", "Bearer "+tok)
		}
		ok, errs := v.ValidateHttpResponse(req2, rec.Result())
		if !ok {
			for _, e := range errs {
				t.Errorf("%s: OpenAPI response validation: %s", name, e.Error())
			}
		}
	}

	check("openapi", http.MethodGet, "/v1/openapi.yaml", "", nil, http.StatusOK)
	check("wallet-unauth", http.MethodGet, "/v1/wallet", "", nil, http.StatusUnauthorized)
	check("server-grant-200", http.MethodPost, "/v1/server/accounts/acct-1/grant", serverTok, map[string]any{"currency": "coins", "amount": 200, "key": "g1", "reason": "reward"}, http.StatusOK)
	check("server-grant-player-401", http.MethodPost, "/v1/server/accounts/acct-1/grant", playerTok, map[string]any{"currency": "coins", "amount": 10, "key": "g2"}, http.StatusUnauthorized)
	check("server-wallet-200", http.MethodGet, "/v1/server/accounts/acct-1/wallet", serverTok, nil, http.StatusOK)
	check("server-spend-200", http.MethodPost, "/v1/server/accounts/acct-1/spend", serverTok, map[string]any{"currency": "coins", "amount": 20, "key": "s1"}, http.StatusOK)
	check("server-exchange-200", http.MethodPost, "/v1/server/accounts/acct-1/exchange", serverTok, map[string]any{"from": "coins", "to": "gems", "amount": 50, "receive": 5, "key": "x1"}, http.StatusOK)
	check("player-exchange-200", http.MethodPost, "/v1/exchanges/buy-potion", playerTok, map[string]any{"key": "cx1"}, http.StatusOK)
	check("player-wallet-200", http.MethodGet, "/v1/wallet", playerTok, nil, http.StatusOK)
	check("player-history-200", http.MethodGet, "/v1/history?limit=10", playerTok, nil, http.StatusOK)
	check("purchase-unconfigured-503", http.MethodPost, "/v1/purchases/verify", playerTok, map[string]any{"signedTransaction": "abc"}, http.StatusServiceUnavailable)
	check("webhook-unconfigured-503", http.MethodPost, "/v1/webhooks/appstore", "", map[string]any{"signedPayload": "abc"}, http.StatusServiceUnavailable)

	// Admin routes contract check.
	adminVerifier, err := authtoken.NewVerifierFor(pSigner.KeySet(), authtoken.AdminAudience)
	if err != nil {
		t.Fatal(err)
	}
	adminVerifier.Now = func() time.Time { return now }
	ops, err := admin.ParseOperators([]byte("version: 1\noperators:\n  - id: ada\n    role: support\n"))
	if err != nil {
		t.Fatal(err)
	}
	al, err := audit.Open(audit.Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = al.Close() })
	admSrv, err := admin.New(admin.Options{
		Service:   "economy",
		Operators: ops,
		Tokens:    adminVerifier,
		Audit:     al,
		Now:       func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range svc.AdminRoutes() {
		if err := admSrv.Handle(r); err != nil {
			t.Fatal(err)
		}
	}
	admHandler := admSrv
	admTok, _, _ := pSigner.IssueFor("op:ada", authtoken.AdminAudience)

	checkAdmin := func(name, method, path, tok string, body any, wantCode int) {
		t.Helper()
		var raw []byte
		if body != nil {
			raw, _ = json.Marshal(body)
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(raw))
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		rec := httptest.NewRecorder()
		admHandler.ServeHTTP(rec, req)
		if rec.Code != wantCode {
			t.Fatalf("%s: status = %d %s, want %d", name, rec.Code, rec.Body.String(), wantCode)
		}
		req2 := httptest.NewRequest(method, path, bytes.NewReader(raw))
		if body != nil {
			req2.Header.Set("Content-Type", "application/json")
		}
		if tok != "" {
			req2.Header.Set("Authorization", "Bearer "+tok)
		}
		ok, errs := v.ValidateHttpResponse(req2, rec.Result())
		if !ok {
			for _, e := range errs {
				t.Errorf("%s: OpenAPI admin validation: %s", name, e.Error())
			}
		}
	}

	checkAdmin("admin-grant-200", http.MethodPost, "/admin/v1/economy/accounts/acct-1/grant", admTok, map[string]any{"currency": "coins", "amount": 100, "key": "ag1", "reason": "ticket-1"}, http.StatusOK)
	checkAdmin("admin-debit-200", http.MethodPost, "/admin/v1/economy/accounts/acct-1/debit", admTok, map[string]any{"currency": "coins", "amount": 25, "key": "ad1", "reason": "ticket-2"}, http.StatusOK)
	checkAdmin("admin-wallet-200", http.MethodGet, "/admin/v1/economy/accounts/acct-1/wallet", admTok, nil, http.StatusOK)
	checkAdmin("admin-ledger-200", http.MethodGet, "/admin/v1/economy/accounts/acct-1/ledger", admTok, nil, http.StatusOK)
}
