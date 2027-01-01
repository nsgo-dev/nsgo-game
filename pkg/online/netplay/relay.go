package netplay

import (
	"encoding/binary"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// Relay wire format, version 1. Every relay frame travels as one ChannelUnreliable packet of the inner client or server transport, because reliability is end to end between the two RelayTransports, not per hop:
//
//	client to relay: version(1) to(4) body
//	relay to client: version(1) from(4) body
//
// A frame from the relay itself has from 0 and carries a control message:
//
//	members: version(1) 0(4) relayCtlMembers(1) epoch(4) count(2) peer(4)...
//
// The epoch counts the session's membership changes. The relay sends the membership again every second with the same epoch, and a client compares epochs as serial numbers, so the counter may wrap.
//
// A body between two peers is one of:
//
//	unreliable: relayBodyUnreliable(1) seq(4) payload
//	reliable:   relayBodyReliable(1) seq(4) payload
//	ack:        relayBodyAck(1) next(4) mask(8)
//
// An ack says every reliable seq below next arrived, and bit i of mask says next+1+i arrived too, so the sender retransmits only what is missing.
const (
	relayVersion     = 1
	relayFrameHeader = 5

	relayCtlMembers = 0x01

	relayBodyUnreliable = 0x01
	relayBodyReliable   = 0x02
	relayBodyAck        = 0x03
	relayBodyPacked     = 0x04
	// relayBodyFlagCompressed is bit 7 (0x80) of the RelayBody discriminator byte, marking a raw deflate-compressed payload (0x81 unreliable, 0x82 reliable). Peers that do not enable compression still inflate frames carrying this flag.
	relayBodyFlagCompressed = 0x80

	relayDataHeader         = 5
	relayAckSize            = 13
	relayPackedOverhead     = 3 // kind(1) + ack_count(1) + item_count(1)
	relayPackedItemOverhead = 7 // kind(1) + seq(4) + len(2)

	// relayWindow is how many reliable messages may be in flight to one peer, and how far ahead of the next expected one a receiver buffers.
	relayWindow = reliableWindow

	relayInitialRTO = reliableInitialRTO
	relayMinRTO     = reliableMinRTO
	relayMaxRTO     = reliableMaxRTO

	// relayMaxBuffered is how many payload bytes a receiver holds for one peer's reliable messages that arrived ahead of a missing one. A frame past it is dropped and the sender resends it after a timeout, so a peer that never sends the missing message cannot make the receiver hold relayWindow full payloads.
	relayMaxBuffered = reliableMaxBuffered

	// relayMaxRetransmits bounds the retransmissions one Recv call sends to one peer, so a long outage does not turn into a burst.
	relayMaxRetransmits = reliableMaxRetransmits

	// MaxRelayPayload is the largest payload RelayTransport.Send accepts: what fits in one UDP datagram after the relay's and the transport's headers.
	MaxRelayPayload = 64000
)

// ErrRelayBacklog is returned by RelayTransport.Send when a peer has not acknowledged the last 1024 reliable messages sent to it, so the sender stops instead of buffering without bound.
var ErrRelayBacklog = errors.New("net: relay backlog full")

// encodeRelayFrame builds a frame addressed to or from peer.
func encodeRelayFrame(peer PeerID, body []byte) []byte {
	b := make([]byte, relayFrameHeader+len(body))
	b[0] = relayVersion
	binary.BigEndian.PutUint32(b[1:5], uint32(peer))
	copy(b[relayFrameHeader:], body)
	return b
}

// decodeRelayFrame returns the frame's peer and a view of its body.
func decodeRelayFrame(b []byte) (PeerID, []byte, bool) {
	if len(b) < relayFrameHeader || b[0] != relayVersion {
		return 0, nil, false
	}
	return PeerID(binary.BigEndian.Uint32(b[1:5])), b[relayFrameHeader:], true
}

// encodeRelayMembers builds the relay's membership message for a session.
func encodeRelayMembers(epoch uint32, members []PeerID) []byte {
	body := make([]byte, 7+4*len(members))
	body[0] = relayCtlMembers
	binary.BigEndian.PutUint32(body[1:5], epoch)
	binary.BigEndian.PutUint16(body[5:7], uint16(len(members)))
	for i, id := range members {
		binary.BigEndian.PutUint32(body[7+4*i:], uint32(id))
	}
	return encodeRelayFrame(0, body)
}

// decodeRelayMembers parses a membership body. The peers must be sorted, distinct and non-zero.
func decodeRelayMembers(body []byte) (uint32, []PeerID, bool) {
	if len(body) < 7 || body[0] != relayCtlMembers {
		return 0, nil, false
	}
	epoch := binary.BigEndian.Uint32(body[1:5])
	n := int(binary.BigEndian.Uint16(body[5:7]))
	if len(body) != 7+4*n {
		return 0, nil, false
	}
	members := make([]PeerID, n)
	for i := range members {
		members[i] = PeerID(binary.BigEndian.Uint32(body[7+4*i:]))
		if members[i] == 0 || (i > 0 && members[i] <= members[i-1]) {
			return 0, nil, false
		}
	}
	return epoch, members, true
}

func encodeRelayData(kind byte, seq uint32, payload []byte) []byte {
	b := make([]byte, relayDataHeader+len(payload))
	b[0] = kind
	binary.BigEndian.PutUint32(b[1:5], seq)
	copy(b[relayDataHeader:], payload)
	return b
}

func encodeRelayAck(next uint32, mask uint64) []byte {
	b := make([]byte, relayAckSize)
	b[0] = relayBodyAck
	binary.BigEndian.PutUint32(b[1:5], next)
	binary.BigEndian.PutUint64(b[5:13], mask)
	return b
}

type relayPackedItem struct {
	kind    byte
	seq     uint32
	payload []byte
}

func encodeRelayPacked(acks []AckHeader, items []relayPackedItem) []byte {
	size := relayPackedOverhead + len(acks)*12
	for _, it := range items {
		size += relayPackedItemOverhead + len(it.payload)
	}
	b := make([]byte, 0, size)
	b = append(b, relayBodyPacked, byte(len(acks)))
	for _, a := range acks {
		b = binary.BigEndian.AppendUint32(b, a.Next)
		b = binary.BigEndian.AppendUint64(b, a.Mask)
	}
	b = append(b, byte(len(items)))
	for _, it := range items {
		b = append(b, it.kind)
		b = binary.BigEndian.AppendUint32(b, it.seq)
		b = binary.BigEndian.AppendUint16(b, uint16(len(it.payload)))
		b = append(b, it.payload...)
	}
	return b
}

func decodeRelayPacked(body []byte) (acks []AckHeader, items []relayPackedItem, ok bool) {
	if len(body) < relayPackedOverhead || body[0] != relayBodyPacked {
		return nil, nil, false
	}
	off := 1
	ackCount := int(body[off])
	off++
	if ackCount*12 > len(body)-off {
		return nil, nil, false
	}
	if ackCount > 0 {
		acks = make([]AckHeader, ackCount)
		for i := range ackCount {
			acks[i] = AckHeader{
				Next: binary.BigEndian.Uint32(body[off : off+4]),
				Mask: binary.BigEndian.Uint64(body[off+4 : off+12]),
			}
			off += 12
		}
	}
	if len(body)-off < 1 {
		return nil, nil, false
	}
	itemCount := int(body[off])
	off++
	if itemCount == 0 || itemCount*relayPackedItemOverhead > len(body)-off {
		return nil, nil, false
	}
	if itemCount > 0 {
		items = make([]relayPackedItem, itemCount)
		for i := range itemCount {
			if len(body)-off < relayPackedItemOverhead {
				return nil, nil, false
			}
			kind := body[off]
			seq := binary.BigEndian.Uint32(body[off+1 : off+5])
			plen := int(binary.BigEndian.Uint16(body[off+5 : off+7]))
			off += relayPackedItemOverhead
			if plen > len(body)-off {
				return nil, nil, false
			}
			items[i] = relayPackedItem{kind: kind, seq: seq, payload: body[off : off+plen]}
			off += plen
		}
	}
	if off != len(body) {
		return nil, nil, false
	}
	return acks, items, true
}

// RelayTransportConfig configures a RelayTransport.
type RelayTransportConfig struct {
	// Now is the clock for retransmission timers; nil uses time.Now.
	Now func() time.Time
	// Inbox bounds the packets the RelayTransport keeps until Recv takes them (see InboxLimits); the zero value uses the defaults. The inner transport's inbox has its own limits, set on it directly; the relay carries reliable messages as unreliable frames, so a frame the inner inbox drops is sent again.
	Inbox InboxLimits
	// Compression configures opt-in per-packet deflate compression on end-to-end relay payloads. Off by default (Enabled: false); RelayTransport still inflates compressed frames from peers up to MaxInflated (capped at MaxRelayPayload).
	Compression CompressionConfig
	// Congestion configures per-peer send-rate pacing, coalescing, and piggybacked acknowledgements on RelayTransport. When non-zero, reliable and unreliable sends share the per-peer rate budget, small reliable messages coalesce up to MTU, and acknowledgements piggyback onto outgoing frames.
	Congestion CongestionConfig
}

// RelayTransport is a peer-to-peer Transport whose packets travel through a Relay, so peers that cannot reach each other, behind NAT or in a browser, still exchange packets. It wraps a client transport connected to the relay: a WebSocketTransport (native or browser), a WebTransportTransport (native or browser), or a UDPClient.
//
// Peers reports the other members of the relay session the client joined, and Send addresses them by the IDs the relay assigned. ChannelReliableOrdered is reliable and ordered end to end: the transport numbers each peer's messages, the receiver acknowledges them, and lost ones are sent again, so it works over UDP, which drops datagrams, and survives the relay dropping a packet for a peer that is reconnecting. ChannelUnreliable packets are sent once and may be lost.
//
// Acknowledgements and retransmissions happen inside Recv, so a game polls Recv every tick, as LockstepSession and RollbackSession do.
type RelayTransport struct {
	inner Transport
	now   func() time.Time

	mu          sync.Mutex
	closed      bool
	localID     PeerID
	admissions  uint64
	epoch       uint32
	members     []PeerID
	peers       map[PeerID]*relayPeer
	compression CompressionConfig
	compEnabled atomic.Bool
	congestion  CongestionConfig
	paced       bool
	inbox       packetQueue
}

type relayPendingMsg struct {
	kind    byte
	payload []byte
}

// relayPeer is the end-to-end state for one remote peer.
type relayPeer struct {
	unrelSeq         uint32
	unrelLoss        seqLossWindow
	relLoss          lossRing
	bytesSent        uint64
	bytesRecv        uint64
	packetsSent      uint64
	packetsRecv      uint64
	rate             rateController
	unrelPending     []relayPendingMsg
	relPending       []relayPendingMsg
	unrelQueuedBytes int64
	relQueuedBytes   int64
	reliableStream
}

// NewRelayTransport wraps inner, a client transport whose handshake with a Relay has succeeded. Closing the RelayTransport closes inner. To reconnect after a drop, call the inner transport's Reconnect: within the relay's grace period the client keeps its ID and its messages, and unacknowledged reliable ones are sent again.
func NewRelayTransport(inner Transport, cfg RelayTransportConfig) *RelayTransport {
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	rt := &RelayTransport{
		inner:      inner,
		now:        now,
		localID:    inner.LocalID(),
		admissions: relayAdmissionsOf(inner),
		peers:      make(map[PeerID]*relayPeer),
		congestion: cfg.Congestion,
		paced:      cfg.Congestion != (CongestionConfig{}),
	}
	rt.inbox.setLimits(cfg.Inbox)
	if cfg.Compression.Validate() == nil {
		rt.compression = cfg.Compression
		rt.compEnabled.Store(cfg.Compression.Enabled)
	}
	return rt
}

// SetCongestionConfig enables or updates per-peer rate control, pacing, coalescing, and piggybacked acknowledgements on RelayTransport.
func (rt *RelayTransport) SetCongestionConfig(cfg CongestionConfig) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.congestion = cfg
	rt.paced = cfg != (CongestionConfig{})
	if rt.paced {
		resolved := resolveCongestionConfig(cfg, DefaultMTU)
		for _, p := range rt.peers {
			p.rate.reconfigure(resolved)
			p.minRTO = udpMinRTO
			p.ackSlack = udpAckSlack
		}
		return
	}
	// Drain any queued paced messages immediately so disabling pacing never strands them or reorders future sends.
	now := rt.now()
	ids := make([]PeerID, 0, len(rt.peers))
	for id := range rt.peers {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		p := rt.peers[id]
		p.minRTO = relayMinRTO
		p.ackSlack = 0
		for _, u := range p.unrelPending {
			p.unrelSeq++
			frame := encodeRelayFrame(id, encodeRelayData(u.kind, p.unrelSeq, u.payload))
			if err := rt.inner.Send(PeerBroadcast, ChannelUnreliable, frame); err == nil {
				p.packetsSent++
				p.bytesSent += uint64(len(frame))
			}
		}
		clear(p.unrelPending)
		p.unrelPending = nil
		p.unrelQueuedBytes = 0
		for _, m := range p.relPending {
			seg := p.enqueue(now, func(seq uint32) []byte {
				return encodeRelayData(m.kind, seq, m.payload)
			})
			frame := encodeRelayFrame(id, seg.payload)
			if err := rt.inner.Send(PeerBroadcast, ChannelUnreliable, frame); err == nil {
				p.packetsSent++
				p.bytesSent += uint64(len(frame))
			}
		}
		clear(p.relPending)
		p.relPending = nil
		p.relQueuedBytes = 0
	}
}

