package physics3d_test

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

// makeBoxTriMesh builds a closed 12-triangle unit-box-like mesh with half-extents (hx, hy, hz).
func makeBoxTriMesh(t *testing.T, hx, hy, hz float32) physics3d.TriMesh {
	t.Helper()
	verts := []physics3d.Vec3{
		{X: -hx, Y: -hy, Z: -hz}, // 0
		{X: hx, Y: -hy, Z: -hz},  // 1
		{X: hx, Y: hy, Z: -hz},   // 2
		{X: -hx, Y: hy, Z: -hz},  // 3
		{X: -hx, Y: -hy, Z: hz},  // 4
		{X: hx, Y: -hy, Z: hz},   // 5
		{X: hx, Y: hy, Z: hz},    // 6
		{X: -hx, Y: hy, Z: hz},   // 7
	}
	indices := []uint32{
		// +Z front
		4, 5, 6, 4, 6, 7,
		// -Z back
		1, 0, 3, 1, 3, 2,
		// +X right
		5, 1, 2, 5, 2, 6,
		// -X left
		0, 4, 7, 0, 7, 3,
		// +Y top
		7, 6, 2, 7, 2, 3,
		// -Y bottom
		0, 1, 5, 0, 5, 4,
	}
	tm, err := physics3d.NewTriMesh(verts, indices)
	if err != nil {
		t.Fatalf("NewTriMesh(box) failed: %v", err)
	}
	return tm
}

// makeConcaveBowlTriMesh builds a closed thick-walled concave bowl centered at
// XZ=(0,0) with its flat outer bottom at Y=0, inner floor at Y=wallThick,
// inner radius innerR, outer radius outerR, and rim height height.
func makeConcaveBowlTriMesh(t *testing.T, segments int, innerR, outerR, wallThick, height float32) physics3d.TriMesh {
	t.Helper()
	// Rings:
	// 0: center outer bottom (0, 0, 0)
	// 1: center inner bottom (0, wallThick, 0)
	// For each segment i in [0, segments):
	//   outerBot(i) = (outerR*cos, 0, outerR*sin)
	//   outerTop(i) = (outerR*cos, height, outerR*sin)
	//   innerTop(i) = (innerR*cos, height, innerR*sin)
	//   innerBot(i) = (innerR*cos, wallThick, innerR*sin)
	verts := make([]physics3d.Vec3, 0, 2+4*segments)
	verts = append(verts,
		physics3d.Vec3{Y: 0},         // 0: outer bottom center
		physics3d.Vec3{Y: wallThick}, // 1: inner bottom center
	)
	for i := range segments {
		ang := 2 * math.Pi * float64(i) / float64(segments)
		c := float32(math.Cos(ang))
		s := float32(math.Sin(ang))
		verts = append(verts,
			physics3d.Vec3{X: outerR * c, Y: 0, Z: outerR * s},
			physics3d.Vec3{X: outerR * c, Y: height, Z: outerR * s},
			physics3d.Vec3{X: innerR * c, Y: height, Z: innerR * s},
			physics3d.Vec3{X: innerR * c, Y: wallThick, Z: innerR * s},
		)
	}
	outerBot := func(i int) uint32 { return uint32(2 + 4*(i%segments)) }
	outerTop := func(i int) uint32 { return uint32(2 + 4*(i%segments) + 1) }
	innerTop := func(i int) uint32 { return uint32(2 + 4*(i%segments) + 2) }
	innerBot := func(i int) uint32 { return uint32(2 + 4*(i%segments) + 3) }

	var indices []uint32
	addQuad := func(a, b, c, d uint32) {
		indices = append(indices, a, b, c, a, c, d)
	}
	for i := range segments {
		j := (i + 1) % segments
		// Outer bottom face (outward normal -Y)
		indices = append(indices, 0, outerBot(i), outerBot(j))
		// Outer wall (outward normal radial +)
		addQuad(outerBot(i), outerTop(i), outerTop(j), outerBot(j))
		// Top rim (outward normal +Y)
		addQuad(outerTop(i), innerTop(i), innerTop(j), outerTop(j))
		// Inner wall (outward normal radial -)
		addQuad(innerTop(i), innerBot(i), innerBot(j), innerTop(j))
		// Inner floor (outward normal +Y)
		indices = append(indices, 1, innerBot(j), innerBot(i))
	}

	tm, err := physics3d.NewTriMesh(verts, indices)
	if err != nil {
		t.Fatalf("NewTriMesh(bowl) failed: %v", err)
	}
	return tm
}

