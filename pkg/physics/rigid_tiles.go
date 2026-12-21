package physics

import "math"

// DefaultTileFriction is the friction RigidWorld gives its Tiles when TileFriction is zero, the same as NewRigidBox gives a body.
const DefaultTileFriction = 0.4

const (
	// oneWayTileMargin is how far below the top of a one-way tile a body's lowest point may be, beyond the distance its velocity carries it down in a step, for the tile to catch it. A body deeper than that came from below or from the side and passes through.
	oneWayTileMargin = speculativeDistance
	// tileNormalTolerance is how far a contact normal may lean toward a tile face that a neighbouring solid tile covers and still count as leaving through the faces that are open.
	tileNormalTolerance = 1e-3
)

// Faces of a tile, numbered as the edges of boxHull.
const (
	tileFaceTop = iota
	tileFaceRight
	tileFaceBottom
	tileFaceLeft
)

// rigidTileGeom is the placement of a TileGrid in world space, or the zero value when there is no usable grid.
type rigidTileGeom struct {
	valid      bool
	cols, rows int
	tw, th     float64
	ox, oy     float64
}

// tileGeomOf returns the geometry of grid: valid when it has cells of positive finite size at a finite origin.
func tileGeomOf(grid TileGrid) rigidTileGeom {
	if grid == nil {
		return rigidTileGeom{}
	}
	tw, th := grid.TileSize()
	cols, rows := grid.GridSize()
	ox, oy := tileGridOrigin(grid)
	if !(tw > 0) || !(th > 0) || !isFinite32(tw) || !isFinite32(th) || cols <= 0 || rows <= 0 || math.IsNaN(ox) || math.IsInf(ox, 0) || math.IsNaN(oy) || math.IsInf(oy, 0) {
		return rigidTileGeom{}
	}
	return rigidTileGeom{valid: true, cols: cols, rows: rows, tw: float64(tw), th: float64(th), ox: ox, oy: oy}
}

// cell returns the sub that names tile (col, row) in contact manifolds and the contact cache.
func (g *rigidTileGeom) cell(col, row int) int { return row*g.cols + col }

// cellAt returns the column and row of the tile sub names.
func (g *rigidTileGeom) cellAt(sub int) (col, row int) { return sub % g.cols, sub / g.cols }

// cellBounds returns the world-space extents of tile (col, row). Neighbouring tiles share their edges exactly.
func (g *rigidTileGeom) cellBounds(col, row int) (minX, minY, maxX, maxY float64) {
	minX = g.ox + float64(float64(col)*g.tw)
	minY = g.oy + float64(float64(row)*g.th)
	maxX = g.ox + float64(float64(col+1)*g.tw)
	maxY = g.oy + float64(float64(row+1)*g.th)
	return minX, minY, maxX, maxY
}

// cellHull returns the hull of tile (col, row), wound as boxHull so its faces are numbered tileFaceTop to tileFaceLeft.
func (g *rigidTileGeom) cellHull(col, row int) hull {
	minX, minY, maxX, maxY := g.cellBounds(col, row)
	h := hull{count: 4}
	h.v[0], h.v[1], h.v[2], h.v[3] = vec2{minX, minY}, vec2{maxX, minY}, vec2{maxX, maxY}, vec2{minX, maxY}
	h.finish()
	return h
}

// cellRange returns the columns and rows of the tiles the box (minX, minY)-(maxX, maxY) meets, or false when it misses the grid.
func (g *rigidTileGeom) cellRange(minX, minY, maxX, maxY float64) (minCol, minRow, maxCol, maxRow int, ok bool) {
	clamp := func(v float64, n int) (int, bool) {
		if math.IsNaN(v) {
			return 0, false
		}
		return int(min(max(v, -1), float64(n))), true
	}
	c0, ok0 := clamp(math.Floor((minX-g.ox)/g.tw), g.cols)
	c1, ok1 := clamp(math.Floor((maxX-g.ox)/g.tw), g.cols)
	r0, ok2 := clamp(math.Floor((minY-g.oy)/g.th), g.rows)
	r1, ok3 := clamp(math.Floor((maxY-g.oy)/g.th), g.rows)
	if !ok0 || !ok1 || !ok2 || !ok3 {
		return 0, 0, 0, 0, false
	}
	minCol, maxCol = max(c0, 0), min(c1, g.cols-1)
	minRow, maxRow = max(r0, 0), min(r1, g.rows-1)
	return minCol, minRow, maxCol, maxRow, minCol <= maxCol && minRow <= maxRow
}

