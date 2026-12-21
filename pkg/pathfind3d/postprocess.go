package pathfind3d

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// PathPostProcessMode selects how a 3D navigation polygon corridor is converted into waypoints.
type PathPostProcessMode uint8

const (
	// PathPostProcessFunnel runs XZ string-pulling (Simple Stupid Funnel Algorithm)
	// with exact 3D plane and PolyDetail surface elevation projection (default).
	PathPostProcessFunnel PathPostProcessMode = iota
	// PathPostProcessEdgeCentered routes through the midpoint of each shared portal edge
	// (inset away from boundary walls when Clearance > 0) for centered corridor traversal.
	PathPostProcessEdgeCentered
)

// String returns a human-readable name for m.
func (m PathPostProcessMode) String() string {
	switch m {
	case PathPostProcessFunnel:
		return "funnel"
	case PathPostProcessEdgeCentered:
		return "edge_centered"
	default:
		return fmt.Sprintf("pathfind3d.PathPostProcessMode(%d)", uint8(m))
	}
}

// PathPostProcessOptions configures optional 3D path post-processing after A* corridor search.
// The zero value preserves the default tight funnel path behavior with full backwards compatibility.
type PathPostProcessOptions struct {
	// Mode selects the corridor-to-waypoint strategy: PathPostProcessFunnel (default)
	// or PathPostProcessEdgeCentered.
	Mode PathPostProcessMode
	// Clearance insets boundary portal endpoints inward along each shared portal edge
	// in world units (clamped per portal so narrow doorways collapse cleanly to the portal
	// midpoint rather than inverting). Non-finite or <= 0 disables portal inset.
	Clearance float32
	// CornerRadius rounds interior horizontal turns with surface-projected quadratic arcs
	// of up to CornerRadius world units, clamped to 45% of adjacent segment lengths and
	// raycast-verified against the walkable 3D mesh so arcs never cut into unwalkable voids.
	// Non-finite or <= 0 disables corner rounding.
	CornerRadius float32
	// CornerSegments sets the number of subdivisions per rounded corner arc
	// (default 4 when <= 0, clamped to [1, 16]).
	CornerSegments int
	// SimplifyEpsilon enables surface-safe 3D Ramer-Douglas-Peucker simplification after
	// smoothing and rounding, removing redundant waypoints only when 3D deviation stays
	// within SimplifyEpsilon and the direct segment remains strictly on allowed walkable
	// polygons without increasing area cost. Non-finite or <= 0 disables simplification.
	SimplifyEpsilon float32
}

// IsZero reports whether o selects the default tight funnel with no clearance inset,
// corner rounding, or RDP simplification (treating non-finite or non-positive values as disabled).
func (o PathPostProcessOptions) IsZero() bool {
	s := sanitizePostProcess(o)
	return s.Mode == PathPostProcessFunnel && s.Clearance == 0 && s.CornerRadius == 0 && s.SimplifyEpsilon == 0
}

func sanitizePostProcess(o PathPostProcessOptions) PathPostProcessOptions {
	if o.Mode != PathPostProcessFunnel && o.Mode != PathPostProcessEdgeCentered {
		o.Mode = PathPostProcessFunnel
	}
	if !isFinite32(o.Clearance) || o.Clearance <= 0 {
		o.Clearance = 0
	}
	if !isFinite32(o.CornerRadius) || o.CornerRadius <= 0 {
		o.CornerRadius = 0
	}
	if o.CornerRadius > 0 {
		if o.CornerSegments <= 0 {
			o.CornerSegments = 4
		} else if o.CornerSegments > 16 {
			o.CornerSegments = 16
		}
	} else {
		o.CornerSegments = 0
	}
	if !isFinite32(o.SimplifyEpsilon) || o.SimplifyEpsilon <= 0 {
		o.SimplifyEpsilon = 0
	}
	return o
}

// --- Boundary Vertex Detection for Portal Clearance Inset ---

// edgeCoveredNearVertexNavMesh reports whether poly's edge a->b has an allowed shared-edge
// link covering the neighborhood of endpoint anchor (which lies on a->b).
func filterAllowsPolyWithCost(filter NavFilter, area NavArea, flags NavFlags) bool {
	if !filter.Allows(area, flags) {
		return false
	}
	c := filter.AreaCost(area)
	return c > 0 && !math.IsNaN(c) && !math.IsInf(c, 0)
}

func (nm *NavMesh) edgeCoveredNearVertex(poly *NavPoly, a, b, anchor math3d.Vec3, filter NavFilter) bool {
	dx, dz := float64(b.X-a.X), float64(b.Z-a.Z)
	edgeLen := math.Hypot(dx, dz)
	if edgeLen <= 1e-6 {
		return true
	}
	// Step slightly away from anchor along the edge toward the opposite endpoint.
	ux, uz := dx/edgeLen, dz/edgeLen
	da := math.Hypot(float64(anchor.X-a.X), float64(anchor.Z-a.Z))
	db := math.Hypot(float64(anchor.X-b.X), float64(anchor.Z-b.Z))
	step := min(edgeLen*0.25, 0.05)
	var px, pz float64
	if da <= db {
		px = float64(anchor.X) + ux*step
		pz = float64(anchor.Z) + uz*step
	} else {
		px = float64(anchor.X) - ux*step
		pz = float64(anchor.Z) - uz*step
	}
	for _, link := range poly.Links {
		if link.OffMesh {
			continue
		}
		np := &nm.Polys[link.Neighbor]
		if !filterAllowsPolyWithCost(filter, np.Area, np.Flags) {
			continue
		}
		if pointOnSegmentXZ(px, pz, link.Left, link.Right, sharedEdgeEps*2) {
			return true
		}
	}
	return false
}

// isBoundaryVertexNavMesh reports whether vertex v on startPoly touches any non-traversable
// mesh boundary edge in the 1-ring of allowed polygons around v.
func (nm *NavMesh) isBoundaryVertex(startPoly int, v math3d.Vec3, filter NavFilter) bool {
	const maxFan = 16
	var queue [maxFan]int
	queue[0] = startPoly
	head, tail := 0, 1
	vx, vz := float64(v.X), float64(v.Z)
	const vertEps = float64(sharedEdgeEps) * 2
	const vertEps2 = vertEps * vertEps

	for head < tail {
		cur := queue[head]
		head++
		poly := &nm.Polys[cur]
		vs := poly.Vertices
		n := len(vs)
		for i := range n {
			a := vs[i]
			b := vs[(i+1)%n]
			da2 := float64(a.X-v.X)*float64(a.X-v.X) + float64(a.Z-v.Z)*float64(a.Z-v.Z)
			db2 := float64(b.X-v.X)*float64(b.X-v.X) + float64(b.Z-v.Z)*float64(b.Z-v.Z)
			if da2 <= vertEps2 || db2 <= vertEps2 {
				if !nm.edgeCoveredNearVertex(poly, a, b, v, filter) {
					return true
				}
			} else if pointOnSegmentXZ(vx, vz, a, b, vertEps) {
				// T-junction midpoint on edge a->b: both directions along a->b must be covered.
				if !nm.edgeCoveredNearVertex(poly, v, a, v, filter) || !nm.edgeCoveredNearVertex(poly, v, b, v, filter) {
					return true
				}
			}
		}
		for _, link := range poly.Links {
			if link.OffMesh || tail >= maxFan {
				continue
			}
			np := &nm.Polys[link.Neighbor]
			if !filter.Allows(np.Area, np.Flags) {
				continue
			}
			if !pointOnSegmentXZ(vx, vz, link.Left, link.Right, vertEps) {
				continue
			}
			seen := false
			for k := range tail {
				if queue[k] == link.Neighbor {
					seen = true
					break
				}
			}
			if !seen {
				queue[tail] = link.Neighbor
				tail++
			}
		}
	}
	return false
}

