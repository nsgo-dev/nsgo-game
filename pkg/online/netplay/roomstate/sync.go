package roomstate

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

const (
	msgFull          byte = 1
	msgDelta         byte = 2
	msgAck           byte = 3
	msgResync        byte = 4
	msgFullPart      byte = 5
	msgAuthoritative byte = 6

	wireHeaderSize      = 1 + 4
	minSnapshotSize     = 256
	maxSnapshotParts    = 4096
	defaultHistoryCap   = 128
	maxRetiredEpochs    = 16
	epochRecoveryCount  = 32
	fullPartMetaReserve = wireHeaderSize + 8 + 4*binary.MaxVarintLen32
)

type headerStatus uint8

const (
	headerNotRoomState headerStatus = iota
	headerOtherVersion
	headerCurrent
)

func appendHeader(dst []byte, typ byte, epoch uint32) []byte {
	dst = append(dst, (ProtocolVersion<<4)|typ)
	return binary.LittleEndian.AppendUint32(dst, epoch)
}

func readHeader(b []byte) (typ byte, version int, epoch uint32, body []byte, status headerStatus) {
	if len(b) == 0 {
		return 0, 0, 0, nil, headerNotRoomState
	}
	typ, version = b[0]&0x0f, int(b[0]>>4)
	if typ < msgFull || typ > msgFullPart {
		return 0, 0, 0, nil, headerNotRoomState
	}
	if version != ProtocolVersion {
		return typ, version, 0, nil, headerOtherVersion
	}
	if len(b) < wireHeaderSize {
		return 0, 0, 0, nil, headerNotRoomState
	}
	return typ, version, binary.LittleEndian.Uint32(b[1:wireHeaderSize]), b[wireHeaderSize:], headerCurrent
}

func versionMismatchErr(peer netplay.PeerID, got int) error {
	return fmt.Errorf("%w: peer %d speaks roomstate protocol version %d, this build speaks version %d", ErrProtocolVersion, peer, got, ProtocolVersion)
}

func tickAfter(a, b uint32) bool {
	return int32(a-b) > 0
}

// SyncStats reports cumulative bandwidth and packet counters for a Server.
type SyncStats struct {
	BytesSent          uint64
	PacketsSent        uint64
	SnapshotsSent      uint64
	FullSnapshotsSent  uint64
	DeltaSnapshotsSent uint64
}

type peerSyncState struct {
	ackedTick   uint32
	ackedViewer Viewer
	hasAck      bool
	sentViewers map[uint32]Viewer
	err         error
}

// Server owns an authoritative generated room state Document and synchronizes view-filtered full snapshots and automatic binary deltas to connected peers over a netplay.Transport.
//
// Server reuses the replication epoch, per-peer acknowledgement, resync, and split-snapshot scheme of netplay.ServerWorld. A Server is not safe for concurrent use.
type Server[T Document] struct {
	transport netplay.Transport
	state     T
	epoch     uint32
	channel   netplay.Channel
	maxSize   int

	historyCap   int
	historyOrder []uint32
	history      map[uint32]Document
	lastDocVer   uint64
	lastDoc      Document

	viewers map[netplay.PeerID]Viewer
	peers   map[netplay.PeerID]*peerSyncState
	stats   SyncStats
}

// NewServer creates a room state server replicating state over transport with a random epoch.
// Pass nil transport only when using Snapshot offline (for example, to serialize a snapshot without sending).
func NewServer[T Document](transport netplay.Transport, state T) *Server[T] {
	return &Server[T]{
		transport:  transport,
		state:      state,
		epoch:      rand.Uint32(),
		channel:    netplay.ChannelUnreliable,
		maxSize:    DefaultMaxSnapshotSize,
		historyCap: defaultHistoryCap,
		history:    make(map[uint32]Document),
		viewers:    make(map[netplay.PeerID]Viewer),
		peers:      make(map[netplay.PeerID]*peerSyncState),
	}
}

// State returns the authoritative room state owned by the server.
func (s *Server[T]) State() T { return s.state }

// Epoch returns the current replication epoch carried by every server packet.
func (s *Server[T]) Epoch() uint32 { return s.epoch }

// SetEpoch switches the replication epoch, clearing snapshot history and peer acknowledgements so every peer resynchronizes from a full snapshot on the next Sync. Setting the current epoch does nothing.
func (s *Server[T]) SetEpoch(epoch uint32) {
	if epoch == s.epoch {
		return
	}
	s.epoch = epoch
	s.historyOrder = nil
	s.history = make(map[uint32]Document)
	s.lastDoc = nil
	s.lastDocVer = 0
	for _, ps := range s.peers {
		ps.ackedTick, ps.ackedViewer, ps.hasAck = 0, Viewer{}, false
		ps.sentViewers = nil
	}
}

