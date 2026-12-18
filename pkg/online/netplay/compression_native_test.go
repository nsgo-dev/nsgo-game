//go:build !js

package netplay

import (
	"bufio"
	"bytes"
	"compress/flate"
	crand "crypto/rand"
	"encoding/binary"
	"io"
	"math/rand/v2"
	stdnet "net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/wsproto"
)

func waitNetPacket(t *testing.T, tr Transport, timeout time.Duration) Packet {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if pkt, ok := tr.Recv(); ok {
			return pkt
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("timed out waiting for packet on peer %d", tr.LocalID())
	return Packet{}
}

func waitNetPeers(t *testing.T, tr Transport, want int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if len(tr.Peers()) >= want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d peers on peer %d (got %v)", want, tr.LocalID(), tr.Peers())
}

// writeRawWSFrame writes a single WebSocket frame with explicit FIN, RSV bits, opcode, and mask so tests can exercise fragmented compressed messages and protocol violations on the wire.
func writeRawWSFrame(w io.Writer, fin bool, rsv byte, opcode byte, masked bool, payload []byte) error {
	var hdr [14]byte
	var b0 byte
	if fin {
		b0 = 0x80
	}
	hdr[0] = b0 | (rsv & (wsRSV1 | wsRSV2 | wsRSV3)) | (opcode & 0x0F)
	var maskBit byte
	if masked {
		maskBit = 0x80
	}
	n := 2
	plen := len(payload)
	switch {
	case plen < 126:
		hdr[1] = maskBit | byte(plen)
	case plen <= 0xFFFF:
		hdr[1] = maskBit | 126
		binary.BigEndian.PutUint16(hdr[2:4], uint16(plen))
		n = 4
	default:
		hdr[1] = maskBit | 127
		binary.BigEndian.PutUint64(hdr[2:10], uint64(plen))
		n = 10
	}
	if masked {
		var maskKey [4]byte
		_, _ = crand.Read(maskKey[:])
		copy(hdr[n:n+4], maskKey[:])
		n += 4
		buf := make([]byte, n+plen)
		copy(buf[:n], hdr[:n])
		for i := range plen {
			buf[n+i] = payload[i] ^ maskKey[i&3]
		}
		_, err := w.Write(buf)
		return err
	}
	if _, err := w.Write(hdr[:n]); err != nil {
		return err
	}
	if plen > 0 {
		_, err := w.Write(payload)
		return err
	}
	return nil
}

func TestWSDeflateNegotiation(t *testing.T) {
	// Server-side negotiation cases.
	serverCases := []struct {
		name    string
		headers []string
		want    string
		wantOK  bool
	}{
		{
			name:    "browser_default",
			headers: []string{"permessage-deflate; client_max_window_bits"},
			want:    "permessage-deflate; server_no_context_takeover; client_no_context_takeover",
			wantOK:  true,
		},
		{
			name:    "native_offer",
			headers: []string{wsPerMessageDeflateOffer},
			want:    "permessage-deflate; server_no_context_takeover; client_no_context_takeover",
			wantOK:  true,
		},
		{
			name:    "server_max_window_15_echoed",
			headers: []string{"permessage-deflate; server_max_window_bits=15; client_max_window_bits=12"},
			want:    "permessage-deflate; server_no_context_takeover; client_no_context_takeover; server_max_window_bits=15",
			wantOK:  true,
		},
		{
			name:    "fallback_second_offer_after_small_window",
			headers: []string{"permessage-deflate; server_max_window_bits=10, permessage-deflate"},
			want:    "permessage-deflate; server_no_context_takeover; client_no_context_takeover",
			wantOK:  true,
		},
		{
			name:    "decline_small_server_window",
			headers: []string{"permessage-deflate; server_max_window_bits=9"},
			wantOK:  false,
		},
		{
			name:    "decline_unknown_param",
			headers: []string{"permessage-deflate; bogus_param=1"},
			wantOK:  false,
		},
		{
			name:    "decline_duplicate_param",
			headers: []string{"permessage-deflate; client_no_context_takeover; client_no_context_takeover"},
			wantOK:  false,
		},
		{
			name:    "decline_leading_zero_window_bits",
			headers: []string{"permessage-deflate; server_max_window_bits=015"},
			wantOK:  false,
		},
		{
			name:    "decline_signed_window_bits",
			headers: []string{"permessage-deflate; server_max_window_bits=+15"},
			wantOK:  false,
		},
		{
			name:    "quoted_window_bits_15",
			headers: []string{`permessage-deflate; server_max_window_bits="15"; client_max_window_bits="12"`},
			want:    "permessage-deflate; server_no_context_takeover; client_no_context_takeover; server_max_window_bits=15",
			wantOK:  true,
		},
		{
			name:    "other_ext_with_quoted_comma_and_semicolon",
			headers: []string{`custom-ext; note="a,b;c=\"d\"", permessage-deflate; client_max_window_bits`},
			want:    "permessage-deflate; server_no_context_takeover; client_no_context_takeover",
			wantOK:  true,
		},
		{
			name:    "decline_unclosed_quote",
			headers: []string{`permessage-deflate; server_max_window_bits="15`},
			wantOK:  false,
		},
		{
			name:    "decline_trailing_garbage_after_quote",
			headers: []string{`permessage-deflate; server_max_window_bits="15"x`},
			wantOK:  false,
		},
		{
			name:    "decline_other_extension",
			headers: []string{"x-webkit-deflate-frame"},
			wantOK:  false,
		},
	}
	for _, tc := range serverCases {
		t.Run("server_"+tc.name, func(t *testing.T) {
			got, ok := negotiateServerWSDeflate(tc.headers)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("negotiateServerWSDeflate(%v) = (%q, %v), want (%q, %v)", tc.headers, got, ok, tc.want, tc.wantOK)
			}
		})
	}

	// Client-side response validation cases.
	if ok, err := acceptClientWSDeflate(true, nil); err != nil || ok {
		t.Fatalf("empty response should fall back cleanly: ok=%v err=%v", ok, err)
	}
	if ok, err := acceptClientWSDeflate(true, []string{"permessage-deflate; server_no_context_takeover; client_no_context_takeover"}); err != nil || !ok {
		t.Fatalf("valid response failed: ok=%v err=%v", ok, err)
	}
	if ok, err := acceptClientWSDeflate(true, []string{`permessage-deflate; server_no_context_takeover; server_max_window_bits="12"`}); err != nil || !ok {
		t.Fatalf("valid response with quoted server_max_window_bits failed: ok=%v err=%v", ok, err)
	}
	if _, err := acceptClientWSDeflate(false, []string{"permessage-deflate; server_no_context_takeover"}); err == nil {
		t.Fatalf("unrequested extension should fail")
	}
	if _, err := acceptClientWSDeflate(true, []string{"permessage-deflate"}); err == nil {
		t.Fatalf("omitted requested server_no_context_takeover should fail")
	}
	if _, err := acceptClientWSDeflate(true, []string{"permessage-deflate; server_no_context_takeover; client_max_window_bits=15"}); err == nil {
		t.Fatalf("unrequested client_max_window_bits=15 should fail per RFC 7692 §7.1.2.2")
	}
	if _, err := acceptClientWSDeflate(true, []string{"permessage-deflate; server_no_context_takeover; client_max_window_bits=12"}); err == nil {
		t.Fatalf("unrequested client_max_window_bits=12 should fail")
	}
	if _, err := acceptClientWSDeflate(true, []string{"permessage-deflate; server_no_context_takeover; server_max_window_bits=+15"}); err == nil {
		t.Fatalf("signed server_max_window_bits=+15 should fail")
	}
}