// tilesActive reports whether the current Step collides bodies with Tiles.
func (w *RigidWorld) tilesActive() bool { return w.tileGeom.valid && w.Tiles != nil }

// anyTilesActive reports whether the current Step collides bodies with Tiles or any entry of TileLayers.
func (w *RigidWorld) anyTilesActive() bool {
	if w.tilesActive() {
		return true
	}
	for i := range w.TileLayers {
		if w.TileLayers[i] != nil && i < len(w.tileLayerGeoms) && w.tileLayerGeoms[i].valid {
			return true
		}
	}
	return false
}

// isTileBody reports whether b is a static sentinel body standing for Tiles or an entry of TileLayers.
func (w *RigidWorld) isTileBody(b *RigidBody) bool {
	if b == nil {
		return false
	}
	if b == w.tileBody {
		return true
	}
	for _, tb := range w.tileLayerBodies {
		if b == tb {
			return true
		}
	}
	return false
}

// tileSlotFor returns the active TileGrid and cached geometry for sentinel body b, or ok=false when b is not an active tile sentinel.
func (w *RigidWorld) tileSlotFor(b *RigidBody) (TileGrid, *rigidTileGeom, bool) {
	if b == nil {
		return nil, nil, false
	}
	if b == w.tileBody {
		if w.tilesActive() {
			return w.Tiles, &w.tileGeom, true
		}
		return nil, nil, false
	}
	for i, tb := range w.tileLayerBodies {
		if b == tb {
			if i < len(w.TileLayers) && w.TileLayers[i] != nil && i < len(w.tileLayerGeoms) && w.tileLayerGeoms[i].valid {
				return w.TileLayers[i], &w.tileLayerGeoms[i], true
			}
			return nil, nil, false
		}
	}
	return nil, nil, false
}

// tileFlagsOn returns the flags of tile (col, row) on grid/g, or 0 outside the grid.
func tileFlagsOn(grid TileGrid, g *rigidTileGeom, col, row int) TileFlags {
	if grid == nil || col < 0 || row < 0 || col >= g.cols || row >= g.rows {
		return 0
	}
	return grid.TileFlagsAt(col, row)
}

// solidTileOn reports whether tile (col, row) is TileSolid for a body with (bodyLayer, bodyMask), so it covers the face of each neighbour it shares.
func solidTileOn(grid TileGrid, g *rigidTileGeom, cellLayers TileGridCellLayers, bodyLayer, bodyMask LayerMask, col, row int) bool {
	if col < 0 || row < 0 || col >= g.cols || row >= g.rows {
		return false
	}
	if cellLayers != nil {
		cl, cm := cellLayers.TileLayersAt(col, row)
		if !layersInteract(bodyLayer, bodyMask, cl, cm) {
			return false
		}
	}
	return grid.TileFlagsAt(col, row)&TileSolid != 0
}

// prepareTileSlot configures sentinel body tb and geometry slot geom for grid, invalidating cached contacts on tb when geom changes.
func (w *RigidWorld) prepareTileSlot(grid TileGrid, tb *RigidBody, geom *rigidTileGeom, fbLayer, fbMask LayerMask, friction, restitution float32) {
	tb.Static = true
	tb.Friction = friction
	if tb.Friction == 0 {
		tb.Friction = DefaultTileFriction
	}
	tb.Restitution = restitution
	if grid != nil {
		tb.Layer, tb.Mask = tileGridLayers(grid, fbLayer, fbMask)
	} else {
		tb.Layer, tb.Mask = fbLayer, fbMask
	}

	next := tileGeomOf(grid)
	if next == *geom {
		return
	}
	*geom = next
	kept := w.contacts[:0]
	for _, c := range w.contacts {
		if c.key.b == tb {
			c.key.a.wakeIfSleeping()
			continue
		}
		kept = append(kept, c)
	}
	clear(w.contacts[len(kept):])
	w.contacts = kept
}

