package arena

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestProtocolRoundTrip(t *testing.T) {
	joinBytes := EncodeJoin(JoinRequest{Room: "alpha"})
	join, err := DecodeJoin(joinBytes)
	if err != nil || join.Room != "alpha" {
		t.Fatalf("DecodeJoin = %+v, %v; want alpha", join, err)
	}
	if _, err := DecodeJoin([]byte{MsgJoin, 99}); err == nil {
		t.Fatal("DecodeJoin accepted truncated payload")
	}

	inBytes := EncodeInput(Input{Seq: 42, MoveX: 5, MoveY: -9})
	in, err := DecodeInput(inBytes)
	if err != nil || in.Seq != 42 || in.MoveX != 1 || in.MoveY != -1 {
		t.Fatalf("DecodeInput = %+v, %v; want Seq=42 MoveX=1 MoveY=-1", in, err)
	}

	wBytes := EncodeWelcome(Welcome{RoomID: 7, PeerID: 13})
	w, err := DecodeWelcome(wBytes)
	if err != nil || w.RoomID != 7 || w.PeerID != 13 {
		t.Fatalf("DecodeWelcome = %+v, %v", w, err)
	}

	orig := Snapshot{
		RoomID: 3,
		Tick:   99,
		OrbX:   123.5,
		OrbY:   234.25,
		Players: []PlayerState{
			{Peer: 2, X: 10, Y: 20, Score: 4},
			{Peer: 5, X: 300, Y: 150, Score: 1},
		},
	}
	got, err := DecodeSnapshot(EncodeSnapshot(orig))
	if err != nil {
		t.Fatalf("DecodeSnapshot: %v", err)
	}
	if got.RoomID != orig.RoomID || got.Tick != orig.Tick || got.OrbX != orig.OrbX || got.OrbY != orig.OrbY || len(got.Players) != 2 {
		t.Fatalf("DecodeSnapshot = %+v, want %+v", got, orig)
	}
	if got.Players[0] != orig.Players[0] || got.Players[1] != orig.Players[1] {
		t.Fatalf("players = %+v, want %+v", got.Players, orig.Players)
	}
}

