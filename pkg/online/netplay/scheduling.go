package netplay

import (
	"math"
	"slices"
)

// DefaultEntityPriority is the base replication priority assigned to entities
// unless overridden with ServerWorld.SetPriority.
const DefaultEntityPriority float32 = 1.0

// Dormancy controls whether an entity participates in per-tick snapshot cloning
// and delta diffing in ServerWorld.
type Dormancy uint8

const (
	// DormancyActive replicates the entity normally according to its priority
	// and update frequency.
	DormancyActive Dormancy = iota
	// DormancyDormant skips per-tick snapshot cloning and delta diffing while
	// keeping the entity alive on clients and included in full snapshots for
	// late joiners. Mutations made via Update while dormant are held until
	// FlushDormancy or SetDormant(id, false) is called.
	DormancyDormant
	// DormancyFlush replicates the entity on the next Step and then transitions
	// back to DormancyDormant automatically.
	DormancyFlush
)

// String returns a human-readable dormancy state name.
func (d Dormancy) String() string {
	switch d {
	case DormancyActive:
		return "active"
	case DormancyDormant:
		return "dormant"
	case DormancyFlush:
		return "flush"
	default:
		return "unknown"
	}
}

type dormantSpan struct {
	startTick uint32
	endTick   uint32
	fromEpoch bool
	state     EntityState
}

type despawnRecord struct {
	id          EntityID
	despawnTick uint32
	hasBorn     bool
	bornTick    uint32
}

type pendingDespawn struct {
	id       EntityID
	hasBorn  bool
	bornTick uint32
}

type peerDeferredState struct {
	existed     bool
	flushUrgent bool
	state       EntityState
}

type entityScore struct {
	id    EntityID
	score float64
}

type scoredDeltaUpdate struct {
	id        EntityID
	mask      uint16
	ent       EntityState
	existed   bool
	baseState EntityState
	score     float64
	wireSize  int
	urgent    bool // new spawn, owner correction, or dormancy flush
}

// SetTickRate configures the expected ServerWorld.Step tick rate in Hz used to
// convert per-entity UpdateFrequency values into step intervals. Values <= 0 or
// non-finite restore the default (60 Hz, or the ticksPerSecond supplied to
// SetPeerBudget).
func (w *ServerWorld) SetTickRate(hz float32) {
	if w == nil {
		return
	}
	if hz <= 0 || math.IsNaN(float64(hz)) || math.IsInf(float64(hz), 0) {
		w.tickRate = 0
		return
	}
	w.tickRate = hz
}

// TickRate returns the effective tick rate in Hz used for UpdateFrequency
// scheduling (defaulting to 60 Hz when neither SetTickRate nor SetPeerBudget
// configured a tick rate).
func (w *ServerWorld) TickRate() float32 {
	if w == nil {
		return defaultBudgetTickRate
	}
	if w.tickRate > 0 {
		return w.tickRate
	}
	if w.peerBudget > 0 && w.budgetPerTick > 0 {
		return float32(math.Round(w.peerBudget / w.budgetPerTick))
	}
	return defaultBudgetTickRate
}

// SetPriority sets the base replication priority for entity id used when
// packing partial deltas under SetPeerBudget. Higher values accumulate faster
// and are packed ahead of lower-priority entities while lower-priority entities
// still accumulate over ticks to avoid starvation. Values <= 0 or non-finite
// reset id to DefaultEntityPriority (1.0). Returns false if id does not exist.
func (w *ServerWorld) SetPriority(id EntityID, priority float32) bool {
	if w == nil {
		return false
	}
	if _, ok := w.entities[id]; !ok {
		return false
	}
	if priority <= 0 || math.IsNaN(float64(priority)) || math.IsInf(float64(priority), 0) {
		priority = DefaultEntityPriority
	}
	m := w.entityMeta(id)
	m.priority = priority
	return true
}

// Priority returns the base replication priority of entity id (DefaultEntityPriority
// when unset) and whether id exists.
func (w *ServerWorld) Priority(id EntityID) (float32, bool) {
	if w == nil {
		return 0, false
	}
	if _, ok := w.entities[id]; !ok {
		return 0, false
	}
	if m := w.meta[id]; m != nil && m.priority > 0 {
		return m.priority, true
	}
	return DefaultEntityPriority, true
}

// SetPriorityFunc installs an optional per-peer priority evaluator invoked
// during priority-accumulator partial delta packing. It receives the target
// peer, the entity's current state, and its base priority, and returns the
// effective priority increment for that tick (non-finite or <= 0 values are
// clamped to a small positive floor so no dirty entity can produce NaN or
// starve indefinitely). Passing nil restores base per-entity priorities.
func (w *ServerWorld) SetPriorityFunc(fn func(peer PeerID, e EntityState, basePriority float32) float32) {
	if w == nil {
		return
	}
	w.priorityFunc = fn
}

// SetUpdateFrequency caps how often entity id replicates steady-state updates
// in Hz relative to TickRate(). A value <= 0 or non-finite removes the limit
// (every tick). Initial spawns, owner corrections, and FlushDormancy updates
// replicate immediately without waiting for the frequency interval. Returns
// false if id does not exist.
func (w *ServerWorld) SetUpdateFrequency(id EntityID, hz float32) bool {
	if w == nil {
		return false
	}
	if _, ok := w.entities[id]; !ok {
		return false
	}
	if hz <= 0 || math.IsNaN(float64(hz)) || math.IsInf(float64(hz), 0) {
		hz = 0
	}
	m := w.entityMeta(id)
	had := m.updateFrequency > 0
	has := hz > 0
	m.updateFrequency = hz
	if !had && has {
		w.freqCount++
	} else if had && !has {
		w.freqCount--
	}
	return true
}