// SetChannel chooses the netplay.Channel Sync sends snapshots and deltas on. Defaults to netplay.ChannelUnreliable.
func (s *Server[T]) SetChannel(ch netplay.Channel) {
	s.channel = ch
}

// SetMaxSnapshotSize sets the largest payload Sync passes to Transport.Send. Full snapshots larger than n are split into parts and reassembled on Client; deltas larger than n fall back to a split full snapshot. Zero restores DefaultMaxSnapshotSize, and values below 256 are raised to 256.
func (s *Server[T]) SetMaxSnapshotSize(n int) {
	if n == 0 {
		n = DefaultMaxSnapshotSize
	}
	s.maxSize = max(n, minSnapshotSize)
}

// SetHistoryCap sets how many baseline snapshots Server retains for delta computation (minimum 1; 0 restores 128).
func (s *Server[T]) SetHistoryCap(n int) {
	if n <= 0 {
		n = defaultHistoryCap
	}
	s.historyCap = n
	s.trimHistory()
}

// SetViewer assigns peer's owner ID and team for per-player view filtering. Changing a peer's viewer causes the next Sync to emit explicit removals for fields that left view and values for fields that entered view.
func (s *Server[T]) SetViewer(peer netplay.PeerID, viewer Viewer) {
	s.viewers[peer] = viewer
}

// Viewer returns the viewer context currently assigned to peer (zero Viewer if unset).
func (s *Server[T]) Viewer(peer netplay.PeerID) Viewer {
	return s.viewers[peer]
}

// PeerErr returns why the last roomstate control packet from peer was rejected (such as ErrProtocolVersion), or nil.
func (s *Server[T]) PeerErr(peer netplay.PeerID) error {
	if ps := s.peers[peer]; ps != nil {
		return ps.err
	}
	return nil
}

// Stats returns cumulative replication packet and byte statistics.
func (s *Server[T]) Stats() SyncStats { return s.stats }

// Snapshot encodes a complete full-state packet filtered for viewer at tick, suitable for returning from gameserver.Rooms.Snapshot for late joiners. It also retains tick in the server's baseline history so RecordSnapshot can immediately transition the joining peer to deltas. A tick's state is captured the first time Snapshot or Sync records it: if tick is already in the history, Snapshot encodes that recorded state rather than the live one, so every packet for one tick describes the same baseline, and mutations made since then ship with the next tick.
func (s *Server[T]) Snapshot(tick uint32, viewer Viewer) []byte {
	return s.encodeFullPacket(s.recordHistory(tick), tick, viewer)
}

// AuthoritativeSnapshot encodes the complete live room state (including
// ViewAll, ViewOwner, ViewTeam, and ViewServer fields) without caching into the
// tick baseline history, suitable for HostMigrator checkpoints and
// Server.RestoreSnapshot.
func (s *Server[T]) AuthoritativeSnapshot() ([]byte, error) {
	if s == nil || isNilDocument(s.state) {
		return nil, ErrMalformedPacket
	}
	body, err := encodeAuthoritativeDocument(s.state)
	if err != nil {
		return nil, err
	}
	buf := make([]byte, 0, wireHeaderSize+8+len(body))
	buf = appendHeader(buf, msgAuthoritative, 0)
	buf = binary.LittleEndian.AppendUint64(buf, s.state.SchemaHash())
	buf = append(buf, body...)
	return buf, nil
}

