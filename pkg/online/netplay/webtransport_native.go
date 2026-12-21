//go:build !js

package netplay

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	stdnet "net"
	"net/http"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
	"github.com/quic-go/quic-go/quicvarint"
	"github.com/quic-go/webtransport-go"
)

// WebTransportSupported reports whether WebTransport is available in the current runtime. On native targets it always returns true.
func WebTransportSupported() bool {
	return true
}

func readWTStreamFrame(r io.Reader, limit uint32) ([]byte, error) {
	var hdr [wtStreamHeaderSize]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n > limit {
		return nil, ErrPayloadTooLarge
	}
	return readWTPayload(r, uint64(n))
}

// readWTPayload reads exactly n bytes without eagerly allocating past wsEagerAllocCap so a peer announcing a large stream frame cannot reserve memory it has not sent.
func readWTPayload(r io.Reader, n uint64) ([]byte, error) {
	if n <= wsEagerAllocCap {
		buf := make([]byte, n)
		_, err := io.ReadFull(r, buf)
		return buf, err
	}
	var buf bytes.Buffer
	buf.Grow(wsEagerAllocCap)
	if _, err := io.CopyN(&buf, r, int64(n)); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeWTStreamFrame(str *webtransport.Stream, closing *atomic.Bool, payload []byte) error {
	frame, err := encodeStreamFrame(payload)
	if err != nil {
		return err
	}
	_ = str.SetWriteDeadline(time.Now().Add(wtWriteTimeout))
	if closing.Load() {
		_ = str.SetWriteDeadline(time.Now())
		return ErrClosed
	}
	_, err = str.Write(frame)
	_ = str.SetWriteDeadline(time.Time{})
	return err
}

func wrapDatagramErr(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[*quic.DatagramTooLargeError](err); ok {
		return fmt.Errorf("%w: %w", ErrPayloadTooLarge, err)
	}
	return err
}

func buildClientTLSConfig(serverName string, hashes [][]byte) *tls.Config {
	tlsCfg := &tls.Config{
		ServerName: serverName,
		NextProtos: []string{http3.NextProtoH3},
		MinVersion: tls.VersionTLS13,
	}
	if len(hashes) > 0 {
		configurePinnedCertificateVerification(tlsCfg, hashes)
	}
	return tlsCfg
}

// configurePinnedCertificateVerification replaces system CA chain checks with constant-time SHA-256 leaf certificate pinning, matching the W3C WebTransport serverCertificateHashes mechanism. Go's crypto/tls requires InsecureSkipVerify when custom verification replaces CA checks; TLS 1.3 still verifies the server's CertificateVerify signature over the leaf certificate before invoking VerifyPeerCertificate.
func configurePinnedCertificateVerification(tlsCfg *tls.Config, hashes [][]byte) {
	tlsCfg.InsecureSkipVerify = true
	tlsCfg.VerifyPeerCertificate = func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
		if len(rawCerts) == 0 {
			return errors.New("net: webtransport server presented no certificate")
		}
		sum := sha256.Sum256(rawCerts[0])
		for _, want := range hashes {
			if subtle.ConstantTimeCompare(sum[:], want) == 1 {
				return nil
			}
		}
		return errors.New("net: webtransport server certificate hash mismatch")
	}
}

type wtDialConfig struct {
	dialAddr func(ctx context.Context, addr string, tlsCfg *tls.Config, cfg *quic.Config) (*quic.Conn, error)
	headers  http.Header
	idle     time.Duration
	ping     time.Duration
}

// WebTransportTransport is a client-side WebTransport Transport over HTTP/3 and QUIC.
//
// ChannelReliableOrdered packets travel over one bidirectional QUIC stream with 4-byte length-prefixed frames; ChannelUnreliable packets travel as independent QUIC datagrams so a lost packet never blocks newer unreliable updates.
//
// The first message each way on the bidirectional stream is the connection handshake: the client presents its token and the server answers with the ID it assigned, or a reason for refusing. A dropped client keeps its session on the server for Auth.GracePeriod, and Reconnect resumes it with the same ID.
type WebTransportTransport struct {
	rawURL        string
	serverName    string
	token         []byte
	clientVersion string
	hashes        [][]byte
	dialCfg       wtDialConfig

	dialMu   sync.Mutex // serializes Reconnect
	writeMu  sync.Mutex // serializes reliable stream writes
	closing  atomic.Bool
	relSeq   map[Channel]uint32
	unrelSeq atomic.Uint32
	seqSeq   atomic.Uint32

	mu       sync.Mutex
	tr       *webtransport.Transport
	sess     *webtransport.Session
	stream   *webtransport.Stream
	metrics  *wsLinkMetrics
	localID  PeerID
	serverID PeerID
	channels ChannelConfig
	seqHigh  uint32
	state    ConnState
	err      error
	resume   resumeState
	resumed  bool
	inbox    packetQueue
	changed  chan struct{}

	// admissions counts handshakes that admitted the client as a new peer rather than resuming, so a RelayTransport can tell its relay session was lost even when the new ID equals the old one.
	admissions uint64
	// resumes counts handshakes that resumed an existing session, so a Router can resend pending RPC requests even when Reconnect finishes between Poll ticks.
	resumes uint64
}

// DialWebTransport opens a WebTransport session to rawURL (https://), presents token in the connection handshake on the reliable stream, and returns a Transport ready for non-blocking Send/Recv once the server accepts it. The server assigns the client's ID, which LocalID reports. A refusal returns a *RejectError that matches ErrRejected.
//
// When opts.ServerCertificateHashes is non-empty, certificate verification matches the server's leaf certificate SHA-256 digest against the provided hashes instead of system root CAs.
func DialWebTransport(rawURL string, token []byte, opts WebTransportOptions) (*WebTransportTransport, error) {
	return dialWebTransport(rawURL, DialOptions{Token: token}, opts, wtDialConfig{idle: wtClientIdle, ping: wtClientPing})
}

// DialWebTransportWith is DialWebTransport taking the client's options, so it can report its build string and resume a session with a resume token.
func DialWebTransportWith(rawURL string, o DialOptions, opts WebTransportOptions) (*WebTransportTransport, error) {
	return dialWebTransport(rawURL, o, opts, wtDialConfig{idle: wtClientIdle, ping: wtClientPing})
}

