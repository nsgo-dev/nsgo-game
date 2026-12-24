package csg_test

import (
	"math"
	"math/rand/v2"
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d/csg"
)

// assertClosedConsistentlyWound checks that every welded edge is shared by exactly two faces with opposite half-edge directions.
func assertClosedConsistentlyWound(t *testing.T, label string, m mesh3d.Mesh) (euler int) {
	t.Helper()
	_, _, _, euler, boundary, nonManifold := meshTopology(m)
	if boundary != 0 || nonManifold != 0 {
		t.Fatalf("%s: not watertight: boundary=%d nonManifold=%d euler=%d", label, boundary, nonManifold, euler)
	}
	const quant = 1e4
	type qKey struct{ x, y, z int64 }
	weld := make(map[qKey]int)
	vid := make([]int, len(m.Positions))
	for i, p := range m.Positions {
		k := qKey{
			x: int64(math.Round(float64(p.X) * quant)),
			y: int64(math.Round(float64(p.Y) * quant)),
			z: int64(math.Round(float64(p.Z) * quant)),
		}
		id, ok := weld[k]
		if !ok {
			id = len(weld)
			weld[k] = id
		}
		vid[i] = id
	}
	type dirEdge struct{ a, b int }
	dirCount := make(map[dirEdge]int)
	for i := 0; i+2 < len(m.Indices); i += 3 {
		a, b, c := vid[m.Indices[i]], vid[m.Indices[i+1]], vid[m.Indices[i+2]]
		if a == b || b == c || c == a {
			continue
		}
		dirCount[dirEdge{a, b}]++
		dirCount[dirEdge{b, c}]++
		dirCount[dirEdge{c, a}]++
	}
	for e, cnt := range dirCount {
		if cnt != 1 {
			t.Fatalf("%s: directed edge %v used %d times, want 1 (inconsistent winding)", label, e, cnt)
		}
		if dirCount[dirEdge{e.b, e.a}] != 1 {
			t.Fatalf("%s: directed edge %v has no opposite half-edge (inconsistent winding)", label, e)
		}
	}
	return euler
}

func TestPolygonHolesDepthMode(t *testing.T) {
	outer := vec2s([2]float32{-1, -1}, [2]float32{1, -1}, [2]float32{1, 1}, [2]float32{-1, 1})
	hole := vec2s([2]float32{-0.4, -0.4}, [2]float32{-0.4, 0.4}, [2]float32{0.4, 0.4}, [2]float32{0.4, -0.4})
	const depth = float32(0.3)

	solid, err := csg.Polygon{
		Points: outer,
		Holes:  [][]math3d.Vec2{hole},
		Mode:   csg.PolygonDepth,
		Depth:  depth,
	}.Build()
	if err != nil {
		t.Fatalf("depth washer: %v", err)
	}
	res := solid.ToMesh()
	assertValidMesh(t, res)
	euler := assertClosedConsistentlyWound(t, "depth washer", res.Mesh)
	if euler != 0 {
		t.Errorf("depth washer Euler = %d, want 0 (genus 1)", euler)
	}
	wantVol := (2.0*2.0 - 0.8*0.8) * float64(depth)
	assertApprox(t, "depth washer volume", res.Volume(), wantVol, 1e-4)

	// Verify hole wall normals point toward the hole center (0, 0) and outer wall normals point outward.
	holeWallTris := 0
	outerWallTris := 0
	for i := 0; i+2 < len(res.Mesh.Indices); i += 3 {
		i0, i1, i2 := res.Mesh.Indices[i], res.Mesh.Indices[i+1], res.Mesh.Indices[i+2]
		p0, p1, p2 := res.Mesh.Positions[i0], res.Mesh.Positions[i1], res.Mesh.Positions[i2]
		n := res.Mesh.Normals[i0]
		if math.Abs(float64(n.Z)) > 0.5 {
			continue // cap triangle
		}
		cx := float64(p0.X+p1.X+p2.X) / 3.0
		cy := float64(p0.Y+p1.Y+p2.Y) / 3.0
		dotFromCenter := cx*float64(n.X) + cy*float64(n.Y)
		distFromCenter := math.Hypot(cx, cy)
		if distFromCenter < 0.7 {
			holeWallTris++
			if !(dotFromCenter < -0.3) {
				t.Errorf("hole wall tri at (%.2f, %.2f) has normal %v not pointing toward hole center", cx, cy, n)
			}
		} else {
			outerWallTris++
			if !(dotFromCenter > 0.3) {
				t.Errorf("outer wall tri at (%.2f, %.2f) has normal %v not pointing outward", cx, cy, n)
			}
		}
	}
	if holeWallTris != 8 {
		t.Errorf("holeWallTris = %d, want 8 (4 quads)", holeWallTris)
	}
	if outerWallTris != 8 {
		t.Errorf("outerWallTris = %d, want 8 (4 quads)", outerWallTris)
	}
}

