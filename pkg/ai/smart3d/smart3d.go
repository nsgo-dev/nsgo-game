// Package smart3d is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package smart3d provides a 3D spatial-hash-indexed smart-object registry on math3d.Vec3 and math3d.Quat,
// sharing ai.SmartClaim and hierarchical gameplay-tag queries with pkg/ai.
package smart3d

import (
	"math"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/tagmatch"
	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/spatial/index"
	"github.com/nsgo-dev/nsgo-game/pkg/tags"
)

const defaultCellSize = 16.0

// Slot is one 3D interaction point on an Object.
// Offset is relative to the owning Object's Pos in local space, and Facing is the local forward
// direction (a zero Facing defaults to (0, 0, -1), matching perception3d's forward convention).
type Slot struct {
	ID       string
	Offset   math3d.Vec3
	Facing   math3d.Vec3
	Tags     []string
	Behavior string
	Params   map[string]any
	Agent    string
	Lease    time.Duration
}

// Object is a 3D world object that advertises interaction slots.
// A zero Rotation is treated as math3d.QuatIdentity().
type Object struct {
	ID       string
	Pos      math3d.Vec3
	Rotation math3d.Quat
	Tags     []string
	Enabled  bool
	Slots    []Slot
}

// Query filters free slots on enabled 3D smart objects within a search sphere.
type Query struct {
	Tags     []string
	TagQuery *tags.QueryDoc
	Filter   func(Object, Slot) bool
}

// Snapshot is the full 3D registry state, objects sorted by ID and slots by ID, for saves and rollback.
type Snapshot struct {
	Objects []Object
}

// SmartObjects is a deterministic 3D registry of smart objects and their slot claims, indexed on the XZ
// plane with spatial/index.Hash and verified against exact 3D Euclidean distance. It is safe for
// concurrent use, and callbacks may re-enter the registry without deadlocking.
type SmartObjects struct {
	mu         sync.Mutex
	cellSize   float64
	objects    map[string]Object
	grid       *index.Hash[string]
	onReleased func(ai.SmartClaim)
}

// New returns an empty 3D smart-object registry with the default XZ spatial-hash cell size (16).
func New() *SmartObjects {
	return NewWithCellSize(defaultCellSize)
}

// NewWithCellSize returns an empty 3D smart-object registry with XZ grid cells of cellSize units.
// Non-positive or non-finite cell sizes fall back to 16.
func NewWithCellSize(cellSize float64) *SmartObjects {
	if !(cellSize > 0) || math.IsInf(cellSize, 0) {
		cellSize = defaultCellSize
	}
	return &SmartObjects{
		cellSize: cellSize,
		objects:  make(map[string]Object),
		grid:     index.NewHash[string](cellSize),
	}
}

func (s *SmartObjects) ensureInitLocked() {
	if s.cellSize <= 0 || math.IsInf(s.cellSize, 0) {
		s.cellSize = defaultCellSize
	}
	if s.objects == nil {
		s.objects = make(map[string]Object)
	}
	if s.grid == nil {
		s.grid = index.NewHash[string](s.cellSize)
	}
}

// SetOnReleased sets the callback run after a claim is released, whether by Release, ReleaseAll,
// Disable, Unregister, Register replacing an object, or lease expiration in Step.
func (s *SmartObjects) SetOnReleased(fn func(ai.SmartClaim)) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.onReleased = fn
	s.mu.Unlock()
}

