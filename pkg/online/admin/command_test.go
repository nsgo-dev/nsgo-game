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
	"net/url"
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

type commandTestAudit struct {
	mu   sync.Mutex
	recs []audit.Record
}

func (a *commandTestAudit) Log(r audit.Record) {
	a.mu.Lock()
	a.recs = append(a.recs, r)
	a.mu.Unlock()
}

func (a *commandTestAudit) snapshot() []audit.Record {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.recs)
}

func TestRegistryRegisterLookupCommandsRunAndConcurrency(t *testing.T) {
	var zero admin.Registry
	if err := zero.Register("ping", "reply pong", admin.PermServerRead, func(_ context.Context, args []string) (string, error) {
		return "pong " + strings.Join(args, ","), nil
	}); err != nil {
		t.Fatalf("Register on zero Registry: %v", err)
	}
	if err := zero.Register("alpha", "alpha help", "", func(_ context.Context, _ []string) (string, error) {
		return "a", nil
	}); err != nil {
		t.Fatalf("Register with empty permission: %v", err)
	}
	// Replace existing command.
	if err := zero.Register("ping", "reply pong v2", admin.PermServerRead, func(_ context.Context, args []string) (string, error) {
		return "pong2 " + strings.Join(args, ","), nil
	}); err != nil {
		t.Fatalf("Register replace: %v", err)
	}

	cmds := zero.Commands()
	if len(cmds) != 2 || cmds[0].Name != "alpha" || cmds[1].Name != "ping" || cmds[1].Help != "reply pong v2" {
		t.Fatalf("Commands() = %+v", cmds)
	}
	if got, ok := zero.Lookup("ping"); !ok || got.Permission != admin.PermServerRead {
		t.Fatalf("Lookup(ping) = (%+v, %v)", got, ok)
	}
	if _, ok := zero.Lookup("missing"); ok {
		t.Fatal("Lookup(missing) = true, want false")
	}

	out, err := zero.Run(context.Background(), "ping", []string{"1", "2"})
	if err != nil || out != "pong2 1,2" {
		t.Fatalf("Run(ping) = (%q, %v)", out, err)
	}
	if _, err := zero.Run(context.Background(), "missing", nil); !errors.Is(err, admin.ErrUnknownCommand) {
		t.Fatalf("Run(missing) err = %v, want ErrUnknownCommand", err)
	}

	// Nil registry safety.
	var nilReg *admin.Registry
	if err := nilReg.Register("x", "", "", func(context.Context, []string) (string, error) { return "", nil }); err == nil {
		t.Fatal("nil Register succeeded")
	}
	if cmds := nilReg.Commands(); cmds != nil {
		t.Fatalf("nil Commands = %v, want nil", cmds)
	}
	if _, ok := nilReg.Lookup("x"); ok {
		t.Fatal("nil Lookup = true")
	}
	if _, err := nilReg.Run(context.Background(), "x", nil); !errors.Is(err, admin.ErrUnknownCommand) {
		t.Fatalf("nil Run err = %v, want ErrUnknownCommand", err)
	}

	// Validation errors.
	reg := admin.NewRegistry()
	noop := func(context.Context, []string) (string, error) { return "", nil }
	for name, err := range map[string]error{
		"empty name":     reg.Register("  ", "h", admin.PermServerRead, noop),
		"space in name":  reg.Register("tables reload", "h", admin.PermServerRead, noop),
		"nil fn":         reg.Register("ok", "h", admin.PermServerRead, nil),
		"bad permission": reg.Register("ok", "h", "not_a_permission", noop),
		"wildcard perm":  reg.Register("ok", "h", "server.*", noop),
		"uppercase perm": reg.Register("ok", "h", "Server.read", noop),
		"trailing dot":   reg.Register("ok", "h", "server.read.", noop),
	} {
		if err == nil {
			t.Errorf("%s: Register succeeded, want error", name)
		}
	}

	// Concurrent Register / Commands / Run under -race.
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for range 50 {
				_ = reg.Register("concurrent", "help", admin.PermServerRead, func(_ context.Context, _ []string) (string, error) {
					return "ok", nil
				})
				_ = reg.Commands()
				_, _ = reg.Run(context.Background(), "concurrent", nil)
				_ = id
			}
		}(i)
	}
	wg.Wait()
}