// RestoreSnapshot validates and applies either an AuthoritativeSnapshot (which
// preserves ViewAll, ViewOwner, ViewTeam, and ViewServer fields) or a full
// wire Snapshot packet onto s.State(), clears baseline history and per-peer
// acknowledgements, and switches the server to newEpoch so surviving clients
// resynchronize cleanly after a host migration.
func (s *Server[T]) RestoreSnapshot(payload []byte, newEpoch uint32) error {
	if s == nil || isNilDocument(s.state) {
		return ErrMalformedPacket
	}
	typ, version, _, body, status := readRestoreHeader(payload)
	switch status {
	case headerOtherVersion:
		return versionMismatchErr(0, version)
	case headerNotRoomState:
		return ErrMalformedPacket
	}
	if len(body) < 8 {
		return ErrUnexpectedEOF
	}
	hash := binary.LittleEndian.Uint64(body[:8])
	if hash != s.state.SchemaHash() {
		return fmt.Errorf("%w: got 0x%016x, want 0x%016x", ErrSchemaMismatch, hash, s.state.SchemaHash())
	}

	switch typ {
	case msgAuthoritative:
		stateBytes := body[8:]
		// Validate atomically into an empty clone before mutating live server state.
		target := s.state.CloneDocument()
		target.ResetDocument(false)
		if err := decodeAuthoritativeDocument(stateBytes, target); err != nil {
			return err
		}
		s.state.ResetDocument(false)
		if err := decodeAuthoritativeDocument(stateBytes, s.state); err != nil {
			return err
		}
	case msgFull:
		rawTick, n, err := ReadUvarint(body[8:])
		if err != nil || rawTick > math.MaxUint32 {
			if err == nil {
				err = ErrMalformedPacket
			}
			return err
		}
		stateBytes := body[8+n:]
		// Validate atomically into an empty clone before mutating live server state.
		target := s.state.CloneDocument()
		target.ResetDocument(false)
		if _, err := target.ApplyFull(stateBytes); err != nil {
			return err
		}
		s.state.ResetDocument(false)
		if _, err := s.state.ApplyFull(stateBytes); err != nil {
			return err
		}
	default:
		return ErrMalformedPacket
	}

	s.epoch = newEpoch
	s.historyOrder = nil
	s.history = make(map[uint32]Document)
	s.lastDoc = nil
	s.lastDocVer = 0
	for _, ps := range s.peers {
		ps.ackedTick, ps.ackedViewer, ps.hasAck = 0, Viewer{}, false
		ps.sentViewers = nil
	}
	return nil
}

func readRestoreHeader(b []byte) (typ byte, version int, epoch uint32, body []byte, status headerStatus) {
	if len(b) == 0 {
		return 0, 0, 0, nil, headerNotRoomState
	}
	typ, version = b[0]&0x0f, int(b[0]>>4)
	if typ != msgFull && typ != msgAuthoritative {
		return 0, 0, 0, nil, headerNotRoomState
	}
	if version != ProtocolVersion {
		return typ, version, 0, nil, headerOtherVersion
	}
	if len(b) < wireHeaderSize {
		return 0, 0, 0, nil, headerNotRoomState
	}
	return typ, version, binary.LittleEndian.Uint32(b[1:wireHeaderSize]), b[wireHeaderSize:], headerCurrent
}

// RecordSnapshot records that peer already received Snapshot(tick, viewer) out of band (for example via gameserver.Rooms.Snapshot), so once peer acknowledges tick the server sends only deltas from that baseline.
func (s *Server[T]) RecordSnapshot(peer netplay.PeerID, tick uint32, viewer Viewer) {
	ps := s.peerState(peer)
	if ps.sentViewers == nil {
		ps.sentViewers = make(map[uint32]Viewer)
	}
	ps.sentViewers[tick] = viewer
}

func (s *Server[T]) peerState(peer netplay.PeerID) *peerSyncState {
	ps := s.peers[peer]
	if ps == nil {
		ps = &peerSyncState{}
		s.peers[peer] = ps
	}
	return ps
}

func (s *Server[T]) currentDocClone() Document {
	ver := s.state.DirtyVersion()
	if s.lastDoc != nil && s.lastDocVer == ver {
		return s.lastDoc
	}
	s.lastDoc = s.state.CloneDocument()
	s.lastDocVer = ver
	return s.lastDoc
}

// recordHistory returns the baseline recorded for tick, capturing the live state first if tick has none. A recorded baseline is never replaced: peers may already hold a packet built from it, and acknowledging that tick must establish the state they actually received.
func (s *Server[T]) recordHistory(tick uint32) Document {
	if doc, exists := s.history[tick]; exists {
		return doc
	}
	doc := s.currentDocClone()
	s.historyOrder = append(s.historyOrder, tick)
	s.history[tick] = doc
	s.trimHistory()
	return doc
}

func (s *Server[T]) trimHistory() {
	for len(s.historyOrder) > s.historyCap {
		oldest := s.historyOrder[0]
		s.historyOrder = s.historyOrder[1:]
		delete(s.history, oldest)
		for _, ps := range s.peers {
			delete(ps.sentViewers, oldest)
		}
	}
}

func (s *Server[T]) encodeFullPacket(doc Document, tick uint32, viewer Viewer) []byte {
	body := doc.AppendFull(nil, viewer)
	buf := make([]byte, 0, wireHeaderSize+8+binary.MaxVarintLen32+len(body))
	buf = appendHeader(buf, msgFull, s.epoch)
	buf = binary.LittleEndian.AppendUint64(buf, s.state.SchemaHash())
	buf = binary.AppendUvarint(buf, uint64(tick))
	buf = append(buf, body...)
	return buf
}

