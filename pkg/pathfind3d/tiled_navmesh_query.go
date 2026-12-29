package pathfind3d

import (
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// TiledNavMoveResult describes the outcome of sliding a 3D position across a TiledNavMesh surface.
type TiledNavMoveResult struct {
	// Point is the final 3D position clamped onto the mesh surface.
	Point math3d.Vec3
	// Poly is the reference of the final polygon containing Point, or zero if start lies outside the allowed mesh.
	Poly NavPolyRef
	// Visited is the ordered sequence of polygon references traversed from start to Point.
	Visited []NavPolyRef
	// HitBoundary is true if movement was constrained by a mesh boundary edge or disallowed polygon.
	HitBoundary bool
}

type tiledClippedPoly3D struct {
	loc       polyLoc3D
	vertStart int
	vertCount int
	area      float64
}

type tiledPolyProbeSlot struct {
	loc   polyLoc3D
	epoch uint32
}

// TiledNavMeshQuery holds reusable scratch buffers for zero-allocation 3D pathfinding
// and spatial queries over a TiledNavMesh.
//
// Create one TiledNavMeshQuery per worker or system with NewTiledNavMeshQuery(mesh) when
// running repeated queries or querying a shared read-only TiledNavMesh from separate goroutines.
// A TiledNavMeshQuery is not safe for concurrent use by multiple goroutines.
type TiledNavMeshQuery struct {
	mesh *TiledNavMesh

	search tiledSearchScratch3D

	startLocs     []polyLoc3D
	goalLocs      []polyLoc3D
	shortcuts     []navShortcut3D
	chain         []tiledLink3D
	corridor      []NavPolyRef
	polyPtrs      []*NavPoly
	portalLeft    []math3d.Vec3
	portalRight   []math3d.Vec3
	corners       []funnelCorner
	segPath       []math3d.Vec3
	tightBuf      []math3d.Vec3
	simpBuf       []math3d.Vec3
	pathLinks     []TiledNavPathLink
	coordsBuf     []world3d.ChunkCoord
	extraTilesBuf []world3d.ChunkCoord
	tilesBuf      []NavTileVersion
	pathOutBuf    []math3d.Vec3

	rayStarts      []polyLoc3D
	rayVisited     []polyLoc3D
	rayBridgeQueue []polyLoc3D
	rayBridgeSeen  []polyLoc3D

	tileOrder    []*navTileSlot3D
	bfsQueue     []polyLoc3D
	bfsProbe     []tiledPolyProbeSlot
	bfsProbeMask uint64
	bfsEpoch     uint32
	clippedPolys []tiledClippedPoly3D
	clippedVerts []vec3d
}

// NewTiledNavMeshQuery creates a reusable 3D query instance bound to mesh.
func NewTiledNavMeshQuery(mesh *TiledNavMesh) *TiledNavMeshQuery {
	return &TiledNavMeshQuery{
		mesh: mesh,
		search: tiledSearchScratch3D{
			nodes:     make([]visitedLink3D, 0, 128),
			heapPos:   make([]int, 0, 128),
			linkToIdx: make(map[uint64]int, 128),
			open:      make([]tiledAStarNode3D, 0, 128),
		},
	}
}

// Mesh returns the TiledNavMesh currently bound to q.
func (q *TiledNavMeshQuery) Mesh() *TiledNavMesh {
	if q == nil {
		return nil
	}
	return q.mesh
}

// SetMesh rebinds q to mesh while keeping its allocated scratch capacity for reuse.
func (q *TiledNavMeshQuery) SetMesh(mesh *TiledNavMesh) {
	if q == nil {
		return
	}
	q.mesh = mesh
}

func (q *TiledNavMeshQuery) ensureSearchInit() {
	if q.search.linkToIdx == nil {
		q.search.linkToIdx = make(map[uint64]int, 128)
	}
}

func hashPolyLoc3D(l polyLoc3D) uint64 {
	h := (uint64(uint32(l.slot)) << 32) | uint64(uint32(l.poly))
	h ^= h >> 30
	h *= 0xbf58476d1ce4e5b9
	h ^= h >> 27
	h *= 0x94d049bb133111eb
	h ^= h >> 31
	return h
}

func (q *TiledNavMeshQuery) resetBFSProbe(minSlots int) {
	need := 64
	for need < minSlots*2 {
		need <<= 1
	}
	if len(q.bfsProbe) < need {
		q.bfsProbe = make([]tiledPolyProbeSlot, need)
		q.bfsProbeMask = uint64(need - 1)
		q.bfsEpoch = 1
		return
	}
	q.bfsEpoch++
	if q.bfsEpoch == 0 {
		for i := range q.bfsProbe {
			q.bfsProbe[i].epoch = 0
		}
		q.bfsEpoch = 1
	}
}

func (q *TiledNavMeshQuery) bfsProbeHasOrAdd(loc polyLoc3D) bool {
	if len(q.bfsProbe) == 0 {
		q.resetBFSProbe(64)
	}
	mask := q.bfsProbeMask
	epoch := q.bfsEpoch
	idx := hashPolyLoc3D(loc) & mask
	for {
		s := &q.bfsProbe[idx]
		if s.epoch != epoch {
			s.loc = loc
			s.epoch = epoch
			return false
		}
		if s.loc == loc {
			return true
		}
		idx = (idx + 1) & mask
	}
}

func (q *TiledNavMeshQuery) growBFSProbe(existing []polyLoc3D) {
	need := max(len(q.bfsProbe)*2, 128)
	q.bfsProbe = make([]tiledPolyProbeSlot, need)
	q.bfsProbeMask = uint64(need - 1)
	q.bfsEpoch = 1
	for _, loc := range existing {
		q.bfsProbeHasOrAdd(loc)
	}
}

// --- Raycast & MoveAlongSurface across Tiles ---

func allowTiledPoly3D(p *NavPoly, filter NavFilter, maxAreaCost float64, samePlaneRef *NavPoly) bool {
	if !filter.Allows(p.Area, p.Flags) {
		return false
	}
	if samePlaneRef != nil && !samePlane(p, samePlaneRef) {
		return false
	}
	if maxAreaCost > 0 {
		c := filter.AreaCost(p.Area)
		if c <= 0 || math.IsNaN(c) || math.IsInf(c, 0) || c > maxAreaCost {
			return false
		}
	}
	return true
}

func (tm *TiledNavMesh) obstructingEdgeNormalTiled3D(slot *navTileSlot3D, polyIdx int32, sx, sz, dx, dz, ex, ez, tExit float64, fallback math3d.Vec3, filter NavFilter, maxAreaCost float64, samePlaneRef *NavPoly) math3d.Vec3 {
	poly := &slot.polys[polyIdx]
	dirLen := math.Hypot(dx, dz)
	if dirLen <= 1e-12 {
		return fallback
	}
	vs := poly.Vertices
	n := len(vs)
	minDenom := -1e-9 * dirLen
	lids := slot.polyLinks[polyIdx]
	for i := range n {
		a := vs[i]
		b := vs[(i+1)%n]
		edx := float64(b.X - a.X)
		edz := float64(b.Z - a.Z)
		eLen := math.Hypot(edx, edz)
		if eLen <= 1e-12 {
			continue
		}
		nx := edz / eLen
		nz := -edx / eLen
		denom := dx*nx + dz*nz
		if denom >= minDenom {
			continue
		}
		t := ((float64(a.X)-sx)*nx + (float64(a.Z)-sz)*nz) / denom
		if t < 0 {
			t = 0
		}
		if math.Abs(t-tExit) > 1e-6 {
			continue
		}
		openPortal := false
		for _, lid := range lids {
			tl := slot.links[lid]
			if tl.offMesh {
				continue
			}
			ns := tm.slots[tl.toSlot]
			if ns == nil {
				continue
			}
			np := &ns.polys[tl.toPoly]
			if !allowTiledPoly3D(np, filter, maxAreaCost, samePlaneRef) {
				continue
			}
			if pointOnSegmentXZ(ex, ez, tl.left, tl.right, sharedEdgeEps) &&
				pointOnSegmentXZ(float64(tl.left.X), float64(tl.left.Z), a, b, sharedEdgeEps) &&
				pointOnSegmentXZ(float64(tl.right.X), float64(tl.right.Z), a, b, sharedEdgeEps) {
				openPortal = true
				break
			}
		}
		if !openPortal {
			return polyInwardNormal3D(poly, i)
		}
	}
	return fallback
}

func (tm *TiledNavMesh) pickBestTiledRayStart(starts []polyLoc3D, start, target math3d.Vec3) polyLoc3D {
	curLoc := starts[0]
	sx, sz := float64(start.X), float64(start.Z)
	tx, tz := float64(target.X), float64(target.Z)
	dx, dz := tx-sx, tz-sz
	if len(starts) > 1 && dx*dx+dz*dz >= 1e-12 {
		bestT := -1.0
		for _, loc := range starts {
			poly := &tm.slots[loc.slot].polys[loc.poly]
			if poly.ContainsXZ(target.X, target.Z) {
				return loc
			}
			tExit, _, _, ok := polyRayExitXZ(poly, sx, sz, dx, dz)
			if ok && tExit > bestT {
				bestT = tExit
				curLoc = loc
			}
		}
	}
	return curLoc
}

func (tm *TiledNavMesh) raycastFromLocXZ(
	startLoc polyLoc3D,
	sx, sz, tx, tz float64,
	filter NavFilter,
	maxAreaCost float64,
	samePlaneRef *NavPoly,
	visitedRefs []NavPolyRef,
	recordRefs bool,
	extraTiles *[]world3d.ChunkCoord,
	q *TiledNavMeshQuery,
) (TiledNavRaycastHit, polyLoc3D, float64, float64, []NavPolyRef) {
	curLoc := startLoc
	curSlot := tm.slots[curLoc.slot]
	curRef := NavPolyRef{Tile: curSlot.coord, Poly: curLoc.poly, Salt: curSlot.salt}
	if recordRefs && (len(visitedRefs) == 0 || visitedRefs[len(visitedRefs)-1] != curRef) {
		visitedRefs = append(visitedRefs, curRef)
	}
	if extraTiles != nil {
		*extraTiles = append(*extraTiles, curSlot.coord)
	}
	dx, dz := tx-sx, tz-sz
	tfX, tfZ := float32(tx), float32(tz)
	if dx*dx+dz*dz < 1e-12 || curSlot.polys[curLoc.poly].ContainsXZ(tfX, tfZ) {
		pt := math3d.Vec3{X: tfX, Y: curSlot.polys[curLoc.poly].HeightAt(tfX, tfZ), Z: tfZ}
		return TiledNavRaycastHit{Point: pt, Poly: curRef, T: 1, Hit: false}, curLoc, tx, tz, visitedRefs
	}

	curT := 0.0
	var visited []polyLoc3D
	if q != nil {
		visited = append(q.rayVisited[:0], curLoc)
	} else {
		var visitedArr [64]polyLoc3D
		visited = append(visitedArr[:0], curLoc)
	}

	maxSteps := tm.polyCount + 4
	for range maxSteps {
		slot := tm.slots[curLoc.slot]
		if extraTiles != nil {
			*extraTiles = append(*extraTiles, slot.coord)
		}
		poly := &slot.polys[curLoc.poly]
		curRef = NavPolyRef{Tile: slot.coord, Poly: curLoc.poly, Salt: slot.salt}
		if poly.ContainsXZ(tfX, tfZ) {
			if q != nil {
				q.rayVisited = visited[:0]
			}
			pt := math3d.Vec3{X: tfX, Y: poly.HeightAt(tfX, tfZ), Z: tfZ}
			return TiledNavRaycastHit{Point: pt, Poly: curRef, T: 1, Hit: false}, curLoc, tx, tz, visitedRefs
		}
		tExit, exitNorm, _, ok := polyRayExitXZ(poly, sx, sz, dx, dz)
		if !ok {
			if q != nil {
				q.rayVisited = visited[:0]
			}
			ex, ez := sx+dx*curT, sz+dz*curT
			px, pz := float32(ex), float32(ez)
			pt := math3d.Vec3{X: px, Y: poly.HeightAt(px, pz), Z: pz}
			return TiledNavRaycastHit{Point: pt, Poly: curRef, T: float32(curT), Hit: true}, curLoc, ex, ez, visitedRefs
		}
		if tExit < curT {
			tExit = curT
		}
		if tExit >= 1.0-1e-9 {
			if poly.ContainsXZ(tfX, tfZ) {
				if q != nil {
					q.rayVisited = visited[:0]
				}
				pt := math3d.Vec3{X: tfX, Y: poly.HeightAt(tfX, tfZ), Z: tfZ}
				return TiledNavRaycastHit{Point: pt, Poly: curRef, T: 1, Hit: false}, curLoc, tx, tz, visitedRefs
			}
			tExit = 1.0
		}
		ex := sx + dx*tExit
		ez := sz + dz*tExit

		nextLoc := polyLoc3D{slot: -1, poly: -1}
		bestNextT := tExit + 1e-9
		reached := false
		for _, lid := range slot.polyLinks[curLoc.poly] {
			tl := slot.links[lid]
			if tl.offMesh {
				continue
			}
			cand := polyLoc3D{slot: tl.toSlot, poly: tl.toPoly}
			if slices.Contains(visited, cand) {
				continue
			}
			ns := tm.slots[tl.toSlot]
			if ns == nil {
				continue
			}
			np := &ns.polys[tl.toPoly]
			if !allowTiledPoly3D(np, filter, maxAreaCost, samePlaneRef) {
				continue
			}
			if !pointOnSegmentXZ(ex, ez, tl.left, tl.right, sharedEdgeEps) {
				continue
			}
			if np.ContainsXZ(tfX, tfZ) {
				nextLoc = cand
				reached = true
				break
			}
			nt, _, _, nok := polyRayExitXZ(np, sx, sz, dx, dz)
			if nok && nt > bestNextT {
				bestNextT = nt
				nextLoc = cand
			}
		}
		if reached || nextLoc.slot >= 0 {
			curLoc = nextLoc
			curT = tExit
			visited = append(visited, curLoc)
			ns := tm.slots[curLoc.slot]
			ref := NavPolyRef{Tile: ns.coord, Poly: curLoc.poly, Salt: ns.salt}
			if recordRefs && (len(visitedRefs) == 0 || visitedRefs[len(visitedRefs)-1] != ref) {
				visitedRefs = append(visitedRefs, ref)
			}
			if extraTiles != nil {
				*extraTiles = append(*extraTiles, ns.coord)
			}
			if reached {
				if q != nil {
					q.rayVisited = visited[:0]
				}
				np := &ns.polys[curLoc.poly]
				pt := math3d.Vec3{X: tfX, Y: np.HeightAt(tfX, tfZ), Z: tfZ}
				return TiledNavRaycastHit{Point: pt, Poly: ref, T: 1, Hit: false}, curLoc, tx, tz, visitedRefs
			}
			continue
		}

		if bridge, ok := tm.findCornerBridgeTiled3DZeroAlloc(curLoc, ex, ez, sx, sz, dx, dz, tExit, tfX, tfZ, filter, maxAreaCost, samePlaneRef, visited, q); ok {
			curLoc = bridge
			curT = tExit
			visited = append(visited, curLoc)
			ns := tm.slots[curLoc.slot]
			ref := NavPolyRef{Tile: ns.coord, Poly: curLoc.poly, Salt: ns.salt}
			if recordRefs && (len(visitedRefs) == 0 || visitedRefs[len(visitedRefs)-1] != ref) {
				visitedRefs = append(visitedRefs, ref)
			}
			if extraTiles != nil {
				*extraTiles = append(*extraTiles, ns.coord)
			}
			continue
		}

		exitNorm = tm.obstructingEdgeNormalTiled3D(slot, curLoc.poly, sx, sz, dx, dz, ex, ez, tExit, exitNorm, filter, maxAreaCost, samePlaneRef)
		if q != nil {
			q.rayVisited = visited[:0]
		}
		hx, hz := float32(ex), float32(ez)
		return TiledNavRaycastHit{
			Point:  math3d.Vec3{X: hx, Y: poly.HeightAt(hx, hz), Z: hz},
			Normal: exitNorm,
			Poly:   curRef,
			T:      float32(min(max(tExit, 0), 1)),
			Hit:    true,
		}, curLoc, ex, ez, visitedRefs
	}

	if q != nil {
		q.rayVisited = visited[:0]
	}
	ex, ez := sx+dx*curT, sz+dz*curT
	px, pz := float32(ex), float32(ez)
	poly := &tm.slots[curLoc.slot].polys[curLoc.poly]
	return TiledNavRaycastHit{
		Point: math3d.Vec3{X: px, Y: poly.HeightAt(px, pz), Z: pz},
		Poly:  curRef,
		T:     float32(min(max(curT, 0), 1)),
		Hit:   true,
	}, curLoc, ex, ez, visitedRefs
}

func (tm *TiledNavMesh) findCornerBridgeTiled3DZeroAlloc(
	start polyLoc3D,
	ex, ez, sx, sz, dx, dz, tExit float64,
	tfX, tfZ float32,
	filter NavFilter,
	maxAreaCost float64,
	samePlaneRef *NavPoly,
	visited []polyLoc3D,
	q *TiledNavMeshQuery,
) (polyLoc3D, bool) {
	var queue, seen []polyLoc3D
	if q != nil {
		queue = append(q.rayBridgeQueue[:0], start)
		seen = append(q.rayBridgeSeen[:0], start)
	} else {
		var queueArr [32]polyLoc3D
		var seenArr [32]polyLoc3D
		queue = append(queueArr[:0], start)
		seen = append(seenArr[:0], start)
	}
	bestLoc := polyLoc3D{slot: -1, poly: -1}
	bestT := tExit + 1e-9
	for head := 0; head < len(queue) && len(seen) < 32; head++ {
		cur := queue[head]
		slot := tm.slots[cur.slot]
		if slot == nil {
			continue
		}
		for _, lid := range slot.polyLinks[cur.poly] {
			tl := slot.links[lid]
			if tl.offMesh {
				continue
			}
			nb := polyLoc3D{slot: tl.toSlot, poly: tl.toPoly}
			if slices.Contains(seen, nb) {
				continue
			}
			ns := tm.slots[tl.toSlot]
			if ns == nil {
				continue
			}
			np := &ns.polys[tl.toPoly]
			if !allowTiledPoly3D(np, filter, maxAreaCost, samePlaneRef) {
				continue
			}
			if !pointOnSegmentXZ(ex, ez, tl.left, tl.right, sharedEdgeEps) {
				continue
			}
			seen = append(seen, nb)
			if !slices.Contains(visited, nb) {
				if np.ContainsXZ(tfX, tfZ) {
					if q != nil {
						q.rayBridgeQueue = queue[:0]
						q.rayBridgeSeen = seen[:0]
					}
					return nb, true
				}
				nt, _, _, nok := polyRayExitXZ(np, sx, sz, dx, dz)
				if nok && nt > bestT {
					bestT = nt
					bestLoc = nb
				}
			}
			queue = append(queue, nb)
		}
	}
	if q != nil {
		q.rayBridgeQueue = queue[:0]
		q.rayBridgeSeen = seen[:0]
	}
	return bestLoc, bestLoc.slot >= 0
}

// MoveAlongSurface slides an agent from start toward target while staying on 3D polygons allowed
// by DefaultNavFilter across installed tiles. Vertically stacked levels remain cleanly separated
// because only shared 3D polygon edges are traversed.
//
// Returns (TiledNavMoveResult{Point: start}, false) if start lies outside the allowed mesh.
func (tm *TiledNavMesh) MoveAlongSurface(start, target math3d.Vec3) (TiledNavMoveResult, bool) {
	return tm.MoveAlongSurfaceWithFilter(start, target, DefaultNavFilter())
}

// MoveAlongSurfaceWithFilter slides an agent from start toward target while staying on polygons allowed by filter.
func (tm *TiledNavMesh) MoveAlongSurfaceWithFilter(start, target math3d.Vec3, filter NavFilter) (TiledNavMoveResult, bool) {
	return tm.moveAlongSurfaceInto(nil, start, target, filter, nil)
}

func (tm *TiledNavMesh) moveAlongSurfaceInto(visitedDst []NavPolyRef, start, target math3d.Vec3, filter NavFilter, q *TiledNavMeshQuery) (TiledNavMoveResult, bool) {
	if tm == nil || len(tm.tiles) == 0 || !isFiniteVec3(start) || !isFiniteVec3(target) {
		return TiledNavMoveResult{Point: start}, false
	}
	var starts []polyLoc3D
	if q != nil {
		q.rayStarts = tm.findPolyLocsAtInto(q.rayStarts[:0], start, filter, false)
		starts = q.rayStarts
	} else {
		var startBuf [16]polyLoc3D
		starts = tm.findPolyLocsAtInto(startBuf[:0], start, filter, false)
	}
	if len(starts) == 0 {
		return TiledNavMoveResult{Point: start}, false
	}

	curLoc := tm.pickBestTiledRayStart(starts, start, target)
	curSlot := tm.slots[curLoc.slot]
	curRef := NavPolyRef{Tile: curSlot.coord, Poly: curLoc.poly, Salt: curSlot.salt}
	curX, curZ := float64(start.X), float64(start.Z)
	desX, desZ := float64(target.X), float64(target.Z)
	origX, origZ := desX, desZ
	visited := append(visitedDst[:0], curRef)
	hitBoundary := false

	const maxSlideIters = 8
	for range maxSlideIters {
		var hit TiledNavRaycastHit
		hit, curLoc, curX, curZ, visited = tm.raycastFromLocXZ(curLoc, curX, curZ, desX, desZ, filter, 0, nil, visited, true, nil, q)
		curRef = hit.Poly
		if !hit.Hit {
			break
		}
		hitBoundary = true
		nx, nz := float64(hit.Normal.X), float64(hit.Normal.Z)
		nLen := math.Hypot(nx, nz)
		if nLen <= 1e-9 {
			break
		}
		nx /= nLen
		nz /= nLen
		remX := desX - curX
		remZ := desZ - curZ
		outComp := remX*nx + remZ*nz
		slideX := remX - nx*outComp
		slideZ := remZ - nz*outComp
		if slideX*slideX+slideZ*slideZ <= 1e-10 {
			break
		}
		toTargetX := origX - curX
		toTargetZ := origZ - curZ
		if slideX*toTargetX+slideZ*toTargetZ <= 1e-9 {
			break
		}
		desX = curX + slideX
		desZ = curZ + slideZ
		if (desX-curX)*(desX-curX)+(desZ-curZ)*(desZ-curZ) < 1e-12 {
			break
		}
	}

	poly := &tm.slots[curLoc.slot].polys[curLoc.poly]
	fx, fz := float32(curX), float32(curZ)
	cur := closestPointOnNavPoly(poly, math3d.Vec3{X: fx, Y: poly.HeightAt(fx, fz), Z: fz})
	return TiledNavMoveResult{
		Point:       cur,
		Poly:        curRef,
		Visited:     visited,
		HitBoundary: hitBoundary,
	}, true
}

// --- RandomPoint & RandomPointAround across Tiles ---

// RandomPoint picks a 3D surface-area-weighted uniformly random point anywhere on walkable polygons
// allowed by DefaultNavFilter across installed tiles using rng. Results are bit-identical across runs
// and platforms for the same seed.
//
// Returns (zero, zero, false) if tm is empty, rng is nil, or no polygons are allowed.
func (tm *TiledNavMesh) RandomPoint(rng *random.Stream) (point math3d.Vec3, poly NavPolyRef, ok bool) {
	return tm.RandomPointWithFilter(rng, DefaultNavFilter())
}

// RandomPointWithFilter behaves like RandomPoint while restricting sampling to polygons allowed by filter.
func (tm *TiledNavMesh) RandomPointWithFilter(rng *random.Stream, filter NavFilter) (point math3d.Vec3, poly NavPolyRef, ok bool) {
	return tm.randomPoint(rng, filter, nil)
}

func (tm *TiledNavMesh) sortedSlots(buf []*navTileSlot3D) []*navTileSlot3D {
	buf = buf[:0]
	for _, slot := range tm.slots {
		if slot != nil && len(slot.polys) > 0 {
			buf = append(buf, slot)
		}
	}
	slices.SortFunc(buf, func(a, b *navTileSlot3D) int {
		return compareChunkCoord(a.coord, b.coord)
	})
	return buf
}

func (tm *TiledNavMesh) randomPoint(rng *random.Stream, filter NavFilter, q *TiledNavMeshQuery) (math3d.Vec3, NavPolyRef, bool) {
	if tm == nil || tm.polyCount == 0 || rng == nil {
		return math3d.Vec3{}, NavPolyRef{}, false
	}
	var slots []*navTileSlot3D
	if q != nil {
		q.tileOrder = tm.sortedSlots(q.tileOrder[:0])
		slots = q.tileOrder
	} else {
		slots = tm.sortedSlots(make([]*navTileSlot3D, 0, len(tm.tiles)))
	}

	var totalArea float64
	var lastSlot *navTileSlot3D
	lastPoly := -1
	for _, slot := range slots {
		for i := range slot.polys {
			p := &slot.polys[i]
			if !filter.Allows(p.Area, p.Flags) {
				continue
			}
			var a float64
			if p.Detail != nil && len(p.Detail.Triangles) > 0 {
				a = detailSurfaceArea3D(p)
			} else {
				a = polySurfaceArea3D(p.Vertices)
			}
			if a <= 0 {
				continue
			}
			totalArea += a
			lastSlot = slot
			lastPoly = i
		}
	}
	if lastSlot == nil || lastPoly < 0 || totalArea <= 0 {
		return math3d.Vec3{}, NavPolyRef{}, false
	}

	target := float64(rng.Float64() * totalArea)
	var acc float64
	chosenSlot := lastSlot
	chosenPoly := lastPoly
	found := false
	for _, slot := range slots {
		for i := range slot.polys {
			p := &slot.polys[i]
			if !filter.Allows(p.Area, p.Flags) {
				continue
			}
			var a float64
			if p.Detail != nil && len(p.Detail.Triangles) > 0 {
				a = detailSurfaceArea3D(p)
			} else {
				a = polySurfaceArea3D(p.Vertices)
			}
			if a <= 0 {
				continue
			}
			acc += a
			if target < acc {
				chosenSlot = slot
				chosenPoly = i
				found = true
				break
			}
		}
		if found {
			break
		}
	}

	var pt vec3d
	if cp := &chosenSlot.polys[chosenPoly]; cp.Detail != nil && len(cp.Detail.Triangles) > 0 {
		pt = sampleDetailPoly3Dd(cp, rng)
	} else {
		var vBuf [16]vec3d
		vs := vBuf[:0]
		for _, v := range cp.Vertices {
			vs = append(vs, toVec3d(v))
		}
		pt = sampleConvexPoly3Dd(vs, rng)
	}
	ref := NavPolyRef{Tile: chosenSlot.coord, Poly: int32(chosenPoly), Salt: chosenSlot.salt}
	return toVec3f(pt), ref, true
}

// RandomPointAround picks a 3D surface-area-weighted uniformly random point within 3D Euclidean
// distance radius of center (snapped onto center's walkable polygon) on polygons allowed by
// DefaultNavFilter that are reachable from center's polygon across installed tiles. Disconnected
// islands and unreachable stacked floors are never returned, and results are bit-identical across
// runs and platforms for the same seed.
//
// Returns (zero, zero, false) if tm is empty, rng is nil, radius < 0, or center lies outside the allowed mesh.
func (tm *TiledNavMesh) RandomPointAround(center math3d.Vec3, radius float32, rng *random.Stream) (point math3d.Vec3, poly NavPolyRef, ok bool) {
	return tm.RandomPointAroundWithFilter(center, radius, rng, DefaultNavFilter())
}

// RandomPointAroundWithFilter behaves like RandomPointAround while restricting reachability and sampling to filter.
func (tm *TiledNavMesh) RandomPointAroundWithFilter(center math3d.Vec3, radius float32, rng *random.Stream, filter NavFilter) (point math3d.Vec3, poly NavPolyRef, ok bool) {
	return tm.randomPointAround(center, radius, rng, filter, nil)
}

func (tm *TiledNavMesh) randomPointAround(center math3d.Vec3, radius float32, rng *random.Stream, filter NavFilter, q *TiledNavMeshQuery) (math3d.Vec3, NavPolyRef, bool) {
	r := float64(radius)
	if tm == nil || tm.polyCount == 0 || rng == nil || !isFiniteVec3(center) || math.IsNaN(r) || math.IsInf(r, 0) || r < 0 {
		return math3d.Vec3{}, NavPolyRef{}, false
	}
	startRef, ok := tm.FindPolygonWithFilter(center, filter)
	if !ok {
		return math3d.Vec3{}, NavPolyRef{}, false
	}
	startSlot, startPoly := tm.resolveRef(startRef)
	if startSlot == nil || startPoly == nil {
		return math3d.Vec3{}, NavPolyRef{}, false
	}
	snapped := math3d.Vec3{X: center.X, Y: startPoly.HeightAt(center.X, center.Z), Z: center.Z}
	if r == 0 {
		return snapped, startRef, true
	}

	cVec := toVec3d(snapped)
	rSq := float64(r * r)
	minX, minY, minZ := cVec.x-r, cVec.y-r, cVec.z-r
	maxX, maxY, maxZ := cVec.x+r, cVec.y+r, cVec.z+r
	box := math3d.AABB{
		Min: math3d.Vec3{X: float32(minX) - sharedEdgeEps, Y: float32(minY) - sharedEdgeEps, Z: float32(minZ) - sharedEdgeEps},
		Max: math3d.Vec3{X: float32(maxX) + sharedEdgeEps, Y: float32(maxY) + sharedEdgeEps, Z: float32(maxZ) + sharedEdgeEps},
	}

	var queue []polyLoc3D
	var clippedPolys []tiledClippedPoly3D
	var clippedVerts []vec3d
	var localVisited map[polyLoc3D]bool

	if q != nil {
		q.resetBFSProbe(64)
		queue = q.bfsQueue[:0]
		clippedPolys = q.clippedPolys[:0]
		clippedVerts = q.clippedVerts[:0]
	} else {
		localVisited = make(map[polyLoc3D]bool, 32)
	}

	markAndEnqueue := func(loc polyLoc3D) {
		if q != nil {
			if len(queue)*2 >= len(q.bfsProbe) {
				q.growBFSProbe(queue)
			}
			if q.bfsProbeHasOrAdd(loc) {
				return
			}
		} else {
			if localVisited[loc] {
				return
			}
			localVisited[loc] = true
		}
		queue = append(queue, loc)
	}

	startLoc := polyLoc3D{slot: startSlot.slotID, poly: startRef.Poly}
	markAndEnqueue(startLoc)

	var bufA, bufB [24]vec3d
	var totalArea float64

	for head := 0; head < len(queue); head++ {
		cur := queue[head]
		slot := tm.slots[cur.slot]
		if slot == nil {
			continue
		}
		poly := &slot.polys[cur.poly]

		if poly.Detail != nil && len(poly.Detail.Triangles) > 0 {
			var triVerts [3]math3d.Vec3
			for _, tri := range poly.Detail.Triangles {
				va, vb, vc, ok := detailTriVerts(poly, tri)
				if !ok {
					continue
				}
				triVerts[0], triVerts[1], triVerts[2] = va, vb, vc
				clipped := clipPolyAABB3D(triVerts[:], minX, minY, minZ, maxX, maxY, maxZ, bufA[:0], bufB[:0])
				if len(clipped) >= 3 {
					a := polySurfaceArea3Dd(clipped)
					if a > 1e-12 {
						vs := len(clippedVerts)
						clippedVerts = append(clippedVerts, clipped...)
						clippedPolys = append(clippedPolys, tiledClippedPoly3D{
							loc:       cur,
							vertStart: vs,
							vertCount: len(clipped),
							area:      a,
						})
						totalArea += a
					}
				}
			}
		} else {
			clipped := clipPolyAABB3D(poly.Vertices, minX, minY, minZ, maxX, maxY, maxZ, bufA[:0], bufB[:0])
			if len(clipped) >= 3 {
				a := polySurfaceArea3Dd(clipped)
				if a > 1e-12 {
					vs := len(clippedVerts)
					clippedVerts = append(clippedVerts, clipped...)
					clippedPolys = append(clippedPolys, tiledClippedPoly3D{
						loc:       cur,
						vertStart: vs,
						vertCount: len(clipped),
						area:      a,
					})
					totalArea += a
				}
			}
		}

		var nBuf [24]vec3d
		for _, lid := range slot.polyLinks[cur.poly] {
			tl := slot.links[lid]
			if tl.offMesh {
				if _, allowLink := tm.offMeshLinkCost3D(tl, filter); !allowLink {
					continue
				}
			}
			ns := tm.slots[tl.toSlot]
			if ns == nil {
				continue
			}
			np := &ns.polys[tl.toPoly]
			if !filter.Allows(np.Area, np.Flags) {
				continue
			}
			if !np.Bounds.Intersects(box) {
				continue
			}
			var cp vec3d
			if np.Detail != nil && len(np.Detail.Triangles) > 0 {
				cp = toVec3d(closestPointOnDetailPoly(np, snapped))
			} else {
				nVerts := nBuf[:0]
				for _, v := range np.Vertices {
					nVerts = append(nVerts, toVec3d(v))
				}
				cp = closestPointOnConvex3Dd(nVerts, np, cVec)
			}
			if distSq3Dd(cp, cVec) <= rSq+1e-9 {
				markAndEnqueue(polyLoc3D{slot: tl.toSlot, poly: tl.toPoly})
			}
		}
	}

	if q != nil {
		q.bfsQueue = queue[:0]
		q.clippedPolys = clippedPolys
		q.clippedVerts = clippedVerts
	}

	if len(clippedPolys) == 0 || totalArea <= 0 {
		return snapped, startRef, true
	}

	refFor := func(loc polyLoc3D) NavPolyRef {
		s := tm.slots[loc.slot]
		return NavPolyRef{Tile: s.coord, Poly: loc.poly, Salt: s.salt}
	}

	const maxRejectAttempts = 64
	var lastPt vec3d
	lastLoc := startLoc
	for range maxRejectAttempts {
		pick := float64(rng.Float64() * totalArea)
		var acc float64
		chosen := clippedPolys[len(clippedPolys)-1]
		for i := range clippedPolys {
			acc += clippedPolys[i].area
			if pick < acc {
				chosen = clippedPolys[i]
				break
			}
		}
		verts := clippedVerts[chosen.vertStart : chosen.vertStart+chosen.vertCount]
		pt := sampleConvexPoly3Dd(verts, rng)
		lastPt = pt
		lastLoc = chosen.loc
		if distSq3Dd(pt, cVec) <= rSq {
			return toVec3f(pt), refFor(chosen.loc), true
		}
	}

	lastPoly := &tm.slots[lastLoc.slot].polys[lastLoc.poly]
	hasDetail := lastPoly.Detail != nil && len(lastPoly.Detail.Triangles) > 0
	var anchor vec3d
	if hasDetail {
		anchor = toVec3d(closestPointOnDetailPoly(lastPoly, snapped))
	} else {
		var lastVerts [24]vec3d
		lv := lastVerts[:0]
		for _, v := range lastPoly.Vertices {
			lv = append(lv, toVec3d(v))
		}
		anchor = closestPointOnConvex3Dd(lv, lastPoly, cVec)
	}
	if distSq3Dd(anchor, cVec) <= rSq {
		dx, dy, dz := lastPt.x-anchor.x, lastPt.y-anchor.y, lastPt.z-anchor.z
		lo, hi := 0.0, 1.0
		best := anchor
		for range 24 {
			mid := 0.5 * (lo + hi)
			cx := anchor.x + float64(mid*dx)
			cz := anchor.z + float64(mid*dz)
			cy := anchor.y + float64(mid*dy)
			if hasDetail {
				cy = float64(lastPoly.HeightAt(float32(cx), float32(cz)))
			}
			cand := vec3d{x: cx, y: cy, z: cz}
			if distSq3Dd(cand, cVec) <= rSq {
				lo = mid
				best = cand
			} else {
				hi = mid
			}
		}
		return toVec3f(best), refFor(lastLoc), true
	}
	return snapped, startRef, true
}

// --- Zero-Alloc Corridor Smoothing & Tightening Helpers ---

func simplifyCollinear3DInto(dst, pts []math3d.Vec3) []math3d.Vec3 {
	if len(pts) <= 2 {
		return append(dst[:0], pts...)
	}
	out := append(dst[:0], pts[0])
	for i := 1; i < len(pts)-1; i++ {
		a := out[len(out)-1]
		b := pts[i]
		c := pts[i+1]
		ac := c.Sub(a)
		acLen := float64(ac.Len())
		if acLen > 1e-9 {
			ab := b.Sub(a)
			crossLen := float64(ab.Cross(ac).Len())
			if crossLen <= 1e-4*acLen*acLen {
				t := float64(ab.Dot(ac)) / (acLen * acLen)
				if t >= -1e-4 && t <= 1+1e-4 {
					continue
				}
			}
		}
		out = append(out, b)
	}
	out = append(out, pts[len(pts)-1])
	return out
}

func (tm *TiledNavMesh) smoothAndTightenSegment3D(
	out []math3d.Vec3,
	extraTiles []world3d.ChunkCoord,
	corridor []NavPolyRef,
	polys []*NavPoly,
	portals []tiledLink3D,
	start, goal math3d.Vec3,
	filter NavFilter,
	q *TiledNavMeshQuery,
) ([]math3d.Vec3, []world3d.ChunkCoord) {
	if q == nil {
		smoothed := smoothCorridorTiled3D(polys, portals, start, goal)
		tight, extra := tm.tightenTiledPath3D(smoothed, corridor, polys, filter)
		if len(extra) > 0 {
			extraTiles = append(extraTiles, extra...)
		}
		return append(out[:0], tight...), extraTiles
	}
	smoothed := smoothCorridorTiled3DInto(q.tightBuf[:0], polys, portals, start, goal, q)
	q.tightBuf = smoothed
	return tm.tightenTiledPath3DInto(out[:0], extraTiles, smoothed, corridor, polys, filter, q)
}

func smoothCorridorTiled3DInto(out []math3d.Vec3, polys []*NavPoly, portals []tiledLink3D, start, goal math3d.Vec3, q *TiledNavMeshQuery) []math3d.Vec3 {
	out = out[:0]
	if len(portals) == 0 {
		if start.ApproxEqual(goal, 1e-4) {
			return append(out, start)
		}
		if len(polys) > 0 && polys[0].Detail != nil {
			out = append(out, start)
			out = appendDetailSegmentCrossings(out, polys[0], start, goal)
			return append(out, goal)
		}
		return append(out, start, goal)
	}
	m := len(portals) + 2
	if cap(q.portalLeft) < m {
		q.portalLeft = make([]math3d.Vec3, m)
		q.portalRight = make([]math3d.Vec3, m)
	} else {
		q.portalLeft = q.portalLeft[:m]
		q.portalRight = q.portalRight[:m]
	}
	q.portalLeft[0] = start
	q.portalRight[0] = start
	for i, p := range portals {
		q.portalLeft[i+1] = p.left
		q.portalRight[i+1] = p.right
	}
	q.portalLeft[m-1] = goal
	q.portalRight[m-1] = goal

	corners := append(q.corners[:0], funnelCorner{pos: start, portalIdx: 0})
	portalApex := start
	leftPt := start
	rightPt := start
	apexIdx, leftIdx, rightIdx := 0, 0, 0

	for i := 1; i < m; i++ {
		left := q.portalLeft[i]
		right := q.portalRight[i]

		if triArea2(portalApex, rightPt, right) <= 0 {
			if sameXZ(portalApex, rightPt) || sameXZ(portalApex, leftPt) || triArea2(portalApex, leftPt, right) > 0 {
				rightPt = right
				rightIdx = i
			} else {
				corners = appendCorner(corners, funnelCorner{pos: leftPt, portalIdx: leftIdx})
				portalApex = leftPt
				apexIdx = leftIdx
				leftPt = portalApex
				rightPt = portalApex
				leftIdx = apexIdx
				rightIdx = apexIdx
				i = apexIdx
				continue
			}
		}

		if triArea2(portalApex, leftPt, left) >= 0 {
			if sameXZ(portalApex, leftPt) || sameXZ(portalApex, rightPt) || triArea2(portalApex, rightPt, left) < 0 {
				leftPt = left
				leftIdx = i
			} else {
				corners = appendCorner(corners, funnelCorner{pos: rightPt, portalIdx: rightIdx})
				portalApex = rightPt
				apexIdx = rightIdx
				leftPt = portalApex
				rightPt = portalApex
				leftIdx = apexIdx
				rightIdx = apexIdx
				i = apexIdx
				continue
			}
		}
	}

	corners = appendCorner(corners, funnelCorner{pos: goal, portalIdx: m - 1})
	q.corners = corners

	out = append(out, corners[0].pos)
	for c := 1; c < len(corners); c++ {
		prev := corners[c-1]
		next := corners[c]
		segFrom := prev.pos
		for j := prev.portalIdx + 1; j < next.portalIdx; j++ {
			pA := polys[j-1]
			pB := polys[j]
			if samePlane(pA, pB) {
				continue
			}
			link := portals[j-1]
			s := intersectXZPortalParam(prev.pos, next.pos, link.left, link.right)
			cross := link.left.Lerp(link.right, s)
			if pA.Detail != nil || pB.Detail != nil {
				cross.Y = pA.HeightAt(cross.X, cross.Z)
			}
			if pA.Detail != nil {
				out = appendDetailSegmentCrossings(out, pA, segFrom, cross)
			}
			if !out[len(out)-1].ApproxEqual(cross, 1e-4) {
				out = append(out, cross)
			}
			segFrom = cross
		}
		lastPolyIdx := next.portalIdx - 1
		if lastPolyIdx >= 0 && lastPolyIdx < len(polys) && polys[lastPolyIdx].Detail != nil {
			out = appendDetailSegmentCrossings(out, polys[lastPolyIdx], segFrom, next.pos)
		}
		if !out[len(out)-1].ApproxEqual(next.pos, 1e-4) {
			out = append(out, next.pos)
		}
	}
	return out
}

func (tm *TiledNavMesh) raycastZeroAlloc(start, target math3d.Vec3, filter NavFilter, maxAreaCost float64, samePlaneRef *NavPoly, extraTiles *[]world3d.ChunkCoord, q *TiledNavMeshQuery) (TiledNavRaycastHit, bool) {
	if tm == nil || len(tm.tiles) == 0 || !isFiniteVec3(start) || !isFiniteVec3(target) {
		return TiledNavRaycastHit{Point: start, T: 0, Hit: true}, true
	}
	q.rayStarts = tm.findPolyLocsAtInto(q.rayStarts[:0], start, filter, maxAreaCost > 0)
	if maxAreaCost > 0 || samePlaneRef != nil {
		n := 0
		for _, loc := range q.rayStarts {
			if allowTiledPoly3D(&tm.slots[loc.slot].polys[loc.poly], filter, maxAreaCost, samePlaneRef) {
				q.rayStarts[n] = loc
				n++
			}
		}
		q.rayStarts = q.rayStarts[:n]
	}
	if len(q.rayStarts) == 0 {
		return TiledNavRaycastHit{Point: start, T: 0, Hit: true}, true
	}
	startLoc := tm.pickBestTiledRayStart(q.rayStarts, start, target)
	hit, _, _, _, _ := tm.raycastFromLocXZ(startLoc, float64(start.X), float64(start.Z), float64(target.X), float64(target.Z), filter, maxAreaCost, samePlaneRef, nil, false, extraTiles, q)
	return hit, hit.Hit
}

func (tm *TiledNavMesh) tightenTiledPath3DInto(
	out []math3d.Vec3,
	extraTiles []world3d.ChunkCoord,
	pts []math3d.Vec3,
	corridor []NavPolyRef,
	polys []*NavPoly,
	filter NavFilter,
	q *TiledNavMeshQuery,
) ([]math3d.Vec3, []world3d.ChunkCoord) {
	q.simpBuf = simplifyCollinear3DInto(q.simpBuf[:0], pts)
	if len(q.simpBuf) <= 2 || len(corridor) == 0 {
		return append(out[:0], q.simpBuf...), extraTiles
	}
	refCost := filter.AreaCost(polys[0].Area)
	for _, p := range polys[1:] {
		if math.Abs(filter.AreaCost(p.Area)-refCost) > 1e-9 {
			return append(out[:0], q.simpBuf...), extraTiles
		}
	}
	maxCost := refCost + 1e-9

	samePlaneTriple := func(a, b, c math3d.Vec3) (*NavPoly, bool) {
		ra, oka := tm.FindPolygonWithFilter(a, filter)
		rb, okb := tm.FindPolygonWithFilter(b, filter)
		rc, okc := tm.FindPolygonWithFilter(c, filter)
		if !oka || !okb || !okc {
			return nil, false
		}
		_, pa := tm.resolveRef(ra)
		_, pb := tm.resolveRef(rb)
		_, pc := tm.resolveRef(rc)
		if pa == nil || pb == nil || pc == nil || !samePlane(pa, pb) || !samePlane(pb, pc) {
			return nil, false
		}
		if filter.AreaCost(pa.Area) > maxCost || filter.AreaCost(pb.Area) > maxCost || filter.AreaCost(pc.Area) > maxCost {
			return nil, false
		}
		return pa, true
	}

	work := q.simpBuf
	modified := false
	for pass := 0; pass < 4 && len(work) > 2; pass++ {
		changed := false
		for k := 1; k+1 < len(work); k++ {
			a, b, c := work[k-1], work[k], work[k+1]
			planeRef, ok := samePlaneTriple(a, b, c)
			if !ok {
				continue
			}
			hit, blocked := tm.raycastZeroAlloc(a, c, filter, maxCost, planeRef, nil, q)
			if !blocked {
				work = append(work[:k], work[k+1:]...)
				changed = true
				modified = true
				k--
				continue
			}
			_, hitPoly := tm.resolveRef(hit.Poly)
			if hitPoly == nil {
				continue
			}
			curLen := dist3D(a, b) + dist3D(b, c)
			bestCand := b
			bestLen := curLen - 1e-5
			vs := hitPoly.Vertices
			for e := range len(vs) {
				v0, v1 := vs[e], vs[(e+1)%len(vs)]
				if !pointOnSegmentXZ(float64(hit.Point.X), float64(hit.Point.Z), v0, v1, sharedEdgeEps*2) {
					continue
				}
				for _, cand := range [2]math3d.Vec3{v0, v1} {
					candLen := dist3D(a, cand) + dist3D(cand, c)
					if candLen >= bestLen {
						continue
					}
					if _, h1 := tm.raycastZeroAlloc(a, cand, filter, maxCost, planeRef, nil, q); h1 {
						continue
					}
					if _, h2 := tm.raycastZeroAlloc(cand, c, filter, maxCost, planeRef, nil, q); h2 {
						continue
					}
					bestLen = candLen
					bestCand = cand
				}
			}
			if !bestCand.ApproxEqual(b, 1e-4) {
				work[k] = bestCand
				changed = true
				modified = true
			}
		}
		if !changed {
			break
		}
	}
	q.simpBuf = work
	res := simplifyCollinear3DInto(out[:0], work)
	if modified && len(res) >= 2 {
		for i := 0; i+1 < len(res); i++ {
			tm.raycastZeroAlloc(res[i], res[i+1], filter, maxCost, nil, &extraTiles, q)
		}
	}
	return res, extraTiles
}

// --- TiledNavMeshQuery Methods ---

// FindPathInto finds the shortest 3D path from start to goal under DefaultNavFilter,
// writing waypoints into dst[:0] and reusing q's internal buffers so repeated calls perform
// zero heap allocations after warm-up.
func (q *TiledNavMeshQuery) FindPathInto(dst []math3d.Vec3, start, goal math3d.Vec3) ([]math3d.Vec3, bool) {
	return q.FindPathWithFilterInto(dst, start, goal, DefaultNavFilter())
}

// FindPathWithFilterInto finds the minimum-cost 3D path from start to goal restricted to filter,
// writing waypoints into dst[:0] with zero heap allocations after warm-up.
func (q *TiledNavMeshQuery) FindPathWithFilterInto(dst []math3d.Vec3, start, goal math3d.Vec3, filter NavFilter) ([]math3d.Vec3, bool) {
	res := q.FindPathWithFilterAndOptionsInto(dst, start, goal, filter, pathfind.PathOptions{})
	if !res.Found || res.Partial {
		return nil, false
	}
	return res.Path, true
}

// FindPathWithFilterAndOptionsInto runs a bounded or partial 3D TiledNavMesh search restricted to
// filter under opts, writing waypoints into dst[:0] and reusing q's internal buffers with zero heap
// allocations after warm-up. The returned res.Corridor, res.Tiles, and res.Links slices reuse q's
// internal buffers (like dst) and are overwritten on subsequent queries on q.
func (q *TiledNavMeshQuery) FindPathWithFilterAndOptionsInto(dst []math3d.Vec3, start, goal math3d.Vec3, filter NavFilter, opts pathfind.PathOptions) TiledNavPathResult {
	if q == nil || q.mesh == nil {
		return TiledNavPathResult{}
	}
	q.ensureSearchInit()
	res, _, _ := q.mesh.findPathCore(q, dst, nil, start, goal, filter, opts, true)
	return res
}

// FindCorridorInto finds the 3D polygon corridor from start to goal under DefaultNavFilter,
// writing polygon references into dst[:0] with zero heap allocations after warm-up.
func (q *TiledNavMeshQuery) FindCorridorInto(dst []NavPolyRef, start, goal math3d.Vec3) ([]NavPolyRef, bool) {
	return q.FindCorridorWithFilterInto(dst, start, goal, DefaultNavFilter())
}

// FindCorridorWithFilterInto finds the minimum-cost 3D polygon corridor from start to goal
// restricted to filter, writing polygon references into dst[:0] with zero heap allocations after warm-up.
func (q *TiledNavMeshQuery) FindCorridorWithFilterInto(dst []NavPolyRef, start, goal math3d.Vec3, filter NavFilter) ([]NavPolyRef, bool) {
	if q == nil || q.mesh == nil {
		return nil, false
	}
	q.ensureSearchInit()
	res, _, _ := q.mesh.findPathCore(q, nil, dst, start, goal, filter, pathfind.PathOptions{}, false)
	if !res.Found || res.Partial {
		return nil, false
	}
	return res.Corridor, true
}

// NearestPoint delegates to q's TiledNavMesh.NearestPoint.
func (q *TiledNavMeshQuery) NearestPoint(p, extent math3d.Vec3) (math3d.Vec3, NavPolyRef, bool) {
	if q == nil || q.mesh == nil {
		return math3d.Vec3{}, NavPolyRef{}, false
	}
	return q.mesh.NearestPoint(p, extent)
}

// NearestPointWithFilter delegates to q's TiledNavMesh.NearestPointWithFilter.
func (q *TiledNavMeshQuery) NearestPointWithFilter(p, extent math3d.Vec3, filter NavFilter) (math3d.Vec3, NavPolyRef, bool) {
	if q == nil || q.mesh == nil {
		return math3d.Vec3{}, NavPolyRef{}, false
	}
	return q.mesh.NearestPointWithFilter(p, extent, filter)
}

// Raycast casts a segment across q's TiledNavMesh surface under DefaultNavFilter using q's scratch buffers.
func (q *TiledNavMeshQuery) Raycast(start, target math3d.Vec3) (TiledNavRaycastHit, bool) {
	return q.RaycastWithFilter(start, target, DefaultNavFilter())
}

// RaycastWithFilter casts a segment across q's TiledNavMesh surface restricted to filter using q's scratch buffers.
func (q *TiledNavMeshQuery) RaycastWithFilter(start, target math3d.Vec3, filter NavFilter) (TiledNavRaycastHit, bool) {
	if q == nil || q.mesh == nil {
		return TiledNavRaycastHit{Point: start, Hit: true}, true
	}
	return q.mesh.raycastZeroAlloc(start, target, filter, 0, nil, nil, q)
}

// MoveAlongSurface slides from start toward target on q's TiledNavMesh under DefaultNavFilter.
func (q *TiledNavMeshQuery) MoveAlongSurface(start, target math3d.Vec3) (TiledNavMoveResult, bool) {
	return q.MoveAlongSurfaceWithFilter(start, target, DefaultNavFilter())
}

// MoveAlongSurfaceWithFilter slides from start toward target on q's TiledNavMesh under filter.
func (q *TiledNavMeshQuery) MoveAlongSurfaceWithFilter(start, target math3d.Vec3, filter NavFilter) (TiledNavMoveResult, bool) {
	if q == nil || q.mesh == nil {
		return TiledNavMoveResult{Point: start}, false
	}
	return q.mesh.moveAlongSurfaceInto(nil, start, target, filter, q)
}

// MoveAlongSurfaceInto slides from start toward target under DefaultNavFilter, writing visited polygon
// references into visitedDst[:0] with zero heap allocations after warm-up.
func (q *TiledNavMeshQuery) MoveAlongSurfaceInto(visitedDst []NavPolyRef, start, target math3d.Vec3) (TiledNavMoveResult, bool) {
	return q.MoveAlongSurfaceWithFilterInto(visitedDst, start, target, DefaultNavFilter())
}

// MoveAlongSurfaceWithFilterInto slides from start toward target under filter, writing visited polygon
// references into visitedDst[:0] with zero heap allocations after warm-up.
func (q *TiledNavMeshQuery) MoveAlongSurfaceWithFilterInto(visitedDst []NavPolyRef, start, target math3d.Vec3, filter NavFilter) (TiledNavMoveResult, bool) {
	if q == nil || q.mesh == nil {
		return TiledNavMoveResult{Point: start}, false
	}
	return q.mesh.moveAlongSurfaceInto(visitedDst, start, target, filter, q)
}

// RandomPoint picks a surface-area-weighted random point on q's TiledNavMesh under DefaultNavFilter using q's scratch buffers.
func (q *TiledNavMeshQuery) RandomPoint(rng *random.Stream) (math3d.Vec3, NavPolyRef, bool) {
	return q.RandomPointWithFilter(rng, DefaultNavFilter())
}

// RandomPointWithFilter picks a surface-area-weighted random point on q's TiledNavMesh under filter using q's scratch buffers.
func (q *TiledNavMeshQuery) RandomPointWithFilter(rng *random.Stream, filter NavFilter) (math3d.Vec3, NavPolyRef, bool) {
	if q == nil || q.mesh == nil {
		return math3d.Vec3{}, NavPolyRef{}, false
	}
	return q.mesh.randomPoint(rng, filter, q)
}

// RandomPointAround picks a random reachable 3D point within radius of center using q's reusable buffers.
func (q *TiledNavMeshQuery) RandomPointAround(center math3d.Vec3, radius float32, rng *random.Stream) (math3d.Vec3, NavPolyRef, bool) {
	return q.RandomPointAroundWithFilter(center, radius, rng, DefaultNavFilter())
}

// RandomPointAroundWithFilter picks a random reachable 3D point within radius of center allowed by filter using q's reusable buffers.
func (q *TiledNavMeshQuery) RandomPointAroundWithFilter(center math3d.Vec3, radius float32, rng *random.Stream, filter NavFilter) (math3d.Vec3, NavPolyRef, bool) {
	if q == nil || q.mesh == nil {
		return math3d.Vec3{}, NavPolyRef{}, false
	}
	return q.mesh.randomPointAround(center, radius, rng, filter, q)
}

// --- Convenience Into Methods on TiledNavMesh ---

func (tm *TiledNavMesh) ensureDefaultQuery() *TiledNavMeshQuery {
	if tm.defaultQuery == nil {
		tm.defaultQuery = NewTiledNavMeshQuery(tm)
	} else {
		tm.defaultQuery.mesh = tm
	}
	return tm.defaultQuery
}

// FindPathInto behaves like FindPath but writes waypoints into dst[:0] and reuses the mesh's
// internal search buffers so repeated calls perform zero heap allocations after warm-up.
//
// FindPathInto is not safe for concurrent use on the same TiledNavMesh; construct separate
// NewTiledNavMeshQuery instances when running concurrent path searches against a shared read-only mesh.
func (tm *TiledNavMesh) FindPathInto(dst []math3d.Vec3, start, goal math3d.Vec3) ([]math3d.Vec3, bool) {
	return tm.FindPathWithFilterInto(dst, start, goal, DefaultNavFilter())
}

// FindPathWithFilterInto behaves like FindPathWithFilter but writes waypoints into dst[:0]
// with zero heap allocations after warm-up.
func (tm *TiledNavMesh) FindPathWithFilterInto(dst []math3d.Vec3, start, goal math3d.Vec3, filter NavFilter) ([]math3d.Vec3, bool) {
	if tm == nil {
		return nil, false
	}
	return tm.ensureDefaultQuery().FindPathWithFilterInto(dst, start, goal, filter)
}

// FindPathWithFilterAndOptionsInto behaves like FindPathWithFilterAndOptions but writes waypoints
// into dst[:0] and reuses the mesh's internal query buffers with zero heap allocations after warm-up.
func (tm *TiledNavMesh) FindPathWithFilterAndOptionsInto(dst []math3d.Vec3, start, goal math3d.Vec3, filter NavFilter, opts pathfind.PathOptions) TiledNavPathResult {
	if tm == nil {
		return TiledNavPathResult{}
	}
	return tm.ensureDefaultQuery().FindPathWithFilterAndOptionsInto(dst, start, goal, filter, opts)
}

// FindCorridorInto behaves like FindCorridor but writes polygon references into dst[:0]
// with zero heap allocations after warm-up.
func (tm *TiledNavMesh) FindCorridorInto(dst []NavPolyRef, start, goal math3d.Vec3) ([]NavPolyRef, bool) {
	return tm.FindCorridorWithFilterInto(dst, start, goal, DefaultNavFilter())
}

// FindCorridorWithFilterInto behaves like FindCorridorWithFilter but writes polygon references
// into dst[:0] with zero heap allocations after warm-up.
func (tm *TiledNavMesh) FindCorridorWithFilterInto(dst []NavPolyRef, start, goal math3d.Vec3, filter NavFilter) ([]NavPolyRef, bool) {
	if tm == nil {
		return nil, false
	}
	return tm.ensureDefaultQuery().FindCorridorWithFilterInto(dst, start, goal, filter)
}
