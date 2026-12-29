package math3d

import "math"

// AABB is an axis-aligned bounding box defined by its minimum and maximum corners.
// An AABB is empty when Min.X > Max.X, Min.Y > Max.Y, or Min.Z > Max.Z.
// Use AABBEmpty to construct an identity box for incremental expansion.
type AABB struct {
	Min, Max Vec3
}

// AABBEmpty returns an empty AABB with Min at +Inf and Max at -Inf, ready to
// accumulate points with ExpandPoint or boxes with Union.
func AABBEmpty() AABB {
	posInf := float32(math.Inf(1))
	negInf := float32(math.Inf(-1))
	return AABB{
		Min: Vec3{posInf, posInf, posInf},
		Max: Vec3{negInf, negInf, negInf},
	}
}

// Empty reports whether b represents an empty volume (any Min component exceeds Max).
func (b AABB) Empty() bool {
	return b.Min.X > b.Max.X || b.Min.Y > b.Max.Y || b.Min.Z > b.Max.Z
}

// Center returns the center point of b, or Vec3Zero if b is empty.
func (b AABB) Center() Vec3 {
	if b.Empty() {
		return Vec3{}
	}
	return b.Min.Add(b.Max).Scale(0.5)
}

// Size returns the full width, height, and depth of b (Max - Min), or Vec3Zero if b is empty.
func (b AABB) Size() Vec3 {
	if b.Empty() {
		return Vec3{}
	}
	return b.Max.Sub(b.Min)
}

// HalfExtents returns half the size of b along each axis, or Vec3Zero if b is empty.
func (b AABB) HalfExtents() Vec3 {
	if b.Empty() {
		return Vec3{}
	}
	return b.Max.Sub(b.Min).Scale(0.5)
}

// ExpandPoint returns the smallest AABB containing both b and point p.
func (b AABB) ExpandPoint(p Vec3) AABB {
	if b.Empty() {
		return AABB{Min: p, Max: p}
	}
	return AABB{
		Min: b.Min.Min(p),
		Max: b.Max.Max(p),
	}
}

// Union returns the smallest AABB containing both b and other.
func (b AABB) Union(other AABB) AABB {
	if b.Empty() {
		return other
	}
	if other.Empty() {
		return b
	}
	return AABB{
		Min: b.Min.Min(other.Min),
		Max: b.Max.Max(other.Max),
	}
}

// Contains reports whether p lies inside or on the boundary of b.
func (b AABB) Contains(p Vec3) bool {
	if b.Empty() {
		return false
	}
	return p.X >= b.Min.X && p.X <= b.Max.X &&
		p.Y >= b.Min.Y && p.Y <= b.Max.Y &&
		p.Z >= b.Min.Z && p.Z <= b.Max.Z
}

// Intersects reports whether b overlaps or touches other.
func (b AABB) Intersects(other AABB) bool {
	if b.Empty() || other.Empty() {
		return false
	}
	return b.Min.X <= other.Max.X && b.Max.X >= other.Min.X &&
		b.Min.Y <= other.Max.Y && b.Max.Y >= other.Min.Y &&
		b.Min.Z <= other.Max.Z && b.Max.Z >= other.Min.Z
}

// Intersect returns the overlapping AABB of b and other, or AABBEmpty if they
// do not overlap or either is empty.
func (b AABB) Intersect(other AABB) AABB {
	if b.Empty() || other.Empty() {
		return AABBEmpty()
	}
	out := AABB{
		Min: b.Min.Max(other.Min),
		Max: b.Max.Min(other.Max),
	}
	if out.Empty() {
		return AABBEmpty()
	}
	return out
}

// ClampPoint restricts p to the closed box b. If b is empty, p is returned unchanged.
func (b AABB) ClampPoint(p Vec3) Vec3 {
	if b.Empty() {
		return p
	}
	return p.Clamp(b.Min, b.Max)
}

// ClosestPoint returns the point in or on b closest to p (equivalent to ClampPoint).
func (b AABB) ClosestPoint(p Vec3) Vec3 {
	return b.ClampPoint(p)
}

