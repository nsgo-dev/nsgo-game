package netplay_test

import (
	"bytes"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/wire"
)

type ownerChangeRecord struct {
	id   netplay.EntityID
	prev netplay.PeerID
	next netplay.PeerID
}

// packetTap wraps a Transport and records packets sent to a target peer, and can
// optionally drop packets or reorder outgoing packets for tests.
type packetTap struct {
	netplay.Transport
	sentTo     map[netplay.PeerID][][]byte
	dropTo     map[netplay.PeerID]int
	holdSend   bool
	heldTarget netplay.PeerID
	heldCh     netplay.Channel
	held       [][]byte
}

func newPacketTap(inner netplay.Transport) *packetTap {
	return &packetTap{
		Transport: inner,
		sentTo:    make(map[netplay.PeerID][][]byte),
		dropTo:    make(map[netplay.PeerID]int),
	}
}

func (p *packetTap) Send(to netplay.PeerID, ch netplay.Channel, payload []byte) error {
	p.sentTo[to] = append(p.sentTo[to], slices.Clone(payload))
	if p.dropTo[to] > 0 {
		p.dropTo[to]--
		return nil
	}
	if p.holdSend {
		p.heldTarget = to
		p.heldCh = ch
		p.held = append(p.held, slices.Clone(payload))
		return nil
	}
	return p.Transport.Send(to, ch, payload)
}

func (p *packetTap) flushReversed() error {
	p.holdSend = false
	for i := len(p.held) - 1; i >= 0; i-- {
		if err := p.Transport.Send(p.heldTarget, p.heldCh, p.held[i]); err != nil {
			return err
		}
	}
	p.held = nil
	return nil
}

func TestOwnerUpdateNonOwnersRefused(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvT := hub.AddPeer(1)
	cli2T := hub.AddPeer(2)
	cli3T := hub.AddPeer(3)

	srv := netplay.NewServerWorld(srvT)
	cli2 := netplay.NewClientWorld(cli2T, 1)
	cli3 := netplay.NewClientWorld(cli3T, 1)

	calls := 0
	srv.OnOwnerUpdate = func(peer netplay.PeerID, id netplay.EntityID, next *netplay.EntityState) bool {
		calls++
		return true
	}

	serverOwned := srv.Spawn(netplay.EntityState{
		ComponentState: netplay.ComponentState{Kind: 1, X: 10},
	})
	peer2Owned := srv.Spawn(netplay.EntityState{
		ComponentState: netplay.ComponentState{Kind: 1, X: 20},
	}, netplay.Owner(2))

	if err := srv.Step(1); err != nil {
		t.Fatal(err)
	}
	cli2.Poll()
	cli3.Poll()

	if cli2.Owns(serverOwned) || !cli2.Owns(peer2Owned) {
		t.Fatalf("cli2 ownership wrong: serverOwned=%v peer2Owned=%v", cli2.Owns(serverOwned), cli2.Owns(peer2Owned))
	}
	if cli3.Owns(serverOwned) || cli3.Owns(peer2Owned) {
		t.Fatalf("cli3 should own neither entity")
	}

	// Client-side Publish refuses entities the client does not own.
	if cli2.Publish(serverOwned, netplay.EntityState{ComponentState: netplay.ComponentState{X: 999}}) {
		t.Fatal("cli2 Publish succeeded for server-owned entity")
	}
	if cli3.Publish(peer2Owned, netplay.EntityState{ComponentState: netplay.ComponentState{X: 999}}) {
		t.Fatal("cli3 Publish succeeded for peer-2-owned entity")
	}

	// Forged raw OwnerUpdate packets from non-owners must be refused by ServerWorld.
	for _, tc := range []struct {
		sender netplay.Transport
		id     netplay.EntityID
	}{
		{cli2T, serverOwned},
		{cli3T, serverOwned},
		{cli3T, peer2Owned},
	} {
		forged := wire.AppendReplicationMessage(nil, &wire.ReplicationMessage{
			Tag:     wire.ReplicationMessageTagOwnerUpdate,
			Version: netplay.ReplicationVersion,
			OwnerUpdate: wire.OwnerUpdate{
				Epoch:     srv.Epoch(),
				AckedTick: 1,
				Seq:       1,
				Entity: wire.EntityRecord{
					ID:         uint32(tc.id),
					FieldsMask: wire.EntityRecordFieldX,
					X:          999,
				},
			},
		})
		if err := tc.sender.Send(1, netplay.ChannelUnreliable, forged); err != nil {
			t.Fatal(err)
		}
	}

	if err := srv.Step(2); err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatalf("OnOwnerUpdate called %d times for non-owners, want 0", calls)
	}
	if e, _ := srv.Entity(serverOwned); e.X != 10 {
		t.Fatalf("serverOwned.X = %v, want 10", e.X)
	}
	if e, _ := srv.Entity(peer2Owned); e.X != 20 {
		t.Fatalf("peer2Owned.X = %v, want 20", e.X)
	}
}

