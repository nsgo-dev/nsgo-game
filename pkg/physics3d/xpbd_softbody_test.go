package physics3d_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

func assertAllParticlesFinite(t *testing.T, sw *physics3d.SoftWorld) {
	t.Helper()
	for i, p := range sw.Particles {
		for _, v := range [3]physics3d.Vec3{p.Pos, p.PrevPos, p.Vel} {
			if math.IsNaN(float64(v.X)) || math.IsInf(float64(v.X), 0) ||
				math.IsNaN(float64(v.Y)) || math.IsInf(float64(v.Y), 0) ||
				math.IsNaN(float64(v.Z)) || math.IsInf(float64(v.Z), 0) {
				t.Fatalf("particle %d has non-finite state: %+v", i, p)
			}
		}
	}
}

func assertBodyFinite(t *testing.T, b *physics3d.Body) {
	t.Helper()
	for _, v := range [3]physics3d.Vec3{b.Pos, b.Vel, b.AngVel} {
		if math.IsNaN(float64(v.X)) || math.IsInf(float64(v.X), 0) ||
			math.IsNaN(float64(v.Y)) || math.IsInf(float64(v.Y), 0) ||
			math.IsNaN(float64(v.Z)) || math.IsInf(float64(v.Z), 0) {
			t.Fatalf("body %q has non-finite state: pos=%+v vel=%+v angVel=%+v", b.Tag, b.Pos, b.Vel, b.AngVel)
		}
	}
}

func makeSubdividedOctahedron(center math3d.Vec3, radius float32, subdivisions int) ([]math3d.Vec3, [][3]int) {
	verts := []math3d.Vec3{
		{X: 1, Y: 0, Z: 0},
		{X: -1, Y: 0, Z: 0},
		{X: 0, Y: 1, Z: 0},
		{X: 0, Y: -1, Z: 0},
		{X: 0, Y: 0, Z: 1},
		{X: 0, Y: 0, Z: -1},
	}
	tris := [][3]int{
		{0, 2, 4}, {4, 2, 1}, {1, 2, 5}, {5, 2, 0},
		{4, 3, 0}, {1, 3, 4}, {5, 3, 1}, {0, 3, 5},
	}
	for range subdivisions {
		midCache := make(map[[2]int]int)
		midpoint := func(a, b int) int {
			key := [2]int{min(a, b), max(a, b)}
			if idx, ok := midCache[key]; ok {
				return idx
			}
			m := verts[a].Add(verts[b]).Norm()
			idx := len(verts)
			verts = append(verts, m)
			midCache[key] = idx
			return idx
		}
		next := make([][3]int, 0, len(tris)*4)
		for _, tri := range tris {
			a, b, c := tri[0], tri[1], tri[2]
			ab := midpoint(a, b)
			bc := midpoint(b, c)
			ca := midpoint(c, a)
			next = append(next,
				[3]int{a, ab, ca},
				[3]int{b, bc, ab},
				[3]int{c, ca, bc},
				[3]int{ab, bc, ca},
			)
		}
		tris = next
	}
	for i := range verts {
		verts[i] = center.Add(verts[i].Scale(radius))
	}
	return verts, tris
}

func signedMeshVolume(sw *physics3d.SoftWorld, tris [][3]int) float64 {
	if len(tris) == 0 {
		return 0
	}
	origin := sw.Particles[tris[0][0]].Pos
	var vol6 float64
	for _, t := range tris {
		a := sw.Particles[t[0]].Pos.Sub(origin)
		b := sw.Particles[t[1]].Pos.Sub(origin)
		c := sw.Particles[t[2]].Pos.Sub(origin)
		vol6 += float64(a.Cross(b).Dot(c))
	}
	return vol6 / 6.0
}

func TestSoftWorldTwoWayTrampolineRebound(t *testing.T) {
	const (
		dt       = time.Second / 60
		dropY    = float32(2.8)
		clothY   = float32(1.0)
		sphereR  = float32(0.45)
		simSteps = 180
	)

	world := physics3d.NewWorld()
	sphere := world.AddBody(physics3d.NewDynamicBody(
		physics3d.SphereShape(physics3d.Sphere{Radius: sphereR}),
		physics3d.Vec3{X: 0, Y: dropY, Z: 0},
		1.5,
	))
	sphere.Restitution = 0.25
	sphere.Tag = "trampoline_sphere"

	sw := physics3d.NewSoftWorld()
	sw.World = world
	sw.Damping = 0.02

	grid := sw.AddCloth(physics3d.ClothConfig{
		Origin:            physics3d.Vec3{X: -1.4, Y: clothY, Z: -1.4},
		AxisU:             physics3d.Vec3{X: 1},
		AxisV:             physics3d.Vec3{Z: 1},
		Width:             2.8,
		Height:            2.8,
		Cols:              8,
		Rows:              8,
		TotalMass:         1.2,
		ParticleRadius:    0.05,
		StretchCompliance: 8e-4,
		BendCompliance:    0.05,
		Friction:          0.3,
	})
	// Pin all four perimeter edges to form a trampoline frame.
	for c := 0; c <= grid.Cols; c++ {
		sw.PinParticle(grid.Index(c, 0))
		sw.PinParticle(grid.Index(c, grid.Rows))
	}
	for r := 0; r <= grid.Rows; r++ {
		sw.PinParticle(grid.Index(0, r))
		sw.PinParticle(grid.Index(grid.Cols, r))
	}

	minY := dropY
	maxVelUp := float32(0)
	reboundedY := float32(-1e9)
	hitBottom := false

	for step := range simSteps {
		world.Step(dt)
		sw.Step(dt)
		assertBodyFinite(t, sphere)
		assertAllParticlesFinite(t, sw)

		minY = min(minY, sphere.Pos.Y)
		if sphere.Pos.Y < clothY+sphereR {
			hitBottom = true
		}
		if hitBottom && (math.IsNaN(float64(sphere.Vel.Y)) || sphere.Vel.Y > maxVelUp) {
			maxVelUp = sphere.Vel.Y
		}
		if hitBottom && sphere.Vel.Y > 0 && (math.IsNaN(float64(sphere.Pos.Y)) || sphere.Pos.Y > reboundedY) {
			reboundedY = sphere.Pos.Y
		}
		if !(sphere.Pos.Y <= dropY+0.25) {
			t.Fatalf("step %d: sphere gained energy above drop height: Y=%.3f > %.3f", step, sphere.Pos.Y, dropY)
		}
		if !(sphere.Pos.Y >= -0.5) {
			t.Fatalf("step %d: sphere fell through trampoline: Y=%.3f", step, sphere.Pos.Y)
		}
	}

	if !(minY <= clothY+sphereR-0.02) {
		t.Fatalf("sphere never deflected the trampoline: minY=%.3f", minY)
	}
	if !(maxVelUp >= 0.8) {
		t.Fatalf("sphere did not rebound upward off trampoline: maxVelUp=%.3f, minY=%.3f", maxVelUp, minY)
	}
	if !(reboundedY-minY >= 0.15) {
		t.Fatalf("sphere rebound height too small: minY=%.3f reboundedY=%.3f", minY, reboundedY)
	}
	t.Logf("trampoline rebound: minY=%.3f maxVelUp=%.3f reboundedY=%.3f", minY, maxVelUp, reboundedY)
}

