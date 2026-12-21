package physics

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
	"github.com/nsgo-dev/nsgo/core"
)

// Continuous collision. After positions are integrated, a dynamic body that is a Bullet, or any point of whose core moved farther than half its thickness this step, is swept from its start pose to its end pose against the static bodies and tiles its path crosses; a Bullet is swept against dynamic and kinematic bodies too. Conservative advancement finds the time of impact with each: the body advances by the distance to the target shape divided by the fastest the two can approach, which never steps past the surface. The earliest impact moves the body (and a moved dynamic target it struck) back to that pose and removes their relative approach velocity at every point where its face meets the surface there, the tiles of a flat floor included, with restitution as the contact solver applies it, so it stops at the first surface instead of passing through and a box landing flat stays flat; the impact begins a contact that reports the speed it struck at. A static surface the body rests on at the start of the step, one its manifolds name or one within speculativeDistance that the step does not drive it more than half its thickness into, never stops the sweep, and neither does a static piece lying wholly behind such a surface, so a body sliding fast over a tiled floor or a flat chain does not catch on the seams. A body touching a surface it has no contact with yet is left to the regular contacts when the step drives it no more than half its thickness in; when the point it touches is driven deeper, such as a shot fired point-blank at a wall, it stops where it is, with that point's approach removed so the next step does not stop it there again; and when only its center is, such as a thin body pivoting on the corner it landed on, it turns until another of its points would pass the surface by a quarter of its half thickness and stops there, so it neither freezes in place nor passes through. An impact that would leave a body that is not a Bullet only shallowly inside a static shape is left to the regular contacts, which resolve it without losing the step's motion. Non-bullet dynamic bodies are not swept against each other.

const (
	// ccdTargetSeparation is the gap the sweep leaves between a body and the surface it hits.
	ccdTargetSeparation = 0.1
	// ccdTolerance is how far beyond ccdTargetSeparation conservative advancement may stop.
	ccdTolerance = 0.05
	// ccdMaxIterations bounds conservative advancement; it stops at a safe time of impact if it has not converged.
	ccdMaxIterations = 32
)

// sweepHull returns the rounded hull of a dynamic body's shape at pose (x, y, angle), with the radius of the smallest circle about (x, y) holding its core and its half thickness: the distance from (x, y) to its nearest face, plus the radius.
func (b *RigidBody) sweepHull(x, y, angle float64) (h hull, reach, half float64, ok bool) {
	switch b.Shape.Kind {
	case ShapeBox:
		if b.Shape.Box.Empty() {
			return hull{}, 0, 0, false
		}
		h = orientedBoxHull(x, y, float64(b.Shape.Box.W)*0.5, float64(b.Shape.Box.H)*0.5, angle)
	case ShapeCircle:
		if b.Shape.Circle.Empty() {
			return hull{}, 0, 0, false
		}
		h = pointHull(x, y, float64(b.Shape.Circle.R))
	case ShapePolygon, ShapeCapsule:
		if !b.hasLocal {
			return hull{}, 0, 0, false
		}
		h, ok = shapeHull(b.local.transformed(x, y, angle))
		if !ok {
			return hull{}, 0, 0, false
		}
	default:
		return hull{}, 0, 0, false
	}
	if !h.finite() {
		return hull{}, 0, 0, false
	}
	half = h.r
	if h.count >= 3 {
		face := math.Inf(1)
		for i := range h.count {
			face = min(face, dot2(h.n[i], vec2{h.v[i].x - x, h.v[i].y - y}))
		}
		half += max(0, face)
	}
	for _, v := range h.v[:h.count] {
		reach = max(reach, detmath.Hypot(v.x-x, v.y-y))
	}
	return h, reach, half, true
}

// hullSeparation returns the gap between rounded hulls a and b, the unit normal from a toward b and the closest core points, or false when their cores overlap.
func hullSeparation(a, b *hull) (sep float64, n, pa, pb vec2, ok bool) {
	if b.coreContains(a.v[0]) || a.coreContains(b.v[0]) {
		return 0, vec2{}, vec2{}, vec2{}, false
	}
	pa, pb, dist := closestCorePoints(a, b)
	if !(dist > 0) {
		return 0, vec2{}, vec2{}, vec2{}, false
	}
	n = vec2{(pb.x - pa.x) / dist, (pb.y - pa.y) / dist}
	return dist - a.r - b.r, n, pa, pb, true
}

// hullMetrics returns the reach from (x, y) to the farthest core vertex of h and its half thickness about its own core center (or (x, y) for centered shapes).
func hullReachAndHalf(h *hull, x, y float64) (reach, half float64) {
	half = h.r
	if h.count >= 3 {
		var cx, cy float64
		for _, v := range h.v[:h.count] {
			cx += v.x
			cy += v.y
		}
		invC := 1.0 / float64(h.count)
		cx = float64(cx * invC)
		cy = float64(cy * invC)
		face := math.Inf(1)
		for i := range h.count {
			face = min(face, dot2(h.n[i], vec2{h.v[i].x - cx, h.v[i].y - cy}))
		}
		half += max(0, face)
	}
	for _, v := range h.v[:h.count] {
		reach = max(reach, detmath.Hypot(v.x-x, v.y-y))
	}
	return reach, half
}

// sweepChildHull returns the rounded hull of solid child idx of b at pose
// (x, y, angle), or b.sweepHull when b is not a compound body.
func (b *RigidBody) sweepChildHull(idx int, x, y, angle float64) (h hull, reach, half float64, ok bool) {
	if b.Shape.Kind != ShapeCompound {
		return b.sweepHull(x, y, angle)
	}
	children, _, _, _, valid := b.rigidCompoundChildren()
	if !valid || idx < 0 || idx >= len(children) {
		return hull{}, 0, 0, false
	}
	c := children[idx]
	if c.Sensor || c.Shape.Empty() || c.Shape.Kind == ShapeChain {
		return hull{}, 0, 0, false
	}
	h, ok = childHullAt(c, x, y, angle)
	if !ok || !h.finite() || !h.hasArea() {
		return hull{}, 0, 0, false
	}
	reach, half = hullReachAndHalf(&h, x, y)
	return h, reach, half, true
}

// sweepBodyMetrics returns the overall reach, minimum half thickness, maximum
// bounding radius, and start bottom Y across all solid children of b (or its
// single hull for non-compound bodies).
func (b *RigidBody) sweepBodyMetrics(x, y, angle float64) (reach, half, bound float64, ok bool) {
	if b.Shape.Kind != ShapeCompound {
		_, reach, half, ok = b.sweepHull(x, y, angle)
		if !ok {
			return 0, 0, 0, false
		}
		return reach, half, reach + float64(b.boundingRadius()), true
	}
	children, _, _, _, valid := b.rigidCompoundChildren()
	if !valid {
		return 0, 0, 0, false
	}
	half = math.Inf(1)
	found := false
	for i := range children {
		c := children[i]
		if c.Sensor || c.Shape.Empty() || c.Shape.Kind == ShapeChain {
			continue
		}
		h, r, hf, cok := b.sweepChildHull(i, x, y, angle)
		if !cok {
			continue
		}
		reach = max(reach, r)
		half = min(half, hf)
		bound = max(bound, r+h.r)
		found = true
	}
	if !found {
		return 0, 0, 0, false
	}
	return reach, half, bound, true
}

