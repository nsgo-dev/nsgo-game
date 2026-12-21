package netplay_test

import (
	"bytes"
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestPriorityPartialDeltaUnderTightBudget(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewServerWorld(hub.AddPeer(1))
	cli := netplay.NewClientWorld(hub.AddPeer(2), 1)

	// 1 high-priority hero (priority 20) + 12 low-priority background entities (priority 0.5, ~110 B each).
	// Under 2 entities/tick (~260 B/tick), hero's priority share guarantees near-every-tick
	// replication while the 12 low-priority entities share the remaining slot without starving.
	hero := srv.Spawn(bigEntity(0, 'a'))
	srv.SetPriority(hero, 20.0)
	if p, ok := srv.Priority(hero); !ok || p != 20.0 {
		t.Fatalf("Priority(hero) = %v, %v; want 20, true", p, ok)
	}

	lowIDs := make([]netplay.EntityID, 12)
	for i := range lowIDs {
		id := srv.Spawn(bigEntity(i+1, 'a'))
		srv.SetPriority(id, 0.5)
		lowIDs[i] = id
	}

	// Step 1 sends initial full snapshot on a full bucket.
	if err := srv.Step(1); err != nil {
		t.Fatal(err)
	}
	cli.Poll()
	checkClientMatches(t, srv, cli)

	// Now impose a tight budget: ~260 B/tick (15600 B/s at 60 Hz) — enough for
	// delta header + ~2 entities per tick, far less than all 21 entities (~2300 B).
	srv.SetPeerBudget(15600, 60)

	// Drain initial full bucket (15600 B) by stepping 8 ticks first so the bucket
	// settles into steady-state per-tick partial packing.
	for tick := uint32(2); tick <= 12; tick++ {
		srv.Update(hero, bigEntity(int(tick), byte('a'+tick%26)))
		for i, id := range lowIDs {
			srv.Update(id, bigEntity(i+int(tick), byte('a'+tick%26)))
		}
		if err := srv.Step(tick); err != nil {
			t.Fatal(err)
		}
		cli.Poll()
	}

	// Measure steady-state update frequency over 30 ticks while all 21 entities mutate every tick.
	heroHits := 0
	lowHits := make(map[netplay.EntityID]int, len(lowIDs))
	prevLowX := make(map[netplay.EntityID]float32, len(lowIDs))
	for _, id := range lowIDs {
		e, _ := cli.Entity(id)
		prevLowX[id] = e.X
	}

	for tick := uint32(13); tick <= 42; tick++ {
		heroState := bigEntity(int(tick), byte('a'+tick%26))
		heroState.X = float32(tick)
		srv.Update(hero, heroState)
		for i, id := range lowIDs {
			st := bigEntity(i+int(tick), byte('a'+tick%26))
			st.X = float32(tick*100 + uint32(i))
			srv.Update(id, st)
		}
		if err := srv.Step(tick); err != nil {
			t.Fatal(err)
		}
		cli.Poll()

		gotHero, ok := cli.Entity(hero)
		if !ok {
			t.Fatalf("tick %d: hero missing on client", tick)
		}
		if gotHero.X == float32(tick) {
			heroHits++
		}
		for _, id := range lowIDs {
			e, _ := cli.Entity(id)
			if e.X != prevLowX[id] {
				lowHits[id]++
				prevLowX[id] = e.X
			}
		}
	}

	// Hero (priority 10) must replicate on nearly every tick (no whole-snapshot starvation).
	if heroHits < 25 {
		t.Fatalf("hero replicated on only %d/30 ticks under tight budget, want >= 25", heroHits)
	}
	// Low-priority entities must throttle gracefully yet NEVER starve (accumulator rises each tick).
	starved := 0
	for _, id := range lowIDs {
		if lowHits[id] == 0 {
			starved++
		}
	}
	if starved > 0 {
		t.Fatalf("%d/%d low-priority entities starved over 30 ticks (hits=%v)", starved, len(lowIDs), lowHits)
	}

	st := srv.Stats()
	if st.PartialSnapshotsSent == 0 || st.EntitiesDeferred == 0 || st.BytesDeferred == 0 {
		t.Fatalf("expected partial delta stats > 0, got %+v", st)
	}

	// Once mutations stop, deferred entities drain completely and client converges to exact server state.
	for tick := uint32(43); tick <= 80; tick++ {
		if err := srv.Step(tick); err != nil {
			t.Fatal(err)
		}
		cli.Poll()
	}
	checkClientMatches(t, srv, cli)
}

func TestUpdateFrequencyThrottling(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewServerWorld(hub.AddPeer(1))
	cli := netplay.NewClientWorld(hub.AddPeer(2), 1)
	srv.SetTickRate(60)
	if hz := srv.TickRate(); hz != 60 {
		t.Fatalf("TickRate = %v, want 60", hz)
	}

	fastID := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 0}})
	slowID := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 2, X: 0}})
	if !srv.SetUpdateFrequency(slowID, 10) { // every 6 ticks at 60 Hz
		t.Fatal("SetUpdateFrequency(slowID) returned false")
	}
	if f, ok := srv.UpdateFrequency(slowID); !ok || f != 10 {
		t.Fatalf("UpdateFrequency(slowID) = %v, %v; want 10, true", f, ok)
	}

	if err := srv.Step(1); err != nil {
		t.Fatal(err)
	}
	cli.Poll()

	fastChanges := 0
	slowChanges := 0
	var prevFastX, prevSlowX float32
	for tick := uint32(2); tick <= 31; tick++ {
		srv.Update(fastID, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: float32(tick)}})
		srv.Update(slowID, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 2, X: float32(tick)}})
		if err := srv.Step(tick); err != nil {
			t.Fatal(err)
		}
		cli.Poll()
		fe, _ := cli.Entity(fastID)
		se, _ := cli.Entity(slowID)
		if fe.X != prevFastX {
			fastChanges++
			prevFastX = fe.X
		}
		if se.X != prevSlowX {
			slowChanges++
			prevSlowX = se.X
		}
	}

	if fastChanges != 30 {
		t.Fatalf("fast entity updated %d/30 ticks, want 30", fastChanges)
	}
	// 30 ticks at 10 Hz / 60 Hz = 5 updates (ticks 7, 13, 19, 25, 31).
	if slowChanges < 4 || slowChanges > 6 {
		t.Fatalf("slow 10 Hz entity updated %d/30 ticks, want ~5", slowChanges)
	}

	// Step 6 more ticks without mutating so the final deferred slowID state flushes.
	for tick := uint32(32); tick <= 40; tick++ {
		if err := srv.Step(tick); err != nil {
			t.Fatal(err)
		}
		cli.Poll()
	}
	checkClientMatches(t, srv, cli)
}