func (s *Server[T]) encodeFullPayloads(doc Document, tick uint32, viewer Viewer) ([][]byte, error) {
	body := doc.AppendFull(nil, viewer)
	single := make([]byte, 0, wireHeaderSize+8+binary.MaxVarintLen32+len(body))
	single = appendHeader(single, msgFull, s.epoch)
	single = binary.LittleEndian.AppendUint64(single, s.state.SchemaHash())
	single = binary.AppendUvarint(single, uint64(tick))
	single = append(single, body...)
	if len(single) <= s.maxSize {
		return [][]byte{single}, nil
	}

	chunkBudget := s.maxSize - fullPartMetaReserve
	if chunkBudget < 1 {
		chunkBudget = 1
	}
	partCount := (len(body) + chunkBudget - 1) / chunkBudget
	if partCount == 0 {
		partCount = 1
	}
	if partCount > maxSnapshotParts {
		return nil, fmt.Errorf("%w: full snapshot requires %d parts (max %d)", ErrCollectionTooLarge, partCount, maxSnapshotParts)
	}
	parts := make([][]byte, 0, partCount)
	hash := s.state.SchemaHash()
	for idx := 0; idx < partCount; idx++ {
		start := idx * chunkBudget
		end := min(start+chunkBudget, len(body))
		chunk := body[start:end]
		p := make([]byte, 0, fullPartMetaReserve+len(chunk))
		p = appendHeader(p, msgFullPart, s.epoch)
		p = binary.LittleEndian.AppendUint64(p, hash)
		p = binary.AppendUvarint(p, uint64(tick))
		p = binary.AppendUvarint(p, uint64(idx))
		p = binary.AppendUvarint(p, uint64(partCount))
		p = binary.AppendUvarint(p, uint64(len(chunk)))
		p = append(p, chunk...)
		parts = append(parts, p)
	}
	return parts, nil
}

func (s *Server[T]) encodeDeltaPacket(doc Document, tick, baselineTick uint32, base Document, baseViewer, curViewer Viewer) ([]byte, bool) {
	deltaBody, changed := doc.AppendDelta(nil, base, baseViewer, curViewer)
	if !changed {
		return nil, false
	}
	buf := make([]byte, 0, wireHeaderSize+8+2*binary.MaxVarintLen32+len(deltaBody))
	buf = appendHeader(buf, msgDelta, s.epoch)
	buf = binary.LittleEndian.AppendUint64(buf, s.state.SchemaHash())
	buf = binary.AppendUvarint(buf, uint64(tick))
	buf = binary.AppendUvarint(buf, uint64(baselineTick))
	buf = append(buf, deltaBody...)
	return buf, true
}

func (s *Server[T]) drainControl() {
	for {
		pkt, ok := s.transport.Recv()
		if !ok {
			break
		}
		typ, version, epoch, body, status := readHeader(pkt.Payload)
		switch status {
		case headerNotRoomState:
			continue
		case headerOtherVersion:
			if typ == msgAck || typ == msgResync {
				s.peerState(pkt.From).err = versionMismatchErr(pkt.From, version)
			}
			continue
		}
		switch typ {
		case msgAck:
			if epoch != s.epoch {
				continue
			}
			rawTick, n, err := ReadUvarint(body)
			if err != nil || n != len(body) || rawTick > math.MaxUint32 {
				continue
			}
			ackTick := uint32(rawTick)
			if _, exists := s.history[ackTick]; !exists {
				continue
			}
			ps := s.peerState(pkt.From)
			ps.err = nil
			sentViewer, wasSent := ps.sentViewers[ackTick]
			if !wasSent {
				continue
			}
			if !ps.hasAck || tickAfter(ackTick, ps.ackedTick) {
				ps.ackedTick = ackTick
				ps.ackedViewer = sentViewer
				ps.hasAck = true
				for t := range ps.sentViewers {
					if tickAfter(ackTick, t) {
						delete(ps.sentViewers, t)
					}
				}
			}
		case msgResync:
			if epoch != s.epoch || len(body) != 0 {
				continue
			}
			ps := s.peerState(pkt.From)
			ps.err = nil
			ps.hasAck = false
			ps.ackedTick = 0
			ps.ackedViewer = Viewer{}
			ps.sentViewers = nil
		}
	}
}

