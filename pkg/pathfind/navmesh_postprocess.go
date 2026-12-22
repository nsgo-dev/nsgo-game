package pathfind

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

// NavPathPostProcess selects how a 2D navigation polygon corridor is converted into waypoints.
type NavPathPostProcess uint8

const (
	// NavPathFunnel runs Simple Stupid Funnel Algorithm (SSFA) string-pulling across shared
	// portal edges (default). When Clearance == 0, CornerRadius == 0, and SimplifyEpsilon == 0,
	// output is identical to standard NavMesh / TiledNavMesh funnel smoothing.
	NavPathFunnel NavPathPostProcess = iota
	// NavPathEdgeCentered routes through the midpoint of each shared portal edge
	// (inset away from boundary walls when Clearance > 0) while preserving exact Start, End,
	// and off-mesh link endpoints.
	NavPathEdgeCentered
	// NavPathNone emits raw corridor portal crossing points without funnel string-pulling
	// or edge-centering while preserving exact Start, End, and off-mesh link endpoints.
	NavPathNone
)

// String returns a human-readable name for m.
func (m NavPathPostProcess) String() string {
	switch m {
	case NavPathFunnel:
		return "funnel"
	case NavPathEdgeCentered:
		return "edge_centered"
	case NavPathNone:
		return "none"
	default:
		return fmt.Sprintf("pathfind.NavPathPostProcess(%d)", uint8(m))
	}
}

// NavPathOptions configures 2D NavMesh, TiledNavMesh, and NavAgent.Path post-processing
// after portal-graph A* corridor search.
//
// The zero value selects NavPathFunnel with zero clearance, no corner rounding, and no
// epsilon simplification, preserving exact backwards compatibility with default funnel paths.
type NavPathOptions struct {
	// PostProcess selects the corridor-to-waypoint strategy: NavPathFunnel (default),
	// NavPathEdgeCentered, or NavPathNone. Unknown values fall back to NavPathFunnel.
	PostProcess NavPathPostProcess
	// Clearance insets boundary portal endpoints inward along each shared portal edge
	// in world units (clamped to the portal midpoint when 2*Clearance >= portal width
	// so portals never invert). Non-finite or <= 0 disables portal inset.
	Clearance float32
	// CornerRadius rounds interior turns with raycast-verified quadratic arcs of up to
	// CornerRadius world units (clamped to 45% of adjacent segment lengths, skipping
	// collinear points and near-180° hairpins, and shrinking or falling back if any arc
	// segment would leave allowed walkable polygons or increase weighted traversal cost).
	// Non-finite or <= 0 disables rounding.
	CornerRadius float32
	// CornerSegments sets the number of subdivisions per rounded corner arc
	// (defaults to 4 when <= 0, clamped to [1, 16]).
	CornerSegments int
	// SimplifyEpsilon enables raycast-verified Ramer-Douglas-Peucker simplification after
	// corridor conversion and corner rounding, dropping redundant interior waypoints only
	// when perpendicular deviation is within SimplifyEpsilon and the direct segment stays
	// strictly inside allowed walkable polygons without exceeding local area or weighted cost.
	// Non-finite or <= 0 disables simplification.
	SimplifyEpsilon float32
}

const (
	defaultCornerSegments2D = 4
	maxCornerSegments2D     = 16
	maxBoundaryFanPolys2D   = 256
)

// IsZero reports whether o selects the default zero-clearance NavPathFunnel with no
// corner rounding or epsilon simplification (treating non-finite or non-positive values as disabled).
func (o NavPathOptions) IsZero() bool {
	s := sanitizeNavPathOptions(o)
	return s.PostProcess == NavPathFunnel && s.Clearance == 0 && s.CornerRadius == 0 && s.SimplifyEpsilon == 0
}

func sanitizeNavPathOptions(o NavPathOptions) NavPathOptions {
	switch o.PostProcess {
	case NavPathFunnel, NavPathEdgeCentered, NavPathNone:
	default:
		o.PostProcess = NavPathFunnel
	}
	if !isFinite32(o.Clearance) || o.Clearance <= 0 {
		o.Clearance = 0
	}
	if !isFinite32(o.CornerRadius) || o.CornerRadius <= 0 {
		o.CornerRadius = 0
	}
	if o.CornerRadius > 0 {
		if o.CornerSegments <= 0 {
			o.CornerSegments = defaultCornerSegments2D
		} else if o.CornerSegments > maxCornerSegments2D {
			o.CornerSegments = maxCornerSegments2D
		}
	} else {
		o.CornerSegments = 0
	}
	if !isFinite32(o.SimplifyEpsilon) || o.SimplifyEpsilon <= 0 {
		o.SimplifyEpsilon = 0
	}
	return o
}

func quantizePoint2D(v vec2) vec2 {
	return toVec2(toPoint(v))
}

func filterAllowsPolyWithCost2D(filter NavFilter, area NavArea, flags NavFlags) bool {
	if !filter.Allows(area, flags) {
		return false
	}
	c := filter.AreaCost(area)
	return c > 0 && !math.IsNaN(c) && !math.IsInf(c, 0)
}

func filterAllowsPolyMaxCost2D(filter NavFilter, area NavArea, flags NavFlags, maxAreaCost float64) bool {
	if !filter.Allows(area, flags) {
		return false
	}
	c := filter.AreaCost(area)
	if c <= 0 || math.IsNaN(c) || math.IsInf(c, 0) {
		return false
	}
	if maxAreaCost > 0 && c > maxAreaCost {
		return false
	}
	return true
}

// --- Scale-Independent Boundary Vertex Detection for 2D Portal Clearance Inset ---

// portalCoversEdgeFromAnchor2D reports whether portal [pLeft, pRight] covers the directed edge
// ray starting at anchor and heading along unit direction dir (with perpendicular unit normal n).
func portalCoversEdgeFromAnchor2D(anchor, dir, n, pLeft, pRight vec2) bool {
	const vertEps = portalEps * 2
	if !pointOnSegment2D(anchor, pLeft, pRight, vertEps) {
		return false
	}
	dL := pLeft.sub(anchor)
	dR := pRight.sub(anchor)
	if math.Abs(dL.dot(n)) > vertEps || math.Abs(dR.dot(n)) > vertEps {
		return false
	}
	return max(dL.dot(dir), dR.dot(dir)) > portalEps
}

func (m *NavMesh) edgeCoveredFromAnchor2D(poly *navPoly, anchor, other vec2, filter NavFilter) bool {
	edge := other.sub(anchor)
	edgeLen := edge.len()
	if edgeLen <= 1e-6 {
		return true
	}
	dir := edge.scale(1 / edgeLen)
	n := vec2{-dir.y, dir.x}
	for _, pid := range poly.outPortals {
		p := m.portals[pid]
		if p.offMesh {
			continue
		}
		np := &m.polys[p.toPoly]
		if !filterAllowsPolyWithCost2D(filter, np.area, np.flags) {
			continue
		}
		if portalCoversEdgeFromAnchor2D(anchor, dir, n, p.left, p.right) {
			return true
		}
	}
	return false
}

