package netplay_test

import (
	"bytes"
	"encoding/binary"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

type captureTransport struct {
	netplay.Transport
	sent []capturedPacket
}

type capturedPacket struct {
	to      netplay.PeerID
	ch      netplay.Channel
	payload []byte
}

func (c *captureTransport) Send(to netplay.PeerID, ch netplay.Channel, payload []byte) error {
	cp := make([]byte, len(payload))
	copy(cp, payload)
	c.sent = append(c.sent, capturedPacket{to: to, ch: ch, payload: cp})
	return c.Transport.Send(to, ch, payload)
}

type dropPeerTransport struct {
	netplay.Transport
	dropTo map[netplay.PeerID]bool
}

func (d *dropPeerTransport) Send(to netplay.PeerID, ch netplay.Channel, payload []byte) error {
	if d.dropTo[to] {
		return nil
	}
	return d.Transport.Send(to, ch, payload)
}

func TestInterestLeaveDespawnsOnlyLeavingPeer(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(srv *netplay.ServerWorld, g *netplay.GridInterest)
	}{
		{"SetInterestProvider", func(srv *netplay.ServerWorld, g *netplay.GridInterest) { srv.SetInterestProvider(g) }},
		{"SetInterest", func(srv *netplay.ServerWorld, g *netplay.GridInterest) { srv.SetInterest(g.Visible) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
			srvT := hub.AddPeer(1)
			cliAT := hub.AddPeer(2)
			cliBT := hub.AddPeer(3)

			srv := netplay.NewServerWorld(srvT)
			cliA := netplay.NewClientWorld(cliAT, 1)
			cliB := netplay.NewClientWorld(cliBT, 1)

			// Peer 2 focus at cell (0,0) -> sees cells [-1..1] = [-100, 200).
			// Peer 3 focus at cell (2,0) -> sees cells [1..3] = [100, 400).
			grid := &netplay.GridInterest{
				CellSize: 100,
				Radius:   1,
				Focus: func(peer netplay.PeerID) (float32, float32, bool) {
					switch peer {
					case 2:
						return 50, 50, true
					case 3:
						return 250, 50, true
					default:
						return 0, 0, false
					}
				},
			}
			tc.setup(srv, grid)

			var despawnedA, despawnedB []netplay.EntityID
			cliA.OnDespawn = func(id netplay.EntityID) { despawnedA = append(despawnedA, id) }
			cliB.OnDespawn = func(id netplay.EntityID) { despawnedB = append(despawnedB, id) }

			// Shared entity in cell (1,0), visible to both peer 2 and peer 3.
			sharedID := srv.Spawn(netplay.EntityState{
				ComponentState: netplay.ComponentState{
					Kind:     7,
					X:        150,
					Y:        50,
					VX:       1.5,
					VY:       -2.5,
					Rotation: 0.75,
					Flags:    0x42,
					Props:    []byte("shared-props"),
				},
			})
			// Zero-value entity at (0,0), visible only to peer 2 initially.
			zeroID := srv.Spawn(netplay.EntityState{})

			if err := srv.Step(1); err != nil {
				t.Fatalf("Step(1): %v", err)
			}
			if got := cliA.Poll(); got != 1 {
				t.Fatalf("cliA.Poll(1) = %d, want 1", got)
			}
			if got := cliB.Poll(); got != 1 {
				t.Fatalf("cliB.Poll(1) = %d, want 1", got)
			}
			if _, ok := cliA.Entity(sharedID); !ok {
				t.Fatal("cliA missing shared entity on tick 1")
			}
			if _, ok := cliA.Entity(zeroID); !ok {
				t.Fatal("cliA missing zero entity on tick 1")
			}
			if _, ok := cliB.Entity(sharedID); !ok {
				t.Fatal("cliB missing shared entity on tick 1")
			}
			if _, ok := cliB.Entity(zeroID); ok {
				t.Fatal("cliB should not see zero entity at (0,0) on tick 1")
			}

			// Move sharedID into cell (2,0): leaves peer 2's radius, remains in peer 3's.
			st, _ := srv.Entity(sharedID)
			st.X = 250
			srv.Update(sharedID, st)

			if err := srv.Step(2); err != nil {
				t.Fatalf("Step(2): %v", err)
			}
			if got := cliA.Poll(); got != 1 {
				t.Fatalf("cliA.Poll(2) = %d, want 1", got)
			}
			if got := cliB.Poll(); got != 1 {
				t.Fatalf("cliB.Poll(2) = %d, want 1", got)
			}

			if stats := srv.Stats(); stats.DeltaSnapshotsSent != 2 {
				t.Fatalf("DeltaSnapshotsSent = %d, want 2 (full=%d)", stats.DeltaSnapshotsSent, stats.FullSnapshotsSent)
			}
			if _, ok := cliA.Entity(sharedID); ok {
				t.Fatal("cliA still has shared entity after it left radius")
			}
			if !slices.Equal(despawnedA, []netplay.EntityID{sharedID}) {
				t.Fatalf("despawnedA = %v, want [%d]", despawnedA, sharedID)
			}
			if len(despawnedB) != 0 {
				t.Fatalf("despawnedB = %v, want empty", despawnedB)
			}
			gotB, ok := cliB.Entity(sharedID)
			if !ok || gotB.X != 250 || gotB.Kind != 7 || !bytes.Equal(gotB.Props, []byte("shared-props")) {
				t.Fatalf("cliB shared entity = %+v, %v; want live at X=250", gotB, ok)
			}
		})
	}
}

