package backend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/cors"
)

func okAuth(*http.Request) (Caller, error) {
	return Caller{AccountID: "player-1"}, nil
}

func TestNewWithOptionsValidation(t *testing.T) {
	badOpts := map[string]Options{
		"wildcard origin":             {AllowedOrigins: []string{"*"}},
		"host wildcard origin":        {AllowedOrigins: []string{"https://*.example.com"}},
		"origin with path":            {AllowedOrigins: []string{"https://play.example.com/game"}},
		"origin with trailing slash":  {AllowedOrigins: []string{"https://play.example.com/"}},
		"origin with CRLF":            {AllowedOrigins: []string{"https://play.example.com\r\nX-Evil: 1"}},
		"duplicate origin":            {AllowedOrigins: []string{"https://play.example.com", "https://play.example.com"}},
		"negative rate limit":         {RateLimit: RateLimit{Limit: -1, Window: time.Minute}},
		"negative rate window":        {RateLimit: RateLimit{Limit: 5, Window: -time.Second}},
		"rate limit without window":   {RateLimit: RateLimit{Limit: 5}},
		"rate window without limit":   {RateLimit: RateLimit{Window: time.Minute}},
		"rate window shorter than ns": {RateLimit: RateLimit{Limit: 10, Window: 5 * time.Nanosecond}},
		"guest limit without window":  {GuestCreateRateLimit: RateLimit{Limit: 2}},
		"guest negative limit":        {GuestCreateRateLimit: RateLimit{Limit: -2, Window: time.Minute}},
		"negative max buckets":        {MaxRateLimitBuckets: -1},
		"empty guest path":            {GuestCreatePaths: []string{""}},
		"relative guest path":         {GuestCreatePaths: []string{"accounts/v1/guest"}},
		"unclean guest path":          {GuestCreatePaths: []string{"/accounts//v1/guest"}},
		"trailing slash guest path":   {GuestCreatePaths: []string{"/accounts/v1/guest/"}},
		"duplicate guest path":        {GuestCreatePaths: []string{"/accounts/v1/guest", "/accounts/v1/guest"}},
		"empty trusted proxy":         {TrustedProxies: []string{""}},
		"invalid trusted proxy IP":    {TrustedProxies: []string{"not-an-ip"}},
		"invalid trusted proxy CIDR":  {TrustedProxies: []string{"10.0.0.1/99"}},
		"trusted proxy with port":     {TrustedProxies: []string{"127.0.0.1:8080"}},
		"trusted proxy with zone":     {TrustedProxies: []string{"fe80::1%eth0"}},
	}
	for name, opts := range badOpts {
		t.Run(name, func(t *testing.T) {
			if _, err := NewWithOptions(okAuth, opts); err == nil {
				t.Fatalf("NewWithOptions(%s) succeeded, want error", name)
			}
		})
	}

	// Mutating slices after construction must not affect the live backend.
	origins := []string{"https://play.example.com"}
	guestPaths := []string{"/accounts/v1/guest"}
	proxies := []string{"127.0.0.1"}
	b, err := NewWithOptions(okAuth, Options{
		AllowedOrigins:       origins,
		GuestCreatePaths:     guestPaths,
		TrustedProxies:       proxies,
		RateLimit:            RateLimit{Limit: 10, Window: time.Minute},
		GuestCreateRateLimit: RateLimit{Limit: 1, Window: time.Minute},
	})
	if err != nil {
		t.Fatalf("NewWithOptions valid = %v", err)
	}
	origins[0] = "https://evil.example.com"
	guestPaths[0] = "/other"
	proxies[0] = "203.0.113.99"

	if !b.allowedOrigins["https://play.example.com"] || b.allowedOrigins["https://evil.example.com"] {
		t.Fatalf("allowedOrigins mutated through caller slice: %v", b.allowedOrigins)
	}
	if _, ok := b.guestPaths["/accounts/v1/guest"]; !ok {
		t.Fatalf("guestPaths mutated through caller slice: %v", b.guestPaths)
	}
}

