package liveops_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type testAccountService struct {
	svc          *accounts.Service
	store        *accounts.MemoryStore
	server       *httptest.Server
	mu           sync.Mutex
	now          time.Time
	guestCalls   atomic.Int32
	refreshCalls atomic.Int32
	signOutCalls atomic.Int32
}

func newTestAccountService(t *testing.T, disableGuests bool) *testAccountService {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cfg := accounts.DefaultConfig("https://accounts.example.test", "my-game")
	cfg.Audiences = []string{"cloudsave", "leaderboard"}
	cfg.TokenTTL = accounts.Duration(5 * time.Minute)
	cfg.DisableGuests = disableGuests
	cfg.Password.Argon2id = accounts.Argon2Params{Time: 1, MemoryKiB: 1024, Threads: 1}

	store := accounts.NewMemoryStore()
	ts := &testAccountService{
		store: store,
		now:   time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC),
	}
	identities := map[string]accounts.IdentityVerifier{
		"apple": accounts.IdentityVerifierFunc(func(_ context.Context, cred string) (string, error) {
			if cred == "" || cred == "invalid" {
				return "", errors.New("bad apple token")
			}
			return "sub-" + cred, nil
		}),
		"steam": accounts.IdentityVerifierFunc(func(_ context.Context, cred string) (string, error) {
			if cred == "" || cred == "invalid" {
				return "", errors.New("bad steam ticket")
			}
			return "steam-" + cred, nil
		}),
		"wechat": accounts.IdentityVerifierFunc(func(_ context.Context, cred string) (string, error) {
			if cred == "" || cred == "invalid" {
				return "", errors.New("bad wechat code")
			}
			return "wx-" + cred, nil
		}),
	}
	svc, err := accounts.New(cfg, accounts.Options{
		Store:      store,
		Key:        priv,
		Identities: identities,
		Now:        ts.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	ts.svc = svc
	h := svc.Handler()
	ts.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/guest":
			ts.guestCalls.Add(1)
		case "/v1/refresh":
			ts.refreshCalls.Add(1)
		case "/v1/signout":
			ts.signOutCalls.Add(1)
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.server.Close)
	return ts
}

func (ts *testAccountService) Now() time.Time {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.now
}

func (ts *testAccountService) Advance(d time.Duration) {
	ts.mu.Lock()
	ts.now = ts.now.Add(d)
	ts.mu.Unlock()
}

func runOffEngine(t *testing.T, app *nsgotest.App, fn func() error) error {
	t.Helper()
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		err = fn()
	}()
	settleUntil(t, app, done)
	return err
}

func snapshotAppSecrets(t *testing.T, app *nsgotest.App, cx *core.Scope, keys ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	done := make(chan struct{})
	app.Post(func() {
		defer close(done)
		sec := cx.Secrets()
		for _, k := range keys {
			if v, ok, err := sec.Get(k); err == nil && ok {
				out[k] = v
			}
		}
	})
	app.Settle()
	<-done
	return out
}

func TestAccountScopeSessionRestoredAfterRestart(t *testing.T) {
	ts := newTestAccountService(t, false)
	cloudVerifier, err := authtoken.NewVerifierFor(ts.svc.KeySet(), "cloudsave")
	if err != nil {
		t.Fatal(err)
	}
	cloudVerifier.Now = ts.Now

	var acct1 *liveops.Account
	var cx1 *core.Scope
	app1 := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx1 = cx
		acct1 = liveops.NewAccountForScope(cx, liveops.AccountOptions{
			URL:       ts.server.URL,
			Audience:  "cloudsave",
			AutoGuest: true,
			Now:       ts.Now,
		})
		return core.Text{ContentFunc: func() string {
			p := acct1.CurrentProfile()
			if p.ID == "" {
				return "signed-out"
			}
			return "player:" + p.ID
		}}
	})

	// 10 concurrent first Token calls create exactly one guest account.
	const callers = 10
	tokens := make([]string, callers)
	errs := make([]error, callers)
	var wg sync.WaitGroup
	for i := range callers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			tokens[idx], errs[idx] = acct1.Token(context.Background())
		}(i)
	}
	wg.Wait()
	for i := range callers {
		if errs[i] != nil {
			t.Fatalf("caller %d error: %v", i, errs[i])
		}
		if tokens[i] != tokens[0] {
			t.Fatalf("caller %d got different token", i)
		}
	}
	if got := ts.guestCalls.Load(); got != 1 {
		t.Fatalf("guest creation calls = %d, want 1", got)
	}
	if got := ts.refreshCalls.Load(); got != 1 {
		t.Fatalf("refresh calls for cloudsave audience = %d, want 1", got)
	}
	claims1, err := cloudVerifier.Verify(tokens[0])
	if err != nil {
		t.Fatalf("verify cloudsave token: %v", err)
	}
	guestID := claims1.Subject

	// Session must live in cx.Secrets(), never in plain core.Storage.
	if keys := app1.Storage().Keys(); len(keys) != 0 {
		t.Fatalf("core.Storage has keys %v; session must stay in keychain", keys)
	}
	savedSecrets := snapshotAppSecrets(t, app1, cx1, "session")
	if savedSecrets["session"] == "" {
		t.Fatal("expected session to be saved in cx.Secrets()")
	}

	// Reactive UI updates with the signed-in account ID.
	app1.Settle()
	if texts := app1.Texts(); len(texts) == 0 || texts[0] != "player:"+guestID {
		t.Fatalf("app1 UI text = %v, want [player:%s]", texts, guestID)
	}

	// Restart into a fresh app seeded with the persisted keychain.
	var acct2 *liveops.Account
	app2 := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		acct2 = liveops.NewAccountForScope(cx, liveops.AccountOptions{
			URL:       ts.server.URL,
			Audience:  "cloudsave",
			AutoGuest: true,
			Now:       ts.Now,
		})
		return core.View{}
	}, nsgotest.Secrets(savedSecrets))

	if !acct2.SignedIn() {
		t.Fatal("restored account should report SignedIn() == true")
	}
	tok2, err := acct2.Token(context.Background())
	if err != nil {
		t.Fatalf("restored Token: %v", err)
	}
	claims2, err := cloudVerifier.Verify(tok2)
	if err != nil {
		t.Fatalf("verify restored token: %v", err)
	}
	if claims2.Subject != guestID {
		t.Fatalf("restored account ID = %q, want %q", claims2.Subject, guestID)
	}
	if got := ts.guestCalls.Load(); got != 1 {
		t.Fatalf("restart unexpectedly created another guest (calls=%d)", got)
	}
	app2.Settle()
}