func TestInterestReenterSendsFullState(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(srv *netplay.ServerWorld, g *netplay.GridInterest)
	}{
		{"SetInterestProvider", func(srv *netplay.ServerWorld, g *netplay.GridInterest) { srv.SetInterestProvider(g) }},
		{"SetInterest", func(srv *netplay.ServerWorld, g *netplay.GridInterest) { srv.SetInterest(g.Visible) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
			srv := netplay.NewServerWorld(hub.AddPeer(1))
			cli := netplay.NewClientWorld(hub.AddPeer(2), 1)

			grid := &netplay.GridInterest{
				CellSize: 100,
				Radius:   0, // cell (0,0) only: [0, 100)
				Focus: func(peer netplay.PeerID) (float32, float32, bool) {
					return 50, 50, true
				},
			}
			tc.setup(srv, grid)

			var spawns []netplay.EntityState
			var despawns []netplay.EntityID
			cli.OnSpawn = func(e netplay.EntityState) { spawns = append(spawns, e) }
			cli.OnDespawn = func(id netplay.EntityID) { despawns = append(despawns, id) }

			wantInitial := netplay.EntityState{
				ComponentState: netplay.ComponentState{
					Kind:     12,
					X:        25,
					Y:        75,
					VX:       4.25,
					VY:       -1.5,
					Rotation: 1.25,
					Flags:    0xBEEF,
					Props:    []byte("alpha-v1"),
				},
			}
			id := srv.Spawn(wantInitial, netplay.Owner(2))

			// Tick 1: visible, full snapshot.
			if err := srv.Step(1); err != nil {
				t.Fatal(err)
			}
			cli.Poll()
			if len(spawns) != 1 {
				t.Fatalf("tick 1 spawns = %d, want 1", len(spawns))
			}

			// Tick 2: moves outside cell (0,0) -> despawned on client via delta.
			st, _ := srv.Entity(id)
			st.X = 500
			srv.Update(id, st)
			if err := srv.Step(2); err != nil {
				t.Fatal(err)
			}
			cli.Poll()
			if !slices.Equal(despawns, []netplay.EntityID{id}) {
				t.Fatalf("tick 2 despawns = %v, want [%d]", despawns, id)
			}

			// Tick 3: mutate non-position fields while out of view.
			st.Kind = 99
			st.VX = -9.5
			st.VY = 8.25
			st.Rotation = 2.5
			st.Flags = 0xCAFE
			st.Props = []byte("beta-v2-reentered")
			srv.Update(id, st)
			if err := srv.Step(3); err != nil {
				t.Fatal(err)
			}
			cli.Poll()
			if _, ok := cli.Entity(id); ok {
				t.Fatal("entity should remain absent on tick 3 while out of view")
			}

			// Tick 4: re-enters cell (0,0) while Kind/Flags/Props/VX/VY/Rotation
			// were unchanged since tick 3. Client must still receive EVERY field!
			st.X = 10
			st.Y = 20
			srv.Update(id, st)
			if err := srv.Step(4); err != nil {
				t.Fatal(err)
			}
			cli.Poll()

			if stats := srv.Stats(); stats.FullSnapshotsSent != 1 || stats.DeltaSnapshotsSent != 3 {
				t.Fatalf("stats = %+v, want 1 full + 3 deltas", stats)
			}
			if len(spawns) != 2 {
				t.Fatalf("spawns = %d, want 2 (initial + re-entry)", len(spawns))
			}
			got, ok := cli.Entity(id)
			if !ok {
				t.Fatal("entity missing after re-entry")
			}
			if got.Kind != 99 || got.X != 10 || got.Y != 20 || got.VX != -9.5 || got.VY != 8.25 ||
				got.Rotation != 2.5 || got.Flags != 0xCAFE || !bytes.Equal(got.Props, []byte("beta-v2-reentered")) ||
				got.Owner != 2 {
				t.Fatalf("re-entered entity = %+v, want full state %+v", got, st)
			}
		})
	}
}

func TestInterestPrunedBaselineFallbackAndLateJoin(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvDrop := &dropPeerTransport{
		Transport: hub.AddPeer(1),
		dropTo:    make(map[netplay.PeerID]bool),
	}
	cliA := netplay.NewClientWorld(hub.AddPeer(2), 1)
	cliB := netplay.NewClientWorld(hub.AddPeer(3), 1)

	srv := netplay.NewServerWorld(srvDrop)
	grid := &netplay.GridInterest{
		CellSize: 100,
		Radius:   1,
		Focus: func(peer netplay.PeerID) (float32, float32, bool) {
			switch peer {
			case 2:
				return 0, 0, true
			case 3:
				return 1000, 0, true
			case 4:
				return 2000, 0, true
			default:
				return 0, 0, false
			}
		},
		Always: func(e netplay.EntityState) bool { return e.Kind == 999 },
	}
	srv.SetInterestProvider(grid)

	globalID := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 999, X: 9999, Flags: 1}})
	nearA := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 10, Y: 10, Props: []byte("A")}})
	nearB := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 2, X: 1010, Y: 10, Props: []byte("B")}})
	nearC := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 3, X: 2010, Y: 10, Props: []byte("C")}})

	// Tick 1: both A and B get filtered full snapshots and ack.
	if err := srv.Step(1); err != nil {
		t.Fatal(err)
	}
	cliA.Poll()
	cliB.Poll()
	if _, ok := cliA.Entity(nearA); !ok {
		t.Fatal("cliA missing nearA")
	}
	if _, ok := cliA.Entity(nearB); ok {
		t.Fatal("cliA should not see nearB")
	}
	if _, ok := cliA.Entity(globalID); !ok {
		t.Fatal("cliA missing globalID")
	}

	// Cut off peer A for 140 ticks (> defaultSnapshotHistory=128) so its acked tick 1 is pruned.
	srvDrop.dropTo[2] = true
	for tick := uint32(2); tick <= 145; tick++ {
		st, _ := srv.Entity(nearA)
		st.X = float32(tick % 50)
		st.Flags = tick
		srv.Update(nearA, st)

		gs, _ := srv.Entity(globalID)
		gs.Flags = tick
		srv.Update(globalID, gs)

		if err := srv.Step(tick); err != nil {
			t.Fatalf("Step(%d): %v", tick, err)
		}
		cliB.Poll()
	}

	// Late join peer C at tick 146 while also restoring peer A (pruned baseline).
	cliC := netplay.NewClientWorld(hub.AddPeer(4), 1)
	srvDrop.dropTo[2] = false
	fullBefore := srv.Stats().FullSnapshotsSent
	deltaBefore := srv.Stats().DeltaSnapshotsSent

	if err := srv.Step(146); err != nil {
		t.Fatal(err)
	}
	if got := cliA.Poll(); got != 1 {
		t.Fatalf("cliA.Poll(146) = %d, want 1 (pruned-baseline fallback full snapshot)", got)
	}
	if got := cliB.Poll(); got != 1 {
		t.Fatalf("cliB.Poll(146) = %d, want 1", got)
	}
	if got := cliC.Poll(); got != 1 {
		t.Fatalf("cliC.Poll(146) = %d, want 1 (late join full snapshot)", got)
	}

	// Peer A (pruned) and Peer C (late join) got full snapshots; Peer B got delta.
	if got := srv.Stats().FullSnapshotsSent - fullBefore; got != 2 {
		t.Fatalf("tick 146 full snapshots = %d, want 2", got)
	}
	if got := srv.Stats().DeltaSnapshotsSent - deltaBefore; got != 1 {
		t.Fatalf("tick 146 delta snapshots = %d, want 1", got)
	}

	// Verify each peer received ONLY its visible subset.
	if e, ok := cliA.Entity(nearA); !ok || e.Flags != 145 {
		t.Fatalf("cliA nearA = %+v, %v", e, ok)
	}
	if _, ok := cliA.Entity(nearB); ok {
		t.Fatal("cliA leaked nearB on pruned-baseline fallback")
	}
	if _, ok := cliA.Entity(nearC); ok {
		t.Fatal("cliA leaked nearC on pruned-baseline fallback")
	}
	if _, ok := cliC.Entity(nearC); !ok {
		t.Fatal("cliC missing nearC")
	}
	if _, ok := cliC.Entity(globalID); !ok {
		t.Fatal("cliC missing globalID")
	}
	if _, ok := cliC.Entity(nearA); ok {
		t.Fatal("cliC leaked nearA")
	}
	if _, ok := cliC.Entity(nearB); ok {
		t.Fatal("cliC leaked nearB")
	}

	// Tick 147: all 3 peers should now receive deltas.
	deltaBefore = srv.Stats().DeltaSnapshotsSent
	if err := srv.Step(147); err != nil {
		t.Fatal(err)
	}
	cliA.Poll()
	cliB.Poll()
	cliC.Poll()
	if got := srv.Stats().DeltaSnapshotsSent - deltaBefore; got != 3 {
		t.Fatalf("tick 147 deltas = %d, want 3", got)
	}
}