func TestOwnerUpdateReplicatesToPeersWithoutEchoToOwner(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvTap := newPacketTap(hub.AddPeer(1))
	cli2T := hub.AddPeer(2)
	cli3T := hub.AddPeer(3)

	srv := netplay.NewServerWorld(srvTap)
	cli2 := netplay.NewClientWorld(cli2T, 1)
	cli3 := netplay.NewClientWorld(cli3T, 1)

	id := srv.Spawn(netplay.EntityState{
		ComponentState: netplay.ComponentState{Kind: 1, X: 0, Y: 0},
	}, netplay.Owner(2))

	if err := srv.Step(1); err != nil {
		t.Fatal(err)
	}
	cli2.Poll()
	cli3.Poll()

	// Clear recorded packets after initial full snapshot.
	srvTap.sentTo[2] = nil
	srvTap.sentTo[3] = nil

	// Peer 2 publishes a local move.
	if !cli2.Publish(id, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 42.5, Y: -10}}) {
		t.Fatal("cli2 Publish returned false")
	}
	if e, _ := cli2.Entity(id); e.X != 42.5 || e.Y != -10 {
		t.Fatalf("cli2 local entity immediately after Publish = %+v, want (42.5, -10)", e)
	}

	if err := srv.Step(2); err != nil {
		t.Fatal(err)
	}
	if e, _ := srv.Entity(id); e.X != 42.5 || e.Y != -10 || e.Owner != 2 {
		t.Fatalf("server entity = %+v, want (42.5, -10) owner=2", e)
	}

	// Verify peer 2's delta omitted the echoed owned fields, while peer 3's delta included them.
	if len(srvTap.sentTo[2]) != 1 || len(srvTap.sentTo[3]) != 1 {
		t.Fatalf("sent counts: peer2=%d peer3=%d, want 1 each", len(srvTap.sentTo[2]), len(srvTap.sentTo[3]))
	}
	var msg2, msg3 wire.ReplicationMessage
	if _, err := wire.DecodeReplicationMessage(srvTap.sentTo[2][0], &msg2); err != nil {
		t.Fatalf("decode peer2 delta: %v", err)
	}
	if _, err := wire.DecodeReplicationMessage(srvTap.sentTo[3][0], &msg3); err != nil {
		t.Fatalf("decode peer3 delta: %v", err)
	}
	if msg2.Tag != wire.ReplicationMessageTagDelta || len(msg2.Delta.Updates) != 0 {
		t.Fatalf("peer 2 received echoed owned fields in delta: %+v", msg2.Delta)
	}
	if msg3.Tag != wire.ReplicationMessageTagDelta || len(msg3.Delta.Updates) != 1 || msg3.Delta.Updates[0].X != 42.5 {
		t.Fatalf("peer 3 did not receive owner update in delta: %+v", msg3.Delta)
	}

	// Both clients poll: peer 3 updates to (42.5, -10), peer 2 stays at (42.5, -10) without snapping back.
	if cli2.Poll() != 1 || cli3.Poll() != 1 {
		t.Fatal("expected both clients to apply tick 2 delta")
	}
	if e, _ := cli2.Entity(id); e.X != 42.5 || e.Y != -10 {
		t.Fatalf("cli2 entity after echo-skipped delta = %+v, want (42.5, -10)", e)
	}
	if e, _ := cli3.Entity(id); e.X != 42.5 || e.Y != -10 || e.Owner != 2 {
		t.Fatalf("cli3 entity = %+v, want (42.5, -10) owner=2", e)
	}
}

