//go:build !js

package netplay

import (
	"bufio"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	stdnet "net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/wsproto"
)

const (
	maxWSHandshakeSize = 1 << 20 // 1 MiB cap on the HTTP upgrade request's headers
	wsWriteTimeout     = 10 * time.Second
	// wsCloseFlushTimeout bounds how long WebSocketServer.Kick and Close let a client's writer flush the frames already queued for it, write the close frame and wait for the client's close reply or EOF before they cut the connection, and how long WebSocketTransport.Close waits for the server to answer its close frame.
	wsCloseFlushTimeout = time.Second
	wsDialTimeout       = 10 * time.Second
	wsHandshakeTimeout  = 10 * time.Second

	// wsMaxHelloFrame bounds the first frame a server reads from a client, which is the hello: its header, a token of at most MaxTokenSize bytes and the client version trailer.
	wsMaxHelloFrame = hsHelloHeader + MaxTokenSize + 1 + hsMaxClientVersion
	// wsMaxReplyFrame bounds the welcome or reject a client reads in the handshake.
	wsMaxReplyFrame = 1 << 10

	// wsMinIdle is the shortest Auth.IdleTimeout a WebSocket server uses, as for UDP.
	wsMinIdle = 3 * time.Second
	// wsClientPing is how often a native client pings the server, and wsClientIdle how long it waits for any frame before it counts the server as gone. Pinging much more often than the idle timeout keeps a healthy connection alive whatever interval the server pings at.
	wsClientPing = 2 * time.Second
	wsClientIdle = 10 * time.Second
)

// The RFC 6455 framing lives in wsproto, shared with pkg/online/wsclient; these aliases keep the netplay call sites, and the frame-level internal tests, unchanged.
const (
	wsOpContinuation    = wsproto.OpContinuation
	wsOpText            = wsproto.OpText
	wsOpBinary          = wsproto.OpBinary
	wsOpClose           = wsproto.OpClose
	wsOpPing            = wsproto.OpPing
	wsOpPong            = wsproto.OpPong
	wsRSV1              = wsproto.RSV1
	wsRSV2              = wsproto.RSV2
	wsRSV3              = wsproto.RSV3
	wsMaxControlPayload = wsproto.MaxControlPayload
	maxWSMessageSize    = wsproto.MaxMessageSize
	wsEagerAlloc        = wsproto.EagerAlloc
)

var (
	wsAcceptKey         = wsproto.AcceptKey
	readWSFrame         = wsproto.ReadFrame
	readWSFrameLimit    = wsproto.ReadFrameLimit
	readWSFrameRSV      = wsproto.ReadFrameRSV
	readWSFrameLimitRSV = wsproto.ReadFrameLimitRSV
	writeWSFrame        = wsproto.WriteFrame
	writeWSFrameRSV     = wsproto.WriteFrameRSV
)

// writeWSFrameDeadline writes one frame with wsWriteTimeout as its deadline, unless closing is set. Close sets closing before it breaks pending writes with a deadline of now, and this checks closing after setting its own deadline, so a writer that takes the lock after Close began either sees closing or set its deadline before Close's: it can never push the deadline past Close's and hold Close up for wsWriteTimeout.
func writeWSFrameDeadline(conn stdnet.Conn, closing *atomic.Bool, opcode byte, masked bool, payload []byte) error {
	return writeWSFrameByRSV(conn, closing, time.Now().Add(wsWriteTimeout), 0, opcode, masked, payload)
}

// writeWSFrameDeadlineRSV is writeWSFrameDeadline with explicit RFC 6455 RSV bits.
func writeWSFrameDeadlineRSV(conn stdnet.Conn, closing *atomic.Bool, rsv byte, opcode byte, masked bool, payload []byte) error {
	return writeWSFrameByRSV(conn, closing, time.Now().Add(wsWriteTimeout), rsv, opcode, masked, payload)
}

// writeWSFrameBy is writeWSFrameDeadline with deadline as the write deadline.
func writeWSFrameBy(conn stdnet.Conn, closing *atomic.Bool, deadline time.Time, opcode byte, masked bool, payload []byte) error {
	return writeWSFrameByRSV(conn, closing, deadline, 0, opcode, masked, payload)
}

// writeWSFrameByRSV writes one frame with explicit RSV bits and deadline.
func writeWSFrameByRSV(conn stdnet.Conn, closing *atomic.Bool, deadline time.Time, rsv byte, opcode byte, masked bool, payload []byte) error {
	_ = conn.SetWriteDeadline(deadline)
	if closing.Load() {
		_ = conn.SetWriteDeadline(time.Now())
		return ErrClosed
	}
	err := writeWSFrameRSV(conn, rsv, opcode, masked, payload)
	_ = conn.SetWriteDeadline(time.Time{})
	return err
}

// wsKeepAlive is how often a WebSocket endpoint pings its peer, and how long it waits for any frame, a pong included, before it counts the connection as dropped. Without it a peer whose network vanished without a FIN or RST, a half-open connection, would keep its session forever (#546).
type wsKeepAlive struct {
	ping time.Duration
	idle time.Duration
}

// serverKeepAlive derives the server's keepalive from Auth.IdleTimeout: 10 seconds when zero, at least wsMinIdle, with a ping every third of it so a client that answers pings is never idle that long.
func serverKeepAlive(auth Auth) wsKeepAlive {
	idle := auth.IdleTimeout
	if idle <= 0 {
		idle = 10 * time.Second
	}
	idle = max(idle, wsMinIdle)
	return wsKeepAlive{ping: idle / 3, idle: idle}
}

// clientKeepAlive is the native client's keepalive.
var clientKeepAlive = wsKeepAlive{ping: wsClientPing, idle: wsClientIdle}

// wsPingLoop pings the peer every interval with an 8-byte monotonic timestamp token until stop closes or closing is set. A ping that cannot be written closes the connection, so the read loop ends and reports the drop.
func wsPingLoop(conn stdnet.Conn, writeMu *sync.Mutex, closing *atomic.Bool, masked bool, every time.Duration, metrics *wsLinkMetrics, stop <-chan struct{}) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			var payload []byte
			if metrics != nil {
				payload = encodeUDPPingPayload(metrics.issuePing(time.Now()))
			}
			writeMu.Lock()
			err := writeWSFrameDeadline(conn, closing, wsOpPing, masked, payload)
			writeMu.Unlock()
			if errors.Is(err, ErrClosed) {
				return // Close owns the connection now and sends the close frame itself
			}
			if err != nil {
				_ = conn.Close()
				return
			}
		}
	}
}

// wsIdleReader reads from a connection and, once armed with an idle timeout, moves the read deadline to now plus that timeout before every read. A connection is dropped only when no byte at all arrives for the idle timeout, so a large frame that arrives slowly but steadily is read whole, while a stalled peer, or one whose network vanished, still times out (#546).
type wsIdleReader struct {
	conn stdnet.Conn
	idle time.Duration // zero until the handshake is done, so the handshake's own deadline stays in force
}

func (r *wsIdleReader) Read(p []byte) (int, error) {
	if r.idle > 0 {
		_ = r.conn.SetReadDeadline(time.Now().Add(r.idle))
	}
	return r.conn.Read(p)
}

// WebSocketTransport is a client-side RFC 6455 WebSocket Transport. Binary WebSocket frames carry the 5-byte channel+seq wire header.
//
// The first message each way is the connection handshake: the client presents its token and the server answers with the ID it assigned, or a reason for refusing. A dropped client keeps its session on the server for Auth.GracePeriod, and Reconnect resumes it with the same ID.
type WebSocketTransport struct {
	rawURL        string
	token         []byte
	clientVersion string
	ka            wsKeepAlive

	dialMu  sync.Mutex // serializes Reconnect
	writeMu sync.Mutex
	closing atomic.Bool // set by Close, see writeWSFrameDeadline
	seq     map[Channel]uint32

	mu          sync.Mutex
	conn        stdnet.Conn
	br          *bufio.Reader
	readDone    <-chan struct{} // closed when conn's read loop returns; Close waits on it for the server to answer the close frame
	metrics     *wsLinkMetrics
	localID     PeerID
	serverID    PeerID
	channels    ChannelConfig
	compression CompressionConfig
	deflate     bool
	state       ConnState
	err         error
	resume      resumeState
	resumed     bool
	inbox       packetQueue
	changed     chan struct{}

	// admissions counts handshakes that admitted the client as a new peer rather than resuming, so a RelayTransport can tell its relay session was lost even when the new ID equals the old one.
	admissions uint64
	// resumes counts handshakes that resumed an existing session, so a Router can resend pending RPC requests even when Reconnect finishes between Poll ticks.
	resumes uint64
}

// webSocketHostPort joins the URL's host and port, defaulting by scheme; see wsproto.HostPort.
func webSocketHostPort(u *url.URL) (string, error) {
	return wsproto.HostPort(u)
}

