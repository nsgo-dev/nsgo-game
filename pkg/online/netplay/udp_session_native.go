//go:build !js

package netplay

import (
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	stdnet "net"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

const (
	udpHandshakeTimeout = 10 * time.Second
	udpHelloRetry       = 250 * time.Millisecond
	udpKeepAlive        = time.Second
	udpClientIdle       = 10 * time.Second
	udpRetransmitTick   = 10 * time.Millisecond
	// udpKickCopies is how many times a kick datagram is sent, since UDP may drop one; each copy uses a fresh sequence number so the client's replay window does not refuse it.
	udpKickCopies = 3
	// udpCookieWindow is how long the server issues the same cookie for one address and nonce. A cookie is accepted in the window that issued it and the next one, so it lives between one and two windows.
	udpCookieWindow = 5 * time.Second
)

// udpLinkMetrics tracks per-peer RTT, sequence-gap packet loss, and byte/packet counters on UDPServer and UDPClient under their owning transport's mutex.
type udpLinkMetrics struct {
	rtt         rttEstimator
	pings       pingTracker
	lastPing    time.Time
	loss        seqLossWindow
	bytesSent   uint64
	bytesRecv   uint64
	packetsSent uint64
	packetsRecv uint64
}

func (m *udpLinkMetrics) recordSent(n int) {
	if n > 0 {
		m.bytesSent += uint64(n)
	}
	m.packetsSent++
}

func (m *udpLinkMetrics) recordRecv(seq uint32, n int) {
	m.loss.record(seq)
	if n > 0 {
		m.bytesRecv += uint64(n)
	}
	m.packetsRecv++
}

func (m *udpLinkMetrics) linkStats() LinkStats {
	rtt, rttvar := m.rtt.stats()
	return LinkStats{
		RTT:         rtt,
		RTTVar:      rttvar,
		Loss:        m.loss.loss(),
		BytesSent:   m.bytesSent,
		BytesRecv:   m.bytesRecv,
		PacketsSent: m.packetsSent,
		PacketsRecv: m.packetsRecv,
	}
}

// udpLink binds a UDP session to the address and directional AEAD ciphers established by its Noise NK handshake.
type udpLink struct {
	addr       stdnet.Addr
	remoteAddr netip.AddrPort
	nonce      [hsNonceSize]byte
	helloHash  [sha256.Size]byte
	// cookieWindow is the window of the cookie the bound hello carried, body digests the hello's decrypted resume fields and token, and resumed is whether the welcome resumed the session. Together they let the same client's hello rebuilt for a newer cookie rebind the session instead of joining a second time.
	cookieWindow int64
	body         [sha256.Size]byte
	resumed      bool
	welcome      []byte
	sendSeq      uint32
	sendCipher   udpCipher
	recvCipher   udpCipher
	recv         replayWindow
	state        *udpPeerState
	metrics      udpLinkMetrics
	ipTracked    bool
}

// UDPServer is a native UDP Transport for a server whose clients connect with DialUDP. Each client first echoes a stateless cookie the server sent to its address, proving it receives there, and then runs a Noise NK key exchange (handshake version 3) against the server's static X25519 key before its packets reach Recv; a hello without a valid cookie gets only the cookie, smaller than the hello, and takes no session slot and no Auth.Verify call. Then the token and resume secret travel encrypted, Auth.Verify checks the token, and the server assigns the client's ID in an encrypted welcome.
//
// After the handshake every datagram is encrypted and authenticated with ChaCha20-Poly1305 using directional keys from the Noise split, a 10-byte cleartext header authenticated as associated data, an implicit direction||peer||seq nonce, and a 64-entry replay window that also refuses wrapped sequence numbers. A datagram from another address, with a bad tag, reflected from the opposite direction, or replayed is dropped.
//
// UDPServer supports ChannelReliableOrdered (plus extra independent reliable lanes declared via Auth.Channels or SetChannelConfig), ChannelUnreliable, and ChannelUnreliableSequenced, automatically fragmenting payloads above ChannelConfig.MTU (default 1200 bytes) into numbered datagrams.
//
// UDP has no connection, so a client that stays silent for Auth.IdleTimeout counts as dropped; DialUDP clients ping every second while idle.
type UDPServer struct {
	conn      stdnet.PacketConn
	serverID  PeerID
	staticKey *ecdh.PrivateKey
	// cookieKey is the random key of the HMAC that makes hello cookies, so the server can check a cookie without remembering it.
	cookieKey [32]byte
	stop      chan struct{}
	preAuth   *preAuthLimiter

	mu           sync.Mutex
	table        *sessionTable
	customClock  bool
	pingInterval time.Duration
	channels     ChannelConfig
	congestion   CongestionConfig
	compression  CompressionConfig
	compEnabled  atomic.Bool
	byNonce      map[[hsNonceSize]byte]PeerID
	// admitted maps the nonce of every hello bound in the last two cookie windows to when it stops counting, so an exact replay of an admitted hello, still carrying a valid cookie after its session has gone, does not join again.
	admitted map[[hsNonceSize]byte]time.Time
	inbox    packetQueue
	closed   bool
	err      error
	changed  chan struct{}
}

// ListenUDPServer binds a UDP socket on addr for a server with ID serverID (1 when zero) and starts accepting DialUDP clients under auth. If auth.StaticKey is nil, ListenUDPServer generates a fresh X25519 key pair whose public key clients obtain from PublicKey; otherwise auth.StaticKey must use X25519 or ListenUDPServer returns ErrInvalidKey.
func ListenUDPServer(addr string, serverID PeerID, auth Auth) (*UDPServer, error) {
	if err := validateAuth(auth); err != nil {
		return nil, err
	}
	staticKey, err := resolveUDPServerKey(auth.StaticKey)
	if err != nil {
		return nil, err
	}
	conn, err := stdnet.ListenPacket("udp", addr)
	if err != nil {
		return nil, err
	}
	return newUDPServerWithKey(conn, serverID, auth, staticKey), nil
}

// NewUDPServer starts a UDPServer on a PacketConn the caller already opened, such as one bound with a custom net.ListenConfig. The server takes ownership of conn: Close closes it. serverID defaults to 1 when zero, and auth is validated as in ListenUDPServer.
//
// Unlike TCP WebSocket listeners, a UDP PacketConn cannot be shared across two processes during a zero-downtime restart because two readers on one datagram socket split incoming packets at random. For UDP restarts, bind the replacement process on a fresh port and route new rooms there.
func NewUDPServer(conn stdnet.PacketConn, serverID PeerID, auth Auth) (*UDPServer, error) {
	if conn == nil {
		return nil, errors.New("net: udp packet conn is nil")
	}
	if err := validateAuth(auth); err != nil {
		return nil, err
	}
	staticKey, err := resolveUDPServerKey(auth.StaticKey)
	if err != nil {
		return nil, err
	}
	return newUDPServerWithKey(conn, serverID, auth, staticKey), nil
}

func resolveUDPServerKey(k *ecdh.PrivateKey) (*ecdh.PrivateKey, error) {
	if k == nil {
		return ecdh.X25519().GenerateKey(rand.Reader)
	}
	if err := validateX25519PrivateKey(k); err != nil {
		return nil, err
	}
	return k, nil
}

func newUDPServer(conn stdnet.PacketConn, serverID PeerID, auth Auth) *UDPServer {
	s, err := NewUDPServer(conn, serverID, auth)
	if err != nil {
		panic(err)
	}
	return s
}

func newUDPServerWithKey(conn stdnet.PacketConn, serverID PeerID, auth Auth, staticKey *ecdh.PrivateKey) *UDPServer {
	if serverID == 0 {
		serverID = 1
	}
	preAuth := newPreAuthLimiter(auth.PreAuth, auth.Now)
	table := newSessionTable(auth, serverID, true)
	table.onUnlink = func(link any) {
		if l, ok := link.(*udpLink); ok && l != nil && l.ipTracked {
			l.ipTracked = false
			preAuth.removeActive(l.remoteAddr.Addr())
		}
	}
	s := &UDPServer{
		conn:         conn,
		serverID:     serverID,
		staticKey:    staticKey,
		stop:         make(chan struct{}),
		preAuth:      preAuth,
		table:        table,
		customClock:  auth.Now != nil,
		pingInterval: udpKeepAlive,
		channels:     auth.Channels,
		congestion:   auth.Congestion,
		compression:  auth.Compression,
		byNonce:      make(map[[hsNonceSize]byte]PeerID),
		admitted:     make(map[[hsNonceSize]byte]time.Time),
		changed:      make(chan struct{}, 1),
	}
	s.compEnabled.Store(auth.Compression.Enabled)
	_, _ = rand.Read(s.cookieKey[:]) // crypto/rand.Read never fails since Go 1.24
	go s.readLoop()
	go s.retransmitLoop()
	return s
}

// Ban adds an IP address or CIDR prefix to the server's pre-auth denylist so future hellos from matching addresses are dropped before cookie generation, Noise DH, or Auth.Verify.
func (s *UDPServer) Ban(ipOrCIDR string) error {
	return s.preAuth.ban(ipOrCIDR)
}

// Unban removes a previously banned IP address or CIDR prefix from the server's pre-auth denylist.
func (s *UDPServer) Unban(ipOrCIDR string) error {
	return s.preAuth.unban(ipOrCIDR)
}

// IsBanned reports whether addr matches the server's pre-auth denylist.
func (s *UDPServer) IsBanned(addr netip.Addr) bool {
	return s.preAuth.isBanned(addr)
}

// SetPreAuthLimits updates the server's pre-auth rate, concurrency, and active-per-IP limits and merges any BannedIPs entries into the denylist.
func (s *UDPServer) SetPreAuthLimits(limits PreAuthLimits) error {
	return s.preAuth.setLimits(limits)
}

// PreAuthStats returns the server's pre-auth throttling and ban counters.
func (s *UDPServer) PreAuthStats() PreAuthStats {
	return s.preAuth.stats()
}

// SetChannelConfig updates the server's reliable lane count, UDP MTU, and per-peer reassembly cap.
func (s *UDPServer) SetChannelConfig(cfg ChannelConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.channels = cfg
	for _, sess := range s.table.sessions {
		if link, ok := linkOf(sess); ok && link.state != nil {
			link.state.reconfigurePacer(s.congestion, s.channels)
		}
	}
}

// ChannelConfig returns the server's active channel and fragmentation configuration.
func (s *UDPServer) ChannelConfig() ChannelConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.channels
}

