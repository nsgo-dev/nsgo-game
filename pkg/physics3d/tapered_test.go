package physics3d_test

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

func approxF32(a, b, tol float32) bool {
	return float32(math.Abs(float64(a-b))) <= tol
}

func approxVec32(a, b physics3d.Vec3, tol float32) bool {
	return approxF32(a.X, b.X, tol) && approxF32(a.Y, b.Y, tol) && approxF32(a.Z, b.Z, tol)
}

func TestTaperedCapsuleBoundsAndSwallowed(t *testing.T) {
	tc := physics3d.VerticalTaperedCapsule(physics3d.Vec3{X: 1, Y: 2, Z: -1}, 0.6, 0.2, 3.0)
	b := physics3d.TaperedCapsuleShape(tc).Bounds()
	wantMin := physics3d.Vec3{X: 0.4, Y: 0.5, Z: -1.6}
	wantMax := physics3d.Vec3{X: 1.6, Y: 3.5, Z: -0.4}
	if !approxVec32(b.Min(), wantMin, 1e-5) || !approxVec32(b.Max(), wantMax, 1e-5) {
		t.Fatalf("bounds = [%v, %v], want [%v, %v]", b.Min(), b.Max(), wantMin, wantMax)
	}

	// Equal radii matches Capsule identically in bounds, volume, centroid, and inertia.
	eqTC := physics3d.TaperedCapsule{A: physics3d.Vec3{Y: -1}, B: physics3d.Vec3{Y: 1}, RadiusA: 0.4, RadiusB: 0.4}
	eqCap := physics3d.Capsule{A: physics3d.Vec3{Y: -1}, B: physics3d.Vec3{Y: 1}, Radius: 0.4}
	propsTC := physics3d.ComputeCompoundMassProperties([]physics3d.CompoundChild{{Shape: physics3d.TaperedCapsuleShape(eqTC), Density: 1}}, 0)
	propsCap := physics3d.ComputeCompoundMassProperties([]physics3d.CompoundChild{{Shape: physics3d.CapsuleShape(eqCap), Density: 1}}, 0)
	if !approxF32(propsTC.Mass, propsCap.Mass, 1e-4) {
		t.Fatalf("equal-radii volume = %v, want %v", propsTC.Mass, propsCap.Mass)
	}
	if !approxF32(propsTC.Inertia.XX, propsCap.Inertia.XX, 1e-4) || !approxF32(propsTC.Inertia.YY, propsCap.Inertia.YY, 1e-4) {
		t.Fatalf("equal-radii inertia = %+v, want %+v", propsTC.Inertia, propsCap.Inertia)
	}

	// Swallowed sphere cases: |RadiusA - RadiusB| >= |B - A|.
	swallowedA := physics3d.TaperedCapsule{
		A:       physics3d.Vec3{X: 2, Y: 0, Z: 0},
		B:       physics3d.Vec3{X: 2, Y: 0.3, Z: 0},
		RadiusA: 1.0,
		RadiusB: 0.4,
	}
	sphA := physics3d.Sphere{Center: physics3d.Vec3{X: 2, Y: 0, Z: 0}, Radius: 1.0}
	wantVol := float32((4.0 / 3.0) * math.Pi)
	if !approxF32(swallowedA.Volume(), wantVol, 1e-4) {
		t.Fatalf("swallowedA volume = %v, want %v", swallowedA.Volume(), wantVol)
	}
	if !approxVec32(swallowedA.Centroid(), sphA.Center, 1e-5) {
		t.Fatalf("swallowedA centroid = %v, want %v", swallowedA.Centroid(), sphA.Center)
	}
	if sb, tb := physics3d.SphereShape(sphA).Bounds(), physics3d.TaperedCapsuleShape(swallowedA).Bounds(); !approxVec32(sb.Min(), tb.Min(), 1e-5) || !approxVec32(sb.Max(), tb.Max(), 1e-5) {
		t.Fatalf("swallowedA bounds = %+v, want %+v", tb, sb)
	}

	swallowedB := physics3d.TaperedCapsule{
		A:       physics3d.Vec3{Y: 0},
		B:       physics3d.Vec3{Y: 0.5},
		RadiusA: 0.2,
		RadiusB: 1.0,
	}
	if !approxVec32(swallowedB.Centroid(), physics3d.Vec3{Y: 0.5}, 1e-5) {
		t.Fatalf("swallowedB centroid = %v, want (0, 0.5, 0)", swallowedB.Centroid())
	}

	// VerticalTaperedCapsule with height <= 2*max(rA, rB) centers the enclosing sphere.
	short := physics3d.VerticalTaperedCapsule(physics3d.Vec3{Y: 5}, 1.0, 0.2, 1.5)
	if !approxVec32(short.Centroid(), physics3d.Vec3{Y: 5}, 1e-5) {
		t.Fatalf("short VerticalTaperedCapsule centroid = %v, want (0, 5, 0)", short.Centroid())
	}

	// Pointed teardrop (RadiusB == 0) has positive volume and valid contact/raycast.
	drop := physics3d.TaperedCapsule{A: physics3d.Vec3{}, B: physics3d.Vec3{Y: 2}, RadiusA: 0.5, RadiusB: 0}
	if !(drop.Volume() > 0) {
		t.Fatalf("pointed teardrop volume = %v, want > 0", drop.Volume())
	}
	if h, ok := physics3d.RaycastShape(physics3d.Ray{Origin: physics3d.Vec3{Y: 4}, Dir: physics3d.Vec3{Y: -1}, MaxDist: 10}, physics3d.TaperedCapsuleShape(drop)); !ok || !approxF32(h.Distance, 2, 1e-4) || !approxVec32(h.Normal, physics3d.Vec3{Y: 1}, 1e-4) {
		t.Fatalf("pointed teardrop apex raycast = (%+v, %v), want dist=2, normal=(0,1,0)", h, ok)
	}

	// Invalid / degenerate cases are ignored cleanly.
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	ninf := float32(math.Inf(-1))
	invalidCaps := []physics3d.TaperedCapsule{
		{A: physics3d.Vec3{}, B: physics3d.Vec3{Y: 1}, RadiusA: 0, RadiusB: 0},
		{A: physics3d.Vec3{}, B: physics3d.Vec3{Y: 1}, RadiusA: -0.5, RadiusB: 0.5},
		{A: physics3d.Vec3{}, B: physics3d.Vec3{Y: 1}, RadiusA: nan, RadiusB: 0.5},
		{A: physics3d.Vec3{}, B: physics3d.Vec3{Y: 1}, RadiusA: inf, RadiusB: 0.5},
		{A: physics3d.Vec3{X: nan}, B: physics3d.Vec3{Y: 1}, RadiusA: 0.5, RadiusB: 0.5},
		physics3d.VerticalTaperedCapsule(physics3d.Vec3{}, 0.5, 0.2, nan),
		physics3d.VerticalTaperedCapsule(physics3d.Vec3{}, 0.5, 0.2, inf),
		physics3d.VerticalTaperedCapsule(physics3d.Vec3{}, 0.5, 0.2, ninf),
		physics3d.VerticalTaperedCapsule(physics3d.Vec3{}, -0.5, 0.2, 2.0),
	}
	probe := physics3d.SphereShape(physics3d.Sphere{Center: physics3d.Vec3{Y: 0.5}, Radius: 2})
	for i, inv := range invalidCaps {
		sh := physics3d.TaperedCapsuleShape(inv)
		if inv.Volume() != 0 {
			t.Errorf("invalid[%d] volume = %v, want 0", i, inv.Volume())
		}
		if c := physics3d.TestShapes(sh, probe); c.Hit {
			t.Errorf("invalid[%d] TestShapes hit = %+v, want false", i, c)
		}
		if _, ok := physics3d.RaycastShape(physics3d.Ray{Origin: physics3d.Vec3{X: 3}, Dir: physics3d.Vec3{X: -1}, MaxDist: 10}, sh); ok {
			t.Errorf("invalid[%d] RaycastShape unexpectedly hit", i)
		}
		if _, ok := physics3d.ShapeCastShape(sh, physics3d.Vec3{X: 1}, probe); ok {
			t.Errorf("invalid[%d] ShapeCastShape unexpectedly hit", i)
		}
		if edges := physics3d.TaperedCapsuleEdges(inv, 12); len(edges) != 0 {
			t.Errorf("invalid[%d] TaperedCapsuleEdges len = %d, want 0", i, len(edges))
		}
	}
}