func (tm *TiledNavMesh) edgeCoveredNearVertex(slot *navTileSlot3D, polyIdx int32, a, b, anchor math3d.Vec3, filter NavFilter) bool {
	dx, dz := float64(b.X-a.X), float64(b.Z-a.Z)
	edgeLen := math.Hypot(dx, dz)
	if edgeLen <= 1e-6 {
		return true
	}
	ux, uz := dx/edgeLen, dz/edgeLen
	da := math.Hypot(float64(anchor.X-a.X), float64(anchor.Z-a.Z))
	db := math.Hypot(float64(anchor.X-b.X), float64(anchor.Z-b.Z))
	step := min(edgeLen*0.25, 0.05)
	var px, pz float64
	if da <= db {
		px = float64(anchor.X) + ux*step
		pz = float64(anchor.Z) + uz*step
	} else {
		px = float64(anchor.X) - ux*step
		pz = float64(anchor.Z) - uz*step
	}
	for _, lid := range slot.polyLinks[polyIdx] {
		tl := slot.links[lid]
		if tl.offMesh {
			continue
		}
		ns := tm.slots[tl.toSlot]
		if ns == nil {
			continue
		}
		np := &ns.polys[tl.toPoly]
		if !filterAllowsPolyWithCost(filter, np.Area, np.Flags) {
			continue
		}
		if pointOnSegmentXZ(px, pz, tl.left, tl.right, sharedEdgeEps*2) {
			return true
		}
	}
	return false
}

func (tm *TiledNavMesh) isBoundaryVertex(startRef NavPolyRef, v math3d.Vec3, filter NavFilter) bool {
	startSlot, _ := tm.resolveRef(startRef)
	if startSlot == nil {
		return true
	}
	const maxFan = 16
	var queue [maxFan]polyLoc3D
	queue[0] = polyLoc3D{slot: startSlot.slotID, poly: startRef.Poly}
	head, tail := 0, 1
	vx, vz := float64(v.X), float64(v.Z)
	const vertEps = float64(sharedEdgeEps) * 2
	const vertEps2 = vertEps * vertEps

	for head < tail {
		cur := queue[head]
		head++
		slot := tm.slots[cur.slot]
		if slot == nil {
			continue
		}
		poly := &slot.polys[cur.poly]
		vs := poly.Vertices
		n := len(vs)
		for i := range n {
			a := vs[i]
			b := vs[(i+1)%n]
			da2 := float64(a.X-v.X)*float64(a.X-v.X) + float64(a.Z-v.Z)*float64(a.Z-v.Z)
			db2 := float64(b.X-v.X)*float64(b.X-v.X) + float64(b.Z-v.Z)*float64(b.Z-v.Z)
			if da2 <= vertEps2 || db2 <= vertEps2 {
				if !tm.edgeCoveredNearVertex(slot, cur.poly, a, b, v, filter) {
					return true
				}
			} else if pointOnSegmentXZ(vx, vz, a, b, vertEps) {
				if !tm.edgeCoveredNearVertex(slot, cur.poly, v, a, v, filter) || !tm.edgeCoveredNearVertex(slot, cur.poly, v, b, v, filter) {
					return true
				}
			}
		}
		for _, lid := range slot.polyLinks[cur.poly] {
			tl := slot.links[lid]
			if tl.offMesh || tail >= maxFan {
				continue
			}
			ns := tm.slots[tl.toSlot]
			if ns == nil {
				continue
			}
			np := &ns.polys[tl.toPoly]
			if !filter.Allows(np.Area, np.Flags) {
				continue
			}
			if !pointOnSegmentXZ(vx, vz, tl.left, tl.right, vertEps) {
				continue
			}
			cand := polyLoc3D{slot: tl.toSlot, poly: tl.toPoly}
			seen := false
			for k := range tail {
				if queue[k] == cand {
					seen = true
					break
				}
			}
			if !seen {
				queue[tail] = cand
				tail++
			}
		}
	}
	return false
}

// --- Shared Surface-Aware 3D Post-Processing Engine ---

type postProcessRayTrace struct {
	hitPt     math3d.Vec3
	hitPoly   *NavPoly
	blocked   bool
	crossings []math3d.Vec3
}

type postProcessSurface struct {
	polyCount    int
	portalCount  int
	polyAt       func(i int) *NavPoly
	portalAt     func(i int) (left, right math3d.Vec3)
	isBoundary   func(polyIdx int, v math3d.Vec3) bool
	raycastTrace func(a, b math3d.Vec3, maxAreaCost float64, needCrossings bool) postProcessRayTrace
	filter       NavFilter
	post         PathPostProcessOptions
}

func insetPortalEndpoints(left, right math3d.Vec3, poly *NavPoly, clearance float32, leftBoundary, rightBoundary bool) (math3d.Vec3, math3d.Vec3) {
	if clearance <= 0 || (!leftBoundary && !rightBoundary) {
		return left, right
	}
	dx, dz := float64(right.X-left.X), float64(right.Z-left.Z)
	width := math.Hypot(dx, dz)
	if width <= 1e-6 {
		mid := left.Lerp(right, 0.5)
		if poly != nil {
			mid.Y = poly.HeightAt(mid.X, mid.Z)
		}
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
			insetL = width * 0.5
			insetR = width * 0.5
		} else if insetL > 0 {
			insetL = width
		} else {
			insetR = width
		}
	}
	tL := float32(insetL / width)
	tR := float32(1.0 - insetR/width)
	newL := left.Lerp(right, tL)
	newR := left.Lerp(right, tR)
	if poly != nil {
		newL.Y = poly.HeightAt(newL.X, newL.Z)
		newR.Y = poly.HeightAt(newR.X, newR.Z)
	}
	return newL, newR
}

func (s *postProcessSurface) maxCorridorAreaCost() float64 {
	maxCost := 0.0
	for i := range s.polyCount {
		c := s.filter.AreaCost(s.polyAt(i).Area)
		if c > maxCost && !math.IsNaN(c) && !math.IsInf(c, 0) {
			maxCost = c
		}
	}
	if maxCost <= 0 {
		return 1.0
	}
	return maxCost + 1e-9
}

func (s *postProcessSurface) buildSegment(start, goal math3d.Vec3) []math3d.Vec3 {
	var pts []math3d.Vec3
	if s.portalCount == 0 {
		if start.ApproxEqual(goal, 1e-4) {
			return []math3d.Vec3{start}
		}
		pts = append(pts, start)
		if s.polyCount > 0 && s.polyAt(0).Detail != nil {
			pts = appendDetailSegmentCrossings(pts, s.polyAt(0), start, goal)
		}
		pts = append(pts, goal)
	} else if s.post.Mode == PathPostProcessEdgeCentered {
		pts = s.buildEdgeCentered(start, goal)
	} else {
		pts = s.buildFunnel(start, goal)
	}

	maxCost := s.maxCorridorAreaCost()
	if s.post.CornerRadius > 0 && len(pts) >= 3 {
		pts = s.roundCorners3D(pts, maxCost)
	}
	if s.post.SimplifyEpsilon > 0 && len(pts) >= 3 {
		pts = s.simplifyRDP3D(pts, maxCost)
	}
	return pts
}