// UpdateFrequency returns entity id's configured maximum replication rate in Hz
// (0 means unlimited / every tick) and whether id exists.
func (w *ServerWorld) UpdateFrequency(id EntityID) (float32, bool) {
	if w == nil {
		return 0, false
	}
	if _, ok := w.entities[id]; !ok {
		return 0, false
	}
	if m := w.meta[id]; m != nil {
		return m.updateFrequency, true
	}
	return 0, true
}

// SetDormancy sets entity id's replication dormancy mode (DormancyActive,
// DormancyDormant, or DormancyFlush). Returns false if id does not exist.
func (w *ServerWorld) SetDormancy(id EntityID, d Dormancy) bool {
	if w == nil {
		return false
	}
	if _, ok := w.entities[id]; !ok {
		return false
	}
	switch d {
	case DormancyActive:
		w.wakeEntity(id, DormancyActive)
		return true
	case DormancyFlush:
		w.wakeEntity(id, DormancyFlush)
		return true
	case DormancyDormant:
		w.enterDormant(id)
		return true
	default:
		return false
	}
}

// SetDormant marks entity id dormant (true -> DormancyDormant) or wakes it
// (false -> DormancyActive). Returns false if id does not exist.
func (w *ServerWorld) SetDormant(id EntityID, dormant bool) bool {
	if dormant {
		return w.SetDormancy(id, DormancyDormant)
	}
	return w.SetDormancy(id, DormancyActive)
}

// FlushDormancy wakes a dormant (or active) entity for one replication tick so
// its latest state replicates on the next Step and then returns automatically
// to DormancyDormant. Returns false if id does not exist.
func (w *ServerWorld) FlushDormancy(id EntityID) bool {
	return w.SetDormancy(id, DormancyFlush)
}

// Dormancy returns entity id's current dormancy state and whether id exists.
func (w *ServerWorld) Dormancy(id EntityID) (Dormancy, bool) {
	if w == nil {
		return DormancyActive, false
	}
	if _, ok := w.entities[id]; !ok {
		return DormancyActive, false
	}
	if m := w.meta[id]; m != nil {
		return m.dormancy, true
	}
	return DormancyActive, true
}

func (w *ServerWorld) ensureActiveIDs() {
	if w.activeIDs != nil {
		return
	}
	w.activeIDs = make(map[EntityID]struct{}, len(w.entities))
	for id := range w.entities {
		if m := w.meta[id]; m != nil && m.isFrozenDormant() {
			continue
		}
		w.activeIDs[id] = struct{}{}
	}
}

func (m *entityReplMeta) isFrozenDormant() bool {
	return m != nil && m.dormancy == DormancyDormant && !m.needsDormantFlush
}

func (w *ServerWorld) enterDormant(id EntityID) {
	m := w.entityMeta(id)
	if m.dormancy == DormancyDormant {
		return
	}
	cur := w.entities[id].Clone()
	m.dormancy = DormancyDormant
	m.frozen = cur
	m.hasFrozen = true

	// If the entity already exists in the latest recorded snapshot with the
	// exact same state, freeze it immediately so even the very next Step skips
	// cloning and diffing it.
	if w.hasTick {
		if lastSnap := w.history[w.lastStepTick]; lastSnap != nil {
			if prev, ok := lastSnap.get(id); ok && diffEntityMask(prev, cur) == 0 {
				changedTick := m.lastChangedTick
				if !m.hasBornTick {
					m.hasBornTick = true
					m.bornTick = w.lastStepTick
					changedTick = w.lastStepTick
					m.lastChangedTick = w.lastStepTick
				}
				w.freezeEntity(id, m, w.lastStepTick+1, changedTick)
				return
			}
		}
	}

	// Entity was newly spawned or mutated since the last Step: flush the
	// captured pre-dormancy snapshot once on the next Step, then freeze.
	if !m.needsDormantFlush {
		m.needsDormantFlush = true
		w.pendingDormantCount++
	}
}

func (w *ServerWorld) freezeEntity(id EntityID, m *entityReplMeta, startTick, changedTick uint32) {
	if w.dormantCount == 0 {
		w.ensureActiveIDs()
	}
	if m.needsDormantFlush {
		m.needsDormantFlush = false
		if w.pendingDormantCount > 0 {
			w.pendingDormantCount--
		}
	}
	m.dormancy = DormancyDormant
	m.dirtySinceStep = false
	if !m.hasFrozen {
		m.frozen = w.entities[id].Clone()
		m.hasFrozen = true
	}
	m.dormantStartTick = startTick
	m.dormantFromEpoch = false
	m.dormantChangedTick = changedTick
	if w.activeIDs != nil {
		delete(w.activeIDs, id)
	}
	w.dormantCount++
	if !m.inRecentDormant && len(w.historyOrder) > 0 && tickAtOrAfter(changedTick, w.historyOrder[0]) {
		w.recentDormant = append(w.recentDormant, id)
		m.inRecentDormant = true
	}
}

