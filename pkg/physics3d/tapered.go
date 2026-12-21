package physics3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
)

// TaperedCapsule is the convex hull of two spheres: one centered at A with
// RadiusA and one centered at B with RadiusB.
//
// When RadiusA == RadiusB it is geometrically identical to a Capsule. When
// |RadiusA - RadiusB| >= |B - A|, the larger sphere encloses the smaller one
// and the shape reduces cleanly to that single sphere. Negative or non-finite
// radii, non-finite endpoints, or both radii <= 0 produce an empty shape that
// collisions, raycasts, shapecasts, and areas ignore.
type TaperedCapsule struct {
	A, B    Vec3
	RadiusA float32
	RadiusB float32
}

// VerticalTaperedCapsule returns a Y-aligned tapered capsule centered at center
// with bottom sphere radiusA, top sphere radiusB, and total bounding height.
// When height <= 2*max(radiusA, radiusB), the larger sphere encloses the
// smaller and both centers sit at center.
func VerticalTaperedCapsule(center Vec3, radiusA, radiusB, height float32) TaperedCapsule {
	if !isFiniteVec(center) || !isFinite32(radiusA) || !isFinite32(radiusB) || !isFinite32(height) {
		return TaperedCapsule{}
	}
	if radiusA < 0 || radiusB < 0 {
		return TaperedCapsule{}
	}
	maxR := max(radiusA, radiusB)
	if height <= float32(2*maxR) {
		return TaperedCapsule{
			A:       center,
			B:       center,
			RadiusA: radiusA,
			RadiusB: radiusB,
		}
	}
	halfH := float32(height * 0.5)
	return TaperedCapsule{
		A:       Vec3{X: center.X, Y: float32(center.Y-halfH) + radiusA, Z: center.Z},
		B:       Vec3{X: center.X, Y: float32(center.Y+halfH) - radiusB, Z: center.Z},
		RadiusA: radiusA,
		RadiusB: radiusB,
	}
}

// Translated returns a copy of c shifted by offset.
func (c TaperedCapsule) Translated(offset Vec3) TaperedCapsule {
	return TaperedCapsule{
		A:       c.A.Add(offset),
		B:       c.B.Add(offset),
		RadiusA: c.RadiusA,
		RadiusB: c.RadiusB,
	}
}

// Volume returns the exact solid volume of c, or 0 when c is invalid.
func (c TaperedCapsule) Volume() float32 {
	v, _, _, _ := c.massProperties()
	return float32(v)
}

// Centroid returns the exact uniform-density center of mass of c.
func (c TaperedCapsule) Centroid() Vec3 {
	v, cen, _, _ := c.massProperties()
	if v <= 0 {
		return c.A.Add(c.B).Scale(0.5)
	}
	return cen.vec3()
}

// TaperedCylinder is a solid circular frustum whose axis runs from the center
// of its flat A cap (RadiusA) to the center of its flat B cap (RadiusB).
//
// Setting RadiusA or RadiusB to 0 produces an exact right circular cone with
// its apex at that endpoint; setting RadiusA == RadiusB matches a Cylinder. A
// TaperedCylinder with zero axis length, negative or non-finite radii,
// non-finite endpoints, or both radii <= 0 has no volume and is ignored by
// collisions, raycasts, shapecasts, and areas.
type TaperedCylinder struct {
	A, B    Vec3
	RadiusA float32
	RadiusB float32
}

// VerticalTaperedCylinder returns a Y-aligned tapered cylinder centered at
// center with bottom cap radiusA, top cap radiusB, and total height.
func VerticalTaperedCylinder(center Vec3, radiusA, radiusB, height float32) TaperedCylinder {
	h := float32(max(height, 0) * 0.5)
	return TaperedCylinder{
		A:       Vec3{X: center.X, Y: center.Y - h, Z: center.Z},
		B:       Vec3{X: center.X, Y: center.Y + h, Z: center.Z},
		RadiusA: radiusA,
		RadiusB: radiusB,
	}
}

// VerticalCone returns a Y-aligned right circular cone centered at center with
// base radius at the bottom (-Y) and sharp apex at the top (+Y).
func VerticalCone(center Vec3, radius, height float32) TaperedCylinder {
	return VerticalTaperedCylinder(center, radius, 0, height)
}

// Translated returns a copy of c shifted by offset.
func (c TaperedCylinder) Translated(offset Vec3) TaperedCylinder {
	return TaperedCylinder{
		A:       c.A.Add(offset),
		B:       c.B.Add(offset),
		RadiusA: c.RadiusA,
		RadiusB: c.RadiusB,
	}
}

