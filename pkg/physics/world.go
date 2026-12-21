package physics

import (
	"cmp"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
	"github.com/nsgo-dev/nsgo/core"
)

// QueryMask selects which targets a query inspects. A zero QueryMask is treated as QueryAll.
type QueryMask uint32

const (
	// QueryBodies includes bodies in World.Bodies.
	QueryBodies QueryMask = 1 << iota
	// QueryTiles includes solid tiles (TileSolid) in World.Tiles.
	QueryTiles
	// QueryOneWay includes one-way platform tiles (TileOneWay) in World.Tiles.
	// During raycasts, a one-way tile only hits when the ray enters its top edge moving downward.
	QueryOneWay
	// QueryAll includes bodies, solid tiles and one-way tiles.
	QueryAll = QueryBodies | QueryTiles | QueryOneWay
)

// QuerySensors includes RigidBody sensors in RigidWorld queries, which QueryBodies and QueryAll leave out. World queries ignore it.
const QuerySensors QueryMask = 1 << 3

// OverlapHit is one body or tile overlapping a query shape.
type OverlapHit struct {
	// Body is non-nil when the hit is a body from World.Bodies.
	Body *Body
	// RigidBody is non-nil when the hit is a body from RigidWorld.Bodies.
	RigidBody *RigidBody
	// Tile is true when the hit is a tile from World.Tiles, World.TileLayers, RigidWorld.Tiles, or RigidWorld.TileLayers at (Col, Row).
	Tile      bool
	Col, Row  int
	TileFlags TileFlags
	// Contact holds the overlap normal (pointing from the hit toward the query shape), depth and contact point.
	Contact Contact
}

// RaycastHit is one intersection of a ray segment with a body or tile.
type RaycastHit struct {
	// T is the normalized distance along the ray from From (0) to To (1).
	T float32
	// Point is the world-space intersection point.
	Point core.Point
	// NormalX and NormalY form the unit surface normal at Point, or (0, 0) when the ray starts inside a shape. Segments and chains are hit from either side, with the normal facing the ray's start; a ray running along one misses it.
	NormalX, NormalY float32
	// Body is non-nil when the hit is a body from World.Bodies.
	Body *Body
	// RigidBody is non-nil when the hit is a body from RigidWorld.Bodies.
	RigidBody *RigidBody
	// Tile is true when the hit is a tile from World.Tiles, World.TileLayers, RigidWorld.Tiles, or RigidWorld.TileLayers at (Col, Row).
	Tile      bool
	Col, Row  int
	TileFlags TileFlags
}

// RaycastOptions configures filtering and interior-hit rules for World.RaycastWith,
// World.RaycastFirstWith, RigidWorld.RaycastWith, RigidWorld.RaycastFirstWith,
// and RaycastShapeWith.
type RaycastOptions struct {
	// QueryMask selects which target kinds (bodies, solid tiles, one-way tiles, and in a RigidWorld sensors) to inspect. Zero defaults to QueryAll, which leaves sensors out.
	QueryMask QueryMask
	// LayerMask filters bodies and tile grids (Tiles via TileLayer / TileGridLayers and TileLayers via TileGridLayers / TileGridCellLayers) by their Layer bitmask. Zero defaults to LayerAll.
	LayerMask LayerMask
	// HitFromInside, when true, reports a T == 0 hit when a ray starts inside a shape or solid tile.
	// When false (the zero-value default for *With methods), shapes and contiguous starting solid tiles
	// containing the ray origin are skipped while targets entered further along the ray still hit.
	HitFromInside bool
	// IgnoreBody optionally excludes one World body from the raycast.
	IgnoreBody *Body
	// IgnoreRigidBody optionally excludes one RigidWorld body from the raycast.
	IgnoreRigidBody *RigidBody
	// ExcludeBodies optionally excludes additional World bodies from the raycast.
	ExcludeBodies []*Body
	// ExcludeRigidBodies optionally excludes additional RigidWorld bodies from the raycast.
	ExcludeRigidBodies []*RigidBody
}

// QueryOptions configures filtering for World.QueryOverlapWith, World.QueryPointWith,
// RigidWorld.QueryOverlapWith, and RigidWorld.QueryPointWith.
type QueryOptions struct {
	// QueryMask selects which target kinds (bodies, solid tiles, one-way tiles, and in a RigidWorld sensors) to inspect. Zero defaults to QueryAll, which leaves sensors out.
	QueryMask QueryMask
	// LayerMask filters bodies and tile grids (Tiles via TileLayer / TileGridLayers and TileLayers via TileGridLayers / TileGridCellLayers) by their Layer bitmask. Zero defaults to LayerAll.
	LayerMask LayerMask
	// IgnoreBody optionally excludes one World body from the query.
	IgnoreBody *Body
	// IgnoreRigidBody optionally excludes one RigidWorld body from the query.
	IgnoreRigidBody *RigidBody
	// ExcludeBodies optionally excludes additional World bodies from the query.
	ExcludeBodies []*Body
	// ExcludeRigidBodies optionally excludes additional RigidWorld bodies from the query.
	ExcludeRigidBodies []*RigidBody
}

