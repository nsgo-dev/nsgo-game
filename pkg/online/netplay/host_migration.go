package netplay

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
	"time"
)

// HostMigrationVersion is the binary wire protocol version spoken by HostMigrator
// and EncodeCheckpoint / DecodeCheckpoint.
const HostMigrationVersion byte = 1

const (
	// DefaultMaxCheckpointSize is the default upper bound in bytes on an encoded
	// MigrationCheckpoint (4 MiB).
	DefaultMaxCheckpointSize = 4 << 20
	// DefaultMigrationPartSize is the default maximum payload size per fragmented
	// checkpoint wire message (48000 bytes, fitting RelayTransport, UDP, WebSocket,
	// and Loopback transports).
	DefaultMigrationPartSize = 48000
	// minMigrationPartSize is the smallest chunk size accepted for checkpoint splitting.
	minMigrationPartSize = 64
	// MaxMigrationRosterPeers caps the number of roster entries encoded in a checkpoint.
	MaxMigrationRosterPeers = 1024
	// MaxMigrationEndpointLen caps the UTF-8 byte length of RosterEntry.Endpoint.
	MaxMigrationEndpointLen = 256
	// MaxMigrationParts caps the number of wire chunks in one fragmented checkpoint.
	MaxMigrationParts = 1024
	// maxMigrationEvents caps queued unread MigrationEvents drained by NextEvent.
	maxMigrationEvents = 64

	// DefaultCheckpointInterval is how often the active host captures and replicates
	// an authoritative checkpoint when HostMigrationConfig.CheckpointInterval is zero.
	DefaultCheckpointInterval = 2 * time.Second
	// DefaultHeartbeatInterval is how often the active host sends liveness heartbeats
	// when HostMigrationConfig.HeartbeatInterval is zero.
	DefaultHeartbeatInterval = 500 * time.Millisecond
	// DefaultHostTimeout is how long a client waits without contact from the active
	// host before starting deterministic host failover.
	DefaultHostTimeout = 5 * time.Second
	// DefaultElectionTimeout is how long surviving peers wait for an elected candidate
	// to announce promotion before excluding it and re-electing the next peer.
	DefaultElectionTimeout = 2 * time.Second
)

var (
	// ErrCheckpointTooLarge reports an encoded or incoming MigrationCheckpoint
	// exceeding MaxCheckpointSize or MaxMigrationParts.
	ErrCheckpointTooLarge = errors.New("net: migration checkpoint exceeds size limit")
	// ErrInvalidCheckpoint reports a truncated, corrupted, or structurally invalid
	// MigrationCheckpoint wire payload.
	ErrInvalidCheckpoint = errors.New("net: invalid migration checkpoint")
	// ErrMigrationVersion reports a host migration message or checkpoint encoded
	// with a protocol version other than HostMigrationVersion.
	ErrMigrationVersion = errors.New("net: unsupported host migration protocol version")
	// ErrNoMigrationCandidate reports that no surviving peer is eligible to become host.
	ErrNoMigrationCandidate = errors.New("net: no surviving host candidate")
	// ErrNotMigrationHost reports a host-only operation invoked on a non-host peer.
	ErrNotMigrationHost = errors.New("net: peer is not the active migration host")
	// ErrMigrationEnded reports an operation on a HostMigrator whose session ended.
	ErrMigrationEnded = errors.New("net: host migration session has ended")
)

// ElectionPolicy selects how surviving peers deterministically elect the next host.
type ElectionPolicy uint8

const (
	// ElectJoinOrder elects the earliest-joined surviving peer in the ordered roster (default).
	ElectJoinOrder ElectionPolicy = iota
	// ElectLowestPeerID elects the surviving peer with the lowest non-zero PeerID.
	ElectLowestPeerID
	// ElectLowestRTT elects the surviving peer with the lowest host-observed RTT
	// carried in the checkpoint roster (positive RTT samples preferred over unsampled 0),
	// breaking ties deterministically by lowest PeerID.
	ElectLowestRTT
)

// String returns a human-readable name for p.
func (p ElectionPolicy) String() string {
	switch p {
	case ElectJoinOrder:
		return "join-order"
	case ElectLowestPeerID:
		return "lowest-peer-id"
	case ElectLowestRTT:
		return "lowest-rtt"
	default:
		return "unknown"
	}
}

// OwnershipPolicy controls how RestoreServerWorld handles entities owned by the
// departed host when a promoted successor restores authoritative world state.
type OwnershipPolicy uint8

const (
	// OwnershipReleaseToServer returns the departed host's client-owned entities
	// to server authority (Owner = 0), matching ServerWorld's disconnect behavior.
	OwnershipReleaseToServer OwnershipPolicy = iota
	// OwnershipTransferToNewHost reassigns the departed host's client-owned entities
	// to the newly promoted host's local player PeerID.
	OwnershipTransferToNewHost
	// OwnershipDespawn omits the departed host's client-owned entities from the
	// restored ServerWorld.
	OwnershipDespawn
)

// MigrationRole describes the local peer's current authority role.
type MigrationRole uint8

const (
	RoleClient MigrationRole = iota
	RoleHost
)

// MigrationState describes the lifecycle state of a HostMigrator.
type MigrationState uint8

const (
	// MigrationIdle indicates steady-state operation under an active host.
	MigrationIdle MigrationState = iota
	// MigrationElecting indicates the previous host departed or timed out and
	// surviving peers are awaiting promotion of the deterministically elected successor.
	MigrationElecting
	// MigrationPromoting indicates this peer is completing local host promotion.
	MigrationPromoting
	// MigrationEnded indicates the session ended cleanly (host left or no surviving candidates remain).
	MigrationEnded
)

// RosterEntry describes one participant in the ordered session roster carried by
// checkpoints so every surviving peer evaluates host election over identical data.
type RosterEntry struct {
	Peer      PeerID
	JoinSeq   uint32
	RTTMicros uint32
	Endpoint  string
}

// MigrationCheckpoint is an immutable snapshot of authoritative session state
// replicated by the active host so an elected successor can restore gameplay
// seamlessly with an incremented replication epoch.
type MigrationCheckpoint struct {
	Epoch         uint32
	Seq           uint32
	Tick          uint32
	Host          PeerID
	HostLocalPeer PeerID
	NextEntityID  EntityID
	Roster        []RosterEntry
	Entities      []EntityState
	RoomState     []byte
	SimState      []byte
}

// Clone returns a deep copy of cp with independent slices and entity Props buffers.
func (cp MigrationCheckpoint) Clone() MigrationCheckpoint {
	out := cp
	if len(cp.Roster) > 0 {
		out.Roster = make([]RosterEntry, len(cp.Roster))
		copy(out.Roster, cp.Roster)
	} else {
		out.Roster = nil
	}
	if len(cp.Entities) > 0 {
		out.Entities = make([]EntityState, len(cp.Entities))
		for i, e := range cp.Entities {
			out.Entities[i] = e.Clone()
		}
	} else {
		out.Entities = nil
	}
	if len(cp.RoomState) > 0 {
		out.RoomState = make([]byte, len(cp.RoomState))
		copy(out.RoomState, cp.RoomState)
	} else {
		out.RoomState = nil
	}
	if len(cp.SimState) > 0 {
		out.SimState = make([]byte, len(cp.SimState))
		copy(out.SimState, cp.SimState)
	} else {
		out.SimState = nil
	}
	return out
}

// ElectNextHost deterministically selects the next host from roster according to
// policy, skipping peer 0 and any peer present in excluded. Returns (0, false)
// when no eligible surviving peer remains.
func ElectNextHost(roster []RosterEntry, excluded map[PeerID]bool, policy ElectionPolicy) (PeerID, bool) {
	var best RosterEntry
	found := false
	for _, entry := range roster {
		if entry.Peer == 0 || excluded[entry.Peer] {
			continue
		}
		if !found || rosterEntryBetter(entry, best, policy) {
			best = entry
			found = true
		}
	}
	if !found {
		return 0, false
	}
	return best.Peer, true
}

func rosterEntryBetter(a, b RosterEntry, policy ElectionPolicy) bool {
	switch policy {
	case ElectLowestPeerID:
		return a.Peer < b.Peer
	case ElectLowestRTT:
		aHas := a.RTTMicros > 0
		bHas := b.RTTMicros > 0
		if aHas != bHas {
			return aHas
		}
		if a.RTTMicros != b.RTTMicros {
			return a.RTTMicros < b.RTTMicros
		}
		return a.Peer < b.Peer
	default: // ElectJoinOrder
		if a.JoinSeq != b.JoinSeq {
			return a.JoinSeq < b.JoinSeq
		}
		return a.Peer < b.Peer
	}
}

// EncodeCheckpoint serializes cp into a deterministic binary wire payload bounded
// by maxSize (DefaultMaxCheckpointSize when <= 0). It refuses invalid peers,
// duplicate roster or entity IDs, oversized endpoints, and payloads exceeding maxSize.
func EncodeCheckpoint(cp MigrationCheckpoint, maxSize int) ([]byte, error) {
	if maxSize <= 0 {
		maxSize = DefaultMaxCheckpointSize
	}
	if len(cp.Roster) > MaxMigrationRosterPeers {
		return nil, fmt.Errorf("%w: roster has %d peers (max %d)", ErrInvalidCheckpoint, len(cp.Roster), MaxMigrationRosterPeers)
	}
	if len(cp.Entities) > MaxEntitiesPerSnapshot {
		return nil, fmt.Errorf("%w: checkpoint has %d entities (max %d)", ErrInvalidCheckpoint, len(cp.Entities), MaxEntitiesPerSnapshot)
	}

	seenPeers := make(map[PeerID]struct{}, len(cp.Roster))
	for _, r := range cp.Roster {
		if r.Peer == 0 {
			return nil, fmt.Errorf("%w: zero peer ID in roster", ErrInvalidCheckpoint)
		}
		if _, dup := seenPeers[r.Peer]; dup {
			return nil, fmt.Errorf("%w: duplicate peer %d in roster", ErrInvalidCheckpoint, r.Peer)
		}
		if len(r.Endpoint) > MaxMigrationEndpointLen {
			return nil, fmt.Errorf("%w: endpoint for peer %d exceeds %d bytes", ErrInvalidCheckpoint, r.Peer, MaxMigrationEndpointLen)
		}
		seenPeers[r.Peer] = struct{}{}
	}

	entities := make([]EntityState, len(cp.Entities))
	copy(entities, cp.Entities)
	slices.SortFunc(entities, func(a, b EntityState) int {
		return cmp.Compare(a.ID, b.ID)
	})
	for i, e := range entities {
		if e.ID == 0 {
			return nil, fmt.Errorf("%w: zero entity ID in checkpoint", ErrInvalidCheckpoint)
		}
		if i > 0 && e.ID == entities[i-1].ID {
			return nil, fmt.Errorf("%w: duplicate entity ID %d in checkpoint", ErrInvalidCheckpoint, e.ID)
		}
	}

	// Quick lower-bound size check before allocating a huge buffer.
	if len(cp.RoomState) > maxSize || len(cp.SimState) > maxSize || len(cp.RoomState)+len(cp.SimState) > maxSize {
		return nil, ErrCheckpointTooLarge
	}

	est64 := uint64(1+6*4+16) + uint64(len(cp.Roster))*16 + uint64(len(entities))*24 + uint64(len(cp.RoomState)) + uint64(len(cp.SimState))
	est := int(min(est64, uint64(maxSize)))
	buf := make([]byte, 0, est)
	buf = append(buf, HostMigrationVersion)
	buf = binary.LittleEndian.AppendUint32(buf, cp.Epoch)
	buf = binary.LittleEndian.AppendUint32(buf, cp.Seq)
	buf = binary.LittleEndian.AppendUint32(buf, cp.Tick)
	buf = binary.LittleEndian.AppendUint32(buf, uint32(cp.Host))
	buf = binary.LittleEndian.AppendUint32(buf, uint32(cp.HostLocalPeer))
	buf = binary.LittleEndian.AppendUint32(buf, uint32(cp.NextEntityID))

	buf = binary.AppendUvarint(buf, uint64(len(cp.Roster)))
	for _, r := range cp.Roster {
		if len(r.Endpoint) > maxSize || len(buf)+12+len(r.Endpoint) > maxSize {
			return nil, ErrCheckpointTooLarge
		}
		buf = binary.LittleEndian.AppendUint32(buf, uint32(r.Peer))
		buf = binary.LittleEndian.AppendUint32(buf, r.JoinSeq)
		buf = binary.LittleEndian.AppendUint32(buf, r.RTTMicros)
		buf = binary.AppendUvarint(buf, uint64(len(r.Endpoint)))
		buf = append(buf, r.Endpoint...)
		if len(buf) > maxSize {
			return nil, ErrCheckpointTooLarge
		}
	}

	buf = binary.AppendUvarint(buf, uint64(len(entities)))
	var zero EntityState
	for _, e := range entities {
		if len(e.Props) > maxSize || len(buf)+len(e.Props) > maxSize {
			return nil, ErrCheckpointTooLarge
		}
		mask := diffEntityMask(zero, e)
		buf = appendEntityFields(buf, e.ID, mask, e)
		if len(buf) > maxSize {
			return nil, ErrCheckpointTooLarge
		}
	}

	buf = binary.AppendUvarint(buf, uint64(len(cp.RoomState)))
	if len(buf) > maxSize || len(cp.RoomState) > maxSize-len(buf) {
		return nil, ErrCheckpointTooLarge
	}
	buf = append(buf, cp.RoomState...)

	buf = binary.AppendUvarint(buf, uint64(len(cp.SimState)))
	if len(buf) > maxSize || len(cp.SimState) > maxSize-len(buf) {
		return nil, ErrCheckpointTooLarge
	}
	buf = append(buf, cp.SimState...)

	return buf, nil
}

