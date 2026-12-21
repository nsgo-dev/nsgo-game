package pathfind

import (
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo/core"
)

// NavBoundarySegment is a 2D line segment along an impassable boundary edge of a NavMesh
// or TiledNavMesh (either an outer mesh edge or an edge bordering a polygon excluded by the
// agent's NavFilter).
type NavBoundarySegment struct {
	A, B core.Point
}

type navBoundaryScratch struct {
	queue     []NavPolyRef
	visited   []NavPolyRef
	intervals [][2]float64
}

type navAgentPortal struct {
	from     NavPolyRef
	to       NavPolyRef
	left     vec2
	right    vec2
	endPos   vec2
	flags    uint32
	linkID   int
	offMesh  bool
	radius   float32
	area     NavArea
	userData any
}

// navAgentMesh is the minimal navigation surface satisfied by both NavMesh and
// TiledNavMesh so NavAgent can maintain salted NavPolyRef corridors, perform
// local repairs, slide along boundaries, and react to per-tile updates.
type navAgentMesh interface {
	isEmpty() bool
	isTiled() bool
	Revision() uint64
	tileVersion(coord NavTileCoord) uint64
	hasTile(coord NavTileCoord) bool
	validRef(ref NavPolyRef) bool
	allowsRef(ref NavPolyRef, filter NavFilter) bool
	containsRef(ref NavPolyRef, p vec2) bool
	closestPointOnRef(ref NavPolyRef, p vec2) vec2
	findPolyRef(p vec2, filter NavFilter) (NavPolyRef, bool)
	nearestPolyRef(p vec2, filter NavFilter) (NavPolyRef, vec2, bool)
	nearestPointRef(p, extent vec2, filter NavFilter) (NavPolyRef, vec2, bool)
	appendNeighborPortals(ref NavPolyRef, dst []navAgentPortal) []navAgentPortal
	portalBetween(from, to NavPolyRef) (navAgentPortal, bool)
	raycastSurface(start, target vec2, filter NavFilter) (vec2, bool)
	findCorridorRefs(start, goal vec2, filter NavFilter, allowPartial bool) (corridor []NavPolyRef, portals []navAgentPortal, endPt vec2, partial bool, ok bool)
	finalizeAgentCorridor(start, end vec2, corridor []NavPolyRef, portals []navAgentPortal, filter NavFilter, post NavPathOptions) []core.Point
	watchCorridor(tiles []NavTileCoord, fn func(NavTileChange)) NavPathWatchID
	unwatchCorridor(id NavPathWatchID)
	collectBoundarySegments(startRef NavPolyRef, center vec2, radius float64, filter NavFilter, scratch *navBoundaryScratch, dst []NavBoundarySegment) []NavBoundarySegment
	stepSurface(curRef NavPolyRef, nextPos vec2, preferRef NavPolyRef, filter NavFilter) (endRef NavPolyRef, endPos vec2)
}

func plainPolyRef(idx int) NavPolyRef {
	return NavPolyRef{Poly: int32(idx), Salt: 1}
}

// --- *NavMesh implementation of navAgentMesh ---

func (m *NavMesh) isEmpty() bool {
	return m == nil || len(m.polys) == 0
}

func (m *NavMesh) isTiled() bool { return false }

func (m *NavMesh) tileVersion(NavTileCoord) uint64 { return 0 }

func (m *NavMesh) hasTile(NavTileCoord) bool { return true }

func (m *NavMesh) validRef(ref NavPolyRef) bool {
	return m != nil && ref.Salt == 1 && ref.Poly >= 0 && int(ref.Poly) < len(m.polys)
}

func (m *NavMesh) allowsRef(ref NavPolyRef, filter NavFilter) bool {
	if !m.validRef(ref) {
		return false
	}
	p := &m.polys[ref.Poly]
	return filter.Allows(p.area, p.flags)
}

func (m *NavMesh) containsRef(ref NavPolyRef, p vec2) bool {
	if !m.validRef(ref) {
		return false
	}
	return polyContains(&m.polys[ref.Poly], p)
}

func (m *NavMesh) closestPointOnRef(ref NavPolyRef, p vec2) vec2 {
	if !m.validRef(ref) {
		return p
	}
	return closestPointInPoly(&m.polys[ref.Poly], p)
}

func (m *NavMesh) findPolyRef(p vec2, filter NavFilter) (NavPolyRef, bool) {
	if m == nil {
		return NavPolyRef{}, false
	}
	idx := m.FindPolygonWithFilter(toPoint(p), filter)
	if idx < 0 {
		return NavPolyRef{}, false
	}
	return plainPolyRef(idx), true
}

