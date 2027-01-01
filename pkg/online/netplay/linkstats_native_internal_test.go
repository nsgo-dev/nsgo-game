//go:build !js

package netplay

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math"
	"math/big"
	stdnet "net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var (
	_ LinkReporter = (*LoopbackTransport)(nil)
	_ LinkReporter = (*RelayTransport)(nil)
	_ LinkReporter = (*Router)(nil)
	_ LinkReporter = (*SubTransport)(nil)
	_ LinkReporter = (*UDPTransport)(nil)
	_ LinkReporter = (*UDPServer)(nil)
	_ LinkReporter = (*UDPClient)(nil)
	_ LinkReporter = (*WebSocketTransport)(nil)
	_ LinkReporter = (*WebSocketServer)(nil)
	_ LinkReporter = (*WebTransportTransport)(nil)
	_ LinkReporter = (*WebTransportServer)(nil)
)

func TestRTTEstimatorAndPingTrackerGuards(t *testing.T) {
	var est rttEstimator
	if rtt, rttvar := est.stats(); rtt != 0 || rttvar != 0 {
		t.Fatalf("empty estimator = (%v, %v), want (0, 0)", rtt, rttvar)
	}
	// Clock rewind (negative duration) is ignored.
	est.sample(-5 * time.Millisecond)
	if rtt, _ := est.stats(); rtt != 0 {
		t.Fatalf("negative sample affected rtt: %v", rtt)
	}
	// Absurdly huge sample is clamped without overflow.
	est.sample(time.Duration(math.MaxInt64))
	if rtt, rttvar := est.stats(); rtt != maxMeasuredRTT || rttvar != maxMeasuredRTT/2 {
		t.Fatalf("clamped sample = (%v, %v), want (%v, %v)", rtt, rttvar, maxMeasuredRTT, maxMeasuredRTT/2)
	}

	// Round trips within one step of the clock are samples, not their absence, and do not decay to it either.
	var fast rttEstimator
	for range 200 {
		fast.sample(0)
		if rtt, _ := fast.stats(); rtt != minMeasuredRTT {
			t.Fatalf("rtt after zero-length round trips = %v, want %v", rtt, minMeasuredRTT)
		}
	}
	fast.sample(time.Millisecond)
	for range 200 {
		fast.sample(0)
	}
	if rtt, _ := fast.stats(); rtt < minMeasuredRTT {
		t.Fatalf("rtt decayed to %v, want at least %v", rtt, minMeasuredRTT)
	}

	var est2 rttEstimator
	for range 32 {
		est2.sample(40 * time.Millisecond)
	}
	rtt, rttvar := est2.stats()
	if rtt != 40*time.Millisecond || rttvar > time.Millisecond {
		t.Fatalf("converged est2 = (%v, %v), want (40ms, <=1ms)", rtt, rttvar)
	}

	// pingTracker rejects zero, forged, duplicate, and backward-clock pongs.
	var pt pingTracker
	t0 := time.Unix(1_700_000_000, 0)
	tok := pt.issue(t0)
	if tok == 0 {
		t.Fatal("issued zero ping token")
	}
	if _, ok := pt.match(0, t0.Add(time.Millisecond)); ok {
		t.Fatal("matched zero token")
	}
	if _, ok := pt.match(tok^1, t0.Add(time.Millisecond)); ok {
		t.Fatal("matched forged token")
	}
	if _, ok := pt.match(tok, t0.Add(-time.Millisecond)); ok {
		t.Fatal("matched backward clock pong")
	}
	// Because the backward match cleared or left? Let's re-issue a fresh token for normal match.
	tok2 := pt.issue(t0)
	gotRTT, ok := pt.match(tok2, t0.Add(15*time.Millisecond))
	if !ok || gotRTT != 15*time.Millisecond {
		t.Fatalf("match(tok2) = (%v, %v), want (15ms, true)", gotRTT, ok)
	}
	// Duplicate pong for the same token is ignored.
	if _, ok := pt.match(tok2, t0.Add(50*time.Millisecond)); ok {
		t.Fatal("matched duplicate pong")
	}

	// Malformed app ping frames and UDP ping payloads are rejected.
	if _, _, _, ok := decodeAppPingFrame(nil); ok {
		t.Fatal("decoded empty app ping")
	}
	if _, _, _, ok := decodeAppPingFrame(make([]byte, wireHeaderSize+pingPayloadSize-1)); ok {
		t.Fatal("decoded short app ping")
	}
	if _, _, _, ok := decodeAppPingFrame(make([]byte, wireHeaderSize+pingPayloadSize+1)); ok {
		t.Fatal("decoded oversized app ping")
	}
	if _, ok := decodeUDPPingPayload(make([]byte, 7)); ok {
		t.Fatal("decoded 7-byte udp ping payload")
	}
	if _, ok := decodeUDPPingPayload(make([]byte, 9)); ok {
		t.Fatal("decoded 9-byte udp ping payload")
	}
}