// prepareTiles readies the sentinel bodies that stand for Tiles and TileLayers for this step. When a grid's geometry changed since the contact cache was built, its cache entries are dropped and sleeping bodies resting on it wake.
func (w *RigidWorld) prepareTiles() {
	if w.tileBody == nil {
		w.tileBody = &RigidBody{Static: true}
	}
	w.prepareTileSlot(w.Tiles, w.tileBody, &w.tileGeom, w.TileLayer, w.TileMask, w.TileFriction, w.TileRestitution)

	n := len(w.TileLayers)
	for len(w.tileLayerBodies) < n {
		w.tileLayerBodies = append(w.tileLayerBodies, &RigidBody{Static: true})
		w.tileLayerGeoms = append(w.tileLayerGeoms, rigidTileGeom{})
	}
	// If TileLayers shrank, drop contacts on removed slots and wake any sleepers.
	if len(w.tileLayerBodies) > n {
		for i := n; i < len(w.tileLayerBodies); i++ {
			w.prepareTileSlot(nil, w.tileLayerBodies[i], &w.tileLayerGeoms[i], 0, 0, w.TileFriction, w.TileRestitution)
		}
		w.tileLayerBodies = w.tileLayerBodies[:n]
		w.tileLayerGeoms = w.tileLayerGeoms[:n]
	}
	for i := range n {
		w.prepareTileSlot(w.TileLayers[i], w.tileLayerBodies[i], &w.tileLayerGeoms[i], 0, 0, w.TileFriction, w.TileRestitution)
	}
}

// tileContactChangedFor reports whether the tile that (tb, sub) names stopped being one a body can rest on or carries a non-zero conveyor surface velocity, which wakes a body sleeping on it.
func (w *RigidWorld) tileContactChangedFor(tb *RigidBody, sub int) bool {
	grid, g, ok := w.tileSlotFor(tb)
	if !ok {
		return true
	}
	col, row := g.cellAt(sub)
	if tileFlagsOn(grid, g, col, row)&(TileSolid|TileOneWay) == 0 {
		return true
	}
	if tileSurfaceHasVelocity(tileSurfaceAt(grid, col, row)) {
		return true
	}
	return false
}

// tileHullAtFor returns the hull of the tile (tb, sub) names.
func (w *RigidWorld) tileHullAtFor(tb *RigidBody, sub int) (hull, bool) {
	_, g, ok := w.tileSlotFor(tb)
	if !ok || sub < 0 {
		return hull{}, false
	}
	col, row := g.cellAt(sub)
	if row >= g.rows {
		return hull{}, false
	}
	h := g.cellHull(col, row)
	return h, h.finite()
}

// collidesWithTileSlot reports whether b is a body tile sentinel tb pushes this step: awake, dynamic, not a sensor, and in layers that interact with tb.
func collidesWithTileSlot(b, tb *RigidBody) bool {
	return b.awakeDynamic() && !b.Sensor && !b.Shape.Empty() && bodiesMayCollide(b, tb)
}

