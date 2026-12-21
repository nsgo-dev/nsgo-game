package gameserver

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
	"github.com/nsgo-dev/nsgo-game/pkg/online/audit"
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

const (
	defaultRateViolationWeight      = 1.0
	defaultOversizedViolationWeight = 2.0
	defaultInputViolationWeight     = 1.0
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

// Limits bounds one peer's traffic and progressive violation scoring. Zero
// values disable that bound.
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
	// MaxViolationScore enables progressive strike scoring when positive.
	// Violations add weighted strikes (default 1 for rate limits and plain
	// Validate errors, 2 for oversized messages, or ViolationError.Weight);
	// below MaxViolationScore, violations return GuardThrottle even under
	// LimitDisconnect, and reaching or exceeding MaxViolationScore escalates to
	// GuardDisconnect under LimitDisconnect. When <= 0, LimitDisconnect
	// disconnects immediately on any violation.
	MaxViolationScore float64
	// ViolationDecay is the linear decay rate applied to each peer's violation
	// score in points per second. Zero or negative disables decay.
	ViolationDecay float64
}

// GuardAction is the result of Guard.Check and Guard.RecordViolation.
type GuardAction uint8

const (
	GuardAllow GuardAction = iota
	GuardThrottle
	GuardDisconnect
)

// String returns the action's name.
func (a GuardAction) String() string {
	switch a {
	case GuardAllow:
		return "allow"
	case GuardThrottle:
		return "throttle"
	case GuardDisconnect:
		return "disconnect"
	default:
		return "unknown"
	}
}

// ViolationKind classifies why a Guard recorded a peer violation.
type ViolationKind string

const (
	ViolationMessageTooLarge ViolationKind = "message_too_large"
	ViolationPacketRate      ViolationKind = "packet_rate"
	ViolationByteRate        ViolationKind = "byte_rate"
	ViolationOwnerUpdateRate ViolationKind = "owner_update_rate"
	ViolationInvalidInput    ViolationKind = "invalid_input"
	ViolationClockSkew       ViolationKind = "clock_skew"
	ViolationMovement        ViolationKind = "movement"
	ViolationCooldown        ViolationKind = "cooldown"
	ViolationCustom          ViolationKind = "custom"
)

// ViolationError may be returned by Guard.Validate to attach a custom strike
// weight and ViolationKind to an input validation failure.
type ViolationError struct {
	Kind   ViolationKind
	Weight float64
	Reason string
	Err    error
}

// Strike returns a *ViolationError with the given weight and reason for use
// inside Guard.Validate callbacks.
func Strike(weight float64, reason string) *ViolationError {
	return &ViolationError{
		Kind:   ViolationInvalidInput,
		Weight: weight,
		Reason: reason,
	}
}

