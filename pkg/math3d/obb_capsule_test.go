package math3d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func TestOBBBasicCornersAndAABB(t *testing.T) {
	b := math3d.OBB{
		Center:   math3d.Vec3{X: 1, Y: 2, Z: 3},
		HalfSize: math3d.Vec3{X: 2, Y: 1, Z: 0.5},
		Rotation: math3d.QuatFromAxisAngle(math3d.Vec3Up(), math3d.DegToRad(45)),
	}
	if b.Empty() {
		t.Fatal("valid OBB reported Empty")
	}

	corners := b.Corners()
	worldAABB := b.AABB()
	fromCorners := math3d.AABBEmpty()
	for _, c := range corners {
		fromCorners = fromCorners.ExpandPoint(c)
		// Each corner is at distance |HalfSize| from Center.
		wantDist := b.HalfSize.Len()
		if gotDist := c.Dist(b.Center); !math3d.ApproxEqual(gotDist, wantDist, 1e-5) {
			t.Fatalf("corner %v dist=%v, want %v", c, gotDist, wantDist)
		}
	}
	if !worldAABB.Min.ApproxEqual(fromCorners.Min, 1e-5) || !worldAABB.Max.ApproxEqual(fromCorners.Max, 1e-5) {
		t.Fatalf("OBB.AABB()=%v, want tight corner AABB=%v", worldAABB, fromCorners)
	}

	// Zero and non-finite rotations are sanitized to identity.
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	for _, rot := range []math3d.Quat{
		{},
		{X: nan, Y: 0, Z: 0, W: 1},
		{X: inf, Y: 0, Z: 0, W: 1},
		{X: 0, Y: 0, Z: 0, W: 5}, // unnormalized identity
	} {
		o := math3d.OBB{Center: math3d.Vec3{X: 1}, HalfSize: math3d.Vec3{X: 2, Y: 3, Z: 4}, Rotation: rot}
		got := o.AABB()
		want := math3d.AABB{Min: math3d.Vec3{X: -1, Y: -3, Z: -4}, Max: math3d.Vec3{X: 3, Y: 3, Z: 4}}
		if !got.Min.ApproxEqual(want.Min, 1e-5) || !got.Max.ApproxEqual(want.Max, 1e-5) {
			t.Fatalf("sanitized rot %v: AABB=%v, want %v", rot, got, want)
		}
	}
}

func TestOBBEdgeCasesEmptyAndNonFinite(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	invalids := []math3d.OBB{
		{Center: math3d.Vec3Zero(), HalfSize: math3d.Vec3{X: -1, Y: 1, Z: 1}},
		{Center: math3d.Vec3{X: nan}, HalfSize: math3d.Vec3One()},
		{Center: math3d.Vec3{Y: inf}, HalfSize: math3d.Vec3One()},
		{Center: math3d.Vec3Zero(), HalfSize: math3d.Vec3{X: 1, Y: nan, Z: 1}},
		{Center: math3d.Vec3Zero(), HalfSize: math3d.Vec3{X: 1, Y: 1, Z: inf}},
	}
	valid := math3d.OBB{Center: math3d.Vec3Zero(), HalfSize: math3d.Vec3One(), Rotation: math3d.QuatIdentity()}
	ray := math3d.Ray{Origin: math3d.Vec3{Z: 5}, Dir: math3d.Vec3Forward()}

	for i, inv := range invalids {
		if !inv.Empty() {
			t.Fatalf("case %d: expected Empty", i)
		}
		if !inv.AABB().Empty() {
			t.Fatalf("case %d: expected empty AABB", i)
		}
		if inv.ContainsPoint(math3d.Vec3Zero()) {
			t.Fatalf("case %d: empty OBB must not contain origin", i)
		}
		if inv.IntersectsOBB(valid) || valid.IntersectsOBB(inv) {
			t.Fatalf("case %d: empty OBB must not intersect valid OBB", i)
		}
		if inv.IntersectsAABB(valid.AABB()) {
			t.Fatalf("case %d: empty OBB must not intersect AABB", i)
		}
		if inv.IntersectsSphere(math3d.Sphere{Radius: 10}) {
			t.Fatalf("case %d: empty OBB must not intersect Sphere", i)
		}
		if _, _, hit := inv.IntersectRay(ray); hit {
			t.Fatalf("case %d: empty OBB must not hit ray", i)
		}
		if got := inv.ClosestPoint(math3d.Vec3{X: 2}); got != (math3d.Vec3{X: 2}) {
			t.Fatalf("case %d: empty ClosestPoint=%v, want unchanged", i, got)
		}
	}

	// Non-finite query inputs against a valid OBB.
	if valid.ContainsPoint(math3d.Vec3{X: nan}) || valid.ContainsPoint(math3d.Vec3{Y: inf}) {
		t.Fatal("valid OBB must not contain non-finite point")
	}
	if valid.IntersectsSphere(math3d.Sphere{Center: math3d.Vec3{X: nan}, Radius: 1}) {
		t.Fatal("valid OBB must not intersect NaN sphere")
	}
	if valid.IntersectsSphere(math3d.Sphere{Radius: -0.1}) || valid.IntersectsSphere(math3d.Sphere{Radius: nan}) {
		t.Fatal("valid OBB must not intersect negative/NaN radius sphere")
	}
	if _, _, hit := valid.IntersectRay(math3d.Ray{Origin: math3d.Vec3{X: nan}, Dir: math3d.Vec3Forward()}); hit {
		t.Fatal("NaN ray origin must not hit")
	}
	if _, _, hit := valid.IntersectRay(math3d.Ray{Origin: math3d.Vec3Zero(), Dir: math3d.Vec3{Z: inf}}); hit {
		t.Fatal("Inf ray dir must not hit")
	}
}

func TestOBBContainsClosestAndSphere(t *testing.T) {
	// 45° rotated box around Y: HalfSize (2, 1, 1) at (1, 0, 0).
	rot := math3d.QuatFromAxisAngle(math3d.Vec3Up(), math3d.DegToRad(45))
	b := math3d.OBB{
		Center:   math3d.Vec3{X: 1, Y: 0, Z: 0},
		HalfSize: math3d.Vec3{X: 2, Y: 1, Z: 1},
		Rotation: rot,
	}

	// Interior and local-axis surface points.
	localX := rot.RotateVec3(math3d.Vec3UnitX())
	localZ := rot.RotateVec3(math3d.Vec3UnitZ())

	inside := b.Center.Add(localX.Scale(1.9)).Add(localZ.Scale(0.9))
	if !b.ContainsPoint(inside) {
		t.Fatalf("expected %v inside OBB", inside)
	}
	if got := b.ClosestPoint(inside); !got.ApproxEqual(inside, 1e-5) {
		t.Fatalf("ClosestPoint(inside)=%v, want %v", got, inside)
	}

	// Point outside along local +X at distance 3 from center (1 unit outside face).
	outside := b.Center.Add(localX.Scale(3))
	if b.ContainsPoint(outside) {
		t.Fatalf("expected %v outside OBB", outside)
	}
	wantClosest := b.Center.Add(localX.Scale(2))
	if got := b.ClosestPoint(outside); !got.ApproxEqual(wantClosest, 1e-5) {
		t.Fatalf("ClosestPoint(outside)=%v, want %v", got, wantClosest)
	}

	// Sphere tests against rotated face.
	if !b.IntersectsSphere(math3d.Sphere{Center: outside, Radius: 1.001}) {
		t.Fatal("sphere should intersect OBB face")
	}
	if b.IntersectsSphere(math3d.Sphere{Center: outside, Radius: 0.999}) {
		t.Fatal("sphere should not intersect OBB face")
	}
	if !b.IntersectsSphere(math3d.Sphere{Center: inside, Radius: 0}) {
		t.Fatal("zero-radius sphere inside OBB should intersect")
	}

	// Degenerate zero-extent point OBB.
	ptBox := math3d.OBB{Center: math3d.Vec3{X: 3, Y: 4, Z: 5}, HalfSize: math3d.Vec3Zero()}
	if !ptBox.ContainsPoint(ptBox.Center) {
		t.Fatal("point OBB must contain its center")
	}
	if ptBox.ContainsPoint(math3d.Vec3{X: 3.01, Y: 4, Z: 5}) {
		t.Fatal("point OBB must not contain offset point")
	}
	if got := ptBox.ClosestPoint(math3d.Vec3Zero()); !got.ApproxEqual(ptBox.Center, 1e-6) {
		t.Fatalf("point OBB ClosestPoint=%v, want %v", got, ptBox.Center)
	}
}

