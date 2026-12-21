package tactical3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// InfluenceSourceID identifies a tracked 3D emitter registered on a NavInfluenceMap.
// The zero value is invalid.
type InfluenceSourceID uint64

// InfluenceSource describes a 3D point emitter stamped onto a NavInfluenceMap along the
// navigation mesh portal graph.
type InfluenceSource struct {
	// Pos is the 3D world position of the emitter.
	Pos math3d.Vec3
	// Strength is the peak influence value stamped at the emitter's polygon. May be positive or negative.
	Strength float32
	// Radius is the maximum geodesic traversal distance along the navmesh polygon graph in world units.
	// Values <= 0 stamp only the emitter's containing polygon.
	Radius float32
	// Falloff selects the attenuation curve (defaults to ai.FalloffLinear).
	Falloff ai.FalloffKind
	// FalloffRate controls exponential attenuation speed for ai.FalloffExponential (defaults to 1 when <= 0).
	FalloffRate float32
	// CustomFalloff evaluates the attenuation multiplier for ai.FalloffCustom given traversal distance and radius.
	// If nil, ai.FalloffLinear is used. Non-finite return values are treated as 0.
	CustomFalloff func(dist, radius float32) float32
	// SnapExtent optionally snaps an off-mesh Pos to the nearest matching polygon within half-extents.
	// When zero, only polygons containing Pos within the mesh's VerticalTolerance match.
	SnapExtent math3d.Vec3
	// Filter optionally restricts which polygons this emitter may stamp onto (zero defaults to pathfind3d.DefaultNavFilter()).
	Filter pathfind3d.NavFilter
	// IncludeOffMesh allows geodesic stamping to traverse off-mesh links when true.
	IncludeOffMesh bool
}

// SpreadOptions configures iterative influence diffusion across the 3D NavMesh polygon graph.
type SpreadOptions struct {
	// Decay is the fraction of influence lost per world unit of traversal distance in [0, 1].
	// Across a portal edge of traversal length d world units, a neighbor retains (1 - Decay)^d.
	// Values <= 0 keep full strength (retention 1); values >= 1 or NaN prevent spreading (retention 0).
	Decay float32
	// Momentum blends previous polygon values with newly propagated targets in [0, 1]:
	// next = prev*Momentum + target*(1 - Momentum).
	// Values <= 0 or NaN replace immediately; values >= 1 keep previous values unchanged.
	Momentum float32
	// Iterations is the number of propagation passes to run; values <= 0 run 1 pass.
	Iterations int
	// Filter restricts which polygons receive and transmit influence (zero defaults to pathfind3d.DefaultNavFilter()).
	Filter pathfind3d.NavFilter
	// IncludeOffMesh allows diffusion across off-mesh links (drops, jumps, ladders) when true.
	// False restricts diffusion to shared-edge walkable portals (floors, ramps, stairs).
	IncludeOffMesh bool
}

// WeightedMap pairs a NavInfluenceMap with a scalar weight for NavInfluenceMap.Combine.
type WeightedMap struct {
	Map    *NavInfluenceMap
	Weight float32
}

// InfluenceQuery configures a 3D NavMesh extremum search (HighestInRadius / LowestInRadius).
type InfluenceQuery struct {
	// Filter restricts candidate polygons (zero defaults to pathfind3d.DefaultNavFilter()).
	Filter pathfind3d.NavFilter
	// Reachable, when true, restricts candidates to polygons reachable along the navmesh
	// portal graph within radius world units of center (never jumping vertically through
	// floors or ceilings). When false, considers all matching polygons whose 3D centroid
	// lies within Euclidean sphere radius of center.
	Reachable bool
	// IncludeOffMesh allows reachability traversal across off-mesh links when Reachable is true.
	IncludeOffMesh bool
	// ExcludeCenter omits the polygon containing center from the candidates when true.
	ExcludeCenter bool
	// SnapExtent optionally snaps an off-mesh center to the nearest matching polygon within half-extents.
	SnapExtent math3d.Vec3
}

// InfluenceSample is the result of a NavInfluenceMap extremum query.
type InfluenceSample struct {
	// Pos is the winning polygon's 3D centroid.
	Pos math3d.Vec3
	// Value is the influence value stored on that polygon.
	Value float32
	// Distance is the distance from the query center (geodesic path distance when Reachable,
	// 3D Euclidean distance for non-reachable radius queries, or 0 for global queries).
	Distance float32
	// PolyIndex is the static pathfind3d.NavMesh polygon index, or -1 for a TiledNavMesh.
	PolyIndex int
	// PolyRef is the pathfind3d.TiledNavMesh polygon reference (zero for a static NavMesh).
	PolyRef pathfind3d.NavPolyRef
}

type navInfNode struct {
	center    math3d.Vec3
	area      pathfind3d.NavArea
	flags     pathfind3d.NavFlags
	polyIndex int
	polyRef   pathfind3d.NavPolyRef
	edgeStart int
	edgeCount int
}

type navInfEdge struct {
	to          int
	dist        float32
	flags       uint32
	area        pathfind3d.NavArea
	filterFlags pathfind3d.NavFlags
	offMesh     bool
}

type navSourceSlot struct {
	src    InfluenceSource
	gen    uint32
	active bool
}

type dijkHeapItem struct {
	node int
	dist float64
}

// NavInfluenceMap stores scalar influence values on the walkable 3D polygon graph of a
// pathfind3d.NavMesh or pathfind3d.TiledNavMesh.
//
// Because stamping and diffusion traverse shared 3D polygon edges rather than projecting onto
// a flat 2D grid, stacked floors and overpasses stay completely isolated while influence
// propagates smoothly along connected ramps, stairs, and bridges. The internal CSR polygon
// graph automatically re-synchronizes whenever the underlying mesh's Revision changes.
//
// After warm-up on an unchanged mesh revision, Update, Spread, layer algebra, Sample, and
// radius extremum queries perform zero heap allocations. NavInfluenceMap is not safe for
// concurrent use by multiple goroutines.
type NavInfluenceMap struct {
	mesh      *pathfind3d.NavMesh
	tiled     *pathfind3d.TiledNavMesh
	syncedRev uint64
	hasSynced bool

	nodes    []navInfNode
	edges    []navInfEdge
	refIndex map[pathfind3d.NavPolyRef]int

	values  []float32
	base    []float32
	scratch []float32
	bestPos []float32
	bestNeg []float32
	allowed []uint8

	// Tracked emitter slots.
	slots        []navSourceSlot
	freeSlots    []uint32
	sourceCount  int
	tracked      bool
	dirty        bool
	valuesSynced bool

	// Reusable build & Dijkstra scratch buffers.
	tileCoordsBuf []world3d.ChunkCoord
	polyRefsBuf   []pathfind3d.NavPolyRef
	linksBuf      []pathfind3d.TiledNavLink
	oldValues     []float32
	oldRefs       []pathfind3d.NavPolyRef

	dijkGen     []uint32
	dijkCurGen  uint32
	dijkDist    []float64
	dijkHeap    []dijkHeapItem
	dijkHeapPos []int
	dijkVisited []int
}

