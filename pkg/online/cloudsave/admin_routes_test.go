package cloudsave

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
	"github.com/nsgo-dev/nsgo-game/pkg/online/audit"
)

// memAudit keeps the records an admin server logs.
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

// last returns the newest record, failing when there is none.
func (m *memAudit) last(t *testing.T) audit.Record {
	t.Helper()
	recs := m.records()
	if len(recs) == 0 {
		t.Fatal("no audit record")
	}
	return recs[len(recs)-1]
}

// adminFixture is a service with its operator routes on an admin server, the operators vic (viewer), sue (support) and olga (operator), and the player p1.
type adminFixture struct {
	svc    *Service
	srv    *admin.Server
	signer *authtoken.Signer
	audit  *memAudit
}

func newAdminFixture(t *testing.T, store Store) *adminFixture {
	t.Helper()
	svc, signer := newContractService(t, store, nil)
	ops, err := admin.ParseOperators([]byte("version: 1\noperators:\n  - id: vic\n    role: viewer\n  - id: sue\n    role: support\n  - id: olga\n    role: operator\n"))
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := authtoken.NewVerifierFor(signer.KeySet(), authtoken.AdminAudience)
	if err != nil {
		t.Fatal(err)
	}
	rec := new(memAudit)
	srv, err := admin.New(admin.Options{Service: "cloudsave", Operators: ops, Tokens: tokens, Audit: rec})
	if err != nil {
		t.Fatal(err)
	}
	for _, rt := range svc.AdminRoutes() {
		if err := srv.Handle(rt); err != nil {
			t.Fatal(err)
		}
	}
	return &adminFixture{svc: svc, srv: srv, signer: signer, audit: rec}
}