// CongestionConfig returns the active congestion control configuration for RelayTransport.
func (rt *RelayTransport) CongestionConfig() CongestionConfig {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.congestion
}

// SetCompression updates opt-in per-packet deflate compression settings and the decompression cap for RelayTransport. Even when Enabled is false, RelayTransport still inflates compressed frames from peers up to MaxInflated (capped at MaxRelayPayload).
func (rt *RelayTransport) SetCompression(cfg CompressionConfig) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	rt.mu.Lock()
	rt.compression = cfg
	rt.compEnabled.Store(cfg.Enabled)
	rt.mu.Unlock()
	return nil
}

// relayAdmitted is implemented by the client transports that count the handshakes admitting them as a new peer: WebSocketTransport and UDPClient.
type relayAdmitted interface {
	relayAdmissions() uint64
}

func relayAdmissionsOf(inner Transport) uint64 {
	if a, ok := inner.(relayAdmitted); ok {
		return a.relayAdmissions()
	}
	return 0
}

// LocalID returns the ID the relay assigned this client.
func (rt *RelayTransport) LocalID() PeerID {
	return rt.inner.LocalID()
}

// Peers returns the sorted IDs of the other members of this client's relay session, including members inside the relay's grace period, as of the last membership update Recv processed.
func (rt *RelayTransport) Peers() []PeerID {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.pumpLocked()
	return rt.othersLocked()
}

