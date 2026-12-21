package netplay_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestEncodeDecodeCheckpointRoundTripAndValidation(t *testing.T) {
	cp := netplay.MigrationCheckpoint{
		Epoch:         3,
		Seq:           7,
		Tick:          420,
		Host:          1,
		HostLocalPeer: 10,
		NextEntityID:  15,
		Roster: []netplay.RosterEntry{
			{Peer: 1, JoinSeq: 1, RTTMicros: 0, Endpoint: "127.0.0.1:7001"},
			{Peer: 4, JoinSeq: 2, RTTMicros: 18500, Endpoint: "127.0.0.1:7004"},
			{Peer: 2, JoinSeq: 3, RTTMicros: 12000, Endpoint: ""},
		},
		Entities: []netplay.EntityState{
			{
				ID:    9,
				Owner: 4,
				ComponentState: netplay.ComponentState{
					Kind: 2, X: -12.5, Y: 44.25, VX: 1.5, VY: -0.5, Rotation: 1.25, Flags: 0xAA, Props: []byte("shield"),
				},
			},
			{
				ID:    3,
				Owner: 10,
				ComponentState: netplay.ComponentState{
					Kind: 1, X: 100, Y: 200, Props: []byte{1, 2, 3},
				},
			},
		},
		RoomState: []byte(`{"round":4}`),
		SimState:  []byte{0xDE, 0xAD, 0xBE, 0xEF},
	}

	raw, err := netplay.EncodeCheckpoint(cp, 0)
	if err != nil {
		t.Fatalf("EncodeCheckpoint: %v", err)
	}
	raw2, err := netplay.EncodeCheckpoint(cp, 0)
	if err != nil {
		t.Fatalf("second EncodeCheckpoint: %v", err)
	}
	if !bytes.Equal(raw, raw2) {
		t.Fatalf("EncodeCheckpoint is not deterministic")
	}

	// Mutating source slices must not affect decoded data.
	cp.Entities[0].Props[0] = 'X'
	cp.RoomState[0] = 'X'
	cp.SimState[0] = 0x00

	got, err := netplay.DecodeCheckpoint(raw, 0)
	if err != nil {
		t.Fatalf("DecodeCheckpoint: %v", err)
	}
	if got.Epoch != 3 || got.Seq != 7 || got.Tick != 420 || got.Host != 1 || got.HostLocalPeer != 10 || got.NextEntityID != 15 {
		t.Fatalf("decoded header mismatch: %+v", got)
	}
	if !slices.Equal(got.Roster, cp.Roster) {
		t.Fatalf("decoded roster = %+v, want %+v", got.Roster, cp.Roster)
	}
	// Entities are canonicalized in ascending EntityID order.
	if len(got.Entities) != 2 || got.Entities[0].ID != 3 || got.Entities[1].ID != 9 {
		t.Fatalf("decoded entities = %+v", got.Entities)
	}
	if string(got.Entities[1].Props) != "shield" {
		t.Fatalf("entity props = %q, want shield", got.Entities[1].Props)
	}
	if string(got.RoomState) != `{"round":4}` {
		t.Fatalf("room state = %q", got.RoomState)
	}
	if !bytes.Equal(got.SimState, []byte{0xDE, 0xAD, 0xBE, 0xEF}) {
		t.Fatalf("sim state = %x", got.SimState)
	}

	// Mutating wire buffer after decode must not alias decoded slices.
	rawCopy := slices.Clone(raw)
	for i := range rawCopy {
		rawCopy[i] ^= 0xFF
	}
	if !bytes.Equal(got.SimState, []byte{0xDE, 0xAD, 0xBE, 0xEF}) {
		t.Fatalf("decoded SimState aliased input buffer")
	}

	// Strict size limits.
	if _, err := netplay.EncodeCheckpoint(got, len(raw)-1); !errors.Is(err, netplay.ErrCheckpointTooLarge) {
		t.Fatalf("EncodeCheckpoint over cap = %v, want ErrCheckpointTooLarge", err)
	}
	if _, err := netplay.DecodeCheckpoint(raw, len(raw)-1); !errors.Is(err, netplay.ErrCheckpointTooLarge) {
		t.Fatalf("DecodeCheckpoint over cap = %v, want ErrCheckpointTooLarge", err)
	}

	// Unsupported version.
	badVer := slices.Clone(raw)
	badVer[0] = netplay.HostMigrationVersion + 1
	if _, err := netplay.DecodeCheckpoint(badVer, 0); !errors.Is(err, netplay.ErrMigrationVersion) {
		t.Fatalf("DecodeCheckpoint bad version = %v, want ErrMigrationVersion", err)
	}

	// Trailing bytes refused.
	trailing := append(slices.Clone(raw), 0x01)
	if _, err := netplay.DecodeCheckpoint(trailing, 0); !errors.Is(err, netplay.ErrInvalidCheckpoint) {
		t.Fatalf("DecodeCheckpoint trailing = %v, want ErrInvalidCheckpoint", err)
	}

	// Every truncated prefix must fail cleanly.
	for cut := 0; cut < len(raw); cut++ {
		if _, err := netplay.DecodeCheckpoint(raw[:cut], 0); err == nil {
			t.Fatalf("DecodeCheckpoint accepted truncated input of len %d/%d", cut, len(raw))
		}
	}

	// Duplicate/zero peers and entities rejected on encode.
	badRoster := got.Clone()
	badRoster.Roster = append(badRoster.Roster, netplay.RosterEntry{Peer: 4, JoinSeq: 9})
	if _, err := netplay.EncodeCheckpoint(badRoster, 0); !errors.Is(err, netplay.ErrInvalidCheckpoint) {
		t.Fatalf("duplicate roster peer err = %v, want ErrInvalidCheckpoint", err)
	}
	badEnt := got.Clone()
	badEnt.Entities = append(badEnt.Entities, netplay.EntityState{ID: 3})
	if _, err := netplay.EncodeCheckpoint(badEnt, 0); !errors.Is(err, netplay.ErrInvalidCheckpoint) {
		t.Fatalf("duplicate entity err = %v, want ErrInvalidCheckpoint", err)
	}
}

func TestElectNextHostPolicies(t *testing.T) {
	roster := []netplay.RosterEntry{
		{Peer: 10, JoinSeq: 1, RTTMicros: 50000},
		{Peer: 30, JoinSeq: 2, RTTMicros: 25000},
		{Peer: 20, JoinSeq: 3, RTTMicros: 12000},
		{Peer: 15, JoinSeq: 4, RTTMicros: 12000},
		{Peer: 5, JoinSeq: 5, RTTMicros: 0}, // unsampled
	}

	// ElectJoinOrder excludes 10 -> picks 30 (JoinSeq 2).
	if got, ok := netplay.ElectNextHost(roster, map[netplay.PeerID]bool{10: true}, netplay.ElectJoinOrder); !ok || got != 30 {
		t.Fatalf("ElectJoinOrder = (%d, %v), want (30, true)", got, ok)
	}

	// ElectLowestPeerID excludes 10 -> picks 5.
	if got, ok := netplay.ElectNextHost(roster, map[netplay.PeerID]bool{10: true}, netplay.ElectLowestPeerID); !ok || got != 5 {
		t.Fatalf("ElectLowestPeerID = (%d, %v), want (5, true)", got, ok)
	}

	// ElectLowestRTT excludes 10 -> 15 and 20 tie at 12000us (beating unsampled 0 on peer 5); PeerID tie-break picks 15.
	if got, ok := netplay.ElectNextHost(roster, map[netplay.PeerID]bool{10: true}, netplay.ElectLowestRTT); !ok || got != 15 {
		t.Fatalf("ElectLowestRTT = (%d, %v), want (15, true)", got, ok)
	}

	// Only 1 surviving peer left -> elects that peer cleanly.
	allButOne := map[netplay.PeerID]bool{10: true, 30: true, 20: true, 15: true}
	if got, ok := netplay.ElectNextHost(roster, allButOne, netplay.ElectLowestRTT); !ok || got != 5 {
		t.Fatalf("single survivor = (%d, %v), want (5, true)", got, ok)
	}

	// 0 surviving peers -> returns (0, false).
	allDead := map[netplay.PeerID]bool{10: true, 30: true, 20: true, 15: true, 5: true}
	if got, ok := netplay.ElectNextHost(roster, allDead, netplay.ElectJoinOrder); ok || got != 0 {
		t.Fatalf("zero survivors = (%d, %v), want (0, false)", got, ok)
	}
}

// migPeerRig models one peer in a 4-peer ListenHost + Router + ServerWorld + ClientWorld + HostMigrator mesh.
type migPeerRig struct {
	id         netplay.PeerID
	tx         *netplay.LoopbackTransport
	router     *netplay.Router
	replSub    *netplay.SubTransport
	migSub     *netplay.SubTransport
	listenHost *netplay.ListenHost
	server     *netplay.ServerWorld
	client     *netplay.ClientWorld
	migrator   *netplay.HostMigrator

	roomBytes []byte
	simBytes  []byte

	promoted []netplay.MigrationPromotion
	handover []netplay.MigrationHandover
	endedErr error
}

