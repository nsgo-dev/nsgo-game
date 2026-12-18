package ai

import (
	"math"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/tagmatch"
)

const (
	defaultSmartCellSize = 64.0
	maxSmartQueryDepth   = 16
)

// SmartSlot is one interaction point on a SmartObject, such as a seat on a bench or a place at a workstation.
// X and Y give the slot's local offset relative to the owning SmartObject, and Facing is its local orientation
// in radians relative to the object's Rotation (0 = +X, pi/2 = +Y). Behavior names what an agent does there,
// with optional Params interpreted by the game or a behavior-tree action. Agent is the ID of the agent holding
// the slot, empty when the slot is free. Lease is the remaining duration before a timed claim expires (0 for an
// untimed claim held until explicitly released or disabled).
type SmartSlot struct {
	ID       string
	X, Y     float64
	Facing   float64
	Tags     []string
	Behavior string
	Params   map[string]any
	Agent    string
	Lease    time.Duration
}

// SmartObject is a world object that advertises interaction slots.
// Only enabled objects are found by queries and can be claimed. Tags are object-level activity tags inherited
// by every slot on the object during query matching.
type SmartObject struct {
	ID       string
	X, Y     float64
	Rotation float64
	Tags     []string
	Enabled  bool
	Slots    []SmartSlot
}

// SmartTagQuery is a nestable all/any/none gameplay-tag query evaluated with hierarchical parent matching
// (for example, "activity.rest.sit" matches "activity.rest" and "activity").
type SmartTagQuery struct {
	All        []string
	Any        []string
	None       []string
	AllNested  []SmartTagQuery
	AnyNested  []SmartTagQuery
	NoneNested []SmartTagQuery
}

// SmartQuery filters free slots on enabled objects within a search radius.
// A slot matches when the union of its object's Tags and its own Tags satisfies every tag in Tags
// (using hierarchical gameplay-tag parent matching), satisfies TagQuery when non-nil, and satisfies
// Filter when non-nil.
type SmartQuery struct {
	Tags     []string
	TagQuery *SmartTagQuery
	Filter   func(SmartObject, SmartSlot) bool
}

// SmartClaim names a slot on an object and, once granted, the agent holding it.
type SmartClaim struct{ ObjectID, SlotID, Agent string }

// SmartSnapshot is the full registry state, objects sorted by ID and slots by ID, for saves and rollback.
type SmartSnapshot struct{ Objects []SmartObject }

type smartCellKey struct{ x, y int64 }

// smartGrid is a deterministic float64 uniform-grid spatial hash indexing point smart objects by ID.
type smartGrid struct {
	cellSize float64
	cells    map[smartCellKey][]string
	objCell  map[string]smartCellKey
}

func newSmartGrid(cellSize float64) *smartGrid {
	return &smartGrid{
		cellSize: cellSize,
		cells:    make(map[smartCellKey][]string),
		objCell:  make(map[string]smartCellKey),
	}
}

func (g *smartGrid) cellOf(x, y float64) smartCellKey {
	return smartCellKey{
		x: clampSmartCell(math.Floor(x / g.cellSize)),
		y: clampSmartCell(math.Floor(y / g.cellSize)),
	}
}

func clampSmartCell(v float64) int64 {
	const (
		minCell = math.MinInt64 + 1
		maxCell = math.MaxInt64 - 1
	)
	if v <= -0x1p63 {
		return minCell
	}
	if v >= 0x1p63 {
		return maxCell
	}
	n := int64(v)
	if n < minCell {
		return minCell
	}
	if n > maxCell {
		return maxCell
	}
	return n
}

func (g *smartGrid) clear() {
	clear(g.cells)
	clear(g.objCell)
}

func (g *smartGrid) upsert(id string, x, y float64) {
	key := g.cellOf(x, y)
	if prev, ok := g.objCell[id]; ok {
		if prev == key {
			return
		}
		g.removeFromCell(prev, id)
	}
	g.cells[key] = append(g.cells[key], id)
	g.objCell[id] = key
}

func (g *smartGrid) remove(id string) {
	if prev, ok := g.objCell[id]; ok {
		g.removeFromCell(prev, id)
		delete(g.objCell, id)
	}
}

func (g *smartGrid) removeFromCell(key smartCellKey, id string) {
	bucket := g.cells[key]
	for i, existing := range bucket {
		if existing == id {
			last := len(bucket) - 1
			bucket[i] = bucket[last]
			bucket[last] = ""
			bucket = bucket[:last]
			if len(bucket) == 0 {
				delete(g.cells, key)
			} else {
				g.cells[key] = bucket
			}
			return
		}
	}
}