// DecodeCheckpoint parses and validates a binary MigrationCheckpoint payload,
// strictly refusing oversized, truncated, corrupted, unsupported-version, or
// trailing-byte inputs, and returning independently owned slices.
func DecodeCheckpoint(data []byte, maxSize int) (MigrationCheckpoint, error) {
	if maxSize <= 0 {
		maxSize = DefaultMaxCheckpointSize
	}
	if len(data) > maxSize {
		return MigrationCheckpoint{}, ErrCheckpointTooLarge
	}
	const fixedHeader = 1 + 6*4
	if len(data) < fixedHeader {
		return MigrationCheckpoint{}, fmt.Errorf("%w: truncated header", ErrInvalidCheckpoint)
	}
	if data[0] != HostMigrationVersion {
		return MigrationCheckpoint{}, fmt.Errorf("%w: got version %d, want %d", ErrMigrationVersion, data[0], HostMigrationVersion)
	}
	cp := MigrationCheckpoint{
		Epoch:         binary.LittleEndian.Uint32(data[1:5]),
		Seq:           binary.LittleEndian.Uint32(data[5:9]),
		Tick:          binary.LittleEndian.Uint32(data[9:13]),
		Host:          PeerID(binary.LittleEndian.Uint32(data[13:17])),
		HostLocalPeer: PeerID(binary.LittleEndian.Uint32(data[17:21])),
		NextEntityID:  EntityID(binary.LittleEndian.Uint32(data[21:25])),
	}
	src := data[fixedHeader:]

	rosterCount, n := binary.Uvarint(src)
	if n <= 0 || rosterCount > MaxMigrationRosterPeers || rosterCount > uint64(len(src)/13) {
		return MigrationCheckpoint{}, fmt.Errorf("%w: invalid roster count", ErrInvalidCheckpoint)
	}
	src = src[n:]
	if rosterCount > 0 {
		cp.Roster = make([]RosterEntry, int(rosterCount))
		seenPeers := make(map[PeerID]struct{}, int(rosterCount))
		for i := range cp.Roster {
			if len(src) < 12 {
				return MigrationCheckpoint{}, fmt.Errorf("%w: truncated roster entry", ErrInvalidCheckpoint)
			}
			peer := PeerID(binary.LittleEndian.Uint32(src[0:4]))
			joinSeq := binary.LittleEndian.Uint32(src[4:8])
			rttMicros := binary.LittleEndian.Uint32(src[8:12])
			src = src[12:]
			if peer == 0 {
				return MigrationCheckpoint{}, fmt.Errorf("%w: zero peer ID in roster", ErrInvalidCheckpoint)
			}
			if _, dup := seenPeers[peer]; dup {
				return MigrationCheckpoint{}, fmt.Errorf("%w: duplicate peer %d in roster", ErrInvalidCheckpoint, peer)
			}
			seenPeers[peer] = struct{}{}

			epLen, m := binary.Uvarint(src)
			if m <= 0 || epLen > MaxMigrationEndpointLen || epLen > uint64(len(src)-m) {
				return MigrationCheckpoint{}, fmt.Errorf("%w: invalid roster endpoint", ErrInvalidCheckpoint)
			}
			src = src[m:]
			ep := string(src[:epLen])
			src = src[epLen:]
			cp.Roster[i] = RosterEntry{
				Peer:      peer,
				JoinSeq:   joinSeq,
				RTTMicros: rttMicros,
				Endpoint:  ep,
			}
		}
	}

	entCount, n := binary.Uvarint(src)
	if n <= 0 || entCount > MaxEntitiesPerSnapshot || entCount > uint64(len(src)/3) {
		return MigrationCheckpoint{}, fmt.Errorf("%w: invalid entity count", ErrInvalidCheckpoint)
	}
	src = src[n:]
	if entCount > 0 {
		cp.Entities = make([]EntityState, int(entCount))
		var zero EntityState
		for i := range cp.Entities {
			id, ent, _, rest, ok := readEntityFields(src, zero)
			if !ok || id == 0 {
				return MigrationCheckpoint{}, fmt.Errorf("%w: invalid entity entry", ErrInvalidCheckpoint)
			}
			if i > 0 && id <= cp.Entities[i-1].ID {
				return MigrationCheckpoint{}, fmt.Errorf("%w: non-ascending entity ID %d", ErrInvalidCheckpoint, id)
			}
			cp.Entities[i] = ent
			src = rest
		}
	}

	roomLen, n := binary.Uvarint(src)
	if n <= 0 || roomLen > uint64(len(src)-n) {
		return MigrationCheckpoint{}, fmt.Errorf("%w: truncated room state", ErrInvalidCheckpoint)
	}
	src = src[n:]
	if roomLen > 0 {
		cp.RoomState = make([]byte, int(roomLen))
		copy(cp.RoomState, src[:roomLen])
		src = src[roomLen:]
	}

	simLen, n := binary.Uvarint(src)
	if n <= 0 || simLen > uint64(len(src)-n) {
		return MigrationCheckpoint{}, fmt.Errorf("%w: truncated sim state", ErrInvalidCheckpoint)
	}
	src = src[n:]
	if simLen > 0 {
		cp.SimState = make([]byte, int(simLen))
		copy(cp.SimState, src[:simLen])
		src = src[simLen:]
	}

	if len(src) != 0 {
		return MigrationCheckpoint{}, fmt.Errorf("%w: %d trailing bytes", ErrInvalidCheckpoint, len(src))
	}
	return cp, nil
}

// Wire framing for HostMigrator messages sent on ChannelReliableOrdered.
//
//	header:         versionType(1) epoch(4 LE)
//	heartbeat:      header tick(4 LE) host(4 LE)
//	checkpointPart: header seq(4 LE) partIdx(2 LE) partTotal(2 LE) chunk...
//	handover:       header nextEpoch(4 LE) targetHost(4 LE) flags(1)
//	hostClaim:      header prevHost(4 LE) checkpointSeq(4 LE) tick(4 LE) flags(1)
//	claimAck:       header
const (
	migMsgHeartbeat      byte = 1
	migMsgCheckpointPart byte = 2
	migMsgHandover       byte = 3
	migMsgHostClaim      byte = 4
	migMsgClaimAck       byte = 5

	migHeaderSize         = 5
	migHeartbeatSize      = migHeaderSize + 8
	migCheckpointPartHead = migHeaderSize + 8
	migHandoverSize       = migHeaderSize + 9
	migHostClaimSize      = migHeaderSize + 13

	handoverOldHostLeaving byte = 1 << 0
	handoverOldHostStaying byte = 1 << 1

	claimFlagGraceful     byte = 1 << 0
	claimFlagPrevHostLeft byte = 1 << 1
)

type migHeaderStatus uint8

const (
	migNotMigration migHeaderStatus = iota
	migOtherVersion
	migCurrent
)

func appendMigHeader(dst []byte, typ byte, epoch uint32) []byte {
	dst = append(dst, (HostMigrationVersion<<4)|typ)
	return binary.LittleEndian.AppendUint32(dst, epoch)
}

func readMigHeader(b []byte) (typ byte, version int, epoch uint32, body []byte, status migHeaderStatus) {
	if len(b) == 0 {
		return 0, 0, 0, nil, migNotMigration
	}
	typ, version = b[0]&0x0f, int(b[0]>>4)
	if typ < migMsgHeartbeat || typ > migMsgClaimAck {
		return 0, 0, 0, nil, migNotMigration
	}
	if version != int(HostMigrationVersion) {
		return typ, version, 0, nil, migOtherVersion
	}
	if len(b) < migHeaderSize {
		return 0, 0, 0, nil, migNotMigration
	}
	return typ, version, binary.LittleEndian.Uint32(b[1:migHeaderSize]), b[migHeaderSize:], migCurrent
}

func encodeMigHeartbeat(epoch, tick uint32, host PeerID) []byte {
	buf := make([]byte, 0, migHeartbeatSize)
	buf = appendMigHeader(buf, migMsgHeartbeat, epoch)
	buf = binary.LittleEndian.AppendUint32(buf, tick)
	buf = binary.LittleEndian.AppendUint32(buf, uint32(host))
	return buf
}

func encodeMigHandover(epoch, nextEpoch uint32, target PeerID, flags byte) []byte {
	buf := make([]byte, 0, migHandoverSize)
	buf = appendMigHeader(buf, migMsgHandover, epoch)
	buf = binary.LittleEndian.AppendUint32(buf, nextEpoch)
	buf = binary.LittleEndian.AppendUint32(buf, uint32(target))
	buf = append(buf, flags)
	return buf
}

