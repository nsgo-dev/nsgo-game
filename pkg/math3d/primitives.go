package math3d

import "math"

// Triangle is a 3D triangle defined by vertices A, B, and C in counter-clockwise
// winding order when viewed from the front face.
type Triangle struct {
	A, B, C Vec3
}

// Normal returns the unit outward normal ((B - A) × (C - A)).Norm(), or the
// zero vector if t is degenerate.
func (t Triangle) Normal() Vec3 {
	return t.B.Sub(t.A).Cross(t.C.Sub(t.A)).Norm()
}

// Area returns the surface area of t.
func (t Triangle) Area() float32 {
	return 0.5 * t.B.Sub(t.A).Cross(t.C.Sub(t.A)).Len()
}

// Midpoint returns the centroid (A + B + C) / 3 of t.
func (t Triangle) Midpoint() Vec3 {
	return t.A.Add(t.B).Add(t.C).Scale(1.0 / 3.0)
}

// Barycoord returns the barycentric coordinates (u, v, w) of p projected onto
// t's plane such that u*A + v*B + w*C equals the projected point and u+v+w = 1.
// It returns false if t is degenerate (collinear or coincident vertices).
func (t Triangle) Barycoord(p Vec3) (Vec3, bool) {
	v0x, v0y, v0z := float64(t.B.X)-float64(t.A.X), float64(t.B.Y)-float64(t.A.Y), float64(t.B.Z)-float64(t.A.Z)
	v1x, v1y, v1z := float64(t.C.X)-float64(t.A.X), float64(t.C.Y)-float64(t.A.Y), float64(t.C.Z)-float64(t.A.Z)
	v2x, v2y, v2z := float64(p.X)-float64(t.A.X), float64(p.Y)-float64(t.A.Y), float64(p.Z)-float64(t.A.Z)

	d00 := v0x*v0x + v0y*v0y + v0z*v0z
	d01 := v0x*v1x + v0y*v1y + v0z*v1z
	d11 := v1x*v1x + v1y*v1y + v1z*v1z
	d20 := v2x*v0x + v2y*v0y + v2z*v0z
	d21 := v2x*v1x + v2y*v1y + v2z*v1z

	denom := d00*d11 - d01*d01
	if denom <= 1e-12*d00*d11 || denom == 0 {
		return Vec3{}, false
	}
	invDenom := 1.0 / denom
	v := (d11*d20 - d01*d21) * invDenom
	w := (d00*d21 - d01*d20) * invDenom
	u := 1.0 - v - w
	return Vec3{float32(u), float32(v), float32(w)}, true
}

// ContainsPoint reports whether p, when projected onto t's plane, lies inside
// or on the boundary of t. Returns false for degenerate triangles.
func (t Triangle) ContainsPoint(p Vec3) bool {
	b, ok := t.Barycoord(p)
	if !ok {
		return false
	}
	const baryEps = -1e-6
	return b.X >= baryEps && b.Y >= baryEps && b.Z >= baryEps
}

