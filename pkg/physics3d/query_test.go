package physics3d_test

import (
	"bytes"
	"encoding/json"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

type boundedVoxelGrid struct {
	size   float32
	blocks map[[3]int]bool
}

func (g *boundedVoxelGrid) VoxelSize() float32       { return g.size }
func (g *boundedVoxelGrid) IsSolid(x, y, z int) bool { return g.blocks[[3]int{x, y, z}] }
func (g *boundedVoxelGrid) VoxelBounds() (physics3d.Vec3, physics3d.Vec3, bool) {
	if len(g.blocks) == 0 {
		return physics3d.Vec3{}, physics3d.Vec3{}, false
	}
	first := true
	var x0, y0, z0, x1, y1, z1 int
	for k := range g.blocks {
		if !g.blocks[k] {
			continue
		}
		if first {
			x0, y0, z0 = k[0], k[1], k[2]
			x1, y1, z1 = k[0], k[1], k[2]
			first = false
			continue
		}
		x0, y0, z0 = min(x0, k[0]), min(y0, k[1]), min(z0, k[2])
		x1, y1, z1 = max(x1, k[0]), max(y1, k[1]), max(z1, k[2])
	}
	if first {
		return physics3d.Vec3{}, physics3d.Vec3{}, false
	}
	return physics3d.Vec3{
			X: float32(x0) * g.size,
			Y: float32(y0) * g.size,
			Z: float32(z0) * g.size,
		},
		physics3d.Vec3{
			X: float32(x1+1) * g.size,
			Y: float32(y1+1) * g.size,
			Z: float32(z1+1) * g.size,
		}, true
}

func makeQueryHull(t *testing.T, rx, ry, rz float32) physics3d.ConvexHull {
	t.Helper()
	pts := []physics3d.Vec3{
		{X: -rx, Y: -ry, Z: -rz},
		{X: rx, Y: -ry, Z: -rz},
		{X: rx, Y: ry, Z: -rz},
		{X: -rx, Y: ry, Z: -rz},
		{X: -rx, Y: -ry, Z: rz},
		{X: rx, Y: -ry, Z: rz},
		{X: rx, Y: ry, Z: rz},
		{X: -rx, Y: ry, Z: rz},
	}
	h, err := physics3d.NewConvexHull(pts, 16)
	if err != nil {
		t.Fatalf("NewConvexHull: %v", err)
	}
	return h
}

func makeOctahedronHull(t *testing.T, r float32) physics3d.ConvexHull {
	t.Helper()
	pts := []physics3d.Vec3{
		{X: r}, {X: -r},
		{Y: r}, {Y: -r},
		{Z: r}, {Z: -r},
	}
	h, err := physics3d.NewConvexHull(pts, 16)
	if err != nil {
		t.Fatalf("NewConvexHull octahedron: %v", err)
	}
	return h
}

func allEightShapes(t *testing.T) []struct {
	name  string
	shape physics3d.Shape
} {
	t.Helper()
	rotY := physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, 0.35)
	obb := physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.45, Y: 0.5, Z: 0.4}})
	obb.Rot = rotY
	hull := physics3d.ConvexHullShape(makeOctahedronHull(t, 0.55))
	hull.Rot = physics3d.QuatFromAxisAngle(physics3d.Vec3{X: 1, Y: 1}.Norm(), 0.4)
	cyl := physics3d.CylinderShape(physics3d.VerticalCylinder(physics3d.Vec3{}, 0.45, 1.2))
	tCap := physics3d.TaperedCapsuleShape(physics3d.VerticalTaperedCapsule(physics3d.Vec3{}, 0.5, 0.25, 1.4))
	tCyl := physics3d.TaperedCylinderShape(physics3d.VerticalTaperedCylinder(physics3d.Vec3{}, 0.5, 0.2, 1.2))
	comp := physics3d.CompoundShape(
		physics3d.CompoundChild{
			Shape:  physics3d.CylinderShape(physics3d.VerticalCylinder(physics3d.Vec3{}, 0.35, 0.9)),
			Offset: physics3d.Vec3{Y: -0.25},
		},
		physics3d.CompoundChild{
			Shape:  physics3d.ConvexHullShape(makeQueryHull(t, 0.35, 0.35, 0.35)),
			Offset: physics3d.Vec3{Y: 0.35},
		},
	)
	return []struct {
		name  string
		shape physics3d.Shape
	}{
		{"box", obb},
		{"sphere", physics3d.SphereShape(physics3d.Sphere{Radius: 0.5})},
		{"capsule", physics3d.CapsuleShape(physics3d.VerticalCapsule(physics3d.Vec3{}, 0.35, 1.3))},
		{"convex_hull", hull},
		{"cylinder", cyl},
		{"tapered_capsule", tCap},
		{"tapered_cylinder", tCyl},
		{"compound", comp},
	}
}

func TestShapeCastAllConvexAndTaperedAgainstAllTargets(t *testing.T) {
	all := allEightShapes(t)
	casters := []struct {
		name  string
		shape physics3d.Shape
	}{
		{"convex_hull", all[3].shape},
		{"cylinder", all[4].shape},
		{"tapered_capsule", all[5].shape},
		{"tapered_cylinder", all[6].shape},
		{"compound_hull_cyl", all[7].shape},
	}

	delta := physics3d.Vec3{X: 12}
	for _, caster := range casters {
		for _, target := range all {
			t.Run(caster.name+"_vs_"+target.name, func(t *testing.T) {
				w := physics3d.NewWorld()
				body := w.AddBody(physics3d.NewStaticBody(target.shape, physics3d.Vec3{X: 6}))

				hit, ok := w.ShapeCast(caster.shape, physics3d.Vec3{}, physics3d.QuatIdentity(), delta)
				if !ok {
					t.Fatalf("expected hit sweeping %s into %s", caster.name, target.name)
				}
				if hit.Body != body {
					t.Fatalf("hit.Body = %v, want %v", hit.Body, body)
				}
				if !(hit.T > 0) || !(hit.T < 1) {
					t.Fatalf("hit.T = %v, want in (0, 1)", hit.T)
				}
				if !scNear32(hit.Distance, hit.T*12, 1e-3) {
					t.Fatalf("hit.Distance = %v, want %v", hit.Distance, hit.T*12)
				}
				nLen := hit.Normal.Len()
				if !scNear32(nLen, 1, 1e-3) {
					t.Fatalf("hit.Normal not unit length: %v (len=%v)", hit.Normal, nLen)
				}
				// Normal must point from target back toward moving (-X direction).
				if !(hit.Normal.Dot(delta) < 0) {
					t.Fatalf("hit.Normal %v does not oppose delta %v", hit.Normal, delta)
				}
				// Just before TOI must NOT overlap; slightly past TOI MUST overlap.
				before := caster.shape.Translated(delta.Scale(max(float32(0), hit.T-2e-3)))
				if c := physics3d.TestShapes(before, body.WorldShape()); c.Hit {
					t.Fatalf("overlapping before TOI (t=%v): depth=%v", hit.T, c.Depth)
				}
				after := caster.shape.Translated(delta.Scale(min(float32(1), hit.T+5e-3)))
				if c := physics3d.TestShapes(after, body.WorldShape()); !c.Hit {
					t.Fatalf("not overlapping after TOI (t=%v)", hit.T)
				}

				// Verify ShapeCastAll agrees with ShapeCast.
				allHits := w.ShapeCastAll(caster.shape, physics3d.Vec3{}, physics3d.QuatIdentity(), delta)
				if len(allHits) == 0 || allHits[0] != hit {
					t.Fatalf("ShapeCastAll[0] = %+v, want %+v", allHits, hit)
				}
			})
		}
	}
}

func TestShapeCastConvexCylinderTaperedAgainstStaticColliders(t *testing.T) {
	hull := physics3d.ConvexHullShape(makeQueryHull(t, 0.5, 0.5, 0.5))
	cyl := physics3d.CylinderShape(physics3d.VerticalCylinder(physics3d.Vec3{}, 0.5, 1.0))
	tCap := physics3d.TaperedCapsuleShape(physics3d.VerticalTaperedCapsule(physics3d.Vec3{}, 0.5, 0.3, 1.4))
	tCyl := physics3d.TaperedCylinderShape(physics3d.VerticalTaperedCylinder(physics3d.Vec3{}, 0.5, 0.2, 1.0))

	shapes := []struct {
		name   string
		shape  physics3d.Shape
		wantX  float32 // expected travel when sweeping from x=0 to wall at x=5
		wantY  float32 // expected travel when sweeping from y=10 down to floor at y=2
		wantVX float32 // expected travel when sweeping from x=0 to voxel wall at x=5
	}{
		{"hull", hull, 4.5, 7.5, 4.5},
		{"cylinder", cyl, 4.5, 7.5, 4.5},
		{"tapered_capsule", tCap, 4.5, 7.3, 4.5},
		{"tapered_cylinder", tCyl, 4.5, 7.5, 4.5},
	}

	// 1. TriMeshCollider wall at x = 5.
	wTM := physics3d.NewWorld()
	tm := wTM.AddTriMesh(physics3d.NewTriMeshCollider(
		[]physics3d.Vec3{{X: 5, Y: -5, Z: -5}, {X: 5, Y: 5, Z: -5}, {X: 5, Y: 5, Z: 5}, {X: 5, Y: -5, Z: 5}},
		[]uint32{0, 1, 2, 0, 2, 3},
	))

	// 2. HeightfieldCollider flat terrain at y = 2.
	wHF := physics3d.NewWorld()
	heights := make([]float32, 6*6)
	for i := range heights {
		heights[i] = 2
	}
	hf := wHF.AddHeightfield(physics3d.NewHeightfieldCollider(6, 6, 2, physics3d.Vec3{}, heights))

	// 3. VoxelCollider wall at x = 5..6.
	wVox := physics3d.NewWorld()
	vg := &boundedVoxelGrid{size: 1, blocks: map[[3]int]bool{}}
	for y := -2; y <= 3; y++ {
		for z := -2; z <= 2; z++ {
			vg.blocks[[3]int{5, y, z}] = true
		}
	}
	vc := wVox.AddVoxelCollider(physics3d.NewVoxelCollider(vg))

	for _, tc := range shapes {
		t.Run(tc.name, func(t *testing.T) {
			h, ok := wTM.ShapeCast(tc.shape, physics3d.Vec3{}, physics3d.QuatIdentity(), physics3d.Vec3{X: 20})
			if !ok || h.TriMesh != tm || !scNear32(h.Distance, tc.wantX, 2e-3) || !scNearVec3(h.Normal, physics3d.Vec3{X: -1}, 1e-3) {
				t.Fatalf("TriMesh cast = (%+v, %v), want dist=%v normal=(-1,0,0)", h, ok, tc.wantX)
			}

			h, ok = wHF.ShapeCast(tc.shape, physics3d.Vec3{X: 5, Y: 10, Z: 5}, physics3d.QuatIdentity(), physics3d.Vec3{Y: -20})
			if !ok || h.Heightfield != hf || !scNear32(h.Distance, tc.wantY, 2e-3) || !scNearVec3(h.Normal, physics3d.Vec3{Y: 1}, 1e-3) {
				t.Fatalf("Heightfield cast = (%+v, %v), want dist=%v normal=(0,1,0)", h, ok, tc.wantY)
			}

			h, ok = wVox.ShapeCast(tc.shape, physics3d.Vec3{X: 0, Y: 1, Z: 0}, physics3d.QuatIdentity(), physics3d.Vec3{X: 20})
			if !ok || h.Voxel != vc || !scNear32(h.Distance, tc.wantVX, 2e-3) || !scNearVec3(h.Normal, physics3d.Vec3{X: -1}, 1e-3) {
				t.Fatalf("Voxel cast = (%+v, %v), want dist=%v normal=(-1,0,0)", h, ok, tc.wantVX)
			}
		})
	}
}