// DialWebSocket opens an RFC 6455 WebSocket connection to rawURL (ws:// or wss://), presents token in the connection handshake and returns a Transport ready for non-blocking Send/Recv once the server accepts it. The server assigns the client's ID, which LocalID reports. A refusal returns a *RejectError that matches ErrRejected.
//
// The client pings the server every 2 seconds and counts the connection as dropped, reporting ConnDisconnected, when no frame arrives for 10 seconds.
func DialWebSocket(rawURL string, token []byte) (*WebSocketTransport, error) {
	return dialWebSocket(rawURL, DialOptions{Token: token}, clientKeepAlive, resumeState{})
}

// DialWebSocketWith is DialWebSocket taking the client's options: its token, the build string it reports to the server and an optional resume token.
func DialWebSocketWith(rawURL string, o DialOptions) (*WebSocketTransport, error) {
	var res resumeState
	if o.Resume != "" {
		r, err := decodeResumeToken(o.Resume)
		if err != nil {
			return nil, err
		}
		res = r
	}
	return dialWebSocket(rawURL, o, clientKeepAlive, res)
}

// DialWebSocketResume is DialWebSocket for a client that stored a ResumeToken, for example across an app restart: within the server's grace period it resumes the session, keeping the peer ID, and Resumed reports true. Past it, or when the server replaced the token's secret, the handshake is a fresh join that Auth.Verify checks as usual. A malformed token returns ErrInvalidResumeToken without dialing.
func DialWebSocketResume(rawURL string, token []byte, resume string) (*WebSocketTransport, error) {
	return DialWebSocketWith(rawURL, DialOptions{Token: token, Resume: resume})
}

// ResumeToken returns an opaque credential for the current session, empty before the first welcome on a fresh join. A client created with DialWebSocketResume reports the stored token until the first welcome replaces it. Store it after every handshake, because each one replaces the secret it carries, treat it like a password, and clear it after Close. DialWebSocketResume presents it.
func (wt *WebSocketTransport) ResumeToken() string {
	if wt == nil {
		return ""
	}
	wt.mu.Lock()
	defer wt.mu.Unlock()
	if wt.resume.peer == 0 {
		return ""
	}
	return encodeResumeToken(wt.resume)
}

func dialWebSocket(rawURL string, o DialOptions, ka wsKeepAlive, resume resumeState) (*WebSocketTransport, error) {
	if len(o.Token) > MaxTokenSize {
		return nil, ErrTokenTooLarge
	}
	if err := o.Compression.Validate(); err != nil {
		return nil, err
	}
	wt := &WebSocketTransport{
		rawURL:        rawURL,
		token:         slices.Clone(o.Token),
		clientVersion: o.ClientVersion,
		ka:            ka,
		channels:      o.Channels,
		compression:   o.Compression,
		resume:        resume,
		changed:       make(chan struct{}, 1),
	}
	if err := wt.connect(); err != nil {
		return nil, err
	}
	return wt, nil
}

// SetChannelConfig updates the extra reliable lanes accepted by this transport.
func (wt *WebSocketTransport) SetChannelConfig(cfg ChannelConfig) {
	wt.mu.Lock()
	defer wt.mu.Unlock()
	wt.channels = cfg
}

// SetCompression updates the client's RFC 7692 permessage-deflate compression settings. Negotiation happens during the HTTP upgrade (on dial or Reconnect), while MinSize, Level, and MaxInflated apply immediately when permessage-deflate was negotiated on the current connection.
func (wt *WebSocketTransport) SetCompression(cfg CompressionConfig) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	wt.mu.Lock()
	defer wt.mu.Unlock()
	wt.compression = cfg
	return nil
}

// Reconnect drops the current connection, if any, without a goodbye, dials the server again and resumes the session: within the server's grace period the client keeps its ID, and Resumed reports true. Past it, the server admits the client as a new peer when its token is still valid, and LocalID changes.
func (wt *WebSocketTransport) Reconnect() error {
	wt.dialMu.Lock()
	defer wt.dialMu.Unlock()
	wt.mu.Lock()
	if wt.state == ConnClosed {
		wt.mu.Unlock()
		return ErrClosed
	}
	old := wt.conn
	wt.conn, wt.br = nil, nil
	wt.state = ConnConnecting
	wt.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	return wt.connect()
}

// connect dials, upgrades and runs the handshake, then starts the read loop.
func (wt *WebSocketTransport) connect() error {
	wt.mu.Lock()
	if wt.state == ConnClosed {
		wt.mu.Unlock()
		return ErrClosed
	}
	res := wt.resume
	offerDeflate := wt.compression.Enabled
	wt.mu.Unlock()

	conn, br, ir, deflate, err := dialWebSocketConn(wt.rawURL, offerDeflate)
	if err != nil {
		return wt.fail(err)
	}
	w, err := clientHandshake(conn, br, wt.token, wt.clientVersion, res, deflate, wt.recordDecompressionRefused)
	if err != nil {
		_ = conn.Close()
		return wt.fail(err)
	}
	_ = conn.SetDeadline(time.Time{})
	// Any byte from the server, its pongs and pings included, proves the connection is alive.
	ir.idle = wt.ka.idle

	wt.mu.Lock()
	if wt.state == ConnClosed {
		wt.mu.Unlock()
		_ = conn.Close()
		return ErrClosed
	}
	metrics := &wsLinkMetrics{}
	stop := make(chan struct{})
	wt.conn, wt.br, wt.metrics, wt.readDone = conn, br, metrics, stop
	wt.deflate = deflate
	wt.localID, wt.serverID = w.peer, w.server
	wt.resume = resumeState{peer: w.peer, secret: w.secret}
	wt.resumed = w.resumed
	if w.resumed {
		wt.resumes++
	} else {
		wt.admissions++
	}
	wt.state = ConnOpen
	wt.err = nil
	wt.mu.Unlock()
	go wsPingLoop(conn, &wt.writeMu, &wt.closing, true, wt.ka.ping, metrics, stop)
	go wt.readLoop(conn, br, deflate, metrics, stop)
	return nil
}

// fail records a failed connect.
func (wt *WebSocketTransport) fail(err error) error {
	wt.mu.Lock()
	if wt.state != ConnClosed {
		wt.state = ConnDisconnected
		wt.err = err
	}
	wt.mu.Unlock()
	return err
}

// clientHandshake sends the hello and reads the server's answer within the dial's deadline.
func clientHandshake(conn stdnet.Conn, br *bufio.Reader, token []byte, clientVersion string, res resumeState, deflate bool, onDecompRefused func()) (welcome, error) {
	h, err := newHello(token, res, clientVersion)
	if err != nil {
		return welcome{}, err
	}
	if err := writeWSFrame(conn, wsOpBinary, true, encodeHello(h, 0)); err != nil {
		return welcome{}, err
	}
	fin, rsv, op, payload, _, err := readWSFrameLimitRSV(br, wsMaxReplyFrame)
	if err != nil {
		return welcome{}, fmt.Errorf("net: websocket handshake read: %w", err)
	}
	if !fin || op != wsOpBinary || (rsv&(wsRSV2|wsRSV3)) != 0 || ((rsv&wsRSV1) != 0 && !deflate) {
		return welcome{}, ErrInvalidPacket
	}
	if (rsv & wsRSV1) != 0 {
		payload, err = decompressWSMessage(payload, wsMaxReplyFrame)
		if err != nil {
			if onDecompRefused != nil {
				onDecompRefused()
			}
			return welcome{}, err
		}
	}
	return acceptServerHandshake(payload, h.nonce)
}

// dialWebSocketConn opens the TCP (or TLS) connection and performs the HTTP upgrade. The returned connection still has the handshake deadline set, and the returned wsIdleReader, under the bufio.Reader, is not armed yet.
func dialWebSocketConn(rawURL string, offerDeflate bool) (stdnet.Conn, *bufio.Reader, *wsIdleReader, bool, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, nil, nil, false, fmt.Errorf("net: parse websocket url: %w", err)
	}
	host, err := webSocketHostPort(u)
	if err != nil {
		return nil, nil, nil, false, err
	}

	dialer := &stdnet.Dialer{Timeout: wsDialTimeout}
	var conn stdnet.Conn
	if u.Scheme == "wss" {
		conn, err = tls.DialWithDialer(dialer, "tcp", host, &tls.Config{ServerName: u.Hostname()})
	} else {
		conn, err = dialer.Dial("tcp", host)
	}
	if err != nil {
		return nil, nil, nil, false, err
	}
	_ = conn.SetDeadline(time.Now().Add(wsHandshakeTimeout))

	ir := &wsIdleReader{conn: conn}
	br := bufio.NewReader(ir)
	var exts []string
	if offerDeflate {
		exts = []string{wsPerMessageDeflateOffer}
	}
	_, respExts, err := wsproto.ClientUpgradeWithExtensions(conn, br, u, nil, nil, exts)
	if err != nil {
		_ = conn.Close()
		return nil, nil, nil, false, err
	}
	deflate, err := acceptClientWSDeflate(offerDeflate, respExts)
	if err != nil {
		_ = conn.Close()
		return nil, nil, nil, false, err
	}
	return conn, br, ir, deflate, nil
}

func (wt *WebSocketTransport) maxInflated() int {
	wt.mu.Lock()
	cfg := wt.compression
	wt.mu.Unlock()
	return cfg.effectiveMaxInflated(maxWSMessageSize)
}

