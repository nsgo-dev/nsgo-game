package netplay

import (
	"math/rand/v2"
	"slices"
	"sync"
	"time"
)

// LoopbackConfig configures deterministic network simulation on a LoopbackHub.
type LoopbackConfig struct {
	// Latency is the base one-way packet transit delay.
	Latency time.Duration
	// Jitter adds a uniform random offset in [-Jitter, +Jitter] to Latency (clamped to >= 0).
	Jitter time.Duration
	// LossRate is the drop probability in [0, 1] applied to unreliable channels (ChannelUnreliable and ChannelUnreliableSequenced), and also to reliable channels when ImpairReliable is true.
	LossRate float64
	// DuplicateRate is the probability in [0, 1] of delivering a duplicate copy of an unreliable or unreliable-sequenced packet (or any channel when ImpairReliable is true) with an independently sampled delay.
	DuplicateRate float64
	// Bandwidth caps directional link serialization throughput in bytes per second. Zero or negative disables bandwidth limiting.
	Bandwidth int64
	// MaxQueueBytes caps the bottleneck queue depth in bytes when Bandwidth > 0. Excess packets are tail-dropped (reliable channels only when ImpairReliable is true). Zero or negative means unlimited.
	MaxQueueBytes int
	// MaxQueuePackets caps the bottleneck queue depth in packets when Bandwidth > 0. Excess packets are tail-dropped (reliable channels only when ImpairReliable is true). Zero or negative means unlimited.
	MaxQueuePackets int
	// ImpairReliable applies LossRate, DuplicateRate, Jitter reordering, and queue-overflow drops to reliable channels as well, for testing transports that implement reliability above LoopbackHub.
	ImpairReliable bool
	// Seed initializes the deterministic PRNG used for jitter, packet loss, and duplication.
	Seed int64
	// Inbox bounds the inbox of each peer AddPeer adds from then on (see InboxLimits); the zero value uses the defaults. SetConfig leaves it unchanged; LoopbackTransport.SetInboxLimits changes one peer's.
	Inbox InboxLimits
	// Channels declares extra independent reliable ordered lanes accepted by peers on the hub.
	Channels ChannelConfig
}

type linkKey struct {
	from PeerID
	to   PeerID
	ch   Channel
}

type dirKey struct {
	from PeerID
	to   PeerID
}

type queueSlot struct {
	end  time.Duration
	size int
}

type loopbackQueue struct {
	busyUntil time.Duration
	slots     []queueSlot
}

type inFlightPacket struct {
	to        PeerID
	pkt       Packet
	deliverAt time.Duration
	order     uint64
}

// LoopbackHub simulates an in-memory packet network between LoopbackTransport peers
// driven by a manual virtual clock via Advance.
type LoopbackHub struct {
	mu           sync.Mutex
	cfg          LoopbackConfig
	rng          *rand.Rand
	now          time.Duration
	nextOrder    uint64
	peers        map[PeerID]*LoopbackTransport
	inFlight     []inFlightPacket
	lastRelDeliv map[linkKey]time.Duration
	queues       map[dirKey]*loopbackQueue
}

// NewLoopbackHub creates a new deterministic in-memory network hub.
func NewLoopbackHub(cfg LoopbackConfig) *LoopbackHub {
	seed := uint64(cfg.Seed)
	return &LoopbackHub{
		cfg:          cfg,
		rng:          rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15)),
		peers:        make(map[PeerID]*LoopbackTransport),
		lastRelDeliv: make(map[linkKey]time.Duration),
		queues:       make(map[dirKey]*loopbackQueue),
	}
}

// Config returns the current network simulation configuration.
func (h *LoopbackHub) Config() LoopbackConfig {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cfg
}

// SetConfig updates Latency, Jitter, LossRate, DuplicateRate, Bandwidth, MaxQueueBytes, MaxQueuePackets, and ImpairReliable at runtime without resetting the PRNG or clock.
func (h *LoopbackHub) SetConfig(cfg LoopbackConfig) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cfg.Latency = cfg.Latency
	h.cfg.Jitter = cfg.Jitter
	h.cfg.LossRate = cfg.LossRate
	h.cfg.DuplicateRate = cfg.DuplicateRate
	h.cfg.Bandwidth = cfg.Bandwidth
	h.cfg.MaxQueueBytes = cfg.MaxQueueBytes
	h.cfg.MaxQueuePackets = cfg.MaxQueuePackets
	h.cfg.ImpairReliable = cfg.ImpairReliable
}