func TestShapeCastTouchingAtZeroConvex(t *testing.T) {
	// Convex hull [-1, 1]^3 touching box [1, 3] x [-1, 1]^2 at x = 1.
	hull := physics3d.ConvexHullShape(makeQueryHull(t, 1, 1, 1))
	box := physics3d.BoxShape(physics3d.Box{Center: physics3d.Vec3{X: 2}, HalfExtents: physics3d.Vec3{X: 1, Y: 1, Z: 1}})

	// Pushing INTO the touching box must hit at T == 0 (never tunnel).
	h, ok := physics3d.ShapeCastShape(hull, physics3d.Vec3{X: 2}, box)
	if !ok || h.T != 0 || h.Distance != 0 || !scNearVec3(h.Normal, physics3d.Vec3{X: -1}, 1e-3) {
		t.Fatalf("touching approach = (%+v, %v), want T=0 normal=(-1,0,0)", h, ok)
	}

	// Pulling AWAY from the touching box must NOT hit.
	if h, ok := physics3d.ShapeCastShape(hull, physics3d.Vec3{X: -2}, box); ok {
		t.Fatalf("touching retract unexpectedly hit: %+v", h)
	}

	// Sliding tangentially along the touching face must NOT hit.
	if h, ok := physics3d.ShapeCastShape(hull, physics3d.Vec3{Y: 2}, box); ok {
		t.Fatalf("touching slide unexpectedly hit: %+v", h)
	}
}

func TestShapeCastCompoundTriggerAndExcludeBodies(t *testing.T) {
	w := physics3d.NewWorld()
	comp := physics3d.CompoundShape(
		physics3d.CompoundChild{
			Shape:   physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 2, Z: 2}}),
			Offset:  physics3d.Vec3{X: 3},
			Trigger: true,
		},
		physics3d.CompoundChild{
			Shape:  physics3d.CylinderShape(physics3d.VerticalCylinder(physics3d.Vec3{}, 0.5, 4)),
			Offset: physics3d.Vec3{X: 6},
		},
	)
	cb := w.AddBody(physics3d.NewStaticBody(comp, physics3d.Vec3{}))
	farWall := w.AddBody(physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 2, Z: 2}}),
		physics3d.Vec3{X: 10},
	))

	hull := physics3d.ConvexHullShape(makeQueryHull(t, 0.4, 0.4, 0.4))
	// IgnoreTriggers skips child 0 (trigger) and hits child 1 (solid cylinder).
	h, ok := w.ShapeCastWith(hull, physics3d.Vec3{}, physics3d.QuatIdentity(), physics3d.Vec3{X: 15}, physics3d.ShapeCastOptions{
		IgnoreTriggers: true,
	})
	if !ok || h.Body != cb || h.ChildIndex != 1 {
		t.Fatalf("IgnoreTriggers compound cast = (%+v, %v), want child 1 of cb", h, ok)
	}

	// ExcludeBodies skips cb completely and hits farWall.
	h, ok = w.ShapeCastWith(hull, physics3d.Vec3{}, physics3d.QuatIdentity(), physics3d.Vec3{X: 15}, physics3d.ShapeCastOptions{
		ExcludeBodies: []*physics3d.Body{cb},
	})
	if !ok || h.Body != farWall {
		t.Fatalf("ExcludeBodies cast = (%+v, %v), want farWall", h, ok)
	}
}

func TestWorldTestMotionNonMutatingAndRecovery(t *testing.T) {
	w := physics3d.NewWorld()
	wall := w.AddBody(physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1, Y: 4, Z: 6}}),
		physics3d.Vec3{X: 6},
	))
	wall2 := w.AddBody(physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 4, Y: 4, Z: 1}}),
		physics3d.Vec3{X: 2, Z: 6},
	))
	trigger := w.AddBody(physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 4, Z: 4}}),
		physics3d.Vec3{X: 2.5},
	))
	trigger.IsTrigger = true
	dyn := w.AddBody(physics3d.NewDynamicBody(
		physics3d.CylinderShape(physics3d.VerticalCylinder(physics3d.Vec3{}, 0.5, 1.0)),
		physics3d.Vec3{X: -4, Y: 2},
		3.0,
	))
	dyn.Vel = physics3d.Vec3{X: 1.5, Y: -0.25, Z: 0.5}

	w.AddTriMesh(physics3d.NewTriMeshCollider(
		[]physics3d.Vec3{{X: -10, Y: -2, Z: -10}, {X: 10, Y: -2, Z: -10}, {X: 10, Y: -2, Z: 10}, {X: -10, Y: -2, Z: 10}},
		[]uint32{0, 2, 1, 0, 3, 2},
	))

	// Snapshot full world state + checksum before any TestMotion calls.
	snapBefore, err := json.Marshal(w.Save())
	if err != nil {
		t.Fatalf("marshal before: %v", err)
	}
	sumBefore := w.Checksum()

	// 1. Clean sweep with Margin and IgnoreTriggers against wall at x = 5.
	cyl := physics3d.CylinderShape(physics3d.VerticalCylinder(physics3d.Vec3{}, 0.5, 1.2))
	res := w.TestMotion(cyl, physics3d.Vec3{}, physics3d.QuatIdentity(), physics3d.Vec3{X: 10}, physics3d.TestMotionOptions{
		IgnoreTriggers: true,
		Margin:         0.05,
	})
	if !res.Hit || res.Body != wall {
		t.Fatalf("TestMotion hit = %+v, want wall", res)
	}
	if !scNear32(res.UnsafeFraction, 0.45, 2e-3) {
		t.Fatalf("UnsafeFraction = %v, want 0.45", res.UnsafeFraction)
	}
	if !scNear32(res.SafeFraction, 0.445, 2e-3) || !(res.SafeFraction <= res.UnsafeFraction) {
		t.Fatalf("SafeFraction = %v, want ~0.445 <= %v", res.SafeFraction, res.UnsafeFraction)
	}
	if !scNearVec3(res.Travel, physics3d.Vec3{X: 10 * res.SafeFraction}, 1e-4) ||
		!scNearVec3(res.Travel.Add(res.Remainder), physics3d.Vec3{X: 10}, 1e-4) {
		t.Fatalf("Travel=%v Remainder=%v do not sum to delta", res.Travel, res.Remainder)
	}
	if !scNearVec3(res.Normal, physics3d.Vec3{X: -1}, 1e-3) {
		t.Fatalf("Normal = %v, want (-1,0,0)", res.Normal)
	}
	// At from + Travel, cylinder must not overlap wall.
	if c := physics3d.TestShapes(cyl.Translated(res.Travel), wall.WorldShape()); c.Hit {
		t.Fatalf("SafeFraction position overlaps wall: depth=%v", c.Depth)
	}

	// 2. Starting embedded WITHOUT Recovery -> SafeFraction == 0, Depth > 0.
	embStart := physics3d.Vec3{X: 4.8}
	resEmb := w.TestMotion(cyl, embStart, physics3d.QuatIdentity(), physics3d.Vec3{X: -3}, physics3d.TestMotionOptions{
		IgnoreTriggers: true,
		Recovery:       false,
	})
	if !resEmb.Hit || resEmb.Recovered || resEmb.SafeFraction != 0 || resEmb.UnsafeFraction != 0 || !(resEmb.Depth > 0.25) {
		t.Fatalf("embedded no-recovery = %+v, want Hit=true Safe=0 Depth>0.25", resEmb)
	}

	// 3. Starting embedded WITH Recovery moving away -> recovers out of wall and completes full move.
	resRec := w.TestMotion(cyl, embStart, physics3d.QuatIdentity(), physics3d.Vec3{X: -3}, physics3d.TestMotionOptions{
		IgnoreTriggers: true,
		Recovery:       true,
	})
	if resRec.Hit || !resRec.Recovered || resRec.SafeFraction != 1 || resRec.UnsafeFraction != 1 {
		t.Fatalf("embedded recovery away = %+v, want Hit=false Recovered=true Safe=1", resRec)
	}
	if !(resRec.Recovery.X < -0.25) {
		t.Fatalf("Recovery = %v, want X <= -0.25", resRec.Recovery)
	}
	if c := physics3d.TestShapes(cyl.Translated(embStart.Add(resRec.Recovery)), wall.WorldShape()); c.Hit {
		t.Fatalf("post-recovery pose still overlaps wall: %+v", c)
	}

	// 4. Embedded in 2-wall corner (wall at x=5 and wall2 at z=5) WITH Recovery.
	cornerStart := physics3d.Vec3{X: 4.85, Z: 4.85}
	resCorner := w.TestMotion(
		physics3d.SphereShape(physics3d.Sphere{Radius: 0.5}),
		cornerStart,
		physics3d.QuatIdentity(),
		physics3d.Vec3{X: -1, Z: -1},
		physics3d.TestMotionOptions{IgnoreTriggers: true, Recovery: true, MaxRecoveryIterations: 8},
	)
	if resCorner.Hit || !resCorner.Recovered {
		t.Fatalf("corner recovery = %+v, want Hit=false Recovered=true", resCorner)
	}
	resolvedPos := cornerStart.Add(resCorner.Recovery)
	if c := physics3d.TestShapes(physics3d.SphereShape(physics3d.Sphere{Center: resolvedPos, Radius: 0.5}), wall.WorldShape()); c.Hit {
		t.Fatalf("corner recovery still overlaps wall: %+v", c)
	}
	if c := physics3d.TestShapes(physics3d.SphereShape(physics3d.Sphere{Center: resolvedPos, Radius: 0.5}), wall2.WorldShape()); c.Hit {
		t.Fatalf("corner recovery still overlaps wall2: %+v", c)
	}

	// 5. Clear sweep with no obstacles along path.
	resClear := w.TestMotion(cyl, physics3d.Vec3{Y: 10}, physics3d.QuatIdentity(), physics3d.Vec3{X: 5}, physics3d.TestMotionOptions{})
	if resClear.Hit || resClear.SafeFraction != 1 || resClear.UnsafeFraction != 1 || resClear.Travel != (physics3d.Vec3{X: 5}) || resClear.Remainder != (physics3d.Vec3{}) {
		t.Fatalf("clear TestMotion = %+v", resClear)
	}

	// Verify World and all bodies are completely unmodified (bit-identical snapshot & checksum).
	snapAfter, err := json.Marshal(w.Save())
	if err != nil {
		t.Fatalf("marshal after: %v", err)
	}
	if !bytes.Equal(snapBefore, snapAfter) {
		t.Fatalf("World snapshot mutated by TestMotion!")
	}
	if w.Checksum() != sumBefore {
		t.Fatalf("World checksum changed by TestMotion: before=%x after=%x", sumBefore, w.Checksum())
	}
}