func TestPolygonHolesConcaveMultipleCapsPreserveArea(t *testing.T) {
	outer := vec2s(
		[2]float32{0.814833, 0}, [2]float32{2.8446443, 1.6423562},
		[2]float32{1.0337788, 1.7905574}, [2]float32{0, 3.6148167},
		[2]float32{-0.5575152, 0.96564466}, [2]float32{-3.3840241, 1.9537673},
		[2]float32{-3.1991532, 0}, [2]float32{-3.369376, -1.9453101},
		[2]float32{-0.9844844, -1.705182}, [2]float32{0, -3.8702328},
		[2]float32{0.89557546, -1.5511823}, [2]float32{3.183961, -1.8382607},
	)
	holes := [][]math3d.Vec2{
		vec2s([2]float32{-0.15910715, 0.00025269}, [2]float32{0.083100945, 0.00025269}, [2]float32{0.083100945, 0.14938828}, [2]float32{-0.15910715, 0.14938828}),
		vec2s([2]float32{0.6471172, -0.36334163}, [2]float32{0.77342045, -0.36334163}, [2]float32{0.77342045, -0.075994216}, [2]float32{0.6471172, -0.075994216}),
	}
	solid, err := csg.Polygon{Points: outer, Holes: holes, Mode: csg.PolygonDepth, Depth: 1}.Build()
	if err != nil {
		t.Fatalf("concave multi-hole polygon: %v", err)
	}
	res := solid.ToMesh()
	assertValidMesh(t, res)
	if euler := assertClosedConsistentlyWound(t, "concave multi-hole", res.Mesh); euler != -2 {
		t.Fatalf("concave multi-hole Euler = %d, want -2", euler)
	}
	want := polygonArea(outer) - polygonArea(holes[0]) - polygonArea(holes[1])
	assertApprox(t, "concave multi-hole cap volume", res.Volume(), want, 1e-5)
}

func TestPolygonHolesSplitReflexBlockingVertex(t *testing.T) {
	// Outer polygon has a reflex spike R=(6, 5.5) whose angle is split into two locally convex wedges by hole 0's bridge; hole 1 lies to the left with R strictly inside its (M, I, P) visibility triangle.
	outer := vec2s(
		[2]float32{0, 0},
		[2]float32{5, 0},
		[2]float32{6, 5.5},
		[2]float32{7, 0},
		[2]float32{12, 0},
		[2]float32{12, 2},
		[2]float32{8, 8},
		[2]float32{0, 10},
	)
	holes := [][]math3d.Vec2{
		// Hole 0 (rightmost, M=(6.1, 6.5)) bridges downward to R=(6, 5.5), splitting R into two convex occurrences.
		vec2s([2]float32{5.7, 6.1}, [2]float32{6.1, 6.1}, [2]float32{6.1, 6.5}, [2]float32{5.7, 6.5}),
		// Hole 1 (farther left, M=(2, 7)) casts +X ray onto (12, 2)->(8, 8) with P=(12, 2); R=(6, 5.5) sits inside (M, I, P) and blocks M->P.
		vec2s([2]float32{1, 6.2}, [2]float32{2, 6.2}, [2]float32{2, 7.0}, [2]float32{1, 7.0}),
	}
	solid, err := csg.Polygon{Points: outer, Holes: holes, Mode: csg.PolygonDepth, Depth: 1}.Build()
	if err != nil {
		t.Fatalf("split reflex blocking build: %v", err)
	}
	res := solid.ToMesh()
	assertValidMesh(t, res)
	if euler := assertClosedConsistentlyWound(t, "split reflex blocking", res.Mesh); euler != -2 {
		t.Fatalf("split reflex blocking Euler = %d, want -2", euler)
	}
	want := polygonArea(outer) - polygonArea(holes[0]) - polygonArea(holes[1])
	assertApprox(t, "split reflex blocking volume", res.Volume(), want, 1e-4)
}