func (w *ServerWorld) wakeEntity(id EntityID, target Dormancy) {
	m := w.entityMeta(id)
	wasFrozen := m.isFrozenDormant()
	if wasFrozen && m.hasFrozen && w.hasTick {
		// Record the frozen dormant span covering [dormantStartTick, nextTick)
		// so peers whose ackedTick fell during dormancy diff against m.frozen.
		spanEnd := w.lastStepTick + 1
		if m.dormantFromEpoch || tickAfter(spanEnd, m.dormantStartTick) {
			m.dormantSpans = append(m.dormantSpans, dormantSpan{
				startTick: m.dormantStartTick,
				endTick:   spanEnd,
				fromEpoch: m.dormantFromEpoch,
				state:     m.frozen,
			})
			w.dormantSpanCount++
		}
	}
	if m.needsDormantFlush {
		m.needsDormantFlush = false
		if w.pendingDormantCount > 0 {
			w.pendingDormantCount--
		}
	}
	m.dormancy = target
	m.hasFrozen = false
	m.frozen = EntityState{}
	m.dormantFromEpoch = false
	if wasFrozen {
		if w.dormantCount > 0 {
			w.dormantCount--
		}
		if w.dormantCount == 0 {
			w.activeIDs = nil
		} else if w.activeIDs != nil {
			w.activeIDs[id] = struct{}{}
		}
	}
}

func (w *ServerWorld) finalizeDormantFlushes(tick uint32) {
	if len(w.meta) == 0 {
		return
	}
	for id, m := range w.meta {
		if m == nil {
			continue
		}
		if _, exists := w.entities[id]; !exists {
			continue
		}
		if !m.hasBornTick {
			m.hasBornTick = true
			m.bornTick = tick
			m.lastChangedTick = tick
		}
		if m.dirtySinceStep {
			m.lastChangedTick = tick
			m.dirtySinceStep = false
		}
		if m.dormancy == DormancyFlush {
			m.frozen = w.entities[id].Clone()
			m.hasFrozen = true
			w.freezeEntity(id, m, tick+1, tick)
		} else if m.needsDormantFlush {
			// m.frozen already holds the pre-dormancy snapshot captured at SetDormant.
			w.freezeEntity(id, m, tick+1, tick)
		}
	}
}

// replicatedState returns the entity state currently exposed to clients: the
// frozen snapshot for a dormant (or pending-dormant-flush) entity, or the live
// authoritative state otherwise.
func (w *ServerWorld) replicatedState(id EntityID) (EntityState, bool) {
	e, ok := w.entities[id]
	if !ok {
		return EntityState{}, false
	}
	if m := w.meta[id]; m != nil && m.dormancy == DormancyDormant && m.hasFrozen {
		return m.frozen, true
	}
	return e, true
}

// lookupBaselineEntity resolves entity id's state on peer at baselineTick,
// consulting baseSnap first and then dormant frozen state/spans.
func (w *ServerWorld) lookupBaselineEntity(baseSnap *serverSnapshot, baselineTick uint32, id EntityID) (EntityState, bool) {
	if base, ok := baseSnap.get(id); ok {
		return base, true
	}
	m := w.meta[id]
	if m == nil {
		return EntityState{}, false
	}
	if m.isFrozenDormant() && m.hasFrozen {
		if m.dormantFromEpoch || tickAtOrAfter(baselineTick, m.dormantStartTick) {
			return m.frozen, true
		}
	}
	for i := len(m.dormantSpans) - 1; i >= 0; i-- {
		sp := m.dormantSpans[i]
		if (sp.fromEpoch || tickAtOrAfter(baselineTick, sp.startTick)) && tickBefore(baselineTick, sp.endTick) {
			return sp.state, true
		}
	}
	return EntityState{}, false
}

// prepareInterestEntities returns a read-only slice of all live entities for
// InterestProvider.Prepare without cloning Props of dormant entities.
func (w *ServerWorld) prepareInterestEntities(snap *serverSnapshot) []EntityState {
	if w.dormantCount == 0 {
		return snap.ents
	}
	ents := w.stepEntities[:0]
	if cap(ents) < len(w.entities) {
		ents = make([]EntityState, 0, len(w.entities))
	}
	ents = append(ents, snap.ents...)
	for id, m := range w.meta {
		if m != nil && m.isFrozenDormant() && m.hasFrozen {
			if _, ok := w.entities[id]; ok {
				ents = append(ents, m.frozen)
			}
		}
	}
	w.stepEntities = ents
	return ents
}

