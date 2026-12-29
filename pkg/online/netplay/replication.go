package netplay

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"time"
)

// EntityID uniquely identifies a replicated entity in a ServerWorld / ClientWorld.
type EntityID uint32

// ComponentState holds the replicated transform, velocity, flags, and custom
// properties of an entity.
type ComponentState struct {
	Kind     uint16
	X        float32
	Y        float32
	VX       float32
	VY       float32
	Rotation float32
	Flags    uint32
	Props    []byte
}

// Clone returns a deep copy of ComponentState (duplicating Props).
func (c ComponentState) Clone() ComponentState {
	if len(c.Props) > 0 {
		cp := make([]byte, len(c.Props))
		copy(cp, c.Props)
		c.Props = cp
	} else {
		c.Props = nil
	}
	return c
}

// EntityState pairs an EntityID with its owner and replicated ComponentState.
// Owner is 0 (PeerBroadcast) when owned by the server, or a client PeerID when client-owned.
type EntityState struct {
	ID    EntityID
	Owner PeerID
	ComponentState
}

// SpawnOption configures an entity created by ServerWorld.Spawn.
type SpawnOption func(*EntityState)

// Owner assigns initial client authority for an entity spawned with ServerWorld.Spawn.
// PeerID(0) (the default) leaves authority with the server.
func Owner(peer PeerID) SpawnOption {
	return func(e *EntityState) {
		e.Owner = peer
	}
}

// Clone returns a deep copy of EntityState.
func (e EntityState) Clone() EntityState {
	e.ComponentState = e.ComponentState.Clone()
	return e
}

// Replication wire format, version 4. Every message starts with one byte that holds the protocol version in its high four bits and the message type in its low four, followed by the server's replication epoch as 4 little-endian bytes. uv is an unsigned varint (encoding/binary):
//
//	header:       versionType(1) epoch(4)
//	full:         header tick(uv) lastInputSeq(uv) count(uv) entity...
//	delta:        header tick(uv) baselineTick(uv) lastInputSeq(uv) despawnCount(uv) id(uv)... updateCount(uv) entity...
//	ack:          header tick(uv)
//	resync:       header
//	part:         header tick(uv) index(uv) total(uv) lastInputSeq(uv) count(uv) entity...
//	owner_update: header ackedTick(uv) seq(uv) entity
//	entity:       id(uv) mask(2 LE) kind(uv) x(4) y(4) vx(4) vy(4) rotation(4) flags(uv) propsLen(uv) props owner(uv), each field present only when its mask bit is set
//
// Version 1 had no epoch and no version bits (bare type 1 to 5, reading as version 1); version 2 had a 1-byte mask without owner or owner updates; version 3 omitted per-peer lastInputSeq in snapshot headers. A peer of another version is refused, never misparsed (ErrReplicationVersion).
const (
	replMsgSnapshotFull  byte = 1
	replMsgSnapshotDelta byte = 2
	replMsgSnapshotAck   byte = 3
	// replMsgResync asks the server to send a full snapshot because the client
	// no longer holds the baseline a delta needs.
	replMsgResync byte = 4
	// replMsgSnapshotFullPart carries one part of a full snapshot too large for one packet: tick, part index, part count, then the entity count and entities of a full snapshot.
	replMsgSnapshotFullPart byte = 5
	// replMsgOwnerUpdate carries a client-owned entity's state from its owning peer to the server: client's latest acked tick, per-entity publish sequence, and encoded entity fields.
	replMsgOwnerUpdate byte = 6

	// replHeaderSize is the version and type byte plus the 4-byte epoch.
	replHeaderSize = 1 + 4
)

// ReplicationVersion is the version of the replication wire protocol that ServerWorld and ClientWorld speak. Version 2 added the replication epoch; version 3 widened the entity mask to 16 bits, added EntityState.Owner, and added client-to-server OwnerUpdate messages; version 4 added per-peer LastProcessedInputSeq echo to full, delta, and split-full snapshots for server-authoritative client-side prediction. Peers of other versions cannot exchange snapshots and are refused with ErrReplicationVersion.
const ReplicationVersion = 4

// ErrReplicationVersion reports a replication message from a peer that speaks another version of the replication wire protocol than ReplicationVersion, such as a client or server built with an older release of this package. ClientWorld.Err and ServerWorld.PeerErr return it wrapped, with both versions.
var ErrReplicationVersion = errors.New("net: unsupported replication protocol version")

// appendReplHeader appends the header every replication message starts with.
func appendReplHeader(dst []byte, typ byte, epoch uint32) []byte {
	dst = append(dst, ReplicationVersion<<4|typ)
	return binary.LittleEndian.AppendUint32(dst, epoch)
}

// replHeaderStatus says what readReplHeader made of a packet.
type replHeaderStatus uint8

const (
	// replNotReplication is a packet whose type is not a replication message, or one too short for a header.
	replNotReplication replHeaderStatus = iota
	// replOtherVersion is a replication message of another protocol version.
	replOtherVersion
	// replCurrent is a replication message of ReplicationVersion.
	replCurrent
)

// readReplHeader splits a packet into its message type, protocol version, epoch and body. Only the low nibbles 1 to 6 are replication messages; anything else is left alone, so a peer of another version is reported only for packets that are replication messages in its own version.
func readReplHeader(b []byte) (typ byte, version int, epoch uint32, body []byte, status replHeaderStatus) {
	if len(b) == 0 {
		return 0, 0, 0, nil, replNotReplication
	}
	typ, version = b[0]&0x0f, int(b[0]>>4)
	if typ < replMsgSnapshotFull || typ > replMsgOwnerUpdate {
		return 0, 0, 0, nil, replNotReplication
	}
	if version == 0 {
		version = 1
	}
	if version != ReplicationVersion {
		return typ, version, 0, nil, replOtherVersion
	}
	if len(b) < replHeaderSize {
		return 0, 0, 0, nil, replNotReplication
	}
	return typ, version, binary.LittleEndian.Uint32(b[1:replHeaderSize]), b[replHeaderSize:], replCurrent
}

// IsOwnerUpdatePacket reports whether payload is a client-to-server replication owner-update message, either raw or wrapped in a Router KindReplication envelope.
func IsOwnerUpdatePacket(payload []byte) bool {
	if typ, _, _, _, status := readReplHeader(payload); status == replCurrent && typ == replMsgOwnerUpdate {
		return true
	}
	if id, body, err := DecodeEnvelope(payload); err == nil && id == KindReplication {
		typ, _, _, _, status := readReplHeader(body)
		return status == replCurrent && typ == replMsgOwnerUpdate
	}
	return false
}

// replVersionError describes a message from peer in protocol version got.
func replVersionError(peer PeerID, got int) error {
	return fmt.Errorf("%w: peer %d speaks replication protocol version %d, this build speaks version %d", ErrReplicationVersion, peer, got, ReplicationVersion)
}

const (
	// DefaultMaxSnapshotSize is the largest snapshot payload a ServerWorld passes to Transport.Send unless SetMaxSnapshotSize changes it. It fits every transport in this package: UDP datagrams (65000 bytes), relay messages (MaxRelayPayload) and WebSocket frames.
	DefaultMaxSnapshotSize = 60000
	// minSnapshotSize is the smallest size SetMaxSnapshotSize accepts.
	minSnapshotSize = 256
	// snapshotPartHeader is the most bytes a part's header takes: the message header and five uvarints of at most 5 bytes each (tick, index, total, lastInputSeq, count).
	snapshotPartHeader = replHeaderSize + 5*binary.MaxVarintLen32
	// maxSnapshotParts bounds how many parts one full snapshot may be split into, on both ends.
	maxSnapshotParts = 4096
)

// tickDelta returns the signed serial-number distance a - b (RFC 1982).
// Positive when a comes after b, negative when a comes before b, zero when equal.
// Valid for ticks less than 2^31 apart (about 1.13 years at 60 Hz).
func tickDelta(a, b uint32) int32 {
	return int32(a - b)
}

// tickAfter reports whether tick a comes after tick b in serial-number order (RFC 1982). A uint32 tick counter wraps after 2^32 ticks, about 2.27 years at 60 Hz; compared as plain integers, every snapshot after the wrap would look older than the last one and be dropped (#546). Ticks more than 2^31 apart compare the wrong way, far beyond any history replication keeps.
func tickAfter(a, b uint32) bool {
	return int32(a-b) > 0
}

func tickBefore(a, b uint32) bool {
	return int32(a-b) < 0
}

func tickAtOrAfter(a, b uint32) bool {
	return int32(a-b) >= 0
}

func tickAtOrBefore(a, b uint32) bool {
	return int32(a-b) <= 0
}

func tickCompare(a, b uint32) int {
	d := int32(a - b)
	switch {
	case d < 0:
		return -1
	case d > 0:
		return 1
	default:
		return 0
	}
}

func tickMax(a, b uint32) uint32 {
	if tickAfter(a, b) {
		return a
	}
	return b
}

func tickMin(a, b uint32) uint32 {
	if tickBefore(a, b) {
		return a
	}
	return b
}

const (
	fieldKind     uint16 = 1 << 0
	fieldX        uint16 = 1 << 1
	fieldY        uint16 = 1 << 2
	fieldVX       uint16 = 1 << 3
	fieldVY       uint16 = 1 << 4
	fieldRotation uint16 = 1 << 5
	fieldFlags    uint16 = 1 << 6
	fieldProps    uint16 = 1 << 7
	fieldOwner    uint16 = 1 << 8

	fieldMaskValid uint16 = fieldKind | fieldX | fieldY | fieldVX | fieldVY | fieldRotation | fieldFlags | fieldProps | fieldOwner

	// defaultClientOwnedMask is the set of ComponentState fields an owning client
	// may update when no LayoutDocument restricts that entity's kind. Kind and
	// Owner remain server-only.
	defaultClientOwnedMask uint16 = fieldX | fieldY | fieldVX | fieldVY | fieldRotation | fieldFlags | fieldProps
)

func layoutFieldComponentMask(name string) uint16 {
	switch name {
	case "x":
		return fieldX
	case "y":
		return fieldY
	case "pos", "position":
		return fieldX | fieldY
	case "vx":
		return fieldVX
	case "vy":
		return fieldVY
	case "vel", "velocity":
		return fieldVX | fieldVY
	case "rotation", "rot":
		return fieldRotation
	case "flags":
		return fieldFlags
	case "props":
		return fieldProps
	default:
		return 0
	}
}

func clientOwnedMaskFor(doc *LayoutDocument, kind uint16) uint16 {
	if doc == nil {
		return defaultClientOwnedMask
	}
	layout, ok := doc.Layout(uint32(kind))
	if !ok {
		return defaultClientOwnedMask
	}
	var mask uint16
	for _, f := range layout.Fields {
		if f.Owner == OwnerClient {
			mask |= layoutFieldComponentMask(f.Name)
		}
	}
	return mask
}

func applyMaskedFields(dst *EntityState, src EntityState, mask uint16) {
	if mask&fieldKind != 0 {
		dst.Kind = src.Kind
	}
	if mask&fieldX != 0 {
		dst.X = src.X
	}
	if mask&fieldY != 0 {
		dst.Y = src.Y
	}
	if mask&fieldVX != 0 {
		dst.VX = src.VX
	}
	if mask&fieldVY != 0 {
		dst.VY = src.VY
	}
	if mask&fieldRotation != 0 {
		dst.Rotation = src.Rotation
	}
	if mask&fieldFlags != 0 {
		dst.Flags = src.Flags
	}
	if mask&fieldProps != 0 {
		if len(src.Props) > 0 {
			cp := make([]byte, len(src.Props))
			copy(cp, src.Props)
			dst.Props = cp
		} else {
			dst.Props = nil
		}
	}
	if mask&fieldOwner != 0 {
		dst.Owner = src.Owner
	}
}

const defaultSnapshotHistory = 128

// ReplicationStats reports cumulative bandwidth and snapshot metrics for ServerWorld.
type ReplicationStats struct {
	BytesSent          uint64
	PacketsSent        uint64
	SnapshotsSent      uint64
	FullSnapshotsSent  uint64
	DeltaSnapshotsSent uint64
	// PartialSnapshotsSent counts delta snapshots that packed a highest-priority
	// subset of dirty entities to fit within SetPeerBudget while deferring lower-
	// priority entities to later ticks.
	PartialSnapshotsSent uint64
	AvgBytesPerTick      float64
	// SnapshotsDeferred counts the times Step held a peer's whole snapshot back
	// because the peer's budget (SetPeerBudget) could not cover it, and
	// BytesDeferred counts total deferred snapshot and partial-delta entity bytes.
	SnapshotsDeferred uint64
	BytesDeferred     uint64
	// EntitiesDeferred counts individual entity updates deferred across partial
	// delta snapshots under SetPeerBudget.
	EntitiesDeferred uint64
}

type worldSnapshot struct {
	tick uint32
	// ext is tick extended past 32 bits, counting wraparounds, so interpolation can order snapshots on either side of a wrap.
	ext      int64
	entities map[EntityID]EntityState
}

type peerReplState struct {
	ackedTick uint32
	hasAck    bool
	// lastInputSeq is the latest client input sequence processed by the server for this peer, echoed in every snapshot sent to the peer.
	lastInputSeq uint32
	hasInputSeq  bool
	// err is the version mismatch of the peer's last replication message, nil once it sends one of ReplicationVersion.
	err error
	// budget is the peer's token bucket in bytes under SetPeerBudget; it goes negative after a snapshot larger than what was left.
	budget float64
	// sentTicks records, for each tick in the history window sent to this peer
	// while an interest filter was active, the sorted EntityIDs included in that
	// snapshot. Slices stored here are immutable and shared across consecutive
	// ticks when the peer's visible set is unchanged.
	sentTicks   map[uint32][]EntityID
	lastSentIDs []EntityID
	hasLastSent bool
	// sentDeferred records per-tick baseline overrides for entities whose updates
	// or spawns were deferred (by SetPeerBudget or UpdateFrequency) when sending
	// tick to this peer, keeping per-peer delta baselines exact.
	sentDeferred map[uint32]map[EntityID]peerDeferredState
	// accum holds per-entity priority accumulators for partial delta packing.
	accum map[EntityID]float64
	// entityLastStep tracks the 1-based ServerWorld.stepTicks on which each entity
	// was last sent to this peer for UpdateFrequency throttling.
	entityLastStep map[EntityID]uint64
}

func (ps *peerReplState) recordSent(tick uint32, sortedIDs []EntityID) {
	if ps.sentTicks == nil {
		ps.sentTicks = make(map[uint32][]EntityID)
	}
	var stored []EntityID
	if ps.hasLastSent && slices.Equal(ps.lastSentIDs, sortedIDs) {
		stored = ps.lastSentIDs
	} else {
		if len(sortedIDs) > 0 {
			stored = make([]EntityID, len(sortedIDs))
			copy(stored, sortedIDs)
		}
		ps.lastSentIDs = stored
		ps.hasLastSent = true
	}
	ps.sentTicks[tick] = stored
}

