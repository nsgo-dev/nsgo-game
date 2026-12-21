package math3d

import "math"

// OBB is an oriented bounding box defined by its Center, non-negative HalfSize
// along its local axes, and Rotation quaternion orienting local space into
// world space.
//
// An OBB is empty when any HalfSize component is negative or non-finite, or
// when Center is non-finite. A zero or non-finite Rotation is sanitized to
// QuatIdentity.
type OBB struct {
	Center   Vec3
	HalfSize Vec3
	Rotation Quat
}

type vec3f64 struct {
	x, y, z float64
}

func v3f64(v Vec3) vec3f64 {
	return vec3f64{float64(v.X), float64(v.Y), float64(v.Z)}
}

func (v vec3f64) vec3() Vec3 {
	return Vec3{float32(v.x), float32(v.y), float32(v.z)}
}

func (v vec3f64) add(b vec3f64) vec3f64 {
	return vec3f64{v.x + b.x, v.y + b.y, v.z + b.z}
}

func (v vec3f64) sub(b vec3f64) vec3f64 {
	return vec3f64{v.x - b.x, v.y - b.y, v.z - b.z}
}

func (v vec3f64) scale(s float64) vec3f64 {
	return vec3f64{v.x * s, v.y * s, v.z * s}
}

func (v vec3f64) dot(b vec3f64) float64 {
	return v.x*b.x + v.y*b.y + v.z*b.z
}

func (v vec3f64) cross(b vec3f64) vec3f64 {
	return vec3f64{
		v.y*b.z - v.z*b.y,
		v.z*b.x - v.x*b.z,
		v.x*b.y - v.y*b.x,
	}
}

func (v vec3f64) lenSq() float64 {
	return v.x*v.x + v.y*v.y + v.z*v.z
}

func (v vec3f64) len() float64 {
	return math.Sqrt(v.lenSq())
}