// SetChannelConfig updates the hub's accepted channel configuration.
func (h *LoopbackHub) SetChannelConfig(cfg ChannelConfig) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cfg.Channels = cfg
}

// Now returns the hub's current virtual clock time.
func (h *LoopbackHub) Now() time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.now
}

// InFlight returns the number of packets currently in transit.
func (h *LoopbackHub) InFlight() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.inFlight)
}

// AddPeer registers a peer with the given ID and returns its Transport.
// If a peer with the same ID already exists, it is replaced.
func (h *LoopbackHub) AddPeer(id PeerID) *LoopbackTransport {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := &LoopbackTransport{
		hub:     h,
		localID: id,
		seq:     make(map[seqKey]uint32),
		seqHigh: make(map[seqKey]uint32),
		links:   make(map[PeerID]*loopbackPeerStats),
	}
	t.inbox.setLimits(h.cfg.Inbox)
	h.peers[id] = t
	return t
}

// RemovePeer disconnects a peer from the hub.
func (h *LoopbackHub) RemovePeer(id PeerID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if t, ok := h.peers[id]; ok {
		t.closed = true
		delete(h.peers, id)
	}
}

// Advance moves the virtual clock forward by dt and delivers all in-flight packets
// whose scheduled arrival time is <= Now().
func (h *LoopbackHub) Advance(dt time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if dt > 0 {
		h.now += dt
	}
	h.flushLocked()
}

func (h *LoopbackHub) flushLocked() {
	if len(h.inFlight) == 0 {
		return
	}
	var ready []inFlightPacket
	remaining := h.inFlight[:0]
	for _, item := range h.inFlight {
		if item.deliverAt <= h.now {
			ready = append(ready, item)
		} else {
			remaining = append(remaining, item)
		}
	}
	h.inFlight = remaining
	if len(ready) == 0 {
		return
	}
	slices.SortFunc(ready, func(a, b inFlightPacket) int {
		if a.deliverAt < b.deliverAt {
			return -1
		}
		if a.deliverAt > b.deliverAt {
			return 1
		}
		if a.order < b.order {
			return -1
		}
		if a.order > b.order {
			return 1
		}
		return 0
	})
	for _, item := range ready {
		if dst, ok := h.peers[item.to]; ok && !dst.closed {
			dst.deliverLocked(item.pkt)
		}
	}
}

func (t *LoopbackTransport) deliverLocked(pkt Packet) {
	ps := t.peerStatsLocked(pkt.From)
	ps.packetsRecv++
	ps.bytesRecv += uint64(len(pkt.Payload))
	if pkt.Channel == ChannelUnreliableSequenced {
		k := seqKey{to: pkt.From, ch: pkt.Channel}
		if pkt.Seq <= t.seqHigh[k] {
			return
		}
		t.seqHigh[k] = pkt.Seq
	}
	t.inbox.push(pkt)
}

func (h *LoopbackHub) sampleDelayLocked() time.Duration {
	delay := h.cfg.Latency
	if h.cfg.Jitter > 0 {
		span := int64(h.cfg.Jitter)*2 + 1
		offset := time.Duration(h.rng.Int64N(span)) - h.cfg.Jitter
		delay += offset
	}
	if delay < 0 {
		delay = 0
	}
	return delay
}

func (h *LoopbackHub) enqueueOneLocked(from *LoopbackTransport, dstID PeerID, ch Channel, payload []byte, seq uint32, txEnd time.Duration) {
	delay := h.sampleDelayLocked()
	deliverAt := txEnd + delay
	if ch.isReliable() && !h.cfg.ImpairReliable {
		lk := linkKey{from: from.localID, to: dstID, ch: ch}
		if prev, ok := h.lastRelDeliv[lk]; ok && deliverAt < prev {
			deliverAt = prev
		}
		h.lastRelDeliv[lk] = deliverAt
	}

	var cp []byte
	if len(payload) > 0 {
		cp = make([]byte, len(payload))
		copy(cp, payload)
	}
	pkt := Packet{
		From:    from.localID,
		Channel: ch,
		Payload: cp,
		Seq:     seq,
	}
	h.nextOrder++
	if deliverAt <= h.now {
		if dst, ok := h.peers[dstID]; ok && !dst.closed {
			dst.deliverLocked(pkt)
		}
		return
	}
	h.inFlight = append(h.inFlight, inFlightPacket{
		to:        dstID,
		pkt:       pkt,
		deliverAt: deliverAt,
		order:     h.nextOrder,
	})
}

