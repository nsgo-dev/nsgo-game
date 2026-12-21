//go:build !js

package netplay

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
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
	defaultP2PPunchTimeout      = 5 * time.Second
	defaultP2PProbeInterval     = 50 * time.Millisecond
	defaultP2PKeepAliveInterval = time.Second
	defaultP2PIdleTimeout       = 10 * time.Second
	p2pByeCopies                = 3
)

// P2PConfig configures DialP2P for native UDP STUN discovery, simultaneous ICE-lite NAT hole-punching, and optional automatic fallback to RelayTransport.
type P2PConfig struct {
	// LocalID is this peer's non-zero PeerID in the match.
	LocalID PeerID
	// RemoteID is the target peer's non-zero PeerID (must differ from LocalID).
	RemoteID PeerID
	// Session optionally scopes signaling messages and key derivation to a room or match identifier.
	Session string
	// SessionToken is an optional shared secret bound into probe HMACs and ChaCha20-Poly1305 key derivation alongside the ephemeral X25519 exchange.
	SessionToken []byte
	// ListenAddr is the local UDP bind address used when Conn is nil; empty uses ":0".
	ListenAddr string
	// Conn is an optional caller-opened UDP PacketConn. When set, DialP2P uses it directly so STUN discovery and hole-punching share its NAT mapping, and takes ownership of closing it on Close, relay fallback, or dial failure.
	Conn stdnet.PacketConn
	// STUN configures RFC 5389 STUN reflexive-address discovery on the bound UDP socket. Leave Servers empty to skip STUN and use local/signaled candidates only.
	STUN STUNConfig
	// Signaler exchanges ephemeral X25519 public keys and ICE/UDP candidates out-of-band. Required.
	Signaler Signaler
	// DisableHostCandidates suppresses advertising local interface addresses so peers advertise only STUN server-reflexive candidates (useful for privacy or forcing traversal through NAT routers in tests).
	DisableHostCandidates bool
	// PunchTimeout bounds candidate exchange and simultaneous UDP hole-punching before failing or invoking RelayFallback; zero uses 5 seconds.
	PunchTimeout time.Duration
	// ProbeInterval sets how often authenticated connectivity probes are sent to each remote candidate during hole-punching; zero uses 50ms.
	ProbeInterval time.Duration
	// KeepAliveInterval sets how often encrypted keepalive pings are sent once direct UDP is established so NAT pinholes stay open; zero uses 1 second.
	KeepAliveInterval time.Duration
	// IdleTimeout disconnects a direct peer after this much silence; zero uses 10 seconds, negative disables idle timeout.
	IdleTimeout time.Duration
	// RelayFallback, when non-nil, is invoked automatically if direct hole-punching fails or times out (for example behind symmetric NATs) so P2PTransport transparently serves over a RelayTransport.
	RelayFallback func(ctx context.Context) (Transport, error)
	// Channels declares extra independent reliable ordered lanes and below-MTU fragmentation limits for the direct UDP path.
	Channels ChannelConfig
	// Congestion configures send-rate pacing, coalescing, and piggybacked ACKs for the direct UDP path.
	Congestion CongestionConfig
	// Compression configures opt-in per-packet deflate compression for the direct UDP path.
	Compression CompressionConfig
	// Inbox configures inbox limits for the direct UDP path (and is forwarded to RelayFallback when it implements InboxReporter).
	Inbox InboxLimits
}

// P2PTransport is a native peer-to-peer Transport established via RFC 5389 STUN discovery and simultaneous ICE-lite UDP NAT hole-punching (with deterministic controlling-peer candidate nomination), with transparent automatic fallback to a RelayTransport when direct traversal is blocked (such as behind symmetric NATs).
//
// On a direct path (Path() == PathDirect), every datagram is encrypted and authenticated with directional ChaCha20-Poly1305 keys derived from an ephemeral X25519 exchange, Session, and optional SessionToken, and supports ChannelReliableOrdered (plus extra reliable lanes via ChannelConfig), ChannelUnreliable, and ChannelUnreliableSequenced with below-MTU fragmentation, 64-bit SACK, congestion pacing, and keepalives that maintain NAT pinholes.
type P2PTransport struct {
	path          P2PPath
	localID       PeerID
	remoteID      PeerID
	localAddr     netip.AddrPort
	reflexiveAddr netip.AddrPort

	// Direct UDP path state (nil when path == PathRelay).
	conn              stdnet.PacketConn
	remoteAddr        stdnet.Addr
	remoteAddrPort    netip.AddrPort
	probeKey          [32]byte
	sendDir           uint32
	recvDir           uint32
	keepAliveInterval time.Duration
	idleTimeout       time.Duration
	stop              chan struct{}
	wg                sync.WaitGroup

	// Relay fallback transport (nil when path == PathDirect).
	relay Transport

	mu          sync.Mutex
	state       ConnState
	err         error
	channels    ChannelConfig
	congestion  CongestionConfig
	compression CompressionConfig
	compEnabled atomic.Bool
	sendCipher  udpCipher
	recvCipher  udpCipher
	sendSeq     uint32
	recv        replayWindow
	peer        *udpPeerState
	metrics     udpLinkMetrics
	lastSend    time.Time
	lastRecv    time.Time
	inbox       packetQueue
}