func isFinite32(v float32) bool {
	f := float64(v)
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

func isFinite64(f float64) bool {
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

func quatIsFinite(q Quat) bool {
	return isFinite32(q.X) && isFinite32(q.Y) && isFinite32(q.Z) && isFinite32(q.W)
}

func mat4IsFinite(m Mat4) bool {
	for _, v := range m {
		if !isFinite32(v) {
			return false
		}
	}
	return true
}

func emptyOBB() OBB {
	return OBB{
		HalfSize: Vec3{-1, -1, -1},
		Rotation: QuatIdentity(),
	}
}

// Empty reports whether b represents an empty or invalid volume (any HalfSize
// component is negative, or Center/HalfSize contains a non-finite value).
func (b OBB) Empty() bool {
	return !b.Center.IsFinite() || !b.HalfSize.IsFinite() ||
		b.HalfSize.X < 0 || b.HalfSize.Y < 0 || b.HalfSize.Z < 0
}

// obbAxes64 returns the three orthonormal right-handed world-space axes of b
// in float64, sanitizing zero or non-finite rotations to the identity basis.
func (b OBB) obbAxes64() [3]vec3f64 {
	if !quatIsFinite(b.Rotation) {
		return [3]vec3f64{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}}
	}
	m := b.Rotation.mat3f64()
	return [3]vec3f64{
		{m[0], m[1], m[2]},
		{m[3], m[4], m[5]},
		{m[6], m[7], m[8]},
	}
}

func aabbCenterHalf64(aabb AABB) (center, half vec3f64) {
	mn, mx := v3f64(aabb.Min), v3f64(aabb.Max)
	center = vec3f64{0.5 * (mn.x + mx.x), 0.5 * (mn.y + mx.y), 0.5 * (mn.z + mx.z)}
	half = vec3f64{0.5 * (mx.x - mn.x), 0.5 * (mx.y - mn.y), 0.5 * (mx.z - mn.z)}
	return center, half
}

// OBBFromAABB constructs an OBB enclosing aabb transformed by m.
//
// For rigid transforms and TRS matrices (including non-uniform scale and
// negative/reflection scale), the resulting OBB is exact. For matrices with
// shear or perspective terms, the OBB orthonormalizes the transformed frame
// and conservatively bounds all eight transformed corners. Returns an empty
// OBB if aabb is empty/non-finite or m contains non-finite entries.
func OBBFromAABB(aabb AABB, m Mat4) OBB {
	if aabb.Empty() || !aabb.IsFinite() || !mat4IsFinite(m) {
		return emptyOBB()
	}
	center, half := aabbCenterHalf64(aabb)
	local := OBB{
		Center:   center.vec3(),
		HalfSize: half.vec3(),
		Rotation: QuatIdentity(),
	}
	return local.Transform(m)
}

// Corners returns the eight world-space corners of b. If b is empty, a zero
// array is returned.
func (b OBB) Corners() [8]Vec3 {
	var out [8]Vec3
	if b.Empty() {
		return out
	}
	c := v3f64(b.Center)
	axes := b.obbAxes64()
	ex := axes[0].scale(float64(b.HalfSize.X))
	ey := axes[1].scale(float64(b.HalfSize.Y))
	ez := axes[2].scale(float64(b.HalfSize.Z))

	idx := 0
	for _, sx := range [2]float64{-1, 1} {
		px := c.add(ex.scale(sx))
		for _, sy := range [2]float64{-1, 1} {
			pxy := px.add(ey.scale(sy))
			for _, sz := range [2]float64{-1, 1} {
				out[idx] = pxy.add(ez.scale(sz)).vec3()
				idx++
			}
		}
	}
	return out
}

// AABB returns the tight world-space axis-aligned bounding box enclosing b,
// or AABBEmpty if b is empty.
func (b OBB) AABB() AABB {
	if b.Empty() {
		return AABBEmpty()
	}
	c := v3f64(b.Center)
	axes := b.obbAxes64()
	hx, hy, hz := float64(b.HalfSize.X), float64(b.HalfSize.Y), float64(b.HalfSize.Z)

	rx := math.Abs(axes[0].x)*hx + math.Abs(axes[1].x)*hy + math.Abs(axes[2].x)*hz
	ry := math.Abs(axes[0].y)*hx + math.Abs(axes[1].y)*hy + math.Abs(axes[2].y)*hz
	rz := math.Abs(axes[0].z)*hx + math.Abs(axes[1].z)*hy + math.Abs(axes[2].z)*hz

	return AABB{
		Min: Vec3{float32(c.x - rx), float32(c.y - ry), float32(c.z - rz)},
		Max: Vec3{float32(c.x + rx), float32(c.y + ry), float32(c.z + rz)},
	}
}

// ContainsPoint reports whether p lies inside or on the boundary of b.
func (b OBB) ContainsPoint(p Vec3) bool {
	if b.Empty() || !p.IsFinite() {
		return false
	}
	d := v3f64(p).sub(v3f64(b.Center))
	axes := b.obbAxes64()
	return math.Abs(d.dot(axes[0])) <= float64(b.HalfSize.X) &&
		math.Abs(d.dot(axes[1])) <= float64(b.HalfSize.Y) &&
		math.Abs(d.dot(axes[2])) <= float64(b.HalfSize.Z)
}

// ClosestPoint returns the point in or on b closest to p. If b is empty or p is
// non-finite, p is returned unchanged.
func (b OBB) ClosestPoint(p Vec3) Vec3 {
	if b.Empty() || !p.IsFinite() {
		return p
	}
	c := v3f64(b.Center)
	d := v3f64(p).sub(c)
	axes := b.obbAxes64()
	lx := clamp64(d.dot(axes[0]), -float64(b.HalfSize.X), float64(b.HalfSize.X))
	ly := clamp64(d.dot(axes[1]), -float64(b.HalfSize.Y), float64(b.HalfSize.Y))
	lz := clamp64(d.dot(axes[2]), -float64(b.HalfSize.Z), float64(b.HalfSize.Z))
	return c.add(axes[0].scale(lx)).add(axes[1].scale(ly)).add(axes[2].scale(lz)).vec3()
}

// IntersectsSphere reports whether b overlaps or touches sphere s.
func (b OBB) IntersectsSphere(s Sphere) bool {
	if b.Empty() || s.Radius < 0 || !isFinite32(s.Radius) || !s.Center.IsFinite() {
		return false
	}
	d := v3f64(s.Center).sub(v3f64(b.Center))
	axes := b.obbAxes64()
	hx, hy, hz := float64(b.HalfSize.X), float64(b.HalfSize.Y), float64(b.HalfSize.Z)

	dx := d.dot(axes[0])
	dy := d.dot(axes[1])
	dz := d.dot(axes[2])

	ex := dx - clamp64(dx, -hx, hx)
	ey := dy - clamp64(dy, -hy, hy)
	ez := dz - clamp64(dz, -hz, hz)

	r := float64(s.Radius)
	return ex*ex+ey*ey+ez*ez <= r*r
}

// IntersectsAABB reports whether b overlaps or touches axis-aligned box aabb.
func (b OBB) IntersectsAABB(aabb AABB) bool {
	if b.Empty() || aabb.Empty() || !aabb.IsFinite() {
		return false
	}
	cB, hB := aabbCenterHalf64(aabb)
	return obbIntersectsOBB64(
		v3f64(b.Center),
		[3]float64{float64(b.HalfSize.X), float64(b.HalfSize.Y), float64(b.HalfSize.Z)},
		b.obbAxes64(),
		cB,
		[3]float64{hB.x, hB.y, hB.z},
		[3]vec3f64{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}},
	)
}