// SetCongestionConfig updates the server's per-peer send-rate bounds, initial rate, MTU, and over-budget unreliable policy.
func (s *UDPServer) SetCongestionConfig(cfg CongestionConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.congestion = cfg
	for _, sess := range s.table.sessions {
		if link, ok := linkOf(sess); ok && link.state != nil {
			link.state.reconfigurePacer(s.congestion, s.channels)
		}
	}
}

// CongestionConfig returns the server's active congestion control configuration.
func (s *UDPServer) CongestionConfig() CongestionConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.congestion
}

// SetCompression updates the server's opt-in per-packet deflate compression settings and decompression cap. Even when Enabled is false, UDPServer still inflates compressed packets from peers up to MaxInflated (capped at maxUDPPayloadSize).
func (s *UDPServer) SetCompression(cfg CompressionConfig) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	s.compression = cfg
	s.compEnabled.Store(cfg.Enabled)
	s.mu.Unlock()
	return nil
}

func (s *UDPServer) reserveLocalPeer() PeerID {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.table.reserveID()
}

func (s *UDPServer) retransmitLoop() {
	ticker := time.NewTicker(udpRetransmitTick)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
			s.pumpPeers()
		}
	}
}

func (s *UDPServer) pumpPeers() {
	type outbound struct {
		addr  stdnet.Addr
		dgram []byte
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	wallNow := time.Now()
	pingEvery := s.pingInterval
	if pingEvery <= 0 {
		pingEvery = udpKeepAlive
	}
	var out []outbound
	for _, sess := range s.table.sessions {
		if !sess.connected {
			continue
		}
		link, ok := linkOf(sess)
		if !ok || link.state == nil {
			continue
		}
		peerID := sess.id
		maxInflated := s.compression.effectiveMaxInflated(maxUDPPayloadSize)
		dgrams := link.state.pumpPaced(
			peerID,
			s.channels,
			wallNow,
			udpDirServerToClient,
			peerID,
			udpServerData,
			udpServerReliable,
			udpServerFragment,
			udpServerAck,
			udpServerPacked,
			&link.sendSeq,
			&link.sendCipher,
			maxInflated,
			s.inbox.refuseDecompression,
			func() bool { return s.inbox.hasReliableRoom(peerID) },
			s.inbox.admit,
		)
		for _, dg := range dgrams {
			link.metrics.recordSent(len(dg))
			out = append(out, outbound{addr: link.addr, dgram: dg})
		}
		if wallNow.Sub(link.metrics.lastPing) >= pingEvery {
			if seq, ok := nextSeq(&link.sendSeq); ok {
				tok := link.metrics.pings.issue(wallNow)
				dg := link.sendCipher.seal(nil, udpDirServerToClient, udpServerPing, peerID, seq, ChannelUnreliable, encodeUDPPingPayload(tok))
				link.metrics.lastPing = wallNow
				link.metrics.recordSent(len(dg))
				out = append(out, outbound{addr: link.addr, dgram: dg})
			}
		}
	}
	s.mu.Unlock()
	if len(out) > 0 {
		s.notify()
	}
	for _, item := range out {
		_, _ = s.conn.WriteTo(item.dgram, item.addr)
	}
}

// Addr returns the local bound UDP address.
func (s *UDPServer) Addr() stdnet.Addr {
	return s.conn.LocalAddr()
}

// PublicKey returns the server's static X25519 public key that clients pass to DialUDP.
func (s *UDPServer) PublicKey() *ecdh.PublicKey {
	return s.staticKey.PublicKey()
}

func (s *UDPServer) readLoop() {
	buf := make([]byte, 65535)
	plainBuf := make([]byte, 0, 65535)
	for {
		n, from, err := s.conn.ReadFrom(buf)
		if err != nil {
			if udpReadRetry(err) {
				continue
			}
			s.mu.Lock()
			if !s.closed {
				s.err = udpReadError(err)
			}
			s.mu.Unlock()
			s.notify()
			return
		}
		if n == 0 {
			continue
		}
		b := buf[:n]
		switch b[0] {
		case hsHello:
			s.handleHello(b, from)
		case udpData, udpReliable, udpAck, udpFragment, udpPing, udpClientPong, udpBye, udpPacked:
			s.handleSealed(b, from, plainBuf)
		}
	}
}

func (s *UDPServer) handleHello(b []byte, from stdnet.Addr) {
	if len(b) < udpMinHello {
		return
	}
	fromIP := addrPortFromNetAddr(from).Addr()
	if s.preAuth.checkBanned(fromIP) {
		return
	}
	if b[1] != udpHandshakeVersion {
		var nonce [hsNonceSize]byte
		copy(nonce[:], b[2:udpHelloPrefixSize])
		_, _ = s.conn.WriteTo(encodeRejectV1(nonce, hsReasonVersion, len(b)), from)
		return
	}
	var nonce [hsNonceSize]byte
	copy(nonce[:], b[2:udpHelloPrefixSize])
	helloHash := sha256.Sum256(b)

	// A retransmitted hello whose welcome was lost gets the same encrypted welcome again without repeating the DH or creating a second session.
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if id, ok := s.byNonce[nonce]; ok {
		if sess := s.table.sessions[id]; sess != nil {
			if link, ok := sess.link.(*udpLink); ok && link.nonce == nonce && link.helloHash == helloHash && sameUDPAddr(link.addr, from) {
				reply := link.welcome
				s.mu.Unlock()
				_, _ = s.conn.WriteTo(reply, from)
				return
			}
		}
	}
	s.mu.Unlock()

	// Until the sender shows it receives at its source address by echoing a cookie issued to that address, its hello costs one HMAC and a reply smaller than the hello: no Noise DH, no session slot and no Auth.Verify.
	now := s.table.now()
	window, ok := s.validCookie([udpCookieSize]byte(b[udpHelloPrefixSize:udpHelloHeader]), nonce, from, now)
	if !ok {
		_, _ = s.conn.WriteTo(encodeUDPCookie(nonce, s.cookie(nonce, from, cookieWindow(now))), from)
		return
	}

	// Expire idle sessions before enforcing per-IP active caps so timed-out peers do not block their own IP from reconnecting.
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.table.expire(now)
	s.mu.Unlock()

	// Source IP is proven by the valid cookie: enforce per-IP handshake rate, concurrency, and active caps before X25519 Noise DH and Auth.Verify.
	if s.preAuth.tryBeginHandshake(fromIP) != preAuthAllow {
		return
	}
	defer s.preAuth.releaseSlot()

	resp, h, err := decodeUDPHelloV2(s.staticKey, b)
	if err != nil {
		return
	}
	if reply := s.admit(resp, h, helloHash, window, from, len(b)); reply != nil {
		_, _ = s.conn.WriteTo(reply, from)
	}
}

// cookieWindow numbers the cookie window that contains now.
func cookieWindow(now time.Time) int64 {
	return now.UnixNano() / int64(udpCookieWindow)
}

// cookie returns the cookie the server issues in window to the hello with nonce from addr.
func (s *UDPServer) cookie(nonce [hsNonceSize]byte, addr stdnet.Addr, window int64) [udpCookieSize]byte {
	mac := hmac.New(sha256.New, s.cookieKey[:])
	var w [8]byte
	binary.BigEndian.PutUint64(w[:], uint64(window))
	mac.Write(w[:])
	mac.Write(nonce[:])
	if ua, ok := addr.(*stdnet.UDPAddr); ok {
		ap := ua.AddrPort()
		mac.Write([]byte(netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port()).String()))
	} else {
		mac.Write([]byte(addr.String()))
	}
	var out [udpCookieSize]byte
	copy(out[:], mac.Sum(nil))
	return out
}