func (w *ServerWorld) pruneSchedulingHistory() {
	if len(w.historyOrder) == 0 {
		w.recentDormant = w.recentDormant[:0]
		w.despawnLog = w.despawnLog[:0]
		return
	}
	minTick := w.historyOrder[0]
	if len(w.recentDormant) > 0 {
		n := 0
		for _, id := range w.recentDormant {
			m := w.meta[id]
			if m != nil && m.isFrozenDormant() && tickAfter(m.dormantChangedTick, minTick) {
				w.recentDormant[n] = id
				n++
			} else if m != nil {
				m.inRecentDormant = false
			}
		}
		w.recentDormant = w.recentDormant[:n]
	}
	if len(w.despawnLog) > 0 {
		n := 0
		for _, d := range w.despawnLog {
			if tickAfter(d.despawnTick, minTick) {
				w.despawnLog[n] = d
				n++
			}
		}
		w.despawnLog = w.despawnLog[:n]
	}
	for _, m := range w.meta {
		if m == nil || len(m.dormantSpans) == 0 {
			continue
		}
		n := 0
		for _, sp := range m.dormantSpans {
			if tickAfter(sp.endTick, minTick) {
				m.dormantSpans[n] = sp
				n++
			} else {
				sp.state.Props = nil
				if w.dormantSpanCount > 0 {
					w.dormantSpanCount--
				}
			}
		}
		for i := n; i < len(m.dormantSpans); i++ {
			m.dormantSpans[i] = dormantSpan{}
		}
		m.dormantSpans = m.dormantSpans[:n]
	}
}

func (w *ServerWorld) resetOwnerMeta(id EntityID) {
	m := w.meta[id]
	if m == nil {
		return
	}
	m.hasOwnerSeq = false
	m.lastOwnerSeq = 0
	m.pendingCorrection = false
	m.hasCorrection = false
	m.correctionTick = 0
}

func (w *ServerWorld) effectiveEntityPriority(peerID PeerID, e EntityState) float64 {
	base := DefaultEntityPriority
	if m := w.meta[e.ID]; m != nil && m.priority > 0 {
		base = m.priority
	}
	if w.priorityFunc != nil {
		p := w.priorityFunc(peerID, e, base)
		if math.IsNaN(float64(p)) || math.IsInf(float64(p), 0) || p <= 0 {
			return 1e-4
		}
		return float64(p)
	}
	return float64(base)
}

func (w *ServerWorld) entityDueForFrequency(ps *peerReplState, id EntityID, urgent bool) bool {
	if urgent || w.freqCount == 0 {
		return true
	}
	m := w.meta[id]
	if m == nil || m.updateFrequency <= 0 {
		return true
	}
	if ps.entityLastStep == nil {
		return true
	}
	lastStep := ps.entityLastStep[id]
	if lastStep == 0 {
		return true
	}
	minInterval := float64(w.TickRate()) / float64(m.updateFrequency)
	return float64(w.stepTicks-lastStep)+1e-9 >= minInterval
}

func uvarintSize(v uint64) int {
	n := 1
	for v >= 0x80 {
		v >>= 7
		n++
	}
	return n
}

func entityEncodedSize(id EntityID, mask uint16, e EntityState) int {
	n := uvarintSize(uint64(id)) + 2
	if mask&fieldKind != 0 {
		n += uvarintSize(uint64(e.Kind))
	}
	if mask&fieldX != 0 {
		n += 4
	}
	if mask&fieldY != 0 {
		n += 4
	}
	if mask&fieldVX != 0 {
		n += 4
	}
	if mask&fieldVY != 0 {
		n += 4
	}
	if mask&fieldRotation != 0 {
		n += 4
	}
	if mask&fieldFlags != 0 {
		n += uvarintSize(uint64(e.Flags))
	}
	if mask&fieldProps != 0 {
		n += uvarintSize(uint64(len(e.Props))) + len(e.Props)
	}
	if mask&fieldOwner != 0 {
		n += uvarintSize(uint64(e.Owner))
	}
	return n
}

type scheduledDeltaResult struct {
	payload          []byte
	deferred         map[EntityID]peerDeferredState
	deferredDespawns []EntityID
	packedIDs        []EntityID
	deferredScores   []entityScore
	deferredCount    int
	deferredBytes    int
	// deferredWhole is true when the peer's budget could not cover even a minimal
	// delta packet on this tick (so nothing should be sent).
	deferredWhole bool
	wholeSize     int
	// overflowMaxSize is true when unbounded/full delta exceeds w.maxSize and
	// partial packing cannot fit even a single item (fall back to split full snapshot).
	overflowMaxSize bool
}