// isBoundaryVertex2D reports whether vertex v on startPoly touches any non-traversable
// mesh boundary edge (outer edge or edge bordering a disallowed/cost-blocked polygon)
// in the 1-ring of allowed polygons around v.
func (m *NavMesh) isBoundaryVertex2D(startPoly int, v vec2, filter NavFilter) bool {
	if m == nil || startPoly < 0 || startPoly >= len(m.polys) {
		return true
	}
	var queueArr [32]int
	queue := append(queueArr[:0], startPoly)
	const vertEps = portalEps * 2
	const vertEps2 = vertEps * vertEps

	for head := 0; head < len(queue); head++ {
		cur := queue[head]
		poly := &m.polys[cur]
		vs := poly.verts
		n := len(vs)
		for i := range n {
			a := vs[i]
			b := vs[(i+1)%n]
			da2 := distSq(a, v)
			db2 := distSq(b, v)
			if da2 <= vertEps2 || db2 <= vertEps2 {
				if da2 <= db2 {
					if !m.edgeCoveredFromAnchor2D(poly, a, b, filter) {
						return true
					}
				} else {
					if !m.edgeCoveredFromAnchor2D(poly, b, a, filter) {
						return true
					}
				}
			} else if pointOnSegment2D(v, a, b, vertEps) {
				// T-junction midpoint on edge a->b: both directions along a->b must be covered.
				if !m.edgeCoveredFromAnchor2D(poly, v, a, filter) || !m.edgeCoveredFromAnchor2D(poly, v, b, filter) {
					return true
				}
			}
		}
		for _, pid := range poly.outPortals {
			p := m.portals[pid]
			if p.offMesh {
				continue
			}
			np := &m.polys[p.toPoly]
			if !filterAllowsPolyWithCost2D(filter, np.area, np.flags) {
				continue
			}
			if !pointOnSegment2D(v, p.left, p.right, vertEps) {
				continue
			}
			seen := false
			for _, qid := range queue {
				if qid == p.toPoly {
					seen = true
					break
				}
			}
			if !seen {
				if len(queue) >= maxBoundaryFanPolys2D {
					// Conservatively treat truncated extreme-valence fans as boundary vertices.
					return true
				}
				queue = append(queue, p.toPoly)
			}
		}
	}
	return false
}

func (tm *TiledNavMesh) edgeCoveredFromAnchor2D(slot *navTileSlot2D, poly *navPoly, anchor, other vec2, filter NavFilter) bool {
	edge := other.sub(anchor)
	edgeLen := edge.len()
	if edgeLen <= 1e-6 {
		return true
	}
	dir := edge.scale(1 / edgeLen)
	n := vec2{-dir.y, dir.x}
	for _, pid := range poly.outPortals {
		tp := slot.portals[pid]
		if tp.offMesh || tp.toSlot < 0 || int(tp.toSlot) >= len(tm.slots) {
			continue
		}
		ns := tm.slots[tp.toSlot]
		if ns == nil || tp.toPoly < 0 || int(tp.toPoly) >= len(ns.polys) {
			continue
		}
		np := &ns.polys[tp.toPoly]
		if !filterAllowsPolyWithCost2D(filter, np.area, np.flags) {
			continue
		}
		if portalCoversEdgeFromAnchor2D(anchor, dir, n, tp.left, tp.right) {
			return true
		}
	}
	return false
}

func (tm *TiledNavMesh) isBoundaryVertex2D(startRef NavPolyRef, v vec2, filter NavFilter) bool {
	if tm == nil {
		return true
	}
	startSlot, _ := tm.resolveRef(startRef)
	if startSlot == nil {
		return true
	}
	var queueArr [32]polyLoc2D
	queue := append(queueArr[:0], polyLoc2D{slot: startSlot.slotID, poly: startRef.Poly})
	const vertEps = portalEps * 2
	const vertEps2 = vertEps * vertEps

	for head := 0; head < len(queue); head++ {
		cur := queue[head]
		slot := tm.slots[cur.slot]
		if slot == nil || cur.poly < 0 || int(cur.poly) >= len(slot.polys) {
			continue
		}
		poly := &slot.polys[cur.poly]
		vs := poly.verts
		n := len(vs)
		for i := range n {
			a := vs[i]
			b := vs[(i+1)%n]
			da2 := distSq(a, v)
			db2 := distSq(b, v)
			if da2 <= vertEps2 || db2 <= vertEps2 {
				if da2 <= db2 {
					if !tm.edgeCoveredFromAnchor2D(slot, poly, a, b, filter) {
						return true
					}
				} else {
					if !tm.edgeCoveredFromAnchor2D(slot, poly, b, a, filter) {
						return true
					}
				}
			} else if pointOnSegment2D(v, a, b, vertEps) {
				if !tm.edgeCoveredFromAnchor2D(slot, poly, v, a, filter) || !tm.edgeCoveredFromAnchor2D(slot, poly, v, b, filter) {
					return true
				}
			}
		}
		for _, pid := range poly.outPortals {
			tp := slot.portals[pid]
			if tp.offMesh || tp.toSlot < 0 || int(tp.toSlot) >= len(tm.slots) {
				continue
			}
			ns := tm.slots[tp.toSlot]
			if ns == nil || tp.toPoly < 0 || int(tp.toPoly) >= len(ns.polys) {
				continue
			}
			np := &ns.polys[tp.toPoly]
			if !filterAllowsPolyWithCost2D(filter, np.area, np.flags) {
				continue
			}
			if !pointOnSegment2D(v, tp.left, tp.right, vertEps) {
				continue
			}
			cand := polyLoc2D{slot: tp.toSlot, poly: tp.toPoly}
			seen := false
			for _, q := range queue {
				if q == cand {
					seen = true
					break
				}
			}
			if !seen {
				if len(queue) >= maxBoundaryFanPolys2D {
					// Conservatively treat truncated extreme-valence fans as boundary vertices.
					return true
				}
				queue = append(queue, cand)
			}
		}
	}
	return false
}

// --- Cost-Aware 2D Surface Raycasts for Post-Processing Verification ---

type navPostRayResult2D struct {
	blocked      bool
	weightedCost float64
	maxAreaCost  float64
	startArea    NavArea
	endArea      NavArea
}