func (rt *RelayTransport) othersLocked() []PeerID {
	out := make([]PeerID, 0, len(rt.members))
	for _, id := range rt.members {
		if id != rt.localID {
			out = append(out, id)
		}
	}
	return out
}

// Send sends payload to a member of the session, or to every other member when to is PeerBroadcast. It returns ErrUnknownPeer for an ID outside the session, ErrPayloadTooLarge above MaxRelayPayload and ErrRelayBacklog when a peer has too many unacknowledged reliable messages. A reliable message the inner transport cannot send right now, because it is reconnecting, is kept and sent again; an unreliable one returns the inner transport's error.
func (rt *RelayTransport) Send(to PeerID, ch Channel, payload []byte) error {
	if ch != ChannelReliableOrdered && ch != ChannelUnreliable {
		return ErrInvalidPacket
	}
	if len(payload) > MaxRelayPayload {
		return ErrPayloadTooLarge
	}
	wirePayload := payload
	var compFlag byte
	if rt.compEnabled.Load() {
		rt.mu.Lock()
		compCfg := rt.compression
		rt.mu.Unlock()
		if comp, ok := compressForTransport(compCfg, payload); ok {
			wirePayload = comp
			compFlag = relayBodyFlagCompressed
		}
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.syncLocalLocked()
	var targets []PeerID
	if to == PeerBroadcast {
		targets = rt.othersLocked()
	} else {
		if to == rt.localID || !slices.Contains(rt.members, to) {
			return ErrUnknownPeer
		}
		targets = []PeerID{to}
	}
	if ch == ChannelReliableOrdered {
		for _, id := range targets {
			p := rt.peerLocked(id)
			pending := 0
			if rt.paced {
				pending = len(p.relPending)
			}
			if len(p.unacked)+pending+1 > relayWindow {
				return ErrRelayBacklog
			}
		}
	}
	now := rt.now()
	var firstErr error
	for _, id := range targets {
		p := rt.peerLocked(id)
		if rt.paced {
			if ch == ChannelUnreliable {
				budget := p.rate.unrelBudgetBytes()
				if p.unrelQueuedBytes > 0 && p.unrelQueuedBytes+int64(len(wirePayload)) > budget {
					if p.rate.cfg.UnreliablePolicy == UnreliableRefuse {
						if to != PeerBroadcast {
							return ErrCongestionBudget
						}
						if firstErr == nil {
							firstErr = ErrCongestionBudget
						}
						continue
					}
					continue
				}
				p.unrelPending = append(p.unrelPending, relayPendingMsg{
					kind:    relayBodyUnreliable | compFlag,
					payload: slices.Clone(wirePayload),
				})
				p.unrelQueuedBytes += int64(len(wirePayload))
			} else {
				p.relPending = append(p.relPending, relayPendingMsg{
					kind:    relayBodyReliable | compFlag,
					payload: slices.Clone(wirePayload),
				})
				p.relQueuedBytes += int64(len(wirePayload))
			}
			if err := rt.flushPeerLocked(id, p, now); err != nil && firstErr == nil {
				firstErr = err
			}
			continue
		}
		if ch == ChannelUnreliable {
			p.unrelSeq++
			frame := encodeRelayFrame(id, encodeRelayData(relayBodyUnreliable|compFlag, p.unrelSeq, wirePayload))
			err := rt.inner.Send(PeerBroadcast, ChannelUnreliable, frame)
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
			} else {
				p.packetsSent++
				p.bytesSent += uint64(len(frame))
			}
			continue
		}
		seg := p.enqueue(now, func(seq uint32) []byte {
			return encodeRelayData(relayBodyReliable|compFlag, seq, wirePayload)
		})
		frame := encodeRelayFrame(id, seg.payload)
		if err := rt.inner.Send(PeerBroadcast, ChannelUnreliable, frame); err != nil {
			if errors.Is(err, ErrClosed) && firstErr == nil {
				firstErr = err
			}
		} else {
			p.packetsSent++
			p.bytesSent += uint64(len(frame))
		}
	}
	return firstErr
}