func (m *NavMesh) nearestPolyRef(p vec2, filter NavFilter) (NavPolyRef, vec2, bool) {
	if m == nil {
		return NavPolyRef{}, vec2{}, false
	}
	idx, clamped, ok := m.NearestPolygonWithFilter(toPoint(p), filter)
	if !ok {
		return NavPolyRef{}, vec2{}, false
	}
	return plainPolyRef(idx), toVec2(clamped), true
}

func (m *NavMesh) nearestPointRef(p, extent vec2, filter NavFilter) (NavPolyRef, vec2, bool) {
	if m == nil {
		return NavPolyRef{}, vec2{}, false
	}
	clamped, idx, ok := m.NearestPointWithFilter(toPoint(p), toPoint(extent), filter)
	if !ok {
		return NavPolyRef{}, vec2{}, false
	}
	return plainPolyRef(idx), toVec2(clamped), true
}

func (m *NavMesh) makeAgentPortal(p navPortal) navAgentPortal {
	ap := navAgentPortal{
		from:    plainPolyRef(p.fromPoly),
		to:      plainPolyRef(p.toPoly),
		left:    p.left,
		right:   p.right,
		endPos:  p.endPos,
		flags:   p.flags,
		linkID:  p.linkID,
		offMesh: p.offMesh,
	}
	if p.offMesh {
		ap.radius, ap.area, _, ap.userData = m.offMeshMeta(p)
	}
	return ap
}

func (m *NavMesh) appendNeighborPortals(ref NavPolyRef, dst []navAgentPortal) []navAgentPortal {
	if !m.validRef(ref) {
		return dst
	}
	for _, pid := range m.polys[ref.Poly].outPortals {
		dst = append(dst, m.makeAgentPortal(m.portals[pid]))
	}
	return dst
}

func (m *NavMesh) portalBetween(from, to NavPolyRef) (navAgentPortal, bool) {
	if !m.validRef(from) || !m.validRef(to) {
		return navAgentPortal{}, false
	}
	for _, pid := range m.polys[from.Poly].outPortals {
		p := m.portals[pid]
		if !p.offMesh && p.toPoly == int(to.Poly) {
			return m.makeAgentPortal(p), true
		}
	}
	return navAgentPortal{}, false
}

func (m *NavMesh) raycastSurface(start, target vec2, filter NavFilter) (vec2, bool) {
	if m == nil {
		return start, true
	}
	hit, blocked := m.RaycastWithFilter(toPoint(start), toPoint(target), filter)
	return toVec2(hit.Point), blocked
}

func (m *NavMesh) findCorridorRefs(start, goal vec2, filter NavFilter, _ bool) ([]NavPolyRef, []navAgentPortal, vec2, bool, bool) {
	if m == nil {
		return nil, nil, vec2{}, false, false
	}
	polys, portalIDs, ok := m.findCorridorWithFilter(start, goal, filter)
	if !ok {
		return nil, nil, vec2{}, false, false
	}
	corridor := make([]NavPolyRef, len(polys))
	for i, idx := range polys {
		corridor[i] = plainPolyRef(idx)
	}
	portals := make([]navAgentPortal, len(portalIDs))
	for i, pid := range portalIDs {
		portals[i] = m.makeAgentPortal(m.portals[pid])
	}
	return corridor, portals, goal, false, true
}

func (m *NavMesh) finalizeAgentCorridor(start, end vec2, corridor []NavPolyRef, portals []navAgentPortal, filter NavFilter, post NavPathOptions) []core.Point {
	if !post.IsZero() {
		return m.finalizeAgentCorridorWithOptions(start, end, corridor, portals, filter, post)
	}
	return finalizeAgentPortals2D(start, end, portals)
}

func (m *NavMesh) watchCorridor([]NavTileCoord, func(NavTileChange)) NavPathWatchID { return 0 }

func (m *NavMesh) unwatchCorridor(NavPathWatchID) {}

const maxBoundarySearchPolys = 64

func boundaryAABBDistSq2D(minX, minY, maxX, maxY float64, p vec2) float64 {
	var dx, dy float64
	if p.x < minX {
		dx = minX - p.x
	} else if p.x > maxX {
		dx = p.x - maxX
	}
	if p.y < minY {
		dy = minY - p.y
	} else if p.y > maxY {
		dy = p.y - maxY
	}
	return dx*dx + dy*dy
}

