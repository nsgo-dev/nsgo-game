package csg_test

import (
	"bytes"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/game/pkg/gltf"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/physics3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/world3d/csg"
)

// meshTopology welds vertices within eps and computes (V, E, F, euler = V-E+F, boundaryEdges, nonManifoldEdges).
func meshTopology(m render3d.Mesh) (vCount, eCount, fCount, euler, boundary, nonManifold int) {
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
	type edgeKey struct{ a, b int }
	edgeUse := make(map[edgeKey]int)
	for i := 0; i+2 < len(m.Indices); i += 3 {
		a, b, c := vid[m.Indices[i]], vid[m.Indices[i+1]], vid[m.Indices[i+2]]
		if a == b || b == c || c == a {
			continue
		}
		fCount++
		for _, e := range [3][2]int{{a, b}, {b, c}, {c, a}} {
			u, w := e[0], e[1]
			if u > w {
				u, w = w, u
			}
			edgeUse[edgeKey{u, w}]++
		}
	}
	vCount = len(weld)
	eCount = len(edgeUse)
	for _, cnt := range edgeUse {
		if cnt == 1 {
			boundary++
		} else if cnt > 2 {
			nonManifold++
		}
	}
	euler = vCount - eCount + fCount
	return vCount, eCount, fCount, euler, boundary, nonManifold
}

func assertApprox(t *testing.T, label string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Errorf("%s = %.6f, want %.6f (tol %.6f)", label, got, want, tol)
	}
}

func assertValidMesh(t *testing.T, res csg.Result) {
	t.Helper()
	if err := res.Mesh.Validate(); err != nil {
		t.Fatalf("Mesh.Validate failed: %v", err)
	}
	if len(res.MaterialIDs) != len(res.Mesh.Indices)/3 {
		t.Fatalf("MaterialIDs len %d != triangle count %d", len(res.MaterialIDs), len(res.Mesh.Indices)/3)
	}
	for i, n := range res.Mesh.Normals {
		l := n.Len()
		if math.Abs(float64(l-1)) > 1e-3 {
			t.Fatalf("normal %d = %v has len %v, want unit", i, n, l)
		}
	}
}

func TestPrimitivesVolumeAndEuler(t *testing.T) {
	tests := []struct {
		name      string
		build     func() (*csg.Solid, error)
		wantVol   float64
		volTol    float64
		wantEuler int
	}{
		{
			name:      "box",
			build:     func() (*csg.Solid, error) { return csg.Box(math3d.Vec3{X: 2, Y: 3, Z: 4}) },
			wantVol:   24.0,
			volTol:    1e-4,
			wantEuler: 2,
		},
		{
			name:      "sphere",
			build:     func() (*csg.Solid, error) { return csg.Sphere(1.5, 32, 16) },
			wantVol:   4.0 / 3.0 * math.Pi * 1.5 * 1.5 * 1.5,
			volTol:    0.35,
			wantEuler: 2,
		},
		{
			name:      "cylinder",
			build:     func() (*csg.Solid, error) { return csg.Cylinder(1.0, 3.0, 32) },
			wantVol:   math.Pi * 1.0 * 1.0 * 3.0,
			volTol:    0.1,
			wantEuler: 2,
		},
		{
			name:      "cone",
			build:     func() (*csg.Solid, error) { return csg.Cone(1.0, 3.0, 32) },
			wantVol:   math.Pi * 1.0 * 1.0 * 3.0 / 3.0,
			volTol:    0.05,
			wantEuler: 2,
		},
		{
			name:      "frustum",
			build:     func() (*csg.Solid, error) { return csg.CylinderCone(1.0, 0.5, 3.0, 32) },
			wantVol:   math.Pi * 3.0 / 3.0 * (1.0 + 0.5 + 0.25),
			volTol:    0.1,
			wantEuler: 2,
		},
		{
			name:      "capsule",
			build:     func() (*csg.Solid, error) { return csg.Capsule(0.5, 2.0, 32, 8) },
			wantVol:   math.Pi*0.25*1.0 + 4.0/3.0*math.Pi*0.125,
			volTol:    0.05,
			wantEuler: 2,
		},
		{
			name:      "torus",
			build:     func() (*csg.Solid, error) { return csg.Torus(2.0, 0.5, 32, 16) },
			wantVol:   2.0 * math.Pi * math.Pi * 2.0 * 0.5 * 0.5,
			volTol:    0.4,
			wantEuler: 0, // genus 1
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, err := tc.build()
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			res := s.ToMesh()
			assertValidMesh(t, res)
			assertApprox(t, "solid volume", s.Volume(), tc.wantVol, tc.volTol)
			assertApprox(t, "mesh volume", res.Volume(), tc.wantVol, tc.volTol)
			_, _, _, euler, boundary, nonManifold := meshTopology(res.Mesh)
			if boundary != 0 || nonManifold != 0 {
				t.Errorf("not watertight: boundary=%d nonManifold=%d", boundary, nonManifold)
			}
			if euler != tc.wantEuler {
				t.Errorf("Euler V-E+F = %d, want %d", euler, tc.wantEuler)
			}
		})
	}
}

