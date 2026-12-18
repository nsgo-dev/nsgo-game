//go:build !js && !wasip1

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/cloudsave"
	"github.com/nsgo-dev/nsgo-game/pkg/online/cloudsave/sqlitestore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/servicehealth"
)

// serving is a running serve: the player, metrics and admin listeners' addresses, empty when absent.
type serving struct {
	addr, metrics, admin string
}

// startServe runs serve with args until the test ends and returns the addresses it logs.
func startServe(t *testing.T, args []string) serving {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	pr, pw := io.Pipe()
	done := make(chan struct{})
	var runErr error
	go func() {
		runErr = run(ctx, args, pw, nil)
		_ = pw.Close()
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		go func() { _, _ = io.Copy(io.Discard, pr) }()
		<-done
		if runErr != nil {
			t.Errorf("serve after shutdown = %v", runErr)
		}
	})
	var s serving
	sc := bufio.NewScanner(pr)
	for s.addr == "" && sc.Scan() {
		var line struct{ Msg, Addr string }
		if err := json.Unmarshal(sc.Bytes(), &line); err != nil {
			t.Fatalf("log line %q: %v", sc.Text(), err)
		}
		switch line.Msg {
		case "admin: serving":
			s.admin = line.Addr
		case "cloudsaved: serving metrics":
			s.metrics = line.Addr
		case "cloudsaved: serving":
			s.addr = line.Addr
		}
	}
	if s.addr == "" {
		<-done
		t.Fatalf("serve stopped before it served: %v", runErr)
	}
	go func() { _, _ = io.Copy(io.Discard, pr) }()
	return s
}

func call(t *testing.T, method, url, token, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(data)
}