func TestWebSocketPerMessageDeflateRoundTripAndFallback(t *testing.T) {
	chCfg := ChannelConfig{Lanes: 2}
	compCfg := CompressionConfig{Enabled: true, MinSize: 64, Level: flate.BestSpeed}
	srv, err := ListenWebSocket("127.0.0.1:0", 1, Auth{
		Channels:    chCfg,
		Compression: compCfg,
	})
	if err != nil {
		t.Fatalf("ListenWebSocket: %v", err)
	}
	defer func() { _ = srv.Close() }()

	wsURL := "ws://" + srv.Addr().String() + "/game"

	// Client A negotiates permessage-deflate.
	cliA, err := DialWebSocketWith(wsURL, DialOptions{Channels: chCfg, Compression: compCfg})
	if err != nil {
		t.Fatalf("DialWebSocketWith A: %v", err)
	}
	defer func() { _ = cliA.Close() }()
	cliA.mu.Lock()
	deflateA := cliA.deflate
	cliA.mu.Unlock()
	if !deflateA {
		t.Fatalf("expected cliA to negotiate permessage-deflate")
	}

	// Client B declines compression (disabled): server still serves it uncompressed.
	cliB, err := DialWebSocketWith(wsURL, DialOptions{Channels: chCfg})
	if err != nil {
		t.Fatalf("DialWebSocketWith B: %v", err)
	}
	defer func() { _ = cliB.Close() }()
	cliB.mu.Lock()
	deflateB := cliB.deflate
	cliB.mu.Unlock()
	if deflateB {
		t.Fatalf("expected cliB not to negotiate permessage-deflate")
	}

	waitNetPeers(t, srv, 2, 2*time.Second)

	rng := rand.New(rand.NewPCG(11, 22))
	incomp := make([]byte, 2048)
	for i := range incomp {
		incomp[i] = byte(rng.Uint32())
	}
	cases := []struct {
		ch      Channel
		payload []byte
	}{
		{ChannelReliableOrdered, []byte("tiny")},
		{ChannelUnreliable, bytes.Repeat([]byte("ws-compressed-snapshot-"), 300)},
		{ChannelUnreliableSequenced, incomp},
		{ReliableLane(1), bytes.Repeat([]byte{0x42, 0x00, 0x42, 0xFF}, 4000)},
	}
	for i, tc := range cases {
		if err := cliA.Send(1, tc.ch, tc.payload); err != nil {
			t.Fatalf("cliA.Send(%d): %v", i, err)
		}
		got := waitNetPacket(t, srv, 2*time.Second)
		if got.From != cliA.LocalID() || got.Channel != tc.ch || !bytes.Equal(got.Payload, tc.payload) {
			t.Fatalf("c->s %d mismatch: from=%d ch=%v len=%d/%d", i, got.From, got.Channel, len(got.Payload), len(tc.payload))
		}

		// Broadcast reaches both compressed cliA and uncompressed cliB with identical payloads.
		if err := srv.Send(PeerBroadcast, tc.ch, tc.payload); err != nil {
			t.Fatalf("srv.Send(%d): %v", i, err)
		}
		gotA := waitNetPacket(t, cliA, 2*time.Second)
		gotB := waitNetPacket(t, cliB, 2*time.Second)
		if !bytes.Equal(gotA.Payload, tc.payload) || !bytes.Equal(gotB.Payload, tc.payload) {
			t.Fatalf("s->c %d broadcast mismatch", i)
		}
	}

	// Client with compression enabled connecting to server with compression disabled falls back cleanly.
	plainSrv, err := ListenWebSocket("127.0.0.1:0", 1, Auth{})
	if err != nil {
		t.Fatalf("ListenWebSocket plain: %v", err)
	}
	defer func() { _ = plainSrv.Close() }()
	cliFallback, err := DialWebSocketWith("ws://"+plainSrv.Addr().String(), DialOptions{Compression: compCfg})
	if err != nil {
		t.Fatalf("DialWebSocketWith fallback: %v", err)
	}
	defer func() { _ = cliFallback.Close() }()
	cliFallback.mu.Lock()
	deflateFB := cliFallback.deflate
	cliFallback.mu.Unlock()
	if deflateFB {
		t.Fatalf("expected fallback client deflate=false against uncompressed server")
	}
	big := bytes.Repeat([]byte("fallback-test-"), 100)
	if err := cliFallback.Send(1, ChannelReliableOrdered, big); err != nil {
		t.Fatalf("fallback send: %v", err)
	}
	if pkt := waitNetPacket(t, plainSrv, 2*time.Second); !bytes.Equal(pkt.Payload, big) {
		t.Fatalf("fallback payload mismatch")
	}
}