func (m *NavMesh) raycastPost2D(sVec, tVec vec2, filter NavFilter, maxAreaCost float64) navPostRayResult2D {
	if m == nil || len(m.polys) == 0 || !isFiniteVec2(sVec) || !isFiniteVec2(tVec) {
		return navPostRayResult2D{blocked: true}
	}
	allowPoly := func(p *navPoly) bool {
		return filterAllowsPolyMaxCost2D(filter, p.area, p.flags, maxAreaCost)
	}
	var startBuf [16]int
	rawStarts := m.bvhFindPolysAt(sVec, filter, true, startBuf[:0])
	starts := startBuf[:0]
	for _, idx := range rawStarts {
		if allowPoly(&m.polys[idx]) {
			starts = append(starts, idx)
		}
	}
	if len(starts) == 0 {
		return navPostRayResult2D{blocked: true}
	}
	startPoly := m.pickBestPostRayStart2D(starts, sVec, tVec, filter)
	startArea := m.polys[startPoly].area
	segLen := dist(sVec, tVec)
	if vequal(sVec, tVec) || polyContains(&m.polys[startPoly], tVec) {
		c := filter.AreaCost(startArea)
		return navPostRayResult2D{
			weightedCost: segLen * c,
			maxAreaCost:  c,
			startArea:    startArea,
			endArea:      startArea,
		}
	}

	dir := tVec.sub(sVec)
	curPoly := startPoly
	curT := 0.0
	totalCost := 0.0
	maxCostSeen := 0.0

	var visitedArr [64]int
	visited := append(visitedArr[:0], curPoly)

	hasVisited := func(id int) bool {
		for _, v := range visited {
			if v == id {
				return true
			}
		}
		return false
	}

	maxSteps := len(m.polys) + 2
	for range maxSteps {
		poly := &m.polys[curPoly]
		polyCost := filter.AreaCost(poly.area)
		if polyContains(poly, tVec) {
			rem := max(1.0-curT, 0.0)
			if rem > 0 || maxCostSeen == 0 {
				totalCost += rem * segLen * polyCost
				if polyCost > maxCostSeen {
					maxCostSeen = polyCost
				}
			}
			return navPostRayResult2D{
				weightedCost: totalCost,
				maxAreaCost:  maxCostSeen,
				startArea:    startArea,
				endArea:      poly.area,
			}
		}
		tExit, _, ok := polyRayExit2D(poly, sVec, dir)
		if !ok {
			return navPostRayResult2D{blocked: true}
		}
		if tExit < curT {
			tExit = curT
		}
		if tExit >= 1.0-1e-9 {
			if polyContains(poly, tVec) {
				rem := max(1.0-curT, 0.0)
				if rem > 0 || maxCostSeen == 0 {
					totalCost += rem * segLen * polyCost
					if polyCost > maxCostSeen {
						maxCostSeen = polyCost
					}
				}
				return navPostRayResult2D{
					weightedCost: totalCost,
					maxAreaCost:  maxCostSeen,
				}
			}
			tExit = 1.0
		}
		if dt := tExit - curT; dt > 0 {
			totalCost += dt * segLen * polyCost
			if polyCost > maxCostSeen {
				maxCostSeen = polyCost
			}
		}
		exitPt := sVec.add(dir.scale(tExit))

		nextPoly := -1
		bestNextT := tExit + 1e-9
		bestNextCost := math.Inf(1)
		bestNextEnter := math.Inf(1)
		reached := false
		for _, pid := range poly.outPortals {
			p := m.portals[pid]
			if p.offMesh || hasVisited(p.toPoly) {
				continue
			}
			np := &m.polys[p.toPoly]
			if !allowPoly(np) {
				continue
			}
			if !pointOnSegment2D(exitPt, p.left, p.right, portalEps) {
				continue
			}
			npCost := filter.AreaCost(np.area)
			var npEnter float64
			if np.area != poly.area {
				npEnter = float64(filter.EnterCost(np.area))
			}
			if polyContains(np, tVec) {
				if !reached || betterPostAreaCost(npCost, npEnter, bestNextCost, bestNextEnter) ||
					(math.Abs(npCost-bestNextCost) <= 1e-12 && math.Abs(npEnter-bestNextEnter) <= 1e-12 && p.toPoly < nextPoly) {
					nextPoly = p.toPoly
					bestNextCost = npCost
					bestNextEnter = npEnter
					reached = true
				}
				continue
			}
			if reached {
				continue
			}
			nt, _, nok := polyRayExit2D(np, sVec, dir)
			if nok && (nt > bestNextT+1e-9 || (nextPoly >= 0 && math.Abs(nt-bestNextT) <= 1e-9 &&
				(betterPostAreaCost(npCost, npEnter, bestNextCost, bestNextEnter) ||
					(math.Abs(npCost-bestNextCost) <= 1e-12 && math.Abs(npEnter-bestNextEnter) <= 1e-12 && p.toPoly < nextPoly)))) {
				bestNextT = nt
				bestNextCost = npCost
				bestNextEnter = npEnter
				nextPoly = p.toPoly
			}
		}
		if reached {
			nextArea := m.polys[nextPoly].area
			if nextArea != poly.area {
				totalCost += float64(filter.EnterCost(nextArea))
			}
			npCost := filter.AreaCost(nextArea)
			rem := max(1.0-tExit, 0.0)
			if rem > 0 || maxCostSeen == 0 {
				totalCost += rem * segLen * npCost
				if npCost > maxCostSeen {
					maxCostSeen = npCost
				}
			}
			return navPostRayResult2D{
				weightedCost: totalCost,
				maxAreaCost:  maxCostSeen,
				startArea:    startArea,
				endArea:      nextArea,
			}
		}
		if nextPoly >= 0 {
			if nextArea := m.polys[nextPoly].area; nextArea != poly.area {
				totalCost += float64(filter.EnterCost(nextArea))
			}
			curPoly = nextPoly
			curT = tExit
			visited = append(visited, curPoly)
			continue
		}

		bridgePoly, bridgeChain, bridgeLen := m.findCornerBridgeMaxCost2D(curPoly, exitPt, sVec, tVec, dir, tExit, allowPoly, hasVisited)
		if bridgePoly >= 0 {
			prevArea := poly.area
			for i := range bridgeLen {
				bp := bridgeChain[i]
				if a := m.polys[bp].area; a != prevArea {
					totalCost += float64(filter.EnterCost(a))
					prevArea = a
				}
				visited = append(visited, bp)
			}
			curPoly = bridgePoly
			curT = tExit
			continue
		}
		return navPostRayResult2D{blocked: true}
	}
	return navPostRayResult2D{blocked: true}
}

func betterPostAreaCost(c, ec, bestC, bestEC float64) bool {
	if c < bestC-1e-12 {
		return true
	}
	return math.Abs(c-bestC) <= 1e-12 && ec < bestEC-1e-12
}

func (m *NavMesh) pickBestPostRayStart2D(starts []int, sVec, tVec vec2, filter NavFilter) int {
	if len(starts) == 1 {
		return starts[0]
	}
	if vequal(sVec, tVec) {
		bestPoly := starts[0]
		bestCost := filter.AreaCost(m.polys[bestPoly].area)
		bestEnter := float64(filter.EnterCost(m.polys[bestPoly].area))
		for _, idx := range starts[1:] {
			c := filter.AreaCost(m.polys[idx].area)
			ec := float64(filter.EnterCost(m.polys[idx].area))
			if betterPostAreaCost(c, ec, bestCost, bestEnter) {
				bestCost = c
				bestEnter = ec
				bestPoly = idx
			}
		}
		return bestPoly
	}
	dir := tVec.sub(sVec)
	bestPoly := starts[0]
	bestCost := math.Inf(1)
	bestEnter := math.Inf(1)
	bestT := -1.0
	foundContains := false
	for _, idx := range starts {
		c := filter.AreaCost(m.polys[idx].area)
		ec := float64(filter.EnterCost(m.polys[idx].area))
		if polyContains(&m.polys[idx], tVec) {
			if !foundContains || betterPostAreaCost(c, ec, bestCost, bestEnter) {
				foundContains = true
				bestCost = c
				bestEnter = ec
				bestPoly = idx
			}
			continue
		}
		if foundContains {
			continue
		}
		tExit, _, ok := polyRayExit2D(&m.polys[idx], sVec, dir)
		if ok && (tExit > bestT+1e-9 || (math.Abs(tExit-bestT) <= 1e-9 && betterPostAreaCost(c, ec, bestCost, bestEnter))) {
			bestT = tExit
			bestCost = c
			bestEnter = ec
			bestPoly = idx
		}
	}
	return bestPoly
}

func (m *NavMesh) findCornerBridgeMaxCost2D(
	startPoly int,
	exitPt, sVec, tVec, dir vec2,
	tExit float64,
	allowPoly func(*navPoly) bool,
	alreadyVisited func(int) bool,
) (int, [32]int, int) {
	const maxLocal = 32
	var qPoly [maxLocal]int
	var qParent [maxLocal]int
	var outChain [maxLocal]int
	qPoly[0] = startPoly
	qParent[0] = -1
	head, tail := 0, 1

	inLocal := func(id int) bool {
		for i := range tail {
			if qPoly[i] == id {
				return true
			}
		}
		return false
	}

	for head < tail {
		cur := qPoly[head]
		curIdx := head
		head++

		for _, pid := range m.polys[cur].outPortals {
			p := m.portals[pid]
			if p.offMesh || alreadyVisited(p.toPoly) || inLocal(p.toPoly) {
				continue
			}
			np := &m.polys[p.toPoly]
			if !allowPoly(np) {
				continue
			}
			if !pointOnSegment2D(exitPt, p.left, p.right, portalEps) {
				continue
			}
			if tail >= maxLocal {
				break
			}
			childIdx := tail
			qPoly[tail] = p.toPoly
			qParent[tail] = curIdx
			tail++

			advances := polyContains(np, tVec)
			if !advances {
				if nt, _, nok := polyRayExit2D(np, sVec, dir); nok && nt > tExit+1e-9 {
					advances = true
				}
			}
			if advances {
				var rev [maxLocal]int
				n := 0
				for idx := childIdx; idx > 0; idx = qParent[idx] {
					rev[n] = qPoly[idx]
					n++
				}
				for i := range n {
					outChain[i] = rev[n-1-i]
				}
				return p.toPoly, outChain, n
			}
		}
	}
	return -1, outChain, 0
}