func TestSoftWorldTwoWayAngularFrictionDOFsAndWake(t *testing.T) {
	const dt = time.Second / 60

	t.Run("wakes_and_torques_off_center", func(t *testing.T) {
		world := physics3d.NewWorld()
		world.Gravity = physics3d.Vec3{}
		bar := world.AddBody(physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1.0, Y: 0.15, Z: 0.2}}),
			physics3d.Vec3{X: 0, Y: 0, Z: 0},
			2.0,
		))
		bar.Sleeping = true
		bar.Friction = 0.6

		sw := physics3d.NewSoftWorld()
		sw.World = world
		sw.Gravity = physics3d.Vec3{}
		sw.AddParticle(physics3d.Particle{
			Pos:         physics3d.Vec3{X: 0.75, Y: 0.35, Z: 0},
			Vel:         physics3d.Vec3{Y: -6.0},
			InvMass:     0.5, // mass = 2.0
			Radius:      0.1,
			Friction:    0.6,
			Restitution: 0.4,
		})

		for range 15 {
			world.Step(dt)
			sw.Step(dt)
			assertBodyFinite(t, bar)
			assertAllParticlesFinite(t, sw)
		}
		if bar.Sleeping {
			t.Fatal("sleeping rigid bar was not woken by soft-body impact")
		}
		if !(bar.Vel.Y < -0.1) {
			t.Fatalf("expected downward linear impulse on bar, got Vel=%+v", bar.Vel)
		}
		// Impact at +X downward should induce negative Z angular velocity (r x F = (+X) x (-Y) = -Z).
		if !(bar.AngVel.Z < -0.2) {
			t.Fatalf("expected negative Z torque on bar from +X impact, got AngVel=%+v", bar.AngVel)
		}
	})

	t.Run("honors_lock_rotation_and_allowed_dofs", func(t *testing.T) {
		world := physics3d.NewWorld()
		world.Gravity = physics3d.Vec3{}

		lockedRot := world.AddBody(physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1.0, Y: 0.15, Z: 0.2}}),
			physics3d.Vec3{X: 0, Y: 0, Z: 0},
			2.0,
		))
		lockedRot.LockRotation = true
		lockedRot.RecomputeMassProperties()

		lockedY := world.AddBody(physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1.0, Y: 0.15, Z: 0.2}}),
			physics3d.Vec3{X: 5.0, Y: 0, Z: 0},
			2.0,
		))
		lockedY.AllowedDOFs = physics3d.LockLinearY | physics3d.LockAngularZ

		sw := physics3d.NewSoftWorld()
		sw.World = world
		sw.Gravity = physics3d.Vec3{}
		sw.AddParticle(physics3d.Particle{
			Pos: physics3d.Vec3{X: 0.75, Y: 0.3, Z: 0}, Vel: physics3d.Vec3{Y: -6.0}, InvMass: 0.5, Radius: 0.1,
		})
		sw.AddParticle(physics3d.Particle{
			Pos: physics3d.Vec3{X: 5.75, Y: 0.3, Z: 0}, Vel: physics3d.Vec3{X: 2.0, Y: -6.0}, InvMass: 0.5, Radius: 0.1, Friction: 0.8,
		})

		for range 15 {
			world.Step(dt)
			sw.Step(dt)
		}
		if lockedRot.AngVel != (physics3d.Vec3{}) {
			t.Fatalf("LockRotation body acquired angular velocity: %+v", lockedRot.AngVel)
		}
		if !(lockedRot.Vel.Y < -0.1) {
			t.Fatalf("LockRotation body should still translate linearly: Vel=%+v", lockedRot.Vel)
		}
		if !(math.Abs(float64(lockedY.Vel.Y)) <= 1e-6) {
			t.Fatalf("LockLinearY body moved vertically: Vel=%+v", lockedY.Vel)
		}
		if !(math.Abs(float64(lockedY.AngVel.Z)) <= 1e-6) {
			t.Fatalf("LockAngularZ body rotated around Z: AngVel=%+v", lockedY.AngVel)
		}
	})

	t.Run("light_body_on_stiff_cloth_no_explosion", func(t *testing.T) {
		world := physics3d.NewWorld()
		light := world.AddBody(physics3d.NewDynamicBody(
			physics3d.SphereShape(physics3d.Sphere{Radius: 0.25}),
			physics3d.Vec3{X: 0, Y: 1.6, Z: 0},
			0.05,
		))
		sw := physics3d.NewSoftWorld()
		sw.World = world
		grid := sw.AddCloth(physics3d.ClothConfig{
			Origin: physics3d.Vec3{X: -1, Y: 1.0, Z: -1}, Width: 2, Height: 2, Cols: 6, Rows: 6,
			TotalMass: 2.0, StretchCompliance: 0,
		})
		for c := 0; c <= grid.Cols; c++ {
			sw.PinParticle(grid.Index(c, 0))
			sw.PinParticle(grid.Index(c, grid.Rows))
		}
		for r := 0; r <= grid.Rows; r++ {
			sw.PinParticle(grid.Index(0, r))
			sw.PinParticle(grid.Index(grid.Cols, r))
		}
		for step := range 120 {
			world.Step(dt)
			sw.Step(dt)
			assertBodyFinite(t, light)
			assertAllParticlesFinite(t, sw)
			if !(light.Pos.Y <= 2.2) || !(light.Vel.Len() <= 25) {
				t.Fatalf("step %d: light body exploded on stiff cloth: pos=%+v vel=%+v", step, light.Pos, light.Vel)
			}
		}
	})
}