// NewNavInfluenceMap creates a 3D polygon-graph influence map bound to a static pathfind3d.NavMesh.
func NewNavInfluenceMap(mesh *pathfind3d.NavMesh) *NavInfluenceMap {
	m := &NavInfluenceMap{mesh: mesh}
	m.syncTopology()
	return m
}

// NewTiledNavInfluenceMap creates a 3D polygon-graph influence map bound to a pathfind3d.TiledNavMesh.
func NewTiledNavInfluenceMap(mesh *pathfind3d.TiledNavMesh) *NavInfluenceMap {
	m := &NavInfluenceMap{tiled: mesh}
	m.syncTopology()
	return m
}

// PolygonCount returns the number of walkable polygon nodes currently tracked by the map.
func (m *NavInfluenceMap) PolygonCount() int {
	if m == nil {
		return 0
	}
	m.syncTopology()
	return len(m.nodes)
}

// Values returns the flat slice of per-polygon influence values in deterministic node order.
// The returned slice aliases internal storage and updates in place on subsequent operations.
func (m *NavInfluenceMap) Values() []float32 {
	if m == nil {
		return nil
	}
	m.syncTopology()
	return m.values
}

// PolygonValue returns the value at polygon/node index, or 0 when out of range.
func (m *NavInfluenceMap) PolygonValue(index int) float32 {
	if m == nil {
		return 0
	}
	m.syncTopology()
	if index < 0 || index >= len(m.values) {
		return 0
	}
	return m.values[index]
}

// SetPolygonValue writes v into polygon/node index. Out-of-range indices are ignored and
// non-finite values are stored as 0.
func (m *NavInfluenceMap) SetPolygonValue(index int, v float32) {
	if m == nil {
		return
	}
	m.syncTopology()
	if index < 0 || index >= len(m.values) {
		return
	}
	m.values[index] = sanitizeFloat32(v)
	m.valuesSynced = false
}

// RefValue returns the influence value stored on TiledNavMesh polygon ref, or false if invalid or absent.
func (m *NavInfluenceMap) RefValue(ref pathfind3d.NavPolyRef) (float32, bool) {
	if m == nil || m.tiled == nil || !ref.Valid() {
		return 0, false
	}
	m.syncTopology()
	idx, ok := m.refIndex[ref]
	if !ok || idx < 0 || idx >= len(m.values) {
		return 0, false
	}
	return m.values[idx], true
}

// SetRefValue writes v onto TiledNavMesh polygon ref, returning false if ref is invalid or absent.
func (m *NavInfluenceMap) SetRefValue(ref pathfind3d.NavPolyRef, v float32) bool {
	if m == nil || m.tiled == nil || !ref.Valid() {
		return false
	}
	m.syncTopology()
	idx, ok := m.refIndex[ref]
	if !ok || idx < 0 || idx >= len(m.values) {
		return false
	}
	m.values[idx] = sanitizeFloat32(v)
	m.valuesSynced = false
	return true
}

// Clear zeroes all polygon values. If tracked sources exist, they are marked dirty for recomputation
// on the next Update or Spread.
func (m *NavInfluenceMap) Clear() {
	if m == nil {
		return
	}
	m.syncTopology()
	clear(m.values)
	clear(m.base)
	if m.sourceCount > 0 {
		m.dirty = true
	} else {
		m.tracked = false
		m.dirty = false
	}
	m.valuesSynced = true
}

// Fill sets every polygon value in the map to v (non-finite values are treated as 0).
func (m *NavInfluenceMap) Fill(v float32) {
	if m == nil {
		return
	}
	m.syncTopology()
	v = sanitizeFloat32(v)
	for i := range m.values {
		m.values[i] = v
	}
	m.tracked = false
	m.valuesSynced = false
}

// Sample returns the influence value of the walkable polygon containing pos (using DefaultNavFilter
// and the mesh's VerticalTolerance so stacked floors stay separated).
func (m *NavInfluenceMap) Sample(pos math3d.Vec3) (float32, bool) {
	return m.SampleWithFilter(pos, pathfind3d.DefaultNavFilter())
}

// SampleWithFilter returns the influence value of the matching polygon containing pos.
func (m *NavInfluenceMap) SampleWithFilter(pos math3d.Vec3, filter pathfind3d.NavFilter) (float32, bool) {
	if m == nil {
		return 0, false
	}
	m.syncTopology()
	idx, ok := m.locateNode(pos, math3d.Vec3{}, effectiveFilter(filter))
	if !ok {
		return 0, false
	}
	return m.values[idx], true
}

// SampleNearest returns the influence value of the polygon containing pos, or the nearest matching
// polygon within extent if pos is slightly off-mesh.
func (m *NavInfluenceMap) SampleNearest(pos, extent math3d.Vec3, filter pathfind3d.NavFilter) (float32, bool) {
	if m == nil {
		return 0, false
	}
	m.syncTopology()
	idx, ok := m.locateNode(pos, extent, effectiveFilter(filter))
	if !ok {
		return 0, false
	}
	return m.values[idx], true
}

