package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin/console"
	"github.com/nsgo-dev/nsgo-game/pkg/online/audit"
	"github.com/nsgo-dev/nsgo-game/pkg/online/cloudsave"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

// The origins of the admin listeners the smoke test runs: the account service's, which serves the console, and the cloud save and leaderboard services', which the console calls across origins.
const (
	accountsOrigin    = "http://accounts.admin.test"
	cloudsaveOrigin   = "http://cloudsave.admin.test"
	leaderboardOrigin = "http://leaderboard.admin.test"
)

const (
	operatorPassword = "operator password 1"
	playerEmail      = "player@example.com"
)

// listeners routes the console's requests to in-process admin servers by host, as a browser on accountsOrigin sends them: with that Origin, so the servers' CSRF and CORS checks run as they do for the page.
type listeners map[string]http.Handler

func (l listeners) RoundTrip(req *http.Request) (*http.Response, error) {
	h, ok := l[req.URL.Host]
	if !ok {
		return nil, &apiError{Status: http.StatusBadGateway, Code: "no listener for " + req.URL.Host}
	}
	in := req.Clone(req.Context())
	in.Host = req.URL.Host
	in.RequestURI = req.URL.RequestURI()
	in.RemoteAddr = "192.0.2.10:40000"
	in.Header.Set("Origin", accountsOrigin)
	if in.Body == nil {
		in.Body = http.NoBody
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, in)
	resp := rec.Result()
	resp.Request = req
	return resp, nil
}

// smokeBackend is the account, cloud save and leaderboard services with their admin servers, two operators (ada, an owner, and vic, a viewer), a player with an account, two versions of a save and a score, and the audit directories.
type smokeBackend struct {
	accounts     *accounts.MemoryStore
	saves        *cloudsave.Service
	accountAudit string
	saveAudit    string
	player       string
}