// IntersectsOBB reports whether b overlaps or touches other using the exact
// 15-axis Separating Axis Theorem (3 face normals of b, 3 face normals of
// other, and 9 edge cross-product axes). Near-parallel edge pairs are skipped
// cleanly so floating-point cancellation never causes false separations or NaN.
func (b OBB) IntersectsOBB(other OBB) bool {
	if b.Empty() || other.Empty() {
		return false
	}
	return obbIntersectsOBB64(
		v3f64(b.Center),
		[3]float64{float64(b.HalfSize.X), float64(b.HalfSize.Y), float64(b.HalfSize.Z)},
		b.obbAxes64(),
		v3f64(other.Center),
		[3]float64{float64(other.HalfSize.X), float64(other.HalfSize.Y), float64(other.HalfSize.Z)},
		other.obbAxes64(),
	)
}

func obbIntersectsOBB64(cA vec3f64, eA [3]float64, uA [3]vec3f64, cB vec3f64, eB [3]float64, uB [3]vec3f64) bool {
	// Translation from A to B expressed in A's local frame.
	tWorld := cB.sub(cA)
	t := [3]float64{tWorld.dot(uA[0]), tWorld.dot(uA[1]), tWorld.dot(uA[2])}

	// Rotation matrix expressing B's axes in A's local frame: r[i][j] = uA[i] · uB[j].
	var r, absR [3][3]float64
	for i := range 3 {
		for j := range 3 {
			v := uA[i].dot(uB[j])
			r[i][j] = v
			absR[i][j] = math.Abs(v)
		}
	}

	// 1. Test A's 3 face normals (uA[0], uA[1], uA[2]).
	for i := range 3 {
		ra := eA[i]
		rb := eB[0]*absR[i][0] + eB[1]*absR[i][1] + eB[2]*absR[i][2]
		if math.Abs(t[i]) > ra+rb {
			return false
		}
	}

	// 2. Test B's 3 face normals (uB[0], uB[1], uB[2]).
	for j := range 3 {
		ra := eA[0]*absR[0][j] + eA[1]*absR[1][j] + eA[2]*absR[2][j]
		rb := eB[j]
		proj := math.Abs(t[0]*r[0][j] + t[1]*r[1][j] + t[2]*r[2][j])
		if proj > ra+rb {
			return false
		}
	}

	// 3. Test the 9 cross-product axes L = uA[i] × uB[j].
	// In A's frame, L has components L[i] = 0, L[i1] = -r[i2][j], L[i2] = r[i1][j],
	// with length |L| = hypot(r[i1][j], r[i2][j]) = sin(angle(uA[i], uB[j])).
	// When edges are parallel (|L| <= 1e-6), any separating plane parallel to
	// both edges is already covered by the 6 face normals above.
	const parallelEps = 1e-6
	next := [3]int{1, 2, 0}
	prev := [3]int{2, 0, 1}
	for i := range 3 {
		i1, i2 := next[i], prev[i]
		for j := range 3 {
			lLen := math.Hypot(r[i1][j], r[i2][j])
			if lLen <= parallelEps {
				continue
			}
			j1, j2 := next[j], prev[j]
			ra := eA[i1]*absR[i2][j] + eA[i2]*absR[i1][j]
			rb := eB[j1]*absR[i][j2] + eB[j2]*absR[i][j1]
			dist := math.Abs(t[i2]*r[i1][j] - t[i1]*r[i2][j])
			tol := 1e-12 * (ra + rb + math.Abs(t[i2])*absR[i1][j] + math.Abs(t[i1])*absR[i2][j])
			if dist > ra+rb+tol {
				return false
			}
		}
	}

	return true
}