func TestTaperedCylinderAndConeMassProperties(t *testing.T) {
	// Exact right circular cone: R=1, H=3 centered at origin -> base at Y=-1.5, apex at Y=+1.5.
	cone := physics3d.VerticalCone(physics3d.Vec3{}, 1.0, 3.0)
	wantVol := float32(math.Pi) // (1/3)*pi*1^2*3
	if !approxF32(cone.Volume(), wantVol, 1e-4) {
		t.Fatalf("cone volume = %v, want %v", cone.Volume(), wantVol)
	}
	wantCen := physics3d.Vec3{Y: -0.75} // H/4 above base (-1.5 + 0.75)
	if !approxVec32(cone.Centroid(), wantCen, 1e-5) {
		t.Fatalf("cone centroid = %v, want %v", cone.Centroid(), wantCen)
	}

	mass := float32(10.0)
	props := physics3d.ComputeCompoundMassProperties([]physics3d.CompoundChild{
		{Shape: physics3d.TaperedCylinderShape(cone)},
	}, mass)
	wantIyy := float32(0.3 * float64(mass) * 1.0)                             // (3/10) m r^2 = 3.0
	wantIxx := float32(0.15*float64(mass)*1.0 + (3.0/80.0)*float64(mass)*9.0) // (3/20) m r^2 + (3/80) m h^2 = 1.5 + 3.375 = 4.875
	if !approxF32(props.Inertia.YY, wantIyy, 1e-3) || !approxF32(props.Inertia.XX, wantIxx, 1e-3) || !approxF32(props.Inertia.ZZ, wantIxx, 1e-3) {
		t.Fatalf("cone inertia = %+v, want XX=ZZ=%v, YY=%v", props.Inertia, wantIxx, wantIyy)
	}

	// Inverted cone (RadiusA=0, RadiusB=1).
	invCone := physics3d.VerticalTaperedCylinder(physics3d.Vec3{}, 0, 1.0, 3.0)
	if !approxF32(invCone.Volume(), wantVol, 1e-4) || !approxVec32(invCone.Centroid(), physics3d.Vec3{Y: 0.75}, 1e-5) {
		t.Fatalf("inverted cone vol=%v cen=%v", invCone.Volume(), invCone.Centroid())
	}

	// Frustum: R_a=1, R_b=0.5, H=2 -> V = (2*pi/3)*(1 + 0.5 + 0.25) = 7*pi/6.
	frust := physics3d.VerticalTaperedCylinder(physics3d.Vec3{}, 1.0, 0.5, 2.0)
	wantFrustVol := float32((7.0 / 6.0) * math.Pi)
	if !approxF32(frust.Volume(), wantFrustVol, 1e-4) {
		t.Fatalf("frustum volume = %v, want %v", frust.Volume(), wantFrustVol)
	}

	// Equal radii matches Cylinder.
	eqTC := physics3d.VerticalTaperedCylinder(physics3d.Vec3{}, 0.7, 0.7, 2.0)
	eqCyl := physics3d.VerticalCylinder(physics3d.Vec3{}, 0.7, 2.0)
	pTC := physics3d.ComputeCompoundMassProperties([]physics3d.CompoundChild{{Shape: physics3d.TaperedCylinderShape(eqTC), Density: 1}}, 0)
	pCyl := physics3d.ComputeCompoundMassProperties([]physics3d.CompoundChild{{Shape: physics3d.CylinderShape(eqCyl), Density: 1}}, 0)
	if !approxF32(pTC.Mass, pCyl.Mass, 1e-4) || !approxF32(pTC.Inertia.XX, pCyl.Inertia.XX, 1e-4) || !approxF32(pTC.Inertia.YY, pCyl.Inertia.YY, 1e-4) {
		t.Fatalf("equal-radii taperedCylinder props %+v != cylinder props %+v", pTC, pCyl)
	}

	// Invalid tapered cylinders are ignored cleanly.
	nan := float32(math.NaN())
	invalids := []physics3d.TaperedCylinder{
		{A: physics3d.Vec3{}, B: physics3d.Vec3{}, RadiusA: 1, RadiusB: 0.5},
		{A: physics3d.Vec3{}, B: physics3d.Vec3{Y: 1}, RadiusA: 0, RadiusB: 0},
		{A: physics3d.Vec3{}, B: physics3d.Vec3{Y: 1}, RadiusA: -1, RadiusB: 0.5},
		{A: physics3d.Vec3{}, B: physics3d.Vec3{Y: 1}, RadiusA: nan, RadiusB: 0.5},
	}
	probe := physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 2, Y: 2, Z: 2}})
	for i, inv := range invalids {
		sh := physics3d.TaperedCylinderShape(inv)
		if inv.Volume() != 0 {
			t.Errorf("invalid[%d] volume = %v, want 0", i, inv.Volume())
		}
		if c := physics3d.TestShapes(sh, probe); c.Hit {
			t.Errorf("invalid[%d] TestShapes hit = %+v, want false", i, c)
		}
		if _, ok := physics3d.RaycastShape(physics3d.Ray{Origin: physics3d.Vec3{X: 3}, Dir: physics3d.Vec3{X: -1}, MaxDist: 10}, sh); ok {
			t.Errorf("invalid[%d] RaycastShape unexpectedly hit", i)
		}
		if len(physics3d.TaperedCylinderEdges(inv, 12)) != 0 {
			t.Errorf("invalid[%d] TaperedCylinderEdges non-empty", i)
		}
	}
}