func TestOBBIntersectsOBBSAT15Axes(t *testing.T) {
	// 1. Face separation along each of A's and B's axes.
	base := math3d.OBB{Center: math3d.Vec3Zero(), HalfSize: math3d.Vec3One(), Rotation: math3d.QuatIdentity()}
	for _, offset := range []math3d.Vec3{
		{X: 2.01}, {X: -2.01}, {Y: 2.01}, {Y: -2.01}, {Z: 2.01}, {Z: -2.01},
	} {
		other := math3d.OBB{Center: offset, HalfSize: math3d.Vec3One(), Rotation: math3d.QuatIdentity()}
		if base.IntersectsOBB(other) || other.IntersectsOBB(base) {
			t.Fatalf("expected face separation at offset %v", offset)
		}
	}

	// Touching face exactly.
	touch := math3d.OBB{Center: math3d.Vec3{X: 2}, HalfSize: math3d.Vec3One(), Rotation: math3d.QuatIdentity()}
	if !base.IntersectsOBB(touch) {
		t.Fatal("touching faces must intersect")
	}

	// 2. True edge-edge cross-axis separation (all 6 face axes overlap!).
	// Box A: axis-aligned unit cube [-1, 1]^3.
	// Box B: rotated 45° around Z then 45° around X? Even simpler and exact:
	// Box A is rotated 45° around Z (diamond in XY, half-extent sqrt(2) along X and Y, 1 along Z).
	// Wait: use two cubes where A is axis-aligned [-1, 1]^3, and B is rotated by
	// 45° around Y then 45° around X (or two long beams crossing at 90°).
	// Canonical edge-edge-only separation:
	// Cube A: HalfSize (1, 1, 1) at origin, rotated 45° around Z (edges along (1,1,0)/sqrt2, (-1,1,0)/sqrt2, (0,0,1)).
	// Cube B: HalfSize (1, 1, 1) at (d, 0, d), rotated 45° around Y (edges along (1,0,-1)/sqrt2, (0,1,0), (1,0,1)/sqrt2).
	// Wait: let's construct an exact analytic edge-edge case!
	// A = axis-aligned cube [-1, 1]^3.
	// B = cube [-1, 1]^3 rotated 45° around Z, placed at (1 + sqrt(2) - eps, ...)? No, in 2D XY plane face normals separate it.
	// In 3D: take A = axis-aligned cube [-1, 1]^3 (edges X, Y, Z).
	// Take B = rotated 45° around Z then 45° around X, placed along the (1, 1, 1) corner diagonal!
	// Better yet: two long thin rods/beams A (along X, HalfSize (5, 0.5, 0.5)) and B (along Z, HalfSize (0.5, 0.5, 5))
	// tilted so their face normals all overlap, separated ONLY by A_edge × B_edge:
	// Rotate A by 45° around X (so A's long edge is X, and its Y/Z faces are at 45° in YZ).
	// Rotate B by 45° around Z (so B's long edge is Z, and its X/Y faces are at 45° in XY).
	// Now place B at (0, d, 0):
	//   A's projection onto Y = sqrt(2)/2 * (0.5 + 0.5) = sqrt(2)/2 ≈ 0.7071.
	//   Wait: B's projection onto Y = sqrt(2)/2 * (0.5 + 0.5) = sqrt(2)/2 ≈ 0.7071!
	//   Axis L = uA[0] × uB[2] = X × Z = -Y!
	//   What are the 6 face normals?
	//   A's normals: (1,0,0), (0, c, s), (0, -s, c) -> ALL overlap B at y = 1.45 because B extends 5 along Z and 0.707 along X!
	//   B's normals: (c, s, 0), (-s, c, 0), (0, 0, 1) -> ALL overlap A at y = 1.45 because A extends 5 along X and 0.707 along Z!
	//   ONLY the edge-edge cross axis uA[0] × uB[2] = -Y has combined radius = 0.7071 + 0.7071 = sqrt(2) ≈ 1.41421356!
	//   So at y = 1.43 > sqrt(2), ALL 6 face axes overlap, and ONLY edge-edge SAT separates them!
	//   And at y = 1.40 < sqrt(2), they genuinely intersect!
	beamA := math3d.OBB{
		Center:   math3d.Vec3Zero(),
		HalfSize: math3d.Vec3{X: 5, Y: 0.5, Z: 0.5},
		Rotation: math3d.QuatFromAxisAngle(math3d.Vec3UnitX(), math3d.DegToRad(45)),
	}
	beamBSeparated := math3d.OBB{
		Center:   math3d.Vec3{Y: float32(math.Sqrt2) + 0.005},
		HalfSize: math3d.Vec3{X: 0.5, Y: 0.5, Z: 5},
		Rotation: math3d.QuatFromAxisAngle(math3d.Vec3UnitZ(), math3d.DegToRad(45)),
	}
	beamBOverlapping := math3d.OBB{
		Center:   math3d.Vec3{Y: float32(math.Sqrt2) - 0.005},
		HalfSize: math3d.Vec3{X: 0.5, Y: 0.5, Z: 5},
		Rotation: math3d.QuatFromAxisAngle(math3d.Vec3UnitZ(), math3d.DegToRad(45)),
	}
	if beamA.IntersectsOBB(beamBSeparated) || beamBSeparated.IntersectsOBB(beamA) {
		t.Fatal("edge-edge SAT failed to separate beams along uA[0] x uB[2]")
	}
	if !beamA.IntersectsOBB(beamBOverlapping) || !beamBOverlapping.IntersectsOBB(beamA) {
		t.Fatal("edge-edge SAT falsely separated overlapping beams")
	}

	// Same edge-edge test rotated arbitrarily into 3D space (verifying all axes & IntersectsAABB).
	worldRot := math3d.QuatFromEuler(0.6, 1.1, -0.4)
	worldM := math3d.TRS(math3d.Vec3{X: 7, Y: -3, Z: 2}, worldRot, math3d.Vec3One())
	beamAW := beamA.Transform(worldM)
	beamBSepW := beamBSeparated.Transform(worldM)
	beamBOvW := beamBOverlapping.Transform(worldM)
	if beamAW.IntersectsOBB(beamBSepW) || beamBSepW.IntersectsOBB(beamAW) {
		t.Fatal("transformed edge-edge SAT failed to separate")
	}
	if !beamAW.IntersectsOBB(beamBOvW) || !beamBOvW.IntersectsOBB(beamAW) {
		t.Fatal("transformed edge-edge SAT falsely separated")
	}

	// Edge-edge separation between a rotated OBB and an AABB.
	// AABB [-0.5, 0.5] x [-0.5, 0.5] x [-5, 5] rotated? Keep AABB axis-aligned [-0.5,0.5]x[y-0.5,y+0.5]x[-5,5]
	// Actually put B as axis-aligned AABB rotated 0°, and A rotated 45° around X at (0, 0, 0) and AABB at (0, 0, 0)?
	// Use A rotated 45° around X,Y,Z vs AABB where AABB overlaps A's AABB but is separated by an edge-edge axis.
	aabbSep := math3d.AABB{Min: math3d.Vec3{X: -5, Y: 1.3, Z: -0.5}, Max: math3d.Vec3{X: 5, Y: 2.3, Z: 0.5}}
	rotBox := math3d.OBB{
		Center:   math3d.Vec3Zero(),
		HalfSize: math3d.Vec3{X: 0.5, Y: 0.5, Z: 5},
		Rotation: math3d.QuatFromAxisAngle(math3d.Vec3UnitZ(), math3d.DegToRad(45)),
	}
	// rotBox extends to y = sqrt(2)/2 ≈ 0.7071; aabbSep starts at y = 1.3.
	if rotBox.IntersectsAABB(aabbSep) {
		t.Fatal("expected rotBox and aabbSep to be separated")
	}
	aabbHit := math3d.AABB{Min: math3d.Vec3{X: -5, Y: 0.6, Z: -0.5}, Max: math3d.Vec3{X: 5, Y: 1.6, Z: 0.5}}
	if !rotBox.IntersectsAABB(aabbHit) {
		t.Fatal("expected rotBox and aabbHit to intersect")
	}

	// 3. Parallel & near-parallel edge epsilon guard (must never produce false separation or NaN).
	for _, tinyAngle := range []float32{0, 1e-8, 1e-7, 1e-6, math.Pi / 2, math.Pi/2 + 1e-7, math.Pi} {
		rot1 := math3d.QuatIdentity()
		rot2 := math3d.QuatFromAxisAngle(math3d.Vec3Up(), tinyAngle)
		a := math3d.OBB{Center: math3d.Vec3Zero(), HalfSize: math3d.Vec3{X: 1, Y: 1, Z: 1}, Rotation: rot1}
		bHit := math3d.OBB{Center: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}, HalfSize: math3d.Vec3{X: 1, Y: 1, Z: 1}, Rotation: rot2}
		bMiss := math3d.OBB{Center: math3d.Vec3{X: 2.5, Y: 0, Z: 0}, HalfSize: math3d.Vec3{X: 1, Y: 1, Z: 1}, Rotation: rot2}
		if !a.IntersectsOBB(bHit) || !bHit.IntersectsOBB(a) {
			t.Fatalf("parallel-edge angle=%g falsely separated overlapping OBBs", tinyAngle)
		}
		if a.IntersectsOBB(bMiss) || bMiss.IntersectsOBB(a) {
			t.Fatalf("parallel-edge angle=%g falsely intersected separated OBBs", tinyAngle)
		}
	}
}

