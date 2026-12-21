//go:build !js

package netplay

import (
	"bufio"
	"errors"
	"io"
	stdnet "net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestWebSocketPreAuthFloodThrottlesBeforeVerifyWithoutStarvingOtherIPs(t *testing.T) {
	var clockMu sync.Mutex
	now := time.Unix(1_000_000, 0)
	nowFn := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}

	var verifyCalls atomic.Int32
	srv, err := ListenWebSocket("127.0.0.1:0", 1, Auth{
		TrustedProxies: []string{"127.0.0.1"},
		PreAuth: PreAuthLimits{
			HandshakesPerSecondPerIP: 2,
			BurstHandshakesPerIP:     2,
			MaxConcurrentHandshakes:  16,
		},
		Now: nowFn,
		VerifyHello: func(h Hello) error {
			verifyCalls.Add(1)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("ListenWebSocket: %v", err)
	}
	defer func() { _ = srv.Close() }()

	// Attacker IP 203.0.113.10 floods 20 upgrade requests behind the trusted proxy.
	// Only the burst of 2 should pass pre-auth; the remaining 18 get HTTP 429 before Auth.Verify.
	dialForwarded := func(clientIP string) (int, error) {
		conn, err := stdnet.DialTimeout("tcp", srv.Addr().String(), 2*time.Second)
		if err != nil {
			return 0, err
		}
		defer func() { _ = conn.Close() }()
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		req := "GET / HTTP/1.1\r\n" +
			"Host: localhost\r\n" +
			"Upgrade: websocket\r\n" +
			"Connection: Upgrade\r\n" +
			"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n" +
			"Sec-WebSocket-Version: 13\r\n" +
			"X-Forwarded-For: " + clientIP + "\r\n\r\n"
		if _, err := io.WriteString(conn, req); err != nil {
			return 0, err
		}
		resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			return 0, err
		}
		return resp.StatusCode, nil
	}

	var upgraded, throttled int
	for range 20 {
		code, err := dialForwarded("203.0.113.10")
		if err != nil {
			t.Fatalf("attacker dial: %v", err)
		}
		switch code {
		case http.StatusSwitchingProtocols:
			upgraded++
		case http.StatusTooManyRequests:
			throttled++
		default:
			t.Fatalf("unexpected attacker status %d", code)
		}
	}
	if upgraded != 2 || throttled != 18 {
		t.Fatalf("attacker upgraded=%d throttled=%d, want 2 and 18", upgraded, throttled)
	}
	if n := verifyCalls.Load(); n != 0 {
		t.Fatalf("VerifyHello ran %d times during upgrade-only flood, want 0", n)
	}

	// A legitimate client from a different IP (198.51.100.20) is completely unstarved.
	code, err := dialForwarded("198.51.100.20")
	if err != nil {
		t.Fatalf("legitimate dial: %v", err)
	}
	if code != http.StatusSwitchingProtocols {
		t.Fatalf("legitimate client status = %d, want 101 Switching Protocols", code)
	}
	if st := srv.PreAuthStats(); st.RateLimited < 18 {
		t.Fatalf("PreAuthStats.RateLimited = %d, want >= 18", st.RateLimited)
	}
}

