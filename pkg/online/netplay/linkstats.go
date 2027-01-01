package netplay

import (
	"encoding/binary"
	"math"
	"math/bits"
	"sync"
	"sync/atomic"
	"time"
)

// LinkStats summarizes one peer's recent transport quality.
type LinkStats struct {
	// RTT is the smoothed round-trip time, zero until the transport has measured one. A measured round trip is at least a microsecond, even when the clock cannot resolve it, as on Windows, whose clock moves in steps longer than a local network's round trip.
	RTT time.Duration
	// RTTVar is the RFC 6298 variance of RTT.
	RTTVar                                         time.Duration
	Loss                                           float64
	BytesSent, BytesRecv, PacketsSent, PacketsRecv uint64
	// SendRate is the current congestion-controlled send rate in bytes per second (zero if the transport does not pace).
	SendRate int64
	// QueuedBytes is the payload bytes waiting in the peer's outbound pacing queue.
	QueuedBytes int64
	// DrainTime is how long QueuedBytes will take to leave at SendRate.
	DrainTime time.Duration
}

// LinkReporter is implemented by every transport in this package:
// LoopbackTransport, WebSocketTransport, WebSocketServer,
// WebTransportTransport, WebTransportServer, UDPTransport, UDPServer,
// UDPClient, RelayTransport, Router, and SubTransport.
//
// LinkStats returns the latest per-peer RTT, RTT variance, sliding-window
// packet loss fraction in [0, 1], and cumulative byte/packet counters. It
// returns (LinkStats{}, false) when peer is unknown, disconnected, or the
// transport is closed.
type LinkReporter interface {
	LinkStats(peer PeerID) (LinkStats, bool)
}

// LossFraction computes packet loss from sent and received counts.
func LossFraction(sent, received uint64) float64 {
	if sent == 0 {
		return 0
	}
	if received >= sent {
		return 0
	}
	return float64(sent-received) / float64(sent)
}

// clampLoss clamps a loss ratio to [0, 1], mapping NaN and negative values to 0.
func clampLoss(v float64) float64 {
	if math.IsNaN(v) || v <= 0 {
		return 0
	}
	if math.IsInf(v, 1) || v >= 1 {
		return 1
	}
	return v
}

const (
	// maxMeasuredRTT bounds one RTT sample so RFC 6298 arithmetic cannot overflow int64 nanoseconds.
	maxMeasuredRTT = time.Hour

	// minMeasuredRTT is what a round trip that ends within one step of the clock counts as in LinkStats, where zero means no sample: Windows' clock steps by half a millisecond or more, so a loopback or LAN link measured every ping as zero and looked unmeasured for good.
	minMeasuredRTT = time.Microsecond

	// pingPayloadSize is the fixed 8-byte big-endian timestamp/token payload carried in UDP and WebSocket/WebTransport ping/pong frames.
	pingPayloadSize = 8

	// pendingPingSlots bounds how many in-flight pings a peer tracks for matching pongs.
	pendingPingSlots = 8

	// wsAppPingChannel and wsAppPongChannel are reserved high channel IDs inside the 5-byte TransportFrame header used by browser WebSockets (which cannot send RFC 6455 Ping frames or observe Pong frames) and WebTransport streams to measure RTT.
	wsAppPingChannel Channel = 0xFE
	wsAppPongChannel Channel = 0xFF
)

// clockProvider is implemented by deterministic transports (LoopbackTransport and wrappers around it) so ClientWorld and Router can follow LoopbackHub.Now automatically.
type clockProvider interface {
	defaultClock() func() time.Time
}

func defaultClockForTransport(tx Transport) func() time.Time {
	if cp, ok := tx.(clockProvider); ok && cp != nil {
		if fn := cp.defaultClock(); fn != nil {
			return fn
		}
	}
	return time.Now
}

// rttEstimator computes RFC 6298 smoothed RTT (SRTT) and RTT variance (RTTVAR).
type rttEstimator struct {
	sampled bool
	srtt    time.Duration
	rttvar  time.Duration
}

func (e *rttEstimator) sample(rtt time.Duration) {
	if rtt < 0 {
		return
	}
	rtt = min(max(rtt, minMeasuredRTT), maxMeasuredRTT)
	if !e.sampled {
		e.sampled = true
		e.srtt = rtt
		e.rttvar = rtt / 2
		return
	}
	diff := e.srtt - rtt
	if diff < 0 {
		diff = -diff
	}
	e.rttvar = (3*e.rttvar + diff) / 4
	e.srtt = (7*e.srtt + rtt) / 8
}

