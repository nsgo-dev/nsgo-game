package netplay_test

import (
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