func TestInterestPacketLossAndResyncConvergence(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{LossRate: 0.25, Seed: 1325})
	srv := netplay.NewServerWorld(hub.AddPeer(1))
	cliA := netplay.NewClientWorld(hub.AddPeer(2), 1)
	cliB := netplay.NewClientWorld(hub.AddPeer(3), 1)

	grid := &netplay.GridInterest{
		CellSize: 100,
		Radius:   1,
		Focus: func(peer netplay.PeerID) (float32, float32, bool) {
			if peer == 2 {
				return 0, 0, true
			}
			return 400, 0, true
		},
		Always: func(e netplay.EntityState) bool { return e.Kind == 100 },
	}
	srv.SetInterestProvider(grid)

	ids := make([]netplay.EntityID, 20)
	for i := range ids {
		kind := uint16(1)
		if i == 0 {
			kind = 100
		}
		ids[i] = srv.Spawn(netplay.EntityState{
			ComponentState: netplay.ComponentState{
				Kind:  kind,
				X:     float32(i * 40),
				Y:     0,
				Props: []byte{byte(i)},
			},
		})
	}

	// Step through 60 lossy ticks with entities oscillating across radii.
	for tick := uint32(1); tick <= 60; tick++ {
		for i, id := range ids {
			st, _ := srv.Entity(id)
			st.X = float32(((i*37 + int(tick)*29) % 700) - 100)
			st.Flags = tick
			srv.Update(id, st)
		}
		if err := srv.Step(tick); err != nil {
			t.Fatalf("Step(%d): %v", tick, err)
		}
		cliA.Poll()
		cliB.Poll()
	}

	// Run 25 additional ticks so any dropped packet is superseded and acknowledged.
	for tick := uint32(61); tick <= 85; tick++ {
		if err := srv.Step(tick); err != nil {
			t.Fatalf("Step(%d): %v", tick, err)
		}
		cliA.Poll()
		cliB.Poll()
	}

	for _, pair := range []struct {
		peer netplay.PeerID
		cli  *netplay.ClientWorld
	}{{2, cliA}, {3, cliB}} {
		for _, want := range srv.Entities() {
			vis := grid.Visible(pair.peer, want)
			got, ok := pair.cli.Entity(want.ID)
			if vis && !ok {
				t.Fatalf("peer %d missing visible entity %d (X=%v)", pair.peer, want.ID, want.X)
			}
			if !vis && ok {
				t.Fatalf("peer %d has invisible entity %d (X=%v)", pair.peer, want.ID, want.X)
			}
			if vis && (got.X != want.X || got.Flags != want.Flags || !bytes.Equal(got.Props, want.Props)) {
				t.Fatalf("peer %d entity %d = %+v, want %+v", pair.peer, want.ID, got, want)
			}
		}
	}
}

func TestInterestFilterTransitionsAndInFlightAck(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewServerWorld(hub.AddPeer(1))
	cli := netplay.NewClientWorld(hub.AddPeer(2), 1)

	e1 := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 10}})
	e2 := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 2, X: 500}})
	e3 := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 3, X: 900}})

	// Start unfiltered: client receives all 3 entities and acks tick 1.
	if err := srv.Step(1); err != nil {
		t.Fatal(err)
	}
	cli.Poll()
	checkClientMatches(t, srv, cli)

	// Transition 1: unfiltered -> filtered (only X < 100).
	srv.SetInterest(func(_ netplay.PeerID, e netplay.EntityState) bool { return e.X < 100 })
	if err := srv.Step(2); err != nil {
		t.Fatal(err)
	}
	cli.Poll()
	if _, ok := cli.Entity(e1); !ok {
		t.Fatal("missing e1 after enabling filter")
	}
	if _, ok := cli.Entity(e2); ok {
		t.Fatal("e2 should be gone after enabling filter")
	}
	if _, ok := cli.Entity(e3); ok {
		t.Fatal("e3 should be gone after enabling filter")
	}

	// Transition 2: filtered -> different filter (only X >= 400 && X < 600).
	// Notice ack(2) is already in flight; tick 3 uses delta from {e1} -> {e2}.
	srv.SetInterest(func(_ netplay.PeerID, e netplay.EntityState) bool { return e.X >= 400 && e.X < 600 })
	if err := srv.Step(3); err != nil {
		t.Fatal(err)
	}
	cli.Poll()
	if _, ok := cli.Entity(e1); ok {
		t.Fatal("e1 should despawn on filter change")
	}
	if _, ok := cli.Entity(e2); !ok {
		t.Fatal("e2 should appear on filter change")
	}

	// Transition 3: filtered -> unfiltered while ack(3) from filtered tick 3 is STILL in flight!
	srv.SetInterest(nil)
	if err := srv.Step(4); err != nil {
		t.Fatal(err)
	}
	cli.Poll()
	// Client MUST receive all 3 entities (server must not diff unfiltered tick 4 against filtered tick 3).
	checkClientMatches(t, srv, cli)
}

