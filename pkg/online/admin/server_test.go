package admin_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
	"github.com/nsgo-dev/nsgo-game/pkg/online/audit"
)

const (
	console      = "https://console.example.com"
	adaPassword  = "correct horse battery"
	vicPassword  = "viewer password 1"
	totpSecret   = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	suspendRoute = "/admin/v1/accounts/{id}/suspend"
)

var totpKey = []byte("12345678901234567890")

// hashes are the operators' password hashes, computed once: argon2id at the production cost takes tens of milliseconds.
var hashes = sync.OnceValue(func() map[string]string {
	out := make(map[string]string)
	for id, pw := range map[string]string{"ada": adaPassword, "vic": vicPassword} {
		h, err := admin.HashPassword(pw, rand.Reader)
		if err != nil {
			panic(err)
		}
		out[id] = h
	}
	return out
})

// memAudit keeps the records a Server logs.
type memAudit struct {
	mu   sync.Mutex
	recs []audit.Record
}

func (m *memAudit) Log(r audit.Record) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.recs = append(m.recs, r)
}

func (m *memAudit) last(t *testing.T) audit.Record {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.recs) == 0 {
		t.Fatal("no audit record")
	}
	return m.recs[len(m.recs)-1]
}

func (m *memAudit) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.recs)
}

// clock is a settable time source.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type fixture struct {
	srv    *admin.Server
	audit  *memAudit
	clock  *clock
	signer *authtoken.Signer
}

func operators() *admin.Operators {
	h := hashes()
	return &admin.Operators{Version: admin.OperatorsVersion, Operators: []admin.Operator{
		{ID: "ada", Role: admin.RoleOwner, Password: h["ada"], TOTP: admin.TOTPRequired},
		{ID: "vic", Role: admin.RoleViewer, Password: h["vic"]},
		{ID: "ci", Role: admin.RoleViewer},
	}}
}

func secrets() *admin.TOTPSecrets {
	return &admin.TOTPSecrets{Version: admin.TOTPSecretsVersion, Secrets: []admin.TOTPSecret{{Operator: "ada", Secret: totpSecret}}}
}

func newFixture(t *testing.T, auditDir string) *fixture {
	t.Helper()
	return newFixtureWith(t, auditDir, nil)
}

// newFixtureWith is newFixture with changes to the Server's options.
func newFixtureWith(t *testing.T, auditDir string, change func(*admin.Options)) *fixture {
	t.Helper()
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, ed25519.SeedSize))
	signer, err := authtoken.NewSigner(key, "https://accounts.example.com", "my-game", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	clk := &clock{now: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)}
	signer.Now = clk.Now
	tokens, err := authtoken.NewVerifierFor(signer.KeySet(), authtoken.AdminAudience)
	if err != nil {
		t.Fatal(err)
	}
	tokens.Now = clk.Now
	mem := &memAudit{}
	opts := admin.Options{
		Service:        "accounts",
		Operators:      operators(),
		TOTP:           secrets(),
		Tokens:         tokens,
		Audit:          mem,
		AuditDir:       auditDir,
		AllowedOrigins: []string{console},
		SessionTTL:     8 * time.Hour,
		IdleTimeout:    30 * time.Minute,
		Now:            clk.Now,
	}
	if change != nil {
		change(&opts)
	}
	srv, err := admin.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	err = srv.Handle(admin.Route{Method: http.MethodPost, Path: suspendRoute, Permission: "accounts.suspend", Handler: func(w http.ResponseWriter, r *http.Request, c *admin.Call) {
		c.SetSubject("account:" + r.PathValue("id"))
		c.Set("reason", "cheating")
		w.WriteHeader(http.StatusOK)
	}})
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{srv: srv, audit: mem, clock: clk, signer: signer}
}

type req struct {
	method, path, body string
	origin, csrf       string
	cookie             *http.Cookie
	bearer             string
}