// validCookie reports whether c is the cookie issued to nonce and addr in the current or the previous window, and which of the two issued it.
func (s *UDPServer) validCookie(c [udpCookieSize]byte, nonce [hsNonceSize]byte, addr stdnet.Addr, now time.Time) (int64, bool) {
	window := cookieWindow(now)
	for _, w := range []int64{window, window - 1} {
		want := s.cookie(nonce, addr, w)
		if hmac.Equal(c[:], want[:]) {
			return w, true
		}
	}
	return 0, false
}

// helloBody digests the fields of a decrypted hello that identify its sender: the resume request, the token and the client build.
func helloBody(h hello) [sha256.Size]byte {
	d := sha256.New()
	var peer [4]byte
	binary.BigEndian.PutUint32(peer[:], uint32(h.resumePeer))
	d.Write(peer[:])
	d.Write(h.resumeSecret[:])
	var tokLen [2]byte
	binary.BigEndian.PutUint16(tokLen[:], uint16(len(h.token)))
	d.Write(tokLen[:])
	d.Write(h.token)
	d.Write([]byte{byte(len(h.clientVersion))})
	d.Write([]byte(h.clientVersion))
	var out [sha256.Size]byte
	copy(out[:], d.Sum(nil))
	return out
}

// admit runs the session side of the handshake and returns the encrypted Noise message 2 reply.
func (s *UDPServer) admit(resp *noiseNKResponder, h hello, helloHash [sha256.Size]byte, window int64, from stdnet.Addr, limit int) []byte {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	now := s.table.now()
	s.table.expire(now)
	body := helloBody(h)

	if id, ok := s.byNonce[h.nonce]; ok {
		if sess := s.table.sessions[id]; sess != nil {
			if link, ok := sess.link.(*udpLink); ok && link.nonce == h.nonce && sameUDPAddr(link.addr, from) {
				var reply []byte
				switch {
				case link.helloHash == helloHash:
					reply = link.welcome
				case window > link.cookieWindow && subtle.ConstantTimeCompare(body[:], link.body[:]) == 1:
					// The client's cookie request crossed a window boundary, so it got a newer cookie and rebuilt its hello with a new ephemeral key after the server had already bound the first one. Rebind the same session to the new keys: no second slot, no second Verify, and no second resume, which would fail now that the first one rotated the secret.
					reply = s.bindLocked(resp, sess, h.nonce, helloHash, window, body, from, link.resumed)
				}
				// Any other hello for this nonce from this address, such as a late copy of the hello the client replaced, is not the client's current one: answering it would rekey the session away from the client.
				s.mu.Unlock()
				return reply
			}
		}
		delete(s.byNonce, h.nonce)
	}
	if until, ok := s.admitted[h.nonce]; ok && now.Before(until) {
		// A hello for a nonce admitted within the last two cookie windows whose session has gone or moved on is a replay: a real client draws a new nonce for every dial and Reconnect.
		s.mu.Unlock()
		return nil
	}

	if cand := s.table.peekResume(h); cand != nil {
		fromIP := addrPortFromNetAddr(from).Addr()
		old, _ := cand.link.(*udpLink)
		sameIP := old != nil && old.ipTracked && canonicalPreAuthIP(old.remoteAddr.Addr()) == canonicalPreAuthIP(fromIP)
		if !sameIP && !s.preAuth.canAdmitActive(fromIP) {
			s.mu.Unlock()
			reply, _ := encodeUDPRejectV2(resp, h.nonce, RejectServerFull, reasonTooManyConns, 0, limit)
			return reply
		}
		sess := s.table.resume(h, now)
		reply := s.bindLocked(resp, sess, h.nonce, helloHash, window, body, from, true)
		s.mu.Unlock()
		s.notify()
		return reply
	}
	if draining, reason, retryAfter := s.table.drainingState(); draining {
		s.mu.Unlock()
		reply, _ := encodeUDPRejectV2(resp, h.nonce, RejectMaintenance, reason, retryAfter, limit)
		return reply
	}
	id, ok := s.table.reserve()
	s.mu.Unlock()
	if !ok {
		reply, _ := encodeUDPRejectV2(resp, h.nonce, RejectServerFull, reasonServerFull, 0, limit)
		return reply
	}

	account, code, reason, retryAfter, ok := s.table.verify(id, h, addrPortFromNetAddr(from))

	s.mu.Lock()
	if !ok || s.closed || s.table.draining {
		s.table.release(id)
		draining, drainReason, drainRetry := s.table.drainingState()
		closed := s.closed
		s.mu.Unlock()
		if !ok {
			reply, _ := encodeUDPRejectV2(resp, h.nonce, code, reason, retryAfter, limit)
			return reply
		}
		if closed {
			return nil
		}
		if draining {
			reply, _ := encodeUDPRejectV2(resp, h.nonce, RejectMaintenance, drainReason, drainRetry, limit)
			return reply
		}
		return nil
	}
	fromIP := addrPortFromNetAddr(from).Addr()
	replacingSameIP := false
	if account != "" && s.table.auth.DuplicateLogin == ReplaceOld {
		if existing := s.table.byAccount[account]; existing != nil {
			if old, ok := existing.link.(*udpLink); ok && old != nil && old.ipTracked &&
				canonicalPreAuthIP(old.remoteAddr.Addr()) == canonicalPreAuthIP(fromIP) {
				replacingSameIP = true
			}
		}
	}
	if !replacingSameIP && !s.preAuth.canAdmitActive(fromIP) {
		s.table.release(id)
		s.mu.Unlock()
		reply, _ := encodeUDPRejectV2(resp, h.nonce, RejectServerFull, reasonTooManyConns, 0, limit)
		return reply
	}
	sess, replaced, replacedLink, ok := s.table.commit(id, account, s.table.now())
	if !ok {
		s.mu.Unlock()
		reply, _ := encodeUDPRejectV2(resp, h.nonce, RejectAlreadySignedIn, reasonAlreadySignedIn, 0, limit)
		return reply
	}
	var kickAddr stdnet.Addr
	var kickDgrams [][]byte
	if oldLink, ok := replacedLink.(*udpLink); ok && oldLink != nil {
		kickAddr, kickDgrams = s.prepareKickLocked(replaced.id, oldLink, reasonReplaced)
	}
	reply := s.bindLocked(resp, sess, h.nonce, helloHash, window, body, from, false)
	s.mu.Unlock()
	for _, dgram := range kickDgrams {
		_, _ = s.conn.WriteTo(dgram, kickAddr)
	}
	s.notify()
	return reply
}

// bindLocked completes the Noise NK handshake for sess, binds it to from with fresh directional AEAD ciphers, a fresh replay window, and fresh per-peer channel/reassembly state, and records its welcome for retransmits.
func (s *UDPServer) bindLocked(resp *noiseNKResponder, sess *session, nonce [hsNonceSize]byte, helloHash [sha256.Size]byte, window int64, body [sha256.Size]byte, from stdnet.Addr, resumed bool) []byte {
	if old, ok := sess.link.(*udpLink); ok {
		delete(s.byNonce, old.nonce)
		if old.ipTracked {
			old.ipTracked = false
			s.preAuth.removeActive(old.remoteAddr.Addr())
		}
	}
	reply, c2sKey, s2cKey, err := encodeUDPWelcomeV2(resp, s.table.welcomeFor(sess, nonce, resumed))
	if err != nil {
		return nil
	}
	sendCipher := newUDPCipher(s2cKey)
	recvCipher := newUDPCipher(c2sKey)
	clear(c2sKey[:])
	clear(s2cKey[:])
	st := &udpPeerState{}
	st.initPacer(s.congestion, s.channels)
	remoteAddr := addrPortFromNetAddr(from)
	s.preAuth.addActive(remoteAddr.Addr())
	sess.link = &udpLink{
		addr:         from,
		remoteAddr:   remoteAddr,
		nonce:        nonce,
		helloHash:    helloHash,
		cookieWindow: window,
		body:         body,
		resumed:      resumed,
		welcome:      reply,
		sendCipher:   sendCipher,
		recvCipher:   recvCipher,
		state:        st,
		metrics:      udpLinkMetrics{lastPing: time.Now()},
		ipTracked:    true,
	}
	s.byNonce[nonce] = sess.id
	s.pruneNoncesLocked()
	s.rememberAdmittedLocked(nonce)
	return reply
}