func TestSoftWorldAddTetMeshValidationAndSimulation(t *testing.T) {
	sw := physics3d.NewSoftWorld()
	if _, err := (*physics3d.SoftWorld)(nil).AddTetMesh(nil, nil, physics3d.TetMeshOptions{}); err == nil {
		t.Fatal("expected error for nil SoftWorld")
	}
	if _, err := sw.AddTetMesh(nil, nil, physics3d.TetMeshOptions{}); err == nil {
		t.Fatal("expected error for empty positions")
	}
	nan := float32(math.NaN())
	if _, err := sw.AddTetMesh([]math3d.Vec3{{X: nan}, {X: 1}, {Y: 1}, {Z: 1}}, [][4]int{{0, 1, 2, 3}}, physics3d.TetMeshOptions{}); err == nil {
		t.Fatal("expected error for NaN position")
	}
	validVerts := []math3d.Vec3{{}, {X: 1}, {Y: 1}, {Z: 1}}
	if _, err := sw.AddTetMesh(validVerts, [][4]int{{0, 1, 2, 9}}, physics3d.TetMeshOptions{}); err == nil {
		t.Fatal("expected error for out-of-range tet index")
	}
	if _, err := sw.AddTetMesh(validVerts, [][4]int{{0, 1, 1, 3}}, physics3d.TetMeshOptions{}); err == nil {
		t.Fatal("expected error for duplicate tet vertex index")
	}
	flatVerts := []math3d.Vec3{{}, {X: 1}, {Z: 1}, {X: 1, Z: 1}}
	if _, err := sw.AddTetMesh(flatVerts, [][4]int{{0, 1, 2, 3}}, physics3d.TetMeshOptions{}); err == nil {
		t.Fatal("expected error for degenerate coplanar tetrahedron")
	}

	// Negative-orientation tetrahedron should be flipped to positive rest volume.
	negTet, err := sw.AddTetMesh(validVerts, [][4]int{{0, 1, 3, 2}}, physics3d.TetMeshOptions{TotalMass: 1.0})
	if err != nil {
		t.Fatalf("AddTetMesh negative tet: %v", err)
	}
	if len(negTet.SurfaceTriangles) != 4 {
		t.Fatalf("single tet surface triangles = %d, want 4", len(negTet.SurfaceTriangles))
	}
	if !(sw.Volumes[0].RestVolume > 0) {
		t.Fatalf("expected positive flipped RestVolume, got %v", sw.Volumes[0].RestVolume)
	}

	// Simulate a 5-tet deformable cube dropping onto a static floor.
	world := physics3d.NewWorld()
	world.AddBody(physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 10, Y: 0.5, Z: 10}}),
		physics3d.Vec3{Y: -0.5},
	))
	sw2 := physics3d.NewSoftWorld()
	sw2.World = world
	sw2.Damping = 0.08

	he := float32(0.4)
	cy := float32(1.8)
	cubeVerts := []math3d.Vec3{
		{X: -he, Y: cy - he, Z: -he},
		{X: +he, Y: cy - he, Z: -he},
		{X: +he, Y: cy + he, Z: -he},
		{X: -he, Y: cy + he, Z: -he},
		{X: -he, Y: cy - he, Z: +he},
		{X: +he, Y: cy - he, Z: +he},
		{X: +he, Y: cy + he, Z: +he},
		{X: -he, Y: cy + he, Z: +he},
	}
	cubeTets := [][4]int{
		{0, 1, 2, 5},
		{0, 2, 3, 7},
		{0, 4, 5, 7},
		{2, 5, 6, 7},
		{0, 2, 5, 7},
	}
	tm, err := sw2.AddTetMesh(cubeVerts, cubeTets, physics3d.TetMeshOptions{
		TotalMass:        1.5,
		ParticleRadius:   0.04,
		EdgeCompliance:   1e-4,
		VolumeCompliance: 1e-5,
		SurfaceContact:   true,
	})
	if err != nil {
		t.Fatalf("AddTetMesh cube: %v", err)
	}
	if len(tm.SurfaceTriangles) != 12 {
		t.Fatalf("cube boundary surface triangles = %d, want 12", len(tm.SurfaceTriangles))
	}
	if len(sw2.ContactTriangles) != 12 {
		t.Fatalf("ContactTriangles = %d, want 12", len(sw2.ContactTriangles))
	}
	restVol := signedMeshVolume(sw2, tm.SurfaceTriangles)
	expectedVol := math.Pow(float64(2*he), 3)
	if !(math.Abs(restVol-expectedVol) <= 1e-3) {
		t.Fatalf("cube rest volume from outward SurfaceTriangles = %.4f, want %.4f", restVol, expectedVol)
	}

	const dt = time.Second / 60
	for range 150 {
		sw2.Step(dt)
		assertAllParticlesFinite(t, sw2)
	}
	finalVol := signedMeshVolume(sw2, tm.SurfaceTriangles)
	if !(math.Abs(finalVol-restVol)/restVol <= 0.08) {
		t.Fatalf("tet mesh failed to preserve volume: final=%.4f rest=%.4f", finalVol, restVol)
	}
}

func TestSoftWorldPressureMeshInflatableBall(t *testing.T) {
	swErr := physics3d.NewSoftWorld()
	if _, err := swErr.AddPressureMesh(nil, nil, physics3d.PressureMeshOptions{}); err == nil {
		t.Fatal("expected error for empty pressure mesh")
	}
	if _, err := swErr.AddPressureMesh(
		[]math3d.Vec3{{}, {X: 1}, {Z: 1}, {X: 1, Z: 1}},
		[][3]int{{0, 1, 2}, {0, 2, 3}, {1, 2, 3}, {0, 1, 3}},
		physics3d.PressureMeshOptions{},
	); err == nil {
		t.Fatal("expected error for zero-volume flat pressure mesh")
	}

	world := physics3d.NewWorld()
	world.AddBody(physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 10, Y: 0.5, Z: 10}}),
		physics3d.Vec3{Y: -0.5},
	))

	sw := physics3d.NewSoftWorld()
	sw.World = world
	sw.Damping = 0.08

	verts, tris := makeSubdividedOctahedron(math3d.Vec3{Y: 1.8}, 0.5, 1)
	// Deliberately flip winding to verify automatic outward-orientation normalization.
	flipped := make([][3]int, len(tris))
	for i, tr := range tris {
		flipped[i] = [3]int{tr[0], tr[2], tr[1]}
	}

	ball, err := sw.AddPressureMesh(verts, flipped, physics3d.PressureMeshOptions{
		TotalMass:          1.0,
		ParticleRadius:     0.04,
		Pressure:           1.0,
		PressureCompliance: 1e-5,
		StretchCompliance:  2e-4,
		BendCompliance:     0.05,
		Restitution:        0.35,
	})
	if err != nil {
		t.Fatalf("AddPressureMesh: %v", err)
	}
	restVol := float64(sw.Pressures[ball.ConstraintIndex].RestVolume)
	if !(restVol > 0.3) {
		t.Fatalf("unexpected rest volume %.4f", restVol)
	}

	// Second over-pressurized ball (Pressure = 1.35) alongside it.
	verts2, tris2 := makeSubdividedOctahedron(math3d.Vec3{X: 2.5, Y: 1.8}, 0.5, 1)
	inflated, err := sw.AddPressureMesh(verts2, tris2, physics3d.PressureMeshOptions{
		TotalMass:          1.0,
		ParticleRadius:     0.04,
		Pressure:           1.35,
		PressureCompliance: 1e-5,
		StretchCompliance:  1e-3,
		BendCompliance:     0.05,
	})
	if err != nil {
		t.Fatalf("AddPressureMesh inflated: %v", err)
	}

	const dt = time.Second / 60
	for range 180 {
		sw.Step(dt)
		assertAllParticlesFinite(t, sw)
	}

	vol1 := signedMeshVolume(sw, ball.Triangles)
	if !(math.Abs(vol1-restVol)/restVol <= 0.06) {
		t.Fatalf("pressure ball volume drifted: got %.4f want ~%.4f", vol1, restVol)
	}
	vol2 := signedMeshVolume(sw, inflated.Triangles)
	if !(vol2 >= restVol*1.12) {
		t.Fatalf("over-pressurized ball did not inflate: got %.4f vs rest %.4f", vol2, restVol)
	}
}