func TestWebSocketPerMessageDeflateWireRSV1AndFragmentation(t *testing.T) {
	srv, err := ListenWebSocket("127.0.0.1:0", 1, Auth{
		Compression: CompressionConfig{Enabled: true, MinSize: 64},
	})
	if err != nil {
		t.Fatalf("ListenWebSocket: %v", err)
	}
	defer func() { _ = srv.Close() }()

	// Connect with raw RFC 7692 client offering browser-style extension header.
	conn, err := stdnet.Dial("tcp", srv.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.Close() }()
	br := bufio.NewReader(conn)
	u, _ := url.Parse("ws://" + srv.Addr().String() + "/game")
	_, respExts, err := wsproto.ClientUpgradeWithExtensions(conn, br, u, nil, nil, []string{"permessage-deflate; client_max_window_bits"})
	if err != nil {
		t.Fatalf("ClientUpgradeWithExtensions: %v", err)
	}
	if len(respExts) != 1 || !strings.Contains(respExts[0], "permessage-deflate") || !strings.Contains(respExts[0], "server_no_context_takeover") || !strings.Contains(respExts[0], "client_no_context_takeover") {
		t.Fatalf("unexpected Sec-WebSocket-Extensions response: %v", respExts)
	}

	// Send a compressed hello frame (RSV1=1), just as a browser may.
	h, err := newHello(bytes.Repeat([]byte("token-"), 24), resumeState{}, "1.0.0")
	if err != nil {
		t.Fatalf("newHello: %v", err)
	}
	helloComp, ok := compressWSMessage(CompressionConfig{Enabled: true, MinSize: 1}, encodeHello(h, 0))
	if !ok {
		t.Fatalf("expected hello to compress")
	}
	if err := writeRawWSFrame(conn, true, wsRSV1, wsOpBinary, true, helloComp); err != nil {
		t.Fatalf("write compressed hello: %v", err)
	}
	fin, _, op, welcomePayload, _, err := readWSFrameRSV(br)
	if err != nil || !fin || op != wsOpBinary {
		t.Fatalf("read welcome: fin=%v op=%v err=%v", fin, op, err)
	}
	w, err := acceptServerHandshake(welcomePayload, h.nonce)
	if err != nil {
		t.Fatalf("acceptServerHandshake: %v", err)
	}

	// Send a fragmented compressed message (RSV1=1 on first frame, RSV1=0 on continuations) with an interleaved Ping!
	wantPayload := bytes.Repeat([]byte("fragmented-compressed-world-state-"), 150)
	wireFrame := encodeWireFrame(ChannelReliableOrdered, 1, wantPayload)
	compFrame, ok := compressWSMessage(CompressionConfig{Enabled: true, MinSize: 1}, wireFrame)
	if !ok || len(compFrame) < 6 {
		t.Fatalf("compressWSMessage failed: ok=%v len=%d", ok, len(compFrame))
	}
	mid1 := len(compFrame) / 3
	mid2 := (2 * len(compFrame)) / 3
	if err := writeRawWSFrame(conn, false, wsRSV1, wsOpBinary, true, compFrame[:mid1]); err != nil {
		t.Fatalf("frag 0: %v", err)
	}
	if err := writeRawWSFrame(conn, true, 0, wsOpPing, true, []byte("mid-ping")); err != nil {
		t.Fatalf("ping: %v", err)
	}
	if err := writeRawWSFrame(conn, false, 0, wsOpContinuation, true, compFrame[mid1:mid2]); err != nil {
		t.Fatalf("frag 1: %v", err)
	}
	if err := writeRawWSFrame(conn, true, 0, wsOpContinuation, true, compFrame[mid2:]); err != nil {
		t.Fatalf("frag 2: %v", err)
	}

	got := waitNetPacket(t, srv, 2*time.Second)
	if got.From != w.peer || !bytes.Equal(got.Payload, wantPayload) {
		t.Fatalf("fragmented compressed payload mismatch: from=%d len=%d/%d", got.From, len(got.Payload), len(wantPayload))
	}

	// Verify server sends compressed frames with RSV1=1 and small frames with RSV1=0.
	serverBig := bytes.Repeat([]byte("server-snapshot-data-"), 200)
	if err := srv.Send(w.peer, ChannelReliableOrdered, serverBig); err != nil {
		t.Fatalf("srv.Send big: %v", err)
	}
	if err := srv.Send(w.peer, ChannelReliableOrdered, []byte("hi")); err != nil {
		t.Fatalf("srv.Send small: %v", err)
	}

	readDataFrame := func() (rsv byte, payload []byte) {
		t.Helper()
		for {
			f, r, o, p, _, err := readWSFrameRSV(br)
			if err != nil {
				t.Fatalf("readWSFrameRSV: %v", err)
			}
			if o == wsOpPong || o == wsOpPing {
				continue
			}
			if !f || o != wsOpBinary {
				t.Fatalf("unexpected frame fin=%v op=%v", f, o)
			}
			return r, p
		}
	}
	rsvBig, wireBig := readDataFrame()
	if (rsvBig & wsRSV1) == 0 {
		t.Fatalf("expected RSV1=1 on large compressible server frame")
	}
	if len(wireBig) >= len(serverBig) {
		t.Fatalf("expected server compressed wire len %d < %d", len(wireBig), len(serverBig))
	}
	inflatedBig, err := decompressWSMessage(wireBig, maxWSMessageSize)
	if err != nil {
		t.Fatalf("decompress server frame: %v", err)
	}
	_, _, appBig, err := decodeWireFrame(inflatedBig)
	if err != nil || !bytes.Equal(appBig, serverBig) {
		t.Fatalf("decoded server big frame mismatch: err=%v", err)
	}

	rsvSmall, wireSmall := readDataFrame()
	if rsvSmall != 0 {
		t.Fatalf("expected RSV1=0 on small server frame, got 0x%x", rsvSmall)
	}
	_, _, appSmall, err := decodeWireFrame(wireSmall)
	if err != nil || string(appSmall) != "hi" {
		t.Fatalf("decoded server small frame mismatch: err=%v payload=%q", err, appSmall)
	}
}