func TestInterestToggleOnOffOnWithLateAcks(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewServerWorld(hub.AddPeer(1))
	cliT := hub.AddPeer(2)
	cli := netplay.NewClientWorld(cliT, 1)

	e1 := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 10}})
	e2 := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 2, X: 500}})
	e3 := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 3, X: 900}})

	// Start ON (tick 1): only e1 is visible.
	onlyNear := func(_ netplay.PeerID, e netplay.EntityState) bool { return e.X < 100 }
	srv.SetInterest(onlyNear)
	if err := srv.Step(1); err != nil {
		t.Fatal(err)
	}
	cli.Poll()
	if _, ok := cli.Entity(e1); !ok {
		t.Fatal("missing e1 on filtered tick 1")
	}
	if _, ok := cli.Entity(e2); ok {
		t.Fatal("e2 leaked on filtered tick 1")
	}

	// Toggle OFF (tick 2) while ack(1) from filtered tick 1 is still in flight.
	srv.SetInterest(nil)
	fullBefore := srv.Stats().FullSnapshotsSent
	if err := srv.Step(2); err != nil {
		t.Fatal(err)
	}
	if got := srv.Stats().FullSnapshotsSent - fullBefore; got != 1 {
		t.Fatalf("expected unfiltered full snapshot on ON->OFF transition, got %d full snapshots", got)
	}
	cli.Poll()
	checkClientMatches(t, srv, cli)

	// Toggle ON again (tick 3) while ack(2) from unfiltered tick 2 is in flight.
	onlyMid := func(_ netplay.PeerID, e netplay.EntityState) bool { return e.X >= 400 && e.X < 600 }
	srv.SetInterest(onlyMid)
	fullBefore = srv.Stats().FullSnapshotsSent
	if err := srv.Step(3); err != nil {
		t.Fatal(err)
	}
	if got := srv.Stats().FullSnapshotsSent - fullBefore; got != 1 {
		t.Fatalf("expected filtered full snapshot on OFF->ON transition, got %d full snapshots", got)
	}
	cli.Poll()
	if _, ok := cli.Entity(e1); ok {
		t.Fatal("e1 should be absent after OFF->ON transition")
	}
	if _, ok := cli.Entity(e2); !ok {
		t.Fatal("e2 missing after OFF->ON transition")
	}
	if _, ok := cli.Entity(e3); ok {
		t.Fatal("e3 should be absent after OFF->ON transition")
	}

	// Tick 4 stays ON and resumes deltas from filtered tick 3.
	st, _ := srv.Entity(e2)
	st.X = 520
	srv.Update(e2, st)
	deltaBefore := srv.Stats().DeltaSnapshotsSent
	if err := srv.Step(4); err != nil {
		t.Fatal(err)
	}
	if got := srv.Stats().DeltaSnapshotsSent - deltaBefore; got != 1 {
		t.Fatalf("expected delta snapshot on tick 4, got %d", got)
	}
	cli.Poll()
	if got, ok := cli.Entity(e2); !ok || got.X != 520 {
		t.Fatalf("e2 after tick 4 = %+v, %v; want X=520", got, ok)
	}
}

func TestInterestDespawnSimultaneousWithLeave(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewServerWorld(hub.AddPeer(1))
	cli := netplay.NewClientWorld(hub.AddPeer(2), 1)

	grid := &netplay.GridInterest{
		CellSize: 100,
		Radius:   0,
		Focus:    func(netplay.PeerID) (float32, float32, bool) { return 50, 50, true },
	}
	srv.SetInterestProvider(grid)

	var despawns []netplay.EntityID
	cli.OnDespawn = func(id netplay.EntityID) { despawns = append(despawns, id) }

	id := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 20, Y: 20}})
	if err := srv.Step(1); err != nil {
		t.Fatal(err)
	}
	cli.Poll()
	if _, ok := cli.Entity(id); !ok {
		t.Fatal("missing entity on tick 1")
	}

	// Move outside interest AND despawn on the server before tick 2.
	st, _ := srv.Entity(id)
	st.X = 500
	srv.Update(id, st)
	srv.Despawn(id)

	if err := srv.Step(2); err != nil {
		t.Fatal(err)
	}
	cli.Poll()
	if !slices.Equal(despawns, []netplay.EntityID{id}) {
		t.Fatalf("tick 2 despawns = %v, want [%d]", despawns, id)
	}

	// Subsequent ticks must not re-emit a duplicate despawn.
	if err := srv.Step(3); err != nil {
		t.Fatal(err)
	}
	cli.Poll()
	if len(despawns) != 1 {
		t.Fatalf("tick 3 despawns = %v, want single despawn", despawns)
	}
}

func TestInterestClientOwnedLeaveAndReenter(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewServerWorld(hub.AddPeer(1))
	cliOwner := netplay.NewClientWorld(hub.AddPeer(2), 1)
	cliNear := netplay.NewClientWorld(hub.AddPeer(3), 1)
	cliFar := netplay.NewClientWorld(hub.AddPeer(4), 1)

	grid := &netplay.GridInterest{
		CellSize: 100,
		Radius:   0,
		Focus: func(peer netplay.PeerID) (float32, float32, bool) {
			switch peer {
			case 2, 3:
				return 50, 50, true
			case 4:
				return 550, 50, true
			default:
				return 0, 0, false
			}
		},
	}
	srv.SetInterestProvider(grid)
	srv.OnOwnerUpdate = func(_ netplay.PeerID, _ netplay.EntityID, next *netplay.EntityState) bool {
		if next.X > 90 {
			next.X = 90
		}
		return true
	}

	var ownerSpawns, ownerDespawns int
	cliOwner.OnSpawn = func(netplay.EntityState) { ownerSpawns++ }
	cliOwner.OnDespawn = func(netplay.EntityID) { ownerDespawns++ }

	id := srv.Spawn(netplay.EntityState{
		ComponentState: netplay.ComponentState{Kind: 5, X: 20, Y: 20, Flags: 1},
	}, netplay.Owner(2))

	// Tick 1: owner and near peer see entity; far peer does not.
	if err := srv.Step(1); err != nil {
		t.Fatal(err)
	}
	cliOwner.Poll()
	cliNear.Poll()
	cliFar.Poll()
	if !cliOwner.Owns(id) {
		t.Fatal("owner client does not own entity after tick 1")
	}
	if _, ok := cliNear.Entity(id); !ok {
		t.Fatal("near client missing entity on tick 1")
	}
	if _, ok := cliFar.Entity(id); ok {
		t.Fatal("far client leaked client-owned entity on tick 1")
	}

	// Owner publishes clamped X=120 -> server clamps to 90 and corrects owner; near sees 90; far still sees nothing.
	if !cliOwner.Publish(id, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 5, X: 120, Y: 20, Flags: 1}}) {
		t.Fatal("owner Publish failed")
	}
	if err := srv.Step(2); err != nil {
		t.Fatal(err)
	}
	cliOwner.Poll()
	cliNear.Poll()
	cliFar.Poll()
	if got, ok := cliOwner.Entity(id); !ok || got.X != 90 {
		t.Fatalf("owner entity after clamp = %+v, %v; want X=90", got, ok)
	}
	if got, ok := cliNear.Entity(id); !ok || got.X != 90 {
		t.Fatalf("near entity after owner update = %+v, %v; want X=90", got, ok)
	}
	if _, ok := cliFar.Entity(id); ok {
		t.Fatal("far client leaked entity on tick 2")
	}

	// Server teleports owned entity out of peer 2's interest into peer 4's cell.
	st, _ := srv.Entity(id)
	st.X = 520
	st.Flags = 99
	srv.Update(id, st)
	if err := srv.Step(3); err != nil {
		t.Fatal(err)
	}
	cliOwner.Poll()
	cliNear.Poll()
	cliFar.Poll()
	if cliOwner.Owns(id) {
		t.Fatal("owner client should not report Owns while entity left its interest")
	}
	if ownerDespawns != 1 {
		t.Fatalf("ownerDespawns = %d, want 1", ownerDespawns)
	}
	if got, ok := cliFar.Entity(id); !ok || got.X != 520 || got.Owner != 2 || got.Flags != 99 {
		t.Fatalf("far client entity on enter = %+v, %v; want X=520 Owner=2 Flags=99", got, ok)
	}

	// Entity re-enters peer 2's interest: owner client regains full state, Owner==2, and can Publish again.
	st.X = 30
	st.Flags = 100
	srv.Update(id, st)
	if err := srv.Step(4); err != nil {
		t.Fatal(err)
	}
	cliOwner.Poll()
	cliNear.Poll()
	cliFar.Poll()
	if !cliOwner.Owns(id) {
		t.Fatal("owner client did not regain ownership on re-entry")
	}
	if ownerSpawns != 2 {
		t.Fatalf("ownerSpawns = %d, want 2", ownerSpawns)
	}
	if got, ok := cliOwner.Entity(id); !ok || got.X != 30 || got.Flags != 100 || got.Owner != 2 {
		t.Fatalf("owner entity on re-entry = %+v, %v; want X=30 Flags=100 Owner=2", got, ok)
	}
	if !cliOwner.Publish(id, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 5, X: 45, Y: 20, Flags: 100}}) {
		t.Fatal("owner Publish after re-entry failed")
	}
	if err := srv.Step(5); err != nil {
		t.Fatal(err)
	}
	cliOwner.Poll()
	cliNear.Poll()
	if got, ok := cliNear.Entity(id); !ok || got.X != 45 {
		t.Fatalf("near entity after re-entry Publish = %+v, %v; want X=45", got, ok)
	}
}