// Register adds or replaces an object, enabled. Objects with an empty ID or non-finite Pos or Rotation
// are ignored; slots with empty/duplicate IDs or non-finite Offset or Facing are dropped. Replacing an
// existing object releases any active claims on the previous version via the release callback.
func (s *SmartObjects) Register(o Object) {
	if s == nil || o.ID == "" || !o.Pos.IsFinite() || !isFiniteQuat(o.Rotation) {
		return
	}
	cleaned := sanitizeObject(o)
	cleaned.Enabled = true

	var released []ai.SmartClaim
	var cb func(ai.SmartClaim)

	s.mu.Lock()
	s.ensureInitLocked()
	if prev, existed := s.objects[cleaned.ID]; existed {
		for _, sl := range prev.Slots {
			if sl.Agent != "" {
				released = append(released, ai.SmartClaim{ObjectID: prev.ID, SlotID: sl.ID, Agent: sl.Agent})
			}
		}
		cb = s.onReleased
	}
	s.objects[cleaned.ID] = cleaned
	s.grid.Insert(cleaned.ID, pointBoundsXZ(cleaned.Pos, s.cellSize))
	s.mu.Unlock()

	if cb != nil {
		for _, c := range released {
			cb(c)
		}
	}
}

// Unregister removes an object and releases every active claim on it in slot order via the release callback.
func (s *SmartObjects) Unregister(id string) {
	if s == nil || id == "" {
		return
	}
	var released []ai.SmartClaim
	var cb func(ai.SmartClaim)

	s.mu.Lock()
	o, ok := s.objects[id]
	if !ok {
		s.mu.Unlock()
		return
	}
	for _, sl := range o.Slots {
		if sl.Agent != "" {
			released = append(released, ai.SmartClaim{ObjectID: id, SlotID: sl.ID, Agent: sl.Agent})
		}
	}
	delete(s.objects, id)
	if s.grid != nil {
		s.grid.Remove(id)
	}
	cb = s.onReleased
	s.mu.Unlock()

	if cb != nil {
		for _, c := range released {
			cb(c)
		}
	}
}

// SetPose updates a registered object's world position and rotation and refreshes its spatial index entry.
func (s *SmartObjects) SetPose(id string, pos math3d.Vec3, rot math3d.Quat) bool {
	if s == nil || id == "" || !pos.IsFinite() || !isFiniteQuat(rot) {
		return false
	}
	rot = normalizeOrIdentityQuat(rot)
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.objects[id]
	if !ok {
		return false
	}
	o.Pos = pos
	o.Rotation = rot
	s.objects[id] = o
	if o.Enabled {
		s.ensureInitLocked()
		s.grid.Update(id, pointBoundsXZ(pos, s.cellSize))
	}
	return true
}