// BoundingSphere returns the smallest sphere centered at b.Center() enclosing b.
// If b is empty, a sphere with Radius -1 is returned.
func (b AABB) BoundingSphere() Sphere {
	if b.Empty() {
		return Sphere{Radius: -1}
	}
	return Sphere{
		Center: b.Center(),
		Radius: b.HalfExtents().Len(),
	}
}

// Transform returns the tight axis-aligned bounding box enclosing b after
// transforming by m. For affine matrices this uses Arvo's exact O(1) method;
// for projective matrices all 8 corners are transformed.
func (b AABB) Transform(m Mat4) AABB {
	if b.Empty() {
		return AABBEmpty()
	}
	if m[3] == 0 && m[7] == 0 && m[11] == 0 && m[15] == 1 {
		minX, minY, minZ := b.Min.X, b.Min.Y, b.Min.Z
		maxX, maxY, maxZ := b.Max.X, b.Max.Y, b.Max.Z

		ax0, bx0 := m[0]*minX, m[0]*maxX
		ay0, by0 := m[4]*minY, m[4]*maxY
		az0, bz0 := m[8]*minZ, m[8]*maxZ
		loX := m[12] + min(ax0, bx0) + min(ay0, by0) + min(az0, bz0)
		hiX := m[12] + max(ax0, bx0) + max(ay0, by0) + max(az0, bz0)

		ax1, bx1 := m[1]*minX, m[1]*maxX
		ay1, by1 := m[5]*minY, m[5]*maxY
		az1, bz1 := m[9]*minZ, m[9]*maxZ
		loY := m[13] + min(ax1, bx1) + min(ay1, by1) + min(az1, bz1)
		hiY := m[13] + max(ax1, bx1) + max(ay1, by1) + max(az1, bz1)

		ax2, bx2 := m[2]*minX, m[2]*maxX
		ay2, by2 := m[6]*minY, m[6]*maxY
		az2, bz2 := m[10]*minZ, m[10]*maxZ
		loZ := m[14] + min(ax2, bx2) + min(ay2, by2) + min(az2, bz2)
		hiZ := m[14] + max(ax2, bx2) + max(ay2, by2) + max(az2, bz2)

		return AABB{
			Min: Vec3{loX, loY, loZ},
			Max: Vec3{hiX, hiY, hiZ},
		}
	}

	out := AABBEmpty()
	xs := [2]float32{b.Min.X, b.Max.X}
	ys := [2]float32{b.Min.Y, b.Max.Y}
	zs := [2]float32{b.Min.Z, b.Max.Z}
	for _, x := range xs {
		for _, y := range ys {
			for _, z := range zs {
				out = out.ExpandPoint(m.TransformPoint(Vec3{x, y, z}))
			}
		}
	}
	return out
}

// Sphere is a 3D bounding sphere defined by Center and Radius.
type Sphere struct {
	Center Vec3
	Radius float32
}

// Contains reports whether p lies inside or on the surface of s.
func (s Sphere) Contains(p Vec3) bool {
	if s.Radius < 0 {
		return false
	}
	return s.Center.DistSq(p) <= s.Radius*s.Radius
}

// IntersectsSphere reports whether s overlaps or touches other.
func (s Sphere) IntersectsSphere(other Sphere) bool {
	if s.Radius < 0 || other.Radius < 0 {
		return false
	}
	r := s.Radius + other.Radius
	return s.Center.DistSq(other.Center) <= r*r
}

// IntersectsAABB reports whether s overlaps or touches b.
func (s Sphere) IntersectsAABB(b AABB) bool {
	if s.Radius < 0 || b.Empty() {
		return false
	}
	closest := s.Center.Clamp(b.Min, b.Max)
	return s.Center.DistSq(closest) <= s.Radius*s.Radius
}

// ExpandPoint returns the smallest sphere containing both s and point p.
// If s has negative radius (empty), a zero-radius sphere at p is returned.
func (s Sphere) ExpandPoint(p Vec3) Sphere {
	if s.Radius < 0 {
		return Sphere{Center: p, Radius: 0}
	}
	diff := p.Sub(s.Center)
	distSq := diff.LenSq()
	if distSq <= s.Radius*s.Radius {
		return s
	}
	dist := sqrtf(distSq)
	newRadius := (s.Radius + dist) * 0.5
	k := (newRadius - s.Radius) / dist
	return Sphere{
		Center: s.Center.Add(diff.Scale(k)),
		Radius: newRadius,
	}
}