func (wt *WebSocketTransport) recordDecompressionRefused() {
	wt.mu.Lock()
	wt.inbox.refuseDecompression()
	wt.mu.Unlock()
}

func (wt *WebSocketTransport) readLoop(conn stdnet.Conn, br *bufio.Reader, deflate bool, metrics *wsLinkMetrics, stop chan struct{}) {
	cause := ErrDisconnected
	defer func() {
		close(stop)
		wt.mu.Lock()
		if wt.conn == conn {
			wt.conn, wt.br, wt.metrics, wt.readDone = nil, nil, nil, nil
			wt.deflate = false
			if wt.state == ConnOpen {
				wt.state = ConnDisconnected
				wt.err = cause
			}
		}
		wt.mu.Unlock()
		_ = conn.Close()
		wt.notify()
	}()

	var fragBuf []byte
	var fragOp byte
	var fragCompressed bool
	inFrag := false

	for {
		fin, rsv, op, payload, _, err := readWSFrameRSV(br)
		if err != nil {
			cause = fmt.Errorf("%w: %w", ErrDisconnected, err)
			return
		}
		if (rsv&(wsRSV2|wsRSV3)) != 0 || ((rsv&wsRSV1) != 0 && (!deflate || (op != wsOpBinary && op != wsOpText))) {
			cause = fmt.Errorf("%w: %w", ErrDisconnected, ErrInvalidPacket)
			return
		}
		switch op {
		case wsOpPing:
			wt.writeMu.Lock()
			_ = writeWSFrameDeadline(conn, &wt.closing, wsOpPong, true, payload)
			wt.writeMu.Unlock()
		case wsOpPong:
			metrics.handlePong(payload, time.Now())
		case wsOpClose:
			if wsCloseCode(payload) == wsCloseKicked {
				reason := ""
				if len(payload) > 2 {
					reason = string(payload[2:])
				}
				cause = &KickError{Reason: reason}
			}
			wt.writeMu.Lock()
			_ = writeWSFrameDeadline(conn, &wt.closing, wsOpClose, true, nil)
			wt.writeMu.Unlock()
			return
		case wsOpBinary, wsOpText:
			if inFrag {
				cause = fmt.Errorf("%w: %w", ErrDisconnected, ErrInvalidPacket)
				return
			}
			if !fin {
				fragOp = op
				fragCompressed = (rsv & wsRSV1) != 0
				fragBuf = append(fragBuf[:0], payload...)
				inFrag = true
				continue
			}
			if op == wsOpBinary {
				if (rsv & wsRSV1) != 0 {
					inflated, decErr := decompressWSMessage(payload, wt.maxInflated())
					if decErr != nil {
						wt.recordDecompressionRefused()
						cause = fmt.Errorf("%w: %w", ErrDisconnected, decErr)
						return
					}
					payload = inflated
				}
				wt.deliverBinary(conn, metrics, payload)
			}
		case wsOpContinuation:
			if !inFrag {
				continue
			}
			if len(fragBuf)+len(payload) > maxWSMessageSize {
				return
			}
			fragBuf = append(fragBuf, payload...)
			if fin {
				if fragOp == wsOpBinary {
					var msg []byte
					if fragCompressed {
						inflated, decErr := decompressWSMessage(fragBuf, wt.maxInflated())
						if decErr != nil {
							wt.recordDecompressionRefused()
							cause = fmt.Errorf("%w: %w", ErrDisconnected, decErr)
							return
						}
						msg = inflated
					} else {
						msg = make([]byte, len(fragBuf))
						copy(msg, fragBuf)
					}
					wt.deliverBinary(conn, metrics, msg)
				}
				fragBuf = fragBuf[:0]
				fragCompressed = false
				inFrag = false
			}
		}
	}
}

func (wt *WebSocketTransport) deliverBinary(conn stdnet.Conn, metrics *wsLinkMetrics, frame []byte) {
	if len(frame) > 0 && (Channel(frame[0]) == wsAppPingChannel || Channel(frame[0]) == wsAppPongChannel) {
		return
	}
	ch, seq, payload, err := decodeWireFrame(frame)
	if err != nil {
		return
	}
	cp := make([]byte, len(payload))
	copy(cp, payload)
	wt.mu.Lock()
	if wt.conn == conn && wt.state == ConnOpen && wt.channels.allowsChannel(ch) {
		metrics.recordRecv(len(frame))
		wt.inbox.push(Packet{
			From:    wt.serverID,
			Channel: ch,
			Payload: cp,
			Seq:     seq,
		})
	}
	wt.mu.Unlock()
	wt.notify()
}

// notify wakes a waiter on changed without blocking.
func (wt *WebSocketTransport) notify() {
	select {
	case wt.changed <- struct{}{}:
	default:
	}
}

// Send frames payload with the 5-byte channel+seq header and sends it as a masked RFC 6455 binary WebSocket frame to the server. It returns ErrDisconnected while the connection is down.
func (wt *WebSocketTransport) Send(to PeerID, ch Channel, payload []byte) error {
	if wireHeaderSize+len(payload) > maxWSMessageSize {
		return ErrPayloadTooLarge
	}
	wt.mu.Lock()
	state, conn, serverID, channels, deflate, compCfg, metrics := wt.state, wt.conn, wt.serverID, wt.channels, wt.deflate, wt.compression, wt.metrics
	wt.mu.Unlock()
	switch {
	case state == ConnClosed:
		return ErrClosed
	case state != ConnOpen || conn == nil:
		return ErrDisconnected
	}
	if to != PeerBroadcast && to != serverID {
		return ErrUnknownPeer
	}
	if !channels.allowsChannel(ch) {
		return ErrInvalidPacket
	}

	wt.writeMu.Lock()
	defer wt.writeMu.Unlock()
	if wt.seq == nil {
		wt.seq = make(map[Channel]uint32)
	}
	wt.seq[ch]++
	frame := encodeWireFrame(ch, wt.seq[ch], payload)
	var rsv byte
	if deflate && compCfg.Enabled {
		if comp, ok := compressWSMessage(compCfg, frame); ok {
			frame = comp
			rsv = wsRSV1
		}
	}
	err := writeWSFrameDeadlineRSV(conn, &wt.closing, rsv, wsOpBinary, true, frame)
	if err == nil && metrics != nil {
		metrics.recordSent(len(frame))
	}
	return err
}

// SetInboxLimits bounds the packets the transport keeps until Recv takes them (see InboxLimits).
func (wt *WebSocketTransport) SetInboxLimits(l InboxLimits) {
	wt.mu.Lock()
	defer wt.mu.Unlock()
	wt.inbox.setLimits(l)
}

// InboxStats reports what the transport's inbox holds and what its limits dropped or warned about.
func (wt *WebSocketTransport) InboxStats() InboxStats {
	wt.mu.Lock()
	defer wt.mu.Unlock()
	return wt.inbox.stats()
}

// LinkStats reports RTT, RTT variance, and byte/packet counters for the connected server.
func (wt *WebSocketTransport) LinkStats(peer PeerID) (LinkStats, bool) {
	wt.mu.Lock()
	open := wt.state == ConnOpen && peer == wt.serverID
	metrics := wt.metrics
	wt.mu.Unlock()
	if !open || metrics == nil {
		return LinkStats{}, false
	}
	return metrics.snapshot(), true
}

// Recv pops the next received packet without blocking.
func (wt *WebSocketTransport) Recv() (Packet, bool) {
	wt.mu.Lock()
	defer wt.mu.Unlock()
	return wt.inbox.pop()
}

// LocalID returns the PeerID the server assigned this client.
func (wt *WebSocketTransport) LocalID() PeerID {
	wt.mu.Lock()
	defer wt.mu.Unlock()
	return wt.localID
}

// Peers returns the connected server's PeerID, or nil while disconnected or closed.
func (wt *WebSocketTransport) Peers() []PeerID {
	wt.mu.Lock()
	defer wt.mu.Unlock()
	if wt.state != ConnOpen {
		return nil
	}
	return []PeerID{wt.serverID}
}

// State returns the connection state.
func (wt *WebSocketTransport) State() ConnState {
	wt.mu.Lock()
	defer wt.mu.Unlock()
	return wt.state
}

// Err returns why the client is disconnected: a *RejectError, or ErrDisconnected wrapping the I/O error. It is nil while the connection is open.
func (wt *WebSocketTransport) Err() error {
	wt.mu.Lock()
	defer wt.mu.Unlock()
	return wt.err
}

// Resumed reports whether the last handshake resumed an existing session, keeping the client's ID.
func (wt *WebSocketTransport) Resumed() bool {
	wt.mu.Lock()
	defer wt.mu.Unlock()
	return wt.resumed
}

// relayAdmissions counts the handshakes that admitted the client as a new peer.
func (wt *WebSocketTransport) relayAdmissions() uint64 {
	wt.mu.Lock()
	defer wt.mu.Unlock()
	return wt.admissions
}

// rpcResumes counts the handshakes that resumed an existing session.
func (wt *WebSocketTransport) rpcResumes() uint64 {
	wt.mu.Lock()
	defer wt.mu.Unlock()
	return wt.resumes
}

