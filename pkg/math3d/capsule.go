package math3d

import "math"

// Capsule is a 3D swept-sphere volume defined by a line segment from Start to
// End and a non-negative Radius. When Start == End, the capsule reduces to a
// sphere of Radius centered at Start.
//
// A Capsule is empty when Radius < 0 or any component of Start, End, or Radius
// is non-finite.
type Capsule struct {
	Start  Vec3
	End    Vec3
	Radius float32
}

// Empty reports whether c represents an empty or invalid volume (negative
// radius or any non-finite field).
func (c Capsule) Empty() bool {
	return c.Radius < 0 || !isFinite32(c.Radius) || !c.Start.IsFinite() || !c.End.IsFinite()
}

// AABB returns the tight world-space axis-aligned bounding box enclosing c,
// or AABBEmpty if c is empty.
func (c Capsule) AABB() AABB {
	if c.Empty() {
		return AABBEmpty()
	}
	lo := c.Start.Min(c.End)
	hi := c.Start.Max(c.End)
	r := Vec3{c.Radius, c.Radius, c.Radius}
	return AABB{
		Min: lo.Sub(r),
		Max: hi.Add(r),
	}
}

// closestPointOnSegment64 returns the point on closed segment [a, b] closest
// to p in float64.
func closestPointOnSegment64(a, b, p vec3f64) vec3f64 {
	ab := b.sub(a)
	abLenSq := ab.lenSq()
	if abLenSq == 0 {
		return a
	}
	t := clamp64(p.sub(a).dot(ab)/abLenSq, 0, 1)
	return a.add(ab.scale(t))
}

// ContainsPoint reports whether p lies inside or on the boundary of c.
func (c Capsule) ContainsPoint(p Vec3) bool {
	if c.Empty() || !p.IsFinite() {
		return false
	}
	pf := v3f64(p)
	q := closestPointOnSegment64(v3f64(c.Start), v3f64(c.End), pf)
	r := float64(c.Radius)
	return pf.sub(q).lenSq() <= r*r
}

// ClosestPoint returns the point in or on c closest to p. If p lies inside c,
// p itself is returned. If c is empty or p is non-finite, p is returned
// unchanged.
func (c Capsule) ClosestPoint(p Vec3) Vec3 {
	if c.Empty() || !p.IsFinite() {
		return p
	}
	pf := v3f64(p)
	q := closestPointOnSegment64(v3f64(c.Start), v3f64(c.End), pf)
	diff := pf.sub(q)
	d2 := diff.lenSq()
	r := float64(c.Radius)
	if d2 <= r*r {
		return p
	}
	return q.add(diff.scale(r / math.Sqrt(d2))).vec3()
}

// IntersectsSphere reports whether c overlaps or touches sphere s.
func (c Capsule) IntersectsSphere(s Sphere) bool {
	if c.Empty() || s.Radius < 0 || !isFinite32(s.Radius) || !s.Center.IsFinite() {
		return false
	}
	sc := v3f64(s.Center)
	q := closestPointOnSegment64(v3f64(c.Start), v3f64(c.End), sc)
	rSum := float64(c.Radius) + float64(s.Radius)
	return sc.sub(q).lenSq() <= rSum*rSum
}

// segmentSegmentDistSq64 returns the exact squared Euclidean distance between
// closed line segments [p1, q1] and [p2, q2] in float64 (Ericson RTCD §5.1.9).
func segmentSegmentDistSq64(p1, q1, p2, q2 vec3f64) float64 {
	d1 := q1.sub(p1)
	d2 := q2.sub(p2)
	r := p1.sub(p2)
	a := d1.lenSq()
	e := d2.lenSq()
	f := d2.dot(r)

	var s, t float64
	switch {
	case a == 0 && e == 0:
		return r.lenSq()
	case a == 0:
		s = 0
		t = clamp64(f/e, 0, 1)
	case e == 0:
		t = 0
		s = clamp64(-d1.dot(r)/a, 0, 1)
	default:
		c := d1.dot(r)
		b := d1.dot(d2)
		denom := a*e - b*b
		if denom > 1e-18*a*e {
			s = clamp64((b*f-c*e)/denom, 0, 1)
		} else {
			// Parallel or collinear segments.
			s = 0
		}
		t = (b*s + f) / e
		if t < 0 {
			t = 0
			s = clamp64(-c/a, 0, 1)
		} else if t > 1 {
			t = 1
			s = clamp64((b-c)/a, 0, 1)
		}
	}

	c1 := p1.add(d1.scale(s))
	c2 := p2.add(d2.scale(t))
	return c1.sub(c2).lenSq()
}

