package physics3d

import (
	"cmp"
	"math"
	"slices"
)

// Each feature occurs once. Rebuild from public topology at Step boundaries, then reuse storage during the solver iterations.
type surfaceFeature struct {
	ids         [3]int
	size, order int
	lo, hi      vec3d
}
type surfaceContacts struct {
	start    []vec3d
	features []surfaceFeature
	edges    map[[2]int]struct{}
}

func (c *surfaceContacts) prepare(sw *SoftWorld) {
	c.features = c.features[:0]
	if len(sw.ContactTriangles) == 0 {
		c.start = c.start[:0]
		return
	}
	n := len(sw.Particles)
	if cap(c.start) < n {
		c.start = make([]vec3d, n)
	} else {
		c.start = c.start[:n]
	}
	if c.edges == nil {
		c.edges = make(map[[2]int]struct{}, len(sw.ContactTriangles)*2)
	} else {
		clear(c.edges)
	}
	add := func(size int, ids [3]int) {
		c.features = append(c.features, surfaceFeature{size: size, ids: ids, order: len(c.features)})
	}
	for i := range sw.Particles {
		add(1, [3]int{i})
	}
	for _, face := range sw.ContactTriangles {
		a, b, d := face[0], face[1], face[2]
		if min(a, b, d) < 0 || max(a, b, d) >= len(c.start) || a == b || a == d || b == d {
			continue
		}
		add(3, face)
		for i, u := range face {
			v := face[(i+1)%3]
			edge := [2]int{min(u, v), max(u, v)}
			if _, ok := c.edges[edge]; !ok {
				add(2, [3]int{edge[0], edge[1]})
				c.edges[edge] = struct{}{}
			}
		}
	}
}

func (c *surfaceContacts) solve(sw *SoftWorld, pos []vec3d, rigid []int) bool {
	changed := false
	for i := range c.features {
		f := &c.features[i]
		lo := c.start[f.ids[0]]
		hi := lo
		for _, j := range f.ids[:f.size] {
			a, b := c.start[j], pos[j]
			lo = vec3d{min(lo.x, a.x, b.x), min(lo.y, a.y, b.y), min(lo.z, a.z, b.z)}
			hi = vec3d{max(hi.x, a.x, b.x), max(hi.y, a.y, b.y), max(hi.z, a.z, b.z)}
		}
		f.lo, f.hi = lo, hi
	}
	slices.SortFunc(c.features, func(a, b surfaceFeature) int {
		if v := cmp.Compare(a.lo.x, b.lo.x); v != 0 {
			return v
		}
		return cmp.Compare(a.order, b.order)
	})
	for i, a := range c.features {
		for _, b := range c.features[i+1:] {
			if b.lo.x > a.hi.x {
				break
			}
			if a.size+b.size != 4 || b.lo.y > a.hi.y || a.lo.y > b.hi.y || b.lo.z > a.hi.z || a.lo.z > b.hi.z {
				continue
			}
			if a.size == 3 {
				changed = c.resolve(sw, pos, rigid, b, a) || changed
			} else {
				changed = c.resolve(sw, pos, rigid, a, b) || changed
			}
		}
	}
	return changed
}

