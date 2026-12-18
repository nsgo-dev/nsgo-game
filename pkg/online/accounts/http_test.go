package accounts_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
)

type httpCreds struct {
	Account string `json:"account"`
	Session string `json:"session"`
	Token   string `json:"token"`
	Expires string `json:"expires"`
	Created bool   `json:"created"`
}

// call serves one request on h without a network and decodes a JSON answer into out.
func call(t *testing.T, h http.Handler, method, path, bearer, body string, out any) (int, http.Header) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if out != nil && rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatalf("%s %s: %v in %q", method, path, err, rec.Body)
		}
	}
	return rec.Code, rec.Header()
}

// accountsToken refreshes session for a token the account service's own bearer endpoints accept.
func accountsToken(t *testing.T, h http.Handler, session string) string {
	t.Helper()
	var c httpCreds
	if code, _ := call(t, h, "POST", "/v1/refresh", "", `{"session":"`+session+`","audience":"accounts"}`, &c); code != http.StatusOK || c.Token == "" {
		t.Fatalf("refresh for accounts = %d %+v", code, c)
	}
	return c.Token
}

func TestHTTPGuestUpgradeAndSecondDevice(t *testing.T) {
	f := newFixture(t, nil)
	h := f.svc.Handler()

	var guest httpCreds
	code, hdr := call(t, h, "POST", "/v1/guest", "", "", &guest)
	if code != http.StatusCreated || !guest.Created || guest.Session == "" || guest.Token == "" || guest.Expires != "2026-11-23T12:15:00Z" {
		t.Fatalf("guest = %d %+v", code, guest)
	}
	if hdr.Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q", hdr.Get("Cache-Control"))
	}
	self := accountsToken(t, h, guest.Session)
	if code, _ := call(t, h, "POST", "/v1/link/email", self, `{"email":"ada@example.com","password":"correct horse battery"}`, nil); code != http.StatusNoContent {
		t.Fatalf("link email = %d", code)
	}
	if code, _ := call(t, h, "POST", "/v1/link/identity", self, `{"provider":"gamecenter","credential":"gc-signature-device-1"}`, nil); code != http.StatusNoContent {
		t.Fatalf("link identity = %d", code)
	}
	var byEmail, byIdentity httpCreds
	if code, _ := call(t, h, "POST", "/v1/signin/email", "", `{"email":"ada@example.com","password":"correct horse battery"}`, &byEmail); code != http.StatusOK || byEmail.Account != guest.Account {
		t.Fatalf("sign in by email = %d %+v", code, byEmail)
	}
	if code, _ := call(t, h, "POST", "/v1/signin/identity", "", `{"provider":"gamecenter","credential":"gc-signature-device-2"}`, &byIdentity); code != http.StatusOK || byIdentity.Account != guest.Account {
		t.Fatalf("sign in by identity = %d %+v", code, byIdentity)
	}
	var me struct {
		Account    string `json:"account"`
		Email      string `json:"email"`
		Guest      bool   `json:"guest"`
		Identities []struct {
			Provider string `json:"provider"`
			Subject  string `json:"subject"`
		} `json:"identities"`
	}
	if code, _ := call(t, h, "GET", "/v1/me", accountsToken(t, h, byIdentity.Session), "", &me); code != http.StatusOK || me.Account != guest.Account || me.Email != "ada@example.com" || me.Guest || len(me.Identities) != 1 || me.Identities[0].Subject != "G:1234" {
		t.Fatalf("me = %d %+v", code, me)
	}
	var refreshed httpCreds
	if code, _ := call(t, h, "POST", "/v1/refresh", "", `{"session":"`+byEmail.Session+`"}`, &refreshed); code != http.StatusOK || refreshed.Account != guest.Account || refreshed.Session != byEmail.Session {
		t.Fatalf("refresh = %d %+v", code, refreshed)
	}
	if code, _ := call(t, h, "POST", "/v1/signout", "", `{"session":"`+byEmail.Session+`"}`, nil); code != http.StatusNoContent {
		t.Fatalf("sign out = %d", code)
	}
	var e struct{ Error string }
	if code, _ := call(t, h, "POST", "/v1/refresh", "", `{"session":"`+byEmail.Session+`"}`, &e); code != http.StatusUnauthorized || e.Error != "invalid_credentials" {
		t.Fatalf("refresh after sign out = %d %+v", code, e)
	}

	// The key set the service publishes verifies its tokens.
	req := httptest.NewRequest("GET", "/v1/keys", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	ks, err := authtoken.ParseKeySet(rec.Body.Bytes())
	if err != nil || rec.Header().Get("Content-Type") != "application/yaml" {
		t.Fatalf("keys = %v, %q", err, rec.Header().Get("Content-Type"))
	}
	v, _ := authtoken.NewVerifier(ks)
	v.Now = f.clock.Now
	if c, err := v.Verify(guest.Token); err != nil || c.Subject != guest.Account {
		t.Fatalf("verify with published keys = %+v, %v", c, err)
	}
}