func TestDormancyLifecycleFlushWakeAndLateJoin(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewServerWorld(hub.AddPeer(1))
	cli1 := netplay.NewClientWorld(hub.AddPeer(2), 1)

	activeID := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 1, Props: []byte("active")}})
	propID := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 2, X: 10, Props: []byte("crate-v1")}})

	if err := srv.Step(1); err != nil {
		t.Fatal(err)
	}
	cli1.Poll()
	checkClientMatches(t, srv, cli1)

	// Mark crate dormant.
	if !srv.SetDormant(propID, true) {
		t.Fatal("SetDormant(propID, true) returned false")
	}
	if d, ok := srv.Dormancy(propID); !ok || d != netplay.DormancyDormant {
		t.Fatalf("Dormancy(propID) = %v, %v; want dormant, true", d, ok)
	}

	// Mutate both while crate is dormant: only activeID should replicate.
	srv.Update(activeID, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 2, Props: []byte("active")}})
	srv.Update(propID, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 2, X: 99, Props: []byte("crate-v2")}})
	if err := srv.Step(2); err != nil {
		t.Fatal(err)
	}
	cli1.Poll()

	gotAct, _ := cli1.Entity(activeID)
	gotProp, _ := cli1.Entity(propID)
	if gotAct.X != 2 {
		t.Fatalf("activeID.X = %v, want 2", gotAct.X)
	}
	if gotProp.X != 10 || string(gotProp.Props) != "crate-v1" {
		t.Fatalf("dormant propID leaked mutation while dormant: %+v", gotProp)
	}

	// Late joiner sees frozen dormant state ("crate-v1"), not unflushed mutation.
	cli2 := netplay.NewClientWorld(hub.AddPeer(3), 1)
	if err := srv.Step(3); err != nil {
		t.Fatal(err)
	}
	cli1.Poll()
	cli2.Poll()
	lateProp, ok := cli2.Entity(propID)
	if !ok || lateProp.X != 10 || string(lateProp.Props) != "crate-v1" {
		t.Fatalf("late joiner dormant propID = %+v, %v; want X=10 crate-v1", lateProp, ok)
	}

	// FlushDormancy replicates "crate-v2" once and returns automatically to DormancyDormant.
	if !srv.FlushDormancy(propID) {
		t.Fatal("FlushDormancy returned false")
	}
	if d, _ := srv.Dormancy(propID); d != netplay.DormancyFlush {
		t.Fatalf("Dormancy after FlushDormancy = %v, want flush", d)
	}
	if err := srv.Step(4); err != nil {
		t.Fatal(err)
	}
	cli1.Poll()
	cli2.Poll()

	if d, _ := srv.Dormancy(propID); d != netplay.DormancyDormant {
		t.Fatalf("Dormancy after flushed Step = %v, want dormant", d)
	}
	for name, cli := range map[string]*netplay.ClientWorld{"cli1": cli1, "cli2": cli2} {
		gp, ok := cli.Entity(propID)
		if !ok || gp.X != 99 || string(gp.Props) != "crate-v2" {
			t.Fatalf("%s propID after FlushDormancy = %+v, %v; want X=99 crate-v2", name, gp, ok)
		}
	}

	// Mutating again while back in dormancy is held until woken with SetDormant(false).
	srv.Update(propID, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 2, X: 200, Props: []byte("crate-v3")}})
	if err := srv.Step(5); err != nil {
		t.Fatal(err)
	}
	cli1.Poll()
	if gp, _ := cli1.Entity(propID); gp.X != 99 {
		t.Fatalf("re-dormant propID leaked X=%v, want 99", gp.X)
	}

	srv.SetDormant(propID, false)
	if err := srv.Step(6); err != nil {
		t.Fatal(err)
	}
	cli1.Poll()
	cli2.Poll()
	checkClientMatches(t, srv, cli1)
	checkClientMatches(t, srv, cli2)

	// Re-freeze and despawn while dormant: clients must receive despawn cleanly.
	srv.SetDormant(propID, true)
	if err := srv.Step(7); err != nil {
		t.Fatal(err)
	}
	cli1.Poll()
	cli2.Poll()
	srv.Despawn(propID)
	if err := srv.Step(8); err != nil {
		t.Fatal(err)
	}
	cli1.Poll()
	cli2.Poll()
	if _, ok := cli1.Entity(propID); ok {
		t.Fatal("cli1 still has despawned dormant entity")
	}
	if _, ok := cli2.Entity(propID); ok {
		t.Fatal("cli2 still has despawned dormant entity")
	}
}