// ccdHit is the earliest impact a sweep found.
type ccdHit struct {
	t        float64
	n        vec2
	point    vec2
	target   *RigidBody
	sub      int
	childA   int
	childB   int
	hasRestA bool
	restA    float64
	hasRestB bool
	restB    float64
}

// ccdCandidate is one convex piece of a static body a sweep may hit: the whole body, one segment of a chain, or one solid child of a compound.
type ccdCandidate struct {
	st          *RigidBody
	sub         int
	childIdx    int
	layer, mask LayerMask
	hasRest     bool
	rest        float64
	h           hull
}

// ccdContact is a contact this step's manifolds give a dynamic body with a static one, with the unit normal from the dynamic body toward the static one.
type ccdContact struct {
	body, st  *RigidBody
	bodyChild int
	childIdx  int
	sub       int
	n         vec2
}

// ccdSupport is a static surface a swept body rests on at the start of the step: the unit normal from the body toward it and the offset along that normal of the surface's nearest point. A static piece that lies wholly on the far side of a support, such as the next tile of a tiled floor or the next segment of a flat chain, cannot be reached without crossing the support, so the sweep ignores it instead of catching on the seam between the two.
type ccdSupport struct {
	n vec2
	d float64
}

// sweepFastBodies sweeps every awake dynamic body that needs it from its pose in starts to its integrated pose against the static bodies and tiles, and sweeps Bullet bodies against dynamic and kinematic bodies too, stopping each at its earliest impact. manifolds are this step's contacts, which name the static surfaces each body rests on, and a body is not swept against a body a joint in ignoredPairs keeps it from colliding with.
func (w *RigidWorld) sweepFastBodies(starts []rigidPose, manifolds []rigidManifold, restitutionThresh float64, ignoredPairs map[[2]*RigidBody]struct{}) {
	if len(w.bp.awakeDynList) == 0 {
		return
	}
	var statics []int
	var movers []int
	var contacts []ccdContact
	prepared := false
	hasBullet := false
	ensurePrepared := func() bool {
		if prepared {
			return len(statics) > 0 || w.anyTilesActive() || (hasBullet && len(movers) >= 2)
		}
		prepared = true
		statics = w.scratch.statics[:0]
		movers = w.scratch.movers[:0]
		for i, b := range w.Bodies {
			if b == nil || b.Sensor || b.Shape.Empty() {
				continue
			}
			if b.Static {
				statics = append(statics, i)
			} else {
				movers = append(movers, i)
				if b.Bullet && b.awakeDynamic() {
					hasBullet = true
				}
			}
		}
		w.scratch.statics = statics
		w.scratch.movers = movers
		if len(statics) == 0 && !w.anyTilesActive() && (!hasBullet || len(movers) < 2) {
			return false
		}
		contacts = w.scratch.ccdContacts[:0]
		for mi := range manifolds {
			m := &manifolds[mi]
			switch {
			case m.b.Static && m.a.awakeDynamic():
				contacts = append(contacts, ccdContact{body: m.a, st: m.b, bodyChild: m.childA, childIdx: m.childB, sub: m.sub, n: vec2{m.nx, m.ny}})
			case m.a.Static && m.b.awakeDynamic():
				contacts = append(contacts, ccdContact{body: m.b, st: m.a, bodyChild: m.childB, childIdx: m.childA, sub: m.sub, n: vec2{-m.nx, -m.ny}})
			}
		}
		w.scratch.ccdContacts = contacts
		return true
	}

	for _, i := range w.bp.awakeDynList {
		b := w.Bodies[i]
		if !b.awakeDynamic() || b.Sensor || b.Shape.Empty() {
			continue
		}
		s := starts[i]
		x0, y0, a0 := float64(s.x), float64(s.y), float64(s.angle)
		x1, y1, a1 := float64(b.X), float64(b.Y), float64(b.Angle)
		dx, dy, da := x1-x0, y1-y0, a1-a0
		if !b.Bullet {
			if dx == 0 && dy == 0 && da == 0 {
				continue
			}
			// Fast conservative skip for common Box/Circle shapes before invoking Sincos/Hypot in sweepHull.
			switch b.Shape.Kind {
			case ShapeBox:
				w, h := float64(b.Shape.Box.W), float64(b.Shape.Box.H)
				if w > 0 && h > 0 {
					halfMin := float64(min(w, h) * 0.5)
					halfSum := float64((w + h) * 0.5)
					upper := (math.Abs(dx) + math.Abs(dy)) + float64(math.Abs(da)*halfSum)
					if upper <= halfMin {
						continue
					}
				}
			case ShapeCircle:
				r := float64(b.Shape.Circle.R)
				if r > 0 && math.Abs(dx)+math.Abs(dy) <= r {
					continue
				}
			}
		}
		reach, half, bound, ok := b.sweepBodyMetrics(x1, y1, a1)
		if !ok {
			continue
		}
		// The farthest any point of the core moves this step: the translation plus the turn at the core's reach.
		dist := detmath.Hypot(dx, dy) + float64(math.Abs(da)*reach)
		if !b.Bullet && !(dist > half) {
			continue
		}
		if math.IsNaN(dist) || math.IsInf(dist, 0) || math.IsNaN(da) || math.IsInf(da, 0) {
			continue
		}
		if !ensurePrepared() {
			return
		}
		var startHull hull
		var startBottom float64
		var compChildren []CompoundChild
		if b.Shape.Kind != ShapeCompound {
			startHull, _, _, ok = b.sweepHull(x0, y0, a0)
			if !ok {
				continue
			}
			_, _, _, startBottom = startHull.bounds()
		} else {
			var valid bool
			compChildren, _, _, _, valid = b.rigidCompoundChildren()
			if !valid {
				continue
			}
			hasAny := false
			for ci := range compChildren {
				if _, _, _, cok := b.sweepChildHull(ci, x0, y0, a0); cok {
					hasAny = true
					break
				}
			}
			if !hasAny {
				continue
			}
		}
		// The swept box holds the body's bounding circle along its whole path.
		minX, maxX := min(x0, x1)-bound, max(x0, x1)+bound
		minY, maxY := min(y0, y1)-bound, max(y0, y1)+bound
		candidates := w.scratch.ccdCandidates[:0]
		for _, si := range statics {
			st := w.Bodies[si]
			if !bodiesMayCollide(b, st) {
				continue
			}
			sMinX, sMinY, sMaxX, sMaxY := st.worldAABB()
			if sMaxX < minX || maxX < sMinX || sMaxY < minY || maxY < sMinY {
				continue
			}
			if w.isPairIgnored(b, st, ignoredPairs) || w.isPreSolveDisabled(b, st) || w.isOneWayPassThrough(b, st) || !w.shouldCollidePair(b, st) {
				continue
			}
			candidates = appendStaticPieces(st, minX, minY, maxX, maxY, candidates)
		}
		baseStaticCount := len(candidates)
		supports := w.scratch.ccdSupports[:0]
		best := ccdHit{t: math.Inf(1)}

		prepareCompoundChildStatic := func(bi int) (childCands []ccdCandidate, childSup []ccdSupport, cReach, cHalf float64, bl, bm LayerMask, cok bool) {
			if bi < 0 || bi >= len(compChildren) {
				return nil, nil, 0, 0, 0, 0, false
			}
			ch := compChildren[bi]
			if ch.Sensor || ch.Shape.Empty() || ch.Shape.Kind == ShapeChain {
				return nil, nil, 0, 0, 0, 0, false
			}
			startChildHull, _, _, ok0 := b.sweepChildHull(bi, x0, y0, a0)
			endChildHull, cReach, cHalf, ok1 := b.sweepChildHull(bi, x1, y1, a1)
			if !ok0 || !ok1 {
				return nil, nil, 0, 0, 0, 0, false
			}
			_, _, _, childStartBottom := startChildHull.bounds()
			cBound := cReach + endChildHull.r
			cMinX, cMaxX := min(x0, x1)-cBound, max(x0, x1)+cBound
			cMinY, cMaxY := min(y0, y1)-cBound, max(y0, y1)+cBound
			bl = childEffectiveLayer(ch.Layer, b.Layer)
			bm = childEffectiveMask(ch.Mask, b.Mask)
			childCands = w.appendTilePieces(b, bl, bm, childStartBottom, dy, cMinX, cMinY, cMaxX, cMaxY, candidates[:baseStaticCount])
			candidates = childCands
			w.scratch.ccdCandidates = candidates
			childSup = w.scratch.ccdSupports[:0]
			if len(childCands) > 0 {
				shallowChild := func(n vec2, sep float64) bool {
					return float64(dx*n.x)+float64(dy*n.y)-max(0, sep) <= float64(0.5*cHalf)
				}
				for _, c := range contacts {
					if c.body != b || c.bodyChild != bi || !shallowChild(c.n, 0) {
						continue
					}
					if h, ok := w.staticPieceChild(c.st, c.childIdx, c.sub); ok {
						childSup = append(childSup, ccdSupport{n: c.n, d: nearOffset(&h, c.n)})
					}
				}
				for ci := range childCands {
					c := &childCands[ci]
					if (bl&c.mask) == 0 || (c.layer&bm) == 0 {
						continue
					}
					sep, n, _, _, ok := hullSeparation(&startChildHull, &c.h)
					if ok && sep <= speculativeDistance && shallowChild(n, sep) {
						childSup = append(childSup, ccdSupport{n: n, d: nearOffset(&c.h, n)})
					}
				}
			}
			w.scratch.ccdSupports = childSup
			return childCands, childSup, cReach, cHalf, bl, bm, true
		}

		if b.Shape.Kind != ShapeCompound {
			candidates = w.appendTilePieces(b, b.Layer, b.Mask, startBottom, dy, minX, minY, maxX, maxY, candidates)
			w.scratch.ccdCandidates = candidates
			// A support is a static surface the body touches at the start of the step and does not drive more than half its thickness into: one its manifolds name, or one within speculativeDistance of it.
			if len(candidates) > 0 {
				shallow := func(n vec2, sep float64) bool {
					return float64(dx*n.x)+float64(dy*n.y)-max(0, sep) <= float64(0.5*half)
				}
				for _, c := range contacts {
					if c.body != b || !shallow(c.n, 0) {
						continue
					}
					if h, ok := w.staticPieceChild(c.st, c.childIdx, c.sub); ok {
						supports = append(supports, ccdSupport{n: c.n, d: nearOffset(&h, c.n)})
					}
				}
				for ci := range candidates {
					c := &candidates[ci]
					sep, n, _, _, ok := hullSeparation(&startHull, &c.h)
					if ok && sep <= speculativeDistance && shallow(n, sep) {
						supports = append(supports, ccdSupport{n: n, d: nearOffset(&c.h, n)})
					}
				}
			}
			w.scratch.ccdSupports = supports
			bl, bm := effectiveLayer(b.Layer), effectiveLayer(b.Mask)
			for ci := range candidates {
				c := &candidates[ci]
				if (bl&c.mask) == 0 || (c.layer&bm) == 0 || behindSupport(&c.h, supports) {
					continue
				}
				sweepChildAgainst(b, 0, false, 0, &c.h, c.st, c.childIdx, c.sub, c.hasRest, c.rest, x0, y0, a0, dx, dy, da, reach, half, &best)
			}
		} else {
			for bi := range compChildren {
				ch := compChildren[bi]
				childCands, childSup, cReach, cHalf, bl, bm, cok := prepareCompoundChildStatic(bi)
				if !cok {
					continue
				}
				hasRA := ch.HasRestitution && isFinite32(ch.Restitution)
				rA := max(0, float64(ch.Restitution))
				for ci := range childCands {
					c := &childCands[ci]
					if (bl&c.mask) == 0 || (c.layer&bm) == 0 || behindSupport(&c.h, childSup) {
						continue
					}
					sweepChildAgainst(b, bi, hasRA, rA, &c.h, c.st, c.childIdx, c.sub, c.hasRest, c.rest, x0, y0, a0, dx, dy, da, cReach, cHalf, &best)
				}
			}
		}
		if b.Bullet {
			for _, oi := range movers {
				o := w.Bodies[oi]
				if o == b || !bodiesMayCollide(b, o) {
					continue
				}
				if w.isPairIgnored(b, o, ignoredPairs) || w.isPreSolveDisabled(b, o) || w.isOneWayPassThrough(b, o) {
					continue
				}
				os := starts[oi]
				ox0, oy0, oa0 := float64(os.x), float64(os.y), float64(os.angle)
				ox1, oy1, oa1 := float64(o.X), float64(o.Y), float64(o.Angle)
				odx, ody, oda := ox1-ox0, oy1-oy0, oa1-oa0
				if b.Shape.Kind != ShapeCompound && o.Shape.Kind != ShapeCompound {
					if odx == 0 && ody == 0 && oda == 0 {
						oMinX, oMinY, oMaxX, oMaxY := o.worldAABB()
						if oMaxX < minX || maxX < oMinX || oMaxY < minY || maxY < oMinY {
							continue
						}
						if !w.shouldCollidePair(b, o) {
							continue
						}
						oh, ok := o.rigidHull()
						if !ok || !oh.finite() {
							continue
						}
						sweepChildAgainst(b, 0, false, 0, &oh, o, 0, 0, false, 0, x0, y0, a0, dx, dy, da, reach, half, &best)
						continue
					}
					_, oReach, _, ok := o.sweepHull(ox1, oy1, oa1)
					if !ok {
						continue
					}
					if math.IsNaN(odx) || math.IsInf(odx, 0) || math.IsNaN(ody) || math.IsInf(ody, 0) || math.IsNaN(oda) || math.IsInf(oda, 0) {
						continue
					}
					oBound := oReach + float64(o.boundingRadius())
					oMinX, oMaxX := min(ox0, ox1)-oBound, max(ox0, ox1)+oBound
					oMinY, oMaxY := min(oy0, oy1)-oBound, max(oy0, oy1)+oBound
					if oMaxX < minX || maxX < oMinX || oMaxY < minY || maxY < oMinY {
						continue
					}
					if !w.shouldCollidePair(b, o) {
						continue
					}
					sweepChildAgainstMoving(b, 0, false, 0, o, 0, false, 0, x0, y0, a0, dx, dy, da, reach, half, ox0, oy0, oa0, odx, ody, oda, oReach, &best)
					continue
				}
				if math.IsNaN(odx) || math.IsInf(odx, 0) || math.IsNaN(ody) || math.IsInf(ody, 0) || math.IsNaN(oda) || math.IsInf(oda, 0) {
					continue
				}
				oReach, _, oBound, ok := o.sweepBodyMetrics(ox1, oy1, oa1)
				if !ok {
					continue
				}
				oMinX, oMaxX := min(ox0, ox1)-oBound, max(ox0, ox1)+oBound
				oMinY, oMaxY := min(oy0, oy1)-oBound, max(oy0, oy1)+oBound
				if oMaxX < minX || maxX < oMinX || oMaxY < minY || maxY < oMinY {
					continue
				}
				if !w.shouldCollidePair(b, o) {
					continue
				}
				sweepCompoundAgainstMoving(b, o, x0, y0, a0, dx, dy, da, reach, half, ox0, oy0, oa0, odx, ody, oda, oReach, &best)
			}
		}
		if best.target == nil {
			continue
		}
		b.X = float32(x0 + float64(dx*best.t))
		b.Y = float32(y0 + float64(dy*best.t))
		b.Angle = float32(a0 + float64(da*best.t))
		var targetPose rigidPose
		var kinRemX, kinRemY float64
		if !best.target.Static {
			o := best.target
			os := starts[o.index]
			ox0, oy0, oa0 := float64(os.x), float64(os.y), float64(os.angle)
			odx, ody, oda := float64(o.X)-ox0, float64(o.Y)-oy0, float64(o.Angle)-oa0
			oxt := float32(ox0 + float64(odx*best.t))
			oyt := float32(oy0 + float64(ody*best.t))
			oat := float32(oa0 + float64(oda*best.t))
			targetPose = rigidPose{x: oxt, y: oyt, angle: oat}
			if !o.Kinematic {
				if o.sleeping {
					o.Wake()
				}
				if odx != 0 || ody != 0 || oda != 0 {
					o.X, o.Y, o.Angle = oxt, oyt, oat
				}
			} else if float64(odx*best.n.x)+float64(ody*best.n.y) < 0 {
				rem := 1 - best.t
				kinRemX = float64(odx * rem)
				kinRemY = float64(ody * rem)
			}
		}
		impactCands, impactSup := candidates, supports
		if b.Shape.Kind == ShapeCompound && best.target.Static {
			impactCands, impactSup, _, _, _, _, _ = prepareCompoundChildStatic(best.childA)
		}
		speed, point := w.resolveImpact(b, best, targetPose, impactCands, impactSup, restitutionThresh)
		if kinRemX != 0 || kinRemY != 0 {
			b.X = float32(float64(b.X) + kinRemX)
			b.Y = float32(float64(b.Y) + kinRemY)
		}
		w.beginImpact(b, best, speed, point)
	}
}