func TestRPCCORSAllowedAndDisallowedOrigins(t *testing.T) {
	b, err := NewWithOptions(func(r *http.Request) (Caller, error) {
		if r.Header.Get("Authorization") != "Bearer good" {
			return Caller{}, errors.New("bad token")
		}
		return Caller{AccountID: "acct-1"}, nil
	}, Options{
		AllowedOrigins: []string{"https://play.example.com", "http://localhost:8080"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var rpcCalls int
	if err := b.RPC("claim", func(_ context.Context, c Caller, raw json.RawMessage) (any, error) {
		rpcCalls++
		if string(raw) == `{"conflict":true}` {
			return nil, StatusError{Code: http.StatusConflict, Err: errors.New("already claimed")}
		}
		return map[string]string{"account": c.AccountID}, nil
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Preflight from allowed origin succeeds with 204 and full CORS headers.
	for _, origin := range []string{"https://play.example.com", "http://localhost:8080"} {
		req := httptest.NewRequest(http.MethodOptions, "/v1/rpc/claim", nil)
		req.Header.Set("Origin", origin)
		req.Header.Set("Access-Control-Request-Method", http.MethodPost)
		req.Header.Set("Access-Control-Request-Headers", "authorization, content-type")
		rec := httptest.NewRecorder()
		b.ServeHTTP(rec, req)
		if rec.Code != http.StatusNoContent || rpcCalls != 0 {
			t.Fatalf("preflight(%s) status=%d rpcCalls=%d", origin, rec.Code, rpcCalls)
		}
		hdr := rec.Header()
		if hdr.Get("Access-Control-Allow-Origin") != origin ||
			hdr.Get("Access-Control-Allow-Methods") != http.MethodPost ||
			hdr.Get("Access-Control-Allow-Headers") != "Authorization, Content-Type" ||
			hdr.Get("Access-Control-Max-Age") != "600" ||
			hdr.Get("Cache-Control") != "no-store" ||
			!slices.Equal(hdr.Values("Vary"), []string{"Origin", "Access-Control-Request-Method", "Access-Control-Request-Headers"}) {
			t.Fatalf("preflight(%s) headers=%v", origin, hdr)
		}
	}

	// 2. Actual POST RPC from allowed origin succeeds with CORS headers.
	req := httptest.NewRequest(http.MethodPost, "/v1/rpc/claim", strings.NewReader(`{}`))
	req.Header.Set("Origin", "https://play.example.com")
	req.Header.Set("Authorization", "Bearer good")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	b.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rpcCalls != 1 ||
		rec.Header().Get("Access-Control-Allow-Origin") != "https://play.example.com" ||
		rec.Header().Get("Vary") != "Origin" {
		t.Fatalf("allowed POST status=%d rpcCalls=%d headers=%v body=%s", rec.Code, rpcCalls, rec.Header(), rec.Body.String())
	}

	// 3. Error responses (401 and 409) to an allowed origin keep Access-Control-Allow-Origin so browsers can read them.
	for _, tc := range []struct {
		name, auth, body string
		wantStatus       int
	}{
		{"unauthorized", "", `{}`, http.StatusUnauthorized},
		{"conflict", "Bearer good", `{"conflict":true}`, http.StatusConflict},
	} {
		req := httptest.NewRequest(http.MethodPost, "/v1/rpc/claim", strings.NewReader(tc.body))
		req.Header.Set("Origin", "https://play.example.com")
		if tc.auth != "" {
			req.Header.Set("Authorization", tc.auth)
		}
		rec := httptest.NewRecorder()
		b.ServeHTTP(rec, req)
		if rec.Code != tc.wantStatus ||
			rec.Header().Get("Access-Control-Allow-Origin") != "https://play.example.com" ||
			rec.Header().Get("Vary") != "Origin" {
			t.Fatalf("%s status=%d headers=%v", tc.name, rec.Code, rec.Header())
		}
	}

	// 4. Preflight from disallowed or malformed/CRLF origin is refused with 403 and no ACAO.
	for _, origin := range []string{"https://evil.example.com", "https://play.example.com\r\nX-Inject: 1", "null"} {
		req := httptest.NewRequest(http.MethodOptions, "/v1/rpc/claim", nil)
		req.Header.Set("Origin", origin)
		req.Header.Set("Access-Control-Request-Method", http.MethodPost)
		rec := httptest.NewRecorder()
		b.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden ||
			rec.Header().Get("Access-Control-Allow-Origin") != "" ||
			rec.Header().Get("Cache-Control") != "no-store" ||
			rec.Header().Get("Vary") != "Origin" {
			t.Fatalf("disallowed preflight(%q) status=%d headers=%v", origin, rec.Code, rec.Header())
		}
	}

	// 5. Direct POST from disallowed origin omits Access-Control-Allow-Origin and includes Vary: Origin.
	req = httptest.NewRequest(http.MethodPost, "/v1/rpc/claim", strings.NewReader(`{}`))
	req.Header.Set("Origin", "https://evil.example.com")
	req.Header.Set("Authorization", "Bearer good")
	rec = httptest.NewRecorder()
	b.ServeHTTP(rec, req)
	if rec.Header().Get("Access-Control-Allow-Origin") != "" || rec.Header().Get("Vary") != "Origin" {
		t.Fatalf("disallowed POST headers=%v", rec.Header())
	}

	// 6. Native client without Origin receives no CORS or Vary headers.
	req = httptest.NewRequest(http.MethodPost, "/v1/rpc/claim", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer good")
	rec = httptest.NewRecorder()
	b.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Access-Control-Allow-Origin") != "" || rec.Header().Get("Vary") != "" {
		t.Fatalf("native POST status=%d headers=%v", rec.Code, rec.Header())
	}

	// 7. Default New(auth) with no AllowedOrigins refuses cross-origin preflights.
	noCORS := New(okAuth)
	_ = noCORS.RPC("ping", func(context.Context, Caller, json.RawMessage) (any, error) { return "pong", nil })
	req = httptest.NewRequest(http.MethodOptions, "/v1/rpc/ping", nil)
	req.Header.Set("Origin", "https://play.example.com")
	req.Header.Set("Access-Control-Request-Method", http.MethodPost)
	rec = httptest.NewRecorder()
	noCORS.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("default New preflight status=%d headers=%v", rec.Code, rec.Header())
	}
}

func TestMountedServiceCORSNotDuplicated(t *testing.T) {
	b, err := NewWithOptions(okAuth, Options{
		AllowedOrigins: []string{"https://play.example.com"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Mount a cloudsave-like service that owns its own CORS policy with PUT/DELETE and custom headers.
	svcMux := http.NewServeMux()
	svcMux.HandleFunc("GET /v1/slots/main", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		w.WriteHeader(http.StatusOK)
	})
	svcHandler := cors.Wrap(svcMux, cors.Policy{
		Origins:       []string{"https://play.example.com"},
		Methods:       []string{http.MethodGet, http.MethodPut, http.MethodDelete},
		Headers:       []string{"Authorization", "Content-Type", "If-Match", "If-None-Match"},
		ExposeHeaders: []string{"ETag", "Save-Version"},
	})
	if err := b.Mount("/saves/", svcHandler); err != nil {
		t.Fatal(err)
	}

	// Preflight to mounted service preserves the service's methods/headers without duplication.
	req := httptest.NewRequest(http.MethodOptions, "/saves/v1/slots/main", nil)
	req.Header.Set("Origin", "https://play.example.com")
	req.Header.Set("Access-Control-Request-Method", http.MethodPut)
	rec := httptest.NewRecorder()
	b.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("mounted preflight status=%d", rec.Code)
	}
	if got := rec.Header().Values("Access-Control-Allow-Origin"); !slices.Equal(got, []string{"https://play.example.com"}) {
		t.Fatalf("mounted preflight ACAO=%v", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Methods"); got != "GET, PUT, DELETE" {
		t.Fatalf("mounted preflight ACAM=%q, want GET, PUT, DELETE", got)
	}
	if !strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), "If-Match") {
		t.Fatalf("mounted preflight ACAH=%q, missing If-Match", rec.Header().Get("Access-Control-Allow-Headers"))
	}

	// Real GET to mounted service gets exactly one ACAO and one Vary: Origin.
	req = httptest.NewRequest(http.MethodGet, "/saves/v1/slots/main", nil)
	req.Header.Set("Origin", "https://play.example.com")
	rec = httptest.NewRecorder()
	b.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("mounted GET status=%d", rec.Code)
	}
	if got := rec.Header().Values("Access-Control-Allow-Origin"); !slices.Equal(got, []string{"https://play.example.com"}) {
		t.Fatalf("mounted GET ACAO=%v", got)
	}
	if got := rec.Header().Values("Vary"); !slices.Equal(got, []string{"Origin"}) {
		t.Fatalf("mounted GET Vary=%v", got)
	}
	if got := rec.Header().Get("Access-Control-Expose-Headers"); got != "ETag, Save-Version" {
		t.Fatalf("mounted GET expose=%q", got)
	}
}

func TestGeneralRateLimitAndRecovery(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	b, err := NewWithOptions(okAuth, Options{
		AllowedOrigins: []string{"https://play.example.com"},
		RateLimit:      RateLimit{Limit: 3, Window: 30 * time.Second},
		Now:            func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	var calls int
	if err := b.RPC("ping", func(context.Context, Caller, json.RawMessage) (any, error) {
		calls++
		return map[string]bool{"ok": true}, nil
	}); err != nil {
		t.Fatal(err)
	}

	doRPC := func(remoteAddr, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1/rpc/ping", strings.NewReader(`{}`))
		req.RemoteAddr = remoteAddr
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		b.ServeHTTP(rec, req)
		return rec
	}

	// Preflight requests do not consume rate-limit quota.
	for range 5 {
		req := httptest.NewRequest(http.MethodOptions, "/v1/rpc/ping", nil)
		req.RemoteAddr = "198.51.100.10:1111"
		req.Header.Set("Origin", "https://play.example.com")
		req.Header.Set("Access-Control-Request-Method", http.MethodPost)
		rec := httptest.NewRecorder()
		b.ServeHTTP(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("preflight status=%d", rec.Code)
		}
	}

	// First 3 requests from 198.51.100.10 (across different ephemeral ports) succeed.
	for i := range 3 {
		rec := doRPC(fmt.Sprintf("198.51.100.10:%d", 10000+i), "https://play.example.com")
		if rec.Code != http.StatusOK {
			t.Fatalf("req #%d status=%d, want 200", i+1, rec.Code)
		}
	}
	if calls != 3 {
		t.Fatalf("calls=%d, want 3", calls)
	}

	// 4th request returns 429 with Retry-After, JSON error, and CORS headers for allowed origin.
	rec := doRPC("198.51.100.10:20000", "https://play.example.com")
	if rec.Code != http.StatusTooManyRequests || calls != 3 {
		t.Fatalf("4th req status=%d calls=%d, want 429 and 3", rec.Code, calls)
	}
	if got := rec.Header().Get("Retry-After"); got != "10" {
		t.Fatalf("Retry-After=%q, want 10", got)
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "https://play.example.com" ||
		rec.Header().Get("Access-Control-Expose-Headers") != "Retry-After" ||
		rec.Header().Get("Vary") != "Origin" ||
		rec.Header().Get("Cache-Control") != "no-store" ||
		rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("429 headers=%v", rec.Header())
	}
	var errBody struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil || errBody.Error != "rate_limited" {
		t.Fatalf("429 body=%q err=%v", rec.Body.String(), err)
	}

	// Disallowed origin on 429 must NOT echo ACAO.
	rec = doRPC("198.51.100.10:20001", "https://evil.example.com")
	if rec.Code != http.StatusTooManyRequests ||
		rec.Header().Get("Access-Control-Allow-Origin") != "" ||
		rec.Header().Get("Vary") != "Origin" {
		t.Fatalf("429 disallowed origin status=%d headers=%v", rec.Code, rec.Header())
	}

	// IPv4-mapped IPv6 address maps to the same bucket as IPv4.
	rec = doRPC("[::ffff:198.51.100.10]:20002", "")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("IPv4-mapped IPv6 status=%d, want 429", rec.Code)
	}

	// A different client IP is unaffected.
	rec = doRPC("198.51.100.11:30000", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("other IP status=%d, want 200", rec.Code)
	}

	// Sub-second wait rounds up to Retry-After: 1.
	now = now.Add(9*time.Second + 100*time.Millisecond)
	rec = doRPC("198.51.100.10:20003", "")
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "1" {
		t.Fatalf("at 9.1s status=%d Retry-After=%q, want 429 and 1", rec.Code, rec.Header().Get("Retry-After"))
	}

	// At 10s (one emission interval), 1 request is allowed and the next is denied.
	now = now.Add(900 * time.Millisecond)
	if rec := doRPC("198.51.100.10:20004", ""); rec.Code != http.StatusOK {
		t.Fatalf("at 10s status=%d, want 200", rec.Code)
	}
	if rec := doRPC("198.51.100.10:20005", ""); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("2nd req at 10s status=%d, want 429", rec.Code)
	}

	// After a full window of inactivity, the full burst of 3 recovers.
	now = now.Add(30 * time.Second)
	for i := range 3 {
		if rec := doRPC("198.51.100.10:20006", ""); rec.Code != http.StatusOK {
			t.Fatalf("recovered burst #%d status=%d, want 200", i+1, rec.Code)
		}
	}
	if rec := doRPC("198.51.100.10:20007", ""); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("post-recovery #4 status=%d, want 429", rec.Code)
	}

	// Backward clock jump must not lock out client for longer than Window.
	now = now.Add(-1 * time.Hour)
	rec = doRPC("198.51.100.10:20008", "")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("after clock jump back status=%d, want 429", rec.Code)
	}
	ra, err := strconv.Atoi(rec.Header().Get("Retry-After"))
	if err != nil || ra < 1 || ra > 30 {
		t.Fatalf("after clock jump back Retry-After=%q, want 1..30", rec.Header().Get("Retry-After"))
	}
}

func TestGuestCreateRateLimitIndependent(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	b, err := NewWithOptions(okAuth, Options{
		AllowedOrigins:       []string{"https://play.example.com"},
		RateLimit:            RateLimit{Limit: 5, Window: time.Minute},
		GuestCreateRateLimit: RateLimit{Limit: 2, Window: time.Minute},
		Now:                  func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	accountsMux := http.NewServeMux()
	accountsMux.HandleFunc("POST /v1/guest", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
	})
	accountsMux.HandleFunc("GET /v1/me", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	if err := b.Mount("/accounts/", accountsMux); err != nil {
		t.Fatal(err)
	}
	if err := b.RPC("play", func(context.Context, Caller, json.RawMessage) (any, error) {
		return map[string]bool{"ok": true}, nil
	}); err != nil {
		t.Fatal(err)
	}

	send := func(method, target, body, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.RemoteAddr = "203.0.113.5:5555"
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		b.ServeHTTP(rec, req)
		return rec
	}

	// First 2 guest creations succeed.
	for i := range 2 {
		if rec := send(http.MethodPost, "/accounts/v1/guest", `{}`, "https://play.example.com"); rec.Code != http.StatusCreated {
			t.Fatalf("guest #%d status=%d, want 201", i+1, rec.Code)
		}
	}

	// 3rd guest creation hits tighter GuestCreateRateLimit (429 + Retry-After: 30 + CORS).
	rec := send(http.MethodPost, "/accounts/v1/guest", `{}`, "https://play.example.com")
	if rec.Code != http.StatusTooManyRequests ||
		rec.Header().Get("Retry-After") != "30" ||
		rec.Header().Get("Access-Control-Allow-Origin") != "https://play.example.com" ||
		rec.Header().Get("Access-Control-Expose-Headers") != "Retry-After" {
		t.Fatalf("guest #3 status=%d headers=%v", rec.Code, rec.Header())
	}

	// Unclean path variants cannot bypass the guest creation rate limit.
	for _, p := range []string{"/accounts//v1/guest", "/accounts/./v1/guest", "/accounts/foo/../v1/guest", "/accounts/v1/guest/"} {
		if rec := send(http.MethodPost, p, `{}`, ""); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("path trick %q status=%d, want 429", p, rec.Code)
		}
	}

	// Normal RPCs and non-guest mounted routes are NOT starved by guest creation exhaustion.
	for i := range 3 {
		if rec := send(http.MethodPost, "/v1/rpc/play", `{}`, ""); rec.Code != http.StatusOK {
			t.Fatalf("rpc #%d after guest limit status=%d, want 200", i+1, rec.Code)
		}
	}
	for i := range 2 {
		if rec := send(http.MethodGet, "/accounts/v1/me", "", ""); rec.Code != http.StatusOK {
			t.Fatalf("me #%d status=%d, want 200", i+1, rec.Code)
		}
	}
	// 6th general request hits general RateLimit.
	if rec := send(http.MethodPost, "/v1/rpc/play", `{}`, ""); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("general #6 status=%d, want 429", rec.Code)
	}

	// Advance 30s -> 1 guest creation recovers.
	now = now.Add(30 * time.Second)
	if rec := send(http.MethodPost, "/accounts/v1/guest", `{}`, ""); rec.Code != http.StatusCreated {
		t.Fatalf("guest after 30s status=%d, want 201", rec.Code)
	}

	// Custom GuestCreatePaths overrides default matching.
	custom, err := NewWithOptions(okAuth, Options{
		GuestCreateRateLimit: RateLimit{Limit: 1, Window: time.Minute},
		GuestCreatePaths:     []string{"/auth/guests"},
		Now:                  func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = custom.Mount("/auth/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
	}))
	_ = custom.Mount("/accounts/", accountsMux)

	req1 := httptest.NewRequest(http.MethodPost, "/auth/guests", nil)
	req1.RemoteAddr = "203.0.113.8:1000"
	rec1 := httptest.NewRecorder()
	custom.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusCreated {
		t.Fatalf("custom guest #1 status=%d", rec1.Code)
	}
	req2 := httptest.NewRequest(http.MethodPost, "/auth/guests", nil)
	req2.RemoteAddr = "203.0.113.8:1001"
	rec2 := httptest.NewRecorder()
	custom.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusTooManyRequests {
		t.Fatalf("custom guest #2 status=%d, want 429", rec2.Code)
	}
	// Default /accounts/v1/guest is unlimited because GuestCreatePaths overrode it and general RateLimit is zero.
	for range 3 {
		req := httptest.NewRequest(http.MethodPost, "/accounts/v1/guest", nil)
		req.RemoteAddr = "203.0.113.8:1002"
		rec := httptest.NewRecorder()
		custom.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("unmatched guest path status=%d, want 201", rec.Code)
		}
	}
}