// IntersectRay tests ray r against b using the slab method in b's local space.
// On a hit, tMin is the nearest non-negative entry parameter (0 when r.Origin
// lies inside b) and tMax is the exit parameter. Works whether or not r.Dir is
// unit-length.
func (b OBB) IntersectRay(r Ray) (tMin, tMax float32, hit bool) {
	if b.Empty() || !r.Origin.IsFinite() || !r.Dir.IsFinite() {
		return 0, 0, false
	}

	axes := b.obbAxes64()
	dOrigin := v3f64(r.Origin).sub(v3f64(b.Center))
	rDir := v3f64(r.Dir)

	lo := [3]float64{dOrigin.dot(axes[0]), dOrigin.dot(axes[1]), dOrigin.dot(axes[2])}
	ld := [3]float64{rDir.dot(axes[0]), rDir.dot(axes[1]), rDir.dot(axes[2])}
	h := [3]float64{float64(b.HalfSize.X), float64(b.HalfSize.Y), float64(b.HalfSize.Z)}

	if rDir.lenSq() == 0 {
		if math.Abs(lo[0]) <= h[0] && math.Abs(lo[1]) <= h[1] && math.Abs(lo[2]) <= h[2] {
			return 0, 0, true
		}
		return 0, 0, false
	}

	t0 := 0.0
	t1 := math.Inf(1)
	anyNonParallel := false

	for k := range 3 {
		if ld[k] == 0 {
			if lo[k] < -h[k] || lo[k] > h[k] {
				return 0, 0, false
			}
			continue
		}
		invD := 1.0 / ld[k]
		if math.IsInf(invD, 0) || math.IsNaN(invD) {
			if lo[k] < -h[k] || lo[k] > h[k] {
				return 0, 0, false
			}
			continue
		}
		anyNonParallel = true
		near := (-h[k] - lo[k]) * invD
		far := (h[k] - lo[k]) * invD
		if near > far {
			near, far = far, near
		}
		if near > t0 {
			t0 = near
		}
		if far < t1 {
			t1 = far
		}
		if t0 > t1 {
			return 0, 0, false
		}
	}

	if !anyNonParallel {
		return 0, 0, true
	}
	f0, f1 := float32(t0), float32(t1)
	if !isFinite32(f0) || !isFinite32(f1) {
		return 0, 0, false
	}
	return f0, f1, true
}

// IntersectOBB tests ray r against oriented bounding box b.
// On a hit, tMin is the nearest non-negative entry parameter (0 when r.Origin
// lies inside b) and tMax is the exit parameter.
func (r Ray) IntersectOBB(b OBB) (tMin, tMax float32, hit bool) {
	return b.IntersectRay(r)
}