func TestDormancyRepeatedCyclesAndLossyConvergence(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{LossRate: 0.2, Seed: 4410})
	srv := netplay.NewServerWorld(hub.AddPeer(1))
	cli := netplay.NewClientWorld(hub.AddPeer(2), 1)

	srv.SetPeerBudget(8192, 60)
	ids := make([]netplay.EntityID, 24)
	for i := range ids {
		ids[i] = srv.Spawn(netplay.EntityState{
			ComponentState: netplay.ComponentState{
				Kind:  uint16(1 + i%3),
				X:     float32(i * 10),
				Y:     float32(i * 5),
				Props: make([]byte, 32),
			},
		})
		if i < 4 {
			srv.SetPriority(ids[i], 8.0)
		} else if i < 12 {
			srv.SetUpdateFrequency(ids[i], 15)
		} else {
			srv.SetDormant(ids[i], true)
		}
	}

	for tick := uint32(1); tick <= 60; tick++ {
		for i, id := range ids {
			st, _ := srv.Entity(id)
			st.X = float32(tick*10 + uint32(i))
			st.Flags = tick
			srv.Update(id, st)
			if i >= 12 && tick%15 == 0 {
				srv.FlushDormancy(id)
			}
		}
		if err := srv.Step(tick); err != nil {
			t.Fatalf("Step(%d): %v", tick, err)
		}
		cli.Poll()
	}

	// Wake all dormant entities and stop packet loss to verify exact convergence.
	hub.SetConfig(netplay.LoopbackConfig{})
	for _, id := range ids {
		srv.SetDormant(id, false)
	}
	for tick := uint32(61); tick <= 120; tick++ {
		if err := srv.Step(tick); err != nil {
			t.Fatalf("Step(%d): %v", tick, err)
		}
		cli.Poll()
	}
	checkClientMatches(t, srv, cli)
}