// buildScheduledDelta builds a delta packet for peerID from baseSnap at
// baselineTick, applying dormancy skipping, UpdateFrequency throttling, and
// priority-accumulator partial delta packing under SetPeerBudget.
func (w *ServerWorld) buildScheduledDelta(
	tick, baselineTick uint32,
	ps *peerReplState,
	baseSnap *serverSnapshot,
	filtered bool,
	baseIDs, curIDs []EntityID,
	peerID PeerID,
) scheduledDeltaResult {
	var baseDeferred map[EntityID]peerDeferredState
	if ps.sentDeferred != nil {
		baseDeferred = ps.sentDeferred[baselineTick]
	}

	despawns := w.deltaDespawns[:0]
	candidates := w.scoredUpdates[:0]
	var freqDeferred map[EntityID]peerDeferredState

	recordFreqDeferred := func(id EntityID, existed bool, base EntityState, flushUrgent bool) {
		if freqDeferred == nil {
			freqDeferred = make(map[EntityID]peerDeferredState)
		}
		freqDeferred[id] = peerDeferredState{existed: existed, flushUrgent: flushUrgent, state: base}
	}

	var zero EntityState

	evalEntity := func(id EntityID, cur EntityState, base EntityState, existedOnPeer bool, inheritedUrgent bool, ownerCheckPeer PeerID) {
		m := w.meta[id]
		if !existedOnPeer {
			mask := diffEntityMask(zero, cur)
			candidates = append(candidates, scoredDeltaUpdate{
				id:       id,
				mask:     mask,
				ent:      cur,
				existed:  false,
				wireSize: entityEncodedSize(id, mask, cur),
				urgent:   true,
			})
			return
		}
		mask := diffEntityMask(base, cur)
		corrected := false
		if ownerCheckPeer != 0 && cur.Owner == ownerCheckPeer && base.Owner == ownerCheckPeer {
			ownedMask := clientOwnedMaskFor(w.layouts, cur.Kind)
			if m != nil && m.hasCorrection && tickAfter(m.correctionTick, baselineTick) {
				mask |= ownedMask
				corrected = true
			} else {
				mask &^= ownedMask
			}
		}
		if mask == 0 {
			return
		}
		flushUrgent := inheritedUrgent || (m != nil && (m.dormancy == DormancyFlush || m.needsDormantFlush ||
			(m.isFrozenDormant() && tickAfter(m.dormantChangedTick, baselineTick))))
		urgent := corrected || flushUrgent
		if !w.entityDueForFrequency(ps, id, urgent) {
			recordFreqDeferred(id, true, base, flushUrgent)
			return
		}
		candidates = append(candidates, scoredDeltaUpdate{
			id:        id,
			mask:      mask,
			ent:       cur,
			existed:   true,
			baseState: base,
			wireSize:  entityEncodedSize(id, mask, cur),
			urgent:    flushUrgent,
		})
	}

	if filtered {
		i, j := 0, 0
		for i < len(baseIDs) && j < len(curIDs) {
			bi, cj := baseIDs[i], curIDs[j]
			if bi < cj {
				if d, isDef := baseDeferred[bi]; isDef && !d.existed {
					// Never actually spawned on peer; no despawn needed.
				} else {
					despawns = append(despawns, bi)
				}
				i++
			} else if cj < bi {
				if cur, ok := w.replicatedState(cj); ok {
					evalEntity(cj, cur, zero, false, false, peerID)
				}
				j++
			} else {
				// Present in both baseIDs and curIDs.
				d, isDef := baseDeferred[cj]
				if !isDef {
					if m := w.meta[cj]; m != nil && m.isFrozenDormant() && !tickAfter(m.dormantChangedTick, baselineTick) {
						// Steady-state dormant entity unchanged since baselineTick: skip diff completely.
						i++
						j++
						continue
					}
				}
				if cur, ok := w.replicatedState(cj); ok {
					if isDef {
						evalEntity(cj, cur, d.state, d.existed, d.flushUrgent, peerID)
					} else {
						base, existed := w.lookupBaselineEntity(baseSnap, baselineTick, bi)
						evalEntity(cj, cur, base, existed, false, peerID)
					}
				}
				i++
				j++
			}
		}
		for ; i < len(baseIDs); i++ {
			bi := baseIDs[i]
			if d, isDef := baseDeferred[bi]; isDef && !d.existed {
				continue
			}
			despawns = append(despawns, bi)
		}
		for ; j < len(curIDs); j++ {
			cj := curIDs[j]
			if cur, ok := w.replicatedState(cj); ok {
				evalEntity(cj, cur, zero, false, false, peerID)
			}
		}
	} else {
		// Unfiltered path: O(active + recentDormant + baseDeferred + despawnLog).
		for i := range baseSnap.ents {
			id := baseSnap.ents[i].ID
			if _, ok := w.entities[id]; !ok {
				if d, isDef := baseDeferred[id]; isDef && !d.existed {
					continue
				}
				despawns = append(despawns, id)
			}
		}
		for _, dl := range w.despawnLog {
			if tickAfter(dl.despawnTick, baselineTick) {
				if dl.hasBorn && tickAfter(dl.bornTick, baselineTick) {
					continue
				}
				if d, isDef := baseDeferred[dl.id]; isDef && !d.existed {
					continue
				}
				despawns = append(despawns, dl.id)
			}
		}
		for id, d := range baseDeferred {
			if d.existed {
				if _, ok := w.entities[id]; !ok {
					despawns = append(despawns, id)
				}
			}
		}
		if len(despawns) > 1 {
			slices.Sort(despawns)
			despawns = slices.Compact(despawns)
		}

		// Evaluate active entities (all entities when dormantCount == 0, only activeIDs otherwise).
		if w.dormantCount == 0 {
			for id := range w.entities {
				cur, ok := w.replicatedState(id)
				if !ok {
					continue
				}
				if d, isDef := baseDeferred[id]; isDef {
					evalEntity(id, cur, d.state, d.existed, d.flushUrgent, peerID)
				} else {
					base, existed := w.lookupBaselineEntity(baseSnap, baselineTick, id)
					evalEntity(id, cur, base, existed, false, peerID)
				}
			}
		} else {
			for id := range w.activeIDs {
				cur, ok := w.replicatedState(id)
				if !ok {
					continue
				}
				if d, isDef := baseDeferred[id]; isDef {
					evalEntity(id, cur, d.state, d.existed, d.flushUrgent, peerID)
				} else {
					base, existed := w.lookupBaselineEntity(baseSnap, baselineTick, id)
					evalEntity(id, cur, base, existed, false, peerID)
				}
			}
			// Check entities that recently became dormant after baselineTick.
			for _, id := range w.recentDormant {
				m := w.meta[id]
				if m == nil || !m.isFrozenDormant() || !tickAfter(m.dormantChangedTick, baselineTick) {
					continue
				}
				if _, alreadyInDeferred := baseDeferred[id]; alreadyInDeferred {
					continue
				}
				cur, ok := w.replicatedState(id)
				if !ok {
					continue
				}
				base, existed := w.lookupBaselineEntity(baseSnap, baselineTick, id)
				evalEntity(id, cur, base, existed, true, peerID)
			}
			// Check any dormant entity that still had a deferred update at baselineTick.
			for id, d := range baseDeferred {
				if _, isActive := w.activeIDs[id]; isActive {
					continue
				}
				cur, ok := w.replicatedState(id)
				if !ok {
					continue
				}
				evalEntity(id, cur, d.state, d.existed, d.flushUrgent, peerID)
			}
		}
	}

	res := w.packScheduledDelta(tick, baselineTick, ps, baseSnap, baseDeferred, despawns, candidates, freqDeferred, peerID)

	clear(candidates)
	w.deltaDespawns = despawns[:0]
	w.scoredUpdates = candidates[:0]
	return res
}