func TestOBBIntersectRay(t *testing.T) {
	// Rotated 45° around Y, centered at (2, 1, -3), HalfSize (1, 2, 3).
	rot := math3d.QuatFromAxisAngle(math3d.Vec3Up(), math3d.DegToRad(45))
	b := math3d.OBB{
		Center:   math3d.Vec3{X: 2, Y: 1, Z: -3},
		HalfSize: math3d.Vec3{X: 1, Y: 2, Z: 3},
		Rotation: rot,
	}

	// Ray along local -X entering face +X and exiting face -X.
	localX := rot.RotateVec3(math3d.Vec3UnitX())
	r := math3d.Ray{
		Origin: b.Center.Add(localX.Scale(5)),
		Dir:    localX.Neg(),
	}
	tMin, tMax, hit := b.IntersectRay(r)
	if !hit || !math3d.ApproxEqual(tMin, 4, 1e-4) || !math3d.ApproxEqual(tMax, 6, 1e-4) {
		t.Fatalf("rotated ray hit=(%v, %v, %v), want (4, 6, true)", tMin, tMax, hit)
	}
	// Symmetry with Ray.IntersectOBB.
	rtMin, rtMax, rHit := r.IntersectOBB(b)
	if rHit != hit || rtMin != tMin || rtMax != tMax {
		t.Fatalf("Ray.IntersectOBB mismatch: (%v,%v,%v) vs (%v,%v,%v)", rtMin, rtMax, rHit, tMin, tMax, hit)
	}

	// Non-unit direction scales t inversely while preserving hit points.
	rScaled := math3d.Ray{Origin: r.Origin, Dir: r.Dir.Scale(4)}
	stMin, stMax, sHit := b.IntersectRay(rScaled)
	if !sHit || !math3d.ApproxEqual(stMin, 1, 1e-4) || !math3d.ApproxEqual(stMax, 1.5, 1e-4) {
		t.Fatalf("non-unit ray hit=(%v, %v, %v), want (1, 1.5, true)", stMin, stMax, sHit)
	}

	// Ray starting inside OBB: tMin == 0, tMax == distance to exit face.
	rInside := math3d.Ray{Origin: b.Center, Dir: localX}
	inMin, inMax, inHit := b.IntersectRay(rInside)
	if !inHit || inMin != 0 || !math3d.ApproxEqual(inMax, 1, 1e-4) {
		t.Fatalf("inside ray=(%v, %v, %v), want (0, 1, true)", inMin, inMax, inHit)
	}

	// Ray pointing away misses.
	rAway := math3d.Ray{Origin: b.Center.Add(localX.Scale(5)), Dir: localX}
	if _, _, awayHit := b.IntersectRay(rAway); awayHit {
		t.Fatal("ray pointing away must miss")
	}

	// Ray parallel to local Y face slab (inside vs outside slab).
	rParHit := math3d.Ray{Origin: b.Center.Add(math3d.Vec3{Y: 1.5}).Add(localX.Scale(5)), Dir: localX.Neg()}
	if _, _, ok := b.IntersectRay(rParHit); !ok {
		t.Fatal("ray parallel to slab inside bounds should hit")
	}
	rParMiss := math3d.Ray{Origin: b.Center.Add(math3d.Vec3{Y: 2.5}).Add(localX.Scale(5)), Dir: localX.Neg()}
	if _, _, ok := b.IntersectRay(rParMiss); ok {
		t.Fatal("ray parallel to slab outside bounds should miss")
	}

	// Zero-direction ray.
	if z0, z1, ok := b.IntersectRay(math3d.Ray{Origin: b.Center}); !ok || z0 != 0 || z1 != 0 {
		t.Fatalf("zero-dir inside ray=(%v,%v,%v), want (0,0,true)", z0, z1, ok)
	}
	if _, _, ok := b.IntersectRay(math3d.Ray{Origin: b.Center.Add(math3d.Vec3{Y: 10})}); ok {
		t.Fatal("zero-dir outside ray must miss")
	}
}