func TestLoopbackHostRoomsMovementIsolationGuardAndIdleStop(t *testing.T) {
	lb := NewLoopbackServerTransport(netplay.LoopbackConfig{})
	guard := &gameserver.Guard{
		Policy: gameserver.LimitDisconnect,
		Limits: gameserver.Limits{
			PacketsPerSecond: 1000,
			BytesPerSecond:   65536,
			MaxMessageSize:   64,
		},
	}
	srv := NewServer(lb, ServerConfig{
		RoomCapacity: 4,
		TickRate:     120,
		IdleTimeout:  25 * time.Millisecond,
		EmptyTimeout: time.Hour,
		HostStep:     2 * time.Millisecond,
		Guard:        guard,
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Server.Run: %v", err)
		}
	}()

	c1 := NewClient(lb.Dial(), lb.LocalID(), "alpha")
	c2 := NewClient(lb.Dial(), lb.LocalID(), "alpha")
	c3 := NewClient(lb.Dial(), lb.LocalID(), "beta")
	clients := []*Client{c1, c2, c3}

	// Wait until all three clients join their rooms and receive snapshots.
	waitCondition(t, 3*time.Second, func() bool {
		for _, c := range clients {
			_ = c.Step(0, 0)
		}
		s1, ok1 := c1.Snapshot()
		s2, ok2 := c2.Snapshot()
		s3, ok3 := c3.Snapshot()
		return ok1 && ok2 && ok3 &&
			c1.RoomID() != 0 && c1.RoomID() == c2.RoomID() &&
			c3.RoomID() != 0 && c3.RoomID() != c1.RoomID() &&
			len(s1.Players) == 2 && len(s2.Players) == 2 && len(s3.Players) == 1
	}, "clients did not seat into two isolated rooms")

	if got := srv.StartedMatches(); got != 2 {
		t.Fatalf("StartedMatches = %d, want 2", got)
	}

	// Drive c1 toward the orb and verify both c1 and c2 observe c1 scoring while c3 stays isolated.
	startSnap, _ := c1.Snapshot()
	startP1, ok := findPlayer(startSnap, c1.PeerID())
	if !ok {
		t.Fatalf("peer %d missing from initial snapshot %+v", c1.PeerID(), startSnap)
	}

	waitCondition(t, 4*time.Second, func() bool {
		mx, my := steerTowardOrb(c1)
		_ = c1.Step(mx, my)
		_ = c2.Step(0, 0)
		_ = c3.Step(1, 0)

		s1, ok1 := c1.Snapshot()
		s2, ok2 := c2.Snapshot()
		s3, ok3 := c3.Snapshot()
		if !ok1 || !ok2 || !ok3 {
			return false
		}
		// Room isolation invariant: beta never sees alpha's peers and vice versa.
		if _, leaked := findPlayer(s3, c1.PeerID()); leaked {
			t.Fatalf("room beta snapshot leaked peer %d from room alpha", c1.PeerID())
		}
		if _, leaked := findPlayer(s1, c3.PeerID()); leaked {
			t.Fatalf("room alpha snapshot leaked peer %d from room beta", c3.PeerID())
		}
		p1In1, has1 := findPlayer(s1, c1.PeerID())
		p1In2, has2 := findPlayer(s2, c1.PeerID())
		return has1 && has2 && p1In1.Score >= 1 && p1In2.Score >= 1 && (p1In1.X != startP1.X || p1In1.Y != startP1.Y)
	}, "c1 did not move and score an orb synced to c2")

	// Guard kick: c3 sends an oversized packet (> 64 bytes), so Host kicks it and empties room beta.
	oversized := make([]byte, 128)
	oversized[0] = MsgInput
	if err := c3.SendRaw(netplay.ChannelReliableOrdered, oversized); err != nil {
		t.Fatalf("SendRaw: %v", err)
	}
	waitCondition(t, 3*time.Second, func() bool {
		_, kicked := lb.KickReason(c3.PeerID())
		return kicked
	}, "guard did not kick oversized packet sender")

	// Empty room beta stops after IdleTimeout while room alpha continues running.
	waitCondition(t, 3*time.Second, func() bool {
		_ = c1.Step(0, 0)
		_ = c2.Step(0, 0)
		return srv.StoppedMatches() == 1
	}, "idle room beta match did not stop after guard kick emptied it")

	tickBefore := uint32(0)
	if s1, ok := c1.Snapshot(); ok {
		tickBefore = s1.Tick
	}
	waitCondition(t, 2*time.Second, func() bool {
		_ = c1.Step(0, 0)
		_ = c2.Step(0, 0)
		s1, ok := c1.Snapshot()
		return ok && s1.Tick > tickBefore+2
	}, "room alpha stopped ticking when room beta ended")

	// Disconnect alpha's peers and verify its match stops cleanly as well.
	lb.Disconnect(c1.PeerID())
	lb.Disconnect(c2.PeerID())
	waitCondition(t, 3*time.Second, func() bool {
		return srv.StoppedMatches() == 2
	}, "room alpha match did not stop after all peers left")
}

func TestRejoiningIdleStoppedRoomRestartsMatch(t *testing.T) {
	lb := NewLoopbackServerTransport(netplay.LoopbackConfig{})
	srv := NewServer(lb, ServerConfig{
		RoomCapacity: 4,
		TickRate:     120,
		IdleTimeout:  20 * time.Millisecond,
		EmptyTimeout: time.Hour,
		HostStep:     2 * time.Millisecond,
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Server.Run: %v", err)
		}
	}()

	c1 := NewClient(lb.Dial(), lb.LocalID(), "alpha")
	waitCondition(t, 3*time.Second, func() bool {
		_ = c1.Step(0, 0)
		snap, ok := c1.Snapshot()
		return ok && c1.RoomID() != 0 && len(snap.Players) == 1
	}, "first client did not receive snapshot in room alpha")
	firstRoomID := c1.RoomID()

	lb.Disconnect(c1.PeerID())
	waitCondition(t, 3*time.Second, func() bool {
		return srv.StoppedMatches() == 1
	}, "room alpha match did not idle-stop after c1 left")

	// A new player re-joining the still-open idle-stopped room must advance its epoch and start a fresh match.
	c2 := NewClient(lb.Dial(), lb.LocalID(), "alpha")
	waitCondition(t, 3*time.Second, func() bool {
		_ = c2.Step(1, 0)
		snap, ok := c2.Snapshot()
		if !ok || c2.RoomID() != firstRoomID || len(snap.Players) != 1 {
			return false
		}
		spawnX, _ := spawnPosition(c2.PeerID())
		return snap.Players[0].X > spawnX
	}, "re-joining idle-stopped room alpha did not restart its match")

	if got := srv.StartedMatches(); got != 2 {
		t.Fatalf("StartedMatches = %d, want 2", got)
	}
}