func bruteForceTriMeshClosest(tm *physics3d.TriMeshCollider, p physics3d.Vec3, maxDist float32) (dist float32, triIdx int, ok bool) {
	bestDistSq := float64(maxDist) * float64(maxDist)
	if math.IsInf(float64(maxDist), 1) {
		bestDistSq = math.Inf(1)
	}
	triIdx = -1
	for i, tri := range tm.Triangles {
		q := bruteClosestPointOnTri(p, tri)
		dx := float64(p.X) - float64(q.X)
		dy := float64(p.Y) - float64(q.Y)
		dz := float64(p.Z) - float64(q.Z)
		ds := dx*dx + dy*dy + dz*dz
		if ds < bestDistSq || (!ok && ds == bestDistSq) {
			bestDistSq = ds
			triIdx = i
			ok = true
		}
	}
	if !ok {
		return 0, -1, false
	}
	d := float32(math.Sqrt(bestDistSq))
	if d > maxDist {
		return 0, -1, false
	}
	return d, triIdx, true
}

func bruteClosestPointOnTri(p physics3d.Vec3, tri physics3d.Triangle) physics3d.Vec3 {
	type v3 struct{ x, y, z float64 }
	sub := func(a, b v3) v3 { return v3{a.x - b.x, a.y - b.y, a.z - b.z} }
	add := func(a, b v3) v3 { return v3{a.x + b.x, a.y + b.y, a.z + b.z} }
	scale := func(a v3, s float64) v3 { return v3{a.x * s, a.y * s, a.z * s} }
	dot := func(a, b v3) float64 { return a.x*b.x + a.y*b.y + a.z*b.z }

	pp := v3{float64(p.X), float64(p.Y), float64(p.Z)}
	a := v3{float64(tri.A.X), float64(tri.A.Y), float64(tri.A.Z)}
	b := v3{float64(tri.B.X), float64(tri.B.Y), float64(tri.B.Z)}
	c := v3{float64(tri.C.X), float64(tri.C.Y), float64(tri.C.Z)}

	ab, ac, ap := sub(b, a), sub(c, a), sub(pp, a)
	d1, d2 := dot(ab, ap), dot(ac, ap)
	if d1 <= 0 && d2 <= 0 {
		return tri.A
	}
	bp := sub(pp, b)
	d3, d4 := dot(ab, bp), dot(ac, bp)
	if d3 >= 0 && d4 <= d3 {
		return tri.B
	}
	vc := d1*d4 - d3*d2
	if vc <= 0 && d1 >= 0 && d3 <= 0 {
		q := add(a, scale(ab, d1/(d1-d3)))
		return physics3d.Vec3{X: float32(q.x), Y: float32(q.y), Z: float32(q.z)}
	}
	cp := sub(pp, c)
	d5, d6 := dot(ab, cp), dot(ac, cp)
	if d6 >= 0 && d5 <= d6 {
		return tri.C
	}
	vb := d5*d2 - d1*d6
	if vb <= 0 && d2 >= 0 && d6 <= 0 {
		q := add(a, scale(ac, d2/(d2-d6)))
		return physics3d.Vec3{X: float32(q.x), Y: float32(q.y), Z: float32(q.z)}
	}
	va := d3*d6 - d5*d4
	if va <= 0 && (d4-d3) >= 0 && (d5-d6) >= 0 {
		w := (d4 - d3) / ((d4 - d3) + (d5 - d6))
		q := add(b, scale(sub(c, b), w))
		return physics3d.Vec3{X: float32(q.x), Y: float32(q.y), Z: float32(q.z)}
	}
	denom := 1.0 / (va + vb + vc)
	q := add(add(a, scale(ab, vb*denom)), scale(ac, vc*denom))
	return physics3d.Vec3{X: float32(q.x), Y: float32(q.y), Z: float32(q.z)}
}

func TestTriMeshClosestPointMatchesBruteForce(t *testing.T) {
	rng := rand.New(rand.NewPCG(4372, 1))
	const triCount = 400
	verts := make([]physics3d.Vec3, 0, triCount*3)
	indices := make([]uint32, 0, triCount*3)
	for i := range triCount {
		cx := (rng.Float32()*2 - 1) * 20
		cy := (rng.Float32()*2 - 1) * 15
		cz := (rng.Float32()*2 - 1) * 20
		a := physics3d.Vec3{X: cx, Y: cy, Z: cz}
		b := physics3d.Vec3{X: cx + rng.Float32()*2 + 0.3, Y: cy + (rng.Float32()*2 - 1), Z: cz + (rng.Float32()*2 - 1)}
		c := physics3d.Vec3{X: cx + (rng.Float32()*2 - 1), Y: cy + rng.Float32()*2 + 0.3, Z: cz + (rng.Float32()*2 - 1)}
		base := uint32(i * 3)
		verts = append(verts, a, b, c)
		indices = append(indices, base, base+1, base+2)
	}
	tm := physics3d.NewTriMeshCollider(verts, indices)
	inf := float32(math.Inf(1))

	for i := range 200 {
		p := physics3d.Vec3{
			X: (rng.Float32()*2 - 1) * 25,
			Y: (rng.Float32()*2 - 1) * 20,
			Z: (rng.Float32()*2 - 1) * 25,
		}
		maxDist := inf
		if i%3 == 0 {
			maxDist = 4.0
		} else if i%5 == 0 {
			maxDist = 0.5
		}
		got, ok := tm.ClosestPoint(p, maxDist)
		wantDist, _, wantOK := bruteForceTriMeshClosest(tm, p, maxDist)
		if ok != wantOK {
			t.Fatalf("query %d p=%v maxDist=%v: ok=%v want=%v (got=%+v wantDist=%v)", i, p, maxDist, ok, wantOK, got, wantDist)
		}
		if !ok {
			continue
		}
		if !scNear32(got.Distance, wantDist, 1e-4) {
			t.Fatalf("query %d: dist=%v want=%v", i, got.Distance, wantDist)
		}
		if !scNear32(p.Sub(got.Point).Len(), got.Distance, 1e-4) {
			t.Fatalf("query %d: |p-Point|=%v != Distance=%v", i, p.Sub(got.Point).Len(), got.Distance)
		}
		if !scNear32(got.Normal.Len(), 1, 1e-3) {
			t.Fatalf("query %d: Normal not unit: %v", i, got.Normal)
		}
		if got.TriangleIndex < 0 || got.TriangleIndex >= len(tm.Triangles) {
			t.Fatalf("query %d: invalid TriangleIndex %d", i, got.TriangleIndex)
		}
		if got.TriMesh != tm {
			t.Fatalf("query %d: TriMesh mismatch", i)
		}
	}

	// Exact vertex on a triangle with maxDist == 0, and centroid within float32 tolerance.
	tri0 := tm.Triangles[0]
	got, ok := tm.ClosestPoint(tri0.A, 0)
	if !ok || got.Distance != 0 || !scNearVec3(got.Point, tri0.A, 1e-5) {
		t.Fatalf("on-vertex maxDist=0: got=(%+v, %v)", got, ok)
	}
	mid := tri0.Centroid()
	got, ok = tm.ClosestPoint(mid, 1e-4)
	if !ok || !(got.Distance <= 1e-5) || !scNearVec3(got.Point, mid, 1e-4) {
		t.Fatalf("on-triangle centroid: got=(%+v, %v)", got, ok)
	}
}

func TestHeightfieldAndVoxelClosestPointMatchesBruteForce(t *testing.T) {
	// 1. Heightfield 12x12 undulating hills.
	const cols, rows = 12, 12
	heights := make([]float32, cols*rows)
	for cz := range rows {
		for cx := range cols {
			heights[cz*cols+cx] = float32(math.Sin(float64(cx)*0.6)*1.5 + math.Cos(float64(cz)*0.5)*1.2)
		}
	}
	hf := physics3d.NewHeightfieldCollider(cols, rows, 1.5, physics3d.Vec3{X: -4, Y: 0, Z: -3}, heights)

	// Build equivalent TriMesh for brute-force reference.
	var tris []physics3d.Triangle
	hf.QueryTriangles(hf.Bounds, func(tri physics3d.Triangle) {
		tris = append(tris, tri)
	})
	refVerts := make([]physics3d.Vec3, 0, len(tris)*3)
	refIdx := make([]uint32, 0, len(tris)*3)
	for i, tri := range tris {
		base := uint32(i * 3)
		refVerts = append(refVerts, tri.A, tri.B, tri.C)
		refIdx = append(refIdx, base, base+1, base+2)
	}
	refTM := physics3d.NewTriMeshCollider(refVerts, refIdx)

	rng := rand.New(rand.NewPCG(4372, 2))
	inf := float32(math.Inf(1))
	for i := range 80 {
		p := physics3d.Vec3{
			X: -8 + rng.Float32()*28,
			Y: -4 + rng.Float32()*12,
			Z: -7 + rng.Float32()*28,
		}
		maxDist := inf
		if i%3 == 0 {
			maxDist = 5.0
		}
		got, ok := hf.ClosestPoint(p, maxDist)
		want, wantOK := refTM.ClosestPoint(p, maxDist)
		if ok != wantOK {
			t.Fatalf("hf query %d: ok=%v want=%v", i, ok, wantOK)
		}
		if !ok {
			continue
		}
		if !scNear32(got.Distance, want.Distance, 1e-4) || got.Heightfield != hf {
			t.Fatalf("hf query %d: dist=%v want=%v hf=%v", i, got.Distance, want.Distance, got.Heightfield)
		}
		if !scNear32(got.Normal.Len(), 1, 1e-3) {
			t.Fatalf("hf query %d: normal not unit: %v", i, got.Normal)
		}
	}

	// 2. VoxelCollider (bounded & inside solid block).
	vg := &boundedVoxelGrid{size: 1, blocks: map[[3]int]bool{
		{0, 0, 0}:  true,
		{1, 0, 0}:  true,
		{4, 2, -3}: true,
		{-3, 1, 5}: true,
	}}
	vc := physics3d.NewVoxelCollider(vg)

	// Inside block (0, 0, 0) near +Y top face -> Distance == 0, Inside == true, Normal == (0, 1, 0).
	hIn, ok := vc.ClosestPoint(physics3d.Vec3{X: 0.5, Y: 0.9, Z: 0.5}, 5)
	if !ok || !hIn.Inside || hIn.Distance != 0 || hIn.BlockX != 0 || hIn.BlockY != 0 || hIn.BlockZ != 0 {
		t.Fatalf("voxel inside = (%+v, %v)", hIn, ok)
	}
	if !scNearVec3(hIn.Point, physics3d.Vec3{X: 0.5, Y: 1.0, Z: 0.5}, 1e-4) || !scNearVec3(hIn.Normal, physics3d.Vec3{Y: 1}, 1e-4) {
		t.Fatalf("voxel inside surface projection = pt:%v n:%v", hIn.Point, hIn.Normal)
	}

	// Outside point closest to (4, 2, -3) which occupies [4,5]x[2,3]x[-3,-2].
	hOut, ok := vc.ClosestPoint(physics3d.Vec3{X: 6.5, Y: 2.5, Z: -2.5}, inf)
	if !ok || hOut.Inside || hOut.BlockX != 4 || hOut.BlockY != 2 || hOut.BlockZ != -3 {
		t.Fatalf("voxel outside = (%+v, %v)", hOut, ok)
	}
	if !scNear32(hOut.Distance, 1.5, 1e-4) || !scNearVec3(hOut.Point, physics3d.Vec3{X: 5, Y: 2.5, Z: -2.5}, 1e-4) || !scNearVec3(hOut.Normal, physics3d.Vec3{X: 1}, 1e-4) {
		t.Fatalf("voxel outside geometry = %+v", hOut)
	}
}