// rememberAdmittedLocked records nonce as admitted until every cookie that could carry it has expired, and forgets nonces whose cookies have.
func (s *UDPServer) rememberAdmittedLocked(nonce [hsNonceSize]byte) {
	now := s.table.now()
	if len(s.admitted) >= 64 {
		for n, until := range s.admitted {
			if !now.Before(until) {
				delete(s.admitted, n)
			}
		}
	}
	s.admitted[nonce] = now.Add(2 * udpCookieWindow)
}

// pruneNoncesLocked forgets hello nonces of sessions that have gone or moved on, once they outnumber the sessions.
func (s *UDPServer) pruneNoncesLocked() {
	if len(s.byNonce) <= 2*len(s.table.sessions)+64 {
		return
	}
	for nonce, id := range s.byNonce {
		sess := s.table.sessions[id]
		if link, ok := linkOf(sess); !ok || link.nonce != nonce {
			delete(s.byNonce, nonce)
		}
	}
}

func linkOf(sess *session) (*udpLink, bool) {
	if sess == nil {
		return nil, false
	}
	link, ok := sess.link.(*udpLink)
	return link, ok
}

func (s *UDPServer) handleSealed(b []byte, from stdnet.Addr, plainBuf []byte) {
	hdr, ok := parseSealed(b)
	if !ok {
		return
	}
	s.mu.Lock()
	sess := s.table.sessions[hdr.peer]
	link, linked := linkOf(sess)
	if s.closed || !linked || !sess.connected || !sameUDPAddr(link.addr, from) || !link.recv.wouldAccept(hdr.seq) {
		s.mu.Unlock()
		return
	}
	pt, valid := link.recvCipher.open(plainBuf, udpDirClientToServer, b)
	if !valid {
		s.mu.Unlock()
		return
	}
	link.recv.accept(hdr.seq)
	link.metrics.recordRecv(hdr.seq, len(b))
	sess.lastSeen = s.table.now()
	now := time.Now()
	if link.state == nil {
		link.state = &udpPeerState{}
		link.state.initPacer(s.congestion, s.channels)
	}
	var replies [][]byte
	maxInflated := s.compression.effectiveMaxInflated(maxUDPPayloadSize)
	switch hdr.typ {
	case udpData:
		link.state.handleDataCompressed(hdr.ch, hdr.seq, pt, hdr.compressed, hdr.peer, s.channels, maxInflated, s.inbox.refuseDecompression, s.inbox.push)
	case udpFragment:
		link.state.handleFragmentCompressed(hdr.ch, pt, hdr.compressed, hdr.peer, s.channels, now, maxInflated, s.inbox.refuseDecompression, s.inbox.push)
	case udpReliable:
		peerID := hdr.peer
		link.state.handleReliableAt(
			hdr.ch,
			pt,
			hdr.compressed,
			peerID,
			s.channels,
			now,
			maxInflated,
			s.inbox.refuseDecompression,
			func() bool { return s.inbox.hasReliableRoom(peerID) },
			s.inbox.admit,
		)
		replies = link.state.pollSend(now, udpDirServerToClient, sess.id, udpServerData, udpServerReliable, udpServerFragment, udpServerPacked, &link.sendSeq, &link.sendCipher)
		if acks := link.state.flushIdleAcks(now, udpDirServerToClient, sess.id, udpServerAck, &link.sendSeq, &link.sendCipher); len(acks) > 0 {
			replies = append(replies, acks...)
		}
	case udpAck:
		if !hdr.compressed {
			if res := link.state.handleAck(hdr.ch, hdr.seq, pt, s.channels, now); res.hasRTT && !s.customClock {
				link.metrics.rtt.sample(res.lastRTT)
			}
			replies = link.state.pollSend(now, udpDirServerToClient, sess.id, udpServerData, udpServerReliable, udpServerFragment, udpServerPacked, &link.sendSeq, &link.sendCipher)
		}
	case udpPacked:
		if !hdr.compressed {
			peerID := hdr.peer
			if rtt, hasRTT := link.state.handlePacked(
				hdr.seq,
				pt,
				peerID,
				s.channels,
				now,
				maxInflated,
				udpData,
				udpReliable,
				udpFragment,
				s.inbox.refuseDecompression,
				func() bool { return s.inbox.hasReliableRoom(peerID) },
				s.inbox.admit,
			); hasRTT && !s.customClock {
				link.metrics.rtt.sample(rtt)
			}
			replies = link.state.pollSend(now, udpDirServerToClient, sess.id, udpServerData, udpServerReliable, udpServerFragment, udpServerPacked, &link.sendSeq, &link.sendCipher)
			if acks := link.state.flushIdleAcks(now, udpDirServerToClient, sess.id, udpServerAck, &link.sendSeq, &link.sendCipher); len(acks) > 0 {
				replies = append(replies, acks...)
			}
		}
	case udpPing:
		if !hdr.compressed && (len(pt) == 0 || len(pt) == pingPayloadSize) {
			if seq, ok := nextSeq(&link.sendSeq); ok {
				replies = append(replies, link.sendCipher.seal(nil, udpDirServerToClient, udpPong, sess.id, seq, ChannelUnreliable, pt))
			}
		}
	case udpClientPong:
		if !hdr.compressed {
			if tok, ok := decodeUDPPingPayload(pt); ok {
				if rtt, matched := link.metrics.pings.match(tok, time.Now()); matched {
					link.metrics.rtt.sample(rtt)
					link.state.rate.onRTT(now, rtt)
				}
			}
		}
	case udpBye:
		if !hdr.compressed {
			delete(s.byNonce, link.nonce)
			s.table.leave(sess)
		}
	}
	for _, dg := range replies {
		link.metrics.recordSent(len(dg))
	}
	s.mu.Unlock()
	s.notify()
	for _, dg := range replies {
		_, _ = s.conn.WriteTo(dg, from)
	}
}