func TestSeqLossWindowAndLossRing(t *testing.T) {
	var w seqLossWindow
	if w.loss() != 0 {
		t.Fatalf("empty window loss = %v, want 0", w.loss())
	}
	w.record(0) // ignored
	if w.loss() != 0 {
		t.Fatalf("zero seq affected loss = %v", w.loss())
	}
	// Receive 80 of 100 packets (drop seq%5 == 4 so seq 100 arrives and closes the 1..100 span).
	for seq := uint32(1); seq <= 100; seq++ {
		if seq%5 == 4 {
			continue
		}
		w.record(seq)
	}
	if !(math.Abs(w.loss()-0.20) <= 1e-9) {
		t.Fatalf("seqLossWindow 20%% loss = %v, want 0.20", w.loss())
	}
	// Late arrival of a missing packet reduces loss.
	w.record(4)
	if !(math.Abs(w.loss()-0.19) <= 1e-9) {
		t.Fatalf("after late recovery loss = %v, want 0.19", w.loss())
	}
	// Large jump resets window cleanly.
	w.record(1000)
	if !(math.Abs(w.loss()-255.0/256.0) <= 1e-9) {
		t.Fatalf("after jump loss = %v, want 255/256", w.loss())
	}

	var r lossRing
	for i := range 300 {
		r.record(i%4 == 0) // 25% lost
	}
	if !(math.Abs(r.loss()-0.25) <= 1e-9) {
		t.Fatalf("lossRing 25%% loss = %v, want 0.25", r.loss())
	}
}