func (tm *TiledNavMesh) raycastPost2D(sVec, tVec vec2, filter NavFilter, maxAreaCost float64, visitedTiles map[NavTileCoord]bool) navPostRayResult2D {
	if tm == nil || len(tm.tiles) == 0 || !isFiniteVec2(sVec) || !isFiniteVec2(tVec) {
		return navPostRayResult2D{blocked: true}
	}
	allowPoly := func(p *navPoly) bool {
		return filterAllowsPolyMaxCost2D(filter, p.area, p.flags, maxAreaCost)
	}
	rawStarts := tm.findPolyLocsAt(sVec, filter, true)
	var starts []polyLoc2D
	for _, loc := range rawStarts {
		if allowPoly(&tm.slots[loc.slot].polys[loc.poly]) {
			starts = append(starts, loc)
		}
	}
	if len(starts) == 0 {
		return navPostRayResult2D{blocked: true}
	}

	curLoc := starts[0]
	if len(starts) > 1 {
		if vequal(sVec, tVec) {
			a0 := tm.slots[curLoc.slot].polys[curLoc.poly].area
			bestCost := filter.AreaCost(a0)
			bestEnter := float64(filter.EnterCost(a0))
			for _, loc := range starts[1:] {
				a := tm.slots[loc.slot].polys[loc.poly].area
				c := filter.AreaCost(a)
				ec := float64(filter.EnterCost(a))
				if betterPostAreaCost(c, ec, bestCost, bestEnter) {
					bestCost = c
					bestEnter = ec
					curLoc = loc
				}
			}
		} else {
			dir := tVec.sub(sVec)
			bestT := -1.0
			bestCost := math.Inf(1)
			bestEnter := math.Inf(1)
			foundContains := false
			for _, loc := range starts {
				poly := &tm.slots[loc.slot].polys[loc.poly]
				c := filter.AreaCost(poly.area)
				ec := float64(filter.EnterCost(poly.area))
				if polyContains(poly, tVec) {
					if !foundContains || betterPostAreaCost(c, ec, bestCost, bestEnter) {
						foundContains = true
						bestCost = c
						bestEnter = ec
						curLoc = loc
					}
					continue
				}
				if foundContains {
					continue
				}
				tExit, _, ok := polyRayExit2D(poly, sVec, dir)
				if ok && (tExit > bestT+1e-9 || (math.Abs(tExit-bestT) <= 1e-9 && betterPostAreaCost(c, ec, bestCost, bestEnter))) {
					bestT = tExit
					bestCost = c
					bestEnter = ec
					curLoc = loc
				}
			}
		}
	}

	curSlot := tm.slots[curLoc.slot]
	if visitedTiles != nil {
		visitedTiles[curSlot.coord] = true
	}
	startArea := curSlot.polys[curLoc.poly].area
	segLen := dist(sVec, tVec)
	if vequal(sVec, tVec) || polyContains(&curSlot.polys[curLoc.poly], tVec) {
		c := filter.AreaCost(startArea)
		return navPostRayResult2D{
			weightedCost: segLen * c,
			maxAreaCost:  c,
			startArea:    startArea,
			endArea:      startArea,
		}
	}

	dir := tVec.sub(sVec)
	curT := 0.0
	totalCost := 0.0
	maxCostSeen := 0.0
	visited := make(map[polyLoc2D]bool, 16)
	visited[curLoc] = true

	maxSteps := tm.polyCount + 4
	for range maxSteps {
		slot := tm.slots[curLoc.slot]
		if visitedTiles != nil {
			visitedTiles[slot.coord] = true
		}
		poly := &slot.polys[curLoc.poly]
		polyCost := filter.AreaCost(poly.area)
		if polyContains(poly, tVec) {
			rem := max(1.0-curT, 0.0)
			if rem > 0 || maxCostSeen == 0 {
				totalCost += rem * segLen * polyCost
				if polyCost > maxCostSeen {
					maxCostSeen = polyCost
				}
			}
			return navPostRayResult2D{
				weightedCost: totalCost,
				maxAreaCost:  maxCostSeen,
				startArea:    startArea,
				endArea:      poly.area,
			}
		}
		tExit, _, ok := polyRayExit2D(poly, sVec, dir)
		if !ok {
			return navPostRayResult2D{blocked: true}
		}
		if tExit < curT {
			tExit = curT
		}
		if tExit >= 1.0-1e-9 {
			if polyContains(poly, tVec) {
				rem := max(1.0-curT, 0.0)
				if rem > 0 || maxCostSeen == 0 {
					totalCost += rem * segLen * polyCost
					if polyCost > maxCostSeen {
						maxCostSeen = polyCost
					}
				}
				return navPostRayResult2D{
					weightedCost: totalCost,
					maxAreaCost:  maxCostSeen,
				}
			}
			tExit = 1.0
		}
		if dt := tExit - curT; dt > 0 {
			totalCost += dt * segLen * polyCost
			if polyCost > maxCostSeen {
				maxCostSeen = polyCost
			}
		}
		exitPt := sVec.add(dir.scale(tExit))

		nextLoc := polyLoc2D{slot: -1, poly: -1}
		bestNextT := tExit + 1e-9
		bestNextCost := math.Inf(1)
		bestNextEnter := math.Inf(1)
		reached := false
		for _, pid := range poly.outPortals {
			tp := slot.portals[pid]
			if tp.offMesh {
				continue
			}
			cand := polyLoc2D{slot: tp.toSlot, poly: tp.toPoly}
			if visited[cand] {
				continue
			}
			ns := tm.slots[tp.toSlot]
			if ns == nil {
				continue
			}
			np := &ns.polys[tp.toPoly]
			if !allowPoly(np) {
				continue
			}
			if !pointOnSegment2D(exitPt, tp.left, tp.right, portalEps) {
				continue
			}
			npCost := filter.AreaCost(np.area)
			var npEnter float64
			if np.area != poly.area {
				npEnter = float64(filter.EnterCost(np.area))
			}
			if polyContains(np, tVec) {
				if !reached || betterPostAreaCost(npCost, npEnter, bestNextCost, bestNextEnter) {
					nextLoc = cand
					bestNextCost = npCost
					bestNextEnter = npEnter
					reached = true
				}
				continue
			}
			if reached {
				continue
			}
			nt, _, nok := polyRayExit2D(np, sVec, dir)
			if nok && (nt > bestNextT+1e-9 || (nextLoc.slot >= 0 && math.Abs(nt-bestNextT) <= 1e-9 && betterPostAreaCost(npCost, npEnter, bestNextCost, bestNextEnter))) {
				bestNextT = nt
				bestNextCost = npCost
				bestNextEnter = npEnter
				nextLoc = cand
			}
		}
		if reached || nextLoc.slot >= 0 {
			nextArea := tm.slots[nextLoc.slot].polys[nextLoc.poly].area
			if nextArea != poly.area {
				totalCost += float64(filter.EnterCost(nextArea))
			}
			curLoc = nextLoc
			curT = tExit
			visited[curLoc] = true
			if visitedTiles != nil {
				visitedTiles[tm.slots[curLoc.slot].coord] = true
			}
			if reached {
				npCost := filter.AreaCost(nextArea)
				rem := max(1.0-tExit, 0.0)
				if rem > 0 || maxCostSeen == 0 {
					totalCost += rem * segLen * npCost
					if npCost > maxCostSeen {
						maxCostSeen = npCost
					}
				}
				return navPostRayResult2D{
					weightedCost: totalCost,
					maxAreaCost:  maxCostSeen,
					startArea:    startArea,
					endArea:      nextArea,
				}
			}
			continue
		}

		if bridge, bridgeChain, bridgeLen, ok := tm.findCornerBridgePostTiled2D(curLoc, exitPt, sVec, tVec, dir, tExit, allowPoly, visited); ok {
			prevArea := poly.area
			for i := range bridgeLen {
				bl := bridgeChain[i]
				if a := tm.slots[bl.slot].polys[bl.poly].area; a != prevArea {
					totalCost += float64(filter.EnterCost(a))
					prevArea = a
				}
				visited[bl] = true
				if visitedTiles != nil {
					visitedTiles[tm.slots[bl.slot].coord] = true
				}
			}
			curLoc = bridge
			curT = tExit
			continue
		}
		return navPostRayResult2D{blocked: true}
	}
	return navPostRayResult2D{blocked: true}
}

