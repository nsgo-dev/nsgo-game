package netplay

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"
)

const (
	rtcLabelReliable   = "nsgo-reliable"
	rtcLabelUnreliable = "nsgo-unreliable"

	defaultWebRTCConnectTimeout = 10 * time.Second
	defaultWebRTCPingInterval   = 2 * time.Second
	maxPendingRemoteICE         = 256
	maxWebRTCPendingFrames      = 256
	maxWebRTCMessageSize        = 256 << 10
	maxWebRTCReliableBuffered   = 4 << 20
	maxWebRTCUnreliableBuffered = 256 << 10
)

// ErrWebRTCUnavailable is returned by DialWebRTC on targets or browsers that do not expose the WebRTC RTCPeerConnection API (when RelayFallback is nil).
var ErrWebRTCUnavailable = errors.New("net: browser WebRTC API unavailable")

// ICEServer describes one STUN or TURN server passed to RTCPeerConnection.
type ICEServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username,omitempty"`
	Credential string   `json:"credential,omitempty"`
}

// WebRTCRole selects which peer creates the SDP offer and initial RTCDataChannels.
type WebRTCRole uint8

const (
	// WebRTCRoleAuto picks Offerer when LocalID < RemoteID and Answerer when LocalID > RemoteID, avoiding SDP glare in 2-peer sessions.
	WebRTCRoleAuto WebRTCRole = iota
	// WebRTCRoleOfferer forces this peer to create the dual RTCDataChannels and send SignalOffer.
	WebRTCRoleOfferer
	// WebRTCRoleAnswerer forces this peer to wait for SignalOffer and accept incoming RTCDataChannels.
	WebRTCRoleAnswerer
)

// String returns the role's name.
func (r WebRTCRole) String() string {
	switch r {
	case WebRTCRoleAuto:
		return "auto"
	case WebRTCRoleOfferer:
		return "offerer"
	case WebRTCRoleAnswerer:
		return "answerer"
	default:
		return "unknown"
	}
}

// WebRTCConfig configures DialWebRTC for browser peer-to-peer RTCDataChannel transport with signaling and optional RelayFallback.
type WebRTCConfig struct {
	// LocalID is this peer's non-zero PeerID.
	LocalID PeerID
	// RemoteID is the target peer's non-zero PeerID (must differ from LocalID).
	RemoteID PeerID
	// Session optionally scopes signaling messages to a lobby or match ID.
	Session string
	// Role controls SDP offer/answer initiation; zero (WebRTCRoleAuto) chooses deterministically by PeerID order.
	Role WebRTCRole
	// ICEServers lists STUN/TURN servers forwarded to RTCPeerConnection.
	ICEServers []ICEServer
	// Signaler exchanges SDP offers/answers and trickle ICE candidates out-of-band. Required when establishing a WebRTC connection.
	Signaler Signaler
	// ConnectTimeout bounds SDP/ICE negotiation before failing or switching to RelayFallback; zero uses 10 seconds.
	ConnectTimeout time.Duration
	// PingInterval sets how often application-level RTT pings travel over the reliable RTCDataChannel; zero uses 2 seconds.
	PingInterval time.Duration
	// RelayFallback, when non-nil, is invoked automatically if WebRTC is unavailable, ICE fails, or ConnectTimeout expires before both data channels open.
	RelayFallback func(ctx context.Context) (Transport, error)
	// Channels declares extra independent reliable ordered lanes multiplexed over the reliable RTCDataChannel.
	Channels ChannelConfig
	// Inbox bounds queued packets waiting for Recv (see InboxLimits).
	Inbox InboxLimits
}

func (c WebRTCConfig) validate() error {
	if c.LocalID == 0 || c.RemoteID == 0 || c.LocalID == c.RemoteID {
		return errors.New("net: WebRTC requires distinct non-zero LocalID and RemoteID")
	}
	if c.Role != WebRTCRoleAuto && c.Role != WebRTCRoleOfferer && c.Role != WebRTCRoleAnswerer {
		return fmt.Errorf("net: unknown WebRTCRole %d", c.Role)
	}
	return nil
}