func bodyExcludedWith(b, ignore *Body, exclude []*Body) bool {
	if b == nil || b == ignore {
		return true
	}
	for _, ex := range exclude {
		if ex == b {
			return true
		}
	}
	return false
}

func rigidBodyExcludedWith(b, ignore *RigidBody, exclude []*RigidBody) bool {
	if b == nil || b == ignore {
		return true
	}
	for _, ex := range exclude {
		if ex == b {
			return true
		}
	}
	return false
}

func tileCellLayerOK(cellLayers TileGridCellLayers, col, row int, layerMask LayerMask) bool {
	if cellLayers == nil {
		return true
	}
	cl, _ := cellLayers.TileLayersAt(col, row)
	return (effectiveLayer(cl) & layerMask) != 0
}

// tileGridMatchesLayer reports whether grid can contain any tile matching layerMask.
// Grids implementing TileGridCellLayers are never culled at the grid level so per-cell
// layer overrides outside the grid's own TileGridLayers bitmask remain visible.
func tileGridMatchesLayer(grid TileGrid, fallbackLayer, layerMask LayerMask) bool {
	if grid == nil {
		return false
	}
	if _, hasCellLayers := grid.(TileGridCellLayers); hasCellLayers {
		return true
	}
	gl, _ := tileGridLayers(grid, fallbackLayer, 0)
	return (effectiveLayer(gl) & layerMask) != 0
}

// World holds bodies, triggers, an optional TileGrid, optional per-layer TileLayers and an optional RigidWorld for spatial queries and MoveAndSlide.
type World struct {
	Bodies   []*Body
	Triggers []*Trigger
	Tiles    TileGrid
	// TileLayers are optional additional TileGrids (for example one tileshape.View per physics layer), each filtered by its own TileGridLayers / TileGridCellLayers.
	TileLayers []TileGrid
	// RigidWorld is an optional RigidWorld whose static RigidBody colliders participate in World.MoveAndSlide.
	RigidWorld *RigidWorld
	// TileLayer and TileMask optionally filter tile collisions against Tiles during World.MoveAndSlide (zero defaults to LayerAll, or Tiles's TileGridLayers when implemented).
	TileLayer LayerMask
	TileMask  LayerMask
	GravityX  float32
	GravityY  float32

	triggerActive     map[*Trigger][]*Body
	triggerAreaActive [][2]*Trigger
	triggerAreaEvents []TriggerAreaEvent
	slideCollisions   []SlideCollision
	userIgnored       map[[2]*Body]struct{}
	nextBodyID        uint64
	nextTriggerID     uint64
}

func (w *World) ensureBodyID(b *Body) {
	if b == nil || b.ID != 0 {
		return
	}
	if b.internalID == 0 {
		w.nextBodyID++
		b.internalID = w.nextBodyID
	} else if b.internalID > w.nextBodyID {
		w.nextBodyID = b.internalID
	}
}

func (w *World) ensureTriggerID(tr *Trigger) {
	if tr == nil || tr.ID != 0 {
		return
	}
	if tr.internalID == 0 {
		w.nextTriggerID++
		tr.internalID = w.nextTriggerID
	} else if tr.internalID > w.nextTriggerID {
		w.nextTriggerID = tr.internalID
	}
}

// Add appends non-nil bodies to w.Bodies.
func (w *World) Add(bodies ...*Body) {
	for _, b := range bodies {
		if b != nil {
			w.ensureBodyID(b)
			w.Bodies = append(w.Bodies, b)
		}
	}
}

// Remove deletes the first occurrence of b from w.Bodies, preserving the order of remaining bodies, and cleans up any pair collision exceptions referencing b.
func (w *World) Remove(b *Body) bool {
	for i, existing := range w.Bodies {
		if existing == b {
			w.Bodies = append(w.Bodies[:i], w.Bodies[i+1:]...)
			w.cleanupBodyPairs(b)
			return true
		}
	}
	return false
}

// QueryOverlap returns all bodies and tiles overlapping shape in deterministic order:
// matching bodies in World.Bodies order followed by matching tiles in row-major order.
func (w *World) QueryOverlap(shape Shape) []OverlapHit {
	return w.QueryOverlapMask(shape, QueryAll)
}