// Union returns the smallest sphere enclosing both s and other.
// If either sphere has negative radius (empty), the other is returned.
func (s Sphere) Union(other Sphere) Sphere {
	if s.Radius < 0 {
		return other
	}
	if other.Radius < 0 {
		return s
	}
	diff := other.Center.Sub(s.Center)
	dist := diff.Len()
	if dist+other.Radius <= s.Radius {
		return s
	}
	if dist+s.Radius <= other.Radius {
		return other
	}
	newRadius := (dist + s.Radius + other.Radius) * 0.5
	k := (newRadius - s.Radius) / dist
	return Sphere{
		Center: s.Center.Add(diff.Scale(k)),
		Radius: newRadius,
	}
}

// Transform returns a bounding sphere enclosing s transformed by m.
// The radius is scaled by the maximum column length of m's upper-left 3x3.
// If s has negative radius, s is returned unchanged.
func (s Sphere) Transform(m Mat4) Sphere {
	if s.Radius < 0 {
		return s
	}
	sx := Vec3{m[0], m[1], m[2]}.LenSq()
	sy := Vec3{m[4], m[5], m[6]}.LenSq()
	sz := Vec3{m[8], m[9], m[10]}.LenSq()
	maxScale := sqrtf(max(sx, max(sy, sz)))
	return Sphere{
		Center: m.TransformPoint(s.Center),
		Radius: s.Radius * maxScale,
	}
}

// Plane is an infinite plane satisfying Normal · p + D = 0.
// When Normal is unit-length, SignedDist returns the signed Euclidean distance
// from the plane (positive on the side Normal points toward).
type Plane struct {
	Normal Vec3
	D      float32
}

// PlaneFromPointNormal builds a normalized plane passing through point with
// the given outward normal.
func PlaneFromPointNormal(point, normal Vec3) Plane {
	n := normal.Norm()
	return Plane{Normal: n, D: -n.Dot(point)}
}

// PlaneFromCoplanarPoints builds a normalized plane passing through points a,
// b, and c with outward normal in the right-handed CCW direction (b - a) × (c - a).
// If the points are collinear, the zero Plane is returned.
func PlaneFromCoplanarPoints(a, b, c Vec3) Plane {
	return PlaneFromPointNormal(a, b.Sub(a).Cross(c.Sub(a)))
}

// SignedDist returns Normal · point + D (signed Euclidean distance when Normal is normalized).
func (p Plane) SignedDist(point Vec3) float32 {
	return p.Normal.Dot(point) + p.D
}

// ProjectPoint returns the orthogonal projection of point onto plane p.
// If p.Normal has zero length, point is returned unchanged.
func (p Plane) ProjectPoint(point Vec3) Vec3 {
	lenSq := p.Normal.LenSq()
	if lenSq == 0 {
		return point
	}
	t := (p.Normal.Dot(point) + p.D) / lenSq
	return point.Sub(p.Normal.Scale(t))
}

// IntersectLine tests finite segment line against plane p, returning the
// intersection point and true if they intersect. If line is coplanar with p,
// line.Start and true are returned.
func (p Plane) IntersectLine(line Line3) (Vec3, bool) {
	nLen := p.Normal.Len()
	if nLen == 0 {
		return Vec3{}, false
	}
	dir := line.Delta()
	denom := p.Normal.Dot(dir)
	if absf(denom) <= 1e-7*nLen*dir.Len() || denom == 0 {
		if absf(p.SignedDist(line.Start)) <= 1e-6*nLen {
			return line.Start, true
		}
		return Vec3{}, false
	}
	t := -(p.Normal.Dot(line.Start) + p.D) / denom
	if t < 0 || t > 1 {
		return Vec3{}, false
	}
	return line.At(t), true
}