func encodeMigHostClaim(newEpoch uint32, prevHost PeerID, cpSeq, tick uint32, flags byte) []byte {
	buf := make([]byte, 0, migHostClaimSize)
	buf = appendMigHeader(buf, migMsgHostClaim, newEpoch)
	buf = binary.LittleEndian.AppendUint32(buf, uint32(prevHost))
	buf = binary.LittleEndian.AppendUint32(buf, cpSeq)
	buf = binary.LittleEndian.AppendUint32(buf, tick)
	buf = append(buf, flags)
	return buf
}

func encodeMigClaimAck(epoch uint32) []byte {
	return appendMigHeader(make([]byte, 0, migHeaderSize), migMsgClaimAck, epoch)
}

func encodeMigCheckpointParts(epoch, seq uint32, blob []byte, partSize int) ([][]byte, error) {
	if partSize < minMigrationPartSize {
		partSize = minMigrationPartSize
	}
	chunkCap := partSize
	count := max(1, (len(blob)+chunkCap-1)/chunkCap)
	if count > MaxMigrationParts {
		return nil, ErrCheckpointTooLarge
	}
	out := make([][]byte, count)
	for i := range count {
		start := i * chunkCap
		end := min(start+chunkCap, len(blob))
		chunk := blob[start:end]
		msg := make([]byte, 0, migCheckpointPartHead+len(chunk))
		msg = appendMigHeader(msg, migMsgCheckpointPart, epoch)
		msg = binary.LittleEndian.AppendUint32(msg, seq)
		msg = binary.LittleEndian.AppendUint16(msg, uint16(i))
		msg = binary.LittleEndian.AppendUint16(msg, uint16(count))
		msg = append(msg, chunk...)
		out[i] = msg
	}
	return out, nil
}

type checkpointAssembly struct {
	epoch      uint32
	seq        uint32
	parts      [][]byte
	received   int
	totalBytes int
}

// MigrationPromotion describes a local promotion to authoritative host.
type MigrationPromotion struct {
	OldHost      PeerID
	OldHostLocal PeerID
	NewHost      PeerID
	OldEpoch     uint32
	NewEpoch     uint32
	Checkpoint   MigrationCheckpoint
	Graceful     bool
	// PrevHostLeft is true when the previous host departed (LeaveGracefully or abrupt
	// disconnect) and false when the previous host transferred authority via TransferHost
	// while remaining in the match as a client.
	PrevHostLeft   bool
	SurvivingPeers []PeerID
}

// MigrationHandover describes a completed host change observed by a client
// (or by a former host that stepped down).
type MigrationHandover struct {
	OldHost         PeerID
	NewHost         PeerID
	OldEpoch        uint32
	NewEpoch        uint32
	Checkpoint      MigrationCheckpoint
	Graceful        bool
	NewHostEndpoint string
}

// MigrationEventKind classifies events returned by HostMigrator.NextEvent.
type MigrationEventKind uint8

const (
	MigrationEventCheckpoint MigrationEventKind = iota + 1
	MigrationEventElecting
	MigrationEventPromoted
	MigrationEventHostChanged
	MigrationEventStepDown
	MigrationEventEnded
)

// MigrationEvent is a lifecycle notification queued for HostMigrator.NextEvent.
type MigrationEvent struct {
	Kind       MigrationEventKind
	OldHost    PeerID
	NewHost    PeerID
	OldEpoch   uint32
	NewEpoch   uint32
	Candidate  PeerID
	Graceful   bool
	Checkpoint *MigrationCheckpoint
	Err        error
}

// MigrationStats reports cumulative host migration counters and diagnostics.
type MigrationStats struct {
	CheckpointsSent       uint64
	CheckpointsReceived   uint64
	CheckpointsRejected   uint64
	ElectionsStarted      uint64
	Reelections           uint64
	Promotions            uint64
	HandoversCompleted    uint64
	StaleMessagesRejected uint64
	MalformedMessages     uint64
}

// HostMigrationConfig configures a HostMigrator.
type HostMigrationConfig struct {
	// Transport carries migration control packets and checkpoints
	// (typically router.Sub(KindHostMigration)).
	Transport Transport
	// LocalID overrides Transport.LocalID() when non-zero.
	LocalID PeerID
	// InitialHost is the PeerID of the initial authoritative host.
	// When zero, defaults to LocalID if InitialRoster is empty, or the first entry
	// in InitialRoster.
	InitialHost PeerID
	// HostLocalPeer identifies the hosting player's PeerID when ListenHost.LocalID()
	// differs from ListenHost.ServerID(). Zero means the host's local player shares InitialHost.
	HostLocalPeer PeerID
	// InitialEpoch is the starting replication epoch (1 when zero).
	InitialEpoch uint32
	// InitialRoster optionally seeds the initial ordered peer roster in join order.
	InitialRoster []PeerID
	// LocalEndpoint optionally advertises this peer's dialable address in
	// RosterEntry.Endpoint for direct-socket ListenHost failover.
	LocalEndpoint string

	// ElectionPolicy selects how surviving peers elect the next host (default ElectJoinOrder).
	ElectionPolicy ElectionPolicy
	// OwnershipPolicy selects how RestoreServerWorld handles entities owned by the
	// departed host (default OwnershipReleaseToServer).
	OwnershipPolicy OwnershipPolicy

	// CheckpointInterval controls periodic checkpoint broadcasts from the active host.
	// Zero uses DefaultCheckpointInterval (2s); negative disables periodic timer-driven
	// checkpoints so callers trigger CheckpointNow manually.
	CheckpointInterval time.Duration
	// HeartbeatInterval controls periodic host liveness heartbeats.
	// Zero uses DefaultHeartbeatInterval (500ms); negative disables heartbeats.
	HeartbeatInterval time.Duration
	// HostTimeout controls how long a client waits without contact from the host before
	// starting failover. Zero uses DefaultHostTimeout (5s); negative disables timeout-based
	// failover (relying on transport peer removal or ReportHostDisconnected).
	HostTimeout time.Duration
	// ElectionTimeout controls how long surviving peers wait for an elected candidate
	// to claim host authority before excluding it and re-electing. Zero uses
	// DefaultElectionTimeout (2s).
	ElectionTimeout time.Duration

	// MaxCheckpointSize caps encoded and decoded checkpoint payloads (default DefaultMaxCheckpointSize).
	MaxCheckpointSize int
	// MaxPartSize caps each wire fragment's chunk payload (default DefaultMigrationPartSize).
	MaxPartSize int

	// Now supplies the clock for timers; nil uses the transport's default clock
	// (LoopbackHub.Now for LoopbackTransport, time.Now otherwise).
	Now func() time.Time

	// ServerWorld optionally attaches the active ServerWorld for automatic entity
	// checkpointing on the host.
	ServerWorld *ServerWorld
	// CaptureRoomState optionally captures serialized room state bytes on the host
	// during periodic and graceful checkpoints.
	CaptureRoomState func() []byte
	// CaptureSimState optionally captures serialized application or SimState bytes
	// on the host during periodic and graceful checkpoints.
	CaptureSimState func() []byte

	// Callbacks are invoked synchronously from Poll, Step, LeaveGracefully, or
	// TransferHost without holding internal locks, so callbacks may safely invoke
	// HostMigrator methods such as RestoreServerWorld and RebindClientWorld.
	OnCheckpoint  func(MigrationCheckpoint)
	OnPromote     func(MigrationPromotion)
	OnHostChanged func(MigrationHandover)
	OnEnded       func(error)
}

// HostMigrator coordinates authoritative state checkpointing, deterministic next-host
// election, graceful host handover, and abrupt disconnect failover for player-hosted
// ListenHost and P2P/RelayTransport sessions.
//
// Inspection getters and roster/metric setters are mutex-guarded for concurrent use.
// When a ServerWorld or CaptureRoomState/CaptureSimState callback is attached on the
// host, drive Step, CheckpointNow, LeaveGracefully, TransferHost, and RestoreServerWorld
// from the same game-loop goroutine that owns the ServerWorld (ServerWorld is not
// safe for concurrent access).
type HostMigrator struct {
	mu sync.Mutex

	transport       Transport
	localID         PeerID
	host            PeerID
	hostLocalPeer   PeerID
	localEndpoint   string
	role            MigrationRole
	state           MigrationState
	electionPolicy  ElectionPolicy
	ownershipPolicy OwnershipPolicy

	epoch                uint32
	prevEpoch            uint32
	hasPrevEpoch         bool
	currentEpochGraceful bool
	lastPromotePrevLeft  bool
	lastClaimMsg         []byte
	cpSeq                uint32
	lastTick             uint32

	checkpointInterval time.Duration
	heartbeatInterval  time.Duration
	hostTimeout        time.Duration
	electionTimeout    time.Duration
	maxCheckpointSize  int
	maxPartSize        int

	now         func() time.Time
	customClock bool

	world            *ServerWorld
	captureRoomState func() []byte
	captureSimState  func() []byte

	onCheckpoint  func(MigrationCheckpoint)
	onPromote     func(MigrationPromotion)
	onHostChanged func(MigrationHandover)
	onEnded       func(error)

	nextJoinSeq  uint32
	roster       []RosterEntry
	rttOverrides map[PeerID]uint32
	rosterDirty  bool

	seenPeers        map[PeerID]bool
	hostDisconnected bool
	lastHostContact  time.Time
	hasHostContact   bool
	lastHeartbeatAt  time.Time
	lastCheckpointAt time.Time

	excluded          map[PeerID]bool
	candidate         PeerID
	electionBaseEpoch uint32
	electionRound     uint32
	electionStartedAt time.Time
	gracefulPending   bool
	gracefulPrevLeft  bool

	latest    MigrationCheckpoint
	hasLatest bool
	assembly  *checkpointAssembly

	ackedPeers map[PeerID]bool
	events     fifo[MigrationEvent]
	stats      MigrationStats
}

