package netplay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"sync"
	"time"
)

const (
	// SignalVersion is the JSON wire protocol version carried in SignalMessage.Version.
	SignalVersion = 1

	// MaxSignalSize is the maximum encoded JSON byte length accepted by EncodeSignal and DecodeSignal (64 KiB).
	MaxSignalSize = 64 << 10

	// RealtimeSignalType is the default realtime envelope message type used by RealtimeSignaler.
	RealtimeSignalType = "signal"

	defaultSignalBufferSize = 64
	defaultSignalPollPeriod = 2 * time.Millisecond
)

var (
	// ErrInvalidSignal reports a malformed, unsupported, or oversized signaling message.
	ErrInvalidSignal = errors.New("net: invalid signal message")
	// ErrSignalClosed reports an operation on a closed Signaler.
	ErrSignalClosed = errors.New("net: signaler closed")
)

// SignalKind identifies the purpose of a SignalMessage exchanged during P2P or WebRTC session setup.
type SignalKind string

const (
	// SignalOffer carries a WebRTC SDP offer (or native P2P session offer carrying ephemeral key material).
	SignalOffer SignalKind = "offer"
	// SignalAnswer carries a WebRTC SDP answer.
	SignalAnswer SignalKind = "answer"
	// SignalCandidate carries one ICE or UDP address candidate.
	SignalCandidate SignalKind = "candidate"
	// SignalCandidatesDone notifies the peer that initial candidate gathering has finished.
	SignalCandidatesDone SignalKind = "candidates_done"
	// SignalBye notifies the peer that signaling or the P2P session is closing.
	SignalBye SignalKind = "bye"
)

// CandidateType classifies how a P2P/ICE address candidate was obtained.
type CandidateType string

const (
	// CandidateHost is a local interface address bound directly on the host.
	CandidateHost CandidateType = "host"
	// CandidateServerReflexive is a public NAT-mapped address learned from a STUN server.
	CandidateServerReflexive CandidateType = "srflx"
	// CandidatePeerReflexive is an address discovered from an authenticated incoming probe.
	CandidatePeerReflexive CandidateType = "prflx"
	// CandidateRelay is an address allocated on a relay/TURN server.
	CandidateRelay CandidateType = "relay"
)

// ICECandidate describes one WebRTC ICE candidate or native UDP hole-punching candidate.
type ICECandidate struct {
	// Candidate is the WebRTC SDP candidate string ("candidate:...") or, for native UDP candidates, the canonical host:port string.
	Candidate string `json:"candidate,omitempty"`
	// SDPMid is the WebRTC media stream identification tag associated with Candidate.
	SDPMid string `json:"sdpMid,omitempty"`
	// SDPMLineIndex is the zero-based WebRTC media description index associated with Candidate.
	SDPMLineIndex *uint16 `json:"sdpMLineIndex,omitempty"`
	// Type classifies the candidate ("host", "srflx", "prflx", or "relay").
	Type CandidateType `json:"type,omitempty"`
	// Addr is the canonical ip:port string for native UDP candidates.
	Addr string `json:"addr,omitempty"`
	// Priority is an optional ICE candidate priority hint.
	Priority uint32 `json:"priority,omitempty"`
}

// SignalMessage is a versioned JSON signaling frame exchanged out-of-band between two peers before direct media flows.
type SignalMessage struct {
	// Version must be SignalVersion (1); EncodeSignal populates it automatically when zero.
	Version int `json:"v"`
	// Session optionally scopes signaling messages to a lobby, room, or match ID.
	Session string `json:"session,omitempty"`
	// From is the sending peer's ID.
	From PeerID `json:"from"`
	// To is the intended recipient peer's ID.
	To PeerID `json:"to"`
	// Kind selects the signaling payload type.
	Kind SignalKind `json:"kind"`
	// SDP carries the WebRTC Session Description Protocol text for SignalOffer and SignalAnswer.
	SDP string `json:"sdp,omitempty"`
	// Candidate carries the ICE/UDP candidate for SignalCandidate.
	Candidate *ICECandidate `json:"candidate,omitempty"`
	// Token optionally carries base64url-encoded key-exchange material (such as a 32-byte ephemeral X25519 public key) or an application session tag.
	Token string `json:"token,omitempty"`
}