// QueryOverlapMask returns all bodies and tiles matching mask that overlap shape in deterministic order.
func (w *World) QueryOverlapMask(shape Shape, mask QueryMask) []OverlapHit {
	return w.QueryOverlapLayer(shape, mask, LayerAll)
}

// QueryOverlapLayer returns all bodies and tiles matching mask and layerMask that overlap shape in deterministic order.
// A zero layerMask defaults to LayerAll; bodies match when their effective Layer shares at least one bit with layerMask.
func (w *World) QueryOverlapLayer(shape Shape, mask QueryMask, layerMask LayerMask) []OverlapHit {
	return w.QueryOverlapWith(shape, QueryOptions{QueryMask: mask, LayerMask: layerMask})
}

// QueryOverlapWith returns all bodies and tiles matching opts that overlap shape in deterministic order:
// matching bodies in World.Bodies order followed by matching tiles from Tiles and TileLayers in row-major order.
func (w *World) QueryOverlapWith(shape Shape, opts QueryOptions) []OverlapHit {
	if w == nil || shape.Empty() {
		return nil
	}
	mask := opts.QueryMask
	if mask == 0 {
		mask = QueryAll
	}
	layerMask := effectiveLayer(opts.LayerMask)
	var hits []OverlapHit

	if mask&QueryBodies != 0 {
		for _, b := range w.Bodies {
			if bodyExcludedWith(b, opts.IgnoreBody, opts.ExcludeBodies) || b.Shape.Empty() {
				continue
			}
			if b.Shape.Kind == ShapeCompound && b.Shape.Compound != nil {
				var best Contact
				for i := range b.Shape.Compound.Children {
					ch := b.Shape.Compound.Children[i]
					if ch.Shape.Empty() || (childEffectiveLayer(ch.Layer, b.Layer)&layerMask) == 0 {
						continue
					}
					if c := TestShapes(shape, ch.LocalShape()); c.Hit && (!best.Hit || c.Depth > best.Depth) {
						best = c
					}
				}
				if best.Hit {
					hits = append(hits, OverlapHit{Body: b, Contact: best})
				}
				continue
			}
			if (b.layer() & layerMask) == 0 {
				continue
			}
			if c := TestShapes(shape, b.Shape); c.Hit {
				hits = append(hits, OverlapHit{Body: b, Contact: c})
			}
		}
	}

	if tileGridMatchesLayer(w.Tiles, w.TileLayer, layerMask) {
		hits = appendTileOverlapsFiltered(hits, w.Tiles, layerMask, shape, mask)
	}
	for _, g := range w.TileLayers {
		if !tileGridMatchesLayer(g, 0, layerMask) {
			continue
		}
		hits = appendTileOverlapsFiltered(hits, g, layerMask, shape, mask)
	}
	return hits
}

// appendTileOverlaps appends to hits the tiles of grid matching mask that overlap shape, in row-major order.
func appendTileOverlaps(hits []OverlapHit, grid TileGrid, shape Shape, mask QueryMask) []OverlapHit {
	return appendTileOverlapsFiltered(hits, grid, LayerAll, shape, mask)
}

func appendTileOverlapsFiltered(hits []OverlapHit, grid TileGrid, layerMask LayerMask, shape Shape, mask QueryMask) []OverlapHit {
	if grid == nil || mask&(QueryTiles|QueryOneWay) == 0 {
		return hits
	}
	tileW, tileH := grid.TileSize()
	cols, rows := grid.GridSize()
	if !(tileW > 0 && tileH > 0 && cols > 0 && rows > 0) {
		return hits
	}
	cellLayers, _ := grid.(TileGridCellLayers)
	bounds := shape.Bounds()
	tw, th := float64(tileW), float64(tileH)
	ox, oy := tileGridOrigin(grid)
	ox32, oy32 := float32(ox), float32(oy)
	minCol := max(0, int(math.Floor((float64(bounds.X)-ox)/tw)))
	maxCol := min(cols-1, int(math.Ceil((float64(bounds.X)-ox+float64(bounds.W))/tw))-1)
	minRow := max(0, int(math.Floor((float64(bounds.Y)-oy)/th)))
	maxRow := min(rows-1, int(math.Ceil((float64(bounds.Y)-oy+float64(bounds.H))/th))-1)

	for row := minRow; row <= maxRow; row++ {
		for col := minCol; col <= maxCol; col++ {
			if !tileCellLayerOK(cellLayers, col, row, layerMask) {
				continue
			}
			flags := grid.TileFlagsAt(col, row)
			if !tileMatchesOverlap(flags, mask) {
				continue
			}
			tileBox := Box{
				X: ox32 + float32(float32(col)*tileW),
				Y: oy32 + float32(float32(row)*tileH),
				W: tileW,
				H: tileH,
			}
			if c := TestShapes(shape, BoxShape(tileBox)); c.Hit {
				hits = append(hits, OverlapHit{
					Tile:      true,
					Col:       col,
					Row:       row,
					TileFlags: flags,
					Contact:   c,
				})
			}
		}
	}
	return hits
}