// Center returns the midpoint of c's axis.
func (c TaperedCylinder) Center() Vec3 {
	return c.A.Add(c.B).Scale(0.5)
}

// Height returns the length of c's axis.
func (c TaperedCylinder) Height() float32 {
	return c.B.Sub(c.A).Len()
}

// Volume returns the exact solid volume of c, or 0 when c is invalid.
func (c TaperedCylinder) Volume() float32 {
	v, _, _, _ := c.massProperties()
	return float32(v)
}

// Centroid returns the exact uniform-density center of mass of c.
func (c TaperedCylinder) Centroid() Vec3 {
	v, cen, _, _ := c.massProperties()
	if v <= 0 {
		return c.Center()
	}
	return cen.vec3()
}

// --- Internal geometry analysis ---

type taperedCapsuleGeom struct {
	a, b       dv
	u          dv
	h          float64
	rA, rB     float64
	sinA, cosA float64
	zA, zB     float64
	rhoA, rhoB float64
	sphere     bool
	sphC       dv
	sphR       float64
	valid      bool
}

func analyzeTaperedCapsule(c TaperedCapsule) taperedCapsuleGeom {
	if !isFiniteVec(c.A) || !isFiniteVec(c.B) || !isFinite32(c.RadiusA) || !isFinite32(c.RadiusB) {
		return taperedCapsuleGeom{}
	}
	if c.RadiusA < 0 || c.RadiusB < 0 || (c.RadiusA == 0 && c.RadiusB == 0) {
		return taperedCapsuleGeom{}
	}
	a, b := toDV(c.A), toDV(c.B)
	rA, rB := float64(c.RadiusA), float64(c.RadiusB)
	d := b.sub(a)
	h := d.length()
	diff := math.Abs(rA - rB)
	if h <= 1e-12 || diff >= float64(h*(1-1e-12)) {
		sphC, sphR := a, rA
		if rB > rA {
			sphC, sphR = b, rB
		}
		return taperedCapsuleGeom{
			a:      a,
			b:      b,
			h:      h,
			rA:     rA,
			rB:     rB,
			sphere: true,
			sphC:   sphC,
			sphR:   sphR,
			valid:  true,
		}
	}
	u := d.scale(1 / h)
	sinA := (rA - rB) / h
	cosASq := 1.0 - float64(sinA*sinA)
	if cosASq <= 0 {
		sphC, sphR := a, rA
		if rB > rA {
			sphC, sphR = b, rB
		}
		return taperedCapsuleGeom{
			a:      a,
			b:      b,
			h:      h,
			rA:     rA,
			rB:     rB,
			sphere: true,
			sphC:   sphC,
			sphR:   sphR,
			valid:  true,
		}
	}
	cosA := math.Sqrt(cosASq)
	return taperedCapsuleGeom{
		a:     a,
		b:     b,
		u:     u,
		h:     h,
		rA:    rA,
		rB:    rB,
		sinA:  sinA,
		cosA:  cosA,
		zA:    float64(rA * sinA),
		zB:    h + float64(rB*sinA),
		rhoA:  float64(rA * cosA),
		rhoB:  float64(rB * cosA),
		valid: true,
	}
}

type taperedCylinderGeom struct {
	a, b             dv
	u                dv
	h                float64
	rA, rB           float64
	sinBeta, cosBeta float64
	valid            bool
}

func analyzeTaperedCylinder(c TaperedCylinder) taperedCylinderGeom {
	if !isFiniteVec(c.A) || !isFiniteVec(c.B) || !isFinite32(c.RadiusA) || !isFinite32(c.RadiusB) {
		return taperedCylinderGeom{}
	}
	if c.RadiusA < 0 || c.RadiusB < 0 || (c.RadiusA == 0 && c.RadiusB == 0) {
		return taperedCylinderGeom{}
	}
	a, b := toDV(c.A), toDV(c.B)
	d := b.sub(a)
	h := d.length()
	if h <= 1e-12 {
		return taperedCylinderGeom{}
	}
	rA, rB := float64(c.RadiusA), float64(c.RadiusB)
	dr := rA - rB
	slant := math.Sqrt(float64(h*h) + float64(dr*dr))
	return taperedCylinderGeom{
		a:       a,
		b:       b,
		u:       d.scale(1 / h),
		h:       h,
		rA:      rA,
		rB:      rB,
		sinBeta: dr / slant,
		cosBeta: h / slant,
		valid:   true,
	}
}

// --- Bounds ---