func (tm *TiledNavMesh) findCornerBridgePostTiled2D(
	start polyLoc2D,
	exitPt, sVec, tVec, dir vec2,
	tExit float64,
	allowPoly func(*navPoly) bool,
	visited map[polyLoc2D]bool,
) (polyLoc2D, [32]polyLoc2D, int, bool) {
	const maxLocal = 32
	var qLoc [maxLocal]polyLoc2D
	var qParent [maxLocal]int
	var outChain [maxLocal]polyLoc2D
	qLoc[0] = start
	qParent[0] = -1
	head, tail := 0, 1

	inLocal := func(loc polyLoc2D) bool {
		for i := range tail {
			if qLoc[i] == loc {
				return true
			}
		}
		return false
	}

	for head < tail {
		cur := qLoc[head]
		curIdx := head
		head++

		slot := tm.slots[cur.slot]
		if slot == nil {
			continue
		}
		poly := &slot.polys[cur.poly]
		for _, pid := range poly.outPortals {
			tp := slot.portals[pid]
			if tp.offMesh {
				continue
			}
			nb := polyLoc2D{slot: tp.toSlot, poly: tp.toPoly}
			if visited[nb] || inLocal(nb) {
				continue
			}
			ns := tm.slots[tp.toSlot]
			if ns == nil {
				continue
			}
			np := &ns.polys[tp.toPoly]
			if !allowPoly(np) {
				continue
			}
			if !pointOnSegment2D(exitPt, tp.left, tp.right, portalEps) {
				continue
			}
			if tail >= maxLocal {
				break
			}
			childIdx := tail
			qLoc[tail] = nb
			qParent[tail] = curIdx
			tail++

			advances := polyContains(np, tVec)
			if !advances {
				if nt, _, nok := polyRayExit2D(np, sVec, dir); nok && nt > tExit+1e-9 {
					advances = true
				}
			}
			if advances {
				var rev [maxLocal]polyLoc2D
				n := 0
				for idx := childIdx; idx > 0; idx = qParent[idx] {
					rev[n] = qLoc[idx]
					n++
				}
				for i := range n {
					outChain[i] = rev[n-1-i]
				}
				return nb, outChain, n, true
			}
		}
	}
	return polyLoc2D{}, outChain, 0, false
}

// --- Shared 2D Surface-Aware Post-Processing Engine ---

type postProcessSurface2D struct {
	portalCount  int
	portalAt     func(i int) (left, right vec2)
	isBoundary   func(polyIdx int, v vec2) bool
	raycastTrace func(a, b vec2, maxAreaCost float64) navPostRayResult2D
	filter       NavFilter
	post         NavPathOptions
}

func (s *postProcessSurface2D) areaTransitionCost(from, to NavArea) float64 {
	if from == to {
		return 0
	}
	return float64(s.filter.EnterCost(to))
}

func insetPortalEndpoints2D(left, right vec2, clearance float32, leftBoundary, rightBoundary bool) (vec2, vec2) {
	if clearance <= 0 || (!leftBoundary && !rightBoundary) {
		return left, right
	}
	d := right.sub(left)
	width := d.len()
	if width <= 1e-6 {
		mid := left.add(right).scale(0.5)
		return mid, mid
	}
	insetL := 0.0
	if leftBoundary {
		insetL = float64(clearance)
	}
	insetR := 0.0
	if rightBoundary {
		insetR = float64(clearance)
	}
	if insetL+insetR >= width {
		if insetL > 0 && insetR > 0 {
			mid := left.add(right).scale(0.5)
			return mid, mid
		}
		if insetL > 0 {
			return right, right
		}
		return left, left
	}
	newL := left
	if insetL > 0 {
		newL = left.add(d.scale(insetL / width))
	}
	newR := right
	if insetR > 0 {
		newR = right.sub(d.scale(insetR / width))
	}
	return newL, newR
}

func (s *postProcessSurface2D) buildSegment(start, goal vec2) []vec2 {
	var pts []vec2
	if s.portalCount == 0 {
		if vequal(start, goal) {
			return []vec2{start}
		}
		return []vec2{start, goal}
	}
	switch s.post.PostProcess {
	case NavPathEdgeCentered:
		pts = s.buildEdgeCentered(start, goal)
	case NavPathNone:
		pts = s.buildNone(start, goal)
	default:
		pts = s.buildFunnel(start, goal)
	}
	return s.applyRoundingAndSimplify(pts)
}

func (s *postProcessSurface2D) applyRoundingAndSimplify(pts []vec2) []vec2 {
	if len(pts) < 3 || (s.post.CornerRadius <= 0 && s.post.SimplifyEpsilon <= 0) {
		return pts
	}
	// Quantize to core.Point precision so raycast checks verify exact emitted waypoints.
	for i := range pts {
		pts[i] = quantizePoint2D(pts[i])
	}
	if s.post.CornerRadius > 0 && len(pts) >= 3 {
		pts = s.roundCorners2D(pts)
	}
	if s.post.SimplifyEpsilon > 0 && len(pts) >= 3 {
		pts = s.simplifyRDP2D(pts)
	}
	return pts
}

func (s *postProcessSurface2D) portalWithClearance(i int) (vec2, vec2) {
	l, r := s.portalAt(i)
	if s.post.Clearance > 0 {
		lb := s.isBoundary(i, l)
		rb := s.isBoundary(i, r)
		l, r = insetPortalEndpoints2D(l, r, s.post.Clearance, lb, rb)
	}
	return l, r
}

func (s *postProcessSurface2D) buildEdgeCentered(start, goal vec2) []vec2 {
	out := make([]vec2, 0, s.portalCount+2)
	out = append(out, start)
	for i := range s.portalCount {
		l, r := s.portalWithClearance(i)
		mid := l.add(r).scale(0.5)
		if !vequal(out[len(out)-1], mid) {
			out = append(out, mid)
		}
	}
	if !vequal(out[len(out)-1], goal) {
		out = append(out, goal)
	} else if len(out) > 1 {
		out[len(out)-1] = goal
	}
	return out
}

func (s *postProcessSurface2D) buildNone(start, goal vec2) []vec2 {
	out := make([]vec2, 0, s.portalCount+2)
	out = append(out, start)
	cur := start
	for i := range s.portalCount {
		l, r := s.portalWithClearance(i)
		pt := bestPortalPoint(cur, goal, l, r)
		if !vequal(out[len(out)-1], pt) {
			out = append(out, pt)
		}
		cur = pt
	}
	if !vequal(out[len(out)-1], goal) {
		out = append(out, goal)
	} else if len(out) > 1 {
		out[len(out)-1] = goal
	}
	return out
}

func (s *postProcessSurface2D) buildFunnel(start, goal vec2) []vec2 {
	m := s.portalCount + 2
	portalLeft := make([]vec2, m)
	portalRight := make([]vec2, m)
	portalLeft[0] = start
	portalRight[0] = start
	for i := range s.portalCount {
		l, r := s.portalWithClearance(i)
		portalLeft[i+1] = l
		portalRight[i+1] = r
	}
	portalLeft[m-1] = goal
	portalRight[m-1] = goal

	path := []vec2{start}
	portalApex := start
	portalLeftPt := start
	portalRightPt := start
	apexIndex := 0
	leftIndex := 0
	rightIndex := 0

	for i := 1; i < m; i++ {
		left := portalLeft[i]
		right := portalRight[i]

		// Update right vertex.
		if triArea2(portalApex, portalRightPt, right) >= 0 {
			if vequal(portalApex, portalRightPt) || vequal(portalApex, portalLeftPt) || triArea2(portalApex, portalLeftPt, right) < 0 {
				portalRightPt = right
				rightIndex = i
			} else {
				if !vequal(path[len(path)-1], portalLeftPt) {
					path = append(path, portalLeftPt)
				}
				portalApex = portalLeftPt
				apexIndex = leftIndex
				portalLeftPt = portalApex
				portalRightPt = portalApex
				leftIndex = apexIndex
				rightIndex = apexIndex
				i = apexIndex
				continue
			}
		}

		// Update left vertex.
		if triArea2(portalApex, portalLeftPt, left) <= 0 {
			if vequal(portalApex, portalLeftPt) || vequal(portalApex, portalRightPt) || triArea2(portalApex, portalRightPt, left) > 0 {
				portalLeftPt = left
				leftIndex = i
			} else {
				if !vequal(path[len(path)-1], portalRightPt) {
					path = append(path, portalRightPt)
				}
				portalApex = portalRightPt
				apexIndex = rightIndex
				portalLeftPt = portalApex
				portalRightPt = portalApex
				leftIndex = apexIndex
				rightIndex = apexIndex
				i = apexIndex
				continue
			}
		}
	}

	if !vequal(path[len(path)-1], goal) {
		path = append(path, goal)
	} else if len(path) > 1 {
		path[len(path)-1] = goal
	}
	return simplifyCollinear(path)
}