type encodedDeltaUpdate struct {
	id   EntityID
	mask uint16
	ent  EntityState
}

type entityReplMeta struct {
	hasOwnerSeq       bool
	lastOwnerSeq      uint32
	pendingCorrection bool
	hasCorrection     bool
	correctionTick    uint32

	priority        float32
	updateFrequency float32
	dormancy        Dormancy

	hasBornTick        bool
	bornTick           uint32
	lastChangedTick    uint32
	dirtySinceStep     bool
	needsDormantFlush  bool
	hasFrozen          bool
	frozen             EntityState
	dormantStartTick   uint32
	dormantFromEpoch   bool
	dormantChangedTick uint32
	inRecentDormant    bool
	dormantSpans       []dormantSpan
}

// ServerWorld owns authoritative entity state and replicates compact full and bitmask-delta snapshots to connected peers over a Transport.
//
// Entities may be server-owned (Owner == 0, the default) or owned by a connected client (Spawn with Owner(peer), or SetOwner). The owning client publishes unreliable updates via ClientWorld.Publish, which ServerWorld validates with OnOwnerUpdate before applying and replicating to other peers.
//
// Every snapshot carries the server's replication epoch, a number NewServerWorld picks at random, so a ClientWorld notices that a restarted server's snapshots come from a new run and starts over on its own.
type ServerWorld struct {
	transport Transport
	epoch     uint32
	nextID    EntityID
	entities  map[EntityID]EntityState
	meta      map[EntityID]*entityReplMeta

	// OnOwnerUpdate validates an incoming state update from the current owner of id.
	// next starts as the server's current state with only the client-owned fields
	// replaced from the owner's packet (server-only fields stay untouched). Returning
	// true accepts next (including any clamping OnOwnerUpdate applied to next);
	// returning false rejects the update so the server's copy wins and the owning
	// client is corrected in the next snapshot. A nil callback accepts every
	// update from the current owner.
	OnOwnerUpdate func(peer PeerID, id EntityID, next *EntityState) bool

	layouts *LayoutDocument

	interest         func(peer PeerID, e EntityState) bool
	interestProvider InterestProvider

	historyCap      int
	historyOrder    []uint32
	history         map[uint32]*serverSnapshot
	historyFiltered map[uint32]struct{}
	peers           map[PeerID]*peerReplState

	// Reusable scratch buffers for Step passes.
	stepEntities  []EntityState
	stepPeerIDs   []EntityID
	stepPackedIDs []EntityID
	stepSentIDs   []EntityID
	deltaDespawns []EntityID
	deltaUpdates  []encodedDeltaUpdate
	scoredUpdates []scoredDeltaUpdate
	snapPool      []*serverSnapshot
	connMark      map[PeerID]uint64
	connGen       uint64

	// Per-entity replication priority, update frequency, and dormancy tracking.
	activeIDs           map[EntityID]struct{}
	dormantCount        int
	pendingDormantCount int
	dormantSpanCount    int
	freqCount           int
	recentDormant       []EntityID
	despawnLog          []despawnRecord
	pendingDespawns     []pendingDespawn
	priorityFunc        func(peer PeerID, e EntityState, basePriority float32) float32
	tickRate            float32
	hasTick             bool
	lastStepTick        uint32

	stats     ReplicationStats
	stepTicks uint64
	maxSize   int
	// peerBudget is the bytes per second SetPeerBudget allows each peer, 0 for no limit, and budgetPerTick its share of one Step.
	peerBudget    float64
	budgetPerTick float64
}

// defaultBudgetTickRate is the Step rate SetPeerBudget assumes when it is given none.
const defaultBudgetTickRate = 60

// SetPeerBudget limits the replication bytes Step sends each peer to bytesPerSecond on average, for a server that calls Step ticksPerSecond times a second (60 when ticksPerSecond is 0 or less). Each peer has a token bucket that fills by bytesPerSecond/ticksPerSecond every Step and holds at most one second's worth. Full snapshots are sent whole when the bucket covers them (or once the bucket is full for snapshots larger than one second's worth, leaving it in debt). Delta snapshots pack dirty entities in descending priority-accumulator order (see SetPriority, SetPriorityFunc, and SetUpdateFrequency) up to the available bucket bytes, deferring lower-priority entities to later ticks without starving critical nearby entities. A new peer starts with a full bucket and gets its first snapshot at once. Held-back snapshots and deferred entity bytes are reported in Stats().SnapshotsDeferred, PartialSnapshotsSent, EntitiesDeferred, and BytesDeferred. A bytesPerSecond of 0 or less removes the limit.
func (w *ServerWorld) SetPeerBudget(bytesPerSecond, ticksPerSecond int) {
	if bytesPerSecond <= 0 {
		w.peerBudget, w.budgetPerTick = 0, 0
		return
	}
	if ticksPerSecond <= 0 {
		ticksPerSecond = defaultBudgetTickRate
	}
	w.peerBudget = float64(bytesPerSecond)
	w.budgetPerTick = w.peerBudget / float64(ticksPerSecond)
}

// PeerBudget returns the per-peer byte rate and tick rate SetPeerBudget configured, with the default tick rate when SetPeerBudget was given 0 or less. A zero byte rate means replication is unlimited.
func (w *ServerWorld) PeerBudget() (bytesPerSecond, ticksPerSecond int) {
	if w == nil || w.peerBudget <= 0 {
		return 0, 0
	}
	// The tick rate is not stored; dividing the rate by its per-tick share can land just below the integer SetPeerBudget took (100 / (100 / 11) is 10.999...), so round instead of truncating.
	return int(w.peerBudget), int(math.Round(w.peerBudget / w.budgetPerTick))
}

// NewServerWorld creates a new authoritative replication world backed by transport, with a random replication epoch. Two runs pick the same epoch with a chance of one in 2^32; SetEpoch takes a number the game chooses instead.
func NewServerWorld(transport Transport) *ServerWorld {
	return &ServerWorld{
		transport:  transport,
		epoch:      rand.Uint32(),
		nextID:     1,
		entities:   make(map[EntityID]EntityState),
		meta:       make(map[EntityID]*entityReplMeta),
		historyCap: defaultSnapshotHistory,
		history:    make(map[uint32]*serverSnapshot),
		peers:      make(map[PeerID]*peerReplState),
		maxSize:    DefaultMaxSnapshotSize,
	}
}

// SetLayouts attaches a validated LayoutDocument whose per-field owner settings
// ("client" vs "server") govern which ComponentState fields a client-owned
// entity's owner may update; all other fields stay server-only and are never
// accepted from a client. Passing nil clears the layouts so all mutable
// ComponentState fields (except Kind and Owner) may be updated by the owner.
func (w *ServerWorld) SetLayouts(doc *LayoutDocument) error {
	if doc != nil {
		if err := doc.Validate(); err != nil {
			return err
		}
	}
	w.layouts = doc
	return nil
}

func (w *ServerWorld) clientOwnedMask(kind uint16) uint16 {
	return clientOwnedMaskFor(w.layouts, kind)
}

func (w *ServerWorld) entityMeta(id EntityID) *entityReplMeta {
	if w.meta == nil {
		w.meta = make(map[EntityID]*entityReplMeta)
	}
	m := w.meta[id]
	if m == nil {
		m = &entityReplMeta{}
		w.meta[id] = m
	}
	return m
}

// SetMaxSnapshotSize sets the largest payload Step passes to Transport.Send. A full snapshot larger than n is split into parts of at most n bytes, which ClientWorld reassembles before applying, and a delta larger than n is replaced by a full snapshot split the same way. Without the split, a world that outgrew the transport's packet limit could never reach a new peer again (#546). Zero restores DefaultMaxSnapshotSize, and a value below 256 is raised to 256.
func (w *ServerWorld) SetMaxSnapshotSize(n int) {
	if n == 0 {
		n = DefaultMaxSnapshotSize
	}
	w.maxSize = max(n, minSnapshotSize)
}

// Epoch returns the replication epoch every snapshot of this world carries.
func (w *ServerWorld) Epoch() uint32 {
	return w.epoch
}

// SetEpoch replaces the replication epoch, for a server that keeps its own run counter or starts a new match with its tick count back at zero. Clients drop every snapshot and prediction of the old epoch and resync from a full snapshot of the new one, which SetEpoch makes the next Step send to every peer by forgetting the snapshot history and acknowledgments. A client ignores late snapshots of the epochs it has left, so an epoch must not repeat: setting one a client has already left makes that client ignore the server. Setting the current epoch does nothing.
func (w *ServerWorld) SetEpoch(epoch uint32) {
	if epoch == w.epoch {
		return
	}
	w.epoch = epoch
	w.historyOrder = nil
	w.history = make(map[uint32]*serverSnapshot)
	w.historyFiltered = nil
	w.recentDormant = nil
	w.despawnLog = nil
	w.pendingDespawns = nil
	w.hasTick = false
	w.lastStepTick = 0

	// Preserve per-entity scheduling configuration (Priority, UpdateFrequency,
	// Dormancy) across epoch changes while clearing epoch-scoped owner/history state.
	prevMeta := w.meta
	w.meta = make(map[EntityID]*entityReplMeta, len(prevMeta))
	w.dormantCount = 0
	w.pendingDormantCount = 0
	w.dormantSpanCount = 0
	w.freqCount = 0
	w.activeIDs = nil
	for id, old := range prevMeta {
		if old == nil {
			continue
		}
		if _, exists := w.entities[id]; !exists {
			continue
		}
		if old.priority == 0 && old.updateFrequency == 0 && old.dormancy == DormancyActive {
			continue
		}
		nm := &entityReplMeta{
			priority:        old.priority,
			updateFrequency: old.updateFrequency,
			dormancy:        old.dormancy,
		}
		if nm.updateFrequency > 0 {
			w.freqCount++
		}
		if nm.dormancy == DormancyDormant {
			if old.hasFrozen {
				nm.frozen = old.frozen
			} else {
				nm.frozen = w.entities[id].Clone()
			}
			nm.hasFrozen = true
			nm.dormantFromEpoch = true
			w.dormantCount++
		}
		w.meta[id] = nm
	}
	if w.dormantCount > 0 {
		w.ensureActiveIDs()
	}

	for _, ps := range w.peers {
		ps.ackedTick, ps.hasAck = 0, false
		ps.lastInputSeq, ps.hasInputSeq = 0, false
		ps.sentTicks = nil
		ps.lastSentIDs = nil
		ps.hasLastSent = false
		ps.sentDeferred = nil
		ps.accum = nil
		ps.entityLastStep = nil
	}
}

func (w *ServerWorld) hasInterest() bool {
	return w.interest != nil || w.interestProvider != nil
}

// SetInterest filters which entities each peer receives in Step. Passing nil
// (the default) restores unfiltered replication where every peer sees every
// entity and full snapshots are encoded once per Step and shared across peers.
//
// When a filter is active, each peer's delta baseline is the authoritative
// snapshot at its acknowledged tick restricted to the entity IDs sent to that
// peer on that tick: entities leaving a peer's interest become despawns for
// that peer only, and entities entering or re-entering arrive with full state.
// Setting a predicate clears any provider attached via SetInterestProvider.
func (w *ServerWorld) SetInterest(visible func(peer PeerID, e EntityState) bool) {
	wasFiltered := w.hasInterest()
	w.interest = visible
	w.interestProvider = nil
	if wasFiltered && !w.hasInterest() {
		w.resetFilteredPeerBaselines()
	}
}

// SetInterestProvider attaches a spatial or indexed InterestProvider (such as
// *GridInterest) so Step prepares the index once per tick and queries only
// each peer's visible entities instead of scanning every entity per peer.
// Passing nil removes the provider and restores the default unfiltered behavior.
// Setting a provider clears any predicate attached via SetInterest.
func (w *ServerWorld) SetInterestProvider(p InterestProvider) {
	wasFiltered := w.hasInterest()
	w.interestProvider = p
	w.interest = nil
	if wasFiltered && !w.hasInterest() {
		w.resetFilteredPeerBaselines()
	}
}

func (w *ServerWorld) resetFilteredPeerBaselines() {
	for _, ps := range w.peers {
		ps.ackedTick, ps.hasAck = 0, false
		ps.sentTicks = nil
		ps.lastSentIDs = nil
		ps.hasLastSent = false
		ps.sentDeferred = nil
		ps.accum = nil
		ps.entityLastStep = nil
	}
}

// PeerErr returns why the last replication message from peer could not be used, an error wrapping ErrReplicationVersion when the peer speaks another version of the replication protocol, or nil. A server can drop such a peer with a message to update the game. It clears when the peer sends a message of ReplicationVersion, and is forgotten when the peer disconnects.
func (w *ServerWorld) PeerErr(peer PeerID) error {
	if ps := w.peers[peer]; ps != nil {
		return ps.err
	}
	return nil
}

// PeerAckedTick returns the latest snapshot tick acknowledged by peer, or (0, false) if peer has not acknowledged a snapshot in the current epoch.
func (w *ServerWorld) PeerAckedTick(peer PeerID) (uint32, bool) {
	if w == nil {
		return 0, false
	}
	if ps := w.peers[peer]; ps != nil && ps.hasAck {
		return ps.ackedTick, true
	}
	return 0, false
}

// SetPeerInputSeq records the latest input command sequence processed by the
// server for peer so subsequent snapshots echo it atomically alongside the
// resulting world state. Sequences advance monotonically in RFC 1982
// serial-number order and reset on peer disconnect or SetEpoch. Passing peer 0,
// sequence 0 (the unset sentinel), or a stale sequence is ignored.
func (w *ServerWorld) SetPeerInputSeq(peer PeerID, seq uint32) {
	if w == nil || peer == 0 || seq == 0 {
		return
	}
	ps := w.peerState(peer)
	if !ps.hasInputSeq {
		ps.lastInputSeq = seq
		ps.hasInputSeq = true
		return
	}
	if tickAfter(seq, ps.lastInputSeq) {
		ps.lastInputSeq = seq
	}
}

// PeerInputSeq returns the latest processed input sequence recorded for peer
// in the current epoch, or (0, false) if none has been set.
func (w *ServerWorld) PeerInputSeq(peer PeerID) (uint32, bool) {
	if w == nil {
		return 0, false
	}
	if ps := w.peers[peer]; ps != nil && ps.hasInputSeq {
		return ps.lastInputSeq, true
	}
	return 0, false
}

// PeerLinkStats returns the transport's measured link statistics for peer when the underlying Transport implements LinkReporter.
func (w *ServerWorld) PeerLinkStats(peer PeerID) (LinkStats, bool) {
	if w == nil || w.transport == nil {
		return LinkStats{}, false
	}
	lr, ok := w.transport.(LinkReporter)
	if !ok {
		return LinkStats{}, false
	}
	return lr.LinkStats(peer)
}