func TestTaggedRoomOverflowPreservesSeatedMembers(t *testing.T) {
	lb := NewLoopbackServerTransport(netplay.LoopbackConfig{})
	srv := NewServer(lb, ServerConfig{
		RoomCapacity: 2,
		TickRate:     120,
		IdleTimeout:  time.Minute,
		EmptyTimeout: time.Hour,
		HostStep:     2 * time.Millisecond,
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Server.Run: %v", err)
		}
	}()

	c1 := NewClient(lb.Dial(), lb.LocalID(), "alpha")
	c2 := NewClient(lb.Dial(), lb.LocalID(), "alpha")
	waitCondition(t, 3*time.Second, func() bool {
		_ = c1.Step(0, 0)
		_ = c2.Step(0, 0)
		s1, ok1 := c1.Snapshot()
		s2, ok2 := c2.Snapshot()
		return ok1 && ok2 && c1.RoomID() != 0 && c1.RoomID() == c2.RoomID() && len(s1.Players) == 2 && len(s2.Players) == 2
	}, "first two clients did not fill room alpha")
	firstRoom := c1.RoomID()

	// Third client overflows "alpha" into a second room.
	c3 := NewClient(lb.Dial(), lb.LocalID(), "alpha")
	waitCondition(t, 3*time.Second, func() bool {
		_ = c1.Step(0, 0)
		_ = c2.Step(0, 0)
		_ = c3.Step(0, 0)
		s3, ok3 := c3.Snapshot()
		return ok3 && c3.RoomID() != 0 && c3.RoomID() != firstRoom && len(s3.Players) == 1
	}, "third client did not overflow into a second room")

	// Simulate a duplicate MsgJoin (such as a UDP retry) from c1: it must stay in firstRoom rather than being moved.
	if err := c1.SendRaw(netplay.ChannelUnreliable, EncodeJoin(JoinRequest{Room: "alpha"})); err != nil {
		t.Fatalf("SendRaw duplicate join: %v", err)
	}
	tickBefore := uint32(0)
	if s1, ok := c1.Snapshot(); ok {
		tickBefore = s1.Tick
	}
	waitCondition(t, 3*time.Second, func() bool {
		_ = c1.Step(0, 0)
		_ = c2.Step(0, 0)
		_ = c3.Step(0, 0)
		s1, ok1 := c1.Snapshot()
		return ok1 && s1.Tick > tickBefore+5
	}, "c1 stopped receiving snapshots after duplicate join")

	if c1.RoomID() != firstRoom {
		t.Fatalf("c1 moved from room %d to %d after duplicate MsgJoin", firstRoom, c1.RoomID())
	}
	s1, _ := c1.Snapshot()
	if len(s1.Players) != 2 {
		t.Fatalf("first room players = %d, want 2", len(s1.Players))
	}
}

func steerTowardOrb(c *Client) (int8, int8) {
	snap, ok := c.Snapshot()
	if !ok {
		return 0, 0
	}
	me, ok := findPlayer(snap, c.PeerID())
	if !ok {
		return 0, 0
	}
	var mx, my int8
	if snap.OrbX > me.X+4 {
		mx = 1
	} else if snap.OrbX < me.X-4 {
		mx = -1
	}
	if snap.OrbY > me.Y+4 {
		my = 1
	} else if snap.OrbY < me.Y-4 {
		my = -1
	}
	return mx, my
}

func findPlayer(snap Snapshot, peer netplay.PeerID) (PlayerState, bool) {
	for _, p := range snap.Players {
		if p.Peer == peer {
			return p, true
		}
	}
	return PlayerState{}, false
}

func waitCondition(t *testing.T, timeout time.Duration, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal(msg)
}