func TestSetOwnerAndSetEpochPreserveSchedulingMetadata(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewServerWorld(hub.AddPeer(1))
	cli := netplay.NewClientWorld(hub.AddPeer(2), 1)

	id := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 5}})
	srv.SetPriority(id, 4.5)
	srv.SetUpdateFrequency(id, 15)
	srv.SetDormant(id, true)
	if err := srv.Step(1); err != nil {
		t.Fatal(err)
	}
	cli.Poll()

	// SetOwner on dormant entity must preserve priority/frequency and flush ownership change.
	srv.SetOwner(id, 2)
	if p, ok := srv.Priority(id); !ok || p != 4.5 {
		t.Fatalf("Priority after SetOwner = %v, %v; want 4.5", p, ok)
	}
	if f, ok := srv.UpdateFrequency(id); !ok || f != 15 {
		t.Fatalf("UpdateFrequency after SetOwner = %v, %v; want 15", f, ok)
	}
	if err := srv.Step(2); err != nil {
		t.Fatal(err)
	}
	cli.Poll()
	if !cli.Owns(id) {
		t.Fatal("client did not receive flushed ownership transfer for dormant entity")
	}

	// SetEpoch must preserve priority, update frequency, and dormancy.
	srv.SetEpoch(srv.Epoch() + 1)
	if p, ok := srv.Priority(id); !ok || p != 4.5 {
		t.Fatalf("Priority after SetEpoch = %v, %v; want 4.5", p, ok)
	}
	if f, ok := srv.UpdateFrequency(id); !ok || f != 15 {
		t.Fatalf("UpdateFrequency after SetEpoch = %v, %v; want 15", f, ok)
	}
	if d, ok := srv.Dormancy(id); !ok || d != netplay.DormancyDormant {
		t.Fatalf("Dormancy after SetEpoch = %v, %v; want dormant", d, ok)
	}

	// Guard invalid / non-existent entity IDs and NaN/Inf inputs.
	if srv.SetPriority(9999, 5) || srv.SetUpdateFrequency(9999, 10) || srv.SetDormant(9999, true) || srv.FlushDormancy(9999) {
		t.Fatal("mutators on unknown entity ID should return false")
	}
	srv.SetPriority(id, float32(math.NaN()))
	if p, _ := srv.Priority(id); p != netplay.DefaultEntityPriority {
		t.Fatalf("NaN priority = %v, want DefaultEntityPriority", p)
	}
	srv.SetUpdateFrequency(id, float32(math.Inf(1)))
	if f, _ := srv.UpdateFrequency(id); f != 0 {
		t.Fatalf("+Inf frequency = %v, want 0", f)
	}
}