// Recv pops the next packet from a session member without blocking. Each call first drains the inner transport, acknowledges reliable messages and resends the ones whose acknowledgement is overdue.
func (rt *RelayTransport) Recv() (Packet, bool) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.pumpLocked()
	return rt.inbox.pop()
}

// SetInboxLimits bounds the packets the transport keeps until Recv takes them (see InboxLimits). A peer whose queued reliable messages reach InboxLimits.Reliable is not acknowledged further, so it resends them once Recv has made room.
func (rt *RelayTransport) SetInboxLimits(l InboxLimits) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.inbox.setLimits(l)
}

// InboxStats reports what the transport's inbox holds and what its limits dropped or warned about.
func (rt *RelayTransport) InboxStats() InboxStats {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.inbox.stats()
}

// LinkStats reports the end-to-end RTT, RTT variance, sliding-window packet loss, and byte/packet counters for peer in the relay session.
func (rt *RelayTransport) LinkStats(peer PeerID) (LinkStats, bool) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.closed {
		return LinkStats{}, false
	}
	rt.syncLocalLocked()
	if peer == rt.localID || !slices.Contains(rt.members, peer) {
		return LinkStats{}, false
	}
	p := rt.peers[peer]
	if p == nil {
		var st LinkStats
		if rt.paced {
			st.SendRate = resolveCongestionConfig(rt.congestion, DefaultMTU).InitialRate
		}
		return st, true
	}
	var rtt, rttvar time.Duration
	if p.sampled {
		rtt, rttvar = max(p.srtt, minMeasuredRTT), p.rttvar
	}
	uSent, uRecv := p.unrelLoss.counts()
	rSent, rRecv := p.relLoss.counts()
	st := LinkStats{
		RTT:         rtt,
		RTTVar:      rttvar,
		Loss:        LossFraction(uSent+rSent, uRecv+rRecv),
		BytesSent:   p.bytesSent,
		BytesRecv:   p.bytesRecv,
		PacketsSent: p.packetsSent,
		PacketsRecv: p.packetsRecv,
	}
	if rt.paced {
		q := p.unrelQueuedBytes + p.relQueuedBytes
		st.SendRate = p.rate.sendRate()
		st.QueuedBytes = q
		st.DrainTime = p.rate.drainTime(q)
	}
	return st, true
}

