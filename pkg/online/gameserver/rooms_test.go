package gameserver_test

import (
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestRoomsKeepPacketsSeparate(t *testing.T) {
	rs := gameserver.NewRooms()
	one, err := rs.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	two, err := rs.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(one.ID(), 1); err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(two.ID(), 2); err != nil {
		t.Fatal(err)
	}
	if err := one.Deliver(1, netplay.Packet{Payload: []byte("one")}); err != nil {
		t.Fatal(err)
	}
	if err := two.Deliver(2, netplay.Packet{Payload: []byte("two")}); err != nil {
		t.Fatal(err)
	}
	if p, ok := one.Recv(1); !ok || string(p.Payload) != "one" {
		t.Fatalf("room one recv = %q, %v", p.Payload, ok)
	}
	if p, ok := two.Recv(2); !ok || string(p.Payload) != "two" {
		t.Fatalf("room two recv = %q, %v", p.Payload, ok)
	}
	if _, ok := one.Recv(2); ok {
		t.Fatal("room one saw room two's peer")
	}
	if err := one.Deliver(2, netplay.Packet{Payload: []byte("cross")}); !errors.Is(err, gameserver.ErrNotInRoom) {
		t.Fatalf("cross-room delivery = %v, want ErrNotInRoom", err)
	}
}

func TestRoomsJoinOrCreateSharesWaitingRoomSeats(t *testing.T) {
	rs := gameserver.NewRooms()
	const peers = 12
	var wg sync.WaitGroup
	errs := make(chan error, peers)
	for peer := netplay.PeerID(1); peer <= peers; peer++ {
		wg.Add(1)
		go func(peer netplay.PeerID) {
			defer wg.Done()
			join, err := rs.JoinOrCreate(4, peer)
			if err == nil && join.Room == nil {
				err = errors.New("JoinOrCreate returned no room")
			}
			errs <- err
		}(peer)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	rooms := rs.List()
	if len(rooms) != 3 {
		t.Fatalf("rooms = %d, want 3: %+v", len(rooms), rooms)
	}
	for _, info := range rooms {
		if info.Members != 4 || info.State != gameserver.RoomWaiting {
			t.Fatalf("room = %+v, want four waiting members", info)
		}
	}
}

func TestRoomsJoinOrCreateSkipsRunningAndPrivateRooms(t *testing.T) {
	rs := gameserver.NewRooms()
	private, err := rs.Create(4, true)
	if err != nil {
		t.Fatal(err)
	}
	waiting, err := rs.Create(4, false)
	if err != nil {
		t.Fatal(err)
	}
	running, err := rs.Create(4, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(private.ID(), 1); err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(waiting.ID(), 2); err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(running.ID(), 3); err != nil {
		t.Fatal(err)
	}
	if err := running.Start(); err != nil {
		t.Fatal(err)
	}
	join, err := rs.JoinOrCreate(4, 4)
	if err != nil {
		t.Fatal(err)
	}
	if join.Room != waiting {
		t.Fatalf("selected room %d, want waiting room %d", join.Room.ID(), waiting.ID())
	}
}

func TestRoomsJoinOrCreateSkipsPasswordRooms(t *testing.T) {
	rs := gameserver.NewRooms()
	locked, err := rs.CreateWith(0, gameserver.RoomOptions{Capacity: 4, Password: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	join, err := rs.JoinOrCreate(4, 1)
	if err != nil {
		t.Fatalf("JoinOrCreate with only a password room open = %v, want a new room", err)
	}
	if join.Room == locked {
		t.Fatalf("JoinOrCreate admitted the peer to password room %d", locked.ID())
	}
}

func TestRoomLateJoinGetsFullSnapshot(t *testing.T) {
	rs := gameserver.NewRooms()
	rs.Snapshot = func(r *gameserver.Room) []byte { return []byte("full-state") }
	room, err := rs.Create(4, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(room.ID(), 1); err != nil {
		t.Fatal(err)
	}
	if err := room.Start(); err != nil {
		t.Fatal(err)
	}
	room.Advance()
	room.Advance()
	join, err := rs.Join(room.ID(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if join.Epoch != 1 || join.Tick != 2 {
		t.Fatalf("late join epoch/tick = %d/%d, want 1/2", join.Epoch, join.Tick)
	}
	if string(join.Snapshot) != "full-state" {
		t.Fatalf("late join snapshot = %q", join.Snapshot)
	}
	// A delta delivered after the snapshot reaches the joiner separately.
	if err := room.Deliver(1, netplay.Packet{Payload: []byte("delta")}); err != nil {
		t.Fatal(err)
	}
	if p, ok := room.Recv(2); ok && string(p.Payload) == "delta" {
		t.Fatal("delta was attributed to the late joiner")
	}
	if p, ok := room.Recv(1); !ok || string(p.Payload) != "delta" {
		t.Fatal("delta did not reach its sender's inbox")
	}
}

func TestRoomNewMatchResetsEpochAndTick(t *testing.T) {
	rs := gameserver.NewRooms()
	room, err := rs.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(room.ID(), 1); err != nil {
		t.Fatal(err)
	}
	if err := room.Start(); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		room.Advance()
	}
	if room.Epoch() != 1 || room.Tick() != 5 {
		t.Fatalf("first match epoch/tick = %d/%d, want 1/5", room.Epoch(), room.Tick())
	}
	room.End()
	if err := room.Start(); err != nil {
		t.Fatal(err)
	}
	if room.Epoch() != 2 || room.Tick() != 0 {
		t.Fatalf("next match epoch/tick = %d/%d, want 2/0", room.Epoch(), room.Tick())
	}
}

func TestPrivateRoomCodeAndCapacity(t *testing.T) {
	rs := gameserver.NewRooms()
	rs.CodeGenerator = func() string { return "FRIEND" }
	room, err := rs.Create(2, true)
	if err != nil {
		t.Fatal(err)
	}
	if room.Code() != "FRIEND" {
		t.Fatalf("code = %q", room.Code())
	}
	if _, err := rs.JoinCode("FRIEND", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := rs.JoinCode("FRIEND", 2); err != nil {
		t.Fatal(err)
	}
	_, err = rs.JoinCode("FRIEND", 3)
	if !errors.Is(err, gameserver.ErrRoomFull) {
		t.Fatalf("third join = %v, want ErrRoomFull", err)
	}
	if _, err := rs.JoinCode("WRONG", 4); !errors.Is(err, gameserver.ErrRoomNotFound) {
		t.Fatalf("wrong code join = %v, want ErrRoomNotFound", err)
	}
}

func TestEmptyRoomClosesAfterTimeout(t *testing.T) {
	rs := gameserver.NewRooms()
	now := time.Unix(0, 0)
	rs.Now = func() time.Time { return now }
	rs.EmptyTimeout = time.Second
	room, err := rs.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(room.ID(), 1); err != nil {
		t.Fatal(err)
	}
	if !rs.Leave(room.ID(), 1) {
		t.Fatal("leave did not remove the member")
	}
	if closed := rs.Tick(); len(closed) != 0 {
		t.Fatalf("closed before timeout: %v", closed)
	}
	now = now.Add(2 * time.Second)
	if closed := rs.Tick(); len(closed) != 1 || closed[0] != room.ID() {
		t.Fatalf("closed = %v, want room %d", closed, room.ID())
	}
	if _, err := rs.Join(room.ID(), 2); !errors.Is(err, gameserver.ErrRoomNotFound) {
		t.Fatalf("join after close = %v, want ErrRoomNotFound", err)
	}
}

func TestNeverJoinedRoomClosesAfterTimeout(t *testing.T) {
	rs := gameserver.NewRooms()
	now := time.Unix(100, 0)
	rs.Now = func() time.Time { return now }
	rs.EmptyTimeout = time.Second
	rs.CodeGenerator = func() string { return "IDLE42" }

	pub, err := rs.Create(4, false)
	if err != nil {
		t.Fatal(err)
	}
	priv, err := rs.Create(4, true)
	if err != nil {
		t.Fatal(err)
	}
	if closed := rs.Tick(); len(closed) != 0 {
		t.Fatalf("closed immediately: %v", closed)
	}
	now = now.Add(999 * time.Millisecond)
	if closed := rs.Tick(); len(closed) != 0 {
		t.Fatalf("closed before timeout: %v", closed)
	}
	if got := rs.List(); len(got) != 2 {
		t.Fatalf("listed rooms before timeout = %d, want 2", len(got))
	}

	now = now.Add(time.Millisecond)
	closed := rs.Tick()
	slices.Sort(closed)
	want := []uint64{pub.ID(), priv.ID()}
	if !slices.Equal(closed, want) {
		t.Fatalf("closed = %v, want %v", closed, want)
	}
	if got := rs.List(); len(got) != 0 {
		t.Fatalf("listed rooms after close = %v, want empty", got)
	}
	if _, err := rs.Join(pub.ID(), 1); !errors.Is(err, gameserver.ErrRoomNotFound) {
		t.Fatalf("Join(pub) after close = %v, want ErrRoomNotFound", err)
	}
	if _, err := rs.JoinCode("IDLE42", 1); !errors.Is(err, gameserver.ErrRoomNotFound) {
		t.Fatalf("JoinCode after close = %v, want ErrRoomNotFound", err)
	}
	// Closing released the private code so a new room can allocate it.
	recreated, err := rs.Create(4, true)
	if err != nil {
		t.Fatalf("recreate private room with released code: %v", err)
	}
	if recreated.Code() != "IDLE42" {
		t.Fatalf("recreated code = %q, want IDLE42", recreated.Code())
	}
}

func TestNeverJoinedRoomClosesImmediatelyWithZeroTimeout(t *testing.T) {
	rs := gameserver.NewRooms()
	rs.CodeGenerator = func() string { return "ZERO01" }

	room, err := rs.Create(4, true)
	if err != nil {
		t.Fatal(err)
	}
	closed := rs.Tick()
	if !slices.Equal(closed, []uint64{room.ID()}) {
		t.Fatalf("closed = %v, want [%d]", closed, room.ID())
	}
	if got := rs.List(); len(got) != 0 {
		t.Fatalf("listed rooms = %v, want empty", got)
	}
	if _, err := rs.JoinCode("ZERO01", 1); !errors.Is(err, gameserver.ErrRoomNotFound) {
		t.Fatalf("JoinCode after close = %v, want ErrRoomNotFound", err)
	}
}

func TestJoinedRoomCancelsIdleCloseAndReemptyingClosesAfterTimeout(t *testing.T) {
	rs := gameserver.NewRooms()
	now := time.Unix(0, 0)
	rs.Now = func() time.Time { return now }
	rs.EmptyTimeout = time.Second

	room, err := rs.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(800 * time.Millisecond)
	if _, err := rs.Join(room.ID(), 1); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Second)
	if closed := rs.Tick(); len(closed) != 0 {
		t.Fatalf("occupied room closed: %v", closed)
	}
	if !rs.Leave(room.ID(), 1) {
		t.Fatal("Leave(1) = false, want true")
	}
	now = now.Add(500 * time.Millisecond)
	if closed := rs.Tick(); len(closed) != 0 {
		t.Fatalf("closed before post-leave timeout: %v", closed)
	}
	// A non-member Leave must not reset the empty timer.
	now = now.Add(300 * time.Millisecond)
	if rs.Leave(room.ID(), 99) {
		t.Fatal("Leave(non-member) = true, want false")
	}
	now = now.Add(200 * time.Millisecond)
	if closed := rs.Tick(); !slices.Equal(closed, []uint64{room.ID()}) {
		t.Fatalf("closed = %v, want [%d]", closed, room.ID())
	}
}

func TestEndedEmptyRoomClosesAfterTimeout(t *testing.T) {
	rs := gameserver.NewRooms()
	now := time.Unix(0, 0)
	rs.Now = func() time.Time { return now }
	rs.EmptyTimeout = time.Second

	room, err := rs.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(room.ID(), 1); err != nil {
		t.Fatal(err)
	}
	if err := room.Start(); err != nil {
		t.Fatal(err)
	}
	room.End()
	if !rs.Leave(room.ID(), 1) {
		t.Fatal("Leave(1) = false, want true")
	}
	now = now.Add(time.Second)
	if closed := rs.Tick(); !slices.Equal(closed, []uint64{room.ID()}) {
		t.Fatalf("closed = %v, want [%d]", closed, room.ID())
	}
	if _, err := rs.Join(room.ID(), 2); !errors.Is(err, gameserver.ErrRoomNotFound) {
		t.Fatalf("Join after close = %v, want ErrRoomNotFound", err)
	}
	if err := room.Start(); !errors.Is(err, gameserver.ErrRoomNotFound) {
		t.Fatalf("Start after close = %v, want ErrRoomNotFound", err)
	}
}

func TestConcurrentJoinAndTickNeverStrandsPeer(t *testing.T) {
	rs := gameserver.NewRooms()
	for round := range 200 {
		room, err := rs.Create(4, true)
		if err != nil {
			t.Fatalf("round %d Create: %v", round, err)
		}
		code := room.Code()
		id := room.ID()

		start := make(chan struct{})
		var (
			errByID   error
			errByCode error
			closedIDs []uint64
			wg        sync.WaitGroup
		)
		wg.Add(4)
		go func() {
			defer wg.Done()
			<-start
			_, errByID = rs.Join(id, 1)
		}()
		go func() {
			defer wg.Done()
			<-start
			_, errByCode = rs.JoinCode(code, 2)
		}()
		go func() {
			defer wg.Done()
			<-start
			closedIDs = rs.Tick()
		}()
		go func() {
			defer wg.Done()
			<-start
			_ = rs.List()
		}()
		close(start)
		wg.Wait()

		tickClosed := slices.Contains(closedIDs, id)
		if tickClosed {
			if !errors.Is(errByID, gameserver.ErrRoomNotFound) {
				t.Fatalf("round %d: room closed by Tick, but Join returned %v", round, errByID)
			}
			if !errors.Is(errByCode, gameserver.ErrRoomNotFound) {
				t.Fatalf("round %d: room closed by Tick, but JoinCode returned %v", round, errByCode)
			}
			if members := room.Members(); len(members) != 0 {
				t.Fatalf("round %d: closed room still has members %v", round, members)
			}
			if _, err := rs.JoinCode(code, 3); !errors.Is(err, gameserver.ErrRoomNotFound) {
				t.Fatalf("round %d: JoinCode after close = %v, want ErrRoomNotFound", round, err)
			}
			continue
		}

		if errByID != nil && errByCode != nil {
			t.Fatalf("round %d: Tick did not close room, yet both joins failed (%v, %v)", round, errByID, errByCode)
		}
		if errByID == nil && !rs.Leave(id, 1) {
			t.Fatalf("round %d: peer 1 admitted by Join was stranded (Leave returned false)", round)
		}
		if errByCode == nil && !rs.Leave(id, 2) {
			t.Fatalf("round %d: peer 2 admitted by JoinCode was stranded (Leave returned false)", round)
		}
		if cleanup := rs.Tick(); !slices.Contains(cleanup, id) {
			t.Fatalf("round %d: emptied room %d did not close on follow-up Tick (%v)", round, id, cleanup)
		}
	}
}

type closeRecordHandler struct {
	mu          sync.Mutex
	onLeft      func(netplay.PeerID, gameserver.LeaveReason)
	leftPeers   []netplay.PeerID
	leftReasons []gameserver.LeaveReason
	leftCount   map[netplay.PeerID]int
}

func (h *closeRecordHandler) JoinAttempt(netplay.PeerID, string, []byte) (bool, string) {
	return true, ""
}

func (h *closeRecordHandler) Joined(netplay.PeerID) {}

func (h *closeRecordHandler) Left(peer netplay.PeerID, reason gameserver.LeaveReason) {
	h.mu.Lock()
	h.leftPeers = append(h.leftPeers, peer)
	h.leftReasons = append(h.leftReasons, reason)
	if h.leftCount == nil {
		h.leftCount = make(map[netplay.PeerID]int)
	}
	h.leftCount[peer]++
	cb := h.onLeft
	h.mu.Unlock()
	if cb != nil {
		cb(peer, reason)
	}
}

func (h *closeRecordHandler) Signal(data []byte) ([]byte, error) { return data, nil }
func (h *closeRecordHandler) Terminate(time.Duration)            {}

func TestRoomsCloseEmptyAndOccupiedRoom(t *testing.T) {
	t.Run("nil zero and unknown rooms", func(t *testing.T) {
		var nilRooms *gameserver.Rooms
		if nilRooms.Close(1, gameserver.LeaveKicked) {
			t.Fatal("nil Rooms.Close = true, want false")
		}
		var zeroRooms gameserver.Rooms
		if zeroRooms.Close(1, gameserver.LeaveKicked) {
			t.Fatal("zero Rooms.Close = true, want false")
		}
		rs := gameserver.NewRooms()
		if rs.Close(999, gameserver.LeaveKicked) {
			t.Fatal("unknown room Close = true, want false")
		}
	})

	t.Run("empty private room releases ID and code immediately", func(t *testing.T) {
		rs := gameserver.NewRooms()
		rs.EmptyTimeout = 2 * time.Minute
		rs.CodeGenerator = func() string { return "ARENA1" }

		room, err := rs.Create(4, true)
		if err != nil {
			t.Fatal(err)
		}
		if !rs.Close(room.ID(), gameserver.LeaveQuit) {
			t.Fatal("Close(empty) = false, want true")
		}
		if rs.Close(room.ID(), gameserver.LeaveQuit) {
			t.Fatal("second Close(empty) = true, want false")
		}
		if _, ok := rs.Get(room.ID()); ok {
			t.Fatal("Get returned closed room")
		}
		if got := rs.List(); len(got) != 0 {
			t.Fatalf("List after Close = %v, want empty", got)
		}
		if _, err := rs.Join(room.ID(), 1); !errors.Is(err, gameserver.ErrRoomNotFound) {
			t.Fatalf("Join after Close = %v, want ErrRoomNotFound", err)
		}
		if _, err := rs.JoinCode("ARENA1", 1); !errors.Is(err, gameserver.ErrRoomNotFound) {
			t.Fatalf("JoinCode after Close = %v, want ErrRoomNotFound", err)
		}
		// Private code was released so another room can reuse it immediately.
		recreated, err := rs.Create(4, true)
		if err != nil {
			t.Fatalf("Create after Close with released code: %v", err)
		}
		if recreated.Code() != "ARENA1" {
			t.Fatalf("recreated code = %q, want ARENA1", recreated.Code())
		}
	})

	t.Run("occupied room removes members notifies handler and frees capacity", func(t *testing.T) {
		rs := gameserver.NewRooms()
		rs.EmptyTimeout = 2 * time.Minute
		rs.SetCapacity(gameserver.Capacity{MaxRooms: 2, MaxMembers: 3}, nil)

		room, err := rs.Create(4, false)
		if err != nil {
			t.Fatal(err)
		}
		other, err := rs.Create(4, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := rs.Join(other.ID(), 99); err != nil {
			t.Fatal(err)
		}

		h := &closeRecordHandler{
			onLeft: func(netplay.PeerID, gameserver.LeaveReason) {
				// Callbacks run without locks held, so calling back into Rooms must not deadlock.
				_ = rs.List()
				if rs.Close(room.ID(), gameserver.LeaveDropped) {
					t.Error("re-entrant Close returned true")
				}
			},
		}
		room.SetHandler(h)

		if _, err := rs.Join(room.ID(), 10); err != nil {
			t.Fatal(err)
		}
		if _, err := rs.Join(room.ID(), 20); err != nil {
			t.Fatal(err)
		}
		res, err := rs.Reserve(room.ID(), "acct-30", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if err := room.Deliver(10, netplay.Packet{Payload: []byte("queued")}); err != nil {
			t.Fatal(err)
		}
		if err := room.Start(); err != nil {
			t.Fatal(err)
		}

		if !rs.Close(room.ID(), gameserver.LeaveKicked) {
			t.Fatal("Close(occupied) = false, want true")
		}
		if rs.Close(room.ID(), gameserver.LeaveKicked) {
			t.Fatal("double Close(occupied) = true, want false")
		}

		if _, ok := rs.Get(room.ID()); ok {
			t.Fatal("Get returned closed occupied room")
		}
		if got := room.Members(); len(got) != 0 {
			t.Fatalf("closed room members = %v, want empty", got)
		}
		if got := room.InboxStats().Queued; got != 0 {
			t.Fatalf("closed room queued packets = %d, want 0", got)
		}
		if got := rs.MemberCount(); got != 1 {
			t.Fatalf("MemberCount after Close = %d, want 1 (peer in other room)", got)
		}
		if !slices.Equal(h.leftPeers, []netplay.PeerID{10, 20}) {
			t.Fatalf("Left peers = %v, want [10 20] in join order", h.leftPeers)
		}
		if !slices.Equal(h.leftReasons, []gameserver.LeaveReason{gameserver.LeaveKicked, gameserver.LeaveKicked}) {
			t.Fatalf("Left reasons = %v, want [kicked kicked]", h.leftReasons)
		}
		if _, err := rs.Join(room.ID(), 30); !errors.Is(err, gameserver.ErrRoomNotFound) {
			t.Fatalf("Join after Close = %v, want ErrRoomNotFound", err)
		}
		if _, err := rs.Reserve(room.ID(), "acct-31", time.Minute); !errors.Is(err, gameserver.ErrRoomNotFound) {
			t.Fatalf("Reserve after Close = %v, want ErrRoomNotFound", err)
		}
		if _, err := rs.Claim(res, 30); !errors.Is(err, gameserver.ErrRoomNotFound) {
			t.Fatalf("Claim after Close = %v, want ErrRoomNotFound", err)
		}
		if err := room.Start(); !errors.Is(err, gameserver.ErrRoomNotFound) {
			t.Fatalf("Start after Close = %v, want ErrRoomNotFound", err)
		}
		if rs.Leave(room.ID(), 10) {
			t.Fatal("Leave after Close = true, want false")
		}

		// Capacity for both rooms and members was freed while other room stayed intact.
		replacement, err := rs.Create(4, false)
		if err != nil {
			t.Fatalf("Create after Close freed room slot: %v", err)
		}
		if _, err := rs.Join(replacement.ID(), 31); err != nil {
			t.Fatalf("Join after Close freed member slots: %v", err)
		}
		if got := other.Members(); !slices.Equal(got, []netplay.PeerID{99}) {
			t.Fatalf("other room members = %v, want [99]", got)
		}
	})
}

func TestRoomOptionsEmptyTimeoutOverride(t *testing.T) {
	t.Run("overrides longer global EmptyTimeout including zero and negative", func(t *testing.T) {
		rs := gameserver.NewRooms()
		now := time.Unix(1000, 0)
		rs.Now = func() time.Time { return now }
		rs.EmptyTimeout = 2 * time.Minute

		zero := time.Duration(0)
		neg := -5 * time.Second
		short := 10 * time.Second

		hub, err := rs.CreateWith(0, gameserver.RoomOptions{Capacity: 4, Name: "hub"})
		if err != nil {
			t.Fatal(err)
		}
		instZero, err := rs.CreateWith(0, gameserver.RoomOptions{Capacity: 4, EmptyTimeout: &zero})
		if err != nil {
			t.Fatal(err)
		}
		instNeg, err := rs.CreateWith(0, gameserver.RoomOptions{Capacity: 4, EmptyTimeout: &neg})
		if err != nil {
			t.Fatal(err)
		}
		instShort, err := rs.CreateWith(0, gameserver.RoomOptions{Capacity: 4, EmptyTimeout: &short})
		if err != nil {
			t.Fatal(err)
		}
		// Mutating the caller's duration after CreateWith must not affect the room.
		short = time.Hour

		// Occupy instZero so Tick leaves it open until its peer leaves.
		if _, err := rs.Join(instZero.ID(), 1); err != nil {
			t.Fatal(err)
		}
		if err := instZero.Start(); err != nil {
			t.Fatal(err)
		}

		// First Tick closes only the empty negative-timeout room immediately.
		if closed := rs.Tick(); !slices.Equal(closed, []uint64{instNeg.ID()}) {
			t.Fatalf("first Tick closed = %v, want [%d]", closed, instNeg.ID())
		}

		// End instZero and remove its last peer; zero override closes it on the next Tick.
		instZero.End()
		if !rs.Leave(instZero.ID(), 1) {
			t.Fatal("Leave(instZero) = false")
		}
		if closed := rs.Tick(); !slices.Equal(closed, []uint64{instZero.ID()}) {
			t.Fatalf("Tick after instZero emptied = %v, want [%d]", closed, instZero.ID())
		}

		// instShort stays open before 10s and closes at 10s, while hub stays open until 2m.
		now = now.Add(9999 * time.Millisecond)
		if closed := rs.Tick(); len(closed) != 0 {
			t.Fatalf("Tick at 9.999s closed = %v, want none", closed)
		}
		now = now.Add(time.Millisecond)
		if closed := rs.Tick(); !slices.Equal(closed, []uint64{instShort.ID()}) {
			t.Fatalf("Tick at 10s closed = %v, want [%d]", closed, instShort.ID())
		}
		if _, ok := rs.Get(hub.ID()); !ok {
			t.Fatal("hub room closed before global EmptyTimeout")
		}

		now = now.Add(2*time.Minute - 10*time.Second)
		if closed := rs.Tick(); !slices.Equal(closed, []uint64{hub.ID()}) {
			t.Fatalf("Tick at 2m closed = %v, want [%d]", closed, hub.ID())
		}
	})

	t.Run("overrides shorter zero global EmptyTimeout with longer per-room timeout", func(t *testing.T) {
		rs := gameserver.NewRooms()
		now := time.Unix(2000, 0)
		rs.Now = func() time.Time { return now }
		rs.EmptyTimeout = 0

		keepOpen := 30 * time.Second
		ephemeral, err := rs.Create(4, false)
		if err != nil {
			t.Fatal(err)
		}
		hub, err := rs.CreateWith(0, gameserver.RoomOptions{Capacity: 4, EmptyTimeout: &keepOpen})
		if err != nil {
			t.Fatal(err)
		}

		if closed := rs.Tick(); !slices.Equal(closed, []uint64{ephemeral.ID()}) {
			t.Fatalf("first Tick closed = %v, want [%d]", closed, ephemeral.ID())
		}
		if _, ok := rs.Get(hub.ID()); !ok {
			t.Fatal("hub with 30s per-room timeout closed on immediate Tick")
		}

		now = now.Add(29 * time.Second)
		if closed := rs.Tick(); len(closed) != 0 {
			t.Fatalf("Tick at 29s closed = %v, want none", closed)
		}
		now = now.Add(time.Second)
		if closed := rs.Tick(); !slices.Equal(closed, []uint64{hub.ID()}) {
			t.Fatalf("Tick at 30s closed = %v, want [%d]", closed, hub.ID())
		}
	})
}

func TestConcurrentCloseJoinAndTickNeverStrandsPeer(t *testing.T) {
	rs := gameserver.NewRooms()
	for round := range 200 {
		room, err := rs.Create(4, true)
		if err != nil {
			t.Fatalf("round %d Create: %v", round, err)
		}
		h := &closeRecordHandler{}
		room.SetHandler(h)
		code := room.Code()
		id := room.ID()

		start := make(chan struct{})
		var (
			errByID   error
			errByCode error
			closedBy  bool
			closedIDs []uint64
			wg        sync.WaitGroup
		)
		wg.Add(5)
		go func() {
			defer wg.Done()
			<-start
			_, errByID = rs.Join(id, 1)
		}()
		go func() {
			defer wg.Done()
			<-start
			_, errByCode = rs.JoinCode(code, 2)
		}()
		go func() {
			defer wg.Done()
			<-start
			closedBy = rs.Close(id, gameserver.LeaveKicked)
		}()
		go func() {
			defer wg.Done()
			<-start
			closedIDs = rs.Tick()
		}()
		go func() {
			defer wg.Done()
			<-start
			_ = rs.List()
		}()
		close(start)
		wg.Wait()

		tickClosed := slices.Contains(closedIDs, id)
		if closedBy == tickClosed {
			t.Fatalf("round %d: Close=%v TickClosed=%v, want exactly one winner", round, closedBy, tickClosed)
		}
		if _, ok := rs.Get(id); ok {
			t.Fatalf("round %d: Get still returned closed room", round)
		}
		if got := room.Members(); len(got) != 0 {
			t.Fatalf("round %d: closed room still has members %v", round, got)
		}
		if got := rs.MemberCount(); got != 0 {
			t.Fatalf("round %d: MemberCount = %d, want 0", round, got)
		}
		if rs.Close(id, gameserver.LeaveKicked) {
			t.Fatalf("round %d: follow-up Close = true, want false", round)
		}
		if _, err := rs.Join(id, 3); !errors.Is(err, gameserver.ErrRoomNotFound) {
			t.Fatalf("round %d: Join after close = %v, want ErrRoomNotFound", round, err)
		}
		if _, err := rs.JoinCode(code, 3); !errors.Is(err, gameserver.ErrRoomNotFound) {
			t.Fatalf("round %d: JoinCode after close = %v, want ErrRoomNotFound", round, err)
		}
		if tickClosed {
			if !errors.Is(errByID, gameserver.ErrRoomNotFound) {
				t.Fatalf("round %d: Tick closed room, yet Join returned %v", round, errByID)
			}
			if !errors.Is(errByCode, gameserver.ErrRoomNotFound) {
				t.Fatalf("round %d: Tick closed room, yet JoinCode returned %v", round, errByCode)
			}
		}
		h.mu.Lock()
		for peer, count := range h.leftCount {
			if count != 1 {
				t.Fatalf("round %d: peer %d Left count = %d, want 1", round, peer, count)
			}
		}
		h.mu.Unlock()
	}
}