func (c WebRTCConfig) isOfferer() bool {
	switch c.Role {
	case WebRTCRoleOfferer:
		return true
	case WebRTCRoleAnswerer:
		return false
	default:
		return c.LocalID < c.RemoteID
	}
}

// rtcCallbacks receives asynchronous events from a platform rtcBackend (browser syscall/js on js/wasm or an in-memory mock in native tests).
type rtcCallbacks struct {
	OnLocalCandidate func(cand *ICECandidate) // nil signals end-of-candidates
	OnICEStateChange func(state string)
	OnChannelOpen    func(reliable bool)
	OnChannelMessage func(reliable bool, data []byte)
	OnChannelClose   func(reliable bool)
	OnChannelError   func(reliable bool, err error)
}

// rtcBackend abstracts RTCPeerConnection + dual RTCDataChannels so the full SDP/ICE signaling state machine, dual-channel framing, sequencing, link stats, and RelayFallback are tested under -race on native builds as well as compiled for js/wasm.
type rtcBackend interface {
	CreateOffer(ctx context.Context) (string, error)
	CreateAnswer(ctx context.Context) (string, error)
	SetLocalDescription(ctx context.Context, sdpType, sdp string) error
	SetRemoteDescription(ctx context.Context, sdpType, sdp string) error
	AddICECandidate(ctx context.Context, cand ICECandidate) error
	SendReliable(frame []byte) error
	SendUnreliable(frame []byte) error
	Close() error
}

type rtcPendingFrame struct {
	to      PeerID
	ch      Channel
	payload []byte
	frame   []byte
}

// WebRTCTransport implements netplay.Transport over a browser RTCPeerConnection with dual RTCDataChannels:
//   - "nsgo-reliable" (ordered: true) carries ChannelReliableOrdered, extra reliable lanes, and RTT pings.
//   - "nsgo-unreliable" (ordered: false, maxRetransmits: 0) carries ChannelUnreliable and ChannelUnreliableSequenced without head-of-line blocking.
//
// Negotiation runs asynchronously over cfg.Signaler (SDP offer/answer + trickle ICE). Frames sent while State() == ConnConnecting are queued and flushed once both data channels open (or once RelayFallback connects).
type WebRTCTransport struct {
	localID        PeerID
	remoteID       PeerID
	session        string
	offerer        bool
	signaler       Signaler
	connectTimeout time.Duration
	pingInterval   time.Duration
	closeCtx       context.Context
	closeCancel    context.CancelFunc

	mu               sync.Mutex
	backend          rtcBackend
	relay            Transport
	relayFallback    func(ctx context.Context) (Transport, error)
	fallingBack      bool
	path             P2PPath
	state            ConnState
	err              error
	channels         ChannelConfig
	seq              map[Channel]uint32
	seqHigh          uint32
	relOpen          bool
	unrelOpen        bool
	remoteDescSet    bool
	pendingRemoteICE []ICECandidate
	pending          []rtcPendingFrame
	inbox            packetQueue
	metrics          *wsLinkMetrics
	pingSeq          uint32
	sigCancel        context.CancelFunc
	stop             chan struct{}
	wg               sync.WaitGroup
}

func newWebRTCTransportWithRelay(cfg WebRTCConfig, relay Transport) *WebRTCTransport {
	if ir, ok := relay.(InboxReporter); ok && cfg.Inbox != (InboxLimits{}) {
		ir.SetInboxLimits(cfg.Inbox)
	}
	return &WebRTCTransport{
		localID:  cfg.LocalID,
		remoteID: cfg.RemoteID,
		session:  cfg.Session,
		relay:    relay,
		path:     PathRelay,
		state:    ConnOpen,
		channels: cfg.Channels,
	}
}