func TestDormancyWakeAfterHistoryWindowClearsZeroedFields(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewServerWorld(hub.AddPeer(1))
	cli := netplay.NewClientWorld(hub.AddPeer(2), 1)

	id := srv.Spawn(netplay.EntityState{
		ComponentState: netplay.ComponentState{Kind: 1, X: 50, Y: 25, Flags: 7, Props: []byte("initial-props")},
	})
	if err := srv.Step(1); err != nil {
		t.Fatal(err)
	}
	cli.Poll()

	srv.SetDormant(id, true)
	// Advance past the 128-tick snapshot history window so recentDormant is pruned,
	// with no budget, no priority function, and no update frequency configured.
	for tick := uint32(2); tick <= 145; tick++ {
		if err := srv.Step(tick); err != nil {
			t.Fatalf("Step(%d): %v", tick, err)
		}
		cli.Poll()
	}

	// Wake the entity while clearing its non-zero fields back to zero.
	srv.Update(id, netplay.EntityState{
		ComponentState: netplay.ComponentState{Kind: 1, X: 0, Y: 0, Flags: 0, Props: nil},
	})
	srv.SetDormant(id, false)

	if err := srv.Step(146); err != nil {
		t.Fatal(err)
	}
	cli.Poll()

	got, ok := cli.Entity(id)
	if !ok {
		t.Fatal("woken entity missing on client")
	}
	if got.X != 0 || got.Y != 0 || got.Flags != 0 || len(got.Props) != 0 {
		t.Fatalf("client kept stale fields after post-history wake: X=%v Y=%v Flags=%d Props=%q", got.X, got.Y, got.Flags, got.Props)
	}
}

func TestSetDormantBeforeStepFreezesFullDeltaAndInterest(t *testing.T) {
	// Verify pending-dormant entities (SetDormant + Update before Step) expose their
	// frozen S1 state to both full snapshots (new peer) and delta snapshots (existing peer).
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewServerWorld(hub.AddPeer(1))
	cliDelta := netplay.NewClientWorld(hub.AddPeer(2), 1)

	anchor := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 1}})
	if err := srv.Step(1); err != nil {
		t.Fatal(err)
	}
	cliDelta.Poll()

	id := srv.Spawn(netplay.EntityState{
		ComponentState: netplay.ComponentState{Kind: 2, X: 10, Props: []byte("S1")},
	})
	srv.SetDormant(id, true)
	srv.Update(id, netplay.EntityState{
		ComponentState: netplay.ComponentState{Kind: 2, X: 99, Props: []byte("S2")},
	})

	// New peer joins before Step(2) so it takes the full-snapshot path while cliDelta takes delta.
	cliFull := netplay.NewClientWorld(hub.AddPeer(3), 1)
	if err := srv.Step(2); err != nil {
		t.Fatal(err)
	}
	cliDelta.Poll()
	cliFull.Poll()

	for name, cli := range map[string]*netplay.ClientWorld{"delta": cliDelta, "full": cliFull} {
		if _, ok := cli.Entity(anchor); !ok {
			t.Fatalf("%s peer missing anchor entity", name)
		}
		got, ok := cli.Entity(id)
		if !ok {
			t.Fatalf("%s peer missing pending-dormant entity", name)
		}
		if got.X != 10 || !bytes.Equal(got.Props, []byte("S1")) {
			t.Fatalf("%s peer leaked post-dormant update: X=%v Props=%q, want X=10 Props=S1", name, got.X, got.Props)
		}
	}

	// Verify predicate SetInterest also evaluates frozen S1 when pendingDormantCount > 0.
	hub2 := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv2 := netplay.NewServerWorld(hub2.AddPeer(1))
	cli2 := netplay.NewClientWorld(hub2.AddPeer(2), 1)
	srv2.SetInterest(func(_ netplay.PeerID, e netplay.EntityState) bool {
		return e.X < 50
	})
	id2 := srv2.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 10}})
	srv2.SetDormant(id2, true)
	srv2.Update(id2, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 500}})
	if err := srv2.Step(1); err != nil {
		t.Fatal(err)
	}
	cli2.Poll()
	got2, ok := cli2.Entity(id2)
	if !ok || got2.X != 10 {
		t.Fatalf("filtered interest with pending-dormant entity: ok=%v X=%v, want ok=true X=10", ok, got2.X)
	}
}