func new4PeerMigrationRig(t *testing.T, policy netplay.ElectionPolicy, ownPolicy netplay.OwnershipPolicy) (*netplay.LoopbackHub, []*migPeerRig) {
	t.Helper()
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{Latency: 10 * time.Millisecond})
	ids := []netplay.PeerID{1, 2, 3, 4}
	rigs := make([]*migPeerRig, len(ids))

	for i, id := range ids {
		tx := hub.AddPeer(id)
		r := netplay.NewRouter(tx)
		replSub := r.Sub(netplay.KindReplication)
		migSub := r.Sub(netplay.KindHostMigration)

		rig := &migPeerRig{
			id:      id,
			tx:      tx,
			router:  r,
			replSub: replSub,
			migSub:  migSub,
		}
		if id == 1 {
			rig.listenHost = netplay.NewListenHostWithLocalID(replSub, id)
			rig.server = netplay.NewServerWorld(rig.listenHost.Server())
			rig.server.SetEpoch(1)
			rig.client = netplay.NewClientWorld(rig.listenHost.Local(), rig.listenHost.ServerID())
		} else {
			rig.client = netplay.NewClientWorld(replSub, 1)
		}

		rig.migrator = netplay.NewHostMigrator(netplay.HostMigrationConfig{
			Transport:          migSub,
			LocalID:            id,
			InitialHost:        1,
			InitialEpoch:       1,
			InitialRoster:      ids,
			ElectionPolicy:     policy,
			OwnershipPolicy:    ownPolicy,
			CheckpointInterval: 100 * time.Millisecond,
			HeartbeatInterval:  50 * time.Millisecond,
			HostTimeout:        300 * time.Millisecond,
			ElectionTimeout:    200 * time.Millisecond,
			ServerWorld:        rig.server,
			CaptureRoomState: func() []byte {
				return slices.Clone(rig.roomBytes)
			},
			CaptureSimState: func() []byte {
				return slices.Clone(rig.simBytes)
			},
			OnPromote: func(p netplay.MigrationPromotion) {
				rig.promoted = append(rig.promoted, p)
				rig.listenHost = netplay.NewListenHostWithLocalID(rig.replSub, rig.id)
				rig.server = netplay.NewServerWorld(rig.listenHost.Server())
				if err := rig.migrator.RestoreServerWorld(rig.server, p.Checkpoint); err != nil {
					t.Errorf("peer %d RestoreServerWorld: %v", rig.id, err)
				}
				rig.migrator.AttachServerWorld(rig.server)
				rig.roomBytes = slices.Clone(p.Checkpoint.RoomState)
				rig.simBytes = slices.Clone(p.Checkpoint.SimState)
				if err := rig.migrator.RebindClientWorld(rig.client, rig.listenHost.Local()); err != nil {
					t.Errorf("peer %d RebindClientWorld(local): %v", rig.id, err)
				}
			},
			OnHostChanged: func(h netplay.MigrationHandover) {
				rig.handover = append(rig.handover, h)
				if rig.listenHost != nil {
					// Former host stepped down while staying in the match: detach ListenHost and rebind client to replSub.
					_ = rig.listenHost.Detach()
					rig.listenHost = nil
					rig.server = nil
					rig.migrator.AttachServerWorld(nil)
					if err := rig.migrator.RebindClientWorld(rig.client, rig.replSub); err != nil {
						t.Errorf("peer %d RebindClientWorld(replSub): %v", rig.id, err)
					}
					return
				}
				if err := rig.migrator.RebindClientWorld(rig.client, nil); err != nil {
					t.Errorf("peer %d RebindClientWorld: %v", rig.id, err)
				}
			},
			OnEnded: func(err error) {
				rig.endedErr = err
			},
		})
		rigs[i] = rig
	}
	return hub, rigs
}

func stepMesh(t *testing.T, hub *netplay.LoopbackHub, rigs []*migPeerRig, alive map[netplay.PeerID]bool, tick uint32, dt time.Duration) {
	t.Helper()
	hub.Advance(dt)
	for _, rig := range rigs {
		if !alive[rig.id] {
			continue
		}
		rig.router.Poll()
		if err := rig.migrator.Step(tick); err != nil {
			t.Fatalf("peer %d migrator.Step(%d): %v", rig.id, tick, err)
		}
	}
	for _, rig := range rigs {
		if !alive[rig.id] {
			continue
		}
		if rig.server != nil && rig.migrator.IsHost() {
			if err := rig.server.Step(tick); err != nil {
				t.Fatalf("peer %d server.Step(%d): %v", rig.id, tick, err)
			}
		}
	}
	hub.Advance(dt)
	for _, rig := range rigs {
		if !alive[rig.id] {
			continue
		}
		rig.router.Poll()
		rig.client.Poll()
	}
}

func TestHostMigration4PeerGracefulLeaveZeroLoss(t *testing.T) {
	hub, rigs := new4PeerMigrationRig(t, netplay.ElectJoinOrder, netplay.OwnershipReleaseToServer)
	alive := map[netplay.PeerID]bool{1: true, 2: true, 3: true, 4: true}

	// Host 1 spawns entities owned by each peer, plus room/sim state.
	e1 := rigs[0].server.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 10, Y: 1}}, netplay.Owner(1))
	e2 := rigs[0].server.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 20, Y: 2}}, netplay.Owner(2))
	e3 := rigs[0].server.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 30, Y: 3}}, netplay.Owner(3))
	e4 := rigs[0].server.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 40, Y: 4}}, netplay.Owner(4))
	rigs[0].roomBytes = []byte("room-tick-1")
	rigs[0].simBytes = []byte("sim-tick-1")

	for tick := uint32(1); tick <= 10; tick++ {
		rigs[0].server.Update(e2, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 20 + float32(tick), Y: 2}})
		stepMesh(t, hub, rigs, alive, tick, 20*time.Millisecond)
	}

	// Update state on tick 11 RIGHT before LeaveGracefully so zero ticks are lost.
	rigs[0].server.Update(e2, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 999, Y: 77}})
	rigs[0].roomBytes = []byte("room-final-11")
	rigs[0].simBytes = []byte("sim-final-11")

	nextHost, err := rigs[0].migrator.LeaveGracefully(11)
	if err != nil {
		t.Fatalf("LeaveGracefully: %v", err)
	}
	if nextHost != 2 {
		t.Fatalf("LeaveGracefully elected %d, want 2", nextHost)
	}
	// Close ListenHost with ReasonHostMigrating and remove Peer 1 from hub.
	if err := rigs[0].listenHost.CloseWithReason(netplay.ReasonHostMigrating); err != nil {
		t.Fatalf("CloseWithReason: %v", err)
	}
	hub.RemovePeer(1)
	alive[1] = false

	// Advance a few ticks for handover, promotion, and epoch-2 snapshots to settle.
	for tick := uint32(12); tick <= 18; tick++ {
		stepMesh(t, hub, rigs, alive, tick, 20*time.Millisecond)
	}

	// Verify Peer 2 promoted gracefully at epoch 2, and Peers 3 & 4 rebound to Peer 2.
	if !rigs[1].migrator.IsHost() || rigs[1].migrator.Epoch() != 2 {
		t.Fatalf("peer 2 state: host=%v epoch=%d, want host=true epoch=2", rigs[1].migrator.IsHost(), rigs[1].migrator.Epoch())
	}
	if len(rigs[1].promoted) != 1 || !rigs[1].promoted[0].Graceful {
		t.Fatalf("peer 2 promoted = %+v, want 1 graceful promotion", rigs[1].promoted)
	}
	if string(rigs[1].roomBytes) != "room-final-11" || string(rigs[1].simBytes) != "sim-final-11" {
		t.Fatalf("peer 2 restored room=%q sim=%q, want final-11", rigs[1].roomBytes, rigs[1].simBytes)
	}

	// Spawn a new entity on Host 2 and ensure its EntityID does not collide with e1..e4.
	e5 := rigs[1].server.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 2, X: 555}})
	if e5 <= e4 {
		t.Fatalf("new entity ID %d collided with prior max %d", e5, e4)
	}
	stepMesh(t, hub, rigs, alive, 19, 20*time.Millisecond)
	stepMesh(t, hub, rigs, alive, 20, 20*time.Millisecond)

	for _, idx := range []int{1, 2, 3} {
		rig := rigs[idx]
		if rig.migrator.HostID() != 2 || rig.migrator.Epoch() != 2 {
			t.Fatalf("peer %d host=%d epoch=%d, want 2/2", rig.id, rig.migrator.HostID(), rig.migrator.Epoch())
		}
		if ep, ok := rig.client.Epoch(); !ok || ep != 2 {
			t.Fatalf("peer %d ClientWorld epoch = (%d, %v), want (2, true)", rig.id, ep, ok)
		}
		gotE1, ok := rig.client.Entity(e1)
		if !ok || gotE1.Owner != 0 {
			t.Fatalf("peer %d e1 = (%+v, %v), want Owner=0 (released)", rig.id, gotE1, ok)
		}
		gotE2, ok := rig.client.Entity(e2)
		if !ok || gotE2.X != 999 || gotE2.Y != 77 || gotE2.Owner != 2 {
			t.Fatalf("peer %d e2 = (%+v, %v), want X=999 Y=77 Owner=2", rig.id, gotE2, ok)
		}
		if gotE3, ok := rig.client.Entity(e3); !ok || gotE3.Owner != 3 {
			t.Fatalf("peer %d e3 = (%+v, %v), want Owner=3", rig.id, gotE3, ok)
		}
		if gotE5, ok := rig.client.Entity(e5); !ok || gotE5.X != 555 {
			t.Fatalf("peer %d missing newly spawned e5: (%+v, %v)", rig.id, gotE5, ok)
		}
	}
}

func TestHostMigration4PeerAbruptDisconnectAndOwnershipPolicies(t *testing.T) {
	for _, tc := range []struct {
		name      string
		policy    netplay.OwnershipPolicy
		wantExist bool
		wantOwner netplay.PeerID
	}{
		{"release-to-server", netplay.OwnershipReleaseToServer, true, 0},
		{"transfer-to-new-host", netplay.OwnershipTransferToNewHost, true, 2},
		{"despawn", netplay.OwnershipDespawn, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hub, rigs := new4PeerMigrationRig(t, netplay.ElectLowestPeerID, tc.policy)
			alive := map[netplay.PeerID]bool{1: true, 2: true, 3: true, 4: true}

			eHost := rigs[0].server.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 11}}, netplay.Owner(1))
			ePeer3 := rigs[0].server.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 33}}, netplay.Owner(3))
			rigs[0].roomBytes = []byte("room-abrupt")
			rigs[0].simBytes = []byte("sim-abrupt")

			for tick := uint32(1); tick <= 10; tick++ {
				stepMesh(t, hub, rigs, alive, tick, 25*time.Millisecond)
			}

			// Abrupt disconnect of Host 1 without LeaveGracefully.
			hub.RemovePeer(1)
			alive[1] = false

			for tick := uint32(11); tick <= 22; tick++ {
				stepMesh(t, hub, rigs, alive, tick, 25*time.Millisecond)
			}

			if !rigs[1].migrator.IsHost() || rigs[1].migrator.Epoch() != 2 {
				t.Fatalf("peer 2 host=%v epoch=%d, want true/2", rigs[1].migrator.IsHost(), rigs[1].migrator.Epoch())
			}
			if len(rigs[1].promoted) != 1 || rigs[1].promoted[0].Graceful {
				t.Fatalf("peer 2 promoted = %+v, want 1 non-graceful promotion", rigs[1].promoted)
			}

			// Peer 3 and Peer 4 must all agree on Host 2 at epoch 2.
			for _, idx := range []int{1, 2, 3} {
				rig := rigs[idx]
				if rig.migrator.HostID() != 2 || rig.migrator.Epoch() != 2 {
					t.Fatalf("peer %d host=%d epoch=%d", rig.id, rig.migrator.HostID(), rig.migrator.Epoch())
				}
				gotHost, ok := rig.client.Entity(eHost)
				if ok != tc.wantExist {
					t.Fatalf("peer %d eHost exists=%v, want %v", rig.id, ok, tc.wantExist)
				}
				if tc.wantExist && gotHost.Owner != tc.wantOwner {
					t.Fatalf("peer %d eHost.Owner=%d, want %d", rig.id, gotHost.Owner, tc.wantOwner)
				}
				if gotP3, ok := rig.client.Entity(ePeer3); !ok || gotP3.Owner != 3 || gotP3.X != 33 {
					t.Fatalf("peer %d ePeer3 = (%+v, %v)", rig.id, gotP3, ok)
				}
			}

			// Re-inject a stale epoch-1 replication full snapshot from a ghost Peer 1 and ensure it is rejected!
			ghost := hub.AddPeer(1)
			staleWorld := netplay.NewServerWorld(ghost)
			staleWorld.SetEpoch(1)
			staleWorld.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 99, X: -999}})
			_ = staleWorld.Step(999)
			hub.Advance(20 * time.Millisecond)
			for _, idx := range []int{1, 2, 3} {
				rigs[idx].router.Poll()
				if applied := rigs[idx].client.Poll(); applied != 0 {
					t.Fatalf("peer %d applied %d stale epoch-1 packets", rigs[idx].id, applied)
				}
				if ep, _ := rigs[idx].client.Epoch(); ep != 2 {
					t.Fatalf("peer %d regressed to epoch %d", rigs[idx].id, ep)
				}
			}
		})
	}
}