func TestPolygonHolesShadingModes(t *testing.T) {
	outer := vec2s([2]float32{-1, -1}, [2]float32{1, -1}, [2]float32{1, 1}, [2]float32{-1, 1})
	hole := vec2s([2]float32{-0.4, -0.4}, [2]float32{-0.4, 0.4}, [2]float32{0.4, 0.4}, [2]float32{0.4, -0.4})
	solid, err := csg.Polygon{Points: outer, Holes: [][]math3d.Vec2{hole}, Mode: csg.PolygonDepth, Depth: 0.5}.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	base := solid.ToMesh()
	wantVol := (4.0 - 0.64) * 0.5
	for _, tc := range []struct {
		name  string
		mode  csg.ShadingMode
		angle float32
	}{
		{"auto", csg.ShadingAuto, 0},
		{"flat", csg.ShadingFlat, 0},
		{"smooth30", csg.ShadingSmooth, 30},
		{"smooth180", csg.ShadingSmooth, 180},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shaded := base.Shade(tc.mode, tc.angle)
			assertValidMesh(t, shaded)
			assertApprox(t, tc.name+" volume", shaded.Volume(), wantVol, 1e-4)
			if tc.mode == csg.ShadingAuto && !reflect.DeepEqual(shaded, base) {
				t.Error("ShadingAuto modified holed polygon Result")
			}
		})
	}
}

func polygonArea(points []math3d.Vec2) float64 {
	var area float64
	for i, p := range points {
		q := points[(i+1)%len(points)]
		area += float64(p.X*q.Y - q.X*p.Y)
	}
	if area < 0 {
		area = -area
	}
	return area / 2
}

func TestPolygonMultipleHolesAndConcaveBridging(t *testing.T) {
	// Concave C-shape with a reflex peninsula protruding near the hole, plus two aligned holes that share max X.
	cShape := vec2s(
		[2]float32{0, 0},
		[2]float32{6, 0},
		[2]float32{6, 2},
		[2]float32{4, 3},
		[2]float32{6, 4},
		[2]float32{6, 6},
		[2]float32{0, 6},
	)
	// Outer area = 6*6 - (0.5 * 2 * 2) = 36 - 2 = 34.
	holes := [][]math3d.Vec2{
		// Two holes with identical max X = 3.5, one hitting directly at reflex vertex y = 3.
		vec2s([2]float32{1, 0.5}, [2]float32{3.5, 0.5}, [2]float32{3.5, 2.0}, [2]float32{1, 2.0}), // area 2.5*1.5 = 3.75
		vec2s([2]float32{1, 3.0}, [2]float32{3.5, 3.0}, [2]float32{3.5, 5.0}, [2]float32{1, 5.0}), // area 2.5*2.0 = 5.0
		// Third hole farther left, whose +X ray must bridge across the earlier holes.
		vec2s([2]float32{0.2, 2.2}, [2]float32{0.8, 2.2}, [2]float32{0.8, 2.8}, [2]float32{0.2, 2.8}), // area 0.36
	}
	const depth = float32(2.0)

	solid, err := csg.Polygon{
		Points: cShape,
		Holes:  holes,
		Mode:   csg.PolygonDepth,
		Depth:  depth,
	}.Build()
	if err != nil {
		t.Fatalf("concave multi-hole build: %v", err)
	}
	res := solid.ToMesh()
	assertValidMesh(t, res)
	euler := assertClosedConsistentlyWound(t, "concave multi-hole", res.Mesh)
	// Genus 3 => Euler = 2 - 2*3 = -4.
	if euler != -4 {
		t.Errorf("3-hole Euler = %d, want -4", euler)
	}
	wantVol := (34.0 - 3.75 - 5.0 - 0.36) * float64(depth)
	assertApprox(t, "concave multi-hole volume", res.Volume(), wantVol, 1e-3)
}