// ClosestPoint returns the point on or inside t that is closest to p.
func (t Triangle) ClosestPoint(p Vec3) Vec3 {
	ax, ay, az := float64(t.A.X), float64(t.A.Y), float64(t.A.Z)
	bx, by, bz := float64(t.B.X), float64(t.B.Y), float64(t.B.Z)
	cx, cy, cz := float64(t.C.X), float64(t.C.Y), float64(t.C.Z)
	px, py, pz := float64(p.X), float64(p.Y), float64(p.Z)

	abx, aby, abz := bx-ax, by-ay, bz-az
	acx, acy, acz := cx-ax, cy-ay, cz-az
	apx, apy, apz := px-ax, py-ay, pz-az

	// Vertex region outside A.
	d1 := abx*apx + aby*apy + abz*apz
	d2 := acx*apx + acy*apy + acz*apz
	if d1 <= 0 && d2 <= 0 {
		return t.A
	}

	// Vertex region outside B.
	bpx, bpy, bpz := px-bx, py-by, pz-bz
	d3 := abx*bpx + aby*bpy + abz*bpz
	d4 := acx*bpx + acy*bpy + acz*bpz
	if d3 >= 0 && d4 <= d3 {
		return t.B
	}

	// Edge region of AB.
	vc := d1*d4 - d3*d2
	if vc <= 0 && d1 >= 0 && d3 <= 0 {
		denom := d1 - d3
		if denom == 0 {
			return t.A
		}
		v := d1 / denom
		return Vec3{
			float32(ax + v*abx),
			float32(ay + v*aby),
			float32(az + v*abz),
		}
	}

	// Vertex region outside C.
	cpx, cpy, cpz := px-cx, py-cy, pz-cz
	d5 := abx*cpx + aby*cpy + abz*cpz
	d6 := acx*cpx + acy*cpy + acz*cpz
	if d6 >= 0 && d5 <= d6 {
		return t.C
	}

	// Edge region of AC.
	vb := d5*d2 - d1*d6
	if vb <= 0 && d2 >= 0 && d6 <= 0 {
		denom := d2 - d6
		if denom == 0 {
			return t.A
		}
		w := d2 / denom
		return Vec3{
			float32(ax + w*acx),
			float32(ay + w*acy),
			float32(az + w*acz),
		}
	}

	// Edge region of BC.
	va := d3*d6 - d5*d4
	if va <= 0 && (d4-d3) >= 0 && (d5-d6) >= 0 {
		denom := (d4 - d3) + (d5 - d6)
		if denom == 0 {
			return t.B
		}
		w := (d4 - d3) / denom
		return Vec3{
			float32(bx + w*(cx-bx)),
			float32(by + w*(cy-by)),
			float32(bz + w*(cz-bz)),
		}
	}

	// Inside face region.
	denomSum := va + vb + vc
	if denomSum == 0 {
		return t.A
	}
	inv := 1.0 / denomSum
	v := vb * inv
	w := vc * inv
	return Vec3{
		float32(ax + abx*v + acx*w),
		float32(ay + aby*v + acy*w),
		float32(az + abz*v + acz*w),
	}
}

// IsFrontFacing reports whether a view or ray travelling in direction sees the
// front (counter-clockwise) face of t, i.e., ((B - A) × (C - A)) · direction < 0.
func (t Triangle) IsFrontFacing(direction Vec3) bool {
	return t.B.Sub(t.A).Cross(t.C.Sub(t.A)).Dot(direction) < 0
}

// Line3 is a 3D line segment from Start (t = 0) to End (t = 1).
type Line3 struct {
	Start, End Vec3
}

// Delta returns the displacement vector End - Start.
func (l Line3) Delta() Vec3 {
	return l.End.Sub(l.Start)
}

// Distance returns the Euclidean length of l.
func (l Line3) Distance() float32 {
	return l.Start.Dist(l.End)
}

// At returns the point along l at parameter t: Start + t * (End - Start).
func (l Line3) At(t float32) Vec3 {
	return l.Start.Lerp(l.End, t)
}

// ClosestPointToPointParameter returns the parameter t of the point on the line
// through Start and End closest to p. When clampToLine is true, t is clamped to
// [0, 1]. Returns 0 if Start == End.
func (l Line3) ClosestPointToPointParameter(p Vec3, clampToLine bool) float32 {
	delta := l.End.Sub(l.Start)
	denom := delta.LenSq()
	if denom == 0 {
		return 0
	}
	t := p.Sub(l.Start).Dot(delta) / denom
	if clampToLine {
		return Clamp(t, 0, 1)
	}
	return t
}

// ClosestPointToPoint returns the point on l closest to p. When clampToLine is
// true, the result is restricted to the closed segment [Start, End].
func (l Line3) ClosestPointToPoint(p Vec3, clampToLine bool) Vec3 {
	return l.At(l.ClosestPointToPointParameter(p, clampToLine))
}

// sphericalPoleEps keeps clamped polar angles safely away from the ±Y poles in
// float32 so LookAt cross products (sin(Phi)^2 >= 1e-10 >> 1e-12) never hit the
// collinear singularity.
const sphericalPoleEps float32 = 1e-5