func (s *postProcessSurface) buildEdgeCentered(start, goal math3d.Vec3) []math3d.Vec3 {
	out := make([]math3d.Vec3, 0, s.portalCount+2)
	out = append(out, start)
	prev := start
	for i := range s.portalCount {
		pA := s.polyAt(i)
		l, r := s.portalAt(i)
		if s.post.Clearance > 0 {
			lb := s.isBoundary(i, l)
			rb := s.isBoundary(i, r)
			l, r = insetPortalEndpoints(l, r, pA, s.post.Clearance, lb, rb)
		}
		mid := l.Lerp(r, 0.5)
		mid.Y = pA.HeightAt(mid.X, mid.Z)
		if pA.Detail != nil {
			out = appendDetailSegmentCrossings(out, pA, prev, mid)
		}
		if !out[len(out)-1].ApproxEqual(mid, 1e-4) {
			out = append(out, mid)
		}
		prev = mid
	}
	lastPoly := s.polyAt(s.portalCount)
	if lastPoly.Detail != nil {
		out = appendDetailSegmentCrossings(out, lastPoly, prev, goal)
	}
	if !out[len(out)-1].ApproxEqual(goal, 1e-4) {
		out = append(out, goal)
	}
	return out
}

func (s *postProcessSurface) buildFunnel(start, goal math3d.Vec3) []math3d.Vec3 {
	m := s.portalCount + 2
	portalLeft := make([]math3d.Vec3, m)
	portalRight := make([]math3d.Vec3, m)
	portalLeft[0] = start
	portalRight[0] = start
	for i := range s.portalCount {
		l, r := s.portalAt(i)
		if s.post.Clearance > 0 {
			pA := s.polyAt(i)
			lb := s.isBoundary(i, l)
			rb := s.isBoundary(i, r)
			l, r = insetPortalEndpoints(l, r, pA, s.post.Clearance, lb, rb)
		}
		portalLeft[i+1] = l
		portalRight[i+1] = r
	}
	portalLeft[m-1] = goal
	portalRight[m-1] = goal

	corners := []funnelCorner{{pos: start, portalIdx: 0}}
	portalApex := start
	leftPt := start
	rightPt := start
	apexIdx, leftIdx, rightIdx := 0, 0, 0

	for i := 1; i < m; i++ {
		left := portalLeft[i]
		right := portalRight[i]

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

	out := make([]math3d.Vec3, 0, len(corners)+s.portalCount)
	out = append(out, corners[0].pos)
	for c := 1; c < len(corners); c++ {
		prev := corners[c-1]
		next := corners[c]
		segFrom := prev.pos
		for j := prev.portalIdx + 1; j < next.portalIdx; j++ {
			pA := s.polyAt(j - 1)
			pB := s.polyAt(j)
			if samePlane(pA, pB) {
				continue
			}
			origL, origR := s.portalAt(j - 1)
			param := intersectXZPortalParam(prev.pos, next.pos, origL, origR)
			cross := origL.Lerp(origR, param)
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
		if lastPolyIdx >= 0 && lastPolyIdx < s.polyCount && s.polyAt(lastPolyIdx).Detail != nil {
			out = appendDetailSegmentCrossings(out, s.polyAt(lastPolyIdx), segFrom, next.pos)
		}
		if !out[len(out)-1].ApproxEqual(next.pos, 1e-4) {
			out = append(out, next.pos)
		}
	}
	return out
}

func (s *postProcessSurface) roundCorners3D(pts []math3d.Vec3, maxCost float64) []math3d.Vec3 {
	segs := s.post.CornerSegments
	radius := float64(s.post.CornerRadius)
	out := make([]math3d.Vec3, 0, len(pts)+len(pts)*segs)
	out = append(out, pts[0])

	var arcBuf [20]math3d.Vec3
	for i := 1; i+1 < len(pts); i++ {
		a := pts[i-1]
		b := pts[i]
		c := pts[i+1]
		inX, inZ := float64(a.X-b.X), float64(a.Z-b.Z)
		outX, outZ := float64(c.X-b.X), float64(c.Z-b.Z)
		lenIn := math.Hypot(inX, inZ)
		lenOut := math.Hypot(outX, outZ)
		if lenIn <= 1e-4 || lenOut <= 1e-4 {
			if !out[len(out)-1].ApproxEqual(b, 1e-4) {
				out = append(out, b)
			}
			continue
		}
		ux, uz := inX/lenIn, inZ/lenIn
		vx, vz := outX/lenOut, outZ/lenOut
		cosTheta := ux*vx + uz*vz
		// Do not round collinear XZ segments (pure vertical slope bends) or near-180° hairpins/switchbacks.
		if cosTheta <= -0.999 || cosTheta >= 0.999 {
			if !out[len(out)-1].ApproxEqual(b, 1e-4) {
				out = append(out, b)
			}
			continue
		}

		maxD := min(radius, 0.45*lenIn, 0.45*lenOut)
		prevOut := out[len(out)-1]
		roundedOK := false
		for attempt := range 5 {
			d := maxD * math.Pow(0.5, float64(attempt))
			if d < 1e-3 {
				break
			}
			t0XZ := math3d.Vec3{X: float32(float64(b.X) + ux*d), Y: b.Y, Z: float32(float64(b.Z) + uz*d)}
			t1XZ := math3d.Vec3{X: float32(float64(b.X) + vx*d), Y: b.Y, Z: float32(float64(b.Z) + vz*d)}

			tr0 := s.raycastTrace(b, t0XZ, maxCost, false)
			if tr0.blocked {
				continue
			}
			t0 := tr0.hitPt
			trPrev := s.raycastTrace(prevOut, t0, maxCost, true)
			if trPrev.blocked || math.Abs(float64(trPrev.hitPt.Y-t0.Y)) > float64(sharedEdgeEps) {
				continue
			}
			tr1 := s.raycastTrace(b, t1XZ, maxCost, false)
			if tr1.blocked {
				continue
			}
			t1 := tr1.hitPt
			trC := s.raycastTrace(t1, c, maxCost, false)
			if trC.blocked || math.Abs(float64(trC.hitPt.Y-c.Y)) > float64(sharedEdgeEps) {
				continue
			}

			arc := append(arcBuf[:0], trPrev.crossings...)
			if len(arc) == 0 || !arc[len(arc)-1].ApproxEqual(t0, 1e-4) {
				arc = append(arc, t0)
			}
			cur := t0
			arcValid := true
			for k := 1; k <= segs; k++ {
				t := float64(k) / float64(segs)
				om := 1.0 - t
				qx := om*om*float64(t0.X) + 2*om*t*float64(b.X) + t*t*float64(t1.X)
				qz := om*om*float64(t0.Z) + 2*om*t*float64(b.Z) + t*t*float64(t1.Z)
				qTarget := math3d.Vec3{X: float32(qx), Y: cur.Y, Z: float32(qz)}
				if k == segs {
					qTarget = t1
				}
				tr := s.raycastTrace(cur, qTarget, maxCost, true)
				if tr.blocked {
					arcValid = false
					break
				}
				if k == segs && math.Abs(float64(tr.hitPt.Y-t1.Y)) > float64(sharedEdgeEps) {
					arcValid = false
					break
				}
				for _, cp := range tr.crossings {
					if !arc[len(arc)-1].ApproxEqual(cp, 1e-4) {
						arc = append(arc, cp)
					}
				}
				if !arc[len(arc)-1].ApproxEqual(tr.hitPt, 1e-4) {
					arc = append(arc, tr.hitPt)
				}
				cur = tr.hitPt
			}
			if !arcValid {
				continue
			}
			for _, pt := range arc {
				if !out[len(out)-1].ApproxEqual(pt, 1e-4) {
					out = append(out, pt)
				}
			}
			roundedOK = true
			break
		}
		if !roundedOK && !out[len(out)-1].ApproxEqual(b, 1e-4) {
			out = append(out, b)
		}
	}

	last := pts[len(pts)-1]
	if !out[len(out)-1].ApproxEqual(last, 1e-4) {
		out = append(out, last)
	}
	return out
}

func pointToSegmentDist3D(p, a, b math3d.Vec3) float64 {
	abx, aby, abz := float64(b.X-a.X), float64(b.Y-a.Y), float64(b.Z-a.Z)
	l2 := abx*abx + aby*aby + abz*abz
	if l2 <= 1e-18 {
		return dist3D(p, a)
	}
	t := ((float64(p.X-a.X) * abx) + (float64(p.Y-a.Y) * aby) + (float64(p.Z-a.Z) * abz)) / l2
	t = min(max(t, 0), 1)
	cx := float64(a.X) + abx*t
	cy := float64(a.Y) + aby*t
	cz := float64(a.Z) + abz*t
	dx, dy, dz := float64(p.X)-cx, float64(p.Y)-cy, float64(p.Z)-cz
	return math.Sqrt(dx*dx + dy*dy + dz*dz)
}

func (s *postProcessSurface) simplifyRDP3D(pts []math3d.Vec3, maxCost float64) []math3d.Vec3 {
	n := len(pts)
	if n <= 2 {
		return pts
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
			d := pointToSegmentDist3D(pts[i], a, b)
			if d > maxDist {
				maxDist = d
				maxIdx = i
			}
		}
		if maxDist <= eps {
			tr := s.raycastTrace(a, b, maxCost, true)
			if !tr.blocked && math.Abs(float64(tr.hitPt.Y-b.Y)) <= float64(sharedEdgeEps) {
				surfaceOK := true
				for _, cp := range tr.crossings {
					if pointToSegmentDist3D(cp, a, b) > eps {
						surfaceOK = false
						break
					}
				}
				if surfaceOK {
					return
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

	out := make([]math3d.Vec3, 0, n)
	for i, pt := range pts {
		if keep[i] && (len(out) == 0 || !out[len(out)-1].ApproxEqual(pt, 1e-4)) {
			out = append(out, pt)
		}
	}
	return out
}

// --- NavMesh & TiledNavMesh Surface-Tracing Raycasts with Max Area Cost ---

func (nm *NavMesh) raycastWithCostTrace(start, target math3d.Vec3, filter NavFilter, maxAreaCost float64, needCrossings bool) postProcessRayTrace {
	if nm == nil || len(nm.Polys) == 0 || !isFiniteVec3(start) || !isFiniteVec3(target) {
		return postProcessRayTrace{hitPt: start, blocked: true}
	}
	allowPoly := func(p *NavPoly) bool {
		if !filter.Allows(p.Area, p.Flags) {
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
	tol := nm.VerticalTolerance
	if tol <= 0 {
		tol = defaultVerticalTolerance
	}
	var startBuf [16]int
	rawStarts := nm.bvhFindPolysAt(start, tol, filter, maxAreaCost > 0, startBuf[:0])
	// Restrict start candidates to the vertical level matching start.Y so stacked floors never jump.
	minDY := math.Inf(1)
	starts := startBuf[:0]
	for _, idx := range rawStarts {
		p := &nm.Polys[idx]
		if !allowPoly(p) {
			continue
		}
		dy := math.Abs(float64(p.HeightAt(start.X, start.Z) - start.Y))
		if dy < minDY {
			minDY = dy
		}
		starts = append(starts, idx)
	}
	if len(starts) == 0 {
		return postProcessRayTrace{hitPt: start, blocked: true}
	}
	if len(starts) > 1 {
		vertCutoff := minDY + float64(sharedEdgeEps)*2
		n := 0
		for _, idx := range starts {
			if math.Abs(float64(nm.Polys[idx].HeightAt(start.X, start.Z)-start.Y)) <= vertCutoff {
				starts[n] = idx
				n++
			}
		}
		starts = starts[:n]
	}
	startPoly := nm.pickBestRayStartPoly(starts, start, target)

	sx, sz := float64(start.X), float64(start.Z)
	tx, tz := float64(target.X), float64(target.Z)
	dx, dz := tx-sx, tz-sz
	tfX, tfZ := target.X, target.Z
	var crossings []math3d.Vec3

	sp := &nm.Polys[startPoly]
	segFrom := math3d.Vec3{X: start.X, Y: sp.HeightAt(start.X, start.Z), Z: start.Z}
	if dx*dx+dz*dz < 1e-12 || sp.ContainsXZ(tfX, tfZ) {
		endPt := math3d.Vec3{X: tfX, Y: sp.HeightAt(tfX, tfZ), Z: tfZ}
		if needCrossings && sp.Detail != nil {
			crossings = appendDetailSegmentCrossings(crossings, sp, segFrom, endPt)
		}
		return postProcessRayTrace{hitPt: endPt, hitPoly: sp, blocked: false, crossings: crossings}
	}

	curPoly := startPoly
	curT := 0.0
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

	recordTransition := func(fromPoly, toPoly *NavPoly, ex, ez float64) {
		exitX, exitZ := float32(ex), float32(ez)
		exitPt := math3d.Vec3{X: exitX, Y: fromPoly.HeightAt(exitX, exitZ), Z: exitZ}
		if needCrossings {
			if fromPoly.Detail != nil {
				crossings = appendDetailSegmentCrossings(crossings, fromPoly, segFrom, exitPt)
			}
			if !samePlane(fromPoly, toPoly) || fromPoly.Detail != nil || toPoly.Detail != nil {
				if len(crossings) == 0 || !crossings[len(crossings)-1].ApproxEqual(exitPt, 1e-4) {
					crossings = append(crossings, exitPt)
				}
			}
		}
		segFrom = math3d.Vec3{X: exitX, Y: toPoly.HeightAt(exitX, exitZ), Z: exitZ}
	}

	maxSteps := len(nm.Polys) + 2
	for range maxSteps {
		poly := &nm.Polys[curPoly]
		if poly.ContainsXZ(tfX, tfZ) {
			endPt := math3d.Vec3{X: tfX, Y: poly.HeightAt(tfX, tfZ), Z: tfZ}
			if needCrossings && poly.Detail != nil {
				crossings = appendDetailSegmentCrossings(crossings, poly, segFrom, endPt)
			}
			return postProcessRayTrace{hitPt: endPt, hitPoly: poly, blocked: false, crossings: crossings}
		}
		tExit, _, _, ok := polyRayExitXZ(poly, sx, sz, dx, dz)
		if !ok {
			ex, ez := float32(sx+dx*curT), float32(sz+dz*curT)
			return postProcessRayTrace{hitPt: math3d.Vec3{X: ex, Y: poly.HeightAt(ex, ez), Z: ez}, hitPoly: poly, blocked: true}
		}
		if tExit < curT {
			tExit = curT
		}
		if tExit >= 1.0-1e-9 {
			if poly.ContainsXZ(tfX, tfZ) {
				endPt := math3d.Vec3{X: tfX, Y: poly.HeightAt(tfX, tfZ), Z: tfZ}
				if needCrossings && poly.Detail != nil {
					crossings = appendDetailSegmentCrossings(crossings, poly, segFrom, endPt)
				}
				return postProcessRayTrace{hitPt: endPt, hitPoly: poly, blocked: false, crossings: crossings}
			}
			tExit = 1.0
		}
		ex, ez := sx+dx*tExit, sz+dz*tExit

		nextPoly := -1
		bestNextT := tExit + 1e-9
		reachedTarget := false
		for _, link := range poly.Links {
			if link.OffMesh || hasVisited(link.Neighbor) {
				continue
			}
			np := &nm.Polys[link.Neighbor]
			if !allowPoly(np) {
				continue
			}
			if !pointOnSegmentXZ(ex, ez, link.Left, link.Right, sharedEdgeEps) {
				continue
			}
			if np.ContainsXZ(tfX, tfZ) {
				nextPoly = link.Neighbor
				reachedTarget = true
				break
			}
			nt, _, _, nok := polyRayExitXZ(np, sx, sz, dx, dz)
			if nok && (nt > bestNextT || (nextPoly >= 0 && nt == bestNextT && link.Neighbor < nextPoly)) {
				bestNextT = nt
				nextPoly = link.Neighbor
			}
		}
		if reachedTarget || nextPoly >= 0 {
			np := &nm.Polys[nextPoly]
			recordTransition(poly, np, ex, ez)
			curPoly = nextPoly
			curT = tExit
			visited = append(visited, curPoly)
			if reachedTarget {
				endPt := math3d.Vec3{X: tfX, Y: np.HeightAt(tfX, tfZ), Z: tfZ}
				if needCrossings && np.Detail != nil {
					crossings = appendDetailSegmentCrossings(crossings, np, segFrom, endPt)
				}
				return postProcessRayTrace{hitPt: endPt, hitPoly: np, blocked: false, crossings: crossings}
			}
			continue
		}

		// Corner bridge across shared vertices (e.g. 4-quad grid corners).
		bridgePoly := nm.findCornerBridgeCost3D(curPoly, ex, ez, sx, sz, dx, dz, tfX, tfZ, tExit, allowPoly, hasVisited)
		if bridgePoly >= 0 {
			np := &nm.Polys[bridgePoly]
			recordTransition(poly, np, ex, ez)
			curPoly = bridgePoly
			curT = tExit
			visited = append(visited, curPoly)
			continue
		}

		hx, hz := float32(ex), float32(ez)
		return postProcessRayTrace{hitPt: math3d.Vec3{X: hx, Y: poly.HeightAt(hx, hz), Z: hz}, hitPoly: poly, blocked: true}
	}

	ex, ez := float32(sx+dx*curT), float32(sz+dz*curT)
	poly := &nm.Polys[curPoly]
	return postProcessRayTrace{hitPt: math3d.Vec3{X: ex, Y: poly.HeightAt(ex, ez), Z: ez}, hitPoly: poly, blocked: true}
}

func (tm *TiledNavMesh) raycastWithCostTrace(
	start, target math3d.Vec3,
	filter NavFilter,
	maxAreaCost float64,
	needCrossings bool,
	extraTiles *[]world3d.ChunkCoord,
) postProcessRayTrace {
	if tm == nil || len(tm.tiles) == 0 || !isFiniteVec3(start) || !isFiniteVec3(target) {
		return postProcessRayTrace{hitPt: start, blocked: true}
	}
	allowPoly := func(p *NavPoly) bool {
		if !filter.Allows(p.Area, p.Flags) {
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
	rawStarts := tm.findPolyLocsAt(start, filter, maxAreaCost > 0)
	// Restrict start candidates to the vertical level matching start.Y so stacked floors never jump.
	minDY := math.Inf(1)
	starts := make([]polyLoc3D, 0, len(rawStarts))
	for _, loc := range rawStarts {
		p := &tm.slots[loc.slot].polys[loc.poly]
		if !allowPoly(p) {
			continue
		}
		dy := math.Abs(float64(p.HeightAt(start.X, start.Z) - start.Y))
		if dy < minDY {
			minDY = dy
		}
		starts = append(starts, loc)
	}
	if len(starts) == 0 {
		return postProcessRayTrace{hitPt: start, blocked: true}
	}
	if len(starts) > 1 {
		vertCutoff := minDY + float64(sharedEdgeEps)*2
		n := 0
		for _, loc := range starts {
			p := &tm.slots[loc.slot].polys[loc.poly]
			if math.Abs(float64(p.HeightAt(start.X, start.Z)-start.Y)) <= vertCutoff {
				starts[n] = loc
				n++
			}
		}
		starts = starts[:n]
	}

	curLoc := starts[0]
	sx, sz := float64(start.X), float64(start.Z)
	tx, tz := float64(target.X), float64(target.Z)
	dx, dz := tx-sx, tz-sz
	tfX, tfZ := target.X, target.Z
	if len(starts) > 1 && dx*dx+dz*dz >= 1e-12 {
		bestT := -1.0
		for _, loc := range starts {
			poly := &tm.slots[loc.slot].polys[loc.poly]
			if poly.ContainsXZ(tfX, tfZ) {
				curLoc = loc
				break
			}
			tExit, _, _, ok := polyRayExitXZ(poly, sx, sz, dx, dz)
			if ok && tExit > bestT {
				bestT = tExit
				curLoc = loc
			}
		}
	}

	curSlot := tm.slots[curLoc.slot]
	if extraTiles != nil {
		*extraTiles = append(*extraTiles, curSlot.coord)
	}
	var crossings []math3d.Vec3
	sp := &curSlot.polys[curLoc.poly]
	segFrom := math3d.Vec3{X: start.X, Y: sp.HeightAt(start.X, start.Z), Z: start.Z}
	if dx*dx+dz*dz < 1e-12 || sp.ContainsXZ(tfX, tfZ) {
		endPt := math3d.Vec3{X: tfX, Y: sp.HeightAt(tfX, tfZ), Z: tfZ}
		if needCrossings && sp.Detail != nil {
			crossings = appendDetailSegmentCrossings(crossings, sp, segFrom, endPt)
		}
		return postProcessRayTrace{hitPt: endPt, hitPoly: sp, blocked: false, crossings: crossings}
	}

	curT := 0.0
	visited := make(map[polyLoc3D]bool, 16)
	visited[curLoc] = true

	recordTransition := func(fromPoly, toPoly *NavPoly, ex, ez float64) {
		exitX, exitZ := float32(ex), float32(ez)
		exitPt := math3d.Vec3{X: exitX, Y: fromPoly.HeightAt(exitX, exitZ), Z: exitZ}
		if needCrossings {
			if fromPoly.Detail != nil {
				crossings = appendDetailSegmentCrossings(crossings, fromPoly, segFrom, exitPt)
			}
			if !samePlane(fromPoly, toPoly) || fromPoly.Detail != nil || toPoly.Detail != nil {
				if len(crossings) == 0 || !crossings[len(crossings)-1].ApproxEqual(exitPt, 1e-4) {
					crossings = append(crossings, exitPt)
				}
			}
		}
		segFrom = math3d.Vec3{X: exitX, Y: toPoly.HeightAt(exitX, exitZ), Z: exitZ}
	}

	maxSteps := tm.polyCount + 4
	for range maxSteps {
		slot := tm.slots[curLoc.slot]
		if extraTiles != nil {
			*extraTiles = append(*extraTiles, slot.coord)
		}
		poly := &slot.polys[curLoc.poly]
		if poly.ContainsXZ(tfX, tfZ) {
			endPt := math3d.Vec3{X: tfX, Y: poly.HeightAt(tfX, tfZ), Z: tfZ}
			if needCrossings && poly.Detail != nil {
				crossings = appendDetailSegmentCrossings(crossings, poly, segFrom, endPt)
			}
			return postProcessRayTrace{hitPt: endPt, hitPoly: poly, blocked: false, crossings: crossings}
		}
		tExit, _, _, ok := polyRayExitXZ(poly, sx, sz, dx, dz)
		if !ok {
			ex, ez := float32(sx+dx*curT), float32(sz+dz*curT)
			return postProcessRayTrace{hitPt: math3d.Vec3{X: ex, Y: poly.HeightAt(ex, ez), Z: ez}, hitPoly: poly, blocked: true}
		}
		if tExit < curT {
			tExit = curT
		}
		if tExit >= 1.0-1e-9 {
			if poly.ContainsXZ(tfX, tfZ) {
				endPt := math3d.Vec3{X: tfX, Y: poly.HeightAt(tfX, tfZ), Z: tfZ}
				if needCrossings && poly.Detail != nil {
					crossings = appendDetailSegmentCrossings(crossings, poly, segFrom, endPt)
				}
				return postProcessRayTrace{hitPt: endPt, hitPoly: poly, blocked: false, crossings: crossings}
			}
			tExit = 1.0
		}
		ex, ez := sx+dx*tExit, sz+dz*tExit

		nextLoc := polyLoc3D{slot: -1, poly: -1}
		bestNextT := tExit + 1e-9
		reached := false
		for _, lid := range slot.polyLinks[curLoc.poly] {
			tl := slot.links[lid]
			if tl.offMesh {
				continue
			}
			cand := polyLoc3D{slot: tl.toSlot, poly: tl.toPoly}
			if visited[cand] {
				continue
			}
			ns := tm.slots[tl.toSlot]
			if ns == nil {
				continue
			}
			np := &ns.polys[tl.toPoly]
			if !allowPoly(np) {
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
			ns := tm.slots[nextLoc.slot]
			np := &ns.polys[nextLoc.poly]
			recordTransition(poly, np, ex, ez)
			curLoc = nextLoc
			curT = tExit
			visited[curLoc] = true
			if extraTiles != nil {
				*extraTiles = append(*extraTiles, ns.coord)
			}
			if reached {
				endPt := math3d.Vec3{X: tfX, Y: np.HeightAt(tfX, tfZ), Z: tfZ}
				if needCrossings && np.Detail != nil {
					crossings = appendDetailSegmentCrossings(crossings, np, segFrom, endPt)
				}
				return postProcessRayTrace{hitPt: endPt, hitPoly: np, blocked: false, crossings: crossings}
			}
			continue
		}

		if bridge, ok := tm.findCornerBridgeTiled3D(curLoc, ex, ez, sx, sz, dx, dz, tExit, target, allowPoly, visited); ok {
			ns := tm.slots[bridge.slot]
			np := &ns.polys[bridge.poly]
			recordTransition(poly, np, ex, ez)
			curLoc = bridge
			curT = tExit
			visited[curLoc] = true
			if extraTiles != nil {
				*extraTiles = append(*extraTiles, ns.coord)
			}
			continue
		}

		hx, hz := float32(ex), float32(ez)
		return postProcessRayTrace{hitPt: math3d.Vec3{X: hx, Y: poly.HeightAt(hx, hz), Z: hz}, hitPoly: poly, blocked: true}
	}

	ex, ez := float32(sx+dx*curT), float32(sz+dz*curT)
	poly := &tm.slots[curLoc.slot].polys[curLoc.poly]
	return postProcessRayTrace{hitPt: math3d.Vec3{X: ex, Y: poly.HeightAt(ex, ez), Z: ez}, hitPoly: poly, blocked: true}
}

func (nm *NavMesh) findCornerBridgeCost3D(
	startPoly int,
	ex, ez, sx, sz, dx, dz float64,
	tfX, tfZ float32,
	tExit float64,
	allowPoly func(*NavPoly) bool,
	alreadyVisited func(int) bool,
) int {
	const maxLocal = 32
	var qPoly [maxLocal]int
	qPoly[0] = startPoly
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
		head++
		for _, link := range nm.Polys[cur].Links {
			if link.OffMesh || alreadyVisited(link.Neighbor) || inLocal(link.Neighbor) {
				continue
			}
			np := &nm.Polys[link.Neighbor]
			if !allowPoly(np) {
				continue
			}
			if !pointOnSegmentXZ(ex, ez, link.Left, link.Right, sharedEdgeEps) {
				continue
			}
			if tail >= maxLocal {
				break
			}
			qPoly[tail] = link.Neighbor
			tail++
			if np.ContainsXZ(tfX, tfZ) {
				return link.Neighbor
			}
			if nt, _, _, nok := polyRayExitXZ(np, sx, sz, dx, dz); nok && nt > tExit+1e-9 {
				return link.Neighbor
			}
		}
	}
	return -1
}

// --- NavMesh Post-Processing Entry Points ---

func (nm *NavMesh) postProcessCorridorWithLinks(corridor []int, portals []NavLink, start, goal math3d.Vec3, filter NavFilter, post PathPostProcessOptions) ([]math3d.Vec3, []NavPathLink) {
	post = sanitizePostProcess(post)
	if post.IsZero() {
		return nm.smoothCorridorWithLinks(corridor, portals, start, goal)
	}

	buildSeg := func(segCorridor []int, segPortals []NavLink, segStart, segGoal math3d.Vec3) []math3d.Vec3 {
		surf := postProcessSurface{
			polyCount:   len(segCorridor),
			portalCount: len(segPortals),
			polyAt:      func(i int) *NavPoly { return &nm.Polys[segCorridor[i]] },
			portalAt:    func(i int) (math3d.Vec3, math3d.Vec3) { return segPortals[i].Left, segPortals[i].Right },
			isBoundary:  func(polyIdx int, v math3d.Vec3) bool { return nm.isBoundaryVertex(segCorridor[polyIdx], v, filter) },
			raycastTrace: func(a, b math3d.Vec3, maxCost float64, needCrossings bool) postProcessRayTrace {
				return nm.raycastWithCostTrace(a, b, filter, maxCost, needCrossings)
			},
			filter: filter,
			post:   post,
		}
		return surf.buildSegment(segStart, segGoal)
	}

	hasOffMesh := false
	for _, p := range portals {
		if p.OffMesh {
			hasOffMesh = true
			break
		}
	}
	if !hasOffMesh {
		return buildSeg(corridor, portals, start, goal), nil
	}

	var out []math3d.Vec3
	var links []NavPathLink
	segStart := start
	segBegin := 0
	for i, link := range portals {
		if !link.OffMesh {
			continue
		}
		seg := buildSeg(corridor[segBegin:i+1], portals[segBegin:i], segStart, link.Left)
		for _, pt := range seg {
			if len(out) == 0 || !out[len(out)-1].ApproxEqual(pt, 1e-4) {
				out = append(out, pt)
			}
		}
		if len(out) == 0 {
			out = append(out, link.Left)
		} else {
			out[len(out)-1] = link.Left
		}
		startIdx := len(out) - 1
		out = append(out, link.End)
		endIdx := len(out) - 1
		radius, area, _, userData := nm.offMeshMeta(link)
		links = append(links, NavPathLink{
			StartIndex: startIdx,
			EndIndex:   endIdx,
			FromPoly:   corridor[i],
			ToPoly:     link.Neighbor,
			Start:      link.Left,
			End:        link.End,
			Radius:     radius,
			Area:       area,
			Flags:      link.Flags,
			LinkID:     link.LinkID,
			UserData:   userData,
		})
		segStart = link.End
		segBegin = i + 1
	}
	tail := buildSeg(corridor[segBegin:], portals[segBegin:], segStart, goal)
	for _, pt := range tail {
		if len(out) == 0 || !out[len(out)-1].ApproxEqual(pt, 1e-4) {
			out = append(out, pt)
		}
	}
	return out, links
}

// FindPathWithPostProcess computes a minimum-cost 3D path from start to goal restricted to filter
// under opts, then applies post-processing configured by post (funnel, edge-centered, clearance inset,
// surface-projected corner rounding, and/or surface-safe 3D RDP simplification).
// A zero PathPostProcessOptions produces the exact same path as FindPathWithFilterAndOptions.
func (nm *NavMesh) FindPathWithPostProcess(start, goal math3d.Vec3, filter NavFilter, opts pathfind.PathOptions, post PathPostProcessOptions) NavPathResult {
	s := NewNavMeshSearchWithFilter(nm, start, goal, filter, opts)
	s.step(-1)
	return s.ResultWithPostProcess(post)
}

// ResultWithPostProcess returns the search outcome once finished with post-processing applied.
// A zero PathPostProcessOptions produces the exact same outcome as Result.
func (s *NavMeshSearch) ResultWithPostProcess(post PathPostProcessOptions) NavPathResult {
	if s == nil {
		return NavPathResult{}
	}
	post = sanitizePostProcess(post)
	if post.IsZero() {
		return s.Result()
	}
	res := NavPathResult{
		Exhausted:  s.exhausted,
		Expansions: s.expansions,
	}
	switch s.status {
	case pathfind.SearchComplete:
		res.Found = true
		if s.samePoly || s.parent[s.goalNode] == -1 {
			dp := s.directPoly
			if dp >= 0 {
				res.Path, res.Links = s.nm.postProcessCorridorWithLinks([]int{dp}, nil, s.start, s.goal, s.filter, post)
			} else if s.start.ApproxEqual(s.goal, 1e-5) {
				res.Path = []math3d.Vec3{s.start}
			} else {
				res.Path = []math3d.Vec3{s.start, s.goal}
			}
			return res
		}
		corridor, portals := s.reconstructPortalCorridor(s.parent[s.goalNode])
		res.Path, res.Links = s.nm.postProcessCorridorWithLinks(corridor, portals, s.start, s.goal, s.filter, post)
		return res

	case pathfind.SearchPartial:
		res.Found = true
		res.Partial = true
		if s.bestPortalID < 0 {
			if s.bestStartPoly >= 0 {
				res.Path, res.Links = s.nm.postProcessCorridorWithLinks([]int{s.bestStartPoly}, nil, s.start, s.bestPt, s.filter, post)
			} else if s.start.ApproxEqual(s.bestPt, 1e-5) {
				res.Path = []math3d.Vec3{s.start}
			} else {
				res.Path = []math3d.Vec3{s.start, s.bestPt}
			}
			return res
		}
		corridor, portals := s.reconstructPortalCorridor(s.bestPortalID)
		res.Path, res.Links = s.nm.postProcessCorridorWithLinks(corridor, portals, s.start, s.bestPt, s.filter, post)
		return res

	default:
		return res
	}
}

// FindPathWithPostProcessInto runs a bounded or partial 3D NavMesh search restricted to filter
// under opts, applies post-processing configured by post, and writes resulting waypoints into dst[:0].
func (q *NavMeshQuery) FindPathWithPostProcessInto(dst []math3d.Vec3, start, goal math3d.Vec3, filter NavFilter, opts pathfind.PathOptions, post PathPostProcessOptions) NavPathResult {
	post = sanitizePostProcess(post)
	if post.IsZero() {
		return q.FindPathWithFilterAndOptionsInto(dst, start, goal, filter, opts)
	}
	if q == nil || q.mesh == nil || len(q.mesh.Polys) == 0 || !isFiniteVec3(start) || !isFiniteVec3(goal) {
		return NavPathResult{}
	}
	sr := q.runPortalAStar(start, goal, filter, opts)
	res := NavPathResult{
		Exhausted:  sr.exhausted,
		Expansions: sr.expansions,
	}
	if sr.foundComplete {
		res.Found = true
		if q.parent[sr.goalNode] == -1 {
			if sr.directPoly >= 0 {
				pts, links := q.mesh.postProcessCorridorWithLinks([]int{sr.directPoly}, nil, sr.startSnapped, sr.goalSnapped, filter, post)
				res.Path = append(dst[:0], pts...)
				res.Links = links
			} else if sr.startSnapped.ApproxEqual(sr.goalSnapped, 1e-5) {
				res.Path = append(dst[:0], sr.startSnapped)
			} else {
				res.Path = append(dst[:0], sr.startSnapped, sr.goalSnapped)
			}
			return res
		}
		q.reconstructCorridorInto(q.parent[sr.goalNode])
		pts, links := q.mesh.postProcessCorridorWithLinks(q.corridor, q.portals, sr.startSnapped, sr.goalSnapped, filter, post)
		res.Path = append(dst[:0], pts...)
		res.Links = links
		return res
	}
	if opts.AllowPartial && sr.hasBest {
		res.Found = true
		res.Partial = true
		if sr.bestPortalID < 0 {
			if sr.bestStartPoly >= 0 {
				pts, links := q.mesh.postProcessCorridorWithLinks([]int{sr.bestStartPoly}, nil, sr.startSnapped, sr.bestPt, filter, post)
				res.Path = append(dst[:0], pts...)
				res.Links = links
			} else if sr.startSnapped.ApproxEqual(sr.bestPt, 1e-5) {
				res.Path = append(dst[:0], sr.startSnapped)
			} else {
				res.Path = append(dst[:0], sr.startSnapped, sr.bestPt)
			}
			return res
		}
		q.reconstructCorridorInto(sr.bestPortalID)
		pts, links := q.mesh.postProcessCorridorWithLinks(q.corridor, q.portals, sr.startSnapped, sr.bestPt, filter, post)
		res.Path = append(dst[:0], pts...)
		res.Links = links
		return res
	}
	return res
}

// FindPathWithPostProcessInto behaves like FindPathWithPostProcess but writes waypoints into dst[:0]
// and reuses the mesh's internal search buffers.
func (nm *NavMesh) FindPathWithPostProcessInto(dst []math3d.Vec3, start, goal math3d.Vec3, filter NavFilter, opts pathfind.PathOptions, post PathPostProcessOptions) NavPathResult {
	if nm == nil {
		return NavPathResult{}
	}
	return nm.ensureDefaultQuery().FindPathWithPostProcessInto(dst, start, goal, filter, opts, post)
}

// --- TiledNavMesh Post-Processing Entry Points ---

func (tm *TiledNavMesh) postProcessTiledCorridor3DInto(
	pathDst []math3d.Vec3,
	linksDst []TiledNavPathLink,
	extraDst []world3d.ChunkCoord,
	corridor []NavPolyRef,
	polys []*NavPoly,
	chain []tiledLink3D,
	start, goal math3d.Vec3,
	filter NavFilter,
	post PathPostProcessOptions,
) ([]math3d.Vec3, []TiledNavPathLink, []world3d.ChunkCoord) {
	post = sanitizePostProcess(post)
	extraTiles := extraDst[:0]

	makeSurface := func(segCorridor []NavPolyRef, segPolys []*NavPoly, segPortals []tiledLink3D) postProcessSurface {
		return postProcessSurface{
			polyCount:   len(segPolys),
			portalCount: len(segPortals),
			polyAt:      func(i int) *NavPoly { return segPolys[i] },
			portalAt:    func(i int) (math3d.Vec3, math3d.Vec3) { return segPortals[i].left, segPortals[i].right },
			isBoundary:  func(polyIdx int, v math3d.Vec3) bool { return tm.isBoundaryVertex(segCorridor[polyIdx], v, filter) },
			raycastTrace: func(a, b math3d.Vec3, maxCost float64, needCrossings bool) postProcessRayTrace {
				return tm.raycastWithCostTrace(a, b, filter, maxCost, needCrossings, &extraTiles)
			},
			filter: filter,
			post:   post,
		}
	}

	buildSeg := func(segCorridor []NavPolyRef, segPolys []*NavPoly, segPortals []tiledLink3D, segStart, segGoal math3d.Vec3) []math3d.Vec3 {
		// Standard tight funnel (no clearance, no edge-centering) still runs tightenTiledPath3D
		// before applying optional corner rounding and/or RDP simplification.
		if post.Mode == PathPostProcessFunnel && post.Clearance == 0 {
			smoothed := smoothCorridorTiled3D(segPolys, segPortals, segStart, segGoal)
			pts, extra := tm.tightenTiledPath3D(smoothed, segCorridor, segPolys, filter)
			extraTiles = append(extraTiles, extra...)
			surf := makeSurface(segCorridor, segPolys, segPortals)
			maxCost := surf.maxCorridorAreaCost()
			if post.CornerRadius > 0 && len(pts) >= 3 {
				pts = surf.roundCorners3D(pts, maxCost)
			}
			if post.SimplifyEpsilon > 0 && len(pts) >= 3 {
				pts = surf.simplifyRDP3D(pts, maxCost)
			}
			return pts
		}

		surf := makeSurface(segCorridor, segPolys, segPortals)
		return surf.buildSegment(segStart, segGoal)
	}

	hasOffMesh := false
	for i := range chain {
		if chain[i].offMesh {
			hasOffMesh = true
			break
		}
	}

	out := pathDst[:0]
	var links []TiledNavPathLink
	if !hasOffMesh {
		segPts := buildSeg(corridor, polys, chain, start, goal)
		out = append(out, segPts...)
	} else {
		links = linksDst[:0]
		segStart := start
		segBegin := 0
		for i, tl := range chain {
			if !tl.offMesh {
				continue
			}
			segPts := buildSeg(corridor[segBegin:i+1], polys[segBegin:i+1], chain[segBegin:i], segStart, tl.left)
			for _, pt := range segPts {
				if len(out) == 0 || !out[len(out)-1].ApproxEqual(pt, 1e-4) {
					out = append(out, pt)
				}
			}
			if len(out) == 0 {
				out = append(out, tl.left)
			} else {
				out[len(out)-1] = tl.left
			}
			startIdx := len(out) - 1
			out = append(out, tl.endPos)
			endIdx := len(out) - 1
			radius, area, _, userData := tm.offMeshMeta(tl)
			links = append(links, TiledNavPathLink{
				StartIndex: startIdx,
				EndIndex:   endIdx,
				FromPoly:   corridor[i],
				ToPoly:     corridor[i+1],
				Start:      tl.left,
				End:        tl.endPos,
				Radius:     radius,
				Area:       area,
				Flags:      tl.flags,
				LinkID:     tl.linkID,
				UserData:   userData,
			})
			segStart = tl.endPos
			segBegin = i + 1
		}
		tailPts := buildSeg(corridor[segBegin:], polys[segBegin:], chain[segBegin:], segStart, goal)
		for _, pt := range tailPts {
			if len(out) == 0 || !out[len(out)-1].ApproxEqual(pt, 1e-4) {
				out = append(out, pt)
			}
		}
	}
	return out, links, extraTiles
}

// FindPathWithPostProcess finds a minimum-cost 3D path across tm restricted to filter and opts,
// then applies post-processing configured by post (funnel, edge-centered, clearance inset,
// surface-projected corner rounding, and/or surface-safe 3D RDP simplification).
// A zero PathPostProcessOptions produces the exact same path as FindPathWithFilterAndOptions.
func (tm *TiledNavMesh) FindPathWithPostProcess(start, goal math3d.Vec3, filter NavFilter, opts pathfind.PathOptions, post PathPostProcessOptions) TiledNavPathResult {
	post = sanitizePostProcess(post)
	if post.IsZero() {
		return tm.FindPathWithFilterAndOptions(start, goal, filter, opts)
	}
	res, chain, endPt := tm.findPathRaw(start, goal, filter, opts, false)
	if !res.Found || len(res.Corridor) == 0 {
		return res
	}
	polys := make([]*NavPoly, len(res.Corridor))
	for i, ref := range res.Corridor {
		_, p := tm.resolveRef(ref)
		if p == nil {
			return TiledNavPathResult{Exhausted: res.Exhausted, Expansions: res.Expansions}
		}
		polys[i] = p
	}
	startSnapped := start
	startSnapped.Y = polys[0].HeightAt(start.X, start.Z)
	pts, links, extraTiles := tm.postProcessTiledCorridor3DInto(nil, nil, nil, res.Corridor, polys, chain, startSnapped, endPt, filter, post)
	res.Path = pts
	res.Links = links
	res.Tiles = tm.collectTileVersions(res.Corridor, extraTiles)
	return res
}

// FindPathWithPostProcessInto finds a minimum-cost 3D path across q's TiledNavMesh restricted to
// filter and opts, applies post-processing configured by post, and writes waypoints into dst[:0],
// reusing q's internal search and corridor scratch buffers.
func (q *TiledNavMeshQuery) FindPathWithPostProcessInto(dst []math3d.Vec3, start, goal math3d.Vec3, filter NavFilter, opts pathfind.PathOptions, post PathPostProcessOptions) TiledNavPathResult {
	post = sanitizePostProcess(post)
	if post.IsZero() {
		return q.FindPathWithFilterAndOptionsInto(dst, start, goal, filter, opts)
	}
	if q == nil || q.mesh == nil {
		return TiledNavPathResult{}
	}
	q.ensureSearchInit()
	res, chain, endPt := q.mesh.findPathCore(q, nil, nil, start, goal, filter, opts, false)
	if !res.Found || len(res.Corridor) == 0 {
		return res
	}
	// buildChainResult populates q.polyPtrs; buildSingleResult does not.
	if len(chain) == 0 {
		_, p := q.mesh.resolveRef(res.Corridor[0])
		if p == nil {
			return TiledNavPathResult{Exhausted: res.Exhausted, Expansions: res.Expansions}
		}
		q.polyPtrs = append(q.polyPtrs[:0], p)
	}
	startSnapped := start
	startSnapped.Y = q.polyPtrs[0].HeightAt(start.X, start.Z)
	pts, links, extraTiles := q.mesh.postProcessTiledCorridor3DInto(
		dst,
		q.pathLinks[:0],
		q.extraTilesBuf[:0],
		res.Corridor,
		q.polyPtrs,
		chain,
		startSnapped,
		endPt,
		filter,
		post,
	)
	res.Path = pts
	res.Links = links
	if links != nil {
		q.pathLinks = links
	}
	if extraTiles != nil {
		q.extraTilesBuf = extraTiles
	}
	res.Tiles = q.mesh.collectTileVersionsInto(q.tilesBuf[:0], q.coordsBuf[:0], res.Corridor, extraTiles, &q.coordsBuf)
	q.tilesBuf = res.Tiles
	return res
}

// FindPathWithPostProcessInto behaves like FindPathWithPostProcess while writing waypoints into dst[:0].
func (tm *TiledNavMesh) FindPathWithPostProcessInto(dst []math3d.Vec3, start, goal math3d.Vec3, filter NavFilter, opts pathfind.PathOptions, post PathPostProcessOptions) TiledNavPathResult {
	if tm == nil {
		return TiledNavPathResult{}
	}
	return tm.ensureDefaultQuery().FindPathWithPostProcessInto(dst, start, goal, filter, opts, post)
}

// FindPathWithPostProcess routes req to its best-fit navmesh (static or tiled) and computes a
// post-processed 3D path from start to goal restricted to filter, opts, and post.
func (s *NavMeshSet) FindPathWithPostProcess(req AgentType, start, goal math3d.Vec3, filter NavFilter, opts pathfind.PathOptions, post PathPostProcessOptions) ([]math3d.Vec3, bool) {
	idx, ok := s.matchEntry(req, navMeshSetAny)
	if !ok {
		return nil, false
	}
	e := &s.entries[idx]
	if e.tiled != nil {
		res := e.tiled.FindPathWithPostProcess(start, goal, filter, opts, post)
		if !res.Found || (res.Partial && !opts.AllowPartial) {
			return nil, false
		}
		return res.Path, true
	}
	res := e.static.FindPathWithPostProcess(start, goal, filter, opts, post)
	if !res.Found || (res.Partial && !opts.AllowPartial) {
		return nil, false
	}
	return res.Path, true
}