func (c TaperedCapsule) bounds() Box {
	g := analyzeTaperedCapsule(c)
	if !g.valid {
		return Box{}
	}
	if g.sphere {
		r := float32(g.sphR)
		return Box{Center: g.sphC.vec3(), HalfExtents: Vec3{X: r, Y: r, Z: r}}
	}
	minV := Vec3{
		X: min(c.A.X-c.RadiusA, c.B.X-c.RadiusB),
		Y: min(c.A.Y-c.RadiusA, c.B.Y-c.RadiusB),
		Z: min(c.A.Z-c.RadiusA, c.B.Z-c.RadiusB),
	}
	maxV := Vec3{
		X: max(c.A.X+c.RadiusA, c.B.X+c.RadiusB),
		Y: max(c.A.Y+c.RadiusA, c.B.Y+c.RadiusB),
		Z: max(c.A.Z+c.RadiusA, c.B.Z+c.RadiusB),
	}
	return BoxFromMinMax(minV, maxV)
}

func (c TaperedCylinder) bounds() Box {
	g := analyzeTaperedCylinder(c)
	if !g.valid {
		return Box{}
	}
	sx := math.Sqrt(max(0.0, 1.0-float64(g.u.x*g.u.x)))
	sy := math.Sqrt(max(0.0, 1.0-float64(g.u.y*g.u.y)))
	sz := math.Sqrt(max(0.0, 1.0-float64(g.u.z*g.u.z)))
	eAX, eAY, eAZ := float64(g.rA*sx), float64(g.rA*sy), float64(g.rA*sz)
	eBX, eBY, eBZ := float64(g.rB*sx), float64(g.rB*sy), float64(g.rB*sz)
	mn := Vec3{
		X: float32(min(g.a.x-eAX, g.b.x-eBX)),
		Y: float32(min(g.a.y-eAY, g.b.y-eBY)),
		Z: float32(min(g.a.z-eAZ, g.b.z-eBZ)),
	}
	mx := Vec3{
		X: float32(max(g.a.x+eAX, g.b.x+eBX)),
		Y: float32(max(g.a.y+eAY, g.b.y+eBY)),
		Z: float32(max(g.a.z+eAZ, g.b.z+eBZ)),
	}
	return BoxFromMinMax(mn, mx)
}

// --- Exact Volume, Centroid, and Inertia ---

// sphereZoneMoments computes (V, M1, M2, J) for a spherical zone of radius r
// centered at axial coordinate z0, spanning w in [w0, w1] relative to z0.
func sphereZoneMoments(r, z0, w0, w1 float64) (v, m1, m2, j float64) {
	if r <= 0 || w1 <= w0 {
		return 0, 0, 0, 0
	}
	r2 := float64(r * r)
	r4 := float64(r2 * r2)
	eval := func(w float64) (fv, fm1, fm2, fj float64) {
		w2 := float64(w * w)
		w3 := float64(w2 * w)
		w4 := float64(w2 * w2)
		w5 := float64(w4 * w)
		fv = float64(r2*w) - float64(w3/3.0)
		fm1 = float64(float64(r2*w2)*0.5) - float64(w4*0.25)
		fm2 = float64(float64(r2*w3)/3.0) - float64(w5*0.2)
		fj = (float64(r4*w) - float64((2.0/3.0)*float64(r2*w3))) + float64(w5*0.2)
		return fv, fm1, fm2, fj
	}
	v1, a1, b1, j1 := eval(w1)
	v0, a0, b0, j0 := eval(w0)
	v = float64(math.Pi * (v1 - v0))
	m1Loc := float64(math.Pi * (a1 - a0))
	m2Loc := float64(math.Pi * (b1 - b0))
	j = float64((0.5 * math.Pi) * (j1 - j0))
	m1 = m1Loc + float64(z0*v)
	m2 = (m2Loc + float64(2.0*float64(z0*m1Loc))) + float64(float64(z0*z0)*v)
	return v, m1, m2, j
}

