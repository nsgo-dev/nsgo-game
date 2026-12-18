package servicehealth_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/audit"
	"github.com/nsgo-dev/nsgo-game/pkg/online/servicehealth"
)

var _ servicehealth.Dropper = (*audit.Writer)(nil)

func get(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestHealthServesProbes(t *testing.T) {
	var down atomic.Bool
	h := servicehealth.New(func(context.Context) error {
		if down.Load() {
			return errors.New("database unreachable")
		}
		return nil
	})
	h.AddCollector(func(_ context.Context, w io.Writer) { fmt.Fprint(w, "first 1\n") })
	h.AddCollector(nil)
	h.AddCollector(func(_ context.Context, w io.Writer) { fmt.Fprint(w, "second 2\n") })

	if rec := get(t, h, http.MethodGet, "/healthz"); rec.Code != http.StatusOK || rec.Body.String() != "ok\n" {
		t.Fatalf("/healthz = %d %q", rec.Code, rec.Body)
	}
	if rec := get(t, h, http.MethodGet, "/readyz"); rec.Code != http.StatusOK {
		t.Fatalf("/readyz while up = %d", rec.Code)
	}
	down.Store(true)
	if rec := get(t, h, http.MethodGet, "/readyz"); rec.Code != http.StatusServiceUnavailable || rec.Body.String() != "not ready\n" {
		t.Fatalf("/readyz while down = %d %q", rec.Code, rec.Body)
	}
	down.Store(false)
	if rec := get(t, h, http.MethodGet, "/readyz"); rec.Code != http.StatusOK {
		t.Fatalf("/readyz after recovery = %d", rec.Code)
	}
	rec := get(t, h, http.MethodGet, "/metrics")
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain; version=0.0.4") || rec.Body.String() != "first 1\nsecond 2\n" {
		t.Fatalf("/metrics = %d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body)
	}
	if rec := get(t, h, http.MethodHead, "/healthz"); rec.Code != http.StatusOK {
		t.Fatalf("HEAD /healthz = %d", rec.Code)
	}
	if rec := get(t, h, http.MethodPost, "/healthz"); rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("POST /healthz = %d, Allow %q", rec.Code, rec.Header().Get("Allow"))
	}
	if rec := get(t, h, http.MethodGet, "/debug"); rec.Code != http.StatusNotFound {
		t.Fatalf("/debug = %d", rec.Code)
	}
}

func TestZeroHealthIsReadyAndEmpty(t *testing.T) {
	var h servicehealth.Health
	if rec := get(t, &h, http.MethodGet, "/readyz"); rec.Code != http.StatusOK {
		t.Fatalf("/readyz = %d", rec.Code)
	}
	if rec := get(t, &h, http.MethodGet, "/metrics"); rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("/metrics = %d %q", rec.Code, rec.Body)
	}
}

func TestReadyTimeoutReportsNotReady(t *testing.T) {
	h := &servicehealth.Health{
		Ready: func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		},
		ReadyTimeout: 10 * time.Millisecond,
	}
	if rec := get(t, h, http.MethodGet, "/readyz"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("/readyz with a hung check = %d", rec.Code)
	}
}

func TestRegisterMountsOnlyTheProbes(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /admin/v1/whoami", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "op") })
	servicehealth.New(nil).Register(mux)
	for _, p := range []string{"/healthz", "/readyz", "/metrics", "/admin/v1/whoami"} {
		if rec := get(t, mux, http.MethodGet, p); rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d", p, rec.Code)
		}
	}
	if rec := get(t, mux, http.MethodHead, "/readyz"); rec.Code != http.StatusOK {
		t.Errorf("HEAD /readyz = %d", rec.Code)
	}
	if rec := get(t, mux, http.MethodGet, "/metricsz"); rec.Code != http.StatusNotFound {
		t.Errorf("GET /metricsz = %d", rec.Code)
	}
}

// flakyDriver is a database/sql driver whose connections answer Ping only while up is set, standing in for a database server that goes away and comes back.
type flakyDriver struct{ up *atomic.Bool }

func (d flakyDriver) Open(string) (driver.Conn, error) {
	if !d.up.Load() {
		return nil, errors.New("connection refused")
	}
	return flakyConn(d), nil
}

type flakyConn flakyDriver

func (c flakyConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("not supported") }
func (c flakyConn) Close() error                        { return nil }
func (c flakyConn) Begin() (driver.Tx, error)           { return nil, errors.New("not supported") }
func (c flakyConn) Ping(context.Context) error {
	if !c.up.Load() {
		return driver.ErrBadConn
	}
	return nil
}

var flakyUp atomic.Bool