func TestPolygonHolesSpinMode(t *testing.T) {
	// Outer rectangle [1, 3] x [-1, 1] (area 4, centroid x = 2).
	// Inner hole [1.5, 2.5] x [-0.5, 0.5] (area 1, centroid x = 2).
	// Net cross-section area = 3, centroid x = 2.
	outer := vec2s([2]float32{1, -1}, [2]float32{3, -1}, [2]float32{3, 1}, [2]float32{1, 1})
	hole := vec2s([2]float32{1.5, -0.5}, [2]float32{2.5, -0.5}, [2]float32{2.5, 0.5}, [2]float32{1.5, 0.5})

	// 1. Full 360-degree spin (hollow torus: two closed genus-1 shells => Euler = 0).
	fullSolid, err := csg.Polygon{
		Points:      outer,
		Holes:       [][]math3d.Vec2{hole},
		Mode:        csg.PolygonSpin,
		SpinDegrees: 360,
		SpinSides:   48,
	}.Build()
	if err != nil {
		t.Fatalf("spin 360 with hole: %v", err)
	}
	fRes := fullSolid.ToMesh()
	assertValidMesh(t, fRes)
	eulerFull := assertClosedConsistentlyWound(t, "spin 360 with hole", fRes.Mesh)
	if eulerFull != 0 {
		t.Errorf("spin 360 with hole Euler = %d, want 0", eulerFull)
	}
	// Pappus: V = 2 * pi * 2 * 3 = 12*pi.
	assertApprox(t, "spin 360 with hole volume", fRes.Volume(), 12.0*math.Pi, 0.35)

	// 2. Partial 220-degree spin (capped curved hollow tube: genus 1 => Euler = 0).
	partialSolid, err := csg.Polygon{
		Points:      outer,
		Holes:       [][]math3d.Vec2{hole},
		Mode:        csg.PolygonSpin,
		SpinDegrees: 220,
		SpinSides:   32,
	}.Build()
	if err != nil {
		t.Fatalf("spin 220 with hole: %v", err)
	}
	pRes := partialSolid.ToMesh()
	assertValidMesh(t, pRes)
	eulerPartial := assertClosedConsistentlyWound(t, "spin 220 with hole", pRes.Mesh)
	if eulerPartial != 0 {
		t.Errorf("spin 220 with hole Euler = %d, want 0 (genus 1)", eulerPartial)
	}
	assertApprox(t, "spin 220 with hole volume", pRes.Volume(), 12.0*math.Pi*(220.0/360.0), 0.3)

	// Verify hole walls in spin mode have normals pointing toward the hole centerline radius r = 2, y = 0.
	holeWallChecks := 0
	for i := 0; i+2 < len(pRes.Mesh.Indices); i += 3 {
		i0, i1, i2 := pRes.Mesh.Indices[i], pRes.Mesh.Indices[i+1], pRes.Mesh.Indices[i+2]
		p0, p1, p2 := pRes.Mesh.Positions[i0], pRes.Mesh.Positions[i1], pRes.Mesh.Positions[i2]
		n := pRes.Mesh.Normals[i0]
		cx := float64(p0.X+p1.X+p2.X) / 3.0
		cy := float64(p0.Y+p1.Y+p2.Y) / 3.0
		cz := float64(p0.Z+p1.Z+p2.Z) / 3.0
		r := math.Hypot(cx, cz)
		// Check points on the inner hole walls (distance from r=2, y=0 is <= 0.55 and not caps at theta=0 or 220).
		dr := r - 2.0
		dy := cy
		distToHoleAxis := math.Hypot(dr, dy)
		if distToHoleAxis > 0.65 || math.Abs(cz) < 0.05 {
			continue
		}
		// Radial direction from hole axis (r=2, y=0) toward the face centroid in the meridian plane:
		rx, rz := cx/r, cz/r
		toCenterX := (2.0*rx - cx)
		toCenterY := -cy
		toCenterZ := (2.0*rz - cz)
		dot := toCenterX*float64(n.X) + toCenterY*float64(n.Y) + toCenterZ*float64(n.Z)
		if math.Abs(dot) > 0.1 {
			holeWallChecks++
			if !(dot > 0) {
				t.Errorf("spin hole wall at (%.2f,%.2f,%.2f) normal %v points away from hole center", cx, cy, cz, n)
			}
		}
	}
	if holeWallChecks == 0 {
		t.Fatal("expected to check hole wall normals in spin mode")
	}
}