func (f *fixture) do(r req) *httptest.ResponseRecorder {
	hr := httptest.NewRequest(r.method, "http://admin.internal"+r.path, strings.NewReader(r.body))
	if r.origin != "" {
		hr.Header.Set("Origin", r.origin)
	}
	if r.csrf != "" {
		hr.Header.Set(admin.CSRFHeader, r.csrf)
	}
	if r.cookie != nil {
		hr.AddCookie(r.cookie)
	}
	if r.bearer != "" {
		hr.Header.Set("Authorization", "Bearer "+r.bearer)
	}
	w := httptest.NewRecorder()
	f.srv.ServeHTTP(w, hr)
	return w
}

type signedIn struct {
	cookie *http.Cookie
	CSRF   string `json:"csrf"`
}

func (f *fixture) signIn(t *testing.T, operator, password, code string) (*httptest.ResponseRecorder, signedIn) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"operator": operator, "password": password, "totp": code})
	w := f.do(req{method: http.MethodPost, path: admin.SessionPath, body: string(body), origin: console})
	var s signedIn
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil {
			t.Fatal(err)
		}
		for _, c := range w.Result().Cookies() {
			if c.Name == f.srv.CookieName() {
				s.cookie = c
			}
		}
		if s.cookie == nil {
			t.Fatal("sign-in set no session cookie")
		}
	}
	return w, s
}

func (f *fixture) code() string { return admin.TOTPCode(totpKey, f.clock.Now()) }

func TestNoSessionGives401(t *testing.T) {
	f := newFixture(t, "")
	if w := f.do(req{method: http.MethodGet, path: admin.WhoamiPath}); w.Code != http.StatusUnauthorized {
		t.Errorf("whoami: %d", w.Code)
	}
	if w := f.do(req{method: http.MethodGet, path: admin.AuditPath}); w.Code != http.StatusUnauthorized {
		t.Errorf("audit: %d", w.Code)
	}
	w := f.do(req{method: http.MethodPost, path: "/admin/v1/accounts/42/suspend", origin: console})
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("suspend: %d", w.Code)
	}
	if r := f.audit.last(t); r.Action != admin.ActionDenied || r.Actor != "anonymous" || r.Data["reason"] != "unauthenticated" {
		t.Errorf("record %+v", r)
	}
	if w := f.do(req{method: http.MethodGet, path: "/v1/me"}); w.Code != http.StatusNotFound {
		t.Errorf("a path outside /admin/v1/: %d", w.Code)
	}
}

func TestSignInSetsAStrictHttpOnlyCookie(t *testing.T) {
	f := newFixture(t, "")
	w, s := f.signIn(t, "vic", vicPassword, "")
	if w.Code != http.StatusOK {
		t.Fatalf("sign-in: %d %s", w.Code, w.Body)
	}
	c := s.cookie
	if c.Name != "nsgo_admin_accounts" {
		t.Errorf("cookie name %q, want the service's own", c.Name)
	}
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/admin/" || c.MaxAge != int((8*time.Hour)/time.Second) {
		t.Errorf("cookie %+v", c)
	}
	if s.CSRF == "" {
		t.Error("no CSRF token")
	}
	if r := f.audit.last(t); r.Action != admin.ActionSignIn || r.Actor != "op:vic" {
		t.Errorf("record %+v", r)
	}
	w = f.do(req{method: http.MethodGet, path: admin.WhoamiPath, cookie: c})
	var who struct {
		Service, Operator, Role, Via, CSRF string
		Permissions                        []string
	}
	if err := json.Unmarshal(w.Body.Bytes(), &who); err != nil || w.Code != http.StatusOK {
		t.Fatalf("whoami: %d %s", w.Code, w.Body)
	}
	if who.Service != "accounts" || who.Operator != "vic" || who.Role != admin.RoleViewer || who.Via != "session" || who.CSRF != s.CSRF || !slices.Equal(who.Permissions, []string{"*.read"}) {
		t.Errorf("whoami %+v", who)
	}
}