func TestTriMeshKinematicPushesDynamicConvexBodies(t *testing.T) {
	t.Run("linear translation pushes sphere, box, capsule, cylinder, hull", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{} // zero gravity to isolate kinematic push

		// Kinematic wall/paddle mesh moving along +X.
		paddleMesh := makeBoxTriMesh(t, 0.25, 2.0, 6.0)
		kin := w.AddBody(physics3d.Body{
			Shape:     physics3d.TriMeshShape(paddleMesh),
			Pos:       physics3d.Vec3{X: -2.0},
			Kinematic: true,
			Friction:  0.4,
		})

		hull, err := physics3d.NewConvexHull([]physics3d.Vec3{
			{X: -0.3, Y: -0.3, Z: -0.3}, {X: 0.3, Y: -0.3, Z: -0.3},
			{X: 0.3, Y: 0.3, Z: -0.3}, {X: -0.3, Y: 0.3, Z: -0.3},
			{X: -0.3, Y: -0.3, Z: 0.3}, {X: 0.3, Y: -0.3, Z: 0.3},
			{X: 0.3, Y: 0.3, Z: 0.3}, {X: -0.3, Y: 0.3, Z: 0.3},
		}, 16)
		if err != nil {
			t.Fatalf("NewConvexHull failed: %v", err)
		}

		targets := []struct {
			name string
			body *physics3d.Body
		}{
			{"sphere", w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.35}), physics3d.Vec3{X: 0, Z: -4}, 1))},
			{"box", w.AddBody(physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.35, Y: 0.35, Z: 0.35}}), physics3d.Vec3{X: 0, Z: -2}, 1))},
			{"capsule", w.AddBody(physics3d.NewDynamicBody(physics3d.CapsuleShape(physics3d.VerticalCapsule(physics3d.Vec3{}, 0.25, 1.0)), physics3d.Vec3{X: 0, Z: 0}, 1))},
			{"cylinder", w.AddBody(physics3d.NewDynamicBody(physics3d.CylinderShape(physics3d.VerticalCylinder(physics3d.Vec3{}, 0.3, 0.8)), physics3d.Vec3{X: 0, Z: 2}, 1))},
			{"hull", w.AddBody(physics3d.NewDynamicBody(physics3d.ConvexHullShape(hull), physics3d.Vec3{X: 0, Z: 4}, 1))},
		}

		dt := time.Second / 60
		dtSec := float32(dt.Seconds())
		speed := float32(4.0)
		for range 90 {
			kin.Vel = physics3d.Vec3{X: speed}
			kin.Pos = kin.Pos.Add(kin.Vel.Scale(dtSec))
			w.Step(dt)
		}

		// After 1.5s at 4 u/s, paddle front face is at -2 + 6 + 0.25 = 4.25.
		for _, tc := range targets {
			if !(tc.body.Pos.X >= 4.2) {
				t.Errorf("%s not pushed past paddle: Pos.X=%v (want >= 4.2), Vel=%+v", tc.name, tc.body.Pos.X, tc.body.Vel)
			}
			if !(tc.body.Vel.X > 0) {
				t.Errorf("%s did not gain +X velocity from kinematic trimesh: Vel=%+v", tc.name, tc.body.Vel)
			}
		}
	})

	t.Run("rotating kinematic trimesh sweeps dynamic sphere with angular surface velocity", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{}

		// Arm extending from X=0 to X=3 (centered at X=1.5 in local mesh space).
		armMesh := makeBoxTriMesh(t, 1.5, 0.3, 0.2).Translated(physics3d.Vec3{X: 1.5})
		arm := w.AddBody(physics3d.Body{
			Shape:     physics3d.TriMeshShape(armMesh),
			Pos:       physics3d.Vec3{},
			Rot:       physics3d.QuatIdentity(),
			Kinematic: true,
			Friction:  0.3,
		})

		ball := w.AddBody(physics3d.NewDynamicBody(
			physics3d.SphereShape(physics3d.Sphere{Radius: 0.3}),
			physics3d.Vec3{X: 2.0, Y: 0, Z: -0.7},
			1,
		))

		dt := time.Second / 60
		dtSec := float32(dt.Seconds())
		angVel := physics3d.Vec3{Y: 2.5} // sweeps +X arm toward -Z
		for range 40 {
			arm.AngVel = angVel
			arm.Rot = physics3d.IntegrateQuat(arm.Rot, angVel, dtSec)
			w.Step(dt)
		}

		if !(ball.Pos.Z < -0.8) || !(ball.Vel.Z < -0.5) {
			t.Fatalf("rotating kinematic trimesh did not sweep ball toward -Z: Pos=%+v Vel=%+v", ball.Pos, ball.Vel)
		}
	})
}

