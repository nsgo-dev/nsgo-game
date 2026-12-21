package csg

import (
	"fmt"
	"math"
)

const bevelMiterLimit = 4.0

// bevelSpec holds validated bevel parameters in the contour's XY coordinate space
// and world Z units.
type bevelSpec struct {
	thickness float64
	size      float64
	offset    float64
	segments  int
}

// parseBevel validates bevel parameters for Polygon (PolygonDepth) and Text.
// When all of thickness, size, and offset are zero, active is false and callers run their unbeveled path.
func parseBevel(thickness, size, offset float32, segments int, label string) (spec bevelSpec, active bool, err error) {
	if !isFinite32(thickness) || thickness < 0 {
		return bevelSpec{}, false, fmt.Errorf("%w: %s bevelThickness %v must be finite and non-negative", ErrInvalidInput, label, thickness)
	}
	if !isFinite32(size) || size < 0 {
		return bevelSpec{}, false, fmt.Errorf("%w: %s bevelSize %v must be finite and non-negative", ErrInvalidInput, label, size)
	}
	if !isFinite32(offset) {
		return bevelSpec{}, false, fmt.Errorf("%w: %s bevelOffset %v must be finite", ErrInvalidInput, label, offset)
	}
	if segments < 0 {
		return bevelSpec{}, false, fmt.Errorf("%w: %s bevelSegments %d must be non-negative", ErrInvalidInput, label, segments)
	}
	if thickness == 0 && size == 0 {
		if offset != 0 {
			return bevelSpec{}, false, fmt.Errorf("%w: %s bevelOffset %v requires positive bevelThickness and bevelSize", ErrInvalidInput, label, offset)
		}
		return bevelSpec{}, false, nil
	}
	if thickness == 0 || size == 0 {
		return bevelSpec{}, false, fmt.Errorf("%w: %s bevel requires both positive bevelThickness (%v) and bevelSize (%v)", ErrInvalidInput, label, thickness, size)
	}
	s := segments
	switch {
	case s == 0:
		s = defaultBevelSegments
	case s > maxBevelSegments:
		s = maxBevelSegments
	}
	return bevelSpec{
		thickness: float64(thickness),
		size:      float64(size),
		offset:    float64(offset),
		segments:  s,
	}, true, nil
}

// computeLoopMiters returns the per-vertex outward miter vector for a closed simple loop
// wound so the solid lies on its left (CCW outer outline or CW hole).
func computeLoopMiters(loop []v2) []v2 {
	n := len(loop)
	edgeN := make([]v2, n)
	for i := range n {
		j := (i + 1) % n
		dx := loop[j].x - loop[i].x
		dy := loop[j].y - loop[i].y
		l := math.Hypot(dx, dy)
		if l > 1e-12 {
			edgeN[i] = v2{dy / l, -dx / l}
		}
	}
	miters := make([]v2, n)
	for i := range n {
		prev := (i + n - 1) % n
		n0, n1 := edgeN[prev], edgeN[i]
		dot := n0.x*n1.x + n0.y*n1.y
		denom := 1.0 + dot
		var m v2
		if denom > 1e-6 {
			m = v2{(n0.x + n1.x) / denom, (n0.y + n1.y) / denom}
		} else {
			// Near-180-degree hairpin: point along the bisector or incoming edge direction.
			bx, by := n0.x+n1.x, n0.y+n1.y
			if bl := math.Hypot(bx, by); bl > 1e-9 {
				m = v2{bx * bevelMiterLimit / bl, by * bevelMiterLimit / bl}
			} else {
				dx := loop[i].x - loop[prev].x
				dy := loop[i].y - loop[prev].y
				if l := math.Hypot(dx, dy); l > 1e-12 {
					m = v2{dx * bevelMiterLimit / l, dy * bevelMiterLimit / l}
				} else {
					m = n1
				}
			}
		}
		if ml := math.Hypot(m.x, m.y); ml > bevelMiterLimit {
			s := bevelMiterLimit / ml
			m.x *= s
			m.y *= s
		}
		miters[i] = m
	}
	return miters
}

func offsetLoop(loop, miters []v2, dist float64) []v2 {
	out := make([]v2, len(loop))
	for i, p := range loop {
		out[i] = v2{p.x + miters[i].x*dist, p.y + miters[i].y*dist}
	}
	return out
}

