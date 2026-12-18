//go:build !js && !wasip1

package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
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

// TestServeAdminListener checks that the admin routes exist only on the admin listener the configuration's admin block describes, and that an operator token for the admin audience works there.
func TestServeAdminListener(t *testing.T) {
	dir := t.TempDir()
	cfgPath, ksPath := filepath.Join(dir, "cloudsave.yaml"), filepath.Join(dir, "keys.yaml")
	adminAddr := freeAddr(t)
	cfg := "version: 1\naudience: cloudsave\nmaxSlotBytes: 1024\nmaxSlots: 4\nkeepVersions: 2\nadmin:\n  addr: " + adminAddr + "\n  operators: operators.yaml\n  audit: audit\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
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
	tok, _, err := signer.IssueFor("op:ci", authtoken.AdminAudience)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	addrc := make(chan string, 1)
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"serve", "-config", cfgPath, "-keyset", ksPath, "-sqlite", filepath.Join(dir, "saves.db"), "-addr", "127.0.0.1:0"}, io.Discard, func(a string) { addrc <- a })
	}()
	var addr string
	select {
	case addr = <-addrc:
	case err := <-done:
		t.Fatalf("serve stopped: %v", err)
	}
	get := func(base, path, bearer string) int {
		req, _ := http.NewRequest(http.MethodGet, "http://"+base+path, nil)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if code := get(addr, admin.WhoamiPath, tok); code != http.StatusNotFound {
		t.Errorf("whoami on the player listener = %d", code)
	}
	if code := get(adminAddr, admin.WhoamiPath, ""); code != http.StatusUnauthorized {
		t.Errorf("whoami without a token = %d", code)
	}
	if code := get(adminAddr, admin.WhoamiPath, tok); code != http.StatusOK {
		t.Errorf("whoami with an operator token = %d", code)
	}
	// The cloud save operator routes are on the admin listener only, and a viewer may read statistics but not payloads.
	const stats, payload = "/admin/v1/cloudsave/stats", "/admin/v1/cloudsave/accounts/p1/slots/main/versions/1"
	if code := get(addr, stats, tok); code != http.StatusNotFound {
		t.Errorf("cloud save stats on the player listener = %d", code)
	}
	if code := get(adminAddr, stats, tok); code != http.StatusOK {
		t.Errorf("cloud save stats for a viewer = %d", code)
	}
	if code := get(adminAddr, payload, tok); code != http.StatusForbidden {
		t.Errorf("payload for a viewer = %d", code)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("serve after shutdown = %v", err)
	}

	// The same address for both listeners is refused.
	cfg = strings.Replace(cfg, "addr: "+adminAddr, "addr: 127.0.0.1:0", 1)
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	err = run(context.Background(), []string{"serve", "-config", cfgPath, "-keyset", ksPath, "-sqlite", filepath.Join(dir, "saves.db"), "-addr", "127.0.0.1:0"}, io.Discard, nil)
	if err == nil || !strings.Contains(err.Error(), "admin.addr") {
		t.Errorf("shared address: %v", err)
	}
}

// TestServeWithoutAdminBlockHasNoAdminRoutes checks that the player listener answers no admin route.
func TestServeWithoutAdminBlockHasNoAdminRoutes(t *testing.T) {
	dir := t.TempDir()
	cfgPath, ksPath := filepath.Join(dir, "cloudsave.yaml"), filepath.Join(dir, "keys.yaml")
	if err := run(context.Background(), []string{"init", "-config", cfgPath}, io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	key, _ := authtoken.GenerateKey(nil)
	signer, _ := authtoken.NewSigner(key, "https://accounts.example.com", "game", time.Minute)
	ks, _ := signer.KeySet().Marshal()
	if err := os.WriteFile(ksPath, ks, 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	addrc := make(chan string, 1)
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"serve", "-config", cfgPath, "-keyset", ksPath, "-sqlite", filepath.Join(dir, "saves.db"), "-addr", "127.0.0.1:0"}, io.Discard, func(a string) { addrc <- a })
	}()
	addr := <-addrc
	for _, p := range []string{admin.WhoamiPath, admin.SessionPath, admin.AuditPath} {
		resp, err := http.Get("http://" + addr + p)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s = %d", p, resp.StatusCode)
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