// Close sends a WebSocket close frame, waits up to a second for the server to answer it, and closes the underlying connection. The server reports PeerLeft at once rather than holding the session for a reconnect.
func (wt *WebSocketTransport) Close() error {
	wt.mu.Lock()
	if wt.state == ConnClosed {
		wt.mu.Unlock()
		return nil
	}
	wt.state = ConnClosed
	conn, readDone := wt.conn, wt.readDone
	wt.conn, wt.br, wt.readDone = nil, nil, nil
	wt.mu.Unlock()
	if conn == nil {
		return nil
	}

	// Break a Send or ping already blocked on a server that does not read, then send the close frame with its own short deadline.
	wt.closing.Store(true)
	_ = conn.SetWriteDeadline(time.Now())
	wt.writeMu.Lock()
	_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
	closeErr := writeWSFrame(conn, wsOpClose, true, nil)
	wt.writeMu.Unlock()
	// Closing the socket right after the close frame can turn the leave into a drop: a server still sending to the client fails its next write, and its writer closes the connection before its reader gets to the close frame. So, as RFC 6455 has a client do, keep reading until the server answers the close frame, which it does only once it took it as a leave, for at most wsCloseFlushTimeout.
	if closeErr == nil {
		wsproto.AwaitCloseReply(readDone, wsCloseFlushTimeout)
	}
	// The read loop closes the connection when the server answers the close frame or drops it, and the ping loop when a ping cannot be written, so either may have closed it already: the connection is closed as Close wants, and net.ErrClosed is no failure to report.
	if err := conn.Close(); err != nil && !errors.Is(err, stdnet.ErrClosed) {
		return err
	}
	return nil
}

// closeWriteConn half-closes the write side of conn so the peer sees FIN after the close frame while the server can still drain incoming frames without provoking a TCP reset. For TLS it sends the close_notify alert first, then half-closes the underlying TCP connection when it supports CloseWrite.
func closeWriteConn(conn stdnet.Conn) error {
	type writeCloser interface {
		CloseWrite() error
	}
	if tc, ok := conn.(*tls.Conn); ok {
		if err := tc.CloseWrite(); err != nil {
			return err
		}
		if wc, ok := tc.NetConn().(writeCloser); ok {
			return wc.CloseWrite()
		}
		return nil
	}
	if wc, ok := conn.(writeCloser); ok {
		return wc.CloseWrite()
	}
	return nil
}

type wsClientConn struct {
	id         PeerID
	conn       stdnet.Conn
	br         *bufio.Reader
	remoteAddr netip.AddrPort
	metrics    *wsLinkMetrics
	writeMu    sync.Mutex
	closing    atomic.Bool // set before the close frame, when a Kick's or Close's flush runs out of time, and by an outbox overflow; see writeWSFrameDeadline
	out        *outbox     // the frames Send queued and writeClientLoop has not written yet
	// readDone is closed when readClientLoop returns (or if it never started); writeClientLoop waits on it after half-closing so incoming frames drain until the client's close frame or EOF arrives.
	readDone chan struct{}
	// writerDone is closed when writeClientLoop returns.
	writerDone chan struct{}
	// writerExited is set under s.mu when writeClientLoop returns (or if it never started), so Kick never registers an already-exited writer in s.flushing.
	writerExited bool
	// writeTimeout bounds each write of a queued frame; admit copies it from the server.
	writeTimeout time.Duration
	// deflate is true when RFC 7692 permessage-deflate was negotiated on this connection.
	deflate bool
	// compression is the server's compression config snapshot captured when this connection upgraded.
	compression CompressionConfig
	// ipTracked reports whether this link is currently counted in WebSocketServer.preAuth.activeByIP (guarded by s.mu).
	ipTracked bool
}

// shutdown ends the connection without waiting for it: the writer flushes the frames already queued, writes a close frame carrying closePayload, half-closes the write side, and waits for the read loop to drain until the client's close frame or EOF arrives before closing the connection. Whatever has not finished by flushBy, because the client reads too slowly or never answers the close frame, is cut off then: any pending write breaks and the connection closes. shutdown never touches the connection on the caller's goroutine, since even closing a TLS connection writes an alert to a client that may not be reading.
func (c *wsClientConn) shutdown(closePayload []byte, flushBy time.Time) {
	if !c.out.finish(closePayload, flushBy) {
		// The writer has already stopped because the connection ended: only closing it is left.
		c.closing.Store(true)
		_ = c.conn.SetWriteDeadline(time.Now())
		go func() { _ = c.conn.Close() }()
		return
	}
	time.AfterFunc(time.Until(flushBy), func() {
		select {
		case <-c.writerDone:
			return
		default:
		}
		// Break the queued frame, close frame, ping or welcome still being written, then close.
		c.closing.Store(true)
		_ = c.conn.SetWriteDeadline(time.Now())
		_ = c.conn.Close()
	})
}

// WebSocketServer accepts RFC 6455 WebSocket clients and exposes them through the standard Transport interface.
//
// Every client runs the connection handshake before its packets reach Recv: Auth.Verify checks its token, the server assigns its ID and tells the client, and NextEvent reports joins, drops, resumes and leaves.
//
// The server pings every client and reports PeerDropped for one that stays silent for Auth.IdleTimeout. Browsers answer pings on their own, so browser clients need no code for it.
//
// Send queues each client's frames in an outbox that a goroutine of the client's own writes out, so a client that reads slowly or not at all never blocks Send or delays the other clients (see OutboxLimits).
type WebSocketServer struct {
	ln             stdnet.Listener
	lnOnce         sync.Once
	lnErr          error // the listener's close error, set once by closeListener
	serverID       PeerID
	origins        []string
	trustedProxies []netip.Prefix
	ka             wsKeepAlive
	preAuth        *preAuthLimiter

	mu           sync.Mutex
	table        *sessionTable
	channels     ChannelConfig
	compression  CompressionConfig
	inbox        packetQueue
	outLimits    OutboxLimits
	writeTimeout time.Duration // wsWriteTimeout; tests shorten it under mu before clients connect
	closed       bool
	flushing     map[*wsClientConn]struct{} // kicked connections still flushing queued frames and close frame
	changed      chan struct{}

	outCounters outboxCounters
}

// WebSocketOptions configures ServeWebSocketWith when serving WebSocket clients on a caller-owned listener.
type WebSocketOptions struct {
	// TLS, when non-nil, wraps the listener with tls.NewListener for wss://.
	TLS *tls.Config
	// AllowedOrigins lists the browser Origins allowed to upgrade; empty allows any, "*" allows all, and an Origin outside the list is refused before the handshake.
	AllowedOrigins []string
}

// ListenWebSocket starts a pure-Go RFC 6455 WebSocket server on addr. serverID is the server's own PeerID (1 when zero); clients get the IDs after it. auth decides who may connect and how long a dropped client keeps its ID.
func ListenWebSocket(addr string, serverID PeerID, auth Auth) (*WebSocketServer, error) {
	return listenWebSocket(addr, serverID, auth, nil, nil, serverKeepAlive(auth))
}

// ServeWebSocket is ListenWebSocket on a listener the caller already opened, such as one inherited from a parent process or from systemd socket activation, so a replacement process can take over a port without a gap in which new players are refused. The server takes ownership of ln: StopAccepting and Close both close it. Wrap ln with tls.NewListener for wss://, or use ServeWebSocketWith to configure TLS and browser Origins while keeping the raw listener for descriptor handoff.
func ServeWebSocket(ln stdnet.Listener, serverID PeerID, auth Auth) (*WebSocketServer, error) {
	return ServeWebSocketWith(ln, serverID, auth, WebSocketOptions{})
}

// ServeWebSocketWith is ServeWebSocket taking optional TLS configuration and a browser Origin allow-list. The server takes ownership of ln: StopAccepting and Close both close it. Passing opt.TLS here lets callers keep the underlying *net.TCPListener for descriptor handoff while serving wss://.
func ServeWebSocketWith(ln stdnet.Listener, serverID PeerID, auth Auth, opt WebSocketOptions) (*WebSocketServer, error) {
	if ln == nil {
		return nil, errors.New("net: websocket listener is nil")
	}
	if err := validateAuth(auth); err != nil {
		return nil, err
	}
	origins, err := normalizeOrigins(opt.AllowedOrigins)
	if err != nil {
		return nil, err
	}
	if opt.TLS != nil {
		ln = tls.NewListener(ln, opt.TLS)
	}
	return newWebSocketServer(ln, serverID, auth, origins, serverKeepAlive(auth)), nil
}

// ListenWebSocketTLS starts the server with TLS, so a browser on an HTTPS page can connect with wss:// without a reverse proxy. auth is as for ListenWebSocket. allowedOrigins lists the browser Origins allowed to upgrade; empty allows any, "*" allows all, and an Origin outside the list is refused before the handshake.
func ListenWebSocketTLS(addr string, serverID PeerID, auth Auth, config *tls.Config, allowedOrigins []string) (*WebSocketServer, error) {
	if config == nil {
		return nil, errors.New("net: websocket TLS needs a tls.Config")
	}
	return listenWebSocket(addr, serverID, auth, config, allowedOrigins, serverKeepAlive(auth))
}

