package gameserver

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestHostDoRoomTransferDoesNotResurrectDisconnectedPeerInSameDrain(t *testing.T) {
	for _, kind := range []netplay.PeerEventKind{netplay.PeerLeft, netplay.PeerDropped} {
		t.Run(kind.String(), func(t *testing.T) {
			tr := &hostStubTransport{}
			rooms := NewRooms()
			rooms.EmptyTimeout = time.Hour
			hub, err := rooms.Create(4, false)
			if err != nil {
				t.Fatal(err)
			}
			dungeon, err := rooms.Create(4, false)
			if err != nil {
				t.Fatal(err)
			}
			const peer netplay.PeerID = 42
			if _, err := rooms.Join(hub.ID(), peer); err != nil {
				t.Fatal(err)
			}
			h := &Host{
				Transport: tr,
				Rooms:     rooms,
				Runner:    &Runner{},
				Step:      time.Millisecond,
			}

			// Queue both the disconnect event and the game's room transfer before
			// the drain runs so they execute in the same drain cycle.
			tr.pushEvent(kind, peer)
			transferRan := make(chan bool, 1)
			if err := h.Do(func() {
				moved := false
				if rooms.Leave(hub.ID(), peer) {
					_, _ = rooms.Join(dungeon.ID(), peer)
					moved = true
				}
				transferRan <- moved
			}); err != nil {
				t.Fatalf("Host.Do: %v", err)
			}

			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { done <- h.Run(ctx) }()

			select {
			case moved := <-transferRan:
				if moved {
					t.Fatal("transfer moved a peer that disconnected in the same drain")
				}
			case <-time.After(3 * time.Second):
				t.Fatal("scheduled transfer never ran")
			}

			if got := hub.Members(); len(got) != 0 {
				t.Fatalf("hub members = %v, want empty", got)
			}
			if got := dungeon.Members(); len(got) != 0 {
				t.Fatalf("dungeon members = %v, want empty (ghost member resurrected)", got)
			}

			cancel()
			if err := <-done; err != nil {
				t.Fatalf("Host.Run: %v", err)
			}
		})
	}
}