// notify wakes a waiter on changed without blocking.
func (s *UDPServer) notify() {
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

// Send encrypts and authenticates payload with the client's server-to-client ChaCha20-Poly1305 key and sends it to the client (or all connected clients when to == PeerBroadcast). It supports ChannelReliableOrdered (and extra reliable lanes configured via Auth.Channels or SetChannelConfig), ChannelUnreliable, and ChannelUnreliableSequenced, splitting payloads larger than ChannelConfig.MTU into numbered fragments. It returns ErrInvalidPacket for an undeclared channel, ErrPayloadTooLarge above maxUDPPayloadSize, ErrReliableBacklog when a client's reliable window is full, ErrDisconnected for a client inside its grace period, ErrUnknownPeer for an ID with no session, and ErrSequenceExhausted if the session's 32-bit sequence counter would wrap.
func (s *UDPServer) Send(to PeerID, ch Channel, payload []byte) error {
	if len(payload) > maxUDPPayloadSize {
		return ErrPayloadTooLarge
	}
	wirePayload := payload
	compressed := false
	if s.compEnabled.Load() {
		s.mu.Lock()
		compCfg := s.compression
		s.mu.Unlock()
		wirePayload, compressed = compressForTransport(compCfg, payload)
	}
	type target struct {
		addr   stdnet.Addr
		dgrams [][]byte
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	if s.err != nil {
		err := s.err
		s.mu.Unlock()
		return err
	}
	if !s.channels.allowsChannel(ch) {
		s.mu.Unlock()
		return ErrInvalidPacket
	}
	var ids []PeerID
	if to == PeerBroadcast {
		ids = s.table.connectedIDs()
	} else {
		if err := s.table.sendable(to); err != nil {
			s.mu.Unlock()
			return err
		}
		ids = []PeerID{to}
	}
	now := time.Now()
	var firstErr error
	targets := make([]target, 0, len(ids))
	for _, id := range ids {
		sess := s.table.sessions[id]
		link := sess.link.(*udpLink)
		if link.state == nil {
			link.state = &udpPeerState{}
			link.state.initPacer(s.congestion, s.channels)
		}
		if err := link.state.enqueueSend(ch, wirePayload, compressed, s.channels, &link.sendSeq); err != nil {
			if to != PeerBroadcast {
				s.mu.Unlock()
				return err
			}
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		dgrams := link.state.pollSend(
			now,
			udpDirServerToClient,
			id,
			udpServerData,
			udpServerReliable,
			udpServerFragment,
			udpServerPacked,
			&link.sendSeq,
			&link.sendCipher,
		)
		for _, dg := range dgrams {
			link.metrics.recordSent(len(dg))
		}
		if len(dgrams) > 0 {
			targets = append(targets, target{addr: link.addr, dgrams: dgrams})
		}
	}
	s.mu.Unlock()

	for _, t := range targets {
		for _, dg := range t.dgrams {
			if _, err := s.conn.WriteTo(dg, t.addr); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

// prepareKickLocked removes link's hello nonce and seals udpKickCopies kick datagrams for peer.
func (s *UDPServer) prepareKickLocked(peer PeerID, link *udpLink, reason string) (stdnet.Addr, [][]byte) {
	if link == nil {
		return nil, nil
	}
	delete(s.byNonce, link.nonce)
	payload := []byte(reason)
	dgrams := make([][]byte, 0, udpKickCopies)
	for range udpKickCopies {
		seq, ok := nextSeq(&link.sendSeq)
		if !ok {
			break
		}
		dgrams = append(dgrams, link.sendCipher.seal(nil, udpDirServerToClient, udpKick, peer, seq, ChannelUnreliable, payload))
	}
	return link.addr, dgrams
}

// SetDraining switches the server into draining mode: new handshakes are refused with RejectMaintenance, reason ("draining" when empty), and retryAfter, while already-connected peers keep their sessions and dropped peers may still resume within their grace period. Calling it again updates the reason and retry hint.
func (s *UDPServer) SetDraining(reason string, retryAfter time.Duration) {
	s.mu.Lock()
	s.table.setDraining(reason, retryAfter)
	s.mu.Unlock()
}

// Kick ends peer's session now: a connected client receives the reason in an encrypted kick datagram, sent udpKickCopies times since UDP may drop it, and the session's resume secret is gone, so the client's Reconnect cannot resume it and joins as a new peer only if Auth.Verify accepts its token again. NextEvent reports PeerLeft with the reason. It returns ErrUnknownPeer for an ID with no session (including a handshake still in Verify) and ErrClosed once the server is closed. A peer inside its grace period gets no datagram; its next datagram simply finds no session.
func (s *UDPServer) Kick(peer PeerID, reason string) error {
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
	var addr stdnet.Addr
	var dgrams [][]byte
	if link, ok := sess.link.(*udpLink); ok && sess.connected {
		addr, dgrams = s.prepareKickLocked(sess.id, link, reason)
	}
	s.table.leaveReason(sess, reason)
	s.mu.Unlock()
	for _, dgram := range dgrams {
		_, _ = s.conn.WriteTo(dgram, addr)
	}
	s.notify()
	return nil
}

// ExtendGrace gives peer's session a grace period of at least d from its drop, clamped to Auth.MaxGracePeriod when that is nonzero. A game calls it to keep one peer's seat longer than Auth.GracePeriod, for example a ranked match that allows a dropped player more time to come back. Called while the peer is connected, it sets the window for its next drop; called inside its grace period, it extends the current one. It never shortens a window, and a non-positive d does nothing. ExtendGrace returns ErrUnknownPeer for an ID with no session (including a handshake still in Verify) and ErrClosed once the server is closed.
func (s *UDPServer) ExtendGrace(peer PeerID, d time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	return s.table.extendGrace(peer, d)
}

// SetInboxLimits bounds the packets the server keeps until Recv takes them (see InboxLimits).
func (s *UDPServer) SetInboxLimits(l InboxLimits) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inbox.setLimits(l)
}

// InboxStats reports what the server's inbox holds and what its limits dropped or warned about.
func (s *UDPServer) InboxStats() InboxStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inbox.stats()
}

// LinkStats reports the per-peer RTT, RTT variance, sequence-gap packet loss, and byte/packet counters for a connected client.
func (s *UDPServer) LinkStats(peer PeerID) (LinkStats, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return LinkStats{}, false
	}
	sess := s.table.sessions[peer]
	if sess == nil || !sess.connected {
		return LinkStats{}, false
	}
	link, ok := linkOf(sess)
	if !ok {
		return LinkStats{}, false
	}
	st := link.metrics.linkStats()
	if link.state != nil {
		st.SendRate = link.state.sendRate()
		st.QueuedBytes = link.state.queuedBytes()
		st.DrainTime = link.state.drainTime()
	}
	return st, true
}

// RemoteAddr returns the canonical remote address and port of a connected UDP client, or (netip.AddrPort{}, false) when peer is unknown, inside its grace period, still in Verify, or after Close.
func (s *UDPServer) RemoteAddr(peer PeerID) (netip.AddrPort, bool) {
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
	link, ok := linkOf(sess)
	if !ok || !link.remoteAddr.IsValid() {
		return netip.AddrPort{}, false
	}
	return link.remoteAddr, true
}

var _ AddrReporter = (*UDPServer)(nil)

// Recv pops the next authenticated and decrypted packet without blocking.
func (s *UDPServer) Recv() (Packet, bool) {
	s.mu.Lock()
	pkt, ok := s.inbox.pop()
	var ackAddr stdnet.Addr
	var ackDgrams [][]byte
	if ok && pkt.Channel.isReliable() && !s.closed {
		if sess := s.table.sessions[pkt.From]; sess != nil && sess.connected {
			if link, linked := linkOf(sess); linked && link.state != nil {
				if ln := link.state.lanes[pkt.Channel]; ln != nil && len(ln.stream.ooo) > 0 {
					peerID := pkt.From
					maxBytes := s.channels.maxReassemblyBytes()
					maxInflated := s.compression.effectiveMaxInflated(maxUDPPayloadSize)
					now := time.Now()
					ln.stream.drainBufferedFlagsAt(now, func(_ uint32, segBody []byte, segFlags byte, fromOOO bool) bool {
						return link.state.deliverReliableSegment(pkt.Channel, ln, peerID, segBody, segFlags, fromOOO, maxBytes, maxInflated, s.inbox.refuseDecompression, func() bool { return s.inbox.hasReliableRoom(peerID) }, s.inbox.admit)
					})
					if next, mask, ready := ln.stream.takeAck(); ready {
						if seq, seqOK := nextSeq(&link.sendSeq); seqOK {
							ackAddr = link.addr
							dg := link.sendCipher.seal(nil, udpDirServerToClient, udpServerAck, peerID, seq, pkt.Channel, encodeUDPAckPayload(next, mask))
							link.metrics.recordSent(len(dg))
							ackDgrams = append(ackDgrams, dg)
						}
					}
				}
			}
		}
	}
	s.mu.Unlock()
	for _, dg := range ackDgrams {
		_, _ = s.conn.WriteTo(dg, ackAddr)
	}
	return pkt, ok
}

// NextEvent pops the next join, drop, resume or leave without blocking, after dropping clients silent for Auth.IdleTimeout and ending sessions whose grace period has passed.
func (s *UDPServer) NextEvent() (PeerEvent, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.table.expire(s.table.now())
	return s.table.popEvent()
}

// LocalID returns the server's PeerID.
func (s *UDPServer) LocalID() PeerID {
	return s.serverID
}

// Err returns why the server stopped receiving: ErrReceiveFailed wrapping the socket's error. Send returns the same error from then on, and clients time out as their datagrams go unread, so a game should close the server and listen again. It is nil while the server receives, and after Close. Errors about a single datagram, such as an ICMP port unreachable for an earlier send, do not stop it.
func (s *UDPServer) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// Peers returns the sorted IDs of connected clients. Clients inside their grace period are left out.
func (s *UDPServer) Peers() []PeerID {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.table.expire(s.table.now())
	return s.table.connectedIDs()
}

// Account returns the account Auth.Identify bound to peer's live or grace-period session. It returns ("", false) for anonymous peers, unknown peers, handshakes still in Identify, or after Close.
func (s *UDPServer) Account(peer PeerID) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return "", false
	}
	s.table.expire(s.table.now())
	return s.table.accountOf(peer)
}

// PeerByAccount returns the PeerID of the live or grace-period session bound to account by Auth.Identify. It returns (0, false) for an empty account, an account with no session, or after Close.
func (s *UDPServer) PeerByAccount(account string) (PeerID, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, false
	}
	s.table.expire(s.table.now())
	return s.table.peerByAccount(account)
}

// Close closes the UDP socket.
func (s *UDPServer) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.err = nil
	if s.stop != nil {
		close(s.stop)
	}
	s.mu.Unlock()
	return s.conn.Close()
}

