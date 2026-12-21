package netplay

import "math"

// PeerView3D describes a peer's 3D focus position and optional forward view direction
// for GridInterest3D cell, distance, and view-cone relevance filtering.
type PeerView3D struct {
	// X, Y, Z is the peer's 3D focus position in world units.
	X, Y, Z float32
	// DirX, DirY, DirZ is the peer's optional forward view direction. It is normalized
	// internally; a zero vector disables view-cone filtering for this peer.
	DirX, DirY, DirZ float32
}

type gridCell3D struct {
	x int64
	y int64
	z int64
}

type gridNode3D struct {
	id   EntityID
	x    float32
	y    float32
	z    float32
	next uint32 // 1-based index into GridInterest3D.nodes; 0 marks end of cell list
}

// GridInterest3D is a 3D spatial interest provider backed by a uniform 3D cell grid
// with optional Euclidean distance (MaxDistance) and forward view-cone (ConeHalfAngle,
// CloseRadius) relevance filtering.
//
// Pass a *GridInterest3D to ServerWorld.SetInterestProvider to bucket entities once
// per Step in O(entities) time and query only nearby 3D cells per peer without steady-state
// allocations. Visible and Priority are read-only and safe for concurrent calls; Prepare
// and Query reuse internal buffers, so a *GridInterest3D attached via SetInterestProvider
// must not be stepped concurrently across multiple ServerWorlds.
type GridInterest3D struct {
	// CellSize is the uniform 3D cell edge length in world units (must be finite and > 0).
	CellSize float32
	// Radius is the maximum Chebyshev cell distance around the peer's focus cell
	// (a (2*Radius+1)^3 cube of cells). When Radius == 0 and MaxDistance > 0, the
	// search cell radius is derived automatically from MaxDistance / CellSize; when
	// both are 0, only the focus cell is searched. Negative values restrict visibility
	// to Always entities.
	Radius int
	// MaxDistance optionally caps visibility to entities within Euclidean distance
	// MaxDistance of the peer's focus position. Values <= 0 or non-finite disable
	// the spherical distance cap.
	MaxDistance float32
	// ConeHalfAngle optionally restricts visibility to entities inside the peer's
	// forward view cone of half-angle ConeHalfAngle radians (in (0, pi)) around
	// PeerView3D.(DirX, DirY, DirZ). Values <= 0, >= pi, or NaN disable cone filtering.
	ConeHalfAngle float32
	// CloseRadius keeps entities within CloseRadius Euclidean distance of the peer's
	// focus visible regardless of ConeHalfAngle (360-degree close awareness).
	// Ignored when <= 0 or non-finite.
	CloseRadius float32
	// Position extracts an entity's 3D world position. When nil, GridInterest3D falls
	// back to (e.X, e.Y, 0, true). WorldReplicator.Position3D plugs directly here.
	Position func(e EntityState) (x, y, z float32, ok bool)
	// Focus returns the peer's 3D focus position and optional forward view direction.
	Focus func(peer PeerID) (PeerView3D, bool)
	// Always marks entities that remain visible regardless of spatial bounds.
	Always func(e EntityState) bool

	preparedCellSize float32
	cellHead         map[gridCell3D]gridCellHead
	activeCells      []gridCell3D
	gen              uint32
	nodes            []gridNode3D
	always           []EntityID
}

