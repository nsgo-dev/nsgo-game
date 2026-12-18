package gameserver

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestGroupBroadcastKeepsOrderAndExcept(t *testing.T) {
	g := new(Group)
	for _, p := range []netplay.PeerID{9, 2, 7} {
		if !g.Add(p) {
			t.Fatalf("Add(%d) reported no change", p)
		}
	}
	if !slices.Equal(g.Members(), []netplay.PeerID{9, 2, 7}) {
		t.Fatalf("Members = %v", g.Members())
	}
	failed := g.Broadcast(&stubTransport{}, netplay.ChannelUnreliable, []byte("x"), 2)
	if len(failed) != 2 || failed[0] != 9 || failed[1] != 7 {
		t.Fatalf("failed = %v, want [9 7]", failed)
	}
	if g.Add(2) || g.Remove(2) == false || g.Remove(2) {
		t.Fatal("duplicate add/remove state was incorrect")
	}
}

func TestRoomBroadcastReportsUnknownPeers(t *testing.T) {
	rs := NewRooms()
	r, err := rs.Create(3, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(r.ID(), 1); err != nil {
		t.Fatal(err)
	}
	failed := r.Broadcast(&stubTransport{}, netplay.ChannelUnreliable, []byte("x"))
	if !slices.Equal(failed, []netplay.PeerID{1}) {
		t.Fatalf("failed = %v, want [1]", failed)
	}
}

type stubTransport struct{}

func (*stubTransport) Send(netplay.PeerID, netplay.Channel, []byte) error {
	return netplay.ErrUnknownPeer
}
func (*stubTransport) Recv() (netplay.Packet, bool) { return netplay.Packet{}, false }
func (*stubTransport) LocalID() netplay.PeerID      { return 0 }
func (*stubTransport) Peers() []netplay.PeerID      { return nil }
func (*stubTransport) Close() error                 { return nil }

func TestGroupBroadcastOverLoopbackSkipsRemovedAndExcepted(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{Seed: 1})
	server := hub.AddPeer(1)
	rx := map[netplay.PeerID]*netplay.LoopbackTransport{}
	g := new(Group)
	for _, p := range []netplay.PeerID{2, 3, 4, 5} {
		rx[p] = hub.AddPeer(p)
		g.Add(p)
	}
	g.Remove(4)
	if failed := g.Broadcast(server, netplay.ChannelReliableOrdered, []byte("team"), 3); failed != nil {
		t.Fatalf("failed = %v, want none", failed)
	}
	hub.Advance(0)
	for p, want := range map[netplay.PeerID]bool{2: true, 3: false, 4: false, 5: true} {
		if _, got := rx[p].Recv(); got != want {
			t.Fatalf("peer %d received = %v, want %v", p, got, want)
		}
	}
}

func BenchmarkRoomBroadcast64(b *testing.B) {
	rs := NewRooms()
	r, err := rs.Create(64, false)
	if err != nil {
		b.Fatal(err)
	}
	for p := netplay.PeerID(1); p <= 64; p++ {
		if _, err := rs.Join(r.ID(), p); err != nil {
			b.Fatal(err)
		}
	}
	tx := nopTransport{}
	payload := []byte("state")
	b.ReportAllocs()
	for b.Loop() {
		r.Broadcast(tx, netplay.ChannelUnreliable, payload, 1)
	}
}

// nopTransport accepts every send, so the benchmark measures the broadcast path rather than failure reporting.
type nopTransport struct{}

func (nopTransport) Send(netplay.PeerID, netplay.Channel, []byte) error { return nil }
func (nopTransport) Recv() (netplay.Packet, bool)                       { return netplay.Packet{}, false }
func (nopTransport) LocalID() netplay.PeerID                            { return 0 }
func (nopTransport) Peers() []netplay.PeerID                            { return nil }
func (nopTransport) Close() error                                       { return nil }