func TestPolygonHolesPathMode(t *testing.T) {
	outer := vec2s([2]float32{-0.3, -0.3}, [2]float32{0.3, -0.3}, [2]float32{0.3, 0.3}, [2]float32{-0.3, 0.3})
	hole := vec2s([2]float32{-0.2, -0.2}, [2]float32{-0.2, 0.2}, [2]float32{0.2, 0.2}, [2]float32{0.2, -0.2})
	netArea := 0.6*0.6 - 0.4*0.4 // 0.20

	// 1. Open straight paths (along -Z and +Z to cover both flipWinding branches) across all rotation modes.
	straightNegZ := math3d.NewCubicBezier3D(
		math3d.Vec3{X: 0, Y: 0, Z: 0},
		math3d.Vec3{X: 0, Y: 0, Z: -1},
		math3d.Vec3{X: 0, Y: 0, Z: -2},
		math3d.Vec3{X: 0, Y: 0, Z: -3},
	)
	straightPosZ := math3d.NewCubicBezier3D(
		math3d.Vec3{X: 0, Y: 0, Z: 0},
		math3d.Vec3{X: 0, Y: 0, Z: 1},
		math3d.Vec3{X: 0, Y: 0, Z: 2},
		math3d.Vec3{X: 0, Y: 0, Z: 3},
	)
	for _, tc := range []struct {
		name  string
		curve math3d.Curve3D
		rot   csg.PathRotation
	}{
		{"path-negZ", straightNegZ, csg.PathRotationPath},
		{"pathFollow-negZ", straightNegZ, csg.PathRotationPathFollow},
		{"polygon-negZ", straightNegZ, csg.PathRotationPolygon},
		{"polygon-posZ-flipped", straightPosZ, csg.PathRotationPolygon},
	} {
		t.Run(tc.name, func(t *testing.T) {
			solid, err := csg.Polygon{
				Points:   outer,
				Holes:    [][]math3d.Vec2{hole},
				Mode:     csg.PolygonPath,
				Path:     tc.curve,
				Interval: 0.5,
				Rotation: tc.rot,
			}.Build()
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			res := solid.ToMesh()
			assertValidMesh(t, res)
			euler := assertClosedConsistentlyWound(t, tc.name, res.Mesh)
			if euler != 0 {
				t.Errorf("%s Euler = %d, want 0 (genus 1)", tc.name, euler)
			}
			assertApprox(t, tc.name+" volume", res.Volume(), netArea*3.0, 1e-3)
		})
	}

	// 2. Curved Bezier pipe (from issue #3206).
	curved := math3d.NewCubicBezier3D(
		math3d.Vec3{X: 0.5, Y: 0, Z: 0},
		math3d.Vec3{X: 0.5, Y: 0, Z: 0},
		math3d.Vec3{X: 1.7, Y: 0, Z: -1},
		math3d.Vec3{X: 2.5, Y: 0, Z: -1},
	)
	pipeSolid, err := csg.Polygon{
		Points: outer,
		Holes:  [][]math3d.Vec2{hole},
		Mode:   csg.PolygonPath,
		Path:   curved,
	}.Build()
	if err != nil {
		t.Fatalf("curved hollow pipe: %v", err)
	}
	pipeRes := pipeSolid.ToMesh()
	assertValidMesh(t, pipeRes)
	if euler := assertClosedConsistentlyWound(t, "curved hollow pipe", pipeRes.Mesh); euler != 0 {
		t.Errorf("curved hollow pipe Euler = %d, want 0", euler)
	}
	if !(pipeRes.Volume() > 0) {
		t.Errorf("curved hollow pipe volume = %v, want > 0", pipeRes.Volume())
	}

	// 3. Closed joined path loop (hollow torus loop => two closed genus-1 tubes => Euler = 0).
	loop := math3d.NewCatmullRom3D([]math3d.Vec3{
		{X: 3, Y: 0, Z: 0},
		{X: 0, Y: 0, Z: 3},
		{X: -3, Y: 0, Z: 0},
		{X: 0, Y: 0, Z: -3},
	}, true)
	joinedSolid, err := csg.Polygon{
		Points:   outer,
		Holes:    [][]math3d.Vec2{hole},
		Mode:     csg.PolygonPath,
		Path:     loop,
		Interval: 0.5,
		Rotation: csg.PathRotationPathFollow,
		Joined:   true,
	}.Build()
	if err != nil {
		t.Fatalf("joined hollow loop: %v", err)
	}
	jRes := joinedSolid.ToMesh()
	assertValidMesh(t, jRes)
	if euler := assertClosedConsistentlyWound(t, "joined hollow loop", jRes.Mesh); euler != 0 {
		t.Errorf("joined hollow loop Euler = %d, want 0", euler)
	}
	if !(jRes.Volume() > 0) {
		t.Errorf("joined hollow loop volume = %v, want > 0", jRes.Volume())
	}
}