// Transform transforms plane p by affine matrix m and returns the normalized
// transformed plane. Returns the zero Plane if m's upper-left 3x3 is singular,
// or p unchanged if p.Normal has zero length.
func (p Plane) Transform(m Mat4) Plane {
	if p.Normal.LenSq() == 0 {
		return p
	}
	nm, ok := NormalMatrix(m)
	if !ok {
		return Plane{}
	}
	newNormal := nm.MulVec3(p.Normal)
	newPoint := m.TransformPoint(p.ProjectPoint(Vec3Zero()))
	return PlaneFromPointNormal(newPoint, newNormal)
}

// Normalized returns an equivalent plane with a unit-length Normal.
// If Normal has zero length, p is returned unchanged.
func (p Plane) Normalized() Plane {
	l := p.Normal.Len()
	if l == 0 {
		return p
	}
	inv := 1 / l
	return Plane{
		Normal: p.Normal.Scale(inv),
		D:      p.D * inv,
	}
}

// Ray is a half-line P(t) = Origin + t * Dir for t >= 0.
type Ray struct {
	Origin, Dir Vec3
}

// At returns the point along the ray at parameter t: Origin + t * Dir.
func (r Ray) At(t float32) Vec3 {
	return r.Origin.Add(r.Dir.Scale(t))
}

// ClosestPointToPoint returns the point on ray r (t >= 0) closest to p.
func (r Ray) ClosestPointToPoint(p Vec3) Vec3 {
	lenSq := r.Dir.LenSq()
	if lenSq == 0 {
		return r.Origin
	}
	t := p.Sub(r.Origin).Dot(r.Dir) / lenSq
	if t < 0 {
		return r.Origin
	}
	return r.At(t)
}

// Transform transforms r.Origin as a point and r.Dir as a direction (without
// normalizing), preserving the ray parameter t under affine transforms so that
// r.Transform(m).At(t) == m.TransformPoint(r.At(t)).
func (r Ray) Transform(m Mat4) Ray {
	return Ray{
		Origin: m.TransformPoint(r.Origin),
		Dir:    m.TransformDir(r.Dir),
	}
}