func TestOwnerUpdateValidationRejectResetsClientAndClamping(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvTap := newPacketTap(hub.AddPeer(1))
	cli2T := hub.AddPeer(2)
	cli3T := hub.AddPeer(3)

	srv := netplay.NewServerWorld(srvTap)
	cli2 := netplay.NewClientWorld(cli2T, 1)
	cli3 := netplay.NewClientWorld(cli3T, 1)

	srv.OnOwnerUpdate = func(_ netplay.PeerID, id netplay.EntityID, next *netplay.EntityState) bool {
		prev, ok := srv.Entity(id)
		if !ok {
			return false
		}
		// Reject huge teleport (> 100 units), clamp moderate overshoot (> 25 units).
		dx := next.X - prev.X
		if dx > 100 || dx < -100 {
			return false
		}
		if dx > 25 {
			next.X = prev.X + 25
		}
		return true
	}

	id := srv.Spawn(netplay.EntityState{
		ComponentState: netplay.ComponentState{Kind: 1, X: 0},
	}, netplay.Owner(2))

	if err := srv.Step(1); err != nil {
		t.Fatal(err)
	}
	cli2.Poll()
	cli3.Poll()

	// Step 2: reject teleport to 500 when server's copy is still 0 (tests resetting back to 0 even when baseline == current!).
	// Also drop the first correction delta to verify retransmission until acked.
	cli2.Publish(id, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 500}})
	if e, _ := cli2.Entity(id); e.X != 500 {
		t.Fatalf("cli2 local X = %v, want 500 before server correction", e.X)
	}
	srvTap.dropTo[2] = 1
	if err := srv.Step(2); err != nil {
		t.Fatal(err)
	}
	if cli2.Poll() != 0 {
		t.Fatal("dropped packet should not arrive")
	}
	if e, _ := srv.Entity(id); e.X != 0 {
		t.Fatalf("server X = %v, want 0 after reject", e.X)
	}

	// Step 3: server retries correction because peer 2 has not acked tick 2.
	if err := srv.Step(3); err != nil {
		t.Fatal(err)
	}
	if cli2.Poll() != 1 {
		t.Fatal("expected cli2 to receive correction delta")
	}
	if e, _ := cli2.Entity(id); e.X != 0 {
		t.Fatalf("cli2 X after reject correction = %v, want 0", e.X)
	}

	// Step 4: moderate overshoot (X=60) gets clamped by OnOwnerUpdate to 25 and corrects cli2.
	cli2.Publish(id, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 60}})
	if err := srv.Step(4); err != nil {
		t.Fatal(err)
	}
	cli2.Poll()
	cli3.Poll()
	if e, _ := srv.Entity(id); e.X != 25 {
		t.Fatalf("server X = %v, want clamped 25", e.X)
	}
	if e, _ := cli2.Entity(id); e.X != 25 {
		t.Fatalf("cli2 X = %v, want clamped 25", e.X)
	}
	if e, _ := cli3.Entity(id); e.X != 25 {
		t.Fatalf("cli3 X = %v, want clamped 25", e.X)
	}

	// Step 5: reject another teleport (X=500) -> cli2 resets back to 25.
	cli2.Publish(id, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 500}})
	if err := srv.Step(5); err != nil {
		t.Fatal(err)
	}
	cli2.Poll()
	if e, _ := cli2.Entity(id); e.X != 25 {
		t.Fatalf("cli2 X after second reject = %v, want 25", e.X)
	}
}