func (m *NavInfluenceMap) sampleCandidate(c *Candidate, snapExtent math3d.Vec3, filter pathfind3d.NavFilter) (float32, bool) {
	if m == nil {
		return 0, false
	}
	m.syncTopology()
	if m.mesh != nil && c.polyMesh == m.mesh && c.PolyIndex >= 0 && c.PolyIndex < len(m.values) {
		n := &m.nodes[c.PolyIndex]
		if filter.Allows(n.area, n.flags) {
			return m.values[c.PolyIndex], true
		}
		return 0, false
	}
	if m.tiled != nil && c.polyTiled == m.tiled && c.PolyRef.Valid() {
		if idx, ok := m.refIndex[c.PolyRef]; ok && idx >= 0 && idx < len(m.values) {
			n := &m.nodes[idx]
			if filter.Allows(n.area, n.flags) {
				return m.values[idx], true
			}
			return 0, false
		}
	}
	idx, ok := m.locateNode(c.Pos, snapExtent, filter)
	if !ok {
		return 0, false
	}
	return m.values[idx], true
}

// Stamp additively stamps src directly onto the map's current polygon values by walking the
// navmesh portal graph up to src.Radius world units from src.Pos. Direct stamps are not tracked
// for incremental moves; use AddSource and Update/Spread for dynamic emitters.
func (m *NavInfluenceMap) Stamp(src InfluenceSource) {
	if m == nil {
		return
	}
	m.syncTopology()
	m.stampInto(m.values, src)
	m.valuesSynced = false
}

// AddSource registers a tracked 3D emitter and returns its handle for MoveSource, SetSource, or RemoveSource.
// The source takes effect on the next Update, Rebuild, or Spread call.
func (m *NavInfluenceMap) AddSource(src InfluenceSource) InfluenceSourceID {
	if m == nil {
		return 0
	}
	var idx int
	if n := len(m.freeSlots); n > 0 {
		idx = int(m.freeSlots[n-1])
		m.freeSlots = m.freeSlots[:n-1]
	} else {
		idx = len(m.slots)
		m.slots = append(m.slots, navSourceSlot{gen: 1})
	}
	s := &m.slots[idx]
	if s.gen == 0 {
		s.gen = 1
	}
	s.src = src
	s.active = true
	m.sourceCount++
	m.tracked = true
	m.dirty = true
	return makeSourceID(s.gen, uint32(idx))
}

// SetSource replaces the parameters of tracked source id. Returns false if id is invalid or removed.
func (m *NavInfluenceMap) SetSource(id InfluenceSourceID, src InfluenceSource) bool {
	idx, ok := m.lookupSlot(id)
	if !ok {
		return false
	}
	m.slots[idx].src = src
	m.tracked = true
	m.dirty = true
	return true
}

// MoveSource updates the 3D position of tracked source id, marking the map dirty only if pos changed.
func (m *NavInfluenceMap) MoveSource(id InfluenceSourceID, pos math3d.Vec3) bool {
	idx, ok := m.lookupSlot(id)
	if !ok {
		return false
	}
	if m.slots[idx].src.Pos == pos {
		return true
	}
	m.slots[idx].src.Pos = pos
	m.tracked = true
	m.dirty = true
	return true
}

// RemoveSource unregisters tracked source id and marks the map dirty for the next Update or Spread.
func (m *NavInfluenceMap) RemoveSource(id InfluenceSourceID) bool {
	idx, ok := m.lookupSlot(id)
	if !ok {
		return false
	}
	s := &m.slots[idx]
	s.src = InfluenceSource{}
	s.active = false
	s.gen++
	if s.gen == 0 {
		s.gen = 1
	}
	m.sourceCount--
	m.freeSlots = append(m.freeSlots, uint32(idx))
	m.dirty = true
	return true
}

// Source returns the current parameters of tracked source id, or false if invalid or removed.
func (m *NavInfluenceMap) Source(id InfluenceSourceID) (InfluenceSource, bool) {
	idx, ok := m.lookupSlot(id)
	if !ok {
		return InfluenceSource{}, false
	}
	return m.slots[idx].src, true
}

// SourceCount returns the number of active tracked emitters registered on the map.
func (m *NavInfluenceMap) SourceCount() int {
	if m == nil {
		return 0
	}
	return m.sourceCount
}

// ClearSources removes all tracked emitters and marks the map dirty so the next Update or Spread
// clears their influence. Previously issued InfluenceSourceID handles remain permanently invalid.
func (m *NavInfluenceMap) ClearSources() {
	if m == nil {
		return
	}
	hadAny := m.sourceCount > 0 || m.dirty
	m.freeSlots = m.freeSlots[:0]
	for i := range m.slots {
		s := &m.slots[i]
		s.src = InfluenceSource{}
		if s.active {
			s.active = false
			s.gen++
			if s.gen == 0 {
				s.gen = 1
			}
		}
		m.freeSlots = append(m.freeSlots, uint32(i))
	}
	m.sourceCount = 0
	if hadAny {
		m.dirty = true
	}
}

// Update applies pending AddSource, MoveSource, SetSource, RemoveSource, or NavMesh topology
// changes to the map deterministically in fixed slot order.
func (m *NavInfluenceMap) Update() {
	if m == nil {
		return
	}
	m.syncTopology()
	m.syncBase(true)
}

// Rebuild forces a full deterministic recomputation of every polygon from all active tracked sources.
func (m *NavInfluenceMap) Rebuild() {
	if m == nil {
		return
	}
	m.syncTopology()
	m.dirty = true
	m.syncBase(true)
}

func (m *NavInfluenceMap) syncBase(copyToValues bool) {
	if len(m.nodes) == 0 {
		m.dirty = false
		m.valuesSynced = true
		return
	}
	if !m.dirty {
		if copyToValues && m.tracked && !m.valuesSynced {
			copy(m.values, m.base)
			m.valuesSynced = true
		}
		return
	}
	clear(m.base)
	for i := range m.slots {
		if !m.slots[i].active {
			continue
		}
		m.stampInto(m.base, m.slots[i].src)
	}
	if copyToValues {
		copy(m.values, m.base)
		m.valuesSynced = true
	}
	m.dirty = false
}