func TestWebSocketPreAuthMaxConcurrentHandshakesAndDirectRateLimit(t *testing.T) {
	var verifyCalls atomic.Int32
	srv, err := ListenWebSocket("127.0.0.1:0", 1, Auth{
		PreAuth: PreAuthLimits{
			MaxConcurrentHandshakes: 2,
		},
		Verify: countingVerify(&verifyCalls),
	})
	if err != nil {
		t.Fatalf("ListenWebSocket: %v", err)
	}
	defer func() { _ = srv.Close() }()

	// Open 2 silent TCP sockets that hold both pre-auth handshake slots.
	held := make([]stdnet.Conn, 2)
	for i := range held {
		c, err := stdnet.DialTimeout("tcp", srv.Addr().String(), 2*time.Second)
		if err != nil {
			t.Fatalf("hold %d: %v", i, err)
		}
		held[i] = c
	}
	defer func() {
		for _, c := range held {
			if c != nil {
				_ = c.Close()
			}
		}
	}()

	// Wait until both slots are active in the accept loop.
	deadline := time.Now().Add(2 * time.Second)
	for srv.PreAuthStats().ActiveHandshakes < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := srv.PreAuthStats().ActiveHandshakes; got != 2 {
		t.Fatalf("ActiveHandshakes = %d, want 2", got)
	}

	// A 3rd client is rejected immediately at acceptLoop before Auth.Verify.
	if _, err := DialWebSocket("ws://"+srv.Addr().String(), []byte("tok")); err == nil {
		t.Fatal("3rd concurrent handshake succeeded, want rejection")
	}
	if verifyCalls.Load() != 0 {
		t.Fatalf("Verify called %d times, want 0", verifyCalls.Load())
	}
	if srv.PreAuthStats().ConcurrentLimited == 0 {
		t.Fatal("ConcurrentLimited = 0, want > 0")
	}

	// Closing one stalled socket frees a slot so a real client connects cleanly.
	_ = held[0].Close()
	held[0] = nil
	deadline = time.Now().Add(2 * time.Second)
	for srv.PreAuthStats().ActiveHandshakes >= 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}

	cli, err := DialWebSocket("ws://"+srv.Addr().String(), []byte("tok"))
	if err != nil {
		t.Fatalf("real client after freeing slot: %v", err)
	}
	defer func() { _ = cli.Close() }()
	if verifyCalls.Load() != 1 {
		t.Fatalf("Verify called %d times, want 1", verifyCalls.Load())
	}
}

func TestWebSocketPreAuthMaxActivePerIPAndDynamicBanlist(t *testing.T) {
	srv, err := ListenWebSocket("127.0.0.1:0", 1, Auth{
		PreAuth: PreAuthLimits{
			MaxActivePerIP: 2,
		},
	})
	if err != nil {
		t.Fatalf("ListenWebSocket: %v", err)
	}
	defer func() { _ = srv.Close() }()

	c1, err := DialWebSocket("ws://"+srv.Addr().String(), nil)
	if err != nil {
		t.Fatalf("client 1: %v", err)
	}
	defer func() { _ = c1.Close() }()
	c2, err := DialWebSocket("ws://"+srv.Addr().String(), nil)
	if err != nil {
		t.Fatalf("client 2: %v", err)
	}
	defer func() { _ = c2.Close() }()

	// 3rd simultaneous connection from 127.0.0.1 hits MaxActivePerIP.
	if _, err := DialWebSocket("ws://"+srv.Addr().String(), nil); err == nil {
		t.Fatal("3rd active connection from same IP succeeded, want rejection")
	}
	if srv.PreAuthStats().ActivePerIPLimited == 0 {
		t.Fatal("ActivePerIPLimited = 0, want > 0")
	}

	// Kicking client 1 frees its active slot immediately.
	if err := c1.Close(); err != nil {
		t.Fatalf("Close c1: %v", err)
	}
	c3, err := DialWebSocket("ws://"+srv.Addr().String(), nil)
	if err != nil {
		t.Fatalf("client 3 after kick: %v", err)
	}
	defer func() { _ = c3.Close() }()

	// Dynamic CIDR ban blocks 127.0.0.0/8 before handshake.
	if err := srv.Ban("127.0.0.0/8"); err != nil {
		t.Fatalf("Ban CIDR: %v", err)
	}
	if !srv.IsBanned(netip.MustParseAddr("127.0.0.1")) {
		t.Fatal("expected 127.0.0.1 to be banned")
	}
	if err := srv.Kick(c2.LocalID(), "bye"); err != nil {
		t.Fatalf("Kick c2: %v", err)
	}
	if _, err := DialWebSocket("ws://"+srv.Addr().String(), nil); err == nil {
		t.Fatal("banned IP connected, want refusal")
	}
	if srv.PreAuthStats().Banned == 0 {
		t.Fatal("PreAuthStats.Banned = 0, want > 0")
	}

	// Unban restores access.
	if err := srv.Unban("127.0.0.0/8"); err != nil {
		t.Fatalf("Unban CIDR: %v", err)
	}
	c4, err := DialWebSocket("ws://"+srv.Addr().String(), nil)
	if err != nil {
		t.Fatalf("client 4 after unban: %v", err)
	}
	defer func() { _ = c4.Close() }()
}