// DialP2P discovers local and STUN server-reflexive UDP candidates on a single bound socket, exchanges candidates and ephemeral X25519 public keys via cfg.Signaler, and runs simultaneous authenticated ICE-lite connectivity checks with controlling-peer nomination to punch cone NATs.
//
// When direct hole-punching times out (such as behind symmetric NATs) and cfg.RelayFallback is set, DialP2P closes the temporary UDP socket cleanly and returns a P2PTransport backed by cfg.RelayFallback with Path() == PathRelay.
func DialP2P(ctx context.Context, cfg P2PConfig) (*P2PTransport, error) {
	closeOwnedConn := func() {
		if cfg.Conn != nil {
			_ = cfg.Conn.Close()
		}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if cfg.LocalID == 0 || cfg.RemoteID == 0 || cfg.LocalID == cfg.RemoteID {
		closeOwnedConn()
		return nil, fmt.Errorf("net: P2P requires distinct non-zero LocalID and RemoteID")
	}
	if cfg.Signaler == nil {
		closeOwnedConn()
		return nil, errors.New("net: P2P requires a non-nil Signaler")
	}
	if err := cfg.Compression.Validate(); err != nil {
		closeOwnedConn()
		return nil, err
	}
	punchTimeout := cfg.PunchTimeout
	if punchTimeout <= 0 {
		punchTimeout = defaultP2PPunchTimeout
	}
	probeInterval := cfg.ProbeInterval
	if probeInterval <= 0 {
		probeInterval = defaultP2PProbeInterval
	}
	keepAlive := cfg.KeepAliveInterval
	if keepAlive <= 0 {
		keepAlive = defaultP2PKeepAliveInterval
	}
	idleTimeout := cfg.IdleTimeout
	if idleTimeout == 0 {
		idleTimeout = defaultP2PIdleTimeout
	}

	conn := cfg.Conn
	if conn == nil {
		listenAddr := cfg.ListenAddr
		if listenAddr == "" {
			listenAddr = ":0"
		}
		var err error
		conn, err = stdnet.ListenPacket("udp", listenAddr)
		if err != nil {
			return nil, fmt.Errorf("net: bind P2P UDP socket: %w", err)
		}
	}

	localPriv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	localAP := addrPortFromNetAddr(conn.LocalAddr())

	// Gather local host candidates and (if configured) a STUN server-reflexive candidate on the SAME bound socket so the NAT mapping matches.
	var localCandidates []ICECandidate
	if !cfg.DisableHostCandidates {
		localCandidates = append(localCandidates, gatherLocalUDPCandidates(localAP)...)
	}

	var reflexiveAP netip.AddrPort
	if len(cfg.STUN.Servers) > 0 {
		stunCfg := cfg.STUN
		if stunCfg.Timeout <= 0 || stunCfg.Timeout > punchTimeout {
			stunCfg.Timeout = min(defaultSTUNTimeout, punchTimeout)
		}
		if ap, serr := DiscoverReflexiveAddr(ctx, conn, stunCfg); serr == nil && ap.IsValid() {
			reflexiveAP = ap
			localCandidates = appendUniqueCandidate(localCandidates, ICECandidate{
				Candidate: ap.String(),
				Type:      CandidateServerReflexive,
				Addr:      ap.String(),
				Priority:  100,
			})
		}
	}

	// Run candidate exchange and simultaneous hole-punching + ICE nomination under punchCtx.
	punchCtx, punchCancel := context.WithTimeout(ctx, punchTimeout)
	res, punchErr := runUDPHolePunch(punchCtx, conn, cfg, localPriv, localCandidates, probeInterval)
	punchCancel()

	if punchErr == nil {
		// Clear read deadline set during punching before entering steady-state readLoop.
		_ = conn.SetReadDeadline(time.Time{})
		now := time.Now()
		peerState := &udpPeerState{}
		peerState.initPacer(cfg.Congestion, cfg.Channels)
		t := &P2PTransport{
			path:              PathDirect,
			localID:           cfg.LocalID,
			remoteID:          cfg.RemoteID,
			localAddr:         localAP,
			reflexiveAddr:     reflexiveAP,
			conn:              conn,
			remoteAddr:        res.remoteAddr,
			remoteAddrPort:    addrPortFromNetAddr(res.remoteAddr),
			probeKey:          res.keys.probeKey,
			sendDir:           res.keys.sendDir,
			recvDir:           res.keys.recvDir,
			keepAliveInterval: keepAlive,
			idleTimeout:       idleTimeout,
			stop:              make(chan struct{}),
			state:             ConnOpen,
			channels:          cfg.Channels,
			congestion:        cfg.Congestion,
			compression:       cfg.Compression,
			sendCipher:        newUDPCipher(res.keys.sendKey),
			recvCipher:        newUDPCipher(res.keys.recvKey),
			peer:              peerState,
			lastSend:          now,
			lastRecv:          now,
		}
		t.compEnabled.Store(cfg.Compression.Enabled)
		t.inbox.setLimits(cfg.Inbox)
		if res.initialRTT > 0 {
			t.metrics.rtt.sample(res.initialRTT)
			t.peer.rate.onRTT(now, res.initialRTT)
		}
		// Replay any authenticated early AEAD datagrams captured during the final nomination step before readLoop begins reading.
		plainBuf := make([]byte, 0, 65535)
		for _, early := range res.earlyDatagrams {
			if t.handleSealedDatagram(early, res.remoteAddr, plainBuf) {
				break
			}
		}
		t.wg.Add(2)
		go t.readLoop()
		go t.keepAliveLoop(t.stop)
		return t, nil
	}

	// Direct hole-punching failed: close the temporary UDP socket before falling back or returning error.
	_ = conn.Close()

	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if cfg.RelayFallback == nil {
		return nil, fmt.Errorf("%w: %w", ErrHolePunchFailed, punchErr)
	}

	relayTx, err := cfg.RelayFallback(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %v; relay fallback failed: %w", ErrHolePunchFailed, punchErr, err)
	}
	if relayTx == nil {
		return nil, fmt.Errorf("%w: relay fallback returned nil Transport", ErrHolePunchFailed)
	}
	if ir, ok := relayTx.(InboxReporter); ok && cfg.Inbox != (InboxLimits{}) {
		ir.SetInboxLimits(cfg.Inbox)
	}
	return &P2PTransport{
		path:          PathRelay,
		localID:       cfg.LocalID,
		remoteID:      cfg.RemoteID,
		localAddr:     localAP,
		reflexiveAddr: reflexiveAP,
		relay:         relayTx,
		state:         ConnOpen,
	}, nil
}

type holePunchResult struct {
	remoteAddr     stdnet.Addr
	keys           p2pSessionKeys
	initialRTT     time.Duration
	earlyDatagrams [][]byte
}

func runUDPHolePunch(
	ctx context.Context,
	conn stdnet.PacketConn,
	cfg P2PConfig,
	localPriv *ecdh.PrivateKey,
	localCandidates []ICECandidate,
	probeInterval time.Duration,
) (holePunchResult, error) {
	pubToken := encodeP2PPubKeyToken(localPriv.PublicKey())
	controlling := cfg.LocalID < cfg.RemoteID

	var stateMu sync.Mutex
	var keys p2pSessionKeys
	var recvCipher udpCipher
	hasKeys := false
	var nominatedAddr stdnet.Addr
	var nominatedRTT time.Duration
	remoteAddrs := make([]*stdnet.UDPAddr, 0, 8)
	seenAddrs := make(map[netip.AddrPort]struct{})
	addCandidateAddr := func(ap netip.AddrPort) bool {
		ap = normalizeAddrPort(ap)
		if !ap.IsValid() || ap.Port() == 0 {
			return false
		}
		if _, dup := seenAddrs[ap]; dup {
			return false
		}
		if len(remoteAddrs) >= maxP2PRemoteCandidates {
			return false
		}
		seenAddrs[ap] = struct{}{}
		remoteAddrs = append(remoteAddrs, stdnet.UDPAddrFromAddrPort(ap))
		return true
	}

	wakeProbe := make(chan struct{}, 1)
	notifyProbe := func() {
		select {
		case wakeProbe <- struct{}{}:
		default:
		}
	}

	// Sub-context cancelled as soon as punching finishes or fails so signaling goroutines exit cleanly before returning.
	sigCtx, sigCancel := context.WithCancel(ctx)
	var sigWG sync.WaitGroup
	defer func() {
		sigCancel()
		sigWG.Wait()
	}()

	// Send ephemeral X25519 key offer and gathered candidates concurrently.
	sigWG.Add(1)
	go func() {
		defer sigWG.Done()
		offer := SignalMessage{
			Version: SignalVersion,
			Session: cfg.Session,
			From:    cfg.LocalID,
			To:      cfg.RemoteID,
			Kind:    SignalOffer,
			Token:   pubToken,
		}
		if err := cfg.Signaler.SendSignal(sigCtx, offer); err != nil {
			return
		}
		for i := range localCandidates {
			cand := localCandidates[i]
			msg := SignalMessage{
				Version:   SignalVersion,
				Session:   cfg.Session,
				From:      cfg.LocalID,
				To:        cfg.RemoteID,
				Kind:      SignalCandidate,
				Candidate: &cand,
				Token:     pubToken,
			}
			if err := cfg.Signaler.SendSignal(sigCtx, msg); err != nil {
				return
			}
		}
		_ = cfg.Signaler.SendSignal(sigCtx, SignalMessage{
			Version: SignalVersion,
			Session: cfg.Session,
			From:    cfg.LocalID,
			To:      cfg.RemoteID,
			Kind:    SignalCandidatesDone,
		})
	}()

	// Receive remote ephemeral X25519 key and candidates concurrently.
	sigErrCh := make(chan error, 1)
	sigWG.Add(1)
	go func() {
		defer sigWG.Done()
		for {
			msg, err := cfg.Signaler.RecvSignal(sigCtx)
			if err != nil {
				select {
				case sigErrCh <- err:
				default:
				}
				return
			}
			if cfg.Session != "" && msg.Session != cfg.Session {
				continue
			}
			if msg.From != 0 && msg.From != cfg.RemoteID {
				continue
			}
			if msg.To != 0 && msg.To != cfg.LocalID {
				continue
			}
			changed := false
			stateMu.Lock()
			if !hasKeys && msg.Token != "" {
				if remotePub, kerr := decodeP2PPubKeyToken(msg.Token); kerr == nil {
					if derived, derr := deriveP2PKeys(localPriv, remotePub, cfg.LocalID, cfg.RemoteID, cfg.Session, cfg.SessionToken); derr == nil {
						keys = derived
						recvCipher = newUDPCipher(derived.recvKey)
						hasKeys = true
						changed = true
					}
				}
			}
			if msg.Kind == SignalCandidate && msg.Candidate != nil {
				rawAddr := msg.Candidate.Addr
				if rawAddr == "" {
					rawAddr = msg.Candidate.Candidate
				}
				if ap := parseRemoteAddrPort(rawAddr); ap.IsValid() && ap.Port() != 0 {
					if addCandidateAddr(ap) {
						changed = true
					}
				}
			}
			stateMu.Unlock()
			if changed {
				notifyProbe()
			}
			if msg.Kind == SignalBye {
				select {
				case sigErrCh <- errors.New("peer closed signaling"):
				default:
				}
				return
			}
		}
	}()

	var reqWaitSet p2pProbeWaitSet
	var nomWaitSet p2pProbeWaitSet
	sendProbes := func() {
		stateMu.Lock()
		if !hasKeys {
			stateMu.Unlock()
			return
		}
		probeKey := keys.probeKey
		nom := nominatedAddr
		targets := slices.Clone(remoteAddrs)
		stateMu.Unlock()

		nowNano := time.Now().UnixNano()
		if controlling && nom != nil {
			// Controlling peer has selected a single confirmed pair: nominate it explicitly until confirmed.
			nomTx := newP2PProbeTxID()
			nomWaitSet.add(nomTx, nowNano)
			pkt := encodeP2PProbe(p2pProbeNominate, cfg.LocalID, cfg.RemoteID, nomTx, probeKey)
			_, _ = conn.WriteTo(pkt, nom)
			return
		}
		for _, target := range targets {
			txID := newP2PProbeTxID()
			reqWaitSet.add(txID, nowNano)
			pkt := encodeP2PProbe(p2pProbeReq, cfg.LocalID, cfg.RemoteID, txID, probeKey)
			_, _ = conn.WriteTo(pkt, target)
		}
	}

	// Probe sender goroutine (exits before runUDPHolePunch returns via probeStop + probeWG).
	probeStop := make(chan struct{})
	var probeWG sync.WaitGroup
	probeWG.Add(1)
	go func() {
		defer probeWG.Done()
		ticker := time.NewTicker(probeInterval)
		defer ticker.Stop()
		for {
			select {
			case <-probeStop:
				return
			case <-ctx.Done():
				return
			case <-wakeProbe:
				sendProbes()
			case <-ticker.C:
				sendProbes()
			}
		}
	}()
	defer func() {
		close(probeStop)
		probeWG.Wait()
	}()

	buf := make([]byte, 65535)
	plainScratch := make([]byte, 0, 65535)
	var earlyDatagrams [][]byte

	for {
		if err := ctx.Err(); err != nil {
			return holePunchResult{}, err
		}
		select {
		case serr := <-sigErrCh:
			// Only abort early on signaling failure if we still have no keys and no candidates.
			stateMu.Lock()
			ready := hasKeys && len(remoteAddrs) > 0
			stateMu.Unlock()
			if !ready && !errors.Is(serr, context.Canceled) {
				return holePunchResult{}, serr
			}
		default:
		}

		sliceEnd := time.Now().Add(25 * time.Millisecond)
		if dl, ok := ctx.Deadline(); ok && dl.Before(sliceEnd) {
			sliceEnd = dl
		}
		if err := conn.SetReadDeadline(sliceEnd); err != nil {
			return holePunchResult{}, err
		}
		n, from, err := conn.ReadFrom(buf)
		if err != nil {
			if udpReadRetry(err) {
				continue
			}
			return holePunchResult{}, err
		}
		b := buf[:n]
		if IsSTUNPacket(b) {
			continue
		}

		stateMu.Lock()
		ready := hasKeys
		curKeys := keys
		curNom := nominatedAddr
		curRecvCipher := recvCipher
		stateMu.Unlock()
		if !ready {
			continue
		}

		if typ, fromID, toID, txID, ok := decodeP2PProbe(b, curKeys.probeKey); ok {
			if fromID != cfg.RemoteID || toID != cfg.LocalID {
				continue
			}
			switch typ {
			case p2pProbeReq:
				// Learn peer-reflexive address (ICE prflx) and immediately answer.
				fromAP := addrPortFromNetAddr(from)
				if fromAP.IsValid() && fromAP.Port() != 0 {
					stateMu.Lock()
					addCandidateAddr(fromAP)
					stateMu.Unlock()
				}
				resp := encodeP2PProbe(p2pProbeResp, cfg.LocalID, cfg.RemoteID, txID, curKeys.probeKey)
				_, _ = conn.WriteTo(resp, from)
				// Controlling peer probes back immediately on prflx if it has not yet nominated a pair.
				if controlling && curNom == nil {
					myTx := newP2PProbeTxID()
					reqWaitSet.add(myTx, time.Now().UnixNano())
					req := encodeP2PProbe(p2pProbeReq, cfg.LocalID, cfg.RemoteID, myTx, curKeys.probeKey)
					_, _ = conn.WriteTo(req, from)
				}

			case p2pProbeResp:
				sentNano, matched := reqWaitSet.match(txID)
				if !matched {
					continue
				}
				var rtt time.Duration
				if d := time.Now().UnixNano() - sentNano; d > 0 {
					rtt = time.Duration(d)
				}
				if controlling {
					stateMu.Lock()
					if nominatedAddr == nil {
						nominatedAddr = from
						nominatedRTT = rtt
					}
					nom := nominatedAddr
					stateMu.Unlock()
					// Immediately send nomination on the selected candidate pair.
					nomTx := newP2PProbeTxID()
					nomWaitSet.add(nomTx, time.Now().UnixNano())
					nomPkt := encodeP2PProbe(p2pProbeNominate, cfg.LocalID, cfg.RemoteID, nomTx, curKeys.probeKey)
					_, _ = conn.WriteTo(nomPkt, nom)
				} else {
					// Controlled peer remembers RTT sample while waiting for the controlling peer's nomination.
					stateMu.Lock()
					if nominatedRTT == 0 {
						nominatedRTT = rtt
					}
					stateMu.Unlock()
				}

			case p2pProbeNominate:
				if controlling {
					continue
				}
				// Controlling peer nominated this exact address pair: confirm back and lock into PathDirect.
				ack := encodeP2PProbe(p2pProbeNominateAck, cfg.LocalID, cfg.RemoteID, txID, curKeys.probeKey)
				_, _ = conn.WriteTo(ack, from)
				_, _ = conn.WriteTo(ack, from)
				stateMu.Lock()
				rtt := nominatedRTT
				stateMu.Unlock()
				return holePunchResult{
					remoteAddr:     from,
					keys:           curKeys,
					initialRTT:     rtt,
					earlyDatagrams: earlyDatagrams,
				}, nil

			case p2pProbeNominateAck:
				if !controlling {
					continue
				}
				if curNom == nil || !sameUDPAddr(curNom, from) {
					continue
				}
				sentNano, matched := nomWaitSet.match(txID)
				if !matched {
					continue
				}
				stateMu.Lock()
				rtt := nominatedRTT
				stateMu.Unlock()
				if rtt == 0 {
					if d := time.Now().UnixNano() - sentNano; d > 0 {
						rtt = time.Duration(d)
					}
				}
				return holePunchResult{
					remoteAddr:     curNom,
					keys:           curKeys,
					initialRTT:     rtt,
					earlyDatagrams: earlyDatagrams,
				}, nil
			}
			continue
		}

		// Accept authenticated early AEAD game datagrams that arrive during final nomination confirmation:
		// a valid AEAD datagram from our nominated address proves the controlled peer has already transitioned to PathDirect.
		if controlling && curNom != nil && sameUDPAddr(curNom, from) {
			if hdr, ok := parseSealed(b); ok && hdr.peer == cfg.RemoteID {
				if _, valid := curRecvCipher.open(plainScratch, curKeys.recvDir, b); valid {
					if len(earlyDatagrams) < maxP2PEarlyDatagrams {
						earlyDatagrams = append(earlyDatagrams, slices.Clone(b))
					}
					stateMu.Lock()
					rtt := nominatedRTT
					stateMu.Unlock()
					return holePunchResult{
						remoteAddr:     curNom,
						keys:           curKeys,
						initialRTT:     rtt,
						earlyDatagrams: earlyDatagrams,
					}, nil
				}
			}
		}
	}
}

func gatherLocalUDPCandidates(localAP netip.AddrPort) []ICECandidate {
	if !localAP.IsValid() || localAP.Port() == 0 {
		return nil
	}
	port := localAP.Port()
	var out []ICECandidate
	if !localAP.Addr().IsUnspecified() {
		ap := netip.AddrPortFrom(localAP.Addr().Unmap(), port)
		return appendUniqueCandidate(out, ICECandidate{
			Candidate: ap.String(),
			Type:      CandidateHost,
			Addr:      ap.String(),
			Priority:  200,
		})
	}
	// An IPv4 wildcard socket (0.0.0.0) cannot receive IPv6 traffic; only emit matching IPv4 host candidates.
	ipv4Only := localAP.Addr().Is4()
	ifaces, err := stdnet.Interfaces()
	if err != nil {
		return nil
	}
	for _, iface := range ifaces {
		if iface.Flags&stdnet.FlagUp == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*stdnet.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(ipNet.IP)
			if !ok {
				continue
			}
			ip = ip.Unmap()
			if ipv4Only && !ip.Is4() {
				continue
			}
			if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
				continue
			}
			ap := netip.AddrPortFrom(ip, port)
			prio := uint32(200)
			if ip.IsLoopback() {
				prio = 150
			}
			out = appendUniqueCandidate(out, ICECandidate{
				Candidate: ap.String(),
				Type:      CandidateHost,
				Addr:      ap.String(),
				Priority:  prio,
			})
		}
	}
	return out
}