// Spherical represents a point in right-handed Y-up spherical coordinates:
//   - Radius is the Euclidean distance from the origin.
//   - Phi is the polar angle in radians from the +Y axis, in [0, pi].
//   - Theta is the azimuthal angle in radians around +Y from +Z toward +X.
//
// Conversion to Cartesian Vec3:
//
//	x = Radius * sin(Phi) * sin(Theta)
//	y = Radius * cos(Phi)
//	z = Radius * sin(Phi) * cos(Theta)
type Spherical struct {
	Radius float32
	Phi    float32
	Theta  float32
}

// SphericalFromVec3 converts Cartesian coordinates v into right-handed Y-up
// spherical coordinates. At the origin, the zero Spherical is returned.
func SphericalFromVec3(v Vec3) Spherical {
	r := v.Len()
	if r == 0 {
		return Spherical{}
	}
	return Spherical{
		Radius: r,
		Phi:    float32(math.Acos(float64(Clamp(v.Y/r, -1, 1)))),
		Theta:  float32(math.Atan2(float64(v.X), float64(v.Z))),
	}
}

// ToVec3 converts s to right-handed Y-up Cartesian coordinates.
func (s Spherical) ToVec3() Vec3 {
	sinPhi, cosPhi := math.Sincos(float64(s.Phi))
	sinTheta, cosTheta := math.Sincos(float64(s.Theta))
	r := float64(s.Radius)
	sinPhiR := sinPhi * r
	return Vec3{
		X: float32(sinPhiR * sinTheta),
		Y: float32(cosPhi * r),
		Z: float32(sinPhiR * cosTheta),
	}
}

// ClampPoles returns a copy of s with Phi restricted to [eps, pi - eps] so
// orbit-camera directions stay away from the exact ±Y poles.
func (s Spherical) ClampPoles() Spherical {
	s.Phi = Clamp(s.Phi, sphericalPoleEps, float32(math.Pi)-sphericalPoleEps)
	return s
}

// ApproxEqual reports whether Radius, Phi, and Theta of s are within eps of b.
func (s Spherical) ApproxEqual(b Spherical, eps float32) bool {
	return ApproxEqual(s.Radius, b.Radius, eps) &&
		ApproxEqual(s.Phi, b.Phi, eps) &&
		ApproxEqual(s.Theta, b.Theta, eps)
}

// Cylindrical represents a point in right-handed Y-up cylindrical coordinates:
//   - Radius is the horizontal distance from the Y axis in the XZ plane.
//   - Theta is the azimuthal angle in radians around +Y from +Z toward +X.
//   - Y is the height along the +Y axis.
//
// Conversion to Cartesian Vec3:
//
//	x = Radius * sin(Theta)
//	y = Y
//	z = Radius * cos(Theta)
type Cylindrical struct {
	Radius float32
	Theta  float32
	Y      float32
}

// CylindricalFromVec3 converts Cartesian coordinates v into right-handed Y-up
// cylindrical coordinates.
func CylindricalFromVec3(v Vec3) Cylindrical {
	return Cylindrical{
		Radius: float32(math.Hypot(float64(v.X), float64(v.Z))),
		Theta:  float32(math.Atan2(float64(v.X), float64(v.Z))),
		Y:      v.Y,
	}
}

// ToVec3 converts c to right-handed Y-up Cartesian coordinates.
func (c Cylindrical) ToVec3() Vec3 {
	sinTheta, cosTheta := math.Sincos(float64(c.Theta))
	r := float64(c.Radius)
	return Vec3{
		X: float32(r * sinTheta),
		Y: c.Y,
		Z: float32(r * cosTheta),
	}
}

// ApproxEqual reports whether Radius, Theta, and Y of c are within eps of b.
func (c Cylindrical) ApproxEqual(b Cylindrical, eps float32) bool {
	return ApproxEqual(c.Radius, b.Radius, eps) &&
		ApproxEqual(c.Theta, b.Theta, eps) &&
		ApproxEqual(c.Y, b.Y, eps)
}