func TestOBBFromAABBAndTransform(t *testing.T) {
	aabb := math3d.AABB{
		Min: math3d.Vec3{X: -1, Y: -2, Z: -3},
		Max: math3d.Vec3{X: 3, Y: 2, Z: 1},
	}

	// 1. Non-uniform scale + rotation + translation.
	pos := math3d.Vec3{X: 5, Y: -2, Z: 8}
	rot := math3d.QuatFromEuler(0.4, -0.7, 0.25)
	scale := math3d.Vec3{X: 2, Y: 0.5, Z: 3}
	m := math3d.TRS(pos, rot, scale)

	obb := math3d.OBBFromAABB(aabb, m)
	if obb.Empty() {
		t.Fatal("OBBFromAABB returned empty")
	}
	wantCenter := m.TransformPoint(aabb.Center())
	wantHalf := aabb.HalfExtents().Mul(scale)
	if !obb.Center.ApproxEqual(wantCenter, 1e-4) {
		t.Fatalf("Center=%v, want %v", obb.Center, wantCenter)
	}
	if !obb.HalfSize.ApproxEqual(wantHalf, 1e-4) {
		t.Fatalf("HalfSize=%v, want %v", obb.HalfSize, wantHalf)
	}
	if !obb.Rotation.ApproxEqual(rot, 1e-4) {
		t.Fatalf("Rotation=%v, want %v", obb.Rotation, rot)
	}

	// 2. Reflection / negative scale (det < 0) produces proper right-handed rotation and exact corner set.
	mRefl := math3d.TRS(pos, rot, math3d.Vec3{X: -2, Y: 0.5, Z: 3})
	obbRefl := math3d.OBBFromAABB(aabb, mRefl)
	if obbRefl.Empty() {
		t.Fatal("OBBFromAABB with reflection returned empty")
	}
	if !math3d.ApproxEqual(obbRefl.Rotation.Len(), 1, 1e-5) {
		t.Fatalf("reflected OBB rotation not unit: len=%v", obbRefl.Rotation.Len())
	}
	if !math3d.ApproxEqual(obbRefl.Rotation.ToMat3().Det(), 1, 1e-4) {
		t.Fatalf("reflected OBB rotation det=%v, want +1", obbRefl.Rotation.ToMat3().Det())
	}
	if !obbRefl.AABB().Min.ApproxEqual(aabb.Transform(mRefl).Min, 1e-4) ||
		!obbRefl.AABB().Max.ApproxEqual(aabb.Transform(mRefl).Max, 1e-4) {
		t.Fatalf("reflected OBB world AABB=%v, want %v", obbRefl.AABB(), aabb.Transform(mRefl))
	}

	// 3. Shear matrix: all 8 transformed corners must be enclosed by the transformed OBB.
	shear := math3d.Mat4Identity()
	shear[4] = 0.75 // x' = x + 0.75*y
	shear[8] = -0.5 // x' += -0.5*z
	obbShear := math3d.OBBFromAABB(aabb, shear)
	if obbShear.Empty() {
		t.Fatal("sheared OBB returned empty")
	}
	xs := [2]float32{aabb.Min.X, aabb.Max.X}
	ys := [2]float32{aabb.Min.Y, aabb.Max.Y}
	zs := [2]float32{aabb.Min.Z, aabb.Max.Z}
	for _, x := range xs {
		for _, y := range ys {
			for _, z := range zs {
				tp := shear.TransformPoint(math3d.Vec3{X: x, Y: y, Z: z})
				if got := obbShear.ClosestPoint(tp); !got.ApproxEqual(tp, 1e-4) {
					t.Fatalf("sheared corner %v not enclosed (closest=%v)", tp, got)
				}
			}
		}
	}

	// 4. Zero scale on 1, 2, and 3 axes produces valid degenerate OBBs.
	for _, sc := range []math3d.Vec3{
		{X: 0, Y: 2, Z: 3},
		{X: 2, Y: 0, Z: 0},
		{X: 0, Y: 0, Z: 0},
	} {
		o := math3d.OBBFromAABB(aabb, math3d.Scale(sc))
		if o.Empty() {
			t.Fatalf("zero-scale %v produced empty OBB", sc)
		}
		if !math3d.ApproxEqual(o.Rotation.ToMat3().Det(), 1, 1e-4) {
			t.Fatalf("zero-scale %v rotation det != 1", sc)
		}
	}

	// 5. Empty AABB or non-finite matrix yields empty OBB.
	if !math3d.OBBFromAABB(math3d.AABBEmpty(), math3d.Mat4Identity()).Empty() {
		t.Fatal("OBBFromAABB(empty) must be empty")
	}
	badM := math3d.Mat4Identity()
	badM[12] = float32(math.NaN())
	if !math3d.OBBFromAABB(aabb, badM).Empty() {
		t.Fatal("OBBFromAABB(NaN mat) must be empty")
	}
}

func TestCapsuleBasicContainsClosestAndSphere(t *testing.T) {
	c := math3d.Capsule{
		Start:  math3d.Vec3{Y: -2},
		End:    math3d.Vec3{Y: 2},
		Radius: 1,
	}
	if c.Empty() {
		t.Fatal("valid capsule reported empty")
	}
	wantAABB := math3d.AABB{
		Min: math3d.Vec3{X: -1, Y: -3, Z: -1},
		Max: math3d.Vec3{X: 1, Y: 3, Z: 1},
	}
	if got := c.AABB(); !got.Min.ApproxEqual(wantAABB.Min, 1e-6) || !got.Max.ApproxEqual(wantAABB.Max, 1e-6) {
		t.Fatalf("Capsule.AABB()=%v, want %v", got, wantAABB)
	}

	// Inside cylinder body and inside hemisphere cap.
	if !c.ContainsPoint(math3d.Vec3{X: 0.9, Y: 0}) {
		t.Fatal("expected radial interior point inside capsule")
	}
	if !c.ContainsPoint(math3d.Vec3{Y: 2.99}) {
		t.Fatal("expected cap interior point inside capsule")
	}
	if c.ContainsPoint(math3d.Vec3{X: 1.01, Y: 0}) {
		t.Fatal("expected point outside cylinder body")
	}
	if c.ContainsPoint(math3d.Vec3{Y: 3.01}) {
		t.Fatal("expected point outside hemisphere cap")
	}

	// ClosestPoint: inside returns p, outside clamps to cylinder or cap surface.
	inside := math3d.Vec3{X: 0.3, Y: 1.2, Z: -0.2}
	if got := c.ClosestPoint(inside); !got.ApproxEqual(inside, 1e-6) {
		t.Fatalf("ClosestPoint(inside)=%v, want %v", got, inside)
	}
	if got := c.ClosestPoint(math3d.Vec3{X: 5, Y: 0.5}); !got.ApproxEqual(math3d.Vec3{X: 1, Y: 0.5}, 1e-5) {
		t.Fatalf("ClosestPoint(radial)=%v, want (1, 0.5, 0)", got)
	}
	if got := c.ClosestPoint(math3d.Vec3{Y: 6}); !got.ApproxEqual(math3d.Vec3{Y: 3}, 1e-5) {
		t.Fatalf("ClosestPoint(cap)=%v, want (0, 3, 0)", got)
	}

	// Sphere intersections.
	if !c.IntersectsSphere(math3d.Sphere{Center: math3d.Vec3{X: 2.5}, Radius: 1.5}) {
		t.Fatal("touching sphere should intersect capsule")
	}
	if c.IntersectsSphere(math3d.Sphere{Center: math3d.Vec3{X: 2.51}, Radius: 1.5}) {
		t.Fatal("separated sphere must not intersect capsule")
	}
	if !c.IntersectsSphere(math3d.Sphere{Center: math3d.Vec3{Y: 4}, Radius: 1.001}) {
		t.Fatal("sphere touching top cap should intersect capsule")
	}

	// Degenerate Start == End reduces to Sphere.
	deg := math3d.Capsule{Start: math3d.Vec3{X: 1, Y: 2, Z: 3}, End: math3d.Vec3{X: 1, Y: 2, Z: 3}, Radius: 2}
	if !deg.ContainsPoint(math3d.Vec3{X: 3, Y: 2, Z: 3}) || deg.ContainsPoint(math3d.Vec3{X: 3.01, Y: 2, Z: 3}) {
		t.Fatal("degenerate capsule must match sphere containment")
	}
	if got := deg.ClosestPoint(math3d.Vec3{X: 6, Y: 2, Z: 3}); !got.ApproxEqual(math3d.Vec3{X: 3, Y: 2, Z: 3}, 1e-5) {
		t.Fatalf("degenerate ClosestPoint=%v, want (3,2,3)", got)
	}

	// Zero radius reduces to line segment.
	segCap := math3d.Capsule{Start: math3d.Vec3Zero(), End: math3d.Vec3{X: 4}, Radius: 0}
	if !segCap.ContainsPoint(math3d.Vec3{X: 2}) || segCap.ContainsPoint(math3d.Vec3{X: 2, Y: 1e-4}) {
		t.Fatal("zero-radius capsule containment mismatch")
	}
	if got := segCap.ClosestPoint(math3d.Vec3{X: 2, Y: 3}); !got.ApproxEqual(math3d.Vec3{X: 2}, 1e-5) {
		t.Fatalf("zero-radius ClosestPoint=%v, want (2,0,0)", got)
	}
}

