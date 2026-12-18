//go:build !js

package netplay

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"math/big"
	stdnet "net"
	"net/url"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/wsproto"
)

func TestWebSocketServerKick(t *testing.T) {
	clock := newFakeClock()
	srv, url := listenWS(t, tokenAuth(clock, time.Minute, nil))
	cli, err := DialWebSocket(url, []byte("good"))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = cli.Close() }()
	id := cli.LocalID()
	if ev := nextEvent(t, srv, srv.changed); ev != (PeerEvent{Kind: PeerJoined, Peer: id}) {
		t.Fatalf("event = %+v, want joined", ev)
	}

	if err := srv.Kick(0, "nobody"); !errors.Is(err, ErrUnknownPeer) {
		t.Fatalf("kick of an unknown peer = %v, want ErrUnknownPeer", err)
	}
	if err := srv.Kick(id, "banned"); err != nil {
		t.Fatalf("kick: %v", err)
	}
	awaitChange(t, cli.changed, "the client to notice the kick", func() bool { return cli.State() == ConnDisconnected })
	var kick *KickError
	if err := cli.Err(); !errors.As(err, &kick) || kick.Reason != "banned" || !errors.Is(err, ErrKicked) {
		t.Fatalf("client Err = %v, want a KickError with the reason", err)
	}
	if ev := nextEvent(t, srv, srv.changed); ev != (PeerEvent{Kind: PeerLeft, Peer: id, Reason: "banned"}) {
		t.Fatalf("event = %+v, want left with the reason", ev)
	}
	if err := srv.Send(id, ChannelReliableOrdered, []byte("x")); !errors.Is(err, ErrUnknownPeer) {
		t.Fatalf("send after kick = %v, want ErrUnknownPeer", err)
	}
	if err := srv.Kick(id, "again"); !errors.Is(err, ErrUnknownPeer) {
		t.Fatalf("second kick = %v, want ErrUnknownPeer", err)
	}

	// The session is gone with its secret: a reconnect joins as a new peer, it cannot resume.
	if err := cli.Reconnect(); err != nil {
		t.Fatalf("reconnect after kick: %v", err)
	}
	if cli.LocalID() == id || cli.Resumed() {
		t.Fatalf("reconnect after kick kept ID %d (resumed=%v)", cli.LocalID(), cli.Resumed())
	}
	if ev := nextEvent(t, srv, srv.changed); ev != (PeerEvent{Kind: PeerJoined, Peer: cli.LocalID()}) {
		t.Fatalf("event = %+v, want a new join", ev)
	}
}

func TestWebSocketServerKickDuringGracePeriod(t *testing.T) {
	clock := newFakeClock()
	srv, url := listenWS(t, tokenAuth(clock, time.Minute, nil))
	cli, err := DialWebSocket(url, []byte("good"))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = cli.Close() }()
	id := cli.LocalID()
	if ev := nextEvent(t, srv, srv.changed); ev != (PeerEvent{Kind: PeerJoined, Peer: id}) {
		t.Fatalf("event = %+v, want joined", ev)
	}

	cutWS(cli)
	if ev := nextEvent(t, srv, srv.changed); ev != (PeerEvent{Kind: PeerDropped, Peer: id}) {
		t.Fatalf("event = %+v, want dropped", ev)
	}
	if err := srv.Kick(id, "afk"); err != nil {
		t.Fatalf("kick during grace: %v", err)
	}
	if ev := nextEvent(t, srv, srv.changed); ev != (PeerEvent{Kind: PeerLeft, Peer: id, Reason: "afk"}) {
		t.Fatalf("event = %+v, want left with the reason", ev)
	}

	// A reconnect after the grace-period kick is a new peer, never a resume.
	awaitChange(t, cli.changed, "the client to notice the drop", func() bool { return cli.State() == ConnDisconnected })
	if err := cli.Reconnect(); err != nil {
		t.Fatalf("reconnect after kick: %v", err)
	}
	if cli.LocalID() == id || cli.Resumed() {
		t.Fatalf("reconnect after kick kept ID %d (resumed=%v)", cli.LocalID(), cli.Resumed())
	}
	if ev := nextEvent(t, srv, srv.changed); ev != (PeerEvent{Kind: PeerJoined, Peer: cli.LocalID()}) {
		t.Fatalf("event = %+v, want a new join", ev)
	}
}