func TestSoftWorldShapeMatchingRubberAndInversionRecovery(t *testing.T) {
	const dt = time.Second / 60

	// 1. Jelly cube landing on floor preserves shape.
	world := physics3d.NewWorld()
	world.AddBody(physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 10, Y: 0.5, Z: 10}}),
		physics3d.Vec3{Y: -0.5},
	))
	sw := physics3d.NewSoftWorld()
	sw.World = world
	sw.Damping = 0.08

	he := float32(0.4)
	cy := float32(1.8)
	corners := [8]physics3d.Vec3{
		{X: -he, Y: cy - he, Z: -he}, {X: +he, Y: cy - he, Z: -he},
		{X: +he, Y: cy + he, Z: -he}, {X: -he, Y: cy + he, Z: -he},
		{X: -he, Y: cy - he, Z: +he}, {X: +he, Y: cy - he, Z: +he},
		{X: +he, Y: cy + he, Z: +he}, {X: -he, Y: cy + he, Z: +he},
	}
	ids := make([]int, 8)
	for i, c := range corners {
		ids[i] = sw.AddParticle(physics3d.Particle{Pos: c, InvMass: 8.0, Radius: 0.04, Friction: 0.5, Restitution: 0.2})
	}
	if _, err := sw.AddShapeMatching(ids, physics3d.ShapeMatchingOptions{Stiffness: 0.35}); err != nil {
		t.Fatalf("AddShapeMatching: %v", err)
	}
	for range 150 {
		sw.Step(dt)
		assertAllParticlesFinite(t, sw)
	}
	minY, maxY := float32(math.MaxFloat32), float32(-math.MaxFloat32)
	for _, id := range ids {
		y := sw.Particles[id].Pos.Y
		minY = min(minY, y)
		maxY = max(maxY, y)
	}
	if h := maxY - minY; !(h >= 0.65) || !(h <= 0.95) {
		t.Fatalf("shape-matching jelly collapsed or exploded: height=%.3f, want ~0.8", h)
	}

	// 2. Reflection / inversion recovery (det(A) < 0) and collapsed-point recovery.
	swInv := physics3d.NewSoftWorld()
	swInv.Gravity = physics3d.Vec3{}
	swInv.Damping = 0.1
	invIDs := make([]int, 8)
	for i, c := range corners {
		invIDs[i] = swInv.AddParticle(physics3d.Particle{
			Pos:     physics3d.Vec3{X: c.X, Y: c.Y - cy, Z: c.Z},
			InvMass: 1.0,
		})
	}
	if _, err := swInv.AddShapeMatching(invIDs, physics3d.ShapeMatchingOptions{Stiffness: 0.5}); err != nil {
		t.Fatalf("AddShapeMatching inverted: %v", err)
	}
	// Invert every vertex through the origin (det(A) = -1 < 0).
	for _, id := range invIDs {
		swInv.Particles[id].Pos = swInv.Particles[id].Pos.Scale(-1)
	}
	for range 30 {
		swInv.Step(dt)
		assertAllParticlesFinite(t, swInv)
	}
	// Check positive orientation of canonical tetrahedron (0, 1, 2, 5) after recovery.
	p0 := swInv.Particles[invIDs[0]].Pos
	p1 := swInv.Particles[invIDs[1]].Pos
	p2 := swInv.Particles[invIDs[2]].Pos
	p5 := swInv.Particles[invIDs[5]].Pos
	signedVol := p1.Sub(p0).Cross(p2.Sub(p0)).Dot(p5.Sub(p0)) / 6.0
	if !(signedVol > 0.05) {
		t.Fatalf("shape-matching failed to un-invert reflected cube: tet signedVol=%.4f", signedVol)
	}

	// 3. Free-flight linear momentum conservation with XPBD Compliance > 0.
	swMom := physics3d.NewSoftWorld()
	swMom.Gravity = physics3d.Vec3{}
	swMom.Damping = 0
	momIDs := make([]int, 8)
	initVel := physics3d.Vec3{X: 1.5, Y: -0.5, Z: 0.75}
	for i, c := range corners {
		momIDs[i] = swMom.AddParticle(physics3d.Particle{
			Pos:     c,
			Vel:     initVel,
			InvMass: 1.0,
		})
	}
	if _, err := swMom.AddShapeMatching(momIDs, physics3d.ShapeMatchingOptions{Compliance: 1e-4}); err != nil {
		t.Fatalf("AddShapeMatching momentum: %v", err)
	}
	// Perturb vertices symmetrically to excite deformation.
	swMom.Particles[momIDs[0]].Pos.X -= 0.1
	swMom.Particles[momIDs[1]].Pos.X += 0.1
	for range 60 {
		swMom.Step(dt)
		assertAllParticlesFinite(t, swMom)
	}
	var avgVel physics3d.Vec3
	for _, id := range momIDs {
		avgVel = avgVel.Add(swMom.Particles[id].Vel)
	}
	avgVel = avgVel.Scale(1.0 / float32(len(momIDs)))
	if !(avgVel.Dist(initVel) <= 1e-3) {
		t.Fatalf("shape-matching drifted linear momentum: avgVel=%+v want %+v", avgVel, initVel)
	}
}