func TestTaperedShapesGJKContactsAndClosestPoints(t *testing.T) {
	tCap := physics3d.TaperedCapsuleShape(physics3d.VerticalTaperedCapsule(physics3d.Vec3{}, 0.6, 0.25, 2.2))
	tCyl := physics3d.TaperedCylinderShape(physics3d.VerticalTaperedCylinder(physics3d.Vec3{}, 0.7, 0.3, 1.8))
	cone := physics3d.TaperedCylinderShape(physics3d.VerticalCone(physics3d.Vec3{}, 0.8, 2.0))
	hull, err := physics3d.NewConvexHull([]physics3d.Vec3{
		{-0.5, -0.5, -0.5}, {0.5, -0.5, -0.5}, {0.5, 0.5, -0.5}, {-0.5, 0.5, -0.5},
		{-0.5, -0.5, 0.5}, {0.5, -0.5, 0.5}, {0.5, 0.5, 0.5}, {-0.5, 0.5, 0.5},
	}, 16)
	if err != nil {
		t.Fatal(err)
	}

	others := []struct {
		name  string
		shape physics3d.Shape
	}{
		{"box", physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}})},
		{"sphere", physics3d.SphereShape(physics3d.Sphere{Radius: 0.5})},
		{"capsule", physics3d.CapsuleShape(physics3d.VerticalCapsule(physics3d.Vec3{}, 0.35, 1.6))},
		{"cylinder", physics3d.CylinderShape(physics3d.VerticalCylinder(physics3d.Vec3{}, 0.4, 1.4))},
		{"hull", physics3d.ConvexHullShape(hull)},
		{"taperedCapsule", tCap},
		{"taperedCylinder", tCyl},
		{"cone", cone},
	}

	tapereds := []struct {
		name  string
		shape physics3d.Shape
	}{
		{"taperedCapsule", tCap},
		{"taperedCylinder", tCyl},
		{"cone", cone},
	}

	for _, a := range tapereds {
		for _, o := range others {
			// Overlapping placement.
			bOver := o.shape.Translated(physics3d.Vec3{X: 0.45, Y: 0.1})
			c := physics3d.TestShapes(a.shape, bOver)
			if !c.Hit {
				t.Errorf("%s vs %s: expected overlap hit", a.name, o.name)
				continue
			}
			if !approxF32(c.Normal.Len(), 1, 1e-3) || !(c.Depth > 0) {
				t.Errorf("%s vs %s: bad contact normal=%v depth=%v", a.name, o.name, c.Normal, c.Depth)
				continue
			}
			// Shifting A by Normal * (Depth + slop) must separate the shapes.
			sepA := a.shape.Translated(c.Normal.Scale(c.Depth + 2e-3))
			if after := physics3d.TestShapes(sepA, bOver); after.Hit {
				t.Errorf("%s vs %s: still overlapping after pushing by Normal*Depth: %+v", a.name, o.name, after)
			}

			// Separated placement -> ClosestPoints must match non-overlap.
			bFar := o.shape.Translated(physics3d.Vec3{X: 4.0})
			if cf := physics3d.TestShapes(a.shape, bFar); cf.Hit {
				t.Errorf("%s vs %s: unexpected far hit %+v", a.name, o.name, cf)
			}
			_, _, dist, ov := physics3d.ClosestPoints(a.shape, bFar)
			if ov || !(dist > 1.0) {
				t.Errorf("%s vs %s far ClosestPoints = (dist=%v, overlap=%v), want > 1 and false", a.name, o.name, dist, ov)
			}
		}
	}

	// Cone resting upright on a flat static floor must settle stably without falling through.
	w := physics3d.NewWorld()
	w.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 10, Y: 0.5, Z: 10}}), physics3d.Vec3{Y: -0.5}))
	coneBody := w.AddBody(physics3d.NewDynamicBody(cone, physics3d.Vec3{Y: 1.5}, 2.0))
	for range 120 {
		w.Step(time.Second / 60)
	}
	// Cone half-height is 1.0, floor top is Y=0 => cone center should rest around Y=1.0.
	if !(coneBody.Pos.Y >= 0.85) || !(coneBody.Pos.Y <= 1.15) {
		t.Fatalf("resting cone Y = %v, want ~1.0", coneBody.Pos.Y)
	}
}

