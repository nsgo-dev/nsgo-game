package gameserver

import (
	"errors"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestRoomsCapacityRefusesNewRoomsAndMembers(t *testing.T) {
	rs := NewRooms()
	rs.SetCapacity(Capacity{MaxRooms: 1, MaxMembers: 1}, nil)
	r, err := rs.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Create(2, false); !errors.Is(err, ErrServerBusy) {
		t.Fatalf("second create = %v", err)
	}
	if _, err := rs.Join(r.ID(), 1); err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(r.ID(), 2); !errors.Is(err, ErrServerBusy) {
		t.Fatalf("second join = %v", err)
	}
	if !rs.Leave(r.ID(), 1) {
		t.Fatal("leave failed")
	}
	if _, err := rs.Join(r.ID(), 2); err != nil {
		t.Fatal(err)
	}
}

func TestRoomsBusyCallbackRefusesOnlyNewAdmissions(t *testing.T) {
	rs := NewRooms()
	busy := true
	rs.SetCapacity(Capacity{}, func() bool { return busy })
	if _, err := rs.Create(2, false); !errors.Is(err, ErrServerBusy) {
		t.Fatalf("create = %v", err)
	}
	busy = false
	r, err := rs.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(r.ID(), 1); err != nil {
		t.Fatal(err)
	}
	busy = true
	if _, err := rs.Join(r.ID(), 2); !errors.Is(err, ErrServerBusy) {
		t.Fatalf("join = %v", err)
	}
}

func TestRoomsCapacityResumeIsNotRefused(t *testing.T) {
	rs := NewRooms()
	r, err := rs.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(r.ID(), 1); err != nil {
		t.Fatal(err)
	}
	rs.SetCapacity(Capacity{MaxRooms: 1, MaxMembers: 1}, func() bool { return true })
	if _, err := rs.Join(r.ID(), 1); err != nil {
		t.Fatalf("resume while busy = %v", err)
	}
	if got := rs.MemberCount(); got != 1 {
		t.Fatalf("MemberCount after resume = %d, want 1", got)
	}
	if _, err := rs.Join(r.ID(), 2); !errors.Is(err, ErrServerBusy) {
		t.Fatalf("new member while busy = %v", err)
	}
}

func TestRoomsCapacityCountsFollowLeaveAndClose(t *testing.T) {
	rs := NewRooms()
	rs.SetCapacity(Capacity{MaxRooms: 1, MaxMembers: 2}, nil)
	r, err := rs.Create(4, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []netplay.PeerID{1, 2} {
		if _, err := rs.Join(r.ID(), p); err != nil {
			t.Fatal(err)
		}
	}
	if rs.Leave(r.ID(), 3) {
		t.Fatal("leave of a non-member reported true")
	}
	if got := rs.MemberCount(); got != 2 {
		t.Fatalf("MemberCount = %d, want 2", got)
	}
	rs.Leave(r.ID(), 1)
	rs.Leave(r.ID(), 2)
	if got := rs.MemberCount(); got != 0 {
		t.Fatalf("MemberCount after leaves = %d, want 0", got)
	}
	if closed := rs.Tick(); len(closed) != 1 {
		t.Fatalf("Tick closed %v", closed)
	}
	if _, err := rs.Create(4, false); err != nil {
		t.Fatalf("create after the capped room closed = %v", err)
	}
}

// The busy callback may read Rooms, and admission must not invert the lock order List and Tick use (Rooms, then Room).
func TestRoomsBusyCallbackMayCallRoomsConcurrently(t *testing.T) {
	rs := NewRooms()
	rs.EmptyTimeout = time.Hour
	rs.SetCapacity(Capacity{MaxMembers: 64}, func() bool { return len(rs.List()) > 8 })
	r, err := rs.Create(64, false)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 200 {
			rs.List()
			rs.Tick()
		}
	}()
	for p := range netplay.PeerID(64) {
		if _, err := rs.Join(r.ID(), p); err != nil {
			t.Fatal(err)
		}
	}
	<-done
	if got := rs.MemberCount(); got != 64 {
		t.Fatalf("MemberCount = %d, want 64", got)
	}
}