// IntersectsCapsule reports whether c overlaps or touches other.
func (c Capsule) IntersectsCapsule(other Capsule) bool {
	if c.Empty() || other.Empty() {
		return false
	}
	distSq := segmentSegmentDistSq64(
		v3f64(c.Start), v3f64(c.End),
		v3f64(other.Start), v3f64(other.End),
	)
	rSum := float64(c.Radius) + float64(other.Radius)
	return distSq <= rSum*rSum
}

// IntersectsAABB reports whether c overlaps or touches axis-aligned box b.
func (c Capsule) IntersectsAABB(b AABB) bool {
	if c.Empty() || b.Empty() || !b.IsFinite() {
		return false
	}
	distSq := segmentAABBDistSq64(v3f64(c.Start), v3f64(c.End), v3f64(b.Min), v3f64(b.Max))
	r := float64(c.Radius)
	return distSq <= r*r
}

// segmentAABBDistSq64 returns the analytically exact minimum squared Euclidean
// distance between closed segment [a, b] and axis-aligned box [bMin, bMax].
// Because distSq(a + t*(b-a), AABB) is convex and piecewise-quadratic with
// breakpoints only where the segment crosses one of the six box slab planes,
// minimizing the closed-form quadratic on each of the at most 7 subintervals
// is exact, O(1), and allocation-free.
func segmentAABBDistSq64(a, b, bMin, bMax vec3f64) float64 {
	d := b.sub(a)
	if d.lenSq() == 0 {
		return pointAABBDistSq64(a, bMin, bMax)
	}

	// Collect breakpoints in [0, 1]: 0, 1, and any slab-plane crossings in (0, 1).
	var pts [8]float64
	pts[0] = 0
	pts[1] = 1
	n := 2

	addAxis := func(ao, ad, lo, hi float64) {
		if ad == 0 {
			return
		}
		if t := (lo - ao) / ad; t > 0 && t < 1 {
			pts[n] = t
			n++
		}
		if t := (hi - ao) / ad; t > 0 && t < 1 {
			pts[n] = t
			n++
		}
	}
	addAxis(a.x, d.x, bMin.x, bMax.x)
	addAxis(a.y, d.y, bMin.y, bMax.y)
	addAxis(a.z, d.z, bMin.z, bMax.z)

	// Insertion sort the small stack array (at most 8 elements).
	for i := 1; i < n; i++ {
		key := pts[i]
		j := i - 1
		for j >= 0 && pts[j] > key {
			pts[j+1] = pts[j]
			j--
		}
		pts[j+1] = key
	}

	best := math.Inf(1)
	for i := range n {
		if dist := pointAABBDistSq64(a.add(d.scale(pts[i])), bMin, bMax); dist < best {
			best = dist
			if best == 0 {
				return 0
			}
		}
	}

	for i := 0; i < n-1; i++ {
		t0, t1 := pts[i], pts[i+1]
		if t1 <= t0 {
			continue
		}
		tMid := 0.5 * (t0 + t1)
		if tMid == t0 || tMid == t1 {
			continue
		}

		// On (t0, t1), each axis stays strictly in one region (< lo, inside, > hi),
		// so f(t) = sum_k (c_k + s_k * t)^2 = qa*t^2 + 2*qb*t + qc.
		var qa, qb float64
		accumAxis := func(ao, ad, lo, hi float64) {
			mid := ao + tMid*ad
			if mid < lo {
				// (ao + ad*t) - lo
				c0 := ao - lo
				qa += ad * ad
				qb += c0 * ad
			} else if mid > hi {
				c0 := ao - hi
				qa += ad * ad
				qb += c0 * ad
			}
		}
		accumAxis(a.x, d.x, bMin.x, bMax.x)
		accumAxis(a.y, d.y, bMin.y, bMax.y)
		accumAxis(a.z, d.z, bMin.z, bMax.z)

		var tOpt float64
		if qa == 0 {
			// f(t) is constant on [t0, t1] (either inside the box, or parallel
			// to the axes along which the segment lies outside the box).
			tOpt = tMid
		} else {
			tOpt = clamp64(-qb/qa, t0, t1)
		}
		dist := pointAABBDistSq64(a.add(d.scale(tOpt)), bMin, bMax)
		if dist < best {
			best = dist
			if best == 0 {
				return 0
			}
		}
	}
	return best
}

func pointAABBDistSq64(p, bMin, bMax vec3f64) float64 {
	var distSq float64
	if p.x < bMin.x {
		d := bMin.x - p.x
		distSq += d * d
	} else if p.x > bMax.x {
		d := p.x - bMax.x
		distSq += d * d
	}
	if p.y < bMin.y {
		d := bMin.y - p.y
		distSq += d * d
	} else if p.y > bMax.y {
		d := p.y - bMax.y
		distSq += d * d
	}
	if p.z < bMin.z {
		d := bMin.z - p.z
		distSq += d * d
	} else if p.z > bMax.z {
		d := p.z - bMax.z
		distSq += d * d
	}
	return distSq
}