func TestSignInRefusals(t *testing.T) {
	f := newFixture(t, "")
	for _, c := range []struct{ operator, password string }{{"vic", "wrong password!!"}, {"nobody", vicPassword}, {"ci", ""}, {"Bad ID", vicPassword}} {
		if w, _ := f.signIn(t, c.operator, c.password, ""); w.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d", c.operator, w.Code)
		}
		if r := f.audit.last(t); r.Action != admin.ActionSignInFailed {
			t.Errorf("%s: record %+v", c.operator, r)
		}
	}
	body := `{"operator":"vic","password":"` + vicPassword + `"}`
	if w := f.do(req{method: http.MethodPost, path: admin.SessionPath, body: body, origin: "https://evil.example.com"}); w.Code != http.StatusForbidden {
		t.Errorf("sign-in from another origin: %d", w.Code)
	}
	if w := f.do(req{method: http.MethodPost, path: admin.SessionPath, body: body}); w.Code != http.StatusOK {
		t.Errorf("sign-in without an origin, as a command-line tool: %d", w.Code)
	}
	if w := f.do(req{method: http.MethodPost, path: admin.SessionPath, body: `{"operator":"vic","pass":"x"}`}); w.Code != http.StatusBadRequest {
		t.Errorf("unknown field: %d", w.Code)
	}
}

func TestTOTPIsRequiredAndCannotBeReplayed(t *testing.T) {
	f := newFixture(t, "")
	if w, _ := f.signIn(t, "ada", adaPassword, ""); w.Code != http.StatusUnauthorized {
		t.Errorf("no code: %d", w.Code)
	}
	wrong := "000000"
	if wrong == f.code() {
		wrong = "000001"
	}
	if w, _ := f.signIn(t, "ada", adaPassword, wrong); w.Code != http.StatusUnauthorized {
		t.Errorf("wrong code: %d", w.Code)
	}
	if r := f.audit.last(t); r.Action != admin.ActionSignInFailed || r.Data["reason"] != "totp" {
		t.Errorf("record %+v", r)
	}
	code := f.code()
	if w, _ := f.signIn(t, "ada", adaPassword, code); w.Code != http.StatusOK {
		t.Fatalf("right code: %d %s", w.Code, w.Body)
	}
	if w, _ := f.signIn(t, "ada", adaPassword, code); w.Code != http.StatusUnauthorized {
		t.Errorf("replayed code: %d", w.Code)
	}
	f.clock.add(10 * time.Second)
	if w, _ := f.signIn(t, "ada", adaPassword, code); w.Code != http.StatusUnauthorized {
		t.Errorf("code replayed later in its window: %d", w.Code)
	}
	f.clock.add(admin.TOTPPeriod)
	if w, _ := f.signIn(t, "ada", adaPassword, f.code()); w.Code != http.StatusOK {
		t.Errorf("next step's code: %d", w.Code)
	}
}

func TestMissingPermissionGives403AndIsAudited(t *testing.T) {
	f := newFixture(t, "")
	_, s := f.signIn(t, "vic", vicPassword, "")
	w := f.do(req{method: http.MethodPost, path: "/admin/v1/accounts/42/suspend", origin: console, csrf: s.CSRF, cookie: s.cookie})
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"permission":"accounts.suspend"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	r := f.audit.last(t)
	if r.Action != admin.ActionDenied || r.Actor != "op:vic" || r.Data["permission"] != "accounts.suspend" || r.Data["reason"] != "permission" {
		t.Errorf("record %+v", r)
	}
	// A refused read is audited too.
	n := f.audit.count()
	srv := f.srv
	if err := srv.Handle(admin.Route{Method: http.MethodGet, Path: "/admin/v1/cloudsave/payload", Permission: "cloudsave.read.payload", Handler: func(http.ResponseWriter, *http.Request, *admin.Call) {}}); err != nil {
		t.Fatal(err)
	}
	if w := f.do(req{method: http.MethodGet, path: "/admin/v1/cloudsave/payload", cookie: s.cookie}); w.Code != http.StatusForbidden || f.audit.count() != n+1 {
		t.Errorf("read: %d, %d records", w.Code, f.audit.count()-n)
	}
}

