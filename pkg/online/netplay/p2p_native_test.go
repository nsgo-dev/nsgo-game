//go:build !js

package netplay_test

import (
	"bytes"
	"context"
	"errors"
	stdnet "net"
	"net/netip"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

type simNATMode uint8

const (
	simNATFullCone simNATMode = iota
	simNATAddressRestricted
	simNATPortRestricted
	simNATSymmetric
)

func (m simNATMode) String() string {
	switch m {
	case simNATFullCone:
		return "full-cone"
	case simNATAddressRestricted:
		return "address-restricted"
	case simNATPortRestricted:
		return "port-restricted"
	case simNATSymmetric:
		return "symmetric"
	default:
		return "unknown"
	}
}

type simNATPacket struct {
	data []byte
	from stdnet.Addr
}

// simNATProxy simulates an RFC 4787 UDP NAT router using real loopback UDP sockets on the WAN side so STUN discovery and hole-punching run over real UDP datagrams with realistic NAT filtering and port-mapping behavior.
type simNATProxy struct {
	mode      simNATMode
	localAddr *stdnet.UDPAddr

	mu           sync.Mutex
	closed       bool
	coneSock     stdnet.PacketConn
	allowedIPs   map[netip.Addr]struct{}
	allowedAddrs map[netip.AddrPort]struct{}
	symSocks     map[netip.AddrPort]stdnet.PacketConn
	allSocks     []stdnet.PacketConn

	inbox        chan simNATPacket
	done         chan struct{}
	wg           sync.WaitGroup
	deadlineMu   sync.Mutex
	readDeadline time.Time
}

func newSimNATProxy(t *testing.T, mode simNATMode) *simNATProxy {
	t.Helper()
	// Give the internal side a private RFC 1918 synthetic address so local host candidates never short-circuit loopback.
	p := &simNATProxy{
		mode:         mode,
		localAddr:    &stdnet.UDPAddr{IP: stdnet.IPv4(10, 0, 0, 1), Port: 50000},
		allowedIPs:   make(map[netip.Addr]struct{}),
		allowedAddrs: make(map[netip.AddrPort]struct{}),
		symSocks:     make(map[netip.AddrPort]stdnet.PacketConn),
		inbox:        make(chan simNATPacket, 512),
		done:         make(chan struct{}),
	}
	t.Cleanup(func() { _ = p.Close() })
	return p
}

func (p *simNATProxy) spawnWANReader(sock stdnet.PacketConn, boundDest netip.AddrPort) {
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		buf := make([]byte, 65535)
		for {
			n, from, err := sock.ReadFrom(buf)
			if err != nil {
				return
			}
			ua, ok := from.(*stdnet.UDPAddr)
			if !ok {
				continue
			}
			srcAP := netip.AddrPortFrom(ua.AddrPort().Addr().Unmap(), ua.AddrPort().Port())

			p.mu.Lock()
			allowed := false
			if !p.closed {
				switch p.mode {
				case simNATFullCone:
					allowed = true
				case simNATAddressRestricted:
					_, allowed = p.allowedIPs[srcAP.Addr()]
				case simNATPortRestricted:
					_, allowed = p.allowedAddrs[srcAP]
				case simNATSymmetric:
					allowed = srcAP == boundDest
				}
			}
			p.mu.Unlock()

			if !allowed {
				continue
			}
			pkt := simNATPacket{
				data: slices.Clone(buf[:n]),
				from: from,
			}
			select {
			case p.inbox <- pkt:
			case <-p.done:
				return
			default:
			}
		}
	}()
}

func (p *simNATProxy) ReadFrom(b []byte) (int, stdnet.Addr, error) {
	for {
		p.deadlineMu.Lock()
		dl := p.readDeadline
		p.deadlineMu.Unlock()

		var timer *time.Timer
		var timeoutCh <-chan time.Time
		if !dl.IsZero() {
			rem := time.Until(dl)
			if rem <= 0 {
				return 0, nil, simTimeoutErr{}
			}
			timer = time.NewTimer(rem)
			timeoutCh = timer.C
		}

		select {
		case pkt := <-p.inbox:
			if timer != nil {
				timer.Stop()
			}
			n := copy(b, pkt.data)
			return n, pkt.from, nil
		case <-p.done:
			if timer != nil {
				timer.Stop()
			}
			return 0, nil, stdnet.ErrClosed
		case <-timeoutCh:
			return 0, nil, simTimeoutErr{}
		}
	}
}

