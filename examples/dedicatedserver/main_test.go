//go:build !js

package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
	"github.com/nsgo-dev/nsgo-game/pkg/online/audit"
	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestInitWritesAParsableConfigAndRefusesToReplaceIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.yaml")
	if err := runInit([]string{"-config", path}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := gameserver.ParseConfig(data)
	if err != nil {
		t.Fatalf("init wrote a config serve cannot read: %v\n%s", err, data)
	}
	if cfg.Match.Rate != 60 || cfg.Listen.WebSocket.Addr == "" {
		t.Fatalf("init wrote %+v", cfg)
	}
	if err := runInit([]string{"-config", path}); err == nil {
		t.Fatal("init replaced an existing config without -force")
	}
	if err := runInit([]string{"-config", path, "-force"}); err != nil {
		t.Fatalf("init -force: %v", err)
	}
}

func TestServeStartsOnEveryConfiguredEndpointAndStops(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.yaml")
	if err := runInit([]string{"-config", path}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := gameserver.ParseConfig(data)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Listen.WebSocket.Addr = "127.0.0.1:0"
	cfg.Listen.UDP.Addr = "127.0.0.1:0"
	cfg.Health.Addr = "127.0.0.1:0"
	cfg.Match.Rate = 60

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, cfg, log.New(io.Discard, "", 0)) }()
	time.Sleep(200 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not stop after its context was cancelled")
	}
}