func TestAccountScopeConcurrentRefreshAndExpiryMargin(t *testing.T) {
	ts := newTestAccountService(t, false)
	creds, err := ts.svc.CreateGuest(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	var acct *liveops.Account
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		acct = liveops.NewAccountForScope(cx, liveops.AccountOptions{
			URL:           ts.server.URL,
			RefreshMargin: 30 * time.Second,
			Now:           ts.Now,
		})
		return core.View{}
	}, nsgotest.Secrets(map[string]string{"session": creds.Session.Reveal()}))
	defer app.Settle()

	fetchConcurrent := func() string {
		const n = 12
		toks := make([]string, n)
		errs := make([]error, n)
		var wg sync.WaitGroup
		for i := range n {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				toks[idx], errs[idx] = acct.Token(context.Background())
			}(i)
		}
		wg.Wait()
		for i := range n {
			if errs[i] != nil {
				t.Fatalf("caller %d failed: %v", i, errs[i])
			}
			if toks[i] != toks[0] {
				t.Fatalf("caller %d received a different token", i)
			}
		}
		claims, err := ts.svc.Authenticate(toks[0])
		if err != nil {
			t.Fatalf("Authenticate: %v", err)
		}
		if claims.Subject != creds.AccountID {
			t.Fatalf("subject = %q, want %q", claims.Subject, creds.AccountID)
		}
		return toks[0]
	}

	first := fetchConcurrent()
	if got := ts.refreshCalls.Load(); got != 1 {
		t.Fatalf("initial concurrent refresh calls = %d, want 1", got)
	}

	// Still outside refresh margin: cached token is returned with zero refreshes.
	ts.Advance(4 * time.Minute)
	if again := fetchConcurrent(); again != first {
		t.Fatal("expected cached token before refresh margin")
	}
	if got := ts.refreshCalls.Load(); got != 1 {
		t.Fatalf("refresh calls before margin = %d, want 1", got)
	}

	// Cross into the 30-second refresh margin (tokenTTL is 5m, now at 4m40s): single refresh for all callers.
	ts.Advance(40 * time.Second)
	second := fetchConcurrent()
	if second == first {
		t.Fatal("expected a newly minted token inside refresh margin")
	}
	if got := ts.refreshCalls.Load(); got != 2 {
		t.Fatalf("refresh calls after margin = %d, want 2", got)
	}
}

func TestAccountScopeRevokedSessionSignsOut(t *testing.T) {
	ts := newTestAccountService(t, false)
	creds, err := ts.svc.Register(context.Background(), "ada@example.com", "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}

	var reasonsMu sync.Mutex
	var reasons []liveops.SignOutReason
	var acct *liveops.Account
	var cxRef *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cxRef = cx
		acct = liveops.NewAccountForScope(cx, liveops.AccountOptions{
			URL:       ts.server.URL,
			AutoGuest: true,
			Now:       ts.Now,
			OnSignedOut: func(r liveops.SignOutReason) {
				reasonsMu.Lock()
				reasons = append(reasons, r)
				reasonsMu.Unlock()
			},
		})
		return core.Text{ContentFunc: func() string {
			if acct.SignedIn() {
				return "signed-in"
			}
			return "signed-out"
		}}
	}, nsgotest.Secrets(map[string]string{"session": creds.Session.Reveal()}))

	if _, err := acct.Token(context.Background()); err != nil {
		t.Fatalf("initial Token: %v", err)
	}
	app.Settle()
	if texts := app.Texts(); len(texts) == 0 || texts[0] != "signed-in" {
		t.Fatalf("UI before revocation = %v, want [signed-in]", texts)
	}

	// Revoke all sessions on the server and advance past token TTL so refresh runs.
	if _, err := ts.store.DeleteSessions(context.Background(), creds.AccountID); err != nil {
		t.Fatal(err)
	}
	ts.Advance(5 * time.Minute)

	if _, err := acct.Token(context.Background()); !errors.Is(err, liveops.ErrSignedOut) {
		t.Fatalf("Token after revocation = %v, want ErrSignedOut", err)
	}
	app.Settle()

	if texts := app.Texts(); len(texts) == 0 || texts[0] != "signed-out" {
		t.Fatalf("UI after revocation = %v, want [signed-out]", texts)
	}
	if saved := snapshotAppSecrets(t, app, cxRef, "session"); len(saved) != 0 {
		t.Fatalf("keychain still holds secrets after revocation: %v", saved)
	}
	reasonsMu.Lock()
	gotReasons := append([]liveops.SignOutReason(nil), reasons...)
	reasonsMu.Unlock()
	if len(gotReasons) != 1 || gotReasons[0] != liveops.SignOutSessionRevoked {
		t.Fatalf("OnSignedOut reasons = %v, want [session_revoked]", gotReasons)
	}

	// Even with AutoGuest enabled, a revoked session stays signed out instead of silently creating a new guest.
	if _, err := acct.Token(context.Background()); !errors.Is(err, liveops.ErrSignedOut) {
		t.Fatalf("second Token after revocation = %v, want ErrSignedOut", err)
	}
	if got := ts.guestCalls.Load(); got != 0 {
		t.Fatalf("guest calls after revocation = %d, want 0", got)
	}
}

