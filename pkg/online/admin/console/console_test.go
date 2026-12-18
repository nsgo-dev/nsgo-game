package console_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin/console"
	"github.com/nsgo-dev/nsgo-game/pkg/online/audit"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/sizecheck"
)

func serve(t *testing.T, h http.Handler, method, target string, header map[string]string) *http.Response {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Result()
}

func body(t *testing.T, resp *http.Response) []byte {
	t.Helper()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// appConfig is what console.json answers.
type appConfig struct {
	Title    string            `json:"title"`
	Service  string            `json:"service"`
	Services map[string]string `json:"services"`
}

// wasmName returns the name of the build's WebAssembly module as nsgo.json gives it.
func wasmName(t *testing.T, h http.Handler) string {
	t.Helper()
	var app struct {
		Wasm string `json:"wasm"`
	}
	resp := serve(t, h, "GET", "/admin/nsgo.json", nil)
	if err := json.Unmarshal(body(t, resp), &app); err != nil || app.Wasm == "" {
		t.Fatalf("nsgo.json: %v %+v", err, app)
	}
	return app.Wasm
}

func TestHandlerServesTheBuild(t *testing.T) {
	h, err := console.Handler(console.Options{Service: console.ServiceAccounts})
	if err != nil {
		t.Fatal(err)
	}
	page := serve(t, h, "GET", "/admin/", nil)
	if page.StatusCode != 200 || !strings.HasPrefix(page.Header.Get("Content-Type"), "text/html") || !bytes.Contains(body(t, page), []byte(`<base href="/admin/">`)) {
		t.Fatalf("GET /admin/ = %d %q", page.StatusCode, page.Header.Get("Content-Type"))
	}
	if page.Header.Get("X-Frame-Options") != "DENY" || page.Header.Get("Cache-Control") != "no-cache" || !strings.Contains(page.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Fatalf("page headers = %v", page.Header)
	}
	// The page loads no inline script, so a script-src without 'unsafe-inline' holds.
	for _, tag := range regexp.MustCompile(`<script[^>]*>`).FindAll(body(t, serve(t, h, "GET", "/admin/", nil)), -1) {
		if !bytes.Contains(tag, []byte(" src=")) {
			t.Fatalf("the page has an inline script %s, which its Content-Security-Policy refuses", tag)
		}
	}
	if r := serve(t, h, "GET", "/admin", nil); r.StatusCode != http.StatusPermanentRedirect || r.Header.Get("Location") != "/admin/" {
		t.Fatalf("GET /admin = %d %q", r.StatusCode, r.Header.Get("Location"))
	}

	wasm := wasmName(t, h)
	gz := serve(t, h, "GET", "/admin/"+wasm, map[string]string{"Accept-Encoding": "gzip, br"})
	zipped := body(t, gz)
	if gz.StatusCode != 200 || gz.Header.Get("Content-Encoding") != "gzip" || gz.Header.Get("Content-Type") != "application/wasm" || !strings.Contains(gz.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("GET %s = %d %v", wasm, gz.StatusCode, gz.Header)
	}
	zr, err := gzip.NewReader(bytes.NewReader(zipped))
	if err != nil {
		t.Fatal(err)
	}
	unzipped, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	plain := serve(t, h, "GET", "/admin/"+wasm, nil)
	raw := body(t, plain)
	if plain.Header.Get("Content-Encoding") != "" || !bytes.Equal(raw, unzipped) || !bytes.HasPrefix(raw, []byte("\x00asm")) {
		t.Fatalf("GET %s without gzip = %v, %d bytes", wasm, plain.Header, len(raw))
	}
	if r := serve(t, h, "GET", "/admin/"+wasm, map[string]string{"Accept-Encoding": "gzip;q=0"}); r.Header.Get("Content-Encoding") != "" {
		t.Fatalf("gzip;q=0 got %q", r.Header.Get("Content-Encoding"))
	}

	for _, target := range []string{"/admin/missing.js", "/admin/" + wasm + ".gz", "/admin/../go.mod", "/admin/nsgo.json/x", "/other/"} {
		if r := serve(t, h, "GET", target, nil); r.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", target, r.StatusCode)
		}
	}
	if r := serve(t, h, "POST", "/admin/", nil); r.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST /admin/ = %d, want 405", r.StatusCode)
	}
	if r := serve(t, h, "HEAD", "/admin/", nil); r.StatusCode != 200 || len(body(t, r)) != 0 {
		t.Errorf("HEAD /admin/ = %d", r.StatusCode)
	}
}