// Sync processes disconnected peers, drains incoming acknowledgements and resync requests, and transmits to each connected peer either a view-filtered binary delta of fields changed since its acknowledged baseline or a full snapshot when the peer is new or resynchronizing. When no visible field changed for an acknowledged peer, Sync sends nothing to that peer. Calling Sync again with a tick it or Snapshot already recorded resends that tick's recorded state, so mutations made since then ship with the next tick.
func (s *Server[T]) Sync(tick uint32) error {
	if s.transport == nil {
		return nil
	}
	connected := s.transport.Peers()
	connSet := make(map[netplay.PeerID]struct{}, len(connected))
	for _, p := range connected {
		connSet[p] = struct{}{}
	}
	for p := range s.peers {
		if _, ok := connSet[p]; !ok {
			delete(s.peers, p)
		}
	}

	s.drainControl()

	for p := range s.peers {
		if _, ok := connSet[p]; !ok {
			delete(s.peers, p)
		}
	}

	if len(connected) == 0 {
		return nil
	}

	// A tick already recorded by Snapshot or an earlier Sync keeps the state it was recorded with; otherwise the live state is encoded and captured once something is sent.
	var cur Document = s.state
	if doc, ok := s.history[tick]; ok {
		cur = doc
	}
	var firstErr error
	recordedTick := false
	ensureRecorded := func() {
		if !recordedTick {
			s.recordHistory(tick)
			recordedTick = true
		}
	}

	for _, peerID := range connected {
		ps := s.peerState(peerID)
		curViewer := s.viewers[peerID]

		var payloads [][]byte
		isDelta := false

		if ps.hasAck && tickAfter(tick, ps.ackedTick) {
			if base, ok := s.history[ps.ackedTick]; ok {
				deltaPkt, changed := s.encodeDeltaPacket(cur, tick, ps.ackedTick, base, ps.ackedViewer, curViewer)
				if !changed {
					continue
				}
				if len(deltaPkt) <= s.maxSize {
					payloads = [][]byte{deltaPkt}
					isDelta = true
				}
			}
		}

		if !isDelta {
			if ps.hasAck && !tickAfter(tick, ps.ackedTick) {
				// Peer already acknowledged this tick or a newer one; do not resend a full snapshot for an older tick.
				continue
			}
			var err error
			payloads, err = s.encodeFullPayloads(cur, tick, curViewer)
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
		}

		ensureRecorded()

		sent := true
		for _, payload := range payloads {
			if err := s.transport.Send(peerID, s.channel, payload); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				sent = false
				break
			}
			s.stats.BytesSent += uint64(len(payload))
			s.stats.PacketsSent++
		}
		if !sent {
			continue
		}
		if ps.sentViewers == nil {
			ps.sentViewers = make(map[uint32]Viewer)
		}
		ps.sentViewers[tick] = curViewer
		s.stats.SnapshotsSent++
		if isDelta {
			s.stats.DeltaSnapshotsSent++
		} else {
			s.stats.FullSnapshotsSent++
		}
	}
	return firstErr
}

type partAssembly struct {
	epoch      uint32
	tick       uint32
	parts      [][]byte
	received   int
	totalBytes int
}

// Client receives view-filtered full snapshots and binary deltas from a Server, maintains a bounded baseline history for out-of-order delta rebasing and resync recovery, follows server epochs, and dispatches generated state change callbacks from Poll on the game loop in deterministic schema and key order.
type Client[T Document] struct {
	transport netplay.Transport
	serverID  netplay.PeerID
	state     T
	channel   netplay.Channel

	historyCap   int
	historyOrder []uint32
	history      map[uint32]Document
	hasLatest    bool
	latestTick   uint32

	epoch        uint32
	hasEpoch     bool
	epochRetired bool
	hostRebound  bool
	retired      []uint32
	strayEpoch   uint32
	strays       int

	lastResyncTick uint32
	hasResync      bool
	assembly       *partAssembly
	err            error
}

// NewClient creates a room state client bound to serverID via transport and populating state.
func NewClient[T Document](transport netplay.Transport, serverID netplay.PeerID, state T) *Client[T] {
	return &Client[T]{
		transport:  transport,
		serverID:   serverID,
		state:      state,
		channel:    netplay.ChannelUnreliable,
		historyCap: defaultHistoryCap,
		history:    make(map[uint32]Document),
	}
}

// SetChannel chooses the netplay.Channel Client sends ack and resync messages on. Defaults to netplay.ChannelUnreliable.
func (c *Client[T]) SetChannel(ch netplay.Channel) {
	c.channel = ch
}

// State returns the local replicated room state.
func (c *Client[T]) State() T { return c.state }

// LatestTick returns the highest authoritative tick applied so far.
func (c *Client[T]) LatestTick() (uint32, bool) { return c.latestTick, c.hasLatest }

// Epoch returns the server's replication epoch, or false before the first snapshot or after Reset.
func (c *Client[T]) Epoch() (uint32, bool) { return c.epoch, c.hasEpoch }

// ServerID returns the authoritative server PeerID this Client accepts packets from.
func (c *Client[T]) ServerID() netplay.PeerID { return c.serverID }

