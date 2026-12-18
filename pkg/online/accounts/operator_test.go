package accounts_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
	"github.com/nsgo-dev/nsgo-game/pkg/online/audit"
)

const adaPassword = "correct horse battery"

func wantSuspended(t *testing.T, what string, err error, until time.Time, reason string) {
	t.Helper()
	se, ok := errors.AsType[*accounts.SuspendedError](err)
	if !ok || !errors.Is(err, accounts.ErrSuspended) {
		t.Fatalf("%s = %v, want a *SuspendedError", what, err)
	}
	if !se.Until.Equal(until) || se.Reason != reason {
		t.Fatalf("%s = %+v, want until %v and reason %q", what, se, until, reason)
	}
}

func TestSuspensionRefusesSignInAndRefreshUntilLifted(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil)
	creds, err := f.svc.Register(ctx, "ada@example.com", adaPassword)
	if err != nil {
		t.Fatal(err)
	}
	until := t0.Add(time.Hour)
	sp, err := f.svc.Suspend(ctx, creds.AccountID, until, "cheating", "op:ada")
	if err != nil {
		t.Fatal(err)
	}
	if !sp.Since.Equal(t0) || !sp.Until.Equal(until) || sp.Actor != "op:ada" {
		t.Fatalf("Suspend = %+v", sp)
	}
	_, err = f.svc.SignInEmail(ctx, "ada@example.com", adaPassword)
	wantSuspended(t, "SignInEmail", err, until, "cheating")
	_, err = f.svc.Refresh(ctx, creds.Session)
	wantSuspended(t, "Refresh", err, until, "cheating")
	_, err = f.svc.RefreshFor(ctx, creds.Session, accounts.ServiceAudience)
	wantSuspended(t, "RefreshFor accounts", err, until, "cheating")
	// A wrong password does not learn that the account is suspended.
	if _, err := f.svc.SignInEmail(ctx, "ada@example.com", "wrong password!"); !errors.Is(err, accounts.ErrInvalidCredentials) {
		t.Fatalf("wrong password on a suspended account = %v", err)
	}

	// Over HTTP: 403 suspended with the end and the reason.
	h := f.svc.Handler()
	var refused struct{ Error, Until, Reason string }
	if code, _ := call(t, h, "POST", "/v1/signin/email", "", `{"email":"ada@example.com","password":"`+adaPassword+`"}`, &refused); code != http.StatusForbidden || refused.Error != "suspended" || refused.Until != "2026-11-23T13:00:00Z" || refused.Reason != "cheating" {
		t.Fatalf("HTTP sign-in = %d %+v", code, refused)
	}
	refused = struct{ Error, Until, Reason string }{}
	if code, _ := call(t, h, "POST", "/v1/refresh", "", `{"session":"`+creds.Session.Reveal()+`"}`, &refused); code != http.StatusForbidden || refused.Error != "suspended" || refused.Until == "" {
		t.Fatalf("HTTP refresh = %d %+v", code, refused)
	}

	if err := f.svc.Unsuspend(ctx, creds.AccountID, "op:ada"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SignInEmail(ctx, "ada@example.com", adaPassword); err != nil {
		t.Fatalf("SignInEmail after Unsuspend = %v", err)
	}
	if _, err := f.svc.Refresh(ctx, creds.Session); err != nil {
		t.Fatalf("Refresh after Unsuspend = %v", err)
	}

	// A suspension with an end lapses by itself; one without lasts.
	if _, err := f.svc.Suspend(ctx, creds.AccountID, t0.Add(time.Minute), "", "op:ada"); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(time.Minute)
	if _, err := f.svc.Refresh(ctx, creds.Session); err != nil {
		t.Fatalf("Refresh after the suspension ended = %v", err)
	}
	if _, err := f.svc.Suspend(ctx, creds.AccountID, time.Time{}, "", "op:ada"); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(1000 * time.Hour)
	_, err = f.svc.Refresh(ctx, creds.Session)
	wantSuspended(t, "Refresh under a suspension without an end", err, time.Time{}, "")
	refused = struct{ Error, Until, Reason string }{}
	if code, _ := call(t, h, "POST", "/v1/refresh", "", `{"session":"`+creds.Session.Reveal()+`"}`, &refused); code != http.StatusForbidden || refused.Until != "" || refused.Reason != "" {
		t.Fatalf("HTTP refresh without an end = %d %+v", code, refused)
	}
}