func dialWebTransport(rawURL string, o DialOptions, opts WebTransportOptions, cfg wtDialConfig) (*WebTransportTransport, error) {
	if len(o.Token) > MaxTokenSize {
		return nil, ErrTokenTooLarge
	}
	u, err := validateWebTransportURL(rawURL)
	if err != nil {
		return nil, err
	}
	hashes, err := validateCertificateHashes(opts.ServerCertificateHashes)
	if err != nil {
		return nil, err
	}
	if cfg.idle <= 0 {
		cfg.idle = wtClientIdle
	}
	if cfg.ping <= 0 {
		cfg.ping = wtClientPing
	}
	var res resumeState
	if o.Resume != "" {
		r, err := decodeResumeToken(o.Resume)
		if err != nil {
			return nil, err
		}
		res = r
	}
	wt := &WebTransportTransport{
		rawURL:        rawURL,
		serverName:    u.Hostname(),
		token:         slices.Clone(o.Token),
		clientVersion: o.ClientVersion,
		hashes:        hashes,
		dialCfg:       cfg,
		channels:      o.Channels,
		changed:       make(chan struct{}, 1),
		resume:        res,
	}
	if err := wt.connect(); err != nil {
		return nil, err
	}
	return wt, nil
}

// SetChannelConfig updates the extra reliable lanes accepted by this transport.
func (wt *WebTransportTransport) SetChannelConfig(cfg ChannelConfig) {
	wt.mu.Lock()
	defer wt.mu.Unlock()
	wt.channels = cfg
}

// DialWebTransportWithFallback dials rawURL over WebTransport and falls back to DialWebSocket(wsURL, token) when WebTransport cannot connect. Handshake rejections (ErrRejected) and ErrTokenTooLarge are returned directly without falling back.
func DialWebTransportWithFallback(wtURL, wsURL string, token []byte, opts WebTransportOptions) (Transport, error) {
	wt, err := DialWebTransport(wtURL, token, opts)
	if err == nil {
		return wt, nil
	}
	if errors.Is(err, ErrRejected) || errors.Is(err, ErrTokenTooLarge) || wsURL == "" {
		return nil, err
	}
	return DialWebSocket(wsURL, token)
}

// Reconnect drops the current WebTransport session without a goodbye (sending wtCloseReconnect so the server keeps the session for Auth.GracePeriod), dials the server again, and resumes the session: within the server's grace period the client keeps its ID, and Resumed reports true. Past it, the server admits the client as a new peer when its token is still valid, and LocalID changes.
func (wt *WebTransportTransport) Reconnect() error {
	wt.dialMu.Lock()
	defer wt.dialMu.Unlock()
	wt.mu.Lock()
	if wt.state == ConnClosed {
		wt.mu.Unlock()
		return ErrClosed
	}
	oldSess, oldTr := wt.sess, wt.tr
	wt.sess, wt.stream, wt.tr = nil, nil, nil
	wt.state = ConnConnecting
	wt.mu.Unlock()
	if oldSess != nil {
		_ = oldSess.CloseWithError(wtCloseReconnect, "reconnect")
	}
	if oldTr != nil {
		_ = oldTr.Close()
	}
	return wt.connect()
}

func (wt *WebTransportTransport) connect() error {
	wt.mu.Lock()
	if wt.state == ConnClosed {
		wt.mu.Unlock()
		return ErrClosed
	}
	res := wt.resume
	wt.mu.Unlock()

	tr := &webtransport.Transport{
		TLSClientConfig: buildClientTLSConfig(wt.serverName, wt.hashes),
		QUICConfig: &quic.Config{
			EnableDatagrams:                  true,
			EnableStreamResetPartialDelivery: true,
			MaxIdleTimeout:                   wt.dialCfg.idle,
			KeepAlivePeriod:                  wt.dialCfg.ping,
		},
		DialAddr: wt.dialCfg.dialAddr,
	}

	ctx, cancel := context.WithTimeout(context.Background(), wtHandshakeTimeout)
	defer cancel()

	rsp, sess, err := tr.Dial(ctx, wt.rawURL, wt.dialCfg.headers)
	if err != nil {
		_ = tr.Close()
		if rsp != nil && rsp.StatusCode != http.StatusOK {
			return wt.fail(fmt.Errorf("net: webtransport upgrade rejected with status %d: %w", rsp.StatusCode, err))
		}
		return wt.fail(err)
	}

	stream, err := sess.OpenStreamSync(ctx)
	if err != nil {
		_ = sess.CloseWithError(wtCloseReconnect, "open stream failed")
		_ = tr.Close()
		return wt.fail(err)
	}

	w, err := wtClientHandshake(stream, wt.token, wt.clientVersion, res)
	if err != nil {
		if errors.Is(err, ErrRejected) {
			_ = sess.CloseWithError(wtCloseGoodbye, "rejected")
		} else {
			_ = sess.CloseWithError(wtCloseReconnect, "handshake failed")
		}
		_ = tr.Close()
		return wt.fail(err)
	}
	_ = stream.SetDeadline(time.Time{})

	wt.mu.Lock()
	if wt.state == ConnClosed {
		wt.mu.Unlock()
		_ = sess.CloseWithError(wtCloseGoodbye, "closed")
		_ = tr.Close()
		return ErrClosed
	}
	metrics := &wsLinkMetrics{}
	wt.tr, wt.sess, wt.stream, wt.metrics = tr, sess, stream, metrics
	wt.localID, wt.serverID = w.peer, w.server
	wt.seqHigh = 0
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

	stop := make(chan struct{})
	go wt.pingLoop(sess, stream, metrics, stop)
	go wt.readDatagramLoop(sess, metrics)
	go wt.readReliableLoop(sess, stream, metrics, stop)
	return nil
}

func (wt *WebTransportTransport) pingLoop(sess *webtransport.Session, stream *webtransport.Stream, metrics *wsLinkMetrics, stop <-chan struct{}) {
	every := wt.dialCfg.ping
	if every <= 0 {
		every = wtClientPing
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	var seq uint32
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			seq++
			tok := metrics.issuePing(time.Now())
			frame := encodeAppPingFrame(wsAppPingChannel, seq, tok)
			wt.writeMu.Lock()
			err := writeWTStreamFrame(stream, &wt.closing, frame)
			wt.writeMu.Unlock()
			if err != nil {
				if !wt.closing.Load() {
					_ = sess.CloseWithError(wtCloseReconnect, "write failed")
				}
				return
			}
		}
	}
}