func TestAccountScopeConflictKeepAndSwitchPaths(t *testing.T) {
	ts := newTestAccountService(t, false)
	// Existing veteran account already owns apple:"tok-veteran" and steam:"ticket-veteran".
	veteran, err := ts.svc.SignInIdentity(context.Background(), "apple", "tok-veteran")
	if err != nil {
		t.Fatal(err)
	}
	if err := ts.svc.LinkEmail(context.Background(), veteran.AccountID, "veteran@example.com", "long secure password"); err != nil {
		t.Fatal(err)
	}
	if err := ts.svc.LinkIdentity(context.Background(), veteran.AccountID, "steam", "ticket-veteran"); err != nil {
		t.Fatal(err)
	}

	appleEnv := core.Environment{OS: core.OSIOS, SignInWithApple: true, Lifecycle: core.LifecycleActive}
	var acct *liveops.Account
	var cxRef *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cxRef = cx
		acct = liveops.NewAccountForScope(cx, liveops.AccountOptions{
			URL:      ts.server.URL,
			Audience: "cloudsave",
			Now:      ts.Now,
		})
		return core.Text{ContentFunc: func() string {
			p := acct.CurrentProfile()
			if p.ID == "" {
				return "none"
			}
			return fmt.Sprintf("%s:%v:%s", p.ID, p.Guest(), p.Email)
		}}
	}, nsgotest.Environment(appleEnv))

	// Start as a guest.
	if err := acct.CreateGuest(context.Background()); err != nil {
		t.Fatalf("CreateGuest: %v", err)
	}
	guestID := acct.ProfileID()
	if guestID == "" || guestID == veteran.AccountID {
		t.Fatalf("unexpected guestID %q", guestID)
	}

	// Path 1: KeepCurrent on steam conflict.
	err = acct.LinkIdentity(context.Background(), "steam", "ticket-veteran")
	var conflict *liveops.AccountConflict
	if !errors.As(err, &conflict) {
		t.Fatalf("LinkIdentity err = %v, want *AccountConflict", err)
	}
	if conflict.Provider != "steam" {
		t.Fatalf("conflict.Provider = %q, want steam", conflict.Provider)
	}
	if conflict.Current.ID != guestID || !conflict.Current.Guest() {
		t.Fatalf("conflict.Current = %+v, want guest %q", conflict.Current, guestID)
	}
	if conflict.Existing.ID != veteran.AccountID || conflict.Existing.Email != "veteran@example.com" || conflict.Existing.Guest() {
		t.Fatalf("conflict.Existing = %+v, want veteran %q", conflict.Existing, veteran.AccountID)
	}

	// Before resolution, guest session is untouched.
	if acct.ProfileID() != guestID {
		t.Fatalf("ProfileID before ResolveConflict = %q, want %q", acct.ProfileID(), guestID)
	}
	vetSessionsBeforeKeep, err := ts.store.Sessions(context.Background(), veteran.AccountID)
	if err != nil {
		t.Fatal(err)
	}

	if err := acct.ResolveConflict(context.Background(), conflict, liveops.KeepCurrent); err != nil {
		t.Fatalf("ResolveConflict(KeepCurrent): %v", err)
	}
	if err := acct.ResolveConflict(context.Background(), conflict, liveops.KeepCurrent); !errors.Is(err, liveops.ErrConflictResolved) {
		t.Fatalf("second ResolveConflict = %v, want ErrConflictResolved", err)
	}

	// Guest stays signed in and veteran's probe session was revoked.
	if acct.ProfileID() != guestID {
		t.Fatalf("ProfileID after KeepCurrent = %q, want %q", acct.ProfileID(), guestID)
	}
	vetSessionsAfterKeep, err := ts.store.Sessions(context.Background(), veteran.AccountID)
	if err != nil {
		t.Fatal(err)
	}
	if len(vetSessionsAfterKeep) != len(vetSessionsBeforeKeep)-1 {
		t.Fatalf("veteran sessions after KeepCurrent = %d, want %d (probe session revoked)", len(vetSessionsAfterKeep), len(vetSessionsBeforeKeep)-1)
	}

	// Path 2: SwitchToExisting on LinkWithApple conflict.
	app.AppleSignIn = func(nsgotest.AppleSignInRequest) (core.AppleCredential, error) {
		return core.AppleCredential{
			User:          "apple-user-veteran",
			IdentityToken: "tok-veteran",
		}, nil
	}
	err = runOffEngine(t, app, func() error {
		return acct.LinkWithApple(context.Background(), core.AppleSignInOptions{})
	})
	var appleConflict *liveops.AccountConflict
	if !errors.As(err, &appleConflict) {
		t.Fatalf("LinkWithApple err = %v, want *AccountConflict", err)
	}
	if appleConflict.Provider != "apple" || appleConflict.Current.ID != guestID || appleConflict.Existing.ID != veteran.AccountID {
		t.Fatalf("unexpected appleConflict: %+v", appleConflict)
	}

	if err := acct.ResolveConflict(context.Background(), appleConflict, liveops.SwitchToExisting); err != nil {
		t.Fatalf("ResolveConflict(SwitchToExisting): %v", err)
	}
	if acct.ProfileID() != veteran.AccountID {
		t.Fatalf("ProfileID after SwitchToExisting = %q, want %q", acct.ProfileID(), veteran.AccountID)
	}
	app.Settle()
	if texts := app.Texts(); len(texts) == 0 || texts[0] != fmt.Sprintf("%s:false:veteran@example.com", veteran.AccountID) {
		t.Fatalf("UI after SwitchToExisting = %v", texts)
	}

	// Audience-scoped token now belongs to veteran.
	cloudVerifier, err := authtoken.NewVerifierFor(ts.svc.KeySet(), "cloudsave")
	if err != nil {
		t.Fatal(err)
	}
	cloudVerifier.Now = ts.Now
	tok, err := acct.Token(context.Background())
	if err != nil {
		t.Fatalf("Token after switch: %v", err)
	}
	claims, err := cloudVerifier.Verify(tok)
	if err != nil || claims.Subject != veteran.AccountID {
		t.Fatalf("token after switch claims=%+v err=%v, want subject %q", claims, err, veteran.AccountID)
	}

	// Old guest session was revoked on the server and apple_user was saved for revocation checks.
	guestSessions, err := ts.store.Sessions(context.Background(), guestID)
	if err != nil {
		t.Fatal(err)
	}
	if len(guestSessions) != 0 {
		t.Fatalf("guest sessions after SwitchToExisting = %d, want 0", len(guestSessions))
	}
	sec := snapshotAppSecrets(t, app, cxRef, "session", "session.apple_user")
	if sec["session"] == "" || sec["session.apple_user"] != "apple-user-veteran" {
		t.Fatalf("secrets after SwitchToExisting = %v", sec)
	}
}