func TestSuspensionRefusesIdentitySignIn(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil)
	creds, err := f.svc.SignInIdentity(ctx, "gamecenter", "gc-signature-device-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Suspend(ctx, creds.AccountID, time.Time{}, "abuse", "op:ada"); err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.SignInIdentity(ctx, "gamecenter", "gc-signature-device-2")
	wantSuspended(t, "SignInIdentity", err, time.Time{}, "abuse")
	sessions, err := f.svc.Sessions(ctx, creds.AccountID)
	if err != nil || len(sessions) != 1 {
		t.Fatalf("a refused sign-in opened a session: %v, %v", sessions, err)
	}
}

// A token issued before a suspension must not let the player shed it: unlinking the identity or deleting the account would let the same identity sign up again as a fresh, unsuspended account.
func TestSuspendedTokenCannotChangeAccount(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil)
	h := f.svc.Handler()
	creds, err := f.svc.SignInIdentity(ctx, "gamecenter", "gc-signature-device-1")
	if err != nil {
		t.Fatal(err)
	}
	tok := accountsToken(t, h, creds.Session.Reveal())
	if _, err := f.svc.Suspend(ctx, creds.AccountID, time.Time{}, "abuse", "op:ada"); err != nil {
		t.Fatal(err)
	}
	for _, r := range []struct{ method, path, body string }{
		{"POST", "/v1/unlink/identity", `{"provider":"gamecenter"}`},
		{"DELETE", "/v1/me", ""},
		{"POST", "/v1/link/email", `{"email":"ada@example.com","password":"` + adaPassword + `"}`},
		{"POST", "/v1/link/identity", `{"provider":"gamecenter","credential":"gc-signature-other-player"}`},
		{"POST", "/v1/password", `{"oldPassword":"` + adaPassword + `","newPassword":"` + adaPassword + `!"}`},
	} {
		var e struct{ Error, Reason string }
		if code, _ := call(t, h, r.method, r.path, tok, r.body, &e); code != http.StatusForbidden || e.Error != "suspended" || e.Reason != "abuse" {
			t.Errorf("%s %s while suspended = %d %+v, want 403 suspended", r.method, r.path, code, e)
		}
	}
	if code, _ := call(t, h, "GET", "/v1/me", tok, "", nil); code != http.StatusOK {
		t.Errorf("GET /v1/me while suspended = %d, want 200", code)
	}
	// The identity still belongs to the suspended account, so signing in with it is refused rather than creating a new account.
	_, err = f.svc.SignInIdentity(ctx, "gamecenter", "gc-signature-device-2")
	wantSuspended(t, "SignInIdentity after the refused changes", err, time.Time{}, "abuse")

	if err := f.svc.Unsuspend(ctx, creds.AccountID, "op:ada"); err != nil {
		t.Fatal(err)
	}
	if code, _ := call(t, h, "POST", "/v1/unlink/identity", tok, `{"provider":"gamecenter"}`, nil); code != http.StatusConflict {
		t.Errorf("unlink of the last credential after lifting = %d, want 409", code)
	}
	if code, _ := call(t, h, "DELETE", "/v1/me", tok, "", nil); code != http.StatusNoContent {
		t.Errorf("DELETE /v1/me after lifting = %d, want 204", code)
	}
}

func TestSuspendRefusesBadInput(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil)
	creds, err := f.svc.CreateGuest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		until  time.Time
		reason string
	}{
		{t0, ""},
		{t0.Add(-time.Second), ""},
		{time.Time{}, strings.Repeat("x", accounts.MaxSuspensionReasonBytes+1)},
		{time.Time{}, "\xff"},
	} {
		if _, err := f.svc.Suspend(ctx, creds.AccountID, tc.until, tc.reason, "op:ada"); err == nil {
			t.Errorf("Suspend(%v, %q) succeeded", tc.until, tc.reason)
		}
	}
	if _, err := f.svc.Suspend(ctx, "missing", time.Time{}, "", "op:ada"); !errors.Is(err, accounts.ErrNotFound) {
		t.Errorf("Suspend(missing) = %v", err)
	}
}

