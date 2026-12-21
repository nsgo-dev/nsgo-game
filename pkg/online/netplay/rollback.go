package netplay

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"slices"
)

// ErrRollbackWindowExceeded is returned when a late remote input arrives for a tick older than the retained MaxRollback snapshot window. RollbackSession.Step also returns it, as ErrRollbackStalled, while a remote peer's inputs are MaxRollback ticks behind.
var ErrRollbackWindowExceeded = errors.New("net: rollback window exceeded")

// ErrRollbackStalled is returned by RollbackSession.Step, which then simulates no tick, while the oldest tick still waiting for a remote peer's input is MaxRollback ticks back: simulating further would put that tick beyond the snapshots kept, where its input could no longer be rolled back to. It matches ErrRollbackWindowExceeded with errors.Is. Unlike a late input beyond the window, it is temporary: Step advances again once the input arrives or the host removes the peer. Step names each peer it waits for, as Waiting returns them; a host removes one that keeps the match stalled, since a stalled session sends that peer nothing more and so never reports it with ErrSessionBacklog.
var ErrRollbackStalled = fmt.Errorf("%w: waiting for remote input", ErrRollbackWindowExceeded)

// InputFrame is a deterministic per-tick player input sample.
type InputFrame struct {
	Tick uint32
	Peer PeerID
	Bits uint64
	Axes [2]int16
}

func (f InputFrame) sameInput(other InputFrame) bool {
	return f.Bits == other.Bits && f.Axes == other.Axes
}

// SimState is the deterministic simulation interface driven by LockstepSession
// and RollbackSession.
type SimState interface {
	// Step advances the simulation by one fixed tick using inputs sorted by PeerID.
	Step(inputs []InputFrame)
	// Save serializes the complete deterministic simulation state.
	Save() []byte
	// Load restores the complete simulation state from a snapshot returned by Save.
	Load(snapshot []byte) error
	// Checksum returns a deterministic 64-bit hash of the current simulation state.
	Checksum() uint64
}

// DesyncEvent describes a detected state checksum divergence between peers.
type DesyncEvent struct {
	Tick           uint32
	LocalPeer      PeerID
	RemotePeer     PeerID
	LocalChecksum  uint64
	RemoteChecksum uint64
}

// ChecksumBytes computes a deterministic 64-bit FNV-1a checksum over data.
func ChecksumBytes(data []byte) uint64 {
	h := fnv.New64a()
	_, _ = h.Write(data)
	return h.Sum64()
}

const (
	syncMsgInputSingle byte = 10
	syncMsgInputBundle byte = 11
	syncMsgChecksum    byte = 12
	syncMsgInputSync   byte = 15

	// noFrameAdvantage is the sentinel int16 value in syncMsgInputSync indicating the sender has not yet received an input from the recipient.
	noFrameAdvantage int16 = math.MinInt16

	// timeSyncWindow is the sliding-average window size (in input packets) used to smooth per-peer frame advantage for SuggestedWait.
	timeSyncWindow = 8
)

const inputFrameWireSize = 20 // tick(4) + peer(4) + bits(8) + axes[0](2) + axes[1](2)

func appendInputFrame(dst []byte, in InputFrame) []byte {
	dst = binary.BigEndian.AppendUint32(dst, in.Tick)
	dst = binary.BigEndian.AppendUint32(dst, uint32(in.Peer))
	dst = binary.BigEndian.AppendUint64(dst, in.Bits)
	dst = binary.BigEndian.AppendUint16(dst, uint16(in.Axes[0]))
	dst = binary.BigEndian.AppendUint16(dst, uint16(in.Axes[1]))
	return dst
}

func decodeInputFrame(src []byte) (InputFrame, bool) {
	if len(src) < inputFrameWireSize {
		return InputFrame{}, false
	}
	return InputFrame{
		Tick: binary.BigEndian.Uint32(src[0:4]),
		Peer: PeerID(binary.BigEndian.Uint32(src[4:8])),
		Bits: binary.BigEndian.Uint64(src[8:16]),
		Axes: [2]int16{
			int16(binary.BigEndian.Uint16(src[16:18])),
			int16(binary.BigEndian.Uint16(src[18:20])),
		},
	}, true
}

func encodeSingleInput(in InputFrame) []byte {
	buf := make([]byte, 0, 1+inputFrameWireSize)
	buf = append(buf, syncMsgInputSingle)
	return appendInputFrame(buf, in)
}

func encodeInputBundle(inputs []InputFrame) []byte {
	buf := make([]byte, 0, 2+len(inputs)*inputFrameWireSize)
	buf = append(buf, syncMsgInputBundle, byte(len(inputs)))
	for _, in := range inputs {
		buf = appendInputFrame(buf, in)
	}
	return buf
}

func appendInputSync(dst []byte, advantage int16, inputs []InputFrame) []byte {
	dst = append(dst, syncMsgInputSync)
	dst = binary.BigEndian.AppendUint16(dst, uint16(advantage))
	dst = append(dst, byte(len(inputs)))
	for _, in := range inputs {
		dst = appendInputFrame(dst, in)
	}
	return dst
}

func encodeInputSync(advantage int16, inputs []InputFrame) []byte {
	buf := make([]byte, 0, 4+len(inputs)*inputFrameWireSize)
	return appendInputSync(buf, advantage, inputs)
}

func putChecksumMsg(dst []byte, tick uint32, peer PeerID, sum uint64) {
	dst[0] = syncMsgChecksum
	binary.BigEndian.PutUint32(dst[1:5], tick)
	binary.BigEndian.PutUint32(dst[5:9], uint32(peer))
	binary.BigEndian.PutUint64(dst[9:17], sum)
}

func encodeChecksumMsg(tick uint32, peer PeerID, sum uint64) []byte {
	buf := make([]byte, 1+4+4+8)
	putChecksumMsg(buf, tick, peer, sum)
	return buf
}

func decodeChecksumMsg(src []byte) (tick uint32, peer PeerID, sum uint64, ok bool) {
	if len(src) < 16 {
		return 0, 0, 0, false
	}
	return binary.BigEndian.Uint32(src[0:4]),
		PeerID(binary.BigEndian.Uint32(src[4:8])),
		binary.BigEndian.Uint64(src[8:16]),
		true
}

