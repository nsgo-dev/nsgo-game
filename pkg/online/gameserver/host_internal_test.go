package gameserver

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

// hostStubTransport is a test transport that holds queued events, packets and sent packets, so a Host test drives the loop without a socket.
type hostStubTransport struct {
	mu      sync.Mutex
	events  []netplay.PeerEvent
	packets []netplay.Packet
	sent    []netplay.Packet
	kicked  []netplay.PeerID
	peers   []netplay.PeerID
}

func (s *hostStubTransport) Send(to netplay.PeerID, ch netplay.Channel, payload []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = append(s.sent, netplay.Packet{From: to, Channel: ch, Payload: payload})
	return nil
}

func (s *hostStubTransport) Recv() (netplay.Packet, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.packets) == 0 {
		return netplay.Packet{}, false
	}
	p := s.packets[0]
	s.packets = s.packets[1:]
	return p, true
}

func (s *hostStubTransport) LocalID() netplay.PeerID { return 0 }

func (s *hostStubTransport) Peers() []netplay.PeerID {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]netplay.PeerID(nil), s.peers...)
}

func (s *hostStubTransport) Close() error { return nil }

func (s *hostStubTransport) NextEvent() (netplay.PeerEvent, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.events) == 0 {
		return netplay.PeerEvent{}, false
	}
	ev := s.events[0]
	s.events = s.events[1:]
	return ev, true
}

func (s *hostStubTransport) Kick(peer netplay.PeerID, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.kicked = append(s.kicked, peer)
	return nil
}

func (s *hostStubTransport) pushPacket(from netplay.PeerID, payload []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.packets = append(s.packets, netplay.Packet{From: from, Payload: payload})
}

func (s *hostStubTransport) pushEvent(kind netplay.PeerEventKind, peer netplay.PeerID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, netplay.PeerEvent{Kind: kind, Peer: peer})
}

func (s *hostStubTransport) kickedPeers() []netplay.PeerID {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]netplay.PeerID(nil), s.kicked...)
}

func TestHostStartsAndStopsOneMatchPerRoom(t *testing.T) {
	tr := &hostStubTransport{}
	rooms := NewRooms()
	runner := &Runner{}
	var ticks, stops atomic.Int64
	h := &Host{Transport: tr, Rooms: rooms, Runner: runner, Step: 2 * time.Millisecond, NewMatch: func(*Room) *Match {
		return &Match{Rate: 200, Update: func(time.Duration) { ticks.Add(1) }, OnStop: func() { stops.Add(1) }}
	}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	room, err := rooms.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(room.ID(), 7); err != nil {
		t.Fatal(err)
	}
	// The room is occupied before the host starts ticking: with a zero EmptyTimeout, a Rooms.Tick between Create and Join would close it.
	go func() { done <- h.Run(ctx) }()
	if err := room.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return ticks.Load() > 0 }, "the room's match never ticked")
	if got := stops.Load(); got != 0 {
		t.Fatalf("a running room stopped %d matches", got)
	}
	room.End()
	waitFor(t, func() bool { return stops.Load() == 1 }, "the room's match never stopped")

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Host.Run: %v", err)
	}
}

func TestHostDefersRoomMatchUntilRunnerIsReady(t *testing.T) {
	tr := &hostStubTransport{}
	rooms := NewRooms()
	room, err := rooms.Create(1, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(room.ID(), 1); err != nil {
		t.Fatal(err)
	}
	if err := room.Start(); err != nil {
		t.Fatal(err)
	}
	runner := &Runner{}
	var starts atomic.Int64
	h := &Host{
		Transport: tr,
		Rooms:     rooms,
		Runner:    runner,
		NewMatch: func(*Room) *Match {
			starts.Add(1)
			return &Match{Update: func(time.Duration) {}}
		},
		rooms: make(map[uint64]*hostedRoom),
	}

	// The first lifecycle tick can race the goroutine that calls Runner.Run. It must leave the room eligible for a later retry instead of recording a match whose Runner.Start call was a no-op.
	h.lifecycle()
	if starts.Load() != 0 {
		t.Fatalf("NewMatch called before Runner.Run was ready: %d", starts.Load())
	}
	if got := h.hosted(room.ID()); got != nil {
		t.Fatal("host recorded a match before Runner.Run was ready")
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runner.Run(ctx) }()
	waitRunning(t, runner)
	h.lifecycle()
	waitFor(t, func() bool {
		got := h.hosted(room.ID())
		return starts.Load() == 1 && got != nil && got.match != nil
	}, "host did not start and record the match after Runner.Run became ready")

	h.stopAll()
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Runner.Run: %v", err)
	}
}

