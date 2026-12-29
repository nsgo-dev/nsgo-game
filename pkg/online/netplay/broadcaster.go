package netplay

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"sync"
	"time"
)

var (
	// ErrSnapshotTooLarge reports a single snapshot that exceeds SnapshotBroadcasterConfig.MaxBytes.
	ErrSnapshotTooLarge = errors.New("net: snapshot exceeds broadcaster byte cap")
	// ErrKillcamUnavailable reports a killcam request when no matching snapshots exist in the ring buffer.
	ErrKillcamUnavailable = errors.New("net: no snapshots available for killcam")
	// ErrInvalidKillcam reports invalid killcam parameters (such as PeerID 0 or non-positive speed).
	ErrInvalidKillcam = errors.New("net: invalid killcam options")
)

const (
	// DefaultBroadcasterTickRate is the default tick rate (Hz) used to convert durations to ticks.
	DefaultBroadcasterTickRate = 60.0
	// DefaultBroadcasterMaxTicks is the default ring buffer capacity in ticks (60 seconds at 60 Hz).
	DefaultBroadcasterMaxTicks = 3600
	// DefaultBroadcasterMaxBytes is the default ring buffer memory cap (16 MiB).
	DefaultBroadcasterMaxBytes = 16 << 20
	// DefaultKillcamDuration is the default replay window when KillcamOptions specifies neither Duration nor Ticks.
	DefaultKillcamDuration = 5 * time.Second

	// maxBroadcasterTicks caps ring buffer allocation against extreme BufferDuration/DelayTicks values.
	maxBroadcasterTicks = 1 << 20
	// maxSpectatorCatchupFrames caps how many sequential snapshots StepSpectator
	// sends in one call before fast-forwarding directly to the latest due full snapshot.
	maxSpectatorCatchupFrames = 8
)

// SnapshotBroadcasterConfig configures a SnapshotBroadcaster's ring buffer,
// anti-ghosting delay, and packet splitting limits.
type SnapshotBroadcasterConfig struct {
	// TickRate is the simulation tick rate in Hz used to convert BufferDuration,
	// Delay, and KillcamOptions.Duration into ticks. Zero or non-finite uses 60 Hz.
	TickRate float64
	// MaxTicks caps the number of snapshots kept in the ring buffer. When zero,
	// BufferDuration is used, defaulting to DefaultBroadcasterMaxTicks (or enough
	// ticks to cover Delay when Delay exceeds the default).
	MaxTicks int
	// BufferDuration sizes the ring buffer by duration when MaxTicks is zero.
	BufferDuration time.Duration
	// MaxBytes caps total retained bytes across buffered snapshots (wire payloads
	// plus entity state). Zero or negative uses DefaultBroadcasterMaxBytes (16 MiB).
	MaxBytes int
	// Delay sets the default anti-ghosting delay for spectators added via AddSpectator.
	// Zero delivers live snapshots. Ignored when DelayTicks > 0.
	Delay time.Duration
	// DelayTicks explicitly sets the default anti-ghosting delay in ticks.
	// When positive, it takes precedence over Delay.
	DelayTicks uint32
	// MaxSnapshotSize caps each wire payload chunk (split via replMsgSnapshotFullPart
	// when larger). Zero uses DefaultMaxSnapshotSize.
	MaxSnapshotSize int
	// Epoch is the initial replication epoch stamped on recorded snapshots.
	// RecordWorld adopts ServerWorld.Epoch automatically.
	Epoch uint32
}

// SnapshotFrame is one immutable recorded authoritative world snapshot.
type SnapshotFrame struct {
	Tick     uint32
	Epoch    uint32
	Entities []EntityState
	Payloads [][]byte
	ByteSize int
}

// Clone returns a deep copy of SnapshotFrame.
func (f SnapshotFrame) Clone() SnapshotFrame {
	cp := SnapshotFrame{
		Tick:     f.Tick,
		Epoch:    f.Epoch,
		ByteSize: f.ByteSize,
	}
	if len(f.Entities) > 0 {
		cp.Entities = make([]EntityState, len(f.Entities))
		for i, e := range f.Entities {
			cp.Entities[i] = e.Clone()
		}
	}
	if len(f.Payloads) > 0 {
		cp.Payloads = make([][]byte, len(f.Payloads))
		for i, p := range f.Payloads {
			cp.Payloads[i] = slices.Clone(p)
		}
	}
	return cp
}

// BroadcasterStats reports SnapshotBroadcaster ring buffer usage and delivery counts.
type BroadcasterStats struct {
	BufferedTicks       int
	BufferedBytes       int
	EvictedTicks        uint64
	SpectatorFramesSent uint64
	SpectatorBytesSent  uint64
	SpectatorUnderruns  uint64
	KillcamFramesSent   uint64
	KillcamBytesSent    uint64
	ActiveSpectators    int
	ActiveKillcams      int
}