func TestWorldClosestPointAllEightShapesAndOptions(t *testing.T) {
	all := allEightShapes(t)
	w := physics3d.NewWorld()
	bodies := make([]*physics3d.Body, len(all))
	for i, item := range all {
		pos := physics3d.Vec3{X: float32(i) * 6, Y: 0, Z: 0}
		b := w.AddBody(physics3d.NewStaticBody(item.shape, pos))
		b.Layer = physics3d.LayerBit(uint(i % 4))
		bodies[i] = b
	}

	inf := float32(math.Inf(1))
	// 1. Interior point for EVERY one of the 8 shapes reports Inside=true, Distance=0, unit outward normal.
	for i, item := range all {
		center := physics3d.Vec3{X: float32(i) * 6, Y: 0, Z: 0}
		if item.name == "compound" {
			// Child 0 sits at Y = -0.25.
			center.Y = -0.25
		}
		h, ok := w.ClosestPoint(center, 2.0)
		if !ok || h.Body != bodies[i] || !h.Inside || h.Distance != 0 {
			t.Fatalf("%s interior ClosestPoint = (%+v, %v), want Inside=true Distance=0 Body=%v", item.name, h, ok, bodies[i])
		}
		if !scNear32(h.Normal.Len(), 1, 1e-3) {
			t.Fatalf("%s interior normal not unit: %v", item.name, h.Normal)
		}
	}

	// 2. Exterior points near each shape match ClosestPoints(tinySphere, body.WorldShape()).
	const epsR = float32(1e-3)
	for i, item := range all {
		p := physics3d.Vec3{X: float32(i)*6 + 1.5, Y: 0.2, Z: 0.4}
		h, ok := w.ClosestPoint(p, inf)
		if !ok || h.Body != bodies[i] || h.Inside {
			t.Fatalf("%s exterior ClosestPoint = (%+v, %v), want exterior hit on body %d", item.name, h, ok, i)
		}
		_, pb, dist, ov := physics3d.ClosestPoints(physics3d.SphereShape(physics3d.Sphere{Center: p, Radius: epsR}), bodies[i].WorldShape())
		if ov {
			t.Fatalf("%s reference probe unexpectedly overlapped", item.name)
		}
		wantDist := dist + epsR
		if !scNear32(h.Distance, wantDist, 2e-3) {
			t.Fatalf("%s exterior dist=%v, want %v", item.name, h.Distance, wantDist)
		}
		if !scNearVec3(h.Point, pb, 2e-3) {
			t.Fatalf("%s exterior point=%v, want %v", item.name, h.Point, pb)
		}
		if !scNear32(h.Normal.Len(), 1, 1e-3) || !(h.Normal.Dot(p.Sub(h.Point)) > 0) {
			t.Fatalf("%s exterior normal=%v does not point toward p", item.name, h.Normal)
		}
	}

	// 3. Filtering options: IgnoreTriggers, ExcludeBodies, LayerMask, MaxDistance.
	bodies[0].IsTrigger = true
	h, ok := w.ClosestPointWith(physics3d.Vec3{X: 0}, physics3d.ClosestPointOptions{
		IgnoreTriggers: true,
	})
	if !ok || h.Body != bodies[1] {
		t.Fatalf("IgnoreTriggers ClosestPointWith = (%+v, %v), want bodies[1]", h, ok)
	}

	h, ok = w.ClosestPointWith(physics3d.Vec3{X: 0}, physics3d.ClosestPointOptions{
		IgnoreTriggers: true,
		ExcludeBodies:  []*physics3d.Body{bodies[1]},
	})
	if !ok || h.Body != bodies[2] {
		t.Fatalf("ExcludeBodies ClosestPointWith = (%+v, %v), want bodies[2]", h, ok)
	}

	if _, ok := w.ClosestPointWith(physics3d.Vec3{X: 0}, physics3d.ClosestPointOptions{
		IgnoreTriggers: true,
		MaxDistance:    2.0,
	}); ok {
		t.Fatal("expected MaxDistance=2.0 to exclude bodies[1] at x=6")
	}

	h, ok = w.ClosestPointWith(physics3d.Vec3{X: 0}, physics3d.ClosestPointOptions{
		LayerMask: physics3d.LayerBit(3),
	})
	if !ok || h.Body != bodies[3] {
		t.Fatalf("LayerMask ClosestPointWith = (%+v, %v), want bodies[3]", h, ok)
	}
}

func TestRaycastWithHitFromInsideAllShapesAndVoxels(t *testing.T) {
	all := allEightShapes(t)
	for _, item := range all {
		t.Run(item.name, func(t *testing.T) {
			w := physics3d.NewWorld()
			origin := physics3d.Vec3{}
			if item.name == "compound" {
				// Place ray origin strictly inside child 0 (cylinder at Y = -0.25)
				// and fire upward (+Y) so it exits child 0 and hits child 1 (box at Y = +0.35)!
				origin = physics3d.Vec3{Y: -0.25}
			}
			self := w.AddBody(physics3d.NewStaticBody(item.shape, physics3d.Vec3{}))
			target := w.AddBody(physics3d.NewStaticBody(
				physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1, Y: 1, Z: 1}}),
				physics3d.Vec3{Y: 5},
			))

			to := physics3d.Vec3{Y: 10}
			// Backward-compatible RaycastFirst hits self at T == 0.
			compat, ok := w.RaycastFirst(origin, to)
			if !ok || compat.Body != self || compat.T != 0 {
				t.Fatalf("RaycastFirst compat = (%+v, %v), want self at T=0", compat, ok)
			}

			// RaycastFirstWith HitFromInside: true also hits self at T == 0.
			inHit, ok := w.RaycastFirstWith(origin, to, physics3d.RaycastOptions{HitFromInside: true})
			if !ok || inHit.Body != self || inHit.T != 0 {
				t.Fatalf("HitFromInside=true = (%+v, %v), want self at T=0", inHit, ok)
			}

			// RaycastFirstWith HitFromInside: false must NOT return a T == 0 hit on the enclosing shape!
			outHit, ok := w.RaycastFirstWith(origin, to, physics3d.RaycastOptions{HitFromInside: false})
			if !ok {
				t.Fatalf("HitFromInside=false missed downstream collider")
			}
			if item.name == "compound" {
				// Child 0 was skipped (started inside), child 1 (at Y=0.35, half=0.35 -> bottom at Y=0) was hit!
				if outHit.Body != self || outHit.ChildIndex != 1 || outHit.T == 0 {
					t.Fatalf("compound HitFromInside=false = %+v, want child 1 at T>0", outHit)
				}
			} else {
				if outHit.Body != target || !(outHit.T > 0) {
					t.Fatalf("HitFromInside=false = %+v, want target at T>0", outHit)
				}
			}

			// RaycastWith must also omit the enclosing shape when HitFromInside: false.
			allHits := w.RaycastWith(origin, to, physics3d.RaycastOptions{HitFromInside: false})
			for _, h := range allHits {
				if h.T == 0 {
					t.Fatalf("RaycastWith HitFromInside=false returned T=0 hit: %+v", h)
				}
			}
		})
	}

	// VoxelCollider HitFromInside: false exits starting solid wall and hits distant solid wall.
	wVox := physics3d.NewWorld()
	vg := &boundedVoxelGrid{size: 1, blocks: map[[3]int]bool{
		{0, 0, 0}: true,
		{1, 0, 0}: true, // adjacent solid block: still inside solid!
		{5, 0, 0}: true, // distant solid block after air gap [2..4]
	}}
	vc := wVox.AddVoxelCollider(physics3d.NewVoxelCollider(vg))

	from := physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}
	to := physics3d.Vec3{X: 10, Y: 0.5, Z: 0.5}

	hIn, ok := wVox.RaycastFirstWith(from, to, physics3d.RaycastOptions{HitFromInside: true})
	if !ok || hIn.Voxel != vc || hIn.T != 0 {
		t.Fatalf("voxel HitFromInside=true = (%+v, %v), want T=0", hIn, ok)
	}
	hOut, ok := wVox.RaycastFirstWith(from, to, physics3d.RaycastOptions{HitFromInside: false})
	if !ok || hOut.Voxel != vc || !scNearVec3(hOut.Point, physics3d.Vec3{X: 5, Y: 0.5, Z: 0.5}, 1e-3) || !scNearVec3(hOut.Normal, physics3d.Vec3{X: -1}, 1e-3) {
		t.Fatalf("voxel HitFromInside=false = (%+v, %v), want hit at x=5 normal=(-1,0,0)", hOut, ok)
	}

	// Firing in -X from inside (0,0,0) into empty air must return NO hit when HitFromInside: false.
	if h, ok := wVox.RaycastFirstWith(from, physics3d.Vec3{X: -10, Y: 0.5, Z: 0.5}, physics3d.RaycastOptions{HitFromInside: false}); ok {
		t.Fatalf("voxel HitFromInside=false exiting into void unexpectedly hit: %+v", h)
	}
}