// boundingRadius returns the rounding radius of b's shape, which sweepHull's reach leaves out.
func (b *RigidBody) boundingRadius() float32 {
	switch b.Shape.Kind {
	case ShapeCircle:
		return b.Shape.Circle.R
	case ShapePolygon:
		return b.Shape.Polygon.Radius
	case ShapeCapsule:
		return b.Shape.Capsule.R
	}
	return 0
}

// ccdSupportSlop is how far a static piece may reach toward the body past a support's surface and still count as lying behind it, which absorbs rounding between tiles meant to be flush.
const ccdSupportSlop = 0.5

// nearOffset returns the offset along unit normal n of the point of rounded hull h that reaches farthest against n.
func nearOffset(h *hull, n vec2) float64 {
	d := math.Inf(1)
	for _, v := range h.v[:h.count] {
		d = min(d, dot2(n, v))
	}
	return d - h.r
}

// behindSupport reports whether all of rounded hull h lies on the far side of one of supports.
func behindSupport(h *hull, supports []ccdSupport) bool {
	for _, s := range supports {
		if nearOffset(h, s.n) >= s.d-ccdSupportSlop {
			return true
		}
	}
	return false
}

// appendStaticPieces appends to dst the convex pieces of static body st that overlap the box (minX, minY)-(maxX, maxY): each segment of a chain, each solid child of a compound, or the body's whole hull.
func appendStaticPieces(st *RigidBody, minX, minY, maxX, maxY float64, dst []ccdCandidate) []ccdCandidate {
	if st.Shape.Kind == ShapeCompound {
		children, px, py, ang, ok := st.rigidCompoundChildren()
		if !ok {
			return dst
		}
		for ci := range children {
			c := children[ci]
			if c.Sensor || c.Shape.Empty() {
				continue
			}
			cl := childEffectiveLayer(c.Layer, st.Layer)
			cm := childEffectiveMask(c.Mask, st.Mask)
			hasR := c.HasRestitution && isFinite32(c.Restitution)
			rest := max(0, float64(c.Restitution))
			if c.Shape.Kind == ShapeChain {
				wx, wy, wa := composeChildPose(px, py, ang, float64(c.OffsetX), float64(c.OffsetY), float64(c.Angle))
				ch := c.Shape.transformed(wx, wy, wa).Chain
				if ch.Empty() {
					continue
				}
				n := len(ch.Points)
				for i := range ch.SegmentCount() {
					p0, p1 := ch.Points[i], ch.Points[(i+1)%n]
					if float64(max(p0.X, p1.X)) < minX || maxX < float64(min(p0.X, p1.X)) || float64(max(p0.Y, p1.Y)) < minY || maxY < float64(min(p0.Y, p1.Y)) {
						continue
					}
					seg := segmentHull(vec2{float64(p0.X), float64(p0.Y)}, vec2{float64(p1.X), float64(p1.Y)}, 0)
					if seg.finite() {
						dst = append(dst, ccdCandidate{st: st, childIdx: ci, sub: i, layer: cl, mask: cm, hasRest: hasR, rest: rest, h: seg})
					}
				}
				continue
			}
			h, valid := childHullAt(c, px, py, ang)
			if !valid {
				continue
			}
			cMinX, cMinY, cMaxX, cMaxY := h.bounds()
			if cMaxX < minX || maxX < cMinX || cMaxY < minY || maxY < cMinY {
				continue
			}
			dst = append(dst, ccdCandidate{st: st, childIdx: ci, layer: cl, mask: cm, hasRest: hasR, rest: rest, h: h})
		}
		return dst
	}
	sl, sm := effectiveLayer(st.Layer), effectiveLayer(st.Mask)
	if st.Shape.Kind != ShapeChain {
		if h, ok := staticPiece(st, 0); ok {
			dst = append(dst, ccdCandidate{st: st, layer: sl, mask: sm, h: h})
		}
		return dst
	}
	if !st.hasLocal {
		return dst
	}
	s, _ := st.poseShape()
	c := s.Chain
	if c.Empty() {
		return dst
	}
	n := len(c.Points)
	for i := range c.SegmentCount() {
		p0, p1 := c.Points[i], c.Points[(i+1)%n]
		if float64(max(p0.X, p1.X)) < minX || maxX < float64(min(p0.X, p1.X)) || float64(max(p0.Y, p1.Y)) < minY || maxY < float64(min(p0.Y, p1.Y)) {
			continue
		}
		seg := segmentHull(vec2{float64(p0.X), float64(p0.Y)}, vec2{float64(p1.X), float64(p1.Y)}, 0)
		if seg.finite() {
			dst = append(dst, ccdCandidate{st: st, sub: i, layer: sl, mask: sm, h: seg})
		}
	}
	return dst
}

