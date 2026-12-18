package main

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

// tick is one fixed step at the game's rate.
var tick = time.Second / time.Duration(Rules.cfg.TickRate)

// scripted is a player's scripted input for the match tick it applies to.
type scripted func(side int, tick uint32) uint64

// bitsFor is the input o submits on its next step: the script's input for the tick it applies to, InputDelay ticks ahead. A stalled step ignores it and the next step submits the same one, so the script is all that decides the confirmed inputs.
func bitsFor(o *Online, r *rules, script scripted) uint64 {
	if o.Session == nil {
		return 0
	}
	return script(o.Side(), o.Session.Tick()+uint32(r.cfg.InputDelay))
}

// confirmedInput is the input the confirmed run applies on tick: zero for the first InputDelay ticks, which no submitted input reaches, and the script's afterwards.
func confirmedInput(r *rules, script scripted) scripted {
	return func(side int, t uint32) uint64 {
		if t < uint32(r.cfg.InputDelay) {
			return 0
		}
		return script(side, t)
	}
}

// loopbackDuel joins two Onlines over hub and readies both, returning them once the match has started.
func loopbackDuel(t *testing.T, hub *netplay.LoopbackHub, r *rules) (a, b *Online, ta, tb *netplay.LoopbackTransport) {
	t.Helper()
	ta, tb = hub.AddPeer(1), hub.AddPeer(2)
	a, b = NewOnline(ta, r, "ROOM"), NewOnline(tb, r, "ROOM")
	for range 600 {
		for _, o := range []*Online{a, b} {
			if err := o.Step(0, tick); err != nil {
				t.Fatal(err)
			}
			if o.Opponent() != 0 {
				o.Ready()
			}
		}
		hub.Advance(tick)
		if a.State() == StatePlaying && b.State() == StatePlaying {
			return a, b, ta, tb
		}
	}
	t.Fatalf("the match never started: states %v and %v", a.State(), b.State())
	return
}

// TestRollbackOverALossyNetwork plays a match between two sessions over a simulated network with latency, jitter and loss. Both roll back, neither desyncs, and both end on the state an offline run of the confirmed inputs reaches.
func TestRollbackOverALossyNetwork(t *testing.T) {
	r := quickRules(400, 2)
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{Latency: 45 * time.Millisecond, Jitter: 20 * time.Millisecond, LossRate: 0.1, DuplicateRate: 0.05, Seed: 9})
	a, b, _, _ := loopbackDuel(t, hub, r)
	script := func(side int, t uint32) uint64 {
		if side == 0 && t%300 < 200 {
			return aggressor(t)
		}
		return randomInput(5, side, t)
	}
	for range 40000 {
		if a.Finished() && b.Finished() {
			break
		}
		for _, o := range []*Online{a, b} {
			if err := o.Step(bitsFor(o, r, script), tick); err != nil {
				t.Fatal(err)
			}
		}
		hub.Advance(tick)
	}
	if !a.Finished() || !b.Finished() || a.Forfeit || b.Forfeit {
		t.Fatalf("finished %v and %v, forfeits %v and %v; want both to finish the match", a.Finished(), b.Finished(), a.Forfeit, b.Forfeit)
	}
	for _, o := range []*Online{a, b} {
		if d := o.Session.Desyncs(); len(d) != 0 {
			t.Fatalf("peer %d desynced: %+v", o.LocalID(), d)
		}
		if o.Stats().Rollbacks == 0 {
			t.Errorf("peer %d never rolled back over a network with %v of latency", o.LocalID(), hub.Config().Latency)
		}
	}
	want := playOffline(r, 100000, confirmedInput(r, script))
	for _, o := range []*Online{a, b} {
		if got := o.Sim; got.Checksum() != want.Checksum() || got.P != want.P || got.Winner != want.Winner {
			t.Fatalf("peer %d ended on %+v winner %d, the offline run on %+v winner %d", o.LocalID(), got.P, got.Winner, want.P, want.Winner)
		}
	}
}

