package netplay

import "math"

// InterestProvider indexes authoritative entities once per ServerWorld.Step and
// queries the visible entity IDs for each peer, avoiding an O(peers × entities)
// scan when spatial partitioning is used. *GridInterest implements
// InterestProvider.
type InterestProvider interface {
	// Prepare indexes the authoritative entities for the current Step.
	// Implementations must treat entities and each EntityState.Props slice as
	// read-only and must not retain entities past Prepare.
	Prepare(entities []EntityState)
	// Query appends the EntityIDs visible to peer from the most recent Prepare
	// call to dst and returns the extended slice.
	Query(peer PeerID, dst []EntityID) []EntityID
}

type gridCell struct {
	x int64
	y int64
}

type gridNode struct {
	id   EntityID
	next uint32 // 1-based index into GridInterest.nodes; 0 marks end of cell list
}

type gridCellHead struct {
	head uint32
	gen  uint32
}

// GridInterest is a ready-made spatial interest filter backed by a uniform grid over EntityState.X and EntityState.Y (or Position when set). A peer sees entities within Radius grid cells of its Focus position (Chebyshev distance <= Radius, a (2*Radius+1)×(2*Radius+1) square of cells), plus any entity matched by Always.
//
// Pass a *GridInterest to ServerWorld.SetInterestProvider to bucket entities once per Step in O(entities) time and query only nearby cells per peer. Visible is read-only and safe for concurrent calls; Prepare and Query reuse internal buffers, so a *GridInterest attached via SetInterestProvider must not be stepped concurrently across multiple ServerWorlds. Visible can also be used directly or composed inside ServerWorld.SetInterest.
type GridInterest struct {
	CellSize float32
	Radius   int
	Focus    func(peer PeerID) (x, y float32, ok bool)
	Always   func(e EntityState) bool
	// Position optionally extracts an entity's 2D world coordinates. When nil,
	// GridInterest reads e.X and e.Y directly.
	Position func(e EntityState) (x, y float32, ok bool)

	preparedCellSize float32
	cellHead         map[gridCell]gridCellHead
	activeCells      []gridCell
	gen              uint32
	nodes            []gridNode
	always           []EntityID
}

// minInt64Float and maxInt64BoundFloat are exact IEEE-754 float64 values for
// -2^63 and +2^63. A floored value q converts to int64 without overflow iff
// minInt64Float <= q < maxInt64BoundFloat.
const (
	minInt64Float      = -9223372036854775808.0
	maxInt64BoundFloat = 9223372036854775808.0
)

func validCellSize(cs float32) bool {
	f := float64(cs)
	return f > 0 && !math.IsNaN(f) && !math.IsInf(f, 0)
}

func gridCoord(v, cellSize float32) (int64, bool) {
	fv := float64(v)
	if math.IsNaN(fv) || math.IsInf(fv, 0) {
		return 0, false
	}
	q := math.Floor(fv / float64(cellSize))
	if math.IsNaN(q) || math.IsInf(q, 0) || q < minInt64Float || q >= maxInt64BoundFloat {
		return 0, false
	}
	return int64(q), true
}

func gridCellOf(x, y, cellSize float32) (gridCell, bool) {
	if !validCellSize(cellSize) {
		return gridCell{}, false
	}
	cx, ok := gridCoord(x, cellSize)
	if !ok {
		return gridCell{}, false
	}
	cy, ok := gridCoord(y, cellSize)
	if !ok {
		return gridCell{}, false
	}
	return gridCell{x: cx, y: cy}, true
}

func absDiffLE(a, b int64, r uint64) bool {
	if a >= b {
		return uint64(a)-uint64(b) <= r
	}
	return uint64(b)-uint64(a) <= r
}

func (g *GridInterest) entityPos(e EntityState) (x, y float32, ok bool) {
	if g.Position != nil {
		return g.Position(e)
	}
	return e.X, e.Y, true
}

// Visible reports whether e is visible to peer under g's grid settings.
// Entities matched by Always are visible regardless of Focus, Radius, or
// CellSize. If Focus is nil or returns ok == false, if CellSize is not finite
// and positive, if Radius is negative, or if either the focus or entity
// coordinates cannot be mapped to a finite grid cell, only Always entities are
// visible.
func (g *GridInterest) Visible(peer PeerID, e EntityState) bool {
	if g == nil {
		return false
	}
	if g.Always != nil && g.Always(e) {
		return true
	}
	if g.Radius < 0 || g.Focus == nil || !validCellSize(g.CellSize) {
		return false
	}
	fx, fy, ok := g.Focus(peer)
	if !ok {
		return false
	}
	fc, ok := gridCellOf(fx, fy, g.CellSize)
	if !ok {
		return false
	}
	ex, ey, ok := g.entityPos(e)
	if !ok {
		return false
	}
	ec, ok := gridCellOf(ex, ey, g.CellSize)
	if !ok {
		return false
	}
	r := uint64(g.Radius)
	return absDiffLE(ec.x, fc.x, r) && absDiffLE(ec.y, fc.y, r)
}