func TestRateLimitBoundedBucketsAndFloodResistance(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	b, err := NewWithOptions(okAuth, Options{
		RateLimit:           RateLimit{Limit: 2, Window: time.Minute},
		MaxRateLimitBuckets: 10,
		Now:                 func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = b.RPC("ok", func(context.Context, Caller, json.RawMessage) (any, error) { return true, nil })

	callFrom := func(ip string) int {
		req := httptest.NewRequest(http.MethodPost, "/v1/rpc/ok", strings.NewReader(`{}`))
		req.RemoteAddr = ip + ":1234"
		rec := httptest.NewRecorder()
		b.ServeHTTP(rec, req)
		return rec.Code
	}

	// Abuser exhausts its bucket (tat = now + 60s).
	for i := range 2 {
		if code := callFrom("198.51.100.1"); code != http.StatusOK {
			t.Fatalf("abuser initial burst #%d status=%d, want 200", i+1, code)
		}
	}
	if callFrom("198.51.100.1") != http.StatusTooManyRequests {
		t.Fatal("abuser #3 should be 429")
	}

	// Spray 100 distinct single-request IPs (each has tat = now + 30s < now + 60s).
	for i := 1; i <= 100; i++ {
		if code := callFrom(fmt.Sprintf("192.0.2.%d", i)); code != http.StatusOK {
			t.Fatalf("spray IP %d status=%d, want 200", i, code)
		}
		if got := len(b.limiter.buckets); got > 10 {
			t.Fatalf("bucket table grew to %d, exceeds cap 10", got)
		}
	}

	// Abuser's exhausted bucket survived the random-IP flood.
	if code := callFrom("198.51.100.1"); code != http.StatusTooManyRequests {
		t.Fatalf("abuser after flood status=%d, want 429", code)
	}

	// After all buckets expire, stale entries are pruned on next insertion.
	now = now.Add(2 * time.Minute)
	if code := callFrom("203.0.113.200"); code != http.StatusOK {
		t.Fatalf("post-expiry status=%d, want 200", code)
	}
	if got := len(b.limiter.buckets); got != 1 {
		t.Fatalf("buckets after expiry prune=%d, want 1", got)
	}
}

func TestClientAddrSpoofingAndTrustedProxies(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	// 1. Default (no TrustedProxies): X-Forwarded-For is ignored; spoofing cannot bypass rate limit.
	untrusted, err := NewWithOptions(okAuth, Options{
		RateLimit: RateLimit{Limit: 1, Window: time.Minute},
		Now:       func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = untrusted.RPC("ok", func(context.Context, Caller, json.RawMessage) (any, error) { return true, nil })

	for i, xff := range []string{"1.1.1.1", "2.2.2.2"} {
		req := httptest.NewRequest(http.MethodPost, "/v1/rpc/ok", strings.NewReader(`{}`))
		req.RemoteAddr = "198.51.100.50:4444"
		req.Header.Set("X-Forwarded-For", xff)
		rec := httptest.NewRecorder()
		untrusted.ServeHTTP(rec, req)
		want := http.StatusOK
		if i == 1 {
			want = http.StatusTooManyRequests
		}
		if rec.Code != want {
			t.Fatalf("default XFF spoof #%d (%s) status=%d, want %d", i+1, xff, rec.Code, want)
		}
	}

	// 2. With TrustedProxies: right-to-left parsing skips trusted proxies and ignores spoofed left entries.
	proxied, err := NewWithOptions(okAuth, Options{
		RateLimit:      RateLimit{Limit: 1, Window: time.Minute},
		TrustedProxies: []string{"127.0.0.1", "10.0.0.0/8"},
		Now:            func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = proxied.RPC("ok", func(context.Context, Caller, json.RawMessage) (any, error) { return true, nil })

	call := func(remote string, xff ...string) int {
		req := httptest.NewRequest(http.MethodPost, "/v1/rpc/ok", strings.NewReader(`{}`))
		req.RemoteAddr = remote
		for _, v := range xff {
			req.Header.Add("X-Forwarded-For", v)
		}
		rec := httptest.NewRecorder()
		proxied.ServeHTTP(rec, req)
		return rec.Code
	}

	// Direct connection from untrusted peer cannot spoof XFF.
	if call("198.51.100.50:1", "203.0.113.1") != http.StatusOK {
		t.Fatal("direct peer #1 failed")
	}
	if call("198.51.100.50:2", "203.0.113.2") != http.StatusTooManyRequests {
		t.Fatal("direct peer #2 spoofed XFF and bypassed limit")
	}

	// Trusted proxy appends real client 203.0.113.9 after attacker's spoofed left entries.
	if call("127.0.0.1:1", "1.1.1.1, 203.0.113.9") != http.StatusOK {
		t.Fatal("proxied client #1 failed")
	}
	if call("127.0.0.1:2", "9.9.9.9, 203.0.113.9") != http.StatusTooManyRequests {
		t.Fatal("proxied client #2 bypassed limit by changing spoofed left XFF")
	}

	// Multi-hop trusted proxy chain (10.0.0.2 -> 10.0.0.1 -> 203.0.113.9) maps to the same client 203.0.113.9.
	if call("10.0.0.2:80", "203.0.113.9, 10.0.0.1") != http.StatusTooManyRequests {
		t.Fatal("multi-hop chain did not resolve to 203.0.113.9")
	}

	// Multiple X-Forwarded-For header lines resolve right-to-left.
	if call("127.0.0.1:3", "203.0.113.10", "203.0.113.9") != http.StatusTooManyRequests {
		t.Fatal("multi-header XFF did not resolve rightmost untrusted IP 203.0.113.9")
	}

	// Distinct client behind the same proxy gets its own bucket.
	if call("127.0.0.1:4", "203.0.113.10") != http.StatusOK {
		t.Fatal("distinct proxied client 203.0.113.10 was blocked")
	}

	// Malformed rightmost XFF falls back safely to the proxy peer IP (127.0.0.1).
	if call("127.0.0.1:5", "203.0.113.99, garbage") != http.StatusOK {
		t.Fatal("malformed XFF #1 (peer bucket) failed")
	}
	if call("127.0.0.1:6", "203.0.113.100, garbage") != http.StatusTooManyRequests {
		t.Fatal("malformed XFF #2 did not fall back to peer IP")
	}
}

func TestRateLimitConcurrentRace(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	b, err := NewWithOptions(okAuth, Options{
		AllowedOrigins:       []string{"https://play.example.com"},
		RateLimit:            RateLimit{Limit: 10, Window: time.Minute},
		GuestCreateRateLimit: RateLimit{Limit: 4, Window: time.Minute},
		MaxRateLimitBuckets:  32,
		Now:                  func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = b.RPC("burst", func(context.Context, Caller, json.RawMessage) (any, error) {
		return map[string]bool{"ok": true}, nil
	})
	_ = b.Mount("/accounts/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
	}))

	// 50 concurrent RPC requests from one IP at a fixed clock -> exactly 10 OK and 40 TooManyRequests.
	var okCount, limitedCount atomic.Int32
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func(port int) {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodPost, "/v1/rpc/burst", strings.NewReader(`{}`))
			req.RemoteAddr = fmt.Sprintf("198.51.100.77:%d", 10000+port)
			req.Header.Set("Origin", "https://play.example.com")
			rec := httptest.NewRecorder()
			b.ServeHTTP(rec, req)
			switch rec.Code {
			case http.StatusOK:
				okCount.Add(1)
			case http.StatusTooManyRequests:
				limitedCount.Add(1)
				ra, err := strconv.Atoi(rec.Header().Get("Retry-After"))
				if err != nil || ra < 1 {
					t.Errorf("invalid Retry-After=%q", rec.Header().Get("Retry-After"))
				}
			default:
				t.Errorf("unexpected status %d", rec.Code)
			}
		}(i)
	}

	// Concurrent spray from many IPs hitting guest creation and preflights simultaneously.
	for i := range 40 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			pre := httptest.NewRequest(http.MethodOptions, "/v1/rpc/burst", nil)
			pre.RemoteAddr = fmt.Sprintf("192.0.2.%d:9000", id+1)
			pre.Header.Set("Origin", "https://play.example.com")
			pre.Header.Set("Access-Control-Request-Method", http.MethodPost)
			b.ServeHTTP(httptest.NewRecorder(), pre)

			g := httptest.NewRequest(http.MethodPost, "/accounts/v1/guest", nil)
			g.RemoteAddr = fmt.Sprintf("192.0.2.%d:9001", id+1)
			b.ServeHTTP(httptest.NewRecorder(), g)
		}(i)
	}
	wg.Wait()

	if okCount.Load() != 10 || limitedCount.Load() != 40 {
		t.Fatalf("concurrent burst: ok=%d limited=%d, want 10 and 40", okCount.Load(), limitedCount.Load())
	}
}

func assertHeapInvariants(t *testing.T, l *rateLimiter) {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.buckets) != len(l.order) {
		t.Fatalf("buckets len %d != heap len %d", len(l.buckets), len(l.order))
	}
	if len(l.buckets) > l.maxBuckets {
		t.Fatalf("buckets len %d > maxBuckets %d", len(l.buckets), l.maxBuckets)
	}
	for i, b := range l.order {
		if b.index != i {
			t.Fatalf("heap[%d].index = %d, want %d", i, b.index, i)
		}
		if l.buckets[b.key] != b {
			t.Fatalf("buckets[%q] does not point to heap[%d]", b.key, i)
		}
		if i > 0 {
			parent := (i - 1) / 2
			if b.tat.Before(l.order[parent].tat) {
				t.Fatalf("min-heap violated: heap[%d].tat=%v < heap[%d].tat=%v", i, b.tat, parent, l.order[parent].tat)
			}
		}
	}
}

func TestCORSEdgeCasesMounted429AndNonPreflightOptions(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	// 1. Uppercase and default-port origins do not match normalized allowlist entries.
	b, err := NewWithOptions(okAuth, Options{
		AllowedOrigins: []string{"https://play.example.com"},
		RateLimit:      RateLimit{Limit: 1, Window: time.Minute},
		Now:            func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = b.RPC("ping", func(context.Context, Caller, json.RawMessage) (any, error) { return "pong", nil })

	for _, origin := range []string{
		"HTTPS://play.example.com",
		"https://PLAY.EXAMPLE.COM",
		"https://play.example.com:443",
	} {
		pre := httptest.NewRequest(http.MethodOptions, "/v1/rpc/ping", nil)
		pre.Header.Set("Origin", origin)
		pre.Header.Set("Access-Control-Request-Method", http.MethodPost)
		rec := httptest.NewRecorder()
		b.ServeHTTP(rec, pre)
		if rec.Code != http.StatusForbidden || rec.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Fatalf("preflight(%q) status=%d headers=%v, want 403 without ACAO", origin, rec.Code, rec.Header())
		}
	}

	// 2. Non-preflight OPTIONS (without Access-Control-Request-Method or Origin) IS rate-limited.
	opt1 := httptest.NewRequest(http.MethodOptions, "/v1/rpc/ping", nil)
	opt1.RemoteAddr = "198.51.100.30:1001"
	opt1.Header.Set("Origin", "https://play.example.com")
	rec1 := httptest.NewRecorder()
	b.ServeHTTP(rec1, opt1)
	if rec1.Code != http.StatusMethodNotAllowed {
		t.Fatalf("non-preflight OPTIONS #1 status=%d, want 405", rec1.Code)
	}
	opt2 := httptest.NewRequest(http.MethodOptions, "/v1/rpc/ping", nil)
	opt2.RemoteAddr = "198.51.100.30:1002"
	rec2 := httptest.NewRecorder()
	b.ServeHTTP(rec2, opt2)
	if rec2.Code != http.StatusTooManyRequests {
		t.Fatalf("non-preflight OPTIONS #2 status=%d, want 429", rec2.Code)
	}

	// 3. Mounted service with its own AllowedOrigins when backend AllowedOrigins is empty vs set on 429.
	makeMounted := func(backendOrigins []string) *Backend {
		be, err := NewWithOptions(okAuth, Options{
			AllowedOrigins: backendOrigins,
			RateLimit:      RateLimit{Limit: 1, Window: time.Minute},
			Now:            func() time.Time { return now },
		})
		if err != nil {
			t.Fatal(err)
		}
		svcMux := http.NewServeMux()
		svcMux.HandleFunc("GET /v1/item", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		})
		svc := cors.Wrap(svcMux, cors.Policy{
			Origins:       []string{"https://play.example.com"},
			Methods:       []string{http.MethodGet},
			ExposeHeaders: []string{"ETag"},
		})
		if err := be.Mount("/svc/", svc); err != nil {
			t.Fatal(err)
		}
		return be
	}

	// Backend AllowedOrigins empty: 200 uses service CORS; 429 does NOT leak ACAO or duplicate Vary.
	emptyCORS := makeMounted(nil)
	req := httptest.NewRequest(http.MethodGet, "/svc/v1/item", nil)
	req.RemoteAddr = "198.51.100.40:1"
	req.Header.Set("Origin", "https://play.example.com")
	rec := httptest.NewRecorder()
	emptyCORS.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Access-Control-Allow-Origin") != "https://play.example.com" {
		t.Fatalf("empty backend CORS 200 status=%d headers=%v", rec.Code, rec.Header())
	}
	req = httptest.NewRequest(http.MethodGet, "/svc/v1/item", nil)
	req.RemoteAddr = "198.51.100.40:2"
	req.Header.Set("Origin", "https://play.example.com")
	rec = httptest.NewRecorder()
	emptyCORS.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests ||
		rec.Header().Get("Access-Control-Allow-Origin") != "" ||
		!slices.Equal(rec.Header().Values("Vary"), []string{"Origin"}) {
		t.Fatalf("empty backend CORS 429 status=%d headers=%v", rec.Code, rec.Header())
	}

	// Both backend and mounted service allow origin: 429 sets single ACAO, single Vary, Retry-After exposed;
	// disallowed origin on 429 never receives ACAO.
	bothCORS := makeMounted([]string{"https://play.example.com"})
	req = httptest.NewRequest(http.MethodGet, "/svc/v1/item", nil)
	req.RemoteAddr = "198.51.100.41:1"
	req.Header.Set("Origin", "https://play.example.com")
	bothCORS.ServeHTTP(httptest.NewRecorder(), req)

	req = httptest.NewRequest(http.MethodGet, "/svc/v1/item", nil)
	req.RemoteAddr = "198.51.100.41:2"
	req.Header.Set("Origin", "https://play.example.com")
	rec = httptest.NewRecorder()
	bothCORS.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests ||
		!slices.Equal(rec.Header().Values("Access-Control-Allow-Origin"), []string{"https://play.example.com"}) ||
		!slices.Equal(rec.Header().Values("Vary"), []string{"Origin"}) ||
		rec.Header().Get("Access-Control-Expose-Headers") != "Retry-After" {
		t.Fatalf("both CORS 429 allowed status=%d headers=%v", rec.Code, rec.Header())
	}

	req = httptest.NewRequest(http.MethodGet, "/svc/v1/item", nil)
	req.RemoteAddr = "198.51.100.41:3"
	req.Header.Set("Origin", "https://evil.example.com")
	rec = httptest.NewRecorder()
	bothCORS.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests ||
		rec.Header().Get("Access-Control-Allow-Origin") != "" ||
		!slices.Equal(rec.Header().Values("Vary"), []string{"Origin"}) {
		t.Fatalf("both CORS 429 disallowed status=%d headers=%v", rec.Code, rec.Header())
	}
}