func TestTaperedShapesRaycast(t *testing.T) {
	// 1. TaperedCapsule: bottom sphere A=(0,-1,0) r=0.6, top sphere B=(0,1,0) r=0.2.
	tc := physics3d.TaperedCapsule{A: physics3d.Vec3{Y: -1}, B: physics3d.Vec3{Y: 1}, RadiusA: 0.6, RadiusB: 0.2}
	tcShape := physics3d.TaperedCapsuleShape(tc)

	// Hit bottom cap from below: bottom is at Y = -1.6.
	h, ok := physics3d.RaycastShape(physics3d.Ray{Origin: physics3d.Vec3{Y: -5}, Dir: physics3d.Vec3{Y: 1}, MaxDist: 10}, tcShape)
	if !ok || !approxF32(h.Distance, 3.4, 1e-4) || !approxVec32(h.Normal, physics3d.Vec3{Y: -1}, 1e-4) {
		t.Fatalf("taperedCapsule bottom cap raycast = (%+v, %v), want dist=3.4 normal=(0,-1,0)", h, ok)
	}
	// Hit top cap from above: top is at Y = 1.2.
	h, ok = physics3d.RaycastShape(physics3d.Ray{Origin: physics3d.Vec3{Y: 5}, Dir: physics3d.Vec3{Y: -1}, MaxDist: 10}, tcShape)
	if !ok || !approxF32(h.Distance, 3.8, 1e-4) || !approxVec32(h.Normal, physics3d.Vec3{Y: 1}, 1e-4) {
		t.Fatalf("taperedCapsule top cap raycast = (%+v, %v), want dist=3.8 normal=(0,1,0)", h, ok)
	}
	// Hit tapered side horizontally at Y=0: sinA = (0.6-0.2)/2 = 0.2, cosA = sqrt(0.96).
	// Radius at Y=0 is (0.6 - 0.2*0)/cosA? Wait: rCone(z=1) = (0.6 - 1*0.2)/cosA = 0.4/sqrt(0.96).
	cosA := float32(math.Sqrt(0.96))
	wantR0 := float32(0.4) / cosA
	h, ok = physics3d.RaycastShape(physics3d.Ray{Origin: physics3d.Vec3{X: 5}, Dir: physics3d.Vec3{X: -1}, MaxDist: 10}, tcShape)
	if !ok || !approxF32(h.Distance, 5-wantR0, 1e-4) || !approxVec32(h.Normal, physics3d.Vec3{X: cosA, Y: 0.2}, 1e-4) {
		t.Fatalf("taperedCapsule side raycast = (%+v, %v), want dist=%v normal=(%v, 0.2, 0)", h, ok, 5-wantR0, cosA)
	}
	// Origin inside hits at T=0 with normal -Dir.
	h, ok = physics3d.RaycastShape(physics3d.Ray{Origin: physics3d.Vec3{Y: 0}, Dir: physics3d.Vec3{X: 1}, MaxDist: 10}, tcShape)
	if !ok || h.T != 0 || !approxVec32(h.Normal, physics3d.Vec3{X: -1}, 1e-5) {
		t.Fatalf("taperedCapsule inside raycast = (%+v, %v)", h, ok)
	}

	// 2. Exact Cone: base at Y=-1 (r=1), apex at Y=+1 (r=0).
	cone := physics3d.VerticalCone(physics3d.Vec3{}, 1.0, 2.0)
	coneShape := physics3d.TaperedCylinderShape(cone)

	// Exact apex hit straight down along -Y.
	h, ok = physics3d.RaycastShape(physics3d.Ray{Origin: physics3d.Vec3{Y: 4}, Dir: physics3d.Vec3{Y: -1}, MaxDist: 10}, coneShape)
	if !ok || !approxF32(h.Distance, 3.0, 1e-4) || !approxVec32(h.Point, physics3d.Vec3{Y: 1}, 1e-4) || !approxVec32(h.Normal, physics3d.Vec3{Y: 1}, 1e-4) {
		t.Fatalf("cone apex raycast = (%+v, %v), want dist=3 point=(0,1,0) normal=(0,1,0)", h, ok)
	}
	// Miss above apex (must NOT hit phantom upper nappe!).
	if hm, ok := physics3d.RaycastShape(physics3d.Ray{Origin: physics3d.Vec3{X: 3, Y: 1.5}, Dir: physics3d.Vec3{X: -1}, MaxDist: 10}, coneShape); ok {
		t.Fatalf("cone ray above apex unexpectedly hit phantom nappe: %+v", hm)
	}
	// Hit bottom base cap from below.
	h, ok = physics3d.RaycastShape(physics3d.Ray{Origin: physics3d.Vec3{X: 0.3, Y: -4}, Dir: physics3d.Vec3{Y: 1}, MaxDist: 10}, coneShape)
	if !ok || !approxF32(h.Distance, 3.0, 1e-4) || !approxVec32(h.Normal, physics3d.Vec3{Y: -1}, 1e-4) {
		t.Fatalf("cone base raycast = (%+v, %v), want dist=3 normal=(0,-1,0)", h, ok)
	}
	// Hit slanted side at Y=0 (radius = 0.5). Normal = (2/sqrt(5), 1/sqrt(5), 0).
	invS5 := float32(1.0 / math.Sqrt(5))
	h, ok = physics3d.RaycastShape(physics3d.Ray{Origin: physics3d.Vec3{X: 4, Y: 0}, Dir: physics3d.Vec3{X: -1}, MaxDist: 10}, coneShape)
	if !ok || !approxF32(h.Distance, 3.5, 1e-4) || !approxVec32(h.Normal, physics3d.Vec3{X: 2 * invS5, Y: invS5}, 1e-4) {
		t.Fatalf("cone side raycast = (%+v, %v), want dist=3.5 normal=(%v, %v, 0)", h, ok, 2*invS5, invS5)
	}
	// Origin inside cone.
	h, ok = physics3d.RaycastShape(physics3d.Ray{Origin: physics3d.Vec3{Y: -0.5}, Dir: physics3d.Vec3{Z: 1}, MaxDist: 10}, coneShape)
	if !ok || h.T != 0 || !approxVec32(h.Normal, physics3d.Vec3{Z: -1}, 1e-5) {
		t.Fatalf("cone inside raycast = (%+v, %v)", h, ok)
	}
}

func TestTaperedShapesShapeCast(t *testing.T) {
	wall := physics3d.BoxShape(physics3d.Box{Center: physics3d.Vec3{X: 5}, HalfExtents: physics3d.Vec3{X: 0.5, Y: 3, Z: 3}})
	// Wall left face is at X = 4.5.

	// TaperedCapsule with max radius 0.6 at X=0 swept +10 along X -> contacts wall at X = 4.5 - 0.6 = 3.9 => T = 0.39.
	tCap := physics3d.TaperedCapsuleShape(physics3d.VerticalTaperedCapsule(physics3d.Vec3{}, 0.6, 0.2, 2.2))
	h, ok := physics3d.ShapeCastShape(tCap, physics3d.Vec3{X: 10}, wall)
	if !ok || !approxF32(h.T, 0.39, 1e-3) || !approxVec32(h.Normal, physics3d.Vec3{X: -1}, 1e-3) {
		t.Fatalf("taperedCapsule shapecast vs box = (%+v, %v), want T=0.39 normal=(-1,0,0)", h, ok)
	}

	// Cone with base radius 0.8 at X=0 swept +10 along X -> contacts wall at X = 4.5 - 0.8 = 3.7 => T = 0.37.
	cone := physics3d.TaperedCylinderShape(physics3d.VerticalCone(physics3d.Vec3{}, 0.8, 2.0))
	h, ok = physics3d.ShapeCastShape(cone, physics3d.Vec3{X: 10}, wall)
	if !ok || !approxF32(h.T, 0.37, 1e-3) || !approxVec32(h.Normal, physics3d.Vec3{X: -1}, 1e-3) {
		t.Fatalf("cone shapecast vs box = (%+v, %v), want T=0.37 normal=(-1,0,0)", h, ok)
	}

	// Moving away misses.
	if _, ok := physics3d.ShapeCastShape(cone, physics3d.Vec3{X: -10}, wall); ok {
		t.Fatal("cone shapecast moving away unexpectedly hit")
	}

	// World.ShapeCast against a TaperedCylinder body and a TriMesh floor.
	w := physics3d.NewWorld()
	targetBody := w.AddBody(physics3d.NewStaticBody(cone, physics3d.Vec3{X: 4}))
	wh, ok := w.ShapeCast(tCap, physics3d.Vec3{}, physics3d.QuatIdentity(), physics3d.Vec3{X: 10})
	if !ok || wh.Body != targetBody || !(wh.T > 0) || !(wh.T < 0.4) {
		t.Fatalf("World.ShapeCast taperedCapsule vs cone = (%+v, %v)", wh, ok)
	}

	// TriMesh ShapeCast with Cone dropping onto horizontal triangle at Y=0.
	tm := physics3d.NewTriMeshCollider(
		[]physics3d.Vec3{{-5, 0, -5}, {5, 0, -5}, {5, 0, 5}, {-5, 0, 5}},
		[]uint32{0, 2, 1, 0, 3, 2},
	)
	// Cone center at Y=4, half-height 1 -> bottom at Y=3; sweep Y=-6 -> hits at T = 3/6 = 0.5.
	th, ok := tm.ShapeCast(cone.Translated(physics3d.Vec3{Y: 4}), physics3d.Vec3{Y: -6})
	if !ok || !approxF32(th.T, 0.5, 1e-3) || !approxVec32(th.Normal, physics3d.Vec3{Y: 1}, 1e-3) {
		t.Fatalf("TriMesh.ShapeCast cone = (%+v, %v), want T=0.5 normal=(0,1,0)", th, ok)
	}
}