func (h *LoopbackHub) sendLocked(from *LoopbackTransport, to PeerID, ch Channel, payload []byte) error {
	if from.closed {
		return ErrClosed
	}
	if !h.cfg.Channels.allowsChannel(ch) {
		return ErrInvalidPacket
	}
	var singleTarget [1]PeerID
	var targets []PeerID
	if to == PeerBroadcast {
		targets = make([]PeerID, 0, len(h.peers))
		for id := range h.peers {
			if id != from.localID {
				targets = append(targets, id)
			}
		}
		slices.Sort(targets)
	} else {
		if _, ok := h.peers[to]; !ok {
			return ErrUnknownPeer
		}
		singleTarget[0] = to
		targets = singleTarget[:]
	}

	impair := ch.isUnreliable() || h.cfg.ImpairReliable

	for _, dstID := range targets {
		sk := seqKey{to: dstID, ch: ch}
		from.seq[sk]++
		seq := from.seq[sk]

		srcStats := from.peerStatsLocked(dstID)
		srcStats.packetsSent++
		srcStats.bytesSent += uint64(len(payload))
		var dstStats *loopbackPeerStats
		if dst := h.peers[dstID]; dst != nil && !dst.closed {
			dstStats = dst.peerStatsLocked(from.localID)
		}

		if impair && h.cfg.LossRate > 0 {
			if h.cfg.LossRate >= 1 || h.rng.Float64() < h.cfg.LossRate {
				srcStats.outLoss.record(true)
				if dstStats != nil {
					dstStats.inLoss.record(true)
				}
				continue
			}
		}

		txEnd := h.now
		if h.cfg.Bandwidth > 0 {
			dk := dirKey{from: from.localID, to: dstID}
			if h.queues == nil {
				h.queues = make(map[dirKey]*loopbackQueue)
			}
			lq := h.queues[dk]
			if lq == nil {
				lq = &loopbackQueue{}
				h.queues[dk] = lq
			}
			keep := lq.slots[:0]
			queuedBytes := 0
			for _, s := range lq.slots {
				if s.end > h.now {
					keep = append(keep, s)
					queuedBytes += s.size
				}
			}
			lq.slots = keep
			overPkts := h.cfg.MaxQueuePackets > 0 && len(lq.slots) >= h.cfg.MaxQueuePackets
			overBytes := h.cfg.MaxQueueBytes > 0 && queuedBytes+len(payload) > h.cfg.MaxQueueBytes
			if impair && (overPkts || overBytes) {
				srcStats.outLoss.record(true)
				if dstStats != nil {
					dstStats.inLoss.record(true)
				}
				continue
			}
			wireLen := max(1, len(payload))
			txTime := time.Duration(float64(time.Second) * float64(wireLen) / float64(h.cfg.Bandwidth))
			txStart := max(h.now, lq.busyUntil)
			txEnd = txStart + txTime
			lq.busyUntil = txEnd
			lq.slots = append(lq.slots, queueSlot{end: txEnd, size: len(payload)})
		}

		srcStats.outLoss.record(false)
		if dstStats != nil {
			dstStats.inLoss.record(false)
		}
		h.enqueueOneLocked(from, dstID, ch, payload, seq, txEnd)
		if impair && h.cfg.DuplicateRate > 0 {
			if h.cfg.DuplicateRate >= 1 || h.rng.Float64() < h.cfg.DuplicateRate {
				h.enqueueOneLocked(from, dstID, ch, payload, seq, txEnd)
			}
		}
	}
	return nil
}

type seqKey struct {
	to PeerID
	ch Channel
}

type loopbackPeerStats struct {
	bytesSent   uint64
	bytesRecv   uint64
	packetsSent uint64
	packetsRecv uint64
	inLoss      lossRing
	outLoss     lossRing
}

// LoopbackTransport is an endpoint connected to a LoopbackHub.
type LoopbackTransport struct {
	hub     *LoopbackHub
	localID PeerID
	closed  bool
	seq     map[seqKey]uint32
	seqHigh map[seqKey]uint32
	links   map[PeerID]*loopbackPeerStats
	inbox   packetQueue
}

func (t *LoopbackTransport) peerStatsLocked(peer PeerID) *loopbackPeerStats {
	if t.links == nil {
		t.links = make(map[PeerID]*loopbackPeerStats)
	}
	ps := t.links[peer]
	if ps == nil {
		ps = &loopbackPeerStats{}
		t.links[peer] = ps
	}
	return ps
}