// Validate checks that m has a supported version, valid Kind, and required payload fields.
func (m SignalMessage) Validate() error {
	if m.Version != SignalVersion {
		return fmt.Errorf("%w: unsupported version %d", ErrInvalidSignal, m.Version)
	}
	switch m.Kind {
	case SignalOffer, SignalAnswer:
		if m.SDP == "" && m.Token == "" {
			return fmt.Errorf("%w: %s requires sdp or token", ErrInvalidSignal, m.Kind)
		}
	case SignalCandidate:
		if m.Candidate == nil || (m.Candidate.Candidate == "" && m.Candidate.Addr == "") {
			return fmt.Errorf("%w: candidate message missing candidate address", ErrInvalidSignal)
		}
		if m.Candidate.Addr != "" {
			ap, err := netip.ParseAddrPort(m.Candidate.Addr)
			if err != nil || !ap.IsValid() || ap.Port() == 0 {
				return fmt.Errorf("%w: invalid candidate addr %q", ErrInvalidSignal, m.Candidate.Addr)
			}
		}
		switch m.Candidate.Type {
		case "", CandidateHost, CandidateServerReflexive, CandidatePeerReflexive, CandidateRelay:
		default:
			return fmt.Errorf("%w: unknown candidate type %q", ErrInvalidSignal, m.Candidate.Type)
		}
	case SignalCandidatesDone, SignalBye:
	default:
		return fmt.Errorf("%w: unknown kind %q", ErrInvalidSignal, m.Kind)
	}
	return nil
}

// EncodeSignal validates m (defaulting Version 0 to SignalVersion) and serializes it as deterministic JSON bounded by MaxSignalSize.
func EncodeSignal(m SignalMessage) ([]byte, error) {
	if m.Version == 0 {
		m.Version = SignalVersion
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidSignal, err)
	}
	if len(raw) > MaxSignalSize {
		return nil, fmt.Errorf("%w: size %d exceeds %d", ErrInvalidSignal, len(raw), MaxSignalSize)
	}
	return raw, nil
}

// DecodeSignal strictly parses one JSON SignalMessage, refusing unknown fields, trailing tokens, unsupported versions, and oversized payloads.
func DecodeSignal(data []byte) (SignalMessage, error) {
	if len(data) == 0 || len(data) > MaxSignalSize {
		return SignalMessage{}, fmt.Errorf("%w: invalid size %d", ErrInvalidSignal, len(data))
	}
	var m SignalMessage
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return SignalMessage{}, fmt.Errorf("%w: %w", ErrInvalidSignal, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return SignalMessage{}, fmt.Errorf("%w: trailing JSON data", ErrInvalidSignal)
	}
	if err := m.Validate(); err != nil {
		return SignalMessage{}, err
	}
	return m, nil
}

// Signaler exchanges out-of-band SignalMessage frames between two peers during P2P hole-punching or WebRTC negotiation.
//
// Implementations must respect ctx cancellation in both SendSignal and RecvSignal.
type Signaler interface {
	SendSignal(ctx context.Context, msg SignalMessage) error
	RecvSignal(ctx context.Context) (SignalMessage, error)
}

// MemorySignaler is a deterministic in-memory Signaler endpoint created by NewMemorySignalerPair for tests and local pairing.
type MemorySignaler struct {
	sendCh chan []byte
	recvCh chan []byte
	done   chan struct{}
	peer   *MemorySignaler

	mu     sync.Mutex
	closed bool
}

// NewMemorySignalerPair returns two connected MemorySignaler endpoints where messages sent on one are received on the other via EncodeSignal/DecodeSignal round-trips.
func NewMemorySignalerPair() (a, b *MemorySignaler) {
	ab := make(chan []byte, defaultSignalBufferSize)
	ba := make(chan []byte, defaultSignalBufferSize)
	a = &MemorySignaler{sendCh: ab, recvCh: ba, done: make(chan struct{})}
	b = &MemorySignaler{sendCh: ba, recvCh: ab, done: make(chan struct{})}
	a.peer = b
	b.peer = a
	return a, b
}

