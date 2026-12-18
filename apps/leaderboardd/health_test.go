//go:build !js && !wasip1

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost"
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
		runErr = run(ctx, args, io.Discard, pw)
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
		case "leaderboardd: serving metrics":
			s.metrics = line.Addr
		case "leaderboardd: serving":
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

// setUp writes the starter configuration, with extra appended, and a key set, and returns serve's arguments up to the store flag, the score directory and a token issuer.
func setUp(t *testing.T, extra string) ([]string, string, func(account string) string) {
	t.Helper()
	dir := t.TempDir()
	cfgPath, ksPath := filepath.Join(dir, "leaderboards.yaml"), filepath.Join(dir, "keys.yaml")
	if err := run(context.Background(), []string{"init", "-config", cfgPath}, io.Discard, io.Discard); err != nil {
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
	signer, err := authtoken.NewSigner(key, "https://accounts.example.com", "my-game", time.Minute)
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
	issue := func(account string) string {
		tok, _, err := signer.IssueFor(account, selfhost.DefaultAudience)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	return []string{"serve", "-config", cfgPath, "-keyset", ksPath, "-addr", "127.0.0.1:0"}, filepath.Join(dir, "scores"), issue
}

func TestServeExportsHealthAndMetrics(t *testing.T) {
	for _, store := range []string{"data", "sqlite"} {
		t.Run(store, func(t *testing.T) {
			args, scores, issue := setUp(t, "metrics: 127.0.0.1:0\n")
			if store == "data" {
				args = append(args, "-data", scores)
			} else {
				args = append(args, "-sqlite", scores+".db")
			}
			s := startServe(t, args)
			if s.metrics == "" {
				t.Fatal("serve logged no metrics listener")
			}
			for i, account := range []string{"acct-1", "acct-2"} {
				if code, body := call(t, http.MethodPost, "http://"+s.addr+"/v1/boards/high-score/scores", issue(account), `{"score":`+strconv.Itoa(100*(i+1))+`}`); code != http.StatusOK {
					t.Fatalf("submit = %d %s", code, body)
				}
			}
			if code, _ := call(t, http.MethodGet, "http://"+s.addr+"/v1/boards/missing/top", issue("acct-1"), ""); code != http.StatusNotFound {
				t.Fatalf("top of a missing board = %d", code)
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
				`nsgo_http_requests_total{route="POST /v1/boards/{board}/scores",code="200"} 2`,
				`nsgo_http_requests_total{route="GET /v1/boards/{board}/top",code="404"} 1`,
				`nsgo_http_request_duration_seconds_count{route="POST /v1/boards/{board}/scores"} 2`,
				`nsgo_leaderboard_entries{board="high-score"} 2`,
			} {
				if !strings.Contains(body, line+"\n") {
					t.Errorf("/metrics is missing %q:\n%s", line, body)
				}
			}
			if strings.Contains(body, "nsgo_audit_dropped_total") {
				t.Errorf("/metrics unexpectedly exported nsgo_audit_dropped_total without admin:\n%s", body)
			}
		})
	}
}

func TestServeAdminExportsAuditDroppedMetric(t *testing.T) {
	dir := t.TempDir()
	cfgPath, ksPath := filepath.Join(dir, "leaderboards.yaml"), filepath.Join(dir, "keys.yaml")
	if err := run(context.Background(), []string{"init", "-config", cfgPath}, io.Discard, io.Discard); err != nil {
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
	signer, err := authtoken.NewSigner(key, "https://accounts.example.com", "my-game", time.Minute)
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
	s := startServe(t, []string{"serve", "-config", cfgPath, "-keyset", ksPath, "-sqlite", filepath.Join(dir, "scores.db"), "-addr", "127.0.0.1:0"})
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
	args, scores, _ := setUp(t, "")
	s := startServe(t, append(args, "-data", scores))
	if s.metrics != "" {
		t.Fatalf("serve started a metrics listener at %s without metrics in the configuration", s.metrics)
	}
	for _, p := range []string{"/healthz", "/readyz", "/metrics"} {
		if code, _ := call(t, http.MethodGet, "http://"+s.addr+p, "", ""); code != http.StatusNotFound {
			t.Errorf("GET %s on the player listener = %d", p, code)
		}
	}
}

func TestDirReadyFollowsTheScoreDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "scores")
	ready := dirReady(dir)
	if err := ready(context.Background()); err == nil {
		t.Fatal("ready before the directory exists")
	}
	if err := os.WriteFile(dir, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ready(context.Background()); err == nil {
		t.Fatal("ready with a file in the directory's place")
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ready(context.Background()); err != nil {
		t.Fatalf("not ready with the directory there: %v", err)
	}
}