// ListenWebSocketTLSFiles is ListenWebSocketTLS with a certificate and key loaded from PEM files.
func ListenWebSocketTLSFiles(addr string, serverID PeerID, auth Auth, certFile, keyFile string, allowedOrigins []string) (*WebSocketServer, error) {
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, err
	}
	return ListenWebSocketTLS(addr, serverID, auth, &tls.Config{Certificates: []tls.Certificate{cert}}, allowedOrigins)
}

func listenWebSocket(addr string, serverID PeerID, auth Auth, config *tls.Config, allowedOrigins []string, ka wsKeepAlive) (*WebSocketServer, error) {
	if err := validateAuth(auth); err != nil {
		return nil, err
	}
	origins, err := normalizeOrigins(allowedOrigins)
	if err != nil {
		return nil, err
	}
	ln, err := stdnet.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	if config != nil {
		ln = tls.NewListener(ln, config)
	}
	return newWebSocketServer(ln, serverID, auth, origins, ka), nil
}

func newWebSocketServer(ln stdnet.Listener, serverID PeerID, auth Auth, origins []string, ka wsKeepAlive) *WebSocketServer {
	if serverID == 0 {
		serverID = 1
	}
	trustedProxies, _ := parseTrustedProxies(auth.TrustedProxies)
	preAuth := newPreAuthLimiter(auth.PreAuth, auth.Now)
	table := newSessionTable(auth, serverID, false)
	table.onUnlink = func(link any) {
		if c, ok := link.(*wsClientConn); ok && c != nil && c.ipTracked {
			c.ipTracked = false
			preAuth.removeActive(c.remoteAddr.Addr())
		}
	}
	s := &WebSocketServer{
		ln:             ln,
		serverID:       serverID,
		origins:        origins,
		trustedProxies: trustedProxies,
		ka:             ka,
		preAuth:        preAuth,
		table:          table,
		channels:       auth.Channels,
		compression:    auth.Compression,
		writeTimeout:   wsWriteTimeout,
		changed:        make(chan struct{}, 1),
	}
	go s.acceptLoop()
	return s
}

// Ban adds an IP address or CIDR prefix to the server's pre-auth denylist so future handshakes from matching addresses are refused before authentication.
func (s *WebSocketServer) Ban(ipOrCIDR string) error {
	return s.preAuth.ban(ipOrCIDR)
}

// Unban removes a previously banned IP address or CIDR prefix from the server's pre-auth denylist.
func (s *WebSocketServer) Unban(ipOrCIDR string) error {
	return s.preAuth.unban(ipOrCIDR)
}

// IsBanned reports whether addr matches the server's pre-auth denylist.
func (s *WebSocketServer) IsBanned(addr netip.Addr) bool {
	return s.preAuth.isBanned(addr)
}

// SetPreAuthLimits updates the server's pre-auth rate, concurrency, and active-per-IP limits and merges any BannedIPs entries into the denylist.
func (s *WebSocketServer) SetPreAuthLimits(limits PreAuthLimits) error {
	return s.preAuth.setLimits(limits)
}

// PreAuthStats returns the server's pre-auth throttling and ban counters.
func (s *WebSocketServer) PreAuthStats() PreAuthStats {
	return s.preAuth.stats()
}

// SetChannelConfig updates the extra reliable lanes accepted by this server.
func (s *WebSocketServer) SetChannelConfig(cfg ChannelConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.channels = cfg
}

// SetCompression updates the server's RFC 7692 permessage-deflate compression settings for connections upgraded afterwards.
func (s *WebSocketServer) SetCompression(cfg CompressionConfig) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.compression = cfg
	return nil
}

func (s *WebSocketServer) channelConfig() ChannelConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.channels
}

func (s *WebSocketServer) reserveLocalPeer() PeerID {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.table.reserveID()
}

// normalizeOrigins checks every allowed Origin and stores it as scheme://host, so an entry that names more than an Origin is refused at start-up instead of silently denying every upgrade.
func normalizeOrigins(origins []string) ([]string, error) {
	out := make([]string, 0, len(origins))
	for _, raw := range origins {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "*" {
			out = append(out, "*")
			continue
		}
		u, err := url.Parse(trimmed)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return nil, fmt.Errorf("net: websocket origin %q is not a scheme://host Origin", raw)
		}
		if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
			return nil, fmt.Errorf("net: websocket origin %q names more than a scheme://host Origin", raw)
		}
		out = append(out, strings.ToLower(u.Scheme+"://"+u.Host))
	}
	return out, nil
}

// originAllowed reports whether a browser Origin matches the normalized allow-list.
func originAllowed(origins []string, origin string) bool {
	if len(origins) == 0 || strings.TrimSpace(origin) == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return false
	}
	normalized := strings.ToLower(u.Scheme + "://" + u.Host)
	for _, allowed := range origins {
		if allowed == "*" || allowed == normalized {
			return true
		}
	}
	return false
}

// originAllowed reports whether a browser Origin may upgrade.
func (s *WebSocketServer) originAllowed(origin string) bool {
	return originAllowed(s.origins, origin)
}

// Addr returns the listener's network address.
func (s *WebSocketServer) Addr() stdnet.Addr {
	return s.ln.Addr()
}

// StopAccepting closes the listener so no new client connects, while connected clients keep their sessions, Send and Recv work as before, and Close later ends them. Call it in the old process once its replacement accepts on the shared socket, then drain. Calling it again, or Close after it, does not close the listener twice.
func (s *WebSocketServer) StopAccepting() error {
	return s.closeListener()
}

// SetDraining switches the server into draining mode: new handshakes are refused with RejectMaintenance, reason ("draining" when empty), and retryAfter, while already-connected peers keep their sessions and dropped peers may still resume within their grace period. Calling it again updates the reason and retry hint.
func (s *WebSocketServer) SetDraining(reason string, retryAfter time.Duration) {
	s.mu.Lock()
	s.table.setDraining(reason, retryAfter)
	s.mu.Unlock()
}

// closeListener closes the listener once and returns that close's error on every call.
func (s *WebSocketServer) closeListener() error {
	s.lnOnce.Do(func() { s.lnErr = s.ln.Close() })
	return s.lnErr
}

func (s *WebSocketServer) acceptLoop() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		peerIP := addrPortFromNetAddr(conn.RemoteAddr()).Addr()
		if isTrustedProxy(s.trustedProxies, peerIP) {
			if !s.preAuth.tryAcquireSlot() {
				_ = conn.Close()
				continue
			}
			go s.handleConn(conn, true)
			continue
		}
		if s.preAuth.tryBeginHandshake(peerIP) != preAuthAllow {
			_ = conn.Close()
			continue
		}
		go s.handleConn(conn, false)
	}
}

// handshakeReader caps the bytes read from a connection until the HTTP upgrade request is parsed; a negative n means unlimited, as it is once the handshake is done.
type handshakeReader struct {
	r io.Reader
	n int64
}

var errHandshakeTooLarge = errors.New("net: websocket handshake request too large")

func (h *handshakeReader) Read(p []byte) (int, error) {
	if h.n < 0 {
		return h.r.Read(p)
	}
	if h.n == 0 {
		return 0, errHandshakeTooLarge
	}
	if int64(len(p)) > h.n {
		p = p[:h.n]
	}
	n, err := h.r.Read(p)
	h.n -= int64(n)
	return n, err
}

func (h *handshakeReader) unlimited() { h.n = -1 }