// Transform returns an OBB enclosing b transformed by m.
//
// For affine transforms without shear relative to b's axes (rigid transforms,
// uniform scale, or OBBFromAABB with any TRS matrix including non-uniform scale
// and reflections), the transformed OBB is exact. When m introduces shear (or
// applies non-uniform scale to an already-rotated OBB), the transformed axes
// are Gram-Schmidt orthonormalized into a proper right-handed rotation and the
// half-extents are computed by tight projection of the transformed half-edges
// so all eight transformed corners remain enclosed. For projective matrices,
// all eight corners are transformed and tightly bounded along the orthonormal
// frame.
func (b OBB) Transform(m Mat4) OBB {
	if b.Empty() || !mat4IsFinite(m) {
		return emptyOBB()
	}

	axes := b.obbAxes64()
	// Transform b's local unit axes by m's upper-left 3x3.
	var v [3]vec3f64
	for i := range 3 {
		a := axes[i]
		v[i] = vec3f64{
			float64(m[0])*a.x + float64(m[4])*a.y + float64(m[8])*a.z,
			float64(m[1])*a.x + float64(m[5])*a.y + float64(m[9])*a.z,
			float64(m[2])*a.x + float64(m[6])*a.y + float64(m[10])*a.z,
		}
	}

	u := orthonormalizeFrame64(v[0], v[1], v[2])
	rot := quatFromAxes64(u[0], u[1], u[2])

	isAffine := m[3] == 0 && m[7] == 0 && m[11] == 0 && m[15] == 1
	if isAffine {
		c := v3f64(b.Center)
		newCenter := Vec3{
			float32(float64(m[0])*c.x + float64(m[4])*c.y + float64(m[8])*c.z + float64(m[12])),
			float32(float64(m[1])*c.x + float64(m[5])*c.y + float64(m[9])*c.z + float64(m[13])),
			float32(float64(m[2])*c.x + float64(m[6])*c.y + float64(m[10])*c.z + float64(m[14])),
		}
		e0 := v[0].scale(float64(b.HalfSize.X))
		e1 := v[1].scale(float64(b.HalfSize.Y))
		e2 := v[2].scale(float64(b.HalfSize.Z))

		hx := math.Abs(e0.dot(u[0])) + math.Abs(e1.dot(u[0])) + math.Abs(e2.dot(u[0]))
		hy := math.Abs(e0.dot(u[1])) + math.Abs(e1.dot(u[1])) + math.Abs(e2.dot(u[1]))
		hz := math.Abs(e0.dot(u[2])) + math.Abs(e1.dot(u[2])) + math.Abs(e2.dot(u[2]))

		out := OBB{
			Center:   newCenter,
			HalfSize: Vec3{float32(hx), float32(hy), float32(hz)},
			Rotation: rot,
		}
		if out.Empty() {
			return emptyOBB()
		}
		return out
	}

	// Projective matrix: transform all 8 corners and tightly enclose them in frame u.
	corners := b.Corners()
	lo := [3]float64{math.Inf(1), math.Inf(1), math.Inf(1)}
	hi := [3]float64{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	for _, corner := range corners {
		tp := m.TransformPoint(corner)
		if !tp.IsFinite() {
			return emptyOBB()
		}
		p := v3f64(tp)
		for k := range 3 {
			proj := p.dot(u[k])
			if proj < lo[k] {
				lo[k] = proj
			}
			if proj > hi[k] {
				hi[k] = proj
			}
		}
	}
	mid := [3]float64{0.5 * (lo[0] + hi[0]), 0.5 * (lo[1] + hi[1]), 0.5 * (lo[2] + hi[2])}
	half := [3]float64{0.5 * (hi[0] - lo[0]), 0.5 * (hi[1] - lo[1]), 0.5 * (hi[2] - lo[2])}
	center := u[0].scale(mid[0]).add(u[1].scale(mid[1])).add(u[2].scale(mid[2])).vec3()
	out := OBB{
		Center:   center,
		HalfSize: Vec3{float32(half[0]), float32(half[1]), float32(half[2])},
		Rotation: rot,
	}
	if out.Empty() {
		return emptyOBB()
	}
	return out
}

// orthonormalizeFrame64 builds a proper right-handed orthonormal frame
// (det == +1) aligned as closely as possible with v0, v1, v2, cleanly handling
// reflections (det < 0), shear, and 1/2/3 zero or collinear axes.
func orthonormalizeFrame64(v0, v1, v2 vec3f64) [3]vec3f64 {
	const zeroEps = 1e-12
	l0, l1, l2 := v0.len(), v1.len(), v2.len()

	has0 := l0 > zeroEps
	has1 := l1 > zeroEps
	has2 := l2 > zeroEps

	var u0, u1, u2 vec3f64

	switch {
	case has0:
		u0 = v0.scale(1 / l0)
		// Try orthogonalizing v1 against u0.
		if has1 {
			w1 := v1.sub(u0.scale(v1.dot(u0)))
			if wl := w1.len(); wl > zeroEps*l1 {
				u1 = w1.scale(1 / wl)
				u2 = u0.cross(u1)
				return [3]vec3f64{u0, u1, u2}
			}
		}
		// v1 was zero or collinear with u0; try v2.
		if has2 {
			w2 := v2.sub(u0.scale(v2.dot(u0)))
			if wl := w2.len(); wl > zeroEps*l2 {
				u2 = w2.scale(1 / wl)
				u1 = u2.cross(u0)
				return [3]vec3f64{u0, u1, u2}
			}
		}
		// Only u0 direction is non-degenerate.
		u1 = orthoAxis64(u0)
		u2 = u0.cross(u1)
		return [3]vec3f64{u0, u1, u2}

	case has1:
		u1 = v1.scale(1 / l1)
		if has2 {
			w2 := v2.sub(u1.scale(v2.dot(u1)))
			if wl := w2.len(); wl > zeroEps*l2 {
				u2 = w2.scale(1 / wl)
				u0 = u1.cross(u2)
				return [3]vec3f64{u0, u1, u2}
			}
		}
		u2 = orthoAxis64(u1)
		u0 = u1.cross(u2)
		return [3]vec3f64{u0, u1, u2}

	case has2:
		u2 = v2.scale(1 / l2)
		u0 = orthoAxis64(u2)
		u1 = u2.cross(u0)
		return [3]vec3f64{u0, u1, u2}

	default:
		return [3]vec3f64{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}}
	}
}