// QueryPoint returns all bodies in World.Bodies whose shape contains (x, y), in World.Bodies order.
func (w *World) QueryPoint(x, y float32) []*Body {
	return w.QueryPointLayer(x, y, LayerAll)
}

// QueryPointLayer returns all bodies in World.Bodies matching layerMask whose shape contains (x, y), in World.Bodies order.
func (w *World) QueryPointLayer(x, y float32, layerMask LayerMask) []*Body {
	return w.QueryPointWith(x, y, QueryOptions{LayerMask: layerMask})
}

// QueryPointWith returns all bodies in World.Bodies matching opts whose shape contains (x, y), in World.Bodies order.
func (w *World) QueryPointWith(x, y float32, opts QueryOptions) []*Body {
	if w == nil || !isFinite32(x) || !isFinite32(y) {
		return nil
	}
	mask := opts.QueryMask
	if mask == 0 {
		mask = QueryAll
	}
	if mask&QueryBodies == 0 {
		return nil
	}
	layerMask := effectiveLayer(opts.LayerMask)
	var hits []*Body
	for _, b := range w.Bodies {
		if bodyExcludedWith(b, opts.IgnoreBody, opts.ExcludeBodies) || b.Shape.Empty() {
			continue
		}
		if b.Shape.Kind == ShapeCompound && b.Shape.Compound != nil {
			for i := range b.Shape.Compound.Children {
				ch := b.Shape.Compound.Children[i]
				if (childEffectiveLayer(ch.Layer, b.Layer)&layerMask) != 0 && ch.LocalShape().Contains(x, y) {
					hits = append(hits, b)
					break
				}
			}
			continue
		}
		if (b.layer()&layerMask) != 0 && b.Shape.Contains(x, y) {
			hits = append(hits, b)
		}
	}
	return hits
}

// Raycast casts a segment from from to to against targets selected by mask and returns every hit
// sorted by ascending distance T in [0, 1]. Equal distances keep bodies (in World.Bodies order)
// before tiles (in traversal order).
func (w *World) Raycast(from, to core.Point, mask QueryMask) []RaycastHit {
	return w.RaycastLayer(from, to, mask, LayerAll)
}

// RaycastLayer casts a segment from from to to against targets selected by mask and layerMask
// and returns every hit sorted by ascending distance T in [0, 1].
func (w *World) RaycastLayer(from, to core.Point, mask QueryMask, layerMask LayerMask) []RaycastHit {
	return w.RaycastWith(from, to, RaycastOptions{
		QueryMask:     mask,
		LayerMask:     layerMask,
		HitFromInside: true,
	})
}

// RaycastWith casts a segment from from to to against targets matching opts and returns every hit
// sorted by ascending distance T in [0, 1]. Equal distances keep bodies (in World.Bodies order)
// before tiles (from Tiles then TileLayers). A zero opts.QueryMask defaults to QueryAll, a zero
// opts.LayerMask defaults to LayerAll, and opts.HitFromInside defaults to false.
func (w *World) RaycastWith(from, to core.Point, opts RaycastOptions) []RaycastHit {
	if w == nil || !segmentFinite(from, to) {
		return nil
	}
	mask := opts.QueryMask
	if mask == 0 {
		mask = QueryAll
	}
	layerMask := effectiveLayer(opts.LayerMask)
	fx, fy := float64(from.X), float64(from.Y)
	dx, dy := float64(to.X)-fx, float64(to.Y)-fy

	var hits []RaycastHit
	if mask&QueryBodies != 0 {
		for _, b := range w.Bodies {
			if bodyExcludedWith(b, opts.IgnoreBody, opts.ExcludeBodies) || b.Shape.Empty() {
				continue
			}
			if h, ok := raycastBodyFilteredOpt(fx, fy, dx, dy, b, layerMask, opts.HitFromInside); ok {
				h.Body = b
				hits = append(hits, h)
			}
		}
	}

	if mask&(QueryTiles|QueryOneWay) != 0 {
		if tileGridMatchesLayer(w.Tiles, w.TileLayer, layerMask) {
			tileHits := raycastTilesOpt(fx, fy, dx, dy, w.Tiles, layerMask, mask, 1.0, false, opts.HitFromInside)
			hits = append(hits, tileHits...)
		}
		for _, g := range w.TileLayers {
			if !tileGridMatchesLayer(g, 0, layerMask) {
				continue
			}
			tileHits := raycastTilesOpt(fx, fy, dx, dy, g, layerMask, mask, 1.0, false, opts.HitFromInside)
			hits = append(hits, tileHits...)
		}
	}

	slices.SortStableFunc(hits, func(a, b RaycastHit) int {
		return cmp.Compare(a.T, b.T)
	})
	return hits
}