// suspendAfterCheck suspends the account the moment the service reads it for a sign-in, so the store sees the suspension only when the session is created.
type suspendAfterCheck struct {
	accounts.Store
	once sync.Once
}

func (s *suspendAfterCheck) AccountByIdentity(ctx context.Context, id accounts.Identity) (accounts.Account, error) {
	a, err := s.Store.AccountByIdentity(ctx, id)
	if err == nil {
		s.once.Do(func() {
			_ = s.Store.SetSuspension(ctx, a.ID, &accounts.Suspension{Since: t0, Reason: "late", Actor: "op:ada"})
		})
	}
	return a, err
}

func TestSuspensionDuringSignInIsRefused(t *testing.T) {
	ctx := context.Background()
	inner := accounts.NewMemoryStore()
	f := newFixture(t, func(_ *accounts.Config, o *accounts.Options) { o.Store = &suspendAfterCheck{Store: inner} })
	created := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	if err := inner.CreateAccount(ctx, accounts.Account{ID: "a1", Created: created}, "", accounts.Identity{Provider: "gamecenter", Subject: "G:1234"}); err != nil {
		t.Fatal(err)
	}
	_, err := f.svc.SignInIdentity(ctx, "gamecenter", "gc-signature-device-1")
	wantSuspended(t, "SignInIdentity racing a suspension", err, time.Time{}, "late")
}

// operatorsYAML has one operator per built-in role the tests use. They sign in with bearer tokens only.
const operatorsYAML = `version: 1
operators:
  - id: ada
    role: owner
  - id: sue
    role: support
  - id: vic
    role: viewer
`

// auditLog keeps the records an admin server writes.
type auditLog struct {
	mu   sync.Mutex
	recs []audit.Record
}

func (l *auditLog) Log(r audit.Record) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.recs = append(l.recs, r)
}

func (l *auditLog) records() []audit.Record {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.recs)
}

type operatorFixture struct {
	*fixture
	srv    *admin.Server
	audit  *auditLog
	tokens map[string]string
}