// frustumMoments computes (V, M1, M2, J) for a circular frustum spanning
// [z0, z0+L] with start radius a and end radius b.
func frustumMoments(z0, L, a, b float64) (v, m1, m2, j float64) {
	if L <= 0 || (a <= 0 && b <= 0) {
		return 0, 0, 0, 0
	}
	a2 := float64(a * a)
	ab := float64(a * b)
	b2 := float64(b * b)
	v = float64((math.Pi * L / 3.0) * (float64(a2+ab) + b2))
	L2 := float64(L * L)
	L3 := float64(L2 * L)
	m1Loc := float64((math.Pi * L2 / 12.0) * (float64(a2+float64(2.0*ab)) + float64(3.0*b2)))
	m2Loc := float64((math.Pi * L3 / 30.0) * (float64(a2+float64(3.0*ab)) + float64(6.0*b2)))
	a4 := float64(a2 * a2)
	a3b := float64(a2 * ab)
	a2b2 := float64(a2 * b2)
	ab3 := float64(ab * b2)
	b4 := float64(b2 * b2)
	r4Sum := float64(float64(float64(a4+a3b)+a2b2)+ab3) + b4
	j = float64((math.Pi * L / 10.0) * r4Sum)
	m1 = m1Loc + float64(z0*v)
	m2 = (m2Loc + float64(2.0*float64(z0*m1Loc))) + float64(float64(z0*z0)*v)
	return v, m1, m2, j
}

// massProperties returns exact (volume, centroid, iAxisPerUnitMass, iPerpPerUnitMass)
// about the shape's centroid.
func (c TaperedCapsule) massProperties() (vol float64, centroid dv, iAxisUnit, iPerpUnit float64) {
	g := analyzeTaperedCapsule(c)
	if !g.valid {
		return 0, dv{}, 0, 0
	}
	if g.sphere {
		r := g.sphR
		r2 := float64(r * r)
		vol = (4.0 / 3.0) * math.Pi * float64(r2*r)
		iUnit := 0.4 * r2
		return vol, g.sphC, iUnit, iUnit
	}
	vA, m1A, m2A, jA := sphereZoneMoments(g.rA, 0, -g.rA, g.zA)
	vF, m1F, m2F, jF := frustumMoments(g.zA, g.zB-g.zA, g.rhoA, g.rhoB)
	vB, m1B, m2B, jB := sphereZoneMoments(g.rB, g.h, float64(g.rB*g.sinA), g.rB)

	vol = float64(vA+vF) + vB
	if vol <= 0 {
		return 0, g.a.lerp(g.b, 0.5), 0, 0
	}
	m1 := float64(m1A+m1F) + m1B
	m2 := float64(m2A+m2F) + m2B
	j := float64(jA+jF) + jB
	zCM := m1 / vol
	centroid = g.a.add(g.u.scale(zCM))
	iAxisUnit = j / vol
	iPerpUnit = (m2+float64(0.5*j))/vol - float64(zCM*zCM)
	if iPerpUnit < 0 {
		iPerpUnit = 0
	}
	return vol, centroid, iAxisUnit, iPerpUnit
}

// massProperties returns exact (volume, centroid, iAxisPerUnitMass, iPerpPerUnitMass)
// about the shape's centroid.
func (c TaperedCylinder) massProperties() (vol float64, centroid dv, iAxisUnit, iPerpUnit float64) {
	g := analyzeTaperedCylinder(c)
	if !g.valid {
		return 0, dv{}, 0, 0
	}
	v, m1, m2, j := frustumMoments(0, g.h, g.rA, g.rB)
	if v <= 0 {
		return 0, g.a.lerp(g.b, 0.5), 0, 0
	}
	zCM := m1 / v
	centroid = g.a.add(g.u.scale(zCM))
	iAxisUnit = j / v
	iPerpUnit = (m2+float64(0.5*j))/v - float64(zCM*zCM)
	if iPerpUnit < 0 {
		iPerpUnit = 0
	}
	return v, centroid, iAxisUnit, iPerpUnit
}

// axisymmetricInertia builds the 3x3 symmetric inertia tensor of a body of
// revolution with unit symmetry axis u and principal moments (iAxis, iPerp).
func axisymmetricInertia(u dv, iAxis, iPerp float64) SymMat3 {
	diff := iAxis - iPerp
	return SymMat3{
		XX: float32(iPerp + float64(diff*float64(u.x*u.x))),
		YY: float32(iPerp + float64(diff*float64(u.y*u.y))),
		ZZ: float32(iPerp + float64(diff*float64(u.z*u.z))),
		XY: float32(diff * float64(u.x*u.y)),
		XZ: float32(diff * float64(u.x*u.z)),
		YZ: float32(diff * float64(u.y*u.z)),
	}
}

func (c TaperedCapsule) localInertia(m float64) SymMat3 {
	g := analyzeTaperedCapsule(c)
	if !g.valid || m <= 0 {
		return SymMat3{}
	}
	if g.sphere {
		is := float32(0.4 * m * float64(g.sphR*g.sphR))
		return SymMat3{XX: is, YY: is, ZZ: is}
	}
	_, _, iAxisUnit, iPerpUnit := c.massProperties()
	return axisymmetricInertia(g.u, float64(m*iAxisUnit), float64(m*iPerpUnit))
}

