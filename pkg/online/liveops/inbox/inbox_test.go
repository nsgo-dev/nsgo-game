package inbox_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
	"github.com/nsgo-dev/nsgo-game/pkg/online/audit"
	"github.com/nsgo-dev/nsgo-game/pkg/online/economy"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/inbox"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/schedule"
)

func TestCheckDigitAndCrockfordNormalization(t *testing.T) {
	codes, err := inbox.GenerateCodes(25, inbox.DefaultCodeLength, nil)
	if err != nil {
		t.Fatalf("GenerateCodes: %v", err)
	}
	if len(codes) != 25 {
		t.Fatalf("len = %d, want 25", len(codes))
	}
	alphabet := "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	for _, code := range codes {
		if !inbox.ValidateCheckDigit(code) {
			t.Fatalf("generated code %q failed ValidateCheckDigit", code)
		}
		norm := inbox.NormalizeCode(code)
		if len(norm) != inbox.DefaultCodeLength {
			t.Fatalf("normalized %q len = %d, want %d", norm, len(norm), inbox.DefaultCodeLength)
		}
		// Lookalike aliases (O->0, I/L->1) and lowercase/whitespace must validate identically.
		aliased := strings.ToLower(code)
		aliased = strings.ReplaceAll(aliased, "0", "o")
		aliased = strings.ReplaceAll(aliased, "1", "l")
		if !inbox.ValidateCheckDigit(" " + aliased + " ") {
			t.Fatalf("aliased code %q failed ValidateCheckDigit", aliased)
		}
		if got := inbox.NormalizeCode(aliased); got != norm {
			t.Fatalf("NormalizeCode(%q) = %q, want %q", aliased, got, norm)
		}
		// Every single-character substitution must be rejected.
		for pos := 0; pos < len(norm); pos++ {
			for j := 0; j < len(alphabet); j++ {
				if alphabet[j] == norm[pos] {
					continue
				}
				mut := []byte(norm)
				mut[pos] = alphabet[j]
				if inbox.ValidateCheckDigit(string(mut)) {
					t.Fatalf("single-char substitution at %d (%q -> %q) was accepted", pos, norm, string(mut))
				}
			}
		}
		// Every adjacent transposition of distinct characters must be rejected.
		for pos := 0; pos+1 < len(norm); pos++ {
			if norm[pos] == norm[pos+1] {
				continue
			}
			mut := []byte(norm)
			mut[pos], mut[pos+1] = mut[pos+1], mut[pos]
			if inbox.ValidateCheckDigit(string(mut)) {
				t.Fatalf("adjacent transposition at %d (%q -> %q) was accepted", pos, norm, string(mut))
			}
		}
	}
}