func wtClientHandshake(stream *webtransport.Stream, token []byte, clientVersion string, res resumeState) (welcome, error) {
	_ = stream.SetDeadline(time.Now().Add(wtHandshakeTimeout))
	h, err := newHello(token, res, clientVersion)
	if err != nil {
		return welcome{}, err
	}
	frame, err := encodeStreamFrame(encodeHello(h, 0))
	if err != nil {
		return welcome{}, err
	}
	if _, err := stream.Write(frame); err != nil {
		return welcome{}, err
	}
	reply, err := readWTStreamFrame(stream, wtMaxReplyFrame)
	if err != nil {
		return welcome{}, fmt.Errorf("net: webtransport handshake read: %w", err)
	}
	return acceptServerHandshake(reply, h.nonce)
}

func (wt *WebTransportTransport) fail(err error) error {
	wt.mu.Lock()
	if wt.state != ConnClosed {
		wt.state = ConnDisconnected
		wt.err = err
	}
	wt.mu.Unlock()
	return err
}

func (wt *WebTransportTransport) readReliableLoop(sess *webtransport.Session, stream *webtransport.Stream, metrics *wsLinkMetrics, stop chan struct{}) {
	cause := ErrDisconnected
	defer func() {
		close(stop)
		wt.mu.Lock()
		if wt.sess == sess {
			wt.sess, wt.stream, wt.metrics = nil, nil, nil
			if wt.state == ConnOpen {
				wt.state = ConnDisconnected
				wt.err = cause
			}
		}
		wt.mu.Unlock()
		_ = sess.CloseWithError(wtCloseReconnect, "")
		wt.notify()
	}()

	for {
		frame, err := readWTStreamFrame(stream, wtMaxStreamMessageSize)
		if err != nil {
			cause = fmt.Errorf("%w: %w", ErrDisconnected, err)
			return
		}
		if ch, seq, tok, ok := decodeAppPingFrame(frame); ok {
			if ch == wsAppPongChannel {
				metrics.handlePong(frame[wireHeaderSize:], time.Now())
			} else if ch == wsAppPingChannel {
				pong := encodeAppPingFrame(wsAppPongChannel, seq, tok)
				wt.writeMu.Lock()
				err := writeWTStreamFrame(stream, &wt.closing, pong)
				wt.writeMu.Unlock()
				if err != nil {
					cause = fmt.Errorf("%w: %w", ErrDisconnected, err)
					return
				}
			}
			continue
		}
		ch, seq, payload, err := decodeWireFrame(frame)
		if err != nil || !ch.isReliable() {
			continue
		}
		metrics.recordRecv(len(frame))
		wt.deliver(sess, ch, seq, payload)
	}
}

func (wt *WebTransportTransport) readDatagramLoop(sess *webtransport.Session, metrics *wsLinkMetrics) {
	ctx := sess.Context()
	for {
		dgram, err := sess.ReceiveDatagram(ctx)
		if err != nil {
			return
		}
		ch, seq, payload, err := decodeWireFrame(dgram)
		if err != nil || !ch.isUnreliable() {
			continue
		}
		metrics.recordDatagramSeq(ch, seq)
		metrics.recordRecv(len(dgram))
		wt.deliver(sess, ch, seq, payload)
	}
}

func (wt *WebTransportTransport) deliver(sess *webtransport.Session, ch Channel, seq uint32, payload []byte) {
	cp := slices.Clone(payload)
	wt.mu.Lock()
	if wt.sess == sess && wt.state == ConnOpen && wt.channels.allowsChannel(ch) {
		if ch != ChannelUnreliableSequenced || seq > wt.seqHigh {
			if ch == ChannelUnreliableSequenced {
				wt.seqHigh = seq
			}
			wt.inbox.push(Packet{
				From:    wt.serverID,
				Channel: ch,
				Payload: cp,
				Seq:     seq,
			})
		}
	}
	wt.mu.Unlock()
	wt.notify()
}

func (wt *WebTransportTransport) notify() {
	select {
	case wt.changed <- struct{}{}:
	default:
	}
}

// Send transmits payload to the server. Reliable frames travel on the bidirectional QUIC stream; ChannelUnreliable and ChannelUnreliableSequenced frames travel as independent QUIC datagrams (returning ErrPayloadTooLarge if payload exceeds the QUIC datagram MTU).
func (wt *WebTransportTransport) Send(to PeerID, ch Channel, payload []byte) error {
	wt.mu.Lock()
	state, sess, stream, serverID, channels, metrics := wt.state, wt.sess, wt.stream, wt.serverID, wt.channels, wt.metrics
	wt.mu.Unlock()
	switch {
	case state == ConnClosed:
		return ErrClosed
	case state != ConnOpen || sess == nil || stream == nil:
		return ErrDisconnected
	}
	if to != PeerBroadcast && to != serverID {
		return ErrUnknownPeer
	}
	if !channels.allowsChannel(ch) {
		return ErrInvalidPacket
	}
	if ch.isReliable() {
		wt.writeMu.Lock()
		defer wt.writeMu.Unlock()
		if wt.relSeq == nil {
			wt.relSeq = make(map[Channel]uint32)
		}
		wt.relSeq[ch]++
		frame := encodeWireFrame(ch, wt.relSeq[ch], payload)
		err := writeWTStreamFrame(stream, &wt.closing, frame)
		if err == nil && metrics != nil {
			metrics.recordSent(len(frame))
		}
		return err
	}
	var seq uint32
	if ch == ChannelUnreliableSequenced {
		seq = wt.seqSeq.Add(1)
	} else {
		seq = wt.unrelSeq.Add(1)
	}
	frame := encodeWireFrame(ch, seq, payload)
	err := wrapDatagramErr(sess.SendDatagram(frame))
	if err == nil && metrics != nil {
		metrics.recordSent(len(frame))
	}
	return err
}

// SetInboxLimits bounds the packets the transport keeps until Recv takes them (see InboxLimits).
func (wt *WebTransportTransport) SetInboxLimits(l InboxLimits) {
	wt.mu.Lock()
	defer wt.mu.Unlock()
	wt.inbox.setLimits(l)
}

// InboxStats reports what the transport's inbox holds and what its limits dropped or warned about.
func (wt *WebTransportTransport) InboxStats() InboxStats {
	wt.mu.Lock()
	defer wt.mu.Unlock()
	return wt.inbox.stats()
}