func TestTriMeshDynamicConcaveBowlHoldsSphereDeterministically(t *testing.T) {
	runSim := func(useStaticTriMeshFloor bool) (bowlPos physics3d.Vec3, bowlRot physics3d.Quat, spherePos physics3d.Vec3, sphereVel physics3d.Vec3, checksum uint64) {
		w := physics3d.NewWorld()
		if useStaticTriMeshFloor {
			floorVerts := []physics3d.Vec3{
				{X: -10, Y: 0, Z: -10},
				{X: -10, Y: 0, Z: 10},
				{X: 10, Y: 0, Z: 10},
				{X: 10, Y: 0, Z: -10},
			}
			floorIdx := []uint32{0, 1, 2, 0, 2, 3}
			tm := physics3d.NewTriMeshCollider(floorVerts, floorIdx)
			tm.Friction = 0.8
			w.AddTriMesh(tm)
		} else {
			floor := physics3d.NewStaticBody(
				physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 10, Y: 0.5, Z: 10}}),
				physics3d.Vec3{Y: -0.5},
			)
			floor.Friction = 0.8
			w.AddBody(floor)
		}

		bowlMesh := makeConcaveBowlTriMesh(t, 12, 0.8, 1.0, 0.15, 0.7)
		bowlDef := physics3d.NewDynamicBody(
			physics3d.TriMeshShape(bowlMesh),
			physics3d.Vec3{Y: 0.05},
			5.0,
		)
		bowlDef.Friction = 0.8
		bowlDef.LinearDamping = 0.2
		bowlDef.AngularDamping = 0.3
		bowl := w.AddBody(bowlDef)

		// Drop sphere slightly off-center inside the concave cavity so it rolls
		// against the inner wall and settles inside the bowl.
		sphereDef := physics3d.NewDynamicBody(
			physics3d.SphereShape(physics3d.Sphere{Radius: 0.2}),
			physics3d.Vec3{X: 0.25, Y: 0.55, Z: 0.1},
			0.5,
		)
		sphereDef.Friction = 0.5
		sphereDef.LinearDamping = 0.1
		sphere := w.AddBody(sphereDef)

		dt := time.Second / 60
		for range 180 {
			w.Step(dt)
		}
		return bowl.Pos, bowl.Rot, sphere.Pos, sphere.Vel, w.Checksum()
	}

	for _, tc := range []struct {
		name               string
		useStaticMeshFloor bool
	}{
		{"box_floor", false},
		{"static_trimesh_floor", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bPos1, bRot1, sPos1, sVel1, sum1 := runSim(tc.useStaticMeshFloor)
			bPos2, bRot2, sPos2, sVel2, sum2 := runSim(tc.useStaticMeshFloor)

			// Determinism: bit-identical across repeated runs.
			if bPos1 != bPos2 || bRot1 != bRot2 || sPos1 != sPos2 || sVel1 != sVel2 || sum1 != sum2 {
				t.Fatalf("non-deterministic simulation:\nrun1: bowl=(%v,%v) sphere=(%v,%v) sum=%x\nrun2: bowl=(%v,%v) sphere=(%v,%v) sum=%x",
					bPos1, bRot1, sPos1, sVel1, sum1, bPos2, bRot2, sPos2, sVel2, sum2)
			}

			// Bowl rests stably on the Y=0 plane.
			if !(bPos1.Y >= -0.05) || !(bPos1.Y <= 0.12) {
				t.Fatalf("bowl did not rest stably on plane: Pos=%+v Rot=%+v", bPos1, bRot1)
			}

			// Sphere is cradled inside the concave bowl cavity (inner floor at Y≈0.15,
			// sphere radius 0.2 => center Y≈0.35; rim at Y≈0.7; inner radius 0.8).
			rel := sPos1.Sub(bPos1)
			horizDist := float32(math.Hypot(float64(rel.X), float64(rel.Z)))
			if !(horizDist <= 0.75) {
				t.Fatalf("sphere escaped bowl horizontally: rel=%+v (dist=%v)", rel, horizDist)
			}
			if !(rel.Y >= 0.25) || !(rel.Y <= 0.55) {
				t.Fatalf("sphere not resting on bowl inner floor: rel=%+v (bowl=%+v, sphere=%+v)", rel, bPos1, sPos1)
			}
			if !(sVel1.Len() <= 0.5) {
				t.Fatalf("sphere did not settle inside bowl: Vel=%+v", sVel1)
			}
		})
	}
}