func TestAccountScopeAppleRevocationSignsOutOnForegroundAndStartup(t *testing.T) {
	ts := newTestAccountService(t, false)
	appleEnv := core.Environment{OS: core.OSIOS, SignInWithApple: true, Lifecycle: core.LifecycleActive}

	var reasonsMu sync.Mutex
	var reasons []liveops.SignOutReason
	var acct *liveops.Account
	var cxRef *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cxRef = cx
		acct = liveops.NewAccountForScope(cx, liveops.AccountOptions{
			URL: ts.server.URL,
			Now: ts.Now,
			OnSignedOut: func(r liveops.SignOutReason) {
				reasonsMu.Lock()
				reasons = append(reasons, r)
				reasonsMu.Unlock()
			},
		})
		return core.View{}
	}, nsgotest.Environment(appleEnv))

	app.AppleSignIn = func(nsgotest.AppleSignInRequest) (core.AppleCredential, error) {
		return core.AppleCredential{
			User:          "apple-user-42",
			IdentityToken: "tok-42",
		}, nil
	}
	app.AppleCredentialStates = map[string]core.AppleCredentialState{
		"apple-user-42": core.AppleCredentialAuthorized,
	}

	if err := runOffEngine(t, app, func() error {
		return acct.SignInWithApple(context.Background(), core.AppleSignInOptions{Email: true})
	}); err != nil {
		t.Fatalf("SignInWithApple: %v", err)
	}
	if acct.ProfileID() == "" {
		t.Fatal("expected ProfileID after SignInWithApple")
	}
	saved := snapshotAppSecrets(t, app, cxRef, "session", "session.apple_user")
	if saved["session"] == "" || saved["session.apple_user"] != "apple-user-42" {
		t.Fatalf("secrets after SignInWithApple = %v", saved)
	}

	// Simulate user revoking Sign in with Apple in iOS Settings, then returning to the app.
	app.AppleCredentialStates["apple-user-42"] = core.AppleCredentialRevoked
	app.SetEnvironment(core.Environment{OS: core.OSIOS, SignInWithApple: true, Lifecycle: core.LifecycleBackground})
	app.SetEnvironment(core.Environment{OS: core.OSIOS, SignInWithApple: true, Lifecycle: core.LifecycleActive})
	app.Settle()

	if acct.SignedIn() || acct.ProfileID() != "" {
		t.Fatalf("expected signed out after AppleCredentialRevoked; signedIn=%v id=%q", acct.SignedIn(), acct.ProfileID())
	}
	if _, err := acct.Token(context.Background()); !errors.Is(err, liveops.ErrSignedOut) {
		t.Fatalf("Token after Apple revocation = %v, want ErrSignedOut", err)
	}
	if rem := snapshotAppSecrets(t, app, cxRef, "session", "session.apple_user"); len(rem) != 0 {
		t.Fatalf("keychain still holds secrets after Apple revocation: %v", rem)
	}
	reasonsMu.Lock()
	gotReasons := append([]liveops.SignOutReason(nil), reasons...)
	reasonsMu.Unlock()
	if len(gotReasons) != 1 || gotReasons[0] != liveops.SignOutAppleRevoked {
		t.Fatalf("OnSignedOut reasons = %v, want [apple_revoked]", gotReasons)
	}

	// Cold launch with a persisted Apple session that was revoked while the app was closed also signs out immediately when checked.
	creds, err := ts.svc.SignInIdentity(context.Background(), "apple", "tok-cold")
	if err != nil {
		t.Fatal(err)
	}
	var coldReasons []liveops.SignOutReason
	var coldAcct *liveops.Account
	var coldCX *core.Scope
	app3 := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		coldCX = cx
		coldAcct = liveops.NewAccountForScope(cx, liveops.AccountOptions{
			URL: ts.server.URL,
			Now: ts.Now,
			OnSignedOut: func(r liveops.SignOutReason) {
				coldReasons = append(coldReasons, r)
			},
		})
		return core.View{}
	}, nsgotest.Environment(appleEnv), nsgotest.Secrets(map[string]string{
		"session":            creds.Session.Reveal(),
		"session.apple_user": "apple-user-cold",
	}))
	app3.AppleCredentialStates = map[string]core.AppleCredentialState{
		"apple-user-cold": core.AppleCredentialRevoked,
	}
	coldAcct.CheckAppleCredential()
	app3.Settle()
	if coldAcct.SignedIn() {
		t.Fatal("coldAcct should be signed out after CheckAppleCredential sees AppleCredentialRevoked")
	}
	if len(coldReasons) != 1 || coldReasons[0] != liveops.SignOutAppleRevoked {
		t.Fatalf("coldReasons = %v, want [apple_revoked]", coldReasons)
	}
	if rem := snapshotAppSecrets(t, app3, coldCX, "session", "session.apple_user"); len(rem) != 0 {
		t.Fatalf("coldCX keychain still has secrets: %v", rem)
	}
}