func TestHostStopsAnIdleMatch(t *testing.T) {
	tr := &hostStubTransport{}
	rooms := NewRooms()
	// Keep the empty room open long enough for the host's own idle timeout to be what stops the match.
	rooms.EmptyTimeout = time.Hour
	runner := &Runner{}
	var stops atomic.Int64
	h := &Host{Transport: tr, Rooms: rooms, Runner: runner, Step: time.Millisecond, IdleTimeout: 3 * time.Millisecond, NewMatch: func(*Room) *Match {
		return &Match{Rate: 200, Update: func(time.Duration) {}, OnStop: func() { stops.Add(1) }}
	}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Run(ctx) }()
	room, err := rooms.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(room.ID(), 5); err != nil {
		t.Fatal(err)
	}
	if err := room.Start(); err != nil {
		t.Fatal(err)
	}
	if !rooms.Leave(room.ID(), 5) {
		t.Fatal("leaving the room failed")
	}
	waitFor(t, func() bool { return stops.Load() == 1 }, "an empty room's match never stopped")
	cancel()
	<-done
}

func TestHostIdleStopDoesNotRestartUntilRoomStartsNewEpoch(t *testing.T) {
	tr := &hostStubTransport{}
	rooms := NewRooms()
	rooms.EmptyTimeout = time.Hour
	var starts, stops atomic.Int64
	h := &Host{Transport: tr, Rooms: rooms, Runner: &Runner{}, Step: time.Millisecond, IdleTimeout: 3 * time.Millisecond, NewMatch: func(*Room) *Match {
		starts.Add(1)
		return &Match{Rate: 200, Update: func(time.Duration) {}, OnStop: func() { stops.Add(1) }}
	}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Run(ctx) }()
	room, err := rooms.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(room.ID(), 1); err != nil {
		t.Fatal(err)
	}
	if err := room.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return starts.Load() == 1 }, "the room's match never started")
	if !rooms.Leave(room.ID(), 1) {
		t.Fatal("leaving the room failed")
	}
	waitFor(t, func() bool { return stops.Load() == 1 }, "the idle match never stopped")
	time.Sleep(20 * time.Millisecond)
	if starts.Load() != 1 || stops.Load() != 1 {
		t.Fatalf("idle lifecycle restarted the match: starts=%d stops=%d", starts.Load(), stops.Load())
	}
	if _, err := rooms.Join(room.ID(), 2); err != nil {
		t.Fatal(err)
	}
	if err := room.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return starts.Load() == 2 }, "explicit new epoch did not start a replacement")
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestHostDoesNotRetryANilMatchWithinOneRoomEpoch(t *testing.T) {
	tr := &hostStubTransport{}
	rooms := NewRooms()
	room, err := rooms.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(room.ID(), 1); err != nil {
		t.Fatal(err)
	}
	if err := room.Start(); err != nil {
		t.Fatal(err)
	}
	var attempts atomic.Int64
	h := &Host{Transport: tr, Rooms: rooms, Runner: &Runner{}, Step: time.Millisecond, NewMatch: func(*Room) *Match {
		attempts.Add(1)
		return nil
	}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Run(ctx) }()
	waitFor(t, func() bool { return attempts.Load() == 1 }, "the host never attempted the room match")
	time.Sleep(20 * time.Millisecond)
	if got := attempts.Load(); got != 1 {
		t.Fatalf("NewMatch attempts in one epoch = %d, want 1", got)
	}
	room.End()
	if err := room.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return attempts.Load() == 2 }, "a new epoch did not permit a new match attempt")
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestHostKicksAnOverLimitPeerAndLeavesItsRooms(t *testing.T) {
	tr := &hostStubTransport{}
	rooms := NewRooms()
	runner := &Runner{}
	h := &Host{Transport: tr, Rooms: rooms, Runner: runner, Guard: &Guard{Policy: LimitDisconnect, Limits: Limits{MaxMessageSize: 2}}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	room, err := rooms.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(room.ID(), 9); err != nil {
		t.Fatal(err)
	}
	// The room is occupied before the host starts ticking: with a zero EmptyTimeout, a Rooms.Tick between Create and Join would close it.
	go func() { done <- h.Run(ctx) }()
	tr.pushPacket(9, []byte("too large"))
	waitFor(t, func() bool { return len(tr.kickedPeers()) == 1 }, "the guard never kicked the peer")
	if tr.kickedPeers()[0] != 9 {
		t.Fatalf("kicked %v, want peer 9", tr.kickedPeers())
	}
	waitFor(t, func() bool { return len(room.Members()) == 0 }, "the kicked peer stayed in its room")
	cancel()
	<-done
}

func TestHostKeepsPacketsInsideTheirRoom(t *testing.T) {
	tr := &hostStubTransport{}
	rooms := NewRooms()
	runner := &Runner{}
	h := &Host{Transport: tr, Rooms: rooms, Runner: runner}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	one, _ := rooms.Create(2, false)
	two, _ := rooms.Create(2, false)
	for _, pair := range []struct {
		room *Room
		peer netplay.PeerID
	}{{one, 1}, {one, 2}, {two, 3}} {
		if _, err := rooms.Join(pair.room.ID(), pair.peer); err != nil {
			t.Fatal(err)
		}
	}
	// The rooms are occupied before the host starts ticking: with a zero EmptyTimeout, a Rooms.Tick between Create and Join would close one.
	go func() { done <- h.Run(ctx) }()
	tr.pushPacket(1, []byte("hello"))
	waitFor(t, func() bool {
		_, ok := one.Recv(1)
		return ok
	}, "the packet never reached its room")
	if _, ok := two.Recv(1); ok {
		t.Fatal("a packet crossed into another room")
	}
	if _, ok := two.Recv(3); ok {
		t.Fatal("a packet crossed into another room")
	}
	cancel()
	<-done
}

func waitFor(t *testing.T, cond func() bool, message string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal(message)
}
func TestHostDropsMatchBuiltForStaleRoomEpoch(t *testing.T) {
	tr := &hostStubTransport{}
	rooms := NewRooms()
	room, _ := rooms.Create(2, false)
	if _, err := rooms.Join(room.ID(), 1); err != nil {
		t.Fatal(err)
	}
	var starts, ticks atomic.Int64
	var once sync.Once
	entered := make(chan struct{})
	proceed := make(chan struct{})
	h := &Host{Transport: tr, Rooms: rooms, Runner: &Runner{}, Step: time.Millisecond, NewMatch: func(*Room) *Match {
		n := starts.Add(1)
		once.Do(func() { close(entered); <-proceed })
		_ = n
		return &Match{Rate: 1000, Update: func(time.Duration) { ticks.Add(1) }}
	}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Run(ctx) }()
	if err := room.Start(); err != nil {
		t.Fatal(err)
	}
	<-entered
	room.End()
	if err := room.Start(); err != nil {
		t.Fatal(err)
	}
	close(proceed)
	deadline := time.After(time.Second)
	for starts.Load() < 2 {
		select {
		case <-deadline:
			t.Fatalf("starts=%d want 2", starts.Load())
		default:
			time.Sleep(time.Millisecond)
		}
	}
	deadline = time.After(time.Second)
	for ticks.Load() == 0 {
		select {
		case <-deadline:
			t.Fatal("new-epoch match never ticked")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	cancel()
	<-done
	t.Logf("starts=%d ticks=%d epoch=%d state=%v", starts.Load(), ticks.Load(), room.Epoch(), room.State())
}

func TestHostOnEventRunsInOrderBeforePackets(t *testing.T) {
	tr := &hostStubTransport{}
	rooms := NewRooms()
	room, err := rooms.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	var leftRoomMembers atomic.Int64
	leftRoomMembers.Store(-1)
	h := &Host{
		Transport: tr,
		Rooms:     rooms,
		Runner:    &Runner{},
		Step:      time.Millisecond,
		OnEvent: func(ev netplay.PeerEvent) {
			switch ev.Kind {
			case netplay.PeerJoined:
				_, _ = rooms.Join(room.ID(), ev.Peer)
			case netplay.PeerLeft:
				leftRoomMembers.Store(int64(len(room.Members())))
			}
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	// Queue PeerJoined and a packet from the same peer before the first drain: OnEvent must seat the peer before Recv routes the packet. Queuing them before the host starts also keeps a drain from closing the still-empty room (zero EmptyTimeout) before the peer joins it.
	tr.pushEvent(netplay.PeerJoined, 11)
	tr.pushPacket(11, []byte("hi"))
	go func() { done <- h.Run(ctx) }()
	waitFor(t, func() bool {
		pkt, ok := room.Recv(11)
		return ok && string(pkt.Payload) == "hi"
	}, "packet sent after PeerJoined did not reach the room OnEvent joined")

	tr.pushEvent(netplay.PeerLeft, 11)
	waitFor(t, func() bool { return leftRoomMembers.Load() == 0 }, "OnEvent did not observe the peer removed from its room on PeerLeft")

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Host.Run: %v", err)
	}
}

func TestHostStopsMatchWhenRoomCloses(t *testing.T) {
	tr := &hostStubTransport{}
	rooms := NewRooms()
	// EmptyTimeout is shorter than Host.IdleTimeout so Rooms.Tick closes the room first.
	rooms.EmptyTimeout = 2 * time.Millisecond
	var ticks, stops atomic.Int64
	h := &Host{
		Transport:   tr,
		Rooms:       rooms,
		Runner:      &Runner{},
		Step:        time.Millisecond,
		IdleTimeout: time.Hour,
		NewMatch: func(*Room) *Match {
			return &Match{Rate: 200, Update: func(time.Duration) { ticks.Add(1) }, OnStop: func() { stops.Add(1) }}
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	room, err := rooms.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(room.ID(), 3); err != nil {
		t.Fatal(err)
	}
	// The room is occupied before the host starts ticking: with a 2ms EmptyTimeout, a Rooms.Tick between Create and Join would close it.
	go func() { done <- h.Run(ctx) }()
	if err := room.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return ticks.Load() > 0 }, "room match never ticked")
	if !rooms.Leave(room.ID(), 3) {
		t.Fatal("leaving the room failed")
	}
	waitFor(t, func() bool { return stops.Load() == 1 }, "match was not stopped after Rooms.Tick closed its room")

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Host.Run: %v", err)
	}
}

func TestHostStopsMatchWhenRoomClosedDirectly(t *testing.T) {
	tr := &hostStubTransport{}
	rooms := NewRooms()
	rooms.EmptyTimeout = time.Hour
	var ticks, stops atomic.Int64
	h := &Host{
		Transport:   tr,
		Rooms:       rooms,
		Runner:      &Runner{},
		Step:        time.Millisecond,
		IdleTimeout: time.Hour,
		NewMatch: func(*Room) *Match {
			return &Match{Rate: 200, Update: func(time.Duration) { ticks.Add(1) }, OnStop: func() { stops.Add(1) }}
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	room, err := rooms.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(room.ID(), 3); err != nil {
		t.Fatal(err)
	}
	go func() { done <- h.Run(ctx) }()
	if err := room.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return ticks.Load() > 0 }, "room match never ticked")

	if !rooms.Close(room.ID(), LeaveKicked) {
		t.Fatal("rooms.Close = false, want true")
	}
	waitFor(t, func() bool { return stops.Load() == 1 }, "match was not stopped after Rooms.Close closed its room")
	if _, ok := rooms.Get(room.ID()); ok {
		t.Fatal("closed room still present in Rooms")
	}
	if got := rooms.MemberCount(); got != 0 {
		t.Fatalf("MemberCount after Close = %d, want 0", got)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Host.Run: %v", err)
	}
}

func TestHostStopsMatchWhenRoomClosesWithPerRoomEmptyTimeout(t *testing.T) {
	tr := &hostStubTransport{}
	rooms := NewRooms()
	rooms.EmptyTimeout = time.Hour
	zero := time.Duration(0)

	hub, err := rooms.CreateWith(0, RoomOptions{Capacity: 2, Name: "hub"})
	if err != nil {
		t.Fatal(err)
	}
	inst, err := rooms.CreateWith(0, RoomOptions{Capacity: 2, Name: "arena", EmptyTimeout: &zero})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(hub.ID(), 1); err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(inst.ID(), 2); err != nil {
		t.Fatal(err)
	}

	var instTicks, instStops, hubTicks, hubStops atomic.Int64
	h := &Host{
		Transport:   tr,
		Rooms:       rooms,
		Runner:      &Runner{},
		Step:        time.Millisecond,
		IdleTimeout: time.Hour,
		NewMatch: func(r *Room) *Match {
			if r.ID() == inst.ID() {
				return &Match{Rate: 200, Update: func(time.Duration) { instTicks.Add(1) }, OnStop: func() { instStops.Add(1) }}
			}
			return &Match{Rate: 200, Update: func(time.Duration) { hubTicks.Add(1) }, OnStop: func() { hubStops.Add(1) }}
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Run(ctx) }()
	if err := hub.Start(); err != nil {
		t.Fatal(err)
	}
	if err := inst.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return instTicks.Load() > 0 && hubTicks.Load() > 0 }, "matches never ticked")

	if !rooms.Leave(inst.ID(), 2) {
		t.Fatal("Leave(inst) = false")
	}
	if !rooms.Leave(hub.ID(), 1) {
		t.Fatal("Leave(hub) = false")
	}

	waitFor(t, func() bool { return instStops.Load() == 1 }, "instance match did not stop after per-room EmptyTimeout=0 closed it")
	if _, ok := rooms.Get(inst.ID()); ok {
		t.Fatal("instance room still open after EmptyTimeout=0")
	}
	if _, ok := rooms.Get(hub.ID()); !ok {
		t.Fatal("hub room closed early despite global 1h EmptyTimeout")
	}
	if got := hubStops.Load(); got != 0 {
		t.Fatalf("hub match stopped early: stops = %d", got)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Host.Run: %v", err)
	}
}

func TestHostRoutesPacketsWhileSlowNewMatchBuilds(t *testing.T) {
	tr := &hostStubTransport{}
	rooms := NewRooms()
	rooms.EmptyTimeout = time.Hour

	fastRoom, err := rooms.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(fastRoom.ID(), 1); err != nil {
		t.Fatal(err)
	}
	if err := fastRoom.Start(); err != nil {
		t.Fatal(err)
	}

	var (
		fastDelivered atomic.Int64
		slowEntered   atomic.Int64
		slowTicks     atomic.Int64
		slowDelivered atomic.Int64
		peerJoined    atomic.Int64
	)
	entered := make(chan struct{})
	var enterOnce sync.Once
	release := make(chan struct{})

	h := &Host{
		Transport: tr,
		Rooms:     rooms,
		Runner:    &Runner{},
		Step:      time.Millisecond,
		OnEvent: func(ev netplay.PeerEvent) {
			if ev.Kind == netplay.PeerJoined {
				peerJoined.Add(1)
			}
		},
		NewMatch: func(r *Room) *Match {
			if r.ID() == fastRoom.ID() {
				return &Match{
					Rate: 200,
					Update: func(time.Duration) {
						for {
							if _, ok := r.Recv(1); !ok {
								return
							}
							fastDelivered.Add(1)
						}
					},
				}
			}
			slowEntered.Add(1)
			enterOnce.Do(func() { close(entered) })
			<-release
			return &Match{
				Rate: 200,
				Update: func(time.Duration) {
					slowTicks.Add(1)
					for _, m := range r.Members() {
						for {
							if _, ok := r.Recv(m); !ok {
								break
							}
							slowDelivered.Add(1)
						}
					}
				},
			}
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Run(ctx) }()

	// Confirm the existing room is running and receiving packets first.
	tr.pushPacket(1, []byte("warmup"))
	waitFor(t, func() bool { return fastDelivered.Load() == 1 }, "fast room did not receive warmup packet")

	// Open a burst of 10 slow rooms at once.
	const burst = 10
	for i := range burst {
		r, err := rooms.Create(2, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := rooms.Join(r.ID(), netplay.PeerID(100+i)); err != nil {
			t.Fatal(err)
		}
		if err := r.Start(); err != nil {
			t.Fatal(err)
		}
	}

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("slow NewMatch never started")
	}

	// While slow NewMatch calls are blocked, packets to the already-running room
	// and transport peer events must keep flowing without stalling.
	tr.pushEvent(netplay.PeerJoined, 500)
	for range 5 {
		tr.pushPacket(1, []byte("live"))
	}
	// A packet sent to a still-building room stays queued in its inbox.
	tr.pushPacket(100, []byte("queued-while-building"))

	waitFor(t, func() bool { return fastDelivered.Load() == 6 }, "packets to running room stalled while NewMatch built")
	waitFor(t, func() bool { return peerJoined.Load() == 1 }, "peer events stalled while NewMatch built")

	close(release)
	waitFor(t, func() bool { return slowEntered.Load() == burst }, "not all burst rooms ran NewMatch")
	waitFor(t, func() bool { return slowDelivered.Load() == 1 }, "packet queued during build was not delivered once match started")
	waitFor(t, func() bool { return slowTicks.Load() >= burst }, "slow matches never ticked")

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Host.Run: %v", err)
	}
}

func TestHostBoundsConcurrentMatchBuilders(t *testing.T) {
	tr := &hostStubTransport{}
	rooms := NewRooms()
	rooms.EmptyTimeout = time.Hour

	var (
		active atomic.Int64
		peak   atomic.Int64
		built  atomic.Int64
	)
	const limit = 2
	const total = 8
	h := &Host{
		Transport:       tr,
		Rooms:           rooms,
		Runner:          &Runner{},
		Step:            time.Millisecond,
		maxBuildWorkers: limit,
		NewMatch: func(*Room) *Match {
			cur := active.Add(1)
			for {
				prev := peak.Load()
				if cur <= prev || peak.CompareAndSwap(prev, cur) {
					break
				}
			}
			time.Sleep(10 * time.Millisecond)
			active.Add(-1)
			built.Add(1)
			return &Match{Rate: 200, Update: func(time.Duration) {}}
		},
	}

	for i := range total {
		r, err := rooms.Create(2, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := rooms.Join(r.ID(), netplay.PeerID(i+1)); err != nil {
			t.Fatal(err)
		}
		if err := r.Start(); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Run(ctx) }()

	waitFor(t, func() bool { return built.Load() == total }, "not all rooms finished building")
	if got := peak.Load(); got > limit {
		t.Fatalf("peak concurrent NewMatch calls = %d, want <= %d", got, limit)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Host.Run: %v", err)
	}
}

func TestHostDiscardsInFlightBuildWhenRoomCloses(t *testing.T) {
	tr := &hostStubTransport{}
	rooms := NewRooms()
	rooms.EmptyTimeout = time.Millisecond

	room, err := rooms.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(room.ID(), 1); err != nil {
		t.Fatal(err)
	}
	if err := room.Start(); err != nil {
		t.Fatal(err)
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	var ticks, stops atomic.Int64
	h := &Host{
		Transport:   tr,
		Rooms:       rooms,
		Runner:      &Runner{},
		Step:        time.Millisecond,
		IdleTimeout: time.Hour,
		NewMatch: func(*Room) *Match {
			close(entered)
			<-release
			return &Match{
				Rate:   500,
				Update: func(time.Duration) { ticks.Add(1) },
				OnStop: func() { stops.Add(1) },
			}
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Run(ctx) }()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("NewMatch never started")
	}

	// Empty the room and wait for Rooms.Tick to close it before NewMatch returns.
	if !rooms.Leave(room.ID(), 1) {
		t.Fatal("leaving room failed")
	}
	waitFor(t, func() bool {
		_, ok := rooms.Get(room.ID())
		return !ok
	}, "room never closed")

	close(release)
	time.Sleep(20 * time.Millisecond)
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Host.Run: %v", err)
	}
	if ticks.Load() != 0 || stops.Load() != 0 {
		t.Fatalf("closed room started a match: ticks=%d stops=%d", ticks.Load(), stops.Load())
	}
}

func TestHostDiscardsInFlightBuildWhenRoomClosedDirectly(t *testing.T) {
	tr := &hostStubTransport{}
	rooms := NewRooms()
	rooms.EmptyTimeout = time.Hour

	room, err := rooms.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(room.ID(), 1); err != nil {
		t.Fatal(err)
	}
	if err := room.Start(); err != nil {
		t.Fatal(err)
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	var ticks, stops atomic.Int64
	h := &Host{
		Transport:   tr,
		Rooms:       rooms,
		Runner:      &Runner{},
		Step:        time.Millisecond,
		IdleTimeout: time.Hour,
		NewMatch: func(*Room) *Match {
			close(entered)
			<-release
			return &Match{
				Rate:   500,
				Update: func(time.Duration) { ticks.Add(1) },
				OnStop: func() { stops.Add(1) },
			}
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Run(ctx) }()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("NewMatch never started")
	}

	if !rooms.Close(room.ID(), LeaveKicked) {
		t.Fatal("rooms.Close = false, want true")
	}
	waitFor(t, func() bool { return h.hosted(room.ID()) == nil }, "host did not clear directly closed room")

	close(release)
	time.Sleep(20 * time.Millisecond)
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Host.Run: %v", err)
	}
	if ticks.Load() != 0 || stops.Load() != 0 {
		t.Fatalf("directly closed room started a match: ticks=%d stops=%d", ticks.Load(), stops.Load())
	}
	if got := rooms.MemberCount(); got != 0 {
		t.Fatalf("MemberCount after Close = %d, want 0", got)
	}
}

func TestHostDiscardsInFlightBuildWhenRoomEnds(t *testing.T) {
	tr := &hostStubTransport{}
	rooms := NewRooms()
	rooms.EmptyTimeout = time.Hour

	room, err := rooms.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(room.ID(), 1); err != nil {
		t.Fatal(err)
	}
	if err := room.Start(); err != nil {
		t.Fatal(err)
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	var ticks, stops atomic.Int64
	h := &Host{
		Transport: tr,
		Rooms:     rooms,
		Runner:    &Runner{},
		Step:      time.Millisecond,
		NewMatch: func(*Room) *Match {
			close(entered)
			<-release
			return &Match{
				Rate:   500,
				Update: func(time.Duration) { ticks.Add(1) },
				OnStop: func() { stops.Add(1) },
			}
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Run(ctx) }()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("NewMatch never started")
	}

	room.End()
	waitFor(t, func() bool { return h.hosted(room.ID()) == nil }, "host did not clear ended room")

	close(release)
	time.Sleep(20 * time.Millisecond)
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Host.Run: %v", err)
	}
	if ticks.Load() != 0 || stops.Load() != 0 {
		t.Fatalf("ended room started a match: ticks=%d stops=%d", ticks.Load(), stops.Load())
	}
}

func TestHostShutdownWaitsForInFlightBuildAndSkipsQueuedBuilds(t *testing.T) {
	tr := &hostStubTransport{}
	rooms := NewRooms()
	rooms.EmptyTimeout = time.Hour

	for i := range 3 {
		r, err := rooms.Create(2, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := rooms.Join(r.ID(), netplay.PeerID(i+1)); err != nil {
			t.Fatal(err)
		}
		if err := r.Start(); err != nil {
			t.Fatal(err)
		}
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	var calls, ticks atomic.Int64
	h := &Host{
		Transport:       tr,
		Rooms:           rooms,
		Runner:          &Runner{},
		Step:            time.Millisecond,
		maxBuildWorkers: 1,
		NewMatch: func(*Room) *Match {
			calls.Add(1)
			once.Do(func() {
				close(entered)
				<-release
			})
			return &Match{Rate: 500, Update: func(time.Duration) { ticks.Add(1) }}
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Run(ctx) }()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("first NewMatch never started")
	}

	cancel()
	select {
	case err := <-done:
		t.Fatalf("Host.Run returned (%v) before in-flight NewMatch finished", err)
	case <-time.After(20 * time.Millisecond):
	}

	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Host.Run: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Host.Run did not return after in-flight NewMatch finished")
	}

	if got := calls.Load(); got != 1 {
		t.Fatalf("NewMatch calls = %d, want 1 (queued builds must be skipped on shutdown)", got)
	}
	if got := ticks.Load(); got != 0 {
		t.Fatalf("match ticked %d times after shutdown began", got)
	}
}

func TestHostRecoversPanicInNewMatch(t *testing.T) {
	tr := &hostStubTransport{}
	rooms := NewRooms()
	rooms.EmptyTimeout = time.Hour

	goodRoom, err := rooms.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(goodRoom.ID(), 1); err != nil {
		t.Fatal(err)
	}
	if err := goodRoom.Start(); err != nil {
		t.Fatal(err)
	}

	badRoom, err := rooms.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(badRoom.ID(), 2); err != nil {
		t.Fatal(err)
	}

	var (
		goodTicks   atomic.Int64
		badAttempts atomic.Int64
		panics      atomic.Int64
		panicVal    atomic.Value
	)
	runner := &Runner{
		OnPanic: func(p Panic) PanicAction {
			panicVal.Store(p) // before the count, which the test waits for
			panics.Add(1)
			return StopMatch
		},
	}
	h := &Host{
		Transport: tr,
		Rooms:     rooms,
		Runner:    runner,
		Step:      time.Millisecond,
		NewMatch: func(r *Room) *Match {
			if r.ID() == badRoom.ID() {
				badAttempts.Add(1)
				panic("boom")
			}
			return &Match{Rate: 200, Update: func(time.Duration) { goodTicks.Add(1) }}
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Run(ctx) }()

	waitFor(t, func() bool { return goodTicks.Load() > 0 }, "good room never ticked")
	if err := badRoom.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return panics.Load() == 1 }, "panic in NewMatch was not reported to Runner.OnPanic")

	p := panicVal.Load().(Panic)
	if p.Value != "boom" || len(p.Stack) == 0 {
		t.Fatalf("recovered panic = %+v, want Value=boom with stack", p)
	}

	before := goodTicks.Load()
	waitFor(t, func() bool { return goodTicks.Load() > before }, "good room stopped ticking after bad room NewMatch panicked")
	time.Sleep(15 * time.Millisecond)
	if got := badAttempts.Load(); got != 1 {
		t.Fatalf("panicking room NewMatch attempts = %d, want 1", got)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Host.Run: %v", err)
	}
}

func TestHostRapidEpochChangeReplacesRunningMatch(t *testing.T) {
	tr := &hostStubTransport{}
	rooms := NewRooms()
	rooms.EmptyTimeout = time.Hour

	room, err := rooms.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(room.ID(), 1); err != nil {
		t.Fatal(err)
	}
	if err := room.Start(); err != nil {
		t.Fatal(err)
	}

	var epoch1Ticks, epoch1Stops, epoch2Ticks atomic.Int64
	h := &Host{
		Transport: tr,
		Rooms:     rooms,
		Runner:    &Runner{},
		Step:      2 * time.Millisecond,
		NewMatch: func(r *Room) *Match {
			ep := r.Epoch()
			if ep == 1 {
				return &Match{
					Rate:   200,
					Update: func(time.Duration) { epoch1Ticks.Add(1) },
					OnStop: func() { epoch1Stops.Add(1) },
				}
			}
			return &Match{
				Rate:   200,
				Update: func(time.Duration) { epoch2Ticks.Add(1) },
			}
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Run(ctx) }()

	waitFor(t, func() bool { return epoch1Ticks.Load() > 0 }, "epoch 1 match never ticked")
	// End and immediately Start epoch 2 so lifecycle can observe epoch 2 while epoch 1 is still attached.
	room.End()
	if err := room.Start(); err != nil {
		t.Fatal(err)
	}

	waitFor(t, func() bool { return epoch1Stops.Load() == 1 }, "epoch 1 match was not stopped after rapid epoch change")
	waitFor(t, func() bool { return epoch2Ticks.Load() > 0 }, "epoch 2 match never started after rapid epoch change")

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Host.Run: %v", err)
	}
}