// RaycastFirst returns the closest hit along the segment from from to to matching mask.
func (w *World) RaycastFirst(from, to core.Point, mask QueryMask) (RaycastHit, bool) {
	return w.RaycastFirstLayer(from, to, mask, LayerAll)
}

// RaycastFirstLayer returns the closest hit along the segment from from to to matching mask and layerMask.
func (w *World) RaycastFirstLayer(from, to core.Point, mask QueryMask, layerMask LayerMask) (RaycastHit, bool) {
	return w.RaycastFirstWith(from, to, RaycastOptions{
		QueryMask:     mask,
		LayerMask:     layerMask,
		HitFromInside: true,
	})
}

// RaycastFirstWith returns the closest hit along the segment from from to to matching opts.
// A zero opts.QueryMask defaults to QueryAll, a zero opts.LayerMask defaults to LayerAll,
// and opts.HitFromInside defaults to false.
func (w *World) RaycastFirstWith(from, to core.Point, opts RaycastOptions) (RaycastHit, bool) {
	if w == nil || !segmentFinite(from, to) {
		return RaycastHit{}, false
	}
	mask := opts.QueryMask
	if mask == 0 {
		mask = QueryAll
	}
	layerMask := effectiveLayer(opts.LayerMask)
	fx, fy := float64(from.X), float64(from.Y)
	dx, dy := float64(to.X)-fx, float64(to.Y)-fy

	var best RaycastHit
	hasBest := false
	maxT := 1.0

	if mask&QueryBodies != 0 {
		for _, b := range w.Bodies {
			if bodyExcludedWith(b, opts.IgnoreBody, opts.ExcludeBodies) || b.Shape.Empty() {
				continue
			}
			if h, ok := raycastBodyFilteredOpt(fx, fy, dx, dy, b, layerMask, opts.HitFromInside); ok {
				if !hasBest || h.T < best.T {
					h.Body = b
					best = h
					hasBest = true
					maxT = float64(h.T)
				}
			}
		}
	}

	if mask&(QueryTiles|QueryOneWay) != 0 {
		checkGrid := func(g TileGrid) {
			tileHits := raycastTilesOpt(fx, fy, dx, dy, g, layerMask, mask, maxT, true, opts.HitFromInside)
			if len(tileHits) > 0 {
				h := tileHits[0]
				if !hasBest || h.T < best.T {
					best = h
					hasBest = true
					maxT = float64(h.T)
				}
			}
		}
		if tileGridMatchesLayer(w.Tiles, w.TileLayer, layerMask) {
			checkGrid(w.Tiles)
		}
		for _, g := range w.TileLayers {
			if !tileGridMatchesLayer(g, 0, layerMask) {
				continue
			}
			checkGrid(g)
		}
	}

	return best, hasBest
}

func tileMatchesOverlap(flags TileFlags, mask QueryMask) bool {
	return (flags&TileSolid != 0 && mask&QueryTiles != 0) ||
		(flags&TileOneWay != 0 && mask&QueryOneWay != 0)
}

func tileMatchesRay(flags TileFlags, mask QueryMask, ny float32) bool {
	if flags&TileSolid != 0 && mask&QueryTiles != 0 {
		return true
	}
	if flags&TileOneWay != 0 && mask&QueryOneWay != 0 && ny < 0 {
		return true
	}
	return false
}

func raycastBodyFilteredOpt(fx, fy, dx, dy float64, b *Body, layerMask LayerMask, hitFromInside bool) (RaycastHit, bool) {
	if b.Shape.Kind == ShapeCompound && b.Shape.Compound != nil {
		var best RaycastHit
		found := false
		for i := range b.Shape.Compound.Children {
			ch := b.Shape.Compound.Children[i]
			if ch.Shape.Empty() || (childEffectiveLayer(ch.Layer, b.Layer)&layerMask) == 0 {
				continue
			}
			if h, ok := raycastShapeOpt(fx, fy, dx, dy, ch.LocalShape(), hitFromInside); ok && (!found || h.T < best.T) {
				best, found = h, true
			}
		}
		return best, found
	}
	if (b.layer() & layerMask) == 0 {
		return RaycastHit{}, false
	}
	return raycastShapeOpt(fx, fy, dx, dy, b.Shape, hitFromInside)
}