func TestRaycastWithBackfaceCullingTriggersAndExclusions(t *testing.T) {
	w := physics3d.NewWorld()
	// Two parallel quads along X:
	// - Near quad at x = 3 facing +X (back-facing to a ray going +X!).
	// - Far quad at x = 7 facing -X (front-facing to a ray going +X!).
	tm := w.AddTriMesh(physics3d.NewTriMeshCollider(
		[]physics3d.Vec3{
			// Near quad (x=3), CCW normal = +X: (3,-2,-2), (3,2,-2), (3,2,2), (3,-2,2)
			// e1=(0,4,0), e2=(0,4,4) -> e1 x e2 = (+16, 0, 0) -> +X!
			{X: 3, Y: -2, Z: -2}, {X: 3, Y: 2, Z: -2}, {X: 3, Y: 2, Z: 2}, {X: 3, Y: -2, Z: 2},
			// Far quad (x=7), CCW normal = -X: reversed winding!
			{X: 7, Y: -2, Z: -2}, {X: 7, Y: -2, Z: 2}, {X: 7, Y: 2, Z: 2}, {X: 7, Y: 2, Z: -2},
		},
		[]uint32{0, 1, 2, 0, 2, 3, 4, 5, 6, 4, 6, 7},
	))

	from := physics3d.Vec3{X: 0}
	to := physics3d.Vec3{X: 10}

	// Default (BackfaceCulling: false) hits near quad at x = 3 (normal flipped to -X).
	h0, ok := w.RaycastFirstWith(from, to, physics3d.RaycastOptions{BackfaceCulling: false})
	if !ok || h0.TriMesh != tm || !scNear32(h0.Distance, 3, 1e-3) {
		t.Fatalf("BackfaceCulling=false = (%+v, %v), want x=3", h0, ok)
	}

	// BackfaceCulling: true skips near quad at x = 3 and hits front-facing far quad at x = 7!
	h1, ok := w.RaycastFirstWith(from, to, physics3d.RaycastOptions{BackfaceCulling: true})
	if !ok || h1.TriMesh != tm || !scNear32(h1.Distance, 7, 1e-3) || !scNearVec3(h1.Normal, physics3d.Vec3{X: -1}, 1e-3) {
		t.Fatalf("BackfaceCulling=true = (%+v, %v), want x=7 normal=(-1,0,0)", h1, ok)
	}

	// HeightfieldCollider BackfaceCulling: upward ray from below terrain is culled, downward ray hits!
	wHF := physics3d.NewWorld()
	heights := make([]float32, 4*4)
	for i := range heights {
		heights[i] = 2
	}
	hf := wHF.AddHeightfield(physics3d.NewHeightfieldCollider(4, 4, 2, physics3d.Vec3{}, heights))
	if h, ok := wHF.RaycastFirstWith(physics3d.Vec3{X: 3, Y: 0, Z: 3}, physics3d.Vec3{X: 3, Y: 5, Z: 3}, physics3d.RaycastOptions{BackfaceCulling: true}); ok {
		t.Fatalf("upward heightfield ray unexpectedly hit with BackfaceCulling=true: %+v", h)
	}
	if h, ok := wHF.RaycastFirstWith(physics3d.Vec3{X: 3, Y: 0, Z: 3}, physics3d.Vec3{X: 3, Y: 5, Z: 3}, physics3d.RaycastOptions{BackfaceCulling: false}); !ok || h.Heightfield != hf {
		t.Fatalf("upward heightfield ray missed with BackfaceCulling=false: (%+v, %v)", h, ok)
	}
	if h, ok := wHF.RaycastFirstWith(physics3d.Vec3{X: 3, Y: 5, Z: 3}, physics3d.Vec3{X: 3, Y: 0, Z: 3}, physics3d.RaycastOptions{BackfaceCulling: true}); !ok || h.Heightfield != hf || !scNearVec3(h.Normal, physics3d.Vec3{Y: 1}, 1e-3) {
		t.Fatalf("downward heightfield ray with BackfaceCulling=true = (%+v, %v)", h, ok)
	}

	// IgnoreTriggers (standalone trigger + compound trigger child) + ExcludeBodies + LayerMask.
	wF := physics3d.NewWorld()
	layerA := physics3d.LayerBit(0)
	layerB := physics3d.LayerBit(1)
	trigBody := wF.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 2, Z: 2}}), physics3d.Vec3{X: 2}))
	trigBody.IsTrigger = true
	trigBody.Layer = layerA

	compBody := wF.AddBody(physics3d.NewStaticBody(physics3d.CompoundShape(
		physics3d.CompoundChild{Shape: physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 2, Z: 2}}), Offset: physics3d.Vec3{X: 4}, Trigger: true},
		physics3d.CompoundChild{Shape: physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 2, Z: 2}}), Offset: physics3d.Vec3{X: 6}},
	), physics3d.Vec3{}))
	compBody.Layer = layerA

	solidB := wF.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 2, Z: 2}}), physics3d.Vec3{X: 8}))
	solidB.Layer = layerB

	// IgnoreTriggers skips trigBody and compBody child 0, hitting compBody child 1.
	h, ok := wF.RaycastFirstWith(physics3d.Vec3{}, physics3d.Vec3{X: 12}, physics3d.RaycastOptions{IgnoreTriggers: true})
	if !ok || h.Body != compBody || h.ChildIndex != 1 {
		t.Fatalf("IgnoreTriggers raycast = (%+v, %v), want compBody child 1", h, ok)
	}

	// ExcludeBodies skips compBody too, hitting solidB.
	h, ok = wF.RaycastFirstWith(physics3d.Vec3{}, physics3d.Vec3{X: 12}, physics3d.RaycastOptions{
		IgnoreTriggers: true,
		ExcludeBodies:  []*physics3d.Body{compBody},
	})
	if !ok || h.Body != solidB {
		t.Fatalf("ExcludeBodies raycast = (%+v, %v), want solidB", h, ok)
	}

	// LayerMask selects only layerB.
	hits := wF.RaycastWith(physics3d.Vec3{}, physics3d.Vec3{X: 12}, physics3d.RaycastOptions{LayerMask: layerB})
	if len(hits) != 1 || hits[0].Body != solidB {
		t.Fatalf("LayerMask raycast = %+v, want [solidB]", hits)
	}
}

func TestAdversarialQueryInputs(t *testing.T) {
	nan := float32(math.NaN())
	posInf := float32(math.Inf(1))
	negInf := float32(math.Inf(-1))
	nanVec := physics3d.Vec3{X: nan, Y: 0, Z: 0}
	infVec := physics3d.Vec3{X: posInf, Y: 0, Z: 0}
	hugeVec := physics3d.Vec3{X: 1e38, Y: 0, Z: 0}
	nanQuat := physics3d.Quat{X: nan, W: 1}

	var nilWorld *physics3d.World
	var nilTM *physics3d.TriMeshCollider
	var nilHF *physics3d.HeightfieldCollider
	var nilVC *physics3d.VoxelCollider

	sphere := physics3d.SphereShape(physics3d.Sphere{Radius: 0.5})
	badShapes := []physics3d.Shape{
		physics3d.ConvexHullShape(physics3d.ConvexHull{}),
		physics3d.CylinderShape(physics3d.Cylinder{}),
		physics3d.TaperedCapsuleShape(physics3d.TaperedCapsule{}),
		physics3d.TaperedCylinderShape(physics3d.TaperedCylinder{}),
		physics3d.CompoundShape(),
		physics3d.SphereShape(physics3d.Sphere{Radius: nan}),
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: -1, Y: 1, Z: 1}}),
	}

	// Nil receivers must never panic.
	if _, ok := nilWorld.ShapeCast(sphere, physics3d.Vec3{}, physics3d.QuatIdentity(), physics3d.Vec3{X: 1}); ok {
		t.Fatal("nil world ShapeCast returned hit")
	}
	if got := nilWorld.ShapeCastAll(sphere, physics3d.Vec3{}, physics3d.QuatIdentity(), physics3d.Vec3{X: 1}); got != nil {
		t.Fatal("nil world ShapeCastAll non-nil")
	}
	if res := nilWorld.TestMotion(sphere, physics3d.Vec3{}, physics3d.QuatIdentity(), physics3d.Vec3{X: 1}, physics3d.TestMotionOptions{}); res.Hit {
		t.Fatal("nil world TestMotion hit")
	}
	if _, ok := nilWorld.ClosestPoint(physics3d.Vec3{}, 10); ok {
		t.Fatal("nil world ClosestPoint hit")
	}
	if _, ok := nilWorld.ClosestPointWith(physics3d.Vec3{}, physics3d.ClosestPointOptions{}); ok {
		t.Fatal("nil world ClosestPointWith hit")
	}
	if _, ok := nilWorld.RaycastFirstWith(physics3d.Vec3{}, physics3d.Vec3{X: 1}, physics3d.RaycastOptions{}); ok {
		t.Fatal("nil world RaycastFirstWith hit")
	}
	if hits := nilWorld.RaycastWith(physics3d.Vec3{}, physics3d.Vec3{X: 1}, physics3d.RaycastOptions{}); hits != nil {
		t.Fatal("nil world RaycastWith non-nil")
	}
	if _, ok := nilTM.ClosestPoint(physics3d.Vec3{}, 10); ok {
		t.Fatal("nil TriMesh ClosestPoint hit")
	}
	if _, ok := nilHF.ClosestPoint(physics3d.Vec3{}, 10); ok {
		t.Fatal("nil Heightfield ClosestPoint hit")
	}
	if _, ok := nilVC.ClosestPoint(physics3d.Vec3{}, 10); ok {
		t.Fatal("nil Voxel ClosestPoint hit")
	}

	w := physics3d.NewWorld()
	w.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1, Y: 1, Z: 1}}), physics3d.Vec3{X: 5}))
	tm := w.AddTriMesh(physics3d.NewTriMeshCollider(
		[]physics3d.Vec3{{X: 4, Y: -1, Z: -1}, {X: 4, Y: 1, Z: -1}, {X: 4, Y: 1, Z: 1}},
		[]uint32{0, 1, 2},
	))
	emptyTM := physics3d.NewTriMeshCollider(nil, nil)
	hf := w.AddHeightfield(physics3d.NewHeightfieldCollider(2, 2, 1, physics3d.Vec3{}, []float32{0, 0, 0, 0}))
	vc := w.AddVoxelCollider(physics3d.NewVoxelCollider(&testVoxelGrid{size: 1, blocks: map[[3]int]bool{{5, 0, 0}: true}}))

	if _, ok := emptyTM.ClosestPoint(physics3d.Vec3{}, 10); ok {
		t.Fatal("empty TriMesh ClosestPoint hit")
	}

	// Non-finite vectors/quaternions/maxDist/margin and invalid shapes.
	for _, s := range badShapes {
		if _, ok := w.ShapeCast(s, physics3d.Vec3{}, physics3d.QuatIdentity(), physics3d.Vec3{X: 10}); ok {
			t.Fatalf("bad shape %+v unexpectedly hit ShapeCast", s.Kind)
		}
		if res := w.TestMotion(s, physics3d.Vec3{}, physics3d.QuatIdentity(), physics3d.Vec3{X: 10}, physics3d.TestMotionOptions{Recovery: true}); res.Hit {
			t.Fatalf("bad shape %+v unexpectedly hit TestMotion", s.Kind)
		}
	}

	for _, v := range []physics3d.Vec3{nanVec, infVec, hugeVec} {
		if _, ok := w.ShapeCast(sphere, v, physics3d.QuatIdentity(), physics3d.Vec3{X: 1}); ok {
			t.Fatalf("ShapeCast with origin=%v returned hit", v)
		}
		if _, ok := w.ShapeCast(sphere, physics3d.Vec3{}, physics3d.QuatIdentity(), v); ok {
			t.Fatalf("ShapeCast with delta=%v returned hit", v)
		}
		if res := w.TestMotion(sphere, v, physics3d.QuatIdentity(), physics3d.Vec3{X: 1}, physics3d.TestMotionOptions{Recovery: true}); res.Hit {
			t.Fatalf("TestMotion with from=%v returned hit", v)
		}
		if res := w.TestMotion(sphere, physics3d.Vec3{}, physics3d.QuatIdentity(), v, physics3d.TestMotionOptions{}); res.Hit {
			t.Fatalf("TestMotion with delta=%v returned hit", v)
		}
		if _, ok := w.RaycastFirstWith(v, physics3d.Vec3{X: 10}, physics3d.RaycastOptions{}); ok {
			t.Fatalf("RaycastFirstWith from=%v returned hit", v)
		}
		if _, ok := w.RaycastFirstWith(physics3d.Vec3{}, v, physics3d.RaycastOptions{}); ok {
			t.Fatalf("RaycastFirstWith to=%v returned hit", v)
		}
	}

	if _, ok := w.ShapeCast(sphere, physics3d.Vec3{}, nanQuat, physics3d.Vec3{X: 10}); ok {
		t.Fatal("ShapeCast with NaN quat returned hit")
	}
	if res := w.TestMotion(sphere, physics3d.Vec3{}, nanQuat, physics3d.Vec3{X: 10}, physics3d.TestMotionOptions{}); res.Hit {
		t.Fatal("TestMotion with NaN quat returned hit")
	}
	if res := w.TestMotion(sphere, physics3d.Vec3{}, physics3d.QuatIdentity(), physics3d.Vec3{X: 10}, physics3d.TestMotionOptions{Margin: -0.1}); res.Hit {
		t.Fatal("TestMotion with negative Margin returned hit")
	}
	if res := w.TestMotion(sphere, physics3d.Vec3{}, physics3d.QuatIdentity(), physics3d.Vec3{X: 10}, physics3d.TestMotionOptions{Margin: nan}); res.Hit {
		t.Fatal("TestMotion with NaN Margin returned hit")
	}

	for _, md := range []float32{nan, negInf, -1} {
		if _, ok := w.ClosestPoint(physics3d.Vec3{}, md); ok {
			t.Fatalf("World.ClosestPoint maxDist=%v returned hit", md)
		}
		if _, ok := w.ClosestPointWith(physics3d.Vec3{}, physics3d.ClosestPointOptions{MaxDistance: md}); ok {
			t.Fatalf("World.ClosestPointWith maxDist=%v returned hit", md)
		}
		if _, ok := tm.ClosestPoint(physics3d.Vec3{}, md); ok {
			t.Fatalf("TriMesh.ClosestPoint maxDist=%v returned hit", md)
		}
		if _, ok := hf.ClosestPoint(physics3d.Vec3{}, md); ok {
			t.Fatalf("Heightfield.ClosestPoint maxDist=%v returned hit", md)
		}
		if _, ok := vc.ClosestPoint(physics3d.Vec3{}, md); ok {
			t.Fatalf("Voxel.ClosestPoint maxDist=%v returned hit", md)
		}
	}
	for _, p := range []physics3d.Vec3{nanVec, infVec} {
		if _, ok := w.ClosestPoint(p, 100); ok {
			t.Fatalf("World.ClosestPoint p=%v returned hit", p)
		}
		if _, ok := tm.ClosestPoint(p, 100); ok {
			t.Fatalf("TriMesh.ClosestPoint p=%v returned hit", p)
		}
		if _, ok := hf.ClosestPoint(p, 100); ok {
			t.Fatalf("Heightfield.ClosestPoint p=%v returned hit", p)
		}
		if _, ok := vc.ClosestPoint(p, 100); ok {
			t.Fatalf("Voxel.ClosestPoint p=%v returned hit", p)
		}
	}

	// Zero-length rays and deltas must not panic or hit disjoint targets.
	if _, ok := w.RaycastFirstWith(physics3d.Vec3{}, physics3d.Vec3{}, physics3d.RaycastOptions{}); ok {
		t.Fatal("zero-length RaycastFirstWith hit")
	}
	if hits := w.RaycastWith(physics3d.Vec3{}, physics3d.Vec3{}, physics3d.RaycastOptions{}); hits != nil {
		t.Fatal("zero-length RaycastWith non-nil")
	}
	if _, ok := w.ShapeCast(sphere, physics3d.Vec3{Y: 5}, physics3d.QuatIdentity(), physics3d.Vec3{}); ok {
		t.Fatal("zero-delta disjoint ShapeCast hit")
	}
	if res := w.TestMotion(sphere, physics3d.Vec3{Y: 5}, physics3d.QuatIdentity(), physics3d.Vec3{}, physics3d.TestMotionOptions{}); res.Hit || res.SafeFraction != 1 {
		t.Fatalf("zero-delta disjoint TestMotion = %+v", res)
	}
}