// Rebind updates the authoritative server PeerID and optionally replaces the
// underlying Transport (when transport is non-nil) during host migration,
// clearing in-progress split-snapshot assemblies and resync throttling while
// preserving the current room state until the new host's full snapshot arrives.
// When serverID changes, the next full snapshot from the new host resets prior
// tick baselines cleanly without retiring the new host's epoch.
func (c *Client[T]) Rebind(transport netplay.Transport, serverID netplay.PeerID) {
	if transport != nil {
		c.transport = transport
	}
	if serverID != c.serverID {
		c.hostRebound = true
	}
	c.serverID = serverID
	c.assembly = nil
	c.hasResync = false
	c.lastResyncTick = 0
}

// RetireEpoch marks epoch as retired so stale or replayed roomstate packets
// carrying that epoch are rejected immediately, even before the new host's
// first snapshot arrives.
func (c *Client[T]) RetireEpoch(epoch uint32) {
	if !slices.Contains(c.retired, epoch) {
		if len(c.retired) == maxRetiredEpochs {
			c.retired = slices.Delete(c.retired, 0, 1)
		}
		c.retired = append(c.retired, epoch)
	}
	if c.hasEpoch && c.epoch == epoch {
		c.epochRetired = true
		c.assembly = nil
	}
}

// Err returns the last protocol, schema, or decode error observed on an incoming packet, or nil. It clears when a valid snapshot or delta applies and on Reset.
func (c *Client[T]) Err() error { return c.err }

// Reset clears the client's replicated state (firing removal callbacks for any known fields), baseline history, epoch, and error.
func (c *Client[T]) Reset() {
	c.forget(true)
	c.epoch, c.hasEpoch, c.epochRetired, c.hostRebound = 0, false, false, false
	c.err = nil
}

func (c *Client[T]) forget(fireCallbacks bool) {
	c.historyOrder = nil
	c.history = make(map[uint32]Document)
	c.hasLatest, c.latestTick = false, 0
	c.hasResync, c.lastResyncTick = false, 0
	c.assembly = nil
	c.state.ResetDocument(fireCallbacks)
}

func (c *Client[T]) recordHistory(tick uint32, snap Document) {
	if _, exists := c.history[tick]; !exists {
		c.historyOrder = append(c.historyOrder, tick)
	}
	c.history[tick] = snap
	for len(c.historyOrder) > c.historyCap {
		oldest := c.historyOrder[0]
		c.historyOrder = c.historyOrder[1:]
		delete(c.history, oldest)
	}
}

func (c *Client[T]) acceptEpoch(epoch uint32) bool {
	if c.hasEpoch && epoch == c.epoch && !c.epochRetired {
		c.strays = 0
		return true
	}
	if c.strays > 0 && c.strayEpoch == epoch {
		c.strays++
	} else {
		c.strayEpoch, c.strays = epoch, 1
	}
	i := slices.Index(c.retired, epoch)
	if i < 0 {
		return true
	}
	if c.strays < epochRecoveryCount {
		return false
	}
	c.retired = slices.Delete(c.retired, i, i+1)
	return true
}

func (c *Client[T]) switchEpoch(epoch uint32) {
	if c.hasEpoch {
		if c.epoch != epoch && !slices.Contains(c.retired, c.epoch) {
			if len(c.retired) == maxRetiredEpochs {
				c.retired = slices.Delete(c.retired, 0, 1)
			}
			c.retired = append(c.retired, c.epoch)
		}
		c.forget(true)
	}
	c.epoch, c.hasEpoch, c.epochRetired, c.hostRebound = epoch, true, false, false
	c.strays = 0
}

func (c *Client[T]) sendAck(epoch, tick uint32) {
	if c.transport == nil {
		return
	}
	buf := make([]byte, 0, wireHeaderSize+binary.MaxVarintLen32)
	buf = appendHeader(buf, msgAck, epoch)
	buf = binary.AppendUvarint(buf, uint64(tick))
	_ = c.transport.Send(c.serverID, c.channel, buf)
}

func (c *Client[T]) sendResync(epoch, tick uint32) {
	if c.transport == nil {
		return
	}
	if c.hasResync && c.lastResyncTick == tick && c.hasEpoch && c.epoch == epoch {
		return
	}
	c.hasResync = true
	c.lastResyncTick = tick
	buf := appendHeader(make([]byte, 0, wireHeaderSize), msgResync, epoch)
	_ = c.transport.Send(c.serverID, c.channel, buf)
}