func TestRateLimiterExtremeWindowsClockJumpsAndHeapInvariants(t *testing.T) {
	// Extreme max duration window + extreme backward/forward clock jumps (500 years).
	lim := newRateLimiter(RateLimit{Limit: 1, Window: time.Duration(math.MaxInt64)}, 8)
	t0 := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	if ok, wait := lim.allow("a", t0); !ok || wait != 0 {
		t.Fatalf("first extreme allow=(%v, %v), want (true, 0)", ok, wait)
	}
	assertHeapInvariants(t, lim)

	ok, wait := lim.allow("a", t0)
	if ok || wait != time.Duration(math.MaxInt64) {
		t.Fatalf("second extreme allow=(%v, %v), want (false, MaxInt64)", ok, wait)
	}
	wantRetry := int64(math.MaxInt64/int64(time.Second)) + 1
	if got := retryAfterSeconds(wait); got != wantRetry {
		t.Fatalf("retryAfterSeconds(MaxInt64) = %d, want %d", got, wantRetry)
	}

	// Backward jump of 500 years must still clamp tat to now + burst without overflowing Duration.
	tBack := t0.AddDate(-500, 0, 0)
	ok, wait = lim.allow("a", tBack)
	if ok || wait <= 0 {
		t.Fatalf("after 500y back jump allow=(%v, %v), want denied with positive wait", ok, wait)
	}
	if !lim.buckets["a"].tat.Equal(tBack.Add(lim.burst)) {
		t.Fatalf("tat after 500y back jump = %v, want %v", lim.buckets["a"].tat, tBack.Add(lim.burst))
	}
	assertHeapInvariants(t, lim)

	// Forward jump of 500 years resets bucket cleanly.
	tFwd := t0.AddDate(500, 0, 0)
	if ok, wait := lim.allow("a", tFwd); !ok || wait != 0 {
		t.Fatalf("after 500y forward jump allow=(%v, %v), want (true, 0)", ok, wait)
	}
	assertHeapInvariants(t, lim)

	// Verify heap invariants across mixed updates, backward clamps, and flood evictions.
	lim2 := newRateLimiter(RateLimit{Limit: 3, Window: 30 * time.Second}, 5)
	now := t0
	for i := range 3 {
		if ok, _ := lim2.allow("hot", now); !ok {
			t.Fatalf("hot #%d denied", i+1)
		}
		assertHeapInvariants(t, lim2)
	}
	for i := range 25 {
		lim2.allow(fmt.Sprintf("spray-%d", i), now)
		assertHeapInvariants(t, lim2)
	}
	if ok, _ := lim2.allow("hot", now); ok {
		t.Fatal("hot bucket was evicted by fresh spray")
	}
	now = now.Add(-10 * time.Minute)
	lim2.allow("hot", now)
	assertHeapInvariants(t, lim2)
}