func TestUDPServerKick(t *testing.T) {
	clock := newFakeClock()
	srv := listenUDPServer(t, tokenAuth(clock, time.Minute, nil))
	cli, err := DialUDP(srv.Addr().String(), srv.PublicKey(), []byte("good"))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = cli.Close() }()
	id := cli.LocalID()
	if ev := nextEvent(t, srv, srv.changed); ev != (PeerEvent{Kind: PeerJoined, Peer: id}) {
		t.Fatalf("event = %+v, want joined", ev)
	}

	if err := srv.Kick(0, "nobody"); !errors.Is(err, ErrUnknownPeer) {
		t.Fatalf("kick of an unknown peer = %v, want ErrUnknownPeer", err)
	}
	if err := srv.Kick(id, "banned"); err != nil {
		t.Fatalf("kick: %v", err)
	}
	awaitChange(t, cli.changed, "the client to notice the kick", func() bool { return cli.State() == ConnDisconnected })
	var kick *KickError
	if err := cli.Err(); !errors.As(err, &kick) || kick.Reason != "banned" || !errors.Is(err, ErrKicked) {
		t.Fatalf("client Err = %v, want a KickError with the reason", err)
	}
	if ev := nextEvent(t, srv, srv.changed); ev != (PeerEvent{Kind: PeerLeft, Peer: id, Reason: "banned"}) {
		t.Fatalf("event = %+v, want left with the reason", ev)
	}
	if err := srv.Send(id, ChannelUnreliable, []byte("x")); !errors.Is(err, ErrUnknownPeer) {
		t.Fatalf("send after kick = %v, want ErrUnknownPeer", err)
	}
	if err := srv.Kick(id, "again"); !errors.Is(err, ErrUnknownPeer) {
		t.Fatalf("second kick = %v, want ErrUnknownPeer", err)
	}

	// The session is gone with its secret: a reconnect joins as a new peer, it cannot resume.
	if err := cli.Reconnect(); err != nil {
		t.Fatalf("reconnect after kick: %v", err)
	}
	if cli.LocalID() == id || cli.Resumed() {
		t.Fatalf("reconnect after kick kept ID %d (resumed=%v)", cli.LocalID(), cli.Resumed())
	}
	if ev := nextEvent(t, srv, srv.changed); ev != (PeerEvent{Kind: PeerJoined, Peer: cli.LocalID()}) {
		t.Fatalf("event = %+v, want a new join", ev)
	}
}

func TestUDPServerKickDuringGracePeriod(t *testing.T) {
	clock := newFakeClock()
	auth := tokenAuth(clock, time.Minute, nil)
	auth.IdleTimeout = 3 * time.Second
	srv := listenUDPServer(t, auth)
	cli, err := DialUDP(srv.Addr().String(), srv.PublicKey(), []byte("good"))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = cli.Close() }()
	id := cli.LocalID()
	if ev := nextEvent(t, srv, srv.changed); ev != (PeerEvent{Kind: PeerJoined, Peer: id}) {
		t.Fatalf("event = %+v, want joined", ev)
	}

	cutUDP(cli)
	clock.Advance(3 * time.Second)
	if ev := nextEvent(t, srv, srv.changed); ev != (PeerEvent{Kind: PeerDropped, Peer: id}) {
		t.Fatalf("event = %+v, want dropped after the idle timeout", ev)
	}
	if err := srv.Kick(id, "afk"); err != nil {
		t.Fatalf("kick during grace: %v", err)
	}
	if ev := nextEvent(t, srv, srv.changed); ev != (PeerEvent{Kind: PeerLeft, Peer: id, Reason: "afk"}) {
		t.Fatalf("event = %+v, want left with the reason", ev)
	}

	// A reconnect after the grace-period kick is a new peer, never a resume.
	if err := cli.Reconnect(); err != nil {
		t.Fatalf("reconnect after kick: %v", err)
	}
	if cli.LocalID() == id || cli.Resumed() {
		t.Fatalf("reconnect after kick kept ID %d (resumed=%v)", cli.LocalID(), cli.Resumed())
	}
	if ev := nextEvent(t, srv, srv.changed); ev != (PeerEvent{Kind: PeerJoined, Peer: cli.LocalID()}) {
		t.Fatalf("event = %+v, want a new join", ev)
	}
}

