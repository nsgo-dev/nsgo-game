//go:build !js

package arena

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestWebSocketIntegration(t *testing.T) {
	wsSrv, err := netplay.ListenWebSocket("127.0.0.1:0", 1, netplay.Auth{})
	if err != nil {
		t.Fatalf("ListenWebSocket: %v", err)
	}
	defer func() { _ = wsSrv.Close() }()

	url := "ws://" + wsSrv.Addr().String() + "/game"
	dial := func() (netplay.Transport, error) {
		return netplay.DialWebSocket(url, nil)
	}
	runRealTransportIntegration(t, wsSrv, dial)
}

func TestUDPIntegration(t *testing.T) {
	udpSrv, err := netplay.ListenUDPServer("127.0.0.1:0", 1, netplay.Auth{})
	if err != nil {
		t.Fatalf("ListenUDPServer: %v", err)
	}
	defer func() { _ = udpSrv.Close() }()

	addr := udpSrv.Addr().String()
	pub := udpSrv.PublicKey()
	dial := func() (netplay.Transport, error) {
		return netplay.DialUDP(addr, pub, nil)
	}
	runRealTransportIntegration(t, udpSrv, dial)
}

// runRealTransportIntegration exercises gameserver.Host end to end over a real socket transport
// (WebSocket or UDP): two isolated rooms, authoritative movement + orb scoring, guard kick, and idle stop.
func runRealTransportIntegration(t *testing.T, srvTransport gameserver.Transport, dial func() (netplay.Transport, error)) {
	t.Helper()
	guard := &gameserver.Guard{
		Policy: gameserver.LimitDisconnect,
		Limits: gameserver.Limits{
			PacketsPerSecond: 1000,
			BytesPerSecond:   65536,
			MaxMessageSize:   64,
		},
	}
	srv := NewServer(srvTransport, ServerConfig{
		RoomCapacity: 4,
		TickRate:     60,
		IdleTimeout:  40 * time.Millisecond,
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

	tr1, err := dial()
	if err != nil {
		t.Fatalf("dial c1: %v", err)
	}
	defer func() { _ = tr1.Close() }()
	tr2, err := dial()
	if err != nil {
		t.Fatalf("dial c2: %v", err)
	}
	defer func() { _ = tr2.Close() }()
	tr3, err := dial()
	if err != nil {
		t.Fatalf("dial c3: %v", err)
	}
	defer func() { _ = tr3.Close() }()

	c1 := NewClient(tr1, 0, "alpha")
	c2 := NewClient(tr2, 0, "alpha")
	c3 := NewClient(tr3, 0, "beta")
	clients := []*Client{c1, c2, c3}

	waitCondition(t, 5*time.Second, func() bool {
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
	}, "clients did not join their rooms over real transport")

	if got := srv.StartedMatches(); got != 2 {
		t.Fatalf("StartedMatches = %d, want 2", got)
	}

	// Drive c1 toward the orb and assert c2 observes c1 scoring while c3 remains isolated.
	waitCondition(t, 6*time.Second, func() bool {
		mx, my := steerTowardOrb(c1)
		_ = c1.Step(mx, my)
		_ = c2.Step(0, 0)
		_ = c3.Step(-1, 0)

		s1, ok1 := c1.Snapshot()
		s2, ok2 := c2.Snapshot()
		s3, ok3 := c3.Snapshot()
		if !ok1 || !ok2 || !ok3 {
			return false
		}
		if _, leaked := findPlayer(s3, c1.PeerID()); leaked {
			t.Fatalf("room beta leaked peer %d from room alpha", c1.PeerID())
		}
		if _, leaked := findPlayer(s1, c3.PeerID()); leaked {
			t.Fatalf("room alpha leaked peer %d from room beta", c3.PeerID())
		}
		p1In1, has1 := findPlayer(s1, c1.PeerID())
		p1In2, has2 := findPlayer(s2, c1.PeerID())
		return has1 && has2 && p1In1.Score >= 1 && p1In2.Score >= 1
	}, "c1 did not score an orb synced to c2 over real transport")

	// Send an oversized packet from c3 to trigger Host's Guard kick and empty room beta.
	// Use ChannelUnreliable because UDP transports only send on ChannelUnreliable.
	oversized := make([]byte, 128)
	oversized[0] = MsgInput
	if err := c3.SendRaw(netplay.ChannelUnreliable, oversized); err != nil {
		t.Fatalf("SendRaw oversized: %v", err)
	}

	// Room beta should lose its only member and idle-stop its match.
	waitCondition(t, 5*time.Second, func() bool {
		_ = c1.Step(0, 0)
		_ = c2.Step(0, 0)
		return srv.StoppedMatches() == 1
	}, "room beta match did not stop after guard kicked c3")

	// Closing alpha's clients empties alpha and stops its match too.
	_ = c1.Close()
	_ = c2.Close()
	waitCondition(t, 5*time.Second, func() bool {
		return srv.StoppedMatches() == 2
	}, "room alpha match did not stop after all peers disconnected")
}

// TestLoad16ClientsAcross4RoomsOverWebSocket connects 16 real clients concurrently to one
// gameserver.Host with RoomCapacity=4, verifies 4 independent rooms and matches run in parallel
// with movement sync and zero cross-room leaks, and confirms all 4 matches stop cleanly on disconnect.
func TestLoad16ClientsAcross4RoomsOverWebSocket(t *testing.T) {
	wsSrv, err := netplay.ListenWebSocket("127.0.0.1:0", 1, netplay.Auth{MaxPeers: 32})
	if err != nil {
		t.Fatalf("ListenWebSocket: %v", err)
	}
	defer func() { _ = wsSrv.Close() }()

	srv := NewServer(wsSrv, ServerConfig{
		RoomCapacity: 4,
		TickRate:     60,
		IdleTimeout:  40 * time.Millisecond,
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

	const totalClients = 16
	url := "ws://" + wsSrv.Addr().String() + "/game"
	clients := make([]*Client, totalClients)
	for i := range clients {
		tr, err := netplay.DialWebSocket(url, nil)
		if err != nil {
			t.Fatalf("dial client %d: %v", i, err)
		}
		clients[i] = NewClient(tr, 0, "")
		defer func(c *Client) { _ = c.Close() }(clients[i])
	}

	// Wait until all 16 clients are seated in 4 full rooms of 4 players each and receiving snapshots.
	waitCondition(t, 8*time.Second, func() bool {
		for i, c := range clients {
			dir := int8(1)
			if i%2 == 1 {
				dir = -1
			}
			_ = c.Step(dir, 0)
		}
		roomCounts := make(map[uint64]int)
		for _, c := range clients {
			snap, ok := c.Snapshot()
			if !ok || c.RoomID() == 0 || snap.RoomID != c.RoomID() || len(snap.Players) != 4 || snap.Tick < 5 {
				return false
			}
			roomCounts[c.RoomID()]++
		}
		if len(roomCounts) != 4 {
			return false
		}
		for _, count := range roomCounts {
			if count != 4 {
				return false
			}
		}
		return true
	}, "16 clients did not settle into 4 rooms of 4 players each")

	// Verify room isolation across all 4 rooms and that every peer moved from its spawn position.
	peerRoom := make(map[netplay.PeerID]uint64, totalClients)
	for _, c := range clients {
		peerRoom[c.PeerID()] = c.RoomID()
	}
	for i, c := range clients {
		snap, ok := c.Snapshot()
		if !ok {
			t.Fatalf("client %d missing snapshot", i)
		}
		for _, p := range snap.Players {
			if gotRoom := peerRoom[p.Peer]; gotRoom != c.RoomID() {
				t.Fatalf("client %d in room %d saw peer %d belonging to room %d", i, c.RoomID(), p.Peer, gotRoom)
			}
		}
		me, ok := findPlayer(snap, c.PeerID())
		if !ok {
			t.Fatalf("client %d (peer %d) missing from own snapshot", i, c.PeerID())
		}
		spawnX, _ := spawnPosition(c.PeerID())
		if me.X == spawnX {
			t.Fatalf("client %d (peer %d) never moved from spawnX=%v", i, c.PeerID(), spawnX)
		}
	}

	if got := srv.StartedMatches(); got != 4 {
		t.Fatalf("StartedMatches = %d, want 4", got)
	}

	for _, c := range clients {
		_ = c.Close()
	}
	waitCondition(t, 6*time.Second, func() bool {
		return srv.StoppedMatches() == 4
	}, "not all 4 room matches stopped after 16 clients disconnected")
}