func startWebRTCTransport(ctx context.Context, cfg WebRTCConfig, makeBackend func(offerer bool, cb rtcCallbacks) (rtcBackend, error)) (*WebRTCTransport, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if cfg.Signaler == nil {
		return nil, errors.New("net: WebRTC requires a non-nil Signaler")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	connectTimeout := cfg.ConnectTimeout
	if connectTimeout <= 0 {
		connectTimeout = defaultWebRTCConnectTimeout
	}
	pingInterval := cfg.PingInterval
	if pingInterval <= 0 {
		pingInterval = defaultWebRTCPingInterval
	}

	closeCtx, closeCancel := context.WithCancel(ctx)
	sigCtx, sigCancel := context.WithCancel(closeCtx)
	t := &WebRTCTransport{
		localID:        cfg.LocalID,
		remoteID:       cfg.RemoteID,
		session:        cfg.Session,
		offerer:        cfg.isOfferer(),
		signaler:       cfg.Signaler,
		connectTimeout: connectTimeout,
		pingInterval:   pingInterval,
		closeCtx:       closeCtx,
		closeCancel:    closeCancel,
		relayFallback:  cfg.RelayFallback,
		path:           PathUnknown,
		state:          ConnConnecting,
		channels:       cfg.Channels,
		metrics:        &wsLinkMetrics{},
		sigCancel:      sigCancel,
		stop:           make(chan struct{}),
	}
	t.inbox.setLimits(cfg.Inbox)

	cb := rtcCallbacks{
		OnLocalCandidate: func(cand *ICECandidate) {
			t.handleLocalCandidate(sigCtx, cand)
		},
		OnICEStateChange: func(state string) {
			t.handleICEStateChange(state)
		},
		OnChannelOpen: func(reliable bool) {
			t.handleChannelOpen(reliable)
		},
		OnChannelMessage: func(reliable bool, data []byte) {
			t.handleChannelMessage(reliable, data)
		},
		OnChannelClose: func(reliable bool) {
			t.handleChannelClosed(reliable, ErrDisconnected)
		},
		OnChannelError: func(reliable bool, err error) {
			if err == nil {
				err = ErrDisconnected
			}
			t.handleChannelClosed(reliable, err)
		},
	}

	// Hold t.mu across backend construction and assignment so any async callback spawned during setup cannot observe t.backend == nil.
	t.mu.Lock()
	backend, err := makeBackend(t.offerer, cb)
	if err != nil {
		t.mu.Unlock()
		sigCancel()
		closeCancel()
		if cfg.RelayFallback != nil {
			relay, rerr := cfg.RelayFallback(ctx)
			if rerr != nil {
				return nil, fmt.Errorf("net: webrtc setup failed: %v; relay fallback failed: %w", err, rerr)
			}
			if relay == nil {
				return nil, errors.New("net: relay fallback returned nil Transport")
			}
			return newWebRTCTransportWithRelay(cfg, relay), nil
		}
		return nil, err
	}
	t.backend = backend
	stop := t.stop
	t.spawnTrackedLocked(func() { t.runSignaling(sigCtx) })
	t.spawnTrackedLocked(func() { t.watchConnectTimeout(sigCtx, stop) })
	t.mu.Unlock()
	return t, nil
}

// spawnTrackedLocked launches fn tracked by t.wg if the transport has not been closed yet.
// Caller must hold t.mu. Calling wg.Add under t.mu guarantees Close() (which sets state=ConnClosed under t.mu before wg.Wait) never races with wg.Add.
func (t *WebRTCTransport) spawnTrackedLocked(fn func()) {
	if t.state == ConnClosed {
		return
	}
	t.wg.Add(1)
	go func() {
		defer t.wg.Done()
		fn()
	}()
}

func (t *WebRTCTransport) watchConnectTimeout(ctx context.Context, stop <-chan struct{}) {
	timer := time.NewTimer(t.connectTimeout)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-stop:
		return
	case <-timer.C:
		t.mu.Lock()
		stillConnecting := t.state == ConnConnecting && !t.fallingBack
		t.mu.Unlock()
		if stillConnecting {
			t.failOrFallback(errors.New("net: WebRTC connection timed out"))
		}
	}
}