func TestWebSocketPerMessageDeflateBombAndProtocolErrors(t *testing.T) {
	// 1. Server refuses a decompression bomb and increments InboxStats().DecompressionRefused.
	srv, err := ListenWebSocket("127.0.0.1:0", 1, Auth{
		Compression: CompressionConfig{Enabled: true, MinSize: 32, MaxInflated: 1024},
	})
	if err != nil {
		t.Fatalf("ListenWebSocket: %v", err)
	}
	defer func() { _ = srv.Close() }()

	dialRawCompressed := func() (stdnet.Conn, *bufio.Reader) {
		conn, err := stdnet.Dial("tcp", srv.Addr().String())
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		br := bufio.NewReader(conn)
		u, _ := url.Parse("ws://" + srv.Addr().String())
		if _, _, err := wsproto.ClientUpgradeWithExtensions(conn, br, u, nil, nil, []string{wsPerMessageDeflateOffer}); err != nil {
			t.Fatalf("upgrade: %v", err)
		}
		h, _ := newHello(nil, resumeState{}, "")
		if err := writeWSFrame(conn, wsOpBinary, true, encodeHello(h, 0)); err != nil {
			t.Fatalf("hello: %v", err)
		}
		if _, _, _, err := func() (bool, byte, []byte, error) {
			fin, op, p, _, e := readWSFrame(br)
			return fin, op, p, e
		}(); err != nil {
			t.Fatalf("welcome: %v", err)
		}
		return conn, br
	}

	// Single-frame bomb: 128 KiB zeros -> ~130 bytes compressed, exceeds MaxInflated=1024.
	bombWire, ok := compressWSMessage(CompressionConfig{Enabled: true, MinSize: 1}, encodeWireFrame(ChannelReliableOrdered, 1, make([]byte, 128<<10)))
	if !ok {
		t.Fatalf("compress bomb failed")
	}
	conn1, br1 := dialRawCompressed()
	defer func() { _ = conn1.Close() }()
	if err := writeRawWSFrame(conn1, true, wsRSV1, wsOpBinary, true, bombWire); err != nil {
		t.Fatalf("write bomb: %v", err)
	}
	_ = conn1.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, _, _, err := readWSFrame(br1); err == nil {
		t.Fatalf("expected server to close connection after decompression bomb")
	}

	// Wait for DecompressionRefused counter to reflect refusal.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && srv.InboxStats().DecompressionRefused < 1 {
		time.Sleep(time.Millisecond)
	}
	if got := srv.InboxStats().DecompressionRefused; got != 1 {
		t.Fatalf("server DecompressionRefused = %d, want 1", got)
	}

	// Fragmented bomb + RSV1 on continuation frame.
	conn2, br2 := dialRawCompressed()
	defer func() { _ = conn2.Close() }()
	mid := len(bombWire) / 2
	_ = writeRawWSFrame(conn2, false, wsRSV1, wsOpBinary, true, bombWire[:mid])
	_ = writeRawWSFrame(conn2, true, 0, wsOpContinuation, true, bombWire[mid:])
	_ = conn2.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, _, _, err := readWSFrame(br2); err == nil {
		t.Fatalf("expected server to close connection after fragmented decompression bomb")
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && srv.InboxStats().DecompressionRefused < 2 {
		time.Sleep(time.Millisecond)
	}
	if got := srv.InboxStats().DecompressionRefused; got != 2 {
		t.Fatalf("server DecompressionRefused after fragmented bomb = %d, want 2", got)
	}

	// RSV1 on continuation frame must close the connection cleanly.
	conn3, br3 := dialRawCompressed()
	defer func() { _ = conn3.Close() }()
	_ = writeRawWSFrame(conn3, false, wsRSV1, wsOpBinary, true, bombWire[:1])
	_ = writeRawWSFrame(conn3, true, wsRSV1, wsOpContinuation, true, bombWire[1:2])
	_ = conn3.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, _, _, err := readWSFrame(br3); err == nil {
		t.Fatalf("expected server to close connection on RSV1 in continuation frame")
	}

	// RSV1 on control frame (Ping) and RSV2/RSV3 on data frame must close the connection.
	for _, tc := range []struct {
		name string
		rsv  byte
		op   byte
		data []byte
	}{
		{"rsv1_on_ping", wsRSV1, wsOpPing, []byte("p")},
		{"rsv2_on_binary", wsRSV2, wsOpBinary, []byte("x")},
		{"rsv3_on_binary", wsRSV3, wsOpBinary, []byte("x")},
		{"rsv1_empty_payload", wsRSV1, wsOpBinary, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, b := dialRawCompressed()
			defer func() { _ = c.Close() }()
			_ = writeRawWSFrame(c, true, tc.rsv, tc.op, true, tc.data)
			_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
			if _, _, _, _, err := readWSFrame(b); err == nil {
				t.Fatalf("expected server to close connection on %s", tc.name)
			}
		})
	}

	// RSV1 on an uncompressed connection (deflate not negotiated) must close the connection.
	plainSrv, err := ListenWebSocket("127.0.0.1:0", 1, Auth{})
	if err != nil {
		t.Fatalf("ListenWebSocket plain: %v", err)
	}
	defer func() { _ = plainSrv.Close() }()
	plainConn, err := stdnet.Dial("tcp", plainSrv.Addr().String())
	if err != nil {
		t.Fatalf("dial plain: %v", err)
	}
	defer func() { _ = plainConn.Close() }()
	plainBR := bufio.NewReader(plainConn)
	plainU, _ := url.Parse("ws://" + plainSrv.Addr().String())
	if _, err := wsproto.ClientUpgrade(plainConn, plainBR, plainU, nil, nil); err != nil {
		t.Fatalf("plain upgrade: %v", err)
	}
	hPlain, _ := newHello(nil, resumeState{}, "")
	_ = writeWSFrame(plainConn, wsOpBinary, true, encodeHello(hPlain, 0))
	if _, _, _, _, err := readWSFrame(plainBR); err != nil {
		t.Fatalf("plain welcome: %v", err)
	}
	_ = writeRawWSFrame(plainConn, true, wsRSV1, wsOpBinary, true, []byte{0x00})
	_ = plainConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, _, _, err := readWSFrame(plainBR); err == nil {
		t.Fatalf("expected server to close connection on RSV1 when deflate was not negotiated")
	}

	// 2. Client refuses a decompression bomb sent by a raw malicious server.
	ln, err := stdnet.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = c.Close() }()
		br := bufio.NewReader(c)
		req, err := http.ReadRequest(br)
		if err != nil {
			return
		}
		resp := "HTTP/1.1 101 Switching Protocols\r\n" +
			"Upgrade: websocket\r\n" +
			"Connection: Upgrade\r\n" +
			"Sec-WebSocket-Accept: " + wsAcceptKey(req.Header.Get("Sec-WebSocket-Key")) + "\r\n" +
			"Sec-WebSocket-Extensions: permessage-deflate; server_no_context_takeover; client_no_context_takeover\r\n\r\n"
		_, _ = io.WriteString(c, resp)
		_, _, helloRaw, _, err := readWSFrame(br)
		if err != nil {
			return
		}
		h, err := decodeHello(helloRaw)
		if err != nil {
			return
		}
		_ = writeWSFrame(c, wsOpBinary, false, encodeWelcome(welcome{nonce: h.nonce, peer: 2, server: 1}))
		_ = writeRawWSFrame(c, true, wsRSV1, wsOpBinary, false, bombWire)
	}()

	cli, err := DialWebSocketWith("ws://"+ln.Addr().String(), DialOptions{
		Compression: CompressionConfig{Enabled: true, MaxInflated: 1024},
	})
	if err != nil {
		t.Fatalf("DialWebSocketWith malicious server: %v", err)
	}
	defer func() { _ = cli.Close() }()

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && cli.State() == ConnOpen {
		time.Sleep(time.Millisecond)
	}
	if cli.State() != ConnDisconnected {
		t.Fatalf("expected client ConnDisconnected after bomb, got %v", cli.State())
	}
	if got := cli.InboxStats().DecompressionRefused; got != 1 {
		t.Fatalf("client DecompressionRefused = %d, want 1", got)
	}
}

