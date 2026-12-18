//go:build !js

package netplay_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func waitCondition(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestListenHostUDPWithLocalAndRemoteClientAndCleanHostLeave(t *testing.T) {
	srv, err := netplay.ListenUDPServer("127.0.0.1:0", 1, netplay.Auth{
		Channels: netplay.ChannelConfig{Lanes: 1},
	})
	if err != nil {
		t.Fatalf("ListenUDPServer: %v", err)
	}
	host := netplay.NewListenHost(srv)
	defer func() { _ = host.Close() }()

	// Remote client dials over loopback UDP.
	remote, err := netplay.DialUDPWith(srv.Addr().String(), srv.PublicKey(), netplay.DialOptions{
		Channels: netplay.ChannelConfig{Lanes: 1},
	})
	if err != nil {
		t.Fatalf("DialUDPWith: %v", err)
	}
	defer func() { _ = remote.Close() }()

	if host.LocalID() == remote.LocalID() {
		t.Fatalf("PeerID collision: local=%d remote=%d", host.LocalID(), remote.LocalID())
	}

	// Collect PeerJoined events for both local and remote peers.
	var joined []netplay.PeerID
	waitCondition(t, 2*time.Second, "both PeerJoined events", func() bool {
		for {
			ev, ok := host.Server().NextEvent()
			if !ok {
				break
			}
			if ev.Kind == netplay.PeerJoined {
				joined = append(joined, ev.Peer)
			}
		}
		return slices.Contains(joined, host.LocalID()) && slices.Contains(joined, remote.LocalID())
	})

	wantPeers := []netplay.PeerID{host.LocalID(), remote.LocalID()}
	slices.Sort(wantPeers)
	if got := host.Server().Peers(); !slices.Equal(got, wantPeers) {
		t.Fatalf("Server().Peers() = %v, want %v", got, wantPeers)
	}

	// Set up Router + ServerWorld + ClientWorlds + RPC for both host and remote client.
	srvRouter := netplay.NewRouter(host.Server())
	localRouter := netplay.NewRouter(host.Local())
	remoteRouter := netplay.NewRouter(remote)

	world := netplay.NewServerWorld(srvRouter.Sub(netplay.KindReplication))
	localWorld := netplay.NewClientWorld(localRouter.Sub(netplay.KindReplication), 1)
	remoteWorld := netplay.NewClientWorld(remoteRouter.Sub(netplay.KindReplication), 1)

	const rpcGreet netplay.MessageID = 4101
	var seenPeers []netplay.PeerID
	srvRouter.ServeRaw(rpcGreet, func(from netplay.PeerID, body []byte) ([]byte, error) {
		seenPeers = append(seenPeers, from)
		return append([]byte("hi "), body...), nil
	})

	eHost := world.Spawn(netplay.EntityState{
		ComponentState: netplay.ComponentState{Kind: 1, X: 5, Y: 7},
	}, netplay.Owner(host.LocalID()))
	eGuest := world.Spawn(netplay.EntityState{
		ComponentState: netplay.ComponentState{Kind: 2, X: 9, Y: 11},
	}, netplay.Owner(remote.LocalID()))

	var hostReply, guestReply []byte
	var hostErr, guestErr error
	var hostDone, guestDone bool
	localRouter.CallRaw(1, rpcGreet, []byte("host"), netplay.CallOptions{Timeout: 2 * time.Second}, func(b []byte, err error) {
		hostReply, hostErr, hostDone = b, err, true
	})
	remoteRouter.CallRaw(1, rpcGreet, []byte("guest"), netplay.CallOptions{Timeout: 2 * time.Second}, func(b []byte, err error) {
		guestReply, guestErr, guestDone = b, err, true
	})

	var tick uint32
	waitCondition(t, 2*time.Second, "replication and RPCs to complete", func() bool {
		tick++
		srvRouter.Poll()
		_ = world.Step(tick)
		localRouter.Poll()
		remoteRouter.Poll()
		localWorld.Poll()
		remoteWorld.Poll()
		_, lHasHost := localWorld.Entity(eHost)
		_, lHasGuest := localWorld.Entity(eGuest)
		_, rHasHost := remoteWorld.Entity(eHost)
		_, rHasGuest := remoteWorld.Entity(eGuest)
		return hostDone && guestDone && lHasHost && lHasGuest && rHasHost && rHasGuest
	})

	if hostErr != nil || string(hostReply) != "hi host" {
		t.Fatalf("host RPC = (%q, %v)", hostReply, hostErr)
	}
	if guestErr != nil || string(guestReply) != "hi guest" {
		t.Fatalf("guest RPC = (%q, %v)", guestReply, guestErr)
	}
	if !slices.Contains(seenPeers, host.LocalID()) || !slices.Contains(seenPeers, remote.LocalID()) {
		t.Fatalf("seenPeers = %v", seenPeers)
	}

	// Host leaves: match ends cleanly and remote UDP client sees disconnect immediately (no 10s idle wait).
	if err := host.Local().Close(); err != nil {
		t.Fatalf("host.Local().Close: %v", err)
	}
	if got := host.Local().State(); got != netplay.ConnClosed {
		t.Fatalf("host.Local().State() = %v, want ConnClosed", got)
	}

	waitCondition(t, 2*time.Second, "remote UDP client to see host leave", func() bool {
		return remote.State() == netplay.ConnDisconnected
	})
	var kick *netplay.KickError
	if err := remote.Err(); !errors.Is(err, netplay.ErrKicked) || !errors.As(err, &kick) || kick.Reason != "host left" {
		t.Fatalf("remote.Err() = %v, want KickError(\"host left\")", err)
	}

	var leftEvents []netplay.PeerEvent
	for {
		ev, ok := host.Server().NextEvent()
		if !ok {
			break
		}
		if ev.Kind == netplay.PeerLeft {
			leftEvents = append(leftEvents, ev)
		}
	}
	wantLocalLeft := netplay.PeerEvent{Kind: netplay.PeerLeft, Peer: host.LocalID()}
	wantRemoteLeft := netplay.PeerEvent{Kind: netplay.PeerLeft, Peer: remote.LocalID(), Reason: "host left"}
	if !slices.Contains(leftEvents, wantLocalLeft) || !slices.Contains(leftEvents, wantRemoteLeft) {
		t.Fatalf("leftEvents = %+v, want %+v and %+v", leftEvents, wantLocalLeft, wantRemoteLeft)
	}
}

func TestListenHostWebSocketWithLocalAndRemoteClientAndCleanHostLeave(t *testing.T) {
	srv, err := netplay.ListenWebSocket("127.0.0.1:0", 1, netplay.Auth{})
	if err != nil {
		t.Fatalf("ListenWebSocket: %v", err)
	}
	host := netplay.NewListenHost(srv)
	defer func() { _ = host.Close() }()

	remote, err := netplay.DialWebSocket("ws://"+srv.Addr().String(), nil)
	if err != nil {
		t.Fatalf("DialWebSocket: %v", err)
	}
	defer func() { _ = remote.Close() }()

	if host.LocalID() == remote.LocalID() {
		t.Fatalf("PeerID collision: local=%d remote=%d", host.LocalID(), remote.LocalID())
	}

	srvRouter := netplay.NewRouter(host.Server())
	localRouter := netplay.NewRouter(host.Local())
	remoteRouter := netplay.NewRouter(remote)

	world := netplay.NewServerWorld(srvRouter.Sub(netplay.KindReplication))
	localWorld := netplay.NewClientWorld(localRouter.Sub(netplay.KindReplication), 1)
	remoteWorld := netplay.NewClientWorld(remoteRouter.Sub(netplay.KindReplication), 1)

	ent := world.Spawn(netplay.EntityState{
		ComponentState: netplay.ComponentState{Kind: 7, X: 42, Y: 99},
	})

	var tick uint32
	waitCondition(t, 2*time.Second, "WebSocket replication to both local and remote", func() bool {
		tick++
		srvRouter.Poll()
		_ = world.Step(tick)
		localRouter.Poll()
		remoteRouter.Poll()
		localWorld.Poll()
		remoteWorld.Poll()
		_, lOK := localWorld.Entity(ent)
		_, rOK := remoteWorld.Entity(ent)
		return lOK && rOK
	})

	// Host leaves via host.Close() -> remote WebSocket client sees clean disconnect with "host left".
	if err := host.Close(); err != nil {
		t.Fatalf("host.Close: %v", err)
	}
	waitCondition(t, 2*time.Second, "remote WebSocket client to see host leave", func() bool {
		return remote.State() == netplay.ConnDisconnected
	})
	var kick *netplay.KickError
	if err := remote.Err(); !errors.Is(err, netplay.ErrKicked) || !errors.As(err, &kick) || kick.Reason != "host left" {
		t.Fatalf("remote.Err() = %v, want KickError(\"host left\")", err)
	}
}