func (t *WebRTCTransport) runSignaling(ctx context.Context) {
	if t.offerer {
		t.mu.Lock()
		backend := t.backend
		t.mu.Unlock()
		if backend == nil {
			return
		}
		sdp, err := backend.CreateOffer(ctx)
		if err != nil {
			t.failOrFallback(fmt.Errorf("net: create WebRTC offer: %w", err))
			return
		}
		if err := backend.SetLocalDescription(ctx, "offer", sdp); err != nil {
			t.failOrFallback(fmt.Errorf("net: set local WebRTC offer: %w", err))
			return
		}
		if err := t.signaler.SendSignal(ctx, SignalMessage{
			Version: SignalVersion,
			Session: t.session,
			From:    t.localID,
			To:      t.remoteID,
			Kind:    SignalOffer,
			SDP:     sdp,
		}); err != nil {
			t.failOrFallback(fmt.Errorf("net: send WebRTC offer: %w", err))
			return
		}
	}

	for {
		msg, err := t.signaler.RecvSignal(ctx)
		if err != nil {
			t.mu.Lock()
			stillConnecting := t.state == ConnConnecting && !t.fallingBack
			t.mu.Unlock()
			if stillConnecting && !errors.Is(err, context.Canceled) {
				t.failOrFallback(fmt.Errorf("net: receive WebRTC signal: %w", err))
			}
			return
		}
		if t.session != "" && msg.Session != t.session {
			continue
		}
		if msg.From != 0 && msg.From != t.remoteID {
			continue
		}
		if msg.To != 0 && msg.To != t.localID {
			continue
		}

		switch msg.Kind {
		case SignalOffer:
			if t.offerer {
				continue
			}
			t.mu.Lock()
			backend := t.backend
			t.mu.Unlock()
			if backend == nil {
				return
			}
			if err := backend.SetRemoteDescription(ctx, "offer", msg.SDP); err != nil {
				t.failOrFallback(fmt.Errorf("net: set remote WebRTC offer: %w", err))
				return
			}
			t.flushPendingRemoteICE(ctx, backend)
			answerSDP, err := backend.CreateAnswer(ctx)
			if err != nil {
				t.failOrFallback(fmt.Errorf("net: create WebRTC answer: %w", err))
				return
			}
			if err := backend.SetLocalDescription(ctx, "answer", answerSDP); err != nil {
				t.failOrFallback(fmt.Errorf("net: set local WebRTC answer: %w", err))
				return
			}
			if err := t.signaler.SendSignal(ctx, SignalMessage{
				Version: SignalVersion,
				Session: t.session,
				From:    t.localID,
				To:      t.remoteID,
				Kind:    SignalAnswer,
				SDP:     answerSDP,
			}); err != nil {
				t.failOrFallback(fmt.Errorf("net: send WebRTC answer: %w", err))
				return
			}

		case SignalAnswer:
			if !t.offerer {
				continue
			}
			t.mu.Lock()
			backend := t.backend
			t.mu.Unlock()
			if backend == nil {
				return
			}
			if err := backend.SetRemoteDescription(ctx, "answer", msg.SDP); err != nil {
				t.failOrFallback(fmt.Errorf("net: set remote WebRTC answer: %w", err))
				return
			}
			t.flushPendingRemoteICE(ctx, backend)

		case SignalCandidate:
			if msg.Candidate == nil {
				continue
			}
			t.mu.Lock()
			backend := t.backend
			ready := t.remoteDescSet
			if !ready && len(t.pendingRemoteICE) < maxPendingRemoteICE {
				t.pendingRemoteICE = append(t.pendingRemoteICE, *msg.Candidate)
			}
			t.mu.Unlock()
			if ready && backend != nil {
				_ = backend.AddICECandidate(ctx, *msg.Candidate)
			}

		case SignalCandidatesDone:
			t.mu.Lock()
			backend := t.backend
			ready := t.remoteDescSet
			if !ready && len(t.pendingRemoteICE) < maxPendingRemoteICE {
				t.pendingRemoteICE = append(t.pendingRemoteICE, ICECandidate{})
			}
			t.mu.Unlock()
			if ready && backend != nil {
				_ = backend.AddICECandidate(ctx, ICECandidate{})
			}

		case SignalBye:
			t.mu.Lock()
			curState := t.state
			fallingBack := t.fallingBack
			path := t.path
			t.mu.Unlock()
			if curState == ConnConnecting && !fallingBack {
				t.failOrFallback(ErrDisconnected)
			} else if curState == ConnOpen && path == PathDirect {
				t.markDisconnected(ErrDisconnected)
			}
			return
		}
	}
}