// detectTileContacts appends to manifolds the contacts of every awake dynamic body with Tiles and TileLayers, prepared for solving, in body order and, for each body, in grid then row-major tile order.
func (w *RigidWorld) detectTileContacts(manifolds []rigidManifold, h, subH float64) []rigidManifold {
	if !w.anyTilesActive() {
		return manifolds
	}
	// A one-way tile keeps holding a body it held on the last step, however deep the body has sunk.
	indexed := false
	held := func(key rigidPairKey) bool {
		if !indexed {
			w.indexContacts()
			indexed = true
		}
		_, ok := w.scratch.contactIndex[key]
		return ok
	}
	gy := float64(w.GravityY)
	detectSlot := func(b *RigidBody, grid TileGrid, tb *RigidBody, g *rigidTileGeom, fall float64) {
		if !collidesWithTileSlot(b, tb) {
			return
		}
		first := len(manifolds)
		manifolds = w.collideTilesOn(grid, tb, g, b, manifolds, func(childIdx, sub int, depth float64) bool {
			return held(rigidPairKey{a: b, b: tb, sub: sub, childA: childIdx}) || depth <= fall+oneWayTileMargin
		})
		for k := first; k < len(manifolds); k++ {
			prepareManifold(&manifolds[k], h, subH)
		}
	}
	for _, b := range w.Bodies {
		if !b.awakeDynamic() || b.Sensor || b.Shape.Empty() {
			continue
		}
		vyEst := float64(b.VY) + float64(float64(gy*float64(b.EffectiveGravityScale()))*h)
		fall := max(0, float64(vyEst*h))
		if w.tilesActive() {
			detectSlot(b, w.Tiles, w.tileBody, &w.tileGeom, fall)
		}
		for i := range w.TileLayers {
			if w.TileLayers[i] != nil && i < len(w.tileLayerGeoms) && w.tileLayerGeoms[i].valid {
				detectSlot(b, w.TileLayers[i], w.tileLayerBodies[i], &w.tileLayerGeoms[i], fall)
			}
		}
	}
	return manifolds
}

// indexContacts fills the scratch index of the contact cache by key. The index is only looked up, never iterated.
func (w *RigidWorld) indexContacts() {
	index := w.scratch.contactIndex
	if index == nil {
		index = make(map[rigidPairKey]int, len(w.contacts))
		w.scratch.contactIndex = index
	}
	clear(index)
	for i := range w.contacts {
		index[w.contacts[i].key] = i
	}
}

// collideTilesOn appends to out the contact manifolds of body b with the tiles of grid it overlaps, in row-major order, with normals pointing from b toward the tile and each tile's cell as sub. Each manifold leaves the tile through a face no solid neighbour covers (tileFaceOn), and a point a manifold earlier in the row-major order already reports with the same normal, such as the corner two floor tiles share, is dropped. A one-way tile only pushes up, and only when oneWay accepts its cell and the depth of its deepest point.
func (w *RigidWorld) collideTilesOn(grid TileGrid, tb *RigidBody, g *rigidTileGeom, b *RigidBody, out []rigidManifold, oneWay func(childIdx, sub int, depth float64) bool) []rigidManifold {
	if b.Shape.Kind == ShapeCompound {
		children, px, py, ang, ok := b.rigidCompoundChildren()
		if !ok {
			return out
		}
		for ia := range children {
			ca := children[ia]
			if ca.Sensor || ca.Shape.Empty() {
				continue
			}
			la := childEffectiveLayer(ca.Layer, b.Layer)
			ma := childEffectiveMask(ca.Mask, b.Mask)
			if !layersInteract(la, ma, tb.Layer, tb.Mask) {
				continue
			}
			bh, valid := childHullAt(ca, px, py, ang)
			if !valid || !bh.hasArea() {
				continue
			}
			first := len(out)
			out = w.collideHullTilesOn(grid, tb, g, b, ia, la, ma, &bh, out, oneWay)
			if ca.HasFriction || ca.HasRestitution {
				for k := first; k < len(out); k++ {
					if ca.HasFriction && isFinite32(ca.Friction) {
						out[k].hasFrictionA = true
						out[k].frictionA = max(0, float64(ca.Friction))
					}
					if ca.HasRestitution && isFinite32(ca.Restitution) {
						out[k].hasRestitutionA = true
						out[k].restitutionA = max(0, float64(ca.Restitution))
					}
				}
			}
		}
		return out
	}
	bh, ok := b.rigidHull()
	if !ok || !bh.finite() || !bh.hasArea() {
		return out
	}
	return w.collideHullTilesOn(grid, tb, g, b, 0, b.Layer, b.Mask, &bh, out, oneWay)
}