func (p *simNATProxy) WriteTo(b []byte, addr stdnet.Addr) (int, error) {
	ua, ok := addr.(*stdnet.UDPAddr)
	if !ok {
		resolved, err := stdnet.ResolveUDPAddr("udp4", addr.String())
		if err != nil {
			return 0, err
		}
		ua = resolved
	}
	dstAP := netip.AddrPortFrom(ua.AddrPort().Addr().Unmap(), ua.AddrPort().Port())

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return 0, stdnet.ErrClosed
	}

	var outSock stdnet.PacketConn
	if p.mode == simNATSymmetric {
		outSock = p.symSocks[dstAP]
		if outSock == nil {
			var err error
			outSock, err = stdnet.ListenPacket("udp4", "127.0.0.1:0")
			if err != nil {
				p.mu.Unlock()
				return 0, err
			}
			p.symSocks[dstAP] = outSock
			p.allSocks = append(p.allSocks, outSock)
			p.spawnWANReader(outSock, dstAP)
		}
	} else {
		if p.coneSock == nil {
			var err error
			p.coneSock, err = stdnet.ListenPacket("udp4", "127.0.0.1:0")
			if err != nil {
				p.mu.Unlock()
				return 0, err
			}
			p.allSocks = append(p.allSocks, p.coneSock)
			p.spawnWANReader(p.coneSock, netip.AddrPort{})
		}
		p.allowedIPs[dstAP.Addr()] = struct{}{}
		p.allowedAddrs[dstAP] = struct{}{}
		outSock = p.coneSock
	}
	p.mu.Unlock()

	return outSock.WriteTo(b, ua)
}

func (p *simNATProxy) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	socks := slices.Clone(p.allSocks)
	p.mu.Unlock()

	close(p.done)
	for _, s := range socks {
		_ = s.Close()
	}
	p.wg.Wait()
	return nil
}

func (p *simNATProxy) LocalAddr() stdnet.Addr             { return p.localAddr }
func (p *simNATProxy) SetDeadline(t time.Time) error      { return p.SetReadDeadline(t) }
func (p *simNATProxy) SetWriteDeadline(_ time.Time) error { return nil }
func (p *simNATProxy) SetReadDeadline(t time.Time) error {
	p.deadlineMu.Lock()
	p.readDeadline = t
	p.deadlineMu.Unlock()
	return nil
}

type simTimeoutErr struct{}

func (simTimeoutErr) Error() string   { return "i/o timeout" }
func (simTimeoutErr) Timeout() bool   { return true }
func (simTimeoutErr) Temporary() bool { return true }