// KillcamOptions configures a bounded killcam replay clip captured from a
// SnapshotBroadcaster's ring buffer.
type KillcamOptions struct {
	// Duration is how many trailing seconds of snapshots to capture (default 5s
	// when both Duration and Ticks are zero). Ignored when Ticks > 0.
	Duration time.Duration
	// Ticks is how many trailing ticks of snapshots to capture when positive.
	Ticks int
	// EndTick optionally anchors the end of the clip when HasEndTick is true;
	// otherwise the latest recorded tick is used.
	EndTick    uint32
	HasEndTick bool
	// Speed controls playback rate in frames per StepKillcam call (e.g. 0.5 for
	// half-speed slow motion, 1.0 normal, 2.0 fast-forward). Zero defaults to 1.0.
	Speed float64
	// Paused starts the killcam paused until SetKillcamPaused(peer, false).
	Paused bool
	// Epoch overrides the replication epoch stamped on killcam wire payloads.
	// When zero, SnapshotBroadcaster assigns a unique non-live replay epoch so
	// killcam packets never collide with live tick order.
	Epoch uint32
	// Channel selects the transport channel for killcam sends (default ChannelUnreliable).
	Channel Channel
}

// KillcamClip is an immutable, self-contained slice of recorded snapshots
// captured for replay. Ring buffer eviction never mutates or truncates a clip.
type KillcamClip struct {
	Epoch     uint32
	StartTick uint32
	EndTick   uint32
	Frames    []SnapshotFrame
}

// Len returns the number of frames in the clip.
func (c *KillcamClip) Len() int {
	if c == nil {
		return 0
	}
	return len(c.Frames)
}

// Duration returns the approximate duration of the clip at tickRate Hz.
func (c *KillcamClip) Duration(tickRate float64) time.Duration {
	if c == nil || len(c.Frames) == 0 {
		return 0
	}
	if !isValidTickRate(tickRate) {
		tickRate = DefaultBroadcasterTickRate
	}
	return time.Duration(float64(len(c.Frames)) / tickRate * float64(time.Second))
}

// Frame returns a deep copy of frame i if in range.
func (c *KillcamClip) Frame(i int) (SnapshotFrame, bool) {
	if c == nil || i < 0 || i >= len(c.Frames) {
		return SnapshotFrame{}, false
	}
	return c.Frames[i].Clone(), true
}

// Clone returns a deep copy of KillcamClip that shares no slice or payload backing arrays.
func (c *KillcamClip) Clone() *KillcamClip {
	if c == nil {
		return nil
	}
	cp := &KillcamClip{
		Epoch:     c.Epoch,
		StartTick: c.StartTick,
		EndTick:   c.EndTick,
	}
	if len(c.Frames) > 0 {
		cp.Frames = make([]SnapshotFrame, len(c.Frames))
		for i, f := range c.Frames {
			cp.Frames[i] = f.Clone()
		}
	}
	return cp
}

// KillcamFrame describes one frame emitted by StepKillcam.
type KillcamFrame struct {
	Peer        PeerID
	Epoch       uint32
	Tick        uint32
	FrameIndex  int
	TotalFrames int
	Entities    []EntityState
	Payloads    [][]byte
	Done        bool
}

type spectatorStream struct {
	sendMu       sync.Mutex // serializes per-peer StepSpectator sends (lock order: sendMu -> b.mu)
	peer         PeerID
	delayTicks   uint32
	hasDelivered bool
	lastTick     uint32
	epoch        uint32
}

type killcamSession struct {
	peer    PeerID
	clip    *KillcamClip
	channel Channel
	speed   float64
	paused  bool
	cursor  float64
	emitted int // last emitted frame index, or -1 before first emission
}

// SnapshotBroadcaster records authoritative snapshots into a bounded ring buffer
// (capped by both tick count and byte size) and serves two independent consumers:
//   - Delayed anti-ghosting spectators, who receive full snapshots in strictly
//     ascending tick order delayed by Delay ticks (never leaking live state).
//   - Bounded last-K-seconds killcam replay streams, which copy an immutable clip
//     and stream it to target peers on a dedicated replay epoch without touching
//     ServerWorld's live peer ack or input-sequence state.
//
// SnapshotBroadcaster is safe for concurrent use.
type SnapshotBroadcaster struct {
	mu sync.Mutex

	tickRate        float64
	maxTicks        int
	maxBytes        int
	maxSnapshotSize int
	defaultDelay    uint32

	epoch        uint32
	hasEpoch     bool
	hasFirstTick bool
	firstTick    uint32

	// Ring buffer storing frames in strictly ascending RFC 1982 tick order.
	ring      []SnapshotFrame
	head      int // index of oldest frame
	count     int // active frames in ring
	byteTotal int

	evictedTicks uint64

	spectatorOrder []PeerID
	spectators     map[PeerID]*spectatorStream
	specFramesSent uint64
	specBytesSent  uint64
	specUnderruns  uint64

	killcamOrder     []PeerID
	killcams         map[PeerID]*killcamSession
	nextKillcamEpoch uint32
	kcFramesSent     uint64
	kcBytesSent      uint64
}