func TestCapsuleIntersectsCapsule(t *testing.T) {
	// 1. Skew segments crossing at distance 1.5 along Y.
	a := math3d.Capsule{Start: math3d.Vec3{X: -3}, End: math3d.Vec3{X: 3}, Radius: 0.75}
	bHit := math3d.Capsule{Start: math3d.Vec3{Y: 1.5, Z: -3}, End: math3d.Vec3{Y: 1.5, Z: 3}, Radius: 0.76}
	bMiss := math3d.Capsule{Start: math3d.Vec3{Y: 1.5, Z: -3}, End: math3d.Vec3{Y: 1.5, Z: 3}, Radius: 0.74}
	if !a.IntersectsCapsule(bHit) || !bHit.IntersectsCapsule(a) {
		t.Fatal("skew capsules should intersect")
	}
	if a.IntersectsCapsule(bMiss) || bMiss.IntersectsCapsule(a) {
		t.Fatal("skew capsules should not intersect")
	}

	// 2. Parallel segments (same direction and antiparallel, overlapping and offset).
	p1 := math3d.Capsule{Start: math3d.Vec3Zero(), End: math3d.Vec3{X: 4}, Radius: 0.5}
	p2Hit := math3d.Capsule{Start: math3d.Vec3{X: 2, Y: 0.99}, End: math3d.Vec3{X: 6, Y: 0.99}, Radius: 0.5}
	p2Miss := math3d.Capsule{Start: math3d.Vec3{X: 2, Y: 1.01}, End: math3d.Vec3{X: 6, Y: 1.01}, Radius: 0.5}
	p2Anti := math3d.Capsule{Start: math3d.Vec3{X: 6, Y: 0.99}, End: math3d.Vec3{X: 2, Y: 0.99}, Radius: 0.5}
	if !p1.IntersectsCapsule(p2Hit) || !p1.IntersectsCapsule(p2Anti) {
		t.Fatal("parallel overlapping capsules should intersect")
	}
	if p1.IntersectsCapsule(p2Miss) {
		t.Fatal("parallel separated capsules should not intersect")
	}

	// 3. Collinear segments (overlapping, end-to-end touching, separated).
	colOv := math3d.Capsule{Start: math3d.Vec3{X: 3}, End: math3d.Vec3{X: 7}, Radius: 0.5}
	colTouch := math3d.Capsule{Start: math3d.Vec3{X: 5}, End: math3d.Vec3{X: 8}, Radius: 0.5}
	colSep := math3d.Capsule{Start: math3d.Vec3{X: 5.02}, End: math3d.Vec3{X: 8}, Radius: 0.5}
	if !p1.IntersectsCapsule(colOv) || !p1.IntersectsCapsule(colTouch) {
		t.Fatal("collinear overlapping/touching capsules should intersect")
	}
	if p1.IntersectsCapsule(colSep) {
		t.Fatal("collinear separated capsules should not intersect")
	}

	// 4. Degenerate (Start == End) capsules.
	deg1 := math3d.Capsule{Start: math3d.Vec3{X: 2, Y: 0.9}, End: math3d.Vec3{X: 2, Y: 0.9}, Radius: 0.5}
	deg2 := math3d.Capsule{Start: math3d.Vec3{X: 2, Y: 1.8}, End: math3d.Vec3{X: 2, Y: 1.8}, Radius: 0.5}
	if !p1.IntersectsCapsule(deg1) || !deg1.IntersectsCapsule(p1) {
		t.Fatal("normal vs degenerate capsule should intersect")
	}
	if !deg1.IntersectsCapsule(deg2) {
		t.Fatal("degenerate vs degenerate capsules within sum of radii should intersect")
	}
}