// NewHostMigrator creates a HostMigrator configured by cfg.
func NewHostMigrator(cfg HostMigrationConfig) *HostMigrator {
	localID := cfg.LocalID
	if localID == 0 && cfg.Transport != nil {
		localID = cfg.Transport.LocalID()
	}
	epoch := cfg.InitialEpoch
	if epoch == 0 {
		epoch = 1
	}
	initialHost := cfg.InitialHost
	if initialHost == 0 {
		if len(cfg.InitialRoster) > 0 {
			for _, p := range cfg.InitialRoster {
				if p != 0 {
					initialHost = p
					break
				}
			}
		}
		if initialHost == 0 {
			initialHost = localID
		}
	}
	hostLocal := cfg.HostLocalPeer
	if hostLocal == 0 {
		hostLocal = initialHost
	}

	nowFn := cfg.Now
	customClock := nowFn != nil
	if nowFn == nil {
		nowFn = defaultClockForTransport(cfg.Transport)
	}

	cpInt := cfg.CheckpointInterval
	if cpInt == 0 {
		cpInt = DefaultCheckpointInterval
	}
	hbInt := cfg.HeartbeatInterval
	if hbInt == 0 {
		hbInt = DefaultHeartbeatInterval
	}
	hostTO := cfg.HostTimeout
	if hostTO == 0 {
		hostTO = DefaultHostTimeout
	}
	elecTO := cfg.ElectionTimeout
	if elecTO <= 0 {
		elecTO = DefaultElectionTimeout
	}
	maxCP := cfg.MaxCheckpointSize
	if maxCP <= 0 {
		maxCP = DefaultMaxCheckpointSize
	}
	maxPart := cfg.MaxPartSize
	if maxPart <= 0 {
		maxPart = DefaultMigrationPartSize
	}
	if maxPart < minMigrationPartSize {
		maxPart = minMigrationPartSize
	}

	role := RoleClient
	if localID != 0 && localID == initialHost {
		role = RoleHost
	}

	m := &HostMigrator{
		transport:           cfg.Transport,
		localID:             localID,
		host:                initialHost,
		hostLocalPeer:       hostLocal,
		localEndpoint:       clampEndpoint(cfg.LocalEndpoint),
		role:                role,
		state:               MigrationIdle,
		electionPolicy:      cfg.ElectionPolicy,
		ownershipPolicy:     cfg.OwnershipPolicy,
		epoch:               epoch,
		lastPromotePrevLeft: true,
		checkpointInterval:  cpInt,
		heartbeatInterval:   hbInt,
		hostTimeout:         hostTO,
		electionTimeout:     elecTO,
		maxCheckpointSize:   maxCP,
		maxPartSize:         maxPart,
		now:                 nowFn,
		customClock:         customClock,
		world:               cfg.ServerWorld,
		captureRoomState:    cfg.CaptureRoomState,
		captureSimState:     cfg.CaptureSimState,
		onCheckpoint:        cfg.OnCheckpoint,
		onPromote:           cfg.OnPromote,
		onHostChanged:       cfg.OnHostChanged,
		onEnded:             cfg.OnEnded,
		rttOverrides:        make(map[PeerID]uint32),
		seenPeers:           make(map[PeerID]bool),
		excluded:            make(map[PeerID]bool),
		ackedPeers:          make(map[PeerID]bool),
	}

	for _, p := range cfg.InitialRoster {
		if p == 0 || m.inRosterLocked(p) || len(m.roster) >= MaxMigrationRosterPeers {
			continue
		}
		ep := ""
		if p == localID {
			ep = m.localEndpoint
		}
		m.nextJoinSeq++
		m.roster = append(m.roster, RosterEntry{
			Peer:     p,
			JoinSeq:  m.nextJoinSeq,
			Endpoint: ep,
		})
	}
	if initialHost != 0 && !m.inRosterLocked(initialHost) && len(m.roster) < MaxMigrationRosterPeers {
		m.nextJoinSeq++
		ep := ""
		if initialHost == localID {
			ep = m.localEndpoint
		}
		m.roster = append(m.roster, RosterEntry{
			Peer:     initialHost,
			JoinSeq:  m.nextJoinSeq,
			Endpoint: ep,
		})
	}
	if localID != 0 && !m.inRosterLocked(localID) && len(m.roster) < MaxMigrationRosterPeers {
		m.nextJoinSeq++
		m.roster = append(m.roster, RosterEntry{
			Peer:     localID,
			JoinSeq:  m.nextJoinSeq,
			Endpoint: m.localEndpoint,
		})
	}

	m.lastHostContact = m.clockLocked()
	m.hasHostContact = true
	return m
}

func clampEndpoint(ep string) string {
	if len(ep) <= MaxMigrationEndpointLen {
		return ep
	}
	return ep[:MaxMigrationEndpointLen]
}

func (m *HostMigrator) clockLocked() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

// Role returns whether this peer is currently RoleHost or RoleClient.
func (m *HostMigrator) Role() MigrationRole {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.role
}

// IsHost reports whether this peer is currently the active authoritative host.
func (m *HostMigrator) IsHost() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.role == RoleHost && m.state == MigrationIdle
}

// State returns the current lifecycle state of the migrator.
func (m *HostMigrator) State() MigrationState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

// LocalID returns this peer's PeerID.
func (m *HostMigrator) LocalID() PeerID {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.localID
}

// HostID returns the PeerID of the currently recognized authoritative host.
func (m *HostMigrator) HostID() PeerID {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.host
}

// Epoch returns the current replication/migration epoch.
func (m *HostMigrator) Epoch() uint32 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.epoch
}

// Candidate returns the currently elected host candidate while State() == MigrationElecting, or 0.
func (m *HostMigrator) Candidate() PeerID {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.candidate
}

// Roster returns a copy of the ordered session roster.
func (m *HostMigrator) Roster() []RosterEntry {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]RosterEntry, len(m.roster))
	copy(out, m.roster)
	return out
}

// LatestCheckpoint returns a deep copy of the latest authoritative checkpoint, or false if none has been captured or received yet.
func (m *HostMigrator) LatestCheckpoint() (MigrationCheckpoint, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.hasLatest {
		return MigrationCheckpoint{}, false
	}
	return m.latest.Clone(), true
}

// Stats returns cumulative migration metrics.
func (m *HostMigrator) Stats() MigrationStats {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stats
}