func TestFilteredInterestTightBudgetMassDespawnsAndReentry(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewServerWorld(hub.AddPeer(1))
	cli := netplay.NewClientWorld(hub.AddPeer(2), 1)

	visible := make(map[netplay.EntityID]bool)
	srv.SetInterest(func(_ netplay.PeerID, e netplay.EntityState) bool {
		return visible[e.ID]
	})

	const total = 40
	ids := make([]netplay.EntityID, total)
	for i := range total {
		id := srv.Spawn(netplay.EntityState{
			ComponentState: netplay.ComponentState{Kind: 1, X: 77, Flags: uint32(i + 1), Props: []byte("before-exit")},
		})
		ids[i] = id
		visible[id] = true
	}

	// Deliver initial snapshot with unlimited budget so client has all 40 entities and acks tick 1.
	if err := srv.Step(1); err != nil {
		t.Fatal(err)
	}
	cli.Poll()
	if got := len(cli.Interpolate(1)); got != total {
		t.Fatalf("client count after tick 1 = %d, want %d", got, total)
	}

	// Switch to a very tight peer budget (120 B/s at 60 Hz => 2 B/tick, max bucket 120 B).
	// On tick 2 the bucket starts at 0 (no prior budget) + 2 B/tick, so let's give a small
	// budget where mass despawns cannot all fit in a single packet.
	srv.SetPeerBudget(24, 1) // 24 B/tick, max bucket 24 B (< 40 despawn IDs + delta header)
	// Remove 30 entities from interest (15 despawned, 15 exited interest).
	for i := 0; i < 15; i++ {
		delete(visible, ids[i])
		srv.Despawn(ids[i])
	}
	for i := 15; i < 30; i++ {
		visible[ids[i]] = false
	}

	bytesBefore := srv.Stats().BytesSent
	if err := srv.Step(2); err != nil {
		t.Fatal(err)
	}
	cli.Poll()
	sentOnTick2 := srv.Stats().BytesSent - bytesBefore
	// Even with bucket full, mass despawns must stay bounded by capBytes (24 B) rather than bursting all 30 IDs.
	if sentOnTick2 > 48 {
		t.Fatalf("mass despawns blew through peer budget on tick 2: sent %d bytes", sentOnTick2)
	}
	statsAfterTick2 := srv.Stats()
	if statsAfterTick2.PartialSnapshotsSent == 0 || statsAfterTick2.EntitiesDeferred == 0 || statsAfterTick2.BytesDeferred == 0 {
		t.Fatalf("expected deferred despawns to increment partial/deferred stats, got %+v", statsAfterTick2)
	}

	// Re-enter 5 entities (ids[25..29]) while their despawns are still deferred,
	// clearing their non-zero fields back to zero so re-entry diff accuracy is verified.
	for i := 25; i < 30; i++ {
		visible[ids[i]] = true
		srv.Update(ids[i], netplay.EntityState{
			ComponentState: netplay.ComponentState{Kind: 1, X: 0, Flags: 0, Props: nil},
		})
	}

	// Give enough ticks with slightly wider budget to drain all deferred despawns and updates.
	srv.SetPeerBudget(120, 1)
	for tick := uint32(3); tick <= 40; tick++ {
		if err := srv.Step(tick); err != nil {
			t.Fatalf("Step(%d): %v", tick, err)
		}
		cli.Poll()
	}

	// All 25 out-of-interest/despawned entities must be gone (no ghosts), and the remaining 15
	// (ids[25..39]) must match server state exactly, including zeroed fields on re-entered ids[25..29].
	if got := len(cli.Interpolate(40)); got != 15 {
		t.Fatalf("client count after catchup = %d, want 15 (ghost despawns remaining)", got)
	}
	for i := 0; i < 25; i++ {
		if _, ok := cli.Entity(ids[i]); ok {
			t.Fatalf("entity %d became a permanent ghost on client", ids[i])
		}
	}
	for i := 25; i < 30; i++ {
		got, ok := cli.Entity(ids[i])
		if !ok {
			t.Fatalf("re-entered entity %d missing on client", ids[i])
		}
		if got.X != 0 || got.Flags != 0 || len(got.Props) != 0 {
			t.Fatalf("re-entered entity %d kept stale fields: X=%v Flags=%d Props=%q", ids[i], got.X, got.Flags, got.Props)
		}
	}
	for i := 30; i < total; i++ {
		if _, ok := cli.Entity(ids[i]); !ok {
			t.Fatalf("retained entity %d missing on client", ids[i])
		}
	}
}