func (e *rttEstimator) stats() (rtt, rttvar time.Duration) {
	if !e.sampled {
		return 0, 0
	}
	return e.srtt, e.rttvar
}

type pendingPing struct {
	token  uint64
	sentAt time.Time
	valid  bool
}

// pingTracker issues monotonic ping tokens and matches echoed pongs against recently sent pings, rejecting forged, truncated, duplicate, or backward-clock replies.
type pingTracker struct {
	epoch time.Time
	seq   uint64
	slots [pendingPingSlots]pendingPing
	next  int
}

func (p *pingTracker) issue(now time.Time) uint64 {
	if p.epoch.IsZero() {
		p.epoch = now
	}
	p.seq++
	elapsed := now.Sub(p.epoch)
	if elapsed < 0 {
		elapsed = 0
	}
	// Encode elapsed monotonic nanoseconds while guaranteeing non-zero uniqueness even if two pings occur within the same clock tick.
	token := uint64(elapsed)
	if token == 0 || p.hasToken(token) {
		token = (uint64(elapsed) &^ 0xFF) | (p.seq & 0xFF)
		if token == 0 || p.hasToken(token) {
			token = p.seq
		}
	}
	p.slots[p.next] = pendingPing{token: token, sentAt: now, valid: true}
	p.next = (p.next + 1) % pendingPingSlots
	return token
}

func (p *pingTracker) hasToken(tok uint64) bool {
	for i := range p.slots {
		if p.slots[i].valid && p.slots[i].token == tok {
			return true
		}
	}
	return false
}

func (p *pingTracker) match(token uint64, now time.Time) (time.Duration, bool) {
	if token == 0 {
		return 0, false
	}
	for i := range p.slots {
		if p.slots[i].valid && p.slots[i].token == token {
			sentAt := p.slots[i].sentAt
			p.slots[i] = pendingPing{}
			rtt := now.Sub(sentAt)
			if rtt < 0 {
				return 0, false
			}
			return rtt, true
		}
	}
	return 0, false
}

func encodeUDPPingPayload(token uint64) []byte {
	var b [pingPayloadSize]byte
	binary.BigEndian.PutUint64(b[:], token)
	return b[:]
}

func decodeUDPPingPayload(b []byte) (uint64, bool) {
	if len(b) != pingPayloadSize {
		return 0, false
	}
	return binary.BigEndian.Uint64(b), true
}

func encodeAppPingFrame(ch Channel, seq uint32, token uint64) []byte {
	b := make([]byte, wireHeaderSize+pingPayloadSize)
	b[0] = byte(ch)
	binary.BigEndian.PutUint32(b[1:5], seq)
	binary.BigEndian.PutUint64(b[5:13], token)
	return b
}

func decodeAppPingFrame(frame []byte) (ch Channel, seq uint32, token uint64, ok bool) {
	if len(frame) != wireHeaderSize+pingPayloadSize {
		return 0, 0, 0, false
	}
	ch = Channel(frame[0])
	if ch != wsAppPingChannel && ch != wsAppPongChannel {
		return 0, 0, 0, false
	}
	seq = binary.BigEndian.Uint32(frame[1:5])
	token = binary.BigEndian.Uint64(frame[5:13])
	return ch, seq, token, true
}

const seqLossWindowSize = 256

// seqLossWindow tracks packet loss over the last 256 monotonic sequence numbers (1-based) by counting gaps among received sequences.
type seqLossWindow struct {
	top  uint32
	bits [4]uint64
}

func (w *seqLossWindow) record(seq uint32) {
	if seq == 0 {
		return
	}
	if seq > w.top {
		shift := seq - w.top
		if shift >= seqLossWindowSize {
			w.bits = [4]uint64{}
		} else {
			w.shiftLeft(shift)
		}
		w.bits[0] |= 1
		w.top = seq
		return
	}
	d := w.top - seq
	if d >= seqLossWindowSize {
		return
	}
	w.bits[d/64] |= uint64(1) << (d % 64)
}