// State returns the underlying client transport's connection state (or ConnClosed after Close, and ConnOpen when the inner transport has no State method).
func (rt *RelayTransport) State() ConnState {
	rt.mu.Lock()
	closed := rt.closed
	rt.mu.Unlock()
	if closed {
		return ConnClosed
	}
	if sr, ok := rt.inner.(interface{ State() ConnState }); ok {
		return sr.State()
	}
	return ConnOpen
}

// Err returns the underlying client transport's disconnect error, or nil after Close or when the inner transport has no Err method.
func (rt *RelayTransport) Err() error {
	rt.mu.Lock()
	closed := rt.closed
	rt.mu.Unlock()
	if closed {
		return nil
	}
	if er, ok := rt.inner.(interface{ Err() error }); ok {
		return er.Err()
	}
	return nil
}

// Close closes the inner transport.
func (rt *RelayTransport) Close() error {
	rt.mu.Lock()
	rt.closed = true
	rt.mu.Unlock()
	return rt.inner.Close()
}

// syncLocalLocked forgets the session when the inner transport was admitted as a new peer instead of resuming: after its grace period ran out, which also changes its ID, or after the relay restarted, which may hand out the same ID again. The new relay session's epochs, members and message numbers have nothing to do with the old ones.
func (rt *RelayTransport) syncLocalLocked() {
	id, admissions := rt.inner.LocalID(), relayAdmissionsOf(rt.inner)
	if id != rt.localID || admissions != rt.admissions {
		rt.localID = id
		rt.admissions = admissions
		rt.epoch = 0
		rt.members = nil
		clear(rt.peers)
	}
}

func (rt *RelayTransport) peerLocked(id PeerID) *relayPeer {
	p := rt.peers[id]
	if p == nil {
		p = &relayPeer{}
		if rt.paced {
			p.initWithRTO(relayMaxBuffered, udpMinRTO, udpAckSlack)
			p.rate.init(resolveCongestionConfig(rt.congestion, DefaultMTU))
		} else {
			p.init(relayMaxBuffered)
		}
		rt.peers[id] = p
	}
	return p
}

func (p *relayPeer) hasDueRetransmit(now time.Time) bool {
	for _, seg := range p.unacked {
		if !seg.sacked && (seg.fastDue || !now.Before(seg.due)) {
			return true
		}
	}
	return false
}

func (p *relayPeer) unackedBytes() int64 {
	var total int64
	for _, seg := range p.unacked {
		if !seg.sacked {
			total += int64(max(seg.wireBytes, len(seg.payload)))
		}
	}
	return total
}

