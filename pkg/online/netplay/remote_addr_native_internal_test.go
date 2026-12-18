//go:build !js

package netplay

import (
	"bufio"
	stdnet "net"
	"net/http"
	"net/netip"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/wsproto"
)

// dialWSWithHeaders opens a raw WebSocket connection to srv with custom HTTP upgrade headers and completes the netplay v2 hello handshake, returning the assigned peer ID, local TCP AddrPort, and open conn.
func dialWSWithHeaders(t *testing.T, addr string, headers http.Header) (PeerID, netip.AddrPort, stdnet.Conn) {
	t.Helper()
	conn, err := stdnet.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatalf("tcp dial %s: %v", addr, err)
	}
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	br := bufio.NewReader(conn)
	u, err := url.Parse("ws://" + addr + "/game")
	if err != nil {
		_ = conn.Close()
		t.Fatalf("url.Parse: %v", err)
	}
	if _, _, err := wsproto.ClientUpgradeWithExtensions(conn, br, u, headers, nil, nil); err != nil {
		_ = conn.Close()
		t.Fatalf("ClientUpgradeWithExtensions: %v", err)
	}
	h, err := newHello([]byte("tok"), resumeState{}, "1.0.0")
	if err != nil {
		_ = conn.Close()
		t.Fatalf("newHello: %v", err)
	}
	if err := writeWSFrame(conn, wsOpBinary, true, encodeHello(h, 0)); err != nil {
		_ = conn.Close()
		t.Fatalf("write hello: %v", err)
	}
	fin, op, payload, _, err := readWSFrameLimit(br, wsMaxReplyFrame)
	if err != nil || !fin || op != wsOpBinary {
		_ = conn.Close()
		t.Fatalf("read welcome: fin=%v op=%d err=%v", fin, op, err)
	}
	w, err := acceptServerHandshake(payload, h.nonce)
	if err != nil {
		_ = conn.Close()
		t.Fatalf("acceptServerHandshake: %v", err)
	}
	_ = conn.SetDeadline(time.Time{})
	return w.peer, addrPortFromNetAddr(conn.LocalAddr()), conn
}