func TestHostMigrationChainedDropsAndSoloFallback(t *testing.T) {
	hub, rigs := new4PeerMigrationRig(t, netplay.ElectJoinOrder, netplay.OwnershipReleaseToServer)
	alive := map[netplay.PeerID]bool{1: true, 2: true, 3: true, 4: true}

	e1 := rigs[0].server.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 100}})
	rigs[0].roomBytes = []byte("stage-1")
	rigs[0].simBytes = []byte("sim-1")

	tick := uint32(1)
	for range 8 {
		stepMesh(t, hub, rigs, alive, tick, 25*time.Millisecond)
		tick++
	}

	// Drop 1: Host 1 drops -> Host 2 elected (epoch 2).
	hub.RemovePeer(1)
	alive[1] = false
	for range 10 {
		stepMesh(t, hub, rigs, alive, tick, 25*time.Millisecond)
		tick++
	}
	if !rigs[1].migrator.IsHost() || rigs[1].migrator.Epoch() != 2 {
		t.Fatalf("after drop 1: peer 2 host=%v epoch=%d", rigs[1].migrator.IsHost(), rigs[1].migrator.Epoch())
	}
	// Host 2 mutates world and spawns a new entity, then checkpoints.
	rigs[1].server.Update(e1, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 200}})
	e2 := rigs[1].server.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 2, X: 250}})
	rigs[1].roomBytes = []byte("stage-2")
	rigs[1].simBytes = []byte("sim-2")
	for range 8 {
		stepMesh(t, hub, rigs, alive, tick, 25*time.Millisecond)
		tick++
	}

	// Drop 2: Host 2 drops -> Host 3 elected (epoch 3).
	hub.RemovePeer(2)
	alive[2] = false
	for range 10 {
		stepMesh(t, hub, rigs, alive, tick, 25*time.Millisecond)
		tick++
	}
	if !rigs[2].migrator.IsHost() || rigs[2].migrator.Epoch() != 3 {
		t.Fatalf("after drop 2: peer 3 host=%v epoch=%d", rigs[2].migrator.IsHost(), rigs[2].migrator.Epoch())
	}
	if rigs[3].migrator.HostID() != 3 || rigs[3].migrator.Epoch() != 3 {
		t.Fatalf("after drop 2: peer 4 host=%d epoch=%d", rigs[3].migrator.HostID(), rigs[3].migrator.Epoch())
	}
	if string(rigs[2].roomBytes) != "stage-2" || string(rigs[2].simBytes) != "sim-2" {
		t.Fatalf("peer 3 restored room=%q sim=%q, want stage-2/sim-2", rigs[2].roomBytes, rigs[2].simBytes)
	}
	// Host 3 mutates e1 & spawns e3.
	rigs[2].server.Update(e1, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 300}})
	e3 := rigs[2].server.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 3, X: 350}})
	if e3 <= e2 {
		t.Fatalf("e3 (%d) collided with e2 (%d)", e3, e2)
	}
	rigs[2].roomBytes = []byte("stage-3")
	for range 8 {
		stepMesh(t, hub, rigs, alive, tick, 25*time.Millisecond)
		tick++
	}

	// Drop 3: Host 3 drops -> Peer 4 is the sole survivor and promotes cleanly to epoch 4!
	hub.RemovePeer(3)
	alive[3] = false
	for range 10 {
		stepMesh(t, hub, rigs, alive, tick, 25*time.Millisecond)
		tick++
	}
	if !rigs[3].migrator.IsHost() || rigs[3].migrator.Epoch() != 4 {
		t.Fatalf("after drop 3: peer 4 host=%v epoch=%d, want true/4", rigs[3].migrator.IsHost(), rigs[3].migrator.Epoch())
	}
	if got, ok := rigs[3].client.Entity(e1); !ok || got.X != 300 {
		t.Fatalf("solo peer 4 e1 = (%+v, %v), want X=300", got, ok)
	}
	if got, ok := rigs[3].client.Entity(e2); !ok || got.X != 250 {
		t.Fatalf("solo peer 4 e2 = (%+v, %v), want X=250", got, ok)
	}
	if got, ok := rigs[3].client.Entity(e3); !ok || got.X != 350 {
		t.Fatalf("solo peer 4 e3 = (%+v, %v), want X=350", got, ok)
	}
	// Graceful leave as sole survivor yields ErrNoMigrationCandidate and MigrationEnded.
	if _, err := rigs[3].migrator.LeaveGracefully(tick); !errors.Is(err, netplay.ErrNoMigrationCandidate) {
		t.Fatalf("sole survivor LeaveGracefully = %v, want ErrNoMigrationCandidate", err)
	}
	if rigs[3].migrator.State() != netplay.MigrationEnded {
		t.Fatalf("sole survivor state = %v, want MigrationEnded", rigs[3].migrator.State())
	}
}

func TestHostMigrationMidElectionCandidateDropAndTimeout(t *testing.T) {
	t.Run("simultaneous-host-and-successor-drop", func(t *testing.T) {
		hub, rigs := new4PeerMigrationRig(t, netplay.ElectJoinOrder, netplay.OwnershipReleaseToServer)
		alive := map[netplay.PeerID]bool{1: true, 2: true, 3: true, 4: true}

		e1 := rigs[0].server.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 42}})
		for tick := uint32(1); tick <= 8; tick++ {
			stepMesh(t, hub, rigs, alive, tick, 25*time.Millisecond)
		}

		// Both Host 1 AND elected successor Peer 2 drop before Peer 2 can promote.
		hub.RemovePeer(1)
		hub.RemovePeer(2)
		alive[1] = false
		alive[2] = false

		for tick := uint32(9); tick <= 18; tick++ {
			stepMesh(t, hub, rigs, alive, tick, 25*time.Millisecond)
		}

		if !rigs[2].migrator.IsHost() || rigs[2].migrator.HostID() != 3 {
			t.Fatalf("peer 3 should have promoted after peer 2 dropped: host=%v hostID=%d", rigs[2].migrator.IsHost(), rigs[2].migrator.HostID())
		}
		if rigs[3].migrator.HostID() != 3 || rigs[3].migrator.Epoch() != rigs[2].migrator.Epoch() {
			t.Fatalf("peer 4 did not converge on peer 3: host=%d epoch=%d (want 3/%d)", rigs[3].migrator.HostID(), rigs[3].migrator.Epoch(), rigs[2].migrator.Epoch())
		}
		if got, ok := rigs[3].client.Entity(e1); !ok || got.X != 42 {
			t.Fatalf("peer 4 e1 = (%+v, %v), want X=42", got, ok)
		}
	})

	t.Run("frozen-successor-election-timeout", func(t *testing.T) {
		hub, rigs := new4PeerMigrationRig(t, netplay.ElectJoinOrder, netplay.OwnershipReleaseToServer)
		alive := map[netplay.PeerID]bool{1: true, 2: true, 3: true, 4: true}

		e1 := rigs[0].server.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 88}})
		for tick := uint32(1); tick <= 8; tick++ {
			stepMesh(t, hub, rigs, alive, tick, 25*time.Millisecond)
		}

		// Host 1 drops, and Peer 2 remains in hub (not removed!) but stops stepping (frozen process).
		hub.RemovePeer(1)
		alive[1] = false
		alive[2] = false // Do NOT remove peer 2 from hub; only stop ticking it!

		// Advance past ElectionTimeout (200ms) -> Peers 3 & 4 re-elect Peer 3.
		for tick := uint32(9); tick <= 28; tick++ {
			stepMesh(t, hub, rigs, alive, tick, 25*time.Millisecond)
		}

		if !rigs[2].migrator.IsHost() || rigs[2].migrator.Epoch() < 3 {
			t.Fatalf("peer 3 did not promote after ElectionTimeout: host=%v epoch=%d", rigs[2].migrator.IsHost(), rigs[2].migrator.Epoch())
		}
		if rigs[3].migrator.HostID() != 3 || rigs[3].migrator.Epoch() != rigs[2].migrator.Epoch() {
			t.Fatalf("peer 4 did not converge on peer 3: host=%d epoch=%d", rigs[3].migrator.HostID(), rigs[3].migrator.Epoch())
		}
		if rigs[2].migrator.Stats().Reelections == 0 {
			t.Fatalf("expected Reelection count > 0, got %+v", rigs[2].migrator.Stats())
		}
		if got, ok := rigs[3].client.Entity(e1); !ok || got.X != 88 {
			t.Fatalf("peer 4 e1 = (%+v, %v), want X=88", got, ok)
		}
	})
}

func TestHostMigrationTransferHostOldHostStaysAsClient(t *testing.T) {
	hub, rigs := new4PeerMigrationRig(t, netplay.ElectJoinOrder, netplay.OwnershipReleaseToServer)
	alive := map[netplay.PeerID]bool{1: true, 2: true, 3: true, 4: true}

	e1 := rigs[0].server.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 10}}, netplay.Owner(1))
	for tick := uint32(1); tick <= 6; tick++ {
		stepMesh(t, hub, rigs, alive, tick, 20*time.Millisecond)
	}

	// Host 1 transfers authority to Peer 3 while staying in the match as a client!
	rigs[0].server.Update(e1, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 123}})
	target, err := rigs[0].migrator.TransferHost(7, 3)
	if err != nil || target != 3 {
		t.Fatalf("TransferHost = (%d, %v), want (3, nil)", target, err)
	}

	for tick := uint32(7); tick <= 14; tick++ {
		stepMesh(t, hub, rigs, alive, tick, 20*time.Millisecond)
	}

	if !rigs[2].migrator.IsHost() || rigs[2].migrator.Epoch() != 2 {
		t.Fatalf("peer 3 host=%v epoch=%d, want true/2", rigs[2].migrator.IsHost(), rigs[2].migrator.Epoch())
	}
	if rigs[0].migrator.IsHost() || rigs[0].migrator.HostID() != 3 || rigs[0].migrator.Epoch() != 2 {
		t.Fatalf("former host 1 state: host=%v hostID=%d epoch=%d, want false/3/2", rigs[0].migrator.IsHost(), rigs[0].migrator.HostID(), rigs[0].migrator.Epoch())
	}

	// Host 3 spawns a new entity and replicates it back to former host 1 + peers 2 & 4.
	eNew := rigs[2].server.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 5, X: 777}})
	for tick := uint32(15); tick <= 18; tick++ {
		stepMesh(t, hub, rigs, alive, tick, 20*time.Millisecond)
	}
	for _, rig := range rigs {
		if ep, ok := rig.client.Epoch(); !ok || ep != 2 {
			t.Fatalf("peer %d client epoch = (%d, %v), want (2, true)", rig.id, ep, ok)
		}
		if got, ok := rig.client.Entity(eNew); !ok || got.X != 777 {
			t.Fatalf("peer %d missing eNew: (%+v, %v)", rig.id, got, ok)
		}
	}
}