func TestHandlerConfig(t *testing.T) {
	cases := []struct {
		name string
		o    console.Options
		want appConfig
	}{
		{"alone", console.Options{Service: console.ServiceCloudsave}, appConfig{Service: "cloudsave", Services: map[string]string{"cloudsave": ""}}},
		{"no service", console.Options{}, appConfig{Services: map[string]string{}}},
		{"split", console.Options{Service: console.ServiceAccounts, Config: &console.Config{Version: 1, Title: "Star Catcher", Services: console.Services{
			Accounts: "https://admin-accounts.example.com", Leaderboard: "https://admin-leaderboard.example.com",
		}}}, appConfig{Title: "Star Catcher", Service: "accounts", Services: map[string]string{"accounts": "", "leaderboard": "https://admin-leaderboard.example.com"}}},
	}
	for _, c := range cases {
		h, err := console.Handler(c.o)
		if err != nil {
			t.Fatal(err)
		}
		resp := serve(t, h, "GET", console.ConfigPath, nil)
		var got appConfig
		if err := json.Unmarshal(body(t, resp), &got); err != nil {
			t.Fatal(err)
		}
		if got.Title != c.want.Title || got.Service != c.want.Service || len(got.Services) != len(c.want.Services) || resp.Header.Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: console.json = %+v, want %+v", c.name, got, c.want)
		}
		for k, v := range c.want.Services {
			if got.Services[k] != v {
				t.Errorf("%s: services[%s] = %q, want %q", c.name, k, got.Services[k], v)
			}
		}
	}
	if _, err := console.Handler(console.Options{Config: &console.Config{Version: 1, Services: console.Services{Server: "https://x.example.com/path"}}}); err == nil {
		t.Error("Handler took a service origin with a path")
	}
}

func TestParseRefusals(t *testing.T) {
	for _, c := range []struct {
		name, doc, field string
		line             int
	}{
		{"unknown service", "version: 1\nservices:\n  chat: https://chat.example.com\n", "", 3},
		{"path", "version: 1\nservices:\n  accounts: https://admin.example.com/admin\n", "services.accounts", 0},
		{"scheme", "version: 1\nservices:\n  cloudsave: ftp://admin.example.com\n", "services.cloudsave", 0},
		{"title", "version: 1\ntitle: \"bad\\ttitle\"\n", "title", 0},
		{"version", "version: 2\n", "version", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := console.Parse([]byte(c.doc))
			if c.field == "" {
				loaderrtest.Expect(t, err, "", c.line)
				return
			}
			loaderrtest.ExpectField(t, err, "", []byte(c.doc), c.field)
		})
	}
}