func normalizePeers(transport Transport, peers []PeerID) []PeerID {
	seen := make(map[PeerID]struct{})
	out := make([]PeerID, 0, len(peers)+1)
	add := func(id PeerID) {
		if id == 0 {
			return
		}
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	if len(peers) == 0 && transport != nil {
		add(transport.LocalID())
		for _, p := range transport.Peers() {
			add(p)
		}
	} else {
		for _, p := range peers {
			add(p)
		}
		if transport != nil {
			add(transport.LocalID())
		}
	}
	slices.Sort(out)
	return out
}

type desyncKey struct {
	tick   uint32
	remote PeerID
}

// LockstepConfig configures a strict deterministic LockstepSession.
type LockstepConfig struct {
	Transport        Transport
	Sim              SimState
	Peers            []PeerID
	ChecksumInterval int
	OnDesync         func(DesyncEvent)
	// Host is the peer that admits and removes peers while the match runs, with AddPeer and RemovePeer. Zero means the lowest ID of Peers, leaving out the local peer when Join is set; a joining session that finds no other peer there, or that names itself, takes the lowest other ID the transport reports on each Poll until its join state arrives. Set it explicitly when joining over a relay, whose peer list may still be empty or include other newcomers. Every peer of a match must name the same host; call SetHost on all surviving peers to transfer membership authority during host migration.
	Host PeerID
	// Join starts the session as a peer joining a match already running. It takes no part until the host's join state arrives with the tick it joins at, the peers and the simulation's state, which it loads into Sim; until then Step does nothing and Active reports false. Peers then only serves to find the host when Host is zero.
	Join bool
}

// LockstepSession advances a deterministic simulation tick only once every
// participating peer's input for that tick has arrived, exchanging periodic
// state checksums to detect desyncs.
//
// Peers may join and leave while the match runs: the host admits one with AddPeer and removes one with RemovePeer, and every peer applies the change at the same tick.
type LockstepSession struct {
	match
	sim              SimState
	checksumInterval uint32
	onDesync         func(DesyncEvent)

	tick            uint32
	nextInput       uint32 // one past the latest tick of a local input sent
	inputs          map[uint32]map[PeerID]InputFrame
	history         map[uint32]map[PeerID]InputFrame // inputs of the ticks run, kept for lockstepChecksumHistory ticks
	localChecksums  map[uint32]uint64
	remoteChecksums map[uint32]map[PeerID]uint64
	reportedDesync  map[desyncKey]struct{}
	desyncs         []DesyncEvent
}

// NewLockstepSession creates a strict lockstep session.
func NewLockstepSession(cfg LockstepConfig) *LockstepSession {
	var interval uint32
	if cfg.ChecksumInterval > 0 {
		interval = uint32(cfg.ChecksumInterval)
	}
	return &LockstepSession{
		match:            newMatch(cfg.Transport, normalizePeers(cfg.Transport, cfg.Peers), cfg.Host, cfg.Join),
		sim:              cfg.Sim,
		checksumInterval: interval,
		onDesync:         cfg.OnDesync,
		inputs:           make(map[uint32]map[PeerID]InputFrame),
		history:          make(map[uint32]map[PeerID]InputFrame),
		localChecksums:   make(map[uint32]uint64),
		remoteChecksums:  make(map[uint32]map[PeerID]uint64),
		reportedDesync:   make(map[desyncKey]struct{}),
	}
}

// Tick returns the number of ticks simulated so far (also the next tick to execute). A joining peer's count starts at its join tick.
func (s *LockstepSession) Tick() uint32 {
	return s.tick
}

// Members returns the sorted IDs of the peers taking part in the current tick; it is empty while a joining peer waits for its join state.
func (s *LockstepSession) Members() []PeerID {
	return s.activeIDs(s.tick)
}

// Active reports whether the local peer takes part in the current tick: false while a joining peer waits for its join state, and from the tick the host removed the local peer at.
func (s *LockstepSession) Active() bool {
	return s.joined && s.activeAt(s.localID, s.tick)
}

// Host returns the PeerID of the peer currently authorized to admit and remove members.
func (s *LockstepSession) Host() PeerID {
	return s.host
}

// SetHost updates the session's membership host PeerID after a host migration.
// It returns ErrUnknownPeer when host is 0, equals LocalID on a peer still
// waiting to join, is not an active member of a joined session, or already has
// a leave scheduled. Changing host while waiting to join clears any partial
// join-state assembly from the previous host, and stepping down from host clears
// unsent pending joins.
func (s *LockstepSession) SetHost(host PeerID) error {
	if host == 0 {
		return ErrUnknownPeer
	}
	if !s.joined {
		if host == s.localID {
			return ErrUnknownPeer
		}
		if host != s.host {
			s.assembly = joinAssembly{}
		}
		s.host = host
		return nil
	}
	mm := s.member(host)
	if mm == nil || mm.hasLeave {
		return ErrUnknownPeer
	}
	if s.isHost() && host != s.localID {
		s.pending = nil
	}
	s.host = host
	return nil
}

// Desyncs returns a copy of the most recent DesyncEvents observed, up to maxDesyncHistory of them; OnDesync still sees every one.
func (s *LockstepSession) Desyncs() []DesyncEvent {
	out := make([]DesyncEvent, len(s.desyncs))
	copy(out, s.desyncs)
	return out
}

// SubmitInput records the local peer's input for in.Tick and sends it to every other peer taking part in that tick. An input for a tick already run or more than 256 ticks ahead, or for a tick the local peer takes no part in, is ignored, as is any input once the host has removed the local peer: the host's leave change carries the inputs every peer uses. A send the transport cannot make right now, to a peer that is reconnecting or that a relay has not announced yet, is kept and retried by Poll; once too many wait for one peer, SubmitInput returns ErrSessionBacklog.
func (s *LockstepSession) SubmitInput(in InputFrame) error {
	in.Peer = s.localID
	d := tickDelta(in.Tick, s.tick)
	if !s.joined || !s.accepts(in) || d < 0 || d > maxLockstepLeadTicks {
		return nil
	}
	s.recordInput(in)
	s.nextInput = tickMax(s.nextInput, in.Tick+1)
	payload := encodeSingleInput(in)
	var firstErr error
	for _, mm := range s.members {
		if mm.id == s.localID || !mm.activeAt(in.Tick) {
			continue
		}
		if err := s.send(mm.id, payload); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return errors.Join(firstErr, s.takeBacklog())
}

// AddPeer admits a peer to the running match and returns the tick it joins at. Only the host may call it, typically when its transport reports the peer (PeerJoined, or a new member in a RelayTransport's Peers). The tick is the host's next own input tick, so no peer has run it yet; the other peers learn of the change before the host's input for that tick, and inputs before it are not expected from the new peer. Once the host's simulation stands at the start of the join tick, Step sends the new peer the state, which must be no larger than MaxJoinStateSize, the tick and the peers.
//
// Adding a peer that already takes part returns its join tick. It returns ErrNotHost on any other peer, ErrPeerRejoin for a peer that has left, ErrUnknownPeer for ID 0 and ErrPayloadTooLarge when the state is larger than MaxJoinStateSize.
func (s *LockstepSession) AddPeer(id PeerID) (uint32, error) {
	if tick, done, err := s.checkAdd(id); err != nil || done {
		return tick, err
	}
	if len(s.sim.Save()) > MaxJoinStateSize {
		return 0, ErrPayloadTooLarge
	}
	c := memberChange{kind: memberJoin, peer: id, tick: tickMax(s.tick, s.nextInput)}
	s.applyChange(c)
	s.announce(c, s.tick)
	s.pending = append(s.pending, pendingJoin{peer: id, tick: c.tick})
	s.sendDueJoinStates()
	return c.tick, nil
}

// RemovePeer removes a peer from the running match and returns the tick from which no peer waits for it. Only the host may call it, typically once its transport reports the peer gone (PeerLeft, or a RelayTransport's Peers no longer listing it). The tick is the host's next own input tick or the peer's join tick, whichever is later. The change carries the inputs the host holds from the peer for the ticks before it and a zero input for each tick the host never received, so every peer runs those ticks alike; a peer still sending when removed may have reached another peer with an input the host never saw, so remove a peer after it has stopped sending.
//
// Removing a peer that is already leaving, or that left, returns its leave tick. It returns ErrNotHost on any other peer, ErrHostLeave for the host and ErrUnknownPeer for a peer not in the match.
func (s *LockstepSession) RemovePeer(id PeerID) (uint32, error) {
	mm, tick, done, err := s.checkRemove(id)
	if err != nil || done {
		return tick, err
	}
	leave := tickMax(tickMax(s.tick, s.nextInput), mm.from)
	first := s.tick - lockstepChecksumHistory
	if tickDelta(s.tick, s.start) < lockstepChecksumHistory {
		first = s.start
	}
	first = tickMax(mm.from, first)
	c := memberChange{kind: memberLeave, peer: id, tick: leave, inputs: leaveInputs(id, first, s.tick, leave, func(t uint32) (InputFrame, bool) {
		if in, ok := s.inputs[t][id]; ok {
			return in, true
		}
		in, ok := s.history[t][id]
		return in, ok
	})}
	s.applyChange(c)
	s.announce(c, s.tick)
	return leave, nil
}

// Poll drains all pending input, checksum and membership messages from the Transport, first sending again the messages kept for peers the transport could not reach.
func (s *LockstepSession) Poll() {
	s.resolveHost()
	s.flush()
	for {
		pkt, ok := s.transport.Recv()
		if !ok {
			return
		}
		if len(pkt.Payload) == 0 {
			continue
		}
		switch pkt.Payload[0] {
		case syncMsgInputSingle:
			if in, valid := decodeInputFrame(pkt.Payload[1:]); valid && pkt.From == in.Peer {
				s.receiveInput(in)
			}
		case syncMsgInputBundle:
			if len(pkt.Payload) < 2 {
				continue
			}
			count := int(pkt.Payload[1])
			src := pkt.Payload[2:]
			for range count {
				in, valid := decodeInputFrame(src)
				if !valid {
					break
				}
				src = src[inputFrameWireSize:]
				if pkt.From == in.Peer {
					s.receiveInput(in)
				}
			}
		case syncMsgInputSync:
			if len(pkt.Payload) < 4 {
				continue
			}
			count := int(pkt.Payload[3])
			src := pkt.Payload[4:]
			for range count {
				in, valid := decodeInputFrame(src)
				if !valid {
					break
				}
				src = src[inputFrameWireSize:]
				if pkt.From == in.Peer {
					s.receiveInput(in)
				}
			}
		case syncMsgChecksum:
			if tick, peer, sum, valid := decodeChecksumMsg(pkt.Payload[1:]); valid && pkt.From == peer && s.member(peer) != nil {
				s.recordRemoteChecksum(tick, peer, sum)
			}
		case syncMsgMembership:
			if c, valid := decodeMemberChange(pkt.Payload); valid && s.joined && pkt.From == s.host {
				s.applyChange(c)
			}
		case syncMsgJoinState:
			if !s.joined && pkt.From == s.host {
				if blob, done := s.assembly.add(pkt.Payload); done {
					s.join(blob)
				}
			}
		}
	}
}

// Step polls incoming packets and advances the simulation by one tick if every
// peer's input for the current tick is present. Returns true when a tick executed.
func (s *LockstepSession) Step() bool {
	s.Poll()
	if !s.Active() {
		return false
	}
	ids := s.activeIDs(s.tick)
	tickInputs := s.inputs[s.tick]
	ordered := make([]InputFrame, 0, len(ids))
	for _, id := range ids {
		in, ok := tickInputs[id]
		if !ok {
			return false
		}
		ordered = append(ordered, in)
	}

	executedTick := s.tick
	s.sim.Step(ordered)
	s.history[executedTick] = tickInputs
	delete(s.inputs, executedTick)
	s.tick++
	s.pruneChecksums(executedTick)

	if s.checksumInterval > 0 && (executedTick+1)%s.checksumInterval == 0 {
		sum := s.sim.Checksum()
		s.localChecksums[executedTick] = sum
		msg := encodeChecksumMsg(executedTick, s.localID, sum)
		for _, mm := range s.members {
			if mm.id != s.localID && mm.activeAt(executedTick) {
				_ = s.send(mm.id, msg)
			}
		}
		s.checkDesyncAt(executedTick)
	}
	s.sendDueJoinStates()
	s.pruneMembers(s.tick)
	return true
}

// receiveInput takes a remote peer's own input: kept aside while the peer is not a member yet, recorded when the session accepts it.
func (s *LockstepSession) receiveInput(in InputFrame) {
	switch {
	case in.Peer == s.localID:
	case s.member(in.Peer) == nil:
		s.stray(in)
	case s.accepts(in):
		s.recordInput(in)
	}
}

// applyChange applies a membership change, the host's own or one it announced.
func (s *LockstepSession) applyChange(c memberChange) {
	switch c.kind {
	case memberJoin:
		if s.member(c.peer) != nil {
			return
		}
		s.addMember(c.peer, c.tick)
		for _, in := range s.takeStrays(c.peer) {
			if s.accepts(in) {
				s.recordInput(in)
			}
		}
		// Local inputs sent before this peer was known never reached it.
		var own []InputFrame
		for t, m := range s.inputs {
			if in, ok := m[s.localID]; ok && tickAtOrAfter(t, c.tick) {
				own = append(own, in)
			}
		}
		slices.SortFunc(own, func(a, b InputFrame) int { return tickCompare(a.Tick, b.Tick) })
		if c.peer != s.localID {
			s.sendInputs(c.peer, own)
		}
	case memberLeave:
		mm := s.member(c.peer)
		if mm == nil || mm.hasLeave || tickBefore(c.tick, mm.from) {
			return
		}
		mm.until = c.tick
		mm.hasLeave = true
		for t, m := range s.inputs {
			if tickAtOrAfter(t, c.tick) {
				delete(m, c.peer)
			}
		}
		// The host's view of the leaving peer's inputs is final. Ticks more than 256 ahead are kept too: a peer may trail the host and still need them.
		for _, in := range c.inputs {
			if tickAtOrAfter(in.Tick, mm.from) && tickAtOrAfter(in.Tick, s.tick) {
				s.storeInput(in)
			}
		}
	}
}

// join loads the host's join state and starts taking part at its tick.
func (s *LockstepSession) join(blob []byte) {
	js, ok := decodeJoinState(blob)
	if !ok || !s.acceptJoinState(js) || s.sim.Load(js.state) != nil {
		return
	}
	s.members = js.members
	s.joined = true
	s.start = js.tick
	s.tick = js.tick
	s.nextInput = js.tick
	clear(s.inputs)
	// The inputs of members already leaving come from the host's declaration, which the changes announcing their leave carried before this peer joined.
	for _, in := range js.inputs {
		s.storeInput(in)
	}
	for _, mm := range s.members {
		for _, in := range s.takeStrays(mm.id) {
			if s.accepts(in) {
				s.recordInput(in)
			}
		}
	}
}

// sendDueJoinStates sends each pending join its state once the host's simulation stands at the start of its join tick. A state grown past MaxJoinStateSize turns the join into a leave.
func (s *LockstepSession) sendDueJoinStates() {
	for _, p := range s.takePending(func(p pendingJoin) bool { return tickAtOrBefore(p.tick, s.tick) }) {
		if mm := s.member(p.peer); mm == nil || (mm.hasLeave && tickAtOrBefore(mm.until, p.tick)) {
			continue
		}
		js, ok := s.joinStateFor(p, s.sim.Save(), func(id PeerID, t uint32) (InputFrame, bool) {
			if in, ok := s.inputs[t][id]; ok {
				return in, true
			}
			in, ok := s.history[t][id]
			return in, ok
		})
		if !ok {
			_, _ = s.RemovePeer(p.peer)
			continue
		}
		s.sendJoinState(p.peer, js)
	}
}

// maxLockstepLeadTicks bounds how far ahead of the current tick an input may be
// recorded, so a peer cannot grow the input map without bound.
const maxLockstepLeadTicks = 256

// lockstepChecksumHistory is how many ticks of checksums a lockstep session keeps
// for desync reports.
const lockstepChecksumHistory = 256

// maxDesyncHistory is how many of the most recent DesyncEvents a session keeps for Desyncs, so a member that sends a mismatching checksum for every tick cannot grow the list for the whole match.
const maxDesyncHistory = 256

// appendDesync appends ev to list, dropping the oldest event once list holds maxDesyncHistory.
func appendDesync(list []DesyncEvent, ev DesyncEvent) []DesyncEvent {
	if len(list) < maxDesyncHistory {
		return append(list, ev)
	}
	copy(list, list[1:])
	list[len(list)-1] = ev
	return list
}

func (s *LockstepSession) recordInput(in InputFrame) {
	d := tickDelta(in.Tick, s.tick)
	if d < 0 || d > maxLockstepLeadTicks {
		return
	}
	s.storeInput(in)
}

func (s *LockstepSession) storeInput(in InputFrame) {
	m := s.inputs[in.Tick]
	if m == nil {
		m = make(map[PeerID]InputFrame)
		s.inputs[in.Tick] = m
	}
	m[in.Peer] = in
}

// pruneChecksums drops checksum, desync and input history older than the retention window so a long session does not accumulate it forever.
func (s *LockstepSession) pruneChecksums(executedTick uint32) {
	if tickDelta(executedTick, s.start) < lockstepChecksumHistory {
		return
	}
	floor := executedTick - lockstepChecksumHistory
	for t := range s.localChecksums {
		if tickBefore(t, floor) {
			delete(s.localChecksums, t)
		}
	}
	for t := range s.remoteChecksums {
		if tickBefore(t, floor) {
			delete(s.remoteChecksums, t)
		}
	}
	for k := range s.reportedDesync {
		if tickBefore(k.tick, floor) {
			delete(s.reportedDesync, k)
		}
	}
	for t := range s.history {
		if tickBefore(t, floor) {
			delete(s.history, t)
		}
	}
}

// recordRemoteChecksum keeps a member's checksum for a tick inside the checksum window, from lockstepChecksumHistory ticks back to as far ahead as inputs are taken, so a member cannot grow the map with checksums for ticks no peer runs yet or long since pruned.
func (s *LockstepSession) recordRemoteChecksum(tick uint32, peer PeerID, sum uint64) {
	d := tickDelta(tick, s.tick)
	if peer == s.localID || s.member(peer) == nil || d < -lockstepChecksumHistory || d > maxLockstepLeadTicks {
		return
	}
	m := s.remoteChecksums[tick]
	if m == nil {
		m = make(map[PeerID]uint64)
		s.remoteChecksums[tick] = m
	}
	m[peer] = sum
	s.checkDesyncAt(tick)
}

func (s *LockstepSession) checkDesyncAt(tick uint32) {
	localSum, ok := s.localChecksums[tick]
	if !ok {
		return
	}
	remotes := s.remoteChecksums[tick]
	for peer, remoteSum := range remotes {
		if remoteSum == localSum {
			continue
		}
		key := desyncKey{tick: tick, remote: peer}
		if _, already := s.reportedDesync[key]; already {
			continue
		}
		s.reportedDesync[key] = struct{}{}
		ev := DesyncEvent{
			Tick:           tick,
			LocalPeer:      s.localID,
			RemotePeer:     peer,
			LocalChecksum:  localSum,
			RemoteChecksum: remoteSum,
		}
		s.desyncs = appendDesync(s.desyncs, ev)
		if s.onDesync != nil {
			s.onDesync(ev)
		}
	}
}

// RollbackConfig configures a GGPO-style RollbackSession.
type RollbackConfig struct {
	Transport        Transport
	Sim              SimState
	Peers            []PeerID
	MaxRollback      int
	InputDelay       int
	ChecksumInterval int
	OnDesync         func(DesyncEvent)
	// Host is the peer that admits and removes peers while the match runs, with AddPeer and RemovePeer. Zero means the lowest ID of Peers, leaving out the local peer when Join is set; a joining session that finds no other peer there, or that names itself, takes the lowest other ID the transport reports on each Poll until its join state arrives. Set it explicitly when joining over a relay, whose peer list may still be empty or include other newcomers. Every peer of a match must name the same host; call SetHost on all surviving peers to transfer membership authority during host migration.
	Host PeerID
	// Join starts the session as a peer joining a match already running. It takes no part until the host's join state arrives with the tick it joins at, the peers and the simulation's state, which it loads into Sim; until then Step only polls and Active reports false. Peers then only serves to find the host when Host is zero.
	Join bool
}

// RollbackStats tracks runtime rollback and prediction metrics.
type RollbackStats struct {
	Rollbacks         int
	MaxRollbackDepth  int
	ResimulatedFrames int
	Predictions       int
	Mispredictions    int
	Desyncs           int
}

type peerTimeSync struct {
	hasRemoteTick  bool
	lastRemoteTick uint32
	hasRemoteAdv   bool
	lastRemoteAdv  int
	hasStepTick    bool
	lastStepTick   uint32
	skipCredit     int
	stepsSinceRise int

	localRing   [timeSyncWindow]int
	localHead   int
	localCount  int
	remoteRing  [timeSyncWindow]int
	remoteHead  int
	remoteCount int
}

func (ts *peerTimeSync) pushLocal(v int) {
	ts.localRing[ts.localHead] = v
	ts.localHead = (ts.localHead + 1) % timeSyncWindow
	if ts.localCount < timeSyncWindow {
		ts.localCount++
	}
}

func (ts *peerTimeSync) pushRemote(v int) {
	ts.remoteRing[ts.remoteHead] = v
	ts.remoteHead = (ts.remoteHead + 1) % timeSyncWindow
	if ts.remoteCount < timeSyncWindow {
		ts.remoteCount++
	}
}

func (ts *peerTimeSync) shiftForLocalSkip(delta int) {
	for i := range ts.localCount {
		ts.localRing[i] -= delta
	}
	for i := range ts.remoteCount {
		ts.remoteRing[i] += delta
	}
}

func (ts *peerTimeSync) avgLocal() float64 {
	if ts.localCount == 0 {
		return 0
	}
	sum := 0
	for i := range ts.localCount {
		sum += ts.localRing[i]
	}
	return float64(sum) / float64(ts.localCount)
}

func (ts *peerTimeSync) avgRemote() float64 {
	if ts.remoteCount == 0 {
		return 0
	}
	sum := 0
	for i := range ts.remoteCount {
		sum += ts.remoteRing[i]
	}
	return float64(sum) / float64(ts.remoteCount)
}

func nextPow2(n int) int {
	p := 1
	for p < n {
		p <<= 1
	}
	return p
}

type snapshotSlot struct {
	tick  uint32
	valid bool
	data  []byte
}

type snapshotRing struct {
	slots  []snapshotSlot
	mask   uint32
	count  int
	oldest uint32
}

func newSnapshotRing(minSize int) snapshotRing {
	sz := nextPow2(max(minSize, 16))
	return snapshotRing{
		slots: make([]snapshotSlot, sz),
		mask:  uint32(sz - 1),
	}
}

func (r *snapshotRing) len() int { return r.count }

func (r *snapshotRing) put(tick uint32, snap []byte) {
	slot := &r.slots[tick&r.mask]
	if !slot.valid {
		if r.count == 0 || tickBefore(tick, r.oldest) {
			r.oldest = tick
		}
		r.count++
	} else if slot.tick != tick && tickBefore(tick, r.oldest) {
		r.oldest = tick
	}
	slot.tick = tick
	slot.valid = true
	slot.data = append(slot.data[:0], snap...)
}

func (r *snapshotRing) get(tick uint32) ([]byte, bool) {
	slot := &r.slots[tick&r.mask]
	if slot.valid && slot.tick == tick {
		return slot.data, true
	}
	return nil, false
}

func (r *snapshotRing) clear() {
	for i := range r.slots {
		r.slots[i].valid = false
	}
	r.count = 0
	r.oldest = 0
}

func (r *snapshotRing) pruneBefore(floor uint32) {
	if r.count == 0 {
		return
	}
	d := tickDelta(floor, r.oldest)
	if d <= 0 {
		return
	}
	if int(d) >= len(r.slots) {
		var minTick uint32
		hasMin := false
		for i := range r.slots {
			slot := &r.slots[i]
			if !slot.valid {
				continue
			}
			if tickBefore(slot.tick, floor) {
				slot.valid = false
				r.count--
			} else if !hasMin || tickBefore(slot.tick, minTick) {
				minTick = slot.tick
				hasMin = true
			}
		}
		if hasMin {
			r.oldest = minTick
		}
		return
	}
	for r.count > 0 && tickBefore(r.oldest, floor) {
		slot := &r.slots[r.oldest&r.mask]
		if slot.valid && slot.tick == r.oldest {
			slot.valid = false
			r.count--
		}
		r.oldest++
	}
}

func findFrame(frames []InputFrame, peer PeerID) (InputFrame, bool) {
	for i := range frames {
		if frames[i].Peer == peer {
			return frames[i], true
		}
	}
	return InputFrame{}, false
}

func upsertFrame(frames []InputFrame, in InputFrame) []InputFrame {
	for i := range frames {
		if frames[i].Peer == in.Peer {
			frames[i] = in
			return frames
		}
	}
	return append(frames, in)
}

func removeFrame(frames []InputFrame, peer PeerID) []InputFrame {
	for i := range frames {
		if frames[i].Peer == peer {
			last := len(frames) - 1
			frames[i] = frames[last]
			return frames[:last]
		}
	}
	return frames
}

type tickInputsSlot struct {
	tick   uint32
	valid  bool
	frames []InputFrame
}

type inputRing struct {
	slots  []tickInputsSlot
	mask   uint32
	count  int
	oldest uint32
}

func newInputRing(minSize int) inputRing {
	sz := nextPow2(max(minSize, 16))
	return inputRing{
		slots: make([]tickInputsSlot, sz),
		mask:  uint32(sz - 1),
	}
}

func (r *inputRing) len() int { return r.count }

func (r *inputRing) resetSlot(tick uint32) *tickInputsSlot {
	slot := &r.slots[tick&r.mask]
	if !slot.valid {
		if r.count == 0 || tickBefore(tick, r.oldest) {
			r.oldest = tick
		}
		r.count++
	} else if slot.tick != tick && tickBefore(tick, r.oldest) {
		r.oldest = tick
	}
	slot.tick = tick
	slot.valid = true
	slot.frames = slot.frames[:0]
	return slot
}

func (r *inputRing) get(tick uint32, peer PeerID) (InputFrame, bool) {
	slot := &r.slots[tick&r.mask]
	if !slot.valid || slot.tick != tick {
		return InputFrame{}, false
	}
	return findFrame(slot.frames, peer)
}

func (r *inputRing) clear() {
	for i := range r.slots {
		r.slots[i].valid = false
		r.slots[i].frames = r.slots[i].frames[:0]
	}
	r.count = 0
	r.oldest = 0
}

func (r *inputRing) pruneBefore(floor uint32) {
	if r.count == 0 {
		return
	}
	d := tickDelta(floor, r.oldest)
	if d <= 0 {
		return
	}
	if int(d) >= len(r.slots) {
		var minTick uint32
		hasMin := false
		for i := range r.slots {
			slot := &r.slots[i]
			if !slot.valid {
				continue
			}
			if tickBefore(slot.tick, floor) {
				slot.valid = false
				slot.frames = slot.frames[:0]
				r.count--
			} else if !hasMin || tickBefore(slot.tick, minTick) {
				minTick = slot.tick
				hasMin = true
			}
		}
		if hasMin {
			r.oldest = minTick
		}
		return
	}
	for r.count > 0 && tickBefore(r.oldest, floor) {
		slot := &r.slots[r.oldest&r.mask]
		if slot.valid && slot.tick == r.oldest {
			slot.valid = false
			slot.frames = slot.frames[:0]
			r.count--
		}
		r.oldest++
	}
}

// confirmedInputStore keeps confirmed per-tick inputs in a zero-alloc power-of-2 ring
// for the active window, falling back to a sparse overflow map only when two live ticks
// collide modulo ring size (e.g. a remote peer sending far-future inputs).
type confirmedInputStore struct {
	ring      []tickInputsSlot
	mask      uint32
	ringCount int
	oldest    uint32
	overflow  map[uint32][]InputFrame
}

func newConfirmedInputStore(minSize int) confirmedInputStore {
	sz := nextPow2(max(minSize, 64))
	return confirmedInputStore{
		ring: make([]tickInputsSlot, sz),
		mask: uint32(sz - 1),
	}
}

func (c *confirmedInputStore) len() int {
	return c.ringCount + len(c.overflow)
}

func (c *confirmedInputStore) put(in InputFrame) {
	if len(c.overflow) > 0 {
		if frames, ok := c.overflow[in.Tick]; ok {
			c.overflow[in.Tick] = upsertFrame(frames, in)
			return
		}
	}
	slot := &c.ring[in.Tick&c.mask]
	if !slot.valid {
		if c.ringCount == 0 || tickBefore(in.Tick, c.oldest) {
			c.oldest = in.Tick
		}
		c.ringCount++
		slot.tick = in.Tick
		slot.valid = true
		slot.frames = append(slot.frames[:0], in)
		return
	}
	if slot.tick == in.Tick {
		slot.frames = upsertFrame(slot.frames, in)
		return
	}
	if c.overflow == nil {
		c.overflow = make(map[uint32][]InputFrame)
	}
	c.overflow[in.Tick] = upsertFrame(c.overflow[in.Tick], in)
}

func (c *confirmedInputStore) tickFrames(tick uint32) []InputFrame {
	slot := &c.ring[tick&c.mask]
	if slot.valid && slot.tick == tick {
		return slot.frames
	}
	if len(c.overflow) > 0 {
		return c.overflow[tick]
	}
	return nil
}

func (c *confirmedInputStore) get(tick uint32, peer PeerID) (InputFrame, bool) {
	frames := c.tickFrames(tick)
	if len(frames) == 0 {
		return InputFrame{}, false
	}
	return findFrame(frames, peer)
}

func (c *confirmedInputStore) latestBefore(peer PeerID, tick uint32) (InputFrame, bool) {
	var bestTick uint32
	var best InputFrame
	hasBest := false

	if c.ringCount > 0 {
		d := tickDelta(tick, c.oldest)
		maxSteps := len(c.ring)
		if d <= 0 {
			maxSteps = 0
		} else if int(d) < maxSteps {
			maxSteps = int(d)
		}
		for step := uint32(1); step <= uint32(maxSteps); step++ {
			t := tick - step
			slot := &c.ring[t&c.mask]
			if slot.valid && slot.tick == t {
				if in, ok := findFrame(slot.frames, peer); ok {
					bestTick = t
					best = in
					hasBest = true
					break
				}
			}
		}
		if !hasBest && int(d) > len(c.ring) {
			for i := range c.ring {
				slot := &c.ring[i]
				if !slot.valid || !tickBefore(slot.tick, tick) {
					continue
				}
				if in, ok := findFrame(slot.frames, peer); ok && (!hasBest || tickAfter(slot.tick, bestTick)) {
					bestTick = slot.tick
					best = in
					hasBest = true
				}
			}
		}
	}

	if len(c.overflow) > 0 {
		for t, frames := range c.overflow {
			if !tickBefore(t, tick) {
				continue
			}
			if in, ok := findFrame(frames, peer); ok && (!hasBest || tickAfter(t, bestTick)) {
				bestTick = t
				best = in
				hasBest = true
			}
		}
	}
	return best, hasBest
}

func (c *confirmedInputStore) minTick(fallback uint32) uint32 {
	first := fallback
	for i := range c.ring {
		if c.ring[i].valid {
			first = tickMin(first, c.ring[i].tick)
		}
	}
	for t := range c.overflow {
		first = tickMin(first, t)
	}
	return first
}

func (c *confirmedInputStore) collectPeerFrom(peer PeerID, fromTick uint32) []InputFrame {
	var out []InputFrame
	for i := range c.ring {
		slot := &c.ring[i]
		if slot.valid && tickAtOrAfter(slot.tick, fromTick) {
			if in, ok := findFrame(slot.frames, peer); ok {
				out = append(out, in)
			}
		}
	}
	for t, frames := range c.overflow {
		if tickAtOrAfter(t, fromTick) {
			if in, ok := findFrame(frames, peer); ok {
				out = append(out, in)
			}
		}
	}
	return out
}

func (c *confirmedInputStore) deletePeerFrom(peer PeerID, fromTick uint32) {
	for i := range c.ring {
		slot := &c.ring[i]
		if slot.valid && tickAtOrAfter(slot.tick, fromTick) {
			slot.frames = removeFrame(slot.frames, peer)
			if len(slot.frames) == 0 {
				slot.valid = false
				c.ringCount--
			}
		}
	}
	for t, frames := range c.overflow {
		if tickAtOrAfter(t, fromTick) {
			frames = removeFrame(frames, peer)
			if len(frames) == 0 {
				delete(c.overflow, t)
			} else {
				c.overflow[t] = frames
			}
		}
	}
}

func (c *confirmedInputStore) clear() {
	for i := range c.ring {
		c.ring[i].valid = false
		c.ring[i].frames = c.ring[i].frames[:0]
	}
	c.ringCount = 0
	c.oldest = 0
	clear(c.overflow)
}

func (c *confirmedInputStore) pruneBefore(floor uint32) {
	if c.ringCount > 0 {
		d := tickDelta(floor, c.oldest)
		if d > 0 {
			if int(d) >= len(c.ring) {
				var minTick uint32
				hasMin := false
				for i := range c.ring {
					slot := &c.ring[i]
					if !slot.valid {
						continue
					}
					if tickBefore(slot.tick, floor) {
						slot.valid = false
						slot.frames = slot.frames[:0]
						c.ringCount--
					} else if !hasMin || tickBefore(slot.tick, minTick) {
						minTick = slot.tick
						hasMin = true
					}
				}
				if hasMin {
					c.oldest = minTick
				}
			} else {
				for c.ringCount > 0 && tickBefore(c.oldest, floor) {
					slot := &c.ring[c.oldest&c.mask]
					if slot.valid && slot.tick == c.oldest {
						slot.valid = false
						slot.frames = slot.frames[:0]
						c.ringCount--
					}
					c.oldest++
				}
			}
		}
	}
	if len(c.overflow) > 0 {
		for t := range c.overflow {
			if tickBefore(t, floor) {
				delete(c.overflow, t)
			}
		}
	}
}

type checksumSlot struct {
	sum   uint64
	tick  uint32
	valid bool
	sent  bool
}

type checksumRing struct {
	slots  []checksumSlot
	mask   uint32
	count  int
	oldest uint32
}

func newChecksumRing(minSize int) checksumRing {
	sz := nextPow2(max(minSize, 64))
	return checksumRing{
		slots: make([]checksumSlot, sz),
		mask:  uint32(sz - 1),
	}
}

func (r *checksumRing) len() int { return r.count }

func (r *checksumRing) set(tick uint32, sum uint64) {
	slot := &r.slots[tick&r.mask]
	if !slot.valid {
		if r.count == 0 || tickBefore(tick, r.oldest) {
			r.oldest = tick
		}
		r.count++
		slot.sent = false
	} else if slot.tick != tick {
		if tickBefore(tick, r.oldest) {
			r.oldest = tick
		}
		slot.sent = false
	}
	slot.tick = tick
	slot.valid = true
	slot.sum = sum
}

func (r *checksumRing) get(tick uint32) (uint64, bool) {
	slot := &r.slots[tick&r.mask]
	if slot.valid && slot.tick == tick {
		return slot.sum, true
	}
	return 0, false
}

func (r *checksumRing) isSent(tick uint32) bool {
	slot := &r.slots[tick&r.mask]
	return slot.valid && slot.tick == tick && slot.sent
}

func (r *checksumRing) markSent(tick uint32) {
	slot := &r.slots[tick&r.mask]
	if slot.valid && slot.tick == tick {
		slot.sent = true
	}
}

func (r *checksumRing) pruneBefore(floor uint32) {
	if r.count == 0 {
		return
	}
	d := tickDelta(floor, r.oldest)
	if d <= 0 {
		return
	}
	if int(d) >= len(r.slots) {
		var minTick uint32
		hasMin := false
		for i := range r.slots {
			slot := &r.slots[i]
			if !slot.valid {
				continue
			}
			if tickBefore(slot.tick, floor) {
				slot.valid = false
				slot.sent = false
				r.count--
			} else if !hasMin || tickBefore(slot.tick, minTick) {
				minTick = slot.tick
				hasMin = true
			}
		}
		if hasMin {
			r.oldest = minTick
		}
		return
	}
	for r.count > 0 && tickBefore(r.oldest, floor) {
		slot := &r.slots[r.oldest&r.mask]
		if slot.valid && slot.tick == r.oldest {
			slot.valid = false
			slot.sent = false
			r.count--
		}
		r.oldest++
	}
}

// RollbackSession runs a GGPO-style optimistic deterministic simulation:
// missing remote inputs are predicted by repeating the last confirmed input,
// pre-step snapshots are kept in a ring window, late divergent inputs trigger
// rollback + deterministic re-simulation, and confirmed ticks exchange periodic
// state checksums for immediate desync detection.
//
// Peers may join and leave while the match runs: the host admits one with AddPeer and removes one with RemovePeer, and every peer applies the change at the same tick, rolling back when it has already simulated past it.
type RollbackSession struct {
	match
	sim              SimState
	maxRollback      int
	inputDelay       int
	checksumInterval uint32
	onDesync         func(DesyncEvent)

	currentTick   uint32
	confirmedTick uint32 // highest tick with all peers' confirmed inputs and already simulated (valid when hasConfirmed)
	hasConfirmed  bool

	confirmedInputs confirmedInputStore
	usedInputs      inputRing
	localHistory    []InputFrame
	snapshots       snapshotRing

	computedChecksums checksumRing
	remoteChecksums   map[uint32]map[PeerID]uint64
	reportedDesync    map[desyncKey]struct{}
	desyncs           []DesyncEvent
	timeSync          map[PeerID]*peerTimeSync
	stats             RollbackStats

	stepScratch   []InputFrame
	sendBuf       []byte
	hasPrunedSum  bool
	lastPrunedSum uint32
}

// NewRollbackSession creates a GGPO-style rollback session.
func NewRollbackSession(cfg RollbackConfig) *RollbackSession {
	maxRB := cfg.MaxRollback
	if maxRB <= 0 {
		maxRB = 8
	}
	delay := cfg.InputDelay
	if delay < 0 {
		delay = 0
	}
	var interval uint32
	if cfg.ChecksumInterval > 0 {
		interval = uint32(cfg.ChecksumInterval)
	}

	m := newMatch(cfg.Transport, normalizePeers(cfg.Transport, cfg.Peers), cfg.Host, cfg.Join)
	redundantMax := min(8, max(1, maxRB))
	s := &RollbackSession{
		match:             m,
		sim:               cfg.Sim,
		maxRollback:       maxRB,
		inputDelay:        delay,
		checksumInterval:  interval,
		onDesync:          cfg.OnDesync,
		confirmedInputs:   newConfirmedInputStore(maxRB + delay + 16),
		usedInputs:        newInputRing(maxRB + 4),
		localHistory:      make([]InputFrame, 0, redundantMax),
		snapshots:         newSnapshotRing(maxRB + 4),
		computedChecksums: newChecksumRing(max(rollbackChecksumHistory, maxRB) + 16),
		remoteChecksums:   make(map[uint32]map[PeerID]uint64),
		reportedDesync:    make(map[desyncKey]struct{}),
		timeSync:          make(map[PeerID]*peerTimeSync),
		stepScratch:       make([]InputFrame, 0, max(len(m.members), 4)),
		sendBuf:           make([]byte, 0, 4+redundantMax*inputFrameWireSize),
	}
	for _, mm := range s.members {
		s.preconfirm(mm)
	}
	return s
}

// preconfirm confirms zero inputs for a member's first InputDelay ticks, which its first input, applied InputDelay ticks late, never covers.
func (s *RollbackSession) preconfirm(mm matchMember) {
	for i := range uint32(s.inputDelay) {
		t := mm.from + i
		if !mm.activeAt(t) {
			return
		}
		s.storeConfirmed(InputFrame{Tick: t, Peer: mm.id})
	}
}

// nextToConfirm returns the next tick awaiting confirmation.
func (s *RollbackSession) nextToConfirm() uint32 {
	if !s.hasConfirmed {
		return s.start
	}
	return s.confirmedTick + 1
}

// isConfirmed reports whether tick is at or before the highest confirmed tick.
func (s *RollbackSession) isConfirmed(tick uint32) bool {
	return s.hasConfirmed && tickAtOrBefore(tick, s.confirmedTick)
}

// Tick returns the current simulation tick (number of ticks executed so far). A joining peer's count starts at its join tick.
func (s *RollbackSession) Tick() uint32 {
	return s.currentTick
}

// ConfirmedTick returns the highest tick for which all peers' inputs are confirmed,
// or -1 if no tick is fully confirmed yet.
func (s *RollbackSession) ConfirmedTick() int64 {
	if !s.hasConfirmed {
		return -1
	}
	return int64(s.confirmedTick)
}

// Members returns the sorted IDs of the peers taking part in the current tick; it is empty while a joining peer waits for its join state.
func (s *RollbackSession) Members() []PeerID {
	return s.activeIDs(s.currentTick)
}

// Active reports whether the local peer takes part in the current tick: false while a joining peer waits for its join state, and from the tick the host removed the local peer at.
func (s *RollbackSession) Active() bool {
	return s.joined && s.activeAt(s.localID, s.currentTick)
}

// Host returns the PeerID of the peer currently authorized to admit and remove members.
func (s *RollbackSession) Host() PeerID {
	return s.host
}

// SetHost updates the session's membership host PeerID after a host migration.
// It returns ErrUnknownPeer when host is 0, equals LocalID on a peer still
// waiting to join, is not an active member of a joined session, or already has
// a leave scheduled. Changing host while waiting to join clears any partial
// join-state assembly from the previous host, and stepping down from host clears
// unsent pending joins.
func (s *RollbackSession) SetHost(host PeerID) error {
	if host == 0 {
		return ErrUnknownPeer
	}
	if !s.joined {
		if host == s.localID {
			return ErrUnknownPeer
		}
		if host != s.host {
			s.assembly = joinAssembly{}
		}
		s.host = host
		return nil
	}
	mm := s.member(host)
	if mm == nil || mm.hasLeave {
		return ErrUnknownPeer
	}
	if s.isHost() && host != s.localID {
		s.pending = nil
	}
	s.host = host
	return nil
}

// Stats returns a snapshot of the rollback session's metrics.
func (s *RollbackSession) Stats() RollbackStats {
	return s.stats
}

// Desyncs returns a copy of the most recent DesyncEvents detected, up to maxDesyncHistory of them; OnDesync and Stats().Desyncs still count every one.
func (s *RollbackSession) Desyncs() []DesyncEvent {
	out := make([]DesyncEvent, len(s.desyncs))
	copy(out, s.desyncs)
	return out
}

// AddPeer admits a peer to the running match and returns the tick it joins at. Only the host may call it, typically when its transport reports the peer (PeerJoined, or a new member in a RelayTransport's Peers). The tick is the one the host's next local input applies to (Tick plus InputDelay), so no peer has confirmed it yet; a peer that has already simulated past it rolls back. The new peer's inputs for its first InputDelay ticks are zero on every peer. Once the host has confirmed every tick before the join tick, it sends the new peer the state at the start of that tick, which must be no larger than MaxJoinStateSize, the tick and the peers.
//
// Adding a peer that already takes part returns its join tick. It returns ErrNotHost on any other peer, ErrPeerRejoin for a peer that has left, ErrUnknownPeer for ID 0 and ErrPayloadTooLarge when the state is larger than MaxJoinStateSize.
func (s *RollbackSession) AddPeer(id PeerID) (uint32, error) {
	if tick, done, err := s.checkAdd(id); err != nil || done {
		return tick, err
	}
	if len(s.sim.Save()) > MaxJoinStateSize {
		return 0, ErrPayloadTooLarge
	}
	c := memberChange{kind: memberJoin, peer: id, tick: s.currentTick + uint32(s.inputDelay)}
	s.applyChange(c)
	s.announce(c, s.currentTick)
	s.pending = append(s.pending, pendingJoin{peer: id, tick: c.tick})
	return c.tick, s.sendDueJoinStates()
}

// RemovePeer removes a peer from the running match and returns the tick from which no peer waits for or predicts it. Only the host may call it, typically once its transport reports the peer gone (PeerLeft, or a RelayTransport's Peers no longer listing it). The tick is the one the host's next local input applies to, or the peer's join tick, whichever is later. The change carries the inputs the host holds from the peer and a zero input for each unconfirmed tick the host never received, so every peer confirms those ticks alike, rolling back where it predicted otherwise; a peer still sending when removed may have reached another peer with an input the host never saw, so remove a peer after it has stopped sending.
//
// Removing a peer that is already leaving, or that left, returns its leave tick. It returns ErrNotHost on any other peer, ErrHostLeave for the host, ErrUnknownPeer for a peer not in the match, and ErrRollbackWindowExceeded when the host would have to roll back further than MaxRollback or the change would carry more inputs than fit one message.
func (s *RollbackSession) RemovePeer(id PeerID) (uint32, error) {
	mm, tick, done, err := s.checkRemove(id)
	if err != nil || done {
		return tick, err
	}
	return s.removeAt(mm, tickMax(s.currentTick+uint32(s.inputDelay), mm.from))
}

// dropJoin removes a joining peer whose join state cannot be sent, so no peer waits for or predicts it. Its leave tick is the one RemovePeer picks when the change fits one message. Otherwise it is the first tick after the peer's preconfirmed zero inputs, or the first tick the host has not confirmed if that is later: the peer never sent an input, so no peer can have confirmed a tick from there on, and the change carries at most InputDelay inputs.
func (s *RollbackSession) dropJoin(p pendingJoin) error {
	mm := s.member(p.peer)
	leave := tickMax(s.currentTick+uint32(s.inputDelay), mm.from)
	declareFrom := s.nextToConfirm()
	if tickDelta(leave, declareFrom) > maxLeaveInputs {
		leave = tickMax(mm.from+uint32(s.inputDelay), declareFrom)
	}
	_, err := s.removeAt(mm, leave)
	return err
}

// removeAt announces that mm leaves at tick leave, which no peer can have confirmed yet, with the inputs the host holds from it and a zero input for each unconfirmed tick it never received.
func (s *RollbackSession) removeAt(mm *matchMember, leave uint32) (uint32, error) {
	id := mm.id
	declareFrom := s.nextToConfirm()
	if tickDelta(leave, declareFrom) > maxLeaveInputs {
		return 0, ErrRollbackWindowExceeded
	}
	first := s.confirmedInputs.minTick(declareFrom)
	first = tickMax(first, mm.from)
	inputs := leaveInputs(id, first, declareFrom, leave, func(t uint32) (InputFrame, bool) {
		return s.confirmedInputs.get(t, id)
	})
	if len(inputs) > maxLeaveInputs {
		// Drop the oldest held inputs, which only a peer far behind could still need; every unconfirmed tick fits.
		inputs = inputs[len(inputs)-maxLeaveInputs:]
	}
	c := memberChange{kind: memberLeave, peer: id, tick: leave, inputs: inputs}
	mispredicted, at := s.applyChange(c)
	s.announce(c, s.currentTick)
	if mispredicted {
		if err := s.rollbackTo(at); err != nil {
			return leave, err
		}
	}
	return leave, nil
}

// Step submits the local input (applied at currentTick + InputDelay), drains incoming packets (executing any needed rollbacks), simulates the next tick, and exchanges checksums for newly confirmed ticks. While the local peer takes no part (see Active) it only polls. While the oldest unconfirmed tick is MaxRollback ticks back it only polls too, ignoring localInput, and returns ErrRollbackStalled, naming each peer the tick waits for (see Waiting), until the missing inputs arrive or the host removes those peers. It returns ErrSessionBacklog, after simulating the tick or instead of ErrRollbackStalled, when a remote peer has become unreachable for too long (see Poll).
func (s *RollbackSession) Step(localInput InputFrame) error {
	if !s.Active() {
		return s.Poll()
	}
	if s.stalled() {
		if err := s.poll(); err != nil {
			return err
		}
		if !s.Active() {
			return s.takeBacklog()
		}
		if s.stalled() {
			// A backlog is reported only once, so return it on its own rather than joined with the stall a caller skips.
			if err := s.takeBacklog(); err != nil {
				return err
			}
			return s.stallError()
		}
	}
	targetTick := s.currentTick + uint32(s.inputDelay)
	localInput.Peer = s.localID
	localInput.Tick = targetTick

	if s.accepts(localInput) {
		s.storeConfirmed(localInput)
		s.broadcastLocalInput(localInput)
	}

	if err := s.pollPackets(); err != nil {
		return err
	}
	if !s.Active() {
		if err := s.afterPoll(); err != nil {
			return err
		}
		return s.takeBacklog()
	}

	// Save pre-step snapshot before simulating currentTick.
	s.snapshots.put(s.currentTick, s.sim.Save())

	// Build deterministic peer-sorted inputs, predicting any missing remote inputs.
	inputs := s.buildTickInputs(s.currentTick, true)

	s.sim.Step(inputs)
	s.computedChecksums.set(s.currentTick, s.sim.Checksum())
	s.currentTick++

	if err := s.afterPoll(); err != nil {
		return err
	}
	return s.takeBacklog()
}

// Poll drains incoming remote inputs, checksums and membership messages from the Transport, rolling back and re-simulating if any late remote input or membership change diverges from what was previously simulated. It first sends again the messages kept for peers the transport could not reach, and returns ErrSessionBacklog once for a peer that more such messages wait for than a session keeps: that peer misses the messages sent to it from then on.
func (s *RollbackSession) Poll() error {
	return errors.Join(s.poll(), s.takeBacklog())
}

func (s *RollbackSession) poll() error {
	if err := s.pollPackets(); err != nil {
		return err
	}
	return s.afterPoll()
}

func (s *RollbackSession) afterPoll() error {
	s.advanceConfirmedAndChecksums()
	if err := s.sendDueJoinStates(); err != nil {
		return err
	}
	s.pruneHistory()
	s.pruneMembers(s.currentTick)
	return nil
}

func (s *RollbackSession) pollPackets() error {
	s.resolveHost()
	s.flush()
	earliestMispredict := uint32(0)
	hasMispredict := false
	mark := func(mis bool, tick uint32) {
		if mis && (!hasMispredict || tickBefore(tick, earliestMispredict)) {
			earliestMispredict = tick
			hasMispredict = true
		}
	}

	for {
		pkt, ok := s.transport.Recv()
		if !ok {
			break
		}
		if len(pkt.Payload) == 0 {
			continue
		}
		switch pkt.Payload[0] {
		case syncMsgInputSingle:
			if in, valid := decodeInputFrame(pkt.Payload[1:]); valid && pkt.From == in.Peer {
				mark(s.receiveInput(in))
			}
		case syncMsgInputBundle:
			if len(pkt.Payload) < 2 {
				continue
			}
			count := int(pkt.Payload[1])
			src := pkt.Payload[2:]
			var maxTick uint32
			hasTick := false
			for range count {
				in, valid := decodeInputFrame(src)
				if !valid {
					break
				}
				src = src[inputFrameWireSize:]
				if pkt.From == in.Peer {
					if !hasTick || tickAfter(in.Tick, maxTick) {
						maxTick = in.Tick
						hasTick = true
					}
					mark(s.receiveInput(in))
				}
			}
			if hasTick {
				s.recordRemoteSync(pkt.From, noFrameAdvantage, maxTick, true)
			}
		case syncMsgInputSync:
			if len(pkt.Payload) < 4 {
				continue
			}
			adv := int16(binary.BigEndian.Uint16(pkt.Payload[1:3]))
			count := int(pkt.Payload[3])
			src := pkt.Payload[4:]
			var maxTick uint32
			hasTick := false
			for range count {
				in, valid := decodeInputFrame(src)
				if !valid {
					break
				}
				src = src[inputFrameWireSize:]
				if pkt.From == in.Peer {
					if !hasTick || tickAfter(in.Tick, maxTick) {
						maxTick = in.Tick
						hasTick = true
					}
					mark(s.receiveInput(in))
				}
			}
			s.recordRemoteSync(pkt.From, adv, maxTick, hasTick)
		case syncMsgChecksum:
			if tick, peer, sum, valid := decodeChecksumMsg(pkt.Payload[1:]); valid && pkt.From == peer && s.member(peer) != nil {
				s.recordRemoteChecksum(tick, peer, sum)
			}
		case syncMsgMembership:
			if c, valid := decodeMemberChange(pkt.Payload); valid && s.joined && pkt.From == s.host {
				mark(s.applyChange(c))
			}
		case syncMsgJoinState:
			if !s.joined && pkt.From == s.host {
				if blob, done := s.assembly.add(pkt.Payload); done {
					s.join(blob)
				}
			}
		}
	}

	if hasMispredict {
		if err := s.rollbackTo(earliestMispredict); err != nil {
			return err
		}
	}
	return nil
}

func (s *RollbackSession) broadcastLocalInput(in InputFrame) {
	redundantMax := min(8, max(1, s.maxRollback))
	if len(s.localHistory) < redundantMax {
		s.localHistory = append(s.localHistory, in)
	} else {
		copy(s.localHistory, s.localHistory[1:])
		s.localHistory[redundantMax-1] = in
	}
	first, last := s.localHistory[0].Tick, s.localHistory[len(s.localHistory)-1].Tick
	for _, mm := range s.members {
		if mm.id != s.localID && tickAtOrAfter(last, mm.from) && (!mm.hasLeave || tickBefore(first, mm.until)) {
			adv := s.localAdvantageFor(mm.id)
			s.sendBuf = appendInputSync(s.sendBuf[:0], adv, s.localHistory)
			_ = s.send(mm.id, s.sendBuf)
		}
	}
}

func (s *RollbackSession) localAdvantageFor(peer PeerID) int16 {
	ts := s.timeSync[peer]
	if ts == nil || !ts.hasRemoteTick {
		return noFrameAdvantage
	}
	localTarget := s.currentTick + uint32(s.inputDelay)
	adv := tickDelta(localTarget, ts.lastRemoteTick)
	if adv > math.MaxInt16 {
		adv = math.MaxInt16
	}
	if adv < -math.MaxInt16 {
		adv = -math.MaxInt16
	}
	return int16(adv)
}

func (s *RollbackSession) recordRemoteSync(from PeerID, adv int16, maxTick uint32, hasTick bool) {
	if from == s.localID || s.member(from) == nil {
		return
	}
	if s.timeSync == nil {
		s.timeSync = make(map[PeerID]*peerTimeSync)
	}
	ts := s.timeSync[from]
	if ts == nil {
		ts = &peerTimeSync{}
		s.timeSync[from] = ts
	}
	remoteStep := 0
	if hasTick {
		if !ts.hasRemoteTick {
			ts.lastRemoteTick = maxTick
			ts.hasRemoteTick = true
		} else if tickAfter(maxTick, ts.lastRemoteTick) {
			if d := tickDelta(maxTick, ts.lastRemoteTick); d > 0 && d <= maxRollbackLeadTicks {
				remoteStep = int(d)
			}
			ts.lastRemoteTick = maxTick
		}
	}

	if remoteStep > 0 {
		if ts.hasStepTick {
			localStep := int(tickDelta(s.currentTick, ts.lastStepTick))
			if localStep < 0 {
				localStep = 0
			}
			if localStep < remoteStep {
				skip := remoteStep - localStep
				ts.skipCredit = min(ts.skipCredit+skip, s.maxRollback*2)
				ts.shiftForLocalSkip(skip)
			}
		}
		ts.lastStepTick = s.currentTick
		ts.hasStepTick = true
	}

	if adv != noFrameAdvantage {
		rAdv := int(adv)
		if rAdv > maxRollbackLeadTicks {
			rAdv = maxRollbackLeadTicks
		}
		if rAdv < -maxRollbackLeadTicks {
			rAdv = -maxRollbackLeadTicks
		}
		if ts.hasRemoteAdv {
			if rAdv > ts.lastRemoteAdv {
				rise := rAdv - ts.lastRemoteAdv
				ts.skipCredit = max(0, ts.skipCredit-rise)
				ts.stepsSinceRise = 0
			} else if ts.skipCredit > 0 {
				ts.stepsSinceRise++
				if ts.stepsSinceRise >= timeSyncWindow {
					ts.skipCredit--
					ts.stepsSinceRise = 0
				}
			}
		}
		ts.lastRemoteAdv = rAdv
		ts.hasRemoteAdv = true
		ts.pushRemote(rAdv + ts.skipCredit)
	}

	if ts.hasRemoteTick {
		localAdv := int(tickDelta(s.currentTick+uint32(s.inputDelay), ts.lastRemoteTick))
		if localAdv > maxRollbackLeadTicks {
			localAdv = maxRollbackLeadTicks
		}
		if localAdv < -maxRollbackLeadTicks {
			localAdv = -maxRollbackLeadTicks
		}
		ts.pushLocal(localAdv)
	}
}

// SuggestedWait returns the number of simulation ticks the local peer is estimated to be running ahead of the slowest active remote peer, based on frame advantages exchanged alongside inputs. Zero means the local peer is synchronized or behind and should step normally; a positive value means the local peer should slow down (for example with Loop.SetTimeScale) or skip a step while continuing to Poll until SuggestedWait returns 0.
func (s *RollbackSession) SuggestedWait() int {
	if !s.Active() {
		return 0
	}
	maxDiff := 0.0
	for _, mm := range s.members {
		if mm.id == s.localID || !mm.activeAt(s.currentTick) {
			continue
		}
		ts := s.timeSync[mm.id]
		if ts == nil || ts.localCount == 0 || ts.remoteCount == 0 {
			continue
		}
		diff := (ts.avgLocal() - ts.avgRemote()) / 2.0
		if diff > maxDiff {
			maxDiff = diff
		}
	}
	if maxDiff < 1.0 {
		return 0
	}
	wait := int(math.Floor(maxDiff))
	if wait > s.maxRollback {
		wait = s.maxRollback
	}
	return wait
}

// Waiting returns the sorted IDs of the remote peers whose input the oldest unconfirmed tick still waits for. While Step returns ErrRollbackStalled these are the peers holding the match; one that stays there, having stopped sending or become unreachable, is for the host to remove with RemovePeer.
func (s *RollbackSession) Waiting() []PeerID {
	t := s.nextToConfirm()
	frames := s.confirmedInputs.tickFrames(t)
	var ids []PeerID
	for _, mm := range s.members {
		if !mm.activeAt(t) || mm.id == s.localID {
			continue
		}
		if _, ok := findFrame(frames, mm.id); !ok {
			ids = append(ids, mm.id)
		}
	}
	return ids
}

// stallError returns ErrRollbackStalled naming each peer the session waits for.
func (s *RollbackSession) stallError() error {
	ids := s.Waiting()
	if len(ids) == 0 {
		return ErrRollbackStalled
	}
	errs := make([]error, len(ids))
	for i, id := range ids {
		errs[i] = fmt.Errorf("%w: peer %d", ErrRollbackStalled, id)
	}
	return errors.Join(errs...)
}

// stalled reports whether simulating the current tick would put the oldest unconfirmed tick more than MaxRollback ticks back, where a late input for it could no longer be rolled back to and the history kept for it would grow with every tick.
func (s *RollbackSession) stalled() bool {
	return int64(tickDelta(s.currentTick, s.nextToConfirm())) >= int64(s.maxRollback)
}

func (s *RollbackSession) storeConfirmed(in InputFrame) {
	s.confirmedInputs.put(in)
}

// maxRollbackLeadTicks bounds how far ahead of the current tick a remote input
// may be stored, so a peer cannot grow the future-input maps without limit.
const maxRollbackLeadTicks = 512

// receiveInput takes a remote peer's own input: kept aside while the peer is not a member yet, confirmed when the session accepts it. It reports a tick already simulated with a different input.
func (s *RollbackSession) receiveInput(in InputFrame) (mispredicted bool, tick uint32) {
	switch {
	case in.Peer == s.localID:
		return false, 0
	case s.member(in.Peer) == nil:
		s.stray(in)
		return false, 0
	case !s.accepts(in) || tickDelta(in.Tick, s.currentTick) > maxRollbackLeadTicks:
		return false, 0
	case s.isConfirmed(in.Tick):
		// Every member's input for a confirmed tick is final, so this is a redundant copy a peer repeats with its newer inputs. History before the confirmed tick may be pruned already, where confirmInput could no longer tell it from a misprediction.
		return false, 0
	}
	return s.confirmInput(in)
}

// confirmInput stores in as confirmed and reports whether a tick already simulated used a different input for its peer, or none.
func (s *RollbackSession) confirmInput(in InputFrame) (mispredicted bool, tick uint32) {
	// Ignore duplicate already-confirmed inputs.
	if existing, ok := s.confirmedInputs.get(in.Tick, in.Peer); ok && existing.sameInput(in) {
		return false, 0
	}
	s.storeConfirmed(in)

	if tickAtOrAfter(in.Tick, s.currentTick) {
		return false, 0
	}
	used, ok := s.usedInputs.get(in.Tick, in.Peer)
	if !ok || !used.sameInput(in) {
		s.stats.Mispredictions++
		return true, in.Tick
	}
	return false, 0
}

// applyChange applies a membership change, the host's own or one it announced, and reports the earliest tick already simulated that it changes.
func (s *RollbackSession) applyChange(c memberChange) (mispredicted bool, tick uint32) {
	mark := func(mis bool, t uint32) {
		if mis && tickBefore(t, s.currentTick) && (!mispredicted || tickBefore(t, tick)) {
			mispredicted, tick = true, t
		}
	}
	switch c.kind {
	case memberJoin:
		if s.member(c.peer) != nil {
			return false, 0
		}
		s.addMember(c.peer, c.tick)
		s.preconfirm(*s.member(c.peer))
		mark(true, c.tick)
		for _, in := range s.takeStrays(c.peer) {
			if s.accepts(in) && tickDelta(in.Tick, s.currentTick) <= maxRollbackLeadTicks {
				mark(s.confirmInput(in))
			}
		}
		// Local inputs sent before this peer was known never reached it.
		own := s.confirmedInputs.collectPeerFrom(s.localID, c.tick)
		slices.SortFunc(own, func(a, b InputFrame) int { return tickCompare(a.Tick, b.Tick) })
		if c.peer != s.localID {
			s.sendInputs(c.peer, own)
		}
	case memberLeave:
		mm := s.member(c.peer)
		if mm == nil || mm.hasLeave || tickBefore(c.tick, mm.from) {
			return false, 0
		}
		mm.until = c.tick
		mm.hasLeave = true
		delete(s.timeSync, c.peer)
		s.confirmedInputs.deletePeerFrom(c.peer, c.tick)
		mark(true, c.tick)
		// The host's view of the leaving peer's inputs is final. Ticks this peer has confirmed already hold the same inputs.
		for _, in := range c.inputs {
			if tickAtOrAfter(in.Tick, mm.from) && !s.isConfirmed(in.Tick) {
				mark(s.confirmInput(in))
			}
		}
	}
	return mispredicted, tick
}

// join loads the host's join state and starts taking part at its tick.
func (s *RollbackSession) join(blob []byte) {
	js, ok := decodeJoinState(blob)
	if !ok || !s.acceptJoinState(js) || s.sim.Load(js.state) != nil {
		return
	}
	s.members = js.members
	s.joined = true
	s.start = js.tick
	s.currentTick = js.tick
	s.hasConfirmed = false
	s.confirmedTick = 0
	if js.tick > 0 {
		s.hasConfirmed = true
		s.confirmedTick = js.tick - 1
	} else {
		for _, mm := range js.members {
			if tickBefore(mm.from, js.tick) {
				s.hasConfirmed = true
				s.confirmedTick = js.tick - 1
				break
			}
		}
	}
	s.confirmedInputs.clear()
	s.usedInputs.clear()
	s.snapshots.clear()
	clear(s.timeSync)
	s.localHistory = s.localHistory[:0]
	s.hasPrunedSum = false
	for _, mm := range s.members {
		s.preconfirm(mm)
	}
	// The inputs of members already leaving come from the host's declaration, which the changes announcing their leave carried before this peer joined.
	for _, in := range js.inputs {
		s.storeConfirmed(in)
	}
	for _, mm := range s.members {
		for _, in := range s.takeStrays(mm.id) {
			if s.accepts(in) && tickDelta(in.Tick, s.currentTick) <= maxRollbackLeadTicks {
				s.confirmInput(in)
			}
		}
	}
}

// sendDueJoinStates sends each pending join its state once every tick before its join tick is confirmed, so the state is final. A state grown past MaxJoinStateSize turns the join into a leave.
func (s *RollbackSession) sendDueJoinStates() error {
	if len(s.pending) == 0 {
		return nil
	}
	for _, p := range s.takePending(func(p pendingJoin) bool { return tickAtOrAfter(s.nextToConfirm(), p.tick) }) {
		if mm := s.member(p.peer); mm == nil || (mm.hasLeave && tickAtOrBefore(mm.until, p.tick)) {
			continue
		}
		state, ok := s.snapshots.get(p.tick)
		if p.tick == s.currentTick {
			state, ok = s.sim.Save(), true
		}
		var js joinState
		if ok {
			js, ok = s.joinStateFor(p, state, func(id PeerID, t uint32) (InputFrame, bool) {
				return s.confirmedInputs.get(t, id)
			})
		}
		if !ok {
			if err := s.dropJoin(p); err != nil {
				return err
			}
			continue
		}
		s.sendJoinState(p.peer, js)
	}
	return nil
}

func (s *RollbackSession) predictInput(peer PeerID, tick uint32) InputFrame {
	// Repeat the most recent confirmed input for peer strictly before tick.
	if best, ok := s.confirmedInputs.latestBefore(peer, tick); ok {
		best.Tick = tick
		best.Peer = peer
		return best
	}
	return InputFrame{Tick: tick, Peer: peer}
}

func (s *RollbackSession) buildTickInputs(tick uint32, countPredictions bool) []InputFrame {
	usedSlot := s.usedInputs.resetSlot(tick)
	confirmed := s.confirmedInputs.tickFrames(tick)
	for _, mm := range s.members {
		if !mm.activeAt(tick) {
			continue
		}
		in, ok := findFrame(confirmed, mm.id)
		if !ok {
			in = s.predictInput(mm.id, tick)
			if countPredictions {
				s.stats.Predictions++
			}
		}
		usedSlot.frames = append(usedSlot.frames, in)
	}
	s.stepScratch = append(s.stepScratch[:0], usedSlot.frames...)
	return s.stepScratch
}

func (s *RollbackSession) rollbackTo(targetTick uint32) error {
	depth := tickDelta(s.currentTick, targetTick)
	if depth <= 0 {
		return nil
	}
	if int(depth) > s.maxRollback {
		return ErrRollbackWindowExceeded
	}
	snap, ok := s.snapshots.get(targetTick)
	if !ok {
		return ErrRollbackWindowExceeded
	}
	if err := s.sim.Load(snap); err != nil {
		return err
	}

	s.stats.Rollbacks++
	if int(depth) > s.stats.MaxRollbackDepth {
		s.stats.MaxRollbackDepth = int(depth)
	}

	for t := targetTick; tickBefore(t, s.currentTick); t++ {
		if t != targetTick {
			s.snapshots.put(t, s.sim.Save())
		}
		inputs := s.buildTickInputs(t, false)
		s.sim.Step(inputs)
		s.computedChecksums.set(t, s.sim.Checksum())
		s.stats.ResimulatedFrames++
	}
	return nil
}

func (s *RollbackSession) advanceConfirmedAndChecksums() {
	for {
		t := s.nextToConfirm()
		if !tickBefore(t, s.currentTick) {
			break
		}
		frames := s.confirmedInputs.tickFrames(t)
		allPresent := true
		for _, mm := range s.members {
			if !mm.activeAt(t) {
				continue
			}
			if _, ok := findFrame(frames, mm.id); !ok {
				allPresent = false
				break
			}
		}
		if !allPresent {
			break
		}
		s.confirmedTick = t
		s.hasConfirmed = true

		if s.checksumInterval > 0 && (t+1)%s.checksumInterval == 0 {
			if !s.computedChecksums.isSent(t) {
				s.computedChecksums.markSent(t)
				sum, _ := s.computedChecksums.get(t)
				var msg [17]byte
				putChecksumMsg(msg[:], t, s.localID, sum)
				for _, mm := range s.members {
					if mm.id != s.localID && mm.activeAt(t) {
						_ = s.send(mm.id, msg[:])
					}
				}
			}
			s.checkDesyncAt(t)
		}
	}
}

// recordRemoteChecksum keeps a member's checksum for a checksum tick, one advanceConfirmedAndChecksums sends for, from the checksum floor to maxRollbackLeadTicks ahead, so a member cannot grow the map with checksums for ticks this peer will never compute or has already pruned, nor report a desync for every tick.
func (s *RollbackSession) recordRemoteChecksum(tick uint32, peer PeerID, sum uint64) {
	if s.checksumInterval == 0 || (tick+1)%s.checksumInterval != 0 {
		return
	}
	if peer == s.localID || s.member(peer) == nil || tickBefore(tick, s.checksumFloor()) || tickDelta(tick, s.currentTick) > maxRollbackLeadTicks {
		return
	}
	m := s.remoteChecksums[tick]
	if m == nil {
		m = make(map[PeerID]uint64)
		s.remoteChecksums[tick] = m
	}
	m[peer] = sum
	if s.isConfirmed(tick) {
		s.checkDesyncAt(tick)
	}
}

func (s *RollbackSession) checkDesyncAt(tick uint32) {
	if !s.isConfirmed(tick) || len(s.remoteChecksums) == 0 {
		return
	}
	remotes := s.remoteChecksums[tick]
	if len(remotes) == 0 {
		return
	}
	localSum, ok := s.computedChecksums.get(tick)
	if !ok {
		return
	}
	for peer, remoteSum := range remotes {
		if remoteSum == localSum {
			continue
		}
		key := desyncKey{tick: tick, remote: peer}
		if _, already := s.reportedDesync[key]; already {
			continue
		}
		s.reportedDesync[key] = struct{}{}
		ev := DesyncEvent{
			Tick:           tick,
			LocalPeer:      s.localID,
			RemotePeer:     peer,
			LocalChecksum:  localSum,
			RemoteChecksum: remoteSum,
		}
		s.desyncs = appendDesync(s.desyncs, ev)
		s.stats.Desyncs++
		if s.onDesync != nil {
			s.onDesync(ev)
		}
	}
}

func (s *RollbackSession) pruneHistory() {
	// Do not prune while nothing is confirmed, so a peer whose first input
	// arrives more than MaxRollback+2 ticks late can still confirm and advance.
	if !s.hasConfirmed {
		return
	}
	// Retain snapshots and inputs needed for up to maxRollback ticks and
	// at least one confirmed tick behind confirmedTick for prediction lookup.
	rbKeep := int64(s.maxRollback) + 2
	if int64(tickDelta(s.currentTick, s.start)) <= rbKeep {
		return
	}
	floor := s.currentTick - uint32(rbKeep)
	confirmFloor := s.confirmedTick - 1
	if tickBefore(confirmFloor, floor) {
		floor = confirmFloor
	}
	if tickAtOrBefore(floor, s.start) {
		return
	}
	s.snapshots.pruneBefore(floor)
	s.usedInputs.pruneBefore(floor)
	// Keep extra ticks of confirmedInputs so predictInput always has a prior sample.
	if tickDelta(floor, s.start) > 2 {
		s.confirmedInputs.pruneBefore(floor - 2)
	}
	// Keep checksums for a wider window for delayed verification, without dropping unconfirmed ticks. Each map is pruned by its own ticks: a remote checksum may name a tick this peer never computed one for.
	if sumFloor := s.checksumFloor(); tickAfter(sumFloor, s.start) {
		s.computedChecksums.pruneBefore(sumFloor)
		if !s.hasPrunedSum || tickAfter(sumFloor, s.lastPrunedSum) {
			s.hasPrunedSum = true
			s.lastPrunedSum = sumFloor
			if len(s.remoteChecksums) > 0 {
				for t := range s.remoteChecksums {
					if tickBefore(t, sumFloor) {
						delete(s.remoteChecksums, t)
					}
				}
			}
			if len(s.reportedDesync) > 0 {
				for k := range s.reportedDesync {
					if tickBefore(k.tick, sumFloor) {
						delete(s.reportedDesync, k)
					}
				}
			}
		}
	}
}

// rollbackChecksumHistory is how many ticks of checksums a rollback session keeps for delayed verification, beyond the ticks it keeps for rollback and confirmation.
const rollbackChecksumHistory = 256

// checksumFloor returns the oldest tick whose checksums the session keeps: rollbackChecksumHistory ticks back, or further back while the ticks there are kept for rollback or still wait for confirmation, and never before the session's start.
func (s *RollbackSession) checksumFloor() uint32 {
	if !s.hasConfirmed || tickDelta(s.currentTick, s.start) <= rollbackChecksumHistory {
		return s.start
	}
	floor := s.currentTick - rollbackChecksumHistory
	if int64(tickDelta(s.currentTick, s.start)) <= int64(s.maxRollback)+2 {
		return s.start
	}
	floor = tickMin(floor, s.currentTick-uint32(s.maxRollback)-2)
	floor = tickMin(floor, s.confirmedTick-1)
	return tickMax(floor, s.start)
}
