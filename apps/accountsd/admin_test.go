//go:build !js && !wasip1

package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
)

func TestAdminTokenIsForTheAdminAudience(t *testing.T) {
	dir := t.TempDir()
	cfg, key, keys := filepath.Join(dir, "accounts.yaml"), filepath.Join(dir, "key.pem"), filepath.Join(dir, "keys.yaml")
	ctx := context.Background()
	if err := run(ctx, []string{"init", "-config", cfg, "-issuer", "https://accounts.example.com", "-audience", "my-game"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := run(ctx, []string{"genkey", "-config", cfg, "-key", key, "-keyset", keys}, io.Discard); err != nil {
		t.Fatal(err)
	}
	ops := filepath.Join(dir, "operators.yaml")
	if err := os.WriteFile(ops, []byte("version: 1\noperators:\n  - id: ci\n    role: viewer\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Without an admin block, the operator is checked against -operators, which is then required.
	if err := runAdminToken([]string{"-config", cfg, "-key", key, "-operator", "ci"}, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "-operators") {
		t.Errorf("no admin block and no -operators: %v", err)
	}
	if err := runAdminToken([]string{"-config", cfg, "-key", key, "-operators", ops, "-operator", "ghost"}, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "ghost") {
		t.Errorf("-operators without the operator: %v", err)
	}
	var out bytes.Buffer
	if err := runAdminToken([]string{"-config", cfg, "-key", key, "-operators", ops, "-operator", "ci", "-ttl", "2h"}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(keys)
	if err != nil {
		t.Fatal(err)
	}
	ks, err := authtoken.ParseKeySet(data)
	if err != nil {
		t.Fatal(err)
	}
	tok := strings.TrimSpace(out.String())
	v, err := authtoken.NewVerifierFor(ks, authtoken.AdminAudience)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := v.Verify(tok)
	if err != nil || claims.Subject != "op:ci" || claims.Expires.Sub(claims.IssuedAt).Hours() != 2 {
		t.Fatalf("claims %+v, %v", claims, err)
	}
	game, err := authtoken.NewVerifier(ks)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := game.Verify(tok); err == nil {
		t.Error("a game server accepted an operator token")
	}

	for _, args := range [][]string{
		{"-config", cfg, "-key", key},
		{"-config", cfg, "-key", key, "-operators", ops, "-operator", "ci", "-ttl", "30s"},
		{"-config", cfg, "-key", key, "-operators", ops, "-operator", "ci", "-ttl", "721h"},
	} {
		if err := runAdminToken(args, io.Discard, io.Discard); err == nil {
			t.Errorf("%v accepted", args)
		}
	}

	// With an admin block, the operator must be in its operators file.
	data, err = os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, "admin:\n  addr: 127.0.0.1:9090\n  operators: operators.yaml\n  audit: audit\n"...)
	if err := os.WriteFile(cfg, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runAdminToken([]string{"-config", cfg, "-key", key, "-operator", "ci"}, io.Discard, io.Discard); err != nil {
		t.Errorf("listed operator: %v", err)
	}
	if err := runAdminToken([]string{"-config", cfg, "-key", key, "-operator", "ghost"}, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "ghost") {
		t.Errorf("unlisted operator: %v", err)
	}
}

// TestServeAdminListenerServesAccountRoutes checks that serve passes the account service's operator routes, its health and the operator console to the admin listener, and that the player listener answers none of them.
func TestServeAdminListenerServesAccountRoutes(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	adminAddr := ln.Addr().String()
	_ = ln.Close()
	args := setUp(t, "admin:\n  addr: "+adminAddr+"\n  operators: operators.yaml\n  audit: audit\n")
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
	var getPath func(base, path string) int
	get := func(base string) int { return getPath(base, "/admin/v1/accounts") }
	getPath = func(base, path string) int {
		req, err := http.NewRequest(http.MethodGet, "http://"+base+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if code := get(adminAddr); code != http.StatusOK {
		t.Errorf("GET /admin/v1/accounts on the admin listener = %d, want 200", code)
	}
	if code := get(s.addr); code != http.StatusNotFound {
		t.Errorf("GET /admin/v1/accounts on the player listener = %d, want 404", code)
	}
	for _, path := range []string{"/admin/", "/admin/console.json", "/admin/v1/health"} {
		if code := getPath(adminAddr, path); code != http.StatusOK {
			t.Errorf("GET %s on the admin listener = %d, want 200", path, code)
		}
		if code := getPath(s.addr, path); code != http.StatusNotFound {
			t.Errorf("GET %s on the player listener = %d, want 404", path, code)
		}
	}
}