func raycastShape(fx, fy, dx, dy float64, s Shape) (RaycastHit, bool) {
	return raycastShapeOpt(fx, fy, dx, dy, s, true)
}

func raycastShapeOpt(fx, fy, dx, dy float64, s Shape, hitFromInside bool) (RaycastHit, bool) {
	switch s.Kind {
	case ShapeBox:
		return raycastBoxOpt(fx, fy, dx, dy, s.Box, hitFromInside)
	case ShapeCircle:
		return raycastCircleOpt(fx, fy, dx, dy, s.Circle, hitFromInside)
	case ShapeChain:
		return raycastChain(fx, fy, dx, dy, s.Chain)
	case ShapeCompound:
		return raycastCompoundOpt(fx, fy, dx, dy, s.Compound, hitFromInside)
	default:
		h, ok := shapeHull(s)
		if !ok {
			return RaycastHit{}, false
		}
		return raycastHullOpt(fx, fy, dx, dy, &h, hitFromInside)
	}
}

func raycastBox(fx, fy, dx, dy float64, b Box) (RaycastHit, bool) {
	return raycastBoxOpt(fx, fy, dx, dy, b, true)
}

func raycastBoxOpt(fx, fy, dx, dy float64, b Box, hitFromInside bool) (RaycastHit, bool) {
	if b.Empty() {
		return RaycastHit{}, false
	}
	minX, maxX := float64(b.X), float64(b.X)+float64(b.W)
	minY, maxY := float64(b.Y), float64(b.Y)+float64(b.H)

	if dx == 0 && dy == 0 {
		if hitFromInside && fx >= minX && fx <= maxX && fy >= minY && fy <= maxY {
			return RaycastHit{
				T:     0,
				Point: core.Point{X: core.Points(fx), Y: core.Points(fy)},
			}, true
		}
		return RaycastHit{}, false
	}

	tNear := math.Inf(-1)
	tFar := math.Inf(1)
	var nx, ny float32

	if dx == 0 {
		if fx < minX || fx > maxX {
			return RaycastHit{}, false
		}
	} else {
		inv := 1.0 / dx
		t1 := (minX - fx) * inv
		t2 := (maxX - fx) * inv
		sign := float32(-1)
		if t1 > t2 {
			t1, t2 = t2, t1
			sign = 1
		}
		if t1 > tNear {
			tNear = t1
			nx, ny = sign, 0
		}
		if t2 < tFar {
			tFar = t2
		}
	}

	if dy == 0 {
		if fy < minY || fy > maxY {
			return RaycastHit{}, false
		}
	} else {
		inv := 1.0 / dy
		t1 := (minY - fy) * inv
		t2 := (maxY - fy) * inv
		sign := float32(-1)
		if t1 > t2 {
			t1, t2 = t2, t1
			sign = 1
		}
		if t1 > tNear {
			tNear = t1
			nx, ny = 0, sign
		}
		if t2 < tFar {
			tFar = t2
		}
	}

	if tNear > tFar || tFar < 0 || tNear > 1 {
		return RaycastHit{}, false
	}
	if tNear < 0 {
		// Ray started on an exit edge moving outward: zero interior intersection.
		if tFar == 0 || !hitFromInside {
			return RaycastHit{}, false
		}
		return RaycastHit{
			T:     0,
			Point: core.Point{X: core.Points(fx), Y: core.Points(fy)},
		}, true
	}
	if tNear == 0 && !hitFromInside {
		return RaycastHit{}, false
	}
	return RaycastHit{
		T:       float32(tNear),
		Point:   core.Point{X: core.Points(fx + float64(dx*tNear)), Y: core.Points(fy + float64(dy*tNear))},
		NormalX: nx,
		NormalY: ny,
	}, true
}

func raycastCircle(fx, fy, dx, dy float64, c Circle) (RaycastHit, bool) {
	return raycastCircleOpt(fx, fy, dx, dy, c, true)
}