// NewSnapshotBroadcaster constructs a SnapshotBroadcaster with bounded tick and
// byte capacity.
func NewSnapshotBroadcaster(cfg SnapshotBroadcasterConfig) *SnapshotBroadcaster {
	tickRate := cfg.TickRate
	if !isValidTickRate(tickRate) {
		tickRate = DefaultBroadcasterTickRate
	}
	delayTicks := cfg.DelayTicks
	if delayTicks == 0 && cfg.Delay > 0 {
		delayTicks = durationToTicks(cfg.Delay, tickRate)
	}
	maxTicks := cfg.MaxTicks
	if maxTicks <= 0 {
		if cfg.BufferDuration > 0 {
			needed := math.Ceil(cfg.BufferDuration.Seconds()*tickRate) + 1
			if math.IsNaN(needed) || math.IsInf(needed, 0) || needed >= float64(maxBroadcasterTicks) {
				maxTicks = maxBroadcasterTicks
			} else {
				maxTicks = int(needed)
			}
		} else {
			maxTicks = DefaultBroadcasterMaxTicks
			needed := float64(delayTicks) + math.Ceil(tickRate)
			if needed > float64(maxTicks) {
				if needed >= float64(maxBroadcasterTicks) {
					maxTicks = maxBroadcasterTicks
				} else {
					maxTicks = int(needed)
				}
			}
		}
	}
	if maxTicks < 1 {
		maxTicks = 1
	}
	if maxTicks > maxBroadcasterTicks {
		maxTicks = maxBroadcasterTicks
	}
	maxBytes := cfg.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultBroadcasterMaxBytes
	}
	maxSnapSize := cfg.MaxSnapshotSize
	if maxSnapSize <= 0 {
		maxSnapSize = DefaultMaxSnapshotSize
	} else {
		maxSnapSize = max(maxSnapSize, minSnapshotSize)
	}

	b := &SnapshotBroadcaster{
		tickRate:         tickRate,
		maxTicks:         maxTicks,
		maxBytes:         maxBytes,
		maxSnapshotSize:  maxSnapSize,
		defaultDelay:     delayTicks,
		epoch:            cfg.Epoch,
		hasEpoch:         cfg.Epoch != 0,
		ring:             make([]SnapshotFrame, maxTicks),
		spectators:       make(map[PeerID]*spectatorStream),
		killcams:         make(map[PeerID]*killcamSession),
		nextKillcamEpoch: 0x80000001,
	}
	return b
}

// Epoch returns the broadcaster's current live replication epoch.
func (b *SnapshotBroadcaster) Epoch() uint32 {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.epoch
}

// SetEpoch switches the live replication epoch and clears the ring buffer and
// spectator cursor positions. Active killcam clips keep their captured frames.
func (b *SnapshotBroadcaster) SetEpoch(epoch uint32) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.setEpochLocked(epoch)
}

func (b *SnapshotBroadcaster) setEpochLocked(epoch uint32) {
	if b.hasEpoch && b.epoch == epoch {
		return
	}
	b.epoch = epoch
	b.hasEpoch = true
	b.hasFirstTick = false
	b.firstTick = 0
	for i := range b.count {
		idx := (b.head + i) % len(b.ring)
		b.ring[idx] = SnapshotFrame{}
	}
	b.head = 0
	b.count = 0
	b.byteTotal = 0
	for _, s := range b.spectators {
		s.hasDelivered = false
		s.lastTick = 0
		s.epoch = epoch
	}
}

// DelayTicks returns the default anti-ghosting delay in ticks.
func (b *SnapshotBroadcaster) DelayTicks() uint32 {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.defaultDelay
}

// SetDelay updates the default anti-ghosting delay for future AddSpectator calls.
func (b *SnapshotBroadcaster) SetDelay(d time.Duration) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if d <= 0 {
		b.defaultDelay = 0
		return
	}
	b.defaultDelay = durationToTicks(d, b.tickRate)
}

// SetDelayTicks updates the default anti-ghosting delay in ticks for future AddSpectator calls.
func (b *SnapshotBroadcaster) SetDelayTicks(ticks uint32) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.defaultDelay = ticks
}

