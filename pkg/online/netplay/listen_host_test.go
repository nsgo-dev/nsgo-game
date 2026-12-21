package netplay_test

import (
	"bytes"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestListenHostNilServer(t *testing.T) {
	host := netplay.NewListenHost(nil)
	if got := host.Server().Peers(); len(got) != 0 {
		t.Fatalf("Peers() = %v, want empty", got)
	}
	if got := host.Local().Peers(); len(got) != 0 {
		t.Fatalf("Local().Peers() = %v, want empty", got)
	}
	if got := host.Local().State(); got != netplay.ConnClosed {
		t.Fatalf("Local().State() = %v, want ConnClosed", got)
	}
	if err := host.Server().Send(1, netplay.ChannelReliableOrdered, []byte("x")); !errors.Is(err, netplay.ErrClosed) {
		t.Fatalf("Server().Send = %v, want ErrClosed", err)
	}
	if err := host.Local().Send(1, netplay.ChannelReliableOrdered, []byte("x")); !errors.Is(err, netplay.ErrClosed) {
		t.Fatalf("Local().Send = %v, want ErrClosed", err)
	}
	if err := host.Close(); err != nil {
		t.Fatalf("Close = %v", err)
	}
}

func TestListenHostLoopbackReplicationRPCAndChannels(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{
		Latency:  0,
		Channels: netplay.ChannelConfig{Lanes: 2},
	})
	srvBase := hub.AddPeer(1)
	remoteTx := hub.AddPeer(10)

	host := netplay.NewListenHost(srvBase)
	defer func() { _ = host.Close() }()

	if host.ServerID() != 1 {
		t.Fatalf("ServerID() = %d, want 1", host.ServerID())
	}
	if host.LocalID() == 0 || host.LocalID() == 1 || host.LocalID() == 10 {
		t.Fatalf("unexpected LocalID = %d", host.LocalID())
	}

	// Local PeerJoined event is queued immediately.
	ev, ok := host.Server().NextEvent()
	if !ok || ev != (netplay.PeerEvent{Kind: netplay.PeerJoined, Peer: host.LocalID()}) {
		t.Fatalf("first NextEvent = (%+v, %v), want PeerJoined for local", ev, ok)
	}

	wantPeers := []netplay.PeerID{host.LocalID(), 10}
	slices.Sort(wantPeers)
	if got := host.Server().Peers(); !slices.Equal(got, wantPeers) {
		t.Fatalf("Server().Peers() = %v, want %v", got, wantPeers)
	}
	if got := host.Local().Peers(); !slices.Equal(got, []netplay.PeerID{1}) {
		t.Fatalf("Local().Peers() = %v, want [1]", got)
	}
	if got := host.Local().State(); got != netplay.ConnOpen {
		t.Fatalf("Local().State() = %v, want ConnOpen", got)
	}

	// Extra reliable lane works; undeclared lane fails with ErrInvalidPacket.
	if err := host.Local().Send(1, netplay.ReliableLane(1), []byte("lane1")); err != nil {
		t.Fatalf("Local().Send(lane1) = %v", err)
	}
	if err := host.Local().Send(1, netplay.ReliableLane(2), []byte("bad")); !errors.Is(err, netplay.ErrInvalidPacket) {
		t.Fatalf("Local().Send(lane2) = %v, want ErrInvalidPacket", err)
	}
	if err := host.Local().Send(99, netplay.ChannelReliableOrdered, []byte("bad-peer")); !errors.Is(err, netplay.ErrUnknownPeer) {
		t.Fatalf("Local().Send(99) = %v, want ErrUnknownPeer", err)
	}
	pkt, ok := host.Server().Recv()
	if !ok || pkt.From != host.LocalID() || pkt.Channel != netplay.ReliableLane(1) || string(pkt.Payload) != "lane1" {
		t.Fatalf("Server().Recv() = (%+v, %v)", pkt, ok)
	}

	// Wire up Router + ServerWorld + two ClientWorlds (local host + remote peer) + RPC.
	srvRouter := netplay.NewRouter(host.Server())
	localRouter := netplay.NewRouter(host.Local())
	remoteRouter := netplay.NewRouter(remoteTx)

	world := netplay.NewServerWorld(srvRouter.Sub(netplay.KindReplication))
	localWorld := netplay.NewClientWorld(localRouter.Sub(netplay.KindReplication), 1)
	remoteWorld := netplay.NewClientWorld(remoteRouter.Sub(netplay.KindReplication), 1)

	const rpcEcho netplay.MessageID = 4001
	var rpcCallers []netplay.PeerID
	srvRouter.ServeRaw(rpcEcho, func(from netplay.PeerID, body []byte) ([]byte, error) {
		rpcCallers = append(rpcCallers, from)
		return append([]byte("echo:"), body...), nil
	})

	eLocal := world.Spawn(netplay.EntityState{
		ComponentState: netplay.ComponentState{Kind: 1, X: 10, Y: 20},
	}, netplay.Owner(host.LocalID()))
	eRemote := world.Spawn(netplay.EntityState{
		ComponentState: netplay.ComponentState{Kind: 2, X: 30, Y: 40},
	}, netplay.Owner(10))

	var localResp, remoteResp []byte
	var localRPCErr, remoteRPCErr error
	localRouter.CallRaw(1, rpcEcho, []byte("host"), netplay.CallOptions{Timeout: time.Second}, func(b []byte, err error) {
		localResp, localRPCErr = b, err
	})
	remoteRouter.CallRaw(1, rpcEcho, []byte("guest"), netplay.CallOptions{Timeout: time.Second}, func(b []byte, err error) {
		remoteResp, remoteRPCErr = b, err
	})

	for tick := uint32(1); tick <= 3; tick++ {
		hub.Advance(0)
		srvRouter.Poll()
		if err := world.Step(tick); err != nil {
			t.Fatalf("world.Step(%d): %v", tick, err)
		}
		hub.Advance(0)
		localRouter.Poll()
		remoteRouter.Poll()
		localWorld.Poll()
		remoteWorld.Poll()
	}

	if localRPCErr != nil || string(localResp) != "echo:host" {
		t.Fatalf("local RPC = (%q, %v), want (echo:host, nil)", localResp, localRPCErr)
	}
	if remoteRPCErr != nil || string(remoteResp) != "echo:guest" {
		t.Fatalf("remote RPC = (%q, %v), want (echo:guest, nil)", remoteResp, remoteRPCErr)
	}
	if len(rpcCallers) != 2 || !slices.Contains(rpcCallers, host.LocalID()) || !slices.Contains(rpcCallers, 10) {
		t.Fatalf("rpcCallers = %v, want local (%d) and remote (10)", rpcCallers, host.LocalID())
	}

	for name, cw := range map[string]*netplay.ClientWorld{"local": localWorld, "remote": remoteWorld} {
		if got, ok := cw.Entity(eLocal); !ok || got.Owner != host.LocalID() || got.X != 10 {
			t.Fatalf("%s missing eLocal: (%+v, %v)", name, got, ok)
		}
		if got, ok := cw.Entity(eRemote); !ok || got.Owner != 10 || got.X != 30 {
			t.Fatalf("%s missing eRemote: (%+v, %v)", name, got, ok)
		}
	}
}