func (s *WebSocketServer) handleConn(conn stdnet.Conn, checkResolvedIP bool) {
	slotHeld := true
	releaseSlot := func() {
		if slotHeld {
			slotHeld = false
			s.preAuth.releaseSlot()
		}
	}
	defer releaseSlot()

	// Bound the upgrade and the connection handshake so a client that connects and sends nothing cannot occupy a goroutine and socket forever, and cap the upgrade request's headers so it cannot stream an unbounded request into http.ReadRequest, which enforces no limit of its own.
	_ = conn.SetDeadline(time.Now().Add(wsHandshakeTimeout))
	ir := &wsIdleReader{conn: conn}
	hr := &handshakeReader{r: ir, n: maxWSHandshakeSize}
	br := bufio.NewReader(hr)
	req, err := http.ReadRequest(br)
	if err != nil {
		_ = conn.Close()
		return
	}
	hr.unlimited()
	remoteAddr := resolveForwardedAddr(addrPortFromNetAddr(conn.RemoteAddr()), s.trustedProxies, req.Header.Values("Forwarded"), req.Header.Values("X-Forwarded-For"))
	if checkResolvedIP {
		switch s.preAuth.checkResolvedClient(remoteAddr.Addr()) {
		case preAuthAllow:
		case preAuthBanned:
			_, _ = io.WriteString(conn, "HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\n\r\n")
			_ = conn.Close()
			return
		default:
			_, _ = io.WriteString(conn, "HTTP/1.1 429 Too Many Requests\r\nContent-Length: 0\r\n\r\n")
			_ = conn.Close()
			return
		}
	}
	if !s.originAllowed(req.Header.Get("Origin")) {
		_, _ = io.WriteString(conn, "HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\n\r\n")
		_ = conn.Close()
		return
	}
	secKey := strings.TrimSpace(req.Header.Get("Sec-WebSocket-Key"))
	if secKey == "" || !strings.EqualFold(strings.TrimSpace(req.Header.Get("Upgrade")), "websocket") {
		_, _ = io.WriteString(conn, "HTTP/1.1 400 Bad Request\r\nContent-Length: 0\r\n\r\n")
		_ = conn.Close()
		return
	}
	s.mu.Lock()
	compCfg := s.compression
	s.mu.Unlock()
	var extResp string
	var deflate bool
	if compCfg.Enabled {
		extResp, deflate = negotiateServerWSDeflate(req.Header.Values("Sec-WebSocket-Extensions"))
	}
	resp := "HTTP/1.1 101 Switching Protocols\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + wsAcceptKey(secKey) + "\r\n"
	if deflate {
		resp += "Sec-WebSocket-Extensions: " + extResp + "\r\n"
	}
	resp += "\r\n"
	if _, err := io.WriteString(conn, resp); err != nil {
		_ = conn.Close()
		return
	}

	fin, rsv, op, payload, _, err := readWSFrameLimitRSV(br, wsMaxHelloFrame)
	if err != nil || !fin || op != wsOpBinary || (rsv&(wsRSV2|wsRSV3)) != 0 || ((rsv&wsRSV1) != 0 && !deflate) {
		_ = conn.Close()
		return
	}
	if (rsv & wsRSV1) != 0 {
		payload, err = decompressWSMessage(payload, wsMaxHelloFrame)
		if err != nil {
			s.mu.Lock()
			s.inbox.refuseDecompression()
			s.mu.Unlock()
			_ = conn.Close()
			return
		}
	}
	h, err := decodeHello(payload)
	if err != nil {
		if errors.Is(err, errHandshakeVersion) {
			_ = writeWSFrame(conn, wsOpBinary, false, encodeRejectV1(h.nonce, hsReasonVersion, 0))
		}
		_ = writeWSFrame(conn, wsOpClose, false, nil)
		_ = conn.Close()
		return
	}

	client := &wsClientConn{conn: conn, br: br, remoteAddr: remoteAddr, metrics: &wsLinkMetrics{}, out: newOutbox(&s.outCounters), readDone: make(chan struct{}), writerDone: make(chan struct{}), deflate: deflate, compression: compCfg}
	defer client.out.close()
	// Hold the client's write lock until the welcome is out, so no close frame from Kick or Close overtakes it once the session is visible. Send only queues frames, and the writer that writes them starts after the welcome.
	client.writeMu.Lock()
	reply, ok := s.admit(h, client)
	if reply != nil {
		err = writeWSFrame(conn, wsOpBinary, false, reply)
	}
	if !ok {
		_ = writeWSFrame(conn, wsOpClose, false, nil)
		client.writeMu.Unlock()
		_ = conn.Close()
		return
	}
	client.writeMu.Unlock()
	releaseSlot()
	if err != nil {
		s.mu.Lock()
		client.writerExited = true
		delete(s.flushing, client)
		s.mu.Unlock()
		close(client.writerDone)
		s.clientGone(client, false)
		close(client.readDone)
		return
	}
	_ = conn.SetDeadline(time.Time{})
	// A client that sends nothing, not even the pong to the server's pings, for the idle timeout is gone: its network vanished without closing the TCP connection.
	ir.idle = s.ka.idle
	stop := make(chan struct{})
	defer close(stop)
	go wsPingLoop(conn, &client.writeMu, &client.closing, false, s.ka.ping, client.metrics, stop)
	go s.writeClientLoop(client)
	s.readClientLoop(client)
}

// writeClientLoop writes the frames Send queued for a client until its outbox closes, which happens when the connection ends. A write that fails or times out may have left part of a frame on the wire, so it closes the connection instead of writing the next frame after it: the read loop then reports the drop, and no later frame reaches the client misframed. After Kick or Close (see shutdown) it writes the frames still queued, writes the close frame, half-closes the write side, waits until the read loop finishes draining the peer's close frame or EOF (bounded by flushBy), and then closes the connection.
func (s *WebSocketServer) writeClientLoop(c *wsClientConn) {
	defer func() {
		s.mu.Lock()
		c.writerExited = true
		delete(s.flushing, c)
		s.mu.Unlock()
		close(c.writerDone)
	}()
	for {
		item, ok := c.out.next()
		if !ok {
			return
		}
		if item.final {
			var closeErr error
			c.writeMu.Lock()
			// Setting closing stops the ping loop and tells readClientLoop to discard non-close frames, so no frame follows the close frame; it is already set when the flush ran out of time.
			if !c.closing.Swap(true) {
				_ = c.conn.SetWriteDeadline(item.flushBy)
				closeErr = writeWSFrame(c.conn, wsOpClose, false, item.data)
				if closeErr == nil {
					closeErr = closeWriteConn(c.conn)
				}
			} else {
				closeErr = ErrClosed
			}
			c.writeMu.Unlock()
			// Follow RFC 6455 §7.1.1: keep draining incoming frames via readClientLoop until the client's close frame or EOF arrives (bounded by flushBy) before closing the socket, so unread client frames do not trigger a TCP RST that discards our close frame on Windows.
			if closeErr == nil {
				if remaining := time.Until(item.flushBy); remaining > 0 {
					wsproto.AwaitCloseReply(c.readDone, remaining)
				}
			}
			_ = c.conn.Close()
			return
		}
		deadline := time.Now().Add(c.writeTimeout)
		if !item.flushBy.IsZero() && item.flushBy.Before(deadline) {
			deadline = item.flushBy
		}
		data := item.data
		var rsv byte
		if c.deflate {
			if comp, ok := compressWSMessage(c.compression, data); ok {
				data = comp
				rsv = wsRSV1
			}
		}
		c.writeMu.Lock()
		err := writeWSFrameByRSV(c.conn, &c.closing, deadline, rsv, wsOpBinary, false, data)
		c.writeMu.Unlock()
		if err != nil {
			c.out.close()
			_ = c.conn.Close()
			return
		}
		c.metrics.recordSent(len(item.data))
	}
}

// admit runs the session side of the handshake and returns the reply for the client, and whether the client is now connected.
func (s *WebSocketServer) admit(h hello, c *wsClientConn) ([]byte, bool) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, false
	}
	now := s.table.now()
	s.table.expire(now)
	if cand := s.table.peekResume(h); cand != nil {
		old, _ := cand.link.(*wsClientConn)
		sameIP := old != nil && old.ipTracked && canonicalPreAuthIP(old.remoteAddr.Addr()) == canonicalPreAuthIP(c.remoteAddr.Addr())
		if !sameIP && !s.preAuth.canAdmitActive(c.remoteAddr.Addr()) {
			s.mu.Unlock()
			return encodeReject(h.nonce, RejectServerFull, reasonTooManyConns, 0, 0), false
		}
		sess := s.table.resume(h, now)
		if old != nil && old.ipTracked {
			old.ipTracked = false
			if !sameIP {
				s.preAuth.removeActive(old.remoteAddr.Addr())
			}
		}
		if !sameIP {
			s.preAuth.addActive(c.remoteAddr.Addr())
		}
		c.ipTracked = true
		sess.link = c
		c.id = sess.id
		c.writeTimeout = s.writeTimeout
		reply := encodeWelcome(s.table.welcomeFor(sess, h.nonce, true))
		s.mu.Unlock()
		if old != nil {
			// A half-open connection the server had not noticed yet; its read loop sees it is no longer the session's link and reports nothing.
			_ = old.conn.Close()
		}
		s.notify()
		return reply, true
	}
	if draining, reason, retryAfter := s.table.drainingState(); draining {
		s.mu.Unlock()
		return encodeReject(h.nonce, RejectMaintenance, reason, retryAfter, 0), false
	}
	id, ok := s.table.reserve()
	s.mu.Unlock()
	if !ok {
		return encodeReject(h.nonce, RejectServerFull, reasonServerFull, 0, 0), false
	}

	account, code, reason, retryAfter, ok := s.table.verify(id, h, c.remoteAddr)

	s.mu.Lock()
	if !ok || s.closed || s.table.draining {
		s.table.release(id)
		draining, drainReason, drainRetry := s.table.drainingState()
		closed := s.closed
		s.mu.Unlock()
		if !ok {
			return encodeReject(h.nonce, code, reason, retryAfter, 0), false
		}
		if closed {
			return encodeReject(h.nonce, code, "server closed", retryAfter, 0), false
		}
		if draining {
			return encodeReject(h.nonce, RejectMaintenance, drainReason, drainRetry, 0), false
		}
		return encodeReject(h.nonce, code, reason, retryAfter, 0), false
	}
	replacingSameIP := false
	if account != "" && s.table.auth.DuplicateLogin == ReplaceOld {
		if existing := s.table.byAccount[account]; existing != nil {
			if old, ok := existing.link.(*wsClientConn); ok && old != nil && old.ipTracked &&
				canonicalPreAuthIP(old.remoteAddr.Addr()) == canonicalPreAuthIP(c.remoteAddr.Addr()) {
				replacingSameIP = true
			}
		}
	}
	if !replacingSameIP && !s.preAuth.canAdmitActive(c.remoteAddr.Addr()) {
		s.table.release(id)
		s.mu.Unlock()
		return encodeReject(h.nonce, RejectServerFull, reasonTooManyConns, 0, 0), false
	}
	sess, _, replacedLink, ok := s.table.commit(id, account, s.table.now())
	if !ok {
		s.mu.Unlock()
		return encodeReject(h.nonce, RejectAlreadySignedIn, reasonAlreadySignedIn, 0, 0), false
	}
	s.preAuth.addActive(c.remoteAddr.Addr())
	c.ipTracked = true
	sess.link = c
	c.id = id
	c.writeTimeout = s.writeTimeout
	reply := encodeWelcome(s.table.welcomeFor(sess, h.nonce, false))
	s.mu.Unlock()
	if old, ok := replacedLink.(*wsClientConn); ok && old != nil {
		old.shutdown(wsClosePayload(wsCloseKicked, reasonReplaced), time.Now().Add(wsCloseFlushTimeout))
	}
	s.notify()
	return reply, true
}

