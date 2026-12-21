package roomstate_test

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/roomstate"
)

func TestStateSnapshotRoundTripAndStrictValidation(t *testing.T) {
	s := roomstate.New()
	s.Set("round", float64(5), roomstate.ViewAll, "", "")
	s.Set("alice.hand", "AK", roomstate.ViewOwner, "alice", "")
	s.Set("red.plan", "flank", roomstate.ViewTeam, "", "red")
	s.Set("deck", "secret", roomstate.ViewServer, "", "")

	raw, err := s.MarshalSnapshot()
	if err != nil {
		t.Fatalf("MarshalSnapshot: %v", err)
	}

	restored := roomstate.New()
	if err := restored.UnmarshalSnapshot(raw); err != nil {
		t.Fatalf("UnmarshalSnapshot: %v", err)
	}
	if restored.Version() != s.Version() {
		t.Fatalf("restored Version = %d, want %d", restored.Version(), s.Version())
	}

	// Verify per-viewer visibility contracts survived round-trip identically.
	aliceDelta, _, err := restored.Delta(0, "alice", "red")
	if err != nil {
		t.Fatalf("Delta(alice): %v", err)
	}
	var parsed struct {
		Version uint64         `json:"version"`
		Fields  map[string]any `json:"fields"`
	}
	if err := json.Unmarshal(aliceDelta, &parsed); err != nil {
		t.Fatalf("unmarshal delta: %v", err)
	}
	if parsed.Fields["round"] != float64(5) || parsed.Fields["alice.hand"] != "AK" || parsed.Fields["red.plan"] != "flank" {
		t.Fatalf("alice fields = %+v", parsed.Fields)
	}
	if _, leaked := parsed.Fields["deck"]; leaked {
		t.Fatalf("ViewServer field leaked to alice: %+v", parsed.Fields)
	}

	// Unknown JSON field, invalid view, and trailing tokens must be refused.
	if err := restored.UnmarshalSnapshot([]byte(`{"version":1,"fields":{},"extra":1}`)); err == nil {
		t.Fatalf("expected error on unknown field")
	}
	if err := restored.UnmarshalSnapshot([]byte(`{"version":1,"fields":{"x":{"value":1,"view":99}}}`)); !errors.Is(err, roomstate.ErrMalformedPacket) {
		t.Fatalf("invalid view err = %v, want ErrMalformedPacket", err)
	}
	if err := restored.UnmarshalSnapshot(append(slices.Clone(raw), []byte("{}")...)); !errors.Is(err, roomstate.ErrTrailingBytes) {
		t.Fatalf("trailing json err = %v, want ErrTrailingBytes", err)
	}
}