// SendSignal encodes msg and delivers it to the paired endpoint.
func (s *MemorySignaler) SendSignal(ctx context.Context, msg SignalMessage) error {
	if ctx == nil {
		ctx = context.Background()
	}
	raw, err := EncodeSignal(msg)
	if err != nil {
		return err
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return ErrSignalClosed
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.done:
		return ErrSignalClosed
	case <-s.peer.done:
		return ErrSignalClosed
	case s.sendCh <- raw:
		return nil
	}
}

// RecvSignal waits for and decodes the next SignalMessage from the paired endpoint.
func (s *MemorySignaler) RecvSignal(ctx context.Context) (SignalMessage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case raw := <-s.recvCh:
		return DecodeSignal(raw)
	default:
	}
	select {
	case <-ctx.Done():
		return SignalMessage{}, ctx.Err()
	case <-s.done:
		return SignalMessage{}, ErrSignalClosed
	case raw := <-s.recvCh:
		return DecodeSignal(raw)
	case <-s.peer.done:
		// Drain any message buffered before the peer closed.
		select {
		case raw := <-s.recvCh:
			return DecodeSignal(raw)
		default:
			return SignalMessage{}, ErrSignalClosed
		}
	}
}

// Close closes this signaling endpoint and unblocks any waiting SendSignal or RecvSignal calls.
func (s *MemorySignaler) Close() error {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.done)
	}
	s.mu.Unlock()
	return nil
}

// TransportSignaler adapts any netplay.Transport (such as a gameserver room client, RelayTransport, or Router.Sub(KindSignaling)) into a Signaler over ChannelReliableOrdered.
type TransportSignaler struct {
	tx            Transport
	remotePeer    PeerID
	forwarderPeer PeerID
	session       string
	pollEvery     time.Duration

	mu     sync.Mutex
	closed bool
	done   chan struct{}
}

// TransportSignalerConfig configures a TransportSignaler.
type TransportSignalerConfig struct {
	// RemotePeer is the remote peer's PeerID. When non-zero and ForwarderPeer is zero, SendSignal targets RemotePeer and RecvSignal requires pkt.From == RemotePeer so another peer cannot spoof msg.From.
	RemotePeer PeerID
	// ForwarderPeer, when non-zero, identifies a trusted server/relay peer (such as a gameserver host) that forwards SignalMessages on behalf of RemotePeer: SendSignal targets ForwarderPeer and RecvSignal requires pkt.From == ForwarderPeer (and msg.From == RemotePeer when RemotePeer is non-zero).
	ForwarderPeer PeerID
	// Session optionally filters incoming SignalMessages by Session when non-empty.
	Session string
	// PollInterval sets how often RecvSignal polls Transport.Recv; zero uses 2ms.
	PollInterval time.Duration
}

// NewTransportSignaler wraps tx (for example a gameserver connection or router.Sub(KindSignaling)) as a Signaler.
// Closing the TransportSignaler does not close tx, allowing callers to keep the lobby or relay transport open.
func NewTransportSignaler(tx Transport, cfg TransportSignalerConfig) (*TransportSignaler, error) {
	if tx == nil {
		return nil, errors.New("net: transport signaler requires a non-nil Transport")
	}
	poll := cfg.PollInterval
	if poll <= 0 {
		poll = defaultSignalPollPeriod
	}
	return &TransportSignaler{
		tx:            tx,
		remotePeer:    cfg.RemotePeer,
		forwarderPeer: cfg.ForwarderPeer,
		session:       cfg.Session,
		pollEvery:     poll,
		done:          make(chan struct{}),
	}, nil
}

// SendSignal encodes msg and transmits it over the underlying Transport on ChannelReliableOrdered.
func (s *TransportSignaler) SendSignal(ctx context.Context, msg SignalMessage) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return ErrSignalClosed
	}
	if msg.Session == "" && s.session != "" {
		msg.Session = s.session
	}
	raw, err := EncodeSignal(msg)
	if err != nil {
		return err
	}
	target := s.forwarderPeer
	if target == 0 {
		target = s.remotePeer
	}
	if target == 0 {
		target = msg.To
	}
	return s.tx.Send(target, ChannelReliableOrdered, raw)
}

