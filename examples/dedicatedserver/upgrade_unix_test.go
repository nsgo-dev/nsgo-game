//go:build unix

package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

const (
	envDedicatedHelperConfig = "NSGO_DEDICATED_HELPER_CONFIG"
	envDedicatedHelperPIDDir = "NSGO_DEDICATED_HELPER_PID_DIR"
)

// TestDedicatedServerUpgradeHelper runs dedicatedserver's real runServeCommand
// (including SIGUSR2 handling) when invoked by TestServeSIGUSR2UpgradesAndDrainsOldProcess.
func TestDedicatedServerUpgradeHelper(t *testing.T) {
	cfgPath := os.Getenv(envDedicatedHelperConfig)
	if cfgPath == "" {
		return
	}
	if pidDir := os.Getenv(envDedicatedHelperPIDDir); pidDir != "" {
		pid := os.Getpid()
		_ = os.WriteFile(filepath.Join(pidDir, fmt.Sprintf("pid-%d", pid)), []byte(strconv.Itoa(pid)), 0o644)
	}
	if err := runServeCommand([]string{"-config", cfgPath}); err != nil {
		fmt.Fprintf(os.Stderr, "runServeCommand: %v\n", err)
		os.Exit(1)
	}
	os.Exit(0)
}

func freeTCPAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func TestServeSIGUSR2UpgradesAndDrainsOldProcess(t *testing.T) {
	dir := t.TempDir()
	pidDir := filepath.Join(dir, "pids")
	if err := os.MkdirAll(pidDir, 0o755); err != nil {
		t.Fatal(err)
	}

	wsAddr := freeTCPAddr(t)
	healthAddr := freeTCPAddr(t)

	cfg := gameserver.DefaultConfig()
	cfg.Listen.WebSocket.Addr = wsAddr
	cfg.Listen.UDP.Addr = ""
	cfg.Health.Addr = healthAddr
	cfg.Match.Rate = 60
	cfgBytes, err := cfg.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "server.yaml")
	if err := os.WriteFile(cfgPath, cfgBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestDedicatedServerUpgradeHelper$")
	cmd.Env = append(os.Environ(),
		envDedicatedHelperConfig+"="+cfgPath,
		envDedicatedHelperPIDDir+"="+pidDir,
	)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start parent dedicatedserver: %v", err)
	}
	parentPID := cmd.Process.Pid
	parentDone := make(chan error, 1)
	go func() { parentDone <- cmd.Wait() }()

	// Track any child PIDs so we always clean them up if the test fails early.
	cleanupChildren := func() {
		entries, _ := os.ReadDir(pidDir)
		for _, e := range entries {
			data, err := os.ReadFile(filepath.Join(pidDir, e.Name()))
			if err != nil {
				continue
			}
			pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
			if err != nil || pid == parentPID {
				continue
			}
			_ = syscall.Kill(pid, syscall.SIGTERM)
			time.Sleep(20 * time.Millisecond)
			_ = syscall.Kill(pid, syscall.SIGTERM)
		}
	}
	defer func() {
		cleanupChildren()
		_ = cmd.Process.Kill()
	}()

	// Wait for parent /readyz == 200.
	readyDeadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := http.Get("http://" + healthAddr + "/readyz")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		if time.Now().After(readyDeadline) {
			t.Fatal("parent dedicatedserver never became ready")
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Connect an existing player to the parent and wait for it to enter a room.
	wsURL := "ws://" + wsAddr
	oldCli, err := netplay.DialWebSocket(wsURL, nil)
	if err != nil {
		t.Fatalf("dial old client: %v", err)
	}
	defer func() { _ = oldCli.Close() }()

	seatDeadline := time.Now().Add(3 * time.Second)
	for {
		resp, err := http.Get("http://" + healthAddr + "/metrics")
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if strings.Contains(string(body), "nsgo_server_rooms 1") {
				break
			}
		}
		if time.Now().After(seatDeadline) {
			t.Fatal("old client never seated in room on parent")
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Send SIGUSR2 to the parent process to trigger zero-downtime upgrade.
	if err := syscall.Kill(parentPID, syscall.SIGUSR2); err != nil {
		t.Fatalf("SIGUSR2 parent: %v", err)
	}

	// Wait until the child process has started and written its PID file.
	var childPID int
	childDeadline := time.Now().Add(5 * time.Second)
	for childPID == 0 {
		entries, _ := os.ReadDir(pidDir)
		for _, e := range entries {
			data, err := os.ReadFile(filepath.Join(pidDir, e.Name()))
			if err != nil {
				continue
			}
			pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
			if err == nil && pid != parentPID {
				childPID = pid
				break
			}
		}
		if childPID == 0 {
			if time.Now().After(childDeadline) {
				t.Fatal("replacement process never started after SIGUSR2")
			}
			time.Sleep(15 * time.Millisecond)
		}
	}

	// Wait until the child owns the inherited health endpoint (0 rooms initially).
	childReadyDeadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := http.Get("http://" + healthAddr + "/metrics")
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK && strings.Contains(string(body), "nsgo_server_rooms 0") {
				break
			}
		}
		if time.Now().After(childReadyDeadline) {
			t.Fatal("replacement process did not take over health endpoint")
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Old client must STILL be connected to the draining parent, and parent must still be alive.
	if oldCli.State() != netplay.ConnOpen {
		t.Fatalf("old client state = %s, want ConnOpen while draining", oldCli.State())
	}
	if err := oldCli.Send(1, netplay.ChannelReliableOrdered, []byte("still-in-match")); err != nil {
		t.Fatalf("old client send while draining: %v", err)
	}
	select {
	case err := <-parentDone:
		t.Fatalf("parent exited while old client room was still active: %v", err)
	case <-time.After(50 * time.Millisecond):
	}

	// A new client connects on the exact same address and lands on the replacement process.
	newCli, err := netplay.DialWebSocket(wsURL, nil)
	if err != nil {
		t.Fatalf("new client dial after SIGUSR2 failed: %v", err)
	}
	defer func() { _ = newCli.Close() }()

	newSeatDeadline := time.Now().Add(3 * time.Second)
	for {
		resp, err := http.Get("http://" + healthAddr + "/metrics")
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if strings.Contains(string(body), "nsgo_server_rooms 1") {
				break
			}
		}
		if time.Now().After(newSeatDeadline) {
			t.Fatal("new client never seated on replacement process")
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Disconnect the old client; its room empties and the parent must exit cleanly with status 0.
	if err := oldCli.Close(); err != nil {
		t.Fatalf("oldCli.Close: %v", err)
	}
	select {
	case err := <-parentDone:
		if err != nil {
			t.Fatalf("parent exited with error after room drained: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("parent did not exit after its room emptied")
	}

	// Replacement process is still serving newCli after parent exited.
	if newCli.State() != netplay.ConnOpen {
		t.Fatalf("new client state after parent exit = %s, want ConnOpen", newCli.State())
	}
	_ = newCli.Close()

	// Stop the replacement process cleanly.
	_ = syscall.Kill(childPID, syscall.SIGTERM)
}

func TestServeUpgradeFailureKeepsServing(t *testing.T) {
	cfg := gameserver.DefaultConfig()
	cfg.Listen.WebSocket.Addr = "127.0.0.1:0"
	cfg.Listen.UDP.Addr = ""
	cfg.Health.Addr = "127.0.0.1:0"
	cfg.Match.Rate = 60

	type addrs struct{ ws, health string }
	readyCh := make(chan addrs, 1)
	upgradeCh := make(chan struct{}, 1)
	upgradeErrCh := make(chan error, 1)

	serveCtx, cancelServe := context.WithCancel(context.Background())
	defer cancelServe()
	drainCtx, cancelDrain := context.WithCancel(context.Background())
	defer cancelDrain()

	done := make(chan error, 1)
	go func() {
		done <- serveWithOptions(serveCtx, drainCtx, &cfg, serveOptions{
			logger:            log.New(io.Discard, "", 0),
			drainDeadline:     2 * time.Second,
			upgradeCh:         upgradeCh,
			upgradeTimeout:    2 * time.Second,
			upgradeExecutable: filepath.Join(t.TempDir(), "does-not-exist"),
			onListen: func(wsAddr, _, healthAddr string) {
				readyCh <- addrs{ws: wsAddr, health: healthAddr}
			},
			onUpgradeResult: func(err error) {
				upgradeErrCh <- err
			},
		})
	}()

	bound := <-readyCh

	// Trigger a failing upgrade; server must report error and keep serving.
	upgradeCh <- struct{}{}
	select {
	case err := <-upgradeErrCh:
		if err == nil {
			t.Fatal("upgrade succeeded for nonexistent binary")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for upgrade result")
	}

	resp, err := http.Get("http://" + bound.health + "/readyz")
	if err != nil {
		t.Fatalf("GET /readyz after failed upgrade: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/readyz after failed upgrade = %d, want 200", resp.StatusCode)
	}

	cli, err := netplay.DialWebSocket("ws://"+bound.ws, nil)
	if err != nil {
		t.Fatalf("new client after failed upgrade: %v", err)
	}
	_ = cli.Close()

	cancelServe()
	cancelDrain()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serveWithOptions: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serveWithOptions did not stop")
	}
}