// UDPClient is a native UDP Transport connected to a UDPServer. DialUDP authenticates the server and derives directional ChaCha20-Poly1305 session keys using a Noise NK handshake against the server's static X25519 public key. It supports ChannelReliableOrdered (plus extra reliable lanes via DialOptions.Channels or SetChannelConfig), ChannelUnreliable, and ChannelUnreliableSequenced, fragmenting payloads above ChannelConfig.MTU (default 1200 bytes) into numbered datagrams. The client pings the server while idle and reports itself disconnected when the server stays silent for 10 seconds; Reconnect runs a fresh Noise NK handshake to rekey the session and resume with the same ID within the server's grace period. DialUDPResume does the same from a stored ResumeToken after the client object is gone.
type UDPClient struct {
	addr             string
	serverKey        *ecdh.PublicKey
	token            []byte
	clientVersion    string
	handshakeTimeout time.Duration

	dialMu sync.Mutex // serializes Reconnect

	mu           sync.Mutex
	conn         stdnet.Conn
	stop         chan struct{}
	localID      PeerID
	serverID     PeerID
	channels     ChannelConfig
	congestion   CongestionConfig
	compression  CompressionConfig
	compEnabled  atomic.Bool
	sendCipher   udpCipher
	recvCipher   udpCipher
	sendSeq      uint32
	recv         replayWindow
	peer         *udpPeerState
	metrics      udpLinkMetrics
	pingInterval time.Duration
	lastSend     time.Time
	lastRecv     time.Time
	state        ConnState
	err          error
	resume       resumeState
	resumed      bool
	inbox        packetQueue
	changed      chan struct{}

	// admissions counts handshakes that admitted the client as a new peer rather than resuming, so a RelayTransport can tell its relay session was lost even when the new ID equals the old one.
	admissions uint64
	// resumes counts handshakes that resumed an existing session, so a Router can resend pending RPC requests even when Reconnect finishes between Poll ticks.
	resumes uint64
}

// DialUDP connects to the UDPServer at addr, authenticates it with its static X25519 public key serverKey using Noise NK, presents token encrypted in the handshake, and returns once the server accepts it. The server assigns the client's ID, which LocalID reports. A missing or non-X25519 serverKey returns ErrInvalidKey; a refusal returns a *RejectError that matches ErrRejected.
func DialUDP(addr string, serverKey *ecdh.PublicKey, token []byte) (*UDPClient, error) {
	return dialUDP(addr, serverKey, DialOptions{Token: token}, udpHandshakeTimeout)
}

// DialUDPWith is DialUDP taking the client's options, so it can report its build string and resume a session with a resume token.
func DialUDPWith(addr string, serverKey *ecdh.PublicKey, o DialOptions) (*UDPClient, error) {
	var res resumeState
	if o.Resume != "" {
		r, err := decodeResumeToken(o.Resume)
		if err != nil {
			return nil, err
		}
		res = r
	}
	return dialUDPResume(addr, serverKey, o, res, udpHandshakeTimeout)
}

// DialUDPResume is DialUDP for a client that stored a ResumeToken, for example across an app restart. Within the server's grace period it resumes the session, keeping the peer ID, and Resumed reports true. Past it, or when the server replaced the token's secret, the handshake is a fresh join that Auth.Verify checks as usual. A malformed token returns ErrInvalidResumeToken without dialing.
func DialUDPResume(addr string, serverKey *ecdh.PublicKey, token []byte, resume string) (*UDPClient, error) {
	r, err := decodeResumeToken(resume)
	if err != nil {
		return nil, err
	}
	return dialUDPResume(addr, serverKey, DialOptions{Token: token}, r, udpHandshakeTimeout)
}

func dialUDP(addr string, serverKey *ecdh.PublicKey, o DialOptions, timeout time.Duration) (*UDPClient, error) {
	return dialUDPResume(addr, serverKey, o, resumeState{}, timeout)
}

func dialUDPResume(addr string, serverKey *ecdh.PublicKey, o DialOptions, resume resumeState, timeout time.Duration) (*UDPClient, error) {
	if err := validateX25519PublicKey(serverKey); err != nil {
		return nil, err
	}
	if len(o.Token) > MaxTokenSize {
		return nil, ErrTokenTooLarge
	}
	if err := o.Compression.Validate(); err != nil {
		return nil, err
	}
	if timeout <= 0 {
		timeout = udpHandshakeTimeout
	}
	c := &UDPClient{
		addr:             addr,
		serverKey:        serverKey,
		token:            slices.Clone(o.Token),
		clientVersion:    o.ClientVersion,
		handshakeTimeout: timeout,
		channels:         o.Channels,
		congestion:       o.Congestion,
		compression:      o.Compression,
		resume:           resume,
		changed:          make(chan struct{}, 1),
	}
	c.compEnabled.Store(o.Compression.Enabled)
	if err := c.connect(); err != nil {
		return nil, err
	}
	return c, nil
}

// SetChannelConfig updates the client's reliable lane count, UDP MTU, and per-peer reassembly cap.
func (c *UDPClient) SetChannelConfig(cfg ChannelConfig) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.channels = cfg
	if c.peer != nil {
		c.peer.reconfigurePacer(c.congestion, c.channels)
	}
}

// ChannelConfig returns the client's active channel and fragmentation configuration.
func (c *UDPClient) ChannelConfig() ChannelConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.channels
}

// SetCongestionConfig updates the client's send-rate bounds, initial rate, MTU, and over-budget unreliable policy.
func (c *UDPClient) SetCongestionConfig(cfg CongestionConfig) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.congestion = cfg
	if c.peer != nil {
		c.peer.reconfigurePacer(c.congestion, c.channels)
	}
}

// CongestionConfig returns the client's active congestion control configuration.
func (c *UDPClient) CongestionConfig() CongestionConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.congestion
}

// SetCompression updates the client's opt-in per-packet deflate compression settings and decompression cap. Even when Enabled is false, UDPClient still inflates compressed packets from the server up to MaxInflated (capped at maxUDPPayloadSize).
func (c *UDPClient) SetCompression(cfg CompressionConfig) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	c.mu.Lock()
	c.compression = cfg
	c.compEnabled.Store(cfg.Enabled)
	c.mu.Unlock()
	return nil
}

// ResumeToken returns an opaque credential for the current session, empty before the first welcome on a fresh join. A client created with DialUDPResume reports the stored token until the first welcome replaces it. Store it after every handshake, because each one replaces the secret it carries, treat it like a password, and clear it after Close. DialUDPResume presents it.
func (c *UDPClient) ResumeToken() string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.resume.peer == 0 {
		return ""
	}
	return encodeResumeToken(c.resume)
}

// Reconnect drops the current socket without a goodbye, opens a new one and runs a fresh Noise NK handshake to rekey the session and reset sequence numbers: within the server's grace period the client keeps its ID, and Resumed reports true. Past it, the server admits the client as a new peer when its token is still valid, and LocalID changes.
func (c *UDPClient) Reconnect() error {
	c.dialMu.Lock()
	defer c.dialMu.Unlock()
	c.mu.Lock()
	if c.state == ConnClosed {
		c.mu.Unlock()
		return ErrClosed
	}
	old := c.detachLocked()
	c.state = ConnConnecting
	c.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	return c.connect()
}

// detachLocked forgets the current socket and stops its keepalive, returning the socket for the caller to close.
func (c *UDPClient) detachLocked() stdnet.Conn {
	old := c.conn
	if c.stop != nil {
		close(c.stop)
		c.stop = nil
	}
	c.conn = nil
	return old
}

func (c *UDPClient) connect() error {
	c.mu.Lock()
	if c.state == ConnClosed {
		c.mu.Unlock()
		return ErrClosed
	}
	res := c.resume
	c.mu.Unlock()

	conn, err := stdnet.Dial("udp", c.addr)
	if err != nil {
		return c.fail(err)
	}
	w, c2sKey, s2cKey, initialRTT, hasInitialRTT, err := udpHandshake(conn, c.serverKey, c.token, c.clientVersion, res, c.handshakeTimeout)
	if err != nil {
		_ = conn.Close()
		return c.fail(err)
	}
	_ = conn.SetReadDeadline(time.Time{})

	sendCipher := newUDPCipher(c2sKey)
	recvCipher := newUDPCipher(s2cKey)
	clear(c2sKey[:])
	clear(s2cKey[:])

	c.mu.Lock()
	if c.state == ConnClosed {
		c.mu.Unlock()
		_ = conn.Close()
		return ErrClosed
	}
	now := time.Now()
	stop := make(chan struct{})
	c.conn, c.stop = conn, stop
	c.localID, c.serverID = w.peer, w.server
	c.sendCipher, c.recvCipher = sendCipher, recvCipher
	c.sendSeq, c.recv = 0, replayWindow{}
	p := &udpPeerState{}
	p.initPacer(c.congestion, c.channels)
	if hasInitialRTT {
		p.rate.onRTT(now, initialRTT)
	}
	c.peer = p
	c.metrics = udpLinkMetrics{lastPing: now}
	if hasInitialRTT {
		c.metrics.rtt.sample(initialRTT)
	}
	c.lastSend, c.lastRecv = now, now
	c.resume = resumeState{peer: w.peer, secret: w.secret}
	c.resumed = w.resumed
	if w.resumed {
		c.resumes++
	} else {
		c.admissions++
	}
	c.state, c.err = ConnOpen, nil
	c.mu.Unlock()
	go c.readLoop(conn)
	go c.keepAlive(conn, stop)
	return nil
}

