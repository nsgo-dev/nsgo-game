package netplay_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

// sendOnlyTransport records Send calls and fails for one peer; it does not implement Multicaster, so SendMany takes the per-peer fallback.
type sendOnlyTransport struct {
	fail netplay.PeerID
	sent []netplay.PeerID
}

var errSendFailed = errors.New("send failed")

func (t *sendOnlyTransport) Send(to netplay.PeerID, _ netplay.Channel, _ []byte) error {
	if to == t.fail {
		return errSendFailed
	}
	t.sent = append(t.sent, to)
	return nil
}
func (*sendOnlyTransport) Recv() (netplay.Packet, bool) { return netplay.Packet{}, false }
func (*sendOnlyTransport) LocalID() netplay.PeerID      { return 0 }
func (*sendOnlyTransport) Peers() []netplay.PeerID      { return nil }
func (*sendOnlyTransport) Close() error                 { return nil }

func TestSendManyFallbackKeepsOrderAndReportsFailed(t *testing.T) {
	tx := &sendOnlyTransport{fail: 2}
	failed, err := netplay.SendMany(tx, []netplay.PeerID{3, 2, 1}, netplay.ChannelUnreliable, []byte("x"))
	if !errors.Is(err, errSendFailed) {
		t.Fatalf("err = %v, want errSendFailed", err)
	}
	if !slices.Equal(failed, []netplay.PeerID{2}) {
		t.Fatalf("failed = %v, want [2]", failed)
	}
	if !slices.Equal(tx.sent, []netplay.PeerID{3, 1}) {
		t.Fatalf("sent = %v, want [3 1]", tx.sent)
	}
}

func TestSendManyNilTransportFailsEveryPeer(t *testing.T) {
	failed, err := netplay.SendMany(nil, []netplay.PeerID{1, 2}, netplay.ChannelUnreliable, nil)
	if !errors.Is(err, netplay.ErrClosed) || !slices.Equal(failed, []netplay.PeerID{1, 2}) {
		t.Fatalf("SendMany(nil) = %v, %v", failed, err)
	}
}

func TestLoopbackSendManyDeliversSubsetAndReportsUnknown(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{Seed: 1})
	server := hub.AddPeer(1)
	a, b, c := hub.AddPeer(2), hub.AddPeer(3), hub.AddPeer(4)
	failed, err := netplay.SendMany(server, []netplay.PeerID{4, 9, 2}, netplay.ChannelReliableOrdered, []byte("hi"))
	if !errors.Is(err, netplay.ErrUnknownPeer) || !slices.Equal(failed, []netplay.PeerID{9}) {
		t.Fatalf("SendMany = %v, %v; want [9], ErrUnknownPeer", failed, err)
	}
	hub.Advance(0)
	for _, rx := range []*netplay.LoopbackTransport{a, c} {
		pkt, ok := rx.Recv()
		if !ok || pkt.From != 1 || string(pkt.Payload) != "hi" {
			t.Fatalf("peer %d got %+v, %v", rx.LocalID(), pkt, ok)
		}
	}
	if pkt, ok := b.Recv(); ok {
		t.Fatalf("peer 3 outside the subset received %+v", pkt)
	}
}