func TestNewsFilteringByPlatformVersionLocaleAndSchedule(t *testing.T) {
	sched, err := schedule.Load([]byte(`version: 1
events:
  - id: winter-2026
    start: 2026-12-20T00:00:00Z
    end: 2026-12-27T00:00:00Z
`))
	if err != nil {
		t.Fatal(err)
	}
	newsCfg, err := inbox.ParseNews([]byte(`version: 1
posts:
  - id: ios-new
    title:
      en: iOS 1.2 Update
      zh-Hans: iOS 1.2 更新
    body:
      en: Ready now.
      zh-Hans: 现已推出。
    audience:
      platforms:
        - ios
      minAppVersion: 1.2.0
      locales:
        - en
        - zh-Hans
    start: 2026-12-01T00:00:00Z
    end: 2026-12-31T00:00:00Z
  - id: winter
    titleKey: news.winter.title
    bodyKey: news.winter.body
    eventId: winter-2026
  - id: global
    title:
      en: Maintenance Notice
    body:
      en: Servers are healthy.
`))
	if err != nil {
		t.Fatal(err)
	}
	if err := newsCfg.ValidateWithSchedule(sched); err != nil {
		t.Fatalf("ValidateWithSchedule: %v", err)
	}

	// Before winter event, matching iOS 1.10.0 en-US sees ios-new and global.
	t1 := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	got := inbox.FilterNews(newsCfg, sched, inbox.NewsQuery{
		Platform:   "ios",
		AppVersion: "1.10.0",
		Locale:     "en-US",
	}, t1)
	if len(got) != 2 || got[0].ID != "ios-new" || got[1].ID != "global" {
		t.Fatalf("ios 1.10.0 en-US = %+v, want [ios-new, global]", got)
	}

	// Older app version 1.1.9 or prerelease 1.2.0-beta.1 is excluded from ios-new.
	for _, ver := range []string{"1.1.9", "1.2.0-beta.1", ""} {
		got = inbox.FilterNews(newsCfg, sched, inbox.NewsQuery{
			Platform:   "ios",
			AppVersion: ver,
			Locale:     "en",
		}, t1)
		if len(got) != 1 || got[0].ID != "global" {
			t.Fatalf("ios %q = %+v, want [global]", ver, got)
		}
	}

	// Wrong platform (android) excluded from ios-new.
	got = inbox.FilterNews(newsCfg, sched, inbox.NewsQuery{
		Platform:   "android",
		AppVersion: "2.0.0",
		Locale:     "en",
	}, t1)
	if len(got) != 1 || got[0].ID != "global" {
		t.Fatalf("android = %+v, want [global]", got)
	}

	// Wrong locale (ja-JP) excluded from ios-new; zh-Hans-CN matches zh-Hans prefix.
	got = inbox.FilterNews(newsCfg, sched, inbox.NewsQuery{
		Platform:   "ios",
		AppVersion: "1.2.0",
		Locale:     "ja-JP",
	}, t1)
	if len(got) != 1 || got[0].ID != "global" {
		t.Fatalf("ja-JP = %+v, want [global]", got)
	}
	got = inbox.FilterNews(newsCfg, sched, inbox.NewsQuery{
		Platform:   "ios",
		AppVersion: "1.2.0",
		Locale:     "zh_Hans_CN",
	}, t1)
	if len(got) != 2 || got[0].ID != "ios-new" {
		t.Fatalf("zh_Hans_CN = %+v, want [ios-new, global]", got)
	}

	// During winter-2026 schedule window, winter post appears with schedule Start/End.
	t2 := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	got = inbox.FilterNews(newsCfg, sched, inbox.NewsQuery{Platform: "web"}, t2)
	if len(got) != 2 || got[0].ID != "winter" || got[0].Start == nil || got[0].End == nil {
		t.Fatalf("during winter-2026 = %+v, want [winter, global]", got)
	}
	// At exact end instant (half-open [Start, End)), winter post is inactive.
	t3 := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	got = inbox.FilterNews(newsCfg, sched, inbox.NewsQuery{Platform: "web"}, t3)
	if len(got) != 1 || got[0].ID != "global" {
		t.Fatalf("at winter end = %+v, want [global]", got)
	}
}

func TestNewsMinAppVersionUsesSemverPrecedence(t *testing.T) {
	newsCfg, err := inbox.ParseNews([]byte(`version: 1
posts:
  - id: rc2
    titleKey: t
    bodyKey: b
    audience:
      minAppVersion: 1.0.0-rc.2
  - id: release
    titleKey: t
    bodyKey: b
    audience:
      minAppVersion: 1.2.0
  - id: partial
    titleKey: t
    bodyKey: b
    audience:
      minAppVersion: "1.2"
`))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		version string
		want    []string
	}{
		// Numeric pre-release identifiers compare numerically, so rc.10 is newer than rc.2.
		{"1.0.0-rc.10", []string{"rc2"}},
		{"1.0.0-rc.2", []string{"rc2"}},
		{"1.0.0-rc.1", nil},
		{"1.0.0-beta", nil},
		// Partial and v-prefixed client versions keep matching.
		{"1.2", []string{"rc2", "release", "partial"}},
		{"1", []string{"rc2"}},
		{"v1.2.0", []string{"rc2", "release", "partial"}},
		{"1.2.0+build.7", []string{"rc2", "release", "partial"}},
		{"1.2.0-beta.1", []string{"rc2"}},
		{"not-a-version", nil},
	}
	for _, tc := range cases {
		got := inbox.FilterNews(newsCfg, nil, inbox.NewsQuery{AppVersion: tc.version}, now)
		var ids []string
		for _, item := range got {
			ids = append(ids, item.ID)
		}
		if strings.Join(ids, ",") != strings.Join(tc.want, ",") {
			t.Errorf("AppVersion %q = %v, want %v", tc.version, ids, tc.want)
		}
	}
}