func (s *postProcessSurface2D) roundCorners2D(pts []vec2) []vec2 {
	segs := s.post.CornerSegments
	radius := float64(s.post.CornerRadius)
	out := make([]vec2, 0, len(pts)+len(pts)*segs)
	out = append(out, pts[0])

	var arcBuf [maxCornerSegments2D + 2]vec2
	for i := 1; i+1 < len(pts); i++ {
		a := pts[i-1]
		b := pts[i]
		c := pts[i+1]
		inVec := a.sub(b)
		outVec := c.sub(b)
		lenIn := inVec.len()
		lenOut := outVec.len()
		if lenIn <= 1e-4 || lenOut <= 1e-4 {
			if !vequal(out[len(out)-1], b) {
				out = append(out, b)
			}
			continue
		}
		u := inVec.scale(1 / lenIn)
		v := outVec.scale(1 / lenOut)
		cosTheta := u.dot(v)
		// Skip collinear segments (0° turn) and near-180° hairpins/switchbacks.
		if cosTheta <= -0.999 || cosTheta >= 0.996 {
			if !vequal(out[len(out)-1], b) {
				out = append(out, b)
			}
			continue
		}

		prevOut := out[len(out)-1]
		origIn := s.raycastTrace(prevOut, b, 0)
		origOut := s.raycastTrace(b, c, 0)
		if origIn.blocked || origOut.blocked {
			if !vequal(prevOut, b) {
				out = append(out, b)
			}
			continue
		}
		localMaxCost := max(origIn.maxAreaCost, origOut.maxAreaCost) + 1e-9
		origStartArea := origIn.startArea
		origEndArea := origOut.endArea
		origCost := origIn.weightedCost + s.areaTransitionCost(origIn.endArea, origOut.startArea) + origOut.weightedCost
		costLimit := origCost*(1.0+1e-6) + 1e-6

		maxD := min(radius, 0.45*lenIn, 0.45*lenOut)
		roundedOK := false
		for attempt := range 5 {
			d := maxD * math.Pow(0.5, float64(attempt))
			if d < 1e-3 {
				break
			}
			t0 := quantizePoint2D(b.add(u.scale(d)))
			t1 := quantizePoint2D(b.add(v.scale(d)))
			if vequal(t0, b) || vequal(t1, b) || vequal(t0, t1) {
				continue
			}
			trIn := s.raycastTrace(prevOut, t0, localMaxCost)
			if trIn.blocked {
				continue
			}
			trOut := s.raycastTrace(t1, c, localMaxCost)
			if trOut.blocked {
				continue
			}
			candCost := s.areaTransitionCost(origStartArea, trIn.startArea) + trIn.weightedCost +
				trOut.weightedCost + s.areaTransitionCost(trOut.endArea, origEndArea)
			if candCost > costLimit {
				continue
			}

			arc := append(arcBuf[:0], t0)
			cur := t0
			prevEndArea := trIn.endArea
			arcValid := true
			for k := 1; k <= segs; k++ {
				var q vec2
				if k == segs {
					q = t1
				} else {
					t := float64(k) / float64(segs)
					om := 1.0 - t
					q = quantizePoint2D(vec2{
						x: om*om*t0.x + 2*om*t*b.x + t*t*t1.x,
						y: om*om*t0.y + 2*om*t*b.y + t*t*t1.y,
					})
					// Skip degenerate arc samples before raycasting so every check matches an emitted segment.
					if vequal(cur, q) || vequal(q, t1) {
						continue
					}
				}
				trArc := s.raycastTrace(cur, q, localMaxCost)
				if trArc.blocked {
					arcValid = false
					break
				}
				candCost += s.areaTransitionCost(prevEndArea, trArc.startArea) + trArc.weightedCost
				prevEndArea = trArc.endArea
				if candCost > costLimit {
					arcValid = false
					break
				}
				arc = append(arc, q)
				cur = q
			}
			if !arcValid {
				continue
			}
			candCost += s.areaTransitionCost(prevEndArea, trOut.startArea)
			if candCost > costLimit {
				continue
			}
			for _, pt := range arc {
				if !vequal(out[len(out)-1], pt) {
					out = append(out, pt)
				}
			}
			roundedOK = true
			break
		}
		if !roundedOK && !vequal(out[len(out)-1], b) {
			out = append(out, b)
		}
	}

	last := pts[len(pts)-1]
	if !vequal(out[len(out)-1], last) {
		out = append(out, last)
	} else if len(out) > 1 {
		out[len(out)-1] = last
	}
	return out
}

func (s *postProcessSurface2D) simplifyRDP2D(pts []vec2) []vec2 {
	n := len(pts)
	if n <= 2 {
		return pts
	}
	// Precompute per-segment local area cost and cumulative weighted cost so shortcuts
	// are capped by the local sub-path's max area cost and total weighted traversal cost.
	segOK := make([]bool, n-1)
	segMaxArea := make([]float64, n-1)
	segStartArea := make([]NavArea, n-1)
	segEndArea := make([]NavArea, n-1)
	prefixCost := make([]float64, n)
	prefixTrans := make([]float64, n)
	for i := 0; i < n-1; i++ {
		tr := s.raycastTrace(pts[i], pts[i+1], 0)
		if !tr.blocked {
			segOK[i] = true
			segMaxArea[i] = tr.maxAreaCost
			segStartArea[i] = tr.startArea
			segEndArea[i] = tr.endArea
			prefixCost[i+1] = prefixCost[i] + tr.weightedCost
			if i > 0 && segOK[i-1] {
				prefixTrans[i] = prefixTrans[i-1] + s.areaTransitionCost(segEndArea[i-1], tr.startArea)
			} else if i > 0 {
				prefixTrans[i] = prefixTrans[i-1]
			}
		} else {
			prefixCost[i+1] = prefixCost[i]
			if i > 0 {
				prefixTrans[i] = prefixTrans[i-1]
			}
		}
	}
	if n > 1 {
		prefixTrans[n-1] = prefixTrans[n-2]
	}

	eps := float64(s.post.SimplifyEpsilon)
	keep := make([]bool, n)
	keep[0] = true
	keep[n-1] = true

	var recurse func(lo, hi int)
	recurse = func(lo, hi int) {
		if hi <= lo+1 {
			return
		}
		a, b := pts[lo], pts[hi]
		maxDist := -1.0
		maxIdx := -1
		for i := lo + 1; i < hi; i++ {
			d := dist(pts[i], closestPointOnSegment(pts[i], a, b))
			if d > maxDist {
				maxDist = d
				maxIdx = i
			}
		}
		if maxDist <= eps {
			allOK := true
			localMax := 0.0
			for i := lo; i < hi; i++ {
				if !segOK[i] {
					allOK = false
					break
				}
				if segMaxArea[i] > localMax {
					localMax = segMaxArea[i]
				}
			}
			if allOK && localMax > 0 {
				origCost := (prefixCost[hi] - prefixCost[lo]) + (prefixTrans[hi-1] - prefixTrans[lo])
				tr := s.raycastTrace(a, b, localMax+1e-9)
				if !tr.blocked {
					candCost := s.areaTransitionCost(segStartArea[lo], tr.startArea) + tr.weightedCost +
						s.areaTransitionCost(tr.endArea, segEndArea[hi-1])
					if candCost <= origCost*(1.0+1e-6)+1e-6 {
						return
					}
				}
			}
		}
		split := maxIdx
		if split <= lo || split >= hi {
			split = lo + (hi-lo)/2
		}
		keep[split] = true
		recurse(lo, split)
		recurse(split, hi)
	}
	recurse(0, n-1)

	out := make([]vec2, 0, n)
	for i, pt := range pts {
		if keep[i] && (len(out) == 0 || !vequal(out[len(out)-1], pt)) {
			out = append(out, pt)
		}
	}
	last := pts[n-1]
	if len(out) > 1 && vequal(out[len(out)-1], last) {
		out[len(out)-1] = last
	}
	return out
}