func newOperatorFixture(t *testing.T) *operatorFixture {
	t.Helper()
	f := newFixture(t, nil)
	ops, err := admin.ParseOperators([]byte(operatorsYAML))
	if err != nil {
		t.Fatal(err)
	}
	signer, err := authtoken.NewSigner(testKey(), "https://accounts.example.com", "my-game", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	signer.Now = f.clock.Now
	verifier, err := authtoken.NewVerifierFor(f.svc.KeySet(), authtoken.AdminAudience)
	if err != nil {
		t.Fatal(err)
	}
	verifier.Now = f.clock.Now
	log := &auditLog{}
	srv, err := admin.New(admin.Options{Service: "accounts", Operators: ops, Tokens: verifier, Audit: log, Now: f.clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	for _, rt := range f.svc.AdminRoutes() {
		if err := srv.Handle(rt); err != nil {
			t.Fatal(err)
		}
	}
	of := &operatorFixture{fixture: f, srv: srv, audit: log, tokens: map[string]string{}}
	for _, op := range []string{"ada", "sue", "vic"} {
		tok, _, err := signer.IssueFor("op:"+op, authtoken.AdminAudience)
		if err != nil {
			t.Fatal(err)
		}
		of.tokens[op] = tok
	}
	return of
}

// do sends one admin request as operator and decodes a JSON answer into out.
func (f *operatorFixture) do(t *testing.T, operator, method, path, body string, out any) int {
	t.Helper()
	req := httptest.NewRequest(method, "http://admin.internal"+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+f.tokens[operator])
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	if out != nil && rec.Code < 300 && rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatalf("%s %s: %v in %q", method, path, err, rec.Body)
		}
	}
	return rec.Code
}

// write sends a state-changing request and checks that it wrote exactly one audit record, by the operator, of action on "account:<id>".
func (f *operatorFixture) write(t *testing.T, operator, method, path, body, action, id string, out any) (int, audit.Record) {
	t.Helper()
	before := len(f.audit.records())
	code := f.do(t, operator, method, path, body, out)
	recs := f.audit.records()
	if len(recs) != before+1 {
		t.Fatalf("%s %s wrote %d audit records, want 1", method, path, len(recs)-before)
	}
	rec := recs[len(recs)-1]
	if rec.Actor != "op:"+operator || rec.Action != action || rec.Subject != "account:"+id {
		t.Fatalf("%s %s audit record = %+v, want %s by op:%s on account:%s", method, path, rec, action, operator, id)
	}
	if rec.Data["status"] != code {
		t.Fatalf("%s %s audit status = %v, want %d", method, path, rec.Data["status"], code)
	}
	return code, rec
}

type adminAccountJSON struct {
	ID         string `json:"id"`
	Email      string `json:"email"`
	Created    string `json:"created"`
	Guest      *bool  `json:"guest"`
	Suspension *struct {
		Since, Until, Reason, By string
		Active                   bool
	} `json:"suspension"`
	Identities []struct{ Provider, Subject string } `json:"identities"`
	Sessions   []struct{ ID, Created string }       `json:"sessions"`
}

type searchJSON struct {
	Accounts []adminAccountJSON `json:"accounts"`
	Next     string             `json:"next"`
}

func TestAdminSearchPagesAndFilters(t *testing.T) {
	ctx := context.Background()
	f := newOperatorFixture(t)
	ada, err := f.svc.Register(ctx, "ada@example.com", adaPassword)
	if err != nil {
		t.Fatal(err)
	}
	gc, err := f.svc.SignInIdentity(ctx, "gamecenter", "gc-signature-device-1")
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for range 5 {
		g, err := f.svc.CreateGuest(ctx)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, g.AccountID)
	}
	all = append(all, ada.AccountID, gc.AccountID)
	slices.Sort(all)

	var page searchJSON
	if code := f.do(t, "vic", "GET", "/admin/v1/accounts?q=ADA@", "", &page); code != http.StatusOK || len(page.Accounts) != 1 || page.Accounts[0].ID != ada.AccountID || page.Accounts[0].Email != "ada@example.com" {
		t.Fatalf("q=email = %d %+v", code, page)
	}
	page = searchJSON{}
	if code := f.do(t, "vic", "GET", "/admin/v1/accounts?q=gamecenter:G:1234", "", &page); code != http.StatusOK || len(page.Accounts) != 1 || page.Accounts[0].ID != gc.AccountID {
		t.Fatalf("q=identity = %d %+v", code, page)
	}
	page = searchJSON{}
	if code := f.do(t, "vic", "GET", "/admin/v1/accounts?q="+ada.AccountID[:8], "", &page); code != http.StatusOK || len(page.Accounts) == 0 || page.Accounts[0].ID != ada.AccountID {
		t.Fatalf("q=id prefix = %d %+v", code, page)
	}
	page = searchJSON{}
	if code := f.do(t, "vic", "GET", "/admin/v1/accounts?provider=gamecenter&subject=G:1234&from=2026-11-23T12:00:00Z&to=2026-11-23T12:00:01Z", "", &page); code != http.StatusOK || len(page.Accounts) != 1 {
		t.Fatalf("fields = %d %+v", code, page)
	}

	// Paging with accounts created in between: each account seen once, in order.
	var seen []string
	cursor := ""
	for pages := 0; ; pages++ {
		if pages > 10 {
			t.Fatal("paging does not end")
		}
		page = searchJSON{}
		if code := f.do(t, "vic", "GET", "/admin/v1/accounts?limit=3&cursor="+cursor, "", &page); code != http.StatusOK {
			t.Fatalf("page %d = %d", pages, code)
		}
		for _, a := range page.Accounts {
			seen = append(seen, a.ID)
		}
		if pages == 0 {
			if _, err := f.svc.CreateGuest(ctx); err != nil {
				t.Fatal(err)
			}
		}
		if page.Next == "" {
			break
		}
		cursor = page.Next
	}
	for _, id := range all {
		if n := countOf(seen, id); n != 1 {
			t.Errorf("account %s seen %d times: %v", id, n, seen)
		}
	}
	if !slices.IsSorted(seen) {
		t.Errorf("pages out of order: %v", seen)
	}

	for _, bad := range []string{"?limit=0", "?limit=101", "?limit=x", "?from=yesterday", "?q=a&id=b", "?unknown=1", "?id=a&id=b"} {
		if code := f.do(t, "vic", "GET", "/admin/v1/accounts"+bad, "", nil); code != http.StatusBadRequest {
			t.Errorf("search %s = %d, want 400", bad, code)
		}
	}
	// Every search, refused ones included, is a read of personal data and leaves one record naming the operator and the query.
	recs := f.audit.records()
	for _, rec := range recs {
		if rec.Actor != "op:vic" || rec.Action != accounts.PermRead || rec.Subject != "accounts" {
			t.Errorf("search audit record = %+v", rec)
		}
	}
	if len(recs) == 0 {
		t.Fatal("searches wrote no audit records")
	}
	first := recs[0]
	if first.Data["query"] != "q=ADA@" || first.Data["results"] != 1 || first.Data["status"] != http.StatusOK {
		t.Errorf("first search audit data = %v", first.Data)
	}
	if last := recs[len(recs)-1]; last.Data["status"] != http.StatusBadRequest || last.Data["results"] != nil {
		t.Errorf("refused search audit data = %v", last.Data)
	}
}

