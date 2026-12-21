package pathfind3d

import (
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// NavBoundarySegment is a 3D line segment along an impassable boundary edge of a 3D NavMesh
// or TiledNavMesh (either an outer mesh edge or an edge bordering a polygon excluded by the
// agent's NavFilter).
type NavBoundarySegment struct {
	A, B math3d.Vec3
}

type navBoundaryScratch struct {
	queue     []NavPolyRef
	visited   []NavPolyRef
	intervals [][2]float64
}

type navAgentPortal struct {
	from     NavPolyRef
	to       NavPolyRef
	left     math3d.Vec3
	right    math3d.Vec3
	endPos   math3d.Vec3
	flags    uint32
	linkID   int
	offMesh  bool
	radius   float32
	area     NavArea
	userData any
}

// navAgentMesh is the minimal 3D navigation surface satisfied by both NavMesh and
// TiledNavMesh so NavAgent can maintain salted NavPolyRef corridors, track exact 3D
// surface elevation, perform local repairs, slide along boundaries, and react to per-tile updates.
type navAgentMesh interface {
	isEmpty() bool
	isTiled() bool
	Revision() uint64
	tileVersion(coord world3d.ChunkCoord) uint64
	hasTile(coord world3d.ChunkCoord) bool
	validRef(ref NavPolyRef) bool
	allowsRef(ref NavPolyRef, filter NavFilter) bool
	containsRefXZ(ref NavPolyRef, x, z float32) bool
	containsRef3D(ref NavPolyRef, p math3d.Vec3) bool
	heightAtRef(ref NavPolyRef, x, z, fallbackY float32) float32
	closestPointOnRef(ref NavPolyRef, p math3d.Vec3) math3d.Vec3
	findPolyRef(p math3d.Vec3, filter NavFilter) (NavPolyRef, bool)
	nearestPolyRef(p math3d.Vec3, filter NavFilter) (NavPolyRef, math3d.Vec3, bool)
	nearestPointRef(p, extent math3d.Vec3, filter NavFilter) (NavPolyRef, math3d.Vec3, bool)
	verticalTol() float32
	appendNeighborPortals(ref NavPolyRef, dst []navAgentPortal) []navAgentPortal
	portalBetween(from, to NavPolyRef) (navAgentPortal, bool)
	raycastSurface(start, target math3d.Vec3, filter NavFilter) (math3d.Vec3, bool)
	findCorridorRefs(start, goal math3d.Vec3, filter NavFilter, allowPartial bool) (corridor []NavPolyRef, portals []navAgentPortal, endPt math3d.Vec3, partial bool, ok bool)
	finalizeAgentCorridor(start, end math3d.Vec3, corridor []NavPolyRef, portals []navAgentPortal, filter NavFilter) []math3d.Vec3
	watchCorridor(tiles []world3d.ChunkCoord, fn func(NavTileChange)) NavPathWatchID
	unwatchCorridor(id NavPathWatchID)
	collectBoundarySegments(startRef NavPolyRef, center math3d.Vec3, radius float64, filter NavFilter, scratch *navBoundaryScratch, dst []NavBoundarySegment) []NavBoundarySegment
	stepSurface(curRef NavPolyRef, nextPos math3d.Vec3, preferRef NavPolyRef, filter NavFilter) (endRef NavPolyRef, endPos math3d.Vec3)
}

func plainPolyRef(idx int) NavPolyRef {
	return NavPolyRef{Poly: int32(idx), Salt: 1}
}

// --- *NavMesh implementation of navAgentMesh ---

func (nm *NavMesh) isEmpty() bool {
	return nm == nil || len(nm.Polys) == 0
}

func (nm *NavMesh) isTiled() bool { return false }

func (nm *NavMesh) tileVersion(world3d.ChunkCoord) uint64 { return 0 }

func (nm *NavMesh) hasTile(world3d.ChunkCoord) bool { return true }

func (nm *NavMesh) verticalTol() float32 {
	if nm != nil && nm.VerticalTolerance > 0 {
		return nm.VerticalTolerance
	}
	return defaultVerticalTolerance
}

func (nm *NavMesh) validRef(ref NavPolyRef) bool {
	return nm != nil && ref.Salt == 1 && ref.Poly >= 0 && int(ref.Poly) < len(nm.Polys)
}

func (nm *NavMesh) allowsRef(ref NavPolyRef, filter NavFilter) bool {
	if !nm.validRef(ref) {
		return false
	}
	p := &nm.Polys[ref.Poly]
	return filter.Allows(p.Area, p.Flags)
}

func (nm *NavMesh) containsRefXZ(ref NavPolyRef, x, z float32) bool {
	if !nm.validRef(ref) {
		return false
	}
	return nm.Polys[ref.Poly].ContainsXZ(x, z)
}

func (nm *NavMesh) containsRef3D(ref NavPolyRef, p math3d.Vec3) bool {
	if !nm.validRef(ref) {
		return false
	}
	poly := &nm.Polys[ref.Poly]
	if !poly.ContainsXZ(p.X, p.Z) {
		return false
	}
	dy := float32(math.Abs(float64(p.Y - poly.HeightAt(p.X, p.Z))))
	return dy <= nm.verticalTol()
}

func (nm *NavMesh) heightAtRef(ref NavPolyRef, x, z, fallbackY float32) float32 {
	if !nm.validRef(ref) {
		return fallbackY
	}
	return nm.Polys[ref.Poly].HeightAt(x, z)
}

func (nm *NavMesh) closestPointOnRef(ref NavPolyRef, p math3d.Vec3) math3d.Vec3 {
	if !nm.validRef(ref) {
		return p
	}
	return closestPointOnNavPoly(&nm.Polys[ref.Poly], p)
}

func (nm *NavMesh) findPolyRef(p math3d.Vec3, filter NavFilter) (NavPolyRef, bool) {
	if nm == nil {
		return NavPolyRef{}, false
	}
	idx, ok := nm.FindPolygonWithFilter(p, filter)
	if !ok {
		return NavPolyRef{}, false
	}
	return plainPolyRef(idx), true
}

func (nm *NavMesh) nearestPolyRef(p math3d.Vec3, filter NavFilter) (NavPolyRef, math3d.Vec3, bool) {
	if nm == nil {
		return NavPolyRef{}, math3d.Vec3{}, false
	}
	idx, clamped, ok := nm.NearestPolygonWithFilter(p, filter)
	if !ok {
		return NavPolyRef{}, math3d.Vec3{}, false
	}
	return plainPolyRef(idx), clamped, true
}

func (nm *NavMesh) nearestPointRef(p, extent math3d.Vec3, filter NavFilter) (NavPolyRef, math3d.Vec3, bool) {
	if nm == nil {
		return NavPolyRef{}, math3d.Vec3{}, false
	}
	clamped, idx, ok := nm.NearestPointWithFilter(p, extent, filter)
	if !ok {
		return NavPolyRef{}, math3d.Vec3{}, false
	}
	return plainPolyRef(idx), clamped, true
}

func (nm *NavMesh) makeAgentPortal(fromIdx int, link NavLink) navAgentPortal {
	ap := navAgentPortal{
		from:    plainPolyRef(fromIdx),
		to:      plainPolyRef(link.Neighbor),
		left:    link.Left,
		right:   link.Right,
		endPos:  link.End,
		flags:   link.Flags,
		linkID:  link.LinkID,
		offMesh: link.OffMesh,
	}
	if link.OffMesh {
		ap.radius, ap.area, _, ap.userData = nm.offMeshMeta(link)
	}
	return ap
}

func (nm *NavMesh) appendNeighborPortals(ref NavPolyRef, dst []navAgentPortal) []navAgentPortal {
	if !nm.validRef(ref) {
		return dst
	}
	fromIdx := int(ref.Poly)
	for _, link := range nm.Polys[fromIdx].Links {
		dst = append(dst, nm.makeAgentPortal(fromIdx, link))
	}
	return dst
}

func (nm *NavMesh) portalBetween(from, to NavPolyRef) (navAgentPortal, bool) {
	if !nm.validRef(from) || !nm.validRef(to) {
		return navAgentPortal{}, false
	}
	fromIdx := int(from.Poly)
	toIdx := int(to.Poly)
	for _, link := range nm.Polys[fromIdx].Links {
		if !link.OffMesh && link.Neighbor == toIdx {
			return nm.makeAgentPortal(fromIdx, link), true
		}
	}
	return navAgentPortal{}, false
}

func (nm *NavMesh) raycastSurface(start, target math3d.Vec3, filter NavFilter) (math3d.Vec3, bool) {
	if nm == nil {
		return start, true
	}
	hit, blocked := nm.RaycastWithFilter(start, target, filter)
	return hit.Point, blocked
}

func (nm *NavMesh) findCorridorRefs(start, goal math3d.Vec3, filter NavFilter, _ bool) ([]NavPolyRef, []navAgentPortal, math3d.Vec3, bool, bool) {
	if nm == nil {
		return nil, nil, math3d.Vec3{}, false, false
	}
	polys, links, ok := nm.findCorridorWithFilter(start, goal, filter)
	if !ok {
		return nil, nil, math3d.Vec3{}, false, false
	}
	corridor := make([]NavPolyRef, len(polys))
	for i, idx := range polys {
		corridor[i] = plainPolyRef(idx)
	}
	portals := make([]navAgentPortal, len(links))
	for i, link := range links {
		portals[i] = nm.makeAgentPortal(polys[i], link)
	}
	endPt := goal
	endPt.Y = nm.Polys[polys[len(polys)-1]].HeightAt(goal.X, goal.Z)
	return corridor, portals, endPt, false, true
}

func (nm *NavMesh) finalizeAgentCorridor(start, end math3d.Vec3, corridor []NavPolyRef, portals []navAgentPortal, _ NavFilter) []math3d.Vec3 {
	polys := make([]int, len(corridor))
	for i, ref := range corridor {
		polys[i] = int(ref.Poly)
	}
	links := make([]NavLink, len(portals))
	for i, p := range portals {
		links[i] = NavLink{
			Neighbor: int(p.to.Poly),
			Left:     p.left,
			Right:    p.right,
			End:      p.endPos,
			Flags:    p.flags,
			LinkID:   p.linkID,
			OffMesh:  p.offMesh,
		}
	}
	path, _ := nm.smoothCorridorWithLinks(polys, links, start, end)
	return path
}

func (nm *NavMesh) watchCorridor([]world3d.ChunkCoord, func(NavTileChange)) NavPathWatchID { return 0 }

func (nm *NavMesh) unwatchCorridor(NavPathWatchID) {}

const maxBoundarySearchPolys3D = 64

func aabbDistXZSq3D(b math3d.AABB, p math3d.Vec3) float64 {
	var dx, dz float64
	if p.X < b.Min.X {
		dx = float64(b.Min.X - p.X)
	} else if p.X > b.Max.X {
		dx = float64(p.X - b.Max.X)
	}
	if p.Z < b.Min.Z {
		dz = float64(b.Min.Z - p.Z)
	} else if p.Z > b.Max.Z {
		dz = float64(p.Z - b.Max.Z)
	}
	return dx*dx + dz*dz
}

func distXZSqPointToSegment3D(p, a, b math3d.Vec3) float64 {
	ax, az := float64(a.X), float64(a.Z)
	bx, bz := float64(b.X), float64(b.Z)
	px, pz := float64(p.X), float64(p.Z)
	ex, ez := bx-ax, bz-az
	l2 := ex*ex + ez*ez
	var cx, cz float64
	if l2 <= 1e-18 {
		cx, cz = ax, az
	} else {
		t := ((px-ax)*ex + (pz-az)*ez) / l2
		t = min(max(t, 0), 1)
		cx = ax + ex*t
		cz = az + ez*t
	}
	dx, dz := px-cx, pz-cz
	return dx*dx + dz*dz
}

func portalIntervalOnEdge3D(v0, v1 math3d.Vec3, pLeft, pRight math3d.Vec3) (t0, t1 float64, ok bool) {
	ex, ey, ez := float64(v1.X-v0.X), float64(v1.Y-v0.Y), float64(v1.Z-v0.Z)
	edgeLenSq := ex*ex + ey*ey + ez*ez
	if edgeLenSq <= 1e-12 {
		return 0, 0, false
	}
	const lineTolSq = (sharedEdgeEps * 4) * (sharedEdgeEps * 4)

	lx, ly, lz := float64(pLeft.X-v0.X), float64(pLeft.Y-v0.Y), float64(pLeft.Z-v0.Z)
	t0 = (lx*ex + ly*ey + lz*ez) / edgeLenSq
	dlx, dly, dlz := lx-t0*ex, ly-t0*ey, lz-t0*ez
	if dlx*dlx+dly*dly+dlz*dlz > lineTolSq {
		return 0, 0, false
	}

	rx, ry, rz := float64(pRight.X-v0.X), float64(pRight.Y-v0.Y), float64(pRight.Z-v0.Z)
	t1 = (rx*ex + ry*ey + rz*ez) / edgeLenSq
	drx, dry, drz := rx-t1*ex, ry-t1*ey, rz-t1*ez
	if drx*drx+dry*dry+drz*drz > lineTolSq {
		return 0, 0, false
	}

	if t0 > t1 {
		t0, t1 = t1, t0
	}
	if t1 <= -1e-3 || t0 >= 1+1e-3 {
		return 0, 0, false
	}
	if t0 < 0 {
		t0 = 0
	}
	if t1 > 1 {
		t1 = 1
	}
	if t1-t0 <= 1e-4 {
		return 0, 0, false
	}
	return t0, t1, true
}

func lerpVec3(a, b math3d.Vec3, t float64) math3d.Vec3 {
	f := float32(t)
	return math3d.Vec3{
		X: a.X + (b.X-a.X)*f,
		Y: a.Y + (b.Y-a.Y)*f,
		Z: a.Z + (b.Z-a.Z)*f,
	}
}

func emitUncoveredBoundarySegments3D(dst []NavBoundarySegment, v0, v1, center math3d.Vec3, radiusSq float64, intervals [][2]float64) []NavBoundarySegment {
	if len(intervals) == 0 {
		return append(dst, NavBoundarySegment{A: v0, B: v1})
	}
	for i := 1; i < len(intervals); i++ {
		cur := intervals[i]
		j := i - 1
		for j >= 0 && intervals[j][0] > cur[0] {
			intervals[j+1] = intervals[j]
			j--
		}
		intervals[j+1] = cur
	}
	curT := 0.0
	for i := range intervals {
		iv := intervals[i]
		if iv[0]-curT > 1e-4 {
			subA := lerpVec3(v0, v1, curT)
			subB := lerpVec3(v0, v1, iv[0])
			if distXZSq(subA, subB) > 1e-8 && distXZSqPointToSegment3D(center, subA, subB) <= radiusSq {
				dst = append(dst, NavBoundarySegment{A: subA, B: subB})
			}
		}
		if iv[1] > curT {
			curT = iv[1]
		}
	}
	if 1.0-curT > 1e-4 {
		subA := lerpVec3(v0, v1, curT)
		if distXZSq(subA, v1) > 1e-8 && distXZSqPointToSegment3D(center, subA, v1) <= radiusSq {
			dst = append(dst, NavBoundarySegment{A: subA, B: v1})
		}
	}
	return dst
}

func (nm *NavMesh) collectBoundarySegments(startRef NavPolyRef, center math3d.Vec3, radius float64, filter NavFilter, scratch *navBoundaryScratch, dst []NavBoundarySegment) []NavBoundarySegment {
	dst = dst[:0]
	if !nm.validRef(startRef) || !(radius > 0) || math.IsInf(radius, 0) || !isFiniteVec3(center) {
		return dst
	}
	radiusSq := radius * radius
	scratch.queue = append(scratch.queue[:0], startRef)
	scratch.visited = append(scratch.visited[:0], startRef)

	for head := 0; head < len(scratch.queue); head++ {
		cur := scratch.queue[head]
		poly := &nm.Polys[cur.Poly]
		if aabbDistXZSq3D(poly.Bounds, center) > radiusSq {
			continue
		}
		verts := poly.Vertices
		nv := len(verts)
		for ei := range nv {
			v0 := verts[ei]
			v1 := verts[(ei+1)%nv]
			if distXZSq(v0, v1) <= 1e-12 {
				continue
			}
			if distXZSqPointToSegment3D(center, v0, v1) > radiusSq {
				continue
			}
			scratch.intervals = scratch.intervals[:0]
			for _, link := range poly.Links {
				if link.OffMesh {
					continue
				}
				nb := &nm.Polys[link.Neighbor]
				if !filter.Allows(nb.Area, nb.Flags) {
					continue
				}
				if t0, t1, ok := portalIntervalOnEdge3D(v0, v1, link.Left, link.Right); ok {
					scratch.intervals = append(scratch.intervals, [2]float64{t0, t1})
				}
			}
			dst = emitUncoveredBoundarySegments3D(dst, v0, v1, center, radiusSq, scratch.intervals)
		}
		for _, link := range poly.Links {
			if len(scratch.visited) >= maxBoundarySearchPolys3D {
				break
			}
			if link.OffMesh {
				continue
			}
			nb := &nm.Polys[link.Neighbor]
			if !filter.Allows(nb.Area, nb.Flags) {
				continue
			}
			if aabbDistXZSq3D(nb.Bounds, center) > radiusSq {
				continue
			}
			nbRef := plainPolyRef(link.Neighbor)
			if slices.Contains(scratch.visited, nbRef) {
				continue
			}
			scratch.visited = append(scratch.visited, nbRef)
			scratch.queue = append(scratch.queue, nbRef)
		}
	}
	return dst
}

func (nm *NavMesh) stepSurface(curRef NavPolyRef, nextPos math3d.Vec3, preferRef NavPolyRef, filter NavFilter) (NavPolyRef, math3d.Vec3) {
	if !nm.validRef(curRef) {
		return curRef, nextPos
	}
	poly := &nm.Polys[curRef.Poly]
	if poly.ContainsXZ(nextPos.X, nextPos.Z) {
		nextPos.Y = poly.HeightAt(nextPos.X, nextPos.Z)
		return curRef, nextPos
	}
	if preferRef.Valid() && nm.allowsRef(preferRef, filter) {
		pPoly := &nm.Polys[preferRef.Poly]
		if pPoly.ContainsXZ(nextPos.X, nextPos.Z) {
			nextPos.Y = pPoly.HeightAt(nextPos.X, nextPos.Z)
			return preferRef, nextPos
		}
	}
	for _, link := range poly.Links {
		if link.OffMesh {
			continue
		}
		nb := &nm.Polys[link.Neighbor]
		if !filter.Allows(nb.Area, nb.Flags) {
			continue
		}
		if nb.ContainsXZ(nextPos.X, nextPos.Z) {
			nextPos.Y = nb.HeightAt(nextPos.X, nextPos.Z)
			return plainPolyRef(link.Neighbor), nextPos
		}
	}
	bestRef := curRef
	bestPt := closestPointOnNavPoly(poly, nextPos)
	bestDistSq := distXZSq(nextPos, bestPt)
	for _, link := range poly.Links {
		if link.OffMesh {
			continue
		}
		nb := &nm.Polys[link.Neighbor]
		if !filter.Allows(nb.Area, nb.Flags) {
			continue
		}
		cp := closestPointOnNavPoly(nb, nextPos)
		d2 := distXZSq(nextPos, cp)
		nbRef := plainPolyRef(link.Neighbor)
		better := d2 < bestDistSq-1e-10
		if !better && nbRef == preferRef && math.Abs(float64(d2-bestDistSq)) <= 1e-10 {
			better = true
		}
		if better {
			bestDistSq = d2
			bestRef = nbRef
			bestPt = cp
		}
	}
	bestPt.Y = nm.Polys[bestRef.Poly].HeightAt(bestPt.X, bestPt.Z)
	return bestRef, bestPt
}

// --- *TiledNavMesh implementation of navAgentMesh ---

func (tm *TiledNavMesh) isEmpty() bool {
	return tm == nil || tm.polyCount == 0
}

func (tm *TiledNavMesh) isTiled() bool { return true }

func (tm *TiledNavMesh) tileVersion(coord world3d.ChunkCoord) uint64 { return tm.TileVersion(coord) }

func (tm *TiledNavMesh) hasTile(coord world3d.ChunkCoord) bool { return tm.HasTile(coord) }

func (tm *TiledNavMesh) validRef(ref NavPolyRef) bool {
	_, p := tm.resolveRef(ref)
	return p != nil
}

func (tm *TiledNavMesh) allowsRef(ref NavPolyRef, filter NavFilter) bool {
	_, p := tm.resolveRef(ref)
	return p != nil && filter.Allows(p.Area, p.Flags)
}

func (tm *TiledNavMesh) containsRefXZ(ref NavPolyRef, x, z float32) bool {
	_, p := tm.resolveRef(ref)
	return p != nil && p.ContainsXZ(x, z)
}

func (tm *TiledNavMesh) containsRef3D(ref NavPolyRef, p math3d.Vec3) bool {
	_, poly := tm.resolveRef(ref)
	if poly == nil || !poly.ContainsXZ(p.X, p.Z) {
		return false
	}
	dy := float32(math.Abs(float64(p.Y - poly.HeightAt(p.X, p.Z))))
	return dy <= tm.verticalTol()
}

func (tm *TiledNavMesh) heightAtRef(ref NavPolyRef, x, z, fallbackY float32) float32 {
	_, poly := tm.resolveRef(ref)
	if poly == nil {
		return fallbackY
	}
	return poly.HeightAt(x, z)
}

func (tm *TiledNavMesh) closestPointOnRef(ref NavPolyRef, p math3d.Vec3) math3d.Vec3 {
	_, poly := tm.resolveRef(ref)
	if poly == nil {
		return p
	}
	return closestPointOnNavPoly(poly, p)
}

func (tm *TiledNavMesh) findPolyRef(p math3d.Vec3, filter NavFilter) (NavPolyRef, bool) {
	if tm == nil {
		return NavPolyRef{}, false
	}
	return tm.FindPolygonWithFilter(p, filter)
}

func (tm *TiledNavMesh) nearestPolyRef(p math3d.Vec3, filter NavFilter) (NavPolyRef, math3d.Vec3, bool) {
	if tm == nil {
		return NavPolyRef{}, math3d.Vec3{}, false
	}
	return tm.NearestPolygonWithFilter(p, filter)
}

func (tm *TiledNavMesh) nearestPointRef(p, extent math3d.Vec3, filter NavFilter) (NavPolyRef, math3d.Vec3, bool) {
	if tm == nil {
		return NavPolyRef{}, math3d.Vec3{}, false
	}
	clamped, ref, ok := tm.NearestPointWithFilter(p, extent, filter)
	if !ok {
		return NavPolyRef{}, math3d.Vec3{}, false
	}
	return ref, clamped, true
}

func (tm *TiledNavMesh) makeAgentPortal(from NavPolyRef, tl tiledLink3D) (navAgentPortal, bool) {
	if tl.toSlot < 0 || int(tl.toSlot) >= len(tm.slots) {
		return navAgentPortal{}, false
	}
	dst := tm.slots[tl.toSlot]
	if dst == nil || tl.toPoly < 0 || int(tl.toPoly) >= len(dst.polys) {
		return navAgentPortal{}, false
	}
	ap := navAgentPortal{
		from:    from,
		to:      NavPolyRef{Tile: dst.coord, Poly: tl.toPoly, Salt: dst.salt},
		left:    tl.left,
		right:   tl.right,
		endPos:  tl.endPos,
		flags:   tl.flags,
		linkID:  tl.linkID,
		offMesh: tl.offMesh,
	}
	if tl.offMesh {
		ap.radius, ap.area, _, ap.userData = tm.offMeshMeta(tl)
	}
	return ap, true
}

func (tm *TiledNavMesh) appendNeighborPortals(ref NavPolyRef, dst []navAgentPortal) []navAgentPortal {
	slot, poly := tm.resolveRef(ref)
	if poly == nil || int(ref.Poly) >= len(slot.polyLinks) {
		return dst
	}
	for _, lid := range slot.polyLinks[ref.Poly] {
		if ap, ok := tm.makeAgentPortal(ref, slot.links[lid]); ok {
			dst = append(dst, ap)
		}
	}
	return dst
}

func (tm *TiledNavMesh) portalBetween(from, to NavPolyRef) (navAgentPortal, bool) {
	slot, poly := tm.resolveRef(from)
	if poly == nil || int(from.Poly) >= len(slot.polyLinks) {
		return navAgentPortal{}, false
	}
	for _, lid := range slot.polyLinks[from.Poly] {
		tl := slot.links[lid]
		if tl.offMesh {
			continue
		}
		if ap, ok := tm.makeAgentPortal(from, tl); ok && ap.to == to {
			return ap, true
		}
	}
	return navAgentPortal{}, false
}

func (tm *TiledNavMesh) raycastSurface(start, target math3d.Vec3, filter NavFilter) (math3d.Vec3, bool) {
	if tm == nil {
		return start, true
	}
	hit, blocked := tm.RaycastWithFilter(start, target, filter)
	return hit.Point, blocked
}

func (tm *TiledNavMesh) findCorridorRefs(start, goal math3d.Vec3, filter NavFilter, allowPartial bool) ([]NavPolyRef, []navAgentPortal, math3d.Vec3, bool, bool) {
	if tm == nil {
		return nil, nil, math3d.Vec3{}, false, false
	}
	res, chain, endPt := tm.findPathRaw(start, goal, filter, pathfind.PathOptions{AllowPartial: allowPartial}, false)
	if !res.Found || len(res.Corridor) == 0 {
		return nil, nil, math3d.Vec3{}, false, false
	}
	portals := make([]navAgentPortal, len(chain))
	for i, tl := range chain {
		ap, ok := tm.makeAgentPortal(res.Corridor[i], tl)
		if !ok {
			return nil, nil, math3d.Vec3{}, false, false
		}
		portals[i] = ap
	}
	return res.Corridor, portals, endPt, res.Partial, true
}

func (tm *TiledNavMesh) finalizeAgentCorridor(start, end math3d.Vec3, corridor []NavPolyRef, portals []navAgentPortal, filter NavFilter) []math3d.Vec3 {
	polyPtrs := make([]*NavPoly, len(corridor))
	for i, ref := range corridor {
		_, p := tm.resolveRef(ref)
		if p == nil {
			return nil
		}
		polyPtrs[i] = p
	}
	chain := make([]tiledLink3D, len(portals))
	for i, p := range portals {
		chain[i] = tiledLink3D{
			left:    p.left,
			right:   p.right,
			endPos:  p.endPos,
			flags:   p.flags,
			linkID:  p.linkID,
			offMesh: p.offMesh,
		}
	}
	path, _, _ := tm.finalizeTiledCorridor3D(nil, nil, nil, corridor, polyPtrs, chain, start, end, filter, nil)
	return path
}

func (tm *TiledNavMesh) watchCorridor(tiles []world3d.ChunkCoord, fn func(NavTileChange)) NavPathWatchID {
	if tm == nil {
		return 0
	}
	return tm.WatchPath(tiles, fn)
}

func (tm *TiledNavMesh) unwatchCorridor(id NavPathWatchID) {
	if tm != nil && id != 0 {
		tm.UnwatchPath(id)
	}
}

func (tm *TiledNavMesh) collectBoundarySegments(startRef NavPolyRef, center math3d.Vec3, radius float64, filter NavFilter, scratch *navBoundaryScratch, dst []NavBoundarySegment) []NavBoundarySegment {
	dst = dst[:0]
	if tm == nil || !(radius > 0) || math.IsInf(radius, 0) || !isFiniteVec3(center) {
		return dst
	}
	if _, poly := tm.resolveRef(startRef); poly == nil {
		return dst
	}
	radiusSq := radius * radius
	scratch.queue = append(scratch.queue[:0], startRef)
	scratch.visited = append(scratch.visited[:0], startRef)

	for head := 0; head < len(scratch.queue); head++ {
		cur := scratch.queue[head]
		slot, poly := tm.resolveRef(cur)
		if poly == nil || int(cur.Poly) >= len(slot.polyLinks) {
			continue
		}
		if aabbDistXZSq3D(poly.Bounds, center) > radiusSq {
			continue
		}
		verts := poly.Vertices
		nv := len(verts)
		linkIDs := slot.polyLinks[cur.Poly]
		for ei := range nv {
			v0 := verts[ei]
			v1 := verts[(ei+1)%nv]
			if distXZSq(v0, v1) <= 1e-12 {
				continue
			}
			if distXZSqPointToSegment3D(center, v0, v1) > radiusSq {
				continue
			}
			scratch.intervals = scratch.intervals[:0]
			for _, lid := range linkIDs {
				tl := slot.links[lid]
				if tl.offMesh || tl.toSlot < 0 || int(tl.toSlot) >= len(tm.slots) {
					continue
				}
				dstSlot := tm.slots[tl.toSlot]
				if dstSlot == nil || tl.toPoly < 0 || int(tl.toPoly) >= len(dstSlot.polys) {
					continue
				}
				nb := &dstSlot.polys[tl.toPoly]
				if !filter.Allows(nb.Area, nb.Flags) {
					continue
				}
				if t0, t1, ok := portalIntervalOnEdge3D(v0, v1, tl.left, tl.right); ok {
					scratch.intervals = append(scratch.intervals, [2]float64{t0, t1})
				}
			}
			dst = emitUncoveredBoundarySegments3D(dst, v0, v1, center, radiusSq, scratch.intervals)
		}
		for _, lid := range linkIDs {
			if len(scratch.visited) >= maxBoundarySearchPolys3D {
				break
			}
			tl := slot.links[lid]
			if tl.offMesh || tl.toSlot < 0 || int(tl.toSlot) >= len(tm.slots) {
				continue
			}
			dstSlot := tm.slots[tl.toSlot]
			if dstSlot == nil || tl.toPoly < 0 || int(tl.toPoly) >= len(dstSlot.polys) {
				continue
			}
			nb := &dstSlot.polys[tl.toPoly]
			if !filter.Allows(nb.Area, nb.Flags) {
				continue
			}
			if aabbDistXZSq3D(nb.Bounds, center) > radiusSq {
				continue
			}
			nbRef := NavPolyRef{Tile: dstSlot.coord, Poly: tl.toPoly, Salt: dstSlot.salt}
			if slices.Contains(scratch.visited, nbRef) {
				continue
			}
			scratch.visited = append(scratch.visited, nbRef)
			scratch.queue = append(scratch.queue, nbRef)
		}
	}
	return dst
}

func (tm *TiledNavMesh) stepSurface(curRef NavPolyRef, nextPos math3d.Vec3, preferRef NavPolyRef, filter NavFilter) (NavPolyRef, math3d.Vec3) {
	if tm == nil {
		return curRef, nextPos
	}
	slot, poly := tm.resolveRef(curRef)
	if poly == nil {
		return curRef, nextPos
	}
	if poly.ContainsXZ(nextPos.X, nextPos.Z) {
		nextPos.Y = poly.HeightAt(nextPos.X, nextPos.Z)
		return curRef, nextPos
	}
	if preferRef.Valid() {
		if _, pPoly := tm.resolveRef(preferRef); pPoly != nil && filter.Allows(pPoly.Area, pPoly.Flags) && pPoly.ContainsXZ(nextPos.X, nextPos.Z) {
			nextPos.Y = pPoly.HeightAt(nextPos.X, nextPos.Z)
			return preferRef, nextPos
		}
	}
	if int(curRef.Poly) < len(slot.polyLinks) {
		for _, lid := range slot.polyLinks[curRef.Poly] {
			tl := slot.links[lid]
			if tl.offMesh || tl.toSlot < 0 || int(tl.toSlot) >= len(tm.slots) {
				continue
			}
			dstSlot := tm.slots[tl.toSlot]
			if dstSlot == nil || tl.toPoly < 0 || int(tl.toPoly) >= len(dstSlot.polys) {
				continue
			}
			nb := &dstSlot.polys[tl.toPoly]
			if !filter.Allows(nb.Area, nb.Flags) {
				continue
			}
			if nb.ContainsXZ(nextPos.X, nextPos.Z) {
				nextPos.Y = nb.HeightAt(nextPos.X, nextPos.Z)
				return NavPolyRef{Tile: dstSlot.coord, Poly: tl.toPoly, Salt: dstSlot.salt}, nextPos
			}
		}
	}
	bestRef := curRef
	bestPoly := poly
	bestPt := closestPointOnNavPoly(poly, nextPos)
	bestDistSq := distXZSq(nextPos, bestPt)
	if int(curRef.Poly) < len(slot.polyLinks) {
		for _, lid := range slot.polyLinks[curRef.Poly] {
			tl := slot.links[lid]
			if tl.offMesh || tl.toSlot < 0 || int(tl.toSlot) >= len(tm.slots) {
				continue
			}
			dstSlot := tm.slots[tl.toSlot]
			if dstSlot == nil || tl.toPoly < 0 || int(tl.toPoly) >= len(dstSlot.polys) {
				continue
			}
			nb := &dstSlot.polys[tl.toPoly]
			if !filter.Allows(nb.Area, nb.Flags) {
				continue
			}
			cp := closestPointOnNavPoly(nb, nextPos)
			d2 := distXZSq(nextPos, cp)
			nbRef := NavPolyRef{Tile: dstSlot.coord, Poly: tl.toPoly, Salt: dstSlot.salt}
			better := d2 < bestDistSq-1e-10
			if !better && nbRef == preferRef && math.Abs(float64(d2-bestDistSq)) <= 1e-10 {
				better = true
			}
			if better {
				bestDistSq = d2
				bestRef = nbRef
				bestPoly = nb
				bestPt = cp
			}
		}
	}
	bestPt.Y = bestPoly.HeightAt(bestPt.X, bestPt.Z)
	return bestRef, bestPt
}

// --- Shared zero-allocation 3D XZ-funnel helper over []navAgentPortal ---

// nextAgentFunnelCorner returns the first visible XZ funnel corner from pos along portals toward
// goal without allocating. isGoal is true when the returned corner is goal with straight line of sight.
// offMeshIdx is the index into portals if the returned corner is an off-mesh link entry, or -1.
func nextAgentFunnelCorner(pos, goal math3d.Vec3, portals []navAgentPortal) (corner math3d.Vec3, isGoal bool, offMeshIdx int) {
	return nextAgentFunnelCornerInset(pos, goal, portals, 0)
}

// nextAgentFunnelCornerInset is nextAgentFunnelCorner with each intermediate shared-edge portal
// shrunk inward from both endpoints by min(clearance, 0.45*portalWidthXZ) so agents with physical
// radius steer around doorway jambs and reflex wall corners instead of aiming directly at vertices.
func nextAgentFunnelCornerInset(pos, goal math3d.Vec3, portals []navAgentPortal, clearance float64) (corner math3d.Vec3, isGoal bool, offMeshIdx int) {
	if len(portals) == 0 {
		return goal, true, -1
	}
	if portals[0].offMesh {
		return portals[0].left, false, 0
	}

	endPt := goal
	endIsGoal := true
	endOffMesh := -1
	segLen := len(portals)
	for i := range portals {
		if portals[i].offMesh {
			endPt = portals[i].left
			endIsGoal = false
			endOffMesh = i
			segLen = i
			break
		}
	}

	m := segLen + 2
	const cornerEpsSq float32 = 1e-6 // 1e-3 world units on XZ
	portalApex := pos
	leftPt := pos
	rightPt := pos
	apexIdx, leftIdx, rightIdx := 0, 0, 0

	for i := 1; i < m; i++ {
		var left, right math3d.Vec3
		if i <= segLen {
			left = portals[i-1].left
			right = portals[i-1].right
			if clearance > 0 {
				dx := float64(right.X - left.X)
				dz := float64(right.Z - left.Z)
				if l := math.Hypot(dx, dz); l > 1e-6 {
					t := min(clearance, l*0.45) / l
					newL := lerpVec3(left, right, t)
					newR := lerpVec3(right, left, t)
					left, right = newL, newR
				}
			}
		} else {
			left = endPt
			right = endPt
		}

		if triArea2(portalApex, rightPt, right) <= 0 {
			if sameXZ(portalApex, rightPt) || sameXZ(portalApex, leftPt) || triArea2(portalApex, leftPt, right) > 0 {
				rightPt = right
				rightIdx = i
			} else {
				if distXZSq(pos, leftPt) > cornerEpsSq {
					return leftPt, false, -1
				}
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
				if distXZSq(pos, rightPt) > cornerEpsSq {
					return rightPt, false, -1
				}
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

	return endPt, endIsGoal, endOffMesh
}