func TestHostMigrationHostLocalPeerExclusion(t *testing.T) {
	// Standard NewListenHost assigns LocalID() != ServerID(). Ensure HostLocalPeer is excluded from failover candidates
	// and its entities are handled by OwnershipPolicy when the host drops.
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvTx := hub.AddPeer(1)
	p3Tx := hub.AddPeer(3)
	p4Tx := hub.AddPeer(4)

	host := netplay.NewListenHost(srvTx) // ServerID=1, LocalID=2 (allocated)
	defer func() { _ = host.Close() }()
	if host.LocalID() == host.ServerID() {
		t.Fatalf("expected NewListenHost LocalID != ServerID")
	}

	srvRouter := netplay.NewRouter(host.Server())
	p3Router := netplay.NewRouter(p3Tx)
	p4Router := netplay.NewRouter(p4Tx)

	sw := netplay.NewServerWorld(srvRouter.Sub(netplay.KindReplication))
	sw.SetEpoch(1)
	eHostLocal := sw.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 50}}, netplay.Owner(host.LocalID()))
	eP3 := sw.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 60}}, netplay.Owner(3))

	mig1 := netplay.NewHostMigrator(netplay.HostMigrationConfig{
		Transport:          srvRouter.Sub(netplay.KindHostMigration),
		LocalID:            host.ServerID(),
		InitialHost:        host.ServerID(),
		HostLocalPeer:      host.LocalID(),
		InitialEpoch:       1,
		ServerWorld:        sw,
		CheckpointInterval: time.Millisecond,
	})
	mig3 := netplay.NewHostMigrator(netplay.HostMigrationConfig{
		Transport:       p3Router.Sub(netplay.KindHostMigration),
		LocalID:         3,
		InitialHost:     1,
		HostLocalPeer:   host.LocalID(),
		InitialEpoch:    1,
		OwnershipPolicy: netplay.OwnershipTransferToNewHost,
	})
	mig4 := netplay.NewHostMigrator(netplay.HostMigrationConfig{
		Transport:     p4Router.Sub(netplay.KindHostMigration),
		LocalID:       4,
		InitialHost:   1,
		HostLocalPeer: host.LocalID(),
		InitialEpoch:  1,
	})

	_ = mig1.Step(1)
	hub.Advance(10 * time.Millisecond)
	p3Router.Poll()
	p4Router.Poll()
	_ = mig3.Step(1)
	_ = mig4.Step(1)

	// Host 1 drops; Peer 3 must be elected (NOT host.LocalID() == 2).
	hub.RemovePeer(1)
	hub.Advance(10 * time.Millisecond)
	_ = mig3.Step(2)
	hub.Advance(10 * time.Millisecond)
	p4Router.Poll()
	_ = mig4.Step(2)

	if !mig3.IsHost() || mig3.HostID() != 3 {
		t.Fatalf("peer 3 did not become host: host=%v hostID=%d", mig3.IsHost(), mig3.HostID())
	}
	if mig4.HostID() != 3 {
		t.Fatalf("peer 4 hostID = %d, want 3", mig4.HostID())
	}

	cp, ok := mig3.LatestCheckpoint()
	if !ok {
		t.Fatal("peer 3 missing checkpoint")
	}
	// Restore onto a fresh ServerWorld and confirm eHostLocal transferred to Peer 3 while eP3 stayed on Peer 3.
	sw3 := netplay.NewServerWorld(p3Router.Sub(netplay.KindReplication))
	if err := mig3.RestoreServerWorld(sw3, cp); err != nil {
		t.Fatalf("RestoreServerWorld: %v", err)
	}
	if got, ok := sw3.Entity(eHostLocal); !ok || got.Owner != 3 {
		t.Fatalf("eHostLocal = (%+v, %v), want Owner=3", got, ok)
	}
	if got, ok := sw3.Entity(eP3); !ok || got.Owner != 3 {
		t.Fatalf("eP3 = (%+v, %v), want Owner=3", got, ok)
	}
}

func TestHostMigrationFragmentedCheckpointAndInvalidPackets(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	tx1 := hub.AddPeer(1)
	tx2 := hub.AddPeer(2)
	tx3 := hub.AddPeer(3)

	bigRoom := bytes.Repeat([]byte("ABCDEFGH"), 128) // 1024 bytes -> split across many 128-byte parts
	mig1 := netplay.NewHostMigrator(netplay.HostMigrationConfig{
		Transport:          tx1,
		LocalID:            1,
		InitialHost:        1,
		InitialEpoch:       1,
		InitialRoster:      []netplay.PeerID{1, 2, 3},
		MaxPartSize:        128,
		CheckpointInterval: -1,
		HeartbeatInterval:  -1,
		CaptureRoomState:   func() []byte { return bigRoom },
	})
	mig2 := netplay.NewHostMigrator(netplay.HostMigrationConfig{
		Transport:         tx2,
		LocalID:           2,
		InitialHost:       1,
		InitialEpoch:      1,
		InitialRoster:     []netplay.PeerID{1, 2, 3},
		MaxPartSize:       128,
		MaxCheckpointSize: 4096,
	})

	if _, err := mig1.CheckpointNow(50); err != nil {
		t.Fatalf("CheckpointNow: %v", err)
	}
	hub.Advance(0)
	if n := mig2.Poll(); n < 5 {
		t.Fatalf("expected multi-part checkpoint delivery, processed %d messages", n)
	}
	cp, ok := mig2.LatestCheckpoint()
	if !ok || !bytes.Equal(cp.RoomState, bigRoom) || cp.Tick != 50 {
		t.Fatalf("reassembled checkpoint mismatch: ok=%v tick=%d len=%d", ok, cp.Tick, len(cp.RoomState))
	}

	// Forged checkpoint from non-host peer 3 must be rejected as stale/unauthorized.
	fakePart := make([]byte, 13)
	fakePart[0] = (netplay.HostMigrationVersion << 4) | 2
	binary.LittleEndian.PutUint32(fakePart[1:5], 1)
	binary.LittleEndian.PutUint32(fakePart[5:9], 99)
	binary.LittleEndian.PutUint16(fakePart[9:11], 0)
	binary.LittleEndian.PutUint16(fakePart[11:13], 1)
	_ = tx3.Send(2, netplay.ChannelReliableOrdered, fakePart)
	// Malformed / truncated / wrong-version packets from peer 1 must be rejected cleanly.
	_ = tx1.Send(2, netplay.ChannelReliableOrdered, []byte{0xFF})
	_ = tx1.Send(2, netplay.ChannelReliableOrdered, []byte{0x12, 0x01})
	// Stale old-epoch claim (epoch 0 < 1) must be rejected.
	staleClaim := make([]byte, 18)
	staleClaim[0] = (netplay.HostMigrationVersion << 4) | 4
	binary.LittleEndian.PutUint32(staleClaim[1:5], 0)
	_ = tx3.Send(2, netplay.ChannelReliableOrdered, staleClaim)

	hub.Advance(0)
	mig2.Poll()
	st := mig2.Stats()
	if st.StaleMessagesRejected < 2 || st.MalformedMessages < 2 {
		t.Fatalf("expected stale & malformed rejections, got %+v", st)
	}
}

func TestHostMigrationSplitBrainResolution(t *testing.T) {
	// If a partitioned lower-priority peer promotes at the same epoch as a higher-priority peer,
	// receiving the higher-priority peer's same-epoch HostClaim makes it step down cleanly.
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	tx2 := hub.AddPeer(2)
	tx3 := hub.AddPeer(3)

	// Peer 3 thinks it is host at epoch 2; Peer 2 (higher priority under ElectLowestPeerID) also claims epoch 2.
	mig3 := netplay.NewHostMigrator(netplay.HostMigrationConfig{
		Transport:         tx3,
		LocalID:           3,
		InitialHost:       3,
		InitialEpoch:      2,
		InitialRoster:     []netplay.PeerID{2, 3},
		ElectionPolicy:    netplay.ElectLowestPeerID,
		HeartbeatInterval: -1,
	})
	// Craft a valid HostClaim from Peer 2 at epoch 2.
	claim := make([]byte, 18)
	claim[0] = (netplay.HostMigrationVersion << 4) | 4
	binary.LittleEndian.PutUint32(claim[1:5], 2) // epoch 2
	binary.LittleEndian.PutUint32(claim[5:9], 1) // prevHost 1
	_ = tx2.Send(3, netplay.ChannelReliableOrdered, claim)

	hub.Advance(0)
	mig3.Poll()

	if mig3.IsHost() || mig3.HostID() != 2 || mig3.Epoch() != 2 {
		t.Fatalf("lower-priority peer 3 failed to step down: host=%v hostID=%d epoch=%d", mig3.IsHost(), mig3.HostID(), mig3.Epoch())
	}
}