// RecordWorld captures the authoritative entity states of w at tick without
// mutating ServerWorld's peer ack, sequence, or history state. If w's epoch
// changed, the ring buffer resets to the new epoch automatically.
func (b *SnapshotBroadcaster) RecordWorld(w *ServerWorld, tick uint32) error {
	if b == nil || w == nil {
		return errors.New("net: nil broadcaster or server world")
	}
	entities := w.Entities()
	epoch := w.Epoch()
	b.mu.Lock()
	if !b.hasEpoch || b.epoch != epoch {
		b.setEpochLocked(epoch)
	}
	b.mu.Unlock()
	return b.Record(tick, entities)
}

// Record encodes and appends an authoritative snapshot for tick into the bounded
// ring buffer. Duplicate or out-of-order ticks (<= newest buffered tick in RFC 1982
// order) are ignored. Returns ErrSnapshotTooLarge if a single snapshot exceeds MaxBytes.
func (b *SnapshotBroadcaster) Record(tick uint32, entities []EntityState) error {
	if b == nil {
		return errors.New("net: nil broadcaster")
	}
	b.mu.Lock()
	epoch := b.epoch
	if !b.hasEpoch {
		epoch = 1
		b.epoch = epoch
		b.hasEpoch = true
	}
	maxSnapSize := b.maxSnapshotSize
	maxBytes := b.maxBytes
	b.mu.Unlock()

	// Deep-copy entities in deterministic EntityID order and encode outside the lock.
	cloned := make([]EntityState, len(entities))
	entMap := make(map[EntityID]EntityState, len(entities))
	for i, e := range entities {
		c := e.Clone()
		cloned[i] = c
		entMap[c.ID] = c
	}
	slices.SortFunc(cloned, func(a, b EntityState) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})

	payloads, err := encodeFullSnapshotForBroadcaster(epoch, tick, entMap, maxSnapSize)
	if err != nil {
		return err
	}
	frameBytes := estimateFrameBytes(cloned, payloads)
	if frameBytes > maxBytes {
		return fmt.Errorf("%w: frame requires %d bytes, cap is %d", ErrSnapshotTooLarge, frameBytes, maxBytes)
	}
	frame := SnapshotFrame{
		Tick:     tick,
		Epoch:    epoch,
		Entities: cloned,
		Payloads: payloads,
		ByteSize: frameBytes,
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.epoch != epoch {
		// Epoch changed concurrently while encoding; drop stale frame.
		return nil
	}
	if b.count > 0 {
		newest := b.frameAtLocked(b.count - 1)
		if !tickAfter(tick, newest.Tick) {
			return nil
		}
	}
	if !b.hasFirstTick {
		b.hasFirstTick = true
		b.firstTick = tick
	}

	// Enforce tick cap and byte cap strictly before inserting.
	for b.count >= len(b.ring) || (b.count > 0 && b.byteTotal+frame.ByteSize > b.maxBytes) {
		b.evictOldestLocked()
	}
	insertIdx := (b.head + b.count) % len(b.ring)
	b.ring[insertIdx] = frame
	b.count++
	b.byteTotal += frame.ByteSize
	return nil
}

// BufferedTicks returns how many snapshots are currently retained in the ring buffer.
func (b *SnapshotBroadcaster) BufferedTicks() int {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.count
}

// BufferedBytes returns the total byte footprint of retained snapshots.
func (b *SnapshotBroadcaster) BufferedBytes() int {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.byteTotal
}

// Stats returns a point-in-time snapshot of broadcaster counters.
func (b *SnapshotBroadcaster) Stats() BroadcasterStats {
	if b == nil {
		return BroadcasterStats{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return BroadcasterStats{
		BufferedTicks:       b.count,
		BufferedBytes:       b.byteTotal,
		EvictedTicks:        b.evictedTicks,
		SpectatorFramesSent: b.specFramesSent,
		SpectatorBytesSent:  b.specBytesSent,
		SpectatorUnderruns:  b.specUnderruns,
		KillcamFramesSent:   b.kcFramesSent,
		KillcamBytesSent:    b.kcBytesSent,
		ActiveSpectators:    len(b.spectators),
		ActiveKillcams:      len(b.killcams),
	}
}

// AddSpectator registers peer with the broadcaster's default anti-ghosting delay.
func (b *SnapshotBroadcaster) AddSpectator(peer PeerID) {
	if b == nil || peer == 0 {
		return
	}
	b.mu.Lock()
	delay := b.defaultDelay
	b.mu.Unlock()
	b.AddSpectatorWithDelayTicks(peer, delay)
}

// AddSpectatorWithDelay registers peer with an explicit anti-ghosting duration delay.
func (b *SnapshotBroadcaster) AddSpectatorWithDelay(peer PeerID, delay time.Duration) {
	if b == nil || peer == 0 {
		return
	}
	b.mu.Lock()
	ticks := uint32(0)
	if delay > 0 {
		ticks = durationToTicks(delay, b.tickRate)
	}
	b.mu.Unlock()
	b.AddSpectatorWithDelayTicks(peer, ticks)
}

// AddSpectatorWithDelayTicks registers peer with an explicit anti-ghosting tick delay.
// Calling it for an existing spectator updates its delay cleanly without leaking live ticks.
func (b *SnapshotBroadcaster) AddSpectatorWithDelayTicks(peer PeerID, delayTicks uint32) {
	if b == nil || peer == 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if s, exists := b.spectators[peer]; exists {
		s.delayTicks = delayTicks
		return
	}
	b.spectators[peer] = &spectatorStream{
		peer:       peer,
		delayTicks: delayTicks,
		epoch:      b.epoch,
	}
	b.spectatorOrder = append(b.spectatorOrder, peer)
}

// RemoveSpectator unregisters peer from delayed snapshot delivery.
func (b *SnapshotBroadcaster) RemoveSpectator(peer PeerID) bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.spectators[peer]; !ok {
		return false
	}
	delete(b.spectators, peer)
	if i := slices.Index(b.spectatorOrder, peer); i >= 0 {
		b.spectatorOrder = slices.Delete(b.spectatorOrder, i, i+1)
	}
	return true
}

// Spectators returns registered spectator peer IDs in join order.
func (b *SnapshotBroadcaster) Spectators() []PeerID {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.spectatorOrder)
}