func TestWebSocketPreAuthReplaceOldSameIP(t *testing.T) {
	srv, err := ListenWebSocket("127.0.0.1:0", 1, Auth{
		PreAuth:        PreAuthLimits{MaxActivePerIP: 2},
		DuplicateLogin: ReplaceOld,
		Identify: func(_ PeerID, token []byte) (string, error) {
			return string(token), nil
		},
	})
	if err != nil {
		t.Fatalf("ListenWebSocket: %v", err)
	}
	defer func() { _ = srv.Close() }()

	c1, err := DialWebSocket("ws://"+srv.Addr().String(), []byte("alice"))
	if err != nil {
		t.Fatalf("alice 1: %v", err)
	}
	defer func() { _ = c1.Close() }()

	// Second login for "alice" from the same IP replaces alice 1 without leaking an active-IP slot.
	c2, err := DialWebSocket("ws://"+srv.Addr().String(), []byte("alice"))
	if err != nil {
		t.Fatalf("alice 2 (ReplaceOld): %v", err)
	}
	defer func() { _ = c2.Close() }()

	// "bob" from the same IP still fits in the 2nd slot (proving active count stayed 1 after ReplaceOld).
	c3, err := DialWebSocket("ws://"+srv.Addr().String(), []byte("bob"))
	if err != nil {
		t.Fatalf("bob after ReplaceOld: %v", err)
	}
	defer func() { _ = c3.Close() }()

	// "carol" exceeds MaxActivePerIP == 2 and is rejected.
	if _, err := DialWebSocket("ws://"+srv.Addr().String(), []byte("carol")); err == nil {
		t.Fatal("carol succeeded past MaxActivePerIP == 2")
	}
	if srv.PreAuthStats().ActivePerIPLimited == 0 {
		t.Fatal("ActivePerIPLimited = 0, want > 0")
	}
}

func TestPreAuthSetLimitsTrimsExcessBucketsAndLRU(t *testing.T) {
	now := time.Unix(1000, 0)
	lim := newPreAuthLimiter(PreAuthLimits{
		HandshakesPerSecondPerIP: 1,
		BurstHandshakesPerIP:     1,
		MaxTrackedIPs:            20,
	}, func() time.Time { return now })

	for i := range 20 {
		addr := netip.AddrFrom4([4]byte{198, 51, 100, byte(i + 1)})
		if lim.tryBeginHandshake(addr) != preAuthAllow {
			t.Fatalf("initial IP %s rejected", addr)
		}
		lim.releaseSlot()
	}
	if got := len(lim.buckets); got != 20 {
		t.Fatalf("bucket count = %d, want 20", got)
	}

	// Lowering MaxTrackedIPs via setLimits immediately trims excess buckets.
	if err := lim.setLimits(PreAuthLimits{
		HandshakesPerSecondPerIP: 1,
		BurstHandshakesPerIP:     1,
		MaxTrackedIPs:            5,
	}); err != nil {
		t.Fatalf("setLimits: %v", err)
	}
	if got := len(lim.buckets); got != 5 {
		t.Fatalf("trimmed bucket count = %d, want 5", got)
	}
}