func TestInterestMaxSnapshotSizeSplitAndPeerBudget(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvT := &packetLimit{Transport: hub.AddPeer(1), max: 512}
	cliA := netplay.NewClientWorld(hub.AddPeer(2), 1)
	cliB := netplay.NewClientWorld(hub.AddPeer(3), 1)

	srv := netplay.NewServerWorld(srvT)
	srv.SetMaxSnapshotSize(512)
	srv.SetPeerBudget(4096, 60)
	srv.SetInterest(func(peer netplay.PeerID, e netplay.EntityState) bool {
		if peer == 2 {
			return e.Kind == 1
		}
		return e.Kind == 2
	})

	for i := range 20 {
		e := bigEntity(i, byte('a'+i%26))
		if i < 10 {
			e.Kind = 1
		} else {
			e.Kind = 2
		}
		srv.Spawn(e)
	}

	// Tick 1: both peers get distinct split full snapshots (never shared fullParts!).
	if err := srv.Step(1); err != nil {
		t.Fatalf("Step(1): %v", err)
	}
	if srvT.largest > 512 {
		t.Fatalf("largest packet = %d, exceeds 512", srvT.largest)
	}
	if got := cliA.Poll(); got != 1 {
		t.Fatalf("cliA.Poll(1) = %d, want 1", got)
	}
	if got := cliB.Poll(); got != 1 {
		t.Fatalf("cliB.Poll(1) = %d, want 1", got)
	}

	for _, e := range srv.Entities() {
		_, inA := cliA.Entity(e.ID)
		_, inB := cliB.Entity(e.ID)
		if e.Kind == 1 && (!inA || inB) {
			t.Fatalf("entity %d (Kind 1): inA=%v inB=%v, want true/false", e.ID, inA, inB)
		}
		if e.Kind == 2 && (inA || !inB) {
			t.Fatalf("entity %d (Kind 2): inA=%v inB=%v, want false/true", e.ID, inA, inB)
		}
	}

	// Mutate entities and step until budget admits updates for both peers.
	for tick := uint32(2); tick <= 60; tick++ {
		if tick == 2 {
			for _, e := range srv.Entities() {
				e.X += 100
				srv.Update(e.ID, e)
			}
		}
		if err := srv.Step(tick); err != nil {
			t.Fatalf("Step(%d): %v", tick, err)
		}
		cliA.Poll()
		cliB.Poll()
	}
	for _, e := range srv.Entities() {
		if e.Kind == 1 {
			got, ok := cliA.Entity(e.ID)
			if !ok || got.X != e.X {
				t.Fatalf("cliA entity %d = %+v, %v; want X=%v", e.ID, got, ok, e.X)
			}
		} else {
			got, ok := cliB.Entity(e.ID)
			if !ok || got.X != e.X {
				t.Fatalf("cliB entity %d = %+v, %v; want X=%v", e.ID, got, ok, e.X)
			}
		}
	}
}

func TestInterestNilByteIdentical(t *testing.T) {
	run := func(setNilMode int) []capturedPacket {
		hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
		capT := &captureTransport{Transport: hub.AddPeer(1)}
		cliA := netplay.NewClientWorld(hub.AddPeer(2), 1)
		cliB := netplay.NewClientWorld(hub.AddPeer(3), 1)

		srv := netplay.NewServerWorld(capT)
		srv.SetEpoch(0x12345678)
		srv.SetMaxSnapshotSize(400)
		switch setNilMode {
		case 1:
			srv.SetInterest(nil)
		case 2:
			srv.SetInterestProvider(nil)
		}

		ids := make([]netplay.EntityID, 12)
		for i := range ids {
			ids[i] = srv.Spawn(bigEntity(i, byte('a'+i)))
		}
		for tick := uint32(1); tick <= 15; tick++ {
			if tick == 4 {
				srv.Despawn(ids[0])
			}
			if tick == 6 {
				srv.Spawn(bigEntity(99, 'z'))
			}
			for _, id := range ids[1:5] {
				st, _ := srv.Entity(id)
				st.X += float32(tick)
				srv.Update(id, st)
			}
			if err := srv.Step(tick); err != nil {
				t.Fatalf("Step(%d): %v", tick, err)
			}
			cliA.Poll()
			if tick != 3 { // skip polling B on tick 3 to vary acked ticks across peers
				cliB.Poll()
			}
		}
		return capT.sent
	}

	baseline := run(0)
	for _, mode := range []int{1, 2} {
		got := run(mode)
		if len(got) != len(baseline) {
			t.Fatalf("mode %d: sent %d packets, want %d", mode, len(got), len(baseline))
		}
		for i := range baseline {
			if got[i].to != baseline[i].to || got[i].ch != baseline[i].ch || !bytes.Equal(got[i].payload, baseline[i].payload) {
				t.Fatalf("mode %d packet %d differs:\ngot:  to=%d ch=%d bytes=%x\nwant: to=%d ch=%d bytes=%x",
					mode, i, got[i].to, got[i].ch, got[i].payload, baseline[i].to, baseline[i].ch, baseline[i].payload)
			}
		}
	}
}