func TestHTTPPasswordAndUnlinkIdentity(t *testing.T) {
	f := newFixture(t, nil)
	h := f.svc.Handler()
	var guest httpCreds
	call(t, h, "POST", "/v1/guest", "", "{}", &guest)
	self := accountsToken(t, h, guest.Session)
	if code, _ := call(t, h, "POST", "/v1/link/email", self, `{"email":"ada@example.com","password":"correct horse battery"}`, nil); code != http.StatusNoContent {
		t.Fatalf("link email = %d", code)
	}
	var laptop httpCreds
	if code, _ := call(t, h, "POST", "/v1/signin/email", "", `{"email":"ada@example.com","password":"correct horse battery"}`, &laptop); code != http.StatusOK {
		t.Fatalf("sign in on a second device = %d", code)
	}
	if code, _ := call(t, h, "POST", "/v1/password", self, `{"oldPassword":"correct horse battery","newPassword":"new correct password","session":"`+guest.Session+`"}`, nil); code != http.StatusNoContent {
		t.Fatalf("change password = %d", code)
	}
	if code, _ := call(t, h, "POST", "/v1/refresh", "", `{"session":"`+laptop.Session+`"}`, nil); code != http.StatusUnauthorized {
		t.Fatalf("refresh on the other device after the change = %d, want 401", code)
	}
	if code, _ := call(t, h, "POST", "/v1/refresh", "", `{"session":"`+guest.Session+`"}`, nil); code != http.StatusOK {
		t.Fatalf("refresh on the changing device = %d, want 200", code)
	}
	if code, _ := call(t, h, "POST", "/v1/password", self, `{"oldPassword":"new correct password","newPassword":"third correct password","session":"`+laptop.Session+`"}`, nil); code != http.StatusUnauthorized {
		t.Fatalf("change password keeping a revoked session = %d, want 401", code)
	}
	if code, _ := call(t, h, "POST", "/v1/signin/email", "", `{"email":"ada@example.com","password":"new correct password"}`, &httpCreds{}); code != http.StatusOK {
		t.Fatalf("sign in with changed password = %d", code)
	}
	if code, _ := call(t, h, "POST", "/v1/link/identity", self, `{"provider":"gamecenter","credential":"gc-signature-device-1"}`, nil); code != http.StatusNoContent {
		t.Fatalf("link identity = %d", code)
	}
	if code, _ := call(t, h, "POST", "/v1/unlink/identity", self, `{"provider":"gamecenter"}`, nil); code != http.StatusNoContent {
		t.Fatalf("unlink identity = %d", code)
	}
}