// Spread diffuses influence across the 3D NavMesh polygon portal graph with distance-based decay
// and momentum.
//
// When tracked sources are active, pending emitter updates sync into the internal base buffer
// without overwriting previous polygon values, so moved or removed emitters smoothly decay
// according to opts.Momentum while active emitters remain anchored. Because propagation follows
// shared 3D polygon edges (and optional off-mesh links when opts.IncludeOffMesh is true),
// influence travels across ramps, stairs, and bridges without leaking through stacked floors
// or ceilings.
func (m *NavInfluenceMap) Spread(opts SpreadOptions) {
	if m == nil {
		return
	}
	m.syncTopology()
	n := len(m.nodes)
	if n == 0 {
		return
	}
	if m.tracked {
		m.syncBase(false)
	}

	iters := opts.Iterations
	if iters <= 0 {
		iters = 1
	}

	decay := float64(opts.Decay)
	if math.IsNaN(decay) || decay >= 1 {
		decay = 1
	} else if decay < 0 {
		decay = 0
	}
	momentum := float64(opts.Momentum)
	if math.IsNaN(momentum) || momentum < 0 {
		momentum = 0
	} else if momentum > 1 {
		momentum = 1
	}
	mom := float32(momentum)
	invMom := float32(1 - momentum)
	baseRet := 1 - decay

	filter := effectiveFilter(opts.Filter)
	m.ensureSpreadBuffers(n)
	for i := range n {
		if filter.Allows(m.nodes[i].area, m.nodes[i].flags) {
			m.allowed[i] = 1
		} else {
			m.allowed[i] = 0
		}
	}

	useBase := m.tracked
	for range iters {
		prev := m.values
		next := m.scratch
		bestPos := m.bestPos
		bestNeg := m.bestNeg

		for i := range n {
			bestPos[i] = 0
			bestNeg[i] = 0
			if m.allowed[i] == 0 {
				continue
			}
			var anchor float32
			if useBase {
				anchor = m.base[i]
			} else {
				anchor = prev[i]
			}
			if anchor > 0 {
				bestPos[i] = anchor
			} else if anchor < 0 {
				bestNeg[i] = anchor
			}
		}

		if baseRet > 0 {
			for u := range n {
				if m.allowed[u] == 0 {
					continue
				}
				pv := prev[u]
				if pv == 0 {
					continue
				}
				nd := &m.nodes[u]
				end := nd.edgeStart + nd.edgeCount
				for ei := nd.edgeStart; ei < end; ei++ {
					e := m.edges[ei]
					if !edgeTraversable(e, opts.IncludeOffMesh, filter) {
						continue
					}
					v := e.to
					if m.allowed[v] == 0 {
						continue
					}
					var factor float32
					if decay <= 0 {
						factor = 1
					} else {
						factor = float32(math.Pow(baseRet, float64(e.dist)))
					}
					cand := pv * factor
					if cand > bestPos[v] {
						bestPos[v] = cand
					} else if cand < bestNeg[v] {
						bestNeg[v] = cand
					}
				}
			}
		}

		for i := range n {
			if m.allowed[i] == 0 {
				next[i] = 0
				continue
			}
			target := bestPos[i] + bestNeg[i]
			if mom == 0 {
				next[i] = target
			} else if mom >= 1 {
				next[i] = prev[i]
			} else {
				next[i] = prev[i]*mom + target*invMom
			}
		}
		m.values, m.scratch = next, prev
	}
	m.valuesSynced = false
}

// CopyFrom copies polygon values from src into m. When both maps share the same underlying mesh
// and polygon count, CopyFrom performs zero heap allocations.
func (m *NavInfluenceMap) CopyFrom(src *NavInfluenceMap) {
	if m == nil || src == nil || m == src {
		return
	}
	src.syncTopology()
	m.syncTopology()
	if len(m.values) == len(src.values) && m.sameTopology(src) {
		copy(m.values, src.values)
	} else {
		clear(m.values)
		m.copyMapped(m.values, src, 1, false)
	}
	m.tracked = false
	m.valuesSynced = false
}

// Add sets each polygon of m to a + b. Aliasing m with a or b is safe.
func (m *NavInfluenceMap) Add(a, b *NavInfluenceMap) {
	m.combineBinary(a, b, 0)
}

// Subtract sets each polygon of m to a - b (useful for control maps: friendly - enemy).
// Aliasing m with a or b is safe.
func (m *NavInfluenceMap) Subtract(a, b *NavInfluenceMap) {
	m.combineBinary(a, b, 1)
}

// Multiply sets each polygon of m to a * b (useful for contested overlap or masking).
// Aliasing m with a or b is safe.
func (m *NavInfluenceMap) Multiply(a, b *NavInfluenceMap) {
	m.combineBinary(a, b, 2)
}

func (m *NavInfluenceMap) combineBinary(a, b *NavInfluenceMap, op uint8) {
	if m == nil || a == nil || b == nil {
		return
	}
	m.syncTopology()
	a.syncTopology()
	b.syncTopology()
	n := len(m.values)
	if n == 0 {
		m.tracked = false
		m.valuesSynced = false
		return
	}
	if len(a.values) == n && len(b.values) == n && m.sameTopology(a) && m.sameTopology(b) {
		av, bv, dv := a.values, b.values, m.values
		switch op {
		case 0:
			for i := range dv {
				dv[i] = av[i] + bv[i]
			}
		case 1:
			for i := range dv {
				dv[i] = av[i] - bv[i]
			}
		case 2:
			for i := range dv {
				dv[i] = av[i] * bv[i]
			}
		}
		m.tracked = false
		m.valuesSynced = false
		return
	}
	m.ensureScratch(n)
	dst := m.scratch
	for i := range n {
		va := a.valueForNode(m, i)
		vb := b.valueForNode(m, i)
		switch op {
		case 0:
			dst[i] = va + vb
		case 1:
			dst[i] = va - vb
		case 2:
			dst[i] = va * vb
		}
	}
	m.values, m.scratch = dst, m.values
	m.tracked = false
	m.valuesSynced = false
}

// Combine sets m to the weighted sum of terms (sum of term.Map * term.Weight).
// Aliasing m inside terms is safe, and repeated calls perform zero heap allocations after warm-up.
func (m *NavInfluenceMap) Combine(terms ...WeightedMap) {
	if m == nil {
		return
	}
	m.syncTopology()
	n := len(m.values)
	if n == 0 {
		m.tracked = false
		m.valuesSynced = false
		return
	}
	aliased := false
	for _, t := range terms {
		if t.Map != nil {
			t.Map.syncTopology()
			if t.Map == m {
				aliased = true
			}
		}
	}
	var dst []float32
	if aliased {
		m.ensureScratch(n)
		dst = m.scratch
	} else {
		dst = m.values
	}
	clear(dst)

	for _, t := range terms {
		if t.Map == nil {
			continue
		}
		w := sanitizeFloat32(t.Weight)
		if w == 0 {
			continue
		}
		src := t.Map
		if len(src.values) == n && m.sameTopology(src) {
			sv := src.values
			for i := range dst {
				dst[i] += sv[i] * w
			}
		} else {
			m.copyMapped(dst, src, w, true)
		}
	}
	if aliased {
		m.values, m.scratch = dst, m.values
	}
	m.tracked = false
	m.valuesSynced = false
}