func TestAccountScopeMiniProgramSignInAndLink(t *testing.T) {
	ts := newTestAccountService(t, false)
	mpEnv := core.Environment{OS: core.OSIOS, Simulated: true, MiniProgramSignIn: true}

	var acct *liveops.Account
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		acct = liveops.NewAccountForScope(cx, liveops.AccountOptions{
			URL: ts.server.URL,
			Now: ts.Now,
		})
		return core.View{}
	}, nsgotest.Environment(mpEnv))

	// Guest upgrades to WeChat mini program identity.
	if err := acct.CreateGuest(context.Background()); err != nil {
		t.Fatalf("CreateGuest: %v", err)
	}
	guestID := acct.ProfileID()

	app.MiniProgramSignIn = func(core.MiniProgramSignInOptions) (core.MiniProgramCredential, error) {
		return core.MiniProgramCredential{Platform: core.MiniProgramWeChat, Code: "wx-code-99"}, nil
	}
	if err := runOffEngine(t, app, func() error {
		return acct.LinkMiniProgram(context.Background(), core.MiniProgramSignInOptions{})
	}); err != nil {
		t.Fatalf("LinkMiniProgram: %v", err)
	}
	prof, err := acct.Profile(context.Background())
	if err != nil {
		t.Fatalf("Profile: %v", err)
	}
	if prof.ID != guestID || prof.Guest() || len(prof.Identities) != 1 || prof.Identities[0].Provider != "wechat" {
		t.Fatalf("unexpected profile after LinkMiniProgram: %+v", prof)
	}
	app.Settle()
	if cur := acct.CurrentProfile(); cur.ID != guestID || cur.Guest() {
		t.Fatalf("CurrentProfile after LinkMiniProgram = %+v", cur)
	}

	// A second device signs in with the same WeChat identity and lands on the same account.
	var acct2 *liveops.Account
	app2 := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		acct2 = liveops.NewAccountForScope(cx, liveops.AccountOptions{
			URL: ts.server.URL,
			Now: ts.Now,
		})
		return core.View{}
	}, nsgotest.Environment(mpEnv))
	app2.MiniProgramSignIn = func(core.MiniProgramSignInOptions) (core.MiniProgramCredential, error) {
		return core.MiniProgramCredential{Platform: core.MiniProgramWeChat, Code: "wx-code-99"}, nil
	}
	if err := runOffEngine(t, app2, func() error {
		return acct2.SignInMiniProgram(context.Background(), core.MiniProgramSignInOptions{})
	}); err != nil {
		t.Fatalf("SignInMiniProgram: %v", err)
	}
	if acct2.ProfileID() != guestID {
		t.Fatalf("SignInMiniProgram account = %q, want %q", acct2.ProfileID(), guestID)
	}
	app2.Settle()
}