// IntersectRay tests ray r against capsule c (cylinder body and both hemisphere
// caps). On a hit, tMin is the nearest non-negative entry parameter (0 when
// r.Origin lies inside c) and tMax is the exit parameter. Works whether or not
// r.Dir is unit-length, and handles rays parallel to the capsule axis and
// degenerate capsules where Start == End or Radius == 0.
func (c Capsule) IntersectRay(r Ray) (tMin, tMax float32, hit bool) {
	if c.Empty() || !r.Origin.IsFinite() || !r.Dir.IsFinite() {
		return 0, 0, false
	}
	o := v3f64(r.Origin)
	d := v3f64(r.Dir)
	dLenSq := d.lenSq()
	if dLenSq == 0 {
		if c.ContainsPoint(r.Origin) {
			return 0, 0, true
		}
		return 0, 0, false
	}

	aPt := v3f64(c.Start)
	bPt := v3f64(c.End)
	rad := float64(c.Radius)
	radSq := rad * rad

	// Because a capsule is the convex union of the two endpoint spheres and the
	// finite cylinder between them, the intersection of the full line O + t*D
	// with the capsule is the union of its intersections with those three shapes.
	tEnter := math.Inf(1)
	tExit := math.Inf(-1)
	anyHit := false
	include := func(t0, t1 float64) {
		if t0 < tEnter {
			tEnter = t0
		}
		if t1 > tExit {
			tExit = t1
		}
		anyHit = true
	}

	// Helper: full-line intersection with sphere centered at center of radius rad.
	intersectLineSphere := func(center vec3f64) {
		oc := o.sub(center)
		tMid := -oc.dot(d) / dLenSq
		closest := oc.add(d.scale(tMid))
		h2 := radSq - closest.lenSq()
		if h2 < 0 {
			return
		}
		dt := math.Sqrt(h2 / dLenSq)
		include(tMid-dt, tMid+dt)
	}

	ab := bPt.sub(aPt)
	abLen := ab.len()
	if abLen == 0 {
		// Degenerate capsule: single sphere at Start.
		intersectLineSphere(aPt)
	} else {
		intersectLineSphere(aPt)
		intersectLineSphere(bPt)

		// Finite cylinder between planes u·(P - A) = 0 and u·(P - A) = abLen.
		u := ab.scale(1.0 / abLen)
		m := o.sub(aPt)
		du := d.dot(u)
		mu := m.dot(u)

		dPerp := d.sub(u.scale(du))
		mPerp := m.sub(u.scale(mu))
		aCyl := dPerp.lenSq()

		if aCyl <= 1e-28*dLenSq {
			// Ray is parallel to the capsule axis.
			if du != 0 {
				s0 := -mu / du
				s1 := (abLen - mu) / du
				if s0 > s1 {
					s0, s1 = s1, s0
				}
				sMid := 0.5 * (s0 + s1)
				if mPerp.add(dPerp.scale(sMid)).lenSq() <= radSq {
					include(s0, s1)
				}
			}
		} else {
			tMid := -mPerp.dot(dPerp) / aCyl
			closest := mPerp.add(dPerp.scale(tMid))
			h2 := radSq - closest.lenSq()
			if h2 >= 0 {
				dt := math.Sqrt(h2 / aCyl)
				c0 := tMid - dt
				c1 := tMid + dt
				if du == 0 {
					if mu >= 0 && mu <= abLen {
						include(c0, c1)
					}
				} else {
					s0 := -mu / du
					s1 := (abLen - mu) / du
					if s0 > s1 {
						s0, s1 = s1, s0
					}
					if s0 > c0 {
						c0 = s0
					}
					if s1 < c1 {
						c1 = s1
					}
					if c0 <= c1 {
						include(c0, c1)
					}
				}
			}
		}
	}

	if !anyHit || tExit < 0 || !isFinite64(tEnter) || !isFinite64(tExit) {
		return 0, 0, false
	}
	if tEnter < 0 {
		tEnter = 0
	}
	f0, f1 := float32(tEnter), float32(tExit)
	if !isFinite32(f0) || !isFinite32(f1) {
		return 0, 0, false
	}
	return f0, f1, true
}

// IntersectCapsule tests ray r against capsule c.
// On a hit, tMin is the nearest non-negative entry parameter (0 when r.Origin
// lies inside c) and tMax is the exit parameter.
func (r Ray) IntersectCapsule(c Capsule) (tMin, tMax float32, hit bool) {
	return c.IntersectRay(r)
}