func TestHTTPNewsETagInboxCodesAndAdminCommands(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	pKey, err := authtoken.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	pSigner, err := authtoken.NewSigner(pKey, "https://accounts.example.com", "my-game", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	pSigner.Now = func() time.Time { return now }
	pVerifier, err := authtoken.NewVerifierFor(pSigner.KeySet(), economy.DefaultAudience)
	if err != nil {
		t.Fatal(err)
	}
	pVerifier.Now = func() time.Time { return now }

	sKey, err := authtoken.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	sSigner, err := authtoken.NewSigner(sKey, economy.DefaultServerIssuer, economy.DefaultServerAudience, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	sSigner.Now = func() time.Time { return now }
	sVerifier, err := authtoken.NewVerifierFor(sSigner.KeySet(), economy.DefaultServerAudience)
	if err != nil {
		t.Fatal(err)
	}
	sVerifier.Now = func() time.Time { return now }

	econCfg := economy.Config{
		Version:        economy.ConfigVersion,
		Audience:       economy.DefaultAudience,
		ServerAudience: economy.DefaultServerAudience,
		Currencies:     []economy.Currency{{ID: "coins"}, {ID: "gems"}},
		Items:          []economy.Item{{ID: "potion"}},
	}
	econ, err := economy.New(econCfg, economy.Options{
		Store:        economy.NewMemoryStore(),
		Tokens:       pVerifier,
		ServerTokens: sVerifier,
		Now:          func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}

	newsCfg, err := inbox.ParseNews([]byte(`version: 1
posts:
  - id: welcome
    title:
      en: Welcome!
    body:
      en: Enjoy the game.
`))
	if err != nil {
		t.Fatal(err)
	}
	codesCfg, err := inbox.ParseCodes([]byte(`version: 1
rateLimit:
  perAccount: 3
  perIP: 10
  window: 1m0s
campaigns:
  - id: launch
    kind: shared
    code: LAUNCH2026
    currencies:
      - id: gems
        amount: 50
    start: 2026-12-01T00:00:00Z
    end: 2026-12-31T00:00:00Z
    perAccountLimit: 1
`))
	if err != nil {
		t.Fatal(err)
	}

	svc, err := inbox.New(inbox.Options{
		Economy:      econ,
		News:         newsCfg,
		Codes:        codesCfg,
		Tokens:       pVerifier,
		ServerTokens: sVerifier,
		Now:          func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}

	h := svc.Handler()
	playerTok, _, _ := pSigner.IssueFor("acct-1", economy.DefaultAudience)
	serverTok, _, _ := sSigner.IssueFor("node-1", economy.DefaultServerAudience)

	// 1. GET /v1/news returns JSON + ETag, and If-None-Match returns 304.
	req := httptest.NewRequest(http.MethodGet, "/v1/news?platform=ios&appVersion=1.0.0&locale=en-US", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/news = %d %s", rec.Code, rec.Body.String())
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("GET /v1/news missing ETag header")
	}
	req304 := httptest.NewRequest(http.MethodGet, "/v1/news?platform=ios&appVersion=1.0.0&locale=en-US", nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	h.ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("GET /v1/news If-None-Match = %d, want 304", rec304.Code)
	}

	// 2. Player token rejected on server inbox send route; server token succeeds.
	sendBody := `{"id":"srv-1","account":"acct-1","title":"Reward","body":"Here are coins","attachment":{"currencies":[{"id":"coins","amount":75}]}}`
	reqBad := httptest.NewRequest(http.MethodPost, "/v1/server/inbox/messages", strings.NewReader(sendBody))
	reqBad.Header.Set("Authorization", "Bearer "+playerTok)
	recBad := httptest.NewRecorder()
	h.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusUnauthorized {
		t.Fatalf("player calling server inbox send = %d, want 401", recBad.Code)
	}

	reqSend := httptest.NewRequest(http.MethodPost, "/v1/server/inbox/messages", strings.NewReader(sendBody))
	reqSend.Header.Set("Authorization", "Bearer "+serverTok)
	recSend := httptest.NewRecorder()
	h.ServeHTTP(recSend, reqSend)
	if recSend.Code != http.StatusOK {
		t.Fatalf("server inbox send = %d %s", recSend.Code, recSend.Body.String())
	}

	// 3. Player lists inbox and claims message twice -> grants once.
	reqList := httptest.NewRequest(http.MethodGet, "/v1/inbox", nil)
	reqList.Header.Set("Authorization", "Bearer "+playerTok)
	recList := httptest.NewRecorder()
	h.ServeHTTP(recList, reqList)
	if recList.Code != http.StatusOK || !strings.Contains(recList.Body.String(), `"srv-1"`) {
		t.Fatalf("GET /v1/inbox = %d %s", recList.Code, recList.Body.String())
	}

	for i := range 2 {
		reqClaim := httptest.NewRequest(http.MethodPost, "/v1/inbox/srv-1/claim", nil)
		reqClaim.Header.Set("Authorization", "Bearer "+playerTok)
		recClaim := httptest.NewRecorder()
		h.ServeHTTP(recClaim, reqClaim)
		if recClaim.Code != http.StatusOK {
			t.Fatalf("claim %d = %d %s", i+1, recClaim.Code, recClaim.Body.String())
		}
	}
	if bal, _ := econ.Balance(context.Background(), "acct-1", "coins"); bal != 75 {
		t.Fatalf("coins after double HTTP claim = %d, want 75", bal)
	}

	// 4. Player redeems shared code, hits limit, then hits rate limit (429 + Retry-After).
	doRedeem := func(code string) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(map[string]string{"code": code})
		r := httptest.NewRequest(http.MethodPost, "/v1/codes/redeem", bytes.NewReader(raw))
		r.RemoteAddr = "203.0.113.42:12345"
		r.Header.Set("Authorization", "Bearer "+playerTok)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := doRedeem("LAUNCH2026"); w.Code != http.StatusOK {
		t.Fatalf("redeem 1 = %d %s", w.Code, w.Body.String())
	}
	if w := doRedeem("LAUNCH2026"); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "code_limit") {
		t.Fatalf("redeem 2 = %d %s, want 409 code_limit", w.Code, w.Body.String())
	}
	if w := doRedeem("UNKNOWN999"); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "code_unknown") {
		t.Fatalf("redeem 3 = %d %s, want 404 code_unknown", w.Code, w.Body.String())
	}
	if w := doRedeem("LAUNCH2026"); w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Fatalf("redeem 4 = %d retry=%q %s, want 429 with Retry-After", w.Code, w.Header().Get("Retry-After"), w.Body.String())
	}

	// 5. Admin server with AdminRoutes and #1328 admin commands (inbox-send, codes-disable).
	admVerifier, err := authtoken.NewVerifierFor(pSigner.KeySet(), authtoken.AdminAudience)
	if err != nil {
		t.Fatal(err)
	}
	admVerifier.Now = func() time.Time { return now }
	ops, err := admin.ParseOperators([]byte(`version: 1
operators:
  - id: view
    role: viewer
  - id: sup
    role: support
  - id: ops
    role: operator
`))
	if err != nil {
		t.Fatal(err)
	}
	al, err := audit.Open(audit.Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = al.Close() }()
	cmdReg := admin.NewRegistry()
	if err := svc.RegisterAdminCommands(cmdReg); err != nil {
		t.Fatalf("RegisterAdminCommands: %v", err)
	}
	admSrv, err := admin.New(admin.Options{
		Service:   "economy",
		Operators: ops,
		Tokens:    admVerifier,
		Audit:     al,
		Commands:  cmdReg,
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

	viewTok, _, _ := pSigner.IssueFor("op:view", authtoken.AdminAudience)
	supTok, _, _ := pSigner.IssueFor("op:sup", authtoken.AdminAudience)
	opsTok, _, _ := pSigner.IssueFor("op:ops", authtoken.AdminAudience)

	runCmd := func(tok, command string, args []string) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(map[string]any{"command": command, "args": args})
		r := httptest.NewRequest(http.MethodPost, admin.RunPath, bytes.NewReader(raw))
		r.Header.Set("Authorization", "Bearer "+tok)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		admSrv.ServeHTTP(w, r)
		return w
	}

	// Viewer cannot run inbox-send.
	if w := runCmd(viewTok, "inbox-send", []string{"acct-1", "Hi", "Body"}); w.Code != http.StatusForbidden {
		t.Fatalf("viewer inbox-send = %d, want 403", w.Code)
	}
	// Support CAN run inbox-send with attachment, CANNOT run codes-disable.
	if w := runCmd(supTok, "inbox-send", []string{"acct-1", "Sorry", "Compensation", "gems:100", "item:potion:2", "id=adm-1"}); w.Code != http.StatusOK {
		t.Fatalf("support inbox-send = %d %s", w.Code, w.Body.String())
	}
	if w := runCmd(supTok, "codes-disable", []string{"launch"}); w.Code != http.StatusForbidden {
		t.Fatalf("support codes-disable = %d, want 403", w.Code)
	}
	// Operator CAN run codes-disable.
	if w := runCmd(opsTok, "codes-disable", []string{"launch", "promo", "ended"}); w.Code != http.StatusOK {
		t.Fatalf("operator codes-disable = %d %s", w.Code, w.Body.String())
	}
	// Verify acct-1 can claim adm-1 sent by support and another player now gets ErrCodeDisabled on launch.
	claimRes, err := svc.Claim(context.Background(), "acct-1", "adm-1")
	if err != nil || claimRes.Already {
		t.Fatalf("Claim(adm-1) = %+v, %v", claimRes, err)
	}
	if bal, _ := econ.Balance(context.Background(), "acct-1", "gems"); bal != 150 { // 50 from code + 100 from inbox
		t.Fatalf("acct-1 gems = %d, want 150", bal)
	}
	if _, err := svc.Redeem(context.Background(), "acct-2", "LAUNCH2026", ""); err != inbox.ErrCodeDisabled {
		t.Fatalf("Redeem disabled campaign = %v, want ErrCodeDisabled", err)
	}
}