// NextEntityID returns the next EntityID that Spawn will assign.
func (w *ServerWorld) NextEntityID() EntityID {
	return w.nextID
}

// Rebind replaces the Transport used by ServerWorld when non-nil and resets
// per-peer snapshot baselines so every connected peer receives a full snapshot
// on the next Step.
func (w *ServerWorld) Rebind(transport Transport) {
	if transport != nil {
		w.transport = transport
	}
	for _, ps := range w.peers {
		ps.ackedTick, ps.hasAck = 0, false
		ps.sentTicks = nil
		ps.lastSentIDs = nil
		ps.hasLastSent = false
		ps.sentDeferred = nil
		ps.accum = nil
		ps.entityLastStep = nil
	}
}

// Restore replaces all authoritative entities in ServerWorld from a checkpoint
// slice while preserving exact EntityID and Owner assignments and advancing
// NextEntityID to at least nextID (and strictly above every restored ID).
// Snapshot history, scheduling metadata, and per-peer baselines are reset so
// the next Step sends full snapshots; call SetEpoch with the incremented epoch
// when restoring on a promoted host.
func (w *ServerWorld) Restore(entities []EntityState, nextID EntityID) {
	w.entities = make(map[EntityID]EntityState, len(entities))
	w.meta = make(map[EntityID]*entityReplMeta)
	w.historyOrder = nil
	w.history = make(map[uint32]*serverSnapshot)
	w.historyFiltered = nil
	w.recentDormant = nil
	w.despawnLog = nil
	w.pendingDespawns = nil
	w.activeIDs = nil
	w.dormantCount = 0
	w.pendingDormantCount = 0
	w.dormantSpanCount = 0
	w.freqCount = 0
	w.hasTick = false
	w.lastStepTick = 0

	var maxID EntityID
	for _, e := range entities {
		if e.ID == 0 {
			continue
		}
		w.entities[e.ID] = e.Clone()
		if e.ID > maxID {
			maxID = e.ID
		}
	}
	if nextID < 1 {
		nextID = 1
	}
	if maxID == math.MaxUint32 {
		nextID = math.MaxUint32
	} else if maxID >= nextID {
		nextID = maxID + 1
	}
	w.nextID = nextID

	for _, ps := range w.peers {
		ps.ackedTick, ps.hasAck = 0, false
		ps.lastInputSeq, ps.hasInputSeq = 0, false
		ps.sentTicks = nil
		ps.lastSentIDs = nil
		ps.hasLastSent = false
		ps.sentDeferred = nil
		ps.accum = nil
		ps.entityLastStep = nil
	}
}

// Spawn creates a new entity with the given initial state and optional SpawnOptions (such as Owner(peer)) and returns its assigned EntityID. By default the server owns the entity (Owner == 0).
func (w *ServerWorld) Spawn(state EntityState, opts ...SpawnOption) EntityID {
	id := w.nextID
	if id == 0 {
		id = 1
	}
	for {
		if _, exists := w.entities[id]; !exists {
			break
		}
		id++
		if id == 0 {
			id = 1
		}
	}
	next := id + 1
	if next == 0 {
		next = 1
	}
	w.nextID = next
	cp := state.Clone()
	cp.ID = id
	for _, opt := range opts {
		if opt != nil {
			opt(&cp)
		}
	}
	w.entities[id] = cp
	if w.activeIDs != nil {
		w.activeIDs[id] = struct{}{}
	}
	return id
}

// SetOwner transfers authority over id to owner (PeerID(0) returns authority to the server). The new owner is replicated on the next Step, immediately stops accepting updates from the previous owner, and resets sequence tracking for the new owner. Returns false if id does not exist.
func (w *ServerWorld) SetOwner(id EntityID, owner PeerID) bool {
	e, ok := w.entities[id]
	if !ok {
		return false
	}
	if e.Owner != owner {
		e.Owner = owner
		w.entities[id] = e
		w.resetOwnerMeta(id)
		if m := w.meta[id]; m != nil {
			if m.dormancy == DormancyDormant {
				w.wakeEntity(id, DormancyFlush)
			} else {
				m.dirtySinceStep = true
			}
		}
	}
	return true
}

// Update replaces the ComponentState of an existing entity while preserving its Owner (use SetOwner to transfer authority). If the entity is client-owned and Update modifies any client-owned field, the owning client is sent the authoritative state on the next Step. Returns false if id does not exist.
func (w *ServerWorld) Update(id EntityID, state EntityState) bool {
	prev, ok := w.entities[id]
	if !ok {
		return false
	}
	cp := state
	cp.ID = id
	cp.Owner = prev.Owner
	if prev.Owner != 0 && diffEntityMask(prev, cp)&w.clientOwnedMask(prev.Kind) != 0 {
		w.entityMeta(id).pendingCorrection = true
	}
	if state.Props == nil {
		cp.Props = nil
	} else if len(state.Props) == 0 {
		if prev.Props != nil {
			cp.Props = prev.Props[:0]
		} else {
			cp.Props = []byte{}
		}
	} else if cap(prev.Props) >= len(state.Props) {
		cp.Props = prev.Props[:len(state.Props)]
		copy(cp.Props, state.Props)
	} else {
		cp.Props = slices.Clone(state.Props)
	}
	if m := w.meta[id]; m != nil && m.dormancy != DormancyDormant {
		m.dirtySinceStep = true
	}
	w.entities[id] = cp
	return true
}

// Despawn removes an entity from the authoritative world. Returns false if id does not exist.
func (w *ServerWorld) Despawn(id EntityID) bool {
	if _, ok := w.entities[id]; !ok {
		return false
	}
	w.cleanupSchedulingForDespawn(id)
	delete(w.entities, id)
	delete(w.meta, id)
	return true
}

// Entity returns a copy of the authoritative state for id.
func (w *ServerWorld) Entity(id EntityID) (EntityState, bool) {
	e, ok := w.entities[id]
	if !ok {
		return EntityState{}, false
	}
	return e.Clone(), true
}

// EntityInto copies the authoritative state for id into dst, reusing dst.Props
// capacity when large enough to avoid per-tick allocations.
func (w *ServerWorld) EntityInto(id EntityID, dst *EntityState) bool {
	e, ok := w.entities[id]
	if !ok {
		return false
	}
	prevProps := dst.Props
	*dst = e
	if e.Props == nil {
		dst.Props = nil
	} else if len(e.Props) == 0 {
		if prevProps != nil {
			dst.Props = prevProps[:0]
		} else {
			dst.Props = []byte{}
		}
	} else if cap(prevProps) >= len(e.Props) {
		dst.Props = prevProps[:len(e.Props)]
		copy(dst.Props, e.Props)
	} else {
		dst.Props = slices.Clone(e.Props)
	}
	return true
}

// Entities returns all active entities sorted by EntityID.
func (w *ServerWorld) Entities() []EntityState {
	ids := make([]EntityID, 0, len(w.entities))
	for id := range w.entities {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	out := make([]EntityState, 0, len(ids))
	for _, id := range ids {
		out = append(out, w.entities[id].Clone())
	}
	return out
}

// Stats returns cumulative replication bandwidth and snapshot statistics.
func (w *ServerWorld) Stats() ReplicationStats {
	s := w.stats
	if w.stepTicks > 0 {
		s.AvgBytesPerTick = float64(s.BytesSent) / float64(w.stepTicks)
	}
	return s
}

// releasePeerOwnership returns every entity owned by peer back to the server.
func (w *ServerWorld) releasePeerOwnership(peer PeerID) {
	if peer == 0 {
		return
	}
	for id, e := range w.entities {
		if e.Owner == peer {
			e.Owner = 0
			w.entities[id] = e
			w.resetOwnerMeta(id)
			if m := w.meta[id]; m != nil {
				if m.dormancy == DormancyDormant {
					w.wakeEntity(id, DormancyFlush)
				} else {
					m.dirtySinceStep = true
				}
			}
		}
	}
}

func (w *ServerWorld) stampCorrections(tick uint32) {
	for _, m := range w.meta {
		if m.pendingCorrection {
			m.pendingCorrection = false
			m.hasCorrection = true
			m.correctionTick = tick
		}
	}
}

// Step processes disconnected peers (returning their client-owned entities to the
// server), incoming client acknowledgments and validated owner updates, records
// the world snapshot for tick, and transmits either a full snapshot (for new or
// resyncing peers) or a bitmask delta snapshot (for acknowledged peers, skipping
// echoed client-owned fields unless corrected) over the Transport.
func (w *ServerWorld) Step(tick uint32) error {
	connected := w.transport.Peers()
	w.connGen++
	gen := w.connGen
	if w.connMark == nil && len(connected) > 0 {
		w.connMark = make(map[PeerID]uint64, len(connected))
	}
	for _, p := range connected {
		w.connMark[p] = gen
	}
	// Prune disconnected peers before draining incoming packets so departing
	// owners lose authority immediately and any late owner updates are refused.
	for p := range w.peers {
		if w.connMark[p] != gen {
			delete(w.peers, p)
			w.releasePeerOwnership(p)
		}
	}

	w.drainAcks()

	// Prune any peer entry created by a stale packet from a peer not in connected.
	for p := range w.peers {
		if w.connMark[p] != gen {
			delete(w.peers, p)
			w.releasePeerOwnership(p)
		}
	}

	w.stampCorrections(tick)
	if len(w.pendingDespawns) > 0 {
		for _, pd := range w.pendingDespawns {
			w.despawnLog = append(w.despawnLog, despawnRecord{
				id:          pd.id,
				despawnTick: tick,
				hasBorn:     pd.hasBorn,
				bornTick:    pd.bornTick,
			})
		}
		w.pendingDespawns = w.pendingDespawns[:0]
	}

	filtered := w.hasInterest()
	snap := w.recordSnapshot(tick, filtered)
	w.hasTick = true
	w.lastStepTick = tick

	if len(connected) == 0 {
		w.finalizeDormantFlushes(tick)
		return nil
	}

	if w.interestProvider != nil {
		w.interestProvider.Prepare(w.prepareInterestEntities(snap))
	}

	w.stepTicks++
	var firstErr error
	var fullParts [][]byte
	var fullErr error
	schedulingActive := w.hasSchedulingActive()

	// For unfiltered broadcasts, peers sharing a baselineTick with no client-owned
	// layout fields receive byte-identical delta packets when no per-peer
	// scheduling or deferred baseline applies. Cache per baselineTick (fast
	// single-slot + map fallback) so N peers encode once instead of N times.
	var (
		sharedHasOne     bool
		sharedBaseTick   uint32
		sharedDelta      []byte
		sharedDeltas     map[uint32][]byte
		clientOwnedPeers map[PeerID]struct{}
	)
	if !filtered && !schedulingActive {
		for _, e := range w.entities {
			if e.Owner != 0 && clientOwnedMaskFor(w.layouts, e.Kind) != 0 {
				if clientOwnedPeers == nil {
					clientOwnedPeers = make(map[PeerID]struct{})
				}
				clientOwnedPeers[e.Owner] = struct{}{}
			}
		}
	}

	for _, peerID := range connected {
		ps := w.peers[peerID]
		if ps == nil {
			ps = &peerReplState{budget: w.peerBudget}
			w.peers[peerID] = ps
		} else if w.peerBudget > 0 {
			ps.budget = min(ps.budget+w.budgetPerTick, w.peerBudget)
		}

		var parts [][]byte
		isDelta := false
		var curIDs []EntityID
		var schedRes scheduledDeltaResult
		usedScheduled := false

		if filtered {
			curIDs = w.visibleIDsForPeer(peerID)
			if ps.hasAck && tickAfter(tick, ps.ackedTick) {
				if base, ok := w.history[ps.ackedTick]; ok {
					if baseIDs, okSent := ps.sentTicks[ps.ackedTick]; okSent {
						hasDef := ps.sentDeferred != nil && len(ps.sentDeferred[ps.ackedTick]) > 0
						if schedulingActive || hasDef {
							schedRes = w.buildScheduledDelta(tick, ps.ackedTick, ps, base, true, baseIDs, curIDs, peerID)
							if schedRes.deferredWhole {
								w.commitDeferredScores(ps, schedRes.deferredScores)
								w.stats.SnapshotsDeferred++
								w.stats.BytesDeferred += uint64(schedRes.wholeSize)
								continue
							}
							if !schedRes.overflowMaxSize {
								parts = [][]byte{schedRes.payload}
								isDelta = true
								usedScheduled = true
							}
						} else if delta := w.encodeDeltaSubset(tick, ps.ackedTick, ps.lastInputSeq, base, baseIDs, curIDs, peerID); len(delta) <= w.maxSize {
							parts = [][]byte{delta}
							isDelta = true
						}
					}
				}
			}
			if !isDelta {
				var err error
				parts, err = w.encodeFullReplicated(tick, ps.lastInputSeq, true, curIDs)
				if err != nil {
					if firstErr == nil {
						firstErr = err
					}
					continue
				}
			}
		} else {
			if ps.hasAck && tickAfter(tick, ps.ackedTick) {
				if base, ok := w.history[ps.ackedTick]; ok {
					if _, wasFiltered := w.historyFiltered[ps.ackedTick]; !wasFiltered {
						hasDef := ps.sentDeferred != nil && len(ps.sentDeferred[ps.ackedTick]) > 0
						if schedulingActive || hasDef {
							schedRes = w.buildScheduledDelta(tick, ps.ackedTick, ps, base, false, nil, nil, peerID)
							if schedRes.deferredWhole {
								w.commitDeferredScores(ps, schedRes.deferredScores)
								w.stats.SnapshotsDeferred++
								w.stats.BytesDeferred += uint64(schedRes.wholeSize)
								continue
							}
							if !schedRes.overflowMaxSize {
								parts = [][]byte{schedRes.payload}
								isDelta = true
								usedScheduled = true
							}
						} else {
							var delta []byte
							_, peerHasOwned := clientOwnedPeers[peerID]
							if !peerHasOwned && ps.lastInputSeq == 0 {
								if sharedHasOne && sharedBaseTick == ps.ackedTick {
									delta = sharedDelta
								} else if sharedDeltas != nil {
									if cached, ok := sharedDeltas[ps.ackedTick]; ok {
										delta = cached
									}
								}
								if delta == nil {
									delta = w.encodeDeltaForPeer(tick, ps.ackedTick, 0, base, 0)
									if !sharedHasOne {
										sharedHasOne = true
										sharedBaseTick = ps.ackedTick
										sharedDelta = delta
									} else {
										if sharedDeltas == nil {
											sharedDeltas = make(map[uint32][]byte, 4)
										}
										sharedDeltas[ps.ackedTick] = delta
									}
								}
							} else {
								deltaPeer := PeerID(0)
								if peerHasOwned {
									deltaPeer = peerID
								}
								delta = w.encodeDeltaForPeer(tick, ps.ackedTick, ps.lastInputSeq, base, deltaPeer)
							}
							// A delta that outgrew the packet limit falls back to a split full snapshot.
							if len(delta) <= w.maxSize {
								parts = [][]byte{delta}
								isDelta = true
							}
						}
					}
				}
			}
			if !isDelta {
				if ps.lastInputSeq == 0 {
					if fullParts == nil && fullErr == nil {
						fullParts, fullErr = w.encodeFullReplicated(tick, 0, false, nil)
					}
					if fullErr != nil {
						if firstErr == nil {
							firstErr = fullErr
						}
						continue
					}
					parts = fullParts
				} else {
					var err error
					parts, err = w.encodeFullReplicated(tick, ps.lastInputSeq, false, nil)
					if err != nil {
						if firstErr == nil {
							firstErr = err
						}
						continue
					}
				}
			}
		}

		if w.peerBudget > 0 && !usedScheduled {
			// Full snapshots (and unscheduled packets) go whole or not at all: a part of a full snapshot is useless without the rest.
			size := 0
			for _, payload := range parts {
				size += len(payload)
			}
			if ps.budget < float64(size) && ps.budget < w.peerBudget {
				w.stats.SnapshotsDeferred++
				w.stats.BytesDeferred += uint64(size)
				continue
			}
		}

		sent := true
		for _, payload := range parts {
			if err := w.transport.Send(peerID, ChannelUnreliable, payload); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				sent = false
				break
			}
			w.stats.BytesSent += uint64(len(payload))
			if w.peerBudget > 0 {
				ps.budget -= float64(len(payload))
			}
			w.stats.PacketsSent++
		}
		if !sent {
			continue
		}
		if filtered {
			if usedScheduled && len(schedRes.deferredDespawns) > 0 {
				w.stepSentIDs = mergeSortedIDs(curIDs, schedRes.deferredDespawns, w.stepSentIDs)
				ps.recordSent(tick, w.stepSentIDs)
			} else {
				ps.recordSent(tick, curIDs)
			}
		}
		if isDelta {
			if usedScheduled {
				w.commitScheduledSend(ps, &schedRes)
				w.recordPeerDeferred(ps, tick, schedRes.deferred)
				if schedRes.deferredCount > 0 {
					w.stats.PartialSnapshotsSent++
					w.stats.EntitiesDeferred += uint64(schedRes.deferredCount)
					w.stats.BytesDeferred += uint64(schedRes.deferredBytes)
				}
			} else if ps.sentDeferred != nil {
				delete(ps.sentDeferred, tick)
			}
			w.stats.SnapshotsSent++
			w.stats.DeltaSnapshotsSent++
		} else {
			if ps.sentDeferred != nil {
				delete(ps.sentDeferred, tick)
			}
			if ps.accum != nil {
				clear(ps.accum)
			}
			if w.freqCount > 0 {
				if ps.entityLastStep == nil {
					ps.entityLastStep = make(map[EntityID]uint64, len(w.entities))
				}
				if filtered {
					for _, id := range curIDs {
						ps.entityLastStep[id] = w.stepTicks
					}
				} else {
					for id := range w.entities {
						ps.entityLastStep[id] = w.stepTicks
					}
				}
			}
			w.stats.SnapshotsSent++
			w.stats.FullSnapshotsSent++
		}
	}
	w.finalizeDormantFlushes(tick)
	return firstErr
}