func TestTubeBuildsSmoothClosedAndJoinedSweeps(t *testing.T) {
	path := math3d.NewCubicBezier3D(
		math3d.Vec3{X: 0, Y: 0, Z: 0},
		math3d.Vec3{X: 0, Y: 0, Z: -2},
		math3d.Vec3{X: 0, Y: 0, Z: -4},
		math3d.Vec3{X: 0, Y: 0, Z: -6},
	)
	tube, err := (csg.Tube{Path: path, Radius: 0.5, Segments: 16, Interval: 0.5}).Build()
	if err != nil {
		t.Fatalf("Tube.Build: %v", err)
	}
	res := tube.ToMesh()
	assertValidMesh(t, res)
	if _, _, _, euler, boundary, nonManifold := meshTopology(res.Mesh); boundary != 0 || nonManifold != 0 || euler != 2 {
		t.Fatalf("tube topology: euler=%d boundary=%d nonManifold=%d, want 2/0/0", euler, boundary, nonManifold)
	}
	assertApprox(t, "tube volume", res.Volume(), math.Pi*0.25*6, 0.35)
	for i, p := range res.Mesh.Positions {
		if math.Abs(float64(p.X*p.X+p.Y*p.Y)-0.25) < 0.02 && math.Abs(float64(res.Mesh.Normals[i].Z)) < 0.5 {
			n := res.Mesh.Normals[i]
			want := math3d.Vec3{X: p.X, Y: p.Y}.Len()
			if math.Abs(float64(want)-0.5) > 0.05 || math.Abs(float64(n.X*p.X+n.Y*p.Y)/0.5-1) > 0.1 {
				t.Errorf("side normal %d = %v at %v is not radial", i, n, p)
			}
		}
	}

	loop := math3d.NewCatmullRom3D([]math3d.Vec3{{X: 3, Z: 0}, {X: 0, Z: 3}, {X: -3, Z: 0}, {X: 0, Z: -3}}, true)
	joined, err := (csg.Tube{Path: loop, Radius: 0.4, Segments: 12, Interval: 0.5, Rotation: csg.PathRotationPathFollow, Joined: true}).Build()
	if err != nil {
		t.Fatalf("joined Tube.Build: %v", err)
	}
	joinedRes := joined.ToMesh()
	assertValidMesh(t, joinedRes)
	if _, _, _, euler, boundary, nonManifold := meshTopology(joinedRes.Mesh); boundary != 0 || nonManifold != 0 || euler != 0 {
		t.Fatalf("joined tube topology: euler=%d boundary=%d nonManifold=%d, want 0/0/0", euler, boundary, nonManifold)
	}
}

func TestBooleansWatertightVolumeAndEuler(t *testing.T) {
	boxA, err := csg.Box(math3d.Vec3{X: 2, Y: 2, Z: 2})
	if err != nil {
		t.Fatal(err)
	}
	boxB := boxA.Transform(math3d.Translate(math3d.Vec3{X: 1, Y: 0, Z: 0})).WithMaterial(1)

	// Overlapping union: [−1,1]³ ∪ [0,2]×[−1,1]² => [−1,2]×[−1,1]² => volume 12.
	union, err := boxA.Union(boxB)
	if err != nil {
		t.Fatalf("Union: %v", err)
	}
	uRes := union.ToMesh()
	assertValidMesh(t, uRes)
	assertApprox(t, "union volume", uRes.Volume(), 12.0, 1e-3)
	if _, _, _, euler, boundary, nonManifold := meshTopology(uRes.Mesh); boundary != 0 || nonManifold != 0 || euler != 2 {
		t.Errorf("union topology: euler=%d boundary=%d nonManifold=%d, want 2/0/0", euler, boundary, nonManifold)
	}
	// Verify both material IDs survived in union.
	if parts := uRes.SubMeshes(); len(parts) != 2 || parts[0].MaterialID != 0 || parts[1].MaterialID != 1 {
		t.Errorf("union submeshes = %d, want 2 materials (0 and 1)", len(parts))
	}

	// Overlapping intersection: [0,1]×[−1,1]² => volume 4.
	inter, err := boxA.Intersect(boxB)
	if err != nil {
		t.Fatalf("Intersect: %v", err)
	}
	iRes := inter.ToMesh()
	assertValidMesh(t, iRes)
	assertApprox(t, "intersection volume", iRes.Volume(), 4.0, 1e-3)
	if _, _, _, euler, boundary, nonManifold := meshTopology(iRes.Mesh); boundary != 0 || nonManifold != 0 || euler != 2 {
		t.Errorf("intersection topology: euler=%d boundary=%d nonManifold=%d, want 2/0/0", euler, boundary, nonManifold)
	}

	// Overlapping subtraction: [−1,0]×[−1,1]² => volume 4.
	sub, err := boxA.Subtract(boxB)
	if err != nil {
		t.Fatalf("Subtract: %v", err)
	}
	sRes := sub.ToMesh()
	assertValidMesh(t, sRes)
	assertApprox(t, "subtract volume", sRes.Volume(), 4.0, 1e-3)
	if _, _, _, euler, boundary, nonManifold := meshTopology(sRes.Mesh); boundary != 0 || nonManifold != 0 || euler != 2 {
		t.Errorf("subtract topology: euler=%d boundary=%d nonManifold=%d, want 2/0/0", euler, boundary, nonManifold)
	}
	// Subtracting material 1 leaves cavity face with material 1 and outer faces with material 0.
	if parts := sRes.SubMeshes(); len(parts) != 2 {
		t.Errorf("subtract submeshes = %d, want 2", len(parts))
	}
}

