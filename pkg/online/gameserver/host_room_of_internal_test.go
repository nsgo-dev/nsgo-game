package gameserver

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestHostRoomOfForgetsDisconnectedPeer(t *testing.T) {
	rs := NewRooms()
	h := &Host{Rooms: rs}
	first, err := rs.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	second, err := rs.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	peer := netplay.PeerID(7)
	if _, err := rs.Join(second.ID(), peer); err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(first.ID(), peer); err != nil {
		t.Fatal(err)
	}
	if got := h.roomOf(peer); got != first {
		t.Fatalf("roomOf = %v, want the lowest-ID room %d", got, first.ID())
	}
	h.leaveEveryRoom(peer)
	if got := h.roomOf(peer); got != nil {
		t.Fatalf("roomOf after disconnect = room %d, want nil", got.ID())
	}
}