// appendOffMeshLinkStartVec2 appends or coalesces a link's entry point without ever
// overwriting a prior link's distinct End waypoint.
func appendOffMeshLinkStartVec2(pts []vec2, linkStart vec2, lastLinkEndIdx int) ([]vec2, int) {
	linkStartPt := toPoint(linkStart)
	if len(pts) == 0 {
		pts = append(pts, linkStart)
		return pts, len(pts) - 1
	}
	lastIdx := len(pts) - 1
	if toPoint(pts[lastIdx]) == linkStartPt {
		return pts, lastIdx
	}
	if lastIdx != lastLinkEndIdx && vequal(pts[lastIdx], linkStart) {
		pts[lastIdx] = linkStart
		return pts, lastIdx
	}
	pts = append(pts, linkStart)
	return pts, len(pts) - 1
}

// appendOffMeshLinkStartPoint appends or coalesces a link's entry point without ever
// overwriting a prior link's distinct End waypoint.
func appendOffMeshLinkStartPoint(pts []core.Point, linkStart vec2, lastLinkEndIdx int) ([]core.Point, int) {
	linkStartPt := toPoint(linkStart)
	if len(pts) == 0 {
		pts = append(pts, linkStartPt)
		return pts, len(pts) - 1
	}
	lastIdx := len(pts) - 1
	if pts[lastIdx] == linkStartPt {
		return pts, lastIdx
	}
	if lastIdx != lastLinkEndIdx && vequal(toVec2(pts[lastIdx]), linkStart) {
		pts[lastIdx] = linkStartPt
		return pts, lastIdx
	}
	pts = append(pts, linkStartPt)
	return pts, len(pts) - 1
}

// --- NavMesh Post-Processing Entry Points ---

func (m *NavMesh) postProcessSegment2D(segStart, segGoal vec2, portalIDs []int, filter NavFilter, post NavPathOptions) []vec2 {
	if len(portalIDs) == 0 {
		if vequal(segStart, segGoal) {
			return []vec2{segStart}
		}
		return []vec2{segStart, segGoal}
	}
	surf := postProcessSurface2D{
		portalCount: len(portalIDs),
		portalAt: func(i int) (vec2, vec2) {
			p := m.portals[portalIDs[i]]
			return p.left, p.right
		},
		isBoundary: func(polyIdx int, v vec2) bool {
			return m.isBoundaryVertex2D(m.portals[portalIDs[polyIdx]].fromPoly, v, filter)
		},
		raycastTrace: func(a, b vec2, maxCost float64) navPostRayResult2D {
			return m.raycastPost2D(a, b, filter, maxCost)
		},
		filter: filter,
		post:   post,
	}
	return surf.buildSegment(segStart, segGoal)
}

func (m *NavMesh) finalizeCorridorWithOptionsInto(
	pathDst []core.Point,
	linksDst []NavPathLink,
	start, end vec2,
	portalIDs []int,
	filter NavFilter,
	post NavPathOptions,
) ([]core.Point, []NavPathLink) {
	post = sanitizeNavPathOptions(post)
	hasOffMesh := false
	for _, pid := range portalIDs {
		if m.portals[pid].offMesh {
			hasOffMesh = true
			break
		}
	}
	if !hasOffMesh {
		seg := m.postProcessSegment2D(start, end, portalIDs, filter, post)
		out := pathDst[:0]
		for _, v := range seg {
			out = append(out, toPoint(v))
		}
		return out, nil
	}

	var pts []vec2
	links := linksDst[:0]
	segStart := start
	segBegin := 0
	lastLinkEndIdx := -1
	for i, pid := range portalIDs {
		p := m.portals[pid]
		if !p.offMesh {
			continue
		}
		seg := m.postProcessSegment2D(segStart, p.left, portalIDs[segBegin:i], filter, post)
		for _, pt := range seg {
			if len(pts) == 0 || !vequal(pts[len(pts)-1], pt) {
				pts = append(pts, pt)
			}
		}
		var startIdx int
		pts, startIdx = appendOffMeshLinkStartVec2(pts, p.left, lastLinkEndIdx)
		pts = append(pts, p.endPos)
		endIdx := len(pts) - 1
		lastLinkEndIdx = endIdx
		radius, area, _, userData := m.offMeshMeta(p)
		links = append(links, NavPathLink{
			StartIndex: startIdx,
			EndIndex:   endIdx,
			FromPoly:   p.fromPoly,
			ToPoly:     p.toPoly,
			Start:      toPoint(p.left),
			End:        toPoint(p.endPos),
			Radius:     radius,
			Area:       area,
			Flags:      p.flags,
			LinkID:     p.linkID,
			UserData:   userData,
		})
		segStart = p.endPos
		segBegin = i + 1
	}
	tail := m.postProcessSegment2D(segStart, end, portalIDs[segBegin:], filter, post)
	addedTail := false
	for _, pt := range tail {
		if len(pts) == 0 || !vequal(pts[len(pts)-1], pt) {
			pts = append(pts, pt)
			addedTail = true
		}
	}
	if addedTail && len(pts) > 1 && vequal(pts[len(pts)-1], end) {
		pts[len(pts)-1] = end
	}
	out := pathDst[:0]
	for _, v := range pts {
		out = append(out, toPoint(v))
	}
	return out, links
}

func (m *NavMesh) finalizeAgentCorridorWithOptions(start, end vec2, corridor []NavPolyRef, portals []navAgentPortal, filter NavFilter, post NavPathOptions) []core.Point {
	post = sanitizeNavPathOptions(post)
	buildSeg := func(segStart, segGoal vec2, segCorridor []NavPolyRef, segPortals []navAgentPortal) []vec2 {
		if len(segPortals) == 0 {
			if vequal(segStart, segGoal) {
				return []vec2{segStart}
			}
			return []vec2{segStart, segGoal}
		}
		surf := postProcessSurface2D{
			portalCount: len(segPortals),
			portalAt: func(i int) (vec2, vec2) {
				return segPortals[i].left, segPortals[i].right
			},
			isBoundary: func(polyIdx int, v vec2) bool {
				ref := segCorridor[polyIdx]
				if !m.validRef(ref) {
					return true
				}
				return m.isBoundaryVertex2D(int(ref.Poly), v, filter)
			},
			raycastTrace: func(a, b vec2, maxCost float64) navPostRayResult2D {
				return m.raycastPost2D(a, b, filter, maxCost)
			},
			post: post,
		}
		return surf.buildSegment(segStart, segGoal)
	}

	hasOffMesh := false
	for _, p := range portals {
		if p.offMesh {
			hasOffMesh = true
			break
		}
	}
	if !hasOffMesh {
		seg := buildSeg(start, end, corridor, portals)
		out := make([]core.Point, len(seg))
		for i, v := range seg {
			out[i] = toPoint(v)
		}
		return out
	}

	var pts []vec2
	segStart := start
	segBegin := 0
	lastLinkEndIdx := -1
	for i, p := range portals {
		if !p.offMesh {
			continue
		}
		seg := buildSeg(segStart, p.left, corridor[segBegin:i+1], portals[segBegin:i])
		for _, pt := range seg {
			if len(pts) == 0 || !vequal(pts[len(pts)-1], pt) {
				pts = append(pts, pt)
			}
		}
		pts, _ = appendOffMeshLinkStartVec2(pts, p.left, lastLinkEndIdx)
		pts = append(pts, p.endPos)
		lastLinkEndIdx = len(pts) - 1
		segStart = p.endPos
		segBegin = i + 1
	}
	tail := buildSeg(segStart, end, corridor[segBegin:], portals[segBegin:])
	addedTail := false
	for _, pt := range tail {
		if len(pts) == 0 || !vequal(pts[len(pts)-1], pt) {
			pts = append(pts, pt)
			addedTail = true
		}
	}
	if addedTail && len(pts) > 1 && vequal(pts[len(pts)-1], end) {
		pts[len(pts)-1] = end
	}
	out := make([]core.Point, len(pts))
	for i, v := range pts {
		out[i] = toPoint(v)
	}
	return out
}