func TestServeLoadsConsoleYAML(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "console.yaml")
	if err := os.WriteFile(path, []byte("version: 1\ntitle: Ops\nservices:\n  server: https://admin-server.example.com\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h, err := console.Serve(path, "leaderboard")
	if err != nil {
		t.Fatal(err)
	}
	var got appConfig
	if err := json.Unmarshal(body(t, serve(t, h, "GET", console.ConfigPath, nil)), &got); err != nil {
		t.Fatal(err)
	}
	if got.Title != "Ops" || got.Service != "leaderboard" || got.Services["server"] != "https://admin-server.example.com" || got.Services["leaderboard"] != "" {
		t.Fatalf("console.json = %+v", got)
	}
	if err := os.WriteFile(path, []byte("version: 1\nservices:\n  server: nope\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = console.Serve(path, "leaderboard")
	loaderrtest.ExpectField(t, err, path, []byte("version: 1\nservices:\n  server: nope\n"), "services.server")
}

// TestAdminListenerServesTheConsole checks that the console is served by an admin listener only: at /admin/ beside the admin API, never under /admin/v1/ and not at all without Options.Console.
func TestAdminListenerServesTheConsole(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "operators.yaml"), []byte("version: 1\noperators: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := admin.Config{Addr: "127.0.0.1:0", Operators: "operators.yaml", Audit: "audit"}
	l, err := admin.Listen(context.Background(), cfg, dir, admin.ListenOptions{Service: "accounts", Console: console.Serve})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Shutdown(context.Background()) })
	get := func(path string) (int, string) {
		resp, err := http.Get("http://" + l.Addr() + path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		return resp.StatusCode, resp.Header.Get("Content-Type")
	}
	if code, ctype := get("/admin/"); code != 200 || !strings.HasPrefix(ctype, "text/html") {
		t.Fatalf("GET /admin/ = %d %s", code, ctype)
	}
	if code, _ := get("/admin/v1/whoami"); code != http.StatusUnauthorized {
		t.Fatalf("GET /admin/v1/whoami = %d, want 401", code)
	}
	if code, _ := get("/admin/v1/index.html"); code != http.StatusNotFound {
		t.Fatalf("GET /admin/v1/index.html = %d, want 404", code)
	}
	if code, _ := get("/"); code != http.StatusNotFound {
		t.Fatalf("GET / = %d, want 404", code)
	}

	// Without a console the listener serves none, and a console field it cannot honor is refused.
	w, err := audit.Open(audit.Options{Dir: filepath.Join(dir, "audit2")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	ops, err := admin.ParseOperators([]byte("version: 1\noperators: []\n"))
	if err != nil {
		t.Fatal(err)
	}
	srv, err := admin.New(admin.Options{Operators: ops, Audit: w})
	if err != nil {
		t.Fatal(err)
	}
	if r := serve(t, srv, "GET", "/admin/", nil); r.StatusCode != http.StatusNotFound {
		t.Fatalf("GET /admin/ without a console = %d, want 404", r.StatusCode)
	}
	cfg.Console = "console.yaml"
	if _, err := admin.Listen(context.Background(), cfg, dir, admin.ListenOptions{Service: "accounts"}); err == nil {
		t.Fatal("Listen took a console field with no console to serve")
	}
}

// TestBuildWithinBudget holds the console's WebAssembly module, the bulk of what a browser downloads, to tools/benchmarks/admin-console-budget.json, and logs what a first load transfers.
func TestBuildWithinBudget(t *testing.T) {
	budget, err := sizecheck.LoadBudget(filepath.Join("..", "..", "..", "..", "tools", "benchmarks", "admin-console-budget.json"))
	if err != nil {
		t.Fatal(err)
	}
	files, err := console.Files()
	if err != nil {
		t.Fatal(err)
	}
	var wasm []byte
	var transfer int64
	for name, size := range files {
		transfer += size
		if !strings.HasSuffix(name, ".wasm.gz") {
			continue
		}
		f, err := console.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		zr, err := gzip.NewReader(f)
		if err != nil {
			t.Fatal(err)
		}
		if wasm, err = io.ReadAll(zr); err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
	}
	if wasm == nil {
		t.Fatal("the build embeds no gzipped WebAssembly module")
	}
	m, err := sizecheck.MeasureWasm(wasm)
	if err != nil {
		t.Fatal(err)
	}
	rep := sizecheck.EvaluateBudget(budget, m)
	t.Logf("console: %d bytes of WebAssembly, %d gzipped; %d bytes embedded in all", m.RawBytes, m.GzipBytes, transfer)
	if !rep.Passed() {
		t.Fatal(sizecheck.FormatBudgetReport(rep))
	}
}

func TestContentSecurityPolicyListsTheConfiguredOrigins(t *testing.T) {
	h, err := console.Handler(console.Options{Service: console.ServiceAccounts, Config: &console.Config{Version: console.Version, Services: console.Services{Cloudsave: "https://admin-cloudsave.example.com", Leaderboard: "https://admin-leaderboard.example.com"}}})
	if err != nil {
		t.Fatal(err)
	}
	csp := serve(t, h, "GET", "/admin/", nil).Header.Get("Content-Security-Policy")
	for _, want := range []string{
		"default-src 'self'",
		"script-src 'self' 'wasm-unsafe-eval';",
		"connect-src 'self' https://admin-cloudsave.example.com https://admin-leaderboard.example.com;",
		"frame-ancestors 'none'",
		"form-action 'none'",
	} {
		if !strings.Contains(csp, want) {
			t.Errorf("Content-Security-Policy %q lacks %q", csp, want)
		}
	}
	// Without console.yaml the page connects to its own origin only.
	h, err = console.Handler(console.Options{Service: console.ServiceAccounts})
	if err != nil {
		t.Fatal(err)
	}
	if csp := serve(t, h, "GET", "/admin/", nil).Header.Get("Content-Security-Policy"); !strings.Contains(csp, "connect-src 'self';") {
		t.Errorf("Content-Security-Policy without console.yaml = %q", csp)
	}
}