func TestPolygonHolesBooleansMatchSubtractEquivalent(t *testing.T) {
	outer := vec2s([2]float32{-1, -1}, [2]float32{1, -1}, [2]float32{1, 1}, [2]float32{-1, 1})
	hole := vec2s([2]float32{-0.4, -0.4}, [2]float32{-0.4, 0.4}, [2]float32{0.4, 0.4}, [2]float32{0.4, -0.4})

	holed, err := csg.Polygon{Points: outer, Holes: [][]math3d.Vec2{hole}, Mode: csg.PolygonDepth, Depth: 1.0}.Build()
	if err != nil {
		t.Fatalf("holed build: %v", err)
	}
	outerSolid, err := csg.Polygon{Points: outer, Mode: csg.PolygonDepth, Depth: 1.0}.Build()
	if err != nil {
		t.Fatal(err)
	}
	holeCutter, err := csg.Polygon{Points: hole, Mode: csg.PolygonDepth, Depth: 2.0}.Build()
	if err != nil {
		t.Fatal(err)
	}
	subEquiv, err := outerSolid.Subtract(holeCutter)
	if err != nil {
		t.Fatalf("subtract equivalent: %v", err)
	}
	assertApprox(t, "standalone volume vs subtract equivalent", holed.Volume(), subEquiv.Volume(), 1e-4)

	// Use the holed polygon as an operand of union, intersection and subtract with an offset box.
	box, err := csg.Box(math3d.Vec3{X: 1.2, Y: 1.2, Z: 1.0})
	if err != nil {
		t.Fatal(err)
	}
	box = box.Transform(math3d.Translate(math3d.Vec3{X: 0.5, Y: 0.2, Z: 0}))

	for _, tc := range []struct {
		name string
		op   csg.Op
	}{
		{"union", csg.OpUnion},
		{"intersection", csg.OpIntersection},
		{"subtract", csg.OpSubtract},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := csg.Apply(tc.op, holed, box)
			if err != nil {
				t.Fatalf("Apply(%s, holed, box): %v", tc.name, err)
			}
			want, err := csg.Apply(tc.op, subEquiv, box)
			if err != nil {
				t.Fatalf("Apply(%s, subEquiv, box): %v", tc.name, err)
			}
			gotRes := got.ToMesh()
			assertValidMesh(t, gotRes)
			assertClosedConsistentlyWound(t, tc.name+" boolean", gotRes.Mesh)
			assertApprox(t, tc.name+" volume", gotRes.Volume(), want.Volume(), 1e-3)
		})
	}
}