// staticPieceChild returns piece (childIdx, sub) of static body st.
func (w *RigidWorld) staticPieceChild(st *RigidBody, childIdx, sub int) (hull, bool) {
	if w.isTileBody(st) {
		return w.tileHullAtFor(st, sub)
	}
	if st.Shape.Kind == ShapeCompound {
		children, px, py, ang, ok := st.rigidCompoundChildren()
		if !ok || childIdx < 0 || childIdx >= len(children) {
			return hull{}, false
		}
		c := children[childIdx]
		if c.Sensor || c.Shape.Empty() {
			return hull{}, false
		}
		if c.Shape.Kind == ShapeChain {
			wx, wy, wa := composeChildPose(px, py, ang, float64(c.OffsetX), float64(c.OffsetY), float64(c.Angle))
			ch := c.Shape.transformed(wx, wy, wa).Chain
			if ch.Empty() || sub < 0 || sub >= ch.SegmentCount() {
				return hull{}, false
			}
			p0, p1 := ch.Points[sub], ch.Points[(sub+1)%len(ch.Points)]
			h := segmentHull(vec2{float64(p0.X), float64(p0.Y)}, vec2{float64(p1.X), float64(p1.Y)}, 0)
			return h, h.finite()
		}
		return childHullAt(c, px, py, ang)
	}
	return staticPiece(st, sub)
}