func raycastCircleOpt(fx, fy, dx, dy float64, c Circle, hitFromInside bool) (RaycastHit, bool) {
	if c.Empty() {
		return RaycastHit{}, false
	}
	cx, cy, r := float64(c.X), float64(c.Y), float64(c.R)
	ox, oy := fx-cx, fy-cy
	rSq := float64(r * r)
	distSq := float64(ox*ox) + float64(oy*oy)

	if distSq < rSq {
		if !hitFromInside {
			return RaycastHit{}, false
		}
		return RaycastHit{
			T:     0,
			Point: core.Point{X: core.Points(fx), Y: core.Points(fy)},
		}, true
	}
	if distSq == rSq {
		if !hitFromInside {
			return RaycastHit{}, false
		}
		if (dx == 0 && dy == 0) || float64(ox*dx)+float64(oy*dy) < 0 {
			return RaycastHit{
				T:       0,
				Point:   core.Point{X: core.Points(fx), Y: core.Points(fy)},
				NormalX: float32(ox / r),
				NormalY: float32(oy / r),
			}, true
		}
		return RaycastHit{}, false
	}

	a := float64(dx*dx) + float64(dy*dy)
	if a == 0 {
		return RaycastHit{}, false
	}
	b := float64(ox*dx) + float64(oy*dy)
	if b >= 0 {
		return RaycastHit{}, false
	}
	cVal := distSq - rSq
	disc := float64(b*b) - float64(a*cVal)
	if disc < 0 {
		return RaycastHit{}, false
	}
	t := (-b - math.Sqrt(disc)) / a
	if t < 0 || t > 1 {
		return RaycastHit{}, false
	}
	px := fx + float64(dx*t)
	py := fy + float64(dy*t)
	nx, ny := px-cx, py-cy
	if l := detmath.Hypot(nx, ny); l > 0 {
		nx /= l
		ny /= l
	}
	return RaycastHit{
		T:       float32(t),
		Point:   core.Point{X: core.Points(px), Y: core.Points(py)},
		NormalX: float32(nx),
		NormalY: float32(ny),
	}, true
}

// raycastTiles traverses grid with 2D DDA along [0, maxT] and returns all matching tile hits (or only the first when stopAtFirst is true).
func raycastTiles(fx, fy, dx, dy float64, grid TileGrid, mask QueryMask, maxT float64, stopAtFirst bool) []RaycastHit {
	return raycastTilesOpt(fx, fy, dx, dy, grid, LayerAll, mask, maxT, stopAtFirst, true)
}