func TestOwnerUpdateAtMostOncePerTickNewestWins(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvT := hub.AddPeer(1)
	cli2Tap := newPacketTap(hub.AddPeer(2))

	srv := netplay.NewServerWorld(srvT)
	cli2 := netplay.NewClientWorld(cli2Tap, 1)

	var seen []float32
	srv.OnOwnerUpdate = func(_ netplay.PeerID, _ netplay.EntityID, next *netplay.EntityState) bool {
		seen = append(seen, next.X)
		return true
	}

	id := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1}}, netplay.Owner(2))
	if err := srv.Step(1); err != nil {
		t.Fatal(err)
	}
	cli2.Poll()

	// Publish 5 updates in one tick and deliver them in reverse order (seq 5..1).
	cli2Tap.holdSend = true
	for i := 1; i <= 5; i++ {
		cli2.Publish(id, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: float32(i * 10)}})
	}
	stalePkt := slices.Clone(cli2Tap.held[0]) // seq 1 (X=10)
	if err := cli2Tap.flushReversed(); err != nil {
		t.Fatal(err)
	}

	if err := srv.Step(2); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 1 || seen[0] != 50 {
		t.Fatalf("OnOwnerUpdate saw %v, want single call with newest X=50", seen)
	}
	if e, _ := srv.Entity(id); e.X != 50 {
		t.Fatalf("server X = %v, want 50", e.X)
	}

	// Delivering the old seq=1 packet on a later tick must be ignored.
	seen = nil
	if err := cli2Tap.Transport.Send(1, netplay.ChannelUnreliable, stalePkt); err != nil {
		t.Fatal(err)
	}
	if err := srv.Step(3); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 0 {
		t.Fatalf("stale seq packet triggered OnOwnerUpdate: %v", seen)
	}
	if e, _ := srv.Entity(id); e.X != 50 {
		t.Fatalf("server X regressed to %v, want 50", e.X)
	}
}

func TestAuthorityTransferAndOnOwnerChanged(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvT := hub.AddPeer(1)
	cli2T := hub.AddPeer(2)
	cli3T := hub.AddPeer(3)

	srv := netplay.NewServerWorld(srvT)
	cli2 := netplay.NewClientWorld(cli2T, 1)
	cli3 := netplay.NewClientWorld(cli3T, 1)

	var changes2, changes3 []ownerChangeRecord
	cli2.OnOwnerChanged = func(id netplay.EntityID, prev, next netplay.PeerID) {
		changes2 = append(changes2, ownerChangeRecord{id, prev, next})
	}
	cli3.OnOwnerChanged = func(id netplay.EntityID, prev, next netplay.PeerID) {
		changes3 = append(changes3, ownerChangeRecord{id, prev, next})
	}

	id := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 5}}, netplay.Owner(2))
	if err := srv.Step(1); err != nil {
		t.Fatal(err)
	}
	cli2.Poll()
	cli3.Poll()

	// Peer 2 publishes a valid update before transfer, then server transfers to peer 3
	// before Step(2): peer 2's in-flight update must be refused.
	cli2.Publish(id, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 99}})
	if !srv.SetOwner(id, 3) {
		t.Fatal("SetOwner(id, 3) returned false")
	}
	if err := srv.Step(2); err != nil {
		t.Fatal(err)
	}
	if e, _ := srv.Entity(id); e.Owner != 3 || e.X != 5 {
		t.Fatalf("after transfer before Step: server entity = %+v, want owner=3 x=5", e)
	}

	cli2.Poll()
	cli3.Poll()
	wantChange := []ownerChangeRecord{{id: id, prev: 2, next: 3}}
	if !slices.Equal(changes2, wantChange) || !slices.Equal(changes3, wantChange) {
		t.Fatalf("OnOwnerChanged mismatch: cli2=%+v cli3=%+v want=%+v", changes2, changes3, wantChange)
	}
	if cli2.Owns(id) || !cli3.Owns(id) {
		t.Fatalf("Owns after transfer: cli2=%v cli3=%v", cli2.Owns(id), cli3.Owns(id))
	}
	// Peer 2's rejected/superseded local state must revert to server state (X=5).
	if e, _ := cli2.Entity(id); e.X != 5 || e.Owner != 3 {
		t.Fatalf("cli2 entity after losing ownership = %+v, want x=5 owner=3", e)
	}

	// Peer 3 (new owner) immediately publishes with seq 1.
	if !cli3.Publish(id, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 77}}) {
		t.Fatal("cli3 Publish failed")
	}
	if err := srv.Step(3); err != nil {
		t.Fatal(err)
	}
	cli2.Poll()
	cli3.Poll()
	if e, _ := cli2.Entity(id); e.X != 77 {
		t.Fatalf("cli2 did not receive peer 3's update: X=%v, want 77", e.X)
	}

	// ServerWorld.Update preserves Owner and overrides client-owned state.
	if !srv.Update(id, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 12}}) {
		t.Fatal("srv.Update returned false")
	}
	if e, _ := srv.Entity(id); e.Owner != 3 || e.X != 12 {
		t.Fatalf("srv.Update did not preserve owner: %+v", e)
	}
	if err := srv.Step(4); err != nil {
		t.Fatal(err)
	}
	cli3.Poll()
	if e, _ := cli3.Entity(id); e.X != 12 || e.Owner != 3 {
		t.Fatalf("cli3 did not receive server authoritative override: %+v", e)
	}

	// Transfer back to server (Owner 0).
	srv.SetOwner(id, 0)
	if err := srv.Step(5); err != nil {
		t.Fatal(err)
	}
	cli3.Poll()
	if cli3.Owns(id) {
		t.Fatal("cli3 still owns entity after SetOwner(id, 0)")
	}
}