func (w *ServerWorld) packScheduledDelta(
	tick, baselineTick uint32,
	ps *peerReplState,
	baseSnap *serverSnapshot,
	baseDeferred map[EntityID]peerDeferredState,
	despawns []EntityID,
	candidates []scoredDeltaUpdate,
	deferred map[EntityID]peerDeferredState,
	peerID PeerID,
) scheduledDeltaResult {
	headerBase := replHeaderSize +
		uvarintSize(uint64(tick)) +
		uvarintSize(uint64(baselineTick)) +
		uvarintSize(uint64(ps.lastInputSeq))

	despawnsBytes := 0
	for _, id := range despawns {
		despawnsBytes += uvarintSize(uint64(id))
	}
	updatesBytes := 0
	for i := range candidates {
		updatesBytes += candidates[i].wireSize
	}
	fullSize := headerBase + uvarintSize(uint64(len(despawns))) + despawnsBytes + uvarintSize(uint64(len(candidates))) + updatesBytes

	// Fast path: unlimited budget (or full delta fits comfortably within budget and maxSize).
	if w.peerBudget <= 0 {
		if fullSize > w.maxSize {
			return scheduledDeltaResult{overflowMaxSize: true, wholeSize: fullSize}
		}
		return w.finishDeltaEncode(tick, baselineTick, ps, despawns, candidates, deferred, nil, nil, 0, 0)
	}

	if fullSize <= w.maxSize && float64(fullSize) <= ps.budget {
		return w.finishDeltaEncode(tick, baselineTick, ps, despawns, candidates, deferred, nil, nil, 0, 0)
	}

	// Partial delta packing under SetPeerBudget.
	// Compute per-candidate priority scores without mutating ps.accum until the
	// send or budget deferral actually commits.
	if len(candidates) > 0 {
		for i := range candidates {
			prio := w.effectiveEntityPriority(peerID, candidates[i].ent)
			var prev float64
			if ps.accum != nil {
				prev = ps.accum[candidates[i].id]
			}
			candidates[i].score = prev + prio
		}
		slices.SortFunc(candidates, func(a, b scoredDeltaUpdate) int {
			if a.score > b.score {
				return -1
			}
			if a.score < b.score {
				return 1
			}
			if a.id < b.id {
				return -1
			}
			if a.id > b.id {
				return 1
			}
			return 0
		})
	}

	collectDeferredScores := func(from int) []entityScore {
		if from >= len(candidates) {
			return nil
		}
		scores := make([]entityScore, len(candidates)-from)
		for i := from; i < len(candidates); i++ {
			scores[i-from] = entityScore{id: candidates[i].id, score: candidates[i].score}
		}
		return scores
	}

	bucketFull := ps.budget >= w.peerBudget
	capBytes := int(math.Floor(ps.budget))
	if capBytes > w.maxSize {
		capBytes = w.maxSize
	}

	// If bucket is in debt or cannot cover even an empty delta header, defer the tick
	// unless the bucket is full (to prevent starving an oversized packet).
	if ps.budget <= 0 && !bucketFull {
		return scheduledDeltaResult{
			deferredWhole:  true,
			wholeSize:      fullSize,
			deferredScores: collectDeferredScores(0),
		}
	}

	emptyPacketSize := headerBase + 2 // 0 despawns + 0 updates
	if len(despawns) == 0 && len(candidates) == 0 {
		if emptyPacketSize > capBytes && !bucketFull {
			return scheduledDeltaResult{deferredWhole: true, wholeSize: emptyPacketSize}
		}
		return w.finishDeltaEncode(tick, baselineTick, ps, nil, nil, deferred, nil, nil, 0, 0)
	}

	// Pack despawns first up to capBytes, allowing a single oversized despawn
	// when bucketFull (matching head-of-line reservation for updates) so mass
	// despawns never bypass the peer budget.
	packedDespawns := despawns
	var deferredDespawns []EntityID
	deferredDespawnCount := 0
	deferredDespawnBytes := 0
	if len(despawns) > 0 {
		used := headerBase + 1 // header + 0 updates varint placeholder
		keep := 0
		for _, id := range despawns {
			idBytes := uvarintSize(uint64(id))
			nextSize := used + uvarintSize(uint64(keep+1)) + idBytes
			if nextSize > capBytes {
				if keep == 0 {
					if nextSize > w.maxSize {
						return scheduledDeltaResult{overflowMaxSize: true, wholeSize: fullSize}
					}
					if bucketFull {
						used += idBytes
						keep = 1
						break
					}
					return scheduledDeltaResult{
						deferredWhole:  true,
						wholeSize:      fullSize,
						deferredScores: collectDeferredScores(0),
					}
				}
				break
			}
			used += idBytes
			keep++
		}
		if keep < len(despawns) {
			deferredDespawns = slices.Clone(despawns[keep:])
			deferredDespawnCount = len(deferredDespawns)
			if deferred == nil {
				deferred = make(map[EntityID]peerDeferredState, deferredDespawnCount+len(candidates))
			}
			for _, id := range deferredDespawns {
				var base EntityState
				if d, ok := baseDeferred[id]; ok && d.existed {
					base = d.state
				} else {
					base, _ = w.lookupBaselineEntity(baseSnap, baselineTick, id)
				}
				deferred[id] = peerDeferredState{existed: true, state: base}
				deferredDespawnBytes += uvarintSize(uint64(id))
			}
			packedDespawns = despawns[:keep]
		}
	}

	// Compute bytes already committed to header + packedDespawns.
	packedDespawnBytes := 0
	for _, id := range packedDespawns {
		packedDespawnBytes += uvarintSize(uint64(id))
	}
	prefixBytes := headerBase + uvarintSize(uint64(len(packedDespawns))) + packedDespawnBytes

	// Greedily pack highest-priority updates up to capBytes, preserving
	// head-of-line reservation so a larger high-priority entity is never starved
	// behind tiny low-priority entities.
	packCount := 0
	packedUpdateBytes := 0
	for i := range candidates {
		nextBytes := packedUpdateBytes + candidates[i].wireSize
		total := prefixBytes + uvarintSize(uint64(packCount+1)) + nextBytes
		if total <= capBytes {
			packCount++
			packedUpdateBytes = nextBytes
			continue
		}
		if packCount == 0 && len(packedDespawns) == 0 {
			// Single highest-priority entity exceeds maxSize: fall back to full
			// snapshot splitting (or ErrPayloadTooLarge) instead of stalling forever.
			if total > w.maxSize {
				return scheduledDeltaResult{overflowMaxSize: true, wholeSize: fullSize}
			}
			if bucketFull {
				// Bucket is full: admit this single oversized entity (leaving bucket in debt) so it never starves.
				packCount = 1
				packedUpdateBytes = nextBytes
			} else {
				return scheduledDeltaResult{
					deferredWhole:  true,
					wholeSize:      fullSize,
					deferredScores: collectDeferredScores(0),
				}
			}
		}
		break
	}

	if packCount == 0 && len(packedDespawns) == 0 {
		return scheduledDeltaResult{
			deferredWhole:  true,
			wholeSize:      fullSize,
			deferredScores: collectDeferredScores(0),
		}
	}

	deferredUpdateCount := len(candidates) - packCount
	deferredUpdateBytes := 0
	if deferredUpdateCount > 0 {
		if deferred == nil {
			deferred = make(map[EntityID]peerDeferredState, deferredUpdateCount)
		}
		for i := packCount; i < len(candidates); i++ {
			c := candidates[i]
			deferred[c.id] = peerDeferredState{existed: c.existed, flushUrgent: c.urgent, state: c.baseState}
			deferredUpdateBytes += c.wireSize
		}
	}

	return w.finishDeltaEncode(
		tick,
		baselineTick,
		ps,
		packedDespawns,
		candidates[:packCount],
		deferred,
		deferredDespawns,
		collectDeferredScores(packCount),
		deferredUpdateCount+deferredDespawnCount,
		deferredUpdateBytes+deferredDespawnBytes,
	)
}