// staticPiece returns piece sub of static body st: segment sub of a chain, or the body's whole hull.
func staticPiece(st *RigidBody, sub int) (hull, bool) {
	if st.Shape.Kind != ShapeChain {
		h, ok := st.rigidHull()
		return h, ok && h.finite()
	}
	if !st.hasLocal {
		return hull{}, false
	}
	s, _ := st.poseShape()
	c := s.Chain
	if c.Empty() || sub < 0 || sub >= c.SegmentCount() {
		return hull{}, false
	}
	p0, p1 := c.Points[sub], c.Points[(sub+1)%len(c.Points)]
	h := segmentHull(vec2{float64(p0.X), float64(p0.Y)}, vec2{float64(p1.X), float64(p1.Y)}, 0)
	return h, h.finite()
}

// sweepChildAgainst runs conservative advancement of child childA of b along its motion against target and records an impact earlier than best.
func sweepChildAgainst(b *RigidBody, childA int, hasRestA bool, restA float64, target *hull, st *RigidBody, childB, sub int, hasRestB bool, restB float64, x0, y0, a0, dx, dy, da, reach, half float64, best *ccdHit) {
	spin := float64(math.Abs(da) * reach)
	t := 0.0
	tPrev := 0.0
	var lastN, lastPt vec2
	havePrev := false
	for iter := range ccdMaxIterations {
		h, _, _, ok := b.sweepChildHull(childA, x0+float64(dx*t), y0+float64(dy*t), a0+float64(da*t))
		if !ok {
			return
		}
		sep, n, pa, _, ok := hullSeparation(&h, target)
		if !ok {
			// Cores overlapping at start: the regular contacts own this pair.
			// If a numerical overshoot happened after a separated step, stop at the last separated pose.
			if havePrev && tPrev < best.t && ccdOneWayAllows(st, lastN) {
				*best = ccdHit{t: tPrev, n: lastN, point: lastPt, target: st, sub: sub, childA: childA, childB: childB, hasRestA: hasRestA, restA: restA, hasRestB: hasRestB, restB: restB}
			}
			return
		}
		if iter == 0 && sep <= ccdTargetSeparation+ccdTolerance {
			if !ccdOneWayAllows(st, n) {
				return
			}
			// Touching at the start, as close as advancement ever stops: a body that would go no more than half its thickness into the target is left to the regular contacts.
			if float64(dx*n.x)+float64(dy*n.y)-max(0, sep) <= 0.5*half {
				return
			}
			// One whose touching point is driven deeper, like a shot fired point-blank at a wall, stops where it is.
			if pointStepMotion(pa, x0, y0, dx, dy, da, n)-max(0, sep) > 0.5*half {
				if t < best.t {
					*best = ccdHit{t: t, n: n, point: vec2{pa.x + float64(n.x*h.r), pa.y + float64(n.y*h.r)}, target: st, sub: sub, childA: childA, childB: childB, hasRestA: hasRestA, restA: restA, hasRestB: hasRestB, restB: restB}
				}
				return
			}
			// One pivoting on the point it touches, like a thin body landing on a corner, drives its center toward the target but not that point. Stopping it where it is would stop it there again on every later step, frozen while gravity keeps adding to its velocity and spin, so it turns until another of its points strikes the target, and is otherwise left to the regular contacts.
			if pt, pp, ok := sweepPivot(b, childA, x0, y0, a0, dx, dy, da, reach, half, n, target, nil, 0, 0, 0, 0, 0, 0, 0, 0); ok && pt < best.t {
				*best = ccdHit{t: pt, n: n, point: pp, target: st, sub: sub, childA: childA, childB: childB, hasRestA: hasRestA, restA: restA, hasRestB: hasRestB, restB: restB}
			}
			return
		}
		approach := float64(dx*n.x) + float64(dy*n.y) + spin
		if sep <= ccdTargetSeparation+ccdTolerance || iter == ccdMaxIterations-1 {
			if !ccdOneWayAllows(st, n) {
				return
			}
			// Left to run, the body would end this far inside the target; the regular contacts resolve a shallow overlap that keeps the body's center on its side. A Bullet stops at the surface regardless.
			if !b.Bullet && float64((1-t)*approach)-sep <= 0.5*half {
				return
			}
			if t < best.t {
				*best = ccdHit{t: t, n: n, point: vec2{pa.x + float64(n.x*h.r), pa.y + float64(n.y*h.r)}, target: st, sub: sub, childA: childA, childB: childB, hasRestA: hasRestA, restA: restA, hasRestB: hasRestB, restB: restB}
			}
			return
		}
		if approach <= 0 {
			return
		}
		tPrev = t
		lastN = n
		lastPt = vec2{pa.x + float64(n.x*h.r), pa.y + float64(n.y*h.r)}
		havePrev = true
		t += (sep - ccdTargetSeparation) / approach
		if t >= 1 || t >= best.t {
			return
		}
	}
}