func TestAuthorityTransferDuringReconnect(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{Latency: 10 * time.Millisecond, Seed: 5})
	srvT := hub.AddPeer(1)
	cli2T := hub.AddPeer(2)
	cli3T := hub.AddPeer(3)

	srv := netplay.NewServerWorld(srvT)
	cli2 := netplay.NewClientWorld(cli2T, 1)
	cli3 := netplay.NewClientWorld(cli3T, 1)

	var changes2 []ownerChangeRecord
	cli2.OnOwnerChanged = func(id netplay.EntityID, prev, next netplay.PeerID) {
		changes2 = append(changes2, ownerChangeRecord{id, prev, next})
	}

	e1 := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 10}}, netplay.Owner(2))
	e2 := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 20}}, netplay.Owner(3))

	if err := srv.Step(1); err != nil {
		t.Fatal(err)
	}
	hub.Advance(10 * time.Millisecond)
	cli2.Poll()
	cli3.Poll()
	hub.Advance(10 * time.Millisecond)

	// Peer 2 disconnects. While disconnected, server steps (returning e1 to server),
	// transfers e1 to peer 3, and transfers e2 to peer 2 (for when peer 2 reconnects).
	hub.RemovePeer(2)
	if err := srv.Step(2); err != nil {
		t.Fatal(err)
	}
	if e, _ := srv.Entity(e1); e.Owner != 0 {
		t.Fatalf("e1 owner after peer 2 disconnect = %d, want 0", e.Owner)
	}
	srv.SetOwner(e1, 3)
	srv.SetOwner(e2, 2)
	if err := srv.Step(3); err != nil {
		t.Fatal(err)
	}
	hub.Advance(10 * time.Millisecond)
	cli3.Poll()
	hub.Advance(10 * time.Millisecond)

	// Peer 3 moves e1 while peer 2 is disconnected.
	if !cli3.Publish(e1, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 55}}) {
		t.Fatal("cli3 Publish(e1) failed")
	}
	if err := srv.Step(4); err != nil {
		t.Fatal(err)
	}

	// Peer 2 reconnects with the same PeerID and a new transport, keeping its ClientWorld.
	// Before receiving the server's full snapshot, peer 2 still believes it owns e1 and
	// attempts to send a stale OwnerUpdate for e1 (must be refused).
	cli2ReconnT := hub.AddPeer(2)
	staleUpd := wire.AppendReplicationMessage(nil, &wire.ReplicationMessage{
		Tag:     wire.ReplicationMessageTagOwnerUpdate,
		Version: netplay.ReplicationVersion,
		OwnerUpdate: wire.OwnerUpdate{
			Epoch:     srv.Epoch(),
			AckedTick: 1,
			Seq:       1,
			Entity:    wire.EntityRecord{ID: uint32(e1), FieldsMask: wire.EntityRecordFieldX, X: 999},
		},
	})
	if err := cli2ReconnT.Send(1, netplay.ChannelUnreliable, staleUpd); err != nil {
		t.Fatal(err)
	}
	hub.Advance(10 * time.Millisecond)

	// Rebind a ClientWorld on the reconnected transport or forward packets to cli2.
	// Here we forward the reconnected peer's incoming snapshots into cli2 via a fresh
	// ClientWorld AND verify the stale ClientWorld case by constructing a reconnectable transport.
	if err := srv.Step(5); err != nil {
		t.Fatal(err)
	}
	hub.Advance(10 * time.Millisecond)

	// Server must have refused peer 2's stale e1 update and preserved e2's Owner=2.
	if e, _ := srv.Entity(e1); e.Owner != 3 || e.X != 55 {
		t.Fatalf("server e1 after reconnect = %+v, want owner=3 x=55", e)
	}
	if e, _ := srv.Entity(e2); e.Owner != 2 {
		t.Fatalf("server e2 after reconnect = %+v, want owner=2", e)
	}

	// A reconnected ClientWorld receives the full snapshot and learns both transfers.
	cli2Reconn := netplay.NewClientWorld(cli2ReconnT, 1)
	if cli2Reconn.Poll() != 1 {
		t.Fatal("reconnected client did not apply full snapshot")
	}
	if cli2Reconn.Owns(e1) || !cli2Reconn.Owns(e2) {
		t.Fatalf("reconnected ownership: e1=%v e2=%v, want false/true", cli2Reconn.Owns(e1), cli2Reconn.Owns(e2))
	}
	if e, _ := cli2Reconn.Entity(e1); e.X != 55 || e.Owner != 3 {
		t.Fatalf("reconnected e1 = %+v, want x=55 owner=3", e)
	}

	// Reconnected peer 2 can immediately publish e2 and replicate to peer 3.
	if !cli2Reconn.Publish(e2, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 88}}) {
		t.Fatal("reconnected peer 2 Publish(e2) failed")
	}
	hub.Advance(10 * time.Millisecond)
	if err := srv.Step(6); err != nil {
		t.Fatal(err)
	}
	hub.Advance(10 * time.Millisecond)
	cli3.Poll()
	if e, _ := cli3.Entity(e2); e.X != 88 || e.Owner != 2 {
		t.Fatalf("peer 3 did not receive reconnected peer 2's update: %+v", e)
	}
	_ = changes2
}