func TestWebSocketLinkStatsPingPongAppPingAndRace(t *testing.T) {
	srv := listenWSKeepAlive(t, Auth{}, wsKeepAlive{ping: 20 * time.Millisecond, idle: 2 * time.Second})
	wsURL := "ws://" + srv.Addr().String() + "/game"
	cli, err := dialWebSocket(wsURL, DialOptions{Token: []byte("tok")}, wsKeepAlive{ping: 20 * time.Millisecond, idle: 2 * time.Second}, resumeState{})
	if err != nil {
		t.Fatalf("dialWebSocket: %v", err)
	}
	defer func() { _ = cli.Close() }()

	ev := nextEvent(t, srv, srv.changed)
	if ev.Kind != PeerJoined {
		t.Fatalf("event = %+v, want PeerJoined", ev)
	}
	cliID := ev.Peer

	// Exchange traffic and wait for both sides to observe ping/pong RTT.
	msg := []byte("ws-link-stats-check")
	for range 10 {
		if err := cli.Send(srv.LocalID(), ChannelReliableOrdered, msg); err != nil {
			t.Fatalf("cli.Send: %v", err)
		}
		if err := srv.Send(cliID, ChannelReliableOrdered, msg); err != nil {
			t.Fatalf("srv.Send: %v", err)
		}
	}
	for range 10 {
		_ = recvOn(t, srv, srv.changed)
		_ = recvOn(t, cli, cli.changed)
	}

	// Wait until both client and server have at least one ping/pong sample.
	waitFor(t, "WebSocket client and server RTT samples", func() bool {
		cSt, cOK := cli.LinkStats(srv.LocalID())
		sSt, sOK := srv.LinkStats(cliID)
		return cOK && sOK && cSt.RTT > 0 && sSt.RTT > 0
	})

	cSt, ok := cli.LinkStats(srv.LocalID())
	if !ok {
		t.Fatal("cli.LinkStats = false")
	}
	sSt, ok := srv.LinkStats(cliID)
	if !ok {
		t.Fatal("srv.LinkStats = false")
	}
	if cSt.RTT <= 0 || cSt.RTT > time.Second || sSt.RTT <= 0 || sSt.RTT > time.Second {
		t.Fatalf("unexpected WS loopback RTTs: cli=%v srv=%v", cSt.RTT, sSt.RTT)
	}
	if cSt.Loss != 0 || sSt.Loss != 0 {
		t.Fatalf("unexpected WS loss: cli=%v srv=%v", cSt.Loss, sSt.Loss)
	}
	wantBytes := uint64(10 * (wireHeaderSize + len(msg)))
	if cSt.PacketsSent < 10 || cSt.BytesSent < wantBytes || cSt.PacketsRecv < 10 || cSt.BytesRecv < wantBytes {
		t.Fatalf("unexpected cli counters: %+v (want >= 10 pkts / %d bytes)", cSt, wantBytes)
	}
	if sSt.PacketsSent < 10 || sSt.BytesSent < wantBytes || sSt.PacketsRecv < 10 || sSt.BytesRecv < wantBytes {
		t.Fatalf("unexpected srv counters: %+v (want >= 10 pkts / %d bytes)", sSt, wantBytes)
	}

	// Browser application-level ping/pong over binary frame (wsAppPingChannel -> wsAppPongChannel)
	// must echo exact token and never leak into server Recv() or reflect malformed frames.
	h, _ := newHello([]byte("browser"), resumeState{}, "")
	rawConn, rawBR, w, err := rawWSHello(t, srv, h)
	if err != nil {
		t.Fatalf("rawWSHello: %v", err)
	}
	defer func() { _ = rawConn.Close() }()
	_ = rawConn.SetDeadline(time.Now().Add(5 * time.Second))
	_ = nextEvent(t, srv, srv.changed)

	// Send malformed (short) app ping first, then valid 13-byte app ping.
	if err := writeWSFrame(rawConn, wsOpBinary, true, []byte{byte(wsAppPingChannel), 1, 2, 3}); err != nil {
		t.Fatalf("write short app ping: %v", err)
	}
	const wantTok uint64 = 0x1122334455667788
	if err := writeWSFrame(rawConn, wsOpBinary, true, encodeAppPingFrame(wsAppPingChannel, 7, wantTok)); err != nil {
		t.Fatalf("write valid app ping: %v", err)
	}
	// Read frames until we see the binary wsAppPongChannel reply (skipping server RFC 6455 pings).
	var gotPong []byte
	for range 20 {
		_, op, payload, _, err := readWSFrame(rawBR)
		if err != nil {
			t.Fatalf("readWSFrame: %v", err)
		}
		if op == wsOpPing {
			_ = writeWSFrame(rawConn, wsOpPong, true, payload)
			continue
		}
		if op == wsOpBinary {
			gotPong = payload
			break
		}
	}
	ch, seq, tok, ok := decodeAppPingFrame(gotPong)
	if !ok || ch != wsAppPongChannel || seq != 7 || tok != wantTok {
		t.Fatalf("app pong = (ok=%v ch=%d seq=%d tok=%x), want (true, %d, 7, %x)", ok, ch, seq, tok, wsAppPongChannel, wantTok)
	}
	if _, leaked := srv.Recv(); leaked {
		t.Fatal("app ping leaked into WebSocketServer.Recv")
	}

	// Concurrent LinkStats reads alongside Send/Recv under -race.
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 50 {
			_, _ = cli.LinkStats(srv.LocalID())
			_, _ = srv.LinkStats(cliID)
			_, _ = srv.LinkStats(w.peer)
		}
	}()
	go func() {
		defer wg.Done()
		for range 20 {
			_ = cli.Send(srv.LocalID(), ChannelUnreliable, []byte("race"))
			_ = srv.Send(cliID, ChannelUnreliable, []byte("race"))
		}
	}()
	wg.Wait()

	if _, ok := cli.LinkStats(999); ok {
		t.Fatal("cli.LinkStats(unknown) = true")
	}
	if _, ok := srv.LinkStats(999); ok {
		t.Fatal("srv.LinkStats(unknown) = true")
	}
}