// ApplySnapshot validates and applies a full-state snapshot packet (such as bytes returned by Server.Snapshot or gameserver.Rooms.Snapshot) directly on the client, firing callbacks in deterministic order and acknowledging the tick when connected.
func (c *Client[T]) ApplySnapshot(payload []byte) error {
	typ, version, epoch, body, status := readHeader(payload)
	switch status {
	case headerOtherVersion:
		err := versionMismatchErr(c.serverID, version)
		c.err = err
		return err
	case headerNotRoomState:
		c.err = ErrMalformedPacket
		return ErrMalformedPacket
	}
	if typ != msgFull {
		c.err = ErrMalformedPacket
		return ErrMalformedPacket
	}
	return c.handleFull(epoch, body)
}

func (c *Client[T]) handleFull(epoch uint32, body []byte) error {
	if len(body) < 8 {
		c.err = ErrUnexpectedEOF
		return ErrUnexpectedEOF
	}
	hash := binary.LittleEndian.Uint64(body[:8])
	if hash != c.state.SchemaHash() {
		err := fmt.Errorf("%w: got 0x%016x, want 0x%016x", ErrSchemaMismatch, hash, c.state.SchemaHash())
		c.err = err
		return err
	}
	rawTick, n, err := ReadUvarint(body[8:])
	if err != nil || rawTick > math.MaxUint32 {
		if err == nil {
			err = ErrMalformedPacket
		}
		c.err = err
		return err
	}
	tick := uint32(rawTick)
	stateBytes := body[8+n:]
	return c.applyFullPayload(epoch, tick, stateBytes, false)
}

func (c *Client[T]) applyFullPayload(epoch, tick uint32, stateBytes []byte, epochAccepted bool) error {
	if !epochAccepted && !c.acceptEpoch(epoch) {
		return nil
	}
	sameEpoch := c.hasEpoch && epoch == c.epoch && !c.epochRetired && !c.hostRebound
	if sameEpoch && c.hasLatest && !tickAfter(tick, c.latestTick) {
		if tick == c.latestTick {
			c.sendAck(epoch, tick)
		}
		return nil
	}

	// Validate atomically into an empty clone before mutating client state or switching epoch.
	target := c.state.CloneDocument()
	target.ResetDocument(false)
	if _, err := target.ApplyFull(stateBytes); err != nil {
		c.err = err
		return err
	}

	if !sameEpoch {
		c.switchEpoch(epoch)
		c.assembly = nil
		c.hasResync = false
		c.latestTick = tick
		c.hasLatest = true
		c.err = nil
		c.recordHistory(tick, target)
		c.sendAck(epoch, tick)
		if _, err := c.state.ApplyFull(stateBytes); err != nil {
			c.err = err
			return err
		}
	} else {
		// Same epoch: diff target against current state so unchanged fields do not fire duplicate callbacks.
		rebased, changed := target.AppendLocalDelta(nil, c.state)
		c.assembly = nil
		c.hasResync = false
		c.latestTick = tick
		c.hasLatest = true
		c.err = nil
		c.recordHistory(tick, target)
		c.sendAck(epoch, tick)
		if changed {
			if _, err := c.state.ApplyDelta(rebased); err != nil {
				c.err = err
				return err
			}
		}
	}
	return nil
}

func (c *Client[T]) handleFullPart(epoch uint32, body []byte) {
	if len(body) < 8 {
		c.err = ErrUnexpectedEOF
		return
	}
	hash := binary.LittleEndian.Uint64(body[:8])
	if hash != c.state.SchemaHash() {
		c.err = fmt.Errorf("%w: got 0x%016x, want 0x%016x", ErrSchemaMismatch, hash, c.state.SchemaHash())
		return
	}
	off := 8
	rawTick, n, err := ReadUvarint(body[off:])
	if err != nil || rawTick > math.MaxUint32 {
		c.err = ErrMalformedPacket
		return
	}
	off += n
	rawIdx, n, err := ReadUvarint(body[off:])
	if err != nil {
		c.err = ErrMalformedPacket
		return
	}
	off += n
	rawCount, n, err := ReadUvarint(body[off:])
	if err != nil || rawCount == 0 || rawCount > maxSnapshotParts || rawIdx >= rawCount {
		c.err = ErrMalformedPacket
		return
	}
	off += n
	rawChunkLen, n, err := ReadUvarint(body[off:])
	if err != nil {
		c.err = ErrMalformedPacket
		return
	}
	off += n
	if rawChunkLen > uint64(len(body)-off) || off+int(rawChunkLen) != len(body) {
		c.err = ErrMalformedPacket
		return
	}
	chunk := body[off:]
	tick := uint32(rawTick)
	partIdx := int(rawIdx)
	partCount := int(rawCount)

	// If already assembling this exact (epoch, tick), do not double-count retired epoch recovery
	// and refuse mismatched part counts for the same snapshot.
	sameAssembly := c.assembly != nil && c.assembly.epoch == epoch && c.assembly.tick == tick
	if !sameAssembly {
		if !c.acceptEpoch(epoch) {
			return
		}
		if c.hasEpoch && epoch == c.epoch && !c.epochRetired && !c.hostRebound && c.hasLatest && !tickAfter(tick, c.latestTick) {
			return
		}
		// Never let a delayed older tick clobber an in-progress assembly for a newer tick in the same epoch.
		if c.assembly != nil && c.assembly.epoch == epoch && tickAfter(c.assembly.tick, tick) {
			return
		}
		c.assembly = &partAssembly{
			epoch: epoch,
			tick:  tick,
			parts: make([][]byte, partCount),
		}
	} else if len(c.assembly.parts) != partCount {
		c.err = ErrMalformedPacket
		return
	}
	if c.assembly.parts[partIdx] == nil {
		if c.assembly.totalBytes+len(chunk) > DefaultMaxFullSnapshotBytes {
			c.assembly = nil
			c.err = ErrBytesTooLarge
			return
		}
		cp := make([]byte, len(chunk))
		copy(cp, chunk)
		c.assembly.parts[partIdx] = cp
		c.assembly.received++
		c.assembly.totalBytes += len(cp)
	}
	if c.assembly.received < partCount {
		return
	}
	assembled := make([]byte, 0, c.assembly.totalBytes)
	for _, p := range c.assembly.parts {
		assembled = append(assembled, p...)
	}
	c.assembly = nil
	_ = c.applyFullPayload(epoch, tick, assembled, true)
}