// #3939: closing the TCP socket immediately after writing the kick close frame while the client still had unread frames in flight made the kernel send a TCP RST, which on Windows discarded the unread close frame and turned ErrKicked into a generic network drop.
func TestWebSocketServerKickWhileClientKeepsSending(t *testing.T) {
	srv, url := listenWS(t, Auth{GracePeriod: time.Minute})
	for i := range 30 {
		cli, err := DialWebSocket(url, nil)
		if err != nil {
			t.Fatalf("kick %d: dial: %v", i, err)
		}
		id := cli.LocalID()
		if ev := nextEvent(t, srv, srv.changed); ev != (PeerEvent{Kind: PeerJoined, Peer: id}) {
			_ = cli.Close()
			t.Fatalf("kick %d: event = %+v, want joined", i, ev)
		}

		stop, sent := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(sent)
			for {
				select {
				case <-stop:
					return
				default:
				}
				_ = cli.Send(srv.LocalID(), ChannelUnreliable, []byte("input"))
				time.Sleep(50 * time.Microsecond)
			}
		}()

		// Confirm client input frames are actively arriving before kicking.
		awaitChange(t, srv.changed, "server to receive client input", func() bool {
			for {
				pkt, ok := srv.Recv()
				if !ok {
					return false
				}
				if pkt.From == id {
					return true
				}
			}
		})

		if err := srv.Kick(id, "banned"); err != nil {
			close(stop)
			<-sent
			_ = cli.Close()
			t.Fatalf("kick %d: Kick: %v", i, err)
		}
		awaitChange(t, cli.changed, "client to notice the kick", func() bool { return cli.State() == ConnDisconnected })
		close(stop)
		<-sent

		var kick *KickError
		if err := cli.Err(); !errors.As(err, &kick) || kick.Reason != "banned" || !errors.Is(err, ErrKicked) {
			_ = cli.Close()
			t.Fatalf("kick %d: client Err = %v, want KickError(banned)", i, err)
		}
		if ev := nextEvent(t, srv, srv.changed); ev != (PeerEvent{Kind: PeerLeft, Peer: id, Reason: "banned"}) {
			_ = cli.Close()
			t.Fatalf("kick %d: event = %+v, want left(banned)", i, ev)
		}
		_ = cli.Close()
	}
}

func selfSignedKickTLS(t *testing.T) *tls.Config {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		DNSNames:     []string{"localhost"},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
}