func TestUDPLinkStatsPingPongLossAndMalformedGuards(t *testing.T) {
	srv := listenUDPServer(t, Auth{})
	srv.mu.Lock()
	srv.pingInterval = 20 * time.Millisecond
	srv.mu.Unlock()

	cli, err := DialUDP(srv.Addr().String(), srv.PublicKey(), []byte("tok"))
	if err != nil {
		t.Fatalf("DialUDP: %v", err)
	}
	defer func() { _ = cli.Close() }()
	cli.mu.Lock()
	cli.pingInterval = 20 * time.Millisecond
	cli.mu.Unlock()

	ev := nextEvent(t, srv, srv.changed)
	if ev.Kind != PeerJoined {
		t.Fatalf("event = %+v, want PeerJoined", ev)
	}
	cliID := ev.Peer

	// Send both unreliable and reliable packets.
	for i := range 10 {
		if err := cli.Send(srv.LocalID(), ChannelUnreliable, []byte{byte(i)}); err != nil {
			t.Fatalf("cli.Send unrel: %v", err)
		}
		if err := srv.Send(cliID, ChannelReliableOrdered, []byte{byte(i)}); err != nil {
			t.Fatalf("srv.Send rel: %v", err)
		}
	}
	for range 10 {
		_ = recvOn(t, srv, srv.changed)
		_ = recvOn(t, cli, cli.changed)
	}

	waitFor(t, "UDP client and server RTT samples", func() bool {
		cSt, cOK := cli.LinkStats(srv.LocalID())
		sSt, sOK := srv.LinkStats(cliID)
		return cOK && sOK && cSt.RTT > 0 && sSt.RTT > 0
	})

	cSt, ok := cli.LinkStats(srv.LocalID())
	if !ok {
		t.Fatal("cli.LinkStats = false")
	}
	sSt, ok := srv.LinkStats(cliID)
	if !ok {
		t.Fatal("srv.LinkStats = false")
	}
	if cSt.RTT <= 0 || cSt.RTT > time.Second || sSt.RTT <= 0 || sSt.RTT > time.Second {
		t.Fatalf("unexpected UDP loopback RTTs: cli=%v srv=%v", cSt.RTT, sSt.RTT)
	}
	if cSt.PacketsSent < 10 || cSt.BytesSent == 0 || sSt.PacketsRecv < 10 || sSt.BytesRecv == 0 {
		t.Fatalf("unexpected UDP counters: cli=%+v srv=%+v", cSt, sSt)
	}

	// Send malformed/truncated ping and forged pong frames directly to verify fuzz/DoS safety.
	cli.mu.Lock()
	c2s := cli.sendCipher
	badSeq1, _ := nextSeq(&cli.sendSeq)
	badSeq2, _ := nextSeq(&cli.sendSeq)
	badSeq3, _ := nextSeq(&cli.sendSeq)
	conn := cli.conn
	cli.mu.Unlock()
	// 3-byte malformed udpPing, 16-byte oversized udpPing, and forged udpClientPong.
	_, _ = conn.Write(c2s.seal(nil, udpDirClientToServer, udpPing, cliID, badSeq1, ChannelUnreliable, []byte{1, 2, 3}))
	_, _ = conn.Write(c2s.seal(nil, udpDirClientToServer, udpPing, cliID, badSeq2, ChannelUnreliable, make([]byte, 16)))
	_, _ = conn.Write(c2s.seal(nil, udpDirClientToServer, udpClientPong, cliID, badSeq3, ChannelUnreliable, encodeUDPPingPayload(0xdeadbeef)))

	// Normal traffic still flows unaffected after malformed pings/pongs.
	if err := cli.Send(srv.LocalID(), ChannelUnreliable, []byte("still-alive")); err != nil {
		t.Fatalf("cli.Send after malformed ping: %v", err)
	}
	if pkt := recvOn(t, srv, srv.changed); !bytes.Equal(pkt.Payload, []byte("still-alive")) {
		t.Fatalf("got %q, want still-alive", pkt.Payload)
	}
}