func TestGridInterestEdgeCasesAndParity(t *testing.T) {
	nan32 := float32(math.NaN())
	posInf := float32(math.Inf(1))
	negInf := float32(math.Inf(-1))

	// Nil receiver safety.
	var nilGrid *netplay.GridInterest
	if nilGrid.Visible(1, netplay.EntityState{}) {
		t.Fatal("nil GridInterest.Visible returned true")
	}
	nilGrid.Prepare([]netplay.EntityState{{ID: 1}})
	if got := nilGrid.Query(1, nil); len(got) != 0 {
		t.Fatalf("nil GridInterest.Query = %v, want empty", got)
	}

	// Negative floor semantics: CellSize=100 -> [-100, 0) is cell -1, [0, 100) is cell 0.
	gFloor := &netplay.GridInterest{
		CellSize: 100,
		Radius:   0,
		Focus:    func(netplay.PeerID) (float32, float32, bool) { return -0.001, -100, true }, // cell (-1, -1)
	}
	cases := []struct {
		x, y float32
		want bool
	}{
		{-100, -100, true}, // exact lower corner of cell (-1,-1)
		{-0.001, -0.001, true},
		{0, -50, false},       // cell (0,-1)
		{-100.01, -50, false}, // cell (-2,-1)
		{-50, 0, false},       // cell (-1,0)
		{nan32, -50, false},
		{-50, posInf, false},
		{negInf, -50, false},
		{1e30, 0, false}, // exceeds int64 cell index
	}
	for _, c := range cases {
		e := netplay.EntityState{ID: 1, ComponentState: netplay.ComponentState{X: c.x, Y: c.y}}
		if got := gFloor.Visible(2, e); got != c.want {
			t.Errorf("Visible(%v,%v) = %v, want %v", c.x, c.y, got, c.want)
		}
	}

	// Invalid CellSize, negative Radius, nil Focus, ok==false, non-finite Focus: only Always visible.
	alwaysFn := func(e netplay.EntityState) bool { return e.Kind == 77 }
	alwaysEnt := netplay.EntityState{ID: 1, ComponentState: netplay.ComponentState{Kind: 77, X: nan32, Y: posInf}}
	normalEnt := netplay.EntityState{ID: 2, ComponentState: netplay.ComponentState{Kind: 1, X: 0, Y: 0}}
	for _, tc := range []struct {
		name string
		g    *netplay.GridInterest
	}{
		{"CellSizeZero", &netplay.GridInterest{CellSize: 0, Radius: 1, Focus: func(netplay.PeerID) (float32, float32, bool) { return 0, 0, true }, Always: alwaysFn}},
		{"CellSizeNeg", &netplay.GridInterest{CellSize: -50, Radius: 1, Focus: func(netplay.PeerID) (float32, float32, bool) { return 0, 0, true }, Always: alwaysFn}},
		{"CellSizeNaN", &netplay.GridInterest{CellSize: nan32, Radius: 1, Focus: func(netplay.PeerID) (float32, float32, bool) { return 0, 0, true }, Always: alwaysFn}},
		{"CellSizeInf", &netplay.GridInterest{CellSize: posInf, Radius: 1, Focus: func(netplay.PeerID) (float32, float32, bool) { return 0, 0, true }, Always: alwaysFn}},
		{"RadiusNeg", &netplay.GridInterest{CellSize: 100, Radius: -1, Focus: func(netplay.PeerID) (float32, float32, bool) { return 0, 0, true }, Always: alwaysFn}},
		{"NilFocus", &netplay.GridInterest{CellSize: 100, Radius: 1, Focus: nil, Always: alwaysFn}},
		{"FocusFalse", &netplay.GridInterest{CellSize: 100, Radius: 1, Focus: func(netplay.PeerID) (float32, float32, bool) { return 0, 0, false }, Always: alwaysFn}},
		{"FocusNaN", &netplay.GridInterest{CellSize: 100, Radius: 1, Focus: func(netplay.PeerID) (float32, float32, bool) { return nan32, 0, true }, Always: alwaysFn}},
		{"FocusInf", &netplay.GridInterest{CellSize: 100, Radius: 1, Focus: func(netplay.PeerID) (float32, float32, bool) { return 0, negInf, true }, Always: alwaysFn}},
		{"FocusHuge", &netplay.GridInterest{CellSize: 1, Radius: 1, Focus: func(netplay.PeerID) (float32, float32, bool) { return 1e30, 0, true }, Always: alwaysFn}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.g.Visible(2, alwaysEnt) {
				t.Fatal("Always entity should be visible")
			}
			if tc.g.Visible(2, normalEnt) {
				t.Fatal("normal entity should not be visible")
			}
			tc.g.Prepare([]netplay.EntityState{alwaysEnt, normalEnt})
			got := tc.g.Query(2, nil)
			if !slices.Equal(got, []netplay.EntityID{1}) {
				t.Fatalf("Query = %v, want [1]", got)
			}
		})
	}

	// Huge Radius must not hang or overflow, and must match Visible.
	hugeGrid := &netplay.GridInterest{
		CellSize: 100,
		Radius:   math.MaxInt,
		Focus:    func(netplay.PeerID) (float32, float32, bool) { return -50000, 50000, true },
		Always:   alwaysFn,
	}
	hugeEnts := []netplay.EntityState{
		alwaysEnt,
		{ID: 2, ComponentState: netplay.ComponentState{X: -1e6, Y: 1e6}},
		{ID: 3, ComponentState: netplay.ComponentState{X: 1e6, Y: -1e6}},
		{ID: 4, ComponentState: netplay.ComponentState{X: nan32, Y: 0}},
	}
	hugeGrid.Prepare(hugeEnts)
	gotHuge := hugeGrid.Query(2, nil)
	slices.Sort(gotHuge)
	if !slices.Equal(gotHuge, []netplay.EntityID{1, 2, 3}) {
		t.Fatalf("huge Radius Query = %v, want [1 2 3]", gotHuge)
	}

	// Tiny CellSize (1e-38, SmallestNonzeroFloat32) must not overflow float->int64,
	// and Always entities inside the peer's focus cell must never duplicate in Query.
	for _, cs := range []float32{1e-38, math.SmallestNonzeroFloat32} {
		tiny := &netplay.GridInterest{
			CellSize: cs,
			Radius:   1,
			Focus:    func(netplay.PeerID) (float32, float32, bool) { return 0, 0, true },
			Always:   alwaysFn,
		}
		tinyEnts := []netplay.EntityState{
			{ID: 1, ComponentState: netplay.ComponentState{Kind: 77, X: 0, Y: 0}},  // Always AND inside cell (0,0)
			{ID: 2, ComponentState: netplay.ComponentState{Kind: 1, X: 0, Y: 0}},   // cell (0,0)
			{ID: 3, ComponentState: netplay.ComponentState{Kind: 1, X: cs, Y: 0}},  // cell (1,0)
			{ID: 4, ComponentState: netplay.ComponentState{Kind: 1, X: 1.0, Y: 0}}, // overflows int64 cell index
		}
		tiny.Prepare(tinyEnts)
		gotTiny := tiny.Query(2, nil)
		slices.Sort(gotTiny)
		if !slices.Equal(gotTiny, []netplay.EntityID{1, 2, 3}) {
			t.Fatalf("CellSize=%g Query = %v, want [1 2 3] (no duplicates, no int64 wrap)", cs, gotTiny)
		}
		for _, e := range tinyEnts {
			want := e.ID != 4
			if got := tiny.Visible(2, e); got != want {
				t.Fatalf("CellSize=%g Visible(id=%d) = %v, want %v", cs, e.ID, got, want)
			}
		}
	}

	// Focus at exact int64 boundary cell (-2^63) with Radius=1 must not underflow int64.
	minInt64F32 := float32(-0x1p63) // -9223372036854775808, exact in float32 & int64
	nearMaxInt64F32 := math.Nextafter32(float32(0x1p63), 0)
	boundGrid := &netplay.GridInterest{
		CellSize: 1,
		Radius:   1,
		Focus:    func(netplay.PeerID) (float32, float32, bool) { return minInt64F32, 0, true },
		Always:   alwaysFn,
	}
	boundEnts := []netplay.EntityState{
		{ID: 1, ComponentState: netplay.ComponentState{Kind: 77, X: minInt64F32, Y: 0}},
		{ID: 2, ComponentState: netplay.ComponentState{Kind: 1, X: minInt64F32, Y: 0}},
		{ID: 3, ComponentState: netplay.ComponentState{Kind: 1, X: nearMaxInt64F32, Y: 0}},
	}
	boundGrid.Prepare(boundEnts)
	gotBound := boundGrid.Query(2, nil)
	slices.Sort(gotBound)
	if !slices.Equal(gotBound, []netplay.EntityID{1, 2}) {
		t.Fatalf("minInt64 boundary Query = %v, want [1 2]", gotBound)
	}
	if boundGrid.Visible(2, boundEnts[2]) {
		t.Fatal("entity near +2^63 should not be visible from -2^63 focus with Radius=1")
	}

	// Randomized parity check: Prepare+Query vs brute-force Visible across radii.
	rng := rand.New(rand.NewPCG(1325, 42))
	entities := make([]netplay.EntityState, 400)
	for i := range entities {
		e := netplay.EntityState{
			ID: netplay.EntityID(i + 1),
			ComponentState: netplay.ComponentState{
				Kind: uint16(i % 20),
				X:    float32(rng.IntN(4000) - 2000),
				Y:    float32(rng.IntN(4000) - 2000),
			},
		}
		if i%50 == 0 {
			e.X = nan32
		}
		entities[i] = e
	}
	focuses := make(map[netplay.PeerID][2]float32)
	for p := netplay.PeerID(2); p <= 21; p++ {
		focuses[p] = [2]float32{float32(rng.IntN(4000) - 2000), float32(rng.IntN(4000) - 2000)}
	}

	for _, radius := range []int{-1, 0, 1, 2, 5, 100000} {
		g := &netplay.GridInterest{
			CellSize: 128,
			Radius:   radius,
			Focus: func(peer netplay.PeerID) (float32, float32, bool) {
				if peer == 21 {
					return 0, 0, false
				}
				f, ok := focuses[peer]
				return f[0], f[1], ok
			},
			Always: func(e netplay.EntityState) bool { return e.Kind == 0 },
		}
		g.Prepare(entities)
		var buf []netplay.EntityID
		for p := netplay.PeerID(2); p <= 21; p++ {
			got := g.Query(p, buf[:0])
			slices.Sort(got)
			// Verify no duplicates.
			for i := 1; i < len(got); i++ {
				if got[i] == got[i-1] {
					t.Fatalf("radius=%d peer=%d duplicate ID %d in Query", radius, p, got[i])
				}
			}
			var want []netplay.EntityID
			for _, e := range entities {
				if g.Visible(p, e) {
					want = append(want, e.ID)
				}
			}
			if !slices.Equal(got, want) {
				t.Fatalf("radius=%d peer=%d parity mismatch: got %d IDs, want %d IDs", radius, p, len(got), len(want))
			}
			buf = got
		}
	}

	// Wire byte parity between SetInterestProvider(grid) and SetInterest(grid.Visible).
	runWire := func(useProvider bool) []capturedPacket {
		hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
		capT := &captureTransport{Transport: hub.AddPeer(1)}
		cliA := netplay.NewClientWorld(hub.AddPeer(2), 1)
		cliB := netplay.NewClientWorld(hub.AddPeer(3), 1)
		srv := netplay.NewServerWorld(capT)
		srv.SetEpoch(777)
		g := &netplay.GridInterest{
			CellSize: 100,
			Radius:   1,
			Focus: func(peer netplay.PeerID) (float32, float32, bool) {
				if peer == 2 {
					return 0, 0, true
				}
				return 300, 0, true
			},
			Always: func(e netplay.EntityState) bool { return e.Kind == 9 },
		}
		if useProvider {
			srv.SetInterestProvider(g)
		} else {
			srv.SetInterest(g.Visible)
		}
		for i := range 30 {
			srv.Spawn(netplay.EntityState{
				ComponentState: netplay.ComponentState{
					Kind: uint16(i % 10),
					X:    float32(i*35 - 200),
					Y:    float32((i%5)*40 - 80),
				},
			})
		}
		for tick := uint32(1); tick <= 6; tick++ {
			for _, e := range srv.Entities() {
				e.X += 40
				srv.Update(e.ID, e)
			}
			if err := srv.Step(tick); err != nil {
				t.Fatal(err)
			}
			cliA.Poll()
			cliB.Poll()
		}
		return capT.sent
	}
	pProv := runWire(true)
	pPred := runWire(false)
	if len(pProv) != len(pPred) {
		t.Fatalf("packet count mismatch: provider=%d predicate=%d", len(pProv), len(pPred))
	}
	for i := range pProv {
		if pProv[i].to != pPred[i].to || !bytes.Equal(pProv[i].payload, pPred[i].payload) {
			t.Fatalf("packet %d differs between SetInterestProvider and SetInterest(g.Visible)", i)
		}
	}
}