func TestBooleansSupportDefaultSphereResolution(t *testing.T) {
	box, err := csg.Box(math3d.Vec3{X: 2, Y: 2, Z: 2})
	if err != nil {
		t.Fatal(err)
	}
	sphere, err := csg.Sphere(0.75, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	union, err := csg.Apply(csg.OpUnion, box, sphere.Transform(math3d.Translate(math3d.Vec3{X: 0.5})))
	if err != nil {
		t.Fatalf("default sphere union: %v", err)
	}
	assertValidMesh(t, union.ToMesh())

	outer, err := csg.Sphere(1, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	inner, err := csg.Sphere(0.5, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	subtract, err := csg.Apply(csg.OpSubtract, outer, inner.Transform(math3d.Translate(math3d.Vec3{X: 0.8})))
	if err != nil {
		t.Fatalf("default sphere subtraction: %v", err)
	}
	assertValidMesh(t, subtract.ToMesh())
}

// Booleans with built-in primitives at their maximum resolution either succeed or stop on the polygon budget with a message naming the fix, never on the BSP depth guard (#3098).
func TestBooleansMaxResolutionPrimitivesStopOnlyOnPolygonBudget(t *testing.T) {
	box, err := csg.Box(math3d.Vec3{X: 2, Y: 2, Z: 2})
	if err != nil {
		t.Fatal(err)
	}
	const maxSegments, maxRings = 128, 64
	sphere, err := csg.Sphere(0.75, maxSegments, maxRings)
	if err != nil {
		t.Fatal(err)
	}
	capsule, err := csg.Capsule(0.5, 2, maxSegments, maxRings)
	if err != nil {
		t.Fatal(err)
	}
	torus, err := csg.Torus(1, 0.3, maxSegments, maxSegments)
	if err != nil {
		t.Fatal(err)
	}
	for name, shape := range map[string]*csg.Solid{"sphere": sphere, "capsule": capsule, "torus": torus} {
		res, err := csg.Apply(csg.OpUnion, box, shape.Transform(math3d.Translate(math3d.Vec3{X: 0.5})))
		if err == nil {
			assertValidMesh(t, res.ToMesh())
			continue
		}
		if !errors.Is(err, csg.ErrComplexityLimit) {
			t.Errorf("%s union: err = %v, want nil or ErrComplexityLimit", name, err)
			continue
		}
		if !strings.Contains(err.Error(), "polygon operations") || strings.Contains(err.Error(), "depth") {
			t.Errorf("%s union: err = %v, want the polygon budget error", name, err)
		}
	}
}

func TestThroughHoleGenus1AndHollowRoom(t *testing.T) {
	// Punch a smaller square tunnel completely through a cube -> genus 1 (Euler = 0).
	outer, _ := csg.Box(math3d.Vec3{X: 4, Y: 4, Z: 4})
	tunnel, _ := csg.Box(math3d.Vec3{X: 2, Y: 2, Z: 6})
	holed, err := outer.Subtract(tunnel)
	if err != nil {
		t.Fatalf("tunnel subtract: %v", err)
	}
	res := holed.ToMesh()
	assertValidMesh(t, res)
	assertApprox(t, "tunnel volume", res.Volume(), 64.0-16.0, 1e-3)
	if _, _, _, euler, boundary, nonManifold := meshTopology(res.Mesh); boundary != 0 || nonManifold != 0 || euler != 0 {
		t.Errorf("tunnel topology: euler=%d boundary=%d nonManifold=%d, want 0/0/0", euler, boundary, nonManifold)
	}

	// Hollow room shell minus cavity minus doorway -> single connected shell (Euler = 2).
	shell, _ := csg.Box(math3d.Vec3{X: 10, Y: 4, Z: 8})
	hollow, _ := csg.Box(math3d.Vec3{X: 9.6, Y: 3.8, Z: 7.6})
	door, _ := csg.Box(math3d.Vec3{X: 1.0, Y: 2.2, Z: 1.0})
	door = door.Transform(math3d.Translate(math3d.Vec3{X: 4.8, Y: -0.8, Z: 0}))

	room, err := shell.Subtract(hollow)
	if err != nil {
		t.Fatalf("shell - hollow: %v", err)
	}
	// Two disjoint closed shells => Euler = 2 + 2 = 4.
	roomRes := room.ToMesh()
	assertApprox(t, "hollow room volume", roomRes.Volume(), 10*4*8-9.6*3.8*7.6, 1e-2)
	if _, _, _, euler, boundary, nonManifold := meshTopology(roomRes.Mesh); boundary != 0 || nonManifold != 0 || euler != 4 {
		t.Errorf("hollow room topology: euler=%d boundary=%d nonManifold=%d, want 4/0/0", euler, boundary, nonManifold)
	}

	roomWithDoor, err := room.Subtract(door)
	if err != nil {
		t.Fatalf("room - door: %v", err)
	}
	doorRes := roomWithDoor.ToMesh()
	assertValidMesh(t, doorRes)
	// Door cuts through wall thickness 0.2 (x in [4.8, 5.0]) with width 1.0 and height 2.2 => removes 0.44 volume.
	wantDoorVol := (10*4*8 - 9.6*3.8*7.6) - 0.2*2.2*1.0
	assertApprox(t, "room with door volume", doorRes.Volume(), wantDoorVol, 1e-2)
	if _, _, _, euler, boundary, nonManifold := meshTopology(doorRes.Mesh); boundary != 0 || nonManifold != 0 || euler != 2 {
		t.Errorf("room with door topology: euler=%d boundary=%d nonManifold=%d, want 2/0/0", euler, boundary, nonManifold)
	}
}

func TestCoplanarFaces(t *testing.T) {
	a, _ := csg.Box(math3d.Vec3{X: 2, Y: 2, Z: 2})

	// Identical boxes: A ∪ A = A, A ∩ A = A, A - A = empty.
	u, err := a.Union(a)
	if err != nil {
		t.Fatal(err)
	}
	assertApprox(t, "A ∪ A volume", u.ToMesh().Volume(), 8.0, 1e-4)

	in, err := a.Intersect(a)
	if err != nil {
		t.Fatal(err)
	}
	assertApprox(t, "A ∩ A volume", in.ToMesh().Volume(), 8.0, 1e-4)

	sub, err := a.Subtract(a)
	if err != nil {
		t.Fatal(err)
	}
	if !sub.IsEmpty() && len(sub.ToMesh().Mesh.Indices) != 0 {
		t.Errorf("A - A expected empty, got %d indices", len(sub.ToMesh().Mesh.Indices))
	}

	// Touching boxes sharing x = 1 plane: internal wall must vanish, total volume = 16, Euler = 2.
	b := a.Transform(math3d.Translate(math3d.Vec3{X: 2, Y: 0, Z: 0}))
	touch, err := a.Union(b)
	if err != nil {
		t.Fatal(err)
	}
	tRes := touch.ToMesh()
	assertValidMesh(t, tRes)
	assertApprox(t, "touching union volume", tRes.Volume(), 16.0, 1e-4)
	if _, _, _, euler, boundary, nonManifold := meshTopology(tRes.Mesh); boundary != 0 || nonManifold != 0 || euler != 2 {
		t.Errorf("touching union topology: euler=%d boundary=%d nonManifold=%d, want 2/0/0", euler, boundary, nonManifold)
	}

	// Flush coplanar notch: smaller box flush with +X, +Y, +Z faces of A.
	notch, _ := csg.Box(math3d.Vec3{X: 1, Y: 1, Z: 1})
	notch = notch.Transform(math3d.Translate(math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}))
	notched, err := a.Subtract(notch)
	if err != nil {
		t.Fatal(err)
	}
	nRes := notched.ToMesh()
	assertValidMesh(t, nRes)
	assertApprox(t, "coplanar notch volume", nRes.Volume(), 7.0, 1e-3)
	if _, _, _, euler, boundary, nonManifold := meshTopology(nRes.Mesh); boundary != 0 || nonManifold != 0 || euler != 2 {
		t.Errorf("coplanar notch topology: euler=%d boundary=%d nonManifold=%d, want 2/0/0", euler, boundary, nonManifold)
	}
}

func TestPolygonDepthSpinPath(t *testing.T) {
	// Concave L-shape polygon in XY: area = 2*2 - 1*1 = 3.
	lShape := []math3d.Vec2{
		{X: 0, Y: 0},
		{X: 2, Y: 0},
		{X: 2, Y: 1},
		{X: 1, Y: 1},
		{X: 1, Y: 2},
		{X: 0, Y: 2},
	}

	// 1. Depth extrusion.
	depthSolid, err := csg.Polygon{
		Points: lShape,
		Mode:   csg.PolygonDepth,
		Depth:  4,
	}.Build()
	if err != nil {
		t.Fatalf("depth polygon: %v", err)
	}
	dRes := depthSolid.ToMesh()
	assertValidMesh(t, dRes)
	assertApprox(t, "L-shape depth volume", dRes.Volume(), 12.0, 1e-3)
	if _, _, _, euler, boundary, nonManifold := meshTopology(dRes.Mesh); boundary != 0 || nonManifold != 0 || euler != 2 {
		t.Errorf("depth L-shape topology: euler=%d boundary=%d nonManifold=%d", euler, boundary, nonManifold)
	}

	// 2. Full 360-degree spin of a square [1,2] x [-0.5,0.5] around Y:
	// By Pappus's theorem, V = 2 * pi * r_centroid (1.5) * area (1.0) = 3*pi.
	rect := []math3d.Vec2{
		{X: 1, Y: -0.5},
		{X: 2, Y: -0.5},
		{X: 2, Y: 0.5},
		{X: 1, Y: 0.5},
	}
	spinFull, err := csg.Polygon{
		Points:      rect,
		Mode:        csg.PolygonSpin,
		SpinDegrees: 360,
		SpinSides:   48,
	}.Build()
	if err != nil {
		t.Fatalf("spin 360: %v", err)
	}
	sfRes := spinFull.ToMesh()
	assertValidMesh(t, sfRes)
	assertApprox(t, "spin 360 Pappus volume", sfRes.Volume(), 3.0*math.Pi, 0.15)
	if _, _, _, euler, boundary, nonManifold := meshTopology(sfRes.Mesh); boundary != 0 || nonManifold != 0 || euler != 0 {
		t.Errorf("spin 360 topology: euler=%d boundary=%d nonManifold=%d, want 0/0/0", euler, boundary, nonManifold)
	}

	// 3. Partial 180-degree spin (capped): half volume, Euler = 2.
	spinHalf, err := csg.Polygon{
		Points:      rect,
		Mode:        csg.PolygonSpin,
		SpinDegrees: 180,
		SpinSides:   24,
	}.Build()
	if err != nil {
		t.Fatalf("spin 180: %v", err)
	}
	shRes := spinHalf.ToMesh()
	assertValidMesh(t, shRes)
	assertApprox(t, "spin 180 volume", shRes.Volume(), 1.5*math.Pi, 0.1)
	if _, _, _, euler, boundary, nonManifold := meshTopology(shRes.Mesh); boundary != 0 || nonManifold != 0 || euler != 2 {
		t.Errorf("spin 180 topology: euler=%d boundary=%d nonManifold=%d, want 2/0/0", euler, boundary, nonManifold)
	}

	// 4. Path extrusion along a straight and curved 3D Bezier path for all rotation modes.
	cross := []math3d.Vec2{
		{X: -0.5, Y: -0.25},
		{X: 0.5, Y: -0.25},
		{X: 0.5, Y: 0.25},
		{X: -0.5, Y: 0.25},
	}
	straight := math3d.NewCubicBezier3D(
		math3d.Vec3{X: 0, Y: 0, Z: 0},
		math3d.Vec3{X: 0, Y: 0, Z: -2},
		math3d.Vec3{X: 0, Y: 0, Z: -4},
		math3d.Vec3{X: 0, Y: 0, Z: -6},
	)
	for _, rot := range []csg.PathRotation{csg.PathRotationPath, csg.PathRotationPathFollow, csg.PathRotationPolygon} {
		swept, err := csg.Polygon{
			Points:   cross,
			Mode:     csg.PolygonPath,
			Path:     straight,
			Interval: 1.0,
			Rotation: rot,
		}.Build()
		if err != nil {
			t.Fatalf("path rot %d: %v", rot, err)
		}
		pRes := swept.ToMesh()
		assertValidMesh(t, pRes)
		// Cross-section 1.0 x 0.5 = 0.5, length 6.0 => volume = 3.0.
		assertApprox(t, "straight path volume", pRes.Volume(), 3.0, 1e-2)
		if _, _, _, euler, boundary, nonManifold := meshTopology(pRes.Mesh); boundary != 0 || nonManifold != 0 || euler != 2 {
			t.Errorf("path rot %d topology: euler=%d boundary=%d nonManifold=%d", rot, euler, boundary, nonManifold)
		}
	}

	// 5. Closed joined path loop (square-ish CatmullRom loop) -> genus 1 (Euler = 0).
	loop := math3d.NewCatmullRom3D([]math3d.Vec3{
		{X: 3, Y: 0, Z: 0},
		{X: 0, Y: 0, Z: 3},
		{X: -3, Y: 0, Z: 0},
		{X: 0, Y: 0, Z: -3},
	}, true)
	joined, err := csg.Polygon{
		Points:   cross,
		Mode:     csg.PolygonPath,
		Path:     loop,
		Interval: 0.5,
		Rotation: csg.PathRotationPathFollow,
		Joined:   true,
	}.Build()
	if err != nil {
		t.Fatalf("joined path: %v", err)
	}
	jRes := joined.ToMesh()
	assertValidMesh(t, jRes)
	if jRes.Volume() <= 0 {
		t.Errorf("joined loop volume = %v, want > 0", jRes.Volume())
	}
	if _, _, _, euler, boundary, nonManifold := meshTopology(jRes.Mesh); boundary != 0 || nonManifold != 0 || euler != 0 {
		t.Errorf("joined loop topology: euler=%d boundary=%d nonManifold=%d, want 0/0/0", euler, boundary, nonManifold)
	}
}

func TestFromMeshAndMirrorTransform(t *testing.T) {
	b1, _ := csg.Box(math3d.Vec3{X: 2, Y: 2, Z: 2})
	mesh := b1.ToMesh().Mesh

	fromM, err := csg.FromMesh(mesh, 3)
	if err != nil {
		t.Fatalf("FromMesh: %v", err)
	}
	// Mirror across X (negative determinant): must still have positive volume and outward normals.
	mirrored := fromM.Transform(math3d.Scale(math3d.Vec3{X: -1, Y: 1, Z: 1}))
	mRes := mirrored.ToMesh()
	assertValidMesh(t, mRes)
	assertApprox(t, "mirrored volume", mRes.Volume(), 8.0, 1e-4)
	if mRes.MaterialIDs[0] != 3 {
		t.Errorf("material ID = %d, want 3", mRes.MaterialIDs[0])
	}
}

func TestDeterminismAndGLBRoundTrip(t *testing.T) {
	build := func() csg.Result {
		a, _ := csg.Box(math3d.Vec3{X: 4, Y: 3, Z: 4})
		a = a.WithMaterial(0)
		b, _ := csg.Cylinder(1.0, 4.0, 16)
		b = b.WithMaterial(1)
		s, err := a.Subtract(b)
		if err != nil {
			t.Fatal(err)
		}
		return s.ToMesh()
	}

	r1 := build()
	r2 := build()
	if len(r1.Mesh.Positions) != len(r2.Mesh.Positions) || len(r1.Mesh.Indices) != len(r2.Mesh.Indices) {
		t.Fatalf("non-deterministic counts: %d/%d vs %d/%d", len(r1.Mesh.Positions), len(r1.Mesh.Indices), len(r2.Mesh.Positions), len(r2.Mesh.Indices))
	}
	opts := csg.GLBOptions{
		Name: "blockout",
		Materials: []csg.GLBMaterial{
			{Name: "plaster", BaseColor: math3d.Vec4{X: 0.9, Y: 0.85, Z: 0.8, W: 1}, Roughness: 0.9},
			{Name: "trim", BaseColor: math3d.Vec4{X: 0.3, Y: 0.35, Z: 0.4, W: 1}, Metallic: 0.2, Roughness: 0.6},
		},
		Collider: csg.GLBCollider{Enabled: true, Tag: "blockout", Layer: 1, Mask: 3},
	}
	glb1, err := csg.EncodeGLB(r1, opts)
	if err != nil {
		t.Fatalf("EncodeGLB 1: %v", err)
	}
	glb2, err := csg.EncodeGLB(r2, opts)
	if err != nil {
		t.Fatalf("EncodeGLB 2: %v", err)
	}
	if !bytes.Equal(glb1, glb2) {
		t.Fatal("EncodeGLB output is not deterministic")
	}

	// Load back with pkg/gltf and verify meshes, materials, and collider extras.
	doc, err := gltf.Load(glb1, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	if len(doc.Meshes) != 1 || len(doc.Meshes[0].Primitives) != 2 {
		t.Fatalf("loaded %d meshes, %d primitives; want 1 mesh with 2 primitives", len(doc.Meshes), len(doc.Meshes[0].Primitives))
	}
	if len(doc.Materials) != 2 || doc.Materials[0].Name != "plaster" || doc.Materials[1].Name != "trim" {
		t.Fatalf("loaded materials = %+v", doc.Materials)
	}
	cols, err := physics3d.BuildGLTFColliders(doc, physics3d.GLTFColliderOptions{})
	if err != nil {
		t.Fatalf("BuildGLTFColliders: %v", err)
	}
	if len(cols.TriMeshes) != 1 || cols.TriMeshes[0].Tag != "blockout" || cols.TriMeshes[0].Layer != 1 || cols.TriMeshes[0].Mask != 3 {
		t.Fatalf("baked GLB colliders = %+v", cols.TriMeshes)
	}
}

func TestCharacterControllerWalksThroughSubtractedDoorway(t *testing.T) {
	// Build a room: outer 10x4x8, inner hollow 9.6x3.8x7.6, doorway on +X wall (x=4.8)
	// extending from floor (y=-1.9) up to y=0.5 (2.4m tall) and width 1.6m (z in [-0.8, 0.8]).
	shell, _ := csg.Box(math3d.Vec3{X: 10, Y: 4, Z: 8})
	hollow, _ := csg.Box(math3d.Vec3{X: 9.6, Y: 3.8, Z: 7.6})
	door, _ := csg.Box(math3d.Vec3{X: 1.0, Y: 2.4, Z: 1.6})
	door = door.Transform(math3d.Translate(math3d.Vec3{X: 4.8, Y: -0.7, Z: 0}))

	room, err := shell.Subtract(hollow)
	if err != nil {
		t.Fatal(err)
	}
	room, err = room.Subtract(door)
	if err != nil {
		t.Fatal(err)
	}

	// Add an exterior ground floor slab so the character stays supported outside the room too.
	ground, _ := csg.Box(math3d.Vec3{X: 20, Y: 0.2, Z: 20})
	ground = ground.Transform(math3d.Translate(math3d.Vec3{X: 0, Y: -2.0, Z: 0}))

	w := physics3d.NewWorld()
	w.AddTriMesh(room.Collider())
	w.AddTriMesh(ground.Collider())

	// 1. Walk through the doorway along +X at z = 0 from inside (x = 2.0) to outside (x = 7.0).
	cc := physics3d.NewCharacterController(physics3d.Vec3{X: 2.0, Y: -1.89, Z: 0}, 0.35, 1.8)
	for range 120 {
		cc.Move(w, physics3d.Vec3{X: 4.0}, time.Second/60)
	}
	if cc.Pos.X < 6.0 {
		t.Fatalf("character failed to walk through doorway: pos = %v (want X >= 6.0)", cc.Pos)
	}

	// 2. Walk into the solid wall at z = 2.5 (away from doorway): must be stopped before x = 4.8.
	blocked := physics3d.NewCharacterController(physics3d.Vec3{X: 2.0, Y: -1.89, Z: 2.5}, 0.35, 1.8)
	for range 120 {
		blocked.Move(w, physics3d.Vec3{X: 4.0}, time.Second/60)
	}
	if blocked.Pos.X > 4.6 {
		t.Fatalf("character passed through solid wall: pos = %v (want X <= 4.6)", blocked.Pos)
	}
}

func TestInvalidInputsAndEmptyOperations(t *testing.T) {
	if _, err := csg.Box(math3d.Vec3{X: 0, Y: 1, Z: 1}); err == nil {
		t.Error("expected error for zero box size")
	}
	if _, err := csg.Sphere(float32(math.NaN()), 0, 0); err == nil {
		t.Error("expected error for NaN sphere radius")
	}
	if _, err := csg.Torus(1, 1, 0, 0); err == nil {
		t.Error("expected error for torus tubeRadius >= radius")
	}
	if _, err := (csg.Polygon{Points: []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 2, Y: 0}}, Mode: csg.PolygonDepth, Depth: 1}).Build(); err == nil {
		t.Error("expected error for collinear polygon")
	}
	if _, err := (csg.Polygon{Points: []math3d.Vec2{{X: -1, Y: 0}, {X: 1, Y: 0}, {X: 0, Y: 1}}, Mode: csg.PolygonSpin}).Build(); err == nil {
		t.Error("expected error for spin polygon crossing X=0")
	}
	if _, err := (csg.Polygon{Points: []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 0, Y: 1}}, Mode: csg.PolygonPath}).Build(); err == nil {
		t.Error("expected error for nil Path")
	}
	if _, err := csg.EncodeGLB(csg.Result{}, csg.GLBOptions{}); err == nil {
		t.Error("expected error encoding empty Result to GLB")
	}
	empty := csg.Empty()
	b, _ := csg.Box(math3d.Vec3{X: 1, Y: 1, Z: 1})
	if u, err := empty.Union(b); err != nil || math.Abs(u.Volume()-1) > 1e-4 {
		t.Errorf("Empty.Union(box) = %v, %v", u, err)
	}
	if in, err := empty.Intersect(b); err != nil || !in.IsEmpty() {
		t.Errorf("Empty.Intersect(box) = %v, %v", in, err)
	}
	if sub, err := empty.Subtract(b); err != nil || !sub.IsEmpty() {
		t.Errorf("Empty.Subtract(box) = %v, %v", sub, err)
	}
}