func TestTriMeshVsTriMeshDynamicCollision(t *testing.T) {
	w := physics3d.NewWorld()
	floor := physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 10, Y: 0.5, Z: 10}}),
		physics3d.Vec3{Y: -0.5},
	)
	w.AddBody(floor)

	boxMesh := makeBoxTriMesh(t, 0.5, 0.5, 0.5)
	lower := w.AddBody(physics3d.NewDynamicBody(physics3d.TriMeshShape(boxMesh), physics3d.Vec3{Y: 0.5}, 2.0))
	upper := w.AddBody(physics3d.NewDynamicBody(physics3d.TriMeshShape(boxMesh), physics3d.Vec3{Y: 1.8}, 1.0))

	dt := time.Second / 60
	for range 120 {
		w.Step(dt)
	}

	if !(lower.Pos.Y >= 0.4) || !(lower.Pos.Y <= 0.6) {
		t.Fatalf("lower trimesh box Y = %v, want ~0.5", lower.Pos.Y)
	}
	if !(upper.Pos.Y >= 1.35) || !(upper.Pos.Y <= 1.65) {
		t.Fatalf("upper trimesh box Y = %v, want resting atop lower (~1.5)", upper.Pos.Y)
	}
}

func TestTriMeshMassPropertiesAndExplicitInertia(t *testing.T) {
	// Closed box (2x4x6 -> half-extents 1, 2, 3), mass 12:
	// Volume = 48.
	// Ixx = m*(4^2 + 6^2)/12 = 52, Iyy = m*(2^2 + 6^2)/12 = 40, Izz = m*(2^2 + 4^2)/12 = 20.
	boxMesh := makeBoxTriMesh(t, 1, 2, 3)
	if !(math.Abs(float64(boxMesh.Volume()-48)) <= 1e-3) {
		t.Fatalf("boxMesh.Volume() = %v, want 48", boxMesh.Volume())
	}
	it := boxMesh.InertiaTensor(12)
	if !(math.Abs(float64(it[0].X-52)) <= 1e-2) || !(math.Abs(float64(it[1].Y-40)) <= 1e-2) || !(math.Abs(float64(it[2].Z-20)) <= 1e-2) {
		t.Fatalf("boxMesh.InertiaTensor(12) = %+v, want diag(52, 40, 20)", it)
	}

	// Open single-sided quad shell has Volume()==0 but positive diagonal inertia.
	quadVerts := []physics3d.Vec3{
		{X: -1, Y: 0, Z: -1}, {X: 1, Y: 0, Z: -1},
		{X: 1, Y: 0, Z: 1}, {X: -1, Y: 0, Z: 1},
	}
	quad, err := physics3d.NewTriMesh(quadVerts, []uint32{0, 1, 2, 0, 2, 3})
	if err != nil {
		t.Fatalf("NewTriMesh(quad) failed: %v", err)
	}
	if quad.Volume() != 0 {
		t.Fatalf("open quad Volume() = %v, want 0", quad.Volume())
	}
	qI := quad.InertiaTensor(3)
	if !(qI[0].X > 0) || !(qI[1].Y > 0) || !(qI[2].Z > 0) {
		t.Fatalf("open quad InertiaTensor(3) = %+v, want positive diagonal", qI)
	}

	// Explicit inertia override & invalid inertia handling.
	w := physics3d.NewWorld()
	b := w.AddBody(physics3d.NewDynamicBody(physics3d.TriMeshShape(boxMesh), physics3d.Vec3{}, 2))
	b.SetInertia(physics3d.Vec3{X: 4, Y: 5, Z: 10})
	if !(math.Abs(float64(b.InvInertiaTensor.XX-0.25)) <= 1e-5) ||
		!(math.Abs(float64(b.InvInertiaTensor.YY-0.2)) <= 1e-5) ||
		!(math.Abs(float64(b.InvInertiaTensor.ZZ-0.1)) <= 1e-5) {
		t.Fatalf("SetInertia InvInertiaTensor = %+v, want diag(0.25, 0.2, 0.1)", b.InvInertiaTensor)
	}
	// Invalid/non-positive inertia locks that axis safely without NaN.
	b.SetInertia(physics3d.Vec3{X: 0, Y: -1, Z: float32(math.NaN())})
	if b.InvInertiaTensor != (physics3d.SymMat3{}) {
		t.Fatalf("invalid SetInertia left non-zero tensor: %+v", b.InvInertiaTensor)
	}

	// Zero-mass NewDynamicBody becomes static safely.
	staticB := w.AddBody(physics3d.NewDynamicBody(physics3d.TriMeshShape(boxMesh), physics3d.Vec3{}, 0))
	if !staticB.Static || staticB.InvMass != 0 {
		t.Fatalf("zero-mass trimesh body = Static:%v InvMass:%v, want static", staticB.Static, staticB.InvMass)
	}
}