func (c TaperedCylinder) localInertia(m float64) SymMat3 {
	g := analyzeTaperedCylinder(c)
	if !g.valid || m <= 0 {
		return SymMat3{}
	}
	_, _, iAxisUnit, iPerpUnit := c.massProperties()
	return axisymmetricInertia(g.u, float64(m*iAxisUnit), float64(m*iPerpUnit))
}

// --- Exact Point Containment ---

func taperedCapsuleContainsPoint(c TaperedCapsule, p Vec3) bool {
	g := analyzeTaperedCapsule(c)
	if !g.valid {
		return false
	}
	pd := toDV(p)
	if g.sphere {
		return pd.sub(g.sphC).lenSq() <= float64(g.sphR*g.sphR)
	}
	dA := pd.sub(g.a)
	if dA.lenSq() <= float64(g.rA*g.rA) {
		return true
	}
	if pd.sub(g.b).lenSq() <= float64(g.rB*g.rB) {
		return true
	}
	t := dA.dot(g.u)
	if t < g.zA || t > g.zB {
		return false
	}
	rCone := (g.rA - float64(t*g.sinA)) / g.cosA
	if rCone < 0 {
		return false
	}
	return dA.sub(g.u.scale(t)).lenSq() <= float64(rCone*rCone)
}

func taperedCylinderContainsPoint(c TaperedCylinder, p Vec3) bool {
	g := analyzeTaperedCylinder(c)
	if !g.valid {
		return false
	}
	d := toDV(p).sub(g.a)
	t := d.dot(g.u)
	if t < 0 || t > g.h {
		return false
	}
	r := g.rA + float64((g.rB-g.rA)*(t/g.h))
	return d.sub(g.u.scale(t)).lenSq() <= float64(r*r)
}

// --- Exact Raycasts ---

// RaycastTaperedCapsule tests ray against tapered capsule c. A ray that starts
// inside c hits at T 0 with Normal facing back along the ray.
func RaycastTaperedCapsule(ray Ray, c TaperedCapsule) (RaycastHit, bool) {
	return raycastTaperedCapsuleOpt(ray, c, true)
}

