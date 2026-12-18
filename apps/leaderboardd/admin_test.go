//go:build !js && !wasip1

package main

import (
	"errors"
	"io/fs"
	"net"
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

// freeAddr returns a loopback address with a port nothing listens on.
func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

// TestServeAdminLeaderboardRoutes checks that serve adds the leaderboard's operator routes to the admin listener and not the player one, that an operator's deletion and hiding show on the player listener at once, and that each call is in the audit log.
func TestServeAdminLeaderboardRoutes(t *testing.T) {
	dir := t.TempDir()
	cfgPath, ksPath, scores := filepath.Join(dir, "leaderboards.yaml"), filepath.Join(dir, "keys.yaml"), filepath.Join(dir, "scores")
	adminAddr := freeAddr(t)
	cfg := "version: 1\naudience: leaderboard\nboards:\n  - name: high-score\n    order: descending\n    reset: allTime\nadmin:\n  addr: " + adminAddr + "\n  operators: operators.yaml\n  audit: audit\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "operators.yaml"), []byte("version: 1\noperators:\n  - id: mod\n    role: moderator\n"), 0o644); err != nil {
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
	issue := func(subject, audience string) string {
		tok, _, err := signer.IssueFor(subject, audience)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	args := []string{"serve", "-config", cfgPath, "-keyset", ksPath, "-addr", "127.0.0.1:0", "-data", scores}
	s := startServe(t, args)
	for i, account := range []string{"ada", "bob", "cy"} {
		if code, body := call(t, http.MethodPost, "http://"+s.addr+"/v1/boards/high-score/scores", issue(account, selfhost.DefaultAudience), `{"score":`+strconv.Itoa(30-10*i)+`}`); code != http.StatusOK {
			t.Fatalf("submit = %d %s", code, body)
		}
	}
	op := issue("op:mod", authtoken.AdminAudience)
	if code, body := call(t, http.MethodGet, "http://"+s.addr+"/admin/v1/leaderboard/boards", op, ""); code != http.StatusNotFound {
		t.Fatalf("the player listener served an admin route: %d %s", code, body)
	}
	if code, body := call(t, http.MethodDelete, "http://"+adminAddr+"/admin/v1/leaderboard/boards/high-score/entries/ada?period=all", op, ""); code != http.StatusOK {
		t.Fatalf("delete = %d %s", code, body)
	}
	if code, body := call(t, http.MethodPost, "http://"+adminAddr+"/admin/v1/leaderboard/boards/high-score/hide", op, `{"account":"bob"}`); code != http.StatusOK {
		t.Fatalf("hide = %d %s", code, body)
	}
	if code, body := call(t, http.MethodPost, "http://"+adminAddr+"/admin/v1/leaderboard/boards/high-score/reset", op, ""); code != http.StatusForbidden {
		t.Fatalf("reset by a moderator = %d %s", code, body)
	}
	cyTop := func(addr string) string {
		t.Helper()
		code, body := call(t, http.MethodGet, "http://"+addr+"/v1/boards/high-score/top", issue("cy", selfhost.DefaultAudience), "")
		if code != http.StatusOK {
			t.Fatalf("top = %d %s", code, body)
		}
		return body
	}
	if body := cyTop(s.addr); strings.Contains(body, `"ada"`) || strings.Contains(body, `"bob"`) || !strings.Contains(body, `"total":1`) {
		t.Fatalf("cy's top after delete and hide = %s", body)
	}
	// The audit writer appends in the background, so wait for the three records.
	want := []string{`"action":"leaderboard.delete","subject":"board:high-score/ada"`, `"action":"leaderboard.hide","subject":"board:high-score/bob"`, `"action":"admin.denied"`}
	var log string
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		log = readAudit(t, filepath.Join(dir, "audit"))
		if containsAll(log, want) {
			return
		}
	}
	t.Fatalf("the audit log lacks one of %q:\n%s", want, log)
}

// readAudit returns the contents of every file in the audit directory, which may not exist yet.
func readAudit(t *testing.T, dir string) string {
	t.Helper()
	files, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err != nil {
			t.Fatal(err)
		}
		b.Write(data)
	}
	return b.String()
}

func containsAll(s string, subs []string) bool {
	for _, sub := range subs {
		if !strings.Contains(s, sub) {
			return false
		}
	}
	return true
}