func (t *WebRTCTransport) flushPendingRemoteICE(ctx context.Context, backend rtcBackend) {
	t.mu.Lock()
	t.remoteDescSet = true
	queued := t.pendingRemoteICE
	t.pendingRemoteICE = nil
	t.mu.Unlock()
	for _, cand := range queued {
		_ = backend.AddICECandidate(ctx, cand)
	}
}

func (t *WebRTCTransport) handleLocalCandidate(ctx context.Context, cand *ICECandidate) {
	var msg SignalMessage
	if cand == nil {
		msg = SignalMessage{
			Version: SignalVersion,
			Session: t.session,
			From:    t.localID,
			To:      t.remoteID,
			Kind:    SignalCandidatesDone,
		}
	} else {
		cp := *cand
		msg = SignalMessage{
			Version:   SignalVersion,
			Session:   t.session,
			From:      t.localID,
			To:        t.remoteID,
			Kind:      SignalCandidate,
			Candidate: &cp,
		}
	}
	t.mu.Lock()
	active := !t.fallingBack && (t.state == ConnConnecting || (t.state == ConnOpen && t.path == PathDirect))
	if active {
		// Dispatch asynchronously tracked by t.wg so JS onicecandidate never blocks the event loop or leaks past Close.
		t.spawnTrackedLocked(func() {
			_ = t.signaler.SendSignal(ctx, msg)
		})
	}
	t.mu.Unlock()
}

func (t *WebRTCTransport) handleICEStateChange(iceState string) {
	switch iceState {
	case "failed", "closed":
		cause := ErrDisconnected
		if iceState == "failed" {
			cause = errors.New("net: WebRTC ICE connection failed")
		}
		t.mu.Lock()
		if t.fallingBack || t.state == ConnClosed {
			t.mu.Unlock()
			return
		}
		if t.state == ConnConnecting {
			t.spawnTrackedLocked(func() { t.failOrFallback(cause) })
		} else if t.state == ConnOpen && t.path == PathDirect {
			// Dispatch asynchronously so backend.Close() never calls js.Func.Release() synchronously on a JS callback stack.
			t.spawnTrackedLocked(func() { t.markDisconnected(cause) })
		}
		t.mu.Unlock()
	}
}

func (t *WebRTCTransport) handleChannelOpen(reliable bool) {
	t.mu.Lock()
	if t.state != ConnConnecting || t.fallingBack || t.backend == nil {
		t.mu.Unlock()
		return
	}
	if reliable {
		t.relOpen = true
	} else {
		t.unrelOpen = true
	}
	if !t.relOpen || !t.unrelOpen {
		t.mu.Unlock()
		return
	}
	t.state = ConnOpen
	t.path = PathDirect
	t.err = nil
	queued := t.pending
	t.pending = nil
	backend := t.backend
	metrics := t.metrics
	stop := t.stop
	t.spawnTrackedLocked(func() { t.pingLoop(backend, metrics, stop) })
	t.mu.Unlock()

	for _, pf := range queued {
		var err error
		if pf.ch.isReliable() {
			err = backend.SendReliable(pf.frame)
		} else {
			err = backend.SendUnreliable(pf.frame)
		}
		if err == nil && metrics != nil {
			metrics.recordSent(len(pf.frame))
		}
	}
}