func TestHTTPExportAndDeleteAccount(t *testing.T) {
	f := newFixture(t, nil)
	h := f.svc.Handler()
	var c httpCreds
	if code, _ := call(t, h, "POST", "/v1/register", "", `{"email":"ada@example.com","password":"correct horse battery"}`, &c); code != http.StatusCreated {
		t.Fatalf("register = %d", code)
	}
	self := accountsToken(t, h, c.Session)
	if code, _ := call(t, h, "POST", "/v1/link/identity", self, `{"provider":"gamecenter","credential":"gc-signature-device-1"}`, nil); code != http.StatusNoContent {
		t.Fatalf("link identity = %d", code)
	}
	var raw map[string]any
	code, _ := call(t, h, "GET", "/v1/me/export", self, "", &raw)
	if code != http.StatusOK {
		t.Fatalf("export = %d", code)
	}
	data, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{c.Session, self, "argon2id", "SecretHash"} {
		if strings.Contains(string(data), leak) {
			t.Fatalf("export contains %q: %s", leak, data)
		}
	}
	var export accounts.Export
	if err := json.Unmarshal(data, &export); err != nil {
		t.Fatal(err)
	}
	if export.Account.ID != c.Account || export.Account.Email != "ada@example.com" || export.Account.Created.IsZero() || len(export.Identities) != 1 || export.Identities[0].Provider != "gamecenter" {
		t.Fatalf("export = %s", data)
	}
	account, ok := raw["account"].(map[string]any)
	if !ok || account["id"] != c.Account || account["email"] != "ada@example.com" {
		t.Fatalf("export keys = %s", data)
	}

	if code, _ := call(t, h, "DELETE", "/v1/me", self, "", nil); code != http.StatusNoContent {
		t.Fatalf("delete = %d", code)
	}
	if code, _ := call(t, h, "POST", "/v1/refresh", "", `{"session":"`+c.Session+`"}`, nil); code != http.StatusUnauthorized {
		t.Fatalf("refresh after delete = %d, want 401", code)
	}
	if code, _ := call(t, h, "POST", "/v1/signin/email", "", `{"email":"ada@example.com","password":"correct horse battery"}`, nil); code != http.StatusUnauthorized {
		t.Fatalf("sign in after delete = %d, want 401", code)
	}
	if code, _ := call(t, h, "GET", "/v1/me/export", self, "", nil); code != http.StatusNotFound {
		t.Fatalf("export after delete = %d, want 404", code)
	}
}

func TestHTTPErrors(t *testing.T) {
	f := newFixture(t, nil)
	h := f.svc.Handler()
	var guest httpCreds
	call(t, h, "POST", "/v1/guest", "", "{}", &guest)
	call(t, h, "POST", "/v1/register", "", `{"email":"ada@example.com","password":"correct horse battery"}`, nil)
	cases := []struct {
		name, method, path, bearer, body string
		status                           int
		code                             string
	}{
		{"unknown field", "POST", "/v1/register", "", `{"email":"x@example.com","password":"correct horse battery","admin":true}`, 400, "bad_request"},
		{"not json", "POST", "/v1/signin/email", "", `email=x`, 400, "bad_request"},
		{"trailing data", "POST", "/v1/signin/email", "", `{"email":"x@example.com","password":"y"} {}`, 400, "bad_request"},
		{"trailing brace", "POST", "/v1/signin/email", "", `{"email":"x@example.com","password":"y"}}`, 400, "bad_request"},
		{"too large", "POST", "/v1/register", "", `{"email":"` + strings.Repeat("a", 40<<10) + `"}`, 413, "request_too_large"},
		{"invalid email", "POST", "/v1/register", "", `{"email":"nope","password":"correct horse battery"}`, 400, "invalid_email"},
		{"weak password", "POST", "/v1/register", "", `{"email":"x@example.com","password":"short"}`, 400, "weak_password"},
		{"taken", "POST", "/v1/register", "", `{"email":"ada@example.com","password":"correct horse battery"}`, 409, "taken"},
		{"wrong password", "POST", "/v1/signin/email", "", `{"email":"ada@example.com","password":"wrong password!"}`, 401, "invalid_credentials"},
		{"unknown provider", "POST", "/v1/signin/identity", "", `{"provider":"steam","credential":"t"}`, 400, "unknown_provider"},
		{"no bearer", "GET", "/v1/me", "", "", 401, "invalid_token"},
		{"bad bearer", "POST", "/v1/link/email", "not-a-token", `{}`, 401, "invalid_token"},
		{"game server token", "POST", "/v1/link/identity", guest.Token, `{"provider":"gamecenter","credential":"gc-signature-device-1"}`, 401, "invalid_token"},
		{"link identity", "POST", "/v1/link/identity", accountsToken(t, h, guest.Session), `{"provider":"gamecenter","credential":"gc-signature-device-1"}`, 204, ""},
		{"unknown audience", "POST", "/v1/refresh", "", `{"session":"` + guest.Session + `","audience":"bank"}`, 400, "unknown_audience"},
		{"audience on signout", "POST", "/v1/signout", "", `{"session":"` + guest.Session + `","audience":"accounts"}`, 400, "bad_request"},
		{"forged identity", "POST", "/v1/signin/identity", "", `{"provider":"gamecenter","credential":"forged"}`, 401, "invalid_credentials"},
	}
	for _, tc := range cases {
		var e struct{ Error string }
		code, hdr := call(t, h, tc.method, tc.path, tc.bearer, tc.body, &e)
		if code != tc.status || e.Error != tc.code {
			t.Errorf("%s: %d %q, want %d %q", tc.name, code, e.Error, tc.status, tc.code)
		}
		if tc.code == "invalid_token" && !strings.Contains(hdr.Get("WWW-Authenticate"), "Bearer") {
			t.Errorf("%s: no WWW-Authenticate", tc.name)
		}
	}
	if code, _ := call(t, h, "GET", "/v1/guest", "", "", nil); code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /v1/guest = %d", code)
	}
}