// udpHandshake asks the server for a cookie, then sends the Noise NK hello carrying it, resending each datagram until the server answers with a valid welcome or reject or the handshake times out. A new cookie for the same nonce, sent when the server no longer accepts the old one, replaces the hello with one carrying it.
func udpHandshake(conn stdnet.Conn, serverKey *ecdh.PublicKey, token []byte, clientVersion string, res resumeState, timeout time.Duration) (w welcome, c2sKey, s2cKey [32]byte, initialRTT time.Duration, hasInitialRTT bool, err error) {
	h, err := newHello(token, res, clientVersion)
	if err != nil {
		return w, c2sKey, s2cKey, 0, false, err
	}
	dgram := encodeUDPCookieRequest(h.nonce)
	var cookie [udpCookieSize]byte
	var init *noiseNKInitiator
	if timeout <= 0 {
		timeout = udpHandshakeTimeout
	}
	deadline := time.Now().Add(timeout)
	buf := make([]byte, 2048)
	retry := min(udpHelloRetry, timeout)
	cookieAttempts := 0
	var cookieSentAt time.Time
	for {
		if init == nil {
			cookieAttempts++
			if cookieAttempts == 1 {
				cookieSentAt = time.Now()
			}
		}
		if _, err := conn.Write(dgram); err != nil {
			return w, c2sKey, s2cKey, 0, false, err
		}
		wait := time.Now().Add(retry)
		if wait.After(deadline) {
			wait = deadline
		}
		_ = conn.SetReadDeadline(wait)
		rebuilt := false
		for !rebuilt {
			n, err := conn.Read(buf)
			if err != nil {
				var ne stdnet.Error
				if errors.As(err, &ne) && ne.Timeout() {
					break
				}
				return w, c2sKey, s2cKey, 0, false, err
			}
			if n == 0 {
				continue
			}
			switch {
			case buf[0] == hsCookie:
				c, ok := decodeUDPCookie(buf[:n], h.nonce)
				if !ok || (init != nil && c == cookie) {
					continue
				}
				if init == nil && cookieAttempts == 1 && !cookieSentAt.IsZero() {
					if rtt := time.Since(cookieSentAt); rtt >= 0 {
						initialRTT = rtt
						hasInitialRTT = true
					}
				}
				cookie = c
				if dgram, init, err = encodeUDPHelloV2(serverKey, h, cookie); err != nil {
					return w, c2sKey, s2cKey, 0, false, err
				}
				rebuilt = true
			case buf[0] == hsWelcome || buf[0] == hsReject:
				// Before the cookie only a cleartext version rejection, from a server that speaks another version, can answer.
				if init == nil && (buf[0] != hsReject || n < 2 || buf[1] != hsVersion) {
					continue
				}
				w, c2sKey, s2cKey, err = acceptUDPServerHandshakeV2(init, h.nonce, buf[:n])
				if errors.Is(err, ErrInvalidPacket) {
					continue // a late reply to an earlier dial, or an unauthenticated/forged datagram
				}
				return w, c2sKey, s2cKey, initialRTT, hasInitialRTT, err
			}
		}
		if !time.Now().Before(deadline) {
			return w, c2sKey, s2cKey, 0, false, fmt.Errorf("net: udp handshake with %s timed out", conn.RemoteAddr())
		}
		if !rebuilt {
			retry = min(2*retry, time.Second)
		}
	}
}

func (c *UDPClient) fail(err error) error {
	c.mu.Lock()
	if c.state != ConnClosed {
		c.state, c.err = ConnDisconnected, err
	}
	c.mu.Unlock()
	return err
}

func (c *UDPClient) readLoop(conn stdnet.Conn) {
	buf := make([]byte, 65535)
	plainBuf := make([]byte, 0, 65535)
	for {
		n, err := conn.Read(buf)
		if err != nil {
			// The client's socket is connected, so an ICMP port unreachable, for example while the server restarts, comes back as ECONNREFUSED on the next read. It concerns one datagram: keep reading and let keepAlive's idle timeout decide whether the server is gone.
			if udpReadRetry(err) {
				continue
			}
			c.lost(conn, fmt.Errorf("%w: %w", ErrDisconnected, err))
			return
		}
		b := buf[:n]
		hdr, ok := parseSealed(b)
		if !ok || (hdr.typ != udpServerData && hdr.typ != udpServerReliable && hdr.typ != udpServerAck && hdr.typ != udpServerFragment && hdr.typ != udpPong && hdr.typ != udpServerPing && hdr.typ != udpKick && hdr.typ != udpServerPacked) {
			continue
		}
		c.mu.Lock()
		if c.conn != conn || c.state != ConnOpen || hdr.peer != c.localID || !c.recv.wouldAccept(hdr.seq) {
			c.mu.Unlock()
			continue
		}
		pt, valid := c.recvCipher.open(plainBuf, udpDirServerToClient, b)
		if !valid {
			c.mu.Unlock()
			continue
		}
		c.recv.accept(hdr.seq)
		c.metrics.recordRecv(hdr.seq, len(b))
		now := time.Now()
		c.lastRecv = now
		if hdr.typ == udpKick {
			if hdr.compressed {
				c.mu.Unlock()
				continue
			}
			c.mu.Unlock()
			// The server removed the session: the kick's reason replaces the idle timeout as the cause.
			c.lost(conn, &KickError{Reason: string(pt)})
			return
		}
		if c.peer == nil {
			c.peer = &udpPeerState{}
			c.peer.initPacer(c.congestion, c.channels)
		}
		var replies [][]byte
		maxInflated := c.compression.effectiveMaxInflated(maxUDPPayloadSize)
		switch hdr.typ {
		case udpServerData:
			c.peer.handleDataCompressed(hdr.ch, hdr.seq, pt, hdr.compressed, c.serverID, c.channels, maxInflated, c.inbox.refuseDecompression, c.inbox.push)
		case udpServerFragment:
			c.peer.handleFragmentCompressed(hdr.ch, pt, hdr.compressed, c.serverID, c.channels, now, maxInflated, c.inbox.refuseDecompression, c.inbox.push)
		case udpServerReliable:
			c.peer.handleReliableAt(
				hdr.ch,
				pt,
				hdr.compressed,
				c.serverID,
				c.channels,
				now,
				maxInflated,
				c.inbox.refuseDecompression,
				nil,
				func(p Packet) bool { c.inbox.push(p); return true },
			)
			replies = c.peer.pollSend(now, udpDirClientToServer, c.localID, udpData, udpReliable, udpFragment, udpPacked, &c.sendSeq, &c.sendCipher)
			if acks := c.peer.flushIdleAcks(now, udpDirClientToServer, c.localID, udpAck, &c.sendSeq, &c.sendCipher); len(acks) > 0 {
				replies = append(replies, acks...)
			}
		case udpServerAck:
			if !hdr.compressed {
				if res := c.peer.handleAck(hdr.ch, hdr.seq, pt, c.channels, now); res.hasRTT {
					c.metrics.rtt.sample(res.lastRTT)
				}
				replies = c.peer.pollSend(now, udpDirClientToServer, c.localID, udpData, udpReliable, udpFragment, udpPacked, &c.sendSeq, &c.sendCipher)
			}
		case udpServerPacked:
			if !hdr.compressed {
				if rtt, hasRTT := c.peer.handlePacked(
					hdr.seq,
					pt,
					c.serverID,
					c.channels,
					now,
					maxInflated,
					udpServerData,
					udpServerReliable,
					udpServerFragment,
					c.inbox.refuseDecompression,
					nil,
					func(p Packet) bool { c.inbox.push(p); return true },
				); hasRTT {
					c.metrics.rtt.sample(rtt)
				}
				replies = c.peer.pollSend(now, udpDirClientToServer, c.localID, udpData, udpReliable, udpFragment, udpPacked, &c.sendSeq, &c.sendCipher)
				if acks := c.peer.flushIdleAcks(now, udpDirClientToServer, c.localID, udpAck, &c.sendSeq, &c.sendCipher); len(acks) > 0 {
					replies = append(replies, acks...)
				}
			}
		case udpPong:
			if !hdr.compressed {
				if tok, ok := decodeUDPPingPayload(pt); ok {
					if rtt, matched := c.metrics.pings.match(tok, now); matched {
						c.metrics.rtt.sample(rtt)
						c.peer.rate.onRTT(now, rtt)
					}
				}
			}
		case udpServerPing:
			if !hdr.compressed && (len(pt) == 0 || len(pt) == pingPayloadSize) {
				if seq, ok := nextSeq(&c.sendSeq); ok {
					replies = append(replies, c.sendCipher.seal(nil, udpDirClientToServer, udpClientPong, c.localID, seq, ChannelUnreliable, pt))
				}
			}
		}
		if len(replies) > 0 {
			c.lastSend = now
			for _, dg := range replies {
				c.metrics.recordSent(len(dg))
			}
		}
		c.mu.Unlock()
		c.notify()
		for _, dg := range replies {
			_, _ = conn.Write(dg)
		}
	}
}