func init() { sql.Register("servicehealth-flaky", flakyDriver{up: &flakyUp}) }

func TestReadyzFollowsADatabasePing(t *testing.T) {
	flakyUp.Store(true)
	db, err := sql.Open("servicehealth-flaky", "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	h := servicehealth.New(db.PingContext)
	if rec := get(t, h, http.MethodGet, "/readyz"); rec.Code != http.StatusOK {
		t.Fatalf("/readyz with the database up = %d", rec.Code)
	}
	flakyUp.Store(false)
	if rec := get(t, h, http.MethodGet, "/readyz"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("/readyz with the database down = %d", rec.Code)
	}
	flakyUp.Store(true)
	if rec := get(t, h, http.MethodGet, "/readyz"); rec.Code != http.StatusOK {
		t.Fatalf("/readyz after the database returned = %d", rec.Code)
	}
}

type dropped uint64

func (d dropped) Dropped() uint64 { return uint64(d) }

func TestAuditCollector(t *testing.T) {
	var b strings.Builder
	servicehealth.AuditCollector(dropped(3))(context.Background(), &b)
	if want := "# HELP nsgo_audit_dropped_total Audit records dropped before they reached the log.\n# TYPE nsgo_audit_dropped_total counter\nnsgo_audit_dropped_total 3\n"; b.String() != want {
		t.Fatalf("AuditCollector wrote\n%s\nwant\n%s", b.String(), want)
	}
	b.Reset()
	servicehealth.AuditCollector(nil)(context.Background(), &b)
	if b.Len() != 0 {
		t.Fatalf("AuditCollector(nil) wrote %q", b.String())
	}
}

func TestCheckAddr(t *testing.T) {
	for _, ok := range []string{"127.0.0.1:9101", ":9101", "localhost:0", "[::1]:9101"} {
		if err := servicehealth.CheckAddr(ok); err != nil {
			t.Errorf("CheckAddr(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"", "127.0.0.1", "localhost:http", ":70000", ":-1", "a b:1", "http://x:1"} {
		if err := servicehealth.CheckAddr(bad); err == nil {
			t.Errorf("CheckAddr(%q) accepted", bad)
		}
	}
}

func TestListenServesAndShutsDown(t *testing.T) {
	h := servicehealth.New(nil)
	h.AddCollector(func(_ context.Context, w io.Writer) { fmt.Fprint(w, "up 1\n") })
	srv, err := servicehealth.Listen(context.Background(), "127.0.0.1:0", h, nil)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve() }()
	resp, err := http.Get("http://" + srv.Addr() + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "up 1\n" {
		t.Fatalf("/metrics = %d %q", resp.StatusCode, body)
	}
	if err := srv.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("Serve after Shutdown = %v", err)
	}
}

func TestCachedRunsOncePerTTL(t *testing.T) {
	var runs atomic.Int64
	scan := func(_ context.Context, w io.Writer) {
		n := runs.Add(1)
		fmt.Fprintf(w, "scans %d\n", n)
	}
	c := servicehealth.Cached(time.Hour, scan)
	for range 3 {
		var b strings.Builder
		c(context.Background(), &b)
		if b.String() != "scans 1\n" {
			t.Fatalf("cached collector wrote %q, want the first scan's output", b.String())
		}
	}
	if n := runs.Load(); n != 1 {
		t.Fatalf("collector ran %d times within its ttl, want 1", n)
	}

	runs.Store(0)
	c = servicehealth.Cached(time.Millisecond, scan)
	var b strings.Builder
	c(context.Background(), &b)
	time.Sleep(5 * time.Millisecond)
	b.Reset()
	c(context.Background(), &b)
	if b.String() != "scans 2\n" {
		t.Fatalf("collector after its ttl wrote %q, want a new scan", b.String())
	}

	runs.Store(0)
	c = servicehealth.Cached(0, scan)
	c(context.Background(), io.Discard)
	c(context.Background(), io.Discard)
	if n := runs.Load(); n != 2 {
		t.Fatalf("Cached(0) ran the collector %d times in 2 scrapes", n)
	}
	if servicehealth.Cached(time.Second, nil) != nil {
		t.Fatal("Cached of a nil collector is not nil")
	}
}

func TestLoopback(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1:9101": true,
		"localhost:9101": true,
		"[::1]:9101":     true,
		"127.0.0.2:0":    true,
		":9101":          false,
		"0.0.0.0:9101":   false,
		"[::]:9101":      false,
		"10.0.0.5:9101":  false,
		"metrics:9101":   false,
		"no-port":        false,
	} {
		if got := servicehealth.Loopback(addr); got != want {
			t.Errorf("Loopback(%q) = %v, want %v", addr, got, want)
		}
	}
}