func TestRoomStateServerClientHostMigration(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{Latency: 10 * time.Millisecond})
	ids := []netplay.PeerID{1, 2, 3}

	type peerNode struct {
		id       netplay.PeerID
		router   *netplay.Router
		rsSub    *netplay.SubTransport
		migSub   *netplay.SubTransport
		lh       *netplay.ListenHost
		rsSrv    *roomstate.Server[*TableState]
		rsCli    *roomstate.Client[*TableState]
		migrator *netplay.HostMigrator
	}

	nodes := make([]*peerNode, len(ids))
	for i, id := range ids {
		tx := hub.AddPeer(id)
		r := netplay.NewRouter(tx)
		rsSub := r.Sub(netplay.KindRoomState)
		migSub := r.Sub(netplay.KindHostMigration)
		n := &peerNode{id: id, router: r, rsSub: rsSub, migSub: migSub}

		if id == 1 {
			n.lh = netplay.NewListenHostWithLocalID(rsSub, id)
			doc := NewTableState()
			doc.SetRound(3)
			doc.TableCards().Append("AS")
			doc.TableCards().Append("KH")
			n.rsSrv = roomstate.NewServer(n.lh.Server(), doc)
			n.rsSrv.SetEpoch(1)
			n.rsCli = roomstate.NewClient(n.lh.Local(), n.lh.ServerID(), NewTableState())
		} else {
			n.rsCli = roomstate.NewClient(rsSub, 1, NewTableState())
		}

		n.migrator = netplay.NewHostMigrator(netplay.HostMigrationConfig{
			Transport:          migSub,
			LocalID:            id,
			InitialHost:        1,
			InitialEpoch:       1,
			InitialRoster:      ids,
			CheckpointInterval: 40 * time.Millisecond,
			HeartbeatInterval:  20 * time.Millisecond,
			HostTimeout:        200 * time.Millisecond,
			ElectionTimeout:    150 * time.Millisecond,
			CaptureRoomState: func() []byte {
				if n.rsSrv == nil {
					return nil
				}
				return n.rsSrv.Snapshot(10, roomstate.Viewer{})
			},
			OnPromote: func(p netplay.MigrationPromotion) {
				n.lh = netplay.NewListenHostWithLocalID(n.rsSub, n.id)
				n.rsSrv = roomstate.NewServer(n.lh.Server(), NewTableState())
				if err := n.rsSrv.RestoreSnapshot(p.Checkpoint.RoomState, p.NewEpoch); err != nil {
					t.Errorf("peer %d RestoreSnapshot: %v", n.id, err)
				}
				n.rsCli.RetireEpoch(p.OldEpoch)
				n.rsCli.Rebind(n.lh.Local(), n.lh.ServerID())
			},
			OnHostChanged: func(h netplay.MigrationHandover) {
				n.rsCli.RetireEpoch(h.OldEpoch)
				n.rsCli.Rebind(nil, h.NewHost)
			},
		})
		nodes[i] = n
	}

	alive := map[netplay.PeerID]bool{1: true, 2: true, 3: true}
	step := func(tick uint32) {
		hub.Advance(20 * time.Millisecond)
		for _, n := range nodes {
			if !alive[n.id] {
				continue
			}
			n.router.Poll()
			if err := n.migrator.Step(tick); err != nil {
				t.Fatalf("peer %d migrator.Step: %v", n.id, err)
			}
		}
		for _, n := range nodes {
			if !alive[n.id] || n.rsSrv == nil || !n.migrator.IsHost() {
				continue
			}
			if err := n.rsSrv.Sync(tick); err != nil {
				t.Fatalf("peer %d rsSrv.Sync: %v", n.id, err)
			}
		}
		hub.Advance(20 * time.Millisecond)
		for _, n := range nodes {
			if !alive[n.id] {
				continue
			}
			n.router.Poll()
			if err := n.rsCli.Poll(); err != nil {
				t.Fatalf("peer %d rsCli.Poll: %v", n.id, err)
			}
		}
	}

	for tick := uint32(1); tick <= 6; tick++ {
		step(tick)
	}
	for _, n := range nodes {
		if n.rsCli.State().Round() != 3 || !slices.Equal(n.rsCli.State().TableCards().Slice(), []string{"AS", "KH"}) {
			t.Fatalf("peer %d initial roomstate mismatch: round=%d cards=%v", n.id, n.rsCli.State().Round(), n.rsCli.State().TableCards().Slice())
		}
	}

	// Host 1 abruptly drops -> Peer 2 promotes at epoch 2 with full room state restored.
	hub.RemovePeer(1)
	alive[1] = false
	for tick := uint32(7); tick <= 16; tick++ {
		step(tick)
	}

	if !nodes[1].migrator.IsHost() || nodes[1].migrator.Epoch() != 2 {
		t.Fatalf("peer 2 host=%v epoch=%d", nodes[1].migrator.IsHost(), nodes[1].migrator.Epoch())
	}
	// Mutate room state on promoted Host 2 and verify Peer 3 receives it under epoch 2.
	nodes[1].rsSrv.State().SetRound(4)
	nodes[1].rsSrv.State().TableCards().Append("QD")
	for tick := uint32(17); tick <= 20; tick++ {
		step(tick)
	}

	for _, idx := range []int{1, 2} {
		n := nodes[idx]
		if ep, ok := n.rsCli.Epoch(); !ok || ep != 2 {
			t.Fatalf("peer %d rsCli epoch = (%d, %v), want (2, true)", n.id, ep, ok)
		}
		if n.rsCli.ServerID() != 2 {
			t.Fatalf("peer %d rsCli ServerID = %d, want 2", n.id, n.rsCli.ServerID())
		}
		if n.rsCli.State().Round() != 4 || !slices.Equal(n.rsCli.State().TableCards().Slice(), []string{"AS", "KH", "QD"}) {
			t.Fatalf("peer %d post-migration roomstate mismatch: round=%d cards=%v", n.id, n.rsCli.State().Round(), n.rsCli.State().TableCards().Slice())
		}
	}

	// Stale epoch-1 packet from ghost Peer 1 must be ignored by Peer 3.
	ghost := hub.AddPeer(1)
	staleDoc := NewTableState()
	staleDoc.SetRound(99)
	staleSrv := roomstate.NewServer(ghost, staleDoc)
	staleSrv.SetEpoch(1)
	_ = staleSrv.Sync(999)
	hub.Advance(20 * time.Millisecond)
	nodes[2].router.Poll()
	_ = nodes[2].rsCli.Poll()
	if nodes[2].rsCli.State().Round() != 4 {
		t.Fatalf("peer 3 accepted stale epoch-1 roomstate: round=%d", nodes[2].rsCli.State().Round())
	}
}