// IsSpectator reports whether peer is registered with the broadcaster.
func (b *SnapshotBroadcaster) IsSpectator(peer PeerID) bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok := b.spectators[peer]
	return ok
}

// StepSpectator delivers the next due snapshot(s) to peer in strictly ascending
// tick order up to headTick - delayTicks. If a spectator falls far behind, it
// fast-forwards to the latest due full snapshot rather than bursting an
// unbounded backlog. Concurrent calls for the same peer are serialized so ticks
// are never duplicated or regressed. Before delayTicks have elapsed since the
// first recorded tick of the epoch, nothing is sent so live state is never leaked.
func (b *SnapshotBroadcaster) StepSpectator(peer PeerID, transport Transport) (uint32, bool, error) {
	if b == nil || transport == nil {
		return 0, false, nil
	}
	type delivery struct {
		tick     uint32
		payloads [][]byte
	}
	b.mu.Lock()
	s := b.spectators[peer]
	b.mu.Unlock()
	if s == nil {
		return 0, false, nil
	}

	s.sendMu.Lock()
	defer s.sendMu.Unlock()

	b.mu.Lock()
	if b.spectators[peer] != s || b.count == 0 || !b.hasFirstTick {
		b.mu.Unlock()
		return 0, false, nil
	}
	if s.epoch != b.epoch {
		s.hasDelivered = false
		s.lastTick = 0
		s.epoch = b.epoch
	}

	newest := b.frameAtLocked(b.count - 1)
	elapsed := tickDelta(newest.Tick, b.firstTick)
	if elapsed < 0 || uint64(elapsed) < uint64(s.delayTicks) {
		b.mu.Unlock()
		return 0, false, nil
	}
	cutoffTick := newest.Tick - s.delayTicks
	cutoffIdx := b.findLatestAtOrBeforeLocked(cutoffTick)
	if cutoffIdx < 0 {
		b.specUnderruns++
		b.mu.Unlock()
		return 0, false, nil
	}

	var toSend []delivery
	if !s.hasDelivered {
		// Newly joined spectator starts at the latest frame at or before cutoffTick
		// so it begins at live-minus-delay without replaying ancient history or leaking live ticks.
		f := b.frameAtLocked(cutoffIdx)
		toSend = append(toSend, delivery{tick: f.Tick, payloads: f.Payloads})
	} else {
		startIdx := b.findFirstAfterLocked(s.lastTick)
		if startIdx >= 0 && startIdx <= cutoffIdx {
			due := cutoffIdx - startIdx + 1
			if due > maxSpectatorCatchupFrames {
				// Every buffered entry is a self-contained full snapshot; fast-forward
				// directly to the latest due frame instead of bursting a huge backlog.
				f := b.frameAtLocked(cutoffIdx)
				toSend = append(toSend, delivery{tick: f.Tick, payloads: f.Payloads})
			} else {
				for i := startIdx; i <= cutoffIdx; i++ {
					f := b.frameAtLocked(i)
					toSend = append(toSend, delivery{tick: f.Tick, payloads: f.Payloads})
				}
			}
		}
	}
	epoch := b.epoch
	b.mu.Unlock()

	if len(toSend) == 0 {
		return 0, false, nil
	}

	var (
		lastSent uint32
		sentAny  bool
		firstErr error
		framesOK uint64
		bytesOK  uint64
	)
	for _, d := range toSend {
		ok := true
		var frameBytes uint64
		for _, payload := range d.payloads {
			if err := transport.Send(peer, ChannelUnreliable, payload); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				ok = false
				break
			}
			frameBytes += uint64(len(payload))
		}
		if !ok {
			break
		}
		lastSent = d.tick
		sentAny = true
		framesOK++
		bytesOK += frameBytes
	}

	if sentAny {
		b.mu.Lock()
		if cur := b.spectators[peer]; cur == s && cur.epoch == epoch {
			if !cur.hasDelivered || tickAfter(lastSent, cur.lastTick) {
				cur.hasDelivered = true
				cur.lastTick = lastSent
			}
		}
		b.specFramesSent += framesOK
		b.specBytesSent += bytesOK
		b.mu.Unlock()
	}
	return lastSent, sentAny, firstErr
}