// benchAckTransport is a zero-overhead Transport for ServerWorld benchmarks
// that records bytes sent and returns immediate snapshot acks for every peer
// so ServerWorld stays on its steady-state delta path without spending benchmark
// time decoding 64 ClientWorlds.
type benchAckTransport struct {
	localID netplay.PeerID
	peers   []netplay.PeerID
	inbox   []netplay.Packet
	epoch   uint32
}

func (t *benchAckTransport) Send(to netplay.PeerID, _ netplay.Channel, payload []byte) error {
	// Parse full (1) or delta (2) or part (5) tick after 5-byte header and enqueue ack.
	if len(payload) > 5 {
		typ := payload[0] & 0x0f
		if typ == 1 || typ == 2 {
			if tick, n := binary.Uvarint(payload[5:]); n > 0 {
				t.enqueueAck(to, uint32(tick))
			}
		} else if typ == 5 {
			// For split full snapshots, ack on the final part (index == total-1).
			src := payload[5:]
			if tick, n1 := binary.Uvarint(src); n1 > 0 {
				src = src[n1:]
				if idx, n2 := binary.Uvarint(src); n2 > 0 {
					src = src[n2:]
					if total, n3 := binary.Uvarint(src); n3 > 0 && idx+1 == total {
						t.enqueueAck(to, uint32(tick))
					}
				}
			}
		}
	}
	return nil
}