func TestCapsuleIntersectsAABB(t *testing.T) {
	box := math3d.AABB{Min: math3d.Vec3Zero(), Max: math3d.Vec3{X: 2, Y: 2, Z: 2}}

	// Long diagonal segment grazing corner (2, 2, 0) cleanly outside the box.
	// Line passes through (3, 1, 0) -> (1, 3, 0): closest point on line to corner (2, 2, 0)
	// is midpoint (2, 2, 0)?? Wait: (3+1)/2=2, (1+3)/2=2 -> distance 0!
	// Shift by +1 in X and Y: (4, 2, 0) -> (2, 4, 0), midpoint (3, 3, 0), distance to (2, 2, 0) is sqrt(2)!
	// Closest point to AABB center (1, 1, 1) is ALSO (3, 3, 0) (dist = 3),
	// so test an asymmetric long segment passing near corner (2, 2, 0):
	// Segment from (2 + d, 2 + d, -10) to (2 + d, 2 + d, 10) at distance d*sqrt(2) from the vertical edge (2, 2, z)!
	// For d = 0.5, exact distance to edge (2, 2, z) is sqrt(0.5) ≈ 0.70710678.
	edgeDist := float32(math.Sqrt(0.5))
	capHit := math3d.Capsule{
		Start:  math3d.Vec3{X: 2.5, Y: 2.5, Z: -10},
		End:    math3d.Vec3{X: 2.5, Y: 2.5, Z: 10},
		Radius: edgeDist + 1e-3,
	}
	capMiss := math3d.Capsule{
		Start:  math3d.Vec3{X: 2.5, Y: 2.5, Z: -10},
		End:    math3d.Vec3{X: 2.5, Y: 2.5, Z: 10},
		Radius: edgeDist - 1e-3,
	}
	if !capHit.IntersectsAABB(box) {
		t.Fatal("capsule grazing AABB edge within radius should intersect")
	}
	if capMiss.IntersectsAABB(box) {
		t.Fatal("capsule outside AABB edge radius must not intersect")
	}

	// Diagonal segment crossing multiple slab planes, closest point strictly in interior of segment near corner (2, 2, 2).
	// Segment from (3, 3, 0) to (3, 0, 3) has P(t) = (3, 3-3t, 3t).
	// Distance to box [0,2]^3: X is always 1 outside; for t in [1/3, 2/3], Y in [1,2] and Z in [1,2] are INSIDE [0,2],
	// so minimum exact distance to box is 1.0!
	diagHit := math3d.Capsule{Start: math3d.Vec3{X: 3, Y: 3, Z: 0}, End: math3d.Vec3{X: 3, Y: 0, Z: 3}, Radius: 1.001}
	diagMiss := math3d.Capsule{Start: math3d.Vec3{X: 3, Y: 3, Z: 0}, End: math3d.Vec3{X: 3, Y: 0, Z: 3}, Radius: 0.999}
	if !diagHit.IntersectsAABB(box) {
		t.Fatal("diagonal capsule should intersect AABB")
	}
	if diagMiss.IntersectsAABB(box) {
		t.Fatal("diagonal capsule must not intersect AABB")
	}

	// Zero-radius capsule (segment) intersecting vs missing AABB.
	segHit := math3d.Capsule{Start: math3d.Vec3{X: -1, Y: 1, Z: 1}, End: math3d.Vec3{X: 3, Y: 1, Z: 1}, Radius: 0}
	segMiss := math3d.Capsule{Start: math3d.Vec3{X: -1, Y: 3, Z: 1}, End: math3d.Vec3{X: 3, Y: 3, Z: 1}, Radius: 0}
	if !segHit.IntersectsAABB(box) || segMiss.IntersectsAABB(box) {
		t.Fatal("zero-radius capsule AABB test failed")
	}

	// Degenerate sphere capsule vs AABB.
	degCap := math3d.Capsule{Start: math3d.Vec3{X: 3, Y: 1, Z: 1}, End: math3d.Vec3{X: 3, Y: 1, Z: 1}, Radius: 1.001}
	if !degCap.IntersectsAABB(box) {
		t.Fatal("degenerate capsule should intersect AABB")
	}
}

func TestCapsuleIntersectRay(t *testing.T) {
	c := math3d.Capsule{
		Start:  math3d.Vec3{Y: -2},
		End:    math3d.Vec3{Y: 2},
		Radius: 1,
	}

	// 1. Radial hit on cylinder body.
	rRad := math3d.Ray{Origin: math3d.Vec3{X: -5, Y: 0.5}, Dir: math3d.Vec3UnitX()}
	t0, t1, hit := c.IntersectRay(rRad)
	if !hit || !math3d.ApproxEqual(t0, 4, 1e-4) || !math3d.ApproxEqual(t1, 6, 1e-4) {
		t.Fatalf("radial hit=(%v,%v,%v), want (4,6,true)", t0, t1, hit)
	}
	rt0, rt1, rHit := rRad.IntersectCapsule(c)
	if rHit != hit || rt0 != t0 || rt1 != t1 {
		t.Fatal("Ray.IntersectCapsule mismatch")
	}

	// 2. Ray parallel to capsule axis entering bottom cap (-3) and exiting top cap (+3).
	rPar := math3d.Ray{Origin: math3d.Vec3{Y: -6}, Dir: math3d.Vec3UnitY()}
	t0, t1, hit = c.IntersectRay(rPar)
	if !hit || !math3d.ApproxEqual(t0, 3, 1e-4) || !math3d.ApproxEqual(t1, 9, 1e-4) {
		t.Fatalf("axial parallel hit=(%v,%v,%v), want (3,9,true)", t0, t1, hit)
	}
	// Parallel offset by 0.6 inside radius 1 -> hemisphere cap at y = ±(2 + sqrt(1 - 0.36)) = ±2.8.
	rParOff := math3d.Ray{Origin: math3d.Vec3{X: 0.6, Y: -5}, Dir: math3d.Vec3UnitY()}
	t0, t1, hit = c.IntersectRay(rParOff)
	if !hit || !math3d.ApproxEqual(t0, 2.2, 1e-4) || !math3d.ApproxEqual(t1, 7.8, 1e-4) {
		t.Fatalf("offset axial hit=(%v,%v,%v), want (2.2,7.8,true)", t0, t1, hit)
	}
	// Parallel outside radius misses.
	if _, _, ok := c.IntersectRay(math3d.Ray{Origin: math3d.Vec3{X: 1.05, Y: -5}, Dir: math3d.Vec3UnitY()}); ok {
		t.Fatal("parallel ray outside radius must miss")
	}

	// 3. Oblique ray entering top hemisphere cap at (0, 3, 0) (t=0.5) and exiting cylinder side at (1, 1, 0) (t=1.5).
	rOblique := math3d.Ray{Origin: math3d.Vec3{X: -0.5, Y: 4}, Dir: math3d.Vec3{X: 1, Y: -2}}
	t0, t1, hit = c.IntersectRay(rOblique)
	if !hit || !math3d.ApproxEqual(t0, 0.5, 1e-4) || !math3d.ApproxEqual(t1, 1.5, 1e-4) {
		t.Fatalf("oblique hit=(%v,%v,%v), want (0.5, 1.5, true)", t0, t1, hit)
	}
	// Both entry and exit points must lie on the capsule surface (dist to segment == Radius).
	seg := math3d.Line3{Start: c.Start, End: c.End}
	for _, tt := range []float32{t0, t1} {
		pt := rOblique.At(tt)
		closest := seg.ClosestPointToPoint(pt, true)
		if d := pt.Dist(closest); !math3d.ApproxEqual(d, c.Radius, 1e-4) {
			t.Fatalf("oblique hit point %v dist to segment=%v, want %v", pt, d, c.Radius)
		}
	}
	// Oblique ray passing past top cap (min dist sqrt(1.8) > 1) misses cleanly.
	if _, _, ok := c.IntersectRay(math3d.Ray{Origin: math3d.Vec3{Y: 5}, Dir: math3d.Vec3{X: 1, Y: -2}}); ok {
		t.Fatal("oblique ray passing outside top cap must miss")
	}

	// 4. Ray starting inside capsule (cylinder body and hemisphere cap).
	rIn := math3d.Ray{Origin: math3d.Vec3{Y: 0}, Dir: math3d.Vec3UnitY()}
	t0, t1, hit = c.IntersectRay(rIn)
	if !hit || t0 != 0 || !math3d.ApproxEqual(t1, 3, 1e-4) {
		t.Fatalf("inside ray=(%v,%v,%v), want (0,3,true)", t0, t1, hit)
	}
	rInCap := math3d.Ray{Origin: math3d.Vec3{Y: 2.5}, Dir: math3d.Vec3UnitY()}
	t0, t1, hit = c.IntersectRay(rInCap)
	if !hit || t0 != 0 || !math3d.ApproxEqual(t1, 0.5, 1e-4) {
		t.Fatalf("inside-cap ray=(%v,%v,%v), want (0,0.5,true)", t0, t1, hit)
	}

	// 5. Distant ray origin (tests cancellation-free quadratic).
	rFar := math3d.Ray{Origin: math3d.Vec3{X: -10000, Y: 0}, Dir: math3d.Vec3UnitX()}
	t0, t1, hit = c.IntersectRay(rFar)
	if !hit || !math3d.ApproxEqual(t0, 9999, 1e-3) || !math3d.ApproxEqual(t1, 10001, 1e-3) {
		t.Fatalf("far ray=(%v,%v,%v), want (9999,10001,true)", t0, t1, hit)
	}

	// 6. Degenerate Start == End reduces to exact Sphere raycast.
	deg := math3d.Capsule{Start: math3d.Vec3{Z: -5}, End: math3d.Vec3{Z: -5}, Radius: 2}
	rSph := math3d.Ray{Origin: math3d.Vec3{Z: 5}, Dir: math3d.Vec3Forward()}
	t0, t1, hit = deg.IntersectRay(rSph)
	if !hit || !math3d.ApproxEqual(t0, 8, 1e-4) || !math3d.ApproxEqual(t1, 12, 1e-4) {
		t.Fatalf("degenerate sphere capsule ray=(%v,%v,%v), want (8,12,true)", t0, t1, hit)
	}

	// 7. Invalid/empty capsule & non-finite inputs.
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	badCaps := []math3d.Capsule{
		{Radius: -1},
		{Radius: nan},
		{Start: math3d.Vec3{X: inf}, Radius: 1},
		{End: math3d.Vec3{Y: nan}, Radius: 1},
	}
	for i, bc := range badCaps {
		if !bc.Empty() || !bc.AABB().Empty() {
			t.Fatalf("bad capsule %d must be empty", i)
		}
		if bc.ContainsPoint(math3d.Vec3Zero()) || bc.IntersectsSphere(math3d.Sphere{Radius: 10}) ||
			bc.IntersectsCapsule(c) || bc.IntersectsAABB(c.AABB()) {
			t.Fatalf("bad capsule %d must not intersect", i)
		}
		if _, _, ok := bc.IntersectRay(rRad); ok {
			t.Fatalf("bad capsule %d must not hit ray", i)
		}
	}
	if _, _, ok := c.IntersectRay(math3d.Ray{Origin: math3d.Vec3{X: nan}, Dir: math3d.Vec3UnitX()}); ok {
		t.Fatal("NaN ray origin must miss capsule")
	}
	if z0, z1, ok := c.IntersectRay(math3d.Ray{Origin: math3d.Vec3Zero()}); !ok || z0 != 0 || z1 != 0 {
		t.Fatalf("zero-dir inside capsule=(%v,%v,%v), want (0,0,true)", z0, z1, ok)
	}
	if _, _, ok := c.IntersectRay(math3d.Ray{Origin: math3d.Vec3{X: 10}}); ok {
		t.Fatal("zero-dir outside capsule must miss")
	}
}