// Send transmits payload to the target peer (or all other peers if to == PeerBroadcast).
func (t *LoopbackTransport) Send(to PeerID, ch Channel, payload []byte) error {
	t.hub.mu.Lock()
	defer t.hub.mu.Unlock()
	return t.hub.sendLocked(t, to, ch, payload)
}

// SendMany queues one payload for each peer in the given order under a single hub lock, so no other send interleaves with the fan-out. It returns the peers whose send failed and the first error.
func (t *LoopbackTransport) SendMany(peers []PeerID, ch Channel, payload []byte) (failed []PeerID, err error) {
	t.hub.mu.Lock()
	defer t.hub.mu.Unlock()
	for _, peer := range peers {
		if e := t.hub.sendLocked(t, peer, ch, payload); e != nil {
			failed = append(failed, peer)
			if err == nil {
				err = e
			}
		}
	}
	return failed, err
}

// Recv pops the next delivered packet without blocking.
func (t *LoopbackTransport) Recv() (Packet, bool) {
	t.hub.mu.Lock()
	defer t.hub.mu.Unlock()
	return t.inbox.pop()
}

// SetInboxLimits bounds the packets the transport keeps until Recv takes them (see InboxLimits).
func (t *LoopbackTransport) SetInboxLimits(l InboxLimits) {
	t.hub.mu.Lock()
	defer t.hub.mu.Unlock()
	t.inbox.setLimits(l)
}

// InboxStats reports what the transport's inbox holds and what its limits dropped or warned about.
func (t *LoopbackTransport) InboxStats() InboxStats {
	t.hub.mu.Lock()
	defer t.hub.mu.Unlock()
	return t.inbox.stats()
}

// LinkStats reports the simulated round-trip time, jitter, recent packet loss, and byte/packet counters for peer.
func (t *LoopbackTransport) LinkStats(peer PeerID) (LinkStats, bool) {
	t.hub.mu.Lock()
	defer t.hub.mu.Unlock()
	if t.closed || peer == t.localID {
		return LinkStats{}, false
	}
	if _, ok := t.hub.peers[peer]; !ok {
		return LinkStats{}, false
	}
	var rtt, rttvar time.Duration
	if t.hub.cfg.Latency > 0 {
		rtt = 2 * t.hub.cfg.Latency
	}
	if t.hub.cfg.Jitter > 0 {
		// Round-trip sum of two independent Uniform(-J, +J) delays has mean absolute deviation (2/3)*J.
		rttvar = (2 * t.hub.cfg.Jitter) / 3
	}
	loss := clampLoss(t.hub.cfg.LossRate)
	var st LinkStats
	if ps := t.links[peer]; ps != nil {
		st.BytesSent = ps.bytesSent
		st.BytesRecv = ps.bytesRecv
		st.PacketsSent = ps.packetsSent
		st.PacketsRecv = ps.packetsRecv
		switch {
		case ps.inLoss.count > 0:
			loss = ps.inLoss.loss()
		case ps.outLoss.count > 0:
			loss = ps.outLoss.loss()
		}
	}
	st.RTT = rtt
	st.RTTVar = rttvar
	st.Loss = loss
	if t.hub.cfg.Bandwidth > 0 {
		st.SendRate = t.hub.cfg.Bandwidth
		if lq := t.hub.queues[dirKey{from: t.localID, to: peer}]; lq != nil {
			var qBytes int64
			for _, s := range lq.slots {
				if s.end > t.hub.now {
					qBytes += int64(s.size)
				}
			}
			st.QueuedBytes = qBytes
			if lq.busyUntil > t.hub.now {
				st.DrainTime = lq.busyUntil - t.hub.now
			}
		}
	}
	return st, true
}

func (t *LoopbackTransport) defaultClock() func() time.Time {
	if t == nil || t.hub == nil {
		return nil
	}
	return func() time.Time {
		return time.Time{}.Add(t.hub.Now())
	}
}

// LocalID returns this endpoint's PeerID.
func (t *LoopbackTransport) LocalID() PeerID {
	return t.localID
}

// Peers returns the sorted list of other connected peers on the hub.
func (t *LoopbackTransport) Peers() []PeerID {
	t.hub.mu.Lock()
	defer t.hub.mu.Unlock()
	if t.closed {
		return nil
	}
	out := make([]PeerID, 0, len(t.hub.peers))
	for id := range t.hub.peers {
		if id != t.localID {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// Close disconnects this endpoint from its LoopbackHub.
func (t *LoopbackTransport) Close() error {
	t.hub.RemovePeer(t.localID)
	return nil
}