func TestSoftWorldTearableRopeAndClothTopology(t *testing.T) {
	const dt = time.Second / 60

	// 1. Tearable rope snaps at BreakStretch and lets the hanging crate fall freely.
	world := physics3d.NewWorld()
	crate := world.AddBody(physics3d.NewDynamicBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.25, Y: 0.25, Z: 0.25}}),
		physics3d.Vec3{X: 0, Y: 2.0, Z: 0},
		20.0,
	))
	swRope := physics3d.NewSoftWorld()
	swRope.World = world
	rope := swRope.AddRope(physics3d.RopeConfig{
		Start:        physics3d.Vec3{X: 0, Y: 5.0, Z: 0},
		End:          physics3d.Vec3{X: 0, Y: 2.25, Z: 0},
		Segments:     6,
		TotalMass:    0.3,
		Compliance:   5e-4,
		BreakStretch: 1.15,
		PinStart:     true,
	})
	swRope.AttachBody(rope[len(rope)-1], crate, physics3d.Vec3{Y: 0.25}, 0)

	snapped := false
	for range 90 {
		world.Step(dt)
		swRope.Step(dt)
		assertAllParticlesFinite(t, swRope)
		assertBodyFinite(t, crate)
		for _, d := range swRope.Distances {
			if d.Broken {
				snapped = true
			}
		}
	}
	if !snapped {
		t.Fatal("expected tearable rope to snap under heavy crate load")
	}
	if !(crate.Pos.Y <= 0.5) {
		t.Fatalf("crate did not fall after rope snapped: Y=%.2f", crate.Pos.Y)
	}
	if len(swRope.Edges()) >= len(swRope.Distances) {
		t.Fatalf("Edges() should omit broken distance constraints: edges=%d total=%d", len(swRope.Edges()), len(swRope.Distances))
	}

	// 2. MaxForce threshold snaps an over-tensioned distance constraint.
	swForce := physics3d.NewSoftWorld()
	swForce.Gravity = physics3d.Vec3{Y: -50}
	pA := swForce.AddParticle(physics3d.Particle{Pos: physics3d.Vec3{Y: 2}, Pinned: true})
	pB := swForce.AddParticle(physics3d.Particle{Pos: physics3d.Vec3{Y: 1}, InvMass: 0.1}) // mass = 10 kg -> 500 N
	ci := swForce.AddDistance(pA, pB, 1.0, 0)
	swForce.Distances[ci].MaxForce = 50.0
	for range 10 {
		swForce.Step(dt)
		assertAllParticlesFinite(t, swForce)
	}
	if !swForce.Distances[ci].Broken {
		t.Fatal("expected distance constraint to break when tension exceeds MaxForce")
	}

	// 3. Tearable cloth splits cleanly at BreakStretch and updates ContactTriangles & Bendings.
	swCloth := physics3d.NewSoftWorld()
	swCloth.Gravity = physics3d.Vec3{}
	grid, tearMesh := swCloth.AddTearableCloth(physics3d.ClothConfig{
		Origin:            physics3d.Vec3{X: 0, Y: 0, Z: 0},
		AxisU:             physics3d.Vec3{X: 1},
		AxisV:             physics3d.Vec3{Z: 1},
		Width:             2.0,
		Height:            2.0,
		Cols:              4,
		Rows:              4,
		TotalMass:         1.0,
		StretchCompliance: 5e-4,
		BendCompliance:    0.05,
		BreakStretch:      1.2,
		MeshSelfContact:   true,
	})
	for r := 0; r <= grid.Rows; r++ {
		swCloth.PinParticle(grid.Index(0, r))
		swCloth.PinParticle(grid.Index(grid.Cols, r))
	}
	origTris := len(tearMesh.Triangles)

	// Pull the right pinned edge far to the right to tear the cloth in half.
	for step := range 40 {
		for r := 0; r <= grid.Rows; r++ {
			swCloth.Particles[grid.Index(grid.Cols, r)].Pos.X += 0.08
		}
		swCloth.Step(dt)
		swCloth.TearBrokenConstraints(tearMesh)
		assertAllParticlesFinite(t, swCloth)
		validateTearableTopology(t, step, swCloth, tearMesh)
	}
	if len(tearMesh.Triangles) >= origTris {
		t.Fatalf("cloth did not tear: triangles=%d orig=%d", len(tearMesh.Triangles), origTris)
	}
	if len(swCloth.ContactTriangles) != len(tearMesh.Triangles) {
		t.Fatalf("ContactTriangles (%d) out of sync with TearableMesh.Triangles (%d)",
			len(swCloth.ContactTriangles), len(tearMesh.Triangles))
	}

	// 4. Explicit TearEdge + pinch-vertex duplication with mass conservation.
	swCut := physics3d.NewSoftWorld()
	swCut.Gravity = physics3d.Vec3{}
	cutGrid, cutMesh := swCut.AddTearableCloth(physics3d.ClothConfig{
		Width: 1.0, Height: 1.0, Cols: 2, Rows: 2, MeshSelfContact: true,
	})
	origInvMass := swCut.Particles[cutGrid.Index(2, 1)].InvMass
	// Tearing (1,0)-(1,1) removes both incident triangles and disconnects the two remaining
	// fans meeting at (2,1), triggering pinch-vertex duplication.
	splits1, tore1 := swCut.TearEdge(cutMesh, cutGrid.Index(1, 0), cutGrid.Index(1, 1))
	if !tore1 {
		t.Fatal("expected TearEdge((1,0),(1,1)) to tear")
	}
	if len(splits1) == 0 {
		t.Fatal("expected pinch vertex (2,1) to split into a duplicate particle")
	}
	if got := swCut.Particles[splits1[0]].InvMass; !(math.Abs(float64(got-2*origInvMass)) <= 1e-5) {
		t.Fatalf("expected split vertex mass to halve (InvMass doubled): got %v want %v", got, 2*origInvMass)
	}
	// Tear a second remaining edge (0,1)-(1,1) cleanly.
	_, tore2 := swCut.TearEdge(cutMesh, cutGrid.Index(0, 1), cutGrid.Index(1, 1))
	if !tore2 {
		t.Fatal("expected TearEdge((0,1),(1,1)) to tear")
	}
	for range 15 {
		swCut.Step(dt)
		assertAllParticlesFinite(t, swCut)
		validateTearableTopology(t, 0, swCut, cutMesh)
	}
}

func validateTearableTopology(t *testing.T, step int, sw *physics3d.SoftWorld, m *physics3d.TearableMesh) {
	t.Helper()
	n := len(sw.Particles)
	for ti, tri := range m.Triangles {
		a, b, c := tri[0], tri[1], tri[2]
		if a < 0 || a >= n || b < 0 || b >= n || c < 0 || c >= n || a == b || a == c || b == c {
			t.Fatalf("step %d: invalid TearableMesh triangle %d: %v (particles=%d)", step, ti, tri, n)
		}
	}
	for ti, tri := range sw.ContactTriangles {
		a, b, c := tri[0], tri[1], tri[2]
		if a < 0 || a >= n || b < 0 || b >= n || c < 0 || c >= n || a == b || a == c || b == c {
			t.Fatalf("step %d: invalid ContactTriangle %d: %v (particles=%d)", step, ti, tri, n)
		}
	}
	for bi, b := range sw.Bendings {
		if b.A < 0 || b.A >= n || b.B < 0 || b.B >= n || b.C < 0 || b.C >= n || b.D < 0 || b.D >= n {
			t.Fatalf("step %d: invalid BendingConstraint %d: %+v (particles=%d)", step, bi, b, n)
		}
	}
}