// StepSpectators delivers due delayed snapshots to every registered spectator
// in join order, returning the first transport error encountered.
func (b *SnapshotBroadcaster) StepSpectators(transport Transport) error {
	if b == nil || transport == nil {
		return nil
	}
	peers := b.Spectators()
	var firstErr error
	for _, peer := range peers {
		if _, _, err := b.StepSpectator(peer, transport); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// CaptureKillcam copies an immutable clip covering the trailing K seconds (or
// opts.Ticks ticks) ending at opts.EndTick (or the newest buffered tick).
// Captured clips carry a distinct replay epoch unless opts.Epoch is set.
func (b *SnapshotBroadcaster) CaptureKillcam(opts KillcamOptions) (*KillcamClip, error) {
	if b == nil {
		return nil, ErrKillcamUnavailable
	}
	if opts.Ticks < 0 || opts.Duration < 0 {
		return nil, fmt.Errorf("%w: negative killcam window", ErrInvalidKillcam)
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.count == 0 {
		return nil, ErrKillcamUnavailable
	}

	windowTicks := opts.Ticks
	if windowTicks == 0 {
		dur := opts.Duration
		if dur == 0 {
			dur = DefaultKillcamDuration
		}
		windowTicks = int(durationToTicks(dur, b.tickRate))
		if windowTicks < 1 {
			windowTicks = 1
		}
	}

	endIdx := b.count - 1
	if opts.HasEndTick {
		endIdx = b.findLatestAtOrBeforeLocked(opts.EndTick)
		if endIdx < 0 {
			return nil, ErrKillcamUnavailable
		}
	}
	endFrame := b.frameAtLocked(endIdx)
	// Include frames whose tick distance from endFrame.Tick is at most windowTicks-1
	// in RFC 1982 serial order, capping at math.MaxUint32/2 so large opts.Ticks never wrap.
	maxSpan := uint32(min(windowTicks-1, math.MaxUint32/2))
	startIdx := endIdx
	for startIdx > 0 {
		prev := b.frameAtLocked(startIdx - 1)
		span := tickDelta(endFrame.Tick, prev.Tick)
		if span < 0 || uint32(span) > maxSpan {
			break
		}
		startIdx--
	}

	replayEpoch := opts.Epoch
	if replayEpoch == 0 {
		replayEpoch = b.allocateKillcamEpochLocked()
	}

	n := endIdx - startIdx + 1
	frames := make([]SnapshotFrame, n)
	for i := range n {
		src := b.frameAtLocked(startIdx + i)
		cp := src.Clone()
		cp.Epoch = replayEpoch
		cp.Payloads = restampPayloadEpoch(cp.Payloads, replayEpoch)
		frames[i] = cp
	}
	return &KillcamClip{
		Epoch:     replayEpoch,
		StartTick: frames[0].Tick,
		EndTick:   frames[len(frames)-1].Tick,
		Frames:    frames,
	}, nil
}

// StartKillcam captures a bounded killcam clip and starts streaming it to peer.
// Starting a killcam for a peer that already has one cancels the previous session
// cleanly. Killcam sessions never touch ServerWorld's live peer state.
func (b *SnapshotBroadcaster) StartKillcam(peer PeerID, opts KillcamOptions) (*KillcamClip, error) {
	if b == nil {
		return nil, ErrKillcamUnavailable
	}
	if peer == 0 {
		return nil, fmt.Errorf("%w: peer ID must be non-zero", ErrInvalidKillcam)
	}
	speed := opts.Speed
	if speed == 0 {
		speed = 1.0
	}
	if math.IsNaN(speed) || math.IsInf(speed, 0) || speed <= 0 {
		return nil, fmt.Errorf("%w: speed %v must be positive and finite", ErrInvalidKillcam, opts.Speed)
	}
	ch := opts.Channel
	if ch != ChannelReliableOrdered && ch != ChannelUnreliable {
		ch = ChannelUnreliable
	}

	clip, err := b.CaptureKillcam(opts)
	if err != nil {
		return nil, err
	}

	b.mu.Lock()
	if _, exists := b.killcams[peer]; !exists {
		b.killcamOrder = append(b.killcamOrder, peer)
	}
	b.killcams[peer] = &killcamSession{
		peer:    peer,
		clip:    clip,
		channel: ch,
		speed:   speed,
		paused:  opts.Paused,
		cursor:  0,
		emitted: -1,
	}
	b.mu.Unlock()

	return clip.Clone(), nil
}

// StopKillcam cancels peer's active killcam stream and reports whether one was active.
func (b *SnapshotBroadcaster) StopKillcam(peer PeerID) bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stopKillcamLocked(peer)
}

func (b *SnapshotBroadcaster) stopKillcamLocked(peer PeerID) bool {
	if _, ok := b.killcams[peer]; !ok {
		return false
	}
	delete(b.killcams, peer)
	if i := slices.Index(b.killcamOrder, peer); i >= 0 {
		b.killcamOrder = slices.Delete(b.killcamOrder, i, i+1)
	}
	return true
}

// KillcamActive reports whether peer currently has an active killcam playback session.
func (b *SnapshotBroadcaster) KillcamActive(peer PeerID) bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok := b.killcams[peer]
	return ok
}

// SetKillcamPaused pauses or resumes peer's active killcam playback.
func (b *SnapshotBroadcaster) SetKillcamPaused(peer PeerID, paused bool) bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.killcams[peer]
	if s == nil {
		return false
	}
	s.paused = paused
	return true
}