func TestAdminViewIsAudited(t *testing.T) {
	ctx := context.Background()
	f := newOperatorFixture(t)
	creds, err := f.svc.Register(ctx, "ada@example.com", adaPassword)
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := f.write(t, "vic", "GET", "/admin/v1/accounts/"+creds.AccountID, "", accounts.PermRead, creds.AccountID, nil); code != http.StatusOK {
		t.Fatalf("view = %d", code)
	}
	if code, _ := f.write(t, "vic", "GET", "/admin/v1/accounts/missing", "", accounts.PermRead, "missing", nil); code != http.StatusNotFound {
		t.Fatalf("view of a missing account = %d", code)
	}
}

func TestAdminSuspendDoesNotRecordAnOversizedReason(t *testing.T) {
	ctx := context.Background()
	f := newOperatorFixture(t)
	creds, err := f.svc.Register(ctx, "ada@example.com", adaPassword)
	if err != nil {
		t.Fatal(err)
	}
	id := creds.AccountID
	long := strings.Repeat("x", accounts.MaxSuspensionReasonBytes+1)
	code, rec := f.write(t, "sue", "POST", "/admin/v1/accounts/"+id+"/suspend", `{"reason":"`+long+`"}`, "accounts.suspend", id, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("suspend with an oversized reason = %d, want 400", code)
	}
	if _, ok := rec.Data["reason"]; ok {
		t.Error("a refused oversized reason was recorded in the audit log")
	}
}

func countOf(s []string, v string) int {
	n := 0
	for _, x := range s {
		if x == v {
			n++
		}
	}
	return n
}