// sweepChildAgainstMoving runs conservative advancement of child childA of Bullet b against child childB of moving dynamic or kinematic body o.
func sweepChildAgainstMoving(b *RigidBody, childA int, hasRestA bool, restA float64, o *RigidBody, childB int, hasRestB bool, restB float64, x0, y0, a0, dx, dy, da, reach, half, ox0, oy0, oa0, odx, ody, oda, oReach float64, best *ccdHit) {
	rdx, rdy := dx-odx, dy-ody
	spin := float64(math.Abs(da)*reach) + float64(math.Abs(oda)*oReach)
	t := 0.0
	tPrev := 0.0
	var lastN, lastPt vec2
	havePrev := false
	for iter := range ccdMaxIterations {
		h, _, _, ok := b.sweepChildHull(childA, x0+float64(dx*t), y0+float64(dy*t), a0+float64(da*t))
		if !ok {
			return
		}
		oh, _, _, ok := o.sweepChildHull(childB, ox0+float64(odx*t), oy0+float64(ody*t), oa0+float64(oda*t))
		if !ok {
			return
		}
		sep, n, pa, pb, ok := hullSeparation(&h, &oh)
		if !ok {
			if havePrev && tPrev < best.t && ccdOneWayAllows(o, lastN) {
				*best = ccdHit{t: tPrev, n: lastN, point: lastPt, target: o, childA: childA, childB: childB, hasRestA: hasRestA, restA: restA, hasRestB: hasRestB, restB: restB}
			}
			return
		}
		relLin := float64(rdx*n.x) + float64(rdy*n.y)
		if iter == 0 && sep <= ccdTargetSeparation+ccdTolerance {
			if !ccdOneWayAllows(o, n) {
				return
			}
			// As against a static target: left to the regular contacts when shallow, stopped where it is when the touching points close deep, and otherwise turned until another of its points strikes the target.
			if relLin+spin-max(0, sep) <= 0.5*half {
				return
			}
			if pointStepMotion(pa, x0, y0, dx, dy, da, n)-pointStepMotion(pb, ox0, oy0, odx, ody, oda, n)-max(0, sep) > 0.5*half {
				if t < best.t {
					*best = ccdHit{t: t, n: n, point: vec2{pa.x + float64(n.x*h.r), pa.y + float64(n.y*h.r)}, target: o, childA: childA, childB: childB, hasRestA: hasRestA, restA: restA, hasRestB: hasRestB, restB: restB}
				}
				return
			}
			if pt, pp, ok := sweepPivot(b, childA, x0, y0, a0, dx, dy, da, reach, half, n, nil, o, childB, ox0, oy0, oa0, odx, ody, oda, oReach); ok && pt < best.t {
				*best = ccdHit{t: pt, n: n, point: pp, target: o, childA: childA, childB: childB, hasRestA: hasRestA, restA: restA, hasRestB: hasRestB, restB: restB}
			}
			return
		}
		approach := relLin + spin
		if sep <= ccdTargetSeparation+ccdTolerance || iter == ccdMaxIterations-1 {
			if !ccdOneWayAllows(o, n) {
				return
			}
			if t < best.t {
				*best = ccdHit{t: t, n: n, point: vec2{pa.x + float64(n.x*h.r), pa.y + float64(n.y*h.r)}, target: o, childA: childA, childB: childB, hasRestA: hasRestA, restA: restA, hasRestB: hasRestB, restB: restB}
			}
			return
		}
		if approach <= 0 {
			return
		}
		tPrev = t
		lastN = n
		lastPt = vec2{pa.x + float64(n.x*h.r), pa.y + float64(n.y*h.r)}
		havePrev = true
		t += (sep - ccdTargetSeparation) / approach
		if t >= 1 || t >= best.t {
			return
		}
	}
}

func sweepCompoundAgainstMoving(b, o *RigidBody, x0, y0, a0, dx, dy, da, reach, half, ox0, oy0, oa0, odx, ody, oda, oReach float64, best *ccdHit) {
	nA := 1
	var childrenA []CompoundChild
	if b.Shape.Kind == ShapeCompound {
		childrenA, _, _, _, _ = b.rigidCompoundChildren()
		nA = len(childrenA)
	}
	nB := 1
	var childrenB []CompoundChild
	if o.Shape.Kind == ShapeCompound {
		childrenB, _, _, _, _ = o.rigidCompoundChildren()
		nB = len(childrenB)
	}
	for ia := range nA {
		la, ma := effectiveLayer(b.Layer), effectiveLayer(b.Mask)
		var hasRA bool
		var rA float64
		cReach, cHalf := reach, half
		if b.Shape.Kind == ShapeCompound {
			ca := childrenA[ia]
			if ca.Sensor || ca.Shape.Empty() || ca.Shape.Kind == ShapeChain {
				continue
			}
			la, ma = childEffectiveLayer(ca.Layer, b.Layer), childEffectiveMask(ca.Mask, b.Mask)
			hasRA = ca.HasRestitution && isFinite32(ca.Restitution)
			rA = max(0, float64(ca.Restitution))
			var ok bool
			_, cReach, cHalf, ok = b.sweepChildHull(ia, x0+dx, y0+dy, a0+da)
			if !ok {
				continue
			}
		}
		for ib := range nB {
			lb, mb := effectiveLayer(o.Layer), effectiveLayer(o.Mask)
			var hasRB bool
			var rB float64
			coReach := oReach
			if o.Shape.Kind == ShapeCompound {
				cb := childrenB[ib]
				if cb.Sensor || cb.Shape.Empty() || cb.Shape.Kind == ShapeChain {
					continue
				}
				lb, mb = childEffectiveLayer(cb.Layer, o.Layer), childEffectiveMask(cb.Mask, o.Mask)
				hasRB = cb.HasRestitution && isFinite32(cb.Restitution)
				rB = max(0, float64(cb.Restitution))
				var ok bool
				_, coReach, _, ok = o.sweepChildHull(ib, ox0+odx, oy0+ody, oa0+oda)
				if !ok {
					continue
				}
			}
			if (la&mb) == 0 || (lb&ma) == 0 {
				continue
			}
			sweepChildAgainstMoving(b, ia, hasRA, rA, o, ib, hasRB, rB, x0, y0, a0, dx, dy, da, cReach, cHalf, ox0, oy0, oa0, odx, ody, oda, coReach, best)
		}
	}
}