// Error implements error.
func (e *ViolationError) Error() string {
	if e == nil {
		return ""
	}
	if e.Reason != "" {
		return e.Reason
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	if e.Kind != "" {
		return string(e.Kind)
	}
	return ErrInvalidInput.Error()
}

// Unwrap returns the underlying error when present.
func (e *ViolationError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// ViolationEvent is one structured violation emitted to Guard.OnViolation
// before any disconnect reset removes the peer's state.
type ViolationEvent struct {
	Time       time.Time
	Peer       netplay.PeerID
	Kind       ViolationKind
	Reason     string
	Weight     float64
	Score      float64
	Threshold  float64
	Action     GuardAction
	Stats      PeerStats
	PacketSize int
	Channel    netplay.Channel
}

// AuditRecord converts e into a structured audit.Record suitable for JSONL
// logging via pkg/online/audit or pkg/online/admin. When subject is empty,
// "peer:<id>" is used.
func (e ViolationEvent) AuditRecord(subject string) audit.Record {
	if subject == "" {
		subject = "peer:" + strconv.FormatUint(uint64(e.Peer), 10)
	}
	action := "guard.violation"
	if e.Action == GuardDisconnect {
		action = "guard.disconnect"
	}
	data := map[string]any{
		"peer":       uint32(e.Peer),
		"kind":       string(e.Kind),
		"reason":     e.Reason,
		"weight":     e.Weight,
		"score":      e.Score,
		"threshold":  e.Threshold,
		"action":     e.Action.String(),
		"violations": e.Stats.Violations,
		"dropped":    e.Stats.Dropped,
		"packets":    e.Stats.Packets,
		"bytes":      e.Stats.Bytes,
	}
	if e.PacketSize > 0 {
		data["packet_size"] = e.PacketSize
	}
	return audit.Record{
		Time:    e.Time,
		Actor:   "system",
		Action:  action,
		Subject: subject,
		Data:    data,
	}
}

// ViolationAuditLogger returns a Guard.OnViolation callback that writes each
// ViolationEvent to log as a structured audit.Record. Optional resolveSubject
// maps a PeerID to an audit subject (such as an account ID); when nil or
// returning empty, "peer:<id>" is used.
func ViolationAuditLogger(log admin.AuditLog, resolveSubject func(netplay.PeerID) string) func(ViolationEvent) {
	return func(ev ViolationEvent) {
		if log == nil {
			return
		}
		var subject string
		if resolveSubject != nil {
			subject = resolveSubject(ev.Peer)
		}
		log.Log(ev.AuditRecord(subject))
	}
}

// PeerStats counts one peer's traffic and refusals.
type PeerStats struct {
	Packets      uint64
	Bytes        uint64
	Dropped      uint64
	Violations   uint64
	PendingBytes int
}

// Guard enforces per-peer limits, progressive violation strike scoring, and
// input validation before a simulation sees packets. It is safe for concurrent
// use, so a metrics collector may read Totals while the packet loop checks
// packets.
type Guard struct {
	Limits Limits
	Policy LimitPolicy
	// Validate rejects an input with an error before the simulation sees it.
	// A non-nil error counts a violation for the peer and honors Policy and
	// MaxViolationScore. Return *ViolationError (or Strike) to supply a custom
	// strike weight and ViolationKind.
	Validate func(netplay.PeerID, netplay.Packet) error
	// OnViolation, when set, is called with a structured ViolationEvent for
	// every violation recorded by Check or RecordViolation, before Check
	// returns GuardDisconnect (and before Host.drain resets the peer). It is
	// invoked without holding Guard's internal lock.
	OnViolation func(ViolationEvent)
	// Now is the token-bucket and decay clock; nil uses time.Now.
	Now func() time.Time

	mu     sync.Mutex
	peers  map[netplay.PeerID]*peerGuard
	totals PeerStats // counters of the peers Reset forgot
}

type peerGuard struct {
	stats        PeerStats
	last         time.Time
	scoreLast    time.Time
	score        float64
	packets      float64
	bytes        float64
	ownerUpdates float64
	connected    bool
}

// NewGuard returns a guard with limits and a policy.
func NewGuard(limits Limits, policy LimitPolicy) *Guard {
	return &Guard{Limits: limits, Policy: policy, peers: make(map[netplay.PeerID]*peerGuard)}
}

// Check accounts packet for peer and returns what the caller should do. It
// rejects an oversized packet before any buffering and runs Validate (without
// holding Guard's internal lock) only for an admitted packet; a rejected input
// never reaches the caller's simulation.
func (g *Guard) Check(peer netplay.PeerID, packet netplay.Packet) (GuardAction, error) {
	if g == nil {
		return GuardAllow, nil
	}
	now := g.now()
	size := len(packet.Payload)

	action, ev, onViolation, validate, err := g.checkPreValidate(peer, packet, now, size)
	if validate == nil {
		if onViolation != nil {
			onViolation(ev)
		}
		return action, err
	}

	// Run Validate without holding g.mu so callbacks may inspect Guard state
	// (such as Score or Stats) and a panic in Validate never deadlocks Guard.
	verr := validate(peer, packet)
	action, ev, onViolation, err = g.finishValidate(peer, packet, now, size, verr)
	if onViolation != nil {
		onViolation(ev)
	}
	return action, err
}

func (g *Guard) checkPreValidate(peer netplay.PeerID, packet netplay.Packet, now time.Time, size int) (
	action GuardAction,
	ev ViolationEvent,
	onViolation func(ViolationEvent),
	validate func(netplay.PeerID, netplay.Packet) error,
	retErr error,
) {
	g.mu.Lock()
	defer g.mu.Unlock()

	pg := g.peerLocked(peer, now)
	if !pg.connected {
		return GuardDisconnect, ViolationEvent{}, nil, nil, ErrPeerDisconnected
	}
	if g.Limits.MaxMessageSize > 0 && size > g.Limits.MaxMessageSize {
		pg.stats.Dropped++
		action, ev = g.recordStrikeLocked(peer, pg, now, ViolationMessageTooLarge, defaultOversizedViolationWeight, ErrMessageTooLarge.Error(), size, packet.Channel)
		return action, ev, g.OnViolation, nil, ErrMessageTooLarge
	}

	isOwnerUpdate, rateKind, rateErr := g.refillAndCheckRatesLocked(pg, packet.Payload, now, size)
	if rateErr != nil {
		pg.stats.Dropped++
		action, ev = g.recordStrikeLocked(peer, pg, now, rateKind, defaultRateViolationWeight, rateErr.Error(), size, packet.Channel)
		return action, ev, g.OnViolation, nil, rateErr
	}

	if g.Validate != nil {
		return GuardAllow, ViolationEvent{}, nil, g.Validate, nil
	}

	g.consumeAdmittedLocked(pg, size, isOwnerUpdate)
	return GuardAllow, ViolationEvent{}, nil, nil, nil
}

func (g *Guard) finishValidate(peer netplay.PeerID, packet netplay.Packet, now time.Time, size int, verr error) (
	action GuardAction,
	ev ViolationEvent,
	onViolation func(ViolationEvent),
	retErr error,
) {
	g.mu.Lock()
	defer g.mu.Unlock()

	pg := g.peerLocked(peer, now)
	if !pg.connected {
		return GuardDisconnect, ViolationEvent{}, nil, ErrPeerDisconnected
	}
	if verr != nil {
		pg.stats.Dropped++
		kind := ViolationInvalidInput
		weight := defaultInputViolationWeight
		reason := verr.Error()
		var ve *ViolationError
		if errors.As(verr, &ve) && ve != nil {
			if ve.Kind != "" {
				kind = ve.Kind
			}
			if ve.Weight > 0 && isFinite64(ve.Weight) {
				weight = ve.Weight
			}
			if r := ve.Error(); r != "" {
				reason = r
			}
		}
		if errors.Is(verr, ErrInvalidInput) {
			retErr = verr
		} else {
			retErr = fmt.Errorf("%w: %w", ErrInvalidInput, verr)
		}
		action, ev = g.recordStrikeLocked(peer, pg, now, kind, weight, reason, size, packet.Channel)
		return action, ev, g.OnViolation, retErr
	}

	// Re-check buckets in case a concurrent Check for the same peer consumed
	// tokens while Validate ran off-lock.
	isOwnerUpdate, rateKind, rateErr := g.refillAndCheckRatesLocked(pg, packet.Payload, now, size)
	if rateErr != nil {
		pg.stats.Dropped++
		action, ev = g.recordStrikeLocked(peer, pg, now, rateKind, defaultRateViolationWeight, rateErr.Error(), size, packet.Channel)
		return action, ev, g.OnViolation, rateErr
	}

	g.consumeAdmittedLocked(pg, size, isOwnerUpdate)
	return GuardAllow, ViolationEvent{}, nil, nil
}

func (g *Guard) refillAndCheckRatesLocked(pg *peerGuard, payload []byte, now time.Time, size int) (isOwnerUpdate bool, kind ViolationKind, err error) {
	elapsed := now.Sub(pg.last).Seconds()
	if elapsed > 0 {
		pg.last = now
	} else {
		elapsed = 0
	}
	if pps := nonNegFinite(g.Limits.PacketsPerSecond); pps > 0 {
		pg.packets += pps * elapsed
		burst := g.burstPackets()
		if pg.packets > burst {
			pg.packets = burst
		}
		if pg.packets < 1 {
			return false, ViolationPacketRate, errors.New("gameserver: packet rate limited")
		}
	}
	if bps := nonNegFinite(g.Limits.BytesPerSecond); bps > 0 {
		pg.bytes += bps * elapsed
		burst := g.burstBytes()
		if pg.bytes > burst {
			pg.bytes = burst
		}
		if float64(size) > pg.bytes {
			return false, ViolationByteRate, errors.New("gameserver: byte rate limited")
		}
	}
	if oups := nonNegFinite(g.Limits.OwnerUpdatesPerSecond); oups > 0 {
		pg.ownerUpdates += oups * elapsed
		burst := g.burstOwnerUpdates()
		if pg.ownerUpdates > burst {
			pg.ownerUpdates = burst
		}
		if netplay.IsOwnerUpdatePacket(payload) {
			isOwnerUpdate = true
			if pg.ownerUpdates < 1 {
				return true, ViolationOwnerUpdateRate, ErrOwnerUpdateRateLimited
			}
		}
	}
	return isOwnerUpdate, "", nil
}

func (g *Guard) consumeAdmittedLocked(pg *peerGuard, size int, isOwnerUpdate bool) {
	if nonNegFinite(g.Limits.PacketsPerSecond) > 0 {
		pg.packets--
	}
	if nonNegFinite(g.Limits.BytesPerSecond) > 0 {
		pg.bytes -= float64(size)
	}
	if isOwnerUpdate {
		pg.ownerUpdates--
	}
	pg.stats.Packets++
	pg.stats.Bytes += uint64(size)
}

// RecordViolation applies an external anti-cheat or gameplay strike (such as
// from ClockSkewMonitor, MovementValidator, or CooldownValidator) against peer,
// decays any prior score, emits ViolationEvent to OnViolation, and returns the
// resulting GuardAction. A non-positive or non-finite weight defaults to 1.
func (g *Guard) RecordViolation(peer netplay.PeerID, kind ViolationKind, weight float64, reason string) GuardAction {
	if g == nil {
		return GuardAllow
	}
	if kind == "" {
		kind = ViolationCustom
	}
	if weight <= 0 || !isFinite64(weight) {
		weight = 1.0
	}
	now := g.now()
	action, ev, onViolation := g.recordViolationLocked(peer, kind, weight, reason, now)
	if onViolation != nil {
		onViolation(ev)
	}
	return action
}

func (g *Guard) recordViolationLocked(peer netplay.PeerID, kind ViolationKind, weight float64, reason string, now time.Time) (GuardAction, ViolationEvent, func(ViolationEvent)) {
	g.mu.Lock()
	defer g.mu.Unlock()
	pg := g.peerLocked(peer, now)
	if !pg.connected {
		return GuardDisconnect, ViolationEvent{}, nil
	}
	action, ev := g.recordStrikeLocked(peer, pg, now, kind, weight, reason, 0, 0)
	return action, ev, g.OnViolation
}

// Score returns peer's current violation score after applying ViolationDecay
// up to Now.
func (g *Guard) Score(peer netplay.PeerID) float64 {
	if g == nil {
		return 0
	}
	now := g.now()
	g.mu.Lock()
	defer g.mu.Unlock()
	pg, ok := g.peers[peer]
	if !ok {
		return 0
	}
	return g.decayedScoreLocked(pg, now)
}

func nonNegFinite(v float64) float64 {
	if !isFinite64(v) || v <= 0 {
		return 0
	}
	return v
}

func (g *Guard) decayedScoreLocked(pg *peerGuard, now time.Time) float64 {
	score := pg.score
	if !isFinite64(score) || score <= 0 {
		return 0
	}
	decay := nonNegFinite(g.Limits.ViolationDecay)
	if decay <= 0 || pg.scoreLast.IsZero() {
		return score
	}
	elapsed := now.Sub(pg.scoreLast).Seconds()
	if elapsed <= 0 {
		return score
	}
	score -= decay * elapsed
	if !isFinite64(score) || score < 0 {
		return 0
	}
	return score
}

func (g *Guard) recordStrikeLocked(peer netplay.PeerID, pg *peerGuard, now time.Time, kind ViolationKind, weight float64, reason string, pktSize int, ch netplay.Channel) (GuardAction, ViolationEvent) {
	if !isFinite64(weight) || weight <= 0 {
		weight = 1.0
	}
	nextScore := g.decayedScoreLocked(pg, now) + weight
	if !isFinite64(nextScore) {
		nextScore = math.MaxFloat64
	}
	pg.score = nextScore
	pg.scoreLast = now
	pg.stats.Violations++

	threshold := nonNegFinite(g.Limits.MaxViolationScore)
	action := GuardThrottle
	if g.Policy == LimitDisconnect {
		if threshold <= 0 || pg.score >= threshold {
			pg.connected = false
			action = GuardDisconnect
		}
	}

	ev := ViolationEvent{
		Time:       now,
		Peer:       peer,
		Kind:       kind,
		Reason:     reason,
		Weight:     weight,
		Score:      pg.score,
		Threshold:  threshold,
		Action:     action,
		Stats:      pg.stats,
		PacketSize: pktSize,
		Channel:    ch,
	}
	return action, ev
}

// ReserveReliable reserves n reliable bytes for peer, refusing past
// MaxPendingReliable.
func (g *Guard) ReserveReliable(peer netplay.PeerID, n int) error {
	if g == nil || n <= 0 {
		return nil
	}
	now := g.now()
	g.mu.Lock()
	defer g.mu.Unlock()
	pg := g.peerLocked(peer, now)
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
	now := g.now()
	g.mu.Lock()
	defer g.mu.Unlock()
	pg := g.peerLocked(peer, now)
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

func (g *Guard) peerLocked(peer netplay.PeerID, now time.Time) *peerGuard {
	if g.peers == nil {
		g.peers = make(map[netplay.PeerID]*peerGuard)
	}
	pg := g.peers[peer]
	if pg == nil {
		pg = &peerGuard{connected: true, last: now, scoreLast: now}
		if nonNegFinite(g.Limits.PacketsPerSecond) > 0 {
			pg.packets = g.burstPackets()
		}
		if nonNegFinite(g.Limits.BytesPerSecond) > 0 {
			pg.bytes = g.burstBytes()
		}
		if nonNegFinite(g.Limits.OwnerUpdatesPerSecond) > 0 {
			pg.ownerUpdates = g.burstOwnerUpdates()
		}
		g.peers[peer] = pg
	}
	return pg
}

func (g *Guard) burstPackets() float64 {
	if b := nonNegFinite(g.Limits.BurstPackets); b > 0 {
		return b
	}
	return nonNegFinite(g.Limits.PacketsPerSecond)
}

func (g *Guard) burstBytes() float64 {
	if b := nonNegFinite(g.Limits.BurstBytes); b > 0 {
		return b
	}
	return nonNegFinite(g.Limits.BytesPerSecond)
}

func (g *Guard) burstOwnerUpdates() float64 {
	if b := nonNegFinite(g.Limits.BurstOwnerUpdates); b > 0 {
		return b
	}
	return nonNegFinite(g.Limits.OwnerUpdatesPerSecond)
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