// endSession takes a client off its session: a goodbye is a leave, and anything else is a drop that keeps the session for the grace period. A connection that is no longer its session's link, because endSession already ran or a resume or kick replaced it, reports nothing.
func (s *WebSocketServer) endSession(c *wsClientConn, goodbye bool) {
	s.mu.Lock()
	if !s.closed {
		if sess := s.table.sessions[c.id]; sess != nil && sess.link == c {
			if goodbye {
				s.table.leave(sess)
			} else {
				s.table.drop(sess, s.table.now())
			}
		}
	}
	s.mu.Unlock()
	s.notify()
}

// clientGone ends a client's session, unless it has ended already, and its connection.
func (s *WebSocketServer) clientGone(c *wsClientConn, goodbye bool) {
	s.endSession(c, goodbye)
	_ = c.conn.Close()
}

func (s *WebSocketServer) readClientLoop(c *wsClientConn) {
	goodbye := false
	defer func() {
		s.clientGone(c, goodbye)
		close(c.readDone)
	}()

	var fragBuf []byte
	var fragOp byte
	var fragCompressed bool
	inFrag := false
	maxInflated := c.compression.effectiveMaxInflated(maxWSMessageSize)

	for {
		fin, rsv, op, payload, _, err := readWSFrameRSV(c.br)
		if err != nil {
			return
		}
		if c.closing.Load() {
			// The server already sent its close frame and half-closed; drain and discard incoming frames until the peer's close frame or EOF arrives.
			if op == wsOpClose {
				return
			}
			continue
		}
		if (rsv&(wsRSV2|wsRSV3)) != 0 || ((rsv&wsRSV1) != 0 && (!c.deflate || (op != wsOpBinary && op != wsOpText))) {
			return
		}
		switch op {
		case wsOpPing:
			c.writeMu.Lock()
			err := writeWSFrameDeadline(c.conn, &c.closing, wsOpPong, false, payload)
			c.writeMu.Unlock()
			if err != nil {
				if errors.Is(err, ErrClosed) {
					continue // closing started while waiting for writeMu; keep draining until the peer's close frame or EOF
				}
				return // a pong that failed or timed out may have left part of a frame on the wire, so end the connection
			}
		case wsOpPong:
			c.metrics.handlePong(payload, time.Now())
		case wsOpClose:
			// A browser cannot drop its socket without a close frame, so a client that closes to reconnect says so with its close code.
			goodbye = wsCloseCode(payload) != wsCloseReconnect
			// End the session before answering: the client takes the answer as done and may dial again at once, and must not be refused for the seat, the account or the MaxActivePerIP slot it has just given up.
			s.endSession(c, goodbye)
			// Kick and Close no longer see this connection, so cut it off here as they would when the client does not read its answer.
			cut := time.AfterFunc(wsCloseFlushTimeout, func() {
				c.closing.Store(true)
				_ = c.conn.SetWriteDeadline(time.Now())
				_ = c.conn.Close()
			})
			c.writeMu.Lock()
			_ = writeWSFrameDeadline(c.conn, &c.closing, wsOpClose, false, nil)
			c.writeMu.Unlock()
			cut.Stop()
			return
		case wsOpBinary, wsOpText:
			if inFrag {
				return
			}
			if !fin {
				fragOp = op
				fragCompressed = (rsv & wsRSV1) != 0
				fragBuf = append(fragBuf[:0], payload...)
				inFrag = true
				continue
			}
			if op == wsOpBinary {
				if (rsv & wsRSV1) != 0 {
					inflated, decErr := decompressWSMessage(payload, maxInflated)
					if decErr != nil {
						s.mu.Lock()
						s.inbox.refuseDecompression()
						s.mu.Unlock()
						goodbye = true
						return
					}
					payload = inflated
				}
				if !s.deliverFromClient(c, payload) {
					goodbye = true // past its reliable inbox cap: end the session so its reliable stream never resumes with a gap
					return
				}
			}
		case wsOpContinuation:
			if !inFrag {
				continue
			}
			if len(fragBuf)+len(payload) > maxWSMessageSize {
				return
			}
			fragBuf = append(fragBuf, payload...)
			if fin {
				if fragOp == wsOpBinary {
					var msg []byte
					if fragCompressed {
						inflated, decErr := decompressWSMessage(fragBuf, maxInflated)
						if decErr != nil {
							s.mu.Lock()
							s.inbox.refuseDecompression()
							s.mu.Unlock()
							goodbye = true
							return
						}
						msg = inflated
					} else {
						msg = make([]byte, len(fragBuf))
						copy(msg, fragBuf)
					}
					if !s.deliverFromClient(c, msg) {
						goodbye = true
						return
					}
				}
				fragBuf = fragBuf[:0]
				fragCompressed = false
				inFrag = false
			}
		}
	}
}

// wsClosePayload builds a close frame's payload: the status code followed by the reason, truncated so the payload fits a control frame.
func wsClosePayload(code uint16, reason string) []byte {
	reason = truncateReason(reason, wsMaxControlPayload-2)
	payload := make([]byte, 2+len(reason))
	binary.BigEndian.PutUint16(payload, code)
	copy(payload[2:], reason)
	return payload
}

// wsCloseCode returns the status code of a close frame's payload, or 0 when it has none.
func wsCloseCode(payload []byte) uint16 {
	if len(payload) < 2 {
		return 0
	}
	return binary.BigEndian.Uint16(payload)
}

// deliverFromClient queues one of a client's frames. It returns false when the client is past its reliable inbox cap (InboxLimits.Reliable), and the caller then ends the client's session.
func (s *WebSocketServer) deliverFromClient(c *wsClientConn, frame []byte) bool {
	if len(frame) > 0 && (Channel(frame[0]) == wsAppPingChannel || Channel(frame[0]) == wsAppPongChannel) {
		if ch, seq, tok, ok := decodeAppPingFrame(frame); ok && ch == wsAppPingChannel {
			pong := encodeAppPingFrame(wsAppPongChannel, seq, tok)
			c.writeMu.Lock()
			err := writeWSFrameDeadline(c.conn, &c.closing, wsOpBinary, false, pong)
			c.writeMu.Unlock()
			if err != nil && !errors.Is(err, ErrClosed) {
				_ = c.conn.Close() // a pong write that failed or timed out may have left part of a frame on the wire
			}
		}
		return true
	}
	ch, seq, payload, err := decodeWireFrame(frame)
	if err != nil {
		return true
	}
	cp := make([]byte, len(payload))
	copy(cp, payload)
	ok := true
	s.mu.Lock()
	if sess := s.table.sessions[c.id]; !s.closed && sess != nil && sess.link == c && s.channels.allowsChannel(ch) {
		c.metrics.recordRecv(len(frame))
		ok = s.inbox.admit(Packet{
			From:    c.id,
			Channel: ch,
			Payload: cp,
			Seq:     seq,
		})
	}
	s.mu.Unlock()
	s.notify()
	return ok
}