// AddScaled adds src * weight into m in place without allocating.
func (m *NavInfluenceMap) AddScaled(src *NavInfluenceMap, weight float32) {
	if m == nil || src == nil {
		return
	}
	m.syncTopology()
	src.syncTopology()
	w := sanitizeFloat32(weight)
	if w == 0 || len(m.values) == 0 {
		return
	}
	if len(src.values) == len(m.values) && m.sameTopology(src) {
		dv, sv := m.values, src.values
		for i := range dv {
			dv[i] += sv[i] * w
		}
	} else {
		m.copyMapped(m.values, src, w, true)
	}
	m.tracked = false
	m.valuesSynced = false
}

// Scale multiplies every polygon value in m by s in place (non-finite s treated as 0).
func (m *NavInfluenceMap) Scale(s float32) {
	if m == nil {
		return
	}
	m.syncTopology()
	s = sanitizeFloat32(s)
	for i := range m.values {
		m.values[i] *= s
	}
	m.tracked = false
	m.valuesSynced = false
}

// Abs replaces every polygon value in m with its absolute value in place.
func (m *NavInfluenceMap) Abs() {
	if m == nil {
		return
	}
	m.syncTopology()
	for i, v := range m.values {
		if v < 0 {
			m.values[i] = -v
		}
	}
	m.tracked = false
	m.valuesSynced = false
}

// Clamp clamps every polygon value in m into [minVal, maxVal] in place.
// Non-finite NaN bounds or minVal > maxVal are ignored.
func (m *NavInfluenceMap) Clamp(minVal, maxVal float32) {
	if m == nil || math.IsNaN(float64(minVal)) || math.IsNaN(float64(maxVal)) || minVal > maxVal {
		return
	}
	m.syncTopology()
	for i, v := range m.values {
		if v < minVal {
			m.values[i] = minVal
		} else if v > maxVal {
			m.values[i] = maxVal
		}
	}
	m.tracked = false
	m.valuesSynced = false
}

// Normalize divides every polygon value in m by the maximum absolute value across the map,
// preserving 0 as neutral. It is a no-op if every polygon is 0.
func (m *NavInfluenceMap) Normalize() {
	if m == nil {
		return
	}
	m.syncTopology()
	var maxAbs float32
	for _, v := range m.values {
		if v < 0 {
			v = -v
		}
		if v > maxAbs {
			maxAbs = v
		}
	}
	if !(maxAbs > 0) || math.IsInf(float64(maxAbs), 0) {
		return
	}
	inv := 1 / maxAbs
	for i := range m.values {
		m.values[i] *= inv
	}
	m.tracked = false
	m.valuesSynced = false
}

// HighestInRadius finds the matching polygon with the highest influence value within radius of center.
// When q.Reachable is true, radius is measured along the navmesh portal graph from center so
// stacked floors cannot be jumped vertically. Ties break deterministically by smaller distance,
// then deterministic polygon order.
func (m *NavInfluenceMap) HighestInRadius(center math3d.Vec3, radius float32, q InfluenceQuery) (InfluenceSample, bool) {
	return m.extremumInRadius(center, radius, q, true)
}

// LowestInRadius finds the matching polygon with the lowest influence value within radius of center.
// When q.Reachable is true, radius is measured along the navmesh portal graph from center so
// stacked floors cannot be jumped vertically. Ties break deterministically by smaller distance,
// then deterministic polygon order.
func (m *NavInfluenceMap) LowestInRadius(center math3d.Vec3, radius float32, q InfluenceQuery) (InfluenceSample, bool) {
	return m.extremumInRadius(center, radius, q, false)
}

// Highest finds the highest-valued matching polygon across the entire map.
func (m *NavInfluenceMap) Highest(filter pathfind3d.NavFilter) (InfluenceSample, bool) {
	return m.extremumGlobal(filter, true)
}

// Lowest finds the lowest-valued matching polygon across the entire map.
func (m *NavInfluenceMap) Lowest(filter pathfind3d.NavFilter) (InfluenceSample, bool) {
	return m.extremumGlobal(filter, false)
}

func (m *NavInfluenceMap) extremumGlobal(filter pathfind3d.NavFilter, wantHigh bool) (InfluenceSample, bool) {
	if m == nil {
		return InfluenceSample{}, false
	}
	m.syncTopology()
	if len(m.nodes) == 0 {
		return InfluenceSample{}, false
	}
	f := effectiveFilter(filter)
	bestIdx := -1
	var bestVal float32
	for i := range m.nodes {
		nd := &m.nodes[i]
		if !f.Allows(nd.area, nd.flags) {
			continue
		}
		v := m.values[i]
		if bestIdx < 0 || (wantHigh && v > bestVal) || (!wantHigh && v < bestVal) {
			bestIdx = i
			bestVal = v
		}
	}
	if bestIdx < 0 {
		return InfluenceSample{}, false
	}
	nd := &m.nodes[bestIdx]
	return InfluenceSample{
		Pos:       nd.center,
		Value:     bestVal,
		Distance:  0,
		PolyIndex: nd.polyIndex,
		PolyRef:   nd.polyRef,
	}, true
}