func (t *WebRTCTransport) handleChannelMessage(reliable bool, data []byte) {
	if reliable {
		if ch, seq, tok, ok := decodeAppPingFrame(data); ok {
			t.mu.Lock()
			backend := t.backend
			metrics := t.metrics
			open := !t.fallingBack && t.state == ConnOpen && t.path == PathDirect && backend != nil
			t.mu.Unlock()
			if !open {
				return
			}
			if ch == wsAppPongChannel && metrics != nil {
				metrics.handlePong(data[wireHeaderSize:], time.Now())
			} else if ch == wsAppPingChannel {
				_ = backend.SendReliable(encodeAppPingFrame(wsAppPongChannel, seq, tok))
			}
			return
		}
	}
	ch, seq, payload, err := decodeWireFrame(data)
	if err != nil {
		return
	}
	if reliable && !ch.isReliable() {
		return
	}
	if !reliable && !ch.isUnreliable() {
		return
	}
	cp := slices.Clone(payload)
	t.mu.Lock()
	accepting := !t.fallingBack && ((t.state == ConnOpen && t.path == PathDirect) || (t.state == ConnConnecting && t.relay == nil && t.backend != nil))
	if accepting && t.channels.allowsChannel(ch) {
		if !reliable && t.metrics != nil {
			t.metrics.recordDatagramSeq(ch, seq)
		}
		if t.metrics != nil {
			t.metrics.recordRecv(len(data))
		}
		if ch != ChannelUnreliableSequenced || seq > t.seqHigh {
			if ch == ChannelUnreliableSequenced {
				t.seqHigh = seq
			}
			t.inbox.push(Packet{
				From:    t.remoteID,
				Channel: ch,
				Payload: cp,
				Seq:     seq,
			})
		}
	}
	t.mu.Unlock()
}

func (t *WebRTCTransport) handleChannelClosed(reliable bool, cause error) {
	t.mu.Lock()
	if t.fallingBack || t.state == ConnClosed {
		t.mu.Unlock()
		return
	}
	if t.state == ConnConnecting {
		t.spawnTrackedLocked(func() { t.failOrFallback(cause) })
	} else if t.state == ConnOpen && t.path == PathDirect {
		// Dispatch asynchronously so backend.Close() never calls js.Func.Release() synchronously on a JS callback stack.
		t.spawnTrackedLocked(func() { t.markDisconnected(cause) })
	}
	t.mu.Unlock()
}

func (t *WebRTCTransport) pingLoop(backend rtcBackend, metrics *wsLinkMetrics, stop <-chan struct{}) {
	ticker := time.NewTicker(t.pingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			t.mu.Lock()
			if t.state != ConnOpen || t.path != PathDirect || t.backend != backend {
				t.mu.Unlock()
				return
			}
			t.pingSeq++
			seq := t.pingSeq
			t.mu.Unlock()
			tok := metrics.issuePing(time.Now())
			_ = backend.SendReliable(encodeAppPingFrame(wsAppPingChannel, seq, tok))
		}
	}
}

func (t *WebRTCTransport) failOrFallback(cause error) {
	t.mu.Lock()
	if t.state != ConnConnecting || t.fallingBack {
		t.mu.Unlock()
		return
	}
	t.fallingBack = true
	fallback := t.relayFallback
	t.relayFallback = nil
	backend := t.backend
	t.backend = nil
	sigCancel := t.sigCancel
	if fallback == nil {
		t.state = ConnDisconnected
		t.err = cause
		t.pending = nil
		t.mu.Unlock()
		if sigCancel != nil {
			sigCancel()
		}
		if backend != nil {
			_ = backend.Close()
		}
		return
	}
	t.mu.Unlock()

	if sigCancel != nil {
		sigCancel()
	}
	if backend != nil {
		_ = backend.Close()
	}

	relayTx, err := fallback(t.closeCtx)
	if err != nil || relayTx == nil {
		if err == nil {
			err = errors.New("net: relay fallback returned nil Transport")
		}
		t.mu.Lock()
		if t.state == ConnConnecting {
			t.state = ConnDisconnected
			t.err = fmt.Errorf("%v; relay fallback failed: %w", cause, err)
			t.pending = nil
		}
		t.mu.Unlock()
		return
	}

	t.mu.Lock()
	if t.state == ConnClosed {
		t.mu.Unlock()
		_ = relayTx.Close()
		return
	}
	if ir, ok := relayTx.(InboxReporter); ok {
		ir.SetInboxLimits(t.inbox.limits)
	}
	t.relay = relayTx
	t.path = PathRelay
	t.state = ConnOpen
	t.err = nil
	queued := t.pending
	t.pending = nil
	t.mu.Unlock()

	for _, pf := range queued {
		_ = relayTx.Send(pf.to, pf.ch, pf.payload)
	}
}