func raycastTilesOpt(fx, fy, dx, dy float64, grid TileGrid, layerMask LayerMask, mask QueryMask, maxT float64, stopAtFirst bool, hitFromInside bool) []RaycastHit {
	tileW, tileH := grid.TileSize()
	cols, rows := grid.GridSize()
	if tileW <= 0 || tileH <= 0 || cols <= 0 || rows <= 0 {
		return nil
	}
	cellLayers, _ := grid.(TileGridCellLayers)
	tw, th := float64(tileW), float64(tileH)
	ox, oy := tileGridOrigin(grid)
	fx -= ox
	fy -= oy
	gridW, gridH := float64(cols)*tw, float64(rows)*th

	// Clip the segment [0, maxT] to the grid bounds [0, gridW] x [0, gridH].
	tStart := 0.0
	tEnd := maxT
	var entryNX, entryNY float32

	if dx == 0 {
		if fx < 0 || fx > gridW {
			return nil
		}
	} else {
		inv := 1.0 / dx
		t1 := (0 - fx) * inv
		t2 := (float64(gridW) - fx) * inv
		sign := float32(-1)
		if t1 > t2 {
			t1, t2 = t2, t1
			sign = 1
		}
		if t1 > tStart {
			tStart = t1
			entryNX, entryNY = sign, 0
		}
		if t2 < tEnd {
			tEnd = t2
		}
	}

	if dy == 0 {
		if fy < 0 || fy > gridH {
			return nil
		}
	} else {
		inv := 1.0 / dy
		t1 := (0 - fy) * inv
		t2 := (float64(gridH) - fy) * inv
		sign := float32(-1)
		if t1 > t2 {
			t1, t2 = t2, t1
			sign = 1
		}
		if t1 > tStart {
			tStart = t1
			entryNX, entryNY = 0, sign
		}
		if t2 < tEnd {
			tEnd = t2
		}
	}

	if tStart > tEnd || tEnd < 0 || tStart > maxT {
		return nil
	}

	startX := min(max(fx+float64(dx*tStart), 0), gridW)
	startY := min(max(fy+float64(dy*tStart), 0), gridH)
	if tStart > 0 {
		if entryNX < 0 {
			startX = 0
		} else if entryNX > 0 {
			startX = gridW
		}
		if entryNY < 0 {
			startY = 0
		} else if entryNY > 0 {
			startY = gridH
		}
	}

	// Zero-length ray inside the grid.
	if dx == 0 && dy == 0 {
		if !hitFromInside {
			return nil
		}
		col := int(math.Floor(startX / tw))
		row := int(math.Floor(startY / th))
		if col == cols && startX == gridW {
			col = cols - 1
		}
		if row == rows && startY == gridH {
			row = rows - 1
		}
		if col < 0 || col >= cols || row < 0 || row >= rows {
			return nil
		}
		if !tileCellLayerOK(cellLayers, col, row, layerMask) {
			return nil
		}
		flags := grid.TileFlagsAt(col, row)
		if flags&TileSolid != 0 && mask&QueryTiles != 0 {
			return []RaycastHit{{
				T:         0,
				Point:     core.Point{X: core.Points(ox + startX), Y: core.Points(oy + startY)},
				Tile:      true,
				Col:       col,
				Row:       row,
				TileFlags: flags,
			}}
		}
		return nil
	}

	// Determine the first cell entered at tStart.
	col := int(math.Floor(startX / tw))
	if dx < 0 && float64(col)*tw == startX {
		col--
	}
	if col < 0 || col >= cols {
		return nil
	}
	row := int(math.Floor(startY / th))
	if dy < 0 && float64(row)*th == startY {
		row--
	}
	if row < 0 || row >= rows {
		return nil
	}

	// Determine the normal on the first cell if the ray starts on its entry boundary.
	nx, ny := entryNX, entryNY
	if tStart == 0 {
		if dx > 0 && float64(col)*tw == startX {
			nx, ny = -1, 0
		} else if dx < 0 && float64(col+1)*tw == startX {
			nx, ny = 1, 0
		}
		if dy > 0 && float64(row)*th == startY {
			nx, ny = 0, -1
		} else if dy < 0 && float64(row+1)*th == startY {
			nx, ny = 0, 1
		}
	}

	var hits []RaycastHit
	inStartingSolid := false
	if tileCellLayerOK(cellLayers, col, row, layerMask) {
		flags := grid.TileFlagsAt(col, row)
		if tileMatchesRay(flags, mask, ny) {
			if !hitFromInside && tStart == 0 {
				if flags&TileSolid != 0 && mask&QueryTiles != 0 {
					inStartingSolid = true
				}
			} else {
				hits = append(hits, RaycastHit{
					T:         float32(tStart),
					Point:     core.Point{X: core.Points(ox + startX), Y: core.Points(oy + startY)},
					NormalX:   nx,
					NormalY:   ny,
					Tile:      true,
					Col:       col,
					Row:       row,
					TileFlags: flags,
				})
				if stopAtFirst {
					return hits
				}
			}
		}
	}

	var stepX, stepY int
	var invDX, invDY float64
	tMaxX := math.Inf(1)
	tMaxY := math.Inf(1)

	if dx > 0 {
		stepX = 1
		invDX = 1.0 / dx
		tMaxX = (float64(float64(col+1)*tw) - fx) * invDX
	} else if dx < 0 {
		stepX = -1
		invDX = 1.0 / dx
		tMaxX = (float64(float64(col)*tw) - fx) * invDX
	}

	if dy > 0 {
		stepY = 1
		invDY = 1.0 / dy
		tMaxY = (float64(float64(row+1)*th) - fy) * invDY
	} else if dy < 0 {
		stepY = -1
		invDY = 1.0 / dy
		tMaxY = (float64(float64(row)*th) - fy) * invDY
	}

	tLimit := min(maxT, tEnd)
	for {
		var tHit float64
		var hnx, hny float32
		if tMaxX <= tMaxY {
			if tMaxX > tLimit {
				break
			}
			tHit = tMaxX
			col += stepX
			if col < 0 || col >= cols {
				break
			}
			if stepX > 0 {
				hnx = -1
				tMaxX = (float64(float64(col+1)*tw) - fx) * invDX
			} else {
				hnx = 1
				tMaxX = (float64(float64(col)*tw) - fx) * invDX
			}
		} else {
			if tMaxY > tLimit {
				break
			}
			tHit = tMaxY
			row += stepY
			if row < 0 || row >= rows {
				break
			}
			if stepY > 0 {
				hny = -1
				tMaxY = (float64(float64(row+1)*th) - fy) * invDY
			} else {
				hny = 1
				tMaxY = (float64(float64(row)*th) - fy) * invDY
			}
		}

		cellOK := tileCellLayerOK(cellLayers, col, row, layerMask)
		flags := TileFlags(0)
		if cellOK {
			flags = grid.TileFlagsAt(col, row)
		}
		if inStartingSolid {
			if cellOK && flags&TileSolid != 0 && mask&QueryTiles != 0 {
				continue
			}
			inStartingSolid = false
		}
		if cellOK && tileMatchesRay(flags, mask, hny) {
			hits = append(hits, RaycastHit{
				T:         float32(tHit),
				Point:     core.Point{X: core.Points(ox + fx + float64(dx*tHit)), Y: core.Points(oy + fy + float64(dy*tHit))},
				NormalX:   hnx,
				NormalY:   hny,
				Tile:      true,
				Col:       col,
				Row:       row,
				TileFlags: flags,
			})
			if stopAtFirst {
				return hits
			}
		}
	}

	return hits
}