func newSmokeBackend(t *testing.T) (*smokeBackend, listeners) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	hash, err := admin.HashPassword(operatorPassword, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ops, err := admin.ParseOperators([]byte("version: 1\noperators:\n  - id: ada\n    role: owner\n    password: " + hash + "\n  - id: vic\n    role: viewer\n    password: " + hash + "\n"))
	if err != nil {
		t.Fatal(err)
	}

	cfg, err := accounts.ParseConfig([]byte("version: 1\nissuer: https://accounts.example.com\naudience: my-game\ntokenTTL: 15m\npassword:\n  minLength: 10\n  argon2id:\n    time: 1\n    memoryKiB: 64\n    threads: 1\n"))
	if err != nil {
		t.Fatal(err)
	}
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, ed25519.SeedSize))
	accountStore := accounts.NewMemoryStore()
	acc, err := accounts.New(cfg, accounts.Options{Store: accountStore, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	creds, err := acc.Register(ctx, playerEmail, "player password 1")
	if err != nil {
		t.Fatal(err)
	}

	verifier, err := authtoken.NewVerifierFor(acc.KeySet(), cloudsave.DefaultConfig().TokenAudience())
	if err != nil {
		t.Fatal(err)
	}
	store := cloudsave.NewMemoryStore()
	saves, err := cloudsave.New(cloudsave.DefaultConfig(), cloudsave.Options{Store: store, Tokens: verifier, Stats: func(context.Context) (cloudsave.Stats, error) {
		return cloudsave.Stats{Accounts: 1, Slots: 1, Bytes: 9}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{"level one", "level two"} {
		if _, err := saves.Save(ctx, creds.AccountID, "main", []byte(data), cloudsave.MatchAny); err != nil {
			t.Fatal(err)
		}
	}

	boardCfg, err := selfhost.ParseConfig([]byte("version: 1\nboards:\n  - name: high-score\n    order: descending\n    reset: allTime\n"))
	if err != nil {
		t.Fatal(err)
	}
	boards, err := selfhost.New(ctx, boardCfg, selfhost.Options{Store: selfhost.NewMemoryStore()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := boards.Submit(ctx, selfhost.Submission{Board: "high-score", Account: creds.AccountID, Score: 4200}); err != nil {
		t.Fatal(err)
	}

	b := &smokeBackend{accounts: accountStore, saves: saves, accountAudit: filepath.Join(dir, "audit-accounts"), saveAudit: filepath.Join(dir, "audit-cloudsave"), player: creds.AccountID}
	consoleHandler, err := console.Handler(console.Options{Service: console.ServiceAccounts, Config: &console.Config{Version: console.Version, Title: "Smoke Test", Services: console.Services{Cloudsave: cloudsaveOrigin, Leaderboard: leaderboardOrigin}}})
	if err != nil {
		t.Fatal(err)
	}
	newServer := func(service, auditDir string, routes []admin.Route, origins []string, consoleHandler http.Handler) http.Handler {
		w, err := audit.Open(audit.Options{Dir: auditDir})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = w.Close() })
		srv, err := admin.New(admin.Options{Service: service, Operators: ops, Audit: w, AuditDir: auditDir, AllowedOrigins: origins, Console: consoleHandler})
		if err != nil {
			t.Fatal(err)
		}
		for _, rt := range routes {
			if err := srv.Handle(rt); err != nil {
				t.Fatal(err)
			}
		}
		return srv
	}
	return b, listeners{
		"accounts.admin.test":    newServer("accounts", b.accountAudit, acc.AdminRoutes(), nil, consoleHandler),
		"cloudsave.admin.test":   newServer("cloudsave", b.saveAudit, saves.AdminRoutes(), []string{accountsOrigin}, nil),
		"leaderboard.admin.test": newServer("leaderboard", filepath.Join(dir, "audit-leaderboard"), boards.AdminRoutes(), []string{accountsOrigin}, nil),
	}
}

// auditHolds reports whether the audit log in dir has a line holding every one of parts.
func auditHolds(dir string, parts ...string) bool {
	files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for line := range strings.SplitSeq(string(data), "\n") {
			all := line != ""
			for _, p := range parts {
				all = all && strings.Contains(line, p)
			}
			if all {
				return true
			}
		}
	}
	return false
}

const wait = 20 * time.Second

// signIn starts the console against routes and signs in as operator, waiting until the pages of the cloud save and leaderboard services show, which happens once their sessions are open too.
func signIn(t *testing.T, routes http.RoundTripper, operator string) *nsgotest.App {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	httpClient = &http.Client{Transport: routes, Jar: jar, Timeout: requestTimeout}
	pageOrigin = accountsOrigin
	t.Cleanup(func() {
		httpClient = &http.Client{Timeout: requestTimeout}
		pageOrigin = ""
	})
	app := nsgotest.Start(t, Root, nsgotest.Size(1280, 900))
	app.WaitFor("id:operator", wait)
	app.Type("id:operator", operator)
	app.Type("id:password", operatorPassword)
	app.Press("id:signin")
	app.WaitFor("id:nav-saves", wait)
	app.WaitFor("id:nav-boards", wait)
	return app
}

// TestSmokeSignInSuspendAuditRestore drives the console as an operator does against the real admin servers of the account, cloud save and leaderboard services: it signs in to all three, finds the seeded player, revokes its sessions and suspends it with a reason, sees the suspension's audit record, and restores an earlier version of the player's save.
func TestSmokeSignInSuspendAuditRestore(t *testing.T) {
	b, routes := newSmokeBackend(t)
	app := signIn(t, routes, "ada")

	// Search for the seeded player.
	app.Press("id:nav-players")
	app.Type("id:search", "player@")
	app.Press("id:search-button")
	app.WaitFor("id:open-"+b.player, wait)
	app.Press("id:open-" + b.player)

	// Revoke its sessions. The revoke route takes no reason of its own, so the one in the audit record came in the reason header.
	app.WaitFor("id:revoke", wait)
	app.Press("id:revoke")
	app.WaitFor("id:confirm-reason", wait)
	app.Type("id:confirm-reason", "lost device, ticket 9")
	app.Press("id:confirm")
	app.WaitUntil(wait, func() bool {
		return auditHolds(b.accountAudit, `"accounts.revoke"`, `"reason":"lost device, ticket 9"`)
	})
	app.WaitForGone("id:confirm-reason", wait)
	// The audit record lands before the console hears the response; the page then reloads the account and rebuilds its buttons, which drops a press on the suspend button rendered before the reload. The revoke button goes once the reloaded account shows no sessions.
	app.WaitForGone("id:revoke", wait)

	// Suspend it. A reason longer than the listeners accept is refused in the dialog rather than sent.
	app.WaitFor("id:suspend", wait)
	app.Press("id:suspend")
	app.WaitFor("id:confirm-reason", wait)
	app.Type("id:confirm-reason", strings.Repeat("語", maxReasonBytes/3+1))
	app.WaitFor("id:confirm-reason-too-long", wait)
	if app.Enabled("id:confirm") {
		t.Fatal("the confirmation takes a reason longer than the listeners accept")
	}
	app.Clear("id:confirm-reason")
	app.WaitForGone("id:confirm-reason-too-long", wait)
	app.Type("id:confirm-reason", "chargeback fraud report 42")
	app.Press("id:confirm")
	app.WaitFor("id:unsuspend", wait)
	if got := app.Find("id:suspension").Text; got != "Suspended" {
		t.Fatalf("suspension = %q, want Suspended", got)
	}
	if acct, err := b.accounts.Account(context.Background(), b.player); err != nil || acct.Suspension == nil {
		t.Fatalf("the account service holds no suspension for %s: %+v, %v", b.player, acct, err)
	}

	// The audit log page shows the suspension with its reason.
	app.WaitUntil(wait, func() bool { return auditHolds(b.accountAudit, `"accounts.suspend"`, "chargeback fraud report 42") })
	app.Press("id:nav-audit")
	app.WaitFor("text:/suspend reason=chargeback fraud report 42 /", wait)

	// Restore the first version of the player's save; the slot's newest version holds its bytes again.
	app.Press("id:nav-saves")
	app.Type("id:save-account", b.player)
	app.Press("id:save-open")
	app.WaitFor("id:slot-main", wait)
	app.Press("id:slot-main")
	app.WaitFor("id:restore-1", wait)
	app.Press("id:restore-1")
	app.Type("id:confirm-reason", "player lost progress, ticket 7")
	app.Press("id:confirm")
	app.WaitFor("text:Restored version 1 of main as version 3.", wait)
	v, err := b.saves.Load(context.Background(), b.player, "main")
	if err != nil || string(v.Data) != "level one" || v.Number != 3 {
		t.Fatalf("slot main after the restore = %q version %d, %v; want level one as version 3", v.Data, v.Number, err)
	}
	app.WaitUntil(wait, func() bool {
		return auditHolds(b.saveAudit, `"cloudsave.restore"`, "player lost progress, ticket 7")
	})
}

// TestSmokeViewerSeesNoActions signs in as a viewer, whose role grants only "*.read", and checks that every page still shows what it reads but leaves out the actions the role lacks: suspend, revoke, export and delete on a player, restore and download on a save, delete, hide and reset on a board, and how the operators sign in.
func TestSmokeViewerSeesNoActions(t *testing.T) {
	b, routes := newSmokeBackend(t)
	app := signIn(t, routes, "vic")
	absent := func(where string, ids ...string) {
		t.Helper()
		for _, id := range ids {
			if app.Exists("id:" + id) {
				t.Errorf("%s shows %s to a viewer", where, id)
			}
		}
	}

	app.Press("id:nav-players")
	app.Type("id:search", "player@")
	app.Press("id:search-button")
	app.WaitFor("id:open-"+b.player, wait)
	app.Press("id:open-" + b.player)
	app.WaitFor("id:suspension", wait)
	app.WaitFor("id:open-saves", wait)
	absent("the player page", "suspend", "unsuspend", "revoke", "export", "delete-account")

	app.Press("id:nav-saves")
	app.Type("id:save-account", b.player)
	app.Press("id:save-open")
	app.WaitFor("id:slot-main", wait)
	app.Press("id:slot-main")
	app.WaitFor("text:Hash", wait)
	absent("the save page", "restore-1", "restore-2", "download-1", "download-2")

	app.Press("id:nav-boards")
	app.WaitFor("id:board-high-score", wait)
	app.Press("id:board-high-score")
	app.WaitFor("text:4200", wait)
	absent("the boards page", "reset-high-score", "delete-entry-"+b.player, "hide-"+b.player, "unhide-"+b.player)

	app.Press("id:nav-operators")
	app.WaitFor("text:Permissions", wait)
	if app.Exists("text:Password") {
		t.Error("the operators page tells a viewer which operators sign in with a password")
	}
}

// staleWhoami answers the console's first whoami call to the leaderboard service only after the console has signed in to that service, as a slow network delivers the answer to the call the console makes when it loads, made before the operator signed in.
type staleWhoami struct {
	listeners
	once     sync.Once
	release  chan struct{}
	answered chan struct{}
}

func (s *staleWhoami) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := s.listeners.RoundTrip(req)
	if err != nil || req.URL.Host != "leaderboard.admin.test" {
		return resp, err
	}
	if req.Method == http.MethodGet && req.URL.Path == whoamiPath {
		held := false
		s.once.Do(func() { held = true })
		if held {
			select {
			case <-s.release:
			case <-req.Context().Done():
				return nil, req.Context().Err()
			}
			resp.Body = &closeSignal{ReadCloser: resp.Body, closed: s.answered}
		}
	}
	return resp, nil
}

// closeSignal closes closed when the body is closed, which the console does once it has read the answer.
type closeSignal struct {
	io.ReadCloser
	closed chan struct{}
}

func (c *closeSignal) Close() error {
	err := c.ReadCloser.Close()
	close(c.closed)
	return err
}

// TestStaleUnauthorizedKeepsNewerSession checks that the 401 the leaderboard service gave the whoami call the console makes when it loads, delivered only after the operator signed in to that service, leaves the console signed in to it: the 401 answers the call made without a session, not the session the console holds now.
func TestStaleUnauthorizedKeepsNewerSession(t *testing.T) {
	_, routes := newSmokeBackend(t)
	stale := &staleWhoami{listeners: routes, release: make(chan struct{}), answered: make(chan struct{})}
	// signIn returns once the console shows the leaderboard page's entry, which it does once it holds a session on that service.
	app := signIn(t, stale, "vic")
	close(stale.release)
	<-stale.answered

	app.Press("id:nav-boards")
	app.WaitUntil(wait, func() bool { return app.Exists("id:board-high-score") || !app.Exists("id:nav-boards") })
	if !app.Exists("id:nav-boards") {
		t.Fatal("the late 401 of the whoami call made before signing in signed the console out of the leaderboard service")
	}
}