func (w *RigidWorld) collideHullTilesOn(grid TileGrid, tb *RigidBody, g *rigidTileGeom, b *RigidBody, childIdx int, bodyLayer, bodyMask LayerMask, bh *hull, out []rigidManifold, oneWay func(childIdx, sub int, depth float64) bool) []rigidManifold {
	minX, minY, maxX, maxY := bh.bounds()
	minCol, minRow, maxCol, maxRow, ok := g.cellRange(minX, minY, maxX, maxY)
	if !ok {
		return out
	}
	cellLayers, hasCellLayers := grid.(TileGridCellLayers)
	surfaceGrid, hasSurface := grid.(TileGridSurface)
	first := len(out)
	kept := w.scratch.tileManifolds[:0]
	for row := minRow; row <= maxRow; row++ {
		for col := minCol; col <= maxCol; col++ {
			if hasCellLayers {
				cl, cm := cellLayers.TileLayersAt(col, row)
				if !layersInteract(bodyLayer, bodyMask, cl, cm) {
					continue
				}
			}
			flags := grid.TileFlagsAt(col, row)
			solid := flags&TileSolid != 0
			if !solid && flags&TileOneWay == 0 {
				continue
			}
			th := g.cellHull(col, row)
			m := collideHullsWithin(&th, bh, speculativeDistance)
			if m.count == 0 {
				continue
			}
			if m, ok = tileFaceOn(grid, g, cellLayers, bodyLayer, bodyMask, m, col, row, !solid, &th, bh); !ok {
				continue
			}
			sub := g.cell(col, row)
			if !solid && !oneWay(childIdx, sub, m.maxDepth()) {
				continue
			}
			if m = withoutReportedPoints(m, kept); m.count == 0 {
				continue
			}
			kept = append(kept, m)
			m.nx, m.ny = -m.nx, -m.ny
			m.sub = sub
			cur := rigidManifoldFrom(m, b, tb)
			cur.childA = childIdx
			if hasSurface {
				surf := surfaceGrid.TileSurfaceAt(col, row)
				cur.tileSurf = surf
				if surf.HasFriction && isFinite32(surf.Friction) {
					cur.hasTileFriction = true
					cur.tileFriction = max(0, float64(surf.Friction))
				}
				if surf.HasRestitution && isFinite32(surf.Restitution) {
					cur.hasTileRestitution = true
					cur.tileRestitution = min(1, max(0, float64(surf.Restitution)))
				}
				if tileSurfaceHasVelocity(surf) {
					cur.hasSurfaceVel = true
					cx := g.ox + float64((float64(col)+0.5)*g.tw)
					cy := g.oy + float64((float64(row)+0.5)*g.th)
					for k := range cur.count {
						cp := &cur.points[k]
						cp.surfVX, cp.surfVY = tileSurfaceVelocityAt(surf, cp.px, cp.py, cx, cy)
					}
				}
			}
			if merged := mergeCoplanarTileManifold(g, out[first:], &cur, col, row); merged {
				// Keep a zero-point sentinel so storeContacts still records this tile cell and wakes a sleeping body if the tile is later removed.
				out = append(out, rigidManifold{a: b, b: tb, sub: sub, childA: childIdx, nx: cur.nx, ny: cur.ny})
				continue
			}
			out = append(out, cur)
		}
	}
	w.scratch.tileManifolds = kept
	return out
}