func waitRecvPacket(t *testing.T, tx netplay.Transport, timeout time.Duration) netplay.Packet {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if pkt, ok := tx.Recv(); ok {
			return pkt
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("timed out waiting for packet")
	return netplay.Packet{}
}

func runP2PTransportConformance(t *testing.T, a, b *netplay.P2PTransport) {
	t.Helper()
	idA, idB := a.LocalID(), b.LocalID()

	// Wait until both sides see each other in Peers().
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		_, _ = a.Recv()
		_, _ = b.Recv()
		if slices.Contains(a.Peers(), idB) && slices.Contains(b.Peers(), idA) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !slices.Contains(a.Peers(), idB) || !slices.Contains(b.Peers(), idA) {
		t.Fatalf("peers not mutually visible: a.Peers=%v (want %d), b.Peers=%v (want %d)", a.Peers(), idB, b.Peers(), idA)
	}

	// Unknown peer error check.
	if err := a.Send(9999, netplay.ChannelReliableOrdered, []byte("bad")); !errors.Is(err, netplay.ErrUnknownPeer) {
		t.Fatalf("Send(unknown) = %v, want ErrUnknownPeer", err)
	}

	// Reliable ordered burst in both directions (including a payload exceeding 1200-byte MTU on direct UDP).
	const relCount = 24
	for i := range relCount {
		msg := []byte{byte(i), byte(i ^ 0x5A)}
		if err := a.Send(idB, netplay.ChannelReliableOrdered, msg); err != nil {
			t.Fatalf("A->B reliable %d: %v", i, err)
		}
		if err := b.Send(idA, netplay.ChannelReliableOrdered, msg); err != nil {
			t.Fatalf("B->A reliable %d: %v", i, err)
		}
	}
	largePayload := bytes.Repeat([]byte("P2P-MTU-TEST-"), 200) // 2600 bytes (> 1200 MTU)
	if err := a.Send(idB, netplay.ChannelReliableOrdered, largePayload); err != nil {
		t.Fatalf("A->B large reliable: %v", err)
	}

	// Unreliable + Broadcast packets.
	if err := a.Send(netplay.PeerBroadcast, netplay.ChannelUnreliable, []byte("unrel-a")); err != nil {
		t.Fatalf("A->B unreliable: %v", err)
	}
	if err := b.Send(netplay.PeerBroadcast, netplay.ChannelUnreliable, []byte("unrel-b")); err != nil {
		t.Fatalf("B->A unreliable: %v", err)
	}

	var gotRelB, gotRelA [][]byte
	var gotUnrelB, gotUnrelA bool
	collectDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(collectDeadline) && (len(gotRelB) < relCount+1 || len(gotRelA) < relCount || !gotUnrelB || !gotUnrelA) {
		if pkt, ok := b.Recv(); ok {
			if pkt.From != idA {
				t.Fatalf("B got pkt from %d, want %d", pkt.From, idA)
			}
			switch pkt.Channel {
			case netplay.ChannelReliableOrdered:
				gotRelB = append(gotRelB, pkt.Payload)
			case netplay.ChannelUnreliable:
				if string(pkt.Payload) == "unrel-a" {
					gotUnrelB = true
				}
			}
		}
		if pkt, ok := a.Recv(); ok {
			if pkt.From != idB {
				t.Fatalf("A got pkt from %d, want %d", pkt.From, idB)
			}
			switch pkt.Channel {
			case netplay.ChannelReliableOrdered:
				gotRelA = append(gotRelA, pkt.Payload)
			case netplay.ChannelUnreliable:
				if string(pkt.Payload) == "unrel-b" {
					gotUnrelA = true
				}
			}
		}
		time.Sleep(2 * time.Millisecond)
	}

	if len(gotRelB) != relCount+1 || len(gotRelA) != relCount {
		t.Fatalf("reliable counts: B=%d (want %d), A=%d (want %d)", len(gotRelB), relCount+1, len(gotRelA), relCount)
	}
	for i := range relCount {
		want := []byte{byte(i), byte(i ^ 0x5A)}
		if !bytes.Equal(gotRelB[i], want) {
			t.Fatalf("B reliable[%d] = %x, want %x", i, gotRelB[i], want)
		}
		if !bytes.Equal(gotRelA[i], want) {
			t.Fatalf("A reliable[%d] = %x, want %x", i, gotRelA[i], want)
		}
	}
	if !bytes.Equal(gotRelB[relCount], largePayload) {
		t.Fatalf("B large reliable payload mismatch (len %d vs %d)", len(gotRelB[relCount]), len(largePayload))
	}
	if !gotUnrelB || !gotUnrelA {
		t.Fatalf("unreliable delivery: B=%v A=%v, want both true", gotUnrelB, gotUnrelA)
	}

	// Verify LinkReporter and InboxReporter.
	stA, ok := a.LinkStats(idB)
	if !ok || stA.PacketsSent == 0 || stA.PacketsRecv == 0 {
		t.Fatalf("A LinkStats = (%+v, %v), want active counters", stA, ok)
	}
	a.SetInboxLimits(netplay.InboxLimits{Unreliable: 64})
	_ = a.InboxStats()

	// Clean Close + ErrClosed.
	if err := a.Close(); err != nil {
		t.Fatalf("A.Close: %v", err)
	}
	if err := b.Close(); err != nil {
		t.Fatalf("B.Close: %v", err)
	}
	if err := a.Send(idB, netplay.ChannelUnreliable, []byte("after-close")); !errors.Is(err, netplay.ErrClosed) {
		t.Fatalf("Send after Close = %v, want ErrClosed", err)
	}
}

func TestP2PHolePunchConeNATs(t *testing.T) {
	stunAddr, _ := startMockSTUNServer(t, "udp4", "127.0.0.1:0", 0, false)

	modes := []struct {
		name  string
		modeA simNATMode
		modeB simNATMode
	}{
		{"full_cone_both", simNATFullCone, simNATFullCone},
		{"address_restricted_both", simNATAddressRestricted, simNATAddressRestricted},
		{"port_restricted_both", simNATPortRestricted, simNATPortRestricted},
		{"full_cone_and_symmetric", simNATFullCone, simNATSymmetric},
	}

	for _, tc := range modes {
		t.Run(tc.name, func(t *testing.T) {
			baseGoroutines := runtime.NumGoroutine()

			natA := newSimNATProxy(t, tc.modeA)
			natB := newSimNATProxy(t, tc.modeB)
			sigA, sigB := netplay.NewMemorySignalerPair()
			defer func() { _ = sigA.Close(); _ = sigB.Close() }()

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			var txA, txB *netplay.P2PTransport
			var errA, errB error
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				txA, errA = netplay.DialP2P(ctx, netplay.P2PConfig{
					LocalID:               10,
					RemoteID:              20,
					Session:               "match-" + tc.name,
					SessionToken:          []byte("shared-secret-token"),
					Conn:                  natA,
					DisableHostCandidates: true,
					STUN: netplay.STUNConfig{
						Servers:            []string{stunAddr},
						Timeout:            time.Second,
						RetransmitInterval: 20 * time.Millisecond,
					},
					Signaler:      sigA,
					PunchTimeout:  2 * time.Second,
					ProbeInterval: 20 * time.Millisecond,
					Channels:      netplay.ChannelConfig{Lanes: 1},
				})
			}()
			go func() {
				defer wg.Done()
				txB, errB = netplay.DialP2P(ctx, netplay.P2PConfig{
					LocalID:               20,
					RemoteID:              10,
					Session:               "match-" + tc.name,
					SessionToken:          []byte("shared-secret-token"),
					Conn:                  natB,
					DisableHostCandidates: true,
					STUN: netplay.STUNConfig{
						Servers:            []string{stunAddr},
						Timeout:            time.Second,
						RetransmitInterval: 20 * time.Millisecond,
					},
					Signaler:      sigB,
					PunchTimeout:  2 * time.Second,
					ProbeInterval: 20 * time.Millisecond,
					Channels:      netplay.ChannelConfig{Lanes: 1},
				})
			}()
			wg.Wait()

			if errA != nil || errB != nil {
				t.Fatalf("DialP2P failed: A=%v B=%v", errA, errB)
			}
			if txA.Path() != netplay.PathDirect || txB.Path() != netplay.PathDirect {
				t.Fatalf("paths = (%v, %v), want (direct, direct)", txA.Path(), txB.Path())
			}
			if !txA.ReflexiveAddr().IsValid() || !txB.ReflexiveAddr().IsValid() {
				t.Fatalf("reflexive addrs = (%v, %v), want both valid", txA.ReflexiveAddr(), txB.ReflexiveAddr())
			}
			if _, ok := txA.RemoteAddr(20); !ok {
				t.Fatal("A RemoteAddr(20) = false, want true")
			}

			// Verify extra reliable lane works over punched UDP.
			if err := txA.Send(20, netplay.ReliableLane(0), []byte("lane-0-chat")); err != nil {
				t.Fatalf("Send ReliableLane(0): %v", err)
			}
			lanePkt := waitRecvPacket(t, txB, 2*time.Second)
			if lanePkt.Channel != netplay.ReliableLane(0) || string(lanePkt.Payload) != "lane-0-chat" {
				t.Fatalf("lane pkt = %+v, want ReliableLane(0) lane-0-chat", lanePkt)
			}

			runP2PTransportConformance(t, txA, txB)

			// Verify zero goroutine leaks after Close().
			waitGoroutinesSettled(t, baseGoroutines)
		})
	}
}