func (w *ServerWorld) visibleIDsForPeer(peerID PeerID) []EntityID {
	ids := w.stepPeerIDs[:0]
	if w.interestProvider != nil {
		ids = w.interestProvider.Query(peerID, ids)
		slices.Sort(ids)
		n := 0
		for i, id := range ids {
			if i > 0 && id == ids[i-1] {
				continue
			}
			if _, ok := w.entities[id]; !ok {
				continue
			}
			ids[n] = id
			n++
		}
		ids = ids[:n]
	} else if w.interest != nil {
		if w.dormantCount == 0 && w.pendingDormantCount == 0 {
			for id, e := range w.entities {
				if w.interest(peerID, e) {
					ids = append(ids, id)
				}
			}
		} else {
			for id := range w.entities {
				if e, ok := w.replicatedState(id); ok && w.interest(peerID, e) {
					ids = append(ids, id)
				}
			}
		}
		slices.Sort(ids)
	}
	w.stepPeerIDs = ids
	return ids
}

// encodeFull encodes the full snapshot for tick as one payload when it fits the size limit, and as parts otherwise.
func (w *ServerWorld) encodeFull(tick, lastInputSeq uint32) ([][]byte, error) {
	maxSize := w.maxSize
	if maxSize == 0 {
		maxSize = DefaultMaxSnapshotSize
	}
	if full := encodeFullSnapshotWithInputSeq(w.epoch, tick, lastInputSeq, w.entities); len(full) <= maxSize {
		return [][]byte{full}, nil
	}
	return encodeFullSnapshotPartsWithInputSeq(w.epoch, tick, lastInputSeq, w.entities, maxSize)
}

// encodeFullSubset encodes a full snapshot containing only sorted ids as one
// payload when it fits the size limit, and as parts otherwise.
func (w *ServerWorld) encodeFullSubset(tick, lastInputSeq uint32, ids []EntityID) ([][]byte, error) {
	maxSize := w.maxSize
	if maxSize == 0 {
		maxSize = DefaultMaxSnapshotSize
	}
	if full := encodeFullSnapshotIDs(w.epoch, tick, lastInputSeq, w.entities, ids); len(full) <= maxSize {
		return [][]byte{full}, nil
	}
	return encodeFullSnapshotPartsIDs(w.epoch, tick, lastInputSeq, w.entities, ids, maxSize)
}

type pendingOwnerUpdate struct {
	peer  PeerID
	seq   uint32
	mask  uint16
	state EntityState
}

func (w *ServerWorld) drainAcks() {
	var ownerUpdates map[EntityID]pendingOwnerUpdate
	for {
		pkt, ok := w.transport.Recv()
		if !ok {
			break
		}
		typ, version, epoch, body, status := readReplHeader(pkt.Payload)
		switch status {
		case replNotReplication:
			continue
		case replOtherVersion:
			if typ == replMsgSnapshotAck || typ == replMsgResync || typ == replMsgOwnerUpdate {
				w.peerState(pkt.From).err = replVersionError(pkt.From, version)
			}
			continue
		}
		switch typ {
		case replMsgSnapshotAck:
			// An ack of another epoch names a tick of an earlier run, which may exist in this run's history with other contents.
			if epoch != w.epoch {
				continue
			}
			ackTick, n := binary.Uvarint(body)
			if n <= 0 || ackTick > math.MaxUint32 {
				continue
			}
			t := uint32(ackTick)
			if _, exists := w.history[t]; !exists {
				continue
			}
			ps := w.peerState(pkt.From)
			ps.err = nil
			if _, wasFiltered := w.historyFiltered[t]; wasFiltered {
				if _, sent := ps.sentTicks[t]; !sent {
					continue
				}
			}
			if !ps.hasAck || tickAfter(t, ps.ackedTick) {
				ps.ackedTick = t
				ps.hasAck = true
			}
		case replMsgResync:
			// The peer cannot apply deltas from its last ack any more (its baseline was pruned, a snapshot was lost, or it has just followed this server into a new epoch): send it a full one, whatever epoch it names.
			ps := w.peerState(pkt.From)
			ps.err = nil
			ps.hasAck = false
		case replMsgOwnerUpdate:
			if epoch != w.epoch {
				continue
			}
			_, seq, id, state, mask, ok := decodeOwnerUpdateBody(body)
			if !ok {
				continue
			}
			cur, exists := w.entities[id]
			if !exists || cur.Owner == 0 || cur.Owner != pkt.From {
				continue
			}
			w.peerState(pkt.From).err = nil
			if m := w.meta[id]; m != nil && m.hasOwnerSeq && !tickAfter(seq, m.lastOwnerSeq) {
				continue
			}
			if ownerUpdates == nil {
				ownerUpdates = make(map[EntityID]pendingOwnerUpdate)
			}
			if prev, dup := ownerUpdates[id]; dup && !tickAfter(seq, prev.seq) {
				continue
			}
			ownerUpdates[id] = pendingOwnerUpdate{
				peer:  pkt.From,
				seq:   seq,
				mask:  mask,
				state: state,
			}
		}
	}

	if len(ownerUpdates) == 0 {
		return
	}
	ids := make([]EntityID, 0, len(ownerUpdates))
	for id := range ownerUpdates {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		upd := ownerUpdates[id]
		cur, exists := w.entities[id]
		if !exists || cur.Owner == 0 || cur.Owner != upd.peer {
			continue
		}
		m := w.entityMeta(id)
		m.hasOwnerSeq = true
		m.lastOwnerSeq = upd.seq

		ownedMask := w.clientOwnedMask(cur.Kind)
		if ownedMask == 0 {
			m.pendingCorrection = true
			continue
		}

		candidate := cur.Clone()
		applyMaskedFields(&candidate, upd.state, ownedMask)
		sent := candidate.Clone()

		accepted := true
		if w.OnOwnerUpdate != nil {
			accepted = w.OnOwnerUpdate(upd.peer, id, &candidate)
		}
		after, stillExists := w.entities[id]
		if !stillExists || after.Owner != upd.peer {
			continue
		}
		if !accepted {
			m.pendingCorrection = true
			continue
		}
		if diffEntityMask(sent, candidate)&ownedMask != 0 {
			m.pendingCorrection = true
		}
		candidate.ID = id
		candidate.Owner = after.Owner
		w.entities[id] = candidate
		if m.dormancy != DormancyDormant {
			m.dirtySinceStep = true
		}
	}
}

// peerState returns the replication state of peer, creating it on first use.
func (w *ServerWorld) peerState(peer PeerID) *peerReplState {
	ps := w.peers[peer]
	if ps == nil {
		ps = &peerReplState{}
		w.peers[peer] = ps
	}
	return ps
}

const maxDenseSnapshotID = 1 << 20

// worldSnapshot holds an immutable point-in-time snapshot of ServerWorld entities
// in a flat reusable slice with O(1) dense ID indexing, avoiding per-tick map
// reallocations and SwissTable clears in Go 1.24+.
type serverSnapshot struct {
	ents     []EntityState
	idx      []uint32            // 1-based index into ents for id < len(idx); 0 = absent
	overflow map[EntityID]uint32 // sparse fallback for IDs >= dense cap
}

func (s *serverSnapshot) reset() {
	for i := range s.ents {
		id := uint32(s.ents[i].ID)
		if id < uint32(len(s.idx)) {
			s.idx[id] = 0
		}
		s.ents[i].Props = nil
	}
	s.ents = s.ents[:0]
	if len(s.overflow) > 0 {
		clear(s.overflow)
	}
}

func (s *serverSnapshot) get(id EntityID) (EntityState, bool) {
	if uint32(id) < uint32(len(s.idx)) {
		if pos := s.idx[id]; pos != 0 {
			return s.ents[pos-1], true
		}
		return EntityState{}, false
	}
	if s.overflow != nil {
		if pos := s.overflow[id]; pos != 0 {
			return s.ents[pos-1], true
		}
	}
	return EntityState{}, false
}

func (w *ServerWorld) evictOldestSnapshot() {
	oldest := w.historyOrder[0]
	copy(w.historyOrder, w.historyOrder[1:])
	w.historyOrder = w.historyOrder[:len(w.historyOrder)-1]
	if evicted := w.history[oldest]; evicted != nil {
		if len(w.snapPool) < 4 {
			evicted.reset()
			w.snapPool = append(w.snapPool, evicted)
		}
	}
	delete(w.history, oldest)
	if w.historyFiltered != nil {
		delete(w.historyFiltered, oldest)
	}
	for _, ps := range w.peers {
		if ps.sentTicks != nil {
			delete(ps.sentTicks, oldest)
		}
		if ps.sentDeferred != nil {
			delete(ps.sentDeferred, oldest)
		}
	}
	w.pruneSchedulingHistory()
}

func (w *ServerWorld) recordSnapshot(tick uint32, filtered bool) *serverSnapshot {
	prev, exists := w.history[tick]
	if !exists && len(w.historyOrder) >= w.historyCap && w.historyCap > 0 {
		// Evict before popping from snapPool so steady-state ticks recycle immediately with 0 allocs.
		w.evictOldestSnapshot()
	}

	nEnts := len(w.entities)
	if w.dormantCount > 0 && w.activeIDs != nil {
		nEnts = len(w.activeIDs)
	}

	var snap *serverSnapshot
	if n := len(w.snapPool); n > 0 {
		snap = w.snapPool[n-1]
		w.snapPool[n-1] = nil
		w.snapPool = w.snapPool[:n-1]
	} else {
		snap = &serverSnapshot{
			ents: make([]EntityState, 0, nEnts),
		}
	}

	if cap(snap.ents) < nEnts {
		snap.ents = make([]EntityState, 0, nEnts)
	}
	denseLimit := uint32(min(max(nEnts*4, 1024), maxDenseSnapshotID))
	var maxDense uint32
	if w.dormantCount > 0 && w.activeIDs != nil {
		for id := range w.activeIDs {
			e, ok := w.replicatedState(id)
			if !ok {
				continue
			}
			snap.ents = append(snap.ents, e.Clone())
			if uint32(id) < denseLimit && uint32(id) > maxDense {
				maxDense = uint32(id)
			}
		}
	} else if len(w.meta) > 0 {
		for id := range w.entities {
			e, _ := w.replicatedState(id)
			snap.ents = append(snap.ents, e.Clone())
			if uint32(id) < denseLimit && uint32(id) > maxDense {
				maxDense = uint32(id)
			}
		}
	} else {
		for id, e := range w.entities {
			snap.ents = append(snap.ents, e.Clone())
			if uint32(id) < denseLimit && uint32(id) > maxDense {
				maxDense = uint32(id)
			}
		}
	}
	if len(snap.ents) > 0 {
		needIdx := int(maxDense) + 1
		if needIdx > len(snap.idx) {
			if needIdx <= cap(snap.idx) {
				oldLen := len(snap.idx)
				snap.idx = snap.idx[:needIdx]
				clear(snap.idx[oldLen:])
			} else {
				newCap := max(needIdx, len(snap.idx)*2)
				if newCap > maxDenseSnapshotID {
					newCap = maxDenseSnapshotID
				}
				snap.idx = make([]uint32, needIdx, newCap)
			}
		}
		for i := range snap.ents {
			id := snap.ents[i].ID
			pos := uint32(i + 1)
			if uint32(id) < uint32(len(snap.idx)) {
				snap.idx[id] = pos
			} else {
				if snap.overflow == nil {
					snap.overflow = make(map[EntityID]uint32)
				}
				snap.overflow[id] = pos
			}
		}
	}

	if !exists {
		w.historyOrder = append(w.historyOrder, tick)
	} else {
		if prev != nil && len(w.snapPool) < 4 {
			prev.reset()
			w.snapPool = append(w.snapPool, prev)
		}
		for _, ps := range w.peers {
			if ps.sentTicks != nil {
				delete(ps.sentTicks, tick)
			}
			if ps.sentDeferred != nil {
				delete(ps.sentDeferred, tick)
			}
		}
	}
	w.history[tick] = snap
	if filtered {
		if w.historyFiltered == nil {
			w.historyFiltered = make(map[uint32]struct{})
		}
		w.historyFiltered[tick] = struct{}{}
	} else if w.historyFiltered != nil {
		delete(w.historyFiltered, tick)
	}

	for len(w.historyOrder) > w.historyCap {
		w.evictOldestSnapshot()
	}
	return snap
}