func TestGuestCreateRouteMatchingEdgeCases(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	b, err := NewWithOptions(okAuth, Options{
		GuestCreateRateLimit: RateLimit{Limit: 1, Window: time.Minute},
		Now:                  func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	accountsMux := http.NewServeMux()
	accountsMux.HandleFunc("POST /v1/guest", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
	})
	_ = b.Mount("/accounts/", accountsMux)

	// Exhaust guest creation with a query string.
	req := httptest.NewRequest(http.MethodPost, "/accounts/v1/guest?source=web", nil)
	req.RemoteAddr = "198.51.100.88:1000"
	rec := httptest.NewRecorder()
	b.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("first guest with query status=%d, want 201", rec.Code)
	}

	// All unclean, root-relative, query, and percent-encoded variants hit guest limiter (429).
	for _, target := range []string{
		"//v1/guest",
		"/accounts/../v1/guest",
		"/accounts/v1/guest/",
		"/accounts/v1/guest?retry=1",
		"/accounts/v1%2fguest",
	} {
		req := httptest.NewRequest(http.MethodPost, target, nil)
		req.RemoteAddr = "198.51.100.88:1001"
		rec := httptest.NewRecorder()
		b.ServeHTTP(rec, req)
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("POST %q status=%d, want 429", target, rec.Code)
		}
	}

	// Non-POST method and different case are NOT matched as guest creation (general RateLimit is zero).
	for _, tc := range []struct {
		method, target string
		wantStatus     int
	}{
		{http.MethodGet, "/accounts/v1/guest", http.StatusMethodNotAllowed},
		{http.MethodPost, "/accounts/V1/GUEST", http.StatusNotFound},
	} {
		req := httptest.NewRequest(tc.method, tc.target, nil)
		req.RemoteAddr = "198.51.100.88:1002"
		rec := httptest.NewRecorder()
		b.ServeHTTP(rec, req)
		if rec.Code != tc.wantStatus {
			t.Fatalf("%s %s status=%d, want %d", tc.method, tc.target, rec.Code, tc.wantStatus)
		}
	}
}

