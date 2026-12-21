//go:build js && wasm

package netplay

import (
	"context"
	"errors"
	"fmt"
	stdnet "net"
	"net/netip"
	"sync"
	"time"
)

// P2PConfig configures DialP2P across platforms. On js/wasm, direct UDP sockets are unavailable; DialP2P uses RelayFallback when configured or returns ErrP2PUnavailable (browser P2P should use DialWebRTC).
type P2PConfig struct {
	LocalID               PeerID
	RemoteID              PeerID
	Session               string
	SessionToken          []byte
	ListenAddr            string
	Conn                  stdnet.PacketConn
	STUN                  STUNConfig
	Signaler              Signaler
	DisableHostCandidates bool
	PunchTimeout          time.Duration
	ProbeInterval         time.Duration
	KeepAliveInterval     time.Duration
	IdleTimeout           time.Duration
	RelayFallback         func(ctx context.Context) (Transport, error)
	Channels              ChannelConfig
	Congestion            CongestionConfig
	Compression           CompressionConfig
	Inbox                 InboxLimits
}

// P2PTransport is the js/wasm companion to native P2PTransport, delegating to RelayFallback when DialP2P is called on browser targets.
type P2PTransport struct {
	localID  PeerID
	remoteID PeerID
	relay    Transport

	mu    sync.Mutex
	state ConnState
}

// DialP2P returns ErrP2PUnavailable on js/wasm unless cfg.RelayFallback is configured, in which case it opens RelayFallback and returns a P2PTransport in PathRelay mode. Browser direct P2P uses DialWebRTC.
func DialP2P(ctx context.Context, cfg P2PConfig) (*P2PTransport, error) {
	if cfg.Conn != nil {
		_ = cfg.Conn.Close()
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if cfg.LocalID == 0 || cfg.RemoteID == 0 || cfg.LocalID == cfg.RemoteID {
		return nil, fmt.Errorf("net: P2P requires distinct non-zero LocalID and RemoteID")
	}
	if err := cfg.Compression.Validate(); err != nil {
		return nil, err
	}
	if cfg.RelayFallback == nil {
		return nil, ErrP2PUnavailable
	}
	relayTx, err := cfg.RelayFallback(ctx)
	if err != nil {
		return nil, err
	}
	if relayTx == nil {
		return nil, errors.New("net: relay fallback returned nil Transport")
	}
	if ir, ok := relayTx.(InboxReporter); ok && cfg.Inbox != (InboxLimits{}) {
		ir.SetInboxLimits(cfg.Inbox)
	}
	return &P2PTransport{
		localID:  cfg.LocalID,
		remoteID: cfg.RemoteID,
		relay:    relayTx,
		state:    ConnOpen,
	}, nil
}

// Path returns PathRelay on js/wasm.
func (t *P2PTransport) Path() P2PPath { return PathRelay }

// LocalAddr returns an invalid AddrPort on js/wasm.
func (t *P2PTransport) LocalAddr() netip.AddrPort { return netip.AddrPort{} }

// ReflexiveAddr returns an invalid AddrPort on js/wasm.
func (t *P2PTransport) ReflexiveAddr() netip.AddrPort { return netip.AddrPort{} }

// LocalID delegates to the RelayFallback transport.
func (t *P2PTransport) LocalID() PeerID { return t.relay.LocalID() }

// Peers delegates to the RelayFallback transport unless closed.
func (t *P2PTransport) Peers() []PeerID {
	t.mu.Lock()
	closed := t.state == ConnClosed
	t.mu.Unlock()
	if closed {
		return nil
	}
	return t.relay.Peers()
}

// State delegates to the RelayFallback transport unless closed.
func (t *P2PTransport) State() ConnState {
	t.mu.Lock()
	closed := t.state == ConnClosed
	t.mu.Unlock()
	if closed {
		return ConnClosed
	}
	if sr, ok := t.relay.(interface{ State() ConnState }); ok {
		return sr.State()
	}
	return ConnOpen
}

// Err delegates to the RelayFallback transport unless closed.
func (t *P2PTransport) Err() error {
	t.mu.Lock()
	closed := t.state == ConnClosed
	t.mu.Unlock()
	if closed {
		return nil
	}
	if er, ok := t.relay.(interface{ Err() error }); ok {
		return er.Err()
	}
	return nil
}

// Send delegates to the RelayFallback transport unless closed.
func (t *P2PTransport) Send(to PeerID, ch Channel, payload []byte) error {
	t.mu.Lock()
	closed := t.state == ConnClosed
	t.mu.Unlock()
	if closed {
		return ErrClosed
	}
	return t.relay.Send(to, ch, payload)
}

// Recv delegates to the RelayFallback transport.
func (t *P2PTransport) Recv() (Packet, bool) { return t.relay.Recv() }

// SetInboxLimits forwards to RelayFallback when it implements InboxReporter.
func (t *P2PTransport) SetInboxLimits(l InboxLimits) {
	if ir, ok := t.relay.(InboxReporter); ok {
		ir.SetInboxLimits(l)
	}
}

// InboxStats forwards to RelayFallback when it implements InboxReporter.
func (t *P2PTransport) InboxStats() InboxStats {
	if ir, ok := t.relay.(InboxReporter); ok {
		return ir.InboxStats()
	}
	return InboxStats{}
}

// LinkStats forwards to RelayFallback when it implements LinkReporter.
func (t *P2PTransport) LinkStats(peer PeerID) (LinkStats, bool) {
	if lr, ok := t.relay.(LinkReporter); ok {
		return lr.LinkStats(peer)
	}
	return LinkStats{}, false
}

// RemoteAddr forwards to RelayFallback when it implements AddrReporter.
func (t *P2PTransport) RemoteAddr(peer PeerID) (netip.AddrPort, bool) {
	if ar, ok := t.relay.(AddrReporter); ok {
		return ar.RemoteAddr(peer)
	}
	return netip.AddrPort{}, false
}

// SetChannelConfig is a no-op on js/wasm relay fallback.
func (t *P2PTransport) SetChannelConfig(ChannelConfig) {}

// SetCompression validates cfg.
func (t *P2PTransport) SetCompression(cfg CompressionConfig) error { return cfg.Validate() }

// Close closes the RelayFallback transport.
func (t *P2PTransport) Close() error {
	t.mu.Lock()
	if t.state == ConnClosed {
		t.mu.Unlock()
		return nil
	}
	t.state = ConnClosed
	t.mu.Unlock()
	return t.relay.Close()
}

var (
	_ Transport     = (*P2PTransport)(nil)
	_ InboxReporter = (*P2PTransport)(nil)
	_ LinkReporter  = (*P2PTransport)(nil)
	_ AddrReporter  = (*P2PTransport)(nil)
)