// LinkStats reports RTT, RTT variance, datagram sequence-gap loss, and byte/packet counters for the connected server.
func (wt *WebTransportTransport) LinkStats(peer PeerID) (LinkStats, bool) {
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
func (wt *WebTransportTransport) Recv() (Packet, bool) {
	wt.mu.Lock()
	defer wt.mu.Unlock()
	return wt.inbox.pop()
}

// LocalID returns the PeerID the server assigned this client.
func (wt *WebTransportTransport) LocalID() PeerID {
	wt.mu.Lock()
	defer wt.mu.Unlock()
	return wt.localID
}

// Peers returns the connected server's PeerID, or nil while disconnected or closed.
func (wt *WebTransportTransport) Peers() []PeerID {
	wt.mu.Lock()
	defer wt.mu.Unlock()
	if wt.state != ConnOpen {
		return nil
	}
	return []PeerID{wt.serverID}
}

// State returns the connection state.
func (wt *WebTransportTransport) State() ConnState {
	wt.mu.Lock()
	defer wt.mu.Unlock()
	return wt.state
}

// Err returns why the client is disconnected: a *RejectError, or ErrDisconnected wrapping the I/O error. It is nil while the connection is open.
func (wt *WebTransportTransport) Err() error {
	wt.mu.Lock()
	defer wt.mu.Unlock()
	return wt.err
}

// Resumed reports whether the last handshake resumed an existing session, keeping the client's ID.
func (wt *WebTransportTransport) Resumed() bool {
	wt.mu.Lock()
	defer wt.mu.Unlock()
	return wt.resumed
}

// relayAdmissions counts the handshakes that admitted the client as a new peer.
func (wt *WebTransportTransport) relayAdmissions() uint64 {
	wt.mu.Lock()
	defer wt.mu.Unlock()
	return wt.admissions
}

// rpcResumes counts the handshakes that resumed an existing session.
func (wt *WebTransportTransport) rpcResumes() uint64 {
	wt.mu.Lock()
	defer wt.mu.Unlock()
	return wt.resumes
}

// Close sends a clean goodbye on the reliable stream and closes the WebTransport session so the server reports PeerLeft at once rather than holding the session for a reconnect.
func (wt *WebTransportTransport) Close() error {
	wt.mu.Lock()
	if wt.state == ConnClosed {
		wt.mu.Unlock()
		return nil
	}
	wt.state = ConnClosed
	sess, stream, tr := wt.sess, wt.stream, wt.tr
	wt.sess, wt.stream, wt.tr = nil, nil, nil
	wt.mu.Unlock()

	wt.closing.Store(true)
	if stream != nil {
		// Break any blocked write, then send a 0-length goodbye frame and FIN on the reliable stream before closing the QUIC connection so CONNECTION_CLOSE cannot race ahead of it.
		_ = stream.SetWriteDeadline(time.Now())
		wt.writeMu.Lock()
		_ = stream.SetWriteDeadline(time.Now().Add(200 * time.Millisecond))
		_, _ = stream.Write([]byte{0, 0, 0, 0})
		_ = stream.Close()
		wt.writeMu.Unlock()
	}
	if sess != nil {
		timer := time.NewTimer(200 * time.Millisecond)
		select {
		case <-sess.Context().Done():
		case <-timer.C:
		}
		timer.Stop()
	}
	var err error
	if sess != nil {
		err = sess.CloseWithError(wtCloseGoodbye, "goodbye")
	}
	if tr != nil {
		_ = tr.Close()
	}
	return err
}

type wtClientConn struct {
	id         PeerID
	sess       *webtransport.Session
	stream     *webtransport.Stream
	remoteAddr netip.AddrPort
	metrics    *wsLinkMetrics
	writeMu    sync.Mutex
	closing    atomic.Bool // set by WebTransportServer.Close and an outbox overflow
	out        *outbox     // the reliable frames Send queued and writeClientLoop has not written yet
	dgrams     *outbox     // the unreliable frames Send queued and writeDatagramLoop has not handed to QUIC yet
	seqHigh    uint32      // highest delivered ChannelUnreliableSequenced seq from this client (guarded by server.mu)
	// dgramPrefix is the length of the session ID that HTTP/3 puts before each datagram, and dgramMax the largest frame Send last learned QUIC would take as one datagram, zero until it first checks.
	dgramPrefix int
	dgramMax    atomic.Int64
	ipTracked   bool
}

// wtDatagramProbe is larger than any UDP packet, so QUIC refuses it as a datagram with its current size limit and never queues it.
// Backing it with a package-level array keeps it in BSS with zero heap allocation and zero startup cost unless touched.
var wtDatagramProbe [1 << 16]byte

// checkDatagram reports ErrPayloadTooLarge for a frame of n bytes that QUIC would refuse as one datagram right now. It asks QUIC for its current limit only when n is past the last one it learned, because the limit grows as QUIC discovers the path's MTU and shrinks when the path changes; asking never queues anything, unlike SendDatagram with a frame that fits, which can wait for room in QUIC's queue.
func (c *wtClientConn) checkDatagram(n int) error {
	if int64(n) <= c.dgramMax.Load() {
		return nil
	}
	err := c.sess.SendDatagram(wtDatagramProbe[:])
	tooLarge, ok := errors.AsType[*quic.DatagramTooLargeError](err)
	if !ok {
		return err // the session has ended
	}
	limit := c.learnDatagramLimit(tooLarge)
	if int64(n) > limit {
		return wrapDatagramErr(tooLarge)
	}
	return nil
}

// learnDatagramLimit records the largest frame QUIC takes as one datagram, given its refusal of a larger one, and returns it.
func (c *wtClientConn) learnDatagramLimit(tooLarge *quic.DatagramTooLargeError) int64 {
	limit := tooLarge.MaxDatagramPayloadSize - int64(c.dgramPrefix)
	c.dgramMax.Store(limit)
	return limit
}

// WebTransportServer accepts WebTransport clients over HTTP/3 and QUIC and exposes them through the standard Transport and RelayServer interfaces.
//
// ChannelReliableOrdered packets travel over each client's bidirectional QUIC stream, and ChannelUnreliable packets travel as independent QUIC datagrams. Every client runs the connection handshake on the bidirectional stream before its packets reach Recv: Auth.Verify checks its token, the server assigns its ID and tells the client, and NextEvent reports joins, drops, resumes and leaves.
//
// Send queues each client's reliable frames in an outbox that a goroutine of the client's own writes to its stream, and its unreliable datagrams in a second outbox that another goroutine hands to QUIC, so a client that stops reading the stream, or whose acknowledgements stop coming, never blocks Send or delays the other clients (see OutboxLimits).
type WebTransportServer struct {
	pc             stdnet.PacketConn
	wtSrv          *webtransport.Server
	serverID       PeerID
	origins        []string
	trustedProxies []netip.Prefix
	ka             wsKeepAlive
	preAuth        *preAuthLimiter
	serveDone      chan struct{}
	closeCh        chan struct{}

	mu        sync.Mutex
	table     *sessionTable
	channels  ChannelConfig
	inbox     packetQueue
	outLimits OutboxLimits
	closed    bool
	changed   chan struct{}

	outCounters outboxCounters
}

// ListenWebTransport starts a WebTransport server over QUIC/HTTP/3 on addr. serverID is the server's own PeerID (1 when zero); clients get the IDs after it. auth decides who may connect and how long a dropped client keeps its ID. cfg provides the TLS 1.3 certificate and is required. allowedOrigins lists the browser Origins allowed to connect; empty allows any, "*" allows all, and an Origin outside the list is refused with 403 before the handshake.
func ListenWebTransport(addr string, serverID PeerID, auth Auth, cfg *tls.Config, allowedOrigins []string) (*WebTransportServer, error) {
	if err := validateAuth(auth); err != nil {
		return nil, err
	}
	if cfg == nil {
		return nil, errors.New("net: webtransport needs a tls.Config")
	}
	origins, err := normalizeOrigins(allowedOrigins)
	if err != nil {
		return nil, err
	}
	pc, err := stdnet.ListenPacket("udp", addr)
	if err != nil {
		return nil, err
	}
	srv, err := listenWebTransportConn(pc, serverID, auth, cfg, origins)
	if err != nil {
		_ = pc.Close()
		return nil, err
	}
	return srv, nil
}

// ListenWebTransportFiles is ListenWebTransport with a certificate and key loaded from PEM files.
func ListenWebTransportFiles(addr string, serverID PeerID, auth Auth, certFile, keyFile string, allowedOrigins []string) (*WebTransportServer, error) {
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, err
	}
	return ListenWebTransport(addr, serverID, auth, &tls.Config{Certificates: []tls.Certificate{cert}}, allowedOrigins)
}