func TestNumericalSafetyAndHardening(t *testing.T) {
	// ParseOp wraps ErrInvalidInput consistently.
	if _, err := csg.ParseOp("xor"); !errors.Is(err, csg.ErrInvalidInput) {
		t.Errorf("ParseOp(xor) = %v, want ErrInvalidInput", err)
	}

	// Huge segments/rings/spinSides clamp safely without OOM.
	if s, err := csg.Sphere(1, 1_000_000, 1_000_000); err != nil || s.IsEmpty() {
		t.Fatalf("clamped huge Sphere = %v, %v", s, err)
	}
	if s, err := csg.Torus(2, 0.5, 1_000_000, 1_000_000); err != nil || s.IsEmpty() {
		t.Fatalf("clamped huge Torus = %v, %v", s, err)
	}

	// Self-intersecting asymmetric bowtie polygon (non-zero signed area) must be rejected.
	bowtie := []math3d.Vec2{{X: 0, Y: 0}, {X: 3, Y: 2}, {X: 3, Y: 0}, {X: 0, Y: 1}}
	if _, err := (csg.Polygon{Points: bowtie, Mode: csg.PolygonDepth, Depth: 1}).Build(); !errors.Is(err, csg.ErrInvalidInput) {
		t.Errorf("bowtie polygon err = %v, want ErrInvalidInput", err)
	}

	// Polygon with too many points returns ErrComplexityLimit.
	many := make([]math3d.Vec2, 3000)
	for i := range many {
		a := 2 * math.Pi * float64(i) / float64(len(many))
		many[i] = math3d.Vec2{X: float32(math.Cos(a)), Y: float32(math.Sin(a))}
	}
	if _, err := (csg.Polygon{Points: many, Mode: csg.PolygonDepth, Depth: 1}).Build(); !errors.Is(err, csg.ErrComplexityLimit) {
		t.Errorf("3000-point polygon err = %v, want ErrComplexityLimit", err)
	}

	// Tiny positive path interval must clamp to maxPathSteps (no float->int overflow to 1 on amd64).
	straight := math3d.NewCubicBezier3D(
		math3d.Vec3{X: 0, Y: 0, Z: 0},
		math3d.Vec3{X: 0, Y: 0, Z: -1},
		math3d.Vec3{X: 0, Y: 0, Z: -2},
		math3d.Vec3{X: 0, Y: 0, Z: -3},
	)
	sq := []math3d.Vec2{{X: -0.5, Y: -0.5}, {X: 0.5, Y: -0.5}, {X: 0.5, Y: 0.5}, {X: -0.5, Y: 0.5}}
	swept, err := csg.Polygon{
		Points:   sq,
		Mode:     csg.PolygonPath,
		Path:     straight,
		Interval: 1e-30,
		Rotation: csg.PathRotationPath,
	}.Build()
	if err != nil {
		t.Fatalf("tiny interval path build: %v", err)
	}
	sweptRes := swept.ToMesh()
	assertValidMesh(t, sweptRes)
	// Clamped to maxPathSteps (512) => at least 512*4*2 side triangles.
	if triCount := len(sweptRes.Mesh.Indices) / 3; triCount < 4000 {
		t.Errorf("tiny interval produced only %d triangles; expected maxPathSteps clamping", triCount)
	}

	// Unknown PathRotation must return ErrInvalidInput.
	if _, err := (csg.Polygon{
		Points:   sq,
		Mode:     csg.PolygonPath,
		Path:     straight,
		Rotation: csg.PathRotation(99),
	}).Build(); !errors.Is(err, csg.ErrInvalidInput) {
		t.Errorf("invalid PathRotation err = %v, want ErrInvalidInput", err)
	}

	// ColliderFromMesh handles empty, NaN vertices, non-finite transform, and singular transform safely.
	if c := csg.ColliderFromMesh(render3d.Mesh{}, math3d.Mat4Identity()); len(c.Triangles) != 0 {
		t.Errorf("empty ColliderFromMesh triangles = %d, want 0", len(c.Triangles))
	}
	nanMesh := render3d.Mesh{
		Positions: []math3d.Vec3{{X: float32(math.NaN()), Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
		Indices:   []uint32{0, 1, 2},
	}
	if c := csg.ColliderFromMesh(nanMesh, math3d.Mat4Identity()); len(c.Triangles) != 0 {
		t.Errorf("NaN mesh ColliderFromMesh triangles = %d, want 0", len(c.Triangles))
	}
	box, _ := csg.Box(math3d.Vec3{X: 2, Y: 2, Z: 2})
	boxMesh := box.ToMesh().Mesh
	nanMat := math3d.Mat4Identity()
	nanMat[12] = float32(math.NaN())
	if c := csg.ColliderFromMesh(boxMesh, nanMat); len(c.Triangles) != 0 {
		t.Errorf("NaN transform ColliderFromMesh triangles = %d, want 0", len(c.Triangles))
	}
	if c := csg.ColliderFromMesh(boxMesh, math3d.Scale(math3d.Vec3{X: 0, Y: 1, Z: 1})); len(c.Triangles) != 0 {
		t.Errorf("singular transform ColliderFromMesh triangles = %d, want 0", len(c.Triangles))
	}

	// ToMesh never emits -0.0 float bits in positions, normals, or UVs.
	for i, p := range boxMesh.Positions {
		if math.Signbit(float64(p.X)) && p.X == 0 || math.Signbit(float64(p.Y)) && p.Y == 0 || math.Signbit(float64(p.Z)) && p.Z == 0 {
			t.Fatalf("position %d contains -0.0: %v", i, p)
		}
	}
	for i, n := range boxMesh.Normals {
		if math.Signbit(float64(n.X)) && n.X == 0 || math.Signbit(float64(n.Y)) && n.Y == 0 || math.Signbit(float64(n.Z)) && n.Z == 0 {
			t.Fatalf("normal %d contains -0.0: %v", i, n)
		}
	}
}