func TestUDPLinkStatsSequenceGapLossOverLossyProxy(t *testing.T) {
	srv := listenUDPServer(t, Auth{})

	// Proxy that forwards handshake intact and drops every 5th post-handshake datagram (20% loss) from client to server.
	pc, err := stdnet.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("ListenPacket proxy: %v", err)
	}
	defer func() { _ = pc.Close() }()

	var c2sDataCount atomic.Uint64
	var clientAddrMu sync.Mutex
	var clientAddr stdnet.Addr
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 65535)
		for {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			b := buf[:n]
			if sameUDPAddr(from, srv.Addr()) {
				clientAddrMu.Lock()
				dst := clientAddr
				clientAddrMu.Unlock()
				if dst != nil {
					_, _ = pc.WriteTo(b, dst)
				}
				continue
			}
			clientAddrMu.Lock()
			clientAddr = from
			clientAddrMu.Unlock()
			if n > 0 && b[0] == udpData {
				if c2sDataCount.Add(1)%5 == 0 {
					continue // drop 20% of client->server data datagrams
				}
			}
			_, _ = pc.WriteTo(b, srv.Addr())
		}
	}()
	t.Cleanup(func() {
		_ = pc.Close()
		<-done
	})

	cli, err := DialUDP(pc.LocalAddr().String(), srv.PublicKey(), []byte("loss-test"))
	if err != nil {
		t.Fatalf("DialUDP through proxy: %v", err)
	}
	defer func() { _ = cli.Close() }()

	ev := nextEvent(t, srv, srv.changed)
	cliID := ev.Peer

	// Send 150 unreliable datagrams through the 20% loss proxy.
	for i := range 150 {
		if err := cli.Send(srv.LocalID(), ChannelUnreliable, []byte{byte(i)}); err != nil {
			t.Fatalf("cli.Send %d: %v", i, err)
		}
	}
	// Wait until server receives at least 110 packets (120 expected).
	waitFor(t, "server to receive lossy UDP stream", func() bool {
		st, ok := srv.LinkStats(cliID)
		return ok && st.PacketsRecv >= 110
	})
	st, ok := srv.LinkStats(cliID)
	if !ok {
		t.Fatal("srv.LinkStats = false")
	}
	if !(math.Abs(st.Loss-0.20) <= 0.08) {
		t.Fatalf("UDP server Loss = %.3f, want within 0.08 of 0.20 (recv=%d)", st.Loss, st.PacketsRecv)
	}
}