func raycastTaperedCapsuleOpt(ray Ray, c TaperedCapsule, hitFromInside bool) (RaycastHit, bool) {
	if ray.MaxDist <= 0 || !isFinite32(ray.MaxDist) || !isFiniteVec(ray.Origin) || !isFiniteVec(ray.Dir) {
		return RaycastHit{}, false
	}
	g := analyzeTaperedCapsule(c)
	if !g.valid {
		return RaycastHit{}, false
	}
	dir := ray.Dir.Norm()
	if dir.LenSq() == 0 {
		return RaycastHit{}, false
	}
	if g.sphere {
		return raycastSphereOpt(ray, Sphere{Center: g.sphC.vec3(), Radius: float32(g.sphR)}, hitFromInside)
	}
	if taperedCapsuleContainsPoint(c, ray.Origin) {
		if !hitFromInside {
			return RaycastHit{}, false
		}
		return RaycastHit{
			ChildIndex:    -1,
			MaterialIndex: -1,
			T:             0,
			Distance:      0,
			Point:         ray.Origin,
			Normal:        dir.Neg(),
		}, true
	}

	o := toDV(ray.Origin).sub(g.a)
	d := toDV(dir)
	maxDist := float64(ray.MaxDist)
	bestT := maxDist
	var bestN dv
	hit := false

	consider := func(t float64, n dv) {
		if t < 0 || t > bestT {
			return
		}
		if n.dot(d) > 1e-12 {
			return
		}
		if !hit || t < bestT {
			bestT = t
			bestN = n
			hit = true
		}
	}

	// 1. Conical lateral wall on z in [zA, zB].
	ou, du := o.dot(g.u), d.dot(g.u)
	op, dp := o.sub(g.u.scale(ou)), d.sub(g.u.scale(du))
	k := g.sinA / g.cosA
	r0 := g.rA / g.cosA
	R0 := r0 - float64(k*ou)
	R1 := -float64(k * du)
	qa := dp.lenSq() - float64(R1*R1)
	qb := op.dot(dp) - float64(R0*R1)
	qc := op.lenSq() - float64(R0*R0)

	testConeT := func(t float64) {
		if t < 0 || t > bestT {
			return
		}
		z := ou + float64(t*du)
		epsZ := float64(1e-9 * (1 + g.h))
		if z < g.zA-epsZ || z > g.zB+epsZ {
			return
		}
		rAt := R0 + float64(R1*t)
		if rAt < -float64(1e-9*(1+max(g.rA, g.rB))) {
			return
		}
		p := op.add(dp.scale(t))
		var n dv
		epsApex := float64(1e-6 * (1 + g.h))
		if pl := p.length(); pl > 1e-12 {
			n = p.scale(g.cosA / pl).add(g.u.scale(g.sinA))
		} else if g.rB == 0 && z >= g.h-epsApex {
			n = g.u
		} else if g.rA == 0 && z <= epsApex {
			n = g.u.neg()
		} else {
			return
		}
		consider(t, n.norm())
	}

	if math.Abs(qa) <= 1e-15 {
		if math.Abs(qb) > 1e-15 {
			testConeT(-qc / (2 * qb))
		}
	} else {
		disc := float64(qb*qb) - float64(qa*qc)
		scaleD := float64(qb*qb) + math.Abs(float64(qa*qc))
		if disc < 0 && disc >= -1e-12*scaleD {
			disc = 0
		}
		if disc >= 0 {
			sq := math.Sqrt(disc)
			var q float64
			if qb >= 0 {
				q = -(qb + sq)
			} else {
				q = -(qb - sq)
			}
			if math.Abs(q) > 1e-300 {
				testConeT(q / qa)
				testConeT(qc / q)
			} else {
				testConeT((-qb - sq) / qa)
				testConeT((-qb + sq) / qa)
			}
		}
	}

	// Exact apex check for pointed teardrop (rA == 0 or rB == 0).
	if g.rB == 0 && du < -1e-15 {
		t := (g.h - ou) / du
		if t >= 0 && t <= bestT && op.add(dp.scale(t)).length() <= 1e-9*(1+g.h) {
			consider(t, g.u)
		}
	}
	if g.rA == 0 && du > 1e-15 {
		t := -ou / du
		if t >= 0 && t <= bestT && op.add(dp.scale(t)).length() <= 1e-9*(1+g.h) {
			consider(t, g.u.neg())
		}
	}

	// 2. End spheres at A and B.
	raySphere := func(center dv, r float64) {
		if r <= 0 {
			return
		}
		m := toDV(ray.Origin).sub(center)
		b := m.dot(d)
		cVal := m.lenSq() - float64(r*r)
		if b > 0 && cVal > 0 {
			return
		}
		disc := float64(b*b) - cVal
		if disc < 0 {
			return
		}
		t := -b - math.Sqrt(disc)
		if t < 0 || t > bestT {
			return
		}
		pt := toDV(ray.Origin).add(d.scale(t))
		n := pt.sub(center).norm()
		if n.lenSq() == 0 {
			n = d.neg()
		}
		consider(t, n)
	}
	raySphere(g.a, g.rA)
	raySphere(g.b, g.rB)

	if !hit {
		return RaycastHit{}, false
	}
	dist := float32(bestT)
	return RaycastHit{
		ChildIndex:    -1,
		MaterialIndex: -1,
		T:             clamp32(dist/ray.MaxDist, 0, 1),
		Distance:      dist,
		Point:         ray.Origin.Add(dir.Scale(dist)),
		Normal:        bestN.vec3().Norm(),
	}, true
}

// RaycastTaperedCylinder tests ray against tapered cylinder c (including exact
// cones where RadiusA or RadiusB is 0), its slanted side, and its flat caps. A
// ray that starts inside c hits at T 0 with Normal facing back along the ray.
func RaycastTaperedCylinder(ray Ray, c TaperedCylinder) (RaycastHit, bool) {
	return raycastTaperedCylinderOpt(ray, c, true)
}