func TestWebSocketServerTrustedProxies(t *testing.T) {
	t.Run("default ignores spoofed headers", func(t *testing.T) {
		var mu sync.Mutex
		var seen []Hello
		srv, err := ListenWebSocket("127.0.0.1:0", 1, Auth{
			VerifyHello: func(h Hello) error {
				mu.Lock()
				seen = append(seen, h)
				mu.Unlock()
				return nil
			},
		})
		if err != nil {
			t.Fatalf("ListenWebSocket: %v", err)
		}
		defer func() { _ = srv.Close() }()

		hdr := make(http.Header)
		hdr.Set("X-Forwarded-For", "203.0.113.99")
		hdr.Set("Forwarded", "for=203.0.113.88")
		peer, localAP, conn := dialWSWithHeaders(t, srv.Addr().String(), hdr)
		defer func() { _ = conn.Close() }()

		got, ok := srv.RemoteAddr(peer)
		if !ok || got != localAP {
			t.Fatalf("RemoteAddr(%d) = (%v, %v), want (%v, true)", peer, got, ok, localAP)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(seen) != 1 || seen[0].RemoteAddr != localAP {
			t.Fatalf("VerifyHello saw %+v, want RemoteAddr=%v", seen, localAP)
		}
	})

	t.Run("untrusted immediate peer ignores spoofed headers", func(t *testing.T) {
		var mu sync.Mutex
		var seen Hello
		srv, err := ListenWebSocket("127.0.0.1:0", 1, Auth{
			TrustedProxies: []string{"192.0.2.0/24", "fc00::/7"},
			VerifyHello: func(h Hello) error {
				mu.Lock()
				seen = h
				mu.Unlock()
				return nil
			},
		})
		if err != nil {
			t.Fatalf("ListenWebSocket: %v", err)
		}
		defer func() { _ = srv.Close() }()

		hdr := make(http.Header)
		hdr.Set("X-Forwarded-For", "203.0.113.99")
		hdr.Set("Forwarded", `for="203.0.113.88:12345"`)
		peer, localAP, conn := dialWSWithHeaders(t, srv.Addr().String(), hdr)
		defer func() { _ = conn.Close() }()

		got, ok := srv.RemoteAddr(peer)
		if !ok || got != localAP {
			t.Fatalf("RemoteAddr(%d) = (%v, %v), want (%v, true)", peer, got, ok, localAP)
		}
		mu.Lock()
		defer mu.Unlock()
		if seen.RemoteAddr != localAP {
			t.Fatalf("VerifyHello RemoteAddr = %v, want %v", seen.RemoteAddr, localAP)
		}
	})

	t.Run("trusted proxy honors XFF and Forwarded right-to-left", func(t *testing.T) {
		proxies := []string{"127.0.0.1", "10.0.0.0/8"}
		var mu sync.Mutex
		seenByPeer := make(map[PeerID]netip.AddrPort)
		srv, err := ListenWebSocket("127.0.0.1:0", 1, Auth{
			TrustedProxies: proxies,
			VerifyHello: func(h Hello) error {
				mu.Lock()
				seenByPeer[h.Peer] = h.RemoteAddr
				mu.Unlock()
				return nil
			},
		})
		if err != nil {
			t.Fatalf("ListenWebSocket: %v", err)
		}
		defer func() { _ = srv.Close() }()

		// Mutating the caller's slice after construction must not affect the server.
		proxies[0] = "198.51.100.1"

		cases := []struct {
			name string
			hdr  http.Header
			want func(localAP netip.AddrPort) netip.AddrPort
		}{
			{
				name: "XFF strips trusted hop and ignores spoofed left",
				hdr:  http.Header{"X-Forwarded-For": []string{"1.1.1.1, 203.0.113.50, 10.2.3.4"}},
				want: func(netip.AddrPort) netip.AddrPort { return netip.MustParseAddrPort("203.0.113.50:0") },
			},
			{
				name: "XFF multiple header lines right-to-left",
				hdr:  http.Header{"X-Forwarded-For": []string{"1.2.3.4, 2001:db8::55", "10.9.8.7"}},
				want: func(netip.AddrPort) netip.AddrPort { return netip.MustParseAddrPort("[2001:db8::55]:0") },
			},
			{
				name: "Forwarded IPv6 with port takes precedence over XFF",
				hdr: http.Header{
					"Forwarded":       []string{`for=1.2.3.4, for="[2001:db8::42]:54321";proto=https, for=10.5.6.7`},
					"X-Forwarded-For": []string{"198.51.100.77"},
				},
				want: func(netip.AddrPort) netip.AddrPort { return netip.MustParseAddrPort("[2001:db8::42]:54321") },
			},
			{
				name: "malformed Forwarded fails closed to immediate socket peer",
				hdr: http.Header{
					"Forwarded":       []string{"for=unknown"},
					"X-Forwarded-For": []string{"198.51.100.77"},
				},
				want: func(localAP netip.AddrPort) netip.AddrPort { return localAP },
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				peer, localAP, conn := dialWSWithHeaders(t, srv.Addr().String(), tc.hdr)
				defer func() { _ = conn.Close() }()

				want := tc.want(localAP)
				got, ok := srv.RemoteAddr(peer)
				if !ok || got != want {
					t.Fatalf("RemoteAddr(%d) = (%v, %v), want (%v, true)", peer, got, ok, want)
				}
				mu.Lock()
				helloAddr := seenByPeer[peer]
				mu.Unlock()
				if helloAddr != want {
					t.Fatalf("VerifyHello RemoteAddr = %v, want %v", helloAddr, want)
				}
			})
		}
	})

	t.Run("concurrent trusted-proxy handshakes under race", func(t *testing.T) {
		var mu sync.Mutex
		seenByPeer := make(map[PeerID]netip.AddrPort)
		srv, err := ListenWebSocket("127.0.0.1:0", 1, Auth{
			TrustedProxies: []string{"127.0.0.0/8", "10.0.0.0/8"},
			VerifyHello: func(h Hello) error {
				mu.Lock()
				seenByPeer[h.Peer] = h.RemoteAddr
				mu.Unlock()
				return nil
			},
		})
		if err != nil {
			t.Fatalf("ListenWebSocket: %v", err)
		}
		defer func() { _ = srv.Close() }()

		const workers = 8
		var wg sync.WaitGroup
		wg.Add(workers)
		for i := range workers {
			go func(idx int) {
				defer wg.Done()
				ip := netip.AddrFrom4([4]byte{203, 0, 113, byte(10 + idx)})
				want := netip.AddrPortFrom(ip, 0)
				hdr := http.Header{"X-Forwarded-For": []string{"1.1.1.1, " + ip.String() + ", 10.0.0.1"}}
				peer, _, conn := dialWSWithHeaders(t, srv.Addr().String(), hdr)
				defer func() { _ = conn.Close() }()
				got, ok := srv.RemoteAddr(peer)
				if !ok || got != want {
					t.Errorf("worker %d: RemoteAddr(%d) = (%v, %v), want (%v, true)", idx, peer, got, ok, want)
				}
				mu.Lock()
				helloAddr := seenByPeer[peer]
				mu.Unlock()
				if helloAddr != want {
					t.Errorf("worker %d: VerifyHello RemoteAddr = %v, want %v", idx, helloAddr, want)
				}
			}(i)
		}
		wg.Wait()
	})
}

