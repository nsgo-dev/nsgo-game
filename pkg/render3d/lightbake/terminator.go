package lightbake

import (
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

const (
	// terminatorSpan is the sine of the angle above a triangle over which the start of a ray eases from the triangle to the surface its vertex normals describe; Cycles' shadow terminator offset uses the same default. rqCommonWGSL holds copies of it and of curvedCosine.
	terminatorSpan float32 = 0.1
	// curvedCosine is the cosine of the angle between a vertex normal and the face normal above which rounding or a quantized normal explains the difference and the triangle is flat, 0.6 degrees.
	curvedCosine float32 = 0.99995
	// farReach is the length from which a shadow ray's end is a direction rather than a point.
	farReach float32 = 1e18
)

// terminator is where light and a sampled direction meet the surface at a point of a triangle.
//
// A flat triangle reflects light from the side its face normal points to. A curved one, whose vertex normals differ from its face normal, stands for a rounded surface: it reflects light from the side its interpolated normal ng points to, so light above ng and below the face counts, and light below ng does not. The face would shadow the former, so its rays start from the rounded surface instead: the point moved by lift, toward the tangent planes of the corners it lies below (Hanika 2021, "Hacking the Shadow Terminator", Ray Tracing Gems II, chapter 4). The point is on a facet inside a convex surface and lift is out of it; where the surface is concave lift is zero and the face shadows itself, as the rounded surface would.
//
// A ray only starts there when nothing stands between the point and its start, so light always comes by a path that crosses no surface: a closed box stays dark, and the back of an open sheet is lit past its edge at most.
//
// Only reflection takes light by this rule. Refraction and the back lobe of a thin subsurface still need a direction below both normals.
type terminator struct {
	ng, lift math3d.Vec3
	curved   bool
	// way caches whether the way to the lifted start is clear: 0 not known yet, 1 clear, -1 blocked.
	way int8
}

// newTerminator returns the terminator of the point pos with barycentrics (u, v) on t, ng being its interpolated normal on the side of face normal fn that rays leave from.
//
//go:noinline
func (t *bvhTriangle) newTerminator(pos, ng, fn math3d.Vec3, u, v float32) terminator {
	e := terminator{ng: ng}
	normals := [3]math3d.Vec3{t.n0, t.n1, t.n2}
	least := float32(1)
	for i, n := range normals {
		l := n.Len()
		if !(l > 1e-8) {
			return e
		}
		normals[i] = n.Scale(1 / l)
		least = min(least, normals[i].Dot(t.faceNormal))
	}
	// A fallback to the face normal means the interpolated one is of no use here.
	if least > curvedCosine || ng == fn {
		return e
	}
	e.curved = true
	side := float32(1)
	if fn.Dot(t.faceNormal) < 0 {
		side = -1
	}
	corners := [3]math3d.Vec3{t.v0, t.v0.Add(t.e1), t.v0.Add(t.e2)}
	for i, w := range [3]float32{1 - u - v, u, v} {
		n := normals[i].Scale(side)
		if below := -pos.Sub(corners[i]).Dot(n); below > 0 && w > 0 {
			e.lift = e.lift.Add(n.Scale(below * w))
		}
	}
	if !isFiniteVec3(e.lift) {
		e.lift = math3d.Vec3{}
	}
	return e
}

// terminatorAt is newTerminator at hit on tri, ng being hit's interpolated normal or the face normal where that one faces away from the ray.
func (rt *rayTracer) terminatorAt(hit *Hit, tri *bvhTriangle, ng math3d.Vec3) terminator {
	if rt.materials[hit.MatIdx].strand {
		return terminator{}
	}
	return tri.newTerminator(hit.Pos, ng, hit.FaceNormal, hit.U, hit.V)
}

// over reports whether l is outside the surface for reflection, n being the shading normal: a normal map may bend it away from ng.
func (e *terminator) over(n, fn, l math3d.Vec3) bool {
	if e.curved {
		return n.Dot(l) > 0 && e.ng.Dot(l) > 0
	}
	return l.Dot(fn) > 0
}

// facing returns the normal whose side a sampled direction l is on: fn, or ng for a reflection below the face. It lets code that tells a refraction by its side of the face treat such a direction as the reflection it is.
//
//go:noinline
func (e *terminator) facing(n, fn, l math3d.Vec3) math3d.Vec3 {
	if e.curved && l.Dot(fn) <= 0 && e.over(n, fn, l) {
		return e.ng
	}
	return fn
}

// rises reports whether a ray toward l may start from the lifted point.
func (e *terminator) rises(n, fn, l math3d.Vec3, bias float32) bool {
	if !e.curved {
		return false
	}
	side := l.Dot(fn)
	return (side <= 0 || (side < terminatorSpan && e.lift.LenSq() > bias*bias)) && e.over(n, fn, l)
}

// lifted returns the ray toward l from the lifted start of a point e.rises for, and false when the way there is blocked.
func (e *terminator) lifted(b *BVH, pos, fn, l math3d.Vec3, bias float32) (Ray, bool) {
	origin := pos.Add(fn.Scale(bias))
	if e.way == 0 {
		e.way = -1
		if h := e.lift.Len(); h > 0 && !b.Occluded(Ray{Origin: origin, Dir: e.lift.Scale(1 / h)}, 0, h) {
			e.way = 1
		}
	}
	if e.way < 0 {
		return Ray{}, false
	}
	k := math3d.Clamp(1-l.Dot(fn)/terminatorSpan, 0, 1)
	// Half the usual start, so that a ray straight down into its own face still meets it.
	return Ray{Origin: origin.Add(e.lift.Scale(k)), Dir: l, start: 0.5 * closeBias(bias)}, true
}

// aim turns lifted ray r toward the point an unlifted ray along r.Dir from pos ends at after limit, and returns the distance to it.
func aim(r *Ray, pos, fn math3d.Vec3, bias, limit float32) float32 {
	if !(limit < farReach) {
		return limit
	}
	d := pos.Add(fn.Scale(bias)).Add(r.Dir.Scale(limit)).Sub(r.Origin)
	l := d.Len()
	if !(l > bias) {
		return bias
	}
	r.Dir = d.Scale(1 / l)
	return l
}

// shadowRay returns the ray that looks for what stands between the surface point pos and a light in direction l, and how far it looks when it would look limit from the triangle. It reports whether it starts from the rounded surface, and false when that start is out of reach and the face hides the light.
//
//go:noinline
func (s *surface) shadowRay(b *BVH, pos, n, fn, l math3d.Vec3, limit float32) (r Ray, reach float32, lifted, ok bool) {
	if s.edge.rises(n, fn, l, s.bias) {
		if r, ok = s.edge.lifted(b, pos, fn, l, s.bias); ok {
			reach = aim(&r, pos, fn, s.bias, limit)
			return r, reach, true, true
		}
		if l.Dot(fn) <= 0 {
			return r, 0, false, false
		}
	}
	return Ray{Origin: offsetToward(pos, fn, l, s.bias), Dir: l, start: closeBias(s.bias)}, limit, false, true
}

// settle moves the start of r, which leaves pos in a direction sampled from s, where shadowRay starts, so that light sampling and sampled directions see the same scene. It reports false when the path ends there.
//
//go:noinline
func (s *surface) settle(b *BVH, pos, n, fn math3d.Vec3, r *Ray) bool {
	if !s.edge.rises(n, fn, r.Dir, s.bias) {
		return true
	}
	if up, ok := s.edge.lifted(b, pos, fn, r.Dir, s.bias); ok {
		*r = up
		return true
	}
	return r.Dir.Dot(fn) > 0
}

// blocked reports whether something stands between a baked point pos and a light at limit in direction l above its normal n.
//
//go:noinline
func (e *terminator) blocked(b *BVH, pos, n, fn, l math3d.Vec3, bias, limit float32) bool {
	if e.rises(n, fn, l, bias) {
		if r, ok := e.lifted(b, pos, fn, l, bias); ok {
			reach := aim(&r, pos, fn, bias, limit)
			return b.Occluded(r, r.start, reach)
		}
	}
	return b.Occluded(Ray{Origin: pos.Add(fn.Scale(bias)), Dir: l}, closeBias(bias), limit)
}

// leave returns the ray that looks for indirect light from a baked point pos in direction l, sampled around its normal n and above a flat triangle. It reports false when the face hides what l would see.
//
//go:noinline
func (e *terminator) leave(b *BVH, pos, n, fn, l math3d.Vec3, bias float32) (Ray, bool) {
	if e.rises(n, fn, l, bias) {
		if r, ok := e.lifted(b, pos, fn, l, bias); ok || l.Dot(fn) <= 0 {
			return r, ok
		}
	}
	return Ray{Origin: pos.Add(fn.Scale(bias)), Dir: l, start: closeBias(bias)}, true
}