func isFiniteF64(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func gridCell3DOf(x, y, z, cellSize float32) (gridCell3D, bool) {
	if !validCellSize(cellSize) {
		return gridCell3D{}, false
	}
	cx, ok := gridCoord(x, cellSize)
	if !ok {
		return gridCell3D{}, false
	}
	cy, ok := gridCoord(y, cellSize)
	if !ok {
		return gridCell3D{}, false
	}
	cz, ok := gridCoord(z, cellSize)
	if !ok {
		return gridCell3D{}, false
	}
	return gridCell3D{x: cx, y: cy, z: cz}, true
}

func (g *GridInterest3D) entityPos(e EntityState) (x, y, z float32, ok bool) {
	if g.Position != nil {
		x, y, z, ok = g.Position(e)
		if !ok {
			return 0, 0, 0, false
		}
	} else {
		x, y, z = e.X, e.Y, 0
	}
	if !isFiniteF64(float64(x)) || !isFiniteF64(float64(y)) || !isFiniteF64(float64(z)) {
		return 0, 0, 0, false
	}
	return x, y, z, true
}

func (g *GridInterest3D) effectiveCellRadius(cs float32) (uint64, bool) {
	if g.Radius < 0 {
		return 0, false
	}
	if g.Radius > 0 {
		return uint64(g.Radius), true
	}
	md := float64(g.MaxDistance)
	if md > 0 && isFiniteF64(md) {
		cells := math.Floor(md/float64(cs)) + 1
		if !isFiniteF64(cells) || cells >= maxInt64BoundFloat {
			return math.MaxInt64, true
		}
		return uint64(cells), true
	}
	return 0, true
}

type viewFilter3D struct {
	fx, fy, fz float64
	hasMaxDist bool
	maxDistSq  float64
	hasCone    bool
	cosHalf    float64
	dirX       float64
	dirY       float64
	dirZ       float64
	hasClose   bool
	closeSq    float64
}

func (g *GridInterest3D) buildViewFilter(v PeerView3D) (viewFilter3D, bool) {
	fx, fy, fz := float64(v.X), float64(v.Y), float64(v.Z)
	if !isFiniteF64(fx) || !isFiniteF64(fy) || !isFiniteF64(fz) {
		return viewFilter3D{}, false
	}
	vf := viewFilter3D{fx: fx, fy: fy, fz: fz}
	if md := float64(g.MaxDistance); md > 0 && isFiniteF64(md) {
		vf.hasMaxDist = true
		vf.maxDistSq = md * md
	}
	if ha := float64(g.ConeHalfAngle); ha > 0 && ha < math.Pi && isFiniteF64(ha) {
		dx, dy, dz := float64(v.DirX), float64(v.DirY), float64(v.DirZ)
		if isFiniteF64(dx) && isFiniteF64(dy) && isFiniteF64(dz) {
			dLenSq := dx*dx + dy*dy + dz*dz
			if dLenSq > 0 && isFiniteF64(dLenSq) {
				inv := 1.0 / math.Sqrt(dLenSq)
				vf.hasCone = true
				vf.cosHalf = math.Cos(ha)
				vf.dirX = dx * inv
				vf.dirY = dy * inv
				vf.dirZ = dz * inv
				if cr := float64(g.CloseRadius); cr > 0 && isFiniteF64(cr) {
					vf.hasClose = true
					vf.closeSq = cr * cr
				}
			}
		}
	}
	return vf, true
}

func (vf viewFilter3D) matches(ex, ey, ez float32) bool {
	if !vf.hasMaxDist && !vf.hasCone {
		return true
	}
	dx := float64(ex) - vf.fx
	dy := float64(ey) - vf.fy
	dz := float64(ez) - vf.fz
	distSq := dx*dx + dy*dy + dz*dz
	if math.IsNaN(distSq) {
		return false
	}
	if vf.hasMaxDist && distSq > vf.maxDistSq {
		return false
	}
	if vf.hasCone {
		if distSq == 0 || (vf.hasClose && distSq <= vf.closeSq) {
			return true
		}
		if math.IsInf(distSq, 0) {
			return false
		}
		dot := dx*vf.dirX + dy*vf.dirY + dz*vf.dirZ
		return dot/math.Sqrt(distSq) >= vf.cosHalf
	}
	return true
}

// Visible reports whether e is visible to peer under g's 3D grid, distance, and
// view-cone settings. Entities matched by Always are visible regardless of Focus,
// Radius, CellSize, MaxDistance, or ConeHalfAngle.
func (g *GridInterest3D) Visible(peer PeerID, e EntityState) bool {
	if g == nil {
		return false
	}
	if g.Always != nil && g.Always(e) {
		return true
	}
	if !validCellSize(g.CellSize) || g.Focus == nil {
		return false
	}
	ru, ok := g.effectiveCellRadius(g.CellSize)
	if !ok {
		return false
	}
	view, ok := g.Focus(peer)
	if !ok {
		return false
	}
	vf, ok := g.buildViewFilter(view)
	if !ok {
		return false
	}
	fc, ok := gridCell3DOf(view.X, view.Y, view.Z, g.CellSize)
	if !ok {
		return false
	}
	ex, ey, ez, ok := g.entityPos(e)
	if !ok {
		return false
	}
	ec, ok := gridCell3DOf(ex, ey, ez, g.CellSize)
	if !ok {
		return false
	}
	if !absDiffLE(ec.x, fc.x, ru) || !absDiffLE(ec.y, fc.y, ru) || !absDiffLE(ec.z, fc.z, ru) {
		return false
	}
	return vf.matches(ex, ey, ez)
}

// Prepare buckets entities into uniform 3D grid cells once per Step, reusing
// internal buffers across ticks to avoid steady-state allocations.
func (g *GridInterest3D) Prepare(entities []EntityState) {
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
		g.cellHead = make(map[gridCell3D]gridCellHead, min(len(entities), 1024))
	}

	for _, e := range entities {
		if g.Always != nil && g.Always(e) {
			g.always = append(g.always, e.ID)
			continue
		}
		if !spatial {
			continue
		}
		ex, ey, ez, ok := g.entityPos(e)
		if !ok {
			continue
		}
		cell, ok := gridCell3DOf(ex, ey, ez, cs)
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
		g.nodes = append(g.nodes, gridNode3D{id: e.ID, x: ex, y: ey, z: ez, next: prev})
		g.cellHead[cell] = gridCellHead{head: uint32(len(g.nodes)), gen: gen}
	}
}