// Prepare buckets entities into uniform grid cells once per Step, reusing
// internal buffers across ticks to avoid steady-state allocations.
func (g *GridInterest) Prepare(entities []EntityState) {
	if g == nil {
		return
	}
	g.always = g.always[:0]
	g.nodes = g.nodes[:0]
	prevActive := len(g.activeCells)
	g.activeCells = g.activeCells[:0]
	g.gen++
	if g.gen == 0 || (len(g.cellHead) > 4096 && len(g.cellHead) > max(prevActive*4, len(entities)*4)) {
		clear(g.cellHead)
		g.gen = 1
	}
	gen := g.gen

	cs := g.CellSize
	g.preparedCellSize = cs
	spatial := validCellSize(cs) && g.Radius >= 0
	if spatial && g.cellHead == nil && len(entities) > 0 {
		g.cellHead = make(map[gridCell]gridCellHead, min(len(entities), 1024))
	}

	for _, e := range entities {
		if g.Always != nil && g.Always(e) {
			g.always = append(g.always, e.ID)
			continue
		}
		if !spatial {
			continue
		}
		ex, ey, ok := g.entityPos(e)
		if !ok {
			continue
		}
		cell, ok := gridCellOf(ex, ey, cs)
		if !ok {
			continue
		}
		entry := g.cellHead[cell]
		var prev uint32
		if entry.gen == gen {
			prev = entry.head
		} else {
			g.activeCells = append(g.activeCells, cell)
		}
		g.nodes = append(g.nodes, gridNode{id: e.ID, next: prev})
		g.cellHead[cell] = gridCellHead{head: uint32(len(g.nodes)), gen: gen}
	}
}

// Priority computes a distance-weighted replication priority for e relative to
// peer, suitable for passing directly to ServerWorld.SetPriorityFunc.
func (g *GridInterest) Priority(peer PeerID, e EntityState, base float32) float32 {
	if base <= 0 || !isFiniteF64(float64(base)) {
		base = DefaultEntityPriority
	}
	if g == nil || g.Focus == nil {
		return base
	}
	if g.Always != nil && g.Always(e) {
		return base
	}
	fx, fy, ok := g.Focus(peer)
	if !ok || !isFiniteF64(float64(fx)) || !isFiniteF64(float64(fy)) {
		return base
	}
	ex, ey, ok := g.entityPos(e)
	if !ok || !isFiniteF64(float64(ex)) || !isFiniteF64(float64(ey)) {
		return base
	}
	scale := float64(g.CellSize)
	if !validCellSize(g.CellSize) {
		scale = 1.0
	}
	dx := float64(ex) - float64(fx)
	dy := float64(ey) - float64(fy)
	dist := math.Sqrt(dx*dx + dy*dy)
	if !isFiniteF64(dist) {
		return base * 0.01
	}
	return float32(float64(base) / (1.0 + dist/scale))
}

// Query appends the EntityIDs visible to peer from the most recent Prepare call
// to dst and returns the extended slice. Always entities are included once and
// never duplicated with spatial cells.
func (g *GridInterest) Query(peer PeerID, dst []EntityID) []EntityID {
	if g == nil {
		return dst
	}
	dst = append(dst, g.always...)
	cs := g.preparedCellSize
	if g.Radius < 0 || g.Focus == nil || len(g.activeCells) == 0 || !validCellSize(cs) {
		return dst
	}
	fx, fy, ok := g.Focus(peer)
	if !ok {
		return dst
	}
	fc, ok := gridCellOf(fx, fy, cs)
	if !ok {
		return dst
	}

	// Query directly over (2*Radius+1)^2 neighbor cells when cheaper than
	// scanning occupied cells, falling back to an overflow-safe occupied-cell
	// scan for huge Radius values or focus cells near int64 bounds.
	const maxDirectRadius = 1024
	r := g.Radius
	r64 := int64(r)
	direct := r <= maxDirectRadius &&
		fc.x >= math.MinInt64+r64 && fc.x <= math.MaxInt64-r64 &&
		fc.y >= math.MinInt64+r64 && fc.y <= math.MaxInt64-r64
	if direct {
		side := 2*r64 + 1
		direct = side*side <= int64(len(g.activeCells))
	}
	gen := g.gen

	if direct {
		for dx := -r64; dx <= r64; dx++ {
			cx := fc.x + dx
			for dy := -r64; dy <= r64; dy++ {
				entry := g.cellHead[gridCell{x: cx, y: fc.y + dy}]
				if entry.gen != gen {
					continue
				}
				for idx := entry.head; idx != 0; {
					n := g.nodes[idx-1]
					dst = append(dst, n.id)
					idx = n.next
				}
			}
		}
		return dst
	}

	ru := uint64(r)
	for _, cell := range g.activeCells {
		if absDiffLE(cell.x, fc.x, ru) && absDiffLE(cell.y, fc.y, ru) {
			for idx := g.cellHead[cell].head; idx != 0; {
				n := g.nodes[idx-1]
				dst = append(dst, n.id)
				idx = n.next
			}
		}
	}
	return dst
}