func TestHostMigrationLockstepAndRollbackSetHost(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	t1 := hub.AddPeer(1)
	t2 := hub.AddPeer(2)
	t3 := hub.AddPeer(3)
	peers := []netplay.PeerID{1, 2, 3}

	ls2 := netplay.NewLockstepSession(netplay.LockstepConfig{Transport: t2, Sim: newCrowdSim(), Peers: peers, Host: 1})
	ls3 := netplay.NewLockstepSession(netplay.LockstepConfig{Transport: t3, Sim: newCrowdSim(), Peers: peers, Host: 1})
	rb2 := netplay.NewRollbackSession(netplay.RollbackConfig{Transport: t2, Sim: newCrowdSim(), Peers: peers, Host: 1})
	rb3 := netplay.NewRollbackSession(netplay.RollbackConfig{Transport: t3, Sim: newCrowdSim(), Peers: peers, Host: 1})
	_ = t1

	// Before SetHost, Peer 2 cannot remove Peer 1 (ErrNotHost).
	if _, err := ls2.RemovePeer(1); !errors.Is(err, netplay.ErrNotHost) {
		t.Fatalf("lockstep RemovePeer before SetHost = %v, want ErrNotHost", err)
	}
	if _, err := rb2.RemovePeer(1); !errors.Is(err, netplay.ErrNotHost) {
		t.Fatalf("rollback RemovePeer before SetHost = %v, want ErrNotHost", err)
	}

	// Reject unknown or zero host.
	if err := ls2.SetHost(0); !errors.Is(err, netplay.ErrUnknownPeer) {
		t.Fatalf("lockstep SetHost(0) = %v, want ErrUnknownPeer", err)
	}
	if err := rb2.SetHost(99); !errors.Is(err, netplay.ErrUnknownPeer) {
		t.Fatalf("rollback SetHost(99) = %v, want ErrUnknownPeer", err)
	}

	// After host migration elects Peer 2, both surviving peers call SetHost(2) and Peer 2 removes departed Host 1!
	if err := ls2.SetHost(2); err != nil {
		t.Fatalf("ls2.SetHost(2): %v", err)
	}
	if err := ls3.SetHost(2); err != nil {
		t.Fatalf("ls3.SetHost(2): %v", err)
	}
	if ls2.Host() != 2 || ls3.Host() != 2 {
		t.Fatalf("lockstep Host = %d/%d, want 2", ls2.Host(), ls3.Host())
	}
	if _, err := ls2.RemovePeer(1); err != nil {
		t.Fatalf("ls2.RemovePeer(1) after SetHost(2): %v", err)
	}

	if err := rb2.SetHost(2); err != nil {
		t.Fatalf("rb2.SetHost(2): %v", err)
	}
	if err := rb3.SetHost(2); err != nil {
		t.Fatalf("rb3.SetHost(2): %v", err)
	}
	if rb2.Host() != 2 || rb3.Host() != 2 {
		t.Fatalf("rollback Host = %d/%d, want 2", rb2.Host(), rb3.Host())
	}
	if _, err := rb2.RemovePeer(1); err != nil {
		t.Fatalf("rb2.RemovePeer(1) after SetHost(2): %v", err)
	}
}

func TestHostMigrationConcurrentAccessRace(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	tx1 := hub.AddPeer(1)
	tx2 := hub.AddPeer(2)

	mig1 := netplay.NewHostMigrator(netplay.HostMigrationConfig{
		Transport:          tx1,
		LocalID:            1,
		InitialHost:        1,
		InitialEpoch:       1,
		InitialRoster:      []netplay.PeerID{1, 2},
		CheckpointInterval: 5 * time.Millisecond,
		HeartbeatInterval:  5 * time.Millisecond,
	})
	mig2 := netplay.NewHostMigrator(netplay.HostMigrationConfig{
		Transport:     tx2,
		LocalID:       2,
		InitialHost:   1,
		InitialEpoch:  1,
		InitialRoster: []netplay.PeerID{1, 2},
	})

	var wg sync.WaitGroup
	wg.Add(4)
	go func() {
		defer wg.Done()
		for i := range uint32(40) {
			_ = mig1.Step(i)
			mig1.SetPeerRTT(2, time.Duration(i+1)*time.Millisecond)
		}
	}()
	go func() {
		defer wg.Done()
		for i := range uint32(40) {
			hub.Advance(5 * time.Millisecond)
			_ = mig2.Step(i)
		}
	}()
	go func() {
		defer wg.Done()
		for range 80 {
			_ = mig1.Roster()
			_ = mig1.Stats()
			_, _ = mig1.LatestCheckpoint()
			_ = mig1.AckedPeers()
		}
	}()
	go func() {
		defer wg.Done()
		for range 80 {
			_ = mig2.Role()
			_ = mig2.State()
			_ = mig2.HostID()
			_ = mig2.Epoch()
			_, _ = mig2.NextEvent()
		}
	}()
	wg.Wait()
}

func TestHostMigrationSameEpochSplitBrainClientWorldRebind(t *testing.T) {
	// Peer 3 (losing host at epoch 2, high tick 100) and Peer 2 (winning host at epoch 2, low tick 10)
	// both claim epoch 2. Peer 3 steps down via HostMigrator and calls RebindClientWorld:
	// - Epoch 2 must NOT be retired!
	// - ClientWorld.Publish must be suppressed while hostRebound is set (until Host 2's snapshot commits).
	// - Winning Host 2's lower-tick (tick 10 < 100) full snapshot at epoch 2 must commit immediately.
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	tx2 := hub.AddPeer(2)
	tx3 := hub.AddPeer(3)
	r2 := netplay.NewRouter(tx2)
	r3 := netplay.NewRouter(tx3)
	repl2 := r2.Sub(netplay.KindReplication)
	mig2 := r2.Sub(netplay.KindHostMigration)
	repl3 := r3.Sub(netplay.KindReplication)
	mig3 := r3.Sub(netplay.KindHostMigration)

	lh3 := netplay.NewListenHostWithLocalID(repl3, 3)
	sw3 := netplay.NewServerWorld(lh3.Server())
	sw3.SetEpoch(2)
	e3 := sw3.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 300}}, netplay.Owner(3))
	cw3 := netplay.NewClientWorld(lh3.Local(), lh3.ServerID())

	// Peer 3 receives tick 100 from its own losing host at epoch 2.
	if err := sw3.Step(100); err != nil {
		t.Fatalf("sw3.Step(100): %v", err)
	}
	cw3.Poll()
	if got, ok := cw3.Entity(e3); !ok || got.X != 300 {
		t.Fatalf("initial cw3 entity = (%+v, %v), want X=300", got, ok)
	}

	// Winning Host 2 starts at epoch 2 with lower tick 10 and authoritative X=200.
	sw2 := netplay.NewServerWorld(repl2)
	sw2.SetEpoch(2)
	e2 := sw2.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 200}}, netplay.Owner(3))

	var handoverCount int
	var mig3Ref *netplay.HostMigrator
	mig3Ref = netplay.NewHostMigrator(netplay.HostMigrationConfig{
		Transport:         mig3,
		LocalID:           3,
		InitialHost:       3,
		InitialEpoch:      2,
		InitialRoster:     []netplay.PeerID{2, 3},
		ElectionPolicy:    netplay.ElectLowestPeerID,
		HeartbeatInterval: -1,
		OnHostChanged: func(h netplay.MigrationHandover) {
			handoverCount++
			detached := lh3.Detach()
			if err := mig3Ref.RebindClientWorld(cw3, detached); err != nil {
				t.Errorf("RebindClientWorld: %v", err)
			}
		},
	})

	// Send winning Host 2's same-epoch HostClaim (epoch 2).
	claim := make([]byte, 18)
	claim[0] = (netplay.HostMigrationVersion << 4) | 4
	binary.LittleEndian.PutUint32(claim[1:5], 2) // epoch 2
	binary.LittleEndian.PutUint32(claim[5:9], 1) // prevHost 1
	_ = mig2.Send(3, netplay.ChannelReliableOrdered, claim)
	hub.Advance(0)
	r3.Poll()
	mig3Ref.Poll()

	if handoverCount != 1 || mig3Ref.IsHost() || mig3Ref.HostID() != 2 || mig3Ref.Epoch() != 2 {
		t.Fatalf("peer 3 did not step down cleanly: handovers=%d host=%v hostID=%d epoch=%d",
			handoverCount, mig3Ref.IsHost(), mig3Ref.HostID(), mig3Ref.Epoch())
	}

	// While awaiting Host 2's first snapshot after same-epoch rebind, Publish must be suppressed.
	if cw3.Publish(e3, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 999}}) {
		t.Fatalf("expected ClientWorld.Publish to be suppressed while awaiting post-rebind snapshot")
	}

	// Also verify Publish is suppressed when an epoch is explicitly retired.
	cwRetired := netplay.NewClientWorld(repl3, 2)
	cwRetired.RetireEpoch(2)
	if cwRetired.Publish(e2, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 777}}) {
		t.Fatalf("expected ClientWorld.Publish to be suppressed while epochRetired is true")
	}

	// Winning Host 2 steps at tick 10 (< 100) in epoch 2 -> cw3 MUST commit it immediately!
	if err := sw2.Step(10); err != nil {
		t.Fatalf("sw2.Step(10): %v", err)
	}
	hub.Advance(0)
	r3.Poll()
	cw3.Poll()
	if got, ok := cw3.Entity(e2); !ok || got.X != 200 {
		t.Fatalf("cw3 after same-epoch split-brain rebind = (%+v, %v), want X=200", got, ok)
	}
	if ep, ok := cw3.Epoch(); !ok || ep != 2 {
		t.Fatalf("cw3 Epoch = (%d, %v), want (2, true)", ep, ok)
	}
	// Once Host 2's epoch-2 snapshot commits, Publish works again.
	if !cw3.Publish(e2, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 250}}) {
		t.Fatalf("expected ClientWorld.Publish to succeed after winning host snapshot committed")
	}
}