func (s *TransportSignaler) underlyingClosedErr() error {
	if sr, ok := s.tx.(interface{ State() ConnState }); ok {
		switch sr.State() {
		case ConnClosed:
			return ErrSignalClosed
		case ConnDisconnected:
			if er, ok := s.tx.(interface{ Err() error }); ok {
				if err := er.Err(); err != nil {
					return err
				}
			}
			return ErrDisconnected
		}
	} else if er, ok := s.tx.(interface{ Err() error }); ok {
		if err := er.Err(); err != nil {
			return err
		}
	}
	return nil
}

// RecvSignal polls the underlying Transport until a valid matching SignalMessage arrives, the underlying transport closes/disconnects, ctx expires, or Close is called.
func (s *TransportSignaler) RecvSignal(ctx context.Context) (SignalMessage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ticker := time.NewTicker(s.pollEvery)
	defer ticker.Stop()

	for {
		for {
			pkt, ok := s.tx.Recv()
			if !ok {
				break
			}
			msg, err := DecodeSignal(pkt.Payload)
			if err != nil {
				continue
			}
			if s.session != "" && msg.Session != s.session {
				continue
			}
			if s.forwarderPeer != 0 {
				if pkt.From != s.forwarderPeer {
					continue
				}
				if s.remotePeer != 0 && msg.From != s.remotePeer {
					continue
				}
			} else if s.remotePeer != 0 {
				// Authenticate the transport-level sender so another peer cannot spoof msg.From.
				if pkt.From != s.remotePeer {
					continue
				}
				if msg.From != 0 && msg.From != s.remotePeer {
					continue
				}
			}
			return msg, nil
		}
		if err := s.underlyingClosedErr(); err != nil {
			return SignalMessage{}, err
		}
		select {
		case <-ctx.Done():
			return SignalMessage{}, ctx.Err()
		case <-s.done:
			return SignalMessage{}, ErrSignalClosed
		case <-ticker.C:
		}
	}
}

// Close stops waiting RecvSignal calls without closing the underlying Transport.
func (s *TransportSignaler) Close() error {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.done)
	}
	s.mu.Unlock()
	return nil
}

// RealtimeEnvelopeSender matches (*realtime/client.Client).Send so RealtimeSignaler integrates directly with pkg/online/realtime/client without introducing an import dependency on pkg/online/realtime.
type RealtimeEnvelopeSender interface {
	Send(msgType string, body any) error
}

// RealtimeSignalEnvelope is the JSON body sent through a realtime WebSocket envelope (default type RealtimeSignalType = "signal") and delivered back to the target account via a realtime Notification.
type RealtimeSignalEnvelope struct {
	Target string        `json:"target,omitempty"`
	Signal SignalMessage `json:"signal"`
}

// RealtimeSignalerConfig configures a RealtimeSignaler.
type RealtimeSignalerConfig struct {
	// Sender transmits outbound RealtimeSignalEnvelope bodies (for example *realtime/client.Client). Used when SendFunc is nil.
	Sender RealtimeEnvelopeSender
	// SendFunc overrides Sender when custom context-aware dispatch (such as Request or HTTP/gameserver forwarding) is preferred.
	SendFunc func(ctx context.Context, env RealtimeSignalEnvelope) error
	// MessageType is the realtime envelope type passed to Sender.Send; empty defaults to RealtimeSignalType ("signal").
	MessageType string
	// Target is the remote account or room identifier stamped on outbound RealtimeSignalEnvelope.Target.
	Target string
	// Session optionally stamps outbound messages and filters inbound messages when non-empty.
	Session string
	// BufferSize bounds queued inbound signals before Push drops the oldest entry; zero uses 64.
	BufferSize int
}

// RealtimeSignaler bridges pkg/online/realtime (or any push-based JSON signaling channel) to the netplay.Signaler interface.
// Callers pass *realtime/client.Client as Sender and feed incoming notification payloads into Push or PushMessage from the game loop's realtime event drain.
type RealtimeSignaler struct {
	sender   RealtimeEnvelopeSender
	sendFunc func(ctx context.Context, env RealtimeSignalEnvelope) error
	msgType  string
	target   string
	session  string
	inbox    chan SignalMessage
	done     chan struct{}

	mu     sync.Mutex
	closed bool
}