func TestTriMeshEdgeCasesAndSnapshot(t *testing.T) {
	t.Run("degenerate meshes rejected", func(t *testing.T) {
		if _, err := physics3d.NewTriMesh(nil, nil); !errors.Is(err, physics3d.ErrDegenerateTriMesh) {
			t.Fatalf("empty mesh err = %v, want ErrDegenerateTriMesh", err)
		}
		if _, err := physics3d.NewTriMesh([]physics3d.Vec3{{X: float32(math.NaN())}, {}, {}}, []uint32{0, 1, 2}); !errors.Is(err, physics3d.ErrDegenerateTriMesh) {
			t.Fatalf("NaN vertex err = %v, want ErrDegenerateTriMesh", err)
		}
		if _, err := physics3d.NewTriMesh([]physics3d.Vec3{{}, {X: 1}, {X: 2}}, []uint32{0, 1, 2}); !errors.Is(err, physics3d.ErrDegenerateTriMesh) {
			t.Fatalf("collinear triangle err = %v, want ErrDegenerateTriMesh", err)
		}
		if _, err := physics3d.NewTriMesh([]physics3d.Vec3{{}, {X: 1}, {Y: 1}}, []uint32{0, 1, 5}); !errors.Is(err, physics3d.ErrDegenerateTriMesh) {
			t.Fatalf("out-of-range index err = %v, want ErrDegenerateTriMesh", err)
		}
	})

	t.Run("empty zero TriMesh on body does not panic", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewDynamicBody(physics3d.TriMeshShape(physics3d.TriMesh{}), physics3d.Vec3{Y: 2}, 1))
		w.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 5, Y: 0.5, Z: 5}}), physics3d.Vec3{Y: -0.5}))
		for range 10 {
			w.Step(time.Second / 60)
		}
	})

	t.Run("sleeping and waking", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 10, Y: 0.5, Z: 10}}), physics3d.Vec3{Y: -0.5}))
		boxMesh := makeBoxTriMesh(t, 0.5, 0.5, 0.5)
		dyn := w.AddBody(physics3d.NewDynamicBody(physics3d.TriMeshShape(boxMesh), physics3d.Vec3{Y: 0.5}, 1.0))

		dt := time.Second / 60
		for range 120 {
			w.Step(dt)
		}
		if !dyn.Sleeping {
			t.Fatalf("resting dynamic trimesh did not fall asleep: Vel=%+v AngVel=%+v", dyn.Vel, dyn.AngVel)
		}

		// Kinematic trimesh moves into the sleeping dynamic trimesh and wakes it.
		pusher := w.AddBody(physics3d.Body{
			Shape:     physics3d.TriMeshShape(boxMesh),
			Pos:       physics3d.Vec3{X: -1.5, Y: 0.5},
			Kinematic: true,
		})
		for range 30 {
			pusher.Vel = physics3d.Vec3{X: 3.0}
			pusher.Pos = pusher.Pos.Add(pusher.Vel.Scale(float32(dt.Seconds())))
			w.Step(dt)
		}
		if dyn.Sleeping || !(dyn.Pos.X > 0.1) {
			t.Fatalf("kinematic trimesh did not wake/push sleeping dynamic trimesh: Sleeping=%v Pos=%+v", dyn.Sleeping, dyn.Pos)
		}
	})

	t.Run("raycast, shapecast, and snapshot save/restore", func(t *testing.T) {
		w := physics3d.NewWorld()
		boxMesh := makeBoxTriMesh(t, 0.5, 0.5, 0.5)
		b := w.AddBody(physics3d.NewDynamicBody(physics3d.TriMeshShape(boxMesh), physics3d.Vec3{Y: 2.0}, 1.0))
		w.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 5, Y: 0.5, Z: 5}}), physics3d.Vec3{Y: -0.5}))

		if hits := w.Raycast(physics3d.Vec3{Y: 5}, physics3d.Vec3{Y: -10}); len(hits) == 0 || hits[0].Body != b {
			t.Fatalf("Raycast did not hit ShapeTriMesh body: hits=%+v", hits)
		}
		if hit, ok := w.ShapeCast(physics3d.SphereShape(physics3d.Sphere{Radius: 0.2}), physics3d.Vec3{Y: 5}, physics3d.QuatIdentity(), physics3d.Vec3{Y: -10}); !ok || hit.Body != b {
			t.Fatalf("ShapeCast did not hit ShapeTriMesh body: ok=%v hit=%+v", ok, hit)
		}

		dt := time.Second / 60
		for range 20 {
			w.Step(dt)
		}
		snap := w.Save()
		w2 := physics3d.NewWorld()
		if err := w2.Restore(snap); err != nil {
			t.Fatalf("World.Restore failed: %v", err)
		}
		for range 40 {
			w.Step(dt)
			w2.Step(dt)
		}
		if w.Checksum() != w2.Checksum() {
			t.Fatalf("snapshot checksum mismatch after Restore: %x != %x", w.Checksum(), w2.Checksum())
		}
	})
}