func (m *NavInfluenceMap) extremumInRadius(center math3d.Vec3, radius float32, q InfluenceQuery, wantHigh bool) (InfluenceSample, bool) {
	if m == nil || !isFiniteVec3(center) {
		return InfluenceSample{}, false
	}
	m.syncTopology()
	if len(m.nodes) == 0 {
		return InfluenceSample{}, false
	}
	rad := float64(radius)
	if math.IsNaN(rad) || rad < 0 {
		rad = 0
	}
	infRad := math.IsInf(rad, 1)
	f := effectiveFilter(q.Filter)

	bestIdx := -1
	var bestVal float32
	bestDist := math.Inf(1)

	consider := func(idx int, dist float64) {
		v := m.values[idx]
		if bestIdx < 0 {
			bestIdx = idx
			bestVal = v
			bestDist = dist
			return
		}
		better := false
		if wantHigh {
			if v > bestVal {
				better = true
			} else if v == bestVal {
				better = dist < bestDist || (dist == bestDist && idx < bestIdx)
			}
		} else {
			if v < bestVal {
				better = true
			} else if v == bestVal {
				better = dist < bestDist || (dist == bestDist && idx < bestIdx)
			}
		}
		if better {
			bestIdx = idx
			bestVal = v
			bestDist = dist
		}
	}

	if q.Reachable {
		startIdx, ok := m.locateNode(center, q.SnapExtent, f)
		if !ok {
			return InfluenceSample{}, false
		}
		m.runDijkstra(startIdx, rad, infRad, f, q.IncludeOffMesh)
		for _, idx := range m.dijkVisited {
			if q.ExcludeCenter && idx == startIdx {
				continue
			}
			consider(idx, m.dijkDist[idx])
		}
	} else {
		centerIdx := -1
		if q.ExcludeCenter {
			if idx, ok := m.locateNode(center, q.SnapExtent, f); ok {
				centerIdx = idx
			}
		}
		for i := range m.nodes {
			if q.ExcludeCenter && i == centerIdx {
				continue
			}
			nd := &m.nodes[i]
			if !f.Allows(nd.area, nd.flags) {
				continue
			}
			d := dist3D64(center, nd.center)
			if !infRad && d > rad {
				continue
			}
			consider(i, d)
		}
	}

	if bestIdx < 0 {
		return InfluenceSample{}, false
	}
	nd := &m.nodes[bestIdx]
	return InfluenceSample{
		Pos:       nd.center,
		Value:     bestVal,
		Distance:  float32(bestDist),
		PolyIndex: nd.polyIndex,
		PolyRef:   nd.polyRef,
	}, true
}

// --- Internal graph sync, geodesic stamping, and Dijkstra ---

func (m *NavInfluenceMap) syncTopology() {
	if m.mesh != nil {
		rev := m.mesh.Revision()
		if m.hasSynced && m.syncedRev == rev && len(m.nodes) == len(m.mesh.Polys) {
			return
		}
		m.rebuildStaticGraph()
		m.syncedRev = rev
		m.hasSynced = true
		if m.sourceCount > 0 {
			m.dirty = true
		}
		return
	}
	if m.tiled != nil {
		rev := m.tiled.Revision()
		if m.hasSynced && m.syncedRev == rev {
			return
		}
		m.rebuildTiledGraph()
		m.syncedRev = rev
		m.hasSynced = true
		if m.sourceCount > 0 {
			m.dirty = true
		}
	}
}

func (m *NavInfluenceMap) rebuildStaticGraph() {
	nm := m.mesh
	n := len(nm.Polys)
	preserve := m.hasSynced && len(m.values) == n
	if preserve {
		m.oldValues = append(m.oldValues[:0], m.values...)
	}

	if cap(m.nodes) < n {
		m.nodes = make([]navInfNode, n)
	} else {
		m.nodes = m.nodes[:n]
	}
	m.edges = m.edges[:0]

	for i := range n {
		p := &nm.Polys[i]
		edgeStart := len(m.edges)
		for k := range p.Links {
			lnk := &p.Links[k]
			if lnk.Neighbor < 0 || lnk.Neighbor >= n {
				continue
			}
			dstCenter := nm.Polys[lnk.Neighbor].Center
			var d float32
			var area pathfind3d.NavArea
			var filterFlags pathfind3d.NavFlags
			if lnk.OffMesh {
				area, filterFlags, _ = nm.OffMeshLinkMeta(*lnk)
				if lnk.Cost > 0 && !math.IsNaN(float64(lnk.Cost)) && !math.IsInf(float64(lnk.Cost), 0) {
					d = lnk.Cost
				} else {
					d = float32(dist3D64(p.Center, lnk.Left) + dist3D64(lnk.Left, lnk.End) + dist3D64(lnk.End, dstCenter))
				}
			} else {
				mid := lnk.Left.Add(lnk.Right).Scale(0.5)
				d = float32(dist3D64(p.Center, mid) + dist3D64(mid, dstCenter))
			}
			m.edges = append(m.edges, navInfEdge{
				to:          lnk.Neighbor,
				dist:        d,
				flags:       lnk.Flags,
				area:        area,
				filterFlags: filterFlags,
				offMesh:     lnk.OffMesh,
			})
		}
		m.nodes[i] = navInfNode{
			center:    p.Center,
			area:      p.Area,
			flags:     p.Flags,
			polyIndex: i,
			edgeStart: edgeStart,
			edgeCount: len(m.edges) - edgeStart,
		}
	}

	m.resizeValueBuffers(n)
	if preserve {
		copy(m.values, m.oldValues)
	} else {
		clear(m.values)
	}
	clear(m.base)
	m.valuesSynced = false
}