func distSqPointToSegment2D(p, a, b vec2) float64 {
	return distSq(p, closestPointOnSegment(p, a, b))
}

func portalIntervalOnEdge2D(v0, edge vec2, edgeLen, edgeLenSq float64, pLeft, pRight vec2) (t0, t1 float64, ok bool) {
	const lineTol = 2e-3
	ux := edge.x / edgeLen
	uy := edge.y / edgeLen
	dL := math.Abs((pLeft.x-v0.x)*uy - (pLeft.y-v0.y)*ux)
	if dL > lineTol {
		return 0, 0, false
	}
	dR := math.Abs((pRight.x-v0.x)*uy - (pRight.y-v0.y)*ux)
	if dR > lineTol {
		return 0, 0, false
	}
	t0 = ((pLeft.x-v0.x)*edge.x + (pLeft.y-v0.y)*edge.y) / edgeLenSq
	t1 = ((pRight.x-v0.x)*edge.x + (pRight.y-v0.y)*edge.y) / edgeLenSq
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

func emitUncoveredBoundarySegments2D(dst []NavBoundarySegment, v0, v1, edge, center vec2, radiusSq float64, intervals [][2]float64) []NavBoundarySegment {
	if len(intervals) == 0 {
		return append(dst, NavBoundarySegment{A: toPoint(v0), B: toPoint(v1)})
	}
	// Insertion sort intervals by start parameter t0.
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
			subA := v0.add(edge.scale(curT))
			subB := v0.add(edge.scale(iv[0]))
			if distSq(subA, subB) > 1e-8 && distSqPointToSegment2D(center, subA, subB) <= radiusSq {
				dst = append(dst, NavBoundarySegment{A: toPoint(subA), B: toPoint(subB)})
			}
		}
		if iv[1] > curT {
			curT = iv[1]
		}
	}
	if 1.0-curT > 1e-4 {
		subA := v0.add(edge.scale(curT))
		if distSq(subA, v1) > 1e-8 && distSqPointToSegment2D(center, subA, v1) <= radiusSq {
			dst = append(dst, NavBoundarySegment{A: toPoint(subA), B: toPoint(v1)})
		}
	}
	return dst
}

func (m *NavMesh) collectBoundarySegments(startRef NavPolyRef, center vec2, radius float64, filter NavFilter, scratch *navBoundaryScratch, dst []NavBoundarySegment) []NavBoundarySegment {
	dst = dst[:0]
	if !m.validRef(startRef) || !(radius > 0) || math.IsInf(radius, 0) || !isFiniteVec2(center) {
		return dst
	}
	radiusSq := radius * radius
	scratch.queue = append(scratch.queue[:0], startRef)
	scratch.visited = append(scratch.visited[:0], startRef)

	for head := 0; head < len(scratch.queue); head++ {
		cur := scratch.queue[head]
		poly := &m.polys[cur.Poly]
		if boundaryAABBDistSq2D(poly.minX, poly.minY, poly.maxX, poly.maxY, center) > radiusSq {
			continue
		}
		verts := poly.verts
		nv := len(verts)
		for ei := range nv {
			v0 := verts[ei]
			v1 := verts[(ei+1)%nv]
			edge := v1.sub(v0)
			edgeLenSq := edge.lenSq()
			if edgeLenSq <= 1e-12 {
				continue
			}
			if distSqPointToSegment2D(center, v0, v1) > radiusSq {
				continue
			}
			edgeLen := math.Sqrt(edgeLenSq)
			scratch.intervals = scratch.intervals[:0]
			for _, pid := range poly.outPortals {
				p := m.portals[pid]
				if p.offMesh {
					continue
				}
				nb := &m.polys[p.toPoly]
				if !filter.Allows(nb.area, nb.flags) {
					continue
				}
				if t0, t1, ok := portalIntervalOnEdge2D(v0, edge, edgeLen, edgeLenSq, p.left, p.right); ok {
					scratch.intervals = append(scratch.intervals, [2]float64{t0, t1})
				}
			}
			dst = emitUncoveredBoundarySegments2D(dst, v0, v1, edge, center, radiusSq, scratch.intervals)
		}
		for _, pid := range poly.outPortals {
			if len(scratch.visited) >= maxBoundarySearchPolys {
				break
			}
			p := m.portals[pid]
			if p.offMesh {
				continue
			}
			nb := &m.polys[p.toPoly]
			if !filter.Allows(nb.area, nb.flags) {
				continue
			}
			if boundaryAABBDistSq2D(nb.minX, nb.minY, nb.maxX, nb.maxY, center) > radiusSq {
				continue
			}
			nbRef := plainPolyRef(p.toPoly)
			if slices.Contains(scratch.visited, nbRef) {
				continue
			}
			scratch.visited = append(scratch.visited, nbRef)
			scratch.queue = append(scratch.queue, nbRef)
		}
	}
	return dst
}