// pointStepMotion returns how far along unit normal n a body's step carries the point at p of its start pose, centered at (x0, y0), to first order: its translation (dx, dy) plus its turn da about the center at p's offset, the distance the point's velocity covers in the step. An impact that removes the point's approach velocity therefore leaves it only what the next step's forces add.
func pointStepMotion(p vec2, x0, y0, dx, dy, da float64, n vec2) float64 {
	rx, ry := p.x-x0, p.y-y0
	return float64(dx*n.x) + float64(dy*n.y) + float64(da*(float64(rx*n.y)-float64(ry*n.x)))
}

// ccdPivotDepth is how far, as a fraction of its half thickness, sweepPivot lets a body pivoting on a surface it touches pass that surface's near side before it stops the body, well within the overlap the regular contacts resolve.
const ccdPivotDepth = 0.25

// sweepPivot runs conservative advancement of child childA of b, which touches the target at the start of the step along unit normal n, until the point of its core that reaches farthest along n would pass the target's near side by ccdPivotDepth of its half thickness. The target is the static hull target, or when target is nil child childB of body o, whose core reaches oReach from its center, moving from pose (ox0, oy0, oa0) by (odx, ody, oda). It returns that time and point, or false when no point gets that deep this step or one already is at the start. The point it touches may stay on the surface while it turns, so the sweep measures the depth past the surface's plane rather than the gap to it, and stops the body as its next corner strikes, as a thin body landing on one corner falls onto another.
func sweepPivot(b *RigidBody, childA int, x0, y0, a0, dx, dy, da, reach, half float64, n vec2, target *hull, o *RigidBody, childB int, ox0, oy0, oa0, odx, ody, oda, oReach float64) (float64, vec2, bool) {
	spin := float64(math.Abs(da)*reach) + float64(math.Abs(oda)*oReach)
	approach := float64((dx-odx)*n.x) + float64((dy-ody)*n.y) + spin
	if !(approach > 0) {
		return 0, vec2{}, false
	}
	level := float64(-ccdPivotDepth * half)
	t := 0.0
	for iter := range ccdMaxIterations {
		h, _, _, ok := b.sweepChildHull(childA, x0+float64(dx*t), y0+float64(dy*t), a0+float64(da*t))
		if !ok {
			return 0, vec2{}, false
		}
		th := target
		if o != nil {
			oh, _, _, ok := o.sweepChildHull(childB, ox0+float64(odx*t), oy0+float64(ody*t), oa0+float64(oda*t))
			if !ok {
				return 0, vec2{}, false
			}
			th = &oh
		}
		far := h.v[0]
		for _, v := range h.v[1:h.count] {
			if dot2(n, v) > dot2(n, far) {
				far = v
			}
		}
		gap := nearOffset(th, n) - dot2(n, far) - h.r
		if gap <= level+ccdTolerance || iter == ccdMaxIterations-1 {
			if iter == 0 {
				return 0, vec2{}, false
			}
			return t, vec2{far.x + float64(n.x*h.r), far.y + float64(n.y*h.r)}, true
		}
		t += (gap - level) / approach
		if t >= 1 {
			return 0, vec2{}, false
		}
	}
	return 0, vec2{}, false
}

const (
	// ccdImpactGap is how far apart a body stopped by continuous collision may be from a static piece for that piece to share the impact: the gap the sweep leaves, its tolerance and a margin for rounding the stopped pose.
	ccdImpactGap = ccdTargetSeparation + ccdTolerance + 0.05
	// ccdImpactNormalTolerance is how far below 1 the dot product of a piece's normal and the impact's may fall for the piece to share the impact, so the tiles of a flat floor share it and a wall beside it does not.
	ccdImpactNormalTolerance = 1e-3
	// ccdImpactIterations is how many passes the impact's impulses take over its points, which converges for the two points of a face landing flat and the few of a face across several tiles.
	ccdImpactIterations = 16
)

// ccdImpactPoint is a point where a body stopped by continuous collision meets the surface, with the unit normal from the body toward the surface, its offset from each body's center, its normal mass, the velocity it must leave at and the impulse accumulated so far.
type ccdImpactPoint struct {
	p, n, r, rb vec2
	target      *RigidBody
	k, bias     float64
	pn          float64
	approach    float64
}