// request builds a request of operator (none when empty) with a JSON body when body is not empty.
func (f *adminFixture) request(t *testing.T, operator, method, target, body string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if operator != "" {
		tok, _, err := f.signer.IssueFor("op:"+operator, authtoken.AdminAudience)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	return req
}

// do serves a request of operator on the admin server.
func (f *adminFixture) do(t *testing.T, operator, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	f.srv.ServeHTTP(w, f.request(t, operator, method, target, body))
	return w
}

// player serves a request of the player p1 on the player handler.
func (f *adminFixture) player(t *testing.T, method, target string, body string, header map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+issueToken(t, f.signer, "p1"))
	for k, v := range header {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	f.svc.Handler().ServeHTTP(w, req)
	return w
}

func (f *adminFixture) save(t *testing.T, account, slot, data string) Version {
	t.Helper()
	v, err := f.svc.Save(context.Background(), account, slot, []byte(data), MatchAny)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

const p1Main = "/admin/v1/cloudsave/accounts/p1/slots/main"

// TestAdminRestoreIsWhatThePlayerSyncsNext checks that an operator restore writes the old bytes as the slot's next version, which the player's next load receives, that the player's write based on the replaced copy is refused as a conflict, and that the audit record carries the hashes before and after.
func TestAdminRestoreIsWhatThePlayerSyncsNext(t *testing.T) {
	f := newAdminFixture(t, nil)
	v1 := f.save(t, "p1", "main", "good")
	v2 := f.save(t, "p1", "main", "broken")

	w := f.do(t, "sue", http.MethodPost, p1Main+"/restore", `{"version":1}`)
	if w.Code != http.StatusOK {
		t.Fatalf("restore = %d %s", w.Code, w.Body)
	}
	var got versionResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Version != 3 || got.Hash != v1.Hash {
		t.Fatalf("restored version = %+v, want version 3 with %s", got, v1.Hash)
	}
	rec := f.audit.last(t)
	if rec.Actor != "op:sue" || rec.Action != PermRestore || rec.Subject != "account:p1" {
		t.Fatalf("audit record = %+v", rec)
	}
	for k, want := range map[string]any{"slot": "main", "version": int64(1), "before": v2.Hash, "after": v1.Hash, "written": int64(3), "status": http.StatusOK} {
		if rec.Data[k] != want {
			t.Errorf("audit %s = %#v, want %#v", k, rec.Data[k], want)
		}
	}

	// The player's next sync downloads the restored copy.
	load := f.player(t, http.MethodGet, "/v1/saves/main", "", nil)
	if load.Code != http.StatusOK || load.Body.String() != "good" || load.Header().Get(HeaderVersion) != "3" {
		t.Fatalf("player load = %d %q version %s", load.Code, load.Body, load.Header().Get(HeaderVersion))
	}
	// A device that still holds the broken copy and writes on top of it gets the usual conflict.
	put := f.player(t, http.MethodPut, "/v1/saves/main", "device edit", map[string]string{"If-Match": strconv.Quote(v2.Hash)})
	if put.Code != http.StatusPreconditionFailed {
		t.Fatalf("stale device write = %d %s", put.Code, put.Body)
	}
}

func TestAdminRestoreConflicts(t *testing.T) {
	f := newAdminFixture(t, nil)
	v1 := f.save(t, "p1", "main", "one")
	f.save(t, "p1", "main", "two")
	// ifMatch names a copy the slot no longer holds: nothing is written, and the refusal is audited.
	w := f.do(t, "sue", http.MethodPost, p1Main+"/restore", `{"version":1,"ifMatch":"`+v1.Hash+`"}`)
	if w.Code != http.StatusPreconditionFailed {
		t.Fatalf("stale ifMatch = %d %s", w.Code, w.Body)
	}
	// The record names the operator's ifMatch, and no "before": the slot did not hold that copy.
	if rec := f.audit.last(t); rec.Action != PermRestore || rec.Data["status"] != http.StatusPreconditionFailed || rec.Data["ifMatch"] != v1.Hash || rec.Data["before"] != nil {
		t.Fatalf("audit record = %+v", rec)
	}
	if vs, _ := f.svc.Versions(context.Background(), "p1", "main"); len(vs) != 2 {
		t.Fatalf("versions after a refused restore = %d", len(vs))
	}
	for name, body := range map[string]string{
		"no version":    `{}`,
		"zero version":  `{"version":0}`,
		"unknown field": `{"version":1,"force":true}`,
		"bad hash":      `{"version":1,"ifMatch":"abc"}`,
		"two documents": `{"version":1}{"version":1}`,
		"not JSON":      `version=1`,
	} {
		if w := f.do(t, "sue", http.MethodPost, p1Main+"/restore", body); w.Code != http.StatusBadRequest {
			t.Errorf("%s: restore = %d %s", name, w.Code, w.Body)
		}
	}
	if w := f.do(t, "sue", http.MethodPost, p1Main+"/restore", `{"version":9}`); w.Code != http.StatusNotFound {
		t.Errorf("restore of a version not kept = %d", w.Code)
	}
	if w := f.do(t, "sue", http.MethodPost, "/admin/v1/cloudsave/accounts/p1/slots/none/restore", `{"version":1}`); w.Code != http.StatusNotFound {
		t.Errorf("restore of a slot never written = %d", w.Code)
	}
}

// TestAdminRestoreDeletedSlot checks that an operator finds a deleted slot in the listing and brings it back.
func TestAdminRestoreDeletedSlot(t *testing.T) {
	f := newAdminFixture(t, nil)
	v1 := f.save(t, "p1", "main", "kept")
	if err := f.svc.Delete(context.Background(), "p1", "main", MatchAny); err != nil {
		t.Fatal(err)
	}
	w := f.do(t, "vic", http.MethodGet, "/admin/v1/cloudsave/accounts/p1/slots", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"slot":"main","version":2,"deleted":true`) {
		t.Fatalf("slots = %d %s", w.Code, w.Body)
	}
	if w := f.do(t, "sue", http.MethodPost, p1Main+"/restore", `{"version":1}`); w.Code != http.StatusOK {
		t.Fatalf("restore = %d %s", w.Code, w.Body)
	}
	if rec := f.audit.last(t); rec.Data["before"] != "" || rec.Data["after"] != v1.Hash {
		t.Fatalf("audit record = %+v", rec)
	}
	if v, err := f.svc.Load(context.Background(), "p1", "main"); err != nil || string(v.Data) != "kept" {
		t.Fatalf("Load after restore = %+v, %v", v, err)
	}
}

// TestAdminPayloadNeedsItsOwnPermission checks that downloading a payload needs cloudsave.read.payload, which a viewer's "*.read" does not grant, and that every download is audited.
func TestAdminPayloadNeedsItsOwnPermission(t *testing.T) {
	f := newAdminFixture(t, nil)
	v := f.save(t, "p1", "main", "secret progress")
	target := p1Main + "/versions/1"
	if w := f.do(t, "vic", http.MethodGet, p1Main+"/versions", ""); w.Code != http.StatusOK {
		t.Fatalf("viewer versions = %d", w.Code)
	}
	w := f.do(t, "vic", http.MethodGet, target, "")
	if w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("viewer payload = %d %s", w.Code, w.Body)
	}
	if rec := f.audit.last(t); rec.Action != "admin.denied" || rec.Actor != "op:vic" || rec.Data["permission"] != PermReadPayload {
		t.Fatalf("refusal record = %+v", rec)
	}
	w = f.do(t, "sue", http.MethodGet, target, "")
	if w.Code != http.StatusOK || w.Body.String() != "secret progress" || w.Header().Get("ETag") != strconv.Quote(v.Hash) {
		t.Fatalf("support payload = %d %q %v", w.Code, w.Body, w.Header())
	}
	// The player's bytes are served on the operator's origin: as a file to save, never sniffed into a page.
	if got := w.Header().Get("Content-Disposition"); got != "attachment; filename=main-v1.bin" {
		t.Errorf("Content-Disposition = %q", got)
	}
	if got := w.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q", got)
	}
	rec := f.audit.last(t)
	if rec.Action != PermReadPayload || rec.Actor != "op:sue" || rec.Subject != "account:p1" || rec.Data["slot"] != "main" || rec.Data["version"] != int64(1) || rec.Data["hash"] != v.Hash {
		t.Fatalf("download record = %+v", rec)
	}
	if w := f.do(t, "", http.MethodGet, target, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous payload = %d", w.Code)
	}
}

// TestAdminPurge checks that a slot purge and an account purge leave nothing behind, need cloudsave.purge, and are audited.
func TestAdminPurge(t *testing.T) {
	f := newAdminFixture(t, nil)
	ctx := context.Background()
	head := f.save(t, "p1", "main", "a")
	f.save(t, "p1", "alt", "b")
	f.save(t, "p1", "gone", "c")
	if err := f.svc.Delete(ctx, "p1", "gone", MatchAny); err != nil {
		t.Fatal(err)
	}
	f.save(t, "p2", "main", "other")

	if w := f.do(t, "sue", http.MethodDelete, p1Main, ""); w.Code != http.StatusForbidden {
		t.Fatalf("support purge = %d", w.Code)
	}
	if w := f.do(t, "olga", http.MethodDelete, p1Main, ""); w.Code != http.StatusNoContent {
		t.Fatalf("slot purge = %d %s", w.Code, w.Body)
	}
	rec := f.audit.last(t)
	if rec.Action != PermPurge || rec.Subject != "account:p1" || rec.Data["slot"] != "main" || rec.Data["before"] != head.Hash || rec.Data["versions"] != 1 {
		t.Fatalf("slot purge record = %+v", rec)
	}
	if _, err := f.svc.Versions(ctx, "p1", "main"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Versions after purge = %v", err)
	}
	if w := f.do(t, "olga", http.MethodDelete, p1Main, ""); w.Code != http.StatusNotFound {
		t.Fatalf("second slot purge = %d", w.Code)
	}

	if w := f.do(t, "olga", http.MethodDelete, "/admin/v1/cloudsave/accounts/p1", ""); w.Code != http.StatusNoContent {
		t.Fatalf("account purge = %d %s", w.Code, w.Body)
	}
	rec = f.audit.last(t)
	if rec.Action != ActionPurgeAccount || rec.Subject != "account:p1" || rec.Data["slots"] != 2 || rec.Data["versions"] != 3 {
		t.Fatalf("account purge record = %+v", rec)
	}
	for _, slot := range []string{"alt", "gone"} {
		if _, err := f.svc.Versions(ctx, "p1", slot); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Versions %s after account purge = %v", slot, err)
		}
	}
	if w := f.do(t, "olga", http.MethodDelete, "/admin/v1/cloudsave/accounts/p1", ""); w.Code != http.StatusNotFound {
		t.Fatalf("second account purge = %d", w.Code)
	}
	if v, err := f.svc.Load(ctx, "p2", "main"); err != nil || string(v.Data) != "other" {
		t.Fatalf("p2 after purging p1 = %+v, %v", v, err)
	}
	w := f.do(t, "vic", http.MethodGet, "/admin/v1/cloudsave/stats", "")
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"accounts":1,"slots":1,"bytes":5}` {
		t.Fatalf("stats = %d %s", w.Code, w.Body)
	}
}

// TestAdminWritesAreAudited checks that every state-changing operator route writes exactly one record, refused or not.
func TestAdminWritesAreAudited(t *testing.T) {
	f := newAdminFixture(t, nil)
	for _, rt := range f.svc.AdminRoutes() {
		if rt.Method == http.MethodGet && !rt.AuditReads {
			continue
		}
		f.save(t, "p1", "main", "x")
		target := strings.NewReplacer("{id}", "p1", "{slot}", "main", "{n}", "1").Replace(rt.Path)
		body := ""
		if rt.Method == http.MethodPost {
			body = `{"version":1}`
		}
		before := len(f.audit.records())
		f.do(t, "olga", rt.Method, target, body)
		f.do(t, "vic", rt.Method, target, body)
		if n := len(f.audit.records()) - before; n != 2 {
			t.Errorf("%s %s wrote %d records for one allowed and one refused call, want 2", rt.Method, rt.Path, n)
		}
	}
}

// isAdminOp reports whether an "METHOD /path" operation of openapi.yaml is an operator route.
func isAdminOp(op string) bool {
	_, path, _ := strings.Cut(op, " ")
	return strings.HasPrefix(path, admin.RoutePrefix)
}

// TestOpenAPIAdminContract serves every documented operator response through the admin server and validates it against openapi.yaml.
func TestOpenAPIAdminContract(t *testing.T) {
	_, model, v := loadOpenAPI(t)
	hashGood := Hash([]byte("good"))
	type adminCase struct {
		name       string
		op         string
		operator   string
		target     string
		body       string
		storeErr   error
		setup      func(t *testing.T, f *adminFixture)
		wantStatus int
	}
	seed := func(t *testing.T, f *adminFixture) {
		f.save(t, "p1", "main", "good")
		f.save(t, "p1", "main", "bad")
		if err := f.svc.Delete(context.Background(), "p1", "main", MatchAny); err != nil {
			t.Fatal(err)
		}
	}
	const (
		opStats    = "GET /admin/v1/cloudsave/stats"
		opAccount  = "DELETE /admin/v1/cloudsave/accounts/{id}"
		opSlots    = "GET /admin/v1/cloudsave/accounts/{id}/slots"
		opSlot     = "DELETE /admin/v1/cloudsave/accounts/{id}/slots/{slot}"
		opVersions = "GET /admin/v1/cloudsave/accounts/{id}/slots/{slot}/versions"
		opPayload  = "GET /admin/v1/cloudsave/accounts/{id}/slots/{slot}/versions/{n}"
		opRestore  = "POST /admin/v1/cloudsave/accounts/{id}/slots/{slot}/restore"
	)
	cases := []adminCase{
		{name: "stats/ok", op: opStats, operator: "vic", target: "/admin/v1/cloudsave/stats", setup: seed, wantStatus: 200},
		{name: "stats/unauthorized", op: opStats, target: "/admin/v1/cloudsave/stats", wantStatus: 401},
		{name: "stats/internal", op: opStats, operator: "vic", target: "/admin/v1/cloudsave/stats", storeErr: errors.New("db down"), wantStatus: 500},
		{name: "stats/unavailable", op: opStats, operator: "vic", target: "/admin/v1/cloudsave/stats", storeErr: context.Canceled, wantStatus: 503},
		{name: "slots/ok", op: opSlots, operator: "vic", target: "/admin/v1/cloudsave/accounts/p1/slots", setup: seed, wantStatus: 200},
		{name: "slots/empty", op: opSlots, operator: "vic", target: "/admin/v1/cloudsave/accounts/p9/slots", wantStatus: 200},
		{name: "slots/unknown-operator", op: opSlots, operator: "ghost", target: "/admin/v1/cloudsave/accounts/p1/slots", wantStatus: 401},
		{name: "slots/bad-account", op: opSlots, operator: "vic", target: "/admin/v1/cloudsave/accounts/" + strings.Repeat("a", MaxAccountBytes+1) + "/slots", wantStatus: 400},
		{name: "slots/unavailable", op: opSlots, operator: "vic", target: "/admin/v1/cloudsave/accounts/p1/slots", storeErr: context.DeadlineExceeded, wantStatus: 503},
		{name: "slots/internal", op: opSlots, operator: "vic", target: "/admin/v1/cloudsave/accounts/p1/slots", storeErr: errors.New("db down"), wantStatus: 500},
		{name: "versions/ok", op: opVersions, operator: "vic", target: p1Main + "/versions", setup: seed, wantStatus: 200},
		{name: "versions/not-found", op: opVersions, operator: "vic", target: p1Main + "/versions", wantStatus: 404},
		{name: "versions/bad-slot", op: opVersions, operator: "vic", target: "/admin/v1/cloudsave/accounts/p1/slots/%01bad/versions", wantStatus: 400},
		{name: "versions/unauthorized", op: opVersions, target: p1Main + "/versions", wantStatus: 401},
		{name: "versions/internal", op: opVersions, operator: "vic", target: p1Main + "/versions", storeErr: errors.New("db down"), wantStatus: 500},
		{name: "versions/unavailable", op: opVersions, operator: "vic", target: p1Main + "/versions", storeErr: context.Canceled, wantStatus: 503},
		{name: "payload/ok", op: opPayload, operator: "sue", target: p1Main + "/versions/1", setup: seed, wantStatus: 200},
		{name: "payload/forbidden", op: opPayload, operator: "vic", target: p1Main + "/versions/1", setup: seed, wantStatus: 403},
		{name: "payload/deleted", op: opPayload, operator: "sue", target: p1Main + "/versions/3", setup: seed, wantStatus: 410},
		{name: "payload/not-found", op: opPayload, operator: "sue", target: p1Main + "/versions/9", setup: seed, wantStatus: 404},
		{name: "payload/bad-number", op: opPayload, operator: "sue", target: p1Main + "/versions/0", wantStatus: 400},
		{name: "payload/unauthorized", op: opPayload, target: p1Main + "/versions/1", wantStatus: 401},
		{name: "payload/internal", op: opPayload, operator: "sue", target: p1Main + "/versions/1", storeErr: errors.New("db down"), wantStatus: 500},
		{name: "payload/unavailable", op: opPayload, operator: "sue", target: p1Main + "/versions/1", storeErr: context.Canceled, wantStatus: 503},
		{name: "restore/ok", op: opRestore, operator: "sue", target: p1Main + "/restore", body: `{"version":1}`, setup: seed, wantStatus: 200},
		{name: "restore/if-match", op: opRestore, operator: "sue", target: p1Main + "/restore", body: `{"version":1,"ifMatch":"` + hashGood + `"}`, setup: func(t *testing.T, f *adminFixture) {
			f.save(t, "p1", "main", "good")
		}, wantStatus: 200},
		{name: "restore/changed", op: opRestore, operator: "sue", target: p1Main + "/restore", body: `{"version":1,"ifMatch":"` + hashGood + `"}`, setup: seed, wantStatus: 412},
		{name: "restore/too-many-slots", op: opRestore, operator: "sue", target: p1Main + "/restore", body: `{"version":1}`, setup: func(t *testing.T, f *adminFixture) {
			seed(t, f)
			for i := range f.svc.Config().MaxSlots {
				f.save(t, "p1", "s"+strconv.Itoa(i), "x")
			}
		}, wantStatus: 409},
		{name: "restore/too-large", op: opRestore, operator: "sue", target: p1Main + "/restore", body: `{"version":1}`, setup: func(t *testing.T, f *adminFixture) {
			seed(t, f)
			f.svc.cfg.MaxSlotBytes = 2
		}, wantStatus: 413},
		{name: "restore/not-found", op: opRestore, operator: "sue", target: p1Main + "/restore", body: `{"version":1}`, wantStatus: 404},
		{name: "restore/bad-request", op: opRestore, operator: "sue", target: p1Main + "/restore", body: `{"version":0}`, wantStatus: 400},
		{name: "restore/forbidden", op: opRestore, operator: "vic", target: p1Main + "/restore", body: `{"version":1}`, wantStatus: 403},
		{name: "restore/unauthorized", op: opRestore, target: p1Main + "/restore", body: `{"version":1}`, wantStatus: 401},
		{name: "restore/internal", op: opRestore, operator: "sue", target: p1Main + "/restore", body: `{"version":1}`, storeErr: errors.New("db down"), wantStatus: 500},
		{name: "restore/unavailable", op: opRestore, operator: "sue", target: p1Main + "/restore", body: `{"version":1}`, storeErr: context.Canceled, wantStatus: 503},
		{name: "purge-slot/ok", op: opSlot, operator: "olga", target: p1Main, setup: seed, wantStatus: 204},
		{name: "purge-slot/not-found", op: opSlot, operator: "olga", target: p1Main, wantStatus: 404},
		{name: "purge-slot/bad-slot", op: opSlot, operator: "olga", target: "/admin/v1/cloudsave/accounts/p1/slots/%01bad", wantStatus: 400},
		{name: "purge-slot/forbidden", op: opSlot, operator: "sue", target: p1Main, wantStatus: 403},
		{name: "purge-slot/unauthorized", op: opSlot, target: p1Main, wantStatus: 401},
		{name: "purge-slot/internal", op: opSlot, operator: "olga", target: p1Main, storeErr: errors.New("db down"), wantStatus: 500},
		{name: "purge-slot/unavailable", op: opSlot, operator: "olga", target: p1Main, storeErr: context.Canceled, wantStatus: 503},
		{name: "purge-account/ok", op: opAccount, operator: "olga", target: "/admin/v1/cloudsave/accounts/p1", setup: seed, wantStatus: 204},
		{name: "purge-account/not-found", op: opAccount, operator: "olga", target: "/admin/v1/cloudsave/accounts/p1", wantStatus: 404},
		{name: "purge-account/bad-account", op: opAccount, operator: "olga", target: "/admin/v1/cloudsave/accounts/" + strings.Repeat("a", MaxAccountBytes+1), wantStatus: 400},
		{name: "purge-account/forbidden", op: opAccount, operator: "sue", target: "/admin/v1/cloudsave/accounts/p1", wantStatus: 403},
		{name: "purge-account/unauthorized", op: opAccount, target: "/admin/v1/cloudsave/accounts/p1", wantStatus: 401},
		{name: "purge-account/internal", op: opAccount, operator: "olga", target: "/admin/v1/cloudsave/accounts/p1", storeErr: errors.New("db down"), wantStatus: 500},
		{name: "purge-account/unavailable", op: opAccount, operator: "olga", target: "/admin/v1/cloudsave/accounts/p1", storeErr: context.Canceled, wantStatus: 503},
	}
	covered := map[string]bool{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var store Store
			if tc.storeErr != nil {
				store = failingStore{err: tc.storeErr}
			}
			f := newAdminFixture(t, store)
			if tc.setup != nil {
				tc.setup(t, f)
			}
			method, _, _ := strings.Cut(tc.op, " ")
			req := f.request(t, tc.operator, method, tc.target, tc.body)
			w := httptest.NewRecorder()
			f.srv.ServeHTTP(w, req)
			if w.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body: %s)", w.Code, tc.wantStatus, w.Body)
			}
			resp := w.Result()
			defer resp.Body.Close()
			if ok, errs := v.ValidateHttpResponse(req, resp); !ok {
				for _, e := range errs {
					t.Errorf("response failed OpenAPI validation: %s", e.Error())
				}
			}
			validateResponseHeaders(t, model, tc.op, resp)
			covered[tc.op] = true
		})
	}
	for _, op := range specRoutes(model) {
		if isAdminOp(op) && !covered[op] {
			t.Errorf("openapi.yaml operator route %q was not exercised by TestOpenAPIAdminContract", op)
		}
	}
}