type sparseEmptyBoundedGrid struct {
	size float32
	minB physics3d.Vec3
	maxB physics3d.Vec3
}

func (g *sparseEmptyBoundedGrid) VoxelSize() float32       { return g.size }
func (g *sparseEmptyBoundedGrid) IsSolid(x, y, z int) bool { return false }
func (g *sparseEmptyBoundedGrid) VoxelBounds() (physics3d.Vec3, physics3d.Vec3, bool) {
	return g.minB, g.maxB, true
}

func TestShapeCastFlushAndNearMissFloorSeamSlides(t *testing.T) {
	// Two adjacent 10m floor tiles forming a 20m floor with top face at y = 0 and seam at x = 0.
	w := physics3d.NewWorld()
	w.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 5, Y: 0.5, Z: 2}}), physics3d.Vec3{X: -5, Y: -0.5}))
	w.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 5, Y: 0.5, Z: 2}}), physics3d.Vec3{X: 5, Y: -0.5}))

	shapes := []struct {
		name  string
		shape physics3d.Shape
	}{
		{"convex_hull", physics3d.ConvexHullShape(makeQueryHull(t, 0.5, 1.0, 0.5))},
		{"cylinder", physics3d.CylinderShape(physics3d.VerticalCylinder(physics3d.Vec3{}, 0.5, 2.0))},
		{"tapered_capsule", physics3d.TaperedCapsuleShape(physics3d.VerticalTaperedCapsule(physics3d.Vec3{}, 0.5, 0.3, 2.0))},
		{"tapered_cylinder", physics3d.TaperedCylinderShape(physics3d.VerticalTaperedCylinder(physics3d.Vec3{}, 0.5, 0.25, 2.0))},
	}

	// Half-height is 1.0 for every shape, so y = 1.0 is flush with y = 0 and y = 1.0001 is 1e-4 above.
	for _, sc := range shapes {
		for _, y := range []float32{1.0, 1.0001} {
			t.Run(sc.name, func(t *testing.T) {
				if h, ok := w.ShapeCast(sc.shape, physics3d.Vec3{X: -9, Y: y}, physics3d.QuatIdentity(), physics3d.Vec3{X: 18}); ok {
					t.Fatalf("%s at y=%v snagged while sliding across 20m floor seam: %+v", sc.name, y, h)
				}
			})
		}
	}
}

func TestShapeCastTouchingAtZeroShortDelta(t *testing.T) {
	// Target box spans x in [0, 2]; cast shapes have X half-extent 0.5, so center x = -0.5 is flush at x = 0.
	targets := []struct {
		name  string
		shape physics3d.Shape
	}{
		{"box", physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1, Y: 1, Z: 1}})},
		{"hull", physics3d.ConvexHullShape(makeQueryHull(t, 1, 1, 1))},
	}
	casts := []struct {
		name  string
		shape physics3d.Shape
	}{
		{"convex_hull", physics3d.ConvexHullShape(makeQueryHull(t, 0.5, 0.5, 0.5))},
		{"cylinder", physics3d.CylinderShape(physics3d.VerticalCylinder(physics3d.Vec3{}, 0.5, 1.0))},
		{"tapered_capsule", physics3d.TaperedCapsuleShape(physics3d.VerticalTaperedCapsule(physics3d.Vec3{}, 0.5, 0.3, 1.4))},
		{"tapered_cylinder", physics3d.TaperedCylinderShape(physics3d.VerticalTaperedCylinder(physics3d.Vec3{}, 0.5, 0.25, 1.0))},
	}

	for _, tg := range targets {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(tg.shape, physics3d.Vec3{X: 1}))
		for _, sc := range casts {
			t.Run(sc.name+"_vs_"+tg.name, func(t *testing.T) {
				// Short inward sweep must detect immediate T == 0 contact.
				h, ok := w.ShapeCast(sc.shape, physics3d.Vec3{X: -0.5}, physics3d.QuatIdentity(), physics3d.Vec3{X: 0.01})
				if !ok {
					t.Fatalf("short touching inward sweep missed")
				}
				if !(h.T <= 1e-3) {
					t.Fatalf("T = %v, want ~0", h.T)
				}
				if !(h.Normal.X <= -0.9) {
					t.Fatalf("Normal = %v, want (-1,0,0)", h.Normal)
				}
				// Short outward sweep separating from the touching surface must NOT hit.
				if hOut, okOut := w.ShapeCast(sc.shape, physics3d.Vec3{X: -0.5}, physics3d.QuatIdentity(), physics3d.Vec3{X: -0.01}); okOut {
					t.Fatalf("short separating sweep unexpectedly hit: %+v", hOut)
				}
			})
		}
	}
}