func listenWebTransportConn(pc stdnet.PacketConn, serverID PeerID, auth Auth, cfg *tls.Config, origins []string) (*WebTransportServer, error) {
	if serverID == 0 {
		serverID = 1
	}
	tlsCfg := cfg.Clone()
	if tlsCfg.MinVersion < tls.VersionTLS13 {
		tlsCfg.MinVersion = tls.VersionTLS13
	}
	if !slices.Contains(tlsCfg.NextProtos, http3.NextProtoH3) {
		tlsCfg.NextProtos = append([]string{http3.NextProtoH3}, tlsCfg.NextProtos...)
	}

	ka := serverKeepAlive(auth)
	trustedProxies, _ := parseTrustedProxies(auth.TrustedProxies)
	preAuth := newPreAuthLimiter(auth.PreAuth, auth.Now)
	table := newSessionTable(auth, serverID, false)
	table.onUnlink = func(link any) {
		if c, ok := link.(*wtClientConn); ok && c != nil && c.ipTracked {
			c.ipTracked = false
			preAuth.removeActive(c.remoteAddr.Addr())
		}
	}
	s := &WebTransportServer{
		pc:             pc,
		serverID:       serverID,
		origins:        origins,
		trustedProxies: trustedProxies,
		ka:             ka,
		preAuth:        preAuth,
		serveDone:      make(chan struct{}),
		closeCh:        make(chan struct{}),
		table:          table,
		channels:       auth.Channels,
		changed:        make(chan struct{}, 1),
	}

	h3Srv := &http3.Server{
		TLSConfig: tlsCfg,
		QUICConfig: &quic.Config{
			MaxIdleTimeout:                   ka.idle,
			KeepAlivePeriod:                  ka.ping,
			EnableDatagrams:                  true,
			EnableStreamResetPartialDelivery: true,
		},
		EnableDatagrams: true,
	}
	wtSrv := &webtransport.Server{
		H3: h3Srv,
		CheckOrigin: func(r *http.Request) bool {
			return originAllowed(s.origins, r.Header.Get("Origin"))
		},
	}
	h3Srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !originAllowed(s.origins, r.Header.Get("Origin")) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		peerAddr := parseRemoteAddrPort(r.RemoteAddr)
		remoteAddr := resolveForwardedAddr(peerAddr, s.trustedProxies, r.Header.Values("Forwarded"), r.Header.Values("X-Forwarded-For"))
		switch s.preAuth.tryBeginHandshake(remoteAddr.Addr()) {
		case preAuthAllow:
		case preAuthBanned:
			w.WriteHeader(http.StatusForbidden)
			return
		default:
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		handedOff := false
		defer func() {
			if !handedOff {
				s.preAuth.releaseSlot()
			}
		}()
		sess, err := wtSrv.Upgrade(w, r)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		// HTTP/3 puts the session's ID, its CONNECT stream's ID divided by 4, before each datagram (RFC 9297); Upgrade has already taken the stream over.
		prefix := quicvarint.Len(uint64(w.(http3.HTTPStreamer).HTTPStream().StreamID() / 4))
		if !peerAddr.IsValid() {
			peerAddr = addrPortFromNetAddr(sess.RemoteAddr())
			remoteAddr = resolveForwardedAddr(peerAddr, s.trustedProxies, r.Header.Values("Forwarded"), r.Header.Values("X-Forwarded-For"))
			if s.preAuth.checkResolvedClient(remoteAddr.Addr()) != preAuthAllow {
				_ = sess.CloseWithError(0, "rejected")
				return
			}
		}
		handedOff = true
		go s.handleSession(sess, prefix, remoteAddr)
	})
	s.wtSrv = wtSrv

	go func() {
		defer close(s.serveDone)
		_ = wtSrv.Serve(pc)
	}()
	return s, nil
}

// Addr returns the listener's UDP network address.
func (s *WebTransportServer) Addr() stdnet.Addr {
	return s.pc.LocalAddr()
}

// Ban adds an IP address or CIDR prefix to the server's pre-auth denylist so future upgrades from matching addresses are refused with 403 before authentication.
func (s *WebTransportServer) Ban(ipOrCIDR string) error {
	return s.preAuth.ban(ipOrCIDR)
}