func (t *benchAckTransport) enqueueAck(from netplay.PeerID, tick uint32) {
	ack := make([]byte, 0, 10)
	ack = append(ack, byte(netplay.ReplicationVersion<<4|3))
	ack = binary.LittleEndian.AppendUint32(ack, t.epoch)
	ack = binary.AppendUvarint(ack, uint64(tick))
	t.inbox = append(t.inbox, netplay.Packet{From: from, Channel: netplay.ChannelUnreliable, Payload: ack})
}

func (t *benchAckTransport) Recv() (netplay.Packet, bool) {
	if len(t.inbox) == 0 {
		return netplay.Packet{}, false
	}
	p := t.inbox[0]
	t.inbox = t.inbox[1:]
	if len(t.inbox) == 0 {
		t.inbox = t.inbox[:0]
	}
	return p, true
}

func (t *benchAckTransport) LocalID() netplay.PeerID { return t.localID }
func (t *benchAckTransport) Peers() []netplay.PeerID { return t.peers }
func (t *benchAckTransport) Close() error            { return nil }

// BenchmarkInterest64Peers5000Entities compares bandwidth (B/tick and
// B/peer/tick) and CPU cost (ns/op, allocs) of ServerWorld.Step for 64 peers
// across a 5,000-entity world with and without GridInterest.
func BenchmarkInterest64Peers5000Entities(b *testing.B) {
	const (
		numPeers    = 64
		numEntities = 5000
		worldSpan   = 8000.0
		cellSize    = 200.0
		radius      = 1 // 3x3 cells = 600x600 area (~0.56% of 8000x8000 world, ~28 entities/peer)
		moveCount   = 500
	)

	for _, tc := range []struct {
		name     string
		filtered bool
	}{
		{"Unfiltered", false},
		{"GridInterest", true},
	} {
		b.Run(tc.name, func(b *testing.B) {
			peers := make([]netplay.PeerID, numPeers)
			focus := make(map[netplay.PeerID][2]float32, numPeers)
			for i := range numPeers {
				p := netplay.PeerID(i + 2)
				peers[i] = p
				// Distribute peers across an 8x8 grid over the world.
				gx := float32((i%8)*1000 + 500)
				gy := float32((i/8)*1000 + 500)
				focus[p] = [2]float32{gx, gy}
			}

			tx := &benchAckTransport{localID: 1, peers: peers, epoch: 1}
			srv := netplay.NewServerWorld(tx)
			srv.SetEpoch(1)

			if tc.filtered {
				grid := &netplay.GridInterest{
					CellSize: cellSize,
					Radius:   radius,
					Focus: func(peer netplay.PeerID) (float32, float32, bool) {
						f, ok := focus[peer]
						return f[0], f[1], ok
					},
					Always: func(e netplay.EntityState) bool { return e.Kind == 999 },
				}
				srv.SetInterestProvider(grid)
			}

			rng := rand.New(rand.NewPCG(1325, 99))
			ids := make([]netplay.EntityID, numEntities)
			for i := range numEntities {
				kind := uint16(i%8 + 1)
				if i == 0 {
					kind = 999 // 1 global match-state entity
				}
				ids[i] = srv.Spawn(netplay.EntityState{
					ComponentState: netplay.ComponentState{
						Kind:     kind,
						X:        float32(rng.Float64() * worldSpan),
						Y:        float32(rng.Float64() * worldSpan),
						VX:       1.0,
						VY:       -0.5,
						Rotation: 0.25,
						Flags:    1,
					},
				})
			}

			// Warm up initial full snapshot and baseline ack for all 64 peers.
			if err := srv.Step(1); err != nil {
				b.Fatalf("warmup Step(1): %v", err)
			}
			if err := srv.Step(2); err != nil {
				b.Fatalf("warmup Step(2): %v", err)
			}

			startBytes := srv.Stats().BytesSent
			b.ReportAllocs()
			b.ResetTimer()
			for i := range b.N {
				tick := uint32(i + 3)
				// Move 500 entities (10% of world) each tick.
				base := (i * moveCount) % numEntities
				for j := range moveCount {
					id := ids[(base+j)%numEntities]
					st, _ := srv.Entity(id)
					st.X += 2.0
					if st.X >= worldSpan {
						st.X -= worldSpan
					}
					st.Y += 1.0
					if st.Y >= worldSpan {
						st.Y -= worldSpan
					}
					srv.Update(id, st)
				}
				if err := srv.Step(tick); err != nil {
					b.Fatalf("Step(%d): %v", tick, err)
				}
			}
			b.StopTimer()
			deltaBytes := srv.Stats().BytesSent - startBytes
			bpt := float64(deltaBytes) / float64(max(1, b.N))
			b.ReportMetric(bpt, "B/tick")
			b.ReportMetric(bpt/float64(numPeers), "B/peer/tick")
		})
	}
}