func (p *relayPeer) hasQueued(now time.Time) bool {
	if len(p.unrelPending) > 0 || p.hasDueRetransmit(now) {
		return true
	}
	return len(p.relPending) > 0 && p.unackedBytes() < p.rate.inFlightLimit()
}

func (rt *RelayTransport) flushPeerLocked(id PeerID, p *relayPeer, now time.Time) error {
	if !rt.paced || !p.rate.beginPoll(now, p.hasQueued(now)) {
		return nil
	}
	mtu := p.rate.cfg.MTU
	var firstErr error
	unrelBurst := 0
	retxLeft := relayMaxRetransmits

	for p.rate.canSendMore(now) {
		hasRelWork := (retxLeft > 0 && p.hasDueRetransmit(now)) || len(p.relPending) > 0
		if len(p.unrelPending) > 0 && (unrelBurst < 2 || !hasRelWork) {
			u := p.unrelPending[0]
			p.unrelPending[0] = relayPendingMsg{}
			p.unrelPending = p.unrelPending[1:]
			if len(p.unrelPending) == 0 {
				p.unrelPending = nil
			}
			p.unrelQueuedBytes -= int64(len(u.payload))
			if p.unrelQueuedBytes < 0 {
				p.unrelQueuedBytes = 0
			}
			p.unrelSeq++

			var body []byte
			if relayFrameHeader+relayPackedOverhead+12+relayPackedItemOverhead+len(u.payload) <= mtu {
				if next, mask, ok := p.piggybackAck(); ok {
					body = encodeRelayPacked([]AckHeader{{Next: next, Mask: mask}}, []relayPackedItem{{
						kind:    u.kind,
						seq:     p.unrelSeq,
						payload: u.payload,
					}})
				}
			}
			if body == nil {
				body = encodeRelayData(u.kind, p.unrelSeq, u.payload)
			}
			frame := encodeRelayFrame(id, body)
			p.rate.onPacketSent(len(frame))
			if err := rt.inner.Send(PeerBroadcast, ChannelUnreliable, frame); err != nil {
				if firstErr == nil {
					firstErr = err
				}
			} else {
				p.packetsSent++
				p.bytesSent += uint64(len(frame))
			}
			unrelBurst++
			continue
		}

		unrelBurst = 0
		if !hasRelWork {
			break
		}

		var acks []AckHeader
		if next, mask, ok := p.piggybackAck(); ok {
			acks = []AckHeader{{Next: next, Mask: mask}}
		}
		ackBytes := len(acks) * 12

		var items []relayPackedItem
		itemsBytes := 0
		fits := func(payloadLen int) bool {
			if len(items) >= maxPackedCount {
				return false
			}
			if len(items) == 0 {
				return true
			}
			return relayFrameHeader+relayPackedOverhead+ackBytes+itemsBytes+relayPackedItemOverhead+payloadLen <= mtu
		}

		if retxLeft > 0 {
			rto := p.rto
			if rto <= 0 {
				rto = reliableInitialRTO
			}
			for _, seg := range p.unacked {
				if retxLeft == 0 || len(items) >= maxPackedCount {
					break
				}
				if seg.sacked || (!seg.fastDue && now.Before(seg.due)) {
					continue
				}
				if len(seg.payload) < relayDataHeader {
					continue
				}
				rawPl := seg.payload[relayDataHeader:]
				if !fits(len(rawPl)) {
					break
				}
				isRTO := !seg.fastDue
				p.rate.onLoss(now, ChannelReliableOrdered, seg.seq, p.sendSeq, isRTO)
				p.relLoss.record(true)
				seg.fastDue = false
				seg.fastRetxFence = p.sendSeq
				seg.retries++
				seg.sentAt = now
				seg.due = now.Add(min(rto<<min(seg.retries, 6), reliableMaxRTO))
				retxLeft--
				items = append(items, relayPackedItem{
					kind:    seg.payload[0],
					seq:     seg.seq,
					payload: rawPl,
				})
				itemsBytes += relayPackedItemOverhead + len(rawPl)
			}
		}

		inFlight := p.unackedBytes()
		inFlightCap := p.rate.inFlightLimit()
		for len(p.relPending) > 0 && len(items) < maxPackedCount && inFlight < inFlightCap {
			m := p.relPending[0]
			if !fits(len(m.payload)) {
				break
			}
			p.relPending[0] = relayPendingMsg{}
			p.relPending = p.relPending[1:]
			if len(p.relPending) == 0 {
				p.relPending = nil
			}
			p.relQueuedBytes -= int64(len(m.payload))
			if p.relQueuedBytes < 0 {
				p.relQueuedBytes = 0
			}
			seg := p.enqueue(now, func(seq uint32) []byte {
				return encodeRelayData(m.kind, seq, m.payload)
			})
			seg.wireBytes = relayFrameHeader + relayPackedItemOverhead + len(m.payload)
			inFlight += int64(seg.wireBytes)
			items = append(items, relayPackedItem{
				kind:    m.kind,
				seq:     seg.seq,
				payload: m.payload,
			})
			itemsBytes += relayPackedItemOverhead + len(m.payload)
		}

		if len(items) == 0 {
			break
		}
		var body []byte
		if len(items) == 1 && (len(acks) == 0 || len(items[0].payload) > 0xFFFF) {
			body = encodeRelayData(items[0].kind, items[0].seq, items[0].payload)
		} else {
			body = encodeRelayPacked(acks, items)
		}
		frame := encodeRelayFrame(id, body)
		p.rate.onPacketSent(len(frame))
		if err := rt.inner.Send(PeerBroadcast, ChannelUnreliable, frame); err != nil {
			if errors.Is(err, ErrClosed) && firstErr == nil {
				firstErr = err
			}
		} else {
			p.packetsSent++
			p.bytesSent += uint64(len(frame))
		}
	}

	if !p.hasQueued(now) {
		p.rate.markIdle()
	}
	return firstErr
}