func (c *Client[T]) handleDelta(epoch uint32, body []byte) {
	if len(body) < 8 {
		c.err = ErrUnexpectedEOF
		return
	}
	hash := binary.LittleEndian.Uint64(body[:8])
	if hash != c.state.SchemaHash() {
		c.err = fmt.Errorf("%w: got 0x%016x, want 0x%016x", ErrSchemaMismatch, hash, c.state.SchemaHash())
		return
	}
	off := 8
	rawTick, n, err := ReadUvarint(body[off:])
	if err != nil || rawTick > math.MaxUint32 {
		c.err = ErrMalformedPacket
		return
	}
	off += n
	rawBase, n, err := ReadUvarint(body[off:])
	if err != nil || rawBase > math.MaxUint32 {
		c.err = ErrMalformedPacket
		return
	}
	off += n
	tick := uint32(rawTick)
	baseTick := uint32(rawBase)
	deltaBytes := body[off:]

	if !c.acceptEpoch(epoch) {
		return
	}
	if !c.hasEpoch || epoch != c.epoch || c.epochRetired || c.hostRebound || !c.hasLatest {
		c.sendResync(epoch, tick)
		return
	}
	if !tickAfter(tick, c.latestTick) {
		return
	}

	if baseTick == c.latestTick {
		target := c.state.CloneDocument()
		if _, err := target.ApplyDelta(deltaBytes); err != nil {
			c.err = err
			return
		}
		c.latestTick = tick
		c.hasResync = false
		c.err = nil
		c.recordHistory(tick, target)
		c.sendAck(epoch, tick)
		if _, err := c.state.ApplyDelta(deltaBytes); err != nil {
			c.err = err
		}
		return
	}

	baseDoc, ok := c.history[baseTick]
	if !ok {
		c.sendResync(epoch, tick)
		return
	}
	target := baseDoc.CloneDocument()
	if _, err := target.ApplyDelta(deltaBytes); err != nil {
		c.err = err
		return
	}
	rebased, changed := target.AppendLocalDelta(nil, c.state)
	c.latestTick = tick
	c.hasResync = false
	c.err = nil
	c.recordHistory(tick, target)
	c.sendAck(epoch, tick)
	if changed {
		if _, err := c.state.ApplyDelta(rebased); err != nil {
			c.err = err
		}
	}
}

// Poll drains all incoming packets from the client's transport, validates and applies full snapshots and binary deltas in arrival order, fires state change callbacks on the caller's goroutine in deterministic schema and key order, and transmits acknowledgements or resync requests to the server.
func (c *Client[T]) Poll() error {
	if c.transport == nil {
		return nil
	}
	for {
		pkt, ok := c.transport.Recv()
		if !ok {
			break
		}
		if pkt.From != c.serverID {
			continue
		}
		typ, version, epoch, body, status := readHeader(pkt.Payload)
		switch status {
		case headerNotRoomState:
			continue
		case headerOtherVersion:
			c.err = versionMismatchErr(pkt.From, version)
			continue
		}
		switch typ {
		case msgFull:
			_ = c.handleFull(epoch, body)
		case msgFullPart:
			c.handleFullPart(epoch, body)
		case msgDelta:
			c.handleDelta(epoch, body)
		}
	}
	return c.err
}