func (w *ServerWorld) finishDeltaEncode(
	tick, baselineTick uint32,
	ps *peerReplState,
	despawns []EntityID,
	packed []scoredDeltaUpdate,
	deferred map[EntityID]peerDeferredState,
	deferredDespawns []EntityID,
	deferredScores []entityScore,
	deferredCount, deferredBytes int,
) scheduledDeltaResult {
	var packedIDs []EntityID
	if len(packed) > 0 {
		// Canonical wire order: ascending EntityID.
		if len(packed) > 1 {
			slices.SortFunc(packed, func(a, b scoredDeltaUpdate) int {
				if a.id < b.id {
					return -1
				}
				if a.id > b.id {
					return 1
				}
				return 0
			})
		}
		packedIDs = w.stepPackedIDs[:0]
		for i := range packed {
			packedIDs = append(packedIDs, packed[i].id)
		}
		w.stepPackedIDs = packedIDs
	}

	updates := w.deltaUpdates[:0]
	for i := range packed {
		updates = append(updates, encodedDeltaUpdate{
			id:   packed[i].id,
			mask: packed[i].mask,
			ent:  packed[i].ent,
		})
	}
	payload := encodeDeltaPacket(w.epoch, tick, baselineTick, ps.lastInputSeq, despawns, updates)
	clear(updates)
	w.deltaUpdates = updates[:0]

	return scheduledDeltaResult{
		payload:          payload,
		deferred:         deferred,
		deferredDespawns: deferredDespawns,
		packedIDs:        packedIDs,
		deferredScores:   deferredScores,
		deferredCount:    deferredCount,
		deferredBytes:    deferredBytes,
	}
}