func TestSoftWorldNewFeaturesDeterminismAndParallel(t *testing.T) {
	run := func(workers int) (uint64, uint64) {
		world := physics3d.NewWorld()
		world.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 12, Y: 0.5, Z: 12}}),
			physics3d.Vec3{Y: -0.5},
		))
		sphere := world.AddBody(physics3d.NewDynamicBody(
			physics3d.SphereShape(physics3d.Sphere{Radius: 0.4}),
			physics3d.Vec3{X: 0, Y: 2.2, Z: 0},
			1.2,
		))
		sphere.Restitution = 0.2

		sw := physics3d.NewSoftWorld()
		sw.World = world
		sw.Workers = workers
		sw.Damping = 0.04

		// 1. Pinned trampoline under sphere.
		grid := sw.AddCloth(physics3d.ClothConfig{
			Origin: physics3d.Vec3{X: -1.0, Y: 1.0, Z: -1.0}, Width: 2.0, Height: 2.0, Cols: 4, Rows: 4,
			StretchCompliance: 5e-4, BendCompliance: 0.05,
			PinTopLeft: true, PinTopRight: true, PinBottomLeft: true, PinBottomRight: true,
		})
		_ = grid

		// 2. Pressure ball.
		verts, tris := makeSubdividedOctahedron(math3d.Vec3{X: 3.0, Y: 1.5, Z: 0}, 0.4, 1)
		if _, err := sw.AddPressureMesh(verts, tris, physics3d.PressureMeshOptions{
			Pressure: 1.1, PressureCompliance: 1e-5, StretchCompliance: 2e-4,
		}); err != nil {
			t.Fatalf("AddPressureMesh: %v", err)
		}

		// 3. Shape-matching cube.
		cubePts := []math3d.Vec3{
			{X: -3.3, Y: 1.0, Z: -0.3}, {X: -2.7, Y: 1.0, Z: -0.3},
			{X: -2.7, Y: 1.6, Z: -0.3}, {X: -3.3, Y: 1.6, Z: -0.3},
			{X: -3.3, Y: 1.0, Z: 0.3}, {X: -2.7, Y: 1.0, Z: 0.3},
			{X: -2.7, Y: 1.6, Z: 0.3}, {X: -3.3, Y: 1.6, Z: 0.3},
		}
		cubeTets := [][4]int{{0, 1, 2, 5}, {0, 2, 3, 7}, {0, 4, 5, 7}, {2, 5, 6, 7}, {0, 2, 5, 7}}
		tm, err := sw.AddTetMesh(cubePts, cubeTets, physics3d.TetMeshOptions{
			EdgeCompliance: 1e-4, VolumeCompliance: 1e-5,
		})
		if err != nil {
			t.Fatalf("AddTetMesh: %v", err)
		}
		if _, err := sw.AddShapeMatching(tm.Particles, physics3d.ShapeMatchingOptions{Stiffness: 0.2}); err != nil {
			t.Fatalf("AddShapeMatching: %v", err)
		}

		const dt = time.Second / 60
		for range 60 {
			world.Step(dt)
			sw.Step(dt)
		}
		return sw.Checksum(), world.Checksum()
	}

	s0a, w0a := run(0)
	s0b, w0b := run(0)
	if s0a != s0b || w0a != w0b {
		t.Fatalf("sequential determinism mismatch: (%#x,%#x) vs (%#x,%#x)", s0a, w0a, s0b, w0b)
	}
	s1, w1 := run(1)
	s4, w4 := run(4)
	if s1 != s4 || w1 != w4 {
		t.Fatalf("parallel determinism mismatch (Workers=1 vs 4): (%#x,%#x) vs (%#x,%#x)", s1, w1, s4, w4)
	}
}

func TestSoftWorldTwoWayMomentumConservationAndSubstepIndependence(t *testing.T) {
	const dt = time.Second / 60

	run := func(substeps int, restitution float32) (pVelY, bVelY float32) {
		world := physics3d.NewWorld()
		world.Gravity = physics3d.Vec3{}
		sphere := world.AddBody(physics3d.NewDynamicBody(
			physics3d.SphereShape(physics3d.Sphere{Radius: 0.3}),
			physics3d.Vec3{Y: 0},
			1.0,
		))
		sphere.LinearDamping = 0
		sphere.AngularDamping = 0
		sphere.Friction = 0
		sphere.Restitution = restitution

		sw := physics3d.NewSoftWorld()
		sw.World = world
		sw.Gravity = physics3d.Vec3{}
		sw.Damping = 0
		sw.Substeps = substeps
		sw.Iterations = 6
		sw.AddParticle(physics3d.Particle{
			Pos:         physics3d.Vec3{Y: 0.42},
			Vel:         physics3d.Vec3{Y: -10.0},
			InvMass:     1.0, // mass = 1.0, equal to sphere
			Radius:      0.1,
			Friction:    0,
			Restitution: restitution,
		})

		for range 4 {
			world.Step(dt)
			sw.Step(dt)
			assertBodyFinite(t, sphere)
			assertAllParticlesFinite(t, sw)
		}
		return sw.Particles[0].Vel.Y, sphere.Vel.Y
	}

	// Inelastic (e = 0): equal masses -> both move at -5.0, momentum conserved = -10.0.
	p4Inel, b4Inel := run(4, 0)
	p8Inel, b8Inel := run(8, 0)
	for _, tc := range []struct {
		name   string
		pv, bv float32
	}{
		{"substeps=4 inelastic", p4Inel, b4Inel},
		{"substeps=8 inelastic", p8Inel, b8Inel},
	} {
		mom := tc.pv + tc.bv
		if !(math.Abs(float64(mom+10.0)) <= 0.1) {
			t.Fatalf("%s momentum not conserved: p=%v b=%v sum=%v want -10", tc.name, tc.pv, tc.bv, mom)
		}
		if !(math.Abs(float64(tc.bv+5.0)) <= 0.25) {
			t.Fatalf("%s body vel = %v, want ~-5.0", tc.name, tc.bv)
		}
	}
	if !(math.Abs(float64(b4Inel-b8Inel)) <= 0.1) {
		t.Fatalf("inelastic substep dependence: sub4=%v vs sub8=%v", b4Inel, b8Inel)
	}

	// Elastic (e = 1.0): equal masses -> complete momentum exchange (p ~ 0, b ~ -10).
	p4El, b4El := run(4, 1.0)
	p8El, b8El := run(8, 1.0)
	for _, tc := range []struct {
		name   string
		pv, bv float32
	}{
		{"substeps=4 elastic", p4El, b4El},
		{"substeps=8 elastic", p8El, b8El},
	} {
		mom := tc.pv + tc.bv
		if !(math.Abs(float64(mom+10.0)) <= 0.15) {
			t.Fatalf("%s momentum not conserved: p=%v b=%v sum=%v want -10", tc.name, tc.pv, tc.bv, mom)
		}
		if !(math.Abs(float64(tc.bv+10.0)) <= 0.5) {
			t.Fatalf("%s body vel = %v, want ~-10.0", tc.name, tc.bv)
		}
	}
	if !(math.Abs(float64(b4El-b8El)) <= 0.2) {
		t.Fatalf("elastic substep dependence: sub4=%v vs sub8=%v", b4El, b8El)
	}
}

