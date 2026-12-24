package math3d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func allEulerOrders() []math3d.EulerOrder {
	return []math3d.EulerOrder{
		math3d.EulerXYZ,
		math3d.EulerYXZ,
		math3d.EulerZXY,
		math3d.EulerZYX,
		math3d.EulerYZX,
		math3d.EulerXZY,
	}
}

func explicitEulerMat4(e math3d.Euler) math3d.Mat4 {
	rx := math3d.RotateX(e.X)
	ry := math3d.RotateY(e.Y)
	rz := math3d.RotateZ(e.Z)
	switch e.Order {
	case math3d.EulerYXZ:
		return ry.Mul(rx).Mul(rz)
	case math3d.EulerZXY:
		return rz.Mul(rx).Mul(ry)
	case math3d.EulerZYX:
		return rz.Mul(ry).Mul(rx)
	case math3d.EulerYZX:
		return ry.Mul(rz).Mul(rx)
	case math3d.EulerXZY:
		return rx.Mul(rz).Mul(ry)
	default:
		return rx.Mul(ry).Mul(rz)
	}
}

func explicitEulerQuat(e math3d.Euler) math3d.Quat {
	qx := math3d.QuatFromAxisAngle(math3d.Vec3UnitX(), e.X)
	qy := math3d.QuatFromAxisAngle(math3d.Vec3UnitY(), e.Y)
	qz := math3d.QuatFromAxisAngle(math3d.Vec3UnitZ(), e.Z)
	switch e.Order {
	case math3d.EulerYXZ:
		return qy.Mul(qx).Mul(qz)
	case math3d.EulerZXY:
		return qz.Mul(qx).Mul(qy)
	case math3d.EulerZYX:
		return qz.Mul(qy).Mul(qx)
	case math3d.EulerYZX:
		return qy.Mul(qz).Mul(qx)
	case math3d.EulerXZY:
		return qx.Mul(qz).Mul(qy)
	default:
		return qx.Mul(qy).Mul(qz)
	}
}

func TestEulerOrderStringAndMethods(t *testing.T) {
	want := map[math3d.EulerOrder]string{
		math3d.EulerXYZ: "XYZ",
		math3d.EulerYXZ: "YXZ",
		math3d.EulerZXY: "ZXY",
		math3d.EulerZYX: "ZYX",
		math3d.EulerYZX: "YZX",
		math3d.EulerXZY: "XZY",
	}
	for o, s := range want {
		if got := o.String(); got != s {
			t.Fatalf("%d.String() = %q, want %q", o, got, s)
		}
	}
	if got := math3d.EulerOrder(99).String(); got != "EulerOrder(99)" {
		t.Fatalf("unknown order String() = %q, want EulerOrder(99)", got)
	}

	e := math3d.Euler{X: 0.3, Y: -0.5, Z: 0.7, Order: math3d.EulerZXY}
	if !e.ApproxEqual(math3d.Euler{X: 0.3, Y: -0.5, Z: 0.7, Order: math3d.EulerZXY}, 1e-6) {
		t.Fatalf("ApproxEqual identical Euler failed")
	}
	if e.ApproxEqual(math3d.Euler{X: 0.3, Y: -0.5, Z: 0.7, Order: math3d.EulerXYZ}, 1e-6) {
		t.Fatalf("ApproxEqual should reject differing Order")
	}
	if !e.ToQuat().ApproxEqual(math3d.QuatFromEulerOrder(e), 1e-6) {
		t.Fatalf("Euler.ToQuat mismatch")
	}
	if !e.ToMat4().ApproxEqual(math3d.Mat4FromEulerOrder(e), 1e-6) {
		t.Fatalf("Euler.ToMat4 mismatch")
	}
}

