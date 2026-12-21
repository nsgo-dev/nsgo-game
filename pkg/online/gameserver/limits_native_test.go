//go:build !js

package gameserver_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/audit"
	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestGuardOnViolationEmitsBeforeHostDrainResetAndAuditsJSONL(t *testing.T) {
	dir := t.TempDir()
	aw, err := audit.Open(audit.Options{Dir: dir})
	if err != nil {
		t.Fatalf("audit.Open: %v", err)
	}

	var mu sync.Mutex
	var events []gameserver.ViolationEvent
	var statsDuringCallback gameserver.PeerStats

	g := gameserver.NewGuard(gameserver.Limits{
		MaxMessageSize: 8,
	}, gameserver.LimitDisconnect)
	auditHook := gameserver.ViolationAuditLogger(aw, func(p netplay.PeerID) string {
		return "acct-bad-peer"
	})
	g.OnViolation = func(ev gameserver.ViolationEvent) {
		mu.Lock()
		events = append(events, ev)
		statsDuringCallback = g.Stats(ev.Peer)
		mu.Unlock()
		auditHook(ev)
	}

	srv, err := netplay.ListenWebSocket("127.0.0.1:0", 1, netplay.Auth{})
	if err != nil {
		t.Fatalf("ListenWebSocket: %v", err)
	}
	defer func() { _ = srv.Close() }()

	rooms := gameserver.NewRooms()
	runner := &gameserver.Runner{}
	host := &gameserver.Host{
		Transport: srv,
		Guard:     g,
		Rooms:     rooms,
		Runner:    runner,
		Step:      5 * time.Millisecond,
	}

	ctx, cancel := context.WithCancel(context.Background())
	hostDone := make(chan error, 1)
	go func() { hostDone <- host.Run(ctx) }()

	cli, err := netplay.DialWebSocket("ws://"+srv.Addr().String(), nil)
	if err != nil {
		cancel()
		t.Fatalf("DialWebSocket: %v", err)
	}
	defer func() { _ = cli.Close() }()
	peerID := cli.LocalID()

	// Send an oversized packet so Guard triggers GuardDisconnect and Host.drain kicks + resets the peer.
	if err := cli.Send(1, netplay.ChannelReliableOrdered, make([]byte, 32)); err != nil {
		cancel()
		t.Fatalf("Send: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(events)
		mu.Unlock()
		if n > 0 && g.Stats(peerID).Violations == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-hostDone
	if err := aw.Close(); err != nil {
		t.Fatalf("audit.Close: %v", err)
	}

	mu.Lock()
	gotEvents := append([]gameserver.ViolationEvent(nil), events...)
	cbStats := statsDuringCallback
	mu.Unlock()

	if len(gotEvents) == 0 {
		t.Fatal("OnViolation never fired before Host.drain reset peer")
	}
	ev := gotEvents[0]
	if ev.Peer != peerID || ev.Action != gameserver.GuardDisconnect || ev.Kind != gameserver.ViolationMessageTooLarge {
		t.Fatalf("ViolationEvent = %+v", ev)
	}
	if ev.Stats.Violations != 1 || cbStats.Violations != 1 {
		t.Fatalf("OnViolation saw wiped stats: ev.Stats=%+v cbStats=%+v", ev.Stats, cbStats)
	}
	if after := g.Stats(peerID); after.Violations != 0 {
		t.Fatalf("Host.drain did not reset peer stats after disconnect: %+v", after)
	}

	// Verify the JSONL audit file recorded the disconnect violation.
	files, err := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	if err != nil || len(files) != 1 {
		t.Fatalf("audit files = %v, err=%v", files, err)
	}
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatalf("read audit log: %v", err)
	}
	if !strings.Contains(string(raw), `"action":"guard.disconnect"`) || !strings.Contains(string(raw), `"subject":"acct-bad-peer"`) {
		t.Fatalf("audit log missing guard.disconnect record:\n%s", raw)
	}
}