func TestUDPServerClientCompressionRoundTripAndMixedPeers(t *testing.T) {
	chCfg := ChannelConfig{Lanes: 2, MTU: 512}
	compCfg := CompressionConfig{Enabled: true, MinSize: 64, Level: flate.BestSpeed}

	srv, err := ListenUDPServer("127.0.0.1:0", 1, Auth{
		Channels:    chCfg,
		Compression: compCfg,
	})
	if err != nil {
		t.Fatalf("ListenUDPServer: %v", err)
	}
	defer func() { _ = srv.Close() }()

	// Client A enables compression; Client B leaves it disabled (mixed compressed/uncompressed peers).
	cliA, err := DialUDPWith(srv.Addr().String(), srv.PublicKey(), DialOptions{
		Channels:    chCfg,
		Compression: compCfg,
	})
	if err != nil {
		t.Fatalf("DialUDPWith A: %v", err)
	}
	defer func() { _ = cliA.Close() }()

	cliB, err := DialUDPWith(srv.Addr().String(), srv.PublicKey(), DialOptions{
		Channels: chCfg,
	})
	if err != nil {
		t.Fatalf("DialUDPWith B: %v", err)
	}
	defer func() { _ = cliB.Close() }()
	waitNetPeers(t, srv, 2, 2*time.Second)

	// Build a semi-compressible 16 KiB payload whose compressed size STILL exceeds MTU=512 (exercises compressed fragmentation + reassembly!).
	rng := rand.New(rand.NewPCG(42, 99))
	semiComp := make([]byte, 0, 16384)
	for range 64 {
		chunk := make([]byte, 64)
		for j := range chunk {
			chunk[j] = byte(rng.Uint32())
		}
		semiComp = append(semiComp, chunk...)
		semiComp = append(semiComp, bytes.Repeat([]byte{0x5A}, 192)...)
	}
	if c, ok := compressForTransport(compCfg, semiComp); !ok || len(c) <= 512 {
		t.Fatalf("expected semiComp to compress to > MTU (512), got ok=%v len=%d", ok, len(c))
	}

	incomp := make([]byte, 300)
	for i := range incomp {
		incomp[i] = byte(rng.Uint32())
	}

	payloads := []struct {
		name    string
		ch      Channel
		payload []byte
	}{
		{"small_passthrough", ChannelUnreliable, []byte("ok")},
		{"incompressible_passthrough", ChannelReliableOrdered, incomp},
		{"compressed_fits_single_mtu", ChannelUnreliable, bytes.Repeat([]byte("snapshot-entity-"), 200)},
		{"compressed_sequenced_fragmented", ChannelUnreliableSequenced, semiComp},
		{"compressed_reliable_fragmented", ChannelReliableOrdered, semiComp},
		{"compressed_reliable_lane_fragmented", ReliableLane(1), semiComp},
	}

	for _, tc := range payloads {
		t.Run(tc.name, func(t *testing.T) {
			if err := cliA.Send(1, tc.ch, tc.payload); err != nil {
				t.Fatalf("cliA.Send: %v", err)
			}
			got := waitNetPacket(t, srv, 2*time.Second)
			if got.From != cliA.LocalID() || got.Channel != tc.ch || !bytes.Equal(got.Payload, tc.payload) {
				t.Fatalf("c->s mismatch: from=%d ch=%v len=%d/%d", got.From, got.Channel, len(got.Payload), len(tc.payload))
			}

			// Broadcast from compressed server to both compressed cliA and uncompressed cliB!
			if err := srv.Send(PeerBroadcast, tc.ch, tc.payload); err != nil {
				t.Fatalf("srv.Send broadcast: %v", err)
			}
			gotA := waitNetPacket(t, cliA, 2*time.Second)
			gotB := waitNetPacket(t, cliB, 2*time.Second)
			if !bytes.Equal(gotA.Payload, tc.payload) || !bytes.Equal(gotB.Payload, tc.payload) {
				t.Fatalf("s->c broadcast mismatch: lenA=%d lenB=%d want=%d", len(gotA.Payload), len(gotB.Payload), len(tc.payload))
			}
		})
	}
}