// Unban removes a previously banned IP address or CIDR prefix from the server's pre-auth denylist.
func (s *WebTransportServer) Unban(ipOrCIDR string) error {
	return s.preAuth.unban(ipOrCIDR)
}

// IsBanned reports whether addr matches the server's pre-auth denylist.
func (s *WebTransportServer) IsBanned(addr netip.Addr) bool {
	return s.preAuth.isBanned(addr)
}

// SetPreAuthLimits updates the server's pre-auth rate, concurrency, and active-per-IP limits and merges any BannedIPs entries into the denylist.
func (s *WebTransportServer) SetPreAuthLimits(limits PreAuthLimits) error {
	return s.preAuth.setLimits(limits)
}

// PreAuthStats returns the server's pre-auth throttling and ban counters.
func (s *WebTransportServer) PreAuthStats() PreAuthStats {
	return s.preAuth.stats()
}

func (s *WebTransportServer) handleSession(sess *webtransport.Session, dgramPrefix int, remoteAddr netip.AddrPort) {
	slotHeld := true
	releaseSlot := func() {
		if slotHeld {
			slotHeld = false
			s.preAuth.releaseSlot()
		}
	}
	defer releaseSlot()

	hsCtx, cancel := context.WithTimeout(sess.Context(), wtHandshakeTimeout)
	stream, err := sess.AcceptStream(hsCtx)
	cancel()
	if err != nil {
		_ = sess.CloseWithError(0, "missing stream")
		return
	}

	_ = stream.SetDeadline(time.Now().Add(wtHandshakeTimeout))
	payload, err := readWTStreamFrame(stream, wtMaxHelloFrame)
	if err != nil {
		_ = sess.CloseWithError(0, "handshake read failed")
		return
	}
	h, err := decodeHello(payload)
	if err != nil {
		if errors.Is(err, errHandshakeVersion) {
			if frame, ferr := encodeStreamFrame(encodeRejectV1(h.nonce, hsReasonVersion, 0)); ferr == nil {
				_, _ = stream.Write(frame)
			}
			_ = stream.Close()
			s.waitRejectDrain(sess)
		}
		_ = sess.CloseWithError(0, "invalid hello")
		return
	}

	client := &wtClientConn{sess: sess, stream: stream, remoteAddr: remoteAddr, metrics: &wsLinkMetrics{}, out: newOutbox(&s.outCounters), dgrams: newOutbox(&s.outCounters), dgramPrefix: dgramPrefix}
	defer client.out.close()
	defer client.dgrams.close()
	// Hold the client's write lock until the welcome is out. Send only queues frames, and the writers that write them start after the welcome, so no game packet overtakes it once the session is visible to Send.
	client.writeMu.Lock()
	reply, ok := s.admit(h, client)
	if reply != nil {
		if frame, ferr := encodeStreamFrame(reply); ferr == nil {
			_, err = stream.Write(frame)
		} else {
			err = ferr
		}
	}
	if !ok {
		_ = stream.Close()
		client.writeMu.Unlock()
		s.waitRejectDrain(sess)
		_ = sess.CloseWithError(0, "rejected")
		return
	}
	client.writeMu.Unlock()
	releaseSlot()
	if err != nil {
		s.clientGone(client, false)
		return
	}
	_ = stream.SetDeadline(time.Time{})

	stopPing := make(chan struct{})
	defer close(stopPing)
	dgramDone := make(chan struct{})
	go func() {
		defer close(dgramDone)
		s.readDatagramLoop(client)
	}()
	go s.pingClientLoop(client, stopPing)
	go s.writeClientLoop(client)
	go s.writeDatagramLoop(client)
	s.readReliableLoop(client)
	<-dgramDone
}

func (s *WebTransportServer) pingClientLoop(c *wtClientConn, stop <-chan struct{}) {
	every := s.ka.ping
	if every <= 0 {
		every = wtClientPing
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	var seq uint32
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			seq++
			tok := c.metrics.issuePing(time.Now())
			frame := encodeAppPingFrame(wsAppPingChannel, seq, tok)
			c.writeMu.Lock()
			err := writeWTStreamFrame(c.stream, &c.closing, frame)
			c.writeMu.Unlock()
			if err != nil {
				if !c.closing.Load() {
					_ = c.sess.CloseWithError(0, "write failed")
				}
				return
			}
		}
	}
}

// writeClientLoop writes the reliable frames Send queued for a client until its outbox closes, which happens when the session ends. A write that fails or times out may have left part of a frame on the stream, so it closes the session instead of writing the next frame after it: the read loop then reports the drop, and no later frame reaches the client misframed.
func (s *WebTransportServer) writeClientLoop(c *wtClientConn) {
	for {
		item, ok := c.out.next()
		if !ok {
			return
		}
		c.writeMu.Lock()
		err := writeWTStreamFrame(c.stream, &c.closing, item.data)
		c.writeMu.Unlock()
		if err == nil {
			c.metrics.recordSent(len(item.data))
			continue
		}
		c.out.close()
		if c.closing.Load() {
			return // Close or an outbox overflow owns the session and closes it
		}
		_ = c.sess.CloseWithError(0, "write failed")
		return
	}
}

// writeDatagramLoop hands the unreliable frames Send queued for a client to QUIC until its datagram outbox closes. SendDatagram waits while QUIC's own queue of datagrams for the connection is full, which a client whose acknowledgements stop coming keeps it, so it runs here rather than on Send's goroutine.
func (s *WebTransportServer) writeDatagramLoop(c *wtClientConn) {
	for {
		item, ok := c.dgrams.next()
		if !ok {
			return
		}
		err := c.sess.SendDatagram(item.data)
		if err == nil {
			c.metrics.recordSent(len(item.data))
			continue
		}
		if tooLarge, ok := errors.AsType[*quic.DatagramTooLargeError](err); ok {
			// The path's datagram size shrank after Send checked the frame: drop it, and Send refuses the next one that is too large itself.
			c.learnDatagramLimit(tooLarge)
			s.outCounters.dropped.Add(1)
			continue
		}
		c.dgrams.close() // the session has ended, and its read loops report it
		return
	}
}

// waitRejectDrain gives the client a short window to read the rejection frame from the closed reliable stream before CloseWithError cancels the session.
func (s *WebTransportServer) waitRejectDrain(sess *webtransport.Session) {
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case <-sess.Context().Done():
	case <-s.closeCh:
	case <-timer.C:
	}
}