func TestUDPServerPreAuthValidCookieFloodAndBanlist(t *testing.T) {
	var clockMu sync.Mutex
	now := time.Unix(2_000_000, 0)
	nowFn := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}

	var verifyCalls atomic.Int32
	srv := listenUDPServer(t, Auth{
		MaxPeers: 64,
		Now:      nowFn,
		PreAuth: PreAuthLimits{
			HandshakesPerSecondPerIP: 2,
			BurstHandshakesPerIP:     2,
		},
		Verify: countingVerify(&verifyCalls),
	})

	// Collect 15 valid cookies first, then flood all 15 valid-cookie Noise hellos in a burst;
	// only the burst of 2 should reach Verify/Noise DH.
	raw := dialRawUDP(t, srv)
	defer func() { _ = raw.Close() }()
	hellos := make([][]byte, 15)
	for i := range hellos {
		h, err := newHello([]byte("tok"), resumeState{}, "")
		if err != nil {
			t.Fatal(err)
		}
		hellos[i], _ = cookieHello(t, raw, srv, h)
	}
	for _, dgram := range hellos {
		if _, err := raw.Write(dgram); err != nil {
			t.Fatalf("write hello: %v", err)
		}
	}

	deadline := time.Now().Add(2 * time.Second)
	for srv.PreAuthStats().RateLimited < 13 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := verifyCalls.Load(); got > 2 {
		t.Fatalf("Verify called %d times under valid-cookie flood, want <= 2", got)
	}
	if st := srv.PreAuthStats(); st.RateLimited < 13 {
		t.Fatalf("UDP PreAuthStats.RateLimited = %d, want >= 13", st.RateLimited)
	}

	// Advancing the clock refills the bucket so a legitimate client succeeds.
	clockMu.Lock()
	now = now.Add(2 * time.Second)
	clockMu.Unlock()

	cli, err := DialUDP(srv.Addr().String(), srv.PublicKey(), []byte("tok"))
	if err != nil {
		t.Fatalf("legitimate DialUDP after refill: %v", err)
	}
	defer func() { _ = cli.Close() }()

	// Dynamic ban drops hellos before cookie generation or Verify.
	if err := srv.Ban("127.0.0.1"); err != nil {
		t.Fatalf("Ban: %v", err)
	}
	bannedRaw := dialRawUDP(t, srv)
	defer func() { _ = bannedRaw.Close() }()
	beforeVerify := verifyCalls.Load()
	h, _ := newHello([]byte("tok"), resumeState{}, "")
	req := encodeUDPCookieRequest(h.nonce)
	if _, err := bannedRaw.Write(req); err != nil {
		t.Fatalf("write banned cookie req: %v", err)
	}
	_ = bannedRaw.SetReadDeadline(time.Now().Add(80 * time.Millisecond))
	var buf [256]byte
	if n, err := bannedRaw.Read(buf[:]); err == nil && n > 0 {
		t.Fatalf("banned UDP IP received %d-byte reply, want silent drop", n)
	}
	if srv.PreAuthStats().Banned == 0 {
		t.Fatal("UDP PreAuthStats.Banned = 0, want > 0")
	}
	if verifyCalls.Load() != beforeVerify {
		t.Fatal("Verify ran for banned UDP IP")
	}
}

func TestUDPServerPreAuthFloodDoesNotStarveOtherIP(t *testing.T) {
	// Use an in-memory multi-IP PacketConn so two distinct client IPs talk to one UDPServer deterministically.
	var clockMu sync.Mutex
	now := time.Unix(3_000_000, 0)
	nowFn := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}

	pc := newVirtualPacketConn()
	var verifyCalls atomic.Int32
	srv, err := NewUDPServer(pc, 1, Auth{
		MaxPeers: 64,
		Now:      nowFn,
		PreAuth: PreAuthLimits{
			HandshakesPerSecondPerIP: 1,
			BurstHandshakesPerIP:     1,
		},
		Verify: countingVerify(&verifyCalls),
	})
	if err != nil {
		t.Fatalf("NewUDPServer: %v", err)
	}
	defer func() { _ = srv.Close() }()

	attacker := &stdnet.UDPAddr{IP: stdnet.IPv4(203, 0, 113, 10), Port: 40001}
	legit := &stdnet.UDPAddr{IP: stdnet.IPv4(198, 51, 100, 20), Port: 40002}

	exchange := func(from *stdnet.UDPAddr, dgram []byte) ([]byte, bool) {
		pc.inject(from, dgram)
		return pc.recvReply(from, 150*time.Millisecond)
	}

	// Attacker fetches 10 valid cookies, then floods all 10 valid-cookie hellos; only 1 passes pre-auth.
	attackerHellos := make([][]byte, 10)
	for i := range attackerHellos {
		h, _ := newHello([]byte("atk"), resumeState{}, "")
		reply, ok := exchange(attacker, encodeUDPCookieRequest(h.nonce))
		if !ok {
			t.Fatal("attacker cookie request got no reply")
		}
		cookie, ok := decodeUDPCookie(reply, h.nonce)
		if !ok {
			t.Fatalf("unexpected reply %x", reply)
		}
		dgram, _, err := encodeUDPHelloV2(srv.PublicKey(), h, cookie)
		if err != nil {
			t.Fatal(err)
		}
		attackerHellos[i] = dgram
	}
	for _, dgram := range attackerHellos {
		pc.inject(attacker, dgram)
	}
	deadline := time.Now().Add(2 * time.Second)
	for srv.PreAuthStats().RateLimited < 9 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := verifyCalls.Load(); got != 1 {
		t.Fatalf("Verify calls after attacker flood = %d, want 1", got)
	}

	// Legitimate IP completes cookie + Noise hello immediately without starvation.
	h, _ := newHello([]byte("legit"), resumeState{}, "")
	cookieReply, ok := exchange(legit, encodeUDPCookieRequest(h.nonce))
	if !ok {
		t.Fatal("legitimate cookie request got no reply")
	}
	cookie, ok := decodeUDPCookie(cookieReply, h.nonce)
	if !ok {
		t.Fatal("legitimate cookie decode failed")
	}
	dgram, init, err := encodeUDPHelloV2(srv.PublicKey(), h, cookie)
	if err != nil {
		t.Fatal(err)
	}
	welcomeReply, ok := exchange(legit, dgram)
	if !ok {
		t.Fatal("legitimate hello got no welcome")
	}
	w, _, _, err := acceptUDPServerHandshakeV2(init, h.nonce, welcomeReply)
	if err != nil || w.peer == 0 {
		t.Fatalf("legitimate welcome decode = (%+v, %v)", w, err)
	}
	if got := verifyCalls.Load(); got != 2 {
		t.Fatalf("Verify calls after legitimate join = %d, want 2", got)
	}
}