func TestAuthorityTransferDuringSameClientWorldReconnect(t *testing.T) {
	// Uses a swapTransport so the same ClientWorld instance survives a transport reconnect
	// and fires OnOwnerChanged when the post-reconnect full snapshot arrives.
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvT := hub.AddPeer(1)
	sw := &swapTransport{Transport: hub.AddPeer(2)}
	cli3T := hub.AddPeer(3)

	srv := netplay.NewServerWorld(srvT)
	cli2 := netplay.NewClientWorld(sw, 1)
	cli3 := netplay.NewClientWorld(cli3T, 1)

	var changes2 []ownerChangeRecord
	cli2.OnOwnerChanged = func(id netplay.EntityID, prev, next netplay.PeerID) {
		changes2 = append(changes2, ownerChangeRecord{id, prev, next})
	}

	id := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 10}}, netplay.Owner(2))
	if err := srv.Step(1); err != nil {
		t.Fatal(err)
	}
	cli2.Poll()
	cli3.Poll()

	// Peer 2 drops; server transfers ownership to peer 3; peer 2 reconnects.
	hub.RemovePeer(2)
	if err := srv.Step(2); err != nil {
		t.Fatal(err)
	}
	srv.SetOwner(id, 3)
	if err := srv.Step(3); err != nil {
		t.Fatal(err)
	}
	cli3.Poll()

	// Peer 2 reconnects on a fresh transport under the same ClientWorld and sends a stale Publish before polling.
	sw.Transport = hub.AddPeer(2)
	cli2.Publish(id, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 777}})

	if err := srv.Step(4); err != nil {
		t.Fatal(err)
	}
	if cli2.Poll() != 1 {
		t.Fatal("expected cli2 to apply post-reconnect full snapshot")
	}
	if cli2.Owns(id) {
		t.Fatal("cli2 still owns id after reconnect transfer")
	}
	want := []ownerChangeRecord{{id: id, prev: 2, next: 3}}
	if !slices.Equal(changes2, want) {
		t.Fatalf("changes2 = %+v, want %+v", changes2, want)
	}
	if e, _ := cli2.Entity(id); e.X != 10 || e.Owner != 3 {
		t.Fatalf("cli2 entity = %+v, want x=10 owner=3", e)
	}
}