func TestHostMigrationTransferHostPreservesStayingHostOwnershipAndGracefulPrecedence(t *testing.T) {
	for _, tc := range []struct {
		name   string
		policy netplay.OwnershipPolicy
	}{
		{"despawn", netplay.OwnershipDespawn},
		{"release-to-server", netplay.OwnershipReleaseToServer},
	} {
		policy := tc.policy
		t.Run(tc.name, func(t *testing.T) {
			hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
			tx1 := hub.AddPeer(1)
			tx2 := hub.AddPeer(2)
			tx3 := hub.AddPeer(3)
			r1 := netplay.NewRouter(tx1)
			r2 := netplay.NewRouter(tx2)
			r3 := netplay.NewRouter(tx3)
			repl1, mig1Sub := r1.Sub(netplay.KindReplication), r1.Sub(netplay.KindHostMigration)
			repl2, mig2Sub := r2.Sub(netplay.KindReplication), r2.Sub(netplay.KindHostMigration)
			_, mig3Sub := r3.Sub(netplay.KindReplication), r3.Sub(netplay.KindHostMigration)

			lh1 := netplay.NewListenHostWithLocalID(repl1, 1)
			sw1 := netplay.NewServerWorld(lh1.Server())
			sw1.SetEpoch(1)
			eHost1 := sw1.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 11}}, netplay.Owner(1))
			ePeer2 := sw1.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 22}}, netplay.Owner(2))

			mig1 := netplay.NewHostMigrator(netplay.HostMigrationConfig{
				Transport:          mig1Sub,
				LocalID:            1,
				InitialHost:        1,
				InitialEpoch:       1,
				InitialRoster:      []netplay.PeerID{1, 2, 3},
				ServerWorld:        sw1,
				OwnershipPolicy:    policy,
				CheckpointInterval: -1,
				HeartbeatInterval:  -1,
			})

			var promo netplay.MigrationPromotion
			var promoted bool
			var sw2 *netplay.ServerWorld
			var mig2 *netplay.HostMigrator
			mig2 = netplay.NewHostMigrator(netplay.HostMigrationConfig{
				Transport:       mig2Sub,
				LocalID:         2,
				InitialHost:     1,
				InitialEpoch:    1,
				InitialRoster:   []netplay.PeerID{1, 2, 3},
				ElectionPolicy:  netplay.ElectLowestPeerID,
				OwnershipPolicy: policy,
				OnPromote: func(p netplay.MigrationPromotion) {
					promoted = true
					promo = p
					lh2 := netplay.NewListenHostWithLocalID(repl2, 2)
					sw2 = netplay.NewServerWorld(lh2.Server())
					if err := mig2.RestoreServerWorld(sw2, p.Checkpoint); err != nil {
						t.Errorf("RestoreServerWorld: %v", err)
					}
				},
			})

			// Peer 1 gracefully transfers host authority to Peer 2 while staying in match.
			if _, err := mig1.TransferHost(50, 2); err != nil {
				t.Fatalf("TransferHost: %v", err)
			}
			_ = lh1.Detach()
			hub.Advance(0)
			r2.Poll()
			mig2.Poll()
			hub.Advance(0)
			r1.Poll()
			mig1.Poll()

			if !promoted || promo.PrevHostLeft {
				t.Fatalf("promoted=%v PrevHostLeft=%v, want (true, false)", promoted, promo.PrevHostLeft)
			}
			// Staying former host's entity must keep Owner=1 (neither despawned nor released to server).
			if got, ok := sw2.Entity(eHost1); !ok || got.Owner != 1 || got.X != 11 {
				t.Fatalf("staying host entity = (%+v, %v), want Owner=1 X=11", got, ok)
			}
			if got, ok := sw2.Entity(ePeer2); !ok || got.Owner != 2 || got.X != 22 {
				t.Fatalf("peer 2 entity = (%+v, %v), want Owner=2 X=22", got, ok)
			}

			// A racing non-graceful timeout HostClaim from Peer 3 (even if lower/higher priority) at epoch 2
			// must NOT dethrone the graceful TransferHost target (Peer 2) or evict staying Peer 1.
			racingClaim := make([]byte, 18)
			racingClaim[0] = (netplay.HostMigrationVersion << 4) | 4
			binary.LittleEndian.PutUint32(racingClaim[1:5], 2) // same epoch 2
			binary.LittleEndian.PutUint32(racingClaim[5:9], 1) // prevHost 1
			racingClaim[17] = 1                                // flagPrevLeft=1, flagGraceful=0
			_ = mig3Sub.Send(2, netplay.ChannelReliableOrdered, racingClaim)
			_ = mig3Sub.Send(1, netplay.ChannelReliableOrdered, racingClaim)
			hub.Advance(0)
			r2.Poll()
			mig2.Poll()
			r1.Poll()
			mig1.Poll()

			if !mig2.IsHost() || mig2.HostID() != 2 {
				t.Fatalf("graceful TransferHost target Peer 2 was dethroned by non-graceful claim: host=%v hostID=%d", mig2.IsHost(), mig2.HostID())
			}
			if mig1.HostID() != 2 || mig1.Epoch() != 2 {
				t.Fatalf("staying Peer 1 switched away from graceful host 2: hostID=%d epoch=%d", mig1.HostID(), mig1.Epoch())
			}
			// Peer 1 must still be in Peer 2's roster.
			hasP1 := false
			for _, re := range mig2.Roster() {
				if re.Peer == 1 {
					hasP1 = true
				}
			}
			if !hasP1 {
				t.Fatalf("staying Peer 1 was evicted from Peer 2 roster: %+v", mig2.Roster())
			}
		})
	}
}

func TestHostMigrationRestoreServerWorldWithLatestCheckpoint(t *testing.T) {
	for _, tc := range []struct {
		name   string
		policy netplay.OwnershipPolicy
	}{
		{"release-to-server", netplay.OwnershipReleaseToServer},
		{"despawn", netplay.OwnershipDespawn},
	} {
		policy := tc.policy
		t.Run(tc.name, func(t *testing.T) {
			hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
			tx1 := hub.AddPeer(1)
			tx2 := hub.AddPeer(2)

			sw1 := netplay.NewServerWorld(tx1)
			sw1.SetEpoch(1)
			eHost1 := sw1.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 10}}, netplay.Owner(1))
			ePeer2 := sw1.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 20}}, netplay.Owner(2))

			mig1 := netplay.NewHostMigrator(netplay.HostMigrationConfig{
				Transport:          tx1,
				LocalID:            1,
				InitialHost:        1,
				InitialEpoch:       1,
				InitialRoster:      []netplay.PeerID{1, 2},
				ServerWorld:        sw1,
				CheckpointInterval: -1,
				HeartbeatInterval:  -1,
			})
			mig2 := netplay.NewHostMigrator(netplay.HostMigrationConfig{
				Transport:       tx2,
				LocalID:         2,
				InitialHost:     1,
				InitialEpoch:    1,
				InitialRoster:   []netplay.PeerID{1, 2},
				OwnershipPolicy: policy,
				HostTimeout:     100 * time.Millisecond,
			})

			if _, err := mig1.CheckpointNow(10); err != nil {
				t.Fatalf("CheckpointNow: %v", err)
			}
			hub.Advance(0)
			mig2.Poll()

			// Abruptly drop Host 1 so Peer 2 promotes.
			hub.RemovePeer(1)
			hub.Advance(150 * time.Millisecond)
			if err := mig2.Step(11); err != nil {
				t.Fatalf("mig2.Step: %v", err)
			}
			if !mig2.IsHost() || mig2.Epoch() != 2 {
				t.Fatalf("peer 2 failed to promote: host=%v epoch=%d", mig2.IsHost(), mig2.Epoch())
			}

			// Calling RestoreServerWorld with migrator.LatestCheckpoint() (whose Host == 2 == localID)
			// must NOT treat Peer 2 as a departed host or touch Peer 2's own entity!
			latestCP, ok := mig2.LatestCheckpoint()
			if !ok || latestCP.Host != 2 {
				t.Fatalf("LatestCheckpoint = (%+v, %v), want Host=2", latestCP, ok)
			}
			sw2 := netplay.NewServerWorld(tx2)
			if err := mig2.RestoreServerWorld(sw2, latestCP); err != nil {
				t.Fatalf("RestoreServerWorld(LatestCheckpoint): %v", err)
			}
			if got, ok := sw2.Entity(ePeer2); !ok || got.Owner != 2 || got.X != 20 {
				t.Fatalf("new host's own entity corrupted when restoring LatestCheckpoint: (%+v, %v)", got, ok)
			}
			switch policy {
			case netplay.OwnershipReleaseToServer:
				if got, ok := sw2.Entity(eHost1); !ok || got.Owner != 0 {
					t.Fatalf("departed Host 1 entity = (%+v, %v), want Owner=0", got, ok)
				}
			case netplay.OwnershipDespawn:
				if _, ok := sw2.Entity(eHost1); ok {
					t.Fatalf("departed Host 1 entity still present under OwnershipDespawn")
				}
			}
		})
	}
}

func TestHostMigrationChainedMidHandoverDropCleansAllDeadOwners(t *testing.T) {
	// Host 1 drops -> Host 2 promotes at epoch 2, then Host 2 drops BEFORE its epoch-2 checkpoint
	// finishes delivering to Peer 3 -> Peer 3 promotes at epoch 3 from Host 1's epoch-1 checkpoint.
	// Entities owned by BOTH dead Host 1 and dead Host 2 must be cleaned consistently per OwnershipPolicy.
	for _, tc := range []struct {
		name   string
		policy netplay.OwnershipPolicy
	}{
		{"release-to-server", netplay.OwnershipReleaseToServer},
		{"transfer-to-new-host", netplay.OwnershipTransferToNewHost},
		{"despawn", netplay.OwnershipDespawn},
	} {
		policy := tc.policy
		t.Run(tc.name, func(t *testing.T) {
			hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{Latency: 10 * time.Millisecond})
			tx1 := hub.AddPeer(1)
			tx2 := hub.AddPeer(2)
			tx3 := hub.AddPeer(3)

			sw1 := netplay.NewServerWorld(tx1)
			sw1.SetEpoch(1)
			e1 := sw1.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 1}}, netplay.Owner(1))
			e2 := sw1.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 2}}, netplay.Owner(2))
			e3 := sw1.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 3}}, netplay.Owner(3))

			mig1 := netplay.NewHostMigrator(netplay.HostMigrationConfig{
				Transport:          tx1,
				LocalID:            1,
				InitialHost:        1,
				InitialEpoch:       1,
				InitialRoster:      []netplay.PeerID{1, 2, 3},
				ServerWorld:        sw1,
				CheckpointInterval: -1,
				HeartbeatInterval:  -1,
			})
			mig2 := netplay.NewHostMigrator(netplay.HostMigrationConfig{
				Transport:          tx2,
				LocalID:            2,
				InitialHost:        1,
				InitialEpoch:       1,
				InitialRoster:      []netplay.PeerID{1, 2, 3},
				OwnershipPolicy:    policy,
				CheckpointInterval: 10 * time.Second, // does not emit epoch-2 checkpoint before dying
				HeartbeatInterval:  20 * time.Millisecond,
				HostTimeout:        120 * time.Millisecond,
				ElectionTimeout:    100 * time.Millisecond,
			})
			var promo3 netplay.MigrationPromotion
			var sw3 *netplay.ServerWorld
			var mig3 *netplay.HostMigrator
			mig3 = netplay.NewHostMigrator(netplay.HostMigrationConfig{
				Transport:         tx3,
				LocalID:           3,
				InitialHost:       1,
				InitialEpoch:      1,
				InitialRoster:     []netplay.PeerID{1, 2, 3},
				OwnershipPolicy:   policy,
				HeartbeatInterval: 20 * time.Millisecond,
				HostTimeout:       120 * time.Millisecond,
				ElectionTimeout:   100 * time.Millisecond,
				OnPromote: func(p netplay.MigrationPromotion) {
					promo3 = p
					sw3 = netplay.NewServerWorld(tx3)
					if err := mig3.RestoreServerWorld(sw3, p.Checkpoint); err != nil {
						t.Errorf("RestoreServerWorld: %v", err)
					}
				},
			})

			// Deliver epoch-1 checkpoint from Host 1 to Peers 2 and 3.
			if _, err := mig1.CheckpointNow(10); err != nil {
				t.Fatalf("CheckpointNow: %v", err)
			}
			hub.Advance(20 * time.Millisecond)
			mig2.Poll()
			mig3.Poll()

			// Host 1 drops; Peer 2 promotes at epoch 2 and Peer 3 sees Host 2's claim,
			// but Peer 2 NEVER sends an epoch-2 checkpoint before Peer 2 drops too!
			hub.RemovePeer(1)
			hub.Advance(150 * time.Millisecond)
			_ = mig2.Step(11)
			_ = mig3.Step(11)
			hub.Advance(20 * time.Millisecond)
			_ = mig3.Step(12)
			if !mig2.IsHost() || mig3.HostID() != 2 || mig3.Epoch() != 2 {
				t.Fatalf("expected Peer 2 promoted at epoch 2: mig2.IsHost=%v mig3=(host=%d,ep=%d)", mig2.IsHost(), mig3.HostID(), mig3.Epoch())
			}

			// Host 2 drops mid-handover before any epoch-2 checkpoint reaches Peer 3.
			hub.RemovePeer(2)
			for tick := uint32(13); tick <= 25; tick++ {
				hub.Advance(30 * time.Millisecond)
				if err := mig3.Step(tick); err != nil {
					t.Fatalf("mig3.Step(%d): %v", tick, err)
				}
				if mig3.IsHost() {
					break
				}
			}
			if !mig3.IsHost() || mig3.Epoch() < 3 || sw3 == nil {
				t.Fatalf("Peer 3 failed chained mid-handover promotion: host=%v epoch=%d sw3=%v", mig3.IsHost(), mig3.Epoch(), sw3 != nil)
			}

			// Verify Peer 3's own entity survived intact.
			if got, ok := sw3.Entity(e3); !ok || got.Owner != 3 {
				t.Fatalf("Peer 3 entity = (%+v, %v), want Owner=3", got, ok)
			}
			// Verify BOTH dead Host 1 and dead Host 2 entities were handled consistently in BOTH promo3.Checkpoint and sw3!
			cpByID := make(map[netplay.EntityID]netplay.EntityState, len(promo3.Checkpoint.Entities))
			for _, ent := range promo3.Checkpoint.Entities {
				cpByID[ent.ID] = ent
			}
			for _, deadID := range []netplay.EntityID{e1, e2} {
				gotSW, okSW := sw3.Entity(deadID)
				gotCP, okCP := cpByID[deadID]
				switch policy {
				case netplay.OwnershipReleaseToServer:
					if !okSW || gotSW.Owner != 0 || !okCP || gotCP.Owner != 0 {
						t.Fatalf("dead entity %d under release-to-server: sw=(%+v,%v) cp=(%+v,%v)", deadID, gotSW, okSW, gotCP, okCP)
					}
				case netplay.OwnershipTransferToNewHost:
					if !okSW || gotSW.Owner != 3 || !okCP || gotCP.Owner != 3 {
						t.Fatalf("dead entity %d under transfer-to-new-host: sw=(%+v,%v) cp=(%+v,%v)", deadID, gotSW, okSW, gotCP, okCP)
					}
				case netplay.OwnershipDespawn:
					if okSW || okCP {
						t.Fatalf("dead entity %d still present under despawn: okSW=%v okCP=%v", deadID, okSW, okCP)
					}
				}
			}
		})
	}
}