func (m *NavMesh) stepSurface(curRef NavPolyRef, nextPos vec2, preferRef NavPolyRef, filter NavFilter) (NavPolyRef, vec2) {
	if !m.validRef(curRef) {
		return curRef, nextPos
	}
	poly := &m.polys[curRef.Poly]
	if polyContains(poly, nextPos) {
		return curRef, nextPos
	}
	// Check preferred neighbor first (typically corridor[1]).
	if preferRef.Valid() && m.allowsRef(preferRef, filter) && polyContains(&m.polys[preferRef.Poly], nextPos) {
		return preferRef, nextPos
	}
	// Check all shared-edge traversable neighbors.
	for _, pid := range poly.outPortals {
		p := m.portals[pid]
		if p.offMesh {
			continue
		}
		nb := &m.polys[p.toPoly]
		if !filter.Allows(nb.area, nb.flags) {
			continue
		}
		if polyContains(nb, nextPos) {
			return plainPolyRef(p.toPoly), nextPos
		}
	}
	// Clamp to closest point on curPoly or its traversable shared-edge neighbors.
	bestRef := curRef
	bestPt := closestPointInPoly(poly, nextPos)
	bestDistSq := distSq(nextPos, bestPt)
	for _, pid := range poly.outPortals {
		p := m.portals[pid]
		if p.offMesh {
			continue
		}
		nb := &m.polys[p.toPoly]
		if !filter.Allows(nb.area, nb.flags) {
			continue
		}
		cp := closestPointInPoly(nb, nextPos)
		d2 := distSq(nextPos, cp)
		nbRef := plainPolyRef(p.toPoly)
		better := d2 < bestDistSq-1e-10
		if !better && nbRef == preferRef && math.Abs(d2-bestDistSq) <= 1e-10 {
			better = true
		}
		if better {
			bestDistSq = d2
			bestRef = nbRef
			bestPt = cp
		}
	}
	return bestRef, bestPt
}

// --- *TiledNavMesh implementation of navAgentMesh ---

func (tm *TiledNavMesh) isEmpty() bool {
	return tm == nil || tm.polyCount == 0
}

func (tm *TiledNavMesh) isTiled() bool { return true }

func (tm *TiledNavMesh) tileVersion(coord NavTileCoord) uint64 { return tm.TileVersion(coord) }

func (tm *TiledNavMesh) hasTile(coord NavTileCoord) bool { return tm.HasTile(coord) }

func (tm *TiledNavMesh) validRef(ref NavPolyRef) bool {
	_, p := tm.resolveRef(ref)
	return p != nil
}

func (tm *TiledNavMesh) allowsRef(ref NavPolyRef, filter NavFilter) bool {
	_, p := tm.resolveRef(ref)
	return p != nil && filter.Allows(p.area, p.flags)
}

func (tm *TiledNavMesh) containsRef(ref NavPolyRef, p vec2) bool {
	_, poly := tm.resolveRef(ref)
	return poly != nil && polyContains(poly, p)
}

func (tm *TiledNavMesh) closestPointOnRef(ref NavPolyRef, p vec2) vec2 {
	_, poly := tm.resolveRef(ref)
	if poly == nil {
		return p
	}
	return closestPointInPoly(poly, p)
}

func (tm *TiledNavMesh) findPolyRef(p vec2, filter NavFilter) (NavPolyRef, bool) {
	if tm == nil {
		return NavPolyRef{}, false
	}
	return tm.FindPolygonWithFilter(toPoint(p), filter)
}

func (tm *TiledNavMesh) nearestPolyRef(p vec2, filter NavFilter) (NavPolyRef, vec2, bool) {
	if tm == nil {
		return NavPolyRef{}, vec2{}, false
	}
	ref, clamped, ok := tm.NearestPolygonWithFilter(toPoint(p), filter)
	if !ok {
		return NavPolyRef{}, vec2{}, false
	}
	return ref, toVec2(clamped), true
}