// Object returns a deep copy of the registered object named id.
func (s *SmartObjects) Object(id string) (Object, bool) {
	if s == nil || id == "" {
		return Object{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.objects[id]
	if !ok {
		return Object{}, false
	}
	return cloneObject(o), true
}

// Slot returns a deep copy of slotID on objID.
func (s *SmartObjects) Slot(objID, slotID string) (Slot, bool) {
	if s == nil || objID == "" || slotID == "" {
		return Slot{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.objects[objID]
	if !ok {
		return Slot{}, false
	}
	for _, sl := range o.Slots {
		if sl.ID == slotID {
			return cloneSlot(sl), true
		}
	}
	return Slot{}, false
}

// SlotWorldPose returns the world-space position and unit facing direction of slotID on objID.
func (s *SmartObjects) SlotWorldPose(objID, slotID string) (pos, facing math3d.Vec3, ok bool) {
	if s == nil || objID == "" || slotID == "" {
		return math3d.Vec3{}, math3d.Vec3{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	o, found := s.objects[objID]
	if !found {
		return math3d.Vec3{}, math3d.Vec3{}, false
	}
	for _, sl := range o.Slots {
		if sl.ID == slotID {
			m := normalizeOrIdentityQuat(o.Rotation).ToMat3()
			wpos := o.Pos.Add(m.MulVec3(sl.Offset))
			wf := normalizeOrDefaultFacing(m.MulVec3(normalizeOrDefaultFacing(sl.Facing)))
			return wpos, wf, true
		}
	}
	return math3d.Vec3{}, math3d.Vec3{}, false
}

// FindInRadius returns free slots matching q on enabled objects within sphere radius r of pos,
// ordered deterministically by ObjectID then SlotID.
func (s *SmartObjects) FindInRadius(pos math3d.Vec3, r float32, q Query) []ai.SmartClaim {
	if s == nil || !pos.IsFinite() || math.IsNaN(float64(r)) || math.IsInf(float64(r), 0) || r < 0 {
		return nil
	}
	r64 := float64(r)

	type filterCandidate struct {
		obj  Object
		slot Slot
	}

	s.mu.Lock()
	if len(s.objects) == 0 || s.grid == nil || s.grid.Len() == 0 {
		s.mu.Unlock()
		return nil
	}
	ids := s.grid.QueryCircle(index.Point{X: float64(pos.X), Y: float64(pos.Z)}, r64, nil)
	if len(ids) == 0 {
		s.mu.Unlock()
		return nil
	}

	var out []ai.SmartClaim
	var pending []filterCandidate
	for _, id := range ids {
		o, ok := s.objects[id]
		if !ok || !o.Enabled {
			continue
		}
		dx := float64(o.Pos.X) - float64(pos.X)
		dy := float64(o.Pos.Y) - float64(pos.Y)
		dz := float64(o.Pos.Z) - float64(pos.Z)
		if math.Hypot(math.Hypot(dx, dy), dz) > r64 {
			continue
		}
		for _, sl := range o.Slots {
			if sl.Agent != "" {
				continue
			}
			if !tagsMatch(o.Tags, sl.Tags, q.Tags, q.TagQuery) {
				continue
			}
			if q.Filter != nil {
				pending = append(pending, filterCandidate{obj: cloneObject(o), slot: cloneSlot(sl)})
			} else {
				out = append(out, ai.SmartClaim{ObjectID: o.ID, SlotID: sl.ID})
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
				out = append(out, ai.SmartClaim{ObjectID: cand.obj.ID, SlotID: cand.slot.ID})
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

// Claim gives slot on object obj to agent without a lease timeout.
func (s *SmartObjects) Claim(agent, obj, slot string) (ai.SmartClaim, bool) {
	return s.ClaimWithTimeout(agent, obj, slot, 0)
}

// ClaimWithTimeout gives slot on object obj to agent with an optional lease duration ttl (>= 0).
func (s *SmartObjects) ClaimWithTimeout(agent, obj, slot string, ttl time.Duration) (ai.SmartClaim, bool) {
	if s == nil || agent == "" || obj == "" || slot == "" || ttl < 0 {
		return ai.SmartClaim{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.objects[obj]
	if !ok || !o.Enabled {
		return ai.SmartClaim{}, false
	}
	for i := range o.Slots {
		if o.Slots[i].ID == slot {
			if o.Slots[i].Agent != "" {
				return ai.SmartClaim{}, false
			}
			o.Slots[i].Agent = agent
			o.Slots[i].Lease = ttl
			return ai.SmartClaim{ObjectID: obj, SlotID: slot, Agent: agent}, true
		}
	}
	return ai.SmartClaim{}, false
}

// Use reports whether c is still held on an enabled object.
func (s *SmartObjects) Use(c ai.SmartClaim) bool {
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

// Release frees the slot c holds and runs the release callback.
func (s *SmartObjects) Release(c ai.SmartClaim) bool {
	if s == nil || c.Agent == "" || c.ObjectID == "" || c.SlotID == "" {
		return false
	}
	var cb func(ai.SmartClaim)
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

// ReleaseAll frees every slot held by agent in deterministic object-ID then slot-ID order.
func (s *SmartObjects) ReleaseAll(agent string) int {
	if s == nil || agent == "" {
		return 0
	}
	var released []ai.SmartClaim
	var cb func(ai.SmartClaim)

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
				released = append(released, ai.SmartClaim{ObjectID: id, SlotID: o.Slots[i].ID, Agent: agent})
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

// ClaimedBy returns all active claims currently held by agent, ordered by ObjectID then SlotID.
func (s *SmartObjects) ClaimedBy(agent string) []ai.SmartClaim {
	if s == nil || agent == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []ai.SmartClaim
	for _, o := range s.objects {
		if !o.Enabled {
			continue
		}
		for _, sl := range o.Slots {
			if sl.Agent == agent {
				out = append(out, ai.SmartClaim{ObjectID: o.ID, SlotID: sl.ID, Agent: agent})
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

// Step advances timed slot leases by dt, releasing expired claims in deterministic order.
func (s *SmartObjects) Step(dt time.Duration) {
	if s == nil || dt <= 0 {
		return
	}
	var expired []ai.SmartClaim
	var cb func(ai.SmartClaim)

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
					expired = append(expired, ai.SmartClaim{ObjectID: id, SlotID: o.Slots[i].ID, Agent: o.Slots[i].Agent})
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

// Disable hides an object from queries and claims and releases every claim on it in slot order.
func (s *SmartObjects) Disable(id string) {
	if s == nil || id == "" {
		return
	}
	var released []ai.SmartClaim
	var cb func(ai.SmartClaim)

	s.mu.Lock()
	o, ok := s.objects[id]
	if !ok {
		s.mu.Unlock()
		return
	}
	o.Enabled = false
	for i := range o.Slots {
		if o.Slots[i].Agent != "" {
			released = append(released, ai.SmartClaim{ObjectID: id, SlotID: o.Slots[i].ID, Agent: o.Slots[i].Agent})
			o.Slots[i].Agent = ""
			o.Slots[i].Lease = 0
		}
	}
	s.objects[id] = o
	if s.grid != nil {
		s.grid.Remove(id)
	}
	cb = s.onReleased
	s.mu.Unlock()

	if cb != nil {
		for _, c := range released {
			cb(c)
		}
	}
}

// Enable makes a disabled object visible to queries and claims again with all slots free.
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
		s.grid.Insert(id, pointBoundsXZ(o.Pos, s.cellSize))
	}
}

// Snapshot returns a deep copy of the registry, objects sorted by ID.
func (s *SmartObjects) Snapshot() Snapshot {
	if s == nil {
		return Snapshot{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := Snapshot{Objects: make([]Object, 0, len(s.objects))}
	for _, o := range s.objects {
		out.Objects = append(out.Objects, cloneObject(o))
	}
	sort.Slice(out.Objects, func(i, j int) bool { return out.Objects[i].ID < out.Objects[j].ID })
	return out
}

// Restore replaces the registry with a deep copy of snap without invoking the release callback.
func (s *SmartObjects) Restore(snap Snapshot) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureInitLocked()
	s.objects = make(map[string]Object, len(snap.Objects))
	s.grid.Clear()
	for _, o := range snap.Objects {
		if o.ID == "" || !o.Pos.IsFinite() || !isFiniteQuat(o.Rotation) {
			continue
		}
		c := sanitizeObject(o)
		s.objects[c.ID] = c
		if c.Enabled {
			s.grid.Insert(c.ID, pointBoundsXZ(c.Pos, s.cellSize))
		}
	}
}

func isFiniteQuat(q math3d.Quat) bool {
	return isFinite32(q.X) && isFinite32(q.Y) && isFinite32(q.Z) && isFinite32(q.W)
}

func isFinite32(v float32) bool {
	f := float64(v)
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

func normalizeOrIdentityQuat(q math3d.Quat) math3d.Quat {
	l := math.Hypot(math.Hypot(float64(q.X), float64(q.Y)), math.Hypot(float64(q.Z), float64(q.W)))
	if !(l > 0) || math.IsInf(l, 0) {
		return math3d.QuatIdentity()
	}
	inv := 1 / l
	out := math3d.Quat{
		X: float32(float64(q.X) * inv),
		Y: float32(float64(q.Y) * inv),
		Z: float32(float64(q.Z) * inv),
		W: float32(float64(q.W) * inv),
	}
	if !isFiniteQuat(out) {
		return math3d.QuatIdentity()
	}
	return out
}

func normalizeOrDefaultFacing(v math3d.Vec3) math3d.Vec3 {
	l := math.Hypot(math.Hypot(float64(v.X), float64(v.Y)), float64(v.Z))
	if !(l > 0) || math.IsInf(l, 0) {
		return math3d.Vec3{Z: -1}
	}
	inv := 1 / l
	out := math3d.Vec3{
		X: float32(float64(v.X) * inv),
		Y: float32(float64(v.Y) * inv),
		Z: float32(float64(v.Z) * inv),
	}
	if !out.IsFinite() {
		return math3d.Vec3{Z: -1}
	}
	return out
}

func pointBoundsXZ(p math3d.Vec3, cellSize float64) index.Bounds {
	x, z := float64(p.X), float64(p.Z)
	eps := math.Min(1e-9, cellSize*0.25)
	if !(eps > 0) || math.IsInf(eps, 0) {
		eps = math.SmallestNonzeroFloat64
	}
	return index.Bounds{
		Origin: index.Point{X: x, Y: z},
		Size:   index.Size{Width: eps, Height: eps},
	}
}

func sanitizeObject(o Object) Object {
	c := cloneObject(o)
	c.Rotation = normalizeOrIdentityQuat(c.Rotation)
	if len(c.Slots) > 0 {
		seen := make(map[string]bool, len(c.Slots))
		kept := c.Slots[:0]
		for _, sl := range c.Slots {
			if sl.ID == "" || seen[sl.ID] || !sl.Offset.IsFinite() || !sl.Facing.IsFinite() {
				continue
			}
			if sl.Lease < 0 || sl.Agent == "" {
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

func cloneSlot(sl Slot) Slot {
	sl.Tags = slices.Clone(sl.Tags)
	sl.Params = cloneParams(sl.Params)
	return sl
}

func cloneObject(o Object) Object {
	o.Tags = slices.Clone(o.Tags)
	slots := make([]Slot, len(o.Slots))
	for i, sl := range o.Slots {
		slots[i] = cloneSlot(sl)
	}
	o.Slots = slots
	return o
}

func cloneParams(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneValue(v)
	}
	return out
}

func cloneValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return cloneParams(x)
	case []any:
		out := make([]any, len(x))
		for i, elem := range x {
			out[i] = cloneValue(elem)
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

func hasTag(objTags, slotTags []string, need string) bool {
	return tagmatch.HasTag(objTags, need) || tagmatch.HasTag(slotTags, need)
}

func tagsMatch(objTags, slotTags, need []string, qdoc *tags.QueryDoc) bool {
	for _, n := range need {
		if !hasTag(objTags, slotTags, n) {
			return false
		}
	}
	if qdoc != nil {
		matched, exceeded := queryDocMatches(objTags, slotTags, qdoc, 1)
		if exceeded || !matched {
			return false
		}
	}
	return true
}

func queryDocMatches(objTags, slotTags []string, q *tags.QueryDoc, depth int) (matched, depthExceeded bool) {
	if q == nil {
		return true, false
	}
	if depth > tags.MaxQueryDepth {
		return false, true
	}
	matchTerm := func(term tags.QueryTerm) (bool, bool) {
		if term.Query != nil {
			return queryDocMatches(objTags, slotTags, term.Query, depth+1)
		}
		if term.Tag == "" {
			return false, false
		}
		return hasTag(objTags, slotTags, term.Tag), false
	}
	for _, term := range q.All {
		ok, exceeded := matchTerm(term)
		if exceeded {
			return false, true
		}
		if !ok {
			return false, false
		}
	}
	if len(q.Any) > 0 {
		ok := false
		for _, term := range q.Any {
			subOK, exceeded := matchTerm(term)
			if exceeded {
				return false, true
			}
			if subOK {
				ok = true
				break
			}
		}
		if !ok {
			return false, false
		}
	}
	for _, term := range q.None {
		subOK, exceeded := matchTerm(term)
		if exceeded {
			return false, true
		}
		if subOK {
			return false, false
		}
	}
	return true, false
}