func TestAccountErrorMappingsAndEdgeCases(t *testing.T) {
	// Guests disabled returns accounts.ErrGuestsDisabled.
	tsDisabled := newTestAccountService(t, true)
	acctDisabled := liveops.NewAccount(liveops.AccountOptions{
		URL:       tsDisabled.server.URL,
		AutoGuest: true,
		Now:       tsDisabled.Now,
	})
	if _, err := acctDisabled.Token(context.Background()); !errors.Is(err, accounts.ErrGuestsDisabled) {
		t.Fatalf("Token with disabled guests = %v, want ErrGuestsDisabled", err)
	}
	if err := acctDisabled.SignInWithApple(context.Background(), core.AppleSignInOptions{}); !errors.Is(err, liveops.ErrNoScope) {
		t.Fatalf("SignInWithApple without scope = %v, want ErrNoScope", err)
	}
	if err := acctDisabled.SignInMiniProgram(context.Background(), core.MiniProgramSignInOptions{}); !errors.Is(err, liveops.ErrNoScope) {
		t.Fatalf("SignInMiniProgram without scope = %v, want ErrNoScope", err)
	}

	// AlreadyLinked returns accounts.ErrAlreadyLinked, not *AccountConflict.
	ts := newTestAccountService(t, false)
	acct := liveops.NewAccount(liveops.AccountOptions{
		URL: ts.server.URL,
		Now: ts.Now,
	})
	if err := acct.CreateGuest(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := acct.LinkIdentity(context.Background(), "steam", "ticket-1"); err != nil {
		t.Fatal(err)
	}
	err := acct.LinkIdentity(context.Background(), "steam", "ticket-2")
	var conflict *liveops.AccountConflict
	if errors.As(err, &conflict) {
		t.Fatalf("already_linked returned *AccountConflict %+v, want ErrAlreadyLinked", conflict)
	}
	if !errors.Is(err, accounts.ErrAlreadyLinked) {
		t.Fatalf("already_linked err = %v, want ErrAlreadyLinked", err)
	}

	// Suspended account returns *accounts.SuspendedError and keeps its session intact.
	until := ts.Now().Add(2 * time.Hour)
	if _, err := ts.svc.Suspend(context.Background(), acct.ProfileID(), until, "chargeback", "ops"); err != nil {
		t.Fatal(err)
	}
	ts.Advance(5 * time.Minute)
	_, err = acct.Token(context.Background())
	var sus *accounts.SuspendedError
	if !errors.As(err, &sus) || sus.Reason != "chargeback" {
		t.Fatalf("suspended Token err = %v, want *accounts.SuspendedError(chargeback)", err)
	}
	if !acct.SignedIn() {
		t.Fatal("suspension must keep the session instead of signing out")
	}

	// Lifting suspension lets the same session refresh again.
	if err := ts.svc.Unsuspend(context.Background(), acct.ProfileID(), "ops"); err != nil {
		t.Fatal(err)
	}
	if _, err := acct.Token(context.Background()); err != nil {
		t.Fatalf("Token after Unsuspend: %v", err)
	}
}

func TestAccountScopeCloudClientLinkEmailAndOnSignedOutStop(t *testing.T) {
	ts := newTestAccountService(t, false)
	cloudVerifier, err := authtoken.NewVerifierFor(ts.svc.KeySet(), "cloudsave")
	if err != nil {
		t.Fatal(err)
	}
	cloudVerifier.Now = ts.Now

	var acct *liveops.Account
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		acct = liveops.NewAccountForScope(cx, liveops.AccountOptions{
			URL:       ts.server.URL,
			Audience:  "cloudsave",
			AutoGuest: true,
			Now:       ts.Now,
		})
		return core.View{}
	})

	// Pass acct.Token directly to CloudClientOptions.Token.
	var sawSubject string
	saveServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		const prefix = "Bearer "
		if len(auth) <= len(prefix) || auth[:len(prefix)] != prefix {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		claims, err := cloudVerifier.Verify(auth[len(prefix):])
		if err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		sawSubject = claims.Subject
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"slots":[]}`))
	}))
	defer saveServer.Close()

	cloud, err := liveops.NewCloudClient(liveops.CloudClientOptions{
		URL:   saveServer.URL,
		Token: acct.Token,
	})
	if err != nil {
		t.Fatalf("NewCloudClient: %v", err)
	}
	if _, err := cloud.List(context.Background()); err != nil {
		t.Fatalf("cloud.List via Account.Token: %v", err)
	}
	if sawSubject == "" || sawSubject != acct.ProfileID() {
		t.Fatalf("cloudsave subject = %q, want %q", sawSubject, acct.ProfileID())
	}

	// LinkEmail updates cached profile signal so Guest() flips to false.
	if err := acct.LinkEmail(context.Background(), "grace@example.com", "correct horse battery"); err != nil {
		t.Fatalf("LinkEmail: %v", err)
	}
	app.Settle()
	if cur := acct.CurrentProfile(); cur.Email != "grace@example.com" || cur.Guest() {
		t.Fatalf("CurrentProfile after LinkEmail = %+v", cur)
	}

	// OnSignedOut registers and unregisters cleanly; SignOut emits SignOutExplicit.
	var keptReasons []liveops.SignOutReason
	var droppedReasons []liveops.SignOutReason
	stopDropped := acct.OnSignedOut(func(r liveops.SignOutReason) { droppedReasons = append(droppedReasons, r) })
	acct.OnSignedOut(func(r liveops.SignOutReason) { keptReasons = append(keptReasons, r) })
	stopDropped()

	if err := acct.SignOut(context.Background()); err != nil {
		t.Fatalf("SignOut: %v", err)
	}
	app.Settle()
	if len(droppedReasons) != 0 {
		t.Fatalf("unregistered OnSignedOut still fired: %v", droppedReasons)
	}
	if len(keptReasons) != 1 || keptReasons[0] != liveops.SignOutExplicit {
		t.Fatalf("keptReasons = %v, want [explicit]", keptReasons)
	}
}

func TestAccountSingleFlightCancellationPreservesOtherWaiter(t *testing.T) {
	for _, autoGuest := range []bool{false, true} {
		name := "refresh"
		if autoGuest {
			name = "autoguest"
		}
		t.Run(name, func(t *testing.T) {
			ts := newTestAccountService(t, false)
			var initialSession string
			if !autoGuest {
				creds, err := ts.svc.CreateGuest(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				initialSession = creds.Session.Reveal()
			}

			started := make(chan struct{})
			release := make(chan struct{})
			var startedOnce sync.Once
			var calls atomic.Int32
			targetPath := "/v1/refresh"
			if autoGuest {
				targetPath = "/v1/guest"
			}
			baseHandler := ts.svc.Handler()
			gated := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == targetPath {
					calls.Add(1)
					startedOnce.Do(func() { close(started) })
					select {
					case <-release:
					case <-r.Context().Done():
						return
					}
				}
				baseHandler.ServeHTTP(w, r)
			}))
			defer gated.Close()

			var acct *liveops.Account
			if autoGuest {
				acct = liveops.NewAccount(liveops.AccountOptions{
					URL:       gated.URL,
					AutoGuest: true,
					Now:       ts.Now,
				})
			} else {
				acct = liveops.NewAccount(liveops.AccountOptions{
					URL:        gated.URL,
					Secrets:    newTestSecretStore(map[string]string{"session": initialSession}),
					SecretsKey: "session",
					Now:        ts.Now,
				})
			}

			ctx1, cancel1 := context.WithCancel(context.Background())
			defer cancel1()
			err1Ch := make(chan error, 1)
			go func() {
				_, err := acct.Token(ctx1)
				err1Ch <- err
			}()
			<-started

			tok2Ch := make(chan string, 1)
			err2Ch := make(chan error, 1)
			go func() {
				tok, err := acct.Token(context.Background())
				if err != nil {
					err2Ch <- err
					return
				}
				tok2Ch <- tok
			}()

			// Wait until caller 2 has joined the in-flight request, then cancel caller 1.
			deadline := time.Now().Add(5 * time.Second)
			for liveops.TokenWaiters(acct) < 2 {
				if time.Now().After(deadline) {
					t.Fatalf("caller 2 never joined the in-flight request: waiters = %d", liveops.TokenWaiters(acct))
				}
				time.Sleep(time.Millisecond)
			}
			cancel1()
			if err := <-err1Ch; !errors.Is(err, context.Canceled) {
				t.Fatalf("caller 1 err = %v, want context.Canceled", err)
			}

			// Release the single server request; caller 2 must succeed without triggering a second call.
			close(release)
			select {
			case err := <-err2Ch:
				t.Fatalf("caller 2 failed: %v", err)
			case tok := <-tok2Ch:
				if tok == "" {
					t.Fatal("caller 2 got empty token")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("caller 2 timed out")
			}
			if got := calls.Load(); got != 1 {
				t.Fatalf("%s calls = %d, want 1", targetPath, got)
			}
		})
	}
}

func TestAccountConflictRedactsSecretsAndAllowsRetry(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cfg := accounts.DefaultConfig("https://accounts.example.test", "my-game")
	cfg.TokenTTL = accounts.Duration(5 * time.Minute)
	cfg.Password.Argon2id = accounts.Argon2Params{Time: 1, MemoryKiB: 1024, Threads: 1}
	store := accounts.NewMemoryStore()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	svc, err := accounts.New(cfg, accounts.Options{
		Store: store,
		Key:   priv,
		Identities: map[string]accounts.IdentityVerifier{
			"steam": accounts.IdentityVerifierFunc(func(_ context.Context, cred string) (string, error) {
				if cred != "super-secret-steam-ticket" {
					return "", errors.New("bad steam ticket")
				}
				return "steam-uid-777", nil
			}),
		},
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	var failSignIn atomic.Bool
	baseHandler := svc.Handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/signin/identity" && failSignIn.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		baseHandler.ServeHTTP(w, r)
	}))
	defer srv.Close()

	veteran, err := svc.SignInIdentity(context.Background(), "steam", "super-secret-steam-ticket")
	if err != nil {
		t.Fatal(err)
	}
	acct := liveops.NewAccount(liveops.AccountOptions{
		URL: srv.URL,
		Now: func() time.Time { return now },
	})
	if err := acct.CreateGuest(context.Background()); err != nil {
		t.Fatal(err)
	}
	err = acct.LinkIdentity(context.Background(), "steam", "super-secret-steam-ticket")
	var conflict *liveops.AccountConflict
	if !errors.As(err, &conflict) {
		t.Fatalf("LinkIdentity err = %v, want *AccountConflict", err)
	}
	for _, formatted := range []string{fmt.Sprintf("%v", conflict), fmt.Sprintf("%+v", conflict), fmt.Sprintf("%#v", conflict)} {
		if strings.Contains(formatted, "super-secret-steam-ticket") {
			t.Fatalf("formatted AccountConflict leaked provider credential: %s", formatted)
		}
		if strings.Contains(formatted, veteran.Session.Reveal()) || strings.Contains(formatted, "eyJ") {
			t.Fatalf("formatted AccountConflict leaked session or JWT token: %s", formatted)
		}
	}
	if err := acct.ResolveConflict(context.Background(), conflict, liveops.KeepCurrent); err != nil {
		t.Fatalf("ResolveConflict(KeepCurrent): %v", err)
	}

	// If probing /v1/signin/identity fails transiently during LinkIdentity, a failed SwitchToExisting can be retried once the server recovers.
	failSignIn.Store(true)
	err = acct.LinkIdentity(context.Background(), "steam", "super-secret-steam-ticket")
	var retryConflict *liveops.AccountConflict
	if !errors.As(err, &retryConflict) {
		t.Fatalf("second LinkIdentity err = %v, want *AccountConflict", err)
	}
	if err := acct.ResolveConflict(context.Background(), retryConflict, liveops.SwitchToExisting); err == nil {
		t.Fatal("expected transient error on SwitchToExisting while /v1/signin/identity fails")
	}
	failSignIn.Store(false)
	if err := acct.ResolveConflict(context.Background(), retryConflict, liveops.SwitchToExisting); err != nil {
		t.Fatalf("retry ResolveConflict(SwitchToExisting) failed: %v", err)
	}
	if acct.ProfileID() != veteran.AccountID {
		t.Fatalf("ProfileID after retry switch = %q, want %q", acct.ProfileID(), veteran.AccountID)
	}
	if cur := acct.CurrentProfile(); cur.ID != veteran.AccountID || cur.Guest() {
		t.Fatalf("CurrentProfile after fallback switch = %+v, want non-guest veteran", cur)
	}
}

func TestAccountStaleLinkWithAppleDoesNotClobberKeychainAndCanceledSheetSkipped(t *testing.T) {
	ts := newTestAccountService(t, false)
	linkStarted := make(chan struct{})
	linkRelease := make(chan struct{})
	baseHandler := ts.svc.Handler()
	gated := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/link/identity" {
			close(linkStarted)
			<-linkRelease
		}
		baseHandler.ServeHTTP(w, r)
	}))
	defer gated.Close()

	appleEnv := core.Environment{OS: core.OSIOS, SignInWithApple: true, Lifecycle: core.LifecycleActive}
	var acct *liveops.Account
	var cxRef *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cxRef = cx
		acct = liveops.NewAccountForScope(cx, liveops.AccountOptions{
			URL: gated.URL,
			Now: ts.Now,
		})
		return core.View{}
	}, nsgotest.Environment(appleEnv))

	if err := acct.CreateGuest(context.Background()); err != nil {
		t.Fatal(err)
	}

	var sheetCalls atomic.Int32
	app.AppleSignIn = func(nsgotest.AppleSignInRequest) (core.AppleCredential, error) {
		sheetCalls.Add(1)
		return core.AppleCredential{User: "apple-user-stale", IdentityToken: "tok-stale"}, nil
	}

	// Pre-canceled context must not invoke the platform sign-in sheet at all.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := acct.SignInWithApple(canceledCtx, core.AppleSignInOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("SignInWithApple(canceled) = %v, want context.Canceled", err)
	}
	app.Settle()
	if got := sheetCalls.Load(); got != 0 {
		t.Fatalf("AppleSignIn sheet calls for canceled ctx = %d, want 0", got)
	}

	// Start LinkWithApple, sign out while /v1/link/identity is in flight, then let it finish.
	linkDone := make(chan error, 1)
	go func() {
		linkDone <- acct.LinkWithApple(context.Background(), core.AppleSignInOptions{})
	}()
	settleUntil(t, app, linkStarted)

	if err := acct.SignOut(context.Background()); err != nil {
		t.Fatalf("SignOut: %v", err)
	}
	close(linkRelease)
	if err := <-linkDone; err != nil {
		t.Fatalf("LinkWithApple returned %v", err)
	}
	app.Settle()

	// Stale LinkWithApple must NOT have written session.apple_user back into the keychain after SignOut.
	if rem := snapshotAppSecrets(t, app, cxRef, "session", "session.apple_user"); len(rem) != 0 {
		t.Fatalf("keychain has stale secrets after SignOut: %v", rem)
	}
}

type testSecretStore struct {
	mu sync.Mutex
	m  map[string]string
}

func newTestSecretStore(init map[string]string) *testSecretStore {
	m := make(map[string]string, len(init))
	for k, v := range init {
		m[k] = v
	}
	return &testSecretStore{m: m}
}

func (s *testSecretStore) Get(k string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[k]
	return v, ok
}

func (s *testSecretStore) Set(k, v string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[k] = v
	return nil
}

func (s *testSecretStore) Delete(k string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, k)
	return nil
}