func TestAdminSuspendViewAndLift(t *testing.T) {
	ctx := context.Background()
	f := newOperatorFixture(t)
	h := f.svc.Handler()
	creds, err := f.svc.Register(ctx, "ada@example.com", adaPassword)
	if err != nil {
		t.Fatal(err)
	}
	id := creds.AccountID
	signIn := `{"email":"ada@example.com","password":"` + adaPassword + `"}`
	refresh := `{"session":"` + creds.Session.Reveal() + `"}`

	var sp struct{ Since, Until, Reason, By string }
	code, rec := f.write(t, "sue", "POST", "/admin/v1/accounts/"+id+"/suspend", `{"until":"2026-11-24T12:00:00Z","reason":"cheating"}`, "accounts.suspend", id, &sp)
	if code != http.StatusOK || sp.Until != "2026-11-24T12:00:00Z" || sp.Reason != "cheating" || sp.By != "op:sue" || sp.Since != "2026-11-23T12:00:00Z" {
		t.Fatalf("suspend = %d %+v", code, sp)
	}
	if rec.Data["reason"] != "cheating" || rec.Data["until"] != "2026-11-24T12:00:00Z" {
		t.Errorf("suspend audit data = %v", rec.Data)
	}
	if code, _ := call(t, h, "POST", "/v1/signin/email", "", signIn, nil); code != http.StatusForbidden {
		t.Fatalf("sign-in while suspended = %d, want 403", code)
	}
	if code, _ := call(t, h, "POST", "/v1/refresh", "", refresh, nil); code != http.StatusForbidden {
		t.Fatalf("refresh while suspended = %d, want 403", code)
	}

	var view adminAccountJSON
	if code := f.do(t, "vic", "GET", "/admin/v1/accounts/"+id, "", &view); code != http.StatusOK {
		t.Fatalf("view = %d", code)
	}
	if view.ID != id || view.Email != "ada@example.com" || view.Guest == nil || *view.Guest || view.Suspension == nil || !view.Suspension.Active || view.Suspension.Reason != "cheating" || len(view.Sessions) != 1 || view.Identities == nil {
		t.Fatalf("view = %+v", view)
	}

	if code, _ := f.write(t, "sue", "DELETE", "/admin/v1/accounts/"+id+"/suspend", "", "accounts.unsuspend", id, nil); code != http.StatusNoContent {
		t.Fatalf("lift = %d", code)
	}
	if code, _ := call(t, h, "POST", "/v1/signin/email", "", signIn, nil); code != http.StatusOK {
		t.Fatalf("sign-in after lifting = %d", code)
	}
	if code, _ := call(t, h, "POST", "/v1/refresh", "", refresh, nil); code != http.StatusOK {
		t.Fatalf("refresh after lifting = %d", code)
	}

	for _, body := range []string{`{"until":"2026-11-23T11:00:00Z"}`, `{"until":"tomorrow"}`, `{"duration":"1h"}`} {
		if code, _ := f.write(t, "sue", "POST", "/admin/v1/accounts/"+id+"/suspend", body, "accounts.suspend", id, nil); code != http.StatusBadRequest {
			t.Errorf("suspend %s = %d, want 400", body, code)
		}
	}
	if code, _ := f.write(t, "sue", "POST", "/admin/v1/accounts/missing/suspend", `{}`, "accounts.suspend", "missing", nil); code != http.StatusNotFound {
		t.Errorf("suspend of a missing account = %d, want 404", code)
	}
	if code := f.do(t, "vic", "GET", "/admin/v1/accounts/missing", "", nil); code != http.StatusNotFound {
		t.Errorf("view of a missing account = %d, want 404", code)
	}

	// A viewer may not suspend: 403, and the refusal is recorded.
	before := len(f.audit.records())
	if code := f.do(t, "vic", "POST", "/admin/v1/accounts/"+id+"/suspend", `{}`, nil); code != http.StatusForbidden {
		t.Fatalf("viewer suspend = %d, want 403", code)
	}
	recs := f.audit.records()
	if len(recs) != before+1 || recs[len(recs)-1].Action != admin.ActionDenied || recs[len(recs)-1].Actor != "op:vic" {
		t.Fatalf("viewer refusal records = %+v", recs[before:])
	}
}