func TestWebTransportServerPreAuthBanAndRateLimit(t *testing.T) {
	var verifyCalls atomic.Int32
	srv, url, opts := listenWT(t, Auth{
		PreAuth: PreAuthLimits{
			HandshakesPerSecondPerIP: 1,
			BurstHandshakesPerIP:     1,
			MaxActivePerIP:           1,
		},
		Verify: countingVerify(&verifyCalls),
	}, nil)

	c1, err := DialWebTransport(url, []byte("tok"), opts)
	if err != nil {
		t.Fatalf("first DialWebTransport: %v", err)
	}
	defer func() { _ = c1.Close() }()

	// Second dial immediately hits MaxActivePerIP or rate limit before Auth.Verify.
	if _, err := DialWebTransport(url, []byte("tok"), opts); err == nil {
		t.Fatal("second WebTransport dial succeeded past pre-auth limit")
	}
	if verifyCalls.Load() != 1 {
		t.Fatalf("Verify called %d times, want 1", verifyCalls.Load())
	}
	st := srv.PreAuthStats()
	if st.ActivePerIPLimited+st.RateLimited == 0 {
		t.Fatalf("expected pre-auth rejection counter > 0, got %+v", st)
	}

	// Dynamic ban blocks upgrades with 403 before Auth.Verify.
	if err := srv.Ban("127.0.0.1"); err != nil {
		t.Fatalf("Ban: %v", err)
	}
	if err := c1.Close(); err != nil {
		t.Fatalf("Close c1: %v", err)
	}
	if _, err := DialWebTransport(url, []byte("tok"), opts); err == nil {
		t.Fatal("banned WebTransport IP connected, want 403 refusal")
	}
	if srv.PreAuthStats().Banned == 0 {
		t.Fatal("WebTransport PreAuthStats.Banned = 0, want > 0")
	}
	if verifyCalls.Load() != 1 {
		t.Fatalf("Verify called %d times after ban, want 1", verifyCalls.Load())
	}
}

func TestPreAuthLimitsValidation(t *testing.T) {
	for name, limits := range map[string]PreAuthLimits{
		"negative rate":       {HandshakesPerSecondPerIP: -1},
		"negative burst":      {BurstHandshakesPerIP: -1},
		"negative concurrent": {MaxConcurrentHandshakes: -1},
		"negative active":     {MaxActivePerIP: -1},
		"negative tracked":    {MaxTrackedIPs: -1},
		"bad ban ip":          {BannedIPs: []string{"not-an-ip"}},
		"bad ban cidr":        {BannedIPs: []string{"10.0.0.0/99"}},
		"zoned ipv6":          {BannedIPs: []string{"fe80::1%eth0"}},
	} {
		if err := limits.Validate(); err == nil {
			t.Errorf("%s: Validate accepted invalid limits %+v", name, limits)
		}
	}
	if err := (PreAuthLimits{
		HandshakesPerSecondPerIP: 5,
		BurstHandshakesPerIP:     10,
		MaxConcurrentHandshakes:  32,
		MaxActivePerIP:           4,
		BannedIPs:                []string{"203.0.113.5", "198.51.100.0/24", "::ffff:192.0.2.1"},
	}).Validate(); err != nil {
		t.Fatalf("valid limits rejected: %v", err)
	}
}