func (w *ServerWorld) commitScheduledSend(ps *peerReplState, res *scheduledDeltaResult) {
	if len(res.packedIDs) > 0 {
		for _, id := range res.packedIDs {
			if ps.accum != nil {
				delete(ps.accum, id)
			}
			if w.freqCount > 0 {
				if ps.entityLastStep == nil {
					ps.entityLastStep = make(map[EntityID]uint64, len(res.packedIDs))
				}
				ps.entityLastStep[id] = w.stepTicks
			}
		}
	}
	w.commitDeferredScores(ps, res.deferredScores)
}

func (w *ServerWorld) commitDeferredScores(ps *peerReplState, scores []entityScore) {
	if len(scores) == 0 {
		return
	}
	if ps.accum == nil {
		ps.accum = make(map[EntityID]float64, len(scores))
	}
	for _, sc := range scores {
		ps.accum[sc.id] = sc.score
	}
}

func mergeSortedIDs(a, b []EntityID, dst []EntityID) []EntityID {
	dst = dst[:0]
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		if a[i] < b[j] {
			dst = append(dst, a[i])
			i++
		} else if b[j] < a[i] {
			dst = append(dst, b[j])
			j++
		} else {
			dst = append(dst, a[i])
			i++
			j++
		}
	}
	dst = append(dst, a[i:]...)
	dst = append(dst, b[j:]...)
	return dst
}

func (w *ServerWorld) recordPeerDeferred(ps *peerReplState, tick uint32, deferred map[EntityID]peerDeferredState) {
	if len(deferred) == 0 {
		if ps.sentDeferred != nil {
			delete(ps.sentDeferred, tick)
		}
		return
	}
	if ps.sentDeferred == nil {
		ps.sentDeferred = make(map[uint32]map[EntityID]peerDeferredState)
	}
	ps.sentDeferred[tick] = deferred
}

func (w *ServerWorld) encodeFullReplicated(tick, lastInputSeq uint32, filtered bool, ids []EntityID) ([][]byte, error) {
	if w.dormantCount == 0 && w.pendingDormantCount == 0 {
		if !filtered {
			return w.encodeFull(tick, lastInputSeq)
		}
		return w.encodeFullSubset(tick, lastInputSeq, ids)
	}
	// Build a temporary view using frozen state for dormant entities so late
	// joiners see the exact last replicated state.
	ents := make(map[EntityID]EntityState, len(w.entities))
	for id := range w.entities {
		if st, ok := w.replicatedState(id); ok {
			ents[id] = st
		}
	}
	maxSize := w.maxSize
	if maxSize == 0 {
		maxSize = DefaultMaxSnapshotSize
	}
	if !filtered {
		if full := encodeFullSnapshotWithInputSeq(w.epoch, tick, lastInputSeq, ents); len(full) <= maxSize {
			return [][]byte{full}, nil
		}
		return encodeFullSnapshotPartsWithInputSeq(w.epoch, tick, lastInputSeq, ents, maxSize)
	}
	if full := encodeFullSnapshotIDs(w.epoch, tick, lastInputSeq, ents, ids); len(full) <= maxSize {
		return [][]byte{full}, nil
	}
	return encodeFullSnapshotPartsIDs(w.epoch, tick, lastInputSeq, ents, ids, maxSize)
}

func (w *ServerWorld) cleanupSchedulingForDespawn(id EntityID) {
	m := w.meta[id]
	if m != nil {
		if m.updateFrequency > 0 && w.freqCount > 0 {
			w.freqCount--
		}
		if m.needsDormantFlush && w.pendingDormantCount > 0 {
			w.pendingDormantCount--
		}
		if len(m.dormantSpans) > 0 {
			if w.dormantSpanCount >= len(m.dormantSpans) {
				w.dormantSpanCount -= len(m.dormantSpans)
			} else {
				w.dormantSpanCount = 0
			}
		}
		if m.isFrozenDormant() {
			if w.dormantCount > 0 {
				w.dormantCount--
			}
			if w.dormantCount == 0 {
				w.activeIDs = nil
			}
		}
		// If the entity was ever omitted from a snapshot in history (dormant now
		// or previously), record a pending despawn so peers whose baseline omitted
		// it still receive a wire despawn.
		if m.isFrozenDormant() || m.hasFrozen || len(m.dormantSpans) > 0 {
			w.pendingDespawns = append(w.pendingDespawns, pendingDespawn{
				id:       id,
				hasBorn:  m.hasBornTick,
				bornTick: m.bornTick,
			})
		}
	}
	if w.activeIDs != nil {
		delete(w.activeIDs, id)
	}
	for _, ps := range w.peers {
		if ps.accum != nil {
			delete(ps.accum, id)
		}
		if ps.entityLastStep != nil {
			delete(ps.entityLastStep, id)
		}
	}
}

func (w *ServerWorld) hasSchedulingActive() bool {
	return w.peerBudget > 0 || w.dormantCount > 0 || w.pendingDormantCount > 0 || w.dormantSpanCount > 0 || w.freqCount > 0 || w.priorityFunc != nil || len(w.recentDormant) > 0 || len(w.despawnLog) > 0
}