func TestEulerAllSixOrdersMat4QuatAndGimbalLock(t *testing.T) {
	const halfPi = float32(math.Pi / 2)
	const nearPole = halfPi - 1e-3

	// General angles, near-pole angles, and exact ±90° gimbal lock angles on every axis.
	angleSets := [][3]float32{
		{0, 0, 0},
		{0.35, -0.72, 1.15},
		{-1.2, 0.85, -2.3},
		{2.4, -0.4, 1.9},
		{halfPi, 0.4, -0.8},
		{-halfPi, -0.6, 1.1},
		{0.5, halfPi, -0.9},
		{-0.7, -halfPi, 0.3},
		{0.4, -0.6, halfPi},
		{-1.1, 0.8, -halfPi},
		{nearPole, 0.5, -0.7},
		{-nearPole, 0.5, -0.7},
		{0.5, nearPole, -0.7},
		{0.5, -nearPole, -0.7},
		{0.5, -0.7, nearPole},
		{0.5, -0.7, -nearPole},
		{halfPi, halfPi, 0},
		{-halfPi, 0, halfPi},
	}

	probe := math3d.Vec3{X: 1.3, Y: -2.1, Z: 0.7}

	for _, order := range allEulerOrders() {
		t.Run(order.String(), func(t *testing.T) {
			for _, ang := range angleSets {
				e := math3d.Euler{X: ang[0], Y: ang[1], Z: ang[2], Order: order}

				q := math3d.QuatFromEulerOrder(e)
				qRef := explicitEulerQuat(e)
				if !q.ApproxEqual(qRef, eps) {
					t.Fatalf("angles=%v: QuatFromEulerOrder=%v != axis-angle %v", ang, q, qRef)
				}

				m := math3d.Mat4FromEulerOrder(e)
				mRef := explicitEulerMat4(e)
				if !m.ApproxEqual(mRef, eps) {
					t.Fatalf("angles=%v: Mat4FromEulerOrder=%v != explicit %v", ang, m, mRef)
				}
				if !q.ToMat4().ApproxEqual(m, eps) {
					t.Fatalf("angles=%v: Quat.ToMat4 != Mat4FromEulerOrder", ang)
				}

				// Quat -> Euler -> Quat round-trip must preserve the rotation.
				extracted := q.ToEulerOrder(order)
				if extracted.Order != order {
					t.Fatalf("ToEulerOrder Order = %v, want %v", extracted.Order, order)
				}
				qRound := math3d.QuatFromEulerOrder(extracted)
				if !qRound.ApproxEqual(q, eps) {
					t.Fatalf("angles=%v: Quat -> Euler(%v) -> Quat(%v) != %v", ang, extracted, qRound, q)
				}
				mRound := math3d.Mat4FromEulerOrder(extracted)
				if !mRound.ApproxEqual(m, eps) {
					t.Fatalf("angles=%v: Mat4 round-trip mismatch", ang)
				}
				if !qRound.RotateVec3(probe).ApproxEqual(m.TransformDir(probe), eps) {
					t.Fatalf("angles=%v: rotated probe mismatch", ang)
				}
			}
		})
	}

	// Exact ±90° gimbal-lock quaternions (dyadic/integer components so float64
	// matrix entries hit hypot == 0 <= 1e-12, executing every else branch) with
	// a non-zero outer rotation (2*atan2(3, 4) ≈ 73.74°).
	exactLocks := []struct {
		order math3d.EulerOrder
		sign  string
		q     math3d.Quat
		zero  func(math3d.Euler) float32
		outer func(math3d.Euler) float32
	}{
		{math3d.EulerXYZ, "+90", math3d.Quat{X: 3, Y: 4, Z: 3, W: 4}, func(e math3d.Euler) float32 { return e.Z }, func(e math3d.Euler) float32 { return e.X }},
		{math3d.EulerXYZ, "-90", math3d.Quat{X: 3, Y: -4, Z: -3, W: 4}, func(e math3d.Euler) float32 { return e.Z }, func(e math3d.Euler) float32 { return e.X }},
		{math3d.EulerYXZ, "+90", math3d.Quat{X: 4, Y: 3, Z: -3, W: 4}, func(e math3d.Euler) float32 { return e.Z }, func(e math3d.Euler) float32 { return e.Y }},
		{math3d.EulerYXZ, "-90", math3d.Quat{X: -4, Y: 3, Z: 3, W: 4}, func(e math3d.Euler) float32 { return e.Z }, func(e math3d.Euler) float32 { return e.Y }},
		{math3d.EulerZXY, "+90", math3d.Quat{X: 4, Y: 3, Z: 3, W: 4}, func(e math3d.Euler) float32 { return e.Y }, func(e math3d.Euler) float32 { return e.Z }},
		{math3d.EulerZXY, "-90", math3d.Quat{X: -4, Y: -3, Z: 3, W: 4}, func(e math3d.Euler) float32 { return e.Y }, func(e math3d.Euler) float32 { return e.Z }},
		{math3d.EulerZYX, "+90", math3d.Quat{X: -3, Y: 4, Z: 3, W: 4}, func(e math3d.Euler) float32 { return e.X }, func(e math3d.Euler) float32 { return e.Z }},
		{math3d.EulerZYX, "-90", math3d.Quat{X: 3, Y: -4, Z: 3, W: 4}, func(e math3d.Euler) float32 { return e.X }, func(e math3d.Euler) float32 { return e.Z }},
		{math3d.EulerYZX, "+90", math3d.Quat{X: 3, Y: 3, Z: 4, W: 4}, func(e math3d.Euler) float32 { return e.X }, func(e math3d.Euler) float32 { return e.Y }},
		{math3d.EulerYZX, "-90", math3d.Quat{X: -3, Y: 3, Z: -4, W: 4}, func(e math3d.Euler) float32 { return e.X }, func(e math3d.Euler) float32 { return e.Y }},
		{math3d.EulerXZY, "+90", math3d.Quat{X: 3, Y: -3, Z: 4, W: 4}, func(e math3d.Euler) float32 { return e.Y }, func(e math3d.Euler) float32 { return e.X }},
		{math3d.EulerXZY, "-90", math3d.Quat{X: 3, Y: 3, Z: -4, W: 4}, func(e math3d.Euler) float32 { return e.Y }, func(e math3d.Euler) float32 { return e.X }},
	}
	wantOuter := float32(2 * math.Atan2(3, 4))
	for _, tc := range exactLocks {
		t.Run("exactLock_"+tc.order.String()+"_"+tc.sign, func(t *testing.T) {
			qUnit := tc.q.Norm()
			extracted := tc.q.ToEulerOrder(tc.order)
			if tc.zero(extracted) != 0 {
				t.Fatalf("expected folded third angle to be 0 at exact lock, got %+v", extracted)
			}
			if !math3d.ApproxEqual(tc.outer(extracted), wantOuter, eps) {
				t.Fatalf("outer angle = %v, want %v (extracted=%+v)", tc.outer(extracted), wantOuter, extracted)
			}
			if !math3d.QuatFromEulerOrder(extracted).ApproxEqual(qUnit, eps) {
				t.Fatalf("exact lock round-trip failed: %+v -> %v, want %v", extracted, math3d.QuatFromEulerOrder(extracted), qUnit)
			}
			if !math3d.Mat4FromEulerOrder(extracted).ApproxEqual(qUnit.ToMat4(), eps) {
				t.Fatalf("exact lock Mat4 mismatch for %+v", extracted)
			}
		})
	}

	// Verify exact consistency with legacy QuatFromEuler/ToEuler (YXZ) and QuatFromEulerXYZ/ToEulerXYZ (XYZ).
	pitch, yaw, roll := float32(0.42), float32(-1.13), float32(0.67)
	qYXZLegacy := math3d.QuatFromEuler(pitch, yaw, roll)
	qYXZOrder := math3d.QuatFromEulerOrder(math3d.Euler{X: pitch, Y: yaw, Z: roll, Order: math3d.EulerYXZ})
	if !qYXZLegacy.ApproxEqual(qYXZOrder, 1e-6) {
		t.Fatalf("EulerYXZ differs from QuatFromEuler")
	}
	lp, ly, lr := qYXZLegacy.ToEuler()
	eYXZ := qYXZLegacy.ToEulerOrder(math3d.EulerYXZ)
	if !eYXZ.ApproxEqual(math3d.Euler{X: lp, Y: ly, Z: lr, Order: math3d.EulerYXZ}, 1e-6) {
		t.Fatalf("ToEulerOrder(YXZ)=%v != ToEuler(%v,%v,%v)", eYXZ, lp, ly, lr)
	}

	qXYZLegacy := math3d.QuatFromEulerXYZ(0.31, -0.88, 1.05)
	qXYZOrder := math3d.QuatFromEulerOrder(math3d.Euler{X: 0.31, Y: -0.88, Z: 1.05, Order: math3d.EulerXYZ})
	if !qXYZLegacy.ApproxEqual(qXYZOrder, 1e-6) {
		t.Fatalf("EulerXYZ differs from QuatFromEulerXYZ")
	}
	lx, ly2, lz := qXYZLegacy.ToEulerXYZ()
	eXYZ := qXYZLegacy.ToEulerOrder(math3d.EulerXYZ)
	if !eXYZ.ApproxEqual(math3d.Euler{X: lx, Y: ly2, Z: lz, Order: math3d.EulerXYZ}, 1e-6) {
		t.Fatalf("ToEulerOrder(XYZ)=%v != ToEulerXYZ(%v,%v,%v)", eXYZ, lx, ly2, lz)
	}

	// Unknown order falls back to EulerXYZ.
	eUnknown := math3d.Euler{X: 0.31, Y: -0.88, Z: 1.05, Order: math3d.EulerOrder(42)}
	if !math3d.QuatFromEulerOrder(eUnknown).ApproxEqual(qXYZOrder, 1e-6) {
		t.Fatalf("unknown order QuatFromEulerOrder should default to XYZ")
	}
	if !math3d.Mat4FromEulerOrder(eUnknown).ApproxEqual(math3d.Mat4FromEulerOrder(math3d.Euler{X: 0.31, Y: -0.88, Z: 1.05, Order: math3d.EulerXYZ}), 1e-6) {
		t.Fatalf("unknown order Mat4FromEulerOrder should default to XYZ")
	}
	if got := qXYZOrder.ToEulerOrder(math3d.EulerOrder(42)); got.Order != math3d.EulerXYZ || !got.ApproxEqual(eXYZ, 1e-6) {
		t.Fatalf("unknown order ToEulerOrder = %v, want %v", got, eXYZ)
	}
}