func (tm *TiledNavMesh) nearestPointRef(p, extent vec2, filter NavFilter) (NavPolyRef, vec2, bool) {
	if tm == nil {
		return NavPolyRef{}, vec2{}, false
	}
	clamped, ref, ok := tm.NearestPointWithFilter(toPoint(p), toPoint(extent), filter)
	if !ok {
		return NavPolyRef{}, vec2{}, false
	}
	return ref, toVec2(clamped), true
}

func (tm *TiledNavMesh) makeAgentPortal(from NavPolyRef, tp tiledPortal2D) (navAgentPortal, bool) {
	if tp.toSlot < 0 || int(tp.toSlot) >= len(tm.slots) {
		return navAgentPortal{}, false
	}
	dst := tm.slots[tp.toSlot]
	if dst == nil || tp.toPoly < 0 || int(tp.toPoly) >= len(dst.polys) {
		return navAgentPortal{}, false
	}
	ap := navAgentPortal{
		from:    from,
		to:      NavPolyRef{Tile: dst.coord, Poly: tp.toPoly, Salt: dst.salt},
		left:    tp.left,
		right:   tp.right,
		endPos:  tp.endPos,
		flags:   tp.flags,
		linkID:  tp.linkID,
		offMesh: tp.offMesh,
	}
	if tp.offMesh {
		ap.radius, ap.area, _, ap.userData = tm.offMeshMeta(tp)
	}
	return ap, true
}

func (tm *TiledNavMesh) appendNeighborPortals(ref NavPolyRef, dst []navAgentPortal) []navAgentPortal {
	slot, poly := tm.resolveRef(ref)
	if poly == nil {
		return dst
	}
	for _, pid := range poly.outPortals {
		if ap, ok := tm.makeAgentPortal(ref, slot.portals[pid]); ok {
			dst = append(dst, ap)
		}
	}
	return dst
}

func (tm *TiledNavMesh) portalBetween(from, to NavPolyRef) (navAgentPortal, bool) {
	slot, poly := tm.resolveRef(from)
	if poly == nil {
		return navAgentPortal{}, false
	}
	for _, pid := range poly.outPortals {
		tp := slot.portals[pid]
		if tp.offMesh {
			continue
		}
		if ap, ok := tm.makeAgentPortal(from, tp); ok && ap.to == to {
			return ap, true
		}
	}
	return navAgentPortal{}, false
}

func (tm *TiledNavMesh) raycastSurface(start, target vec2, filter NavFilter) (vec2, bool) {
	if tm == nil {
		return start, true
	}
	hit, blocked := tm.RaycastWithFilter(toPoint(start), toPoint(target), filter)
	return toVec2(hit.Point), blocked
}

func (tm *TiledNavMesh) findCorridorRefs(start, goal vec2, filter NavFilter, allowPartial bool) ([]NavPolyRef, []navAgentPortal, vec2, bool, bool) {
	if tm == nil {
		return nil, nil, vec2{}, false, false
	}
	res, chain, endPt := tm.findPathRaw(toPoint(start), toPoint(goal), filter, PathOptions{AllowPartial: allowPartial}, false)
	if !res.Found || len(res.Corridor) == 0 {
		return nil, nil, vec2{}, false, false
	}
	portals := make([]navAgentPortal, len(chain))
	for i, tp := range chain {
		ap, ok := tm.makeAgentPortal(res.Corridor[i], tp)
		if !ok {
			return nil, nil, vec2{}, false, false
		}
		portals[i] = ap
	}
	return res.Corridor, portals, endPt, res.Partial, true
}