func TestServeDrainsOnSignalAndShortCircuitsOnSecondSignal(t *testing.T) {
	cfg := gameserver.DefaultConfig()
	cfg.Listen.WebSocket.Addr = "127.0.0.1:0"
	cfg.Listen.UDP.Addr = ""
	cfg.Health.Addr = "127.0.0.1:0"
	cfg.Match.Rate = 60

	type addrs struct {
		ws, health string
	}
	readyCh := make(chan addrs, 1)
	refusedCh := make(chan struct{}, 1)

	serveCtx, firstSignal := context.WithCancel(context.Background())
	defer firstSignal()
	drainCtx, secondSignal := context.WithCancel(context.Background())
	defer secondSignal()

	done := make(chan error, 1)
	go func() {
		done <- serveWithOptions(serveCtx, drainCtx, &cfg, serveOptions{
			logger:        log.New(io.Discard, "", 0),
			drainDeadline: 30 * time.Second,
			onListen: func(wsAddr, _, healthAddr string) {
				readyCh <- addrs{ws: wsAddr, health: healthAddr}
			},
			onDrainStep: func(step gameserver.DrainStep, _ time.Duration, _ error) {
				if step == gameserver.DrainStepRefuseSessions {
					refusedCh <- struct{}{}
				}
			},
		})
	}()

	bound := <-readyCh

	// Before shutdown, /readyz is 200 and a player joins a room.
	resp, err := http.Get("http://" + bound.health + "/readyz")
	if err != nil {
		t.Fatalf("GET /readyz: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("initial /readyz = %d, want 200", resp.StatusCode)
	}

	wsURL := "ws://" + bound.ws
	cli, err := netplay.DialWebSocket(wsURL, nil)
	if err != nil {
		t.Fatalf("dial first client: %v", err)
	}
	defer func() { _ = cli.Close() }()

	// Wait until the server loop has admitted the client into a room.
	deadline := time.Now().Add(2 * time.Second)
	for {
		resp, err := http.Get("http://" + bound.health + "/metrics")
		if err != nil {
			t.Fatalf("GET /metrics: %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if strings.Contains(string(body), "nsgo_server_rooms 1") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("client never seated in room; metrics:\n%s", body)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// First signal starts the drain: /readyz turns 503, new handshakes are refused with draining, and the active room keeps the server waiting.
	firstSignal()
	select {
	case <-refusedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("drain did not reach refuse sessions step")
	}

	resp, err = http.Get("http://" + bound.health + "/readyz")
	if err != nil {
		t.Fatalf("GET /readyz while draining: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("draining /readyz = %d, want 503", resp.StatusCode)
	}

	if _, err := netplay.DialWebSocket(wsURL, nil); err == nil {
		t.Fatal("new client dialed successfully during drain")
	} else {
		var rej *netplay.RejectError
		if !errors.As(err, &rej) || rej.Code != netplay.RejectMaintenance || rej.Reason != "draining" {
			t.Fatalf("new client err = %v, want RejectMaintenance(draining)", err)
		}
	}

	// Second signal short-circuits the 30s room wait and kicks the remaining peer with "shutdown".
	secondSignal()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serveWithOptions: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("second signal did not short-circuit drain")
	}

	waitDeadline := time.Now().Add(2 * time.Second)
	for cli.State() != netplay.ConnDisconnected && time.Now().Before(waitDeadline) {
		time.Sleep(5 * time.Millisecond)
	}
	var kick *netplay.KickError
	if err := cli.Err(); !errors.As(err, &kick) || kick.Reason != "shutdown" || !errors.Is(err, netplay.ErrKicked) {
		t.Fatalf("existing client Err = %v (state=%s), want KickError(shutdown)", err, cli.State())
	}
}

func TestServeWithAdminListenerRunsBuiltInCommandsAndDrain(t *testing.T) {
	dir := t.TempDir()
	password := "correct-horse-battery-staple"
	hash, err := admin.HashPassword(password, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	opsYAML := "version: 1\noperators:\n  - id: ops\n    role: operator\n    password: " + hash + "\n"
	if err := os.WriteFile(filepath.Join(dir, "operators.yaml"), []byte(opsYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := gameserver.DefaultConfig()
	cfg.Listen.WebSocket.Addr = "127.0.0.1:0"
	cfg.Listen.UDP.Addr = ""
	cfg.Health.Addr = ""
	cfg.Admin = &admin.Config{
		Addr:      "127.0.0.1:0",
		Operators: "operators.yaml",
		Audit:     "audit",
	}

	adminReady := make(chan string, 1)
	wsReady := make(chan string, 1)
	serveCtx, cancelServe := context.WithCancel(context.Background())
	defer cancelServe()
	drainCtx, cancelDrain := context.WithCancel(context.Background())
	defer cancelDrain()

	done := make(chan error, 1)
	go func() {
		done <- serveWithOptions(serveCtx, drainCtx, &cfg, serveOptions{
			logger:        log.New(io.Discard, "", 0),
			configBase:    dir,
			drainDeadline: 2 * time.Second,
			onListen: func(wsAddr, _, _ string) {
				wsReady <- wsAddr
			},
			onAdminListen: func(adminAddr string) {
				adminReady <- adminAddr
			},
		})
	}()

	wsAddr := <-wsReady
	adminAddr := <-adminReady
	baseURL := "http://" + adminAddr

	// Connect one player so rooms/broadcast/kick have a live target.
	cli, err := netplay.DialWebSocket("ws://"+wsAddr, nil)
	if err != nil {
		t.Fatalf("dial client: %v", err)
	}
	defer func() { _ = cli.Close() }()

	// Sign in as operator.
	resp, err := http.Post(baseURL+admin.SessionPath, "application/json", strings.NewReader(`{"operator":"ops","password":"`+password+`"}`))
	if err != nil {
		t.Fatalf("sign in: %v", err)
	}
	var session struct {
		CSRF string `json:"csrf"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&session); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(resp.Cookies()) == 0 {
		t.Fatalf("sign in status=%d cookies=%d", resp.StatusCode, len(resp.Cookies()))
	}
	cookie := resp.Cookies()[0]

	runCmd := func(body string) (int, map[string]any) {
		req, _ := http.NewRequest(http.MethodPost, baseURL+admin.RunPath, strings.NewReader(body))
		req.Header.Set("Origin", baseURL)
		req.Header.Set(admin.CSRFHeader, session.CSRF)
		req.AddCookie(cookie)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Body.Close() }()
		var out map[string]any
		_ = json.NewDecoder(r.Body).Decode(&out)
		return r.StatusCode, out
	}

	// Wait until the client is seated in a room and listed by `rooms`.
	deadline := time.Now().Add(2 * time.Second)
	for {
		code, out := runCmd(`{"command":"rooms"}`)
		if code == http.StatusOK && strings.Contains(out["output"].(string), "members=1/") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("rooms never reported connected peer: code=%d out=%v", code, out)
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Run `drain` over HTTP, then short-circuit wait via cancelDrain so the server exits promptly.
	if code, out := runCmd(`{"command":"drain"}`); code != http.StatusOK || out["output"] != "drain started" {
		t.Fatalf("drain command = (%d, %v)", code, out)
	}
	cancelDrain()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serveWithOptions: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not stop after drain command")
	}

	// Verify the admin listener flushed shutdown audit records before returning.
	page, err := audit.Read(filepath.Join(dir, "audit"), audit.Query{Action: admin.ActionCommandRun})
	if err != nil {
		t.Fatalf("audit.Read: %v", err)
	}
	var sawDrain bool
	for _, rec := range page.Records {
		if rec.Actor == "op:ops" && rec.Subject == "command:drain" {
			sawDrain = true
			break
		}
	}
	if !sawDrain {
		t.Fatalf("flushed audit log missing command:drain record: %+v", page.Records)
	}
}