// setUp writes a configuration, with extra appended, and a key set, and returns serve's arguments on a new SQLite database and a player's token.
func setUp(t *testing.T, extra string) ([]string, string) {
	t.Helper()
	dir := t.TempDir()
	cfgPath, ksPath := filepath.Join(dir, "cloudsave.yaml"), filepath.Join(dir, "keys.yaml")
	if err := run(context.Background(), []string{"init", "-config", cfgPath}, io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(cfgPath, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(extra); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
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
	ks, err := signer.KeySet().Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ksPath, ks, 0o644); err != nil {
		t.Fatal(err)
	}
	tok, _, err := signer.IssueFor("acct", cloudsave.DefaultAudience)
	if err != nil {
		t.Fatal(err)
	}
	return []string{"serve", "-config", cfgPath, "-keyset", ksPath, "-sqlite", filepath.Join(dir, "saves.db"), "-addr", "127.0.0.1:0"}, tok
}

func TestServeExportsHealthAndMetrics(t *testing.T) {
	args, tok := setUp(t, "metrics: 127.0.0.1:0\n")
	s := startServe(t, args)
	if s.metrics == "" {
		t.Fatal("serve logged no metrics listener")
	}
	for slot, data := range map[string]string{"main": "hello", "backup": "abc"} {
		if code, body := call(t, http.MethodPut, "http://"+s.addr+"/v1/saves/"+slot, tok, data); code != http.StatusOK {
			t.Fatalf("PUT %s = %d %s", slot, code, body)
		}
	}
	if code, _ := call(t, http.MethodGet, "http://"+s.addr+"/v1/saves/missing", tok, ""); code != http.StatusNotFound {
		t.Fatalf("GET a missing slot = %d", code)
	}
	for _, p := range []string{"/healthz", "/readyz"} {
		if code, body := call(t, http.MethodGet, "http://"+s.metrics+p, "", ""); code != http.StatusOK {
			t.Errorf("GET %s = %d %s", p, code, body)
		}
	}
	code, body := call(t, http.MethodGet, "http://"+s.metrics+"/metrics", "", "")
	if code != http.StatusOK {
		t.Fatalf("GET /metrics = %d", code)
	}
	for _, line := range []string{
		`nsgo_http_requests_total{route="PUT /v1/saves/{slot}",code="200"} 2`,
		`nsgo_http_requests_total{route="GET /v1/saves/{slot}",code="404"} 1`,
		`nsgo_http_request_duration_seconds_count{route="PUT /v1/saves/{slot}"} 2`,
		`nsgo_cloudsave_accounts 1`,
		`nsgo_cloudsave_slots 2`,
		`nsgo_cloudsave_stored_bytes 8`,
	} {
		if !strings.Contains(body, line+"\n") {
			t.Errorf("/metrics is missing %q:\n%s", line, body)
		}
	}
	if strings.Contains(body, "nsgo_audit_dropped_total") {
		t.Errorf("/metrics unexpectedly exported nsgo_audit_dropped_total without admin:\n%s", body)
	}
	if code, _ := call(t, http.MethodGet, "http://"+s.addr+"/metrics", "", ""); code != http.StatusNotFound {
		t.Errorf("GET /metrics on the player listener = %d", code)
	}
}

func TestServeAdminExportsAuditDroppedMetric(t *testing.T) {
	dir := t.TempDir()
	cfgPath, ksPath := filepath.Join(dir, "cloudsave.yaml"), filepath.Join(dir, "keys.yaml")
	if err := run(context.Background(), []string{"init", "-config", cfgPath}, io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(cfgPath, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("metrics: 127.0.0.1:0\nadmin:\n  addr: " + freeAddr(t) + "\n  operators: operators.yaml\n  audit: audit\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "operators.yaml"), []byte("version: 1\noperators:\n  - id: ci\n    role: viewer\n"), 0o644); err != nil {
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
	ks, err := signer.KeySet().Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ksPath, ks, 0o644); err != nil {
		t.Fatal(err)
	}
	adminTok, _, err := signer.IssueFor("op:ci", authtoken.AdminAudience)
	if err != nil {
		t.Fatal(err)
	}
	s := startServe(t, []string{"serve", "-config", cfgPath, "-keyset", ksPath, "-sqlite", filepath.Join(dir, "saves.db"), "-addr", "127.0.0.1:0"})
	if s.metrics == "" || s.admin == "" {
		t.Fatalf("serve listeners = %+v, want metrics and admin", s)
	}
	code, body := call(t, http.MethodGet, "http://"+s.metrics+"/metrics", "", "")
	if code != http.StatusOK || !strings.Contains(body, "nsgo_audit_dropped_total 0\n") {
		t.Fatalf("GET /metrics = %d, want nsgo_audit_dropped_total 0:\n%s", code, body)
	}
	code, healthBody := call(t, http.MethodGet, "http://"+s.admin+"/admin/v1/health", adminTok, "")
	var got struct {
		Ready   bool   `json:"ready"`
		Metrics string `json:"metrics"`
	}
	if err := json.Unmarshal([]byte(healthBody), &got); err != nil || code != http.StatusOK {
		t.Fatalf("GET /admin/v1/health = %d %s (err %v)", code, healthBody, err)
	}
	if !got.Ready || !strings.Contains(got.Metrics, "nsgo_audit_dropped_total 0\n") {
		t.Fatalf("/admin/v1/health = %+v, want ready and nsgo_audit_dropped_total 0", got)
	}
}

func TestServeWithoutMetricsServesNoProbes(t *testing.T) {
	args, _ := setUp(t, "")
	s := startServe(t, args)
	if s.metrics != "" {
		t.Fatalf("serve started a metrics listener at %s without metrics in the configuration", s.metrics)
	}
	for _, p := range []string{"/healthz", "/readyz", "/metrics"} {
		if code, _ := call(t, http.MethodGet, "http://"+s.addr+p, "", ""); code != http.StatusNotFound {
			t.Errorf("GET %s on the player listener = %d", p, code)
		}
	}
}

// TestProbesDoNotWaitForTheStoreConnection holds the SQLite store's only connection in a write transaction, as a large Append on a slow disk does, and checks that /readyz and the slot and byte counts still answer through the reader handle serve gives them.
func TestProbesDoNotWaitForTheStoreConnection(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "saves.db")
	store, err := sqlitestore.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	reader, err := sqlitestore.OpenReader(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()

	tx, err := store.DB().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if err := store.DB().PingContext(short); err == nil {
		t.Fatal("the store's connection answered a ping inside a transaction; the test does not hold it")
	}

	h := newHealth(reader, new(servicehealth.Requests), slog.New(slog.DiscardHandler))
	h.ReadyTimeout = time.Second
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/readyz while the store's connection is held = %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if body := rec.Body.String(); !strings.Contains(body, "nsgo_cloudsave_slots 0\n") || !strings.Contains(body, "nsgo_cloudsave_stored_bytes 0\n") {
		t.Fatalf("/metrics while the store's connection is held:\n%s", body)
	}

	// The operators' statistics count through the same handle, so a viewer asking for them does not wait for, or hold, the store's connection.
	key, err := authtoken.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := authtoken.NewSigner(key, "https://accounts.example.com", "game", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	cfg := cloudsave.DefaultConfig()
	verifier, err := authtoken.NewVerifierFor(signer.KeySet(), cfg.TokenAudience())
	if err != nil {
		t.Fatal(err)
	}
	svc, err := newService(cfg, store, verifier, reader, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if st, err := svc.Stats(ctx); err != nil || st != (cloudsave.Stats{}) {
		t.Fatalf("operator statistics while the store's connection is held = %+v, %v", st, err)
	}
}