func TestHostMigrationAdversarialWirePacketsAndFencing(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	tx1 := hub.AddPeer(1) // healthy host
	tx2 := hub.AddPeer(2) // healthy client
	tx3 := hub.AddPeer(3) // rogue peer

	mig1 := netplay.NewHostMigrator(netplay.HostMigrationConfig{
		Transport:          tx1,
		LocalID:            1,
		InitialHost:        1,
		InitialEpoch:       1,
		InitialRoster:      []netplay.PeerID{1, 2, 3},
		CheckpointInterval: -1,
		HeartbeatInterval:  -1,
		HostTimeout:        200 * time.Millisecond,
	})
	mig2 := netplay.NewHostMigrator(netplay.HostMigrationConfig{
		Transport:          tx2,
		LocalID:            2,
		InitialHost:        1,
		InitialEpoch:       1,
		InitialRoster:      []netplay.PeerID{1, 2, 3},
		MaxCheckpointSize:  128,
		CheckpointInterval: -1,
		HeartbeatInterval:  -1,
		HostTimeout:        200 * time.Millisecond,
		ElectionTimeout:    200 * time.Millisecond,
	})

	// 1. Spoofed non-graceful HostClaim from rogue Peer 3 while Host 1 is healthy and connected
	//    must be rejected by BOTH healthy Host 1 and healthy Client 2.
	makeClaim := func(epoch uint32, prevHost netplay.PeerID, flags byte) []byte {
		b := make([]byte, 18)
		b[0] = (netplay.HostMigrationVersion << 4) | 4
		binary.LittleEndian.PutUint32(b[1:5], epoch)
		binary.LittleEndian.PutUint32(b[5:9], uint32(prevHost))
		b[17] = flags
		return b
	}
	_ = tx3.Send(1, netplay.ChannelReliableOrdered, makeClaim(2, 1, 1))
	_ = tx3.Send(2, netplay.ChannelReliableOrdered, makeClaim(2, 1, 1))
	// 2. Huge future claimEpoch jump (> len(roster)+1 == 4) must be rejected.
	_ = tx3.Send(1, netplay.ChannelReliableOrdered, makeClaim(999, 1, 3))
	_ = tx3.Send(2, netplay.ChannelReliableOrdered, makeClaim(999, 1, 3))
	hub.Advance(0)
	mig1.Poll()
	mig2.Poll()
	if !mig1.IsHost() || mig1.Epoch() != 1 {
		t.Fatalf("healthy host 1 abdicated to spoofed claim: host=%v epoch=%d", mig1.IsHost(), mig1.Epoch())
	}
	if mig2.HostID() != 1 || mig2.Epoch() != 1 {
		t.Fatalf("healthy client 2 switched on spoofed claim while host 1 alive: host=%d epoch=%d", mig2.HostID(), mig2.Epoch())
	}

	// 3. After Host 1 drops, an adversarial prevHost eviction targeting localID (2) must be refused
	//    on a legitimate epoch-2 HostClaim from Peer 3.
	hub.RemovePeer(1)
	_ = tx3.Send(2, netplay.ChannelReliableOrdered, makeClaim(2, 2, 3)) // attempts to evict localID=2!
	hub.Advance(0)
	mig2.Poll()
	if mig2.HostID() != 3 || mig2.Epoch() != 2 {
		t.Fatalf("expected claim from 3 after Host 1 dropped to advance epoch 2: host=%d epoch=%d", mig2.HostID(), mig2.Epoch())
	}
	roster2 := mig2.Roster()
	has1, has2 := false, false
	for _, r := range roster2 {
		if r.Peer == 1 {
			has1 = true
		}
		if r.Peer == 2 {
			has2 = true
		}
	}
	if !has2 || !has1 {
		t.Fatalf("prevHost targeting localID evicted wrong peer: roster=%+v", roster2)
	}

	// 4. Multi-part adversarial checkpoints from current host (3):
	//    - mismatched partTotal, duplicate partIdx, out-of-order partIdx, over-MaxCheckpointSize (128).
	//    None of these may reset lastHostContact!
	makePart := func(epoch, seq uint32, idx, total uint16, data []byte) []byte {
		b := make([]byte, 13+len(data))
		b[0] = (netplay.HostMigrationVersion << 4) | 2
		binary.LittleEndian.PutUint32(b[1:5], epoch)
		binary.LittleEndian.PutUint32(b[5:9], seq)
		binary.LittleEndian.PutUint16(b[9:11], idx)
		binary.LittleEndian.PutUint16(b[11:13], total)
		copy(b[13:], data)
		return b
	}
	// Advance 150ms (below 200ms HostTimeout) and send malformed/oversized/mismatched checkpoint parts.
	hub.Advance(150 * time.Millisecond)
	// Part 1 of 2 arriving out-of-order first, then duplicate part 1, then mismatched partTotal=3, then oversized chunk > 128B.
	_ = tx3.Send(2, netplay.ChannelReliableOrdered, makePart(2, 1, 1, 2, bytes.Repeat([]byte("A"), 40)))
	_ = tx3.Send(2, netplay.ChannelReliableOrdered, makePart(2, 1, 1, 2, bytes.Repeat([]byte("A"), 40)))
	_ = tx3.Send(2, netplay.ChannelReliableOrdered, makePart(2, 1, 0, 3, bytes.Repeat([]byte("B"), 40)))
	_ = tx3.Send(2, netplay.ChannelReliableOrdered, makePart(2, 2, 0, 1, bytes.Repeat([]byte("C"), 200)))
	hub.Advance(0)
	mig2.Poll()
	if mig2.Stats().MalformedMessages < 2 {
		t.Fatalf("expected malformed message counts for mismatched/oversized parts, got %+v", mig2.Stats())
	}

	// Advance another 80ms (total 230ms > 200ms HostTimeout): because invalid parts must NOT have reset
	// lastHostContact, Peer 2 MUST now time out Host 3 and start electing!
	hub.Advance(80 * time.Millisecond)
	if err := mig2.Step(10); err != nil {
		t.Fatalf("mig2.Step: %v", err)
	}
	if mig2.State() != netplay.MigrationElecting && !mig2.IsHost() {
		t.Fatalf("malformed checkpoint parts wrongly refreshed lastHostContact: state=%v host=%v", mig2.State(), mig2.IsHost())
	}

	// 5. While in MigrationElecting, a checkpoint part arriving from the old host must be rejected.
	if mig2.State() == netplay.MigrationElecting {
		beforeStale := mig2.Stats().StaleMessagesRejected
		validCP, err := netplay.EncodeCheckpoint(netplay.MigrationCheckpoint{
			Epoch: 2, Seq: 9, Tick: 20, Host: 3, NextEntityID: 2,
			Roster: []netplay.RosterEntry{{Peer: 1, JoinSeq: 1}, {Peer: 2, JoinSeq: 2}, {Peer: 3, JoinSeq: 3}},
		}, 4096)
		if err != nil {
			t.Fatalf("EncodeCheckpoint: %v", err)
		}
		_ = tx3.Send(2, netplay.ChannelReliableOrdered, makePart(2, 9, 0, 1, validCP))
		hub.Advance(0)
		mig2.Poll()
		if mig2.Stats().StaleMessagesRejected <= beforeStale {
			t.Fatalf("checkpoint arriving during MigrationElecting was not rejected: stats=%+v", mig2.Stats())
		}
	}

	// 6. ServerWorld.Restore with EntityID(math.MaxUint32) must not wrap nextID to 0 or collide on Spawn.
	swMax := netplay.NewServerWorld(tx1)
	swMax.Restore([]netplay.EntityState{
		{ID: netplay.EntityID(math.MaxUint32), ComponentState: netplay.ComponentState{Kind: 1, X: 5}},
		{ID: 1, ComponentState: netplay.ComponentState{Kind: 1, X: 1}},
	}, netplay.EntityID(math.MaxUint32))
	spawned := swMax.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 2}})
	if spawned == 0 || spawned == 1 || spawned == netplay.EntityID(math.MaxUint32) {
		t.Fatalf("Spawn after MaxUint32 Restore returned invalid/colliding ID %d", spawned)
	}
	if _, ok := swMax.Entity(netplay.EntityID(math.MaxUint32)); !ok {
		t.Fatalf("MaxUint32 restored entity was overwritten")
	}
}