// TestOpponentWhoDisconnectsForfeits closes one player's transport mid-round: the other's session waits for that player, then the remaining player wins by forfeit once the disconnect timeout passes.
func TestOpponentWhoDisconnectsForfeits(t *testing.T) {
	r := quickRules(1000, 2)
	r.cfg.DisconnectTimeout = time.Second
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{Latency: 20 * time.Millisecond, Seed: 3})
	a, b, _, tb := loopbackDuel(t, hub, r)
	idle := func(int, uint32) uint64 { return 0 }
	for range 120 {
		for _, o := range []*Online{a, b} {
			if err := o.Step(bitsFor(o, r, idle), tick); err != nil {
				t.Fatal(err)
			}
		}
		hub.Advance(tick)
	}
	if a.Sim.Phase != PhaseFight {
		t.Fatalf("phase %v after two seconds, want the fight", a.Sim.Phase)
	}
	_ = tb.Close()
	waited := false
	var elapsed time.Duration
	for elapsed = 0; elapsed < 5*time.Second && !a.Forfeit; elapsed += tick {
		if err := a.Step(0, tick); err != nil {
			t.Fatal(err)
		}
		hub.Advance(tick)
		if a.Waiting() {
			waited = slices.Contains(a.Session.Waiting(), b.LocalID())
		}
	}
	if !waited {
		t.Fatal("the session never reported waiting for the disconnected player")
	}
	if !a.Forfeit || a.State() != StateResult || elapsed < r.cfg.DisconnectTimeout {
		t.Fatalf("forfeit %v, state %v after %v; want a forfeit win once %v passed", a.Forfeit, a.State(), elapsed, r.cfg.DisconnectTimeout)
	}
}

// TestBothSidesAgreeOnAForfeit holds one player back, as a phone sent to the background would, until the other wins by forfeit: once it steps again it hears of the forfeit and loses, rather than timing out on the winner and claiming the win too.
func TestBothSidesAgreeOnAForfeit(t *testing.T) {
	r := quickRules(1000, 2)
	r.cfg.DisconnectTimeout = time.Second
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{Latency: 20 * time.Millisecond, Seed: 5})
	a, b, _, _ := loopbackDuel(t, hub, r)
	for elapsed := time.Duration(0); !a.Forfeit; elapsed += tick {
		if elapsed > 5*time.Second {
			t.Fatal("the player left running never won by forfeit")
		}
		if err := a.Step(0, tick); err != nil {
			t.Fatal(err)
		}
		hub.Advance(tick)
	}
	for range 3 * r.cfg.TickRate {
		for _, o := range []*Online{a, b} {
			if err := o.Step(0, tick); err != nil {
				t.Fatal(err)
			}
		}
		hub.Advance(tick)
	}
	if !a.Forfeit || a.Forfeited() || b.Forfeit || !b.Forfeited() || b.State() != StateResult {
		t.Fatalf("winner forfeit %v forfeited %v, held player forfeit %v forfeited %v state %v; want the held player to lose by forfeit", a.Forfeit, a.Forfeited(), b.Forfeit, b.Forfeited(), b.State())
	}
}

// TestRematchStartsAFreshMatch finishes a match, readies both players again and checks that the second match starts from its first tick.
func TestRematchStartsAFreshMatch(t *testing.T) {
	r := quickRules(1, 1)
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{Latency: 30 * time.Millisecond, Seed: 4})
	a, b, _, _ := loopbackDuel(t, hub, r)
	script := func(side int, t uint32) uint64 {
		if side == 0 {
			return aggressor(t)
		}
		return 0
	}
	for range 5000 {
		if a.State() == StateResult && b.State() == StateResult {
			break
		}
		for _, o := range []*Online{a, b} {
			if err := o.Step(bitsFor(o, r, script), tick); err != nil {
				t.Fatal(err)
			}
		}
		hub.Advance(tick)
	}
	if a.State() != StateResult || b.State() != StateResult || a.Sim.Winner != 0 || b.Sim.Winner != 0 {
		t.Fatalf("states %v and %v, winners %d and %d; want player 1 to win", a.State(), b.State(), a.Sim.Winner, b.Sim.Winner)
	}
	first := a.Sim
	a.Ready()
	for range 60 {
		_ = a.Step(0, tick)
		_ = b.Step(0, tick)
		hub.Advance(tick)
		if _, remote := b.IsReady(); remote {
			break
		}
	}
	if _, remote := b.IsReady(); !remote {
		t.Fatal("the opponent never heard the rematch request")
	}
	b.Ready()
	for range 60 {
		_ = a.Step(0, tick)
		_ = b.Step(0, tick)
		hub.Advance(tick)
	}
	if a.State() != StatePlaying || b.State() != StatePlaying || a.Sim == first || a.Sim.Round != 1 {
		t.Fatalf("states %v and %v after both asked for a rematch, want a new match", a.State(), b.State())
	}
}
