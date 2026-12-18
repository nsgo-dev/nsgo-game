package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/audit"
	"github.com/nsgo-dev/nsgo-game/pkg/online/servicehealth"
)

// TestListenExportsDroppedAuditRecords checks that Listen attaches AuditCollector for its audit writer when ListenOptions.Health is a *servicehealth.Health, so both /metrics and GET /admin/v1/health report nsgo_audit_dropped_total and follow dropped records, and that a failed Listen leaves Health untouched.
func TestListenExportsDroppedAuditRecords(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "operators.yaml"), []byte("version: 1\noperators:\n  - id: vic\n    role: viewer\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	key, err := authtoken.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := authtoken.NewSigner(key, "https://accounts.example.com", "game", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := authtoken.NewVerifierFor(signer.KeySet(), authtoken.AdminAudience)
	if err != nil {
		t.Fatal(err)
	}
	tok, _, err := signer.IssueFor("op:vic", authtoken.AdminAudience)
	if err != nil {
		t.Fatal(err)
	}

	health := servicehealth.New(nil)
	cfg := Config{Addr: "127.0.0.1:0", Operators: "operators.yaml", Audit: "audit"}
	l, err := Listen(context.Background(), cfg, dir, ListenOptions{
		Service: "accounts",
		Tokens:  tokens,
		Health:  health,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Shutdown(context.Background()) })

	scrapeDirect := func() string {
		var b strings.Builder
		health.WriteMetrics(context.Background(), &b)
		return b.String()
	}
	scrapeAdmin := func() string {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, "http://"+l.Addr()+HealthPath, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s = %d", HealthPath, resp.StatusCode)
		}
		var got struct {
			Ready   bool   `json:"ready"`
			Metrics string `json:"metrics"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		if !got.Ready {
			t.Fatalf("ready = false, want true")
		}
		return got.Metrics
	}

	const zero = "nsgo_audit_dropped_total 0\n"
	if got := scrapeDirect(); !strings.Contains(got, zero) {
		t.Fatalf("WriteMetrics lacks %q:\n%s", zero, got)
	}
	if got := scrapeAdmin(); !strings.Contains(got, zero) {
		t.Fatalf("%s lacks %q:\n%s", HealthPath, zero, got)
	}

	// Closing the audit writer and logging past Close deterministically increments Dropped() while leaving Shutdown safe (audit.Writer.Close is idempotent).
	if err := l.audit.Close(); err != nil {
		t.Fatal(err)
	}
	l.audit.Log(audit.Record{Actor: "op:vic", Action: "test.drop", Subject: "a"})
	l.audit.Log(audit.Record{Actor: "op:vic", Action: "test.drop", Subject: "b"})

	const two = "nsgo_audit_dropped_total 2\n"
	if got := scrapeDirect(); !strings.Contains(got, two) {
		t.Fatalf("WriteMetrics after drops lacks %q:\n%s", two, got)
	}
	if got := scrapeAdmin(); !strings.Contains(got, two) {
		t.Fatalf("%s after drops lacks %q:\n%s", HealthPath, two, got)
	}

	// A Listen that fails to bind must not attach a collector to Health.
	untouched := servicehealth.New(nil)
	busy := Config{Addr: l.Addr(), Operators: "operators.yaml", Audit: "audit2"}
	if _, err := Listen(context.Background(), busy, dir, ListenOptions{Service: "accounts", Health: untouched}); err == nil {
		t.Fatal("Listen on an address in use succeeded")
	}
	var b strings.Builder
	untouched.WriteMetrics(context.Background(), &b)
	if b.Len() != 0 {
		t.Fatalf("failed Listen added collectors to Health:\n%s", b.String())
	}
}