func TestTaperedShapesBuoyancyAndAreaContainment(t *testing.T) {
	w := physics3d.NewWorld()
	w.Gravity = physics3d.Vec3{Y: -10}

	// Large water pool covering [-10, 10]^3.
	water := physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 10, Y: 10, Z: 10}}), physics3d.Vec3{})
	water.IsTrigger = true
	water.Area = physics3d.AreaSettings{FluidDensity: 2.0}
	w.AddBody(water)

	// Submerged cone: V = pi, fluid density = 2 => displaced mass = 2*pi.
	// With body mass = 4*pi, buoyancy acceleration = -Gravity * (2*pi / 4*pi) = +5.0!
	cone := physics3d.VerticalCone(physics3d.Vec3{}, 1.0, 3.0)
	coneBody := w.AddBody(physics3d.NewDynamicBody(physics3d.TaperedCylinderShape(cone), physics3d.Vec3{}, float32(4*math.Pi)))
	// Submerged tapered capsule: volume V_tc, fluid density = 2, mass = 2*V_tc => neutral buoyancy (+10)!
	tc := physics3d.VerticalTaperedCapsule(physics3d.Vec3{}, 0.6, 0.25, 2.2)
	tcBody := w.AddBody(physics3d.NewDynamicBody(physics3d.TaperedCapsuleShape(tc), physics3d.Vec3{X: 4}, 2*tc.Volume()))

	dt := time.Second / 10
	w.Step(dt)
	// Net accel on cone = -10 + 5 = -5 -> after 0.1s, vel.Y ~ -0.5.
	if !(coneBody.Vel.Y <= -0.35) || !(coneBody.Vel.Y >= -0.65) {
		t.Fatalf("buoyant cone Vel.Y = %v, want ~ -0.5 (half gravity cancelled)", coneBody.Vel.Y)
	}
	// Net accel on neutrally buoyant tapered capsule = 0 -> Vel.Y ~ 0.
	if !approxF32(tcBody.Vel.Y, 0, 1e-2) {
		t.Fatalf("neutrally buoyant taperedCapsule Vel.Y = %v, want ~0", tcBody.Vel.Y)
	}

	// Area containment using a cone trigger shape: point inside wide base vs outside narrow apex.
	w2 := physics3d.NewWorld()
	w2.Gravity = physics3d.Vec3{Y: -10}
	coneArea := physics3d.NewStaticBody(physics3d.TaperedCylinderShape(physics3d.VerticalCone(physics3d.Vec3{}, 2.0, 4.0)), physics3d.Vec3{})
	coneArea.IsTrigger = true
	coneArea.Area = physics3d.AreaSettings{
		GravityMode: physics3d.AreaOverrideReplace,
		Gravity:     physics3d.Vec3{Y: 5},
	}
	w2.AddBody(coneArea)
	// Base at Y=-2 (r=2), apex at Y=+2 (r=0). At Y=-1.5, r=1.75 => (1.0, -1.5, 0) is INSIDE.
	if g := w2.GravityAt(physics3d.Vec3{X: 1.0, Y: -1.5}); !approxVec32(g, physics3d.Vec3{Y: 5}, 1e-4) {
		t.Fatalf("GravityAt inside cone base = %v, want (0,5,0)", g)
	}
	// At Y=+1.5, r=0.25 => (1.0, +1.5, 0) is OUTSIDE (even though inside AABB!).
	if g := w2.GravityAt(physics3d.Vec3{X: 1.0, Y: 1.5}); !approxVec32(g, physics3d.Vec3{Y: -10}, 1e-4) {
		t.Fatalf("GravityAt outside cone tip = %v, want (0,-10,0)", g)
	}
}

func TestTaperedShapesSnapshotRestoreAndEdges(t *testing.T) {
	buildWorld := func() *physics3d.World {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 12, Y: 0.5, Z: 12}}), physics3d.Vec3{Y: -0.5}))
		w.AddBody(physics3d.NewDynamicBody(
			physics3d.TaperedCapsuleShape(physics3d.VerticalTaperedCapsule(physics3d.Vec3{}, 0.5, 0.2, 2.0)),
			physics3d.Vec3{X: -1.5, Y: 2.0}, 3.0,
		))
		w.AddBody(physics3d.NewDynamicBody(
			physics3d.TaperedCylinderShape(physics3d.VerticalTaperedCylinder(physics3d.Vec3{}, 0.6, 0.25, 1.6)),
			physics3d.Vec3{X: 0, Y: 2.5}, 4.0,
		))
		w.AddBody(physics3d.NewDynamicBody(
			physics3d.TaperedCylinderShape(physics3d.VerticalCone(physics3d.Vec3{}, 0.7, 1.8)),
			physics3d.Vec3{X: 1.8, Y: 2.2}, 2.5,
		))
		return w
	}

	dt := time.Second / 60
	ref := buildWorld()
	for range 30 {
		ref.Step(dt)
	}
	snap := ref.Save()
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("Marshal snapshot: %v", err)
	}
	var decoded physics3d.WorldSnapshot
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("Unmarshal snapshot: %v", err)
	}

	restored := physics3d.NewWorld()
	if err := restored.Restore(decoded); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if restored.Checksum() != ref.Checksum() {
		t.Fatalf("checksum immediately after restore = %#x, want %#x", restored.Checksum(), ref.Checksum())
	}

	for range 60 {
		ref.Step(dt)
		restored.Step(dt)
	}
	if restored.Checksum() != ref.Checksum() {
		t.Fatalf("checksum 60 steps after restore = %#x, want %#x", restored.Checksum(), ref.Checksum())
	}

	// Wireframe edges return non-empty finite segments.
	if e := physics3d.TaperedCapsuleEdges(physics3d.VerticalTaperedCapsule(physics3d.Vec3{}, 0.5, 0.2, 2.0), 12); len(e) == 0 {
		t.Fatal("TaperedCapsuleEdges returned empty slice")
	}
	if e := physics3d.TaperedCylinderEdges(physics3d.VerticalCone(physics3d.Vec3{}, 0.5, 2.0), 12); len(e) == 0 {
		t.Fatal("TaperedCylinderEdges returned empty slice for cone")
	}
}