func TestSoftWorldAttachedAndCollidingDynamicBody(t *testing.T) {
	const dt = time.Second / 60

	world := physics3d.NewWorld()
	box := world.AddBody(physics3d.NewDynamicBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.3, Y: 0.3, Z: 0.3}}),
		physics3d.Vec3{X: 0, Y: 2.0, Z: 0},
		3.0,
	))

	sw := physics3d.NewSoftWorld()
	sw.World = world
	rope := sw.AddRope(physics3d.RopeConfig{
		Start:    physics3d.Vec3{X: 0, Y: 4.3, Z: 0},
		End:      physics3d.Vec3{X: 0, Y: 2.3, Z: 0},
		Segments: 6, TotalMass: 0.3, Compliance: 0, PinStart: true,
	})
	sw.AttachBody(rope[len(rope)-1], box, physics3d.Vec3{Y: 0.3}, 0)

	// Projectile soft particle hitting the hanging attached box from the -X side.
	proj := sw.AddParticle(physics3d.Particle{
		Pos:         physics3d.Vec3{X: -0.6, Y: 2.0, Z: 0},
		Vel:         physics3d.Vec3{X: 12.0},
		InvMass:     0.5, // mass = 2.0
		Radius:      0.1,
		Restitution: 0.3,
	})

	const restLen = float32(2.0)
	for step := range 40 {
		world.Step(dt)
		sw.Step(dt)
		assertBodyFinite(t, box)
		assertAllParticlesFinite(t, sw)

		anchorWorld := box.Pos.Add(box.Rot.RotateVec(physics3d.Vec3{Y: 0.3}))
		if d := anchorWorld.Dist(physics3d.Vec3{X: 0, Y: 4.3, Z: 0}); !(d <= restLen*1.03) {
			t.Fatalf("step %d: attachment clobbered by collision: dist=%.4f > %.4f", step, d, restLen*1.03)
		}
	}
	if !(box.Pos.X > 0.05) {
		t.Fatalf("expected projectile particle to push attached box in +X, got box.Pos=%+v (proj.Vel=%+v)", box.Pos, sw.Particles[proj].Vel)
	}
}

func TestSoftWorldTearableClothNoBridgingConstraints(t *testing.T) {
	for _, tc := range []struct {
		name       string
		cols, rows int
	}{
		{"2x1", 2, 1},
		{"2x2", 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sw := physics3d.NewSoftWorld()
			sw.Gravity = physics3d.Vec3{}
			grid, mesh := sw.AddTearableCloth(physics3d.ClothConfig{
				Width: 2.0, Height: 1.0, Cols: tc.cols, Rows: tc.rows, MeshSelfContact: true,
			})
			// Cut down the middle column c = 1 across every row.
			for r := 0; r < tc.rows; r++ {
				sw.TearEdge(mesh, grid.Index(1, r), grid.Index(1, r+1))
			}

			// Calling TearBrokenConstraints with no new breaks must report 0 newly torn edges.
			if _, n := sw.TearBrokenConstraints(mesh); n != 0 {
				t.Fatalf("expected 0 newly torn edges on idempotent second TearBrokenConstraints, got %d", n)
			}

			// Collect connected components of remaining triangles.
			leftCol := make(map[int]bool)
			rightCol := make(map[int]bool)
			for r := 0; r <= tc.rows; r++ {
				leftCol[grid.Index(0, r)] = true
				rightCol[grid.Index(tc.cols, r)] = true
			}
			// Flood-fill via unbroken DistanceConstraints starting from leftCol.
			adj := make(map[int][]int)
			for _, d := range sw.Distances {
				if d.Broken {
					continue
				}
				adj[d.A] = append(adj[d.A], d.B)
				adj[d.B] = append(adj[d.B], d.A)
			}
			visited := make(map[int]bool)
			var queue []int
			for v := range leftCol {
				visited[v] = true
				queue = append(queue, v)
			}
			for len(queue) > 0 {
				cur := queue[0]
				queue = queue[1:]
				for _, nxt := range adj[cur] {
					if !visited[nxt] {
						visited[nxt] = true
						queue = append(queue, nxt)
					}
				}
			}
			for rv := range rightCol {
				if visited[rv] {
					t.Fatalf("intact DistanceConstraint still bridges left and right halves after middle cut (reached particle %d)", rv)
				}
			}
		})
	}
}

func TestSoftWorldShapeMatchingNonUniformMassAndSubstepConsistency(t *testing.T) {
	const dt = time.Second / 60
	corners := [8]physics3d.Vec3{
		{X: -0.4, Y: -0.4, Z: -0.4}, {X: +0.4, Y: -0.4, Z: -0.4},
		{X: +0.4, Y: +0.4, Z: -0.4}, {X: -0.4, Y: +0.4, Z: -0.4},
		{X: -0.4, Y: -0.4, Z: +0.4}, {X: +0.4, Y: -0.4, Z: +0.4},
		{X: +0.4, Y: +0.4, Z: +0.4}, {X: -0.4, Y: +0.4, Z: +0.4},
	}

	// 1. Non-uniform mass momentum conservation (masses 1..8) for both Compliance > 0 and Stiffness mode.
	for _, tc := range []struct {
		name string
		opts physics3d.ShapeMatchingOptions
	}{
		{"compliant", physics3d.ShapeMatchingOptions{Compliance: 1e-4}},
		{"stiffness", physics3d.ShapeMatchingOptions{Stiffness: 0.35}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sw := physics3d.NewSoftWorld()
			sw.Gravity = physics3d.Vec3{}
			sw.Damping = 0
			ids := make([]int, 8)
			initVel := physics3d.Vec3{X: 2.0, Y: -1.0, Z: 0.5}
			var totalMass float64
			for i, c := range corners {
				m := float32(i + 1)
				totalMass += float64(m)
				ids[i] = sw.AddParticle(physics3d.Particle{Pos: c, Vel: initVel, InvMass: 1 / m})
			}
			if _, err := sw.AddShapeMatching(ids, tc.opts); err != nil {
				t.Fatalf("AddShapeMatching: %v", err)
			}
			// Asymmetric deformation to trigger non-uniform-mass corrections.
			sw.Particles[ids[0]].Pos.X -= 0.15
			sw.Particles[ids[7]].Pos.Y += 0.18
			for range 30 {
				sw.Step(dt)
				assertAllParticlesFinite(t, sw)
			}
			var mom physics3d.Vec3
			for i, id := range ids {
				mom = mom.Add(sw.Particles[id].Vel.Scale(float32(i + 1)))
			}
			comVel := mom.Scale(float32(1.0 / totalMass))
			if !(comVel.Dist(initVel) <= 1e-3) {
				t.Fatalf("non-uniform mass momentum drifted: comVel=%+v want %+v", comVel, initVel)
			}
		})
	}

	// 2. Substep consistency (Substeps=4 vs Substeps=8) for stiffness mode.
	measureResidual := func(substeps int) float32 {
		sw := physics3d.NewSoftWorld()
		sw.Gravity = physics3d.Vec3{}
		sw.Damping = 0
		sw.Substeps = substeps
		sw.Iterations = 6
		ids := make([]int, 8)
		for i, c := range corners {
			ids[i] = sw.AddParticle(physics3d.Particle{Pos: c, InvMass: 1.0})
		}
		if _, err := sw.AddShapeMatching(ids, physics3d.ShapeMatchingOptions{Stiffness: 0.25}); err != nil {
			t.Fatalf("AddShapeMatching: %v", err)
		}
		// Stretch along X by 50% (x -> 1.5x).
		for _, id := range ids {
			sw.Particles[id].Pos.X *= 1.5
		}
		sw.Step(dt)
		return sw.Particles[ids[1]].Pos.X - sw.Particles[ids[0]].Pos.X
	}
	w4 := measureResidual(4)
	w8 := measureResidual(8)
	// With Stiffness = 0.25 (not collapsed to rigid 0.8), 1 step should pull 1.2 toward 0.8 partially (~1.05..1.15).
	if !(w8 >= 0.9) || !(w8 <= 1.18) {
		t.Fatalf("Stiffness=0.25 collapsed or did not relax: width=%v (rest=0.8, init=1.2)", w8)
	}
	if !(math.Abs(float64(w4-w8)) <= 0.05) {
		t.Fatalf("shape-matching stiffness depended strongly on Substeps: sub4=%v vs sub8=%v", w4, w8)
	}
}