func (tm *TiledNavMesh) finalizeAgentCorridor(start, end vec2, corridor []NavPolyRef, portals []navAgentPortal, filter NavFilter, post NavPathOptions) []core.Point {
	if !post.IsZero() {
		return tm.finalizeTiledAgentCorridorWithOptions2D(start, end, corridor, portals, filter, post)
	}
	hasOffMesh := false
	for _, p := range portals {
		if p.offMesh {
			hasOffMesh = true
			break
		}
	}
	if !hasOffMesh {
		tight, _ := tm.tightenTiledPath2D(stringPullAgent2D(start, end, portals), corridor, filter)
		return tight
	}
	var pts []core.Point
	segStart := start
	segBegin := 0
	for i, p := range portals {
		if !p.offMesh {
			continue
		}
		segPts, _ := tm.tightenTiledPath2D(stringPullAgent2D(segStart, p.left, portals[segBegin:i]), corridor[segBegin:i+1], filter)
		for _, pt := range segPts {
			if len(pts) == 0 || !vequal(toVec2(pts[len(pts)-1]), toVec2(pt)) {
				pts = append(pts, pt)
			}
		}
		linkStartPt := toPoint(p.left)
		if len(pts) == 0 || !vequal(toVec2(pts[len(pts)-1]), p.left) {
			pts = append(pts, linkStartPt)
		} else {
			pts[len(pts)-1] = linkStartPt
		}
		pts = append(pts, toPoint(p.endPos))
		segStart = p.endPos
		segBegin = i + 1
	}
	tailPts, _ := tm.tightenTiledPath2D(stringPullAgent2D(segStart, end, portals[segBegin:]), corridor[segBegin:], filter)
	for _, pt := range tailPts {
		if len(pts) == 0 || !vequal(toVec2(pts[len(pts)-1]), toVec2(pt)) {
			pts = append(pts, pt)
		}
	}
	return pts
}