func rawWSHelloTLS(t *testing.T, srv *WebSocketServer, h hello) (stdnet.Conn, *bufio.Reader, welcome) {
	t.Helper()
	conn, err := tls.Dial("tcp", srv.Addr().String(), &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatalf("tls dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	br := bufio.NewReader(conn)
	u := &url.URL{Scheme: "wss", Host: srv.Addr().String(), Path: "/"}
	if _, err := wsproto.ClientUpgrade(conn, br, u, nil, nil); err != nil {
		t.Fatalf("tls upgrade: %v", err)
	}
	if err := writeWSFrame(conn, wsOpBinary, true, encodeHello(h, 0)); err != nil {
		t.Fatalf("write hello: %v", err)
	}
	_, _, payload, _, err := readWSFrame(br)
	if err != nil {
		t.Fatalf("read welcome: %v", err)
	}
	w, err := acceptServerHandshake(payload, h.nonce)
	if err != nil {
		t.Fatalf("accept handshake: %v", err)
	}
	return conn, br, w
}

func wsClientConnFor(t *testing.T, srv *WebSocketServer, peer PeerID) *wsClientConn {
	t.Helper()
	srv.mu.Lock()
	defer srv.mu.Unlock()
	sess := srv.table.sessions[peer]
	if sess == nil {
		t.Fatalf("session %d not found", peer)
	}
	c, ok := sess.link.(*wsClientConn)
	if !ok || c == nil {
		t.Fatalf("session %d link = %T, want *wsClientConn", peer, sess.link)
	}
	return c
}

// #3939: after writing the close frame, the server half-closes its write side (TCP FIN, plus TLS close_notify for wss://) and keeps draining incoming frames until the peer's close frame arrives.
func TestWebSocketServerKickHalfClosesAndDrainsBeforeClose(t *testing.T) {
	for _, useTLS := range []bool{false, true} {
		name := "tcp"
		if useTLS {
			name = "tls"
		}
		t.Run(name, func(t *testing.T) {
			var srv *WebSocketServer
			var conn stdnet.Conn
			var br *bufio.Reader
			var w welcome
			h, _ := newHello([]byte("token"), resumeState{}, "")
			if useTLS {
				var err error
				srv, err = ListenWebSocketTLS("127.0.0.1:0", 1, Auth{}, selfSignedKickTLS(t), nil)
				if err != nil {
					t.Fatalf("ListenWebSocketTLS: %v", err)
				}
				t.Cleanup(func() { _ = srv.Close() })
				conn, br, w = rawWSHelloTLS(t, srv, h)
			} else {
				srv = listenWSKeepAlive(t, Auth{}, wsKeepAlive{ping: time.Second, idle: time.Minute})
				var err error
				conn, br, w, err = rawWSHello(t, srv, h)
				if err != nil {
					t.Fatalf("handshake: %v", err)
				}
			}
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			if ev := nextEvent(t, srv, srv.changed); ev != (PeerEvent{Kind: PeerJoined, Peer: w.peer}) {
				t.Fatalf("event = %+v, want joined", ev)
			}
			client := wsClientConnFor(t, srv, w.peer)

			// Queue client-to-server traffic right before kicking.
			for range 5 {
				if err := writeWSFrame(conn, wsOpBinary, true, encodeWireFrame(ChannelUnreliable, 1, []byte("in-flight"))); err != nil {
					t.Fatalf("write in-flight frame: %v", err)
				}
			}
			if err := srv.Kick(w.peer, "banned"); err != nil {
				t.Fatalf("Kick: %v", err)
			}

			// The client receives the kick close frame, followed by a clean EOF from the server's half-close (not a reset).
			for {
				_, op, payload, _, err := readWSFrame(br)
				if err != nil {
					t.Fatalf("read close frame: %v", err)
				}
				if op == wsOpClose {
					if code := wsCloseCode(payload); code != wsCloseKicked || string(payload[2:]) != "banned" {
						t.Fatalf("close = (%d, %q), want (%d, %q)", code, string(payload[2:]), wsCloseKicked, "banned")
					}
					break
				}
			}
			if _, _, _, _, err := readWSFrame(br); !errors.Is(err, io.EOF) {
				t.Fatalf("read after close frame = %v, want io.EOF from half-close", err)
			}

			// While the client has not answered the close frame yet, the server keeps draining and discarding frames (pings included) without closing early.
			if err := writeWSFrame(conn, wsOpPing, true, []byte("late-ping")); err != nil {
				t.Fatalf("write late ping: %v", err)
			}
			if err := writeWSFrame(conn, wsOpBinary, true, encodeWireFrame(ChannelUnreliable, 2, []byte("late-input"))); err != nil {
				t.Fatalf("write late binary: %v", err)
			}
			select {
			case <-client.readDone:
				t.Fatal("readClientLoop exited before the client sent its close reply")
			case <-client.writerDone:
				t.Fatal("writeClientLoop exited before the client sent its close reply")
			default:
			}
			if err := writeWSFrame(conn, wsOpClose, true, nil); err != nil {
				t.Fatalf("write close reply: %v", err)
			}

			// Once the client's close frame arrives, both server loops exit promptly.
			select {
			case <-client.readDone:
			case <-time.After(2 * time.Second):
				t.Fatal("readClientLoop did not exit after client close reply")
			}
			select {
			case <-client.writerDone:
			case <-time.After(2 * time.Second):
				t.Fatal("writeClientLoop did not exit after client close reply")
			}
		})
	}
}

// #3939: a client that never answers the server's close frame (whether silent or still sending data frames) is still disconnected within flushBy.
func TestWebSocketServerKickDisconnectsUnresponsiveClientWithinFlushBy(t *testing.T) {
	for _, tc := range []struct {
		name        string
		keepSending bool
	}{
		{name: "silent", keepSending: false},
		{name: "keeps sending", keepSending: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := listenWSKeepAlive(t, Auth{}, wsKeepAlive{ping: time.Second, idle: time.Minute})
			h, _ := newHello([]byte("token"), resumeState{}, "")
			conn, br, w, err := rawWSHello(t, srv, h)
			if err != nil {
				t.Fatalf("handshake: %v", err)
			}
			_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
			if ev := nextEvent(t, srv, srv.changed); ev != (PeerEvent{Kind: PeerJoined, Peer: w.peer}) {
				t.Fatalf("event = %+v, want joined", ev)
			}
			client := wsClientConnFor(t, srv, w.peer)

			var stopSend chan struct{}
			var sendDone chan struct{}
			if tc.keepSending {
				stopSend = make(chan struct{})
				sendDone = make(chan struct{})
				go func() {
					defer close(sendDone)
					frame := encodeWireFrame(ChannelUnreliable, 1, []byte("spam"))
					for {
						select {
						case <-stopSend:
							return
						default:
						}
						if err := writeWSFrame(conn, wsOpBinary, true, frame); err != nil {
							return
						}
						time.Sleep(5 * time.Millisecond)
					}
				}()
				defer func() {
					close(stopSend)
					<-sendDone
				}()
			}

			if err := srv.Kick(w.peer, "afk"); err != nil {
				t.Fatalf("Kick: %v", err)
			}

			// Read the kick close frame, then deliberately never send a close reply or close the socket.
			for {
				_, op, payload, _, err := readWSFrame(br)
				if err != nil {
					t.Fatalf("read close frame: %v", err)
				}
				if op == wsOpClose {
					if code := wsCloseCode(payload); code != wsCloseKicked || string(payload[2:]) != "afk" {
						t.Fatalf("close = (%d, %q), want (%d, %q)", code, string(payload[2:]), wsCloseKicked, "afk")
					}
					break
				}
			}

			// Both the writer and reader must finish within flushBy (plus scheduling slack), never waiting for the 1-minute idle timeout.
			deadline := time.After(wsCloseFlushTimeout + 2*time.Second)
			select {
			case <-client.writerDone:
			case <-deadline:
				t.Fatalf("writeClientLoop stayed open past %v flush deadline", wsCloseFlushTimeout)
			}
			select {
			case <-client.readDone:
			case <-deadline:
				t.Fatalf("readClientLoop stayed open past %v flush deadline", wsCloseFlushTimeout)
			}
		})
	}
}