// countingStore counts the Stats calls that reach a MemoryStore.
type countingStore struct {
	*MemoryStore
	stats atomic.Int32
}

func (c *countingStore) Stats(ctx context.Context) (Stats, error) {
	c.stats.Add(1)
	return c.MemoryStore.Stats(ctx)
}

// TestAdminStatsCountOncePerInterval checks that however often operators ask for the statistics, the store is counted once per interval, so a viewer cannot keep a full scan running on the connection players use.
func TestAdminStatsCountOncePerInterval(t *testing.T) {
	store := &countingStore{MemoryStore: NewMemoryStore()}
	f := newAdminFixture(t, store)
	f.save(t, "p1", "main", "a")
	for range 5 {
		if w := f.do(t, "vic", http.MethodGet, "/admin/v1/cloudsave/stats", ""); w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"accounts":1,"slots":1,"bytes":1}` {
			t.Fatalf("stats = %d %s", w.Code, w.Body)
		}
	}
	if n := store.stats.Load(); n != 1 {
		t.Fatalf("store counted %d times for 5 requests, want 1", n)
	}
}

// TestStatsUseTheirOwnCounter checks that Options.Stats replaces the store's count, under a deadline.
func TestStatsUseTheirOwnCounter(t *testing.T) {
	store := &countingStore{MemoryStore: NewMemoryStore()}
	svc, signer := newContractService(t, store, nil)
	verifier, err := authtoken.NewVerifierFor(signer.KeySet(), svc.Config().TokenAudience())
	if err != nil {
		t.Fatal(err)
	}
	var deadline bool
	svc, err = New(svc.Config(), Options{Store: store, Tokens: verifier, Stats: func(ctx context.Context) (Stats, error) {
		_, deadline = ctx.Deadline()
		return Stats{Accounts: 7}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if st, err := svc.Stats(context.Background()); err != nil || st != (Stats{Accounts: 7}) {
		t.Fatalf("Stats = %+v, %v", st, err)
	}
	if !deadline {
		t.Error("the count ran without a deadline")
	}
	if n := store.stats.Load(); n != 0 {
		t.Fatalf("the store was counted %d times", n)
	}
}