func TestOBBAdversarialRegressions(t *testing.T) {
	// 1. Small-scale (1e-13) edge-edge SAT separation: tolerance must scale with length, not dimensionless lLen.
	const s = float32(1e-13)
	beamA := math3d.OBB{
		Center:   math3d.Vec3Zero(),
		HalfSize: math3d.Vec3{X: 5 * s, Y: 0.5 * s, Z: 0.5 * s},
		Rotation: math3d.QuatFromAxisAngle(math3d.Vec3UnitX(), math3d.DegToRad(45)),
	}
	beamBSep := math3d.OBB{
		Center:   math3d.Vec3{Y: float32(math.Sqrt2)*s + 0.05*s},
		HalfSize: math3d.Vec3{X: 0.5 * s, Y: 0.5 * s, Z: 5 * s},
		Rotation: math3d.QuatFromAxisAngle(math3d.Vec3UnitZ(), math3d.DegToRad(45)),
	}
	beamBHit := math3d.OBB{
		Center:   math3d.Vec3{Y: float32(math.Sqrt2)*s - 0.05*s},
		HalfSize: math3d.Vec3{X: 0.5 * s, Y: 0.5 * s, Z: 5 * s},
		Rotation: math3d.QuatFromAxisAngle(math3d.Vec3UnitZ(), math3d.DegToRad(45)),
	}
	if beamA.IntersectsOBB(beamBSep) || beamBSep.IntersectsOBB(beamA) {
		t.Fatal("1e-13 scale edge-edge SAT falsely reported intersection")
	}
	if !beamA.IntersectsOBB(beamBHit) || !beamBHit.IntersectsOBB(beamA) {
		t.Fatal("1e-13 scale edge-edge SAT falsely reported separation")
	}

	// 2. Projective Mat4 in OBB.Transform must enclose all 8 transformed corners.
	proj := math3d.Perspective(math3d.DegToRad(60), 1.5, 0.5, 50)
	viewBox := math3d.OBB{
		Center:   math3d.Vec3{X: 0.5, Y: -0.25, Z: -5},
		HalfSize: math3d.Vec3{X: 1, Y: 0.75, Z: 1},
		Rotation: math3d.QuatFromEuler(0.2, 0.4, -0.3),
	}
	projOBB := viewBox.Transform(proj)
	if projOBB.Empty() {
		t.Fatal("projective OBB.Transform returned empty")
	}
	for _, corner := range viewBox.Corners() {
		tp := proj.TransformPoint(corner)
		if got := projOBB.ClosestPoint(tp); !got.ApproxEqual(tp, 1e-4) {
			t.Fatalf("projective corner %v not enclosed (closest=%v)", tp, got)
		}
	}

	// 3. Huge and tiny unnormalized Rotation quaternions normalize cleanly in float64.
	hugeQ := math3d.Quat{X: 0, Y: 1e20, Z: 0, W: 1e20} // 90 deg around +Y
	hugeBox := math3d.OBB{Center: math3d.Vec3Zero(), HalfSize: math3d.Vec3{X: 2, Y: 1, Z: 0.5}, Rotation: hugeQ}
	wantHugeAABB := math3d.AABB{Min: math3d.Vec3{X: -0.5, Y: -1, Z: -2}, Max: math3d.Vec3{X: 0.5, Y: 1, Z: 2}}
	if got := hugeBox.AABB(); !got.Min.ApproxEqual(wantHugeAABB.Min, 1e-5) || !got.Max.ApproxEqual(wantHugeAABB.Max, 1e-5) {
		t.Fatalf("huge Quat OBB AABB=%v, want %v", got, wantHugeAABB)
	}
	tinyQ := math3d.Quat{X: 0, Y: 1e-20, Z: 0, W: 0} // 180 deg around +Y
	tinyBox := math3d.OBB{Center: math3d.Vec3Zero(), HalfSize: math3d.Vec3{X: 2, Y: 1, Z: 0.5}, Rotation: tinyQ}
	wantTinyAABB := math3d.AABB{Min: math3d.Vec3{X: -2, Y: -1, Z: -0.5}, Max: math3d.Vec3{X: 2, Y: 1, Z: 0.5}}
	if got := tinyBox.AABB(); !got.Min.ApproxEqual(wantTinyAABB.Min, 1e-5) || !got.Max.ApproxEqual(wantTinyAABB.Max, 1e-5) {
		t.Fatalf("tiny Quat OBB AABB=%v, want %v", got, wantTinyAABB)
	}

	// 4. Large-AABB OBBFromAABB and OBB.IntersectsAABB avoid float32 Min+Max / Max-Min overflow.
	hugeSpan := math3d.AABB{Min: math3d.Vec3{X: -2e38, Y: -1, Z: -1}, Max: math3d.Vec3{X: 2e38, Y: 1, Z: 1}}
	farBox := math3d.AABB{Min: math3d.Vec3{X: 2e38, Y: -1, Z: -1}, Max: math3d.Vec3{X: 3e38, Y: 1, Z: 1}}
	if o := math3d.OBBFromAABB(hugeSpan, math3d.Mat4Identity()); o.Empty() || !math3d.ApproxEqual(o.HalfSize.X, 2e38, 1e32) {
		t.Fatalf("OBBFromAABB(hugeSpan) overflowed or empty: %+v", o)
	}
	if o := math3d.OBBFromAABB(farBox, math3d.Mat4Identity()); o.Empty() || !math3d.ApproxEqual(o.Center.X, 2.5e38, 1e32) {
		t.Fatalf("OBBFromAABB(farBox) overflowed or empty: %+v", o)
	}
	unitOBB := math3d.OBB{Center: math3d.Vec3Zero(), HalfSize: math3d.Vec3One(), Rotation: math3d.QuatIdentity()}
	if !unitOBB.IntersectsAABB(hugeSpan) {
		t.Fatal("unit OBB must intersect hugeSpan AABB")
	}
	if unitOBB.IntersectsAABB(farBox) {
		t.Fatal("unit OBB must not intersect farBox AABB")
	}

	// 5. Tiny Ray.Dir causing float32 overflow must return miss rather than +Inf.
	tinyDirRay := math3d.Ray{Origin: math3d.Vec3{X: -10}, Dir: math3d.Vec3{X: 1e-38}}
	if t0, t1, hit := unitOBB.IntersectRay(tinyDirRay); hit {
		t.Fatalf("tiny Ray.Dir overflow expected miss, got (%v, %v, true)", t0, t1)
	}
}