func TestListenHostSendManyInboxLimitsAndPayloadCopy(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvBase := hub.AddPeer(1)
	remoteTx := hub.AddPeer(20)
	host := netplay.NewListenHost(srvBase)
	defer func() { _ = host.Close() }()

	// Mutating caller slice after Send must not mutate queued packet.
	buf := []byte("hello")
	if err := host.Local().Send(1, netplay.ChannelReliableOrdered, buf); err != nil {
		t.Fatalf("Local.Send: %v", err)
	}
	buf[0] = 'X'
	pkt, ok := host.Server().Recv()
	if !ok || !bytes.Equal(pkt.Payload, []byte("hello")) {
		t.Fatalf("Recv = (%q, %v), want hello", pkt.Payload, ok)
	}

	// SendMany preserves failed peer order across local + remote + unknown.
	failed, err := netplay.SendMany(host.Server(), []netplay.PeerID{99, host.LocalID(), 20, 88}, netplay.ChannelReliableOrdered, []byte("fanout"))
	if !errors.Is(err, netplay.ErrUnknownPeer) {
		t.Fatalf("SendMany err = %v, want ErrUnknownPeer", err)
	}
	if !slices.Equal(failed, []netplay.PeerID{99, 88}) {
		t.Fatalf("SendMany failed = %v, want [99 88]", failed)
	}
	hub.Advance(0)
	if lp, ok := host.Local().Recv(); !ok || string(lp.Payload) != "fanout" {
		t.Fatalf("Local.Recv = (%+v, %v)", lp, ok)
	}
	if rp, ok := remoteTx.Recv(); !ok || string(rp.Payload) != "fanout" {
		t.Fatalf("remote.Recv = (%+v, %v)", rp, ok)
	}

	// Inbox limits drop oldest unreliable packets per peer.
	host.Server().SetInboxLimits(netplay.InboxLimits{Unreliable: 2, ReliableWarning: 2})
	host.Local().SetInboxLimits(netplay.InboxLimits{Unreliable: 2, ReliableWarning: 2})
	for i := range 5 {
		_ = host.Local().Send(1, netplay.ChannelUnreliable, []byte{byte(i)})
		_ = host.Server().Send(host.LocalID(), netplay.ChannelUnreliable, []byte{byte(i)})
	}
	if st := host.Server().InboxStats(); st.Unreliable != 2 || st.UnreliableDropped != 3 {
		t.Fatalf("Server InboxStats = %+v, want Unreliable=2 Dropped=3", st)
	}
	if st := host.Local().InboxStats(); st.Unreliable != 2 || st.UnreliableDropped != 3 {
		t.Fatalf("Local InboxStats = %+v, want Unreliable=2 Dropped=3", st)
	}
}