func (g *smartGrid) queryCircle(x, y, r float64) []string {
	if len(g.objCell) == 0 {
		return nil
	}
	minX := clampSmartCell(math.Floor((x - r) / g.cellSize))
	maxX := clampSmartCell(math.Floor((x + r) / g.cellSize))
	minY := clampSmartCell(math.Floor((y - r) / g.cellSize))
	maxY := clampSmartCell(math.Floor((y + r) / g.cellSize))

	// When the queried cell span exceeds the number of indexed objects, scan objCell directly
	// so huge query radii stay O(N) instead of iterating millions of empty cells.
	dx := uint64(maxX) - uint64(minX)
	dy := uint64(maxY) - uint64(minY)
	limit := uint64(len(g.objCell))
	if dx >= limit || dy >= limit || (dx+1) > limit/(dy+1) {
		out := make([]string, 0, len(g.objCell))
		for id := range g.objCell {
			out = append(out, id)
		}
		return out
	}

	var out []string
	for cy := minY; cy <= maxY; cy++ {
		for cx := minX; cx <= maxX; cx++ {
			if bucket := g.cells[smartCellKey{cx, cy}]; len(bucket) > 0 {
				out = append(out, bucket...)
			}
		}
	}
	return out
}

// SmartObjects is a deterministic spatial-hash-indexed registry of smart objects and their slot claims.
// It is safe for concurrent use, and release or filter callbacks may re-enter the registry without deadlocking.
type SmartObjects struct {
	mu         sync.Mutex
	cellSize   float64
	objects    map[string]SmartObject
	grid       *smartGrid
	onReleased func(SmartClaim)
}

// NewSmartObjects returns an empty registry backed by a spatial hash with the default cell size (64).
func NewSmartObjects() *SmartObjects {
	return NewSmartObjectsWithCellSize(defaultSmartCellSize)
}

// NewSmartObjectsWithCellSize returns an empty registry backed by a spatial hash with uniform square cells of
// cellSize units. Non-positive or non-finite values fall back to the default cell size (64).
func NewSmartObjectsWithCellSize(cellSize float64) *SmartObjects {
	if !(cellSize > 0) || math.IsInf(cellSize, 0) {
		cellSize = defaultSmartCellSize
	}
	return &SmartObjects{
		cellSize: cellSize,
		objects:  make(map[string]SmartObject),
		grid:     newSmartGrid(cellSize),
	}
}

func (s *SmartObjects) ensureInitLocked() {
	if s.cellSize <= 0 || math.IsInf(s.cellSize, 0) {
		s.cellSize = defaultSmartCellSize
	}
	if s.objects == nil {
		s.objects = make(map[string]SmartObject)
	}
	if s.grid == nil {
		s.grid = newSmartGrid(s.cellSize)
	}
}

// SetOnReleased sets the callback run after a claim is released, whether by Release, ReleaseAll, Disable,
// Unregister, Register replacing an object, or lease expiration in Step.
func (s *SmartObjects) SetOnReleased(fn func(SmartClaim)) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.onReleased = fn
	s.mu.Unlock()
}

// Register adds or replaces an object, enabled. The registry keeps its own copy of the object, its tags,
// its slots and their params, sorted by slot ID, so later changes to o do not reach it. Objects with an empty
// ID or non-finite coordinates or rotation are ignored; slots with an empty ID, duplicate ID, or non-finite
// coordinates or facing are dropped. Replacing an existing object releases any active claims on the previous
// version through the release callback.
func (s *SmartObjects) Register(o SmartObject) {
	if s == nil || o.ID == "" || !isFiniteSmart64(o.X) || !isFiniteSmart64(o.Y) || !isFiniteSmart64(o.Rotation) {
		return
	}
	cleaned := sanitizeSmartObject(o)
	cleaned.Enabled = true

	var released []SmartClaim
	var cb func(SmartClaim)

	s.mu.Lock()
	s.ensureInitLocked()
	if prev, existed := s.objects[cleaned.ID]; existed {
		for _, sl := range prev.Slots {
			if sl.Agent != "" {
				released = append(released, SmartClaim{ObjectID: prev.ID, SlotID: sl.ID, Agent: sl.Agent})
			}
		}
		cb = s.onReleased
	}
	s.objects[cleaned.ID] = cleaned
	s.grid.upsert(cleaned.ID, cleaned.X, cleaned.Y)
	s.mu.Unlock()

	if cb != nil {
		for _, c := range released {
			cb(c)
		}
	}
}