func diffComponentMask(base, cur ComponentState) uint16 {
	var mask uint16
	if cur.Kind != base.Kind {
		mask |= fieldKind
	}
	if math.Float32bits(cur.X) != math.Float32bits(base.X) {
		mask |= fieldX
	}
	if math.Float32bits(cur.Y) != math.Float32bits(base.Y) {
		mask |= fieldY
	}
	if math.Float32bits(cur.VX) != math.Float32bits(base.VX) {
		mask |= fieldVX
	}
	if math.Float32bits(cur.VY) != math.Float32bits(base.VY) {
		mask |= fieldVY
	}
	if math.Float32bits(cur.Rotation) != math.Float32bits(base.Rotation) {
		mask |= fieldRotation
	}
	if cur.Flags != base.Flags {
		mask |= fieldFlags
	}
	if !bytes.Equal(cur.Props, base.Props) {
		mask |= fieldProps
	}
	return mask
}

func diffEntityMask(base, cur EntityState) uint16 {
	mask := diffComponentMask(base.ComponentState, cur.ComponentState)
	if cur.Owner != base.Owner {
		mask |= fieldOwner
	}
	return mask
}

func appendEntityFields(dst []byte, id EntityID, mask uint16, e EntityState) []byte {
	dst = binary.AppendUvarint(dst, uint64(id))
	dst = binary.LittleEndian.AppendUint16(dst, mask)
	if mask&fieldKind != 0 {
		dst = binary.AppendUvarint(dst, uint64(e.Kind))
	}
	if mask&fieldX != 0 {
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(e.X))
	}
	if mask&fieldY != 0 {
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(e.Y))
	}
	if mask&fieldVX != 0 {
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(e.VX))
	}
	if mask&fieldVY != 0 {
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(e.VY))
	}
	if mask&fieldRotation != 0 {
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(e.Rotation))
	}
	if mask&fieldFlags != 0 {
		dst = binary.AppendUvarint(dst, uint64(e.Flags))
	}
	if mask&fieldProps != 0 {
		dst = binary.AppendUvarint(dst, uint64(len(e.Props)))
		dst = append(dst, e.Props...)
	}
	if mask&fieldOwner != 0 {
		dst = binary.AppendUvarint(dst, uint64(e.Owner))
	}
	return dst
}

func readEntityFields(src []byte, base EntityState) (EntityID, EntityState, uint16, []byte, bool) {
	idVal, n := binary.Uvarint(src)
	if n <= 0 || idVal > math.MaxUint32 || len(src) < n+2 {
		return 0, EntityState{}, 0, nil, false
	}
	src = src[n:]
	mask := binary.LittleEndian.Uint16(src[:2])
	src = src[2:]
	if mask&^fieldMaskValid != 0 {
		return 0, EntityState{}, 0, nil, false
	}

	cur := base.Clone()
	cur.ID = EntityID(idVal)
	if mask&fieldKind != 0 {
		v, m := binary.Uvarint(src)
		if m <= 0 || v > math.MaxUint16 {
			return 0, EntityState{}, 0, nil, false
		}
		cur.Kind = uint16(v)
		src = src[m:]
	}
	if mask&fieldX != 0 {
		if len(src) < 4 {
			return 0, EntityState{}, 0, nil, false
		}
		cur.X = math.Float32frombits(binary.LittleEndian.Uint32(src[:4]))
		src = src[4:]
	}
	if mask&fieldY != 0 {
		if len(src) < 4 {
			return 0, EntityState{}, 0, nil, false
		}
		cur.Y = math.Float32frombits(binary.LittleEndian.Uint32(src[:4]))
		src = src[4:]
	}
	if mask&fieldVX != 0 {
		if len(src) < 4 {
			return 0, EntityState{}, 0, nil, false
		}
		cur.VX = math.Float32frombits(binary.LittleEndian.Uint32(src[:4]))
		src = src[4:]
	}
	if mask&fieldVY != 0 {
		if len(src) < 4 {
			return 0, EntityState{}, 0, nil, false
		}
		cur.VY = math.Float32frombits(binary.LittleEndian.Uint32(src[:4]))
		src = src[4:]
	}
	if mask&fieldRotation != 0 {
		if len(src) < 4 {
			return 0, EntityState{}, 0, nil, false
		}
		cur.Rotation = math.Float32frombits(binary.LittleEndian.Uint32(src[:4]))
		src = src[4:]
	}
	if mask&fieldFlags != 0 {
		v, m := binary.Uvarint(src)
		if m <= 0 || v > math.MaxUint32 {
			return 0, EntityState{}, 0, nil, false
		}
		cur.Flags = uint32(v)
		src = src[m:]
	}
	if mask&fieldProps != 0 {
		plen, m := binary.Uvarint(src)
		if m <= 0 || uint64(len(src)-m) < plen {
			return 0, EntityState{}, 0, nil, false
		}
		src = src[m:]
		if plen > 0 {
			cp := make([]byte, plen)
			copy(cp, src[:plen])
			cur.Props = cp
		} else {
			cur.Props = nil
		}
		src = src[plen:]
	}
	if mask&fieldOwner != 0 {
		v, m := binary.Uvarint(src)
		if m <= 0 || v > math.MaxUint32 {
			return 0, EntityState{}, 0, nil, false
		}
		cur.Owner = PeerID(v)
		src = src[m:]
	}
	return EntityID(idVal), cur, mask, src, true
}

func encodeFullSnapshot(epoch, tick uint32, entities map[EntityID]EntityState) []byte {
	return encodeFullSnapshotWithInputSeq(epoch, tick, 0, entities)
}