// mergeCoplanarTileManifold merges cur into an earlier tile manifold in prev when both belong to the same flat axis-aligned tile surface (same row for horizontal faces, same col for vertical faces, same normal) and share identical tile surface properties. Keeping the two extreme points along the flat surface lets the 2x2 block solver resolve a body spanning a tile seam symmetrically without interior seam artifacts.
func mergeCoplanarTileManifold(g *rigidTileGeom, prev []rigidManifold, cur *rigidManifold, col, row int) bool {
	if cur.tileSurf.AngularVelocity != 0 {
		return false
	}
	horiz := math.Abs(cur.ny) >= 1-tileNormalTolerance
	vert := math.Abs(cur.nx) >= 1-tileNormalTolerance
	if !horiz && !vert {
		return false
	}
	for i := range prev {
		dst := &prev[i]
		if dst.count == 0 || dst.childA != cur.childA {
			continue
		}
		if dst.tileSurf != cur.tileSurf {
			continue
		}
		if float64(dst.nx*cur.nx)+float64(dst.ny*cur.ny) < 1-tileNormalTolerance {
			continue
		}
		dCol, dRow := g.cellAt(dst.sub)
		if horiz && dRow != row {
			continue
		}
		if vert && dCol != col {
			continue
		}
		var pts [4]rigidContactPoint
		var proj [4]float64
		nPts := 0
		tx, ty := -dst.ny, dst.nx
		for k := range dst.count {
			pts[nPts] = dst.points[k]
			proj[nPts] = float64(pts[nPts].px*tx) + float64(pts[nPts].py*ty)
			nPts++
		}
		for k := range cur.count {
			pts[nPts] = cur.points[k]
			proj[nPts] = float64(pts[nPts].px*tx) + float64(pts[nPts].py*ty)
			nPts++
		}
		minI, maxI, deepI := 0, 0, 0
		for k := 1; k < nPts; k++ {
			if proj[k] < proj[minI] {
				minI = k
			}
			if proj[k] > proj[maxI] {
				maxI = k
			}
			if pts[k].depth > pts[deepI].depth {
				deepI = k
			}
		}
		if pts[deepI].depth > max(pts[minI].depth, pts[maxI].depth)+1e-4 {
			other := minI
			if math.Abs(proj[maxI]-proj[deepI]) > math.Abs(proj[minI]-proj[deepI]) {
				other = maxI
			}
			dst.points[0] = pts[deepI]
			if other != deepI && math.Abs(proj[other]-proj[deepI]) > 1e-4 {
				dst.points[1] = pts[other]
				dst.count = 2
			} else {
				dst.count = 1
			}
		} else if proj[maxI]-proj[minI] > 1e-4 {
			dst.points[0] = pts[minI]
			dst.points[1] = pts[maxI]
			dst.count = 2
		} else {
			dst.points[0] = pts[deepI]
			dst.count = 1
		}
		return true
	}
	return false
}

// tileFaceOn returns manifold m of tile (col, row), with hull th, against body hull bh, normal from the tile toward the body, so that its normal leaves the tile through a face that is open: not covered by a solid neighbour, and for a one-way tile only its top. A manifold whose normal leans into a covered face is clipped again against the open face nearest its normal, as a chain does at a flat vertex, so a body sliding over a seam is pushed out of the floor's surface instead of back along it; with no open face facing the body the tile has no contact, and the neighbour that owns the surface reports it.
func tileFaceOn(grid TileGrid, g *rigidTileGeom, cellLayers TileGridCellLayers, bodyLayer, bodyMask LayerMask, m hullManifold, col, row int, oneWay bool, th, bh *hull) (hullManifold, bool) {
	var open [4]bool
	open[tileFaceTop] = !solidTileOn(grid, g, cellLayers, bodyLayer, bodyMask, col, row-1)
	if !oneWay {
		open[tileFaceRight] = !solidTileOn(grid, g, cellLayers, bodyLayer, bodyMask, col+1, row)
		open[tileFaceBottom] = !solidTileOn(grid, g, cellLayers, bodyLayer, bodyMask, col, row+1)
		open[tileFaceLeft] = !solidTileOn(grid, g, cellLayers, bodyLayer, bodyMask, col-1, row)
	}
	nx, ny := m.nx, m.ny
	allowed := (ny >= -tileNormalTolerance || open[tileFaceTop]) &&
		(nx <= tileNormalTolerance || open[tileFaceRight]) &&
		(ny <= tileNormalTolerance || open[tileFaceBottom]) &&
		(nx >= -tileNormalTolerance || open[tileFaceLeft])
	if oneWay {
		allowed = open[tileFaceTop] && ny < 0 && math.Abs(nx) <= tileNormalTolerance
	}
	if allowed {
		return m, true
	}
	best, bestDot := -1, 0.0
	for f, isOpen := range open {
		if !isOpen {
			continue
		}
		if d := float64(th.n[f].x*nx) + float64(th.n[f].y*ny); d > bestDot {
			best, bestDot = f, d
		}
	}
	if best < 0 {
		return hullManifold{}, false
	}
	forced := clipHulls(th, best, bh, false, speculativeDistance)
	return forced, forced.count > 0
}