// resolveImpact removes the relative velocity of b into the surface it hit at every point where its face meets it, bouncing each by the pair's restitution when it struck faster than restitutionThresh, and returns the fastest a point was approaching the surface and that point. When hitting a static surface, the points are those of every static candidate piece no support hides, within ccdImpactGap of b and facing the impact's normal, so a box landing flat across the seam of two floor tiles is stopped at all of its bottom corners at once, without spinning about the one corner the sweep reached first. When hitting a dynamic or kinematic body, the points are gathered against that body at targetPose and equal-and-opposite impulses transfer momentum to a dynamic target.
func (w *RigidWorld) resolveImpact(b *RigidBody, hit ccdHit, targetPose rigidPose, candidates []ccdCandidate, supports []ccdSupport, restitutionThresh float64) (float64, vec2) {
	pts := w.scratch.ccdPoints[:0]
	kept := w.scratch.ccdManifolds[:0]
	rA := float64(b.Restitution)
	if hit.hasRestA {
		rA = hit.restA
	}
	rB := float64(hit.target.Restitution)
	if hit.hasRestB {
		rB = hit.restB
	}
	e := max(0, max(rA, rB))
	if bh, _, _, ok := b.sweepChildHull(hit.childA, float64(b.X), float64(b.Y), float64(b.Angle)); ok {
		// Moved this far along the normal, the body overlaps every piece that shares the impact, so their manifolds give the points its face meets them at.
		shift := ccdImpactGap + 0.01
		moved := bh
		for i := range moved.count {
			moved.v[i] = vec2{moved.v[i].x + float64(hit.n.x*shift), moved.v[i].y + float64(hit.n.y*shift)}
		}
		if hit.target.Static {
			bl, bm := effectiveLayer(b.Layer), effectiveLayer(b.Mask)
			if b.Shape.Kind == ShapeCompound {
				if children, _, _, _, valid := b.rigidCompoundChildren(); valid && hit.childA >= 0 && hit.childA < len(children) {
					bl = childEffectiveLayer(children[hit.childA].Layer, b.Layer)
					bm = childEffectiveMask(children[hit.childA].Mask, b.Mask)
				}
			}
			for ci := range candidates {
				c := &candidates[ci]
				if (bl&c.mask) == 0 || (c.layer&bm) == 0 || behindSupport(&c.h, supports) {
					continue
				}
				sep, n, _, _, ok := hullSeparation(&bh, &c.h)
				if !ok || sep > ccdImpactGap || dot2(n, hit.n) < 1-ccdImpactNormalTolerance {
					continue
				}
				m := collideHullsWithin(&c.h, &moved, speculativeDistance)
				if m = withoutReportedPoints(m, kept); m.count == 0 {
					continue
				}
				kept = append(kept, m)
				crB := float64(c.st.Restitution)
				if c.hasRest {
					crB = c.rest
				}
				ce := max(0, max(rA, crB))
				for _, mp := range m.points[:m.count] {
					pts = append(pts, ccdImpactPoint{p: vec2{mp.x - float64(hit.n.x*shift), mp.y - float64(hit.n.y*shift)}, n: vec2{-m.nx, -m.ny}, target: c.st, bias: ce})
				}
			}
		} else if oh, _, _, ok := hit.target.sweepChildHull(hit.childB, float64(targetPose.x), float64(targetPose.y), float64(targetPose.angle)); ok {
			m := collideHullsWithin(&oh, &moved, speculativeDistance)
			for _, mp := range m.points[:m.count] {
				pts = append(pts, ccdImpactPoint{p: vec2{mp.x - float64(hit.n.x*shift), mp.y - float64(hit.n.y*shift)}, n: vec2{-m.nx, -m.ny}, target: hit.target, bias: e})
			}
		}
	}
	// An impact at time 0 always stops the point the sweep struck too: the body has not moved this step, so any approach left there would drive that point into the same surface on the next step and stop the body where it is again, frozen while gravity keeps adding to its velocity.
	if len(pts) == 0 || hit.t == 0 {
		pts = append(pts, ccdImpactPoint{p: hit.point, n: hit.n, target: hit.target, bias: e})
	}
	w.scratch.ccdManifolds = kept

	speed, at := 0.0, pts[0].p
	pivBX, pivBY := b.solverPivot()
	for i := range pts {
		ip := &pts[i]
		ip.r = vec2{ip.p.x - pivBX, ip.p.y - pivBY}
		rn := float64(ip.r.x*ip.n.y) - float64(ip.r.y*ip.n.x)
		ip.k = float64(b.InvMass) + float64(float64(float64(b.InvInertia)*rn)*rn)
		if ip.target.Static {
			ip.approach = b.pointNormalVelocity(ip.r, ip.n)
		} else {
			pivTX, pivTY := float64(targetPose.x), float64(targetPose.y)
			if !ip.target.fixed() {
				pivTX, pivTY = poseCOM(targetPose, ip.target.CenterOfMass)
			}
			ip.rb = vec2{ip.p.x - pivTX, ip.p.y - pivTY}
			rnb := float64(ip.rb.x*ip.n.y) - float64(ip.rb.y*ip.n.x)
			ip.k = ip.k + float64(ip.target.InvMass) + float64(float64(float64(ip.target.InvInertia)*rnb)*rnb)
			ip.approach = b.pointNormalVelocity(ip.r, ip.n) - ip.target.pointNormalVelocity(ip.rb, ip.n)
		}
		if ip.approach > speed {
			speed, at = ip.approach, ip.p
		}
		// bias holds the restitution until here; the point must leave at that fraction of its approach when it struck hard enough to bounce.
		if ip.approach > restitutionThresh {
			ip.bias = float64(ip.bias * ip.approach)
		} else {
			ip.bias = 0
		}
	}
	for range ccdImpactIterations {
		for i := range pts {
			ip := &pts[i]
			if !(ip.k > 0) {
				continue
			}
			vn := b.pointNormalVelocity(ip.r, ip.n)
			if !ip.target.Static {
				vn -= ip.target.pointNormalVelocity(ip.rb, ip.n)
			}
			pn := max(ip.pn+float64(vn+ip.bias)/ip.k, 0)
			j := pn - ip.pn
			ip.pn = pn
			jx, jy := float64(j*ip.n.x), float64(j*ip.n.y)
			b.applyImpulseRaw(-jx, -jy, ip.r.x, ip.r.y)
			if !ip.target.fixed() {
				ip.target.applyImpulseRaw(jx, jy, ip.rb.x, ip.rb.y)
			}
		}
	}
	w.scratch.ccdPoints = pts
	return speed, at
}

// pointNormalVelocity returns the speed along unit normal n of the point of b at offset r from its center.
func (b *RigidBody) pointNormalVelocity(r, n vec2) float64 {
	vx := float64(b.VX) - float64(float64(b.AngularVel)*r.y)
	vy := float64(b.VY) + float64(float64(b.AngularVel)*r.x)
	return float64(vx*n.x) + float64(vy*n.y)
}

// beginImpact records that continuous collision stopped b against the surface of hit, approaching it at speed at point: a ContactBegin event with that speed, the impact speed the contacts of later steps no longer see once the impact has removed it, unless the two are already in contact. The contact then lasts while the regular contacts name it or the two stay within contactEndGap.
func (w *RigidWorld) beginImpact(b *RigidBody, hit ccdHit, speed float64, point vec2) {
	a, o := b, hit.target
	nx, ny := hit.n.x, hit.n.y
	isTile := w.isTileBody(o)
	if !isTile && o.index < b.index {
		a, o = o, b
		nx, ny = -nx, -ny
	}
	for _, t := range w.touching {
		if t.a == a && t.b == o {
			return
		}
	}
	t := rigidTouch{a: a, b: o}
	if grid, g, ok := w.tileSlotFor(o); ok {
		t.col, t.row = g.cellAt(hit.sub)
		t.flags = tileFlagsOn(grid, g, t.col, t.row)
	}
	w.touching = append(w.touching, t)
	w.contactEvents = append(w.contactEvents, ContactEvent{
		Kind:          ContactBegin,
		BodyA:         a,
		BodyB:         t.bodyB(w),
		Tile:          isTile,
		Col:           t.col,
		Row:           t.row,
		TileFlags:     t.flags,
		Point:         core.Point{X: core.Points(point.x), Y: core.Points(point.y)},
		NormalX:       float32(nx),
		NormalY:       float32(ny),
		ApproachSpeed: float32(speed),
	})
}
