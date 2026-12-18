//go:build !js

package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

// startRelay runs the game's relay on a free local port and returns its URL.
func startRelay(t *testing.T) string {
	t.Helper()
	url, _ := startRelayServer(t)
	return url
}

// startRelayServer is startRelay that also returns the WebSocket server, to drop a client's connection.
func startRelayServer(t *testing.T) (string, *netplay.WebSocketServer) {
	t.Helper()
	ws, relay, err := ListenRelay("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- relay.Serve(ctx, ws) }()
	t.Cleanup(func() {
		cancel()
		<-done
		_ = ws.Close()
	})
	return "ws://" + ws.Addr().String() + "/versus", ws
}

// dial joins room code on the relay at url.
func dial(t *testing.T, url, code string, r *rules) *Online {
	t.Helper()
	tx, err := DialRelay(url, code)
	if err != nil {
		t.Fatalf("join %s: %v", code, err)
	}
	o := NewOnline(tx, r, code)
	t.Cleanup(func() { _ = o.Close() })
	return o
}

// TestOnlineMatchThroughTheRelay plays a match between two clients over real WebSocket connections through the relay: scripted inputs reach a knockout, both end on the same checksum, and a third client is refused.
func TestOnlineMatchThroughTheRelay(t *testing.T) {
	url := startRelay(t)
	r := quickRules(300, 1)
	a, b := dial(t, url, "VSTST", r), dial(t, url, "VSTST", r)
	if _, err := DialRelay(url, "VSTST"); !errors.Is(err, netplay.ErrRejected) {
		t.Fatalf("a third player joining a full room got %v, want a rejection", err)
	}
	if _, err := DialRelay(url, "not a code"); !errors.Is(err, netplay.ErrRejected) {
		t.Fatalf("joining with a malformed code got %v, want a rejection", err)
	}
	script := func(side int, t uint32) uint64 {
		if side == 0 {
			return aggressor(t)
		}
		return 0
	}
	deadline := time.Now().Add(30 * time.Second)
	for !(a.Finished() && b.Finished()) {
		if time.Now().After(deadline) {
			t.Fatalf("the match did not finish: states %v and %v, ticks %d", a.State(), b.State(), a.Sim.Tick)
		}
		for _, o := range []*Online{a, b} {
			if o.Opponent() != 0 {
				o.Ready()
			}
			if err := o.Step(bitsFor(o, r, script), tick); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(time.Millisecond)
	}
	if a.Forfeit || b.Forfeit || a.Desync != nil || b.Desync != nil {
		t.Fatalf("forfeits %v %v, desyncs %v %v", a.Forfeit, b.Forfeit, a.Desync, b.Desync)
	}
	if a.Sim.Checksum() != b.Sim.Checksum() {
		t.Fatalf("final checksums %016x and %016x differ", a.Sim.Checksum(), b.Sim.Checksum())
	}
	if winner := a.Sim.Winner; winner != 0 || a.Sim.P[1].Health != 0 {
		t.Fatalf("winner %d with player 2 at %d health, want a knockout by player 1", winner, a.Sim.P[1].Health)
	}
	if a.Side() == b.Side() {
		t.Fatal("both clients play the same side")
	}
}

// TestLosingTheRelayIsNotAForfeitWin drops one client's own connection to the relay mid-round: that client's Step fails instead of waiting out the disconnect timeout and declaring itself the winner.
func TestLosingTheRelayIsNotAForfeitWin(t *testing.T) {
	url, server := startRelayServer(t)
	r := quickRules(1000, 1)
	r.cfg.DisconnectTimeout = 200 * time.Millisecond
	a, b := dial(t, url, "KCKED", r), dial(t, url, "KCKED", r)
	deadline := time.Now().Add(10 * time.Second)
	for a.State() != StatePlaying || a.Sim.Phase != PhaseFight {
		if time.Now().After(deadline) {
			t.Fatalf("the fight never started: states %v and %v", a.State(), b.State())
		}
		for _, o := range []*Online{a, b} {
			if o.Opponent() != 0 {
				o.Ready()
			}
			if err := o.Step(0, tick); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(time.Millisecond)
	}
	if err := server.Kick(a.LocalID(), "test"); err != nil {
		t.Fatal(err)
	}
	var err error
	for deadline = time.Now().Add(5 * time.Second); err == nil && time.Now().Before(deadline); {
		err = a.Step(0, tick)
		// Stepping in real time lets the closed connection arrive within the disconnect timeout that a forfeit would otherwise run out.
		time.Sleep(tick)
	}
	if err == nil || a.Forfeit {
		t.Fatalf("after losing the relay, Step returned %v with forfeit %v; want an error and no forfeit win", err, a.Forfeit)
	}
}