func TestQuatFromUnitVectorsAndAngleRotateTowards(t *testing.T) {
	cases := []struct {
		name string
		from math3d.Vec3
		to   math3d.Vec3
	}{
		{"parallel_x", math3d.Vec3UnitX(), math3d.Vec3UnitX()},
		{"parallel_scaled", math3d.Vec3{X: 2, Y: 4, Z: -2}, math3d.Vec3{X: 1, Y: 2, Z: -1}},
		{"orthogonal_xy", math3d.Vec3UnitX(), math3d.Vec3UnitY()},
		{"orthogonal_yz", math3d.Vec3UnitY(), math3d.Vec3UnitZ()},
		{"general", math3d.Vec3{X: 1, Y: 2, Z: 3}, math3d.Vec3{X: -2, Y: 1, Z: 4}},
		{"antiparallel_x", math3d.Vec3UnitX(), math3d.Vec3UnitX().Neg()},
		{"antiparallel_y", math3d.Vec3UnitY(), math3d.Vec3UnitY().Neg()},
		{"antiparallel_z", math3d.Vec3UnitZ(), math3d.Vec3UnitZ().Neg()},
		{"antiparallel_diag", math3d.Vec3{X: 1, Y: 2, Z: 3}, math3d.Vec3{X: -1, Y: -2, Z: -3}},
		{"nearly_antiparallel", math3d.Vec3{X: 1, Y: 0, Z: 0}, math3d.Vec3{X: -1, Y: 1e-4, Z: 0}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q := math3d.QuatFromUnitVectors(tc.from, tc.to)
			if !math3d.ApproxEqual(q.Len(), 1, eps) {
				t.Fatalf("non-unit quat: len=%v", q.Len())
			}
			got := q.RotateVec3(tc.from.Norm())
			want := tc.to.Norm()
			if !got.ApproxEqual(want, 1e-5) {
				t.Fatalf("RotateVec3(%v) = %v, want %v (q=%v)", tc.from.Norm(), got, want, q)
			}
		})
	}

	if q := math3d.QuatFromUnitVectors(math3d.Vec3Zero(), math3d.Vec3UnitX()); !q.ApproxEqual(math3d.QuatIdentity(), eps) {
		t.Fatalf("zero from should return identity, got %v", q)
	}
	if q := math3d.QuatFromUnitVectors(math3d.Vec3UnitX(), math3d.Vec3Zero()); !q.ApproxEqual(math3d.QuatIdentity(), eps) {
		t.Fatalf("zero to should return identity, got %v", q)
	}

	// AngleTo and RotateTowards.
	q0 := math3d.QuatIdentity()
	q90 := math3d.QuatFromAxisAngle(math3d.Vec3Up(), math3d.DegToRad(90))
	qNeg90 := math3d.Quat{X: -q90.X, Y: -q90.Y, Z: -q90.Z, W: -q90.W}
	if got := q90.AngleTo(qNeg90); !math3d.ApproxEqual(got, 0, eps) {
		t.Fatalf("AngleTo(-q) = %v, want 0", got)
	}
	if got := q0.AngleTo(q90); !math3d.ApproxEqual(got, math.Pi/2, eps) {
		t.Fatalf("AngleTo(90deg) = %v, want pi/2", got)
	}
	qTiny := math3d.QuatFromAxisAngle(math3d.Vec3UnitX(), 1e-4)
	if got := q0.AngleTo(qTiny); !math3d.ApproxEqual(got, 1e-4, 1e-6) {
		t.Fatalf("AngleTo(tiny) = %v, want 1e-4", got)
	}
	q180 := math3d.QuatFromAxisAngle(math3d.Vec3UnitZ(), math.Pi)
	if got := q0.AngleTo(q180); !math3d.ApproxEqual(got, math.Pi, eps) {
		t.Fatalf("AngleTo(180deg) = %v, want pi", got)
	}

	step := q0.RotateTowards(qNeg90, math3d.DegToRad(30))
	if !math3d.ApproxEqual(q0.AngleTo(step), math3d.DegToRad(30), eps) {
		t.Fatalf("RotateTowards angle from start = %v, want 30deg", math3d.RadToDeg(q0.AngleTo(step)))
	}
	if !math3d.ApproxEqual(step.AngleTo(q90), math3d.DegToRad(60), eps) {
		t.Fatalf("RotateTowards angle to target = %v, want 60deg", math3d.RadToDeg(step.AngleTo(q90)))
	}
	if done := q0.RotateTowards(q90, math3d.DegToRad(120)); !done.ApproxEqual(q90, eps) {
		t.Fatalf("RotateTowards overshoot = %v, want %v", done, q90)
	}
	if zeroStep := q0.RotateTowards(q90, 0); !zeroStep.ApproxEqual(q0, eps) {
		t.Fatalf("RotateTowards(0) = %v, want %v", zeroStep, q0)
	}
}

func TestVec3QueryHelpers(t *testing.T) {
	if got := math3d.Vec3UnitX().AngleTo(math3d.Vec3UnitY()); !math3d.ApproxEqual(got, math.Pi/2, eps) {
		t.Fatalf("AngleTo orthogonal = %v", got)
	}
	if got := math3d.Vec3UnitX().AngleTo(math3d.Vec3{X: -3}); !math3d.ApproxEqual(got, math.Pi, eps) {
		t.Fatalf("AngleTo antiparallel = %v", got)
	}
	if got := math3d.Vec3UnitX().AngleTo(math3d.Vec3{X: 5}); !math3d.ApproxEqual(got, 0, eps) {
		t.Fatalf("AngleTo parallel = %v", got)
	}
	if got := math3d.Vec3Zero().AngleTo(math3d.Vec3UnitX()); got != 0 {
		t.Fatalf("AngleTo zero = %v, want 0", got)
	}

	v := math3d.Vec3{X: 3, Y: 4, Z: 5}
	if got := v.ProjectOnVector(math3d.Vec3{X: 0, Y: 2, Z: 0}); !got.ApproxEqual(math3d.Vec3{Y: 4}, eps) {
		t.Fatalf("ProjectOnVector = %v, want (0,4,0)", got)
	}
	if got := v.ProjectOnVector(math3d.Vec3Zero()); got != math3d.Vec3Zero() {
		t.Fatalf("ProjectOnVector(zero) = %v, want zero", got)
	}
	if got := v.ProjectOnPlane(math3d.Vec3{Y: 3}); !got.ApproxEqual(math3d.Vec3{X: 3, Z: 5}, eps) {
		t.Fatalf("ProjectOnPlane = %v, want (3,0,5)", got)
	}
	if got := v.ProjectOnPlane(math3d.Vec3Zero()); got != v {
		t.Fatalf("ProjectOnPlane(zero) = %v, want %v", got, v)
	}

	incident := math3d.Vec3{X: 1, Y: -2, Z: 0}
	if got := incident.Reflect(math3d.Vec3Up()); !got.ApproxEqual(math3d.Vec3{X: 1, Y: 2, Z: 0}, eps) {
		t.Fatalf("Reflect(unit) = %v, want (1,2,0)", got)
	}
	if got := incident.Reflect(math3d.Vec3{Y: 5}); !got.ApproxEqual(math3d.Vec3{X: 1, Y: 2, Z: 0}, eps) {
		t.Fatalf("Reflect(scaled) = %v, want (1,2,0)", got)
	}
	if got := incident.Reflect(math3d.Vec3Zero()); got != incident {
		t.Fatalf("Reflect(zero) = %v, want %v", got, incident)
	}
}