func newCommandTestServer(t *testing.T, reg *admin.Registry, mountViaOptions bool) (*admin.Server, *authtoken.Signer, *commandTestAudit, string) {
	t.Helper()
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{9}, ed25519.SeedSize))
	signer, err := authtoken.NewSigner(key, "https://accounts.example.com", "my-game", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := authtoken.NewVerifierFor(signer.KeySet(), authtoken.AdminAudience)
	if err != nil {
		t.Fatal(err)
	}
	passHash, err := admin.HashPassword("correct-horse-battery-staple", rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ops := &admin.Operators{
		Version: admin.OperatorsVersion,
		Operators: []admin.Operator{
			{ID: "vic", Role: admin.RoleViewer, Password: passHash},
			{ID: "mod", Role: admin.RoleModerator, Password: passHash},
			{ID: "ops", Role: admin.RoleOperator, Password: passHash},
			{ID: "ada", Role: admin.RoleOwner, Password: passHash},
		},
	}
	auditLog := &commandTestAudit{}
	opts := admin.Options{
		Service:   "server",
		Operators: ops,
		Tokens:    tokens,
		Audit:     auditLog,
	}
	if mountViaOptions {
		opts.Commands = reg
	}
	srv, err := admin.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	return srv, signer, auditLog, "correct-horse-battery-staple"
}

func bearerFor(t *testing.T, signer *authtoken.Signer, op string) string {
	t.Helper()
	tok, _, err := signer.IssueFor("op:"+op, authtoken.AdminAudience)
	if err != nil {
		t.Fatal(err)
	}
	return "Bearer " + tok
}

func TestCommandHTTPAuthPermissionsUnknownAuditAndSessionCSRF(t *testing.T) {
	reg := admin.NewRegistry()
	if err := reg.Register("rooms", "list rooms", admin.PermServerRead, func(_ context.Context, _ []string) (string, error) {
		return "room 1", nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register("kick", "kick peer", admin.PermServerKick, func(_ context.Context, args []string) (string, error) {
		if len(args) == 0 {
			return "", errors.New("usage: kick <peer>")
		}
		// Mutate args to confirm the audit record keeps the original values.
		got := slices.Clone(args)
		args[0] = "mutated"
		return "kicked " + strings.Join(got, " "), nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register("drain", "drain server", admin.PermServerDrain, func(_ context.Context, _ []string) (string, error) {
		return "draining", nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register("localonly", "no permission", "", func(_ context.Context, _ []string) (string, error) {
		return "should never run over HTTP", nil
	}); err != nil {
		t.Fatal(err)
	}

	srv, signer, auditLog, password := newCommandTestServer(t, reg, true)

	do := func(method, path, authHeader, body string, extraHeaders map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if authHeader != "" {
			r.Header.Set("Authorization", authHeader)
		}
		for k, v := range extraHeaders {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		return w
	}

	// 1. Unauthenticated GET /admin/v1/commands -> 401.
	if w := do(http.MethodGet, admin.CommandsPath, "", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous GET commands = %d, want 401", w.Code)
	}

	// 2. Unauthenticated POST /admin/v1/run -> 401 + audited anonymous denial.
	if w := do(http.MethodPost, admin.RunPath, "", `{"command":"rooms"}`, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous POST run = %d, want 401", w.Code)
	}
	recs := auditLog.snapshot()
	if len(recs) != 1 || recs[0].Actor != "anonymous" || recs[0].Action != admin.ActionDenied || recs[0].Data["reason"] != admin.DenialUnauthenticated {
		t.Fatalf("anonymous POST audit = %+v", recs)
	}

	// 3. GET /admin/v1/commands filters by role and omits empty-permission commands.
	getCommands := func(op string) []string {
		w := do(http.MethodGet, admin.CommandsPath, bearerFor(t, signer, op), "", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("%s GET commands = %d: %s", op, w.Code, w.Body.String())
		}
		var page struct {
			Commands []admin.Command `json:"commands"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		names := make([]string, len(page.Commands))
		for i, c := range page.Commands {
			names[i] = c.Name
		}
		return names
	}
	if got := getCommands("vic"); !slices.Equal(got, []string{"rooms"}) {
		t.Fatalf("viewer commands = %v, want [rooms]", got)
	}
	if got := getCommands("mod"); !slices.Equal(got, []string{"kick", "rooms"}) {
		t.Fatalf("moderator commands = %v, want [kick rooms]", got)
	}
	if got := getCommands("ops"); !slices.Equal(got, []string{"drain", "kick", "rooms"}) {
		t.Fatalf("operator commands = %v, want [drain kick rooms]", got)
	}
	if got := getCommands("ada"); !slices.Equal(got, []string{"drain", "kick", "rooms"}) {
		t.Fatalf("owner commands = %v, want [drain kick rooms] (localonly must stay hidden)", got)
	}

	// 4. Unknown command -> 404 + audited.
	if w := do(http.MethodPost, admin.RunPath, bearerFor(t, signer, "ops"), `{"command":"doesnotexist"}`, nil); w.Code != http.StatusNotFound {
		t.Fatalf("unknown command = %d: %s, want 404", w.Code, w.Body.String())
	}

	// 5. Under-permission command -> 403 forbidden with permission + audited denial.
	w := do(http.MethodPost, admin.RunPath, bearerFor(t, signer, "vic"), `{"command":"kick","args":["42"]}`, nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("viewer kick = %d: %s, want 403", w.Code, w.Body.String())
	}
	var forb map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &forb); err != nil || forb["error"] != "forbidden" || forb["permission"] != admin.PermServerKick {
		t.Fatalf("viewer kick body = %s", w.Body.String())
	}
	recs = auditLog.snapshot()
	last := recs[len(recs)-1]
	if last.Actor != "op:vic" || last.Action != admin.ActionDenied || last.Data["permission"] != admin.PermServerKick {
		t.Fatalf("viewer kick audit = %+v", last)
	}

	// Moderator can kick, but cannot drain.
	if w := do(http.MethodPost, admin.RunPath, bearerFor(t, signer, "mod"), `{"command":"drain"}`, nil); w.Code != http.StatusForbidden {
		t.Fatalf("moderator drain = %d, want 403", w.Code)
	}

	// 6. Empty-permission command is refused even for owner (fail closed).
	if w := do(http.MethodPost, admin.RunPath, bearerFor(t, signer, "ada"), `{"command":"localonly"}`, nil); w.Code != http.StatusForbidden {
		t.Fatalf("owner localonly = %d: %s, want 403", w.Code, w.Body.String())
	}

	// 7. Malformed bodies and bad X-Admin-Reason -> 400 / 413 without running command.
	for name, body := range map[string]string{
		"bad json":      `{`,
		"unknown field": `{"command":"rooms","extra":true}`,
		"empty command": `{"command":"   "}`,
		"trailing json": `{"command":"rooms"}{"command":"rooms"}`,
	} {
		if w := do(http.MethodPost, admin.RunPath, bearerFor(t, signer, "ops"), body, nil); w.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", name, w.Code)
		}
	}
	huge := `{"command":"kick","args":["` + strings.Repeat("a", 70<<10) + `"]}`
	if w := do(http.MethodPost, admin.RunPath, bearerFor(t, signer, "ops"), huge, nil); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body = %d, want 413", w.Code)
	}
	if w := do(http.MethodPost, admin.RunPath, bearerFor(t, signer, "ops"), `{"command":"rooms"}`, map[string]string{admin.ReasonHeader: "%zz"}); w.Code != http.StatusBadRequest {
		t.Fatalf("bad reason = %d, want 400", w.Code)
	}

	// 8. Successful command execution with reason header -> 200 + audited with original args and reason.
	reason := "disruptive player #42"
	w = do(http.MethodPost, admin.RunPath, bearerFor(t, signer, "mod"), `{"command":"kick","args":["42","cheating"]}`, map[string]string{
		admin.ReasonHeader: url.QueryEscape(reason),
	})
	if w.Code != http.StatusOK {
		t.Fatalf("mod kick = %d: %s, want 200", w.Code, w.Body.String())
	}
	var runResp struct {
		Command string `json:"command"`
		Output  string `json:"output"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &runResp); err != nil || runResp.Command != "kick" || runResp.Output != "kicked 42 cheating" {
		t.Fatalf("mod kick resp = %s", w.Body.String())
	}
	recs = auditLog.snapshot()
	last = recs[len(recs)-1]
	if last.Actor != "op:mod" || last.Action != admin.ActionCommandRun || last.Subject != "command:kick" ||
		last.Data["command"] != "kick" || last.Data["reason"] != reason || last.Data["status"] != http.StatusOK || last.Data["via"] != "token" {
		t.Fatalf("mod kick audit = %+v", last)
	}
	gotArgs, _ := last.Data["args"].([]string)
	if !slices.Equal(gotArgs, []string{"42", "cheating"}) {
		t.Fatalf("audit args = %#v, want [42 cheating]", last.Data["args"])
	}

	// 9. Command returning error -> 400 command_failed + audited error.
	w = do(http.MethodPost, admin.RunPath, bearerFor(t, signer, "mod"), `{"command":"kick"}`, nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("mod kick missing arg = %d: %s, want 400", w.Code, w.Body.String())
	}
	var errResp map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &errResp); err != nil || errResp["error"] != "command_failed" || errResp["command"] != "kick" || !strings.Contains(errResp["message"], "usage:") {
		t.Fatalf("mod kick err body = %s", w.Body.String())
	}
	recs = auditLog.snapshot()
	last = recs[len(recs)-1]
	if last.Action != admin.ActionCommandRun || last.Data["status"] != http.StatusBadRequest || !strings.Contains(last.Data["error"].(string), "usage:") {
		t.Fatalf("mod kick err audit = %+v", last)
	}

	// 10. Session authentication enforces CSRF on POST /admin/v1/run.
	signInReq := httptest.NewRequest(http.MethodPost, admin.SessionPath, strings.NewReader(`{"operator":"ops","password":"`+password+`"}`))
	signInW := httptest.NewRecorder()
	srv.ServeHTTP(signInW, signInReq)
	if signInW.Code != http.StatusOK {
		t.Fatalf("sign-in = %d: %s", signInW.Code, signInW.Body.String())
	}
	var id struct {
		CSRF string `json:"csrf"`
	}
	if err := json.Unmarshal(signInW.Body.Bytes(), &id); err != nil {
		t.Fatal(err)
	}
	cookie := signInW.Result().Cookies()[0]

	noCSRF := httptest.NewRequest(http.MethodPost, admin.RunPath, strings.NewReader(`{"command":"rooms"}`))
	noCSRF.AddCookie(cookie)
	noCSRFW := httptest.NewRecorder()
	srv.ServeHTTP(noCSRFW, noCSRF)
	if noCSRFW.Code != http.StatusForbidden {
		t.Fatalf("session run without CSRF = %d: %s, want 403", noCSRFW.Code, noCSRFW.Body.String())
	}

	withCSRF := httptest.NewRequest(http.MethodPost, admin.RunPath, strings.NewReader(`{"command":"rooms"}`))
	withCSRF.Host = "127.0.0.1:9090"
	withCSRF.Header.Set("Origin", "http://127.0.0.1:9090")
	withCSRF.Header.Set(admin.CSRFHeader, id.CSRF)
	withCSRF.AddCookie(cookie)
	withCSRFW := httptest.NewRecorder()
	srv.ServeHTTP(withCSRFW, withCSRF)
	if withCSRFW.Code != http.StatusOK {
		t.Fatalf("session run with CSRF = %d: %s, want 200", withCSRFW.Code, withCSRFW.Body.String())
	}
}

func TestCommandHandlerStandaloneAndMount(t *testing.T) {
	reg := admin.NewRegistry()
	if err := reg.Register("version", "show version", admin.PermServerRead, func(_ context.Context, _ []string) (string, error) {
		return "v1.2.3", nil
	}); err != nil {
		t.Fatal(err)
	}

	// Server without Options.Commands answers 404 until mounted.
	srv, signer, auditLog, _ := newCommandTestServer(t, reg, false)
	req := httptest.NewRequest(http.MethodGet, admin.CommandsPath, nil)
	req.Header.Set("Authorization", bearerFor(t, signer, "vic"))
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("unmounted GET commands = %d, want 404", w.Code)
	}

	// Standalone CommandHandler with nil log falls back to *Server's audit log.
	h := admin.CommandHandler(reg, srv, nil)
	if err := srv.Mount(admin.CommandsPath, h); err != nil {
		t.Fatal(err)
	}
	if err := srv.Mount(admin.RunPath, h); err != nil {
		t.Fatal(err)
	}

	// Wrong methods answer 405 with Allow.
	badMethod := httptest.NewRequest(http.MethodDelete, admin.RunPath, nil)
	badMethodW := httptest.NewRecorder()
	h.ServeHTTP(badMethodW, badMethod)
	if badMethodW.Code != http.StatusMethodNotAllowed || badMethodW.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("DELETE /run = %d Allow=%q, want 405 POST", badMethodW.Code, badMethodW.Header().Get("Allow"))
	}

	// Mounted POST /admin/v1/run succeeds and writes to srv's audit log.
	runReq := httptest.NewRequest(http.MethodPost, admin.RunPath, strings.NewReader(`{"command":"version"}`))
	runReq.Header.Set("Authorization", bearerFor(t, signer, "vic"))
	runW := httptest.NewRecorder()
	srv.ServeHTTP(runW, runReq)
	if runW.Code != http.StatusOK || !strings.Contains(runW.Body.String(), "v1.2.3") {
		t.Fatalf("mounted run = %d: %s", runW.Code, runW.Body.String())
	}
	recs := auditLog.snapshot()
	if len(recs) != 1 || recs[0].Action != admin.ActionCommandRun || recs[0].Subject != "command:version" {
		t.Fatalf("mounted audit = %+v", recs)
	}

	// Nil authorizer refuses everything with 401.
	noAuth := admin.CommandHandler(reg, nil, auditLog)
	naW := httptest.NewRecorder()
	noAuth.ServeHTTP(naW, httptest.NewRequest(http.MethodPost, admin.RunPath, strings.NewReader(`{"command":"version"}`)))
	if naW.Code != http.StatusUnauthorized {
		t.Fatalf("nil auth = %d, want 401", naW.Code)
	}
}

func TestListenWithCommandsWritesAuditLogReadableOverHTTP(t *testing.T) {
	dir := t.TempDir()
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{5}, ed25519.SeedSize))
	signer, err := authtoken.NewSigner(key, "https://accounts.example.com", "my-game", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := authtoken.NewVerifierFor(signer.KeySet(), authtoken.AdminAudience)
	if err != nil {
		t.Fatal(err)
	}
	opsYAML := "version: 1\noperators:\n  - id: ops\n    role: operator\n"
	if err := os.WriteFile(filepath.Join(dir, "operators.yaml"), []byte(opsYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	reg := admin.NewRegistry()
	if err := reg.Register("echo", "echo args", admin.PermServerRead, func(_ context.Context, args []string) (string, error) {
		return strings.Join(args, " "), nil
	}); err != nil {
		t.Fatal(err)
	}

	ln, err := admin.Listen(context.Background(), admin.Config{
		Addr:      "127.0.0.1:0",
		Operators: "operators.yaml",
		Audit:     "audit",
	}, dir, admin.ListenOptions{
		Service:  "server",
		Tokens:   tokens,
		Commands: reg,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = ln.Shutdown(ctx)
	}()

	tok := bearerFor(t, signer, "ops")
	req, err := http.NewRequest(http.MethodPost, "http://"+ln.Addr()+admin.RunPath, strings.NewReader(`{"command":"echo","args":["hello","world"]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /run = %d, want 200", resp.StatusCode)
	}

	// Wait briefly for the audit writer goroutine to flush to disk and query GET /admin/v1/audit.
	deadline := time.Now().Add(3 * time.Second)
	for {
		aReq, _ := http.NewRequest(http.MethodGet, "http://"+ln.Addr()+admin.AuditPath+"?action=admin.run", nil)
		aReq.Header.Set("Authorization", tok)
		aResp, err := http.DefaultClient.Do(aReq)
		if err != nil {
			t.Fatal(err)
		}
		var page struct {
			Records []struct {
				Actor   string         `json:"actor"`
				Action  string         `json:"action"`
				Subject string         `json:"subject"`
				Data    map[string]any `json:"data"`
			} `json:"records"`
		}
		err = json.NewDecoder(aResp.Body).Decode(&page)
		_ = aResp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Records) == 1 && page.Records[0].Actor == "op:ops" && page.Records[0].Subject == "command:echo" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("audit record never appeared in GET /admin/v1/audit: %+v", page)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