func TestListenHostKickLocalAndConcurrentClose(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvBase := hub.AddPeer(1)
	host := netplay.NewListenHost(srvBase)

	// Drain initial PeerJoined.
	_, _ = host.Server().NextEvent()

	if err := host.Server().Kick(host.LocalID(), "host stepped away"); err != nil {
		t.Fatalf("Kick local: %v", err)
	}
	if got := host.Local().State(); got != netplay.ConnDisconnected {
		t.Fatalf("Local().State() = %v, want ConnDisconnected", got)
	}
	var ke *netplay.KickError
	if err := host.Local().Err(); !errors.Is(err, netplay.ErrKicked) || !errors.As(err, &ke) || ke.Reason != "host stepped away" {
		t.Fatalf("Local().Err() = %v, want KickError", err)
	}
	ev, ok := host.Server().NextEvent()
	if !ok || ev != (netplay.PeerEvent{Kind: netplay.PeerLeft, Peer: host.LocalID(), Reason: "host stepped away"}) {
		t.Fatalf("NextEvent = (%+v, %v)", ev, ok)
	}
	if err := host.Local().Send(1, netplay.ChannelReliableOrdered, []byte("x")); !errors.Is(err, netplay.ErrDisconnected) {
		t.Fatalf("Local().Send after kick = %v, want ErrDisconnected", err)
	}

	// Concurrent sends, recvs, and closes must be race-free and idempotent.
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				_ = host.Server().Send(netplay.PeerBroadcast, netplay.ChannelUnreliable, []byte("tick"))
				_, _ = host.Server().Recv()
				_, _ = host.Local().Recv()
				_ = host.Server().Peers()
			}
		}()
	}
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = host.Close()
			_ = host.Local().Close()
			_ = host.Server().Close()
		}()
	}
	wg.Wait()
	if got := host.Local().State(); got != netplay.ConnClosed {
		t.Fatalf("Local().State() after Close = %v, want ConnClosed", got)
	}
}

type listenHostSim struct {
	sum uint64
}

func (s *listenHostSim) Step(inputs []netplay.InputFrame) {
	for _, in := range inputs {
		s.sum += uint64(in.Peer)*100 + in.Bits
	}
}

func (s *listenHostSim) Save() []byte      { return nil }
func (s *listenHostSim) Load([]byte) error { return nil }
func (s *listenHostSim) Checksum() uint64  { return s.sum }

func TestListenHostLockstepSession(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvBase := hub.AddPeer(1)
	host := netplay.NewListenHost(srvBase)
	defer func() { _ = host.Close() }()

	peers := []netplay.PeerID{host.ServerID(), host.LocalID()}
	sSim := &listenHostSim{}
	lSim := &listenHostSim{}
	sSess := netplay.NewLockstepSession(netplay.LockstepConfig{
		Transport: host.Server(),
		Sim:       sSim,
		Peers:     peers,
		Host:      host.ServerID(),
	})
	lSess := netplay.NewLockstepSession(netplay.LockstepConfig{
		Transport: host.Local(),
		Sim:       lSim,
		Peers:     peers,
		Host:      host.ServerID(),
	})

	for tick := uint32(0); tick < 5; tick++ {
		if err := sSess.SubmitInput(netplay.InputFrame{Peer: host.ServerID(), Tick: tick, Bits: 1}); err != nil {
			t.Fatalf("server SubmitInput(%d): %v", tick, err)
		}
		if err := lSess.SubmitInput(netplay.InputFrame{Peer: host.LocalID(), Tick: tick, Bits: 2}); err != nil {
			t.Fatalf("local SubmitInput(%d): %v", tick, err)
		}
		if !lSess.Step() {
			t.Fatalf("local Step(%d) not ready", tick)
		}
		if !sSess.Step() {
			t.Fatalf("server Step(%d) not ready", tick)
		}
	}
	if sSim.Checksum() != lSim.Checksum() || sSim.Checksum() == 0 {
		t.Fatalf("checksums mismatch: server=%d local=%d", sSim.Checksum(), lSim.Checksum())
	}
}

