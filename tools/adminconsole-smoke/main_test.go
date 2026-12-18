package main

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
)

func TestStartStackDaemonsCORSAndCleanup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	st, err := startStack(ctx, os.Getenv("ADMIN_SMOKE_BIN_DIR"))
	if err != nil {
		t.Fatalf("startStack: %v", err)
	}
	workDir := st.dir
	t.Cleanup(st.stop)

	if st.endpoints.Player == "" {
		t.Fatal("seeded player account ID is empty")
	}
	for name, raw := range map[string]string{
		"accounts":    st.endpoints.Accounts,
		"cloudsave":   st.endpoints.Cloudsave,
		"leaderboard": st.endpoints.Leaderboard,
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("%s origin %q: %v", name, raw, err)
		}
		wantHost := name + ".admin.localhost"
		if u.Hostname() != wantHost {
			t.Errorf("%s host = %q, want %q", name, u.Hostname(), wantHost)
		}
	}

	// Chromium resolves *.localhost directly to loopback per RFC 6761; mirror that in the test client.
	client := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				host, port, err := net.SplitHostPort(addr)
				if err == nil && strings.HasSuffix(host, ".admin.localhost") {
					addr = net.JoinHostPort("127.0.0.1", port)
				}
				return new(net.Dialer).DialContext(ctx, network, addr)
			},
		},
	}

	// Verify accountsd serves the embedded console with the strict CSP header.
	resp, err := client.Get(st.endpoints.Accounts + "/admin/")
	if err != nil {
		t.Fatalf("GET /admin/: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /admin/ status = %d, want 200", resp.StatusCode)
	}
	csp := resp.Header.Get("Content-Security-Policy")
	for _, want := range []string{
		"script-src 'self' 'wasm-unsafe-eval'",
		"connect-src 'self' " + st.endpoints.Cloudsave + " " + st.endpoints.Leaderboard,
		"frame-ancestors 'none'",
	} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP %q missing %q", csp, want)
		}
	}
	if strings.Contains(csp, "'unsafe-eval'") {
		t.Errorf("CSP %q must not allow 'unsafe-eval'", csp)
	}

	// Verify cloudsaved answers the cross-origin CORS preflight allowing X-CSRF-Token and X-Admin-Reason.
	restoreURL := st.endpoints.Cloudsave + "/admin/v1/cloudsave/accounts/" + st.endpoints.Player + "/slots/main/restore"
	pre, err := http.NewRequestWithContext(ctx, http.MethodOptions, restoreURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	pre.Header.Set("Origin", st.endpoints.Accounts)
	pre.Header.Set("Access-Control-Request-Method", http.MethodPost)
	pre.Header.Set("Access-Control-Request-Headers", admin.CSRFHeader+", "+admin.ReasonHeader)
	preResp, err := client.Do(pre)
	if err != nil {
		t.Fatalf("OPTIONS cloudsave restore: %v", err)
	}
	_ = preResp.Body.Close()
	if preResp.StatusCode != http.StatusNoContent {
		t.Fatalf("preflight status = %d, want 204", preResp.StatusCode)
	}
	if got := preResp.Header.Get("Access-Control-Allow-Origin"); got != st.endpoints.Accounts {
		t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, st.endpoints.Accounts)
	}
	if got := preResp.Header.Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Errorf("Access-Control-Allow-Credentials = %q, want true", got)
	}
	allowHeaders := preResp.Header.Get("Access-Control-Allow-Headers")
	for _, h := range []string{admin.CSRFHeader, admin.ReasonHeader} {
		if !strings.Contains(allowHeaders, h) {
			t.Errorf("Access-Control-Allow-Headers %q missing %q", allowHeaders, h)
		}
	}

	// Disallowed origin gets no Access-Control-Allow-Origin header.
	badPre, err := http.NewRequestWithContext(ctx, http.MethodOptions, restoreURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	badPre.Header.Set("Origin", "http://evil.example")
	badPre.Header.Set("Access-Control-Request-Method", http.MethodPost)
	badResp, err := client.Do(badPre)
	if err != nil {
		t.Fatalf("OPTIONS disallowed origin: %v", err)
	}
	_ = badResp.Body.Close()
	if got := badResp.Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("disallowed origin got Access-Control-Allow-Origin = %q", got)
	}

	// Stopping the stack terminates all daemons and removes the temporary directory.
	st.stop()
	if _, err := os.Stat(workDir); !os.IsNotExist(err) {
		t.Errorf("workDir %s still exists after stop: %v", workDir, err)
	}
	for _, raw := range []string{st.endpoints.Accounts, st.endpoints.Cloudsave, st.endpoints.Leaderboard} {
		u, _ := url.Parse(raw)
		if conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", u.Port()), 200*time.Millisecond); err == nil {
			_ = conn.Close()
			t.Errorf("listener %s still accepting connections after stop", raw)
		}
	}
}