// AckedPeers returns the sorted PeerIDs of remote peers that acknowledged this
// peer's latest host claim.
func (m *HostMigrator) AckedPeers() []PeerID {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]PeerID, 0, len(m.ackedPeers))
	for p := range m.ackedPeers {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

// NextEvent pops the next queued MigrationEvent without blocking.
func (m *HostMigrator) NextEvent() (MigrationEvent, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.events.pop()
}

// AttachServerWorld attaches (or clears, with nil) the live ServerWorld used to
// capture authoritative entity snapshots on the active host.
func (m *HostMigrator) AttachServerWorld(w *ServerWorld) {
	m.mu.Lock()
	m.world = w
	m.mu.Unlock()
}

// RebindTransport replaces the Transport used by HostMigrator (for example after
// a direct-socket client dials a newly promoted ListenHost).
func (m *HostMigrator) RebindTransport(tx Transport) {
	m.mu.Lock()
	m.transport = tx
	if tx != nil && !m.customClock {
		m.now = defaultClockForTransport(tx)
	}
	if tx != nil {
		clear(m.seenPeers)
		for _, p := range tx.Peers() {
			if p != 0 {
				m.seenPeers[p] = true
			}
		}
		m.lastHostContact = m.clockLocked()
	}
	m.mu.Unlock()
}

// SetPeerEndpoint updates the advertised dial endpoint for peer in the roster.
func (m *HostMigrator) SetPeerEndpoint(peer PeerID, endpoint string) {
	if peer == 0 {
		return
	}
	endpoint = clampEndpoint(endpoint)
	m.mu.Lock()
	defer m.mu.Unlock()
	if peer == m.localID {
		m.localEndpoint = endpoint
	}
	for i := range m.roster {
		if m.roster[i].Peer == peer {
			if m.roster[i].Endpoint != endpoint {
				m.roster[i].Endpoint = endpoint
				m.rosterDirty = true
			}
			return
		}
	}
}

// SetPeerRTT sets an explicit host-observed RTT for peer (used by ElectLowestRTT)
// in addition to automatic LinkReporter sampling.
func (m *HostMigrator) SetPeerRTT(peer PeerID, rtt time.Duration) {
	if peer == 0 {
		return
	}
	var us uint32
	if rtt > 0 {
		v := rtt.Microseconds()
		if v > math.MaxUint32 {
			v = math.MaxUint32
		}
		if v == 0 {
			v = 1
		}
		us = uint32(v)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rttOverrides[peer] = us
	for i := range m.roster {
		if m.roster[i].Peer == peer {
			m.roster[i].RTTMicros = us
			return
		}
	}
}

// AddRosterPeer explicitly adds peer to the ordered roster if not already present
// and below MaxMigrationRosterPeers.
func (m *HostMigrator) AddRosterPeer(peer PeerID, endpoint string) {
	if peer == 0 {
		return
	}
	endpoint = clampEndpoint(endpoint)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.inRosterLocked(peer) || len(m.roster) >= MaxMigrationRosterPeers {
		return
	}
	m.nextJoinSeq++
	m.roster = append(m.roster, RosterEntry{
		Peer:      peer,
		JoinSeq:   m.nextJoinSeq,
		RTTMicros: m.rttOverrides[peer],
		Endpoint:  endpoint,
	})
	m.rosterDirty = true
}

// RemoveRosterPeer removes peer from the ordered roster.
func (m *HostMigrator) RemoveRosterPeer(peer PeerID) {
	if peer == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.removeFromRosterLocked(peer) {
		m.rosterDirty = true
	}
}

// ReportHostDisconnected notifies the migrator that the connection to the active
// host was lost (for example when a direct client transport enters ConnDisconnected),
// triggering immediate election on the next Step.
func (m *HostMigrator) ReportHostDisconnected() {
	m.mu.Lock()
	if m.role == RoleClient && m.state == MigrationIdle {
		m.hostDisconnected = true
	}
	m.mu.Unlock()
}

// ReportPeerLeft notifies the migrator that peer has left the session. On a client
// observing the active host leave, this triggers immediate failover on the next Step;
// during an election, if peer is the current candidate, it triggers immediate re-election.
func (m *HostMigrator) ReportPeerLeft(peer PeerID) {
	if peer == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state == MigrationEnded {
		return
	}
	if m.role == RoleHost && m.state == MigrationIdle {
		if peer != m.localID && m.removeFromRosterLocked(peer) {
			m.rosterDirty = true
		}
		return
	}
	if m.state == MigrationIdle && (peer == m.host || (m.hostLocalPeer != 0 && peer == m.hostLocalPeer)) {
		m.hostDisconnected = true
		return
	}
	if m.state == MigrationElecting && peer != m.localID {
		m.excluded[peer] = true
	}
}

// RestoreServerWorld restores authoritative entities and NextEntityID from cp into
// w, applies HostMigrator's OwnershipPolicy to entities owned by departed peers
// (skipped when the previous host transferred authority via TransferHost while
// staying in the match, and never applied to the new host's own entities), and
// sets w's epoch to HostMigrator.Epoch().
func (m *HostMigrator) RestoreServerWorld(w *ServerWorld, cp MigrationCheckpoint) error {
	if w == nil {
		return fmt.Errorf("%w: nil ServerWorld", ErrInvalidCheckpoint)
	}
	m.mu.Lock()
	epoch := m.epoch
	policy := m.ownershipPolicy
	localID := m.localID
	newOwner := m.hostLocalPeer
	if newOwner == 0 {
		newOwner = m.localID
	}
	prevLeft := m.lastPromotePrevLeft
	rosterSet := make(map[PeerID]bool, len(m.roster))
	for _, r := range m.roster {
		if r.Peer != 0 {
			rosterSet[r.Peer] = true
		}
	}
	m.mu.Unlock()

	oldHost := cp.Host
	oldHostLocal := cp.HostLocalPeer
	if oldHostLocal == 0 {
		oldHostLocal = oldHost
	}
	restored := applyOwnershipPolicy(cp.Entities, oldHost, oldHostLocal, localID, newOwner, rosterSet, prevLeft, policy)
	w.Restore(restored, cp.NextEntityID)
	w.SetEpoch(epoch)
	return nil
}

func applyOwnershipPolicy(entities []EntityState, oldHost, oldHostLocal, localID, newOwner PeerID, rosterSet map[PeerID]bool, prevLeft bool, policy OwnershipPolicy) []EntityState {
	if oldHostLocal == 0 {
		oldHostLocal = oldHost
	}
	isDepartedOwner := func(owner PeerID) bool {
		if !prevLeft || owner == 0 || owner == localID || owner == newOwner {
			return false
		}
		if owner == oldHost || owner == oldHostLocal {
			return true
		}
		return len(rosterSet) > 0 && !rosterSet[owner]
	}
	out := make([]EntityState, 0, len(entities))
	for _, e := range entities {
		if e.ID == 0 {
			continue
		}
		ec := e.Clone()
		if isDepartedOwner(ec.Owner) {
			switch policy {
			case OwnershipTransferToNewHost:
				ec.Owner = newOwner
			case OwnershipDespawn:
				continue
			default: // OwnershipReleaseToServer
				ec.Owner = 0
			}
		}
		out = append(out, ec)
	}
	return out
}

// RebindClientWorld rebinds c to HostMigrator's current host (and optional new
// transport when non-nil). When the epoch advanced, it retires the previous
// epoch so stale old-epoch snapshots are rejected immediately; on a same-epoch
// split-brain handover it rebinds without retiring the winning host's epoch.
func (m *HostMigrator) RebindClientWorld(c *ClientWorld, transport Transport) error {
	if c == nil {
		return fmt.Errorf("%w: nil ClientWorld", ErrInvalidCheckpoint)
	}
	m.mu.Lock()
	host := m.host
	epoch := m.epoch
	hasPrev := m.hasPrevEpoch
	prevEpoch := m.prevEpoch
	m.mu.Unlock()

	if hasPrev && prevEpoch != epoch {
		c.RetireEpoch(prevEpoch)
	}
	c.Rebind(transport, host)
	return nil
}

// CheckpointNow captures the current authoritative state on the host, updates
// LatestCheckpoint, and broadcasts it to all remote peers on ChannelReliableOrdered.
func (m *HostMigrator) CheckpointNow(tick uint32) (MigrationCheckpoint, error) {
	m.mu.Lock()
	if m.state == MigrationEnded {
		m.mu.Unlock()
		return MigrationCheckpoint{}, ErrMigrationEnded
	}
	if m.role != RoleHost || m.state != MigrationIdle {
		m.mu.Unlock()
		return MigrationCheckpoint{}, ErrNotMigrationHost
	}
	world, capRoom, capSim := m.world, m.captureRoomState, m.captureSimState
	m.mu.Unlock()

	ext := captureExternalState(world, capRoom, capSim)

	m.mu.Lock()
	if m.state == MigrationEnded {
		m.mu.Unlock()
		return MigrationCheckpoint{}, ErrMigrationEnded
	}
	if m.role != RoleHost || m.state != MigrationIdle {
		m.mu.Unlock()
		return MigrationCheckpoint{}, ErrNotMigrationHost
	}
	cp, err := m.finalizeAndBroadcastLocked(tick, ext)
	m.mu.Unlock()
	if err != nil {
		return MigrationCheckpoint{}, err
	}
	return cp.Clone(), nil
}

// PublishCheckpoint validates and broadcasts a caller-constructed checkpoint on
// the active host, updating LatestCheckpoint.
func (m *HostMigrator) PublishCheckpoint(cp MigrationCheckpoint) error {
	m.mu.Lock()
	if m.state == MigrationEnded {
		m.mu.Unlock()
		return ErrMigrationEnded
	}
	if m.role != RoleHost || m.state != MigrationIdle {
		m.mu.Unlock()
		return ErrNotMigrationHost
	}
	cp = cp.Clone()
	cp.Epoch = m.epoch
	m.cpSeq++
	cp.Seq = m.cpSeq
	if cp.Host == 0 {
		cp.Host = m.host
	}
	if cp.HostLocalPeer == 0 {
		cp.HostLocalPeer = m.hostLocalPeer
	}
	if len(cp.Roster) == 0 {
		cp.Roster = slices.Clone(m.roster)
	}
	err := m.broadcastCheckpointLocked(cp)
	m.mu.Unlock()
	return err
}

// LeaveGracefully flushes a final authoritative checkpoint at tick, elects the
// next host deterministically, transmits a graceful handover notice on
// ChannelReliableOrdered so zero ticks of state are lost, and marks the local
// migrator MigrationEnded. Callers may then close ListenHost with
// CloseWithReason(ReasonHostMigrating).
func (m *HostMigrator) LeaveGracefully(tick uint32) (PeerID, error) {
	m.mu.Lock()
	if m.state == MigrationEnded {
		m.mu.Unlock()
		return 0, ErrMigrationEnded
	}
	if m.role != RoleHost || m.state != MigrationIdle {
		m.mu.Unlock()
		return 0, ErrNotMigrationHost
	}
	world, capRoom, capSim := m.world, m.captureRoomState, m.captureSimState
	m.mu.Unlock()

	ext := captureExternalState(world, capRoom, capSim)

	m.mu.Lock()
	if m.state == MigrationEnded {
		m.mu.Unlock()
		return 0, ErrMigrationEnded
	}
	if m.role != RoleHost || m.state != MigrationIdle {
		m.mu.Unlock()
		return 0, ErrNotMigrationHost
	}
	m.syncHostRosterLocked()
	excluded := map[PeerID]bool{m.host: true}
	if m.hostLocalPeer != 0 {
		excluded[m.hostLocalPeer] = true
	}
	target, ok := ElectNextHost(m.roster, excluded, m.electionPolicy)
	if !ok {
		m.state = MigrationEnded
		m.pushEventLocked(MigrationEvent{Kind: MigrationEventEnded, OldHost: m.host, OldEpoch: m.epoch, Err: ErrNoMigrationCandidate})
		onEnded := m.onEnded
		m.mu.Unlock()
		if onEnded != nil {
			onEnded(ErrNoMigrationCandidate)
		}
		return 0, ErrNoMigrationCandidate
	}

	if _, err := m.finalizeAndBroadcastLocked(tick, ext); err != nil {
		m.mu.Unlock()
		return 0, err
	}
	nextEpoch := m.epoch + 1
	msg := encodeMigHandover(m.epoch, nextEpoch, target, handoverOldHostLeaving)
	m.sendToRemotePeersLocked(msg)

	oldHost := m.host
	oldEpoch := m.epoch
	m.state = MigrationEnded
	m.lastClaimMsg = nil
	m.pushEventLocked(MigrationEvent{
		Kind:     MigrationEventEnded,
		OldHost:  oldHost,
		NewHost:  target,
		OldEpoch: oldEpoch,
		NewEpoch: nextEpoch,
		Graceful: true,
	})
	m.mu.Unlock()
	return target, nil
}

// TransferHost performs a graceful host handoff to target (or the deterministically
// elected next host when target == 0) while keeping the current host in the match
// as a regular client. It flushes a final checkpoint at tick, sends the handover
// notice on ChannelReliableOrdered, and transitions the local migrator to
// MigrationElecting awaiting target's HostClaim at epoch+1.
func (m *HostMigrator) TransferHost(tick uint32, target PeerID) (PeerID, error) {
	m.mu.Lock()
	if m.state == MigrationEnded {
		m.mu.Unlock()
		return 0, ErrMigrationEnded
	}
	if m.role != RoleHost || m.state != MigrationIdle {
		m.mu.Unlock()
		return 0, ErrNotMigrationHost
	}
	world, capRoom, capSim := m.world, m.captureRoomState, m.captureSimState
	m.mu.Unlock()

	ext := captureExternalState(world, capRoom, capSim)

	m.mu.Lock()
	if m.state == MigrationEnded {
		m.mu.Unlock()
		return 0, ErrMigrationEnded
	}
	if m.role != RoleHost || m.state != MigrationIdle {
		m.mu.Unlock()
		return 0, ErrNotMigrationHost
	}
	m.syncHostRosterLocked()
	excluded := map[PeerID]bool{m.host: true}
	if m.hostLocalPeer != 0 {
		excluded[m.hostLocalPeer] = true
	}
	if target == 0 {
		var ok bool
		target, ok = ElectNextHost(m.roster, excluded, m.electionPolicy)
		if !ok {
			m.mu.Unlock()
			return 0, ErrNoMigrationCandidate
		}
	} else {
		if excluded[target] || !m.inRosterLocked(target) {
			m.mu.Unlock()
			return 0, ErrUnknownPeer
		}
	}

	if _, err := m.finalizeAndBroadcastLocked(tick, ext); err != nil {
		m.mu.Unlock()
		return 0, err
	}
	nextEpoch := m.epoch + 1
	msg := encodeMigHandover(m.epoch, nextEpoch, target, handoverOldHostStaying)
	m.sendToRemotePeersLocked(msg)

	oldHost := m.host
	oldEpoch := m.epoch
	m.role = RoleClient
	m.state = MigrationElecting
	m.candidate = target
	m.electionBaseEpoch = oldEpoch
	m.electionRound = 1
	m.electionStartedAt = m.clockLocked()
	m.gracefulPending = true
	m.gracefulPrevLeft = false
	m.lastClaimMsg = nil
	clear(m.excluded)
	clear(m.ackedPeers)
	m.pushEventLocked(MigrationEvent{
		Kind:      MigrationEventStepDown,
		OldHost:   oldHost,
		NewHost:   target,
		OldEpoch:  oldEpoch,
		NewEpoch:  nextEpoch,
		Candidate: target,
		Graceful:  true,
	})
	m.mu.Unlock()
	return target, nil
}

type pendingCallbacks struct {
	checkpoints []MigrationCheckpoint
	promotions  []MigrationPromotion
	handovers   []MigrationHandover
	ended       []error
}

func (cb *pendingCallbacks) fire(m *HostMigrator) {
	for _, cp := range cb.checkpoints {
		if m.onCheckpoint != nil {
			m.onCheckpoint(cp)
		}
	}
	for _, p := range cb.promotions {
		if m.onPromote != nil {
			m.onPromote(p)
		}
	}
	for _, h := range cb.handovers {
		if m.onHostChanged != nil {
			m.onHostChanged(h)
		}
	}
	for _, err := range cb.ended {
		if m.onEnded != nil {
			m.onEnded(err)
		}
	}
}

// Poll drains all pending host migration messages from Transport, validating
// versions, epochs, and senders, reassembling fragmented checkpoints, and driving
// handovers and host claims. Returns the number of valid messages processed.
func (m *HostMigrator) Poll() int {
	var cbs pendingCallbacks
	processed := 0

	m.mu.Lock()
	tx := m.transport
	if tx == nil || m.state == MigrationEnded {
		m.mu.Unlock()
		return 0
	}
	for {
		if m.state == MigrationEnded {
			break
		}
		pkt, ok := tx.Recv()
		if !ok {
			break
		}
		if m.handlePacketLocked(pkt, &cbs) {
			processed++
		}
	}
	m.mu.Unlock()

	cbs.fire(m)
	return processed
}

// Step runs Poll, maintains host roster/heartbeats/periodic checkpoints on the
// host, and monitors host liveness and election timeouts on surviving clients.
func (m *HostMigrator) Step(tick uint32) error {
	m.Poll()

	var cbs pendingCallbacks
	var retErr error

	m.mu.Lock()
	if m.state == MigrationEnded {
		m.mu.Unlock()
		return nil
	}
	m.lastTick = tick
	now := m.clockLocked()

	var livePeers []PeerID
	var liveSet map[PeerID]bool
	if m.transport != nil {
		livePeers = m.transport.Peers()
		liveSet = make(map[PeerID]bool, len(livePeers))
		for _, p := range livePeers {
			if p != 0 {
				liveSet[p] = true
				m.seenPeers[p] = true
			}
		}
	}

	var needCapture bool
	var world *ServerWorld
	var capRoom, capSim func() []byte

	switch {
	case m.role == RoleHost && m.state == MigrationIdle:
		m.syncHostRosterWithLiveLocked(livePeers, liveSet)
		if m.heartbeatInterval > 0 && (m.lastHeartbeatAt.IsZero() || now.Sub(m.lastHeartbeatAt) >= m.heartbeatInterval) {
			m.sendToRemotePeersLocked(encodeMigHeartbeat(m.epoch, tick, m.host))
			// Re-send our latest HostClaim to remote roster peers that have not yet
			// acknowledged this epoch, so peers whose transport membership notification
			// lagged behind the initial claim converge promptly without waiting for ElectionTimeout.
			if len(m.lastClaimMsg) > 0 {
				m.resendUnackedClaimLocked()
			}
			m.lastHeartbeatAt = now
		}
		if m.rosterDirty || (m.checkpointInterval > 0 && (m.lastCheckpointAt.IsZero() || now.Sub(m.lastCheckpointAt) >= m.checkpointInterval)) {
			needCapture = true
			world, capRoom, capSim = m.world, m.captureRoomState, m.captureSimState
		}

	case m.role == RoleClient && m.state == MigrationIdle:
		hostGone := liveSet != nil && m.host != 0 && m.seenPeers[m.host] && !liveSet[m.host]
		hostTimedOut := m.hostTimeout > 0 && m.hasHostContact && now.Sub(m.lastHostContact) >= m.hostTimeout
		if hostGone || hostTimedOut || m.hostDisconnected {
			m.hostDisconnected = false
			m.beginFailoverLocked(now, false, true, &cbs)
		}

	case m.state == MigrationElecting:
		if m.candidate == m.localID {
			m.promoteLocked(now, m.electionBaseEpoch+m.electionRound, m.gracefulPending, m.gracefulPrevLeft, &cbs)
		} else {
			candGone := liveSet != nil && m.candidate != 0 && m.seenPeers[m.candidate] && !liveSet[m.candidate]
			candExcluded := m.candidate != 0 && m.excluded[m.candidate]
			candTimedOut := m.electionTimeout > 0 && now.Sub(m.electionStartedAt) >= m.electionTimeout
			if candGone || candExcluded || candTimedOut {
				if m.candidate != 0 {
					m.excluded[m.candidate] = true
				}
				m.electionRound++
				m.stats.Reelections++
				m.selectCandidateLocked(now, liveSet, &cbs)
			}
		}
	}
	m.mu.Unlock()

	if needCapture {
		ext := captureExternalState(world, capRoom, capSim)
		m.mu.Lock()
		if m.role == RoleHost && m.state == MigrationIdle {
			if _, err := m.finalizeAndBroadcastLocked(tick, ext); err != nil {
				retErr = err
			} else {
				m.rosterDirty = false
				m.lastCheckpointAt = m.clockLocked()
			}
		}
		m.mu.Unlock()
	}

	cbs.fire(m)
	return retErr
}

func (m *HostMigrator) handlePacketLocked(pkt Packet, cbs *pendingCallbacks) bool {
	typ, _, epoch, body, status := readMigHeader(pkt.Payload)
	switch status {
	case migNotMigration:
		m.stats.MalformedMessages++
		return false
	case migOtherVersion:
		m.stats.MalformedMessages++
		return false
	}

	now := m.clockLocked()
	switch typ {
	case migMsgHeartbeat:
		if len(body) != migHeartbeatSize-migHeaderSize {
			m.stats.MalformedMessages++
			return false
		}
		tick := binary.LittleEndian.Uint32(body[0:4])
		hostID := PeerID(binary.LittleEndian.Uint32(body[4:8]))
		if tickBefore(epoch, m.epoch) || m.role != RoleClient || m.state != MigrationIdle || pkt.From != m.host || hostID != m.host {
			m.stats.StaleMessagesRejected++
			return false
		}
		if tickAfter(epoch, m.epoch) {
			m.stats.StaleMessagesRejected++
			return false
		}
		m.lastHostContact = now
		m.hasHostContact = true
		m.lastTick = tick
		return true

	case migMsgCheckpointPart:
		return m.handleCheckpointPartLocked(pkt.From, epoch, body, now, cbs)

	case migMsgHandover:
		return m.handleHandoverLocked(pkt.From, epoch, body, now, cbs)

	case migMsgHostClaim:
		return m.handleHostClaimLocked(pkt.From, epoch, body, now, cbs)

	case migMsgClaimAck:
		if len(body) != 0 {
			m.stats.MalformedMessages++
			return false
		}
		if m.role != RoleHost || epoch != m.epoch || pkt.From == 0 || pkt.From == m.localID {
			m.stats.StaleMessagesRejected++
			return false
		}
		m.ackedPeers[pkt.From] = true
		return true
	}
	return false
}

func (m *HostMigrator) handleCheckpointPartLocked(from PeerID, epoch uint32, body []byte, now time.Time, cbs *pendingCallbacks) bool {
	if len(body) < migCheckpointPartHead-migHeaderSize {
		m.stats.MalformedMessages++
		return false
	}
	// Reject stale epochs, mid-election old-host checkpoints, or checkpoints forged by non-host peers.
	if tickBefore(epoch, m.epoch) || tickAfter(epoch, m.epoch) || m.role != RoleClient || m.state != MigrationIdle || from != m.host {
		m.stats.StaleMessagesRejected++
		return false
	}
	seq := binary.LittleEndian.Uint32(body[0:4])
	partIdx := int(binary.LittleEndian.Uint16(body[4:6]))
	partTotal := int(binary.LittleEndian.Uint16(body[6:8]))
	chunk := body[8:]

	if partTotal == 0 || partTotal > MaxMigrationParts || partIdx >= partTotal || len(chunk) > m.maxCheckpointSize {
		m.stats.CheckpointsRejected++
		m.stats.MalformedMessages++
		return false
	}
	if m.hasLatest && m.latest.Epoch == epoch && !tickAfter(seq, m.latest.Seq) {
		m.stats.StaleMessagesRejected++
		return false
	}

	if partTotal == 1 {
		if !m.commitDecodedCheckpointLocked(from, epoch, seq, chunk, cbs) {
			return false
		}
		m.lastHostContact = now
		m.hasHostContact = true
		return true
	}

	a := m.assembly
	if a != nil && (a.epoch != epoch || a.seq != seq) {
		if a.epoch == epoch && tickAfter(a.seq, seq) {
			m.stats.StaleMessagesRejected++
			return false
		}
		a = nil
	}
	if a == nil {
		a = &checkpointAssembly{
			epoch: epoch,
			seq:   seq,
			parts: make([][]byte, partTotal),
		}
		m.assembly = a
	} else if len(a.parts) != partTotal {
		m.assembly = nil
		m.stats.CheckpointsRejected++
		m.stats.MalformedMessages++
		return false
	}
	if a.parts[partIdx] == nil {
		if a.totalBytes+len(chunk) > m.maxCheckpointSize {
			m.assembly = nil
			m.stats.CheckpointsRejected++
			return false
		}
		cpChunk := make([]byte, len(chunk))
		copy(cpChunk, chunk)
		a.parts[partIdx] = cpChunk
		a.received++
		a.totalBytes += len(cpChunk)
	}
	if a.received < partTotal {
		return true
	}
	blob := make([]byte, 0, a.totalBytes)
	for _, p := range a.parts {
		blob = append(blob, p...)
	}
	m.assembly = nil
	if !m.commitDecodedCheckpointLocked(from, epoch, seq, blob, cbs) {
		return false
	}
	m.lastHostContact = now
	m.hasHostContact = true
	return true
}

func (m *HostMigrator) commitDecodedCheckpointLocked(from PeerID, epoch, seq uint32, blob []byte, cbs *pendingCallbacks) bool {
	cp, err := DecodeCheckpoint(blob, m.maxCheckpointSize)
	if err != nil {
		m.stats.CheckpointsRejected++
		return false
	}
	if cp.Epoch != epoch || cp.Seq != seq || (cp.Host != 0 && cp.Host != from) {
		m.stats.CheckpointsRejected++
		return false
	}
	if cp.Host == 0 {
		cp.Host = from
	}
	if cp.HostLocalPeer == 0 {
		cp.HostLocalPeer = cp.Host
	}
	m.latest = cp
	m.hasLatest = true
	m.lastTick = cp.Tick
	m.hostLocalPeer = cp.HostLocalPeer
	if len(cp.Roster) > 0 {
		m.roster = slices.Clone(cp.Roster)
		var maxSeq uint32
		for _, r := range m.roster {
			if r.JoinSeq > maxSeq {
				maxSeq = r.JoinSeq
			}
		}
		if maxSeq > m.nextJoinSeq {
			m.nextJoinSeq = maxSeq
		}
	}
	m.stats.CheckpointsReceived++
	cpCopy := cp.Clone()
	m.pushEventLocked(MigrationEvent{
		Kind:       MigrationEventCheckpoint,
		NewHost:    cp.Host,
		NewEpoch:   cp.Epoch,
		Checkpoint: &cpCopy,
	})
	cbs.checkpoints = append(cbs.checkpoints, cpCopy.Clone())
	return true
}

func (m *HostMigrator) handleHandoverLocked(from PeerID, epoch uint32, body []byte, now time.Time, cbs *pendingCallbacks) bool {
	if len(body) != migHandoverSize-migHeaderSize {
		m.stats.MalformedMessages++
		return false
	}
	nextEpoch := binary.LittleEndian.Uint32(body[0:4])
	target := PeerID(binary.LittleEndian.Uint32(body[4:8]))
	flags := body[8]
	leaving := flags&handoverOldHostLeaving != 0
	staying := flags&handoverOldHostStaying != 0
	if flags&^(handoverOldHostLeaving|handoverOldHostStaying) != 0 || leaving == staying || target == 0 || !tickAfter(nextEpoch, epoch) {
		m.stats.MalformedMessages++
		return false
	}
	if epoch != m.epoch || m.role != RoleClient || from != m.host {
		m.stats.StaleMessagesRejected++
		return false
	}

	m.gracefulPending = true
	m.gracefulPrevLeft = leaving
	m.electionBaseEpoch = m.epoch
	m.electionRound = nextEpoch - m.epoch
	m.electionStartedAt = now
	clear(m.excluded)
	if leaving {
		m.excluded[m.host] = true
		if m.hostLocalPeer != 0 {
			m.excluded[m.hostLocalPeer] = true
		}
	}
	wasElecting := m.state == MigrationElecting
	m.candidate = target
	m.state = MigrationElecting
	if !wasElecting {
		m.stats.ElectionsStarted++
	}
	m.pushEventLocked(MigrationEvent{
		Kind:      MigrationEventElecting,
		OldHost:   m.host,
		OldEpoch:  m.epoch,
		Candidate: target,
		Graceful:  true,
	})

	if target == m.localID {
		m.promoteLocked(now, nextEpoch, true, leaving, cbs)
	}
	return true
}

func (m *HostMigrator) handleHostClaimLocked(from PeerID, claimEpoch uint32, body []byte, now time.Time, cbs *pendingCallbacks) bool {
	if len(body) != migHostClaimSize-migHeaderSize {
		m.stats.MalformedMessages++
		return false
	}
	prevHost := PeerID(binary.LittleEndian.Uint32(body[0:4]))
	_ = binary.LittleEndian.Uint32(body[4:8]) // checkpointSeq
	tick := binary.LittleEndian.Uint32(body[8:12])
	flags := body[12]
	if flags&^(claimFlagGraceful|claimFlagPrevHostLeft) != 0 || from == 0 {
		m.stats.MalformedMessages++
		return false
	}
	if from == m.localID {
		return false
	}
	// Reject claims from peers not in the known roster (once a roster exists).
	if len(m.roster) > 0 && !m.inRosterLocked(from) {
		m.stats.StaleMessagesRejected++
		return false
	}
	// Reject stale epochs unconditionally.
	if tickBefore(claimEpoch, m.epoch) {
		m.stats.StaleMessagesRejected++
		return false
	}

	graceful := flags&claimFlagGraceful != 0
	prevLeft := flags&claimFlagPrevHostLeft != 0

	if claimEpoch == m.epoch {
		if m.role == RoleClient && m.state == MigrationIdle && from == m.host {
			// Idempotent duplicate claim from active host.
			m.sendToPeerLocked(from, encodeMigClaimAck(claimEpoch))
			m.lastHostContact = now
			m.hasHostContact = true
			return true
		}
		// Same-epoch split-brain resolution: graceful TransferHost/LeaveGracefully
		// claims outrank racing timeout claims; equal gracefulness resolves by
		// deterministic election priority.
		switch {
		case graceful && !m.currentEpochGraceful:
		case !graceful && m.currentEpochGraceful:
			m.stats.StaleMessagesRejected++
			return false
		default:
			if !m.peerOutranksLocked(from, m.host) {
				m.stats.StaleMessagesRejected++
				return false
			}
		}
	} else {
		// Bound forward epoch jumps to the number of election rounds possible for the roster.
		maxJump := uint32(max(len(m.roster), 1) + 1)
		if claimEpoch-m.epoch > maxJump {
			m.stats.StaleMessagesRejected++
			return false
		}
		// Fence against rogue or minority-partition claims while this peer is healthy and idle.
		if m.state == MigrationIdle {
			if m.role == RoleHost {
				m.stats.StaleMessagesRejected++
				return false
			}
			// On a client in MigrationIdle, only accept an unannounced HostClaim when
			// the current host has actually disconnected or timed out; otherwise wait
			// for the host's handover notice or disappearance (the promoted host
			// re-sends HostClaim to unacked peers on its heartbeat cadence).
			hostAlive := !m.hostDisconnected && (m.hostTimeout <= 0 || !m.hasHostContact || now.Sub(m.lastHostContact) < m.hostTimeout)
			if hostAlive && m.transport != nil {
				hostAlive = slices.Contains(m.transport.Peers(), m.host)
			}
			if hostAlive {
				m.stats.StaleMessagesRejected++
				return false
			}
		} else if m.state == MigrationElecting {
			expectedEpoch := m.electionBaseEpoch + m.electionRound
			if claimEpoch == expectedEpoch && m.candidate != 0 && from != m.candidate {
				candDead := m.excluded[m.candidate]
				if !candDead && m.transport != nil && m.seenPeers[m.candidate] {
					candDead = !slices.Contains(m.transport.Peers(), m.candidate)
				}
				outranks := (graceful && !m.gracefulPending) || (!m.gracefulPending && m.peerOutranksLocked(from, m.candidate))
				if !candDead && !outranks {
					m.stats.StaleMessagesRejected++
					return false
				}
			}
		}
	}

	wasHost := m.role == RoleHost
	oldHost := m.host
	oldEpoch := m.epoch

	m.role = RoleClient
	m.state = MigrationIdle
	m.prevEpoch = oldEpoch
	m.hasPrevEpoch = true
	m.epoch = claimEpoch
	m.currentEpochGraceful = graceful
	m.lastClaimMsg = nil
	m.host = from
	m.hostLocalPeer = from
	m.candidate = 0
	m.electionBaseEpoch = 0
	m.electionRound = 0
	m.gracefulPending = false
	m.gracefulPrevLeft = false
	m.hostDisconnected = false
	clear(m.excluded)
	clear(m.ackedPeers)
	m.assembly = nil
	m.lastHostContact = now
	m.hasHostContact = true
	if tickAfter(tick, m.lastTick) || !m.hasLatest {
		m.lastTick = tick
	}

	// Only evict the actual departing previous host (never localID or arbitrary roster peers).
	if prevLeft && prevHost != 0 && prevHost == oldHost && prevHost != from && prevHost != m.localID {
		m.removeFromRosterLocked(prevHost)
		if m.hasLatest && m.latest.Host == oldHost && m.latest.HostLocalPeer != 0 && m.latest.HostLocalPeer != from && m.latest.HostLocalPeer != m.localID {
			m.removeFromRosterLocked(m.latest.HostLocalPeer)
		}
	}

	m.sendToPeerLocked(from, encodeMigClaimAck(claimEpoch))
	m.stats.HandoversCompleted++

	cp := m.latest.Clone()
	ep := m.peerEndpointLocked(from)
	if wasHost {
		m.pushEventLocked(MigrationEvent{
			Kind:       MigrationEventStepDown,
			OldHost:    oldHost,
			NewHost:    from,
			OldEpoch:   oldEpoch,
			NewEpoch:   claimEpoch,
			Graceful:   graceful,
			Checkpoint: &cp,
		})
	}
	m.pushEventLocked(MigrationEvent{
		Kind:       MigrationEventHostChanged,
		OldHost:    oldHost,
		NewHost:    from,
		OldEpoch:   oldEpoch,
		NewEpoch:   claimEpoch,
		Graceful:   graceful,
		Checkpoint: &cp,
	})
	cbs.handovers = append(cbs.handovers, MigrationHandover{
		OldHost:         oldHost,
		NewHost:         from,
		OldEpoch:        oldEpoch,
		NewEpoch:        claimEpoch,
		Checkpoint:      cp.Clone(),
		Graceful:        graceful,
		NewHostEndpoint: ep,
	})
	return true
}

func (m *HostMigrator) peerOutranksLocked(a, b PeerID) bool {
	if a == b || a == 0 {
		return false
	}
	if b == 0 {
		return true
	}
	var ra, rb RosterEntry
	hasA, hasB := false, false
	for _, r := range m.roster {
		if r.Peer == a {
			ra, hasA = r, true
		}
		if r.Peer == b {
			rb, hasB = r, true
		}
	}
	if !hasA {
		return false
	}
	if !hasB {
		return true
	}
	return rosterEntryBetter(ra, rb, m.electionPolicy)
}

func (m *HostMigrator) beginFailoverLocked(now time.Time, graceful, prevLeft bool, cbs *pendingCallbacks) {
	m.state = MigrationElecting
	m.electionBaseEpoch = m.epoch
	m.electionRound = 1
	m.gracefulPending = graceful
	m.gracefulPrevLeft = prevLeft
	clear(m.excluded)
	if prevLeft {
		if m.host != 0 {
			m.excluded[m.host] = true
		}
		if m.hostLocalPeer != 0 {
			m.excluded[m.hostLocalPeer] = true
		}
	}
	m.stats.ElectionsStarted++

	var liveSet map[PeerID]bool
	if m.transport != nil {
		peers := m.transport.Peers()
		liveSet = make(map[PeerID]bool, len(peers))
		for _, p := range peers {
			if p != 0 {
				liveSet[p] = true
			}
		}
	}
	m.selectCandidateLocked(now, liveSet, cbs)
}

func (m *HostMigrator) selectCandidateLocked(now time.Time, liveSet map[PeerID]bool, cbs *pendingCallbacks) {
	for {
		cand, ok := ElectNextHost(m.roster, m.excluded, m.electionPolicy)
		if !ok {
			m.candidate = 0
			m.state = MigrationEnded
			m.pushEventLocked(MigrationEvent{
				Kind:     MigrationEventEnded,
				OldHost:  m.host,
				OldEpoch: m.epoch,
				Err:      ErrNoMigrationCandidate,
			})
			cbs.ended = append(cbs.ended, ErrNoMigrationCandidate)
			return
		}
		// If a non-local candidate was already observed in Transport.Peers() and is
		// now gone, skip straight past it to avoid waiting for ElectionTimeout when
		// multiple peers drop simultaneously.
		if cand != m.localID && m.seenPeers[cand] && liveSet != nil && !liveSet[cand] {
			m.excluded[cand] = true
			m.electionRound++
			m.stats.Reelections++
			continue
		}
		m.candidate = cand
		m.electionStartedAt = now
		m.pushEventLocked(MigrationEvent{
			Kind:      MigrationEventElecting,
			OldHost:   m.host,
			OldEpoch:  m.epoch,
			Candidate: cand,
			Graceful:  m.gracefulPending,
		})
		if cand == m.localID {
			m.promoteLocked(now, m.electionBaseEpoch+m.electionRound, m.gracefulPending, m.gracefulPrevLeft, cbs)
		}
		return
	}
}

func (m *HostMigrator) promoteLocked(now time.Time, newEpoch uint32, graceful, prevLeft bool, cbs *pendingCallbacks) {
	oldHost := m.host
	oldHostLocal := m.hostLocalPeer
	if oldHostLocal == 0 {
		oldHostLocal = oldHost
	}
	oldEpoch := m.epoch
	if !tickAfter(newEpoch, oldEpoch) {
		newEpoch = oldEpoch + 1
	}

	m.state = MigrationPromoting
	if prevLeft {
		m.removeFromRosterLocked(oldHost)
		if oldHostLocal != 0 && oldHostLocal != m.localID {
			m.removeFromRosterLocked(oldHostLocal)
		}
	}
	for dead := range m.excluded {
		if dead != m.localID {
			m.removeFromRosterLocked(dead)
		}
	}
	if m.localID != 0 && !m.inRosterLocked(m.localID) {
		m.nextJoinSeq++
		m.roster = append(m.roster, RosterEntry{
			Peer:     m.localID,
			JoinSeq:  m.nextJoinSeq,
			Endpoint: m.localEndpoint,
		})
	}

	cp := m.latest.Clone()
	if !m.hasLatest {
		cp = MigrationCheckpoint{
			Epoch:         oldEpoch,
			Tick:          m.lastTick,
			Host:          oldHost,
			HostLocalPeer: oldHostLocal,
			NextEntityID:  1,
		}
	} else {
		if cp.Host == 0 {
			cp.Host = oldHost
		}
		if cp.HostLocalPeer == 0 {
			cp.HostLocalPeer = oldHostLocal
		}
	}

	m.role = RoleHost
	m.state = MigrationIdle
	m.prevEpoch = oldEpoch
	m.hasPrevEpoch = true
	m.epoch = newEpoch
	m.currentEpochGraceful = graceful
	m.lastPromotePrevLeft = prevLeft
	m.host = m.localID
	m.hostLocalPeer = m.localID
	m.candidate = 0
	m.electionBaseEpoch = 0
	m.electionRound = 0
	m.gracefulPending = false
	m.gracefulPrevLeft = false
	m.hostDisconnected = false
	clear(m.excluded)
	clear(m.ackedPeers)
	m.assembly = nil
	m.lastHeartbeatAt = now
	m.lastCheckpointAt = now
	m.rosterDirty = false
	m.stats.Promotions++

	var flags byte
	if graceful {
		flags |= claimFlagGraceful
	}
	if prevLeft {
		flags |= claimFlagPrevHostLeft
	}
	claimMsg := encodeMigHostClaim(newEpoch, oldHost, cp.Seq, cp.Tick, flags)
	m.lastClaimMsg = claimMsg
	m.sendToRemotePeersLocked(claimMsg)

	rosterSet := make(map[PeerID]bool, len(m.roster))
	for _, r := range m.roster {
		if r.Peer != 0 {
			rosterSet[r.Peer] = true
		}
	}

	// Replicate a baseline checkpoint under the new epoch with the updated roster
	// and post-promotion entity ownership so surviving peers immediately hold
	// consistent state for any chained failover.
	promotedCP := cp.Clone()
	promotedCP.Epoch = newEpoch
	m.cpSeq++
	promotedCP.Seq = m.cpSeq
	promotedCP.Host = m.localID
	promotedCP.HostLocalPeer = m.localID
	promotedCP.Roster = slices.Clone(m.roster)
	promotedCP.Entities = applyOwnershipPolicy(cp.Entities, oldHost, oldHostLocal, m.localID, m.localID, rosterSet, prevLeft, m.ownershipPolicy)
	_ = m.broadcastCheckpointLocked(promotedCP)

	survivors := make([]PeerID, 0, len(m.roster))
	for _, r := range m.roster {
		survivors = append(survivors, r.Peer)
	}

	promo := MigrationPromotion{
		OldHost:        oldHost,
		OldHostLocal:   oldHostLocal,
		NewHost:        m.localID,
		OldEpoch:       oldEpoch,
		NewEpoch:       newEpoch,
		Checkpoint:     promotedCP.Clone(),
		Graceful:       graceful,
		PrevHostLeft:   prevLeft,
		SurvivingPeers: survivors,
	}
	cpForEvent := promotedCP.Clone()
	m.pushEventLocked(MigrationEvent{
		Kind:       MigrationEventPromoted,
		OldHost:    oldHost,
		NewHost:    m.localID,
		OldEpoch:   oldEpoch,
		NewEpoch:   newEpoch,
		Graceful:   graceful,
		Checkpoint: &cpForEvent,
	})
	cbs.promotions = append(cbs.promotions, promo)
}

func (m *HostMigrator) syncHostRosterLocked() {
	if m.transport == nil {
		return
	}
	livePeers := m.transport.Peers()
	liveSet := make(map[PeerID]bool, len(livePeers))
	for _, p := range livePeers {
		if p != 0 {
			liveSet[p] = true
			m.seenPeers[p] = true
		}
	}
	m.syncHostRosterWithLiveLocked(livePeers, liveSet)
}

func (m *HostMigrator) syncHostRosterWithLiveLocked(livePeers []PeerID, liveSet map[PeerID]bool) {
	if m.localID != 0 && !m.inRosterLocked(m.localID) {
		m.nextJoinSeq++
		m.roster = append(m.roster, RosterEntry{
			Peer:     m.localID,
			JoinSeq:  m.nextJoinSeq,
			Endpoint: m.localEndpoint,
		})
		m.rosterDirty = true
	}

	if len(livePeers) > 0 {
		sorted := slices.Clone(livePeers)
		slices.Sort(sorted)
		for _, p := range sorted {
			if p == 0 || p == m.localID {
				continue
			}
			// Do not list ListenHost's separate in-process local player as an independent
			// remote failover candidate because it terminates alongside the host process.
			if m.hostLocalPeer != 0 && m.hostLocalPeer != m.localID && p == m.hostLocalPeer {
				continue
			}
			if !m.inRosterLocked(p) && len(m.roster) < MaxMigrationRosterPeers {
				m.nextJoinSeq++
				m.roster = append(m.roster, RosterEntry{
					Peer:      p,
					JoinSeq:   m.nextJoinSeq,
					RTTMicros: m.rttOverrides[p],
				})
				m.rosterDirty = true
			}
		}
	}

	// Prune remote peers that were observed connected and have since left.
	if liveSet != nil {
		for i := len(m.roster) - 1; i >= 0; i-- {
			p := m.roster[i].Peer
			if p == m.localID {
				continue
			}
			if m.seenPeers[p] && !liveSet[p] {
				m.roster = slices.Delete(m.roster, i, i+1)
				delete(m.ackedPeers, p)
				m.rosterDirty = true
			}
		}
	}

	// Refresh per-peer RTT telemetry from LinkReporter when available.
	lr, hasLR := m.transport.(LinkReporter)
	for i := range m.roster {
		p := m.roster[i].Peer
		if p == m.localID {
			m.roster[i].RTTMicros = 0
			continue
		}
		if override, ok := m.rttOverrides[p]; ok {
			m.roster[i].RTTMicros = override
			continue
		}
		if hasLR && lr != nil {
			if st, ok := lr.LinkStats(p); ok && st.RTT > 0 {
				v := st.RTT.Microseconds()
				if v > math.MaxUint32 {
					v = math.MaxUint32
				}
				if v == 0 {
					v = 1
				}
				m.roster[i].RTTMicros = uint32(v)
			}
		}
	}
}

type externalCapture struct {
	hasWorld     bool
	entities     []EntityState
	nextEntityID EntityID
	hasRoom      bool
	roomState    []byte
	hasSim       bool
	simState     []byte
}

func captureExternalState(world *ServerWorld, capRoom, capSim func() []byte) externalCapture {
	var ext externalCapture
	if world != nil {
		ext.hasWorld = true
		ext.entities = world.Entities()
		ext.nextEntityID = world.NextEntityID()
	}
	if capRoom != nil {
		ext.hasRoom = true
		if raw := capRoom(); len(raw) > 0 {
			ext.roomState = make([]byte, len(raw))
			copy(ext.roomState, raw)
		}
	}
	if capSim != nil {
		ext.hasSim = true
		if raw := capSim(); len(raw) > 0 {
			ext.simState = make([]byte, len(raw))
			copy(ext.simState, raw)
		}
	}
	return ext
}

func (m *HostMigrator) finalizeAndBroadcastLocked(tick uint32, ext externalCapture) (MigrationCheckpoint, error) {
	m.cpSeq++
	cp := MigrationCheckpoint{
		Epoch:         m.epoch,
		Seq:           m.cpSeq,
		Tick:          tick,
		Host:          m.host,
		HostLocalPeer: m.hostLocalPeer,
		NextEntityID:  1,
		Roster:        slices.Clone(m.roster),
	}
	if ext.hasWorld {
		cp.Entities = ext.entities
		cp.NextEntityID = ext.nextEntityID
	} else if m.hasLatest {
		cp.Entities = make([]EntityState, len(m.latest.Entities))
		for i, e := range m.latest.Entities {
			cp.Entities[i] = e.Clone()
		}
		cp.NextEntityID = m.latest.NextEntityID
	}
	if ext.hasRoom {
		cp.RoomState = ext.roomState
	} else if m.hasLatest && len(m.latest.RoomState) > 0 {
		cp.RoomState = slices.Clone(m.latest.RoomState)
	}
	if ext.hasSim {
		cp.SimState = ext.simState
	} else if m.hasLatest && len(m.latest.SimState) > 0 {
		cp.SimState = slices.Clone(m.latest.SimState)
	}

	if err := m.broadcastCheckpointLocked(cp); err != nil {
		return MigrationCheckpoint{}, err
	}
	return cp, nil
}

func (m *HostMigrator) broadcastCheckpointLocked(cp MigrationCheckpoint) error {
	blob, err := EncodeCheckpoint(cp, m.maxCheckpointSize)
	if err != nil {
		return err
	}
	parts, err := encodeMigCheckpointParts(cp.Epoch, cp.Seq, blob, m.maxPartSize)
	if err != nil {
		return err
	}
	m.latest = cp.Clone()
	m.hasLatest = true
	m.lastTick = cp.Tick
	for _, part := range parts {
		m.sendToRemotePeersLocked(part)
	}
	m.stats.CheckpointsSent++
	return nil
}

func (m *HostMigrator) sendToRemotePeersLocked(payload []byte) {
	if m.transport == nil {
		return
	}
	targets := make([]PeerID, 0, len(m.roster))
	seen := make(map[PeerID]struct{}, len(m.roster))
	for _, r := range m.roster {
		if r.Peer == 0 || r.Peer == m.localID {
			continue
		}
		if m.hostLocalPeer != 0 && m.hostLocalPeer != m.localID && r.Peer == m.hostLocalPeer {
			continue
		}
		targets = append(targets, r.Peer)
		seen[r.Peer] = struct{}{}
	}
	for _, p := range m.transport.Peers() {
		if p == 0 || p == m.localID {
			continue
		}
		if m.hostLocalPeer != 0 && m.hostLocalPeer != m.localID && p == m.hostLocalPeer {
			continue
		}
		if _, ok := seen[p]; !ok {
			targets = append(targets, p)
			seen[p] = struct{}{}
		}
	}
	if len(targets) == 0 {
		return
	}
	_, _ = SendMany(m.transport, targets, ChannelReliableOrdered, payload)
}

func (m *HostMigrator) sendToPeerLocked(to PeerID, payload []byte) {
	if m.transport == nil || to == 0 || to == m.localID {
		return
	}
	_ = m.transport.Send(to, ChannelReliableOrdered, payload)
}

func (m *HostMigrator) inRosterLocked(peer PeerID) bool {
	for _, r := range m.roster {
		if r.Peer == peer {
			return true
		}
	}
	return false
}

func (m *HostMigrator) removeFromRosterLocked(peer PeerID) bool {
	for i := range m.roster {
		if m.roster[i].Peer == peer {
			m.roster = slices.Delete(m.roster, i, i+1)
			return true
		}
	}
	return false
}

func (m *HostMigrator) resendUnackedClaimLocked() {
	if m.transport == nil || len(m.lastClaimMsg) == 0 {
		return
	}
	var targets []PeerID
	for _, r := range m.roster {
		if r.Peer == 0 || r.Peer == m.localID || m.ackedPeers[r.Peer] {
			continue
		}
		if m.hostLocalPeer != 0 && m.hostLocalPeer != m.localID && r.Peer == m.hostLocalPeer {
			continue
		}
		targets = append(targets, r.Peer)
	}
	if len(targets) == 0 {
		m.lastClaimMsg = nil
		return
	}
	_, _ = SendMany(m.transport, targets, ChannelReliableOrdered, m.lastClaimMsg)
}

func (m *HostMigrator) pushEventLocked(ev MigrationEvent) {
	// Coalesce unread checkpoint events so callers using callbacks instead of
	// draining NextEvent never accumulate historical multi-megabyte snapshots.
	if ev.Kind == MigrationEventCheckpoint {
		for i := m.events.head; i < len(m.events.buf); i++ {
			if m.events.buf[i].Kind == MigrationEventCheckpoint {
				m.events.buf[i] = ev
				return
			}
		}
	}
	for m.events.len() >= maxMigrationEvents {
		_, _ = m.events.pop()
	}
	m.events.push(ev)
}

func (m *HostMigrator) peerEndpointLocked(peer PeerID) string {
	for _, r := range m.roster {
		if r.Peer == peer {
			return r.Endpoint
		}
	}
	return ""
}