// notify wakes a waiter on changed without blocking.
func (s *WebSocketServer) notify() {
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

// Send queues payload for a connected client (or all clients when to == PeerBroadcast) and returns without waiting for the connection: each client's own goroutine writes its frames in order (see OutboxLimits). It returns ErrDisconnected for a client inside its grace period or whose session a full outbox has just ended, ErrUnknownPeer for an ID with no session, and ErrPayloadTooLarge for a payload that does not fit a WebSocket message. A write that later fails or times out is not returned by any Send: NextEvent reports it as PeerDropped.
func (s *WebSocketServer) Send(to PeerID, ch Channel, payload []byte) error {
	if wireHeaderSize+len(payload) > maxWSMessageSize {
		return ErrPayloadTooLarge
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	if !s.channels.allowsChannel(ch) {
		s.mu.Unlock()
		return ErrInvalidPacket
	}
	var targets []*wsClientConn
	if to == PeerBroadcast {
		for _, id := range s.table.connectedIDs() {
			targets = append(targets, s.table.sessions[id].link.(*wsClientConn))
		}
	} else {
		if err := s.table.sendable(to); err != nil {
			s.mu.Unlock()
			return err
		}
		targets = []*wsClientConn{s.table.sessions[to].link.(*wsClientConn)}
	}
	limits := s.outLimits
	s.mu.Unlock()

	var firstErr error
	for _, c := range targets {
		var err error
		switch c.out.push(ch, payload, limits, encodeWireFrame) {
		case pushOverflow:
			s.endOverflowed(c)
			err = ErrDisconnected
		case pushClosed:
			err = ErrDisconnected
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// endOverflowed ends the session of a client whose reliable frame did not fit its outbox, as if it had left, so its reliable stream never resumes with a gap. It does not wait on the connection: it breaks a write in progress and closes the connection on a goroutine of its own, because closing a TLS connection writes an alert to a client that may not be reading.
func (s *WebSocketServer) endOverflowed(c *wsClientConn) {
	s.mu.Lock()
	if sess := s.table.sessions[c.id]; !s.closed && sess != nil && sess.link == c {
		s.table.leaveReason(sess, reasonOutboxFull)
		s.outCounters.overflows.Add(1)
	}
	s.mu.Unlock()
	c.out.close()
	c.closing.Store(true)
	_ = c.conn.SetWriteDeadline(time.Now())
	go func() { _ = c.conn.Close() }()
	s.notify()
}

// Kick ends peer's session now: a connected client receives the frames already sent to it, then a close frame with the wsCloseKicked code and the reason, and the session's resume secret is gone, so the client's Reconnect cannot resume it and joins as a new peer only if Auth.Verify accepts its token again. NextEvent reports PeerLeft with the reason. It returns ErrUnknownPeer for an ID with no session (including a handshake still in Verify) and ErrClosed once the server is closed. Kick does not wait for the connection: the client's own goroutine writes the queued frames and the close frame, and whatever a client that reads too slowly has not taken within a second is cut off with the connection.
func (s *WebSocketServer) Kick(peer PeerID, reason string) error {
	reason = truncateReason(reason, hsMaxReason)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	sess := s.table.sessions[peer]
	if sess == nil || sess.pending {
		s.mu.Unlock()
		return ErrUnknownPeer
	}
	link, _ := sess.link.(*wsClientConn)
	if link != nil && !link.writerExited {
		if s.flushing == nil {
			s.flushing = make(map[*wsClientConn]struct{})
		}
		s.flushing[link] = struct{}{}
	}
	s.table.leaveReason(sess, reason)
	s.mu.Unlock()
	s.notify()
	if link == nil {
		// The peer was inside its grace period: nothing to notify it on; it learns the kick as a new handshake when it reconnects.
		return nil
	}
	link.shutdown(wsClosePayload(wsCloseKicked, reason), time.Now().Add(wsCloseFlushTimeout))
	return nil
}

// ExtendGrace gives peer's session a grace period of at least d from its drop, clamped to Auth.MaxGracePeriod when that is nonzero. A game calls it to keep one peer's seat longer than Auth.GracePeriod, for example a ranked match that allows a dropped player more time to come back. Called while the peer is connected, it sets the window for its next drop; called inside its grace period, it extends the current one. It never shortens a window, and a non-positive d does nothing. ExtendGrace returns ErrUnknownPeer for an ID with no session (including a handshake still in Verify) and ErrClosed once the server is closed.
func (s *WebSocketServer) ExtendGrace(peer PeerID, d time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	return s.table.extendGrace(peer, d)
}

// SetInboxLimits bounds the packets the server keeps until Recv takes them (see InboxLimits). A client whose queued reliable packets would pass InboxLimits.Reliable has its session ended, as if it had left.
func (s *WebSocketServer) SetInboxLimits(l InboxLimits) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inbox.setLimits(l)
}

// InboxStats reports what the server's inbox holds and what its limits dropped or warned about.
func (s *WebSocketServer) InboxStats() InboxStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inbox.stats()
}

// LinkStats reports the per-peer RTT, RTT variance, and byte/packet counters for a connected client.
func (s *WebSocketServer) LinkStats(peer PeerID) (LinkStats, bool) {
	s.mu.Lock()
	var metrics *wsLinkMetrics
	if !s.closed {
		if sess := s.table.sessions[peer]; sess != nil && sess.connected {
			if c, ok := sess.link.(*wsClientConn); ok {
				metrics = c.metrics
			}
		}
	}
	s.mu.Unlock()
	if metrics == nil {
		return LinkStats{}, false
	}
	return metrics.snapshot(), true
}

// RemoteAddr returns the canonical remote address and port of a connected client, or (netip.AddrPort{}, false) when peer is unknown, inside its grace period, still in Verify, or after Close.
// When Auth.TrustedProxies matches the immediate TCP peer and the WebSocket upgrade request carried a valid Forwarded or X-Forwarded-For header, RemoteAddr returns the resolved forwarded client address (with port 0 if the header omits a port).
func (s *WebSocketServer) RemoteAddr(peer PeerID) (netip.AddrPort, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return netip.AddrPort{}, false
	}
	s.table.expire(s.table.now())
	sess := s.table.sessions[peer]
	if sess == nil || !sess.connected {
		return netip.AddrPort{}, false
	}
	c, ok := sess.link.(*wsClientConn)
	if !ok || !c.remoteAddr.IsValid() {
		return netip.AddrPort{}, false
	}
	return c.remoteAddr, true
}

// SetOutboxLimits bounds the frames the server holds for each client before they are written (see OutboxLimits).
func (s *WebSocketServer) SetOutboxLimits(l OutboxLimits) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.outLimits = l
}

// OutboxStats reports what the connected clients' outboxes hold and what their limits dropped.
func (s *WebSocketServer) OutboxStats() OutboxStats {
	s.mu.Lock()
	var st OutboxStats
	for _, sess := range s.table.sessions {
		if c, ok := sess.link.(*wsClientConn); ok {
			frames, bytes := c.out.stats()
			st.Frames += frames
			st.Bytes += bytes
		}
	}
	s.mu.Unlock()
	st.UnreliableDropped = s.outCounters.dropped.Load()
	st.Overflows = s.outCounters.overflows.Load()
	return st
}

// Recv pops the next received packet from any connected client without blocking.
func (s *WebSocketServer) Recv() (Packet, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inbox.pop()
}

// NextEvent pops the next join, drop, resume or leave without blocking, after ending the sessions whose grace period has passed.
func (s *WebSocketServer) NextEvent() (PeerEvent, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.table.expire(s.table.now())
	return s.table.popEvent()
}

// LocalID returns the server's PeerID.
func (s *WebSocketServer) LocalID() PeerID {
	return s.serverID
}

// Peers returns the sorted list of currently connected client PeerIDs. Clients inside their grace period are left out.
func (s *WebSocketServer) Peers() []PeerID {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.table.expire(s.table.now())
	return s.table.connectedIDs()
}

// Account returns the account Auth.Identify bound to peer's live or grace-period session. It returns ("", false) for anonymous peers, unknown peers, handshakes still in Identify, or after Close.
func (s *WebSocketServer) Account(peer PeerID) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return "", false
	}
	s.table.expire(s.table.now())
	return s.table.accountOf(peer)
}

// PeerByAccount returns the PeerID of the live or grace-period session bound to account by Auth.Identify. It returns (0, false) for an empty account, an account with no session, or after Close.
func (s *WebSocketServer) PeerByAccount(account string) (PeerID, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, false
	}
	s.table.expire(s.table.now())
	return s.table.peerByAccount(account)
}

// Close stops accepting new clients and closes all active client connections. Each client receives the frames already sent to it and then a close frame, all clients at once; Close waits at most a second for them and cuts off the connections of clients that read too slowly to take theirs by then.
func (s *WebSocketServer) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	var clients []*wsClientConn
	for _, sess := range s.table.sessions {
		if c, ok := sess.link.(*wsClientConn); ok {
			clients = append(clients, c)
		}
	}
	var flushing []*wsClientConn
	for c := range s.flushing {
		flushing = append(flushing, c)
	}
	s.flushing = nil
	s.mu.Unlock()

	// Every client's writer flushes what Send queued and then the close frame, all at once; Close waits for them (and any recently kicked clients still flushing their kick close frame) for at most wsCloseFlushTimeout, when shutdown cuts off the clients that have not taken theirs.
	flushBy := time.Now().Add(wsCloseFlushTimeout)
	for _, c := range clients {
		c.shutdown(nil, flushBy)
	}
	timer := time.NewTimer(time.Until(flushBy))
	defer timer.Stop()
wait:
	for _, group := range [][]*wsClientConn{clients, flushing} {
		for _, c := range group {
			select {
			case <-c.writerDone:
			case <-timer.C:
				break wait
			}
		}
	}
	return s.closeListener()
}

// relayWake lets a Relay serving this server wait for packets and events instead of polling.
func (s *WebSocketServer) relayWake() <-chan struct{} {
	return s.changed
}

var _ AddrReporter = (*WebSocketServer)(nil)
