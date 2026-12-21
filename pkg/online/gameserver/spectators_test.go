package gameserver_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestSpectatorsDoNotConsumePlayerCapacity(t *testing.T) {
	rs := gameserver.NewRooms()
	rs.SetCapacity(gameserver.Capacity{MaxMembers: 2, MaxSpectators: 3}, nil)

	room, err := rs.CreateWith(0, gameserver.RoomOptions{
		Capacity:          2,
		SpectatorCapacity: 2,
		Name:              "arena",
	})
	if err != nil {
		t.Fatal(err)
	}
	if room.Capacity() != 2 || room.SpectatorCapacity() != 2 {
		t.Fatalf("capacities = (%d, %d), want (2, 2)", room.Capacity(), room.SpectatorCapacity())
	}

	// Fill all player seats.
	if _, err := rs.Join(room.ID(), 1); err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(room.ID(), 2); err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(room.ID(), 3); !errors.Is(err, gameserver.ErrRoomFull) {
		t.Fatalf("3rd player join = %v, want ErrRoomFull", err)
	}

	// Spectators still join even when player capacity and MaxMembers are full.
	if _, err := rs.JoinSpectator(room.ID(), 10); err != nil {
		t.Fatalf("spectator 10 join: %v", err)
	}
	if _, err := rs.JoinSpectator(room.ID(), 11); err != nil {
		t.Fatalf("spectator 11 join: %v", err)
	}
	// Idempotent rejoin of an existing spectator succeeds.
	if _, err := rs.JoinSpectator(room.ID(), 10); err != nil {
		t.Fatalf("spectator 10 rejoin: %v", err)
	}
	if _, err := rs.JoinSpectator(room.ID(), 12); !errors.Is(err, gameserver.ErrSpectatorsFull) {
		t.Fatalf("3rd spectator join = %v, want ErrSpectatorsFull", err)
	}

	if got := rs.MemberCount(); got != 2 {
		t.Fatalf("MemberCount = %d, want 2", got)
	}
	if got := rs.SpectatorCount(); got != 2 {
		t.Fatalf("Rooms.SpectatorCount = %d, want 2", got)
	}
	if got := room.SpectatorCount(); got != 2 {
		t.Fatalf("Room.SpectatorCount = %d, want 2", got)
	}
	if !slices.Equal(room.Spectators(), []netplay.PeerID{10, 11}) {
		t.Fatalf("Spectators = %v, want [10 11]", room.Spectators())
	}
	if !room.IsSpectator(10) || room.IsSpectator(1) {
		t.Fatalf("IsSpectator mismatch: spec10=%v player1=%v", room.IsSpectator(10), room.IsSpectator(1))
	}
	if _, ok := rs.RoomOf(10); ok {
		t.Fatal("RoomOf must not return a room for a read-only spectator")
	}
	if sr, ok := rs.SpectatorRoomOf(10); !ok || sr.ID() != room.ID() {
		t.Fatalf("SpectatorRoomOf(10) = (%v, %v), want room %d", sr, ok, room.ID())
	}

	// List surfaces both counts cleanly.
	info := rs.List()[0]
	if info.Members != 2 || info.Spectators != 2 || info.SpectatorCapacity != 2 {
		t.Fatalf("RoomInfo = %+v", info)
	}
}