func TestSoftWorldPressureValidationOpenMeshAndAddPressureFlip(t *testing.T) {
	sw := physics3d.NewSoftWorld()
	// Open surface (missing one face of a tetrahedron -> boundary edges with count=1) must be rejected.
	verts := []math3d.Vec3{{}, {X: 1}, {Y: 1}, {Z: 1}}
	openTris := [][3]int{{0, 1, 2}, {0, 2, 3}, {0, 3, 1}}
	if _, err := sw.AddPressureMesh(verts, openTris, physics3d.PressureMeshOptions{}); err == nil {
		t.Fatal("expected AddPressureMesh to reject open surface mesh")
	}

	// AddPressure with restVolume <= 0 on an inward-wound tetrahedron flips winding to positive RestVolume.
	ids := make([]int, 4)
	for i, v := range verts {
		ids[i] = sw.AddParticle(physics3d.Particle{Pos: physics3d.Vec3{X: v.X, Y: v.Y, Z: v.Z}, InvMass: 1})
	}
	inward := [][3]int{
		{ids[0], ids[1], ids[2]},
		{ids[0], ids[3], ids[1]},
		{ids[0], ids[2], ids[3]},
		{ids[1], ids[3], ids[2]},
	}
	// Ensure we pass inward winding (negative signed volume).
	if signedMeshVolume(sw, inward) > 0 {
		for i := range inward {
			inward[i][1], inward[i][2] = inward[i][2], inward[i][1]
		}
	}
	ci := sw.AddPressure(inward, 0, 1.0, 0)
	if !(sw.Pressures[ci].RestVolume > 0) {
		t.Fatalf("AddPressure did not flip inward-wound mesh to positive RestVolume: got %v", sw.Pressures[ci].RestVolume)
	}
	if v := signedMeshVolume(sw, sw.Pressures[ci].Triangles); !(v > 0) {
		t.Fatalf("AddPressure stored triangles still inward-wound: signedVol=%v", v)
	}
}

func TestSoftWorldMaxForceTensionOnly(t *testing.T) {
	const dt = time.Second / 60

	// Single-substep pure compression must NOT break a tension-only MaxForce constraint.
	swComp := physics3d.NewSoftWorld()
	swComp.Gravity = physics3d.Vec3{}
	swComp.Substeps = 1
	a := swComp.AddParticle(physics3d.Particle{Pos: physics3d.Vec3{X: 0}, Pinned: true})
	b := swComp.AddParticle(physics3d.Particle{Pos: physics3d.Vec3{X: 0.5}, InvMass: 0.1}) // compressed to 0.5 of rest 1.0
	ci := swComp.AddDistance(a, b, 1.0, 0)
	swComp.Distances[ci].MaxForce = 5.0
	swComp.Step(dt)
	if swComp.Distances[ci].Broken {
		t.Fatal("MaxForce constraint broke under pure compression; expected tension-only breaking")
	}

	// Steady multi-substep compressive load (200N downward on vertical strut) must NOT break MaxForce=50N.
	swSteadyComp := physics3d.NewSoftWorld()
	swSteadyComp.Gravity = physics3d.Vec3{Y: -20}
	sa := swSteadyComp.AddParticle(physics3d.Particle{Pos: physics3d.Vec3{Y: 0}, Pinned: true})
	sb := swSteadyComp.AddParticle(physics3d.Particle{Pos: physics3d.Vec3{Y: 1.0}, InvMass: 0.1}) // mass 10kg -> 200N downward
	sci := swSteadyComp.AddDistance(sa, sb, 1.0, 0)
	swSteadyComp.Distances[sci].MaxForce = 50.0
	for range 10 {
		swSteadyComp.Step(dt)
	}
	if swSteadyComp.Distances[sci].Broken {
		t.Fatal("MaxForce constraint broke under steady multi-substep compression")
	}

	// Tension exceeding MaxForce MUST break it (both immediate stretch and steady tensile load).
	swTens := physics3d.NewSoftWorld()
	swTens.Gravity = physics3d.Vec3{Y: 20} // 200N upward tension > 50N
	ta := swTens.AddParticle(physics3d.Particle{Pos: physics3d.Vec3{Y: 0}, Pinned: true})
	tb := swTens.AddParticle(physics3d.Particle{Pos: physics3d.Vec3{Y: 1.0}, InvMass: 0.1})
	tci := swTens.AddDistance(ta, tb, 1.0, 0)
	swTens.Distances[tci].MaxForce = 50.0
	swTens.Step(dt)
	if !swTens.Distances[tci].Broken {
		t.Fatal("MaxForce constraint did not break under excessive tension")
	}
}

func TestTearBrokenConstraintsSkipsUnchangedStateAndCatchesNewBreaks(t *testing.T) {
	sw := physics3d.NewSoftWorld()
	grid, mesh := sw.AddTearableCloth(physics3d.ClothConfig{Width: 3, Height: 3, Cols: 3, Rows: 3})
	full := append([][3]int(nil), mesh.Triangles...)
	if splits, n := sw.TearBrokenConstraints(mesh); len(splits) != 0 || n != 0 {
		t.Fatalf("untorn cloth: splits=%v torn=%d, want none", splits, n)
	}

	a, b := grid.Index(1, 0), grid.Index(1, 1)
	broke := false
	for i := range sw.Distances {
		c := &sw.Distances[i]
		if (c.A == a && c.B == b) || (c.A == b && c.B == a) {
			c.Broken = true
			broke = true
		}
	}
	if !broke {
		t.Fatal("no distance constraint joins the edge")
	}
	if _, n := sw.TearBrokenConstraints(mesh); n == 0 || len(mesh.Triangles) >= len(full) {
		t.Fatalf("break after a sync was skipped: torn=%d triangles=%d of %d", n, len(mesh.Triangles), len(full))
	}
	torn := len(mesh.Triangles)
	if splits, n := sw.TearBrokenConstraints(mesh); len(splits) != 0 || n != 0 || len(mesh.Triangles) != torn {
		t.Fatalf("repeat call changed the mesh: splits=%v torn=%d triangles=%d, want %d", splits, n, len(mesh.Triangles), torn)
	}

	// A caller restoring the triangles must not be mistaken for an unchanged mesh.
	mesh.Triangles = append(mesh.Triangles[:0], full...)
	sw.TearBrokenConstraints(mesh)
	for _, tri := range mesh.Triangles {
		hasA, hasB := false, false
		for _, v := range tri {
			hasA = hasA || v == a
			hasB = hasB || v == b
		}
		if hasA && hasB {
			t.Fatalf("triangle %v still spans the broken edge after the mesh was restored", tri)
		}
	}
}