func TestHostDoRoomTransferDoesNotResurrectGuardKickedPeerInSameDrain(t *testing.T) {
	tr := &hostStubTransport{}
	rooms := NewRooms()
	rooms.EmptyTimeout = time.Hour
	hub, err := rooms.Create(4, false)
	if err != nil {
		t.Fatal(err)
	}
	dungeon, err := rooms.Create(4, false)
	if err != nil {
		t.Fatal(err)
	}
	const peer netplay.PeerID = 77
	if _, err := rooms.Join(hub.ID(), peer); err != nil {
		t.Fatal(err)
	}
	h := &Host{
		Transport: tr,
		Guard:     &Guard{Policy: LimitDisconnect, Limits: Limits{MaxMessageSize: 2}},
		Rooms:     rooms,
		Runner:    &Runner{},
		Step:      time.Millisecond,
	}

	// Oversized packet triggers GuardDisconnect -> leaveEveryRoom in Recv, before
	// queued Host.Do work runs in the same drain.
	tr.pushPacket(peer, []byte("oversized"))
	transferRan := make(chan bool, 1)
	if err := h.Do(func() {
		moved := false
		if rooms.Leave(hub.ID(), peer) {
			_, _ = rooms.Join(dungeon.ID(), peer)
			moved = true
		}
		transferRan <- moved
	}); err != nil {
		t.Fatalf("Host.Do: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Run(ctx) }()

	select {
	case moved := <-transferRan:
		if moved {
			t.Fatal("transfer moved a peer that Guard kicked in the same drain")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("scheduled transfer never ran")
	}

	if got := hub.Members(); len(got) != 0 {
		t.Fatalf("hub members = %v, want empty", got)
	}
	if got := dungeon.Members(); len(got) != 0 {
		t.Fatalf("dungeon members = %v, want empty", got)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Host.Run: %v", err)
	}
}

func TestHostDoRoomTransferMovesLivePeerAndRoutesSubsequentPackets(t *testing.T) {
	tr := &hostStubTransport{}
	rooms := NewRooms()
	rooms.EmptyTimeout = time.Hour
	hub, _ := rooms.Create(4, false)
	dungeon, _ := rooms.Create(4, false)
	const peer netplay.PeerID = 15
	if _, err := rooms.Join(hub.ID(), peer); err != nil {
		t.Fatal(err)
	}
	h := &Host{
		Transport: tr,
		Rooms:     rooms,
		Runner:    &Runner{},
		Step:      time.Millisecond,
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Run(ctx) }()

	if err := h.Call(context.Background(), func() error {
		if !rooms.Leave(hub.ID(), peer) {
			return errors.New("peer missing from hub")
		}
		_, err := rooms.Join(dungeon.ID(), peer)
		return err
	}); err != nil {
		t.Fatalf("Host.Call transfer: %v", err)
	}

	tr.pushPacket(peer, []byte("in-dungeon"))
	waitFor(t, func() bool {
		pkt, ok := dungeon.Recv(peer)
		return ok && string(pkt.Payload) == "in-dungeon"
	}, "packet after transfer never reached dungeon room")
	if _, ok := hub.Recv(peer); ok {
		t.Fatal("packet after transfer still reached hub room")
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Host.Run: %v", err)
	}
}

func TestHostDoConcurrentTransfersAndDisconnectsNeverLeaveGhostMember(t *testing.T) {
	const peerCount = 64
	tr := &hostStubTransport{}
	rooms := NewRooms()
	rooms.EmptyTimeout = time.Hour
	hub, _ := rooms.Create(peerCount, false)
	dungeon, _ := rooms.Create(peerCount, false)
	for i := range peerCount {
		if _, err := rooms.Join(hub.ID(), netplay.PeerID(i+1)); err != nil {
			t.Fatal(err)
		}
	}
	h := &Host{
		Transport: tr,
		Rooms:     rooms,
		Runner:    &Runner{},
		Step:      time.Millisecond,
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Run(ctx) }()

	var wg sync.WaitGroup
	// Concurrently schedule transfers from worker goroutines while disconnects arrive.
	wg.Go(func() {
		for i := range peerCount {
			p := netplay.PeerID(i + 1)
			for {
				err := h.Do(func() {
					if rooms.Leave(hub.ID(), p) {
						_, _ = rooms.Join(dungeon.ID(), p)
					}
				})
				if err == nil {
					break
				}
				if !errors.Is(err, ErrHostQueueFull) {
					t.Errorf("Host.Do(%d): %v", p, err)
					return
				}
				time.Sleep(time.Millisecond)
			}
		}
	})
	wg.Go(func() {
		for i := range peerCount {
			p := netplay.PeerID(i + 1)
			kind := netplay.PeerLeft
			if i%2 == 1 {
				kind = netplay.PeerDropped
			}
			tr.pushEvent(kind, p)
		}
	})
	wg.Wait()

	// Barrier on the Host goroutine ensures every earlier disconnect and transfer has drained.
	if err := h.Call(context.Background(), func() error { return nil }); err != nil {
		t.Fatalf("barrier Call: %v", err)
	}
	if got := hub.Members(); len(got) != 0 {
		t.Fatalf("hub members after all disconnects = %v, want empty", got)
	}
	if got := dungeon.Members(); len(got) != 0 {
		t.Fatalf("dungeon members after all disconnects = %v, want empty", got)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Host.Run: %v", err)
	}
}

func TestHostDoFIFOOrderAndOnDrainOrdering(t *testing.T) {
	tr := &hostStubTransport{}
	rooms := NewRooms()
	rooms.EmptyTimeout = time.Hour
	room, _ := rooms.Create(4, false)
	var trace []string
	drained := make(chan []string, 1)
	var once sync.Once
	h := &Host{
		Transport: tr,
		Rooms:     rooms,
		Runner:    &Runner{},
		Step:      time.Millisecond,
		OnEvent: func(ev netplay.PeerEvent) {
			if ev.Kind == netplay.PeerJoined {
				_, _ = rooms.Join(room.ID(), ev.Peer)
				trace = append(trace, "event")
			}
		},
		Route: func(r *Room, _ netplay.Packet) *Room {
			trace = append(trace, "route")
			return r
		},
		OnDrain: func() {
			trace = append(trace, "onDrain")
			once.Do(func() {
				drained <- append([]string(nil), trace...)
			})
		},
	}

	tr.pushEvent(netplay.PeerJoined, 1)
	tr.pushPacket(1, []byte("pkt"))
	if err := h.Do(func() { trace = append(trace, "do1") }); err != nil {
		t.Fatal(err)
	}
	if err := h.Do(func() { trace = append(trace, "do2") }); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Run(ctx) }()

	got := <-drained
	want := []string{"event", "route", "do1", "do2", "onDrain"}
	if len(got) != len(want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order = %v, want %v", got, want)
		}
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Host.Run: %v", err)
	}
}

func TestHostDoQueueBoundsAndBudget(t *testing.T) {
	t.Run("capacity", func(t *testing.T) {
		h := &Host{QueueSize: 2}
		if err := h.Do(func() {}); err != nil {
			t.Fatal(err)
		}
		if err := h.Do(func() {}); err != nil {
			t.Fatal(err)
		}
		if err := h.Do(func() {}); !errors.Is(err, ErrHostQueueFull) {
			t.Fatalf("third Do = %v, want ErrHostQueueFull", err)
		}
		if err := h.Call(context.Background(), func() error { return nil }); !errors.Is(err, ErrHostQueueFull) {
			t.Fatalf("Call on full queue = %v, want ErrHostQueueFull", err)
		}
		if got := h.QueueLen(); got != 2 {
			t.Fatalf("QueueLen = %d, want 2", got)
		}
	})

	t.Run("budget", func(t *testing.T) {
		const total = hostWorkBudget + 25
		tr := &hostStubTransport{}
		rooms := NewRooms()
		var order []int
		perDrain := make(chan int, 4)
		h := &Host{
			Transport: tr,
			Rooms:     rooms,
			Runner:    &Runner{},
			Step:      time.Hour, // relies on wake re-signal after budget is hit
			OnDrain: func() {
				if len(order) > 0 {
					select {
					case perDrain <- len(order):
					default:
					}
				}
			},
		}
		for i := range total {
			if err := h.Do(func() { order = append(order, i) }); err != nil {
				t.Fatal(err)
			}
		}

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- h.Run(ctx) }()

		first := <-perDrain
		if first != hostWorkBudget {
			t.Fatalf("callbacks in first drain = %d, want %d", first, hostWorkBudget)
		}
		second := <-perDrain
		if second != total {
			t.Fatalf("callbacks after second drain = %d, want %d", second, total)
		}
		if err := h.Call(context.Background(), func() error {
			if len(order) != total {
				return errors.New("wrong count")
			}
			for i, v := range order {
				if v != i {
					return errors.New("out of FIFO order")
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}

		cancel()
		if err := <-done; err != nil {
			t.Fatalf("Host.Run: %v", err)
		}
	})
}

func TestHostDoReentrantFromCallbacks(t *testing.T) {
	tr := &hostStubTransport{}
	rooms := NewRooms()
	var steps []string
	allDone := make(chan struct{}, 1)
	var h *Host
	h = &Host{
		Transport: tr,
		Rooms:     rooms,
		Runner:    &Runner{},
		Step:      time.Millisecond,
		OnEvent: func(ev netplay.PeerEvent) {
			steps = append(steps, "onEvent")
			_ = h.Do(func() {
				steps = append(steps, "fromEvent")
				_ = h.Do(func() {
					steps = append(steps, "nestedDo")
					select {
					case allDone <- struct{}{}:
					default:
					}
				})
			})
		},
	}
	tr.pushEvent(netplay.PeerJoined, 1)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Run(ctx) }()

	select {
	case <-allDone:
	case <-time.After(3 * time.Second):
		t.Fatal("reentrant Do callbacks did not complete")
	}

	if err := h.Call(context.Background(), func() error {
		want := []string{"onEvent", "fromEvent", "nestedDo"}
		if len(steps) != len(want) {
			return errors.New("unexpected callback count")
		}
		for i := range want {
			if steps[i] != want[i] {
				return errors.New("unexpected callback order")
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Host.Run: %v", err)
	}
}

func TestHostCallReturnsResultAndHonorsContext(t *testing.T) {
	tr := &hostStubTransport{}
	rooms := NewRooms()
	h := &Host{Transport: tr, Rooms: rooms, Runner: &Runner{}, Step: time.Millisecond}

	// Already canceled context must return ctx.Err without running fn.
	canceled, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	var ranCanceled atomic.Bool
	if err := h.Call(canceled, func() error { ranCanceled.Store(true); return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("Call with canceled ctx = %v, want context.Canceled", err)
	}
	if ranCanceled.Load() {
		t.Fatal("Call ran fn despite already-canceled ctx")
	}

	// Context timing out before Host starts must return DeadlineExceeded and skip fn when Host later drains.
	timeoutCtx, cancelTimeout := context.WithTimeout(context.Background(), 15*time.Millisecond)
	defer cancelTimeout()
	var ranExpired atomic.Bool
	if err := h.Call(timeoutCtx, func() error { ranExpired.Store(true); return nil }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Call with expired ctx = %v, want context.DeadlineExceeded", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Run(ctx) }()

	wantErr := errors.New("denied")
	if err := h.Call(context.Background(), func() error { return wantErr }); !errors.Is(err, wantErr) {
		t.Fatalf("Call error = %v, want %v", err, wantErr)
	}
	if ranExpired.Load() {
		t.Fatal("expired Call callback still executed after its context ended")
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Host.Run: %v", err)
	}
}

// TestHostCallFromManyGoroutines relies on -race: callbacks and OnDrain mutate
// unguarded state, which is only safe because Host runs them all on one goroutine.
func TestHostCallFromManyGoroutines(t *testing.T) {
	const workers, calls = 8, 40
	var counter, drains int
	tr := &hostStubTransport{}
	rooms := NewRooms()
	h := &Host{
		Transport: tr,
		Rooms:     rooms,
		Runner:    &Runner{},
		QueueSize: 16,
		Step:      time.Millisecond,
		OnDrain:   func() { drains++ },
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Run(ctx) }()

	var posted atomic.Int64
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for range calls {
				if err := h.Call(context.Background(), func() error {
					counter++
					_ = drains
					return nil
				}); err != nil {
					t.Errorf("Call: %v", err)
					return
				}
				for {
					err := h.Do(func() {
						counter++
						_ = drains
					})
					if err == nil {
						posted.Add(1)
						break
					}
					if !errors.Is(err, ErrHostQueueFull) {
						t.Errorf("Do: %v", err)
						return
					}
					time.Sleep(time.Millisecond)
				}
			}
		})
	}
	wg.Wait()

	var seen int
	if err := h.Call(context.Background(), func() error { seen = counter; return nil }); err != nil {
		t.Fatal(err)
	}
	if want := workers*calls + int(posted.Load()); seen != want {
		t.Fatalf("counter = %d, want %d", seen, want)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Host.Run: %v", err)
	}
}

func TestHostStopReleasesPendingCallAndRejectsWorkNoDeadlock(t *testing.T) {
	tr := &hostStubTransport{}
	rooms := NewRooms()
	rooms.EmptyTimeout = time.Hour
	room, _ := rooms.Create(2, false)
	_, _ = rooms.Join(room.ID(), 1)
	_ = room.Start()

	var h *Host
	onStopErr := make(chan error, 1)
	matchStarted := make(chan struct{})
	var startOnce sync.Once
	h = &Host{
		Transport: tr,
		Rooms:     rooms,
		Runner:    &Runner{},
		Step:      time.Millisecond,
		NewMatch: func(*Room) *Match {
			return &Match{
				Rate: 200,
				Update: func(time.Duration) {
					startOnce.Do(func() { close(matchStarted) })
				},
				// Calling Host.Call from match OnStop during Host shutdown must
				// unblock with ErrHostStopped instead of deadlocking Runner.Run.
				OnStop: func() {
					onStopErr <- h.Call(context.Background(), func() error { return nil })
				},
			}
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Run(ctx) }()

	select {
	case <-matchStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("match never started")
	}

	// Block the Host loop briefly inside a Do callback, queue another Call behind
	// it, then cancel ctx and unblock the first callback: the queued Call and the
	// match's OnStop Call must both unblock cleanly with ErrHostStopped.
	inCallback := make(chan struct{})
	release := make(chan struct{})
	if err := h.Do(func() {
		close(inCallback)
		<-release
	}); err != nil {
		t.Fatal(err)
	}
	<-inCallback

	pendingErr := make(chan error, 1)
	go func() {
		pendingErr <- h.Call(context.Background(), func() error { return nil })
	}()
	waitFor(t, func() bool { return h.QueueLen() == 1 }, "pending Call never queued")

	cancel()
	close(release)

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Host.Run: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Host.Run deadlocked during shutdown")
	}

	if err := <-pendingErr; !errors.Is(err, ErrHostStopped) {
		t.Fatalf("pending Call = %v, want ErrHostStopped", err)
	}
	if err := <-onStopErr; !errors.Is(err, ErrHostStopped) {
		t.Fatalf("match OnStop Call = %v, want ErrHostStopped", err)
	}
	if got := h.QueueLen(); got != 0 {
		t.Fatalf("QueueLen after stop = %d, want 0", got)
	}
	if err := h.Do(func() {}); !errors.Is(err, ErrHostStopped) {
		t.Fatalf("Do after stop = %v, want ErrHostStopped", err)
	}
	if err := h.Call(context.Background(), func() error { return nil }); !errors.Is(err, ErrHostStopped) {
		t.Fatalf("Call after stop = %v, want ErrHostStopped", err)
	}
}

func TestHostNilAndConcurrentRunSafety(t *testing.T) {
	var nilHost *Host
	if err := nilHost.Do(func() {}); !errors.Is(err, ErrHostStopped) {
		t.Fatalf("nil Host.Do = %v, want ErrHostStopped", err)
	}
	if err := nilHost.Call(context.Background(), func() error { return nil }); !errors.Is(err, ErrHostStopped) {
		t.Fatalf("nil Host.Call = %v, want ErrHostStopped", err)
	}
	if got := nilHost.QueueLen(); got != 0 {
		t.Fatalf("nil Host.QueueLen = %d, want 0", got)
	}
	if got := nilHost.LastDrain(); !got.IsZero() {
		t.Fatalf("nil Host.LastDrain = %v, want zero", got)
	}
	if nilHost.Alive(time.Second) {
		t.Fatal("nil Host.Alive = true, want false")
	}

	h := &Host{Transport: &hostStubTransport{}, Rooms: NewRooms(), Runner: &Runner{}, Step: time.Millisecond}
	if err := h.Do(nil); !errors.Is(err, ErrHostStopped) {
		t.Fatalf("Host.Do(nil) = %v, want ErrHostStopped", err)
	}
	if err := h.Call(context.Background(), nil); !errors.Is(err, ErrHostStopped) {
		t.Fatalf("Host.Call(nil) = %v, want ErrHostStopped", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Run(ctx) }()
	waitFor(t, func() bool { return !h.LastDrain().IsZero() }, "host never drained")

	if err := h.Run(ctx); err == nil {
		t.Fatal("second concurrent Host.Run succeeded, want error")
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Host.Run: %v", err)
	}
}

func TestHostLastDrainAndAliveDetectStalledLoop(t *testing.T) {
	var clockMu sync.Mutex
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	h := &Host{
		Transport: &hostStubTransport{},
		Rooms:     NewRooms(),
		Runner:    &Runner{},
		Step:      time.Millisecond,
		Now:       getNow,
	}

	if !h.LastDrain().IsZero() {
		t.Fatalf("LastDrain before Run = %v, want zero", h.LastDrain())
	}
	if h.Alive(time.Second) {
		t.Fatal("Alive before Run = true, want false")
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Run(ctx) }()

	waitFor(t, func() bool { return !h.LastDrain().IsZero() }, "host never recorded a drain")
	if !h.Alive(time.Second) {
		t.Fatal("Alive while healthy = false, want true")
	}

	// Stall the Host loop inside a Do callback and advance the clock past maxAge.
	stalled := make(chan struct{})
	release := make(chan struct{})
	if err := h.Do(func() {
		close(stalled)
		<-release
	}); err != nil {
		t.Fatal(err)
	}
	<-stalled

	preStall := h.LastDrain()
	advance(2 * time.Second)
	if got := h.LastDrain(); !got.Equal(preStall) {
		t.Fatalf("LastDrain changed while stalled: %v vs %v", got, preStall)
	}
	if h.Alive(time.Second) {
		t.Fatal("Alive while stalled past 1s = true, want false")
	}
	// Default maxAge (5s) is not exceeded at 2s, then trips past 5s.
	if !h.Alive(0) {
		t.Fatal("Alive(0) at 2s stall = false, want true (default 5s)")
	}
	advance(4 * time.Second)
	if h.Alive(0) {
		t.Fatal("Alive(0) at 6s stall = true, want false")
	}

	// Unblock the stall and confirm liveness recovers.
	close(release)
	waitFor(t, func() bool { return h.LastDrain().After(preStall) }, "LastDrain never recovered after stall cleared")
	if !h.Alive(time.Second) {
		t.Fatal("Alive after stall cleared = false, want true")
	}

	// Once Host.Run stops, Alive must immediately report false even though LastDrain is fresh.
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Host.Run: %v", err)
	}
	if h.Alive(time.Hour) {
		t.Fatal("Alive after Run stopped = true, want false")
	}
}

func TestHostDoAndLivenessStayResponsiveDuringSlowNewMatchAndShutdown(t *testing.T) {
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

	var h *Host
	entered := make(chan struct{})
	callDuringShutdown := make(chan struct{})
	buildCallErr := make(chan error, 1)
	h = &Host{
		Transport: tr,
		Rooms:     rooms,
		Runner:    &Runner{},
		Step:      time.Millisecond,
		NewMatch: func(*Room) *Match {
			close(entered)
			<-callDuringShutdown
			buildCallErr <- h.Call(context.Background(), func() error { return nil })
			return &Match{Rate: 200, Update: func(time.Duration) {}}
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Run(ctx) }()

	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("NewMatch never started")
	}

	// While NewMatch is blocked off the Host goroutine, Do/Call and liveness must stay responsive.
	if err := h.Call(context.Background(), func() error { return nil }); err != nil {
		t.Fatalf("Host.Call while NewMatch blocked: %v", err)
	}
	if !h.Alive(time.Second) {
		t.Fatal("Host.Alive = false while slow NewMatch is running off-goroutine")
	}

	// Cancel Host.Run while NewMatch is still in flight, then have NewMatch invoke Host.Call:
	// stopQueue must unblock it with ErrHostStopped so Host.Run's buildWg.Wait does not deadlock.
	cancel()
	waitFor(t, func() bool { return !h.Alive(time.Hour) }, "Host.Alive stayed true after cancel")
	close(callDuringShutdown)

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Host.Run: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Host.Run deadlocked waiting for NewMatch calling Host.Call during shutdown")
	}
	if err := <-buildCallErr; !errors.Is(err, ErrHostStopped) {
		t.Fatalf("NewMatch Host.Call during shutdown = %v, want ErrHostStopped", err)
	}
}