func TestWebTransportServerRemoteAddrAndTrustedProxies(t *testing.T) {
	var mu sync.Mutex
	seenByPeer := make(map[PeerID]netip.AddrPort)
	srv, rawURL, opts := listenWT(t, Auth{
		TrustedProxies: []string{"127.0.0.1", "10.0.0.0/8"},
		VerifyHello: func(h Hello) error {
			mu.Lock()
			seenByPeer[h.Peer] = h.RemoteAddr
			mu.Unlock()
			return nil
		},
	}, nil)

	// Without forwarded headers, immediate loopback peer is reported.
	direct, err := DialWebTransport(rawURL, []byte("tok"), opts)
	if err != nil {
		t.Fatalf("DialWebTransport direct: %v", err)
	}
	directID := direct.LocalID()
	directAP, ok := srv.RemoteAddr(directID)
	if !ok || directAP.Addr() != netip.MustParseAddr("127.0.0.1") || directAP.Port() == 0 {
		t.Fatalf("direct RemoteAddr = (%v, %v), want 127.0.0.1:<port>", directAP, ok)
	}
	mu.Lock()
	directHello := seenByPeer[directID]
	mu.Unlock()
	if directHello != directAP {
		t.Fatalf("direct VerifyHello RemoteAddr = %v, want %v", directHello, directAP)
	}
	_ = direct.Close()

	// With Forwarded header from trusted proxy, forwarded client address is resolved.
	proxied, err := dialWebTransport(rawURL, DialOptions{Token: []byte("tok")}, opts, wtDialConfig{
		headers: http.Header{"Forwarded": []string{`for="203.0.113.77:60000", for=10.1.2.3`}},
		idle:    wtClientIdle,
		ping:    wtClientPing,
	})
	if err != nil {
		t.Fatalf("dialWebTransport proxied: %v", err)
	}
	defer func() { _ = proxied.Close() }()
	want := netip.MustParseAddrPort("203.0.113.77:60000")
	got, ok := srv.RemoteAddr(proxied.LocalID())
	if !ok || got != want {
		t.Fatalf("proxied RemoteAddr = (%v, %v), want (%v, true)", got, ok, want)
	}
	mu.Lock()
	proxiedHello := seenByPeer[proxied.LocalID()]
	mu.Unlock()
	if proxiedHello != want {
		t.Fatalf("proxied VerifyHello RemoteAddr = %v, want %v", proxiedHello, want)
	}
}