func TestTaperedShapesTiltedInertiaBoundsAndRaycasts(t *testing.T) {
	// Tilted TaperedCapsule along (1, 1, 1) direction.
	axis := physics3d.Vec3{X: 1, Y: 1, Z: 1}.Norm()
	tc := physics3d.TaperedCapsule{
		A:       axis.Scale(-1.2),
		B:       axis.Scale(1.2),
		RadiusA: 0.6,
		RadiusB: 0.2,
	}
	tcShape := physics3d.TaperedCapsuleShape(tc)
	bCap := tcShape.Bounds()
	// Verify bounds tightly enclose both endpoint spheres.
	wantMinCap := physics3d.Vec3{
		X: min(tc.A.X-tc.RadiusA, tc.B.X-tc.RadiusB),
		Y: min(tc.A.Y-tc.RadiusA, tc.B.Y-tc.RadiusB),
		Z: min(tc.A.Z-tc.RadiusA, tc.B.Z-tc.RadiusB),
	}
	wantMaxCap := physics3d.Vec3{
		X: max(tc.A.X+tc.RadiusA, tc.B.X+tc.RadiusB),
		Y: max(tc.A.Y+tc.RadiusA, tc.B.Y+tc.RadiusB),
		Z: max(tc.A.Z+tc.RadiusA, tc.B.Z+tc.RadiusB),
	}
	if !approxVec32(bCap.Min(), wantMinCap, 1e-4) || !approxVec32(bCap.Max(), wantMaxCap, 1e-4) {
		t.Fatalf("tilted taperedCapsule bounds = [%v, %v], want [%v, %v]", bCap.Min(), bCap.Max(), wantMinCap, wantMaxCap)
	}

	propsCap := physics3d.ComputeCompoundMassProperties([]physics3d.CompoundChild{{Shape: tcShape}}, 5.0)
	// Axis along (1,1,1)/sqrt(3) with I_perp > I_axis yields strictly negative equal off-diagonals XY == XZ == YZ < 0.
	if !(propsCap.Inertia.XY < -1e-3) || !approxF32(propsCap.Inertia.XY, propsCap.Inertia.XZ, 1e-4) || !approxF32(propsCap.Inertia.XY, propsCap.Inertia.YZ, 1e-4) {
		t.Fatalf("tilted taperedCapsule off-diagonal inertia = (XY=%v, XZ=%v, YZ=%v), want equal negative", propsCap.Inertia.XY, propsCap.Inertia.XZ, propsCap.Inertia.YZ)
	}
	// Trace invariants: Tr(I) = I_axis + 2*I_perp must equal vertical counterpart's trace.
	vertCap := physics3d.TaperedCapsule{A: physics3d.Vec3{Y: -1.2}, B: physics3d.Vec3{Y: 1.2}, RadiusA: 0.6, RadiusB: 0.2}
	propsVertCap := physics3d.ComputeCompoundMassProperties([]physics3d.CompoundChild{{Shape: physics3d.TaperedCapsuleShape(vertCap)}}, 5.0)
	trTilt := propsCap.Inertia.XX + propsCap.Inertia.YY + propsCap.Inertia.ZZ
	trVert := propsVertCap.Inertia.XX + propsVertCap.Inertia.YY + propsVertCap.Inertia.ZZ
	if !approxF32(trTilt, trVert, 1e-3) {
		t.Fatalf("tilted taperedCapsule inertia trace = %v, want %v", trTilt, trVert)
	}

	// Tilted Cone along (1, 1, 1) direction.
	cone := physics3d.TaperedCylinder{
		A:       axis.Scale(-1.0),
		B:       axis.Scale(1.0),
		RadiusA: 0.8,
		RadiusB: 0,
	}
	coneShape := physics3d.TaperedCylinderShape(cone)
	bCone := coneShape.Bounds()
	// Disk normal is axis = (1,1,1)/sqrt(3); extent along each axis is sqrt(1 - 1/3) * rA = sqrt(2/3)*0.8.
	diskExt := float32(math.Sqrt(2.0/3.0)) * cone.RadiusA
	wantMinCone := physics3d.Vec3{X: cone.A.X - diskExt, Y: cone.A.Y - diskExt, Z: cone.A.Z - diskExt}
	wantMaxCone := physics3d.Vec3{X: cone.B.X, Y: cone.B.Y, Z: cone.B.Z}
	if !approxVec32(bCone.Min(), wantMinCone, 1e-4) || !approxVec32(bCone.Max(), wantMaxCone, 1e-4) {
		t.Fatalf("tilted cone bounds = [%v, %v], want [%v, %v]", bCone.Min(), bCone.Max(), wantMinCone, wantMaxCone)
	}
	propsCone := physics3d.ComputeCompoundMassProperties([]physics3d.CompoundChild{{Shape: coneShape}}, 4.0)
	if !(propsCone.Inertia.XY < -1e-3) || !approxF32(propsCone.Inertia.XY, propsCone.Inertia.XZ, 1e-4) || !approxF32(propsCone.Inertia.XY, propsCone.Inertia.YZ, 1e-4) {
		t.Fatalf("tilted cone off-diagonal inertia = (XY=%v, XZ=%v, YZ=%v), want equal negative", propsCone.Inertia.XY, propsCone.Inertia.XZ, propsCone.Inertia.YZ)
	}

	// Ray straight down the tilted cone axis hits the exact apex B with normal = axis.
	apexStart := cone.B.Add(axis.Scale(3.0))
	h, ok := physics3d.RaycastShape(physics3d.Ray{Origin: apexStart, Dir: axis.Scale(-1), MaxDist: 10}, coneShape)
	if !ok || !approxF32(h.Distance, 3.0, 1e-4) || !approxVec32(h.Point, cone.B, 1e-4) || !approxVec32(h.Normal, axis, 1e-4) {
		t.Fatalf("tilted cone apex raycast = (%+v, %v), want dist=3 point=%v normal=%v", h, ok, cone.B, axis)
	}
	// Ray straight up the tilted tapered capsule axis hits bottom sphere A with normal = -axis.
	capStart := tc.A.Sub(axis.Scale(3.0))
	h, ok = physics3d.RaycastShape(physics3d.Ray{Origin: capStart, Dir: axis, MaxDist: 10}, tcShape)
	if !ok || !approxF32(h.Distance, 3.0-tc.RadiusA, 1e-4) || !approxVec32(h.Normal, axis.Scale(-1), 1e-4) {
		t.Fatalf("tilted taperedCapsule bottom raycast = (%+v, %v), want dist=%v normal=%v", h, ok, 3.0-tc.RadiusA, axis.Scale(-1))
	}
}