func orthoAxis64(u vec3f64) vec3f64 {
	var ref vec3f64
	if math.Abs(u.x) < 0.9 {
		ref = vec3f64{1, 0, 0}
	} else {
		ref = vec3f64{0, 1, 0}
	}
	w := ref.sub(u.scale(ref.dot(u)))
	return w.scale(1 / w.len())
}

// quatFromAxes64 converts a right-handed orthonormal basis (columns u0, u1, u2)
// into a unit quaternion using Shepperd's method in float64.
func quatFromAxes64(u0, u1, u2 vec3f64) Quat {
	m00, m10, m20 := u0.x, u0.y, u0.z
	m01, m11, m21 := u1.x, u1.y, u1.z
	m02, m12, m22 := u2.x, u2.y, u2.z

	trace := m00 + m11 + m22
	var x, y, z, w float64
	switch {
	case trace > 0:
		s := 2.0 * math.Sqrt(1.0+trace)
		inv := 1.0 / s
		w = 0.25 * s
		x = (m21 - m12) * inv
		y = (m02 - m20) * inv
		z = (m10 - m01) * inv
	case m00 > m11 && m00 > m22:
		s := 2.0 * math.Sqrt(1.0+m00-m11-m22)
		inv := 1.0 / s
		w = (m21 - m12) * inv
		x = 0.25 * s
		y = (m01 + m10) * inv
		z = (m02 + m20) * inv
	case m11 > m22:
		s := 2.0 * math.Sqrt(1.0+m11-m00-m22)
		inv := 1.0 / s
		w = (m02 - m20) * inv
		x = (m01 + m10) * inv
		y = 0.25 * s
		z = (m12 + m21) * inv
	default:
		s := 2.0 * math.Sqrt(1.0+m22-m00-m11)
		inv := 1.0 / s
		w = (m10 - m01) * inv
		x = (m02 + m20) * inv
		y = (m12 + m21) * inv
		z = 0.25 * s
	}
	n := math.Sqrt(x*x + y*y + z*z + w*w)
	if n == 0 || !isFinite64(n) {
		return QuatIdentity()
	}
	invN := 1.0 / n
	return Quat{
		X: float32(x * invN),
		Y: float32(y * invN),
		Z: float32(z * invN),
		W: float32(w * invN),
	}
}