func (s *WebTransportServer) admit(h hello, c *wtClientConn) ([]byte, bool) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, false
	}
	now := s.table.now()
	s.table.expire(now)
	if cand := s.table.peekResume(h); cand != nil {
		old, _ := cand.link.(*wtClientConn)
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
		reply := encodeWelcome(s.table.welcomeFor(sess, h.nonce, true))
		s.mu.Unlock()
		if old != nil {
			_ = old.sess.CloseWithError(0, "replaced")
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
			if old, ok := existing.link.(*wtClientConn); ok && old != nil && old.ipTracked &&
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
	reply := encodeWelcome(s.table.welcomeFor(sess, h.nonce, false))
	s.mu.Unlock()
	if old, ok := replacedLink.(*wtClientConn); ok && old != nil {
		old.out.close()
		old.dgrams.close()
		old.closing.Store(true)
		_ = old.stream.SetWriteDeadline(time.Now())
		go func() { _ = old.sess.CloseWithError(0, reasonReplaced) }()
	}
	s.notify()
	return reply, true
}

func (s *WebTransportServer) clientGone(c *wtClientConn, goodbye bool) {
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
	_ = c.sess.CloseWithError(0, "")
	s.notify()
}

func (s *WebTransportServer) readReliableLoop(c *wtClientConn) {
	goodbye := false
	defer func() { s.clientGone(c, goodbye) }()

	for {
		frame, err := readWTStreamFrame(c.stream, wtMaxStreamMessageSize)
		if err != nil {
			if errors.Is(err, io.EOF) {
				goodbye = true
			} else if sessErr, ok := errors.AsType[*webtransport.SessionError](err); ok && sessErr.Remote && sessErr.ErrorCode != wtCloseReconnect {
				goodbye = true
			}
			return
		}
		if len(frame) == 0 {
			// Explicit 0-length goodbye frame sent by Close().
			goodbye = true
			return
		}
		if ch, seq, tok, ok := decodeAppPingFrame(frame); ok {
			if ch == wsAppPongChannel {
				c.metrics.handlePong(frame[wireHeaderSize:], time.Now())
			} else if ch == wsAppPingChannel {
				pong := encodeAppPingFrame(wsAppPongChannel, seq, tok)
				c.writeMu.Lock()
				err := writeWTStreamFrame(c.stream, &c.closing, pong)
				c.writeMu.Unlock()
				if err != nil {
					return // a pong that failed or timed out may have left part of a frame on the stream, so end the session
				}
			}
			continue
		}
		ch, seq, payload, err := decodeWireFrame(frame)
		if err != nil || !ch.isReliable() {
			continue
		}
		c.metrics.recordRecv(len(frame))
		if !s.deliverFromClient(c, ch, seq, payload) {
			goodbye = true // past its reliable inbox cap: end the session so its reliable stream never resumes with a gap
			return
		}
	}
}

func (s *WebTransportServer) readDatagramLoop(c *wtClientConn) {
	ctx := c.sess.Context()
	for {
		dgram, err := c.sess.ReceiveDatagram(ctx)
		if err != nil {
			return
		}
		ch, seq, payload, err := decodeWireFrame(dgram)
		if err != nil || !ch.isUnreliable() {
			continue
		}
		c.metrics.recordDatagramSeq(ch, seq)
		c.metrics.recordRecv(len(dgram))
		s.deliverFromClient(c, ch, seq, payload)
	}
}

func (s *WebTransportServer) deliverFromClient(c *wtClientConn, ch Channel, seq uint32, payload []byte) bool {
	cp := slices.Clone(payload)
	ok := true
	s.mu.Lock()
	if sess := s.table.sessions[c.id]; !s.closed && sess != nil && sess.link == c && s.channels.allowsChannel(ch) {
		if ch != ChannelUnreliableSequenced || seq > c.seqHigh {
			if ch == ChannelUnreliableSequenced {
				c.seqHigh = seq
			}
			ok = s.inbox.admit(Packet{
				From:    c.id,
				Channel: ch,
				Payload: cp,
				Seq:     seq,
			})
		}
	}
	s.mu.Unlock()
	s.notify()
	return ok
}

// SetChannelConfig updates the extra reliable lanes accepted by this server.
func (s *WebTransportServer) SetChannelConfig(cfg ChannelConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.channels = cfg
}

func (s *WebTransportServer) channelConfig() ChannelConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.channels
}

func (s *WebTransportServer) reserveLocalPeer() PeerID {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.table.reserveID()
}