func TestClientAddrIPv6ZonesMappedAndAllTrustedXFF(t *testing.T) {
	b, err := NewWithOptions(okAuth, Options{
		TrustedProxies: []string{"::ffff:10.0.0.0/104", "fe80::/10"},
	})
	if err != nil {
		t.Fatal(err)
	}

	makeReq := func(remote string, xff ...string) *http.Request {
		req := httptest.NewRequest(http.MethodPost, "/v1/rpc/ok", nil)
		req.RemoteAddr = remote
		for _, v := range xff {
			req.Header.Add("X-Forwarded-For", v)
		}
		return req
	}

	cases := []struct {
		name   string
		remote string
		xff    []string
		want   string
	}{
		{
			name:   "IPv4-mapped IPv6 trusted proxy resolves XFF",
			remote: "[::ffff:10.0.0.1]:1234",
			xff:    []string{"203.0.113.55"},
			want:   "203.0.113.55",
		},
		{
			name:   "IPv4-mapped IPv6 inside XFF is unmapped",
			remote: "10.0.0.1:1234",
			xff:    []string{"::ffff:203.0.113.55"},
			want:   "203.0.113.55",
		},
		{
			name:   "zoned link-local IPv6 peer matches TrustedProxies",
			remote: "[fe80::1%eth0]:1234",
			xff:    []string{"203.0.113.77"},
			want:   "203.0.113.77",
		},
		{
			name:   "zoned link-local IPv6 peer without XFF strips zone",
			remote: "[fe80::1%eth0]:1234",
			want:   "fe80::1",
		},
		{
			name:   "zoned IPv6 inside XFF falls back to peer",
			remote: "10.0.0.1:1234",
			xff:    []string{"fe80::2%eth0"},
			want:   "10.0.0.1",
		},
		{
			name:   "empty XFF header falls back to peer",
			remote: "10.0.0.1:1234",
			xff:    []string{""},
			want:   "10.0.0.1",
		},
		{
			name:   "comma-only XFF falls back to peer",
			remote: "10.0.0.1:1234",
			xff:    []string{" , "},
			want:   "10.0.0.1",
		},
		{
			name:   "all-trusted XFF chain returns leftmost trusted IP",
			remote: "10.0.0.2:1234",
			xff:    []string{"10.0.0.5", "10.0.0.1"},
			want:   "10.0.0.5",
		},
		{
			name:   "bare bracketed IPv6 RemoteAddr",
			remote: "[::1]",
			want:   "::1",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := b.clientAddr(makeReq(tc.remote, tc.xff...)); got != tc.want {
				t.Fatalf("clientAddr(%q, %v) = %q, want %q", tc.remote, tc.xff, got, tc.want)
			}
		})
	}
}