// Unregister removes an object from the registry, releasing every active claim on it in slot order
// through the release callback after the object is removed.
func (s *SmartObjects) Unregister(id string) {
	if s == nil || id == "" {
		return
	}
	var released []SmartClaim
	var cb func(SmartClaim)

	s.mu.Lock()
	o, ok := s.objects[id]
	if !ok {
		s.mu.Unlock()
		return
	}
	for _, sl := range o.Slots {
		if sl.Agent != "" {
			released = append(released, SmartClaim{ObjectID: id, SlotID: sl.ID, Agent: sl.Agent})
		}
	}
	delete(s.objects, id)
	if s.grid != nil {
		s.grid.remove(id)
	}
	cb = s.onReleased
	s.mu.Unlock()

	if cb != nil {
		for _, c := range released {
			cb(c)
		}
	}
}

// SetPosition updates the world position and rotation of a registered object and refreshes its spatial hash
// entry. It returns false when id is unknown or any coordinate or rotation is non-finite.
func (s *SmartObjects) SetPosition(id string, x, y, rotation float64) bool {
	if s == nil || id == "" || !isFiniteSmart64(x) || !isFiniteSmart64(y) || !isFiniteSmart64(rotation) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.objects[id]
	if !ok {
		return false
	}
	o.X = x
	o.Y = y
	o.Rotation = rotation
	s.objects[id] = o
	if o.Enabled {
		s.ensureInitLocked()
		s.grid.upsert(id, x, y)
	}
	return true
}