func TestVoxelShapeCastAndClosestPointOverflowAndLargeMaxDist(t *testing.T) {
	// 1. VoxelCollider.shapeCastHit with huge deltas on an unbounded grid must not overflow or hang.
	unbounded := &testVoxelGrid{
		size:   1,
		blocks: map[[3]int]bool{{3, 0, 0}: true},
	}
	w := physics3d.NewWorld()
	vcUnbounded := w.AddVoxelCollider(physics3d.NewVoxelCollider(unbounded))
	sphere := physics3d.SphereShape(physics3d.Sphere{Radius: 0.4})
	for _, delta := range []physics3d.Vec3{{X: 1e10, Y: 1e10, Z: 1e10}, {X: 1e20, Y: 0, Z: 0}} {
		_, _ = w.ShapeCast(sphere, physics3d.Vec3{}, physics3d.QuatIdentity(), delta)
	}

	// 2. VoxelCollider.ClosestPoint with huge finite maxDist on VoxelBoundsGrid must find nearby block.
	bounded := &boundedVoxelGrid{
		size:   1,
		blocks: map[[3]int]bool{{3, 0, 0}: true},
	}
	vcBounded := physics3d.NewVoxelCollider(bounded)
	for _, md := range []float32{1e10, math.MaxFloat32, float32(math.Inf(1))} {
		hit, ok := vcBounded.ClosestPoint(physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}, md)
		if !ok {
			t.Fatalf("bounded VoxelCollider.ClosestPoint(maxDist=%v) missed block", md)
		}
		if !scNear32(hit.Distance, 2.5, 1e-4) || !scNearVec3(hit.Point, physics3d.Vec3{X: 3, Y: 0.5, Z: 0.5}, 1e-4) {
			t.Fatalf("bounded VoxelCollider.ClosestPoint(maxDist=%v) = %+v, want dist=2.5 pt=(3,0.5,0.5)", md, hit)
		}
	}

	// 3. Unbounded VoxelCollider.ClosestPoint with huge finite maxDist clamps to 64-voxel ring and still finds nearby block.
	for _, md := range []float32{1e10, math.MaxFloat32} {
		hit, ok := vcUnbounded.ClosestPoint(physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}, md)
		if !ok {
			t.Fatalf("unbounded VoxelCollider.ClosestPoint(maxDist=%v) missed nearby block", md)
		}
		if !scNear32(hit.Distance, 2.5, 1e-4) {
			t.Fatalf("unbounded VoxelCollider.ClosestPoint(maxDist=%v) dist=%v, want 2.5", md, hit.Distance)
		}
	}

	// 4. Huge empty bounded grid must terminate quickly via visit guard without hanging.
	hugeEmpty := physics3d.NewVoxelCollider(&sparseEmptyBoundedGrid{
		size: 1,
		minB: physics3d.Vec3{X: -100000, Y: -100000, Z: -100000},
		maxB: physics3d.Vec3{X: 100000, Y: 100000, Z: 100000},
	})
	if hit, ok := hugeEmpty.ClosestPoint(physics3d.Vec3{}, math.MaxFloat32); ok {
		t.Fatalf("empty bounded grid unexpectedly hit: %+v", hit)
	}
}

func TestWorldTestMotionReviewRegressions(t *testing.T) {
	sphere := physics3d.SphereShape(physics3d.Sphere{Radius: 0.5})

	// 1. Embedded in Wall A (x in [-2, 0]), sweeping +X into Wall B (x in [4, 6]).
	t.Run("embedded_wall_a_sweep_into_wall_b", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1, Y: 3, Z: 3}}), physics3d.Vec3{X: -1}))
		wallB := w.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1, Y: 3, Z: 3}}), physics3d.Vec3{X: 5}))

		// Start at x = 0.3 (0.2m embedded into Wall A), sweep +5 along +X.
		// After recovering to x = 0.5, distance to Wall B (x = 4, sphere radius 0.5 => center x = 3.5) is 3.0m => UnsafeFraction = 0.6.
		res := w.TestMotion(sphere, physics3d.Vec3{X: 0.3}, physics3d.QuatIdentity(), physics3d.Vec3{X: 5}, physics3d.TestMotionOptions{
			Recovery: true,
			Margin:   1e-3,
		})
		if !res.Recovered || !(res.Recovery.X >= 0.19) {
			t.Fatalf("expected recovery out of Wall A, got %+v", res)
		}
		if !res.Hit || res.Body != wallB {
			t.Fatalf("expected hit on Wall B, got %+v", res)
		}
		if !scNear32(res.UnsafeFraction, 0.6, 5e-3) {
			t.Fatalf("UnsafeFraction = %v, want ~0.6", res.UnsafeFraction)
		}
		if !(res.SafeFraction <= res.UnsafeFraction) || !(res.SafeFraction >= 0.55) {
			t.Fatalf("SafeFraction = %v, UnsafeFraction = %v", res.SafeFraction, res.UnsafeFraction)
		}
	})

	// 2. Pure depenetration with delta == 0.
	t.Run("pure_depenetration_zero_delta", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1, Y: 2, Z: 2}}), physics3d.Vec3{X: -1}))
		res := w.TestMotion(sphere, physics3d.Vec3{X: 0.35}, physics3d.QuatIdentity(), physics3d.Vec3{}, physics3d.TestMotionOptions{
			Recovery: true,
		})
		if res.Hit || !res.Recovered || !(res.Recovery.X >= 0.14) || res.SafeFraction != 1 {
			t.Fatalf("pure depenetration = %+v, want Hit=false Recovered=true Recovery.X>=0.15", res)
		}
	})

	// 3. Tiny initial overlap Depth = 5e-7 must be resolved by Recovery (not rejected by post-recovery overlap check).
	t.Run("tiny_overlap_5e-7_recovery", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1, Y: 2, Z: 2}}), physics3d.Vec3{X: -1}))
		// Wall face is at x = 0; sphere radius = 0.5 => center x = 0.5 - 5e-7 embeds by 5e-7.
		from := physics3d.Vec3{X: 0.5 - 5e-7}
		res := w.TestMotion(sphere, from, physics3d.QuatIdentity(), physics3d.Vec3{X: 2}, physics3d.TestMotionOptions{
			Recovery: true,
		})
		if res.Hit || !res.Recovered || res.SafeFraction != 1 {
			t.Fatalf("tiny 5e-7 overlap recovery = %+v, want Hit=false Recovered=true SafeFraction=1", res)
		}
	})

	// 4. Compound cast shape with a Trigger child: IgnoreTriggers must be consistent across Body, TriMesh, Heightfield, Voxel in both TestMotion and ShapeCastWith.
	t.Run("compound_cast_trigger_child_consistency", func(t *testing.T) {
		// Child 0 (Trigger) sits at +X=2 (reaches target at x=4 when cast starts at x=0, delta=(2,0,0)).
		// Child 1 (solid) sits at -X=2 (never reaches target at x=4).
		castComp := physics3d.CompoundShape(
			physics3d.CompoundChild{Shape: physics3d.SphereShape(physics3d.Sphere{Radius: 0.5}), Offset: physics3d.Vec3{X: 2}, Trigger: true},
			physics3d.CompoundChild{Shape: physics3d.SphereShape(physics3d.Sphere{Radius: 0.5}), Offset: physics3d.Vec3{X: -2}},
		)

		type targetCase struct {
			name  string
			build func() *physics3d.World
			from  physics3d.Vec3
			delta physics3d.Vec3
		}
		cases := []targetCase{
			{
				name: "body",
				build: func() *physics3d.World {
					w := physics3d.NewWorld()
					w.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 2, Z: 2}}), physics3d.Vec3{X: 4}))
					return w
				},
				from:  physics3d.Vec3{},
				delta: physics3d.Vec3{X: 2.5},
			},
			{
				name: "trimesh",
				build: func() *physics3d.World {
					w := physics3d.NewWorld()
					w.AddTriMesh(physics3d.NewTriMeshCollider(
						[]physics3d.Vec3{{X: 4, Y: -2, Z: -2}, {X: 4, Y: 2, Z: -2}, {X: 4, Y: 2, Z: 2}, {X: 4, Y: -2, Z: 2}},
						[]uint32{0, 1, 2, 0, 2, 3},
					))
					return w
				},
				from:  physics3d.Vec3{},
				delta: physics3d.Vec3{X: 2.5},
			},
			{
				name: "heightfield",
				build: func() *physics3d.World {
					w := physics3d.NewWorld()
					heights := []float32{0, 0, 0, 0, 0, 0, 0, 0, 0}
					w.AddHeightfield(physics3d.NewHeightfieldCollider(3, 3, 2, physics3d.Vec3{X: 2, Y: 0, Z: -2}, heights))
					return w
				},
				from:  physics3d.Vec3{X: 2, Y: 1.2},
				delta: physics3d.Vec3{Y: -1.5},
			},
			{
				name: "voxel",
				build: func() *physics3d.World {
					w := physics3d.NewWorld()
					w.AddVoxelCollider(physics3d.NewVoxelCollider(&boundedVoxelGrid{
						size:   1,
						blocks: map[[3]int]bool{{4, 0, 0}: true},
					}))
					return w
				},
				from:  physics3d.Vec3{Y: 0.5, Z: 0.5},
				delta: physics3d.Vec3{X: 2.5},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				w := tc.build()
				// IgnoreTriggers: true skips the cast trigger child in BOTH ShapeCastWith and TestMotion.
				if h, ok := w.ShapeCastWith(castComp, tc.from, physics3d.QuatIdentity(), tc.delta, physics3d.ShapeCastOptions{IgnoreTriggers: true}); ok {
					t.Fatalf("ShapeCastWith(IgnoreTriggers=true) unexpectedly hit via cast trigger child: %+v", h)
				}
				if res := w.TestMotion(castComp, tc.from, physics3d.QuatIdentity(), tc.delta, physics3d.TestMotionOptions{IgnoreTriggers: true, Recovery: true}); res.Hit || res.Recovered {
					t.Fatalf("TestMotion(IgnoreTriggers=true) unexpectedly hit/recovered via cast trigger child: %+v", res)
				}
				// IgnoreTriggers: false includes the cast trigger child in BOTH ShapeCastWith and TestMotion.
				if _, ok := w.ShapeCastWith(castComp, tc.from, physics3d.QuatIdentity(), tc.delta, physics3d.ShapeCastOptions{IgnoreTriggers: false}); !ok {
					t.Fatalf("ShapeCastWith(IgnoreTriggers=false) missed with cast trigger child")
				}
				if res := w.TestMotion(castComp, tc.from, physics3d.QuatIdentity(), tc.delta, physics3d.TestMotionOptions{IgnoreTriggers: false}); !res.Hit {
					t.Fatalf("TestMotion(IgnoreTriggers=false) missed with cast trigger child: %+v", res)
				}
			})
		}
	})
}

func TestLongNearAxisAlignedRayAndShapeCast(t *testing.T) {
	// Direction (5, 1e9, 0) has normalized X component ~5e-9 (below the old 1e-8 slab cutoff).
	w := physics3d.NewWorld()
	target := w.AddBody(physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1, Y: 100, Z: 1}}),
		physics3d.Vec3{X: 2.5, Y: 5e8, Z: 0},
	))

	from := physics3d.Vec3{}
	to := physics3d.Vec3{X: 5, Y: 1e9, Z: 0}
	rh, ok := w.RaycastFirstWith(from, to, physics3d.RaycastOptions{})
	if !ok || rh.Body != target {
		t.Fatalf("long near-axis RaycastFirstWith = (%+v, %v), want hit on target", rh, ok)
	}
	if !scNear32(rh.T, 0.5, 1e-3) {
		t.Fatalf("long near-axis RaycastFirstWith T = %v, want ~0.5", rh.T)
	}

	sh, ok := w.ShapeCast(physics3d.SphereShape(physics3d.Sphere{Radius: 0.5}), from, physics3d.QuatIdentity(), to)
	if !ok || sh.Body != target {
		t.Fatalf("long near-axis ShapeCast = (%+v, %v), want hit on target", sh, ok)
	}
	if !scNear32(sh.T, 0.5, 1e-3) {
		t.Fatalf("long near-axis ShapeCast T = %v, want ~0.5", sh.T)
	}
}