func (m *NavInfluenceMap) rebuildTiledGraph() {
	tm := m.tiled
	hadPrev := m.hasSynced && len(m.values) > 0 && len(m.nodes) == len(m.values)
	if hadPrev {
		m.oldValues = append(m.oldValues[:0], m.values...)
		m.oldRefs = m.oldRefs[:0]
		for i := range m.nodes {
			m.oldRefs = append(m.oldRefs, m.nodes[i].polyRef)
		}
	}

	m.tileCoordsBuf = tm.AppendTileCoords(m.tileCoordsBuf[:0])
	m.nodes = m.nodes[:0]
	if m.refIndex == nil {
		m.refIndex = make(map[pathfind3d.NavPolyRef]int, tm.PolygonCount())
	} else {
		clear(m.refIndex)
	}

	for _, c := range m.tileCoordsBuf {
		m.polyRefsBuf = tm.AppendTilePolygonRefs(m.polyRefsBuf[:0], c)
		for _, ref := range m.polyRefsBuf {
			center, ok := tm.PolygonCenter(ref)
			if !ok {
				continue
			}
			idx := len(m.nodes)
			m.refIndex[ref] = idx
			m.nodes = append(m.nodes, navInfNode{
				center:    center,
				area:      tm.PolygonArea(ref),
				flags:     tm.PolygonFlags(ref),
				polyIndex: -1,
				polyRef:   ref,
			})
		}
	}

	m.edges = m.edges[:0]
	for i := range m.nodes {
		nd := &m.nodes[i]
		edgeStart := len(m.edges)
		m.linksBuf = tm.AppendLinks(m.linksBuf[:0], nd.polyRef)
		for k := range m.linksBuf {
			lnk := &m.linksBuf[k]
			toIdx, ok := m.refIndex[lnk.Neighbor]
			if !ok {
				continue
			}
			dstCenter := m.nodes[toIdx].center
			var d float32
			if lnk.OffMesh {
				if lnk.Cost > 0 && !math.IsNaN(float64(lnk.Cost)) && !math.IsInf(float64(lnk.Cost), 0) {
					d = lnk.Cost
				} else {
					d = float32(dist3D64(nd.center, lnk.Left) + dist3D64(lnk.Left, lnk.End) + dist3D64(lnk.End, dstCenter))
				}
			} else {
				mid := lnk.Left.Add(lnk.Right).Scale(0.5)
				d = float32(dist3D64(nd.center, mid) + dist3D64(mid, dstCenter))
			}
			m.edges = append(m.edges, navInfEdge{
				to:          toIdx,
				dist:        d,
				flags:       lnk.Flags,
				area:        lnk.Area,
				filterFlags: lnk.FilterFlags,
				offMesh:     lnk.OffMesh,
			})
		}
		nd.edgeStart = edgeStart
		nd.edgeCount = len(m.edges) - edgeStart
	}

	n := len(m.nodes)
	m.resizeValueBuffers(n)
	clear(m.values)
	if hadPrev {
		for i, ref := range m.oldRefs {
			if newIdx, ok := m.refIndex[ref]; ok {
				m.values[newIdx] = m.oldValues[i]
			}
		}
	}
	clear(m.base)
	m.valuesSynced = false
}

func (m *NavInfluenceMap) resizeValueBuffers(n int) {
	if cap(m.values) < n {
		m.values = make([]float32, n)
	} else {
		m.values = m.values[:n]
	}
	if cap(m.base) < n {
		m.base = make([]float32, n)
	} else {
		m.base = m.base[:n]
	}
}

func (m *NavInfluenceMap) ensureScratch(n int) {
	if cap(m.scratch) < n {
		m.scratch = make([]float32, n)
	} else {
		m.scratch = m.scratch[:n]
	}
}

func (m *NavInfluenceMap) ensureSpreadBuffers(n int) {
	m.ensureScratch(n)
	if cap(m.bestPos) < n {
		m.bestPos = make([]float32, n)
	} else {
		m.bestPos = m.bestPos[:n]
	}
	if cap(m.bestNeg) < n {
		m.bestNeg = make([]float32, n)
	} else {
		m.bestNeg = m.bestNeg[:n]
	}
	if cap(m.allowed) < n {
		m.allowed = make([]uint8, n)
	} else {
		m.allowed = m.allowed[:n]
	}
}

func (m *NavInfluenceMap) ensureDijkstraBuffers(n int) {
	if cap(m.dijkGen) < n {
		m.dijkGen = make([]uint32, n)
		m.dijkCurGen = 0
	} else {
		m.dijkGen = m.dijkGen[:n]
	}
	if cap(m.dijkDist) < n {
		m.dijkDist = make([]float64, n)
	} else {
		m.dijkDist = m.dijkDist[:n]
	}
	if cap(m.dijkHeapPos) < n {
		m.dijkHeapPos = make([]int, n)
	} else {
		m.dijkHeapPos = m.dijkHeapPos[:n]
	}
}

func (m *NavInfluenceMap) locateNode(pos, snapExtent math3d.Vec3, filter pathfind3d.NavFilter) (int, bool) {
	if !isFiniteVec3(pos) || len(m.nodes) == 0 {
		return -1, false
	}
	if m.mesh != nil {
		if idx, ok := m.mesh.FindPolygonWithFilter(pos, filter); ok && idx >= 0 && idx < len(m.nodes) {
			return idx, true
		}
		if snapExtent.X > 0 || snapExtent.Y > 0 || snapExtent.Z > 0 {
			if _, idx, ok := m.mesh.NearestPointWithFilter(pos, snapExtent, filter); ok && idx >= 0 && idx < len(m.nodes) {
				return idx, true
			}
		}
		return -1, false
	}
	if m.tiled != nil {
		if ref, ok := m.tiled.FindPolygonWithFilter(pos, filter); ok {
			if idx, found := m.refIndex[ref]; found {
				return idx, true
			}
		}
		if snapExtent.X > 0 || snapExtent.Y > 0 || snapExtent.Z > 0 {
			if _, ref, ok := m.tiled.NearestPointWithFilter(pos, snapExtent, filter); ok {
				if idx, found := m.refIndex[ref]; found {
					return idx, true
				}
			}
		}
	}
	return -1, false
}

func (m *NavInfluenceMap) stampInto(dst []float32, src InfluenceSource) {
	if len(dst) == 0 {
		return
	}
	strength := sanitizeFloat32(src.Strength)
	if strength == 0 {
		return
	}
	f := effectiveFilter(src.Filter)
	startIdx, ok := m.locateNode(src.Pos, src.SnapExtent, f)
	if !ok {
		return
	}
	rad := sanitizeRadius(src.Radius)
	if rad <= 0 {
		dst[startIdx] += strength
		return
	}
	m.runDijkstra(startIdx, float64(rad), false, f, src.IncludeOffMesh)
	for _, idx := range m.dijkVisited {
		att := evalFalloff3D(float32(m.dijkDist[idx]), rad, src)
		if att != 0 {
			dst[idx] += strength * att
		}
	}
}