func TestAdminUnlinkRevokeExportAndDelete(t *testing.T) {
	ctx := context.Background()
	f := newOperatorFixture(t)
	h := f.svc.Handler()
	creds, err := f.svc.SignInIdentity(ctx, "gamecenter", "gc-signature-device-1")
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.svc.SignInIdentity(ctx, "gamecenter", "gc-signature-device-2")
	if err != nil {
		t.Fatal(err)
	}
	id := creds.AccountID
	base := "/admin/v1/accounts/" + id

	// Support may not unlink or delete.
	for _, r := range [][2]string{{"POST", base + "/unlink"}, {"DELETE", base}} {
		if code := f.do(t, "sue", r[0], r[1], `{"provider":"gamecenter"}`, nil); code != http.StatusForbidden {
			t.Errorf("support %s %s = %d, want 403", r[0], r[1], code)
		}
	}

	var export accounts.Export
	if code, _ := f.write(t, "sue", "GET", base+"/export", "", "accounts.export", id, &export); code != http.StatusOK || export.Account.ID != id || len(export.Identities) != 1 {
		t.Fatalf("export = %d %+v", code, export)
	}

	code, _ := f.write(t, "ada", "POST", base+"/unlink", `{"provider":"gamecenter"}`, "accounts.unlink", id, nil)
	if code != http.StatusConflict {
		t.Fatalf("unlink of the last credential without force = %d, want 409", code)
	}
	code, rec := f.write(t, "ada", "POST", base+"/unlink", `{"provider":"gamecenter","force":true}`, "accounts.unlink", id, nil)
	if code != http.StatusNoContent || rec.Data["provider"] != "gamecenter" || rec.Data["force"] != true {
		t.Fatalf("forced unlink = %d %v", code, rec.Data)
	}
	if code, _ := f.write(t, "ada", "POST", base+"/unlink", `{"provider":"gamecenter","force":true}`, "accounts.unlink", id, nil); code != http.StatusNotFound {
		t.Fatalf("unlink of a removed identity = %d, want 404", code)
	}

	var revoked struct{ Revoked int }
	code, rec = f.write(t, "sue", "POST", base+"/sessions/revoke", "", "accounts.revoke", id, &revoked)
	if code != http.StatusOK || revoked.Revoked != 2 || rec.Data["revoked"] != 2 {
		t.Fatalf("revoke = %d %+v %v", code, revoked, rec.Data)
	}
	for _, s := range []accounts.Secret{creds.Session, second.Session} {
		if code, _ := call(t, h, "POST", "/v1/refresh", "", `{"session":"`+s.Reveal()+`"}`, nil); code != http.StatusUnauthorized {
			t.Fatalf("refresh of a revoked session = %d, want 401", code)
		}
	}

	if code, _ := f.write(t, "ada", "DELETE", base, "", "accounts.delete", id, nil); code != http.StatusNoContent {
		t.Fatalf("delete = %d", code)
	}
	if _, err := f.svc.Profile(ctx, id); !errors.Is(err, accounts.ErrNotFound) {
		t.Fatalf("account after delete: %v", err)
	}
	if code, _ := f.write(t, "ada", "DELETE", base, "", "accounts.delete", id, nil); code != http.StatusNotFound {
		t.Fatalf("delete again = %d, want 404", code)
	}
	if code, _ := f.write(t, "ada", "POST", base+"/sessions/revoke", "", "accounts.revoke", id, nil); code != http.StatusNotFound {
		t.Fatalf("revoke of a deleted account = %d, want 404", code)
	}
}

func TestAdminRoutesRegisterOnAServer(t *testing.T) {
	f := newFixture(t, nil)
	routes := f.svc.AdminRoutes()
	var got []string
	for _, rt := range routes {
		got = append(got, fmt.Sprintf("%s %s %s", rt.Method, rt.Path, rt.Permission))
	}
	want := []string{
		"GET /admin/v1/accounts accounts.read",
		"GET /admin/v1/accounts/{id} accounts.read",
		"POST /admin/v1/accounts/{id}/suspend accounts.suspend",
		"DELETE /admin/v1/accounts/{id}/suspend accounts.suspend",
		"POST /admin/v1/accounts/{id}/unlink accounts.unlink",
		"POST /admin/v1/accounts/{id}/sessions/revoke accounts.revoke",
		"GET /admin/v1/accounts/{id}/export accounts.export",
		"DELETE /admin/v1/accounts/{id} accounts.delete",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("routes = %q", got)
	}
	// The built-in roles grant what their documentation says.
	for role, perms := range map[string][]string{
		admin.RoleViewer:    {accounts.PermRead},
		admin.RoleSupport:   {accounts.PermRead, accounts.PermSuspend, accounts.PermRevoke, accounts.PermExport},
		admin.RoleModerator: {accounts.PermRead, accounts.PermSuspend, accounts.PermRevoke},
		admin.RoleOperator:  {accounts.PermRead, accounts.PermSuspend, accounts.PermRevoke, accounts.PermExport, accounts.PermUnlink, accounts.PermDelete},
	} {
		patterns, _ := admin.BuiltinRole(role)
		for _, rt := range routes {
			allowed := slices.ContainsFunc(patterns, func(p string) bool { return admin.Allows(p, rt.Permission) })
			if allowed != slices.Contains(perms, rt.Permission) {
				t.Errorf("role %s on %s %s: allowed %v", role, rt.Method, rt.Path, allowed)
			}
		}
	}
}