// buildBevelRings builds and validates the segs+1 offset rings for outer + holes from
// offset (at the cap, step 0) to offset+size (at the straight side wall, step segs).
func buildBevelRings(outer []v2, holes [][]v2, spec bevelSpec, minEdge float64, label string) ([][][]v2, error) {
	loops := make([][]v2, 1+len(holes))
	loops[0] = outer
	copy(loops[1:], holes)

	miters := make([][]v2, len(loops))
	for li, loop := range loops {
		miters[li] = computeLoopMiters(loop)
	}

	rings := make([][][]v2, spec.segments+1)
	for k := 0; k <= spec.segments; k++ {
		angle := (math.Pi * 0.5) * float64(k) / float64(spec.segments)
		dist := spec.offset + spec.size*math.Sin(angle)
		ringLoops := make([][]v2, len(loops))
		for li, loop := range loops {
			ringLoops[li] = offsetLoop(loop, miters[li], dist)
		}
		if err := validateBevelRing(loops[0], loops[1:], ringLoops[0], ringLoops[1:], minEdge, label); err != nil {
			return nil, err
		}
		rings[k] = ringLoops
	}
	return rings, nil
}

func validateBevelRing(origOuter []v2, origHoles [][]v2, outer []v2, holes [][]v2, minEdge float64, label string) error {
	if err := validateSimpleOffsetLoop(origOuter, outer, true, minEdge, label+" bevel outline"); err != nil {
		return err
	}
	for hi, h := range holes {
		if err := validateSimpleOffsetLoop(origHoles[hi], h, false, minEdge, fmt.Sprintf("%s bevel hole %d", label, hi)); err != nil {
			return err
		}
		if loopsTouchOrCross2D(h, outer, minEdge) {
			return fmt.Errorf("%w: %s bevel causes hole %d to touch or cross the outline", ErrInvalidInput, label, hi)
		}
		if !pointInContour(h[0], outer) {
			return fmt.Errorf("%w: %s bevel moves hole %d outside the outline", ErrInvalidInput, label, hi)
		}
		for prev := range hi {
			if loopsTouchOrCross2D(h, holes[prev], minEdge) {
				return fmt.Errorf("%w: %s bevel causes hole %d to touch or cross hole %d", ErrInvalidInput, label, hi, prev)
			}
			if pointInContour(h[0], holes[prev]) || pointInContour(holes[prev][0], h) {
				return fmt.Errorf("%w: %s bevel causes hole %d to overlap hole %d", ErrInvalidInput, label, hi, prev)
			}
		}
	}
	return nil
}

func validateSimpleOffsetLoop(orig, pts []v2, wantCCW bool, minEdge float64, label string) error {
	n := len(pts)
	if n < 3 {
		return fmt.Errorf("%w: %s collapsed to fewer than 3 vertices", ErrInvalidInput, label)
	}
	minEdgeSq := minEdge * minEdge
	for i := range n {
		j := (i + 1) % n
		dx := pts[j].x - pts[i].x
		dy := pts[j].y - pts[i].y
		if !isFinite64(pts[i].x) || !isFinite64(pts[i].y) {
			return fmt.Errorf("%w: %s has non-finite vertex", ErrInvalidInput, label)
		}
		if dx*dx+dy*dy <= minEdgeSq {
			return fmt.Errorf("%w: %s edge %d collapsed under bevel", ErrInvalidInput, label, i)
		}
		odx := orig[j].x - orig[i].x
		ody := orig[j].y - orig[i].y
		if dx*odx+dy*ody <= 0 {
			return fmt.Errorf("%w: %s edge %d inverted under bevel", ErrInvalidInput, label, i)
		}
	}
	area := contourArea(pts)
	if (wantCCW && area <= 1e-10) || (!wantCCW && area >= -1e-10) {
		return fmt.Errorf("%w: %s inverted or collapsed under bevel", ErrInvalidInput, label)
	}
	for i := range n {
		a0, a1 := pts[i], pts[(i+1)%n]
		for j := i + 2; j < n; j++ {
			if i == 0 && j == n-1 {
				continue
			}
			b0, b1 := pts[j], pts[(j+1)%n]
			if segmentsTouchOrCross2D(a0, a1, b0, b1, minEdge) {
				return fmt.Errorf("%w: %s self-intersects under bevel", ErrInvalidInput, label)
			}
		}
	}
	return nil
}

func loopsTouchOrCross2D(a, b []v2, eps float64) bool {
	for i := range a {
		a0, a1 := a[i], a[(i+1)%len(a)]
		for j := range b {
			b0, b1 := b[j], b[(j+1)%len(b)]
			if segmentsTouchOrCross2D(a0, a1, b0, b1, eps) {
				return true
			}
		}
	}
	return false
}