// appendTilePieces appends to dst the tiles of Tiles and TileLayers a sweep of b (or one compound child of b) inside the box (minX, minY)-(maxX, maxY) may hit: every solid tile with an open face, and every one-way tile whose top the swept shape starts above, moving down by dy. bodyLayer and bodyMask are the effective layer/mask of the swept shape, and startBottom is its lowest Y coordinate at the start of the step.
func (w *RigidWorld) appendTilePieces(b *RigidBody, bodyLayer, bodyMask LayerMask, startBottom, dy, minX, minY, maxX, maxY float64, dst []ccdCandidate) []ccdCandidate {
	appendSlot := func(grid TileGrid, tb *RigidBody, g *rigidTileGeom) {
		if grid == nil || !g.valid || !layersInteract(bodyLayer, bodyMask, tb.Layer, tb.Mask) || w.isPreSolveDisabled(b, tb) {
			return
		}
		minCol, minRow, maxCol, maxRow, ok := g.cellRange(minX, minY, maxX, maxY)
		if !ok {
			return
		}
		cellLayers, hasCellLayers := grid.(TileGridCellLayers)
		for row := minRow; row <= maxRow; row++ {
			for col := minCol; col <= maxCol; col++ {
				if hasCellLayers {
					cl, cm := cellLayers.TileLayersAt(col, row)
					if !layersInteract(bodyLayer, bodyMask, cl, cm) {
						continue
					}
				}
				flags := grid.TileFlagsAt(col, row)
				switch {
				case flags&TileSolid != 0:
					// A tile whose every face a neighbour covers can only be reached through a neighbour.
					if solidTileOn(grid, g, cellLayers, bodyLayer, bodyMask, col, row-1) &&
						solidTileOn(grid, g, cellLayers, bodyLayer, bodyMask, col+1, row) &&
						solidTileOn(grid, g, cellLayers, bodyLayer, bodyMask, col, row+1) &&
						solidTileOn(grid, g, cellLayers, bodyLayer, bodyMask, col-1, row) {
						continue
					}
				case flags&TileOneWay != 0:
					_, top, _, _ := g.cellBounds(col, row)
					if !(dy > 0) || startBottom > top+oneWayTileMargin {
						continue
					}
				default:
					continue
				}
				if h := g.cellHull(col, row); h.finite() {
					var cl, cm LayerMask
					if hasCellLayers {
						cl, cm = cellLayers.TileLayersAt(col, row)
					} else {
						cl, cm = tb.Layer, tb.Mask
					}
					dst = append(dst, ccdCandidate{st: tb, sub: g.cell(col, row), h: h, layer: effectiveLayer(cl), mask: effectiveLayer(cm)})
				}
			}
		}
	}
	if w.tilesActive() {
		appendSlot(w.Tiles, w.tileBody, &w.tileGeom)
	}
	for i := range w.TileLayers {
		if w.TileLayers[i] != nil && i < len(w.tileLayerGeoms) && w.tileLayerGeoms[i].valid {
			appendSlot(w.TileLayers[i], w.tileLayerBodies[i], &w.tileLayerGeoms[i])
		}
	}
	return dst
}