func TestTriMeshReviewRegressions(t *testing.T) {
	t.Run("open 5-sided box falls back to shell inertia with zero volume", func(t *testing.T) {
		verts := []physics3d.Vec3{
			{X: -1, Y: -1, Z: -1}, {X: 1, Y: -1, Z: -1}, {X: 1, Y: 1, Z: -1}, {X: -1, Y: 1, Z: -1},
			{X: -1, Y: -1, Z: 1}, {X: 1, Y: -1, Z: 1}, {X: 1, Y: 1, Z: 1}, {X: -1, Y: 1, Z: 1},
		}
		// 5 faces (10 triangles), missing +Y top face -> open mesh.
		indices := []uint32{
			4, 5, 6, 4, 6, 7, // +Z
			1, 0, 3, 1, 3, 2, // -Z
			5, 1, 2, 5, 2, 6, // +X
			0, 4, 7, 0, 7, 3, // -X
			0, 1, 5, 0, 5, 4, // -Y
		}
		openBox, err := physics3d.NewTriMesh(verts, indices)
		if err != nil {
			t.Fatalf("NewTriMesh(open 5-sided box) failed: %v", err)
		}
		if openBox.Volume() != 0 {
			t.Fatalf("open 5-sided box Volume() = %v, want 0", openBox.Volume())
		}
		it := openBox.InertiaTensor(6)
		if !(it[0].X > 0) || !(it[1].Y > 0) || !(it[2].Z > 0) {
			t.Fatalf("open 5-sided box InertiaTensor(6) = %+v, want positive diagonal", it)
		}
	})

	t.Run("inside-out and non-welded closed boxes match analytical volume and inertia", func(t *testing.T) {
		outward := makeBoxTriMesh(t, 1, 2, 3)
		verts := outward.Vertices()
		origIdx := outward.Indices()

		// Reverse winding on every triangle (inside-out closed box).
		revIdx := make([]uint32, len(origIdx))
		for i := 0; i < len(origIdx); i += 3 {
			revIdx[i] = origIdx[i]
			revIdx[i+1] = origIdx[i+2]
			revIdx[i+2] = origIdx[i+1]
		}
		inward, err := physics3d.NewTriMesh(verts, revIdx)
		if err != nil {
			t.Fatalf("NewTriMesh(inside-out box) failed: %v", err)
		}
		if !(math.Abs(float64(inward.Volume()-outward.Volume())) <= 1e-3) {
			t.Fatalf("inside-out Volume() = %v, want %v", inward.Volume(), outward.Volume())
		}
		itOut := outward.InertiaTensor(12)
		itIn := inward.InertiaTensor(12)
		if !(math.Abs(float64(itIn[0].X-itOut[0].X)) <= 1e-2) ||
			!(math.Abs(float64(itIn[1].Y-itOut[1].Y)) <= 1e-2) ||
			!(math.Abs(float64(itIn[2].Z-itOut[2].Z)) <= 1e-2) {
			t.Fatalf("inside-out InertiaTensor = %+v, want %+v", itIn, itOut)
		}

		// Non-welded flat-shaded cube (separate vertices per triangle).
		flatVerts := make([]physics3d.Vec3, len(origIdx))
		flatIdx := make([]uint32, len(origIdx))
		for i, ix := range origIdx {
			flatVerts[i] = verts[ix]
			flatIdx[i] = uint32(i)
		}
		flatBox, err := physics3d.NewTriMesh(flatVerts, flatIdx)
		if err != nil {
			t.Fatalf("NewTriMesh(non-welded box) failed: %v", err)
		}
		if !(math.Abs(float64(flatBox.Volume()-outward.Volume())) <= 1e-3) {
			t.Fatalf("non-welded box Volume() = %v, want %v", flatBox.Volume(), outward.Volume())
		}
	})

	t.Run("slightly tilted dynamic trimesh lands on static trimesh and flat heightfield", func(t *testing.T) {
		boxMesh := makeBoxTriMesh(t, 0.5, 0.5, 0.5)
		tilt := physics3d.QuatFromAxisAngle(physics3d.Vec3{Z: 1}, 0.08)

		// 1. Static TriMeshCollider floor.
		w1 := physics3d.NewWorld()
		floorVerts := []physics3d.Vec3{
			{X: -10, Y: 0, Z: -10}, {X: -10, Y: 0, Z: 10},
			{X: 10, Y: 0, Z: 10}, {X: 10, Y: 0, Z: -10},
		}
		w1.AddTriMesh(physics3d.NewTriMeshCollider(floorVerts, []uint32{0, 1, 2, 0, 2, 3}))
		b1Def := physics3d.NewDynamicBody(physics3d.TriMeshShape(boxMesh), physics3d.Vec3{Y: 1.2}, 2)
		b1Def.Rot = tilt
		b1 := w1.AddBody(b1Def)
		for range 150 {
			w1.Step(time.Second / 60)
		}
		if !(b1.Pos.Y >= 0.4) || !(b1.Pos.Y <= 0.65) {
			t.Fatalf("tilted trimesh on static trimesh floor Y = %v, want ~0.5", b1.Pos.Y)
		}

		// 2. Flat HeightfieldCollider floor at Y=0.
		w2 := physics3d.NewWorld()
		heights := make([]float32, 9*9)
		hf := physics3d.NewHeightfieldCollider(9, 9, 2.0, physics3d.Vec3{X: -8, Y: 0, Z: -8}, heights)
		w2.AddHeightfield(hf)
		b2Def := physics3d.NewDynamicBody(physics3d.TriMeshShape(boxMesh), physics3d.Vec3{Y: 1.2}, 2)
		b2Def.Rot = tilt
		b2 := w2.AddBody(b2Def)
		for range 150 {
			w2.Step(time.Second / 60)
		}
		if !(b2.Pos.Y >= 0.4) || !(b2.Pos.Y <= 0.65) {
			t.Fatalf("tilted trimesh on flat heightfield Y = %v, want ~0.5", b2.Pos.Y)
		}
	})

	t.Run("World.OverlapShape with ShapeTriMesh against static trimesh and heightfield", func(t *testing.T) {
		boxMesh := makeBoxTriMesh(t, 0.5, 0.5, 0.5)
		w := physics3d.NewWorld()
		floorVerts := []physics3d.Vec3{
			{X: -5, Y: 0, Z: -5}, {X: -5, Y: 0, Z: 5},
			{X: 5, Y: 0, Z: 5}, {X: 5, Y: 0, Z: -5},
		}
		tm := w.AddTriMesh(physics3d.NewTriMeshCollider(floorVerts, []uint32{0, 1, 2, 0, 2, 3}))
		heights := make([]float32, 5*5)
		hf := w.AddHeightfield(physics3d.NewHeightfieldCollider(5, 5, 2.0, physics3d.Vec3{X: 10, Y: 0, Z: -4}, heights))

		hitsTM := w.QueryOverlap(physics3d.TriMeshShape(boxMesh).Transformed(physics3d.Vec3{Y: 0.2}, physics3d.QuatIdentity()))
		foundTM := false
		for _, h := range hitsTM {
			if h.TriMesh == tm {
				foundTM = true
			}
		}
		if !foundTM {
			t.Fatalf("QueryOverlap(ShapeTriMesh) did not hit static TriMeshCollider: %+v", hitsTM)
		}

		hitsHF := w.QueryOverlap(physics3d.TriMeshShape(boxMesh).Transformed(physics3d.Vec3{X: 14, Y: 0.2, Z: 0}, physics3d.QuatIdentity()))
		foundHF := false
		for _, h := range hitsHF {
			if h.Heightfield == hf {
				foundHF = true
			}
		}
		if !foundHF {
			t.Fatalf("QueryOverlap(ShapeTriMesh) did not hit static HeightfieldCollider: %+v", hitsHF)
		}
	})

	t.Run("ContactEvent.NormalImpulse is populated for ShapeTriMesh body-body collision", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 5, Y: 0.5, Z: 5}}),
			physics3d.Vec3{Y: -0.5},
		))
		boxMesh := makeBoxTriMesh(t, 0.5, 0.5, 0.5)
		w.AddBody(physics3d.NewDynamicBody(physics3d.TriMeshShape(boxMesh), physics3d.Vec3{Y: 1.5}, 2.0))

		var maxImpulse float32
		for range 60 {
			w.Step(time.Second / 60)
			for _, ev := range w.ContactEvents() {
				maxImpulse = max(maxImpulse, ev.NormalImpulse)
			}
		}
		if !(maxImpulse > 0) {
			t.Fatalf("expected positive ContactEvent.NormalImpulse for ShapeTriMesh body-body collision, got %v", maxImpulse)
		}
	})

	t.Run("NewTriMesh rejects trailing non-multiple-of-3 indices", func(t *testing.T) {
		verts := []physics3d.Vec3{{}, {X: 1}, {Y: 1}, {Z: 1}}
		if _, err := physics3d.NewTriMesh(verts, []uint32{0, 1, 2, 3}); !errors.Is(err, physics3d.ErrDegenerateTriMesh) {
			t.Fatalf("len(indices)=4 err = %v, want ErrDegenerateTriMesh", err)
		}
		if _, err := physics3d.NewTriMesh(verts, []uint32{0, 1, 2, 0, 1}); !errors.Is(err, physics3d.ErrDegenerateTriMesh) {
			t.Fatalf("len(indices)=5 err = %v, want ErrDegenerateTriMesh", err)
		}
	})
}