func (c *surfaceContacts) resolve(sw *SoftWorld, pos []vec3d, rigid []int, a, b surfaceFeature) bool {
	for _, i := range a.ids[:a.size] {
		for _, j := range b.ids[:b.size] {
			if i == j {
				return false
			}
			p, q := &sw.Particles[i], &sw.Particles[j]
			if !canCollideMasks(p.Layer, p.Mask, q.Layer, q.Mask) {
				return false
			}
		}
	}
	var ids [4]int
	copy(ids[:], a.ids[:a.size])
	copy(ids[a.size:], b.ids[:b.size])
	var start, delta [4]vec3d
	var inv [4]float64
	for k, i := range ids {
		start[k] = c.start[i]
		delta[k] = pos[i].sub(start[k])
		if rigid[i] < 0 {
			inv[k] = sw.Particles[i].effectiveInvMass()
		}
	}
	if inv == [4]float64{} {
		return false
	}
	// At a contact the four moving points become coplanar. Each relative edge is linear in time, so their signed volume is cubic.
	u, v, w := start[1].sub(start[0]), start[2].sub(start[0]), start[3].sub(start[0])
	du, dv, dw := delta[1].sub(delta[0]), delta[2].sub(delta[0]), delta[3].sub(delta[0])
	n0, n1, n2 := u.cross(v), du.cross(v).add(u.cross(dv)), du.cross(dv)
	roots, count := surfaceRoots(n0.dot(w), n1.dot(w)+n0.dot(dw), n2.dot(w)+n1.dot(dw), n2.dot(dw))
	for _, t := range roots[:count] {
		var p [4]vec3d
		for k := range p {
			p[k] = start[k].add(delta[k].scale(t))
		}
		normal, weights, ok := surfaceWeights(p, a.size == 1)
		if !ok {
			continue
		}
		speed, mass := 0., 0.
		for k, s := range weights {
			speed += float64(s * normal.dot(delta[k]))
			mass += float64(inv[k] * s * s)
		}
		if mass == 0 || speed == 0 {
			continue
		}
		// Stop closing motion at the entry plane and leave the two tangent components unchanged.
		// Leave a scale-relative gap so rounding positions to float32 cannot put the next substep on the opposite side.
		margin := min(t*math.Abs(speed), 1e-4*p[2].sub(p[1]).len())
		correction := normal.scale(-(float64((1-t)*speed) + math.Copysign(margin, speed)) / mass)
		for k, i := range ids {
			pos[i] = pos[i].add(correction.scale(inv[k] * weights[k]))
		}
		return true
	}
	return false
}

// Split at stationary points before bracketing roots. Endpoints alone miss paths that cross twice and finish on the same side.
func surfaceRoots(a, b, c, d float64) ([3]float64, int) {
	var roots [3]float64
	var cuts [4]float64
	n := 1
	add := func(t float64) {
		if t > 0 && t < 1 {
			cuts[n] = t
			n++
		}
	}
	if d == 0 {
		if c != 0 {
			add(-b / (2 * c))
		}
	} else if disc := float64(c*c) - float64(3*d*b); disc > 0 {
		q := -c - math.Copysign(math.Sqrt(disc), c)
		add(q / (3 * d))
		add(b / q)
		if n == 3 && cuts[1] > cuts[2] {
			cuts[1], cuts[2] = cuts[2], cuts[1]
		}
	}
	cuts[n] = 1
	eval := func(t float64) float64 { return float64((float64((float64(d*t)+c)*t)+b)*t) + a }
	count := 0
	for i := range n {
		lo, hi := cuts[i], cuts[i+1]
		f, g := eval(lo), eval(hi)
		if hi == 1 && g == 0 && f != 0 {
			roots[count] = hi
			count++
			continue
		}
		if f == 0 || g == 0 || (f < 0) == (g < 0) {
			continue
		}
		for range 40 {
			mid := (lo + hi) / 2
			if (eval(mid) < 0) == (f < 0) {
				lo = mid
			} else {
				hi = mid
			}
		}
		roots[count] = lo
		count++
	}
	return roots, count
}

// The weights describe the difference between two material points at impact.
func surfaceWeights(p [4]vec3d, vertex bool) (vec3d, [4]float64, bool) {
	u, v, w := p[1].sub(p[0]), p[3].sub(p[2]), p[2].sub(p[0])
	if vertex {
		u, v, w = p[2].sub(p[1]), p[3].sub(p[1]), p[0].sub(p[1])
	}
	normal := u.cross(v)
	den := normal.lenSq()
	if den <= 1e-20*u.lenSq()*v.lenSq() {
		return vec3d{}, [4]float64{}, false
	}
	s := w.cross(v).dot(normal) / den
	t := w.cross(u).dot(normal) / den
	const eps = 1e-8
	if vertex {
		t = -t
		return normal.scale(1 / math.Sqrt(den)), [4]float64{1, s + t - 1, -s, -t}, s >= -eps && t >= -eps && s+t <= 1+eps
	}
	return normal.scale(1 / math.Sqrt(den)), [4]float64{1 - s, s, t - 1, -t}, s >= -eps && s <= 1+eps && t >= -eps && t <= 1+eps
}