func TestHTTPCORS(t *testing.T) {
	f := newFixture(t, func(c *accounts.Config, _ *accounts.Options) {
		c.AllowedOrigins = []string{"https://play.example.com", "http://localhost:8080"}
	})
	h := f.svc.Handler()

	preflight := func(handler http.Handler, path, origin, method, headers string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodOptions, path, nil)
		req.Header.Set("Origin", origin)
		req.Header.Set("Access-Control-Request-Method", method)
		if headers != "" {
			req.Header.Set("Access-Control-Request-Headers", headers)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// Preflight from listed origins succeeds on both POST and GET endpoints.
	for _, tc := range []struct{ path, origin, method string }{
		{"/v1/guest", "https://play.example.com", http.MethodPost},
		{"/v1/me", "http://localhost:8080", http.MethodGet},
	} {
		rec := preflight(h, tc.path, tc.origin, tc.method, "authorization, content-type")
		hdr := rec.Header()
		if rec.Code != http.StatusNoContent ||
			hdr.Get("Access-Control-Allow-Origin") != tc.origin ||
			hdr.Get("Access-Control-Allow-Methods") != "GET, POST, DELETE" ||
			hdr.Get("Access-Control-Allow-Headers") != "Authorization, Content-Type" ||
			hdr.Get("Access-Control-Max-Age") != "600" ||
			hdr.Get("Cache-Control") != "no-store" ||
			!slices.Equal(hdr.Values("Vary"), []string{"Origin", "Access-Control-Request-Method", "Access-Control-Request-Headers"}) {
			t.Fatalf("preflight %s from %s = %d %v", tc.path, tc.origin, rec.Code, hdr)
		}
	}

	// Preflight from an unlisted origin is refused with no CORS allow headers.
	if rec := preflight(h, "/v1/guest", "https://evil.example.com", http.MethodPost, "content-type"); rec.Code != http.StatusForbidden || rec.Header().Get("Access-Control-Allow-Origin") != "" || rec.Header().Get("Vary") != "Origin" {
		t.Fatalf("foreign preflight = %d %v", rec.Code, rec.Header())
	}

	// Default configuration (no AllowedOrigins) refuses cross-origin preflights.
	noCORS := newFixture(t, nil).svc.Handler()
	if rec := preflight(noCORS, "/v1/guest", "https://play.example.com", http.MethodPost, "content-type"); rec.Code != http.StatusForbidden || rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("empty allowedOrigins preflight = %d %v", rec.Code, rec.Header())
	}

	// Real POST /v1/guest and GET /v1/me from a listed origin carry Access-Control-Allow-Origin and Vary: Origin.
	req := httptest.NewRequest(http.MethodPost, "/v1/guest", strings.NewReader("{}"))
	req.Header.Set("Origin", "https://play.example.com")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated || rec.Header().Get("Access-Control-Allow-Origin") != "https://play.example.com" || rec.Header().Get("Vary") != "Origin" {
		t.Fatalf("POST /v1/guest = %d %v", rec.Code, rec.Header())
	}
	var guest httpCreds
	if err := json.Unmarshal(rec.Body.Bytes(), &guest); err != nil {
		t.Fatal(err)
	}
	self := accountsToken(t, h, guest.Session)

	req = httptest.NewRequest(http.MethodGet, "/v1/me", nil)
	req.Header.Set("Origin", "https://play.example.com")
	req.Header.Set("Authorization", "Bearer "+self)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Access-Control-Allow-Origin") != "https://play.example.com" || rec.Header().Get("Vary") != "Origin" {
		t.Fatalf("GET /v1/me = %d %v", rec.Code, rec.Header())
	}

	// Error responses to a listed origin still carry Access-Control-Allow-Origin so the browser can read the error code.
	req = httptest.NewRequest(http.MethodGet, "/v1/me", nil)
	req.Header.Set("Origin", "https://play.example.com")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized || rec.Header().Get("Access-Control-Allow-Origin") != "https://play.example.com" || rec.Header().Get("Vary") != "Origin" {
		t.Fatalf("unauthed GET /v1/me = %d %v", rec.Code, rec.Header())
	}

	// Real request from an unlisted origin gets Vary: Origin and no Access-Control-Allow-Origin.
	req = httptest.NewRequest(http.MethodGet, "/v1/me", nil)
	req.Header.Set("Origin", "https://evil.example.com")
	req.Header.Set("Authorization", "Bearer "+self)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Access-Control-Allow-Origin") != "" || rec.Header().Get("Vary") != "Origin" {
		t.Fatalf("foreign GET /v1/me = %d %v", rec.Code, rec.Header())
	}

	// Native request without Origin gets no CORS or Vary headers.
	req = httptest.NewRequest(http.MethodGet, "/v1/me", nil)
	req.Header.Set("Authorization", "Bearer "+self)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Access-Control-Allow-Origin") != "" || rec.Header().Get("Vary") != "" {
		t.Fatalf("native GET /v1/me = %d %v", rec.Code, rec.Header())
	}
}