// SetKillcamSpeed changes playback speed (frames per StepKillcam call) for an
// active killcam session. Non-positive or non-finite speeds return false.
func (b *SnapshotBroadcaster) SetKillcamSpeed(peer PeerID, speed float64) bool {
	if b == nil || math.IsNaN(speed) || math.IsInf(speed, 0) || speed <= 0 {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.killcams[peer]
	if s == nil {
		return false
	}
	s.speed = speed
	return true
}

// SeekKillcam repositions peer's active killcam session to frameIndex.
func (b *SnapshotBroadcaster) SeekKillcam(peer PeerID, frameIndex int) bool {
	if b == nil || frameIndex < 0 {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.killcams[peer]
	if s == nil || frameIndex >= len(s.clip.Frames) {
		return false
	}
	s.cursor = float64(frameIndex)
	s.emitted = frameIndex - 1
	return true
}

// StepKillcam advances peer's active killcam session by its configured speed,
// optionally transmitting the frame's wire payloads over transport when non-nil.
// When paused or between slow-motion frames, it returns (zero, false, nil) while
// keeping the session active. When the final frame is emitted, KillcamFrame.Done
// is true and the session is cleaned up automatically.
func (b *SnapshotBroadcaster) StepKillcam(peer PeerID, transport Transport) (KillcamFrame, bool, error) {
	if b == nil {
		return KillcamFrame{}, false, nil
	}

	b.mu.Lock()
	s := b.killcams[peer]
	if s == nil || s.clip == nil || len(s.clip.Frames) == 0 {
		b.mu.Unlock()
		return KillcamFrame{}, false, nil
	}
	if s.paused {
		b.mu.Unlock()
		return KillcamFrame{}, false, nil
	}

	total := len(s.clip.Frames)
	if math.IsNaN(s.cursor) || math.IsInf(s.cursor, 0) || s.cursor < 0 || s.cursor >= float64(total) {
		b.stopKillcamLocked(peer)
		b.mu.Unlock()
		return KillcamFrame{}, false, nil
	}
	idx := int(math.Floor(s.cursor))
	if idx < 0 || idx >= total {
		b.stopKillcamLocked(peer)
		b.mu.Unlock()
		return KillcamFrame{}, false, nil
	}

	// Slow-motion (< 1.0): advance cursor and wait until cursor reaches a new frame.
	if idx == s.emitted {
		s.cursor += s.speed
		if math.IsNaN(s.cursor) || math.IsInf(s.cursor, 0) || s.cursor >= float64(total) {
			b.stopKillcamLocked(peer)
		}
		b.mu.Unlock()
		return KillcamFrame{}, false, nil
	}

	raw := s.clip.Frames[idx]
	frameCopy := raw.Clone()
	ch := s.channel
	s.emitted = idx
	s.cursor += s.speed
	done := idx == total-1 || math.IsNaN(s.cursor) || math.IsInf(s.cursor, 0) || s.cursor >= float64(total)
	if done {
		b.stopKillcamLocked(peer)
	}
	b.mu.Unlock()

	var (
		sendErr error
		bytesOK uint64
	)
	if transport != nil {
		for _, payload := range frameCopy.Payloads {
			if err := transport.Send(peer, ch, payload); err != nil {
				sendErr = err
				break
			}
			bytesOK += uint64(len(payload))
		}
	}
	if sendErr == nil {
		b.mu.Lock()
		b.kcFramesSent++
		b.kcBytesSent += bytesOK
		b.mu.Unlock()
	}

	return KillcamFrame{
		Peer:        peer,
		Epoch:       frameCopy.Epoch,
		Tick:        frameCopy.Tick,
		FrameIndex:  idx,
		TotalFrames: total,
		Entities:    frameCopy.Entities,
		Payloads:    frameCopy.Payloads,
		Done:        done,
	}, true, sendErr
}

// StepAllKillcams advances every active killcam session in start order.
func (b *SnapshotBroadcaster) StepAllKillcams(transport Transport) ([]KillcamFrame, error) {
	if b == nil {
		return nil, nil
	}
	b.mu.Lock()
	peers := slices.Clone(b.killcamOrder)
	b.mu.Unlock()

	var (
		emitted  []KillcamFrame
		firstErr error
	)
	for _, peer := range peers {
		frame, ok, err := b.StepKillcam(peer, transport)
		if ok {
			emitted = append(emitted, frame)
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return emitted, firstErr
}

func (b *SnapshotBroadcaster) frameAtLocked(offset int) SnapshotFrame {
	return b.ring[(b.head+offset)%len(b.ring)]
}

func (b *SnapshotBroadcaster) evictOldestLocked() {
	if b.count == 0 {
		return
	}
	old := b.ring[b.head]
	b.byteTotal -= old.ByteSize
	if b.byteTotal < 0 {
		b.byteTotal = 0
	}
	b.ring[b.head] = SnapshotFrame{}
	b.head = (b.head + 1) % len(b.ring)
	b.count--
	b.evictedTicks++
}

// findLatestAtOrBeforeLocked returns the largest offset in [0, b.count) whose
// tick is <= target in RFC 1982 order, or -1 if none.
func (b *SnapshotBroadcaster) findLatestAtOrBeforeLocked(target uint32) int {
	lo, hi := 0, b.count-1
	ans := -1
	for lo <= hi {
		mid := lo + (hi-lo)/2
		if tickAtOrBefore(b.frameAtLocked(mid).Tick, target) {
			ans = mid
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return ans
}

// findFirstAfterLocked returns the smallest offset in [0, b.count) whose tick
// is strictly > target in RFC 1982 order, or -1 if none.
func (b *SnapshotBroadcaster) findFirstAfterLocked(target uint32) int {
	lo, hi := 0, b.count-1
	ans := -1
	for lo <= hi {
		mid := lo + (hi-lo)/2
		if tickAfter(b.frameAtLocked(mid).Tick, target) {
			ans = mid
			hi = mid - 1
		} else {
			lo = mid + 1
		}
	}
	return ans
}

func (b *SnapshotBroadcaster) allocateKillcamEpochLocked() uint32 {
	for {
		ep := b.nextKillcamEpoch
		b.nextKillcamEpoch++
		if b.nextKillcamEpoch == 0 {
			b.nextKillcamEpoch = 1
		}
		if ep != 0 && ep != b.epoch {
			return ep
		}
	}
}

func encodeFullSnapshotForBroadcaster(epoch, tick uint32, entities map[EntityID]EntityState, maxSize int) ([][]byte, error) {
	if full := encodeFullSnapshotWithInputSeq(epoch, tick, 0, entities); len(full) <= maxSize {
		return [][]byte{full}, nil
	}
	return encodeFullSnapshotPartsWithInputSeq(epoch, tick, 0, entities, maxSize)
}

func restampPayloadEpoch(payloads [][]byte, epoch uint32) [][]byte {
	for i, p := range payloads {
		if len(p) >= replHeaderSize {
			binary.LittleEndian.PutUint32(p[1:replHeaderSize], epoch)
			payloads[i] = p
		}
	}
	return payloads
}

var entityStateSize = int(reflect.TypeFor[EntityState]().Size())

func estimateFrameBytes(entities []EntityState, payloads [][]byte) int {
	total := len(entities) * entityStateSize
	for _, e := range entities {
		total += len(e.Props)
	}
	for _, p := range payloads {
		total += len(p)
	}
	return total
}

func isValidTickRate(hz float64) bool {
	return hz > 0 && !math.IsNaN(hz) && !math.IsInf(hz, 0)
}

func durationToTicks(d time.Duration, tickRate float64) uint32 {
	if d <= 0 {
		return 0
	}
	ticks := math.Round(d.Seconds() * tickRate)
	if ticks < 1 {
		return 1
	}
	if ticks > math.MaxUint32/2 {
		return math.MaxUint32 / 2
	}
	return uint32(ticks)
}