func TestStateChangingRequestsNeedOriginAndCSRFToken(t *testing.T) {
	f := newFixture(t, "")
	_, s := f.signIn(t, "ada", adaPassword, f.code())
	path := "/admin/v1/accounts/42/suspend"
	for name, r := range map[string]req{
		"no token":     {origin: console},
		"wrong token":  {origin: console, csrf: s.CSRF + "x"},
		"no origin":    {csrf: s.CSRF},
		"other origin": {origin: "https://evil.example.com", csrf: s.CSRF},
	} {
		r.method, r.path, r.cookie = http.MethodPost, path, s.cookie
		w := f.do(r)
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"csrf"`) {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
		if rec := f.audit.last(t); rec.Action != admin.ActionDenied || rec.Actor != "op:ada" || rec.Data["reason"] != "csrf" {
			t.Errorf("%s: record %+v", name, rec)
		}
	}
	w := f.do(req{method: http.MethodPost, path: path, origin: console, csrf: s.CSRF, cookie: s.cookie})
	if w.Code != http.StatusOK {
		t.Fatalf("allowed: %d %s", w.Code, w.Body)
	}
	if w.Header().Get("Access-Control-Allow-Origin") != console || w.Header().Get("Access-Control-Allow-Credentials") != "true" {
		t.Errorf("CORS headers %v", w.Header())
	}
	r := f.audit.last(t)
	if r.Action != "accounts.suspend" || r.Actor != "op:ada" || r.Subject != "account:42" || r.Data["reason"] != "cheating" || r.Data["status"] != http.StatusOK || r.Data["via"] != "session" || r.Data["method"] != http.MethodPost {
		t.Errorf("record %+v", r)
	}
	// The listener's own origin passes too, for a console it serves itself.
	if w := f.do(req{method: http.MethodPost, path: path, origin: "http://admin.internal", csrf: s.CSRF, cookie: s.cookie}); w.Code != http.StatusOK {
		t.Errorf("same origin: %d", w.Code)
	}
}

func TestPreflight(t *testing.T) {
	f := newFixture(t, "")
	for origin, want := range map[string]int{console: http.StatusNoContent, "https://evil.example.com": http.StatusForbidden} {
		hr := httptest.NewRequest(http.MethodOptions, "http://admin.internal/admin/v1/session", nil)
		hr.Header.Set("Origin", origin)
		hr.Header.Set("Access-Control-Request-Method", "POST")
		w := httptest.NewRecorder()
		f.srv.ServeHTTP(w, hr)
		if w.Code != want {
			t.Errorf("%s: %d", origin, w.Code)
		}
		if want == http.StatusNoContent && (!strings.Contains(w.Header().Get("Access-Control-Allow-Headers"), admin.CSRFHeader) || !strings.Contains(w.Header().Get("Access-Control-Allow-Headers"), admin.ReasonHeader)) {
			t.Errorf("allow headers %q", w.Header().Get("Access-Control-Allow-Headers"))
		}
	}
}

func TestBearerTokens(t *testing.T) {
	f := newFixture(t, "")
	issue := func(subject, audience string) string {
		tok, _, err := f.signer.IssueFor(subject, audience)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	ci := issue("op:ci", authtoken.AdminAudience)
	w := f.do(req{method: http.MethodGet, path: admin.WhoamiPath, bearer: ci})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"via":"token"`) {
		t.Fatalf("whoami: %d %s", w.Code, w.Body)
	}
	if w := f.do(req{method: http.MethodPost, path: "/admin/v1/accounts/1/suspend", bearer: ci}); w.Code != http.StatusForbidden {
		t.Errorf("viewer token suspend: %d", w.Code)
	}
	// A token needs no CSRF token: a browser never attaches one by itself.
	if w := f.do(req{method: http.MethodPost, path: "/admin/v1/accounts/1/suspend", bearer: issue("op:ada", authtoken.AdminAudience)}); w.Code != http.StatusOK {
		t.Errorf("owner token suspend: %d %s", w.Code, w.Body)
	}
	if r := f.audit.last(t); r.Actor != "op:ada" || r.Data["via"] != "token" {
		t.Errorf("record %+v", r)
	}
	for name, tok := range map[string]string{
		"player token":     issue("op:ci", "my-game"),
		"service token":    issue("op:ci", authtoken.AccountServiceAudience),
		"unknown operator": issue("op:ghost", authtoken.AdminAudience),
		"account subject":  issue("ci", authtoken.AdminAudience),
		"garbage":          "x.y.z",
	} {
		if w := f.do(req{method: http.MethodGet, path: admin.WhoamiPath, bearer: tok}); w.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	f.clock.add(time.Hour + time.Second)
	if w := f.do(req{method: http.MethodGet, path: admin.WhoamiPath, bearer: ci}); w.Code != http.StatusUnauthorized {
		t.Errorf("expired token: %d", w.Code)
	}
	gameTokens, err := authtoken.NewVerifier(f.signer.KeySet())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.New(admin.Options{Operators: operators(), TOTP: secrets(), Audit: &memAudit{}, Tokens: gameTokens}); err == nil {
		t.Error("New accepted a verifier for the game's audience")
	}
}

func TestSessionsExpireAndSignOut(t *testing.T) {
	f := newFixture(t, "")
	_, s := f.signIn(t, "vic", vicPassword, "")
	f.clock.add(29 * time.Minute)
	if w := f.do(req{method: http.MethodGet, path: admin.WhoamiPath, cookie: s.cookie}); w.Code != http.StatusOK {
		t.Fatalf("within idle timeout: %d", w.Code)
	}
	f.clock.add(30*time.Minute + time.Second)
	if w := f.do(req{method: http.MethodGet, path: admin.WhoamiPath, cookie: s.cookie}); w.Code != http.StatusUnauthorized {
		t.Errorf("idle: %d", w.Code)
	}

	_, s = f.signIn(t, "vic", vicPassword, "")
	for range 17 {
		f.clock.add(29 * time.Minute)
		f.do(req{method: http.MethodGet, path: admin.WhoamiPath, cookie: s.cookie})
	}
	if w := f.do(req{method: http.MethodGet, path: admin.WhoamiPath, cookie: s.cookie}); w.Code != http.StatusUnauthorized {
		t.Errorf("past the session TTL: %d", w.Code)
	}

	_, s = f.signIn(t, "vic", vicPassword, "")
	if w := f.do(req{method: http.MethodDelete, path: admin.SessionPath, cookie: s.cookie}); w.Code != http.StatusForbidden {
		t.Errorf("sign-out without a CSRF token: %d", w.Code)
	}
	if w := f.do(req{method: http.MethodDelete, path: admin.SessionPath, cookie: s.cookie, origin: console, csrf: s.CSRF}); w.Code != http.StatusNoContent {
		t.Fatalf("sign-out: %d", w.Code)
	}
	if r := f.audit.last(t); r.Action != admin.ActionSignOut || r.Actor != "op:vic" {
		t.Errorf("record %+v", r)
	}
	if w := f.do(req{method: http.MethodGet, path: admin.WhoamiPath, cookie: s.cookie}); w.Code != http.StatusUnauthorized {
		t.Errorf("after sign-out: %d", w.Code)
	}
}

func TestRepeatedFailuresLockTheOperator(t *testing.T) {
	f := newFixture(t, "")
	for range 5 {
		f.signIn(t, "vic", "wrong password!!", "")
	}
	if w, _ := f.signIn(t, "vic", vicPassword, ""); w.Code != http.StatusTooManyRequests {
		t.Errorf("locked: %d", w.Code)
	}
	f.clock.add(5*time.Minute + time.Second)
	if w, _ := f.signIn(t, "vic", vicPassword, ""); w.Code != http.StatusOK {
		t.Errorf("after the lockout: %d", w.Code)
	}
}

func TestSetOperatorsEndsSessionsOfRemovedOrChangedOperators(t *testing.T) {
	f := newFixture(t, "")
	_, vic := f.signIn(t, "vic", vicPassword, "")
	_, ada := f.signIn(t, "ada", adaPassword, f.code())
	ops := operators()
	ops.Operators = slices.DeleteFunc(ops.Operators, func(o admin.Operator) bool { return o.ID == "vic" })
	ops.Operators[0].Role = admin.RoleSupport
	if err := f.srv.SetOperators(ops, secrets()); err != nil {
		t.Fatal(err)
	}
	if w := f.do(req{method: http.MethodGet, path: admin.WhoamiPath, cookie: vic.cookie}); w.Code != http.StatusUnauthorized {
		t.Errorf("removed operator: %d", w.Code)
	}
	w := f.do(req{method: http.MethodGet, path: admin.WhoamiPath, cookie: ada.cookie})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"role":"support"`) {
		t.Errorf("changed role: %d %s", w.Code, w.Body)
	}
	other, err := admin.HashPassword("another password 2", rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ops.Operators[0].Password = other
	if err := f.srv.SetOperators(ops, secrets()); err != nil {
		t.Fatal(err)
	}
	if w := f.do(req{method: http.MethodGet, path: admin.WhoamiPath, cookie: ada.cookie}); w.Code != http.StatusUnauthorized {
		t.Errorf("changed password: %d", w.Code)
	}
	ops.Operators[0].TOTP = ""
	if err := f.srv.SetOperators(ops, secrets()); err == nil {
		t.Error("SetOperators accepted a secret for an operator without totp: required")
	}
}

func TestAuditRoute(t *testing.T) {
	dir := t.TempDir()
	w, err := audit.Open(audit.Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	w.Log(audit.Record{Time: day, Actor: "op:ada", Action: "accounts.suspend", Subject: "account:1"})
	w.Log(audit.Record{Time: day.Add(time.Minute), Actor: "op:vic", Action: admin.ActionDenied, Subject: "/admin/v1/accounts/2/suspend"})
	w.Log(audit.Record{Time: day.Add(2 * time.Minute), Actor: "op:ada", Action: "accounts.revoke", Subject: "account:2"})
	w.Log(audit.Record{Time: day.Add(24 * time.Hour), Actor: "op:ada", Action: "cloudsave.restore", Subject: "account:3/slot"})
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f := newFixture(t, dir)
	tok, _, err := f.signer.IssueFor("op:ci", authtoken.AdminAudience)
	if err != nil {
		t.Fatal(err)
	}
	get := func(query string) (int, struct {
		Records []struct{ Time, Actor, Action, Subject string }
		Next    string
	}) {
		resp := f.do(req{method: http.MethodGet, path: admin.AuditPath + query, bearer: tok})
		var page struct {
			Records []struct{ Time, Actor, Action, Subject string }
			Next    string
		}
		_ = json.Unmarshal(resp.Body.Bytes(), &page)
		return resp.Code, page
	}
	code, page := get("?actor=op:ada")
	if code != http.StatusOK || len(page.Records) != 3 || page.Records[0].Time != "2026-11-30T09:00:00.000Z" || page.Records[2].Action != "cloudsave.restore" {
		t.Fatalf("%d %+v", code, page)
	}
	if _, page = get("?action=accounts.*&from=2026-11-30T09:01:00Z&to=2026-12-01T00:00:00Z"); len(page.Records) != 1 || page.Records[0].Subject != "account:2" {
		t.Errorf("filtered %+v", page)
	}
	_, first := get("?limit=2")
	_, rest := get("?limit=2&cursor=" + first.Next)
	if len(first.Records) != 2 || first.Next == "" || len(rest.Records) != 2 || rest.Next != "" || rest.Records[1].Action != "cloudsave.restore" {
		t.Errorf("pages %+v then %+v", first, rest)
	}
	for _, q := range []string{"?limit=0", "?limit=1001", "?from=yesterday", "?cursor=nope"} {
		if code, _ := get(q); code != http.StatusBadRequest {
			t.Errorf("%s: %d", q, code)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("not a log"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, page := get(""); code != http.StatusOK || len(page.Records) != 4 {
		t.Errorf("with a stray file: %d %d records", code, len(page.Records))
	}
}

func TestHandleRefusesBadRoutes(t *testing.T) {
	f := newFixture(t, "")
	h := func(http.ResponseWriter, *http.Request, *admin.Call) {}
	for name, rt := range map[string]admin.Route{
		"method":      {Method: "TRACE", Path: "/admin/v1/x", Permission: "a.b", Handler: h},
		"outside":     {Method: "GET", Path: "/v1/x", Permission: "a.b", Handler: h},
		"own path":    {Method: "GET", Path: admin.WhoamiPath, Permission: "a.b", Handler: h},
		"permission":  {Method: "GET", Path: "/admin/v1/x", Permission: "*", Handler: h},
		"action":      {Method: "GET", Path: "/admin/v1/x", Permission: "a.b", Action: "x", Handler: h},
		"no handler":  {Method: "GET", Path: "/admin/v1/x", Permission: "a.b"},
		"conflicting": {Method: "POST", Path: suspendRoute, Permission: "a.b", Handler: h},
	} {
		if err := f.srv.Handle(rt); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// TestConcurrentSignInsCannotOutrunTheLockout checks that wrong sign-ins sent at once check no more passwords than the lockout allows, and that refusals still in flight when the lock starts do not lift it.
func TestConcurrentSignInsCannotOutrunTheLockout(t *testing.T) {
	f := newFixture(t, "")
	const n = 40
	codes := make(chan int, n)
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			w, _ := f.signIn(t, "vic", "wrong password!!", "")
			codes <- w.Code
		})
	}
	wg.Wait()
	close(codes)
	checked := 0
	for c := range codes {
		switch c {
		case http.StatusUnauthorized:
			checked++
		case http.StatusTooManyRequests:
		default:
			t.Errorf("status %d", c)
		}
	}
	if checked > 5 {
		t.Errorf("%d of %d concurrent wrong sign-ins had their password checked, want at most 5", checked, n)
	}
	if checked == 5 {
		if w, _ := f.signIn(t, "vic", vicPassword, ""); w.Code != http.StatusTooManyRequests {
			t.Errorf("right password during the lockout: %d", w.Code)
		}
	}
	f.clock.add(5*time.Minute + time.Second)
	if w, _ := f.signIn(t, "vic", vicPassword, ""); w.Code != http.StatusOK {
		t.Errorf("after the lockout: %d", w.Code)
	}
}

// TestTOTPCodeIsUsedOnceAcrossServers checks that two Servers sharing Options.TOTPUsed, such as two services sharing an operators file, or one Server and its restart, accept a code once between them.
func TestTOTPCodeIsUsedOnceAcrossServers(t *testing.T) {
	used := filepath.Join(t.TempDir(), "operators.totp-used")
	opt := func(o *admin.Options) { o.TOTPUsed = used }
	a := newFixtureWith(t, "", opt)
	code := a.code()
	if w, _ := a.signIn(t, "ada", adaPassword, code); w.Code != http.StatusOK {
		t.Fatalf("first use: %d %s", w.Code, w.Body)
	}
	b := newFixtureWith(t, "", opt) // another service, or the same one restarted
	if w, _ := b.signIn(t, "ada", adaPassword, code); w.Code != http.StatusUnauthorized {
		t.Errorf("code replayed on another server: %d", w.Code)
	}
	b.clock.add(admin.TOTPPeriod)
	if w, _ := b.signIn(t, "ada", adaPassword, b.code()); w.Code != http.StatusOK {
		t.Errorf("next step's code on the other server: %d", w.Code)
	}
	// Records of steps no code is accepted for any longer are removed.
	b.clock.add(5 * admin.TOTPPeriod)
	if w, _ := b.signIn(t, "ada", adaPassword, b.code()); w.Code != http.StatusOK {
		t.Errorf("a later code: %d", w.Code)
	}
	if entries, err := os.ReadDir(used); err != nil || len(entries) != 1 {
		t.Errorf("%d records of used codes, want 1: %v", len(entries), err)
	}
	if got, want := admin.TOTPUsedDir("/etc/game/operators.yaml"), filepath.FromSlash("/etc/game/operators.totp-used"); filepath.FromSlash(got) != want {
		t.Errorf("TOTPUsedDir = %q", got)
	}
}

// failingAudit is an AuditWaiter whose queue never has room.
type failingAudit struct{ memAudit }

func (f *failingAudit) LogWait(ctx context.Context, r audit.Record) error {
	return errors.New("queue full")
}

func TestSignInIsRefusedWhenItsRecordCannotBeQueued(t *testing.T) {
	log := &failingAudit{}
	f := newFixtureWith(t, "", func(o *admin.Options) { o.Audit = log })
	w, _ := f.signIn(t, "vic", vicPassword, "")
	if w.Code != http.StatusServiceUnavailable || len(w.Result().Cookies()) != 0 {
		t.Errorf("sign-in without an audit record: %d, cookies %v", w.Code, w.Result().Cookies())
	}
}

func TestAnonymousRecordsAreThrottledPerHost(t *testing.T) {
	f := newFixture(t, "")
	for range 100 {
		f.do(req{method: http.MethodPost, path: "/admin/v1/accounts/42/suspend"})
	}
	if n := f.audit.count(); n != 30 {
		t.Errorf("%d records of 100 anonymous refusals from one host, want 30", n)
	}
	if r := f.audit.last(t); r.Data["remote"] != "192.0.2.1" {
		t.Errorf("record %+v, want the remote host", r)
	}
	f.clock.add(time.Minute)
	f.do(req{method: http.MethodPost, path: "/admin/v1/accounts/42/suspend"})
	if r := f.audit.last(t); r.Data["suppressed"] != 70 {
		t.Errorf("record after the window %+v, want the 70 left out counted", r)
	}
	// An operator's records are never throttled.
	_, s := f.signIn(t, "ada", adaPassword, f.code())
	n := f.audit.count()
	for range 40 {
		f.do(req{method: http.MethodPost, path: "/admin/v1/accounts/42/suspend", origin: console, csrf: s.CSRF, cookie: s.cookie})
	}
	if got := f.audit.count() - n; got != 40 {
		t.Errorf("%d records of 40 operator calls", got)
	}
}

func TestRevokedTokensAreRefused(t *testing.T) {
	f := newFixture(t, "")
	tok, _, err := f.signer.IssueFor("op:ci", authtoken.AdminAudience)
	if err != nil {
		t.Fatal(err)
	}
	f.clock.add(time.Minute)
	ops := operators()
	ops.Operators[2].TokensNotBefore = f.clock.Now().UTC().Format(time.RFC3339)
	if err := f.srv.SetOperators(ops, secrets()); err != nil {
		t.Fatal(err)
	}
	if w := f.do(req{method: http.MethodGet, path: admin.WhoamiPath, bearer: tok}); w.Code != http.StatusUnauthorized {
		t.Errorf("token issued before tokensNotBefore: %d", w.Code)
	}
	fresh, _, err := f.signer.IssueFor("op:ci", authtoken.AdminAudience)
	if err != nil {
		t.Fatal(err)
	}
	if w := f.do(req{method: http.MethodGet, path: admin.WhoamiPath, bearer: fresh}); w.Code != http.StatusOK {
		t.Errorf("token issued after tokensNotBefore: %d", w.Code)
	}
}

func TestRequireRecordsEveryRefusal(t *testing.T) {
	f := newFixture(t, "")
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := admin.Require(f.srv, w, r, "server.restart"); ok {
			w.WriteHeader(http.StatusNoContent)
		}
	})
	if err := f.srv.Mount("/admin/v1/restart", h); err != nil {
		t.Fatal(err)
	}
	_, vic := f.signIn(t, "vic", vicPassword, "")
	for name, c := range map[string]struct {
		r      req
		reason string
	}{
		"unauthenticated": {req{origin: console}, admin.DenialUnauthenticated},
		"csrf":            {req{origin: console, cookie: vic.cookie}, admin.DenialCSRF},
		"permission":      {req{origin: console, cookie: vic.cookie, csrf: vic.CSRF}, admin.DenialPermission},
	} {
		n := f.audit.count()
		c.r.method, c.r.path = http.MethodPost, "/admin/v1/restart"
		f.do(c.r)
		if f.audit.count() != n+1 {
			t.Errorf("%s: no record", name)
			continue
		}
		if r := f.audit.last(t); r.Action != admin.ActionDenied || r.Data["reason"] != c.reason {
			t.Errorf("%s: record %+v", name, r)
		}
	}
}