func pointToSegDistSq2D(p, a, b v2) float64 {
	dx, dy := b.x-a.x, b.y-a.y
	l2 := dx*dx + dy*dy
	if l2 == 0 {
		ex, ey := p.x-a.x, p.y-a.y
		return ex*ex + ey*ey
	}
	t := ((p.x-a.x)*dx + (p.y-a.y)*dy) / l2
	t = max(0.0, min(1.0, t))
	ex := p.x - (a.x + t*dx)
	ey := p.y - (a.y + t*dy)
	return ex*ex + ey*ey
}

func segmentsTouchOrCross2D(a, b, c, d v2, eps float64) bool {
	if max(a.x, b.x) < min(c.x, d.x)-eps || max(c.x, d.x) < min(a.x, b.x)-eps ||
		max(a.y, b.y) < min(c.y, d.y)-eps || max(c.y, d.y) < min(a.y, b.y)-eps {
		return false
	}
	d1 := cross2D(a, b, c)
	d2 := cross2D(a, b, d)
	d3 := cross2D(c, d, a)
	d4 := cross2D(c, d, b)
	if ((d1 > 0 && d2 < 0) || (d1 < 0 && d2 > 0)) &&
		((d3 > 0 && d4 < 0) || (d3 < 0 && d4 > 0)) {
		return true
	}
	epsSq := eps * eps
	return pointToSegDistSq2D(c, a, b) <= epsSq ||
		pointToSegDistSq2D(d, a, b) <= epsSq ||
		pointToSegDistSq2D(a, c, d) <= epsSq ||
		pointToSegDistSq2D(b, c, d) <= epsSq
}