func (tm *TiledNavMesh) watchCorridor(tiles []NavTileCoord, fn func(NavTileChange)) NavPathWatchID {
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

func (tm *TiledNavMesh) collectBoundarySegments(startRef NavPolyRef, center vec2, radius float64, filter NavFilter, scratch *navBoundaryScratch, dst []NavBoundarySegment) []NavBoundarySegment {
	dst = dst[:0]
	if tm == nil || !(radius > 0) || math.IsInf(radius, 0) || !isFiniteVec2(center) {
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
		if poly == nil {
			continue
		}
		if boundaryAABBDistSq2D(poly.minX, poly.minY, poly.maxX, poly.maxY, center) > radiusSq {
			continue
		}
		verts := poly.verts
		nv := len(verts)
		for ei := range nv {
			v0 := verts[ei]
			v1 := verts[(ei+1)%nv]
			edge := v1.sub(v0)
			edgeLenSq := edge.lenSq()
			if edgeLenSq <= 1e-12 {
				continue
			}
			if distSqPointToSegment2D(center, v0, v1) > radiusSq {
				continue
			}
			edgeLen := math.Sqrt(edgeLenSq)
			scratch.intervals = scratch.intervals[:0]
			for _, pid := range poly.outPortals {
				tp := slot.portals[pid]
				if tp.offMesh || tp.toSlot < 0 || int(tp.toSlot) >= len(tm.slots) {
					continue
				}
				dstSlot := tm.slots[tp.toSlot]
				if dstSlot == nil || tp.toPoly < 0 || int(tp.toPoly) >= len(dstSlot.polys) {
					continue
				}
				nb := &dstSlot.polys[tp.toPoly]
				if !filter.Allows(nb.area, nb.flags) {
					continue
				}
				if t0, t1, ok := portalIntervalOnEdge2D(v0, edge, edgeLen, edgeLenSq, tp.left, tp.right); ok {
					scratch.intervals = append(scratch.intervals, [2]float64{t0, t1})
				}
			}
			dst = emitUncoveredBoundarySegments2D(dst, v0, v1, edge, center, radiusSq, scratch.intervals)
		}
		for _, pid := range poly.outPortals {
			if len(scratch.visited) >= maxBoundarySearchPolys {
				break
			}
			tp := slot.portals[pid]
			if tp.offMesh || tp.toSlot < 0 || int(tp.toSlot) >= len(tm.slots) {
				continue
			}
			dstSlot := tm.slots[tp.toSlot]
			if dstSlot == nil || tp.toPoly < 0 || int(tp.toPoly) >= len(dstSlot.polys) {
				continue
			}
			nb := &dstSlot.polys[tp.toPoly]
			if !filter.Allows(nb.area, nb.flags) {
				continue
			}
			if boundaryAABBDistSq2D(nb.minX, nb.minY, nb.maxX, nb.maxY, center) > radiusSq {
				continue
			}
			nbRef := NavPolyRef{Tile: dstSlot.coord, Poly: tp.toPoly, Salt: dstSlot.salt}
			if slices.Contains(scratch.visited, nbRef) {
				continue
			}
			scratch.visited = append(scratch.visited, nbRef)
			scratch.queue = append(scratch.queue, nbRef)
		}
	}
	return dst
}

func (tm *TiledNavMesh) stepSurface(curRef NavPolyRef, nextPos vec2, preferRef NavPolyRef, filter NavFilter) (NavPolyRef, vec2) {
	if tm == nil {
		return curRef, nextPos
	}
	slot, poly := tm.resolveRef(curRef)
	if poly == nil {
		return curRef, nextPos
	}
	if polyContains(poly, nextPos) {
		return curRef, nextPos
	}
	if preferRef.Valid() {
		if _, pPoly := tm.resolveRef(preferRef); pPoly != nil && filter.Allows(pPoly.area, pPoly.flags) && polyContains(pPoly, nextPos) {
			return preferRef, nextPos
		}
	}
	for _, pid := range poly.outPortals {
		tp := slot.portals[pid]
		if tp.offMesh || tp.toSlot < 0 || int(tp.toSlot) >= len(tm.slots) {
			continue
		}
		dstSlot := tm.slots[tp.toSlot]
		if dstSlot == nil || tp.toPoly < 0 || int(tp.toPoly) >= len(dstSlot.polys) {
			continue
		}
		nb := &dstSlot.polys[tp.toPoly]
		if !filter.Allows(nb.area, nb.flags) {
			continue
		}
		if polyContains(nb, nextPos) {
			return NavPolyRef{Tile: dstSlot.coord, Poly: tp.toPoly, Salt: dstSlot.salt}, nextPos
		}
	}
	bestRef := curRef
	bestPt := closestPointInPoly(poly, nextPos)
	bestDistSq := distSq(nextPos, bestPt)
	for _, pid := range poly.outPortals {
		tp := slot.portals[pid]
		if tp.offMesh || tp.toSlot < 0 || int(tp.toSlot) >= len(tm.slots) {
			continue
		}
		dstSlot := tm.slots[tp.toSlot]
		if dstSlot == nil || tp.toPoly < 0 || int(tp.toPoly) >= len(dstSlot.polys) {
			continue
		}
		nb := &dstSlot.polys[tp.toPoly]
		if !filter.Allows(nb.area, nb.flags) {
			continue
		}
		cp := closestPointInPoly(nb, nextPos)
		d2 := distSq(nextPos, cp)
		nbRef := NavPolyRef{Tile: dstSlot.coord, Poly: tp.toPoly, Salt: dstSlot.salt}
		better := d2 < bestDistSq-1e-10
		if !better && nbRef == preferRef && math.Abs(d2-bestDistSq) <= 1e-10 {
			better = true
		}
		if better {
			bestDistSq = d2
			bestRef = nbRef
			bestPt = cp
		}
	}
	return bestRef, bestPt
}

// --- Shared zero-allocation 2D funnel helpers over []navAgentPortal ---

// nextAgentFunnelCorner returns the first visible funnel corner from pos along portals toward goal
// without allocating. isGoal is true when the returned corner is goal with straight line of sight.
// offMeshIdx is the index into portals if the returned corner is an off-mesh link entry, or -1.
func nextAgentFunnelCorner(pos, goal vec2, portals []navAgentPortal) (corner vec2, isGoal bool, offMeshIdx int) {
	return nextAgentFunnelCornerInset(pos, goal, portals, 0)
}

// nextAgentFunnelCornerInset is nextAgentFunnelCorner with each intermediate shared-edge portal
// shrunk inward from both endpoints by min(clearance, 0.45*portalWidth) so agents with physical
// radius steer around doorway jambs and reflex wall corners instead of aiming directly at vertices.
func nextAgentFunnelCornerInset(pos, goal vec2, portals []navAgentPortal, clearance float64) (corner vec2, isGoal bool, offMeshIdx int) {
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

	total := segLen + 2
	const cornerEpsSq = 1e-6 // 1e-3 world units
	portalApex := pos
	portalLeft := pos
	portalRight := pos
	apexIndex := 0
	leftIndex := 0
	rightIndex := 0

	for i := 1; i < total; i++ {
		var left, right vec2
		if i <= segLen {
			left = portals[i-1].left
			right = portals[i-1].right
			if clearance > 0 {
				d := right.sub(left)
				if l := d.len(); l > 1e-6 {
					inset := min(clearance, l*0.45)
					shift := d.scale(inset / l)
					left = left.add(shift)
					right = right.sub(shift)
				}
			}
		} else {
			left = endPt
			right = endPt
		}

		if triArea2(portalApex, portalRight, right) >= 0 {
			if vequal(portalApex, portalRight) || vequal(portalApex, portalLeft) || triArea2(portalApex, portalLeft, right) < 0 {
				portalRight = right
				rightIndex = i
			} else {
				if distSq(pos, portalLeft) > cornerEpsSq {
					return portalLeft, false, -1
				}
				portalApex = portalLeft
				apexIndex = leftIndex
				portalLeft = portalApex
				portalRight = portalApex
				leftIndex = apexIndex
				rightIndex = apexIndex
				i = apexIndex
				continue
			}
		}

		if triArea2(portalApex, portalLeft, left) <= 0 {
			if vequal(portalApex, portalLeft) || vequal(portalApex, portalRight) || triArea2(portalApex, portalRight, left) > 0 {
				portalLeft = left
				leftIndex = i
			} else {
				if distSq(pos, portalRight) > cornerEpsSq {
					return portalRight, false, -1
				}
				portalApex = portalRight
				apexIndex = rightIndex
				portalLeft = portalApex
				portalRight = portalApex
				leftIndex = apexIndex
				rightIndex = apexIndex
				i = apexIndex
				continue
			}
		}
	}

	return endPt, endIsGoal, endOffMesh
}

func stringPullAgent2D(start, goal vec2, chain []navAgentPortal) []core.Point {
	if len(chain) == 0 {
		if vequal(start, goal) {
			return []core.Point{toPoint(start)}
		}
		return []core.Point{toPoint(start), toPoint(goal)}
	}
	total := len(chain) + 2
	pts := []vec2{start}
	portalApex := start
	portalLeft := start
	portalRight := start
	apexIndex := 0
	leftIndex := 0
	rightIndex := 0

	for i := 1; i < total; i++ {
		var left, right vec2
		if i <= len(chain) {
			left = chain[i-1].left
			right = chain[i-1].right
		} else {
			left = goal
			right = goal
		}

		if triArea2(portalApex, portalRight, right) >= 0 {
			if vequal(portalApex, portalRight) || vequal(portalApex, portalLeft) || triArea2(portalApex, portalLeft, right) < 0 {
				portalRight = right
				rightIndex = i
			} else {
				if !vequal(pts[len(pts)-1], portalLeft) {
					pts = append(pts, portalLeft)
				}
				portalApex = portalLeft
				apexIndex = leftIndex
				portalLeft = portalApex
				portalRight = portalApex
				leftIndex = apexIndex
				rightIndex = apexIndex
				i = apexIndex
				continue
			}
		}

		if triArea2(portalApex, portalLeft, left) <= 0 {
			if vequal(portalApex, portalLeft) || vequal(portalApex, portalRight) || triArea2(portalApex, portalRight, left) > 0 {
				portalLeft = left
				leftIndex = i
			} else {
				if !vequal(pts[len(pts)-1], portalRight) {
					pts = append(pts, portalRight)
				}
				portalApex = portalRight
				apexIndex = rightIndex
				portalLeft = portalApex
				portalRight = portalApex
				leftIndex = apexIndex
				rightIndex = apexIndex
				i = apexIndex
				continue
			}
		}
	}

	if !vequal(pts[len(pts)-1], goal) {
		pts = append(pts, goal)
	}
	pts = simplifyCollinear(pts)
	out := make([]core.Point, len(pts))
	for i, v := range pts {
		out[i] = toPoint(v)
	}
	return out
}

func finalizeAgentPortals2D(start, end vec2, portals []navAgentPortal) []core.Point {
	hasOffMesh := false
	for _, p := range portals {
		if p.offMesh {
			hasOffMesh = true
			break
		}
	}
	if !hasOffMesh {
		return stringPullAgent2D(start, end, portals)
	}
	var out []core.Point
	segStart := start
	segBegin := 0
	for i, p := range portals {
		if !p.offMesh {
			continue
		}
		seg := stringPullAgent2D(segStart, p.left, portals[segBegin:i])
		for _, pt := range seg {
			if len(out) == 0 || !vequal(toVec2(out[len(out)-1]), toVec2(pt)) {
				out = append(out, pt)
			}
		}
		linkStartPt := toPoint(p.left)
		if len(out) == 0 || !vequal(toVec2(out[len(out)-1]), p.left) {
			out = append(out, linkStartPt)
		} else {
			out[len(out)-1] = linkStartPt
		}
		out = append(out, toPoint(p.endPos))
		segStart = p.endPos
		segBegin = i + 1
	}
	tail := stringPullAgent2D(segStart, end, portals[segBegin:])
	for _, pt := range tail {
		if len(out) == 0 || !vequal(toVec2(out[len(out)-1]), toVec2(pt)) {
			out = append(out, pt)
		}
	}
	return out
}
