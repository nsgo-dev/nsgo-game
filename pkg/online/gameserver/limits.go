package gameserver

import (
	"errors"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

var (
	// ErrMessageTooLarge reports a packet larger than Limits.MaxMessageSize.
	ErrMessageTooLarge = errors.New("gameserver: message too large")
	// ErrPendingLimit reports reliable bytes past Limits.MaxPendingReliable.
	ErrPendingLimit = errors.New("gameserver: pending reliable data limit")
	// ErrInvalidInput reports input refused by Guard.Validate.
	ErrInvalidInput = errors.New("gameserver: invalid input")
	// ErrPeerDisconnected reports a peer the guard has disconnected.
	ErrPeerDisconnected = errors.New("gameserver: peer disconnected")
	// ErrOwnerUpdateRateLimited reports a replication owner-update packet past Limits.OwnerUpdatesPerSecond.
	ErrOwnerUpdateRateLimited = errors.New("gameserver: owner update rate limited")
)

// LimitPolicy is what a guard does with a peer that exceeds its limits.
type LimitPolicy uint8

const (
	// LimitThrottle drops over-limit packets and keeps the peer connected.
	LimitThrottle LimitPolicy = iota
	// LimitDrop silently drops over-limit packets without a disconnect.
	LimitDrop
	// LimitDisconnect drops the packet and refuses the peer from then on. The transport session is left for the caller to end, with netplay.WebSocketServer.Kick or netplay.UDPServer.Kick, so the peer does not keep its slot while every packet is refused.
	LimitDisconnect
)

// Limits bounds one peer's traffic. Zero values disable that bound.
type Limits struct {
	// PacketsPerSecond and BytesPerSecond are the sustained rates; Burst*
	// allow a short burst on top, defaulting to one second's rate.
	PacketsPerSecond float64
	BytesPerSecond   float64
	BurstPackets     float64
	BurstBytes       float64
	// OwnerUpdatesPerSecond bounds replication owner-update packets
	// (ClientWorld.Publish) from one peer; BurstOwnerUpdates allows a short
	// burst on top, defaulting to one second's rate. Other replication packets
	// such as acknowledgments do not consume this bucket.
	OwnerUpdatesPerSecond float64
	BurstOwnerUpdates     float64
	// MaxMessageSize rejects a single packet before it is buffered.
	MaxMessageSize int
	// MaxPendingReliable bounds reliable bytes reserved but not yet released.
	MaxPendingReliable int
}

// GuardAction is the result of Guard.Check.
type GuardAction uint8

const (
	GuardAllow GuardAction = iota
	GuardThrottle
	GuardDisconnect
)

// PeerStats counts one peer's traffic and refusals.
type PeerStats struct {
	Packets      uint64
	Bytes        uint64
	Dropped      uint64
	Violations   uint64
	PendingBytes int
}

// Guard enforces per-peer limits and validates inputs before a simulation sees
// them. It is safe for concurrent use, so a metrics collector may read Totals
// while the packet loop checks packets.
type Guard struct {
	Limits Limits
	Policy LimitPolicy
	// Validate rejects an input with an error before the simulation sees it.
	// A non-nil error counts one violation for the peer.
	Validate func(netplay.PeerID, netplay.Packet) error
	// Now is the token-bucket clock; nil uses time.Now.
	Now func() time.Time

	mu     sync.Mutex
	peers  map[netplay.PeerID]*peerGuard
	totals PeerStats // counters of the peers Reset forgot
}

type peerGuard struct {
	stats        PeerStats
	last         time.Time
	packets      float64
	bytes        float64
	ownerUpdates float64
	connected    bool
	initial      bool
}

// NewGuard returns a guard with limits and a policy.
func NewGuard(limits Limits, policy LimitPolicy) *Guard {
	return &Guard{Limits: limits, Policy: policy, peers: make(map[netplay.PeerID]*peerGuard)}
}

// Check accounts packet for peer and returns what the caller should do. It
// rejects an oversized packet before any buffering and runs Validate only for
// an admitted packet; a rejected input never reaches the caller's simulation.
func (g *Guard) Check(peer netplay.PeerID, packet netplay.Packet) (GuardAction, error) {
	if g == nil {
		return GuardAllow, nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	pg := g.peer(peer)
	if !pg.connected {
		return GuardDisconnect, ErrPeerDisconnected
	}
	size := len(packet.Payload)
	if g.Limits.MaxMessageSize > 0 && size > g.Limits.MaxMessageSize {
		pg.stats.Dropped++
		pg.stats.Violations++
		return g.reject(pg, ErrMessageTooLarge)
	}
	now := g.now()
	elapsed := now.Sub(pg.last).Seconds()
	if elapsed < 0 {
		elapsed = 0
	}
	pg.last = now
	if g.Limits.PacketsPerSecond > 0 {
		pg.packets += g.Limits.PacketsPerSecond * elapsed
		burst := g.burstPackets()
		if pg.packets > burst {
			pg.packets = burst
		}
		if pg.packets < 1 {
			pg.stats.Dropped++
			return g.reject(pg, errors.New("gameserver: packet rate limited"))
		}
	}
	if g.Limits.BytesPerSecond > 0 {
		pg.bytes += g.Limits.BytesPerSecond * elapsed
		burst := g.burstBytes()
		if pg.bytes > burst {
			pg.bytes = burst
		}
		if float64(size) > pg.bytes {
			pg.stats.Dropped++
			return g.reject(pg, errors.New("gameserver: byte rate limited"))
		}
	}
	isOwnerUpdate := false
	if g.Limits.OwnerUpdatesPerSecond > 0 {
		pg.ownerUpdates += g.Limits.OwnerUpdatesPerSecond * elapsed
		burst := g.burstOwnerUpdates()
		if pg.ownerUpdates > burst {
			pg.ownerUpdates = burst
		}
		if netplay.IsOwnerUpdatePacket(packet.Payload) {
			isOwnerUpdate = true
			if pg.ownerUpdates < 1 {
				pg.stats.Dropped++
				return g.reject(pg, ErrOwnerUpdateRateLimited)
			}
		}
	}
	if g.Validate != nil {
		if err := g.Validate(peer, packet); err != nil {
			pg.stats.Dropped++
			pg.stats.Violations++
			return GuardThrottle, ErrInvalidInput
		}
	}
	if g.Limits.PacketsPerSecond > 0 {
		pg.packets--
	}
	if g.Limits.BytesPerSecond > 0 {
		pg.bytes -= float64(size)
	}
	if isOwnerUpdate {
		pg.ownerUpdates--
	}
	pg.stats.Packets++
	pg.stats.Bytes += uint64(size)
	return GuardAllow, nil
}

func (g *Guard) reject(pg *peerGuard, err error) (GuardAction, error) {
	if g.Policy == LimitDisconnect {
		pg.connected = false
		return GuardDisconnect, err
	}
	return GuardThrottle, err
}

// ReserveReliable reserves n reliable bytes for peer, refusing past
// MaxPendingReliable.
func (g *Guard) ReserveReliable(peer netplay.PeerID, n int) error {
	if g == nil || n <= 0 {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	pg := g.peer(peer)
	if g.Limits.MaxPendingReliable > 0 && pg.stats.PendingBytes+n > g.Limits.MaxPendingReliable {
		return ErrPendingLimit
	}
	pg.stats.PendingBytes += n
	return nil
}

// ReleaseReliable returns n reserved reliable bytes for peer.
func (g *Guard) ReleaseReliable(peer netplay.PeerID, n int) {
	if g == nil || n <= 0 {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	pg := g.peer(peer)
	pg.stats.PendingBytes -= n
	if pg.stats.PendingBytes < 0 {
		pg.stats.PendingBytes = 0
	}
}

// Stats returns a peer's counters.
func (g *Guard) Stats(peer netplay.PeerID) PeerStats {
	if g == nil {
		return PeerStats{}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if pg, ok := g.peers[peer]; ok {
		return pg.stats
	}
	return PeerStats{}
}

// Totals returns the guard's counters summed across every peer it has seen,
// including the peers Reset forgot; PendingBytes covers only the peers still
// tracked.
func (g *Guard) Totals() PeerStats {
	if g == nil {
		return PeerStats{}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	t := g.totals
	for _, pg := range g.peers {
		t.Packets += pg.stats.Packets
		t.Bytes += pg.stats.Bytes
		t.Dropped += pg.stats.Dropped
		t.Violations += pg.stats.Violations
		t.PendingBytes += pg.stats.PendingBytes
	}
	return t
}

// Reset forgets a peer's buckets and counters, for a reconnecting peer. The
// peer's counters stay in Totals.
func (g *Guard) Reset(peer netplay.PeerID) {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if pg, ok := g.peers[peer]; ok {
		g.totals.Packets += pg.stats.Packets
		g.totals.Bytes += pg.stats.Bytes
		g.totals.Dropped += pg.stats.Dropped
		g.totals.Violations += pg.stats.Violations
		delete(g.peers, peer)
	}
}

func (g *Guard) peer(peer netplay.PeerID) *peerGuard {
	if g.peers == nil {
		g.peers = make(map[netplay.PeerID]*peerGuard)
	}
	pg := g.peers[peer]
	if pg == nil {
		pg = &peerGuard{connected: true, last: g.now()}
		if g.Limits.PacketsPerSecond > 0 {
			pg.packets = g.burstPackets()
		}
		if g.Limits.BytesPerSecond > 0 {
			pg.bytes = g.burstBytes()
		}
		if g.Limits.OwnerUpdatesPerSecond > 0 {
			pg.ownerUpdates = g.burstOwnerUpdates()
		}
		g.peers[peer] = pg
	}
	return pg
}

func (g *Guard) burstPackets() float64 {
	if g.Limits.BurstPackets > 0 {
		return g.Limits.BurstPackets
	}
	if g.Limits.PacketsPerSecond > 0 {
		return g.Limits.PacketsPerSecond
	}
	return 0
}

func (g *Guard) burstBytes() float64 {
	if g.Limits.BurstBytes > 0 {
		return g.Limits.BurstBytes
	}
	if g.Limits.BytesPerSecond > 0 {
		return g.Limits.BytesPerSecond
	}
	return 0
}

func (g *Guard) burstOwnerUpdates() float64 {
	if g.Limits.BurstOwnerUpdates > 0 {
		return g.Limits.BurstOwnerUpdates
	}
	if g.Limits.OwnerUpdatesPerSecond > 0 {
		return g.Limits.OwnerUpdatesPerSecond
	}
	return 0
}

func (g *Guard) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

// WrapTransport returns a netplay.Transport that filters every incoming packet
// from inner through g.Check before handing it to callers such as
// netplay.ServerWorld. Packets that do not pass GuardAllow are dropped.
func (g *Guard) WrapTransport(inner netplay.Transport) netplay.Transport {
	if g == nil || inner == nil {
		return inner
	}
	return &guardedTransport{inner: inner, guard: g}
}

type guardedTransport struct {
	inner netplay.Transport
	guard *Guard
}

func (t *guardedTransport) Send(to netplay.PeerID, ch netplay.Channel, payload []byte) error {
	return t.inner.Send(to, ch, payload)
}

func (t *guardedTransport) Recv() (netplay.Packet, bool) {
	for {
		pkt, ok := t.inner.Recv()
		if !ok {
			return netplay.Packet{}, false
		}
		if action, _ := t.guard.Check(pkt.From, pkt); action == GuardAllow {
			return pkt, true
		}
	}
}

func (t *guardedTransport) LocalID() netplay.PeerID { return t.inner.LocalID() }
func (t *guardedTransport) Peers() []netplay.PeerID { return t.inner.Peers() }
func (t *guardedTransport) Close() error            { return t.inner.Close() }
