package gameserver

import (
	"bytes"
	"crypto/ed25519"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
	"github.com/nsgo-dev/nsgo-game/pkg/online/audit"
)

type recordedAudit struct {
	mu   sync.Mutex
	recs []audit.Record
}

func (a *recordedAudit) Log(r audit.Record) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recs = append(a.recs, r)
}

// TestOperatorInspectorChecksPermissions mounts the inspector on an admin.Server: an operator without a session or token gets 401, a viewer reads the runtime but gets 403 for profiles, recorded in the audit log, and an operator role takes profiles.
func TestOperatorInspectorChecksPermissions(t *testing.T) {
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{3}, ed25519.SeedSize))
	signer, err := authtoken.NewSigner(key, "https://accounts.example.com", "my-game", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := authtoken.NewVerifierFor(signer.KeySet(), authtoken.AdminAudience)
	if err != nil {
		t.Fatal(err)
	}
	log := &recordedAudit{}
	srv, err := admin.New(admin.Options{
		Operators: &admin.Operators{Version: admin.OperatorsVersion, Operators: []admin.Operator{{ID: "vic", Role: admin.RoleViewer}, {ID: "ops", Role: admin.RoleOperator}}},
		Tokens:    tokens,
		Audit:     log,
	})
	if err != nil {
		t.Fatal(err)
	}
	insp := NewOperatorInspector(srv)
	insp.Pprof = true
	for _, p := range []string{"/admin/v1/runtime", "/admin/v1/pprof/"} {
		if err := srv.Mount(p, insp); err != nil {
			t.Fatal(err)
		}
	}
	get := func(path, operator string) int {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		if operator != "" {
			tok, _, err := signer.IssueFor("op:"+operator, authtoken.AdminAudience)
			if err != nil {
				t.Fatal(err)
			}
			r.Header.Set("Authorization", "Bearer "+tok)
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		return w.Code
	}
	if code := get("/admin/v1/runtime", ""); code != http.StatusUnauthorized {
		t.Errorf("anonymous runtime: %d", code)
	}
	if code := get("/admin/v1/runtime", "vic"); code != http.StatusOK {
		t.Errorf("viewer runtime: %d", code)
	}
	if code := get("/admin/v1/pprof/goroutine", "vic"); code != http.StatusForbidden {
		t.Errorf("viewer profile: %d", code)
	}
	log.mu.Lock()
	n := len(log.recs)
	var last audit.Record
	if n > 0 {
		last = log.recs[n-1]
	}
	log.mu.Unlock()
	if n != 1 || last.Action != admin.ActionDenied || last.Actor != "op:vic" || last.Data["permission"] != admin.PermServerPprof {
		t.Errorf("audit %d records, last %+v", n, last)
	}
	if code := get("/admin/v1/pprof/goroutine", "ops"); code != http.StatusOK {
		t.Errorf("operator profile: %d", code)
	}
}