// pumpLocked drains the inner transport, then sends due acknowledgements and retransmissions.
func (rt *RelayTransport) pumpLocked() {
	rt.syncLocalLocked()
	now := rt.now()
	for {
		pkt, ok := rt.inner.Recv()
		if !ok {
			break
		}
		rt.ingestLocked(pkt.Payload, now)
	}
	ids := make([]PeerID, 0, len(rt.peers))
	for id := range rt.peers {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		p := rt.peers[id]
		rt.deliverBufferedLocked(id, p, now)
		if rt.paced {
			_ = rt.flushPeerLocked(id, p, now)
			if p.shouldSendIdleAck(now, udpAckDelay, udpAckEveryN) {
				if next, mask, ok := p.takeAck(); ok {
					ackFrame := encodeRelayFrame(id, encodeRelayAck(next, mask))
					if err := rt.inner.Send(PeerBroadcast, ChannelUnreliable, ackFrame); err == nil {
						p.packetsSent++
						p.bytesSent += uint64(len(ackFrame))
					}
				}
			}
			continue
		}
		if next, mask, ok := p.takeAck(); ok {
			ackFrame := encodeRelayFrame(id, encodeRelayAck(next, mask))
			if err := rt.inner.Send(PeerBroadcast, ChannelUnreliable, ackFrame); err == nil {
				p.packetsSent++
				p.bytesSent += uint64(len(ackFrame))
			}
		}
		p.forEachRetransmit(now, relayMaxRetransmits, func(seg *reliableSegment) bool {
			p.relLoss.record(true)
			frame := encodeRelayFrame(id, seg.payload)
			if err := rt.inner.Send(PeerBroadcast, ChannelUnreliable, frame); err == nil {
				p.packetsSent++
				p.bytesSent += uint64(len(frame))
			}
			return true
		})
	}
}