func TestHostMigrationNilTransportNegativeTimeoutRosterCapAndBoundedEvents(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	tx1 := hub.AddPeer(1)
	tx2 := hub.AddPeer(2)

	// Negative ElectionTimeout must default to DefaultElectionTimeout (not instant 0ms re-election).
	mig2 := netplay.NewHostMigrator(netplay.HostMigrationConfig{
		Transport:       tx2,
		LocalID:         2,
		InitialHost:     1,
		InitialEpoch:    1,
		InitialRoster:   []netplay.PeerID{1, 2, 3},
		HostTimeout:     100 * time.Millisecond,
		ElectionTimeout: -5 * time.Second,
	})
	// RebindTransport(nil): Step must NOT treat nil transport as hostGone/candGone failover.
	mig2.RebindTransport(nil)
	hub.Advance(50 * time.Millisecond)
	if err := mig2.Step(1); err != nil {
		t.Fatalf("Step with nil transport: %v", err)
	}
	if mig2.State() != netplay.MigrationIdle || mig2.HostID() != 1 {
		t.Fatalf("nil transport triggered spurious failover: state=%v host=%d", mig2.State(), mig2.HostID())
	}

	// AddRosterPeer must cap cleanly at MaxMigrationRosterPeers.
	mig1 := netplay.NewHostMigrator(netplay.HostMigrationConfig{
		Transport:          tx1,
		LocalID:            1,
		InitialHost:        1,
		InitialEpoch:       1,
		CheckpointInterval: -1,
		HeartbeatInterval:  -1,
	})
	for i := range netplay.MaxMigrationRosterPeers + 20 {
		mig1.AddRosterPeer(netplay.PeerID(i+1), "")
	}
	if got := len(mig1.Roster()); got != netplay.MaxMigrationRosterPeers {
		t.Fatalf("len(Roster) = %d, want MaxMigrationRosterPeers (%d)", got, netplay.MaxMigrationRosterPeers)
	}

	// Bounded HostMigrator.events: 100 checkpoints delivered to a client without draining NextEvent
	// must coalesce unread MigrationEventCheckpoint entries (never unbounded growth) and keep queue <= 64.
	hubB := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	txB1 := hubB.AddPeer(1)
	txB2 := hubB.AddPeer(2)
	migHostB := netplay.NewHostMigrator(netplay.HostMigrationConfig{
		Transport:          txB1,
		LocalID:            1,
		InitialHost:        1,
		InitialEpoch:       1,
		InitialRoster:      []netplay.PeerID{1, 2},
		CheckpointInterval: -1,
		HeartbeatInterval:  -1,
	})
	migClientB := netplay.NewHostMigrator(netplay.HostMigrationConfig{
		Transport:          txB2,
		LocalID:            2,
		InitialHost:        1,
		InitialEpoch:       1,
		InitialRoster:      []netplay.PeerID{1, 2},
		CheckpointInterval: -1,
		HeartbeatInterval:  -1,
	})
	for tick := uint32(1); tick <= 100; tick++ {
		if _, err := migHostB.CheckpointNow(tick); err != nil {
			t.Fatalf("CheckpointNow(%d): %v", tick, err)
		}
		hubB.Advance(0)
		migClientB.Poll()
	}
	var events []netplay.MigrationEvent
	for {
		ev, ok := migClientB.NextEvent()
		if !ok {
			break
		}
		events = append(events, ev)
	}
	if len(events) != 1 || events[0].Kind != netplay.MigrationEventCheckpoint || events[0].Checkpoint.Tick != 100 {
		t.Fatalf("expected unread checkpoints to coalesce to latest tick 100, got len=%d events=%+v", len(events), events)
	}
}

func TestHostMigrationLowestRTTEndToEndAndAckedPeers(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{Latency: 10 * time.Millisecond})
	ids := []netplay.PeerID{1, 2, 3, 4}
	nodes := make([]*netplay.HostMigrator, len(ids))
	for i, id := range ids {
		tx := hub.AddPeer(id)
		nodes[i] = netplay.NewHostMigrator(netplay.HostMigrationConfig{
			Transport:          tx,
			LocalID:            id,
			InitialHost:        1,
			InitialEpoch:       1,
			InitialRoster:      ids,
			ElectionPolicy:     netplay.ElectLowestRTT,
			CheckpointInterval: 40 * time.Millisecond,
			HeartbeatInterval:  20 * time.Millisecond,
			HostTimeout:        150 * time.Millisecond,
			ElectionTimeout:    150 * time.Millisecond,
		})
	}
	// Host 1 records explicit RTTs: Peer 4 (8ms) < Peer 3 (8ms, tie -> Peer 3 wins!) < Peer 2 (60ms).
	nodes[0].SetPeerRTT(2, 60*time.Millisecond)
	nodes[0].SetPeerRTT(3, 8*time.Millisecond)
	nodes[0].SetPeerRTT(4, 8*time.Millisecond)

	if _, err := nodes[0].CheckpointNow(10); err != nil {
		t.Fatalf("CheckpointNow: %v", err)
	}
	for tick := uint32(11); tick <= 14; tick++ {
		hub.Advance(20 * time.Millisecond)
		for _, m := range nodes {
			_ = m.Step(tick)
		}
	}
	// Initial Host 1 has not run a migration promotion claim yet, so AckedPeers is empty until failover.
	if acked := nodes[0].AckedPeers(); len(acked) != 0 {
		t.Fatalf("Host 1 AckedPeers before failover = %v, want empty", acked)
	}

	// Host 1 drops abruptly -> ElectLowestRTT must deterministically elect Peer 3 (8ms, lower PeerID than 4).
	hub.RemovePeer(1)
	for tick := uint32(15); tick <= 30; tick++ {
		hub.Advance(25 * time.Millisecond)
		for _, m := range nodes[1:] {
			if err := m.Step(tick); err != nil {
				t.Fatalf("peer %d Step(%d): %v", m.LocalID(), tick, err)
			}
		}
	}
	if !nodes[2].IsHost() || nodes[2].Epoch() != 2 {
		t.Fatalf("expected Peer 3 to win ElectLowestRTT tie-break: host=%v epoch=%d", nodes[2].IsHost(), nodes[2].Epoch())
	}
	for _, m := range nodes[1:] {
		if m.HostID() != 3 || m.Epoch() != 2 {
			t.Fatalf("peer %d converged to host=%d epoch=%d, want (3, 2)", m.LocalID(), m.HostID(), m.Epoch())
		}
	}
	// Promoted Host 3's AckedPeers must reflect surviving peers 2 and 4 acknowledging its epoch-2 claim!
	if acked := nodes[2].AckedPeers(); !slices.Equal(acked, []netplay.PeerID{2, 4}) {
		t.Fatalf("Host 3 AckedPeers after failover = %v, want [2 4]", acked)
	}
}

func TestHostMigrationLockstepAndRollbackSetHostEdgeCases(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	t1 := hub.AddPeer(1)
	t2 := hub.AddPeer(2)
	t3 := hub.AddPeer(3)
	t4 := hub.AddPeer(4) // late joiner (!joined)

	peers := []netplay.PeerID{1, 2, 3}
	ls1 := netplay.NewLockstepSession(netplay.LockstepConfig{Transport: t1, Sim: newCrowdSim(), Peers: peers, Host: 1})
	ls4 := netplay.NewLockstepSession(netplay.LockstepConfig{Transport: t4, Sim: newCrowdSim(), Join: true, Host: 1})

	rb1 := netplay.NewRollbackSession(netplay.RollbackConfig{Transport: t1, Sim: newCrowdSim(), Peers: peers, Host: 1})
	rb4 := netplay.NewRollbackSession(netplay.RollbackConfig{Transport: t4, Sim: newCrowdSim(), Join: true, Host: 1})
	_ = t2
	_ = t3

	// 1. While !joined, SetHost(localID) must be refused with ErrUnknownPeer,
	//    and switching to a valid remote host succeeds and resets any partial assembly cleanly.
	if err := ls4.SetHost(4); !errors.Is(err, netplay.ErrUnknownPeer) {
		t.Fatalf("unjoined lockstep SetHost(localID) = %v, want ErrUnknownPeer", err)
	}
	if err := rb4.SetHost(4); !errors.Is(err, netplay.ErrUnknownPeer) {
		t.Fatalf("unjoined rollback SetHost(localID) = %v, want ErrUnknownPeer", err)
	}
	if err := ls4.SetHost(2); err != nil || ls4.Host() != 2 {
		t.Fatalf("unjoined lockstep SetHost(2) = %v (host=%d)", err, ls4.Host())
	}
	if err := rb4.SetHost(2); err != nil || rb4.Host() != 2 {
		t.Fatalf("unjoined rollback SetHost(2) = %v (host=%d)", err, rb4.Host())
	}

	// 2. When joined, a peer with a scheduled leave (RemovePeer) must be refused as the new host.
	if _, err := ls1.RemovePeer(3); err != nil {
		t.Fatalf("ls1.RemovePeer(3): %v", err)
	}
	if err := ls1.SetHost(3); !errors.Is(err, netplay.ErrUnknownPeer) {
		t.Fatalf("lockstep SetHost(leaving peer 3) = %v, want ErrUnknownPeer", err)
	}
	if _, err := rb1.RemovePeer(3); err != nil {
		t.Fatalf("rb1.RemovePeer(3): %v", err)
	}
	if err := rb1.SetHost(3); !errors.Is(err, netplay.ErrUnknownPeer) {
		t.Fatalf("rollback SetHost(leaving peer 3) = %v, want ErrUnknownPeer", err)
	}

	// 3. Stepping down from host clears pending joins so a later promotion does not leak stale pending entries.
	if _, err := ls1.AddPeer(4); err != nil {
		t.Fatalf("ls1.AddPeer(4): %v", err)
	}
	if err := ls1.SetHost(2); err != nil {
		t.Fatalf("ls1.SetHost(2): %v", err)
	}
	if _, err := ls1.AddPeer(5); !errors.Is(err, netplay.ErrNotHost) {
		t.Fatalf("ls1.AddPeer after stepping down = %v, want ErrNotHost", err)
	}
	if _, err := rb1.AddPeer(4); err != nil {
		t.Fatalf("rb1.AddPeer(4): %v", err)
	}
	if err := rb1.SetHost(2); err != nil {
		t.Fatalf("rb1.SetHost(2): %v", err)
	}
	if _, err := rb1.AddPeer(5); !errors.Is(err, netplay.ErrNotHost) {
		t.Fatalf("rb1.AddPeer after stepping down = %v, want ErrNotHost", err)
	}
}