// DistanceSqToSegment returns the squared Euclidean distance between ray r
// (t >= 0) and closed line segment [v0, v1], together with the closest point on
// the ray and the closest point on the segment. Works whether or not r.Dir is
// unit-length.
func (r Ray) DistanceSqToSegment(v0, v1 Vec3) (distSq float32, pointOnRay, pointOnSegment Vec3) {
	dx, dy, dz := float64(r.Dir.X), float64(r.Dir.Y), float64(r.Dir.Z)
	dLen := math.Sqrt(dx*dx + dy*dy + dz*dz)
	if dLen == 0 {
		pSeg := (Line3{Start: v0, End: v1}).ClosestPointToPoint(r.Origin, true)
		return r.Origin.DistSq(pSeg), r.Origin, pSeg
	}
	dx /= dLen
	dy /= dLen
	dz /= dLen

	cx := 0.5 * (float64(v0.X) + float64(v1.X))
	cy := 0.5 * (float64(v0.Y) + float64(v1.Y))
	cz := 0.5 * (float64(v0.Z) + float64(v1.Z))

	sx := float64(v1.X) - float64(v0.X)
	sy := float64(v1.Y) - float64(v0.Y)
	sz := float64(v1.Z) - float64(v0.Z)
	segLen := math.Sqrt(sx*sx + sy*sy + sz*sz)
	if segLen == 0 {
		pRay := r.ClosestPointToPoint(v0)
		return pRay.DistSq(v0), pRay, v0
	}
	segExtent := 0.5 * segLen
	sx /= segLen
	sy /= segLen
	sz /= segLen

	diffX := float64(r.Origin.X) - cx
	diffY := float64(r.Origin.Y) - cy
	diffZ := float64(r.Origin.Z) - cz

	a01 := -(dx*sx + dy*sy + dz*sz)
	b0 := diffX*dx + diffY*dy + diffZ*dz
	b1 := -(diffX*sx + diffY*sy + diffZ*sz)
	det := math.Abs(1 - a01*a01)

	var s0, s1 float64
	if det > 1e-12 {
		s0 = a01*b1 - b0
		s1 = a01*b0 - b1
		extDet := segExtent * det

		if s0 >= 0 {
			if s1 >= -extDet {
				if s1 <= extDet {
					// Region 0: interior of ray and segment.
					invDet := 1 / det
					s0 *= invDet
					s1 *= invDet
				} else {
					// Region 1: segment endpoint +segExtent.
					s1 = segExtent
					s0 = max(0, -(a01*s1 + b0))
				}
			} else {
				// Region 5: segment endpoint -segExtent.
				s1 = -segExtent
				s0 = max(0, -(a01*s1 + b0))
			}
		} else {
			if s1 <= -extDet {
				// Region 4: corner s0 = 0, s1 = -segExtent.
				tmpS0 := -(-a01*segExtent + b0)
				if tmpS0 > 0 {
					s0 = tmpS0
					s1 = -segExtent
				} else {
					s0 = 0
					s1 = clamp64(-b1, -segExtent, segExtent)
				}
			} else if s1 <= extDet {
				// Region 3: ray origin s0 = 0.
				s0 = 0
				s1 = clamp64(-b1, -segExtent, segExtent)
			} else {
				// Region 2: corner s0 = 0, s1 = +segExtent.
				tmpS0 := -(a01*segExtent + b0)
				if tmpS0 > 0 {
					s0 = tmpS0
					s1 = segExtent
				} else {
					s0 = 0
					s1 = clamp64(-b1, -segExtent, segExtent)
				}
			}
		}
	} else {
		// Ray and segment are parallel.
		if a01 > 0 {
			s1 = -segExtent
		} else {
			s1 = segExtent
		}
		s0 = max(0, -(a01*s1 + b0))
	}

	rx := float64(r.Origin.X) + s0*dx
	ry := float64(r.Origin.Y) + s0*dy
	rz := float64(r.Origin.Z) + s0*dz

	px := cx + s1*sx
	py := cy + s1*sy
	pz := cz + s1*sz

	ex, ey, ez := rx-px, ry-py, rz-pz
	return float32(ex*ex + ey*ey + ez*ez),
		Vec3{float32(rx), float32(ry), float32(rz)},
		Vec3{float32(px), float32(py), float32(pz)}
}