func TestUDPCompressedRetransmitAndBombRefusal(t *testing.T) {
	// Exercise compressed reliable fragmentation under packet drop + retransmit and verify decompression-bomb refusal on data, fragment, and reliable paths.
	var key [32]byte
	for i := range key {
		key[i] = byte(i + 1)
	}
	sendC := newUDPCipher(key)
	recvC := newUDPCipher(key)
	cfg := ChannelConfig{Lanes: 1, MTU: 300}
	now := time.Unix(1_700_000_000, 0)

	var sender, receiver udpPeerState
	var sSeq, rSeq uint32

	// Semi-compressible payload that still splits into multiple reliable fragments after compression.
	rng := rand.New(rand.NewPCG(3, 5))
	want := make([]byte, 0, 2048)
	for range 16 {
		noise := make([]byte, 40)
		for j := range noise {
			noise[j] = byte(rng.Uint32())
		}
		want = append(want, noise...)
		want = append(want, bytes.Repeat([]byte("A"), 88)...)
	}
	wirePayload, compressed := compressForTransport(CompressionConfig{Enabled: true, MinSize: 32}, want)
	if !compressed {
		t.Fatalf("expected test payload to compress")
	}
	dgrams, err := sender.prepareSendCompressed(ChannelReliableOrdered, wirePayload, true, cfg, now, udpDirClientToServer, 2, udpData, udpReliable, udpFragment, &sSeq, &sendC)
	if err != nil || len(dgrams) < 2 {
		t.Fatalf("expected >=2 compressed reliable fragments, got len=%d err=%v", len(dgrams), err)
	}

	var delivered []Packet
	var refused int
	deliver := func(p Packet) bool {
		delivered = append(delivered, p)
		return true
	}

	// AEAD associated data authenticates bit 7 (wireFlagCompressed) of the channel byte: flipping b[9] ^= 0x80 must fail authentication.
	tampered := append([]byte(nil), dgrams[0]...)
	tampered[9] ^= wireFlagCompressed
	if _, valid := recvC.open(nil, udpDirClientToServer, tampered); valid {
		t.Fatalf("expected AEAD open to reject datagram with tampered compression bit")
	}

	// Drop fragment 0, deliver fragments 1..N out of order (verifying ooo preserves wireFlagCompressed).
	for _, dg := range dgrams[1:] {
		hdr, ok := parseSealed(dg)
		if !ok || !hdr.compressed {
			t.Fatalf("expected wireFlagCompressed on reliable fragment")
		}
		pt, valid := recvC.open(nil, udpDirClientToServer, dg)
		if !valid {
			t.Fatalf("open failed")
		}
		_ = receiver.handleReliableCompressed(hdr.ch, pt, hdr.compressed, 2, cfg, udpDirServerToClient, 2, udpServerAck, &rSeq, &recvC, maxUDPPayloadSize, func() { refused++ }, nil, deliver)
	}
	if len(delivered) != 0 {
		t.Fatalf("expected 0 delivered while fragment 0 is missing")
	}

	// Advance time so sender retransmits fragment 0; verify retransmission preserves wireFlagCompressed!
	now = now.Add(time.Second)
	retx := sender.pumpCompressed(1, cfg, now, udpDirClientToServer, 2, udpReliable, udpAck, &sSeq, &sendC, maxUDPPayloadSize, nil, nil, func(Packet) bool { return true })
	if len(retx) == 0 {
		t.Fatalf("expected retransmission of fragment 0")
	}
	for _, dg := range retx {
		hdr, ok := parseSealed(dg)
		if !ok || !hdr.compressed {
			t.Fatalf("retransmitted compressed segment lost wireFlagCompressed flag")
		}
		pt, valid := recvC.open(nil, udpDirClientToServer, dg)
		if !valid {
			t.Fatalf("open retx failed")
		}
		_ = receiver.handleReliableCompressed(hdr.ch, pt, hdr.compressed, 2, cfg, udpDirServerToClient, 2, udpServerAck, &rSeq, &recvC, maxUDPPayloadSize, func() { refused++ }, nil, deliver)
	}
	if len(delivered) != 1 || !bytes.Equal(delivered[0].Payload, want) || refused != 0 {
		t.Fatalf("retransmitted compressed message mismatch: delivered=%d refused=%d", len(delivered), refused)
	}

	// Now send decompression bombs (512-byte cap) on data, fragment, and reliable paths.
	bomb, ok, err := CompressPayload(CompressionConfig{MinSize: 8}, make([]byte, 32768))
	if err != nil || !ok {
		t.Fatalf("compress bomb failed")
	}
	receiver.handleDataCompressed(ChannelUnreliable, 1, bomb, true, 2, cfg, 512, func() { refused++ }, func(Packet) {
		t.Fatalf("bomb data should not be delivered")
	})
	mid := len(bomb) / 2
	receiver.handleFragmentCompressed(ChannelUnreliable, encodeUDPFragmentPayload(50, 0, 2, bomb[:mid]), true, 2, cfg, now, 512, func() { refused++ }, func(Packet) {
		t.Fatalf("bomb fragment should not be delivered")
	})
	receiver.handleFragmentCompressed(ChannelUnreliable, encodeUDPFragmentPayload(50, 1, 2, bomb[mid:]), true, 2, cfg, now, 512, func() { refused++ }, func(Packet) {
		t.Fatalf("bomb fragment should not be delivered")
	})
	// Reliable bomb followed by valid message must refuse bomb without wedging the stream.
	nextRel := receiver.lane(ChannelReliableOrdered).stream.recvNext
	_ = receiver.handleReliableCompressed(ChannelReliableOrdered, encodeUDPReliablePayload(nextRel, 0, 1, bomb), true, 2, cfg, udpDirServerToClient, 2, udpServerAck, &rSeq, &recvC, 512, func() { refused++ }, nil, deliver)
	_ = receiver.handleReliableCompressed(ChannelReliableOrdered, encodeUDPReliablePayload(nextRel+1, 0, 1, []byte("alive")), false, 2, cfg, udpDirServerToClient, 2, udpServerAck, &rSeq, &recvC, 512, func() { refused++ }, nil, deliver)

	if refused != 3 {
		t.Fatalf("refused = %d, want 3 (data + fragment + reliable)", refused)
	}
	if len(delivered) != 2 || string(delivered[1].Payload) != "alive" {
		t.Fatalf("expected valid message after reliable bomb, got %d delivered", len(delivered))
	}
}