func raycastTaperedCylinderOpt(ray Ray, c TaperedCylinder, hitFromInside bool) (RaycastHit, bool) {
	if ray.MaxDist <= 0 || !isFinite32(ray.MaxDist) || !isFiniteVec(ray.Origin) || !isFiniteVec(ray.Dir) {
		return RaycastHit{}, false
	}
	g := analyzeTaperedCylinder(c)
	if !g.valid {
		return RaycastHit{}, false
	}
	dir := ray.Dir.Norm()
	if dir.LenSq() == 0 {
		return RaycastHit{}, false
	}
	if taperedCylinderContainsPoint(c, ray.Origin) {
		if !hitFromInside {
			return RaycastHit{}, false
		}
		return RaycastHit{
			ChildIndex:    -1,
			MaterialIndex: -1,
			T:             0,
			Distance:      0,
			Point:         ray.Origin,
			Normal:        dir.Neg(),
		}, true
	}

	o := toDV(ray.Origin).sub(g.a)
	d := toDV(dir)
	ou, du := o.dot(g.u), d.dot(g.u)
	op, dp := o.sub(g.u.scale(ou)), d.sub(g.u.scale(du))

	bestT := float64(ray.MaxDist)
	var bestN dv
	hit := false

	consider := func(t float64, n dv) {
		if t < 0 || t > bestT {
			return
		}
		if n.dot(d) > 1e-12 {
			return
		}
		if !hit || t < bestT {
			bestT = t
			bestN = n
			hit = true
		}
	}

	// 1. Flat cap A (z = 0, outward normal -u) when rA > 0 and ray approaches from z < 0.
	if g.rA > 0 && du > 1e-15 {
		t := -ou / du
		if t >= 0 && t <= bestT {
			p := op.add(dp.scale(t))
			if p.lenSq() <= float64(g.rA*g.rA)*(1+1e-12) {
				consider(t, g.u.neg())
			}
		}
	}

	// 2. Flat cap B (z = h, outward normal +u) when rB > 0 and ray approaches from z > h.
	if g.rB > 0 && du < -1e-15 {
		t := (g.h - ou) / du
		if t >= 0 && t <= bestT {
			p := op.add(dp.scale(t))
			if p.lenSq() <= float64(g.rB*g.rB)*(1+1e-12) {
				consider(t, g.u)
			}
		}
	}

	// 3. Conical lateral wall for z in [0, h].
	slope := (g.rB - g.rA) / g.h
	R0 := g.rA + float64(slope*ou)
	R1 := float64(slope * du)
	qa := dp.lenSq() - float64(R1*R1)
	qb := op.dot(dp) - float64(R0*R1)
	qc := op.lenSq() - float64(R0*R0)

	testSideT := func(t float64) {
		if t < 0 || t > bestT {
			return
		}
		z := ou + float64(t*du)
		epsZ := float64(1e-9 * (1 + g.h))
		if z < -epsZ || z > g.h+epsZ {
			return
		}
		rAt := R0 + float64(R1*t)
		if rAt < -float64(1e-9*(1+max(g.rA, g.rB))) {
			return
		}
		p := op.add(dp.scale(t))
		var n dv
		epsApex := float64(1e-6 * (1 + g.h))
		if pl := p.length(); pl > 1e-12 {
			n = p.scale(g.cosBeta / pl).add(g.u.scale(g.sinBeta))
		} else if g.rB == 0 && z >= g.h-epsApex {
			n = g.u
		} else if g.rA == 0 && z <= epsApex {
			n = g.u.neg()
		} else {
			return
		}
		consider(t, n.norm())
	}

	if math.Abs(qa) <= 1e-15 {
		if math.Abs(qb) > 1e-15 {
			testSideT(-qc / (2 * qb))
		}
	} else {
		disc := float64(qb*qb) - float64(qa*qc)
		scaleD := float64(qb*qb) + math.Abs(float64(qa*qc))
		if disc < 0 && disc >= -1e-12*scaleD {
			disc = 0
		}
		if disc >= 0 {
			sq := math.Sqrt(disc)
			var q float64
			if qb >= 0 {
				q = -(qb + sq)
			} else {
				q = -(qb - sq)
			}
			if math.Abs(q) > 1e-300 {
				testSideT(q / qa)
				testSideT(qc / q)
			} else {
				testSideT((-qb - sq) / qa)
				testSideT((-qb + sq) / qa)
			}
		}
	}

	// Exact apex hit for a ray aimed straight down the cone axis.
	if g.rB == 0 && du < -1e-15 {
		t := (g.h - ou) / du
		if t >= 0 && t <= bestT && op.add(dp.scale(t)).length() <= 1e-9*(1+g.h) {
			consider(t, g.u)
		}
	}
	if g.rA == 0 && du > 1e-15 {
		t := -ou / du
		if t >= 0 && t <= bestT && op.add(dp.scale(t)).length() <= 1e-9*(1+g.h) {
			consider(t, g.u.neg())
		}
	}

	if !hit {
		return RaycastHit{}, false
	}
	dist := float32(bestT)
	return RaycastHit{
		ChildIndex:    -1,
		MaterialIndex: -1,
		T:             clamp32(dist/ray.MaxDist, 0, 1),
		Distance:      dist,
		Point:         ray.Origin.Add(dir.Scale(dist)),
		Normal:        bestN.vec3().Norm(),
	}, true
}