func FuzzPreAuthBanAndRateLimit(f *testing.F) {
	f.Add("127.0.0.1", "127.0.0.0/8", uint8(1), uint8(2))
	f.Add("2001:db8::1", "2001:db8::/32", uint8(5), uint8(3))
	f.Add("not-valid", "::ffff:192.0.2.1/120", uint8(0), uint8(0))
	f.Fuzz(func(t *testing.T, ipStr, banStr string, burst, maxActive uint8) {
		now := time.Unix(1000, 0)
		lim := newPreAuthLimiter(PreAuthLimits{
			HandshakesPerSecondPerIP: float64(burst),
			BurstHandshakesPerIP:     float64(burst),
			MaxConcurrentHandshakes:  int(maxActive) + 1,
			MaxActivePerIP:           int(maxActive),
			MaxTrackedIPs:            8,
		}, func() time.Time { return now })
		_ = lim.ban(banStr)
		if addr, err := netip.ParseAddr(strings.TrimSpace(ipStr)); err == nil {
			_ = lim.isBanned(addr)
			if lim.tryBeginHandshake(addr) == preAuthAllow {
				lim.releaseSlot()
			}
		}
		_ = lim.unban(banStr)
	})
}

// virtualPacketConn is a minimal in-memory net.PacketConn supporting arbitrary
// distinct client source addresses for deterministic multi-IP UDP pre-auth tests.
type virtualPacketConn struct {
	in     chan virtualDatagram
	mu     sync.Mutex
	out    map[string]chan []byte
	closed bool
	closeC chan struct{}
}

type virtualDatagram struct {
	from stdnet.Addr
	data []byte
}

func newVirtualPacketConn() *virtualPacketConn {
	return &virtualPacketConn{
		in:     make(chan virtualDatagram, 128),
		out:    make(map[string]chan []byte),
		closeC: make(chan struct{}),
	}
}

func (v *virtualPacketConn) inject(from stdnet.Addr, data []byte) {
	cp := make([]byte, len(data))
	copy(cp, data)
	select {
	case v.in <- virtualDatagram{from: from, data: cp}:
	case <-v.closeC:
	}
}

func (v *virtualPacketConn) outChan(addr stdnet.Addr) chan []byte {
	v.mu.Lock()
	defer v.mu.Unlock()
	ch := v.out[addr.String()]
	if ch == nil {
		ch = make(chan []byte, 32)
		v.out[addr.String()] = ch
	}
	return ch
}

func (v *virtualPacketConn) recvReply(addr stdnet.Addr, timeout time.Duration) ([]byte, bool) {
	ch := v.outChan(addr)
	select {
	case b := <-ch:
		return b, true
	case <-time.After(timeout):
		return nil, false
	}
}

func (v *virtualPacketConn) ReadFrom(p []byte) (int, stdnet.Addr, error) {
	select {
	case dg := <-v.in:
		n := copy(p, dg.data)
		return n, dg.from, nil
	case <-v.closeC:
		return 0, nil, errors.New("closed")
	}
}

func (v *virtualPacketConn) WriteTo(p []byte, addr stdnet.Addr) (int, error) {
	cp := make([]byte, len(p))
	copy(cp, p)
	ch := v.outChan(addr)
	select {
	case ch <- cp:
	default:
	}
	return len(p), nil
}

func (v *virtualPacketConn) Close() error {
	v.mu.Lock()
	if !v.closed {
		v.closed = true
		close(v.closeC)
	}
	v.mu.Unlock()
	return nil
}

func (v *virtualPacketConn) LocalAddr() stdnet.Addr {
	return &stdnet.UDPAddr{IP: stdnet.IPv4(127, 0, 0, 1), Port: 9999}
}
func (v *virtualPacketConn) SetDeadline(time.Time) error      { return nil }
func (v *virtualPacketConn) SetReadDeadline(time.Time) error  { return nil }
func (v *virtualPacketConn) SetWriteDeadline(time.Time) error { return nil }