func TestUDPTransportCompressionKeyedAndUnkeyed(t *testing.T) {
	for _, keyed := range []bool{false, true} {
		name := "unkeyed"
		if keyed {
			name = "keyed"
		}
		t.Run(name, func(t *testing.T) {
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

			if keyed {
				var key [32]byte
				for i := range key {
					key[i] = byte(i + 7)
				}
				if err := u1.AddPeerKey(2, u2.Addr().String(), key); err != nil {
					t.Fatalf("AddPeerKey 1: %v", err)
				}
				if err := u2.AddPeerKey(1, u1.Addr().String(), key); err != nil {
					t.Fatalf("AddPeerKey 2: %v", err)
				}
			} else {
				if err := u1.AddPeer(2, u2.Addr().String()); err != nil {
					t.Fatalf("AddPeer 1: %v", err)
				}
				if err := u2.AddPeer(1, u1.Addr().String()); err != nil {
					t.Fatalf("AddPeer 2: %v", err)
				}
			}

			// u1 enables compression; u2 leaves Enabled=false with MaxInflated=4096 (mixed peers + cap!).
			if err := u1.SetCompression(CompressionConfig{Enabled: true, MinSize: 64}); err != nil {
				t.Fatalf("u1.SetCompression: %v", err)
			}
			if err := u2.SetCompression(CompressionConfig{MaxInflated: 4096}); err != nil {
				t.Fatalf("u2.SetCompression: %v", err)
			}

			msg := bytes.Repeat([]byte("peer-udp-state-"), 150) // 2250 bytes <= 4096 cap
			if err := u1.Send(2, ChannelUnreliableSequenced, msg); err != nil {
				t.Fatalf("u1.Send: %v", err)
			}
			got := waitNetPacket(t, u2, 2*time.Second)
			if got.From != 1 || got.Channel != ChannelUnreliableSequenced || !bytes.Equal(got.Payload, msg) {
				t.Fatalf("UDPTransport compressed mismatch: len=%d/%d", len(got.Payload), len(msg))
			}

			// Send a payload that inflates past u2's 4096-byte cap -> u2 drops it and counts DecompressionRefused!
			bomb := make([]byte, 16384)
			if err := u1.Send(2, ChannelUnreliable, bomb); err != nil {
				t.Fatalf("u1.Send bomb: %v", err)
			}
			// Follow with a small uncompressed packet so we know the bomb was processed.
			if err := u1.Send(2, ChannelUnreliable, []byte("ok")); err != nil {
				t.Fatalf("u1.Send ok: %v", err)
			}
			gotOK := waitNetPacket(t, u2, 2*time.Second)
			if string(gotOK.Payload) != "ok" {
				t.Fatalf("expected ok packet after bomb, got len=%d", len(gotOK.Payload))
			}
			if got := u2.InboxStats().DecompressionRefused; got != 1 {
				t.Fatalf("u2 DecompressionRefused = %d, want 1", got)
			}
		})
	}
}