func TestCapsuleAdversarialRegressions(t *testing.T) {
	// 1. Clustered slab crossings (t1 - t0 < 1e-15) in Capsule.IntersectsAABB.
	unitBox := math3d.AABB{Min: math3d.Vec3Zero(), Max: math3d.Vec3One()}
	longCap1 := math3d.Capsule{
		Start:  math3d.Vec3{X: -1e15, Y: 0.5, Z: 0.5},
		End:    math3d.Vec3{X: 1e15, Y: 0.5, Z: 0.5},
		Radius: 0.1,
	}
	if !longCap1.IntersectsAABB(unitBox) {
		t.Fatal("long capsule (t1-t0 = 5e-16) passing through unit box must intersect")
	}
	longCap2 := math3d.Capsule{
		Start:  math3d.Vec3{X: -1e16, Y: 0.5, Z: 0.5},
		End:    math3d.Vec3{X: 1e16, Y: 0.5, Z: 0.5},
		Radius: 0,
	}
	if !longCap2.IntersectsAABB(unitBox) {
		t.Fatal("zero-radius long capsule (t1-t0 = 5e-17) piercing unit box must intersect")
	}

	// 2. Nearly-parallel distant rays missing the capsule must not false-hit.
	cap := math3d.Capsule{Start: math3d.Vec3Zero(), End: math3d.Vec3{Y: 2}, Radius: 1}
	// Tilt 1e-9 (aCyl == 1e-18 * dLenSq): origin at y=-1e10 has x=0 (inside cylinder at t=0),
	// but reaches x=10 at y=0 (misses by 9 units).
	if t0, t1, hit := cap.IntersectRay(math3d.Ray{
		Origin: math3d.Vec3{Y: -1e10},
		Dir:    math3d.Vec3{X: 1e-9, Y: 1},
	}); hit {
		t.Fatalf("nearly-parallel distant ray (1e-9 tilt) false-hit: (%v, %v)", t0, t1)
	}
	// Tilt 1e-15 (aCyl <= 1e-28 * dLenSq parallel branch): origin at y=-1e17 has x=0 at t=0,
	// but x=100 at the capsule midpoint y=1.
	if t0, t1, hit := cap.IntersectRay(math3d.Ray{
		Origin: math3d.Vec3{Y: -1e17},
		Dir:    math3d.Vec3{X: 1e-15, Y: 1},
	}); hit {
		t.Fatalf("ultra-nearly-parallel distant ray (1e-15 tilt) false-hit: (%v, %v)", t0, t1)
	}

	// 3. Radius == 0 raycast (direct hit, axial parallel hit, skew miss).
	segCap := math3d.Capsule{Start: math3d.Vec3Zero(), End: math3d.Vec3{Y: 4}, Radius: 0}
	if t0, t1, hit := segCap.IntersectRay(math3d.Ray{Origin: math3d.Vec3{X: -3, Y: 2}, Dir: math3d.Vec3UnitX()}); !hit || !math3d.ApproxEqual(t0, 3, 1e-5) || !math3d.ApproxEqual(t1, 3, 1e-5) {
		t.Fatalf("zero-radius direct ray hit=(%v,%v,%v), want (3,3,true)", t0, t1, hit)
	}
	if t0, t1, hit := segCap.IntersectRay(math3d.Ray{Origin: math3d.Vec3{Y: -2}, Dir: math3d.Vec3UnitY()}); !hit || !math3d.ApproxEqual(t0, 2, 1e-5) || !math3d.ApproxEqual(t1, 6, 1e-5) {
		t.Fatalf("zero-radius axial ray hit=(%v,%v,%v), want (2,6,true)", t0, t1, hit)
	}
	if _, _, hit := segCap.IntersectRay(math3d.Ray{Origin: math3d.Vec3{X: -3, Y: 2, Z: 1e-3}, Dir: math3d.Vec3UnitX()}); hit {
		t.Fatal("zero-radius skew ray must miss")
	}

	// 4. Tiny-segment (1e-13) IntersectsCapsule must not collapse segment to Start.
	cTinyA := math3d.Capsule{Start: math3d.Vec3Zero(), End: math3d.Vec3{X: 1e-13}, Radius: 1e-14}
	cTinyBHit := math3d.Capsule{Start: math3d.Vec3{X: 9e-14, Y: 1e-14}, End: math3d.Vec3{X: 2e-13, Y: 1e-14}, Radius: 1e-14}
	cTinyBMiss := math3d.Capsule{Start: math3d.Vec3{X: 9e-14, Y: 5e-14}, End: math3d.Vec3{X: 2e-13, Y: 5e-14}, Radius: 1e-14}
	if !cTinyA.IntersectsCapsule(cTinyBHit) || !cTinyBHit.IntersectsCapsule(cTinyA) {
		t.Fatal("1e-13 segment capsules overlapping near End must intersect")
	}
	if cTinyA.IntersectsCapsule(cTinyBMiss) || cTinyBMiss.IntersectsCapsule(cTinyA) {
		t.Fatal("1e-13 segment capsules separated must not intersect")
	}

	// 5. Tiny Ray.Dir float32 overflow must return miss rather than +Inf.
	if t0, t1, hit := cap.IntersectRay(math3d.Ray{Origin: math3d.Vec3{X: -10, Y: 1}, Dir: math3d.Vec3{X: 1e-38}}); hit {
		t.Fatalf("capsule tiny Ray.Dir overflow expected miss, got (%v, %v, true)", t0, t1)
	}
}