func TestSingleEntityExceedingMaxSizeUnderBudgetErrorsInsteadOfStalling(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewServerWorld(hub.AddPeer(1))
	cli := netplay.NewClientWorld(hub.AddPeer(2), 1)

	srv.SetMaxSnapshotSize(256)
	srv.SetPeerBudget(10000, 60)

	srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 1}})
	if err := srv.Step(1); err != nil {
		t.Fatal(err)
	}
	cli.Poll()

	// Spawn a single indivisible entity larger than maxSize (256 B).
	srv.Spawn(netplay.EntityState{
		ComponentState: netplay.ComponentState{Kind: 2, Props: bytes.Repeat([]byte{'Z'}, 400)},
	})
	err := srv.Step(2)
	if !errors.Is(err, netplay.ErrPayloadTooLarge) {
		t.Fatalf("Step(2) with single entity > maxSize under SetPeerBudget = %v, want ErrPayloadTooLarge", err)
	}
}

func TestMultiPeerFlushDormancyBudgetDeferredPreservesUrgency(t *testing.T) {
	for _, filtered := range []bool{false, true} {
		name := "unfiltered"
		if filtered {
			name = "filtered"
		}
		t.Run(name, func(t *testing.T) {
			hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
			srv := netplay.NewServerWorld(hub.AddPeer(1))

			if filtered {
				srv.SetInterest(func(_ netplay.PeerID, _ netplay.EntityState) bool { return true })
			}

			srv.SetTickRate(60)
			// 300 B/s at 3 ticks/s => 100 B/tick refill, 300 B max bucket.
			// Full/delta of hero+door (~260 B) fits in a full bucket (300 B) but not
			// in a freshly drained bucket (140 B), where hero (prio 100) wins and door defers.
			srv.SetPeerBudget(300, 3)

			hero := srv.Spawn(bigEntity(1, 'a'))
			srv.SetPriority(hero, 100)

			door := srv.Spawn(netplay.EntityState{
				ComponentState: netplay.ComponentState{Kind: 2, X: 1, Props: bytes.Repeat([]byte{'d'}, 100)},
			})
			srv.SetPriority(door, 1)
			srv.SetUpdateFrequency(door, 1) // 1 Hz at 60 Hz tick rate => 60-tick normal interval
			srv.SetDormant(door, true)

			// cliFast joins on tick 1 and refills its bucket across idle ticks 2..4.
			cliFast := netplay.NewClientWorld(hub.AddPeer(2), 1)
			for tick := uint32(1); tick <= 4; tick++ {
				if err := srv.Step(tick); err != nil {
					t.Fatalf("Step(%d): %v", tick, err)
				}
				cliFast.Poll()
			}

			// cliSlow joins on tick 5, spending ~260 B on its initial full snapshot so its
			// bucket drops to ~40 B while cliFast's bucket stays near full (~280 B).
			cliSlow := netplay.NewClientWorld(hub.AddPeer(3), 1)
			if err := srv.Step(5); err != nil {
				t.Fatal(err)
			}
			cliFast.Poll()
			cliSlow.Poll()

			// Tick 6: mutate hero and flush dormant door. cliFast has full bucket (300 B)
			// and receives door immediately; cliSlow only has ~140 B so hero wins and door
			// is budget-deferred while finalizeDormantFlushes re-freezes door.
			srv.Update(hero, bigEntity(1, 'b'))
			srv.Update(door, netplay.EntityState{
				ComponentState: netplay.ComponentState{Kind: 2, X: 42, Props: bytes.Repeat([]byte{'D'}, 100)},
			})
			srv.FlushDormancy(door)

			if err := srv.Step(6); err != nil {
				t.Fatal(err)
			}
			cliFast.Poll()
			cliSlow.Poll()

			if got, ok := cliFast.Entity(door); !ok || got.X != 42 {
				t.Fatalf("fast peer did not receive flush on tick 6: ok=%v X=%v, want 42", ok, got.X)
			}
			if got, ok := cliSlow.Entity(door); !ok || got.X != 1 {
				t.Fatalf("slow peer expected door to be budget-deferred on tick 6: ok=%v X=%v, want 1", ok, got.X)
			}

			// Ticks 7..8 (well within door's 60-tick UpdateFrequency window): hero is quiet so
			// cliSlow must receive the deferred dormant flush immediately once budget refills.
			for tick := uint32(7); tick <= 8; tick++ {
				if err := srv.Step(tick); err != nil {
					t.Fatalf("Step(%d): %v", tick, err)
				}
				cliFast.Poll()
				cliSlow.Poll()
			}

			if got, ok := cliSlow.Entity(door); !ok || got.X != 42 {
				t.Fatalf("slow peer door.X = %v (ok=%v) after deferred flush catchup (tick 8), want 42", got.X, ok)
			}
		})
	}
}