// lost marks the client disconnected if conn is still its socket.
func (c *UDPClient) lost(conn stdnet.Conn, cause error) {
	c.mu.Lock()
	current := c.conn == conn
	if current {
		c.detachLocked()
		if c.state == ConnOpen {
			c.state, c.err = ConnDisconnected, cause
		}
	}
	c.mu.Unlock()
	if current {
		_ = conn.Close()
	}
	c.notify()
}

// keepAlive drives reliable retransmissions, pings the server while the client is idle, and gives up on a server that stays silent.
func (c *UDPClient) keepAlive(conn stdnet.Conn, stop chan struct{}) {
	ticker := time.NewTicker(udpRetransmitTick)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case now := <-ticker.C:
			c.mu.Lock()
			if c.conn != conn {
				c.mu.Unlock()
				return
			}
			if now.Sub(c.lastRecv) >= udpClientIdle {
				c.mu.Unlock()
				c.lost(conn, fmt.Errorf("%w: server silent for %v", ErrDisconnected, udpClientIdle))
				return
			}
			var out [][]byte
			if c.peer != nil {
				maxInflated := c.compression.effectiveMaxInflated(maxUDPPayloadSize)
				out = c.peer.pumpPaced(
					c.serverID,
					c.channels,
					now,
					udpDirClientToServer,
					c.localID,
					udpData,
					udpReliable,
					udpFragment,
					udpAck,
					udpPacked,
					&c.sendSeq,
					&c.sendCipher,
					maxInflated,
					c.inbox.refuseDecompression,
					nil,
					func(p Packet) bool { c.inbox.push(p); return true },
				)
				if len(out) > 0 {
					c.lastSend = now
					for _, dg := range out {
						c.metrics.recordSent(len(dg))
					}
				}
			}
			pingEvery := c.pingInterval
			if pingEvery <= 0 {
				pingEvery = udpKeepAlive
			}
			if now.Sub(c.metrics.lastPing) >= pingEvery {
				if seq, ok := nextSeq(&c.sendSeq); ok {
					tok := c.metrics.pings.issue(now)
					dg := c.sendCipher.seal(nil, udpDirClientToServer, udpPing, c.localID, seq, ChannelUnreliable, encodeUDPPingPayload(tok))
					c.metrics.lastPing = now
					c.lastSend = now
					c.metrics.recordSent(len(dg))
					out = append(out, dg)
				}
			}
			c.mu.Unlock()
			if len(out) > 0 {
				c.notify()
			}
			for _, dg := range out {
				_, _ = conn.Write(dg)
			}
		}
	}
}

// notify wakes a waiter on changed without blocking.
func (c *UDPClient) notify() {
	select {
	case c.changed <- struct{}{}:
	default:
	}
}

// Send encrypts and authenticates payload with the client-to-server ChaCha20-Poly1305 key and sends it to the server. It supports ChannelReliableOrdered (and extra reliable lanes configured via DialOptions.Channels or SetChannelConfig), ChannelUnreliable, and ChannelUnreliableSequenced, splitting payloads above ChannelConfig.MTU into numbered fragments. It returns ErrInvalidPacket for an undeclared channel, ErrPayloadTooLarge above maxUDPPayloadSize, ErrReliableBacklog when the channel's reliable window is full, ErrDisconnected while the connection is down, and ErrSequenceExhausted once the 32-bit sequence counter would wrap (call Reconnect to rekey).
func (c *UDPClient) Send(to PeerID, ch Channel, payload []byte) error {
	if len(payload) > maxUDPPayloadSize {
		return ErrPayloadTooLarge
	}
	wirePayload := payload
	compressed := false
	if c.compEnabled.Load() {
		c.mu.Lock()
		compCfg := c.compression
		c.mu.Unlock()
		wirePayload, compressed = compressForTransport(compCfg, payload)
	}
	c.mu.Lock()
	switch {
	case c.state == ConnClosed:
		c.mu.Unlock()
		return ErrClosed
	case c.state != ConnOpen || c.conn == nil:
		c.mu.Unlock()
		return ErrDisconnected
	case to != PeerBroadcast && to != c.serverID:
		c.mu.Unlock()
		return ErrUnknownPeer
	}
	if !c.channels.allowsChannel(ch) {
		c.mu.Unlock()
		return ErrInvalidPacket
	}
	if c.peer == nil {
		c.peer = &udpPeerState{}
		c.peer.initPacer(c.congestion, c.channels)
	}
	now := time.Now()
	if err := c.peer.enqueueSend(ch, wirePayload, compressed, c.channels, &c.sendSeq); err != nil {
		c.mu.Unlock()
		return err
	}
	dgrams := c.peer.pollSend(
		now,
		udpDirClientToServer,
		c.localID,
		udpData,
		udpReliable,
		udpFragment,
		udpPacked,
		&c.sendSeq,
		&c.sendCipher,
	)
	if len(dgrams) > 0 {
		c.lastSend = now
		for _, dg := range dgrams {
			c.metrics.recordSent(len(dg))
		}
	}
	conn := c.conn
	c.mu.Unlock()
	for _, dg := range dgrams {
		if _, err := conn.Write(dg); err != nil {
			return err
		}
	}
	return nil
}

// SetInboxLimits bounds the packets the client keeps until Recv takes them (see InboxLimits).
func (c *UDPClient) SetInboxLimits(l InboxLimits) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.inbox.setLimits(l)
}

// InboxStats reports what the client's inbox holds and what its limits dropped or warned about.
func (c *UDPClient) InboxStats() InboxStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.inbox.stats()
}

// LinkStats reports the client's measured RTT, RTT variance, sequence-gap packet loss, and byte/packet counters to the server.
func (c *UDPClient) LinkStats(peer PeerID) (LinkStats, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state != ConnOpen || peer != c.serverID {
		return LinkStats{}, false
	}
	st := c.metrics.linkStats()
	if c.peer != nil {
		st.SendRate = c.peer.sendRate()
		st.QueuedBytes = c.peer.queuedBytes()
		st.DrainTime = c.peer.drainTime()
	}
	return st, true
}

// Recv pops the next authenticated and decrypted packet from the server without blocking.
func (c *UDPClient) Recv() (Packet, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.inbox.pop()
}

// LocalID returns the PeerID the server assigned this client.
func (c *UDPClient) LocalID() PeerID {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.localID
}

// Peers returns the server's PeerID, or nil while disconnected or closed.
func (c *UDPClient) Peers() []PeerID {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state != ConnOpen {
		return nil
	}
	return []PeerID{c.serverID}
}

// State returns the connection state.
func (c *UDPClient) State() ConnState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

// Err returns why the client is disconnected: a *RejectError, a handshake timeout, or ErrDisconnected wrapping the cause. It is nil while the connection is open.
func (c *UDPClient) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// Resumed reports whether the last handshake resumed an existing session, keeping the client's ID.
func (c *UDPClient) Resumed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.resumed
}

// relayAdmissions counts the handshakes that admitted the client as a new peer.
func (c *UDPClient) relayAdmissions() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.admissions
}

// rpcResumes counts the handshakes that resumed an existing session.
func (c *UDPClient) rpcResumes() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.resumes
}

// Close sends the server an authenticated goodbye, so it reports PeerLeft at once rather than holding the session for a reconnect, and closes the socket.
func (c *UDPClient) Close() error {
	c.mu.Lock()
	if c.state == ConnClosed {
		c.mu.Unlock()
		return nil
	}
	open := c.state == ConnOpen
	c.state = ConnClosed
	var bye []byte
	if open && c.conn != nil {
		if seq, ok := nextSeq(&c.sendSeq); ok {
			bye = c.sendCipher.seal(nil, udpDirClientToServer, udpBye, c.localID, seq, ChannelUnreliable, nil)
		}
	}
	conn := c.detachLocked()
	c.mu.Unlock()
	if conn == nil {
		return nil
	}
	if bye != nil {
		_, _ = conn.Write(bye)
	}
	return conn.Close()
}

// relayWake lets a Relay serving this server wait for packets and events instead of polling.
func (s *UDPServer) relayWake() <-chan struct{} {
	return s.changed
}