func TestTransportsCompressionConcurrentRace(t *testing.T) {
	comp := CompressionConfig{Enabled: true, MinSize: 64, Level: flate.BestSpeed}

	// Concurrent WebSocket Send + SetCompression.
	wsSrv, err := ListenWebSocket("127.0.0.1:0", 1, Auth{Compression: comp})
	if err != nil {
		t.Fatalf("ListenWebSocket: %v", err)
	}
	defer func() { _ = wsSrv.Close() }()
	wsCli, err := DialWebSocketWith("ws://"+wsSrv.Addr().String(), DialOptions{Compression: comp})
	if err != nil {
		t.Fatalf("DialWebSocketWith: %v", err)
	}
	defer func() { _ = wsCli.Close() }()
	waitNetPeers(t, wsSrv, 1, 2*time.Second)

	// Concurrent UDPServer/UDPClient Send + SetCompression.
	udpSrv, err := ListenUDPServer("127.0.0.1:0", 1, Auth{Compression: comp})
	if err != nil {
		t.Fatalf("ListenUDPServer: %v", err)
	}
	defer func() { _ = udpSrv.Close() }()
	udpCli, err := DialUDPWith(udpSrv.Addr().String(), udpSrv.PublicKey(), DialOptions{Compression: comp})
	if err != nil {
		t.Fatalf("DialUDPWith: %v", err)
	}
	defer func() { _ = udpCli.Close() }()
	waitNetPeers(t, udpSrv, 1, 2*time.Second)

	payload := bytes.Repeat([]byte("concurrent-netplay-frame-"), 40)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for i := range 25 {
				_ = wsCli.Send(1, ChannelUnreliable, payload)
				_ = wsSrv.Send(PeerBroadcast, ChannelUnreliable, payload)
				if i%5 == 0 {
					_ = wsCli.SetCompression(CompressionConfig{Enabled: i%10 == 0, MinSize: 64})
				}
			}
		}()
		go func() {
			defer wg.Done()
			for i := range 25 {
				_ = udpCli.Send(1, ChannelUnreliable, payload)
				_ = udpSrv.Send(PeerBroadcast, ChannelUnreliable, payload)
				if i%5 == 0 {
					_ = udpCli.SetCompression(CompressionConfig{Enabled: i%10 == 0, MinSize: 64})
					_ = udpSrv.SetCompression(CompressionConfig{Enabled: i%10 == 0, MinSize: 64})
				}
			}
		}()
	}
	wg.Wait()
}