// --- Wireframe Edges ---

// TaperedCapsuleEdges returns wireframe line segments for tapered capsule c.
// Swallowed or degenerate capsules reduce to SphereEdges; invalid tapered
// capsules return nil. Non-positive segments default to 24 (minimum 4).
func TaperedCapsuleEdges(c TaperedCapsule, segments int) [][2]Vec3 {
	g := analyzeTaperedCapsule(c)
	if !g.valid {
		return nil
	}
	if segments <= 0 {
		segments = defaultSphereSegments
	} else if segments < 4 {
		segments = 4
	}
	if g.sphere {
		return SphereEdges(Sphere{Center: g.sphC.vec3(), Radius: float32(g.sphR)}, segments)
	}
	axis := g.u.vec3()
	u, v := orthoBasis(axis)
	cA := g.a.add(g.u.scale(g.zA)).vec3()
	cB := g.a.add(g.u.scale(g.zB)).vec3()
	rA, rB := float32(g.rhoA), float32(g.rhoB)

	arcSteps := max(segments/2, 2)
	edges := make([][2]Vec3, 0, 2*segments+4+4*arcSteps)
	if rA > 0 {
		edges = appendCircleEdges(edges, cA, u, v, rA, segments)
	}
	if rB > 0 {
		edges = appendCircleEdges(edges, cB, u, v, rB, segments)
	}
	// Four tangent rails connecting the two tangency circles.
	for _, dir := range [4]Vec3{u, u.Neg(), v, v.Neg()} {
		edges = append(edges, [2]Vec3{cA.Add(dir.Scale(rA)), cB.Add(dir.Scale(rB))})
	}
	// Four spherical cap meridian arcs on cap A and cap B.
	appendCapArc := func(center, radial, pole Vec3, radius float64, startAngle, endAngle float64) {
		if radius <= 0 {
			return
		}
		step := (endAngle - startAngle) / float64(arcSteps)
		pt := func(ang float64) Vec3 {
			sn, cs := detmath.Sincos(ang)
			return center.Add(radial.Scale(float32(radius * cs))).Add(pole.Scale(float32(radius * sn)))
		}
		prev := pt(startAngle)
		for i := 1; i <= arcSteps; i++ {
			cur := pt(startAngle + float64(step*float64(i)))
			edges = append(edges, [2]Vec3{prev, cur})
			prev = cur
		}
	}
	// On sphere B: angle alpha from equatorial plane toward +axis: tangency is at sin(alpha) = sinA.
	alpha := detmath.Atan2(g.sinA, g.cosA)
	// Cap B goes from tangency (alpha) over pole (+pi/2) to opposite tangency (pi - alpha).
	appendCapArc(c.B, u, axis, g.rB, alpha, math.Pi-alpha)
	appendCapArc(c.B, v, axis, g.rB, alpha, math.Pi-alpha)
	// Cap A goes from tangency (-alpha along -axis) over pole (-axis) to opposite tangency.
	negAxis := axis.Neg()
	appendCapArc(c.A, u, negAxis, g.rA, -alpha, math.Pi+alpha)
	appendCapArc(c.A, v, negAxis, g.rA, -alpha, math.Pi+alpha)
	return edges
}

// TaperedCylinderEdges returns wireframe line segments for tapered cylinder c:
// a ring around each positive-radius cap and four rails along its slanted side.
// Invalid tapered cylinders return nil; non-positive segments default to 24
// (minimum 4).
func TaperedCylinderEdges(c TaperedCylinder, segments int) [][2]Vec3 {
	g := analyzeTaperedCylinder(c)
	if !g.valid {
		return nil
	}
	if segments <= 0 {
		segments = defaultSphereSegments
	} else if segments < 4 {
		segments = 4
	}
	u, v := orthoBasis(g.u.vec3())
	rA, rB := float32(g.rA), float32(g.rB)
	edges := make([][2]Vec3, 0, 2*segments+4)
	if rA > 0 {
		edges = appendCircleEdges(edges, c.A, u, v, rA, segments)
	}
	if rB > 0 {
		edges = appendCircleEdges(edges, c.B, u, v, rB, segments)
	}
	for _, dir := range [4]Vec3{u, u.Neg(), v, v.Neg()} {
		edges = append(edges, [2]Vec3{c.A.Add(dir.Scale(rA)), c.B.Add(dir.Scale(rB))})
	}
	return edges
}
