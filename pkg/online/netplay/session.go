package netplay

import (
	"crypto/ecdh"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// DuplicatePolicy decides what a server transport does when Auth.Identify returns an account that already has a live session, connected or inside its grace period.
type DuplicatePolicy uint8

const (
	// ReplaceOld (the default) ends the existing session as a kick with reason "replaced" before admitting the new handshake, discarding its resume secret so it cannot come back.
	ReplaceOld DuplicatePolicy = iota
	// RejectNew refuses the new handshake with RejectAlreadySignedIn while leaving the existing session untouched.
	RejectNew
)

// String returns the policy's name.
func (p DuplicatePolicy) String() string {
	switch p {
	case ReplaceOld:
		return "replace old"
	case RejectNew:
		return "reject new"
	default:
		return "unknown"
	}
}

// Auth configures the connection handshake that ListenWebSocket, ListenWebTransport, and ListenUDPServer run before a peer may send or receive game packets.
//
// The zero value accepts every client, assigns its ID and treats a dropped connection as a leave. A server reachable from the internet should set Verify, VerifyHello or Identify: without one anyone may join, up to MaxPeers.
type Auth struct {
	// Verify checks the credential a client presented and the ID the server is about to assign it. A non-nil error rejects the client: it never reaches Recv, Peers or NextEvent, and the error's text is sent back as the reason. Nil accepts every client. VerifyHello takes precedence when both are set. Setting Verify alongside Identify is an error.
	//
	// The WebSocket server calls Verify on the client's own goroutine. The UDP server calls it on its receive goroutine, so a slow Verify delays every UDP peer's packets; check a signed token locally rather than calling a remote service there. The UDP server runs it only for a client that echoed the cookie sent to its address, so datagrams with spoofed source addresses never reach it.
	Verify func(peer PeerID, token []byte) error
	// VerifyHello is Verify with the client's build string, so a server can refuse an outdated build or answer with a code. It runs wherever Verify does. Return a *RejectError to choose the code and retry hint the client sees; any other error is reported as RejectInvalidToken. Setting VerifyHello alongside Identify is an error.
	VerifyHello func(Hello) error
	// Identify checks the credential a client presented and returns the account it stands for; "" means anonymous (never deduplicated). It runs off-lock wherever Verify does. Return a *RejectError to choose the reject code and retry hint; any other error is reported as RejectInvalidToken. Setting Identify alongside Verify or VerifyHello makes the server constructor return an error.
	Identify func(peer PeerID, token []byte) (account string, err error)
	// DuplicateLogin decides what happens when Identify returns an account that already has a session, connected or inside its grace period: ReplaceOld (default) or RejectNew. A resume with a valid secret is the same session, never a duplicate.
	DuplicateLogin DuplicatePolicy
	// MinClientVersion is the oldest client build the server admits, as dotted numbers such as "1.4.0": a hello that reports a lower version, or one with no parsable version, is refused with RejectUpdateRequired. A MinClientVersion that is not dotted numbers leaves the gate off rather than refusing every client.
	MinClientVersion string
	// GracePeriod is how long a dropped peer keeps its ID and session. A client that reconnects within it resumes with the same ID and NextEvent reports PeerResumed; once it passes, NextEvent reports PeerLeft. Zero reports PeerLeft as soon as the connection drops.
	GracePeriod time.Duration
	// MaxGracePeriod caps what ExtendGrace grants one peer; zero means no cap. It applies only to ExtendGrace, so a value below GracePeriod leaves every peer the default and makes extensions a no-op rather than shortening their window.
	MaxGracePeriod time.Duration
	// IdleTimeout is how long a peer may stay silent before the server counts it as dropped; 10 seconds when zero, and a value below 3 seconds is raised to 3 seconds. UDP clients ping every second while idle, so a gap of up to 2 seconds is normal. A WebSocket server pings each client every third of IdleTimeout and drops one that sends no frame, not even the pong, for IdleTimeout, so a client whose network vanished without closing the TCP connection does not keep its session forever. The WebSocket timeout runs on the wall clock, not on Now.
	IdleTimeout time.Duration
	// MaxPeers is the most sessions the server holds at once, counting peers inside their grace period and handshakes waiting on Verify; 1024 when zero. A client past it is rejected with the reason "server full", so a flood of handshakes cannot grow the server without bound.
	MaxPeers int
	// Now is the clock for grace periods and idle timeouts; nil uses time.Now.
	Now func() time.Time
	// StaticKey is the server's static X25519 private key for ListenUDPServer's Noise NK handshake. When nil, ListenUDPServer generates a fresh X25519 key pair (available via UDPServer.PublicKey); set a persistent key when clients know it from configuration rather than a matchmaking ticket, or must reconnect across server restarts. A non-X25519 key makes ListenUDPServer return ErrInvalidKey. Ignored by WebSocket servers, which use TLS.
	StaticKey *ecdh.PrivateKey
	// Channels declares extra independent reliable ordered lanes and below-MTU fragmentation limits for the server transport. Zero uses the defaults (no extra lanes, 1200-byte MTU, 1 MiB per-peer reassembly cap).
	Channels ChannelConfig
	// Compression configures optional payload compression for the server transport: RFC 7692 permessage-deflate negotiation on WebSocketServer, and opt-in per-packet deflate compression on UDPServer. Off by default (Enabled: false); UDPServer still inflates compressed packets from peers that enable compression.
	Compression CompressionConfig
	// Congestion configures per-peer send-rate control, pacing, coalescing, and over-budget unreliable policy on UDPServer. Zero uses DefaultCongestionConfig (with MTU defaulting to Channels.mtu()).
	Congestion CongestionConfig
	// TrustedProxies lists reverse-proxy IP addresses or CIDR ranges (such as "127.0.0.1", "10.0.0.0/8", or "fc00::/7") whose Forwarded and X-Forwarded-For upgrade headers WebSocketServer and WebTransportServer trust when resolving a client's RemoteAddr. When empty (the default), forwarded headers are always ignored and the immediate socket peer address is used. When both headers are present, RFC 7239 Forwarded takes precedence over X-Forwarded-For, so proxies that only emit one should strip client-supplied values of the other. Invalid IPs, invalid CIDRs, or zoned IPv6 addresses make the server constructor return an error. Ignored by UDPServer.
	TrustedProxies []string
	// PreAuth configures pre-authentication handshake rate limits, concurrent handshake caps, per-IP active connection caps, and initial IP/CIDR bans enforced before Auth.Verify or expensive cryptographic work runs on WebSocketServer, UDPServer, and WebTransportServer.
	PreAuth PreAuthLimits
}

// DialOptions is what a client presents in the connection handshake: its credential, the build string the server may gate on, an optional resume token, channel configuration, and optional compression configuration.
type DialOptions struct {
	// Token is the credential Auth.Verify or Auth.VerifyHello checks.
	Token []byte
	// ClientVersion is the client's build, such as "1.4.2"; the server's Auth.MinClientVersion refuses an older one with RejectUpdateRequired and Auth.VerifyHello sees it.
	ClientVersion string
	// Resume is a ResumeToken from an earlier session, so a dial within the server's grace period resumes it instead of joining again. A malformed token returns ErrInvalidResumeToken without dialing.
	Resume string
	// Channels declares extra independent reliable ordered lanes and below-MTU fragmentation limits for the client transport. Zero uses the defaults (no extra lanes, 1200-byte MTU, 1 MiB per-peer reassembly cap).
	Channels ChannelConfig
	// Compression configures optional payload compression for the client transport: RFC 7692 permessage-deflate negotiation on native WebSocketTransport, and opt-in per-packet deflate compression on UDPClient. Off by default (Enabled: false); UDPClient still inflates compressed packets from servers that enable compression.
	Compression CompressionConfig
	// Congestion configures per-peer send-rate control, pacing, coalescing, and over-budget unreliable policy on UDPClient. Zero uses DefaultCongestionConfig (with MTU defaulting to Channels.mtu()).
	Congestion CongestionConfig
}

// PeerEventKind is what happened to a peer's session.
type PeerEventKind uint8

const (
	// PeerJoined reports a client that passed the handshake and received a new ID.
	PeerJoined PeerEventKind = iota + 1
	// PeerDropped reports a connection that broke without a goodbye; the peer keeps its ID for Auth.GracePeriod.
	PeerDropped
	// PeerResumed reports a dropped peer that reconnected within the grace period with its old ID.
	PeerResumed
	// PeerLeft reports a peer that closed its connection, or whose grace period ran out. Its ID is gone.
	PeerLeft
)

// String returns the event kind's name.
func (k PeerEventKind) String() string {
	switch k {
	case PeerJoined:
		return "joined"
	case PeerDropped:
		return "dropped"
	case PeerResumed:
		return "resumed"
	case PeerLeft:
		return "left"
	default:
		return "unknown"
	}
}

// validateAuth rejects conflicting or unknown Auth settings before a server starts listening.
func validateAuth(auth Auth) error {
	if auth.Identify != nil && (auth.Verify != nil || auth.VerifyHello != nil) {
		return errors.New("net: Auth.Identify cannot be set with Verify or VerifyHello")
	}
	if auth.DuplicateLogin != ReplaceOld && auth.DuplicateLogin != RejectNew {
		return fmt.Errorf("net: unknown Auth.DuplicateLogin policy %d", auth.DuplicateLogin)
	}
	if err := auth.Compression.Validate(); err != nil {
		return err
	}
	if _, err := parseTrustedProxies(auth.TrustedProxies); err != nil {
		return err
	}
	if err := auth.PreAuth.Validate(); err != nil {
		return err
	}
	return nil
}

// PeerEvent is one change to a peer's session, reported by a server's NextEvent.
type PeerEvent struct {
	Kind PeerEventKind
	Peer PeerID
	// Account is the account Auth.Identify bound to this session, empty for anonymous sessions or servers without Identify.
	Account string
	// Reason is why a server removed the peer: the reason given to WebSocketServer.Kick or UDPServer.Kick, "replaced" when a duplicate login ended the session under ReplaceOld, or "outbox full" when a WebSocketServer or WebTransportServer ended the session because the client's reliable frames no longer fit its outbox (see OutboxLimits). It is empty for every other event.
	Reason string
}

// PeerEvents is implemented by the server transports that run the connection handshake. NextEvent pops the next session change without blocking; grace periods and idle timeouts are checked when it is called, so a server polls it every tick alongside Recv.
type PeerEvents interface {
	NextEvent() (PeerEvent, bool)
}

// ConnState is a client transport's connection state.
type ConnState uint8

const (
	// ConnConnecting is a client whose handshake has not finished.
	ConnConnecting ConnState = iota
	// ConnOpen is a client the server accepted.
	ConnOpen
	// ConnDisconnected is a client whose connection dropped or was rejected; Reconnect may resume it.
	ConnDisconnected
	// ConnClosed is a client closed with Close.
	ConnClosed
)

// String returns the state's name.
func (s ConnState) String() string {
	switch s {
	case ConnConnecting:
		return "connecting"
	case ConnOpen:
		return "open"
	case ConnDisconnected:
		return "disconnected"
	case ConnClosed:
		return "closed"
	default:
		return "unknown"
	}
}

// MaxTokenSize is the largest credential a client may present in the handshake.
const MaxTokenSize = 4096

var (
	// ErrRejected matches (with errors.Is) the *RejectError a client gets when the server refuses its handshake.
	ErrRejected = errors.New("net: connection rejected")
	// ErrDisconnected is returned when sending on a client whose connection dropped, or to a server peer inside its grace period.
	ErrDisconnected = errors.New("net: peer disconnected")
	// ErrTokenTooLarge is returned when a token exceeds MaxTokenSize.
	ErrTokenTooLarge = errors.New("net: token too large")
	// ErrInvalidKey is returned when a Noise X25519 key is missing or uses another curve, or when AddPeerKey receives an all-zero key.
	ErrInvalidKey = errors.New("net: invalid key")
	// ErrSequenceExhausted is returned when a UDP session or keyed peer reaches the end of its 32-bit sequence space and cannot send without reusing an AEAD nonce. Call Reconnect (or re-register the peer with a new key) to rekey.
	ErrSequenceExhausted = errors.New("net: session sequence exhausted")
	// ErrKicked matches (with errors.Is) the *KickError a client gets when the server ends its session with WebSocketServer.Kick or UDPServer.Kick.
	ErrKicked = errors.New("net: kicked by server")
)

// RejectError is the reason a server gave for refusing a client's handshake: a stable code a client may branch on, the human-readable reason beside it and, when the server knows, how long to wait before trying again.
type RejectError struct {
	Code       RejectCode
	Reason     string
	RetryAfter time.Duration
}

// Error returns the rejection with its code and reason.
func (e *RejectError) Error() string {
	if e.Code == RejectUnspecified {
		return "net: connection rejected: " + e.Reason
	}
	return "net: connection rejected: " + e.Code.String() + ": " + e.Reason
}

// Is reports whether target is ErrRejected.
func (e *RejectError) Is(target error) bool {
	return target == ErrRejected
}

// KickError is the reason a server gave for removing a client's session with WebSocketServer.Kick or UDPServer.Kick.
type KickError struct {
	Reason string
}

// Error returns the kick with its reason.
func (e *KickError) Error() string {
	return "net: kicked by server: " + e.Reason
}

// Is reports whether target is ErrKicked.
func (e *KickError) Is(target error) bool {
	return target == ErrKicked
}

// truncateReason caps a kick or rejection reason at limit bytes, cutting on a rune boundary so a truncated reason stays valid UTF-8.
func truncateReason(reason string, limit int) string {
	if len(reason) <= limit {
		return reason
	}
	reason = reason[:limit]
	for !utf8.ValidString(reason) {
		reason = reason[:len(reason)-1]
	}
	return reason
}

// Handshake wire format, version 2. Every message starts with its type and the version, and the server echoes the client's nonce so a client can match a reply to its hello.
//
//	hello:   type(1) version(1)=2 nonce(16) resumePeer(4) resumeSecret(16) tokenLen(2) token clientVersionLen(1) clientVersion
//	welcome: type(1) version(1)=2 nonce(16) peer(4) server(4) resumed(1) secret(16) key(32)
//	reject:  type(1) version(1)=2 nonce(16) code(1) retryAfterSeconds(4) reasonLen(2) reason
//
// A version-1 client cannot read a version-2 reject, so the server answers a version-1 hello with the old reject layout, which carries no code:
//
//	reject (v1): type(1) version(1)=1 nonce(16) reasonLen(2) reason
const (
	hsVersion    = 2
	hsHello      = 0xA1
	hsWelcome    = 0xA2
	hsReject     = 0xA3
	hsNonceSize  = 16
	hsSecretSize = 16
	hsKeySize    = 32
	hsMaxReason  = 256
	// hsMaxClientVersion bounds the build string a client sends, so a handshake frame stays small.
	hsMaxClientVersion = 64

	// udpMinHello is the smallest hello a UDP server answers. A reply is never longer than the hello that caused it, so the server cannot amplify a spoofed request.
	udpMinHello = 128

	// udpMinIdle is the shortest Auth.IdleTimeout a UDP server uses: a client pings once a second, checked on a one-second ticker, so a healthy idle client can go up to 2 seconds between datagrams.
	udpMinIdle = 3 * time.Second

	// defaultMaxPeers is Auth.MaxPeers when zero.
	defaultMaxPeers = 1024
	// reasonServerFull is the rejection a client gets once the server holds Auth.MaxPeers sessions.
	reasonServerFull = "server full"
	// reasonUpdateRequired is the rejection of a client below Auth.MinClientVersion or with no parsable build.
	reasonUpdateRequired = "update required"
	// reasonReplaced is the kick reason when a newer login for the same account replaces an existing session under ReplaceOld.
	reasonReplaced = "replaced"
	// reasonAlreadySignedIn is the rejection when a login for an already-signed-in account is refused under RejectNew.
	reasonAlreadySignedIn = "already signed in"
	// reasonDraining is the default rejection reason when a server transport is draining and refusing new sessions.
	reasonDraining = "draining"

	// wsCloseReconnect is the WebSocket close code (from the range RFC 6455 leaves to applications) a client sends when it closes a socket to reconnect. The server counts it as a drop that keeps the session for the grace period, not as a goodbye.
	wsCloseReconnect = 4000
	// wsCloseKicked is the WebSocket close code a WebSocketServer sends when Kick removes a client, followed by the reason as the close frame's text.
	wsCloseKicked = 4001

	hsHelloHeader    = 2 + hsNonceSize + 4 + hsSecretSize + 2
	hsWelcomeSize    = 2 + hsNonceSize + 4 + 4 + 1 + hsSecretSize + hsKeySize
	hsRejectHeader   = 2 + hsNonceSize + 1 + 4 + 2
	hsRejectV1Header = 2 + hsNonceSize + 2
	hsReasonVersion  = "unsupported handshake version"
)

var errHandshakeVersion = errors.New("net: unsupported handshake version")

// RejectCode is why a server refused a client's handshake, so a client can choose a screen or an action instead of matching reason text. A code is stable across releases; the reason beside it is for people.
type RejectCode uint8

const (
	// RejectUnspecified is a refusal with no particular cause.
	RejectUnspecified RejectCode = iota
	// RejectServerFull reports Auth.MaxPeers sessions already held.
	RejectServerFull
	// RejectMaintenance reports a server that is up but not taking new matches, such as during a deploy.
	RejectMaintenance
	// RejectUpdateRequired reports a client build below Auth.MinClientVersion or without a parsable version.
	RejectUpdateRequired
	// RejectBanned reports a client the server refuses by identity.
	RejectBanned
	// RejectInvalidToken reports a credential Auth.VerifyHello, Auth.Verify or Auth.Identify refused.
	RejectInvalidToken
	// RejectHandshakeVersion reports a client speaking another handshake version; the client should update.
	RejectHandshakeVersion
	// RejectAlreadySignedIn reports an account that already has a live session under Auth.DuplicateLogin == RejectNew.
	RejectAlreadySignedIn

	maxRejectCode = RejectAlreadySignedIn
)

// String returns the code's name.
func (c RejectCode) String() string {
	switch c {
	case RejectServerFull:
		return "server full"
	case RejectMaintenance:
		return "maintenance"
	case RejectUpdateRequired:
		return "update required"
	case RejectBanned:
		return "banned"
	case RejectInvalidToken:
		return "invalid token"
	case RejectHandshakeVersion:
		return "handshake version"
	case RejectAlreadySignedIn:
		return "already signed in"
	case RejectUnspecified:
		return "unspecified"
	default:
		return "unknown"
	}
}

// Hello is the client's handshake as Auth.VerifyHello sees it: the ID the server is about to assign, the credential it presented, the build string it reported, and the client's remote network address.
type Hello struct {
	Peer          PeerID
	Token         []byte
	ClientVersion string
	// RemoteAddr is the client's canonical remote address and port (with IPv4-mapped IPv6 addresses unmapped to IPv4 and IPv6 zones stripped). On WebSocketServer and WebTransportServer, when the immediate peer matches Auth.TrustedProxies and the upgrade request carries a valid Forwarded or X-Forwarded-For header, RemoteAddr holds the resolved forwarded client address (with port 0 if the header omits a port); otherwise it holds the immediate socket peer address.
	RemoteAddr netip.AddrPort
}

type hello struct {
	nonce         [hsNonceSize]byte
	resumePeer    PeerID
	resumeSecret  [hsSecretSize]byte
	token         []byte
	clientVersion string
}

type welcome struct {
	nonce   [hsNonceSize]byte
	peer    PeerID
	server  PeerID
	resumed bool
	secret  [hsSecretSize]byte
	key     [hsKeySize]byte
}

// encodeHello writes h, zero-padded to at least minSize bytes. UDP pads its hello so no reply is larger than the request that caused it.
func encodeHello(h hello, minSize int) []byte {
	cv := h.clientVersion
	if len(cv) > hsMaxClientVersion {
		cv = cv[:hsMaxClientVersion]
	}
	n := max(hsHelloHeader+len(h.token)+1+len(cv), minSize)
	b := make([]byte, n)
	b[0], b[1] = hsHello, hsVersion
	copy(b[2:18], h.nonce[:])
	binary.BigEndian.PutUint32(b[18:22], uint32(h.resumePeer))
	copy(b[22:38], h.resumeSecret[:])
	binary.BigEndian.PutUint16(b[38:40], uint16(len(h.token)))
	copy(b[40:40+len(h.token)], h.token)
	off := hsHelloHeader + len(h.token)
	b[off] = byte(len(cv))
	copy(b[off+1:], cv)
	return b
}

// decodeHello parses a hello. A hello of another version returns its nonce with errHandshakeVersion so the server can say why it refused.
func decodeHello(b []byte) (hello, error) {
	var h hello
	if len(b) < 2 || b[0] != hsHello {
		return h, ErrInvalidPacket
	}
	if len(b) >= 2+hsNonceSize {
		copy(h.nonce[:], b[2:18])
	}
	if b[1] != hsVersion {
		return h, errHandshakeVersion
	}
	if len(b) < hsHelloHeader+1 {
		return h, ErrInvalidPacket
	}
	h.resumePeer = PeerID(binary.BigEndian.Uint32(b[18:22]))
	copy(h.resumeSecret[:], b[22:38])
	n := int(binary.BigEndian.Uint16(b[38:40]))
	if n > MaxTokenSize || hsHelloHeader+n+1 > len(b) {
		return h, ErrInvalidPacket
	}
	h.token = slices.Clone(b[hsHelloHeader : hsHelloHeader+n])
	off := hsHelloHeader + n
	cvLen := int(b[off])
	if off+1+cvLen > len(b) || cvLen > hsMaxClientVersion {
		return h, ErrInvalidPacket
	}
	h.clientVersion = string(b[off+1 : off+1+cvLen])
	return h, nil
}

func encodeWelcome(w welcome) []byte {
	b := make([]byte, hsWelcomeSize)
	b[0], b[1] = hsWelcome, hsVersion
	copy(b[2:18], w.nonce[:])
	binary.BigEndian.PutUint32(b[18:22], uint32(w.peer))
	binary.BigEndian.PutUint32(b[22:26], uint32(w.server))
	if w.resumed {
		b[26] = 1
	}
	copy(b[27:43], w.secret[:])
	copy(b[43:75], w.key[:])
	return b
}

// encodeReject writes a version-2 rejection no longer than limit bytes (when limit > 0), truncating the reason on a rune boundary to fit.
func encodeReject(nonce [hsNonceSize]byte, code RejectCode, reason string, retryAfter time.Duration, limit int) []byte {
	reason = truncateReason(reason, hsMaxReason)
	if limit > 0 && hsRejectHeader+len(reason) > limit {
		reason = truncateReason(reason, max(0, limit-hsRejectHeader))
	}
	b := make([]byte, hsRejectHeader+len(reason))
	b[0], b[1] = hsReject, hsVersion
	copy(b[2:18], nonce[:])
	b[18] = byte(code)
	binary.BigEndian.PutUint32(b[19:23], uint32(retryAfterSeconds(retryAfter)))
	binary.BigEndian.PutUint16(b[23:25], uint16(len(reason)))
	copy(b[25:], reason)
	return b
}

// encodeRejectV1 writes the old rejection a version-1 client can read: no code and no retry hint, so the text has to say what to do.
func encodeRejectV1(nonce [hsNonceSize]byte, reason string, limit int) []byte {
	reason = truncateReason(reason, hsMaxReason)
	if limit > 0 && hsRejectV1Header+len(reason) > limit {
		reason = truncateReason(reason, max(0, limit-hsRejectV1Header))
	}
	b := make([]byte, hsRejectV1Header+len(reason))
	b[0], b[1] = hsReject, 1
	copy(b[2:18], nonce[:])
	binary.BigEndian.PutUint16(b[18:20], uint16(len(reason)))
	copy(b[20:], reason)
	return b
}

// retryAfterSeconds rounds a retry hint up to whole seconds, the unit the wire carries.
func retryAfterSeconds(d time.Duration) int64 {
	if d <= 0 {
		return 0
	}
	secs := int64(d / time.Second)
	if d%time.Second != 0 {
		secs++
	}
	return min(secs, math.MaxUint32)
}

// decodeServerHandshake parses a welcome or a rejection. A rejection returns a *RejectError; a version-1 rejection is readable and reports RejectHandshakeVersion, since a version-1 server can only be refusing an unsupported handshake.
func decodeServerHandshake(b []byte) (welcome, error) {
	var w welcome
	if len(b) < 2+hsNonceSize {
		return w, ErrInvalidPacket
	}
	copy(w.nonce[:], b[2:18])
	switch b[0] {
	case hsWelcome:
		if b[1] != hsVersion || len(b) != hsWelcomeSize || b[26] > 1 {
			return w, ErrInvalidPacket
		}
		w.peer = PeerID(binary.BigEndian.Uint32(b[18:22]))
		w.server = PeerID(binary.BigEndian.Uint32(b[22:26]))
		if w.peer == 0 || w.server == 0 || w.peer == w.server {
			return w, ErrInvalidPacket
		}
		w.resumed = b[26] == 1
		copy(w.secret[:], b[27:43])
		copy(w.key[:], b[43:75])
		return w, nil
	case hsReject:
		switch b[1] {
		case hsVersion:
			if len(b) < hsRejectHeader {
				return w, ErrInvalidPacket
			}
			n := int(binary.BigEndian.Uint16(b[23:25]))
			if n > hsMaxReason || hsRejectHeader+n != len(b) || b[18] > byte(maxRejectCode) {
				return w, ErrInvalidPacket
			}
			return w, &RejectError{
				Code:       RejectCode(b[18]),
				Reason:     string(b[25:]),
				RetryAfter: time.Duration(binary.BigEndian.Uint32(b[19:23])) * time.Second,
			}
		case 1:
			if len(b) < hsRejectV1Header {
				return w, ErrInvalidPacket
			}
			n := int(binary.BigEndian.Uint16(b[18:20]))
			if n > hsMaxReason || hsRejectV1Header+n != len(b) {
				return w, ErrInvalidPacket
			}
			return w, &RejectError{Code: RejectHandshakeVersion, Reason: string(b[20:])}
		}
		return w, ErrInvalidPacket
	default:
		return w, ErrInvalidPacket
	}
}

// acceptServerHandshake parses the server's reply to the hello with nonce. A welcome for another hello is ErrInvalidPacket and a rejection is a *RejectError.
func acceptServerHandshake(b []byte, nonce [hsNonceSize]byte) (welcome, error) {
	w, err := decodeServerHandshake(b)
	if err == nil && w.nonce != nonce {
		return welcome{}, ErrInvalidPacket
	}
	return w, err
}

// newHello builds a client hello for token and clientVersion, resuming the session in res when it has one.
func newHello(token []byte, res resumeState, clientVersion string) (hello, error) {
	if len(token) > MaxTokenSize {
		return hello{}, ErrTokenTooLarge
	}
	h := hello{token: token, resumePeer: res.peer, resumeSecret: res.secret, clientVersion: clientVersion}
	_, _ = rand.Read(h.nonce[:]) // crypto/rand.Read never fails since Go 1.24
	return h, nil
}

// resumeState is what a client keeps to resume its session after a drop.
type resumeState struct {
	peer   PeerID
	secret [hsSecretSize]byte
}

// resumeTokenVersion is the first byte of a decoded resume token, so a later layout (a server epoch, say) can refuse tokens stored by an older build instead of misreading them.
const resumeTokenVersion = 1

// encodeResumeToken packs what Reconnect presents (the peer ID and the resume secret) behind a version byte, as unpadded base64url so it can be stored as text.
func encodeResumeToken(r resumeState) string {
	b := make([]byte, 0, 1+4+hsSecretSize)
	b = append(b, resumeTokenVersion)
	b = binary.LittleEndian.AppendUint32(b, uint32(r.peer))
	b = append(b, r.secret[:]...)
	return base64.RawURLEncoding.EncodeToString(b)
}

// ErrInvalidResumeToken reports a resume token that is not one ResumeToken returned: malformed, truncated or from an incompatible build.
var ErrInvalidResumeToken = errors.New("net: invalid resume token")

func decodeResumeToken(s string) (resumeState, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || len(b) != 1+4+hsSecretSize || b[0] != resumeTokenVersion {
		return resumeState{}, ErrInvalidResumeToken
	}
	r := resumeState{peer: PeerID(binary.LittleEndian.Uint32(b[1:5]))}
	if r.peer == 0 {
		return resumeState{}, ErrInvalidResumeToken
	}
	copy(r.secret[:], b[5:])
	return r, nil
}

// session is the server's record of one authenticated peer, connected or inside its grace period.
type session struct {
	id        PeerID
	pending   bool // reserved while Verify/Identify runs
	connected bool
	account   string // set when Auth.Identify bound the session to a non-empty account
	secret    [hsSecretSize]byte
	droppedAt time.Time
	lastSeen  time.Time
	// grace is the grace period ExtendGrace granted this session; zero uses Auth.GracePeriod.
	grace time.Duration

	// The transport's link to the peer: the WebSocket connection, or the UDP address with its handshake reply, AEAD ciphers and packet counters.
	link any
}

// sessionTable assigns IDs and tracks sessions for one server transport. Its methods expect the transport's mutex to be held, except that Verify/Identify runs between reserve and commit without it.
type sessionTable struct {
	auth            Auth
	serverID        PeerID
	next            PeerID
	idle            time.Duration // UDP only; zero disables idle drops
	maxPeers        int
	sessions        map[PeerID]*session
	reserved        map[PeerID]bool     // IDs held by in-process peers (such as ListenHost), skipped by reserve()
	byAccount       map[string]*session // non-empty account -> live or grace-period session (never pending)
	events          fifo[PeerEvent]
	draining        bool
	drainReason     string
	drainRetryAfter time.Duration
	onUnlink        func(link any)
}

func newSessionTable(auth Auth, serverID PeerID, udp bool) *sessionTable {
	t := &sessionTable{
		auth:      auth,
		serverID:  serverID,
		next:      serverID + 1,
		maxPeers:  auth.MaxPeers,
		sessions:  make(map[PeerID]*session),
		byAccount: make(map[string]*session),
	}
	if t.maxPeers <= 0 {
		t.maxPeers = defaultMaxPeers
	}
	if udp {
		t.idle = auth.IdleTimeout
		if t.idle <= 0 {
			t.idle = 10 * time.Second
		}
		t.idle = max(t.idle, udpMinIdle)
	}
	return t
}

func (t *sessionTable) now() time.Time {
	if t.auth.Now != nil {
		return t.auth.Now()
	}
	return time.Now()
}

// rotate gives s a fresh resume secret, so a resume token seen on an old connection is useless afterwards.
func (s *session) rotate() {
	_, _ = rand.Read(s.secret[:])
}

// peekResume returns the session h would resume without mutating it, or nil.
func (t *sessionTable) peekResume(h hello) *session {
	if h.resumePeer == 0 {
		return nil
	}
	s := t.sessions[h.resumePeer]
	if s == nil || s.pending || subtle.ConstantTimeCompare(s.secret[:], h.resumeSecret[:]) != 1 {
		return nil
	}
	return s
}

// resume returns the live or dropped session that h proves it owns, marked connected with fresh secrets, or nil.
func (t *sessionTable) resume(h hello, now time.Time) *session {
	if h.resumePeer == 0 {
		return nil
	}
	s := t.sessions[h.resumePeer]
	if s == nil || s.pending || subtle.ConstantTimeCompare(s.secret[:], h.resumeSecret[:]) != 1 {
		return nil
	}
	if !s.connected {
		t.events.push(PeerEvent{Kind: PeerResumed, Peer: s.id, Account: s.account})
	}
	s.connected = true
	s.droppedAt = time.Time{}
	s.lastSeen = now
	s.rotate()
	return s
}

// setDraining marks the session table as draining so new sessions are refused with RejectMaintenance while existing sessions continue and may still resume within their grace period.
func (t *sessionTable) setDraining(reason string, retryAfter time.Duration) {
	if reason == "" {
		reason = reasonDraining
	}
	if retryAfter < 0 {
		retryAfter = 0
	}
	t.draining = true
	t.drainReason = truncateReason(reason, hsMaxReason)
	t.drainRetryAfter = retryAfter
}

func (t *sessionTable) drainingState() (bool, string, time.Duration) {
	return t.draining, t.drainReason, t.drainRetryAfter
}

// reserve allocates an unused ID and holds it while Verify runs. It returns false once the table holds maxPeers sessions.
func (t *sessionTable) reserve() (PeerID, bool) {
	if len(t.sessions) >= t.maxPeers {
		return 0, false
	}
	for t.next == 0 || t.next == t.serverID || t.sessions[t.next] != nil || t.reserved[t.next] {
		t.next++
	}
	id := t.next
	t.next++
	t.sessions[id] = &session{id: id, pending: true}
	return id, true
}

// reserveID allocates and permanently reserves an unused PeerID for an in-process peer (such as ListenHost's local player) so remote handshakes never collide with it.
func (t *sessionTable) reserveID() PeerID {
	for t.next == 0 || t.next == t.serverID || t.sessions[t.next] != nil || t.reserved[t.next] {
		t.next++
	}
	id := t.next
	t.next++
	if t.reserved == nil {
		t.reserved = make(map[PeerID]bool)
	}
	t.reserved[id] = true
	return id
}

// commit turns a reserved ID into a connected session bound to account (empty for anonymous).
// When account already has a session (connected or inside its grace period):
//   - Under RejectNew, commit releases id and returns ok == false while leaving the existing session intact.
//   - Under ReplaceOld, commit ends the existing session with PeerLeft{Reason: "replaced"} before pushing PeerJoined for id, and returns the ended session and its pre-leave link (nil if it was inside its grace period) so the transport can kick it outside the lock.
func (t *sessionTable) commit(id PeerID, account string, now time.Time) (sess *session, replaced *session, replacedLink any, ok bool) {
	t.expire(now)
	if account != "" {
		if old := t.byAccount[account]; old != nil {
			if t.auth.DuplicateLogin == RejectNew {
				t.release(id)
				return nil, nil, nil, false
			}
			replaced = old
			replacedLink = old.link
			t.leaveReason(old, reasonReplaced)
		}
	}
	s := t.sessions[id]
	s.pending = false
	s.connected = true
	s.account = account
	s.lastSeen = now
	s.rotate()
	if account != "" {
		t.byAccount[account] = s
	}
	t.events.push(PeerEvent{Kind: PeerJoined, Peer: id, Account: account})
	return s, replaced, replacedLink, true
}

// release frees a reserved ID whose Verify failed.
func (t *sessionTable) release(id PeerID) {
	if s := t.sessions[id]; s != nil && s.pending {
		delete(t.sessions, id)
	}
}

// drop marks a connected session dropped at the given time; without a grace period it leaves at once.
func (t *sessionTable) drop(s *session, at time.Time) {
	if !s.connected {
		return
	}
	oldLink := s.link
	s.connected = false
	s.link = nil
	if oldLink != nil && t.onUnlink != nil {
		t.onUnlink(oldLink)
	}
	if t.graceFor(s) <= 0 {
		t.leave(s)
		return
	}
	s.droppedAt = at
	t.events.push(PeerEvent{Kind: PeerDropped, Peer: s.id, Account: s.account})
}

// graceFor returns how long s keeps its session after a drop: Auth.GracePeriod, or the longer period ExtendGrace granted it.
func (t *sessionTable) graceFor(s *session) time.Duration {
	return max(t.auth.GracePeriod, s.grace)
}

// extendGrace raises s's grace period to at least d, clamped to Auth.MaxGracePeriod, whether it is still connected (applying when it drops) or already inside its grace period. It never shortens the session's current window, and a non-positive d changes nothing.
func (t *sessionTable) extendGrace(id PeerID, d time.Duration) error {
	s := t.sessions[id]
	if s == nil || s.pending {
		return ErrUnknownPeer
	}
	if d <= 0 {
		return nil
	}
	if limit := t.auth.MaxGracePeriod; limit > 0 && d > limit {
		d = limit
	}
	if d > t.graceFor(s) {
		s.grace = d
	}
	return nil
}

// leave removes a session for good.
func (t *sessionTable) leave(s *session) {
	t.leaveReason(s, "")
}

// leaveReason removes a session for good, recording reason on the PeerLeft event when the removal is a kick.
func (t *sessionTable) leaveReason(s *session, reason string) {
	if t.sessions[s.id] != s {
		return
	}
	oldLink := s.link
	delete(t.sessions, s.id)
	if s.account != "" && t.byAccount[s.account] == s {
		delete(t.byAccount, s.account)
	}
	s.connected = false
	s.link = nil
	if oldLink != nil && t.onUnlink != nil {
		t.onUnlink(oldLink)
	}
	t.events.push(PeerEvent{Kind: PeerLeft, Peer: s.id, Account: s.account, Reason: reason})
}

// accountOf reports the non-empty account bound to peer's live or grace-period session.
func (t *sessionTable) accountOf(peer PeerID) (string, bool) {
	s := t.sessions[peer]
	if s == nil || s.pending || s.account == "" {
		return "", false
	}
	return s.account, true
}

// peerByAccount reports the PeerID of account's live or grace-period session.
func (t *sessionTable) peerByAccount(account string) (PeerID, bool) {
	if account == "" {
		return 0, false
	}
	s := t.byAccount[account]
	if s == nil {
		return 0, false
	}
	return s.id, true
}

// expire drops UDP sessions that went silent and removes dropped sessions whose grace period has passed, in ID order so events are deterministic.
func (t *sessionTable) expire(now time.Time) {
	ids := make([]PeerID, 0, len(t.sessions))
	for id := range t.sessions {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		s := t.sessions[id]
		if s.pending {
			continue
		}
		if s.connected && t.idle > 0 && now.Sub(s.lastSeen) >= t.idle {
			t.drop(s, s.lastSeen.Add(t.idle))
		}
		if !s.connected && t.sessions[id] == s && now.Sub(s.droppedAt) >= t.graceFor(s) {
			t.leave(s)
		}
	}
}

// connectedIDs returns the sorted IDs of connected sessions.
func (t *sessionTable) connectedIDs() []PeerID {
	out := make([]PeerID, 0, len(t.sessions))
	for id, s := range t.sessions {
		if s.connected {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// sendable reports why a server cannot send to peer: nil for a connected one, ErrDisconnected inside its grace period, ErrUnknownPeer otherwise.
func (t *sessionTable) sendable(peer PeerID) error {
	s := t.sessions[peer]
	switch {
	case s == nil || s.pending:
		return ErrUnknownPeer
	case !s.connected:
		return ErrDisconnected
	default:
		return nil
	}
}

func (t *sessionTable) popEvent() (PeerEvent, bool) {
	return t.events.pop()
}

// welcomeFor builds the welcome that tells the client its session.
func (t *sessionTable) welcomeFor(s *session, nonce [hsNonceSize]byte, resumed bool) welcome {
	return welcome{nonce: nonce, peer: s.id, server: t.serverID, resumed: resumed, secret: s.secret}
}

// verify runs the build gate, then Auth.Identify, Auth.VerifyHello or Auth.Verify, and reports the account (when Identify bound one) or the code and reason a rejection carries.
func (t *sessionTable) verify(id PeerID, h hello, remoteAddr netip.AddrPort) (account string, code RejectCode, reason string, retryAfter time.Duration, ok bool) {
	if min := strings.TrimSpace(t.auth.MinClientVersion); min != "" {
		if minV, ok := parseClientVersion(min); !ok {
			// A server misconfiguration should not lock every client out; the gate stays off.
		} else if got, ok := parseClientVersion(h.clientVersion); !ok || lessVersion(got, minV) {
			return "", RejectUpdateRequired, reasonUpdateRequired + ": server needs client " + min, 0, false
		}
	}
	var err error
	switch {
	case t.auth.Identify != nil:
		account, err = t.auth.Identify(id, h.token)
	case t.auth.VerifyHello != nil:
		err = t.auth.VerifyHello(Hello{Peer: id, Token: h.token, ClientVersion: h.clientVersion, RemoteAddr: remoteAddr})
	case t.auth.Verify != nil:
		err = t.auth.Verify(id, h.token)
	default:
		return "", RejectUnspecified, "", 0, true
	}
	if err == nil {
		return account, RejectUnspecified, "", 0, true
	}
	code = RejectInvalidToken
	reason = err.Error()
	var rejected *RejectError
	if errors.As(err, &rejected) {
		code = rejected.Code
		reason = rejected.Reason
		retryAfter = rejected.RetryAfter
	}
	if reason == "" {
		reason = code.String()
	}
	return "", code, truncateReason(reason, hsMaxReason), retryAfter, false
}

// parseClientVersion reads a dotted numeric build version such as "1.4.0" into up to three numbers.
func parseClientVersion(v string) ([3]int, bool) {
	var out [3]int
	parts := strings.Split(strings.TrimSpace(v), ".")
	if len(parts) > 3 {
		return out, false
	}
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// lessVersion reports whether a is older than b, comparing the major, minor and patch numbers in order.
func lessVersion(a, b [3]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}
