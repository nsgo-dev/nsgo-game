package gameserver_test

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

// scanRoomOf is the lookup RoomOf replaces: the lowest-ID open room listing peer as a member.
func scanRoomOf(rs *gameserver.Rooms, peer netplay.PeerID) (uint64, bool) {
	for _, info := range rs.List() {
		room, ok := rs.Get(info.ID)
		if !ok {
			continue
		}
		for _, member := range room.Members() {
			if member == peer {
				return info.ID, true
			}
		}
	}
	return 0, false
}

func roomOfID(rs *gameserver.Rooms, peer netplay.PeerID) (uint64, bool) {
	room, ok := rs.RoomOf(peer)
	if !ok {
		return 0, false
	}
	return room.ID(), true
}

func mustCreate(t testing.TB, rs *gameserver.Rooms, capacity int) *gameserver.Room {
	t.Helper()
	room, err := rs.Create(capacity, false)
	if err != nil {
		t.Fatal(err)
	}
	return room
}

func TestRoomsRoomOfFollowsMembership(t *testing.T) {
	now := time.Unix(0, 0)
	rs := gameserver.NewRooms()
	rs.Now = func() time.Time { return now }
	rs.EmptyTimeout = time.Second
	a := mustCreate(t, rs, 4)
	b := mustCreate(t, rs, 4)
	c := mustCreate(t, rs, 4)

	want := func(step string, peer netplay.PeerID, id uint64, seated bool) {
		t.Helper()
		got, ok := roomOfID(rs, peer)
		if got != id || ok != seated {
			t.Fatalf("%s: RoomOf(%d) = %d, %v; want %d, %v", step, peer, got, ok, id, seated)
		}
	}

	want("before join", 1, 0, false)
	if _, err := rs.Join(b.ID(), 1); err != nil {
		t.Fatal(err)
	}
	want("join", 1, b.ID(), true)
	if _, err := rs.Join(c.ID(), 1); err != nil {
		t.Fatal(err)
	}
	want("second membership keeps the lowest ID", 1, b.ID(), true)
	if _, err := rs.Join(a.ID(), 1); err != nil {
		t.Fatal(err)
	}
	want("lower room joined later", 1, a.ID(), true)
	if _, err := rs.Join(a.ID(), 1); err != nil {
		t.Fatal(err)
	}
	if !rs.Leave(a.ID(), 1) {
		t.Fatal("Leave(a) = false")
	}
	want("rejoin then leave the lowest room", 1, b.ID(), true)
	if !rs.Close(b.ID(), gameserver.LeaveKicked) {
		t.Fatal("Close(b) = false")
	}
	want("room closed", 1, c.ID(), true)

	// Moving to another room is a leave and a join.
	if _, err := rs.Join(a.ID(), 2); err != nil {
		t.Fatal(err)
	}
	rs.Leave(a.ID(), 2)
	if _, err := rs.Join(c.ID(), 2); err != nil {
		t.Fatal(err)
	}
	want("moved", 2, c.ID(), true)

	// A claimed reservation seats the peer like a join.
	res, err := rs.Reserve(a.ID(), "acct", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	want("reserved but not claimed", 3, 0, false)
	if _, err := rs.Claim(res, 3); err != nil {
		t.Fatal(err)
	}
	want("claimed", 3, a.ID(), true)

	// A refused join leaves no seat behind.
	full := mustCreate(t, rs, 1)
	if _, err := rs.Join(full.ID(), 4); err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(full.ID(), 5); err == nil {
		t.Fatal("join to a full room succeeded")
	}
	want("refused join", 5, 0, false)

	// Rooms that empty out and expire hold nobody.
	rs.Leave(a.ID(), 3)
	rs.Leave(c.ID(), 1)
	rs.Leave(c.ID(), 2)
	rs.Leave(full.ID(), 4)
	now = now.Add(time.Hour)
	if closed := rs.Tick(); len(closed) != 3 {
		t.Fatalf("Tick closed %v, want three rooms", closed)
	}
	for peer := netplay.PeerID(1); peer <= 5; peer++ {
		want("expired", peer, 0, false)
	}
}

func TestRoomsRoomOfMatchesScanUnderConcurrentChanges(t *testing.T) {
	rs := gameserver.NewRooms()
	const peers = 16
	var rooms []*gameserver.Room
	for range 6 {
		rooms = append(rooms, mustCreate(t, rs, peers))
	}
	stop := make(chan struct{})
	var readers sync.WaitGroup
	for range 4 {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				for peer := netplay.PeerID(1); peer <= peers; peer++ {
					if room, ok := rs.RoomOf(peer); ok && room == nil {
						t.Error("RoomOf returned ok with a nil room")
						return
					}
				}
			}
		}()
	}
	var writers sync.WaitGroup
	for w := range peers {
		writers.Add(1)
		go func(peer netplay.PeerID) {
			defer writers.Done()
			for i := range 200 {
				room := rooms[(int(peer)+i)%len(rooms)]
				switch i % 4 {
				case 0, 1:
					_, _ = rs.Join(room.ID(), peer)
				case 2:
					rs.Leave(room.ID(), peer)
				case 3:
					if peer == 1 && i%40 == 3 {
						rs.Close(room.ID(), gameserver.LeaveKicked)
					}
					rs.LeaveWithReason(room.ID(), peer, gameserver.LeaveDropped)
				}
			}
		}(netplay.PeerID(w + 1))
	}
	writers.Wait()
	close(stop)
	readers.Wait()
	for peer := netplay.PeerID(1); peer <= peers; peer++ {
		got, gotOK := roomOfID(rs, peer)
		want, wantOK := scanRoomOf(rs, peer)
		if got != want || gotOK != wantOK {
			t.Fatalf("RoomOf(%d) = %d, %v; scan finds %d, %v", peer, got, gotOK, want, wantOK)
		}
	}
}

func TestRoomsRoomOfDoesNotAllocate(t *testing.T) {
	rs := gameserver.NewRooms()
	for i := range 100 {
		room := mustCreate(t, rs, 2)
		if _, err := rs.Join(room.ID(), netplay.PeerID(i+1)); err != nil {
			t.Fatal(err)
		}
	}
	if allocs := testing.AllocsPerRun(100, func() { _, _ = rs.RoomOf(100) }); allocs != 0 {
		t.Fatalf("RoomOf allocates %v times per call, want 0", allocs)
	}
}

func BenchmarkRoomsRoomOf(b *testing.B) {
	for _, n := range []int{1, 10, 100} {
		b.Run(fmt.Sprintf("rooms=%d", n), func(b *testing.B) {
			rs := gameserver.NewRooms()
			for i := range n {
				room := mustCreate(b, rs, 2)
				if _, err := rs.Join(room.ID(), netplay.PeerID(i+1)); err != nil {
					b.Fatal(err)
				}
			}
			peer := netplay.PeerID(n)
			b.ReportAllocs()
			for b.Loop() {
				if _, ok := rs.RoomOf(peer); !ok {
					b.Fatal("peer not seated")
				}
			}
		})
	}
}