func appendUniqueCandidate(list []ICECandidate, c ICECandidate) []ICECandidate {
	for _, existing := range list {
		if existing.Addr == c.Addr && existing.Addr != "" {
			return list
		}
	}
	return append(list, c)
}

// Path returns whether this P2PTransport is running over direct UDP (PathDirect) or RelayFallback (PathRelay).
func (t *P2PTransport) Path() P2PPath {
	return t.path
}

// LocalAddr returns the local UDP address bound during DialP2P.
func (t *P2PTransport) LocalAddr() netip.AddrPort {
	return t.localAddr
}

// ReflexiveAddr returns the public NAT-mapped address discovered via STUN during DialP2P, or an invalid AddrPort if STUN was not configured or did not succeed.
func (t *P2PTransport) ReflexiveAddr() netip.AddrPort {
	return t.reflexiveAddr
}

// LocalID returns this peer's ID (delegated to RelayFallback when Path() == PathRelay).
func (t *P2PTransport) LocalID() PeerID {
	if t.relay != nil {
		return t.relay.LocalID()
	}
	return t.localID
}

// Peers returns the connected remote peer ID(s).
func (t *P2PTransport) Peers() []PeerID {
	if t.relay != nil {
		t.mu.Lock()
		closed := t.state == ConnClosed
		t.mu.Unlock()
		if closed {
			return nil
		}
		return t.relay.Peers()
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.state != ConnOpen {
		return nil
	}
	return []PeerID{t.remoteID}
}

// State returns the transport's connection state (delegating to RelayFallback when Path() == PathRelay).
func (t *P2PTransport) State() ConnState {
	t.mu.Lock()
	st := t.state
	relay := t.relay
	t.mu.Unlock()
	if st == ConnClosed {
		return ConnClosed
	}
	if relay != nil {
		if sr, ok := relay.(interface{ State() ConnState }); ok {
			return sr.State()
		}
	}
	return st
}

// Err returns why the transport disconnected (delegating to RelayFallback when Path() == PathRelay), or nil while open or after Close.
func (t *P2PTransport) Err() error {
	t.mu.Lock()
	st := t.state
	err := t.err
	relay := t.relay
	t.mu.Unlock()
	if st == ConnClosed {
		return nil
	}
	if relay != nil {
		if er, ok := relay.(interface{ Err() error }); ok {
			return er.Err()
		}
	}
	return err
}

// Send transmits payload to to (or PeerBroadcast) on ch.
func (t *P2PTransport) Send(to PeerID, ch Channel, payload []byte) error {
	if t.relay != nil {
		t.mu.Lock()
		closed := t.state == ConnClosed
		t.mu.Unlock()
		if closed {
			return ErrClosed
		}
		return t.relay.Send(to, ch, payload)
	}
	if len(payload) > maxUDPPayloadSize {
		return ErrPayloadTooLarge
	}

	wirePayload := payload
	compressed := false
	if t.compEnabled.Load() {
		t.mu.Lock()
		compCfg := t.compression
		t.mu.Unlock()
		if comp, ok := compressForTransport(compCfg, payload); ok {
			wirePayload = comp
			compressed = true
		}
	}

	t.mu.Lock()
	if !t.channels.allowsChannel(ch) {
		t.mu.Unlock()
		return ErrInvalidPacket
	}
	switch t.state {
	case ConnClosed:
		t.mu.Unlock()
		return ErrClosed
	case ConnDisconnected:
		err := t.err
		t.mu.Unlock()
		if err != nil {
			return err
		}
		return ErrDisconnected
	}
	if to != PeerBroadcast && to != t.remoteID {
		t.mu.Unlock()
		return ErrUnknownPeer
	}
	if err := t.peer.enqueueSend(ch, wirePayload, compressed, t.channels, &t.sendSeq); err != nil {
		t.mu.Unlock()
		return err
	}
	now := time.Now()
	dgrams := t.peer.pollSend(now, t.sendDir, t.localID, udpData, udpReliable, udpFragment, udpPacked, &t.sendSeq, &t.sendCipher)
	if len(dgrams) > 0 {
		t.lastSend = now
		for _, dg := range dgrams {
			t.metrics.recordSent(len(dg))
		}
	}
	remoteAddr := t.remoteAddr
	t.mu.Unlock()

	var firstErr error
	for _, dg := range dgrams {
		if _, err := t.conn.WriteTo(dg, remoteAddr); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Recv pops the next received packet without blocking.
func (t *P2PTransport) Recv() (Packet, bool) {
	if t.relay != nil {
		return t.relay.Recv()
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.inbox.pop()
}

// SetInboxLimits updates the transport's inbox limits.
func (t *P2PTransport) SetInboxLimits(l InboxLimits) {
	if t.relay != nil {
		if ir, ok := t.relay.(InboxReporter); ok {
			ir.SetInboxLimits(l)
		}
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.inbox.setLimits(l)
}

// InboxStats returns the transport's inbox counters.
func (t *P2PTransport) InboxStats() InboxStats {
	if t.relay != nil {
		if ir, ok := t.relay.(InboxReporter); ok {
			return ir.InboxStats()
		}
		return InboxStats{}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.inbox.stats()
}

// LinkStats reports RTT, RTT variance, sliding-window loss, byte/packet counters, and pacing telemetry for peer.
func (t *P2PTransport) LinkStats(peer PeerID) (LinkStats, bool) {
	if t.relay != nil {
		if lr, ok := t.relay.(LinkReporter); ok {
			return lr.LinkStats(peer)
		}
		return LinkStats{}, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.state != ConnOpen || peer != t.remoteID {
		return LinkStats{}, false
	}
	st := t.metrics.linkStats()
	if t.peer != nil {
		st.SendRate = t.peer.sendRate()
		st.QueuedBytes = t.peer.queuedBytes()
		st.DrainTime = t.peer.drainTime()
	}
	return st, true
}

// RemoteAddr returns the active direct remote UDP address and port for peer, or delegates to RelayFallback when supported.
func (t *P2PTransport) RemoteAddr(peer PeerID) (netip.AddrPort, bool) {
	if t.relay != nil {
		if ar, ok := t.relay.(AddrReporter); ok {
			return ar.RemoteAddr(peer)
		}
		return netip.AddrPort{}, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.state != ConnOpen || peer != t.remoteID || !t.remoteAddrPort.IsValid() {
		return netip.AddrPort{}, false
	}
	return t.remoteAddrPort, true
}

// SetChannelConfig updates reliable lane count, MTU, and per-peer reassembly cap on the direct UDP path.
func (t *P2PTransport) SetChannelConfig(cfg ChannelConfig) {
	if t.relay != nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.channels = cfg
	if t.peer != nil {
		t.peer.reconfigurePacer(t.congestion, t.channels)
	}
}

// SetCompression updates opt-in per-packet deflate compression settings on the direct UDP path.
func (t *P2PTransport) SetCompression(cfg CompressionConfig) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	if t.relay != nil {
		return nil
	}
	t.mu.Lock()
	t.compression = cfg
	t.compEnabled.Store(cfg.Enabled)
	t.mu.Unlock()
	return nil
}

// Close closes the direct UDP socket (stopping background loops cleanly without leaking goroutines) or closes the RelayFallback transport.
func (t *P2PTransport) Close() error {
	if t.relay != nil {
		t.mu.Lock()
		if t.state == ConnClosed {
			t.mu.Unlock()
			return nil
		}
		t.state = ConnClosed
		t.mu.Unlock()
		return t.relay.Close()
	}

	t.mu.Lock()
	if t.state == ConnClosed {
		t.mu.Unlock()
		return nil
	}
	var byes [][]byte
	if t.state == ConnOpen {
		for range p2pByeCopies {
			if seq, ok := nextSeq(&t.sendSeq); ok {
				byes = append(byes, t.sendCipher.seal(nil, t.sendDir, udpBye, t.localID, seq, ChannelUnreliable, nil))
			}
		}
	}
	t.state = ConnClosed
	t.err = nil
	remoteAddr := t.remoteAddr
	stop := t.stop
	t.stop = nil
	t.mu.Unlock()

	for _, dg := range byes {
		_, _ = t.conn.WriteTo(dg, remoteAddr)
	}
	if stop != nil {
		close(stop)
	}
	err := t.conn.Close()
	t.wg.Wait()
	if errors.Is(err, stdnet.ErrClosed) {
		return nil
	}
	return err
}

func (t *P2PTransport) readLoop() {
	defer t.wg.Done()
	buf := make([]byte, 65535)
	plainBuf := make([]byte, 0, 65535)
	for {
		n, from, err := t.conn.ReadFrom(buf)
		if err != nil {
			if udpReadRetry(err) {
				continue
			}
			t.markDisconnected(udpReadError(err))
			return
		}
		if n == 0 {
			continue
		}
		b := buf[:n]

		// Demultiplex STUN and late hole-punching/nomination probes cleanly from AEAD game datagrams.
		if IsSTUNPacket(b) {
			continue
		}
		if b[0] == p2pProbeReq || b[0] == p2pProbeNominate {
			// Only answer late probes/nominations from the nominated peer address while still open.
			t.mu.Lock()
			open := t.state == ConnOpen
			nomAddr := t.remoteAddr
			t.mu.Unlock()
			if !open || !sameUDPAddr(nomAddr, from) {
				continue
			}
			typ, fromID, toID, txID, ok := decodeP2PProbe(b, t.probeKey)
			if ok && fromID == t.remoteID && toID == t.localID {
				switch typ {
				case p2pProbeReq:
					resp := encodeP2PProbe(p2pProbeResp, t.localID, t.remoteID, txID, t.probeKey)
					_, _ = t.conn.WriteTo(resp, from)
				case p2pProbeNominate:
					ack := encodeP2PProbe(p2pProbeNominateAck, t.localID, t.remoteID, txID, t.probeKey)
					_, _ = t.conn.WriteTo(ack, from)
				}
			}
			continue
		}
		if b[0] == p2pProbeResp || b[0] == p2pProbeNominateAck {
			continue
		}

		if t.handleSealedDatagram(b, from, plainBuf) {
			return
		}
	}
}

// handleSealedDatagram decrypts and dispatches one AEAD game datagram, returning true if the link received udpBye and should stop reading.
func (t *P2PTransport) handleSealedDatagram(b []byte, from stdnet.Addr, plainBuf []byte) bool {
	hdr, ok := parseSealed(b)
	if !ok {
		return false
	}
	switch hdr.typ {
	case udpData, udpReliable, udpAck, udpFragment, udpPing, udpPong, udpBye, udpPacked:
	default:
		return false
	}

	t.mu.Lock()
	if t.state != ConnOpen || hdr.peer != t.remoteID || !sameUDPAddr(t.remoteAddr, from) || !t.recv.wouldAccept(hdr.seq) {
		t.mu.Unlock()
		return false
	}
	pt, valid := t.recvCipher.open(plainBuf, t.recvDir, b)
	if !valid {
		t.mu.Unlock()
		return false
	}
	t.recv.accept(hdr.seq)
	t.metrics.recordRecv(hdr.seq, len(b))
	now := time.Now()
	t.lastRecv = now

	if hdr.typ == udpBye {
		t.mu.Unlock()
		t.markDisconnected(ErrDisconnected)
		return true
	}

	var replies [][]byte
	maxInflated := t.compression.effectiveMaxInflated(maxUDPPayloadSize)
	switch hdr.typ {
	case udpData:
		t.peer.handleDataCompressed(hdr.ch, hdr.seq, pt, hdr.compressed, t.remoteID, t.channels, maxInflated, t.inbox.refuseDecompression, t.inbox.push)
	case udpFragment:
		t.peer.handleFragmentCompressed(hdr.ch, pt, hdr.compressed, t.remoteID, t.channels, now, maxInflated, t.inbox.refuseDecompression, t.inbox.push)
	case udpReliable:
		t.peer.handleReliableAt(
			hdr.ch,
			pt,
			hdr.compressed,
			t.remoteID,
			t.channels,
			now,
			maxInflated,
			t.inbox.refuseDecompression,
			func() bool { return t.inbox.hasReliableRoom(t.remoteID) },
			t.inbox.admit,
		)
		replies = t.peer.pollSend(now, t.sendDir, t.localID, udpData, udpReliable, udpFragment, udpPacked, &t.sendSeq, &t.sendCipher)
		if acks := t.peer.flushIdleAcks(now, t.sendDir, t.localID, udpAck, &t.sendSeq, &t.sendCipher); len(acks) > 0 {
			replies = append(replies, acks...)
		}
	case udpAck:
		if !hdr.compressed {
			if res := t.peer.handleAck(hdr.ch, hdr.seq, pt, t.channels, now); res.hasRTT {
				t.metrics.rtt.sample(res.lastRTT)
			}
			replies = t.peer.pollSend(now, t.sendDir, t.localID, udpData, udpReliable, udpFragment, udpPacked, &t.sendSeq, &t.sendCipher)
		}
	case udpPacked:
		if !hdr.compressed {
			if rtt, hasRTT := t.peer.handlePacked(
				hdr.seq,
				pt,
				t.remoteID,
				t.channels,
				now,
				maxInflated,
				udpData,
				udpReliable,
				udpFragment,
				t.inbox.refuseDecompression,
				func() bool { return t.inbox.hasReliableRoom(t.remoteID) },
				t.inbox.admit,
			); hasRTT {
				t.metrics.rtt.sample(rtt)
			}
			replies = t.peer.pollSend(now, t.sendDir, t.localID, udpData, udpReliable, udpFragment, udpPacked, &t.sendSeq, &t.sendCipher)
			if acks := t.peer.flushIdleAcks(now, t.sendDir, t.localID, udpAck, &t.sendSeq, &t.sendCipher); len(acks) > 0 {
				replies = append(replies, acks...)
			}
		}
	case udpPing:
		if !hdr.compressed && (len(pt) == 0 || len(pt) == pingPayloadSize) {
			if seq, ok := nextSeq(&t.sendSeq); ok {
				replies = append(replies, t.sendCipher.seal(nil, t.sendDir, udpPong, t.localID, seq, ChannelUnreliable, pt))
			}
		}
	case udpPong:
		if !hdr.compressed {
			if tok, ok := decodeUDPPingPayload(pt); ok {
				if rtt, matched := t.metrics.pings.match(tok, now); matched {
					t.metrics.rtt.sample(rtt)
					t.peer.rate.onRTT(now, rtt)
				}
			}
		}
	}

	if len(replies) > 0 {
		t.lastSend = now
		for _, dg := range replies {
			t.metrics.recordSent(len(dg))
		}
	}
	remoteAddr := t.remoteAddr
	t.mu.Unlock()

	for _, dg := range replies {
		_, _ = t.conn.WriteTo(dg, remoteAddr)
	}
	return false
}

func (t *P2PTransport) keepAliveLoop(stop <-chan struct{}) {
	defer t.wg.Done()
	ticker := time.NewTicker(udpRetransmitTick)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			t.mu.Lock()
			if t.state != ConnOpen {
				t.mu.Unlock()
				return
			}
			now := time.Now()
			if t.idleTimeout > 0 && now.Sub(t.lastRecv) >= t.idleTimeout {
				t.state = ConnDisconnected
				t.err = ErrDisconnected
				conn := t.conn
				t.mu.Unlock()
				// Close the socket so readLoop exits cleanly and stops answering late probes.
				if conn != nil {
					_ = conn.Close()
				}
				return
			}
			maxInflated := t.compression.effectiveMaxInflated(maxUDPPayloadSize)
			out := t.peer.pumpPaced(
				t.remoteID,
				t.channels,
				now,
				t.sendDir,
				t.localID,
				udpData,
				udpReliable,
				udpFragment,
				udpAck,
				udpPacked,
				&t.sendSeq,
				&t.sendCipher,
				maxInflated,
				t.inbox.refuseDecompression,
				func() bool { return t.inbox.hasReliableRoom(t.remoteID) },
				t.inbox.admit,
			)
			if now.Sub(t.metrics.lastPing) >= t.keepAliveInterval {
				if seq, ok := nextSeq(&t.sendSeq); ok {
					tok := t.metrics.pings.issue(now)
					dg := t.sendCipher.seal(nil, t.sendDir, udpPing, t.localID, seq, ChannelUnreliable, encodeUDPPingPayload(tok))
					t.metrics.lastPing = now
					out = append(out, dg)
				}
			}
			if len(out) > 0 {
				t.lastSend = now
				for _, dg := range out {
					t.metrics.recordSent(len(dg))
				}
			}
			remoteAddr := t.remoteAddr
			t.mu.Unlock()

			for _, dg := range out {
				_, _ = t.conn.WriteTo(dg, remoteAddr)
			}
		}
	}
}

func (t *P2PTransport) markDisconnected(cause error) {
	t.mu.Lock()
	wasOpen := t.state == ConnOpen
	if wasOpen {
		t.state = ConnDisconnected
		t.err = cause
	}
	conn := t.conn
	t.mu.Unlock()
	if wasOpen && conn != nil {
		_ = conn.Close()
	}
}

var (
	_ Transport     = (*P2PTransport)(nil)
	_ InboxReporter = (*P2PTransport)(nil)
	_ LinkReporter  = (*P2PTransport)(nil)
	_ AddrReporter  = (*P2PTransport)(nil)
)
