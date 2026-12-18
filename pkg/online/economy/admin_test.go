package economy_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
	"github.com/nsgo-dev/nsgo-game/pkg/online/audit"
	"github.com/nsgo-dev/nsgo-game/pkg/online/economy"
)

type memAudit struct {
	mu   sync.Mutex
	recs []audit.Record
}

func (m *memAudit) Log(r audit.Record) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.recs = append(m.recs, r)
}

func (m *memAudit) records() []audit.Record {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]audit.Record(nil), m.recs...)
}

func newAdminTestServer(t *testing.T) (*admin.Server, *economy.Service, *authtoken.Signer, *memAudit) {
	t.Helper()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	key, err := authtoken.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := authtoken.NewSigner(key, "https://accounts.example.com", "my-game", 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	signer.Now = func() time.Time { return now }

	adminVerifier, err := authtoken.NewVerifierFor(signer.KeySet(), authtoken.AdminAudience)
	if err != nil {
		t.Fatal(err)
	}
	adminVerifier.Now = func() time.Time { return now }

	svc, err := economy.New(economy.Config{
		Version:    economy.ConfigVersion,
		Currencies: []economy.Currency{{ID: "coins", Cap: 1000}, {ID: "gems"}},
	}, economy.Options{
		Store: economy.NewMemoryStore(),
		Now:   func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}

	ops, err := admin.ParseOperators([]byte("version: 1\noperators:\n  - id: ada\n    role: support\n  - id: vic\n    role: viewer\n"))
	if err != nil {
		t.Fatal(err)
	}
	rec := new(memAudit)
	srv, err := admin.New(admin.Options{
		Service:   "economy",
		Operators: ops,
		Tokens:    adminVerifier,
		Audit:     rec,
		Now:       func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range svc.AdminRoutes() {
		if err := srv.Handle(r); err != nil {
			t.Fatal(err)
		}
	}
	return srv, svc, signer, rec
}

func TestAdminGrantDebitLedgerAndAudit(t *testing.T) {
	srv, _, signer, recAudit := newAdminTestServer(t)
	supportTok, _, err := signer.IssueFor("op:ada", authtoken.AdminAudience)
	if err != nil {
		t.Fatal(err)
	}
	viewerTok, _, err := signer.IssueFor("op:vic", authtoken.AdminAudience)
	if err != nil {
		t.Fatal(err)
	}
	h := srv

	call := func(method, path, tok string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Viewer cannot grant or debit (403).
	if rec := call(http.MethodPost, "/admin/v1/economy/accounts/p1/grant", viewerTok, map[string]any{
		"currency": "coins", "amount": 50, "key": "k1", "reason": "ticket-1",
	}); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer grant = %d %s, want 403", rec.Code, rec.Body.String())
	}

	// Missing reason is refused with 400.
	if rec := call(http.MethodPost, "/admin/v1/economy/accounts/p1/grant", supportTok, map[string]any{
		"currency": "coins", "amount": 50, "key": "k-noreason", "reason": "",
	}); rec.Code != http.StatusBadRequest {
		t.Fatalf("grant without reason = %d %s, want 400", rec.Code, rec.Body.String())
	}

	// Support grants 200 coins idempotently.
	rec := call(http.MethodPost, "/admin/v1/economy/accounts/p1/grant", supportTok, map[string]any{
		"currency": "coins", "amount": 200, "key": "ticket-42-grant", "reason": "ticket-42 compensation",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("support grant = %d %s", rec.Code, rec.Body.String())
	}
	// Replay returns the same seq and does not double-grant.
	rec2 := call(http.MethodPost, "/admin/v1/economy/accounts/p1/grant", supportTok, map[string]any{
		"currency": "coins", "amount": 200, "key": "ticket-42-grant", "reason": "ticket-42 compensation",
	})
	if rec2.Code != http.StatusOK || rec2.Body.String() != rec.Body.String() {
		t.Fatalf("replay grant = %d %s, want %s", rec2.Code, rec2.Body.String(), rec.Body.String())
	}

	// Support debits 75 coins.
	rec = call(http.MethodPost, "/admin/v1/economy/accounts/p1/debit", supportTok, map[string]any{
		"currency": "coins", "amount": 75, "key": "ticket-42-debit", "reason": "ticket-42 correction",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("support debit = %d %s", rec.Code, rec.Body.String())
	}

	// Overdraw debit fails with 409 insufficient_balance.
	rec = call(http.MethodPost, "/admin/v1/economy/accounts/p1/debit", supportTok, map[string]any{
		"currency": "coins", "amount": 500, "key": "ticket-42-over", "reason": "too much",
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("overdraw debit = %d %s, want 409", rec.Code, rec.Body.String())
	}

	// Viewer CAN read wallet and ledger.
	rec = call(http.MethodGet, "/admin/v1/economy/accounts/p1/wallet", viewerTok, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"coins":125`) {
		t.Fatalf("viewer wallet = %d %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodGet, "/admin/v1/economy/accounts/p1/ledger", viewerTok, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ticket-42-debit"`) {
		t.Fatalf("viewer ledger = %d %s", rec.Code, rec.Body.String())
	}

	// Audit log contains economy.grant, economy.debit and admin.denied records.
	raw, err := json.Marshal(recAudit.records())
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{`"economy.grant"`, `"economy.debit"`, `"account:p1"`, `"ticket-42 compensation"`, `"admin.denied"`} {
		if !strings.Contains(text, want) {
			t.Errorf("audit log missing %s:\n%s", want, text)
		}
	}
}
