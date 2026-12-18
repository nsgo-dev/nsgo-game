//go:build !js

package netplay_test

import (
	"bytes"
	"errors"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func waitPeerEvent(t *testing.T, srv netplay.PeerEvents, kind netplay.PeerEventKind, peer netplay.PeerID, timeout time.Duration) netplay.PeerEvent {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		for ev, ok := srv.NextEvent(); ok; ev, ok = srv.NextEvent() {
			if ev.Kind == kind && (peer == 0 || ev.Peer == peer) {
				return ev
			}
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for event %v for peer %d", kind, peer)
	return netplay.PeerEvent{}
}

func TestWebSocketServerRemoteAddrVerifyHelloAndLifecycle(t *testing.T) {
	var mu sync.Mutex
	var hellos []netplay.Hello
	srv, err := netplay.ListenWebSocket("127.0.0.1:0", 1, netplay.Auth{
		GracePeriod: 5 * time.Second,
		VerifyHello: func(h netplay.Hello) error {
			mu.Lock()
			hellos = append(hellos, h)
			mu.Unlock()
			return nil
		},
	})
	if err != nil {
		t.Fatalf("ListenWebSocket: %v", err)
	}
	defer func() { _ = srv.Close() }()

	// AddrReporter interface check.
	var reporter netplay.AddrReporter = srv
	if _, ok := reporter.RemoteAddr(999); ok {
		t.Fatal("RemoteAddr returned true for unknown peer")
	}

	cli, err := netplay.DialWebSocketWith("ws://"+srv.Addr().String()+"/game", netplay.DialOptions{
		Token:         []byte("secret"),
		ClientVersion: "1.5.0",
	})
	if err != nil {
		t.Fatalf("DialWebSocketWith: %v", err)
	}
	defer func() { _ = cli.Close() }()

	peer := cli.LocalID()
	waitPeers(t, srv, 1, 2*time.Second)

	ap, ok := reporter.RemoteAddr(peer)
	if !ok || !ap.IsValid() || ap.Addr() != netip.MustParseAddr("127.0.0.1") || ap.Port() == 0 {
		t.Fatalf("RemoteAddr(%d) = (%v, %v), want 127.0.0.1:<port>", peer, ap, ok)
	}

	mu.Lock()
	if len(hellos) != 1 || hellos[0].Peer != peer || hellos[0].RemoteAddr != ap || hellos[0].ClientVersion != "1.5.0" {
		mu.Unlock()
		t.Fatalf("VerifyHello = %+v, want Peer=%d RemoteAddr=%v", hellos, peer, ap)
	}
	mu.Unlock()

	// Reconnect resumes the same PeerID on a new client TCP port; RemoteAddr updates to the new port.
	if err := cli.Reconnect(); err != nil {
		t.Fatalf("Reconnect: %v", err)
	}
	if !cli.Resumed() || cli.LocalID() != peer {
		t.Fatalf("expected resumed session with peer %d, got resumed=%v id=%d", peer, cli.Resumed(), cli.LocalID())
	}
	ap2, ok := reporter.RemoteAddr(peer)
	if !ok || ap2.Addr() != netip.MustParseAddr("127.0.0.1") || ap2.Port() == 0 || ap2.Port() == ap.Port() {
		t.Fatalf("RemoteAddr after Reconnect = (%v, %v), want new loopback port != %d", ap2, ok, ap.Port())
	}

	// Clean Close removes the peer and clears RemoteAddr.
	if err := cli.Close(); err != nil {
		t.Fatalf("cli.Close: %v", err)
	}
	waitPeerEvent(t, srv, netplay.PeerLeft, peer, 2*time.Second)
	if _, ok := reporter.RemoteAddr(peer); ok {
		t.Fatal("RemoteAddr returned true after peer left")
	}

	// Closed server returns false.
	if err := srv.Close(); err != nil {
		t.Fatalf("srv.Close: %v", err)
	}
	if _, ok := reporter.RemoteAddr(peer); ok {
		t.Fatal("RemoteAddr returned true after server Close")
	}
}

func TestWebSocketServerPerIPAdmissionControlInVerifyHello(t *testing.T) {
	var mu sync.Mutex
	attemptsByIP := make(map[netip.Addr]int)
	srv, err := netplay.ListenWebSocket("127.0.0.1:0", 1, netplay.Auth{
		VerifyHello: func(h netplay.Hello) error {
			if !h.RemoteAddr.IsValid() {
				return errors.New("missing remote addr")
			}
			mu.Lock()
			defer mu.Unlock()
			attemptsByIP[h.RemoteAddr.Addr()]++
			if attemptsByIP[h.RemoteAddr.Addr()] > 1 {
				return &netplay.RejectError{
					Code:       netplay.RejectBanned,
					Reason:     "rate limited by ip",
					RetryAfter: 10 * time.Second,
				}
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("ListenWebSocket: %v", err)
	}
	defer func() { _ = srv.Close() }()

	cli1, err := netplay.DialWebSocket("ws://"+srv.Addr().String(), nil)
	if err != nil {
		t.Fatalf("first dial: %v", err)
	}
	_ = cli1.Close()

	// A second dial gets a fresh PeerID but shares the same client IP and is rejected.
	_, err = netplay.DialWebSocket("ws://"+srv.Addr().String(), nil)
	var rej *netplay.RejectError
	if !errors.As(err, &rej) || rej.Code != netplay.RejectBanned || rej.Reason != "rate limited by ip" {
		t.Fatalf("second dial err = %v, want RejectBanned", err)
	}
}

func TestUDPServerRemoteAddrVerifyHelloAndResume(t *testing.T) {
	var mu sync.Mutex
	var hellos []netplay.Hello
	srv, err := netplay.ListenUDPServer("127.0.0.1:0", 1, netplay.Auth{
		GracePeriod: 5 * time.Second,
		VerifyHello: func(h netplay.Hello) error {
			mu.Lock()
			hellos = append(hellos, h)
			mu.Unlock()
			return nil
		},
	})
	if err != nil {
		t.Fatalf("ListenUDPServer: %v", err)
	}
	defer func() { _ = srv.Close() }()

	var reporter netplay.AddrReporter = srv
	if _, ok := reporter.RemoteAddr(42); ok {
		t.Fatal("RemoteAddr returned true for unknown UDP peer")
	}

	cli, err := netplay.DialUDPWith(srv.Addr().String(), srv.PublicKey(), netplay.DialOptions{
		Token:         []byte("udp-tok"),
		ClientVersion: "2.1.0",
	})
	if err != nil {
		t.Fatalf("DialUDPWith: %v", err)
	}
	defer func() { _ = cli.Close() }()

	peer := cli.LocalID()
	waitPeers(t, srv, 1, 2*time.Second)

	ap, ok := reporter.RemoteAddr(peer)
	if !ok || !ap.IsValid() || ap.Addr() != netip.MustParseAddr("127.0.0.1") || ap.Port() == 0 {
		t.Fatalf("UDP RemoteAddr(%d) = (%v, %v), want 127.0.0.1:<port>", peer, ap, ok)
	}

	mu.Lock()
	if len(hellos) != 1 || hellos[0].Peer != peer || hellos[0].RemoteAddr != ap || hellos[0].ClientVersion != "2.1.0" {
		mu.Unlock()
		t.Fatalf("UDP VerifyHello = %+v, want Peer=%d RemoteAddr=%v", hellos, peer, ap)
	}
	mu.Unlock()

	// Reconnect opens a new local UDP socket (new ephemeral port) and resumes the session.
	if err := cli.Reconnect(); err != nil {
		t.Fatalf("UDP Reconnect: %v", err)
	}
	if !cli.Resumed() || cli.LocalID() != peer {
		t.Fatalf("UDP Reconnect resumed=%v id=%d, want true/%d", cli.Resumed(), cli.LocalID(), peer)
	}
	ap2, ok := reporter.RemoteAddr(peer)
	if !ok || ap2.Addr() != netip.MustParseAddr("127.0.0.1") || ap2.Port() == 0 || ap2.Port() == ap.Port() {
		t.Fatalf("UDP RemoteAddr after Reconnect = (%v, %v), want new port != %d", ap2, ok, ap.Port())
	}

	// Clean Close emits PeerLeft and clears RemoteAddr.
	if err := cli.Close(); err != nil {
		t.Fatalf("cli.Close: %v", err)
	}
	waitPeerEvent(t, srv, netplay.PeerLeft, peer, 2*time.Second)
	if _, ok := reporter.RemoteAddr(peer); ok {
		t.Fatal("UDP RemoteAddr returned true after peer left")
	}

	// Closed server returns false.
	if err := srv.Close(); err != nil {
		t.Fatalf("srv.Close: %v", err)
	}
	if _, ok := reporter.RemoteAddr(peer); ok {
		t.Fatal("UDP RemoteAddr returned true after server Close")
	}
}

func TestUDPServerGracePeriodClearsRemoteAddr(t *testing.T) {
	now := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	clock := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	srv, err := netplay.ListenUDPServer("127.0.0.1:0", 1, netplay.Auth{
		GracePeriod: 10 * time.Second,
		IdleTimeout: 3 * time.Second,
		Now:         clock,
	})
	if err != nil {
		t.Fatalf("ListenUDPServer: %v", err)
	}
	defer func() { _ = srv.Close() }()

	cli, err := netplay.DialUDP(srv.Addr().String(), srv.PublicKey(), nil)
	if err != nil {
		t.Fatalf("DialUDP: %v", err)
	}
	defer func() { _ = cli.Close() }()
	peer := cli.LocalID()
	waitPeers(t, srv, 1, 2*time.Second)

	if _, ok := srv.RemoteAddr(peer); !ok {
		t.Fatal("expected RemoteAddr while connected")
	}

	// Advance clock past IdleTimeout (inside GracePeriod): RemoteAddr must expire the idle peer and return false.
	clockMu.Lock()
	now = now.Add(4 * time.Second)
	clockMu.Unlock()

	if _, ok := srv.RemoteAddr(peer); ok {
		t.Fatal("RemoteAddr returned true while peer is dropped inside grace period")
	}
}

func TestUDPServerVerifyHelloRejectsByIP(t *testing.T) {
	srv, err := netplay.ListenUDPServer("127.0.0.1:0", 1, netplay.Auth{
		VerifyHello: func(h netplay.Hello) error {
			if h.RemoteAddr.Addr() == netip.MustParseAddr("127.0.0.1") {
				return &netplay.RejectError{Code: netplay.RejectBanned, Reason: "ip blocked"}
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("ListenUDPServer: %v", err)
	}
	defer func() { _ = srv.Close() }()

	_, err = netplay.DialUDP(srv.Addr().String(), srv.PublicKey(), nil)
	var rej *netplay.RejectError
	if !errors.As(err, &rej) || rej.Code != netplay.RejectBanned || rej.Reason != "ip blocked" {
		t.Fatalf("DialUDP err = %v, want RejectBanned ip blocked", err)
	}
}

func TestIPv6RemoteAddrWSAndUDP(t *testing.T) {
	// Check whether IPv6 loopback is available on this host.
	ln, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("IPv6 loopback unavailable: %v", err)
	}
	_ = ln.Close()

	t.Run("WebSocket IPv6", func(t *testing.T) {
		var mu sync.Mutex
		var helloAddr netip.AddrPort
		srv, err := netplay.ListenWebSocket("[::1]:0", 1, netplay.Auth{
			VerifyHello: func(h netplay.Hello) error {
				mu.Lock()
				helloAddr = h.RemoteAddr
				mu.Unlock()
				return nil
			},
		})
		if err != nil {
			t.Fatalf("ListenWebSocket IPv6: %v", err)
		}
		defer func() { _ = srv.Close() }()

		cli, err := netplay.DialWebSocket("ws://"+srv.Addr().String(), nil)
		if err != nil {
			t.Fatalf("DialWebSocket IPv6: %v", err)
		}
		defer func() { _ = cli.Close() }()
		waitPeers(t, srv, 1, 2*time.Second)

		ap, ok := srv.RemoteAddr(cli.LocalID())
		if !ok || ap.Addr() != netip.MustParseAddr("::1") || ap.Port() == 0 {
			t.Fatalf("WS IPv6 RemoteAddr = (%v, %v), want [::1]:<port>", ap, ok)
		}
		mu.Lock()
		gotHello := helloAddr
		mu.Unlock()
		if gotHello != ap {
			t.Fatalf("WS IPv6 VerifyHello RemoteAddr = %v, want %v", gotHello, ap)
		}
	})

	t.Run("UDP IPv6", func(t *testing.T) {
		var mu sync.Mutex
		var helloAddr netip.AddrPort
		srv, err := netplay.ListenUDPServer("[::1]:0", 1, netplay.Auth{
			VerifyHello: func(h netplay.Hello) error {
				mu.Lock()
				helloAddr = h.RemoteAddr
				mu.Unlock()
				return nil
			},
		})
		if err != nil {
			t.Fatalf("ListenUDPServer IPv6: %v", err)
		}
		defer func() { _ = srv.Close() }()

		cli, err := netplay.DialUDP(srv.Addr().String(), srv.PublicKey(), nil)
		if err != nil {
			t.Fatalf("DialUDP IPv6: %v", err)
		}
		defer func() { _ = cli.Close() }()
		waitPeers(t, srv, 1, 2*time.Second)

		ap, ok := srv.RemoteAddr(cli.LocalID())
		if !ok || ap.Addr() != netip.MustParseAddr("::1") || ap.Port() == 0 {
			t.Fatalf("UDP IPv6 RemoteAddr = (%v, %v), want [::1]:<port>", ap, ok)
		}
		mu.Lock()
		gotHello := helloAddr
		mu.Unlock()
		if gotHello != ap {
			t.Fatalf("UDP IPv6 VerifyHello RemoteAddr = %v, want %v", gotHello, ap)
		}
	})
}

func TestAddrReporterWrappersAndUDPTransport(t *testing.T) {
	srv, err := netplay.ListenWebSocket("127.0.0.1:0", 1, netplay.Auth{})
	if err != nil {
		t.Fatalf("ListenWebSocket: %v", err)
	}
	host := netplay.NewListenHost(srv)
	defer func() { _ = host.Close() }()

	var capBuf bytes.Buffer
	captured := netplay.NewCaptureTransport(host.Server(), &capBuf, netplay.CaptureOptions{})
	router := netplay.NewRouter(captured)
	sub := router.Sub(netplay.MessageID(16))

	cli, err := netplay.DialWebSocket("ws://"+srv.Addr().String(), nil)
	if err != nil {
		t.Fatalf("DialWebSocket: %v", err)
	}
	defer func() { _ = cli.Close() }()
	waitPeers(t, srv, 1, 2*time.Second)

	peer := cli.LocalID()
	want, ok := srv.RemoteAddr(peer)
	if !ok || !want.IsValid() {
		t.Fatalf("srv.RemoteAddr(%d) = (%v, %v)", peer, want, ok)
	}

	// ListenServerTransport reports false for the in-process local player and forwards remote peers.
	if _, ok := host.Server().RemoteAddr(host.LocalID()); ok {
		t.Fatal("ListenServerTransport.RemoteAddr returned true for local in-process peer")
	}
	if got, ok := host.Server().RemoteAddr(peer); !ok || got != want {
		t.Fatalf("ListenServerTransport.RemoteAddr(%d) = (%v, %v), want (%v, true)", peer, got, ok, want)
	}
	if got, ok := captured.(netplay.AddrReporter).RemoteAddr(peer); !ok || got != want {
		t.Fatalf("captureTransport.RemoteAddr(%d) = (%v, %v), want (%v, true)", peer, got, ok, want)
	}
	if got, ok := router.RemoteAddr(peer); !ok || got != want {
		t.Fatalf("Router.RemoteAddr(%d) = (%v, %v), want (%v, true)", peer, got, ok, want)
	}
	if got, ok := sub.RemoteAddr(peer); !ok || got != want {
		t.Fatalf("SubTransport.RemoteAddr(%d) = (%v, %v), want (%v, true)", peer, got, ok, want)
	}
	_ = sub.Close()
	if _, ok := sub.RemoteAddr(peer); ok {
		t.Fatal("closed SubTransport.RemoteAddr returned true")
	}

	// Raw peer-to-peer UDPTransport also implements AddrReporter.
	u, err := netplay.ListenUDP("127.0.0.1:0", 1)
	if err != nil {
		t.Fatalf("ListenUDP: %v", err)
	}
	defer func() { _ = u.Close() }()
	if err := u.AddPeer(2, "127.0.0.1:54321"); err != nil {
		t.Fatalf("AddPeer: %v", err)
	}
	if got, ok := u.RemoteAddr(2); !ok || got != netip.MustParseAddrPort("127.0.0.1:54321") {
		t.Fatalf("UDPTransport.RemoteAddr(2) = (%v, %v), want 127.0.0.1:54321", got, ok)
	}
	u.RemovePeer(2)
	if _, ok := u.RemoteAddr(2); ok {
		t.Fatal("UDPTransport.RemoteAddr returned true after RemovePeer")
	}
}

func TestServerConstructorsRejectInvalidTrustedProxies(t *testing.T) {
	badAuth := netplay.Auth{TrustedProxies: []string{"10.0.0.1/99"}}

	if _, err := netplay.ListenWebSocket("127.0.0.1:0", 1, badAuth); err == nil {
		t.Fatal("ListenWebSocket accepted invalid TrustedProxies")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	if _, err := netplay.ServeWebSocket(ln, 1, badAuth); err == nil {
		t.Fatal("ServeWebSocket accepted invalid TrustedProxies")
	}
	if _, err := netplay.ServeWebSocketWith(ln, 1, badAuth, netplay.WebSocketOptions{}); err == nil {
		t.Fatal("ServeWebSocketWith accepted invalid TrustedProxies")
	}
	if _, err := netplay.ListenUDPServer("127.0.0.1:0", 1, badAuth); err == nil {
		t.Fatal("ListenUDPServer accepted invalid TrustedProxies")
	}
}