func TestPolygonWithoutHolesIsByteIdentical(t *testing.T) {
	lShape := vec2s([2]float32{0, 0}, [2]float32{2, 0}, [2]float32{2, 1}, [2]float32{1, 1}, [2]float32{1, 2}, [2]float32{0, 2})
	a, err := csg.Polygon{Points: lShape, Mode: csg.PolygonDepth, Depth: 2}.Build()
	if err != nil {
		t.Fatal(err)
	}
	b, err := csg.Polygon{Points: lShape, Holes: [][]math3d.Vec2{}, Mode: csg.PolygonDepth, Depth: 2}.Build()
	if err != nil {
		t.Fatal(err)
	}
	ma, mb := a.ToMesh().Mesh, b.ToMesh().Mesh
	if !reflect.DeepEqual(ma, mb) {
		t.Fatal("nil Holes and empty Holes produced different meshes")
	}
}

func TestPolygonHolesRandomizedStress(t *testing.T) {
	rng := rand.New(rand.NewPCG(3206, 2026))
	// Build a large outer polygon and place 1..3 non-overlapping convex holes inside distinct grid cells.
	outer := vec2s([2]float32{0.5, -5}, [2]float32{10.5, -5}, [2]float32{10.5, 5}, [2]float32{0.5, 5})
	const outerArea = 100.0
	cells := [][2]float64{{2.5, -2.5}, {5.5, 0.0}, {8.5, 2.5}, {2.5, 2.5}, {8.5, -2.5}}

	for iter := range 100 {
		numHoles := 1 + rng.IntN(3)
		perm := rng.Perm(len(cells))
		holes := make([][]math3d.Vec2, numHoles)
		holesArea := 0.0
		for h := range numHoles {
			cx, cy := cells[perm[h]][0], cells[perm[h]][1]
			n := 3 + rng.IntN(6)
			rBase := 0.3 + rng.Float64()*0.7
			angleOff := rng.Float64() * 2 * math.Pi
			ring := make([]math3d.Vec2, n)
			for i := range n {
				a := angleOff + 2*math.Pi*float64(i)/float64(n)
				r := rBase * (0.7 + 0.3*rng.Float64())
				ring[i] = math3d.Vec2{X: float32(cx + r*math.Cos(a)), Y: float32(cy + r*math.Sin(a))}
			}
			// Reverse half the holes randomly to test both CW and CCW input orientations.
			if rng.IntN(2) == 0 {
				for i, j := 0, len(ring)-1; i < j; i, j = i+1, j-1 {
					ring[i], ring[j] = ring[j], ring[i]
				}
			}
			var a2 float64
			for i := range ring {
				j := (i + 1) % len(ring)
				a2 += float64(ring[i].X)*float64(ring[j].Y) - float64(ring[j].X)*float64(ring[i].Y)
			}
			holesArea += math.Abs(a2) * 0.5
			holes[h] = ring
		}
		solid, err := csg.Polygon{
			Points: outer,
			Holes:  holes,
			Mode:   csg.PolygonDepth,
			Depth:  1.0,
		}.Build()
		if err != nil {
			t.Fatalf("iter %d Build failed: %v", iter, err)
		}
		res := solid.ToMesh()
		assertValidMesh(t, res)
		euler := assertClosedConsistentlyWound(t, "stress", res.Mesh)
		if wantEuler := 2 - 2*numHoles; euler != wantEuler {
			t.Fatalf("iter %d Euler = %d, want %d", iter, euler, wantEuler)
		}
		assertApprox(t, "stress volume", res.Volume(), outerArea-holesArea, 1e-2)
	}
}