func TestUDPTransportLinkStats(t *testing.T) {
	u1, err := ListenUDP("127.0.0.1:0", 1)
	if err != nil {
		t.Fatalf("ListenUDP 1: %v", err)
	}
	defer func() { _ = u1.Close() }()
	u2, err := ListenUDP("127.0.0.1:0", 2)
	if err != nil {
		t.Fatalf("ListenUDP 2: %v", err)
	}
	defer func() { _ = u2.Close() }()

	var key [32]byte
	key[0] = 7
	if err := u1.AddPeerKey(2, u2.Addr().String(), key); err != nil {
		t.Fatalf("AddPeerKey 1: %v", err)
	}
	if err := u2.AddPeerKey(1, u1.Addr().String(), key); err != nil {
		t.Fatalf("AddPeerKey 2: %v", err)
	}

	for i := range 20 {
		if err := u1.Send(2, ChannelUnreliable, []byte{byte(i), 1, 2, 3}); err != nil {
			t.Fatalf("u1.Send: %v", err)
		}
	}
	waitFor(t, "u2 to receive 20 packets", func() bool {
		st, ok := u2.LinkStats(1)
		return ok && st.PacketsRecv >= 20
	})
	st1, ok := u1.LinkStats(2)
	if !ok || st1.PacketsSent != 20 || st1.BytesSent == 0 {
		t.Fatalf("u1.LinkStats(2) = (%+v, %v)", st1, ok)
	}
	st2, ok := u2.LinkStats(1)
	if !ok || st2.PacketsRecv != 20 || st2.BytesRecv == 0 || st2.Loss != 0 {
		t.Fatalf("u2.LinkStats(1) = (%+v, %v)", st2, ok)
	}
}

func TestWebTransportLinkStats(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []stdnet.IP{stdnet.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certHash := sha256.Sum256(der)
	tlsCfg := &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
	}
	srv, err := ListenWebTransport("127.0.0.1:0", 1, Auth{IdleTimeout: 3 * time.Second}, tlsCfg, nil)
	if err != nil {
		t.Fatalf("ListenWebTransport: %v", err)
	}
	defer func() { _ = srv.Close() }()
	srv.ka.ping = 25 * time.Millisecond

	url := "https://" + srv.Addr().String() + "/game"
	cli, err := dialWebTransport(
		url,
		DialOptions{Token: []byte("wt-tok")},
		WebTransportOptions{ServerCertificateHashes: [][]byte{certHash[:]}},
		wtDialConfig{idle: 3 * time.Second, ping: 25 * time.Millisecond},
	)
	if err != nil {
		t.Fatalf("dialWebTransport: %v", err)
	}
	defer func() { _ = cli.Close() }()

	ev := nextEvent(t, srv, srv.changed)
	cliID := ev.Peer

	if err := cli.Send(srv.LocalID(), ChannelReliableOrdered, []byte("wt-rel")); err != nil {
		t.Fatalf("cli.Send rel: %v", err)
	}
	if err := cli.Send(srv.LocalID(), ChannelUnreliable, []byte("wt-dgram")); err != nil {
		t.Fatalf("cli.Send dgram: %v", err)
	}
	if err := srv.Send(cliID, ChannelReliableOrdered, []byte("wt-reply")); err != nil {
		t.Fatalf("srv.Send rel: %v", err)
	}
	_ = recvOn(t, cli, cli.changed)
	_ = recvOn(t, srv, srv.changed)

	waitFor(t, "WebTransport client and server RTT samples", func() bool {
		cSt, cOK := cli.LinkStats(srv.LocalID())
		sSt, sOK := srv.LinkStats(cliID)
		return cOK && sOK && cSt.RTT > 0 && sSt.RTT > 0
	})
	cSt, _ := cli.LinkStats(srv.LocalID())
	sSt, _ := srv.LinkStats(cliID)
	if cSt.PacketsSent < 2 || cSt.PacketsRecv < 1 || sSt.PacketsSent < 1 || sSt.PacketsRecv < 1 {
		t.Fatalf("unexpected WebTransport counters: cli=%+v srv=%+v", cSt, sSt)
	}
}