func (m *NavInfluenceMap) runDijkstra(startIdx int, maxDist float64, infRad bool, filter pathfind3d.NavFilter, includeOffMesh bool) {
	n := len(m.nodes)
	m.ensureDijkstraBuffers(n)
	m.dijkCurGen++
	if m.dijkCurGen == 0 {
		clear(m.dijkGen)
		m.dijkCurGen = 1
	}
	gen := m.dijkCurGen
	m.dijkHeap = m.dijkHeap[:0]
	m.dijkVisited = m.dijkVisited[:0]

	m.dijkGen[startIdx] = gen
	m.dijkDist[startIdx] = 0
	m.dijkHeap = append(m.dijkHeap, dijkHeapItem{node: startIdx, dist: 0})
	m.dijkHeapPos[startIdx] = 0

	for len(m.dijkHeap) > 0 {
		cur := m.dijkPop()
		m.dijkVisited = append(m.dijkVisited, cur.node)
		nd := &m.nodes[cur.node]
		end := nd.edgeStart + nd.edgeCount
		for ei := nd.edgeStart; ei < end; ei++ {
			e := m.edges[ei]
			if !edgeTraversable(e, includeOffMesh, filter) {
				continue
			}
			v := e.to
			vn := &m.nodes[v]
			if !filter.Allows(vn.area, vn.flags) {
				continue
			}
			nextD := cur.dist + float64(e.dist)
			if !infRad && nextD > maxDist {
				continue
			}
			if m.dijkGen[v] != gen {
				m.dijkGen[v] = gen
				m.dijkDist[v] = nextD
				pos := len(m.dijkHeap)
				m.dijkHeap = append(m.dijkHeap, dijkHeapItem{node: v, dist: nextD})
				m.dijkHeapPos[v] = pos
				m.dijkSiftUp(pos)
			} else if nextD < m.dijkDist[v] {
				m.dijkDist[v] = nextD
				pos := m.dijkHeapPos[v]
				if pos >= 0 && pos < len(m.dijkHeap) {
					m.dijkHeap[pos].dist = nextD
					m.dijkSiftUp(pos)
				}
			}
		}
	}
}

func (m *NavInfluenceMap) dijkPop() dijkHeapItem {
	h := m.dijkHeap
	top := h[0]
	m.dijkHeapPos[top.node] = -1
	last := h[len(h)-1]
	h = h[:len(h)-1]
	m.dijkHeap = h
	if len(h) > 0 {
		h[0] = last
		m.dijkHeapPos[last.node] = 0
		m.dijkSiftDown(0)
	}
	return top
}

func dijkBetter(a, b dijkHeapItem) bool {
	if a.dist != b.dist {
		return a.dist < b.dist
	}
	return a.node < b.node
}

func (m *NavInfluenceMap) dijkSiftUp(i int) {
	h := m.dijkHeap
	for i > 0 {
		p := (i - 1) / 2
		if !dijkBetter(h[i], h[p]) {
			break
		}
		h[i], h[p] = h[p], h[i]
		m.dijkHeapPos[h[i].node] = i
		m.dijkHeapPos[h[p].node] = p
		i = p
	}
}

func (m *NavInfluenceMap) dijkSiftDown(i int) {
	h := m.dijkHeap
	n := len(h)
	for {
		l := 2*i + 1
		if l >= n {
			break
		}
		best := l
		if r := l + 1; r < n && dijkBetter(h[r], h[l]) {
			best = r
		}
		if !dijkBetter(h[best], h[i]) {
			break
		}
		h[i], h[best] = h[best], h[i]
		m.dijkHeapPos[h[i].node] = i
		m.dijkHeapPos[h[best].node] = best
		i = best
	}
}

func (m *NavInfluenceMap) sameTopology(other *NavInfluenceMap) bool {
	if m.mesh != nil && m.mesh == other.mesh {
		return true
	}
	if m.tiled != nil && m.tiled == other.tiled {
		return true
	}
	return false
}

func (m *NavInfluenceMap) valueForNode(target *NavInfluenceMap, targetIdx int) float32 {
	if m.sameTopology(target) && targetIdx < len(m.values) {
		return m.values[targetIdx]
	}
	nd := &target.nodes[targetIdx]
	if v, ok := m.Sample(nd.center); ok {
		return v
	}
	return 0
}

func (m *NavInfluenceMap) copyMapped(dst []float32, src *NavInfluenceMap, weight float32, additive bool) {
	for i := range dst {
		v := src.valueForNode(m, i) * weight
		if additive {
			dst[i] += v
		} else {
			dst[i] = v
		}
	}
}

func makeSourceID(gen, idx uint32) InfluenceSourceID {
	return InfluenceSourceID(uint64(gen)<<32 | uint64(idx))
}

func (m *NavInfluenceMap) lookupSlot(id InfluenceSourceID) (int, bool) {
	if m == nil || id == 0 {
		return 0, false
	}
	gen := uint32(id >> 32)
	idx := int(uint32(id))
	if gen == 0 || idx < 0 || idx >= len(m.slots) {
		return 0, false
	}
	s := &m.slots[idx]
	if !s.active || s.gen != gen {
		return 0, false
	}
	return idx, true
}

func evalFalloff3D(dist, radius float32, src InfluenceSource) float32 {
	if radius <= 0 {
		if dist <= 0 {
			return 1
		}
		return 0
	}
	if dist > radius {
		return 0
	}
	switch src.Falloff {
	case ai.FalloffExponential:
		rate := float64(src.FalloffRate)
		if !(rate > 0) || math.IsInf(rate, 0) {
			rate = 1
		}
		return float32(math.Exp(-rate * float64(dist)))
	case ai.FalloffCustom:
		if src.CustomFalloff != nil {
			return sanitizeFloat32(src.CustomFalloff(dist, radius))
		}
		fallthrough
	default: // ai.FalloffLinear
		f := 1 - float64(dist)/float64(radius)
		if f <= 0 {
			return 0
		}
		return float32(f)
	}
}

func edgeTraversable(e navInfEdge, includeOffMesh bool, filter pathfind3d.NavFilter) bool {
	if e.offMesh {
		return includeOffMesh && filter.Allows(e.area, e.filterFlags)
	}
	if e.flags != 0 {
		return edgeFlagsAllowed(e.flags, filter)
	}
	return true
}

func edgeFlagsAllowed(raw uint32, filter pathfind3d.NavFilter) bool {
	flags := pathfind3d.NavFlags(raw)
	if filter.ExcludeFlags != 0 && (flags&filter.ExcludeFlags) != 0 {
		return false
	}
	if filter.IncludeFlags != 0 && (flags&filter.IncludeFlags) == 0 {
		return false
	}
	return true
}

func sanitizeFloat32(v float32) float32 {
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
		return 0
	}
	return v
}

func sanitizeRadius(r float32) float32 {
	if !(r > 0) || math.IsInf(float64(r), 0) {
		return 0
	}
	return r
}