func clamp64(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// IntersectAABB tests r against b using the slab method.
// On a hit, tMin is the nearest non-negative entry parameter (0 when r.Origin
// lies inside b) and tMax is the exit parameter.
func (r Ray) IntersectAABB(b AABB) (tMin, tMax float32, hit bool) {
	if b.Empty() {
		return 0, 0, false
	}
	if r.Dir == (Vec3{}) {
		if b.Contains(r.Origin) {
			return 0, 0, true
		}
		return 0, 0, false
	}

	t0 := float32(0)
	t1 := float32(math.Inf(1))

	if !slabAxis(r.Origin.X, r.Dir.X, b.Min.X, b.Max.X, &t0, &t1) {
		return 0, 0, false
	}
	if !slabAxis(r.Origin.Y, r.Dir.Y, b.Min.Y, b.Max.Y, &t0, &t1) {
		return 0, 0, false
	}
	if !slabAxis(r.Origin.Z, r.Dir.Z, b.Min.Z, b.Max.Z, &t0, &t1) {
		return 0, 0, false
	}
	return t0, t1, true
}

func slabAxis(origin, dir, bMin, bMax float32, t0, t1 *float32) bool {
	if dir == 0 {
		return origin >= bMin && origin <= bMax
	}
	invD := 1 / dir
	near := (bMin - origin) * invD
	far := (bMax - origin) * invD
	if near > far {
		near, far = far, near
	}
	if near > *t0 {
		*t0 = near
	}
	if far < *t1 {
		*t1 = far
	}
	return *t0 <= *t1
}

// IntersectSphere tests r against sphere s, returning the smallest non-negative
// parameter t where r.At(t) touches the surface of s.
// Works whether or not r.Dir is unit-length.
func (r Ray) IntersectSphere(s Sphere) (t float32, hit bool) {
	if s.Radius < 0 {
		return 0, false
	}
	a := r.Dir.LenSq()
	if a == 0 {
		return 0, false
	}
	oc := r.Origin.Sub(s.Center)
	halfB := oc.Dot(r.Dir)
	c := oc.LenSq() - s.Radius*s.Radius
	disc := halfB*halfB - a*c
	if disc < 0 {
		return 0, false
	}
	sqrtDisc := sqrtf(disc)
	t0 := (-halfB - sqrtDisc) / a
	if t0 >= 0 {
		return t0, true
	}
	t1 := (-halfB + sqrtDisc) / a
	if t1 >= 0 {
		return t1, true
	}
	return 0, false
}

// IntersectPlane tests r against plane p, returning the parameter t >= 0 of the
// intersection point, or false if the ray is parallel to or points away from p.
func (r Ray) IntersectPlane(p Plane) (t float32, hit bool) {
	denom := p.Normal.Dot(r.Dir)
	// Parallel when the angle is negligible, measured relative to the vector lengths, so a short ray direction or a tiny normal still hits (#546).
	if denom == 0 || float64(denom)*float64(denom) <= 1e-14*float64(p.Normal.LenSq())*float64(r.Dir.LenSq()) {
		return 0, false
	}
	t = -(p.Normal.Dot(r.Origin) + p.D) / denom
	if t < 0 {
		return 0, false
	}
	return t, true
}

// IntersectTriangle tests r against triangle (v0, v1, v2) using the
// Möller-Trumbore algorithm (double-sided).
// On a hit, t >= 0 is the ray parameter and (u, v) are barycentric coordinates
// such that r.At(t) == v0*(1-u-v) + v1*u + v2*v.
func (r Ray) IntersectTriangle(v0, v1, v2 Vec3) (t, u, v float32, hit bool) {
	e1 := v1.Sub(v0)
	e2 := v2.Sub(v0)
	h := r.Dir.Cross(e2)
	det := e1.Dot(h)
	// The parallel test is relative to |e1| |e2| |dir|: an absolute cutoff missed small triangles and rays with short directions (#546).
	if det == 0 || float64(det)*float64(det) <= 1e-14*float64(e1.LenSq())*float64(e2.LenSq())*float64(r.Dir.LenSq()) {
		return 0, 0, 0, false
	}
	invDet := 1 / det
	s := r.Origin.Sub(v0)
	u = invDet * s.Dot(h)
	if u < 0 || u > 1 {
		return 0, 0, 0, false
	}
	q := s.Cross(e1)
	v = invDet * r.Dir.Dot(q)
	if v < 0 || u+v > 1 {
		return 0, 0, 0, false
	}
	t = invDet * e2.Dot(q)
	if t < 0 {
		return 0, 0, 0, false
	}
	return t, u, v, true
}

// Frustum plane indices.
const (
	FrustumLeft = iota
	FrustumRight
	FrustumBottom
	FrustumTop
	FrustumNear
	FrustumFar
)

// Frustum is a 6-plane view volume with normalized inward-pointing normals.
// A point lies inside the frustum when SignedDist >= 0 for all six planes.
type Frustum struct {
	Planes [6]Plane
}

// FrustumFromMat4 extracts the six normalized inward-pointing frustum planes
// from a view-projection matrix vp using the Gribb-Hartmann method, assuming
// WebGPU/Metal [0, 1] NDC depth (Perspective / PerspectiveZO / Ortho / OrthoZO).
//
// This is equivalent to FrustumFromMat4ZO. Use FrustumFromMat4NO for OpenGL
// [-1, 1] depth projections.
func FrustumFromMat4(vp Mat4) Frustum {
	return FrustumFromMat4ZO(vp)
}

// FrustumFromMat4ZO extracts frustum planes from a view-projection matrix using
// zero-to-one [0, 1] NDC depth.
func FrustumFromMat4ZO(vp Mat4) Frustum {
	r0 := vp.Row(0)
	r1 := vp.Row(1)
	r2 := vp.Row(2)
	r3 := vp.Row(3)
	return Frustum{
		Planes: [6]Plane{
			FrustumLeft:   planeFromVec4(r3.Add(r0)).Normalized(),
			FrustumRight:  planeFromVec4(r3.Sub(r0)).Normalized(),
			FrustumBottom: planeFromVec4(r3.Add(r1)).Normalized(),
			FrustumTop:    planeFromVec4(r3.Sub(r1)).Normalized(),
			FrustumNear:   planeFromVec4(r2).Normalized(),
			FrustumFar:    planeFromVec4(r3.Sub(r2)).Normalized(),
		},
	}
}

// FrustumFromMat4NO extracts frustum planes from a view-projection matrix using
// negative-one-to-one [-1, 1] NDC depth (PerspectiveNO / OrthoNO).
func FrustumFromMat4NO(vp Mat4) Frustum {
	r0 := vp.Row(0)
	r1 := vp.Row(1)
	r2 := vp.Row(2)
	r3 := vp.Row(3)
	return Frustum{
		Planes: [6]Plane{
			FrustumLeft:   planeFromVec4(r3.Add(r0)).Normalized(),
			FrustumRight:  planeFromVec4(r3.Sub(r0)).Normalized(),
			FrustumBottom: planeFromVec4(r3.Add(r1)).Normalized(),
			FrustumTop:    planeFromVec4(r3.Sub(r1)).Normalized(),
			FrustumNear:   planeFromVec4(r3.Add(r2)).Normalized(),
			FrustumFar:    planeFromVec4(r3.Sub(r2)).Normalized(),
		},
	}
}

func planeFromVec4(v Vec4) Plane {
	return Plane{Normal: Vec3{v.X, v.Y, v.Z}, D: v.W}
}

// ContainsPoint reports whether p lies inside or on the boundary of f.
func (f Frustum) ContainsPoint(p Vec3) bool {
	for i := range 6 {
		plane := &f.Planes[i]
		if plane.Normal.X*p.X+plane.Normal.Y*p.Y+plane.Normal.Z*p.Z+plane.D < -plane.tolerance() {
			return false
		}
	}
	return true
}

// tolerance is the rounding slack allowed outside plane, relative to its distance from the origin, so a point exactly on a far plane 1000 units away is not culled by float32 error in the extracted plane (#546).
func (p Plane) tolerance() float32 {
	return 1e-5 * (1 + math.Float32frombits(math.Float32bits(p.D)&0x7fffffff))
}

// IntersectsSphere reports whether sphere s lies inside or intersects f.
func (f Frustum) IntersectsSphere(s Sphere) bool {
	if s.Radius < 0 {
		return false
	}
	for i := range 6 {
		plane := &f.Planes[i]
		if plane.Normal.X*s.Center.X+plane.Normal.Y*s.Center.Y+plane.Normal.Z*s.Center.Z+plane.D < -s.Radius-plane.tolerance() {
			return false
		}
	}
	return true
}

// IntersectsAABB reports whether box b lies inside or intersects f using the
// positive-vertex (p-vertex) test against each frustum plane.
func (f Frustum) IntersectsAABB(b AABB) bool {
	if b.Empty() {
		return false
	}
	for i := range 6 {
		plane := &f.Planes[i]
		px := b.Min.X
		if plane.Normal.X >= 0 {
			px = b.Max.X
		}
		py := b.Min.Y
		if plane.Normal.Y >= 0 {
			py = b.Max.Y
		}
		pz := b.Min.Z
		if plane.Normal.Z >= 0 {
			pz = b.Max.Z
		}
		if plane.Normal.X*px+plane.Normal.Y*py+plane.Normal.Z*pz+plane.D < -plane.tolerance() {
			return false
		}
	}
	return true
}

// IsFinite reports whether every component of v is neither NaN nor an infinity.
func (v Vec3) IsFinite() bool {
	return math.Float32bits(v.X)&0x7f800000 != 0x7f800000 &&
		math.Float32bits(v.Y)&0x7f800000 != 0x7f800000 &&
		math.Float32bits(v.Z)&0x7f800000 != 0x7f800000
}

// IsFinite reports whether both corners are finite. A NaN bound is not empty
// (its comparisons are false) and would otherwise poison spatial indexes.
func (a AABB) IsFinite() bool {
	return a.Min.IsFinite() && a.Max.IsFinite()
}