func (s *WebTransportServer) notify() {
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

// Send queues payload for a connected client (or all clients when to == PeerBroadcast) and returns without waiting for the connection: each client's own goroutines write its frames in order (see OutboxLimits). Reliable frames travel on each client's bidirectional stream; ChannelUnreliable and ChannelUnreliableSequenced frames travel as independent QUIC datagrams (returning ErrPayloadTooLarge if payload exceeds the QUIC datagram MTU). It returns ErrDisconnected for a client inside its grace period or whose session a full outbox has just ended, and ErrUnknownPeer for an ID with no session. A write that later fails or times out is not returned by any Send: NextEvent reports it as PeerDropped.
func (s *WebTransportServer) Send(to PeerID, ch Channel, payload []byte) error {
	if ch.isReliable() && wireHeaderSize+len(payload) > wtMaxStreamMessageSize {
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
	var targets []*wtClientConn
	if to == PeerBroadcast {
		for _, id := range s.table.connectedIDs() {
			targets = append(targets, s.table.sessions[id].link.(*wtClientConn))
		}
	} else {
		if err := s.table.sendable(to); err != nil {
			s.mu.Unlock()
			return err
		}
		targets = []*wtClientConn{s.table.sessions[to].link.(*wtClientConn)}
	}
	limits := s.outLimits
	s.mu.Unlock()

	var firstErr error
	for _, c := range targets {
		var err error
		if ch.isReliable() {
			switch c.out.push(ch, payload, limits, encodeWireFrame) {
			case pushOverflow:
				s.endOverflowed(c)
				err = ErrDisconnected
			case pushClosed:
				err = ErrDisconnected
			}
		} else if err = c.checkDatagram(wireHeaderSize + len(payload)); err == nil {
			if c.dgrams.push(ch, payload, limits, encodeWireFrame) == pushClosed {
				err = ErrDisconnected
			}
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// endOverflowed ends the session of a client whose reliable frame did not fit its outbox, as if it had left, so its reliable stream never resumes with a gap. It does not wait on the client: it breaks a stream write in progress and closes the session on a goroutine of its own.
func (s *WebTransportServer) endOverflowed(c *wtClientConn) {
	s.mu.Lock()
	if sess := s.table.sessions[c.id]; !s.closed && sess != nil && sess.link == c {
		s.table.leaveReason(sess, reasonOutboxFull)
		s.outCounters.overflows.Add(1)
	}
	s.mu.Unlock()
	c.out.close()
	c.dgrams.close()
	c.closing.Store(true)
	_ = c.stream.SetWriteDeadline(time.Now())
	go func() { _ = c.sess.CloseWithError(0, reasonOutboxFull) }()
	s.notify()
}

// SetDraining switches the server into draining mode: new handshakes are refused with RejectMaintenance, reason ("draining" when empty), and retryAfter, while already-connected peers keep their sessions and dropped peers may still resume within their grace period. Calling it again updates the reason and retry hint.
func (s *WebTransportServer) SetDraining(reason string, retryAfter time.Duration) {
	s.mu.Lock()
	s.table.setDraining(reason, retryAfter)
	s.mu.Unlock()
}

// SetOutboxLimits bounds the frames the server holds for each client before they are written (see OutboxLimits). Each client's reliable frames and its unreliable datagrams have an outbox of their own, each with these limits.
func (s *WebTransportServer) SetOutboxLimits(l OutboxLimits) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.outLimits = l
}

// OutboxStats reports what the connected clients' outboxes hold and what their limits dropped.
func (s *WebTransportServer) OutboxStats() OutboxStats {
	s.mu.Lock()
	var st OutboxStats
	for _, sess := range s.table.sessions {
		if c, ok := sess.link.(*wtClientConn); ok {
			for _, o := range []*outbox{c.out, c.dgrams} {
				frames, bytes := o.stats()
				st.Frames += frames
				st.Bytes += bytes
			}
		}
	}
	s.mu.Unlock()
	st.UnreliableDropped = s.outCounters.dropped.Load()
	st.Overflows = s.outCounters.overflows.Load()
	return st
}

// SetInboxLimits bounds the packets the server keeps until Recv takes them (see InboxLimits). A client whose queued reliable packets would pass InboxLimits.Reliable has its session ended, as if it had left.
func (s *WebTransportServer) SetInboxLimits(l InboxLimits) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inbox.setLimits(l)
}

// InboxStats reports what the server's inbox holds and what its limits dropped or warned about.
func (s *WebTransportServer) InboxStats() InboxStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inbox.stats()
}

// LinkStats reports per-peer RTT, RTT variance, datagram sequence-gap loss, and byte/packet counters for a connected client.
func (s *WebTransportServer) LinkStats(peer PeerID) (LinkStats, bool) {
	s.mu.Lock()
	var metrics *wsLinkMetrics
	if !s.closed {
		if sess := s.table.sessions[peer]; sess != nil && sess.connected {
			if c, ok := sess.link.(*wtClientConn); ok {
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
// When Auth.TrustedProxies matches the immediate peer and the HTTP/3 CONNECT upgrade request carried a valid Forwarded or X-Forwarded-For header, RemoteAddr returns the resolved forwarded client address (with port 0 if the header omits a port).
func (s *WebTransportServer) RemoteAddr(peer PeerID) (netip.AddrPort, bool) {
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
	c, ok := sess.link.(*wtClientConn)
	if !ok || !c.remoteAddr.IsValid() {
		return netip.AddrPort{}, false
	}
	return c.remoteAddr, true
}

// Recv pops the next received packet from any connected client without blocking.
func (s *WebTransportServer) Recv() (Packet, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inbox.pop()
}

// NextEvent pops the next join, drop, resume or leave without blocking, after ending the sessions whose grace period has passed.
func (s *WebTransportServer) NextEvent() (PeerEvent, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.table.expire(s.table.now())
	return s.table.popEvent()
}

// LocalID returns the server's PeerID.
func (s *WebTransportServer) LocalID() PeerID {
	return s.serverID
}

// Peers returns the sorted list of currently connected client PeerIDs. Clients inside their grace period are left out.
func (s *WebTransportServer) Peers() []PeerID {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.table.expire(s.table.now())
	return s.table.connectedIDs()
}

// Account returns the account Auth.Identify bound to peer's live or grace-period session. It returns ("", false) for anonymous peers, unknown peers, handshakes still in Identify, or after Close.
func (s *WebTransportServer) Account(peer PeerID) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return "", false
	}
	s.table.expire(s.table.now())
	return s.table.accountOf(peer)
}

// PeerByAccount returns the PeerID of the live or grace-period session bound to account by Auth.Identify. It returns (0, false) for an empty account, an account with no session, or after Close.
func (s *WebTransportServer) PeerByAccount(account string) (PeerID, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, false
	}
	s.table.expire(s.table.now())
	return s.table.peerByAccount(account)
}

// Close stops accepting new clients and closes all active client sessions and the underlying UDP socket.
func (s *WebTransportServer) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	close(s.closeCh)
	var clients []*wtClientConn
	for _, sess := range s.table.sessions {
		if c, ok := sess.link.(*wtClientConn); ok {
			clients = append(clients, c)
		}
	}
	s.mu.Unlock()

	for _, c := range clients {
		c.closing.Store(true)
		_ = c.stream.SetWriteDeadline(time.Now())
		_ = c.sess.CloseWithError(wtCloseGoodbye, "server closed")
	}

	err := s.wtSrv.Close()
	pcErr := s.pc.Close()
	<-s.serveDone
	if err != nil {
		return err
	}
	return pcErr
}

// relayWake lets a Relay serving this server wait for packets and events instead of polling.
func (s *WebTransportServer) relayWake() <-chan struct{} {
	return s.changed
}

var (
	_ Transport     = (*WebTransportTransport)(nil)
	_ InboxReporter = (*WebTransportTransport)(nil)
	_ LinkReporter  = (*WebTransportTransport)(nil)
	_ relayAdmitted = (*WebTransportTransport)(nil)
	_ Transport     = (*WebTransportServer)(nil)
	_ PeerEvents    = (*WebTransportServer)(nil)
	_ RelayServer   = (*WebTransportServer)(nil)
	_ InboxReporter = (*WebTransportServer)(nil)
	_ LinkReporter  = (*WebTransportServer)(nil)
	_ AddrReporter  = (*WebTransportServer)(nil)
	_ relayWaker    = (*WebTransportServer)(nil)
)
