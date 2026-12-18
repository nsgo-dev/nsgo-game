//go:build !js && !wasip1

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/sqlitestore"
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
		runErr = run(ctx, args, pw)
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
		case "accountsd: serving metrics":
			s.metrics = line.Addr
		case "accountsd: serving":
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

func call(t *testing.T, method, url, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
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

// setUp writes a configuration, with extra appended, and a signing key, and returns serve's arguments on a new SQLite database.
func setUp(t *testing.T, extra string) []string {
	t.Helper()
	dir := t.TempDir()
	cfg := filepath.Join(dir, "accounts.yaml")
	key := filepath.Join(dir, "key.pem")
	ctx := context.Background()
	if err := run(ctx, []string{"init", "-config", cfg, "-issuer", "https://accounts.example.com", "-audience", "my-game"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := run(ctx, []string{"genkey", "-config", cfg, "-key", key, "-keyset", filepath.Join(dir, "keys.yaml")}, io.Discard); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(cfg, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(extra); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return []string{"serve", "-config", cfg, "-key", key, "-sqlite", filepath.Join(dir, "accounts.db"), "-addr", "127.0.0.1:0"}
}

func TestServeExportsHealthAndMetrics(t *testing.T) {
	s := startServe(t, setUp(t, "metrics: 127.0.0.1:0\n"))
	if s.metrics == "" {
		t.Fatal("serve logged no metrics listener")
	}
	if code, body := call(t, http.MethodPost, "http://"+s.addr+"/v1/guest", "{}"); code != http.StatusCreated {
		t.Fatalf("guest sign-in = %d %s", code, body)
	}
	if code, body := call(t, http.MethodPost, "http://"+s.addr+"/v1/signin/email", `{"email":"nobody@example.com","password":"not-the-password"}`); code != http.StatusUnauthorized {
		t.Fatalf("email sign-in with a wrong password = %d %s", code, body)
	}
	for _, p := range []string{"/healthz", "/readyz"} {
		if code, body := call(t, http.MethodGet, "http://"+s.metrics+p, ""); code != http.StatusOK {
			t.Errorf("GET %s = %d %s", p, code, body)
		}
	}
	code, body := call(t, http.MethodGet, "http://"+s.metrics+"/metrics", "")
	if code != http.StatusOK {
		t.Fatalf("GET /metrics = %d", code)
	}
	for _, line := range []string{
		`nsgo_http_requests_total{route="POST /v1/guest",code="201"} 1`,
		`nsgo_http_requests_total{route="POST /v1/signin/email",code="401"} 1`,
		`nsgo_http_request_duration_seconds_count{route="POST /v1/guest"} 1`,
		`nsgo_accounts_signins_total{method="guest"} 1`,
		`nsgo_accounts_signins_total{method="email"} 0`,
		`nsgo_accounts_signin_failures_total{method="email"} 1`,
		`nsgo_accounts_signin_failures_total{method="guest"} 0`,
		`nsgo_accounts_accounts 1`,
		`nsgo_accounts_sessions 1`,
	} {
		if !strings.Contains(body, line+"\n") {
			t.Errorf("/metrics is missing %q:\n%s", line, body)
		}
	}
	// Without an admin block there is no audit log, so nsgo_audit_dropped_total is absent.
	if strings.Contains(body, "nsgo_audit_dropped_total") {
		t.Errorf("/metrics unexpectedly exported nsgo_audit_dropped_total without admin:\n%s", body)
	}
	// The player listener never carries the probes.
	if code, _ := call(t, http.MethodGet, "http://"+s.addr+"/metrics", ""); code != http.StatusNotFound {
		t.Errorf("GET /metrics on the player listener = %d", code)
	}
}

func TestServeAdminExportsAuditDroppedMetric(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	adminAddr := ln.Addr().String()
	_ = ln.Close()
	args := setUp(t, "metrics: 127.0.0.1:0\nadmin:\n  addr: "+adminAddr+"\n  operators: operators.yaml\n  audit: audit\n")
	cfg, key := args[2], args[4]
	if err := os.WriteFile(filepath.Join(filepath.Dir(cfg), "operators.yaml"), []byte("version: 1\noperators:\n  - id: ci\n    role: viewer\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runAdminToken([]string{"-config", cfg, "-key", key, "-operator", "ci"}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	tok := strings.TrimSpace(out.String())
	s := startServe(t, args)
	if s.metrics == "" || s.admin == "" {
		t.Fatalf("serve listeners = %+v, want metrics and admin", s)
	}
	code, body := call(t, http.MethodGet, "http://"+s.metrics+"/metrics", "")
	if code != http.StatusOK || !strings.Contains(body, "nsgo_audit_dropped_total 0\n") {
		t.Fatalf("GET /metrics = %d, want nsgo_audit_dropped_total 0:\n%s", code, body)
	}
	req, err := http.NewRequest(http.MethodGet, "http://"+s.admin+"/admin/v1/health", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var got struct {
		Ready   bool   `json:"ready"`
		Metrics string `json:"metrics"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /admin/v1/health = %d, err %v", resp.StatusCode, err)
	}
	if !got.Ready || !strings.Contains(got.Metrics, "nsgo_audit_dropped_total 0\n") {
		t.Fatalf("/admin/v1/health = %+v, want ready and nsgo_audit_dropped_total 0", got)
	}
}

func TestServeWithoutMetricsServesNoProbes(t *testing.T) {
	s := startServe(t, setUp(t, ""))
	if s.metrics != "" {
		t.Fatalf("serve started a metrics listener at %s without metrics in the configuration", s.metrics)
	}
	for _, p := range []string{"/healthz", "/readyz", "/metrics"} {
		if code, _ := call(t, http.MethodGet, "http://"+s.addr+p, ""); code != http.StatusNotFound {
			t.Errorf("GET %s on the player listener = %d", p, code)
		}
	}
}

func TestServeRefusesAMetricsAddressInUse(t *testing.T) {
	s := startServe(t, setUp(t, "metrics: 127.0.0.1:0\n"))
	args := setUp(t, "metrics: "+s.metrics+"\n")
	if err := run(context.Background(), args, io.Discard); err == nil || !strings.Contains(err.Error(), "metrics") {
		t.Fatalf("serve on a metrics address in use = %v", err)
	}
}

// sample returns the value of the series line that starts with name in a /metrics body, failing when there is none.
func sample(t *testing.T, body, name string) int {
	t.Helper()
	for line := range strings.SplitSeq(body, "\n") {
		if v, ok := strings.CutPrefix(line, name+" "); ok {
			n, err := strconv.Atoi(v)
			if err != nil {
				t.Fatalf("series %s = %q", name, v)
			}
			return n
		}
	}
	t.Fatalf("/metrics has no series %s:\n%s", name, body)
	return 0
}

// TestSignInRoutesMatchTheHandler sends one request to the path of each signInRoutes entry and checks it counts as a sign-in or a failure of that method, so a route renamed in accounts.Service.Handler fails here rather than leaving its series at 0.
func TestSignInRoutesMatchTheHandler(t *testing.T) {
	s := startServe(t, setUp(t, "metrics: 127.0.0.1:0\n"))
	for _, r := range signInRoutes {
		method, path, ok := strings.Cut(r.route, " ")
		if !ok {
			t.Fatalf("sign-in route %q has no method", r.route)
		}
		call(t, method, "http://"+s.addr+path, "{")
	}
	_, body := call(t, http.MethodGet, "http://"+s.metrics+"/metrics", "")
	for _, r := range signInRoutes {
		label := servicehealth.Label("method", r.method)
		if n := sample(t, body, "nsgo_accounts_signins_total{"+label+"}") + sample(t, body, "nsgo_accounts_signin_failures_total{"+label+"}"); n != 1 {
			t.Errorf("%s: one request counted as %d sign-ins and failures; does the handler still route %q?", r.method, n, r.route)
		}
	}
}

// TestProbesDoNotWaitForTheStoreConnection holds the SQLite store's only connection in a write transaction, as a long cloud save or account write does, and checks that /readyz and the store counts still answer through the reader handle serve gives them.
func TestProbesDoNotWaitForTheStoreConnection(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "accounts.db")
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
	// The store's own handle is busy: a ping on it waits until the transaction ends.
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
	if body := rec.Body.String(); !strings.Contains(body, "nsgo_accounts_accounts 0\n") || !strings.Contains(body, "nsgo_accounts_sessions 0\n") {
		t.Fatalf("/metrics while the store's connection is held:\n%s", body)
	}
	if _, err := reader.ExecContext(ctx, "DELETE FROM accounts"); err == nil {
		t.Fatal("the reader handle wrote to the database")
	}
}