// TestHTTPAccountEndpointsRefuseGameServerToken checks that the token a device sends its game server cannot change or read the account: linking and the profile need a token issued for the account service itself.
func TestHTTPAccountEndpointsRefuseGameServerToken(t *testing.T) {
	f := newFixture(t, func(c *accounts.Config, _ *accounts.Options) { c.Audiences = []string{"cloudsave"} })
	h := f.svc.Handler()
	var guest httpCreds
	if code, _ := call(t, h, "POST", "/v1/guest", "", "", &guest); code != http.StatusCreated {
		t.Fatalf("guest = %d", code)
	}
	for _, r := range []struct{ method, path, body string }{
		{"POST", "/v1/link/email", `{"email":"mallory@example.com","password":"correct horse battery"}`},
		{"POST", "/v1/link/identity", `{"provider":"gamecenter","credential":"gc-signature-device-1"}`},
		{"GET", "/v1/me", ""},
	} {
		if code, _ := call(t, h, r.method, r.path, guest.Token, r.body, nil); code != http.StatusUnauthorized {
			t.Errorf("%s %s with a game server token = %d, want 401", r.method, r.path, code)
		}
	}
	if code, _ := call(t, h, "POST", "/v1/signin/email", "", `{"email":"mallory@example.com","password":"correct horse battery"}`, nil); code != http.StatusUnauthorized {
		t.Fatalf("sign in with the linked email = %d, want 401", code)
	}

	// A token for another service is no good here either, and the service's own token is no good to a game server.
	var saves httpCreds
	if code, _ := call(t, h, "POST", "/v1/refresh", "", `{"session":"`+guest.Session+`","audience":"cloudsave"}`, &saves); code != http.StatusOK {
		t.Fatalf("refresh for cloudsave = %d", code)
	}
	if code, _ := call(t, h, "GET", "/v1/me", saves.Token, "", nil); code != http.StatusUnauthorized {
		t.Errorf("GET /v1/me with a cloudsave token = %d, want 401", code)
	}
	self := accountsToken(t, h, guest.Session)
	for _, tok := range []string{self, saves.Token} {
		if _, err := f.svc.Authenticate(tok); !errors.Is(err, authtoken.ErrAudience) {
			t.Errorf("Authenticate(token for another audience) = %v, want ErrAudience", err)
		}
		if _, err := f.gameServer(t).Verify(tok); !errors.Is(err, authtoken.ErrAudience) {
			t.Errorf("game server Verify(token for another audience) = %v, want ErrAudience", err)
		}
	}
	if code, _ := call(t, h, "GET", "/v1/me", self, "", nil); code != http.StatusOK {
		t.Errorf("GET /v1/me with an accounts token = %d", code)
	}
}