func encodeFullSnapshotWithInputSeq(epoch, tick, lastInputSeq uint32, entities map[EntityID]EntityState) []byte {
	ids := make([]EntityID, 0, len(entities))
	for id := range entities {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return encodeFullSnapshotIDs(epoch, tick, lastInputSeq, entities, ids)
}

func encodeFullSnapshotIDs(epoch, tick, lastInputSeq uint32, entities map[EntityID]EntityState, ids []EntityID) []byte {
	buf := make([]byte, 0, replHeaderSize+24+len(ids)*24)
	buf = appendReplHeader(buf, replMsgSnapshotFull, epoch)
	buf = binary.AppendUvarint(buf, uint64(tick))
	buf = binary.AppendUvarint(buf, uint64(lastInputSeq))
	buf = binary.AppendUvarint(buf, uint64(len(ids)))
	var zero EntityState
	for _, id := range ids {
		e := entities[id]
		mask := diffEntityMask(zero, e)
		buf = appendEntityFields(buf, id, mask, e)
	}
	return buf
}

// encodeFullSnapshotParts splits a full snapshot into parts of at most maxSize bytes, each holding whole entities in ascending ID order. An entity that does not fit in a part on its own, or a snapshot that needs more than maxSnapshotParts parts, returns ErrPayloadTooLarge.
func encodeFullSnapshotParts(epoch, tick uint32, entities map[EntityID]EntityState, maxSize int) ([][]byte, error) {
	return encodeFullSnapshotPartsWithInputSeq(epoch, tick, 0, entities, maxSize)
}

func encodeFullSnapshotPartsWithInputSeq(epoch, tick, lastInputSeq uint32, entities map[EntityID]EntityState, maxSize int) ([][]byte, error) {
	ids := make([]EntityID, 0, len(entities))
	for id := range entities {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return encodeFullSnapshotPartsIDs(epoch, tick, lastInputSeq, entities, ids, maxSize)
}

func encodeFullSnapshotPartsIDs(epoch, tick, lastInputSeq uint32, entities map[EntityID]EntityState, ids []EntityID, maxSize int) ([][]byte, error) {
	budget := maxSize - snapshotPartHeader
	type group struct {
		body  []byte
		count int
	}
	var groups []group
	var cur group
	var zero EntityState
	var scratch []byte
	for _, id := range ids {
		e := entities[id]
		scratch = appendEntityFields(scratch[:0], id, diffEntityMask(zero, e), e)
		if len(scratch) > budget {
			return nil, fmt.Errorf("%w: entity %d needs %d bytes, more than a %d-byte snapshot part holds", ErrPayloadTooLarge, id, len(scratch), maxSize)
		}
		if len(cur.body)+len(scratch) > budget {
			groups = append(groups, cur)
			cur = group{}
		}
		cur.body = append(cur.body, scratch...)
		cur.count++
	}
	if cur.count > 0 {
		groups = append(groups, cur)
	}
	if len(groups) > maxSnapshotParts {
		return nil, fmt.Errorf("%w: full snapshot needs %d parts, more than %d", ErrPayloadTooLarge, len(groups), maxSnapshotParts)
	}

	parts := make([][]byte, len(groups))
	for i, g := range groups {
		buf := make([]byte, 0, snapshotPartHeader+len(g.body))
		buf = appendReplHeader(buf, replMsgSnapshotFullPart, epoch)
		buf = binary.AppendUvarint(buf, uint64(tick))
		buf = binary.AppendUvarint(buf, uint64(i))
		buf = binary.AppendUvarint(buf, uint64(len(groups)))
		buf = binary.AppendUvarint(buf, uint64(lastInputSeq))
		buf = binary.AppendUvarint(buf, uint64(g.count))
		parts[i] = append(buf, g.body...)
	}
	return parts, nil
}

func (w *ServerWorld) encodeDeltaForPeer(tick, baselineTick, lastInputSeq uint32, baseline *serverSnapshot, peerID PeerID) []byte {
	despawns := w.deltaDespawns[:0]
	for i := range baseline.ents {
		id := baseline.ents[i].ID
		if _, ok := w.entities[id]; !ok {
			despawns = append(despawns, id)
		}
	}
	slices.Sort(despawns)

	updates := w.deltaUpdates[:0]
	var zero EntityState
	for id, cur := range w.entities {
		base, existed := baseline.get(id)
		if !existed {
			mask := diffEntityMask(zero, cur)
			updates = append(updates, encodedDeltaUpdate{id: id, mask: mask, ent: cur})
			continue
		}
		mask := diffEntityMask(base, cur)
		if peerID != 0 && cur.Owner == peerID && base.Owner == peerID {
			ownedMask := clientOwnedMaskFor(w.layouts, cur.Kind)
			if m := w.meta[id]; m != nil && m.hasCorrection && tickAfter(m.correctionTick, baselineTick) {
				mask |= ownedMask
			} else {
				mask &^= ownedMask
			}
		}
		if mask != 0 {
			updates = append(updates, encodedDeltaUpdate{id: id, mask: mask, ent: cur})
		}
	}
	slices.SortFunc(updates, func(a, b encodedDeltaUpdate) int {
		if a.id < b.id {
			return -1
		}
		if a.id > b.id {
			return 1
		}
		return 0
	})
	buf := encodeDeltaPacket(w.epoch, tick, baselineTick, lastInputSeq, despawns, updates)
	clear(updates)
	w.deltaDespawns = despawns[:0]
	w.deltaUpdates = updates[:0]
	return buf
}

// encodeDeltaSubset encodes a bitmask delta snapshot for peerID using sorted
// baseIDs (from baseSnap at baselineTick) and sorted curIDs (from w.entities at
// tick). IDs in baseIDs\curIDs become despawns; IDs in curIDs\baseIDs arrive
// with full state diffed from zero; IDs in both are diffed against baseSnap.
func (w *ServerWorld) encodeDeltaSubset(
	tick, baselineTick, lastInputSeq uint32,
	baseSnap *serverSnapshot,
	baseIDs, curIDs []EntityID,
	peerID PeerID,
) []byte {
	despawns := w.deltaDespawns[:0]
	updates := w.deltaUpdates[:0]
	var zero EntityState

	i, j := 0, 0
	for i < len(baseIDs) && j < len(curIDs) {
		bi, cj := baseIDs[i], curIDs[j]
		if bi < cj {
			despawns = append(despawns, bi)
			i++
		} else if cj < bi {
			cur := w.entities[cj]
			updates = append(updates, encodedDeltaUpdate{
				id:   cj,
				mask: diffEntityMask(zero, cur),
				ent:  cur,
			})
			j++
		} else {
			cur := w.entities[cj]
			base, existed := baseSnap.get(bi)
			if !existed {
				updates = append(updates, encodedDeltaUpdate{
					id:   cj,
					mask: diffEntityMask(zero, cur),
					ent:  cur,
				})
			} else {
				mask := diffEntityMask(base, cur)
				if peerID != 0 && cur.Owner == peerID && base.Owner == peerID {
					ownedMask := clientOwnedMaskFor(w.layouts, cur.Kind)
					if m := w.meta[cj]; m != nil && m.hasCorrection && tickAfter(m.correctionTick, baselineTick) {
						mask |= ownedMask
					} else {
						mask &^= ownedMask
					}
				}
				if mask != 0 {
					updates = append(updates, encodedDeltaUpdate{id: cj, mask: mask, ent: cur})
				}
			}
			i++
			j++
		}
	}
	for ; i < len(baseIDs); i++ {
		despawns = append(despawns, baseIDs[i])
	}
	for ; j < len(curIDs); j++ {
		cj := curIDs[j]
		cur := w.entities[cj]
		updates = append(updates, encodedDeltaUpdate{
			id:   cj,
			mask: diffEntityMask(zero, cur),
			ent:  cur,
		})
	}

	buf := encodeDeltaPacket(w.epoch, tick, baselineTick, lastInputSeq, despawns, updates)
	// Clear Props slice references in scratch buffer before retaining capacity.
	clear(updates)
	w.deltaDespawns = despawns[:0]
	w.deltaUpdates = updates[:0]
	return buf
}

func encodeDeltaSnapshot(epoch, tick, baselineTick uint32, baseline, current map[EntityID]EntityState) []byte {
	return encodeDeltaSnapshotFiltered(epoch, tick, baselineTick, 0, baseline, current, 0, nil, nil)
}

func encodeDeltaSnapshotWithInputSeq(epoch, tick, baselineTick, lastInputSeq uint32, baseline, current map[EntityID]EntityState) []byte {
	return encodeDeltaSnapshotFiltered(epoch, tick, baselineTick, lastInputSeq, baseline, current, 0, nil, nil)
}

func encodeDeltaSnapshotFiltered(epoch, tick, baselineTick, lastInputSeq uint32, baseline, current map[EntityID]EntityState, peerID PeerID, layouts *LayoutDocument, meta map[EntityID]*entityReplMeta) []byte {
	var despawns []EntityID
	for id := range baseline {
		if _, ok := current[id]; !ok {
			despawns = append(despawns, id)
		}
	}
	slices.Sort(despawns)

	var updates []encodedDeltaUpdate
	var zero EntityState
	for id, cur := range current {
		base, existed := baseline[id]
		if !existed {
			mask := diffEntityMask(zero, cur)
			updates = append(updates, encodedDeltaUpdate{id: id, mask: mask, ent: cur})
			continue
		}
		mask := diffEntityMask(base, cur)
		if peerID != 0 && cur.Owner == peerID && base.Owner == peerID {
			ownedMask := clientOwnedMaskFor(layouts, cur.Kind)
			if m := meta[id]; m != nil && m.hasCorrection && tickAfter(m.correctionTick, baselineTick) {
				mask |= ownedMask
			} else {
				mask &^= ownedMask
			}
		}
		if mask != 0 {
			updates = append(updates, encodedDeltaUpdate{id: id, mask: mask, ent: cur})
		}
	}
	slices.SortFunc(updates, func(a, b encodedDeltaUpdate) int {
		if a.id < b.id {
			return -1
		}
		if a.id > b.id {
			return 1
		}
		return 0
	})

	return encodeDeltaPacket(epoch, tick, baselineTick, lastInputSeq, despawns, updates)
}

func encodeDeltaPacket(epoch, tick, baselineTick, lastInputSeq uint32, despawns []EntityID, updates []encodedDeltaUpdate) []byte {
	buf := make([]byte, 0, replHeaderSize+24+len(despawns)*2+len(updates)*16)
	buf = appendReplHeader(buf, replMsgSnapshotDelta, epoch)
	buf = binary.AppendUvarint(buf, uint64(tick))
	buf = binary.AppendUvarint(buf, uint64(baselineTick))
	buf = binary.AppendUvarint(buf, uint64(lastInputSeq))
	buf = binary.AppendUvarint(buf, uint64(len(despawns)))
	for _, id := range despawns {
		buf = binary.AppendUvarint(buf, uint64(id))
	}
	buf = binary.AppendUvarint(buf, uint64(len(updates)))
	for _, u := range updates {
		buf = appendEntityFields(buf, u.id, u.mask, u.ent)
	}
	return buf
}

func encodeSnapshotAck(epoch, tick uint32) []byte {
	buf := make([]byte, 0, replHeaderSize+binary.MaxVarintLen32)
	buf = appendReplHeader(buf, replMsgSnapshotAck, epoch)
	buf = binary.AppendUvarint(buf, uint64(tick))
	return buf
}

func encodeOwnerUpdate(epoch, ackedTick, seq uint32, id EntityID, mask uint16, e EntityState) []byte {
	mask &^= fieldOwner
	buf := make([]byte, 0, replHeaderSize+3*binary.MaxVarintLen32+24+len(e.Props))
	buf = appendReplHeader(buf, replMsgOwnerUpdate, epoch)
	buf = binary.AppendUvarint(buf, uint64(ackedTick))
	buf = binary.AppendUvarint(buf, uint64(seq))
	return appendEntityFields(buf, id, mask, e)
}

func decodeOwnerUpdateBody(src []byte) (ackedTick, seq uint32, id EntityID, state EntityState, mask uint16, ok bool) {
	ackVal, n := binary.Uvarint(src)
	if n <= 0 || ackVal > math.MaxUint32 {
		return 0, 0, 0, EntityState{}, 0, false
	}
	src = src[n:]
	seqVal, m := binary.Uvarint(src)
	if m <= 0 || seqVal > math.MaxUint32 {
		return 0, 0, 0, EntityState{}, 0, false
	}
	src = src[m:]
	var zero EntityState
	entID, ent, entMask, rest, valid := readEntityFields(src, zero)
	if !valid || len(rest) != 0 {
		return 0, 0, 0, EntityState{}, 0, false
	}
	ent.Owner = 0
	return uint32(ackVal), uint32(seqVal), entID, ent, entMask &^ fieldOwner, true
}

type pendingPrediction struct {
	bySeq      bool
	seq        uint32
	targetTick uint32
	input      any
	apply      func(*EntityState, any)
}

type predictedTracker struct {
	state          EntityState
	lastTargetTick uint32
	pending        []pendingPrediction
	visualErrX     float32
	visualErrY     float32
	visualErrRot   float32
}

type entityExtrapState struct {
	active     bool
	converging bool
	startAt    float64
	poseX      float32
	poseY      float32
	poseRot    float32
	errX       float32
	errY       float32
	errRot     float32
}

const (
	defaultClientTickRate  = 60.0
	maxClockExtrapolateSec = 5.0
	arrivalWindowCap       = 32
)

type snapshotArrival struct {
	ext int64
	at  time.Time
}

// RenderTickOptions configures adaptive interpolation delay for ClientWorld.RenderTick.
type RenderTickOptions struct {
	// MinDelay is the minimum interpolation delay in ticks behind the snapshot stream (default 2 when <= 0).
	MinDelay float64
	// MaxDelay is the maximum interpolation delay in ticks (default 10 when <= 0; raised to at least MinDelay).
	MaxDelay float64
	// JitterMultiplier scales the measured arrival jitter (in ticks) added on top of MinDelay (default 2 when <= 0).
	JitterMultiplier float64
	// TickRate overrides the server tick rate in Hz used to convert RTT and jitter into ticks when > 0; zero uses ClientWorld's configured or estimated tick rate.
	TickRate float64
}

// ClientWorld receives authoritative snapshots from a ServerWorld, maintains a timed snapshot ring buffer for smooth interpolation, fires spawn/despawn hooks, and supports client-side prediction with automatic server reconciliation.
//
// A ClientWorld follows the server's replication epoch. A complete full snapshot of a new epoch means the server restarted: the client forgets every snapshot and prediction of the old epoch as Reset does, reporting each entity it knew through OnDespawn, and continues from the new one without the game calling Reset. A delta of a new epoch only makes the client ask for a full snapshot of it. Late snapshots of an epoch the client has left are ignored, unless that epoch sends 32 snapshots in a row with none of the current epoch between them: then it is the live one, and the client follows it again.
type ClientWorld struct {
	transport Transport
	serverID  PeerID

	// OnSpawn is invoked when a new entity first appears in an authoritative snapshot.
	OnSpawn func(EntityState)
	// OnDespawn is invoked when an entity disappears from an authoritative snapshot.
	OnDespawn func(EntityID)
	// OnOwnerChanged is invoked when an existing entity's Owner changes between
	// authoritative snapshots, in deterministic EntityID order.
	OnOwnerChanged func(id EntityID, prev, next PeerID)

	layouts    *LayoutDocument
	localOwned map[EntityID]EntityState
	publishSeq map[EntityID]uint32

	historyCap int
	snapshots  []worldSnapshot // ordered ascending by tick
	byTick     map[uint32]map[EntityID]EntityState
	hasLatest  bool
	latestTick uint32

	predicted             map[EntityID]*predictedTracker
	reconcileCfg          ReconciliationConfig
	interpCfg             InterpolationConfig
	extrapState           map[EntityID]*entityExtrapState
	nextInputSeq          uint32
	lastProcessedInputSeq uint32
	hasProcessedInputSeq  bool
	reconciliations       int
	lastReconcileError    float32
	// lastResyncTick is the tick of the last resync request, to space them out.
	lastResyncTick uint32
	hasResync      bool
	// assembly collects the parts of a split full snapshot.
	assembly *snapshotAssembly

	// epoch is the server's replication epoch the snapshots belong to, once hasEpoch.
	epoch        uint32
	hasEpoch     bool
	epochRetired bool
	hostRebound  bool
	// retired holds the epochs the client has left, oldest first, at most maxRetiredEpochs, so their late snapshots are ignored.
	retired []uint32
	// strays counts the snapshots of strayEpoch, an epoch other than the current one, received in a row with none of the current epoch between them.
	strayEpoch uint32
	strays     int
	// err is why the server's last replication message could not be used.
	err error

	// Server clock and adaptive interpolation delay state.
	clock           func() time.Time
	customClock     bool
	tickRate        float64
	estTickRate     float64
	arrivals        []snapshotArrival
	hasClock        bool
	clockExt        float64
	clockTime       time.Time
	lastArrivalExt  int64
	lastArrivalTime time.Time
	hasLastArrival  bool
	jitterSec       float64
	interpDelay     float64
	hasInterpDelay  bool
}

// maxRetiredEpochs bounds how many left epochs a ClientWorld remembers. A late snapshot travels for at most a few seconds, far less than 16 server restarts take.
const maxRetiredEpochs = 16

// epochRecoveryPackets is how many snapshots in a row a retired epoch must send, with none of the current epoch between them, before the client follows it again. Late packets of a finished run come in a short burst among the live run's packets; a run that keeps sending this many alone is the live one, which the client left by mistake because a late snapshot of an epoch it had never seen reached it after the live run's, or because a restarted server drew a retired epoch.
const epochRecoveryPackets = 32

// snapshotAssembly is a full snapshot whose parts are still arriving.
type snapshotAssembly struct {
	epoch        uint32
	tick         uint32
	lastInputSeq uint32
	got          []bool
	received     int
	entities     map[EntityID]EntityState
}

// NewClientWorld creates a replication client connected to serverID via transport.
func NewClientWorld(transport Transport, serverID PeerID) *ClientWorld {
	return &ClientWorld{
		transport:  transport,
		serverID:   serverID,
		localOwned: make(map[EntityID]EntityState),
		publishSeq: make(map[EntityID]uint32),
		historyCap: defaultSnapshotHistory,
		byTick:     make(map[uint32]map[EntityID]EntityState),
		predicted:  make(map[EntityID]*predictedTracker),
		clock:      defaultClockForTransport(transport),
	}
}

// SetClock sets the clock used by ServerTick and RenderTick. Passing nil restores the transport's default clock (LoopbackHub.Now for LoopbackTransport, time.Now otherwise).
func (c *ClientWorld) SetClock(now func() time.Time) {
	if now == nil {
		c.customClock = false
		c.clock = defaultClockForTransport(c.transport)
		return
	}
	c.customClock = true
	c.clock = now
}

// ServerID returns the authoritative server PeerID this ClientWorld accepts snapshots from.
func (c *ClientWorld) ServerID() PeerID {
	return c.serverID
}

// Rebind updates the authoritative server PeerID and optionally replaces the
// underlying Transport (when transport is non-nil), clearing any partial
// snapshot assembly and resync throttle while keeping the last rendered state
// intact until the new host's first full snapshot arrives. When serverID
// changes, the next full snapshot from the new host resets prior tick baselines
// cleanly without retiring the new host's epoch (supporting same-epoch split-brain
// resolution as well as incremented-epoch failover).
func (c *ClientWorld) Rebind(transport Transport, serverID PeerID) {
	if transport != nil {
		c.transport = transport
		if !c.customClock {
			c.clock = defaultClockForTransport(transport)
		}
	}
	if serverID != c.serverID {
		c.hostRebound = true
	}
	c.serverID = serverID
	c.assembly = nil
	c.hasResync = false
	c.lastResyncTick = 0
}

// RetireEpoch marks epoch as retired so stale or replayed snapshots carrying
// that epoch are rejected immediately, even before the first snapshot of a
// newer epoch arrives. Existing entities remain readable until a newer epoch's
// full snapshot commits.
func (c *ClientWorld) RetireEpoch(epoch uint32) {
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

// SetTickRate configures the expected server simulation tick rate in Hz used by ServerTick and RenderTick. Values <= 0, NaN, or Inf clear the fixed rate and return to estimating the rate from snapshot arrival intervals (defaulting to 60 Hz before enough snapshots arrive).
func (c *ClientWorld) SetTickRate(hz float64) {
	if math.IsNaN(hz) || math.IsInf(hz, 0) || hz <= 0 {
		c.tickRate = 0
		return
	}
	c.tickRate = hz
}

func (c *ClientWorld) now() time.Time {
	if c.clock != nil {
		return c.clock()
	}
	return time.Now()
}

func (c *ClientWorld) effectiveTickRate(override float64) float64 {
	if !math.IsNaN(override) && !math.IsInf(override, 0) && override > 0 {
		return override
	}
	if c.tickRate > 0 {
		return c.tickRate
	}
	if c.estTickRate > 0 {
		return c.estTickRate
	}
	return defaultClientTickRate
}

func (c *ClientWorld) linkRTT() (oneWaySec, rttVarSec float64) {
	lr, ok := c.transport.(LinkReporter)
	if !ok || lr == nil {
		return 0, 0
	}
	st, ok := lr.LinkStats(c.serverID)
	if !ok {
		return 0, 0
	}
	if st.RTT > 0 {
		v := 0.5 * st.RTT.Seconds()
		if !math.IsNaN(v) && !math.IsInf(v, 0) && v > 0 {
			oneWaySec = v
		}
	}
	if st.RTTVar > 0 {
		v := st.RTTVar.Seconds()
		if !math.IsNaN(v) && !math.IsInf(v, 0) && v > 0 {
			rttVarSec = v
		}
	}
	return oneWaySec, rttVarSec
}

func (c *ClientWorld) recordSnapshotArrival(ext int64) {
	now := c.now()
	if len(c.arrivals) == arrivalWindowCap {
		copy(c.arrivals, c.arrivals[1:])
		c.arrivals[len(c.arrivals)-1] = snapshotArrival{ext: ext, at: now}
	} else {
		c.arrivals = append(c.arrivals, snapshotArrival{ext: ext, at: now})
	}
	if c.tickRate <= 0 && len(c.arrivals) >= 2 {
		oldest := c.arrivals[0]
		newest := c.arrivals[len(c.arrivals)-1]
		deltaExt := float64(newest.ext - oldest.ext)
		deltaSec := newest.at.Sub(oldest.at).Seconds()
		if deltaExt >= 1 && deltaSec >= 0.05 {
			measured := deltaExt / deltaSec
			if !math.IsNaN(measured) && !math.IsInf(measured, 0) {
				measured = min(max(measured, 1.0), 1000.0)
				if c.estTickRate <= 0 {
					c.estTickRate = measured
				} else {
					c.estTickRate = 0.8*c.estTickRate + 0.2*measured
				}
			}
		}
	}

	rate := c.effectiveTickRate(0)
	if c.hasLastArrival {
		dtExt := float64(ext - c.lastArrivalExt)
		dtSec := now.Sub(c.lastArrivalTime).Seconds()
		if dtExt > 0 && dtSec >= 0 {
			expectedSec := dtExt / rate
			dev := math.Abs(dtSec - expectedSec)
			if dev > maxClockExtrapolateSec {
				dev = maxClockExtrapolateSec
			}
			c.jitterSec += (dev - c.jitterSec) * 0.2
		}
	}
	c.lastArrivalExt = ext
	c.lastArrivalTime = now
	c.hasLastArrival = true

	oneWaySec, _ := c.linkRTT()
	observedExt := float64(ext) + oneWaySec*rate
	if !c.hasClock {
		c.clockExt = observedExt
		c.clockTime = now
		c.hasClock = true
		return
	}
	dt := now.Sub(c.clockTime).Seconds()
	if dt < 0 {
		dt = 0
	}
	if dt > maxClockExtrapolateSec {
		dt = maxClockExtrapolateSec
	}
	predicted := c.clockExt + dt*rate
	err := observedExt - predicted
	snapThresh := max(8.0, 0.5*rate)
	if math.Abs(err) > snapThresh {
		c.clockExt = observedExt
	} else {
		next := predicted + 0.15*err
		if next < c.clockExt {
			next = c.clockExt
		}
		c.clockExt = next
	}
	c.clockTime = now
}

// ServerTick estimates the server's current simulation tick from snapshot arrival times and transport RTT. It returns 0 before the first snapshot arrives or after Reset.
func (c *ClientWorld) ServerTick() float64 {
	if !c.hasLatest || len(c.snapshots) == 0 {
		return 0
	}
	last := c.snapshots[len(c.snapshots)-1]
	if !c.hasClock {
		return float64(last.tick)
	}
	dt := c.now().Sub(c.clockTime).Seconds()
	if dt < 0 {
		dt = 0
	}
	if dt > maxClockExtrapolateSec {
		dt = maxClockExtrapolateSec
	}
	rate := c.effectiveTickRate(0)
	estExt := c.clockExt + dt*rate
	res := float64(last.tick) + (estExt - float64(last.ext))
	if math.IsNaN(res) || math.IsInf(res, 0) {
		return float64(last.tick)
	}
	return res
}

// RenderTick returns a render tick for ClientWorld.Interpolate whose interpolation delay behind the snapshot stream adapts to measured arrival jitter and transport RTT variance, clamped between opts.MinDelay and opts.MaxDelay ticks. It returns 0 before the first snapshot arrives or after Reset.
func (c *ClientWorld) RenderTick(opts RenderTickOptions) float64 {
	if !c.hasLatest || len(c.snapshots) == 0 {
		return 0
	}
	minDelay := opts.MinDelay
	if math.IsNaN(minDelay) || math.IsInf(minDelay, 0) || minDelay <= 0 {
		minDelay = 2.0
	}
	maxDelay := opts.MaxDelay
	if math.IsNaN(maxDelay) || math.IsInf(maxDelay, 0) || maxDelay <= 0 {
		maxDelay = max(10.0, minDelay)
	}
	if maxDelay < minDelay {
		maxDelay = minDelay
	}
	mult := opts.JitterMultiplier
	if math.IsNaN(mult) || math.IsInf(mult, 0) || mult <= 0 {
		mult = 2.0
	}
	clockRate := c.effectiveTickRate(0)
	rate := c.effectiveTickRate(opts.TickRate)
	oneWaySec, rttVarSec := c.linkRTT()
	jitterSec := max(c.jitterSec, rttVarSec)
	targetDelay := minDelay + mult*(jitterSec*rate)
	if math.IsNaN(targetDelay) || math.IsInf(targetDelay, 0) || targetDelay < minDelay {
		targetDelay = minDelay
	}
	if targetDelay > maxDelay {
		targetDelay = maxDelay
	}
	if !c.hasInterpDelay {
		c.interpDelay = targetDelay
		c.hasInterpDelay = true
	} else if targetDelay > c.interpDelay {
		c.interpDelay += (targetDelay - c.interpDelay) * 0.5
	} else {
		c.interpDelay += (targetDelay - c.interpDelay) * 0.1
	}
	if c.interpDelay < minDelay {
		c.interpDelay = minDelay
	}
	if c.interpDelay > maxDelay {
		c.interpDelay = maxDelay
	}
	snapshotTick := c.ServerTick() - oneWaySec*clockRate
	res := snapshotTick - c.interpDelay
	if math.IsNaN(res) || math.IsInf(res, 0) {
		return float64(c.latestTick) - minDelay
	}
	return res
}

// InterpolationDelay returns the current adaptive interpolation delay in ticks computed by RenderTick, or 0 before RenderTick has run or after Reset.
func (c *ClientWorld) InterpolationDelay() float64 {
	if c == nil || !c.hasInterpDelay {
		return 0
	}
	return c.interpDelay
}

// RenderView decomposes renderTick into the integer server tick and interpolation fraction in [0, 1) matching what Interpolate(renderTick) displays, handling uint32 tick wraparound and snapshot buffer bounds identically to Interpolate. Attach the returned tick and alpha to action inputs so a server-side lag compensator can reconstruct the exact view the player fired at. Returns (0, 0, false) before the first snapshot arrives or after Reset.
func (c *ClientWorld) RenderView(renderTick float64) (tick uint32, alpha float32, ok bool) {
	if c == nil || len(c.snapshots) == 0 {
		return 0, 0, false
	}
	last := c.snapshots[len(c.snapshots)-1]
	delta := math.Remainder(renderTick-float64(last.tick), 1<<32)
	if math.IsNaN(delta) {
		return last.tick, 0, true
	}
	at := float64(last.ext) + delta
	if at <= float64(c.snapshots[0].ext) {
		return c.snapshots[0].tick, 0, true
	}
	if at >= float64(last.ext) {
		return last.tick, 0, true
	}
	fl := math.Floor(at)
	frac := float32(at - fl)
	if frac < 0 {
		frac = 0
	}
	if frac >= 1 {
		fl += 1
		frac = 0
	}
	t := last.tick + uint32(int64(fl)-last.ext)
	return t, frac, true
}

// SetLayouts attaches a validated LayoutDocument so ClientWorld knows which
// ComponentState fields are client-owned when merging local published state
// with incoming server deltas. Passing nil clears the layouts.
func (c *ClientWorld) SetLayouts(doc *LayoutDocument) error {
	if doc != nil {
		if err := doc.Validate(); err != nil {
			return err
		}
	}
	c.layouts = doc
	return nil
}

func (c *ClientWorld) clientOwnedMask(kind uint16) uint16 {
	return clientOwnedMaskFor(c.layouts, kind)
}

// Owns reports whether this client is the current authoritative owner of id.
func (c *ClientWorld) Owns(id EntityID) bool {
	if !c.hasLatest || c.transport == nil {
		return false
	}
	local := c.transport.LocalID()
	if local == 0 {
		return false
	}
	e, ok := c.byTick[c.latestTick][id]
	return ok && e.Owner == local
}

// Publish sends localState for a client-owned entity to the server on
// ChannelUnreliable with the client's latest acknowledged tick and a monotonic
// sequence number (newest wins on the server). Returns false without sending if
// this client does not currently own id, has not received a snapshot yet, or
// the transport send fails.
func (c *ClientWorld) Publish(id EntityID, localState EntityState) bool {
	if !c.hasEpoch || c.epochRetired || c.hostRebound || !c.Owns(id) {
		return false
	}
	cur, ok := c.localOwned[id]
	if !ok {
		cur = c.byTick[c.latestTick][id]
	}
	ownedMask := c.clientOwnedMask(cur.Kind)
	next := cur.Clone()
	applyMaskedFields(&next, localState, ownedMask)
	next.ID = id
	next.Owner = cur.Owner

	if c.publishSeq == nil {
		c.publishSeq = make(map[EntityID]uint32)
	}
	seq := c.publishSeq[id] + 1
	c.publishSeq[id] = seq

	var zero ComponentState
	wireState := localState.Clone()
	wireState.ID = id
	wireState.Owner = 0
	sendMask := diffComponentMask(zero, wireState.ComponentState)
	payload := encodeOwnerUpdate(c.epoch, c.latestTick, seq, id, sendMask, wireState)
	if err := c.transport.Send(c.serverID, ChannelUnreliable, payload); err != nil {
		return false
	}
	if c.localOwned == nil {
		c.localOwned = make(map[EntityID]EntityState)
	}
	c.localOwned[id] = next
	delete(c.predicted, id)
	return true
}

// LatestTick returns the highest authoritative snapshot tick received so far.
func (c *ClientWorld) LatestTick() (uint32, bool) {
	return c.latestTick, c.hasLatest
}

// Epoch returns the server's replication epoch the client's snapshots belong to, and false before the first snapshot and after Reset.
func (c *ClientWorld) Epoch() (uint32, bool) {
	return c.epoch, c.hasEpoch
}

// Err returns why the server's last replication message could not be used, an error wrapping ErrReplicationVersion when the server speaks another version of the replication protocol, or nil. A game can show it and stop waiting for a world that will never arrive. It clears when a snapshot applies and on Reset.
func (c *ClientWorld) Err() error {
	return c.err
}

// Reset forgets every snapshot, partial snapshot and prediction and the server's epoch, as when the client joins a new match, and reports every entity the client knew through OnDespawn, in EntityID order. A restarted ServerWorld sends a new epoch, which the client follows without a Reset; a server that starts its tick count over in the same epoch, without SetEpoch, needs one, because snapshot ticks are compared in serial-number order and the client would drop every new snapshot as stale until the new ticks pass the old ones. The epochs the client has left stay ignored, as long as they send no more than a late burst. Reconciliations and LastReconcileError keep counting.
func (c *ClientWorld) Reset() {
	c.forget()
	c.epoch, c.hasEpoch, c.epochRetired, c.hostRebound = 0, false, false, false
	c.err = nil
}

// acceptEpoch reports whether a snapshot of epoch may be used: one of the current epoch, or of an epoch the client has not left. A retired epoch is refused until it has sent epochRecoveryPackets snapshots in a row with none of the current epoch between them, and is then taken off the retired list.
func (c *ClientWorld) acceptEpoch(epoch uint32) bool {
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
	if c.strays < epochRecoveryPackets {
		return false
	}
	c.retired = slices.Delete(c.retired, i, i+1)
	return true
}

// switchEpoch follows the server into epoch: it retires the previous epoch (when
// epoch actually changed) and forgets prior snapshots and predictions.
func (c *ClientWorld) switchEpoch(epoch uint32) {
	if c.hasEpoch {
		if c.epoch != epoch && !slices.Contains(c.retired, c.epoch) {
			if len(c.retired) == maxRetiredEpochs {
				c.retired = slices.Delete(c.retired, 0, 1)
			}
			c.retired = append(c.retired, c.epoch)
		}
		c.forget()
	}
	c.epoch, c.hasEpoch, c.epochRetired, c.hostRebound = epoch, true, false, false
	c.strays = 0
}

// forget drops every snapshot, partial snapshot and prediction and reports every known entity through OnDespawn, in EntityID order.
func (c *ClientWorld) forget() {
	var known []EntityID
	if c.hasLatest {
		for id := range c.byTick[c.latestTick] {
			known = append(known, id)
		}
	}
	c.snapshots = nil
	c.byTick = make(map[uint32]map[EntityID]EntityState)
	c.hasLatest, c.latestTick = false, 0
	c.predicted = make(map[EntityID]*predictedTracker)
	c.extrapState = nil
	c.nextInputSeq = 0
	c.lastProcessedInputSeq, c.hasProcessedInputSeq = 0, false
	c.localOwned = make(map[EntityID]EntityState)
	c.publishSeq = make(map[EntityID]uint32)
	c.lastResyncTick, c.hasResync = 0, false
	c.assembly = nil
	c.estTickRate = 0
	c.arrivals = nil
	c.hasClock, c.clockExt, c.clockTime = false, 0, time.Time{}
	c.hasLastArrival, c.lastArrivalExt, c.lastArrivalTime = false, 0, time.Time{}
	c.jitterSec = 0
	c.interpDelay, c.hasInterpDelay = 0, false
	if c.OnDespawn != nil {
		slices.Sort(known)
		for _, id := range known {
			c.OnDespawn(id)
		}
	}
}

// Entity returns the latest state of id: for an entity this client owns and has
// published locally, it returns the locally authored state merged with any
// server updates or corrections; otherwise it returns the latest authoritative
// snapshot state.
func (c *ClientWorld) Entity(id EntityID) (EntityState, bool) {
	if !c.hasLatest {
		return EntityState{}, false
	}
	if loc, ok := c.localOwned[id]; ok && c.Owns(id) {
		return loc.Clone(), true
	}
	latest := c.byTick[c.latestTick]
	e, ok := latest[id]
	if !ok {
		return EntityState{}, false
	}
	return e.Clone(), true
}

// Poll drains all pending snapshots from Transport, updates the ring buffer, triggers OnSpawn/OnOwnerChanged/OnDespawn callbacks, sends acknowledgments back to the server, and reconciles locally predicted entities. Returns the number of snapshots applied.
//
// A complete full snapshot of a new epoch makes the client follow the server into it, reporting every entity of the old epoch through OnDespawn first; a delta of a new epoch makes it ask the server for a full snapshot. Snapshots of epochs the client has left are ignored, as described on ClientWorld. A message of another version of the replication protocol sets Err, and the next snapshot that applies clears it.
func (c *ClientWorld) Poll() int {
	applied := 0
	for {
		pkt, ok := c.transport.Recv()
		if !ok {
			break
		}
		// Only the configured server is authoritative; anyone else cannot
		// inject snapshots.
		if pkt.From != c.serverID {
			continue
		}
		typ, version, epoch, body, status := readReplHeader(pkt.Payload)
		switch status {
		case replNotReplication:
			continue
		case replOtherVersion:
			if typ != replMsgSnapshotAck && typ != replMsgResync && typ != replMsgOwnerUpdate {
				c.err = replVersionError(pkt.From, version)
			}
			continue
		}
		var done bool
		switch typ {
		case replMsgSnapshotFull:
			done = c.acceptEpoch(epoch) && c.applyFull(epoch, body)
		case replMsgSnapshotDelta:
			done = c.acceptEpoch(epoch) && c.applyDelta(epoch, body)
		case replMsgSnapshotFullPart:
			done = c.acceptEpoch(epoch) && c.applyFullPart(epoch, body)
		}
		if done {
			applied++
		}
	}
	return applied
}

// resyncIntervalTicks spaces out resync requests so a burst of undeliverable
// deltas sends only one request.
const resyncIntervalTicks = 30

// requestResync asks the server for a full snapshot of epoch, at most once every resyncIntervalTicks ticks.
func (c *ClientWorld) requestResync(epoch, tick uint32) {
	if since := tick - c.lastResyncTick; c.hasResync && int32(since) >= 0 && since < resyncIntervalTicks {
		return
	}
	c.lastResyncTick, c.hasResync = tick, true
	_ = c.transport.Send(c.serverID, ChannelUnreliable, appendReplHeader(make([]byte, 0, replHeaderSize), replMsgResync, epoch))
}

// MaxEntitiesPerSnapshot bounds a full snapshot's entity count. The map is
// allocated before each entity is read, so a corrupt 3.8MB packet claiming a
// million entities would reserve hundreds of megabytes before failing (#546).
const MaxEntitiesPerSnapshot = 1 << 16

// applyFull applies a full snapshot of epoch. One of a new epoch is parsed whole before the client follows the server into that epoch, so a corrupt packet cannot wipe the world.
func (c *ClientWorld) applyFull(epoch uint32, src []byte) bool {
	tickVal, n := binary.Uvarint(src)
	if n <= 0 || tickVal > math.MaxUint32 {
		return false
	}
	src = src[n:]
	seqVal, m := binary.Uvarint(src)
	if m <= 0 || seqVal > math.MaxUint32 {
		return false
	}
	src = src[m:]
	tick := uint32(tickVal)
	lastInputSeq := uint32(seqVal)
	current := c.hasEpoch && epoch == c.epoch && !c.epochRetired && !c.hostRebound
	if current && c.hasLatest && !tickAfter(tick, c.latestTick) {
		return false
	}
	entities, ok := readFullEntities(src, MaxEntitiesPerSnapshot)
	if !ok {
		return false
	}
	if !current {
		c.switchEpoch(epoch)
	}
	c.commitSnapshot(tick, lastInputSeq, entities, nil)
	return true
}

// readFullEntities parses a full snapshot's entity count and entities, refusing more than limit entities.
func readFullEntities(src []byte, limit int) (map[EntityID]EntityState, bool) {
	count, n := binary.Uvarint(src)
	if n <= 0 {
		return nil, false
	}
	src = src[n:]
	// Every entity needs at least one byte of id and two of mask, so a count beyond the payload is a corrupt packet, not a reason to allocate a huge map.
	if count > uint64(len(src)/3) || count > uint64(limit) {
		return nil, false
	}

	entities := make(map[EntityID]EntityState, count)
	var zero EntityState
	for range count {
		id, ent, _, rest, ok := readEntityFields(src, zero)
		if !ok {
			return nil, false
		}
		src = rest
		entities[id] = ent
	}
	return entities, true
}

// applyFullPart adds one part of a split full snapshot of epoch and applies the snapshot once every part has arrived. Parts of an older tick of the same epoch than the one being assembled are ignored, and a newer tick or another epoch starts over, so a lost part costs one snapshot rather than stalling the client. The client follows the server into a new epoch only when its snapshot is complete.
func (c *ClientWorld) applyFullPart(epoch uint32, src []byte) bool {
	var hdr [4]uint64 // tick, index, total, lastInputSeq
	for i := range hdr {
		v, n := binary.Uvarint(src)
		if n <= 0 {
			return false
		}
		hdr[i] = v
		src = src[n:]
	}
	tick, index, total, lastInputSeq := uint32(hdr[0]), hdr[1], hdr[2], uint32(hdr[3])
	if total == 0 || total > maxSnapshotParts || index >= total || hdr[0] > math.MaxUint32 || hdr[3] > math.MaxUint32 {
		return false
	}
	current := c.hasEpoch && epoch == c.epoch && !c.epochRetired && !c.hostRebound
	if current && c.hasLatest && !tickAfter(tick, c.latestTick) {
		return false
	}
	a := c.assembly
	if a != nil && (a.epoch != epoch || a.tick != tick) {
		if a.epoch == epoch && tickAfter(a.tick, tick) {
			return false
		}
		a = nil
	}
	if a == nil {
		a = &snapshotAssembly{epoch: epoch, tick: tick, lastInputSeq: lastInputSeq, got: make([]bool, total), entities: make(map[EntityID]EntityState)}
		c.assembly = a
	}
	if uint64(len(a.got)) != total || a.lastInputSeq != lastInputSeq {
		// Parts of one tick that disagree on the count or input seq are corrupt; drop the whole snapshot.
		c.assembly = nil
		return false
	}
	if a.got[index] {
		return false
	}
	part, ok := readFullEntities(src, MaxEntitiesPerSnapshot-len(a.entities))
	if !ok {
		return false
	}
	for id, e := range part {
		a.entities[id] = e
	}
	a.got[index] = true
	a.received++
	if a.received < len(a.got) {
		return false
	}
	c.assembly = nil
	if !current {
		c.switchEpoch(epoch)
	}
	c.commitSnapshot(tick, a.lastInputSeq, a.entities, nil)
	return true
}

// applyDelta applies a delta snapshot of epoch. A delta of another epoch than the current one has no baseline the client holds, so it only asks the server for a full snapshot of that epoch.
func (c *ClientWorld) applyDelta(epoch uint32, src []byte) bool {
	tickVal, n := binary.Uvarint(src)
	if n <= 0 || tickVal > math.MaxUint32 {
		return false
	}
	src = src[n:]
	tick := uint32(tickVal)
	if !c.hasEpoch || epoch != c.epoch || c.epochRetired || c.hostRebound {
		c.requestResync(epoch, tick)
		return false
	}
	if c.hasLatest && !tickAfter(tick, c.latestTick) {
		return false
	}

	baseTickVal, n := binary.Uvarint(src)
	if n <= 0 || baseTickVal > math.MaxUint32 {
		return false
	}
	src = src[n:]
	baseTick := uint32(baseTickVal)

	seqVal, n := binary.Uvarint(src)
	if n <= 0 || seqVal > math.MaxUint32 {
		return false
	}
	src = src[n:]
	lastInputSeq := uint32(seqVal)

	base, ok := c.byTick[baseTick]
	if !ok {
		// Without the baseline this delta can never apply. Ask the server for a
		// full snapshot instead of dropping every later delta silently.
		c.requestResync(epoch, tick)
		return false
	}

	numDespawns, n := binary.Uvarint(src)
	if n <= 0 {
		return false
	}
	src = src[n:]
	if numDespawns > uint64(len(src)) {
		return false
	}

	despawns := make(map[EntityID]struct{}, numDespawns)
	for range numDespawns {
		idVal, m := binary.Uvarint(src)
		if m <= 0 {
			return false
		}
		src = src[m:]
		despawns[EntityID(idVal)] = struct{}{}
	}

	entities := make(map[EntityID]EntityState, len(base))
	for id, e := range base {
		if _, gone := despawns[id]; !gone {
			entities[id] = e.Clone()
		}
	}

	numUpdates, n := binary.Uvarint(src)
	if n <= 0 {
		return false
	}
	src = src[n:]

	deltaMasks := make(map[EntityID]uint16, min(int(numUpdates), len(src)/3))
	var zero EntityState
	for range numUpdates {
		// Peek entity ID first to locate baseline entity state.
		idVal, m := binary.Uvarint(src)
		if m <= 0 {
			return false
		}
		id := EntityID(idVal)
		baseEnt := zero
		if existing, exists := entities[id]; exists {
			baseEnt = existing
		}
		parsedID, ent, mask, rest, ok := readEntityFields(src, baseEnt)
		if !ok {
			return false
		}
		src = rest
		entities[parsedID] = ent
		deltaMasks[parsedID] = mask
	}

	c.commitSnapshot(tick, lastInputSeq, entities, deltaMasks)
	return true
}

func (c *ClientWorld) commitSnapshot(tick, lastInputSeq uint32, entities map[EntityID]EntityState, deltaMasks map[EntityID]uint16) {
	var prev map[EntityID]EntityState
	if c.hasLatest {
		prev = c.byTick[c.latestTick]
	}

	// Reconcile locally published owned entities: preserve echo-skipped owned
	// fields on deltas, apply any server corrections or server-only updates, and
	// clear local state on full snapshots, despawns, or lost ownership.
	var localID PeerID
	if c.transport != nil {
		localID = c.transport.LocalID()
	}
	for id, loc := range c.localOwned {
		auth, exists := entities[id]
		if !exists || localID == 0 || auth.Owner != localID || deltaMasks == nil {
			delete(c.localOwned, id)
			continue
		}
		dm := deltaMasks[id]
		ownedMask := c.clientOwnedMask(auth.Kind)
		keepMask := ownedMask &^ dm
		if keepMask != 0 {
			applyMaskedFields(&auth, loc, keepMask)
			entities[id] = auth
		}
		c.localOwned[id] = auth.Clone()
	}

	ext := int64(tick)
	if n := len(c.snapshots); n > 0 {
		last := c.snapshots[n-1]
		ext = last.ext + int64(int32(tick-last.tick))
	}
	c.snapshots = append(c.snapshots, worldSnapshot{tick: tick, ext: ext, entities: entities})
	c.byTick[tick] = entities
	if c.assembly != nil && !tickAfter(c.assembly.tick, tick) {
		c.assembly = nil
	}
	c.latestTick = tick
	c.hasLatest = true
	if lastInputSeq != 0 {
		if !c.hasProcessedInputSeq || tickAfter(lastInputSeq, c.lastProcessedInputSeq) {
			c.lastProcessedInputSeq = lastInputSeq
			c.hasProcessedInputSeq = true
		}
	}
	c.err = nil
	c.recordSnapshotArrival(ext)

	for len(c.snapshots) > c.historyCap {
		oldest := c.snapshots[0]
		c.snapshots = c.snapshots[1:]
		delete(c.byTick, oldest.tick)
	}

	// Fire OnSpawn / OnOwnerChanged / OnDespawn in deterministic EntityID order.
	if c.OnSpawn != nil {
		var spawned []EntityID
		for id := range entities {
			if _, existed := prev[id]; !existed {
				spawned = append(spawned, id)
			}
		}
		slices.Sort(spawned)
		for _, id := range spawned {
			c.OnSpawn(entities[id].Clone())
		}
	}
	if c.OnOwnerChanged != nil && prev != nil {
		var changed []EntityID
		for id, cur := range entities {
			if old, existed := prev[id]; existed && old.Owner != cur.Owner {
				changed = append(changed, id)
			}
		}
		slices.Sort(changed)
		for _, id := range changed {
			c.OnOwnerChanged(id, prev[id].Owner, entities[id].Owner)
		}
	}
	if c.OnDespawn != nil && prev != nil {
		var despawned []EntityID
		for id := range prev {
			if _, exists := entities[id]; !exists {
				despawned = append(despawned, id)
			}
		}
		slices.Sort(despawned)
		for _, id := range despawned {
			c.OnDespawn(id)
		}
	}

	if c.extrapState != nil && prev != nil {
		for id := range prev {
			if _, exists := entities[id]; !exists {
				delete(c.extrapState, id)
			}
		}
	}

	// Reconcile any locally predicted entities against the new authoritative state.
	c.reconcile(tick, c.lastProcessedInputSeq, c.hasProcessedInputSeq, prev, entities)

	// Acknowledge receipt to the server so subsequent snapshots use delta compression.
	_ = c.transport.Send(c.serverID, ChannelUnreliable, encodeSnapshotAck(c.epoch, tick))
}

// Predict applies a local input immediately to localEntity and buffers it for
// reconciliation when authoritative snapshots arrive.
//
// Predict prunes buffered inputs by snapshot tick; for server-authoritative
// games under RTT and jitter, prefer PredictInput together with
// ServerWorld.SetPeerInputSeq so inputs are acknowledged by sequence number.
func (c *ClientWorld) Predict(localEntity EntityID, input any, apply func(*EntityState, any)) {
	if apply == nil {
		return
	}
	tr := c.ensurePredictedTracker(localEntity)

	targetTick := tr.lastTargetTick + 1
	if c.hasLatest && !tickAfter(targetTick, c.latestTick) {
		targetTick = c.latestTick + 1
	}
	tr.lastTargetTick = targetTick
	c.appendPendingPrediction(tr, pendingPrediction{
		targetTick: targetTick,
		input:      input,
		apply:      apply,
	})
	apply(&tr.state, input)
}

// PredictedState returns the locally predicted state for id if active,
// falling back to the latest authoritative state.
func (c *ClientWorld) PredictedState(id EntityID) (EntityState, bool) {
	if tr, ok := c.predicted[id]; ok {
		return tr.state.Clone(), true
	}
	return c.Entity(id)
}

// PendingPredictions returns the number of unacknowledged predicted inputs buffered for id.
func (c *ClientWorld) PendingPredictions(id EntityID) int {
	if tr, ok := c.predicted[id]; ok {
		return len(tr.pending)
	}
	return 0
}

// Reconciliations returns the total number of client-side prediction reconciliations performed.
func (c *ClientWorld) Reconciliations() int {
	return c.reconciliations
}

// LastReconcileError returns the Euclidean position delta between the predicted
// state and reconciled state from the most recent reconciliation.
func (c *ClientWorld) LastReconcileError() float32 {
	return c.lastReconcileError
}

// Interpolate returns a sorted slice of entities interpolated at renderTick
// across the buffered authoritative snapshots (smoothly lerping X, Y, VX, VY,
// and shortest-arc Rotation, or using velocity-aware cubic Hermite
// interpolation when InterpolationConfig.Mode is SnapshotInterpolateHermite).
// When InterpolationConfig.MaxExtrapolationTicks > 0, render ticks beyond the
// latest snapshot dead-reckon moving entities up to that bound and converge
// smoothly once new snapshots arrive.
//
// renderTick is read relative to the latest snapshot's tick, modulo 2^32, so a render time computed from uint32 ticks keeps working across a tick counter wraparound.
func (c *ClientWorld) Interpolate(renderTick float64) []EntityState {
	return c.interpolate(renderTick, c.interpCfg.Mode == SnapshotInterpolateHermite)
}

// InterpolateHermite returns a sorted slice of entities interpolated at
// renderTick using velocity-aware cubic Hermite splines over X/Y and VX/VY
// (with shortest-arc Rotation). When InterpolationConfig.MaxExtrapolationTicks > 0,
// render ticks past the latest snapshot perform bounded extrapolation with
// smooth convergence when snapshots resume.
func (c *ClientWorld) InterpolateHermite(renderTick float64) []EntityState {
	return c.interpolate(renderTick, true)
}

func snapshotToSortedSlice(entities map[EntityID]EntityState) []EntityState {
	ids := make([]EntityID, 0, len(entities))
	for id := range entities {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	out := make([]EntityState, 0, len(ids))
	for _, id := range ids {
		out = append(out, entities[id].Clone())
	}
	return out
}

func lerp32(a, b, t float32) float32 {
	return a + (b-a)*t
}

func lerpAngle32(a, b, t float32) float32 {
	// Normalize in one step rather than by repeated subtraction, which would
	// spin almost forever on a huge or non-finite rotation.
	diff := math.Remainder(float64(b-a), 2*math.Pi)
	if math.IsNaN(diff) || math.IsInf(diff, 0) {
		return a
	}
	return a + float32(diff)*t
}