// ingestLocked handles one frame from the relay.
func (rt *RelayTransport) ingestLocked(frame []byte, now time.Time) {
	from, body, ok := decodeRelayFrame(frame)
	if !ok || len(body) == 0 {
		return
	}
	if from == 0 {
		rt.membersLocked(body)
		return
	}
	if from == rt.localID || !slices.Contains(rt.members, from) {
		return
	}
	p := rt.peerLocked(from)
	switch body[0] {
	case relayBodyUnreliable, relayBodyUnreliable | relayBodyFlagCompressed:
		if len(body) < relayDataHeader {
			return
		}
		seq := binary.BigEndian.Uint32(body[1:5])
		p.packetsRecv++
		p.bytesRecv += uint64(len(frame))
		p.unrelLoss.record(seq)
		raw := body[relayDataHeader:]
		var payload []byte
		if (body[0] & relayBodyFlagCompressed) != 0 {
			inflated, err := DecompressPayload(raw, rt.compression.effectiveMaxInflated(MaxRelayPayload))
			if err != nil {
				rt.inbox.refuseDecompression()
				return
			}
			payload = inflated
		} else {
			payload = slices.Clone(raw)
		}
		rt.inbox.push(Packet{From: from, Channel: ChannelUnreliable, Payload: payload, Seq: seq})
	case relayBodyReliable, relayBodyReliable | relayBodyFlagCompressed:
		if len(body) < relayDataHeader {
			return
		}
		p.packetsRecv++
		p.bytesRecv += uint64(len(frame))
		rt.reliableLocked(from, p, binary.BigEndian.Uint32(body[1:5]), body[relayDataHeader:], body[0]&relayBodyFlagCompressed, now)
	case relayBodyAck:
		if len(body) != relayAckSize {
			return
		}
		p.packetsRecv++
		p.bytesRecv += uint64(len(frame))
		res := p.ack(binary.BigEndian.Uint32(body[1:5]), binary.BigEndian.Uint64(body[5:13]), now)
		for range res.firstAcked {
			p.relLoss.record(false)
		}
		if rt.paced {
			if res.hasRTT {
				p.rate.onRTT(now, res.lastRTT)
			}
			if res.ackedBytes > 0 {
				p.rate.onAcked(now, ChannelReliableOrdered, res.ackedBytes, res.highestAcked)
			}
		}
	case relayBodyPacked:
		acks, items, ok := decodeRelayPacked(body)
		if !ok || len(items) == 0 {
			return
		}
		for _, it := range items {
			switch it.kind {
			case relayBodyUnreliable, relayBodyUnreliable | relayBodyFlagCompressed,
				relayBodyReliable, relayBodyReliable | relayBodyFlagCompressed:
			default:
				return
			}
		}
		p.packetsRecv++
		p.bytesRecv += uint64(len(frame))
		for _, a := range acks {
			res := p.ack(a.Next, a.Mask, now)
			for range res.firstAcked {
				p.relLoss.record(false)
			}
			if rt.paced {
				if res.hasRTT {
					p.rate.onRTT(now, res.lastRTT)
				}
				if res.ackedBytes > 0 {
					p.rate.onAcked(now, ChannelReliableOrdered, res.ackedBytes, res.highestAcked)
				}
			}
		}
		for _, it := range items {
			switch it.kind {
			case relayBodyUnreliable, relayBodyUnreliable | relayBodyFlagCompressed:
				p.unrelLoss.record(it.seq)
				var payload []byte
				if (it.kind & relayBodyFlagCompressed) != 0 {
					inflated, err := DecompressPayload(it.payload, rt.compression.effectiveMaxInflated(MaxRelayPayload))
					if err != nil {
						rt.inbox.refuseDecompression()
						continue
					}
					payload = inflated
				} else {
					payload = slices.Clone(it.payload)
				}
				rt.inbox.push(Packet{From: from, Channel: ChannelUnreliable, Payload: payload, Seq: it.seq})
			case relayBodyReliable, relayBodyReliable | relayBodyFlagCompressed:
				rt.reliableLocked(from, p, it.seq, it.payload, it.kind&relayBodyFlagCompressed, now)
			}
		}
	}
}

// membersLocked applies a membership update newer than the last one, forgetting peers that left. Epochs compare as serial numbers, so an update after the relay's counter wraps still counts as newer.
func (rt *RelayTransport) membersLocked(body []byte) {
	epoch, members, ok := decodeRelayMembers(body)
	if !ok || (rt.members != nil && int32(epoch-rt.epoch) <= 0) || !slices.Contains(members, rt.localID) {
		return
	}
	rt.epoch = epoch
	rt.members = members
	for id := range rt.peers {
		if !slices.Contains(members, id) {
			delete(rt.peers, id)
		}
	}
}

func (rt *RelayTransport) deliverReliableLocked(from PeerID, seq uint32, data []byte, flags byte, fromOOO bool) bool {
	if fromOOO && !rt.inbox.hasReliableRoom(from) {
		return false
	}
	var payload []byte
	if (flags & relayBodyFlagCompressed) != 0 {
		inflated, err := DecompressPayload(data, rt.compression.effectiveMaxInflated(MaxRelayPayload))
		if err != nil {
			rt.inbox.refuseDecompression()
			return true
		}
		payload = inflated
	} else if fromOOO {
		payload = data
	} else {
		payload = slices.Clone(data)
	}
	if fromOOO {
		rt.inbox.push(Packet{From: from, Channel: ChannelReliableOrdered, Payload: payload, Seq: seq})
		return true
	}
	// A peer past its reliable inbox cap is not acknowledged further, so it resends once Recv has made room instead of growing the inbox without bound (#546).
	return rt.inbox.admit(Packet{From: from, Channel: ChannelReliableOrdered, Payload: payload, Seq: seq})
}

// reliableLocked accepts a reliable message, delivering it and any buffered successors in order.
func (rt *RelayTransport) reliableLocked(from PeerID, p *relayPeer, seq uint32, payload []byte, flags byte, now time.Time) {
	p.receiveFlagsAt(seq, payload, flags, relayMaxBuffered, now, func(s uint32, data []byte, f byte, fromOOO bool) bool {
		return rt.deliverReliableLocked(from, s, data, f, fromOOO)
	})
}

// deliverBufferedLocked delivers a peer's buffered messages that follow the last one delivered, while its reliable inbox has room. A sender never resends a message the receiver reported as buffered, so pumpLocked calls it again after Recv has made room, and a message held back by the cap is still delivered.
func (rt *RelayTransport) deliverBufferedLocked(from PeerID, p *relayPeer, now time.Time) {
	p.drainBufferedFlagsAt(now, func(s uint32, data []byte, f byte, _ bool) bool {
		return rt.deliverReliableLocked(from, s, data, f, true)
	})
}