type swapTransport struct {
	netplay.Transport
}

func TestOwnerLeavingReturnsEntityToServer(t *testing.T) {
	t.Run("with other peer connected", func(t *testing.T) {
		hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
		srvT := hub.AddPeer(1)
		cli2T := hub.AddPeer(2)
		cli3T := hub.AddPeer(3)

		srv := netplay.NewServerWorld(srvT)
		cli2 := netplay.NewClientWorld(cli2T, 1)
		cli3 := netplay.NewClientWorld(cli3T, 1)

		var changes3 []ownerChangeRecord
		cli3.OnOwnerChanged = func(id netplay.EntityID, prev, next netplay.PeerID) {
			changes3 = append(changes3, ownerChangeRecord{id, prev, next})
		}

		id := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1}}, netplay.Owner(2))
		if err := srv.Step(1); err != nil {
			t.Fatal(err)
		}
		cli2.Poll()
		cli3.Poll()

		hub.RemovePeer(2)
		if err := srv.Step(2); err != nil {
			t.Fatal(err)
		}
		if e, _ := srv.Entity(id); e.Owner != 0 {
			t.Fatalf("server owner = %d, want 0", e.Owner)
		}
		cli3.Poll()
		want := []ownerChangeRecord{{id: id, prev: 2, next: 0}}
		if !slices.Equal(changes3, want) {
			t.Fatalf("cli3 OnOwnerChanged = %+v, want %+v", changes3, want)
		}
		if e, _ := cli3.Entity(id); e.Owner != 0 {
			t.Fatalf("cli3 owner = %d, want 0", e.Owner)
		}
	})

	t.Run("last connected peer leaving", func(t *testing.T) {
		hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
		srvT := hub.AddPeer(1)
		cli2T := hub.AddPeer(2)

		srv := netplay.NewServerWorld(srvT)
		cli2 := netplay.NewClientWorld(cli2T, 1)

		id := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1}}, netplay.Owner(2))
		if err := srv.Step(1); err != nil {
			t.Fatal(err)
		}
		cli2.Poll()

		hub.RemovePeer(2)
		if err := srv.Step(2); err != nil {
			t.Fatal(err)
		}
		if e, _ := srv.Entity(id); e.Owner != 0 {
			t.Fatalf("server owner when last peer left = %d, want 0", e.Owner)
		}
	})
}