// Object returns a deep copy of the registered object named id.
func (s *SmartObjects) Object(id string) (SmartObject, bool) {
	if s == nil || id == "" {
		return SmartObject{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.objects[id]
	if !ok {
		return SmartObject{}, false
	}
	return cloneSmartObject(o), true
}

// Slot returns a deep copy of slotID on objID.
func (s *SmartObjects) Slot(objID, slotID string) (SmartSlot, bool) {
	if s == nil || objID == "" || slotID == "" {
		return SmartSlot{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.objects[objID]
	if !ok {
		return SmartSlot{}, false
	}
	for _, sl := range o.Slots {
		if sl.ID == slotID {
			return cloneSmartSlot(sl), true
		}
	}
	return SmartSlot{}, false
}

// SlotWorldPose computes the world-space position (x, y) and facing angle (radians) of slotID on objID,
// rotating the slot's local offset (X, Y) by the object's Rotation and adding the object's world position.
func (s *SmartObjects) SlotWorldPose(objID, slotID string) (x, y, facing float64, ok bool) {
	if s == nil || objID == "" || slotID == "" {
		return 0, 0, 0, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	o, found := s.objects[objID]
	if !found {
		return 0, 0, 0, false
	}
	for _, sl := range o.Slots {
		if sl.ID == slotID {
			wx, wy, wf := smartSlotWorldPose(o, sl)
			return wx, wy, wf, true
		}
	}
	return 0, 0, 0, false
}

func smartSlotWorldPose(o SmartObject, sl SmartSlot) (x, y, facing float64) {
	cosR, sinR := math.Cos(o.Rotation), math.Sin(o.Rotation)
	wx := o.X + cosR*sl.X - sinR*sl.Y
	wy := o.Y + sinR*sl.X + cosR*sl.Y
	return wx, wy, o.Rotation + sl.Facing
}

// FindInRadius returns the free slots matching q on enabled objects within r of (x, y), ordered by object ID
// then slot ID. The returned claims have no Agent; pass their IDs to Claim. Non-finite coordinates or radii,
// or negative radii, return nil.
func (s *SmartObjects) FindInRadius(x, y, r float64, q SmartQuery) []SmartClaim {
	if s == nil || !isFiniteSmart64(x) || !isFiniteSmart64(y) || !isFiniteSmart64(r) || r < 0 {
		return nil
	}

	type filterCandidate struct {
		obj  SmartObject
		slot SmartSlot
	}

	s.mu.Lock()
	if len(s.objects) == 0 || s.grid == nil {
		s.mu.Unlock()
		return nil
	}
	ids := s.grid.queryCircle(x, y, r)
	if len(ids) == 0 {
		s.mu.Unlock()
		return nil
	}

	var out []SmartClaim
	var pending []filterCandidate
	for _, id := range ids {
		o, ok := s.objects[id]
		if !ok || !o.Enabled {
			continue
		}
		if math.Hypot(o.X-x, o.Y-y) > r {
			continue
		}
		for _, sl := range o.Slots {
			if sl.Agent != "" {
				continue
			}
			if !smartTagsMatch(o.Tags, sl.Tags, q.Tags, q.TagQuery) {
				continue
			}
			if q.Filter != nil {
				pending = append(pending, filterCandidate{obj: cloneSmartObject(o), slot: cloneSmartSlot(sl)})
			} else {
				out = append(out, SmartClaim{ObjectID: o.ID, SlotID: sl.ID})
			}
		}
	}
	s.mu.Unlock()

	if q.Filter != nil {
		sort.Slice(pending, func(i, j int) bool {
			if pending[i].obj.ID != pending[j].obj.ID {
				return pending[i].obj.ID < pending[j].obj.ID
			}
			return pending[i].slot.ID < pending[j].slot.ID
		})
		for _, cand := range pending {
			if q.Filter(cand.obj, cand.slot) {
				out = append(out, SmartClaim{ObjectID: cand.obj.ID, SlotID: cand.slot.ID})
			}
		}
		return out
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].ObjectID != out[j].ObjectID {
			return out[i].ObjectID < out[j].ObjectID
		}
		return out[i].SlotID < out[j].SlotID
	})
	return out
}

func smartHasTag(objTags, slotTags []string, need string) bool {
	return tagmatch.HasTag(objTags, need) || tagmatch.HasTag(slotTags, need)
}

func smartTagsMatch(objTags, slotTags, need []string, q *SmartTagQuery) bool {
	for _, n := range need {
		if !smartHasTag(objTags, slotTags, n) {
			return false
		}
	}
	if q != nil {
		matched, exceeded := smartTagQueryMatches(objTags, slotTags, q, 1)
		if exceeded || !matched {
			return false
		}
	}
	return true
}

func smartTagQueryMatches(objTags, slotTags []string, q *SmartTagQuery, depth int) (matched, depthExceeded bool) {
	if q == nil {
		return true, false
	}
	if depth > maxSmartQueryDepth {
		return false, true
	}
	for _, t := range q.All {
		if !smartHasTag(objTags, slotTags, t) {
			return false, false
		}
	}
	for i := range q.AllNested {
		ok, exceeded := smartTagQueryMatches(objTags, slotTags, &q.AllNested[i], depth+1)
		if exceeded {
			return false, true
		}
		if !ok {
			return false, false
		}
	}
	if len(q.Any) > 0 || len(q.AnyNested) > 0 {
		ok := false
		for _, t := range q.Any {
			if smartHasTag(objTags, slotTags, t) {
				ok = true
				break
			}
		}
		if !ok {
			for i := range q.AnyNested {
				subOK, exceeded := smartTagQueryMatches(objTags, slotTags, &q.AnyNested[i], depth+1)
				if exceeded {
					return false, true
				}
				if subOK {
					ok = true
					break
				}
			}
		}
		if !ok {
			return false, false
		}
	}
	for _, t := range q.None {
		if smartHasTag(objTags, slotTags, t) {
			return false, false
		}
	}
	for i := range q.NoneNested {
		subOK, exceeded := smartTagQueryMatches(objTags, slotTags, &q.NoneNested[i], depth+1)
		if exceeded {
			return false, true
		}
		if subOK {
			return false, false
		}
	}
	return true, false
}

// Claim gives slot on object obj to agent without a lease timeout. It fails when the agent ID is empty,
// the object is unknown or disabled, the slot does not exist, or another claim holds it.
func (s *SmartObjects) Claim(agent, obj, slot string) (SmartClaim, bool) {
	return s.ClaimWithTimeout(agent, obj, slot, 0)
}

// ClaimWithTimeout gives slot on object obj to agent with an optional lease duration ttl.
// When ttl > 0, Step decrements the lease and releases the claim automatically once it expires.
// When ttl == 0, the claim stays active until released or the object is disabled or unregistered.
// Negative ttl values are refused.
func (s *SmartObjects) ClaimWithTimeout(agent, obj, slot string, ttl time.Duration) (SmartClaim, bool) {
	if s == nil || agent == "" || obj == "" || slot == "" || ttl < 0 {
		return SmartClaim{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.objects[obj]
	if !ok || !o.Enabled {
		return SmartClaim{}, false
	}
	for i := range o.Slots {
		if o.Slots[i].ID == slot {
			if o.Slots[i].Agent != "" {
				return SmartClaim{}, false
			}
			o.Slots[i].Agent = agent
			o.Slots[i].Lease = ttl
			return SmartClaim{ObjectID: obj, SlotID: slot, Agent: agent}, true
		}
	}
	return SmartClaim{}, false
}

// Use reports whether c is still held: the object is enabled and the slot belongs to c.Agent.
// A behavior calls it each step to learn whether the claim was lost.
func (s *SmartObjects) Use(c SmartClaim) bool {
	if s == nil || c.Agent == "" || c.ObjectID == "" || c.SlotID == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.objects[c.ObjectID]
	if !ok || !o.Enabled {
		return false
	}
	for _, sl := range o.Slots {
		if sl.ID == c.SlotID {
			return sl.Agent == c.Agent
		}
	}
	return false
}

// Release frees the slot c holds and runs the release callback. It reports false, and does nothing,
// when c does not hold the slot.
func (s *SmartObjects) Release(c SmartClaim) bool {
	if s == nil || c.Agent == "" || c.ObjectID == "" || c.SlotID == "" {
		return false
	}
	var cb func(SmartClaim)
	released := false

	s.mu.Lock()
	if o, ok := s.objects[c.ObjectID]; ok {
		for i := range o.Slots {
			if o.Slots[i].ID == c.SlotID && o.Slots[i].Agent == c.Agent {
				o.Slots[i].Agent = ""
				o.Slots[i].Lease = 0
				cb = s.onReleased
				released = true
				break
			}
		}
	}
	s.mu.Unlock()

	if released && cb != nil {
		cb(c)
	}
	return released
}

// ReleaseAll frees every slot held by agent in deterministic object-ID then slot-ID order,
// running the release callback once per released claim, and returns the number of slots released.
func (s *SmartObjects) ReleaseAll(agent string) int {
	if s == nil || agent == "" {
		return 0
	}
	var released []SmartClaim
	var cb func(SmartClaim)

	s.mu.Lock()
	ids := make([]string, 0, len(s.objects))
	for id := range s.objects {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		o := s.objects[id]
		for i := range o.Slots {
			if o.Slots[i].Agent == agent {
				released = append(released, SmartClaim{ObjectID: id, SlotID: o.Slots[i].ID, Agent: agent})
				o.Slots[i].Agent = ""
				o.Slots[i].Lease = 0
			}
		}
	}
	cb = s.onReleased
	s.mu.Unlock()

	if cb != nil {
		for _, c := range released {
			cb(c)
		}
	}
	return len(released)
}

// ClaimedBy returns all active claims currently held by agent, ordered by object ID then slot ID.
func (s *SmartObjects) ClaimedBy(agent string) []SmartClaim {
	if s == nil || agent == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []SmartClaim
	for _, o := range s.objects {
		if !o.Enabled {
			continue
		}
		for _, sl := range o.Slots {
			if sl.Agent == agent {
				out = append(out, SmartClaim{ObjectID: o.ID, SlotID: sl.ID, Agent: agent})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ObjectID != out[j].ObjectID {
			return out[i].ObjectID < out[j].ObjectID
		}
		return out[i].SlotID < out[j].SlotID
	})
	return out
}

// Step advances timed slot leases by dt, releasing any expired claims in deterministic object-ID
// then slot-ID order and invoking the release callback for each expired claim. Non-positive dt is a no-op.
func (s *SmartObjects) Step(dt time.Duration) {
	if s == nil || dt <= 0 {
		return
	}
	var expired []SmartClaim
	var cb func(SmartClaim)

	s.mu.Lock()
	ids := make([]string, 0, len(s.objects))
	for id := range s.objects {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		o := s.objects[id]
		for i := range o.Slots {
			if o.Slots[i].Agent != "" && o.Slots[i].Lease > 0 {
				if dt >= o.Slots[i].Lease {
					expired = append(expired, SmartClaim{ObjectID: id, SlotID: o.Slots[i].ID, Agent: o.Slots[i].Agent})
					o.Slots[i].Agent = ""
					o.Slots[i].Lease = 0
				} else {
					o.Slots[i].Lease -= dt
				}
			}
		}
	}
	cb = s.onReleased
	s.mu.Unlock()

	if cb != nil {
		for _, c := range expired {
			cb(c)
		}
	}
}

// Disable hides an object from queries and claims and releases every claim on it, running the release
// callback once per claim in slot order after the object is disabled.
func (s *SmartObjects) Disable(id string) {
	if s == nil || id == "" {
		return
	}
	var released []SmartClaim
	var cb func(SmartClaim)

	s.mu.Lock()
	o, ok := s.objects[id]
	if !ok {
		s.mu.Unlock()
		return
	}
	o.Enabled = false
	for i := range o.Slots {
		if o.Slots[i].Agent != "" {
			released = append(released, SmartClaim{ObjectID: id, SlotID: o.Slots[i].ID, Agent: o.Slots[i].Agent})
			o.Slots[i].Agent = ""
			o.Slots[i].Lease = 0
		}
	}
	s.objects[id] = o
	if s.grid != nil {
		s.grid.remove(id)
	}
	cb = s.onReleased
	s.mu.Unlock()

	if cb != nil {
		for _, c := range released {
			cb(c)
		}
	}
}

// Enable makes a disabled object visible to queries and claims again. Its slots are all free.
func (s *SmartObjects) Enable(id string) {
	if s == nil || id == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if o, ok := s.objects[id]; ok {
		o.Enabled = true
		s.objects[id] = o
		s.ensureInitLocked()
		s.grid.upsert(id, o.X, o.Y)
	}
}

// Snapshot returns a deep copy of the registry, objects sorted by ID.
func (s *SmartObjects) Snapshot() SmartSnapshot {
	if s == nil {
		return SmartSnapshot{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := SmartSnapshot{Objects: make([]SmartObject, 0, len(s.objects))}
	for _, o := range s.objects {
		out.Objects = append(out.Objects, cloneSmartObject(o))
	}
	sort.Slice(out.Objects, func(i, j int) bool { return out.Objects[i].ID < out.Objects[j].ID })
	return out
}

// Restore replaces the registry with a deep copy of snap. It does not run the release callback.
func (s *SmartObjects) Restore(snap SmartSnapshot) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureInitLocked()
	s.objects = make(map[string]SmartObject, len(snap.Objects))
	s.grid.clear()
	for _, o := range snap.Objects {
		if o.ID == "" || !isFiniteSmart64(o.X) || !isFiniteSmart64(o.Y) || !isFiniteSmart64(o.Rotation) {
			continue
		}
		c := sanitizeSmartObject(o)
		s.objects[c.ID] = c
		if c.Enabled {
			s.grid.upsert(c.ID, c.X, c.Y)
		}
	}
}

func isFiniteSmart64(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func sanitizeSmartObject(o SmartObject) SmartObject {
	c := cloneSmartObject(o)
	if len(c.Slots) > 0 {
		seen := make(map[string]bool, len(c.Slots))
		kept := c.Slots[:0]
		for _, sl := range c.Slots {
			if sl.ID == "" || seen[sl.ID] || !isFiniteSmart64(sl.X) || !isFiniteSmart64(sl.Y) || !isFiniteSmart64(sl.Facing) {
				continue
			}
			if sl.Lease < 0 {
				sl.Lease = 0
			}
			if sl.Agent == "" {
				sl.Lease = 0
			}
			seen[sl.ID] = true
			kept = append(kept, sl)
		}
		c.Slots = kept
		sort.SliceStable(c.Slots, func(i, j int) bool { return c.Slots[i].ID < c.Slots[j].ID })
	}
	return c
}

func cloneSmartSlot(sl SmartSlot) SmartSlot {
	sl.Tags = slices.Clone(sl.Tags)
	sl.Params = cloneSmartParams(sl.Params)
	return sl
}

func cloneSmartObject(o SmartObject) SmartObject {
	o.Tags = slices.Clone(o.Tags)
	slots := make([]SmartSlot, len(o.Slots))
	for i, sl := range o.Slots {
		slots[i] = cloneSmartSlot(sl)
	}
	o.Slots = slots
	return o
}

func cloneSmartParams(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneSmartValue(v)
	}
	return out
}

func cloneSmartValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return cloneSmartParams(x)
	case []any:
		out := make([]any, len(x))
		for i, elem := range x {
			out[i] = cloneSmartValue(elem)
		}
		return out
	case []string:
		return slices.Clone(x)
	case []float64:
		return slices.Clone(x)
	case []int:
		return slices.Clone(x)
	default:
		return v
	}
}