func TestP2PSymmetricNATFallbackToRelayTransport(t *testing.T) {
	stunAddr, _ := startMockSTUNServer(t, "udp4", "127.0.0.1:0", 0, false)

	// Start an in-process netplay.Relay over WebSocketServer for automatic fallback.
	relay, err := netplay.NewRelay(netplay.RelayConfig{
		Join: func(_ netplay.PeerID, token []byte) (string, error) {
			return string(token), nil
		},
	})
	if err != nil {
		t.Fatalf("NewRelay: %v", err)
	}
	wsSrv, err := netplay.ListenWebSocket("127.0.0.1:0", 1, relay.Auth(netplay.Auth{}))
	if err != nil {
		t.Fatalf("ListenWebSocket: %v", err)
	}
	defer func() { _ = wsSrv.Close() }()

	relayCtx, relayCancel := context.WithCancel(context.Background())
	relayDone := make(chan struct{})
	go func() {
		defer close(relayDone)
		_ = relay.Serve(relayCtx, wsSrv)
	}()
	defer func() {
		relayCancel()
		<-relayDone
	}()

	relayURL := "ws://" + wsSrv.Addr().String()
	baseGoroutines := runtime.NumGoroutine()

	natA := newSimNATProxy(t, simNATSymmetric)
	natB := newSimNATProxy(t, simNATSymmetric)
	sigA, sigB := netplay.NewMemorySignalerPair()
	defer func() { _ = sigA.Close(); _ = sigB.Close() }()

	fallbackFactory := func(ctx context.Context) (netplay.Transport, error) {
		ws, derr := netplay.DialWebSocket(relayURL, []byte("sym-room"))
		if derr != nil {
			return nil, derr
		}
		return netplay.NewRelayTransport(ws, netplay.RelayTransportConfig{}), nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var txA, txB *netplay.P2PTransport
	var errA, errB error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		txA, errA = netplay.DialP2P(ctx, netplay.P2PConfig{
			LocalID:               10,
			RemoteID:              20,
			SessionToken:          []byte("sym-token"),
			Conn:                  natA,
			DisableHostCandidates: true,
			STUN: netplay.STUNConfig{
				Servers:            []string{stunAddr},
				Timeout:            500 * time.Millisecond,
				RetransmitInterval: 15 * time.Millisecond,
			},
			Signaler:      sigA,
			PunchTimeout:  220 * time.Millisecond,
			ProbeInterval: 20 * time.Millisecond,
			RelayFallback: fallbackFactory,
		})
	}()
	go func() {
		defer wg.Done()
		txB, errB = netplay.DialP2P(ctx, netplay.P2PConfig{
			LocalID:               20,
			RemoteID:              10,
			SessionToken:          []byte("sym-token"),
			Conn:                  natB,
			DisableHostCandidates: true,
			STUN: netplay.STUNConfig{
				Servers:            []string{stunAddr},
				Timeout:            500 * time.Millisecond,
				RetransmitInterval: 15 * time.Millisecond,
			},
			Signaler:      sigB,
			PunchTimeout:  220 * time.Millisecond,
			ProbeInterval: 20 * time.Millisecond,
			RelayFallback: fallbackFactory,
		})
	}()
	wg.Wait()

	if errA != nil || errB != nil {
		t.Fatalf("DialP2P symmetric fallback failed: A=%v B=%v", errA, errB)
	}
	if txA.Path() != netplay.PathRelay || txB.Path() != netplay.PathRelay {
		t.Fatalf("paths = (%v, %v), want (relay, relay)", txA.Path(), txB.Path())
	}

	// Verify full reliable + unreliable delivery transparently over RelayTransport.
	runP2PTransportConformance(t, txA, txB)

	// Confirm zero goroutine leaks after closing both fallback transports.
	waitGoroutinesSettled(t, baseGoroutines)
}