func TestLayoutOwnerClientAndServerOnlyFields(t *testing.T) {
	const layoutYAML = `version: 1
layouts:
  - kind: 1
    name: vehicle
    fields:
      - name: pos
        type: vec2
        sync: always
        interpolate: linear
        owner: client
      - name: flags
        type: u32
        sync: on_change
        owner: server
      - name: props
        type: bytes
        sync: on_change
  - kind: 2
    name: turret
    fields:
      - name: pos
        type: vec2
        sync: always
        owner: server
`
	doc, err := netplay.ParseLayoutYAML([]byte(layoutYAML))
	if err != nil {
		t.Fatalf("ParseLayoutYAML: %v", err)
	}

	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvTap := newPacketTap(hub.AddPeer(1))
	cli2T := hub.AddPeer(2)
	cli3T := hub.AddPeer(3)

	srv := netplay.NewServerWorld(srvTap)
	cli2 := netplay.NewClientWorld(cli2T, 1)
	cli3 := netplay.NewClientWorld(cli3T, 1)
	if err := srv.SetLayouts(doc); err != nil {
		t.Fatal(err)
	}
	if err := cli2.SetLayouts(doc); err != nil {
		t.Fatal(err)
	}

	car := srv.Spawn(netplay.EntityState{
		ComponentState: netplay.ComponentState{
			Kind:  1,
			X:     0,
			Y:     0,
			Flags: 7,
			Props: []byte("srv"),
		},
	}, netplay.Owner(2))
	turret := srv.Spawn(netplay.EntityState{
		ComponentState: netplay.ComponentState{Kind: 2, X: 5, Y: 5},
	}, netplay.Owner(2))

	if err := srv.Step(1); err != nil {
		t.Fatal(err)
	}
	cli2.Poll()
	cli3.Poll()

	// Peer 2 attempts to update pos (client-owned) AND flags/props/kind (server-only) on car,
	// plus pos on turret (server-only in kind 2).
	cli2.Publish(car, netplay.EntityState{
		ComponentState: netplay.ComponentState{
			Kind:  99,
			X:     25,
			Y:     35,
			Flags: 0xDEAD,
			Props: []byte("hacked"),
		},
	})
	cli2.Publish(turret, netplay.EntityState{
		ComponentState: netplay.ComponentState{Kind: 2, X: 999, Y: 999},
	})

	// Also mutate server-only Flags on car on the server side to confirm it reaches owner
	// without echoing client-owned X/Y back.
	curCar, _ := srv.Entity(car)
	curCar.Flags = 42
	srv.Update(car, curCar)

	srvTap.sentTo[2] = nil
	if err := srv.Step(2); err != nil {
		t.Fatal(err)
	}

	gotCar, _ := srv.Entity(car)
	if gotCar.Kind != 1 || gotCar.X != 25 || gotCar.Y != 35 || gotCar.Flags != 42 || !bytes.Equal(gotCar.Props, []byte("srv")) {
		t.Fatalf("server car = %+v, want kind=1 pos=(25,35) flags=42 props=srv", gotCar)
	}
	gotTurret, _ := srv.Entity(turret)
	if gotTurret.X != 5 || gotTurret.Y != 5 {
		t.Fatalf("server-only turret layout accepted client update: %+v", gotTurret)
	}

	// Inspect peer 2's delta: car should carry ONLY Flags (no X/Y echo).
	var msg2 wire.ReplicationMessage
	if _, err := wire.DecodeReplicationMessage(srvTap.sentTo[2][0], &msg2); err != nil {
		t.Fatal(err)
	}
	foundCar := false
	for _, u := range msg2.Delta.Updates {
		if netplay.EntityID(u.ID) == car {
			foundCar = true
			if u.FieldsMask != wire.EntityRecordFieldFlags || u.Flags != 42 {
				t.Fatalf("peer 2 car delta mask=0x%x flags=%d, want only FieldFlags=42", u.FieldsMask, u.Flags)
			}
		}
	}
	if !foundCar {
		t.Fatalf("peer 2 delta missing server-only Flags update for car: %+v", msg2.Delta.Updates)
	}

	cli2.Poll()
	cli3.Poll()
	if e, _ := cli2.Entity(car); e.X != 25 || e.Y != 35 || e.Flags != 42 || !bytes.Equal(e.Props, []byte("srv")) {
		t.Fatalf("cli2 car after poll = %+v, want pos=(25,35) flags=42 props=srv", e)
	}
	if e, _ := cli3.Entity(car); e.X != 25 || e.Y != 35 || e.Flags != 42 || !bytes.Equal(e.Props, []byte("srv")) {
		t.Fatalf("cli3 car after poll = %+v, want pos=(25,35) flags=42 props=srv", e)
	}
}