func TestTriangleQueries(t *testing.T) {
	tri := math3d.Triangle{
		A: math3d.Vec3{X: 0, Y: 0, Z: 0},
		B: math3d.Vec3{X: 4, Y: 0, Z: 0},
		C: math3d.Vec3{X: 0, Y: 3, Z: 0},
	}

	if !tri.Normal().ApproxEqual(math3d.Vec3UnitZ(), eps) {
		t.Fatalf("Normal = %v, want +Z", tri.Normal())
	}
	if !math3d.ApproxEqual(tri.Area(), 6, eps) {
		t.Fatalf("Area = %v, want 6", tri.Area())
	}
	if !tri.Midpoint().ApproxEqual(math3d.Vec3{X: 4.0 / 3.0, Y: 1, Z: 0}, eps) {
		t.Fatalf("Midpoint = %v", tri.Midpoint())
	}
	if !tri.IsFrontFacing(math3d.Vec3Forward()) {
		t.Fatalf("ray down -Z should see +Z front face")
	}
	if tri.IsFrontFacing(math3d.Vec3UnitZ()) {
		t.Fatalf("ray down +Z should not see +Z front face")
	}
	if tri.IsFrontFacing(math3d.Vec3UnitX()) {
		t.Fatalf("grazing ray should not be front-facing")
	}

	// Barycentric coordinates: vertices, edges, interior, exterior, off-plane.
	baryCases := []struct {
		name     string
		p        math3d.Vec3
		wantBary math3d.Vec3
		contains bool
	}{
		{"vertexA", tri.A, math3d.Vec3{X: 1, Y: 0, Z: 0}, true},
		{"vertexB", tri.B, math3d.Vec3{X: 0, Y: 1, Z: 0}, true},
		{"vertexC", tri.C, math3d.Vec3{X: 0, Y: 0, Z: 1}, true},
		{"edgeAB", math3d.Vec3{X: 2, Y: 0, Z: 0}, math3d.Vec3{X: 0.5, Y: 0.5, Z: 0}, true},
		{"edgeBC", math3d.Vec3{X: 2, Y: 1.5, Z: 0}, math3d.Vec3{X: 0, Y: 0.5, Z: 0.5}, true},
		{"edgeCA", math3d.Vec3{X: 0, Y: 1.5, Z: 0}, math3d.Vec3{X: 0.5, Y: 0, Z: 0.5}, true},
		{"centroid", tri.Midpoint(), math3d.Vec3{X: 1.0 / 3.0, Y: 1.0 / 3.0, Z: 1.0 / 3.0}, true},
		{"offPlaneProjectedInside", math3d.Vec3{X: 1, Y: 1, Z: 5}, math3d.Vec3{X: 1 - 0.25 - 1.0/3.0, Y: 0.25, Z: 1.0 / 3.0}, true},
		{"outside", math3d.Vec3{X: 3, Y: 3, Z: 0}, math3d.Vec3{X: -0.75, Y: 0.75, Z: 1}, false},
	}
	for _, tc := range baryCases {
		b, ok := tri.Barycoord(tc.p)
		if !ok {
			t.Fatalf("%s: Barycoord returned ok=false", tc.name)
		}
		if !b.ApproxEqual(tc.wantBary, eps) {
			t.Fatalf("%s: Barycoord = %v, want %v", tc.name, b, tc.wantBary)
		}
		if got := tri.ContainsPoint(tc.p); got != tc.contains {
			t.Fatalf("%s: ContainsPoint = %v, want %v", tc.name, got, tc.contains)
		}
	}

	// ClosestPoint across all 7 Voronoi regions (interior, 3 edges, 3 vertices) + off-plane.
	closestCases := []struct {
		name string
		p    math3d.Vec3
		want math3d.Vec3
	}{
		{"interior", math3d.Vec3{X: 1, Y: 1, Z: 4}, math3d.Vec3{X: 1, Y: 1, Z: 0}},
		{"vertexA", math3d.Vec3{X: -2, Y: -3, Z: 5}, tri.A},
		{"vertexB", math3d.Vec3{X: 6, Y: -1, Z: -2}, tri.B},
		{"vertexC", math3d.Vec3{X: -1, Y: 5, Z: 3}, tri.C},
		{"edgeAB", math3d.Vec3{X: 2, Y: -4, Z: 2}, math3d.Vec3{X: 2, Y: 0, Z: 0}},
		{"edgeAC", math3d.Vec3{X: -3, Y: 1.5, Z: -1}, math3d.Vec3{X: 0, Y: 1.5, Z: 0}},
		{"edgeBC", math3d.Vec3{X: 4, Y: 3, Z: 7}, math3d.Vec3{X: 2.56, Y: 1.08, Z: 0}},
	}
	for _, tc := range closestCases {
		got := tri.ClosestPoint(tc.p)
		if !got.ApproxEqual(tc.want, eps) {
			t.Fatalf("ClosestPoint(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}

	// Degenerate (collinear) triangle.
	degen := math3d.Triangle{
		A: math3d.Vec3{X: 0},
		B: math3d.Vec3{X: 2},
		C: math3d.Vec3{X: 1},
	}
	if _, ok := degen.Barycoord(math3d.Vec3{X: 0.5}); ok {
		t.Fatalf("degenerate triangle Barycoord should return false")
	}
	if degen.ContainsPoint(math3d.Vec3{X: 0.5}) {
		t.Fatalf("degenerate triangle ContainsPoint should return false")
	}
	if got := degen.ClosestPoint(math3d.Vec3{X: 1.5, Y: 2}); !got.ApproxEqual(math3d.Vec3{X: 1.5}, eps) {
		t.Fatalf("degenerate ClosestPoint = %v, want (1.5,0,0)", got)
	}
	pointTri := math3d.Triangle{A: math3d.Vec3{X: 1, Y: 2, Z: 3}, B: math3d.Vec3{X: 1, Y: 2, Z: 3}, C: math3d.Vec3{X: 1, Y: 2, Z: 3}}
	if got := pointTri.ClosestPoint(math3d.Vec3{X: 5}); got != pointTri.A {
		t.Fatalf("point triangle ClosestPoint = %v, want %v", got, pointTri.A)
	}

	// Degenerate triangles with two coincident vertices must still project onto the remaining non-zero edge.
	coincidentCases := []struct {
		name string
		tri  math3d.Triangle
		p    math3d.Vec3
		want math3d.Vec3
	}{
		{"A==B_edge", math3d.Triangle{A: math3d.Vec3Zero(), B: math3d.Vec3Zero(), C: math3d.Vec3{Y: 4}}, math3d.Vec3{X: 2, Y: 2}, math3d.Vec3{Y: 2}},
		{"A==B_vertexC", math3d.Triangle{A: math3d.Vec3Zero(), B: math3d.Vec3Zero(), C: math3d.Vec3{Y: 4}}, math3d.Vec3{X: 2, Y: 7}, math3d.Vec3{Y: 4}},
		{"A==C_edge", math3d.Triangle{A: math3d.Vec3Zero(), B: math3d.Vec3{X: 4}, C: math3d.Vec3Zero()}, math3d.Vec3{X: 2, Y: 3}, math3d.Vec3{X: 2}},
		{"A==C_vertexB", math3d.Triangle{A: math3d.Vec3Zero(), B: math3d.Vec3{X: 4}, C: math3d.Vec3Zero()}, math3d.Vec3{X: 7, Y: 1}, math3d.Vec3{X: 4}},
		{"B==C_edge", math3d.Triangle{A: math3d.Vec3Zero(), B: math3d.Vec3{Z: 4}, C: math3d.Vec3{Z: 4}}, math3d.Vec3{X: 1, Z: 3}, math3d.Vec3{Z: 3}},
		{"B==C_vertexBC", math3d.Triangle{A: math3d.Vec3Zero(), B: math3d.Vec3{Z: 4}, C: math3d.Vec3{Z: 4}}, math3d.Vec3{X: 1, Z: 9}, math3d.Vec3{Z: 4}},
	}
	for _, tc := range coincidentCases {
		if got := tc.tri.ClosestPoint(tc.p); !got.ApproxEqual(tc.want, eps) {
			t.Fatalf("ClosestPoint(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestLine3Queries(t *testing.T) {
	line := math3d.Line3{
		Start: math3d.Vec3{X: 1, Y: 0, Z: 0},
		End:   math3d.Vec3{X: 5, Y: 0, Z: 0},
	}
	if !line.Delta().ApproxEqual(math3d.Vec3{X: 4}, eps) {
		t.Fatalf("Delta = %v", line.Delta())
	}
	if !math3d.ApproxEqual(line.Distance(), 4, eps) {
		t.Fatalf("Distance = %v", line.Distance())
	}
	if !line.At(0.25).ApproxEqual(math3d.Vec3{X: 2}, eps) {
		t.Fatalf("At(0.25) = %v", line.At(0.25))
	}

	// Interior.
	if p := line.ClosestPointToPointParameter(math3d.Vec3{X: 3, Y: 7}, true); !math3d.ApproxEqual(p, 0.5, eps) {
		t.Fatalf("param interior = %v, want 0.5", p)
	}
	if pt := line.ClosestPointToPoint(math3d.Vec3{X: 3, Y: 7}, true); !pt.ApproxEqual(math3d.Vec3{X: 3}, eps) {
		t.Fatalf("point interior = %v", pt)
	}

	// Before Start: clamped vs unclamped.
	if p := line.ClosestPointToPointParameter(math3d.Vec3{X: -3, Y: 2}, true); p != 0 {
		t.Fatalf("clamped before start = %v, want 0", p)
	}
	if p := line.ClosestPointToPointParameter(math3d.Vec3{X: -3, Y: 2}, false); !math3d.ApproxEqual(p, -1, eps) {
		t.Fatalf("unclamped before start = %v, want -1", p)
	}
	if pt := line.ClosestPointToPoint(math3d.Vec3{X: -3, Y: 2}, false); !pt.ApproxEqual(math3d.Vec3{X: -3}, eps) {
		t.Fatalf("unclamped point before start = %v", pt)
	}

	// Past End: clamped vs unclamped.
	if p := line.ClosestPointToPointParameter(math3d.Vec3{X: 9, Y: -1}, true); p != 1 {
		t.Fatalf("clamped past end = %v, want 1", p)
	}
	if p := line.ClosestPointToPointParameter(math3d.Vec3{X: 9, Y: -1}, false); !math3d.ApproxEqual(p, 2, eps) {
		t.Fatalf("unclamped past end = %v, want 2", p)
	}

	// Degenerate zero-length segment.
	zeroLine := math3d.Line3{Start: math3d.Vec3{X: 2, Y: 3}, End: math3d.Vec3{X: 2, Y: 3}}
	if p := zeroLine.ClosestPointToPointParameter(math3d.Vec3{X: 10}, true); p != 0 {
		t.Fatalf("zero line param = %v, want 0", p)
	}
	if pt := zeroLine.ClosestPointToPoint(math3d.Vec3{X: 10}, false); pt != zeroLine.Start {
		t.Fatalf("zero line point = %v, want %v", pt, zeroLine.Start)
	}
}

func TestSphericalAndCylindrical(t *testing.T) {
	points := []math3d.Vec3{
		{X: 0, Y: 0, Z: 0},
		{X: 0, Y: 5, Z: 0},  // north pole
		{X: 0, Y: -5, Z: 0}, // south pole
		{X: 0, Y: 0, Z: 3},  // +Z (theta=0)
		{X: 3, Y: 0, Z: 0},  // +X (theta=pi/2)
		{X: -3, Y: 0, Z: 0}, // -X (theta=-pi/2)
		{X: 0, Y: 0, Z: -3}, // -Z (theta=pi)
		{X: 1.5, Y: 2.5, Z: -3.5},
		{X: -2.2, Y: -1.1, Z: 4.4},
	}

	for _, p := range points {
		s := math3d.SphericalFromVec3(p)
		if got := s.ToVec3(); !got.ApproxEqual(p, eps) {
			t.Fatalf("Spherical round-trip %v -> %+v -> %v", p, s, got)
		}
		c := math3d.CylindricalFromVec3(p)
		if got := c.ToVec3(); !got.ApproxEqual(p, eps) {
			t.Fatalf("Cylindrical round-trip %v -> %+v -> %v", p, c, got)
		}
	}

	// Verify cardinal Spherical angles.
	north := math3d.SphericalFromVec3(math3d.Vec3{Y: 4})
	if !north.ApproxEqual(math3d.Spherical{Radius: 4, Phi: 0, Theta: 0}, eps) {
		t.Fatalf("north pole = %+v", north)
	}
	south := math3d.SphericalFromVec3(math3d.Vec3{Y: -4})
	if !south.ApproxEqual(math3d.Spherical{Radius: 4, Phi: math.Pi, Theta: 0}, eps) {
		t.Fatalf("south pole = %+v", south)
	}

	// Pole clamping keeps Phi strictly inside (0, pi) and safe for LookAt.
	for _, rawPhi := range []float32{-0.5, 0, math.Pi, math.Pi + 0.5} {
		clamped := (math3d.Spherical{Radius: 5, Phi: rawPhi, Theta: 0.7}).ClampPoles()
		if !(clamped.Phi > 0) || !(clamped.Phi < float32(math.Pi)) {
			t.Fatalf("ClampPoles(phi=%v) = %v, want strictly inside (0, pi)", rawPhi, clamped.Phi)
		}
		dir := clamped.ToVec3().Norm()
		// Cross product with world up must stay above LookAt's 1e-12 singularity threshold.
		if !(dir.Cross(math3d.Vec3Up()).LenSq() > 1e-12) {
			t.Fatalf("ClampPoles(phi=%v) direction %v still hits LookAt pole singularity", rawPhi, dir)
		}
	}

	// Round-trip right at sphericalPoleEps (both north and south clamped poles) preserves Phi and Theta accurately.
	for _, rawPhi := range []float32{0, math.Pi} {
		clamped := (math3d.Spherical{Radius: 1, Phi: rawPhi, Theta: 0.7}).ClampPoles()
		roundTrip := math3d.SphericalFromVec3(clamped.ToVec3())
		if !roundTrip.ApproxEqual(clamped, 1e-6) {
			t.Fatalf("ClampPoles(phi=%v) round-trip = %+v, want %+v", rawPhi, roundTrip, clamped)
		}
	}

	// Interior Phi is unchanged by ClampPoles.
	mid := math3d.Spherical{Radius: 5, Phi: 1.2, Theta: -0.4}
	if !mid.ClampPoles().ApproxEqual(mid, 1e-7) {
		t.Fatalf("ClampPoles altered interior Phi: %+v", mid.ClampPoles())
	}

	// Verify Cylindrical ApproxEqual and cardinal angle.
	cyl := math3d.CylindricalFromVec3(math3d.Vec3{X: 3, Y: 7, Z: 0})
	if !cyl.ApproxEqual(math3d.Cylindrical{Radius: 3, Theta: math.Pi / 2, Y: 7}, eps) {
		t.Fatalf("Cylindrical(+X) = %+v", cyl)
	}
}

func TestPlaneSphereAABBRayQueryHelpers(t *testing.T) {
	// PlaneFromCoplanarPoints, ProjectPoint, IntersectLine, Transform.
	p := math3d.PlaneFromCoplanarPoints(
		math3d.Vec3{X: 0, Y: 2, Z: 0},
		math3d.Vec3{X: 0, Y: 2, Z: 1},
		math3d.Vec3{X: 1, Y: 2, Z: 0},
	)
	if !p.Normal.ApproxEqual(math3d.Vec3Up(), eps) || !math3d.ApproxEqual(p.D, -2, eps) {
		t.Fatalf("PlaneFromCoplanarPoints = %+v, want Normal=+Y D=-2", p)
	}
	if deg := math3d.PlaneFromCoplanarPoints(math3d.Vec3Zero(), math3d.Vec3UnitX(), math3d.Vec3{X: 2}); deg != (math3d.Plane{}) {
		t.Fatalf("collinear PlaneFromCoplanarPoints = %+v, want zero", deg)
	}
	if proj := p.ProjectPoint(math3d.Vec3{X: 3, Y: 7, Z: -4}); !proj.ApproxEqual(math3d.Vec3{X: 3, Y: 2, Z: -4}, eps) {
		t.Fatalf("ProjectPoint = %v", proj)
	}
	// Non-unit plane normal projection still lands on plane.
	unnorm := math3d.Plane{Normal: math3d.Vec3{Y: 2}, D: -4}
	if proj := unnorm.ProjectPoint(math3d.Vec3{X: 1, Y: 10, Z: -2}); !proj.ApproxEqual(math3d.Vec3{X: 1, Y: 2, Z: -2}, eps) {
		t.Fatalf("ProjectPoint unnormalized = %v", proj)
	}

	hitPt, ok := p.IntersectLine(math3d.Line3{Start: math3d.Vec3{X: 1, Y: 0, Z: 2}, End: math3d.Vec3{X: 1, Y: 4, Z: 2}})
	if !ok || !hitPt.ApproxEqual(math3d.Vec3{X: 1, Y: 2, Z: 2}, eps) {
		t.Fatalf("IntersectLine hit = %v, %v", hitPt, ok)
	}
	if _, ok := p.IntersectLine(math3d.Line3{Start: math3d.Vec3{Y: 3}, End: math3d.Vec3{Y: 5}}); ok {
		t.Fatalf("IntersectLine disjoint segment should miss")
	}
	if _, ok := p.IntersectLine(math3d.Line3{Start: math3d.Vec3{X: 0, Y: 5}, End: math3d.Vec3{X: 4, Y: 5}}); ok {
		t.Fatalf("IntersectLine parallel off-plane should miss")
	}
	coplanarStart := math3d.Vec3{X: 2, Y: 2, Z: -1}
	if cp, ok := p.IntersectLine(math3d.Line3{Start: coplanarStart, End: math3d.Vec3{X: 5, Y: 2, Z: 3}}); !ok || !cp.ApproxEqual(coplanarStart, eps) {
		t.Fatalf("IntersectLine coplanar = %v, %v", cp, ok)
	}

	planeMat := math3d.TRS(
		math3d.Vec3{X: 3, Y: -1, Z: 2},
		math3d.QuatFromAxisAngle(math3d.Vec3{X: 1, Y: 1, Z: 0}, 0.8),
		math3d.Vec3{X: 2, Y: 0.5, Z: 3},
	)
	pt := p.Transform(planeMat)
	if !math3d.ApproxEqual(pt.Normal.Len(), 1, eps) {
		t.Fatalf("transformed plane normal not unit: %v", pt.Normal)
	}
	for _, sample := range []math3d.Vec3{{X: 0, Y: 2, Z: 0}, {X: 3, Y: 2, Z: -1}, {X: -2, Y: 2, Z: 4}} {
		if d := pt.SignedDist(planeMat.TransformPoint(sample)); !math3d.ApproxEqual(d, 0, eps) {
			t.Fatalf("transformed sample %v has SignedDist=%v, want 0", sample, d)
		}
	}
	if d := pt.SignedDist(planeMat.TransformPoint(math3d.Vec3{X: 1, Y: 5, Z: -2})); !(d > 0) {
		t.Fatalf("Plane.Transform failed to preserve positive half-space: SignedDist=%v", d)
	}
	// Reflection matrix keeps transformed points on plane and preserves positive half-space.
	tilted := math3d.PlaneFromPointNormal(math3d.Vec3{X: 1}, math3d.Vec3{X: 1, Y: 1})
	reflectX := math3d.Scale(math3d.Vec3{X: -1, Y: 1, Z: 1})
	refPlane := tilted.Transform(reflectX)
	if !math3d.ApproxEqual(refPlane.Normal.Len(), 1, eps) {
		t.Fatalf("reflected plane normal not unit: %v", refPlane.Normal)
	}
	if d := refPlane.SignedDist(reflectX.TransformPoint(math3d.Vec3{X: 1})); !math3d.ApproxEqual(d, 0, eps) {
		t.Fatalf("reflected on-plane point SignedDist=%v, want 0", d)
	}
	if d := refPlane.SignedDist(reflectX.TransformPoint(math3d.Vec3{X: 3})); !(d > 0) {
		t.Fatalf("reflected positive half-space point SignedDist=%v, want > 0", d)
	}
	if sing := p.Transform(math3d.Scale(math3d.Vec3{X: 1, Y: 0, Z: 1})); sing != (math3d.Plane{}) {
		t.Fatalf("singular Plane.Transform = %+v, want zero", sing)
	}

	// Sphere: ExpandPoint, Union, Transform.
	sEmpty := math3d.Sphere{Radius: -1}
	s0 := sEmpty.ExpandPoint(math3d.Vec3{X: 1, Y: 2, Z: 3})
	if s0 != (math3d.Sphere{Center: math3d.Vec3{X: 1, Y: 2, Z: 3}, Radius: 0}) {
		t.Fatalf("ExpandPoint empty = %+v", s0)
	}
	s1 := (math3d.Sphere{Center: math3d.Vec3Zero(), Radius: 1}).ExpandPoint(math3d.Vec3{X: 3})
	if !s1.Center.ApproxEqual(math3d.Vec3{X: 1}, eps) || !math3d.ApproxEqual(s1.Radius, 2, eps) {
		t.Fatalf("ExpandPoint outside = %+v, want center=(1,0,0) r=2", s1)
	}
	if same := s1.ExpandPoint(math3d.Vec3{X: 1.5}); same != s1 {
		t.Fatalf("ExpandPoint inside altered sphere: %+v", same)
	}

	u := (math3d.Sphere{Center: math3d.Vec3{X: -2}, Radius: 1}).Union(math3d.Sphere{Center: math3d.Vec3{X: 2}, Radius: 1})
	if !u.Center.ApproxEqual(math3d.Vec3Zero(), eps) || !math3d.ApproxEqual(u.Radius, 3, eps) {
		t.Fatalf("Union disjoint = %+v, want center=0 r=3", u)
	}
	big := math3d.Sphere{Center: math3d.Vec3Zero(), Radius: 10}
	small := math3d.Sphere{Center: math3d.Vec3{X: 1}, Radius: 2}
	if big.Union(small) != big || small.Union(big) != big {
		t.Fatalf("Union containment failed")
	}
	if sEmpty.Union(small) != small || small.Union(sEmpty) != small {
		t.Fatalf("Union with empty sphere failed")
	}

	st := (math3d.Sphere{Center: math3d.Vec3{X: 1}, Radius: 2}).Transform(planeMat)
	if !st.Center.ApproxEqual(planeMat.TransformPoint(math3d.Vec3{X: 1}), eps) || !math3d.ApproxEqual(st.Radius, 6, eps) {
		t.Fatalf("Sphere.Transform = %+v, want r=6", st)
	}

	// AABB: BoundingSphere, ClampPoint, ClosestPoint, Intersect.
	box := math3d.AABB{Min: math3d.Vec3{X: -1, Y: -2, Z: -3}, Max: math3d.Vec3{X: 3, Y: 4, Z: 5}}
	bs := box.BoundingSphere()
	if !bs.Center.ApproxEqual(box.Center(), eps) || !math3d.ApproxEqual(bs.Radius, box.HalfExtents().Len(), eps) {
		t.Fatalf("BoundingSphere = %+v", bs)
	}
	if !bs.Contains(box.Min) || !bs.Contains(box.Max) {
		t.Fatalf("BoundingSphere does not contain corners")
	}
	if !(math3d.AABBEmpty().BoundingSphere().Radius < 0) {
		t.Fatalf("empty AABB BoundingSphere should have negative radius")
	}
	if got := box.ClampPoint(math3d.Vec3{X: 10, Y: -10, Z: 1}); !got.ApproxEqual(math3d.Vec3{X: 3, Y: -2, Z: 1}, eps) {
		t.Fatalf("ClampPoint = %v", got)
	}
	if got := box.ClosestPoint(math3d.Vec3{X: 10, Y: -10, Z: 1}); got != box.ClampPoint(math3d.Vec3{X: 10, Y: -10, Z: 1}) {
		t.Fatalf("ClosestPoint != ClampPoint")
	}
	otherBox := math3d.AABB{Min: math3d.Vec3{X: 0, Y: 0, Z: 0}, Max: math3d.Vec3{X: 10, Y: 2, Z: 10}}
	inter := box.Intersect(otherBox)
	if !inter.Min.ApproxEqual(math3d.Vec3Zero(), eps) || !inter.Max.ApproxEqual(math3d.Vec3{X: 3, Y: 2, Z: 5}, eps) {
		t.Fatalf("AABB.Intersect = %+v", inter)
	}
	if !box.Intersect(math3d.AABB{Min: math3d.Vec3{X: 5}, Max: math3d.Vec3{X: 6, Y: 1, Z: 1}}).Empty() {
		t.Fatalf("disjoint AABB.Intersect should be empty")
	}

	// Ray: ClosestPointToPoint, Transform, DistanceSqToSegment.
	ray := math3d.Ray{Origin: math3d.Vec3{X: 1, Y: 0, Z: 0}, Dir: math3d.Vec3{X: 2, Y: 0, Z: 0}}
	if got := ray.ClosestPointToPoint(math3d.Vec3{X: 5, Y: 3, Z: 0}); !got.ApproxEqual(math3d.Vec3{X: 5}, eps) {
		t.Fatalf("Ray.ClosestPointToPoint ahead = %v", got)
	}
	if got := ray.ClosestPointToPoint(math3d.Vec3{X: -4, Y: 3, Z: 0}); !got.ApproxEqual(ray.Origin, eps) {
		t.Fatalf("Ray.ClosestPointToPoint behind = %v", got)
	}

	trRay := ray.Transform(planeMat)
	for _, rt := range []float32{0, 0.5, 2.5} {
		if !trRay.At(rt).ApproxEqual(planeMat.TransformPoint(ray.At(rt)), eps) {
			t.Fatalf("Ray.Transform At(%v) mismatch", rt)
		}
	}

	segCases := []struct {
		name     string
		r        math3d.Ray
		v0, v1   math3d.Vec3
		wantDist float32
		wantRay  math3d.Vec3
		wantSeg  math3d.Vec3
	}{
		{
			name:     "skew_interior",
			r:        math3d.Ray{Origin: math3d.Vec3{X: 0, Y: 0, Z: 0}, Dir: math3d.Vec3{X: 2, Y: 0, Z: 0}},
			v0:       math3d.Vec3{X: 3, Y: 2, Z: -2},
			v1:       math3d.Vec3{X: 3, Y: 2, Z: 2},
			wantDist: 4,
			wantRay:  math3d.Vec3{X: 3, Y: 0, Z: 0},
			wantSeg:  math3d.Vec3{X: 3, Y: 2, Z: 0},
		},
		{
			name:     "intersecting",
			r:        math3d.Ray{Origin: math3d.Vec3{X: 0, Y: 0, Z: 0}, Dir: math3d.Vec3UnitX()},
			v0:       math3d.Vec3{X: 4, Y: -2, Z: 0},
			v1:       math3d.Vec3{X: 4, Y: 2, Z: 0},
			wantDist: 0,
			wantRay:  math3d.Vec3{X: 4, Y: 0, Z: 0},
			wantSeg:  math3d.Vec3{X: 4, Y: 0, Z: 0},
		},
		{
			name:     "endpoint_v0",
			r:        math3d.Ray{Origin: math3d.Vec3Zero(), Dir: math3d.Vec3UnitX()},
			v0:       math3d.Vec3{X: 3, Y: 1, Z: 0},
			v1:       math3d.Vec3{X: 3, Y: 5, Z: 0},
			wantDist: 1,
			wantRay:  math3d.Vec3{X: 3, Y: 0, Z: 0},
			wantSeg:  math3d.Vec3{X: 3, Y: 1, Z: 0},
		},
		{
			name:     "endpoint_v1",
			r:        math3d.Ray{Origin: math3d.Vec3Zero(), Dir: math3d.Vec3UnitX()},
			v0:       math3d.Vec3{X: 3, Y: -5, Z: 0},
			v1:       math3d.Vec3{X: 3, Y: -1, Z: 0},
			wantDist: 1,
			wantRay:  math3d.Vec3{X: 3, Y: 0, Z: 0},
			wantSeg:  math3d.Vec3{X: 3, Y: -1, Z: 0},
		},
		{
			name:     "behind_ray_origin",
			r:        math3d.Ray{Origin: math3d.Vec3{X: 5, Y: 0, Z: 0}, Dir: math3d.Vec3UnitX()},
			v0:       math3d.Vec3{X: 1, Y: -2, Z: 0},
			v1:       math3d.Vec3{X: 1, Y: 2, Z: 0},
			wantDist: 16,
			wantRay:  math3d.Vec3{X: 5, Y: 0, Z: 0},
			wantSeg:  math3d.Vec3{X: 1, Y: 0, Z: 0},
		},
		{
			name:     "behind_corner",
			r:        math3d.Ray{Origin: math3d.Vec3{X: 2, Y: 0, Z: 0}, Dir: math3d.Vec3UnitX()},
			v0:       math3d.Vec3{X: -3, Y: 1, Z: 0},
			v1:       math3d.Vec3{X: 0, Y: 3, Z: 0},
			wantDist: 13,
			wantRay:  math3d.Vec3{X: 2, Y: 0, Z: 0},
			wantSeg:  math3d.Vec3{X: 0, Y: 3, Z: 0},
		},
		{
			name:     "region4_corner_ahead",
			r:        math3d.Ray{Origin: math3d.Vec3Zero(), Dir: math3d.Vec3UnitX()},
			v0:       math3d.Vec3{X: 1, Y: 1, Z: 0},
			v1:       math3d.Vec3{X: 3, Y: 2, Z: 0},
			wantDist: 1,
			wantRay:  math3d.Vec3{X: 1, Y: 0, Z: 0},
			wantSeg:  math3d.Vec3{X: 1, Y: 1, Z: 0},
		},
		{
			name:     "region2_corner_ahead",
			r:        math3d.Ray{Origin: math3d.Vec3Zero(), Dir: math3d.Vec3UnitX()},
			v0:       math3d.Vec3{X: 3, Y: 2, Z: 0},
			v1:       math3d.Vec3{X: 1, Y: 1, Z: 0},
			wantDist: 1,
			wantRay:  math3d.Vec3{X: 1, Y: 0, Z: 0},
			wantSeg:  math3d.Vec3{X: 1, Y: 1, Z: 0},
		},
		{
			name:     "parallel_ahead",
			r:        math3d.Ray{Origin: math3d.Vec3Zero(), Dir: math3d.Vec3UnitX()},
			v0:       math3d.Vec3{X: 2, Y: 3, Z: 0},
			v1:       math3d.Vec3{X: 6, Y: 3, Z: 0},
			wantDist: 9,
			wantRay:  math3d.Vec3{X: 6, Y: 0, Z: 0},
			wantSeg:  math3d.Vec3{X: 6, Y: 3, Z: 0},
		},
		{
			name:     "parallel_behind",
			r:        math3d.Ray{Origin: math3d.Vec3{X: 10, Y: 0, Z: 0}, Dir: math3d.Vec3UnitX()},
			v0:       math3d.Vec3{X: 6, Y: 3, Z: 0},
			v1:       math3d.Vec3{X: 2, Y: 3, Z: 0},
			wantDist: 25,
			wantRay:  math3d.Vec3{X: 10, Y: 0, Z: 0},
			wantSeg:  math3d.Vec3{X: 6, Y: 3, Z: 0},
		},
		{
			name:     "degenerate_point_segment",
			r:        math3d.Ray{Origin: math3d.Vec3Zero(), Dir: math3d.Vec3UnitX()},
			v0:       math3d.Vec3{X: 2, Y: 3, Z: 0},
			v1:       math3d.Vec3{X: 2, Y: 3, Z: 0},
			wantDist: 9,
			wantRay:  math3d.Vec3{X: 2, Y: 0, Z: 0},
			wantSeg:  math3d.Vec3{X: 2, Y: 3, Z: 0},
		},
		{
			name:     "zero_ray_dir",
			r:        math3d.Ray{Origin: math3d.Vec3{X: 2, Y: 4, Z: 0}, Dir: math3d.Vec3Zero()},
			v0:       math3d.Vec3{X: 0, Y: 0, Z: 0},
			v1:       math3d.Vec3{X: 4, Y: 0, Z: 0},
			wantDist: 16,
			wantRay:  math3d.Vec3{X: 2, Y: 4, Z: 0},
			wantSeg:  math3d.Vec3{X: 2, Y: 0, Z: 0},
		},
	}
	for _, tc := range segCases {
		t.Run(tc.name, func(t *testing.T) {
			dSq, pRay, pSeg := tc.r.DistanceSqToSegment(tc.v0, tc.v1)
			if !math3d.ApproxEqual(dSq, tc.wantDist, eps) {
				t.Fatalf("distSq = %v, want %v", dSq, tc.wantDist)
			}
			if !pRay.ApproxEqual(tc.wantRay, eps) {
				t.Fatalf("pointOnRay = %v, want %v", pRay, tc.wantRay)
			}
			if !pSeg.ApproxEqual(tc.wantSeg, eps) {
				t.Fatalf("pointOnSegment = %v, want %v", pSeg, tc.wantSeg)
			}
		})
	}
}