func TestDormantFromEpochRFC1982Wraparound(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewServerWorld(hub.AddPeer(1))
	cli := netplay.NewClientWorld(hub.AddPeer(2), 1)

	id := srv.Spawn(netplay.EntityState{
		ComponentState: netplay.ComponentState{Kind: 1, X: 50, Flags: 9, Props: []byte("before-wrap")},
	})
	srv.SetDormant(id, true)
	// SetEpoch marks the dormant entity with dormantFromEpoch=true.
	srv.SetEpoch(srv.Epoch() + 1)

	// Start the new epoch at a high tick (>= 0x80000000) that wraps across 0.
	const startTick uint32 = 0xFFFFFFF0
	if err := srv.Step(startTick); err != nil {
		t.Fatal(err)
	}
	cli.Poll()
	if err := srv.Step(startTick + 1); err != nil {
		t.Fatal(err)
	}
	cli.Poll()

	// Wake entity and zero out its fields at tick 0xFFFFFFF2.
	srv.Update(id, netplay.EntityState{
		ComponentState: netplay.ComponentState{Kind: 1, X: 0, Flags: 0, Props: nil},
	})
	srv.SetDormant(id, false)

	if err := srv.Step(startTick + 2); err != nil {
		t.Fatal(err)
	}
	cli.Poll()

	got, ok := cli.Entity(id)
	if !ok {
		t.Fatal("entity missing after RFC 1982 wraparound wake")
	}
	if got.X != 0 || got.Flags != 0 || len(got.Props) != 0 {
		t.Fatalf("stale fields after wraparound wake: X=%v Flags=%d Props=%q", got.X, got.Flags, got.Props)
	}
}

type failOnceTransport struct {
	netplay.Transport
	failSend bool
}

func (f *failOnceTransport) Send(to netplay.PeerID, ch netplay.Channel, payload []byte) error {
	if f.failSend {
		return errors.New("injected transport send error")
	}
	return f.Transport.Send(to, ch, payload)
}

func TestTransportSendErrorDoesNotMutateSchedulingState(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	wrapped := &failOnceTransport{Transport: hub.AddPeer(1)}
	srv := netplay.NewServerWorld(wrapped)
	cli := netplay.NewClientWorld(hub.AddPeer(2), 1)

	srv.SetTickRate(60)
	id := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 1}})
	srv.SetUpdateFrequency(id, 1) // 1 Hz => 60-tick interval after a successful send

	// Tick 1 succeeds and establishes baseline.
	if err := srv.Step(1); err != nil {
		t.Fatal(err)
	}
	cli.Poll()

	// Advance 60 ticks so the frequency gate opens on tick 62.
	for tick := uint32(2); tick <= 61; tick++ {
		if err := srv.Step(tick); err != nil {
			t.Fatal(err)
		}
		cli.Poll()
	}

	// Update entity and fail Transport.Send on tick 62.
	srv.Update(id, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 99}})
	wrapped.failSend = true
	if err := srv.Step(62); err == nil {
		t.Fatal("expected Step(62) to return injected transport send error")
	}

	// Tick 63 succeeds: if entityLastStep had been mutated before Send failed on tick 62,
	// tick 63 would be throttled for another 60 ticks instead of delivering X=99 immediately.
	wrapped.failSend = false
	if err := srv.Step(63); err != nil {
		t.Fatalf("Step(63): %v", err)
	}
	cli.Poll()

	got, ok := cli.Entity(id)
	if !ok || got.X != 99 {
		t.Fatalf("after transport Send failure recovery on tick 63: ok=%v X=%v, want ok=true X=99", ok, got.X)
	}
}