// --- TiledNavMesh Post-Processing Entry Points ---

func (tm *TiledNavMesh) postProcessTiledSegment2D(
	segStart, segGoal vec2,
	segCorridor []NavPolyRef,
	portalCount int,
	portalAt func(i int) (vec2, vec2),
	tightSeed func() ([]core.Point, []NavTileCoord),
	filter NavFilter,
	post NavPathOptions,
	trackExtraTiles bool,
) ([]core.Point, []NavTileCoord) {
	if portalCount == 0 {
		if vequal(segStart, segGoal) {
			return []core.Point{toPoint(segStart)}, nil
		}
		return []core.Point{toPoint(segStart), toPoint(segGoal)}, nil
	}

	surf := postProcessSurface2D{
		portalCount: portalCount,
		portalAt:    portalAt,
		isBoundary: func(polyIdx int, v vec2) bool {
			return tm.isBoundaryVertex2D(segCorridor[polyIdx], v, filter)
		},
		raycastTrace: func(a, b vec2, maxCost float64) navPostRayResult2D {
			return tm.raycastPost2D(a, b, filter, maxCost, nil)
		},
		filter: filter,
		post:   post,
	}

	var extraTiles []NavTileCoord
	var pts []vec2
	if post.PostProcess == NavPathFunnel && post.Clearance == 0 && tightSeed != nil {
		// Standard zero-clearance funnel keeps tightenTiledPath2D before rounding/simplification.
		seeded, seedExtra := tightSeed()
		extraTiles = append(extraTiles, seedExtra...)
		pts = make([]vec2, len(seeded))
		for i, p := range seeded {
			pts[i] = toVec2(p)
		}
		pts = surf.applyRoundingAndSimplify(pts)
	} else {
		pts = surf.buildSegment(segStart, segGoal)
	}

	out := make([]core.Point, len(pts))
	for i, v := range pts {
		out[i] = toPoint(v)
	}
	if trackExtraTiles && len(out) >= 2 && (post.CornerRadius > 0 || post.SimplifyEpsilon > 0) {
		visited := make(map[NavTileCoord]bool, len(segCorridor))
		for i := 0; i+1 < len(out); i++ {
			tm.raycastPost2D(toVec2(out[i]), toVec2(out[i+1]), filter, 0, visited)
		}
		for c := range visited {
			extraTiles = append(extraTiles, c)
		}
	}
	return out, extraTiles
}

func (tm *TiledNavMesh) finalizeTiledCorridorWithOptions2D(
	start, end vec2,
	chain []tiledPortal2D,
	corridor []NavPolyRef,
	filter NavFilter,
	post NavPathOptions,
) ([]core.Point, []TiledNavPathLink, []NavTileCoord) {
	post = sanitizeNavPathOptions(post)
	buildSeg := func(segStart, segGoal vec2, segChain []tiledPortal2D, segCorridor []NavPolyRef) ([]core.Point, []NavTileCoord) {
		return tm.postProcessTiledSegment2D(
			segStart, segGoal, segCorridor, len(segChain),
			func(i int) (vec2, vec2) { return segChain[i].left, segChain[i].right },
			func() ([]core.Point, []NavTileCoord) {
				return tm.tightenTiledPath2D(stringPullTiled2D(segStart, segGoal, segChain), segCorridor, filter)
			},
			filter, post, true,
		)
	}

	hasOffMesh := false
	for _, tp := range chain {
		if tp.offMesh {
			hasOffMesh = true
			break
		}
	}
	if !hasOffMesh {
		pts, extra := buildSeg(start, end, chain, corridor)
		return pts, nil, extra
	}

	var pts []core.Point
	var links []TiledNavPathLink
	var extraTiles []NavTileCoord
	segStart := start
	segBegin := 0
	lastLinkEndIdx := -1
	for i, tp := range chain {
		if !tp.offMesh {
			continue
		}
		segPts, segExtra := buildSeg(segStart, tp.left, chain[segBegin:i], corridor[segBegin:i+1])
		extraTiles = append(extraTiles, segExtra...)
		for _, pt := range segPts {
			if len(pts) == 0 || !vequal(toVec2(pts[len(pts)-1]), toVec2(pt)) {
				pts = append(pts, pt)
			}
		}
		var startIdx int
		pts, startIdx = appendOffMeshLinkStartPoint(pts, tp.left, lastLinkEndIdx)
		linkStartPt := toPoint(tp.left)
		linkEndPt := toPoint(tp.endPos)
		pts = append(pts, linkEndPt)
		endIdx := len(pts) - 1
		lastLinkEndIdx = endIdx
		radius, area, _, userData := tm.offMeshMeta(tp)
		links = append(links, TiledNavPathLink{
			StartIndex: startIdx,
			EndIndex:   endIdx,
			FromPoly:   corridor[i],
			ToPoly:     corridor[i+1],
			Start:      linkStartPt,
			End:        linkEndPt,
			Radius:     radius,
			Area:       area,
			Flags:      tp.flags,
			LinkID:     tp.linkID,
			UserData:   userData,
		})
		segStart = tp.endPos
		segBegin = i + 1
	}
	tailPts, tailExtra := buildSeg(segStart, end, chain[segBegin:], corridor[segBegin:])
	extraTiles = append(extraTiles, tailExtra...)
	addedTail := false
	for _, pt := range tailPts {
		if len(pts) == 0 || !vequal(toVec2(pts[len(pts)-1]), toVec2(pt)) {
			pts = append(pts, pt)
			addedTail = true
		}
	}
	if addedTail && len(pts) > 1 && vequal(toVec2(pts[len(pts)-1]), end) {
		pts[len(pts)-1] = toPoint(end)
	}
	return pts, links, extraTiles
}

func (tm *TiledNavMesh) finalizeTiledAgentCorridorWithOptions2D(
	start, end vec2,
	corridor []NavPolyRef,
	portals []navAgentPortal,
	filter NavFilter,
	post NavPathOptions,
) []core.Point {
	post = sanitizeNavPathOptions(post)
	buildSeg := func(segStart, segGoal vec2, segCorridor []NavPolyRef, segPortals []navAgentPortal) []core.Point {
		pts, _ := tm.postProcessTiledSegment2D(
			segStart, segGoal, segCorridor, len(segPortals),
			func(i int) (vec2, vec2) { return segPortals[i].left, segPortals[i].right },
			func() ([]core.Point, []NavTileCoord) {
				return tm.tightenTiledPath2D(stringPullAgent2D(segStart, segGoal, segPortals), segCorridor, filter)
			},
			filter, post, false,
		)
		return pts
	}

	hasOffMesh := false
	for _, p := range portals {
		if p.offMesh {
			hasOffMesh = true
			break
		}
	}
	if !hasOffMesh {
		return buildSeg(start, end, corridor, portals)
	}

	var pts []core.Point
	segStart := start
	segBegin := 0
	lastLinkEndIdx := -1
	for i, p := range portals {
		if !p.offMesh {
			continue
		}
		segPts := buildSeg(segStart, p.left, corridor[segBegin:i+1], portals[segBegin:i])
		for _, pt := range segPts {
			if len(pts) == 0 || !vequal(toVec2(pts[len(pts)-1]), toVec2(pt)) {
				pts = append(pts, pt)
			}
		}
		pts, _ = appendOffMeshLinkStartPoint(pts, p.left, lastLinkEndIdx)
		pts = append(pts, toPoint(p.endPos))
		lastLinkEndIdx = len(pts) - 1
		segStart = p.endPos
		segBegin = i + 1
	}
	tailPts := buildSeg(segStart, end, corridor[segBegin:], portals[segBegin:])
	addedTail := false
	for _, pt := range tailPts {
		if len(pts) == 0 || !vequal(toVec2(pts[len(pts)-1]), toVec2(pt)) {
			pts = append(pts, pt)
			addedTail = true
		}
	}
	if addedTail && len(pts) > 1 && vequal(toVec2(pts[len(pts)-1]), end) {
		pts[len(pts)-1] = toPoint(end)
	}
	return pts
}