func (w *seqLossWindow) shiftLeft(n uint32) {
	wordShift := n / 64
	bitShift := n % 64
	var out [4]uint64
	for i := int(wordShift); i < 4; i++ {
		src := i - int(wordShift)
		out[i] = w.bits[src] << bitShift
		if bitShift > 0 && src > 0 {
			out[i] |= w.bits[src-1] >> (64 - bitShift)
		}
	}
	w.bits = out
}

func (w *seqLossWindow) counts() (sent, received uint64) {
	if w.top == 0 {
		return 0, 0
	}
	sent = uint64(w.top)
	if sent > seqLossWindowSize {
		sent = seqLossWindowSize
	}
	for _, word := range w.bits {
		received += uint64(bits.OnesCount64(word))
	}
	if received > sent {
		received = sent
	}
	return sent, received
}

func (w *seqLossWindow) loss() float64 {
	sent, received := w.counts()
	return LossFraction(sent, received)
}

// lossRing records up to 256 recent packet outcomes (lost vs delivered) in a fixed-size sliding window.
type lossRing struct {
	bits  [4]uint64 // bit = 1 means lost
	head  uint16
	count uint16
	lost  uint16
}

func (r *lossRing) record(lost bool) {
	idx := r.head
	word := idx / 64
	mask := uint64(1) << (idx % 64)
	if r.count == seqLossWindowSize {
		if r.bits[word]&mask != 0 {
			r.lost--
		}
	} else {
		r.count++
	}
	if lost {
		r.bits[word] |= mask
		r.lost++
	} else {
		r.bits[word] &^= mask
	}
	r.head = (idx + 1) % seqLossWindowSize
}

func (r *lossRing) counts() (total, received uint64) {
	if r.count == 0 {
		return 0, 0
	}
	total = uint64(r.count)
	lost := uint64(r.lost)
	if lost > total {
		lost = total
	}
	return total, total - lost
}

func (r *lossRing) loss() float64 {
	total, received := r.counts()
	return LossFraction(total, received)
}

// wsLinkMetrics holds thread-safe per-connection RTT, optional datagram loss, and byte/packet counters for WebSocket and WebTransport endpoints. Its mutex is a leaf lock so callers never risk lock-ordering inversions.
type wsLinkMetrics struct {
	mu          sync.Mutex
	rtt         rttEstimator
	pings       pingTracker
	unrelLoss   seqLossWindow
	seqLoss     seqLossWindow
	bytesSent   atomic.Uint64
	bytesRecv   atomic.Uint64
	packetsSent atomic.Uint64
	packetsRecv atomic.Uint64
}

func (m *wsLinkMetrics) issuePing(now time.Time) uint64 {
	m.mu.Lock()
	tok := m.pings.issue(now)
	m.mu.Unlock()
	return tok
}

func (m *wsLinkMetrics) handlePong(payload []byte, now time.Time) {
	tok, ok := decodeUDPPingPayload(payload)
	if !ok {
		return
	}
	m.mu.Lock()
	if rtt, matched := m.pings.match(tok, now); matched {
		m.rtt.sample(rtt)
	}
	m.mu.Unlock()
}

func (m *wsLinkMetrics) recordDatagramSeq(ch Channel, seq uint32) {
	m.mu.Lock()
	if ch == ChannelUnreliableSequenced {
		m.seqLoss.record(seq)
	} else if ch == ChannelUnreliable {
		m.unrelLoss.record(seq)
	}
	m.mu.Unlock()
}

func (m *wsLinkMetrics) recordSent(n int) {
	if n > 0 {
		m.bytesSent.Add(uint64(n))
	}
	m.packetsSent.Add(1)
}

func (m *wsLinkMetrics) recordRecv(n int) {
	if n > 0 {
		m.bytesRecv.Add(uint64(n))
	}
	m.packetsRecv.Add(1)
}

func (m *wsLinkMetrics) snapshot() LinkStats {
	m.mu.Lock()
	rtt, rttvar := m.rtt.stats()
	uSent, uRecv := m.unrelLoss.counts()
	sSent, sRecv := m.seqLoss.counts()
	m.mu.Unlock()
	return LinkStats{
		RTT:         rtt,
		RTTVar:      rttvar,
		Loss:        LossFraction(uSent+sSent, uRecv+sRecv),
		BytesSent:   m.bytesSent.Load(),
		BytesRecv:   m.bytesRecv.Load(),
		PacketsSent: m.packetsSent.Load(),
		PacketsRecv: m.packetsRecv.Load(),
	}
}