func TestRaycastFirstWithExactSurfaceBoundary(t *testing.T) {
	// Place each shape centered at origin with surface passing through x = -1, y = 0, z = 0.
	cases := []struct {
		name  string
		shape physics3d.Shape
	}{
		{"box", physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1, Y: 1, Z: 1}})},
		{"sphere", physics3d.SphereShape(physics3d.Sphere{Radius: 1})},
		{"capsule", physics3d.CapsuleShape(physics3d.VerticalCapsule(physics3d.Vec3{}, 1, 3))},
		{"cylinder", physics3d.CylinderShape(physics3d.VerticalCylinder(physics3d.Vec3{}, 1, 2))},
		{"convex_hull", physics3d.ConvexHullShape(makeQueryHull(t, 1, 1, 1))},
		{"tapered_capsule", physics3d.TaperedCapsuleShape(physics3d.VerticalTaperedCapsule(physics3d.Vec3{}, 1, 1, 3))},
		{"tapered_cylinder", physics3d.TaperedCylinderShape(physics3d.VerticalTaperedCylinder(physics3d.Vec3{}, 1, 1, 2))},
	}

	start := physics3d.Vec3{X: -1}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := physics3d.NewWorld()
			w.AddBody(physics3d.NewStaticBody(tc.shape, physics3d.Vec3{}))

			// HitFromInside: false must NOT produce a T == 0 self-hit when starting on the exact surface,
			// whether moving inward or outward.
			if h, ok := w.RaycastFirstWith(start, physics3d.Vec3{X: 3}, physics3d.RaycastOptions{HitFromInside: false}); ok {
				t.Fatalf("inward surface ray hit with HitFromInside=false: %+v", h)
			}
			if h, ok := w.RaycastFirstWith(start, physics3d.Vec3{X: -5}, physics3d.RaycastOptions{HitFromInside: false}); ok {
				t.Fatalf("outward surface ray hit with HitFromInside=false: %+v", h)
			}
			// HitFromInside: true reports T == 0 when moving inward from the surface.
			if h, ok := w.RaycastFirstWith(start, physics3d.Vec3{X: 3}, physics3d.RaycastOptions{HitFromInside: true}); !ok || h.T != 0 {
				t.Fatalf("inward surface ray with HitFromInside=true = (%+v, %v), want T=0", h, ok)
			}
		})
	}
}

func TestClosestPointDegenerateMeshExactMaxDistAndShapeEdges(t *testing.T) {
	// 1. Degenerate (zero-area, collinear, coincident) triangles in TriMeshCollider.ClosestPoint must not produce NaN.
	tmDeg := physics3d.NewTriMeshCollider(
		[]physics3d.Vec3{
			{X: 1, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, // coincident point
			{X: 2, Y: 0, Z: 0}, {X: 3, Y: 0, Z: 0}, {X: 4, Y: 0, Z: 0}, // collinear segment
			{X: 0, Y: 5, Z: 0}, {X: 1, Y: 5, Z: 0}, {X: 0, Y: 5, Z: 1}, // valid triangle
		},
		[]uint32{0, 1, 2, 3, 4, 5, 6, 7, 8},
	)
	hit, ok := tmDeg.ClosestPoint(physics3d.Vec3{X: 0, Y: 4, Z: 0}, 10)
	if !ok || math.IsNaN(float64(hit.Distance)) || math.IsNaN(float64(hit.Point.X)) || math.IsNaN(float64(hit.Normal.Y)) {
		t.Fatalf("degenerate TriMesh ClosestPoint = (%+v, %v)", hit, ok)
	}
	if !scNear32(hit.Distance, 1.0, 1e-4) {
		t.Fatalf("degenerate TriMesh ClosestPoint dist = %v, want 1.0", hit.Distance)
	}

	// 2. Exact maxDist hits on TriMesh, Heightfield, and Voxel (no 1-ULP drop).
	tmExact := physics3d.NewTriMeshCollider(
		[]physics3d.Vec3{{X: -2, Y: 0, Z: -2}, {X: 2, Y: 0, Z: -2}, {X: 2, Y: 0, Z: 2}},
		[]uint32{0, 1, 2},
	)
	if h, ok := tmExact.ClosestPoint(physics3d.Vec3{X: 0.3, Y: 1.7, Z: -0.3}, 1.7); !ok || !scNear32(h.Distance, 1.7, 1e-5) {
		t.Fatalf("TriMesh exact maxDist=1.7 failed: (%+v, %v)", h, ok)
	}
	hfExact := physics3d.NewHeightfieldCollider(2, 2, 2, physics3d.Vec3{}, []float32{0, 0, 0, 0})
	if h, ok := hfExact.ClosestPoint(physics3d.Vec3{X: 1, Y: 1.7, Z: 1}, 1.7); !ok || !scNear32(h.Distance, 1.7, 1e-5) {
		t.Fatalf("Heightfield exact maxDist=1.7 failed: (%+v, %v)", h, ok)
	}
	vcExact := physics3d.NewVoxelCollider(&boundedVoxelGrid{
		size:   1,
		blocks: map[[3]int]bool{{0, 0, 0}: true},
	})
	if h, ok := vcExact.ClosestPoint(physics3d.Vec3{X: 0.5, Y: 2.7, Z: 0.5}, 1.7); !ok || !scNear32(h.Distance, 1.7, 1e-5) {
		t.Fatalf("Voxel exact maxDist=1.7 failed: (%+v, %v)", h, ok)
	}

	// 3. Cylinder cap boundary normal: point slightly outside top/bottom flat cap must yield +/-Y normal.
	wCyl := physics3d.NewWorld()
	wCyl.AddBody(physics3d.NewStaticBody(physics3d.CylinderShape(physics3d.VerticalCylinder(physics3d.Vec3{}, 1.0, 2.0)), physics3d.Vec3{}))
	// Top cap is at y = 1.0, bottom cap at y = -1.0.
	hTop, ok := wCyl.ClosestPoint(physics3d.Vec3{X: 0.3, Y: float32(math.Nextafter32(1.0, 2.0)), Z: 0}, 5)
	if !ok || !scNearVec3(hTop.Normal, physics3d.Vec3{Y: 1}, 1e-3) {
		t.Fatalf("cylinder top cap boundary normal = (%+v, %v), want (0,1,0)", hTop, ok)
	}
	hBot, ok := wCyl.ClosestPoint(physics3d.Vec3{X: 0.3, Y: float32(math.Nextafter32(-1.0, -2.0)), Z: 0}, 5)
	if !ok || !scNearVec3(hBot.Normal, physics3d.Vec3{Y: -1}, 1e-3) {
		t.Fatalf("cylinder bottom cap boundary normal = (%+v, %v), want (0,-1,0)", hBot, ok)
	}

	// 4. Thin exterior shell (5e-7 outside surface): Distance must match |p - Point| for ConvexHull, TaperedCapsule, TaperedCylinder.
	thinShapes := []struct {
		name  string
		shape physics3d.Shape
		query physics3d.Vec3
	}{
		{"convex_hull", physics3d.ConvexHullShape(makeQueryHull(t, 1, 1, 1)), physics3d.Vec3{X: 1 + 5e-7}},
		{"tapered_capsule", physics3d.TaperedCapsuleShape(physics3d.VerticalTaperedCapsule(physics3d.Vec3{}, 1, 0.5, 3)), physics3d.Vec3{Y: 1.5 + 5e-7}},
		{"tapered_cylinder", physics3d.TaperedCylinderShape(physics3d.VerticalTaperedCylinder(physics3d.Vec3{}, 1, 0.5, 2)), physics3d.Vec3{Y: 1 + 5e-7}},
	}
	for _, ts := range thinShapes {
		t.Run("thin_shell_"+ts.name, func(t *testing.T) {
			w := physics3d.NewWorld()
			w.AddBody(physics3d.NewStaticBody(ts.shape, physics3d.Vec3{}))
			h, ok := w.ClosestPoint(ts.query, 5)
			if !ok {
				t.Fatalf("thin shell ClosestPoint missed")
			}
			if h.Inside {
				t.Fatalf("exterior point at 5e-7 reported Inside=true: %+v", h)
			}
			actualDist := ts.query.Sub(h.Point).Len()
			if !scNear32(h.Distance, actualDist, 1e-5) || !scNear32(h.Distance, 5e-7, 2e-7) {
				t.Fatalf("thin shell dist=%v |p-Point|=%v, want ~5e-7", h.Distance, actualDist)
			}
		})
	}
}

func TestWorldSyncBroadphaseAfterDirectPosMutation(t *testing.T) {
	w := physics3d.NewWorld()
	b := w.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}), physics3d.Vec3{X: 5}))
	sphere := physics3d.SphereShape(physics3d.Sphere{Radius: 0.3})

	// Directly mutate b.Pos and call SyncBroadphase (without calling Step).
	b.Pos = physics3d.Vec3{X: 20}
	w.SyncBroadphase()

	// Old location around x = 5 must miss across all 4 query APIs.
	if h, ok := w.RaycastFirstWith(physics3d.Vec3{X: 0}, physics3d.Vec3{X: 10}, physics3d.RaycastOptions{}); ok {
		t.Fatalf("RaycastFirstWith still hit old position: %+v", h)
	}
	if h, ok := w.ShapeCast(sphere, physics3d.Vec3{X: 0}, physics3d.QuatIdentity(), physics3d.Vec3{X: 10}); ok {
		t.Fatalf("ShapeCast still hit old position: %+v", h)
	}
	if res := w.TestMotion(sphere, physics3d.Vec3{X: 0}, physics3d.QuatIdentity(), physics3d.Vec3{X: 10}, physics3d.TestMotionOptions{}); res.Hit {
		t.Fatalf("TestMotion still hit old position: %+v", res)
	}
	if h, ok := w.ClosestPoint(physics3d.Vec3{X: 5}, 2); ok {
		t.Fatalf("ClosestPoint still hit old position: %+v", h)
	}

	// New location around x = 20 must hit across all 4 query APIs.
	if h, ok := w.RaycastFirstWith(physics3d.Vec3{X: 15}, physics3d.Vec3{X: 25}, physics3d.RaycastOptions{}); !ok || h.Body != b {
		t.Fatalf("RaycastFirstWith missed new position: (%+v, %v)", h, ok)
	}
	if h, ok := w.ShapeCast(sphere, physics3d.Vec3{X: 15}, physics3d.QuatIdentity(), physics3d.Vec3{X: 10}); !ok || h.Body != b {
		t.Fatalf("ShapeCast missed new position: (%+v, %v)", h, ok)
	}
	if res := w.TestMotion(sphere, physics3d.Vec3{X: 15}, physics3d.QuatIdentity(), physics3d.Vec3{X: 10}, physics3d.TestMotionOptions{}); !res.Hit || res.Body != b {
		t.Fatalf("TestMotion missed new position: %+v", res)
	}
	if h, ok := w.ClosestPoint(physics3d.Vec3{X: 19}, 2); !ok || h.Body != b || !scNear32(h.Distance, 0.5, 1e-4) {
		t.Fatalf("ClosestPoint missed new position: (%+v, %v)", h, ok)
	}
}