func TestP2PWrongSessionTokenRejectedWithoutFallback(t *testing.T) {
	stunAddr, _ := startMockSTUNServer(t, "udp4", "127.0.0.1:0", 0, false)
	natA := newSimNATProxy(t, simNATFullCone)
	natB := newSimNATProxy(t, simNATFullCone)
	sigA, sigB := netplay.NewMemorySignalerPair()
	defer func() { _ = sigA.Close(); _ = sigB.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	var errA, errB error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, errA = netplay.DialP2P(ctx, netplay.P2PConfig{
			LocalID:               1,
			RemoteID:              2,
			SessionToken:          []byte("secret-A"),
			Conn:                  natA,
			DisableHostCandidates: true,
			STUN:                  netplay.STUNConfig{Servers: []string{stunAddr}, RetransmitInterval: 15 * time.Millisecond},
			Signaler:              sigA,
			PunchTimeout:          180 * time.Millisecond,
			ProbeInterval:         20 * time.Millisecond,
		})
	}()
	go func() {
		defer wg.Done()
		_, errB = netplay.DialP2P(ctx, netplay.P2PConfig{
			LocalID:               2,
			RemoteID:              1,
			SessionToken:          []byte("secret-B"),
			Conn:                  natB,
			DisableHostCandidates: true,
			STUN:                  netplay.STUNConfig{Servers: []string{stunAddr}, RetransmitInterval: 15 * time.Millisecond},
			Signaler:              sigB,
			PunchTimeout:          180 * time.Millisecond,
			ProbeInterval:         20 * time.Millisecond,
		})
	}()
	wg.Wait()

	if !errors.Is(errA, netplay.ErrHolePunchFailed) || !errors.Is(errB, netplay.ErrHolePunchFailed) {
		t.Fatalf("wrong-token errs = (%v, %v), want both ErrHolePunchFailed", errA, errB)
	}
}

func waitGoroutinesSettled(t *testing.T, baseline int) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		if runtime.NumGoroutine() <= baseline+2 {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	if cur := runtime.NumGoroutine(); cur > baseline+2 {
		t.Fatalf("goroutine leak suspected: baseline=%d current=%d", baseline, cur)
	}
}