// NewRealtimeSignaler validates cfg and returns a Signaler ready for DialP2P or DialWebRTC.
func NewRealtimeSignaler(cfg RealtimeSignalerConfig) (*RealtimeSignaler, error) {
	if cfg.Sender == nil && cfg.SendFunc == nil {
		return nil, errors.New("net: realtime signaler requires Sender or SendFunc")
	}
	msgType := cfg.MessageType
	if msgType == "" {
		msgType = RealtimeSignalType
	}
	bufSize := cfg.BufferSize
	if bufSize <= 0 {
		bufSize = defaultSignalBufferSize
	}
	return &RealtimeSignaler{
		sender:   cfg.Sender,
		sendFunc: cfg.SendFunc,
		msgType:  msgType,
		target:   cfg.Target,
		session:  cfg.Session,
		inbox:    make(chan SignalMessage, bufSize),
		done:     make(chan struct{}),
	}, nil
}

// SendSignal validates msg and dispatches it as a RealtimeSignalEnvelope.
func (s *RealtimeSignaler) SendSignal(ctx context.Context, msg SignalMessage) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return ErrSignalClosed
	}
	if msg.Version == 0 {
		msg.Version = SignalVersion
	}
	if msg.Session == "" && s.session != "" {
		msg.Session = s.session
	}
	if err := msg.Validate(); err != nil {
		return err
	}
	env := RealtimeSignalEnvelope{
		Target: s.target,
		Signal: msg,
	}
	if s.sendFunc != nil {
		return s.sendFunc(ctx, env)
	}
	return s.sender.Send(s.msgType, env)
}

// Push decodes raw JSON carrying either a SignalMessage or a RealtimeSignalEnvelope (for example realtime.Notification.Content) and enqueues it for RecvSignal.
func (s *RealtimeSignaler) Push(raw []byte) error {
	if len(raw) == 0 || len(raw) > MaxSignalSize {
		return fmt.Errorf("%w: invalid size %d", ErrInvalidSignal, len(raw))
	}
	if msg, err := DecodeSignal(raw); err == nil {
		return s.PushMessage(msg)
	}
	var env RealtimeSignalEnvelope
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&env); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidSignal, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: trailing JSON data", ErrInvalidSignal)
	}
	if err := env.Signal.Validate(); err != nil {
		return err
	}
	return s.PushMessage(env.Signal)
}

// PushMessage validates msg and enqueues it for RecvSignal. Messages for a different Session are ignored.
func (s *RealtimeSignaler) PushMessage(msg SignalMessage) error {
	if msg.Version == 0 {
		msg.Version = SignalVersion
	}
	if err := msg.Validate(); err != nil {
		return err
	}
	if s.session != "" && msg.Session != s.session {
		return nil
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return ErrSignalClosed
	}
	select {
	case s.inbox <- msg:
		return nil
	default:
		// Drop oldest unread signal to keep inbox bounded without blocking the caller's event loop.
		select {
		case <-s.inbox:
		default:
		}
		select {
		case s.inbox <- msg:
		default:
		}
		return nil
	}
}

// RecvSignal waits for the next pushed SignalMessage, ctx cancellation, or Close.
func (s *RealtimeSignaler) RecvSignal(ctx context.Context) (SignalMessage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case msg := <-s.inbox:
		return msg, nil
	default:
	}
	select {
	case <-ctx.Done():
		return SignalMessage{}, ctx.Err()
	case <-s.done:
		return SignalMessage{}, ErrSignalClosed
	case msg := <-s.inbox:
		return msg, nil
	}
}

// Close closes the signaler and unblocks any waiting RecvSignal call.
func (s *RealtimeSignaler) Close() error {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.done)
	}
	s.mu.Unlock()
	return nil
}

var (
	_ Signaler = (*MemorySignaler)(nil)
	_ Signaler = (*TransportSignaler)(nil)
	_ Signaler = (*RealtimeSignaler)(nil)
)