func TestListenHostSetChannelConfigLoopbackAndCloseInEventLoop(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvBase := hub.AddPeer(1)
	host := netplay.NewListenHost(srvBase)

	// Lane 0 is undeclared until SetChannelConfig enables extra lanes.
	if err := host.Local().Send(1, netplay.ReliableLane(0), []byte("before")); !errors.Is(err, netplay.ErrInvalidPacket) {
		t.Fatalf("before SetChannelConfig: %v, want ErrInvalidPacket", err)
	}
	host.Server().SetChannelConfig(netplay.ChannelConfig{Lanes: 2})
	if err := host.Local().Send(1, netplay.ReliableLane(1), []byte("after")); err != nil {
		t.Fatalf("after SetChannelConfig: %v", err)
	}
	pkt, ok := host.Server().Recv()
	if !ok || pkt.Channel != netplay.ReliableLane(1) || string(pkt.Payload) != "after" {
		t.Fatalf("Recv = (%+v, %v)", pkt, ok)
	}

	// Closing from PeerJoined handling must not deadlock and queues PeerLeft.
	ev, ok := host.Server().NextEvent()
	if !ok || ev.Kind != netplay.PeerJoined || ev.Peer != host.LocalID() {
		t.Fatalf("first NextEvent = (%+v, %v)", ev, ok)
	}
	if err := host.Close(); err != nil {
		t.Fatalf("Close inside PeerJoined handler: %v", err)
	}
	ev, ok = host.Server().NextEvent()
	if !ok || ev.Kind != netplay.PeerLeft || ev.Peer != host.LocalID() {
		t.Fatalf("PeerLeft after Close = (%+v, %v)", ev, ok)
	}
	if err := host.Local().Close(); err != nil {
		t.Fatalf("second Close via Local(): %v", err)
	}
}

func TestListenHostDetachConcurrentSendAndCloseDetachNil(t *testing.T) {
	// Close followed by Detach must return nil (never leak an already-closed transport).
	hub1 := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv1 := hub1.AddPeer(1)
	host1 := netplay.NewListenHost(srv1)
	if err := host1.Close(); err != nil {
		t.Fatalf("host1.Close: %v", err)
	}
	if detached := host1.Detach(); detached != nil {
		t.Fatalf("Detach after Close = %T, want nil", detached)
	}

	// Concurrent Detach + Server().Send / SendMany / Local().Send must be -race clean.
	hub2 := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv2 := hub2.AddPeer(1)
	_ = hub2.AddPeer(2)
	host2 := netplay.NewListenHost(srv2)

	var wg sync.WaitGroup
	var detachedCh = make(chan netplay.Transport, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 40 {
				_ = host2.Server().Send(2, netplay.ChannelReliableOrdered, []byte("hi"))
				_, _ = netplay.SendMany(host2.Server(), []netplay.PeerID{host2.LocalID(), 2}, netplay.ChannelUnreliable, []byte("many"))
				_ = host2.Local().Send(host2.ServerID(), netplay.ChannelUnreliable, []byte("local"))
				_ = host2.Server().Peers()
			}
		}()
	}
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			detachedCh <- host2.Detach()
		}()
	}
	wg.Wait()
	close(detachedCh)

	nonNil := 0
	var got netplay.Transport
	for tr := range detachedCh {
		if tr != nil {
			nonNil++
			got = tr
		}
	}
	if nonNil != 1 || got != srv2 {
		t.Fatalf("Detach returned %d non-nil transports (got=%v), want exactly 1 matching srv2", nonNil, got)
	}
	// Detached underlying transport must still be usable and not closed.
	if err := srv2.Send(2, netplay.ChannelReliableOrdered, []byte("still-open")); err != nil {
		t.Fatalf("srv2.Send after Detach: %v", err)
	}
	// Close after Detach must be a no-op and leave srv2 open.
	if err := host2.Close(); err != nil {
		t.Fatalf("host2.Close after Detach: %v", err)
	}
	if err := srv2.Send(2, netplay.ChannelReliableOrdered, []byte("still-open-2")); err != nil {
		t.Fatalf("srv2.Send after host2.Close post-Detach: %v", err)
	}
}