func TestTaperedRaycastNearParallelGeneratorAndApex(t *testing.T) {
	// Vertical cone: base at Y=-1 (r=1), apex at Y=+1 (r=0).
	// Generator along +X goes from (1, -1, 0) to (0, 1, 0): dir = (-1, 2, 0)/sqrt(5).
	cone := physics3d.VerticalCone(physics3d.Vec3{}, 1.0, 2.0)
	coneShape := physics3d.TaperedCylinderShape(cone)

	// Ray exactly parallel to the +X generator, shifted inward by 0.25 in X from below base:
	// enters flat base at Y=-1, X=0.75 (inside r=1) and must hit cleanly without NaN or catastrophic cancellation.
	genDir := physics3d.Vec3{X: -1, Y: 2, Z: 0}.Norm()
	origin := physics3d.Vec3{X: 0.75, Y: -1, Z: 0}.Sub(genDir.Scale(3.0))
	h, ok := physics3d.RaycastShape(physics3d.Ray{Origin: origin, Dir: genDir, MaxDist: 10}, coneShape)
	if !ok || !approxF32(h.Distance, 3.0, 1e-4) || !approxVec32(h.Normal, physics3d.Vec3{Y: -1}, 1e-4) {
		t.Fatalf("generator-parallel cone raycast = (%+v, %v), want dist=3 normal=(0,-1,0)", h, ok)
	}

	// Ray nearly parallel to the generator (perturbed by 1e-5 in X so qa is tiny and Citardauq matters):
	// starts above and slightly inside the slant, hits the opposite slanted side cleanly.
	nearGen := physics3d.Vec3{X: -1 + 1e-5, Y: 2, Z: 0}.Norm()
	nearOrigin := physics3d.Vec3{X: 0.4, Y: 0.0, Z: 0}.Add(nearGen.Scale(2.0))
	h, ok = physics3d.RaycastShape(physics3d.Ray{Origin: nearOrigin, Dir: nearGen.Scale(-1), MaxDist: 10}, coneShape)
	if !ok || !(h.Distance > 0) || !approxF32(h.Normal.Len(), 1.0, 1e-3) {
		t.Fatalf("near-generator-parallel cone raycast = (%+v, %v), want finite hit with unit normal", h, ok)
	}

	// Inverted cone (RadiusA=0 at Y=-1, RadiusB=1 at Y=+1) direct apex hit from below.
	invCone := physics3d.VerticalTaperedCylinder(physics3d.Vec3{}, 0, 1.0, 2.0)
	h, ok = physics3d.RaycastShape(physics3d.Ray{Origin: physics3d.Vec3{Y: -4}, Dir: physics3d.Vec3{Y: 1}, MaxDist: 10}, physics3d.TaperedCylinderShape(invCone))
	if !ok || !approxF32(h.Distance, 3.0, 1e-4) || !approxVec32(h.Point, physics3d.Vec3{Y: -1}, 1e-4) || !approxVec32(h.Normal, physics3d.Vec3{Y: -1}, 1e-4) {
		t.Fatalf("inverted cone apex raycast = (%+v, %v), want dist=3 point=(0,-1,0) normal=(0,-1,0)", h, ok)
	}

	// Nearly generator-parallel ray against TaperedCapsule (exercises Citardauq path in RaycastTaperedCapsule).
	tc := physics3d.TaperedCapsule{A: physics3d.Vec3{Y: -1}, B: physics3d.Vec3{Y: 1}, RadiusA: 0.8, RadiusB: 0.2}
	// sinA = 0.3, cosA = sqrt(0.91); generator direction in XY is (-0.3, sqrt(0.91), 0).
	tcGen := physics3d.Vec3{X: -0.3 + 1e-5, Y: float32(math.Sqrt(0.91)), Z: 0}.Norm()
	tcOrig := physics3d.Vec3{X: 0.2, Y: 0.0, Z: 0}.Add(tcGen.Scale(3.0))
	h, ok = physics3d.RaycastShape(physics3d.Ray{Origin: tcOrig, Dir: tcGen.Scale(-1), MaxDist: 10}, physics3d.TaperedCapsuleShape(tc))
	if !ok || !(h.Distance > 0) || !approxF32(h.Normal.Len(), 1.0, 1e-3) {
		t.Fatalf("near-generator-parallel taperedCapsule raycast = (%+v, %v), want finite hit", h, ok)
	}
}