func (t *WebRTCTransport) markDisconnected(cause error) {
	t.mu.Lock()
	if t.fallingBack || t.state == ConnClosed || t.state == ConnDisconnected {
		t.mu.Unlock()
		return
	}
	t.state = ConnDisconnected
	if cause == nil {
		cause = ErrDisconnected
	}
	t.err = cause
	backend := t.backend
	t.backend = nil
	sigCancel := t.sigCancel
	stop := t.stop
	t.stop = nil
	t.mu.Unlock()

	if sigCancel != nil {
		sigCancel()
	}
	if stop != nil {
		close(stop)
	}
	if backend != nil {
		_ = backend.Close()
	}
}

// Path returns whether this WebRTCTransport is running over direct WebRTC DataChannels (PathDirect), RelayFallback (PathRelay), or still connecting (PathUnknown).
func (t *WebRTCTransport) Path() P2PPath {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.path
}

// State returns the transport's connection state (delegating to RelayFallback when Path() == PathRelay).
func (t *WebRTCTransport) State() ConnState {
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

// Err returns why the transport disconnected or failed (delegating to RelayFallback when Path() == PathRelay), or nil while connecting, open, or closed.
func (t *WebRTCTransport) Err() error {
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

// LocalID returns this peer's ID (delegated to RelayFallback when Path() == PathRelay).
func (t *WebRTCTransport) LocalID() PeerID {
	t.mu.Lock()
	relay := t.relay
	localID := t.localID
	t.mu.Unlock()
	if relay != nil {
		return relay.LocalID()
	}
	return localID
}

// Peers returns the connected remote peer ID(s), or nil unless State() == ConnOpen.
func (t *WebRTCTransport) Peers() []PeerID {
	t.mu.Lock()
	if t.state != ConnOpen {
		t.mu.Unlock()
		return nil
	}
	relay := t.relay
	remoteID := t.remoteID
	t.mu.Unlock()
	if relay != nil {
		return relay.Peers()
	}
	return []PeerID{remoteID}
}

// SetChannelConfig updates the extra reliable lanes accepted by this transport.
func (t *WebRTCTransport) SetChannelConfig(cfg ChannelConfig) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.channels = cfg
}

// Send transmits payload to to (or PeerBroadcast) on ch. Frames sent while ConnConnecting are buffered (up to 256 frames; reliable sends past the cap return ErrReliableBacklog) and flushed once the data channels open or RelayFallback connects.
func (t *WebRTCTransport) Send(to PeerID, ch Channel, payload []byte) error {
	t.mu.Lock()
	if t.relay != nil {
		closed := t.state == ConnClosed
		relay := t.relay
		t.mu.Unlock()
		if closed {
			return ErrClosed
		}
		return relay.Send(to, ch, payload)
	}
	if !t.channels.allowsChannel(ch) {
		t.mu.Unlock()
		return ErrInvalidPacket
	}
	if wireHeaderSize+len(payload) > maxWebRTCMessageSize {
		t.mu.Unlock()
		return ErrPayloadTooLarge
	}
	switch t.state {
	case ConnClosed:
		t.mu.Unlock()
		return ErrClosed
	case ConnDisconnected:
		t.mu.Unlock()
		return ErrDisconnected
	}
	if to != PeerBroadcast && to != t.remoteID {
		t.mu.Unlock()
		return ErrUnknownPeer
	}
	if t.state == ConnConnecting {
		if len(t.pending) >= maxWebRTCPendingFrames {
			t.mu.Unlock()
			if ch.isReliable() {
				return ErrReliableBacklog
			}
			return nil
		}
		if t.seq == nil {
			t.seq = make(map[Channel]uint32)
		}
		t.seq[ch]++
		frame := encodeWireFrame(ch, t.seq[ch], payload)
		t.pending = append(t.pending, rtcPendingFrame{
			to:      to,
			ch:      ch,
			payload: slices.Clone(payload),
			frame:   frame,
		})
		t.mu.Unlock()
		return nil
	}
	if t.seq == nil {
		t.seq = make(map[Channel]uint32)
	}
	t.seq[ch]++
	frame := encodeWireFrame(ch, t.seq[ch], payload)
	backend := t.backend
	metrics := t.metrics
	t.mu.Unlock()

	if backend == nil {
		return ErrDisconnected
	}
	var err error
	if ch.isReliable() {
		err = backend.SendReliable(frame)
	} else {
		err = backend.SendUnreliable(frame)
	}
	if err == nil && metrics != nil {
		metrics.recordSent(len(frame))
	}
	return err
}

// Recv pops the next received packet without blocking.
func (t *WebRTCTransport) Recv() (Packet, bool) {
	t.mu.Lock()
	relay := t.relay
	if relay != nil {
		t.mu.Unlock()
		return relay.Recv()
	}
	pkt, ok := t.inbox.pop()
	t.mu.Unlock()
	return pkt, ok
}

// SetInboxLimits bounds the packets the transport keeps until Recv takes them.
func (t *WebRTCTransport) SetInboxLimits(l InboxLimits) {
	t.mu.Lock()
	relay := t.relay
	t.inbox.setLimits(l)
	t.mu.Unlock()
	if relay != nil {
		if ir, ok := relay.(InboxReporter); ok {
			ir.SetInboxLimits(l)
		}
	}
}

// InboxStats reports what the transport's inbox holds and what its limits dropped or warned about.
func (t *WebRTCTransport) InboxStats() InboxStats {
	t.mu.Lock()
	relay := t.relay
	if relay != nil {
		t.mu.Unlock()
		if ir, ok := relay.(InboxReporter); ok {
			return ir.InboxStats()
		}
		return InboxStats{}
	}
	st := t.inbox.stats()
	t.mu.Unlock()
	return st
}

// LinkStats reports RTT, RTT variance, unreliable sequence-gap loss, and byte/packet counters for peer.
func (t *WebRTCTransport) LinkStats(peer PeerID) (LinkStats, bool) {
	t.mu.Lock()
	relay := t.relay
	if relay != nil {
		t.mu.Unlock()
		if lr, ok := relay.(LinkReporter); ok {
			return lr.LinkStats(peer)
		}
		return LinkStats{}, false
	}
	open := t.state == ConnOpen && t.path == PathDirect && peer == t.remoteID
	metrics := t.metrics
	t.mu.Unlock()
	if !open || metrics == nil {
		return LinkStats{}, false
	}
	return metrics.snapshot(), true
}

// Close closes the RTCPeerConnection, dual RTCDataChannels (releasing all browser js.Func callbacks on js/wasm), cancels any in-flight RelayFallback dial, and waits for all background goroutines to exit cleanly.
func (t *WebRTCTransport) Close() error {
	t.mu.Lock()
	if t.state == ConnClosed {
		t.mu.Unlock()
		return nil
	}
	t.state = ConnClosed
	t.err = nil
	t.pending = nil
	t.pendingRemoteICE = nil
	t.relayFallback = nil
	backend := t.backend
	t.backend = nil
	relay := t.relay
	t.relay = nil
	sigCancel := t.sigCancel
	t.sigCancel = nil
	closeCancel := t.closeCancel
	stop := t.stop
	t.stop = nil
	t.mu.Unlock()

	if sigCancel != nil {
		sigCancel()
	}
	if closeCancel != nil {
		closeCancel()
	}
	if stop != nil {
		close(stop)
	}
	var firstErr error
	if backend != nil {
		if err := backend.Close(); err != nil {
			firstErr = err
		}
	}
	if relay != nil {
		if err := relay.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	t.wg.Wait()
	return firstErr
}

var (
	_ Transport     = (*WebRTCTransport)(nil)
	_ InboxReporter = (*WebRTCTransport)(nil)
	_ LinkReporter  = (*WebRTCTransport)(nil)
)