func TestSpectatorReadOnlyGateAndLobbyProtection(t *testing.T) {
	rs := gameserver.NewRooms()
	room, err := rs.CreateWith(0, gameserver.RoomOptions{
		Capacity:          2,
		SpectatorCapacity: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(room.ID(), 1); err != nil {
		t.Fatal(err)
	}
	if _, err := rs.JoinSpectator(room.ID(), 100); err != nil {
		t.Fatal(err)
	}

	// Spectators cannot ready up, change settings, or start the match.
	if err := room.SetReady(100, true); !errors.Is(err, gameserver.ErrNotInRoom) {
		t.Fatalf("spectator SetReady = %v, want ErrNotInRoom", err)
	}
	if err := room.SetSetting(100, "map", "dm1"); !errors.Is(err, gameserver.ErrNotHost) {
		t.Fatalf("spectator SetSetting = %v, want ErrNotHost", err)
	}
	if err := room.StartBy(100); !errors.Is(err, gameserver.ErrNotHost) {
		t.Fatalf("spectator StartBy = %v, want ErrNotHost", err)
	}

	// Spectators cannot inject gameplay packets into Room.Deliver.
	for i := range 10 {
		pkt := netplay.Packet{From: 100, Channel: netplay.ChannelReliableOrdered, Seq: uint32(i), Payload: []byte("cheat")}
		if err := room.Deliver(100, pkt); !errors.Is(err, gameserver.ErrSpectatorReadOnly) {
			t.Fatalf("spectator Deliver = %v, want ErrSpectatorReadOnly", err)
		}
	}
	if got := room.SpectatorDroppedPackets(); got != 10 {
		t.Fatalf("SpectatorDroppedPackets = %d, want 10", got)
	}
	// Player inbox remains completely clean and unaffected.
	if err := room.Deliver(1, netplay.Packet{From: 1, Channel: netplay.ChannelReliableOrdered, Payload: []byte("move")}); err != nil {
		t.Fatalf("player Deliver = %v", err)
	}
	var drained []netplay.PeerID
	room.Drain(16, func(p netplay.Packet) {
		drained = append(drained, p.From)
	})
	if !slices.Equal(drained, []netplay.PeerID{1}) {
		t.Fatalf("drained senders = %v, want [1]", drained)
	}
	if _, ok := room.Recv(100); ok {
		t.Fatal("Recv returned packet for spectator")
	}

	// Active player cannot join as spectator in the same room.
	if _, err := rs.JoinSpectator(room.ID(), 1); !errors.Is(err, gameserver.ErrAlreadyMember) {
		t.Fatalf("player JoinSpectator = %v, want ErrAlreadyMember", err)
	}

	// Spectator promoting to player releases its spectator slot cleanly.
	if _, err := rs.Join(room.ID(), 100); err != nil {
		t.Fatalf("spectator promotion Join = %v", err)
	}
	if room.IsSpectator(100) || room.SpectatorCount() != 0 || rs.SpectatorCount() != 0 {
		t.Fatalf("spectator slot not released on promotion: isSpec=%v count=%d total=%d",
			room.IsSpectator(100), room.SpectatorCount(), rs.SpectatorCount())
	}
	if err := room.Deliver(100, netplay.Packet{From: 100, Payload: []byte("ok")}); err != nil {
		t.Fatalf("promoted player Deliver = %v", err)
	}
}

func TestSpectatorAuthLeaveCloseAndExpiryCleanup(t *testing.T) {
	now := time.Unix(100, 0)
	rs := gameserver.NewRooms()
	rs.Now = func() time.Time { return now }
	rs.EmptyTimeout = 10 * time.Second
	rs.Snapshot = func(r *gameserver.Room) []byte { return []byte("live-snap") }

	// Default room without SpectatorCapacity refuses spectators.
	noSpec, err := rs.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.JoinSpectator(noSpec.ID(), 50); !errors.Is(err, gameserver.ErrSpectatorsFull) {
		t.Fatalf("zero SpectatorCapacity join = %v, want ErrSpectatorsFull", err)
	}

	// Password-protected private room checks password and code.
	priv, err := rs.CreateWith(0, gameserver.RoomOptions{
		Capacity:          2,
		SpectatorCapacity: 4,
		Private:           true,
		Password:          "secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.JoinSpectator(priv.ID(), 50); !errors.Is(err, gameserver.ErrPasswordRequired) {
		t.Fatalf("unauthenticated JoinSpectator = %v, want ErrPasswordRequired", err)
	}
	if _, err := rs.JoinSpectatorCode(priv.Code(), 50); !errors.Is(err, gameserver.ErrPasswordRequired) {
		t.Fatalf("unauthenticated JoinSpectatorCode = %v, want ErrPasswordRequired", err)
	}
	if _, err := rs.JoinSpectatorPassword(priv.ID(), 50, "wrong"); !errors.Is(err, gameserver.ErrWrongPassword) {
		t.Fatalf("wrong password JoinSpectatorPassword = %v, want ErrWrongPassword", err)
	}
	if _, err := rs.JoinPassword(priv.ID(), 1, "secret"); err != nil {
		t.Fatal(err)
	}
	if err := priv.Start(); err != nil {
		t.Fatal(err)
	}
	j, err := rs.JoinSpectatorPassword(priv.ID(), 50, "secret")
	if err != nil {
		t.Fatalf("JoinSpectatorPassword = %v", err)
	}
	if string(j.Snapshot) != "live-snap" {
		t.Fatalf("running room spectator snapshot = %q, want live-snap", j.Snapshot)
	}

	// LeaveSpectator removes only spectators, not players.
	if rs.LeaveSpectator(priv.ID(), 1) {
		t.Fatal("LeaveSpectator removed a player")
	}
	if !rs.LeaveSpectator(priv.ID(), 50) {
		t.Fatal("LeaveSpectator did not remove spectator 50")
	}

	// Unified Leave removes spectators too.
	if _, err := rs.JoinSpectatorPassword(priv.ID(), 51, "secret"); err != nil {
		t.Fatal(err)
	}
	if !rs.Leave(priv.ID(), 51) {
		t.Fatal("unified Leave did not remove spectator 51")
	}

	// Close cleans up all spectators and global count.
	if _, err := rs.JoinSpectatorPassword(priv.ID(), 52, "secret"); err != nil {
		t.Fatal(err)
	}
	rs.Close(priv.ID(), gameserver.LeaveKicked)
	if rs.SpectatorCount() != 0 {
		t.Fatalf("SpectatorCount after Close = %d, want 0", rs.SpectatorCount())
	}
	if _, ok := rs.SpectatorRoomOf(52); ok {
		t.Fatal("SpectatorRoomOf still seated after Close")
	}

	// EmptyTimeout Tick cleans up spectators left behind after last player leaves.
	expRoom, err := rs.CreateWith(0, gameserver.RoomOptions{Capacity: 2, SpectatorCapacity: 2})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(expRoom.ID(), 2); err != nil {
		t.Fatal(err)
	}
	if _, err := rs.JoinSpectator(expRoom.ID(), 60); err != nil {
		t.Fatal(err)
	}
	rs.Leave(expRoom.ID(), 2)
	now = now.Add(15 * time.Second)
	closed := rs.Tick()
	if !slices.Contains(closed, expRoom.ID()) {
		t.Fatalf("Tick closed = %v, want %d", closed, expRoom.ID())
	}
	if rs.SpectatorCount() != 0 {
		t.Fatalf("SpectatorCount after Tick close = %d, want 0", rs.SpectatorCount())
	}

	// Private room without password admits spectators via JoinSpectatorCode and rejects Deliver after End.
	codeRoom, err := rs.CreateWith(0, gameserver.RoomOptions{Capacity: 2, SpectatorCapacity: 2, Private: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.JoinSpectatorCode(codeRoom.Code(), 70); err != nil {
		t.Fatalf("JoinSpectatorCode = %v", err)
	}
	codeRoom.End()
	if err := codeRoom.Deliver(70, netplay.Packet{From: 70}); !errors.Is(err, gameserver.ErrRoomEnded) {
		t.Fatalf("Deliver on ended room = %v, want ErrRoomEnded", err)
	}
	if _, err := rs.JoinSpectatorCode(codeRoom.Code(), 71); !errors.Is(err, gameserver.ErrRoomEnded) {
		t.Fatalf("JoinSpectatorCode on ended room = %v, want ErrRoomEnded", err)
	}
}

func TestSpectatorHostCleanupAndGuardDisconnect(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	serverTx := hub.AddPeer(1)
	playerTx := hub.AddPeer(2)
	specTx := hub.AddPeer(3)

	rs := gameserver.NewRooms()
	room, err := rs.CreateWith(0, gameserver.RoomOptions{Capacity: 2, SpectatorCapacity: 2})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(room.ID(), 2); err != nil {
		t.Fatal(err)
	}
	if _, err := rs.JoinSpectator(room.ID(), 3); err != nil {
		t.Fatal(err)
	}

	// BroadcastSpectators reaches only spectators.
	if failed := room.BroadcastSpectators(serverTx, netplay.ChannelUnreliable, []byte("spec-only")); len(failed) != 0 {
		t.Fatalf("BroadcastSpectators failed = %v", failed)
	}
	hub.Advance(0)
	pkt, ok := specTx.Recv()
	if !ok || string(pkt.Payload) != "spec-only" {
		t.Fatalf("spectator recv = (%+v, %v), want spec-only", pkt, ok)
	}
	if _, ok := playerTx.Recv(); ok {
		t.Fatal("player received BroadcastSpectators packet")
	}

	// Run Host with a strict Guard: spectator flooding is disconnected and cleaned up from the room.
	guard := gameserver.NewGuard(gameserver.Limits{PacketsPerSecond: 1, BurstPackets: 1}, gameserver.LimitDisconnect)
	runner := &gameserver.Runner{}
	host := &gameserver.Host{
		Transport: &loopbackHostTransport{LoopbackTransport: serverTx, hub: hub},
		Guard:     guard,
		Rooms:     rs,
		Runner:    runner,
		Step:      2 * time.Millisecond,
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- host.Run(ctx) }()

	// Spectator floods packets; none reach the room inbox and Guard kicks + leaves the spectator.
	for range 5 {
		_ = specTx.Send(1, netplay.ChannelUnreliable, []byte("spam"))
	}
	hub.Advance(0)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) && room.IsSpectator(3) {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done

	if room.IsSpectator(3) {
		t.Fatal("flooding spectator was not cleaned up by Host")
	}
	if _, ok := room.Recv(3); ok {
		t.Fatal("spectator packet leaked into room inbox")
	}
}

type loopbackHostTransport struct {
	*netplay.LoopbackTransport
	hub    *netplay.LoopbackHub
	mu     sync.Mutex
	events []netplay.PeerEvent
}

func (t *loopbackHostTransport) NextEvent() (netplay.PeerEvent, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.events) == 0 {
		return netplay.PeerEvent{}, false
	}
	ev := t.events[0]
	t.events = t.events[1:]
	return ev, true
}

func (t *loopbackHostTransport) Kick(peer netplay.PeerID, _ string) error {
	t.mu.Lock()
	t.events = append(t.events, netplay.PeerEvent{Kind: netplay.PeerLeft, Peer: peer})
	t.mu.Unlock()
	return nil
}

func TestSpectatorsConcurrentRaceSafe(t *testing.T) {
	rs := gameserver.NewRooms()
	room, err := rs.CreateWith(0, gameserver.RoomOptions{Capacity: 8, SpectatorCapacity: 16})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(room.ID(), 1); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(peer netplay.PeerID) {
			defer wg.Done()
			for range 100 {
				_, _ = rs.JoinSpectator(room.ID(), peer)
				_ = room.Deliver(peer, netplay.Packet{From: peer, Payload: []byte("blocked")})
				_ = room.Spectators()
				_ = room.IsSpectator(peer)
				rs.LeaveSpectator(room.ID(), peer)
			}
		}(netplay.PeerID(100 + g))
	}
	wg.Wait()
	if room.SpectatorCount() != 0 || rs.SpectatorCount() != 0 {
		t.Fatalf("leaked spectators: room=%d total=%d", room.SpectatorCount(), rs.SpectatorCount())
	}
}

func TestSpectatorNamedCreatorStrippedOfHostPrivileges(t *testing.T) {
	rs := gameserver.NewRooms()
	const creator netplay.PeerID = 42
	room, err := rs.CreateWith(creator, gameserver.RoomOptions{
		Capacity:          2,
		SpectatorCapacity: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if room.Host() != creator {
		t.Fatalf("initial Host() = %d, want %d", room.Host(), creator)
	}
	if _, err := rs.Join(room.ID(), 1); err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(room.ID(), 2); err != nil {
		t.Fatal(err)
	}
	if err := room.SetReady(1, true); err != nil {
		t.Fatal(err)
	}
	if err := room.SetReady(2, true); err != nil {
		t.Fatal(err)
	}
	_ = rs.LobbyEvents()

	// Named creator joining as a spectator must lose host privileges immediately.
	if _, err := rs.JoinSpectator(room.ID(), creator); err != nil {
		t.Fatalf("creator JoinSpectator = %v", err)
	}
	if room.Host() == creator {
		t.Fatalf("spectator %d still reported as Host()", creator)
	}
	if room.Host() != 1 {
		t.Fatalf("Host() after creator spectated = %d, want oldest player 1", room.Host())
	}
	if err := room.SetSetting(creator, "mode", "hacked"); !errors.Is(err, gameserver.ErrNotHost) {
		t.Fatalf("spectator creator SetSetting = %v, want ErrNotHost", err)
	}
	if err := room.StartBy(creator); !errors.Is(err, gameserver.ErrNotHost) {
		t.Fatalf("spectator creator StartBy = %v, want ErrNotHost", err)
	}
	events := rs.LobbyEvents()
	foundHostChange := false
	for _, ev := range events {
		if ev.Kind == gameserver.LobbyHostChanged && ev.Room == room.ID() && ev.Host == 1 {
			foundHostChange = true
		}
	}
	if !foundHostChange {
		t.Fatalf("expected LobbyHostChanged to player 1, got %+v", events)
	}

	// Leaving spectator must not restore creator as host.
	if !rs.LeaveSpectator(room.ID(), creator) {
		t.Fatal("LeaveSpectator(creator) = false")
	}
	if room.Host() != 1 {
		t.Fatalf("Host() after LeaveSpectator = %d, want 1", room.Host())
	}
}