func TestShapeCastEdgeCasesAndConvexCylinder(t *testing.T) {
	box := physics3d.BoxShape(physics3d.Box{Center: physics3d.Vec3{X: 5}, HalfExtents: physics3d.Vec3{X: 0.5, Y: 2, Z: 2}})
	tCap := physics3d.TaperedCapsuleShape(physics3d.VerticalTaperedCapsule(physics3d.Vec3{}, 0.6, 0.2, 2.2))
	cone := physics3d.TaperedCylinderShape(physics3d.VerticalCone(physics3d.Vec3{}, 0.8, 2.0))
	cyl := physics3d.CylinderShape(physics3d.VerticalCylinder(physics3d.Vec3{}, 0.5, 2.0))
	hull, err := physics3d.NewConvexHull([]physics3d.Vec3{
		{X: -0.5, Y: -0.5, Z: -0.5}, {X: 0.5, Y: -0.5, Z: -0.5}, {X: 0.5, Y: 0.5, Z: -0.5}, {X: -0.5, Y: 0.5, Z: -0.5},
		{X: -0.5, Y: -0.5, Z: 0.5}, {X: 0.5, Y: -0.5, Z: 0.5}, {X: 0.5, Y: 0.5, Z: 0.5}, {X: -0.5, Y: 0.5, Z: 0.5},
	}, 16)
	if err != nil {
		t.Fatal(err)
	}
	hullShape := physics3d.ConvexHullShape(hull)

	// 1. Initial overlap returns T == 0.
	overBox := physics3d.BoxShape(physics3d.Box{Center: physics3d.Vec3{X: 0.2}, HalfExtents: physics3d.Vec3{X: 0.5, Y: 1, Z: 1}})
	for _, tc := range []struct {
		name string
		s    physics3d.Shape
	}{
		{"taperedCapsule", tCap},
		{"cone", cone},
		{"cylinder", cyl},
		{"convexHull", hullShape},
	} {
		h, ok := physics3d.ShapeCastShape(tc.s, physics3d.Vec3{X: 5}, overBox)
		if !ok || h.T != 0 {
			t.Errorf("%s initial overlap ShapeCast = (%+v, %v), want ok=true T=0", tc.name, h, ok)
		}
		// Zero-length sweep while overlapping also hits at T == 0.
		h0, ok0 := physics3d.ShapeCastShape(tc.s, physics3d.Vec3{}, overBox)
		if !ok0 || h0.T != 0 {
			t.Errorf("%s zero-length overlapping ShapeCast = (%+v, %v), want ok=true T=0", tc.name, h0, ok0)
		}
		// Zero-length sweep while separated misses.
		if _, okSep := physics3d.ShapeCastShape(tc.s, physics3d.Vec3{}, box); okSep {
			t.Errorf("%s zero-length separated ShapeCast unexpectedly hit", tc.name)
		}
	}

	// 2. ShapeConvexHull and ShapeCylinder ShapeCast against box at X=4.5 (radius/half-extent 0.5 => X=4.0 => T=0.4).
	hCyl, ok := physics3d.ShapeCastShape(cyl, physics3d.Vec3{X: 10}, box)
	if !ok || !approxF32(hCyl.T, 0.4, 1e-3) || !approxVec32(hCyl.Normal, physics3d.Vec3{X: -1}, 1e-3) {
		t.Fatalf("cylinder ShapeCast = (%+v, %v), want T=0.4 normal=(-1,0,0)", hCyl, ok)
	}
	hHull, ok := physics3d.ShapeCastShape(hullShape, physics3d.Vec3{X: 10}, box)
	if !ok || !approxF32(hHull.T, 0.4, 1e-3) || !approxVec32(hHull.Normal, physics3d.Vec3{X: -1}, 1e-3) {
		t.Fatalf("convexHull ShapeCast = (%+v, %v), want T=0.4 normal=(-1,0,0)", hHull, ok)
	}

	// 3. Oblique sweep of a sphere against a tapered capsule (margin-only overshoot bisection path).
	sph := physics3d.SphereShape(physics3d.Sphere{Center: physics3d.Vec3{X: -3, Y: 0.4}, Radius: 0.4})
	hObl, ok := physics3d.ShapeCastShape(sph, physics3d.Vec3{X: 6, Y: -0.3}, tCap)
	if !ok || !(hObl.T > 0) || !(hObl.T < 1) {
		t.Fatalf("oblique sphere vs taperedCapsule ShapeCast = (%+v, %v), want T in (0, 1)", hObl, ok)
	}
	// Just before hObl.T, shapes must not deeply interpenetrate.
	cAt := physics3d.TestShapes(sph.Translated(physics3d.Vec3{X: 6, Y: -0.3}.Scale(hObl.T)), tCap)
	if cAt.Hit && !(cAt.Depth <= 2e-2) {
		t.Fatalf("ShapeCast hit T=%v penetrated too deeply (depth=%v)", hObl.T, cAt.Depth)
	}
}

func TestWorldChecksumSensitiveToTaperedFields(t *testing.T) {
	checksumFor := func(s physics3d.Shape) uint64 {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewDynamicBody(s, physics3d.Vec3{Y: 2}, 2.0))
		return w.Checksum()
	}

	baseCap := physics3d.TaperedCapsule{A: physics3d.Vec3{Y: -1}, B: physics3d.Vec3{Y: 1}, RadiusA: 0.6, RadiusB: 0.2}
	cBaseCap := checksumFor(physics3d.TaperedCapsuleShape(baseCap))
	capMutants := []struct {
		name string
		tc   physics3d.TaperedCapsule
	}{
		{"RadiusA", physics3d.TaperedCapsule{A: baseCap.A, B: baseCap.B, RadiusA: 0.65, RadiusB: baseCap.RadiusB}},
		{"RadiusB", physics3d.TaperedCapsule{A: baseCap.A, B: baseCap.B, RadiusA: baseCap.RadiusA, RadiusB: 0.25}},
		{"A", physics3d.TaperedCapsule{A: physics3d.Vec3{X: 0.1, Y: -1}, B: baseCap.B, RadiusA: baseCap.RadiusA, RadiusB: baseCap.RadiusB}},
		{"B", physics3d.TaperedCapsule{A: baseCap.A, B: physics3d.Vec3{X: 0.1, Y: 1}, RadiusA: baseCap.RadiusA, RadiusB: baseCap.RadiusB}},
	}
	for _, m := range capMutants {
		if got := checksumFor(physics3d.TaperedCapsuleShape(m.tc)); got == cBaseCap {
			t.Errorf("Checksum did not change when mutating TaperedCapsule.%s", m.name)
		}
	}

	baseCyl := physics3d.TaperedCylinder{A: physics3d.Vec3{Y: -1}, B: physics3d.Vec3{Y: 1}, RadiusA: 0.7, RadiusB: 0.3}
	cBaseCyl := checksumFor(physics3d.TaperedCylinderShape(baseCyl))
	cylMutants := []struct {
		name string
		tc   physics3d.TaperedCylinder
	}{
		{"RadiusA", physics3d.TaperedCylinder{A: baseCyl.A, B: baseCyl.B, RadiusA: 0.75, RadiusB: baseCyl.RadiusB}},
		{"RadiusB", physics3d.TaperedCylinder{A: baseCyl.A, B: baseCyl.B, RadiusA: baseCyl.RadiusA, RadiusB: 0.0}},
		{"A", physics3d.TaperedCylinder{A: physics3d.Vec3{Z: 0.1, Y: -1}, B: baseCyl.B, RadiusA: baseCyl.RadiusA, RadiusB: baseCyl.RadiusB}},
		{"B", physics3d.TaperedCylinder{A: baseCyl.A, B: physics3d.Vec3{Z: 0.1, Y: 1}, RadiusA: baseCyl.RadiusA, RadiusB: baseCyl.RadiusB}},
	}
	for _, m := range cylMutants {
		if got := checksumFor(physics3d.TaperedCylinderShape(m.tc)); got == cBaseCyl {
			t.Errorf("Checksum did not change when mutating TaperedCylinder.%s", m.name)
		}
	}
}
