package gameserver_test

import (
	"errors"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func quickRooms(t *testing.T, mods map[string]gameserver.ModeConfig) *gameserver.Rooms {
	t.Helper()
	rs := gameserver.NewRooms()
	rs.EmptyTimeout = 1 << 30
	rs.Modes = mods
	return rs
}

func modeRooms(t *testing.T, rs *gameserver.Rooms, mode string, capacity int, members ...netplay.PeerID) *gameserver.Room {
	t.Helper()
	room, err := rs.CreateWith(0, gameserver.RoomOptions{Capacity: capacity, Settings: map[string]string{"mode": mode}})
	if err != nil {
		t.Fatal(err)
	}
	for _, peer := range members {
		if _, err := rs.Join(room.ID(), peer); err != nil {
			t.Fatal(err)
		}
	}
	return room
}

func TestQuickJoinFillsTheFullestRoomFirst(t *testing.T) {
	rs := quickRooms(t, map[string]gameserver.ModeConfig{"duel": {Capacity: 2}})
	fullest := modeRooms(t, rs, "duel", 3, 1)
	if _, err := rs.Join(fullest.ID(), 2); err != nil {
		t.Fatal(err)
	}
	emptier := modeRooms(t, rs, "duel", 3, 3)
	_ = emptier

	join, err := rs.QuickJoin("duel", 4)
	if err != nil {
		t.Fatal(err)
	}
	if join.Room.ID() != fullest.ID() {
		t.Fatalf("QuickJoin landed in room %d, want the fullest room %d", join.Room.ID(), fullest.ID())
	}
	rooms := rs.Find(gameserver.RoomFilter{Mode: "duel"})
	if len(rooms) != 2 {
		t.Fatalf("QuickJoin opened a room although one had a free seat: %+v", rooms)
	}
}

func TestQuickJoinOpensARoomWhenEveryRoomIsFull(t *testing.T) {
	rs := quickRooms(t, map[string]gameserver.ModeConfig{"duel": {Capacity: 2}})
	full := modeRooms(t, rs, "duel", 2, 1, 2)
	if _, err := rs.QuickJoin("duel", 3); err != nil {
		t.Fatal(err)
	}
	if n := len(rs.Find(gameserver.RoomFilter{Mode: "duel"})); n != 2 {
		t.Fatalf("rooms = %d, want the full one and a new one", n)
	}
	rooms := rs.Find(gameserver.RoomFilter{Mode: "duel"})
	for _, info := range rooms {
		if info.ID != full.ID() && info.Capacity != 2 {
			t.Fatalf("new room = %+v, want capacity 2 from the mode", info)
		}
		if info.Members > info.Capacity {
			t.Fatalf("room %d has %d of %d seats", info.ID, info.Members, info.Capacity)
		}
	}
}

func TestQuickJoinKeepsModesApart(t *testing.T) {
	rs := quickRooms(t, map[string]gameserver.ModeConfig{
		"duel": {Capacity: 2},
		"coop": {Capacity: 4},
	})
	coop := modeRooms(t, rs, "coop", 4, 1)
	if _, err := rs.QuickJoin("duel", 2); err != nil {
		t.Fatal(err)
	}
	rooms := rs.Find(gameserver.RoomFilter{Mode: "duel"})
	if len(rooms) != 1 || rooms[0].ID == coop.ID() {
		t.Fatalf("a duel join used a coop room: %+v", rooms)
	}
	if got := rooms[0].Settings["mode"]; got != "duel" {
		t.Fatalf("new room mode = %q, want duel", got)
	}
}

func TestQuickJoinSkipsPasswordProtectedRooms(t *testing.T) {
	rs := quickRooms(t, map[string]gameserver.ModeConfig{"duel": {Capacity: 2}})
	protected, err := rs.CreateWith(0, gameserver.RoomOptions{
		Capacity: 2,
		Password: "secret",
		Settings: map[string]string{"mode": "duel"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.JoinPassword(protected.ID(), 1, "secret"); err != nil {
		t.Fatal(err)
	}

	join, err := rs.QuickJoin("duel", 2)
	if err != nil {
		t.Fatal(err)
	}
	if join.Room.ID() == protected.ID() {
		t.Fatal("QuickJoin admitted a peer to a password-protected room")
	}
	if got := protected.Members(); len(got) != 1 || got[0] != 1 {
		t.Fatalf("protected room members = %v, want only the original member", got)
	}
}

func TestQuickJoinRefusesUnknownMode(t *testing.T) {
	rs := quickRooms(t, map[string]gameserver.ModeConfig{"duel": {Capacity: 2}})
	if _, err := rs.QuickJoin("coop", 1); !errors.Is(err, gameserver.ErrUnknownMode) {
		t.Fatalf("unknown mode = %v, want ErrUnknownMode", err)
	}
	if _, err := rs.QuickJoin("", 1); err == nil {
		t.Fatal("an empty mode succeeded")
	}
}

func TestQuickJoinHonorsMaxRooms(t *testing.T) {
	rs := quickRooms(t, map[string]gameserver.ModeConfig{"duel": {Capacity: 2}})
	rs.SetCapacity(gameserver.Capacity{MaxRooms: 1}, nil)
	full := modeRooms(t, rs, "duel", 2, 1, 2)
	if _, err := rs.QuickJoin("duel", 3); !errors.Is(err, gameserver.ErrNoCapacity) {
		t.Fatalf("a full server = %v, want ErrNoCapacity (rooms: %+v)", err, rs.Find(gameserver.RoomFilter{}))
	}
	_ = full
}

func TestQuickJoinLateJoinPolicy(t *testing.T) {
	rs := quickRooms(t, map[string]gameserver.ModeConfig{"duel": {Capacity: 3, AllowLateJoin: true}, "ranked": {Capacity: 3}})
	running := modeRooms(t, rs, "duel", 3, 1)
	if err := running.Start(); err != nil {
		t.Fatal(err)
	}
	late, err := rs.QuickJoin("duel", 2)
	if err != nil {
		t.Fatal(err)
	}
	if late.Room.ID() != running.ID() {
		t.Fatalf("a late-join mode opened room %d instead of joining the running %d", late.Room.ID(), running.ID())
	}

	ranked := modeRooms(t, rs, "ranked", 3, 5)
	if err := ranked.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := rs.QuickJoin("ranked", 6); err != nil {
		t.Fatal(err)
	}
	if n := len(rs.Find(gameserver.RoomFilter{Mode: "ranked"})); n != 2 {
		t.Fatalf("ranked rooms = %d, want a waiting room beside the running one", n)
	}
}

func TestQuickJoinFillsRoomsUnderConcurrency(t *testing.T) {
	rs := quickRooms(t, map[string]gameserver.ModeConfig{"duel": {Capacity: 2}})
	const players = 8
	var wg sync.WaitGroup
	errs := make(chan error, players)
	for i := range players {
		wg.Add(1)
		go func(peer netplay.PeerID) {
			defer wg.Done()
			if _, err := rs.QuickJoin("duel", peer); err != nil {
				errs <- err
			}
		}(netplay.PeerID(i + 1))
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent QuickJoin: %v", err)
	}
	rooms := rs.Find(gameserver.RoomFilter{Mode: "duel"})
	if len(rooms) != players/2 {
		t.Fatalf("rooms = %d, want %d rooms of two", len(rooms), players/2)
	}
	for _, info := range rooms {
		if info.Members != info.Capacity {
			t.Fatalf("room %d has %d of %d seats, so a burst opened extra rooms", info.ID, info.Members, info.Capacity)
		}
	}
}