// Query appends the EntityIDs visible to peer from the most recent Prepare call
// to dst and returns the extended slice. Always entities are included once and
// never duplicated with spatial cells.
func (g *GridInterest3D) Query(peer PeerID, dst []EntityID) []EntityID {
	if g == nil {
		return dst
	}
	dst = append(dst, g.always...)
	cs := g.preparedCellSize
	if g.Focus == nil || len(g.activeCells) == 0 || !validCellSize(cs) {
		return dst
	}
	ru, ok := g.effectiveCellRadius(cs)
	if !ok {
		return dst
	}
	view, ok := g.Focus(peer)
	if !ok {
		return dst
	}
	vf, ok := g.buildViewFilter(view)
	if !ok {
		return dst
	}
	fc, ok := gridCell3DOf(view.X, view.Y, view.Z, cs)
	if !ok {
		return dst
	}

	// Direct 3D neighborhood lookup is cheaper than scanning occupied cells only
	// when (2*r+1)^3 <= len(activeCells) and r is safely bounded.
	const maxDirectRadius3D = 16
	direct := ru <= maxDirectRadius3D &&
		fc.x >= math.MinInt64+int64(ru) && fc.x <= math.MaxInt64-int64(ru) &&
		fc.y >= math.MinInt64+int64(ru) && fc.y <= math.MaxInt64-int64(ru) &&
		fc.z >= math.MinInt64+int64(ru) && fc.z <= math.MaxInt64-int64(ru)
	if direct {
		side := 2*int64(ru) + 1
		direct = side*side*side <= int64(len(g.activeCells))
	}
	gen := g.gen

	if direct {
		r64 := int64(ru)
		for dx := -r64; dx <= r64; dx++ {
			cx := fc.x + dx
			for dy := -r64; dy <= r64; dy++ {
				cy := fc.y + dy
				for dz := -r64; dz <= r64; dz++ {
					entry := g.cellHead[gridCell3D{x: cx, y: cy, z: fc.z + dz}]
					if entry.gen != gen {
						continue
					}
					for idx := entry.head; idx != 0; {
						n := g.nodes[idx-1]
						if vf.matches(n.x, n.y, n.z) {
							dst = append(dst, n.id)
						}
						idx = n.next
					}
				}
			}
		}
		return dst
	}

	for _, cell := range g.activeCells {
		if absDiffLE(cell.x, fc.x, ru) && absDiffLE(cell.y, fc.y, ru) && absDiffLE(cell.z, fc.z, ru) {
			for idx := g.cellHead[cell].head; idx != 0; {
				n := g.nodes[idx-1]
				if vf.matches(n.x, n.y, n.z) {
					dst = append(dst, n.id)
				}
				idx = n.next
			}
		}
	}
	return dst
}

// Priority computes a distance- and view-cone-weighted replication priority for e
// relative to peer, suitable for passing directly to ServerWorld.SetPriorityFunc.
// Entities matched by Always or closer to peer's focus receive higher priority;
// entities behind peer's view direction receive reduced weight.
func (g *GridInterest3D) Priority(peer PeerID, e EntityState, base float32) float32 {
	if base <= 0 || !isFiniteF64(float64(base)) {
		base = DefaultEntityPriority
	}
	if g == nil || g.Focus == nil {
		return base
	}
	if g.Always != nil && g.Always(e) {
		return base
	}
	view, ok := g.Focus(peer)
	if !ok {
		return base
	}
	vf, ok := g.buildViewFilter(view)
	if !ok {
		return base
	}
	ex, ey, ez, ok := g.entityPos(e)
	if !ok {
		return base
	}
	scale := float64(g.CellSize)
	if !validCellSize(g.CellSize) {
		scale = 1.0
	}
	dx := float64(ex) - vf.fx
	dy := float64(ey) - vf.fy
	dz := float64(ez) - vf.fz
	dist := math.Sqrt(dx*dx + dy*dy + dz*dz)
	if !isFiniteF64(dist) {
		return base * 0.01
	}
	weight := 1.0 / (1.0 + dist/scale)
	if vf.hasCone && dist > 0 {
		dot := (dx*vf.dirX + dy*vf.dirY + dz*vf.dirZ) / dist
		if dot < vf.cosHalf {
			weight *= 0.5
		}
	}
	return float32(float64(base) * weight)
}