// appendBeveledExtrusion appends a watertight beveled extrusion (front cap, front bevel strips,
// straight side wall, back bevel strips, back cap) to dst.
// capPts and capTris must triangulate rings[0] (the outer + hole contours at offset = spec.offset).
// scale maps contour XY coordinates into world units; h is half of the straight side wall depth in world units.
func appendBeveledExtrusion(
	dst []*poly,
	capPts []v2,
	capTris [][3]int,
	rings [][][]v2,
	h float64,
	spec bevelSpec,
	scale float64,
	capUV func(v2) v2,
	label string,
) ([]*poly, error) {
	segs := spec.segments
	totalRings := 2*segs + 2
	numLoops := len(rings[0])
	totalLoopPts := 0
	for _, loop := range rings[0] {
		totalLoopPts += len(loop)
	}
	estPolys := len(dst) + len(capTris)*2 + (totalRings-1)*totalLoopPts*2
	if estPolys > maxPolygonBudget {
		return nil, ErrComplexityLimit
	}

	ringRef := make([]int, totalRings)
	ringZ := make([]float64, totalRings)
	ringNR := make([]float64, totalRings)
	ringNZ := make([]float64, totalRings)
	ringDWorld := make([]float64, totalRings)

	bt := spec.thickness
	bsWorld := spec.size * scale
	boWorld := spec.offset * scale
	for r := range totalRings {
		if r <= segs {
			k := r
			angle := (math.Pi * 0.5) * float64(k) / float64(segs)
			s, c := math.Sin(angle), math.Cos(angle)
			ringRef[r] = k
			ringZ[r] = h + bt*c
			ringDWorld[r] = boWorld + bsWorld*s
			ringNR[r] = bt * s
			ringNZ[r] = bsWorld * c
		} else {
			k := totalRings - 1 - r
			angle := (math.Pi * 0.5) * float64(k) / float64(segs)
			s, c := math.Sin(angle), math.Cos(angle)
			ringRef[r] = k
			ringZ[r] = -(h + bt*c)
			ringDWorld[r] = boWorld + bsWorld*s
			ringNR[r] = bt * s
			ringNZ[r] = -bsWorld * c
		}
	}

	profileV := make([]float64, totalRings)
	for r := 1; r < totalRings; r++ {
		dd := ringDWorld[r] - ringDWorld[r-1]
		dz := ringZ[r] - ringZ[r-1]
		profileV[r] = profileV[r-1] + math.Hypot(dd, dz)
	}
	if totalLen := profileV[totalRings-1]; totalLen > 1e-12 {
		for r := range profileV {
			profileV[r] /= totalLen
		}
	}

	world := func(p v2, z float64) v3 { return v3{p.x * scale, p.y * scale, z} }

	// Front (+Z) and back (-Z) caps at z = ±(h + bt).
	frontN, backN := v3{0, 0, 1}, v3{0, 0, -1}
	zFront, zBack := ringZ[0], ringZ[totalRings-1]
	for _, t := range capTris {
		a, b, c := capPts[t[0]], capPts[t[1]], capPts[t[2]]
		pFront, okF := newPoly([]vertex{
			{pos: world(a, zFront), nrm: frontN, uv: capUV(a)},
			{pos: world(b, zFront), nrm: frontN, uv: capUV(b)},
			{pos: world(c, zFront), nrm: frontN, uv: capUV(c)},
		}, 0)
		pBack, okB := newPoly([]vertex{
			{pos: world(a, zBack), nrm: backN, uv: capUV(a)},
			{pos: world(c, zBack), nrm: backN, uv: capUV(c)},
			{pos: world(b, zBack), nrm: backN, uv: capUV(b)},
		}, 0)
		if !okF || !okB {
			return nil, fmt.Errorf("%w: %s bevel produced a degenerate cap triangle", ErrInvalidInput, label)
		}
		dst = append(dst, pFront, pBack)
	}

	// Perimeter U coordinates computed from the straight side wall ring (rings[segs]).
	perims := make([][]float64, numLoops)
	for li := range numLoops {
		perims[li] = perimeterCoords(rings[segs][li])
	}

	emitQuadTris := func(v0, v1, v2v, v3v vertex) error {
		p1, ok1 := newPoly([]vertex{v0, v1, v2v}, 0)
		p2, ok2 := newPoly([]vertex{v0, v2v, v3v}, 0)
		if ok1 && ok2 {
			dst = append(dst, p1, p2)
			return nil
		}
		// Try the alternate diagonal when a miter corner makes the first diagonal near-collinear.
		q1, ok3 := newPoly([]vertex{v0, v1, v3v}, 0)
		q2, ok4 := newPoly([]vertex{v1, v2v, v3v}, 0)
		if ok3 && ok4 {
			dst = append(dst, q1, q2)
			return nil
		}
		return fmt.Errorf("%w: %s bevel produced a degenerate side triangle (increase bevelThickness/bevelSize or lower bevelSegments)", ErrInvalidInput, label)
	}

	for li := range numLoops {
		perim := perims[li]
		loopLen := len(rings[0][li])
		for r := range totalRings - 1 {
			topLoop := rings[ringRef[r]][li]
			botLoop := rings[ringRef[r+1]][li]
			zTop, zBot := ringZ[r], ringZ[r+1]
			vTop, vBot := profileV[r], profileV[r+1]
			isStraightWall := r == segs
			isChamfer := !isStraightWall && segs == 1

			for i := range loopLen {
				j := (i + 1) % loopLen
				a0, a1 := topLoop[i], topLoop[j]
				b0, b1 := botLoop[i], botLoop[j]

				p0 := world(a0, zTop)
				p1 := world(b0, zBot)
				p2 := world(b1, zBot)
				p3 := world(a1, zTop)

				var nTop, nBot v3
				if isStraightWall {
					n, ok := (v3{a1.y - a0.y, -(a1.x - a0.x), 0}).norm()
					if !ok {
						return nil, fmt.Errorf("%w: %s bevel side edge collapsed", ErrInvalidInput, label)
					}
					nTop, nBot = n, n
				} else if isChamfer {
					// Flat chamfer normal from the quad's actual 3D plane.
					n, ok := p1.sub(p0).cross(p2.sub(p0)).norm()
					if !ok {
						n, ok = p2.sub(p0).cross(p3.sub(p0)).norm()
					}
					if !ok {
						return nil, fmt.Errorf("%w: %s chamfer face collapsed", ErrInvalidInput, label)
					}
					nTop, nBot = n, n
				} else {
					enTop, okT := (v3{a1.y - a0.y, -(a1.x - a0.x), 0}).norm()
					enBot, okB := (v3{b1.y - b0.y, -(b1.x - b0.x), 0}).norm()
					if !okT || !okB {
						return nil, fmt.Errorf("%w: %s bevel edge collapsed", ErrInvalidInput, label)
					}
					nt, okNT := (v3{enTop.x * ringNR[r], enTop.y * ringNR[r], ringNZ[r]}).norm()
					nb, okNB := (v3{enBot.x * ringNR[r+1], enBot.y * ringNR[r+1], ringNZ[r+1]}).norm()
					if !okNT || !okNB {
						return nil, fmt.Errorf("%w: %s bevel normal collapsed", ErrInvalidInput, label)
					}
					nTop, nBot = nt, nb
				}

				v0 := vertex{pos: p0, nrm: nTop, uv: v2{perim[i], vTop}}
				v1 := vertex{pos: p1, nrm: nBot, uv: v2{perim[i], vBot}}
				v2v := vertex{pos: p2, nrm: nBot, uv: v2{perim[i+1], vBot}}
				v3v := vertex{pos: p3, nrm: nTop, uv: v2{perim[i+1], vTop}}
				if err := emitQuadTris(v0, v1, v2v, v3v); err != nil {
					return nil, err
				}
			}
		}
	}

	return dst, nil
}
